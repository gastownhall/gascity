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

// TestPoolSeatSelfCompleteDrainAckStopsACPRuntimeBehindAutoRouter pins issue
// #5218 through the composition the reporter ran: an ACP pool seat
// (process_names set) behind the auto router. A seat that closes its own
// trigger bead and drain-acks must have its ACP runtime stopped.
func TestPoolSeatSelfCompleteDrainAckStopsACPRuntimeBehindAutoRouter(t *testing.T) {
	cases := []struct {
		name string
		// routeSeeded: the seat's name is in the auto route table, as
		// seedACPRoutes leaves it each snapshot. Otherwise the table is
		// seeded without it, so it routes to the default leg.
		routeSeeded bool
		// queuedWork: a second routed ready bead keeps the seat desired
		// after its trigger closes.
		queuedWork bool
	}{
		{name: "seeded_route_queued_work", routeSeeded: true, queuedWork: true},
		// The v1.4.0 leak shape: a live ACP seat missing from the route
		// table while it is still desired.
		{name: "stale_route_queued_work", queuedWork: true},
		// The repro shape (orphan arm) behind the auto router.
		{name: "stale_route_no_work"},
		{name: "seeded_route_no_work", routeSeeded: true},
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
				createRoutedReadyBeadForReplacement(t, store, "repo/dog", "next cron order work")
			}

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
			if err := acpFake.Start(context.Background(), name, runtime.Config{}); err != nil {
				t.Fatalf("start seat runtime on the ACP leg: %v", err)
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
			var closedWhileRunning []int
			for tick := 0; tick < 6; tick++ {
				drainAckRewakeTick(t, cityPath, cfg, sp, store, dops, dt, tracker, clk, &out)
				settleAsyncDrainAckStops(t, &tracker)
				dumpDrainAckRewakeState(t, store, acpFake, tick)
				got, err := store.Get(seat.ID)
				if err != nil {
					t.Fatalf("tick %d: Get(%s): %v", tick, seat.ID, err)
				}
				if got.Status == "closed" && acpFake.IsRunning(name) {
					closedWhileRunning = append(closedWhileRunning, tick)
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
				t.Errorf("ACP runtime %s still running after drain-ack (leaked provider process)\n%s", name, out.String())
			}
			if len(closedWhileRunning) > 0 {
				t.Errorf("pool seat bead %s closed while the ACP leg still ran %s at ticks %v (bead released before its runtime stopped)\n%s", seat.ID, name, closedWhileRunning, out.String())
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
		})
	}
}
