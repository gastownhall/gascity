package main

import (
	"context"
	"fmt"
	"maps"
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
