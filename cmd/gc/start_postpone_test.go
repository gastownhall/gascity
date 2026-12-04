package main

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/resilience"
	"github.com/gastownhall/gascity/internal/runtime"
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
			requireNoStartFailureAccounting(t, e, "s")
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
			requireNoStartFailureAccounting(t, e, "s")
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
	requireNoStartFailureAccounting(t, e, "s")
	recs := e.records(TraceSiteLifecycleStartPostponed)
	if len(recs) != 1 {
		t.Fatalf("start_postponed records = %d, want 1", len(recs))
	}
	if f := recs[0].Fields; f["exit_code"] != runtime.ExitCodeStartPostponed || f["session_name"] != "s" {
		t.Fatalf("start_postponed fields = %v", f)
	}
}

// requireNoStartFailureAccounting fails when name's postponed start was
// committed as a failure or as an endpoint refusal.
func requireNoStartFailureAccounting(t *testing.T, e *capacityEnv, name string) {
	t.Helper()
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
