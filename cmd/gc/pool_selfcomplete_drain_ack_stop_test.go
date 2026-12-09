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
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// TestPoolSeatSelfCompleteDrainAckStopsRuntime pins issue #5218: a pool seat
// (min 0, max 2, idle_timeout 2h) whose agent closed its own trigger bead and
// then ran `gc runtime drain-ack` must have its provider runtime stopped and
// its pool slot released, not kept alive as a reusable slot. With no work
// left the reconciler would also drain the seat as orphaned on its own, so the
// test also requires that the agent's acknowledgement is what stopped it.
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
		if tick == 0 {
			requireAgentDrainAckStopPending(t, store, sp, seat.ID, name, &out)
		}
		clk.Advance(30 * time.Second)
	}
	requireNoReconcilerDrain(t, name, &out)

	if stops := stopCalls(sp, name); stops == 0 {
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

// acpSeatOutlivesStopTicks is how many ticks the ACP seat's runtime survives
// the stops queued for it, as a provider process still in its shutdown grace
// does; it exits on the first stop after that.
const acpSeatOutlivesStopTicks = 2

// TestPoolSeatSelfCompleteDrainAckStopsACPRuntimeBehindAutoRouter pins issue
// #5218 through the composition the reporter ran: an ACP pool seat behind the
// auto router whose agent closes its own trigger bead and drain-acks. Whether
// or not work is still queued for the pool, and whether or not the
// controller's route table names the seat, the agent's acknowledgement must
// stop the seat's ACP runtime and release its slot, and no tick may close the
// seat's bead while that runtime still runs.
func TestPoolSeatSelfCompleteDrainAckStopsACPRuntimeBehindAutoRouter(t *testing.T) {
	// The seat's runtime outlives its first stops, so each of those runs the
	// confirm-dead loop to its bound; keep the bound short. Bound at queue
	// time, and every tick waits out its stops.
	prevTimeout, prevPoll := drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll
	drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll = 20*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() {
		drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll = prevTimeout, prevPoll
	})
	cases := []struct {
		name string
		// routeSeeded: the controller's route table names the seat.
		// Otherwise the table was seeded without it, and the tick routes the
		// seat back to the ACP leg before it reads the ack.
		routeSeeded bool
		// queuedWork: a second routed bead stays ready, so the seat is still
		// desired when its agent drain-acks (the reporter's inflight_reuse)
		// and a replacement must start for the work.
		queuedWork bool
	}{
		{name: "seeded_route_queued_work", routeSeeded: true, queuedWork: true},
		{name: "unrouted_queued_work", queuedWork: true},
		// The repro shape: no work left, so the seat is no longer desired.
		{name: "unrouted_no_work"},
		{name: "seeded_route_no_work", routeSeeded: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			s := newACPPoolSeat(t, now, tc.routeSeeded, tc.queuedWork)
			s.acp.StopLeavesRunning = map[string]bool{s.name: true}
			s.drainAck(t)

			dops := newDrainOps(s.sp)
			dt := newDrainTracker()
			tracker := &asyncStartTracker{}
			clk := &clock.Fake{Time: now}
			var out strings.Builder
			for tick := 0; tick < 8; tick++ {
				if tick == acpSeatOutlivesStopTicks {
					delete(s.acp.StopLeavesRunning, s.name)
				}
				drainAckRewakeTick(t, s.cityPath, s.cfg, s.sp, s.store, dops, dt, tracker, clk, &out)
				settleAsyncDrainAckStops(t, &tracker)
				dumpDrainAckRewakeState(t, s.store, s.acp, tick)
				if tick == 0 {
					requireAgentDrainAckStopPending(t, s.store, s.acp, s.seatID, s.name, &out)
				}
				got, err := s.store.Get(s.seatID)
				if err != nil {
					t.Fatalf("tick %d: Get(%s): %v", tick, s.seatID, err)
				}
				running := s.acp.IsRunning(s.name)
				if got.Status == "closed" && running {
					t.Fatalf("tick %d: pool seat bead %s closed while the ACP leg still runs %s (slot released before its runtime stopped)\n%s", tick, s.seatID, s.name, out.String())
				}
				if tick < acpSeatOutlivesStopTicks && (!running || stopCalls(s.acp, s.name) == 0) {
					t.Fatalf("tick %d: ACP runtime %s running=%v after %d Stop calls, want it to outlive the stops of the first %d ticks\n%s", tick, s.name, running, stopCalls(s.acp, s.name), acpSeatOutlivesStopTicks, out.String())
				}
				clk.Advance(30 * time.Second)
			}
			requireNoReconcilerDrain(t, s.name, &out)

			if s.acp.IsRunning(s.name) {
				t.Errorf("ACP runtime %s still running after drain-ack (leaked provider process)\n%s", s.name, out.String())
			}
			got, err := s.store.Get(s.seatID)
			if err != nil {
				t.Fatalf("Get(%s): %v", s.seatID, err)
			}
			if got.Status != "closed" {
				t.Errorf("pool seat bead %s status=%s state=%s, want closed (slot released)\n%s", s.seatID, got.Status, got.Metadata["state"], out.String())
			}
			if tc.queuedWork {
				if replacement := s.openSeatRunningOnACPLeg(t); replacement == "" {
					t.Errorf("no replacement pool seat runs on the ACP leg for the queued work\n%s", out.String())
				}
			}
		})
	}
}

// TestPoolSeatWithQueuedWorkKeepsACPRuntimeWithoutDrainAck is the control for
// the queued-work arms above: the same desired seat, its trigger closed and
// work still queued for the pool, but no drain-ack. Nothing else stops it, so
// in those arms the agent's drain-ack is what stopped the seat.
func TestPoolSeatWithQueuedWorkKeepsACPRuntimeWithoutDrainAck(t *testing.T) {
	for _, tc := range []struct {
		name        string
		routeSeeded bool
	}{
		{name: "seeded_route", routeSeeded: true},
		{name: "unrouted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			s := newACPPoolSeat(t, now, tc.routeSeeded, true)

			dops := newDrainOps(s.sp)
			dt := newDrainTracker()
			tracker := &asyncStartTracker{}
			clk := &clock.Fake{Time: now}
			var out strings.Builder
			for tick := 0; tick < 8; tick++ {
				drainAckRewakeTick(t, s.cityPath, s.cfg, s.sp, s.store, dops, dt, tracker, clk, &out)
				settleAsyncDrainAckStops(t, &tracker)
				dumpDrainAckRewakeState(t, s.store, s.acp, tick)
				clk.Advance(30 * time.Second)
			}
			requireNoReconcilerDrain(t, s.name, &out)

			if stops := stopCalls(s.acp, s.name); stops != 0 {
				t.Errorf("ACP leg received %d Stop calls for %s without a drain-ack\n%s", stops, s.name, out.String())
			}
			if !s.acp.IsRunning(s.name) {
				t.Errorf("ACP runtime %s stopped without a drain-ack\n%s", s.name, out.String())
			}
			got, err := s.store.Get(s.seatID)
			if err != nil {
				t.Fatalf("Get(%s): %v", s.seatID, err)
			}
			if got.Status == "closed" || got.Metadata["state"] == "draining" {
				t.Errorf("pool seat bead %s status=%s state=%s reason=%s without a drain-ack, want it open and not draining\n%s",
					s.seatID, got.Status, got.Metadata["state"], got.Metadata["state_reason"], out.String())
			}
			if other := s.openSeatRunningOnACPLeg(t); other != "" {
				t.Errorf("pool started %s beside seat %s: the seat was not the one desired for the queued work\n%s", other, s.name, out.String())
			}
		})
	}
}

// acpPoolSeat is the reporter's composition, built the way production builds
// it: a pool agent (min 0, max 2, idle_timeout 2h) whose provider supports
// ACP, so desired state keeps the pool buildable and routes its sessions to
// the ACP leg of the auto router, and one seat running on that leg whose bead
// carries transport=acp, as an ACP start stamps it.
type acpPoolSeat struct {
	cityPath string
	cfg      *config.City
	store    beads.Store
	// defaultLeg and acp hold the router's two legs' sessions; acpLeg is the
	// ACP leg as the router sees it.
	defaultLeg *runtime.Fake
	acp        *runtime.Fake
	acpLeg     runtime.Provider
	sp         *auto.Provider
	seatID     string
	name       string
}

// newACPPoolSeat returns the seat after its agent closed its own trigger
// bead. queuedWork leaves a second routed bead ready for the pool.
// routeSeeded names the seat in the controller's route table; otherwise the
// table was seeded without it, as after a restart or an Unroute.
func newACPPoolSeat(t *testing.T, now time.Time, routeSeeded, queuedWork bool) acpPoolSeat {
	t.Helper()
	cityPath := t.TempDir()
	writeCityTOML(t, cityPath, "trace-town", "dog")
	cfg := &config.City{
		Workspace: config.Workspace{Name: "trace-town"},
		Session:   config.SessionConfig{Provider: "fake"},
		Providers: map[string]config.ProviderSpec{
			"hermes": {Command: "echo", ACPCommand: "echo", PromptMode: "none", SupportsACP: boolPtr(true)},
		},
		Agents: []config.Agent{{
			Name:              "dog",
			Dir:               "repo",
			Provider:          "hermes",
			Session:           config.SessionTransportACP,
			ProcessNames:      []string{"hermes"},
			IdleTimeout:       "2h",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(2),
		}},
	}
	store := beads.NewMemStore()
	defaultLeg, acp := runtime.NewFake(), runtime.NewFake()
	acpLeg := runtime.NewFakeProfile(runtime.ProfileACP, runtime.FullFake{Fake: acp})
	sp := auto.New(defaultLeg, acpLeg)
	trigger := createRoutedReadyBeadForReplacement(t, store, "repo/dog", "cron order work")
	if queuedWork {
		createRoutedReadyBeadForReplacement(t, store, "repo/dog", "next cron order work")
	}

	seat := createCanonicalPoolSession(t, store, &cfg.Agents[0], now, 1)
	setPoolSessionActive(t, store, seat.ID)
	if err := store.SetMetadataBatch(seat.ID, map[string]string{
		"gc.trigger_bead_id": trigger.ID,
		"transport":          config.SessionTransportACP,
	}); err != nil {
		t.Fatalf("stamp seat: %v", err)
	}
	seat, err := store.Get(seat.ID)
	if err != nil {
		t.Fatalf("reload seat: %v", err)
	}
	name := seat.Metadata["session_name"]
	if err := acp.Start(context.Background(), name, runtime.Config{}); err != nil {
		t.Fatalf("start seat runtime on the ACP leg: %v", err)
	}
	if routeSeeded {
		sp.SeedRoutes([]string{name})
	} else {
		sp.SeedRoutes(nil)
	}
	// Self-complete: the agent closes its own work.
	if err := store.Close(trigger.ID); err != nil {
		t.Fatalf("close trigger: %v", err)
	}
	return acpPoolSeat{
		cityPath:   cityPath,
		cfg:        cfg,
		store:      store,
		defaultLeg: defaultLeg,
		acp:        acp,
		acpLeg:     acpLeg,
		sp:         sp,
		seatID:     seat.ID,
		name:       name,
	}
}

// drainAck acknowledges the drain as the seat's agent does. Its `gc runtime
// drain-ack` builds its own router over the same legs and seeds the routes
// from the session beads, so the acknowledgement lands on the leg the seat's
// bead names, whatever the controller's route table holds.
func (s acpPoolSeat) drainAck(t *testing.T) {
	t.Helper()
	sessions, err := loadSessionBeads(s.store)
	if err != nil {
		t.Fatalf("loadSessionBeads: %v", err)
	}
	agentSP := auto.New(s.defaultLeg, s.acpLeg)
	seedACPRoutesFromSnapshot(agentSP, newSessionBeadSnapshot(sessions), s.cfg.EffectiveCityName(), s.cfg)
	if err := newDrainOps(agentSP).setDrainAck(s.name); err != nil {
		t.Fatalf("setDrainAck: %v", err)
	}
	if source, err := s.acp.GetMeta(s.name, reconcilerDrainAckSourceKey); err != nil || source != drainAckSourceAgentValue {
		t.Fatalf("agent's drain-ack on the ACP leg: %s = %q (%v), want %q", reconcilerDrainAckSourceKey, source, err, drainAckSourceAgentValue)
	}
}

// openSeatRunningOnACPLeg returns the session name of an open pool seat other
// than s's whose runtime runs on the ACP leg and not on the default leg, or
// "" when there is none.
func (s acpPoolSeat) openSeatRunningOnACPLeg(t *testing.T) string {
	t.Helper()
	open, err := loadSessionBeads(s.store)
	if err != nil {
		t.Fatalf("loadSessionBeads: %v", err)
	}
	for _, b := range open {
		name := b.Metadata["session_name"]
		if b.ID != s.seatID && b.Metadata["template"] == "repo/dog" && s.acp.IsRunning(name) && !s.defaultLeg.IsRunning(name) {
			return name
		}
	}
	return ""
}

// requireAgentDrainAckStopPending fails unless, on the tick of the drain-ack,
// the seat's row is stop-pending while its runtime still carries the agent's
// acknowledgement. A drain the reconciler begins on its own re-stamps the
// acknowledgement as the reconciler's and reaches stop-pending a tick later.
func requireAgentDrainAckStopPending(t *testing.T, store beads.Store, leg *runtime.Fake, seatID, name string, out *strings.Builder) {
	t.Helper()
	got, err := store.Get(seatID)
	if err != nil {
		t.Fatalf("Get(%s): %v", seatID, err)
	}
	if reason := got.Metadata["state_reason"]; reason != sessionpkg.DrainAckStopPendingReason {
		t.Fatalf("pool seat bead %s state=%s state_reason=%s on the tick of its drain-ack, want state_reason=%s\n%s",
			seatID, got.Metadata["state"], reason, sessionpkg.DrainAckStopPendingReason, out.String())
	}
	if source, err := leg.GetMeta(name, reconcilerDrainAckSourceKey); err != nil || source != drainAckSourceAgentValue {
		t.Fatalf("%s on %s = %q (%v) when its stop was queued, want %q: the agent's drain-ack did not stop it\n%s",
			reconcilerDrainAckSourceKey, name, source, err, drainAckSourceAgentValue, out.String())
	}
}

// requireNoReconcilerDrain fails if the reconciler began a drain of name on
// its own; the seat stops because its agent acknowledged.
func requireNoReconcilerDrain(t *testing.T, name string, out *strings.Builder) {
	t.Helper()
	if line := "Draining session '" + name + "'"; strings.Contains(out.String(), line) {
		t.Fatalf("the reconciler began its own drain of %s (%q)\n%s", name, line, out.String())
	}
}

// stopCalls counts the Stop calls f received for name.
func stopCalls(f *runtime.Fake, name string) int {
	n := 0
	for _, call := range f.SnapshotCalls() {
		if call.Method == "Stop" && call.Name == name {
			n++
		}
	}
	return n
}
