package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

// wispCapTestDispatcher builds a dispatcher over store with
// daemon.max_concurrent_wisps set to limit (nil leaves it unset) and returns
// it with the buffer its log lines go to.
func wispCapTestDispatcher(t *testing.T, aa []orders.Order, store beads.Store, limit *int) (*memoryOrderDispatcher, *bytes.Buffer) {
	t.Helper()
	ad := buildOrderDispatcherFromListExec(aa, store, nil, func(context.Context, string, string, []string) ([]byte, error) {
		return []byte("ok\n"), nil
	}, nil)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}
	m := ad.(*memoryOrderDispatcher)
	m.cfg.Daemon.MaxConcurrentWisps = limit
	var logs bytes.Buffer
	m.stderr = lockedStderr(&logs)
	return m, &logs
}

func wispCapFormulaOrder(name, formulaName string) orders.Order {
	return orders.Order{
		Name:         name,
		Trigger:      "cooldown",
		Interval:     "1m",
		Formula:      formulaName,
		FormulaLayer: sharedTestFormulaDir,
	}
}

func seedLiveRootOnlyWisp(t *testing.T, store beads.Store) {
	t.Helper()
	if _, err := store.Create(beads.Bead{
		Title:    "live wisp",
		Type:     "task",
		Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWisp},
	}); err != nil {
		t.Fatalf("seeding live wisp: %v", err)
	}
}

func runWispCapTick(m *memoryOrderDispatcher, cityPath string, now time.Time) {
	m.dispatch(context.Background(), cityPath, now)
	m.drain(context.Background())
}

func TestOrderDispatchWispCapDefersFormulaOrderAtCap(t *testing.T) {
	store := beads.NewMemStore()
	seedLiveRootOnlyWisp(t, store)
	seedLiveRootOnlyWisp(t, store)

	aa := []orders.Order{
		wispCapFormulaOrder("formula-order", "test-formula"),
		{Name: "exec-order", Trigger: "cooldown", Interval: "1m", Exec: "true"},
	}
	m, logs := wispCapTestDispatcher(t, aa, store, intPtr(2))

	runWispCapTick(m, t.TempDir(), time.Now())

	if got := trackingBeads(t, store, "order-run:formula-order"); len(got) != 0 {
		t.Fatalf("formula order fired at the wisp cap: %d bead(s) carry its run label", len(got))
	}
	if got := trackingBeads(t, store, "order-run:exec-order"); len(got) == 0 {
		t.Fatal("exec order pours no wisp and must not be held back by the wisp cap")
	}
	if !strings.Contains(logs.String(), "daemon.max_concurrent_wisps 2 reached (2 live)") ||
		!strings.Contains(logs.String(), "formula-order") {
		t.Fatalf("deferral log missing or incomplete: %q", logs.String())
	}
}

func TestOrderDispatchWispCapAdmitsBelowCap(t *testing.T) {
	store := beads.NewMemStore()
	seedLiveRootOnlyWisp(t, store)

	m, _ := wispCapTestDispatcher(t, []orders.Order{wispCapFormulaOrder("formula-order", "test-formula")}, store, intPtr(2))

	runWispCapTick(m, t.TempDir(), time.Now())

	workBeadByOrderLabel(t, store, "order-run:formula-order")
}

func TestOrderDispatchWispCapUnsetIsUnlimited(t *testing.T) {
	store := beads.NewMemStore()
	for i := 0; i < 3; i++ {
		seedLiveRootOnlyWisp(t, store)
	}

	m, _ := wispCapTestDispatcher(t, []orders.Order{wispCapFormulaOrder("formula-order", "test-formula")}, store, nil)

	runWispCapTick(m, t.TempDir(), time.Now())

	workBeadByOrderLabel(t, store, "order-run:formula-order")
}

// A burst of due formula orders in one pass must not overshoot the cap: the
// wisps they pour are created on dispatch goroutines the pass never waits for,
// so the pass counts its own launches.
func TestOrderDispatchWispCapCountsLaunchesWithinAPass(t *testing.T) {
	store := beads.NewMemStore()
	aa := []orders.Order{
		wispCapFormulaOrder("first", "test-formula"),
		wispCapFormulaOrder("second", "mol-digest"),
		wispCapFormulaOrder("third", "mol-cleanup"),
	}
	m, _ := wispCapTestDispatcher(t, aa, store, intPtr(1))
	m.maxDispatchesPerTick = 0

	cityPath := t.TempDir()
	runWispCapTick(m, cityPath, time.Now())

	fired := 0
	for _, name := range []string{"first", "second", "third"} {
		if len(trackingBeads(t, store, "order-run:"+name)) > 0 {
			fired++
		}
	}
	if fired != 1 {
		t.Fatalf("formula orders fired in one pass under max_concurrent_wisps=1 = %d, want 1", fired)
	}

	// The wisp the pass poured is live now (its step is open), so the next
	// pass holds the other two back.
	runWispCapTick(m, cityPath, time.Now().Add(time.Second))
	fired = 0
	for _, name := range []string{"first", "second", "third"} {
		if len(trackingBeads(t, store, "order-run:"+name)) > 0 {
			fired++
		}
	}
	if fired != 1 {
		t.Fatalf("formula orders fired after a second pass with one live wisp = %d, want 1", fired)
	}
}

// A molecule root whose steps have all closed is orphan state the wisp GC
// closes, not a running wisp: it must not hold a slot.
func TestOrderDispatchWispCapIgnoresMoleculeRootWithoutOpenWork(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Title: "orphan molecule", Type: "molecule"})
	if err != nil {
		t.Fatal(err)
	}
	step, err := store.Create(beads.Bead{Title: "done step", Type: "task", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(step.ID); err != nil {
		t.Fatal(err)
	}

	m, _ := wispCapTestDispatcher(t, []orders.Order{wispCapFormulaOrder("formula-order", "test-formula")}, store, intPtr(1))

	runWispCapTick(m, t.TempDir(), time.Now())

	workBeadByOrderLabel(t, store, "order-run:formula-order")
}

// A deferred formula order spends none of orders.max_dispatches_per_tick, so
// the budget goes to an order that can fire on the same pass.
func TestOrderDispatchWispCapDeferralSpendsNoDispatchBudget(t *testing.T) {
	store := beads.NewMemStore()
	seedLiveRootOnlyWisp(t, store)

	aa := []orders.Order{
		wispCapFormulaOrder("formula-order", "test-formula"),
		{Name: "exec-order", Trigger: "cooldown", Interval: "1m", Exec: "true"},
	}
	m, _ := wispCapTestDispatcher(t, aa, store, intPtr(1))
	m.maxDispatchesPerTick = 1

	runWispCapTick(m, t.TempDir(), time.Now())

	if got := trackingBeads(t, store, "order-run:formula-order"); len(got) != 0 {
		t.Fatalf("formula order fired at the wisp cap: %d bead(s)", len(got))
	}
	if got := trackingBeads(t, store, "order-run:exec-order"); len(got) == 0 {
		t.Fatal("exec order did not fire: the deferred formula order spent the per-pass budget")
	}
}

// wispListFailStore fails the wisp-root enumeration and nothing else.
type wispListFailStore struct {
	beads.Store
}

func (s wispListFailStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if q.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWisp {
		return nil, errors.New("wisp list unavailable")
	}
	return s.Store.List(q)
}

// A cap that cannot be checked is not exceeded: the pass defers its formula
// orders and says why.
func TestOrderDispatchWispCapCountErrorDefersAndLogs(t *testing.T) {
	store := wispListFailStore{Store: beads.NewMemStore()}

	m, logs := wispCapTestDispatcher(t, []orders.Order{wispCapFormulaOrder("formula-order", "test-formula")}, store, intPtr(5))

	runWispCapTick(m, t.TempDir(), time.Now())

	if got := trackingBeads(t, store, "order-run:formula-order"); len(got) != 0 {
		t.Fatalf("formula order fired although the live wisp count failed: %d bead(s)", len(got))
	}
	if !strings.Contains(logs.String(), "wisp list unavailable") {
		t.Fatalf("count failure not logged: %q", logs.String())
	}
}

// blockOnFiredRecorder blocks every order.fired event until release is closed.
// dispatchOne records that event before it pours, so a blocked dispatch is one
// whose wisp is not in any store yet.
type blockOnFiredRecorder struct {
	release <-chan struct{}
}

func (r blockOnFiredRecorder) Record(e events.Event) {
	if e.Type == events.OrderFired {
		<-r.release
	}
}

// A pour still in flight when the next pass starts holds a slot, although no
// store holds its wisp yet.
func TestOrderDispatchWispCapCountsPoursStillInFlight(t *testing.T) {
	store := beads.NewMemStore()
	aa := []orders.Order{
		wispCapFormulaOrder("first", "test-formula"),
		wispCapFormulaOrder("second", "mol-digest"),
	}
	m, _ := wispCapTestDispatcher(t, aa, store, intPtr(1))
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	m.rec = blockOnFiredRecorder{release: release}

	cityPath := t.TempDir()
	now := time.Now()
	m.dispatch(context.Background(), cityPath, now)
	m.dispatch(context.Background(), cityPath, now.Add(time.Second))

	fired := 0
	for _, name := range []string{"first", "second"} {
		if len(trackingBeads(t, store, "order-run:"+name)) > 0 {
			fired++
		}
	}
	if fired != 1 {
		t.Fatalf("formula orders fired while a pour was in flight under max_concurrent_wisps=1 = %d, want 1", fired)
	}

	unblock()
	m.drain(context.Background())
}

// A pour that fails leaves no wisp, so it must give its slot back.
func TestOrderDispatchWispCapReleasesSlotWhenPourFails(t *testing.T) {
	store := beads.NewMemStore()
	aa := []orders.Order{
		wispCapFormulaOrder("broken", "no-such-formula"),
		wispCapFormulaOrder("healthy", "test-formula"),
	}
	m, _ := wispCapTestDispatcher(t, aa, store, intPtr(1))

	cityPath := t.TempDir()
	now := time.Now()
	runWispCapTick(m, cityPath, now)
	if got := trackingBeads(t, store, "order-run:broken"); len(got) == 0 {
		t.Fatal("first order did not launch")
	}
	if got := trackingBeads(t, store, "order-run:healthy"); len(got) != 0 {
		t.Fatalf("second order fired in the pass that filled the cap: %d bead(s)", len(got))
	}

	runWispCapTick(m, cityPath, now.Add(time.Second))
	workBeadByOrderLabel(t, store, "order-run:healthy")
}

// On a single-store city every scope store is its own graph store, so the count
// adds the city's wisps and each rig's.
func TestOrderDispatchWispCapCountsCityAndRigStores(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
		fires bool
	}{
		{"at cap", 2, false},
		{"below cap", 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityStore, rigStore := beads.NewMemStore(), beads.NewMemStore()
			seedLiveRootOnlyWisp(t, cityStore)
			seedLiveRootOnlyWisp(t, rigStore)

			m, logs := wispCapTestDispatcher(t, []orders.Order{wispCapFormulaOrder("formula-order", "test-formula")}, cityStore, intPtr(tc.limit))
			m.cfg.Rigs = append(m.cfg.Rigs, config.Rig{Name: "rig-a", Path: t.TempDir()})
			m.storeFn = func(target execStoreTarget) (beads.Store, error) {
				if target.RigName == "rig-a" {
					return rigStore, nil
				}
				return cityStore, nil
			}

			runWispCapTick(m, t.TempDir(), time.Now())

			if fired := len(trackingBeads(t, cityStore, "order-run:formula-order")) > 0; fired != tc.fires {
				t.Fatalf("formula order fired = %v with one live wisp per store under max_concurrent_wisps=%d, want %v; log: %q", fired, tc.limit, tc.fires, logs.String())
			}
		})
	}
}

// On a split city every scope resolves to the one graph binding, so its wisps
// are counted once, not once per scope.
func TestOrderDispatchWispCapCountsSplitBindingOnce(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
		fires bool
	}{
		{"at cap", 1, false},
		{"below cap", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workStore, binding := beads.NewMemStore(), beads.NewMemStore()
			workStore.IDPrefix = "mc"
			binding.IDPrefix = "gcg"
			seedLiveRootOnlyWisp(t, binding)

			cityPath := t.TempDir()
			cfg := &config.City{
				Workspace: config.Workspace{Name: "test-city"},
				Daemon:    config.DaemonConfig{MaxConcurrentWisps: intPtr(tc.limit)},
				Rigs:      []config.Rig{{Name: "rig-a", Path: t.TempDir()}},
			}
			m := newSplitOrderDispatcher(t, cityPath, cfg, []orders.Order{wispCapFormulaOrder("formula-order", "test-formula")}, workStore, binding, events.Discard)

			runWispCapTick(m, cityPath, time.Now())

			// The tracking bead is born in the binding; a v1 poured molecule
			// lands in the work store, so the binding is where a fire shows.
			if fired := len(trackingBeads(t, binding, "order-run:formula-order")) > 0; fired != tc.fires {
				t.Fatalf("formula order fired = %v with one live wisp in the binding under max_concurrent_wisps=%d, want %v", fired, tc.limit, tc.fires)
			}
		})
	}
}
