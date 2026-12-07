package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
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

// starvedPayload is the order.starved wire shape the tests read back.
type starvedPayload struct {
	OrderName            string `json:"order_name"`
	Consecutive          int    `json:"consecutive"`
	FirstUnreached       string `json:"first_unreached"`
	UnreachedForMS       int64  `json:"unreached_for_ms"`
	MaxDispatchesPerTick int    `json:"max_dispatches_per_tick"`
	OrderCount           int    `json:"order_count"`
	RotationPasses       int    `json:"rotation_passes"`
}

// starvedEvents returns the recorded order.starved events by subject, decoding
// each payload.
func starvedEvents(t *testing.T, rec *memRecorder) map[string][]starvedPayload {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	out := make(map[string][]starvedPayload)
	for _, e := range rec.events {
		if e.Type != "order.starved" {
			continue
		}
		var p starvedPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("decode order.starved payload %s: %v", e.Payload, err)
		}
		if p.OrderName != e.Subject {
			t.Fatalf("order.starved subject %q carries payload for %q", e.Subject, p.OrderName)
		}
		out[e.Subject] = append(out[e.Subject], p)
	}
	return out
}

// starvationFixture is a stable dispatcher whose cursor the test can force back
// to the head before a pass, standing in for the rebuild churn that leaves the
// same orders unreached pass after pass.
type starvationFixture struct {
	t        *testing.T
	m        *memoryOrderDispatcher
	rec      *memRecorder
	stderr   *bytes.Buffer
	store    beads.Store
	cityPath string
}

func newStarvationFixture(t *testing.T, aa []orders.Order, budget int) *starvationFixture {
	t.Helper()
	rec := &memRecorder{}
	store := beads.NewMemStore()
	ad := buildOrderDispatcherFromListExec(aa, store, nil, successfulExec, rec)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	m := ad.(*memoryOrderDispatcher)
	m.maxDispatchesPerTick = budget
	var stderr bytes.Buffer
	m.stderr = lockedStderr(&stderr)
	t.Cleanup(func() { m.dispatchCancel() })
	return &starvationFixture{t: t, m: m, rec: rec, stderr: &stderr, store: store, cityPath: t.TempDir()}
}

// passFromHead runs one completed pass starting at the ring's head.
func (f *starvationFixture) passFromHead(now time.Time) {
	f.t.Helper()
	f.m.nextDispatchStart = 0
	f.pass(now)
}

// pass runs one completed pass from wherever the cursor is.
func (f *starvationFixture) pass(now time.Time) {
	f.t.Helper()
	f.m.dispatch(context.Background(), f.cityPath, now)
	drainOrderDispatch(f.t, f.m)
}

// TestOrderRotationStarvationObservation pins the order.starved event: with
// the ring reset to its head before every pass, a 3-order ring at budget 1
// (rotation bound 3) leaves b and c unreached, and the event fires on exactly
// the sixth consecutive exclusion, then not again until an hour has passed.
func TestOrderRotationStarvationObservation(t *testing.T) {
	f := newStarvationFixture(t, cursorOrders("a", "b", "c"), 1)
	start := time.Now().UTC()
	now := start
	for pass := 1; pass <= 5; pass++ {
		f.passFromHead(now)
		if got := starvedEvents(t, f.rec); len(got) != 0 {
			t.Fatalf("pass %d (threshold 6): order.starved emitted early: %+v", pass, got)
		}
		now = now.Add(31 * time.Second)
	}
	sixth := now
	f.passFromHead(sixth)
	got := starvedEvents(t, f.rec)
	if len(got) != 2 || len(got["b"]) != 1 || len(got["c"]) != 1 {
		t.Fatalf("after the sixth exclusion order.starved = %+v, want exactly one each for b and c", got)
	}
	if _, ok := got["a"]; ok {
		t.Fatal("order a fired every pass and must not be reported starved")
	}
	want := starvedPayload{
		OrderName:            "b",
		Consecutive:          6,
		FirstUnreached:       start.Format(time.RFC3339),
		UnreachedForMS:       sixth.Sub(start).Milliseconds(),
		MaxDispatchesPerTick: 1,
		OrderCount:           3,
		RotationPasses:       3,
	}
	if got["b"][0] != want {
		t.Fatalf("order.starved payload = %+v, want %+v", got["b"][0], want)
	}
	for _, name := range []string{"b", "c"} {
		if !strings.Contains(f.stderr.String(), "order "+name+" starved") {
			t.Fatalf("stderr carries no starvation diagnostic for %s:\n%s", name, f.stderr.String())
		}
	}

	// The streak continues on rapid passes without repeating the alert.
	f.passFromHead(sixth.Add(31 * time.Second))
	f.passFromHead(sixth.Add(time.Hour - time.Second))
	if got := starvedEvents(t, f.rec); len(got["b"]) != 1 {
		t.Fatalf("order.starved repeated within the hour: %d events for b", len(got["b"]))
	}
	// Exactly one hour after the last alert, the continuing streak alerts again.
	f.passFromHead(sixth.Add(time.Hour))
	got = starvedEvents(t, f.rec)
	if len(got["b"]) != 2 {
		t.Fatalf("order.starved for b after an hour = %d events, want 2", len(got["b"]))
	}
	if got["b"][1].Consecutive != 9 {
		t.Fatalf("repeat alert consecutive = %d, want 9", got["b"][1].Consecutive)
	}
}

// TestOrderRotationStarvationThresholdKeepsTheLargestBound pins that a budget
// change mid-streak cannot shrink the threshold: the streak keeps the largest
// rotation bound it has seen, and reports it.
func TestOrderRotationStarvationThresholdKeepsTheLargestBound(t *testing.T) {
	f := newStarvationFixture(t, cursorOrders("a", "b", "c", "d"), 1)
	now := time.Now().UTC()
	// Budget 1: bound ceil(4/1)=4; b, c and d are excluded twice.
	for pass := 1; pass <= 2; pass++ {
		f.passFromHead(now)
		now = now.Add(31 * time.Second)
	}
	// Budget 2: bound ceil(4/2)=2, but c and d keep the bound 4 they saw.
	f.m.maxDispatchesPerTick = 2
	for pass := 3; pass <= 7; pass++ {
		f.passFromHead(now)
		if got := starvedEvents(t, f.rec); len(got) != 0 {
			t.Fatalf("pass %d: order.starved below the retained threshold 8: %+v", pass, got)
		}
		now = now.Add(31 * time.Second)
	}
	f.passFromHead(now)
	got := starvedEvents(t, f.rec)
	if len(got) != 2 || len(got["c"]) != 1 || len(got["d"]) != 1 {
		t.Fatalf("pass 8: order.starved = %+v, want one each for c and d", got)
	}
	if p := got["c"][0]; p.Consecutive != 8 || p.RotationPasses != 4 || p.MaxDispatchesPerTick != 2 || p.OrderCount != 4 {
		t.Fatalf("order.starved payload = %+v, want consecutive 8, rotation_passes 4, budget 2, order_count 4", p)
	}
}

// starvedCountB returns how many order.starved events name order b, the
// middle of the three-order fixtures below.
func starvedCountB(t *testing.T, rec *memRecorder) int {
	t.Helper()
	return len(starvedEvents(t, rec)["b"])
}

// TestOrderRotationStarvationExclusions pins what does and does not count as a
// budget exclusion: reaching an order or filtering it for any other reason
// ends its streak, so a later episode must meet the full threshold again; a
// stable rotation, an evaluated condition order, a canceled pass and an
// unlimited budget never produce one.
func TestOrderRotationStarvationExclusions(t *testing.T) {
	t.Run("reaching the order clears its streak", func(t *testing.T) {
		f := newStarvationFixture(t, cursorOrders("a", "b", "c"), 1)
		now := time.Now().UTC()
		for pass := 1; pass <= 5; pass++ {
			f.passFromHead(now)
			now = now.Add(31 * time.Second)
		}
		// The cursor sits at b after a fired, so this pass reaches b.
		f.pass(now)
		now = now.Add(31 * time.Second)
		for pass := 1; pass <= 5; pass++ {
			f.passFromHead(now)
			if got := starvedCountB(t, f.rec); got != 0 {
				t.Fatalf("b reported starved %d time(s) %d pass(es) into a fresh streak: reaching it did not clear the old one", got, pass)
			}
			now = now.Add(31 * time.Second)
		}
		f.passFromHead(now)
		if got := starvedCountB(t, f.rec); got != 1 {
			t.Fatalf("b order.starved after a full fresh streak = %d, want 1", got)
		}
	})

	t.Run("filtering the order for another reason clears its streak", func(t *testing.T) {
		f := newStarvationFixture(t, cursorOrders("a", "b", "c"), 1)
		now := time.Now().UTC()
		for pass := 1; pass <= 5; pass++ {
			f.passFromHead(now)
			now = now.Add(31 * time.Second)
		}
		// A gate backoff takes b out of the pass before the budget is spent.
		f.m.setGateBackoff("b", now.Add(time.Minute))
		f.passFromHead(now)
		if got := starvedCountB(t, f.rec); got != 0 {
			t.Fatalf("b reported starved while a gate backoff, not the budget, held it: %d event(s)", got)
		}
		now = now.Add(2 * time.Minute)
		for pass := 1; pass <= 5; pass++ {
			f.passFromHead(now)
			if got := starvedCountB(t, f.rec); got != 0 {
				t.Fatalf("b reported starved %d pass(es) after the backoff: the gate exclusion did not clear its streak", pass)
			}
			now = now.Add(31 * time.Second)
		}
		f.passFromHead(now)
		if got := starvedCountB(t, f.rec); got != 1 {
			t.Fatalf("b order.starved after a full fresh streak = %d, want 1", got)
		}
	})

	t.Run("a canceled pass neither advances nor clears a streak", func(t *testing.T) {
		f := newStarvationFixture(t, cursorOrders("a", "b", "c"), 1)
		now := time.Now().UTC()
		for pass := 1; pass <= 5; pass++ {
			f.passFromHead(now)
			now = now.Add(31 * time.Second)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		f.m.nextDispatchStart = 0
		f.m.dispatch(ctx, f.cityPath, now)
		drainOrderDispatch(t, f.m)
		if got := starvedCountB(t, f.rec); got != 0 {
			t.Fatalf("a canceled pass advanced b's streak to the threshold: %d event(s)", got)
		}
		now = now.Add(31 * time.Second)
		f.passFromHead(now)
		got := starvedEvents(t, f.rec)["b"]
		if len(got) != 1 || got[0].Consecutive != 6 {
			t.Fatalf("b order.starved after the next completed pass = %+v, want one event at consecutive 6", got)
		}
	})

	t.Run("a stable rotation never reports starvation", func(t *testing.T) {
		f := newStarvationFixture(t, cursorOrders("a", "b", "c", "d", "e"), 1)
		now := time.Now().UTC()
		for pass := 1; pass <= 30; pass++ {
			f.pass(now)
			now = now.Add(31 * time.Second)
		}
		if got := starvedEvents(t, f.rec); len(got) != 0 {
			t.Fatalf("a progressing rotation reported starvation: %+v", got)
		}
	})

	t.Run("an evaluated condition order is not starved", func(t *testing.T) {
		aa := []orders.Order{cursorOrder("a", ""), conditionBudgetOrder("exit 1"), cursorOrder("c", "")}
		f := newStarvationFixture(t, aa, 1)
		now := time.Now().UTC()
		for pass := 1; pass <= 6; pass++ {
			f.passFromHead(now)
			now = now.Add(31 * time.Second)
		}
		got := starvedEvents(t, f.rec)
		if _, ok := got[aa[1].ScopedName()]; ok {
			t.Fatalf("condition order %s, whose check ran every pass, was reported starved", aa[1].ScopedName())
		}
		if len(got["c"]) != 1 {
			t.Fatalf("c order.starved = %d, want 1 (control: the fixture does starve its budgeted tail)", len(got["c"]))
		}
	})

	t.Run("an unlimited budget excludes nothing", func(t *testing.T) {
		f := newStarvationFixture(t, cursorOrders("a", "b", "c"), 0)
		now := time.Now().UTC()
		for pass := 1; pass <= 10; pass++ {
			f.passFromHead(now)
			now = now.Add(31 * time.Second)
		}
		if got := starvedEvents(t, f.rec); len(got) != 0 {
			t.Fatalf("an unlimited budget reported starvation: %+v", got)
		}
	})
}

// replaceWith installs a fresh dispatcher over aa through the runtime's
// replacement path, sharing the fixture's store, recorder and stderr.
func (f *starvationFixture) replaceWith(cr *CityRuntime, aa []orders.Order, budget int) {
	f.t.Helper()
	ad := buildOrderDispatcherFromListExec(aa, f.store, nil, successfulExec, f.rec)
	if ad == nil {
		f.t.Fatal("expected non-nil dispatcher")
	}
	m := ad.(*memoryOrderDispatcher)
	m.maxDispatchesPerTick = budget
	m.stderr = f.m.stderr
	f.t.Cleanup(func() { m.dispatchCancel() })
	cr.replaceOrderDispatcher(m)
	f.m = m
}

// TestOrderRotationStarvationCarry pins that a dispatcher replacement keeps the
// budget-exclusion streaks of the orders it still carries — count, anchor,
// alert time and largest rotation bound — and drops those of removed orders.
func TestOrderRotationStarvationCarry(t *testing.T) {
	f := newStarvationFixture(t, cursorOrders("a", "b", "c", "x"), 1)
	cr := &CityRuntime{od: f.m}
	start := time.Now().UTC()
	now := start
	// Ring of 4 at budget 1: bound 4, threshold 8. b, c and x are excluded 5 times.
	for pass := 1; pass <= 5; pass++ {
		f.passFromHead(now)
		now = now.Add(31 * time.Second)
	}

	// Drop x. The ring of 3 has bound 3, but b and c keep the bound 4 they saw.
	f.replaceWith(cr, cursorOrders("a", "b", "c"), 1)
	for pass := 6; pass <= 7; pass++ {
		f.passFromHead(now)
		if got := starvedEvents(t, f.rec); len(got) != 0 {
			t.Fatalf("pass %d: order.starved below the carried threshold 8: %+v", pass, got)
		}
		now = now.Add(31 * time.Second)
	}
	eighth := now
	f.passFromHead(eighth)
	got := starvedEvents(t, f.rec)
	if len(got["b"]) != 1 || len(got["c"]) != 1 {
		t.Fatalf("pass 8: order.starved = %+v, want one each for b and c: the replacement restarted their streaks", got)
	}
	want := starvedPayload{
		OrderName:            "b",
		Consecutive:          8,
		FirstUnreached:       start.Format(time.RFC3339),
		UnreachedForMS:       eighth.Sub(start).Milliseconds(),
		MaxDispatchesPerTick: 1,
		OrderCount:           3,
		RotationPasses:       4,
	}
	if got["b"][0] != want {
		t.Fatalf("carried order.starved payload = %+v, want %+v", got["b"][0], want)
	}
	now = now.Add(31 * time.Second)

	// Restore x. Its old streak was pruned with it, so it starts at zero, and
	// b's carried alert time still bounds its repeat.
	f.replaceWith(cr, cursorOrders("a", "b", "c", "x"), 1)
	for pass := 1; pass <= 7; pass++ {
		f.passFromHead(now)
		if n := len(starvedEvents(t, f.rec)["x"]); n != 0 {
			t.Fatalf("x reported starved %d pass(es) after it returned: its removed streak was retained", pass)
		}
		now = now.Add(31 * time.Second)
	}
	if n := len(starvedEvents(t, f.rec)["b"]); n != 1 {
		t.Fatalf("b order.starved = %d within the hour after a replacement, want 1: the alert time was not carried", n)
	}
	f.passFromHead(now)
	if n := len(starvedEvents(t, f.rec)["x"]); n != 1 {
		t.Fatalf("x order.starved after a full fresh streak = %d, want 1", n)
	}
}

// TestOrderRotationStarvationCarryIsACopy pins that a replacement copies the
// budget-exclusion streaks rather than sharing them: an exclusion recorded by
// the new dispatcher leaves the outgoing dispatcher's streak where it was.
func TestOrderRotationStarvationCarryIsACopy(t *testing.T) {
	f := newStarvationFixture(t, cursorOrders("a", "b", "c"), 1)
	cr := &CityRuntime{od: f.m}
	prev := f.m
	now := time.Now().UTC()
	for pass := 1; pass <= 2; pass++ {
		f.passFromHead(now)
		now = now.Add(31 * time.Second)
	}

	f.replaceWith(cr, cursorOrders("a", "b", "c"), 1)
	f.passFromHead(now)
	if got := budgetExclusionStreak(f.m, "c"); got != 3 {
		t.Fatalf("new dispatcher streak for c = %d, want 3", got)
	}
	if got := budgetExclusionStreak(prev, "c"); got != 2 {
		t.Fatalf("outgoing dispatcher streak for c = %d, want 2: the carried streaks share state", got)
	}
}

// budgetExclusionStreak reads one order's consecutive budget-exclusion count.
func budgetExclusionStreak(m *memoryOrderDispatcher, scoped string) int {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	return m.budgetExclusion[scoped].consecutive
}

// budgetSpentLine returns the one budget-spent diagnostic a pass wrote.
func budgetSpentLine(t *testing.T, stderr string) string {
	t.Helper()
	var found []string
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, "per-tick budget") {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("budget-spent lines = %q, want exactly one; stderr:\n%s", found, stderr)
	}
	return found[0]
}

// TestOrderUnreachedLogResumePoint pins the budget-spent diagnostic: beside
// the bounded sample of unreached orders it names the scoped order the next
// pass resumes at, wrapping round the ring when the budget ran out at its end.
func TestOrderUnreachedLogResumePoint(t *testing.T) {
	t.Run("bounded sample and resume point", func(t *testing.T) {
		names := make([]string, 0, 12)
		for i := 0; i < 12; i++ {
			names = append(names, fmt.Sprintf("o%02d", i))
		}
		f := newStarvationFixture(t, cursorOrders(names...), 2)
		f.passFromHead(time.Now().UTC())
		line := budgetSpentLine(t, f.stderr.String())
		for _, want := range []string{
			"did not reach 10 more order(s) this tick (due-ness not evaluated)",
			"o02, o03, o04, o05, o06, o07, o08, o09, (+2 more)",
		} {
			if !strings.Contains(line, want) {
				t.Fatalf("line %q is missing %q", line, want)
			}
		}
		if strings.Contains(line, "o10") || strings.Contains(line, "o11") {
			t.Fatalf("line %q names orders past the %d-name sample cap", line, maxUnreachedOrderNames)
		}
		if !strings.HasSuffix(line, "; next pass resumes at o02") {
			t.Fatalf("line %q does not name the next resume point o02", line)
		}
	})

	scopedRing := func() []orders.Order {
		return []orders.Order{
			cursorOrder("sweep", ""),
			cursorOrder("sweep", "api"),
			cursorOrder("x", ""),
			cursorOrder("y", ""),
			cursorOrder("z", ""),
		}
	}
	for _, tc := range []struct {
		name   string
		start  int
		resume string
	}{
		{name: "wraps past the end to a rig-scoped order", start: 4, resume: "sweep:rig:api"},
		{name: "spends the ring's end and resumes at its start", start: 3, resume: "sweep"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStarvationFixture(t, scopedRing(), 2)
			f.m.nextDispatchStart = tc.start
			f.pass(time.Now().UTC())
			line := budgetSpentLine(t, f.stderr.String())
			if !strings.HasSuffix(line, "; next pass resumes at "+tc.resume) {
				t.Fatalf("line %q does not name the next resume point %q", line, tc.resume)
			}
		})
	}
}
