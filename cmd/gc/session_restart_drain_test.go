package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

func TestRestartAcrossDrain(t *testing.T) {
	for _, tc := range []struct {
		name, marker string
		generation   int
	}{
		{"released", "restart_requested", 1},
		{"stale", "runtime", 2},
		{"reset", "continuation_reset_pending", 1},
		{"resetWithoutAck", "continuation_reset_pending", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, b, name := newLiveRestartRequestScenario(t)
			d := newFakeDrainOps()
			if err := e.sp.RemoveMeta(name, "GC_RESTART_REQUESTED"); err != nil {
				t.Fatal(err)
			}
			md := map[string]string{"state": "asleep"}
			if tc.marker == "runtime" {
				d.restartRequested[name] = true
			} else {
				md[tc.marker] = "true"
				if tc.marker == "continuation_reset_pending" {
					md["reset_committed_at"] = e.clk.Now().Format(time.RFC3339)
				}
			}
			e.setSessionMetadata(&b, md)
			if tc.generation != 0 {
				ds := &drainState{reason: "user-hold", generation: tc.generation, ackSet: true}
				e.dt.set(b.ID, ds)
				if err := setReconcilerDrainAckMetadata(e.sp, name, ds); err != nil {
					t.Fatal(err)
				}
				d.acked[name] = true
			}
			e.reconcileWithDrainOps([]beads.Bead{b}, d)
			if e.dt.get(b.ID) != nil {
				t.Error("stale drain survived restart")
			}
			if e.sp.CountCalls("Stop", name) != 1 || e.sp.CountCalls("Start", name) != 2 {
				t.Fatalf("stops=%d starts=%d, want one stop and one replacement start; stdout=%s stderr=%s", e.sp.CountCalls("Stop", name), e.sp.CountCalls("Start", name), e.stdout.String(), e.stderr.String())
			}
		})
	}
}

func TestHoldAtDrainStart(t *testing.T) {
	for _, intent := range []string{"", "user-hold"} {
		t.Run("live="+intent, func(t *testing.T) {
			e := newReconcilerTestEnv(t)
			e.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
			e.addDesired("worker", "worker", true)
			b := e.createSessionBead("worker", "worker")
			e.markSessionActive(&b)
			if err := e.sp.SetMeta("worker", "GC_SESSION_ID", b.ID); err != nil {
				t.Fatal(err)
			}
			e.setSessionMetadata(&b, map[string]string{"state": "suspended", "sleep_intent": "user-hold", "held_until": e.clk.Now().Add(time.Hour).Format(time.RFC3339)})
			if intent == "" {
				if err := e.store.SetMetadataBatch(b.ID, map[string]string{"state": "asleep", "sleep_intent": "", "held_until": ""}); err != nil {
					t.Fatal(err)
				}
			}
			e.reconcile([]beads.Bead{b})
			ds := e.dt.get(b.ID)
			if (ds != nil) != (intent != "") || (ds != nil && ds.reason != intent) {
				t.Fatalf("live intent %q, draining=%v stdout=%s stderr=%s", intent, ds != nil, e.stdout.String(), e.stderr.String())
			}
		})
	}
}

func TestRestartAcrossDrainTrace(t *testing.T) {
	e, b, name := newLiveRestartRequestScenario(t)
	e.setSessionMetadata(&b, map[string]string{"restart_requested": "true", "state": "asleep"})
	e.sp.StopErrors[name] = errors.New("runtime busy")
	tracer := newSessionReconcilerTracer(e.city, "test-city", &e.stderr)
	defer tracer.Close() //nolint:errcheck
	cycle := tracer.BeginCycle(TraceTickTriggerPatrol, "", e.clk.Now(), e.cfg)
	reconcileSessionBeadsTraced(context.Background(), e.city, []beads.Bead{b}, e.desiredState, configuredSessionNames(e.cfg, "", e.store), e.cfg, e.sp, e.store, nil, nil, nil, nil, e.dt, map[string]int{"worker": 1}, false, nil, "", nil, e.clk, e.rec, 0, 0, &e.stdout, &e.stderr, cycle, e.startOptions...)
	for _, r := range cycle.records {
		if r.RecordType == TraceRecordDecision && r.SessionName == name && r.ReasonCode == "restart_stop_failed" && r.OutcomeCode == TraceOutcomeDeferred {
			return
		}
	}
	t.Fatalf("no restart deferral in baseline trace: %s", e.stderr.String())
}

func TestRestartAcrossDrainCommittedReset(t *testing.T) {
	for _, stamp := range []string{"", "2026-03-08T12:00:00Z"} {
		c := newHealCase(t, livenessAlive, desireWake, "state", "asleep", "continuation_reset_pending", "true", "reset_committed_at", stamp)
		r := rowFacts{w: c.w, k: c.k, entry: c.a.Snapshot.Entries[c.k], row: c.w.Census.Rows[c.k], found: true}
		if r.restartPending() != (stamp != "") {
			t.Errorf("stamp %q: restartPending=%v", stamp, r.restartPending())
		}
	}
}

// A restart request does not lift an operator's hold: the session stays down
// in the pass that stops its old runtime, and in the one after it.
func TestRestartKeepsStandingHold(t *testing.T) {
	for _, marker := range []string{"restart_requested", "continuation_reset_pending"} {
		t.Run(marker, func(t *testing.T) {
			e, b, name := newLiveRestartRequestScenario(t)
			d := newFakeDrainOps()
			if err := e.sp.RemoveMeta(name, "GC_RESTART_REQUESTED"); err != nil {
				t.Fatal(err)
			}
			md := map[string]string{
				"state": "suspended", "sleep_intent": "user-hold", "sleep_reason": "user-hold",
				"held_until": e.clk.Now().Add(time.Hour).Format(time.RFC3339),
				marker:       "true",
			}
			if marker == "continuation_reset_pending" {
				md["reset_committed_at"] = e.clk.Now().Format(time.RFC3339)
			}
			e.setSessionMetadata(&b, md)
			before := e.sp.CountCalls("Start", name)
			for pass := 1; pass <= 2; pass++ {
				row, err := e.store.Get(b.ID)
				if err != nil {
					t.Fatal(err)
				}
				e.reconcileWithDrainOps([]beads.Bead{row}, d)
				if got := e.sp.CountCalls("Start", name); got != before {
					t.Fatalf("pass %d: %d starts of a held session; stdout=%s stderr=%s", pass, got-before, e.stdout.String(), e.stderr.String())
				}
			}
		})
	}
}
