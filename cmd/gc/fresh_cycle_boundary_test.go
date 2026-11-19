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
