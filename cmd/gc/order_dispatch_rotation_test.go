package main

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/orders"
)

// The per-tick dispatch budget walks a rotation ring: each budget-consuming
// fire advances nextDispatchStart, so a stable ring reaches its tail within
// ceil(N/B) progressing passes however many always-due orders sit at its head.
// A dispatcher REPLACEMENT (config reload, order rescan) builds a fresh
// instance, and these tests pin that the replacement keeps the ring's place
// instead of restarting at the always-due head (ga-dx3bq0, #8740).

// rotationFixtureOrders returns head always-due sweeps followed by tail
// orders, all cooldown 30s, so a pass 31s after the previous one finds every
// order due again.
func rotationFixtureOrders(head, tail int) []orders.Order {
	aa := make([]orders.Order, 0, head+tail)
	for i := 0; i < head; i++ {
		aa = append(aa, orders.Order{Name: fmt.Sprintf("head-%02d", i), Trigger: "cooldown", Interval: "30s", Exec: "true"})
	}
	for i := 0; i < tail; i++ {
		aa = append(aa, orders.Order{Name: fmt.Sprintf("tail-%02d", i), Trigger: "cooldown", Interval: "30s", Exec: "true"})
	}
	return aa
}

// newRotationDispatcher builds a dispatcher over aa against the shared store
// with the given budget and a successful exec.
func newRotationDispatcher(t *testing.T, aa []orders.Order, store beads.Store, budget int) *memoryOrderDispatcher {
	t.Helper()
	ad := buildOrderDispatcherFromListExec(aa, store, nil, successfulExec, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	m := ad.(*memoryOrderDispatcher)
	m.maxDispatchesPerTick = budget
	t.Cleanup(func() { m.dispatchCancel() })
	return m
}

// installThroughLane stages next as a rescan would and installs it through
// the lane's drain-and-replace path.
func installThroughLane(t *testing.T, cr *CityRuntime, next *memoryOrderDispatcher, now time.Time) {
	t.Helper()
	cr.stageOrderDispatcher(next, next.aa, fmt.Sprintf("sig-%d", now.UnixNano()), now)
	cr.tryInstallPendingOrderDispatcher(context.Background())
	if cr.od != next {
		t.Fatal("staged dispatcher was not installed")
	}
}

// TestDispatchBudgetRotationReachesTheTailAcrossDispatcherRebuilds is the
// defect: with 8 always-due head orders, 13 tail orders and a budget of 4, a
// replacement before every pass (or every second pass) restarted the rotation
// at the head, so the tail never fired.
func TestDispatchBudgetRotationReachesTheTailAcrossDispatcherRebuilds(t *testing.T) {
	for _, tc := range []struct {
		name         string
		replaceEvery int
	}{
		{name: "replaced before every pass", replaceEvery: 1},
		{name: "replaced before every second pass", replaceEvery: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			aa := rotationFixtureOrders(8, 13)
			store := beads.NewMemStore()
			cr := &CityRuntime{}
			cityPath := t.TempDir()
			now := time.Now()
			const passes = 6
			for pass := 0; pass < passes; pass++ {
				if pass%tc.replaceEvery == 0 {
					installThroughLane(t, cr, newRotationDispatcher(t, aa, store, 4), now)
				}
				m := cr.od.(*memoryOrderDispatcher)
				m.dispatch(context.Background(), cityPath, now)
				drainOrderDispatch(t, m)
				now = now.Add(31 * time.Second)
			}
			for _, a := range aa {
				if got := runCountFor(t, store, a.ScopedName()); got < 1 {
					t.Errorf("%s never fired in %d passes with a replacement every %d pass(es): the rotation restarted at the head", a.ScopedName(), passes, tc.replaceEvery)
				}
			}
		})
	}
}
