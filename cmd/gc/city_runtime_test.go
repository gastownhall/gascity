package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/executionevent"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/orders"
	"github.com/gastownhall/gascity/internal/resilience"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionauto "github.com/gastownhall/gascity/internal/runtime/auto"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/testutil"
)

type sweepLivenessProvider struct {
	*runtime.Fake
	running map[string]bool
}

func (p *sweepLivenessProvider) IsRunning(string) bool {
	return false
}

func (p *sweepLivenessProvider) ObserveLiveness(name string, _ []string) runtime.Liveness {
	return runtime.Liveness{Running: p.running[name]}
}

type sweepIsRunningFalseNegativeProvider struct {
	*runtime.Fake
}

func (p *sweepIsRunningFalseNegativeProvider) IsRunning(name string) bool {
	_ = p.Fake.IsRunning(name)
	return false
}

type sweepUnavailableLivenessProvider struct {
	*runtime.Fake
}

func (p *sweepUnavailableLivenessProvider) ObserveLivenessWithError(name string, processNames []string) (runtime.Liveness, error) {
	return runtime.ObserveLiveness(p.Fake, name, processNames), fmt.Errorf("pool sweep: %w", runtime.ErrRuntimeUnavailable)
}

func TestSweepUndesiredPoolSessionBeads_KeepsRunningSessionsOpen(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker-bd-123", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		sp,
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("running pool bead was closed: %+v", got)
	}
}

func TestSweepUndesiredPoolSessionBeads_DefersWhenLivenessUnavailable(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-unavailable",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		newSessionBeadSnapshot([]beads.Bead{bead}),
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		&sweepUnavailableLivenessProvider{Fake: runtime.NewFake()},
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 while runtime liveness is unavailable", closed)
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("pool bead was closed despite runtime uncertainty: %+v", got)
	}
}

// wispBlockingStore blocks every read of the wisp tier until unblocked,
// signaling each attempt on hit. The undesired-pool-session sweep's guard
// reads the tick's SeatWork, whose read lists both tiers (TierBoth); the
// other boot-path reads use TierIssues, so blocking the wisp tier proves the
// boot tick does NOT wait on the sweep while the steady-state tick does.
type wispBlockingStore struct {
	beads.Store
	block <-chan struct{}
	hit   chan struct{}
}

func (w *wispBlockingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if q.TierMode == beads.TierWisps || q.TierMode == beads.TierBoth {
		select {
		case w.hit <- struct{}{}:
		default:
		}
		<-w.block
	}
	return w.Store.List(q)
}

// TestCityRuntimeBeadReconcileTick_BootDoesNotBlockOnWispSweep verifies the
// gastownhall/gascity#3288 boot-hang fix: the boot reconcile pass must NOT run
// the undesired-pool-session sweep, whose synchronous wisp-tier read fan-out
// (serialized over candidate × store × status × identifier) can exceed the
// startup watchdog on a heavy-session city. With a store that blocks on every
// wisp-tier read, the boot tick must still return promptly (sweep deferred),
// while the first steady-state tick must reach the wisp read (sweep runs).
func TestCityRuntimeBeadReconcileTick_BootDoesNotBlockOnWispSweep(t *testing.T) {
	base := beads.NewMemStore()
	bead, err := base.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-wispblock",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	block := make(chan struct{})
	var unblockOnce sync.Once
	unblock := func() { unblockOnce.Do(func() { close(block) }) }
	t.Cleanup(unblock) // free any goroutine parked on a wisp read
	store := &wispBlockingStore{Store: base, block: block, hit: make(chan struct{}, 8)}

	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "maintainer-city",
		cfg:                 &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		sp:                  runtime.NewFake(), // session NOT running + absent from desiredState => sweepable
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}
	snap := func() *sessionBeadSnapshot { return newSessionBeadSnapshot([]beads.Bead{bead}) }
	result := func() DesiredStateResult { return DesiredStateResult{State: map[string]TemplateParams{}} }

	// Boot tick must NOT block on the wisp-tier sweep read.
	bootDone := make(chan struct{})
	go func() {
		cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), result(), snap(), nil, true)
		close(bootDone)
	}()
	select {
	case <-bootDone:
	case <-store.hit:
		t.Fatal("#3288: boot reconcile attempted a wisp-tier read; the undesired-pool sweep was NOT deferred")
	case <-time.After(10 * time.Second):
		t.Fatal("#3288: boot reconcile blocked (~watchdog); the undesired-pool sweep was NOT deferred")
	}

	// Steady-state tick MUST reach the wisp-tier sweep read.
	go cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), result(), snap(), nil, false)
	select {
	case <-store.hit:
		// good: the steady-state tick ran the sweep and reached the wisp read.
	case <-time.After(10 * time.Second):
		t.Fatal("steady-state reconcile did not reach the wisp-tier sweep read; sweep did not run")
	}
	unblock()
}

func TestPoolSweepWouldDrain(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	snap := newSessionBeadSnapshot([]beads.Bead{bead})
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}

	if !poolSweepWouldDrain(snap, map[string]TemplateParams{}, cfg) {
		t.Fatalf("want drainPending=true: an open pool session is absent from desiredState (sweep would close it)")
	}
	if poolSweepWouldDrain(snap, map[string]TemplateParams{"worker-bd-123": {}}, cfg) {
		t.Fatalf("want drainPending=false: the session is in desiredState")
	}
	if poolSweepWouldDrain(newSessionBeadSnapshot(nil), map[string]TemplateParams{}, cfg) {
		t.Fatalf("want drainPending=false: no open sessions")
	}
	if poolSweepWouldDrain(nil, nil, cfg) || poolSweepWouldDrain(snap, nil, nil) {
		t.Fatalf("nil snapshot/cfg must be safe (no drain)")
	}
}

// Kills a sweep that reads the wall clock: a pending create the injected
// clock still leases, a creating row it does not yet call stale, and a
// just-started row it still protects are spared, and the close stamps the
// injected clock's time.
func TestSweepUndesiredPoolSessionBeads_StampsItsClock(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)}
	row := func(name string, meta ...string) beads.Bead {
		m := map[string]string{"session_name": name, "template": "worker", "agent_name": "worker", "pool_slot": "1", poolManagedMetadataKey: boolMetadata(true), "state": "asleep"}
		for i := 0; i+1 < len(meta); i += 2 {
			m[meta[i]] = meta[i+1]
		}
		b, err := store.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel, "agent:worker"}, Metadata: m})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		return b
	}
	bead := row("worker-swept")
	justNow := clk.Now().Add(-time.Second).Format(time.RFC3339)
	leased := row("worker-leased", "pending_create_claim", "true", "pending_create_started_at", justNow)
	creating := row("worker-creating", "state", "creating", "pending_create_started_at", justNow)
	started := row("worker-started", "state", "active", "state_reason", "creation_complete", "creation_complete_at", justNow)
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}
	if closed := sweepUndesiredPoolSessionBeads(beads.SessionStore{Store: store}, testSeatWork("", cfg, store, nil), newSessionBeadSnapshot([]beads.Bead{bead, leased, creating, started}), nil, cfg, runtime.NewFake(), false, clk); closed != 1 {
		t.Fatalf("closed = %d, want 1 (the leased, creating and just-started rows spared)", closed)
	}
	if got, _ := store.Get(bead.ID); got.Metadata["closed_at"] != "2020-01-02T03:04:05Z" {
		t.Fatalf("closed_at = %q, want the injected clock's 2020-01-02T03:04:05Z", got.Metadata["closed_at"])
	}
}

func TestSweepUndesiredPoolSessionBeads_UsesProcessNameFallback(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-process-alive",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})
	sp := &sweepIsRunningFalseNegativeProvider{Fake: runtime.NewFake()}
	if err := sp.Start(context.Background(), "worker-bd-process-alive", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{
			Name:              "worker",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(2),
			ProcessNames:      []string{"agent-cli"},
		}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{
			Name:              "worker",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(2),
			ProcessNames:      []string{"agent-cli"},
		}}},
		sp,
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 when process-name liveness recovers IsRunning false negative", closed)
	}
	if got := sp.CountCalls("ProcessAlive", "worker-bd-process-alive"); got == 0 {
		t.Fatal("ProcessAlive was not checked with configured process-name hints")
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("process-alive pool bead was closed: %+v", got)
	}
}

func TestSweepUndesiredPoolSessionBeads_RunningProbeAvoidsFullObservation(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-running",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker-bd-running", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	sp.SetAttached("worker-bd-running", true)
	sp.SetActivity("worker-bd-running", time.Now())

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		sp,
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	if got := sp.CountCalls("IsAttached", "worker-bd-running") + sp.CountCalls("IsAttachedWithError", "worker-bd-running"); got != 0 {
		t.Fatalf("IsAttached/IsAttachedWithError calls = %d, want 0; sweep only needs running state", got)
	}
	if got := sp.CountCalls("GetLastActivity", "worker-bd-running"); got != 0 {
		t.Fatalf("GetLastActivity calls = %d, want 0; sweep only needs running state", got)
	}
}

func TestSweepUndesiredPoolSessionBeads_UsesRuntimeLivenessObservation(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-observed",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		newSessionBeadSnapshot([]beads.Bead{bead}),
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		&sweepLivenessProvider{Fake: runtime.NewFake(), running: map[string]bool{"worker-bd-observed": true}},
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 when runtime liveness reports the pool session as running", closed)
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("liveness-observed running pool bead was closed: %+v", got)
	}
}

func TestPoolSessionBeadRuntimeRunningUsesRuntimeNotFoundSentinel(t *testing.T) {
	if running, err := poolSessionBeadRuntimeRunning(beads.Bead{}, nil, nil); running || !errors.Is(err, runtime.ErrSessionNotFound) {
		t.Fatalf("nil provider: running=%v err=%v, want false + runtime.ErrSessionNotFound", running, err)
	}
	if running, err := poolSessionBeadRuntimeRunning(beads.Bead{Metadata: map[string]string{}}, runtime.NewFake(), nil); running || !errors.Is(err, runtime.ErrSessionNotFound) {
		t.Fatalf("missing session name: running=%v err=%v, want false + runtime.ErrSessionNotFound", running, err)
	}
}

func TestSweepUndesiredPoolSessionBeads_SkipsProtectedCreateBeforeRuntimeProbe(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":              "worker-bd-fresh-create",
			"template":                  "worker",
			"agent_name":                "worker",
			"pool_slot":                 "1",
			poolManagedMetadataKey:      boolMetadata(true),
			"state":                     "creating",
			"pending_create_started_at": pendingCreateStartedAtNow(time.Now().UTC()),
			"continuation_epoch":        "1",
			"generation":                "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})
	sp := runtime.NewFake()

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		sp,
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	if got := sp.CountCalls("IsRunning", "worker-bd-fresh-create"); got != 0 {
		t.Fatalf("IsRunning calls = %d, want 0; fresh pending create is protected by metadata", got)
	}
}

// stubManagedDoltStoreOpeners replaces the two package-level store openers
// used during newCityRuntime + newControllerState startup with in-memory
// stubs. This prevents tests from spawning real managed dolt servers (~12s
// each). The original openers are restored via t.Cleanup.
//
// Tests that verify the managed-dolt preflight ordering invariant still
// install their own fake managedDoltHealth/Owned/Port hooks to record events;
// this helper only handles the side-effects from sweepStore / city store
// opening which otherwise force a real dolt spawn.
func stubManagedDoltStoreOpeners(t *testing.T) {
	t.Helper()
	prevCityStore := newControllerStateOpenCityStore
	prevSweepStore := newCityRuntimeOpenSweepStore
	newControllerStateOpenCityStore = func(string, gate.Mode, beads.NativeTransportMode) (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{Store: beads.NewMemStore()}, nil
	}
	newCityRuntimeOpenSweepStore = func(string, string) (beads.Store, error) {
		return beads.NewMemStore(), nil
	}
	t.Cleanup(func() {
		newControllerStateOpenCityStore = prevCityStore
		newCityRuntimeOpenSweepStore = prevSweepStore
	})
}

// newTestCityRuntime builds a CityRuntime and registers a cleanup that
// cancels in-flight dispatched orders before invoking shutdown. Do NOT
// add a duplicate t.Cleanup(cr.shutdown) in callers — t.Cleanup is LIFO,
// and a duplicate would consume cr.shutdownOnce before this wrapper's
// cancel runs, reintroducing the .gc/ RemoveAll race.
func newTestCityRuntime(t *testing.T, params CityRuntimeParams) *CityRuntime {
	t.Helper()

	cr, err := newCityRuntime(params)
	if err != nil {
		t.Fatalf("building the city runtime: %v", err)
	}
	t.Cleanup(func() {
		// Tests pass context.Background to cr.tick, so dispatched orders
		// cannot be canceled via tick ctx propagation. Type-assert to the
		// concrete dispatcher (only it spawns subprocess goroutines that
		// need cancellation; test fakes have nothing to interrupt).
		cancelInflight(cr.od)
		for _, od := range cr.retiredOrderDispatchers {
			cancelInflight(od)
		}
		// A reload restarts the config watcher; stop it so its debounce
		// goroutine does not outlive the test.
		cr.stopConfigWatcher()
		cr.shutdown()
	})
	return cr
}

func cancelInflight(od orderDispatcher) {
	if m, ok := od.(*memoryOrderDispatcher); ok {
		m.cancel()
	}
}

func TestFilterReleasedAssignedWorkBeads_PreservesSameIDUnreleasedWork(t *testing.T) {
	assigned := []beads.Bead{
		{ID: "gc-1", Title: "released city work"},
		{ID: "gc-1", Title: "live rig work"},
		{ID: "gc-2", Title: "unrelated work"},
	}

	got := filterReleasedAssignedWorkBeads(assigned, []releasedPoolAssignment{{ID: "gc-1", Index: 0}})

	if len(got) != 2 {
		t.Fatalf("filtered length = %d, want 2: %#v", len(got), got)
	}
	if got[0].Title != "live rig work" || got[1].Title != "unrelated work" {
		t.Fatalf("filtered = %#v, want live same-ID work and unrelated work", got)
	}
}

func TestFilterReleasedAssignedWorkBeads_IgnoresMismatchedReleasedIndex(t *testing.T) {
	assigned := []beads.Bead{
		{ID: "gc-1", Title: "first work"},
		{ID: "gc-2", Title: "second work"},
	}

	got := filterReleasedAssignedWorkBeads(assigned, []releasedPoolAssignment{{ID: "gc-2", Index: 0}})

	if len(got) != len(assigned) {
		t.Fatalf("filtered length = %d, want %d: %#v", len(got), len(assigned), got)
	}
	for i := range assigned {
		if got[i].ID != assigned[i].ID {
			t.Fatalf("filtered[%d] = %q, want %q", i, got[i].ID, assigned[i].ID)
		}
	}
}

type sessionSnapshotListFailStore struct {
	beads.Store
}

func (s sessionSnapshotListFailStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label == sessionBeadLabel {
		return nil, errors.New("session snapshot unavailable")
	}
	return s.Store.List(query)
}

type orderedRuntimeEvents struct {
	mu     sync.Mutex
	events []string
}

func (r *orderedRuntimeEvents) record(event string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
}

func (r *orderedRuntimeEvents) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = nil
}

func (r *orderedRuntimeEvents) index(event string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, got := range r.events {
		if got == event {
			return i
		}
	}
	return -1
}

func (r *orderedRuntimeEvents) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

type managedDoltPreflightOrderStore struct {
	beads.Store
	events *orderedRuntimeEvents
}

type managedDoltPreflightOrderDispatcher struct {
	store beads.Store
}

func (d *managedDoltPreflightOrderDispatcher) dispatch(context.Context, string, time.Time) {
	_, _ = d.store.ListByLabel(labelOrderTracking, 0, beads.IncludeClosed)
	_, _ = d.store.Create(beads.Bead{
		Title:  "order:preflight-due",
		Labels: []string{"order-run:preflight-due", labelOrderTracking},
	})
}

func (d *managedDoltPreflightOrderDispatcher) drain(context.Context) bool {
	return true
}

func hasLabelPrefix(labels []string, prefix string) bool {
	for _, label := range labels {
		if strings.HasPrefix(label, prefix) {
			return true
		}
	}
	return false
}

func (s *managedDoltPreflightOrderStore) Create(b beads.Bead) (beads.Bead, error) {
	if hasLabelPrefix(b.Labels, "order-run:") {
		s.events.record("order-create")
	}
	return s.Store.Create(b)
}

func (s *managedDoltPreflightOrderStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label == sessionBeadLabel {
		s.events.record("session-list")
	}
	if query.Label == labelOrderTracking || strings.HasPrefix(query.Label, "order-run:") {
		s.events.record("order-list")
	}
	return s.Store.List(query)
}

func (s *managedDoltPreflightOrderStore) ListByLabel(label string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	if label == labelOrderTracking || strings.HasPrefix(label, "order-run:") {
		s.events.record("order-list")
	}
	return s.Store.ListByLabel(label, limit, opts...)
}

func TestCityRuntimeRequestDeferredDrainFollowUpTick_PokesOnce(t *testing.T) {
	cr := withLegacyWake(&CityRuntime{
		sessionDrains: newDrainTracker(),
		pokeCh:        make(chan struct{}, 1),
	})
	cr.sessionDrains.set("bead-1", &drainState{followUp: true})

	cr.requestDeferredDrainFollowUpTick()

	select {
	case <-cr.pokeCh:
	default:
		t.Fatal("expected deferred drain follow-up to enqueue a poke")
	}

	if ds := cr.sessionDrains.get("bead-1"); ds == nil || ds.followUp {
		t.Fatal("expected deferred drain follow-up flag to be consumed")
	}

	cr.requestDeferredDrainFollowUpTick()

	select {
	case <-cr.pokeCh:
		t.Fatal("unexpected second poke without a new deferred drain follow-up")
	default:
	}
}

func TestTickDebouncer_ZeroFiresImmediately(t *testing.T) {
	d := newTickDebouncer()
	d.arm(0)
	select {
	case <-d.fired():
	default:
		t.Fatal("debounce=0 should enqueue an immediate fire")
	}
}

func TestTickDebouncer_ZeroPreservesCapOneCoalesce(t *testing.T) {
	d := newTickDebouncer()
	d.arm(0)
	d.arm(0)
	d.arm(0)
	// Three arms should still produce exactly one queued fire — the
	// cap=1 channel collapses the rest, matching the pre-debounce
	// pokeCh non-blocking-send semantics.
	if got := drainFiredCount(d, 5*time.Millisecond); got != 1 {
		t.Fatalf("fired count = %d, want 1 (cap=1 coalesce)", got)
	}
}

func TestTickDebouncer_CoalescesBurstyArms(t *testing.T) {
	d := newTickDebouncer()
	debounce := 200 * time.Millisecond
	// Burst of arms with no inter-arm sleep so the entire burst fits well
	// inside the debounce window even on a slow CI runner.
	for i := 0; i < 5; i++ {
		d.arm(debounce)
	}
	// Burst should produce exactly one fire after the window. The total
	// observation window includes a generous tail to absorb GC pauses
	// and CI scheduler jitter.
	if got := drainFiredCount(d, debounce+200*time.Millisecond); got != 1 {
		t.Fatalf("fired count = %d, want 1 after burst", got)
	}
}

func TestTickDebouncer_CancelPendingDropsTimer(t *testing.T) {
	d := newTickDebouncer()
	d.arm(30 * time.Millisecond)
	d.cancelPending()
	// Wait past the original window — nothing should fire.
	if got := drainFiredCount(d, 60*time.Millisecond); got != 0 {
		t.Fatalf("fired count = %d, want 0 after cancelPending", got)
	}
}

func TestTickDebouncer_CancelPendingDrainsQueuedFire(t *testing.T) {
	d := newTickDebouncer()
	d.arm(0) // queue a fire on fireCh
	d.cancelPending()
	// cancelPending should drain the already-queued fire, not just stop
	// the timer — otherwise a debounce=0 "ticker absorbs poke" path would
	// still receive on fired() in the next select iteration.
	if got := drainFiredCount(d, 5*time.Millisecond); got != 0 {
		t.Fatalf("fired count = %d, want 0 after cancelPending drains queued fire", got)
	}
}

func TestTickDebouncer_RearmsAfterFire(t *testing.T) {
	d := newTickDebouncer()
	debounce := 20 * time.Millisecond
	d.arm(debounce)
	if got := drainFiredCount(d, debounce+50*time.Millisecond); got != 1 {
		t.Fatalf("first burst fired count = %d, want 1", got)
	}
	// Second burst should arm a fresh timer — the AfterFunc callback must
	// have cleared the internal timer pointer.
	d.arm(debounce)
	if got := drainFiredCount(d, debounce+50*time.Millisecond); got != 1 {
		t.Fatalf("second burst fired count = %d, want 1", got)
	}
}

func TestTickDebouncer_IndependentInstances(t *testing.T) {
	a := newTickDebouncer()
	b := newTickDebouncer()
	debounce := 20 * time.Millisecond
	a.arm(debounce)
	b.arm(debounce)
	if got := drainFiredCount(a, debounce+50*time.Millisecond); got != 1 {
		t.Fatalf("a fired count = %d, want 1", got)
	}
	if got := drainFiredCount(b, 5*time.Millisecond); got != 1 {
		t.Fatalf("b fired count = %d, want 1 (independent timer state)", got)
	}
}

// drainFiredCount counts how many fires are available on the debouncer's
// channel within window. It returns once window elapses with no further
// fires for at least a short tail, so the count is stable.
func drainFiredCount(d *tickDebouncer, window time.Duration) int {
	deadline := time.After(window)
	count := 0
	for {
		select {
		case <-d.fired():
			count++
		case <-deadline:
			return count
		}
	}
}

func TestCityRuntimeShutdownMarksCityStopSleepReason(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "control-dispatcher",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name": "control-dispatcher",
			"template":     "control-dispatcher",
			"state":        "active",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	cr := &CityRuntime{
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
			Daemon:    config.DaemonConfig{ShutdownTimeout: "0s"},
		},
		sp:                  runtime.NewFake(),
		rec:                 events.Discard,
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}

	cr.shutdown()

	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Metadata["sleep_reason"] != string(sessionpkg.SleepReasonCityStop) {
		t.Fatalf("sleep_reason = %q, want %q", got.Metadata["sleep_reason"], string(sessionpkg.SleepReasonCityStop))
	}
}

// blindListProvider is a runtime whose ListRunning cannot see its fleet (an
// exec pack answering list-running with exit 2 reads as an empty inventory).
// Like an exec pack, it does not attest its listing complete.
type blindListProvider struct{ *runtime.Fake }

func (blindListProvider) ListRunning(string) ([]string, error) { return nil, nil }

func (blindListProvider) ListRunningComplete() bool { return false }

// blindProbeProvider is a blindListProvider that can fail chosen names' stop
// and liveness probe, and stop chosen names when interrupted (an agent that
// exits on Ctrl-C). A failed probe reads "not running" through the bool
// IsRunning, as an exec pack's failed is-running does, and fails the
// error-bearing liveness observation.
type blindProbeProvider struct {
	blindListProvider
	stopErr         map[string]error
	probeErr        map[string]error
	exitOnInterrupt map[string]bool
}

func (p blindProbeProvider) Stop(name string) error {
	if err := p.stopErr[name]; err != nil {
		return err
	}
	return p.Fake.Stop(name)
}

func (p blindProbeProvider) IsRunning(name string) bool {
	if p.probeErr[name] != nil {
		return false
	}
	return p.Fake.IsRunning(name)
}

func (p blindProbeProvider) ObserveLivenessWithError(name string, _ []string) (runtime.Liveness, error) {
	if err := p.probeErr[name]; err != nil {
		return runtime.Liveness{}, err
	}
	running := p.Fake.IsRunning(name)
	return runtime.Liveness{Running: running, Alive: running}, nil
}

func (p blindProbeProvider) Interrupt(name string) error {
	if err := p.Fake.Interrupt(name); err != nil {
		return err
	}
	if p.exitOnInterrupt[name] {
		return p.Fake.Stop(name)
	}
	return nil
}

func TestCityRuntimeShutdownStopsRecordedSessionsTheRuntimeCannotList(t *testing.T) {
	// The default shutdown_timeout is non-zero, which takes the interrupt,
	// wait, kill path; 0s kills at once. Both must stop the same sessions.
	for _, timeout := range []string{"0s", "1s"} {
		t.Run("shutdown_timeout="+timeout, func(t *testing.T) {
			store := beads.NewMemStore()
			for _, md := range []map[string]string{
				{"session_name": "probe-1", "template": "probe", "state": "active"},
				{"session_name": "idler-adhoc-1", "template": "idler", "state": "awake"},
				{"session_name": "idler-asleep", "template": "idler", "state": "asleep"},
				{"session_name": "idler-draining", "template": "idler", "state": "draining"},
				{"session_name": "idler-unknown", "template": "idler", "state": "awake"},
				{"session_name": "idler-starting", "template": "idler", "state": "creating"},
				{"session_name": "idler-starting-unknown", "template": "idler", "state": "creating"},
			} {
				if _, err := store.Create(beads.Bead{Title: md["session_name"], Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: md}); err != nil {
					t.Fatalf("Create: %v", err)
				}
			}
			fake := runtime.NewFake()
			for _, name := range []string{"probe-1", "idler-adhoc-1", "idler-draining", "idler-unknown", "idler-starting", "idler-starting-unknown", "not-ours"} {
				if err := fake.Start(context.Background(), name, runtime.Config{}); err != nil {
					t.Fatalf("Start %s: %v", name, err)
				}
			}
			sp := blindProbeProvider{
				blindListProvider: blindListProvider{fake},
				// idler-starting-unknown is an async start still in flight
				// on a remote runtime: its probe fails too, and it is still
				// its start's, not stopped as unknown.
				probeErr: map[string]error{
					"idler-unknown":          errors.New("is-running: transport error"),
					"idler-starting-unknown": errors.New("is-running: transport error"),
				},
			}
			var stdout, stderr lockedBuffer
			cr := &CityRuntime{
				cfg: &config.City{
					Workspace: config.Workspace{Name: "test-city"},
					Daemon:    config.DaemonConfig{ShutdownTimeout: timeout},
				},
				sp:                  sp,
				rec:                 events.Discard,
				standaloneCityStore: store,
				stdout:              &stdout,
				stderr:              &stderr,
			}
			markOwnedForTest(cr)

			cr.shutdown()

			// idler-unknown's probe fails: unknown is not absent, so it is
			// stopped as well.
			for _, name := range []string{"probe-1", "idler-adhoc-1", "idler-draining", "idler-unknown"} {
				if fake.IsRunning(name) {
					t.Errorf("%s still running after shutdown: a running session of the city the runtime could not list must be stopped; stdout = %q, stderr = %q", name, stdout.String(), stderr.String())
				}
			}
			if !fake.IsRunning("not-ours") {
				t.Error("not-ours was stopped: shutdown must only add sessions the city's store records")
			}
			for _, name := range []string{"idler-starting", "idler-starting-unknown"} {
				if !fake.IsRunning(name) {
					t.Errorf("%s was stopped: a session recorded creating is its start's to finish; stdout = %q", name, stdout.String())
				}
			}
			// None of the idler agents exits on an interrupt: none may be
			// reported as having exited gracefully. (probe-1's interrupt wave
			// stops it outright, outcome stopped_pool_managed.)
			for _, name := range []string{"idler-adhoc-1", "idler-draining"} {
				if strings.Contains(stdout.String(), "Agent '"+name+"' exited gracefully") {
					t.Errorf("shutdown reported a graceful exit %s did not make; stdout = %q", name, stdout.String())
				}
			}
		})
	}
}

// gracefulStopAll must not read a name the runtime inventory cannot list as
// exited: it waits out the grace window for it by a per-name probe, reports
// only a real exit as graceful, and stops a survivor through the worker
// boundary.
func TestGracefulStopAllReadsUnlistedSessionsPerName(t *testing.T) {
	fake := runtime.NewFake()
	for _, name := range []string{"exits", "lingers"} {
		if err := fake.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatalf("Start %s: %v", name, err)
		}
	}
	sp := blindProbeProvider{blindListProvider: blindListProvider{fake}, exitOnInterrupt: map[string]bool{"exits": true}}
	var stdout, stderr lockedBuffer
	const grace = time.Second
	began := time.Now()
	gracefulStopAll([]string{"exits", "lingers"}, sp, grace, events.Discard, &config.City{}, beads.SessionStore{Store: beads.NewMemStore()}, &stdout, &stderr)
	elapsed := time.Since(began)

	if elapsed < grace {
		t.Errorf("gracefulStopAll returned after %s, want the full %s grace window for an agent that has not exited", elapsed, grace)
	}
	if fake.IsRunning("lingers") || fake.IsRunning("exits") {
		t.Fatalf("a session survived gracefulStopAll; stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Agent 'exits' exited gracefully") {
		t.Errorf("the agent that exited on its interrupt is not reported as exited gracefully; stdout = %q", stdout.String())
	}
	if strings.Contains(stdout.String(), "Agent 'lingers' exited gracefully") {
		t.Errorf("the agent that ignored its interrupt is reported as exited gracefully; stdout = %q", stdout.String())
	}
}

// On a runtime that does not attest its listing, the city's store is the
// only record of the sessions the listing cannot see. A shutdown that could
// not read it has not enumerated the fleet: it must say so, and must not tear
// the runtime's server down under sessions it never stopped.
func TestCityRuntimeShutdownKeepsServerWhenRecordedSessionsCannotBeRead(t *testing.T) {
	for _, tc := range []struct {
		name          string
		listErr       error
		wantTeardowns int
	}{
		{name: "store lists", wantTeardowns: 1},
		{name: "store listing fails", listErr: errors.New("injected: session listing failed"), wantTeardowns: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := runtime.NewFake()
			fake.ListingUnattested = true
			sp := &lifecycleOrderProvider{Fake: fake}
			var store beads.Store = beads.NewMemStore()
			if tc.listErr != nil {
				store = failingListByLabelStore{Store: store, err: tc.listErr}
			}
			var stdout, stderr lockedBuffer
			cr := &CityRuntime{
				cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
				sp:                  sp,
				rec:                 events.Discard,
				standaloneCityStore: store,
				stdout:              &stdout,
				stderr:              &stderr,
			}
			markOwnedForTest(cr)

			cr.shutdown()

			if teardowns, _, _ := teardownEvents(sp.snapshotEvents()); teardowns != tc.wantTeardowns {
				t.Fatalf("shutdown tore down the server %d time(s), want %d (events: %v); stderr = %q", teardowns, tc.wantTeardowns, sp.snapshotEvents(), stderr.String())
			}
			if tc.listErr != nil && !strings.Contains(stderr.String(), "could not read the city's recorded sessions") {
				t.Errorf("shutdown does not report the unread recorded sessions; stderr = %q", stderr.String())
			}
		})
	}
}

// failOnceListProvider is a blindProbeProvider whose first listing fails (a
// one-off transport error) and whose later listings answer its blind, empty
// inventory again.
type failOnceListProvider struct {
	blindProbeProvider
	failed atomic.Bool
}

func (p *failOnceListProvider) ListRunning(prefix string) ([]string, error) {
	if p.failed.CompareAndSwap(false, true) {
		return nil, errors.New("list-running: transport error")
	}
	return p.blindProbeProvider.ListRunning(prefix)
}

// A listing that fails once and then answers blind must not read the names it
// cannot see as exited: gracefulStopAll still waits out the grace window for
// an agent that has not exited, and reports only a real exit as graceful.
func TestGracefulStopAllReadsSessionsPerNameAfterAFailedListing(t *testing.T) {
	fake := runtime.NewFake()
	for _, name := range []string{"exits", "lingers"} {
		if err := fake.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatalf("Start %s: %v", name, err)
		}
	}
	sp := &failOnceListProvider{blindProbeProvider: blindProbeProvider{
		blindListProvider: blindListProvider{fake},
		exitOnInterrupt:   map[string]bool{"exits": true},
	}}
	var stdout, stderr lockedBuffer
	const grace = time.Second
	began := time.Now()
	gracefulStopAll([]string{"exits", "lingers"}, sp, grace, events.Discard, &config.City{}, beads.SessionStore{Store: beads.NewMemStore()}, &stdout, &stderr)
	elapsed := time.Since(began)

	if !sp.failed.Load() {
		t.Fatal("gracefulStopAll never listed the runtime; the test needs its first listing to fail")
	}
	if elapsed < grace {
		t.Errorf("gracefulStopAll returned after %s, want the full %s grace window for an agent that has not exited", elapsed, grace)
	}
	if fake.IsRunning("lingers") || fake.IsRunning("exits") {
		t.Fatalf("a session survived gracefulStopAll; stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Agent 'exits' exited gracefully") {
		t.Errorf("the agent that exited on its interrupt is not reported as exited gracefully; stdout = %q", stdout.String())
	}
	if strings.Contains(stdout.String(), "Agent 'lingers' exited gracefully") {
		t.Errorf("the agent that ignored its interrupt is reported as exited gracefully; stdout = %q", stdout.String())
	}
}

func TestCityRuntimeDemandSnapshotReusesStablePatrolDemand(t *testing.T) {
	buildCalls := 0
	cr := &CityRuntime{
		cityName: "test-city",
		cityPath: t.TempDir(),
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
		},
		cs: &controllerState{
			eventProv: events.NewFake(),
		},
		stderr: io.Discard,
	}
	cr.buildFnWithSessionBeads = func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult {
		buildCalls++
		return DesiredStateResult{
			State: map[string]TemplateParams{
				"worker-bd-1": {SessionName: "worker-bd-1"},
			},
		}
	}

	sessionBeads := newSessionBeadSnapshot([]beads.Bead{{
		ID:     "bead-1",
		Status: "open",
		Metadata: map[string]string{
			"session_name": "worker-bd-1",
			"template":     "worker",
			"state":        "active",
		},
	}})

	first := cr.loadDemandSnapshot(sessionBeads, nil, "patrol", false)
	second := cr.loadDemandSnapshot(sessionBeads, nil, "patrol", false)

	if buildCalls != 1 {
		t.Fatalf("buildDesiredState call count = %d, want 1 for stable patrol reuse", buildCalls)
	}
	if len(first.result.State) != 1 || len(second.result.State) != 1 {
		t.Fatalf("cached demand snapshot lost desired state: first=%d second=%d", len(first.result.State), len(second.result.State))
	}

	changedSessionBeads := newSessionBeadSnapshot([]beads.Bead{{
		ID:     "bead-1",
		Status: "open",
		Metadata: map[string]string{
			"session_name":         "worker-bd-1",
			"template":             "worker",
			"state":                "active",
			"pending_create_claim": "true",
		},
	}})
	_ = cr.loadDemandSnapshot(changedSessionBeads, nil, "patrol", false)
	if buildCalls != 2 {
		t.Fatalf("buildDesiredState call count after session change = %d, want 2", buildCalls)
	}

	_ = cr.loadDemandSnapshot(changedSessionBeads, nil, "poke", false)
	if buildCalls != 3 {
		t.Fatalf("buildDesiredState call count after poke = %d, want 3", buildCalls)
	}
}

func TestCityRuntimeDemandSnapshotRefreshesForNewRoutedReadyWork(t *testing.T) {
	const template = "gascity/gc.gap-analyst"
	cityPath := t.TempDir()
	store := beads.NewMemStore()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "gap-analyst",
			BindingName:       "gc",
			Dir:               "gascity",
			StartCommand:      "true",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(3),
		}},
	}
	cr := &CityRuntime{
		cityName: "test-city",
		cityPath: cityPath,
		cfg:      cfg,
		sp:       runtime.NewFake(),
		cs: &controllerState{
			cityName:      "test-city",
			cityPath:      cityPath,
			cityBeadStore: store,
			eventProv:     events.NewFake(),
		},
		stderr: io.Discard,
	}
	buildCalls := 0
	cr.buildFnWithSessionBeads = func(cfg *config.City, sp runtime.Provider, store beads.Store, rigStores map[string]beads.Store, sessionBeads *sessionBeadSnapshot, trace *sessionReconcilerTraceCycle) DesiredStateResult {
		buildCalls++
		return buildDesiredStateWithSessionBeads("test-city", cityPath, time.Now(), cfg, sp, store, rigStores, sessionBeads, trace, io.Discard)
	}
	sessionBeads := newSessionBeadSnapshot(nil)

	first := cr.loadDemandSnapshot(sessionBeads, nil, "patrol", false)
	if got := first.result.PoolDesiredCounts[template]; got != 0 {
		t.Fatalf("initial PoolDesiredCounts[%s] = %d, want 0", template, got)
	}
	if _, err := store.Create(beads.Bead{
		Title:  "gap analysis",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			"gc.routed_to": template,
		},
	}); err != nil {
		t.Fatalf("Create routed work: %v", err)
	}

	second := cr.loadDemandSnapshot(sessionBeads, nil, "patrol", false)
	if buildCalls != 2 {
		t.Fatalf("buildDesiredState call count = %d, want 2 after ready-demand change", buildCalls)
	}
	if got := second.result.PoolDesiredCounts[template]; got != 1 {
		t.Fatalf("PoolDesiredCounts[%s] = %d, want 1 for newly-ready routed work", template, got)
	}

	third := cr.loadDemandSnapshot(sessionBeads, nil, "patrol", false)
	if buildCalls != 2 {
		t.Fatalf("buildDesiredState call count = %d, want 2 after stable patrol reuse", buildCalls)
	}
	if got := third.result.PoolDesiredCounts[template]; got != 1 {
		t.Fatalf("cached PoolDesiredCounts[%s] = %d, want 1", template, got)
	}
}

func TestCityRuntimeEnsureManagedDoltPublishedForTickCallsHealthWhenManagedPortMissing(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	healthCalls := 0
	cr := &CityRuntime{
		cityPath: "/tmp/test-city",
		stderr:   io.Discard,
		managedDoltHealth: func(_ context.Context, cityPath string) error {
			healthCalls++
			if cityPath != "/tmp/test-city" {
				t.Fatalf("health cityPath = %q, want %q", cityPath, "/tmp/test-city")
			}
			return nil
		},
		managedDoltOwned: func(cityPath string) (bool, error) {
			if cityPath != "/tmp/test-city" {
				t.Fatalf("owned cityPath = %q, want %q", cityPath, "/tmp/test-city")
			}
			return true, nil
		},
		managedDoltPort: func(cityPath string) string {
			if cityPath != "/tmp/test-city" {
				t.Fatalf("port cityPath = %q, want %q", cityPath, "/tmp/test-city")
			}
			return ""
		},
	}
	cr.ensureManagedDoltPublishedForTick(context.Background())

	if healthCalls != 1 {
		t.Fatalf("healthCalls = %d, want 1", healthCalls)
	}
}

func TestCityRuntimeEnsureManagedDoltPublishedForTickSkipsHealthWhenManagedPortPresent(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	healthCalls := 0
	cr := &CityRuntime{
		cityPath: "/tmp/test-city",
		stderr:   io.Discard,
		managedDoltHealth: func(context.Context, string) error {
			healthCalls++
			return nil
		},
		managedDoltOwned: func(string) (bool, error) {
			return true, nil
		},
		managedDoltPort: func(string) string {
			return "3307"
		},
	}
	cr.ensureManagedDoltPublishedForTick(context.Background())

	if healthCalls != 0 {
		t.Fatalf("healthCalls = %d, want 0", healthCalls)
	}
}

func TestCityRuntimeEnsureManagedDoltPublishedForTickLogsOwnershipError(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	var stderr bytes.Buffer
	healthCalls := 0
	cr := &CityRuntime{
		cityPath:  "/tmp/test-city",
		logPrefix: "gc test",
		stderr:    &stderr,
		managedDoltHealth: func(context.Context, string) error {
			healthCalls++
			return nil
		},
		managedDoltOwned: func(string) (bool, error) {
			return false, errors.New("canonical endpoint unreadable")
		},
		managedDoltPort: func(string) string {
			return ""
		},
	}
	cr.ensureManagedDoltPublishedForTick(context.Background())

	if healthCalls != 0 {
		t.Fatalf("healthCalls = %d, want 0", healthCalls)
	}
	if !strings.Contains(stderr.String(), "gc test: managed dolt ownership preflight: canonical endpoint unreadable") {
		t.Fatalf("stderr = %q, want ownership preflight error", stderr.String())
	}
}

func TestCityRuntimeTickPreflightsManagedDoltBeforeSessionSnapshot(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_BEADS", "bd")
	stubManagedDoltStoreOpeners(t)

	cityPath := t.TempDir()
	cleanupManagedDoltTestCity(t, cityPath)

	orderEvents := &orderedRuntimeEvents{}
	store := &managedDoltPreflightOrderStore{
		Store:  beads.NewMemStore(),
		events: orderEvents,
	}
	sp := runtime.NewFake()
	cr := &CityRuntime{
		cityPath: cityPath,
		cityName: "test-city",
		cfg:      &config.City{},
		sp:       sp,
		buildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		dops:          newDrainOps(sp),
		rec:           events.Discard,
		sessionDrains: newDrainTracker(),
		logPrefix:     "gc test",
		stdout:        io.Discard,
		stderr:        io.Discard,
		managedDoltHealth: func(context.Context, string) error {
			orderEvents.record("preflight")
			return nil
		},
		managedDoltOwned: func(string) (bool, error) {
			return true, nil
		},
		managedDoltPort: func(string) string {
			return ""
		},
	}
	cs := newControllerState(context.Background(), cr.cfg, sp, events.NewFake(), "test-city", cr.cityPath)
	cs.cityBeadStore = store
	cr.setControllerState(cs)

	dirty := &atomic.Bool{}
	lastProviderName := ""
	prevPoolRunning := map[string]bool{}
	cr.tick(context.Background(), dirty, &lastProviderName, cr.cityPath, &prevPoolRunning, "patrol")

	preflightIndex := orderEvents.index("preflight")
	sessionListIndex := orderEvents.index("session-list")
	if preflightIndex == -1 || sessionListIndex == -1 || preflightIndex > sessionListIndex {
		t.Fatalf("events = %#v, want preflight before first session-list", orderEvents.snapshot())
	}
}

// Order dispatch moved off the tick onto the orders lane; the lane pass keeps
// the tick's ordering: managed-Dolt preflight before any order store read or
// tracking write.
func TestOrdersLanePassPreflightsManagedDoltBeforeDueOrderDispatch(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	t.Setenv(fsPressureThresholdEnv, "100")
	t.Setenv("GC_BEADS", "bd")

	cityPath := t.TempDir()
	cleanupManagedDoltTestCity(t, cityPath)
	orderEvents := &orderedRuntimeEvents{}
	store := &managedDoltPreflightOrderStore{
		Store:  beads.NewMemStore(),
		events: orderEvents,
	}
	ad := &managedDoltPreflightOrderDispatcher{store: store}
	sp := runtime.NewFake()
	cr := &CityRuntime{
		cityPath: cityPath,
		cityName: "test-city",
		cfg:      &config.City{},
		sp:       sp,
		buildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		dops:          newDrainOps(sp),
		od:            ad,
		rec:           events.Discard,
		sessionDrains: newDrainTracker(),
		logPrefix:     "gc test",
		stdout:        io.Discard,
		stderr:        io.Discard,
		managedDoltHealth: func(context.Context, string) error {
			orderEvents.record("preflight")
			return nil
		},
		managedDoltOwned: func(string) (bool, error) {
			return true, nil
		},
		managedDoltPort: func(string) string {
			return ""
		},
	}
	cs := newControllerState(context.Background(), cr.cfg, sp, events.NewFake(), "test-city", cr.cityPath)
	cs.cityBeadStore = store
	cr.setControllerState(cs)

	cr.runOrdersLanePass(context.Background(), cr.cityPath, ordersLaneReasonCadence)

	preflightIndex := orderEvents.index("preflight")
	orderListIndex := orderEvents.index("order-list")
	orderCreateIndex := orderEvents.index("order-create")
	if preflightIndex == -1 || orderListIndex == -1 || preflightIndex > orderListIndex {
		t.Fatalf("events = %#v, want preflight before order dispatch store read", orderEvents.snapshot())
	}
	if orderCreateIndex == -1 || preflightIndex > orderCreateIndex {
		t.Fatalf("events = %#v, want preflight before order tracking create", orderEvents.snapshot())
	}
	tracking, err := store.ListByLabel("order-run:preflight-due", 0, beads.IncludeClosed)
	if err != nil {
		t.Fatalf("list tracking beads: %v", err)
	}
	if len(tracking) == 0 {
		t.Fatalf("events = %#v, want due order to dispatch after preflight", orderEvents.snapshot())
	}
}

func TestCityRuntimeRunStartupPreflightsManagedDoltBeforeSessionSnapshot(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")
	stubManagedDoltStoreOpeners(t)
	cleanupManagedDoltTestCity(t, cityPath)
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_DOLT", "skip")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	orderEvents := &orderedRuntimeEvents{}
	store := &managedDoltPreflightOrderStore{
		Store:  beads.NewMemStore(),
		events: orderEvents,
	}
	sp := runtime.NewFake()
	managedPort := "3307"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops: newDrainOps(sp),
		Rec:  events.Discard,
		OnStarted: func() {
			cancel()
		},
		ManagedDoltHealth: func(context.Context, string) error {
			orderEvents.record("preflight")
			return nil
		},
		ManagedDoltOwned: func(string) (bool, error) {
			return true, nil
		},
		ManagedDoltPort: func(string) string {
			return managedPort
		},
		Stdout: io.Discard,
		Stderr: io.Discard,
	})
	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = store
	cr.setControllerState(cs)
	orderEvents.reset()
	managedPort = ""
	t.Setenv("GC_BEADS", "bd")

	cr.run(ctx)

	preflightIndex := orderEvents.index("preflight")
	sessionListIndex := orderEvents.index("session-list")
	if preflightIndex == -1 || sessionListIndex == -1 || preflightIndex > sessionListIndex {
		t.Fatalf("events = %#v, want preflight before first session-list", orderEvents.snapshot())
	}
}

func TestCityRuntimeControlDispatcherPreflightsManagedDoltBeforeSessionSnapshot(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_BEADS", "bd")
	stubManagedDoltStoreOpeners(t)

	orderEvents := &orderedRuntimeEvents{}
	store := &managedDoltPreflightOrderStore{
		Store:  beads.NewMemStore(),
		events: orderEvents,
	}
	sp := runtime.NewFake()
	cityPath := t.TempDir()
	requireNoLeakedDoltAfterForPaths(t, cityPath)
	cr := &CityRuntime{
		cityPath: cityPath,
		cityName: "test-city",
		cfg: &config.City{Agents: []config.Agent{
			{Name: config.ControlDispatcherAgentName},
		}},
		sp:            sp,
		dops:          newDrainOps(sp),
		rec:           events.Discard,
		sessionDrains: newDrainTracker(),
		logPrefix:     "gc test",
		stdout:        io.Discard,
		stderr:        io.Discard,
		managedDoltHealth: func(context.Context, string) error {
			orderEvents.record("preflight")
			return nil
		},
		managedDoltOwned: func(string) (bool, error) {
			return true, nil
		},
		managedDoltPort: func(string) string {
			return ""
		},
	}
	cs := newControllerState(context.Background(), cr.cfg, sp, events.NewFake(), "test-city", cr.cityPath)
	cs.cityBeadStore = store
	cr.setControllerState(cs)

	cr.controlDispatcherTick(context.Background())

	preflightIndex := orderEvents.index("preflight")
	sessionListIndex := orderEvents.index("session-list")
	if preflightIndex == -1 || sessionListIndex == -1 || preflightIndex > sessionListIndex {
		t.Fatalf("events = %#v, want preflight before first session-list", orderEvents.snapshot())
	}
}

func TestNewCityRuntimePreflightsManagedDoltPublicationBeforeStartupStoreWork(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_BEADS", "bd")
	stubManagedDoltStoreOpeners(t)

	healthCalls := 0
	cityPath := t.TempDir()
	cleanupManagedDoltTestCity(t, cityPath)
	sp := runtime.NewFake()
	if _, err := newCityRuntime(CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		Cfg:      &config.City{},
		SP:       sp,
		ManagedDoltHealth: func(_ context.Context, cityPath string) error {
			healthCalls++
			if cityPath == "" {
				t.Fatal("health preflight got empty cityPath")
			}
			return nil
		},
		ManagedDoltOwned: func(string) (bool, error) {
			return true, nil
		},
		ManagedDoltPort: func(string) string {
			return ""
		},
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: io.Discard,
		Stderr: io.Discard,
	}); err != nil {
		t.Fatalf("building the city runtime: %v", err)
	}

	if healthCalls != 1 {
		t.Fatalf("healthCalls = %d, want 1", healthCalls)
	}
}

func TestNewCityRuntimePreflightUsesResolvableProviderStateByDefault(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	stubManagedDoltStoreOpeners(t)

	healthCalls := 0
	cityPath := t.TempDir()
	writeReachableProviderManagedDoltState(t, cityPath)
	sp := runtime.NewFake()
	if _, err := newCityRuntime(CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		Cfg:      &config.City{},
		SP:       sp,
		ManagedDoltHealth: func(context.Context, string) error {
			healthCalls++
			return nil
		},
		ManagedDoltOwned: func(string) (bool, error) {
			return true, nil
		},
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: io.Discard,
		Stderr: io.Discard,
	}); err != nil {
		t.Fatalf("building the city runtime: %v", err)
	}

	if healthCalls != 0 {
		t.Fatalf("healthCalls = %d, want 0 when provider state is already resolvable", healthCalls)
	}
}

func TestCityRuntimeTickPreflightUsesResolvableProviderStateByDefault(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")

	healthCalls := 0
	cityPath := t.TempDir()
	writeReachableProviderManagedDoltState(t, cityPath)
	cr := &CityRuntime{
		cityPath:  cityPath,
		logPrefix: "gc test",
		stderr:    io.Discard,
		managedDoltHealth: func(context.Context, string) error {
			healthCalls++
			return nil
		},
		managedDoltOwned: func(string) (bool, error) {
			return true, nil
		},
	}

	cr.ensureManagedDoltPublishedForTick(context.Background())

	if healthCalls != 0 {
		t.Fatalf("healthCalls = %d, want 0 when provider state is already resolvable", healthCalls)
	}
}

func TestCityRuntimeDemandSnapshotRetainsOnlyPoolScaleCheckPartials(t *testing.T) {
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{{
		ID:     "session-worker",
		Status: "open",
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "awake",
		},
	}})

	tests := []struct {
		name   string
		result DesiredStateResult
		want   int
	}{
		{
			name: "pool partial retains awake pool session",
			result: DesiredStateResult{
				State:                          map[string]TemplateParams{},
				ScaleCheckCounts:               map[string]int{"worker": 0},
				ScaleCheckPartialTemplates:     map[string]bool{"worker": true},
				PoolScaleCheckPartialTemplates: map[string]bool{"worker": true},
			},
			want: 1,
		},
		{
			name: "named partial does not retain generic pool session",
			result: DesiredStateResult{
				State:                           map[string]TemplateParams{},
				ScaleCheckCounts:                map[string]int{"worker": 0},
				ScaleCheckPartialTemplates:      map[string]bool{"worker": true},
				NamedScaleCheckPartialTemplates: map[string]bool{"worker": true},
			},
			want: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cr := &CityRuntime{
				cityName: "test-city",
				cityPath: t.TempDir(),
				cfg: &config.City{
					Workspace: config.Workspace{Name: "test-city"},
					Agents: []config.Agent{{
						Name:              "worker",
						MinActiveSessions: intPtr(0),
						MaxActiveSessions: intPtr(5),
					}},
				},
				cs: &controllerState{
					eventProv: events.NewFake(),
				},
				stderr: io.Discard,
			}
			cr.buildFnWithSessionBeads = func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult {
				return tc.result
			}

			snapshot := cr.loadDemandSnapshot(sessionBeads, nil, "poke", false)

			if got := snapshot.result.PoolDesiredCounts["worker"]; got != tc.want {
				t.Fatalf("PoolDesiredCounts[worker] = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestCityRuntimeAsyncStartLimiterUsesMaxWakesPerTick(t *testing.T) {
	maxWakes := 7
	cfg := &config.City{Daemon: config.DaemonConfig{MaxWakesPerTick: &maxWakes}}
	cr := &CityRuntime{cfg: cfg}

	if got := cr.ensureAsyncStartLimiter().capacity(); got != maxWakes {
		t.Fatalf("limiter cap = %d, want %d", got, maxWakes)
	}

	maxWakes = 2
	if got := cr.ensureAsyncStartLimiter().capacity(); got != maxWakes {
		t.Fatalf("limiter cap after config change = %d, want %d", got, maxWakes)
	}
}

func TestCityRuntimeAsyncStartLimiterResizePreservesInFlightBudget(t *testing.T) {
	maxWakes := 3
	cfg := &config.City{Daemon: config.DaemonConfig{MaxWakesPerTick: &maxWakes}}
	cr := &CityRuntime{cfg: cfg}
	limiter := cr.ensureAsyncStartLimiter()

	var releases []func()
	for i := 0; i < maxWakes; i++ {
		release, reserved, outcome := reserveAsyncStartSlot(context.Background(), limiter)
		if !reserved {
			t.Fatalf("reserve initial slot = %s, want success", outcome)
		}
		releases = append(releases, release)
	}

	maxWakes = 2
	resized := cr.ensureAsyncStartLimiter()
	if resized != limiter {
		t.Fatal("resized limiter should preserve the same in-flight reservation counter")
	}
	if got := resized.capacity(); got != maxWakes {
		t.Fatalf("resized cap = %d, want %d", got, maxWakes)
	}
	if _, reserved, outcome := reserveAsyncStartSlot(context.Background(), resized); reserved || outcome != "deferred_by_async_start_limit" {
		t.Fatalf("reserve while old slots exceed resized cap = reserved %v outcome %q, want deferred", reserved, outcome)
	}

	releases[0]()
	if _, reserved, outcome := reserveAsyncStartSlot(context.Background(), resized); reserved || outcome != "deferred_by_async_start_limit" {
		t.Fatalf("reserve at resized cap = reserved %v outcome %q, want deferred", reserved, outcome)
	}
	releases[1]()
	release, reserved, outcome := reserveAsyncStartSlot(context.Background(), resized)
	if !reserved {
		t.Fatalf("reserve below resized cap = %s, want success", outcome)
	}
	release()
	releases[2]()
}

type recordingOrderDispatcher struct {
	called      atomic.Bool
	calls       atomic.Int32
	onDispatch  func(context.Context, string, time.Time)
	drainCalls  int
	drainCtxErr error
}

func (r *recordingOrderDispatcher) dispatch(ctx context.Context, cityRoot string, now time.Time) {
	r.calls.Add(1)
	r.called.Store(true)
	if r.onDispatch != nil {
		r.onDispatch(ctx, cityRoot, now)
	}
}

func (r *recordingOrderDispatcher) drain(ctx context.Context) bool {
	r.drainCalls++
	r.drainCtxErr = ctx.Err()
	return true
}

type blockingOrderDispatcher struct {
	mu         sync.Mutex
	drainCalls int
	ctxErrs    []error
	exits      []blockingDrainExit
	release    chan struct{}
	drained    chan struct{}
}

// blockingDrainExit records how one drain call ended: the deadline its
// context carried, measured from drain entry, and the context error that
// released it (nil when od.release released it instead).
type blockingDrainExit struct {
	hasDeadline   bool
	deadlineAfter time.Duration
	err           error
}

func newBlockingOrderDispatcher() *blockingOrderDispatcher {
	return &blockingOrderDispatcher{
		release: make(chan struct{}),
		drained: make(chan struct{}, 16),
	}
}

func (b *blockingOrderDispatcher) dispatch(context.Context, string, time.Time) {}

func (b *blockingOrderDispatcher) drain(ctx context.Context) bool {
	entered := time.Now()
	exit := blockingDrainExit{}
	if deadline, ok := ctx.Deadline(); ok {
		exit.hasDeadline = true
		exit.deadlineAfter = deadline.Sub(entered)
	}
	b.mu.Lock()
	b.drainCalls++
	b.ctxErrs = append(b.ctxErrs, ctx.Err())
	b.mu.Unlock()
	b.drained <- struct{}{}
	drained := false
	select {
	case <-b.release:
		drained = true
	case <-ctx.Done():
		exit.err = ctx.Err()
	}
	b.mu.Lock()
	b.exits = append(b.exits, exit)
	b.mu.Unlock()
	return drained
}

func (b *blockingOrderDispatcher) drainExits() []blockingDrainExit {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]blockingDrainExit(nil), b.exits...)
}

func (b *blockingOrderDispatcher) waitForDrainCalls(t *testing.T, want int) {
	t.Helper()
	deadline := time.After(500 * time.Millisecond)
	for {
		b.mu.Lock()
		got := b.drainCalls
		b.mu.Unlock()
		if got >= want {
			return
		}
		select {
		case <-b.drained:
		case <-deadline:
			t.Fatalf("drainCalls = %d, want at least %d", got, want)
		}
	}
}

func (b *blockingOrderDispatcher) drainContextErrors() []error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]error(nil), b.ctxErrs...)
}

// TestCityRuntimeSweepReconcilesGraphStepClosedWithNoEvent pins the completion
// lane's two halves against the failure they exist for.
//
// A graph store emits no bead.closed by design, and a controller can crash
// between the durable step close and the best-effort journal append — so a
// closed step can exist that NOTHING in the journal names. The tick's delta pass
// is correct to emit nothing for it: it cannot know. The convergence sweep must
// repair it, exactly once, and say nothing on the next pass.
//
// This replaces the pre-lane contract, which was "a poke tick reconciles nothing
// and a patrol tick reconciles everything". Trigger-name gating is not a
// cadence: under overload every surviving ticker fire IS a patrol trigger, so
// that gate ran the whole-corpus walk on every tick and cost 72.4s of it
// (ga-l7jdg). What replaces it is explicit cadence state, and the assertions
// below are the same facts asked of the lane that now owns them.
func TestCityRuntimeSweepReconcilesGraphStepClosedWithNoEvent(t *testing.T) {
	backing := beads.NewMemStore()
	root, err := backing.Create(beads.Bead{ID: "gcg-run", Metadata: map[string]string{
		beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
	}})
	if err != nil {
		t.Fatal(err)
	}
	step, err := backing.Create(beads.Bead{ID: "gcg-build-attempt", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey: root.ID,
		beadmeta.StepIDMetadataKey:     "build",
		beadmeta.SessionIDMetadataKey:  "gcs-session",
	}})
	if err != nil {
		t.Fatal(err)
	}

	ep := events.NewFake()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cs := &controllerState{
		cfg:           &config.City{Workspace: config.Workspace{Name: "test-city"}},
		cityBeadStore: backing,
		eventProv:     ep,
	}
	cs.startBeadEventWatcher(ctx)

	if err := backing.Close(step.ID); err != nil {
		t.Fatal(err)
	}
	completedFacts := func() []events.Event {
		t.Helper()
		got, listErr := ep.List(events.Filter{Type: events.ExecutionStepCompleted, Subject: step.ID})
		if listErr != nil {
			t.Fatal(listErr)
		}
		return got
	}
	if got := completedFacts(); len(got) != 0 {
		t.Fatalf("completed events before any pass = %#v, want none without bead.closed", got)
	}

	cr := &CityRuntime{
		cityName: "test-city",
		cityPath: t.TempDir(),
		cfg:      cs.cfg,
		sp:       runtime.NewFake(),
		cs:       cs,
		buildFnWithSessionBeads: func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		stdout: io.Discard,
		stderr: io.Discard,
	}
	var dirty atomic.Bool
	var lastProviderName string
	var prevPoolRunning map[string]bool

	// No journal event names this root, so no tick repairs it — on any trigger.
	// This is the delta lane being honestly delta, and it is what makes the
	// sweep non-optional rather than redundant.
	for _, trigger := range []string{"poke", "patrol"} {
		cr.tick(ctx, &dirty, &lastProviderName, cr.cityPath, &prevPoolRunning, trigger)
		if got := completedFacts(); len(got) != 0 {
			t.Fatalf("completed events after a %s tick = %#v, want none: no event named this root", trigger, got)
		}
	}

	// The sweep repairs it, exactly once.
	lane := cr.completionsLaneOf()
	backstop := &executionevent.CompletionBackstop{}
	if result := cr.runCompletionsSweepChunk(backstop, lane, backstopReasonCadence); result.Emitted != 1 || !result.SweepComplete {
		t.Fatalf("sweep chunk = %+v, want one fact and a complete traversal", result)
	}
	completed := completedFacts()
	if len(completed) != 1 {
		t.Fatalf("completed events after the sweep = %#v, want one", completed)
	}
	if got := completed[0]; got.RunID != root.ID || got.SessionID != "gcs-session" || got.StepID != "build" {
		t.Fatalf("completed event = %#v", got)
	}

	if result := cr.runCompletionsSweepChunk(backstop, lane, backstopReasonCadence); result.Emitted != 0 {
		t.Fatalf("second sweep chunk = %+v, want no new facts", result)
	}
	if got := completedFacts(); len(got) != 1 {
		t.Fatalf("completed events after a second sweep = %#v, want exact-fact no-op", got)
	}

	// And the delta lane agrees: a tick that DOES name the root emits nothing
	// further. Without this row, "the tick emits nothing" above would be
	// satisfied by a delta lane that is wired to nothing at all.
	lane.observe(events.Event{Type: events.ExecutionStepCompleted, RunID: root.ID})
	cr.tick(ctx, &dirty, &lastProviderName, cr.cityPath, &prevPoolRunning, "patrol")
	if got := completedFacts(); len(got) != 1 {
		t.Fatalf("completed events after a tick that named the root = %#v, want the one fact", got)
	}
}

func TestCityRuntimeTickReturnsBeforeDemandWhenCanceled(t *testing.T) {
	store := beads.NewMemStore()
	cr := &CityRuntime{
		cityName:            "test-city",
		cityPath:            t.TempDir(),
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
		sp:                  runtime.NewFake(),
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}
	cr.buildFnWithSessionBeads = func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult {
		t.Fatal("demand snapshot should not run after city context is canceled")
		return DesiredStateResult{State: map[string]TemplateParams{}}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var dirty atomic.Bool
	var lastProviderName string
	var prevPoolRunning map[string]bool
	cr.tick(ctx, &dirty, &lastProviderName, cr.cityPath, &prevPoolRunning, "patrol")

	// The tick no longer dispatches orders itself; a canceled tick must not
	// hand the orders lane a pass either.
	if n := len(cr.ordersLaneOf().wakeCh); n != 0 {
		t.Fatalf("pending orders-lane wakes after a canceled tick = %d, want 0", n)
	}
}

func TestCityRuntimeRunDispatchesOrdersBeforeStartupReconcile(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	od := &recordingOrderDispatcher{}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var started atomic.Bool
	cr, runtimeErr := newCityRuntime(CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			if !od.called.Load() {
				t.Fatal("order dispatch should happen before startup reconcile")
			}
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops: newDrainOps(sp),
		Rec:  events.Discard,
		OnStarted: func() {
			started.Store(true)
			cancel()
		},
		Stdout: io.Discard,
		Stderr: io.Discard,
	})
	if runtimeErr != nil {
		t.Fatalf("building the city runtime: %v", runtimeErr)
	}
	cr.od = od

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)

	cr.run(ctx)

	if !started.Load() {
		t.Fatal("OnStarted was not called")
	}
	if got := od.calls.Load(); got != 1 {
		t.Fatalf("order dispatch calls = %d, want 1", got)
	}
}

func TestCityRuntimeRunStartupOrderDispatchPanicIsRecovered(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	od := &recordingOrderDispatcher{
		onDispatch: func(context.Context, string, time.Time) {
			panic("startup order boom")
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var stderr bytes.Buffer
	var started atomic.Bool
	cr, runtimeErr := newCityRuntime(CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops: newDrainOps(sp),
		Rec:  events.Discard,
		OnStarted: func() {
			started.Store(true)
			cancel()
		},
		Stdout: io.Discard,
		Stderr: &stderr,
	})
	if runtimeErr != nil {
		t.Fatalf("building the city runtime: %v", runtimeErr)
	}
	cr.od = od

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)

	cr.run(ctx)

	if !started.Load() {
		t.Fatal("OnStarted was not called after recovered startup order panic")
	}
	if got := od.calls.Load(); got != 1 {
		t.Fatalf("order dispatch calls = %d, want 1", got)
	}
	if !strings.Contains(stderr.String(), "trigger=startup-orders") {
		t.Fatalf("stderr = %q, want startup-orders panic trigger", stderr.String())
	}
	if !strings.Contains(stderr.String(), "startup order boom") {
		t.Fatalf("stderr = %q, want recovered panic detail", stderr.String())
	}
}

// staleWatchdogPasses are the two reads a stale watchdog pass can make: a fresh
// runtime's first pass reads every not-closed status, and a pass between
// not-closed passes reads only open and in_progress, as most production passes
// do.
var staleWatchdogPasses = []struct {
	name string
	read staleTrackingRead
}{
	{name: "first pass", read: staleTrackingReadNotClosed},
	{name: "30 s pass", read: staleTrackingReadOpenInProgress},
}

// runStaleWatchdogPass runs cr's stale watchdog pass at now, making read. For
// staleTrackingReadOpenInProgress it first records a not-closed pass that
// completed one watchdog interval before now.
func runStaleWatchdogPass(cr *CityRuntime, read staleTrackingRead, now time.Time) {
	if read == staleTrackingReadOpenInProgress {
		cr.scheduleOrderSweepWatchdogNotClosed(now.Add(-orderTrackingSweepWatchdogInterval), true)
	}
	cr.runOrderTrackingSweepWatchdog(cr.cfg, now)
}

func TestOrderTrackingSweepWatchdogClosesAllStaleTracking(t *testing.T) {
	// #2168: the watchdog must clear stale tracking beads for EVERY order, not
	// just order-tracking-sweep's own. The old narrow scope only swept the
	// sweep order's tracking to bootstrap it, relying on order-tracking-sweep
	// to then clean the rest — a single-point-of-failure that jammed every
	// order when slow reconciler cycles kept that one order from firing. The
	// staleAfter cutoff still protects in-flight dispatches regardless of order.
	// Both reads must clear the jam: the 30 s one is what recovers it in
	// minutes rather than at the next not-closed pass.
	for _, pass := range staleWatchdogPasses {
		t.Run(pass.name, func(t *testing.T) {
			store := beads.NewMemStore()
			sweepTracking, err := store.Create(beads.Bead{
				Title:  "order:" + orderTrackingSweepOrder,
				Labels: []string{"order-run:" + orderTrackingSweepOrder, labelOrderTracking},
			})
			if err != nil {
				t.Fatalf("Create(sweep): %v", err)
			}
			mergeTracking, err := store.Create(beads.Bead{
				Title:  "order:pr-merge-queue",
				Labels: []string{"order-run:pr-merge-queue", labelOrderTracking},
			})
			if err != nil {
				t.Fatalf("Create(merge): %v", err)
			}

			cr := &CityRuntime{
				cityName:            "test-city",
				cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
				standaloneCityStore: store,
				stdout:              io.Discard,
				stderr:              io.Discard,
				logPrefix:           "gc test",
			}
			runStaleWatchdogPass(cr, pass.read, time.Now().Add(orderTrackingSweepWatchdogStaleAfter+time.Second))

			gotSweep, err := store.Get(sweepTracking.ID)
			if err != nil {
				t.Fatalf("Get(sweep): %v", err)
			}
			if gotSweep.Status != "closed" {
				t.Fatalf("sweep tracking status = %s, want closed", gotSweep.Status)
			}
			gotMerge, err := store.Get(mergeTracking.ID)
			if err != nil {
				t.Fatalf("Get(merge): %v", err)
			}
			if gotMerge.Status != "closed" {
				t.Fatalf("merge tracking status = %s, want closed (watchdog now sweeps all orders, not just order-tracking-sweep)", gotMerge.Status)
			}
		})
	}
}

// policyWrappedPrimedCache builds the production controller store stack: a
// bead-policy wrapper over a CachingStore fully primed to its live snapshot.
// Order-tracking beads the dispatcher writes through its uncached handle land
// in the backing without the cache observing them, which a bare MemStore
// fixture cannot reproduce.
func policyWrappedPrimedCache(t *testing.T, cfg *config.City) (beads.Store, *beads.MemStore) {
	t.Helper()
	backing := beads.NewMemStore()
	cached := beads.NewCachingStoreForTest(backing, nil)
	if err := cached.Prime(context.Background()); err != nil {
		t.Fatalf("Prime(): %v", err)
	}
	return wrapStoreWithBeadPolicies(cached, cfg), backing
}

// createBehindTheCache writes an open tracking bead straight to the backing and
// proves the wrapped store's snapshot read does not list it.
func createBehindTheCache(t *testing.T, store beads.Store, backing *beads.MemStore, order string) beads.Bead {
	t.Helper()
	b, err := backing.Create(beads.Bead{
		Title:  "order:" + order,
		Labels: []string{"order-run:" + order, labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create(%s): %v", order, err)
	}
	listed, err := store.ListByLabel(labelOrderTracking, 0)
	if err != nil {
		t.Fatalf("ListByLabel(): %v", err)
	}
	for _, l := range listed {
		if l.ID == b.ID {
			t.Fatalf("ListByLabel() listed backing-only bead %s; the fixture no longer serves the cache snapshot", b.ID)
		}
	}
	return b
}

// TestOrderTrackingSweepWatchdogSeesBeadsWrittenBehindTheCache runs the stale
// watchdog over the production store stack: stale tracking beads the cache
// never absorbed, one open and one in_progress, must still be closed by either
// read a pass makes (#5832).
func TestOrderTrackingSweepWatchdogSeesBeadsWrittenBehindTheCache(t *testing.T) {
	for _, pass := range staleWatchdogPasses {
		t.Run(pass.name, func(t *testing.T) {
			cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
			store, backing := policyWrappedPrimedCache(t, cfg)
			open := createBehindTheCache(t, store, backing, "nudge-on-route")
			claimed := createBehindTheCache(t, store, backing, "digest")
			inProgress := "in_progress"
			if err := backing.Update(claimed.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
				t.Fatalf("Update(%s, in_progress): %v", claimed.ID, err)
			}

			cr := &CityRuntime{
				cityName:            "test-city",
				cfg:                 cfg,
				standaloneCityStore: store,
				stdout:              io.Discard,
				stderr:              io.Discard,
				logPrefix:           "gc test",
			}
			runStaleWatchdogPass(cr, pass.read, time.Now().Add(orderTrackingSweepWatchdogStaleAfter+time.Second))

			for _, stale := range []beads.Bead{open, claimed} {
				if got := statusOf(t, backing, stale.ID); got != "closed" {
					t.Errorf("stale tracking %s (%s) status = %s, want closed: the watchdog read a cache snapshot that never contained this bead", stale.ID, stale.Title, got)
				}
			}
		})
	}
}

// TestOrphanedOrderTrackingSweepSeesBeadsWrittenBehindTheCache is the same
// proof for the orphan sweep. The boot path opens its own store, so this drives
// sweepOrphanedOrderTrackingLimit directly over the production store stack to
// pin the reader (#5832).
func TestOrphanedOrderTrackingSweepSeesBeadsWrittenBehindTheCache(t *testing.T) {
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	store, backing := policyWrappedPrimedCache(t, cfg)
	orphan := createBehindTheCache(t, store, backing, orderTrackingSweepOrder)

	if _, err := sweepOrphanedOrderTrackingLimit(store, orderTrackingSweepCloseBudget); err != nil {
		t.Fatalf("sweepOrphanedOrderTrackingLimit(): %v", err)
	}

	got, err := backing.Get(orphan.ID)
	if err != nil {
		t.Fatalf("Get(orphan): %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("orphaned tracking status = %s, want closed: the orphan sweep read a cache snapshot that never contained this bead", got.Status)
	}
}

// TestOrderTrackingSweepsCloseOldestFirstWithinBudget pins WHICH tracking
// beads a budgeted sweep closes: the oldest (CreatedAt ascending, ties by ID),
// whatever order the backing stores them in, so newer beads cannot starve an
// old jam.
func TestOrderTrackingSweepsCloseOldestFirstWithinBudget(t *testing.T) {
	base := time.Now().Add(-time.Hour)
	tracking := func(id string, age time.Duration) beads.Bead {
		return beads.Bead{
			ID:        id,
			Title:     "order:stale",
			Status:    "open",
			Labels:    []string{"order-run:stale", labelOrderTracking},
			CreatedAt: base.Add(age),
		}
	}
	// Stored scrambled; gc-a and gc-b share a CreatedAt.
	seed := func() []beads.Bead {
		return []beads.Bead{
			tracking("gc-e", 4*time.Minute),
			tracking("gc-b", time.Minute),
			tracking("gc-d", 3*time.Minute),
			tracking("gc-a", time.Minute),
			tracking("gc-f", 2*time.Minute),
			tracking("gc-c", 0),
		}
	}
	oldestFirst := []string{"gc-c", "gc-a", "gc-b", "gc-f", "gc-d", "gc-e"}
	if len(oldestFirst) <= orderTrackingSweepCloseBudget {
		t.Fatalf("fixture has %d beads, need more than the close budget %d", len(oldestFirst), orderTrackingSweepCloseBudget)
	}
	assertClosedOldest := func(t *testing.T, store beads.Store) {
		t.Helper()
		for i, id := range oldestFirst {
			got, err := store.Get(id)
			if err != nil {
				t.Fatalf("Get(%s): %v", id, err)
			}
			wantClosed := i < orderTrackingSweepCloseBudget
			if (got.Status == "closed") != wantClosed {
				t.Errorf("%s (oldest-first #%d) status = %s, want closed=%v", id, i, got.Status, wantClosed)
			}
		}
	}

	for _, pass := range staleWatchdogPasses {
		t.Run("stale watchdog/"+pass.name, func(t *testing.T) {
			store := beads.NewMemStoreFrom(len(oldestFirst), seed(), nil)
			cr := &CityRuntime{
				cityName:            "test-city",
				cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
				standaloneCityStore: store,
				stdout:              io.Discard,
				stderr:              io.Discard,
				logPrefix:           "gc test",
			}
			runStaleWatchdogPass(cr, pass.read, time.Now().Add(orderTrackingSweepWatchdogStaleAfter+time.Second))
			assertClosedOldest(t, store)
		})
	}

	t.Run("orphan sweep", func(t *testing.T) {
		store := beads.NewMemStoreFrom(len(oldestFirst), seed(), nil)
		if _, err := sweepOrphanedOrderTrackingLimit(store, orderTrackingSweepCloseBudget); err != nil {
			t.Fatalf("sweepOrphanedOrderTrackingLimit(): %v", err)
		}
		assertClosedOldest(t, store)
	})
}

// TestOnDemandSweepReleasesAnOrderItsParkedTrackingBeadHolds: a tracking bead
// parked by hand (blocked here) holds its order, because the strict open-work
// gate counts every not-closed tracking bead. A 30 s watchdog pass between its
// not-closed passes reads only open and in_progress beads, so it leaves the
// parked one. The on-demand sweep (gc order sweep-tracking, which the core
// order-tracking-sweep order runs every minute) reads every not-closed status,
// so it closes the bead once it is stale and the order dispatches again with no
// restart.
func TestOnDemandSweepReleasesAnOrderItsParkedTrackingBeadHolds(t *testing.T) {
	const order = "parked-order"
	store := beads.NewMemStore()
	parked, err := store.Create(beads.Bead{
		Title:  "order:" + order,
		Labels: []string{"order-run:" + order, labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create(tracking): %v", err)
	}
	blocked := "blocked"
	if err := store.Update(parked.ID, beads.UpdateOpts{Status: &blocked}); err != nil {
		t.Fatalf("Update(%s, blocked): %v", parked.ID, err)
	}

	runs := 0
	execRun := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		runs++
		return nil, nil
	}
	dispatcher := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:     order,
		Trigger:  "cooldown",
		Interval: "1s",
		Exec:     "scripts/run.sh",
	}}, store, nil, execRun, nil)
	cityPath := t.TempDir()
	dispatch := func(now time.Time) {
		dispatcher.dispatch(context.Background(), cityPath, now)
		dispatcher.drain(context.Background())
	}

	// Past both the watchdog's and the on-demand sweep's stale cutoffs.
	now := parked.CreatedAt.Add(time.Hour)
	dispatch(now)
	if runs != 0 {
		t.Fatalf("order ran %d time(s) while its parked tracking bead held the gate, want 0", runs)
	}

	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 cfg,
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	runStaleWatchdogPass(cr, staleTrackingReadOpenInProgress, now)
	if got := statusOf(t, store, parked.ID); got != blocked {
		t.Fatalf("parked tracking status after the watchdog = %q, want %q: the 30 s read must stay bounded to open and in_progress", got, blocked)
	}

	result, err := sweepStaleOrderTrackingAcrossStores([]beads.Store{store}, nil, now, defaultOrderTrackingSweepStaleAfter, nil, false)
	if err != nil {
		t.Fatalf("sweepStaleOrderTrackingAcrossStores(): %v", err)
	}
	if result.trackingClosed != 1 || statusOf(t, store, parked.ID) != "closed" {
		t.Fatalf("on-demand sweep closed %d tracking bead(s) and left %s %q, want the parked bead closed", result.trackingClosed, parked.ID, statusOf(t, store, parked.ID))
	}

	dispatch(now.Add(time.Minute))
	if runs != 1 {
		t.Fatalf("order ran %d time(s) after the on-demand sweep closed its parked tracking bead, want 1", runs)
	}
}

// TestOrderTrackingSweepWatchdogReleasesTheSweepOrdersOwnParkedTrackingBead: a
// tracking bead of order-tracking-sweep itself, parked by hand (deferred here),
// holds that order's strict gate, so the on-demand sweep the order runs never
// fires to release it. The controller watchdog releases it with no restart.
// Its 30 s passes read only open and in_progress beads and leave it, even past
// their stale cutoff. The pass orderTrackingSweepWatchdogNotClosedInterval
// after its last not-closed read reads every not-closed status and closes it,
// and the order then dispatches again.
func TestOrderTrackingSweepWatchdogReleasesTheSweepOrdersOwnParkedTrackingBead(t *testing.T) {
	store := beads.NewMemStore()
	parked, err := store.Create(beads.Bead{
		Title:  "order:" + orderTrackingSweepOrder,
		Labels: []string{"order-run:" + orderTrackingSweepOrder, labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create(tracking): %v", err)
	}
	deferred := "deferred"
	if err := store.Update(parked.ID, beads.UpdateOpts{Status: &deferred}); err != nil {
		t.Fatalf("Update(%s, deferred): %v", parked.ID, err)
	}

	runs := 0
	execRun := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		runs++
		return nil, nil
	}
	dispatcher := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:     orderTrackingSweepOrder,
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "gc order sweep-tracking --stale-after 10m --quiet --confirm",
	}}, store, nil, execRun, nil)
	cityPath := t.TempDir()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 cfg,
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	// One orders pass: the watchdog, then dispatch, as the orders lane runs them.
	pass := func(now time.Time) {
		cr.runOrderTrackingSweepWatchdog(cfg, now)
		dispatcher.dispatch(context.Background(), cityPath, now)
		dispatcher.drain(context.Background())
	}

	// The first pass reads every not-closed status, before the bead is stale.
	start := parked.CreatedAt
	notClosedAt := start.Add(orderTrackingSweepWatchdogNotClosedInterval)
	for now := start; now.Before(notClosedAt); now = now.Add(orderTrackingSweepWatchdogInterval) {
		pass(now)
		if got := statusOf(t, store, parked.ID); got != deferred {
			t.Fatalf("parked tracking status after the pass at +%s = %q, want %q: a 30 s pass must read only open and in_progress", now.Sub(start), got, deferred)
		}
	}
	if runs != 0 {
		t.Fatalf("%s ran %d time(s) while its own parked tracking bead held its gate, want 0", orderTrackingSweepOrder, runs)
	}

	pass(notClosedAt)
	if got := statusOf(t, store, parked.ID); got != "closed" {
		t.Fatalf("parked tracking status after the pass at +%s = %q, want closed: the watchdog's not-closed pass must release it with no restart", notClosedAt.Sub(start), got)
	}
	if runs != 1 {
		t.Fatalf("%s ran %d time(s) after the watchdog closed its parked tracking bead, want 1", orderTrackingSweepOrder, runs)
	}
}

// TestOrderTrackingSweepWatchdogFirstPassReleasesAParkedRigTrackingBead: the
// watchdog's first pass after a start reads every not-closed status in every
// store it sweeps, so a restart releases a stale tracking bead parked by hand
// in a rig store, which the boot orphan sweep never reads.
func TestOrderTrackingSweepWatchdogFirstPassReleasesAParkedRigTrackingBead(t *testing.T) {
	const scoped = "digest:rig:frontend"
	rigStore := beads.NewMemStore()
	parked, err := rigStore.Create(beads.Bead{
		Title:  "order:" + scoped,
		Labels: []string{"order-run:" + scoped, labelOrderTracking},
	})
	if err != nil {
		t.Fatalf("Create(rig tracking): %v", err)
	}
	blocked := "blocked"
	if err := rigStore.Update(parked.ID, beads.UpdateOpts{Status: &blocked}); err != nil {
		t.Fatalf("Update(%s, blocked): %v", parked.ID, err)
	}

	cityPath := t.TempDir()
	cr := &CityRuntime{
		cityPath:            cityPath,
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}, Rigs: []config.Rig{{Name: "frontend", Path: filepath.Join(cityPath, "frontend")}}},
		standaloneCityStore: beads.NewMemStore(),
		standaloneRigStores: map[string]beads.Store{"frontend": rigStore},
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	cr.runOrderTrackingSweepWatchdog(cr.cfg, parked.CreatedAt.Add(orderTrackingSweepWatchdogStaleAfter+time.Second))
	if got := statusOf(t, rigStore, parked.ID); got != "closed" {
		t.Fatalf("parked rig tracking status after the watchdog's first pass = %q, want closed: the first pass after a start must read every not-closed status", got)
	}
}

// notClosedListStore counts the stale sweeps' not-closed reads, the
// order-tracking Lists that name no status, and fails them while failing is
// set. Every other read is the MemStore's.
type notClosedListStore struct {
	*beads.MemStore
	failing        bool
	notClosedReads int
}

func (s *notClosedListStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label == labelOrderTracking && query.Status == "" {
		s.notClosedReads++
		if s.failing {
			return nil, errors.New("not-closed order-tracking list unavailable")
		}
	}
	return s.MemStore.List(query)
}

// TestOrderTrackingSweepWatchdogRetriesAnIncompleteNotClosedPass: a
// not-closed pass that does not reach a store must not use up the slot that
// releases a tracking bead parked by hand there. The first pass after a start
// misses the rig store holding one, in each way a pass can miss a store, and
// the next pass, one watchdog interval later, reads every not-closed status
// again and closes the parked bead.
func TestOrderTrackingSweepWatchdogRetriesAnIncompleteNotClosedPass(t *testing.T) {
	cases := []struct {
		name string
		// miss makes the first pass miss rigStore. It returns the rig stores
		// the runtime holds, and heal, which lets the next pass reach rigStore.
		miss func(t *testing.T, cityStore, rigStore *beads.MemStore) (rigStores map[string]beads.Store, heal func())
	}{
		{
			name: "its not-closed list fails",
			miss: func(_ *testing.T, _, rigStore *beads.MemStore) (map[string]beads.Store, func()) {
				failing := &notClosedListStore{MemStore: rigStore, failing: true}
				return map[string]beads.Store{"frontend": failing}, func() { failing.failing = false }
			},
		},
		{
			name: "it does not open",
			miss: func(t *testing.T, _, rigStore *beads.MemStore) (map[string]beads.Store, func()) {
				opens := false
				prev := newCityRuntimeOpenSweepStore
				newCityRuntimeOpenSweepStore = func(scopeRoot, _ string) (beads.Store, error) {
					if !opens {
						return nil, fmt.Errorf("opening %s: store not ready", scopeRoot)
					}
					return rigStore, nil
				}
				t.Cleanup(func() { newCityRuntimeOpenSweepStore = prev })
				return map[string]beads.Store{}, func() { opens = true }
			},
		},
		{
			name: "the close budget runs out before it",
			miss: func(t *testing.T, cityStore, rigStore *beads.MemStore) (map[string]beads.Store, func()) {
				for i := range orderTrackingSweepCloseBudget {
					if _, err := cityStore.Create(beads.Bead{
						Title:  fmt.Sprintf("order:jam-%d", i),
						Labels: []string{fmt.Sprintf("order-run:jam-%d", i), labelOrderTracking},
					}); err != nil {
						t.Fatalf("Create(jam-%d): %v", i, err)
					}
				}
				return map[string]beads.Store{"frontend": rigStore}, func() {}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const scoped = "digest:rig:frontend"
			cityStore := beads.NewMemStore()
			rigStore := beads.NewMemStore()
			parked, err := rigStore.Create(beads.Bead{
				Title:  "order:" + scoped,
				Labels: []string{"order-run:" + scoped, labelOrderTracking},
			})
			if err != nil {
				t.Fatalf("Create(rig tracking): %v", err)
			}
			blocked := "blocked"
			if err := rigStore.Update(parked.ID, beads.UpdateOpts{Status: &blocked}); err != nil {
				t.Fatalf("Update(%s, blocked): %v", parked.ID, err)
			}
			rigStores, heal := tc.miss(t, cityStore, rigStore)

			cityPath := t.TempDir()
			cr := &CityRuntime{
				cityPath:            cityPath,
				cityName:            "test-city",
				cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}, Rigs: []config.Rig{{Name: "frontend", Path: filepath.Join(cityPath, "frontend")}}},
				standaloneCityStore: cityStore,
				standaloneRigStores: rigStores,
				stdout:              io.Discard,
				stderr:              io.Discard,
				logPrefix:           "gc test",
			}
			now := parked.CreatedAt.Add(orderTrackingSweepWatchdogStaleAfter + time.Second)
			cr.runOrderTrackingSweepWatchdog(cr.cfg, now)
			if got := statusOf(t, rigStore, parked.ID); got != blocked {
				t.Fatalf("parked rig tracking status after the first pass = %q, want %q: the first pass must miss the rig store", got, blocked)
			}

			heal()
			cr.runOrderTrackingSweepWatchdog(cr.cfg, now.Add(orderTrackingSweepWatchdogInterval))
			if got := statusOf(t, rigStore, parked.ID); got != "closed" {
				t.Fatalf("parked rig tracking status after the next pass = %q, want closed: an incomplete not-closed pass must be retried on the next pass, not %s later", got, orderTrackingSweepWatchdogNotClosedInterval)
			}
		})
	}
}

// TestOrderTrackingSweepWatchdogBacksOffAFailingNotClosedPass pins when the
// stale watchdog retries a not-closed read that keeps failing: on the next
// pass, then after a wait that doubles with each failure in a row, up to
// orderTrackingSweepWatchdogNotClosedInterval, so a broken store does not make
// every pass decode closed history. A pass that completes waits the whole
// interval and resets the backoff.
func TestOrderTrackingSweepWatchdogBacksOffAFailingNotClosedPass(t *testing.T) {
	store := &notClosedListStore{MemStore: beads.NewMemStore()}
	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	// The store fails every not-closed read except in [answersFrom, failsAgainAt).
	start := time.Now()
	answersFrom := start.Add(26 * time.Minute)
	failsAgainAt := start.Add(45 * time.Minute)
	var reads []time.Duration
	for now := start; !now.After(start.Add(46 * time.Minute)); now = now.Add(orderTrackingSweepWatchdogInterval) {
		store.failing = now.Before(answersFrom) || !now.Before(failsAgainAt)
		before := store.notClosedReads
		cr.runOrderTrackingSweepWatchdog(cr.cfg, now)
		if store.notClosedReads != before {
			reads = append(reads, now.Sub(start))
		}
	}
	want := []time.Duration{
		0,                               // the first pass: fails
		30 * time.Second,                // the next pass: fails
		90 * time.Second,                // 1m later: fails
		3*time.Minute + 30*time.Second,  // 2m later: fails
		7*time.Minute + 30*time.Second,  // 4m later: fails
		15*time.Minute + 30*time.Second, // 8m later: fails
		25*time.Minute + 30*time.Second, // 10m later, the cap: fails
		35*time.Minute + 30*time.Second, // 10m later: completes
		45*time.Minute + 30*time.Second, // the whole interval later: fails
		46 * time.Minute,                // reset: the next pass
	}
	if !slices.Equal(reads, want) {
		t.Fatalf("not-closed reads at %v after start, want %v", reads, want)
	}
}

func TestOrderTrackingSweepWatchdogUsesCloseBudget(t *testing.T) {
	store := beads.NewMemStore()
	ids := make([]string, 0, orderTrackingSweepCloseBudget+1)
	for i := range orderTrackingSweepCloseBudget + 1 {
		b, err := store.Create(beads.Bead{
			Title:     fmt.Sprintf("order:stale-%d", i),
			Labels:    []string{fmt.Sprintf("order-run:stale-%d", i), labelOrderTracking},
			Ephemeral: true,
		})
		if err != nil {
			t.Fatalf("Create(stale-%d): %v", i, err)
		}
		ids = append(ids, b.ID)
	}

	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	cr.runOrderTrackingSweepWatchdog(cr.cfg, time.Now().Add(orderTrackingSweepWatchdogStaleAfter+time.Second))

	closed := 0
	for _, id := range ids {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if got.Status == "closed" {
			closed++
		}
	}
	if closed != orderTrackingSweepCloseBudget {
		t.Fatalf("closed = %d, want %d", closed, orderTrackingSweepCloseBudget)
	}
}

func TestOrderTrackingSweepWatchdogAllowsSweepOrderToCleanStaleTracking(t *testing.T) {
	store := beads.NewMemStore()
	sweepTracking, err := store.Create(beads.Bead{
		Title:     "order:" + orderTrackingSweepOrder,
		Labels:    []string{"order-run:" + orderTrackingSweepOrder, labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(sweep): %v", err)
	}
	staleMerge, err := store.Create(beads.Bead{
		Title:     "order:pr-merge-queue",
		Labels:    []string{"order-run:pr-merge-queue", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(stale merge): %v", err)
	}

	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	cr.runOrderTrackingSweepWatchdog(cr.cfg, sweepTracking.CreatedAt.Add(orderTrackingSweepWatchdogStaleAfter+time.Second))

	if got, err := store.Get(sweepTracking.ID); err != nil {
		t.Fatalf("Get(sweep): %v", err)
	} else if got.Status != "closed" {
		t.Fatalf("sweep tracking status = %s, want closed before dispatch", got.Status)
	}

	time.Sleep(75 * time.Millisecond)
	freshMerge, err := store.Create(beads.Bead{
		Title:     "order:pr-merge-queue",
		Labels:    []string{"order-run:pr-merge-queue", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(fresh merge): %v", err)
	}

	execRan := false
	fakeExec := func(context.Context, string, string, []string) ([]byte, error) {
		execRan = true
		_, err := sweepStaleOrderTrackingAcrossStores(
			[]beads.Store{store},
			nil,
			freshMerge.CreatedAt.Add(25*time.Millisecond),
			50*time.Millisecond,
			nil,
			false,
		)
		return nil, err
	}
	ad := buildOrderDispatcherFromListExec([]orders.Order{{
		Name:     orderTrackingSweepOrder,
		Trigger:  "cooldown",
		Interval: "1ms",
		Exec:     "gc order sweep-tracking",
	}}, store, nil, fakeExec, nil)

	ad.dispatch(context.Background(), t.TempDir(), time.Now().Add(time.Hour))
	ad.drain(context.Background())
	if !execRan {
		t.Fatal("sweep order did not dispatch after watchdog closed its stale tracking bead")
	}

	gotStale, err := store.Get(staleMerge.ID)
	if err != nil {
		t.Fatalf("Get(stale merge): %v", err)
	}
	if gotStale.Status != "closed" {
		t.Fatalf("stale merge tracking status = %s, want closed", gotStale.Status)
	}
	gotFresh, err := store.Get(freshMerge.ID)
	if err != nil {
		t.Fatalf("Get(fresh merge): %v", err)
	}
	if gotFresh.Status != "open" {
		t.Fatalf("fresh merge tracking status = %s, want open", gotFresh.Status)
	}
}

func TestOrderTrackingSweepWatchdogClosesRigStoreSweepTracking(t *testing.T) {
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	rigSweepTracking, err := rigStore.Create(beads.Bead{
		Title:     "order:" + orderTrackingSweepOrder + ":rig:frontend",
		Labels:    []string{"order-run:" + orderTrackingSweepOrder + ":rig:frontend", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(rig sweep): %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	freshRigSweepTracking, err := rigStore.Create(beads.Bead{
		Title:     "order:" + orderTrackingSweepOrder + ":rig:frontend",
		Labels:    []string{"order-run:" + orderTrackingSweepOrder + ":rig:frontend", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(fresh rig sweep): %v", err)
	}
	cityTracking, err := cityStore.Create(beads.Bead{
		Title:     "order:pr-merge-queue",
		Labels:    []string{"order-run:pr-merge-queue", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(city unrelated): %v", err)
	}

	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "frontend")
	cr := &CityRuntime{
		cityPath:            cityPath,
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}, Rigs: []config.Rig{{Name: "frontend", Path: rigPath}}},
		standaloneCityStore: cityStore,
		standaloneRigStores: map[string]beads.Store{"frontend": rigStore},
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	cr.runOrderTrackingSweepWatchdog(cr.cfg, rigSweepTracking.CreatedAt.Add(orderTrackingSweepWatchdogStaleAfter+time.Millisecond))

	gotRig, err := rigStore.Get(rigSweepTracking.ID)
	if err != nil {
		t.Fatalf("Get(rig sweep): %v", err)
	}
	if gotRig.Status != "closed" {
		t.Fatalf("rig sweep tracking status = %s, want closed", gotRig.Status)
	}
	gotFresh, err := rigStore.Get(freshRigSweepTracking.ID)
	if err != nil {
		t.Fatalf("Get(fresh rig sweep): %v", err)
	}
	if gotFresh.Status != "open" {
		t.Fatalf("fresh rig sweep tracking status = %s, want open", gotFresh.Status)
	}
	gotCity, err := cityStore.Get(cityTracking.ID)
	if err != nil {
		t.Fatalf("Get(city unrelated): %v", err)
	}
	if gotCity.Status != "open" {
		t.Fatalf("city unrelated tracking status = %s, want open", gotCity.Status)
	}
}

func TestOrderTrackingSweepWatchdogFallsBackToConfiguredRigStore(t *testing.T) {
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	citySweepTracking, err := cityStore.Create(beads.Bead{
		Title:     "order:" + orderTrackingSweepOrder,
		Labels:    []string{"order-run:" + orderTrackingSweepOrder, labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(city sweep): %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	rigSweepTracking, err := rigStore.Create(beads.Bead{
		Title:     "order:" + orderTrackingSweepOrder + ":rig:frontend",
		Labels:    []string{"order-run:" + orderTrackingSweepOrder + ":rig:frontend", labelOrderTracking},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatalf("Create(rig sweep): %v", err)
	}
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "frontend")
	prevOpenSweepStore := newCityRuntimeOpenSweepStore
	newCityRuntimeOpenSweepStore = func(scopeRoot, gotCityPath string) (beads.Store, error) {
		if gotCityPath != cityPath {
			return nil, fmt.Errorf("city path = %q, want %q", gotCityPath, cityPath)
		}
		switch filepath.Clean(scopeRoot) {
		case filepath.Clean(cityPath):
			return cityStore, nil
		case filepath.Clean(rigPath):
			return rigStore, nil
		default:
			return nil, fmt.Errorf("unexpected store path %q", scopeRoot)
		}
	}
	t.Cleanup(func() {
		newCityRuntimeOpenSweepStore = prevOpenSweepStore
	})

	cr := &CityRuntime{
		cityPath:            cityPath,
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}, Rigs: []config.Rig{{Name: "frontend", Path: rigPath}}},
		standaloneCityStore: cityStore,
		standaloneRigStores: map[string]beads.Store{},
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	cr.runOrderTrackingSweepWatchdog(cr.cfg, rigSweepTracking.CreatedAt.Add(orderTrackingSweepWatchdogStaleAfter+time.Millisecond))

	gotRig, err := rigStore.Get(rigSweepTracking.ID)
	if err != nil {
		t.Fatalf("Get(rig sweep): %v", err)
	}
	if gotRig.Status != "closed" {
		t.Fatalf("rig sweep tracking status = %s, want closed", gotRig.Status)
	}
	gotCity, err := cityStore.Get(citySweepTracking.ID)
	if err != nil {
		t.Fatalf("Get(city sweep): %v", err)
	}
	if gotCity.Status != "closed" {
		t.Fatalf("city sweep tracking status = %s, want closed", gotCity.Status)
	}
}

func TestCityRuntimeDemandSnapshotCachesCustomDemandCommands(t *testing.T) {
	cases := []struct {
		name       string
		agent      config.Agent
		wantBuilds int
	}{
		{
			// scale_check disables the event-backed cache, but consecutive
			// patrol ticks within scaleCheckDemandMinInterval are throttled to
			// a single rebuild. See TestCityRuntimeDemandSnapshotThrottlesScaleCheckPatrolReeval
			// for the full cadence (interval elapse + poke) semantics.
			name: "custom scale_check",
			agent: config.Agent{
				Name:       "worker",
				ScaleCheck: "test -f external-queue && echo 1 || echo 0",
			},
			wantBuilds: 1,
		},
		{
			name: "custom work_query",
			agent: config.Agent{
				Name:      "worker",
				WorkQuery: "gh issue list --json number --limit 1",
			},
			wantBuilds: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buildCalls := 0
			cr := &CityRuntime{
				cityName: "test-city",
				cityPath: t.TempDir(),
				cfg: &config.City{
					Workspace: config.Workspace{Name: "test-city"},
					Agents:    []config.Agent{tc.agent},
				},
				cs: &controllerState{
					eventProv: events.NewFake(),
				},
				stderr: io.Discard,
			}
			cr.buildFnWithSessionBeads = func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult {
				buildCalls++
				return DesiredStateResult{State: map[string]TemplateParams{}}
			}

			sessionBeads := newSessionBeadSnapshot(nil)
			_ = cr.loadDemandSnapshot(sessionBeads, nil, "patrol", false)
			_ = cr.loadDemandSnapshot(sessionBeads, nil, "patrol", false)

			if buildCalls != tc.wantBuilds {
				t.Fatalf("buildDesiredState call count = %d, want %d", buildCalls, tc.wantBuilds)
			}
		})
	}
}

func TestCityRuntimeDemandSnapshotThrottlesScaleCheckPatrolReeval(t *testing.T) {
	buildCalls := 0
	cr := &CityRuntime{
		cityName: "test-city",
		cityPath: t.TempDir(),
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
			Agents: []config.Agent{{
				Name:       "polecat",
				ScaleCheck: "printf 0",
			}},
		},
		cs: &controllerState{
			eventProv: events.NewFake(),
		},
		stderr: io.Discard,
	}
	cr.buildFnWithSessionBeads = func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult {
		buildCalls++
		return DesiredStateResult{State: map[string]TemplateParams{}}
	}

	// Sanity: scale_check disables the event-backed cache.
	if cr.demandSnapshotsEnabled() {
		t.Fatal("demand snapshots must be disabled when an agent configures scale_check")
	}

	sessionBeads := newSessionBeadSnapshot(nil)

	// First patrol builds; a second immediate patrol is throttled.
	_ = cr.loadDemandSnapshot(sessionBeads, nil, "patrol", false)
	_ = cr.loadDemandSnapshot(sessionBeads, nil, "patrol", false)
	if buildCalls != 1 {
		t.Fatalf("buildDesiredState calls after two immediate patrols = %d, want 1 (throttled)", buildCalls)
	}

	// Once the floor elapses, the next patrol re-runs the probe.
	cr.demandSnapshot.createdAt = time.Now().Add(-2 * scaleCheckDemandMinInterval)
	_ = cr.loadDemandSnapshot(sessionBeads, nil, "patrol", false)
	if buildCalls != 2 {
		t.Fatalf("buildDesiredState calls after interval elapsed = %d, want 2", buildCalls)
	}

	// Non-patrol triggers (routed-work pokes/events) bypass the floor so pools
	// wake immediately, even within the throttle window.
	_ = cr.loadDemandSnapshot(sessionBeads, nil, "poke", false)
	if buildCalls != 3 {
		t.Fatalf("buildDesiredState calls after poke = %d, want 3 (event-driven wake must bypass throttle)", buildCalls)
	}

	// A session change within the window also forces an immediate rebuild.
	changed := newSessionBeadSnapshot([]beads.Bead{{
		ID:       "bead-1",
		Status:   "open",
		Metadata: map[string]string{"session_name": "polecat-1", "template": "polecat", "state": "active"},
	}})
	_ = cr.loadDemandSnapshot(changed, nil, "patrol", false)
	if buildCalls != 4 {
		t.Fatalf("buildDesiredState calls after session change = %d, want 4", buildCalls)
	}
}

func TestCityRuntimeDemandSnapshotDoesNotRunControllerWorkQuery(t *testing.T) {
	cr := &CityRuntime{
		cityName: "test-city",
		cityPath: t.TempDir(),
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
			Agents: []config.Agent{{
				Name:      "worker",
				WorkQuery: `printf '[{"id":"work-1"}]'`,
			}},
		},
		cs: &controllerState{
			eventProv: events.NewFake(),
		},
		stderr: io.Discard,
	}
	cr.buildFnWithSessionBeads = func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult {
		return DesiredStateResult{State: map[string]TemplateParams{}}
	}

	snapshot := cr.loadDemandSnapshot(newSessionBeadSnapshot(nil), nil, "patrol", false)

	if len(snapshot.result.WorkSet) != 0 {
		t.Fatalf("WorkSet = %#v, want empty; controller demand must not run work_query", snapshot.result.WorkSet)
	}
}

func TestCityRuntimeDemandSnapshotReplaysACPRoutesOnCacheHit(t *testing.T) {
	defaultSP := runtime.NewFake()
	acpSP := runtime.NewFake()
	sp := sessionauto.New(defaultSP, acpSP)
	cr := &CityRuntime{
		cityName: "test-city",
		cityPath: t.TempDir(),
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
		},
		sp: sp,
		cs: &controllerState{
			eventProv: events.NewFake(),
		},
		stderr: io.Discard,
	}
	cr.demandSnapshot = &runtimeDemandSnapshot{
		createdAt:              time.Now(),
		sessionFingerprint:     sessionBeadSnapshotFingerprint(nil),
		readyDemandFingerprint: cr.readyDemandSnapshotFingerprint(nil),
		result: DesiredStateResult{State: map[string]TemplateParams{
			"headless-agent": {
				SessionName: "headless-agent",
				IsACP:       true,
			},
		}},
	}

	_ = cr.loadDemandSnapshot(nil, nil, "patrol", false)

	if err := sp.Attach("headless-agent"); err == nil || !strings.Contains(err.Error(), "ACP transport") {
		t.Fatalf("Attach(headless-agent) error = %v, want ACP transport route", err)
	}
}

func TestCityRuntimeReadyDemandFingerprintLogsStableStoreError(t *testing.T) {
	var logBuf bytes.Buffer
	oldLogOutput := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(oldLogOutput) })

	store := &readyFailStore{Store: beads.NewMemStore()}
	cr := &CityRuntime{
		cityName: "test-city",
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
		},
		cs: &controllerState{
			cityName:      "test-city",
			cityBeadStore: store,
			eventProv:     events.NewFake(),
		},
		stderr: io.Discard,
	}

	first := cr.readyDemandSnapshotFingerprint(nil)
	second := cr.readyDemandSnapshotFingerprint(nil)

	if first != second {
		t.Fatalf("readyDemandSnapshotFingerprint changed across stable store errors: %q != %q", first, second)
	}
	if store.readyCalls != 2 {
		t.Fatalf("Ready calls = %d, want 2", store.readyCalls)
	}
	if got := logBuf.String(); !strings.Contains(got, "readyDemandSnapshotFingerprint: store test-city: backing ready should not be used") {
		t.Fatalf("log output = %q, want readyDemandSnapshotFingerprint store error", got)
	}
}

func TestCityRuntimeDemandSnapshotPokeDoesNotScanReadyFingerprint(t *testing.T) {
	store := &readyFailStore{Store: beads.NewMemStore()}
	buildCalls := 0
	cr := &CityRuntime{
		cityName: "test-city",
		cityPath: t.TempDir(),
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
		},
		cs: &controllerState{
			cityName:      "test-city",
			cityBeadStore: store,
			eventProv:     events.NewFake(),
		},
		stderr: io.Discard,
	}
	cr.buildFnWithSessionBeads = func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult {
		buildCalls++
		return DesiredStateResult{State: map[string]TemplateParams{}}
	}

	_ = cr.loadDemandSnapshot(newSessionBeadSnapshot(nil), nil, "poke", false)

	if buildCalls != 1 {
		t.Fatalf("buildDesiredState calls = %d, want 1", buildCalls)
	}
	if store.readyCalls != 0 {
		t.Fatalf("Ready calls = %d, want 0 for forced non-patrol rebuild", store.readyCalls)
	}
}

// Pool session beads in the "creating" window (tmux not yet up, work not yet
// assigned) must not be swept. Otherwise the sweep runs on the same tick the
// pool creates the bead, observes zero assigned work, and closes it — the
// pool re-spawns on the next tick, same fate, and the pool spins forever
// without a session reaching the ready state.
func TestSweepUndesiredPoolSessionBeads_SkipsCreatingState(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "creating",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 — creating state must be preserved", closed)
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("bead in creating state was swept closed: %+v", got)
	}
}

// Age grace period: pool session beads that have moved past "creating" but
// are still younger than staleCreatingStateTimeout must not be swept. The
// tmux wake pipeline and work assignment happen across multiple ticks after
// state=creation_complete is set; sweeping in that window causes the same
// spin as sweeping during creation.
func TestSweepUndesiredPoolSessionBeads_SkipsRecentlyCreated(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-recent",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			// Post-creating: state/state_reason are advanced but last_woke
			// hasn't landed yet. The real-world state observed as being
			// swept incorrectly.
			"state":                "active",
			"state_reason":         "creation_complete",
			"creation_complete_at": time.Now().UTC().Format(time.RFC3339),
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 — bead within staleCreatingStateTimeout window must survive", closed)
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("recently-created post-creating bead was swept: %+v", got)
	}
}

// Stale creating-state beads (CreatedAt older than staleCreatingStateTimeout)
// MUST be sweepable. Without this, a bead wedged in `creating` past the
// timeout would be permanently immune from this sweep path, breaking the
// symmetry with sessionStartRequested.
func TestSweepUndesiredPoolSessionBeads_SweepsStaleCreatingState(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-stale",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "creating",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	bead.CreatedAt = time.Now().Add(-2 * time.Minute)
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 1 {
		t.Fatalf("closed = %d, want 1 — stale creating bead must be sweepable", closed)
	}
}

// Stale post-creating beads (state=active,
// creation_complete_at older than postCreateProtectionTimeout) MUST be
// sweepable. Without this, the grace window would never expire.
func TestSweepUndesiredPoolSessionBeads_SweepsLongStuckActiveWithoutWake(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-stale-active",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
			"state_reason":         "creation_complete",
			"creation_complete_at": time.Now().Add(-3 * time.Minute).UTC().Format(time.RFC3339),
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 1 {
		t.Fatalf("closed = %d, want 1 — bead beyond postCreateProtectionTimeout must be sweepable", closed)
	}
}

func TestSweepUndesiredPoolSessionBeads_SkipsRecentCreationCompleteAfterWakeRecorded(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-recent-awake",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "awake",
			"state_reason":         "creation_complete",
			"creation_complete_at": time.Now().Add(-70 * time.Second).UTC().Format(time.RFC3339),
			"last_woke_at":         time.Now().Add(-80 * time.Second).UTC().Format(time.RFC3339),
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 — bead within postCreateProtectionTimeout must survive even after wake bookkeeping lands", closed)
	}
}

// Missing creation_complete_at (older beads predating the per-start marker,
// or beads produced by paths that don't stamp the marker) MUST be sweepable
// rather than protected indefinitely.
func TestSweepUndesiredPoolSessionBeads_SweepsActiveWithoutCreationCompleteAt(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-no-marker",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
			"state_reason":         "creation_complete",
			// creation_complete_at intentionally absent.
			"continuation_epoch": "1",
			"generation":         "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 1 {
		t.Fatalf("closed = %d, want 1 — bead without creation_complete_at must be sweepable", closed)
	}
}

// The reconciler's healStatePatch rewrites a live bead from state=active
// to state=awake (session_reconcile.go). "awake" is semantically
// equivalent to "active" in this codebase, and both must receive the
// same post-create sweep protection — otherwise the same spin loop
// reopens on the alias path.
func TestSweepUndesiredPoolSessionBeads_SkipsAwakeStateInPreWakeWindow(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-awake",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			// healStatePatch rewrote state=active → state=awake while the
			// runtime was alive; the pre-wake condition is preserved
			// because last_woke_at has not yet landed (or was cleared).
			"state":                "awake",
			"state_reason":         "creation_complete",
			"creation_complete_at": time.Now().UTC().Format(time.RFC3339),
			"last_woke_at":         "",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 — state=awake in pre-wake window must receive same protection as state=active", closed)
	}
}

// Recovery of an already-active bead (recoverRunningPendingCreate path:
// state=active + pending_create_claim=true + alive runtime) must produce
// a fresh creation_complete_at so the healed bead stays protected in the
// pre-wake window on the following tick. This test asserts the sweep's
// side of that contract — a state=active bead with a fresh
// creation_complete_at and empty last_woke_at survives the sweep.
func TestSweepUndesiredPoolSessionBeads_SkipsRecoveredActiveBead(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-recovered",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			// Post-recovery shape: state was already active, recovery just
			// cleared pending_create_claim and stamped a fresh marker.
			"state":                "active",
			"state_reason":         "creation_complete",
			"creation_complete_at": time.Now().UTC().Format(time.RFC3339),
			"last_woke_at":         "",
			// Historical counters survive recovery.
			"wake_attempts":      "1",
			"continuation_epoch": "1",
			"generation":         "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 — recovered active bead with fresh marker must survive pre-wake", closed)
	}
}

// Crashed-then-recently-restarted beads: wake_attempts/churn_count are
// preserved across a successful restart (CommitStartedPatch does not reset
// them), so the post-create guard CANNOT be keyed on those counters or a
// legitimate restart after a prior crash would fall into the same spin
// loop. Gating on a fresh creation_complete_at lets a just-restarted bead
// survive the pre-wake window even when its historical counters are
// non-zero.
func TestSweepUndesiredPoolSessionBeads_SkipsFreshRestartAfterPriorCrash(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-restart-after-crash",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			// Just-restarted after a prior crash: state transitioned back
			// to active with a fresh creation_complete_at, but historical
			// failure counters remain because clearWakeFailures only fires
			// after the session is stable-long-enough.
			"state":                "active",
			"state_reason":         "creation_complete",
			"creation_complete_at": time.Now().UTC().Format(time.RFC3339),
			"wake_attempts":        "2",
			"churn_count":          "1",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 — fresh restart after prior crash must survive the pre-wake window", closed)
	}
}

// Crashed beads (state=active, last_woke_at="" cleared by checkStability,
// creation_complete_at stale because the last successful start was long
// ago) MUST be sweepable. checkStability/checkChurn/start-failure do not
// touch creation_complete_at, so an old marker is the signal that the
// state=active+empty-last_woke_at shape came from a crash-clear rather
// than a fresh start.
func TestSweepUndesiredPoolSessionBeads_SweepsCrashedActiveBead(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-crashed",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
			"state_reason":         "creation_complete",
			"creation_complete_at": time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339),
			"last_woke_at":         "",
			"wake_attempts":        "1",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 1 {
		t.Fatalf("closed = %d, want 1 — crashed bead with stale creation_complete_at must be swept", closed)
	}
}

func TestSweepUndesiredPoolSessionBeads_SkipsPendingCreateClaim(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"pending_create_claim": "true",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 — pending_create_claim must be preserved", closed)
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("bead with pending_create_claim was swept closed: %+v", got)
	}
}

// #1460: pending_create_claim stays protected only for the pending-create
// lease. Once a never-started create ages past that lease, the sweep must
// reap it instead of preserving the pool slot forever.
func TestSweepUndesiredPoolSessionBeads_SweepsExpiredPendingCreateClaimLease(t *testing.T) {
	store := beads.NewMemStore()
	now := time.Now().UTC()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":              "worker-bd-stale-claim",
			"template":                  "worker",
			"agent_name":                "worker",
			"pool_slot":                 "1",
			"state":                     "creating",
			poolManagedMetadataKey:      boolMetadata(true),
			"pending_create_claim":      "true",
			"pending_create_started_at": pendingCreateStartedAtNow(now.Add(-(pendingCreateNeverStartedTimeout + time.Second))),
			"continuation_epoch":        "1",
			"generation":                "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	bead.CreatedAt = now.Add(-24 * time.Hour)
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 1 {
		t.Fatalf("closed = %d, want 1 — expired pending_create_claim lease must be reaped", closed)
	}
}

func TestSweepUndesiredPoolSessionBeads_UsesPendingCreateStartedAtForCreatingState(t *testing.T) {
	store := beads.NewMemStore()
	now := time.Now().UTC()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":              "worker-bd-fresh-create",
			"template":                  "worker",
			"agent_name":                "worker",
			"pool_slot":                 "1",
			poolManagedMetadataKey:      boolMetadata(true),
			"state":                     "creating",
			"pending_create_started_at": pendingCreateStartedAtNow(now.Add(-30 * time.Second)),
			"continuation_epoch":        "1",
			"generation":                "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	bead.CreatedAt = now.Add(-2 * time.Minute)
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 — fresh pending_create_started_at must keep old creating bead alive", closed)
	}
}

func TestIsStaleCreatingTreatsZeroPendingCreateStartedAtAsMissing(t *testing.T) {
	now := time.Now().UTC()
	bead := beads.Bead{
		Metadata: map[string]string{
			"state":                     "creating",
			"pending_create_started_at": (time.Time{}).UTC().Format(time.RFC3339),
		},
		CreatedAt: now,
	}

	if isStaleCreating(bead) {
		t.Fatal("zero pending_create_started_at should fall back to fresh CreatedAt")
	}
}

func TestSweepUndesiredPoolSessionBeads_ClosesStoppedSessions(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "drained",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("stopped pool bead status = %q, want closed", got.Status)
	}
}

func TestSweepUndesiredPoolSessionBeads_ClosesMissingOrStaleSessionName(t *testing.T) {
	tests := []struct {
		name        string
		sessionName string
		liveName    string
	}{
		{name: "missing", sessionName: "", liveName: ""},
		{name: "stale", sessionName: "worker-bd-stale", liveName: "worker-bd-current"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()
			bead, err := store.Create(beads.Bead{
				Title:  "worker",
				Type:   sessionBeadType,
				Labels: []string{sessionBeadLabel, "agent:worker"},
				Metadata: map[string]string{
					"session_name":         tt.sessionName,
					"template":             "worker",
					"agent_name":           "worker",
					"pool_slot":            "1",
					poolManagedMetadataKey: boolMetadata(true),
					"state":                "drained",
					"continuation_epoch":   "1",
					"generation":           "1",
				},
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			sp := runtime.NewFake()
			if tt.liveName != "" {
				if err := sp.Start(context.Background(), tt.liveName, runtime.Config{}); err != nil {
					t.Fatalf("Start(%s): %v", tt.liveName, err)
				}
			}

			closed := sweepUndesiredPoolSessionBeads(
				beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
				newSessionBeadSnapshot([]beads.Bead{bead}),
				nil,
				&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
				sp,
				false,
				clock.Real{},
			)
			if closed != 1 {
				t.Fatalf("closed = %d, want 1 for unrecoverable pool session name", closed)
			}
		})
	}
}

func TestSweepUndesiredPoolSessionBeads_KeepsAssignedSessionsOpen(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "asleep",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create session bead: %v", err)
	}
	if _, err := store.Create(beads.Bead{
		Title:    "assigned work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: "worker-bd-123",
	}); err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		false,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("assigned pool bead was swept closed: %+v", got)
	}
}

func TestSweepUndesiredPoolSessionBeads_SkipsPartialAssignedSnapshot(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "drained",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sessionBeads := newSessionBeadSnapshot([]beads.Bead{bead})

	closed := sweepUndesiredPoolSessionBeads(
		beads.SessionStore{Store: store}, testSeatWork("", &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}}, store, nil),
		sessionBeads,
		nil,
		&config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}}},
		runtime.NewFake(),
		true,
		clock.Real{},
	)
	if closed != 0 {
		t.Fatalf("closed = %d, want 0", closed)
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("partial assigned-work snapshot should suppress sweep: %+v", got)
	}
}

func TestCityRuntimeBeadReconcileTick_TransientStoreQueryPartialKeepsRunningPoolSessionUntilRecoveryTick(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "awake",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create session bead: %v", err)
	}

	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker-bd-123", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "maintainer-city",
		cfg:                 &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}}},
		sp:                  sp,
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}

	partialResult := DesiredStateResult{
		State:             map[string]TemplateParams{},
		ScaleCheckCounts:  map[string]int{"worker": 0},
		StoreQueryPartial: true,
	}
	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), partialResult, newSessionBeadSnapshot([]beads.Bead{session}), nil, false)

	afterPartial, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after partial tick: %v", err)
	}
	if afterPartial.Status == "closed" {
		t.Fatalf("partial tick closed running session: %+v", afterPartial)
	}
	if !sp.IsRunning("worker-bd-123") {
		t.Fatal("partial tick should not stop the running worker")
	}

	recoveredResult := DesiredStateResult{
		State:            map[string]TemplateParams{},
		ScaleCheckCounts: map[string]int{"worker": 0},
		AssignedWorkBeads: []beads.Bead{
			workBead("ga-live", "worker", "worker-bd-123", "in_progress", 5),
		},
	}
	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), recoveredResult, cr.loadSessionBeadSnapshot(), nil, false)

	afterRecovered, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after recovered tick: %v", err)
	}
	if afterRecovered.Status == "closed" {
		t.Fatalf("recovered tick closed running session: %+v", afterRecovered)
	}
	if state := afterRecovered.Metadata["state"]; state == "drained" || state == "asleep" {
		t.Fatalf("recovered tick state = %q, want active/awake", state)
	}
	if !sp.IsRunning("worker-bd-123") {
		t.Fatal("recovered tick should keep the worker running")
	}
}

// The idle-claim backstop must run even for a runtime that CAN report activity
// (tmux/fake). Activity reporting makes the controller SEE a warm slot as alive
// but never delivers its claim nudge, so an idle slot handed a trigger bead it
// never began needs this demand-driven wake exactly as herdr does. Before the
// call-site un-gate this was skipped whenever CanReportActivity was true,
// leaving tmux warm slots with no wake path. The marker is pre-seeded past the
// grace window so a single tick nudges (attempt count 0 -> 1).
//
// This test guards both regressions at once: the call-site un-gate above (the
// CanReportActivity precondition and the attempt count 0 -> 1 assertion), and
// the blank-nudge fallback delivery — the agent configures a whitespace-only
// nudge, so the single delivered Nudge must carry defaultPoolClaimNudge.
func TestCityRuntimeBeadReconcileTick_IdleClaimNudgeFallsBackForBlankNudgeOnReportActivityRuntime(t *testing.T) {
	sp := runtime.NewFake()
	if !sp.Capabilities().CanReportActivity {
		t.Fatal("precondition: fake runtime must report activity for this un-gate test to be meaningful")
	}
	if err := sp.Start(context.Background(), "worker-bd-idle", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// The trigger lives in the store too: the backstop re-reads it live
	// before delivery and nudges only while that read still shows it open.
	trigger := workBead("w-idle", "worker", "", "open", 5)
	store := beads.NewMemStoreFrom(0, []beads.Bead{trigger}, nil)
	staleObs := time.Now().Add(-2 * idleClaimNudgeGrace).UTC().Format(time.RFC3339)
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":                    "worker-bd-idle",
			"template":                        "worker",
			"agent_name":                      "worker",
			"pool_slot":                       "1",
			poolManagedMetadataKey:            boolMetadata(true),
			"state":                           "awake",
			"generation":                      "1",
			beadmeta.TriggerBeadIDMetadataKey: "w-idle",
			// Pre-seed the backstop marker so we are already past the observe
			// grace on attempt 0: a single tick should nudge.
			idleClaimNudgeTriggerKey: "w-idle",
			idleClaimNudgeCountKey:   "0",
			idleClaimNudgeAtKey:      staleObs,
		},
	})
	if err != nil {
		t.Fatalf("Create session bead: %v", err)
	}

	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "maintainer-city",
		cfg:                 &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5), Nudge: " \t "}}},
		sp:                  sp,
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}

	result := DesiredStateResult{
		State:            map[string]TemplateParams{},
		ScaleCheckCounts: map[string]int{"worker": 0},
		AssignedWorkBeads: []beads.Bead{
			// Open + unassigned == unclaimed: the slot's trigger bead the warm pool
			// worker never began. workBead sets gc.routed_to but leaves the assignee empty.
			trigger,
		},
	}
	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), result, cr.loadSessionBeadSnapshot(), nil, false)

	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after tick: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("tick unexpectedly closed the idle pool session: %+v", got)
	}
	if c := got.Metadata[idleClaimNudgeCountKey]; c != "1" {
		t.Fatalf("idle-claim nudge did not fire for a report-activity runtime: attempt count = %q, want 1", c)
	}
	var nudges []runtime.Call
	for _, call := range sp.SnapshotCalls() {
		if call.Method == "Nudge" {
			nudges = append(nudges, call)
		}
	}
	if len(nudges) != 1 {
		t.Fatalf("runtime Nudge calls = %#v, want exactly one fallback delivery", nudges)
	}
	if got, want := nudges[0].Message, defaultPoolClaimNudge; got != want {
		t.Fatalf("fallback nudge payload = %q, want %q", got, want)
	}
	t.Logf("controller recovery delivered %q to running pool session %q; persisted attempt=%s", nudges[0].Message, nudges[0].Name, got.Metadata[idleClaimNudgeCountKey])
}

// A pool agent's nudge is its startup text, and it can be a work procedure
// rather than a claim instruction. The claim backstop exists to make an idle
// seat claim its routed trigger, so it sends its own claim line, never the
// configured procedure (issue #9196).
func TestCityRuntimeBeadReconcileTick_IdleClaimNudgeSendsTheClaimLineNotAProcedureNudge(t *testing.T) {
	sp := runtime.NewFake()
	if !sp.Capabilities().CanReportActivity {
		t.Fatal("precondition: fake runtime must report activity for this un-gate test to be meaningful")
	}
	if err := sp.Start(context.Background(), "worker-bd-idle", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// The trigger lives in the store too: the backstop re-reads it live
	// before delivery and nudges only while that read still shows it open.
	trigger := workBead("w-idle", "worker", "", "open", 5)
	store := beads.NewMemStoreFrom(0, []beads.Bead{trigger}, nil)
	staleObs := time.Now().Add(-2 * idleClaimNudgeGrace).UTC().Format(time.RFC3339)
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":                    "worker-bd-idle",
			"template":                        "worker",
			"agent_name":                      "worker",
			"pool_slot":                       "1",
			poolManagedMetadataKey:            boolMetadata(true),
			"state":                           "awake",
			"generation":                      "1",
			beadmeta.TriggerBeadIDMetadataKey: "w-idle",
			// Pre-seed the backstop marker so we are already past the observe
			// grace on attempt 0: a single tick should nudge.
			idleClaimNudgeTriggerKey: "w-idle",
			idleClaimNudgeCountKey:   "0",
			idleClaimNudgeAtKey:      staleObs,
		},
	})
	if err != nil {
		t.Fatalf("Create session bead: %v", err)
	}

	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "maintainer-city",
		cfg:                 &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5), Nudge: idleClaimProcedureNudge}}},
		sp:                  sp,
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}

	result := DesiredStateResult{
		State:            map[string]TemplateParams{},
		ScaleCheckCounts: map[string]int{"worker": 0},
		AssignedWorkBeads: []beads.Bead{
			// Open + unassigned == unclaimed: the slot's trigger bead the warm pool
			// worker never began. workBead sets gc.routed_to but leaves the assignee empty.
			trigger,
		},
	}
	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), result, cr.loadSessionBeadSnapshot(), nil, false)

	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get after tick: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("tick unexpectedly closed the idle pool session: %+v", got)
	}
	if c := got.Metadata[idleClaimNudgeCountKey]; c != "1" {
		t.Fatalf("idle-claim nudge did not fire for a report-activity runtime: attempt count = %q, want 1", c)
	}
	var nudges []runtime.Call
	for _, call := range sp.SnapshotCalls() {
		if call.Method == "Nudge" {
			nudges = append(nudges, call)
		}
	}
	if len(nudges) != 1 {
		t.Fatalf("runtime Nudge calls = %#v, want exactly one claim-line delivery", nudges)
	}
	if got, want := nudges[0].Message, defaultPoolClaimNudge; got != want {
		t.Fatalf("claim backstop payload = %q, want the claim line %q", got, want)
	}
	if strings.Contains(nudges[0].Message, idleClaimProcedureNudge) {
		t.Fatalf("claim backstop payload %q carries the configured procedure nudge", nudges[0].Message)
	}
	t.Logf("controller recovery delivered %q to running pool session %q; persisted attempt=%s", nudges[0].Message, nudges[0].Name, got.Metadata[idleClaimNudgeCountKey])
}

// A warm pool slot can finish its startup turn before work is routed. When the
// next demand snapshot binds a ready, routed, unassigned bead as that slot's
// trigger, the idle-claim backstop must see the bead even though it is absent
// from AssignedWorkBeads (which is intentionally assignee-only). Otherwise the
// running worker stays idle forever after the sling, as acceptance-C observed.
func TestCityRuntimeBeadReconcileTick_IdleClaimNudgeSeesReadyUnassignedRoutedTrigger(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "fixture")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}

	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	work, err := rigStore.Create(beads.Bead{
		ID:     "fx-ready",
		Title:  "ready work routed after the warm worker went idle",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey: "fixture/worker",
		},
	})
	if err != nil {
		t.Fatalf("Create routed work: %v", err)
	}

	sessionName := "fixture__worker-1"
	staleObservation := time.Now().Add(-idleClaimNudgeGrace - time.Minute).UTC().Format(time.RFC3339)
	sessionBead, err := cityStore.Create(beads.Bead{
		ID:     "session-warm-worker",
		Title:  "fixture/worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "agent:fixture/worker"},
		Metadata: map[string]string{
			"session_name":                          sessionName,
			"template":                              "fixture/worker",
			"agent_name":                            "fixture/worker",
			"pool_slot":                             "1",
			poolManagedMetadataKey:                  boolMetadata(true),
			"state":                                 "awake",
			"generation":                            "1",
			beadmeta.TriggerBeadIDMetadataKey:       work.ID,
			beadmeta.TriggerBeadStoreRefMetadataKey: "rig:fixture",
			idleClaimNudgeTriggerKey:                work.ID,
			idleClaimNudgeCountKey:                  "0",
			idleClaimNudgeAtKey:                     staleObservation,
		},
	})
	if err != nil {
		t.Fatalf("Create warm session: %v", err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "fixture", Path: rigPath}},
		Agents: []config.Agent{{
			Name:              "worker",
			Dir:               "fixture",
			StartCommand:      "true",
			Nudge:             "Run gc hook --claim --json now.",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(1),
		}},
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), sessionName, runtime.Config{}); err != nil {
		t.Fatalf("Start warm session: %v", err)
	}

	snapshot := newSessionBeadSnapshot([]beads.Bead{sessionBead})
	rigStores := map[string]beads.Store{"fixture": rigStore}
	var buildLog strings.Builder
	result := buildDesiredStateWithSessionBeads(
		"test-city", cityPath, time.Now().UTC(), cfg, sp,
		cityStore, rigStores, snapshot, nil, &buildLog,
	)
	if len(result.AssignedWorkBeads) != 0 {
		t.Fatalf("AssignedWorkBeads = %#v, want empty for ready routed unassigned work", result.AssignedWorkBeads)
	}
	if got := result.ScaleCheckCounts["fixture/worker"]; got != 1 {
		t.Fatalf("ScaleCheckCounts[fixture/worker] = %d, want 1; log:\n%s", got, buildLog.String())
	}

	var stdout bytes.Buffer
	cr := &CityRuntime{
		cityPath:            cityPath,
		cityName:            "test-city",
		cfg:                 cfg,
		sp:                  sp,
		standaloneCityStore: cityStore,
		standaloneRigStores: rigStores,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              &stdout,
		stderr:              io.Discard,
	}
	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), result, snapshot, nil, false)

	got, err := cityStore.Get(sessionBead.ID)
	if err != nil {
		t.Fatalf("Get warm session after tick: %v", err)
	}
	if count := got.Metadata[idleClaimNudgeCountKey]; count != "1" {
		t.Fatalf("idle-claim nudge count = %q, want 1 for ready routed unassigned trigger; output=%q", count, stdout.String())
	}
}

func TestCityRuntimeBeadReconcileTick_ScaleCheckPartialKeepsOnlyAffectedPoolSession(t *testing.T) {
	store := beads.NewMemStore()
	worker, err := store.Create(beads.Bead{
		ID:     "session-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "awake",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create worker session: %v", err)
	}
	helper, err := store.Create(beads.Bead{
		ID:     "session-helper",
		Title:  "helper",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "agent:helper"},
		Metadata: map[string]string{
			"session_name":         "helper-bd-123",
			"template":             "helper",
			"agent_name":           "helper",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "awake",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create helper session: %v", err)
	}

	sp := runtime.NewFake()
	for _, name := range []string{"worker-bd-123", "helper-bd-123"} {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatalf("Start(%s): %v", name, err)
		}
	}

	cityPath := t.TempDir()
	cfg := &config.City{Agents: []config.Agent{
		{
			Name:              "worker",
			StartCommand:      "echo",
			ScaleCheck:        "exit 42",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(5),
		},
		{
			Name:              "helper",
			StartCommand:      "echo",
			ScaleCheck:        "printf 0",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(5),
		},
	}}
	cr := &CityRuntime{
		cityPath:            cityPath,
		cityName:            "maintainer-city",
		cfg:                 cfg,
		sp:                  sp,
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}

	snapshot := newSessionBeadSnapshot([]beads.Bead{worker, helper})
	var stderr strings.Builder
	result := buildDesiredStateWithSessionBeads("maintainer-city", cityPath, time.Now().UTC(), cfg, sp, store, nil, snapshot, nil, &stderr)
	if result.StoreQueryPartial {
		t.Fatalf("StoreQueryPartial = true, want false for scoped scale_check failure; stderr=%s", stderr.String())
	}
	if !result.ScaleCheckPartialTemplates["worker"] || result.ScaleCheckPartialTemplates["helper"] {
		t.Fatalf("ScaleCheckPartialTemplates = %v, want only worker", result.ScaleCheckPartialTemplates)
	}
	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), result, snapshot, nil, false)

	if drain := cr.sessionDrains.get(worker.ID); drain != nil {
		t.Fatalf("affected worker session was scheduled for drain: reason=%s", drain.reason)
	}
	if cr.sessionDrains.get(helper.ID) == nil {
		t.Fatal("unaffected helper session was not scheduled for drain")
	}
	if !sp.IsRunning("worker-bd-123") {
		t.Fatal("affected worker session should remain running")
	}
	if !sp.IsRunning("helper-bd-123") {
		t.Fatal("helper drain should be asynchronous and not stop immediately")
	}
}

func TestCityRuntimeBeadReconcileTick_ScaleCheckPartialPreservesDormantAffectedPoolSessionWithoutDrain(t *testing.T) {
	store := beads.NewMemStore()
	worker, err := store.Create(beads.Bead{
		ID:     "session-worker",
		Title:  "worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-bd-123",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "asleep",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create worker session: %v", err)
	}

	sp := runtime.NewFake()
	cityPath := t.TempDir()
	cfg := &config.City{Agents: []config.Agent{{
		Name:              "worker",
		StartCommand:      "echo",
		ScaleCheck:        "exit 42",
		MinActiveSessions: intPtr(0),
		MaxActiveSessions: intPtr(5),
	}}}
	cr := &CityRuntime{
		cityPath:            cityPath,
		cityName:            "maintainer-city",
		cfg:                 cfg,
		sp:                  sp,
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}

	snapshot := newSessionBeadSnapshot([]beads.Bead{worker})
	var stderr strings.Builder
	result := buildDesiredStateWithSessionBeads("maintainer-city", cityPath, time.Now().UTC(), cfg, sp, store, nil, snapshot, nil, &stderr)
	if _, ok := result.State["worker-bd-123"]; !ok {
		t.Fatalf("affected dormant worker session not preserved in desired state: keys=%v stderr=%s", mapKeys(result.State), stderr.String())
	}

	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), result, snapshot, nil, false)

	if drain := cr.sessionDrains.get(worker.ID); drain != nil {
		t.Fatalf("affected dormant worker session was scheduled for drain: reason=%s", drain.reason)
	}
	got, err := store.Get(worker.ID)
	if err != nil {
		t.Fatalf("Get worker session: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("affected dormant worker session was closed: %+v", got)
	}
	if state := got.Metadata["state"]; state != "asleep" {
		t.Fatalf("affected dormant worker state = %q, want asleep", state)
	}
	if sp.IsRunning("worker-bd-123") {
		t.Fatal("affected dormant worker should not be woken by scale_check retention")
	}
}

func TestCityRuntimeBeadReconcileTick_StoreQueryPartialDoesNotReleaseAssignedWork(t *testing.T) {
	store := beads.NewMemStore()
	work, err := store.Create(beads.Bead{
		ID:       "ga-live",
		Title:    "live assigned work from partial snapshot",
		Type:     "task",
		Status:   "in_progress",
		Assignee: "worker-session",
		Metadata: map[string]string{
			"gc.routed_to": "worker",
		},
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	inProgress := "in_progress"
	if err := store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark work in_progress: %v", err)
	}
	work.Status = inProgress

	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "maintainer-city",
		cfg:                 &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}}},
		sp:                  runtime.NewFake(),
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}

	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), DesiredStateResult{
		State:              map[string]TemplateParams{},
		ScaleCheckCounts:   map[string]int{"worker": 0},
		AssignedWorkBeads:  []beads.Bead{work},
		AssignedWorkStores: []beads.Store{store},
		StoreQueryPartial:  true,
	}, newSessionBeadSnapshot(nil), nil, false)

	got, err := store.Get(work.ID)
	if err != nil {
		t.Fatalf("Get work after partial tick: %v", err)
	}
	if got.Status != "in_progress" || got.Assignee != "worker-session" {
		t.Fatalf("partial assigned-work snapshot released work: status=%q assignee=%q", got.Status, got.Assignee)
	}
}

func TestCityRuntimeBeadReconcileTick_SessionQueryPartialDoesNotReleaseAssignedWork(t *testing.T) {
	base := beads.NewMemStore()
	store := sessionSnapshotListFailStore{Store: base}
	work, err := base.Create(beads.Bead{
		ID:       "ga-live",
		Title:    "live assigned work from partial session snapshot",
		Type:     "task",
		Status:   "in_progress",
		Assignee: "worker-session",
		Metadata: map[string]string{
			"gc.routed_to": "worker",
		},
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	inProgress := "in_progress"
	if err := base.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("mark work in_progress: %v", err)
	}
	work.Status = inProgress

	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "maintainer-city",
		cfg:                 &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}}},
		sp:                  runtime.NewFake(),
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}

	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), DesiredStateResult{
		State:              map[string]TemplateParams{},
		ScaleCheckCounts:   map[string]int{"worker": 0},
		AssignedWorkBeads:  []beads.Bead{work},
		AssignedWorkStores: []beads.Store{store},
	}, nil, nil, false)

	got, err := base.Get(work.ID)
	if err != nil {
		t.Fatalf("Get work after partial tick: %v", err)
	}
	if got.Status != "in_progress" || got.Assignee != "worker-session" {
		t.Fatalf("partial session snapshot released work: status=%q assignee=%q", got.Status, got.Assignee)
	}
}

func TestCityRuntimeTick_LogsWispGCPurgeCountWithNonFatalError(t *testing.T) {
	store := beads.NewMemStore()
	var stdout, stderr bytes.Buffer
	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "test-city",
		cfg:                 &config.City{},
		sp:                  runtime.NewFake(),
		standaloneCityStore: store,
		wg:                  fixedWispGC{purged: 2, err: fmt.Errorf("delete failed")},
		rec:                 events.Discard,
		logPrefix:           "test-city",
		stdout:              &stdout,
		stderr:              &stderr,
		buildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
	}

	var dirty atomic.Bool
	var lastProviderName string
	var prevPoolRunning map[string]bool
	cr.tick(context.Background(), &dirty, &lastProviderName, cr.cityPath, &prevPoolRunning, "test")

	if !strings.Contains(stderr.String(), "test-city: wisp gc: delete failed") {
		t.Fatalf("stderr = %q, want wisp gc error", stderr.String())
	}
	if !strings.Contains(stdout.String(), "Bead GC: purged 2 expired bead(s)") {
		t.Fatalf("stdout = %q, want purge count despite non-fatal error", stdout.String())
	}
}

func TestCityRuntimeTick_PrefixesEachJoinedWispGCErrorLine(t *testing.T) {
	store := beads.NewMemStore()
	var stderr bytes.Buffer
	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "test-city",
		cfg:                 &config.City{},
		sp:                  runtime.NewFake(),
		standaloneCityStore: store,
		wg: fixedWispGC{err: fmt.Errorf(
			"%s\n%s",
			"deleting expired bead \"mol-1\": delete failed",
			"listing closed molecule roots: list failed",
		)},
		rec:       events.Discard,
		logPrefix: "test-city",
		stdout:    io.Discard,
		stderr:    &stderr,
		buildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
	}

	var dirty atomic.Bool
	var lastProviderName string
	var prevPoolRunning map[string]bool
	cr.tick(context.Background(), &dirty, &lastProviderName, cr.cityPath, &prevPoolRunning, "test")

	got := stderr.String()
	for _, want := range []string{
		"test-city: wisp gc: deleting expired bead \"mol-1\": delete failed\n",
		"test-city: wisp gc: listing closed molecule roots: list failed\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("stderr = %q, want line %q", got, want)
		}
	}
}

type fixedWispGC struct {
	purged int
	err    error
}

func (f fixedWispGC) shouldRun(time.Time) bool {
	return true
}

func (f fixedWispGC) runGC(wispGCRoots, wispGCLegs, beads.GraphStore, beads.SessionStore, beads.MailStore, time.Time) (int, error) {
	return f.purged, f.err
}

func TestCityRuntimeBeadReconcileTick_KeepsAssignedPoolWorkerAwake(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "claude",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "agent:gascity/claude"},
		Metadata: map[string]string{
			"session_name":         "claude-real-world-app-live",
			"template":             "gascity/claude",
			"agent_name":           "gascity/claude",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "awake",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create session bead: %v", err)
	}

	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "claude-real-world-app-live", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "maintainer-city",
		cfg:                 &config.City{Agents: []config.Agent{{Name: "claude", Dir: "gascity", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}}},
		sp:                  sp,
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}

	result := DesiredStateResult{
		State:            map[string]TemplateParams{},
		ScaleCheckCounts: map[string]int{"gascity/claude": 0},
		AssignedWorkBeads: []beads.Bead{
			workBead("ga-live", "gascity/claude", "claude-real-world-app-live", "in_progress", 5),
		},
	}

	sessionBeads := newSessionBeadSnapshot([]beads.Bead{session})
	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), result, sessionBeads, nil, false)

	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get session bead: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("assigned pool worker was closed: %+v", got)
	}
	if state := got.Metadata["state"]; state == "drained" || state == "asleep" {
		t.Fatalf("assigned pool worker state = %q, want active/awake", state)
	}
	if !sp.IsRunning("claude-real-world-app-live") {
		t.Fatal("assigned pool worker should still be running")
	}
}

func TestCityRuntimeBeadReconcileTick_SweepRespectsLiveAssignedWork(t *testing.T) {
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name":         "worker-real-world-app-live",
			"template":             "worker",
			"agent_name":           "worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "asleep",
			"continuation_epoch":   "1",
			"generation":           "1",
		},
	})
	if err != nil {
		t.Fatalf("Create session bead: %v", err)
	}

	// Persist an open work bead assigned to the session. GCSweepSessionBeads
	// now runs a live store query via sessionHasOpenAssignedWork, so the
	// bead must live in the store itself — a pre-computed snapshot is no
	// longer consulted.
	if _, err := store.Create(beads.Bead{
		ID:       "ga-future",
		Title:    "future work",
		Type:     "task",
		Status:   "open",
		Assignee: "worker-real-world-app-live",
		Metadata: map[string]string{"gc.routed_to": "worker"},
	}); err != nil {
		t.Fatalf("Create work bead: %v", err)
	}

	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "maintainer-city",
		cfg:                 &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}}},
		sp:                  runtime.NewFake(),
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              io.Discard,
	}

	result := DesiredStateResult{
		State:             map[string]TemplateParams{},
		ScaleCheckCounts:  map[string]int{"worker": 0},
		AssignedWorkBeads: []beads.Bead{},
	}

	sessionBeads := newSessionBeadSnapshot([]beads.Bead{session})
	cr.beadReconcileTick(context.Background(), newSeatWork(cr.workLegs()), result, sessionBeads, nil, false)

	got, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get session bead: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("session bead was swept closed despite live assigned work: %+v", got)
	}
}

func TestCityRuntimeTick_RefreshesManualSessionOverlayAfterSync(t *testing.T) {
	skipSlowCmdGCTest(t, "runs a full runtime tick/reconcile path; run make test-cmd-gc-process for full coverage")
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, "prompts"), 0o755); err != nil {
		t.Fatalf("mkdir prompts: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "prompts", "worker.md"), []byte("# worker\n"), 0o644); err != nil {
		t.Fatalf("write prompt: %v", err)
	}

	store := beads.NewMemStore()
	manual, err := store.Create(beads.Bead{
		Title:  "hal",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"template":             "helper",
			"manual_session":       "true",
			"alias":                "hal",
			"state":                "creating",
			"pending_create_claim": "true",
		},
	})
	if err != nil {
		t.Fatalf("Create manual session bead: %v", err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{
			Name:     "my-city",
			Provider: "claude",
		},
		// ga-hgjlhi: waitForAsyncStarts budgets cfg.Daemon.ShutdownTimeoutDuration(),
		// which falls back to a 5s production default. The drain added below costs
		// ~4s of real staleKeyDetectDelay waits, so an inherited 5s leaves ~1s of
		// headroom on 12-way-shard CI. Match the trace fixtures' explicit 30s.
		Daemon: config.DaemonConfig{ShutdownTimeout: "30s"},
		Providers: map[string]config.ProviderSpec{
			"claude": {
				Command:    "echo",
				PromptMode: "arg",
			},
		},
		Agents: []config.Agent{{
			Name:              "helper",
			PromptTemplate:    "prompts/worker.md",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(3),
			ScaleCheck:        "printf 0",
		}},
	}

	sp := runtime.NewFake()
	var stderr bytes.Buffer
	var mutated bool

	cr := &CityRuntime{
		cityPath:            cityPath,
		cityName:            "my-city",
		cfg:                 cfg,
		sp:                  sp,
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              &stderr,
	}
	cr.buildFnWithSessionBeads = func(
		c *config.City,
		currentSP runtime.Provider,
		store beads.Store,
		rigStores map[string]beads.Store,
		sessionBeads *sessionBeadSnapshot,
		trace *sessionReconcilerTraceCycle,
	) DesiredStateResult {
		result := buildDesiredStateWithSessionBeads("my-city", cityPath, time.Now(), c, currentSP, store, rigStores, sessionBeads, trace, &stderr)
		if !mutated {
			if err := store.SetMetadata(manual.ID, "session_name", sessionNameFromBeadID(manual.ID)); err != nil {
				t.Fatalf("SetMetadata(session_name): %v", err)
			}
			mutated = true
		}
		return result
	}

	var prevPoolRunning map[string]bool
	var lastProviderName string
	dirty := &atomic.Bool{}
	cr.tick(context.Background(), dirty, &lastProviderName, cityPath, &prevPoolRunning, "test")
	// tick() enqueues the async start wave and returns without waiting for it:
	// enqueuePreparedStartWaveForCity spawns a goroutine per candidate and
	// reports TraceOutcomeStartEnqueued immediately. That goroutine goes on to
	// write cityPath/.gc/events.jsonl a few hundred microseconds later, which
	// races t.TempDir()'s os.RemoveAll and fails the test with
	// "TempDir RemoveAll cleanup: ... /.gc: directory not empty" even though
	// every assertion below passed. Drain the wave first, exactly as the
	// recovery-tick loop further down this file does (ga-9qs5gk).
	if !cr.waitForAsyncStarts() {
		t.Fatal("async session starts did not settle after tick")
	}

	if !mutated {
		t.Fatal("test setup did not mutate the manual session bead between build and reconcile")
	}
	got, err := store.Get(manual.ID)
	if err != nil {
		t.Fatalf("Get manual session bead: %v", err)
	}
	if got.Status == "closed" {
		t.Fatalf("manual session bead was closed after refreshed overlay should have preserved it: %+v", got)
	}
	if got.Metadata["state"] == "orphaned" {
		t.Fatalf("manual session bead was marked orphaned after refreshed overlay: %+v", got.Metadata)
	}
}

func TestCityRuntimeTickRunsOnDeathWithCanonicalRigEnv(t *testing.T) {
	cityPath, rigDir, cfg := newControllerProbeFixture(t)
	writeCanonicalScopeConfig(t, rigDir, contract.ConfigState{
		IssuePrefix:    "de",
		EndpointOrigin: contract.EndpointOriginExplicit,
		EndpointStatus: contract.EndpointStatusVerified,
		DoltHost:       "rig-db.example.com",
		DoltPort:       "3308",
		DoltUser:       "rig-user",
	})
	writeScopePassword(t, rigDir, "rig-secret")

	cfg.Workspace.Name = "my-city"
	outFile := filepath.Join(t.TempDir(), "on-death-env.txt")
	cfg.Agents[0] = config.Agent{
		Name:              "worker",
		Dir:               "demo",
		MinActiveSessions: intPtr(0),
		MaxActiveSessions: intPtr(2),
	}

	handlers := computePoolDeathHandlers(cfg, "my-city", cityPath, runtime.NewFake(), nil)
	if len(handlers) == 0 {
		t.Fatal("computePoolDeathHandlers returned no handlers")
	}
	prevPoolRunning := map[string]bool{}
	for sessionName, info := range handlers {
		info.Command = platformCommand(
			"printf '%s|%s|%s' \"${GC_DOLT_PORT:-}\" \"${GC_DOLT_USER:-}\" \"${GC_DOLT_PASSWORD:-}\" > "+outFile,
			"Set-Content -LiteralPath "+psLiteral(outFile)+" -NoNewline -Value ('{0}|{1}|{2}' -f $env:GC_DOLT_PORT, $env:GC_DOLT_USER, $env:GC_DOLT_PASSWORD)")
		handlers[sessionName] = info
		prevPoolRunning[sessionName] = true
		break
	}

	var stderr bytes.Buffer
	cr := &CityRuntime{
		cityPath:            cityPath,
		cityName:            "my-city",
		cfg:                 cfg,
		sp:                  runtime.NewFake(),
		standaloneCityStore: beads.NewMemStore(),
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              &stderr,
		buildFnWithSessionBeads: func(_ *config.City, _ runtime.Provider, _ beads.Store, _ map[string]beads.Store, _ *sessionBeadSnapshot, _ *sessionReconcilerTraceCycle) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
	}
	cr.publishPoolDeathHandlers(handlers)

	cr.reconcilePoolDeaths(&prevPoolRunning)

	data, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v\nstderr=%s", outFile, err, stderr.String())
	}
	if got := strings.TrimSpace(string(data)); got != "3308|rig-user|rig-secret" {
		t.Fatalf("on_death env = %q, want %q", got, "3308|rig-user|rig-secret")
	}
}

func TestCityRuntimeTickSkipsOnDeathWhenSessionListingIsPartial(t *testing.T) {
	cityPath := t.TempDir()
	outFile := filepath.Join(cityPath, "on-death.txt")
	sessionName := "worker-1"

	prevPoolRunning := map[string]bool{sessionName: true}
	var stderr bytes.Buffer
	cr := &CityRuntime{
		cityPath:  cityPath,
		cityName:  "my-city",
		logPrefix: "gc start",
		cfg:       &config.City{},
		sp: &partialListPoolProvider{
			Fake:      runtime.NewFake(),
			listNames: []string{},
			listErr:   &runtime.PartialListError{Err: runtime.ErrSessionNotFound},
		},
		standaloneCityStore: beads.NewMemStore(),
		sessionDrains:       newDrainTracker(),
		rec:                 events.Discard,
		stdout:              io.Discard,
		stderr:              &stderr,
		buildFnWithSessionBeads: func(_ *config.City, _ runtime.Provider, _ beads.Store, _ map[string]beads.Store, _ *sessionBeadSnapshot, _ *sessionReconcilerTraceCycle) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
	}
	cr.publishPoolDeathHandlers(map[string]poolDeathInfo{
		sessionName: {
			Command: "printf fired > " + shellQuotePath(outFile),
			Dir:     cityPath,
		},
	})

	cr.reconcilePoolDeaths(&prevPoolRunning)

	if _, err := os.Stat(outFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("on_death output err = %v, want no hook execution", err)
	}
	if !prevPoolRunning[sessionName] {
		t.Fatalf("prevPoolRunning[%q] = false, want previous state preserved on partial list", sessionName)
	}
	if !strings.Contains(stderr.String(), "pool death check skipped due to partial session listing") {
		t.Fatalf("stderr = %q, want partial-list warning", stderr.String())
	}
}

func TestControlDispatcherOnlyConfig_IncludesRigScopedDispatchers(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "claude"},
			{Name: config.ControlDispatcherAgentName},
			{Name: config.ControlDispatcherAgentName, Dir: "gascity"},
		},
	}

	filtered := controlDispatcherOnlyConfig(cfg)
	if filtered == nil {
		t.Fatal("filtered config = nil")
	}
	if len(filtered.Agents) != 2 {
		t.Fatalf("len(filtered.Agents) = %d, want 2", len(filtered.Agents))
	}
	if filtered.Agents[0].QualifiedName() != "control-dispatcher" {
		t.Fatalf("filtered city dispatcher = %q, want control-dispatcher", filtered.Agents[0].QualifiedName())
	}
	if filtered.Agents[1].QualifiedName() != "gascity/control-dispatcher" {
		t.Fatalf("filtered rig dispatcher = %q, want gascity/control-dispatcher", filtered.Agents[1].QualifiedName())
	}
}

func TestControlDispatcherTickRepairsRigRouteAndRestartsRuntimeMissingDispatcher(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv(fsPressureThresholdEnv, "100")
	cityPath := t.TempDir()
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	control, err := rigStore.Create(beads.Bead{
		Title:  "Finalize rig workflow",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:         beadmeta.KindWorkflowFinalize,
			beadmeta.RoutedToMetadataKey:     "fixture/core.control-dispatcher",
			beadmeta.RootStoreRefMetadataKey: "rig:fixture",
		},
	})
	if err != nil {
		t.Fatalf("create control: %v", err)
	}
	maxActive := 1
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "fixture", Path: t.TempDir()}},
		Agents: []config.Agent{
			{
				Name:              config.ControlDispatcherAgentName,
				BindingName:       "core",
				StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
				MaxActiveSessions: &maxActive,
			},
			{
				Name:              config.ControlDispatcherAgentName,
				BindingName:       "core",
				Dir:               "fixture",
				StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
				MaxActiveSessions: &maxActive,
			},
		},
	}

	firstRuntime := runtime.NewFake()
	cr := &CityRuntime{
		cityPath:      cityPath,
		cityName:      "test-city",
		cfg:           cfg,
		sp:            firstRuntime,
		dops:          newDrainOps(firstRuntime),
		rec:           events.Discard,
		sessionDrains: newDrainTracker(),
		logPrefix:     "gc test",
		stdout:        io.Discard,
		stderr:        io.Discard,
	}
	cr.buildFnWithSessionBeads = supervisorBuildAgentsFnWithSessionBeads(cityPath, "test-city", io.Discard)
	cs := &controllerState{
		cfg:           cfg,
		sp:            firstRuntime,
		beadStores:    map[string]beads.Store{"fixture": rigStore},
		cityBeadStore: cityStore,
		eventProv:     events.NewFake(),
		cityName:      "test-city",
		cityPath:      cityPath,
	}
	cr.setControllerState(cs)
	dirty := &atomic.Bool{}
	lastProviderName := ""
	prevPoolRunning := make(map[string]bool)
	runMainTick := func() {
		cr.tick(context.Background(), dirty, &lastProviderName, cityPath, &prevPoolRunning, "poke")
	}

	// The targeted dispatcher signal path must both materialize and start the
	// canonical max-one rig dispatcher without a full controller reconcile.
	cr.controlDispatcherTick(context.Background())
	sessions, err := loadSessionBeads(cityStore)
	if err != nil {
		t.Fatalf("load sessions: %v", err)
	}
	var rigSession beads.Bead
	for _, candidate := range sessions {
		if candidate.Metadata["template"] == "fixture/core.control-dispatcher" {
			rigSession = candidate
			break
		}
	}
	if rigSession.ID == "" {
		t.Fatalf("rig dispatcher session not materialized: %+v", sessions)
	}
	initialDeadline := time.NewTimer(testutil.GoroutineRaceTimeout)
	initialTicker := time.NewTicker(10 * time.Millisecond)
	defer initialDeadline.Stop()
	defer initialTicker.Stop()
	for {
		current, getErr := cityStore.Get(rigSession.ID)
		started := firstRuntime.CountCalls("Start", rigSession.Metadata["session_name"]) > 0
		if getErr == nil && started && current.Metadata["state"] == "active" && current.Metadata["pending_create_claim"] == "" {
			rigSession = current
			break
		}
		select {
		case <-initialDeadline.C:
			t.Fatalf("initial rig dispatcher did not finish starting; session=%+v calls=%+v", current, firstRuntime.SnapshotCalls())
		case <-initialTicker.C:
		}
	}

	// Reproduce the historical wedge: the rig process vanished and #3765
	// stamped the city route onto a control bead physically stored in the rig.
	if err := cityStore.SetMetadataBatch(rigSession.ID, map[string]string{
		"state":        "asleep",
		"sleep_reason": string(sessionpkg.SleepReasonRuntimeMissing),
	}); err != nil {
		t.Fatalf("mark rig dispatcher runtime-missing: %v", err)
	}
	if err := rigStore.SetMetadata(control.ID, beadmeta.RoutedToMetadataKey, "core.control-dispatcher"); err != nil {
		t.Fatalf("stamp legacy city route: %v", err)
	}

	replacementRuntime := runtime.NewFake()
	cr.sp = replacementRuntime
	cr.dops = newDrainOps(replacementRuntime)
	cs.sp = replacementRuntime
	// The normal controller reconcile retires the dead pool bead before
	// materializing its replacement, so allow its bounded multi-tick convergence
	// path without relying on the targeted dispatcher signal. Wait after each
	// pass so the next tick observes committed async-start state instead of racing
	// several reconciles ahead of their completion.
	//
	// The replacement's runtime name is the dead session's name — it is derived
	// from the dispatcher identity, not from a bead ID (ga-vcjr9) — so the retire
	// must commit before the create can claim it, and the create before the
	// start. The main ticks drive retire + re-materialize; the targeted
	// dispatcher signal then starts the replacement the same way it started the
	// original above.
	for tick := range 4 {
		runMainTick()
		if !cr.waitForAsyncStarts() {
			t.Fatalf("replacement async starts did not settle after recovery tick %d", tick+1)
		}
	}
	cr.controlDispatcherTick(context.Background())
	recoveryDeadline := time.NewTimer(testutil.GoroutineRaceTimeout)
	recoveryTicker := time.NewTicker(10 * time.Millisecond)
	defer recoveryDeadline.Stop()
	defer recoveryTicker.Stop()
	for {
		hasStart := false
		for _, call := range replacementRuntime.SnapshotCalls() {
			if call.Method == "Start" {
				hasStart = true
				break
			}
		}
		if hasStart {
			break
		}
		select {
		case <-recoveryDeadline.C:
			t.Fatalf("replacement rig dispatcher start was not scheduled; calls=%+v", replacementRuntime.SnapshotCalls())
		case <-recoveryTicker.C:
		}
	}

	repaired, err := rigStore.Get(control.ID)
	if err != nil {
		t.Fatalf("get repaired control: %v", err)
	}
	if got := repaired.Metadata[beadmeta.RoutedToMetadataKey]; got != "fixture/core.control-dispatcher" {
		t.Fatalf("repaired gc.routed_to = %q, want fixture/core.control-dispatcher", got)
	}
	recoveredSessions, err := loadSessionBeads(cityStore)
	if err != nil {
		t.Fatalf("load recovered sessions: %v", err)
	}
	rigSessionNames := make(map[string]bool)
	for _, candidate := range recoveredSessions {
		if candidate.Metadata["template"] == "fixture/core.control-dispatcher" {
			rigSessionNames[candidate.Metadata["session_name"]] = true
		}
	}
	started := false
	for _, call := range replacementRuntime.SnapshotCalls() {
		if call.Method == "Start" && rigSessionNames[call.Name] {
			started = true
		}
	}
	if !started {
		t.Fatalf("runtime-missing rig dispatcher did not converge to a started replacement; sessions=%+v calls=%+v", recoveredSessions, replacementRuntime.SnapshotCalls())
	}
}

func TestCityRuntimeBuildDesiredState_StandaloneIncludesRigStores(t *testing.T) {
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	var gotRigStores map[string]beads.Store

	cr := &CityRuntime{
		cityPath:            t.TempDir(),
		cityName:            "maintainer-city",
		cfg:                 &config.City{Rigs: []config.Rig{{Name: "gascity"}}},
		sp:                  runtime.NewFake(),
		standaloneCityStore: cityStore,
		standaloneRigStores: map[string]beads.Store{"gascity": rigStore},
		buildFnWithSessionBeads: func(_ *config.City, _ runtime.Provider, store beads.Store, rigStores map[string]beads.Store, _ *sessionBeadSnapshot, _ *sessionReconcilerTraceCycle) DesiredStateResult {
			if store != cityStore {
				t.Fatalf("store = %v, want city store", store)
			}
			gotRigStores = rigStores
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
	}

	cr.buildDesiredState(nil, nil)

	if len(gotRigStores) != 1 {
		t.Fatalf("len(rigStores) = %d, want 1", len(gotRigStores))
	}
	if gotRigStores["gascity"] != rigStore {
		t.Fatalf("rigStores[gascity] = %v, want rig store", gotRigStores["gascity"])
	}
}

func TestCityRuntimeReloadProviderSwapPreservesDrainTracker(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	var stdout bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: io.Discard,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)

	// Manually initialize drain tracker (normally done in run()).
	cr.sessionDrains = newDrainTracker()

	writeCityRuntimeConfig(t, tomlPath, "fail")
	lastProviderName := "fake"
	cr.reloadConfig(context.Background(), &lastProviderName, cityPath)

	if lastProviderName != "fail" {
		t.Fatalf("lastProviderName = %q, want fail", lastProviderName)
	}
	if cr.sessionDrains == nil {
		t.Fatal("sessionDrains = nil after provider swap, want non-nil")
	}
}

func TestCityRuntimeReloadProviderSwapFailsOnPartialSessionListing(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := &partialListPoolProvider{
		Fake:    runtime.NewFake(),
		listErr: &runtime.PartialListError{Err: runtime.ErrSessionNotFound},
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()

	writeCityRuntimeConfig(t, tomlPath, "fail")
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceManual)

	if reply.Outcome != reloadOutcomeFailed {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeFailed)
	}
	if lastProviderName != "fake" {
		t.Fatalf("lastProviderName = %q, want fake", lastProviderName)
	}
	if strings.Contains(stdout.String(), "Session provider swapped") {
		t.Fatalf("stdout = %q, want no provider swap message", stdout.String())
	}
}

func TestCityRuntimeReloadProviderSwapFailsOnSessionListingError(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := &partialListPoolProvider{
		Fake:    runtime.NewFake(),
		listErr: errors.New("backend unavailable"),
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()

	writeCityRuntimeConfig(t, tomlPath, "fail")
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceManual)

	if reply.Outcome != reloadOutcomeFailed {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeFailed)
	}
	if lastProviderName != "fake" {
		t.Fatalf("lastProviderName = %q, want fake", lastProviderName)
	}
	if strings.Contains(stdout.String(), "Session provider swapped") {
		t.Fatalf("stdout = %q, want no provider swap message", stdout.String())
	}
}

func TestCityRuntimeReloadAllowsRegistryAliasDifferentFromWorkspaceName(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfigNamed(t, tomlPath, "workspace-name", "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "machine-alias",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "machine-alias", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()

	writeCityRuntimeConfigNamed(t, tomlPath, "workspace-name", "fail")
	lastProviderName := "fake"
	cr.reloadConfig(context.Background(), &lastProviderName, cityPath)

	if lastProviderName != "fail" {
		t.Fatalf("lastProviderName = %q, want fail; stderr=%q", lastProviderName, stderr.String())
	}
	if strings.Contains(stderr.String(), "workspace.name changed") {
		t.Fatalf("reload treated registry alias as workspace drift: %s", stderr.String())
	}
}

func TestCityRuntimeReloadLifecycleFailureKeepsOldConfig(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		LogPrefix: "gc reload",
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()

	oldCfg := cr.cfg
	oldSP := cr.sp
	oldDops := cr.dops
	oldRev := cr.configRev

	prev := cityRuntimeStartBeadsLifecycle
	cityRuntimeStartBeadsLifecycle = func(string, string, *config.City, cityStoreRecord, io.Writer) error {
		return fmt.Errorf("boom")
	}
	t.Cleanup(func() {
		cityRuntimeStartBeadsLifecycle = prev
	})

	data := []byte("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n\n[daemon]\nshutdown_timeout = \"1s\"\n")
	if err := os.WriteFile(tomlPath, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceManual)

	if reply.Outcome != reloadOutcomeFailed {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeFailed)
	}
	if !strings.Contains(reply.Error, "config reload: boom") {
		t.Fatalf("reply.Error = %q, want lifecycle error", reply.Error)
	}
	if cr.cfg != oldCfg {
		t.Fatal("cfg changed after lifecycle reload failure")
	}
	if cr.sp != oldSP {
		t.Fatal("provider changed after lifecycle reload failure")
	}
	if cr.dops != oldDops {
		t.Fatal("drain ops changed after lifecycle reload failure")
	}
	if cr.configRev != oldRev {
		t.Fatalf("configRev = %q, want %q", cr.configRev, oldRev)
	}
	if lastProviderName != "fake" {
		t.Fatalf("lastProviderName = %q, want fake", lastProviderName)
	}
	if !strings.Contains(stderr.String(), "config reload: boom (keeping old config)") {
		t.Fatalf("stderr = %q, want lifecycle failure", stderr.String())
	}
	if strings.Contains(stdout.String(), "Session provider swapped") {
		t.Fatalf("stdout = %q, want no provider swap message", stdout.String())
	}
	if strings.Contains(stdout.String(), "Config reloaded:") {
		t.Fatalf("stdout = %q, want no reload success message", stdout.String())
	}
}

func TestCityRuntimeReloadRetriesTransientLifecycleFailure(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		LogPrefix: "gc reload",
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()

	oldCfg := cr.cfg
	oldRev := cr.configRev

	prevStart := cityRuntimeStartBeadsLifecycle
	prevDelay := cityRuntimeReloadLifecycleRetryDelay
	var calls int
	cityRuntimeStartBeadsLifecycle = func(string, string, *config.City, cityStoreRecord, io.Writer) error {
		calls++
		if calls == 1 {
			return fmt.Errorf("init city beads: exec beads init: signal: terminated")
		}
		return nil
	}
	cityRuntimeReloadLifecycleRetryDelay = 0
	t.Cleanup(func() {
		cityRuntimeStartBeadsLifecycle = prevStart
		cityRuntimeReloadLifecycleRetryDelay = prevDelay
	})

	data := []byte("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n\n[daemon]\nshutdown_timeout = \"1s\"\n")
	if err := os.WriteFile(tomlPath, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceManual)

	if calls != 2 {
		t.Fatalf("cityRuntimeStartBeadsLifecycle calls = %d, want 2", calls)
	}
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeApplied)
	}
	if reply.Error != "" {
		t.Fatalf("reply.Error = %q, want empty", reply.Error)
	}
	if !warningsContain(reply.Warnings, "transient bead lifecycle failure") {
		t.Fatalf("reply.Warnings = %v, want transient retry warning", reply.Warnings)
	}
	if cr.cfg == oldCfg {
		t.Fatal("cfg did not change after successful retry")
	}
	if cr.configRev == oldRev {
		t.Fatalf("configRev = %q, want new revision", cr.configRev)
	}
	if lastProviderName != "fake" {
		t.Fatalf("lastProviderName = %q, want fake", lastProviderName)
	}
	if !strings.Contains(stdout.String(), "Config reloaded:") {
		t.Fatalf("stdout = %q, want reload success message", stdout.String())
	}
	if strings.Contains(stderr.String(), "keeping old config") {
		t.Fatalf("stderr = %q, want no reload failure", stderr.String())
	}
}

func TestCityRuntimeReloadStrictWarningsReturnedOnFailure(t *testing.T) {
	oldStrict := strictMode
	strictMode = true
	t.Cleanup(func() { strictMode = oldStrict })

	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		LogPrefix: "gc reload",
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	if err := os.WriteFile(tomlPath, []byte(`include = ["override.toml"]

[workspace]
name = "test-city"
install_agent_hooks = ["claude"]

[session]
provider = "fake"
`), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "override.toml"), []byte(`[workspace]
install_agent_hooks = ["codex"]
`), 0o644); err != nil {
		t.Fatalf("write override.toml: %v", err)
	}

	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceManual)

	if reply.Outcome != reloadOutcomeFailed {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeFailed)
	}
	if !strings.Contains(reply.Error, "strict mode: 1 collision warning(s)") {
		t.Fatalf("reply.Error = %q", reply.Error)
	}
	if !warningsContain(reply.Warnings, "workspace.install_agent_hooks redefined") {
		t.Fatalf("reply.Warnings = %v, want collision warning", reply.Warnings)
	}
	if !warningsContain(reply.Warnings, reloadStrictWarningHint) {
		t.Fatalf("reply.Warnings = %v, want strict recovery hint", reply.Warnings)
	}
	if !strings.Contains(stderr.String(), "gc reload: warning: workspace.install_agent_hooks redefined") {
		t.Fatalf("stderr = %q, want warning details", stderr.String())
	}
	if !strings.Contains(stderr.String(), "gc reload: warning: "+reloadStrictWarningHint) {
		t.Fatalf("stderr = %q, want strict recovery hint", stderr.String())
	}
	if strings.Contains(stderr.String(), "gc start:") {
		t.Fatalf("stderr = %q, want reload-specific prefix without gc start", stderr.String())
	}
}

func TestCityRuntimeReloadNonStrictWarningsReturnedOnValidationFailure(t *testing.T) {
	oldStrict := strictMode
	strictMode = false
	t.Cleanup(func() { strictMode = oldStrict })

	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		LogPrefix: "gc reload",
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: io.Discard,
		Stderr: &stderr,
	})
	oldCfg := cr.cfg

	if err := os.WriteFile(tomlPath, []byte(`include = ["override.toml"]

[workspace]
name = "test-city"
install_agent_hooks = ["claude"]

[session]
provider = "fake"

[[agent]]
name = "bad name"
`), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "override.toml"), []byte(`[workspace]
install_agent_hooks = ["codex"]
`), 0o644); err != nil {
		t.Fatalf("write override.toml: %v", err)
	}

	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceManual)

	if reply.Outcome != reloadOutcomeFailed {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeFailed)
	}
	if !strings.Contains(reply.Error, "validating agents") {
		t.Fatalf("reply.Error = %q, want validation failure", reply.Error)
	}
	if !warningsContain(reply.Warnings, "workspace.install_agent_hooks redefined") {
		t.Fatalf("reply.Warnings = %v, want composition warning", reply.Warnings)
	}
	if !strings.Contains(stderr.String(), "gc reload: warning: workspace.install_agent_hooks redefined") {
		t.Fatalf("stderr = %q, want warning details", stderr.String())
	}
	if cr.cfg != oldCfg {
		t.Fatal("cfg changed after validation reload failure")
	}
}

func TestCityRuntimeFailActiveReloadRepliesAndClears(t *testing.T) {
	doneCh := make(chan reloadControlReply, 1)
	cr := &CityRuntime{
		activeReload: &reloadRequest{doneCh: doneCh},
	}

	cr.failActiveReload("Reload canceled because the controller is shutting down.")

	if cr.activeReload != nil {
		t.Fatal("activeReload was not cleared")
	}
	select {
	case reply := <-doneCh:
		if reply.Outcome != reloadOutcomeFailed {
			t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeFailed)
		}
		if !strings.Contains(reply.Error, "shutting down") {
			t.Fatalf("reply.Error = %q, want shutdown reason", reply.Error)
		}
	default:
		t.Fatal("active reload did not receive cancellation reply")
	}
}

func TestCityRuntimeHandleReloadRequestInitializesConfigDirty(t *testing.T) {
	acceptedCh := make(chan reloadControlReply, 1)
	req := &reloadRequest{
		acceptedCh: acceptedCh,
		doneCh:     make(chan reloadControlReply, 1),
	}
	cr := withLegacyWake(&CityRuntime{
		pokeCh: make(chan struct{}, 1),
	})

	cr.handleReloadRequest(req)

	if cr.configDirty == nil {
		t.Fatal("configDirty was not initialized")
	}
	if !cr.configDirty.Load() {
		t.Fatal("configDirty = false, want reload request to mark dirty")
	}
	if cr.activeReload != req {
		t.Fatal("activeReload was not recorded")
	}
	select {
	case <-cr.pokeCh:
	default:
		t.Fatal("reload request did not enqueue poke")
	}
	select {
	case reply := <-acceptedCh:
		if reply.Outcome != reloadOutcomeAccepted {
			t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeAccepted)
		}
	default:
		t.Fatal("reload request did not receive accepted reply")
	}
}

func TestCityRuntimeReloadSameRevisionIsNoOp(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)

	sp := runtime.NewFake()
	var stdout bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		ConfigRev: configRev,
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: io.Discard,
	})

	oldCfg := cr.cfg
	lastProviderName := "fake"
	cr.reloadConfig(context.Background(), &lastProviderName, cityPath)

	if cr.cfg != oldCfg {
		t.Fatal("same-revision reload should keep existing config pointer")
	}
	if cr.configRev != configRev {
		t.Fatalf("configRev = %q, want %q", cr.configRev, configRev)
	}
	if lastProviderName != "fake" {
		t.Fatalf("lastProviderName = %q, want fake", lastProviderName)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty for same-revision reload", stdout.String())
	}
}

func TestCityRuntimeReloadSameRevisionRefreshesStoresWhenMetadataChanges(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")
	writeBackendMetadata(t, cityPath, `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`)

	cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)
	sp := runtime.NewFake()
	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	oldStore := cs.CityBeadStore()
	if oldStore == nil {
		t.Fatal("precondition: controller state city store is nil")
	}

	var stdout bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		ConfigRev: configRev,
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: io.Discard,
	})
	cr.setControllerState(cs)

	writeBackendMetadata(t, cityPath, `{"database":"beads","backend":"postgres","storage_endpoint":"postgres://bd@db.example.test:5432","storage_database":"beads_pg"}`)
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceManual)

	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeApplied)
	}
	if got := cs.CityBeadStore(); got == oldStore {
		t.Fatal("same-revision reload reused stale city store after metadata backend changed")
	}
	if cr.configRev != configRev {
		t.Fatalf("configRev = %q, want same revision %q", cr.configRev, configRev)
	}
	if lastProviderName != "fake" {
		t.Fatalf("lastProviderName = %q, want fake", lastProviderName)
	}
}

func TestCityRuntimeReloadRetainsTimedOutDispatcherForShutdownDrain(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)

	od := newBlockingOrderDispatcher()
	var stdout bytes.Buffer
	cr := &CityRuntime{
		cityPath:   cityPath,
		cityName:   "test-city",
		tomlPath:   tomlPath,
		configRev:  configRev,
		cfg:        cfg,
		sp:         runtime.NewFake(),
		dops:       newDrainOps(runtime.NewFake()),
		od:         od,
		rec:        events.Discard,
		logPrefix:  "gc start",
		stdout:     &stdout,
		stderr:     io.Discard,
		configName: "test-city",
	}
	// The reload restarts the config watcher; stop it with the test.
	t.Cleanup(cr.stopConfigWatcher)

	writeCityRuntimeConfigWithOneSecondShutdownTimeout(t, tomlPath)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	lastProviderName := "fake"
	cr.reloadConfig(ctx, &lastProviderName, cityPath)
	od.waitForDrainCalls(t, 1)

	shutdownDone := make(chan struct{})
	go func() {
		cr.shutdown()
		close(shutdownDone)
	}()
	od.waitForDrainCalls(t, 2)
	close(od.release)
	select {
	case <-shutdownDone:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not return after retained dispatcher was released")
	}
}

func TestCityRuntimeReloadDrainShortCircuitsOnTickContextCancel(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	configRev := config.Revision(fsys.OSFS{}, prov, cfg, cityPath)

	od := newBlockingOrderDispatcher()
	cr := &CityRuntime{
		cityPath:   cityPath,
		cityName:   "test-city",
		tomlPath:   tomlPath,
		configRev:  configRev,
		cfg:        cfg,
		sp:         runtime.NewFake(),
		dops:       newDrainOps(runtime.NewFake()),
		od:         od,
		rec:        events.Discard,
		logPrefix:  "gc start",
		stdout:     io.Discard,
		stderr:     io.Discard,
		configName: "test-city",
	}
	// The reload restarts the config watcher; stop it with the test.
	t.Cleanup(cr.stopConfigWatcher)

	writeCityRuntimeConfigWithOneSecondShutdownTimeout(t, tomlPath)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	lastProviderName := "fake"
	start := time.Now()
	cr.reloadConfig(ctx, &lastProviderName, cityPath)
	// errs[0] below is the precise proof that the cancellation short-circuit
	// fired: blockingOrderDispatcher.drain records ctx.Err() synchronously at
	// entry, before its select, so it reads context.Canceled regardless of
	// which select arm later wins. elapsed is not a latency SLO here -- that
	// claim belongs to reloadOrderDrainTimeout's own test,
	// TestCityRuntimeReloadDrainBoundedByTimeout. It spans the whole
	// reloadConfig call (config read, order rescan, drain), not just the
	// drain select, so a tight bound fails on unrelated I/O contention
	// without proving anything errs[0] doesn't already prove on its own; it
	// stays only as a hang detector against the short-circuit regressing into
	// blocking indefinitely.
	if elapsed := time.Since(start); elapsed > hangBudget {
		t.Fatalf("reload drain took %s after tick context cancellation, want it to return well inside the hang budget", elapsed)
	}
	errs := od.drainContextErrors()
	if len(errs) == 0 || !errors.Is(errs[0], context.Canceled) {
		t.Fatalf("drain ctx error = %v, want context.Canceled", errs)
	}
	close(od.release)
}

func TestCityRuntimeReloadDrainBoundedByTimeout(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	configRev := config.Revision(fsys.OSFS{}, prov, cfg, cityPath)

	od := newBlockingOrderDispatcher()
	cr := &CityRuntime{
		cityPath:   cityPath,
		cityName:   "test-city",
		tomlPath:   tomlPath,
		configRev:  configRev,
		cfg:        cfg,
		sp:         runtime.NewFake(),
		dops:       newDrainOps(runtime.NewFake()),
		od:         od,
		rec:        events.Discard,
		logPrefix:  "gc start",
		stdout:     io.Discard,
		stderr:     io.Discard,
		configName: "test-city",
	}
	// The reload restarts the config watcher; stop it with the test.
	t.Cleanup(cr.stopConfigWatcher)

	writeCityRuntimeConfigWithOneSecondShutdownTimeout(t, tomlPath)
	lastProviderName := "fake"
	t.Cleanup(func() { close(od.release) })
	start := time.Now()
	reloaded := make(chan struct{})
	go func() {
		defer close(reloaded)
		cr.reloadConfig(context.Background(), &lastProviderName, cityPath)
	}()
	awaitClose(t, reloaded, "reloadConfig with a dispatcher that never drains")
	elapsed := time.Since(start)
	// The claim under test is that reload stops waiting on a dispatcher that
	// never drains once reloadOrderDrainTimeout expires. That is proven by
	// facts about the one drain call, not by the wall-clock length of the
	// whole reloadConfig call (config read, order scan, watcher restart),
	// which stretches arbitrarily under CPU contention without saying
	// anything about the drain bound (ga-96smfk.64):
	//   - reloadConfig returned (awaitClose above) while od.release was
	//     still open, since it is closed only at cleanup, so reload did not
	//     wait for the stuck work;
	//   - the drain ctx carried a deadline no later than
	//     reloadOrderDrainTimeout after drain entry, so the bound is the
	//     reload budget, not something longer;
	//   - that deadline is what released the drain (DeadlineExceeded), so
	//     the bound actually fired rather than some other cancellation;
	//   - the undrained dispatcher was retained for the shutdown drain and
	//     replaced as the live dispatcher.
	exits := od.drainExits()
	if len(exits) != 1 {
		t.Fatalf("drain calls completed = %d, want exactly 1", len(exits))
	}
	exit := exits[0]
	if !exit.hasDeadline {
		t.Fatal("reload drain ctx has no deadline, want it bounded by reloadOrderDrainTimeout")
	}
	if exit.deadlineAfter <= 0 || exit.deadlineAfter > reloadOrderDrainTimeout {
		t.Fatalf("reload drain deadline = %s after drain entry, want within (0, %s]", exit.deadlineAfter, reloadOrderDrainTimeout)
	}
	if !errors.Is(exit.err, context.DeadlineExceeded) {
		t.Fatalf("reload drain released by %v, want context.DeadlineExceeded from the drain bound", exit.err)
	}
	if len(cr.retiredOrderDispatchers) != 1 || cr.retiredOrderDispatchers[0] != orderDispatcher(od) {
		t.Fatalf("retired order dispatchers = %#v, want the undrained dispatcher retained for shutdown", cr.retiredOrderDispatchers)
	}
	if cr.od == orderDispatcher(od) {
		t.Fatal("reload kept the undrained dispatcher live, want it replaced")
	}
	// Contention only ever slows reload down, so the drain wait is a hard
	// floor. There is no wall-clock ceiling: awaitClose above is the hang
	// detector.
	if elapsed < reloadOrderDrainTimeout {
		t.Fatalf("reload elapsed = %s, want at least the %s drain wait", elapsed, reloadOrderDrainTimeout)
	}
}

func TestCityRuntimeRunReloadsConfigBeforeStartupReconcile(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	configRev := config.Revision(fsys.OSFS{}, prov, cfg, cityPath)

	if err := os.WriteFile(tomlPath, []byte(`[workspace]
name = "test-city"

[beads]
provider = "file"

[session]
provider = "fake"

[[agent]]
name = "fresh-agent"
`), 0o644); err != nil {
		t.Fatalf("write updated config: %v", err)
	}

	sp := runtime.NewFake()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var sawFreshAgent atomic.Bool
	cr, runtimeErr := newCityRuntime(CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		ConfigRev: configRev,
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(cfg *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
			for _, agent := range cfg.Agents {
				if agent.Name == "fresh-agent" {
					sawFreshAgent.Store(true)
				}
			}
			cancel()
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: io.Discard,
		Stderr: io.Discard,
	})
	if runtimeErr != nil {
		t.Fatalf("building the city runtime: %v", runtimeErr)
	}
	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)

	cr.run(ctx)

	if !sawFreshAgent.Load() {
		t.Fatalf("startup did not see reloaded fresh-agent; agents = %#v", cr.cfg.Agents)
	}
}

func TestNewCityRuntimeUsesRegisteredAliasForEffectiveIdentity(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfigNamed(t, tomlPath, "declared-city", "fake")

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	sp := runtime.NewFake()
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "machine-alias",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: io.Discard,
		Stderr: io.Discard,
	})

	if got := cr.cfg.EffectiveCityName(); got != "machine-alias" {
		t.Fatalf("EffectiveCityName() = %q, want %q", got, "machine-alias")
	}
	if got := config.EffectiveHQPrefix(cr.cfg); got != "ma" {
		t.Fatalf("EffectiveHQPrefix() = %q, want %q", got, "ma")
	}
	if got := cr.cfg.Workspace.Name; got != "declared-city" {
		t.Fatalf("Workspace.Name = %q, want %q", got, "declared-city")
	}
}

func TestCityRuntimeReloadKeepsRegisteredAliasForEffectiveIdentity(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfigNamed(t, tomlPath, "declared-city", "fake")

	cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)

	sp := runtime.NewFake()
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "machine-alias",
		TomlPath:  tomlPath,
		ConfigRev: configRev,
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: io.Discard,
		Stderr: io.Discard,
	})

	data, err := os.ReadFile(tomlPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if err := os.WriteFile(tomlPath, append(data, []byte("\n# reload\n")...), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	lastProviderName := "fake"
	cr.reloadConfig(context.Background(), &lastProviderName, cityPath)

	if got := cr.cfg.EffectiveCityName(); got != "machine-alias" {
		t.Fatalf("EffectiveCityName() after reload = %q, want %q", got, "machine-alias")
	}
	if got := config.EffectiveHQPrefix(cr.cfg); got != "ma" {
		t.Fatalf("EffectiveHQPrefix() after reload = %q, want %q", got, "ma")
	}
	if got := cr.cfg.Workspace.Name; got != "declared-city" {
		t.Fatalf("Workspace.Name after reload = %q, want %q", got, "declared-city")
	}
	if cr.configRev == configRev {
		t.Fatal("configRev did not change after accepted reload")
	}
}

// TestCityRuntimeManualHardReloadRepliesBeforeDispatch pins #3206: a manual
// hard reload's reply is sent BEFORE dispatchOrders and the session-reconcile
// phases, so reload-reply latency is independent of order count. (Soft
// Applied/NoChange reloads still reply after applySoftReloadAcceptance — see
// TestCityRuntimeSoftReloadAcceptsDriftForAppliedAndNoChange.)
func TestCityRuntimeManualHardReloadRepliesBeforeDispatch(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)

	doneCh := make(chan reloadControlReply, 1)
	dirty := &atomic.Bool{}
	dirty.Store(true)
	sp := runtime.NewFake()
	var stdout bytes.Buffer

	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:    cityPath,
		CityName:    "test-city",
		TomlPath:    tomlPath,
		ConfigRev:   configRev,
		ConfigDirty: dirty,
		Cfg:         cfg,
		SP:          sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			if len(doneCh) == 0 {
				t.Error("desired-state rebuild ran before the manual hard-reload reply was sent (#3206)")
			}
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: io.Discard,
	})
	cr.activeReload = &reloadRequest{doneCh: doneCh} // hard reload (soft=false)
	lastProviderName := "fake"
	var prevPoolRunning map[string]bool

	cr.tick(context.Background(), dirty, &lastProviderName, cityPath, &prevPoolRunning, "poke")

	// Order dispatch runs on its own lane, so it cannot delay the reply at
	// all; the tick only wakes the lane, after it has replied.
	if n := len(cr.ordersLaneOf().wakeCh); n != 1 {
		t.Fatalf("pending orders-lane wakes after the tick = %d, want 1", n)
	}
	select {
	case reply := <-doneCh:
		if reply.Outcome != reloadOutcomeNoChange {
			t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeNoChange)
		}
	default:
		t.Fatal("manual reload did not reply")
	}
	if cr.activeReload != nil {
		t.Fatal("activeReload was not cleared")
	}
}

func TestCityRuntimeSoftReloadAcceptsDriftForAppliedAndNoChange(t *testing.T) {
	for _, tc := range []struct {
		name           string
		mutateConfig   bool
		storedCommand  string
		desiredCommand string
		wantOutcome    reloadOutcome
		wantAccepted   int
	}{
		{
			name:           "applied",
			mutateConfig:   true,
			storedCommand:  "old-cmd",
			desiredCommand: "new-cmd",
			wantOutcome:    reloadOutcomeApplied,
			wantAccepted:   1,
		},
		{
			name:           "no-change-drift",
			storedCommand:  "old-cmd",
			desiredCommand: "new-cmd",
			wantOutcome:    reloadOutcomeNoChange,
			wantAccepted:   1,
		},
		{
			name:           "no-change-clean",
			storedCommand:  "old-cmd",
			desiredCommand: "old-cmd",
			wantOutcome:    reloadOutcomeNoChange,
			wantAccepted:   0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			tomlPath := filepath.Join(cityPath, "city.toml")
			writeCityRuntimeSoftReloadConfig(t, tomlPath, "")

			cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)
			if tc.mutateConfig {
				writeCityRuntimeSoftReloadConfig(t, tomlPath, "1s")
			}

			store := beads.NewMemStore()
			oldHash := runtime.CoreFingerprint(runtime.Config{Command: tc.storedCommand})
			sessionBead, err := store.Create(beads.Bead{
				Title:  "worker",
				Type:   sessionBeadType,
				Labels: []string{sessionBeadLabel},
				Metadata: map[string]string{
					"session_name":        "worker",
					"template":            "worker",
					"started_config_hash": oldHash,
					"generation":          "1",
					"state":               "active",
				},
			})
			if err != nil {
				t.Fatalf("Create(session): %v", err)
			}

			sp := runtime.NewFake()
			if err := sp.Start(context.Background(), "worker", runtime.Config{Command: tc.storedCommand}); err != nil {
				t.Fatalf("Start(worker): %v", err)
			}
			doneCh := make(chan reloadControlReply, 1)
			dirty := &atomic.Bool{}
			dirty.Store(true)
			var stdout, stderr bytes.Buffer
			cr := newTestCityRuntime(t, CityRuntimeParams{
				CityPath:    cityPath,
				CityName:    "test-city",
				TomlPath:    tomlPath,
				ConfigRev:   configRev,
				ConfigDirty: dirty,
				Cfg:         cfg,
				SP:          sp,
				BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
					return DesiredStateResult{State: map[string]TemplateParams{
						"worker": {Command: tc.desiredCommand, SessionName: "worker", TemplateName: "worker"},
					}}
				},
				Dops:   newDrainOps(sp),
				Rec:    events.Discard,
				Stdout: &stdout,
				Stderr: &stderr,
			})
			cr.od = nil
			cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
			cs.cityBeadStore = store
			cr.setControllerState(cs)
			cr.sessionDrains = newDrainTracker()
			cr.activeReload = &reloadRequest{soft: true, doneCh: doneCh}
			lastProviderName := "fake"
			var prevPoolRunning map[string]bool

			cr.tick(context.Background(), dirty, &lastProviderName, cityPath, &prevPoolRunning, "reload")

			select {
			case reply := <-doneCh:
				if reply.Outcome != tc.wantOutcome {
					t.Fatalf("reply.Outcome = %q, want %q; stderr=%s stdout=%s", reply.Outcome, tc.wantOutcome, stderr.String(), stdout.String())
				}
				if reply.AcceptedDriftCount == nil || *reply.AcceptedDriftCount != tc.wantAccepted {
					t.Fatalf("AcceptedDriftCount = %v, want %d", reply.AcceptedDriftCount, tc.wantAccepted)
				}
			default:
				t.Fatal("manual soft reload did not reply")
			}
			updated, err := store.Get(sessionBead.ID)
			if err != nil {
				t.Fatalf("Get(session): %v", err)
			}
			wantHash := runtime.CoreFingerprint(runtime.Config{Command: tc.desiredCommand})
			if updated.Metadata["started_config_hash"] != wantHash {
				t.Fatalf("started_config_hash = %q, want %q", updated.Metadata["started_config_hash"], wantHash)
			}
			if cr.activeReload != nil {
				t.Fatal("activeReload was not cleared")
			}
		})
	}
}

func TestCityRuntimeReloadRestartsConfigWatcherWithNewPackTargets(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfigWithIncludes(t, tomlPath, nil)

	packFile := filepath.Join(cityPath, "packs", "extra", "docs", "note.txt")
	if err := os.MkdirAll(filepath.Dir(packFile), 0o755); err != nil {
		t.Fatalf("mkdir pack docs: %v", err)
	}
	if err := os.WriteFile(packFile, []byte("first\n"), 0o644); err != nil {
		t.Fatalf("seed pack file: %v", err)
	}

	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	configRev := config.Revision(fsys.OSFS{}, prov, cfg, cityPath)

	sp := runtime.NewFake()
	dirty := &atomic.Bool{}
	pokeCh := make(chan struct{}, 8)
	var stdout, stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:       cityPath,
		CityName:       "test-city",
		TomlPath:       tomlPath,
		WatchTargets:   config.WatchTargets(prov, cfg, cityPath),
		ConfigRev:      configRev,
		ConfigDirty:    dirty,
		ConfigDebounce: testConfigDebounce,
		Cfg:            cfg,
		SP:             sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		PokeCh: pokeCh,
		Stdout: &stdout,
		Stderr: &stderr,
	})
	cr.restartConfigWatcher()
	defer cr.stopConfigWatcher()

	writeCityRuntimeConfigWithIncludes(t, tomlPath, []string{"packs/extra"})
	lastProviderName := "fake"
	cr.reloadConfig(context.Background(), &lastProviderName, cityPath)

	packDir := filepath.Join(cityPath, "packs", "extra")
	foundPackTarget := false
	for _, target := range cr.watchTargets {
		if target.Path == packDir && target.Recursive {
			foundPackTarget = true
			break
		}
	}
	if !foundPackTarget {
		t.Fatalf("watchTargets = %#v, want recursive pack target %q", cr.watchTargets, packDir)
	}

	drainPokes := func() {
		for {
			select {
			case <-pokeCh:
			default:
				return
			}
		}
	}
	time.Sleep(25 * time.Millisecond)
	drainPokes()
	dirty.Store(false)

	if err := os.WriteFile(packFile, []byte("second\n"), 0o644); err != nil {
		t.Fatalf("edit pack file: %v", err)
	}
	select {
	case <-pokeCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for watcher poke after editing newly watched pack file; stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after editing newly watched pack file; stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

// writeSkillMaterializationTestConfig writes a minimal city.toml with a
// single city-scoped, stage-1-eligible agent (tmux session provider,
// claude agent provider) — no builtin pack imports, so the config has
// exactly one agent and no implicit extras to confuse a materialization
// assertion. Extra raw TOML fragments (e.g. "[orders]\nskip = [...]\n")
// may be appended to force a real revision change between two writes
// without touching workspace.name, which rejects live reload.
func writeSkillMaterializationTestConfig(t *testing.T, tomlPath string, extra ...string) {
	t.Helper()
	// A city-root pack.toml is required for the loader to discover
	// PackSkillsDir at all — DiscoverPackAttachmentRoots only runs inside
	// LoadWithIncludesOptions' city-pack.toml branch (the city IS the
	// local/root pack, per the Pack primitive), not unconditionally.
	packTomlPath := filepath.Join(filepath.Dir(tomlPath), "pack.toml")
	if err := os.WriteFile(packTomlPath, []byte("[pack]\nname = \"test-city\"\nschema = 1\n"), 0o644); err != nil {
		t.Fatalf("write pack.toml: %v", err)
	}
	var buf strings.Builder
	buf.WriteString("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"tmux\"\n\n")
	buf.WriteString("[providers.claude]\nbase = \"builtin:claude\"\n\n")
	buf.WriteString("[[agent]]\nname = \"mayor\"\nscope = \"city\"\nprovider = \"claude\"\n\n")
	for _, fragment := range extra {
		buf.WriteString(fragment)
	}
	if err := os.WriteFile(tomlPath, []byte(buf.String()), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

// TestCityRuntimeReloadMaterializesNewlyAddedSkill is the regression for
// #3459: Stage-1 skill materialization (runStage1SkillMaterialization)
// has exactly two call sites -- gc start, and prepareCityForSupervisor,
// which reconcileCities invokes only for cities not yet running (the
// toStart filter). A config reload on an already-adopted, already-running
// city never ran it at all, so a skill added to a running city was
// advertised in the catalog/prompt appendix but never materialized into
// the vendor sink until a full supervisor restart -- contradicting the
// code's own "runs on every tick" comment. reloadConfigTraced must also
// materialize on every applied reload, not just at city start.
func TestCityRuntimeReloadMaterializesNewlyAddedSkill(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	clearInheritedBeadsEnv(t)
	requireNoLeakedDoltAfterForPaths(t, cityPath)
	writeSkillMaterializationTestConfig(t, tomlPath)

	cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)

	sp := runtime.NewFake()
	dirty := &atomic.Bool{}
	pokeCh := make(chan struct{}, 8)
	var stdout, stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:     cityPath,
		CityName:     "test-city",
		TomlPath:     tomlPath,
		WatchTargets: config.WatchTargets(nil, cfg, cityPath),
		ConfigRev:    configRev,
		ConfigDirty:  dirty,
		Cfg:          cfg,
		SP:           sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		PokeCh: pokeCh,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	// Add a skill to the running city (the reported live scenario: a
	// skill added to a pack already in the city, discovered by the
	// city-root skills/ convention) and force a real revision change via
	// a harmless, live-reloadable field (orders.skip) -- not
	// workspace.name, which rejects live reload and requires a restart --
	// so the reload takes the "applied" branch, not the same-revision
	// no-op.
	writeSkillSource(t, filepath.Join(cityPath, "skills", "plan"))
	writeSkillMaterializationTestConfig(t, tomlPath, "[orders]\nskip = [\"reaper\"]\n")

	lastProviderName := "tmux"
	cr.reloadConfig(context.Background(), &lastProviderName, cityPath)

	link := filepath.Join(cityPath, ".claude", "skills", "plan")
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("skill not materialized after reload: lstat %q: %v; stdout=%q stderr=%q", link, err, stdout.String(), stderr.String())
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%q is not a symlink", link)
	}
}

// TestCityRuntimeReloadRejectsCollidingSkillMaterialization guards the
// collision gate the reload path shares with `gc start` and the
// supervisor tick (checkSkillCollisions before materialize). Two
// city-scoped claude agents that each provide an agent-local skill of
// the same name collide on the shared city sink; on a live reload that
// introduces the collision the reload must still be applied (the config
// already passed agent validation), but materialization is skipped so no
// half-written/conflicting symlink is produced, and a collision warning
// is surfaced to the operator.
func TestCityRuntimeReloadRejectsCollidingSkillMaterialization(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	clearInheritedBeadsEnv(t)
	requireNoLeakedDoltAfterForPaths(t, cityPath)
	writeSkillMaterializationTestConfig(t, tomlPath)

	cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)

	sp := runtime.NewFake()
	dirty := &atomic.Bool{}
	pokeCh := make(chan struct{}, 8)
	var stdout, stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:     cityPath,
		CityName:     "test-city",
		TomlPath:     tomlPath,
		WatchTargets: config.WatchTargets(nil, cfg, cityPath),
		ConfigRev:    configRev,
		ConfigDirty:  dirty,
		Cfg:          cfg,
		SP:           sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		PokeCh: pokeCh,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	// Introduce a collision on reload: two city-scoped claude agents each
	// carry an agent-local skill named "plan" (discovered by the
	// agents/<name>/skills convention), which both target the same
	// .claude/skills/plan sink under the city scope root. Adding the
	// second agent bumps the revision, so the reload takes the applied
	// branch.
	writeSkillSource(t, filepath.Join(cityPath, "agents", "mayor", "skills", "plan"))
	writeSkillSource(t, filepath.Join(cityPath, "agents", "deputy", "skills", "plan"))
	writeSkillMaterializationTestConfig(t, tomlPath,
		"[[agent]]\nname = \"deputy\"\nscope = \"city\"\nprovider = \"claude\"\n\n")

	lastProviderName := "tmux"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)

	// (a) The reload is still applied — a collision does not abort it.
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("reload outcome = %q, want %q; stderr=%q", reply.Outcome, reloadOutcomeApplied, stderr.String())
	}

	// (b) No conflicting symlink was written — materialization was skipped.
	link := filepath.Join(cityPath, ".claude", "skills", "plan")
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("expected no materialized skill on collision, lstat %q err = %v", link, err)
	}

	// (c) The collision is surfaced to the operator, via the reply
	// Warnings and the stderr warning channel.
	var sawWarning bool
	for _, w := range reply.Warnings {
		if strings.Contains(w, "skill collision") {
			sawWarning = true
			break
		}
	}
	if !sawWarning {
		t.Fatalf("reply warnings missing skill collision: %#v; stderr=%q", reply.Warnings, stderr.String())
	}
	if !strings.Contains(stderr.String(), "skill collision") {
		t.Fatalf("stderr missing skill collision warning: %q", stderr.String())
	}
}

func TestCityRuntimeManualReloadPanicAfterReloadKeepsReloadReplyAndClears(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)

	doneCh := make(chan reloadControlReply, 1)
	dirty := &atomic.Bool{}
	dirty.Store(true)
	sp := runtime.NewFake()
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:    cityPath,
		CityName:    "test-city",
		TomlPath:    tomlPath,
		ConfigRev:   configRev,
		ConfigDirty: dirty,
		Cfg:         cfg,
		SP:          sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			panic("manual reload boom")
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: io.Discard,
		Stderr: &stderr,
	})
	cr.activeReload = &reloadRequest{doneCh: doneCh}
	lastProviderName := "fake"
	var prevPoolRunning map[string]bool

	cr.safeTick(func() {
		cr.tick(context.Background(), dirty, &lastProviderName, cityPath, &prevPoolRunning, "poke")
	}, "poke")

	if cr.activeReload != nil {
		t.Fatal("activeReload was not cleared after recovered panic")
	}
	select {
	case reply := <-doneCh:
		if reply.Outcome != reloadOutcomeNoChange {
			t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeNoChange)
		}
	default:
		t.Fatal("manual reload did not receive reload reply after recovered panic")
	}
	if !strings.Contains(stderr.String(), "manual reload boom") {
		t.Fatalf("stderr = %q, want recovered panic log", stderr.String())
	}
}

func TestCityRuntimeWatchReloadPanicRestoresDirty(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	configRev := config.Revision(fsys.OSFS{}, prov, cfg, cityPath)

	dirty := &atomic.Bool{}
	dirty.Store(true)
	sp := runtime.NewFake()
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:    cityPath,
		CityName:    "test-city",
		TomlPath:    tomlPath,
		ConfigRev:   configRev,
		ConfigDirty: dirty,
		Cfg:         cfg,
		SP:          sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			panic("watch reload boom")
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: io.Discard,
		Stderr: &stderr,
	})
	lastProviderName := "fake"
	var prevPoolRunning map[string]bool

	cr.safeTick(func() {
		cr.tick(context.Background(), dirty, &lastProviderName, cityPath, &prevPoolRunning, "patrol")
	}, "patrol")

	if !dirty.Load() {
		t.Fatal("dirty flag was not restored after recovered watch reload panic")
	}
	if !strings.Contains(stderr.String(), "watch reload boom") {
		t.Fatalf("stderr = %q, want recovered panic log", stderr.String())
	}
}

func TestCityRuntimeRunStopsBeforeStartedWhenCanceledDuringStartup(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	var stdout bytes.Buffer
	var started bool
	od := &recordingOrderDispatcher{}

	ctx, cancel := context.WithCancel(context.Background())
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			cancel()
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:      newDrainOps(sp),
		Rec:       events.Discard,
		OnStarted: func() { started = true },
		Stdout:    &stdout,
		Stderr:    io.Discard,
	})
	cr.od = od

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)

	cr.run(ctx)

	if started {
		t.Fatal("OnStarted called after cancellation")
	}
	if got := od.calls.Load(); got != 1 {
		t.Fatalf("order dispatch calls = %d, want startup dispatch before cancellation", got)
	}
	if strings.Contains(stdout.String(), "City started.") {
		t.Fatalf("stdout = %q, want no started banner after cancellation", stdout.String())
	}
}

// safeTick must swallow panics so a transient failure in the reconciler
// tick body (e.g. Dolt EOF triggering a downstream nil deref) does not
// cascade through the supervisor's per-city panic recovery into
// cityRuntime.shutdown() -> gracefulStopAll (issue #663).
func TestCityRuntimeSafeTick_RecoversFromPanicAndLogsTrigger(t *testing.T) {
	var stderr bytes.Buffer
	cr := &CityRuntime{
		cityName:  "test-city",
		logPrefix: "test-city",
		stderr:    &stderr,
	}

	called := false
	cr.safeTick(func() {
		called = true
		panic("simulated dolt eof cascade")
	}, "patrol")

	if !called {
		t.Fatal("tick body was not invoked")
	}
	got := stderr.String()
	if !strings.Contains(got, "panicked") {
		t.Errorf("stderr = %q, want to contain 'panicked'", got)
	}
	if !strings.Contains(got, "trigger=patrol") {
		t.Errorf("stderr = %q, want to contain 'trigger=patrol'", got)
	}
	if !strings.Contains(got, "simulated dolt eof cascade") {
		t.Errorf("stderr = %q, want to contain panic payload", got)
	}
	if !strings.Contains(got, "type=string") {
		t.Errorf("stderr = %q, want to contain panic value type (helps distinguish errors from strings)", got)
	}
	if !strings.Contains(got, "goroutine ") {
		t.Errorf("stderr = %q, want to contain a stack trace so latent bugs stay diagnosable", got)
	}
}

// safeTick must forward normal (non-panicking) returns unchanged so the
// wrapper is transparent in the common case.
func TestCityRuntimeSafeTick_PassesThroughWhenNoPanic(t *testing.T) {
	var stderr bytes.Buffer
	cr := &CityRuntime{
		cityName:  "test-city",
		logPrefix: "test-city",
		stderr:    &stderr,
	}
	called := false
	cr.safeTick(func() { called = true }, "poke")
	if !called {
		t.Fatal("tick body was not invoked")
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty on clean tick", stderr.String())
	}
}

// A panic during startup reconciliation must NOT cause run() to exit
// or call shutdown(): the supervisor loop must survive a transient
// bead-store failure (or the nil deref it would trigger) without
// restarting the whole city. Regression for #663.
//
// Sequence: first BuildFn call fires inside the startup safeTick
// closure and panics — safeTick recovers, trace ends Aborted via
// defer. Because configDirty is still true, the post-startup
// startup-poke branch invokes cr.tick(), which calls BuildFn a second
// time; that call cancels ctx and run() exits cleanly.
func TestCityRuntimeRun_PanicInStartupDoesNotShutdownCity(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	cfg.Daemon.PatrolInterval = "1ms"
	sp := runtime.NewFake()
	var stdout, stderr bytes.Buffer

	var buildCalls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			n := buildCalls.Add(1)
			if n == 1 {
				panic("simulated dolt eof nil deref")
			}
			cancel()
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)

	// Prime configDirty so the post-startup startup-poke branch fires
	// cr.tick() and drives a second BuildFn call that cancels ctx.
	var dirty atomic.Bool
	dirty.Store(true)
	cr.configDirty = &dirty

	done := make(chan struct{})
	go func() {
		cr.run(ctx)
		close(done)
	}()

	awaitClose(t, done, "run returning after startup panic + cancel")

	if buildCalls.Load() < 2 {
		t.Fatalf("BuildFn invoked %d time(s), want >= 2 (startup panic + startup-poke recovery)", buildCalls.Load())
	}
	if !strings.Contains(stderr.String(), "panicked") {
		t.Errorf("stderr = %q, want to contain 'panicked' (safeTick must log)", stderr.String())
	}
}

func TestCityRuntimeRun_RetriesStartupAfterRecoveredPanicBeforeStarted(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	cfg.Daemon.PatrolInterval = "1ms"
	sp := runtime.NewFake()
	var stdout, stderr bytes.Buffer

	var buildCalls atomic.Int32
	var started atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			n := buildCalls.Add(1)
			if n == 1 {
				panic("simulated startup panic")
			}
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops: newDrainOps(sp),
		Rec:  events.Discard,
		OnStarted: func() {
			started.Store(true)
			cancel()
		},
		Stdout: &stdout,
		Stderr: &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)

	done := make(chan struct{})
	go func() {
		cr.run(ctx)
		close(done)
	}()

	awaitClose(t, done, "run returning after startup retry")

	if buildCalls.Load() < 2 {
		t.Fatalf("BuildFn invoked %d time(s), want startup retry after recovered panic", buildCalls.Load())
	}
	if !started.Load() {
		t.Fatal("OnStarted was not called after successful startup retry")
	}
	if !strings.Contains(stdout.String(), "City started.") {
		t.Fatalf("stdout = %q, want started banner after retry", stdout.String())
	}
	if !strings.Contains(stderr.String(), "simulated startup panic") {
		t.Fatalf("stderr = %q, want recovered startup panic log", stderr.String())
	}
}

type panicOnceConvergenceListStore struct {
	beads.Store
	panicked atomic.Bool
}

func (s *panicOnceConvergenceListStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Type == "convergence" && !s.panicked.Swap(true) {
		panic("convergence startup list boom")
	}
	return s.Store.List(query)
}

type errorConvergenceListStore struct {
	beads.Store
}

func (s *errorConvergenceListStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Type == "convergence" {
		return nil, fmt.Errorf("convergence list unavailable")
	}
	return s.Store.List(query)
}

func TestCityRuntimeRun_ConvergenceStartupErrorDoesNotBlockStarted(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	cfg.Daemon.PatrolInterval = "1ms"
	sp := runtime.NewFake()
	store := &errorConvergenceListStore{Store: beads.NewMemStore()}
	var stderr bytes.Buffer
	var started atomic.Bool

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:             newDrainOps(sp),
		Rec:              events.Discard,
		ConvergenceReqCh: make(chan convergenceRequest, 1),
		OnStarted: func() {
			started.Store(true)
			cancel()
		},
		Stdout: io.Discard,
		Stderr: &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = store
	cr.setControllerState(cs)

	done := make(chan struct{})
	go func() {
		cr.run(ctx)
		close(done)
	}()

	awaitClose(t, done, "run returning after convergence startup list error")
	if !started.Load() {
		t.Fatal("OnStarted was not called after non-panic convergence startup error")
	}
	if !strings.Contains(stderr.String(), "convergence list unavailable") {
		t.Fatalf("stderr = %q, want convergence list error", stderr.String())
	}
}

func TestCityRuntimeRun_RetriesConvergenceStartupUntilIndexPopulated(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	cfg.Daemon.PatrolInterval = "1ms"
	sp := runtime.NewFake()
	store := &panicOnceConvergenceListStore{Store: beads.NewMemStore()}
	var stderr bytes.Buffer

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:             newDrainOps(sp),
		Rec:              events.Discard,
		ConvergenceReqCh: make(chan convergenceRequest, 1),
		Stdout:           io.Discard,
		Stderr:           &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = store
	cr.setControllerState(cs)

	done := make(chan struct{})
	go func() {
		cr.run(ctx)
		close(done)
	}()

	awaitCond(t, func() bool {
		scope := cr.convScope("")
		return scope != nil && scope.adapter.indexReady.Load()
	}, "convergence active index population")
	cancel()

	awaitClose(t, done, "run stopping after convergence retry cancellation")
	if !store.panicked.Load() {
		t.Fatal("test store did not inject convergence startup panic")
	}
	if !strings.Contains(stderr.String(), "convergence startup list boom") {
		t.Fatalf("stderr = %q, want recovered convergence startup panic log", stderr.String())
	}
}

func TestCityRuntimeRunShutsDownSessionsOnContextCancel(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	cfg.Daemon.ShutdownTimeout = "20ms"

	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "probe-session", runtime.Config{}); err != nil {
		t.Fatalf("start session: %v", err)
	}

	var stdout bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			cancel()
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: io.Discard,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)

	cr.run(ctx)

	if sp.IsRunning("probe-session") {
		t.Fatal("probe-session still running after runtime cancellation")
	}

	var stopCalls int
	for _, call := range sp.Calls {
		if call.Method == "Stop" && call.Name == "probe-session" {
			stopCalls++
		}
	}
	if stopCalls == 0 {
		t.Fatalf("expected forced stop during shutdown, calls=%+v", sp.Calls)
	}
	if !strings.Contains(stdout.String(), "Stopped agent 'probe-session'") {
		t.Fatalf("stdout = %q, want shutdown stop message", stdout.String())
	}
}

// orderingFakeProvider appends "stop:<name>" to seq when Stop is called so
// tests can assert ordering relative to other lifecycle events.
type orderingFakeProvider struct {
	*runtime.Fake
	mu  sync.Mutex
	seq []string
}

func (p *orderingFakeProvider) Stop(name string) error {
	p.mu.Lock()
	p.seq = append(p.seq, "stop:"+name)
	p.mu.Unlock()
	return p.Fake.Stop(name)
}

func (p *orderingFakeProvider) events() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.seq...)
}

type interruptStopsProvider struct {
	*runtime.Fake
}

func (p *interruptStopsProvider) Interrupt(name string) error {
	if err := p.Fake.Interrupt(name); err != nil {
		return err
	}
	return p.Stop(name)
}

// TestCityRuntimeShutdownDrainsOrderDispatch verifies shutdown invokes
// orderDispatcher.drain with a fresh (non-canceled) context before
// stopping sessions — regression for #991.
func TestCityRuntimeShutdownDrainsOrderDispatch(t *testing.T) {
	cfg := &config.City{}
	cfg.Daemon.ShutdownTimeout = "1s"

	sp := runtime.NewFake()
	od := &recordingOrderDispatcher{}

	var stdout, stderr bytes.Buffer
	cr := &CityRuntime{
		cfg:       cfg,
		sp:        sp,
		od:        od,
		rec:       events.Discard,
		logPrefix: "gc start",
		stdout:    &stdout,
		stderr:    &stderr,
	}

	cr.shutdown()

	if od.drainCalls != 1 {
		t.Fatalf("drainCalls = %d, want 1", od.drainCalls)
	}
	if od.drainCtxErr != nil {
		t.Fatalf("drain received a canceled ctx (%v); shutdown must pass a fresh context", od.drainCtxErr)
	}
}

func TestCityRuntimeShutdownPreservesFullGracefulBudgetWithOrders(t *testing.T) {
	cfg := &config.City{}
	cfg.Daemon.ShutdownTimeout = "1s"

	sp := &interruptStopsProvider{Fake: runtime.NewFake()}
	if err := sp.Start(context.Background(), "probe", runtime.Config{}); err != nil {
		t.Fatalf("start session: %v", err)
	}
	od := &recordingOrderDispatcher{}

	var stdout, stderr bytes.Buffer
	cr := &CityRuntime{
		cfg:       cfg,
		sp:        sp,
		od:        od,
		rec:       events.Discard,
		logPrefix: "gc start",
		stdout:    &stdout,
		stderr:    &stderr,
	}

	cr.shutdown()

	if !strings.Contains(stdout.String(), "waiting 1s") {
		t.Fatalf("stdout = %q, want full 1s graceful session budget", stdout.String())
	}
}

// TestCityRuntimeShutdownBlockedDispatchPersistsOutcomeBeforeGracefulStop
// is the AC regression for #991: "a blocked/fake dispatch cannot let
// controller exit before the tracking bead is closed or failure metadata
// is persisted." It starts a real memoryOrderDispatcher, wedges its exec
// until after shutdown is invoked, and asserts both that the tracking
// bead is closed before shutdown returns AND that session Stop happens
// AFTER the dispatch finishes — proving drain blocks gracefulStopAll.
func TestCityRuntimeShutdownBlockedDispatchPersistsOutcomeBeforeGracefulStop(t *testing.T) {
	store := beads.NewMemStore()
	release := make(chan struct{})
	execStarted := make(chan struct{})
	execDone := make(chan struct{})

	fakeExec := func(_ context.Context, _, _ string, _ []string) ([]byte, error) {
		close(execStarted)
		<-release
		close(execDone)
		return []byte("ok\n"), nil
	}

	ad := buildOrderDispatcherFromListExec(
		[]orders.Order{{Name: "blocked", Trigger: "cooldown", Interval: "2m", Exec: "scripts/blocked.sh"}},
		store, nil, fakeExec, nil,
	)
	if ad == nil {
		t.Fatal("expected non-nil dispatcher")
	}

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	<-execStarted

	sp := &orderingFakeProvider{Fake: runtime.NewFake()}
	if err := sp.Start(context.Background(), "probe", runtime.Config{}); err != nil {
		t.Fatalf("start session: %v", err)
	}

	cfg := &config.City{}
	cfg.Daemon.ShutdownTimeout = "200ms"

	var stdout, stderr bytes.Buffer
	cr := &CityRuntime{
		cfg:       cfg,
		sp:        sp,
		od:        ad,
		rec:       events.Discard,
		logPrefix: "gc start",
		stdout:    &stdout,
		stderr:    &stderr,
	}

	shutdownDone := make(chan struct{})
	go func() {
		cr.shutdown()
		close(shutdownDone)
	}()

	// shutdown must not return while exec is blocked.
	select {
	case <-shutdownDone:
		t.Fatal("shutdown returned before drain waited for in-flight dispatch")
	case <-time.After(100 * time.Millisecond):
	}

	// Session must not have been stopped yet — drain is still waiting.
	if got := sp.events(); len(got) != 0 {
		t.Fatalf("session lifecycle ran before drain completed: %v", got)
	}

	close(release)
	<-execDone

	select {
	case <-shutdownDone:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not return after dispatch completed")
	}

	// Tracking bead outcome must be persisted before shutdown returned.
	all := trackingBeads(t, store, "order-run:blocked")
	foundExecLabel := false
	for _, b := range all {
		for _, l := range b.Labels {
			if l == "exec" {
				foundExecLabel = true
			}
		}
	}
	if !foundExecLabel {
		t.Fatalf("tracking bead missing exec outcome label after shutdown; beads=%+v", all)
	}

	// gracefulStopAll must have run after drain.
	got := sp.events()
	if len(got) == 0 || got[0] != "stop:probe" {
		t.Fatalf("expected stop:probe after drain, got %v", got)
	}
}

func TestCityRuntimeShutdownPreservesFullGracefulBudgetWhenNoOrders(t *testing.T) {
	cfg := &config.City{}
	cfg.Daemon.ShutdownTimeout = "1s"

	sp := &interruptStopsProvider{Fake: runtime.NewFake()}
	if err := sp.Start(context.Background(), "probe", runtime.Config{}); err != nil {
		t.Fatalf("start session: %v", err)
	}
	var stdout, stderr bytes.Buffer
	cr := &CityRuntime{
		cfg:       cfg,
		sp:        sp,
		rec:       events.Discard,
		logPrefix: "gc start",
		stdout:    &stdout,
		stderr:    &stderr,
	}

	cr.shutdown()

	if !strings.Contains(stdout.String(), "waiting 1s") {
		t.Fatalf("stdout = %q, want full 1s graceful session budget", stdout.String())
	}
}

func TestCityRuntimeShutdownZeroTimeoutDoesNotWaitForOrderDrain(t *testing.T) {
	cfg := &config.City{}
	cfg.Daemon.ShutdownTimeout = "0s"

	od := newBlockingOrderDispatcher()
	var stdout, stderr bytes.Buffer
	cr := &CityRuntime{
		cfg:       cfg,
		sp:        runtime.NewFake(),
		od:        od,
		rec:       events.Discard,
		logPrefix: "gc start",
		stdout:    &stdout,
		stderr:    &stderr,
	}

	done := make(chan struct{})
	go func() {
		cr.shutdown()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("shutdown waited on order drain despite shutdown_timeout=0s")
	}
	close(od.release)
}

func TestCityRuntimeShutdownWarnsWhenSessionListingIsPartial(t *testing.T) {
	sp := &partialListPoolProvider{
		Fake:      runtime.NewFake(),
		listNames: []string{"visible"},
		listErr:   &runtime.PartialListError{Err: runtime.ErrSessionNotFound},
	}
	if err := sp.Start(context.Background(), "visible", runtime.Config{}); err != nil {
		t.Fatalf("start visible session: %v", err)
	}
	if err := sp.Start(context.Background(), "hidden", runtime.Config{}); err != nil {
		t.Fatalf("start hidden session: %v", err)
	}

	cfg := &config.City{}
	cfg.Daemon.ShutdownTimeout = "0s"

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cr := &CityRuntime{
		cfg:       cfg,
		sp:        sp,
		rec:       events.Discard,
		logPrefix: "gc start",
		stdout:    &stdout,
		stderr:    &stderr,
	}

	cr.shutdown()

	if sp.IsRunning("visible") {
		t.Fatal("visible session still running after shutdown")
	}
	if !sp.IsRunning("hidden") {
		t.Fatal("hidden session unexpectedly stopped; partial listing should only stop visible sessions")
	}
	if !strings.Contains(stderr.String(), "shutdown session listing partially failed") {
		t.Fatalf("stderr = %q, want partial-list shutdown warning", stderr.String())
	}
}

func writeCityRuntimeConfig(t *testing.T, tomlPath, provider string) {
	t.Helper()
	clearInheritedBeadsEnv(t)
	writeCityRuntimeConfigNamed(t, tomlPath, "test-city", provider)
}

func writeCityRuntimeSoftReloadConfig(t *testing.T, tomlPath, shutdownTimeout string) {
	t.Helper()
	clearInheritedBeadsEnv(t)
	requireNoLeakedDoltAfterForPaths(t, filepath.Dir(tomlPath))
	skippedOrders := []string{
		"beads-health",
		"cross-rig-deps",
		"gate-sweep",
		"jsonl-export",
		"reaper",
		"order-tracking-sweep",
		"orphan-sweep",
		"prune-branches",
		"spawn-storm-detect",
		"wisp-compact",
	}
	var buf strings.Builder
	buf.WriteString("[workspace]\nname = \"test-city\"\n\n")
	buf.WriteString("[beads]\nprovider = \"file\"\n\n")
	buf.WriteString("[session]\nprovider = \"fake\"\n\n")
	buf.WriteString("[orders]\nskip = [")
	for i, name := range skippedOrders {
		if i > 0 {
			buf.WriteString(", ")
		}
		fmt.Fprintf(&buf, "%q", name)
	}
	buf.WriteString("]\n")
	if shutdownTimeout != "" {
		buf.WriteString("\n[daemon]\nshutdown_timeout = \"")
		buf.WriteString(shutdownTimeout)
		buf.WriteString("\"\n")
	}
	if err := os.WriteFile(tomlPath, []byte(buf.String()), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func loadCityRuntimeControllerConfig(t *testing.T, cityPath string) (*config.City, string) {
	t.Helper()
	cfg, prov, err := loadCityConfigWithBuiltinPacks(cityPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	applyFeatureFlags(cfg)
	return cfg, config.Revision(fsys.OSFS{}, prov, cfg, cityPath)
}

func writeCityRuntimeConfigNamed(t *testing.T, tomlPath, name, provider string) {
	t.Helper()
	clearInheritedBeadsEnv(t)
	requireNoLeakedDoltAfterForPaths(t, filepath.Dir(tomlPath))
	data := []byte("[workspace]\nname = \"" + name + "\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"" + provider + "\"\n")
	if err := os.WriteFile(tomlPath, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeCityRuntimeConfigWithOneSecondShutdownTimeout(t *testing.T, tomlPath string) {
	t.Helper()
	clearInheritedBeadsEnv(t)
	requireNoLeakedDoltAfterForPaths(t, filepath.Dir(tomlPath))
	data := []byte("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n\n[daemon]\nshutdown_timeout = \"1s\"\n")
	if err := os.WriteFile(tomlPath, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func warningsContain(warnings []string, substr string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, substr) {
			return true
		}
	}
	return false
}

func writeCityRuntimeConfigWithIncludes(t *testing.T, tomlPath string, includes []string) {
	t.Helper()
	clearInheritedBeadsEnv(t)
	requireNoLeakedDoltAfterForPaths(t, filepath.Dir(tomlPath))
	var quoted []string
	for _, include := range includes {
		quoted = append(quoted, fmt.Sprintf("%q", include))
	}
	includesLine := ""
	if len(quoted) > 0 {
		includesLine = "includes = [" + strings.Join(quoted, ", ") + "]\n"
	}
	data := []byte("[workspace]\nname = \"test-city\"\n" + includesLine + "\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n")
	if err := os.WriteFile(tomlPath, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

// TestCityRuntimeReloadAcceptNotBlockedBySlowTick is the regression test
// for ga-8nbr: reload acceptance must not be starved by a slow reconciler
// tick body. Before the fix, reloadReqCh was drained only by the main
// select, which was also running tick bodies that can exceed the 5s
// accept timeout (e.g., a session-start wave waiting for startup_timeout).
// After the fix, a dedicated goroutine drains reloadReqCh so acceptance
// is bounded by mutex contention, not by tick body duration.
func TestCityRuntimeReloadAcceptNotBlockedBySlowTick(t *testing.T) {
	oldAccept := controllerReloadAcceptTimeout
	controllerReloadAcceptTimeout = 200 * time.Millisecond
	t.Cleanup(func() { controllerReloadAcceptTimeout = oldAccept })

	reloadReqCh := make(chan reloadRequest)
	pokeCh := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	cr := withLegacyWake(&CityRuntime{
		reloadReqCh: reloadReqCh,
		pokeCh:      pokeCh,
		configDirty: &atomic.Bool{},
		stderr:      io.Discard,
	})

	// Simulate the new accept goroutine from run(). Mirrors the
	// production loop so the test validates the actual acceptance
	// pathway, not a mock.
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			select {
			case <-ctx.Done():
				return
			case req := <-reloadReqCh:
				cr.safeTick(func() {
					cr.handleReloadRequest(&req)
				}, "reload-accept")
			}
		}
	}()

	// Simulate a slow reconciler tick holding the main goroutine. The
	// goroutine is separate from the accept loop so this test asserts
	// that the accept loop is NOT blocked by a busy reconciler.
	// Capture the delay locally so the goroutine's read does not race
	// with t.Cleanup restoring controllerReloadAcceptTimeout.
	tickBusyDelay := 3 * controllerReloadAcceptTimeout // 600ms: > accept timeout
	tickBusy := make(chan struct{})
	go func() {
		select {
		case <-time.After(tickBusyDelay):
		case <-ctx.Done():
		}
		close(tickBusy)
	}()

	// Send a reload request as the socket handler would.
	req := reloadRequest{
		acceptedCh: make(chan reloadControlReply, 1),
		doneCh:     make(chan reloadControlReply, 1),
	}
	sendStart := time.Now()
	select {
	case reloadReqCh <- req:
	case <-time.After(controllerReloadAcceptTimeout):
		t.Fatal("reloadReqCh send timed out — accept goroutine not draining")
	}
	sendElapsed := time.Since(sendStart)
	if sendElapsed > controllerReloadAcceptTimeout/2 {
		t.Fatalf("send took %s, want <%s (accept goroutine should be draining promptly)",
			sendElapsed, controllerReloadAcceptTimeout/2)
	}

	// Accept reply must arrive well before the slow "tick" finishes.
	select {
	case reply := <-req.acceptedCh:
		if reply.Outcome != reloadOutcomeAccepted {
			t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeAccepted)
		}
	case <-tickBusy:
		t.Fatal("accept reply did not arrive before simulated tick finished — starved by reconciler")
	case <-time.After(2 * controllerReloadAcceptTimeout):
		t.Fatal("accept reply did not arrive at all")
	}

	// activeReload must be staged under the mutex.
	cr.reloadMu.Lock()
	staged := cr.activeReload != nil
	cr.reloadMu.Unlock()
	if !staged {
		t.Fatal("activeReload not staged after acceptance")
	}
	if !cr.configDirty.Load() {
		t.Fatal("configDirty not set after acceptance")
	}

	cancel()
	<-acceptDone
}

func TestCityRuntimeRunEmitsStartupPhaseTimingLogs(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stderr := &lockedWriter{w: &bytes.Buffer{}}
	cr, runtimeErr := newCityRuntime(CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:      newDrainOps(sp),
		Rec:       events.Discard,
		OnStarted: func() { cancel() },
		Stdout:    io.Discard,
		Stderr:    stderr,
	})
	if runtimeErr != nil {
		t.Fatalf("building the city runtime: %v", runtimeErr)
	}

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)

	cr.run(ctx)

	out := stderr.w.(*bytes.Buffer).String()
	wantPhases := []string{"adoption-barrier", "config-reload", "startup-orders", "startup", "convergence-startup"}
	for _, phase := range wantPhases {
		marker := "startup phase=" + phase + " elapsed="
		if !strings.Contains(out, marker) {
			t.Errorf("stderr missing %q phase timing log\nstderr:\n%s", marker, out)
		}
	}
	if !strings.Contains(out, "startup ready elapsed=") {
		t.Errorf("stderr missing %q ready summary\nstderr:\n%s", "startup ready elapsed=", out)
	}
}

func TestCityRuntimeStartupWatchdogDumpsGoroutinesOnSlowStartup(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	// Force the watchdog to fire well before BuildFn completes.
	cfg.Daemon.StartReadyTimeout = "100ms"

	sp := runtime.NewFake()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stderr := &lockedWriter{w: &bytes.Buffer{}}
	var sleepOnce sync.Once
	cr, runtimeErr := newCityRuntime(CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			sleepOnce.Do(func() {
				// Sleep past startReadyTimeout/2 (50ms) so the watchdog
				// fires, but cap at a small bound so the test stays fast.
				select {
				case <-time.After(250 * time.Millisecond):
				case <-ctx.Done():
				}
			})
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:      newDrainOps(sp),
		Rec:       events.Discard,
		OnStarted: func() { cancel() },
		Stdout:    io.Discard,
		Stderr:    stderr,
	})
	if runtimeErr != nil {
		t.Fatalf("building the city runtime: %v", runtimeErr)
	}

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)

	cr.run(ctx)

	out := stderr.w.(*bytes.Buffer).String()
	if !strings.Contains(out, "startup watchdog") {
		t.Fatalf("stderr missing %q watchdog warning\nstderr:\n%s", "startup watchdog", out)
	}
	if !strings.Contains(out, "goroutine dump follows") {
		t.Fatalf("stderr missing goroutine dump marker\nstderr:\n%s", out)
	}
}

// TestCityRuntimeHandleReloadRequestForceClearsExpiredActive simulates a
// wedged reconciler tick that never cleared activeReload (the failure
// mode tracked by gco-r08): a fresh reload arrives, sees the slot has
// been resident longer than reloadActiveTTL, force-clears the stuck
// request with a timeout reply, and accepts the new one.
func TestCityRuntimeHandleReloadRequestForceClearsExpiredActive(t *testing.T) {
	prev := reloadActiveTTL
	reloadActiveTTL = 10 * time.Millisecond
	t.Cleanup(func() { reloadActiveTTL = prev })

	staleDone := make(chan reloadControlReply, 1)
	stale := &reloadRequest{
		doneCh:  staleDone,
		started: time.Now().Add(-time.Hour),
	}
	cr := withLegacyWake(&CityRuntime{
		pokeCh:       make(chan struct{}, 1),
		activeReload: stale,
	})

	req := &reloadRequest{
		acceptedCh: make(chan reloadControlReply, 1),
		doneCh:     make(chan reloadControlReply, 1),
	}
	cr.handleReloadRequest(req)

	cr.reloadMu.Lock()
	got := cr.activeReload
	cr.reloadMu.Unlock()
	if got != req {
		t.Fatalf("activeReload = %p, want new request %p", got, req)
	}

	select {
	case reply := <-staleDone:
		if reply.Outcome != reloadOutcomeTimeout {
			t.Fatalf("stale reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeTimeout)
		}
		if !strings.Contains(reply.Error, "force-cleared") {
			t.Fatalf("stale reply.Error = %q, want force-clear reason", reply.Error)
		}
	default:
		t.Fatal("stale activeReload did not receive timeout reply on force-clear")
	}

	select {
	case reply := <-req.acceptedCh:
		if reply.Outcome != reloadOutcomeAccepted {
			t.Fatalf("new request reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeAccepted)
		}
	default:
		t.Fatal("new request did not receive accepted reply")
	}

	if req.started.IsZero() {
		t.Fatal("new request.started not stamped on accept")
	}
}

// TestCityRuntimeHandleReloadRequestStillBusyWithinTTL covers the
// regression direction: as long as the existing activeReload is younger
// than reloadActiveTTL, the next request must still be rejected as
// busy. We must not turn the TTL escape valve into a routine
// preemption mechanism.
func TestCityRuntimeHandleReloadRequestStillBusyWithinTTL(t *testing.T) {
	prev := reloadActiveTTL
	reloadActiveTTL = time.Hour
	t.Cleanup(func() { reloadActiveTTL = prev })

	activeDone := make(chan reloadControlReply, 1)
	active := &reloadRequest{
		doneCh:  activeDone,
		started: time.Now(),
	}
	cr := withLegacyWake(&CityRuntime{
		pokeCh:       make(chan struct{}, 1),
		activeReload: active,
	})

	req := &reloadRequest{
		acceptedCh: make(chan reloadControlReply, 1),
		doneCh:     make(chan reloadControlReply, 1),
	}
	cr.handleReloadRequest(req)

	cr.reloadMu.Lock()
	got := cr.activeReload
	cr.reloadMu.Unlock()
	if got != active {
		t.Fatalf("activeReload changed under TTL; got %p want %p", got, active)
	}

	select {
	case reply := <-req.acceptedCh:
		if reply.Outcome != reloadOutcomeBusy {
			t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeBusy)
		}
	default:
		t.Fatal("request did not receive busy reply")
	}

	select {
	case reply := <-activeDone:
		t.Fatalf("active request received unexpected reply %+v", reply)
	default:
	}
}

// TestCityRuntimeClearActiveReloadIfRespectsIdentity covers the second
// half of the fix: when handleReloadRequest force-clears a wedged reload
// and accepts a fresh one, the original (now-unblocked) reconciler tick
// must not stomp on the new activeReload pointer when it finally runs
// its cleanup defer.
func TestCityRuntimeClearActiveReloadIfRespectsIdentity(t *testing.T) {
	old := &reloadRequest{doneCh: make(chan reloadControlReply, 1)}
	current := &reloadRequest{doneCh: make(chan reloadControlReply, 1)}

	cr := &CityRuntime{activeReload: current}

	if cleared := cr.clearActiveReloadIf(old); cleared {
		t.Fatal("clearActiveReloadIf cleared slot for a stale pointer")
	}
	cr.reloadMu.Lock()
	got := cr.activeReload
	cr.reloadMu.Unlock()
	if got != current {
		t.Fatalf("activeReload = %p, want %p (must not be stomped)", got, current)
	}

	if cleared := cr.clearActiveReloadIf(current); !cleared {
		t.Fatal("clearActiveReloadIf did not clear slot for the matching pointer")
	}
	cr.reloadMu.Lock()
	gotAfter := cr.activeReload
	cr.reloadMu.Unlock()
	if gotAfter != nil {
		t.Fatalf("activeReload = %p, want nil after identity-matched clear", gotAfter)
	}
}

func TestOrderTrackingRetentionWatchdog_SkipsWhenIntervalNotElapsed(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	// Seed 11 eligible beads (8 days old > 7d default TTL) so deletion would occur if the watchdog runs.
	seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+1)
	for i := range minClosedOrderTrackingRetained + 1 {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("skip-%02d", i),
			Title:     "order:skip",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-8*24*time.Hour + time.Duration(i)*time.Minute),
			Labels:    []string{"order-run:skip", labelOrderTracking},
			Ephemeral: true,
		})
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
		// Set last to now-1s: interval has not elapsed.
		orderTrackingRetentionWatchdogLast: now.Add(-time.Second),
	}
	cr.runOrderTrackingRetentionWatchdog(cr.cfg, now)

	// Bead skip-00 should still exist (watchdog skipped).
	if _, err := store.Get("skip-00"); err != nil {
		t.Fatalf("skip-00 should be preserved when watchdog skips: %v", err)
	}
}

func TestOrderTrackingRetentionWatchdog_PrunesEligibleBeads(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	// Beads are 8 days old (> 7d default TTL). The 2 oldest exceed the retain-10 floor.
	seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+2)
	for i := range minClosedOrderTrackingRetained + 2 {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("prune-%02d", i),
			Title:     "order:prune",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-8*24*time.Hour + time.Duration(i)*time.Minute),
			Labels:    []string{"order-run:prune", labelOrderTracking},
			Ephemeral: true,
		})
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
		// Zero last: watchdog fires immediately.
	}
	cr.runOrderTrackingRetentionWatchdog(cr.cfg, now)

	// 2 oldest beads (prune-00, prune-01) should be deleted.
	for _, id := range []string{"prune-00", "prune-01"} {
		if _, err := store.Get(id); !errors.Is(err, beads.ErrNotFound) {
			t.Fatalf("Get(%s) err = %v, want ErrNotFound (should be pruned)", id, err)
		}
	}
	// Remaining 10 beads (retain floor) should be preserved.
	for i := 2; i < minClosedOrderTrackingRetained+2; i++ {
		id := fmt.Sprintf("prune-%02d", i)
		if _, err := store.Get(id); err != nil {
			t.Fatalf("%s should be preserved at retain floor: %v", id, err)
		}
	}
}

func TestOrderTrackingRetentionWatchdog_LogsPrunedCount(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	// Beads are 8 days old (> 7d default TTL). One exceeds the retain-10 floor.
	seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+1)
	for i := range minClosedOrderTrackingRetained + 1 {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("log-%02d", i),
			Title:     "order:log",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-8*24*time.Hour + time.Duration(i)*time.Minute),
			Labels:    []string{"order-run:log", labelOrderTracking},
			Ephemeral: true,
		})
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	var stderrBuf bytes.Buffer
	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              &stderrBuf,
		logPrefix:           "gc test",
	}
	cr.runOrderTrackingRetentionWatchdog(cr.cfg, now)

	got := stderrBuf.String()
	if !strings.Contains(got, "pruned") {
		t.Fatalf("stderr = %q, want 'pruned' in output", got)
	}
	if !strings.Contains(got, "1") {
		t.Fatalf("stderr = %q, want pruned count in output", got)
	}
}

func TestOrderTrackingRetentionWatchdog_NilCfgSkipsWithoutPanic(t *testing.T) {
	requireNoLeakedDoltAfterForPaths(t, repoRootForLint(t))
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 nil, // nil cfg: watchdog must not panic
		standaloneCityStore: beads.NewMemStore(),
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	// Must not panic.
	cr.runOrderTrackingRetentionWatchdog(cr.cfg, now)
}

func TestOrderTrackingRetentionWatchdog_StampsLastAfterFiring(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	store := beads.NewMemStore()
	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	cr.runOrderTrackingRetentionWatchdog(cr.cfg, now)

	if !cr.orderTrackingRetentionWatchdogLast.Equal(now) {
		t.Fatalf("orderTrackingRetentionWatchdogLast = %v, want %v", cr.orderTrackingRetentionWatchdogLast, now)
	}
	// Second call within the interval must not update the timestamp.
	later := now.Add(time.Minute)
	cr.runOrderTrackingRetentionWatchdog(cr.cfg, later)
	if !cr.orderTrackingRetentionWatchdogLast.Equal(now) {
		t.Fatalf("orderTrackingRetentionWatchdogLast = %v, want unchanged %v", cr.orderTrackingRetentionWatchdogLast, now)
	}
}

// seedRetentionWatchdogCity builds a CityRuntime whose cityPath points at a
// scratch city carrying one legacy backup_state.json stamped at backupAge, plus
// a store holding minClosedOrderTrackingRetained+2 prunable beads. Every other
// TestOrderTrackingRetentionWatchdog_* case leaves cityPath empty, which skips
// the doctor.BulkDeleteSafe guard entirely; these two exercise it.
func seedRetentionWatchdogCity(t *testing.T, now time.Time, backupAge time.Duration) (*CityRuntime, beads.Store, *bytes.Buffer) {
	t.Helper()
	cityDir := t.TempDir()
	backupDir := filepath.Join(cityDir, ".beads", "backup")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", backupDir, err)
	}
	stateJSON := fmt.Sprintf(`{"timestamp":%q}`, now.Add(-backupAge).Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(backupDir, "backup_state.json"), []byte(stateJSON), 0o644); err != nil {
		t.Fatalf("write backup_state.json: %v", err)
	}

	// Beads are 8 days old (> 7d default TTL); the 2 oldest exceed the retain-10 floor.
	seed := make([]beads.Bead, 0, minClosedOrderTrackingRetained+2)
	for i := range minClosedOrderTrackingRetained + 2 {
		seed = append(seed, beads.Bead{
			ID:        fmt.Sprintf("guard-%02d", i),
			Title:     "order:guard",
			Status:    "closed",
			Type:      "task",
			CreatedAt: now.Add(-8*24*time.Hour + time.Duration(i)*time.Minute),
			Labels:    []string{"order-run:guard", labelOrderTracking},
			Ephemeral: true,
		})
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	var stderrBuf bytes.Buffer
	cr := &CityRuntime{
		cityName:            "test-city",
		cityPath:            cityDir,
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              &stderrBuf,
		logPrefix:           "gc test",
	}
	return cr, store, &stderrBuf
}

func TestOrderTrackingRetentionWatchdog_SkipsBulkDeleteWhenBackupStale(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	// 48h since the last backup, past the 24h bulkDeleteMaxAge default.
	cr, store, stderrBuf := seedRetentionWatchdogCity(t, now, 48*time.Hour)

	cr.runOrderTrackingRetentionWatchdog(cr.cfg, now)

	// Nothing may be deleted while the recovery point is stale.
	for i := range minClosedOrderTrackingRetained + 2 {
		id := fmt.Sprintf("guard-%02d", i)
		if _, err := store.Get(id); err != nil {
			t.Fatalf("%s should be preserved when the backup is stale: %v", id, err)
		}
	}
	if got := stderrBuf.String(); !strings.Contains(got, "skipping bulk delete") {
		t.Fatalf("stderr = %q, want 'skipping bulk delete' in output", got)
	}
	// The interval stamp is consumed even on the skip path, so a blocked
	// watchdog does not re-scan on every tick.
	if !cr.orderTrackingRetentionWatchdogLast.Equal(now) {
		t.Fatalf("orderTrackingRetentionWatchdogLast = %v, want %v", cr.orderTrackingRetentionWatchdogLast, now)
	}
}

func TestOrderTrackingRetentionWatchdog_PrunesWhenBackupFresh(t *testing.T) {
	now := time.Date(2026, 6, 7, 12, 0, 0, 0, time.UTC)
	// 1h since the last backup, well inside the 24h bulkDeleteMaxAge default.
	cr, store, stderrBuf := seedRetentionWatchdogCity(t, now, time.Hour)

	cr.runOrderTrackingRetentionWatchdog(cr.cfg, now)

	if got := stderrBuf.String(); strings.Contains(got, "skipping bulk delete") {
		t.Fatalf("stderr = %q, want no skip with a fresh backup", got)
	}
	for _, id := range []string{"guard-00", "guard-01"} {
		if _, err := store.Get(id); !errors.Is(err, beads.ErrNotFound) {
			t.Fatalf("Get(%s) err = %v, want ErrNotFound (should be pruned)", id, err)
		}
	}
	for i := 2; i < minClosedOrderTrackingRetained+2; i++ {
		id := fmt.Sprintf("guard-%02d", i)
		if _, err := store.Get(id); err != nil {
			t.Fatalf("%s should be preserved at the retain floor: %v", id, err)
		}
	}
}

func TestWarnIfClosedOrderTrackingBacklogLarge_SilentAtThreshold(t *testing.T) {
	// 100 closed beads: at the threshold, no warning (fires only when > 100).
	seed := make([]beads.Bead, 100)
	for i := range seed {
		seed[i] = beads.Bead{
			ID:     fmt.Sprintf("ot-%03d", i),
			Status: "closed",
			Labels: []string{labelOrderTracking},
		}
	}
	store := beads.NewMemStoreFrom(200, seed, nil)
	var buf bytes.Buffer
	warnIfClosedOrderTrackingBacklogLarge([]beads.Store{store}, &buf)
	if buf.Len() > 0 {
		t.Fatalf("got unexpected warning at count=100: %q", buf.String())
	}
}

func TestWarnIfClosedOrderTrackingBacklogLarge_FiresAboveThreshold(t *testing.T) {
	// 101 closed beads: above the threshold, warning must fire.
	seed := make([]beads.Bead, 101)
	for i := range seed {
		seed[i] = beads.Bead{
			ID:     fmt.Sprintf("ot-%03d", i),
			Status: "closed",
			Labels: []string{labelOrderTracking},
		}
	}
	store := beads.NewMemStoreFrom(200, seed, nil)
	var buf bytes.Buffer
	warnIfClosedOrderTrackingBacklogLarge([]beads.Store{store}, &buf)
	got := buf.String()
	if !strings.Contains(got, "101") {
		t.Fatalf("warning = %q, want count 101", got)
	}
	if !strings.Contains(got, "gc start:") {
		t.Fatalf("warning = %q, missing 'gc start:' prefix", got)
	}
}

func TestWarnIfClosedOrderTrackingBacklogLarge_CapFormatAtLimit(t *testing.T) {
	// 1001 closed beads: at the list limit, count displays as "≥1001".
	seed := make([]beads.Bead, 1001)
	for i := range seed {
		seed[i] = beads.Bead{
			ID:     fmt.Sprintf("ot-%04d", i),
			Status: "closed",
			Labels: []string{labelOrderTracking},
		}
	}
	store := beads.NewMemStoreFrom(1100, seed, nil)
	var buf bytes.Buffer
	warnIfClosedOrderTrackingBacklogLarge([]beads.Store{store}, &buf)
	got := buf.String()
	if !strings.Contains(got, "≥1001") {
		t.Fatalf("warning = %q, want ≥1001 cap format", got)
	}
}

func TestWarnIfClosedOrderTrackingBacklogLarge_SilentOnNilStore(_ *testing.T) {
	// nil store: must not panic.
	warnIfClosedOrderTrackingBacklogLarge([]beads.Store{nil}, io.Discard)
}

// TestWarnIfClosedOrderTrackingBacklogLarge_CountsStoresTogether is the split
// city: a converged one holds its pre-cutover backlog in the work ledger and
// everything since in the orders binding. Neither half clears the threshold on
// its own, so a per-store test stays silent on a city holding 120.
func TestWarnIfClosedOrderTrackingBacklogLarge_CountsStoresTogether(t *testing.T) {
	seedClosed := func(prefix string, n int) beads.Store {
		seed := make([]beads.Bead, n)
		for i := range seed {
			seed[i] = beads.Bead{
				ID:     fmt.Sprintf("%s-%03d", prefix, i),
				Status: "closed",
				Labels: []string{labelOrderTracking},
			}
		}
		return beads.NewMemStoreFrom(200, seed, nil)
	}

	var buf bytes.Buffer
	warnIfClosedOrderTrackingBacklogLarge([]beads.Store{seedClosed("work", 60), seedClosed("bind", 60)}, &buf)
	got := buf.String()
	if !strings.Contains(got, "120") {
		t.Fatalf("warning = %q, want the combined count 120; a per-store threshold halves the advisory's sensitivity on exactly the split cities it was extended for", got)
	}
	if strings.Count(got, "gc start:") != 1 {
		t.Fatalf("warning = %q, want one advisory line for the city", got)
	}
}

// TestNewCityRuntimeWiresAssignedWorkDeferTracker pins the assigned-work defer
// tracker into the runtime's construction, not merely into the option that
// consumes it. The tracker is the same-bead backstop the idle-kill ladder
// consults; its behavior tests all drive withAssignedWorkDeferTracker directly,
// so dropping cr.adt from newCityRuntime leaves every one of them green while
// the backstop is dead in production. That has happened once already, during a
// branch split, and only the unused-symbol linter noticed, because the builder
// happened to lose its last caller at the same time. Losing just the
// construction call would be silent.
func TestNewCityRuntimeWiresAssignedWorkDeferTracker(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()

	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "test-city",
		TomlPath: tomlPath,
		Cfg:      cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: io.Discard,
		Stderr: io.Discard,
	})

	if cr.adt == nil {
		t.Fatal("newCityRuntime left adt nil: the idle-kill same-bead defer backstop is not wired")
	}

	// Construction alone is not the whole wiring: the tracker also has to be
	// HANDED to the reconcile pass. Applying the option here would only prove
	// the option works, which no one doubts, and would stay green with the
	// production call deleted. So pin the production call site, the way this
	// package already pins call sites (TestGCNonTestFilesStayOnWorkerBoundary).
	//
	// Pin it through the PARSER rather than a substring search. A text search
	// cannot tell code from a comment, so commenting the argument out would
	// leave the backstop dead in production with this test still green; the
	// parser only ever sees the call if the compiler does too.
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "city_runtime.go", nil, 0)
	if err != nil {
		t.Fatalf("parse city_runtime.go: %v", err)
	}
	handed := false
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn, ok := call.Fun.(*ast.Ident)
		if !ok || fn.Name != "withAssignedWorkDeferTracker" || len(call.Args) != 1 {
			return true
		}
		sel, ok := call.Args[0].(*ast.SelectorExpr)
		if ok && sel.Sel != nil && sel.Sel.Name == "adt" {
			handed = true
			return false
		}
		return true
	})
	if !handed {
		t.Fatal("city_runtime.go no longer hands the constructed tracker to the reconcile pass: the backstop is dead in production while every behavior test that drives the option directly stays green")
	}
}

// TestCityRuntimeWiresSessionEventPumpCallSites pins the two production call
// sites that wire cr.sessionEvents: construction plus the initial subscribe
// in run(), and the re-point in reloadConfigTraced() when the provider
// changes. Every pump behavior test in session_event_pump_test.go constructs
// a sessionEventPump directly and never drives CityRuntime.run or a reload,
// so deleting either wiring line would leave those tests green while the
// event-driven poke is dead in production (the same hazard
// TestNewCityRuntimeWiresAssignedWorkDeferTracker pins for cr.adt).
//
// Pin it through the PARSER rather than a substring search: a text search
// cannot tell code from a comment, so commenting a line out would leave the
// backstop dead in production with this test still green.
func TestCityRuntimeWiresSessionEventPumpCallSites(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "city_runtime.go", nil, 0)
	if err != nil {
		t.Fatalf("parse city_runtime.go: %v", err)
	}

	constructed := false // cr.sessionEvents = newSessionEventPump(...)
	restarted := false   // cr.sessionEvents.restart(cr.sp) in run()
	repointed := false   // cr.sessionEvents.restart(nextSp) in reloadConfigTraced()

	isSessionEventsSelector := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || sel.Sel == nil || sel.Sel.Name != "sessionEvents" {
			return false
		}
		recv, ok := sel.X.(*ast.Ident)
		return ok && recv.Name == "cr"
	}

	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.AssignStmt:
			if len(node.Lhs) == 1 && len(node.Rhs) == 1 && isSessionEventsSelector(node.Lhs[0]) {
				if call, ok := node.Rhs[0].(*ast.CallExpr); ok {
					if fn, ok := call.Fun.(*ast.Ident); ok && fn.Name == "newSessionEventPump" {
						constructed = true
					}
				}
			}
		case *ast.CallExpr:
			sel, ok := node.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel == nil || sel.Sel.Name != "restart" || len(node.Args) != 1 {
				return true
			}
			if !isSessionEventsSelector(sel.X) {
				return true
			}
			switch arg := node.Args[0].(type) {
			case *ast.SelectorExpr:
				if arg.Sel != nil && arg.Sel.Name == "sp" {
					restarted = true
				}
			case *ast.Ident:
				if arg.Name == "nextSp" {
					repointed = true
				}
			}
		}
		return true
	})

	if !constructed {
		t.Fatal("city_runtime.go no longer constructs cr.sessionEvents via newSessionEventPump: the event-driven reconcile poke is dead in production")
	}
	if !restarted {
		t.Fatal("city_runtime.go no longer calls cr.sessionEvents.restart(cr.sp) in run(): startup never subscribes to the provider's session-event stream")
	}
	if !repointed {
		t.Fatal("city_runtime.go no longer calls cr.sessionEvents.restart(nextSp) on provider change: a reload leaves the pump subscribed to the stale provider")
	}
}

// capacityRefusingProvider refuses every start with a typed capacity error
// while refusing is set.
type capacityRefusingProvider struct {
	*runtime.Fake
	refusing bool
}

func (p *capacityRefusingProvider) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if p.refusing {
		p.Fake.Start(ctx, name, cfg) //nolint:errcheck // records the call; the refusal below is the result
		p.Stop(name)                 //nolint:errcheck
		return capacityRefusal(name, "")
	}
	return p.Fake.Start(ctx, name, cfg)
}

// newCapacityRefusingRuntime builds a city runtime whose only agent (an
// always-on pool of one) is served by upstream "broker" and whose provider
// refuses every start with a capacity error. guard may be nil, which leaves
// the runtime to build its own.
func newCapacityRefusingRuntime(t *testing.T, agentName, startCommand string, guard *endpointCapacityGuard) (*CityRuntime, *capacityRefusingProvider) {
	t.Helper()
	cityPath := t.TempDir()
	one := 1
	cfg := &config.City{
		Upstreams: map[string]config.UpstreamSpec{"broker": {}},
		Agents: []config.Agent{{
			Name:              agentName,
			StartCommand:      startCommand,
			Upstream:          "broker",
			MinActiveSessions: &one,
			MaxActiveSessions: &one,
		}},
	}
	sp := &capacityRefusingProvider{Fake: runtime.NewFake(), refusing: true}
	cr := &CityRuntime{
		cityPath:      cityPath,
		cityName:      "test-city",
		cfg:           cfg,
		sp:            sp,
		dops:          newDrainOps(sp),
		rec:           events.Discard,
		sessionDrains: newDrainTracker(),
		logPrefix:     "gc test",
		stdout:        io.Discard,
		stderr:        io.Discard,
		capacityGuard: guard,
		// No managed Dolt here: the preflight must not exec the beads script.
		managedDoltHealth: func(context.Context, string) error { return nil },
	}
	cr.buildFnWithSessionBeads = supervisorBuildAgentsFnWithSessionBeads(cityPath, "test-city", io.Discard)
	cr.setControllerState(&controllerState{
		cfg:           cfg,
		sp:            sp,
		beadStores:    map[string]beads.Store{},
		cityBeadStore: beads.NewMemStore(),
		eventProv:     events.NewFake(),
		cityName:      "test-city",
		cityPath:      cityPath,
	})
	return cr, sp
}

func (p *capacityRefusingProvider) startCalls() int {
	n := 0
	for _, call := range p.SnapshotCalls() {
		if call.Method == "Start" {
			n++
		}
	}
	return n
}

func requireBrokerOpen(t *testing.T, cr *CityRuntime) {
	t.Helper()
	if snap := cr.capacityGuard.Snapshot(); len(snap) != 1 || snap[0].Key != "upstream:broker" || snap[0].State != resilience.StateOpen {
		t.Fatalf("guard snapshot = %+v, want upstream:broker open after the refused start", snap)
	}
}

func TestControlDispatcherTick_UsesEndpointCapacityGuard(t *testing.T) {
	// A fake clock keeps the second tick inside the backoff regardless of jitter.
	clk := &clock.Fake{Time: time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)}
	cr, sp := newCapacityRefusingRuntime(t, config.ControlDispatcherAgentName, config.ControlDispatcherStartCommandFor("{{.Agent}}"), newEndpointCapacityGuard(clk.Now))

	cr.controlDispatcherTick(context.Background())
	if sp.startCalls() != 1 {
		t.Fatalf("first dispatcher tick Start calls = %d, want 1", sp.startCalls())
	}
	requireBrokerOpen(t, cr)

	sp.refusing = false
	cr.controlDispatcherTick(context.Background())
	if sp.startCalls() != 1 {
		t.Fatalf("Start calls after the second tick = %d, want no new start while the endpoint is open", sp.startCalls())
	}
}

// TestCityRuntimeTick_UsesEndpointCapacityGuard proves the main tick builds
// the runtime's guard and passes it to its starts.
func TestCityRuntimeTick_UsesEndpointCapacityGuard(t *testing.T) {
	cr, sp := newCapacityRefusingRuntime(t, "worker", "worker-cmd", nil)
	dirty := &atomic.Bool{}
	lastProviderName := ""
	prevPoolRunning := make(map[string]bool)

	cr.tick(context.Background(), dirty, &lastProviderName, cr.cityPath, &prevPoolRunning, "poke")
	if !cr.waitForAsyncStarts() {
		t.Fatal("async starts did not settle after the main tick")
	}
	if sp.startCalls() != 1 {
		t.Fatalf("main tick Start calls = %d, want 1", sp.startCalls())
	}
	requireBrokerOpen(t, cr)
}

func TestCityRuntimeReapStaleSessionBeads_HonorsEndpointHold(t *testing.T) {
	cr, _ := newCapacityRefusingRuntime(t, "worker", "worker-cmd", nil)
	store := cr.sessionsBeadStore().Store
	// The runtime's reaper runs on the real clock, so the row is 11 minutes
	// old in real time: past every lease window.
	old := time.Now().Add(-11 * time.Minute).UTC().Format(time.RFC3339)
	row, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":              "worker-held",
			"template":                  "worker",
			"state":                     "creating",
			"pending_create_claim":      "true",
			"pending_create_started_at": old,
			"generation":                "1",
			"instance_token":            "tok",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	guard := cr.ensureEndpointCapacityGuard()
	ticket, _ := guard.Admit("upstream:broker", row.ID, "worker")
	ticket.Resolve(verdictCapacity)

	if n := cr.reapStaleSessionBeads(newSeatWork(cr.workLegs())); n != 0 {
		t.Fatalf("reaped %d rows, want the row held while its endpoint refuses", n)
	}
}

// wedgedListingProvider models the default tmux runtime with a wedged server:
// its listing is attested complete, but ListRunning fails, and every
// per-name probe (slow, on a real wedged server) cannot tell running from
// gone. It counts the per-name reads it is asked for.
//
// With Fake.ListingUnattested set it models the t3bridge runtime with its
// bridge down instead: unattested, every call retried for its connect window
// and then failed with ErrRuntimeUnavailable.
type wedgedListingProvider struct {
	*runtime.Fake
	probes atomic.Int64
}

func (p *wedgedListingProvider) ListRunning(string) ([]string, error) {
	return nil, errors.New("tmux list-sessions: server not responding")
}

func (p *wedgedListingProvider) IsRunning(string) bool {
	p.probes.Add(1)
	return false
}

func (p *wedgedListingProvider) ObserveLivenessWithError(name string, _ []string) (runtime.Liveness, error) {
	p.probes.Add(1)
	// What the state cache last saw, which it cannot vouch for.
	stale := p.Fake.IsRunning(name)
	return runtime.Liveness{Running: stale, Alive: stale}, fmt.Errorf("observing tmux session %q: %w", name, runtime.ErrRuntimeUnavailable)
}

// A runtime that attests its listing complete already lists the city's
// fleet, so a shutdown whose listing failed (a wedged tmux server) must not
// fall back to probing every session row the store records: each probe would
// time out, every row would read unknown and be stopped one by one, and a
// bounded stop would run for minutes.
func TestCityRuntimeShutdownDoesNotProbeRecordedSessionsOnAnAttestedRuntimeWhoseListFails(t *testing.T) {
	for _, timeout := range []string{"0s", "1s"} {
		t.Run("shutdown_timeout="+timeout, func(t *testing.T) {
			store := beads.NewMemStore()
			for _, md := range []map[string]string{
				{"session_name": "worker-1", "template": "worker", "state": "awake"},
				{"session_name": "worker-2", "template": "worker", "state": "awake"},
				{"session_name": "worker-asleep", "template": "worker", "state": "asleep"},
				{"session_name": "worker-draining", "template": "worker", "state": "draining"},
			} {
				if _, err := store.Create(beads.Bead{Title: md["session_name"], Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: md}); err != nil {
					t.Fatalf("Create: %v", err)
				}
			}
			sp := &wedgedListingProvider{Fake: runtime.NewFake()}
			if !runtime.ListRunningAttested(sp) {
				t.Fatal("the test provider must attest its listing, as tmux does")
			}
			var stdout, stderr lockedBuffer
			cr := &CityRuntime{
				cfg: &config.City{
					Workspace: config.Workspace{Name: "test-city"},
					Daemon:    config.DaemonConfig{ShutdownTimeout: timeout},
				},
				sp:                  sp,
				rec:                 events.Discard,
				standaloneCityStore: store,
				stdout:              &stdout,
				stderr:              &stderr,
			}
			markOwnedForTest(cr)

			cr.shutdown()

			if got := sp.probes.Load(); got != 0 {
				t.Errorf("shutdown made %d per-name probe(s) on an attested runtime whose list failed, want 0; stdout = %q", got, stdout.String())
			}
			if strings.Contains(stdout.String(), "state unknown") {
				t.Errorf("shutdown stopped recorded sessions as unknown on an attested runtime; stdout = %q", stdout.String())
			}
		})
	}
}

// A runtime discarded before run() took ownership of the city (a supervisor
// init failure) leaves the sessions the store records for the runtime that
// will adopt them: its shutdown does not sweep them on a blind runtime.
func TestCityRuntimeShutdownOfAnUnownedRuntimeLeavesRecordedSessions(t *testing.T) {
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{Title: "worker-1", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{"session_name": "worker-1", "template": "worker", "state": "awake"}}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	fake := runtime.NewFake()
	if err := fake.Start(context.Background(), "worker-1", runtime.Config{}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	var stdout, stderr lockedBuffer
	cr := &CityRuntime{
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
			Daemon:    config.DaemonConfig{ShutdownTimeout: "0s"},
		},
		sp:                  blindListProvider{fake},
		rec:                 events.Discard,
		standaloneCityStore: store,
		stdout:              &stdout,
		stderr:              &stderr,
	}

	cr.shutdown()

	if !fake.IsRunning("worker-1") {
		t.Fatalf("an unowned runtime's shutdown stopped a recorded session; stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
}

// countingExecProvider models an exec runtime pack: it embeds only the
// runtime.Provider interface, so it has none of the optional capabilities
// (no error-bearing liveness, no attestation), its listing is blind, and it
// counts the per-name reads each of which is a round trip on a remote pack.
type countingExecProvider struct {
	runtime.Provider
	fake            *runtime.Fake
	exitOnInterrupt bool
	mu              sync.Mutex
	calls           map[string]map[string]int // method -> name -> count
	log             map[string][]string       // name -> methods, in call order
}

func newCountingExecProvider(fake *runtime.Fake) *countingExecProvider {
	return &countingExecProvider{Provider: fake, fake: fake, calls: make(map[string]map[string]int)}
}

func (p *countingExecProvider) count(method, name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.calls[method] == nil {
		p.calls[method] = make(map[string]int)
	}
	p.calls[method][name]++
	if p.log == nil {
		p.log = make(map[string][]string)
	}
	p.log[name] = append(p.log[name], method)
}

// callsAfter returns the methods called on name after its last Interrupt.
func (p *countingExecProvider) callsAfter(name string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	calls := p.log[name]
	if i := slices.Index(calls, "Interrupt"); i >= 0 {
		return slices.Clone(calls[i+1:])
	}
	return nil
}

// callsBefore returns the methods called on name before its first Interrupt
// (all of them when it was never interrupted).
func (p *countingExecProvider) callsBefore(name string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	calls := p.log[name]
	if i := slices.Index(calls, "Interrupt"); i >= 0 {
		return slices.Clone(calls[:i])
	}
	return slices.Clone(calls)
}

func (p *countingExecProvider) counts(method string) map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.calls[method])
}

func (p *countingExecProvider) reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = make(map[string]map[string]int)
	p.log = nil
}

func (p *countingExecProvider) ListRunning(string) ([]string, error) { return nil, nil }

func (p *countingExecProvider) IsRunning(name string) bool {
	p.count("IsRunning", name)
	return p.fake.IsRunning(name)
}

func (p *countingExecProvider) GetMeta(name, key string) (string, error) {
	p.count("GetMeta", name)
	return p.fake.GetMeta(name, key)
}

func (p *countingExecProvider) IsAttached(name string) bool {
	p.count("IsAttached", name)
	return p.fake.IsAttached(name)
}

func (p *countingExecProvider) GetLastActivity(name string) (time.Time, error) {
	p.count("GetLastActivity", name)
	return p.fake.GetLastActivity(name)
}

func (p *countingExecProvider) Interrupt(name string) error {
	p.count("Interrupt", name)
	if err := p.fake.Interrupt(name); err != nil {
		return err
	}
	if p.exitOnInterrupt {
		return p.fake.Stop(name)
	}
	return nil
}

// Each per-name read of a name the runtime cannot list is one provider op
// (stopProbeRunning): on an exec pack the full worker observation also reads
// metadata, attachment and activity, several round trips per name, which
// outlasts the caller's wait on a city of any size. The store sweep,
// unlistedSessionSet, the grace-window poll and pass 2 each read a name at
// most once.
func TestStopReadsUnlistedSessionsWithOneProbeEach(t *testing.T) {
	assertOneIsRunningEach := func(t *testing.T, sp *countingExecProvider, phase string, want map[string]int) {
		t.Helper()
		if got := sp.counts("IsRunning"); !maps.Equal(got, want) {
			t.Errorf("%s: IsRunning calls = %v, want %v", phase, got, want)
		}
		for _, method := range []string{"GetMeta", "IsAttached", "GetLastActivity"} {
			if got := sp.counts(method); len(got) > 0 {
				t.Errorf("%s: %s calls = %v, want none (the per-name read is the bare liveness probe)", phase, method, got)
			}
		}
		sp.reset()
	}

	t.Run("phases", func(t *testing.T) {
		fake := runtime.NewFake()
		startStopTestSessions(t, fake, "up-1", "up-2")
		sp := newCountingExecProvider(fake)
		store := beads.NewMemStore()
		for _, md := range []map[string]string{
			{"session_name": "up-1", "template": "worker", "state": "awake"},
			{"session_name": "up-2", "template": "worker", "state": "awake"},
			{"session_name": "down", "template": "worker", "state": "asleep"},
		} {
			if _, err := store.Create(beads.Bead{Title: md["session_name"], Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: md}); err != nil {
				t.Fatalf("Create: %v", err)
			}
		}
		all := map[string]int{"up-1": 1, "up-2": 1, "down": 1}

		got, err := storeRecordedRunningOutside(nil, sessionFrontDoor(store), sp, runtime.ListRunningAttested(sp), "test", io.Discard)
		if err != nil {
			t.Fatalf("storeRecordedRunningOutside: %v", err)
		}
		slices.Sort(got)
		if !slices.Equal(got, []string{"up-1", "up-2"}) {
			t.Errorf("storeRecordedRunningOutside = %v, want [up-1 up-2]", got)
		}
		assertOneIsRunningEach(t, sp, "store sweep", all)

		unlisted := unlistedSessionSet(sp, []string{"up-1", "up-2", "down"}, nil)
		if !maps.Equal(unlisted, map[string]bool{"up-1": true, "up-2": true}) {
			t.Errorf("unlistedSessionSet = %v, want up-1 and up-2", unlisted)
		}
		assertOneIsRunningEach(t, sp, "unlistedSessionSet", all)

		// The poll stops at the first name still up.
		if namesObservedExited(sp, []string{"down", "up-1", "up-2"}, time.Now().Add(time.Minute)) {
			t.Error("namesObservedExited = true with up-1 and up-2 running")
		}
		assertOneIsRunningEach(t, sp, "poll", map[string]int{"down": 1, "up-1": 1})

		// Names the caller's own sweep already probed are not probed again.
		if got := unlistedSessionSet(sp, []string{"up-1", "up-2"}, map[string]bool{"up-1": true, "up-2": true}); len(got) != 2 {
			t.Errorf("unlistedSessionSet with known names = %v, want both", got)
		}
		assertOneIsRunningEach(t, sp, "unlistedSessionSet over known names", nil)
	})

	t.Run("shutdown", func(t *testing.T) {
		// up-1 and up-2 exit on their interrupt. The sweep probes all three
		// rows once and hands up-1 and up-2 to gracefulStopAll as known, so
		// unlistedSessionSet does not probe them again; the first poll sees
		// both exited (one probe each) and pass 2 reads them once more.
		fake := runtime.NewFake()
		startStopTestSessions(t, fake, "up-1", "up-2")
		sp := newCountingExecProvider(fake)
		sp.exitOnInterrupt = true
		store := beads.NewMemStore()
		for _, md := range []map[string]string{
			{"session_name": "up-1", "template": "worker", "state": "awake"},
			{"session_name": "up-2", "template": "worker", "state": "awake"},
			{"session_name": "down", "template": "worker", "state": "asleep"},
		} {
			if _, err := store.Create(beads.Bead{Title: md["session_name"], Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: md}); err != nil {
				t.Fatalf("Create: %v", err)
			}
		}
		var stdout, stderr lockedBuffer
		cr := &CityRuntime{
			cfg: &config.City{
				Workspace: config.Workspace{Name: "test-city"},
				Daemon:    config.DaemonConfig{ShutdownTimeout: "5s"},
			},
			sp:                  sp,
			rec:                 events.Discard,
			standaloneCityStore: store,
			stdout:              &stdout,
			stderr:              &stderr,
		}
		markOwnedForTest(cr)

		cr.shutdown()

		if fake.IsRunning("up-1") || fake.IsRunning("up-2") {
			t.Fatalf("a recorded running session survived shutdown; stdout = %q, stderr = %q", stdout.String(), stderr.String())
		}
		// The interrupt itself goes through the worker boundary, which reads
		// the session as it always has; what this change adds is the sweep's
		// probe before it and the poll's and pass 2's after it.
		if got := sp.counts("IsRunning")["down"]; got != 1 {
			t.Errorf("the asleep row was probed %d time(s), want once (the sweep)", got)
		}
		for _, name := range []string{"up-1", "up-2"} {
			if got := sp.callsAfter(name); !slices.Equal(got, []string{"IsRunning", "IsRunning"}) {
				t.Errorf("%s: reads after its interrupt = %v, want [IsRunning IsRunning] (the poll and pass 2)", name, got)
			}
			// Before its interrupt: the sweep's probe, then the worker
			// boundary's own reads of the session it interrupts.
			// unlistedSessionSet reads nothing more, because the sweep handed
			// both names on as known.
			want := append([]string{"IsRunning"}, "IsRunning", "IsRunning", "IsAttached", "GetLastActivity", "IsRunning", "IsRunning", "IsRunning")
			if got := sp.callsBefore(name); !slices.Equal(got, want) {
				t.Errorf("%s: reads before its interrupt = %v, want %v (the sweep's probe, then the worker boundary's reads)", name, got, want)
			}
		}
	})
}

// recordedStopTestStore returns a store recording the given sessions.
func recordedStopTestStore(t *testing.T, sessions ...map[string]string) beads.Store {
	t.Helper()
	store := beads.NewMemStore()
	for _, md := range sessions {
		if _, err := store.Create(beads.Bead{Title: md["session_name"], Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: md}); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	return store
}

// A runtime that does not attest its listing but whose listing failed (the
// t3bridge runtime with its bridge not running: every call is retried for
// seconds, then fails) is unreachable, not blind. The store sweep is for a
// listing that answers but cannot see the fleet; here every per-row probe
// would wait out the retry window and read unknown, and each unknown row
// would be interrupted, waited for and stopped one by one, so a shutdown of
// seconds ran for minutes. Shutdown must make no per-row probe.
func TestCityRuntimeShutdownDoesNotProbeRecordedSessionsWhenAnUnattestedListingFails(t *testing.T) {
	for _, timeout := range []string{"0s", "1s"} {
		t.Run("shutdown_timeout="+timeout, func(t *testing.T) {
			store := recordedStopTestStore(t,
				map[string]string{"session_name": "worker-1", "template": "worker", "state": "awake"},
				map[string]string{"session_name": "worker-asleep", "template": "worker", "state": "asleep"},
				map[string]string{"session_name": "worker-draining", "template": "worker", "state": "draining"},
			)
			fake := runtime.NewFake()
			fake.ListingUnattested = true
			sp := &wedgedListingProvider{Fake: fake}
			if runtime.ListRunningAttested(sp) {
				t.Fatal("the test provider must not attest its listing, as t3bridge does not")
			}
			var stdout, stderr lockedBuffer
			cr := &CityRuntime{
				cfg: &config.City{
					Workspace: config.Workspace{Name: "test-city"},
					Daemon:    config.DaemonConfig{ShutdownTimeout: timeout},
				},
				sp:                  sp,
				rec:                 events.Discard,
				standaloneCityStore: store,
				stdout:              &stdout,
				stderr:              &stderr,
			}
			markOwnedForTest(cr)

			cr.shutdown()

			if got := sp.probes.Load(); got != 0 {
				t.Errorf("shutdown made %d per-name probe(s) on an unattested runtime whose list failed, want 0; stdout = %q", got, stdout.String())
			}
			if strings.Contains(stdout.String(), "state unknown") {
				t.Errorf("shutdown stopped recorded sessions as unknown on an unreachable runtime; stdout = %q", stdout.String())
			}
		})
	}
}

// recordedBlindShutdownRuntime returns an owned CityRuntime over a blind
// runtime (blindListProvider) whose store records w-1 and w-2 running and
// w-3 asleep, with force as its force-stop flag.
func recordedBlindShutdownRuntime(t *testing.T, timeout string, force *atomic.Bool) (*CityRuntime, *runtime.Fake, *lockedBuffer, *lockedBuffer) {
	t.Helper()
	store := recordedStopTestStore(t,
		map[string]string{"session_name": "w-1", "template": "w", "state": "awake"},
		map[string]string{"session_name": "w-2", "template": "w", "state": "active"},
		map[string]string{"session_name": "w-3", "template": "w", "state": "asleep"},
	)
	fake := runtime.NewFake()
	startStopTestSessions(t, fake, "w-1", "w-2")
	var stdout, stderr lockedBuffer
	cr := &CityRuntime{
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
			Daemon:    config.DaemonConfig{ShutdownTimeout: timeout},
		},
		sp:                  blindListProvider{fake},
		rec:                 events.Discard,
		standaloneCityStore: store,
		stdout:              &stdout,
		stderr:              &stderr,
		forceStopShutdown:   force,
	}
	markOwnedForTest(cr)
	return cr, fake, &stdout, &stderr
}

// A forced shutdown still sweeps the store on a blind runtime. `gc stop
// --force` with a controller up sets force before the shutdown begins, so a
// sweep that stopped probing once force was set probed nothing: the recorded
// sessions outlived the city while gc stop printed "City stopped.".
func TestCityRuntimeForcedShutdownStopsRecordedSessionsOnABlindRuntime(t *testing.T) {
	for _, timeout := range []string{"0s", "5s"} {
		t.Run("shutdown_timeout="+timeout, func(t *testing.T) {
			var force atomic.Bool
			force.Store(true)
			cr, fake, stdout, stderr := recordedBlindShutdownRuntime(t, timeout, &force)

			cr.shutdown()

			for _, name := range []string{"w-1", "w-2"} {
				if fake.IsRunning(name) {
					t.Errorf("%s survived a forced shutdown on a blind runtime; stdout = %q, stderr = %q", name, stdout.String(), stderr.String())
				}
			}
			if strings.Contains(stderr.String(), "not checked") {
				t.Errorf("a forced shutdown left recorded sessions unchecked; stderr = %q", stderr.String())
			}
		})
	}
}

// A supervisor-hosted gc stop forces the shutdown once shutdown_timeout has
// passed since the cancel. With an async start in flight, the shutdown is
// still waiting for it then, so force lands before the store sweep: the sweep
// must still stop the recorded running sessions.
func TestCityRuntimeShutdownForcedDuringAsyncStartWaitStopsRecordedSessions(t *testing.T) {
	var force atomic.Bool
	cr, fake, stdout, stderr := recordedBlindShutdownRuntime(t, "1s", &force)
	done, ok := cr.asyncStarts.start()
	if !ok {
		t.Fatal("could not register an async start")
	}
	defer done()
	// Force before the async-start wait expires, as stopManagedCity's
	// escalation does when its own wait (shutdown_timeout) elapses first.
	timer := time.AfterFunc(300*time.Millisecond, func() { force.Store(true) })
	defer timer.Stop()

	cr.shutdown()

	if !force.Load() {
		t.Fatal("the shutdown finished before force was requested; the test needs force set during the async-start wait")
	}
	for _, name := range []string{"w-1", "w-2"} {
		if fake.IsRunning(name) {
			t.Errorf("%s survived a shutdown forced during the async-start wait; stdout = %q, stderr = %q", name, stdout.String(), stderr.String())
		}
	}
}

// concurrencyGaugeProvider is a blind, unattested runtime whose liveness
// probes (IsRunning; it has no error-bearing observation) wait until want of
// them are in flight at once, and record the most seen in flight together. If
// that never happens, the first probe to reach a short deadline releases
// every probe, so a serial caller fails the test without waiting per probe. It models a backend whose probes each take a long
// op timeout: only probes sent together finish together.
type concurrencyGaugeProvider struct {
	blindListProvider
	want     int64
	inFlight atomic.Int64
	maxSeen  atomic.Int64
	probes   atomic.Int64

	once    sync.Once
	release chan struct{} // closed once want probes are in flight, or one gave up
}

func newConcurrencyGaugeProvider(fake *runtime.Fake, want int) *concurrencyGaugeProvider {
	return &concurrencyGaugeProvider{blindListProvider: blindListProvider{fake}, want: int64(want), release: make(chan struct{})}
}

func (p *concurrencyGaugeProvider) releaseAll() {
	p.once.Do(func() { close(p.release) })
}

func (p *concurrencyGaugeProvider) IsRunning(name string) bool {
	p.probes.Add(1)
	n := p.inFlight.Add(1)
	defer p.inFlight.Add(-1)
	for {
		seen := p.maxSeen.Load()
		if n <= seen || p.maxSeen.CompareAndSwap(seen, n) {
			break
		}
	}
	if n >= p.want {
		p.releaseAll()
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-p.release:
	case <-timer.C:
		p.releaseAll() // a serial caller would wait out every timeout
	}
	return p.Fake.IsRunning(name)
}

// The store sweep probes the recorded rows wider than the interrupt wave:
// on a blind runtime whose backend hangs, each probe waits out the op
// timeout (30 s on an exec pack), so probing in waves of the interrupt width
// added one op timeout per wave to every stop, forced or not.
func TestStoreRecordedSweepProbesRowsTogether(t *testing.T) {
	rows := defaultMaxParallelInterrupts + 8
	if rows > storeSweepMaxParallelProbes {
		t.Fatalf("test needs %d rows to fit in one sweep wave of %d", rows, storeSweepMaxParallelProbes)
	}
	var recorded []map[string]string
	for i := range rows {
		recorded = append(recorded, map[string]string{"session_name": fmt.Sprintf("worker-%d", i), "template": "worker", "state": "asleep"})
	}
	store := recordedStopTestStore(t, recorded...)
	sp := newConcurrencyGaugeProvider(runtime.NewFake(), rows)

	if got, err := storeRecordedRunningOutside(nil, sessionFrontDoor(store), sp, runtime.ListRunningAttested(sp), "shutdown", io.Discard); err != nil || len(got) != 0 {
		t.Errorf("storeRecordedRunningOutside = %v, %v, want none (no row is running)", got, err)
	}
	if got := sp.probes.Load(); got != int64(rows) {
		t.Errorf("probed %d row(s), want %d", got, rows)
	}
	if got := sp.maxSeen.Load(); got != int64(rows) {
		t.Errorf("at most %d probe(s) ran together, want all %d rows in one wave", got, rows)
	}
}

// A runtime that attests its listing complete gets no store sweep, even when
// its listing succeeds and leaves recorded rows out: a row an attested list
// does not show is gone. The sweep itself refuses such a runtime, and neither
// the shutdown nor the standalone stop probes a recorded row on one.
func TestStoreRecordedSweepSkipsAnAttestedRuntimeWhoseListingOmitsRows(t *testing.T) {
	rows := []map[string]string{
		{"session_name": "worker-awake", "template": "worker", "state": "awake"},
		{"session_name": "worker-draining", "template": "worker", "state": "draining"},
		{"session_name": "worker-asleep", "template": "worker", "state": "asleep"},
	}
	newProvider := func(t *testing.T) *probeCountingFake {
		t.Helper()
		sp := &probeCountingFake{Fake: runtime.NewFake()}
		if !runtime.ListRunningAttested(sp) {
			t.Fatal("the test provider must attest its listing")
		}
		return sp
	}

	t.Run("sweep", func(t *testing.T) {
		sp := newProvider(t)
		if got, err := storeRecordedRunningOutside(nil, sessionFrontDoor(recordedStopTestStore(t, rows...)), sp, runtime.ListRunningAttested(sp), "shutdown", io.Discard); err != nil || got != nil {
			t.Errorf("storeRecordedRunningOutside = %v, %v, want nil on an attested runtime", got, err)
		}
		if got := sp.probes.Load(); got != 0 {
			t.Errorf("the sweep made %d probe(s) on an attested runtime, want 0", got)
		}
	})

	t.Run("shutdown", func(t *testing.T) {
		for _, timeout := range []string{"0s", "1s"} {
			t.Run("shutdown_timeout="+timeout, func(t *testing.T) {
				sp := newProvider(t)
				var stdout, stderr lockedBuffer
				cr := &CityRuntime{
					cfg: &config.City{
						Workspace: config.Workspace{Name: "test-city"},
						Daemon:    config.DaemonConfig{ShutdownTimeout: timeout},
					},
					sp:                  sp,
					rec:                 events.Discard,
					standaloneCityStore: recordedStopTestStore(t, rows...),
					stdout:              &stdout,
					stderr:              &stderr,
				}
				markOwnedForTest(cr)

				cr.shutdown()

				if got := sp.probes.Load(); got != 0 {
					t.Errorf("shutdown made %d probe(s) on an attested runtime whose listing succeeded, want 0; stdout = %q, stderr = %q", got, stdout.String(), stderr.String())
				}
			})
		}
	})
}

// A name an attested runtime's successful listing does not show is gone:
// unlistedSessionSet probes nothing and returns nothing for it.
func TestUnlistedSessionSetTrustsAnAttestedListing(t *testing.T) {
	fake := runtime.NewFake()
	startStopTestSessions(t, fake, "listed")
	sp := &probeCountingFake{Fake: fake}
	if !runtime.ListRunningAttested(sp) {
		t.Fatal("the test provider must attest its listing")
	}
	if got := unlistedSessionSet(sp, []string{"listed", "omitted"}, nil); got != nil {
		t.Errorf("unlistedSessionSet = %v, want nil on an attested runtime", got)
	}
	if got := sp.probes.Load(); got != 0 {
		t.Errorf("unlistedSessionSet made %d per-name probe(s) on an attested runtime, want 0", got)
	}
}

// An unattested runtime whose listing fails vouches for no name:
// unlistedSessionSet returns every name, so each later read of them is per
// name whatever a later listing answers. It probes none of them itself.
func TestUnlistedSessionSetReturnsEveryNameWhenAnUnattestedListingFails(t *testing.T) {
	fake := runtime.NewFake()
	fake.ListingUnattested = true
	sp := &wedgedListingProvider{Fake: fake}
	got := unlistedSessionSet(sp, []string{"probed-before", "unprobed"}, map[string]bool{"probed-before": true})
	if want := map[string]bool{"probed-before": true, "unprobed": true}; !maps.Equal(got, want) {
		t.Errorf("unlistedSessionSet = %v, want %v", got, want)
	}
	if got := sp.probes.Load(); got != 0 {
		t.Errorf("unlistedSessionSet made %d per-name probe(s), want 0", got)
	}
}

// slowProbeFake is a probeCountingFake whose probe of slow answers only once
// until has passed: a backend whose probe outlasts the grace window.
type slowProbeFake struct {
	*probeCountingFake
	slow  string
	until time.Time
}

func (p *slowProbeFake) IsRunning(name string) bool {
	if name == p.slow {
		timer := time.NewTimer(time.Until(p.until))
		defer timer.Stop()
		<-timer.C
	}
	return p.probeCountingFake.IsRunning(name)
}

// namesObservedExited serves the grace-window poll, so it answers within the
// window: once its deadline has passed it probes no further name and does
// not read the names as exited. A backend that answers slowly cannot stretch
// the window by a probe per name.
func TestNamesObservedExitedStopsProbingAtItsDeadline(t *testing.T) {
	names := []string{"exited-1", "exited-2"}
	t.Run("before the deadline", func(t *testing.T) {
		sp := &probeCountingFake{Fake: runtime.NewFake()}
		if !namesObservedExited(sp, names, time.Now().Add(time.Minute)) {
			t.Error("namesObservedExited = false over exited names before its deadline, want true")
		}
		if got := sp.probes.Load(); got != int64(len(names)) {
			t.Errorf("probed %d name(s), want %d", got, len(names))
		}
	})
	t.Run("deadline passed", func(t *testing.T) {
		sp := &probeCountingFake{Fake: runtime.NewFake()}
		if namesObservedExited(sp, names, time.Now()) {
			t.Error("namesObservedExited = true past its deadline, want false")
		}
		if got := sp.probes.Load(); got != 0 {
			t.Errorf("probed %d name(s) past the deadline, want 0", got)
		}
	})
	t.Run("deadline passes during a probe", func(t *testing.T) {
		deadline := time.Now().Add(250 * time.Millisecond)
		sp := &slowProbeFake{probeCountingFake: &probeCountingFake{Fake: runtime.NewFake()}, slow: "exited-1", until: deadline}
		if namesObservedExited(sp, names, deadline) {
			t.Error("namesObservedExited = true after its deadline passed mid-walk, want false")
		}
		if got := sp.probes.Load(); got != 1 {
			t.Errorf("probed %d name(s), want only the 1 begun before the deadline", got)
		}
	})
}

// probeCountingFake is an attested Fake that counts per-name liveness reads
// (it has no error-bearing observation, so every probe is IsRunning).
type probeCountingFake struct {
	*runtime.Fake
	probes atomic.Int64
}

func (p *probeCountingFake) IsRunning(name string) bool {
	p.probes.Add(1)
	return p.Fake.IsRunning(name)
}

// wispGCReloadCityBase is a minimal fake-provider city; tests append a
// [daemon] (and optional [mail]) section to it.
const wispGCReloadCityBase = "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n"

// newWispGCReloadRuntime builds a city runtime from wispGCReloadCityBase+extra
// with the beads lifecycle stubbed, so reloadConfigTraced applies config edits.
func newWispGCReloadRuntime(t *testing.T, extra string) (*CityRuntime, string) {
	t.Helper()
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")
	if err := os.WriteFile(tomlPath, []byte(wispGCReloadCityBase+extra), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	var stdout, stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		LogPrefix: "gc reload",
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: &stderr,
	})
	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()

	prevStart := cityRuntimeStartBeadsLifecycle
	cityRuntimeStartBeadsLifecycle = func(string, string, *config.City, cityStoreRecord, io.Writer) error { return nil }
	t.Cleanup(func() { cityRuntimeStartBeadsLifecycle = prevStart })
	return cr, tomlPath
}

// applyWispGCReload rewrites the city config to wispGCReloadCityBase+extra and
// applies it, failing unless the reload is applied with a new revision.
func applyWispGCReload(t *testing.T, cr *CityRuntime, tomlPath, extra string) {
	t.Helper()
	oldRev := cr.configRev
	if err := os.WriteFile(tomlPath, []byte(wispGCReloadCityBase+extra), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cr.cityPath, nil, reloadSourceManual)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("reply.Outcome = %q (err %q), want %q", reply.Outcome, reply.Error, reloadOutcomeApplied)
	}
	if cr.configRev == oldRev {
		t.Fatal("configRev unchanged after reload")
	}
}

// stampWispGCLastRun records a pass at lastRun on cr's tracker and returns it.
func stampWispGCLastRun(t *testing.T, cr *CityRuntime, lastRun time.Time) *memoryWispGC {
	t.Helper()
	m, ok := cr.wg.(*memoryWispGC)
	if !ok {
		t.Fatalf("wisp GC tracker = %T, want *memoryWispGC", cr.wg)
	}
	m.lastRun = lastRun
	return m
}

// rebuiltWispGC returns cr's tracker after a reload, failing unless the reload
// replaced prev with a new *memoryWispGC.
func rebuiltWispGC(t *testing.T, cr *CityRuntime, prev *memoryWispGC) *memoryWispGC {
	t.Helper()
	m, ok := cr.wg.(*memoryWispGC)
	if !ok {
		t.Fatalf("wisp GC tracker after reload = %T, want *memoryWispGC", cr.wg)
	}
	if m == prev {
		t.Fatal("wisp GC tracker not rebuilt by the reload")
	}
	return m
}

func TestCityRuntimeReloadKeepsWispGCCadence(t *testing.T) {
	const daemon = "\n[daemon]\nwisp_gc_interval = \"1h\"\n"
	for _, tc := range []struct {
		name    string
		reload  string
		wantTTL time.Duration
	}{
		{name: "unrelated edit", reload: daemon + "wisp_ttl = \"24h\"\nshutdown_timeout = \"1s\"\n", wantTTL: 24 * time.Hour},
		{name: "ttl edit", reload: daemon + "wisp_ttl = \"48h\"\n", wantTTL: 48 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cr, tomlPath := newWispGCReloadRuntime(t, daemon+"wisp_ttl = \"24h\"\n")
			lastRun := time.Now()
			prev := stampWispGCLastRun(t, cr, lastRun)

			applyWispGCReload(t, cr, tomlPath, tc.reload)

			next := rebuiltWispGC(t, cr, prev)
			if cr.wg.shouldRun(lastRun.Add(10 * time.Minute)) {
				t.Fatal("wisp GC due 10m after its last run, right after a config reload; want the 1h cadence kept")
			}
			if !cr.wg.shouldRun(lastRun.Add(time.Hour)) {
				t.Fatal("wisp GC not due 1h after its last run; want the 1h cadence kept")
			}
			if next.ttl != tc.wantTTL {
				t.Fatalf("rebuilt ttl = %v, want %v", next.ttl, tc.wantTTL)
			}
		})
	}
}

func TestCityRuntimeReloadWispGCIntervalCountsFromLastRun(t *testing.T) {
	for _, tc := range []struct {
		interval string
		want     time.Duration
		notDueAt time.Duration
		dueAt    time.Duration
		ttl      string
		wantTTL  time.Duration
		mailTTL  string
		wantMail time.Duration
	}{
		{interval: "15m", want: 15 * time.Minute, notDueAt: 10 * time.Minute, dueAt: 15 * time.Minute, ttl: "12h", wantTTL: 12 * time.Hour, mailTTL: "72h", wantMail: 72 * time.Hour},
		{interval: "2h", want: 2 * time.Hour, notDueAt: time.Hour, dueAt: 2 * time.Hour, ttl: "48h", wantTTL: 48 * time.Hour, mailTTL: "96h", wantMail: 96 * time.Hour},
	} {
		t.Run(tc.interval, func(t *testing.T) {
			cr, tomlPath := newWispGCReloadRuntime(t, "\n[daemon]\nwisp_gc_interval = \"1h\"\nwisp_ttl = \"24h\"\n\n[mail]\nretention_ttl = \"168h\"\n")
			lastRun := time.Now()
			prev := stampWispGCLastRun(t, cr, lastRun)

			applyWispGCReload(t, cr, tomlPath, "\n[daemon]\nwisp_gc_interval = \""+tc.interval+"\"\nwisp_ttl = \""+tc.ttl+"\"\n\n[mail]\nretention_ttl = \""+tc.mailTTL+"\"\n")

			next := rebuiltWispGC(t, cr, prev)
			if next.interval != tc.want || next.ttl != tc.wantTTL || next.mailRetentionTTL != tc.wantMail {
				t.Fatalf("rebuilt interval/ttl/mailRetentionTTL = %v/%v/%v, want %v/%v/%v",
					next.interval, next.ttl, next.mailRetentionTTL, tc.want, tc.wantTTL, tc.wantMail)
			}
			if cr.wg.shouldRun(lastRun.Add(tc.notDueAt)) {
				t.Fatalf("wisp GC due %v after its last run on a %s interval; want the new interval counted from the last run", tc.notDueAt, tc.interval)
			}
			if !cr.wg.shouldRun(lastRun.Add(tc.dueAt)) {
				t.Fatalf("wisp GC not due %v after its last run on a %s interval", tc.dueAt, tc.interval)
			}
		})
	}
}

func TestCityRuntimeReloadKeepsWispGCSessionPurgeCursor(t *testing.T) {
	cr, tomlPath := newWispGCReloadRuntime(t, "\n[daemon]\nwisp_gc_interval = \"1h\"\nwisp_ttl = \"24h\"\n")
	prev := stampWispGCLastRun(t, cr, time.Now())
	cursor := &beads.SeekBoundary{CreatedAt: time.Now().Add(-48 * time.Hour), ID: "gcg-session-p"}
	prev.sessionPurgeCursor = cursor

	applyWispGCReload(t, cr, tomlPath, "\n[daemon]\nwisp_gc_interval = \"1h\"\nwisp_ttl = \"24h\"\nshutdown_timeout = \"1s\"\n")

	if got := rebuiltWispGC(t, cr, prev).sessionPurgeCursor; got != cursor {
		t.Fatalf("session purge cursor after reload = %+v, want %+v (resume after the last examined candidate)", got, cursor)
	}
}

func TestCityRuntimeReloadWispGCFollowsEnablement(t *testing.T) {
	const enabled = "\n[daemon]\nwisp_gc_interval = \"1h\"\nwisp_ttl = \"24h\"\n"
	cr, tomlPath := newWispGCReloadRuntime(t, enabled)
	lastRun := time.Now()
	stampWispGCLastRun(t, cr, lastRun)

	applyWispGCReload(t, cr, tomlPath, "\n[daemon]\nshutdown_timeout = \"1s\"\n")
	if cr.wg != nil {
		t.Fatalf("wisp GC tracker after disabling reload = %#v, want an untyped nil interface", cr.wg)
	}
	cr.tickWispGC(&tickPass{})

	applyWispGCReload(t, cr, tomlPath, enabled)
	if _, ok := cr.wg.(*memoryWispGC); !ok {
		t.Fatalf("wisp GC tracker after enabling reload = %T, want *memoryWispGC", cr.wg)
	}
	if !cr.wg.shouldRun(lastRun.Add(time.Minute)) {
		t.Fatal("newly enabled wisp GC not due on its first tick; want it due as at process start")
	}
}

// Kills (PAR-EXEC MUST-1, shutdown): a shutdown that reads its listing's
// attestation after the listing. The runtime's attestation turns on while
// it lists (an exec pack whose handshake recovers mid-call), so its blind
// listing would read as complete and the city's recorded sessions would
// never be swept: probe-1 would outlive the stop.
func TestCityRuntimeShutdownSweepsWhenAttestationTurnsOnDuringTheListing(t *testing.T) {
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{Title: "probe-1", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{"session_name": "probe-1", "template": "probe", "state": "active"}}); err != nil {
		t.Fatal(err)
	}
	fake := runtime.NewFake()
	if err := fake.Start(context.Background(), "probe-1", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr lockedBuffer
	cr := &CityRuntime{
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}, Daemon: config.DaemonConfig{ShutdownTimeout: "0s"}},
		sp:                  newFlippingLeaf(fake),
		rec:                 events.Discard,
		standaloneCityStore: store,
		stdout:              &stdout,
		stderr:              &stderr,
	}
	markOwnedForTest(cr)
	cr.shutdown()
	if fake.IsRunning("probe-1") {
		t.Fatalf("probe-1 survived the shutdown: the blind listing was read as attested; stderr = %q", stderr.String())
	}
}

// bootFileProviderCityForReload runs the production boot bead lifecycle for a
// minimal file-provider city, loading its config through the same composed
// loader boot uses, so reload-gate tests get a snapshot the test never seeds
// directly.
func bootFileProviderCityForReload(t *testing.T, cityPath string) {
	t.Helper()
	bootCfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil {
		t.Fatalf("load boot config: %v", err)
	}
	resolveRigPaths(cityPath, bootCfg.Rigs)
	if err := startBeadsLifecycle(cityPath, "test-city", bootCfg, io.Discard); err != nil {
		t.Fatalf("boot beads lifecycle: %v", err)
	}
}

// countCityRuntimeStartBeadsLifecycle replaces the reload lifecycle seam with
// a counter that records the config each call ran with.
func countCityRuntimeStartBeadsLifecycle(t *testing.T) *[]*config.City {
	t.Helper()
	var calls []*config.City
	prev := cityRuntimeStartBeadsLifecycle
	cityRuntimeStartBeadsLifecycle = func(_ string, _ string, cfg *config.City, _ cityStoreRecord, _ io.Writer) error {
		calls = append(calls, cfg)
		return nil
	}
	t.Cleanup(func() {
		cityRuntimeStartBeadsLifecycle = prev
	})
	return &calls
}

// An applied reload whose bead-lifecycle inputs are unchanged must not
// restart the bead lifecycle: that restart runs on the reconciler tick ahead
// of session reconcile and delays drain-ack stops (issue #8848).
func TestCityRuntimeReloadSkipsBeadsLifecycleWhenBeadsConfigUnchanged(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")
	t.Cleanup(func() { clearBeadsReloadLifecycleRecord(cityPath) })
	bootFileProviderCityForReload(t, cityPath)

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		LogPrefix: "gc reload",
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()

	calls := countCityRuntimeStartBeadsLifecycle(t)

	// Only [daemon] changes; [beads], [dolt] and rigs are identical.
	data := []byte("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n\n[daemon]\nshutdown_timeout = \"1s\"\n")
	if err := os.WriteFile(tomlPath, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)

	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("reply.Outcome = %q, want %q; error=%q stderr=%q", reply.Outcome, reloadOutcomeApplied, reply.Error, stderr.String())
	}
	if len(*calls) != 0 {
		t.Fatalf("beads lifecycle restarted %d time(s) for a reload that left [beads]/[dolt]/rigs unchanged; want 0", len(*calls))
	}
	// The skip must not strand the snapshot: an ordinary publication retains
	// it, so the next unchanged reload skips too.
	if err := os.WriteFile(tomlPath, []byte("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n\n[daemon]\nshutdown_timeout = \"2s\"\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("second reply.Outcome = %q, want %q; error=%q stderr=%q", reply.Outcome, reloadOutcomeApplied, reply.Error, stderr.String())
	}
	if len(*calls) != 0 {
		t.Fatalf("beads lifecycle restarted %d time(s) on the second unchanged reload; want 0", len(*calls))
	}
}

// A reload that changes a permitted lifecycle input must still run the bead
// lifecycle, and the run must re-derive the record from the published config:
// the next unchanged reload skips again (issue #8848).
func TestCityRuntimeReloadRunsBeadsLifecycleWhenBeadsConfigChanges(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")
	t.Cleanup(func() { clearBeadsReloadLifecycleRecord(cityPath) })
	bootFileProviderCityForReload(t, cityPath)

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		LogPrefix: "gc reload",
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: &stdout,
		Stderr: &stderr,
	})

	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()

	calls := countCityRuntimeStartBeadsLifecycle(t)

	// [beads] event_hooks is a lifecycle input; [daemon] stays untouched.
	hooksOff := false
	if err := os.WriteFile(tomlPath, []byte("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\nevent_hooks = false\n\n[session]\nprovider = \"fake\"\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("reply.Outcome = %q, want %q; error=%q stderr=%q", reply.Outcome, reloadOutcomeApplied, reply.Error, stderr.String())
	}
	if len(*calls) != 1 {
		t.Fatalf("beads lifecycle ran %d time(s) for a reload that changed [beads]; want 1", len(*calls))
	}
	if got := (*calls)[0].Beads.EventHooks; got == nil || *got != hooksOff {
		t.Errorf("lifecycle ran with beads event_hooks = %v, want the changed value false", got)
	}

	// The successful run must have re-derived the record from the published
	// config, so the next unchanged reload skips instead of running again.
	if err := os.WriteFile(tomlPath, []byte("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\nevent_hooks = false\n\n[session]\nprovider = \"fake\"\n\n[daemon]\nshutdown_timeout = \"1s\"\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("second reply.Outcome = %q, want %q; error=%q stderr=%q", reply.Outcome, reloadOutcomeApplied, reply.Error, stderr.String())
	}
	if len(*calls) != 1 {
		t.Fatalf("beads lifecycle ran %d time(s) after the unchanged follow-up reload; want to stay at 1", len(*calls))
	}
}

// newReloadGateRuntime builds a runtime over an already-written city.toml so a
// test can drive reloadConfigTraced directly, with the lifecycle seam left for
// the test to observe.
func newReloadGateRuntime(t *testing.T, cityPath string) *CityRuntime {
	t.Helper()
	tomlPath := filepath.Join(cityPath, "city.toml")
	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	sp := runtime.NewFake()
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		LogPrefix: "gc reload",
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: io.Discard,
		Stderr: io.Discard,
	})
	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()
	return cr
}

// writeReloadDaemonOnlyToml rewrites the city config changing only [daemon],
// the canonical "nothing the bead lifecycle reads" reload.
func writeReloadDaemonOnlyToml(t *testing.T, cityPath, shutdownTimeout string) {
	t.Helper()
	doc := "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n\n[daemon]\nshutdown_timeout = \"" + shutdownTimeout + "\"\n"
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(doc), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

// Without a snapshot the gate must fall back to running the lifecycle: a first
// changed reload runs and records, a failed run leaves no record behind, and
// provider teardown voids the record so the next reload runs again
// (issue #8848).
func TestCityRuntimeReloadBeadsLifecycleWithoutRecord(t *testing.T) {
	t.Run("first reload without boot runs and records", func(t *testing.T) {
		cityPath := t.TempDir()
		writeCityRuntimeConfig(t, filepath.Join(cityPath, "city.toml"), "fake")
		t.Cleanup(func() { clearBeadsReloadLifecycleRecord(cityPath) })
		cr := newReloadGateRuntime(t, cityPath)
		calls := countCityRuntimeStartBeadsLifecycle(t)
		lastProviderName := "fake"

		writeReloadDaemonOnlyToml(t, cityPath, "1s")
		reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
		if reply.Outcome != reloadOutcomeApplied {
			t.Fatalf("reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
		}
		if len(*calls) != 1 {
			t.Fatalf("beads lifecycle ran %d time(s) on the first reload without a boot record; want 1", len(*calls))
		}

		writeReloadDaemonOnlyToml(t, cityPath, "2s")
		reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
		if reply.Outcome != reloadOutcomeApplied {
			t.Fatalf("second reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
		}
		if len(*calls) != 1 {
			t.Fatalf("beads lifecycle ran %d time(s) on the follow-up unchanged reload; want to stay at 1", len(*calls))
		}
	})

	t.Run("failed run leaves no record", func(t *testing.T) {
		cityPath := t.TempDir()
		writeCityRuntimeConfig(t, filepath.Join(cityPath, "city.toml"), "fake")
		t.Cleanup(func() { clearBeadsReloadLifecycleRecord(cityPath) })
		cr := newReloadGateRuntime(t, cityPath)

		calls := 0
		failFirst := true
		prev := cityRuntimeStartBeadsLifecycle
		cityRuntimeStartBeadsLifecycle = func(_ string, _ string, _ *config.City, _ cityStoreRecord, _ io.Writer) error {
			calls++
			if failFirst {
				failFirst = false
				return errors.New("simulated lifecycle failure")
			}
			return nil
		}
		t.Cleanup(func() { cityRuntimeStartBeadsLifecycle = prev })
		lastProviderName := "fake"

		writeReloadDaemonOnlyToml(t, cityPath, "1s")
		reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
		if reply.Outcome != reloadOutcomeFailed {
			t.Fatalf("reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeFailed, reply.Error)
		}
		if calls != 1 {
			t.Fatalf("beads lifecycle ran %d time(s) on the failing reload; want 1", calls)
		}

		writeReloadDaemonOnlyToml(t, cityPath, "2s")
		reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
		if reply.Outcome != reloadOutcomeApplied {
			t.Fatalf("second reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
		}
		if calls != 2 {
			t.Fatalf("beads lifecycle ran %d time(s) after the failed reload; want the follow-up to run (2)", calls)
		}

		writeReloadDaemonOnlyToml(t, cityPath, "3s")
		reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
		if reply.Outcome != reloadOutcomeApplied {
			t.Fatalf("third reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
		}
		if calls != 2 {
			t.Fatalf("beads lifecycle ran %d time(s) after the successful follow-up; want to stay at 2", calls)
		}
	})

	t.Run("provider teardown voids the record", func(t *testing.T) {
		cityPath := t.TempDir()
		writeCityRuntimeConfig(t, filepath.Join(cityPath, "city.toml"), "fake")
		t.Cleanup(func() { clearBeadsReloadLifecycleRecord(cityPath) })
		bootFileProviderCityForReload(t, cityPath)
		cr := newReloadGateRuntime(t, cityPath)
		calls := countCityRuntimeStartBeadsLifecycle(t)
		lastProviderName := "fake"

		writeReloadDaemonOnlyToml(t, cityPath, "1s")
		reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
		if reply.Outcome != reloadOutcomeApplied {
			t.Fatalf("reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
		}
		if len(*calls) != 0 {
			t.Fatalf("beads lifecycle restarted %d time(s) for an unchanged reload after boot; want 0", len(*calls))
		}

		if err := shutdownBeadsProvider(cityPath); err != nil {
			t.Fatalf("shutdown beads provider: %v", err)
		}

		writeReloadDaemonOnlyToml(t, cityPath, "2s")
		reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
		if reply.Outcome != reloadOutcomeApplied {
			t.Fatalf("second reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
		}
		if len(*calls) != 1 {
			t.Fatalf("beads lifecycle ran %d time(s) on the first reload after teardown; want 1", len(*calls))
		}
	})
}

// writeReloadGateRigToml rewrites the city config with one pathed rig,
// changing only [daemon] between calls.
func writeReloadGateRigToml(t *testing.T, cityPath, shutdownTimeout string) {
	t.Helper()
	doc := "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n\n[[rigs]]\nname = \"alpha\"\npath = \"rigs/alpha\"\n"
	if shutdownTimeout != "" {
		doc += "\n[daemon]\nshutdown_timeout = \"" + shutdownTimeout + "\"\n"
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(doc), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

// Runtime suspension is a lifecycle input: a suspend or resume between
// reloads changes what a lifecycle run would do, so it must invalidate the
// snapshot even when the config itself is unchanged — including a state
// rewrite that only moves the epoch (issue #8848).
func TestCityRuntimeReloadTreatsSuspensionAsLifecycleInput(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, "rigs", "alpha"), 0o755); err != nil {
		t.Fatalf("mkdir rig dir: %v", err)
	}
	writeReloadGateRigToml(t, cityPath, "")
	t.Cleanup(func() { clearBeadsReloadLifecycleRecord(cityPath) })
	bootFileProviderCityForReload(t, cityPath)

	cr := newReloadGateRuntime(t, cityPath)
	calls := countCityRuntimeStartBeadsLifecycle(t)
	lastProviderName := "fake"

	steps := []struct {
		name     string
		timeout  string
		suspend  string // suspension-state document to write first, if any
		wantRuns int
	}{
		{name: "daemon-only change skips", timeout: "1s", wantRuns: 0},
		{name: "city suspended runs", timeout: "2s", suspend: `{"city":{"suspended":true},"updated_at":"2026-12-10T01:00:00Z"}`, wantRuns: 1},
		{name: "unchanged suspension skips", timeout: "3s", wantRuns: 1},
		{name: "epoch-only rewrite runs", timeout: "4s", suspend: `{"updated_at":"2026-12-10T02:00:00Z"}`, wantRuns: 2},
	}
	for _, step := range steps {
		if step.suspend != "" {
			writeSuspensionState(t, cityPath, step.suspend)
		}
		writeReloadGateRigToml(t, cityPath, step.timeout)
		reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
		if reply.Outcome != reloadOutcomeApplied {
			t.Fatalf("%s: reply.Outcome = %q, want %q; error=%q", step.name, reply.Outcome, reloadOutcomeApplied, reply.Error)
		}
		if len(*calls) != step.wantRuns {
			t.Fatalf("%s: beads lifecycle ran %d time(s), want %d", step.name, len(*calls), step.wantRuns)
		}
	}
}

// Skipping the lifecycle restart must not skip the ownership guard either: a
// scope-ownership journal that drifted after boot fails an otherwise-unchanged
// reload before any lifecycle run, and the failure voids the snapshot so the
// next reload after the journal is removed runs the lifecycle again
// (issue #8848).
func TestCityRuntimeReloadSkipStillGuardsScopeOwnershipDrift(t *testing.T) {
	cityPath := t.TempDir()
	writeCityRuntimeConfig(t, filepath.Join(cityPath, "city.toml"), "fake")
	t.Cleanup(func() { clearBeadsReloadLifecycleRecord(cityPath) })
	bootFileProviderCityForReload(t, cityPath)

	cr := newReloadGateRuntime(t, cityPath)
	calls := countCityRuntimeStartBeadsLifecycle(t)

	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatalf("mkdir .gc: %v", err)
	}
	journalPath := filepath.Join(cityPath, ".gc", scopeOwnershipFile)
	drift := `{"version":1,"scopes":{"rig:ghost":{"scope_path":` + strconv.Quote(filepath.Join(cityPath, "elsewhere")) + `,"lifecycle_owner":"provider","state":"ready"}}}`
	if err := os.WriteFile(journalPath, []byte(drift), 0o600); err != nil {
		t.Fatalf("write ownership journal: %v", err)
	}

	writeReloadDaemonOnlyToml(t, cityPath, "1s")
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
	if reply.Outcome != reloadOutcomeFailed || !strings.Contains(reply.Error, "scope ownership journal path drift") {
		t.Fatalf("reply = %q / %q, want failed with the ownership drift error", reply.Outcome, reply.Error)
	}
	if len(*calls) != 0 {
		t.Fatalf("beads lifecycle ran %d time(s); the skip path's ownership guard must refuse before any lifecycle run", len(*calls))
	}

	// The failed reload left no snapshot, so removing the journal and
	// reloading runs the lifecycle — and that run re-records, so a third
	// unchanged reload skips.
	if err := os.Remove(journalPath); err != nil {
		t.Fatalf("remove ownership journal: %v", err)
	}
	writeReloadDaemonOnlyToml(t, cityPath, "2s")
	reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("second reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
	}
	if len(*calls) != 1 {
		t.Fatalf("beads lifecycle ran %d time(s) after the journal was removed; want 1", len(*calls))
	}

	writeReloadDaemonOnlyToml(t, cityPath, "3s")
	reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("third reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
	}
	if len(*calls) != 1 {
		t.Fatalf("beads lifecycle ran %d time(s) after the post-restore unchanged reload; want to stay at 1", len(*calls))
	}
}

// Every reload records one controller-operation record for the beads
// lifecycle on the beads_lifecycle site: outcome skipped with decision
// unchanged when the gate skips, outcome complete with decision changed and
// the names of the changed inputs when it runs, outcome failed with attempts
// when the run fails, and decision unresolvable when the inputs cannot be
// captured, without the capture error's configuration values (issue #8848).
func TestCityRuntimeReloadRecordsBeadsLifecycleTrace(t *testing.T) {
	cityPath := t.TempDir()
	writeCityRuntimeConfig(t, filepath.Join(cityPath, "city.toml"), "fake")
	t.Cleanup(func() { clearBeadsReloadLifecycleRecord(cityPath) })
	bootFileProviderCityForReload(t, cityPath)

	tracer := newSessionReconcilerTracer(cityPath, "test-city", io.Discard)
	if !tracer.Enabled() {
		t.Fatal("tracer should be enabled")
	}
	cycle := tracer.BeginCycle(TraceTickTriggerPatrol, "", time.Now().UTC(), &config.City{})
	if cycle == nil {
		t.Fatal("BeginCycle returned nil")
	}

	cr := newReloadGateRuntime(t, cityPath)
	failLifecycle := false
	calls := 0
	prev := cityRuntimeStartBeadsLifecycle
	cityRuntimeStartBeadsLifecycle = func(_ string, _ string, _ *config.City, _ cityStoreRecord, _ io.Writer) error {
		calls++
		if failLifecycle {
			return errors.New("simulated lifecycle failure")
		}
		return nil
	}
	t.Cleanup(func() { cityRuntimeStartBeadsLifecycle = prev })
	lastProviderName := "fake"

	// Reload 1: unchanged inputs — the gate skips.
	writeReloadDaemonOnlyToml(t, cityPath, "1s")
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, cycle, reloadSourceWatch)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
	}
	// Reload 2: a changed lifecycle input — the gate runs and succeeds.
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\nevent_hooks = false\n\n[session]\nprovider = \"fake\"\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, cycle, reloadSourceWatch)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("second reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
	}
	// Reload 3: a changed lifecycle input again — the gate runs and fails.
	failLifecycle = true
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, cycle, reloadSourceWatch)
	if reply.Outcome != reloadOutcomeFailed {
		t.Fatalf("third reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeFailed, reply.Error)
	}
	// Reload 4: a workspace bd pin that cannot resolve (its path is under the
	// city, so a leaked capture error would show up below) — the gate runs.
	failLifecycle = false
	missingBd := filepath.Join(cityPath, "missing-bd")
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n\n[workspace.env]\nBD_BIN = "+strconv.Quote(missingBd)+"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	reply = cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, cycle, reloadSourceWatch)
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("fourth reply.Outcome = %q, want %q; error=%q", reply.Outcome, reloadOutcomeApplied, reply.Error)
	}

	if err := cycle.End(TraceCompletionCompleted, map[string]any{}); err != nil {
		t.Fatalf("End cycle: %v", err)
	}
	if err := tracer.Close(); err != nil {
		t.Fatalf("close tracer: %v", err)
	}
	records, err := ReadTraceRecords(traceCityRuntimeDir(cityPath), TraceFilter{})
	if err != nil {
		t.Fatalf("ReadTraceRecords: %v", err)
	}
	var got []SessionReconcilerTraceRecord
	for _, rec := range records {
		if rec.Fields["operation_name"] == "beads_lifecycle" {
			got = append(got, rec)
		}
	}
	want := []struct {
		outcome       TraceOutcomeCode
		decision      string
		attempts      int
		changedInputs []string // nil: no changed_inputs field
	}{
		{outcome: "skipped", decision: "unchanged", attempts: 0},
		{outcome: "complete", decision: "changed", attempts: 1, changedInputs: []string{"Beads"}},
		{outcome: "failed", decision: "changed", attempts: 1, changedInputs: []string{"Beads"}},
		{outcome: "complete", decision: "unresolvable", attempts: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("beads_lifecycle operation records = %d, want %d", len(got), len(want))
	}
	for i, w := range want {
		rec := got[i]
		if rec.SiteCode != TraceSiteCode("beads_lifecycle") {
			t.Errorf("record %d site = %q, want beads_lifecycle", i, rec.SiteCode)
		}
		if rec.OutcomeCode != w.outcome {
			t.Errorf("record %d outcome = %q, want %q", i, rec.OutcomeCode, w.outcome)
		}
		if rec.Fields["decision"] != w.decision {
			t.Errorf("record %d decision = %v, want %q", i, rec.Fields["decision"], w.decision)
		}
		attempts := 0
		switch v := rec.Fields["attempts"].(type) {
		case float64:
			attempts = int(v)
		case int:
			attempts = v
		default:
			t.Errorf("record %d attempts = %#v, want a number", i, rec.Fields["attempts"])
		}
		if attempts != w.attempts {
			t.Errorf("record %d attempts = %v, want %d", i, rec.Fields["attempts"], w.attempts)
		}
		if rec.DurationMS < 0 {
			t.Errorf("record %d duration_ms = %d, want a present duration", i, rec.DurationMS)
		}
		raw, present := rec.Fields["changed_inputs"]
		switch {
		case w.changedInputs == nil && present:
			t.Errorf("record %d changed_inputs = %#v, want no such field for decision %q", i, raw, w.decision)
		case w.changedInputs != nil:
			if names, ok := traceFieldStrings(raw); !ok || !slices.Equal(names, w.changedInputs) {
				t.Errorf("record %d changed_inputs = %#v, want %v", i, raw, w.changedInputs)
			}
		}
		for key, val := range rec.Fields {
			if strings.Contains(fmt.Sprint(val), cityPath) {
				t.Errorf("record %d field %q leaks the city path: %v", i, key, val)
			}
		}
	}
}

// traceFieldStrings reads a string-list trace field as a trace file decodes
// it, reporting false for anything else.
func traceFieldStrings(raw any) ([]string, bool) {
	list, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// countRealCityRuntimeStartBeadsLifecycle wraps the reload lifecycle seam
// with a counter that still runs the production lifecycle.
func countRealCityRuntimeStartBeadsLifecycle(t *testing.T) *int {
	t.Helper()
	runs := 0
	prev := cityRuntimeStartBeadsLifecycle
	cityRuntimeStartBeadsLifecycle = func(cityPath, cityName string, cfg *config.City, rec cityStoreRecord, stderr io.Writer) error {
		runs++
		return prev(cityPath, cityName, cfg, rec, stderr)
	}
	t.Cleanup(func() {
		cityRuntimeStartBeadsLifecycle = prev
	})
	return &runs
}

// unresolvableInputsCityToml writes a file-provider city config with the given
// [workspace.env] lines, extra [beads] lines and rig tables, changing only
// [daemon] between calls.
func unresolvableInputsCityToml(t *testing.T, cityPath, workspaceEnv, beadsLines, rigs, shutdownTimeout string) {
	t.Helper()
	doc := "[workspace]\nname = \"test-city\"\n"
	if workspaceEnv != "" {
		doc += "\n[workspace.env]\n" + workspaceEnv
	}
	doc += "\n[beads]\nprovider = \"file\"\n" + beadsLines + "\n[session]\nprovider = \"fake\"\n" + rigs
	doc += "\n[daemon]\nshutdown_timeout = \"" + shutdownTimeout + "\"\n"
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(doc), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

// A lifecycle input that cannot be resolved leaves the reload gate nothing to
// compare, so the reload runs the bead lifecycle as it did before the gate
// existed. The capture resolves inputs that only bd-backed scopes act on: the
// workspace bd pin, and the city, environment and rig proxied idle timeouts
// that config load reports only as warnings. Boot tolerates their failure, so
// refusing the reload on it would let a city boot and then refuse every config
// edit, agents and orders included. Each case must apply reload after reload
// through the production lifecycle, run that lifecycle every time, and never
// record a snapshot (issue #8848).
func TestCityRuntimeReloadRunsBeadsLifecycleWhenInputsUnresolvable(t *testing.T) {
	cases := []struct {
		name           string
		workspaceEnv   func(cityPath string) string
		beadsLines     string
		rigs           string
		envIdle        string
		wantCaptureErr string
	}{
		{
			name: "unexecutable workspace bd pin",
			workspaceEnv: func(cityPath string) string {
				return "BD_BIN = " + strconv.Quote(filepath.Join(cityPath, "missing-bd")) + "\n"
			},
			wantCaptureErr: "resolve workspace bd pin",
		},
		{
			name:           "sub-minimum city proxied idle timeout",
			beadsLines:     "proxied_idle_timeout = \"30s\"\n",
			wantCaptureErr: "resolve city proxied idle timeout",
		},
		{
			name:           "invalid proxied idle timeout environment override",
			envIdle:        "bogus",
			wantCaptureErr: "resolve city proxied idle timeout",
		},
		{
			name:           "sub-minimum rig proxied idle timeout",
			rigs:           "\n[[rigs]]\nname = \"alpha\"\npath = \"rigs/alpha\"\nbeads_proxied_idle_timeout = \"30s\"\n",
			wantCaptureErr: `resolve rig "alpha" proxied idle timeout`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearInheritedBeadsEnv(t)
			// The supervisor reloads non-strict: a config warning does not
			// refuse the candidate, so only the gate could refuse it.
			prevStrict := strictMode
			strictMode = false
			t.Cleanup(func() { strictMode = prevStrict })
			if tc.envIdle != "" {
				t.Setenv(config.ProxiedIdleTimeoutEnv, tc.envIdle)
			}
			cityPath := t.TempDir()
			if err := os.MkdirAll(filepath.Join(cityPath, "rigs", "alpha"), 0o755); err != nil {
				t.Fatalf("mkdir rig dir: %v", err)
			}
			t.Cleanup(func() { clearBeadsReloadLifecycleRecord(cityPath) })
			workspaceEnv := ""
			if tc.workspaceEnv != nil {
				workspaceEnv = tc.workspaceEnv(cityPath)
			}
			write := func(shutdownTimeout string) {
				unresolvableInputsCityToml(t, cityPath, workspaceEnv, tc.beadsLines, tc.rigs, shutdownTimeout)
			}
			write("1s")

			// The case must really fail the capture, or it proves nothing.
			cfg, err := config.Load(osFS{}, filepath.Join(cityPath, "city.toml"))
			if err != nil {
				t.Fatalf("load config: %v", err)
			}
			resolveRigPaths(cityPath, cfg.Rigs)
			if _, err := captureBeadsLifecycleInputs(cityPath, cfg); err == nil || !strings.Contains(err.Error(), tc.wantCaptureErr) {
				t.Fatalf("capture error = %v, want one containing %q", err, tc.wantCaptureErr)
			}

			bootFileProviderCityForReload(t, cityPath)
			if _, ok := beadsReloadLifecycleRecordFor(cityPath); ok {
				t.Fatal("boot recorded a snapshot of inputs that do not resolve")
			}
			cr := newReloadGateRuntime(t, cityPath)
			runs := countRealCityRuntimeStartBeadsLifecycle(t)
			lastProviderName := "fake"
			for i, shutdownTimeout := range []string{"2s", "3s"} {
				write(shutdownTimeout)
				reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceWatch)
				if reply.Outcome != reloadOutcomeApplied {
					t.Fatalf("reload %d: reply.Outcome = %q, want %q; error=%q", i+1, reply.Outcome, reloadOutcomeApplied, reply.Error)
				}
				if *runs != i+1 {
					t.Fatalf("reload %d: beads lifecycle ran %d time(s), want %d: unresolvable inputs must run it on every reload", i+1, *runs, i+1)
				}
				if _, ok := beadsReloadLifecycleRecordFor(cityPath); ok {
					t.Fatalf("reload %d recorded a snapshot of inputs that do not resolve", i+1)
				}
			}
		})
	}
}
