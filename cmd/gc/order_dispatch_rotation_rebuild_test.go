package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

// rotationFixtureOrders returns n cooldown orders that are due on every pass:
// a 30s interval with passes 31s apart leaves each one due again by the next
// pass, which is the always-due shape of the #8740 report.
func rotationFixtureOrders(n int) []orders.Order {
	aa := make([]orders.Order, 0, n)
	for i := 0; i < n; i++ {
		aa = append(aa, orders.Order{
			Name:     fmt.Sprintf("rot-%02d", i),
			Trigger:  "cooldown",
			Interval: "30s",
			Exec:     "true",
		})
	}
	return aa
}

// rotationFiredCounts counts order.fired events per scoped order name.
func rotationFiredCounts(t *testing.T, rec *memRecorder) map[string]int {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	out := make(map[string]int)
	for _, e := range rec.events {
		if e.Type == events.OrderFired {
			out[e.Subject]++
		}
	}
	return out
}

// TestDispatchBudgetRotationReachesTheTailAcrossDispatcherRebuilds reproduces
// the #8740 starvation shape against the replacement path: 8 always-due head
// orders and 13 tail orders, budget 4, with a FRESH dispatcher installed
// through replaceOrderDispatcher before each pass — the transition an order-set
// rescan or reload performs. A dispatcher that drops the rotation cursor on
// replacement restarts every pass at ring index 0, so the head consumes the
// whole budget on every pass and the tail never fires; carrying the cursor
// lets each pass resume where the previous one stopped, so six passes (24
// budget slots for 21 orders) reach every order at least once.
func TestDispatchBudgetRotationReachesTheTailAcrossDispatcherRebuilds(t *testing.T) {
	const (
		head   = 8
		tail   = 13
		passes = 6
	)
	aa := rotationFixtureOrders(head + tail)
	store := beads.NewMemStore()
	rec := &memRecorder{}
	cityPath := t.TempDir()
	start := time.Date(2030, 12, 1, 8, 0, 0, 0, time.UTC)

	fresh := func() *memoryOrderDispatcher {
		return suppressedOrderDispatcherFor(t, aa, store, rec)
	}
	cr := &CityRuntime{od: fresh()}
	now := start
	for pass := 0; pass < passes; pass++ {
		if pass > 0 {
			cr.replaceOrderDispatcher(fresh())
		}
		m := cr.od.(*memoryOrderDispatcher)
		m.dispatch(context.Background(), cityPath, now)
		m.drain(context.Background())
		now = now.Add(31 * time.Second)
	}

	counts := rotationFiredCounts(t, rec)
	var never []string
	for _, a := range aa {
		if counts[a.ScopedName()] == 0 {
			never = append(never, a.ScopedName())
		}
	}
	if len(never) > 0 {
		t.Fatalf("orders that never fired across %d rebuilt passes (budget %d, %d orders): %v",
			passes, defaultMaxOrderDispatchesPerTick, len(aa), never)
	}
}

// TestDispatchBudgetRotationReachesTheTailAcrossEverySecondRebuild is the
// slower-churn variant: the dispatcher is rebuilt before every SECOND pass,
// so one full rotation has two passes to complete inside one instance. At the
// pipeline base this still only ever fires the first eight orders — each
// rebuild resets the cursor to the always-due head, and two passes move it
// only eight entries before the next reset erases them again.
func TestDispatchBudgetRotationReachesTheTailAcrossEverySecondRebuild(t *testing.T) {
	const passes = 6
	aa := rotationFixtureOrders(21)
	store := beads.NewMemStore()
	rec := &memRecorder{}
	cityPath := t.TempDir()
	start := time.Date(2030, 12, 1, 8, 0, 0, 0, time.UTC)

	fresh := func() *memoryOrderDispatcher {
		return suppressedOrderDispatcherFor(t, aa, store, rec)
	}
	cr := &CityRuntime{od: fresh()}
	now := start
	for pass := 0; pass < passes; pass++ {
		if pass > 0 && pass%2 == 0 {
			cr.replaceOrderDispatcher(fresh())
		}
		m := cr.od.(*memoryOrderDispatcher)
		m.dispatch(context.Background(), cityPath, now)
		m.drain(context.Background())
		now = now.Add(31 * time.Second)
	}

	counts := rotationFiredCounts(t, rec)
	var never []string
	for _, a := range aa {
		if counts[a.ScopedName()] == 0 {
			never = append(never, a.ScopedName())
		}
	}
	if len(never) > 0 {
		t.Fatalf("orders that never fired across %d passes with a rebuild every second pass: %v", passes, never)
	}
}
