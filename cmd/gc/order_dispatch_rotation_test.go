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

// rotationStubDispatcher is an orderDispatcher that is not the memory
// dispatcher, standing in for a predecessor with no rotation to carry.
type rotationStubDispatcher struct{}

func (rotationStubDispatcher) dispatch(context.Context, string, time.Time) {}
func (rotationStubDispatcher) drain(context.Context) bool                  { return true }

func cursorOrder(name, rig string) orders.Order {
	return orders.Order{Name: name, Rig: rig, Trigger: "cooldown", Interval: "30s", Exec: "true"}
}

func cursorOrders(names ...string) []orders.Order {
	aa := make([]orders.Order, 0, len(names))
	for _, name := range names {
		aa = append(aa, cursorOrder(name, ""))
	}
	return aa
}

// firstAttemptAfterReplace installs a budget-1 dispatcher over next through
// replaceOrderDispatcher (prev is whatever cr.od already holds) and reports
// the one order its first pass fired.
func firstAttemptAfterReplace(t *testing.T, cr *CityRuntime, next []orders.Order) string {
	t.Helper()
	store := beads.NewMemStore()
	m := newRotationDispatcher(t, next, store, 1)
	cr.replaceOrderDispatcher(m)
	m.dispatch(context.Background(), t.TempDir(), time.Now())
	drainOrderDispatch(t, m)
	var fired []string
	for _, a := range next {
		if runCountFor(t, store, a.ScopedName()) > 0 {
			fired = append(fired, a.ScopedName())
		}
	}
	if len(fired) != 1 {
		t.Fatalf("budget-1 pass fired %v, want exactly one order", fired)
	}
	return fired[0]
}

// TestReplaceOrderDispatcherCarriesDispatchCursor pins the resume point by the
// order a replacement actually attempts first, not by a copied integer: the
// next scoped order of the outgoing ring when it survives, else its first
// surviving successor, else the new ring's start.
func TestReplaceOrderDispatcherCarriesDispatchCursor(t *testing.T) {
	scopedName := func(name, rig string) string {
		a := cursorOrder(name, rig)
		return a.ScopedName()
	}
	for _, tc := range []struct {
		name   string
		prev   []orders.Order
		cursor int
		next   []orders.Order
		want   string
	}{
		{
			name: "insertion before the cursor", prev: cursorOrders("a", "b", "c", "d"), cursor: 2,
			next: cursorOrders("z", "a", "b", "c", "d"), want: "c",
		},
		{
			name: "reordered ring", prev: cursorOrders("a", "b", "c", "d"), cursor: 2,
			next: cursorOrders("d", "a", "c", "b"), want: "c",
		},
		{
			name: "cursor order removed", prev: cursorOrders("a", "b", "c", "d"), cursor: 2,
			next: cursorOrders("a", "b", "d"), want: "d",
		},
		{
			name: "several removed successors", prev: cursorOrders("a", "b", "c", "d", "e"), cursor: 2,
			next: cursorOrders("a", "b", "e"), want: "e",
		},
		{
			name: "successor search wraps the outgoing ring", prev: cursorOrders("a", "b", "c", "d"), cursor: 3,
			next: cursorOrders("c", "b"), want: "b",
		},
		{
			name: "cursor beyond the ring is taken modulo its length", prev: cursorOrders("a", "b", "c", "d"), cursor: 6,
			next: cursorOrders("z", "c", "a"), want: "c",
		},
		{
			name:   "same local name on separate rigs keeps its scope",
			prev:   []orders.Order{cursorOrder("x", "rig-a"), cursorOrder("x", "rig-b"), cursorOrder("y", "")},
			cursor: 1,
			next:   []orders.Order{cursorOrder("y", ""), cursorOrder("x", "rig-b"), cursorOrder("x", "rig-a")},
			want:   scopedName("x", "rig-b"),
		},
		{
			name: "disjoint ring falls back to its start", prev: cursorOrders("a", "b"), cursor: 1,
			next: cursorOrders("p", "q"), want: "p",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := newRotationDispatcher(t, tc.prev, beads.NewMemStore(), 1)
			prev.nextDispatchStart = tc.cursor
			cr := &CityRuntime{od: prev}
			if got := firstAttemptAfterReplace(t, cr, tc.next); got != tc.want {
				t.Fatalf("first order attempted after replacement = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("empty outgoing ring falls back to the start", func(t *testing.T) {
		cr := &CityRuntime{od: &memoryOrderDispatcher{nextDispatchStart: 3}}
		if got := firstAttemptAfterReplace(t, cr, cursorOrders("p", "q")); got != "p" {
			t.Fatalf("first order attempted = %q, want p", got)
		}
	})
	t.Run("no predecessor starts at the head", func(t *testing.T) {
		cr := &CityRuntime{}
		if got := firstAttemptAfterReplace(t, cr, cursorOrders("p", "q")); got != "p" {
			t.Fatalf("first order attempted = %q, want p", got)
		}
	})
	t.Run("non-memory predecessor starts at the head", func(t *testing.T) {
		cr := &CityRuntime{od: rotationStubDispatcher{}}
		if got := firstAttemptAfterReplace(t, cr, cursorOrders("p", "q")); got != "p" {
			t.Fatalf("first order attempted = %q, want p", got)
		}
	})
}
