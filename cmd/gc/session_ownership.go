package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// Session ownership: "does this live session own work, so that a demand-class
// decider must not stop it?"
//
// This file is the home of the shared never-stop-an-owner predicate. Today it
// holds one ownership signal — the claim the session stamped on its own bead
// through `gc hook --claim` (beadmeta.CurrentClaimBeadIDMetadataKey) — and is
// wired into the demand-class drain deciders that killed a fresh pool worker
// seconds after it claimed its first step:
//
//   - the not-desired "orphaned" drain (reconcileSessionBeads, !desired &&
//     providerAlive arm), including canceling an in-flight orphaned drain once
//     the claim becomes visible;
//   - the no-wake-reason / idle drain (reconcileSessionBeads, !shouldWake &&
//     alive arm).
//
// Intent-class stops (user suspend or kill, agent removed from config, city
// stop, config drift, max-age, the agent's own drain-ack, execution-stalled)
// are deliberately NOT gated: liveClaimVetoApplies refuses them.
//
// The ownership signal is read LIVE. The claim is written out of process by the
// worker's hook, so the controller's cache (and the demand snapshot built from
// it) can miss it for up to a cache-reconcile interval; that stale negative is
// exactly what drained the worker. The v1.6 epic (ga-uvzj6) grows this into a
// single ownership resolver (claim stamp + assignee identities + gc.session_id)
// enforced by one gate inside every destructive primitive, pinned by the
// decider table test in session_ownership_test.go. Until then, a new
// demand-class decider that can stop a live session should consult
// sessionOwnsLiveClaim and add a row to that table.

// liveClaimVetoApplies reports whether a demand-class drain of info may be
// vetoed by a live claim at all. Only pool-managed (ephemeral) sessions whose
// agent is still configured and not suspended qualify: removing the agent from
// config, or suspending it (agent, rig, or city), is operator intent and must
// still stop the session. Named sessions keep their own suspend-class handling.
func liveClaimVetoApplies(cityPath string, cfg *config.City, info sessionpkg.Info, suspState suspensionstate.State) bool {
	if cfg == nil || !isPoolManagedSessionInfo(info) || isNamedSessionInfo(info) {
		return false
	}
	agentCfg := sessionAgentConfigInfo(cfg, info)
	if agentCfg == nil {
		return false
	}
	return !isAgentEffectivelySuspendedWith(cfg, cityPath, agentCfg, suspState)
}

// sessionOwnsLiveClaim reports whether the session still owns the work bead it
// last claimed through `gc hook --claim`.
//
// It reads the session bead's current_claim_bead_id LIVE (not the tick
// snapshot, not the cache), then reads that work bead LIVE through the same
// residency legs the assigned-work guards use. The claim is held while the
// work bead exists and its own record does not say the claim has left the
// session (claimLeftReason): it is not closed, not released back to the
// queue, not claimed by another session since, and not assigned to an
// identity that is none of the session's own.
//
// The stamp is judged here, when it is read, rather than cleared when the
// claim leaves the session, because a claim can leave through a write gc never
// sees. A worker hands its bead on with `gc bd update <bead> --status=open
// --assignee=<other>`, which passes through to bd, and bd knows nothing of
// sessions: neither this stamp nor the bead's gc.session_id moves, and only
// the assignee says the bead is someone else's now. gc's own release paths do
// clear the stamp (clearSessionCurrentClaim), but no writer can clear it for a
// write it does not make. The work bead is the record of who holds it, and the
// stamp only points at it, so a reader that acts on ownership checks the
// pointer against the bead. `gc hook current` judges the stamp the same way
// (doHookCurrent).
//
// The assignee is compared with every form the session answers to, as the
// caller saw the session (info) and as its bead reads now (claimOwnAssignees).
// A form left out would read the session's own claim as handed off, and a
// demand drain would then stop a session that is working.
//
// Any read error reports the claim as held (owns=true with the error): a
// transient store failure must never be the reason a working session dies.
// claimID is the stamped work bead id ("" when nothing is stamped).
func sessionOwnsLiveClaim(
	cityPath string,
	cfg *config.City,
	store beads.Store,
	sw *SeatWork,
	info sessionpkg.Info,
) (owns bool, claimID string, err error) {
	if store == nil || strings.TrimSpace(info.ID) == "" {
		return false, "", nil
	}
	sessionBead, err := liveBeadRead(store, info.ID)
	if err != nil {
		return true, "", fmt.Errorf("reading session bead %s: %w", info.ID, err)
	}
	claimID = strings.TrimSpace(sessionBead.Metadata[beadmeta.CurrentClaimBeadIDMetadataKey])
	if claimID == "" {
		return false, "", nil
	}
	// The claimed bead is found by id, through the storeref ByID plan: a binding
	// answers alone for an id in its own namespace, so a graph-resident claim
	// (the common one on a split city) never costs a read of the remote work
	// store, even once it is closed and the stamp lingers. The first leg that
	// holds the bead answers for it — ids are unique, so its own state is final
	// — and only NotFound moves on.
	legs := sw.Legs()
	if err := legs.unusable(); err != nil {
		return true, claimID, fmt.Errorf("reading claimed bead %s: %w", claimID, err)
	}
	owner, err := byIDOwnerRowForTopology(byIDResidencyTopology(cityPath, cfg, legs.workStore(), legs.rigs, claimID), claimID)
	if errors.Is(err, beads.ErrNotFound) {
		return false, claimID, nil
	}
	if err != nil {
		return true, claimID, fmt.Errorf("reading claimed bead %s: %w", claimID, err)
	}
	// The resolver's read may be a cache's; the owner is re-read live.
	work, err := liveBeadRead(owner.Store, claimID)
	if errors.Is(err, beads.ErrNotFound) {
		return false, claimID, nil
	}
	if err != nil {
		return true, claimID, fmt.Errorf("reading claimed bead %s: %w", claimID, err)
	}
	own := claimOwnAssignees(info, cfg)
	own = append(own, claimOwnAssignees(sessionInfoFromBead(sessionBead), cfg)...)
	return claimedWorkStillHeldBy(work, info.ID, own), claimID, nil
}

// claimedWorkStillHeldBy is the per-bead half of sessionOwnsLiveClaim: whether
// work, the bead sessionID claimed, is still that session's claim. own lists
// the assignees the session answers to (claimOwnAssignees).
func claimedWorkStillHeldBy(work beads.Bead, sessionID string, own []string) bool {
	return claimLeftReason(work, sessionID, own) == ""
}

// claimLeftReason says why work, a bead sessionID claimed, is no longer that
// session's claim, or returns "" while it still is. The bead's own record
// decides: the claim ended (claimEndedReason), or the bead is assigned to an
// identity that is none of the session's own. That second case is a hand-off,
// which leaves the bead's status and gc.session_id as they were.
//
// own lists the assignees the session answers to (claimOwnAssignees); the
// session's bead id is one of them whether or not own names it. An assignee is
// matched whole and after trimming. In progress with no assignee is still the
// session's claim.
func claimLeftReason(work beads.Bead, sessionID string, own []string) string {
	if why := claimEndedReason(work, sessionID); why != "" {
		return why
	}
	if assignee := strings.TrimSpace(work.Assignee); assignee != "" && assignee != sessionID && !hookClaimHasIdentity(assignee, own) {
		return fmt.Sprintf("it is assigned to %s, which is none of this session's identities", assignee)
	}
	return ""
}

// claimEndedReason says why work, a bead sessionID claimed, is no longer that
// session's claim by its status and gc.session_id alone, or returns "":
//
//   - it is closed;
//   - it was released back to the queue (status open, no assignee);
//   - another session claimed it since (gc.session_id names a different
//     session: claimTakenReason), the stale-stamp fence for a release path
//     that could not clear this session's stamp.
//
// It does not judge the assignee, so a bead handed to another identity has not
// ended here (claimLeftReason judges that). A reader that cannot name every
// form the session answers to, as in-session `gc sling` cannot
// (collectSlingInheritClaims), asks only this.
func claimEndedReason(work beads.Bead, sessionID string) string {
	switch {
	case work.Status == "closed":
		return "it is closed"
	case work.Status == "open" && strings.TrimSpace(work.Assignee) == "":
		return "it was released to the queue (open, with no assignee)"
	}
	return claimTakenReason(work, sessionID)
}

// claimTakenReason says why work, a bead sessionID claimed, has been claimed
// by another session since: its gc.session_id names a different session. It
// returns "" while gc.session_id names sessionID or no session. It holds
// whatever the bead's status, so it also tells a closed claim the session
// finished itself from one it handed on, whose new holder claimed and closed
// it (doHookCurrent).
func claimTakenReason(work beads.Bead, sessionID string) string {
	if owner := strings.TrimSpace(work.Metadata[beadmeta.SessionIDMetadataKey]); owner != "" && owner != sessionID {
		return fmt.Sprintf("session %s has claimed it since (its gc.session_id)", owner)
	}
	return ""
}

// claimOwnAssignees lists every assignee a claim of info's session can carry:
// its bead id, its session name (as recorded and as Info derives it), its alias
// and the aliases it had, its configured named identity, its agent name, its
// template as recorded and as config names that agent now, and every identity
// the assigned-work guards match (sessionAssignmentIdentifiersForConfigInfo),
// each with the legacy workflow-control spelling of a control-dispatcher name
// (hookClaimIdentityCandidates). cfg may be nil; the forms config supplies are
// then left out.
//
// It is wide on purpose, wider than the identities `gc hook --claim` adopts
// work under: a claim can carry a form an earlier build recorded (the pool
// template name, before the claim was recorded under the session's bead id) or
// that the session had before a rename, and a form left out here reads the
// session's own claim as handed off. The cost runs the other way: a bead
// handed to one of these forms (the template's own name, say) still reads as
// the session's.
func claimOwnAssignees(info sessionpkg.Info, cfg *config.City) []string {
	values := []string{info.ID, info.SessionNameMetadata, info.SessionName, info.Alias}
	values = append(values, info.AliasHistory...)
	values = append(values, info.ConfiguredNamedIdentity, info.AgentName, info.Template)
	if agent := sessionAgentConfigInfo(cfg, info); agent != nil {
		values = append(values, agent.QualifiedName())
	}
	if cfg != nil {
		values = append(values, sessionAssignmentIdentifiersForConfigInfo(info, cfg)...)
	}
	return hookClaimIdentityCandidates(values...)
}

// liveBeadRead reads one bead through the store's authoritative live handle,
// bypassing a caching layer (liveReads): without the peel the read would
// silently fall back to the cache, as CachingStore.Get serves the cache first.
func liveBeadRead(store beads.Store, id string) (beads.Bead, error) {
	return liveReads(store).Get(id)
}

// liveRead is a read-only live handle on a store under its wrappers
// (liveReads). It offers reads only, so a wrapper that refuses writes
// (a v2 effect's read-only store) never hands its writable inner store on.
type liveRead struct{ store beads.Store }

// Get reads id through the peeled store's live reader (beads.LiveFor), past
// any cache and any class layer above it.
func (r liveRead) Get(id string) (beads.Bead, error) { return beads.LiveFor(r.store).Get(id) }

// Ready is beads.ReadyLive on the peeled store: its Backing() fast path
// where it has one.
func (r liveRead) Ready(q ...beads.ReadyQuery) ([]beads.Bead, error) {
	return beads.ReadyLive(r.store, q...)
}

// liveReads is store's live read handle under v2's read-only wrappers
// (readOnlyStore, blindWriteRefusingStore: a v2 effect's stores), which do
// not promote their store's live capabilities (Handles, Backing). Each is
// found below any class layer (beads.As), so a class handle over one is
// peeled as the wrapper is, and a class handle over the store itself is read
// through LiveFor, which sees through every class layer: no handle type is
// named, so no handle a peel by hand forgot reads the cache.
func liveReads(store beads.Store) liveRead {
	for {
		if v, ok := beads.As[readOnlyStore](store); ok {
			store = v.Store
			continue
		}
		if v, ok := beads.As[blindWriteRefusingStore](store); ok {
			store = v.inner
			continue
		}
		return liveRead{store: store}
	}
}

// liveClaimVeto runs the ownership check for a demand-class drain decider and
// reports whether the drain must be skipped. It logs once per (session, claim)
// — the decider re-runs every tick while the veto holds — and records a
// kept_open trace each time it fires.
func liveClaimVeto(
	cityPath string,
	cfg *config.City,
	store beads.Store,
	sw *SeatWork,
	info sessionpkg.Info,
	dt *drainTracker,
	name, reason string,
	stdout, stderr io.Writer,
) (vetoed bool, claimID string) {
	owns, claimID, err := sessionOwnsLiveClaim(cityPath, cfg, store, sw, info)
	if !owns {
		if dt != nil {
			dt.clearLiveClaimVeto(info.ID)
		}
		return false, ""
	}
	firstSighting := dt == nil || dt.noteLiveClaimVeto(info.ID, claimID)
	if firstSighting {
		if err != nil {
			fmt.Fprintf(stderr, "session reconciler: keeping '%s' (%s drain skipped): live claim check failed, treating claim as held: %v\n", name, reason, err) //nolint:errcheck
		} else {
			fmt.Fprintf(stdout, "Skipping %s drain for '%s': session holds live claim %s\n", reason, name, claimID) //nolint:errcheck
		}
	}
	return true, claimID
}
