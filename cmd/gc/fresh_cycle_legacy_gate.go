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

// freshCycleDeferral is one session's deferred fresh cycle: the bead it
// waits to cycle onto, when the deferral began, and the last hold.
type freshCycleDeferral struct {
	anchor   string
	since    time.Time
	lastHold string
}

// freshCycleRun is how a fresh cycle that runs is reported: a note on its
// log line, its trace reason, and the fields its trace adds.
type freshCycleRun struct {
	Note   string
	Reason TraceReasonCode
	Detail traceRecordPayload
}

// noteFreshDeferral records a hold of session id's cycle onto anchor at now,
// and reports the deferral and whether it begins a new episode: the first
// hold, or the first onto a different anchor.
func (dt *drainTracker) noteFreshDeferral(id, anchor, hold string, now time.Time) (freshCycleDeferral, bool) {
	if dt == nil {
		return freshCycleDeferral{anchor: anchor, since: now, lastHold: hold}, true
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	if dt.freshDeferrals == nil {
		dt.freshDeferrals = make(map[string]freshCycleDeferral)
	}
	d, ok := dt.freshDeferrals[id]
	first := !ok || d.anchor != anchor
	if first {
		d = freshCycleDeferral{anchor: anchor, since: now}
	}
	d.lastHold = hold
	dt.freshDeferrals[id] = d
	return d, first
}

// freshDeferral is session id's deferred cycle, if one is recorded.
func (dt *drainTracker) freshDeferral(id string) (freshCycleDeferral, bool) {
	if dt == nil {
		return freshCycleDeferral{}, false
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	d, ok := dt.freshDeferrals[id]
	return d, ok
}

// dropFreshDeferral forgets session id's deferred cycle.
func (dt *drainTracker) dropFreshDeferral(id string) {
	if dt == nil {
		return
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	delete(dt.freshDeferrals, id)
}

// clearMissingFreshDeferrals drops the deferral of every session that has
// left the tick's row feed (infoByID, as clearMissingIdleProbes reads it).
func clearMissingFreshDeferrals(dt *drainTracker, infoByID map[string]sessionpkg.Info) {
	if dt == nil {
		return
	}
	dt.mu.Lock()
	defer dt.mu.Unlock()
	for id := range dt.freshDeferrals {
		if _, ok := infoByID[id]; !ok {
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
