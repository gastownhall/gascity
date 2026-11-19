package main

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// freshBoundaryLeaf is the sim's runtime with a pane its tests script: busy
// shows a turn on every live session's screen.
type freshBoundaryLeaf struct {
	*simProvider
	busy atomic.Bool
}

// SnapshotIdle reads a live session idle unless busy; a missing one errs.
func (l *freshBoundaryLeaf) SnapshotIdle(name string) (bool, error) {
	l.mu.Lock()
	_, live := l.rts[name]
	l.mu.Unlock()
	if !live {
		return false, runtime.ErrSessionNotFound
	}
	return !l.busy.Load(), nil
}

// freshBoundarySim is freshSim on a freshBoundaryLeaf whose pane starts
// busy as set.
func freshBoundarySim(t *testing.T, old beads.Bead, busy bool) (*sim, *freshBoundaryLeaf) {
	t.Helper()
	var leaf *freshBoundaryLeaf
	s := freshSimWith(t, simOpts{leaf: func(sp *simProvider) runtime.Provider {
		leaf = &freshBoundaryLeaf{simProvider: sp}
		leaf.busy.Store(busy)
		return leaf
	}}, old)
	return s, leaf
}

// closedOldBead is gc-1's previous bead, closed after it woke, so the
// previous-bead defer lets the cycle run.
func closedOldBead() beads.Bead {
	return beads.Bead{ID: "gw-old", Title: "done", Type: "task", Status: "closed", Assignee: "gc-1", Metadata: map[string]string{"gc.routed_to": "worker", "closed_at": rowAt(-time.Hour)}}
}

// freshCycleRounds counts the sim's fresh-cycle effects, and those refused
// with cause.
func freshCycleRounds(s *sim, cause string) (cycles, refused int) {
	for _, r := range s.round {
		if r.it.Reason == decideFreshCycle {
			cycles++
			if r.res.Outcome == settledRefused && r.res.Cause == cause {
				refused++
			}
		}
	}
	return cycles, refused
}

// simKills is how many runtimes the sim's effects stopped.
func simKills(s *sim) int {
	s.sp.mu.Lock()
	defer s.sp.mu.Unlock()
	return len(s.sp.kills)
}

// TestFreshCycleV2DefersWhileBusy (ga-3795tj AC-1): under the v2
// reconciler a live fresh-mode row whose routed leaf reads a turn running
// is not stopped when a reassign makes its cycle due (the lane's busy pane
// keeps the arm from proposing it, and a proposed cycle is refused), and
// stays on its previous bead however long the turn runs; the first pass
// after the leaf reads idle cycles it onto the new bead.
func TestFreshCycleV2DefersWhileBusy(t *testing.T) {
	s, leaf := freshBoundarySim(t, closedOldBead(), true)
	for range 10 {
		s.settle()
		s.advance(simPatrol)
	}
	cycles, busy := freshCycleRounds(s, "fresh-cycle-busy")
	if kills := simKills(s); busy != cycles || kills != 0 || s.gc1()[session.CurrentBeadIDKey] != "gw-old" {
		t.Fatalf("fresh cycles %d (busy refusals %d), kills %d, row %v; want the cycle held on gw-old while the turn runs", cycles, busy, kills, s.gc1())
	}
	leaf.busy.Store(false)
	s.settle()
	if kills := simKills(s); kills != 1 {
		t.Fatalf("kills %d on the first pass after the leaf read idle, want the cycle", kills)
	}
	for range 4 {
		s.settle()
		s.advance(simPatrol)
	}
	if b, _ := s.legs[0].backing.Get("gc-1"); simKills(s) != 1 || b.Metadata[session.CurrentBeadIDKey] != "gw-new" || !s.livePane(b) {
		t.Fatalf("kills %d, row %v; want one cycle onto gw-new", simKills(s), b.Metadata)
	}
	s.noViolations(t)
}

// TestFreshCycleV2BusyBoundaryRefuses (ga-3795tj AC-1): the stop verb's
// first section refuses a fresh cycle whose boundary read shows a turn
// running, with cause fresh-cycle-busy and the hold named, and writes
// nothing; the cycle's stop asks for that read.
func TestFreshCycleV2BusyBoundaryRefuses(t *testing.T) {
	busy := freshBoundaryReading{Source: freshBoundarySnapshot, First: freshPaneLook{State: contentBusy}}
	v := txView{It: intent{Kind: intentStop, Reason: decideFreshCycle}, World: &World{}, Fence: txFence{FreshBoundary: &busy}}
	step := stopDecideAfterProbe(v, freshCyclePrev{none: true, anchorLive: true}, nil)
	var held *freshCycleHeldError
	if step.Refuse != causeFreshCycleBusy || !errors.As(step.Err, &held) || held.Hold != freshHoldTurnRunning || step.writes() {
		t.Fatalf("step = %+v, want a fresh-cycle-busy refusal naming %q", step, freshHoldTurnRunning)
	}
	if n := stopNeeds(&World{}, intent{Kind: intentStop, Reason: decideFreshCycle}); !n.FreshBoundary {
		t.Fatal("the fresh cycle's stop does not read its boundary")
	}
}
