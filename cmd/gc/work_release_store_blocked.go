package main

// Store-blocked claims (ga-g7ou82, #7685). A claim its backing store records
// blocked is invisible to every status-filtered read a release makes: bd's
// --status=open omits it, and bd folds it to "open" (keeping "blocked" in
// SourceStatus) where it is read at all, while an event-fed cache row or a
// MemStore carries "blocked" verbatim. Held by a dead seat, such a claim stayed
// assigned to that seat for good.
//
// The release paths whose holder is gone and whose policy admits blocked work
// (releasePolicy.blocked) read those claims apart, at the close-time
// re-read's cost (blockedSeatWork), or take them from the tick's census (the
// dead-assignee sweep, the legacy confirmed-orphan release), and give each
// back under the path's usual guards in one write fenced on the raw blocked
// status and the old holder. The write carries no status: the claim stays
// blocked, with its hold, deferral, dependencies, notes and routing, and only
// its holder and session ties are cleared.

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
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
