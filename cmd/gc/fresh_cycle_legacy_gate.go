package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// The legacy reconciler's fresh-cycle boundary gate (ga-3795tj): after the
// bead guards let a fresh-mode cycle run, the session's routed leaf is read
// for its turn boundary, and a hold defers the cycle to a later tick. The
// drain tracker keeps each deferred session's episode in memory, so the
// deferral logs once and the cycle that ends it names how long it waited.
// An episode spans consecutive ticks whose gate held the cycle onto one
// bead: a tick whose feed carries the session and ends without that hold
// ends it (sweepFreshDeferrals), whatever kept the gate from holding it (a
// bead guard deferred the cycle, the session claimed the bead itself, the
// assignment moved or was withdrawn, the cycle ran). A tick whose feed does
// not carry the session never reaches its gate, so it leaves the episode as
// it was: the control-dispatcher tick reconciles a feed filtered to its own
// sessions between the patrol ticks that read the hold. So the bound a cycle
// is forced at counts only time the boundary held it.

// freshDeferralAbsentRetention bounds how long a deferral survives, unheld,
// for a session absent from the reconcile feed. As for
// drainSkipAbsentRetention, absence alone does not mean the session is gone;
// the retention only has to outlive the patrol interval between full ticks
// while still pruning the deferral of a session that closed while held.
const freshDeferralAbsentRetention = drainSkipAbsentRetention

// freshCycleDeferral is one session's deferred fresh cycle: the bead it
// waits to cycle onto, when the deferral began, and the last hold.
type freshCycleDeferral struct {
	anchor   string
	since    time.Time
	lastHold string
}

// legacyFreshDeferral is a session's deferred cycle in the drain tracker,
// when the gate last held it, and whether it held it on the tick under way.
type legacyFreshDeferral struct {
	freshCycleDeferral
	heldAt       time.Time
	heldThisTick bool
}

// freshCycleRun is how a fresh cycle that runs is reported: a note on its
// log line, its trace reason, and the fields its trace adds.
type freshCycleRun struct {
	Note   string
	Reason TraceReasonCode
	Detail traceRecordPayload
}

// noteFreshDeferral records the tick's hold of session id's cycle onto
// anchor at now, and reports the deferral and whether it begins a new
// episode: the first hold, or the first onto a different anchor.
func (dt *drainTracker) noteFreshDeferral(id, anchor, hold string, now time.Time) (freshCycleDeferral, bool) {
	if dt == nil {
		return freshCycleDeferral{anchor: anchor, since: now, lastHold: hold}, true
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	if dt.freshDeferrals == nil {
		dt.freshDeferrals = make(map[string]legacyFreshDeferral)
	}
	d, ok := dt.freshDeferrals[id]
	first := !ok || d.anchor != anchor
	if first {
		d = legacyFreshDeferral{freshCycleDeferral: freshCycleDeferral{anchor: anchor, since: now}}
	}
	d.lastHold, d.heldAt, d.heldThisTick = hold, now, true
	dt.freshDeferrals[id] = d
	return d.freshCycleDeferral, first
}

// freshDeferral is session id's deferred cycle, if one is recorded.
func (dt *drainTracker) freshDeferral(id string) (freshCycleDeferral, bool) {
	if dt == nil {
		return freshCycleDeferral{}, false
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	d, ok := dt.freshDeferrals[id]
	return d.freshCycleDeferral, ok
}

// sweepFreshDeferrals runs as a tick finishes, over the sessions its feed
// carried (present). A deferral the gate held on the tick is readied for
// the next tick's gate. One whose session the feed carried without a hold
// ends. One whose session the feed did not carry is kept, since the tick
// never reached its gate, until it has gone unheld for longer than
// freshDeferralAbsentRetention.
func (dt *drainTracker) sweepFreshDeferrals(present map[string]sessionpkg.Info, now time.Time) {
	if dt == nil {
		return
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	for id, d := range dt.freshDeferrals {
		_, inFeed := present[id]
		switch {
		case d.heldThisTick:
			d.heldThisTick = false
			dt.freshDeferrals[id] = d
		case inFeed, now.Sub(d.heldAt) > freshDeferralAbsentRetention:
			delete(dt.freshDeferrals, id)
		}
	}
}

// legacyFreshCycleHeld reads session name's turn boundary on sp's routed
// leaf within ctx and the fence bound, and reports whether it holds the
// cycle from prevBead onto newBead. A hold records the deferral, logs a new
// one once to stdout and traces every tick; no hold returns how the cycle
// that runs is reported. A cycle held on newBead for longer than bound
// (freshCycleBound) is forced: it reads nothing and runs.
func legacyFreshCycleHeld(ctx context.Context, dt *drainTracker, sp runtime.Provider, info sessionpkg.Info, tp TemplateParams, name, prevBead, newBead string, bound time.Duration, now time.Time, stdout io.Writer, trace *sessionReconcilerTraceCycle) (bool, freshCycleRun) {
	if d, ok := dt.freshDeferral(info.ID); ok && d.anchor == newBead && now.Sub(d.since) > bound {
		note, detail := freshCycleForced(now.Sub(d.since), bound, d.lastHold)
		return false, freshCycleRun{Note: note, Reason: TraceReasonFreshCycleForced, Detail: detail}
	}
	leaf, _, _ := runtime.ResolveBackend(sp, name)
	readCtx, cancel := context.WithTimeout(ctx, fenceProbeTimeout)
	defer cancel()
	hold := freshCycleHold(readFreshCycleBoundary(readCtx, leaf, name), freshPromptDeclared(tp))
	if hold == "" {
		run := freshCycleRun{Reason: TraceReasonFreshCycle}
		if d, ok := dt.freshDeferral(info.ID); ok && d.anchor == newBead {
			run.Note = fmt.Sprintf(" after %s deferred (%s)", now.Sub(d.since), d.lastHold)
		}
		return false, run
	}
	d, first := dt.noteFreshDeferral(info.ID, newBead, hold, now)
	if first && stdout != nil {
		fmt.Fprintf(stdout, "Deferred fresh-mode cycle for '%s' (%s → %s): %s; forcing after %s\n", name, prevBead, newBead, hold, bound) //nolint:errcheck
	}
	if trace != nil {
		outcome := TraceOutcomeDeferredActive
		if hold == freshHoldPendingInteraction {
			outcome = TraceOutcomeDeferredPending
		}
		trace.RecordDecision(TraceSiteReconcilerBeadReassignCycle, TraceReasonFreshCycle, outcome, tp.TemplateName, name, traceRecordPayload{
			"previous_bead_id": prevBead,
			"new_bead_id":      newBead,
			"hold":             hold,
			"held_for":         now.Sub(d.since).String(),
		})
	}
	return true, freshCycleRun{}
}
