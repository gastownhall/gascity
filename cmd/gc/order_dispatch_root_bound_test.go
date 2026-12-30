package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/orders"
)

// These tests pin the bounded order-run root gate: an open root-only wisp used
// to count as in-flight order work forever, so a root left behind by a stalled
// pool or a controller restart held its order's open-work gate shut for good.

func seedRootOnlyOrderWisp(t *testing.T, store beads.Store, order string, createdAt time.Time) beads.Bead {
	t.Helper()
	root, err := store.Create(beads.Bead{
		Title:     "vapor-order-root",
		Type:      "task",
		Labels:    []string{"order-run:" + order},
		Metadata:  map[string]string{"gc.kind": "wisp"},
		CreatedAt: createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestOrderRunRootInFlightBound(t *testing.T) {
	for _, tt := range []struct {
		name string
		a    orders.Order
		want time.Duration
	}{
		{"long cooldown doubles the interval", orders.Order{Trigger: "cooldown", Interval: "1h"}, 2 * time.Hour},
		{"daily cooldown", orders.Order{Trigger: "cooldown", Interval: "24h"}, 48 * time.Hour},
		{"short cooldown uses the floor", orders.Order{Trigger: "cooldown", Interval: "1m"}, orderRunRootInFlightFloor},
		{"cron has no interval", orders.Order{Trigger: "cron", Schedule: "0 9 * * *"}, orderRunRootInFlightFloor},
		{"condition has no interval", orders.Order{Trigger: "condition", Check: "true"}, orderRunRootInFlightFloor},
		{"event has no interval", orders.Order{Trigger: "event", On: "bead.closed"}, orderRunRootInFlightFloor},
		{"unparseable interval uses the floor", orders.Order{Trigger: "cooldown", Interval: "soon"}, orderRunRootInFlightFloor},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := orderRunRootInFlightBound(tt.a); got != tt.want {
				t.Fatalf("orderRunRootInFlightBound = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestOrderRootOnlyWispInFlight(t *testing.T) {
	now := time.Date(2030, 10, 1, 12, 0, 0, 0, time.UTC)
	const bound = 2 * time.Hour
	for _, tt := range []struct {
		name  string
		b     beads.Bead
		bound time.Duration
		want  bool
	}{
		{"age equal to the bound", beads.Bead{Status: "open", CreatedAt: now.Add(-bound)}, bound, false},
		{"one nanosecond inside the bound", beads.Bead{Status: "open", CreatedAt: now.Add(-bound + 1)}, bound, true},
		{"unknown creation time", beads.Bead{Status: "open"}, bound, true},
		{"zero bound", beads.Bead{Status: "open", CreatedAt: now.Add(-30 * 24 * time.Hour)}, 0, true},
		{"negative bound", beads.Bead{Status: "open", CreatedAt: now.Add(-30 * 24 * time.Hour)}, -time.Hour, true},
		{"claimed thirty days ago", beads.Bead{Status: "in_progress", CreatedAt: now.Add(-30 * 24 * time.Hour)}, bound, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := orderRootOnlyWispInFlight(tt.b, now, tt.bound); got != tt.want {
				t.Fatalf("orderRootOnlyWispInFlight = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestHasOpenWorkStrict_StaleRootOnlyWispDoesNotBlock(t *testing.T) {
	now := time.Date(2030, 10, 1, 12, 0, 0, 0, time.UTC)
	store := &createdAtOverrideStore{Store: beads.NewMemStore()}
	seedRootOnlyOrderWisp(t, store, "digest", now.Add(-3*time.Hour))

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", orderRootAbandoned(now, 2*time.Hour))
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if has {
		t.Fatal("an unclaimed root-only wisp older than the bound must not block the order forever")
	}
}

func TestHasOpenWorkStrict_FreshRootOnlyWispBlocks(t *testing.T) {
	now := time.Date(2030, 10, 1, 12, 0, 0, 0, time.UTC)
	store := &createdAtOverrideStore{Store: beads.NewMemStore()}
	seedRootOnlyOrderWisp(t, store, "digest", now.Add(-10*time.Minute))

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", orderRootAbandoned(now, 2*time.Hour))
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if !has {
		t.Fatal("a root-only wisp younger than the bound is still in flight (tr-kds01)")
	}
}

func TestHasOpenWorkStrict_StaleClaimedRootOnlyWispBlocks(t *testing.T) {
	now := time.Date(2030, 10, 1, 12, 0, 0, 0, time.UTC)
	store := &createdAtOverrideStore{Store: beads.NewMemStore()}
	root := seedRootOnlyOrderWisp(t, store, "digest", now.Add(-3*time.Hour))
	if err := store.Update(root.ID, beads.UpdateOpts{Status: stringPtr("in_progress")}); err != nil {
		t.Fatal(err)
	}

	ad := &memoryOrderDispatcher{}
	has, err := ad.hasOpenWorkStrict(store, "digest", orderRootAbandoned(now, 2*time.Hour))
	if err != nil {
		t.Fatalf("hasOpenWorkStrict: %v", err)
	}
	if !has {
		t.Fatal("a claimed (in_progress) root-only wisp is live work and must block re-dispatch at any age")
	}
}

func TestOrderDispatchStaleRootOnlyWispNoLongerBlocks(t *testing.T) {
	now := time.Now()
	store := &createdAtOverrideStore{Store: beads.NewMemStore()}
	seedRootOnlyOrderWisp(t, store, "my-pool-order", now.Add(-2*time.Hour))

	ran := false
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		ran = true
		return nil, nil
	}
	aa := []orders.Order{{
		Name:     "my-pool-order",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "scripts/run.sh",
	}}
	ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), t.TempDir(), now)
	ad.drain(context.Background())

	if !ran {
		t.Fatal("order must dispatch: its only open order-run root is an unclaimed root-only wisp " +
			"two hours old, past the 30m bound for a 1m order")
	}
}

// TestOrderDispatchFreshRootOnlyWispBlocksAndReportsSuppression pins the other
// side of the bound: a root-only wisp younger than the bound still holds the
// gate, and a long enough streak of refusals is reported through the existing
// order.suppressed event (no second channel). Once the root closes, the order
// dispatches and the streak ends.
func TestOrderDispatchFreshRootOnlyWispBlocksAndReportsSuppression(t *testing.T) {
	now := time.Now()
	store := &createdAtOverrideStore{Store: beads.NewMemStore()}
	root := seedRootOnlyOrderWisp(t, store, "my-pool-order", now.Add(-10*time.Minute))

	runs := 0
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		runs++
		return nil, nil
	}
	aa := []orders.Order{{
		Name:     "my-pool-order",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "scripts/run.sh",
	}}
	rec := &memRecorder{}
	m := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, rec).(*memoryOrderDispatcher)
	cityPath := t.TempDir()

	// The root stays inside its 30m bound for every tick below.
	tick := now
	for i := 0; i < orderOpenWorkSuppressionAlertAfter; i++ {
		m.dispatch(context.Background(), cityPath, tick)
		m.drain(context.Background())
		tick = tick.Add(10 * time.Second)
	}

	if runs != 0 {
		t.Fatalf("exec ran %d time(s); a 10-minute-old root-only wisp is still in flight", runs)
	}
	got := rec.suppressedEvents()
	if len(got) != 1 {
		t.Fatalf("order.suppressed events after %d blocked ticks = %d, want 1", orderOpenWorkSuppressionAlertAfter, len(got))
	}
	if got[0].Subject != "my-pool-order" {
		t.Errorf("event subject = %q, want %q", got[0].Subject, "my-pool-order")
	}
	if p := decodeSuppressedPayload(t, got[0]); p.Consecutive != orderOpenWorkSuppressionAlertAfter {
		t.Errorf("payload consecutive = %d, want %d", p.Consecutive, orderOpenWorkSuppressionAlertAfter)
	}

	if err := store.Close(root.ID); err != nil {
		t.Fatal(err)
	}
	m.dispatch(context.Background(), cityPath, tick.Add(time.Minute))
	m.drain(context.Background())
	if runs != 1 {
		t.Fatalf("exec ran %d time(s) after the root closed, want 1", runs)
	}
	m.cacheMu.Lock()
	_, stillSuppressed := m.openWorkSuppression["my-pool-order"]
	m.cacheMu.Unlock()
	if stillSuppressed {
		t.Fatal("suppression streak not cleared after the order dispatched")
	}
}

// rootBoundDispatcher builds a dispatcher for one 1m-cooldown order (30m root
// bound) and returns it with a counter of how often the order fired.
func rootBoundDispatcher(store beads.Store) (orderDispatcher, *int) {
	runs := new(int)
	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		*runs++
		return nil, nil
	}
	aa := []orders.Order{{
		Name:     "my-pool-order",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "scripts/run.sh",
	}}
	return buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil), runs
}

// TestOrderDispatchFreshRootBlocksBesideStaleRoot pins that skipping an
// abandoned root does not end the search: a fresh root for the same order still
// holds the gate.
func TestOrderDispatchFreshRootBlocksBesideStaleRoot(t *testing.T) {
	now := time.Now()
	store := &createdAtOverrideStore{Store: beads.NewMemStore()}
	seedRootOnlyOrderWisp(t, store, "my-pool-order", now.Add(-2*time.Hour))
	seedRootOnlyOrderWisp(t, store, "my-pool-order", now.Add(-10*time.Minute))
	ad, runs := rootBoundDispatcher(store)

	ad.dispatch(context.Background(), t.TempDir(), now)
	ad.drain(context.Background())

	if *runs != 0 {
		t.Fatalf("exec ran %d time(s); a fresh root-only wisp is still in flight beside the stale one", *runs)
	}
}

// TestOrderDispatchFiresOnceRootAgesPastBound pins the transition on one
// dispatcher: no verdict from a blocked tick outlives the root's bound.
func TestOrderDispatchFiresOnceRootAgesPastBound(t *testing.T) {
	now := time.Now()
	store := &createdAtOverrideStore{Store: beads.NewMemStore()}
	seedRootOnlyOrderWisp(t, store, "my-pool-order", now.Add(-10*time.Minute))
	ad, runs := rootBoundDispatcher(store)
	cityPath := t.TempDir()

	ad.dispatch(context.Background(), cityPath, now)
	ad.drain(context.Background())
	if *runs != 0 {
		t.Fatalf("exec ran %d time(s) while the root was 10 minutes old, want 0", *runs)
	}

	ad.dispatch(context.Background(), cityPath, now.Add(21*time.Minute))
	ad.drain(context.Background())
	if *runs != 1 {
		t.Fatalf("exec ran %d time(s) once the root was 31 minutes old, want 1", *runs)
	}
}

// gateIndexErrorStore times out only the batched gate index scan, so the gate
// falls back to the per-order strict label query, which succeeds.
type gateIndexErrorStore struct {
	beads.Store
	indexScans    int
	strictQueries int
}

func (s *gateIndexErrorStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if isGateIndexScan(query) {
		s.indexScans++
		return nil, errors.New("bd query: timed out after 30s")
	}
	if isStrictGateQuery(query) {
		s.strictQueries++
	}
	return s.Store.List(query)
}

// TestOrderDispatchRootBoundAppliesToStrictFallback pins that the bound reaches
// the live fallback the gate uses when its index read fails. The order is
// idempotent and the failure is a timeout because the open-tracking check that
// runs first reads the same index and fails closed on anything else.
func TestOrderDispatchRootBoundAppliesToStrictFallback(t *testing.T) {
	for _, tt := range []struct {
		name string
		age  time.Duration
		want int
	}{
		{"stale root does not block", 2 * time.Hour, 1},
		{"fresh root blocks", 10 * time.Minute, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Now()
			seeded := &createdAtOverrideStore{Store: beads.NewMemStore()}
			seedRootOnlyOrderWisp(t, seeded, "my-pool-order", now.Add(-tt.age))
			store := &gateIndexErrorStore{Store: seeded}
			runs := 0
			fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
				runs++
				return nil, nil
			}
			aa := []orders.Order{{
				Name:       "my-pool-order",
				Trigger:    "cooldown",
				Interval:   "1m",
				Exec:       "scripts/run.sh",
				Idempotent: true,
			}}
			ad := buildOrderDispatcherFromListExec(aa, store, nil, fakeExec, nil)

			ad.dispatch(context.Background(), t.TempDir(), now)
			ad.drain(context.Background())

			if store.indexScans == 0 || store.strictQueries == 0 {
				t.Fatalf("index scans = %d, strict queries = %d; the gate did not take the fallback", store.indexScans, store.strictQueries)
			}
			if runs != tt.want {
				t.Fatalf("exec ran %d time(s), want %d", runs, tt.want)
			}
		})
	}
}
