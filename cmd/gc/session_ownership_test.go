package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// Ownership veto tests: a pool worker that holds a live claim must never be
// stopped for a demand-class reason (history-orphan-claim.md, invariant I1).
//
// TestOwnershipVetoAcrossDeciders is the decider table the v1.6 shared
// never-stop-an-owner predicate extends: every demand-class decider that can
// stop a live session gets a row, every ownership variant a column, and the
// negative controls (closed claim, released claim, claim owned elsewhere,
// claim handed to another identity, agent removed from config, agent
// suspended) prove the veto is not a blanket keep-alive. Today the rows are
// the deciders sessionOwnsLiveClaim is wired into; add a row whenever a
// decider starts consulting it.

const (
	ownershipPoolTemplate = "claude"
	ownershipWorkerName   = "claude-w1"
	// ownershipOtherIdentity is an assignee that names no form of the worker:
	// the agent a worker hands its bead to.
	ownershipOtherIdentity = "reviewer"
)

// ownershipFailingGetStore fails Get for one armed bead id, standing in for a
// transient backing-store read failure behind the cache.
type ownershipFailingGetStore struct {
	beads.Store
	mu     sync.Mutex
	failID string
}

func (s *ownershipFailingGetStore) arm(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failID = id
}

func (s *ownershipFailingGetStore) Get(id string) (beads.Bead, error) {
	s.mu.Lock()
	failID := s.failID
	s.mu.Unlock()
	if failID != "" && id == failID {
		return beads.Bead{}, errors.New("transient backing read failure")
	}
	return s.Store.Get(id)
}

// ownershipFixture is one live pool worker behind a primed CachingStore. The
// "out of process" writes the worker's `gc hook --claim` makes go straight to
// the backing store, so the controller's cache (and the session snapshot handed
// to the reconciler) stays stale — the Tier C first-run shape.
type ownershipFixture struct {
	env     *reconcilerTestEnv
	backing *beads.MemStore
	reads   *ownershipFailingGetStore
	session beads.Bead // pre-claim snapshot, as the reconciler tick sees it
	work    beads.Bead
	dops    *fakeDrainOps
}

func newOwnershipFixture(t *testing.T) *ownershipFixture {
	t.Helper()
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{Agents: []config.Agent{{Name: ownershipPoolTemplate, MaxActiveSessions: intPtr(4)}}}
	backing := beads.NewMemStore()
	env.store = backing
	session := env.createSessionBead(ownershipWorkerName, ownershipPoolTemplate)
	env.markSessionActive(&session)
	env.setSessionMetadata(&session, map[string]string{poolManagedMetadataKey: "true"})
	if err := env.sp.Start(context.Background(), ownershipWorkerName, runtime.Config{Command: "test-cmd"}); err != nil {
		t.Fatalf("Start(%s): %v", ownershipWorkerName, err)
	}
	if err := env.sp.SetMeta(ownershipWorkerName, "GC_SESSION_ID", session.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}
	work, err := backing.Create(beads.Bead{Title: "do-work", Type: "task"})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	reads := &ownershipFailingGetStore{Store: backing}
	cache := beads.NewCachingStoreForTest(reads, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	env.store = cache
	return &ownershipFixture{env: env, backing: backing, reads: reads, session: session, work: work, dops: newFakeDrainOps()}
}

// claimOutOfProcess is the worker's `gc hook --claim`: the step moves to
// in_progress under the pool route name (an assignee spelling no session
// identity guard matches) and the session bead records current_claim_bead_id.
// Neither write goes through the controller's cache.
func (f *ownershipFixture) claimOutOfProcess(t *testing.T) {
	t.Helper()
	inProgress := "in_progress"
	assignee := ownershipPoolTemplate
	if err := f.backing.Update(f.work.ID, beads.UpdateOpts{Status: &inProgress, Assignee: &assignee}); err != nil {
		t.Fatalf("claim work: %v", err)
	}
	if err := f.backing.SetMetadata(f.work.ID, beadmeta.SessionIDMetadataKey, f.session.ID); err != nil {
		t.Fatalf("stamp gc.session_id: %v", err)
	}
	if err := f.backing.SetMetadata(f.session.ID, beadmeta.CurrentClaimBeadIDMetadataKey, f.work.ID); err != nil {
		t.Fatalf("stamp current_claim_bead_id: %v", err)
	}
}

// reassign is a plain bead write to the claimed bead (`gc bd update <bead>
// --status=<status> --assignee=<assignee>` passes through to bd): the status
// and the assignee move, and nothing touches the bead's gc.session_id or the
// session's current_claim_bead_id, which still name the worker. It is how a
// worker hands its claim to someone else. The write does not go through the
// controller's cache.
func (f *ownershipFixture) reassign(t *testing.T, status, assignee string) {
	t.Helper()
	if err := f.backing.Update(f.work.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatalf("reassign work: %v", err)
	}
	work, err := f.backing.Get(f.work.ID)
	if err != nil {
		t.Fatalf("Get(work): %v", err)
	}
	if got := work.Metadata[beadmeta.SessionIDMetadataKey]; got != f.session.ID {
		t.Fatalf("test premise broken: gc.session_id = %q after the reassignment, want it still %q", got, f.session.ID)
	}
	session, err := f.backing.Get(f.session.ID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if got := session.Metadata[beadmeta.CurrentClaimBeadIDMetadataKey]; got != f.work.ID {
		t.Fatalf("test premise broken: current_claim_bead_id = %q after the reassignment, want it still %q", got, f.work.ID)
	}
}

func (f *ownershipFixture) assertCacheStale(t *testing.T) {
	t.Helper()
	cached, err := f.env.store.Get(f.session.ID)
	if err != nil {
		t.Fatalf("cache Get(session): %v", err)
	}
	if cached.Metadata[beadmeta.CurrentClaimBeadIDMetadataKey] != "" {
		t.Fatal("test premise broken: the cache already sees the out-of-process claim")
	}
}

// beginInFlightOrphanedDrain simulates an orphaned drain begun on an earlier
// tick, before the claim was visible. acked=true also publishes the reconciler
// drain ack (the state the next tick would stop the worker from).
func (f *ownershipFixture) beginInFlightOrphanedDrain(t *testing.T, reason string, acked bool) {
	t.Helper()
	ds := beginDrainForTest(t, f.env.store, f.env.dt, f.session.ID, reason, f.env.clk.Now(), f.env.clk.Now().Add(time.Hour))
	if acked {
		if err := setReconcilerDrainAckMetadata(f.env.sp, ownershipWorkerName, ds); err != nil {
			t.Fatalf("setReconcilerDrainAckMetadata: %v", err)
		}
		if err := f.dops.setDrainAck(ownershipWorkerName); err != nil {
			t.Fatalf("setDrainAck: %v", err)
		}
		ds.ackSet = true
	}
}

// ageBeyondWakeGrace backdates the tick's snapshot of the worker's last wake past
// wakeUndesiredGrace. The fixture wakes the worker on the frozen tick it then
// drops demand on, which is the wake-vs-demand race the INC-003 grace defers; a
// test whose subject is the orphaned drain begin ages the row first. Only the
// snapshot is written, so the cache stays stale as the fixture requires.
func (f *ownershipFixture) ageBeyondWakeGrace() {
	f.session.Metadata["last_woke_at"] = f.env.clk.Now().Add(-wakeUndesiredGrace - time.Minute).UTC().Format(time.RFC3339)
}

// stopObservation reports whether the tick stopped or is stopping the worker,
// and why.
func (f *ownershipFixture) stopObservation(t *testing.T) (bool, string) {
	t.Helper()
	if ds := f.env.dt.get(f.session.ID); ds != nil {
		return true, "drain:" + ds.reason
	}
	b, err := f.backing.Get(f.session.ID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if b.Metadata["state_reason"] == sessionpkg.DrainAckStopPendingReason {
		return true, "stop-pending"
	}
	if b.Status == "closed" {
		return true, "closed"
	}
	if !f.env.sp.IsRunning(ownershipWorkerName) {
		return true, "stopped"
	}
	if ack, _ := f.env.sp.GetMeta(ownershipWorkerName, "GC_DRAIN_ACK"); ack != "" {
		return true, "drain-ack-pending"
	}
	return false, ""
}

// Ownership variants. Each mutates the fixture after the cache was primed.
type ownershipVariant struct {
	name  string
	apply func(t *testing.T, f *ownershipFixture)
	// kept reports whether the worker must survive every demand-class decider.
	kept bool
}

func ownershipVariants() []ownershipVariant {
	return []ownershipVariant{
		{name: "no claim", kept: false, apply: func(*testing.T, *ownershipFixture) {}},
		{name: "live claim, stale cache", kept: true, apply: func(t *testing.T, f *ownershipFixture) {
			f.claimOutOfProcess(t)
			f.assertCacheStale(t)
		}},
		{name: "claim read error", kept: true, apply: func(t *testing.T, f *ownershipFixture) {
			f.claimOutOfProcess(t)
			f.reads.arm(f.work.ID)
		}},
		{name: "claimed bead closed", kept: false, apply: func(t *testing.T, f *ownershipFixture) {
			f.claimOutOfProcess(t)
			if err := f.backing.Close(f.work.ID); err != nil {
				t.Fatalf("Close(work): %v", err)
			}
		}},
		{name: "claim released to queue", kept: false, apply: func(t *testing.T, f *ownershipFixture) {
			f.claimOutOfProcess(t)
			open, none := "open", ""
			if err := f.backing.Update(f.work.ID, beads.UpdateOpts{Status: &open, Assignee: &none}); err != nil {
				t.Fatalf("release work: %v", err)
			}
		}},
		{name: "claim now owned by another session", kept: false, apply: func(t *testing.T, f *ownershipFixture) {
			f.claimOutOfProcess(t)
			if err := f.backing.SetMetadata(f.work.ID, beadmeta.SessionIDMetadataKey, "gc-other-session"); err != nil {
				t.Fatalf("restamp gc.session_id: %v", err)
			}
		}},
		// The hand-off: the worker's stamp and the bead's gc.session_id both
		// still name the worker, and only the assignee says the bead is someone
		// else's now.
		{name: "claim handed off: open, assigned to another identity, gc.session_id still this session's", kept: false, apply: func(t *testing.T, f *ownershipFixture) {
			f.claimOutOfProcess(t)
			f.reassign(t, "open", ownershipOtherIdentity)
		}},
		{name: "claim handed off: in progress, assigned to another identity, gc.session_id still this session's", kept: false, apply: func(t *testing.T, f *ownershipFixture) {
			f.claimOutOfProcess(t)
			f.reassign(t, "in_progress", ownershipOtherIdentity)
		}},
		// No row assigns the claim under a form the assigned-work guards match
		// (the session's bead id, name or alias): those guards decide such a
		// worker before these deciders ask the veto, and an orphaned drain
		// already in flight is then canceled at its ack
		// (cancelSessionDrainForAssignedWorkInfo), not on this tick.
		// TestSessionOwnsLiveClaim pins that the veto reads each such form as
		// the session's own.
		{name: "agent removed from config", kept: false, apply: func(t *testing.T, f *ownershipFixture) {
			f.claimOutOfProcess(t)
			f.env.cfg = &config.City{Agents: []config.Agent{{Name: "other"}}}
		}},
		{name: "agent suspended", kept: false, apply: func(t *testing.T, f *ownershipFixture) {
			f.claimOutOfProcess(t)
			f.env.cfg.Agents[0].Suspended = true
		}},
	}
}

// Demand-class deciders that consult sessionOwnsLiveClaim.
type ownershipDecider struct {
	name  string
	drive func(t *testing.T, f *ownershipFixture)
	// negativeStop is the stop reason expected when the worker is not kept.
	negativeStop string
}

func ownershipDeciders() []ownershipDecider {
	notDesired := func(f *ownershipFixture) {
		f.env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{f.session}, map[string]int{}, f.dops)
	}
	return []ownershipDecider{
		{
			name:         "orphaned drain begin (not-desired live arm)",
			negativeStop: "drain:orphaned",
			drive: func(_ *testing.T, f *ownershipFixture) {
				f.ageBeyondWakeGrace()
				notDesired(f)
			},
		},
		{
			name:         "orphaned drain in flight (tracked, not yet acked)",
			negativeStop: "drain:orphaned",
			drive: func(t *testing.T, f *ownershipFixture) {
				f.beginInFlightOrphanedDrain(t, "orphaned", false)
				notDesired(f)
			},
		},
		{
			name:         "orphaned drain in flight (reconciler ack published)",
			negativeStop: "stop-pending",
			drive: func(t *testing.T, f *ownershipFixture) {
				f.beginInFlightOrphanedDrain(t, "orphaned", true)
				notDesired(f)
			},
		},
		{
			name:         "no-wake-reason drain begin (desired, no wake reason)",
			negativeStop: "drain:no-wake-reason",
			drive: func(_ *testing.T, f *ownershipFixture) {
				f.env.addDesired(ownershipWorkerName, ownershipPoolTemplate, false)
				f.env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{f.session}, map[string]int{}, f.dops)
			},
		},
		{
			name:         "idle drain begin (idle probe authorized idle-stop-pending)",
			negativeStop: "drain:idle",
			drive: func(_ *testing.T, f *ownershipFixture) {
				f.env.setSessionMetadata(&f.session, map[string]string{"sleep_intent": "idle-stop-pending"})
				f.env.addDesired(ownershipWorkerName, ownershipPoolTemplate, false)
				f.env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{f.session}, map[string]int{}, f.dops)
			},
		},
	}
}

func TestOwnershipVetoAcrossDeciders(t *testing.T) {
	for _, decider := range ownershipDeciders() {
		for _, variant := range ownershipVariants() {
			t.Run(decider.name+"/"+variant.name, func(t *testing.T) {
				f := newOwnershipFixture(t)
				variant.apply(t, f)
				decider.drive(t, f)
				stopped, why := f.stopObservation(t)
				if variant.kept && stopped {
					t.Fatalf("worker holding a live claim was stopped (%s); stdout:\n%s\nstderr:\n%s", why, f.env.stdout.String(), f.env.stderr.String())
				}
				if !variant.kept && why != decider.negativeStop {
					t.Fatalf("stop observation = %q (stopped=%v), want %q: the veto must not keep this worker; stdout:\n%s\nstderr:\n%s", why, stopped, decider.negativeStop, f.env.stdout.String(), f.env.stderr.String())
				}
			})
		}
	}
}

// TestOwnershipVeto_LogsOnce: the vetoed decider re-runs every tick; the skip
// is logged once per (session, claim).
func TestOwnershipVeto_LogsOnce(t *testing.T) {
	f := newOwnershipFixture(t)
	f.claimOutOfProcess(t)
	for range 3 {
		f.env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{f.session}, map[string]int{}, f.dops)
	}
	if stopped, why := f.stopObservation(t); stopped {
		t.Fatalf("worker stopped (%s)", why)
	}
	if n := strings.Count(f.env.stdout.String(), "session holds live claim"); n != 1 {
		t.Fatalf("live-claim veto logged %d times over 3 ticks, want 1; stdout:\n%s", n, f.env.stdout.String())
	}
}

// TestOwnershipVeto_InFlightOrphanedDrainCanceledWhenClaimAppears drives the
// exact sequence: tick 1 begins an orphaned drain (claim not yet made), the
// worker claims out of process, tick 2 must cancel the drain instead of
// publishing the ack that stops the worker.
func TestOwnershipVeto_InFlightOrphanedDrainCanceledWhenClaimAppears(t *testing.T) {
	f := newOwnershipFixture(t)
	f.ageBeyondWakeGrace()
	f.env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{f.session}, map[string]int{}, f.dops)
	if ds := f.env.dt.get(f.session.ID); ds == nil || ds.reason != "orphaned" {
		t.Fatalf("tick 1: drain = %+v, want an orphaned drain (test premise)", ds)
	}
	f.claimOutOfProcess(t)
	f.assertCacheStale(t)
	f.env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{f.session}, map[string]int{}, f.dops)
	if stopped, why := f.stopObservation(t); stopped {
		t.Fatalf("tick 2: worker still being stopped (%s) after its claim became live; stdout:\n%s", why, f.env.stdout.String())
	}
}

// TestOwnershipVeto_DeliberateInFlightDrainsNotCanceled: the live-claim lens
// cancels only "orphaned". Intent-class drains already in flight keep going
// even when the session holds a live claim.
func TestOwnershipVeto_DeliberateInFlightDrainsNotCanceled(t *testing.T) {
	for _, reason := range []string{"config-drift", "suspended", executionStalledDrainReason, "user-hold"} {
		t.Run(reason, func(t *testing.T) {
			f := newOwnershipFixture(t)
			f.claimOutOfProcess(t)
			if reason == "user-hold" {
				// A user-hold drain is in flight only while the row holds the
				// intent; without it the drain is released (userHoldDrainReleased).
				f.env.setSessionMetadata(&f.session, map[string]string{
					"held_until":   f.env.clk.Now().Add(100 * time.Hour).UTC().Format(time.RFC3339),
					"sleep_intent": "user-hold",
				})
			}
			f.beginInFlightOrphanedDrain(t, reason, false)
			f.env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{f.session}, map[string]int{}, f.dops)
			if ds := f.env.dt.get(f.session.ID); ds == nil || ds.reason != reason {
				t.Fatalf("in-flight %q drain = %+v, want it untouched by the live-claim veto", reason, ds)
			}
		})
	}
}

func TestLiveClaimDrainReasonCancelable(t *testing.T) {
	for reason, want := range map[string]bool{
		"orphaned":                  true,
		"suspended":                 false,
		"config-drift":              false,
		"no-wake-reason":            false,
		"idle":                      false,
		"user-hold":                 false,
		executionStalledDrainReason: false,
		idleRespawnDrainReason:      false,
	} {
		if got := liveClaimDrainReasonCancelable(reason); got != want {
			t.Errorf("liveClaimDrainReasonCancelable(%q) = %v, want %v", reason, got, want)
		}
	}
}

// TestOwnershipVeto_UserHoldDrainUnaffected: a user suspend (sleep_intent
// user-hold) of a pool worker holding a live claim still drains.
func TestOwnershipVeto_UserHoldDrainUnaffected(t *testing.T) {
	f := newOwnershipFixture(t)
	f.claimOutOfProcess(t)
	heldUntil := f.env.clk.Now().Add(100 * time.Hour).UTC().Format(time.RFC3339)
	f.env.setSessionMetadata(&f.session, map[string]string{
		"held_until":   heldUntil,
		"sleep_intent": "user-hold",
		"state":        "suspended",
	})
	f.env.addDesired(ownershipWorkerName, ownershipPoolTemplate, false)
	f.env.reconcileWithPoolDesiredAndDrainOps([]beads.Bead{f.session}, map[string]int{}, f.dops)
	if ds := f.env.dt.get(f.session.ID); ds == nil || ds.reason != "user-hold" {
		t.Fatalf("drain = %+v, want the user-hold drain to proceed despite the live claim", ds)
	}
}

// TestOwnershipVeto_MaxSessionAgeUnaffected: max-session-age is intent-class
// and still stops a pool worker holding a live claim.
func TestOwnershipVeto_MaxSessionAgeUnaffected(t *testing.T) {
	f := newOwnershipFixture(t)
	f.env.cfg.Agents[0].MaxSessionAge = "5h"
	f.claimOutOfProcess(t)
	f.env.setSessionMetadata(&f.session, map[string]string{
		"creation_complete_at": f.env.clk.Now().Add(-6 * time.Hour).UTC().Format(time.RFC3339),
	})
	f.env.addDesired(ownershipWorkerName, ownershipPoolTemplate, false)
	tr := newMaxSessionAgeTracker()
	tr.setConfig(ownershipWorkerName, 5*time.Hour, 0)
	f.env.maxAgeReconcile([]beads.Bead{f.session}, tr)
	if f.env.sp.IsRunning(ownershipWorkerName) {
		t.Fatalf("max-session-age must still stop a pool worker holding a live claim; stdout:\n%s\nstderr:\n%s", f.env.stdout.String(), f.env.stderr.String())
	}
}

func TestSessionOwnsLiveClaim(t *testing.T) {
	t.Run("nothing stamped", func(t *testing.T) {
		f := newOwnershipFixture(t)
		owns, claimID, err := sessionOwnsLiveClaim("", f.env.cfg, f.env.store, testSeatWork("", f.env.cfg, f.env.store, nil), f.env.sessionInfo(f.session.ID))
		if owns || claimID != "" || err != nil {
			t.Fatalf("sessionOwnsLiveClaim = (%v, %q, %v), want (false, \"\", nil)", owns, claimID, err)
		}
	})
	t.Run("stamped claim invisible to cache is read live", func(t *testing.T) {
		f := newOwnershipFixture(t)
		f.claimOutOfProcess(t)
		f.assertCacheStale(t)
		owns, claimID, err := sessionOwnsLiveClaim("", f.env.cfg, f.env.store, testSeatWork("", f.env.cfg, f.env.store, nil), f.env.sessionInfo(f.session.ID))
		if !owns || claimID != f.work.ID || err != nil {
			t.Fatalf("sessionOwnsLiveClaim = (%v, %q, %v), want (true, %q, nil)", owns, claimID, err, f.work.ID)
		}
	})
	t.Run("session bead read error fails safe", func(t *testing.T) {
		f := newOwnershipFixture(t)
		f.reads.arm(f.session.ID)
		owns, _, err := sessionOwnsLiveClaim("", f.env.cfg, f.env.store, testSeatWork("", f.env.cfg, f.env.store, nil), f.env.sessionInfo(f.session.ID))
		if !owns || err == nil {
			t.Fatalf("sessionOwnsLiveClaim = (%v, %v), want claim held with the read error", owns, err)
		}
	})
	t.Run("claimed bead missing", func(t *testing.T) {
		f := newOwnershipFixture(t)
		if err := f.backing.SetMetadata(f.session.ID, beadmeta.CurrentClaimBeadIDMetadataKey, "gc-missing"); err != nil {
			t.Fatal(err)
		}
		owns, claimID, err := sessionOwnsLiveClaim("", f.env.cfg, f.env.store, testSeatWork("", f.env.cfg, f.env.store, nil), f.env.sessionInfo(f.session.ID))
		if owns || claimID != "gc-missing" || err != nil {
			t.Fatalf("sessionOwnsLiveClaim = (%v, %q, %v), want (false, gc-missing, nil)", owns, claimID, err)
		}
	})
	// The hand-off (`gc bd update <bead> --status=open --assignee=<other>`)
	// clears neither the session's stamp nor the bead's gc.session_id, so the
	// assignee is the only record that the bead left the session.
	for _, status := range []string{"open", "in_progress"} {
		t.Run("claim handed to another identity is not owned ("+status+")", func(t *testing.T) {
			f := newOwnershipFixture(t)
			f.claimOutOfProcess(t)
			f.reassign(t, status, ownershipOtherIdentity)
			owns, claimID, err := sessionOwnsLiveClaim("", f.env.cfg, f.env.store, testSeatWork("", f.env.cfg, f.env.store, nil), f.env.sessionInfo(f.session.ID))
			if owns || claimID != f.work.ID || err != nil {
				t.Fatalf("sessionOwnsLiveClaim = (%v, %q, %v), want (false, %q, nil): the bead is assigned to %q, which is none of the session's identities", owns, claimID, err, f.work.ID, ownershipOtherIdentity)
			}
		})
	}
	// Every form the session answers to is still its own claim, whatever the
	// status: a bead it left open under its own name is its work to pick up.
	t.Run("claim under each of the session's own identities is owned", func(t *testing.T) {
		const alias, priorAlias = "rig/claude-nux", "rig/claude-slit"
		own := map[string]func(f *ownershipFixture) string{
			"session bead id":           func(f *ownershipFixture) string { return f.session.ID },
			"session name":              func(*ownershipFixture) string { return ownershipWorkerName },
			"alias":                     func(*ownershipFixture) string { return alias },
			"prior alias":               func(*ownershipFixture) string { return priorAlias },
			"pool route name":           func(*ownershipFixture) string { return ownershipPoolTemplate },
			"no assignee, in progress":  func(*ownershipFixture) string { return "" },
			"legacy control-plane name": func(*ownershipFixture) string { return "rig/workflow-control" },
		}
		for name, assignee := range own {
			for _, status := range []string{"open", "in_progress"} {
				if name == "no assignee, in progress" && status == "open" {
					continue // open with no assignee is the released claim
				}
				t.Run(name+"/"+status, func(t *testing.T) {
					f := newOwnershipFixture(t)
					f.env.setSessionMetadata(&f.session, map[string]string{"alias": alias, "alias_history": priorAlias})
					if name == "legacy control-plane name" {
						f.env.setSessionMetadata(&f.session, map[string]string{"alias": "rig/control-dispatcher"})
					}
					f.claimOutOfProcess(t)
					f.reassign(t, status, assignee(f))
					owns, claimID, err := sessionOwnsLiveClaim("", f.env.cfg, f.env.store, testSeatWork("", f.env.cfg, f.env.store, nil), f.env.sessionInfo(f.session.ID))
					if !owns || claimID != f.work.ID || err != nil {
						t.Fatalf("sessionOwnsLiveClaim = (%v, %q, %v), want (true, %q, nil): assignee %q is the session's own", owns, claimID, err, f.work.ID, assignee(f))
					}
				})
			}
		}
	})
}

// TestClaimedWorkStillHeldBy is the per-bead rule on its own: the bead's
// record decides, and each way a claim leaves a session is one row.
func TestClaimedWorkStillHeldBy(t *testing.T) {
	const session = "gc-sess-1"
	own := []string{session, "worker-1", "rig/worker"}
	for _, tc := range []struct {
		name     string
		status   string
		assignee string
		stamp    string // gc.session_id on the work bead
		want     bool
	}{
		{name: "in progress under the session id", status: "in_progress", assignee: session, stamp: session, want: true},
		{name: "in progress under another own form", status: "in_progress", assignee: "rig/worker", stamp: session, want: true},
		{name: "in progress under an own form, no stamp", status: "in_progress", assignee: "worker-1", want: true},
		{name: "in progress with no assignee", status: "in_progress", stamp: session, want: true},
		{name: "open under an own form", status: "open", assignee: "worker-1", stamp: session, want: true},
		{name: "assignee compared after trimming", status: "in_progress", assignee: " worker-1 ", stamp: session, want: true},
		{name: "closed", status: "closed", assignee: session, stamp: session},
		{name: "released to the queue", status: "open", stamp: session},
		{name: "claimed by another session since", status: "in_progress", assignee: "worker-1", stamp: "gc-sess-2"},
		{name: "handed to another identity, open", status: "open", assignee: "rig/reviewer", stamp: session},
		{name: "handed to another identity, in progress", status: "in_progress", assignee: "rig/reviewer", stamp: session},
		{name: "handed to another identity, no stamp", status: "open", assignee: "rig/reviewer"},
		{name: "an own form is matched whole, not by prefix", status: "in_progress", assignee: "worker-10", stamp: session},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := beads.Bead{ID: "gc-work-1", Status: tc.status, Assignee: tc.assignee, Metadata: map[string]string{}}
			if tc.stamp != "" {
				work.Metadata[beadmeta.SessionIDMetadataKey] = tc.stamp
			}
			if got := claimedWorkStillHeldBy(work, session, own); got != tc.want {
				t.Fatalf("claimedWorkStillHeldBy(status=%q assignee=%q gc.session_id=%q) = %v, want %v", tc.status, tc.assignee, tc.stamp, got, tc.want)
			}
		})
	}
	// The session's bead id is its own form even when the caller's list
	// leaves it out.
	if !claimedWorkStillHeldBy(beads.Bead{Status: "in_progress", Assignee: session}, session, nil) {
		t.Fatal("a claim assigned to the session's own bead id read as handed off")
	}
}

// TestClaimOwnAssignees pins the assignee forms a session's claim can carry.
// It is wide on purpose: a form left out reads the session's own claim as
// handed off, and a demand drain then stops a session that is working.
func TestClaimOwnAssignees(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Dir: "rig", MaxActiveSessions: intPtr(4), Namepool: "names.txt"}}}
	// A namepool member as its row records it: the template qualified, and the
	// agent name, like the alias, the member's own name.
	info := sessionpkg.Info{
		ID:                  "gc-sess-1",
		SessionNameMetadata: "worker-gc-sess-1",
		Alias:               "rig/nux",
		AliasHistory:        []string{"rig/slit"},
		AgentName:           "rig/nux",
		Template:            "rig/worker",
		PoolManaged:         true,
	}
	for _, c := range []struct {
		name string
		cfg  *config.City
	}{{name: "with config", cfg: cfg}, {name: "without config", cfg: nil}} {
		t.Run(c.name, func(t *testing.T) {
			got := claimOwnAssignees(info, c.cfg)
			for _, w := range []string{"gc-sess-1", "worker-gc-sess-1", "rig/nux", "rig/slit", "rig/worker"} {
				if !containsString(got, w) {
					t.Errorf("claimOwnAssignees = %v, want it to include %q", got, w)
				}
			}
			if containsString(got, "") {
				t.Errorf("claimOwnAssignees = %v, want no empty form: a bead with no assignee is judged by its status", got)
			}
		})
	}
	// A row that names its agent only in common_name: the template is the
	// agent as config names it, a form only config supplies.
	legacyRow := sessionpkg.Info{ID: "gc-sess-3", CommonName: "rig/worker"}
	if got := claimOwnAssignees(legacyRow, cfg); !containsString(got, "rig/worker") {
		t.Errorf("claimOwnAssignees(with config) = %v, want the agent's qualified name config resolves", got)
	}
	if got := claimOwnAssignees(legacyRow, nil); containsString(got, "rig/worker") {
		t.Errorf("claimOwnAssignees(without config) = %v, want no form config would have had to supply", got)
	}
	// A control-dispatcher session also answers to its legacy workflow-control
	// name: `gc hook --claim` adopts work assigned under it.
	legacy := claimOwnAssignees(sessionpkg.Info{ID: "gc-sess-2", Alias: "rig/control-dispatcher"}, nil)
	if !containsString(legacy, "rig/workflow-control") {
		t.Errorf("claimOwnAssignees = %v, want the legacy workflow-control form of the alias", legacy)
	}
}

// ownershipCountingStore counts Get calls, to pin how many store reads one
// live-claim check costs.
type ownershipCountingStore struct {
	beads.Store
	mu   sync.Mutex
	gets int
}

func (s *ownershipCountingStore) Get(id string) (beads.Bead, error) {
	s.mu.Lock()
	s.gets++
	s.mu.Unlock()
	return s.Store.Get(id)
}

func (s *ownershipCountingStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

// TestSessionOwnsLiveClaim_StopsAtFoundBead: the first residency leg that
// holds the claimed bead answers for it. A finished worker whose stamp still
// names a closed (or released, or re-owned) bead must not fan the read out to
// every other leg on every tick — that was 1+2R bd subprocesses per check on a
// city with R rigs. Only a NotFound moves on to the next leg.
func TestSessionOwnsLiveClaim_StopsAtFoundBead(t *testing.T) {
	city := &ownershipCountingStore{Store: beads.NewMemStore()}
	rigA := &ownershipCountingStore{Store: beads.NewMemStore()}
	rigB := &ownershipCountingStore{Store: beads.NewMemStore()}
	rigStores := map[string]beads.Store{"alpha": rigA, "beta": rigB}
	cfg := &config.City{
		Agents: []config.Agent{{Name: ownershipPoolTemplate, Scope: "city", MaxActiveSessions: intPtr(4)}},
		Rigs:   []config.Rig{{Name: "alpha", Path: t.TempDir(), Prefix: "ra"}, {Name: "beta", Path: t.TempDir(), Prefix: "rb"}},
	}

	session, err := city.Create(beads.Bead{
		Title:  ownershipWorkerName,
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":         ownershipWorkerName,
			"template":             ownershipPoolTemplate,
			"state":                "active",
			poolManagedMetadataKey: "true",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := sessionFrontDoor(city).Get(session.ID)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name     string
		mutate   func(t *testing.T, work beads.Bead)
		wantHeld bool
	}{
		{name: "closed", mutate: func(t *testing.T, work beads.Bead) {
			if err := city.Close(work.ID); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "released", mutate: func(t *testing.T, work beads.Bead) {
			open, none := "open", ""
			if err := city.Update(work.ID, beads.UpdateOpts{Status: &open, Assignee: &none}); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "owned by another session", mutate: func(t *testing.T, work beads.Bead) {
			if err := city.SetMetadata(work.ID, beadmeta.SessionIDMetadataKey, "gc-other"); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "handed to another identity", mutate: func(t *testing.T, work beads.Bead) {
			open, other := "open", ownershipOtherIdentity
			if err := city.Update(work.ID, beads.UpdateOpts{Status: &open, Assignee: &other}); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "held", wantHeld: true, mutate: func(*testing.T, beads.Bead) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inProgress, assignee := "in_progress", ownershipPoolTemplate
			work, err := city.Create(beads.Bead{Title: "do-work", Type: "task"})
			if err != nil {
				t.Fatal(err)
			}
			if err := city.Update(work.ID, beads.UpdateOpts{Status: &inProgress, Assignee: &assignee}); err != nil {
				t.Fatal(err)
			}
			if err := city.SetMetadata(work.ID, beadmeta.SessionIDMetadataKey, session.ID); err != nil {
				t.Fatal(err)
			}
			if err := city.SetMetadata(session.ID, beadmeta.CurrentClaimBeadIDMetadataKey, work.ID); err != nil {
				t.Fatal(err)
			}
			tc.mutate(t, work)

			cityBefore, aBefore, bBefore := city.count(), rigA.count(), rigB.count()
			held, claimID, err := sessionOwnsLiveClaim("", cfg, city, testSeatWork("", cfg, city, rigStores), info)
			if err != nil || claimID != work.ID || held != tc.wantHeld {
				t.Fatalf("sessionOwnsLiveClaim = (%v, %q, %v), want (%v, %q, nil)", held, claimID, err, tc.wantHeld, work.ID)
			}
			if got := city.count() - cityBefore; got != 2 {
				t.Errorf("city store Gets = %d, want 2 (session bead + claimed bead)", got)
			}
			if got := rigA.count() - aBefore + rigB.count() - bBefore; got != 0 {
				t.Errorf("rig store Gets = %d, want 0: the claimed bead was already found in the city leg", got)
			}
		})
	}

	// The claimed bead is found by id (storeref ByID): past the city leg, only
	// the rig whose prefix covers the id is read.
	t.Run("not found in city leg moves on to the rig whose prefix covers it", func(t *testing.T) {
		if err := city.SetMetadata(session.ID, beadmeta.CurrentClaimBeadIDMetadataKey, "ra-elsewhere"); err != nil {
			t.Fatal(err)
		}
		aBefore, bBefore := rigA.count(), rigB.count()
		held, _, err := sessionOwnsLiveClaim("", cfg, city, testSeatWork("", cfg, city, rigStores), info)
		if held || err != nil {
			t.Fatalf("sessionOwnsLiveClaim = (%v, %v), want not held", held, err)
		}
		if rigA.count() == aBefore || rigB.count() != bBefore {
			t.Fatalf("rig reads for a claim missing from the city leg: alpha +%d, beta +%d; want alpha only", rigA.count()-aBefore, rigB.count()-bBefore)
		}
	})
}
