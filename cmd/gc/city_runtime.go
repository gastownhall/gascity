package main

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fanout"
	"github.com/gastownhall/gascity/internal/nudgequeue"
	"github.com/gastownhall/gascity/internal/orders"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionauto "github.com/gastownhall/gascity/internal/runtime/auto"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/storeref"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/gastownhall/gascity/internal/telemetry"
	"github.com/gastownhall/gascity/internal/worker"
	"github.com/gastownhall/gascity/internal/workspacesvc"
)

// newCityRuntimeOpenSweepStore opens stores used by order-tracking sweeps.
// Test code can swap this to return in-memory stores and skip spawning
// managed dolt.
var newCityRuntimeOpenSweepStore = openStoreAtForCity

// sweepOrphanedOrderTrackingAtBoot closes order-tracking beads a previous
// controller instance left open (goroutines killed on restart, or silent Close
// failures). It runs on startup only, never on config reload, and is
// best-effort: a store it cannot open is reported and skipped, and the retry
// with backoff is defense-in-depth against transient store errors immediately
// after ensureBeadsProvider returns (#753).
//
// It sweeps the city work store AND, on a split city, the orders binding those
// tracking beads are now born in. Both, not one. A converged city holds
// pre-cutover orphans in the work store and every new one in the binding, and an
// orphan left open is an order that never fires again — the open bead IS the
// single-flight marker, so a controller that cannot see it never clears it. A
// boot sweep that reads only the work store on a split city is therefore not a
// degraded sweep, it is no sweep at all.
//
// The binding handle belongs to routes and is closed with them at runtime
// shutdown; only the work store opened here is closed here.
func sweepOrphanedOrderTrackingAtBoot(routes *storageRoutes, cityPath string, cfg *config.City, rec events.Recorder, stderr io.Writer) {
	workStore, err := newCityRuntimeOpenSweepStore(cityPath, cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc start: order tracking sweep: %v\n", err) //nolint:errcheck // best-effort stderr
		return
	}
	defer closeBeadStoreHandle(workStore) //nolint:errcheck

	stores := []beads.Store{workStore}
	if ordersStore := resolveOrderStore(routes, nil, cfg, cityPath, rec); ordersStore != nil && ordersStore != workStore {
		stores = append(stores, ordersStore)
	}
	for _, store := range stores {
		if n, err := sweepOrphanedOrderTrackingRetryLimit(store, 3, time.Second, orderTrackingSweepCloseBudget); err != nil {
			fmt.Fprintf(stderr, "gc start: order tracking sweep (closed %d): %v\n", n, err) //nolint:errcheck // best-effort stderr
		} else if n > 0 {
			fmt.Fprintf(stderr, "gc start: closed %d orphaned order-tracking beads\n", n) //nolint:errcheck // best-effort stderr
		}
	}
	// The advisory is about the city's backlog, so it counts the stores together.
	// Per-store thresholds would halve the sensitivity on exactly the split cities
	// the sweep was extended for: a converged city holds half its closed tracking
	// beads in the work ledger and half in the binding, and neither half alone
	// reaches the threshold the pair clears.
	warnIfClosedOrderTrackingBacklogLarge(stores, stderr)
}

// reloadOrderDrainTimeout bounds how long config reload will wait for
// the outgoing order dispatcher's in-flight goroutines before replacing
// it. Reload runs on the tick loop, so a larger budget would stall all
// other subsystems. Dispatchers that do not drain within this budget are
// retained and drained again during controller shutdown; orphan tracking
// beads are still compensated by the next startup sweep if shutdown also
// cannot wait long enough.
const reloadOrderDrainTimeout = 1 * time.Second

var orderRescanInterval = time.Minute

// CityRuntime holds all running state for a single city's reconciliation
// loop. It encapsulates the per-city lifecycle that was previously spread
// across runController and controllerLoop. A machine-wide supervisor can
// instantiate multiple CityRuntimes — one per registered city.
type CityRuntime struct {
	// beadsQuiescent is true while the city is suspended and no session runs:
	// the controller then touches no bead store (beads_quiescence.go).
	beadsQuiescent atomic.Bool
	// presence keeps this city's presence records in its bead stores while
	// run() runs (startCityPresence); nil until then, and when the city's
	// identity could not be read.
	presence atomic.Pointer[cityPresenceKeeper]
	// retiredScopes are the suspended scopes whose bd-owned proxy and Dolt
	// this controller already stopped; a scope leaves the set when it resumes.
	retiredScopes suspendedScopeRetirements
	// lastSuspension is the suspension state the previous tick saw, so the
	// next one can tell which scopes resumed (repairResumedScopes).
	lastSuspension *beadsScopeSuspension
	// rigCensusDeferred names the rigs the boot census skipped as suspended;
	// each is censused on the first tick after it resumes (censusResumedRigs).
	// Only the controller loop goroutine (run, then tick) reads or writes it.
	rigCensusDeferred map[string]bool
	// drainedLastTick records, per suspended scope root, whether its sessions
	// were already drained on the previous tick (retireSuspendedScopes).
	drainedLastTick map[string]bool
	// unservedRigs are the rigs the city's last bead lifecycle run (boot's,
	// then each reload's) left unserved. Only the goroutine that runs config
	// reloads reads or writes it.
	unservedRigs []unservedRig
	// bootCityStore is the bd store binding the city's boot lifecycle left
	// behind; reload refuses to run against, or adopt, any other.
	bootCityStore cityStoreRecord
	cityPath      string
	cityName      string
	configName    string
	tomlPath      string
	watchTargets  []config.WatchTarget
	configRev     string
	configDirty   *atomic.Bool
	// configDebounce is the config watcher's coalesce window; zero selects
	// defaultConfigDebounce.
	configDebounce time.Duration
	watchMu        sync.Mutex
	watchCleanup   func()

	// reconcilerDrift holds the boot-latched session reconciler and warns once
	// per transition when a reload names another one.
	reconcilerDrift reconcilerModeDrift
	// legacySessionEntries counts entries into a legacy session-reconciler
	// path that legacySessionEntry refused because the controller runs v2;
	// legacySessionEntryLogged holds the sites already reported.
	legacySessionEntries     atomic.Int64
	legacySessionEntryLogged sync.Map
	// v2 is the v2 session reconciler's runtime when the controller latched
	// v2 (installPlanner), else nil: non-nil exactly when runsV2, which is the one
	// predicate the run loop and the tick branch on. Set before run and never
	// replaced.
	v2 *plannerRuntime

	serviceStateMu          sync.RWMutex
	cfg                     *config.City
	sp                      runtime.Provider
	publishedRev            string // the config revision published with cfg and sp (serviceEnvSnapshot)
	publication             supervisor.PublicationConfig
	buildFn                 func(*config.City, runtime.Provider, beads.Store) DesiredStateResult
	buildFnWithSessionBeads func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult

	processScanState

	dops                    drainOps
	ct                      crashTracker
	it                      idleTracker
	mat                     maxSessionAgeTracker
	adt                     assignedWorkDeferTracker
	wg                      wispGC
	od                      orderDispatcher
	retiredOrderDispatchers []orderDispatcher
	orderSet                []orders.Order
	orderSetSignature       string
	orderRescanEnabled      bool
	orderRescanLast         time.Time
	trace                   *sessionReconcilerTraceManager

	// routeRecovery is the route-repair lane: an event-fed delta pass in the
	// tick and a cadenced authoritative scan behind it. Created on first use so
	// a directly-constructed runtime needs no wiring.
	routeRecovery     *routeRecoveryLane
	routeRecoveryOnce sync.Once

	// completions is the graph.v2 completion-fact lane, the same delta/sweep
	// split as routeRecovery.
	completions     *completionsLane
	completionsOnce sync.Once

	// detachedOrphan is the detached-handoff-orphan lane, the same delta/scan
	// split applied to the sweep that was 48.5% of the tick (ga-l7jdg).
	detachedOrphan     *detachedOrphanLane
	detachedOrphanOnce sync.Once

	// claimLoop is the claim-loop guard (claim_loop_guard.go), fed by the same
	// journal feed as the delta lanes; created on first use.
	claimLoop     *claimLoopGuard
	claimLoopOnce sync.Once
	// claimStall is the claims-stall guard (claim_stall_guard.go), fed by the
	// same journal feed; created on first use.
	claimStall     *claimStallGuard
	claimStallOnce sync.Once

	// ordersLane runs order dispatch off the tick (orders_lane.go). It owns
	// od, retiredOrderDispatchers, the order-set bookkeeping and the watchdog
	// clocks below; created on first use.
	ordersLane     *ordersLane
	ordersLaneOnce sync.Once
	// workGCLane runs the wisp GC's work arm off the tick (wisp_gc_work_lane.go).
	workGCLane     *workGCLane
	workGCLaneOnce sync.Once

	// inventoryLane lists runtimes at patrol cadence and publishes the
	// observation cache (runtime_inventory_lane.go). run() creates it; it
	// stays nil with no provider or bead store, and on runtimes constructed
	// directly.
	inventoryLane *runtimeInventoryLane

	// acpRouteSeed is the input of the last seedACPRoutes. The tick and the
	// control dispatcher reach it through their snapshot loads, both on the
	// controller loop; the mutex guards a caller off that loop.
	acpRouteSeedMu sync.Mutex
	acpRouteSeed   acpRouteSeedKey

	// orderSetScan overrides the order-set scan (tests); nil scans the city.
	orderSetScan func(cityRoot string, cfg *config.City, cmdName string) (orderSetSnapshot, error)
	// afterReloadStagesOrders, when set (tests), runs right after a config
	// reload stages its order dispatcher.
	afterReloadStagesOrders func()
	// inOrderPassConfig, when set (tests), runs inside orderPassConfig's
	// critical section, before the generation and config are read.
	inOrderPassConfig func(*ordersLane)

	orderSweepWatchdogLast time.Time
	// orderSweepWatchdogNotClosedDue is when the stale watchdog next reads
	// every not-closed tracking bead; the zero value is due on the next pass.
	// orderSweepWatchdogNotClosedBackoff is the wait an incomplete not-closed
	// pass set before that read, zero after a pass that completed.
	orderSweepWatchdogNotClosedDue     time.Time
	orderSweepWatchdogNotClosedBackoff time.Duration
	orderTrackingRetentionWatchdogLast time.Time
	nudgeMailSweepWatchdogLast         time.Time
	wispIndexMigrationApplied          bool

	rec events.Recorder
	cs  *controllerState // nil when controller-managed bead stores are unavailable
	svc *workspacesvc.Manager

	poolSessions map[string]time.Duration
	// poolDeathHandlers is the on_death handler map, read by the tick and the
	// inventory lane and replaced whole at reload (publishPoolDeathHandlers).
	poolDeathHandlers atomic.Pointer[map[string]poolDeathInfo]
	// poolDeathHookRunner runs on_death hooks; nil is shellRunHook (tests
	// inject a recorder).
	poolDeathHookRunner poolDeathHookRunner
	suspendedNames      map[string]bool

	// standaloneCityStore and standaloneRigStores are the runtime's own store
	// handles when there is no controller state (API disabled). A config reload
	// swaps them while background lanes read them, so both are written under
	// serviceStateMu and read through cityBeadStore/rigBeadStores. Only the
	// controller goroutine writes them.
	standaloneCityStore beads.Store // non-nil when API disabled; for chat auto-suspend
	// standaloneStores is the class handles over standaloneCityStore and the
	// runtime's routes, for a runtime with no controllerState; re-minted when
	// they change (city_stores.go).
	standaloneStores    storesEpochCache
	standaloneRigStores map[string]beads.Store
	// standaloneRigGen names standaloneRigStores for the store epoch:
	// setStandaloneStores bumps it on every swap.
	standaloneRigGen uint64

	// storageRoutes is the opened non-work storage binding this process
	// resolved once at boot, or nil for every city that authors no [storage]
	// section. It is immutable for the life of the process: a reload that would
	// change [storage] is refused by the StorageReloadRequiresRestart check in
	// reloadConfigTraced rather than swapping a live handle.
	storageRoutes *storageRoutes

	// Bead-driven reconciler state (Phase 2f).
	sessionDrains *drainTracker // in-memory drain tracker; nil when bead reconciler disabled
	// ownerlessRuntimes is the closed-bead reap's memory of runtimes whose
	// owner row the store does not hold, across ticks (CONTRACT v5.10j); a
	// restart forgets it.
	ownerlessRuntimes  ownerlessSightings
	providerHealthGate *providerHealthGate // ADR-0013 A1 M3a; nil until bead reconciler initialized
	asyncStartLimiter  *asyncStartLimiter
	asyncStarts        asyncStartTracker
	asyncStops         asyncStartTracker
	demandSnapshot     *runtimeDemandSnapshot

	// capacityGuard is the per-endpoint capacity breaker, built on first use
	// by ensureEndpointCapacityGuard. It is process-local and survives config
	// reload, like asyncStartLimiter.
	capacityGuard *endpointCapacityGuard

	// startDeferrals remembers which never-started pending creates the last
	// main-tick start-executor run deferred at a start gate, built on first
	// use by ensureStartDeferralMemo. It is process-local and survives config
	// reload; a restart forgets it. The main tick is the only writer: it
	// replaces the whole record on every completed run. The stale-session
	// reaper only reads it. The control-dispatcher tick and cmd_start's
	// one-shot reconcile neither read nor write it.
	startDeferrals *startDeferralMemo

	// strandedAlerts raises session.stranded_claims across ticks
	// (work_release.go); built on first use (strandedClaimAlerter).
	strandedAlerts     *strandedClaimAlerts
	strandedAlertsOnce sync.Once
	// closeRefusals logs each row's close refusal once per episode across
	// ticks (closeSeat).
	closeRefusals closeRefusalLog
	// deadAssigneeKeeps dedupes the dead-assignee sweep's keep log across
	// ticks.
	deadAssigneeKeeps deadAssigneeKeepLog

	// liveSweepMemos carries the live model-usage sweep's per-session memo: the
	// resolved transcript path, whether discovery definitively found nothing, and
	// the sweep-interval floor. The worker factory is rebuilt per tick, so this
	// process-lifetime cache is what keeps a per-tick live lane from repeating
	// bounded discovery and transcript reads for every awake session.
	liveSweepMemos sync.Map // session bead id -> liveSweepMemo
	// nextClosedUsageListAt floors the usage lane's closed-session List at once
	// per liveModelSweepMinInterval (UnixNano; zero lists on the first pass).
	nextClosedUsageListAt atomic.Int64
	// usageNow is the usage lane's clock; nil reads time.Now. Tests set it to
	// drive the lane's retry floors and deadlines.
	usageNow func() time.Time

	// transcriptMetaEnabled is set only by the machine-wide supervisor after it
	// has armed the event-correlation sidecar gate. One asynchronous snapshot pass
	// is permitted for this supervisor lifetime; a restart deliberately rebuilds
	// and idempotently replays it. Standalone/one-shot runtimes leave this false.
	transcriptMetaEnabled bool
	transcriptMetaMu      sync.Mutex
	transcriptMetaStarted bool
	transcriptMetaDone    chan struct{}

	// formulaNameMemo is the process-lifetime memo of acting bead id to formula
	// name for usage attribution, built once through formulaMemoOnce. Neither
	// field is guarded by transcriptMetaMu.
	formulaMemoOnce sync.Once
	formulaNameMemo *worker.FormulaNameMemo

	fsPressureConsecutiveSkips int
	fsPressureEpisodeLogged    bool

	// reapSkips carries worktree-reaper skip history between ticks so an
	// unchanged skip is reported once instead of on every sweep. Owned by the
	// serial tick, like the other per-tick state above.
	reapSkips *reapSkipTracker

	convScopes          map[string]*convergenceScope // nil until bead store available; keyed by rig name ("" = city/HQ)
	convScopesMu        sync.RWMutex                 // guards convScopes map pointer
	convergenceReqCh    chan convergenceRequest      // receives CLI commands from controller.sock
	reloadReqCh         chan reloadRequest           // receives structured reload requests from controller.sock
	pokeCh              chan struct{}                // non-blocking signal to trigger immediate reconciler tick
	sessionEvents       *sessionEventPump            // provider event stream → wake bridge; wired by run()
	controlDispatcherCh chan struct{}                // non-blocking signal for control-dispatcher-only reconcile
	wake                *controllerWake              // the wake over pokeCh and controlDispatcherCh; built once by initWake
	nudgeWakeCh         chan struct{}                // signal to dispatch queued nudges; fed by wake socket listener
	reloadMu            sync.Mutex                   // guards activeReload
	activeReload        *reloadRequest
	onStarted           func()
	onStatus            func(string)
	managedDoltHealth   func(context.Context, string) error
	managedDoltOwned    func(string) (bool, error)
	managedDoltPort     func(string) string

	shutdownOnce             sync.Once
	preserveSessionsShutdown atomic.Bool
	// ownedCity is set true once run() begins, i.e. once this runtime has
	// passed every init-failure/discard point and is the process actually
	// driving the city. It gates the shutdown-time server teardown: a
	// discarded half-built runtime (e.g. adoption of an already-running
	// city, or a controller-lock/socket/token failure) calls shutdown()
	// without ever owning the city, and must not tear down the live city's
	// shared server out from under it.
	ownedCity         atomic.Bool
	forceStopShutdown *atomic.Bool
	logPrefix         string // "gc start" or "gc supervisor"
	stdout, stderr    io.Writer
}

// runtimeDemandSnapshotBackstopMaxAge bounds how long an EVENT-BACKED demand
// snapshot may be reused before it is rebuilt regardless of what the ready
// fingerprint says.
//
// It is a convergence backstop, not the freshness mechanism, and it used to be
// neither. At 30s it sat at or below the patrol interval — and far below a slow
// tick — which mattered because the age gate SHORT-CIRCUITS the fingerprint:
// loadDemandSnapshot only computes readyDemandSnapshotFingerprint when the
// snapshot is not already due. On maintainer-city's 373s tick the snapshot was
// therefore always due, the fingerprint was never consulted, and the cache it
// guards was dead code (ga-l7jdg).
//
// Freshness is the fingerprint's job: a claim, close or create anywhere in the
// routed-demand leg set changes it and forces a rebuild in the same tick, and
// the session fingerprint covers the session half. This bound exists for what
// neither can see — a change no read of the ready set reflects — so it is set
// well clear of any plausible tick rather than tuned for responsiveness.
//
// It applies ONLY on the event-backed path. A city with a configured scale_check
// is not event-backed at all (demandSnapshotsEnabled), and keeps the per-tick
// rebuild floored at scaleCheckDemandMinInterval below.
const runtimeDemandSnapshotBackstopMaxAge = 5 * time.Minute

// scaleCheckDemandMinInterval floors how often a patrol tick re-runs an agent
// scale_check probe. scale_check demand cannot ride the event-backed
// demand-snapshot cache because its result is captured neither by the session
// fingerprint nor by the event stream, so demandSnapshotsEnabled reports false
// whenever any agent configures a scale_check. Without a floor, a sub-second
// patrol_interval re-runs the probe subprocess every tick — driving a full,
// metadata-filtered List against the managed Dolt store per tick. Flooring the
// patrol re-eval cadence collapses that storm. It is a no-op for the default
// patrol_interval (30s) and only bites pathologically fast patrol cadences,
// where it bounds scale_check-routed pool-work discovery latency to this floor
// (see demandSnapshotPatrolMaxAge).
const scaleCheckDemandMinInterval = 1 * time.Second

type runtimeDemandSnapshot struct {
	createdAt              time.Time
	sessionFingerprint     string
	readyDemandFingerprint string
	result                 DesiredStateResult
}

// CityRuntimeParams holds the caller-provided parameters for creating a
// CityRuntime. Internal components (crashTracker, etc.) are built by the
// constructor from these inputs.
type CityRuntimeParams struct {
	CityPath     string
	CityName     string
	TomlPath     string
	WatchTargets []config.WatchTarget
	ConfigRev    string
	ConfigDirty  *atomic.Bool
	// ConfigDebounce overrides the config watcher's coalesce window when
	// non-zero (used by tests).
	ConfigDebounce time.Duration

	Cfg *config.City
	// ReconcilerMode is the session reconciler latched at controller start.
	// The zero value is legacy, which directly-built test runtimes run.
	ReconcilerMode reconcilerMode
	// ReconcilerLookupEnv is the environment the mode was latched with, so a
	// reload's pending-restart warning judges admission the same way; nil has
	// no developer override.
	ReconcilerLookupEnv func(string) (string, bool)
	// ReconcilerV2FellBack reports that the latch was a default v2 the boot
	// probe demoted to legacy (applyV2DefaultBootFallback).
	ReconcilerV2FellBack bool
	// Wake is the controller wiring's wake, which the socket and the API
	// state already use; nil builds a legacy one over PokeCh and
	// ControlDispatcherCh.
	Wake *controllerWake
	// V2 is the controller wiring's unstarted v2 runtime, set exactly under
	// v2. checkReconcilerWiring refuses params whose mode, wake and runtime
	// disagree; controllerWiring.runtimeParams fills all three.
	V2                      *plannerRuntime
	SP                      runtime.Provider
	Publication             supervisor.PublicationConfig
	BuildFn                 func(*config.City, runtime.Provider, beads.Store) DesiredStateResult
	BuildFnWithSessionBeads func(*config.City, runtime.Provider, beads.Store, map[string]beads.Store, *sessionBeadSnapshot, *sessionReconcilerTraceCycle) DesiredStateResult
	Dops                    drainOps

	Rec events.Recorder

	PoolSessions      map[string]time.Duration
	PoolDeathHandlers map[string]poolDeathInfo
	ForceStopShutdown *atomic.Bool

	ConvergenceReqCh    chan convergenceRequest // may be nil
	ReloadReqCh         chan reloadRequest      // may be nil; receives structured reload commands
	PokeCh              chan struct{}           // may be nil; triggers immediate tick
	ControlDispatcherCh chan struct{}           // may be nil; triggers control-dispatcher-only reconcile
	OnStarted           func()                  // called after initial reconciliation succeeds
	OnStatus            func(string)            // called when init status changes
	ManagedDoltHealth   func(context.Context, string) error
	ManagedDoltOwned    func(string) (bool, error)
	ManagedDoltPort     func(string) string
	// TranscriptMetaEnabled opts this supervisor-owned city runtime into the
	// bounded historical sidecar pass. Standalone `gc start` callers retain the
	// zero value, so one-shot CLI processes cannot activate the reconcile path.
	TranscriptMetaEnabled bool

	LogPrefix      string // "gc start" or "gc supervisor"; defaults to "gc start"
	Stdout, Stderr io.Writer
}

var (
	cityRuntimeStartBeadsLifecycle       = startBeadsLifecycleForReload
	cityRuntimeReloadLifecycleRetryDelay = time.Second
	// reloadActiveTTL bounds how long a single accepted reload may occupy
	// the activeReload slot. If a reconciler tick wedges in something that
	// does not panic (so the tick's defer never runs), activeReload stays
	// set and every subsequent gc reload returns busy. When a fresh
	// request arrives and the existing activeReload has been resident for
	// longer than this TTL, handleReloadRequest force-clears the stuck
	// slot (replying timeout on the old request's doneCh) and accepts the
	// new request. Set well above legitimate reload duration so a slow
	// but progressing reload is not killed in flight. Test-overridable.
	reloadActiveTTL = 10 * time.Minute
)

const cityRuntimeReloadLifecycleRetryLimit = 2

// postCreateProtectionTimeout protects freshly-started pool beads from the
// first steady-state sweep even after wake bookkeeping metadata lands.
// It is intentionally longer than staleCreatingStateTimeout because startup
// plus the first patrol can legitimately exceed one minute.
const postCreateProtectionTimeout = 2 * time.Minute

// newCityRuntime creates a CityRuntime, building internal components
// (crash tracker, idle tracker, wisp GC, order dispatcher) from the
// provided parameters.
//
// It returns an error when this city must not start. Today there is exactly one
// such condition and it is deliberate: a city whose [storage.classes] name a
// binding it has not provably converged on would otherwise serve infrastructure
// reads AND writes from a store nothing proved holds its state. The gate that
// decides is storage_boot.go; every caller here does is print the error and
// stop this one city.
func newCityRuntime(p CityRuntimeParams) (*CityRuntime, error) {
	if err := checkReconcilerWiring(p); err != nil {
		return nil, err
	}
	configName := lockedConfigName(p.Cfg, p.CityPath)
	applyRuntimeCityIdentity(p.Cfg, p.CityName)

	var ct crashTracker
	if maxR := p.Cfg.Daemon.MaxRestartsOrDefault(); maxR > 0 {
		ct = newCrashTracker(maxR, p.Cfg.Daemon.RestartWindowDuration())
	}
	configDirty := p.ConfigDirty
	if configDirty == nil {
		configDirty = &atomic.Bool{}
	}

	it := buildIdleTracker(p.Cfg, p.CityName, p.CityPath, p.SP)
	mat := buildMaxSessionAgeTracker(p.Cfg, p.CityName, p.SP)
	adt := buildAssignedWorkDeferTracker(p.Cfg, p.CityName, p.SP)

	wg := newWispGCForCity(p.Cfg, p.CityName)

	managedDoltHealth := p.ManagedDoltHealth
	if managedDoltHealth == nil {
		managedDoltHealth = healthBeadsProviderForPreflight
	}
	managedDoltOwned := p.ManagedDoltOwned
	if managedDoltOwned == nil {
		managedDoltOwned = managedDoltLifecycleOwned
	}
	managedDoltPort := p.ManagedDoltPort
	if managedDoltPort == nil {
		managedDoltPort = currentResolvableManagedDoltPort
	}

	logPrefix := p.LogPrefix
	if logPrefix == "" {
		logPrefix = "gc start"
	}

	ensureManagedDoltPublishedForRuntime(p.CityPath, p.Stderr, logPrefix, backgroundManagedDoltHealth(managedDoltHealth), managedDoltOwned, managedDoltPort)

	// Storage-class routing, resolved once and before any store below is opened
	// for use. A city that authors no [storage] short-circuits inside the gate
	// without constructing a registry or a plan; a city whose config and data
	// disagree stops here rather than serving from the wrong side of a cutover.
	routes, err := storageBootGate(p.CityPath, p.Cfg, logPrefix, p.Rec, p.Stderr)
	if err != nil {
		return nil, err
	}
	warnDegradedServing(routes, p.Stderr, logPrefix)
	// NOTE: the routes are NOT registered as this city's residency answer here.
	// Construction happens before the supervisor knows whether it can take the
	// controller lock, and a replacement that loses it would have repointed the
	// live city's release sweeps at a binding it is about to close. The lock
	// holder registers — see registerResidencyRoutes.

	sweepOrphanedOrderTrackingAtBoot(routes, p.CityPath, p.Cfg, p.Rec, p.Stderr)

	od, orderSnapshot := buildOrderDispatcherWithSnapshot(routes, p.CityPath, p.Cfg, p.Rec, p.Stderr, "gc start: order scan")

	suspendedNames := computeSuspendedNames(p.Cfg, p.CityName, p.CityPath)

	cr := &CityRuntime{
		storageRoutes:           routes,
		bootCityStore:           bootCityStoreFor(p.CityPath),
		unservedRigs:            bootUnservedRigsFor(p.CityPath),
		cityPath:                p.CityPath,
		cityName:                p.CityName,
		configName:              configName,
		tomlPath:                p.TomlPath,
		watchTargets:            p.WatchTargets,
		configRev:               p.ConfigRev,
		configDirty:             configDirty,
		configDebounce:          p.ConfigDebounce,
		reconcilerDrift:         reconcilerModeDrift{running: p.ReconcilerMode, cityPath: p.CityPath, lookupEnv: p.ReconcilerLookupEnv, fellBack: p.ReconcilerV2FellBack},
		cfg:                     p.Cfg,
		sp:                      p.SP,
		publishedRev:            p.ConfigRev,
		publication:             p.Publication,
		buildFn:                 p.BuildFn,
		buildFnWithSessionBeads: p.BuildFnWithSessionBeads,
		dops:                    p.Dops,
		ct:                      ct,
		it:                      it,
		mat:                     mat,
		adt:                     adt,
		wg:                      wg,
		od:                      od,
		orderSet:                orderSnapshot.Orders,
		orderSetSignature:       orderSnapshot.Signature,
		orderRescanEnabled:      true,
		orderRescanLast:         time.Now(),
		trace:                   newSessionReconcilerTraceManager(p.CityPath, p.CityName, p.Stderr),
		rec:                     p.Rec,
		reapSkips:               newReapSkipTracker(),
		poolSessions:            p.PoolSessions,
		forceStopShutdown:       p.ForceStopShutdown,
		suspendedNames:          suspendedNames,
		asyncStartLimiter:       newAsyncStartLimiter(maxParallelStartsPerTick(p.Cfg)),
		transcriptMetaEnabled:   p.TranscriptMetaEnabled,
		convergenceReqCh:        p.ConvergenceReqCh,
		reloadReqCh: func() chan reloadRequest {
			if p.ReloadReqCh != nil {
				return p.ReloadReqCh
			}
			return make(chan reloadRequest)
		}(),
		pokeCh: func() chan struct{} {
			if p.PokeCh != nil {
				return p.PokeCh
			}
			return make(chan struct{}, 1)
		}(),
		controlDispatcherCh: func() chan struct{} {
			if p.ControlDispatcherCh != nil {
				return p.ControlDispatcherCh
			}
			return make(chan struct{}, 1)
		}(),
		nudgeWakeCh:       make(chan struct{}, 1),
		onStarted:         p.OnStarted,
		onStatus:          p.OnStatus,
		managedDoltHealth: managedDoltHealth,
		managedDoltOwned:  managedDoltOwned,
		managedDoltPort:   managedDoltPort,
		logPrefix:         logPrefix,
		stdout:            p.Stdout,
		stderr:            p.Stderr,
	}
	if p.ReconcilerMode == reconcilerV2 {
		cr.installPlanner(p.V2)
	}
	cr.initWake(p.Wake)
	cr.publishPoolDeathHandlers(p.PoolDeathHandlers)
	cr.svc = workspacesvc.NewManager(&serviceRuntime{cr: cr})
	if err := cr.svc.Reload(); err != nil {
		fmt.Fprintf(cr.stderr, "%s: service init: %v\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
	}
	return cr, nil
}

// setControllerState sets the API state for this city. The controller
// state is managed by the caller (who also owns the API server), installed
// before run starts, and never replaced afterward.
// The routes deliberately do NOT cross here. They are a construction input to
// newControllerStateWithRoutes, because the class-routed services a
// controllerState owns — the mail provider and the external-messaging services —
// are built during construction and cannot be re-pointed by a later assignment.
// Installing them here also wrote the field without cs.mu while the API's class
// accessors read it under RLock.
func (cr *CityRuntime) setControllerState(cs *controllerState) {
	cr.cs = cs
	if hook := controllerStateWiredHook; hook != nil {
		hook(cr)
	}
}

// controllerStateWiredHook, when set by a test, observes each city runtime
// right after setControllerState, which both entry points call once the
// controller state's wake is wired. Tests that set it MUST NOT call
// t.Parallel().
var controllerStateWiredHook func(*CityRuntime)

// crashTracker returns the crash tracker for API server wiring.
func (cr *CityRuntime) crashTrack() crashTracker {
	return cr.ct
}

// run executes the reconciliation loop until ctx is canceled. This is
// the per-city main loop — it watches config, reconciles agents, runs
// wisp GC, and dispatches orders.
func (cr *CityRuntime) run(ctx context.Context) {
	// Reaching run() means every init-failure/discard point is behind us:
	// this runtime is the live owner of the city, so its shutdown() is the
	// one allowed to tear the provider's shared server down.
	cr.ownedCity.Store(true)
	defer cr.shutdown()
	if cr.runsV2() {
		// Deferred after shutdown, so it runs first: the v2 planner is
		// stopped before shutdown stops the sessions.
		defer cr.v2.stop()
	}

	dirty := cr.configDirty
	if dirty == nil {
		dirty = &atomic.Bool{}
		cr.configDirty = dirty
	}

	if cr.tomlPath != "" {
		cr.restartConfigWatcher()
		defer cr.stopConfigWatcher()
	}

	// Track effective provider name for hot-reload detection.
	lastProviderName := cr.cfg.Session.Provider
	if v := os.Getenv("GC_SESSION"); v != "" {
		lastProviderName = v
	}
	if lastProviderName == "" {
		lastProviderName = sessionProviderRuntimeDefault
	}

	cityRoot := cr.cityPath
	if cityRoot == "" && cr.tomlPath != "" {
		cityRoot = filepath.Dir(cr.tomlPath)
	}

	// Enforce restrictive permissions on .gc/ and its subdirectories.
	enforceGCPermissions(cr.cityPath, cr.stderr)

	// Open standalone city bead store when controllerState is unavailable.
	// When controllerState is present, it manages the cached city store.
	if cr.cs == nil && cityRoot != "" {
		cityStore := cr.standaloneCityStore
		if store, err := openCityStoreAt(cityRoot); err != nil {
			fmt.Fprintf(cr.stderr, "%s: city bead store: %v (auto-suspend disabled)\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
		} else {
			cityStore = store
		}
		cr.setStandaloneStores(cityStore, buildStandaloneRigStores(cr.cfg, cr.cityPath, cr.stderr))
	}

	// One asynchronous rig containment census per controller boot (S4b,
	// D4): rigs awaiting import, pending clears and rows written to a rig
	// after its import are named once, here, and never in a CLI process. A
	// rig suspended now is censused when it resumes (censusResumedRigs).
	cr.startRigResidueCensus(ctx)

	// The verdict the boot gate already reached is this city's first
	// containment lease: storage-verdict (controller.go) can answer it
	// immediately, without waiting for the first recheck tick below. Route
	// registration (registerResidencyRoutes) always runs before run() is
	// called, so servedContainmentLease can already find these routes by
	// the time this publishes. Boot itself carries no basis for a genesis
	// city — recordInfraGenesis never calls confirmInfraContainment — so
	// there is nothing to publish for one; its first recheck tick publishes
	// instead (boot-check-design.md §4.6, "Genesis: the first tick
	// publishes").
	publishBootContainmentLease(cr.storageRoutes)

	// The containment check the boot gate ran, again every
	// strandRecheckInterval, read-only and report-only: a write that strands
	// rows after boot becomes a storage.binding.stranded event.
	stopStrandRecheck := cr.startStrandRecheck(ctx)
	defer stopStrandRecheck()

	// Publish this city's presence in each of its bead stores and keep it
	// fresh while the city runs, warning when another live city appears on
	// one of them (city_presence_keeper.go). The stop runs before shutdown,
	// which retires the records once the city's sessions are stopped.
	stopPresence := cr.startCityPresence(ctx)
	defer stopPresence()

	// Record bead store health metric.
	telemetry.RecordBeadStoreHealth(context.Background(), cr.cityName, cr.cityBeadStore() != nil)

	// Initialize bead-driven drain tracker and provider-health gate when bead
	// store is available. Under v2 they are never built: every legacy session
	// path also requires sessionDrains, so this is a second exclusivity guard.
	if cr.cityBeadStore() != nil && cr.tomlPath != "" && !cr.runsV2() {
		cr.sessionDrains = newDrainTracker()
		cr.providerHealthGate = newProviderHealthGate()
	}
	if ctx.Err() != nil {
		return
	}

	// Startup instrumentation: per-phase elapsed timing plus a watchdog
	// that dumps goroutines if onStarted has not fired by half of
	// [daemon].start_ready_timeout. Operators previously got a generic
	// client-side timeout with no breadcrumbs (#gco-4pj); these log lines
	// surface where startup is spending its budget.
	startupBegan := time.Now()
	startupReady := make(chan struct{})
	var readyOnce sync.Once
	markReady := func() { readyOnce.Do(func() { close(startupReady) }) }
	defer markReady()
	if total := cr.cfg.Daemon.StartReadyTimeoutDuration(); total > 0 {
		go cr.startupReadinessWatchdog(ctx, startupReady, total/2, total)
	}
	logPhaseElapsed := func(name string, start time.Time) {
		fmt.Fprintf(cr.stderr, "%s: startup phase=%s elapsed=%s\n", //nolint:errcheck // best-effort stderr
			cr.logPrefix, name, time.Since(start).Round(time.Millisecond))
	}

	retryDelay := cr.cfg.Daemon.PatrolIntervalDuration()
	startupRetryLimit := cr.cfg.Daemon.MaxRestartsOrDefault()
	waitForRetry := func() bool {
		timer := time.NewTimer(retryDelay)
		defer timer.Stop()
		select {
		case <-timer.C:
			return true
		case <-ctx.Done():
			return false
		}
	}
	retryStartupStep := func(trigger string, complete func() bool, run func()) bool {
		phaseStart := time.Now()
		defer func() { logPhaseElapsed(trigger, phaseStart) }()
		for attempt := 1; !complete(); attempt++ {
			panicked := cr.safeTick(run, trigger)
			if ctx.Err() != nil {
				return false
			}
			if complete() {
				return true
			}
			if !panicked {
				fmt.Fprintf(cr.stderr, "%s: %s did not complete without panic; stopping city runtime\n", //nolint:errcheck
					cr.logPrefix, trigger)
				return false
			}
			if startupRetryLimit > 0 && attempt >= startupRetryLimit {
				fmt.Fprintf(cr.stderr, "%s: %s did not complete after %d attempt(s); stopping city runtime\n", //nolint:errcheck
					cr.logPrefix, trigger, attempt)
				return false
			}
			if !waitForRetry() {
				return false
			}
		}
		return true
	}

	// Adoption barrier: ensure every running session has a bead.
	// Runs on every startup (rerunnable, crash-safe).
	adoptionComplete := false
	if !retryStartupStep("adoption-barrier", func() bool { return adoptionComplete }, func() {
		if cr.onStatus != nil {
			cr.onStatus("adopting_sessions")
		}
		if cr.cityBeadStore() != nil {
			result, passed := runAdoptionBarrier(cr.cityPath, sessionFrontDoor(cr.sessionsBeadStore().Store), cr.sp, cr.cfg, cr.cityName, clock.Real{}, cr.stderr, false)
			if result.Adopted > 0 {
				fmt.Fprintf(cr.stdout, "Adopted %d running session(s) into bead store.\n", result.Adopted) //nolint:errcheck
			}
			if !passed {
				// Sessions that fail adoption AND have no matching agent are
				// invisible to the bead reconciler (which only processes beaded
				// sessions). They will be cleaned up when they naturally exit.
				// Sessions with matching agents get beads via syncSessionBeads
				// on the next tick.
				fmt.Fprintf(cr.stderr, "%s: adoption barrier: %d session(s) failed bead creation\n", cr.logPrefix, result.Skipped) //nolint:errcheck
			}
		}
		adoptionComplete = true
	}) {
		return
	}
	if ctx.Err() != nil {
		return
	}

	// Initialize convergence handler (requires bead store).
	cr.initConvergenceHandler()
	if ctx.Err() != nil {
		return
	}

	configReloadStart := time.Now()
	cr.applyStartupConfigReload(ctx, dirty, &lastProviderName, cityRoot)
	logPhaseElapsed("config-reload", configReloadStart)
	if ctx.Err() != nil {
		return
	}

	// The runtime inventory lane starts after the startup reload, which can
	// swap the provider, with one synchronous pass so startup reconciliation
	// finds a published inventory: the runtime reapers take their candidates
	// from it. From then on it owns on_death detection, and its worker runs
	// the hooks, off the tick. run() stops both and waits for them on every
	// exit.
	if cr.initRuntimeInventoryLane() != nil {
		inventoryPrimeStart := time.Now()
		cr.primeNow(ctx)
		logPhaseElapsed("inventory-prime", inventoryPrimeStart)
		defer cr.runRuntimeInventoryLane(ctx)()
		if ctx.Err() != nil {
			return
		}
	}

	// Dispatch due orders before startup session reconciliation. A cold-start
	// reconcile can take minutes when it has stale or config-drifted sessions;
	// due event/condition formulas should not wait behind that maintenance work.
	startupOrdersStart := time.Now()
	cr.safeTick(func() {
		cr.dispatchOrders(ctx, cityRoot)
	}, "startup-orders")
	logPhaseElapsed("startup-orders", startupOrdersStart)
	if ctx.Err() != nil {
		return
	}
	// From here order dispatch runs on its own lane, so due orders keep
	// firing through the cold-start reconcile below and every later tick
	// (orders_lane.go). run() stops the lane and waits for it on every exit
	// — including a startup step giving up with ctx still live: before the
	// lane, run() could not return mid-dispatch either, and shutdown drains
	// the dispatchers the lane owns.
	ordersLaneCtx, stopOrdersLane := context.WithCancel(ctx)
	ordersLaneDone := cr.startOrdersLane(ordersLaneCtx, cityRoot)
	defer func() {
		stopOrdersLane()
		<-ordersLaneDone
	}()
	// The wisp GC's work arm reads work ledgers (bd on a hosted city, one
	// subprocess per read), so it runs on its own lane; the tick only wakes it
	// (wisp_gc_work_lane.go).
	workGCLaneCtx, stopWorkGCLane := context.WithCancel(ctx)
	workGCLaneDone := cr.startWorkGCLane(workGCLaneCtx)
	defer func() {
		stopWorkGCLane()
		<-workGCLaneDone
	}()

	// Recover ready work whose canonical pool route was lost or never written
	// (gc.run_target set, gc.routed_to empty) before session reconciliation, so a
	// post-restart rig re-enters pool demand without a manual `gc sling`
	// (ga-n2d.4). Placed before the expensive reconcile for the same reason as
	// startup-orders: routed demand should not wait behind cold-start drift work.
	//
	// The journal feed is armed FIRST, then the startup scan runs. The feed
	// watches from the journal head at the moment it starts, so arming it before
	// the scan makes the two overlap: everything older than the head is the
	// scan's to repair and everything newer is the delta lane's. Arming it after
	// would leave the scan's own duration as a hole no lane is watching. The
	// overlap costs nothing — both passes are idempotent.
	cr.startTickDeltaLanes(ctx, cr.routeRecoveryEventProvider())
	// This is the lane's startup backstop, and it is the LAST full scan on the
	// critical path: from here the tick sees only the event-fed delta pass, and
	// the authoritative scan runs on cadence in the background lane.
	startupRouteRecoveryStart := time.Now()
	cr.safeTick(func() {
		cr.recoverUnroutedWorkRoutes()
	}, "startup-route-recovery")
	logPhaseElapsed("startup-route-recovery", startupRouteRecoveryStart)
	if ctx.Err() != nil {
		return
	}

	// Session bead sync BEFORE reconciliation: ensures beads exist for
	// the reconciler to read/write hashes. Uses ListByLabel (indexed,
	// fast even before CachingStore is primed).
	//
	// Wrapped in safeTick so a panic during startup reconciliation (e.g.
	// a transient bead-store failure triggering a downstream nil deref)
	// does not propagate to the supervisor's panic recovery and cascade
	// into cityRuntime.shutdown(). See issue #663. startupReconcile ends
	// its trace cycle via defer so it's closed out on panic, ctx
	// cancellation, or normal completion alike.
	startupComplete := false
	if !retryStartupStep("startup", func() bool { return startupComplete }, func() {
		startupComplete = cr.startupReconcile(ctx)
	}) {
		return
	}
	if ctx.Err() != nil {
		return
	}

	// Convergence startup reconciliation: recover in-progress convergence
	// beads that were interrupted by a controller crash. Runs after "City
	// started" so it doesn't block readiness. List() waits for the full
	// CachingStore prime, then serves from memory.
	//
	// Wrapped in safeTick so a panic during convergence recovery (same
	// class of transient store failure as #663) doesn't cascade to
	// cityRuntime.shutdown(). Startup does not advance until the active
	// convergence index is populated, so later patrols can drain pending
	// convergence beads.
	convergenceStartupDone := convergenceStartupComplete(cr)
	if !retryStartupStep("convergence-startup", func() bool { return convergenceStartupDone }, func() {
		cr.convergenceStartupReconcile(ctx)
		convergenceStartupDone = true
	}) {
		return
	}
	if ctx.Err() != nil {
		return
	}

	// Mark city as started only after all retry-critical startup work has
	// completed. Publishing readiness before bead reconciliation or
	// convergence index population would let API callers observe a started
	// city whose one-shot startup state is still incomplete.
	if cr.onStatus != nil {
		cr.onStatus("starting_agents")
	}
	if cr.onStarted != nil {
		cr.onStarted()
	}
	markReady()
	fmt.Fprintf(cr.stderr, "%s: startup ready elapsed=%s\n", //nolint:errcheck // best-effort stderr
		cr.logPrefix, time.Since(startupBegan).Round(time.Millisecond))
	fmt.Fprintln(cr.stdout, "City started.") //nolint:errcheck // best-effort stdout
	if ctx.Err() != nil {
		return
	}
	// Pending-interaction detection (session.pending / pending_cleared) runs
	// on its own lane with only the controller (pending_interaction_lane.go).
	// Its event-log rebuild runs on that lane too, so it never delays a tick.
	defer cr.startPendingInteractionLane(ctx)()
	// Track pool instance liveness for death detection.
	var prevPoolRunning map[string]bool
	runTick := func(trigger string) {
		if ctx.Err() != nil {
			return
		}
		// Record the tick reason for any bd subprocess spawned during
		// this tick — TraceBDCall reads it to attribute calls to
		// patrol vs poke. Single-tenant best-effort: restore the
		// previous value on exit so nested ticks don't lose context.
		prev := beads.SetReconcilerTickTrigger(trigger)
		defer beads.RestoreReconcilerTickTrigger(prev)
		cr.safeTick(func() {
			cr.tick(ctx, dirty, &lastProviderName, cityRoot, &prevPoolRunning, trigger)
		}, trigger)
	}
	if dirty.Load() {
		runTick("startup-poke")
		if ctx.Err() != nil {
			return
		}
	}

	interval := cr.cfg.Daemon.PatrolIntervalDuration()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Start the supervisor nudge dispatcher when configured. The wake-socket
	// listener feeds nudgeWakeCh on every producer enqueue, giving sub-second
	// dispatch latency. Patrol-tick fallback inside cr.tick() guarantees
	// eventual delivery if the wake is missed (socket race, listener
	// restart). Legacy mode skips the listener entirely; per-session
	// pollers continue to own delivery.
	if nudgeDispatcherIsSupervisor(cr.cfg) && cr.cityPath != "" {
		if _, err := startNudgeWakeListener(ctx, cr.cityPath, cr.nudgeWakeCh, cr.stderr, cr.logPrefix); err != nil {
			fmt.Fprintf(cr.stderr, "%s: nudge dispatcher: %v (falling back to patrol-only delivery)\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
		}
	}

	// Bridge the provider's push session-event stream (if it has one) into
	// the wake: a session death pokes the reconciler within seconds instead
	// of surfacing at the next patrol scan. Config reload re-points the pump
	// when it swaps the provider.
	cr.sessionEvents = newSessionEventPump(ctx, cr.wakeOf(), cr.stderr, cr.logPrefix)
	if cr.inventoryLane != nil {
		cr.sessionEvents.wakeInventory = cr.inventoryLane.wake
	}
	cr.sessionEvents.restart(cr.sp)

	// Reload acceptance runs on its own goroutine so that a slow tick
	// body (e.g., a session-start wave that waits for startup_timeout)
	// does not block reload request acceptance. The accept path
	// (handleReloadRequest) takes cr.reloadMu to stage activeReload and
	// configDirty; the actual reload work still runs on the reconciler
	// goroutine in the next tick. See bead ga-8nbr.
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			select {
			case <-ctx.Done():
				return
			case req := <-cr.reloadReqCh:
				cr.safeTick(func() {
					cr.handleReloadRequest(&req)
				}, "reload-accept")
			}
		}
	}()
	defer func() {
		<-acceptDone
		cr.failActiveReload("Reload canceled because the controller is shutting down.")
	}()
	// Debounce event-driven ticks so a burst of pokes / control-dispatcher
	// signals collapses into a single fire. Each channel gets its own
	// debouncer so trace-tag identity ("poke" vs "control-dispatcher") is
	// preserved when the deferred tick eventually runs. With debounce=0
	// (the default), arm() falls back to non-blocking send and the loop
	// behaves identically to the pre-debounce implementation.
	pokeDB := newTickDebouncer()
	ctrlDB := newTickDebouncer()
	defer pokeDB.cancelPending()
	defer ctrlDB.cancelPending()
	// Under v2 the planner's pacing replaces tick_debounce (MAINT-017),
	// and the control-dispatcher arm selects on a nil channel.
	controlDispatcherCh := cr.controlDispatcherSignal()
	if cr.runsV2() && cr.cfg.Daemon.TickDebounceDuration() > 0 {
		fmt.Fprintf(cr.stderr, "%s: warning: [daemon] tick_debounce is ignored under the v2 session reconciler; the planner paces its own passes\n", cr.logPrefix) //nolint:errcheck // best-effort stderr
	}

	for {
		// Re-read on every iteration so a hot reload of city.toml takes
		// effect on the next event without disturbing in-flight timers.
		debounce := cr.cfg.Daemon.TickDebounceDuration()
		if cr.runsV2() {
			debounce = 0
		}
		select {
		case <-ticker.C:
			runTick(patrolTickTrigger(pokeDB, ctrlDB))
		case <-cr.pokeCh:
			// Event-driven wake path: sling or API assigned work to a sleeping
			// session. Arm the debouncer; the deferred fire runs runTick("poke")
			// once the burst settles.
			pokeDB.arm(debounce)
		case <-pokeDB.fired():
			runTick("poke")
		case <-cr.nudgeWakeCh:
			cr.safeTick(func() {
				cr.nudgeDispatchTick(ctx)
			}, "nudge-wake")
		case <-controlDispatcherCh:
			ctrlDB.arm(debounce)
		case <-ctrlDB.fired():
			cr.safeTick(func() {
				cr.controlDispatcherTick(ctx)
			}, "control-dispatcher")
		case req := <-cr.convergenceReqCh:
			// Low-latency path: process convergence commands between ticks.
			// processConvergenceRequests() in tick() drains any that arrived
			// during tick processing. Both paths are safe — channel receives
			// are atomic, so each request is processed exactly once.
			// Note: ordering relative to convergenceTick is non-deterministic
			// via this path, but handlers are idempotent so interleaving is safe.
			cr.safeTick(func() {
				reply := cr.safeHandleConvergenceRequest(ctx, req)
				req.replyCh <- reply
			}, "convergence-request")
		case <-ctx.Done():
			return
		}
	}
}

// safeTick runs fn with panic recovery. A panic inside fn is logged to
// stderr and swallowed so the reconciler loop can continue to the next
// tick. Without this wrapper, a panic in the reconciliation body
// propagates to cmd_supervisor.go's per-city goroutine recovery, which
// escalates to cityRuntime.shutdown() -> gracefulStopAll for every
// session in the city. Transient bead-store failures (e.g. Dolt EOF on
// a single metadata write) must not cascade into a full-city restart:
// the next tick is idempotent and will retry the failed work.
//
// This intentionally swallows ALL panics, including non-transient bugs
// (e.g. nil derefs from broken invariants). That tradeoff is explicit:
// a latent invariant bug that panics every tick will log visibly on
// each patrol interval, surfacing the bug via repetition, which is
// strictly better than the prior behavior of one panic killing every
// session in the city with no log of what triggered it. Operators
// should treat repeated "reconciler tick panicked" lines as a bug
// report, not a steady-state condition. The panic signal is intentionally
// stderr-only because recovery must not depend on event-bus availability
// during store or controller failures.
//
// Trigger identifies which tick site fired so operators can correlate
// the log with the cause.
func (cr *CityRuntime) safeTick(fn func(), trigger string) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			// Include the recovered type and a stack trace so a latent
			// invariant bug (e.g. nil deref) is diagnosable from the log
			// alone — crucial because safeTick intentionally swallows
			// the panic and the bug may only surface via repetition.
			fmt.Fprintf(cr.stderr, "%s: reconciler tick panicked (trigger=%s): %v (type=%T)\n%s\n", //nolint:errcheck // best-effort stderr
				cr.logPrefix, trigger, r, r, debug.Stack())
		}
	}()
	fn()
	return false
}

// startupReadinessWatchdog emits a warning + goroutine dump to stderr
// if startup has not signaled ready within delay. delay is normally
// half of [daemon].start_ready_timeout, giving operators a snapshot of
// which goroutines are blocked while the client-side probe still has
// budget left. It exits silently when ready is signaled, when ctx is
// canceled, or after firing once. Run as its own goroutine.
func (cr *CityRuntime) startupReadinessWatchdog(ctx context.Context, ready <-chan struct{}, delay, total time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ready:
		return
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	if cr.runsV2() {
		fmt.Fprintf(cr.stderr, "%s: startup watchdog: session reconciler v2: boot=%s\n", cr.logPrefix, cr.v2.bootState()) //nolint:errcheck // best-effort stderr
	}
	buf := make([]byte, 1<<20)
	n := goruntime.Stack(buf, true)
	fmt.Fprintf(cr.stderr, //nolint:errcheck // best-effort stderr
		"%s: startup watchdog: city %q not ready after %s (half of [daemon].start_ready_timeout=%s); goroutine dump follows:\n%s\n",
		cr.logPrefix, cr.cityName, delay, total, buf[:n])
}

// tickDebouncer coalesces bursty event-driven tick signals into a
// single delayed fire. The first arm() call in a quiet period schedules
// a timer; subsequent arm() calls while the timer is pending are
// dropped (the eventual single fire re-reads authoritative state
// covering all collapsed events). When delay <= 0 it falls back to
// non-blocking send on fired(), preserving the cap=1 channel-level
// coalesce semantics the runtime had before debouncing was added.
//
// Methods are safe to call from multiple goroutines (time.AfterFunc
// callbacks run on their own goroutine).
type tickDebouncer struct {
	mu     sync.Mutex
	timer  *time.Timer
	fireCh chan struct{}
}

// newTickDebouncer allocates a tickDebouncer with a cap=1 fire channel.
// The channel buffer matches the existing pokeCh/controlDispatcherCh
// non-blocking-send pattern so a pending fire collapses with any new
// arm() call that completes before the receiver drains.
func newTickDebouncer() *tickDebouncer {
	return &tickDebouncer{fireCh: make(chan struct{}, 1)}
}

// arm schedules a fire after delay if no fire is already pending. If
// delay <= 0 the fire is enqueued immediately (non-blocking) to keep
// debounce-disabled runtime cost identical to the prior implementation.
func (d *tickDebouncer) arm(delay time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if delay <= 0 {
		select {
		case d.fireCh <- struct{}{}:
		default:
		}
		return
	}
	if d.timer != nil {
		return // already pending — burst collapse
	}
	d.timer = time.AfterFunc(delay, func() {
		d.mu.Lock()
		d.timer = nil
		d.mu.Unlock()
		select {
		case d.fireCh <- struct{}{}:
		default:
		}
	})
}

// cancelPending stops an armed timer and discards a queued fire, if
// any, and reports whether it did either. Used when a higher-priority
// tick (e.g. the periodic patrol) supersedes whatever caused the pending
// fire.
func (d *tickDebouncer) cancelPending() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	pending := false
	if d.timer != nil {
		pending = d.timer.Stop()
		d.timer = nil
	}
	select {
	case <-d.fireCh:
		pending = true
	default:
	}
	return pending
}

// patrolTickTrigger is the trigger of the tick a patrol fire runs. The
// patrol supersedes pending event-driven fires, so they are dropped, but
// it does not cover a pending poke: a patrol tick reads the session
// snapshot from the cache and may reuse the demand snapshot, while a poke
// tick reads the sessions live and rebuilds demand. `gc session new`
// writes its bead in its own process, and on a city whose sessions live in
// the city store nothing else tells the cache, so a dropped poke left the
// new session unseen until some later poke (mc-03yxh). When a poke was
// pending, the tick runs as that poke.
func patrolTickTrigger(pokeDB, ctrlDB *tickDebouncer) string {
	ctrlDB.cancelPending()
	if pokeDB.cancelPending() {
		return "poke"
	}
	return "patrol"
}

// fired returns the channel that emits when a debounced fire is due.
func (d *tickDebouncer) fired() <-chan struct{} {
	return d.fireCh
}

// convScope returns the convergence scope for the given rig name under a read
// lock so callers outside the run() goroutine can safely read the map.
func (cr *CityRuntime) convScope(rig string) *convergenceScope {
	cr.convScopesMu.RLock()
	defer cr.convScopesMu.RUnlock()
	return cr.convScopes[rig]
}

func convergenceStartupComplete(cr *CityRuntime) bool {
	if cr.convScopes == nil || cr.convergenceReqCh == nil {
		return true
	}
	// Startup is complete once every scope's active index is populated.
	for _, scope := range cr.convScopes {
		if scope.adapter.activeIndex == nil {
			return false
		}
	}
	return true
}

// reconcilePoolDeaths detects pool instances that stopped since the prior
// reconciliation and runs their configured death hooks.
func (cr *CityRuntime) reconcilePoolDeaths(prevPoolRunning *map[string]bool) {
	handlers := cr.publishedPoolDeathHandlers()
	if len(handlers) == 0 {
		return
	}
	currentRunning, listErr := cr.sp.ListRunning("")
	if listErr != nil {
		if runtime.IsPartialListError(listErr) {
			fmt.Fprintf(cr.stderr, "%s: pool death check skipped due to partial session listing: %v\n", cr.logPrefix, listErr) //nolint:errcheck // best-effort stderr
		} else {
			fmt.Fprintf(cr.stderr, "%s: pool death check skipped while listing sessions: %v\n", cr.logPrefix, listErr) //nolint:errcheck // best-effort stderr
		}
		return
	}
	currentSet := make(map[string]bool, len(currentRunning))
	for _, name := range currentRunning {
		currentSet[name] = true
	}
	if *prevPoolRunning != nil {
		for sn, info := range handlers {
			if (*prevPoolRunning)[sn] && !currentSet[sn] {
				_ = runPoolDeathHook(cr.poolDeathHook(), cr.stderr, sn, info) // reported on stderr
			}
		}
	}
	*prevPoolRunning = make(map[string]bool)
	for sn := range handlers {
		if currentSet[sn] {
			(*prevPoolRunning)[sn] = true
		}
	}
}

// tickPass is one tick's or one startup step's state, which its phases share
// in order. The tick's arguments are fixed for the pass; the rest is written
// by the phase that produces it and read by the phases after it.
type tickPass struct {
	ctx              context.Context
	dirty            *atomic.Bool
	lastProviderName *string
	cityRoot         string
	prevPoolRunning  *map[string]bool
	trigger          string
	trace            *sessionReconcilerTraceCycle

	configChanged         bool
	manualReload          *reloadRequest
	manualReply           reloadControlReply
	manualReloadCompleted bool
	manualReloadReplied   bool
	dirtyCleared          bool
	// completed marks a pass that ran to its end, or that the FS-pressure
	// gate ended early on purpose: its trace cycle closes completed.
	completed bool

	sessionBeads *sessionBeadSnapshot
	inv          *runtimeInventoryView
	result       DesiredStateResult
	// seatWork is the tick's one read of every work leg (seat_work.go), minted
	// at the first session phase, after the config reload, so it reads this
	// tick's legs. Every session phase answers its seat-work questions from it.
	seatWork *SeatWork
}

func (p *tickPass) recordPhase(site TraceSiteCode, name string, start time.Time, fields map[string]any) {
	if p.trace != nil {
		p.trace.RecordControllerOperation(site, TraceReasonRetained, TraceOutcomeComplete, name, time.Since(start), fields)
	}
}

// softReloadPending reports a manual soft reload that applied or found no
// change: its reply waits for soft-reload acceptance, which amends it from
// post-reconcile state.
func (p *tickPass) softReloadPending() bool {
	return p.manualReload != nil && p.manualReload.soft && p.manualReloadCompleted &&
		(p.manualReply.Outcome == reloadOutcomeApplied || p.manualReply.Outcome == reloadOutcomeNoChange)
}

// tickPhase is one named step of the tick or of the startup step. run
// returns true to end the pass early. session marks a step of the legacy
// session reconciler, which the v2 reconciler owns instead; maintenance names
// the steps of a session phase that are maintenance and outlive it
// (maintenancePhases).
type tickPhase struct {
	name        string
	session     bool
	maintenance []tickPhase
	run         func(cr *CityRuntime, p *tickPass) (stop bool)
}

// legacyTickPhases is the tick, in order. tick() runs it as is.
var legacyTickPhases = []tickPhase{
	{name: "reconcile_pool_deaths", run: (*CityRuntime).tickReconcilePoolDeaths},
	{name: "config_reload", run: (*CityRuntime).tickConfigReload},
	{name: "fs_pressure_gate", run: (*CityRuntime).tickFSPressureGate},
	{name: "managed_dolt_preflight", run: (*CityRuntime).tickManagedDoltPreflight},
	{name: "wake_orders_lane", run: (*CityRuntime).tickWakeOrdersLane},
	{name: "runtime_inventory_lane", run: (*CityRuntime).tickRecordInventoryLane},
	{name: "recover_unrouted_work_routes", run: (*CityRuntime).tickRecoverUnroutedWorkRoutes},
	{name: "load_session_snapshot", run: (*CityRuntime).tickLoadSessionSnapshot},
	{name: "cleanup_dead_runtime_session_corpses", session: true, run: (*CityRuntime).phaseCleanupDeadRuntimeSessionCorpses},
	{name: "reap_runtimes_bound_to_closed_beads", run: (*CityRuntime).phaseReapRuntimesBoundToClosedBeads},
	{name: "sweep_process_table_orphans", run: (*CityRuntime).tickSweepProcessTableOrphans},
	{name: "reap_stale_session_beads", session: true, run: (*CityRuntime).tickReapStaleSessionBeads},
	{name: "reap_closed_bead_worktrees", run: (*CityRuntime).tickReapClosedBeadWorktrees},
	{name: "finalize_drain_ack_stop_pending", session: true, run: (*CityRuntime).tickFinalizeDrainAckStopPending},
	{name: "demand_desired_state_and_sync", session: true, run: (*CityRuntime).tickDemandDesiredStateAndSync},
	{name: "reap_stale_extmsg_bindings", run: (*CityRuntime).tickReapStaleExtmsgBindings},
	{name: "reap_stale_extmsg_participants", run: (*CityRuntime).tickReapStaleExtmsgParticipants},
	{name: "refresh_desired_state", session: true, run: (*CityRuntime).tickRefreshDesiredState},
	{name: "apply_soft_reload_acceptance", session: true, run: (*CityRuntime).tickApplySoftReloadAcceptance},
	{name: "bead_reconcile_tick", session: true, maintenance: beadReconcileMaintenancePhases, run: (*CityRuntime).tickBeadReconcile},
	{name: "retire_suspended_rig_scopes", run: (*CityRuntime).tickRetireSuspendedRigScopes},
	{name: "reconcile_execution_completions", run: (*CityRuntime).tickReconcileExecutionCompletions},
	{name: "wisp_gc", run: (*CityRuntime).tickWispGC},
	{name: "workspace_service_tick", run: (*CityRuntime).tickWorkspaceService},
	{name: "auto_suspend_chat_sessions", session: true, run: (*CityRuntime).tickAutoSuspendChatSessions},
	{name: "process_convergence_requests", run: (*CityRuntime).tickProcessConvergenceRequests},
	{name: "convergence_tick", run: (*CityRuntime).tickConvergence},
}

// runTickPhases runs phases in order and reports whether the pass reached its
// end. A session phase is skipped when legacySessionEntry refuses it.
func (cr *CityRuntime) runTickPhases(p *tickPass, phases []tickPhase) bool {
	for _, phase := range phases {
		if phase.session && cr.legacySessionEntry(phase.name) {
			continue
		}
		if phase.session && p.seatWork == nil {
			p.seatWork = cr.newSeatWork()
		}
		if phase.run(cr, p) {
			return false
		}
	}
	return true
}

// tick performs one reconciliation tick: pool death detection, config
// reload (if dirty), agent reconciliation, wisp GC, and order
// dispatch. Its steps are legacyTickPhases, in order.
func (cr *CityRuntime) tick(
	ctx context.Context,
	dirty *atomic.Bool,
	lastProviderName *string,
	cityRoot string,
	prevPoolRunning *map[string]bool,
	trigger string,
) {
	if ctx.Err() != nil {
		return
	}
	traceTrigger := trigger
	traceDetail := "controller_tick"
	if cr.runsV2() {
		traceDetail = "maintenance_tick"
	}
	cr.reloadMu.Lock()
	hasActive := cr.activeReload != nil
	cr.reloadMu.Unlock()
	if hasActive {
		traceDetail = "manual_reload"
	}
	p := &tickPass{
		ctx:              ctx,
		dirty:            dirty,
		lastProviderName: lastProviderName,
		cityRoot:         cityRoot,
		prevPoolRunning:  prevPoolRunning,
		trigger:          trigger,
	}
	p.trace = cr.beginTraceCycle(traceTrigger, traceDetail, nil)
	// End the trace via defer so a panic recovered by safeTick still
	// closes the cycle (aborted). completed flips at the normal end of the
	// tick below.
	defer func() {
		if p.trace != nil {
			completion := TraceCompletionAborted
			if p.completed {
				completion = TraceCompletionCompleted
			}
			p.trace.end(completion, traceRecordPayload{"phase": "tick", "trigger": traceTrigger})
		}
	}()
	// Under v2 every maintenance tick, however it ends, records the pass.
	defer func() {
		if cr.runsV2() {
			cr.recordV2Pass(p.trace)
		}
	}()
	defer func() {
		if p.dirtyCleared && !p.completed && p.manualReload == nil {
			dirty.Store(true)
		}
		if p.manualReload == nil || p.manualReloadReplied {
			return
		}
		reply := reloadControlReply{
			Outcome: reloadOutcomeFailed,
			Error:   fmt.Sprintf("Reload failed because reconciliation tick %q panicked before completion.", trigger),
		}
		if p.manualReloadCompleted {
			reply = p.manualReply
		}
		cr.sendReloadReply(p.manualReload.doneCh, reply)
		cr.clearActiveReloadIf(p.manualReload)
	}()
	if !hasActive && cr.enterBeadsQuiescenceIfDue(ctx) {
		// Suspended with nothing running: no bead-store phase runs until the
		// city resumes. Workspace services are not suspended with the city,
		// so their supervision still ticks. A pending config change stays
		// dirty and is applied on the first tick after resume.
		cr.tickWorkspaceService(p)
		p.completed = true
		return
	}
	if !cr.runTickPhases(p, cr.tickPhases()) {
		return
	}
	cr.completeManualReload(p)
	p.completed = true
}

// completeManualReload sends a manual reload's reply once.
func (cr *CityRuntime) completeManualReload(p *tickPass) {
	if p.manualReload == nil || p.manualReloadReplied {
		return
	}
	cr.sendReloadReply(p.manualReload.doneCh, p.manualReply)
	p.manualReloadReplied = true
	cr.clearActiveReloadIf(p.manualReload)
}

// tickReconcilePoolDeaths detects pool instance deaths since last tick.
// Ordered ahead of the config reload so it compares against the config the
// deaths happened under. While the inventory lane runs it owns on_death, off
// the tick (runtime_inventory_ondeath.go).
func (cr *CityRuntime) tickReconcilePoolDeaths(p *tickPass) bool {
	if cr.inventoryLane == nil {
		cr.reconcilePoolDeaths(p.prevPoolRunning)
	}
	return false
}

func (cr *CityRuntime) tickConfigReload(p *tickPass) bool {
	if p.dirty.Load() {
		// Mark the reload in progress before clearing the flag, so ReadyWork
		// never finds it neither pending nor in progress (configFreshness). Only
		// this goroutine clears the flag, so a change marked after the Load
		// stays marked for the next tick.
		fresh := cr.freshness()
		fresh.beginChange()
		defer func() { fresh.endReload(p.manualReply.Outcome) }()
		p.configChanged = p.dirty.Swap(false)
	}
	if p.configChanged {
		p.dirtyCleared = true
		source := reloadSourceWatch
		cr.reloadMu.Lock()
		if cr.activeReload != nil {
			source = reloadSourceManual
			p.manualReload = cr.activeReload
		}
		cr.reloadMu.Unlock()
		if cr.runsV2() {
			cr.reloadV2(p, source)
			return p.ctx.Err() != nil
		}
		p.manualReply = cr.reloadConfigTraced(p.ctx, p.lastProviderName, p.cityRoot, p.trace, source)
		if p.manualReload != nil {
			p.manualReloadCompleted = true
			// #3206 defense-in-depth: a manual reload's reply is already final
			// here unless soft-reload acceptance will amend it from
			// post-reconcile state. For every other manual reload, send the
			// reply now — before the session-reconcile phases — so reload-reply
			// latency does not scale with tick work. (Order dispatch no longer
			// runs in the tick at all; it is on the orders lane.) AUTO ticks
			// (manualReload == nil) have no reply to send early. The end-of-tick
			// completeManualReload() is idempotent, so soft Applied/NoChange
			// reloads still reply after applySoftReloadAcceptance.
			if !p.softReloadPending() {
				cr.completeManualReload(p)
			}
		}
	}
	return p.ctx.Err() != nil
}

func (cr *CityRuntime) tickFSPressureGate(p *tickPass) bool {
	if !p.configChanged && cr.shouldSkipTickForFSPressure(p.trace, p.trigger) {
		cr.processConvergenceRequests(p.ctx)
		p.completed = true
		return true
	}
	if p.configChanged {
		cr.resetFSPressureEpisode()
	}
	return false
}

func (cr *CityRuntime) tickManagedDoltPreflight(p *tickPass) bool {
	phaseStart := time.Now()
	cr.ensureManagedDoltPublishedForTick(p.ctx)
	p.recordPhase(TraceSiteControllerTickPhase, "managed_dolt_preflight", phaseStart, nil)
	return p.ctx.Err() != nil
}

// tickWakeOrdersLane wakes the orders lane. Order dispatch used to run here,
// before the expensive session reconcile phases, so due formulas were not
// starved by slow startup/config drift work, and after the pressure gate and
// managed-Dolt preflight so skipped or endpoint-repair ticks added no
// tracking writes first. It now runs on its own lane (orders_lane.go), which
// never waits on session work at all and applies the same gate and preflight
// itself. The tick only wakes the lane, at the point it used to dispatch and
// after this tick's config reload. The lane runs the wake's pass at once if
// it has idled as long as its last pass ran, and otherwise as soon as it has
// (orders_lane.go).
//
// The lane runs on its own goroutine, so the tick's record is where its
// liveness shows: the age of its last pass that reached dispatch, and its
// trigger.
func (cr *CityRuntime) tickWakeOrdersLane(p *tickPass) bool {
	phaseStart := time.Now()
	ordersLane := cr.ordersLaneOf()
	ordersLane.wake()
	ordersFields := map[string]any{}
	passAt, passReason, passRan := ordersLane.lastPass()
	addBackstopAgeFields(ordersFields, passAt, passReason, passRan)
	p.recordPhase(TraceSiteControllerTickPhase, "wake_orders_lane", phaseStart, ordersFields)
	return false
}

// tickRecordInventoryLane records the runtime inventory lane, which also runs
// on its own goroutine: the tick records its pass age, its last result and
// the age of the published snapshot and generation, per backend.
func (cr *CityRuntime) tickRecordInventoryLane(p *tickPass) bool {
	if lane := cr.inventoryLane; lane != nil && p.trace != nil {
		phaseStart := time.Now()
		p.recordPhase(TraceSiteControllerTickPhase, "runtime_inventory_lane", phaseStart, lane.tickFields(phaseStart))
	}
	return false
}

// tickRecoverUnroutedWorkRoutes re-routes ready work whose canonical pool
// route was lost or never written (gc.run_target set, gc.routed_to empty), so
// the autoscaler — which keys on gc.routed_to — sees it as demand without a
// manual `gc sling` (ga-n2d.4).
//
// The tick runs the DELTA half only: the beads the event feed named since
// the last pass, and nothing else. A steady tick names nothing and reads no
// store at all. The authoritative full scan this replaced was 185.3s of a
// ~360s tick (ga-l7jdg) and now runs off-tick in the backstop lane.
func (cr *CityRuntime) tickRecoverUnroutedWorkRoutes(p *tickPass) bool {
	phaseStart := time.Now()
	routeReport := cr.recoverUnroutedWorkRoutesDelta()
	if p.trace != nil {
		// The convergence lane runs on a background goroutine, so the tick's
		// record is where its age becomes visible: `gc trace` answers "when did
		// the backstop last converge, and why was it due" without an operator
		// having to find the log line.
		routeFields := routeReport.fields()
		backstopAt, backstopReason, backstopRan := cr.routeRecoveryLaneOf().lastBackstop()
		addBackstopAgeFields(routeFields, backstopAt, backstopReason, backstopRan)
		p.trace.RecordControllerOperation(TraceSiteControllerTickPhase, TraceReasonRetained, routeReport.outcome(),
			"recover_unrouted_work_routes", time.Since(phaseStart), routeFields)
	}
	return p.ctx.Err() != nil
}

// tickLoadSessionSnapshot loads the session snapshot the phases after it
// read, and the inventory view the runtime reapers take their candidates
// from: the inventory lane's last pass when it is fresh, else nil, and they
// list live.
//
// Under v2 a poke is a maintenance wake, and the snapshot feeds maintenance
// consumers only, so it is always the cached read: the planner, not the
// tick, picks up another process's session writes.
func (cr *CityRuntime) tickLoadSessionSnapshot(p *tickPass) bool {
	phaseStart := time.Now()
	if cr.runsV2() {
		p.sessionBeads = cr.loadSessionBeadSnapshot()
	} else {
		p.sessionBeads = cr.loadTickSessionBeadSnapshot(p.trigger)
	}
	p.recordPhase(TraceSiteSessionSnapshot, "load_session_snapshot.initial", phaseStart, traceSessionSnapshotFields(p.sessionBeads))
	if p.trace != nil && p.sessionBeads != nil {
		p.trace.RecordSessionBaseline("", "", traceRecordPayload{
			"open_count": len(p.sessionBeads.OpenInfos()),
		})
		_ = p.trace.flushCurrentBatch(TraceDurabilityDurable)
	}
	p.inv = cr.inventoryViewForTick()
	return false
}

// phaseCleanupDeadRuntimeSessionCorpses reaps open session beads whose tmux
// session is dead before loading demand so stale names cannot block
// desired-state computation (#742).
//
// A cleanup that closed or reaped anything reloads the snapshot, as the stale
// bead reap does: the demand build reads it, and a row closed here that is
// still inside its post-create protection window would otherwise count as a
// fresh session and mint a successor for a pool that has no demand.
//
// Session bead sync runs BEFORE reconciliation (one-tick state lag; see
// run()). Post-reconcile sync was intentionally removed: the daemon's next
// tick corrects bead state, and the pre-reconcile sync is sufficient for the
// reconciler to read/write hashes during reconciliation.
func (cr *CityRuntime) phaseCleanupDeadRuntimeSessionCorpses(p *tickPass) bool {
	phaseStart := time.Now()
	cleaned := cleanupDeadRuntimeSessionCorpses(cr.cityPath, cr.sessionsBeadStore().Store, p.seatWork, p.sessionBeads, cr.sessionDrains, cr.sp, p.inv, clock.Real{}, cr.stderr)
	p.recordPhase(TraceSiteControllerTickPhase, "cleanup_dead_runtime_session_corpses", phaseStart, p.inv.corpsePhaseFields())
	if cleaned > 0 {
		phaseStart = time.Now()
		p.sessionBeads = cr.loadSessionBeadSnapshot()
		p.recordPhase(TraceSiteSessionSnapshot, "load_session_snapshot.after_corpse_cleanup", phaseStart, traceSessionSnapshotFields(p.sessionBeads))
	}
	return false
}

// phaseReapRuntimesBoundToClosedBeads reaps live runtimes still bound to a
// closed bead (e.g. a named-session identity re-minted as a pool slot) so the
// name's current owner can rebind it and attach lands on the right runtime.
func (cr *CityRuntime) phaseReapRuntimesBoundToClosedBeads(p *tickPass) bool {
	phaseStart := time.Now()
	sessions := cr.sessionsBeadStore().Store
	ownerless := newOwnerlessReap(cr.cityPath, cr.cfg, sessions, cr.rigBeadStores, &cr.ownerlessRuntimes, cr.rec, time.Now()) // residency:allow — the census frame; sessionCensusStoreCandidates plans the legs (storeref.Plan)
	reapRuntimesBoundToClosedBeadsWith(sessions, p.sessionBeads, cr.sessionDrains, cr.sp, p.inv, cr.cityPath, ownerless, cr.stderr)
	p.recordPhase(TraceSiteControllerTickPhase, "reap_runtimes_bound_to_closed_beads", phaseStart, p.inv.closedBoundPhaseFields())
	return false
}

func (cr *CityRuntime) tickSweepProcessTableOrphans(p *tickPass) bool {
	phaseStart := time.Now()
	swept := sweepProcessTableOrphans(cr.sp, p.sessionBeads, p.inv, cr.sessionsBeadStore().Store, cr.cityPath, cr.stderr)
	if swept > 0 {
		fmt.Fprintf(cr.stderr, "session reconciler: swept %d process-table orphan runtime(s)\n", swept) //nolint:errcheck
	}
	p.recordPhase(TraceSiteControllerTickPhase, "sweep_process_table_orphans", phaseStart, map[string]any{"reaped": swept})
	return false
}

func (cr *CityRuntime) tickReapStaleSessionBeads(p *tickPass) bool {
	phaseStart := time.Now()
	reaped := cr.reapStaleSessionBeads(p.seatWork)
	p.recordPhase(TraceSiteControllerTickPhase, "reap_stale_session_beads", phaseStart, map[string]any{"reaped": reaped})
	if reaped > 0 {
		phaseStart = time.Now()
		p.sessionBeads = cr.loadSessionBeadSnapshot()
		p.recordPhase(TraceSiteSessionSnapshot, "load_session_snapshot.after_reap", phaseStart, traceSessionSnapshotFields(p.sessionBeads))
	}
	return false
}

// tickReapClosedBeadWorktreesFn is the tick's call into the closed-bead
// worktree reaper, a seam so tests can pin which rig stores it is handed.
var tickReapClosedBeadWorktreesFn = reapClosedBeadWorktrees

func (cr *CityRuntime) tickReapClosedBeadWorktrees(p *tickPass) bool {
	reapEnabled := cr.cfg.Daemon.AutoReapClosedBeadWorktreesEnabled()
	reapDryRun := cr.cfg.Daemon.AutoReapClosedBeadWorktreesDryRunEnabled()
	if reapEnabled || reapDryRun {
		phaseStart := time.Now()
		// Cross-check the liveness gate against the current open-session set in
		// addition to the authoritative /proc cwd scan. Real removal supersedes
		// dry-run when both flags are set.
		liveSessionDirs := liveSessionWorktreeDirs(p.sessionBeads)
		report := tickReapClosedBeadWorktreesFn(cr.cityPath, cr.cfg, withoutSuspendedRigs(cr.cityPath, cr.cfg, cr.rigBeadStores()), liveSessionDirs, !reapEnabled, cr.rec, cr.reapSkips, cr.stderr)
		p.recordPhase(TraceSiteControllerTickPhase, "reap_closed_bead_worktrees", phaseStart, map[string]any{
			"reaped":    len(report.Reaped),
			"protected": len(report.Protected),
			"dry_run":   !reapEnabled,
		})
		// Agent-home worktree cleanup performs real removals, so it runs only
		// when real reaping is enabled — never under dry-run.
		if reapEnabled {
			phaseStart = time.Now()
			agentHomesReset := cleanupClosedBeadAgentHomeWorktrees(cr.cityPath, cr.cfg, withoutSuspendedRigs(cr.cityPath, cr.cfg, cr.rigBeadStores()), cr.stderr)
			p.recordPhase(TraceSiteControllerTickPhase, "cleanup_agent_home_worktrees", phaseStart, map[string]any{"reset": agentHomesReset})
		}
	}
	return p.ctx.Err() != nil
}

func (cr *CityRuntime) tickFinalizeDrainAckStopPending(p *tickPass) bool {
	phaseStart := time.Now()
	finalizedDrainAckStops := 0
	if p.sessionBeads != nil {
		finalizedDrainAckStops = finalizeDrainAckStopPendingSessions(
			cr.cityPath,
			cr.cfg,
			cr.sp,
			cr.sessionsBeadStore(),
			p.seatWork,
			p.sessionBeads.OpenInfos(),
			cr.dops,
			cr.sessionDrains,
			&cr.asyncStops,
			clock.Real{},
			cr.rec,
			cr.stderr,
		)
	}
	p.recordPhase(TraceSiteControllerTickPhase, "finalize_drain_ack_stop_pending", phaseStart, map[string]any{
		"finalized": finalizedDrainAckStops,
	})
	if finalizedDrainAckStops > 0 {
		phaseStart = time.Now()
		p.sessionBeads = cr.loadSessionBeadSnapshot()
		p.recordPhase(TraceSiteSessionSnapshot, "load_session_snapshot.after_drain_ack_stop_pending", phaseStart, traceSessionSnapshotFields(p.sessionBeads))
	}
	return p.ctx.Err() != nil
}

func (cr *CityRuntime) tickDemandDesiredStateAndSync(p *tickPass) bool {
	phaseStart := time.Now()
	demand := cr.loadDemandSnapshot(p.sessionBeads, p.trace, p.trigger, p.configChanged)
	p.recordPhase(TraceSiteDemandSnapshot, "load_demand_snapshot", phaseStart, map[string]any{
		"config_changed": p.configChanged,
		"trigger":        p.trigger,
	})
	p.result = demand.result
	phaseStart = time.Now()
	p.sessionBeads = cr.loadSessionBeadSnapshot()
	p.recordPhase(TraceSiteSessionSnapshot, "load_session_snapshot.after_demand", phaseStart, traceSessionSnapshotFields(p.sessionBeads))
	phaseStart = time.Now()
	p.result = cr.refreshDesiredState(p.result, p.sessionBeads)
	p.recordPhase(TraceSiteDesiredStateBuild, "refresh_desired_state.before_sync", phaseStart, traceDesiredStateFields(p.result))
	phaseStart = time.Now()
	_ = cr.syncBeadsAndUpdateIndex(p.seatWork, p.result.State, p.sessionBeads, p.recordPhase)
	p.recordPhase(TraceSiteSessionSync, "sync_beads_and_update_index", phaseStart, traceDesiredStateFields(p.result))
	// Reload snapshot after sync so the reconciler sees metadata written
	// by syncBeadsAndUpdateIndex (e.g., configured_named_session/mode
	// stamped on adopted beads). The CachingStore has the updated data
	// from SetMetadataBatch write-through.
	phaseStart = time.Now()
	p.sessionBeads = cr.loadSessionBeadSnapshot()
	p.recordPhase(TraceSiteSessionSnapshot, "load_session_snapshot.after_sync", phaseStart, traceSessionSnapshotFields(p.sessionBeads))
	return false
}

// tickReapStaleExtmsgBindings re-points external-message bindings at
// respawned sessions (and clears bindings whose session is gone) now that
// replacement beads are visible.
func (cr *CityRuntime) tickReapStaleExtmsgBindings(p *tickPass) bool {
	phaseStart := time.Now()
	stores := cr.cityStores()
	reapStaleExtmsgBindings(p.ctx, stores.Mail(), stores.Sessions(), time.Now(), cr.stderr)
	p.recordPhase(TraceSiteControllerTickPhase, "reap_stale_extmsg_bindings", phaseStart, nil)
	return false
}

// tickReapStaleExtmsgParticipants re-points group participants at respawned
// sessions and carries their group-owned transcript membership; the
// participant side has no read-time membership overlay, so this backstop is
// what converges binding-less participants the binding reaper never sees.
func (cr *CityRuntime) tickReapStaleExtmsgParticipants(p *tickPass) bool {
	phaseStart := time.Now()
	stores := cr.cityStores()
	reapStaleExtmsgParticipants(p.ctx, stores.Mail(), stores.Sessions(), cr.stderr)
	p.recordPhase(TraceSiteControllerTickPhase, "reap_stale_extmsg_participants", phaseStart, nil)
	return false
}

func (cr *CityRuntime) tickRefreshDesiredState(p *tickPass) bool {
	phaseStart := time.Now()
	p.result = cr.refreshDesiredState(p.result, p.sessionBeads)
	p.recordPhase(TraceSiteDesiredStateBuild, "refresh_desired_state.after_sync", phaseStart, traceDesiredStateFields(p.result))
	return false
}

func (cr *CityRuntime) tickApplySoftReloadAcceptance(p *tickPass) bool {
	if p.softReloadPending() {
		phaseStart := time.Now()
		cr.applySoftReloadAcceptance(&p.manualReply, p.result.State, p.sessionBeads)
		p.recordPhase(TraceSiteConfigReload, "apply_soft_reload_acceptance", phaseStart, nil)
		phaseStart = time.Now()
		p.sessionBeads = cr.loadSessionBeadSnapshot()
		p.recordPhase(TraceSiteSessionSnapshot, "load_session_snapshot.after_soft_reload", phaseStart, traceSessionSnapshotFields(p.sessionBeads))
	}
	return false
}

// tickBeadReconcile runs the bead-driven reconcile (requires bead store /
// drain tracker).
func (cr *CityRuntime) tickBeadReconcile(p *tickPass) bool {
	if cr.sessionDrains != nil {
		phaseStart := time.Now()
		cr.beadReconcileTick(p.ctx, p.seatWork, p.result, p.sessionBeads, p.trace, false)
		p.recordPhase(TraceSiteControllerTickPhase, "bead_reconcile_tick", phaseStart, traceDesiredStateFields(p.result))
	}
	return false
}

// tickReconcileExecutionCompletions repairs step-close lifecycle gaps. A step
// close and its journal row are two writes, and the row is best-effort: a
// crash between them, or a close that emitted nothing (a Tx-shaped write),
// leaves a lifecycle gap no event names. The tick repairs only the roots the
// journal named since the last pass; the whole-corpus convergence sweep runs
// off-tick in the background lane.
//
// The old gate here was `trigger == "patrol"`, which is not a cadence: under
// overload every surviving ticker fire IS a patrol trigger, so the full pass
// ran on every tick and cost 72.4s of it (ga-l7jdg).
func (cr *CityRuntime) tickReconcileExecutionCompletions(p *tickPass) bool {
	if cr.cs != nil {
		phaseStart := time.Now()
		completionsLane := cr.completionsLaneOf()
		namedRoots := completionsLane.takePending()
		emitted := cr.cs.reconcileExecutionCompletionsDelta(namedRoots)
		completionFields := map[string]any{
			"lane":        "delta",
			"named_roots": len(namedRoots),
			"emitted":     emitted,
		}
		sweptAt, sweptReason, swept := completionsLane.lastSweep()
		addBackstopAgeFields(completionFields, sweptAt, sweptReason, swept)
		p.recordPhase(TraceSiteControllerTickPhase, "reconcile_execution_completions", phaseStart, completionFields)
	}
	return false
}

// tickWispGC purges expired closed molecules. The molecule/wisp/workflow
// purge arm routes through the typed graph-class store; the read-message
// retention arm through the typed messaging-class store. Both collapse to the
// city store today, so the GC is byte-identical. The closed session purge arm
// gets the sessions class only when it is relocated onto a SQLite infra
// ledger; on an unsplit city it gets nothing and never touches the work store.
func (cr *CityRuntime) tickWispGC(p *tickPass) bool {
	stores := cr.cityStores()
	if graphStore := stores.Graph(); cr.wg != nil && graphStore.Store != nil && cr.wg.shouldRun(time.Now()) {
		phaseStart := time.Now()
		// On a city that relocates the graph class, the attachment holders and
		// the v1 poured molecule roots live on the work legs, not the binding
		// the GC sweeps (wispGCLegs). A single-store city hands none: its
		// graph-class store is its work store.
		var legs wispGCLegs
		if _, relocated := graphClassBinding(cr.storageRoutes); relocated { // residency:allow — asks only whether the graph class is relocated; the legs come from the census plan (workLegs)
			legs = cr.workLegs()
		}
		// The pass's readers: the epoch's Molecule{Roots} plan over the
		// census legs (graph alone when legs is nil).
		roots := wispGCGraphRoots(stores, graphStore)
		if legs != nil {
			roots = legs.wispGCRoots(stores, graphStore)
		}
		purged, gcErr := cr.wg.runGC(roots, legs, graphStore, cr.infraSessionLedger(), cr.mailBeadStore(), time.Now())
		payload := map[string]any{"purged": purged}
		if legs != nil {
			// The work arm runs on its own lane; the tick only wakes it and
			// records how stale its last pass is.
			lane := cr.workGCLaneOf()
			lane.wake()
			if age, ran := lane.lastPassAge(time.Now()); ran {
				payload["work_arm_last_pass_age_ms"] = age.Milliseconds()
			}
		}
		p.recordPhase(TraceSiteControllerTickPhase, "wisp_gc", phaseStart, payload)
		if gcErr != nil {
			for _, line := range strings.Split(gcErr.Error(), "\n") {
				if line == "" {
					continue
				}
				fmt.Fprintf(cr.stderr, "%s: wisp gc: %s\n", cr.logPrefix, line) //nolint:errcheck // best-effort stderr
			}
		}
		if purged > 0 {
			fmt.Fprintf(cr.stdout, "Bead GC: purged %d expired bead(s)\n", purged) //nolint:errcheck // best-effort stdout
		}
	}
	return false
}

func (cr *CityRuntime) tickWorkspaceService(p *tickPass) bool {
	if cr.svc != nil {
		phaseStart := time.Now()
		cr.svc.Tick(p.ctx, time.Now())
		p.recordPhase(TraceSiteControllerTickPhase, "workspace_service_tick", phaseStart, nil)
	}
	return false
}

// tickAutoSuspendChatSessions suspends detached idle chat sessions.
func (cr *CityRuntime) tickAutoSuspendChatSessions(p *tickPass) bool {
	if idleTimeout := cr.cfg.ChatSessions.IdleTimeoutDuration(); idleTimeout > 0 {
		phaseStart := time.Now()
		autoSuspendChatSessions(cr.cityPath, cr.cfg, cr.sessionsBeadStore().Store, cr.sp, idleTimeout, clock.Real{}, cr.stdout, cr.stderr)
		p.recordPhase(TraceSiteControllerTickPhase, "auto_suspend_chat_sessions", phaseStart, map[string]any{"idle_timeout_ms": idleTimeout.Milliseconds()})
	}
	return false
}

// tickProcessConvergenceRequests drains queued convergence requests (CLI
// commands) BEFORE the convergence tick so user commands (e.g. stop) take
// precedence over automated progression.
func (cr *CityRuntime) tickProcessConvergenceRequests(p *tickPass) bool {
	phaseStart := time.Now()
	cr.processConvergenceRequests(p.ctx)
	p.recordPhase(TraceSiteControllerTickPhase, "process_convergence_requests", phaseStart, nil)
	return false
}

// tickConvergence processes active convergence loops.
func (cr *CityRuntime) tickConvergence(p *tickPass) bool {
	phaseStart := time.Now()
	cr.convergenceTick(p.ctx)
	p.recordPhase(TraceSiteControllerTickPhase, "convergence_tick", phaseStart, nil)
	return false
}

// legacyStartupPhases is the startup step, in order: the first reconcile,
// before the city reports ready. startupReconcile runs it as is.
var legacyStartupPhases = []tickPhase{
	{name: "managed_dolt_preflight", run: (*CityRuntime).startupManagedDoltPreflight},
	{name: "load_session_snapshot", run: (*CityRuntime).startupLoadSessionSnapshot},
	{name: "cleanup_dead_runtime_session_corpses", session: true, run: (*CityRuntime).phaseCleanupDeadRuntimeSessionCorpses},
	{name: "reap_runtimes_bound_to_closed_beads", run: (*CityRuntime).phaseReapRuntimesBoundToClosedBeads},
	{name: "sweep_process_table_orphans", run: (*CityRuntime).startupSweepProcessTableOrphans},
	{name: "reap_stale_session_beads", session: true, run: (*CityRuntime).startupReapStaleSessionBeads},
	{name: "build_desired_state_and_sync", session: true, run: (*CityRuntime).startupBuildDesiredStateAndSync},
	{name: "bead_reconcile_tick", session: true, maintenance: bootBeadReconcileMaintenancePhases, run: (*CityRuntime).startupBeadReconcile},
}

// startupReconcile runs the startup step, legacyStartupPhases, and reports
// whether it completed. Its trace cycle begins once the session snapshot is
// loaded and ends on every exit, panic included. Under v2 it runs the
// maintenance phases, then boots the v2 runtime on ctx (bootV2).
func (cr *CityRuntime) startupReconcile(ctx context.Context) bool {
	p := &tickPass{ctx: ctx}
	defer func() {
		if p.trace != nil {
			completion := TraceCompletionAborted
			if p.completed {
				completion = TraceCompletionCompleted
			}
			p.trace.end(completion, traceRecordPayload{"phase": "startup"})
		}
	}()
	phases := legacyStartupPhases
	if cr.runsV2() {
		phases = v2StartupPhases
	}
	p.completed = cr.runTickPhases(p, phases)
	if p.completed && cr.runsV2() {
		p.completed = cr.bootV2(ctx)
	}
	return p.completed
}

func (cr *CityRuntime) startupManagedDoltPreflight(p *tickPass) bool {
	cr.ensureManagedDoltPublishedForTick(p.ctx)
	return false
}

func (cr *CityRuntime) startupLoadSessionSnapshot(p *tickPass) bool {
	p.sessionBeads = cr.loadSessionBeadSnapshot()
	p.trace = cr.beginTraceCycle("startup", "initial_reconcile", p.sessionBeads)
	p.inv = cr.inventoryViewForTick()
	return false
}

func (cr *CityRuntime) startupSweepProcessTableOrphans(p *tickPass) bool {
	if swept := sweepProcessTableOrphans(cr.sp, p.sessionBeads, p.inv, cr.sessionsBeadStore().Store, cr.cityPath, cr.stderr); swept > 0 {
		fmt.Fprintf(cr.stderr, "session reconciler: swept %d process-table orphan runtime(s)\n", swept) //nolint:errcheck
	}
	return false
}

// startupReapStaleSessionBeads reaps stale session beads from a previous run
// before building desired state, so desired state does not reference
// already-closed beads (#742).
func (cr *CityRuntime) startupReapStaleSessionBeads(p *tickPass) bool {
	if cr.reapStaleSessionBeads(p.seatWork) > 0 {
		p.sessionBeads = cr.loadSessionBeadSnapshot()
	}
	return false
}

func (cr *CityRuntime) startupBuildDesiredStateAndSync(p *tickPass) bool {
	p.result = cr.buildDesiredState(p.sessionBeads, p.trace)
	p.sessionBeads = cr.loadSessionBeadSnapshot()
	p.result = cr.refreshDesiredState(p.result, p.sessionBeads)
	p.sessionBeads = cr.syncBeadsAndUpdateIndex(p.seatWork, p.result.State, p.sessionBeads, nil)
	p.result = cr.refreshDesiredState(p.result, p.sessionBeads)
	return p.ctx.Err() != nil
}

func (cr *CityRuntime) startupBeadReconcile(p *tickPass) bool {
	if cr.sessionDrains != nil {
		cr.beadReconcileTick(p.ctx, p.seatWork, p.result, p.sessionBeads, p.trace, true)
	}
	return false
}

// rescanOrderDispatcherIfDue runs the periodic order rescan from the lane,
// over the pass's config snapshot. generation and cfg are one pair read under
// setMu (orderPassConfig), and a changed set is staged only if no reload has
// staged since, which bumps the generation; the caller (holding passMu)
// installs it.
func (cr *CityRuntime) rescanOrderDispatcherIfDue(cityRoot string, cfg *config.City, generation uint64, now time.Time) {
	if !cr.orderRescanEnabled || cr.tomlPath == "" || strings.TrimSpace(cityRoot) == "" {
		return
	}
	if !cr.orderRescanDue(now) {
		return
	}
	snapshot, err := cr.scanOrderSet(cityRoot, cfg, "gc patrol: order scan")
	if err != nil {
		cr.markOrderRescan(now)
		logDispatchError(cr.stderr, "%s: order rescan: %v", cr.logPrefix, err)
		return
	}
	if cr.orderSetUnchanged(snapshot.Signature, now) {
		return
	}
	next := buildOrderDispatcherFromOrderSet(cr.storageRoutes, cityRoot, cfg, snapshot.Orders, cr.rec, cr.stderr)
	summary, staged := cr.stageRescannedOrderDispatcher(generation, next, snapshot.Orders, snapshot.Signature, now)
	if !staged {
		// A reload published a newer order set mid-scan; this result is stale.
		return
	}
	if summary != "unchanged" {
		fmt.Fprintf(cr.stderr, "%s: orders reloaded: %s\n", cr.logPrefix, summary) //nolint:errcheck // best-effort stderr
	}
}

// replaceOrderDispatcher installs next as the active order dispatcher, carrying
// warm last-run data, active gate-backoff state, open-work suppression
// streaks, event floors and starts, and already-reported inapplicable orders from the outgoing dispatcher so a rebuild (reload or rescan) reuses
// them instead of cold-starting (#3201).
// Call after draining the outgoing dispatcher.
func (cr *CityRuntime) replaceOrderDispatcher(next orderDispatcher) {
	if prev, ok := cr.od.(*memoryOrderDispatcher); ok {
		if nextMem, ok := next.(*memoryOrderDispatcher); ok {
			nextMem.carryLastRunCacheFrom(prev)
			nextMem.carryGateBackoffFrom(prev, time.Now())
			nextMem.carryOpenWorkSuppressionFrom(prev)
			nextMem.carryEventFloorsFrom(prev)
			nextMem.carryInapplicableReportsFrom(prev)
		}
	}
	cr.od = next
}

// rescanOrderDispatcher is the reload-side rescan (a same-revision reload): it
// rescans the order set and, when it changed, stages a rebuilt dispatcher —
// bumping the order-set generation — and installs it if the orders lane is
// idle, so the swap is synchronous as before. A reload racing a busy pass
// leaves it for the next pass; the reload never waits on dispatch
// (orders_lane.go). The lane's periodic rescan is rescanOrderDispatcherIfDue.
func (cr *CityRuntime) rescanOrderDispatcher(ctx context.Context, cityRoot string, cfg *config.City, cmdName string, now time.Time) (bool, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	snapshot, err := cr.scanOrderSet(cityRoot, cfg, cmdName)
	if err != nil {
		return false, "", err
	}
	if cr.orderSetUnchanged(snapshot.Signature, now) {
		return false, "unchanged", nil
	}

	next := buildOrderDispatcherFromOrderSet(cr.storageRoutes, cityRoot, cfg, snapshot.Orders, cr.rec, cr.stderr)
	summary := cr.stageOrderDispatcher(next, snapshot.Orders, snapshot.Signature, now)
	cr.tryInstallPendingOrderDispatcher(ctx)
	if summary != "unchanged" {
		fmt.Fprintf(cr.stderr, "%s: orders reloaded: %s\n", cr.logPrefix, summary) //nolint:errcheck // best-effort stderr
	}
	return true, summary, nil
}

func orderSetChangeSummary(oldOrders, newOrders []orders.Order) string {
	oldByName := make(map[string]orders.Order, len(oldOrders))
	for _, a := range oldOrders {
		oldByName[a.ScopedName()] = a
	}
	newByName := make(map[string]orders.Order, len(newOrders))
	for _, a := range newOrders {
		newByName[a.ScopedName()] = a
	}

	var added, removed, changed []string
	for name, next := range newByName {
		prev, ok := oldByName[name]
		if !ok {
			added = append(added, name)
			continue
		}
		if orderSetSignature([]orders.Order{prev}) != orderSetSignature([]orders.Order{next}) {
			changed = append(changed, name)
		}
	}
	for name := range oldByName {
		if _, ok := newByName[name]; !ok {
			removed = append(removed, name)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)

	var parts []string
	if len(added) > 0 {
		parts = append(parts, "added "+strings.Join(added, ", "))
	}
	if len(removed) > 0 {
		parts = append(parts, "removed "+strings.Join(removed, ", "))
	}
	if len(changed) > 0 {
		parts = append(parts, "changed "+strings.Join(changed, ", "))
	}
	if len(parts) == 0 {
		return "unchanged"
	}
	return strings.Join(parts, "; ")
}

// runOrderTrackingSweepWatchdog closes stale open and in_progress
// order-tracking beads, at most once every orderTrackingSweepWatchdogInterval,
// and every stale not-closed one, a tracking bead parked by hand included, on
// its first pass and then once every
// orderTrackingSweepWatchdogNotClosedInterval, sooner after a not-closed pass
// that did not complete. The orders lane runs it with its pass's config
// snapshot.
func (cr *CityRuntime) runOrderTrackingSweepWatchdog(cfg *config.City, now time.Time) {
	if !cr.orderSweepWatchdogLast.IsZero() && now.Sub(cr.orderSweepWatchdogLast) < clock.Backstop(orderTrackingSweepWatchdogInterval) {
		return
	}
	cr.orderSweepWatchdogLast = now

	stores, _, closeOpened, storeErr := cr.orderTrackingSweepStores(cfg)
	defer closeOpened()
	if len(stores) == 0 {
		if storeErr != nil && cr.stderr != nil {
			fmt.Fprintf(cr.stderr, "%s: order tracking sweep watchdog: %v\n", cr.logPrefix, storeErr) //nolint:errcheck // best-effort stderr
		}
		return
	}
	// Sweep stale tracking beads for ALL orders (nil filter), not just
	// order-tracking-sweep's own. The old narrow scope only swept the sweep
	// order's tracking so that order could bootstrap and clean the rest — a
	// single-point-of-failure: when slow reconciler cycles keep order-tracking-
	// sweep from firing, every order's tracking jams and no order fires (#2168).
	// The staleAfter cutoff still protects in-flight dispatches regardless of
	// which order they belong to, so a direct all-orders sweep is safe and
	// recovers the jam without depending on any single order being scheduled.
	// Closed-history retention is intentionally left to the maintenance exec
	// order or the gc order sweep-tracking CLI; the watchdog only recovers
	// stale tracking beads that are not closed.
	//
	// Most passes read only the open and in_progress ones: every 30 s, a
	// not-closed read would have a native Dolt store decode the whole retained
	// closed history. A tracking bead parked by hand (blocked, deferred, ...)
	// is in neither status yet still holds its order's strict gate, so the
	// first pass, and then one pass every
	// orderTrackingSweepWatchdogNotClosedInterval, reads every not-closed
	// status, in every store the watchdog sweeps. Leaving the parked bead to
	// the other sweeps that read it would bring back the single point of
	// failure above. The on-demand sweep (gc order sweep-tracking) runs only
	// when the core order-tracking-sweep order fires, and a parked tracking
	// bead of that order's own holds its gate. The boot orphan sweep runs once
	// per start and reads only the city work store and the orders binding.
	//
	// The next not-closed read is therefore scheduled after this one runs, and
	// a pass that does not complete does not use up the interval: a parked
	// bead it never reached would hold its order for another whole interval,
	// and a store still failing its dolt cold start (#753) makes the first
	// pass the likeliest to miss one. A pass completes when every store
	// opened, every read and close succeeded, and it closed fewer beads than
	// the close budget: a pass that spends the budget stops before the beads,
	// and the stores, it has not reached. An incomplete pass is retried on the
	// next pass, and each further incomplete pass in a row doubles that wait
	// up to the interval, so a store that keeps failing does not make the
	// others decode their closed history on every pass.
	read := staleTrackingReadOpenInProgress
	if !now.Before(cr.orderSweepWatchdogNotClosedDue) {
		read = staleTrackingReadNotClosed
	}
	result, sweepErr := sweepStaleOrderTrackingAcrossStoresLimit(stores, nil, now, orderTrackingSweepWatchdogStaleAfter, nil, orderTrackingWatchdogMetadataInitiator, false, orderTrackingSweepCloseBudget, read)
	if read == staleTrackingReadNotClosed {
		complete := storeErr == nil && sweepErr == nil && result.trackingClosed < orderTrackingSweepCloseBudget
		cr.scheduleOrderSweepWatchdogNotClosed(now, complete)
	}
	if err := errors.Join(storeErr, sweepErr); err != nil {
		if cr.stderr != nil {
			fmt.Fprintf(cr.stderr, "%s: order tracking sweep watchdog: %v\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
		}
	}
	n := result.trackingClosed
	if n > 0 && cr.stderr != nil {
		fmt.Fprintf(cr.stderr, "%s: order tracking sweep watchdog closed %d stale tracking bead(s)\n", cr.logPrefix, n) //nolint:errcheck // best-effort stderr
	}
}

// scheduleOrderSweepWatchdogNotClosed sets when the stale watchdog next reads
// every not-closed tracking bead, after a not-closed pass at now. After a pass
// that completed it is orderTrackingSweepWatchdogNotClosedInterval away. After
// one that did not it is orderTrackingSweepWatchdogInterval away, the next
// pass, and each further incomplete pass in a row doubles that wait up to the
// interval.
func (cr *CityRuntime) scheduleOrderSweepWatchdogNotClosed(now time.Time, complete bool) {
	interval := clock.Backstop(orderTrackingSweepWatchdogNotClosedInterval)
	if complete {
		cr.orderSweepWatchdogNotClosedBackoff = 0
		cr.orderSweepWatchdogNotClosedDue = now.Add(interval)
		return
	}
	backoff := clock.Backstop(orderTrackingSweepWatchdogInterval)
	if cr.orderSweepWatchdogNotClosedBackoff > 0 {
		backoff = min(2*cr.orderSweepWatchdogNotClosedBackoff, interval)
	}
	cr.orderSweepWatchdogNotClosedBackoff = backoff
	cr.orderSweepWatchdogNotClosedDue = now.Add(backoff)
}

// bulkDeleteMaxAge returns the maximum backup age allowed for bulk bead
// deletions. Configurable via GC_BACKUP_MAX_AGE_FOR_BULK_DELETE (integer
// seconds); defaults to 86400 s (24 h).
func bulkDeleteMaxAge(_ *config.City) time.Duration {
	if s := os.Getenv("GC_BACKUP_MAX_AGE_FOR_BULK_DELETE"); s != "" {
		var secs int
		if _, err := fmt.Sscanf(s, "%d", &secs); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return 24 * time.Hour
}

// runOrderTrackingRetentionWatchdog deletes closed order-tracking beads that
// are past their TTL (defaulting to 7d) and beyond the retain-10 floor, at
// most once every orderTrackingRetentionWatchdogInterval. It deletes at most
// orderTrackingRetentionWatchdogDeleteBudget beads per invocation. The orders
// lane runs it with its pass's config snapshot.
func (cr *CityRuntime) runOrderTrackingRetentionWatchdog(cfg *config.City, now time.Time) {
	if !cr.orderTrackingRetentionWatchdogLast.IsZero() &&
		now.Sub(cr.orderTrackingRetentionWatchdogLast) < orderTrackingRetentionWatchdogInterval {
		return
	}
	cr.orderTrackingRetentionWatchdogLast = now

	// The cityPath guard is a test affordance: real controllers always set it,
	// so the backup-age check below always runs in production.
	if cr.cityPath != "" {
		if safe, reason := doctor.BulkDeleteSafe(cr.cityPath, cfg, bulkDeleteMaxAge(cfg), now); !safe {
			if cr.stderr != nil {
				fmt.Fprintf(cr.stderr, "%s: order-tracking retention watchdog: skipping bulk delete — %s\n", cr.logPrefix, reason) //nolint:errcheck // best-effort stderr
			}
			return
		}
	}

	stores, _, closeOpened, storeErr := cr.orderTrackingSweepStores(cfg)
	defer closeOpened()
	if len(stores) == 0 {
		if storeErr != nil && cr.stderr != nil {
			fmt.Fprintf(cr.stderr, "%s: order-tracking retention watchdog: %v\n", cr.logPrefix, storeErr) //nolint:errcheck // best-effort stderr
		}
		return
	}

	policy := orderTrackingRetentionPolicyForConfig(cfg)
	deleted, sweepErr := sweepClosedOrderTrackingRetentionAcrossStoresBounded(
		stores, now, policy, nil, orderTrackingRetentionWatchdogDeleteBudget)
	if err := errors.Join(storeErr, sweepErr); err != nil && cr.stderr != nil {
		fmt.Fprintf(cr.stderr, "%s: order-tracking retention watchdog: %v\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
	}
	if deleted > 0 && cr.stderr != nil {
		fmt.Fprintf(cr.stderr, "%s: order-tracking retention watchdog: pruned %d closed bead(s)\n", cr.logPrefix, deleted) //nolint:errcheck // best-effort stderr
	}
}

const (
	// orderTrackingRetentionStartupWarnThreshold is the minimum number of closed
	// order-tracking beads a city holds that triggers a startup advisory.
	// The watchdog prunes automatically; this warning surfaces cities that have
	// accumulated a visible backlog before the first watchdog cycle completes.
	orderTrackingRetentionStartupWarnThreshold = 100
	// orderTrackingRetentionStartupListLimit caps the startup List query so the
	// advisory does not scan unbounded closed-bead history on large stores.
	orderTrackingRetentionStartupListLimit = 1001
)

// warnIfClosedOrderTrackingBacklogLarge writes one advisory line to stderr when
// the city's stores together hold more than
// orderTrackingRetentionStartupWarnThreshold closed order-tracking beads. It is
// best-effort: a nil store or a List error is skipped so startup is never
// blocked.
//
// The count is the total across the stores, not a per-store test, because the
// backlog is one city's. A split city holds its pre-cutover half in the work
// ledger and everything since in the binding; testing each half separately
// stays silent on a city with twice the backlog the threshold is set at.
func warnIfClosedOrderTrackingBacklogLarge(stores []beads.Store, stderr io.Writer) {
	total := 0
	truncated := false
	for _, store := range stores {
		if store == nil {
			continue
		}
		closed, err := beads.HandlesFor(store).Live.List(beads.ListQuery{
			Status:   "closed",
			Label:    labelOrderTracking,
			TierMode: beads.TierBoth,
			Limit:    orderTrackingRetentionStartupListLimit,
		})
		if err != nil {
			continue
		}
		total += len(closed)
		if len(closed) >= orderTrackingRetentionStartupListLimit {
			truncated = true
		}
	}
	if total <= orderTrackingRetentionStartupWarnThreshold {
		return
	}
	countStr := fmt.Sprintf("%d", total)
	if truncated {
		countStr = "≥" + countStr
	}
	fmt.Fprintf(stderr, "gc start: %s closed order-tracking beads detected — retention watchdog will prune automatically (7d TTL default; configure: [beads.policies.order_tracking].delete_after_close). For immediate cleanup: gc order sweep-tracking\n", countStr) //nolint:errcheck // best-effort stderr
}

// runNudgeMailSweepWatchdog closes stale nudge and mail beads, at most once
// every nudgeMailSweepWatchdogInterval. The orders lane runs it with its pass's
// config snapshot, so it resolves stores from cfg rather than through the
// cr.cfg accessors.
func (cr *CityRuntime) runNudgeMailSweepWatchdog(cfg *config.City, now time.Time) {
	if !cr.nudgeMailSweepWatchdogLast.IsZero() && now.Sub(cr.nudgeMailSweepWatchdogLast) < nudgeMailSweepWatchdogInterval {
		return
	}
	cr.nudgeMailSweepWatchdogLast = now

	// The nudge phase routes through the typed nudges store; the mail phase
	// through the typed messaging store. Both are the city store on a city
	// that relocates neither.
	stores := cr.cityStores()
	nudgeStore, mailStore := stores.Nudges(), stores.Mail()
	if nudgeStore.Store == nil || mailStore.Store == nil {
		return
	}
	// Run the nudge queue's maintenance first: it pays the shadow debts other
	// payers left (a crash, a failing store), so a legacy-dispatcher city
	// converges with only the controller running. The supervisor dispatcher
	// runs the same maintenance every pass.
	if _, err := openNudgeQueue(cr.cityPath, nudgeStore).Queue.Maintain(context.Background(), now); err != nil && cr.stderr != nil {
		fmt.Fprintf(cr.stderr, "%s: nudge-mail-sweep watchdog: nudge queue maintenance: %v\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
	}
	// Load nudge state to protect live nudge IDs. A missing state file is not an
	// error (LoadState returns empty state), so any error here is a real
	// read/parse failure: fail closed and skip this sweep rather than sweeping
	// without live-ID protection, which could close beads for in-flight nudges.
	nudgeState, stateErr := nudgequeue.LoadState(cr.cityPath)
	if stateErr != nil {
		if cr.stderr != nil {
			fmt.Fprintf(cr.stderr, "%s: nudge-mail-sweep watchdog: load nudge state: %v\n", cr.logPrefix, stateErr) //nolint:errcheck // best-effort stderr
		}
		return
	}
	statePtr := &nudgeState

	mailTTL := nudgeMailSweepMailTTLForConfig(cfg, cr.stderr)
	unreadMailTTL := nudgeMailSweepUnreadMailTTLForConfig(cfg, cr.stderr)
	result, sweepErr := sweepStaleNudgeMail(nudgeStore, mailStore, statePtr, now, nudgeMailSweepDefaultNudgeTTL, mailTTL, unreadMailTTL, nudgeMailSweepWatchdogCloseBudget)
	if sweepErr != nil && cr.stderr != nil {
		fmt.Fprintf(cr.stderr, "%s: nudge-mail-sweep watchdog: %v\n", cr.logPrefix, sweepErr) //nolint:errcheck // best-effort stderr
	}
	total := result.NudgeClosed + result.MailClosed
	if total > 0 && cr.stderr != nil {
		fmt.Fprintf(cr.stderr, "%s: nudge-mail-sweep watchdog closed %d nudge bead(s), %d mail bead(s)\n", cr.logPrefix, result.NudgeClosed, result.MailClosed) //nolint:errcheck // best-effort stderr
	}
}

func (cr *CityRuntime) orderTrackingSweepStores(cfg *config.City) ([]beads.Store, []orderTrackingSweepTarget, func(), error) { //nolint:unparam // targets slice returned for callers that need sweep scope metadata; current call sites discard it
	targets := withoutRelicFreeRigSweepTargets(cr.storageRoutes, orderTrackingSweepTargetsForConfig(cr.cityPath, cfg))
	rigStores := cr.rigBeadStores()
	var freshlyOpened []beads.Store
	stores, err := orderTrackingSweepStoresFromTargets(targets, func(sweepTarget orderTrackingSweepTarget) (beads.Store, error) {
		var store beads.Store
		switch sweepTarget.target.ScopeKind {
		case "city":
			store = cr.cityBeadStore()
		case "rig":
			store = rigStores[sweepTarget.target.RigName]
		}
		if store == nil {
			fresh, openErr := newCityRuntimeOpenSweepStore(sweepTarget.target.ScopeRoot, cr.cityPath)
			if openErr == nil {
				freshlyOpened = append(freshlyOpened, fresh)
			}
			return fresh, openErr
		}
		return store, nil
	})
	// The tracking beads this controller writes are born in the orders binding,
	// so both watchdogs — stale-close and closed-retention — have to sweep it.
	// Without it a split city's open tracking beads are never recovered and its
	// closed ones are never pruned: the stale-close jam (#2168) comes back with
	// no watchdog able to see it. The binding comes from the routes this process
	// opened at boot, never a second resolution, so nothing here is closed by
	// closeOpened — the runtime owns that handle for its whole life.
	stores = appendOrdersSweepStore(stores, cr.relocatedOrdersStore(cfg))
	closeOpened := func() {
		for _, s := range freshlyOpened {
			_ = closeBeadStoreHandle(s) //nolint:errcheck // best-effort
		}
	}
	return stores, targets, closeOpened, err
}

func (cr *CityRuntime) handleReloadRequest(req *reloadRequest) {
	if req == nil {
		return
	}
	req.started = time.Now()
	var stale *reloadRequest
	cr.reloadMu.Lock()
	if existing := cr.activeReload; existing != nil {
		if reloadActiveTTL > 0 && !existing.started.IsZero() &&
			time.Since(existing.started) >= reloadActiveTTL {
			stale = existing
			cr.activeReload = nil
		} else {
			cr.reloadMu.Unlock()
			req.acceptedCh <- reloadControlReply{
				Outcome: reloadOutcomeBusy,
				Message: "Reload request could not be accepted because another reload is already in progress.",
			}
			return
		}
	}
	cr.activeReload = req
	if cr.configDirty == nil {
		cr.configDirty = &atomic.Bool{}
	}
	cr.configDirty.Store(true)
	cr.reloadMu.Unlock()
	if stale != nil {
		cr.sendReloadReply(stale.doneCh, reloadControlReply{
			Outcome: reloadOutcomeTimeout,
			Error: fmt.Sprintf(
				"Previous reload exceeded the %s active-reload TTL without completing; controller force-cleared the stuck reload slot.",
				reloadActiveTTL,
			),
		})
	}
	cr.wakeOf().WakeMaintenance()
	req.acceptedCh <- reloadControlReply{
		Outcome: reloadOutcomeAccepted,
		Message: "Reload requested.",
	}
}

// clearActiveReloadIf clears cr.activeReload only when it still points
// to req. Used by the reconciler tick when it finishes (or panics
// through) a reload it was handling: if handleReloadRequest already
// force-cleared the slot via the activeReload TTL and accepted a newer
// request, this tick must not stomp on the newer request's pointer.
func (cr *CityRuntime) clearActiveReloadIf(req *reloadRequest) bool {
	if req == nil {
		return false
	}
	cr.reloadMu.Lock()
	defer cr.reloadMu.Unlock()
	if cr.activeReload != req {
		return false
	}
	cr.activeReload = nil
	return true
}

func (cr *CityRuntime) failActiveReload(message string) {
	cr.reloadMu.Lock()
	req := cr.activeReload
	cr.activeReload = nil
	cr.reloadMu.Unlock()
	if req == nil {
		return
	}
	cr.sendReloadReply(req.doneCh, reloadControlReply{
		Outcome: reloadOutcomeFailed,
		Error:   message,
	})
}

func (cr *CityRuntime) sendReloadReply(ch chan<- reloadControlReply, reply reloadControlReply) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(cr.stderr, "%s: reload reply panicked: %v (type=%T)\n%s\n", //nolint:errcheck // best-effort stderr
				cr.logPrefix, r, r, debug.Stack())
		}
	}()
	select {
	case ch <- reply:
	default:
	}
}

// reloadConfig attempts to reload city.toml and update all internal
// components. On error, the old config is kept.
func (cr *CityRuntime) reloadConfig(
	ctx context.Context,
	lastProviderName *string,
	cityRoot string,
) {
	cr.reloadConfigTraced(ctx, lastProviderName, cityRoot, nil, reloadSourceWatch)
}

// errConfigTransactionInProgress reports a reload deferred because an API
// config transaction (pack import add/remove, rig provisioning) is mid-write.
var errConfigTransactionInProgress = errors.New("config mutation in progress; reload retry scheduled")

// loadReloadCandidate reads one candidate config generation. With a
// controller state it reads only while no config transaction is in flight, so
// a multi-file write is never observed half-done; it does not wait, so a slow
// import cannot stall the reconciler at the read. A candidate read before a
// transaction began still waits for it at publication (updateFromRuntime takes
// the publication lock the transaction holds). That stall is accepted: it ends
// with the transaction, and publication then rejects the candidate if the
// transaction's generation superseded it.
func (cr *CityRuntime) loadReloadCandidate(configName, cityRoot string) (*reloadResult, error) {
	if cr.cs == nil {
		return tryReloadConfig(cr.tomlPath, configName, cityRoot)
	}
	var result *reloadResult
	var err error
	if !cr.cs.tryWithConfigTransactionIdle(func() {
		result, err = tryReloadConfig(cr.tomlPath, configName, cityRoot)
	}) {
		return nil, errConfigTransactionInProgress
	}
	return result, err
}

// markConfigReloadPending leaves a config reload pending for the next tick.
func (cr *CityRuntime) markConfigReloadPending() {
	cr.reloadMu.Lock()
	if cr.configDirty == nil {
		cr.configDirty = &atomic.Bool{}
	}
	cr.configDirty.Store(true)
	cr.reloadMu.Unlock()
}

func (cr *CityRuntime) applyStartupConfigReload(
	ctx context.Context,
	dirty *atomic.Bool,
	lastProviderName *string,
	cityRoot string,
) {
	if cr.tomlPath == "" || cityRoot == "" || cr.configRev == "" || lastProviderName == nil || ctx.Err() != nil {
		return
	}
	// Marked in progress before the flag is cleared, as the tick's reload is.
	fresh := cr.freshness()
	fresh.beginChange()
	var reply reloadControlReply
	defer func() { fresh.endReload(reply.Outcome) }()
	if dirty != nil {
		dirty.Swap(false)
	}
	reply = cr.reloadConfigTraced(ctx, lastProviderName, cityRoot, nil, reloadSourceWatch)
	if reply.Outcome == reloadOutcomeFailed && dirty != nil {
		dirty.Store(true)
	}
}

func (cr *CityRuntime) reloadConfigTraced(
	ctx context.Context,
	lastProviderName *string,
	cityRoot string,
	trace *sessionReconcilerTraceCycle,
	source reloadSource,
) (reply reloadControlReply) {
	// Whichever path returns it, a reply names the rigs the city's bead
	// lifecycle has left unserved.
	defer func() { reply.UnservedRigs = unservedRigReplies(cr.unservedRigs) }()
	var warnings []string
	appendWarning := func(message string) {
		warnings = append(warnings, message)
		fmt.Fprintf(cr.stderr, "%s: warning: %s\n", cr.logPrefix, message) //nolint:errcheck // best-effort stderr
	}

	configName := cr.configName
	if configName == "" {
		configName = cr.cityName
	}
	result, err := cr.loadReloadCandidate(configName, cityRoot)
	if err != nil {
		if errors.Is(err, errConfigTransactionInProgress) {
			// Keep the reload pending without poking: the transaction pokes when
			// it publishes, and an immediate retry would only hit the same held
			// fence and spin reconciliation ticks.
			cr.markConfigReloadPending()
		}
		if result != nil {
			for _, warning := range result.Warnings {
				appendWarning(warning)
			}
		} else {
			for _, warning := range reloadWarningsFromError(err) {
				appendWarning(warning)
			}
		}
		fmt.Fprintf(cr.stderr, "%s: config reload: %v (keeping old config)\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
		telemetry.RecordConfigReload(ctx, "", string(source), string(reloadOutcomeFailed), len(warnings), err)
		if trace != nil {
			trace.RecordConfigReload("", "", TraceOutcomeFailed, source, nil, nil, false, warnings, err)
		}
		return reloadControlReply{
			Outcome:  reloadOutcomeFailed,
			Error:    err.Error(),
			Warnings: warnings,
		}
	}
	for _, warning := range result.Warnings {
		appendWarning(warning)
	}
	oldRevision := cr.configRev
	// rejectSuperseded keeps the current runtime generation when the
	// controller state rejects this candidate because a newer config (an API
	// mutation or an on-disk edit) won while it was being prepared. The retry
	// stays pending so the loop converges on the winner.
	rejectSuperseded := func(phase string) reloadControlReply {
		cr.requestConfigReloadRetry()
		err := fmt.Errorf("config reload revision %s was superseded %s; retry scheduled", shortRev(result.Revision), phase)
		fmt.Fprintf(cr.stderr, "%s: %v (keeping current runtime config)\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
		telemetry.RecordConfigReload(ctx, result.Revision, string(source), string(reloadOutcomeFailed), len(warnings), err)
		if trace != nil {
			trace.RecordConfigReload(oldRevision, result.Revision, TraceOutcomeFailed, source, nil, nil, false, warnings, err)
		}
		return reloadControlReply{
			Outcome:  reloadOutcomeFailed,
			Error:    err.Error(),
			Revision: result.Revision,
			Warnings: warnings,
		}
	}
	if cr.configRev != "" && result.Revision == cr.configRev {
		cr.retryUnservedRigs(source, cityRoot, appendWarning)
		ordersChanged, orderSummary, orderErr := cr.rescanOrderDispatcher(ctx, cityRoot, result.Cfg, "gc reload: order scan", time.Now())
		if orderErr != nil {
			err := fmt.Errorf("order reload: %w", orderErr)
			fmt.Fprintf(cr.stderr, "%s: %v (keeping old orders)\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
			telemetry.RecordConfigReload(ctx, result.Revision, string(source), string(reloadOutcomeFailed), len(warnings), err)
			if trace != nil {
				trace.RecordConfigReload(cr.configRev, result.Revision, TraceOutcomeFailed, source, nil, nil, false, warnings, err)
			}
			return reloadControlReply{
				Outcome:  reloadOutcomeFailed,
				Error:    err.Error(),
				Revision: result.Revision,
				Warnings: warnings,
			}
		}
		if cr.cs != nil && cr.cs.storeMetadataChanged(result.Cfg) {
			// Rig metadata may be adopted live; the city's store binding may
			// not, since rebinding the city store is restart-only.
			if cityUsesBdStoreContract(cityRoot) {
				if storeErr := checkReloadCityStore(cityRoot, cr.bootCityStore); storeErr != nil {
					err := fmt.Errorf("config reload: %w", storeErr)
					fmt.Fprintf(cr.stderr, "%s: %v (keeping old config)\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
					telemetry.RecordConfigReload(ctx, result.Revision, string(source), string(reloadOutcomeFailed), len(warnings), err)
					if trace != nil {
						trace.RecordConfigReload(cr.configRev, result.Revision, TraceOutcomeFailed, source, nil, nil, false, warnings, err)
					}
					return reloadControlReply{
						Outcome:  reloadOutcomeFailed,
						Error:    err.Error(),
						Revision: result.Revision,
						Warnings: warnings,
					}
				}
			}
			if !cr.cs.updateFromRuntime(result.Cfg, cr.sp, result.Revision) {
				return rejectSuperseded("during same-revision metadata publication")
			}
			// The publication reopened every store handle, and each
			// convergence scope holds the handle it was built on. The
			// retry above lands here when serving a rig again wrote the
			// rig's metadata.json, as the first init of its store does.
			cr.rebuildConvergenceHandler()
			message := fmt.Sprintf("Config reloaded: bead store metadata changed (rev %s)", shortRev(result.Revision))
			if ordersChanged {
				message = fmt.Sprintf("Config reloaded: bead store metadata changed; orders reloaded: %s (rev %s)", orderSummary, shortRev(result.Revision))
			}
			fmt.Fprintln(cr.stdout, message) //nolint:errcheck // best-effort stdout
			if trace != nil {
				trace.RecordConfigReload(cr.configRev, result.Revision, TraceOutcomeApplied, source, nil, nil, false, warnings, nil)
			}
			telemetry.RecordConfigReload(ctx, result.Revision, string(source), string(reloadOutcomeApplied), len(warnings), nil)
			return reloadControlReply{
				Outcome:  reloadOutcomeApplied,
				Message:  message,
				Revision: result.Revision,
				Warnings: warnings,
			}
		}
		if ordersChanged {
			message := fmt.Sprintf("Orders reloaded: %s (config rev %s)", orderSummary, shortRev(result.Revision))
			fmt.Fprintln(cr.stdout, message) //nolint:errcheck // best-effort stdout
			if trace != nil {
				trace.RecordConfigReload(cr.configRev, result.Revision, TraceOutcomeApplied, source, nil, nil, false, warnings, nil)
			}
			telemetry.RecordConfigReload(ctx, result.Revision, string(source), string(reloadOutcomeApplied), len(warnings), nil)
			return reloadControlReply{
				Outcome:  reloadOutcomeApplied,
				Message:  message,
				Revision: result.Revision,
				Warnings: warnings,
			}
		}
		if trace != nil {
			trace.RecordConfigReload(cr.configRev, result.Revision, TraceOutcomeNoChange, source, nil, nil, false, warnings, nil)
		}
		telemetry.RecordConfigReload(ctx, result.Revision, string(source), string(reloadOutcomeNoChange), len(warnings), nil)
		return reloadControlReply{
			Outcome:  reloadOutcomeNoChange,
			Message:  "No config changes detected.",
			Revision: result.Revision,
			Warnings: warnings,
		}
	}

	oldAgentCount := len(cr.cfg.Agents)
	oldRigCount := len(cr.cfg.Rigs)
	nextCfg := result.Cfg
	applyRuntimeCityIdentity(nextCfg, cr.cityName)

	// session_reconciler is boot-latched, but unlike [storage] the rest of the
	// config is coherent without a restart, so a changed value only warns.
	if warning := cr.reconcilerDrift.observe(nextCfg); warning != "" {
		appendWarning(warning)
	}

	// [storage] is decided once, at boot, and the engine it selected is open for
	// the life of the process (storage_boot.go). Applying a config that names a
	// different arrangement would leave every class resolver pointing at a
	// binding this process never opened, so the whole reload is refused here —
	// before a provider is rebuilt or a bead lifecycle is started — and the
	// booted configuration stays in force until an operator restarts the city.
	if config.StorageReloadRequiresRestart(cr.cfg, nextCfg) {
		err := fmt.Errorf("config reload: [storage] changed, and live storage handles cannot be swapped; restart this city to apply it (keeping old config)")
		fmt.Fprintf(cr.stderr, "%s: %v\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
		telemetry.RecordConfigReload(ctx, result.Revision, string(source), string(reloadOutcomeFailed), len(warnings), err)
		if trace != nil {
			trace.RecordConfigReload(oldRevision, result.Revision, TraceOutcomeFailed, source, nil, nil, false, warnings, err)
		}
		return reloadControlReply{
			Outcome:  reloadOutcomeFailed,
			Error:    err.Error(),
			Revision: result.Revision,
			Warnings: warnings,
		}
	}
	// Nor is a reload that gives a split city a reserved HQ or rig prefix
	// (R10): the booted binding mints in that namespace, so the new ids would
	// collide with it. Refused whole, like a changed [storage].
	if refusal := config.ReservedPrefixSplitRefusal(nextCfg); refusal != nil {
		err := fmt.Errorf("config reload: %w (keeping old config; until city.toml is fixed, every gc CLI and hook process reading it refuses this city's coordination classes)", refusal)
		fmt.Fprintf(cr.stderr, "%s: %v\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
		telemetry.RecordConfigReload(ctx, result.Revision, string(source), string(reloadOutcomeFailed), len(warnings), err)
		if trace != nil {
			trace.RecordConfigReload(oldRevision, result.Revision, TraceOutcomeFailed, source, nil, nil, false, warnings, err)
		}
		return reloadControlReply{
			Outcome:  reloadOutcomeFailed,
			Error:    err.Error(),
			Revision: result.Revision,
			Warnings: warnings,
		}
	}
	nextSp := cr.sp
	nextDops := cr.dops
	providerChanged := false
	providerSwapSummary := ""

	// Detect session provider change. A pack-declared runtime binds its
	// command into the provider at construction time, so a changed (or
	// added/removed) declaration behind an unchanged selection name also
	// requires a rebuild — otherwise session ops keep forking the old
	// executable until a controller restart. So does a flip in whether the
	// city needs the ACP auto composition.
	newProviderName := nextCfg.Session.Provider
	pendingProviderName := *lastProviderName
	if v := os.Getenv("GC_SESSION"); v != "" {
		newProviderName = v
	}
	if newProviderName == "" {
		newProviderName = sessionProviderRuntimeDefault
	}
	compositionChanged := sessionTransportCompositionChanged(cr.cfg, nextCfg, newProviderName)
	if sessionProviderRebuildNeeded(cr.cfg, nextCfg, *lastProviderName, newProviderName) || compositionChanged {
		// Build through the transport resolver, not the bare registry, so a city
		// that routes some sessions to ACP keeps its auto composition. Legs the
		// swap leaves unchanged carry over, so their runtimes stay reachable
		// (CONTRACT v5.7 P7).
		carried := carriedSessionLegs(sessionProviderLegs(cr.sp), cr.cfg, nextCfg, *lastProviderName, newProviderName)
		newSp, spErr := resolveSessionTransportProvider(sessionProviderContextForCity(nextCfg, cr.cityPath, newProviderName), cr.loadSessionBeadSnapshot(), carried)
		if spErr != nil {
			appendWarning(fmt.Sprintf("new session provider %q: %v (keeping old provider)", newProviderName, spErr))
		} else {
			providerChanged = true
			nextSp = newSp
			nextDops = newDrainOps(nextSp)
			pendingProviderName = newProviderName
		}
	}

	if err := config.ValidateRigs(nextCfg.Rigs, config.EffectiveHQPrefix(nextCfg)); err != nil {
		appendWarning(fmt.Sprintf("config reload: %v", err))
	}
	for _, w := range config.ReservedPrefixWarnings(nextCfg.Rigs, config.EffectiveHQPrefix(nextCfg)) {
		appendWarning(fmt.Sprintf("config reload: %s", w))
	}
	resolveRigPaths(cityRoot, nextCfg.Rigs)
	// A rig left unserved is reported and the config is still applied.
	lifecycleErr := cr.runReloadBeadsLifecycle(cityRoot, nextCfg, appendWarning)
	// The lifecycle migrates only a database it is bootstrapping. Every other
	// one whose schema differs from the linked beads library's goes back to
	// the operator in the reply, with the command that migrates it, whether
	// or not the lifecycle succeeded.
	for _, notice := range bdSchemaNoticesFor(cityRoot, nextCfg) {
		appendWarning(notice)
	}
	if lifecycleErr != nil {
		err := fmt.Errorf("config reload: %w", lifecycleErr)
		fmt.Fprintf(cr.stderr, "%s: %v (keeping old config)\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
		telemetry.RecordConfigReload(ctx, "", string(source), string(reloadOutcomeFailed), len(warnings), err)
		if trace != nil {
			trace.RecordConfigReload(oldRevision, result.Revision, TraceOutcomeFailed, source, nil, nil, false, warnings, err)
		}
		return reloadControlReply{
			Outcome:  reloadOutcomeFailed,
			Error:    err.Error(),
			Warnings: warnings,
		}
	}
	if len(nextCfg.FormulaLayers.City) > 0 {
		if err := ResolveFormulas(cityRoot, nextCfg.FormulaLayers.City); err != nil {
			appendWarning(fmt.Sprintf("config reload: city formulas: %v", err))
		}
	}
	for _, r := range nextCfg.Rigs {
		layers, ok := nextCfg.FormulaLayers.Rigs[r.Name]
		if !ok || len(layers) == 0 {
			layers = nextCfg.FormulaLayers.City
		}
		if len(layers) > 0 {
			if err := ResolveFormulas(r.Path, layers); err != nil {
				appendWarning(fmt.Sprintf("config reload: rig %q formulas: %v", r.Name, err))
			}
		}
	}

	// Prune legacy top-level scripts/ symlinks from older runtime shims.
	pruneLegacyConfiguredScripts(cityRoot, nextCfg, func(scope string, err error) {
		appendWarning(fmt.Sprintf("config reload: pruning legacy %s scripts: %v", scope, err))
	})

	// A provider swap stops the runtimes the new provider cannot reach, which
	// cannot be undone: refuse a candidate that is already stale before doing it.
	if providerChanged && cr.cs != nil && !cr.cs.runtimeUpdateWouldBeAccepted(nextCfg, result.Revision) {
		return rejectSuperseded("before provider effects")
	}

	if cr.cs == nil {
		// Refresh standalone city store for auto-suspend.
		// Also recovers from nil → non-nil when bd becomes available after startup.
		// The store is opened before the swap so readers never wait on an open,
		// and so a provider swap can read the session beads from a store that
		// failed to open at boot. The rig stores follow the new config, so they
		// are rebuilt only once it is published (below).
		cityStore := cr.standaloneCityStore
		if s, err := reloadOpenCityStore(cityRoot); err != nil {
			if cityStore != nil {
				appendWarning(fmt.Sprintf("city bead store reload: %v", err))
			}
		} else {
			cityStore = s
		}
		cr.setStandaloneStores(cityStore, cr.standaloneRigStores)
	}

	if providerChanged {
		swapFailed := func(err error) reloadControlReply {
			err = fmt.Errorf("config reload: %w", err)
			fmt.Fprintf(cr.stderr, "%s: %v (keeping old config)\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
			telemetry.RecordConfigReload(ctx, "", string(source), string(reloadOutcomeFailed), len(warnings), err)
			if trace != nil {
				trace.RecordConfigReload(oldRevision, result.Revision, TraceOutcomeFailed, source, nil, nil, false, warnings, err)
			}
			return reloadControlReply{Outcome: reloadOutcomeFailed, Error: err.Error(), Warnings: warnings}
		}
		resume, err := cr.beforeProviderSwap(ctx, nextCfg, nextSp)
		defer resume() // after the swap publishes, or the reload aborts
		if err != nil {
			return swapFailed(fmt.Errorf("provider swap: %w", err))
		}
		// Seed the new provider's routes from the session beads as they stand
		// after the wait, so every listed name has a known route (CONTRACT P7).
		// A city with no session store has nothing to seed; its default routes
		// stay unknown, so a listed name on them aborts below with its own
		// reason.
		snapshot, unreadable := cr.loadSessionBeadSnapshotWithPartial()
		if unreadable {
			return swapFailed(errors.New("session beads unreadable during provider swap"))
		}
		seedACPRoutesFromSnapshot(nextSp, snapshot, cr.cityName, nextCfg)
		listings, lErr := listSessionLegs(cr.sp)
		if lErr != nil {
			if runtime.IsPartialListError(lErr) {
				return swapFailed(fmt.Errorf("listing sessions partially failed during provider swap: %w", lErr))
			}
			return swapFailed(fmt.Errorf("listing sessions failed during provider swap: %w", lErr))
		}
		stops, rErr := providerSwapStops(listings, nextSp)
		if rErr != nil && snapshot == nil {
			return swapFailed(fmt.Errorf("provider swap: no session bead store to seed the new provider's routes from: %w", rErr))
		}
		if rErr != nil {
			return swapFailed(fmt.Errorf("provider swap: %w", rErr))
		}
		providerSwapSummary = providerSwapSummaryFor(cr.cfg, nextCfg, *lastProviderName, pendingProviderName, compositionChanged)
		// Stop only what the new provider cannot reach, and write no row
		// (CONTRACT P7, F2): the next pass reads those rows' runtimes gone and
		// restarts or frees them as after any other death. A failed stop
		// aborts before publication, while the old provider still reaches it.
		if len(stops) > 0 {
			fmt.Fprintf(cr.stdout, "Provider changed (%s), stopping %d agent(s) the new provider cannot reach...\n", //nolint:errcheck
				providerSwapSummary, len(stops))
			if err := stopProviderSwapRuntimes(stops, cr.cfg, cr.sessionsBeadStore().Store, cr.rec, cr.stdout, cr.stderr); err != nil {
				return swapFailed(fmt.Errorf("provider swap: %w", err))
			}
		}
	}

	// Publish to the controller state first and to the loop only if it
	// accepts, so the tick loop never runs a config the API rejected. On
	// rejection nothing below runs: the order dispatcher is neither staged
	// nor installed, so the lane keeps the controller's generation.
	// Scope the provider's process-table scan before the provider is
	// published; the refresh reads the outgoing config, so it runs first.
	cr.refreshProcessTableScan(nextSp, cr.cfg, nextCfg)
	if !cr.publishRuntimeConfig(nextCfg, nextSp, nextDops, result.Revision) {
		return rejectSuperseded("during runtime publication")
	}
	if providerChanged {
		cr.rec.Record(events.Event{
			Type:    events.ProviderSwapped,
			Actor:   "gc",
			Message: providerSwapSummary,
		})
		fmt.Fprintf(cr.stdout, "Session provider swapped to %s.\n", displayProviderName(pendingProviderName)) //nolint:errcheck
		*lastProviderName = pendingProviderName
	}

	cr.poolSessions = computePoolSessions(nextCfg, cr.cityName, cr.cityPath, nextSp)
	cr.publishPoolDeathHandlers(computePoolDeathHandlers(nextCfg, cr.cityName, cityRoot, nextSp, cr.stderr))
	cr.suspendedNames = computeSuspendedNames(nextCfg, cr.cityName, cr.cityPath)

	// Rebuild crash tracker if config values changed, otherwise clear all
	// crash history so that a fixed config automatically unquarantines agents.
	newMaxR := nextCfg.Daemon.MaxRestartsOrDefault()
	newWindow := nextCfg.Daemon.RestartWindowDuration()
	switch {
	case newMaxR <= 0:
		cr.ct = nil
	case cr.ct == nil:
		cr.ct = newCrashTracker(newMaxR, newWindow)
	default:
		oldMaxR, oldWindow := cr.ct.limits()
		if newMaxR != oldMaxR || newWindow != oldWindow {
			cr.ct = newCrashTracker(newMaxR, newWindow)
		} else {
			cr.ct.clearAll()
		}
	}
	if cr.cs != nil {
		cr.cs.mu.Lock()
		cr.cs.ct = cr.ct
		cr.cs.mu.Unlock()
	}

	cr.it = buildIdleTracker(nextCfg, cr.cityName, cr.cityPath, nextSp)
	cr.mat = buildMaxSessionAgeTracker(nextCfg, cr.cityName, nextSp)
	cr.adt = buildAssignedWorkDeferTracker(nextCfg, cr.cityName, nextSp)

	cr.wg = carryWispGCState(cr.wg, newWispGCForCity(nextCfg, cr.cityName))

	// The new config was published above (publishRuntimeConfig), BEFORE
	// this stage. The stage bumps the order-set generation under the lane's
	// setMu, and each lane pass reads the generation and the config as one
	// pair under that lock (orderPassConfig): a pair read before the stage is
	// discarded when its rescan tries to stage, and one read after holds this
	// config. Staging first would let a pass read the bumped generation with
	// the old config and stage a stale dispatcher (orders_lane.go). A
	// superseded reload returns before publication, so it never stages.
	//
	// Stage the rebuilt dispatcher, then install it if the orders lane is
	// idle. Install drains the outgoing dispatcher first so in-flight
	// dispatchOne goroutines persist their tracking-bead outcomes against
	// the store they were scheduled against; it runs under the lane's pass
	// lock, so no concurrent dispatch can create a new in-flight signal on
	// that dispatcher while drain observes it. The drain is capped at
	// reloadOrderDrainTimeout and derives from ctx (the tick ctx), so a
	// wedged exec order cannot stall the tick loop and a shutdown racing
	// with reload short-circuits it; timed-out dispatchers are retained and
	// drained again during shutdown. A lane mid-pass installs it at the
	// start of its next pass instead — the reload never waits on dispatch.
	nextOD, orderSnapshot := buildOrderDispatcherWithSnapshot(cr.storageRoutes, cityRoot, nextCfg, cr.rec, cr.stderr, "gc reload: order scan")
	orderSummary := cr.stageOrderDispatcher(nextOD, orderSnapshot.Orders, orderSnapshot.Signature, time.Now())
	cr.tryInstallPendingOrderDispatcher(ctx)
	if cr.afterReloadStagesOrders != nil {
		cr.afterReloadStagesOrders()
	}
	if orderSummary != "unchanged" {
		fmt.Fprintf(cr.stderr, "%s: orders reloaded: %s\n", cr.logPrefix, orderSummary) //nolint:errcheck // best-effort stderr
	}

	// Re-point the session-event pump at the new provider's stream (or
	// deactivate it when the new provider has none). Nil until run() wires
	// it — startup one-shot reloads happen before the pump exists.
	if providerChanged && cr.sessionEvents != nil {
		cr.sessionEvents.restart(nextSp)
	}

	if cr.svc != nil {
		if err := cr.svc.Reload(); err != nil {
			appendWarning(fmt.Sprintf("service reload: %v", err))
		}
	}

	if cr.cs == nil {
		// The city store was refreshed before the swap; rebuild the rig stores
		// for the published config.
		cr.setStandaloneStores(cr.standaloneCityStore, buildStandaloneRigStores(nextCfg, cr.cityPath, cr.stderr))
	}

	// Rebuild convergence scopes against the reloaded config so rigs added,
	// removed, or rebound by this reload are honored live (#2403). New
	// scopes repopulate their active index via the needsStartupReconcile
	// path on the next tick.
	cr.rebuildConvergenceHandler()

	// Ensure drain tracker and provider-health gate are initialized when bead
	// store becomes available; never under v2 (see run).
	if cr.cityBeadStore() != nil && cr.tomlPath != "" && cr.sessionDrains == nil && !cr.runsV2() {
		cr.sessionDrains = newDrainTracker()
		cr.providerHealthGate = newProviderHealthGate()
	}
	cr.adoptConfigRevision(result.Revision)
	cr.watchTargets = config.WatchTargets(result.Prov, nextCfg, cityRoot)
	cr.restartConfigWatcher()
	if trace != nil {
		trace.configRevision = result.Revision
		trace.syncArms(time.Now().UTC(), nextCfg)
	}

	// Stage-1 skill materialization must also run here, not just at city
	// start: its only other call site (prepareCityForSupervisor) is reached
	// exclusively for cities not yet running (reconcileCities' toStart
	// filter), so a skill added/removed via a live config reload was
	// advertised in the catalog and prompt appendix but never materialized
	// into (or pruned from) the vendor sink until a full supervisor
	// restart (#3459). Idempotent — a converged pass creates nothing new;
	// per-agent errors are logged to stderr internally and never abort
	// the reload.
	//
	// Match the start/supervisor invariant: validate skill collisions
	// before materializing so a colliding live-reload config can't write
	// half-written/conflicting sinks. The config is already applied and
	// passed agent validation; on collision we keep the previously
	// materialized sink in place (supervisor semantics) and surface a
	// warning rather than aborting the reload.
	if err := checkSkillCollisions(nextCfg, cr.cityPath); err != nil {
		appendWarning(fmt.Sprintf("skill collision; skipping materialization: %v", err))
	} else {
		_ = runStage1SkillMaterialization(cr.cityPath, nextCfg, cr.stderr)
	}

	// Stage-1 MCP projection runs here for the same reason: it otherwise
	// runs only when a city starts, so an MCP server added or changed by a
	// live reload changed the agents' fingerprints (draining them) while
	// their scope-root config kept the old servers, and an agent stage 1
	// had skipped never got its config once fixed. It runs before this
	// tick's reconcile restarts drifted sessions, so they start against the
	// new config. A failure (a target conflict, a write error) leaves the
	// targets it did not reach as they were and warns; it does not refuse
	// the reload.
	if err := runStage1MCPProjection(cr.cityPath, nextCfg, exec.LookPath, cr.stderr); err != nil {
		appendWarning(fmt.Sprintf("MCP projection: %v", err))
	}

	message := fmt.Sprintf("Config reloaded: %s (rev %s)",
		configReloadSummary(oldAgentCount, oldRigCount, len(nextCfg.Agents), len(nextCfg.Rigs)),
		shortRev(result.Revision))
	fmt.Fprintln(cr.stdout, message) //nolint:errcheck // best-effort stdout
	telemetry.RecordConfigReload(ctx, result.Revision, string(source), string(reloadOutcomeApplied), len(warnings), nil)
	if trace != nil {
		trace.RecordConfigReload(oldRevision, result.Revision, TraceOutcomeApplied, source, nil, nil, providerChanged, warnings, nil)
	}
	return reloadControlReply{
		Outcome:  reloadOutcomeApplied,
		Message:  message,
		Revision: result.Revision,
		Warnings: warnings,
	}
}

// runReloadBeadsLifecycle runs the bead lifecycle for cfg on behalf of a
// reload, holding the city to the store binding boot recorded. A failure
// isRetryableManagedDoltLifecycleError whitelists is retried
// (retryTransientBeadsLifecycle). A rig whose init failed was left unserved,
// with nothing more written into its scope, while the city and every other
// rig were served: each such rig is reported through warn, and the runtime
// keeps them for the next reload to retry. A rig the runtime kept that the
// run served again has its store handle reopened (reopenRigStores), and is
// kept and reported the same way while its reopened store does not answer.
// Once a handle is reopened the convergence scopes are rebuilt, since each
// holds the handle it was built on. Any other failure is returned, and the
// rigs kept stay as they were.
func (cr *CityRuntime) runReloadBeadsLifecycle(cityRoot string, cfg *config.City, warn func(string)) error {
	lifecycleErr := retryTransientBeadsLifecycle(func() error {
		return cityRuntimeStartBeadsLifecycle(cityRoot, cr.cityName, cfg, cr.bootCityStore, cr.stderr)
	}, isRetryableManagedDoltLifecycleError, func(err error) {
		warn(fmt.Sprintf("config reload: transient bead lifecycle failure: %s; retrying", transientFailureReport(err)))
	})
	unserved, err := acceptUnservedRigs(lifecycleErr, func(rig unservedRig) {
		warn("config reload: " + rig.report())
	})
	if err != nil {
		return err
	}
	reopened, failed := cr.reopenRigStores(rigsServedAgain(cityRoot, cfg, cr.unservedRigs, unserved))
	for _, rig := range failed {
		warn("config reload: " + rig.report())
		unserved = append(unserved, rig)
	}
	cr.unservedRigs = unserved
	if reopened {
		cr.rebuildConvergenceHandler()
	}
	return nil
}

// reopenRigStores reopens the runtime's handles on the named rigs' bead
// stores, which it opened while those stores could not serve, against the
// config it serves; every other rig keeps its handle. It reports whether it
// published a reopened handle, and returns in failed the named rigs whose
// reopened store does not answer, with why.
func (cr *CityRuntime) reopenRigStores(names []string) (reopened bool, failed []unservedRig) {
	if len(names) == 0 {
		return false, nil
	}
	if cr.cs != nil {
		return cr.cs.reopenRigStores(names)
	}
	return cr.reopenStandaloneRigStores(names)
}

// reopenStandaloneRigStores is reopenRigStores for a runtime with no
// controller state, whose own rig store handles only the controller goroutine
// writes. A rig whose reopened store does not answer a ping keeps the handle
// it had, if any.
func (cr *CityRuntime) reopenStandaloneRigStores(names []string) (reopened bool, failed []unservedRig) {
	stores := make(map[string]beads.Store, len(cr.standaloneRigStores)+len(names))
	maps.Copy(stores, cr.standaloneRigStores)
	for _, rig := range rigsNamed(cr.cfg, names) {
		if strings.TrimSpace(rig.Path) == "" {
			continue // unbound: it has no handle (openStandaloneRigStores)
		}
		store, err := openStoreAtForCity(rig.Path, cr.cityPath)
		if err == nil {
			if err = store.Ping(); err != nil {
				if closeErr := closeBeadStoreHandle(store); closeErr != nil {
					fmt.Fprintf(cr.stderr, "%s: close unanswering rig bead store %q: %v\n", cr.logPrefix, rig.Name, closeErr) //nolint:errcheck // best-effort stderr
				}
			}
		}
		if err != nil {
			failed = append(failed, unservedRig{name: rig.Name, err: fmt.Errorf("its store did not reopen: %w", err)})
			continue
		}
		stores[rig.Name] = store
		reopened = true
	}
	if reopened {
		cr.setStandaloneStores(cr.standaloneCityStore, stores)
	}
	return reopened, failed
}

// retryUnservedRigs re-runs the bead lifecycle for the config being served
// when an operator's reload finds that config unchanged while some rig is
// unserved: a reload is how an operator retries such a rig once its store is
// back. A reload the config watcher triggers does not. A failure only warns,
// since the config being served does not change.
func (cr *CityRuntime) retryUnservedRigs(source reloadSource, cityRoot string, warn func(string)) {
	if source != reloadSourceManual || len(cr.unservedRigs) == 0 {
		return
	}
	if err := cr.runReloadBeadsLifecycle(cityRoot, cr.cfg, warn); err != nil {
		warn(fmt.Sprintf("config reload: retrying unserved rigs: %v", err))
	}
}

func (cr *CityRuntime) applySoftReloadAcceptance(
	reply *reloadControlReply,
	desired map[string]TemplateParams,
	sessionBeads *sessionBeadSnapshot,
) {
	if reply == nil {
		return
	}
	result := acceptConfigDriftAcrossSessions(sessionFrontDoor(cr.sessionsBeadStore().Store), desired, sessionBeads, cr.sp, cr.sessionDrains, cr.stderr)
	accepted := result.Updated
	reply.AcceptedDriftCount = &accepted
	for _, warning := range result.warnings() {
		reply.Warnings = append(reply.Warnings, warning)
		fmt.Fprintf(cr.stderr, "%s: warning: %s\n", cr.logPrefix, warning) //nolint:errcheck // best-effort stderr
	}
	fmt.Fprintf(cr.stdout, "%s: soft reload: accepted config drift on %d session(s)\n", cr.logPrefix, result.Updated) //nolint:errcheck // best-effort stdout
}

func lockedConfigName(cfg *config.City, cityPath string) string {
	return loadedCityName(cfg, cityPath)
}

func (cr *CityRuntime) configWatcherTargets() []config.WatchTarget {
	watchTargets := append([]config.WatchTarget{}, cr.watchTargets...)
	if len(watchTargets) == 0 && cr.tomlPath != "" {
		watchTargets = []config.WatchTarget{{
			Path:                filepath.Dir(cr.tomlPath),
			DiscoverConventions: true,
		}}
	}

	var hasTomlPath bool
	for _, target := range watchTargets {
		if samePath(target.Path, cr.tomlPath) {
			hasTomlPath = true
			break
		}
	}
	if cr.tomlPath != "" && !hasTomlPath {
		watchTargets = append(watchTargets, config.WatchTarget{Path: cr.tomlPath})
	}
	return watchTargets
}

func (cr *CityRuntime) restartConfigWatcher() {
	if cr.tomlPath == "" {
		return
	}
	cr.stopConfigWatcher()

	dirty := cr.configDirty
	if dirty == nil {
		dirty = &atomic.Bool{}
		cr.configDirty = dirty
	}
	cleanup := watchConfigTargets(cr.configWatcherTargets(), cr.configDebounce, dirty, cr.wakeOf(), cr.stderr)

	cr.watchMu.Lock()
	cr.watchCleanup = cleanup
	cr.watchMu.Unlock()
}

func (cr *CityRuntime) stopConfigWatcher() {
	cr.watchMu.Lock()
	cleanup := cr.watchCleanup
	cr.watchCleanup = nil
	cr.watchMu.Unlock()
	if cleanup != nil {
		cleanup()
	}
}

// warmClaimTriggerProbe is the warm-bind probe over resolve, judging a
// trigger against this controller's config (isUnclaimedTrigger: a pool
// template assignee is demand, not a claim).
func (cr *CityRuntime) warmClaimTriggerProbe(resolve warmClaimTriggerResolver) warmClaimTriggerProbe {
	return buildWarmClaimTriggerProbe(cr.cfg, resolve, cr.stderr)
}

// newWarmClaimTriggerResolver returns the reader the warm-bind claim probe asks
// for one bound trigger bead, resolved over this controller's own topology: the
// binding it opened at boot, its city work ledger, and the rig legs it is handed.
//
// It is the controller-side mirror of the CLI's by-id door (cliByIDOwner) — plan
// ByID, execute it, and take the row the winning probe already read — for the same
// reason that door exists. The binding LEADS for an id inside its reserved
// namespace, so a graph-class step that lives only in the binding is found at all,
// and a same-id relic that `gc storage migrate` left behind in the work ledger
// (ids are preserved) is shadowed rather than answered: that relic is frozen open
// forever, so answering from it would read as unclaimed on every tick.
//
// The topology is built once per reconcile tick, alongside the probe. Resolution
// errors — a refused city, a dark leg, an id no leg could answer — reach the probe
// as errors and it declines to nudge; nothing here converts a failed read into
// absence.
//
// # The plan shape, and the two consequences of adopting it
//
// Plan(ByID) is: the binding that reserves the id's namespace under RoleAuthority,
// else every unretired binding as a residence probe; then the city work ledger as
// RoleWorkFallback; then each rig leg whose CONFIGURED prefix covers the id, as a
// shadow. The work leg is the unprobed residual only when it is last, so as soon
// as a rig shadow follows it, WORK IS PROBED FIRST and answers on a hit.
//
// That is the house by-id order — cliByIDOwner and the API's by-id resolver read
// the same way — and taking it whole is deliberate, but it is the REVERSE of
// controlBeadLedger's rig-scope-first order, which
// TestControlDispatchRigScopePrefersItsOwnStore pins on purpose. The two lanes are
// asking different questions: that one is HANDED a rig scope, so the rig's own
// store leads by construction, while a pool slot's bound trigger arrives with no
// scope at all and nothing licenses a rig leg to lead. So on a same-id collision
// between the work ledger and a rig store, the CITY copy decides the nudge.
// TestBuildWarmClaimTriggerProbe_SameIDCollisionResolvesToCityCopy pins it so a
// future migration that mints a co-resident id changes a test rather than the
// nudge. The stamp is not the tie-breaker for it: gc.trigger_bead_store_ref is the
// demand LEG the row was counted under, chosen from the agent's configured rig
// (build_desired_state.go:1755,1762), so it is not a residency statement and would
// break ties toward a store the bead need not be in.
//
// Second consequence: shadowLegsCovering is IDInNamespace-gated, so a rig-resident
// trigger whose id falls OUTSIDE its rig's EffectivePrefix — a rig whose prefix
// changed in city.toml after those beads were minted — is out of the plan by
// construction, where the deleted rig:<name> stamp parser reached it. It fails
// closed to a lost warm-bind nudge
// (TestBuildWarmClaimTriggerProbe_RigTriggerOutsideRigPrefixIsOutOfPlan).
//
// # Why servingRigs is the unfiltered rig map here
//
// residencyTopology's contract asks its caller to hand it the rigs it decided are
// SERVING, because a suspended rig is routinely dark and a census over it comes
// back Partial — and Partial means retain-don't-reap, so one suspended rig would
// pin the whole fleet. A ByID plan has no Partial: a dark rig leg is PolicyFatal,
// which surfaces as a resolution error, which the probe answers with the same
// false it already gives a miss. The ANSWER is the same either way, and
// beadReconcileTick holds no suspension frame — filtering here would buy it a
// loadSuspensionState read per tick for a set that answer cannot use.
//
// The REPORTING is NOT the same either way, and that is an accepted cost here
// rather than an equivalence. buildWarmClaimTriggerProbe reports every
// non-ErrNotFound failure once per probe, and a dark leg is exactly that class,
// where a filtered serving set would contribute no leg and leave a silent
// ErrNotFound miss (TestBuildWarmClaimTriggerProbe_ReportsResolutionFaultOncePerTick
// pins the dark-rig line). Nor does it converge on its own: the once-per-binding
// marker is stamped only after a delivered nudge, so a probe that declines
// re-faults on the next tick for as long as a slot keeps a binding into a
// suspended rig — a configured steady state reported in the words of a transient
// fault. That is accepted because the line is the only outside evidence the nudge
// was declined at all. If the noise ever outweighs that evidence, hand this caller
// servingRigStores as readyDemandSnapshotFingerprint does and delete this section.
func (cr *CityRuntime) newWarmClaimTriggerResolver(servingRigs map[string]beads.Store) warmClaimTriggerResolver {
	topo := cr.residencyTopology(servingRigs)
	return func(triggerID string) (beads.Bead, error) {
		return byIDBeadForTopology(topo, triggerID)
	}
}

// beadReconcileTick runs one bead-driven reconciliation pass. bootReconcile is
// true only for the synchronous pass on the startup path: that pass must flip
// readiness quickly, so it skips the undesired-pool-session sweep (a heavy
// candidate × store × status × identifier bd-read fan-out that, serialized on
// the readiness path, can exceed the startup watchdog on a heavy-session city —
// gastownhall/gascity#3288) and the usage lane's live transcript sweep (bounded
// per-session file discovery and reads across every awake session at once). The
// first steady-state tick performs both.
func (cr *CityRuntime) beadReconcileTick(ctx context.Context, sw *SeatWork, result DesiredStateResult, sessionBeads *sessionBeadSnapshot, trace *sessionReconcilerTraceCycle, bootReconcile bool) {
	if cr.legacySessionEntry("bead_reconcile_tick") {
		return
	}
	desiredState := result.State
	store := cr.cityBeadStore()
	if store == nil {
		return
	}
	// Session-class ops (pool-session sweep, wait-wake state, reconcile, and the
	// orphan-release liveness read) route through the typed session store
	// (gastownhall/gascity#3773). On a city whose [storage.classes] relocates
	// sessions this is a different store than the work store, so the two must
	// not be used interchangeably (ga-g3pf0).
	sessStore := cr.sessionsBeadStore()
	recordPhase := func(site TraceSiteCode, name string, start time.Time, fields map[string]any) {
		if trace != nil {
			trace.RecordControllerOperation(site, TraceReasonRetained, TraceOutcomeComplete, name, time.Since(start), fields)
		}
	}

	if sessionBeads == nil {
		var sessionQueryPartial bool
		phaseStart := time.Now()
		sessionBeads, sessionQueryPartial = cr.loadSessionBeadSnapshotWithPartial()
		recordPhase(TraceSiteSessionSnapshot, "bead_reconcile.load_session_snapshot", phaseStart, traceSessionSnapshotFields(sessionBeads))
		result.SessionQueryPartial = result.SessionQueryPartial || sessionQueryPartial
	}
	// Emit any due compute usage facts by reusing the open-session snapshot this
	// tick already loaded, rather than issuing a second redundant store scan. The
	// boot pass covers the whole fleet at once on the readiness path, so it takes
	// only the marker-gated terminal lane and leaves the fleet-proportional live
	// lane to the first steady-state tick.
	cr.emitDueComputeFacts(ctx, sessionBeads.OpenInfos(), bootReconcile)
	// Historical sidecar reconciliation is supervisor-owned and asynchronous.
	// Keep it off the synchronous boot/readiness pass; the first steady-state
	// patrol starts one bounded-batch background pass without delaying city
	// availability or later controller ticks.
	if !bootReconcile {
		cr.startHistoricalTranscriptMetaReconcile(ctx)
	}
	rigStores := cr.rigBeadStores()
	assignedWorkBeads := result.AssignedWorkBeads
	assignedWorkStoreRefs := result.AssignedWorkStoreRefs
	assignedWorkStores := result.AssignedWorkStores
	phaseStart := time.Now()
	// Compute the wake-candidate set BEFORE the orphan release, from the same
	// snapshot the release reads: the release arm must not reopen work the wake
	// arm of this very tick is about to act on (the release-first ordering plus
	// snapshot staleness otherwise produces the wake/release/retire treadmill).
	preWakeCandidates, preWakeCandidateRefs := filterAssignedWorkBeadsForSessionWake(cr.cfg, cr.cityPath, store, sessionBeads.OpenInfos(), assignedWorkBeads, assignedWorkStoreRefs)
	released := releaseOrphanedPoolAssignmentsWhenSnapshotsComplete(store, sessStore, cr.cfg, cr.cityPath, sessionBeads.OpenInfos(), result, rigStores, protectedWakeWorkKeys(preWakeCandidates, preWakeCandidateRefs), recordPhase, &cr.deadAssigneeKeeps)
	recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.release_orphaned_pool_assignments", phaseStart, map[string]any{
		"released_count": len(released),
	})
	if len(released) > 0 {
		for _, r := range released {
			fmt.Fprintf(cr.stderr, "released orphaned pool work: %s\n", r.ID) //nolint:errcheck
		}
		// Turn the otherwise-silent reopen into an observable signal. The reopen
		// (clear dead assignee, reset in_progress→open) already ran above and is
		// gated on confirmed non-liveness; emit the event BEFORE the snapshot
		// filter so the dead assignee and route can still be read off the beads.
		emitDeadAssigneeReopenedEvents(cr.rec, assignedWorkBeads, released, time.Now())
		assignedWorkBeads, assignedWorkStoreRefs, assignedWorkStores = filterReleasedAssignedWorkSnapshot(assignedWorkBeads, assignedWorkStoreRefs, assignedWorkStores, released)
	}
	detectStrandedClaims(sw.Legs(), sessStore.Store, sessionBeads.OpenInfos(), cr.strandedClaimAlerter(), time.Now())
	// Detached handoff orphans: the tick repairs only the beads the journal named
	// since the last pass. The whole-corpus scan this replaced was a live
	// open-corpus read of the city ledger and every rig, serially, on every tick
	// — 180.8s of a 373s tick with restored_count=0 on every one (ga-l7jdg). It
	// now runs off-tick on the convergence lane's cadence.
	cr.runDetachedHandoffOrphansDelta(recordPhase)
	// Squatter guard (gastownhall/gascity#2930): a foreign Dolt that has bound
	// this city's managed port returns zero demand, indistinguishable from a
	// genuinely-idle fleet — and would drain every running pool. This runs on
	// the steady-state tick (not just startup), before the sweep and the
	// singleton reconcile below. The ctx-bounded @@datadir probe is paid only
	// when the sweep would actually close a running pool session this tick (a
	// scale-down event), so a steady warm fleet pays nothing; a confirmed
	// data-dir mismatch marks the tick partial so the existing hold suppresses
	// the drain. Fail-open in every other case.
	if storeIdentityHold(ctx, cr.cityPath, poolSweepWouldDrain(sessionBeads, result.State, cr.cfg), cr.stderr) {
		fmt.Fprintf(cr.stderr, "%s: managed dolt serves an unexpected data-dir (squatter on the managed port?); holding pools this tick — see gastownhall/gascity#2930\n", cr.logPrefix) //nolint:errcheck // best-effort stderr
		result.StoreQueryPartial = true
	}
	// poolDesired determines how many sessions should be AWAKE. Uses the
	// same scale_check counts that buildDesiredState already computed (no
	// duplicate shell-outs). Resume tier from cross-referenced assigned
	// work beads + new tier from scale_check + min fill.
	poolDesired := result.PoolDesiredCounts
	// parked is the pass's park verdicts for the reconciler's hold below.
	// When this tick decides the pool counts, the hold reads the verdicts the
	// counts were decided with, not a second set decided later over the
	// post-sweep rows.
	var parked parkedSeats
	if poolDesired == nil {
		phaseStart = time.Now()
		openInfos := sessionBeads.OpenInfos()
		poolWorkBeads, poolWorkRefs := filterAssignedWorkBeadsForPoolDemand(cr.cfg, cr.cityPath, store, openInfos, assignedWorkBeads, assignedWorkStoreRefs)
		poolDecisionTime := time.Now()
		parked = parkSeatsForResult(cr.cfg, openInfos, result, poolDecisionTime.UTC())
		poolDesired = retainScaleCheckPartialPoolDesired(
			cr.cfg,
			PoolDesiredCounts(computePoolDesiredStatesParkedAt(
				cr.cfg, poolWorkBeads, readyAssignedFlagsForBeads(result.ReadyAssigned, poolWorkBeads, poolWorkRefs), openInfos, result.ScaleCheckCounts, nil, poolDecisionTime, parked, trace)),
			sessionBeads,
			effectivePoolPartialRetentionTemplates(result),
		)
		recordPhase(TraceSitePoolDemandCompute, "bead_reconcile.compute_pool_desired", phaseStart, map[string]any{
			"pool_work_bead_count": len(poolWorkBeads),
			"pool_desired_count":   len(poolDesired),
		})
	}
	// Merge named-session assignee demand so on-demand named sessions with
	// direct work (Assignee match, no gc.routed_to) stay config-eligible.
	if poolDesired == nil {
		poolDesired = make(map[string]int)
	}
	mergeNamedSessionDemand(poolDesired, result.NamedSessionDemand, cr.cfg)
	logPoolCounts(cr.stderr, "poolDesired", poolDesired)
	logPoolCounts(cr.stderr, "scaleCheck", result.ScaleCheckCounts)
	// #3288: defer the undesired-pool-session sweep on the boot tick. The sweep
	// probes each sweepable candidate against the city store + N rig stores × 2
	// statuses × identifiers, each a `bd` read (listWispsTier fires two
	// subprocesses); serialized on the synchronous readiness path that fan-out
	// can exceed the startup watchdog on a heavy-session city and hang boot.
	// Skipping it on boot lets readiness flip without waiting on those reads; the
	// first steady-state tick (fired moments later by the startup poke / patrol
	// ticker) performs the identical sweep. Safe to defer: the sweep only closes
	// not-running, unassigned ephemeral pool-session beads and fails closed on
	// query error, so a few seconds of staleness cannot wrongly close live work.
	if bootReconcile {
		recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.sweep_undesired_pool_sessions.deferred_on_boot", time.Now(), traceSessionSnapshotFields(sessionBeads))
	} else {
		phaseStart = time.Now()
		if sweepUndesiredPoolSessionBeads(
			sessStore,
			sw,
			sessionBeads,
			desiredState,
			cr.cfg,
			cr.sp,
			result.snapshotQueryPartial(),
			clock.Real{},
		) > 0 {
			var sessionQueryPartial bool
			sessionBeads, sessionQueryPartial = cr.loadSessionBeadSnapshotWithPartial()
			result.SessionQueryPartial = result.SessionQueryPartial || sessionQueryPartial
		}
		recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.sweep_undesired_pool_sessions", phaseStart, traceSessionSnapshotFields(sessionBeads))
	}
	openInfos := sessionBeads.OpenInfos()

	// Use cr.cityName consistently — it's the authoritative runtime name.
	cityName := cr.cityName

	phaseStart = time.Now()
	cfgNames := configuredSessionNamesWithSnapshot(cr.cfg, cityName, sessionBeads)

	// The dependency reader plans over the frame this tick is TOLD is serving,
	// not over every rig store the runtime holds open: a suspended rig is dark,
	// and reading it made every dependency lookup in the city fail.
	suspendedRigPaths := buildSuspendedRigPathsForCity(cr.cfg, cr.cityPath)
	waitDeps := newWaitDependencyPlanReader(
		cr.residencyTopology(servingRigStores(cr.cfg, rigStores, suspendedRigPaths)),
		len(suspendedRigPaths) > 0,
	)
	readyWaitSet, err := prepareWaitWakeStateWithSnapshot(sessionpkg.NewStore(sessStore), waitDeps, cr.nudgesBeadStore(), time.Now(), sessionBeads)
	if err != nil {
		fmt.Fprintf(cr.stderr, "%s: preparing waits: %v\n", cr.logPrefix, err) //nolint:errcheck
		readyWaitSet = nil
	}
	recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.prepare_wait_wake_state", phaseStart, map[string]any{
		"configured_name_count": len(cfgNames),
		"ready_wait_count":      len(readyWaitSet),
	})

	// Controller wake demand comes from assigned-work scans and scale_check.
	// work_query remains the agent-side gc hook claim path; running every
	// work_query here can block assigned-work resumes behind unrelated probes.
	workSet := make(map[string]bool)
	traceWorkRequested := traceWorkRequestedByTemplate(result.ScaleCheckCounts, result.NamedSessionDemand, workSet, cr.cfg)
	cr.recordReconcileTraceInputs(trace, openInfos, desiredState, poolDesired, workSet, traceWorkRequested, readyWaitSet, result, recordPhase)

	phaseStart = time.Now()
	awakeAssignedWorkBeads, awakeAssignedStoreRefs, awakeAssignedStores := filterAssignedWorkBeadsForSessionWakeWithStores(cr.cfg, cr.cityPath, store, openInfos, assignedWorkBeads, assignedWorkStoreRefs, assignedWorkStores)
	recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.filter_assigned_work_for_wake", phaseStart, map[string]any{
		"assigned_work_bead_count":       len(assignedWorkBeads),
		"awake_assigned_work_bead_count": len(awakeAssignedWorkBeads),
	})
	phaseStart = time.Now()
	warmClaimTriggers := cr.newWarmClaimTriggerResolver(rigStores)
	// Counts from the demand snapshot were decided in its refresh, so the
	// hold decides its own verdicts over this tick's rows.
	if result.PoolDesiredCounts != nil {
		parked = parkSeatsForResult(cr.cfg, openInfos, result, time.Now().UTC())
	}
	reconcileStartOptions := []startExecutionOption{
		withAsyncStartExecution(),
		withAsyncStartFollowUp(cr.requestAsyncStartFollowUpTick),
		withAsyncStartLimiter(cr.ensureAsyncStartLimiter()),
		withAsyncStartTracker(&cr.asyncStarts),
		withAsyncDrainAckStopTracker(&cr.asyncStops),
		withMaxSessionAgeTracker(cr.mat),
		withAssignedWorkDeferTracker(cr.adt),
		withEndpointCapacityGuard(cr.ensureEndpointCapacityGuard()),
		withStartDeferralMemo(cr.ensureStartDeferralMemo()),
		withOnDeathGate(cr.onDeathGate()),
		withPrepareBudget(defaultStartPrepareBudget),
		withReadyAssignedFlags(readyAssignedFlagsForBeads(result.ReadyAssigned, awakeAssignedWorkBeads, awakeAssignedStoreRefs)),
		// The park verdicts over the build's whole assigned-work read (not the
		// wake-filtered view), as the pool counts above decide them.
		withParkedSeats(parked),
		// The legs this tick read the surviving assigned work through. The
		// orphan-close tie-break releases a held claim through its own leg
		// instead of re-deriving a work ledger from gc.routed_to, which on a
		// split city does not hold the graph-class row at all (ga-b0o6a).
		withAssignedWorkStores(awakeAssignedStores),
		// Warm-bind claim nudge: deliver a pool slot's claim instruction to an
		// already-running, idle slot that had on-demand work bound to it after it
		// last Started (bindPoolSessionTriggerBead), which cold Start's nudge cannot
		// cover. The probe resolves the bound trigger through the residency contract
		// — the binding, then the work ledger, then the covering rig legs — to
		// confirm it is still unclaimed; the delivery + the once-per-binding marker
		// live in startPreparedStartCandidate's warm-reuse branch. Provider-agnostic
		// (not CanReportActivity-gated): on herdr this is the only closer of the
		// warm-bind gap; on tmux it is the fast primary nudge ahead of the
		// idle-timeout relaunch backstop, deduped by the marker + the
		// unclaimed-trigger gate.
		withWarmClaimProbe(cr.warmClaimTriggerProbe(warmClaimTriggers)),
		// The launch reads a pool slot's trigger bead (its opt_* pins and drain
		// work dir) live from the owning leg, past the bead cache, as v2's start
		// effect does: demand counts ready work from a live read, and an
		// out-of-process pin reaches the cache only at its next re-scan.
		withTriggerBeadResolver(legsTriggerResolver(sw.Legs())),
	}
	if bootReconcile {
		// #3288: skip the per-session orphan/failed-create session-bead closes on
		// the boot tick so readiness does not wait on their wisp-tier work-probe
		// fan-out; the first steady-state tick performs them.
		reconcileStartOptions = append(reconcileStartOptions, withDeferSessionClosesOnBoot())
	}
	reconcileSessionBeadsTracedWithNamedDemand(
		ctx, cr.cityPath, sessionBeads.OpenForReconcile(), sessionBeads, desiredState, cfgNames, cr.cfg, cr.sp, sessStore, sw,
		cr.dops,
		awakeAssignedWorkBeads, rigStores, readyWaitSet, cr.sessionDrains, cr.providerHealthGate,
		poolDesired,
		result.NamedSessionDemand,
		result.NamedSessionRoutedDemand,
		result.snapshotQueryPartial(),
		workSet, cityName,
		cr.it, clock.Real{}, cr.rec, cr.cfg.Session.StartupTimeoutDuration(),
		cr.cfg.Daemon.DriftDrainTimeoutDuration(),
		cr.stdout, cr.stderr, trace,
		reconcileStartOptions...,
	)
	recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.reconcile_sessions", phaseStart, map[string]any{
		"open_session_count":             len(openInfos),
		"desired_session_count":          len(desiredState),
		"awake_assigned_work_bead_count": len(awakeAssignedWorkBeads),
	})
	cr.requestDeferredDrainFollowUpTick()
	// The RESULTS trace reads the post-tick carrier: the reconciler's
	// WriteBackReconcileInfos folded its post-tick Info snapshot onto sessionBeads,
	// so sessionBeads.OpenInfos() now carries the tick's in-memory heals/retires/
	// closes. This restores the post-tick observation the old in-place raw-bead
	// mutation provided (a dedup-retired loser under its retired session_name, a
	// healed-then-closed session under its post-heal/closed state) — MORE accurate
	// than a store reload, which excludes closed history.
	cr.recordReconcileTraceResults(trace, sessionBeads.OpenInfos(), recordPhase)
	// Post-reconcile session snapshot feeds the wait-nudge dispatch; read it from
	// the typed session store (controller-parity fix, identity today).
	dispatchSessionBeads, err := loadSessionBeadSnapshot(sessStore.Store)
	if err != nil {
		fmt.Fprintf(cr.stderr, "%s: loading post-reconcile session snapshot: %v\n", cr.logPrefix, err) //nolint:errcheck
	}
	phaseStart = time.Now()
	if err == nil {
		if nudgeErr := dispatchReadyWaitNudgesWithSnapshot(cr.cityPath, cr.cfg, sessionpkg.NewStore(sessStore), cr.nudgesBeadStore(), time.Now(), dispatchSessionBeads); nudgeErr != nil {
			fmt.Fprintf(cr.stderr, "%s: dispatching wait nudges: %v\n", cr.logPrefix, nudgeErr) //nolint:errcheck
		}
	}
	recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.dispatch_wait_nudges", phaseStart, traceSessionSnapshotFields(dispatchSessionBeads))
	// Patrol-tick fallback for the supervisor nudge dispatcher: ensures
	// queued items get delivered even if the wake socket missed the
	// enqueue (process race during supervisor restart, listener crash).
	cr.runNudgeDispatchTick(ctx, recordPhase)

	// Idle recovery: re-nudge pool slots that are running but never claimed
	// either their assigned/ready-routed trigger bead or the one ready graph-v2
	// successor preassigned after a completed step. Runs for every runtime, not
	// just herdr.
	// tmux's relaunch/respawn path only heals a session that DIED; it does
	// nothing for a session that is alive but idle at its prompt on a trigger
	// bead it never began (a warm slot resumed onto work whose submit-CR was
	// swallowed, or that survived a `gc restart` and was never re-Started).
	// Activity reporting lets the controller SEE such a slot as alive but never
	// delivers the claim nudge, so tmux has no demand-driven wake for it. The
	// backstop is churn-free by construction for either runtime: it keys on the
	// trigger bead still being open (the instant a pool slot claims, the bead
	// flips to in_progress and stops matching), persists its bounded
	// observe→nudge→backoff state on the session bead, and never spams a tick.
	// See nudgeStalledPoolClaims for the full invariant.
	phaseStart = time.Now()
	// The idle-claim nudge lane reads idle-claim marker keys that session.Info
	// does not project, so it needs raw beads. Now that the snapshot no longer
	// holds a raw half, this lane does its own loadSessionBeads edge read every
	// tick (main passes its in-memory raw snapshot slice here; this tree pays a
	// store list instead — kept unconditional for exact parity with #1129's
	// per-tick marker-clear semantics).
	if stalledPoolBeads, err := loadSessionBeads(sessStore.Store); err != nil {
		fmt.Fprintf(cr.stderr, "%s: loading sessions for idle-claim nudge: %v\n", cr.logPrefix, err) //nolint:errcheck
	} else {
		claimWork := make([]beads.Bead, 0, len(assignedWorkBeads)+len(result.ReadyUnassignedRoutedWorkBeads))
		claimWork = append(claimWork, assignedWorkBeads...)
		claimWork = append(claimWork, result.ReadyUnassignedRoutedWorkBeads...)
		claimWorkStoreRefs := make([]string, len(claimWork))
		copy(claimWorkStoreRefs, assignedWorkStoreRefs)
		copy(claimWorkStoreRefs[len(assignedWorkBeads):], result.ReadyUnassignedRoutedWorkStoreRefs)
		nudgeStalledPoolClaims(cr.sp, cr.cfg, sessStore, stalledPoolBeads, claimWork, claimWorkStoreRefs, time.Now(), poolClaimDrainOver(cr.workLegs(), cr.requestExecutionStalledDrain), cr.stdout)
		nudgeStalledPoolContinuations(
			cr.sp,
			cr.cfg,
			sessStore,
			stalledPoolBeads,
			result.ContinuationClaimCandidates,
			result.StoreQueryPartial ||
				result.SessionQueryPartial ||
				result.ContinuationClaimQueryPartial,
			time.Now(),
			cr.stdout,
		)
		// The claim-without-execution lane. Both backstops above end at the
		// claim; this one starts there. It reads the UNFILTERED assigned-work
		// triple — the pre-release snapshot — and re-checks ownership against
		// each session's own identities anyway, so a released bead (whose
		// assignee resolves to no live session by construction) cannot match a
		// running one. Alignment is not what distinguishes the two views: since
		// ga-b0o6a, filterReleasedAssignedWorkSnapshot projects the stores in
		// lockstep with the beads and refs, so the filtered triple is equally
		// index-aligned.
		nudgeStalledPoolExecution(
			cr.sp,
			cr.cfg,
			sessStore,
			stalledPoolBeads,
			result.AssignedWorkBeads,
			result.AssignedWorkStores,
			result.AssignedWorkStoreRefs,
			result.StoreQueryPartial || result.SessionQueryPartial,
			time.Now(),
			cr.rec,
			cr.requestExecutionStalledDrain,
			cr.stdout,
		)
	}
	recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.nudge_stalled_pool_claims", phaseStart, nil)
}

// runDetachedHandoffOrphansDelta runs and records the detached handoff
// orphan delta pass, a maintenance step of beadReconcileTick.
func (cr *CityRuntime) runDetachedHandoffOrphansDelta(recordPhase func(TraceSiteCode, string, time.Time, map[string]any)) {
	phaseStart := time.Now()
	detachedReport := cr.sweepDetachedHandoffOrphansDelta()
	detachedFields := detachedReport.fields()
	sweptAt, sweptReason, swept := cr.detachedOrphanLaneOf().lastBackstop()
	addBackstopAgeFields(detachedFields, sweptAt, sweptReason, swept)
	recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.sweep_detached_handoff_orphans", phaseStart, detachedFields)
}

// runNudgeDispatchTick runs and records the supervisor nudge dispatcher's
// patrol fallback, a maintenance step of beadReconcileTick.
func (cr *CityRuntime) runNudgeDispatchTick(ctx context.Context, recordPhase func(TraceSiteCode, string, time.Time, map[string]any)) {
	phaseStart := time.Now()
	cr.nudgeDispatchTick(ctx)
	recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.nudge_dispatch_tick", phaseStart, nil)
}

// recordReconcileTraceInputs records the per-template baseline, the cycle input
// snapshot, and per-template config snapshots for one reconcile tick. It is a
// no-op when trace is nil. It is split out of beadReconcileTick so that the hot
// reconcile path is not dominated by trace bookkeeping.
func (cr *CityRuntime) recordReconcileTraceInputs(
	trace *sessionReconcilerTraceCycle,
	openInfos []sessionpkg.Info,
	desiredState map[string]TemplateParams,
	poolDesired map[string]int,
	workSet map[string]bool,
	traceWorkRequested map[string]bool,
	readyWaitSet map[string]bool,
	result DesiredStateResult,
	recordPhase func(TraceSiteCode, string, time.Time, map[string]any),
) {
	if trace == nil {
		return
	}
	phaseStart := time.Now()
	templateNames := make(map[string]struct{})
	openCounts := make(map[string]int)
	desiredCounts := make(map[string]int)
	// Pre-tick baseline: openInfos is the tick's input row feed projected to Info,
	// captured before the reconciler runs, so these reads are the pre-tick values
	// (byte-equivalent to the raw open-bead read they replace).
	for _, info := range openInfos {
		template := normalizedSessionTemplateInfo(info, cr.cfg)
		if template == "" {
			continue
		}
		templateNames[template] = struct{}{}
		openCounts[template]++
		trace.RecordSessionBaseline(template, info.SessionNameMetadata, map[string]any{
			"state":        info.MetadataState,
			"sleep_reason": info.SleepReason,
		})
	}
	for _, tp := range desiredState {
		if tp.TemplateName == "" {
			continue
		}
		templateNames[tp.TemplateName] = struct{}{}
		desiredCounts[tp.TemplateName]++
	}
	for template := range poolDesired {
		templateNames[template] = struct{}{}
	}
	for template := range workSet {
		templateNames[template] = struct{}{}
	}
	for template := range traceWorkRequested {
		templateNames[template] = struct{}{}
	}
	for _, template := range traceSetStrings(templateNames) {
		status := TraceEvaluationEligible
		reason := TraceReasonRetained
		if desiredCounts[template] == 0 && poolDesired[template] == 0 && openCounts[template] == 0 {
			status = TraceEvaluationSkipped
			reason = TraceReasonNoDemand
		}
		trace.RecordTemplateSummary(template, "", status, reason, map[string]any{
			"desired_count":  desiredCounts[template],
			"open_count":     openCounts[template],
			"pool_desired":   poolDesired[template],
			"work_requested": traceWorkRequested[template],
		})
	}
	trace.RecordCycleInputSnapshot(map[string]any{
		"desired_session_count":               len(desiredState),
		"open_session_count":                  len(openInfos),
		"scale_check_counts":                  result.ScaleCheckCounts,
		"pool_desired":                        poolDesired,
		"ready_wait_count":                    len(readyWaitSet),
		"work_set_count":                      len(workSet),
		"store_query_partial":                 result.StoreQueryPartial,
		"scale_check_query_partial":           len(result.ScaleCheckPartialTemplates) > 0,
		"scale_check_partial_templates":       sortedBoolMapKeys(result.ScaleCheckPartialTemplates),
		"pool_scale_check_partial_templates":  sortedBoolMapKeys(result.PoolScaleCheckPartialTemplates),
		"named_scale_check_partial_templates": sortedBoolMapKeys(result.NamedScaleCheckPartialTemplates),
		"session_query_partial":               result.SessionQueryPartial,
		"snapshot_query_partial":              result.snapshotQueryPartial(),
	})
	for _, agent := range cr.cfg.Agents {
		template := agent.QualifiedName()
		if !trace.detailEnabled(template) {
			continue
		}
		trace.RecordTemplateConfigSnapshot(template, map[string]any{
			"provider":            firstNonEmpty(agent.Provider, cr.cfg.Session.Provider),
			"session":             agent.Session,
			"work_dir":            agent.WorkDir,
			"dir":                 agent.Dir,
			"suspended":           agent.Suspended,
			"start_command":       agent.StartCommand,
			"lifecycle":           agent.Lifecycle,
			"args":                append([]string(nil), agent.Args...),
			"prompt_mode":         agent.PromptMode,
			"prompt_flag":         agent.PromptFlag,
			"depends_on":          append([]string(nil), agent.DependsOn...),
			"min_active_sessions": agent.MinActiveSessions,
			"max_active_sessions": agent.MaxActiveSessions,
			"scale_check":         agent.ScaleCheck,
			"work_query":          agent.WorkQuery,
			"sling_query":         agent.SlingQuery,
		})
	}
	recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.record_trace_input_summary", phaseStart, map[string]any{
		"template_count": len(templateNames),
		"open_count":     len(openInfos),
	})
}

// recordReconcileTraceResults records the per-session terminal result for one
// reconcile tick. No-op when trace is nil.
//
// postTickInfos is the tick's carrier snapshot projected to Info AFTER the
// reconciler's WriteBackReconcileInfos fold — so the template/session_name/state/
// sleep_reason reads are the tick's post-tick in-memory values (a dedup-retired
// loser under its retired session_name="", a healed-then-closed session under its
// post-heal/closed Info). Before W-tick the reconciler mutated the raw open beads
// in place and this recorder read them post-tick; the row reshape moved the working
// set off those beads, and the writeback restores the post-tick observation. It is
// deliberately MORE accurate than a store reload (which excludes closed history).
func (cr *CityRuntime) recordReconcileTraceResults(
	trace *sessionReconcilerTraceCycle,
	postTickInfos []sessionpkg.Info,
	recordPhase func(TraceSiteCode, string, time.Time, map[string]any),
) {
	if trace == nil {
		return
	}
	phaseStart := time.Now()
	for _, info := range postTickInfos {
		template := normalizedSessionTemplateInfo(info, cr.cfg)
		if template == "" {
			continue
		}
		trace.RecordSessionResult(template, info.SessionNameMetadata, TraceOutcomeComplete, TraceCompletenessComplete, map[string]any{
			"state":        info.MetadataState,
			"sleep_reason": info.SleepReason,
		})
	}
	recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.record_trace_session_results", phaseStart, map[string]any{
		"open_count": len(postTickInfos),
	})
}

func filterReleasedAssignedWorkBeads(assignedWorkBeads []beads.Bead, released []releasedPoolAssignment) []beads.Bead {
	filtered, _, _ := filterReleasedAssignedWorkSnapshot(assignedWorkBeads, nil, nil, released)
	return filtered
}

// filterReleasedAssignedWorkSnapshot drops the rows this tick's orphan release
// already reopened, keeping the refs and owner legs index-aligned with the beads
// that survive.
//
// residency:allow — a caller's own snapshot, projected. It carries the legs it
// was HANDED through the same keep/drop decision it applies to the beads; it
// consults no binding, no namespace and no leg order, opens no store, and can
// only ever return a subsequence of its own input.
func filterReleasedAssignedWorkSnapshot(assignedWorkBeads []beads.Bead, assignedWorkStoreRefs []string, assignedWorkStores []beads.Store, released []releasedPoolAssignment) ([]beads.Bead, []string, []beads.Store) {
	if len(assignedWorkBeads) == 0 || len(released) == 0 {
		return assignedWorkBeads, assignedWorkStoreRefs, assignedWorkStores
	}
	releasedIndexes := make(map[int]struct{}, len(released))
	for _, r := range released {
		if r.Index >= 0 && r.Index < len(assignedWorkBeads) {
			if assignedWorkBeads[r.Index].ID != r.ID {
				log.Printf("filterReleasedAssignedWorkBeads: released index %d points at bead %q, want %q", r.Index, assignedWorkBeads[r.Index].ID, r.ID)
				continue
			}
			releasedIndexes[r.Index] = struct{}{}
		}
	}
	if len(releasedIndexes) == 0 {
		return assignedWorkBeads, assignedWorkStoreRefs, assignedWorkStores
	}
	filtered := make([]beads.Bead, 0, len(assignedWorkBeads)-len(releasedIndexes))
	var filteredStoreRefs []string
	var filteredStores []beads.Store
	// Preserve AssignedWorkBeads/AssignedWorkStoreRefs index alignment when
	// both slices are complete; otherwise drop refs rather than guess. The
	// owner stores carry the same rule: a partial store slice released through
	// the wrong index is a write to a store that never held the row.
	if len(assignedWorkStoreRefs) == len(assignedWorkBeads) {
		filteredStoreRefs = make([]string, 0, len(assignedWorkStoreRefs)-len(releasedIndexes))
	}
	if len(assignedWorkStores) == len(assignedWorkBeads) {
		filteredStores = make([]beads.Store, 0, len(assignedWorkStores)-len(releasedIndexes))
	}
	for i, wb := range assignedWorkBeads {
		if _, ok := releasedIndexes[i]; ok {
			continue
		}
		filtered = append(filtered, wb)
		if filteredStoreRefs != nil {
			filteredStoreRefs = append(filteredStoreRefs, assignedWorkStoreRefs[i])
		}
		if filteredStores != nil {
			filteredStores = append(filteredStores, assignedWorkStores[i])
		}
	}
	if filteredStoreRefs == nil {
		filteredStoreRefs = assignedWorkStoreRefs
	}
	return filtered, filteredStoreRefs, filteredStores
}

func traceWorkRequestedByTemplate(scaleCheckCounts map[string]int, namedDemand map[string]bool, workSet map[string]bool, cfg *config.City) map[string]bool {
	result := make(map[string]bool)
	for template, requested := range workSet {
		if requested {
			result[template] = true
		}
	}
	for template, count := range scaleCheckCounts {
		if count > 0 {
			result[template] = true
		}
	}
	for identity, requested := range namedDemand {
		if !requested {
			continue
		}
		spec, ok := findNamedSessionSpec(cfg, "", identity)
		if !ok {
			continue
		}
		template := spec.Agent.QualifiedName()
		if template != "" {
			result[template] = true
		}
	}
	return result
}

func (cr *CityRuntime) requestDeferredDrainFollowUpTick() {
	if cr == nil || cr.sessionDrains == nil {
		return
	}
	if !cr.sessionDrains.consumeFollowUpTick() {
		return
	}
	// Key-less: the follow-up covers every deferred drain at once.
	cr.wakeOf().Enqueue(wakeReasonFollowUp, reconcilekey.Allocator())
}

func (cr *CityRuntime) ensureAsyncStartLimiter() *asyncStartLimiter {
	capacity := maxParallelStartsPerTick(cr.cfg)
	if cr.asyncStartLimiter == nil {
		cr.asyncStartLimiter = newAsyncStartLimiter(capacity)
	} else {
		cr.asyncStartLimiter.resize(capacity)
	}
	return cr.asyncStartLimiter
}

// reapStaleSessionBeads reaps stale creating session beads, keeping rows the
// endpoint capacity breaker or the start-deferral memo holds.
func (cr *CityRuntime) reapStaleSessionBeads(sw *SeatWork) int {
	return reapStaleSessionBeads(cr.cityPath, cr.sessionsBeadStore().Store, sw, cr.sp, cr.sessionDrains, pendingCreateHold(endpointHoldForRows(cr.cfg, cr.ensureEndpointCapacityGuard()), cr.ensureStartDeferralMemo(), clock.Real{}), clock.Real{}, cr.stderr)
}

// ensureEndpointCapacityGuard returns the city's endpoint capacity guard,
// building it on first use. The main and control-dispatcher ticks share it;
// both run on the controller loop.
func (cr *CityRuntime) ensureEndpointCapacityGuard() *endpointCapacityGuard {
	if cr.capacityGuard == nil {
		cr.capacityGuard = newEndpointCapacityGuard(clock.Real{}.Now)
	}
	return cr.capacityGuard
}

// ensureStartDeferralMemo returns the city's start-deferral memo, building it
// on first use. The main tick records into it (every start-gate site in the
// executor that meets the criterion on startDeferralMemo does, and so would a
// later gate that meets it) and the stale-session reaper reads it. The
// control-dispatcher tick must not be handed it: a completed executor run
// replaces the committed and seen sets, so a run over the control-dispatcher
// rows alone would erase the pool creates the main tick deferred. The memo is
// installed only on a run over the city's complete open-session snapshot (see
// startDeferralMemo.startOptions).
func (cr *CityRuntime) ensureStartDeferralMemo() *startDeferralMemo {
	if cr.startDeferrals == nil {
		cr.startDeferrals = newStartDeferralMemo()
	}
	return cr.startDeferrals
}

func (cr *CityRuntime) requestAsyncStartFollowUpTick() {
	if cr == nil {
		return
	}
	// Async completion can commit, rollback, or reject stale work; each case
	// should prompt one cheap reconciliation pass to observe the new reality.
	// Key-less: the completion callback does not carry the session, and a
	// start also changes supply, which the allocator must re-plan.
	cr.wakeOf().Enqueue(wakeReasonFollowUp, reconcilekey.Allocator())
}

func (cr *CityRuntime) waitForAsyncStarts() bool {
	if cr == nil {
		return true
	}
	timeout := time.Duration(0)
	if cr.cfg != nil {
		timeout = cr.cfg.Daemon.ShutdownTimeoutDuration()
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	// A force stop may leave provider Start calls to finish after shutdown has
	// stopped waiting. That favors bounded shutdown; the next controller start
	// re-lists live runtime sessions after the first stop pass so late-created
	// sessions do not survive the shutdown that abandoned the async wait.
	if !cr.asyncStarts.waitUntil(timeout, cr.forceStopRequested) {
		if cr.stderr != nil && !cr.forceStopRequested() {
			fmt.Fprintf(cr.stderr, "%s: async session starts still running after %s; continuing shutdown\n", cr.logPrefix, timeout) //nolint:errcheck // best-effort stderr
		}
		return false
	}
	return true
}

func (cr *CityRuntime) waitForAsyncStops() bool {
	if cr == nil {
		return true
	}
	timeout := time.Duration(0)
	if cr.cfg != nil {
		timeout = cr.cfg.Daemon.ShutdownTimeoutDuration()
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if !cr.asyncStops.waitUntil(timeout, cr.forceStopRequested) {
		if cr.stderr != nil && !cr.forceStopRequested() {
			fmt.Fprintf(cr.stderr, "%s: async drain-ack stops still running after %s; continuing shutdown\n", cr.logPrefix, timeout) //nolint:errcheck // best-effort stderr
		}
		return false
	}
	return true
}

// poolSweepWouldDrain reports whether sweepUndesiredPoolSessionBeads would
// close at least one running pool session this tick — i.e. an open pool session
// bead is not present in desiredState. It mirrors the sweep's core candidate
// filter (open, not desired, not a manual/named session); it intentionally
// omits the sweep's transient create/post-create grace checks because an
// over-inclusive answer only costs an extra identity probe, never a wrong hold.
// Used to gate the managed-Dolt squatter probe to actual scale-down events.
func poolSweepWouldDrain(sessionBeads *sessionBeadSnapshot, desiredState map[string]TemplateParams, cfg *config.City) bool {
	if sessionBeads == nil || cfg == nil {
		return false
	}
	for _, info := range sessionBeads.OpenInfos() {
		if info.Closed {
			continue
		}
		if _, desired := desiredState[info.SessionNameMetadata]; desired {
			continue
		}
		if isManualSessionInfo(info) || isNamedSessionInfo(info) {
			continue
		}
		return true
	}
	return false
}

func sweepUndesiredPoolSessionBeads(
	store beads.SessionStore,
	sw *SeatWork,
	sessionBeads *sessionBeadSnapshot,
	desiredState map[string]TemplateParams,
	cfg *config.City,
	sp runtime.Provider,
	storeQueryPartial bool,
	clk clock.Clock, // its leases, protections and close stamp all read it
) int {
	if store.Store == nil || sessionBeads == nil || cfg == nil || storeQueryPartial {
		return 0
	}
	startupTimeout := cfg.Session.StartupTimeoutDuration()
	sweepTime := clk.Now()
	var candidates []sessionpkg.Info
	for _, info := range sessionBeads.OpenInfos() {
		if info.Closed {
			continue
		}
		if _, desired := desiredState[info.SessionNameMetadata]; desired {
			continue
		}
		if isManualSessionInfo(info) || isNamedSessionInfo(info) {
			continue
		}
		// Don't sweep beads that the reconciler still considers "start
		// requested" — their work assignment window hasn't opened. The
		// pending_create_claim lease mirrors the reconciler's recovery model:
		// fresh start-in-flight and never-started queue entries are protected,
		// but once that lease expires the crashed creator must not strand the
		// pool slot forever.
		//   - state=creating: protected until staleCreatingState would
		//     return true (i.e., until staleCreatingStateTimeout has
		//     elapsed; zero CreatedAt is treated as stale, matching
		//     staleCreatingState in session_reconcile.go).
		// Without this, a pool's freshly-created session bead gets swept
		// on the same tick it's created (no work assigned →
		// GCSweepSessionBeads closes it), spinning the pool in a rapid
		// create→sweep→recreate loop.
		if pendingCreateLeaseActiveInfo(info, clk, startupTimeout) {
			continue
		}
		if strings.TrimSpace(info.MetadataState) == "creating" && !isStaleCreatingInfoAt(info, sweepTime) {
			continue
		}
		// Age grace period for the post-creating, pre-wake window. After
		// session_lifecycle_parallel flips state from "creating" to
		// "active" + state_reason=creation_complete, there's still a gap
		// before the wake pipeline records last_woke_at. Sweeping that
		// window produces the same spin as sweeping during creation —
		// we observed pool sessions with state=active, last_woke=empty
		// getting closed before wake ever landed.
		//
		// The guard matches both "active" and "awake" because the
		// reconciler's healStatePatch (session_reconcile.go) rewrites a
		// live bead from "active" to "awake" whenever the runtime is
		// alive, and the reconciler treats both values as equivalent
		// live states. Limiting the guard to "active" alone would leave
		// the same spin-loop open on the "awake" alias path.
		//
		// The guard must only match the post-create window, not crash/
		// churn/start-failure paths that ALSO clear last_woke_at
		// (checkStability, checkChurn, and the start-failure branch in
		// session_lifecycle_parallel.go all clear last_woke_at on beads
		// that may already be state=active). We distinguish by the
		// per-start marker creation_complete_at, written atomically with
		// the state transition by CommitStartedPatch / ConfirmStartedPatch
		// and restamped by recoverRunningPendingCreate on heal. A bead
		// is protected while creation_complete_at is recent (within
		// postCreateProtectionTimeout). The guard intentionally ignores
		// last_woke_at: wake bookkeeping can land before the first steady-state
		// patrol, and a just-started bead must not become sweepable simply
		// because that field was already populated. crash/churn paths do not
		// touch creation_complete_at, so a post-crash bead whose last
		// successful start was longer than the timeout ago is sweepable even
		// when wake_attempts or churn_count are non-zero. The age bound mirrors
		// staleCreatingState: a missing or zero creation_complete_at is
		// treated as stale (sweepable) so beads without the per-start
		// marker (older builds, manually repaired) stay recoverable.
		//
		// Upgrade contract: older binaries did not write
		// creation_complete_at, so any bead persisted before upgrade
		// fails the age check and becomes sweepable. That matches the
		// semantics a crashed bead would get under the current binary
		// and is the intended behavior — a bead that survived a binary
		// restart without completing its wake is not in the protected
		// "mid-start" window. The atomicity requirement therefore only
		// binds within a single binary (writers and sweep are the same
		// process); the rollout needs no cross-version coordination.
		if poolSessionWithinPostCreateProtection(info, sweepTime) {
			continue
		}
		template := normalizedSessionTemplateInfo(info, cfg)
		agentCfg := findAgentByTemplate(cfg, template)
		if agentCfg == nil || !isEphemeralSessionInfo(info) {
			continue
		}
		processNames := config.AgentProcessNames(cfg, *agentCfg, exec.LookPath)
		running, err := poolSessionBeadRuntimeRunningInfo(info, sp, processNames)
		if err != nil && !errors.Is(err, runtime.ErrSessionNotFound) {
			continue
		}
		if err == nil && running {
			continue
		}
		// The candidate is a session-class close op; GCSweepSessionBeads takes the
		// typed session.Info directly and routes the close through the session
		// front door.
		candidates = append(candidates, info)
	}
	return len(gcSweepSessionBeadsAt(store.Store, sw, candidates, sweepTime))
}

func poolSessionBeadRuntimeRunning(bead beads.Bead, sp runtime.Provider, processNames []string) (bool, error) {
	if sp == nil {
		return false, fmt.Errorf("pool session runtime check: %w", runtime.ErrSessionNotFound)
	}
	name := strings.TrimSpace(bead.Metadata["session_name"])
	if name == "" {
		return false, fmt.Errorf("pool session runtime check missing session name: %w", runtime.ErrSessionNotFound)
	}
	// The sweep only needs provider-runtime/process presence, not attachment or
	// activity details. Process-name hints preserve the same false-negative
	// recovery used by worker observation without the heavier handle path.
	obs, err := runtime.ObserveLivenessWithError(sp, name, processNames)
	return obs.Running, err
}

// poolSessionBeadRuntimeRunningInfo is the session.Info sibling of
// poolSessionBeadRuntimeRunning; it reads the RAW session_name
// (Info.SessionNameMetadata) the same way the bead form does. Equivalence
// is structural: identical body over the same raw field.
func poolSessionBeadRuntimeRunningInfo(info sessionpkg.Info, sp runtime.Provider, processNames []string) (bool, error) {
	if sp == nil {
		return false, fmt.Errorf("pool session runtime check: %w", runtime.ErrSessionNotFound)
	}
	name := strings.TrimSpace(info.SessionNameMetadata)
	if name == "" {
		return false, fmt.Errorf("pool session runtime check missing session name: %w", runtime.ErrSessionNotFound)
	}
	obs, err := runtime.ObserveLivenessWithError(sp, name, processNames)
	return obs.Running, err
}

// pendingCreateClaimStillLeasedForSweepInfo keeps pending_create_claim
// protection aligned with the reconciler: start-in-flight claims stay protected
// for the provider-start lease, never-started creates get the longer queue
// lease, and stale claims stop blocking pool-slot recovery. It reads the typed
// session.Info via pendingCreateLeaseActiveInfo.
func pendingCreateClaimStillLeasedForSweepInfo(info sessionpkg.Info, startupTimeout time.Duration) bool {
	return pendingCreateLeaseActiveInfo(info, nil, startupTimeout)
}

// isStaleCreating mirrors staleCreatingState in session_reconcile.go without
// requiring a clock.Clock dependency. It prefers the per-attempt
// pending_create_started_at marker and falls back to CreatedAt for older beads
// so the sweep and reconciler agree about which in-flight create beads are
// still alive.
func isStaleCreating(bead beads.Bead) bool {
	now := time.Now()
	if started, ok := parseRFC3339Metadata(bead.Metadata["pending_create_started_at"]); ok {
		return !now.Before(started.Add(staleCreatingStateTimeout))
	}
	if bead.CreatedAt.IsZero() {
		return true
	}
	return !now.Before(bead.CreatedAt.Add(staleCreatingStateTimeout))
}

// isStaleCreatingInfo is the session.Info mirror of isStaleCreating.
func isStaleCreatingInfo(i sessionpkg.Info) bool {
	return isStaleCreatingInfoAt(i, time.Now())
}

// isStaleCreatingInfoAt is isStaleCreatingInfo at now.
func isStaleCreatingInfoAt(i sessionpkg.Info, now time.Time) bool {
	if started, ok := parseRFC3339Metadata(i.PendingCreateStartedAt); ok {
		return !now.Before(started.Add(staleCreatingStateTimeout))
	}
	if i.CreatedAt.IsZero() {
		return true
	}
	return !now.Before(i.CreatedAt.Add(staleCreatingStateTimeout))
}

// parseRFC3339Metadata parses an RFC3339 timestamp metadata value. A missing,
// zero, or unparseable value returns ok=false; the caller treats that as "no
// per-start marker present" so older beads (pre-creation_complete_at rollout)
// fall through to the default sweepable path rather than being protected
// indefinitely.
func parseRFC3339Metadata(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, false
	}
	if t.IsZero() {
		return time.Time{}, false
	}
	return t, true
}

// nudgeDispatchTick runs one supervisor-side nudge dispatch pass. Called
// from the main run loop on wake-socket signal and (belt-and-suspenders)
// at the end of each patrol tick so a missed wake doesn't strand a queue
// item past the patrol interval.
func (cr *CityRuntime) nudgeDispatchTick(_ context.Context) {
	if !nudgeDispatcherIsSupervisor(cr.cfg) {
		return
	}
	// Nudge ops route through the nudges accessor; the session snapshot it pairs
	// them with is loaded via the sessions accessor inside loadSessionBeadSnapshot.
	// Both collapse to the city store today.
	store := cr.nudgesBeadStore()
	if store.Store == nil {
		return
	}
	sessionBeads := cr.loadSessionBeadSnapshot()
	if sessionBeads == nil {
		return
	}
	if _, err := dispatchAllQueuedNudges(cr.cityPath, cr.cfg, store.Store, cr.sessionsBeadStore().Store, cr.sp, sessionBeads, cr.stderr); err != nil {
		fmt.Fprintf(cr.stderr, "%s: nudge dispatcher: %v\n", cr.logPrefix, err) //nolint:errcheck
	}
}

func (cr *CityRuntime) controlDispatcherTick(ctx context.Context) {
	if cr.legacySessionEntry("control_dispatcher_tick") {
		return
	}
	sw := cr.newSeatWork()
	// The control-dispatcher tick threads one city store as two roles at once:
	// the session-bead store the desired-state build creates and updates session
	// beads through (sessions — the build-fn's leading store param flows into
	// agentBuildParams.beadStore and the collectAllOpenSessionInfos "city" arm)
	// and the per-rig work tail (work). The session-sync and reconcile arms below
	// take the same sessions store. Split into the class accessors so a future
	// per-class backend routes each role independently; both collapse to the same
	// store today, so the tick is byte-identical.
	sessionsStore := cr.sessionsBeadStore()
	if sessionsStore.Store == nil || cr.sessionDrains == nil {
		return
	}

	filteredCfg := controlDispatcherOnlyConfig(cr.cfg)
	if filteredCfg == nil {
		return
	}

	cr.ensureManagedDoltPublishedForTick(ctx)

	sessionBeads := cr.loadSessionBeadSnapshot()
	tickTime := time.Now()
	wfcResult := buildDesiredStateWithSessionBeadsAt(
		cr.cityName,
		cr.cityPath,
		tickTime,
		tickTime,
		filteredCfg,
		cr.sp,
		sessionsStore.Store,
		cr.rigBeadStores(), // residency:allow — the open rig frame the demand build and session reconciler plan their census and demand legs over; resolves no bead
		sessionBeads,
		nil,
		cr.stderr,
	)
	desiredState := wfcResult.State
	cfgNames := configuredSessionNamesWithSnapshot(filteredCfg, cr.cityName, sessionBeads)
	_, updated := syncSessionBeadsWithSnapshotAndRigStores(
		cr.cityPath,
		cr.sessionsBeadStore(),
		sw,
		desiredState,
		cr.sp,
		cfgNames,
		filteredCfg,
		clock.Real{},
		cr.rec,
		cr.stderr,
		true,
		sessionBeads,
		nil,
	)
	// This targeted tick must include dynamically named pool sessions it just
	// materialized. configuredSessionNamesWithSnapshot intentionally contains
	// only named-session identities, so filtering by cfgNames alone leaves a new
	// dispatcher in start-pending forever. desiredState is already restricted to
	// control-dispatcher configs and is therefore the exact safe row domain.
	reconcileNames := make(map[string]bool, len(desiredState))
	for sessionName := range desiredState {
		reconcileNames[sessionName] = true
	}
	// Feed the reconciler a typed row feed filtered to that exact domain; its
	// carrier is the same rows-built snapshot shape the main tick uses.
	filteredRows := filterReconcileRowsByName(updated, reconcileNames)
	filteredSnap := newSessionBeadSnapshotFromReconcileRows(filteredRows)
	openInfos := filterSessionInfosByName(updated, reconcileNames)
	poolWorkBeads, poolWorkRefs := filterAssignedWorkBeadsForPoolDemand(filteredCfg, cr.cityPath, cr.cityBeadStore(), openInfos, wfcResult.AssignedWorkBeads, wfcResult.AssignedWorkStoreRefs)
	poolDecisionTime := time.Now()
	// The pass's park verdicts, decided once: the pool counts and the
	// reconciler's hold read the same set.
	parked := parkSeatsForResult(filteredCfg, openInfos, wfcResult, poolDecisionTime.UTC())
	poolDesired := retainScaleCheckPartialPoolDesired(
		filteredCfg,
		PoolDesiredCounts(computePoolDesiredStatesParkedAt(
			filteredCfg, poolWorkBeads, readyAssignedFlagsForBeads(wfcResult.ReadyAssigned, poolWorkBeads, poolWorkRefs), openInfos, wfcResult.ScaleCheckCounts, nil, poolDecisionTime, parked, nil)),
		filteredSnap,
		effectivePoolPartialRetentionTemplates(wfcResult),
	)
	if poolDesired == nil {
		poolDesired = make(map[string]int)
	}
	mergeNamedSessionDemand(poolDesired, wfcResult.NamedSessionDemand, filteredCfg)
	reconcileSessionBeadsAtPathWithNamedDemand(
		ctx,
		cr.cityPath,
		filteredRows,
		filteredSnap,
		desiredState,
		reconcileNames,
		filteredCfg,
		cr.sp,
		cr.sessionsBeadStore().Store,
		sw,
		cr.dops,
		nil,
		cr.rigBeadStores(), // residency:allow — the open rig frame the demand build and session reconciler plan their census and demand legs over; resolves no bead
		nil,                // control-dispatcher ticks only need ownership continuity, not main-tick assigned/ready snapshots
		cr.sessionDrains,
		cr.providerHealthGate,
		poolDesired,
		wfcResult.NamedSessionDemand,
		wfcResult.NamedSessionRoutedDemand,
		false, // storeQueryPartial: config-change path doesn't query work beads
		nil,   // workSet: not computed for config-change reconcile
		cr.cityName,
		cr.it,
		clock.Real{},
		cr.rec,
		cr.cfg.Session.StartupTimeoutDuration(),
		cr.cfg.Daemon.DriftDrainTimeoutDuration(),
		cr.stdout,
		cr.stderr,
		// The dispatcher's starts hit the same endpoints; without the guard
		// this path would bypass the capacity breaker.
		withEndpointCapacityGuard(cr.ensureEndpointCapacityGuard()),
		// No start-deferral memo: this run covers the control-dispatcher
		// rows only, and a completed run would replace the main tick's
		// record of deferred pool creates. The cost is that a
		// control-dispatcher create waiting on a start gate is not kept past
		// its lease; it rolls back as it did before the memo.
		withOnDeathGate(cr.onDeathGate()),
		withPrepareBudget(defaultStartPrepareBudget),
		withParkedSeats(parked),
	)
	cr.requestDeferredDrainFollowUpTick()
}

// healthBeadsProviderForPreflight is the default managed-Dolt health hook: the
// provider health ladder (healthBeadsProvider), bound to ctx so the caller's
// lifetime cancels it.
func healthBeadsProviderForPreflight(ctx context.Context, cityPath string) error {
	return healthBeadsProviderContext(ctx, cityPath, true)
}

// backgroundManagedDoltHealth adapts a context-aware health hook to the plain
// signature ensureManagedDoltPublishedForRuntime takes, for the construction-
// time preflight: no controller context exists yet, so it runs under
// context.Background().
func backgroundManagedDoltHealth(health func(context.Context, string) error) func(string) error {
	return func(cityPath string) error { return health(context.Background(), cityPath) }
}

// ensureManagedDoltPublishedForTick runs the managed-Dolt preflight for one
// caller (the tick, the startup pass, the control dispatcher or the orders
// lane). The preflight runs as a flight (managed_dolt_flight.go) under ctx, the
// caller's lifetime context, so shutdown cancels it; the caller waits for it at
// most managedDoltFlightWindow from the flight's start and then carries on,
// leaving the recover running. A caller that finds a flight already running
// joins it, so one city never has two recovers at once. The wait ends with ctx
// too, and a caller giving up on the recover never cancels it.
func (cr *CityRuntime) ensureManagedDoltPublishedForTick(ctx context.Context) {
	healthFn := cr.managedDoltHealth
	if healthFn == nil {
		healthFn = healthBeadsProviderForPreflight
	}
	ownedFn := cr.managedDoltOwned
	if ownedFn == nil {
		ownedFn = managedDoltLifecycleOwned
	}
	portFn := cr.managedDoltPort
	if portFn == nil {
		portFn = currentResolvableManagedDoltPort
	}
	if !managedDoltPreflightWanted(cr.cityPath, cr.stderr, cr.logPrefix, ownedFn, portFn) {
		return
	}
	flight := joinOrStartManagedDoltFlight(ctx, cr.cityPath, func(flightCtx context.Context) error {
		return cr.runManagedDoltPreflight(flightCtx, healthFn)
	})
	cr.awaitManagedDoltFlight(ctx, flight)
}

// runManagedDoltPreflight is the body of one managed-Dolt preflight flight: the
// health ladder under ctx, with a failure logged once by the flight's owner. A
// panic in the hook is recovered and logged by safeTick, so it ends the flight
// instead of the process.
func (cr *CityRuntime) runManagedDoltPreflight(ctx context.Context, healthFn func(context.Context, string) error) error {
	var err error
	cr.safeTick(func() {
		err = healthFn(ctx, cr.cityPath)
	}, "managed-dolt-preflight")
	if err != nil {
		fmt.Fprintf(cr.stderr, "%s: managed dolt health preflight: %v\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
	}
	return err
}

// awaitManagedDoltFlight waits for flight until managedDoltFlightWindow after
// it started, or until ctx ends. When the flight is still running at the
// window it logs that once for the flight, whichever caller notices first, and
// returns without canceling it; a caller whose own ctx ended logs nothing.
func (cr *CityRuntime) awaitManagedDoltFlight(ctx context.Context, flight *managedDoltFlight) {
	waitCtx, cancel := context.WithDeadline(ctx, flight.started.Add(managedDoltFlightWindow))
	defer cancel()
	if finished, _ := flight.wait(waitCtx); finished || ctx.Err() != nil {
		return
	}
	if flight.expiryLogged.CompareAndSwap(false, true) {
		fmt.Fprintf(cr.stderr, "%s: managed dolt preflight still running after %s; continuing without waiting for it\n", //nolint:errcheck // best-effort stderr
			cr.logPrefix, managedDoltFlightWindow)
	}
}

// managedDoltPreflightWanted reports whether the managed-Dolt preflight has
// anything to do: the city uses the bd store contract, its Dolt is owned by the
// lifecycle, and no resolvable port is published. An unreadable ownership state
// is logged and counts as nothing to do.
func managedDoltPreflightWanted(
	cityPath string,
	stderr io.Writer,
	logPrefix string,
	ownedFn func(string) (bool, error),
	portFn func(string) string,
) bool {
	if !cityUsesBdStoreContract(cityPath) {
		return false
	}
	owned, err := ownedFn(cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "%s: managed dolt ownership preflight: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
		return false
	}
	return owned && portFn(cityPath) == ""
}

func ensureManagedDoltPublishedForRuntime(
	cityPath string,
	stderr io.Writer,
	logPrefix string,
	healthFn func(string) error,
	ownedFn func(string) (bool, error),
	portFn func(string) string,
) {
	if !managedDoltPreflightWanted(cityPath, stderr, logPrefix, ownedFn, portFn) {
		return
	}
	if err := healthFn(cityPath); err != nil {
		fmt.Fprintf(stderr, "%s: managed dolt health preflight: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
	}
}

// syncBeadsAndUpdateIndex runs syncSessionBeads.
func (cr *CityRuntime) syncBeadsAndUpdateIndex(sw *SeatWork, desiredState map[string]TemplateParams, sessionBeads *sessionBeadSnapshot, recordPhase func(TraceSiteCode, string, time.Time, map[string]any)) *sessionBeadSnapshot {
	store := cr.sessionsBeadStore()
	cfgNames := configuredSessionNamesWithSnapshot(cr.cfg, cr.cityName, sessionBeads)
	_, updated := syncSessionBeadsWithSnapshotAndRigStores(
		cr.cityPath, store, sw, desiredState, cr.sp, cfgNames, cr.cfg, clock.Real{}, cr.rec, cr.stderr, cr.sessionDrains != nil, sessionBeads, recordPhase,
	)
	return updated
}

func traceSessionSnapshotFields(sessionBeads *sessionBeadSnapshot) map[string]any {
	if sessionBeads == nil {
		return nil
	}
	return map[string]any{
		"open_session_count": len(sessionBeads.OpenInfos()),
	}
}

func traceDesiredStateFields(result DesiredStateResult) map[string]any {
	return map[string]any{
		"desired_session_count":     len(result.State),
		"assigned_work_bead_count":  len(result.AssignedWorkBeads),
		"assigned_work_store_count": len(result.AssignedWorkStoreRefs),
		"store_query_partial":       result.StoreQueryPartial,
		"session_query_partial":     result.SessionQueryPartial,
	}
}

// cityBeadStore returns the bead store for this city, preferring the
// controllerState store over the standalone store.
func (cr *CityRuntime) cityBeadStore() beads.Store {
	if cr.cs != nil {
		return cr.cs.CityBeadStore()
	}
	cr.serviceStateMu.RLock()
	defer cr.serviceStateMu.RUnlock()
	return splitStrictWorkView(cr.standaloneCityStore)
}

func (cr *CityRuntime) rigBeadStores() map[string]beads.Store {
	if cr.cs != nil {
		stores := cr.cs.BeadStores()
		delete(stores, cr.cityName)
		return stores
	}
	cr.serviceStateMu.RLock()
	defer cr.serviceStateMu.RUnlock()
	return splitStrictWorkViews(cr.standaloneRigStores)
}

// setStandaloneStores publishes the standalone store handles under the lock
// cityBeadStore and rigBeadStores read them with. Background lanes (route
// recovery, completions, detached orphans) read them off the controller
// goroutine, so an unlocked swap on reload would race those reads. The rig
// map is replaced whole, never mutated in place.
func (cr *CityRuntime) setStandaloneStores(city beads.Store, rigs map[string]beads.Store) {
	cr.serviceStateMu.Lock()
	cr.standaloneCityStore = city
	cr.standaloneRigStores = rigs
	cr.standaloneRigGen++
	cr.serviceStateMu.Unlock()
}

func (cr *CityRuntime) loadSessionBeadSnapshot() *sessionBeadSnapshot {
	sessionBeads, _ := cr.loadSessionBeadSnapshotWithPartial()
	return sessionBeads
}

// loadTickSessionBeadSnapshot loads a tick's first session-bead snapshot. A
// poked tick reads it live, past the bead cache. A poke usually means another
// process changed something, and gc no longer installs the bd event hooks, so
// the cache over the city store learns about another process's write only from
// its own reconcile pass. That pass emits a cache snapshot event, which does
// not poke. Without this read, the session bead `gc session new` writes before
// it pokes stays invisible to the poked tick, and its deferred start waits for
// the next patrol tick.
//
// The live read costs one session-bead union (two store lists) per poked tick
// and nothing on any other tick. It also puts the fresh rows into the cache,
// so the tick's later snapshot loads see them without another store round
// trip. If the live read fails, the tick falls back to the cached snapshot
// it would have used anyway.
func (cr *CityRuntime) loadTickSessionBeadSnapshot(trigger string) *sessionBeadSnapshot {
	switch trigger {
	case "poke", "startup-poke":
	default:
		return cr.loadSessionBeadSnapshot()
	}
	store := cr.sessionsBeadStore()
	if store.Store == nil {
		return nil
	}
	sessionBeads, err := loadSessionBeadSnapshotLive(store.Store, true)
	if err == nil {
		cr.seedACPRoutes(sessionBeads)
		return sessionBeads
	}
	fmt.Fprintf(cr.stderr, "%s: loading session beads live for %s tick: %v (using cached snapshot)\n", cr.logPrefix, trigger, err) //nolint:errcheck
	return cr.loadSessionBeadSnapshot()
}

func (cr *CityRuntime) loadSessionBeadSnapshotWithPartial() (*sessionBeadSnapshot, bool) {
	// The session-bead snapshot is a sessions-class read, so route it through the
	// sessions accessor (identity to the city store today).
	store := cr.sessionsBeadStore()
	if store.Store == nil {
		return nil, false
	}
	sessionBeads, err := loadSessionBeadSnapshot(store.Store)
	if err != nil {
		fmt.Fprintf(cr.stderr, "%s: loading session beads: %v\n", cr.logPrefix, err) //nolint:errcheck
		return nil, true
	}
	cr.seedACPRoutes(sessionBeads)
	return sessionBeads, false
}

// acpRouteSeedKey identifies the inputs of the last ACP route seed.
// publishRuntimeConfig replaces cfg and sp together, so the config pointer
// also stands for the provider.
type acpRouteSeedKey struct {
	cfg         *config.City
	fingerprint string
}

// seedACPRoutes seeds the provider's ACP route table from a loaded session
// snapshot, so the routes the session beads name are registered after a
// restart, a provider swap, or an Unroute. Seeding only adds routes; it never
// removes one the beads no longer name. A snapshot with the same fingerprint
// under the same config already seeded the table, so a poke does not pay the
// config walk again.
func (cr *CityRuntime) seedACPRoutes(snapshot *sessionBeadSnapshot) {
	cfg, sp := cr.serviceProviderSnapshot()
	key := acpRouteSeedKey{cfg: cfg, fingerprint: sessionBeadSnapshotFingerprint(snapshot)}
	cr.acpRouteSeedMu.Lock()
	defer cr.acpRouteSeedMu.Unlock()
	if key.fingerprint != "" && key == cr.acpRouteSeed {
		return
	}
	seedACPRoutesFromSnapshot(sp, snapshot, cr.cityName, cfg)
	cr.acpRouteSeed = key
}

// filterSessionInfosByName selects the open sessions matched on the RAW
// session_name metadata (SessionNameMetadata), for the pool-demand path that reads
// typed Info fields. filterReconcileRowsByName is the ReconcileSession sibling the
// reconciler tick feed uses.
func filterSessionInfosByName(snapshot *sessionBeadSnapshot, names map[string]bool) []sessionpkg.Info {
	if snapshot == nil || len(names) == 0 {
		return nil
	}
	var filtered []sessionpkg.Info
	for _, info := range snapshot.OpenInfos() {
		if names[info.SessionNameMetadata] {
			filtered = append(filtered, info)
		}
	}
	return filtered
}

// filterReconcileRowsByName is the ReconcileSession mirror of
// filterSessionBeadsByName / filterSessionInfosByName: it selects the same open
// sessions (matched on the RAW session_name metadata) in the same order, as the
// typed row feed the config-change tick passes to the reconciler.
func filterReconcileRowsByName(snapshot *sessionBeadSnapshot, names map[string]bool) []sessionpkg.ReconcileSession {
	if snapshot == nil || len(names) == 0 {
		return nil
	}
	var filtered []sessionpkg.ReconcileSession
	for _, row := range snapshot.OpenForReconcile() {
		if names[row.Info.SessionNameMetadata] {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

func (cr *CityRuntime) buildDesiredState(sessionBeads *sessionBeadSnapshot, trace *sessionReconcilerTraceCycle) DesiredStateResult {
	// The desired-state build threads two store roles: the session-bead store the
	// build-fn's leading store param flows into (sessions — it becomes
	// agentBuildParams.beadStore, which creates and updates session beads, and the
	// collectAllOpenSessionInfos "city" arm) and the per-rig work tail. Split the
	// single city store into the class accessors so a future per-class backend
	// routes each role independently; both collapse to the same store today.
	sessionsStore := cr.sessionsBeadStore()
	var result DesiredStateResult
	if cr.buildFnWithSessionBeads != nil {
		result = cr.buildFnWithSessionBeads(cr.cfg, cr.sp, sessionsStore.Store, cr.rigBeadStores(), sessionBeads, trace) // residency:allow — the open rig frame the demand build and session reconciler plan their census and demand legs over; resolves no bead
	} else {
		result = cr.buildFn(cr.cfg, cr.sp, sessionsStore.Store)
	}
	// Emit here, at the FRESH build, rather than where the result is consumed:
	// loadDemandSnapshot reuses a cached result across stable patrol ticks, so a
	// consumer-side emission would replay an observation this tick never made.
	// This keeps the event one-for-one with the stderr line the same build
	// printed.
	emitControlDispatcherScopeGapEvents(cr.rec, cr.cityName, result.ControlDispatcherScopeGaps, time.Now())
	return result
}

// refreshDesiredState re-applies the session-bead overlay to an already-built
// desired state against a freshly loaded snapshot, so sessions that appeared
// during the build are not missed.
//
// The store param has the same role as buildDesiredState's: it becomes
// agentBuildParams.beadStore, which creates and updates session beads — the
// overlay realizes a dependency floor by minting a `type=session` bead through
// it. So it is the SESSIONS store, not the work store; on a relocated city the
// work store would take a session-class create the class binding never sees and
// the boot containment re-check names.
func (cr *CityRuntime) refreshDesiredState(result DesiredStateResult, sessionBeads *sessionBeadSnapshot) DesiredStateResult {
	return refreshDesiredStateWithSessionBeads(
		result,
		cr.cityName,
		cr.cityPath,
		cr.cfg,
		cr.sp,
		cr.sessionsBeadStore().Store,
		sessionBeads,
		cr.stderr,
	)
}

func (cr *CityRuntime) loadDemandSnapshot(
	sessionBeads *sessionBeadSnapshot,
	trace *sessionReconcilerTraceCycle,
	trigger string,
	configChanged bool,
) runtimeDemandSnapshot {
	sessionFingerprint := sessionBeadSnapshotFingerprint(sessionBeads)
	readyDemandFingerprint := ""
	refresh := cr.shouldRefreshDemandSnapshot(trigger, configChanged, sessionFingerprint)
	if !refresh && trigger == "patrol" && cr.demandSnapshotsEnabled() {
		readyDemandFingerprint = cr.readyDemandSnapshotFingerprint(trace)
		refresh = cr.demandSnapshot.readyDemandFingerprint != readyDemandFingerprint
	}
	if refresh {
		if trigger == "patrol" && cr.demandSnapshotsEnabled() {
			if readyDemandFingerprint == "" {
				readyDemandFingerprint = cr.readyDemandSnapshotFingerprint(trace)
			}
		} else if cr.demandSnapshot != nil {
			readyDemandFingerprint = cr.demandSnapshot.readyDemandFingerprint
		}
		result := cr.buildDesiredState(sessionBeads, trace)
		var openSessionInfos []sessionpkg.Info
		if sessionBeads != nil {
			openSessionInfos = sessionBeads.OpenInfos()
		}
		subPhaseStart := trace.demandNow()
		poolWorkBeads, poolWorkRefs := filterAssignedWorkBeadsForPoolDemand(cr.cfg, cr.cityPath, cr.cityBeadStore(), openSessionInfos, result.AssignedWorkBeads, result.AssignedWorkStoreRefs)
		poolDecisionTime := time.Now()
		result.PoolDesiredCounts = retainScaleCheckPartialPoolDesired(
			cr.cfg,
			PoolDesiredCounts(computePoolDesiredStatesParkedAt(
				cr.cfg, poolWorkBeads, readyAssignedFlagsForBeads(result.ReadyAssigned, poolWorkBeads, poolWorkRefs), openSessionInfos, result.ScaleCheckCounts, nil, poolDecisionTime,
				parkSeatsForResult(cr.cfg, openSessionInfos, result, poolDecisionTime.UTC()), trace)),
			sessionBeads,
			effectivePoolPartialRetentionTemplates(result),
		)
		if result.PoolDesiredCounts == nil {
			result.PoolDesiredCounts = make(map[string]int)
		}
		mergeNamedSessionDemand(result.PoolDesiredCounts, result.NamedSessionDemand, cr.cfg)
		recordDemandSubPhase(trace, "demand_snapshot.second_pool_compute", subPhaseStart, map[string]any{
			"pools":      len(result.PoolDesiredCounts),
			"work_beads": len(poolWorkBeads),
		})
		result.WorkSet = make(map[string]bool)
		cr.demandSnapshot = &runtimeDemandSnapshot{
			createdAt:              time.Now(),
			sessionFingerprint:     sessionFingerprint,
			readyDemandFingerprint: readyDemandFingerprint,
			result:                 result,
		}
	}
	if cr.demandSnapshot == nil {
		return runtimeDemandSnapshot{}
	}
	snapshot := *cr.demandSnapshot
	cr.installDemandSnapshotSideEffects(snapshot.result)
	return snapshot
}

func (cr *CityRuntime) shouldRefreshDemandSnapshot(
	trigger string,
	configChanged bool,
	sessionFingerprint string,
) bool {
	// Non-patrol triggers (config reloads and controller pokes — e.g. from
	// sling-dispatched work) always rebuild immediately; only patrol-cadence
	// re-evaluation is throttled below.
	if configChanged || trigger != "patrol" {
		return true
	}
	if cr.demandSnapshot == nil {
		return true
	}
	if cr.demandSnapshot.sessionFingerprint != sessionFingerprint {
		return true
	}
	maxAge := cr.demandSnapshotPatrolMaxAge()
	if maxAge <= 0 {
		return true
	}
	return time.Since(cr.demandSnapshot.createdAt) >= maxAge
}

// demandSnapshotPatrolMaxAge reports how long a cached demand snapshot may be
// reused across consecutive patrol ticks, or 0 when patrol must rebuild every
// tick. Non-patrol triggers bypass this entirely (see shouldRefreshDemandSnapshot).
func (cr *CityRuntime) demandSnapshotPatrolMaxAge() time.Duration {
	if cr.demandSnapshotsEnabled() {
		return runtimeDemandSnapshotBackstopMaxAge
	}
	// Snapshots are not event-backed. Without an event provider the cache
	// cannot be invalidated by routed-work events, so patrol must rebuild every
	// tick to stay responsive.
	if cr.cs == nil || cr.cs.EventProvider() == nil {
		return 0
	}
	// An event provider exists but a configured scale_check makes demand
	// non-event-backed, so it cannot ride the 30s cache. The control-dispatcher
	// does not poke the controller for scale_check-routed pool work (only sling
	// does), so that work is discovered by the next patrol scale_check rather
	// than by an immediate poke. Flooring the patrol re-eval cadence therefore
	// bounds discovery latency to scaleCheckDemandMinInterval and is a no-op
	// whenever patrol_interval >= that floor (e.g. the 30s default); it only
	// bites sub-second patrol_intervals, where it stops the probe subprocess
	// from running on every tick.
	return scaleCheckDemandMinInterval
}

// readyDemandSnapshotFingerprint hashes the ready sets of every store the
// demand probe reads, so a write anywhere in that set invalidates the cached
// demand snapshot instead of letting it be reused for up to its max age.
//
// "Every store the probe reads" is the load-bearing part, and it is now answered
// by the resolver: the legs are Plan(RoutedWork) narrowed to the RUNTIME plane —
// the identical leg set the routed-demand read itself consumes
// (routedWorkStoreCandidates). A fingerprint over a WIDER set than the read
// invalidates the cache for changes the read cannot see; a fingerprint over a
// NARROWER set licenses reuse of a snapshot that is already wrong. The old
// hand-rolled list was the second kind: it hashed the work store and the rigs
// and missed the graph binding where every routed step lives, so a step claimed
// there changed nothing it could see and the controller kept asserting demand
// for work already taken.
//
// The plane is what makes the check cheap. It used to issue one ReadyLive per
// store — remote work ledger, binding, every rig — so asking "may I reuse the
// cached demand?" cost several remote round trips on every patrol tick, to avoid
// recomputing something cheaper (ga-l7jdg).
//
// Read through the resolver's Walk executor rather than an enumeration: a leg
// read failure is HASHED rather than raised (a stable error must license reuse
// exactly as a stable read does, or a dark store rebuilds the snapshot every
// tick forever), so the visit never returns an error and the plan's per-leg
// policy has nothing to escalate.
func (cr *CityRuntime) readyDemandSnapshotFingerprint(trace *sessionReconcilerTraceCycle) string {
	h := fnv.New64a()
	cfg := cr.serviceConfigSnapshot()
	// The rig map is a constructor INPUT to the topology, not a residency answer
	// — it is filtered by the configured suspension frame and handed straight to
	// residencyTopology, which is what decides the legs. It stays on the
	// residency-boundary census (baselined) because the census counts every
	// consumer of a base enumerator, not only the wrong ones.
	rigs := cr.rigBeadStores()
	topo := cr.residencyTopology(servingRigStores(cfg, rigs, buildSuspendedRigPathsForCity(cfg, cr.cityPath)))
	plan, err := storeref.Plan(storeref.RoutedWork{}, topo)
	if err == nil {
		plan, err = storeref.Narrow(plan, storeref.PlaneRuntime)
	}
	if err != nil {
		// A refused city has no plan. Hash the refusal: it is stable while the
		// refusal stands, and every arm downstream already reports it loudly.
		_, _ = io.WriteString(h, "refused:")
		_, _ = io.WriteString(h, err.Error())
		return fmt.Sprintf("%x", h.Sum64())
	}
	// A leg whose live Ready just failed is not read again until the city's
	// live-read backoff lets it (demand_live_backoff.go): the skip hashes its
	// error, which holds for the backoff's window, as a stable failure does.
	backoff, patrol := demandLiveBackoffFor(cr.cityPath), demandPatrol(cfg)
	_, _ = storeref.Walk(plan, func(leg storeref.Leg) (bool, error) {
		ref := demandFingerprintRef(cr.cityName, leg.Ref)
		_, _ = io.WriteString(h, ref)
		_, _ = io.WriteString(h, "\x00")
		if leg.Store == nil {
			_, _ = io.WriteString(h, "<nil>")
			_, _ = io.WriteString(h, "\x00")
			return false, nil
		}
		start := trace.demandNow()
		ready, err := backoff.read(beads.PhysicalStoreKey(demandLabelKey(leg.Store)), demandLiveReadReady, patrol, func() ([]beads.Bead, error) {
			return beads.ReadyLive(leg.Store, beads.ReadyQuery{TierMode: beads.TierBoth})
		})
		// The record takes the leg's canonical label, not the spelling the hash
		// and log line use: the hash input must not change.
		recordDemandStoreRead(trace, demandStoreRead{point: demandReadPointFingerprint, leg: censusRef(cfg, leg.Ref, censusRefScoped), op: "ready", tier: demandReadTierLive}, start, len(ready), err)
		if err != nil {
			if !errors.Is(err, errDemandLiveReadBackedOff) { // the backoff logs its skip once per window
				log.Printf("readyDemandSnapshotFingerprint: store %s: %v", ref, err)
			}
			_, _ = io.WriteString(h, "error:")
			_, _ = io.WriteString(h, err.Error())
			_, _ = io.WriteString(h, "\x00")
			return false, nil
		}
		sort.Slice(ready, func(i, j int) bool {
			return ready[i].ID < ready[j].ID
		})
		for _, bead := range ready {
			writeReadyDemandFingerprintBead(h, bead)
		}
		return false, nil
	})
	return fmt.Sprintf("%x", h.Sum64())
}

// demandFingerprintRef spells a plan leg the way this fingerprint's log line
// always has.
func demandFingerprintRef(cityName string, ref storeref.StoreRef) string {
	switch {
	case ref == storeref.WorkRef:
		return cityName
	case storeref.IsClassRef(string(ref)):
		return string(ref)
	default:
		rig, _ := storeref.ScopeRigContext(string(ref))
		return rig
	}
}

func writeReadyDemandFingerprintBead(w io.Writer, bead beads.Bead) {
	_, _ = io.WriteString(w, bead.ID)
	_, _ = io.WriteString(w, "\x00")
	_, _ = io.WriteString(w, bead.Status)
	_, _ = io.WriteString(w, "\x00")
	_, _ = io.WriteString(w, bead.Type)
	_, _ = io.WriteString(w, "\x00")
	_, _ = io.WriteString(w, bead.Assignee)
	_, _ = io.WriteString(w, "\x00")
	_, _ = io.WriteString(w, bead.UpdatedAt.Format(time.RFC3339Nano))
	_, _ = io.WriteString(w, "\x00")
	for _, key := range []string{
		beadmeta.RoutedToMetadataKey,
		beadmeta.RunTargetMetadataKey,
		beadmeta.KindMetadataKey,
		beadmeta.FormulaContractMetadataKey,
	} {
		_, _ = io.WriteString(w, key)
		_, _ = io.WriteString(w, "\x00")
		_, _ = io.WriteString(w, bead.Metadata[key])
		_, _ = io.WriteString(w, "\x00")
	}
}

func (cr *CityRuntime) demandSnapshotsEnabled() bool {
	return cr.cs != nil && cr.cs.EventProvider() != nil && demandSnapshotDemandSourcesEventBacked(cr.cfg)
}

func demandSnapshotDemandSourcesEventBacked(cfg *config.City) bool {
	if cfg == nil {
		return false
	}
	for i := range cfg.Agents {
		if strings.TrimSpace(cfg.Agents[i].ScaleCheck) != "" {
			return false
		}
	}
	return true
}

func (cr *CityRuntime) installDemandSnapshotSideEffects(result DesiredStateResult) {
	autoSP, ok := cr.sp.(*sessionauto.Provider)
	if !ok {
		return
	}
	for _, tp := range result.State {
		if !tp.IsACP || strings.TrimSpace(tp.SessionName) == "" {
			continue
		}
		autoSP.RouteACP(tp.SessionName)
	}
}

// sessionBeadSnapshotFingerprint returns the snapshot's config-change cache key,
// computed from the raw beads at the store edge (session.SetFingerprint) and
// carried on the snapshot as a field. It hashes every open bead's ID + Status +
// Assignee + ALL metadata keys — a shape session.Info deliberately drops, which is
// why it must be computed at construction, not reconstructed here. An empty string is
// returned for a nil snapshot or one built without raw beads (which never reaches this
// getter — only store-loaded snapshots feed loadDemandSnapshot).
func sessionBeadSnapshotFingerprint(snapshot *sessionBeadSnapshot) string {
	if snapshot == nil {
		return ""
	}
	snapshot.mu.RLock()
	defer snapshot.mu.RUnlock()
	return snapshot.fingerprint
}

// rigStoreOpenFailure names one rig whose bead store could not be opened.
//
// The rig name is carried apart from the error rather than pre-formatted into
// it, because the callers report a dead rig differently on purpose — see
// openStandaloneRigStores — and a caller that had to strip another surface's
// prefix back off would be reporting under the wrong command's name.
type rigStoreOpenFailure struct {
	rig string
	err error
}

// openStandaloneRigStores opens the work store of every BOUND rig in rigs,
// returning them keyed by rig name plus the rigs that failed to open, in the
// order rigs lists them.
//
// It deliberately does NOT decide what a failure means, because the two callers
// disagree and both are right. The controller (buildStandaloneRigStores) warns
// and keeps supervising the rigs it could open: halting a whole city because one
// rig is unmounted is worse than running degraded, and the controller has an
// operator-visible log to say so. `gc ready` (readyRigLegStores) fails the whole
// query: its entire output is a JSON array with nowhere to say it is short.
//
// Nor does it decide WHICH rigs to open: the caller hands it the rig list. The
// controller hands it every configured rig; `gc ready` hands it only the
// serving frame (readyServingRigs).
//
// open is how each rig store is opened; see rigStoreOpener. At most parallelism
// opens run at once (fanout.Bounded): each open is a preflight subprocess and a
// round of schema probes, so a walk that opens rigs one after another makes its
// caller wait for the sum of them. A parallelism of 1 is that walk, unchanged —
// in order, on the caller's goroutine — which is what every caller except `gc
// ready` keeps (sequentialRigStoreOpens). Results land in per-rig slots and are
// assembled in rig order, so neither the map nor the failure list depends on
// which open finished first.
func openStandaloneRigStores(rigs []config.Rig, cityPath string, open rigStoreOpener, parallelism int) (map[string]beads.Store, []rigStoreOpenFailure) {
	bound := make([]config.Rig, 0, len(rigs))
	for _, rig := range rigs {
		// Unbound rigs (declared in city.toml but missing a
		// .gc/site.toml binding) have an empty rig.Path;
		// openStoreAtForCity would silently fall back to the city
		// scope, aliasing the rig store to the city store. Skip them
		// so supervisor-mode store maps match api_state.buildStores.
		if strings.TrimSpace(rig.Path) == "" {
			continue
		}
		bound = append(bound, rig)
	}
	if len(bound) == 0 {
		return nil, nil
	}
	opened := make([]beads.Store, len(bound))
	openErrs := make([]error, len(bound))
	fanout.Bounded(len(bound), parallelism, func(i int) {
		opened[i], openErrs[i] = open(bound[i].Path, cityPath)
	})
	stores := make(map[string]beads.Store, len(bound))
	var failures []rigStoreOpenFailure
	for i, rig := range bound {
		if openErrs[i] != nil {
			failures = append(failures, rigStoreOpenFailure{rig: rig.Name, err: openErrs[i]})
			continue
		}
		stores[rig.Name] = opened[i]
	}
	if len(stores) == 0 {
		return nil, failures
	}
	return stores, failures
}

// sequentialRigStoreOpens is the parallelism every rig-store walk but `gc
// ready`'s keeps: one open at a time, in config order, on the caller's
// goroutine. The controller's opens run on its reload path under
// CityRuntime.safeTick, and none of the other one-shot callers is on a claim's
// critical path.
const sequentialRigStoreOpens = 1

// cityRigs is cfg's configured rigs, or none for a nil cfg.
func cityRigs(cfg *config.City) []config.Rig {
	if cfg == nil {
		return nil
	}
	return cfg.Rigs
}

// rigStoreOpener opens the bead store of one rig of the city at cityPath.
type rigStoreOpener func(rigPath, cityPath string) (beads.Store, error)

// oneShotRigStoreOpener opens each rig store against the supplied cfg instead
// of reloading the city config inside every open. Only for short-lived
// processes whose cfg was loaded by this same invocation (same scoping as
// ensureBuiltinRuntimeAssetsForSuppliedConfig): a long-lived caller's cfg can
// be stale relative to disk, and the controller keeps its reload-per-open.
// That freshness is a caller convention, not something this function can
// check. A nil cfg is not an error: each open falls back to loading the city
// config itself, exactly like openStoreAtForCity.
func oneShotRigStoreOpener(cfg *config.City) rigStoreOpener {
	return func(rigPath, cityPath string) (beads.Store, error) {
		return openOneShotStoreAtForCityWithConfig(rigPath, cityPath, cfg)
	}
}

// buildStandaloneRigStores is the controller's rig-store opener: it warns and
// continues past rigs it cannot open, and every open re-resolves the city
// config from disk.
func buildStandaloneRigStores(cfg *config.City, cityPath string, stderr io.Writer) map[string]beads.Store {
	stores, failures := openStandaloneRigStores(cityRigs(cfg), cityPath, openStoreAtForCity, sequentialRigStoreOpens)
	return reportStandaloneRigStoreFailures(stores, failures, stderr)
}

// buildStandaloneRigStoresWithConfig is buildStandaloneRigStores for
// short-lived (one-shot CLI) processes only: the rig opens reuse cfg, which
// must have been freshly loaded by this invocation, instead of reloading the
// whole city config once per bound rig. See oneShotRigStoreOpener.
//
// residency:allow — the one-shot twin of buildStandaloneRigStores: it walks the
// same cfg.Rigs through the same openStandaloneRigStores enumeration and differs
// only in the opener it hands that walk, so it adds no store-enumeration logic.
func buildStandaloneRigStoresWithConfig(cfg *config.City, cityPath string, stderr io.Writer) map[string]beads.Store {
	stores, failures := openStandaloneRigStores(cityRigs(cfg), cityPath, oneShotRigStoreOpener(cfg), sequentialRigStoreOpens)
	return reportStandaloneRigStoreFailures(stores, failures, stderr)
}

// reportStandaloneRigStoreFailures prints the supervisor warning for each rig
// the open walk could not open and returns the stores it did open.
//
// residency:allow — pass-through of the map openStandaloneRigStores already
// built; it opens no store and consults no binding, namespace or leg order.
func reportStandaloneRigStoreFailures(stores map[string]beads.Store, failures []rigStoreOpenFailure, stderr io.Writer) map[string]beads.Store {
	for _, f := range failures {
		fmt.Fprintf(stderr, "gc supervisor: rig bead store %q: %v\n", f.rig, f.err) //nolint:errcheck // best-effort stderr
	}
	return stores
}

func (cr *CityRuntime) beginTraceCycle(trigger, detail string, sessionBeads *sessionBeadSnapshot) *sessionReconcilerTraceCycle {
	if cr.trace == nil {
		return nil
	}
	info := sessionReconcilerTraceCycleInfo{
		TickTrigger:    trigger,
		TriggerDetail:  detail,
		CityPath:       cr.cityPath,
		ConfigRevision: cr.configRev,
	}
	return cr.trace.beginCycle(info, cr.cfg, sessionBeads)
}

func (cr *CityRuntime) drainOutgoingOrderDispatcher(ctx context.Context, od orderDispatcher) {
	if od == nil {
		return
	}
	if od.drain(ctx) {
		return
	}
	cr.retiredOrderDispatchers = append(cr.retiredOrderDispatchers, od)
}

func (cr *CityRuntime) drainOrderDispatchers(ctx context.Context) {
	var retained []orderDispatcher
	if cr.od != nil && !cr.od.drain(ctx) {
		retained = append(retained, cr.od)
	}
	for _, od := range cr.retiredOrderDispatchers {
		if od == nil {
			continue
		}
		if !od.drain(ctx) {
			retained = append(retained, od)
		}
	}
	cr.retiredOrderDispatchers = retained
}

func orderShutdownDrainTimeout(total time.Duration) time.Duration {
	if total <= 0 {
		return 0
	}
	if total < reloadOrderDrainTimeout {
		return total
	}
	return reloadOrderDrainTimeout
}

func (cr *CityRuntime) recordPreservedShutdownTrace() {
	trace := cr.beginTraceCycle("shutdown", "preserve_sessions", nil)
	if trace == nil {
		return
	}
	trace.RecordOperation(TraceSiteLifecycleShutdownPreserveSessions, TraceReasonRetained, TraceOutcomeApplied, "", "", "", 0, traceRecordPayload{
		"city_path": cr.cityPath,
		"city_name": cr.cityName,
		"reason":    "supervisor_shutdown_preserve_mode",
	})
	trace.end(TraceCompletionCompleted, traceRecordPayload{
		"phase":     "shutdown",
		"mode":      "preserve_sessions",
		"city_name": cr.cityName,
		"reason":    "supervisor_shutdown_preserve_mode",
	})
}

// shutdown performs graceful two-pass agent shutdown for this city.
// Safe to call multiple times (e.g., from both panic recovery and
// normal shutdown) — only the first call takes effect.
func (cr *CityRuntime) shutdown() {
	cr.shutdownOnce.Do(func() {
		// The storage binding's engine is opened once per process and closed
		// once, at the very end of this one — deferred first so it runs last.
		//
		// Everything below still writes: the order drain, the city-stop sleep
		// reason, and the two-pass session stop all go through the session and
		// order classes, which on a split city are served from this binding.
		// Closing it any earlier turns those writes into errors against a closed
		// store, and the sleep reason an operator reads after `gc stop` is the
		// one that never lands. The defer is also what makes the close reach
		// BOTH exits: a shutdown that hands its sessions to the next supervisor
		// returns early, and it still has to hand over the database file — a
		// process that exits holding it leaves the successor's open racing this
		// one's.
		defer func() {
			// Stop naming these routes before closing them: a sweep that
			// resolved its bindings from a closed handle would answer every leg
			// with an error instead of falling back to the one-shot funnel.
			// Passing our OWN routes is what keeps this from dropping a
			// registration a live replacement already installed.
			unregisterResidencyRoutes(cr.cityPath, cr.storageRoutes)
			if err := cr.storageRoutes.close(); err != nil {
				fmt.Fprintf(cr.stderr, "%s: closing the storage binding: %v\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
			}
		}()
		asyncStartsDrained := cr.waitForAsyncStarts()
		cr.waitForAsyncStops()
		preserveSessions := cr.preserveSessionsShutdown.Load()
		if preserveSessions {
			cr.recordPreservedShutdownTrace()
		}
		if cr.trace != nil {
			_ = cr.trace.Close()
		}
		if cr.svc != nil {
			// Workspace-service proxies are process-group-bound, not preserved
			// agent sessions. Close them so the next supervisor can reacquire
			// their sockets and ports during re-adoption.
			if err := cr.svc.Close(); err != nil {
				fmt.Fprintf(cr.stderr, "%s: service shutdown: %v\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
			}
		}
		if preserveSessions {
			fmt.Fprintf(cr.stdout, "Preserving agent sessions for supervisor re-adoption.\n") //nolint:errcheck // best-effort stdout
			return
		}
		// Drain order dispatchers with a small cap before stopping sessions.
		// Use a fresh context because the tick ctx is already canceled at this
		// point, which would make drain a no-op. shutdown_timeout remains the
		// graceful session-stop budget; order drain does not silently halve it.
		// Orphaned tracking beads (if drain times out) are closed by
		// sweepOrphanedOrderTrackingRetry on next start.
		total := cr.cfg.Daemon.ShutdownTimeoutDuration()
		gracefulTimeout := total
		if cr.forceStopRequested() {
			gracefulTimeout = 0
		}
		// The orders lane owns the dispatchers. A normal shutdown runs after
		// run() has joined the lane, so the lock is free; a forced shutdown
		// can overlap a lane pass still running, and then skips the drain
		// rather than racing the lane or blocking on it.
		ordersLane := cr.ordersLaneOf()
		if ordersLane.passMu.TryLock() {
			if cr.od != nil || len(cr.retiredOrderDispatchers) > 0 {
				drainTimeout := orderShutdownDrainTimeout(total)
				if cr.forceStopRequested() {
					drainTimeout = 0
				}
				drainCtx, drainCancel := context.WithTimeout(context.Background(), drainTimeout)
				cr.drainOrderDispatchers(drainCtx)
				drainCancel()
			}
			ordersLane.passMu.Unlock()
		} else {
			fmt.Fprintf(cr.stderr, "%s: orders lane still running; skipping order dispatcher drain\n", cr.logPrefix) //nolint:errcheck // best-effort stderr
		}
		running, attested, listErr := runtime.ListRunningWithAttestation(cr.sp, "")
		if listErr != nil {
			if runtime.IsPartialListError(listErr) {
				fmt.Fprintf(cr.stderr, "%s: shutdown session listing partially failed; stopping %d visible agent(s): %v\n", cr.logPrefix, len(running), listErr) //nolint:errcheck // best-effort stderr
			} else {
				fmt.Fprintf(cr.stderr, "%s: shutdown session listing failed: %v\n", cr.logPrefix, listErr) //nolint:errcheck // best-effort stderr
			}
		}
		// sweepEnumerated tracks whether every stop pass this shutdown ran
		// actually listed the fleet. A failed ListRunning yields an empty
		// slice, so gracefulStopAll stops nothing — tearing the server down
		// after that would turn a transient listing error into an ungraceful
		// mass kill of sessions we never enumerated. Partial failures count
		// as not-enumerated too: we did not see the whole fleet, so we must
		// not kill-server on the strength of a subset.
		sweepEnumerated := listErr == nil
		store := cr.sessionsBeadStore()
		// A runtime that cannot enumerate its fleet (an exec pack whose list-running
		// is unsupported answers an empty inventory) would otherwise leave every
		// session this city started running past the stop. Also stop the city's
		// open sessions that a per-name probe reports running or cannot rule out
		// (gracefulStopAll reads those per name, not from the blind list), but
		// only when the listing answered: a runtime whose listing failed is
		// unreachable, and probing every row would only time out per row
		// (recordedSweepAllowed). Only a runtime that reached run() owns the
		// city's sessions: one discarded on an init failure leaves them for the
		// runtime that will adopt them. A forced shutdown still probes every
		// row (an unprobed row is a session left running past a stop that
		// reports success); the probes run wide, so a hung backend costs about
		// one op timeout. A row whose probe fails is stopped with the rest, in
		// an unknown state; the standalone stop leaves such a row and is not
		// confirmed instead (storeRecordedSweep). A store that cannot list the
		// city's sessions leaves the fleet unenumerated, as a failed runtime
		// listing does: the shutdown says so and keeps the server.
		//
		// Under a supervisor this shutdown runs inside stopManagedCity's
		// budget: shutdown_timeout, then 5 x shutdown_timeout once forced (30 s
		// in all by default). The budget is not grown for the names the sweep
		// adds. A shutdown that outlasts it (a hung backend's op timeout, or
		// a slow remote runtime with several sessions to stop) still stops
		// them, but the supervisor reports the city's stop as failed and
		// retires the bead provider while this shutdown may still be writing
		// session beads. A runtime that lists slowly reaches the same overrun
		// without the sweep.
		var recorded []string
		if cr.ownedCity.Load() && recordedSweepAllowed(cr.sp, attested, listErr) {
			var sweepErr error
			recorded, sweepErr = storeRecordedRunningOutside(setOf(running), sessionFrontDoor(store.Store), cr.sp, attested, "shutdown", cr.stderr)
			if sweepErr != nil {
				fmt.Fprintf(cr.stderr, "%s: shutdown could not read the city's recorded sessions, so sessions the runtime cannot list may still be running: %v\n", cr.logPrefix, sweepErr) //nolint:errcheck // best-effort stderr
				sweepEnumerated = false
			}
			running = append(running, recorded...)
		}
		markCityStopSessionSleepReason(sessionFrontDoor(store.Store), cr.stderr)
		gracefulStopAllWithForceSignal(running, setOf(recorded), cr.sp, gracefulTimeout, cr.rec, cr.cfg, store, cr.stdout, cr.stderr, cr.forceStopRequested)
		if !asyncStartsDrained && cr.forceStopRequested() {
			lateRunning, lateListErr := cr.sp.ListRunning("")
			if lateListErr != nil {
				sweepEnumerated = false
				if runtime.IsPartialListError(lateListErr) {
					fmt.Fprintf(cr.stderr, "%s: force shutdown late async-start listing partially failed; stopping %d visible agent(s): %v\n", cr.logPrefix, len(lateRunning), lateListErr) //nolint:errcheck // best-effort stderr
				} else {
					fmt.Fprintf(cr.stderr, "%s: force shutdown late async-start listing failed: %v\n", cr.logPrefix, lateListErr) //nolint:errcheck // best-effort stderr
				}
			}
			if len(lateRunning) > 0 {
				markCityStopSessionSleepReason(sessionFrontDoor(store.Store), cr.stderr)
				gracefulStopAllWithForceSignal(lateRunning, nil, cr.sp, 0, cr.rec, cr.cfg, store, cr.stdout, cr.stderr, cr.forceStopRequested)
			}
		}
		// The city's sessions are stopped, so its presence records no longer
		// hold its stores: retire them, and another city may start on those
		// stores at once rather than after the records expire. Not for a
		// runtime that never owned the city (it published none of its own),
		// a stop that could not list the fleet (sessions may still run), or a
		// forced stop (no time for store writes): those records expire.
		if cr.ownedCity.Load() && sweepEnumerated && !cr.forceStopRequested() {
			cr.retireCityPresence()
		}
		// With every enumerated session stopped, tear down the provider's
		// shared server, exactly like the standalone stop path (cmdStopBody
		// -> teardownServerForStop). Without this, a supervisor-managed stop
		// leaks the city's tmux server until someone kills it by hand
		// (#5175). Two guards keep the kill-server narrow:
		//   - ownedCity: only a runtime that reached run() owns this city.
		//     A discarded half-built runtime (adoption of an already-running
		//     city; a controller-lock/socket/token failure) calls shutdown()
		//     too, and must never kill the live owner's server.
		//   - sweepEnumerated: only tear down after a stop that actually
		//     listed the fleet, never on the empty slice a failed list leaves
		//     or over recorded sessions the shutdown could not read.
		// The preserve-sessions shutdown returned above, before the session
		// stops — preserved sessions live inside this server, so keeping it
		// up there is by design, not an omission.
		if cr.ownedCity.Load() && sweepEnumerated {
			teardownServerForStop(cr.sp, cr.stderr, fmt.Sprintf("%s: city '%s'", cr.logPrefix, cr.cityName))
		}
	})
}

// storeRecordedRunningOutside returns the names of the city's open (not
// closed) sessions that skip does not hold and that the provider reports
// running or cannot rule out. Stop paths stop only what the runtime lists;
// for a provider whose ListRunning cannot see the fleet this is the city's
// own record of what it started. A listing that was attested complete
// (attested, read around it by runtime.ListRunningWithAttestation: tmux,
// k8s, subprocess, acp, a v2-ready exec pack, a fully attested composite)
// returns nothing: its list already is the fleet, and
// probing every row of an attested runtime whose list just failed (a wedged
// tmux server) would add a timeout per row to a stop that must stay bounded.
// Callers also skip the sweep when an unattested runtime's listing failed
// (see recordedSweepAllowed).
//
// The recorded state is not trusted to say what is up: a session caught
// draining, or one recorded asleep whose sandbox survived, is as running as
// an awake one, so a per-name probe (stopProbeRunning, one provider op, in
// bounded parallel) decides, and a probe that fails keeps the name (unknown
// is not absent; the stop reports it as unknown). That holds only where the
// provider reports a failed probe (runtime.LivenessObserverWithError); on
// one that does not, or an exec pack that is not v2-ready
// (whose error-bearing read is its bool read with a nil error), a failed
// probe reads as not running, and the row is passed over like a stopped
// one. A session recorded creating is skipped: it is its start's to finish
// (shutdown waits for async starts first, and a standalone stop reaps one
// whose start died with its controller in stopInterruptedStartsForStop).
//
// A store that cannot list the city's sessions returns its error and no
// names: the sweep has not seen what the runtime cannot list, so the caller
// must not take the empty answer for nothing running. A front door with no
// store behind it has no record to read and returns nothing.
//
// Every candidate is probed, storeSweepMaxParallelProbes at a time, forced
// stop or not: a row left unprobed would be a session left running while the
// stop reports success.
//
// Callers hand found to gracefulStopAllWithForceSignal as knownUnlisted, so
// no stop-level probe reads these names again before their interrupt; the
// worker boundary's own reads of each name (inside the interrupt and the
// stop) remain.
func storeRecordedRunningOutside(skip map[string]bool, sessFront *sessionpkg.Store, sp runtime.Provider, attested bool, prefix string, stderr io.Writer) ([]string, error) {
	found, _, err := storeRecordedSweep(skip, sessFront, sp, attested, prefix, stderr)
	return found, err
}

// storeRecordedSweep is storeRecordedRunningOutside that also returns the
// subset of found whose probe failed (unknown, not known running), for a stop
// that must withhold success over a session it could not observe. The two
// stop paths treat an unknown row differently. The controller shutdown
// stops it with the rest (gracefulStopAllWithForceSignal stops a name in an
// unknown state without claiming a graceful exit). The standalone stop
// leaves it, reports it and is not confirmed, as doStopWithoutSuccess does
// for a configured name it cannot observe.
func storeRecordedSweep(skip map[string]bool, sessFront *sessionpkg.Store, sp runtime.Provider, attested bool, prefix string, stderr io.Writer) (found, unknown []string, err error) {
	if !sessFront.Backed() || sp == nil || attested {
		return nil, nil, nil
	}
	infos, err := sessFront.ListLabeledSessionInfosUnfiltered()
	if err != nil {
		return nil, nil, fmt.Errorf("listing the city's sessions: %w", err)
	}
	seen := make(map[string]bool)
	var candidates []string
	for _, info := range infos {
		name := strings.TrimSpace(info.SessionName)
		if name == "" || skip[name] || seen[name] || sessionMetadataStateInfo(info) == "creating" {
			continue
		}
		seen[name] = true
		candidates = append(candidates, name)
	}
	probed := probeNamesRunning(sp, candidates, storeSweepMaxParallelProbes)
	for _, name := range candidates {
		p := probed[name]
		if p.err != nil || p.running {
			found = append(found, name)
		}
		if p.err != nil {
			fmt.Fprintf(stderr, "%s: observing recorded session %s: %v\n", prefix, name, p.err) //nolint:errcheck // best-effort stderr
			unknown = append(unknown, name)
		}
	}
	return found, unknown, nil
}

// recordedSweepAllowed reports whether a stop should sweep the city's
// recorded sessions (storeRecordedRunningOutside), given the attestation
// and the error of the runtime listing the stop just made (both from
// runtime.ListRunningWithAttestation). The sweep is for a runtime whose
// listing answers but cannot see its fleet (an exec pack answering
// list-running with exit 2 reads as an empty, error-free inventory). A
// runtime whose listing failed is unreachable: its per-name probes fail the
// same way, after the provider's own timeout or retry window (a T3 bridge
// that is not running retries every call for seconds), every recorded row
// would read unknown and be stopped one at a time, and a bounded stop would
// run for minutes. Such a stop stops what it listed and reports the
// incomplete inventory, as it did before the sweep existed. A server that is
// absent counts as a failed listing here too: sessions do not outlive their
// server, so there is nothing for the sweep to find.
func recordedSweepAllowed(sp runtime.Provider, attested bool, listErr error) bool {
	return sp != nil && !attested && listErr == nil
}

func (cr *CityRuntime) preserveSessionsOnShutdown() {
	cr.preserveSessionsShutdown.Store(true)
}

func (cr *CityRuntime) forceStopRequested() bool {
	return cr != nil && cr.forceStopShutdown != nil && cr.forceStopShutdown.Load()
}

// adoptConfigRevision records rev as the configuration this runtime runs. A
// changed revision resets the claim-loop guard: the new config may have fixed
// what held claims were failing on.
func (cr *CityRuntime) adoptConfigRevision(rev string) {
	if rev != cr.configRev {
		cr.claimLoopGuardOf().configChanged()
		cr.claimStallGuardOf().configure(cr.cfg)
	}
	cr.configRev = rev
}
