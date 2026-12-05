package main

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/session"
)

// #8364, v2 effect: a canonical singleton pool (max_active_sessions=1, no
// namepool) whose holder is asleep from a city stop, with routed work waiting
// and the rig leg's store read failing softly, wakes on its own bead — the
// same runtime name, no close, no fresh session beside it. Before the fix the
// pass retained the sleeping row every tick and started nothing.
func TestSimCanonicalSingletonCityStopHolderWakesInPlace(t *testing.T) {
	s := newSim(t, 1, simOpts{rows: func(s *sim) ([]beads.Bead, []beads.Bead) {
		s.cfg.Agents[0].MaxActiveSessions = intPtr(1)
		row := poolRow("gc-1", "worker", 1, "asleep",
			"agent_name", "worker", "pool_slot", "",
			"sleep_reason", string(session.SleepReasonCityStop),
			"slept_at", rowAt(-time.Hour))
		work := beads.Bead{
			ID: "gw-gc-1", Title: "work", Type: "task", Status: "open",
			Metadata: map[string]string{"gc.routed_to": "worker"},
		}
		return []beads.Bead{row, work}, nil
	}})
	s.lag = false
	s.advance(time.Second)
	// The rig leg's read fails softly — a partial store read, as the report's
	// DoltLite outages — so a pass that cannot conclude retains rows.
	s.env.RigStores = func() map[string]beads.Store {
		return map[string]beads.Store{simRigLeg: censusErrStore{
			s.legs[1].cache, &beads.PartialResultError{Op: "list", Err: errors.New("rig leg down")},
		}}
	}
	// Several patrols: the holder's row converges (its metadata, then its
	// runtime alias) before the wake's start runs — the #8364 report's
	// "repeated patrols" shape.
	for range 4 {
		s.settle()
	}

	b, err := s.legs[0].backing.Get("gc-1")
	if err != nil {
		t.Fatal(err)
	}
	if m := b.Metadata; m["state"] != "awake" || !s.livePane(b) {
		t.Errorf("holder row %v, own pane live %t, want the holder woken in place", m, s.livePane(b))
	}
	if !slices.ContainsFunc(s.sp.starts, func(st simStart) bool { return st.Name == "s-gc-1" && st.ID == "gc-1" }) {
		t.Errorf("starts %v, want the holder's own runtime started", s.sp.starts)
	}
	if rows, _ := s.legs[0].backing.List(beads.ListQuery{Label: session.LabelSession}); len(rows) != 1 {
		t.Errorf("%d session rows, want the holder alone, never reminted", len(rows))
	}
	s.noViolations(t)
}
