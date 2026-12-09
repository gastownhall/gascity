package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// freshBoundaryLeaf is the sim's runtime with a pane its tests script: busy
// shows a turn on every live session's screen, background reports work
// running in the background of every live session's prompt, and
// indeterminate shows neither a turn nor a prompt it recognizes.
type freshBoundaryLeaf struct {
	*simProvider
	busy          atomic.Bool
	background    atomic.Bool
	indeterminate atomic.Bool
}

// HasBackgroundWork reports background unless the session is missing.
func (l *freshBoundaryLeaf) HasBackgroundWork(name string) (bool, error) {
	l.mu.Lock()
	_, live := l.rts[name]
	l.mu.Unlock()
	if !live {
		return false, runtime.ErrSessionNotFound
	}
	return l.background.Load(), nil
}

// SnapshotIdle reads a live session idle unless busy or indeterminate; a
// missing one errs.
func (l *freshBoundaryLeaf) SnapshotIdle(name string) (bool, error) {
	l.mu.Lock()
	_, live := l.rts[name]
	l.mu.Unlock()
	switch {
	case !live:
		return false, runtime.ErrSessionNotFound
	case l.indeterminate.Load():
		return false, runtime.ErrIdleIndeterminate
	}
	return !l.busy.Load(), nil
}

// freshBoundarySim is freshSim on a freshBoundaryLeaf whose pane starts
// busy as set.
func freshBoundarySim(t *testing.T, old beads.Bead, busy bool) (*sim, *freshBoundaryLeaf) {
	t.Helper()
	var leaf *freshBoundaryLeaf
	s := freshSimWith(t, simOpts{leaf: func(sp *simProvider) runtime.Provider {
		leaf = &freshBoundaryLeaf{simProvider: sp}
		leaf.busy.Store(busy)
		return leaf
	}}, old)
	return s, leaf
}

// closedOldBead is gc-1's previous bead, closed after it woke, so the
// previous-bead defer lets the cycle run.
func closedOldBead() beads.Bead {
	return beads.Bead{ID: "gw-old", Title: "done", Type: "task", Status: "closed", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker", "closed_at": rowAt(-time.Hour)}}
}

// freshCycleRounds counts the sim's fresh-cycle effects, and those refused
// with cause.
func freshCycleRounds(s *sim, cause string) (cycles, refused int) {
	for _, r := range s.round {
		if r.it.Reason == decideFreshCycle {
			cycles++
			if r.res.Outcome == settledRefused && r.res.Cause == cause {
				refused++
			}
		}
	}
	return cycles, refused
}

// simKills is how many runtimes the sim's effects stopped.
func simKills(s *sim) int {
	s.sp.mu.Lock()
	defer s.sp.mu.Unlock()
	return len(s.sp.kills)
}

// TestFreshCycleV2DefersWhileBusy (ga-3795tj AC-1): under the v2
// reconciler a live fresh-mode row whose routed leaf reads a turn running
// is not stopped when a reassign makes its cycle due: the effect refuses
// the first proposal on its boundary read, which opens the hold, and while
// the lane reads the turn running the arm proposes nothing more. The row
// stays on its previous bead however long the turn runs; the first pass
// after the leaf reads idle cycles it onto the new bead.
func TestFreshCycleV2DefersWhileBusy(t *testing.T) {
	s, leaf := freshBoundarySim(t, closedOldBead(), true)
	for range 10 {
		s.settle()
		s.advance(simPatrol)
	}
	cycles, busy := freshCycleRounds(s, causeFreshCycleBusy)
	if kills := simKills(s); cycles != 1 || busy != 1 || kills != 0 || s.gc1()[session.CurrentBeadIDKey] != "gw-old" {
		t.Fatalf("fresh cycles %d (busy refusals %d), kills %d, row %v; want one cycle refused busy, then held on gw-old while the turn runs", cycles, busy, kills, s.gc1())
	}
	leaf.busy.Store(false)
	s.settle()
	if kills := simKills(s); kills != 1 {
		t.Fatalf("kills %d on the first pass after the leaf read idle, want the cycle", kills)
	}
	for range 4 {
		s.settle()
		s.advance(simPatrol)
	}
	if b, _ := s.legs[0].backing.Get("gc-1"); simKills(s) != 1 || b.Metadata[session.CurrentBeadIDKey] != "gw-new" || !s.livePane(b) {
		t.Fatalf("kills %d, row %v; want one cycle onto gw-new", simKills(s), b.Metadata)
	}
	s.noViolations(t)
}

// TestFreshCycleV2BusyBoundaryRefuses (ga-3795tj AC-1): the stop verb's
// first section refuses a fresh cycle whose boundary read shows a turn
// running, with cause fresh-cycle-busy and the hold named, and writes
// nothing; the cycle's stop asks for that read.
func TestFreshCycleV2BusyBoundaryRefuses(t *testing.T) {
	busy := freshBoundaryReading{Source: freshBoundarySnapshot, First: freshPaneLook{State: contentBusy}}
	v := txView{It: intent{Kind: intentStop, Reason: decideFreshCycle}, World: &World{}, Fence: txFence{FreshBoundary: &busy}}
	step := stopDecideAfterProbe(v, freshCyclePrev{none: true, anchorLive: true}, nil)
	var held *freshCycleHeldError
	if step.Refuse != causeFreshCycleBusy || !errors.As(step.Err, &held) || held.Hold != freshHoldTurnRunning || step.writes() {
		t.Fatalf("step = %+v, want a fresh-cycle-busy refusal naming %q", step, freshHoldTurnRunning)
	}
	if n := stopNeeds(&World{}, intent{Kind: intentStop, Reason: decideFreshCycle}); !n.FreshBoundary {
		t.Fatal("the fresh cycle's stop does not read its boundary")
	}
}

// freshLegacyWork is the bead the legacy repro session is reassigned to.
var freshLegacyWork = beads.Bead{ID: "wb-B", Title: "next", Type: "task", Status: "in_progress", Assignee: "witness"}

// freshLegacyEnv is freshCycleReproEnv on wb-A, with its runtime behind a
// tmux profile whose pane shows a turn while busy is set.
func freshLegacyEnv(t *testing.T, busy bool) (*restartRequestTestEnv, beads.Bead, string, runtime.Provider) {
	t.Helper()
	env, row, name := freshCycleReproEnv(t, map[string]string{session.CurrentBeadIDKey: "wb-A"})
	env.sp.ScreenTurnRunning = map[string]bool{name: busy}
	return env, row, name, runtime.NewFakeProfile(runtime.ProfileTmux, runtime.FullFake{Fake: env.sp})
}

// freshLegacyTick runs one traced legacy tick over the session's stored
// row on sp, its assigned work freshLegacyWork.
func freshLegacyTick(t *testing.T, env *restartRequestTestEnv, sp runtime.Provider, row beads.Bead, trace *sessionReconcilerTraceCycle) {
	t.Helper()
	freshLegacyTickWith(t, env, sp, row, trace, freshLegacyWork)
}

// freshLegacyTickWith is freshLegacyTick with work as the tick's assigned
// work.
func freshLegacyTickWith(t *testing.T, env *restartRequestTestEnv, sp runtime.Provider, row beads.Bead, trace *sessionReconcilerTraceCycle, work beads.Bead) {
	t.Helper()
	cur, err := env.store.Get(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsTraced(
		context.Background(), env.city, []beads.Bead{cur}, env.desiredState, cfgNames, env.cfg, sp, env.store,
		nil, []beads.Bead{work}, nil, nil, env.dt, map[string]int{"witness": 1}, false, nil, "", nil,
		env.clk, env.rec, 0, 0, &env.stdout, &env.stderr, trace,
		withAsyncDrainAckStopTracker(env.stops),
	)
}

// freshCycleTraces are trace's fresh-cycle decisions' outcomes.
func freshCycleTraces(trace *sessionReconcilerTraceCycle) []string {
	var out []string
	for _, r := range trace.records {
		if r.SiteCode == TraceSiteReconcilerBeadReassignCycle {
			out = append(out, string(r.ReasonCode)+":"+string(r.OutcomeCode))
		}
	}
	return out
}

// TestFreshCycleLegacyDefersWhileBusy (ga-3795tj AC-2): under the legacy
// reconciler a busy fresh-mode session whose cycle is due is neither killed
// nor stamped onto the new bead on any tick it reads busy; the deferral is
// logged once and traced deferred_active each tick; the first tick its pane
// reads idle on both looks cycles it, naming the deferral.
func TestFreshCycleLegacyDefersWhileBusy(t *testing.T) {
	env, row, name, sp := freshLegacyEnv(t, true)
	trace := idleTimeoutBackstopTrace(env.cfg.Agents[0].Name)
	for range 2 {
		freshLegacyTick(t, env, sp, row, trace)
		env.clk.Time = env.clk.Time.Add(30 * time.Second)
	}
	assertNotCycled(t, env, row, name, "the session's pane shows a turn running")
	if got, _ := env.store.Get(row.ID); got.Metadata[session.CurrentBeadIDKey] != "wb-A" {
		t.Fatalf("current bead %q, want wb-A kept while deferred", got.Metadata[session.CurrentBeadIDKey])
	}
	if n := strings.Count(env.stdout.String(), "Deferred fresh-mode cycle for '"+name+"' (wb-A → wb-B): turn-running"); n != 1 {
		t.Fatalf("deferral lines %d, want 1\nstdout: %s", n, env.stdout.String())
	}
	if got := freshCycleTraces(trace); !slices.Equal(got, []string{"fresh_cycle:deferred_active", "fresh_cycle:deferred_active"}) {
		t.Fatalf("fresh-cycle traces %v, want deferred_active on each tick", got)
	}
	env.sp.ScreenTurnRunning[name] = false
	freshLegacyTick(t, env, sp, row, trace)
	assertCycled(t, env, row, "the pane reads idle on both looks")
	if got, _ := env.store.Get(row.ID); got.Metadata[session.CurrentBeadIDKey] != "wb-B" {
		t.Fatalf("current bead %q, want wb-B after the cycle", got.Metadata[session.CurrentBeadIDKey])
	}
	if !strings.Contains(env.stdout.String(), "wb-A → wb-B after 1m0s deferred (turn-running)") {
		t.Fatalf("cycle line does not name the deferral\nstdout: %s", env.stdout.String())
	}
}

// TestFreshCycleV2IdleCyclesOnSamePass (ga-3795tj AC-3): under the v2
// reconciler a due fresh cycle whose routed leaf reads idle on both looks,
// with nothing pending, is stopped on the pass that proposes it and lands
// on the new bead.
func TestFreshCycleV2IdleCyclesOnSamePass(t *testing.T) {
	s, _ := freshBoundarySim(t, closedOldBead(), false)
	for range 6 {
		if cycles, _ := freshCycleRounds(s, ""); cycles > 0 {
			break
		}
		s.settle()
		s.advance(simPatrol)
	}
	cycles, _ := freshCycleRounds(s, "")
	if kills := simKills(s); cycles != 1 || kills != 1 {
		t.Fatalf("fresh cycles %d, kills %d; want the first proposed cycle to stop the session", cycles, kills)
	}
	for range 4 {
		s.settle()
		s.advance(simPatrol)
	}
	if b, _ := s.legs[0].backing.Get("gc-1"); simKills(s) != 1 || b.Metadata[session.CurrentBeadIDKey] != "gw-new" || !s.livePane(b) {
		t.Fatalf("kills %d, row %v; want one cycle onto gw-new", simKills(s), b.Metadata)
	}
	s.noViolations(t)
}

// TestFreshCycleLegacyIdleCyclesOnSameTick (ga-3795tj AC-3): under the
// legacy reconciler a due fresh cycle whose pane reads idle on both looks
// cycles on that tick, with no deferral logged or traced.
func TestFreshCycleLegacyIdleCyclesOnSameTick(t *testing.T) {
	env, row, _, sp := freshLegacyEnv(t, false)
	trace := idleTimeoutBackstopTrace(env.cfg.Agents[0].Name)
	freshLegacyTick(t, env, sp, row, trace)
	assertCycled(t, env, row, "the pane reads idle on both looks")
	if strings.Contains(env.stdout.String(), "Deferred fresh-mode cycle") || strings.Contains(env.stdout.String(), "deferred (") {
		t.Fatalf("an idle cycle logged a deferral\nstdout: %s", env.stdout.String())
	}
	if got := freshCycleTraces(trace); !slices.Equal(got, []string{"fresh_cycle:restart"}) {
		t.Fatalf("fresh-cycle traces %v, want one restart", got)
	}
}

// scriptedLooks is a runtime whose pane snapshots read looks in turn, the
// last repeating.
type scriptedLooks struct {
	*runtime.Fake
	mu    sync.Mutex
	looks []bool
}

// SnapshotIdle reads the next scripted look.
func (l *scriptedLooks) SnapshotIdle(string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	idle := l.looks[0]
	if len(l.looks) > 1 {
		l.looks = l.looks[1:]
	}
	return idle, nil
}

// TestFreshCycleBoundaryNeedsIdleOnBothLooks (ga-3795tj AC-3): a pane is at
// its boundary only when it reads idle on a first look and again on a
// second look taken after the confirm gap; a turn seen on either holds.
func TestFreshCycleBoundaryNeedsIdleOnBothLooks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		looks []bool
		hold  string
	}{
		{"idle on both", []bool{true, true}, ""},
		{"busy on the second", []bool{true, false}, freshHoldTurnRunning},
		{"busy on the first", []bool{false, true}, freshHoldTurnRunning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leaf := &scriptedLooks{Fake: runtime.NewFake(), looks: tc.looks}
			start := time.Now()
			r := readFreshCycleBoundary(context.Background(), leaf, "s")
			if got := freshCycleHold(r, true); got != tc.hold {
				t.Fatalf("hold %q, want %q (reading %+v)", got, tc.hold, r)
			}
			if tc.looks[0] && time.Since(start) < freshBoundaryConfirmGap {
				t.Fatalf("second look taken %s after the first, want at least %s", time.Since(start), freshBoundaryConfirmGap)
			}
		})
	}
}

// TestFreshCycleV2DefersWhileBackgroundWorkRuns (ga-3795tj AC-4): under the
// v2 reconciler a row whose pane reads idle but whose provider reports
// background work running (a Claude footer's shells, a Codex background
// terminal) is not stopped: the proposed cycle is refused with the
// background-work hold. Once the work ends the first pass past the
// refusal's backoff cycles it.
func TestFreshCycleV2DefersWhileBackgroundWorkRuns(t *testing.T) {
	var leaf *freshBoundaryLeaf
	s := freshSimWith(t, simOpts{leaf: func(sp *simProvider) runtime.Provider {
		leaf = &freshBoundaryLeaf{simProvider: sp}
		leaf.background.Store(true)
		return leaf
	}}, closedOldBead())
	for range 10 {
		s.settle()
		s.advance(simPatrol)
	}
	cycles, busy := freshCycleRounds(s, causeFreshCycleBusy)
	var held *freshCycleHeldError
	for _, r := range s.round {
		if r.it.Reason == decideFreshCycle && (!errors.As(r.res.Err, &held) || held.Hold != freshHoldBackgroundWork) {
			t.Fatalf("fresh cycle settled %+v, want it held for %q", r.res, freshHoldBackgroundWork)
		}
	}
	if kills := simKills(s); cycles == 0 || busy != cycles || kills != 0 {
		t.Fatalf("fresh cycles %d (busy refusals %d), kills %d; want every proposed cycle held while background work runs", cycles, busy, kills)
	}
	leaf.background.Store(false)
	for i := time.Duration(0); i < backoffMax+simPatrol && simKills(s) == 0; i += simPatrol {
		s.settle()
		s.advance(simPatrol)
	}
	for range 4 {
		s.settle()
		s.advance(simPatrol)
	}
	if b, _ := s.legs[0].backing.Get("gc-1"); simKills(s) != 1 || b.Metadata[session.CurrentBeadIDKey] != "gw-new" {
		t.Fatalf("kills %d, row %v; want one cycle onto gw-new once the background work ended", simKills(s), b.Metadata)
	}
}

// TestFreshCycleLegacyDefersWhileBackgroundWorkRuns (ga-3795tj AC-4): under
// the legacy reconciler an idle pane whose provider reports background work
// running defers the cycle with the background-work hold; once the work
// ends the next tick cycles it.
func TestFreshCycleLegacyDefersWhileBackgroundWorkRuns(t *testing.T) {
	env, row, name, sp := freshLegacyEnv(t, false)
	env.sp.BackgroundWork = map[string]bool{name: true}
	trace := idleTimeoutBackstopTrace(env.cfg.Agents[0].Name)
	freshLegacyTick(t, env, sp, row, trace)
	assertNotCycled(t, env, row, name, "the provider reports background work running")
	if !strings.Contains(env.stdout.String(), "Deferred fresh-mode cycle for '"+name+"' (wb-A → wb-B): background-work") {
		t.Fatalf("no background-work deferral logged\nstdout: %s", env.stdout.String())
	}
	env.sp.BackgroundWork[name] = false
	freshLegacyTick(t, env, sp, row, trace)
	assertCycled(t, env, row, "the background work ended")
}

// TestFreshCycleBackgroundWorkHold (ga-3795tj AC-4): the boundary's
// background read on an idle pane holds the cycle while work runs, holds it
// as unreadable when the report cannot be found, and does not hold it for
// a provider that reports no background work or a pane that shows none.
func TestFreshCycleBackgroundWorkHold(t *testing.T) {
	for _, tc := range []struct {
		name string
		work bool
		err  error
		hold string
	}{
		{"work running", true, nil, freshHoldBackgroundWork},
		{"no work", false, nil, ""},
		{"report off screen", false, fmt.Errorf("no Claude footer on screen: %w", runtime.ErrIdleIndeterminate), freshHoldUnreadable},
		{"read fails", false, errors.New("capture failed"), freshHoldUnreadable},
		{"provider reports none", false, runtime.ErrInteractionUnsupported, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := runtime.NewFake()
			if err := f.Start(context.Background(), "s", runtime.Config{}); err != nil {
				t.Fatal(err)
			}
			f.BackgroundWork = map[string]bool{"s": tc.work}
			f.BackgroundWorkErrors = map[string]error{"s": tc.err}
			r := readFreshCycleBoundary(context.Background(), runtime.NewFakeProfile(runtime.ProfileTmux, runtime.FullFake{Fake: f}), "s")
			if got := freshCycleHold(r, true); got != tc.hold {
				t.Fatalf("hold %q, want %q (reading %+v)", got, tc.hold, r)
			}
		})
	}
}

// indeterminateLeaf is a runtime whose pane snapshots never classify: no
// busy indicator and no idle prompt it recognizes.
type indeterminateLeaf struct{ runtime.Provider }

// SnapshotIdle reads indeterminate.
func (indeterminateLeaf) SnapshotIdle(string) (bool, error) {
	return false, runtime.ErrIdleIndeterminate
}

// TestFreshCycleBoundaryHoldsNothingItCannotRead (ga-3795tj AC-5): a leaf
// with no pane snapshot and no turn read, one whose provider has no
// interactions to report, and a pane that never classifies on a provider
// declaring no ready prompt all give no hold, so the cycle runs; only a
// declared prompt that is not on screen holds it.
func TestFreshCycleBoundaryHoldsNothingItCannotRead(t *testing.T) {
	started := func(t *testing.T) *runtime.Fake {
		f := runtime.NewFake()
		if err := f.Start(context.Background(), "s", runtime.Config{}); err != nil {
			t.Fatal(err)
		}
		return f
	}
	for _, tc := range []struct {
		name     string
		leaf     func(*testing.T) runtime.Provider
		declared bool
		hold     string
	}{
		{"unobservable leaf", func(t *testing.T) runtime.Provider { return started(t) }, true, ""},
		{"interactions unsupported", func(t *testing.T) runtime.Provider {
			f := started(t)
			f.PendingErrors["s"] = runtime.ErrInteractionUnsupported
			return runtime.NewFakeProfile(runtime.ProfileTmux, runtime.FullFake{Fake: f})
		}, true, ""},
		{"indeterminate, no ready prompt declared", func(t *testing.T) runtime.Provider { return indeterminateLeaf{started(t)} }, false, ""},
		{"indeterminate, ready prompt declared", func(t *testing.T) runtime.Provider { return indeterminateLeaf{started(t)} }, true, freshHoldNoIdlePrompt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := readFreshCycleBoundary(context.Background(), tc.leaf(t), "s")
			if got := freshCycleHold(r, tc.declared); got != tc.hold {
				t.Fatalf("hold %q, want %q (reading %+v)", got, tc.hold, r)
			}
		})
	}
}

// TestFreshCycleLegacyCyclesWhatItCannotRead (ga-3795tj AC-5): under the
// legacy reconciler an unobservable runtime, and a pane that never
// classifies on a provider declaring no ready prompt, cycle on the first
// tick with no deferral.
func TestFreshCycleLegacyCyclesWhatItCannotRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		leaf func(*runtime.Fake) runtime.Provider
	}{
		{"unobservable", func(f *runtime.Fake) runtime.Provider { return f }},
		{"indeterminate without a ready prompt", func(f *runtime.Fake) runtime.Provider { return indeterminateLeaf{f} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, row, _, _ := freshLegacyEnv(t, false)
			freshLegacyTick(t, env, tc.leaf(env.sp), row, nil)
			assertCycled(t, env, row, "nothing on the runtime can prove a turn running")
			if strings.Contains(env.stdout.String(), "Deferred fresh-mode cycle") {
				t.Fatalf("the cycle was deferred\nstdout: %s", env.stdout.String())
			}
		})
	}
}

// TestFreshCycleV2CyclesWhatItCannotRead (ga-3795tj AC-5): under the v2
// reconciler a pane that never classifies on a provider declaring no ready
// prompt is stopped on the pass that proposes its cycle.
func TestFreshCycleV2CyclesWhatItCannotRead(t *testing.T) {
	s := freshSimWith(t, simOpts{leaf: func(sp *simProvider) runtime.Provider {
		leaf := &freshBoundaryLeaf{simProvider: sp}
		leaf.indeterminate.Store(true)
		return leaf
	}}, closedOldBead())
	for range 6 {
		if cycles, _ := freshCycleRounds(s, ""); cycles > 0 {
			break
		}
		s.settle()
		s.advance(simPatrol)
	}
	if cycles, _ := freshCycleRounds(s, ""); cycles != 1 || simKills(s) != 1 {
		t.Fatalf("fresh cycles %d, kills %d; want the first proposed cycle to stop the session", cycles, simKills(s))
	}
}

// freshTurnLeaf is the sim's runtime as a protocol backend: its turns are
// read, not seen on a pane, and turn names every live session's turn in
// progress ("" for none).
type freshTurnLeaf struct {
	*simProvider
	turn atomic.Value
}

// ObserveTurn reads turn for a live session; a missing one errs.
func (l *freshTurnLeaf) ObserveTurn(_ context.Context, name string) (runtime.TurnState, error) {
	l.mu.Lock()
	_, live := l.rts[name]
	l.mu.Unlock()
	if !live {
		return runtime.TurnState{}, runtime.ErrSessionNotFound
	}
	id, _ := l.turn.Load().(string)
	return runtime.TurnState{TurnID: id}, nil
}

// InterruptTurn interrupts nothing.
func (l *freshTurnLeaf) InterruptTurn(context.Context, string, string) (runtime.TurnInterrupt, error) {
	return runtime.TurnInterrupt{}, runtime.ErrInteractionUnsupported
}

// WaitTurnEnded waits for nothing.
func (l *freshTurnLeaf) WaitTurnEnded(context.Context, string, string, time.Duration) (runtime.TurnState, error) {
	return runtime.TurnState{}, runtime.ErrInteractionUnsupported
}

// t3Profile is f as a protocol backend with no pane, its turns read from
// f's TurnScripts.
func t3Profile(f *runtime.Fake) runtime.Provider {
	return runtime.NewFakeProfile(runtime.ProfileT3Bridge, runtime.FullFake{Fake: f})
}

// TestFreshCycleTurnBoundaryHold (ga-3795tj AC-6): on a leaf that reports
// its turn by protocol and has no pane, a turn in progress holds the cycle,
// a read that cannot tell holds it as unreadable, and no turn in progress
// lets it run.
func TestFreshCycleTurnBoundaryHold(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script []string
		err    error
		hold   string
	}{
		{"turn in progress", []string{"turn-1"}, nil, freshHoldTurnRunning},
		{"no turn", []string{""}, nil, ""},
		{"runtime cannot tell", nil, runtime.ErrRuntimeUnavailable, freshHoldUnreadable},
		{"session gone", nil, runtime.ErrSessionNotFound, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := runtime.NewFake()
			if err := f.Start(context.Background(), "s", runtime.Config{}); err != nil {
				t.Fatal(err)
			}
			f.TurnScripts = map[string][]string{"s": tc.script}
			f.TurnReadErrors = map[string][]error{"s": {tc.err}}
			r := readFreshCycleBoundary(context.Background(), t3Profile(f), "s")
			if got := freshCycleHold(r, false); got != tc.hold {
				t.Fatalf("hold %q, want %q (reading %+v)", got, tc.hold, r)
			}
		})
	}
}

// TestFreshCycleLegacyDefersWhileProtocolTurnRuns (ga-3795tj AC-6): under the
// legacy reconciler a protocol-backed session with a turn in progress is not
// cycled; the first tick that reads no turn in progress cycles it.
func TestFreshCycleLegacyDefersWhileProtocolTurnRuns(t *testing.T) {
	env, row, name, _ := freshLegacyEnv(t, false)
	env.sp.TurnScripts = map[string][]string{name: {"turn-1"}}
	sp := t3Profile(env.sp)
	freshLegacyTick(t, env, sp, row, nil)
	freshLegacyTick(t, env, sp, row, nil)
	assertNotCycled(t, env, row, name, "the runtime reports a turn in progress")
	if n := strings.Count(env.stdout.String(), "Deferred fresh-mode cycle for '"+name+"' (wb-A → wb-B): turn-running"); n != 1 {
		t.Fatalf("deferral lines %d, want 1\nstdout: %s", n, env.stdout.String())
	}
	env.sp.TurnScripts[name] = []string{""}
	freshLegacyTick(t, env, sp, row, nil)
	assertCycled(t, env, row, "no turn is in progress")
}

// freshTurnSim is freshSim on a freshTurnLeaf whose session's turn starts
// as turn ("" for none).
func freshTurnSim(t *testing.T, turn string) (*sim, *freshTurnLeaf) {
	t.Helper()
	var leaf *freshTurnLeaf
	s := freshSimWith(t, simOpts{leaf: func(sp *simProvider) runtime.Provider {
		leaf = &freshTurnLeaf{simProvider: sp}
		leaf.turn.Store(turn)
		return leaf
	}}, closedOldBead())
	return s, leaf
}

// TestFreshCycleV2DefersWhileProtocolTurnRuns (ga-3795tj AC-6): under the v2
// reconciler a row whose protocol leaf reports a turn in progress is not
// stopped: the first proposed cycle is refused with the turn-running hold,
// and while the lane reads the turn running by protocol the arm proposes
// nothing more, so nothing backs the cycle off. The first pass whose lane
// read shows no turn in progress cycles it.
func TestFreshCycleV2DefersWhileProtocolTurnRuns(t *testing.T) {
	s, leaf := freshTurnSim(t, "turn-1")
	for range 10 {
		s.settle()
		s.advance(simPatrol)
	}
	cycles, busy := freshCycleRounds(s, causeFreshCycleBusy)
	if kills := simKills(s); cycles != 1 || busy != 1 || kills != 0 {
		t.Fatalf("fresh cycles %d (busy refusals %d), kills %d; want one cycle refused busy, then held while the turn runs", cycles, busy, kills)
	}
	if want := (map[string]bool{"s-gc-1": true}); !maps.Equal(s.lane.cache.turnsWanted(), want) {
		t.Fatalf("turns wanted %v, want the due row's %v", s.lane.cache.turnsWanted(), want)
	}
	leaf.turn.Store("")
	s.settle()
	if simKills(s) != 1 {
		t.Fatalf("kills %d on the first pass after the turn ended; want the cycle", simKills(s))
	}
}

// TestFreshCycleV2HoldBackoffLifts (ga-3795tj AC-1, AC-6, AC-7): a held
// cycle's backoff from its boundary refusal, however long (a row refused
// many times), does not outlast a turn the lane sees end: the first lane
// read since the refusal that shows the turn over decides the cycle. Nor
// does it outlast the hold's bound. A hold the lane cannot see end
// (background work) keeps its backoff up to the bound.
func TestFreshCycleV2HoldBackoffLifts(t *testing.T) {
	escalate := func(s *sim) {
		t.Helper()
		if len(s.p.fresh.held) != 1 {
			t.Fatalf("held %v, want the row's cycle held", s.p.fresh.held)
		}
		for k := range s.p.fresh.held {
			now := s.clk.Now()
			s.p.backoff.Refuse(freshCycleBackoffKey(k), now, now.Add(4*time.Minute), causeFreshCycleBusy, "")
		}
	}
	t.Run("a turn the lane reads", func(t *testing.T) {
		s, leaf := freshTurnSim(t, "turn-1")
		for range 3 {
			s.settle()
			s.advance(simPatrol)
		}
		escalate(s)
		leaf.turn.Store("")
		s.settle()
		if simKills(s) != 1 {
			t.Fatalf("kills %d on the first pass after the turn ended; want the cycle past its backoff", simKills(s))
		}
	})
	t.Run("background work the lane cannot read", func(t *testing.T) {
		var leaf *freshBoundaryLeaf
		s := freshSimWith(t, simOpts{leaf: func(sp *simProvider) runtime.Provider {
			leaf = &freshBoundaryLeaf{simProvider: sp}
			leaf.background.Store(true)
			return leaf
		}}, closedOldBead())
		for range 3 {
			s.settle()
			s.advance(simPatrol)
		}
		escalate(s)
		leaf.background.Store(false)
		for range 3 {
			s.settle()
			s.advance(simPatrol)
		}
		if simKills(s) != 0 {
			t.Fatalf("kills %d within the backoff; want a hold the lane cannot see end to keep it", simKills(s))
		}
	})
	t.Run("a hold past its bound", func(t *testing.T) {
		s, _ := freshBoundarySim(t, closedOldBead(), true)
		s.cfg.Agents[0].DrainTimeout = "1m"
		escalate(s)
		for i := 0; simKills(s) == 0 && i < 9; i++ {
			s.settle()
			s.advance(simPatrol)
		}
		if simKills(s) != 1 {
			t.Fatalf("kills %d; want the cycle forced at its 1m bound past a 4m backoff", simKills(s))
		}
	})
}

// TestFreshCycleLegacyForcesPastDrainTimeout (ga-3795tj AC-7): under the
// legacy reconciler a fresh cycle held on one new bead for longer than the
// agent's drain_timeout is cycled on the next tick though its pane still
// shows a turn, without the boundary hold, and is logged and traced as
// forced with the time held and the last hold.
func TestFreshCycleLegacyForcesPastDrainTimeout(t *testing.T) {
	env, row, name, sp := freshLegacyEnv(t, true)
	env.cfg.Agents[0].DrainTimeout = "2m"
	trace := idleTimeoutBackstopTrace(env.cfg.Agents[0].Name)
	for _, step := range []time.Duration{time.Minute, time.Minute + time.Second} {
		freshLegacyTick(t, env, sp, row, trace)
		env.clk.Time = env.clk.Time.Add(step)
	}
	assertNotCycled(t, env, row, name, "the hold is within drain_timeout")
	if !strings.Contains(env.stdout.String(), "(wb-A → wb-B): turn-running; forcing after 2m0s") {
		t.Fatalf("deferral line does not name the bound\nstdout: %s", env.stdout.String())
	}
	freshLegacyTick(t, env, sp, row, trace)
	assertCycled(t, env, row, "the hold outlasted drain_timeout")
	if got, _ := env.store.Get(row.ID); got.Metadata[session.CurrentBeadIDKey] != "wb-B" {
		t.Fatalf("current bead %q, want wb-B after the forced cycle", got.Metadata[session.CurrentBeadIDKey])
	}
	if !strings.Contains(env.stdout.String(), "wb-A → wb-B (forced: held 2m1s, drain_timeout 2m0s, last hold turn-running)") {
		t.Fatalf("cycle line is not marked forced\nstdout: %s", env.stdout.String())
	}
	want := []string{"fresh_cycle:deferred_active", "fresh_cycle:deferred_active", "fresh_cycle_forced:restart"}
	if got := freshCycleTraces(trace); !slices.Equal(got, want) {
		t.Fatalf("fresh-cycle traces %v, want %v", got, want)
	}
	for _, r := range trace.records {
		if r.ReasonCode == TraceReasonFreshCycleForced && (r.Fields["held_for"] != "2m1s" || r.Fields["drain_timeout"] != "2m0s" || r.Fields["last_hold"] != freshHoldTurnRunning) {
			t.Fatalf("forced trace fields %v, want held_for 2m1s, drain_timeout 2m0s, last_hold %s", r.Fields, freshHoldTurnRunning)
		}
	}
}

// freshLegacyFilteredTick runs one traced legacy tick on the session's
// drain tracker whose feed, desired state and config do not carry the
// session, as the control-dispatcher tick reconciles a feed filtered to its
// own sessions.
func freshLegacyFilteredTick(t *testing.T, env *restartRequestTestEnv, sp runtime.Provider, trace *sessionReconcilerTraceCycle) {
	t.Helper()
	filtered := *env.cfg
	filtered.Agents, filtered.NamedSessions = nil, nil
	reconcileSessionBeadsTraced(
		context.Background(), env.city, nil, map[string]TemplateParams{}, map[string]bool{}, &filtered, sp, env.store,
		nil, nil, nil, nil, env.dt, map[string]int{}, false, nil, "", nil,
		env.clk, env.rec, 0, 0, &env.stdout, &env.stderr, trace,
		withAsyncDrainAckStopTracker(env.stops),
	)
}

// TestFreshCycleLegacyFilteredTickKeepsDeferral (ga-3795tj AC-7): under the
// legacy reconciler a tick whose feed does not carry a deferred session
// (the control-dispatcher tick's filtered feed) leaves its deferral as it
// was, so a hold that outlasts drain_timeout across such a tick is forced
// on the hold's own clock and its deferral is logged once.
func TestFreshCycleLegacyFilteredTickKeepsDeferral(t *testing.T) {
	env, row, name, sp := freshLegacyEnv(t, true)
	env.cfg.Agents[0].DrainTimeout = "2m"
	trace := idleTimeoutBackstopTrace(env.cfg.Agents[0].Name)
	freshLegacyTick(t, env, sp, row, trace)
	env.clk.Time = env.clk.Time.Add(time.Minute)
	freshLegacyTick(t, env, sp, row, trace)
	freshLegacyFilteredTick(t, env, sp, trace)
	if _, ok := env.dt.freshDeferral(row.ID); !ok {
		t.Fatalf("deferral dropped by a tick whose feed does not carry the session\nstdout: %s", env.stdout.String())
	}
	assertNotCycled(t, env, row, name, "the hold is within drain_timeout")
	env.clk.Time = env.clk.Time.Add(time.Minute + time.Second)
	freshLegacyTick(t, env, sp, row, trace)
	assertCycled(t, env, row, "the hold outlasted drain_timeout across the filtered tick")
	if !strings.Contains(env.stdout.String(), "wb-A → wb-B (forced: held 2m1s, drain_timeout 2m0s, last hold turn-running)") {
		t.Fatalf("cycle line is not forced on the hold's own clock\nstdout: %s", env.stdout.String())
	}
	if n := strings.Count(env.stdout.String(), "Deferred fresh-mode cycle for '"+name+"' (wb-A → wb-B): turn-running"); n != 1 {
		t.Fatalf("deferral lines %d, want 1 for the one episode\nstdout: %s", n, env.stdout.String())
	}
	want := []string{"fresh_cycle:deferred_active", "fresh_cycle:deferred_active", "fresh_cycle_forced:restart"}
	if got := freshCycleTraces(trace); !slices.Equal(got, want) {
		t.Fatalf("fresh-cycle traces %v, want %v", got, want)
	}
}

// TestFreshCycleLegacySweepFreshDeferrals (ga-3795tj AC-7): the legacy
// end-of-tick sweep readies a deferral the gate held on the tick for the
// next tick, ends one whose session the tick's feed carried without a hold,
// and keeps one whose session the feed did not carry, on its first hold's
// clock, until it has gone unheld for longer than
// freshDeferralAbsentRetention.
func TestFreshCycleLegacySweepFreshDeferrals(t *testing.T) {
	first := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	carried := map[string]session.Info{"s-1": {ID: "s-1"}}
	filtered := map[string]session.Info{"s-2": {ID: "s-2"}}
	for _, tc := range []struct {
		name  string
		hold  bool                    // the gate holds the cycle again on the swept tick
		feed  map[string]session.Info // the swept tick's feed
		after time.Duration           // the swept tick's time past the first hold
		kept  bool
	}{
		{"held on the tick", true, carried, time.Minute, true},
		{"carried without a hold", false, carried, time.Minute, false},
		{"absent from the feed", false, filtered, time.Minute, true},
		{"absent from the feed for the retention", false, filtered, freshDeferralAbsentRetention, true},
		{"absent from the feed past the retention", false, filtered, freshDeferralAbsentRetention + time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dt := newDrainTracker()
			dt.noteFreshDeferral("s-1", "wb-B", freshHoldTurnRunning, first)
			dt.sweepFreshDeferrals(carried, first)
			now := first.Add(tc.after)
			if tc.hold {
				dt.noteFreshDeferral("s-1", "wb-B", freshHoldTurnRunning, now)
			}
			dt.sweepFreshDeferrals(tc.feed, now)
			d, ok := dt.freshDeferral("s-1")
			if ok != tc.kept {
				t.Fatalf("deferral kept %t, want %t", ok, tc.kept)
			}
			if !ok {
				return
			}
			if !d.since.Equal(first) {
				t.Fatalf("deferral since %s, want the first hold's %s", d.since, first)
			}
			dt.sweepFreshDeferrals(carried, now)
			if d, ok := dt.freshDeferral("s-1"); ok {
				t.Fatalf("deferral %+v kept by a later tick that carried the session without a hold", d)
			}
		})
	}
}

// TestFreshCycleV2ForcesPastDrainTimeout (ga-3795tj AC-7): under the v2
// reconciler a fresh cycle held on one new bead for longer than the agent's
// drain_timeout (5m by default, or the agent's own) is stopped though the
// pane still reads a turn running; its stop reads no boundary, and once it
// is performed the planner logs and traces it as forced with the time held
// and the last hold.
func TestFreshCycleV2ForcesPastDrainTimeout(t *testing.T) {
	for _, tc := range []struct {
		name, drainTimeout, bound string
		min                       time.Duration
	}{
		{"the default drain_timeout", "", "5m0s", 5 * time.Minute},
		{"the agent's drain_timeout", "1m", "1m0s", time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, leaf := freshBoundarySim(t, closedOldBead(), true)
			s.cfg.Agents[0].DrainTimeout = tc.drainTimeout
			var log strings.Builder
			s.p.stderr = &log
			start := s.clk.Now()
			var forced []rowTrace
			collect := func() {
				for _, tr := range s.p.out.record.Load().FreshCycleTraces {
					if tr.Reason == string(TraceReasonFreshCycleForced) {
						forced = append(forced, tr)
					}
				}
			}
			for i := 0; simKills(s) == 0 && i < 60; i++ {
				s.settle()
				collect()
				s.advance(simPatrol)
			}
			held := s.clk.Now().Sub(start)
			if kills := simKills(s); kills != 1 || !leaf.busy.Load() || held < tc.min || held > tc.min+3*simPatrol {
				t.Fatalf("kills %d after %s held (pane busy %v), want one forced cycle just past the %s drain_timeout", kills, held, leaf.busy.Load(), tc.bound)
			}
			for range 4 {
				s.settle()
				collect()
				s.advance(simPatrol)
			}
			if len(forced) != 1 || forced[0].Outcome != string(TraceOutcomeRestart) || forced[0].Site != TraceSiteReconcilerBeadReassignCycle ||
				forced[0].Detail["last_hold"] != freshHoldTurnRunning || forced[0].Detail["drain_timeout"] != tc.bound || forced[0].Detail["held_for"] == "" ||
				forced[0].Detail["previous_bead_id"] != "gw-old" || forced[0].Detail["new_bead_id"] != "gw-new" {
				t.Fatalf("forced traces %+v, want one fresh_cycle_forced restart naming the beads, the time held and the last hold", forced)
			}
			if !strings.Contains(log.String(), "Forced fresh-mode cycle for 's-gc-1' (gw-old → gw-new) (forced: held "+forced[0].Detail["held_for"].(string)+", drain_timeout "+tc.bound+", last hold turn-running)") {
				t.Fatalf("forced line missing\nlog: %s", log.String())
			}
			if b, _ := s.legs[0].backing.Get("gc-1"); simKills(s) != 1 || b.Metadata[session.CurrentBeadIDKey] != "gw-new" {
				t.Fatalf("kills %d, row %v; want one cycle onto gw-new", simKills(s), b.Metadata)
			}
			if n := stopNeeds(&World{}, intent{Kind: intentStop, Reason: decideFreshCycle, ForcedCycle: true}); n.FreshBoundary {
				t.Fatal("a forced cycle's stop reads its boundary")
			}
			s.noViolations(t)
		})
	}
}

// heldOldBead is gc-1's previous bead, open and still assigned to it but
// blocked (freshGuardDeps), so the allocation anchors gc-1 on gw-new and
// the effect's previous-bead guard defers its cycle.
func heldOldBead() beads.Bead {
	return beads.Bead{ID: "gw-old", Title: "previous", Type: "task", Status: "open", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker"}}
}

// freshGuardDeps blocks gw-old on gw-blocker, which freshGuardBlocker is.
var freshGuardDeps = []beads.Dep{{IssueID: "gw-old", DependsOnID: "gw-blocker", Type: "blocks"}}

// freshGuardBlocker is the open bead gw-old waits on.
func freshGuardBlocker() beads.Bead {
	return beads.Bead{ID: "gw-blocker", Title: "blocker", Type: "task", Status: "open"}
}

// freshGuardSim is freshSim on a busy freshBoundaryLeaf with gw-old as old,
// blocked on gw-blocker.
func freshGuardSim(t *testing.T, old beads.Bead) *sim {
	t.Helper()
	return freshSimWith(t, simOpts{deps: freshGuardDeps, leaf: func(sp *simProvider) runtime.Provider {
		leaf := &freshBoundaryLeaf{simProvider: sp}
		leaf.busy.Store(true)
		return leaf
	}}, old, freshGuardBlocker())
}

// TestFreshCycleV2BeadGuardEndsHold (ga-3795tj AC-7): under the v2
// reconciler time a bead guard defers a due fresh cycle (here the previous
// bead open and still assigned to the row) is no hold: a busy row deferred
// past drain_timeout is not stopped once the guard releases while its pane
// still reads a turn running. The refusal on its boundary read opens the
// hold then, and the bound runs from there.
func TestFreshCycleV2BeadGuardEndsHold(t *testing.T) {
	s := freshGuardSim(t, heldOldBead())
	for range 40 { // 400s, past the 5m drain_timeout
		s.settle()
		s.advance(simPatrol)
	}
	cycles, deferred := freshCycleRounds(s, causeFreshCycleDefer)
	if kills := simKills(s); cycles == 0 || deferred != cycles || kills != 0 || len(s.p.fresh.held) != 0 {
		t.Fatalf("fresh cycles %d (guard deferrals %d), kills %d, held %v; want every cycle deferred by the guard and no hold", cycles, deferred, kills, s.p.fresh.held)
	}
	var log strings.Builder
	s.p.stderr = &log
	other := "someone-else"
	if err := s.legs[0].backing.Update("gw-old", beads.UpdateOpts{Assignee: &other}); err != nil {
		t.Fatal(err)
	}
	released := s.clk.Now()
	var traces []rowTrace
	for i := 0; len(s.p.fresh.held) == 0 && i < 40; i++ {
		s.settle()
		traces = append(traces, s.p.out.record.Load().FreshCycleTraces...)
		s.advance(simPatrol)
	}
	var opened time.Time
	for _, d := range s.p.fresh.held {
		opened = d.since
	}
	if simKills(s) != 0 || opened.Before(released) {
		t.Fatalf("kills %d, hold since %s (released %s); want no stop and a hold opened by the released cycle's boundary refusal", simKills(s), opened, released)
	}
	if n := strings.Count(log.String(), "Deferred fresh-mode cycle for 's-gc-1' (gw-old → gw-new): turn-running; forcing after 5m0s"); n != 1 {
		t.Fatalf("deferral lines %d, want 1 for the hold the boundary opened\nlog: %s", n, log.String())
	}
	if len(traces) != 1 || traces[0].Reason != string(TraceReasonFreshCycle) || traces[0].Outcome != string(TraceOutcomeDeferredActive) ||
		traces[0].Site != TraceSiteReconcilerBeadReassignCycle || traces[0].Detail["hold"] != freshHoldTurnRunning || traces[0].Detail["new_bead_id"] != "gw-new" {
		t.Fatalf("fresh-cycle traces %+v, want one deferred_active naming the hold", traces)
	}
	for s.clk.Now().Sub(opened) < 5*time.Minute-simPatrol {
		s.settle()
		s.advance(simPatrol)
	}
	if simKills(s) != 0 {
		t.Fatalf("kills %d within drain_timeout of the hold; want the cycle forced only on the hold's own clock", simKills(s))
	}
	s.noViolations(t)
}

// TestFreshCycleV2ForcedStopRefusedByGuard (ga-3795tj AC-7): a forced fresh
// cycle a bead guard refuses (here the previous bead reopened and handed
// back to the row) is neither performed nor reported, and ends the hold, so
// the cycle the released guard lets through reads the boundary again.
func TestFreshCycleV2ForcedStopRefusedByGuard(t *testing.T) {
	old := heldOldBead()
	old.Status, old.Metadata["closed_at"] = "closed", rowAt(-time.Hour)
	s := freshGuardSim(t, old)
	var log strings.Builder
	s.p.stderr = &log
	for i := 0; len(s.p.fresh.held) == 0 && i < 5; i++ {
		s.settle()
		s.advance(simPatrol)
	}
	start := s.clk.Now()
	for s.clk.Now().Sub(start) < 5*time.Minute-simPatrol {
		s.settle()
		s.advance(simPatrol)
	}
	open := "open"
	if err := s.legs[0].backing.Update("gw-old", beads.UpdateOpts{Status: &open}); err != nil {
		t.Fatal(err)
	}
	var traces []rowTrace
	for range 12 {
		s.settle()
		traces = append(traces, s.p.out.record.Load().FreshCycleTraces...)
		s.advance(simPatrol)
	}
	forcedRefused := false
	for _, r := range s.round {
		forcedRefused = forcedRefused || r.it.ForcedCycle && r.res.Outcome == settledRefused && r.res.Cause == causeFreshCycleDefer
	}
	if !forcedRefused || simKills(s) != 0 || len(s.p.fresh.held) != 0 {
		t.Fatalf("forced refused %t, kills %d, held %v; want the forced cycle refused by the guard, nothing stopped and no hold", forcedRefused, simKills(s), s.p.fresh.held)
	}
	for _, tr := range traces {
		if tr.Reason == string(TraceReasonFreshCycleForced) {
			t.Fatalf("trace %+v for a forced cycle the guard refused", tr)
		}
	}
	if strings.Contains(log.String(), "Forced fresh-mode cycle") {
		t.Fatalf("a forced cycle the guard refused was logged\nlog: %s", log.String())
	}
	s.noViolations(t)
}

// TestFreshCycleLegacyBeadGuardDropsDeferral (ga-3795tj AC-7): under the
// legacy reconciler a bead guard that holds a deferred cycle (here the
// previous bead open and still assigned to the session) drops its deferral
// record, so once the guard releases, a busy pane opens a new episode
// instead of forcing the cycle on the clock of the earlier hold.
func TestFreshCycleLegacyBeadGuardDropsDeferral(t *testing.T) {
	env, row, name, sp := freshLegacyEnv(t, true)
	env.cfg.Agents[0].DrainTimeout = "2m"
	trace := idleTimeoutBackstopTrace(env.cfg.Agents[0].Name)
	freshLegacyTick(t, env, sp, row, trace)
	if _, ok := env.dt.freshDeferral(row.ID); !ok {
		t.Fatal("no deferral recorded for the busy hold")
	}

	mem, ok := env.store.(*beads.MemStore)
	if !ok {
		t.Fatalf("test env store is %T, want *beads.MemStore", env.store)
	}
	mem.HonorExplicitIDs = true
	reproCreate(t, env.store, beads.Bead{ID: "wb-A", Title: "previous", Type: "task", Status: "in_progress", Assignee: "witness"})
	env.clk.Time = env.clk.Time.Add(time.Minute)
	freshLegacyTick(t, env, sp, row, trace)
	if d, ok := env.dt.freshDeferral(row.ID); ok {
		t.Fatalf("deferral %+v kept while the previous-bead guard holds the cycle", d)
	}

	other := "someone-else"
	if err := env.store.Update("wb-A", beads.UpdateOpts{Assignee: &other}); err != nil {
		t.Fatalf("reassigning wb-A: %v", err)
	}
	env.clk.Time = env.clk.Time.Add(time.Minute + time.Second)
	freshLegacyTick(t, env, sp, row, trace)
	assertNotCycled(t, env, row, name, "the busy hold after the guard released is a new episode within drain_timeout")
	if strings.Contains(env.stdout.String(), "forced:") {
		t.Fatalf("cycle forced on the earlier hold's clock\nstdout: %s", env.stdout.String())
	}
	if n := strings.Count(env.stdout.String(), "Deferred fresh-mode cycle for '"+name+"' (wb-A → wb-B): turn-running"); n != 2 {
		t.Fatalf("deferral lines %d, want 2 (one per episode)\nstdout: %s", n, env.stdout.String())
	}
	want := []string{"fresh_cycle:deferred_active", "fresh_cycle:deferred_active"}
	if got := freshCycleTraces(trace); !slices.Equal(got, want) {
		t.Fatalf("fresh-cycle traces %v, want %v", got, want)
	}
}

// TestFreshCycleLegacyWithdrawnAssignmentEndsDeferral (ga-3795tj AC-7):
// under the legacy reconciler a deferred fresh cycle whose assignment is
// withdrawn ends its deferral on that tick, so when the same bead is
// assigned again while the pane still shows a turn, the hold opens a new
// episode instead of forcing the cycle on the earlier hold's clock.
func TestFreshCycleLegacyWithdrawnAssignmentEndsDeferral(t *testing.T) {
	env, row, name, sp := freshLegacyEnv(t, true)
	env.cfg.Agents[0].DrainTimeout = "2m"
	trace := idleTimeoutBackstopTrace(env.cfg.Agents[0].Name)
	freshLegacyTick(t, env, sp, row, trace)
	if _, ok := env.dt.freshDeferral(row.ID); !ok {
		t.Fatalf("the busy session's cycle was not deferred\nstdout: %s", env.stdout.String())
	}
	withdrawn := freshLegacyWork
	withdrawn.Assignee = "someone-else"
	env.clk.Time = env.clk.Time.Add(time.Minute)
	freshLegacyTickWith(t, env, sp, row, trace, withdrawn)
	if d, ok := env.dt.freshDeferral(row.ID); ok {
		t.Fatalf("deferral %+v kept after the assignment was withdrawn", d)
	}
	assertNotCycled(t, env, row, name, "the assignment was withdrawn")
	env.clk.Time = env.clk.Time.Add(time.Minute + time.Second)
	freshLegacyTick(t, env, sp, row, trace)
	assertNotCycled(t, env, row, name, "the restored assignment's hold is a new episode within drain_timeout")
	if strings.Contains(env.stdout.String(), "forced:") {
		t.Fatalf("cycle forced on the withdrawn assignment's clock\nstdout: %s", env.stdout.String())
	}
	if n := strings.Count(env.stdout.String(), "Deferred fresh-mode cycle for '"+name+"' (wb-A → wb-B): turn-running"); n != 2 {
		t.Fatalf("deferral lines %d, want 2 (one per episode)\nstdout: %s", n, env.stdout.String())
	}
}

// TestFreshCycleLegacyDefersWhilePending (ga-3795tj): under the legacy
// reconciler a fresh cycle whose pane reads idle while the session awaits an
// answer to a pending interaction (a permission prompt) is deferred with the
// pending-interaction hold and traced deferred_pending; once it is answered
// the next tick cycles it.
func TestFreshCycleLegacyDefersWhilePending(t *testing.T) {
	env, row, name, sp := freshLegacyEnv(t, false)
	env.sp.SetPendingInteraction(name, &runtime.PendingInteraction{RequestID: "req-1", Kind: "approval", Prompt: "Allow the command?"})
	trace := idleTimeoutBackstopTrace(env.cfg.Agents[0].Name)
	freshLegacyTick(t, env, sp, row, trace)
	assertNotCycled(t, env, row, name, "the session awaits an answer")
	if !strings.Contains(env.stdout.String(), "Deferred fresh-mode cycle for '"+name+"' (wb-A → wb-B): pending-interaction") {
		t.Fatalf("no pending-interaction deferral logged\nstdout: %s", env.stdout.String())
	}
	if got := freshCycleTraces(trace); !slices.Equal(got, []string{"fresh_cycle:deferred_pending"}) {
		t.Fatalf("fresh-cycle traces %v, want one deferred_pending", got)
	}
	env.sp.SetPendingInteraction(name, nil)
	freshLegacyTick(t, env, sp, row, trace)
	assertCycled(t, env, row, "the interaction was answered")
}

// TestFreshCycleLegacySelfClaimDropsDeferral (ga-3795tj AC-8): under the
// legacy reconciler a deferred fresh cycle whose session then claims the
// new bead itself is not cycled, then or past drain_timeout; its current
// bead moves to the new bead and the deferral record is dropped.
func TestFreshCycleLegacySelfClaimDropsDeferral(t *testing.T) {
	env, row, name, sp := freshLegacyEnv(t, true)
	env.cfg.Agents[0].DrainTimeout = "2m"
	trace := idleTimeoutBackstopTrace(env.cfg.Agents[0].Name)
	freshLegacyTick(t, env, sp, row, trace)
	if _, ok := env.dt.freshDeferral(row.ID); !ok {
		t.Fatalf("the busy session's cycle was not deferred\nstdout: %s", env.stdout.String())
	}
	env.setSessionMetadata(&row, map[string]string{"current_claim_bead_id": "wb-B"})
	for range 2 {
		env.clk.Time = env.clk.Time.Add(2 * time.Minute)
		freshLegacyTick(t, env, sp, row, trace)
	}
	assertNotCycled(t, env, row, name, "the session claimed the new bead itself")
	if got, _ := env.store.Get(row.ID); got.Metadata[session.CurrentBeadIDKey] != "wb-B" {
		t.Fatalf("current bead %q, want wb-B after the self-claim", got.Metadata[session.CurrentBeadIDKey])
	}
	if d, ok := env.dt.freshDeferral(row.ID); ok {
		t.Fatalf("deferral %+v kept after the self-claim", d)
	}
}

// TestFreshCycleV2SelfClaimDropsHold (ga-3795tj AC-8): under the v2
// reconciler a held fresh cycle whose row then claims the new bead itself
// is not stopped, then or past drain_timeout; its current bead moves to the
// new bead and the planner's hold record is dropped.
func TestFreshCycleV2SelfClaimDropsHold(t *testing.T) {
	s, _ := freshBoundarySim(t, closedOldBead(), true)
	for range 3 {
		s.settle()
		s.advance(simPatrol)
	}
	if n := len(s.p.fresh.held); n != 1 {
		t.Fatalf("held records %d, want the busy row's cycle held", n)
	}
	s.setMeta(s.legs[0], "gc-1", "current_claim_bead_id", "gw-new")
	for range 40 {
		s.settle()
		s.advance(simPatrol)
	}
	if b, _ := s.legs[0].backing.Get("gc-1"); simKills(s) != 0 || b.Metadata[session.CurrentBeadIDKey] != "gw-new" || len(s.p.fresh.held) != 0 {
		t.Fatalf("kills %d, row %v, held %v; want no cycle, the stamp on gw-new and no hold record", simKills(s), b.Metadata, s.p.fresh.held)
	}
	s.noViolations(t)
}

// TestFreshCycleHoldTable (ga-3795tj): the hold each boundary reading gives,
// one case per row of the design's table and its edges: a turn on either
// look, a pending choice on either look or a pending interaction beside an
// idle or indeterminate look, background work, any look or report the read
// could not take (an error, a pending interaction it could not read, a look
// cut off by the bound), and an indeterminate pane against a declared prompt.
func TestFreshCycleHoldTable(t *testing.T) {
	idle := freshPaneLook{State: contentIdle}
	snap := func(first, second freshPaneLook) freshBoundaryReading {
		return freshBoundaryReading{Source: freshBoundarySnapshot, First: first, Second: second}
	}
	with := func(r freshBoundaryReading, f func(*freshBoundaryReading)) freshBoundaryReading {
		f(&r)
		return r
	}
	for _, tc := range []struct {
		name     string
		r        freshBoundaryReading
		declared bool
		hold     string
	}{
		{"idle on both looks", snap(idle, idle), true, ""},
		{"busy on the first look", snap(freshPaneLook{State: contentBusy}, freshPaneLook{}), true, freshHoldTurnRunning},
		{"busy on the second look", snap(idle, freshPaneLook{State: contentBusy}), true, freshHoldTurnRunning},
		{"a pending choice on the first look", snap(freshPaneLook{State: contentIndeterminate, PendingChoice: true}, freshPaneLook{}), true, freshHoldPendingInteraction},
		{"a pending choice on the second look", snap(idle, freshPaneLook{State: contentIndeterminate, PendingChoice: true}), true, freshHoldPendingInteraction},
		{"a pending interaction beside idle looks", with(snap(idle, idle), func(r *freshBoundaryReading) { r.Pending = pendingInteractionYes }), true, freshHoldPendingInteraction},
		{"a pending interaction beside an indeterminate look", with(snap(freshPaneLook{State: contentIndeterminate}, freshPaneLook{}), func(r *freshBoundaryReading) { r.Pending = pendingInteractionYes }), false, freshHoldPendingInteraction},
		{"a pending interaction it could not read", with(snap(idle, idle), func(r *freshBoundaryReading) { r.Pending = pendingInteractionUnknown }), true, freshHoldUnreadable},
		{"background work beside idle looks", with(snap(idle, idle), func(r *freshBoundaryReading) { r.Background = freshBackgroundRunning }), true, freshHoldBackgroundWork},
		{"background work it could not read", with(snap(idle, idle), func(r *freshBoundaryReading) { r.Background = freshBackgroundUnreadable }), true, freshHoldUnreadable},
		{"a first look that erred", snap(freshPaneLook{State: contentError}, freshPaneLook{}), true, freshHoldUnreadable},
		{"a first look cut off by the bound", snap(freshPaneLook{State: contentUnread}, freshPaneLook{}), false, freshHoldUnreadable},
		{"a second look cut off by the bound", snap(idle, freshPaneLook{State: contentUnread}), true, freshHoldUnreadable},
		{"indeterminate, a prompt declared", snap(freshPaneLook{State: contentIndeterminate}, freshPaneLook{}), true, freshHoldNoIdlePrompt},
		{"indeterminate, no prompt declared", snap(freshPaneLook{State: contentIndeterminate}, freshPaneLook{}), false, ""},
		{"a turn in progress", freshBoundaryReading{Source: freshBoundaryTurn, Turn: freshTurnActive}, false, freshHoldTurnRunning},
		{"a turn read that could not tell", freshBoundaryReading{Source: freshBoundaryTurn, Turn: freshTurnUnreadable}, false, freshHoldUnreadable},
		{"no turn in progress", freshBoundaryReading{Source: freshBoundaryTurn, Turn: freshTurnNone}, true, ""},
		{"an unobservable leaf", freshBoundaryReading{Source: freshBoundaryUnobservable}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := freshCycleHold(tc.r, tc.declared); got != tc.hold {
				t.Fatalf("hold %q, want %q (reading %+v)", got, tc.hold, tc.r)
			}
		})
	}
}

// pendingChoiceLeaf is a runtime whose pane shows a menu awaiting a choice.
type pendingChoiceLeaf struct{ runtime.Provider }

// SnapshotIdle reads a pending choice.
func (pendingChoiceLeaf) SnapshotIdle(string) (bool, error) {
	return false, runtime.ErrIdlePendingChoice
}

// hungLookLeaf is a runtime whose pane snapshots never answer.
type hungLookLeaf struct {
	runtime.Provider
	done chan struct{}
}

// SnapshotIdle blocks until its test ends.
func (l hungLookLeaf) SnapshotIdle(string) (bool, error) {
	<-l.done
	return false, errors.New("pane read after its test ended")
}

// TestFreshCycleBoundaryReadsChoicesAndTheBound (ga-3795tj): the boundary
// read takes a pane's pending choice as a pending interaction, and a look
// that does not answer within its bound as unread, so both hold the cycle.
func TestFreshCycleBoundaryReadsChoicesAndTheBound(t *testing.T) {
	r := readFreshCycleBoundary(context.Background(), pendingChoiceLeaf{runtime.NewFake()}, "s")
	if !r.First.PendingChoice || freshCycleHold(r, true) != freshHoldPendingInteraction {
		t.Fatalf("reading %+v, want the pending choice to hold the cycle", r)
	}
	leaf := hungLookLeaf{Provider: runtime.NewFake(), done: make(chan struct{})}
	t.Cleanup(func() { close(leaf.done) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	r = readFreshCycleBoundary(ctx, leaf, "s")
	if r.First.State != contentUnread || freshCycleHold(r, false) != freshHoldUnreadable {
		t.Fatalf("reading %+v, want a look past its bound unread, holding the cycle", r)
	}
}

// TestFreshCycleWantsTheLaneBesideTheContentClock (ga-3795tj): the pass
// asks the lane for the panes of the rows whose fresh cycle is due beside
// the content clock's, in the one set the lane reads, and for those rows'
// turns alone.
func TestFreshCycleWantsTheLaneBesideTheContentClock(t *testing.T) {
	c := idleCase(t, idleCity(), -1, contentUnread, "provider", "claude")
	b, err := c.store.Create(sessionRow("fresh", "template", "worker", "session_name", "s-fresh", "wake_mode", "fresh", "state", "active"))
	if err != nil {
		t.Fatal(err)
	}
	c.w.Census = readCensus(t, gatherNow, censusLegs(rowLeg, c.store))
	k := rowKeyOf(b.ID)
	c.a.Snapshot.Entries[k] = &selectionEntry{Key: k, Liveness: livenessAlive, Desired: desireWake, AssignedWork: &assignedWorkView{BeadID: "gw-new", RequiresFreshCycle: true}}
	p := newPlanner(newFakePlannerClock(plannerT0), func() time.Duration { return time.Minute }, nil, newInflightMap(), nil, io.Discard)
	cache := newObserveCache()
	p.observations = func() *ObservationCache { return cache.ObservationCache }
	p.idleWants(c.w, c.a)
	if want := (map[string]bool{"s-heal": true, "s-fresh": true}); !maps.Equal(cache.contentWanted(), want) {
		t.Fatalf("content wanted %v, want %v", cache.contentWanted(), want)
	}
	if want := (map[string]bool{"s-fresh": true}); !maps.Equal(cache.turnsWanted(), want) {
		t.Fatalf("turns wanted %v, want %v", cache.turnsWanted(), want)
	}
}
