package main

import (
	"context"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/session"
)

// The fresh cycle's defer (SESS-612, plan C7a-2c), in the stop verb's
// first section: the previous bead's live read, then legacy's defer on it.

// causeFreshCycleDefer: the previous bead is still open, or this
// incarnation already woke after it closed.
const causeFreshCycleDefer = "fresh-cycle-defer"

// causeFreshCycleBusy: the routed leaf's boundary read holds the cycle
// (freshCycleHold): a turn runs, an interaction is pending, background work
// runs, or the read could not prove the session at its prompt.
const causeFreshCycleBusy = "fresh-cycle-busy"

// freshCyclePrev is the fresh cycle's live read of the row's previous bead.
type freshCyclePrev struct {
	none  bool // the row records no previous bead
	found bool
	bead  beads.Bead
}

// freshCycleProbe reads the fresh cycle's previous bead live over the
// pass's work legs (readLive: the store that owns it by residency); any
// other stop reads nothing.
func freshCycleProbe(_ context.Context, r effectReads, v txView) (freshCyclePrev, error) {
	if v.It.Reason != decideFreshCycle {
		return freshCyclePrev{}, nil
	}
	prev := strings.TrimSpace(v.Row.CurrentlyProcessingBeadID)
	if prev == "" {
		return freshCyclePrev{none: true}, nil
	}
	b, found, err := r.legs.readLive(prev)
	return freshCyclePrev{found: found, bead: b}, err
}

// stopDecideAfterProbe is stopDecide, after the fresh cycle's defer and its
// turn boundary's hold.
func stopDecideAfterProbe(v txView, prev freshCyclePrev, err error) txStep {
	if v.It.Reason == decideFreshCycle {
		if freshCycleDefers(v.Row, prev, err) {
			return txStep{Refuse: causeFreshCycleDefer}
		}
		if hold := freshCycleBoundaryHold(v); hold != "" && !v.It.ForcedCycle {
			return txStep{Refuse: causeFreshCycleBusy, Err: &freshCycleHeldError{Hold: hold}}
		}
	}
	return stopDecide(v)
}

// freshCycleBoundaryHold is the hold the effect's boundary read gives the
// cycle, against the row's declared ready prompt; "" with no read.
func freshCycleBoundaryHold(v txView) string {
	if v.Fence.FreshBoundary == nil {
		return ""
	}
	res, _ := v.World.Templates.lookup(v.Row)
	return freshCycleHold(*v.Fence.FreshBoundary, freshPromptDeclared(res.TP))
}

// freshCycleHeldError names the hold that refused a fresh cycle.
type freshCycleHeldError struct{ Hold string }

func (e *freshCycleHeldError) Error() string { return "fresh cycle held: " + e.Hold }

// freshCycleDefers is legacy's defer, on the probe's answer: the previous
// bead still open, or this incarnation awake since after it closed. A read
// that failed, expired included, defers: it proves the bead neither open
// nor closed (the #7879 review; legacy cycles). No previous bead, or one no
// store holds, cycles.
func freshCycleDefers(row session.Info, prev freshCyclePrev, err error) bool {
	switch {
	case err != nil:
		return true
	case prev.none, !prev.found:
		return false
	case !convoycore.IsTerminalStatus(prev.bead.Status):
		return true
	}
	closedAt := beadClosedAt(prev.bead)
	awake, perr := time.Parse(time.RFC3339Nano, row.AwakeStartedAt)
	return perr == nil && !closedAt.IsZero() && awake.After(closedAt)
}
