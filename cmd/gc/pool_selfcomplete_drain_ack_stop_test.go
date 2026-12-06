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
