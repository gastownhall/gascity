package main

import (
	"context"
	"errors"
	"fmt"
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
// is not stopped when a reassign makes its cycle due (the lane's busy pane
// keeps the arm from proposing it, and a proposed cycle is refused), and
// stays on its previous bead however long the turn runs; the first pass
// after the leaf reads idle cycles it onto the new bead.
func TestFreshCycleV2DefersWhileBusy(t *testing.T) {
	s, leaf := freshBoundarySim(t, closedOldBead(), true)
	for range 10 {
		s.settle()
		s.advance(simPatrol)
	}
	cycles, busy := freshCycleRounds(s, "fresh-cycle-busy")
	if kills := simKills(s); busy != cycles || kills != 0 || s.gc1()[session.CurrentBeadIDKey] != "gw-old" {
		t.Fatalf("fresh cycles %d (busy refusals %d), kills %d, row %v; want the cycle held on gw-old while the turn runs", cycles, busy, kills, s.gc1())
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
	cur, err := env.store.Get(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	cfgNames := configuredSessionNames(env.cfg, "", env.store)
	reconcileSessionBeadsTraced(
		context.Background(), env.city, []beads.Bead{cur}, env.desiredState, cfgNames, env.cfg, sp, env.store,
		nil, []beads.Bead{freshLegacyWork}, nil, nil, env.dt, map[string]int{"witness": 1}, false, nil, "", nil,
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

// TestFreshCycleV2DefersWhileProtocolTurnRuns (ga-3795tj AC-6): under the v2
// reconciler a row whose protocol leaf reports a turn in progress is not
// stopped: every proposed cycle is refused with the turn-running hold. Once
// no turn is in progress the first pass past the refusal's backoff cycles
// it.
func TestFreshCycleV2DefersWhileProtocolTurnRuns(t *testing.T) {
	var leaf *freshTurnLeaf
	s := freshSimWith(t, simOpts{leaf: func(sp *simProvider) runtime.Provider {
		leaf = &freshTurnLeaf{simProvider: sp}
		leaf.turn.Store("turn-1")
		return leaf
	}}, closedOldBead())
	for range 10 {
		s.settle()
		s.advance(simPatrol)
	}
	cycles, busy := freshCycleRounds(s, causeFreshCycleBusy)
	if kills := simKills(s); cycles == 0 || busy != cycles || kills != 0 {
		t.Fatalf("fresh cycles %d (busy refusals %d), kills %d; want every proposed cycle held while the turn runs", cycles, busy, kills)
	}
	leaf.turn.Store("")
	for i := time.Duration(0); i < backoffMax+simPatrol && simKills(s) == 0; i += simPatrol {
		s.settle()
		s.advance(simPatrol)
	}
	if simKills(s) != 1 {
		t.Fatalf("kills %d; want one cycle once no turn is in progress", simKills(s))
	}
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

// TestFreshCycleV2ForcesPastDrainTimeout (ga-3795tj AC-7): under the v2
// reconciler a fresh cycle held on one new bead for longer than the agent's
// drain_timeout (5m by default) is stopped though the pane still reads a
// turn running; its stop reads no boundary, and the planner logs and traces
// it as forced with the time held and the last hold.
func TestFreshCycleV2ForcesPastDrainTimeout(t *testing.T) {
	s, leaf := freshBoundarySim(t, closedOldBead(), true)
	var log strings.Builder
	s.p.stderr = &log
	start := s.clk.Now()
	var forced []rowTrace
	for i := 0; simKills(s) == 0 && i < 60; i++ {
		s.settle()
		for _, tr := range s.p.out.record.Load().FreshCycleTraces {
			if tr.Reason == string(TraceReasonFreshCycleForced) {
				forced = append(forced, tr)
			}
		}
		s.advance(simPatrol)
	}
	held := s.clk.Now().Sub(start)
	if kills := simKills(s); kills != 1 || !leaf.busy.Load() || held < 5*time.Minute {
		t.Fatalf("kills %d after %s held (pane busy %v), want one forced cycle past the 5m drain_timeout", kills, held, leaf.busy.Load())
	}
	if len(forced) != 1 || forced[0].Outcome != string(TraceOutcomeRestart) || forced[0].Site != TraceSiteReconcilerBeadReassignCycle ||
		forced[0].Detail["last_hold"] != freshHoldTurnRunning || forced[0].Detail["drain_timeout"] != "5m0s" || forced[0].Detail["held_for"] == "" {
		t.Fatalf("forced traces %+v, want one fresh_cycle_forced restart naming the time held and the last hold", forced)
	}
	if !strings.Contains(log.String(), "(gw-old → gw-new) (forced: held "+forced[0].Detail["held_for"].(string)+", drain_timeout 5m0s, last hold turn-running)") {
		t.Fatalf("forced line missing\nlog: %s", log.String())
	}
	for range 4 {
		s.settle()
		s.advance(simPatrol)
	}
	if b, _ := s.legs[0].backing.Get("gc-1"); simKills(s) != 1 || b.Metadata[session.CurrentBeadIDKey] != "gw-new" {
		t.Fatalf("kills %d, row %v; want one cycle onto gw-new", simKills(s), b.Metadata)
	}
	if n := stopNeeds(&World{}, intent{Kind: intentStop, Reason: decideFreshCycle, ForcedCycle: true}); n.FreshBoundary {
		t.Fatal("a forced cycle's stop reads its boundary")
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
