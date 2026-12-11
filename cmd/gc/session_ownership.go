package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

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
// The orphaned drain also keeps a seat an agent heartbeat holds
// (heartbeatKeepsUndesiredSeat, #6173): the held seat is excluded from new
// work, so the desired set stops holding it, but the heartbeat says the run on
// it is still going.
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

// heartbeatKeepsUndesiredSeat reports whether an agent heartbeat
// (Disposition.HeartbeatHeld) keeps info, a live seat the desired set no
// longer holds, from its orphaned drain. Its scope is the live-claim veto's
// (liveClaimVetoApplies): removing the agent from config or suspending it
// still drains the seat.
func heartbeatKeepsUndesiredSeat(cityPath string, cfg *config.City, info sessionpkg.Info, suspState suspensionstate.State, now time.Time) bool {
	return heartbeatHoldsConfiguredPoolSeat(cfg, info, now) &&
		liveClaimVetoApplies(cityPath, cfg, info, suspState)
}

// heartbeatHoldsConfiguredPoolSeat is the pure half of
// heartbeatKeepsUndesiredSeat, without the suspension read: an agent heartbeat
// holds info, a pool-managed, non-named seat whose agent is configured. A hold
// beside an operator's sleep reason (Disposition.Reason: user-hold, killed,
// city-stop) is the operator's, not a heartbeat, even with no sleep_intent. The
// v2 decide uses it alone, because its allocation already classifies a
// suspended agent's, rig's or city's seat as a suspended drain, never an
// orphaned one.
func heartbeatHoldsConfiguredPoolSeat(cfg *config.City, info sessionpkg.Info, now time.Time) bool {
	if cfg == nil || !isPoolManagedSessionInfo(info) || isNamedSessionInfo(info) || sessionAgentConfigInfo(cfg, info) == nil {
		return false
	}
	d := sessionpkg.DispositionOfInfo(info)
	return d.HeartbeatHeld(now) && d.Reason == ""
}

// heartbeatHeldUntil is info's heartbeat hold read off its Disposition, in the
// form `gc runtime heartbeat` prints, for the heartbeat keep's traces.
func heartbeatHeldUntil(info sessionpkg.Info) string {
	return sessionpkg.DispositionOfInfo(info).Heartbeat.UTC().Format(time.RFC3339)
}

// sessionOwnsLiveClaim reports whether the session still owns the work bead it
// last claimed through `gc hook --claim`.
//
// It reads the session bead's current_claim_bead_id LIVE (not the tick
// snapshot, not the cache), then reads that work bead LIVE through the same
// residency legs the assigned-work guards use. The claim is held when the
// work bead exists and is not closed, unless the bead itself says the claim is
// gone:
//
//   - it was released back to the queue (status open, no assignee), or
//   - another session claimed it since (gc.session_id names a different
//     session) — the stale-stamp fence for a release path that could not clear
//     this session's stamp.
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
	held := claimedWorkStillHeldBy(work, info.ID)
	return held, claimID, nil
}

// claimedWorkStillHeldBy is the per-bead half of sessionOwnsLiveClaim.
func claimedWorkStillHeldBy(work beads.Bead, sessionID string) bool {
	if work.Status == "closed" {
		return false
	}
	if work.Status == "open" && strings.TrimSpace(work.Assignee) == "" {
		return false
	}
	if owner := strings.TrimSpace(work.Metadata[beadmeta.SessionIDMetadataKey]); owner != "" && owner != sessionID {
		return false
	}
	return true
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
