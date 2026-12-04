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
