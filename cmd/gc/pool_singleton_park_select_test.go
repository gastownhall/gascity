package main

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// TestSelectOrPlanPoolSessionBead_CanonicalSingletonParkedRowIsSelected is
// the selection-level half of gastownhall/gascity#8364: a persistent
// max_active_sessions=1 pool whose only row is parked asleep after a
// city-stop must surface that row as the template's desired session for an
// anonymous request. Today selectablePoolSessionInfo skips the row and
// claimFreshPoolSlotInfo then fails closed on the name the same row still
// holds ("canonical pool template ... is held by session ..."), so the pool
// stalls on every tick instead of reusing the seat it already owns.
func TestSelectOrPlanPoolSessionBead_CanonicalSingletonParkedRowIsSelected(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	seat, err := store.Create(beads.Bead{
		Title:  "repo/worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "repo/worker",
			"agent_name":   "repo/worker",
			"session_name": "repo--worker",
			"pool_managed": "true",
			"state":        "asleep",
			"sleep_reason": "city-stop",
			"slept_at":     "2026-11-29T00:00:00Z",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{Agents: []config.Agent{{
		Dir:               "repo",
		Name:              "worker",
		StartCommand:      "true",
		MinActiveSessions: intPtr(1),
		MaxActiveSessions: intPtr(1),
	}}}
	cfgAgent := &cfg.Agents[0]
	bp := &agentBuildParams{
		city:                             cfg,
		beadStore:                        store,
		sessionBeads:                     newSessionBeadSnapshot([]beads.Bead{seat}),
		agents:                           cfg.Agents,
		sessionSnapshotComplete:          true,
		sessionSnapshotCompletenessKnown: true,
	}

	info, slot, plan, err := selectOrPlanPoolSessionBead(
		bp,
		cfgAgent,
		"repo/worker",
		nil,
		SessionRequest{},
		time.Date(2026, 11, 29, 4, 0, 0, 0, time.UTC),
		map[string]bool{},
		map[int]bool{},
	)
	if err != nil {
		t.Fatalf("selectOrPlanPoolSessionBead(anonymous, parked singleton row): %v; "+
			"want the parked row selected — the row itself is the canonical holder, so a "+
			"fresh create can never succeed until the row is closed by hand (#8364)", err)
	}
	if plan != nil {
		t.Fatalf("selectOrPlanPoolSessionBead(anonymous, parked singleton row) returned a create plan %q; want reuse of %s", plan.qualifiedInstance, seat.ID)
	}
	if info.ID != seat.ID {
		t.Fatalf("selectOrPlanPoolSessionBead(anonymous, parked singleton row) selected %q; want the parked row %q", info.ID, seat.ID)
	}
	if slot != 0 {
		t.Fatalf("selected slot = %d; want the singleton's canonical slot 0", slot)
	}
}
