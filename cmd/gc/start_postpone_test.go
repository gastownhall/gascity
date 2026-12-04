package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/resilience"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// startPostponement is the typed error a start's launch command produces when
// it exits 81: this session's own wait (the tmux shape, pane text included),
// never endpoint capacity.
func startPostponement(name, pane string) error {
	return &runtime.StartPostponedError{
		ExitCode: runtime.ExitCodeStartPostponed,
		Err:      fmt.Errorf("%w: session %q; last pane output:\n%s", runtime.ErrSessionDiedDuringStartup, name, pane),
	}
}

// A start its own launch command postponed is not endpoint evidence: the
// endpoint breaker stays closed with no trip, the poison valve learns
// nothing, and a peer on the same endpoint is admitted and starts on the
// next pass.
func TestExecutePlannedStarts_StartPostponedKeepsEndpointClosedAndValveAlone(t *testing.T) {
	e := newCapacityEnv(t, true, "sky", "peer")
	c := e.pendingCreate(t, "sky", "e", map[string]string{"wake_attempts": "2", "session_key": "conv-1"})
	e.sp.StartErrors["sky"] = startPostponement("sky", "waiting for trust grant")

	if woken := e.start(context.Background(), c); woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	const k = capacityTestEndpoint
	if st := e.breakerStatus(k); st.State != resilience.StateClosed || st.Trips != 0 {
		t.Fatalf("breaker = %v trips=%d, want closed and never tripped by a postponement", st.State, st.Trips)
	}
	e.guard.mu.Lock()
	endpoint := e.guard.endpoints[k]
	refusalSeq, refusals, valve := 0, 0, 0
	if endpoint != nil {
		refusalSeq, refusals, valve = endpoint.refusalSeq, len(endpoint.refusals), len(endpoint.valve)
	}
	e.guard.mu.Unlock()
	if refusalSeq != 0 || refusals != 0 || valve != 0 {
		t.Fatalf("endpoint refusal bookkeeping after a postponement: refusalSeq=%d refusals=%d valve=%d, want all zero", refusalSeq, refusals, valve)
	}

	// The row reads as the launch command's own wait, not a failure.
	got := e.bead(t, c.info.ID)
	if got.Status != "open" || got.Metadata["pending_create_claim"] != "true" {
		t.Fatalf("row status=%q claim=%q, want the pending create kept open", got.Status, got.Metadata["pending_create_claim"])
	}
	if got.Metadata["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want the in-flight lease released", got.Metadata["last_woke_at"])
	}
	if got.Metadata["wake_attempts"] != "2" {
		t.Fatalf("wake_attempts=%q, want no wake-failure accrual", got.Metadata["wake_attempts"])
	}
	if n := startupHealthCount(t, e.store, "sky"); n != 0 {
		t.Fatalf("startup-health episode count = %d, want 0", n)
	}
	// The launch-command wait is already fully attributed; the reconciler does
	// not peek for a rate-limit screen, and the session layer's stale-key arm
	// leaves it alone: one launch, the conversation kept.
	if n := e.sp.CountCalls("Peek", "sky"); n != 0 {
		t.Fatalf("provider Peek calls = %d, want no rate-limit peek for a postponement", n)
	}
	if n := e.sp.CountCalls("Start", "sky"); n != 1 {
		t.Fatalf("provider Start calls = %d, want exactly 1 launch for a postponement", n)
	}
	if got := got.Metadata["session_key"]; got != "conv-1" {
		t.Fatalf("session_key = %q, want conv-1 kept (a postponement is not a stale key)", got)
	}
	if !strings.Contains(e.log.String(), "outcome=start_postponed") {
		t.Fatalf("stderr = %q, want outcome=start_postponed", e.log.String())
	}

	// A peer on the same endpoint is admitted and starts on the next pass.
	peer := e.pendingCreate(t, "peer", "e", nil)
	if woken := e.start(context.Background(), e.refreshed(peer)); woken != 1 {
		t.Fatalf("peer woken = %d, want 1", woken)
	}
	if !e.sp.IsRunning("peer") {
		t.Fatal("the peer did not start after a postponement on its endpoint")
	}
	if st := e.breakerStatus(k); st.State != resilience.StateClosed || st.Trips != 0 {
		t.Fatalf("breaker after the peer = %v trips=%d, want still closed", st.State, st.Trips)
	}
}

// A half-open endpoint's probe that its launch command postponed decides
// nothing about the endpoint: the probe is released without a failure or a
// success recorded, the breaker stays half-open with its trip count, and the
// next pass probes with a different session.
func TestExecutePlannedStarts_HalfOpenPostponedProbeReleasesWithoutVerdict(t *testing.T) {
	e := newCapacityEnv(t, true, "s1", "s2")
	s1 := e.pendingCreate(t, "s1", "e", nil)
	s2 := e.pendingCreate(t, "s2", "e", nil)
	e.openEndpoint(t)
	e.makeProbeDue()
	before := e.breakerStatus(capacityTestEndpoint)
	e.sp.StartErrors["s1"] = startPostponement("s1", "trust grant pending")

	e.start(context.Background(), s1, s2)

	if n := e.sp.CountCalls("Start", "s1"); n != 1 {
		t.Fatalf("s1 Start calls = %d, want exactly 1: the probe postponed, not retried fresh", n)
	}
	if n := e.sp.CountCalls("Start", "s2"); n != 0 {
		t.Fatalf("s2 Start calls = %d, want no herd admitted while the probe is undecided", n)
	}
	deferred := 0
	for _, r := range e.records(TraceSiteLifecycleStartRun) {
		if r.OutcomeCode == TraceOutcomeDeferredByEndpointCapacity {
			deferred++
		}
	}
	if deferred != 1 {
		t.Fatalf("deferred_by_endpoint_capacity records = %d, want 1 (s2)", deferred)
	}
	after := e.breakerStatus(capacityTestEndpoint)
	if after.State != resilience.StateHalfOpen {
		t.Fatalf("breaker = %v after a postponed probe, want still half-open (no failure, no success recorded)", after.State)
	}
	if after.Trips != before.Trips {
		t.Fatalf("trips = %d after a postponed probe, want unchanged %d", after.Trips, before.Trips)
	}

	// The released probe goes to a different session on the next pass, and
	// its success — not the postponement — closes the endpoint.
	if woken := e.start(context.Background(), e.refreshed(s2)); woken != 1 {
		t.Fatalf("second pass woken = %d, want 1 (s2 as the fresh probe)", woken)
	}
	if n := e.sp.CountCalls("Start", "s2"); n != 1 {
		t.Fatalf("s2 Start calls = %d, want 1 as the next probe", n)
	}
	final := e.breakerStatus(capacityTestEndpoint)
	if final.State != resilience.StateClosed || final.Trips != before.Trips {
		t.Fatalf("breaker after s2's probe = %v trips=%d, want closed with trips still %d", final.State, final.Trips, before.Trips)
	}
}

// The memo's wait is the allocator's veto backoff: 10s doubling from the
// base, capped at 5m; an expired or cleared record vetoes nothing, and a
// cleared session's next postponement waits from the start again.
func TestStartPostponeMemoDoublesCapsClearsAndExpires(t *testing.T) {
	var nilMemo *startPostponeMemo
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	nilMemo.note("s", now)
	nilMemo.clear("s")
	if _, ok := nilMemo.until("s", now); ok {
		t.Fatal("a nil memo vetoes a start")
	}

	m := newStartPostponeMemo()
	for i, want := range []time.Duration{
		10 * time.Second, 20 * time.Second, 40 * time.Second,
		80 * time.Second, 160 * time.Second, 5 * time.Minute, 5 * time.Minute,
	} {
		if got := m.note("s", now); got != want {
			t.Fatalf("note %d wait = %s, want %s", i+1, got, want)
		}
	}
	if until, ok := m.until("s", now); !ok || !until.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("until = %v ok=%v, want the capped wait", until, ok)
	}
	if _, ok := m.until("s", now.Add(5*time.Minute+time.Second)); ok {
		t.Fatal("an expired wait still vetoes")
	}
	m.clear("s")
	if _, ok := m.until("s", now); ok {
		t.Fatal("a cleared memo vetoes")
	}
	if got := m.note("s", now); got != 10*time.Second {
		t.Fatalf("wait after clear = %s, want the base again", got)
	}
}

// A postponed start of a legacy asleep session is a wait, not a wake failure:
// PreWake is restored (state, sleep reason, in-flight lease), no
// startup-health episode accrues, the log names the declared retry wait, and
// the memo vetoes the next launch until that wait elapses — cleared by the
// start that then commits.
func TestExecutePlannedStarts_StartPostponedRestoresAsleepRowAndVetoesRetry(t *testing.T) {
	e := newCapacityEnv(t, true, "nap")
	c := e.session(t, "nap", "e", map[string]string{
		"session_name":       "nap",
		"template":           "nap",
		"state":              "asleep",
		"sleep_reason":       "idle_timeout",
		"generation":         "1",
		"continuation_epoch": "1",
		"instance_token":     "tok-nap",
	})
	memo := newStartPostponeMemo()
	e.startOptions = append(e.startOptions, withStartPostponeMemo(memo))
	e.sp.StartErrors["nap"] = startPostponement("nap", "still waiting on the trust grant")

	if woken := e.start(context.Background(), c); woken != 0 {
		t.Fatalf("woken = %d, want 0", woken)
	}

	got := e.bead(t, c.info.ID)
	if got.Status != "open" {
		t.Fatalf("row status = %q, want open", got.Status)
	}
	if got.Metadata["state"] != "asleep" || got.Metadata["sleep_reason"] != "idle_timeout" {
		t.Fatalf("state=%q sleep_reason=%q, want the pre-wake row restored", got.Metadata["state"], got.Metadata["sleep_reason"])
	}
	if got.Metadata["last_woke_at"] != "" {
		t.Fatalf("last_woke_at = %q, want the in-flight lease released", got.Metadata["last_woke_at"])
	}
	if n := startupHealthCount(t, e.store, "nap"); n != 0 {
		t.Fatalf("startup-health episode count = %d, want 0", n)
	}
	if !strings.Contains(e.log.String(), "postponed by its launch command; retrying after 10s") {
		t.Fatalf("stderr = %q, want the declared retry wait", e.log.String())
	}
	until, ok := memo.until(c.info.ID, e.clk.Now())
	if !ok || !until.Equal(e.clk.Now().Add(10*time.Second)) {
		t.Fatalf("memo until = %v ok=%v, want now+10s", until, ok)
	}
	e.clk.Advance(11 * time.Second)
	if _, ok := memo.until(c.info.ID, e.clk.Now()); ok {
		t.Fatal("the veto outlived its declared wait")
	}

	// The start that commits ends the wait, whenever it was noted.
	memo.note(c.info.ID, e.clk.Now())
	delete(e.sp.StartErrors, "nap")
	if woken := e.start(context.Background(), e.refreshed(c)); woken != 1 {
		t.Fatalf("woken = %d, want 1 after the wait elapsed", woken)
	}
	if _, ok := memo.until(c.info.ID, e.clk.Now()); ok {
		t.Fatal("a committed start must clear the veto")
	}
}

// The two declared waits stay distinct, one contrast driving the same guard,
// endpoint and row shape through both: an exit-75 capacity refusal is
// endpoint evidence (the breaker trips, the valve learns, a peer defers
// behind the open endpoint), while an exit-81 postponement is the session's
// own (nothing endpoint-wide moves, the peer starts). Pins exit 75's
// behavior unchanged.
func TestExecutePlannedStarts_Exit75StillTripsWhileExit81DoesNot(t *testing.T) {
	cenv := newCapacityEnv(t, true, "c1", "c2")
	c1 := cenv.pendingCreate(t, "c1", "e", nil)
	cenv.sp.StartErrors["c1"] = capacityRefusal("c1", "native broker tunnel is not listening")
	if woken := cenv.start(context.Background(), c1); woken != 0 {
		t.Fatalf("capacity: woken = %d, want 0", woken)
	}
	if st := cenv.breakerStatus(capacityTestEndpoint); st.State != resilience.StateOpen || st.Trips != 1 {
		t.Fatalf("capacity: breaker = %v trips=%d, want open after one refusal", st.State, st.Trips)
	}
	cenv.guard.mu.Lock()
	endpoint := cenv.guard.endpoints[capacityTestEndpoint]
	refusals := 0
	if endpoint != nil {
		refusals = len(endpoint.refusals)
	}
	cenv.guard.mu.Unlock()
	if refusals != 1 {
		t.Fatalf("capacity: refusal bookkeeping = %d, want the valve to learn", refusals)
	}
	c2 := cenv.pendingCreate(t, "c2", "e", nil)
	if woken := cenv.start(context.Background(), cenv.refreshed(c2)); woken != 0 {
		t.Fatalf("capacity: peer woken = %d, want 0 behind the open endpoint", woken)
	}

	post := newCapacityEnv(t, true, "p1", "p2")
	p1 := post.pendingCreate(t, "p1", "e", nil)
	post.sp.StartErrors["p1"] = startPostponement("p1", "waiting on the trust grant")
	if woken := post.start(context.Background(), p1); woken != 0 {
		t.Fatalf("postponement: woken = %d, want 0", woken)
	}
	if st := post.breakerStatus(capacityTestEndpoint); st.State != resilience.StateClosed || st.Trips != 0 {
		t.Fatalf("postponement: breaker = %v trips=%d, want closed and never tripped", st.State, st.Trips)
	}
	p2 := post.pendingCreate(t, "p2", "e", nil)
	if woken := post.start(context.Background(), post.refreshed(p2)); woken != 1 {
		t.Fatalf("postponement: peer woken = %d, want 1 (the wait is not the endpoint's)", woken)
	}
	if !post.sp.IsRunning("p2") {
		t.Fatal("postponement: the peer did not start")
	}
}

// The wake gate: a session whose own launch command declared a wait holds
// its relaunch — no start offered, no wake budget consumed (the budget goes
// to a peer), no write to the row, no endpoint bookkeeping — until the
// declared wait elapses; the start that then runs clears the veto.
func TestReconcileSessionBeads_PostponementHoldsWakeWithoutBudget(t *testing.T) {
	e := newCapacityEnv(t, true, "hold", "mate")
	e.limitToOneWake()
	memo := newStartPostponeMemo()
	e.startOptions = append(e.startOptions, withStartPostponeMemo(memo))
	hold := e.pendingCreate(t, "hold", "e", nil)
	mate := e.pendingCreate(t, "mate", "f", nil)
	// What the commit arm noted when hold's launch command postponed it
	// (AC-4): a declared 10s wait.
	memo.note(hold.info.ID, e.clk.Now())
	before := e.bead(t, hold.info.ID)

	if woken := e.reconcileTraced(before, e.bead(t, mate.info.ID)); woken != 1 {
		t.Fatalf("woken = %d, want 1 (the peer)", woken)
	}
	if e.sp.CountCalls("Start", "mate") != 1 || e.sp.CountCalls("Start", "hold") != 0 {
		t.Fatalf("Start calls = %v, want only the peer's", e.sp.SnapshotCalls())
	}
	for _, r := range e.records(TraceSiteReconcilerWakeDecision) {
		if r.SessionName == "hold" && r.OutcomeCode == TraceOutcomeStartCandidate {
			t.Fatal("a session inside its declared wait became a start candidate")
		}
	}
	deferred := 0
	for _, r := range e.records(TraceSiteReconcilerWakeDecision) {
		if r.SessionName == "hold" && r.OutcomeCode == TraceOutcomeDeferredByStartPostponement {
			deferred++
		}
	}
	if deferred != 1 {
		t.Fatalf("deferred_by_start_postponement decisions = %d, want 1", deferred)
	}
	// The gate defers the session's own start only: no endpoint counts it
	// (a postponement is not endpoint evidence).
	for _, r := range e.records(TraceSiteEndpointCapacityBreaker) {
		if r.Fields["deferred_wake"] == 1 {
			t.Fatalf("endpoint tick = %v, want the gated wake not counted as endpoint-deferred", r.Fields)
		}
	}
	after := e.bead(t, hold.info.ID)
	for _, key := range []string{"last_woke_at", "generation", "instance_token", "currently_processing_bead_id"} {
		if after.Metadata[key] != before.Metadata[key] {
			t.Fatalf("gated row %s = %q, want unchanged %q", key, after.Metadata[key], before.Metadata[key])
		}
	}

	// The declared wait elapses; the next pass offers the start, and the
	// start that runs clears the veto.
	e.clk.Advance(11 * time.Second)
	if woken := e.reconcileTraced(e.bead(t, hold.info.ID)); woken != 1 {
		t.Fatalf("woken after the wait = %d, want 1", woken)
	}
	if e.sp.CountCalls("Start", "hold") != 1 {
		t.Fatalf("Start calls for hold = %d, want 1 after the wait elapsed", e.sp.CountCalls("Start", "hold"))
	}
	if !e.sp.IsRunning("hold") {
		t.Fatal("hold did not start after its declared wait elapsed")
	}
	if _, ok := memo.until(hold.info.ID, e.clk.Now()); ok {
		t.Fatal("the start that ran must clear the declared wait")
	}
}

// Consecutive postponements double the declared wait through the real gate:
// the second pass inside the first wait offers nothing, and the
// postponement after the wait elapsed declares twice the wait.
func TestReconcileSessionBeads_PostponementWaitDoublesThroughTheGate(t *testing.T) {
	e := newCapacityEnv(t, true, "doubler")
	memo := newStartPostponeMemo()
	e.startOptions = append(e.startOptions, withStartPostponeMemo(memo))
	d := e.pendingCreate(t, "doubler", "e", nil)
	e.sp.StartErrors["doubler"] = startPostponement("doubler", "first declared wait")

	if woken := e.reconcileTraced(e.bead(t, d.info.ID)); woken != 0 {
		t.Fatalf("woken = %d, want 0 for a postponed start", woken)
	}
	if until, ok := memo.until(d.info.ID, e.clk.Now()); !ok || !until.Equal(e.clk.Now().Add(10*time.Second)) {
		t.Fatalf("first wait = %v ok=%v, want 10s", until, ok)
	}
	launched := e.sp.CountCalls("Start", "doubler")

	// Inside the first declared wait the gate offers nothing.
	if woken := e.reconcileTraced(e.bead(t, d.info.ID)); woken != 0 {
		t.Fatalf("woken inside the wait = %d, want 0", woken)
	}
	if n := e.sp.CountCalls("Start", "doubler"); n != launched {
		t.Fatalf("Start calls inside the wait = %d, want unchanged %d", n, launched)
	}

	e.clk.Advance(11 * time.Second)
	e.sp.StartErrors["doubler"] = startPostponement("doubler", "second declared wait")
	if woken := e.reconcileTraced(e.bead(t, d.info.ID)); woken != 0 {
		t.Fatalf("woken after the first wait = %d, want 0 (postponed again)", woken)
	}
	if n := e.sp.CountCalls("Start", "doubler"); n <= launched {
		t.Fatalf("Start calls after the wait = %d, want more than %d (the gate offered the start)", n, launched)
	}
	if until, ok := memo.until(d.info.ID, e.clk.Now()); !ok || !until.Equal(e.clk.Now().Add(20*time.Second)) {
		t.Fatalf("second wait = %v ok=%v, want 20s", until, ok)
	}
}

// The memo's retention on a completed reconcile read drops only the waits of
// sessions absent from the read; a partial read drops nothing.
func TestStartPostponeMemoRetainDropsOnlyAbsentRowsOnCompleteReads(t *testing.T) {
	var nilMemo *startPostponeMemo
	nilMemo.retain(false, nil)

	now := time.Date(2026, 12, 4, 13, 0, 0, 0, time.UTC)
	m := newStartPostponeMemo()
	m.note("gone", now)
	m.note("here", now)

	m.retain(true, []sessionpkg.Info{{ID: "here"}})
	if _, ok := m.until("gone", now); !ok {
		t.Fatal("a partial read dropped a live wait")
	}

	m.retain(false, []sessionpkg.Info{{ID: "here"}})
	if _, ok := m.until("gone", now); ok {
		t.Fatal("a session absent from the complete read kept its wait")
	}
	if _, ok := m.until("here", now); !ok {
		t.Fatal("a session present in the complete read lost its wait")
	}
}

// An async start whose commit-time refresh fails settles a postponement like
// the commit arm does: the drifted create is held (no rollback, no runtime
// cleanup), the memo notes the wait, and the lifecycle outcome is
// start_postponed.
func TestCommitAsyncStartResult_PostponedSettlesWithoutRollbackOrCleanup(t *testing.T) {
	store := beads.NewMemStore()
	clk := driftNow()
	b := createDriftedPendingCreate(t, store, clk, nil)
	memo := newStartPostponeMemo()
	result := driftStartResult(t, b, clk)
	result.outcome = TraceOutcomeStartPostponed
	result.err = startPostponement(driftSessionName, "trust grant not given yet")
	result.startPostponed = true
	result.rollbackPending = true
	result.prepared.postponeMemo = memo

	committed, stderr := commitDrift(t, result, runtime.NewFake(), store, clk)

	if committed {
		t.Fatal("a postponed start must not commit")
	}
	if !strings.Contains(stderr, "outcome=start_postponed") {
		t.Fatalf("stderr = %q, want outcome=start_postponed", stderr)
	}
	got := mustGetBead(t, store, b.ID)
	if got.Status == "closed" || got.Metadata["pending_create_claim"] != "true" {
		t.Fatalf("row status=%q claim=%q, want the drifted create held, not rolled back", got.Status, got.Metadata["pending_create_claim"])
	}
	until, ok := memo.until(b.ID, clk.Now())
	if !ok || !until.Equal(clk.Now().Add(10*time.Second)) {
		t.Fatalf("memo until = %v ok=%v, want now+10s", until, ok)
	}
}
