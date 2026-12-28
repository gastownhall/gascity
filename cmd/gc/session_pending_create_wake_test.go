package main

import (
	"errors"
	"testing"
	"time"
)

func TestPendingCreateExplicitWake(t *testing.T) {
	for _, tc := range []struct {
		name             string
		wake, late, fail bool
	}{
		{name: "waiting", wake: true},
		{name: "wake after snapshot", wake: true, late: true},
		{name: "no wake"},
		{name: "terminal provider failure", wake: true, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newSessionChaosHarness(t, 20261228)
			h.createSessionIntent()
			// Keep the provider unavailable for one pass, past the create deadline.
			meta := map[string]string{}
			if tc.wake && !tc.fail {
				meta["quarantined_until"] = h.env.clk.Now().Add(20 * time.Minute).Format(time.RFC3339)
			}
			markConfiguredNamedPendingCreate(t, h, meta)
			h.env.clk.Advance(8 * time.Minute)
			snapshot, err := loadSessionBeads(h.env.store)
			if err != nil {
				t.Fatal(err)
			}
			at := h.env.clk.Now().UTC().Format(time.RFC3339)
			if tc.wake {
				if err := h.env.store.SetMetadataBatch(h.sessionID, map[string]string{"wake_request": "explicit", "wake_requested_at": at}); err != nil {
					t.Fatal(err)
				}
			}
			h.env.clk.Advance(pendingCreateNeverStartedTimeout)
			if tc.fail {
				h.env.sp.StartErrors[h.sessionName] = errors.New("model_not_found")
			} else {
				h.setDesired(false)
			}
			if tc.late {
				h.env.reconcile(snapshot)
			} else {
				h.reconcileTick()
			}
			b := h.mustBead()
			if tc.fail && h.env.sp.CountCalls("Start", h.sessionName) != 1 {
				t.Fatal("expected a provider start attempt before rollback")
			}
			if !tc.wake || tc.fail {
				if b.Status != "closed" || b.Metadata["state"] != "failed-create" {
					t.Fatalf("got %s/%s, want closed/failed-create", b.Status, b.Metadata["state"])
				}
				return
			}
			if b.Status == "closed" || b.Metadata["pending_create_claim"] != "true" || b.Metadata["wake_request"] != "explicit" || b.Metadata["wake_requested_at"] != at {
				t.Fatalf("lost queued wake: %s %v", b.Status, b.Metadata)
			}
			h.env.clk.Advance(3 * time.Minute)
			h.setDesired(true)
			h.reconcileTick()
			h.assertStarted()
			if h.mustBead().Metadata["wake_request"] != "" {
				t.Fatal("start did not consume wake")
			}
		})
	}
}

func TestPendingCreateExplicitWakeAllocation(t *testing.T) {
	row := chatRow("gc-queued", "1", "state", "start-pending", "configured_named_mode", "on_demand",
		"pending_create_claim", "true", "pending_create_started_at", ago(30*time.Minute),
		"wake_request", "explicit", "wake_requested_at", ago(20*time.Minute))
	v := txView{It: intent{Kind: intentRollback}, Row: sessionInfoFromBead(row), RT: &txRuntime{Class: rtAbsent}, Now: allocNow, prev: teardown{}}
	if step := rollbackClose(v); step.Refuse != causeRedecided {
		t.Fatalf("rollback after a concurrent wake = %+v, want refusal", step)
	}
	d := newAllocFixture(t, chatCity("on_demand")).sessions(row).decide()
	if e := entryOf(t, d, row.ID); e.Desired != desireWake {
		t.Fatalf("queued wake allocated %s/%s, want wake", e.Desired, e.Reason)
	}
}
