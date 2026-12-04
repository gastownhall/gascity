package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/resilience"
	"github.com/gastownhall/gascity/internal/runtime"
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
	// not peek for a rate-limit screen. (The session layer still retries the
	// start fresh here — one extra launch, and the conversation reset with it
	// — until its stale-key arm learns IsDeclaredStartRefusal; AC-7 pins
	// exactly one launch and the kept conversation.)
	if n := e.sp.CountCalls("Peek", "sky"); n != 0 {
		t.Fatalf("provider Peek calls = %d, want no rate-limit peek for a postponement", n)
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
	// The stale-key retry still double-launches a postponed start until AC-7;
	// the premise needs at least the probe's launch.
	e.sp.StartErrors["s1"] = startPostponement("s1", "waiting for trust grant")

	e.start(context.Background(), s1, s2)

	if n := e.sp.CountCalls("Start", "s1"); n == 0 {
		t.Fatal("premise: s1 never served as the half-open probe")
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
