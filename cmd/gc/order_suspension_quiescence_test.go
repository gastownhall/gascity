package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/orderdispatch"
	"github.com/gastownhall/gascity/internal/orders"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// heldCall blocks every caller of hold until release, and reports the first one
// on entered.
type heldCall struct {
	entered   chan struct{}
	released  chan struct{}
	enterOnce sync.Once
	openOnce  sync.Once
}

func newHeldCall() *heldCall {
	return &heldCall{entered: make(chan struct{}), released: make(chan struct{})}
}

func (h *heldCall) hold() {
	h.enterOnce.Do(func() { close(h.entered) })
	<-h.released
}

func (h *heldCall) release() { h.openOnce.Do(func() { close(h.released) }) }

func (h *heldCall) exec(context.Context, string, string, []string) ([]byte, error) {
	h.hold()
	return nil, nil
}

// heldListStore holds the reads that match, and passes every other one.
type heldListStore struct {
	*beads.MemStore
	matches func(beads.ListQuery) bool
	held    *heldCall
}

func (s *heldListStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if s.matches(query) {
		s.held.hold()
	}
	return s.MemStore.List(query)
}

// createHookStore runs onCreate once, after the first bead created through it:
// between the order pass's first launch and its next one.
type createHookStore struct {
	*beads.MemStore
	once     sync.Once
	onCreate func()
}

func (s *createHookStore) Create(b beads.Bead) (beads.Bead, error) {
	created, err := s.MemStore.Create(b)
	s.once.Do(s.onCreate)
	return created, err
}

func suspendCityForTest(t *testing.T, cityPath string) {
	t.Helper()
	suspended := true
	if err := suspensionstate.SetCitySuspended(fsys.OSFS{}, cityPath, &suspended); err != nil {
		t.Errorf("suspending the city: %v", err)
	}
}

func suspendRigForTest(t *testing.T, cityPath, rig string) {
	t.Helper()
	suspended := true
	if err := suspensionstate.SetRigSuspended(fsys.OSFS{}, cityPath, rig, &suspended); err != nil {
		t.Errorf("suspending rig %s: %v", rig, err)
	}
}

func dueExecOrder(name string) orders.Order {
	return orders.Order{Name: name, Trigger: "cooldown", Interval: "1ns", Exec: "true"}
}

// orderPassDispatcher is a dispatcher over store whose runs call exec.
func orderPassDispatcher(cityPath string, cfg *config.City, store beads.Store, exec ExecRunner, aa ...orders.Order) *memoryOrderDispatcher {
	m := newMemoryOrderDispatcher(nil, aa, cityPath, cfg, events.Discard, io.Discard)
	m.storeFn = func(execStoreTarget) (beads.Store, error) { return store, nil }
	m.execRun = exec
	m.maxDispatchesPerTick = 0
	return m
}

// writeBeadsConfigForEnvFailure completes writeUnregisteredBackendMetadata's
// scope, so building an order's trigger env fails.
func writeBeadsConfigForEnvFailure(t *testing.T, city string) {
	t.Helper()
	const beadsConfig = "issue_prefix: city\ngc.endpoint_origin: managed_city\ngc.endpoint_status: verified\ndolt.auto-start: false\n"
	if err := os.WriteFile(filepath.Join(city, ".beads", "config.yaml"), []byte(beadsConfig), 0o644); err != nil {
		t.Fatal(err)
	}
}

func drainOrderRunsForTest(t *testing.T, m *memoryOrderDispatcher) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !m.drain(ctx) {
		t.Fatal("order runs did not finish")
	}
}

// orderQuiescenceRuntime is quiescenceRuntime with controller state, and with
// every other duty of an order pass already done, so a pass only dispatches.
func orderQuiescenceRuntime(t *testing.T) (*CityRuntime, string) {
	t.Helper()
	cr, _, _, logPath := quiescenceRuntime(t, "")
	cr.cs = &controllerState{beadsQuiescent: new(atomic.Bool), cfg: cr.cfg, cityPath: cr.cityPath}
	now := time.Now()
	cr.wispIndexMigrationApplied = true
	cr.orderSweepWatchdogLast = now
	cr.orderTrackingRetentionWatchdogLast = now
	cr.nudgeMailSweepWatchdogLast = now
	return cr, logPath
}

// suspendAndAssertOrderWorkHoldsRetirement suspends the city while held has
// order work blocked, and requires the city's pair to stay up until it is
// released and finished has returned.
func suspendAndAssertOrderWorkHoldsRetirement(t *testing.T, cr *CityRuntime, logPath, work string, held *heldCall, finished func()) {
	t.Helper()
	suspendCityForTest(t, cr.cityPath)
	assertQuiescentReaderNotRetired(t, cr, logPath, work)
	held.release()
	finished()
	awaitCond(t, func() bool { return !cr.cs.storeWorkInFlight() }, "the order work being counted out")
	assertQuiescentReaderRetired(t, cr, logPath)
}

func TestSuspendedCityRetiresOnlyAfterItsOrderRunsReturn(t *testing.T) {
	// Every controller-built dispatcher reaches a pass through cr.od: set at
	// startup, installed by replaceOrderDispatcher on a reload or a rescan.
	installs := map[string]func(*CityRuntime, *memoryOrderDispatcher){
		"built at startup":            func(cr *CityRuntime, m *memoryOrderDispatcher) { cr.od = m },
		"installed by reload, rescan": func(cr *CityRuntime, m *memoryOrderDispatcher) { cr.replaceOrderDispatcher(m) },
	}
	for name, install := range installs {
		t.Run(name, func(t *testing.T) {
			cr, logPath := orderQuiescenceRuntime(t)
			held := newHeldCall()
			m := orderPassDispatcher(cr.cityPath, cr.cfg, beads.NewMemStore(), held.exec, dueExecOrder("probe"))
			install(cr, m)
			t.Cleanup(func() {
				held.release()
				drainOrderRunsForTest(t, m)
			})

			cr.dispatchOrders(context.Background(), cr.cityPath)
			awaitClose(t, held.entered, "the order run starting")

			suspendAndAssertOrderWorkHoldsRetirement(t, cr, logPath, "an order run was still in flight", held,
				func() { drainOrderRunsForTest(t, m) })
		})
	}
}

func TestSuspendedCityRetiresOnlyAfterAWebhookOrderRunReturns(t *testing.T) {
	cr, logPath := orderQuiescenceRuntime(t)
	held := newHeldCall()
	store := beads.NewMemStore()
	m := controllerWebhookDispatcher{cs: cr.cs}.dispatcher()
	m.storeFn = func(execStoreTarget) (beads.Store, error) { return store, nil }
	m.execRun = held.exec
	t.Cleanup(func() {
		held.release()
		drainOrderRunsForTest(t, m)
	})

	order := orders.Order{Name: "hook", Trigger: "webhook", Exec: "true"}
	if _, err := m.Dispatch(context.Background(), orderdispatch.DispatchRequest{Order: order}); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	awaitClose(t, held.entered, "the webhook order run starting")

	suspendAndAssertOrderWorkHoldsRetirement(t, cr, logPath, "a webhook order run was still in flight", held,
		func() { drainOrderRunsForTest(t, m) })
}

func TestSuspendedCityRetiresOnlyAfterAnOrderPassReturns(t *testing.T) {
	cr, logPath := orderQuiescenceRuntime(t)
	held := newHeldCall()
	store := beads.NewMemStore()
	m := orderPassDispatcher(cr.cityPath, cr.cfg, store, successfulExec, dueExecOrder("probe"))
	// Opening the store is the pass's own work: neither a run nor a gate read.
	m.storeFn = func(execStoreTarget) (beads.Store, error) {
		held.hold()
		return store, nil
	}
	cr.od = m
	passDone := make(chan struct{})
	go func() {
		defer close(passDone)
		cr.dispatchOrders(context.Background(), cr.cityPath)
	}()
	t.Cleanup(func() {
		held.release()
		awaitClose(t, passDone, "order pass cleanup")
		drainOrderRunsForTest(t, m)
	})
	awaitClose(t, held.entered, "the order pass opening its store")

	suspendAndAssertOrderWorkHoldsRetirement(t, cr, logPath, "an order pass was still in progress", held,
		func() { awaitClose(t, passDone, "the order pass finishing") })
}

func TestSuspendedCityRetiresOnlyAfterAGateReadThatOutlivedItsPassReturns(t *testing.T) {
	gates := []struct {
		name    string
		matches func(beads.ListQuery) bool
		seed    []beads.Bead
	}{
		{
			// The pass's first read of the store: the tracking index.
			name:    "open-tracking gate",
			matches: func(q beads.ListQuery) bool { return q.AllowScan && q.Label == "" && q.Metadata == nil },
		},
		{
			// The index is already loaded; the second gate walks the open wisp.
			name:    "open-work gate",
			matches: func(q beads.ListQuery) bool { return q.Metadata[beadmeta.RootBeadIDMetadataKey] != "" },
			seed:    []beads.Bead{{Title: "wisp", Type: "molecule", Labels: []string{"order-run:probe"}}},
		},
	}
	for _, gate := range gates {
		t.Run(gate.name, func(t *testing.T) {
			prevTimeout := orderGateTimeout
			orderGateTimeout = 20 * time.Millisecond
			t.Cleanup(func() { orderGateTimeout = prevTimeout })

			cr, logPath := orderQuiescenceRuntime(t)
			held := newHeldCall()
			mem := beads.NewMemStore()
			for _, b := range gate.seed {
				if _, err := mem.Create(b); err != nil {
					t.Fatal(err)
				}
			}
			store := &heldListStore{MemStore: mem, matches: gate.matches, held: held}
			m := orderPassDispatcher(cr.cityPath, cr.cfg, store, successfulExec, dueExecOrder("probe"))
			cr.od = m
			// The reader is left running by its caller; join it through the count.
			t.Cleanup(func() {
				held.release()
				awaitCond(t, func() bool { return !cr.cs.storeWorkInFlight() }, "gate read cleanup")
			})

			cr.dispatchOrders(context.Background(), cr.cityPath)
			awaitClose(t, held.entered, "the gate read starting")
			drainOrderRunsForTest(t, m)

			suspendAndAssertOrderWorkHoldsRetirement(t, cr, logPath, "a gate read was still running", held, func() {})
		})
	}
}

func TestOrderPassLaunchesNothingAfterTheCityIsSuspended(t *testing.T) {
	city := t.TempDir()
	t.Setenv("GC_SUSPENDED", "")
	t.Setenv("GC_BEADS", "file")
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	store := &createHookStore{MemStore: beads.NewMemStore(), onCreate: func() { suspendCityForTest(t, city) }}
	m := orderPassDispatcher(city, cfg, store, successfulExec, dueExecOrder("first"), dueExecOrder("second"))

	m.dispatch(context.Background(), city, time.Now())
	drainOrderRunsForTest(t, m)

	if got := countOrderTrackingRuns(t, store.MemStore); got != 1 {
		t.Fatalf("tracking runs = %d, want only the one launched before the suspension", got)
	}
}

func TestOrderPassRecordsNoEnvFailureAfterTheCityIsSuspended(t *testing.T) {
	city := t.TempDir()
	t.Setenv("GC_SUSPENDED", "")
	t.Setenv("GC_BEADS", "bd")
	writeUnregisteredBackendMetadata(t, city)
	writeBeadsConfigForEnvFailure(t, city)
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	store := &createHookStore{MemStore: beads.NewMemStore(), onCreate: func() { suspendCityForTest(t, city) }}
	first := orders.Order{Name: "first", Trigger: "condition", Check: "true", Exec: "true"}
	second := orders.Order{Name: "second", Trigger: "condition", Check: "true", Exec: "true"}
	m := orderPassDispatcher(city, cfg, store, successfulExec, first, second)
	var rec memRecorder
	m.rec = &rec

	m.dispatch(context.Background(), city, time.Now())
	drainOrderRunsForTest(t, m)

	if got := countOrderTrackingRuns(t, store.MemStore); got != 1 {
		t.Fatalf("tracking runs = %d, want only the one written before the suspension", got)
	}
	if got := countRecordedOrderFailedEvents(t, &rec); got != 1 {
		t.Fatalf("order.failed events = %d, want 1", got)
	}
}

func TestOrderPassSkipsOrdersOfARigSuspendedDuringThePass(t *testing.T) {
	for name, pool := range map[string]string{
		"rig-scoped":                      "",
		"rig-scoped, pool in another rig": "active/polecat",
	} {
		t.Run(name, func(t *testing.T) {
			city := t.TempDir()
			t.Setenv("GC_SUSPENDED", "")
			t.Setenv("GC_BEADS", "file")
			cfg := &config.City{
				Workspace: config.Workspace{Name: "test-city"},
				Rigs: []config.Rig{
					{Name: "frozen", Path: filepath.Join(city, "frozen")},
					{Name: "active", Path: filepath.Join(city, "active")},
				},
			}
			store := &createHookStore{MemStore: beads.NewMemStore(), onCreate: func() { suspendRigForTest(t, city, "frozen") }}
			rigOrder := dueExecOrder("rig-probe")
			rigOrder.Rig, rigOrder.Pool = "frozen", pool
			m := orderPassDispatcher(city, cfg, store, successfulExec, dueExecOrder("city-probe"), rigOrder)

			m.dispatch(context.Background(), city, time.Now())
			drainOrderRunsForTest(t, m)

			if got := countOrderTrackingRuns(t, store.MemStore); got != 1 {
				t.Fatalf("tracking runs = %d, want only the city order's", got)
			}
		})
	}
}

func TestOrderPassNeverOpensAStoreForASuspendedRigsCrossRigPoolOrder(t *testing.T) {
	city := t.TempDir()
	t.Setenv("GC_SUSPENDED", "")
	t.Setenv("GC_BEADS", "file")
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs: []config.Rig{
			{Name: "frozen", Path: filepath.Join(city, "frozen"), SuspendedOnStart: true},
			{Name: "active", Path: filepath.Join(city, "active")},
		},
	}
	store := beads.NewMemStore()
	order := dueExecOrder("rig-probe")
	order.Rig, order.Pool = "frozen", "active/polecat"
	m := orderPassDispatcher(city, cfg, store, successfulExec, order)
	var opened []string
	m.storeFn = func(target execStoreTarget) (beads.Store, error) {
		opened = append(opened, target.ScopeRoot)
		return store, nil
	}

	m.dispatch(context.Background(), city, time.Now())
	drainOrderRunsForTest(t, m)

	if got := countOrderTrackingRuns(t, store); got != 0 {
		t.Fatalf("tracking runs = %d, want none for a suspended rig's order", got)
	}
	if len(opened) != 0 {
		t.Fatalf("stores opened = %v, want none", opened)
	}
}
