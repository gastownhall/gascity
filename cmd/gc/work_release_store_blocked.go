package main

// Store-blocked claims (ga-g7ou82, #7685). A claim its backing store records
// blocked is invisible to every status-filtered read a release makes: bd's
// --status=open omits it, and bd folds it to "open" (keeping "blocked" in
// SourceStatus) where it is read at all, while an event-fed cache row or a
// MemStore carries "blocked" verbatim. Held by a dead seat, such a claim stayed
// assigned to that seat for good.
//
// The release paths whose policy admits blocked work (releasePolicy.blocked)
// list each identity's claims on every leg live with no status, keep the
// store-blocked ones, and give each back under the path's usual guards in one
// write fenced on the raw blocked status and the old holder. The write carries
// no status: the claim stays blocked, with its hold, deferral, dependencies,
// notes and routing, and only its holder and session ties are cleared.

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/mail/beadmail"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// storeStatusBlocked is the raw status a store records for blocked work.
const storeStatusBlocked = "blocked"

// storeStatus is the status b's backing store recorded: SourceStatus when the
// read kept it, otherwise Status.
func storeStatus(b beads.Bead) string {
	if s := strings.TrimSpace(b.SourceStatus); s != "" {
		return s
	}
	return b.Status
}

// storeBlocked reports whether b's backing store records it blocked.
func storeBlocked(b beads.Bead) bool {
	return storeStatus(b) == storeStatusBlocked
}

// admits reports whether p gives back claim b: a store-blocked claim only
// when p admits blocked work, any other by its status.
func (p releasePolicy) admits(b beads.Bead) bool {
	if storeBlocked(b) {
		return p.blocked
	}
	for _, s := range p.statuses {
		if b.Status == s {
			return true
		}
	}
	return false
}

// storeBlocked lists the store-blocked claims scope's identities hold on
// every leg sw reads: one live list per leg and identity, both tiers, with no
// status. Session, repairable-session and mail rows are not claims. A list
// that fails contributes no rows and its error; an empty identity is never
// listed.
func (sw *SeatWork) storeBlocked(scope workScope) ([]seatWorkHit, error) {
	if err := sw.Legs().unusable(); err != nil {
		return nil, err
	}
	sw.once.Do(sw.load)
	var ids []string
	seenID := make(map[string]bool)
	for _, id := range scope.scopeIDs() {
		if id = strings.TrimSpace(id); id != "" && !seenID[id] {
			seenID[id] = true
			ids = append(ids, id)
		}
	}
	var lists []seatWorkList
	for leg := range sw.read {
		for _, id := range ids {
			lists = append(lists, seatWorkList{leg: leg, q: beads.ListQuery{Assignee: id, TierMode: beads.TierBoth, Live: true}})
		}
	}
	rows := make([][]beads.Bead, len(lists))
	errs := make([]error, len(lists))
	var wg sync.WaitGroup
	for i, l := range lists {
		wg.Add(1)
		go func(i int, l seatWorkList) {
			defer wg.Done()
			defer recoverLeg(&errs[i], "blocked seat work leg", log.Writer())
			rows[i], errs[i] = sw.read[l.leg].store.List(l.q)
		}(i, l)
	}
	wg.Wait()
	type legBead struct {
		leg int
		id  string
	}
	seen := make(map[legBead]bool)
	var hits []seatWorkHit
	var err error
	for i, l := range lists {
		if errs[i] != nil {
			err = errors.Join(err, fmt.Errorf("listing blocked work held by %q: %w", l.q.Assignee, errs[i]))
			continue
		}
		for _, b := range rows[i] {
			key := legBead{l.leg, b.ID}
			if !storeBlocked(b) || strings.TrimSpace(b.Assignee) != l.q.Assignee || seen[key] {
				continue
			}
			if sessionpkg.IsSessionBeadOrRepairable(b) || beadmail.IsMessageBead(b) {
				continue
			}
			seen[key] = true
			hits = append(hits, seatWorkHit{store: sw.read[l.leg].store, bead: b})
		}
	}
	return hits, err
}

// releaseServedStoreBlocked is releaseServed for a store-blocked claim. A
// pool release first re-reads the claim live on its owning store, which must
// still record it blocked and held by the snapshot's holder; the write is the
// snapshot's own, fenced on its revision or its raw status and holder. Only a
// write that landed is a release: a claim that moved is kept, and a fence lost
// to another write, an unreadable claim or a store that cannot fence the write
// is a failure, with the claim left as it was.
func releaseServedStoreBlocked(c seatWorkHit, wa workAssignment, p releasePolicy, fallback string) (string, error) {
	if p.pool {
		live, err := beads.HandlesFor(c.store).Live.Get(c.bead.ID)
		if errors.Is(err, beads.ErrNotFound) {
			return keptMoved, nil
		}
		if err != nil {
			return "", fmt.Errorf("live verification of blocked %q: %w", c.bead.ID, err)
		}
		if !storeBlocked(live) || strings.TrimSpace(live.Assignee) != strings.TrimSpace(c.bead.Assignee) {
			return keptMoved, nil
		}
	}
	if p.detached {
		if allowed, _ := detachedProbeAllowsOrphanRelease(c.bead); !allowed {
			return keptDetachedHeld, nil
		}
	}
	clearDetached := strings.TrimSpace(c.bead.Metadata[detachedProbeMetadataKey]) != ""
	outcome, err := wa.releaseStoreBlockedWorkBead(c.bead, fallback, clearDetached)
	switch {
	case err != nil:
		return "", fmt.Errorf("releasing blocked %q: %w", c.bead.ID, err)
	case outcome == fencedReleaseApplied:
		return "", nil
	case outcome == fencedReleaseChanged:
		return keptMoved, nil
	case outcome == fencedReleaseLost:
		return "", fmt.Errorf("releasing blocked %q: the bead changed after the re-read; it stays assigned until the next pass", c.bead.ID)
	default:
		return "", fmt.Errorf("releasing blocked %q: the store cannot release it conditionally: %w", c.bead.ID, beads.ErrConditionalWriteUnsupported)
	}
}

// releaseStoreBlockedWorkBead clears item's holder and session ties, as
// ReleaseWorkBead does, in one write that carries no status. The write is
// fenced on the snapshot's revision when the store resolves a conditional
// writer; otherwise on its raw blocked status and holder
// (releaseAssignmentFenced over storeStatus). The revision guard is never
// retried on a newer revision, and a store that can fence neither way is
// refused, never written blind.
func (w workAssignment) releaseStoreBlockedWorkBead(item beads.Bead, fallback string, clearDetached bool) (fencedReleaseOutcome, error) {
	store := w.unwrapped()
	if store == nil {
		return fencedReleaseRefused, fmt.Errorf("no work store holds %q", item.ID)
	}
	update, _ := releaseWorkUpdate(item, fallback, clearDetached)
	released, handled, err := releaseWorkAssignmentIfRevisionMatches(store, item, update)
	switch {
	case !handled:
		return releaseAssignmentFenced(store, item, update, storeStatus)
	case err != nil:
		return fencedReleaseRefused, err
	case released:
		return fencedReleaseApplied, nil
	}
	return fencedReleaseChanged, nil
}
