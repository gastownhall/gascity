package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/resilience"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// startPostponement is the typed error a provider returns when the launched
// command exits 81 during startup: the tmux shape, pane text included.
func startPostponement(name, pane string) error {
	return &runtime.StartPostponedError{
		ExitCode: runtime.ExitCodeStartPostponed,
		Err:      fmt.Errorf("%w: session %q; last pane output:\n%s", runtime.ErrSessionDiedDuringStartup, name, pane),
	}
}

// execStartPostponement is the exec provider's exit-81 start error: the
// command's own failure, with no startup-death wrap.
func execStartPostponement(name string) error {
	return &runtime.StartPostponedError{
		ExitCode: runtime.ExitCodeStartPostponed,
		Err:      fmt.Errorf("exec start %q: exit status %d: waiting for the workspace lease", name, runtime.ExitCodeStartPostponed),
	}
}

// capacityValveSnapshot is capacityTestEndpoint's valve history and event
// counters, which a start postponement must leave alone.
type capacityValveSnapshot struct {
	valve      map[string]capacityValveState
	refusals   map[string]int
	refusalsBy map[string]int
	refusalSeq int
	successes  int
	closes     int
}

func (e *capacityEnv) valveSnapshot() capacityValveSnapshot {
	e.guard.mu.Lock()
	defer e.guard.mu.Unlock()
	st := e.guard.endpoints[capacityTestEndpoint]
	if st == nil {
		return capacityValveSnapshot{}
	}
	return capacityValveSnapshot{valve: maps.Clone(st.valve), refusals: maps.Clone(st.refusals), refusalsBy: maps.Clone(st.refusalsBy), refusalSeq: st.refusalSeq, successes: st.successes, closes: st.closes}
}

func (s capacityValveSnapshot) equal(o capacityValveSnapshot) bool {
	return maps.Equal(s.valve, o.valve) && maps.Equal(s.refusals, o.refusals) && maps.Equal(s.refusalsBy, o.refusalsBy) && s.refusalSeq == o.refusalSeq &&
		s.successes == o.successes && s.closes == o.closes
}

// A session's own postponement is not evidence about its endpoint: the closed
// breaker stays closed with no trip, the template's valve history is
// untouched, and a peer on the same endpoint is admitted and started next.
func TestStartPostponed_LeavesClosedEndpointAndValveAlone(t *testing.T) {
	e := newCapacityEnv(t, true, "held", "peer")
	const k = capacityTestEndpoint
	held := e.pendingCreate(t, "held", "e", nil)
	peer := e.pendingCreate(t, "peer", "e", nil)
	// Give the held template valve history: an earlier capacity refusal,
	// then a peer's success closes the endpoint again.
	refuseAt(t, e, "earlier-held", "held")
	peerSuccess(t, e)
	before := e.breakerStatus(k)
	if before.State != resilience.StateClosed || before.Trips != 1 {
		t.Fatalf("setup breaker = %v trips=%d, want closed after one trip", before.State, before.Trips)
	}
	valveBefore := e.valveSnapshot()
	if _, ok := valveBefore.valve["held"]; !ok {
		t.Fatal("setup left the held template no valve history; the test premise is broken")
	}
	e.sp.StartErrors["held"] = startPostponement("held", "waiting for the workspace lease")

	if woken := e.start(context.Background(), held); woken != 0 {
		t.Fatalf("woken = %d, want 0 for a postponed start", woken)
	}

	if n := e.sp.CountCalls("Start", "held"); n != 1 {
		t.Fatalf("held Start calls = %d, want 1", n)
	}
	if st := e.breakerStatus(k); st.State != resilience.StateClosed || st.Trips != before.Trips {
		t.Fatalf("breaker = %v trips=%d after a postponement, want closed with trips %d", st.State, st.Trips, before.Trips)
	}
	if after := e.valveSnapshot(); !after.equal(valveBefore) {
		t.Fatalf("valve history changed by a postponement:\nbefore %+v\nafter  %+v", valveBefore, after)
	}
	if recs := e.records(TraceSiteLifecycleStartCapacityRefused); len(recs) != 0 {
		t.Fatalf("capacity_refused records = %v, want none for a postponement", recs)
	}

	if woken := e.start(context.Background(), peer); woken != 1 {
		t.Fatalf("peer woken = %d, want the peer admitted and started", woken)
	}
	if n := e.sp.CountCalls("Start", "peer"); n != 1 {
		t.Fatalf("peer Start calls = %d, want 1", n)
	}
	if st := e.breakerStatus(k); st.State != resilience.StateClosed || st.Trips != before.Trips {
		t.Fatalf("breaker = %v trips=%d after the peer, want closed with trips %d", st.State, st.Trips, before.Trips)
	}
}

// A postponed start that held a half-open endpoint's probe releases it
// without a verdict: the breaker stays half-open with its trip count, and the
// next pass admits a different session as the probe.
func TestStartPostponed_ReleasesHalfOpenProbeWithoutVerdict(t *testing.T) {
	e := newCapacityEnv(t, true, "held", "peer")
	const k = capacityTestEndpoint
	held := e.pendingCreate(t, "held", "e", nil)
	peer := e.pendingCreate(t, "peer", "e", nil)
	e.openEndpoint(t)
	e.makeProbeDue()
	before := e.breakerStatus(k)
	if before.State != resilience.StateOpen {
		t.Fatalf("setup breaker = %v, want open with its probe due", before.State)
	}
	valveBefore := e.valveSnapshot()
	e.sp.StartErrors["held"] = startPostponement("held", "")

	e.start(context.Background(), held)

	if n := e.sp.CountCalls("Start", "held"); n != 1 {
		t.Fatalf("held Start calls = %d, want held admitted as the probe", n)
	}
	st := e.breakerStatus(k)
	if st.State != resilience.StateHalfOpen || st.Trips != before.Trips || st.BackoffCap != before.BackoffCap {
		t.Fatalf("breaker = %v trips=%d cap=%v, want half-open with trips %d cap %v (no RecordFailure or RecordSuccess)",
			st.State, st.Trips, st.BackoffCap, before.Trips, before.BackoffCap)
	}
	if after := e.valveSnapshot(); !after.equal(valveBefore) {
		t.Fatalf("valve history changed by a postponed probe:\nbefore %+v\nafter  %+v", valveBefore, after)
	}

	e.start(context.Background(), peer)

	if n := e.sp.CountCalls("Start", "peer"); n != 1 {
		t.Fatalf("peer Start calls = %d, want the released probe admitted to the peer", n)
	}
	if st := e.breakerStatus(k); st.State != resilience.StateClosed {
		t.Fatalf("breaker = %v after the peer's probe succeeded, want closed", st.State)
	}
}

// A postponed start undoes its PreWake and records no failure of any kind:
// no rollback, startup-health count, wake-failure count, conversation reset
// or resume failure, on the sync commit and on the async settle path, for an
// asleep session and for a never-started pending create. Both carry a
// session key, so they use the exec shape; the session manager's handling of
// the startup-death shape is covered separately.
func TestCommitStartResult_StartPostponedRestoresWithoutFailureAccounting(t *testing.T) {
	for _, mode := range []string{"sync", "async"} {
		run := func(e *capacityEnv, c startCandidate) {
			if mode == "async" {
				e.startAsync(t, c)
				return
			}
			e.start(context.Background(), c)
		}
		t.Run(mode+"/asleep", func(t *testing.T) {
			e := newCapacityEnv(t, true, "s")
			c := asleepSession(t, e, map[string]string{"wake_attempts": "2", "detached_at": "2026-03-08T11:30:00Z"})
			before := e.bead(t, c.info.ID)
			e.sp.StartErrors["s"] = execStartPostponement("s")

			run(e, c)

			if n := e.sp.CountCalls("Start", "s"); n != 1 {
				t.Fatalf("provider Start calls = %d, want 1", n)
			}
			got := e.bead(t, c.info.ID)
			if got.Status != "open" {
				t.Fatalf("row status = %q, want open", got.Status)
			}
			for _, key := range []string{"state", "sleep_reason", "detached_at", "continuation_reset_pending", "continuation_epoch", "pending_create_started_at", "last_woke_at", "wake_attempts", "session_key", "started_config_hash", "resume_failures"} {
				if got.Metadata[key] != before.Metadata[key] {
					t.Errorf("%s = %q after the postponement, want the pre-wake %q", key, got.Metadata[key], before.Metadata[key])
				}
			}
			requireNoStartFailureAccounting(t, e)
		})
		t.Run(mode+"/pending create", func(t *testing.T) {
			e := newCapacityEnv(t, true, "s")
			c := e.pendingCreate(t, "s", "e", map[string]string{"wake_attempts": "2", "session_key": "conv-1"})
			e.sp.StartErrors["s"] = execStartPostponement("s")

			run(e, c)

			got := e.bead(t, c.info.ID)
			requireHeldPendingCreate(t, got)
			if got.Metadata["last_woke_at"] != "" {
				t.Fatalf("last_woke_at = %q, want the in-flight lease released", got.Metadata["last_woke_at"])
			}
			if got.Metadata["wake_attempts"] != "2" || got.Metadata["session_key"] != "conv-1" || got.Metadata["resume_failures"] != "" {
				t.Fatalf("wake_attempts=%q session_key=%q resume_failures=%q, want no wake-failure accrual, conversation reset or resume failure",
					got.Metadata["wake_attempts"], got.Metadata["session_key"], got.Metadata["resume_failures"])
			}
			requireNoStartFailureAccounting(t, e)
		})
	}
}

// An async postponed start whose commit finds a drifted pending create settles
// uncommitted (settleUncommittedAsyncStart): the row is held with its PreWake
// undone, like a deferral, instead of rolled back.
func TestAsyncStart_StartPostponedSettleHoldsDriftedPendingCreate(t *testing.T) {
	e := newCapacityEnv(t, true, "s")
	// The row's command differs from the desired one, so the async commit
	// finds a drifted pending create it would otherwise roll back.
	c := e.pendingCreate(t, "s", "e", map[string]string{"command": "old-cmd"})
	e.sp.StartErrors["s"] = startPostponement("s", "")

	e.startAsync(t, c)

	if !strings.Contains(e.log.String(), "rolling back pending create for s") {
		t.Fatalf("log = %q, want the commit to see the drifted pending create", e.log.String())
	}
	got := e.bead(t, c.info.ID)
	requireHeldPendingCreate(t, got)
	if got.Metadata["state"] != "start-pending" || got.Metadata["last_woke_at"] != "" {
		t.Fatalf("state=%q last_woke_at=%q, want the drifted postponement's PreWake undone", got.Metadata["state"], got.Metadata["last_woke_at"])
	}
	if n := startupHealthCount(t, e.store, "s"); n != 0 {
		t.Fatalf("startup-health episode count = %d, want 0", n)
	}
}

// A postponement needs no endpoint guard: without one it still holds the
// pending create instead of taking the legacy rollback.
func TestCommitStartResult_StartPostponedWithoutGuardHoldsPendingCreate(t *testing.T) {
	e := newCapacityEnv(t, false, "s")
	c := e.pendingCreate(t, "s", "e", nil)
	e.sp.StartErrors["s"] = startPostponement("s", "")

	e.start(context.Background(), c)

	requireHeldPendingCreate(t, e.bead(t, c.info.ID))
	requireNoStartFailureAccounting(t, e)
	recs := e.records(TraceSiteLifecycleStartPostponed)
	if len(recs) != 1 {
		t.Fatalf("start_postponed records = %d, want 1", len(recs))
	}
	if f := recs[0].Fields; f["exit_code"] != runtime.ExitCodeStartPostponed || f["session_name"] != "s" {
		t.Fatalf("start_postponed fields = %v", f)
	}
}

// commandDriftingStarter rewrites its row's command while each Start runs, so
// an async commit finds the start stale and settles it uncommitted
// (settleUncommittedAsyncStart). Start returns the fake's result.
type commandDriftingStarter struct {
	*runtime.Fake
	store  beads.Store
	id     string
	drifts atomic.Int32
}

func (p *commandDriftingStarter) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if err := p.store.SetMetadata(p.id, "command", fmt.Sprintf("drifted-cmd-%d", p.drifts.Add(1))); err != nil {
		return err
	}
	return p.Fake.Start(ctx, name, cfg)
}

// Kills a postponement counted as a named-session restart: under the legacy
// session_circuit_breaker, allowing one restart per window, three postponed
// starts of a named session in a row each reach the provider and leave no
// restart on the breaker or on the row (on the sync commit, the async commit
// and the uncommitted async settle), and the start after them lands.
func TestStartPostponed_RecordsNoNamedSessionRestart(t *testing.T) {
	for _, mode := range []string{"sync", "async commit", "async settle"} {
		t.Run(mode, func(t *testing.T) {
			e := newCapacityEnv(t, true, "template-a")
			cb := e.namedIdentityBreaker(t)
			c := e.namedCandidate(t)
			drifting := &commandDriftingStarter{Fake: e.sp, store: e.store, id: c.info.ID}
			run := func(postponed bool) {
				switch {
				case mode == "sync":
					e.start(context.Background(), e.refreshed(c))
				case mode == "async settle" && postponed:
					e.startAsyncWith(t, drifting, e.refreshed(c))
				default:
					e.startAsync(t, e.refreshed(c))
				}
			}
			e.sp.StartErrors["session-a"] = startPostponement("session-a", "")

			for range 3 {
				run(true)
			}

			if n := e.sp.CountCalls("Start", "session-a"); n != 3 {
				t.Fatalf("Start calls = %d, want every postponed start to reach the provider\nlog:\n%s", n, e.log.String())
			}
			if stale := strings.Count(e.log.String(), "ignoring stale async start result for session-a"); (mode == "async settle") != (stale == 3) {
				t.Fatalf("%d starts settled uncommitted, want 3 only in the settle mode\nlog:\n%s", stale, e.log.String())
			}
			for _, snap := range cb.Snapshot(e.clk.Now().UTC()) {
				if snap.Identity == "rig-a/session-a" && (snap.RestartCount != 0 || snap.State != circuitClosed.String()) {
					t.Fatalf("breaker %s = %s with %d restarts, want closed with none after postponements", snap.Identity, snap.State, snap.RestartCount)
				}
			}
			got := e.bead(t, c.info.ID)
			if st, restarts := got.Metadata[sessionpkg.SessionCircuitStateMetadataKey], got.Metadata[sessionpkg.SessionCircuitRestartsMetadataKey]; st == sessionpkg.SessionCircuitStateOpen || restarts != "" {
				t.Fatalf("row circuit state %q restarts %q, want no restart recorded for a postponement", st, restarts)
			}

			delete(e.sp.StartErrors, "session-a")
			run(false)
			if n := e.sp.CountCalls("Start", "session-a"); n != 4 {
				t.Fatalf("Start calls = %d after the postponements, want the next start admitted\nlog:\n%s", n, e.log.String())
			}
			if !e.sp.IsRunning("session-a") {
				t.Fatal("the start after the postponements did not land")
			}
		})
	}
}

// requireNoStartFailureAccounting fails when session s's postponed start was
// committed as a failure or as an endpoint refusal.
func requireNoStartFailureAccounting(t *testing.T, e *capacityEnv) {
	t.Helper()
	const name = "s"
	if n := startupHealthCount(t, e.store, name); n != 0 {
		t.Fatalf("startup-health episode count = %d, want 0", n)
	}
	if n := e.sp.CountCalls("Peek", name); n != 0 {
		t.Fatalf("provider Peek calls = %d, want no rate-limit peek for a postponement", n)
	}
	log := e.log.String()
	if !strings.Contains(log, "start of "+name+" postponed by its launch command") {
		t.Fatalf("stderr = %q, want the postponement line", log)
	}
	if strings.Contains(log, "rolling back") || strings.Contains(log, "endpoint refused") {
		t.Fatalf("stderr = %q, want no rollback and no capacity refusal", log)
	}
	if recs := e.records(TraceSiteLifecycleStartFailed); len(recs) != 0 {
		t.Fatalf("start_failed records = %v, want none for a postponement", recs)
	}
}

// withPostponeMemo installs a fresh start-postponement memo on e's starts and
// reconciles and returns it.
func withPostponeMemo(e *capacityEnv) *startPostponeMemo {
	m := newStartPostponeMemo()
	e.startOptions = append(e.startOptions, withStartPostponeMemo(m))
	return m
}

func TestStartPostponeMemo_ScheduleClearAndRetain(t *testing.T) {
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)

	t.Run("delays double from 10s to the 5m cap", func(t *testing.T) {
		m := newStartPostponeMemo()
		for i, want := range []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 160 * time.Second, 5 * time.Minute, 5 * time.Minute} {
			if got := m.note("s", now); got != want {
				t.Fatalf("postponement %d: note = %s, want %s", i+1, got, want)
			}
			if got := m.until("s"); !got.Equal(now.Add(want)) {
				t.Fatalf("postponement %d: until = %s, want %s", i+1, got, now.Add(want))
			}
		}
	})

	t.Run("clear restarts at 10s", func(t *testing.T) {
		m := newStartPostponeMemo()
		m.note("s", now)
		m.note("s", now)
		m.clear("s")
		if got := m.until("s"); !got.IsZero() {
			t.Fatalf("until after clear = %s, want zero", got)
		}
		if got := m.note("s", now); got != 10*time.Second {
			t.Fatalf("note after clear = %s, want 10s", got)
		}
	})

	t.Run("a complete read drops closed sessions and a partial read keeps every record", func(t *testing.T) {
		m := newStartPostponeMemo()
		m.note("open", now)
		m.note("gone", now)
		m.retain(true, []sessionpkg.Info{{ID: "open"}})
		if m.until("gone").IsZero() || m.until("open").IsZero() {
			t.Fatal("a partial read dropped a record")
		}
		m.retain(false, []sessionpkg.Info{{ID: "open"}})
		if !m.until("gone").IsZero() {
			t.Fatal("a complete read kept the record of a session no longer open")
		}
		if m.until("open").IsZero() {
			t.Fatal("a complete read dropped the record of an open session")
		}
	})

	t.Run("a nil memo is a no-op", func(t *testing.T) {
		var m *startPostponeMemo
		if got := m.note("s", now); got != 0 {
			t.Fatalf("nil note = %s, want 0", got)
		}
		m.clear("s")
		m.retain(false, nil)
		if got := m.until("s"); !got.IsZero() {
			t.Fatalf("nil until = %s, want zero", got)
		}
	})
}

// A postponed session waits out its backoff at the wake gate without
// spending wake budget, taking an endpoint ticket or counting as
// endpoint-deferred demand; it is offered a start once the delay has
// elapsed, and a start that is not postponed clears its record.
func TestReconcileSessionBeads_StartPostponedSkipsWakeWithoutBudget(t *testing.T) {
	e := newCapacityEnv(t, true, "a", "c")
	m := withPostponeMemo(e)
	e.limitToOneWake()
	a := e.pendingCreate(t, "a", "e", nil)
	c := e.pendingCreate(t, "c", "e", nil)
	e.sp.StartErrors["a"] = startPostponement("a", "")

	if woken := e.reconcileTraced(e.bead(t, a.info.ID)); woken != 0 {
		t.Fatalf("first pass woken = %d, want 0 for the postponed start", woken)
	}
	retryAt := m.until(a.info.ID)
	if want := e.clk.Now().Add(10 * time.Second); !retryAt.Equal(want) {
		t.Fatalf("retry at = %s, want %s (10s after the first postponement)", retryAt, want)
	}
	e.trace = newPoolDesiredStateTestTrace("a", "c")
	e.clk.Advance(5 * time.Second)

	if woken := e.reconcileTraced(e.bead(t, a.info.ID), e.bead(t, c.info.ID)); woken != 1 {
		t.Fatalf("woken = %d, want c started with the one wake a did not spend", woken)
	}
	if na, nc := e.sp.CountCalls("Start", "a"), e.sp.CountCalls("Start", "c"); na != 1 || nc != 1 {
		t.Fatalf("Start calls a=%d c=%d, want a not restarted inside its backoff (1) and c started (1)", na, nc)
	}
	var deferred int
	for _, r := range e.records(TraceSiteReconcilerWakeDecision) {
		if r.SessionName != "a" {
			continue
		}
		switch r.OutcomeCode {
		case TraceOutcomeStartCandidate:
			t.Fatal("a inside its postponement backoff became a start candidate")
		case TraceOutcomeDeferredByStartPostponement:
			deferred++
		}
	}
	if deferred != 1 {
		t.Fatalf("deferred_by_start_postponement records for a = %d, want 1", deferred)
	}
	for _, r := range e.records(TraceSiteEndpointCapacityBreaker) {
		if n, _ := r.Fields["deferred_wake"].(int); n != 0 {
			t.Fatalf("endpoint record %v counts a postponed session as endpoint-deferred demand", r.Fields)
		}
	}

	e.clk.Advance(5 * time.Second)
	delete(e.sp.StartErrors, "a")
	if woken := e.reconcileTraced(e.bead(t, a.info.ID)); woken != 1 {
		t.Fatalf("woken = %d after the backoff, want a offered and started", woken)
	}
	if n := e.sp.CountCalls("Start", "a"); n != 2 {
		t.Fatalf("a Start calls = %d after the backoff, want 2", n)
	}
	if got := m.until(a.info.ID); !got.IsZero() {
		t.Fatalf("retry at = %s after a start that was not postponed, want the record cleared", got)
	}
}

// Pins the 10m never-started lease the design keeps for a postponed pending
// create (it adds no postponement hold): past the lease, the stale-session
// reaper (a creating row) and the reconciler's lease rollback (a
// start-pending row) each roll the postponed create back like any
// never-started create, starting nothing, and the recreated row, a new bead,
// is paced from scratch: its first postponement waits 10s.
func TestReapStaleSessionBeads_RollsBackPostponedNeverStartedCreateAtLease(t *testing.T) {
	for _, tc := range []struct{ path, state string }{
		{"reaper", "creating"},
		{"reconciler", "start-pending"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			testCity := t.TempDir()
			e := newCapacityEnv(t, true, "a")
			m := withPostponeMemo(e)
			a := e.pendingCreate(t, "a", "e", map[string]string{
				"state":                     tc.state,
				"pending_create_started_at": e.clk.Now().UTC().Format(time.RFC3339),
			})
			e.sp.StartErrors["a"] = startPostponement("a", "")
			e.start(context.Background(), e.refreshed(a))
			requireHeldPendingCreate(t, e.bead(t, a.info.ID))
			for range 4 {
				e.clk.Advance(m.until(a.info.ID).Sub(e.clk.Now()))
				e.start(context.Background(), e.refreshed(a))
			}
			if got, want := m.until(a.info.ID).Sub(e.clk.Now()), vetoBackoff(5); got != want {
				t.Fatalf("backoff after five postponements = %s, want %s", got, want)
			}

			e.clk.Advance(pendingCreateNeverStartedTimeout)
			switch tc.path {
			case "reaper":
				reapStaleSessionBeads(testCity, e.store, testSeatWork(testCity, nil, e.store, nil), e.sp, e.dt, nil, e.clk, &e.log)
			case "reconciler":
				e.reconcileTraced(e.bead(t, a.info.ID))
			}

			if got := e.bead(t, a.info.ID); got.Status != "closed" {
				t.Fatalf("row status = %q past the lease, want the postponed create rolled back\nlog:\n%s", got.Status, e.log.String())
			}
			if n := e.sp.CountCalls("Start", "a"); n != 5 {
				t.Fatalf("Start calls = %d, want the rollback to start nothing", n)
			}
			recreated := e.pendingCreate(t, "a", "e", nil)
			if at := m.until(recreated.info.ID); !at.IsZero() {
				t.Fatalf("recreated row waits until %s, want no postponement record", at)
			}
			e.start(context.Background(), recreated)
			if got, want := m.until(recreated.info.ID).Sub(e.clk.Now()), vetoBackoff(1); got != want {
				t.Fatalf("recreated row's first postponement waits %s, want %s", got, want)
			}
		})
	}
}

// Kills a v2 postponement settled as a start failure, or left unpaced: the
// row's start (the tmux shape over an absent runtime, and the exec shape)
// restores its PreWake with no wake-failure or startup-health accrual,
// resolves its half-open ticket inconclusive, and backs its row off by
// vetoBackoff under cause start-postponed until a landed start clears it.
func TestStartPostponedIsPacedByTheRow(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
	}{
		{"tmux", startPostponement("s-gc-1", "waiting for the workspace lease")},
		{"exec", execStartPostponement("s-gc-1")},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := gatherNow
			guard := newEndpointCapacityGuard(func() time.Time { return now })
			k0 := endpointKey("provider:test-agent")
			trip, _ := guard.Admit(k0, "outside", "outside")
			trip.Resolve(verdictCapacity)
			now = now.Add(guard.breaker(k0).Status().BackoffCap)
			k := failingLaunch(t, c.err, "asleep", "sleep_reason", "idle")
			row := k.p.World.Census.Rows[k.it.Key]
			tp := TemplateParams{TemplateName: "worker", ResolvedProvider: &config.ResolvedProvider{Name: "test-agent"}}
			k.p.World.Templates = &templateMemo{entries: map[templateMemoKey]templateResolution{templateMemoKeyOf(row.Info): {TP: tp}}}
			k.p.held.start.capacity, k.it.Endpoint = guard, k0
			s := k.runKind()
			if s.Cause != causeStartPostponed || s.Closed || k.meta("state") != "asleep" || k.meta("sleep_reason") != "idle" || k.meta("last_woke_at") != "" {
				t.Fatalf("settlement %+v, state %q reason %q; want start-postponed with the PreWake restored", s, k.meta("state"), k.meta("sleep_reason"))
			}
			if k.meta("wake_attempts") != "" || k.meta(startupHealthActiveCountMetadataKey) != "" || len(k.sp.kills) != 0 {
				t.Fatalf("wake_attempts %q, startup health %q, kills %+v; want no failure accounting", k.meta("wake_attempts"), k.meta(startupHealthActiveCountMetadataKey), k.sp.kills)
			}
			if st := guard.breaker(k0).Status(); st.State != resilience.StateHalfOpen || st.Trips != 1 {
				t.Fatalf("breaker %v trips %d; want the probe released half-open with no verdict", st.State, st.Trips)
			}
			p := newPlanner(newFakePlannerClock(plannerT0), func() time.Duration { return time.Minute }, nil, newInflightMap(), nil, nil)
			s.Key, s.Kind, s.At = k.it.Key, intentStart, plannerT0
			p.backoffSettled(s)
			rec := p.backoff.Record(rowBackoffKey(k.it.Key))
			if rec.Cause != causeStartPostponed || !rec.Until.Equal(plannerT0.Add(vetoBackoff(1))) {
				t.Fatalf("row backoff %+v; want start-postponed until %v", rec, plannerT0.Add(vetoBackoff(1)))
			}
			p.backoffSettled(settlement{Key: k.it.Key, Kind: intentStart, At: plannerT0.Add(time.Minute), Outcome: settledLanded})
			if _, ok := p.backoff.Snapshot()[rowBackoffKey(k.it.Key)]; ok {
				t.Fatal("a landed start kept the postponement's row backoff")
			}
		})
	}
}

// Kills a postponement read as a resume failure: whatever the pane says, a
// postponed resume is neither refused nor counted by the resume backstop.
func TestStartResumeFailure_IgnoresStartPostponed(t *testing.T) {
	err := startPostponement("s", "No conversation found with session ID: k-1")
	if rf := startResumeFailure(true, true, "k-1", err, "No conversation found with session ID: k-1"); rf.refused || rf.counted {
		t.Fatalf("startResumeFailure = %+v, want no resume failure for a postponement", rf)
	}
}

// Kills a tmux-shaped postponement (a startup death too) taken by the
// session manager's stale-key recovery: the legacy reconciler's start of an
// asleep session holding a session key launches once and keeps its key,
// with no conversation reset and no failure accounting.
func TestCommitStartResult_TmuxStartPostponedKeepsSessionKey(t *testing.T) {
	e := newCapacityEnv(t, true, "s")
	c := asleepSession(t, e, map[string]string{"wake_attempts": "2"})
	before := e.bead(t, c.info.ID)
	if before.Metadata["session_key"] == "" {
		t.Fatal("asleepSession holds no session key; the case needs one")
	}
	e.sp.StartErrors["s"] = startPostponement("s", "waiting for the workspace lease")

	e.start(context.Background(), c)

	if n := e.sp.CountCalls("Start", "s"); n != 1 {
		t.Fatalf("provider Start calls = %d, want 1: no fresh-start retry", n)
	}
	got := e.bead(t, c.info.ID)
	for _, key := range []string{"state", "session_key", "started_config_hash", "continuation_reset_pending", "continuation_epoch", "wake_attempts", "resume_failures"} {
		if got.Metadata[key] != before.Metadata[key] {
			t.Errorf("%s = %q after the postponement, want %q", key, got.Metadata[key], before.Metadata[key])
		}
	}
	requireNoStartFailureAccounting(t, e)
}

// Kills an exit-75 refusal taken for a postponement: on the legacy
// reconciler it still trips the breaker through the capacity commit arm and
// leaves no postponement record or trace; on v2 it still settles capacity,
// paced by the breaker rather than the row.
func TestCapacityRefusal_TakesNoStartPostponementPath(t *testing.T) {
	t.Run("legacy", func(t *testing.T) {
		e := newCapacityEnv(t, true, "s")
		memo := withPostponeMemo(e)
		c := e.pendingCreate(t, "s", "e", map[string]string{"session_key": "conv-1"})
		e.sp.StartErrors["s"] = capacityRefusal("s", "native broker tunnel is not listening")

		e.start(context.Background(), c)

		if st := e.breakerStatus("upstream:e"); st.State != resilience.StateOpen || st.Trips != 1 {
			t.Fatalf("breaker = %v trips=%d, want open after one refusal", st.State, st.Trips)
		}
		if at := memo.until(c.info.ID); !at.IsZero() {
			t.Fatalf("postponement record until %v, want none for a capacity refusal", at)
		}
		if log := e.log.String(); !strings.Contains(log, "endpoint refused") || strings.Contains(log, "postponed") {
			t.Fatalf("stderr = %q, want the capacity refusal line and no postponement", log)
		}
		if recs := e.records(TraceSiteLifecycleStartPostponed); len(recs) != 0 {
			t.Fatalf("start_postponed records = %v, want none", recs)
		}
	})
	t.Run("v2", func(t *testing.T) {
		now := gatherNow
		guard := newEndpointCapacityGuard(func() time.Time { return now })
		k := failingLaunch(t, &runtime.CapacityError{ExitCode: runtime.ExitCodeTempFail, Source: runtime.CapacitySourceExitStatus, Err: runtime.ErrSessionDiedDuringStartup}, "asleep")
		row := k.p.World.Census.Rows[k.it.Key]
		tp := TemplateParams{TemplateName: "worker", ResolvedProvider: &config.ResolvedProvider{Name: "test-agent"}}
		k.p.World.Templates = &templateMemo{entries: map[templateMemoKey]templateResolution{templateMemoKeyOf(row.Info): {TP: tp}}}
		k0 := endpointKey("provider:test-agent")
		k.p.held.start.capacity, k.it.Endpoint = guard, k0
		if s := k.runKind(); s.Cause != causeCapacity {
			t.Fatalf("settlement %+v, want capacity", s)
		}
		if st := guard.breaker(k0).Status(); st.State != resilience.StateOpen || st.Trips != 1 {
			t.Fatalf("breaker = %v trips=%d, want open after one refusal", st.State, st.Trips)
		}
	})
}

// startPostponingProvider postpones every start while postponing is set,
// tearing down the box it launched, as a launcher exiting 81 does.
type startPostponingProvider struct {
	*runtime.Fake
	postponing bool
}

func (p *startPostponingProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if p.postponing {
		p.Fake.Start(ctx, name, cfg) //nolint:errcheck // records the call; the postponement below is the result
		p.Stop(name)                 //nolint:errcheck
		return startPostponement(name, "")
	}
	return p.Fake.Start(ctx, name, cfg)
}

func (p *startPostponingProvider) startCalls() int {
	n := 0
	for _, call := range p.SnapshotCalls() {
		if call.Method == "Start" {
			n++
		}
	}
	return n
}

// recordedIDs returns the session IDs the memo holds a postponement for.
func (m *startPostponeMemo) recordedIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Sorted(maps.Keys(m.records))
}

// Kills the control-dispatcher tick's memo wiring: the tick paces its starts
// by the city's start-postponement memo, so a second tick inside the 10s
// backoff starts nothing, even once the launcher would let it.
func TestControlDispatcherTick_PacesStartPostponement(t *testing.T) {
	sp := &startPostponingProvider{Fake: runtime.NewFake(), postponing: true}
	cr := newBrokerAgentRuntime(t, config.ControlDispatcherAgentName, config.ControlDispatcherStartCommandFor("{{.Agent}}"), sp, nil)

	cr.controlDispatcherTick(context.Background())
	if n := sp.startCalls(); n != 1 {
		t.Fatalf("first dispatcher tick Start calls = %d, want 1", n)
	}
	if ids := cr.ensureStartPostponeMemo().recordedIDs(); len(ids) != 1 {
		t.Fatalf("postponement records = %v, want the dispatcher session's", ids)
	}

	sp.postponing = false
	cr.controlDispatcherTick(context.Background())
	if n := sp.startCalls(); n != 1 {
		t.Fatalf("Start calls after the second tick = %d, want no new start inside the postponement backoff", n)
	}
}

// Kills the main tick's memo wiring and its retain: a second tick inside the
// 10s backoff starts nothing, even once the launcher would let it, and after
// the postponed session's row closes the next tick drops its record.
func TestCityRuntimeTick_PacesStartPostponement(t *testing.T) {
	sp := &startPostponingProvider{Fake: runtime.NewFake(), postponing: true}
	cr := newBrokerAgentRuntime(t, "worker", "worker-cmd", sp, nil)
	dirty := &atomic.Bool{}
	lastProviderName := ""
	prevPoolRunning := make(map[string]bool)
	// Each tick waits for its async starts to commit without closing the
	// tracker to the next tick's (waitForAsyncStarts is a shutdown wait).
	tick := func() {
		t.Helper()
		cr.tick(context.Background(), dirty, &lastProviderName, cr.cityPath, &prevPoolRunning, "poke")
		if err := cr.asyncStarts.waitLaunchedStarts(context.Background(), hangBudget); err != nil {
			t.Fatal(err)
		}
	}

	tick()
	if n := sp.startCalls(); n != 1 {
		t.Fatalf("first tick Start calls = %d, want 1", n)
	}
	memo := cr.ensureStartPostponeMemo()
	ids := memo.recordedIDs()
	if len(ids) != 1 {
		t.Fatalf("postponement records = %v, want the worker session's", ids)
	}

	sp.postponing = false
	tick()
	if n := sp.startCalls(); n != 1 {
		t.Fatalf("Start calls after the second tick = %d, want no new start inside the postponement backoff", n)
	}

	if err := cr.sessionsBeadStore().Close(ids[0]); err != nil {
		t.Fatal(err)
	}
	tick()
	if at := memo.until(ids[0]); !at.IsZero() {
		t.Fatalf("closed session's postponement record kept until %s, want it dropped", at)
	}
}
