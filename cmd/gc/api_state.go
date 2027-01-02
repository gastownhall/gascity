package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	beadsexec "github.com/gastownhall/gascity/internal/beads/exec"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/configedit"
	"github.com/gastownhall/gascity/internal/emergency"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/executionevent"
	"github.com/gastownhall/gascity/internal/extmsg"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/hooks"
	"github.com/gastownhall/gascity/internal/mail"
	"github.com/gastownhall/gascity/internal/orderdiscovery"
	"github.com/gastownhall/gascity/internal/orderdispatch"
	"github.com/gastownhall/gascity/internal/orders"
	"github.com/gastownhall/gascity/internal/packman"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/rig"
	"github.com/gastownhall/gascity/internal/rollout"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/ssrf"
	"github.com/gastownhall/gascity/internal/storeref"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/gastownhall/gascity/internal/usage"
	"github.com/gastownhall/gascity/internal/workspacesvc"
)

// The controller records a CachingStore's own notifications under one of two
// actors, by source (beads.ChangeSource). Both carry the cache's post-absorb
// snapshot, so both apply as snapshots (isCacheActor).
const (
	// cacheLocalActor stamps a write this process made through the cache. It
	// is a fact: the backing accepted the write.
	cacheLocalActor = "cache-local"
	// cacheReconcileActor stamps a change the cache inferred from a read: the
	// reconcile scan's diff or RefreshRow. A read can be stale, so its
	// bead.closed is re-read live before any durable effect.
	cacheReconcileActor = "cache-reconcile"
)

// controllerState implements api.State, api.StateMutator, and
// api.ConfigWriteSerializer (as a config transaction).
// Protected by an RWMutex for hot-reload: readers take RLock,
// the controller loop takes Lock when updating cfg/sp/stores.
type controllerState struct {
	mu sync.RWMutex
	// beadsQuiescent is set by the city runtime while the city is suspended
	// and has no running sessions: every cache this state owns then skips its
	// periodic reconcile, so nothing touches a store whose pair was retired.
	beadsQuiescent *atomic.Bool
	// storeWork counts the controller's store work in flight off the tick:
	// a committed close's completion fact and autoclose, the confirming read
	// of every other bead.closed, and autoclose sweep passes. A quiescent city
	// retires its bd pairs only once it is zero (enterBeadsQuiescenceIfDue):
	// work that passed its quiescence check before the city went quiescent is
	// still reading, and its next read would restart a pair retired under it.
	storeWork atomic.Int64
	// beadEventsApplied is the seq of the last event the bead event watcher
	// finished with, and beadEventWatcherLive is true while its tail runs
	// (startBeadEventWatcher). The quiescence retire waits until the watcher
	// has applied every event the log held (beadEventsPending).
	beadEventsApplied    atomic.Uint64
	beadEventWatcherLive atomic.Bool
	// suspendedRigs is the set of rigs the city runtime last saw suspended,
	// published every tick. A suspended rig's cache skips its periodic
	// reconcile from the next tick on, with no reload: any bd read restarts
	// the rig's retired proxy.
	suspendedRigs atomic.Pointer[map[string]bool]
	// laneHost is the conversation lane host the API's producer routes
	// reach; nil when no host was started (conversation_lane_api.go).
	laneHost atomic.Pointer[conversationLaneHost]

	// pendingPoke pokes the city runtime's pending-interaction lane; nil
	// when the lane is not running (pending_interaction_lane.go).
	pendingPoke atomic.Pointer[func(sessionID string)]
	cfg         *config.City
	// rawCfg is the raw (pre-expansion, site-bound) config snapshot captured
	// at the same generation as cfg. It is the basis the mutation gate uses
	// (Editor.UpdateAgent → AgentOrigin), cached here so provenance reads
	// (pack_derived on GET /agents) agree with the 409 gate without
	// re-parsing city.toml per request. Refreshed on every cfg swap; left
	// at its prior value if a refresh load fails so the read never falls
	// back to a nil-raw heuristic on a transient error.
	rawCfg        *config.City
	sp            runtime.Provider
	cacheCtx      context.Context
	beadStores    map[string]beads.Store
	rigStoresGen  uint64      // names beadStores for the store epoch; bumped wherever beadStores is replaced
	cityBeadStore beads.Store // city-level store for session beads
	// stores is the class handles over cityBeadStore and storageRoutes,
	// re-minted when they change (city_stores.go).
	stores storesEpochCache
	// storageRoutes is the opened non-work storage binding the city runtime
	// resolved at boot: a constructor input, written once in
	// newControllerStateWithRoutes and never reassigned, so reads are lock-free
	// by construction like version/startedAt. It has to arrive at construction
	// because the class-routed services below (cityMailProv, extmsgSvc) are
	// built from it there. Nil for every city that authors no [storage] section,
	// and for an API state built without a runtime — both route every class at
	// the work store.
	storageRoutes          *storageRoutes
	cityBeadsDiagnostic    *beads.BeadsDiagnostic
	cityMailProv           mail.Provider // city-level mail provider (all mail is city-scoped)
	eventProv              events.Provider
	usageSink              usage.Sink
	editor                 *configedit.Editor
	cityName               string
	cityPath               string
	version                string
	startedAt              time.Time
	storeMetadataSignature string
	ct                     crashTracker    // nil if crash tracking disabled
	wake                   *controllerWake // the controller's wake; nil when not wired (see wakeOf)
	pokeCh                 chan struct{}   // wakeOf's fallback when no wake is wired; triggers immediate reconciler tick
	controlDispatcherCh    chan struct{}   // wakeOf's fallback when no wake is wired; triggers the control-dispatcher-only reconcile
	configDirty            *atomic.Bool    // optional dirty flag shared with the reconciler reload path
	freshness              configFreshness // reloads and API config writes in progress, for ReadyWork and ActiveWorkStep
	services               workspacesvc.Registry
	extmsgSvc              *extmsg.Services
	adapterReg             *extmsg.AdapterRegistry
	maintenanceLoop        *supervisor.StoreMaintenanceLoop // nil when [maintenance.dolt] enabled=false
	updateMu               sync.Mutex                       // serializes rebuild+swap so stale reloads cannot overtake newer mutations
	// publishMu is the publication transaction. A runtime reload holds it
	// across its staleness check and swap; an API config mutation holds it
	// from snapshotting the config files through its write, validating
	// refresh, pending-revision mark and any rollback (mutateAndPoke). So a
	// reload can neither swap an older config over a mutation that refreshed
	// in between nor publish or cache a rejected write before its rollback,
	// and concurrent mutations cannot roll back over each other. Lock order:
	// configTransactionMu, then publishMu, then the configedit.Editor lock,
	// then updateMu, then mu.
	publishMu           sync.Mutex
	beadEventStartSeq   uint64
	beadEventStartSeqOK bool // false when LatestSeq errored at construction; 0+true = genuinely empty log

	// completionsDeltaIndex is the controller's warm completion-fact
	// idempotency record, shared by the tick delta pass and the close path
	// (emitCompletedFact: a bead.closed, a confirmed inferred close, the
	// autoclose sweep), so one close is one fact whichever path records it.
	// It is loaded from the journal once, then kept current by the same
	// journal feed that names the lane's roots; the close path's own keys stay
	// unconfirmed until that feed reads them back. The off-tick convergence
	// sweep holds its own inside its CompletionBackstop.
	completionsDeltaIndex executionevent.CompletedFactIndex

	// ledgerFeeds holds the journal feeds of this state's caches and the
	// scopes left on the re-scan (ledger_feed.go). Nil on a directly built
	// state, which tails nothing.
	ledgerFeeds *ledgerFeedSet

	// autocloseSweep backstops close-triggered autoclose; see autoclose_sweep.go.
	autocloseSweep     *autocloseSweep
	autocloseSweepOnce sync.Once

	// sessionList folds the bead event watcher's session-bead events into
	// session.created and session.closed; see session_list_events.go.
	sessionList     *session.ListTransitions
	sessionListOnce sync.Once

	// webhookInapplicableReports is the set of orders the webhook dispatch seam
	// has reported as inapplicable this controller boot. Every per-delivery
	// dispatcher shares it (controllerWebhookDispatcher.dispatcher), so a refused
	// order is announced once, not on every delivery and sender retry. The tick
	// loop's dispatcher keeps its own set: it never dispatches a webhook-trigger
	// order, the only kind this seam fires, so no order is in both.
	webhookInapplicableReports inapplicableReportSet

	// emergencyCh receives emergency.Record values from the gc emergency
	// subsystem. startEmergencyEventRelay drains this channel and mirrors
	// each record into the city event log as an emergency.signaled event.
	// Nil when the emergency relay is not configured.
	emergencyCh chan emergency.Record

	// True after an API config mutation refreshes controller state ahead of the
	// runtime reload loop. Runtime reloads from older revisions are ignored
	// until the loop observes and applies the same or a newer on-disk config.
	configMutationPending atomic.Bool
	pendingConfigRev      string

	// configTransactionMu fences multi-file config writes (API pack import
	// add/remove and rig provisioning) from their first file write through
	// controller publication. The runtime reload only TryLocks it around its
	// candidate load, so it never reads a half-written generation and its read
	// never waits behind a slow import. A transaction also holds publishMu for
	// its whole body, pack fetch or rig provisioning included, so a reload whose
	// candidate was read before the transaction began, and every other API
	// config edit, waits at publication until the transaction ends. That stall
	// is accepted: it is bounded by the transaction, and publication then
	// rejects a candidate the transaction's generation superseded. Lock order:
	// configTransactionMu, then publishMu, then the configedit.Editor lock,
	// then updateMu, then mu.
	configTransactionMu sync.Mutex

	// rolloutFlags is the boot-latched rollout-gate snapshot: written once in
	// newControllerState, never reassigned (reads are lock-free by construction,
	// like version/startedAt). The beads CAS gate is deliberately NOT re-resolved
	// on reload — a legacy writer racing a CAS writer inside one process is the
	// corruption it gates — so a divergent on-disk change surfaces as a
	// pending-restart notice via noteRolloutDrift rather than flipping mid-run.
	rolloutFlags rollout.Flags
	// nativeTransport is the boot-latched beads.native_transport snapshot:
	// written once in newControllerState, never reassigned — mirroring
	// rolloutFlags above. A mid-run city.toml edit changing this value takes
	// effect only at the next restart; it does not flip an already-open store.
	nativeTransport beads.NativeTransportMode
	// rolloutDriftMu guards rolloutDrift and rolloutDriftSig.
	rolloutDriftMu sync.Mutex
	// rolloutDrift holds a NoticePendingRestart when a reloaded config's beads
	// gate diverges from the boot latch (or resolves invalid); nil when
	// convergent (level-triggered: a later convergent reload clears it).
	rolloutDrift *rollout.Notice
	// rolloutDriftSig is the current drift signature, so noteRolloutDrift logs
	// one stderr line per transition (into drift, into an invalid on-disk value,
	// or back in sync) rather than one per reload. "" means in sync.
	rolloutDriftSig string
	// rolloutLogf, when non-nil, receives noteRolloutDrift's transition lines
	// (tests capture it); nil falls back to os.Stderr via rolloutWarnf.
	rolloutLogf func(format string, args ...any)
}

var controllerStateInitRigDirIfReady = initDirIfReady

var beadEventWatcherRetryDelay = time.Second

// newControllerStateOpenCityStore opens the city-level bead store for
// newControllerState. Test code can swap this to return an in-memory store
// and skip spawning managed dolt (~12s per call). The store is long-lived —
// the controller holds it for the process lifetime — so it keeps the beads
// library's daemon-sized project pool rather than the one-shot CLI cap.
var newControllerStateOpenCityStore = func(cityPath string, mode gate.Mode, nativeTransport beads.NativeTransportMode) (beads.StoreOpenResult, error) {
	return openStoreResultAtForCityWithMode(cityPath, cityPath, mode, true, true, &nativeTransport)
}

// controllerStateOpenRigStoreAtForCity routes controller rig stores through
// the same native-selection factory as direct city/rig store opens. Tests swap
// this seam to avoid opening real native Dolt handles.
var controllerStateOpenRigStoreAtForCity = beads.OpenStoreAtForCity

// controllerStateStoreCloseDelay gives handlers that already captured a store
// reference a short drain window before reload closes replaced backings.
var controllerStateStoreCloseDelay = 250 * time.Millisecond

type configMutationSnapshot struct {
	cityPath  string
	files     map[string][]byte
	existed   map[string]bool
	agentTree *fsys.TreeSnapshot
}

// newControllerState creates a controllerState with per-rig stores.
// BdStores are wrapped with CachingStore for in-memory reads. It takes the
// identity routing: every coordination class resolves at the work store. Use
// newControllerStateWithRoutes wherever a city runtime has already opened a
// storage binding — the class-routed services this constructor builds are built
// HERE, so routes that arrive afterwards arrive too late to route them.
func newControllerState(
	ctx context.Context,
	cfg *config.City,
	sp runtime.Provider,
	ep events.Provider,
	cityName, cityPath string,
) *controllerState {
	return newControllerStateWithRoutes(ctx, nil, cfg, sp, ep, cityName, cityPath)
}

// newControllerStateWithRoutes creates a controllerState serving the storage
// binding the city runtime resolved at boot.
//
// routes is taken as a parameter rather than installed afterwards because the
// mail provider and the external-messaging services are constructed inside this
// function, from the class resolvers, and a controllerState whose routes are
// assigned after construction builds both of them against the work store on a
// split city — the messaging class never reaches its binding at all. Passing the
// routes in also makes the field write-once at construction, which is what
// removes the unsynchronized second write the API's own RLock-guarded class
// accessors were racing.
func newControllerStateWithRoutes(
	ctx context.Context,
	routes *storageRoutes,
	cfg *config.City,
	sp runtime.Provider,
	ep events.Provider,
	cityName, cityPath string,
) *controllerState {
	if ctx == nil {
		ctx = context.Background()
	}
	tomlPath := filepath.Join(cityPath, "city.toml")
	// Captured before any cache primes, the binding's included, so the bead
	// event watcher replays whatever landed during the prime window.
	var beadEventStartSeq uint64
	var beadEventStartSeqOK bool
	if ep != nil {
		if seq, err := ep.LatestSeq(); err == nil {
			beadEventStartSeq = seq
			beadEventStartSeqOK = true
		}
	}
	// A split city's binding gets the CachingStore its work ledger has, before
	// the class-routed services below are built over it (class_store_cache.go).
	beadsQuiescent := new(atomic.Bool)
	// The binding's cache is built before the controller state it counts its
	// background reads on, so it reaches the state through this pointer, set
	// once the state exists. A read that starts before then (the async full
	// prime) stays uncounted for its whole duration; the retire's
	// stop-whenever-running convergence bounds that gap.
	var owner atomic.Pointer[controllerState]
	routes = routes.withControllerCache(ctx, ep, beads.JoinCachingStoreOptions(
		reconcileGateFor(beadsQuiescent),
		beads.WithStoreWork(func() func() {
			if cs := owner.Load(); cs != nil {
				return cs.beginStoreWork()
			}
			return func() {}
		}),
	))
	// Latch the rollout-gate snapshot ONCE from the boot config. A resolve error
	// (nil cfg or an out-of-enum config value) is warn-and-continue: the zero
	// Flags is degraded-safe (legacy paths), and this constructor returns no
	// error — mirroring the best-effort city-store warn below.
	rolloutFlags, rolloutErr := rollout.Resolve(cfg, rollout.ResolveOptions{})
	if rolloutErr != nil {
		fmt.Fprintf(os.Stderr, "api: rollout gates: %v (using zero Flags; legacy paths)\n", rolloutErr)
	}
	// Latch beads.native_transport ONCE from the boot config too, for the same
	// reason: a later city.toml edit must not flip an already-open store.
	nativeTransport := resolvedNativeTransportMode(cfg)
	cs := &controllerState{
		beadsQuiescent:      beadsQuiescent,
		cfg:                 cfg,
		sp:                  sp,
		cacheCtx:            ctx,
		storageRoutes:       routes,
		eventProv:           ep,
		usageSink:           usageSinkForCity(cfg, cityPath),
		editor:              configedit.NewEditor(fsys.OSFS{}, tomlPath),
		cityName:            cityName,
		cityPath:            cityPath,
		version:             version,
		startedAt:           time.Now(),
		adapterReg:          extmsg.NewAdapterRegistry(),
		beadEventStartSeq:   beadEventStartSeq,
		beadEventStartSeqOK: beadEventStartSeqOK,
		rolloutFlags:        rolloutFlags,
		nativeTransport:     nativeTransport,
	}
	owner.Store(cs)
	cs.ledgerFeeds = newLedgerFeedSet(cityPath, ledgerFeedHooks{
		work: cs.beginStoreWork,
		deferClose: func(id string) {
			sweep := cs.autocloseSweepOf()
			sweep.deferID(id, time.Now().Add(sweep.grace))
		},
	})
	registerLedgerFeedSet(ctx, cs.ledgerFeeds)
	// Boot-resolved rollout notices are retained on the Flags value; echo
	// them once at startup so an env override contradicting explicit config
	// (or an ignored invalid env value) is visible in the boot log, not only
	// to whoever thinks to run doctor.
	for _, n := range cs.rolloutFlags.Notices() {
		cs.rolloutWarnf("api: rollout: %s\n", n.Message)
	}
	cs.setSuspendedRigs(buildEffectiveSuspendedRigNames(cfg, loadSuspensionStateBestEffort(cityPath)))
	// native_transport="off" is this city's stores never opening natively, for
	// the life of the process; logged once at boot, matching the design's
	// "logged once at boot" requirement for the per-city kill switch.
	if cs.nativeTransport == beads.NativeTransportOff {
		fmt.Fprintf(os.Stderr, "api: beads.native_transport=\"off\": city %q will never open a native bead store; always BdStore\n", cityName)
	}
	cs.beadStores = cs.buildStores(cfg)
	cs.rigStoresGen++
	// Capture the initial raw config snapshot so provenance reads before the
	// first reload still use the gate's basis. nil is tolerated: RawConfig
	// lazily retries on the first read.
	cs.rawCfg = cs.loadRawSnapshot()
	// Open city-level store for session beads and mail (best-effort).
	if opened, err := newControllerStateOpenCityStore(cityPath, cs.rolloutFlags.BeadsConditionalWrites(), cs.nativeTransport); err != nil {
		fmt.Fprintf(os.Stderr, "api: city bead store: %v (session/mail endpoints disabled)\n", err)
	} else {
		store := opened.Store
		cs.cityBeadStore = wrapWithCachingStoreFeed(ctx, store, ep, true, cs.ledgerFeedRequest(cfg, ledgerFeedCityScope, cs.cityScopeGate()), cs.reconcileGate())
		cs.cityBeadsDiagnostic = diagnosticPtr(opened.Diagnostic)
		cs.cityMailProv = newCityMailProvider(cs.storageRoutes, cs.cityBeadStore, cfg, cityPath, ep)
		cs.extmsgSvc = newCityExtMsgServices(cs.storageRoutes, cs.cityBeadStore, cityPath)
	}
	cs.preflightConditionalWrites()
	cs.storeMetadataSignature = storeMetadataSignature(cityPath, cfg)
	return cs
}

// wrapWithCachingStore wraps store in an in-memory read cache. When
// backgroundRefresh is true the cache pre-primes active beads, fully primes
// and runs a continuous reconcile loop (the steady-state cost: one bd
// subprocess per cycle per scope). When false it does none of that: reads go
// to bd on demand. Suspended rigs pass false: they spawn no agents, so nothing
// writes locally, and gc must not touch a suspended scope at all — any bd read
// restarts its retired proxy and Dolt (gastownhall/gascity #1978 follow-up,
// #6561). The cache never tails a journal: wrapWithCachingStoreFeed builds
// one that does.
func wrapWithCachingStore(ctx context.Context, store beads.Store, ep events.Provider, backgroundRefresh bool, opts ...beads.CachingStoreOption) beads.Store {
	return wrapWithCachingStoreFeed(ctx, store, ep, backgroundRefresh, nil, opts...)
}

// wrapWithCachingStoreFeed is wrapWithCachingStore that also tails the
// scope's journal when feed asks for it and the scope can be tailed
// (attachLedgerFeed). The journal head is read before PrimeActive, so a
// mutation committed between the two is both primed and delivered, and the
// feed runs until the cache is stopped.
func wrapWithCachingStoreFeed(ctx context.Context, store beads.Store, ep events.Provider, backgroundRefresh bool, feed *ledgerFeedRequest, opts ...beads.CachingStoreOption) beads.Store {
	baseStore, policyStore, policyWrapped := unwrapBeadPolicyStore(store)
	if baseStore == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var recorder events.Recorder
	if ep != nil {
		recorder = ep
	}
	attached := attachLedgerFeed(ctx, feed, baseStore, backgroundRefresh)
	cs := beads.NewCachingStore(baseStore, attached.observe(cacheChangeRecorder(recorder)), opts...)
	if attached != nil {
		attached.bind(ctx, feed.set, cs)
	}
	// Pre-prime active beads synchronously (~1-2s, indexed queries).
	// Loads open + in_progress beads — enough for the startup path
	// (adoption, session snapshot, desired state) so the city can
	// reach "ready" without waiting for the full prime. A suspended rig
	// (no background refresh) is not primed at all: it is left cold, and
	// any read it does get goes to bd on demand.
	if backgroundRefresh {
		if err := cs.PrimeActive(); err != nil {
			log.Printf("caching-store: pre-prime failed: %v", err)
		}
	}
	// No cancellable ctx, or caller opted out of background refresh (suspended
	// rig): serve from the synchronous pre-prime only, no async prime/reconcile.
	if ctx.Done() == nil || !backgroundRefresh {
		if policyWrapped {
			return wrapStoreWithBeadPolicies(cs, policyStore.cfg)
		}
		return cs
	}
	// Full prime runs async — backfills remaining beads for List()
	// callers (convergence reconcile, sweep, API handlers).
	go primeThenStartReconciler(ctx, cs, os.Getenv("GC_AGENT"))
	attached.start(ctx)
	if policyWrapped {
		return wrapStoreWithBeadPolicies(cs, policyStore.cfg)
	}
	return cs
}

// primeThenStartReconciler runs the async full prime and then arms the
// watchdog reconciler. The reconciler starts even when the prime fails:
// its periodic full scan loads the same snapshot a successful prime
// would and promotes the cache to live, so a transient prime failure at
// startup heals on the next reconcile cycle. Without this, one failed
// prime left the store serving its PrimeActive-era snapshot for the
// life of the controller — kept fresh only by event-bus writes — so
// storage-level state created before a restart (e.g. routed pool work
// feeding scale-check demand) stayed invisible until something else
// touched the bead. Only shutdown (ctx canceled) skips the reconciler.
func primeThenStartReconciler(ctx context.Context, cs *beads.CachingStore, agentID string) {
	log.Printf("caching-store: priming ...")
	if err := cs.Prime(ctx); err != nil {
		log.Printf("caching-store: prime FAILED: %v (reads use bd subprocess until the reconciler converges)", err)
	}
	if ctx.Err() != nil {
		return
	}
	cs.StartReconciler(ctx, beads.WithStaggerAuto(), agentID)
}

// buildStores creates bead stores for each rig in cfg.
// Mail providers are NOT built here — all mail uses the city-level store.
// Does not read or write mutable cs fields (safe to call unlocked); reads
// the runtime suspension state file to gate per-rig cache refresh.
func (cs *controllerState) buildStores(cfg *config.City) map[string]beads.Store {
	suspState := loadSuspensionStateBestEffort(cs.cityPath)
	stores := make(map[string]beads.Store, len(cfg.Rigs))

	var sharedLegacyFileStore beads.Store
	var sharedLegacyCachedStore beads.Store
	if legacyFileStoreCity(cs.cityPath) {
		// Through the factory so the shared legacy store carries the
		// boot-latched conditional-writes stamp like every other store; a
		// direct open here left legacy-file cities silently unfenced.
		result, err := beads.OpenStoreAtForCity(cs.cacheCtx, beads.StoreOpenOptions{
			ScopeRoot:                   cs.cityPath,
			CityPath:                    cs.cityPath,
			Provider:                    "file",
			ConditionalWrites:           cs.rolloutFlags.BeadsConditionalWrites(),
			ConditionalWritesDefaulted:  conditionalWritesDefaultAuto(cs.rolloutFlags),
			NativeTransport:             cs.nativeTransport,
			OnConditionalWritesDegraded: conditionalWritesDegradedRecorder(cs.eventProv, cs.rolloutFlags, "city"),
			OpenFileStore: func() (beads.Store, error) {
				return openCompatibleFileStore(cs.cityPath, cs.cityPath)
			},
		})
		if err == nil {
			sharedLegacyFileStore = wrapStoreWithBeadPolicies(result.Store, cfg)
		} else {
			cs.rolloutWarnf("api: shared legacy file store: %v\n", err)
		}
	}

	for _, rig := range cfg.Rigs {
		// Unbound rigs (declared in city.toml but missing a .gc/site.toml
		// binding) have an empty rig.Path. resolveStoreScopeRoot would
		// alias them to the city scope, silently routing rig-scoped API
		// traffic to the city store. Skip them so the API reports no
		// store for the rig and operators notice the unbound state.
		if strings.TrimSpace(rig.Path) == "" {
			continue
		}
		scopeRoot := resolveStoreScopeRoot(cs.cityPath, rig.Path)
		scopeProvider := rawBeadsProviderForScope(scopeRoot, cs.cityPath)
		store := beads.Store(nil)
		if sharedLegacyFileStore != nil && scopeInLegacyFileStore(scopeRoot, scopeProvider) {
			// Legacy file mode aliases every rig to the same backing store, so
			// the cache handle must be shared too for immediate cross-rig reads.
			if sharedLegacyCachedStore == nil {
				sharedLegacyCachedStore = wrapWithCachingStore(cs.cacheCtx, sharedLegacyFileStore, cs.eventProv, true, cs.reconcileGate())
			}
			stores[rig.Name] = sharedLegacyCachedStore
			continue
		}
		store = cs.openRigStore(scopeProvider, rig.Name, scopeRoot, rig.EffectivePrefix(), cfg)
		feed := cs.ledgerFeedRequest(cfg, ledgerFeedRigScope(rig.Name), cs.rigScopeGate(rig.Name))
		stores[rig.Name] = wrapWithCachingStoreFeed(cs.cacheCtx, store, cs.eventProv, rigStoreBackgroundRefresh(suspState, rig), feed, cs.rigReconcileGate(rig.Name))
	}
	return stores
}

// legacyFileStoreCity reports whether the city at cityPath keeps its beads in
// one file store that predates scope-local roots, which buildStores hands
// every rig scope that scopeInLegacyFileStore names.
func legacyFileStoreCity(cityPath string) bool {
	return rawBeadsProviderForScope(cityPath, cityPath) == "file" && !fileStoreUsesScopedRoots(cityPath)
}

// scopeInLegacyFileStore reports whether the rig scope at scopeRoot, whose
// provider is scopeProvider, has no file store of its own, so that in a
// legacyFileStoreCity it shares the city's.
func scopeInLegacyFileStore(scopeRoot, scopeProvider string) bool {
	return scopeProvider == "file" && !scopeUsesFileStoreContract(scopeRoot)
}

// rigStoreBackgroundRefresh reports whether the controller should run
// the continuous cache refresh (async full prime + watchdog reconciler)
// for a rig's bead store. Suspended rigs skip it: they spawn no agents,
// so nothing writes locally and reconciling them every cycle is pure
// cost (gastownhall/gascity #1978 follow-up). Suspension here is the
// EFFECTIVE state — the runtime suspend/resume override layered over the
// rig's committable suspended_on_start default — not the deprecated raw
// [[rigs]] suspended field alone. Gating on the raw field misfires both
// ways: a rig resumed at runtime keeps refreshing only by accident of
// which config spelling it used, and a suspended_on_start rig never gets
// the skip at all.
func rigStoreBackgroundRefresh(suspState suspensionstate.State, rig config.Rig) bool {
	return !suspensionstate.EffectiveRigSuspended(suspState, rig.Name, rig.EffectiveSuspendedOnStart())
}

// reconcileGate is the CachingStoreOption every cache this state owns carries:
// it pauses the cache's periodic reconcile while the city is quiescent.
func (cs *controllerState) reconcileGate() beads.CachingStoreOption {
	return beads.JoinCachingStoreOptions(beads.WithReconcileGate(cs.cityScopeGate()), beads.WithStoreWork(cs.beginStoreWork))
}

// cityScopeGate admits store reads of the city scope: false while the city
// is quiescent. The city cache's reconcile and its journal feed share it.
func (cs *controllerState) cityScopeGate() func() bool {
	return quiescenceGate(cs.beadsQuiescent)
}

// rigScopeGate is cityScopeGate for one rig's scope: also false while that
// rig is suspended (suspendedRigs).
func (cs *controllerState) rigScopeGate(rigName string) func() bool {
	city := cs.cityScopeGate()
	return func() bool { return city() && !cs.rigSuspended(rigName) }
}

// reconcileGateFor pauses a cache's periodic reconcile while quiescent is set.
func reconcileGateFor(quiescent *atomic.Bool) beads.CachingStoreOption {
	return beads.WithReconcileGate(quiescenceGate(quiescent))
}

// quiescenceGate is false while quiescent is set. It is the one spelling of
// the quiescence gate: the city scope's (cityScopeGate) and that of a binding
// cache built before the controller state (reconcileGateFor).
func quiescenceGate(quiescent *atomic.Bool) func() bool {
	return func() bool { return quiescent == nil || !quiescent.Load() }
}

// rigReconcileGate is reconcileGate for one rig's cache: it also pauses while
// that rig is suspended (suspendedRigs).
func (cs *controllerState) rigReconcileGate(rigName string) beads.CachingStoreOption {
	return beads.JoinCachingStoreOptions(beads.WithReconcileGate(cs.rigScopeGate(rigName)), beads.WithStoreWork(cs.beginStoreWork))
}

// rigSuspended reports whether the city runtime last saw rigName suspended.
func (cs *controllerState) rigSuspended(rigName string) bool {
	if cs == nil {
		return false
	}
	rigs := cs.suspendedRigs.Load()
	return rigs != nil && (*rigs)[rigName]
}

// setSuspendedRigs publishes the rigs the city runtime sees suspended.
//
// It publishes a new set only when the set changed: the store epoch keys on
// the published pointer (city_stores.go), and the city runtime republishes
// every tick.
func (cs *controllerState) setSuspendedRigs(rigs map[string]bool) {
	if cs == nil {
		return
	}
	if current := cs.suspendedRigs.Load(); current != nil && sameSuspendedRigs(*current, rigs) {
		return
	}
	cs.suspendedRigs.Store(&rigs)
}

// sameSuspendedRigs reports whether a and b suspend the same rigs.
func sameSuspendedRigs(a, b map[string]bool) bool {
	count := func(m map[string]bool) int {
		n := 0
		for _, suspended := range m {
			if suspended {
				n++
			}
		}
		return n
	}
	if count(a) != count(b) {
		return false
	}
	for name, suspended := range a {
		if suspended && !b[name] {
			return false
		}
	}
	return true
}

// beginStoreWork counts one piece of store work as in flight (see storeWork)
// and returns the func that ends it.
func (cs *controllerState) beginStoreWork() (end func()) {
	cs.storeWork.Add(1)
	var once sync.Once
	return func() { once.Do(func() { cs.storeWork.Add(-1) }) }
}

// trackStoreWork wraps fn as store work counted from now, when it is
// dispatched, until it returns: a run queued just before the city goes
// quiescent holds the retire as much as one already reading.
func (cs *controllerState) trackStoreWork(fn func()) func() {
	end := cs.beginStoreWork()
	return func() {
		defer end()
		fn()
	}
}

// beadEventsPending reports whether the bead event watcher has yet to finish
// an event the log already holds: applying one can read the stores (the
// session-list confirmation read, a cache's event check, a close's effects).
// It is false while no watcher tail runs.
func (cs *controllerState) beadEventsPending() bool {
	if cs == nil || !cs.beadEventWatcherLive.Load() {
		return false
	}
	ep := cs.EventProvider()
	if ep == nil {
		return false
	}
	head, err := ep.LatestSeq()
	if err != nil {
		return true
	}
	return cs.beadEventsApplied.Load() < head
}

// storeWorkInFlight reports whether any store work is in flight.
func (cs *controllerState) storeWorkInFlight() bool {
	return cs != nil && cs.storeWork.Load() > 0
}

// storesQuiescent reports whether the city is quiescent (see beadsQuiescent):
// its stores take no read until it resumes.
func (cs *controllerState) storesQuiescent() bool {
	return cs != nil && cs.beadsQuiescent != nil && cs.beadsQuiescent.Load()
}

// setBeadsQuiescent records whether the city is quiescent (suspended, with no
// running sessions). See beadsQuiescent.
func (cs *controllerState) setBeadsQuiescent(quiescent bool) {
	if cs == nil || cs.beadsQuiescent == nil {
		return
	}
	cs.beadsQuiescent.Store(quiescent)
}

// openRigStore creates a bead store for a rig path using the given provider.
func (cs *controllerState) openRigStore(provider, rigName, rigPath, prefix string, cfg *config.City) beads.Store {
	scopeRoot := resolveStoreScopeRoot(cs.cityPath, rigPath)
	openExecStore := func() (beads.Store, error) {
		s := beadsexec.NewStore(strings.TrimPrefix(provider, "exec:"))
		env := gcExecStoreEnv(cs.cityPath, execStoreTarget{
			ScopeRoot: scopeRoot,
			ScopeKind: "rig",
			Prefix:    prefix,
			RigName:   rigName,
		}, provider)
		if execProviderNeedsScopedDoltStoreEnv(provider) {
			projected, err := bdRuntimeEnvForRigWithError(cs.cityPath, cfg, scopeRoot)
			if err != nil {
				return nil, fmt.Errorf("project rig store env %s: %w", scopeRoot, err)
			}
			copyExecProjectedBackendEnv(env, projected)
		}
		s.SetEnv(env)
		return s, nil
	}
	// One bd opener for both the fallback store and the proxied split store's
	// write leaf: a demotion must not change which store does the writing.
	openBd := func() (beads.Store, error) {
		return bdStoreForRig(scopeRoot, cs.cityPath, cfg, prefix), nil
	}
	result, err := controllerStateOpenRigStoreAtForCity(context.Background(), beads.StoreOpenOptions{
		ScopeRoot:                   scopeRoot,
		CityPath:                    cs.cityPath,
		Provider:                    provider,
		PreflightChecker:            newBeadsPreflightChecker(cs.cityPath, provider, cfg),
		ConditionalWrites:           cs.rolloutFlags.BeadsConditionalWrites(),
		ConditionalWritesDefaulted:  conditionalWritesDefaultAuto(cs.rolloutFlags),
		NativeTransport:             cs.nativeTransport,
		OnConditionalWritesDegraded: conditionalWritesDegradedRecorder(cs.eventProv, cs.rolloutFlags, "rig/"+rigName),
		// The controller holds a rig store for the process lifetime, which is
		// what decides both the project-pool shape and whether a finite-idle
		// proxy may host it at all.
		LongLived: true,
		OpenFileStore: func() (beads.Store, error) {
			store, err := openCompatibleFileStore(scopeRoot, cs.cityPath)
			if err != nil {
				return nil, fmt.Errorf("open file rig store %s: %w", scopeRoot, err)
			}
			return store, nil
		},
		OpenBdStore:      openBd,
		OpenProxiedStore: proxiedNativeStoreOpenerForScope(cs.cityPath, scopeRoot, cfg, openBd),
		OpenExecStore:    openExecStore,
		OpenNativeStore: func() (beads.Store, error) {
			env, err := nativeDoltOpenEnvForScope(cs.cityPath, cfg, scopeRoot)
			if err != nil {
				return nil, fmt.Errorf("project native rig store env %s: %w", scopeRoot, err)
			}
			// Reopen hook for the native read-path reconnect (see the matching
			// comment in main.go openStoreResultAtForCity): re-resolve the CURRENT
			// managed Dolt env on every reconnect so the controller's reconcile
			// scan / Get recovers a managed-Dolt hard-kill/rebind instead of
			// dialing the dead port for the whole retry budget.
			reopen := func(ctx context.Context) (beads.NativeStorage, error) {
				freshEnv, rerr := nativeDoltOpenEnvForScopeContext(ctx, cs.cityPath, cfg, scopeRoot)
				if rerr != nil {
					return nil, fmt.Errorf("re-resolve native rig store env %s: %w", scopeRoot, rerr)
				}
				return beads.OpenNativeStorage(ctx, scopeRoot, freshEnv)
			}
			return beads.OpenNativeDoltStoreAt(context.Background(), scopeRoot, env, beads.WithNativeReopen(reopen))
		},
	})
	if err != nil {
		return unavailableStore{err: fmt.Errorf("open rig store %s: %w", scopeRoot, err)}
	}
	return wrapStoreWithBeadPolicies(result.Store, cfg)
}

// startBeadEventWatcher subscribes to the event bus and feeds bead events
// to all CachingStore instances: the caches' own notifications and the
// events other gc processes record. The bd hooks that once forwarded agents'
// raw bd writes are gone; those writes reach the caches through the journal
// feed ([beads] ledger_feed, ledger_feed.go) or the reconcile re-scan.
// A failed Watch and a sequence that goes backwards are reported to the
// controller wake as event gaps: events may be missing. A broken tail is
// not: the watcher re-watches from the last seq it read, and the provider
// replays every retained event after it. Only a re-watch that fails, or a
// watcher that breaks before reading past its cursor, is a gap; both wait
// beadEventWatcherRetryDelay before the next watch.
//
// A log reset is not seen here. FileRecorder's watcher drops every event at
// or below the highest seq it has delivered (stepTail), so after a reset it
// delivers nothing until the new log passes the old head, and a re-watch from
// the cursor does the same. No gap is reported; a v2 router's indexes are
// refreshed only by the resync lane's backstop (v2ResyncInterval, 5m) until
// P3-7 adds provider-level reset detection.
//
// A city whose watcher does not start (no event provider, or a start cursor
// that will not resolve) gets no event feed at all. It reports one gap, so a
// v2 router resyncs once; after that only the resync lane's backstop
// (v2ResyncInterval, 5m) refreshes its indexes until P3-7 adds a
// patrol-cadence resync for a feedless city or refuses one. The legacy
// reconciler ignores the gap.
func (cs *controllerState) startBeadEventWatcher(ctx context.Context) {
	// The entry point has wired the wake by now; the journal feeds wake
	// through it from here on.
	cs.ledgerFeeds.setWake(cs.wakeOf())
	ep := cs.EventProvider()
	if ep == nil {
		cs.wakeOf().OnEventGap() // no feed
		return
	}
	// The crash-window gap this watcher cannot see — a durable bead.closed whose
	// best-effort execution.step_completed never landed, already below the
	// boot-time cursor — is repaired by the STARTUP completions sweep
	// (runCompletionsSweepLoop, due for backstopReasonStartup on its first poll),
	// not from here. This function starting the watcher is not an ordering edge
	// for that repair: the tail below consumes bead.created/updated/closed/deleted
	// and the repair emits only execution.step_completed, so producer and consumer
	// are disjoint. Reconciling inline instead cost the whole corpus, serially,
	// once per city on every fleet boot (ga-1e78j).
	seq := cs.beadEventStartSeq
	// A captured seq of 0 with OK=true means the log was genuinely empty at
	// construction — Watch(0) then replays exactly the prime-window events and
	// nothing more (nothing older is retained), which is the replay contract
	// this watcher exists for. Only when LatestSeq ERRORED at construction is 0
	// untrusted: Watch now treats afterSeq=0 as "replay the entire retained
	// history" (across archives), so re-resolve the head here and fail closed
	// (skip the watcher; the scale patrol still converges) rather than flood
	// the bead caches with the whole log.
	if !cs.beadEventStartSeqOK {
		latest, err := ep.LatestSeq()
		if err != nil {
			fmt.Fprintf(os.Stderr, "api: bead event watcher: start cursor unresolved (%v); skipping watcher\n", err)
			cs.wakeOf().OnEventGap() // no feed
			return
		}
		seq = latest
	}
	go func() {
		for {
			watcher, err := ep.Watch(ctx, seq)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				fmt.Fprintf(os.Stderr, "api: bead event watcher: watch from seq %d: %v\n", seq, err)
				cs.wakeOf().OnEventGap()
				select {
				case <-ctx.Done():
					return
				case <-time.After(beadEventWatcherRetryDelay):
					continue
				}
			}
			advanced := false // read past the cursor it watched from
			cs.beadEventsApplied.Store(seq)
			cs.beadEventWatcherLive.Store(true)
			for {
				evt, err := watcher.Next()
				if err != nil {
					cs.beadEventWatcherLive.Store(false)
					_ = watcher.Close()
					break
				}
				advanced = true
				if evt.Seq < seq {
					cs.wakeOf().OnEventGap() // the log went backwards
				}
				seq = evt.Seq
				switch evt.Type {
				case events.BeadCreated, events.BeadUpdated, events.BeadClosed, events.BeadDeleted:
					cs.applyBeadEventToStores(evt)
				}
				cs.beadEventsApplied.Store(evt.Seq)
			}
			if ctx.Err() != nil {
				return
			}
			if !advanced {
				cs.wakeOf().OnEventGap() // the tail broke at its cursor
				select {
				case <-ctx.Done():
					return
				case <-time.After(beadEventWatcherRetryDelay):
				}
			}
		}
	}()
}

// reconcileExecutionCompletions repairs graph.v2 completion facts from the
// authoritative graph store, over the WHOLE corpus, in ONE unbounded pass. It is
// safe to call at any time, because ReconcileCompleted uses the event journal's
// exact fact as its idempotency record, so repeated passes do not duplicate
// lifecycle events.
//
// It is deliberately not on the tick. Walking every workflow root ever created,
// closed ones included, was 72.4s of a ~360s tick (ga-l7jdg); the tick runs
// reconcileExecutionCompletionsDelta instead.
//
// It is deliberately not on the BOOT path either, for the same reason at a
// larger scale: paying the whole corpus once per city, serially, dominated fleet
// boot (ga-1e78j). runCompletionsSweepLoop is the production caller-of-record —
// the chunked, resumable form of this exact pass, with the identical
// journal-keyed idempotency record, running off-tick and due for
// backstopReasonStartup on its first poll of every boot. This one-shot form is
// kept as the unbounded operator primitive: it has no production caller today,
// and is retained for tests and for a future diagnostic path that wants the
// whole corpus converged now rather than in chunks.
func (cs *controllerState) reconcileExecutionCompletions() {
	ep, graphStores := cs.completionReconcileInputs(reconcilePlane)
	if ep == nil {
		return
	}
	executionevent.ReconcileCompletedStores(ep, graphStores, "execution-reconcile")
}

// reconcileExecutionCompletionsDelta repairs completion facts for the roots the
// journal named since the last pass. With no named roots it reads nothing at
// all — neither the graph stores nor the journal — which is the steady tick.
//
// The idempotency record is kept WARM across ticks. Rebuilding it per pass was
// a full O(retained-history) journal read on every tick that named a root, which
// on maintainer-city is every tick: 69.7s of a 373s tick, paid to re-derive a
// set that had not changed (ga-l7jdg). The index is owned by this method — the
// tick goroutine is its only caller, and the off-tick sweep holds its own.
func (cs *controllerState) reconcileExecutionCompletionsDelta(rootIDs []string) int {
	if len(rootIDs) == 0 {
		return 0
	}
	ep, graphStores := cs.completionReconcileInputs(runtimePlane)
	if ep == nil {
		return 0
	}
	return cs.completionsDeltaIndex.ReconcileRoots(ep, graphStores, rootIDs, "execution-reconcile")
}

// completionReconcileInputs resolves the journal and the graph-store fan a
// completion lane reads, so the delta pass and the sweep can never disagree
// about which stores hold the execution DAG.
//
// The PLANE decides how wide that fan is. On the runtime plane it is the graph
// class store alone: the operator invariant (ga-l7jdg) is that city operations
// touch the infra/class binding only, and a work-ledger leg on the tick is a
// misrouting bug rather than a cost to amortize. resolveGraphStore already
// answers "the binding if the graph class is relocated, the city store
// otherwise", so the rule needs no special case for a single-store city — there,
// the work store IS the infra store.
//
// The reconcile plane keeps the whole fan, because converging the stores the
// runtime plane no longer reads is exactly what an off-tick convergence lane is
// for.
//
// The narrowing is a break after the first surviving leg, which is correct only
// because this list is BUILT graph-first. That coupling is the fragile part: a
// future edit that reorders the fan would silently hand the tick the city work
// store instead of the binding, and nothing here would notice. It is left as-is
// rather than defended with a second derivation of "which store serves the graph
// class", because a second derivation is the split-store bug class itself
// (#5125, #5127) — the durable fix is the same one the TODO below names.
//
// TODO(ga-l7jdg/ga-qdt5y): this narrowing belongs in the resolver, as a
// runtime-plane intent that cannot HAND a caller a ledger leg. It is expressed
// here rather than in Plan() because that is the S4 relevance-descriptor surface
// this slice was told not to grow.
func (cs *controllerState) completionReconcileInputs(plane storePlane) (events.Provider, []beads.GraphStore) {
	ep := cs.EventProvider()
	if ep == nil {
		return nil, nil
	}

	// Graph coordination may be relocated from the city work store, while
	// graph.v2 executions normally live in the individual rig work stores.
	// Scan both surfaces in stable order, collapsing wrappers first so aliases
	// are not scanned more than once.
	cs.mu.RLock()
	stores := []beads.Store{
		resolveGraphStore(cs.storageRoutes, cs.cityBeadStore, cs.cfg, cs.cityPath, cs.eventProv),
		// The city leg is a work leg (the split-strict gate's work view;
		// identity in production).
		splitStrictWorkView(cs.cityBeadStore),
	}
	// A suspended rig is not swept: it runs nothing, and a bd read restarts
	// its retired proxy and Dolt.
	suspendedRigs := buildEffectiveSuspendedRigNames(cs.cfg, loadSuspensionStateBestEffort(cs.cityPath))
	// On a split city a rig's workflow roots live in the binding (the S4
	// placement rule), which leads this list. A rig store is swept only while
	// it may still hold pre-S4 roots; once the rig is proven relic-free its
	// store holds only work and is not scanned.
	rigStores := make(map[string]beads.Store, len(cs.beadStores))
	for name, store := range cs.beadStores {
		if suspendedRigs[name] {
			continue
		}
		if splitRigGraphRelicFree(cs.storageRoutes, name) {
			continue
		}
		rigStores[name] = splitStrictWorkView(store)
	}
	cs.mu.RUnlock()

	rigNames := make([]string, 0, len(rigStores))
	for name := range rigStores {
		rigNames = append(rigNames, name)
	}
	sort.Strings(rigNames)
	for _, name := range rigNames {
		stores = append(stores, rigStores[name])
	}

	seen := make(map[uintptr]struct{}, len(stores))
	graphStores := make([]beads.GraphStore, 0, len(stores))
	for _, store := range stores {
		store = uncachedBeadStore(store)
		if store == nil {
			continue
		}
		if key, ok := storePointerKey(store); ok {
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
		}
		graphStores = append(graphStores, beads.GraphStore{Store: store})
		if plane == runtimePlane {
			// The graph store leads the list, so the first surviving leg IS the
			// class store this city serves the execution DAG from.
			break
		}
	}
	return ep, graphStores
}

// uncachedBeadStore peels the controller's policy/cache read layers so a
// recovery projection can inspect closed authoritative rows. The normal active
// cache prime need not include closed beads, and therefore cannot safely drive
// lifecycle gap repair.
func uncachedBeadStore(store beads.Store) beads.Store {
	for range 8 {
		if base, _, ok := unwrapBeadPolicyStore(store); ok {
			store = base
			continue
		}
		cached, ok := store.(*beads.CachingStore)
		if !ok || cached == nil || cached.Backing() == nil {
			return store
		}
		store = cached.Backing()
	}
	return store
}

// startMaintenanceLoop launches the periodic Dolt store maintenance
// loop when [maintenance.dolt] enabled=true in city.toml. When the
// section is omitted or enabled=false, this is a no-op — the caller
// invokes it unconditionally so startup stays flat.
func (cs *controllerState) startMaintenanceLoop(ctx context.Context) {
	cs.mu.RLock()
	cfg := cs.cfg
	store := cs.cityBeadStore
	cityPath := cs.cityPath
	mailProv := cs.cityMailProv
	cs.mu.RUnlock()
	if cfg == nil || !cfg.Maintenance.Dolt.Enabled {
		return
	}
	deps := supervisor.StoreMaintenanceLoopDeps{
		Cfg:               cfg.Maintenance.Dolt,
		Store:             store,
		CityPath:          cityPath,
		Recorder:          cs.eventProv,
		Stderr:            os.Stderr,
		Mail:              mailProv,
		LastRunAt:         supervisor.SeedLastRunAt(cs.eventProv),
		DiskFreeBytes:     doltContainerFreeBytesFunc,
		DiskMinFreeBytes:  doltDiskMinFreeBytes(),
		DiskWarnFreeBytes: doltDiskWarnFreeBytes(),
	}
	active := deps.OpenDoltOps != nil && deps.OpenDoltBackup != nil
	// Always log the loop's startup so operators can confirm initialization
	// (and its mode) from the supervisor log, not just the observe-only case.
	fmt.Fprintln(os.Stderr, maintenanceStartupLine(cfg.Maintenance.Dolt.IntervalOrDefault(), active)) //nolint:errcheck // best-effort stderr
	loop := supervisor.NewStoreMaintenanceLoop(deps)
	// Retain the handle so the API layer can expose
	// /v0/city/{city}/maintenance/* (status reads + manual trigger)
	// without a separate wiring path.
	cs.mu.Lock()
	cs.maintenanceLoop = loop
	cs.mu.Unlock()
	go loop.Run(ctx)
}

// maintenanceStartupLine formats the one-line banner emitted when the Dolt
// store-maintenance loop launches. It always reports the schedule interval
// and whether the loop is wired for real GC ("active") or only observing
// ("observe-only") so operators can confirm initialization from the log.
func maintenanceStartupLine(interval time.Duration, active bool) string {
	mode := "active"
	if !active {
		mode = "observe-only (snapshot and DOLT_GC not yet wired)"
	}
	return fmt.Sprintf("store-maintenance: loop started interval=%s mode=%s", interval, mode)
}

// beadCloseAutocloseDispatch controls how convoy/wisp/molecule autoclose are
// dispatched after a bead.closed event. Default launches a background goroutine
// (best-effort, non-blocking). Tests swap to a synchronous call for
// deterministic assertions.
var beadCloseAutocloseDispatch = func(fn func()) { go fn() }

func (cs *controllerState) applyBeadEventToStores(evt events.Event) {
	if len(evt.Payload) == 0 {
		return
	}
	// Route, autoclose, and poke under the same identity the caches apply the
	// payload under. A subject that names a different bead than the payload
	// would deliver one bead's snapshot to another bead's store and run
	// autoclose for the wrong bead, so such an event is dropped; the next
	// reconcile repairs whatever it would have refreshed.
	id, err := beads.BeadEventID(evt.Subject, evt.Payload)
	if err != nil {
		fmt.Fprintf(os.Stderr, "api: bead event watcher: dropping %s seq=%d: %v\n", evt.Type, evt.Seq, err) //nolint:errcheck // best-effort stderr
		return
	}
	evt.Subject = id
	wake := cs.wakeOf()
	cs.mu.RLock()
	stores := cs.beadEventStoresLocked(id)
	probe := cs.beadEventRelicProbeLocked(id)
	var storeRef string
	var route []storeref.StoreRef
	if evt.Type == events.BeadClosed {
		storeRef = cs.autocloseStoreRefLocked(evt.Subject)
		if probe.routes != nil {
			// Only a relic's close confirmation reads the route by ref.
			route = cs.beadEventRouteLocked(id)
		}
	}
	cs.mu.RUnlock()
	relic, residentProven := probe.residentStore(id)
	if residentProven {
		// A relic's events also belong to the binding that holds it. It is
		// ADDED to the prefix route, not substituted for it: a work bead that
		// reuses the relic's id (bd reuses ids) keeps its own cache and its own
		// autoclose, and each close is autoclosed in the store whose row it is.
		stores = withRelicStore(stores, relic)
	}

	// A cache event (either actor) carries a CachingStore's own post-absorb
	// snapshot, dependencies included, rather than a bd hook patch. Saying so
	// keeps the cache from reading its own emission as a coverage-unknown
	// payload and discarding the dependency and is_blocked state it just
	// installed, which fences the row out of the next reconcile pass and
	// re-emits forever (ga-yoix1).
	snapshot := isCacheActor(evt.Actor)
	for _, store := range stores {
		if cached, ok := store.(*beads.CachingStore); ok {
			// A relic's id is outside every namespace the binding cache
			// filters events on; its residence was just proved, so the event
			// is applied past that filter.
			if residentProven && sameBeadStore(store, relic) {
				cached.ApplyResidentEventSnapshot(evt.Type, evt.Payload)
				continue
			}
			// A class binding's out-of-process writers are one-shot CLIs, whose
			// emitter snapshots the row with its edges. Applied as a bd hook
			// patch, a snapshot of an edge-less row (no dependencies key, from
			// a binary that predates the explicit empty array) would drop the
			// row's edges and mark the whole cache's edge set incomplete.
			if snapshot || cs.storageRoutes.isBindingCache(cached) {
				cached.ApplyEventSnapshot(evt.Type, evt.Payload)
			} else {
				cached.ApplyEvent(evt.Type, evt.Payload)
			}
		}
	}
	wake.OnBeadEvent(evt, snapshot)
	cs.recordSessionListEvent(evt, id)
	// The reads after the cache application (autoclose) see the event's
	// stores as the split-strict test gate's views (identity in production).
	stores, relic = splitStrictEventStores(id, stores, relic)
	if evt.Type == events.BeadClosed && evt.Subject != "" && len(stores) > 0 {
		if evt.Actor == cacheLocalActor {
			owner := stores[0]
			if residentProven {
				owner = committedCloseOwner(stores, evt.Subject)
			}
			cs.applyCommittedClose(evt, owner, relicStoreRef(owner, relic, storeRef))
			return
		}
		beadCloseAutocloseDispatch(cs.trackStoreWork(func() { cs.applyInferredClose(evt, route, stores, storeRef, relic) }))
	}
}

// withRelicStore returns stores plus relic, the binding the residence probe
// proved holds the id, unless stores already holds it. Identity is physical
// (beads.SameStore): a class handle over the binding is the binding.
//
// residency:allow — appends the one owner the by-id residency plan proved to
// the watcher's prefix-route apply set; it resolves nothing itself.
func withRelicStore(stores []beads.Store, relic beads.Store) []beads.Store {
	for _, s := range stores {
		if beads.SameStore(s, relic) {
			return stores
		}
	}
	return append(append(make([]beads.Store, 0, len(stores)+1), stores...), relic)
}

// relicStoreRef is the autoclose store-ref for a close whose row lives in
// owner: the ID-only mode ("") relocated ids use when owner is the relic's
// binding, else the prefix route's own ref. Identity is physical
// (beads.SameStore), so a handle over the binding takes the ID-only mode too.
func relicStoreRef(owner, relic beads.Store, prefixRef string) string {
	if relic != nil && beads.SameStore(owner, relic) {
		return ""
	}
	return prefixRef
}

// committedCloseOwner picks, for a committed close of an id more than one
// store may hold (a relic and a work bead reusing its id), the store whose
// row reads closed, in the stores' order; stores[0] when none does or a read
// fails. stores must be non-empty.
func committedCloseOwner(stores []beads.Store, id string) beads.Store {
	for _, store := range stores {
		if b, err := beads.LiveFor(store).Get(id); err == nil && b.Status == "closed" {
			return store
		}
	}
	return stores[0]
}

// applyCommittedClose runs a committed bead.closed's durable effects: the
// completion fact, then autoclose. Only the controller's own cache write
// (actor cacheLocalActor) is a committed close: the backing accepted it, so
// its payload is trusted. The actor string itself is not authenticated: a
// writer that can append to the event log under that actor is trusted too,
// so this is hygiene against honest mistakes, not a trust boundary. Every
// other bead.closed takes applyInferredClose. Both effects read (the fact
// reads the run's root from the graph store), so a quiescent city runs
// neither yet: the sweep confirms the close after resume and records the
// fact then. That fact carries the actor of the pass that records it
// (autoclose-sweep, or execution-reconcile when the completions lane reaches
// the row first), not the writer's. A row that no longer reads closed by then, reopened or
// deleted, gets none: both passes record facts only for rows that read closed.
// The fact's read is store work (storeWork) from before the quiescence check,
// so a city that goes quiescent while it reads keeps its pairs until it ends.
func (cs *controllerState) applyCommittedClose(evt events.Event, store beads.Store, storeRef string) {
	defer cs.beginStoreWork()()
	if cs.deferIfQuiescent(evt.Subject) {
		return
	}
	if step, ok := beads.DecodeBeadEventPayload(evt.Payload); ok {
		cs.emitCompletedFact(step, evt.Actor)
	}
	cs.runBeadCloseAutoclose(evt.Subject, store, storeRef)
}

// applyInferredClose runs a bead.closed's durable effects only if a live read
// returns the row closed. It serves every actor but cacheLocalActor: a
// cache-reconcile close is inferred from a read that can be stale (the scan
// can evict an open row and synthesize its close, mc-zndi7.43, .56), and any
// other actor's close (a one-shot CLI emitter, a bd hook's `gc event emit`)
// is a claim anyone who can append to the event log could make. The
// fact derives from the live read, never from the payload. A row that is open
// or gone gets nothing. An unreadable row gets nothing yet: the autoclose
// sweep re-reads it, and the completions sweep backstops its fact. For a
// relic's id the read is the row that reads closed (liveCloseOwner).
func (cs *controllerState) applyInferredClose(evt events.Event, route []storeref.StoreRef, stores []beads.Store, storeRef string, relic beads.Store) {
	if cs.deferIfQuiescent(evt.Subject) {
		return
	}
	var epoch storeref.Stores
	if relic != nil {
		epoch = cs.Stores() // only the relic's CloseOwner plan reads it
	}
	store, live, err := liveCloseOwner(epoch, route, stores, evt.Subject, relic)
	switch confirmInferredClose(live, err) {
	case closeConfirmed:
		cs.emitCompletedFact(live, evt.Actor)
		finished := cs.beadCloseAutoclose(evt.Subject, store, relicStoreRef(store, relic, storeRef))()
		cs.autocloseSweepOf().settle(evt.Subject, finished, time.Now())
	case closeUnconfirmed:
		cs.autocloseSweepOf().settle(evt.Subject, false, time.Now())
	}
}

// deferIfQuiescent owes id's close to the sweep, reading nothing, when the city
// is quiescent, and reports whether it did. The close is settled unfinished, so
// a handled mark left by an earlier close of id cannot make the sweep skip it.
func (cs *controllerState) deferIfQuiescent(id string) bool {
	if !cs.storesQuiescent() {
		return false
	}
	cs.autocloseSweepOf().settle(id, false, time.Now())
	return true
}

// liveReadOwner reads id live from the store that holds it. stores is
// beadEventStoresLocked's answer: exactly the store whose configured prefix
// owns id, or, on the unconfigured fallback, every store, where the first
// that does not answer ErrNotFound holds the row. stores must be non-empty.
func liveReadOwner(stores []beads.Store, id string) (beads.Store, beads.Bead, error) {
	var err error
	for _, store := range stores {
		var b beads.Bead
		if b, err = beads.LiveFor(store).Get(id); !errors.Is(err, beads.ErrNotFound) {
			return store, b, err
		}
	}
	return stores[0], beads.Bead{}, err
}

// liveCloseOwner is liveReadOwner for the read that confirms a close of id.
// relic is the binding the residence probe added beside the prefix route
// (withRelicStore), nil when it added none. With a relic, two stores may hold
// a row under id (a work bead that reuses the relic's id), so the first row
// found need not be the one that closed: the owner is the first store whose
// row reads closed, as committedCloseOwner picks it for a committed close. A
// read that fails before one does is returned (the close is unconfirmed);
// when every store answers and no row reads closed, the first row found, or
// ErrNotFound, refutes it. stores must be non-empty.
//
// With a relic the probe is the epoch's CloseOwner plan: route, the event's
// prefix route by ref (beadEventRouteLocked), then the relic's binding, every
// leg read live through a federated leg (storeref.ResolveOwnerPreferring). Its
// owner is the epoch's store for a route leg, the store the event routed to,
// and the event's relic for the binding. Under the split-strict gate a
// physical binding is read as the epoch holds it, unviewed, as every epoch
// plan reads a relocated class. An empty route (the id's configured prefix
// names a rig with no open store) plans the relic alone. On a worker site
// whose every class is refused the epoch's binding is the refusing store
// (T7c), so a relic proven in the raw binding is no binding of the epoch and
// its close stays unconfirmed (TestLiveCloseOwnerFailsClosedOnAWorkerSite). A
// route or relic the epoch cannot name (a reload between the event's route
// and this read) leaves the close unconfirmed, for the sweep to re-read.
func liveCloseOwner(epoch storeref.Stores, route []storeref.StoreRef, stores []beads.Store, id string, relic beads.Store) (beads.Store, beads.Bead, error) {
	if relic == nil {
		return liveReadOwner(stores, id)
	}
	// The relic is the event's handle on the binding: under the split-strict
	// gate, its class view (splitStrictEventStores); the epoch names the
	// binding itself, so the view's front is what is matched.
	front, _ := storeref.Unview(splitStrictSeam, relic)
	var relicRef storeref.StoreRef
	ok := false
	for _, b := range epoch.Topology().Bindings {
		if beads.SameStore(b.Leg.Store, front) { // residency:allow — names the relic binding's ref by identity for the CloseOwner plan; reads nothing
			relicRef, ok = b.Leg.Ref, true
			break
		}
	}
	if !ok {
		return stores[0], beads.Bead{}, fmt.Errorf("confirming the close of %q: the relic's binding is not one of this epoch's", id)
	}
	plan, err := epoch.Plan(storeref.CloseOwner{ID: id, Route: route, Relic: relicRef})
	if err != nil {
		return stores[0], beads.Bead{}, fmt.Errorf("confirming the close of %q: %w", id, err)
	}
	owner, err := storeref.ResolveOwnerPreferring(plan, id, func(b beads.Bead) bool { return b.Status == "closed" })
	if err != nil {
		return stores[0], beads.Bead{}, err
	}
	if owner.Ref == relicRef {
		// The relic's close is run through the event's own handle on the
		// binding (relicStoreRef keys the ID-only mode on it).
		return relic, owner.Bead, nil
	}
	return owner.Store, owner.Bead, nil
}

// emitCompletedFact records step's execution.step_completed once per fact,
// through the delta pass's idempotency record, so a replayed or re-inferred
// close is not a second fact.
func (cs *controllerState) emitCompletedFact(step beads.Bead, actor string) {
	cs.completionsDeltaIndex.EmitCompleted(cs.closeRecorder(), cs.Stores().Graph(), step, actor)
}

func (cs *controllerState) closeRecorder() events.Recorder {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	if cs.eventProv != nil {
		return cs.eventProv
	}
	return events.Discard
}

// autocloseStoreRefLocked returns the storeRef string for the store that owns
// beadID. Called under cs.mu read lock.
// A relocated-class id falls through to "" on purpose: a storeRef names a work
// scope, and "" is the ID-only mode that a single-minter class prefix makes safe.
func (cs *controllerState) autocloseStoreRefLocked(beadID string) string {
	if cs.cfg == nil {
		return ""
	}
	cityPath := cs.cityPath
	cityName := loadedCityName(cs.cfg, cityPath)
	if prefix := config.EffectiveHQPrefix(cs.cfg); prefix != "" && strings.HasPrefix(beadID, prefix+"-") {
		return workflowStoreRefForDir(cityPath, cityPath, cityName, cs.cfg)
	}
	for _, rig := range cs.cfg.Rigs {
		if prefix := rig.EffectivePrefix(); prefix != "" && strings.HasPrefix(beadID, prefix+"-") {
			rigPath := rig.Path
			if !filepath.IsAbs(rigPath) {
				rigPath = filepath.Join(cityPath, rigPath)
			}
			return workflowStoreRefForDir(rigPath, cityPath, cityName, cs.cfg)
		}
	}
	return ""
}

// runBeadCloseAutoclose dispatches convoy/wisp/molecule autoclose for a closed
// bead via the controller's store. Replaces the shell on_close hook chain that
// spawned gc subprocesses per bead write (gastownhall/gascity#3248). The bead
// is marked handled only once the run has finished its reads (settle).
//
// A run the dispatcher starts once the city is quiescent reads nothing: a
// close that lands as the city drains (a stopped session's wisp) is owed to
// the sweep, which confirms it after resume. Read now, it would restart the
// bd pair the quiescent city just retired. The check is not atomic with the
// reads it guards: a suspend that lands after it still completes the run, as
// it does the row a sweep pass has in flight. So the run is store work
// (storeWork) from dispatch until it returns, and the quiescent city retires
// its pairs only once no such run is in flight.
func (cs *controllerState) runBeadCloseAutoclose(beadID string, store beads.Store, storeRef string) {
	run := cs.beadCloseAutoclose(beadID, store, storeRef)
	beadCloseAutocloseDispatch(cs.trackStoreWork(func() {
		if cs.deferIfQuiescent(beadID) {
			return
		}
		cs.autocloseSweepOf().settle(beadID, run(), time.Now())
	}))
}

// autocloseRefusalAttempts bounds the runs one trigger makes while a fenced
// close keeps being refused. Each refusal is a write that landed between the
// re-read and the close; past the bound the trigger is left to the sweep.
const autocloseRefusalAttempts = 3

// beadCloseAutoclose returns the convoy/wisp/molecule autoclose for a closed
// bead, for the caller to run or dispatch. The func reports whether the run
// finished: every read answered and no fenced close stayed refused. A refused
// close re-runs the whole decision (re-read, re-check, retry the conditional
// close), since the write that refused it may have changed the answer.
func (cs *controllerState) beadCloseAutoclose(beadID string, store beads.Store, storeRef string) func() bool {
	rec := events.Discard
	if cs.eventProv != nil {
		rec = cs.eventProv
	}
	// The just-closed bead is read from its owning store (store), but its
	// molecule and wisp GRAPH parents live in the graph-class store, so the
	// graph-root walks resolve through Stores().Graph() rather than assuming
	// co-residence with the closed bead. On a single-store city the graph
	// handle wraps the same store, so this is identity today.
	stores := cs.Stores()
	homes := cs.convoyAutocloseHomes(store, stores.Graph().Store)
	return func() bool {
		for attempt := 1; ; attempt++ {
			run := doConvoyAutocloseWith(store, stores, homes, rec, beadID, os.Stderr, os.Stderr)
			run.merge(doWispAutocloseWith(store, beadID, os.Stderr, stores))
			run.merge(doMoleculeAutocloseWith(store, storeRef, rec, beadID, os.Stderr, stores))
			if !run.refused || attempt >= autocloseRefusalAttempts {
				return run.finished()
			}
		}
	}
}

// convoyAutocloseHomes is where the convoy autoclose of a row closed in store
// finds the legacy children store does not hold on a split city: a work
// convoy's legacy children can be graph rows in the class binding (graph),
// counted too once every work child is terminal. A city that relocates
// nothing has no binding, so a single-store city reads exactly what it read
// before. (A class row's work-class parent is found through the epoch's
// Convoy(Parent) plan: doConvoyAutocloseWith.)
func (cs *controllerState) convoyAutocloseHomes(store, graph beads.Store) convoyAutocloseHomes {
	var homes convoyAutocloseHomes
	cs.mu.RLock()
	cityRaw := cs.cityBeadStore
	cs.mu.RUnlock()
	if graph != nil && !sameBeadStore(graph, cityRaw) && !sameBeadStore(graph, store) {
		homes.children = graph
	}
	return homes
}

// beadEventStores is beadEventStoresLocked plus the residence probe for a
// migrated id (beadEventRelicProbeLocked): the stores a bead event for id is
// applied to. It takes cs.mu itself and probes outside it.
//
// residency:allow — the event watcher's apply set (beadEventStoresLocked's
// prefix table) plus the binding the by-id residency plan proved holds the id.
func (cs *controllerState) beadEventStores(id string) []beads.Store {
	cs.mu.RLock()
	stores := cs.beadEventStoresLocked(id)
	probe := cs.beadEventRelicProbeLocked(id)
	cs.mu.RUnlock()
	if relic, ok := probe.residentStore(id); ok {
		return withRelicStore(stores, relic)
	}
	return stores
}

// beadEventRelicProbe is the residence probe a bead event for a work-shaped
// id takes on a city that relocates its infrastructure classes (R4).
//
// `gc storage migrate` carries infrastructure beads into the binding with
// their ORIGINAL ids, so on a migrated city an HQ- or rig-prefixed id can be
// resident in the binding — a "relic" — and its prefix names the wrong store.
// Routed by prefix alone, a relic's events reached only the work cache: the
// binding cache went stale until its rescan, and a close read the work store,
// missed, was refuted, and the relic molecule never autoclosed. Reserved ids
// (gcg-* and the other class namespaces) already route to the binding by
// prefix; this is the half for the ids a prefix cannot place.
//
// The probe is the by-id residency plan's binding half
// (byIDBindingOwnerForTopology), over the routes the controller opened at
// boot. A binding the boot census certified relic-free is not read at all, so
// a born-split city pays nothing; a migrated one pays one binding read per
// work-shaped event. The zero value probes nothing.
type beadEventRelicProbe struct {
	routes *storageRoutes
}

// beadEventRelicProbeLocked returns the probe a bead event for id needs, or
// the zero probe when it needs none: a city that relocates nothing, or an id
// inside a reserved class namespace. cs.mu must be held.
func (cs *controllerState) beadEventRelicProbeLocked(id string) beadEventRelicProbe {
	if id == "" || cs.storageRoutes == nil || len(cs.storageRoutes.stores) == 0 || bdIDIsClassReserved(id) { // residency:allow — reserved ids already route by prefix; this only decides whether to probe
		return beadEventRelicProbe{}
	}
	return beadEventRelicProbe{routes: cs.storageRoutes}
}

// residentStore reports the binding store that holds id, when the probe
// proves one does. A probe that cannot decide (a binding read that failed)
// keeps the prefix route: the event is not lost, the sweep re-reads a close,
// and the binding's rescan catches an update.
func (p beadEventRelicProbe) residentStore(id string) (beads.Store, bool) {
	if p.routes == nil {
		return nil, false
	}
	bindings, refused := residencyBindingsFromRoutes(p.routes)
	if refused != nil || len(bindings) == 0 {
		return nil, false
	}
	owner, ok, err := byIDBindingOwnerForTopology(claimRouteTopology(bindings, nil), id)
	if err != nil || !ok || owner.Store == nil {
		return nil, false
	}
	return owner.Store, true
}

// beadEventStoresLocked returns the stores a bead event for id is applied to:
// the store whose configured prefix owns id, or every store when no configured
// prefix does. id must already be canonical (see beads.BeadEventID). It does
// not probe residence; beadEventStores is the form that does.
func (cs *controllerState) beadEventStoresLocked(id string) []beads.Store {
	if id != "" && cs.cfg != nil {
		if store, _, _, known := cs.beadEventConfiguredStoreLocked(id); known {
			if store == nil {
				return nil
			}
			return []beads.Store{store}
		}
	}

	stores := make([]beads.Store, 0, len(cs.beadStores)+1)
	for _, s := range cs.beadStores {
		stores = append(stores, s)
	}
	if cs.cityBeadStore != nil {
		stores = append(stores, cs.cityBeadStore)
	}
	// The relocated binding is deliberately not part of this broadcast
	// (ga-s1ms9). An id-less payload carries nothing any cache can apply
	// (CachingStore.applyEvent drops a payload with no id), and the binding
	// cache's namespace filter drops an id no reserved namespace owns. The one
	// unowned id the binding can hold is a migrated relic, and the residence
	// probe (beadEventRelicProbeLocked) routes it there with its residence
	// proved, past that filter.
	return stores
}

// beadEventRouteLocked is beadEventStoresLocked's work route as refs of the
// epoch's legs, for the close confirmation (CloseOwner): the configured
// prefix's store (WorkRef for the HQ prefix, the rig's ref for a rig's), or,
// on the unconfigured fallback, every rig whose store is open, by name, then
// the city. A prefix that names an unopened rig, or a class namespace, is no
// work route: nil. The fallback's order is the rigs by name rather than the
// rig map's iteration order (which varied run to run), and an unopened rig's
// nil entry is not a leg: read, it panicked. cs.mu must be held.
func (cs *controllerState) beadEventRouteLocked(id string) []storeref.StoreRef {
	if id != "" && cs.cfg != nil {
		if store, ref, work, known := cs.beadEventConfiguredStoreLocked(id); known {
			if store == nil || !work {
				return nil
			}
			return []storeref.StoreRef{ref}
		}
	}
	names := make([]string, 0, len(cs.beadStores))
	for name, s := range cs.beadStores {
		if s != nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	route := make([]storeref.StoreRef, 0, len(names)+1)
	for _, name := range names {
		route = append(route, storeref.RigRef(name))
	}
	if cs.cityBeadStore != nil {
		route = append(route, storeref.WorkRef)
	}
	return route
}

// beadEventConfiguredStoreLocked is the store whose configured prefix owns
// id, with that prefix's ref: work reports a work store's prefix (the HQ's,
// ref WorkRef, or a rig's, its rig ref), not a class namespace's.
func (cs *controllerState) beadEventConfiguredStoreLocked(id string) (beads.Store, storeref.StoreRef, bool, bool) {
	// A configured prefix owns the id even when its store is not loaded: the
	// caller treats a (nil, true) result as "owned but absent here" and skips
	// the all-stores fallback, so nil stores are passed in as candidates.
	//
	// The candidate set is class-tagged: the city store under the HQ prefix is
	// the graph/sessions/mail/nudge/order class store, and each rig store under
	// its rig prefix is that rig's work-class store. On a single-store city these
	// all collapse to the same value, so the resolution is identical today; the
	// tagging marks where a future per-class backend would diverge. These read
	// the raw cs fields rather than the class accessors (graphBeadStore /
	// workBeadStores) because this runs under cs.mu and those accessors take the
	// same lock.
	//
	// The scan is a longest-prefix, namespace-only ("prefix-") match over the
	// configured prefixes, returning known=true when a configured prefix owns id
	// even if that prefix's store is not loaded (matchedStore stays nil). That
	// owned-but-unloaded signal is the call-site contract — the caller suppresses
	// the all-stores fallback on known — so the scan resolves against the
	// configured prefixes inline rather than each store's own IDPrefix.
	var matchedStore beads.Store
	var matchedRef storeref.StoreRef
	matchedWork := false
	matchedLen := -1
	match := func(prefix string, store beads.Store, ref storeref.StoreRef, work bool) {
		if prefix == "" || !strings.HasPrefix(id, prefix+"-") {
			return
		}
		if len(prefix) > matchedLen {
			matchedLen = len(prefix)
			matchedStore, matchedRef, matchedWork = store, ref, work
		}
	}
	match(config.EffectiveHQPrefix(cs.cfg), cs.cityBeadStore, storeref.WorkRef, true)
	for _, rig := range cs.cfg.Rigs {
		match(rig.EffectivePrefix(), cs.beadStores[rig.Name], storeref.RigRef(rig.Name), true)
	}
	// Relocated classes are candidates under every prefix they reserve; without
	// this a "gcg-*" close fell through to the broadcast and autoclose read an
	// arbitrary work store, and a nudge-queue ("gcnq-*") write never reached the
	// binding's cache. Gated on `relocated`, so single-store is unchanged.
	for _, class := range infraMigrationClasses {
		store, relocated := cs.storageRoutes.storeFor(coordclassFor(string(class)))
		if !relocated {
			continue
		}
		for _, prefix := range config.ReservedClassPrefixesFor(string(class)) { // residency:allow — extends this scan's configured-prefix table, not a probe
			match(prefix, store, "", false)
		}
	}
	return matchedStore, matchedRef, matchedWork, matchedLen >= 0
}

// update replaces the config, session provider, and reopens stores.
// Stores are built outside the lock to avoid blocking readers during I/O.
func (cs *controllerState) update(cfg *config.City, sp runtime.Provider) {
	cs.updateMu.Lock()
	defer cs.updateMu.Unlock()

	if !controllerStateStoreUpdateAllowed(cs) {
		return
	}

	// The beads CAS gate is boot-latched: a reload that would change it only
	// records a pending-restart notice, it does not flip the process mid-run.
	cs.noteRolloutDrift(cfg)

	// Build new stores outside the lock (may do file I/O / subprocess spawns).
	stores := cs.buildStores(cfg)
	storeSignature := storeMetadataSignature(cs.cityPath, cfg)
	// Capture the raw config from the same on-disk generation as cfg, outside
	// the lock (it does a TOML parse). nil signals "keep the prior snapshot".
	rawCfg := cs.loadRawSnapshot()
	// Recompute the usage sink so a changed [usage].provider takes effect on
	// reload instead of writing to the old sink until the controller restarts.
	usageSink := usageSinkForCity(cfg, cs.cityPath)
	// Reopen city-level store for session beads and mail.
	// Reopen carries the BOOT-latched mode: re-resolving from the (possibly
	// edited) on-disk config here would flip the city store's write
	// discipline mid-process while rig stores keep the boot mode.
	openedCityStore, err := newControllerStateOpenCityStore(cs.cityPath, cs.rolloutFlags.BeadsConditionalWrites(), cs.nativeTransport)
	if err != nil {
		fmt.Fprintf(os.Stderr, "api: city bead store reload: %v\n", err) //nolint:errcheck // best-effort stderr
	}
	cityStore := openedCityStore.Store
	cityBeadsDiagnostic := diagnosticPtr(openedCityStore.Diagnostic)
	var cityMailProv mail.Provider
	var extSvc *extmsg.Services
	if cityStore != nil {
		cityStore = wrapWithCachingStoreFeed(cs.cacheCtx, cityStore, cs.eventProv, true, cs.ledgerFeedRequest(cfg, ledgerFeedCityScope, cs.cityScopeGate()), cs.reconcileGate())
		cityMailProv = newCityMailProvider(cs.storageRoutes, cityStore, cfg, cs.cityPath, cs.eventProv)
		extSvc = newCityExtMsgServices(cs.storageRoutes, cityStore, cs.cityPath)
	}
	var cityCloseRequest beadStoreCloseRequest
	if cityStore != nil {
		key, _ := storePointerKey(cityStore)
		stopper, _ := beads.As[interface{ StopReconciler() }](cityStore)
		cityCloseRequest = newBeadStoreCloseRequest("city bead store", func() error { return closeBeadStoreHandle(cityStore) }, stopper, key)
	}
	storeCloseRequests := make(map[string]beadStoreCloseRequest, len(stores))
	for name, store := range stores {
		if store == nil {
			continue
		}
		key, _ := storePointerKey(store)
		stopper, _ := beads.As[interface{ StopReconciler() }](store)
		storeCloseRequests[name] = newBeadStoreCloseRequest(fmt.Sprintf("rig bead store %q", name), func() error { return closeBeadStoreHandle(store) }, stopper, key)
	}
	// closeUnpublished releases stores built for a swap that will not happen.
	// The city store is kept out of the rig requests so a rig entry sharing
	// its handle is closed once.
	closeUnpublished := func() {
		requests := []beadStoreCloseRequest{cityCloseRequest}
		requests = append(requests, replacedBeadStoreCloseRequests(nil, storeCloseRequests, map[string]beadStoreCloseRequest{"": cityCloseRequest})...)
		for _, request := range requests {
			request.run("unpublished")
		}
	}
	if !controllerStateStoreUpdateAllowed(cs) {
		closeUnpublished()
		return
	}

	// Swap under short critical section.
	var oldRigStores map[string]beads.Store
	var closeRequests []beadStoreCloseRequest
	cs.mu.Lock()
	if !controllerStateStoreUpdateAllowed(cs) {
		cs.mu.Unlock()
		closeUnpublished()
		return
	}
	cs.cfg = cfg
	if rawCfg != nil {
		cs.rawCfg = rawCfg
	}
	cs.sp = sp
	cs.usageSink = usageSink
	oldRigStores = cs.beadStores
	cs.beadStores = stores
	cs.rigStoresGen++ // the store epoch keys on it (city_stores.go)
	if cityStore != nil {
		oldCityStore := cs.cityBeadStore
		cs.cityBeadStore = cityStore
		cs.cityBeadsDiagnostic = cityBeadsDiagnostic
		cs.cityMailProv = cityMailProv
		cs.storeMetadataSignature = storeSignature
		if oldCityStore != nil && oldCityStore != cityStore {
			key, _ := storePointerKey(oldCityStore)
			stopper, _ := beads.As[interface{ StopReconciler() }](oldCityStore)
			request := newBeadStoreCloseRequest("city bead store", func() error { return closeBeadStoreHandle(oldCityStore) }, stopper, key)
			request.untrackRetiring = trackRetiringBeadStoreHandle(cs, request.reconciler)
			closeRequests = append(closeRequests, request)
		}
	}
	if extSvc != nil {
		cs.extmsgSvc = extSvc
	}
	retiredCloseRequests := make(map[string]beadStoreCloseRequest, len(oldRigStores))
	for name, store := range oldRigStores {
		if store == nil {
			continue
		}
		key, _ := storePointerKey(store)
		stopper, _ := beads.As[interface{ StopReconciler() }](store)
		retiredCloseRequests[name] = newBeadStoreCloseRequest(fmt.Sprintf("rig bead store %q", name), func() error { return closeBeadStoreHandle(store) }, stopper, key)
	}
	closeRequests = append(closeRequests, replacedBeadStoreCloseRequests(cs, retiredCloseRequests, storeCloseRequests)...)
	// Keep prior non-nil store/provider if reopen fails.
	cs.mu.Unlock()
	afterControllerStateStoreSwapForTest()
	for _, request := range closeRequests {
		request.schedule()
	}
}

// reopenRigStores replaces the controller's handles on the named rigs' bead
// stores with freshly opened ones and keeps every other rig's. A reload calls
// it for the rigs its bead lifecycle has just served again: each still holds
// the handle opened while its store could not serve, which can stay dead (an
// unavailableStore, or an exec store whose env names no Dolt server), and a
// reload reuses every handle while the city keeps its store topology and
// metadata.json (runtimeUpdateCanReuseCurrentStores).
//
// It reports whether it published a reopened handle. A rig whose reopened
// store does not answer a ping keeps its handle and is returned in failed,
// with why. The stores stay in this one body: a helper taking or returning
// one is a raw-store signature, which storeclass refuses.
func (cs *controllerState) reopenRigStores(names []string) (reopened bool, failed []unservedRig) {
	cs.updateMu.Lock()
	defer cs.updateMu.Unlock()
	if !controllerStateStoreUpdateAllowed(cs) {
		return false, nil
	}
	cs.mu.RLock()
	cfg := cs.cfg
	cs.mu.RUnlock()
	suspState := loadSuspensionStateBestEffort(cs.cityPath)
	opened := make(map[string]beads.Store, len(names))
	for _, scope := range cs.ownRigStoreScopes(cfg, names) {
		rig := scope.rig
		store := cs.openRigStore(scope.provider, rig.Name, scope.root, rig.EffectivePrefix(), cfg)
		if err := store.Ping(); err != nil {
			newBeadStoreCloseRequest(fmt.Sprintf("rig bead store %q", rig.Name), func() error { return closeBeadStoreHandle(store) }, nil, 0).run("unanswering")
			failed = append(failed, unservedRig{name: rig.Name, err: fmt.Errorf("its store did not reopen: %w", err)})
			continue
		}
		// Cached as buildStores caches it.
		feed := cs.ledgerFeedRequest(cfg, ledgerFeedRigScope(rig.Name), cs.rigScopeGate(rig.Name))
		opened[rig.Name] = wrapWithCachingStoreFeed(cs.cacheCtx, store, cs.eventProv, rigStoreBackgroundRefresh(suspState, rig), feed, cs.rigReconcileGate(rig.Name))
	}
	if len(opened) == 0 {
		return false, failed
	}
	cs.mu.Lock()
	if !controllerStateStoreUpdateAllowed(cs) {
		cs.mu.Unlock()
		for name, store := range opened {
			newBeadStoreCloseRequest(fmt.Sprintf("rig bead store %q", name), func() error { return closeBeadStoreHandle(store) }, nil, 0).run("unpublished")
		}
		return false, failed
	}
	stores := make(map[string]beads.Store, len(cs.beadStores)+len(opened))
	maps.Copy(stores, cs.beadStores)
	var retired []beadStoreCloseRequest
	for name, store := range opened {
		if old := stores[name]; old != nil {
			key, _ := storePointerKey(old)
			stopper, _ := beads.As[interface{ StopReconciler() }](old)
			request := newBeadStoreCloseRequest(fmt.Sprintf("rig bead store %q", name), func() error { return closeBeadStoreHandle(old) }, stopper, key)
			request.untrackRetiring = trackRetiringBeadStoreHandle(cs, request.reconciler)
			retired = append(retired, request)
		}
		stores[name] = store
	}
	cs.beadStores = stores
	cs.rigStoresGen++ // the store epoch keys on it (city_stores.go)
	cs.mu.Unlock()
	for _, request := range retired {
		request.schedule()
	}
	return true, failed
}

// rigStoreScope is a rig with the scope root and provider of its bead store.
type rigStoreScope struct {
	rig      config.Rig
	root     string
	provider string
}

// ownRigStoreScopes returns the store scopes of the rigs of cfg that names
// lists and that buildStores gives a store of their own: bound, and not
// sharing the city's legacy file store, whose handle every such rig shares.
func (cs *controllerState) ownRigStoreScopes(cfg *config.City, names []string) []rigStoreScope {
	legacyCity := legacyFileStoreCity(cs.cityPath)
	var scopes []rigStoreScope
	for _, rig := range rigsNamed(cfg, names) {
		if strings.TrimSpace(rig.Path) == "" {
			continue // unbound: it has no handle
		}
		root := resolveStoreScopeRoot(cs.cityPath, rig.Path)
		provider := rawBeadsProviderForScope(root, cs.cityPath)
		if legacyCity && scopeInLegacyFileStore(root, provider) {
			continue
		}
		scopes = append(scopes, rigStoreScope{rig: rig, root: root, provider: provider})
	}
	return scopes
}

// beadStoreCloseRequest closes one retired bead store handle. update builds
// it while cs.mu still holds the swap, so quiesce tracking covers the handle
// from the moment it stops being published, and schedules it after unlocking.
type beadStoreCloseRequest struct {
	label           string
	close           func() error
	reconciler      interface{ StopReconciler() }
	handleKey       uintptr
	untrackRetiring func()
}

// schedule closes the handle after controllerStateStoreCloseDelay, giving
// readers that loaded it before the swap time to finish.
func (r beadStoreCloseRequest) schedule() {
	if r.close == nil {
		return
	}
	if controllerStateStoreCloseDelay <= 0 {
		r.run("previous")
		return
	}
	time.AfterFunc(controllerStateStoreCloseDelay, func() { r.run("previous") })
}

func (r beadStoreCloseRequest) run(kind string) {
	if r.close == nil {
		return
	}
	if r.untrackRetiring != nil {
		defer r.untrackRetiring()
	}
	if err := r.close(); err != nil {
		log.Printf("api: close %s %s: %v", kind, r.label, err)
	}
}

// newBeadStoreCloseRequest retains the close and reconciler capabilities of
// one physical handle, without handing lifecycle code a bead store.
func newBeadStoreCloseRequest(label string, closeHandle func() error, reconciler interface{ StopReconciler() }, handleKey uintptr) beadStoreCloseRequest {
	return beadStoreCloseRequest{
		label:      label,
		close:      closeHandle,
		reconciler: reconciler,
		handleKey:  handleKey,
	}
}

func closeBeadStoreHandle(store beads.Store) error {
	if store == nil {
		return nil
	}
	if base, policy, ok := unwrapBeadPolicyStore(store); ok {
		if policy.borrowed {
			// The invocation memo owns the store and closes it at exit.
			return nil
		}
		return closeBeadStoreHandle(base)
	}
	if cached, ok := store.(*beads.CachingStore); ok {
		cached.StopReconciler()
		return closeBeadStoreHandle(cached.Backing())
	}
	closer, ok := store.(interface{ CloseStore() error })
	if !ok {
		return nil
	}
	return closer.CloseStore()
}

// replacedBeadStoreCloseRequests returns close requests for the rig stores in
// retired that kept does not hold, one per distinct handle.
func replacedBeadStoreCloseRequests(cs *controllerState, retired, kept map[string]beadStoreCloseRequest) []beadStoreCloseRequest {
	if len(retired) == 0 {
		return nil
	}
	requests := make([]beadStoreCloseRequest, 0, len(retired))
	keptKeys := make(map[uintptr]struct{}, len(kept))
	for _, request := range kept {
		if request.handleKey != 0 {
			keptKeys[request.handleKey] = struct{}{}
		}
	}
	closed := make(map[uintptr]struct{}, len(retired))
	for _, request := range retired {
		if key := request.handleKey; key != 0 {
			if _, reused := keptKeys[key]; reused {
				continue
			}
			if _, seen := closed[key]; seen {
				continue
			}
			closed[key] = struct{}{}
		}
		request.untrackRetiring = trackRetiringBeadStoreHandle(cs, request.reconciler)
		requests = append(requests, request)
	}
	return requests
}

func storePointerKey(store beads.Store) (uintptr, bool) {
	value := reflect.ValueOf(store)
	if !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() {
		return 0, false
	}
	return value.Pointer(), true
}

// updateFromRuntime publishes a runtime reload candidate to the API-visible
// snapshot. It reports false when the candidate is stale (a newer API mutation
// or on-disk config won while the reload was preparing it) and leaves the
// controller state untouched; the caller must then keep its own generation too.
func (cs *controllerState) updateFromRuntime(cfg *config.City, sp runtime.Provider, revision string) bool {
	cs.publishMu.Lock()
	defer cs.publishMu.Unlock()
	if cs.configMutationPending.Load() {
		matchesPending, stale := cs.runtimeUpdateStatusForPendingMutation(revision)
		if stale {
			return false
		}
		if matchesPending {
			if cs.runtimeUpdateDropsPendingRigs(cfg) {
				return false
			}
			if cs.runtimeUpdateCanReuseCurrentStores(cfg) {
				cs.updateConfigAndProviderOnly(cfg, sp)
				cs.clearConfigMutationPending()
				return true
			}
		}
	} else if cs.runtimeUpdateRevisionIsStale(revision) {
		return false
	}
	if cs.runtimeUpdateCanReuseCurrentStores(cfg) {
		cs.updateConfigAndProviderOnly(cfg, sp)
		cs.clearConfigMutationPending()
		return true
	}
	cs.update(cfg, sp)
	cs.clearConfigMutationPending()
	return true
}

// runtimeUpdateWouldBeAccepted is the read-only half of updateFromRuntime.
// Reload checks it before irreversible provider-swap work; updateFromRuntime
// repeats the check at publication to close races during that work.
func (cs *controllerState) runtimeUpdateWouldBeAccepted(cfg *config.City, revision string) bool {
	if cs.configMutationPending.Load() {
		matchesPending, stale := cs.runtimeUpdateStatusForPendingMutation(revision)
		if stale {
			return false
		}
		return !matchesPending || !cs.runtimeUpdateDropsPendingRigs(cfg)
	}
	return !cs.runtimeUpdateRevisionIsStale(revision)
}

func (cs *controllerState) updateConfigAndProviderOnly(cfg *config.City, sp runtime.Provider) {
	cs.updateMu.Lock()
	defer cs.updateMu.Unlock()

	// The beads CAS gate is boot-latched (see update).
	cs.noteRolloutDrift(cfg)

	// Recompute the usage sink so a changed [usage].provider takes effect even on
	// the store-reuse reload path.
	usageSink := usageSinkForCity(cfg, cs.cityPath)
	rawCfg := cs.loadRawSnapshot()
	cs.mu.Lock()
	cs.cfg = cfg
	if rawCfg != nil {
		cs.rawCfg = rawCfg
	}
	cs.sp = sp
	cs.usageSink = usageSink
	cs.mu.Unlock()
}

// noteRolloutDrift level-compares the effective beads.conditional_writes gate a
// reloaded config WOULD resolve to against the boot latch and records the
// divergence for operators. It NEVER re-latches the gate: changing the CAS
// discipline mid-process is the corruption being gated, so the on-disk change
// waits for a restart. Three level-triggered states, each logging one line per
// transition (not per reload):
//   - in sync: on-disk resolves to the boot value → drift cleared.
//   - drift: on-disk resolves to a different valid value → NoticePendingRestart
//     carrying the raw on-disk spelling; a restart would apply it.
//   - invalid: on-disk fails to resolve (an out-of-enum typo — config.Parse does
//     NOT enum-validate, internal/rollout does) → NoticePendingRestart noting the
//     value is invalid, because a restart would warn and fall back to legacy
//     (Off), so a previously recorded "restart to apply <X>" must not stand.
func (cs *controllerState) noteRolloutDrift(next *config.City) {
	boot := cs.rolloutFlags.BeadsConditionalWrites()
	raw := next.Beads.ConditionalWrites

	var (
		notice  *rollout.Notice
		sig     string // drift signature; "" means in sync
		logLine string
	)
	// Resolve ONLY the conditional_writes gate. next carries every [beads] key,
	// so an invalid SIBLING gate (e.g. a guarded_release typo) would fail
	// rollout.Resolve(next) and be misattributed here as a conditional_writes
	// failure — falsely flagging a valid conditional_writes as invalid on
	// reload. A CW-scoped view isolates this notice to its own gate; the CW env
	// override still applies (Resolve reads it regardless of config).
	cwOnly := &config.City{Beads: config.BeadsConfig{ConditionalWrites: next.Beads.ConditionalWrites}}
	if nextFlags, err := rollout.Resolve(cwOnly, rollout.ResolveOptions{}); err != nil {
		sig = "invalid:" + err.Error()
		notice = &rollout.Notice{
			Kind:        rollout.NoticePendingRestart,
			FlagKey:     rollout.KeyBeadsConditionalWrites,
			ConfigValue: raw,
			Message:     fmt.Sprintf("beads.conditional_writes on disk (%q) is invalid (%v); the process stays latched to %q and a restart would fall back to legacy (off)", raw, err, boot),
		}
		logLine = fmt.Sprintf("api: rollout: reloaded beads.conditional_writes is invalid (%v); process stays latched to %q, on-disk value will NOT apply on restart\n", err, boot)
	} else if onDisk := nextFlags.BeadsConditionalWrites(); onDisk != boot {
		sig = "drift:" + string(onDisk)
		notice = &rollout.Notice{
			Kind:        rollout.NoticePendingRestart,
			FlagKey:     rollout.KeyBeadsConditionalWrites,
			ConfigValue: raw,
			Message:     fmt.Sprintf("beads.conditional_writes on disk resolves to %q but the process latched %q at boot; restart to apply", onDisk, boot),
		}
		logLine = fmt.Sprintf("api: rollout: beads.conditional_writes on disk resolves to %q but the process is latched to %q; restart to apply\n", onDisk, boot)
	}

	cs.rolloutDriftMu.Lock()
	defer cs.rolloutDriftMu.Unlock()
	prevSig := cs.rolloutDriftSig
	cs.rolloutDrift = notice
	cs.rolloutDriftSig = sig
	if sig == prevSig { // no transition — stay quiet
		return
	}
	if sig == "" {
		cs.rolloutWarnf("api: rollout: beads.conditional_writes back in sync with the running process (%s)\n", boot)
		return
	}
	cs.rolloutWarnf("%s", logLine)
}

// preflightConditionalWrites probes every controller-owned store's
// conditional-write resolution eagerly at boot. Under require this converts
// "starts healthy, refuses on the first fenced write" into a loud startup
// ERROR line per incapable store; under auto the resolve itself fires the
// once-latched degrade surface. Reads stay functional either way — fenced
// writes fail closed per-operation, which is the contract.
func (cs *controllerState) preflightConditionalWrites() {
	if cs.rolloutFlags.BeadsConditionalWrites() != rollout.Require {
		return
	}
	probe := func(name string, store beads.Store) {
		if store == nil {
			return
		}
		if _, _, err := beads.ResolveConditionalWriter(store); err != nil {
			cs.rolloutWarnf("api: rollout: ERROR: conditional_writes=require but store %s cannot fence: %v\n", name, err)
		}
	}
	for rigName, store := range cs.beadStores {
		probe("rig/"+rigName, store)
	}
	probe("city", cs.cityBeadStore)
	// A split city's relocated classes share one binding engine; probe it
	// once, not once per class it serves.
	for _, store := range cs.storageRoutes.distinctEngines() {
		probe("binding/"+cs.storageRoutes.binding, store)
	}
}

// rolloutWarnf routes noteRolloutDrift's transition lines to the injected sink
// (tests) or os.Stderr (production default).
func (cs *controllerState) rolloutWarnf(format string, args ...any) {
	if cs.rolloutLogf != nil {
		cs.rolloutLogf(format, args...)
		return
	}
	fmt.Fprintf(os.Stderr, format, args...)
}

// RolloutDriftNotices returns the pending-restart notices recorded by reloads
// (nil when the on-disk config agrees with the boot latch). The S4 status wire
// merges these with RolloutFlags().Notices(); in PR-1c the stderr transition
// line is the live operator surface.
func (cs *controllerState) RolloutDriftNotices() []rollout.Notice {
	cs.rolloutDriftMu.Lock()
	defer cs.rolloutDriftMu.Unlock()
	if cs.rolloutDrift == nil {
		return nil
	}
	return []rollout.Notice{*cs.rolloutDrift}
}

func (cs *controllerState) runtimeUpdateCanReuseCurrentStores(next *config.City) bool {
	cs.mu.RLock()
	current := cs.cfg
	cityStore := cs.cityBeadStore
	storeSignature := cs.storeMetadataSignature
	stores := make(map[string]beads.Store, len(cs.beadStores))
	for name, store := range cs.beadStores {
		stores[name] = store
	}
	cs.mu.RUnlock()

	if cityStore == nil || !sameStoreTopology(cs.cityPath, current, next) {
		return false
	}
	if storeSignature != "" && storeSignature != storeMetadataSignature(cs.cityPath, next) {
		return false
	}
	for _, rig := range next.Rigs {
		if strings.TrimSpace(rig.Path) == "" {
			continue
		}
		if stores[rig.Name] == nil {
			return false
		}
	}
	return true
}

func (cs *controllerState) storeMetadataChanged(next *config.City) bool {
	cs.mu.RLock()
	cityPath := cs.cityPath
	storeSignature := cs.storeMetadataSignature
	cs.mu.RUnlock()

	return storeSignature != "" && storeSignature != storeMetadataSignature(cityPath, next)
}

func storeMetadataSignature(cityPath string, cfg *config.City) string {
	if strings.TrimSpace(cityPath) == "" {
		return ""
	}
	var b strings.Builder
	appendScopeMetadataSignature := func(label, scopeRoot string) {
		if strings.TrimSpace(scopeRoot) == "" {
			scopeRoot = cityPath
		}
		scopeRoot = resolveStoreScopeRoot(cityPath, scopeRoot)
		fmt.Fprintf(&b, "%s:%s:", label, filepath.Clean(scopeRoot))
		data, err := os.ReadFile(scopeMetadataJSONPath(scopeRoot))
		switch {
		case err == nil:
			sum := sha256.Sum256(data)
			fmt.Fprintf(&b, "sha256=%x\n", sum)
		case os.IsNotExist(err):
			b.WriteString("missing\n")
		default:
			fmt.Fprintf(&b, "error=%T:%v\n", err, err)
		}
	}

	appendScopeMetadataSignature("city", cityPath)
	if cfg == nil {
		return b.String()
	}
	// The ledger feed mode is part of the signature, so flipping it rebuilds
	// the stores, and their feeds, at the next reload.
	fmt.Fprintf(&b, "ledger_feed=%s\n", cfg.Beads.NormalizedLedgerFeed())
	// The per-rig refresh gate is part of the signature: the captured
	// signature is compared against a recomputed one on reload
	// (runtimeUpdateCanReuseCurrentStores), so a runtime suspend/resume
	// flip invalidates store reuse and the next reload rebuilds stores
	// with the correct background-refresh gate.
	suspState := loadSuspensionStateBestEffort(cityPath)
	for _, rig := range cfg.Rigs {
		if strings.TrimSpace(rig.Path) == "" {
			continue
		}
		label := fmt.Sprintf("rig:%s:refresh=%t", rig.Name, rigStoreBackgroundRefresh(suspState, rig))
		appendScopeMetadataSignature(label, rig.Path)
	}
	return b.String()
}

func (cs *controllerState) runtimeUpdateDropsPendingRigs(next *config.City) bool {
	cs.mu.RLock()
	current := cs.cfg
	cs.mu.RUnlock()
	return configDropsBoundRigs(current, next)
}

func (cs *controllerState) runtimeUpdateStatusForPendingMutation(revision string) (matchesPending, stale bool) {
	pendingRev := cs.pendingConfigRevision()
	if pendingRev == "" {
		return false, true
	}
	if revision == "" {
		return false, true
	}
	if revision == pendingRev {
		return true, false
	}
	currentRev, err := cs.currentConfigRevision()
	if err != nil || currentRev != revision {
		return false, true
	}
	return false, false
}

func (cs *controllerState) runtimeUpdateRevisionIsStale(revision string) bool {
	if revision == "" {
		return false
	}
	currentRev, err := cs.currentConfigRevision()
	return err != nil || currentRev != revision
}

func (cs *controllerState) pendingConfigRevision() string {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return cs.pendingConfigRev
}

func (cs *controllerState) currentConfigRevision() (string, error) {
	if cs.cityPath == "" {
		return "", nil
	}
	_, revision, err := cs.loadCurrentConfigSnapshot()
	if err != nil {
		return "", fmt.Errorf("loading current city config: %w", err)
	}
	return revision, nil
}

func (cs *controllerState) markConfigMutationPending(revision string) {
	cs.mu.Lock()
	cs.pendingConfigRev = revision
	cs.mu.Unlock()
	cs.configMutationPending.Store(true)
}

func (cs *controllerState) clearConfigMutationPending() {
	cs.mu.Lock()
	cs.pendingConfigRev = ""
	cs.mu.Unlock()
	cs.configMutationPending.Store(false)
}

type storeTopologyRig struct {
	path   string
	prefix string
}

func sameStoreTopology(cityPath string, current, next *config.City) bool {
	if current == nil || next == nil {
		return false
	}
	if strings.TrimSpace(current.Beads.Provider) != strings.TrimSpace(next.Beads.Provider) {
		return false
	}
	if strings.TrimSpace(current.Mail.Provider) != strings.TrimSpace(next.Mail.Provider) {
		return false
	}
	if config.EffectiveHQPrefix(current) != config.EffectiveHQPrefix(next) {
		return false
	}
	currentRigs := storeTopologyRigs(cityPath, current.Rigs)
	nextRigs := storeTopologyRigs(cityPath, next.Rigs)
	if len(currentRigs) != len(nextRigs) {
		return false
	}
	for name, currentRig := range currentRigs {
		if nextRig, ok := nextRigs[name]; !ok || nextRig != currentRig {
			return false
		}
	}
	return true
}

func storeTopologyRigs(cityPath string, rigs []config.Rig) map[string]storeTopologyRig {
	result := make(map[string]storeTopologyRig, len(rigs))
	for _, rig := range rigs {
		path := strings.TrimSpace(rig.Path)
		if path != "" {
			path = resolveStoreScopeRoot(cityPath, path)
		}
		result[rig.Name] = storeTopologyRig{
			path:   path,
			prefix: rig.EffectivePrefix(),
		}
	}
	return result
}

func configDropsBoundRigs(current, next *config.City) bool {
	if current == nil || next == nil {
		return false
	}
	nextRigPaths := make(map[string]string, len(next.Rigs))
	for _, rig := range next.Rigs {
		nextRigPaths[rig.Name] = strings.TrimSpace(rig.Path)
	}
	for _, rig := range current.Rigs {
		if strings.TrimSpace(rig.Path) == "" {
			continue
		}
		if nextRigPaths[rig.Name] == "" {
			return true
		}
	}
	return false
}

// --- api.State implementation ---

// MaintenanceLoop exposes the Dolt store maintenance loop to the API
// layer, returning nil when [maintenance.dolt] is disabled. The
// concrete *supervisor.StoreMaintenanceLoop satisfies
// api.MaintenanceProvider directly.
func (cs *controllerState) MaintenanceLoop() api.MaintenanceProvider {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	if cs.maintenanceLoop == nil {
		return nil
	}
	return cs.maintenanceLoop
}

// ApplyStartupPrompt implements api.State: it returns hints with the startup
// prompt of the session described by info delivered for a launch that resumes it.
// The controller renders the prompt and applies the same delivery plan the
// reconciler launches with, so an API-resumed session cannot diverge from it.
func (cs *controllerState) ApplyStartupPrompt(info session.Info, resolved *config.ResolvedProvider, transport string, hints runtime.Config) (runtime.Config, error) {
	cfg := cs.Config()
	if cfg == nil {
		return hints, nil
	}
	return startupPromptCity{path: cs.CityPath(), cfg: cfg, stderr: os.Stderr}.applyTo(info, resolved, transport, hints)
}

// Config returns the current city config snapshot.
func (cs *controllerState) Config() *config.City {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return cs.cfg
}

// RolloutFlags returns the boot-latched rollout-gate snapshot (api.RolloutFlagsProvider).
// Lock-free: rolloutFlags is written once at construction and never reassigned;
// reloads record drift via noteRolloutDrift rather than re-latching.
func (cs *controllerState) RolloutFlags() rollout.Flags { return cs.rolloutFlags }

var _ api.RolloutFlagsProvider = (*controllerState)(nil)

// SessionProvider returns the current session provider.
func (cs *controllerState) SessionProvider() runtime.Provider {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return cs.sp
}

// BeadStore returns the bead store for a rig (by name).
func (cs *controllerState) BeadStore(rig string) beads.Store {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return splitStrictWorkView(cs.beadStores[rig])
}

// BeadStores returns all rig names and their stores, including the HQ city store.
func (cs *controllerState) BeadStores() map[string]beads.Store {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	// Return a copy to avoid races.
	m := make(map[string]beads.Store, len(cs.beadStores)+1)
	// Include the HQ (city-level) bead store so the /v0/beads endpoint
	// returns beads from the city root, not just from external rigs.
	if cs.cityBeadStore != nil {
		m[cs.cityName] = cs.cityBeadStore
	}
	for k, v := range cs.beadStores {
		m[k] = v
	}
	return splitStrictWorkViews(m)
}

// MailProvider returns the city-level mail provider.
// The rig parameter is accepted for interface compatibility but ignored —
// all mail is city-scoped.
func (cs *controllerState) MailProvider(_ string) mail.Provider {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return cs.cityMailProv
}

// MailProviders returns the city-level mail provider keyed by city name.
// All mail is city-scoped so there is at most one provider.
func (cs *controllerState) MailProviders() map[string]mail.Provider {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	if cs.cityMailProv == nil {
		return map[string]mail.Provider{}
	}
	return map[string]mail.Provider{cs.cityName: cs.cityMailProv}
}

// EventProvider returns the event provider.
func (cs *controllerState) EventProvider() events.Provider {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return cs.eventProv
}

// UsageSink returns the usage-fact sink. Never nil: usage.Discard when usage is
// disabled or unset.
func (cs *controllerState) UsageSink() usage.Sink {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	if cs.usageSink == nil {
		return usage.Discard
	}
	return cs.usageSink
}

// CityName returns the city name.
func (cs *controllerState) CityName() string {
	return cs.cityName
}

// CityPath returns the city root directory.
func (cs *controllerState) CityPath() string {
	return cs.cityPath
}

// Version returns the GC binary version string.
func (cs *controllerState) Version() string {
	return cs.version
}

// StartedAt returns when the controller was started.
func (cs *controllerState) StartedAt() time.Time {
	return cs.startedAt
}

// IsQuarantined reports whether an agent is quarantined by the crash tracker.
func (cs *controllerState) IsQuarantined(sessionName string) bool {
	cs.mu.RLock()
	ct := cs.ct
	cs.mu.RUnlock()
	if ct == nil {
		return false
	}
	return ct.isQuarantined(sessionName, time.Now())
}

// ClearCrashHistory removes in-memory crash tracking for a session.
func (cs *controllerState) ClearCrashHistory(sessionName string) {
	cs.mu.RLock()
	ct := cs.ct
	cs.mu.RUnlock()
	if ct == nil {
		return
	}
	ct.clearHistory(sessionName)
}

// loadRawSnapshot loads the raw (pre-expansion, site-bound) config using the
// same basis as the mutation gate (Editor.UpdateAgent → AgentOrigin), so a
// cached snapshot drives provenance reads that must agree with the
// ErrPackDerived/409 gate. Returns nil on any load error; callers treat nil as
// "keep the previous snapshot" rather than poisoning the cache. Does no
// locking — call it outside cs.mu (it does TOML I/O).
func (cs *controllerState) loadRawSnapshot() *config.City {
	if cs.editor != nil {
		if raw, err := cs.editor.LoadRaw(); err == nil {
			return raw
		}
		return nil
	}
	// Defensive fallback for states constructed without an editor (e.g. some
	// tests): load directly. Still nil-on-error.
	tomlPath := filepath.Join(cs.cityPath, "city.toml")
	raw, err := config.Load(fsys.OSFS{}, tomlPath)
	if err != nil {
		return nil
	}
	return raw
}

// RawConfig returns the cached raw (pre-expansion) config for provenance
// detection. Implements api.RawConfigProvider.
//
// The snapshot is captured at every cfg swap from the same on-disk generation
// as cs.cfg, so reads are O(1) (no per-request TOML parse) and agree with the
// mutation gate. If a swap-time load failed, the prior snapshot is retained,
// and on the very first reads before any swap-time capture it falls back to a
// one-time load so provenance is never decided on a nil-raw heuristic. That
// load holds publishMu like a swap-time capture, so it never caches an API
// mutation's write before the mutation is validated.
func (cs *controllerState) RawConfig() *config.City {
	cs.mu.RLock()
	cached := cs.rawCfg
	cs.mu.RUnlock()
	if cached != nil {
		return cached
	}
	// First-read fallback: no snapshot captured yet. Load once and memoize so
	// the read path still uses the gate's basis rather than nil.
	cs.publishMu.Lock()
	defer cs.publishMu.Unlock()
	cs.mu.RLock()
	cached = cs.rawCfg
	cs.mu.RUnlock()
	if cached != nil {
		return cached
	}
	raw := cs.loadRawSnapshot()
	if raw == nil {
		return nil
	}
	cs.mu.Lock()
	if cs.rawCfg == nil {
		cs.rawCfg = raw
	}
	cached = cs.rawCfg
	cs.mu.Unlock()
	return cached
}

// CityBeadStore returns the city-level bead store for session beads.
func (cs *controllerState) CityBeadStore() beads.Store {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return splitStrictWorkView(cs.cityBeadStore)
}

// ScopedStoreLike implements api.State. See the interface doc comment for
// the contract; scopedStoreLike (cmd/gc/scoped_store.go) does the actual
// unwrap-and-rebuild work, reusing the same credential/env resolution as
// every other bd-CLI store this package constructs. It binds the leg through
// storeref.BindLeg, which hands the bind the raw store the plan leg holds
// (never a class handle, which bdStoreBacking would answer "not bd" for, R12),
// so the clone keeps the leg's ref, role and gate role.
func (cs *controllerState) ScopedStoreLike(ctx context.Context, leg storeref.TypedLeg) (storeref.TypedLeg, bool, error) {
	cs.mu.RLock()
	cityPath := cs.cityPath
	cfg := cs.cfg
	cs.mu.RUnlock()
	cloned := false
	var scopeErr error
	bound, err := storeref.BindLeg(leg, func(existing beads.Store) (beads.Store, error) {
		scoped, err := scopedStoreLike(ctx, cityPath, cfg, existing)
		if err != nil || scoped == nil {
			scopeErr = err
			return existing, nil
		}
		cloned = true
		return scoped, nil
	})
	switch {
	case scopeErr != nil:
		// Unwrapped, so status's "resolving scoped store: %w" reads as before.
		return storeref.TypedLeg{}, false, scopeErr
	case err != nil:
		return storeref.TypedLeg{}, false, err
	case !cloned:
		return leg, false, nil
	}
	return bound, true, nil
}

// NudgeQueue returns the city's nudge queue over its nudges-class store, for the
// API's deferred submits and wait-nudge withdrawals.
func (cs *controllerState) NudgeQueue() api.NudgeQueue {
	return openNudgeQueue(cs.cityPath, cs.Stores().Nudges()).Queue
}

// CityBeadsDiagnostic returns the city-level bead store selection diagnostic.
func (cs *controllerState) CityBeadsDiagnostic() *beads.BeadsDiagnostic {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	if cs.cityBeadsDiagnostic == nil {
		return nil
	}
	diag := *cs.cityBeadsDiagnostic
	return &diag
}

// Orders scans formula layers and returns active orders.
func (cs *controllerState) Orders() []orders.Order {
	return orders.FilterEnabled(cs.OrdersAll())
}

// OrdersAll scans formula layers and returns all orders after overrides.
func (cs *controllerState) OrdersAll() []orders.Order {
	cs.mu.RLock()
	cfg := cs.cfg
	cs.mu.RUnlock()

	allAA, err := orderdiscovery.ScanAll(cs.cityPath, cfg, orderdiscovery.ScanOptions{
		OnRigScanError: func(_ string, _ error) error {
			return nil
		},
		OnOverrideError: func(err error) error {
			log.Printf("gc api: applying order overrides for %s: %v", cs.cityPath, err)
			return nil
		},
		OnValidateError: func(orderName string, err error) error {
			log.Printf("gc api: skipping invalid order %s for %s: %v", orderName, cs.cityPath, err)
			return nil
		},
		ValidateOrder: validateOrderExecEnvOverrides,
	})
	if err != nil {
		return nil
	}

	return allAA
}

// --- api.StateMutator implementation ---

// EnableOrder creates or updates an override with enabled=true.
func (cs *controllerState) EnableOrder(name, rig string) error {
	enabled := true
	return cs.mutateAndPoke(func() error {
		return cs.editor.MergeOrderOverride(config.OrderOverride{
			Name:    name,
			Rig:     rig,
			Enabled: &enabled,
		})
	})
}

// DisableOrder creates or updates an override with enabled=false.
func (cs *controllerState) DisableOrder(name, rig string) error {
	enabled := false
	return cs.mutateAndPoke(func() error {
		return cs.editor.MergeOrderOverride(config.OrderOverride{
			Name:    name,
			Rig:     rig,
			Enabled: &enabled,
		})
	})
}

// SerializeConfigWrite runs a multi-file pack import write (pack.toml,
// packs.lock, and sometimes city.toml) as one config transaction:
//
//   - it holds the config transaction fence, so the runtime reload cannot read
//     the generation while it is half-written, the publication lock, so no
//     reload or other API mutation publishes until it ends, and the
//     configedit.Editor lock, so it serializes with every other API config
//     mutation;
//   - if fn fails after writing some of the files, the pack files are restored,
//     so a half-written pack set never stays on disk for a later reload;
//   - on success the generation is published to the controller state (refresh,
//     pending mark, poke) exactly like mutateAndPoke, and rolled back if it does
//     not load.
func (cs *controllerState) SerializeConfigWrite(fn func() error) error {
	return cs.withConfigTransaction(func() error {
		var packFiles *configMutationSnapshot
		if cs.cityPath != "" {
			var err error
			packFiles, err = capturePackFilesSnapshot(cs.cityPath)
			if err != nil {
				return fmt.Errorf("snapshotting pack config files: %w", err)
			}
		}
		return cs.mutateAndPokeLocked(func() error {
			err := fn()
			if err != nil && packFiles != nil {
				if restoreErr := packFiles.restore(); restoreErr != nil {
					return errors.Join(err, fmt.Errorf("restoring pack config files: %w", restoreErr))
				}
			}
			return err
		})
	})
}

// withConfigTransaction runs fn holding the config transaction fence, the
// publication lock and the configedit.Editor lock, taken in that order: a plain
// API edit holds the publication lock when its mutation takes the Editor lock,
// so taking the Editor lock first would deadlock against it. None of the three
// locks is reentrant, so fn must not call mutateAndPoke, enter another config
// transaction, or call Editor methods that take the Editor lock themselves; it
// publishes only through mutateAndPokeLocked.
func (cs *controllerState) withConfigTransaction(fn func() error) error {
	cs.configTransactionMu.Lock()
	defer cs.configTransactionMu.Unlock()
	cs.publishMu.Lock()
	defer cs.publishMu.Unlock()
	return cs.editor.Do(fn)
}

// tryWithConfigTransactionIdle runs fn only when no config transaction is in
// flight and reports whether it ran. The runtime reload uses it for its
// candidate load so it neither reads a half-written generation nor blocks.
func (cs *controllerState) tryWithConfigTransactionIdle(fn func()) bool {
	if !cs.configTransactionMu.TryLock() {
		return false
	}
	defer cs.configTransactionMu.Unlock()
	fn()
	return true
}

var _ api.ConfigWriteSerializer = (*controllerState)(nil)

// SuspendAgent writes suspended=true to durable agent config.
// Uses configedit.Editor for provenance-aware edit (inline vs discovered vs patch).
func (cs *controllerState) SuspendAgent(name string) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.SuspendAgent(name)
	})
}

// ResumeAgent clears suspended in durable agent config.
func (cs *controllerState) ResumeAgent(name string) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.ResumeAgent(name)
	})
}

// SuspendRig writes suspended=true on the rig in city.toml.
func (cs *controllerState) SuspendRig(name string) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.SuspendRig(name)
	})
}

// ResumeRig clears suspended on the rig in city.toml.
func (cs *controllerState) ResumeRig(name string) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.ResumeRig(name)
	})
}

// SuspendCity sets workspace.suspended = true.
func (cs *controllerState) SuspendCity() error {
	if err := cs.mutateAndPoke(func() error {
		return cs.editor.SuspendCity()
	}); err != nil {
		return err
	}
	if cs.eventProv != nil {
		cs.eventProv.Record(events.Event{Type: events.CitySuspended, Actor: "gc"})
	}
	return nil
}

// ResumeCity sets workspace.suspended = false.
func (cs *controllerState) ResumeCity() error {
	if err := cs.mutateAndPoke(func() error {
		return cs.editor.ResumeCity()
	}); err != nil {
		return err
	}
	if cs.eventProv != nil {
		cs.eventProv.Record(events.Event{Type: events.CityResumed, Actor: "gc"})
	}
	return nil
}

// CreateAgent adds a new agent to city.toml.
func (cs *controllerState) CreateAgent(a config.Agent) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.CreateAgent(a)
	})
}

// FormulaSource returns the raw TOML of an editable city-local formula. It is a
// read, so it does not refresh or poke.
func (cs *controllerState) FormulaSource(name string) ([]byte, bool, error) {
	return cs.editor.FormulaSource(name)
}

// UpsertFormula creates or replaces a city-local formula source, then refreshes
// the config snapshot so the new formula is re-discovered (FormulaLayers is
// recomputed during composition) and pokes the reconciler. If the post-write
// refresh fails, the prior on-disk source is restored so the file write does not
// outlive a rolled-back mutation. A rollback that itself fails (a double fault)
// is joined into the returned error rather than swallowed, mirroring the
// snapshot-restore discipline in mutateAndPoke, so disk-vs-memory divergence is
// never silent. If a prior source exists but cannot be read, the mutation aborts
// before any write, since rollback would have no basis to restore it.
func (cs *controllerState) UpsertFormula(name string, content []byte) error {
	// The formula source backup and rollback sit outside mutateAndPoke's
	// city-config publication transaction. Across concurrent formula edits,
	// a same-name racing upsert could see this rollback's delete-on-no-prior erase
	// its committed file. Very low risk on a single-operator control plane; a
	// coarse per-city mutation lock is deferred as out of scope for this change.
	prior, hadPrior, readErr := cs.editor.FormulaSource(name)
	if readErr != nil {
		// FormulaSource reports a missing source as (nil, false, nil); a non-nil
		// error means a prior source exists but is unreadable. Treating that as
		// absent would let a refresh failure delete or overwrite the only
		// restorable copy, so abort before mutating.
		return fmt.Errorf("reading prior formula %q before upsert: %w", name, readErr)
	}
	err := cs.mutateAndPoke(func() error {
		return cs.editor.UpsertFormula(name, content)
	})
	if err != nil {
		var rollbackErr error
		if hadPrior {
			rollbackErr = cs.editor.UpsertFormula(name, prior)
		} else {
			// No prior file existed, so the desired rollback post-state is
			// "absent". A brand-new write that faulted before creating the file
			// leaves nothing to delete, and DeleteFormula then returns
			// ErrNotFound — that desired state, not a rollback failure. Joining it
			// would let mutationError map the create's real infrastructure or
			// validation failure to HTTP 404, masking the true error class, so
			// treat ErrNotFound here as a satisfied rollback.
			if rb := cs.editor.DeleteFormula(name); rb != nil && !errors.Is(rb, configedit.ErrNotFound) {
				rollbackErr = rb
			}
		}
		if rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("rolling back formula %q write: %w", name, rollbackErr))
		}
	}
	return err
}

// DeleteFormula removes a city-local formula source and refreshes state. A failed
// refresh restores the prior source; a restore that itself fails is joined into
// the returned error rather than swallowed. If the prior source exists but cannot
// be read, the delete aborts before mutating, since rollback would have no basis
// to restore it.
func (cs *controllerState) DeleteFormula(name string) error {
	prior, hadPrior, readErr := cs.editor.FormulaSource(name)
	if readErr != nil {
		return fmt.Errorf("reading prior formula %q before delete: %w", name, readErr)
	}
	err := cs.mutateAndPoke(func() error {
		return cs.editor.DeleteFormula(name)
	})
	if err != nil && hadPrior {
		if rollbackErr := cs.editor.UpsertFormula(name, prior); rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("rolling back formula %q delete: %w", name, rollbackErr))
		}
	}
	return err
}

// WaitForAgentVisibility blocks until findAgent in the controller's hot-reloaded
// config snapshot resolves the given qualified agent name. CreateAgent already
// refreshes cs.cfg from disk, so the first check normally succeeds; the wait
// preserves the HTTP contract that a successful POST /agents response can be
// followed immediately by POST /sling against the same target.
func (cs *controllerState) WaitForAgentVisibility(ctx context.Context, qualifiedName string) error {
	return api.WaitForAgentVisibilityIn(ctx, cs.Config, qualifiedName)
}

// UpdateAgent partially updates an existing agent definition in city.toml.
func (cs *controllerState) UpdateAgent(name string, patch api.AgentUpdate) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.UpdateAgent(name, configedit.AgentUpdate{
			Provider:  patch.Provider,
			Scope:     patch.Scope,
			Suspended: patch.Suspended,
		})
	})
}

// DeleteAgent removes an agent from city.toml.
func (cs *controllerState) DeleteAgent(name string) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.DeleteAgent(name)
	})
}

// assertRigPathWithinCity rejects a resolved rig working-tree path that escapes
// the city root. It guards EVERY HTTP rig-create entry — the sync path
// (controllerState.CreateRig) and the async git_url path (ProvisionRigFromGit) —
// plus the physical teardown (TeardownPartialRig): a remote API caller must not
// steer the server's MkdirAll+store-write (rig.Provision creates an absent path
// and writes .beads/.gitignore/.env into it) or the clone/RemoveAll outside the
// city via a "../" or absolute path. It mirrors the configedit path-containment
// precedent.
//
// It is deliberately NOT applied to internal/rig.Provision itself or the cmd/gc
// CLI wrapper: local `gc rig add <arbitrary/abs/path>` reaches rig.Provision
// directly (never through this method) and legitimately registers rigs anywhere,
// staying byte-identical. The error wraps configedit.ErrValidation so the async
// failure mapper renders invalid_request and the sync mapper renders a 4xx rather
// than a 500.
//
// Residual (accepted, same-user): this is a check-then-use guard, so the creation
// paths keep a TOCTOU. Between this check and the later path-string
// MkdirAll (rig.Provision) or git clone, an actor who can already write inside the
// city root can swap an ancestor directory for a symlink out of it. The
// re-checks right before MkdirAll (rig.Deps.BeforeMkdir) and right before the
// clone narrow that window; they do not close it. Closing it needs an os.Root
// backed fsys.FS and a post-clone containment re-verification. The destructive
// path, TeardownPartialRig, is closed: its removal runs through an os.Root.
//
// The two passes are separate functions so each can be pinned on its own: a
// test that only ever calls assertRigPathWithinCity cannot tell which pass
// rejected, so a pass could rot to a no-op without reddening anything (ga-qe7qm).
func assertRigPathWithinCity(cityPath, resolved string) error {
	if err := lexicalContainment(cityPath, resolved); err != nil {
		return err
	}
	return symlinkAwareContainment(cityPath, resolved)
}

// lexicalContainment is the first containment pass: it rejects "../" escapes and
// absolute paths that resolve to a sibling/parent of the city. Both sides are
// normalized so a symlinked city ancestor (cityPath raw, resolved already
// resolveStoreScopeRoot-resolved) doesn't register as a false-positive escape.
//
// pathutil.NormalizePathForCompare resolves symlinks, so this pass already
// rejects a symlinked-ancestor escape on its own; it is not purely lexical in
// effect. What it does NOT do is fail closed when a component cannot be
// canonicalized — NormalizePathForCompare swallows every EvalSymlinks error and
// falls back to the lexical form. symlinkAwareContainment covers that gap.
func lexicalContainment(cityPath, resolved string) error {
	return relWithinCity(
		pathutil.NormalizePathForCompare(cityPath),
		pathutil.NormalizePathForCompare(resolved),
	)
}

// symlinkAwareContainment is the second containment pass. It canonicalizes the
// city root and the nearest EXISTING ancestor of the (not-yet-created) target
// and re-checks containment on the real paths.
//
// It is a genuine second opinion, not decoration: unlike lexicalContainment it
// fails CLOSED when a path component cannot be canonicalized at all (a symlink
// loop, a non-directory component, an unsearchable ancestor). In those cases
// NormalizePathForCompare silently synthesizes an in-city-looking path and the
// first pass accepts; this pass refuses. TestSymlinkAwareContainmentIsLoadBearing
// pins exactly those inputs.
func symlinkAwareContainment(cityPath, resolved string) error {
	realCity := pathutil.NormalizePathForCompare(cityPath)
	realTarget, err := realPathForContainment(resolved)
	if err != nil {
		return fmt.Errorf("%w: resolving rig path %s: %w", configedit.ErrValidation, resolved, err)
	}
	// Both operands go through one canonicalizer: realCity is already collapsed
	// by NormalizePathForCompare (darwin /private/var -> /var), so realTarget,
	// a bare symlink resolution, must be collapsed the same way or every
	// in-city rig on a /var or /tmp city reads as escaping it.
	return relWithinCity(realCity, pathutil.NormalizePathForCompare(realTarget))
}

// relWithinCity reports the containment error if target is not lexically under
// base (the shared check both the lexical and symlink-resolved passes use).
func relWithinCity(base, target string) error {
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: rig path %s escapes the city root", configedit.ErrValidation, target)
	}
	return nil
}

// realPathForContainment canonicalizes the nearest EXISTING ancestor of target
// (a git_url clone destination is absent until the clone runs) so a symlinked
// ancestor cannot smuggle the path outside the city, then re-appends the
// not-yet-created tail. It delegates the walk itself to the shared
// pathutil.ResolveNearestExistingAncestor helper.
func realPathForContainment(target string) (string, error) {
	return pathutil.ResolveNearestExistingAncestor(target)
}

// CreateRig provisions a rig through internal/rig.Provision (Decision 7) and
// commits it to controller state through the mutateAndPokeLocked handshake.
//
// Provision runs AS the mutateAndPokeLocked mutate closure: a mid-provision
// failure rolls back through Provision's own topology snapshot
// (mutateAndPokeLocked returns the mutate error without touching its config
// snapshot), while a post-write refresh failure rolls back through
// mutateAndPokeLocked's config snapshot. The two restore layers never overlap.
// The whole handshake runs under the config transaction (withConfigTransaction)
// so a concurrent config edit cannot interleave with Provision's
// read-modify-append of city.toml, and the runtime reload cannot read the rig's
// half-written files.
func (cs *controllerState) CreateRig(r config.Rig) error {
	rigPath := strings.TrimSpace(r.Path)
	if rigPath == "" {
		return fmt.Errorf("%w: rig path is required", configedit.ErrValidation)
	}
	// Resolve against the city dir, never the daemon CWD, so a same-named rig
	// in the controller's working directory can never win.
	r.Path = resolveStoreScopeRoot(cs.cityPath, rigPath)
	// City-root containment: the API rig-create must not write a rig outside the
	// city sandbox. rig.Provision MkdirAll's an absent path and writes a beads
	// store, .gitignore, and .beads/.env into it, so an uncontained client path
	// (../-escaping or absolute) is a server-side dir-create + file-plant primitive
	// outside the city — the same one the async git_url path guards against. The
	// local CLI `gc rig add <arbitrary/abs path>` reaches rig.Provision directly,
	// not through this method, so it stays uncontained by design.
	if err := assertRigPathWithinCity(cs.cityPath, r.Path); err != nil {
		return err
	}
	_, err := cs.provisionRigLocked(r, nil)
	return err
}

// ProvisionRigFromGit is the async server-side rig-add path (C4b). It clones
// gitURL into the rig's working tree OUTSIDE the per-city config lock (a WAN
// fetch must not freeze config writes), SSRF-fencing the host first, then
// reuses CreateRig's provisioning handshake under the guard. When r.Path is
// empty the server derives rigs/<name>. onStep (nil-safe) receives progress.
// The returned rig carries the resolved prefix/branch for the terminal event.
// The config.Rig result is consumed across the StateMutator boundary by
// spawnRigProvision; unparam only sees cmd/gc's error-path test call sites,
// which discard it, hence the directive.
func (cs *controllerState) ProvisionRigFromGit(ctx context.Context, r config.Rig, gitURL string, onStep func(step, detail string, warn bool), onManifest func(api.RigProvisionManifest) error) (config.Rig, error) { //nolint:unparam
	gitURL = strings.TrimSpace(gitURL)
	if gitURL == "" {
		return config.Rig{}, fmt.Errorf("%w: git_url is required", configedit.ErrValidation)
	}
	// A city whose work store is a hosted project refuses every API rig
	// create (rigCreateHostedCityRefusal). Refuse here, before the host
	// fence, the manifest and the clone, so nothing is fetched or created.
	if err := rigCreateHostedCityRefusal(cs.cityPath); err != nil {
		return config.Rig{}, err
	}
	rawPath := strings.TrimSpace(r.Path)
	if rawPath == "" {
		// Server-derived clone destination for git_url adds: rigs/<name> under
		// the city dir. resolveStoreScopeRoot anchors it to the city, never CWD.
		rawPath = filepath.Join("rigs", r.Name)
	} else if filepath.IsAbs(rawPath) {
		// For a git_url add the clone destination is server-derived; a client must
		// not pin an absolute path (it could point outside the city, and the G14
		// rollback would then RemoveAll a caller-controlled directory). A relative
		// path is still permitted but is contained under the city root below.
		return config.Rig{}, fmt.Errorf("%w: git_url rig add must not specify an absolute path", configedit.ErrValidation)
	}
	r.Path = resolveStoreScopeRoot(cs.cityPath, rawPath)

	// City-root containment: a relative "../" path resolves outside the city, and
	// the clone + its RemoveAll teardown must never escape it. Reject before any
	// filesystem side effect (Stat/clone/manifest).
	if err := assertRigPathWithinCity(cs.cityPath, r.Path); err != nil {
		return config.Rig{}, err
	}

	// Clone OUTSIDE the config lock. The SSRF host fence runs before git; the
	// URL is never echoed into the progress event (an embedded credential must
	// not leak onto the event stream). git.Clone re-asserts the scheme allowlist
	// fail-closed and refuses every non-https, network-reaching form.
	//
	// TODO(remote-gc §8, accepted same-user residual): a credential embedded in
	// git_url is passed to git via argv and is visible in the process table to a
	// same-user observer. Move to an askpass/credential-helper handoff if that
	// residual is ever tightened.
	resolveOverride, err := ensurePublicGitHost(gitURL)
	if err != nil {
		return config.Rig{}, err
	}

	// A git_url add requires an ABSENT path: the clone materializes the
	// directory, so a preexisting one is both a collision and — for the G14
	// rollback — a dir the request did NOT create and must never remove. Reject
	// it here so created_dir in the manifest below is always ours to tear down.
	if _, err := os.Stat(r.Path); err == nil {
		return config.Rig{}, fmt.Errorf("%w: rig path %s already exists; git_url requires a new path", configedit.ErrValidation, r.Path)
	} else if !os.IsNotExist(err) {
		return config.Rig{}, fmt.Errorf("checking rig path %s: %w", r.Path, err)
	}

	// Record-then-create (C4c §2.2): manifest the dir we are about to create
	// BEFORE the clone, so a crash mid-clone still leaves the debris findable by
	// the boot sweep and a runtime failure tears down the partial clone. This
	// persist is fail-closed: if the durable write does not land we must NOT
	// clone, or the created directory would be un-manifested and neither the
	// boot sweep nor a re-clone pre-drop could discover it — wedging the
	// request_id/name on every retry. No resource has been created yet, so
	// aborting here leaves clean ground.
	if onManifest != nil {
		if err := onManifest(api.RigProvisionManifest{RigName: r.Name, CreatedDir: r.Path}); err != nil {
			return config.Rig{}, fmt.Errorf("recording rig-provision manifest before clone: %w", err)
		}
	}

	if onStep != nil {
		onStep("clone", "  Cloning rig working tree from git", false)
	}
	cloneOpts := git.CloneOptions{}
	if resolveOverride != "" {
		// Pin the fence-approved address so git connects to the exact IP the SSRF
		// fence validated, defeating a DNS rebind between the fence and the fetch.
		cloneOpts.ResolveOverrides = []string{resolveOverride}
	}
	// Re-assert containment immediately before the clone. This narrows the window
	// between the CreateRig/ProvisionRigFromGit check and git's own path-based
	// mkdir; it does not close it (see assertRigPathWithinCity).
	if err := assertRigPathWithinCity(cs.cityPath, r.Path); err != nil {
		return config.Rig{}, err
	}
	if err := rigCloneGit(ctx, gitURL, r.Path, cloneOpts); err != nil {
		// Wrap with rig.ErrCloneFailed so the async failure mapper classifies it
		// as clone_failed (distinct from provision_failed). git.Clone already
		// redacted any embedded credential from the error.
		return config.Rig{}, fmt.Errorf("%w: %w", rig.ErrCloneFailed, err)
	}

	// Provision under the guard. The freshly-cloned dir exists (with .git), so
	// rig.Provision flows it through the git-detect / fresh-add path — git_url
	// never enters ProvisionRequest, so nothing here can regress the sync path.
	provisioned, err := cs.provisionRigLocked(r, onStep)
	if err != nil {
		return config.Rig{}, err
	}

	// Provision succeeded: extend the manifest with the managed Dolt database
	// this add minted (if any), so the rollback path can drop it. Unlike the
	// pre-clone checkpoint, a persist failure here is NOT fatal: the rig is now
	// fully provisioned, so if the process crashes before the durable succeeded
	// write the boot sweep's completeness probe reconciles it FORWARD (never
	// tears it down), and the runtime rollback path uses the in-memory manifest.
	// Failing a healthy provision on a transient metadata write would destroy a
	// good rig, so log and continue.
	if onManifest != nil {
		if err := onManifest(api.RigProvisionManifest{
			RigName:    r.Name,
			CreatedDir: r.Path,
			DoltDB:     cs.provisionedManagedDoltDatabase(r.Path),
		}); err != nil {
			log.Printf("api: rig %q provisioned but persisting the post-init manifest failed (non-fatal; forward-reconciled on retry/sweep): %v", r.Name, err)
		}
	}
	return provisioned, nil
}

// rigCloneGit is the git-fetch boundary of ProvisionRigFromGit. It is a package
// var mirroring the controllerDropManagedDoltDatabase precedent so the capstone
// wire E2E (cmd/gc/capstone_e2e_test.go) can stub the single clone call —
// materializing a working tree without a real network fetch — while every other
// step of the async rig-add stays real (SSRF fence, record-then-create manifest,
// rig.Provision, the G14 rollback, the G17 visibility barrier, typed events).
// Production defaults to git.Clone, so the bind is byte-identical; package main
// is unimportable, so the seam cannot leak into any other consumer.
var rigCloneGit = git.Clone

// provisionedManagedDoltDatabase returns the managed Dolt database name a fresh
// git_url add minted at rigPath, or "" when there is nothing this request may
// drop: a file-store city, GC_DOLT=skip (the DB is deferred to the controller,
// not created here), or a metadata.json without a dolt_database. It is the
// ground truth for the manifest's DoltDB field (C4c §2.2).
func (cs *controllerState) provisionedManagedDoltDatabase(rigPath string) string {
	if !cityUsesBdStoreContract(cs.cityPath) || gcDoltSkip() {
		return ""
	}
	db := readDeferredManagedDoltDatabase(filepath.Join(rigPath, ".beads", "metadata.json"), "")
	return strings.TrimSpace(db)
}

// assertDroppableManagedDoltDatabase refuses to drop a managed Dolt database
// name that collides with a reserved system database, the legacy shared
// database "hq", the city's own database, or any OTHER rig's managed database.
// The teardown's DoltDB comes from the cloned repo's .beads/metadata.json
// (provisionedManagedDoltDatabase), so a crafted repo could name "hq" or a
// cross-tenant DB; a mismatch is a hard error, never a silent drop, so the
// caller leaves the record in_flight rather than marking it clean over a
// database it must not have touched.
//
// "hq" stays protected in every city, including one that minted a per-city id
// (city_<8hex>): the legacy name is the shared database that other cities on
// the same Dolt server may still own, so it is never this rig's to drop, and
// the city's own canonical name no longer covers it once the city has an id.
// The guard checks the literal here, not through isReservedManagedDoltDatabase,
// which six other call sites share.
//
// TODO(remote-gc C4c): prefer deriving the managed DB name deterministically
// from (city, prefix) for a fresh git_url add instead of trusting the cloned
// metadata.json at all; this guard is the containment backstop until then.
func (cs *controllerState) assertDroppableManagedDoltDatabase(rigName, dbName string) error {
	db := strings.TrimSpace(dbName)
	if db == "" {
		return nil
	}
	if isReservedManagedDoltDatabase(db) {
		return fmt.Errorf("%w: refusing to drop reserved dolt database %q during rig %q teardown", configedit.ErrValidation, db, rigName)
	}
	if strings.EqualFold(db, legacySharedDoltDatabase) {
		return fmt.Errorf("%w: refusing to drop dolt database %q during rig %q teardown: it is the legacy shared city database", configedit.ErrValidation, db, rigName)
	}
	cfg := cs.Config()
	cityDB := canonicalScopeDoltDatabase(cs.cityPath, cs.cityPath, config.EffectiveHQPrefix(cfg))
	if strings.EqualFold(db, strings.TrimSpace(cityDB)) {
		return fmt.Errorf("%w: refusing to drop dolt database %q during rig %q teardown: it is the city database", configedit.ErrValidation, db, rigName)
	}
	if cfg != nil {
		for _, r := range cfg.Rigs {
			if r.Name == rigName || strings.TrimSpace(r.Path) == "" {
				continue
			}
			rigPath := r.Path
			if !filepath.IsAbs(rigPath) {
				rigPath = filepath.Join(cs.cityPath, rigPath)
			}
			otherDB := canonicalScopeDoltDatabase(cs.cityPath, rigPath, r.EffectivePrefix())
			if strings.EqualFold(db, strings.TrimSpace(otherDB)) {
				return fmt.Errorf("%w: refusing to drop dolt database %q during rig %q teardown: it belongs to rig %q", configedit.ErrValidation, db, rigName, r.Name)
			}
		}
	}
	return nil
}

// controllerLiveDoltPortResolve is the live-resolution seam for the
// controller's DROP path. It is nil in production, which makes
// ResolveDoltPort wire newLiveDoltPortResolverForExplicitCity — the strict,
// cityPath-derived resolver that ambient GC_DOLT_* cannot redirect. Tests
// inject a fake process table so the most destructive consumer of the chain
// can be exercised without a live Dolt server.
var controllerLiveDoltPortResolve func(cityPath string) (liveDoltPortResolution, error)

// controllerDropManagedDoltDatabase drops a managed Dolt database for the city.
// It is a package var so the G14 rollback tests can inject a recorder without a
// live Dolt server; production resolves the city's Dolt endpoint and issues the
// identifier-escaped DROP through the same client the cleanup engine uses.
var controllerDropManagedDoltDatabase = func(cs *controllerState, ctx context.Context, dbName string) error {
	cfg := cs.Config()
	host := ""
	cityPort := 0
	if cfg != nil {
		host = strings.TrimSpace(cfg.Dolt.Host)
		cityPort = cfg.Dolt.Port
	}
	if host == "" {
		host = "127.0.0.1"
	}
	resolution := ResolveDoltPort(PortResolverInput{
		CityPort:    cityPort,
		CityPath:    cs.cityPath,
		LiveResolve: controllerLiveDoltPortResolve,
	})
	if err := fatalPortResolutionError(resolution); err != nil {
		return fmt.Errorf("resolving dolt port: %w", err)
	}
	// This is a DROP DATABASE. With the port file out of the chain, a stopped
	// managed dolt is a clean miss that lands on the legacy default — refuse
	// rather than drop against whatever happens to be listening on 3307.
	if resolution.Fallback {
		return fmt.Errorf("refusing to drop dolt database %q: no live managed dolt endpoint for %s (resolution fell back to legacy port %d)", dbName, cs.cityPath, resolution.Port)
	}
	client, err := newSQLCleanupDoltClient(cs.cityPath, host, strconv.Itoa(resolution.Port))
	if err != nil {
		return fmt.Errorf("opening dolt connection: %w", err)
	}
	defer client.Close() //nolint:errcheck // best-effort cleanup
	dropCtx, cancel := context.WithTimeout(ctx, cleanupDropTimeout)
	defer cancel()
	return client.DropDatabase(dropCtx, dbName)
}

// TeardownPartialRig is the physical half of the G14 atomic rollback (C4c §2.3),
// shared by the runtime rollback, the re-clone poison pre-drop, and the boot
// sweep. It removes the created working tree (subsuming its .beads store) and
// drops the manifested managed Dolt database, then best-effort regenerates
// routes from the on-disk config (the C2.4 R2 refresh-orphan repair). It only
// ever removes resources the manifest claims THIS request created — a zero
// manifest is a no-op. Dir/DB failures are returned (debris may remain, so the
// caller must not mark the record rolled_back); the routes repair is
// log-only, never gating, since routes are a projection, not debris.
func (cs *controllerState) TeardownPartialRig(ctx context.Context, m api.RigProvisionManifest) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var errs error
	// Resolve the managed Dolt DB to drop BEFORE the RemoveAll destroys the
	// metadata.json it is read from. A provision that failed after Step-13
	// InitStore minted the managed DB but before the success path recorded it into
	// the manifest (a NormalizeScopes / config-write / packs / routes failure —
	// all reachable) leaves the DB named only in the created dir's
	// .beads/metadata.json. Re-deriving it here reaps the otherwise-orphaned DB
	// that would survive the dir removal and collide with a later same-name add.
	// This covers both the runtime rollback and the boot sweep, which share this
	// teardown, and is crash-safe (it does not depend on the durable manifest
	// having captured the DB). The drop guard below still fences a crafted name.
	doltDB := strings.TrimSpace(m.DoltDB)
	if doltDB == "" && m.CreatedDir != "" {
		doltDB = cs.provisionedManagedDoltDatabase(m.CreatedDir)
	}
	if m.CreatedDir != "" {
		// Re-assert city-root containment before the RemoveAll. CreatedDir is read
		// back from the durable idempotency record by the boot sweep and the
		// re-clone pre-drop, so a poisoned record (or a future non-contained writer)
		// must never be able to drive an RemoveAll outside the city root. The removal
		// itself is confined to an os.Root at the city, so an ancestor swapped for a
		// symlink after this check cannot redirect it either.
		if err := assertRigPathWithinCity(cs.cityPath, m.CreatedDir); err != nil {
			errs = errors.Join(errs, fmt.Errorf("refusing to remove rig dir: %w", err))
		} else if err := removeRigDirConfined(cs.cityPath, m.CreatedDir); err != nil {
			errs = errors.Join(errs, fmt.Errorf("removing rig dir %s: %w", m.CreatedDir, err))
		}
	}
	if doltDB != "" {
		// Defense-in-depth: the DoltDB name is derived from the CLONED repo's
		// .beads/metadata.json, so a crafted repo could name the city's own
		// database or a cross-tenant rig's. Refuse the drop (hard error, never a
		// silent skip) unless the name is safe to drop for THIS rig.
		if err := cs.assertDroppableManagedDoltDatabase(m.RigName, doltDB); err != nil {
			errs = errors.Join(errs, err)
		} else if err := controllerDropManagedDoltDatabase(cs, ctx, doltDB); err != nil {
			errs = errors.Join(errs, fmt.Errorf("dropping dolt database %q: %w", doltDB, err))
		}
	}
	// Routes repair (best-effort, non-gating): after a refresh-failure rollback
	// mutateAndPokeLocked restores city.toml/site.toml but not routes.jsonl, so
	// regenerate routes from the now-restored on-disk config. A load/write
	// failure here is logged, never joined into the teardown error.
	if err := cs.regenerateRoutesBestEffort(); err != nil {
		log.Printf("api: rig teardown %q: regenerating routes: %v", m.RigName, err)
	}
	return errs
}

// rigDirRemoveHook runs inside removeRigDirConfined after the path is validated and
// the city root is open, before the removal. It is a no-op in production; a test
// swaps a path component for a symlink there to inject the race deterministically.
var rigDirRemoveHook = func() {}

// removeRigDirConfined removes createdDir through an os.Root anchored at the city
// root, so no path component is re-resolved by the kernel outside the root: an
// ancestor swapped for a symlink that escapes the city after
// assertRigPathWithinCity ran is refused instead of followed. An ancestor that is
// a symlink to another directory inside the city is followed, by this removal and
// by the os.RemoveAll it replaced alike; the root confines, it does not forbid
// links. The rig dir's own final component is never followed: a link there is
// unlinked and its target is left alone, as os.RemoveAll did. A missing target is
// a no-op (matching os.RemoveAll), and the city root itself is never removable.
// Both paths are normalized first because CreatedDir is stored symlink-resolved
// while cityPath may be the raw linked path; only the parent of createdDir is
// resolved, so the final component keeps its own identity.
func removeRigDirConfined(cityPath, createdDir string) error {
	city := pathutil.NormalizePathForCompare(cityPath)
	created := filepath.Clean(createdDir)
	rel, err := filepath.Rel(city, filepath.Join(pathutil.NormalizePathForCompare(filepath.Dir(created)), filepath.Base(created)))
	if err != nil {
		return fmt.Errorf("%w: rig path %s is not under the city root: %w", configedit.ErrValidation, createdDir, err)
	}
	if rel == "." {
		return fmt.Errorf("%w: refusing to remove the city root %s", configedit.ErrValidation, city)
	}
	root, err := os.OpenRoot(city)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("opening city root %s: %w", city, err)
	}
	defer root.Close() //nolint:errcheck // read-only handle; nothing to flush
	rigDirRemoveHook()
	if err := root.RemoveAll(rel); err != nil {
		return fmt.Errorf("removing %s under %s: %w", rel, city, err)
	}
	return nil
}

// regenerateRoutesBestEffort rewrites every rig's routes.jsonl from the current
// on-disk config. Used by the rollback to drop a removed rig's stale routes.
func (cs *controllerState) regenerateRoutesBestEffort() error {
	cfg, _, err := loadCityConfigWithBuiltinPacks(cs.cityPath, extraConfigFiles...)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	return writeAllRigRoutes(collectRigRoutes(cs.cityPath, cfg))
}

// RigComplete reports whether a rig is fully provisioned — present in the loaded
// config AND its bead store is structurally valid (a .beads/metadata.json is
// present) — the boot-sweep completeness probe (C4c §4.2). A crash after
// Provision committed but before the durable succeeded write leaves such a rig
// under an in_flight record; the sweep must reconcile it forward, not destroy
// it. prefix/defaultBranch are the result fields to record on that forward
// reconcile.
func (cs *controllerState) RigComplete(rigName string) (bool, string, string) {
	cfg := cs.Config()
	if cfg == nil {
		return false, "", ""
	}
	for _, r := range cfg.Rigs {
		if r.Name != rigName {
			continue
		}
		rigPath := r.Path
		if strings.TrimSpace(rigPath) == "" {
			return false, "", ""
		}
		if !filepath.IsAbs(rigPath) {
			rigPath = filepath.Join(cs.cityPath, rigPath)
		}
		if _, err := os.Stat(filepath.Join(rigPath, ".beads", "metadata.json")); err != nil {
			return false, "", ""
		}
		return true, r.EffectivePrefix(), r.EffectiveDefaultBranch()
	}
	return false, "", ""
}

// sweepOrphanRigProvisions reconciles orphan in_flight rig-create idempotency
// records at controller boot (G13 §6 sweep-before-serve). The caller MUST invoke
// it before the API mux starts serving. Best-effort: it returns a joined error
// for the caller to log and never blocks startup.
func (cs *controllerState) sweepOrphanRigProvisions(ctx context.Context) error {
	store := cs.Stores().Work()
	if store == (beads.WorkStore{}) {
		return nil
	}
	return api.SweepOrphanRigProvisions(ctx, store, filepath.Clean(strings.TrimSpace(cs.cityPath)), cs)
}

// provisionRigLocked runs the config-write half of a rig add under the per-city
// guard (withConfigTransaction → mutateAndPokeLocked). r.Path must already be
// resolved absolute. onStep, when non-nil, wires rig.Deps.OnStep so the caller can
// project provisioning progress onto events; nil onStep produces the exact
// git-blind behavior CreateRig has always had. It returns the provisioned rig.
func (cs *controllerState) provisionRigLocked(r config.Rig, onStep func(step, detail string, warn bool)) (config.Rig, error) {
	// Duplicate-name guard preserving the API's 409-on-existing-name contract.
	// Without it, Provision's re-add semantics would make same-name+same-path an
	// idempotent success and same-name+different-path a plain 500. Config-level
	// re-add idempotency is owned by the C4 request_id state machine.
	if err := cs.assertRigNameAvailableSnapshot(r.Name); err != nil {
		return config.Rig{}, err
	}

	var depOnStep func(rig.ProvisionStep)
	if onStep != nil {
		depOnStep = func(s rig.ProvisionStep) { onStep(s.Name, s.Detail, s.Warn) }
	}

	var provisionedRig config.Rig
	if err := cs.withConfigTransaction(func() error {
		return cs.mutateAndPokeLocked(func() error {
			var err error
			provisionedRig, err = cs.provisionRigWrite(r, depOnStep)
			return err
		})
	}); err != nil {
		return config.Rig{}, err
	}
	return provisionedRig, nil
}

// assertRigNameAvailableSnapshot rejects a rig name that already exists in the
// composed config snapshot (cs.cfg). It is the pre-lock half of the
// 409-on-existing-name guard; provisionRigWrite re-checks authoritatively under
// the config-write lock against the raw for-edit config.
func (cs *controllerState) assertRigNameAvailableSnapshot(name string) error {
	cs.mu.RLock()
	cfg := cs.cfg
	cs.mu.RUnlock()
	if rigConfigHasRigNamed(cfg, name) {
		return fmt.Errorf("%w: rig %q", configedit.ErrAlreadyExists, name)
	}
	return nil
}

// rigConfigHasRigNamed reports whether cfg already declares a rig named name.
func rigConfigHasRigNamed(cfg *config.City, name string) bool {
	if cfg == nil {
		return false
	}
	for _, existing := range cfg.Rigs {
		if existing.Name == name {
			return true
		}
	}
	return false
}

// provisionRigWrite performs the config-mutating half of a git_url rig add. It
// MUST run inside cs.withConfigTransaction → cs.mutateAndPokeLocked (the
// per-city write lock plus refresh/poke): it loads the raw for-edit config,
// re-asserts the duplicate-name guard authoritatively under the lock, registers
// the city dolt config for the beads-init path, and runs rig.Provision. A
// best-effort PostProvision failure is logged, not returned, so
// mutateAndPokeLocked still commits the rig that was written to disk —
// returning it would make mutateAndPokeLocked treat the committed rig as
// "nothing committed" and split-brain disk vs controller.
func (cs *controllerState) provisionRigWrite(r config.Rig, depOnStep func(rig.ProvisionStep)) (config.Rig, error) {
	// Load the raw for-edit config (NOT cs.cfg, which is composed/expanded):
	// writing city.toml from the composed snapshot would bake expansions into the
	// file.
	editCfg, err := loadCityConfigForEditFS(fsys.OSFS{}, filepath.Join(cs.cityPath, "city.toml"))
	if err != nil {
		return config.Rig{}, fmt.Errorf("loading config: %w", err)
	}
	// Authoritative under-lock duplicate-name guard: the pre-lock check on the
	// composed snapshot can be stale (a concurrent create, or a local `gc rig add`
	// the reconciler has not reloaded). Matches the retired
	// configedit.Editor.CreateRig 409-on-any-name-match contract; config-level
	// re-add idempotency is owned by the C4 request_id state machine.
	if rigConfigHasRigNamed(editCfg, r.Name) {
		return config.Rig{}, fmt.Errorf("%w: rig %q", configedit.ErrAlreadyExists, r.Name)
	}
	// Register the city dolt config so the beads-init path can read the
	// process-global lifecycle fields — but only if absent: the controller owns a
	// persistent boot-time registration (startBeadsLifecycle) that this per-request
	// window must never delete. (The CLI wrapper registers unconditionally because
	// it is a short-lived process that owns its map.)
	if cityUsesBdStoreContract(cs.cityPath) && cityDoltConfigHasLifecycleFields(editCfg.Dolt) {
		if registerCityDoltConfigIfAbsent(cs.cityPath, editCfg.Dolt) {
			defer clearCityDoltConfig(cs.cityPath)
		}
	}

	resultRig, res, err := rig.Provision(cs.rigProvisionDeps(editCfg, r, depOnStep), rig.ProvisionRequest{
		Name:          r.Name,
		Path:          r.Path,
		Prefix:        r.Prefix,
		DefaultBranch: r.DefaultBranch,
	})
	if err != nil {
		return config.Rig{}, err
	}
	if res.PostProvisionErr != nil {
		log.Printf("api: rig create: post-provision: %v", res.PostProvisionErr)
	}
	return resultRig, nil
}

// rigProvisionDeps assembles the rig.Deps for a controller-side git_url provision.
// It is split out of provisionRigWrite so the wide Deps literal and its
// PostProvision hook do not dominate that function's complexity; the wiring is
// unchanged.
func (cs *controllerState) rigProvisionDeps(editCfg *config.City, r config.Rig, depOnStep func(rig.ProvisionStep)) rig.Deps {
	return rig.Deps{
		FS:       fsys.OSFS{},
		CityPath: cs.cityPath,
		Cfg:      editCfg,
		// Re-assert containment right before the rig directory is created; narrows
		// the check-to-MkdirAll window without closing it.
		BeforeMkdir:  func(p string) error { return assertRigPathWithinCity(cs.cityPath, p) },
		InitStore:    controllerStateInitRigDirIfReady,
		InitAndHook:  initAndHookDir,
		ComposePacks: ensureBundledRigImportsInstalled,
		WriteRoutes: func(cp string, c *config.City) error {
			return writeAllRigRoutes(collectRigRoutes(cp, c))
		},
		ProbeBranch:         func(p string) (string, string) { return git.New(p).ProbeDefaultBranchFrom() },
		ResolveRegistryPack: cachedRegistryPackSource,
		NormalizeScopes: func(cp string, c *config.City) error {
			return normalizeCanonicalBdScopeFiles(cp, c, io.Discard)
		},
		PrepareAdopt: prepareRigAdoptProviderState,
		ReadStorePrefix: func(p string) (string, error) {
			return rigAdoptStorePrefix(cs.cityPath, p)
		},
		StoreContract: cityUsesBdStoreContract,
		DoltSkip:      gcDoltSkip,
		// The API form of gc rig add's hosted-city refusal: a rig created
		// here on a city whose work store is a hosted project would have no
		// store, and the API cannot adopt a connected one.
		CheckRigStore: func(string, bool) error {
			return rigCreateHostedCityRefusal(cs.cityPath)
		},
		// The same shared bead store refusal as gc rig add: the rig this
		// creates is worked as soon as the provision commits. The override
		// is read from this process's environment, the supervisor's.
		CheckSharedStore: func(rigName, rigPath string) ([]string, error) {
			return checkSharedRigStore(cs.cityPath, cs.cityName, editCfg, rigName, rigPath, sharedStoreRigCreate, log.Writer(), "api: rig create")
		},
		OnStep: depOnStep,
		PostProvision: func(pc rig.ProvisionContext) error {
			cs.rigPostProvisionLocal(r.Name, pc)
			return nil
		},
	}
}

// rigPostProvisionLocal runs the rig-local infrastructure the CLI installs after a
// provision commits: .gitignore entries, agent hooks, formula resolution, and the
// .beads/.env root marker. Every step is best-effort — a failure is logged, never
// returned, because the rig is already committed to disk. It deliberately DROPS the
// CLI's controller-reload + store-accessible wait: G17 forbids the controller
// dialing its own socket mid-request, and mutateAndPokeLocked's refresh already
// makes the controller see the rig. Split out of the Deps literal to keep
// provisionRigWrite's nesting shallow; the behavior is unchanged.
func (cs *controllerState) rigPostProvisionLocal(rigName string, pc rig.ProvisionContext) {
	if err := ensureGitignoreEntries(fsys.OSFS{}, pc.RigPath, rigGitignoreEntries); err != nil {
		log.Printf("api: rig create: writing .gitignore: %v", err)
	}
	if ih := pc.Cfg.Workspace.InstallAgentHooks; len(ih) > 0 {
		resolver := func(name string) string { return config.BuiltinFamily(name, pc.Cfg.Providers) }
		if err := hooks.InstallWithResolver(fsys.OSFS{}, cs.cityPath, pc.RigPath, ih, resolver); err != nil {
			log.Printf("api: rig create: installing agent hooks: %v", err)
		}
	}
	reloadedCfg, _, _ := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cs.cityPath, "city.toml"))
	if reloadedCfg != nil {
		layers, ok := reloadedCfg.FormulaLayers.Rigs[rigName]
		if !ok || len(layers) == 0 {
			layers = reloadedCfg.FormulaLayers.City
		}
		if len(layers) > 0 {
			if rfErr := ResolveFormulas(pc.RigPath, layers); rfErr != nil {
				log.Printf("api: rig create: resolving formulas: %v", rfErr)
			}
		}
	}
	if err := writeBeadsEnvGTRoot(fsys.OSFS{}, pc.RigPath, cs.cityPath); err != nil {
		log.Printf("api: rig create: writing .beads/.env: %v", err)
	}
}

// ensurePublicGitHost SSRF-fences the host of a rig-clone git URL before git
// runs, delegating to the shared internal/ssrf fence (also used by the pack
// import path) so the two callers cannot drift. The clone path uses the
// FAIL-CLOSED ResolvePublicHostStrict variant: a resolution error blocks (the
// clone is a fresh SSRF surface where an attacker can force a SERVFAIL to slip
// past a fail-open fence and then win the DNS-rebinding TOCTOU at git's own
// re-resolution). The pack path stays on the fail-open EnsurePublicHost.
//
// On success it returns the http.curloptResolve override (HOST:PORT:ADDR[,ADDR])
// that PINS the fence-approved address for the clone, so git connects to exactly
// the IP the fence validated instead of re-resolving the name — the connection-
// time destination control that closes the DNS-rebinding TOCTOU. It returns ""
// (with a nil error) when there is nothing to pin: a non-URL form (scp/bare/ext,
// which git.Clone's scheme allowlist refuses before it connects) or a literal-IP
// host (the URL already names the address). A blocked host is a validation error
// so the async handler maps it to a blocked_host request.failed code.
func ensurePublicGitHost(gitURL string) (resolveOverride string, err error) {
	u, perr := url.Parse(strings.TrimSpace(gitURL))
	if perr != nil || u == nil || u.Hostname() == "" {
		return "", nil
	}
	ips, rerr := ssrf.ResolvePublicHostStrict(u.Hostname())
	if rerr != nil {
		return "", fmt.Errorf("%w: git host is blocked: %w", configedit.ErrValidation, rerr)
	}
	if len(ips) == 0 {
		return "", nil // literal-IP host: git connects to the named address, no name to pin
	}
	port := u.Port()
	if port == "" {
		port = "443" // https-only per git.Clone's scheme allowlist
	}
	addrs := make([]string, len(ips))
	for i, ip := range ips {
		addrs[i] = ip.String()
	}
	return fmt.Sprintf("%s:%s:%s", u.Hostname(), port, strings.Join(addrs, ",")), nil
}

// UpdateRig partially updates a rig in city.toml.
func (cs *controllerState) UpdateRig(name string, patch api.RigUpdate) error {
	return cs.mutateAndPoke(func() error {
		var updatedBindings []config.Rig
		if strings.TrimSpace(patch.Path) != "" {
			cfg, err := loadCityConfig(cs.cityPath, io.Discard)
			if err != nil {
				return fmt.Errorf("load rig before updating its path: %w", err)
			}
			resolveRigPaths(cs.cityPath, cfg.Rigs)
			for i := range cfg.Rigs {
				if cfg.Rigs[i].Name != name {
					continue
				}
				newPath := strings.TrimSpace(patch.Path)
				if !filepath.IsAbs(newPath) {
					newPath = filepath.Join(cs.cityPath, newPath)
				}
				if !samePath(cfg.Rigs[i].Path, newPath) {
					// Detach before city.toml changes. A failed write leaves the old
					// configured path resolvable through its physical record so retry
					// remains safe; the new root receives its own admission later.
					if err := removeProviderScopeOwnershipRecord(cs.cityPath, "rig:"+name); err != nil {
						return fmt.Errorf("retiring provider scope ownership: %w", err)
					}
				}
				cfg.Rigs[i].Path = newPath
				updatedBindings = append([]config.Rig(nil), cfg.Rigs...)
				break
			}
		}
		if err := cs.editor.UpdateRig(name, configedit.RigUpdate{
			Path:          patch.Path,
			Prefix:        patch.Prefix,
			DefaultBranch: patch.DefaultBranch,
			Suspended:     patch.Suspended,
		}); err != nil {
			return err
		}
		if len(updatedBindings) != 0 {
			if err := config.PersistRigSiteBindings(fsys.OSFS{}, cs.cityPath, updatedBindings); err != nil {
				return fmt.Errorf("persist updated rig site binding: %w", err)
			}
		}
		return nil
	})
}

// DeleteRig removes a rig from city.toml.
func (cs *controllerState) DeleteRig(name string) error {
	return cs.mutateAndPoke(func() error {
		// Retire the configured label before editing city.toml. If the config
		// write fails, the still-configured rig resolves through its detached
		// path record and a retry can finish the removal.
		if err := removeProviderScopeOwnershipRecord(cs.cityPath, "rig:"+name); err != nil {
			return fmt.Errorf("retiring provider scope ownership: %w", err)
		}
		return cs.editor.DeleteRig(name)
	})
}

// CreateProvider adds a new city-level provider to city.toml.
func (cs *controllerState) CreateProvider(name string, spec config.ProviderSpec) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.CreateProvider(name, spec)
	})
}

// UpdateProvider partially updates an existing city-level provider.
func (cs *controllerState) UpdateProvider(name string, patch api.ProviderUpdate) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.UpdateProvider(name, configedit.ProviderUpdate{
			DisplayName:        patch.DisplayName,
			Base:               patch.Base,
			Command:            patch.Command,
			ACPCommand:         patch.ACPCommand,
			Args:               patch.Args,
			ACPArgs:            patch.ACPArgs,
			ArgsAppend:         patch.ArgsAppend,
			PromptMode:         patch.PromptMode,
			PromptFlag:         patch.PromptFlag,
			ReadyDelayMs:       patch.ReadyDelayMs,
			Env:                patch.Env,
			OptionsSchemaMerge: patch.OptionsSchemaMerge,
			OptionsSchema:      patch.OptionsSchema,
			OptionDefaults:     patch.OptionDefaults,
		})
	})
}

// DeleteProvider removes a city-level provider from city.toml.
func (cs *controllerState) DeleteProvider(name string) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.DeleteProvider(name)
	})
}

// SetAgentPatch creates or replaces an agent patch in city.toml.
func (cs *controllerState) SetAgentPatch(patch config.AgentPatch) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.SetAgentPatch(patch)
	})
}

// DeleteAgentPatch removes an agent patch from city.toml.
func (cs *controllerState) DeleteAgentPatch(name string) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.DeleteAgentPatch(name)
	})
}

// SetRigPatch creates or replaces a rig patch in city.toml.
func (cs *controllerState) SetRigPatch(patch config.RigPatch) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.SetRigPatch(patch)
	})
}

// DeleteRigPatch removes a rig patch from city.toml.
func (cs *controllerState) DeleteRigPatch(name string) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.DeleteRigPatch(name)
	})
}

// SetProviderPatch creates or replaces a provider patch in city.toml.
func (cs *controllerState) SetProviderPatch(patch config.ProviderPatch) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.SetProviderPatch(patch)
	})
}

// DeleteProviderPatch removes a provider patch from city.toml.
func (cs *controllerState) DeleteProviderPatch(name string) error {
	return cs.mutateAndPoke(func() error {
		return cs.editor.DeleteProviderPatch(name)
	})
}

func captureConfigMutationSnapshot(cityPath string) (*configMutationSnapshot, error) {
	snapshot := newConfigMutationSnapshot(cityPath)
	capture := snapshot.captureFile

	cityToml, err := cityTomlRollbackPath(fsys.OSFS{}, cityPath)
	if err != nil {
		return nil, fmt.Errorf("resolving city.toml for rollback snapshot: %w", err)
	}

	for _, path := range []string{
		cityToml,
		filepath.Join(cityPath, ".gc", "site.toml"),
		filepath.Join(cityPath, "pack.toml"),
		filepath.Join(cityPath, packman.LockfileName),
	} {
		if err := capture(path); err != nil {
			return nil, err
		}
	}

	agentTree, err := fsys.SnapshotTree(fsys.OSFS{}, filepath.Join(cityPath, "agents"))
	if err != nil {
		return nil, fmt.Errorf("snapshotting agent scaffolds: %w", err)
	}
	snapshot.agentTree = agentTree

	// SnapshotTree preserves a symlinked agents/<name>/agent.toml as a link
	// entry but never the bytes behind it, while the forward agent mutation
	// path (WriteLocalDiscoveredAgentSuspended / removeAgentTomlConvention)
	// writes or removes the *resolved target*. Capture the resolved-target
	// bytes here — symmetric with city.toml/site.toml above — so restore()
	// rewrites the operator's checked-out agent.toml content after the tree
	// restore re-creates the link, closing the ga-lurp5d rollback gap.
	agentsDir := filepath.Join(cityPath, "agents")
	agentEntries, err := os.ReadDir(agentsDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("listing agents for symlinked agent.toml snapshot: %w", err)
	}
	for _, entry := range agentEntries {
		if !entry.IsDir() {
			continue
		}
		agentTomlPath := filepath.Join(agentsDir, entry.Name(), "agent.toml")
		info, lstatErr := os.Lstat(agentTomlPath)
		if lstatErr != nil {
			if os.IsNotExist(lstatErr) {
				continue
			}
			return nil, fmt.Errorf("inspecting agents/%s/agent.toml: %w", entry.Name(), lstatErr)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			// Regular-file agent.toml content is captured and restored by the
			// tree snapshot; only symlinked targets need separate handling.
			continue
		}
		if err := capture(agentTomlPath); err != nil {
			return nil, err
		}
	}

	return snapshot, nil
}

func newConfigMutationSnapshot(cityPath string) *configMutationSnapshot {
	return &configMutationSnapshot{
		cityPath: cityPath,
		files:    make(map[string][]byte),
		existed:  make(map[string]bool),
	}
}

// captureFile records path's bytes (or its absence) for restore.
func (s *configMutationSnapshot) captureFile(path string) error {
	// Snapshot at the resolved symlink target: restore writes with a
	// temp-file + rename, and renaming over the unresolved path would
	// replace a symlinked config with a regular file (the ga-lurp5d
	// failure mode). Resolve-only — restores write the original bytes
	// back, so the key-loss rewrite guard does not apply.
	path, err := fsys.ResolveSymlinks(fsys.OSFS{}, path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		s.files[path] = data
		s.existed[path] = true
	case os.IsNotExist(err):
		s.existed[path] = false
	default:
		return fmt.Errorf("reading %s: %w", path, err)
	}
	return nil
}

// capturePackFilesSnapshot records the files a pack import add/remove may
// write: pack.toml, packs.lock, and city.toml (for city-level [imports]).
func capturePackFilesSnapshot(cityPath string) (*configMutationSnapshot, error) {
	snapshot := newConfigMutationSnapshot(cityPath)
	for _, path := range []string{
		filepath.Join(cityPath, "city.toml"),
		filepath.Join(cityPath, "pack.toml"),
		filepath.Join(cityPath, packman.LockfileName),
	} {
		if err := snapshot.captureFile(path); err != nil {
			return nil, err
		}
	}
	return snapshot, nil
}

func (s *configMutationSnapshot) restore() error {
	var restoreErr error

	if s.agentTree != nil {
		if err := s.agentTree.Restore(fsys.OSFS{}); err != nil {
			restoreErr = errors.Join(restoreErr, fmt.Errorf("restoring agent scaffolds: %w", err))
		}
	}

	for path, existed := range s.existed {
		if !existed {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				restoreErr = errors.Join(restoreErr, fmt.Errorf("removing %s: %w", path, err))
			}
			continue
		}
		if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, s.files[path]) {
			// Unchanged: rewriting would only churn mtimes and wake the
			// config watcher for a no-op reload.
			continue
		}
		if err := fsys.WriteFileAtomic(fsys.OSFS{}, path, s.files[path], 0o644); err != nil {
			restoreErr = errors.Join(restoreErr, fmt.Errorf("restoring %s: %w", path, err))
		}
	}

	return restoreErr
}

// changedOnDisk reports whether the files a captureConfigMutationSnapshot
// snapshot holds no longer match it on disk, or can no longer be read to tell.
func (s *configMutationSnapshot) changedOnDisk() bool {
	now, err := captureConfigMutationSnapshot(s.cityPath)
	return err != nil ||
		!maps.Equal(s.existed, now.existed) ||
		!maps.EqualFunc(s.files, now.files, bytes.Equal) ||
		!s.agentTree.Equal(now.agentTree)
}

func (cs *controllerState) mutateAndPoke(mutate func() error) error {
	// Keep unvalidated writes and rollback inside the publication transaction.
	// A reload must not cache a rejected raw patch while publishing an older
	// accepted composed config. This also serializes config snapshots across
	// concurrent API edits, so rollback cannot overwrite another edit.
	cs.publishMu.Lock()
	defer cs.publishMu.Unlock()
	return cs.mutateAndPokeLocked(mutate)
}

// mutateAndPokeLocked is mutateAndPoke for a config transaction, which
// already holds publishMu (withConfigTransaction takes it before the
// configedit.Editor lock).
func (cs *controllerState) mutateAndPokeLocked(mutate func() error) (err error) {
	// The write changes the config files before it marks the reload pending,
	// so ReadyWork must see it in progress throughout (configFreshness).
	cs.freshness.beginChange()
	defer cs.freshness.endChange()
	var snapshot *configMutationSnapshot
	if cs.cityPath != "" {
		snapshot, err = captureConfigMutationSnapshot(cs.cityPath)
		if err != nil {
			return fmt.Errorf("snapshotting current city config: %w", err)
		}
	}
	// Deferred after endChange, so it runs first: the reload is pending before
	// the write stops being in progress. A failed write marks it too when it
	// left disk off the snapshot, failing partway or failing to roll back: the
	// controller still holds the config it published, and the config watcher
	// may never see the change (it skips .gc/, where a rig rebind writes
	// site.toml first). One that left disk as it found it marks nothing.
	defer func() {
		if err != nil && (snapshot == nil || !snapshot.changedOnDisk()) {
			return
		}
		if cs.configDirty != nil {
			cs.configDirty.Store(true)
		}
		cs.wakeOf().WakeMaintenance()
	}()
	if err = mutate(); err != nil {
		return err
	}
	revision, err := cs.refreshConfigSnapshot()
	if err == nil {
		cs.markConfigMutationPending(revision)
	}
	if err != nil {
		if snapshot != nil {
			if restoreErr := snapshot.restore(); restoreErr != nil {
				restoreFailure := fmt.Errorf("restoring previous city config: %w", restoreErr)
				return fmt.Errorf("refreshing updated city config: %w", errors.Join(err, restoreFailure))
			}
		}
		return fmt.Errorf("refreshing updated city config: %w", err)
	}
	return nil
}

func (cs *controllerState) refreshConfigSnapshot() (string, error) {
	if cs.cityPath == "" || cs.cfg == nil {
		return "", nil
	}

	nextCfg, revision, err := cs.loadCurrentConfigSnapshot()
	if err != nil {
		return "", fmt.Errorf("loading updated city config: %w", err)
	}
	if revision == "" {
		return "", errors.New("computed empty config revision")
	}

	cs.mu.RLock()
	sp := cs.sp
	cs.mu.RUnlock()
	cs.update(nextCfg, sp)
	return revision, nil
}

func (cs *controllerState) loadCurrentConfigSnapshot() (*config.City, string, error) {
	nextCfg, prov, err := loadCityConfigWithBuiltinPacks(cs.cityPath, extraConfigFiles...)
	if err != nil {
		return nil, "", err
	}
	applyFeatureFlags(nextCfg)
	applyRuntimeCityIdentity(nextCfg, cs.cityName)
	revision := config.Revision(fsys.OSFS{}, prov, nextCfg, cs.cityPath)
	return nextCfg, revision, nil
}

// Enqueue asks the controller to reconcile keys promptly, through the
// controller wake. Under the legacy reconciler it is the old Poke: a
// non-blocking signal dropped when one is already pending, with the
// control-dispatch key going to the control-dispatcher signal instead.
func (cs *controllerState) Enqueue(keys ...reconcilekey.Key) {
	if cs == nil {
		return
	}
	cs.wakeOf().Enqueue(wakeReasonAPI, keys...)
}

// ResetSessionCircuitBreaker clears a configured named session's respawn
// circuit breaker after an API kill (api.SessionKillHooks): the clear the
// controller socket performs for `gc session kill`, in this process.
func (cs *controllerState) ResetSessionCircuitBreaker(sessionID, identity string) error {
	return resetSessionCircuitBreakerState(cs.Stores().Sessions().Store, sessionID, identity, defaultSessionCircuitBreaker())
}

// RecordSessionKillStop records an API kill's stop metric, as `gc session
// kill` does (api.SessionKillHooks).
func (cs *controllerState) RecordSessionKillStop(info session.Info) {
	recordSessionKillStop(info, nil, cs.Config())
}

var _ api.SessionKillHooks = (*controllerState)(nil)

// WaitForSessionCommandable waits until the controller has reconciled an async
// session create into a lifecycle state that can accept normal commands.
func (cs *controllerState) WaitForSessionCommandable(ctx context.Context, sessionID string) (session.Info, error) {
	store := cs.Stores().Sessions().Store
	if store == nil {
		return session.Info{}, errors.New("session bead store is unavailable")
	}
	catalog, err := workerSessionCatalogWithConfig(cs.CityPath(), store, cs.SessionProvider(), cs.Config())
	if err != nil {
		return session.Info{}, err
	}

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		info, err := catalog.Get(sessionID)
		if err != nil {
			return session.Info{}, err
		}
		if info.Closed {
			return session.Info{}, fmt.Errorf("session is closed: %s", sessionID)
		}
		switch info.State {
		case session.StateActive, session.StateAwake, session.StateAsleep, session.StateSuspended, session.StateQuarantined:
			return info, nil
		case session.StateStartPending, session.StateCreating, "":
		default:
			return session.Info{}, fmt.Errorf("session %s reached non-commandable state %q", sessionID, info.State)
		}

		select {
		case <-ctx.Done():
			return session.Info{}, fmt.Errorf("session %s did not become commandable: %w", sessionID, ctx.Err())
		case <-ticker.C:
		}
	}
}

// ServiceRegistry returns the workspace service registry.
func (cs *controllerState) ServiceRegistry() workspacesvc.Registry {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return cs.services
}

// WebhookDispatcher implements api.WebhookDispatchProvider — the H1/E0.5 dispatch
// seam the supervisor webhook receiver (E3/E6) fires verified+matched deliveries
// through. It returns an adapter that dispatches a pre-resolved order through the
// same launchResolvedDispatch → dispatchOne core the controller tick loop uses.
//
// The adapter builds a fresh, detached memoryOrderDispatcher per delivery from the
// CURRENT cfg (read under the hot-reload lock) so a webhook dispatch reflects a
// config reload without a rebuild hook and never races the controller's live
// dispatcher (cr.od, which is owned by the orders lane — see orders_lane.go — and
// may be nil for a webhook-only city). The seam's Dispatch path consults no per-tick
// dispatcher state (cooldown cache, open-work gate) — it validates required params,
// refuses an order its scope's backend rules out, writes the tracking bead, and
// launches dispatchOne — and the order's own timeout bounds the async work. The one
// piece of state that must outlive a delivery is the set of orders already reported
// as inapplicable, so every per-delivery instance shares the controller's
// webhookInapplicableReports and the report stays once per controller boot.
func (cs *controllerState) WebhookDispatcher() orderdispatch.Dispatcher {
	return controllerWebhookDispatcher{cs: cs}
}

// controllerWebhookDispatcher adapts controllerState into orderdispatch.Dispatcher.
type controllerWebhookDispatcher struct{ cs *controllerState }

func (d controllerWebhookDispatcher) Dispatch(ctx context.Context, req orderdispatch.DispatchRequest) (orderdispatch.DispatchResult, error) {
	return d.dispatcher().Dispatch(ctx, req)
}

// dispatcher builds the per-delivery dispatcher Dispatch fires through, reading
// the controller's live config, recorder and storage binding under the
// hot-reload lock. It is separate from Dispatch so what this seam hands the
// dispatcher is assertable without firing a delivery: the routes are the whole
// reason a webhook-fired wisp lands in the same graph store a tick-fired one
// does, and they arrive as a constructor argument that nothing downstream
// re-resolves.
func (d controllerWebhookDispatcher) dispatcher() *memoryOrderDispatcher {
	cs := d.cs
	cs.mu.RLock()
	cfg := cs.cfg
	routes := cs.storageRoutes
	var rec events.Recorder = cs.eventProv
	cs.mu.RUnlock()
	if rec == nil {
		// dispatchOne records OrderFired/Completed/Failed unconditionally; a
		// discard recorder keeps it panic-free when the city has events disabled.
		rec = events.Discard
	}
	md := newMemoryOrderDispatcher(routes, nil, cs.cityPath, cfg, rec, os.Stderr)
	md.inapplicableReported = &cs.webhookInapplicableReports
	return md
}

// ExtMsgServices returns the external messaging services.
func (cs *controllerState) ExtMsgServices() *extmsg.Services {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return cs.extmsgSvc
}

// AdapterRegistry returns the external messaging adapter registry.
func (cs *controllerState) AdapterRegistry() *extmsg.AdapterRegistry {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return cs.adapterReg
}

// RigGraphRelicFree reports whether rig's own store is proven to hold no graph
// row (the S4 relic-free predicate), so API readers may skip it as a graph
// leg. A city that relocates nothing answers false: there the rig store IS
// where the rig's graph rows live, and nothing is skipped.
func (cs *controllerState) RigGraphRelicFree(rig string) bool {
	cs.mu.RLock()
	routes := cs.storageRoutes
	cs.mu.RUnlock()
	return splitRigGraphRelicFree(routes, rig)
}
