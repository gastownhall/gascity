package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/auto"
)

// TestPoolSeatSelfCompleteDrainAckStopsRuntime pins issue #5218: a pool seat
// (min 0, max 2, idle_timeout 2h) whose agent closed its own trigger bead and
// then ran `gc runtime drain-ack` must have its provider runtime stopped and
// its pool slot released, not kept alive as a reusable slot.
func TestPoolSeatSelfCompleteDrainAckStopsRuntime(t *testing.T) {
	now := time.Now().UTC()
	cityPath := t.TempDir()
	writeCityTOML(t, cityPath, "trace-town", "dog")
	cfg := &config.City{
		Workspace: config.Workspace{Name: "trace-town"},
		Session:   config.SessionConfig{Provider: "fake"},
		Agents: []config.Agent{{
			Name:              "dog",
			Dir:               "repo",
			StartCommand:      "true",
			IdleTimeout:       "2h",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(2),
		}},
	}
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	trigger := createRoutedReadyBeadForReplacement(t, store, "repo/dog", "cron order work")

	seat := createCanonicalPoolSession(t, store, &cfg.Agents[0], now, 1)
	setPoolSessionActive(t, store, seat.ID)
	if err := store.SetMetadata(seat.ID, "gc.trigger_bead_id", trigger.ID); err != nil {
		t.Fatalf("stamp trigger: %v", err)
	}
	seat, err := store.Get(seat.ID)
	if err != nil {
		t.Fatalf("reload seat: %v", err)
	}
	name := seat.Metadata["session_name"]
	if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
		t.Fatalf("start seat runtime: %v", err)
	}
	// Self-complete: the agent closes its own work, then drain-acks.
	if err := store.Close(trigger.ID); err != nil {
		t.Fatalf("close trigger: %v", err)
	}
	dops := newDrainOps(sp)
	if err := dops.setDrainAck(name); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}

	dt := newDrainTracker()
	tracker := &asyncStartTracker{}
	clk := &clock.Fake{Time: now}
	var out strings.Builder
	for tick := 0; tick < 4; tick++ {
		drainAckRewakeTick(t, cityPath, cfg, sp, store, dops, dt, tracker, clk, &out)
		settleAsyncDrainAckStops(t, &tracker)
		dumpDrainAckRewakeState(t, store, sp, tick)
		clk.Advance(30 * time.Second)
	}

	stopCalls := 0
	for _, call := range sp.Calls {
		if call.Method == "Stop" && call.Name == name {
			stopCalls++
		}
	}
	if stopCalls == 0 {
		t.Errorf("provider Stop never called for drain-acked self-completed pool seat %s\n%s", name, out.String())
	}
	if sp.IsRunning(name) {
		t.Errorf("pool seat runtime %s still running after drain-ack (leaked provider process)\n%s", name, out.String())
	}
	got, err := store.Get(seat.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", seat.ID, err)
	}
	if got.Status != "closed" {
		t.Errorf("pool seat bead %s status=%s state=%s, want closed (slot released)", seat.ID, got.Status, got.Metadata["state"])
	}
}

// TestPoolSeatSelfCompleteDrainAckStopsACPRuntimeBehindAutoRouter pins the
// leak shape of #5218 behind the composition the controller actually runs:
// a pool seat (session = "acp", process_names = ["hermes"], min 0, max 2,
// idle_timeout 2h) hosted on the ACP leg of auto.New(default, acp) whose
// agent closed its own trigger bead and drain-acked. The ACP leg must
// receive Stop for the seat — with the auto route seeded (the steady state
// seedACPRoutes keeps) and with a stale/missing route (the post-restart
// state whose v1.4.0 liveness misread leaked the provider process), and
// whether or not more pool work is queued behind the seat.
func TestPoolSeatSelfCompleteDrainAckStopsACPRuntimeBehindAutoRouter(t *testing.T) {
	cases := []struct {
		name string
		// routeSeeded: SeedRoutes saw the seat's name (what seedACPRoutes
		// does each snapshot). Otherwise the route table is seeded without
		// it, so the name still routes to the default leg: the stale route
		// whose v1.4.0 IsRunning/ProcessAlive split read a live ACP seat
		// as dead.
		routeSeeded bool
		// queuedWork: a second routed ready bead keeps pool demand (and the
		// seat's desirability) alive after the trigger closes — the arm that
		// leaked on v1.4.0, where the next cron slot poured a new seat under
		// the same alias without stopping the old process.
		queuedWork bool
	}{
		{name: "route_seeded_work_queued", routeSeeded: true, queuedWork: true},
		{name: "route_stale_work_queued", routeSeeded: false, queuedWork: true},
		{name: "route_stale_no_work", routeSeeded: false, queuedWork: false},
		{name: "route_seeded_no_work", routeSeeded: true, queuedWork: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			cityPath := t.TempDir()
			writeCityTOML(t, cityPath, "trace-town", "dog")
			cfg := &config.City{
				Workspace: config.Workspace{Name: "trace-town"},
				Session:   config.SessionConfig{Provider: "fake"},
				Agents: []config.Agent{{
					Name:              "dog",
					Dir:               "repo",
					StartCommand:      "true",
					Session:           "acp",
					ProcessNames:      []string{"hermes"},
					IdleTimeout:       "2h",
					MinActiveSessions: intPtr(0),
					MaxActiveSessions: intPtr(2),
				}},
			}
			store := beads.NewMemStore()
			defaultFake := runtime.NewFake()
			acpFake := runtime.NewFake()
			sp := auto.New(defaultFake, acpFake)

			trigger := createRoutedReadyBeadForReplacement(t, store, "repo/dog", "cron order work")
			if tc.queuedWork {
				createRoutedReadyBeadForReplacement(t, store, "repo/dog", "queued pool work")
			}

			seat := createCanonicalPoolSession(t, store, &cfg.Agents[0], now, 1)
			setPoolSessionActive(t, store, seat.ID)
			if err := store.SetMetadata(seat.ID, "gc.trigger_bead_id", trigger.ID); err != nil {
				t.Fatalf("stamp trigger: %v", err)
			}
			if !tc.routeSeeded {
				// The async stop's token fence reads GC_INSTANCE_TOKEN
				// through the auto router, which GetMeta routes without
				// fall-through: on a stale route the read cannot see the ACP
				// leg. Keep the seat's expected token empty in the
				// stale-route subtests so the fence does not defer the stop
				// every tick.
				if err := store.SetMetadata(seat.ID, "instance_token", ""); err != nil {
					t.Fatalf("clear instance token: %v", err)
				}
			}
			seat, err := store.Get(seat.ID)
			if err != nil {
				t.Fatalf("reload seat: %v", err)
			}
			name := seat.Metadata["session_name"]
			if err := acpFake.Start(context.Background(), name, runtime.Config{}); err != nil {
				t.Fatalf("start seat on the ACP leg: %v", err)
			}
			if tc.routeSeeded {
				sp.SeedRoutes([]string{name})
			} else {
				sp.SeedRoutes(nil)
			}
			// Self-complete: the agent closes its own work, then drain-acks.
			if err := store.Close(trigger.ID); err != nil {
				t.Fatalf("close trigger: %v", err)
			}
			dops := newDrainOps(sp)
			if err := dops.setDrainAck(name); err != nil {
				t.Fatalf("setDrainAck: %v", err)
			}

			dt := newDrainTracker()
			tracker := &asyncStartTracker{}
			clk := &clock.Fake{Time: now}
			var out strings.Builder
			closedWhileRunning := false
			for tick := 0; tick < 6; tick++ {
				drainAckRewakeTick(t, cityPath, cfg, sp, store, dops, dt, tracker, clk, &out)
				settleAsyncDrainAckStops(t, &tracker)
				dumpDrainAckRewakeState(t, store, acpFake, tick)
				if got, err := store.Get(seat.ID); err == nil && got.Status == "closed" && acpFake.IsRunning(name) {
					closedWhileRunning = true
				}
				clk.Advance(30 * time.Second)
			}

			stopCalls := 0
			for _, call := range acpFake.Calls {
				if call.Method == "Stop" && call.Name == name {
					stopCalls++
				}
			}
			if stopCalls == 0 {
				t.Errorf("ACP leg never received Stop for drain-acked self-completed pool seat %s\n%s", name, out.String())
			}
			if acpFake.IsRunning(name) {
				t.Errorf("pool seat runtime %s still running on the ACP leg after drain-ack (leaked provider process)\n%s", name, out.String())
			}
			if !tc.queuedWork {
				got, err := store.Get(seat.ID)
				if err != nil {
					t.Fatalf("Get(%s): %v", seat.ID, err)
				}
				if got.Status != "closed" {
					t.Errorf("pool seat bead %s status=%s state=%s, want closed (slot released)", seat.ID, got.Status, got.Metadata["state"])
				}
			}
			if closedWhileRunning {
				t.Errorf("pool seat bead %s closed on a tick where the ACP leg still reported %s running\n%s", seat.ID, name, out.String())
			}
		})
	}
}
