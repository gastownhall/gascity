package main

import (
	"context"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/orders"
)

// cursorCarryOrders builds never-run cooldown orders for the given names, so
// every ring member is due and the first one the budgeted pass attempts is
// exactly the resumed-at order.
func cursorCarryOrders(names []string) []orders.Order {
	aa := make([]orders.Order, 0, len(names))
	for _, name := range names {
		aa = append(aa, orders.Order{
			Name:     name,
			Trigger:  "cooldown",
			Interval: "30s",
			Exec:     "true",
		})
	}
	return aa
}

func cursorCarryIndex(names []string, want string) int {
	for i, name := range names {
		if name == want {
			return i
		}
	}
	return -1
}

// cursorCarryResume asserts, through a real budget-1 dispatch pass on the
// replacement dispatcher, which order the carried rotation resumes at: the
// outgoing dispatcher's ring positioned its cursor at oldCursorAt, the
// replacement carries newRing's names, and exactly wantFired fires.
func cursorCarryResume(t *testing.T, oldRing []string, oldCursorAt string, newRing []string, wantFired string) {
	t.Helper()
	store := beads.NewMemStore()
	rec := &memRecorder{}
	cityPath := t.TempDir()

	prev := suppressedOrderDispatcherFor(t, cursorCarryOrders(oldRing), store, rec)
	prev.nextDispatchStart = cursorCarryIndex(oldRing, oldCursorAt)
	next := suppressedOrderDispatcherFor(t, cursorCarryOrders(newRing), store, rec)
	next.maxDispatchesPerTick = 1

	cr := &CityRuntime{od: prev}
	cr.replaceOrderDispatcher(next)
	next.dispatch(context.Background(), cityPath, time.Date(2030, 12, 1, 8, 0, 0, 0, time.UTC))
	next.drain(context.Background())

	counts := rotationFiredCounts(t, rec)
	if len(counts) != 1 || counts[wantFired] != 1 {
		t.Fatalf("budget-1 pass after replacement fired %v, want exactly one fire of %q", counts, wantFired)
	}
}

// TestReplaceOrderDispatcherCarriesDispatchCursor pins the replacement-path
// cursor carry by asserting the next order a budget-1 pass actually attempts,
// rather than a copied integer: the resumed-at order is the one that fires.
// It covers the surviving target, insertion before the cursor, reordering,
// target removal (first surviving successor), removal of every successor
// (wraparound), and the disjoint-ring fallback to the new ring's start.
func TestReplaceOrderDispatcherCarriesDispatchCursor(t *testing.T) {
	t.Run("identical ring resumes at the outgoing next order", func(t *testing.T) {
		cursorCarryResume(t, []string{"alpha", "bravo", "charlie"}, "bravo",
			[]string{"alpha", "bravo", "charlie"}, "bravo")
	})
	t.Run("insertion before the cursor keeps the resumed order", func(t *testing.T) {
		cursorCarryResume(t, []string{"alpha", "bravo", "charlie"}, "bravo",
			[]string{"zulu", "alpha", "bravo", "charlie"}, "bravo")
	})
	t.Run("reordering keeps the resumed order", func(t *testing.T) {
		cursorCarryResume(t, []string{"alpha", "bravo", "charlie"}, "bravo",
			[]string{"charlie", "bravo", "alpha"}, "bravo")
	})
	t.Run("removed target falls to its first surviving successor", func(t *testing.T) {
		cursorCarryResume(t, []string{"alpha", "bravo", "charlie"}, "bravo",
			[]string{"alpha", "charlie"}, "charlie")
	})
	t.Run("removed target and successors wrap to the earlier survivor", func(t *testing.T) {
		cursorCarryResume(t, []string{"alpha", "bravo", "charlie", "delta"}, "charlie",
			[]string{"alpha"}, "alpha")
	})
	t.Run("disjoint rings fall back to the new ring's start", func(t *testing.T) {
		cursorCarryResume(t, []string{"alpha", "bravo", "charlie"}, "charlie",
			[]string{"xray", "yankee"}, "xray")
	})
}

// TestReplaceOrderDispatcherCarriesDispatchCursorEdgeCases covers the states
// a dispatch pass cannot express: the modulo normalization of an oversized
// cursor, scoped-name identity across rigs, empty rings, and predecessors
// that carry no cursor at all (nil or a non-memory dispatcher), which must
// leave the incoming cursor at zero.
func TestReplaceOrderDispatcherCarriesDispatchCursorEdgeCases(t *testing.T) {
	t.Run("oversized cursor is normalized modulo the outgoing ring", func(t *testing.T) {
		prev := &memoryOrderDispatcher{aa: cursorCarryOrders([]string{"alpha", "bravo", "charlie"})}
		prev.nextDispatchStart = 7 // 7 mod 3 = 1: bravo
		next := &memoryOrderDispatcher{aa: cursorCarryOrders([]string{"alpha", "bravo", "charlie"})}
		next.carryDispatchCursorFrom(prev)
		if next.nextDispatchStart != 1 {
			t.Fatalf("cursor after carry = %d, want 1 (bravo)", next.nextDispatchStart)
		}
	})
	t.Run("equal local names on separate rigs do not collide", func(t *testing.T) {
		prev := &memoryOrderDispatcher{aa: []orders.Order{
			{Name: "sweep", Rig: "rig-one", Trigger: "cooldown", Interval: "30s", Exec: "true"},
			{Name: "other", Trigger: "cooldown", Interval: "30s", Exec: "true"},
		}}
		prev.nextDispatchStart = 0 // sweep:rig:rig-one
		next := &memoryOrderDispatcher{aa: []orders.Order{
			{Name: "sweep", Rig: "rig-two", Trigger: "cooldown", Interval: "30s", Exec: "true"},
			{Name: "other", Trigger: "cooldown", Interval: "30s", Exec: "true"},
		}}
		next.carryDispatchCursorFrom(prev)
		// sweep:rig:rig-one is not sweep:rig:rig-two, so the carry walks to the
		// first shared identity: other, at new index 1.
		if next.nextDispatchStart != 1 {
			t.Fatalf("cursor after carry = %d, want 1 (other; rig-scoped names must not collide)", next.nextDispatchStart)
		}
	})
	t.Run("empty incoming or outgoing ring keeps the zero cursor", func(t *testing.T) {
		prev := &memoryOrderDispatcher{aa: cursorCarryOrders([]string{"alpha", "bravo"})}
		prev.nextDispatchStart = 1
		next := &memoryOrderDispatcher{aa: cursorCarryOrders([]string{"alpha", "bravo"})}
		next.carryDispatchCursorFrom(&memoryOrderDispatcher{}) // empty outgoing ring
		if next.nextDispatchStart != 0 {
			t.Fatalf("cursor after carry from an empty ring = %d, want 0", next.nextDispatchStart)
		}
		next.carryDispatchCursorFrom(prev)
		if next.nextDispatchStart != 1 {
			t.Fatalf("cursor after carry from a live ring = %d, want 1", next.nextDispatchStart)
		}
		empty := &memoryOrderDispatcher{}
		empty.carryDispatchCursorFrom(prev) // empty incoming ring
		if empty.nextDispatchStart != 0 {
			t.Fatalf("empty ring's cursor after carry = %d, want 0", empty.nextDispatchStart)
		}
	})
	t.Run("nil and non-memory predecessors leave the cursor at zero", func(t *testing.T) {
		store := beads.NewMemStore()
		rec := &memRecorder{}
		next := suppressedOrderDispatcherFor(t, cursorCarryOrders([]string{"alpha", "bravo"}), store, rec)
		next.maxDispatchesPerTick = 1

		cr := &CityRuntime{} // nil predecessor
		cr.replaceOrderDispatcher(next)
		if next.nextDispatchStart != 0 {
			t.Fatalf("cursor after replacing a nil predecessor = %d, want 0", next.nextDispatchStart)
		}

		other := suppressedOrderDispatcherFor(t, cursorCarryOrders([]string{"alpha", "bravo"}), store, rec)
		other.maxDispatchesPerTick = 1
		cr = &CityRuntime{od: cursorCarryFakeDispatcher{}}
		cr.replaceOrderDispatcher(other)
		if other.nextDispatchStart != 0 {
			t.Fatalf("cursor after replacing a non-memory predecessor = %d, want 0", other.nextDispatchStart)
		}

		// Both fall back to the new ring's start: alpha fires.
		other.dispatch(context.Background(), t.TempDir(), time.Date(2030, 12, 1, 8, 0, 0, 0, time.UTC))
		other.drain(context.Background())
		counts := rotationFiredCounts(t, rec)
		if len(counts) != 1 || counts["alpha"] != 1 {
			t.Fatalf("budget-1 pass after a non-memory predecessor fired %v, want exactly alpha", counts)
		}
	})
}

// cursorCarryFakeDispatcher is a non-memory orderDispatcher, the shape a
// future alternate implementation would present to replaceOrderDispatcher.
type cursorCarryFakeDispatcher struct{}

func (cursorCarryFakeDispatcher) dispatch(context.Context, string, time.Time) {}
func (cursorCarryFakeDispatcher) drain(context.Context) bool                  { return true }
