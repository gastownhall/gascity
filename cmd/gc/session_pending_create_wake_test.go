package main

import (
	"errors"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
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

func TestPendingCreateExplicitWakeOfARemovedSessionExpires(t *testing.T) {
	for _, tc := range []struct {
		name        string
		removeAgent bool
	}{
		{name: "named session removed"},
		{name: "named session and agent removed", removeAgent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newSessionChaosHarness(t, 20261228)
			h.createSessionIntent()
			markConfiguredNamedPendingCreate(t, h, map[string]string{
				"wake_request":      "explicit",
				"wake_requested_at": h.env.clk.Now().UTC().Format(time.RFC3339),
			})
			h.env.cfg.NamedSessions = nil
			if tc.removeAgent {
				h.env.cfg.Agents = nil
			}
			h.setDesired(false)
			h.env.clk.Advance(pendingCreateNeverStartedTimeout + time.Minute)
			h.reconcileTick()
			if b := h.mustBead(); b.Status != "closed" {
				t.Fatalf("got %s/%s with claim %q, want closed", b.Status, b.Metadata["state"], b.Metadata["pending_create_claim"])
			}
		})
	}
}

func TestPendingCreateRemovedWakeAllocation(t *testing.T) {
	row := chatRow("gc-removed", "1", "state", "start-pending", "configured_named_mode", "on_demand",
		"pending_create_claim", "true", "pending_create_started_at", ago(30*time.Minute),
		"wake_request", "explicit", "wake_requested_at", ago(20*time.Minute))
	cfg := chatCity("on_demand")
	cfg.NamedSessions = nil
	d := newAllocFixture(t, cfg).sessions(row).decide()
	if e := entryOf(t, d, row.ID); e.Reason != reasonRollbackCandidate {
		t.Fatalf("removed queued wake allocated %s/%s, want rollback candidate", e.Desired, e.Reason)
	}
	v := txView{It: intent{Kind: intentRollback}, World: &World{Env: &reconcileEnv{Cfg: cfg}}, Row: sessionInfoFromBead(row), RT: &txRuntime{Class: rtAbsent}, Now: allocNow, prev: teardown{}}
	if step := rollbackClose(v); step.Refuse != "" || step.Terminal == nil {
		t.Fatalf("rollback removed session = %+v, want terminal close", step)
	}
}

// A missing configuration or an unresolved backing agent is not evidence of removal.
func TestPendingCreateWakeConfigUncertain(t *testing.T) {
	row := chatRow("gc-queued", "1", "state", "start-pending", "pending_create_claim", "true", "pending_create_started_at", ago(30*time.Minute), "wake_request", "explicit", "wake_requested_at", ago(20*time.Minute))
	info := sessionInfoFromBead(row)
	partial := chatCity("on_demand")
	partial.Agents = nil
	for _, tc := range []struct {
		name string
		cfg  *config.City
	}{{"unavailable", nil}, {"missing backing agent", partial}} {
		t.Run(tc.name, func(t *testing.T) {
			if pendingCreateNeverStartedExpiredAt(info, allocNow, tc.cfg) {
				t.Fatal("uncertain config expired queued wake")
			}
			v := txView{It: intent{Kind: intentRollback}, World: &World{Env: &reconcileEnv{Cfg: tc.cfg}}, Row: info, RT: &txRuntime{Class: rtAbsent}, Now: allocNow, prev: teardown{}}
			if step := rollbackClose(v); step.Refuse != causeRedecided {
				t.Fatalf("uncertain config rollback = %+v, want refusal", step)
			}
		})
	}
}

// A config-drift restart can remain held past the create lease. The first
// reconcile after the operator wakes it must start that same session.
func TestPendingCreateWakeAfterHeldConfigDrift(t *testing.T) {
	h := newSessionChaosHarness(t, 20261231)
	h.createSessionIntent()
	markConfiguredNamedPendingCreate(t, h, nil)
	h.reconcileTick()
	h.assertStarted()

	front := sessionFrontDoor(h.env.store)
	if _, err := front.OperatorSuspend(h.sessionID, h.env.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if err := h.env.sp.Stop(h.sessionName); err != nil {
		t.Fatal(err)
	}
	patch := resetConfiguredNamedSessionForConfigDriftInfo(h.env.city, h.env.sessionInfo(h.sessionID), h.templateParams(), h.env.store, h.env.sp, h.sessionName, false, string(session.StateStartPending), h.env.clk.Now(), &h.env.stderr)
	if patch == nil {
		t.Fatal("config drift reset did not record a pending create")
	}
	before := h.mustBead()
	if before.Metadata["pending_create_claim"] != "true" || before.Metadata["sleep_intent"] != "user-hold" || before.Metadata["last_woke_at"] != "" {
		t.Fatalf("reset did not preserve the hold and create claim: %v", before.Metadata)
	}

	h.env.clk.Advance(pendingCreateNeverStartedTimeout + time.Minute)
	if _, err := front.WakeSession(h.sessionID, h.env.clk.Now(), session.WakeOpts{}); err != nil {
		t.Fatalf("wake after hold: %v", err)
	}
	h.reconcileTick()
	h.assertStarted()
	if h.mustBead().Metadata["wake_request"] != "" {
		t.Fatal("start did not consume the explicit wake")
	}
}
