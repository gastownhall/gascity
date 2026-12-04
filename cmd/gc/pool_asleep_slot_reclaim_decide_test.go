package main

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// The v2 allocator's half of the #9117 characterization: the same asleep
// slot row, seen by decidePass. The pass cannot reuse it (no selection
// carve-out covers it), so the fresh create it plans instead is refused by
// the slot the asleep row holds, and the row's own classification carries the
// close: desireDrain/orphaned when nothing else of the template is desired,
// desireSleep (the pool-slot close) when a running sibling keeps the
// template desired.

// rowFactsForEntry builds the armClose input for one decide entry: the
// entry, its census row, and a minimal World carrying the pass's clock and
// city.
func rowFactsForEntry(t *testing.T, f *allocFixture, e *selectionEntry) *rowFacts {
	t.Helper()
	c := f.census()
	row, ok := c.Rows[e.Key]
	if !ok {
		t.Fatalf("no census row for entry %v", e.Key)
	}
	return &rowFacts{
		w: &World{
			Now:         f.in.Now,
			Census:      c,
			Mislabelled: map[rowKey]bool{},
			CityPath:    f.in.CityPath,
		},
		k:     e.Key,
		entry: e,
		row:   row,
		found: true,
	}
}

func TestPoolAsleepSlotReclaimDecidePasses(t *testing.T) {
	asleep := poolRow("gc-1", "worker", 1, "asleep",
		"sleep_reason", string(session.SleepReasonCityStop),
		"slept_at", ago(time.Hour))
	asleep2 := poolRow("gc-2", "worker", 2, "asleep",
		"sleep_reason", string(session.SleepReasonCityStop),
		"slept_at", ago(time.Hour))

	t.Run("nothing else desired: pass 1 refuses the create and closes the row as an orphan", func(t *testing.T) {
		cfg := &config.City{Agents: []config.Agent{allocPoolAgent("worker", 2)}}
		f := newAllocFixture(t, cfg).sessions(asleep, asleep2).demand("worker", "w-1")
		d := f.decide()

		if len(d.Plans) != 0 {
			t.Fatalf("pass 1 planned %d creates beside the held slot, want the max-refusal to defer them", len(d.Plans))
		}
		if !traceHas(d, gateNoSlot) {
			t.Fatalf("pass 1 traced no %s refusal; trace: %+v", gateNoSlot, d.Trace)
		}
		e := entryOf(t, d, "gc-1")
		if e.Desired != desireDrain || e.DrainReason != drainOrphaned {
			t.Fatalf("asleep row entry = desired %v drain %q, want desireDrain/orphaned (nothing else of the template is desired)", e.Desired, e.DrainReason)
		}
		it, ok := armClose(rowFactsForEntry(t, f, e))
		if !ok || it.Reason != decideCloseOrphan {
			t.Fatalf("armClose = (%+v, %t), want the orphan close (%s) to free the slot the refused create needs", it, ok, decideCloseOrphan)
		}
	})

	t.Run("pass 2, the close landed: the refused create plans slot 1", func(t *testing.T) {
		cfg := &config.City{Agents: []config.Agent{allocPoolAgent("worker", 2)}}
		f := newAllocFixture(t, cfg).demand("worker", "w-1")
		got := planSlots(f.decide(), "worker")
		if len(got) != 1 || got[0] != 1 {
			t.Fatalf("pass 2 planned slots %v, want exactly the fresh slot-1 create for the routed work", got)
		}
	})

	t.Run("template desired: the asleep row closes as a pool slot", func(t *testing.T) {
		cfg := &config.City{Agents: []config.Agent{allocPoolAgent("worker", 2)}}
		f := newAllocFixture(t, cfg).
			sessions(asleep, poolRow("gc-2", "worker", 2, "active")).
			alive("s-gc-2", InventoryAttrs{}).
			demand("worker", "w-1")
		f.in.Demand.AssignedWork = []beads.Bead{{ID: "w-0", Status: "open", Assignee: "s-gc-2"}}
		d := f.decide()

		if len(d.Plans) != 0 {
			t.Fatalf("pass planned %d creates beside the held slot, want the max-refusal to defer them", len(d.Plans))
		}
		if !traceHas(d, gateNoSlot) {
			t.Fatalf("pass traced no %s refusal; trace: %+v", gateNoSlot, d.Trace)
		}
		e := entryOf(t, d, "gc-1")
		if !e.InDesired || e.Desired != desireSleep {
			t.Fatalf("asleep row entry = inDesired %t desired %v, want inDesired/desireSleep (the running sibling keeps the template desired)", e.InDesired, e.Desired)
		}
		it, ok := armClose(rowFactsForEntry(t, f, e))
		if !ok || it.Reason != decideClosePoolSlot {
			t.Fatalf("armClose = (%+v, %t), want the pool-slot close (%s) to free the freeable asleep slot", it, ok, decideClosePoolSlot)
		}
	})
}
