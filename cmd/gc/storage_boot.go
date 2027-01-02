package main

// Storage-class routing at boot: registry → effective config → plan → verdict
// → routes.
//
// This is the one place a controller process decides where each coordination
// class is served from, and it decides it once. The registry is built and
// frozen here, the plan is resolved here, the convergence verdict is taken
// here, and the opened engine is held here for the life of the process. Live
// storage handles are immutable, so a config reload that changes [storage]
// refuses the whole reload rather than re-entering this file — the check is
// config.StorageReloadRequiresRestart, wired in CityRuntime.reloadConfigTraced.
//
// # No config is a bypass, not an equivalent path
//
// A city with no [storage] section short-circuits at the top of the gate,
// before a registry is constructed, before a plan is resolved, and before a
// single byte is read from a binding root. Routes are nil, every class resolver
// stays the identity it is today, and the compatibility claim is therefore true
// by construction rather than by an equivalence argument over two code paths
// that happen to agree. TestStorageGateBypassesEverythingWithoutConfig pins it.
//
// The bypass asks exactly one question first, and the question is not about
// configuration: has this city ever served its infrastructure classes from a
// binding? That is one read of one path in the city's own .gc, absent on every
// city the compatibility contract was written for, and it costs them a failed
// open and nothing else — no registry, no plan, no binding root. It is here
// because without it the deletion of the [storage] section was the one edit
// that walked past every hold in this file, and the refusals were arranged so
// that an operator trying to undo a split would find it.
//
// Always resolving the default plan was the alternative and was rejected: plan
// resolution takes pinned Work inputs whose drift checks are a refusal mode,
// and a city that never authored [storage] must not gain one.
//
// # Boot refuses; it never migrates
//
// The verdict this gate takes is three-valued in effect: serve, bypass, or
// refuse. There is no fourth arm that fixes anything. A city whose config names
// a binding it has not converged on is a city whose infrastructure state is
// somewhere other than where its readers are about to look, and the only safe
// thing a booting binary can do about that is stop and say so — with the name
// of the command that performs the move. See infra_class_migrate.go for why the
// copy cannot be on this path.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/storebinding"
	"github.com/gastownhall/gascity/internal/storebinding/beadsworkspace"
	"github.com/gastownhall/gascity/internal/storeref"
)

// storageSupportedTopologyStatement is the one sentence describing what this
// build can serve. It is a constant because the boot refusal, the migrate
// command and the documentation must all describe the same runtime.
const storageSupportedTopologyStatement = "This build serves the whole infrastructure split or none of it: either every class stays on the reserved \"work\" binding, or work stays there and graph/sessions/messaging/orders/nudges all move to one shared binding."

// storageRoutes is the opened non-work binding of a resolved plan, keyed by the
// class it serves.
//
// A nil *storageRoutes is the identity routing every city has today, which is
// why the accessor is a method on the pointer and tolerates nil: the no-config
// path passes nil and every class resolver takes the same branch it takes now.
type storageRoutes struct {
	// stores maps a coordination class to the store that serves it. Only
	// classes assigned to a non-work binding appear; a class routed to the
	// reserved work binding is absent, so it falls through to the work store
	// the caller already holds.
	stores map[coordclass.Class]beads.Store
	// closers owns the durable resources the opened bindings hold, in open
	// order. The process closes them once, on shutdown.
	closers []io.Closer
	// binding names the non-work binding these routes were opened from, for
	// diagnostics.
	binding string
	// emitCityPath is the city whose event log these routes' class stores
	// append bead.* events to, and it is set on exactly one construction:
	// the one-shot CLI funnel's (cli_storage_routes.go). openStorageRoutes
	// leaves it empty, so the controller's routes carry no emit target and
	// its CachingStore stays the only emitter on that side — see
	// class_store_emit.go for why the two must not both emit.
	emitCityPath string
	// caches are the CachingStores the controller put over these routes'
	// engines (withControllerCache). close stops their background work before
	// the engines they read go away.
	caches []*beads.CachingStore
	// relics records, per binding store, whether the boot-time census found a
	// bead — open or closed — outside the namespaces that binding declares.
	//
	// ABSENT MEANS UNKNOWN, and unknown means "assume relics" — see
	// hasLegacyResidents. A process that never censused, or a binding whose
	// mint bit is off so the answer would not matter, must not read as clean.
	//
	// Keying a map on beads.Store is safe here for the same confined reason
	// residencyBindingsFromRoutes gives: every key comes from this struct's own
	// stores map, which holds what storage boot opened. The keys are the bare
	// engines the census read.
	relics map[beads.Store]bool
	// rigMarkers locates the per-rig import records the S4 relic-free
	// predicate reads (rigGraphRelicFree). Nil means unknown, and unknown keeps
	// every rig's relic leg.
	rigMarkers *rigGraphMarkers
	// mint memoizes the class bindings the router mints over, for the class
	// stores the routes held when it was derived (city_stores.go). A rewrite
	// in place (withControllerCache, withCLIEmission) is noticed on the next
	// read, so nothing here has to invalidate it.
	mint atomic.Pointer[routesBindings]
	// bootVerdict is the containment verdict the gate served these routes
	// on — converged, or stranded and serving degraded — and target the
	// binding it is about. The controller's strand recheck starts from it, so
	// it publishes only a CHANGE from what boot already recorded.
	bootVerdict infraMigrationReport
	target      infraBindingTarget
	// bootVerdictDuration is how long the boot gate's own check (the one that
	// produced bootVerdict) took to run, measured the same way a recheck
	// tick's lastCheckDuration is: from just before the check to just after
	// it returns, excluding everything storageBootGateWith does with the
	// result afterward. publishBootContainmentLease feeds it to
	// strandRecheckFreshness in place of a recheck tick's lastCheckDuration,
	// so the very first lease's freshness budget is sized from how expensive
	// THIS city's check actually was, not from a check duration of zero.
	bootVerdictDuration time.Duration
	// lease is this process's live containment lease for target: the boot
	// verdict above, then every definitive strand-recheck tick after it
	// (storage_containment_lease.go). Nil until the first report that
	// captures a basis. Never persisted — Option D of the design — and read
	// only by servedContainmentLease, via the controller socket's
	// "storage-verdict" case (controller.go).
	lease atomic.Pointer[containmentLease]
}

// servedContainmentLease returns the containment lease the process
// registered to serve cityPath is currently publishing, or ok=false when no
// routes are registered for it (an older controller's reply, and a process
// mid-boot before registerResidencyRoutes runs, both look like this to a
// caller) or when routes are registered and no lease is published for them:
// before CityRuntime.run publishes the boot verdict; after a boot that had
// no basis to publish (genesis, a legacy-marker back-fill, a failed
// capture), until the first definitive recheck tick, at least a full
// strandRecheckInterval later; and after the recheck withdrew the lease,
// until a definitive tick publishes one again (strandRecheck.tick).
func servedContainmentLease(cityPath string) (*containmentLease, bool) {
	entry, ok := registeredResidencyEntry(cityPath)
	if !ok || entry.routes == nil {
		return nil, false
	}
	lease := entry.routes.lease.Load()
	if lease == nil {
		return nil, false
	}
	return lease, true
}

// publishBootContainmentLease publishes routes' boot verdict as this
// process's first containment lease, the moment it is called (CityRuntime's
// run, after route registration). routes.bootVerdict carries no basis for an
// outcome that never ran confirmInfraContainment's work-store read —
// notably genesis, which recordInfraGenesis produces directly — and
// newContainmentLease is the one place that distinguishes that case, so
// there is nothing else for this function to check.
//
// The boot verdict's own check duration (routes.bootVerdictDuration) is
// measured the same way a recheck tick's lastCheckDuration is, so this seeds
// the freshness budget as 2×strandRecheckIntervalFloor + 2×bootVerdictDuration
// — doubling the boot duration as well as the floor interval, since there is
// no earlier check to measure it against, the way a recheck tick's own d
// stands for itself in strandRecheckFreshness's formula. With no measurement
// to rely on (bootVerdictDuration == 0, e.g. the tests that build routes
// directly) this reduces to 2×strandRecheckIntervalFloor, the SAME floor
// interval the first recheck tick itself starts the adaptive cadence from.
// TakenAt is the check itself (bootVerdict.CheckedAt), not this call, which
// can run later in boot — so the budget already starts being spent on
// whatever boot does in between, not only on the wait for the first recheck
// tick.
func publishBootContainmentLease(routes *storageRoutes) {
	if routes == nil || containmentLeaseDisabled() {
		return
	}
	freshMS := strandRecheckFreshness(strandRecheckIntervalFloor, 2*routes.bootVerdictDuration).Milliseconds()
	takenAt := routes.bootVerdict.CheckedAt
	if takenAt.IsZero() {
		takenAt = time.Now()
	}
	if lease := newContainmentLease(routes.target, routes.bootVerdict, freshMS, takenAt); lease != nil {
		routes.lease.Store(lease)
	}
}

// hasLegacyResidents reports the boot census's verdict for a binding store.
//
// The default is the pessimistic one on every path that could skip the census:
// a nil receiver, an uncensused process, and a store the census never reached
// all answer true. Retirement is the claim that needs evidence.
func (r *storageRoutes) hasLegacyResidents(store beads.Store) bool {
	if r == nil {
		return true
	}
	// The controller's class accessors hand out its cache over the engine the
	// census read, so the lookup goes under it. Only the cache: the one-shot
	// funnel's emitter is left as it is.
	if cache, ok := store.(*beads.CachingStore); ok {
		store = cache.Backing()
	}
	verdict, censused := r.relics[store]
	if !censused {
		return true
	}
	return verdict
}

// censusBindingRelics takes the once-per-process live read that turns
// ClassBinding.HasLegacyResidents from a pessimistic default into an
// observation.
//
// It runs only for a binding whose mint bit already verified, which is both a
// cost bound and a statement of what the answer is for: probe retirement needs
// BOTH halves, so a binding that does not mint truthfully pays nothing to learn
// an answer that cannot change its plans.
//
// Since ga-qdt5y.18 this verdict is load-bearing on `gc bd`'s by-id path, which
// is the busiest one-shot route in the CLI: the door no longer keeps a probe of
// its own, so a binding certified clean here is a binding that path will not
// read. A false clean is a lost bead, which is why every unknown answers true.
//
// # The cost, and why it is paid rather than written down
//
// The verdict covers the binding's WHOLE history and not its working set, so
// it is never free: a store that answers it itself (beads.NamespaceCensus)
// costs 0.4ms at 1k rows and 3.2ms at 10k, and one that has to be listed
// instead costs 97ms at 10k (internal/storeref/relic_census_bench_test.go).
// "Once per process" is what bounds it — the one-shot funnel takes it inside a
// sync.Once per city (cliStorageRoutes) and the controller takes it once at boot
// — and the verdict lives in the routes value those callers already hold.
//
// It is deliberately NOT remembered on disk. A note saying "this binding holds
// relics" is a status file: it survives an operator rebuilding or re-pointing
// the binding, nothing clears it, and a later `gc` then keeps or retires a probe
// on a verdict no store agrees with. Querying live state is the house rule
// (AGENTS.md), so the answer stays a read and the saving comes from making the
// read cheaper. TestBootCensusIsLiveAndLeavesNothingOnDisk pins both halves.
func censusBindingRelics(routes *storageRoutes) {
	if routes == nil {
		return
	}
	// Built with the pessimistic default still in force — the census reads the
	// bindings' stores and prefixes, never their relic bits — so this is not
	// circular. A refusal here is carried by the bindings themselves; the
	// census's own error handling is what makes a refused binding keep its
	// probe.
	bindings, _ := residencyBindingsFromRoutes(routes)
	relics := make(map[beads.Store]bool, len(bindings))
	for _, binding := range bindings {
		if !binding.MintsReserved {
			continue
		}
		relics[binding.Leg.Store] = storeref.HasLegacyResidents(binding) // residency:allow — indexes a census result by the binding it was taken from; resolves nothing
	}
	routes.relics = relics
}

// storeFor returns the store serving a class and whether these routes relocate
// it at all. A nil receiver relocates nothing.
func (r *storageRoutes) storeFor(class coordclass.Class) (beads.Store, bool) {
	if r == nil {
		return nil, false
	}
	store, ok := r.stores[class]
	return store, ok
}

// distinctEngines returns each store these routes serve once, in class order:
// one binding engine serves every class assigned to it, so a per-class walk
// would report it once per class.
//
// residency:allow — the binding engines themselves, for the conditional-writes
// preflight and status rows; resolves no bead.
func (r *storageRoutes) distinctEngines() []beads.Store {
	if r == nil {
		return nil
	}
	var engines []beads.Store
	seen := make(map[beads.Store]bool, 1)
	for _, class := range coordclass.Classes() {
		store, ok := r.stores[class]
		if !ok || store == nil || seen[store] {
			continue
		}
		seen[store] = true
		engines = append(engines, store)
	}
	return engines
}

// close releases every engine these routes opened, in reverse open order,
// after stopping the caches over them.
func (r *storageRoutes) close() error {
	if r == nil {
		return nil
	}
	for _, cache := range r.caches {
		cache.StopReconciler()
	}
	var errs []error
	for i := len(r.closers) - 1; i >= 0; i-- {
		if err := r.closers[i].Close(); err != nil {
			errs = append(errs, err)
		}
	}
	r.closers = nil
	return errors.Join(errs...)
}

// storageSplitShape is the class-to-binding arrangement this build recognizes.
type storageSplitShape int

const (
	// storageSplitNone is every class on the reserved work binding. It routes
	// nothing and is exactly today's behavior.
	storageSplitNone storageSplitShape = iota
	// storageSplitWhole is work on the reserved binding and all five
	// infrastructure classes on one shared non-work binding.
	storageSplitWhole
	// storageSplitUnsupported is any other arrangement: a partial move, a
	// per-class fan-out, or work relocated off the reserved binding. The plan
	// machinery can resolve these; this runtime cannot serve them, and routing
	// part of a split by silence is the failure this gate exists to prevent.
	storageSplitUnsupported
)

// storageSplitShapeOf classifies a city's effective class assignment.
//
// It reads only configuration and touches no filesystem, so it is the same
// answer on a city that has migrated and one that has not — which is the point:
// the shape decides whether this runtime CAN serve the city, and convergence
// decides whether it MAY.
func storageSplitShapeOf(storage config.StorageConfig) (storageSplitShape, string) {
	if storage.Classes.Work != config.StorageWorkBinding {
		return storageSplitUnsupported, ""
	}
	shared := storage.Classes.BindingFor(infraMigrationClasses[0])
	for _, class := range infraMigrationClasses[1:] {
		if storage.Classes.BindingFor(class) != shared {
			return storageSplitUnsupported, ""
		}
	}
	if shared == config.StorageWorkBinding {
		return storageSplitNone, ""
	}
	if shared == "" {
		return storageSplitUnsupported, ""
	}
	return storageSplitWhole, shared
}

// storageBootGateOpts are storageBootGate's lease-consuming options (design
// doc §4.4, §4.5 slice 2). The zero value is today's behavior — never
// consult a containment lease, always run the full check — so every
// existing caller of storageBootGate keeps it unchanged.
type storageBootGateOpts struct {
	// lease, true only from the CLI funnel's two call sites
	// (cli_storage_routes.go, via storageBootGateWith), lets
	// confirmInfraConvergenceWith accept a fresh controller-served
	// containment lease instead of re-reading the work store itself
	// (storage_containment_lease_fetch.go). Every other caller — controller
	// boot, the v2 probe, migrate, status, doctor, preflight, reverse, the
	// recheck itself, and every test that does not opt in explicitly —
	// leaves it false and always runs the full check.
	lease bool
	// proveBindingPages, true only from controllerStorageBootGate, reads
	// every page of a converged (marked) binding with PRAGMA quick_check
	// before its convergence is confirmed (proveInfraBindingPages), so a
	// binding damaged while the city was stopped refuses the boot as
	// binding-corrupt instead of serving reads that fail. It costs a scan
	// proportional to the binding's size, which is why only the controller
	// pays it: the one-shot CLI funnel and the v2 probe leave it false.
	proveBindingPages bool
}

// storageBootGate decides how this process serves each coordination class, and
// refuses to start the city when config and reality disagree.
//
// A nil routes value with a nil error is the identity path: the city leaves
// every class on the reserved work binding — by authoring no [storage] at all,
// or by authoring one that says so — and has never served them anywhere else.
// A non-nil error is a refusal, already carrying the operator instruction; the
// caller prints it and stops.
func storageBootGate(cityPath string, cfg *config.City, logPrefix string, rec events.Recorder, stderr io.Writer) (*storageRoutes, error) {
	return storageBootGateWith(cityPath, cfg, logPrefix, rec, stderr, storageBootGateOpts{})
}

// controllerStorageBootGate is storageBootGate for the controller's own boot
// (newCityRuntime): it also proves a converged binding's pages
// (storageBootGateOpts.proveBindingPages) before serving it.
func controllerStorageBootGate(cityPath string, cfg *config.City, logPrefix string, rec events.Recorder, stderr io.Writer) (*storageRoutes, error) {
	return storageBootGateWith(cityPath, cfg, logPrefix, rec, stderr, storageBootGateOpts{proveBindingPages: true})
}

// storageBootGateWith is storageBootGate, threading opts down to
// checkInfraClassConvergenceWith — the only difference opts can make. Only
// the CLI funnel calls it with opts.lease set, and only
// controllerStorageBootGate with opts.proveBindingPages.
func storageBootGateWith(cityPath string, cfg *config.City, logPrefix string, rec events.Recorder, stderr io.Writer, opts storageBootGateOpts) (*storageRoutes, error) {
	// A gc older than the split's recorded floor reads none of it, whatever
	// the config says (storage_min_gc_version.go). One failed stat on a city
	// that has none.
	if err := minGCVersionRefusal(cityPath, gcVersionForFloor()); err != nil {
		return nil, fmt.Errorf("%s: %w", logPrefix, err)
	}

	// The bypass, first — and now with the one question a city that HAS served
	// a split can answer differently from a city that never did.
	//
	// Deleting the whole [storage] section used to be the way past every hold
	// in this file: pointing the classes back at work is refused while the
	// served-binding note stands, but deleting the section that names them
	// reached this line and served everything from the work store while the
	// city's real infrastructure state sat in a binding nothing would read
	// again. The refusal ladder was steering operators into exactly that edit.
	//
	// The compatibility contract survives intact, because the question costs
	// one failed read of one path. A city that never configured storage has no
	// note, takes this branch, and reaches no registry, no plan and no binding
	// root — which is the property the contract was written to protect, and is
	// still pinned as a negative.
	//
	// The shape passed to the hold is the one an absent section resolves to —
	// every class on the work binding — because that is what deleting it
	// means, and it is the same question the explicit spelling asks below.
	// An open reverse migration holds every shape of config alike: before its
	// R4 the city still names its binding, after it the section is gone, and
	// either way the stores hold a copy in flight (storage_reverse.go). One
	// failed read of one file on a city that never reversed.
	if err := storageReverseRefusal(cityPath, storageReverseRoot(cityPath, cfg)); err != nil {
		return nil, fmt.Errorf("%s: %w", logPrefix, err)
	}
	// So does a city restore that has not ended, proven or accepted unproven
	// (storage_snapshot_city.go): one failed read of one file on a city that
	// never restored.
	if err := storageCityRestoreBootRefusal(cityPath); err != nil {
		return nil, fmt.Errorf("%s: %w", logPrefix, err)
	}
	if cfg == nil || cfg.Storage == nil {
		if blocked, held := revertHoldingNote(storageSplitNone, cityPath); held {
			advice := infraMigrationOperatorAdvice(blocked, logPrefix)
			recordStorageGateOutcome(rec, blocked, advice, false)
			return nil, errors.New(advice)
		}
		recordStorageGateOutcome(rec, infraMigrationReport{Outcome: infraMigrationNotConfigured}, "", true)
		return nil, nil
	}

	storage := cfg.EffectiveStorage()
	shape, binding := storageSplitShapeOf(storage)
	if shape == storageSplitUnsupported {
		return nil, fmt.Errorf("%s: [storage.classes] describe an arrangement this build cannot serve. %s", logPrefix, storageSupportedTopologyStatement)
	}
	// A split whose HQ or rig prefix is a reserved class prefix shares the
	// binding's id namespace (split-default audit R10). Refused here, before a
	// plan is resolved or a binding opened or created; a city that relocates
	// nothing never reaches this line and keeps the advisory warning.
	if err := config.ReservedPrefixSplitRefusal(cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", logPrefix, err)
	}

	// Resolved once, for both shapes: an unknown provider, a defined reserved
	// binding, an unreferenced binding or an unusable Work pin is a refusal
	// here rather than a surprise at the first read.
	plan, err := resolveCityStoragePlan(cityPath, cfg)
	if err != nil {
		// A half-finished revert reaches here — classes pointed back at work
		// while the binding they left is still defined, which plan resolution
		// correctly rejects as unreferenced. That message describes the config
		// and hides the load-bearing one, so the note's refusal is joined onto
		// it rather than left for the operator to discover after the edit that
		// makes this error go away. Plan resolution stays first: refusing
		// everything it can before any binding is touched is its whole point.
		if blocked, held := revertHoldingNote(shape, cityPath); held {
			return nil, errors.Join(fmt.Errorf("%s: %w", logPrefix, err), errors.New(infraMigrationOperatorAdvice(blocked, logPrefix)))
		}
		return nil, fmt.Errorf("%s: %w", logPrefix, err)
	}
	if shape == storageSplitNone {
		// The natural revert edit — every class pointed back at work — is
		// exactly the re-point the served-binding note exists to hold. A city
		// that never served a split has no note and passes untouched.
		if blocked, held := revertHoldingNote(shape, cityPath); held {
			advice := infraMigrationOperatorAdvice(blocked, logPrefix)
			recordStorageGateOutcome(rec, blocked, advice, false)
			return nil, errors.New(advice)
		}
		// Same verdict as the absent section above, and deliberately the same
		// event: an operator who reverted by re-pointing every class and one who
		// deleted the section have arrived at the same place, and a subscriber
		// should not have to know which edit they made to read it.
		recordStorageGateOutcome(rec, infraMigrationReport{Outcome: infraMigrationNotConfigured}, "", true)
		return nil, nil
	}

	// A remote stage of a split city never resolves, opens or creates a
	// binding of its own (remote_stage.go): its infrastructure classes are
	// the controller's, and genesis here would serve them from an empty
	// pod-local store.
	if err := remoteStageStorageRefusal(cityPath); err != nil {
		return nil, fmt.Errorf("%s: %w", logPrefix, err)
	}

	target, ok, err := resolveInfraBindingTarget(cityPath, cfg)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", logPrefix, err)
	}
	// Recorded before the check that follows runs, so the lease it may end
	// up seeding (publishBootContainmentLease) ages from when this process
	// actually looked, not from whenever CityRuntime.run gets around to
	// publishing it — which, between this gate returning and that publish,
	// can be however long the rest of boot takes.
	checkedAt := time.Now()
	var report infraMigrationReport
	if ok {
		// The lease is slice 2's own opt-in (design doc §4.4, §4.5): only
		// the CLI funnel ever passes a non-zero opts here, so this one call
		// covers every caller — there is no second, lease-less call to
		// branch to, since opts's own zero value already means no lease.
		report = checkInfraClassConvergenceWith(cityPath, cfg, logPrefix, stderr, opts)
	} else {
		// The shape is the supported one, so the only thing that can have
		// refused the target is the provider: this build carries the migration
		// and genesis discipline for its own bead engine and for nothing else.
		// A compiled provider that opens a bead engine can still serve — under
		// the born-split discipline below, which asks nothing of the binding
		// and proves the one invariant the work store alone can prove.
		target = infraBindingTarget{Binding: binding}
		// A provider that opens no bead engine cannot serve regardless of
		// what the work store holds, and native transport "off" refuses one
		// that opens native Dolt. Refusing here, before any outcome is
		// recorded, keeps the event stream honest: a binding the config
		// cannot serve must not publish converged on every boot.
		if opener := plannedBindingOpener(plan, binding); opener == nil {
			return nil, fmt.Errorf("%s: binding %q is served by provider %q, which does not open a bead engine, so the classes assigned to it cannot be served; %s",
				logPrefix, binding, storage.Bindings[binding].Provider, contract.BackendNotOpenedGuarantee)
		}
		if err := nativeTransportBindingRefusal(binding, storebinding.ProviderID(storage.Bindings[binding].Provider), cfg); err != nil {
			return nil, fmt.Errorf("%s: %w", logPrefix, err)
		}
		location, err := servedBindingLocation(plan, binding, storage.Bindings[binding])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", logPrefix, err)
		}
		if blocked, held := servedBindingNoteHold(cityPath, binding, storage.Bindings[binding].Provider, location); held {
			report = blocked
			report.Target = target
		} else {
			report = checkBornSplitDiscipline(cityPath, logPrefix, stderr)
			report.Target = target
		}
	}
	report.CheckedAt = checkedAt
	// Measured here, right after the check returns and before anything this
	// gate does with the result (refusal advice, the rig hold, opening the
	// routes) — those are boot's own overhead, not the check's.
	checkDuration := time.Since(checkedAt)
	// A stranded city whose binding names no id twice serves degraded
	// (infraMigrationReport.servesDegraded): the stranded rows stay invisible
	// to their class readers, and this process says so once, here, rather than
	// refusing every class for them.
	// The one-line warning is the caller's to print (warnDegradedServing), so
	// a caller that buffers this gate's diagnostics — the one-shot CLI, which
	// prints them only on a refusal — still warns.
	degraded, degradedAdvice := !report.serving() && report.servesDegraded(), ""
	if degraded {
		degradedAdvice = infraMigrationOperatorAdvice(report, logPrefix)
	}
	if !report.serving() && !degraded {
		advice := infraMigrationOperatorAdvice(report, logPrefix)
		if advice == "" {
			advice = fmt.Sprintf("%s: binding %q cannot be served and the reason was not reported (%s)", logPrefix, target.Binding, report.Outcome)
		}
		recordStorageGateOutcome(rec, report, advice, false)
		if report.Transient {
			return nil, storageGateTransientFault{err: errors.New(advice)}
		}
		return nil, errors.New(advice)
	}
	// A rig whose import was interrupted during its clear holds twins: the
	// same bead in the rig store and in the binding. File reads only, per rig
	// (rig_import_census.go); a rig merely awaiting import serves, its relic
	// legs keeping it readable, and the controller's boot census names it.
	if target.Root != "" {
		if err := rigBootRefusal(cityPath, target); err != nil {
			return nil, fmt.Errorf("%s: %w", logPrefix, err)
		}
	}
	// The serving outcome is published before the binding opens, so a boot
	// whose open then fails has already reported converged. That ordering
	// predates this file's note handling and is left as it is: the event
	// stream reports the verdict this gate reached, and the open's own failure
	// is what the caller prints. A degraded verdict is recorded once, as the
	// stranded event carrying its advice.
	recordStorageGateOutcome(rec, report, degradedAdvice, true)
	routes, err := openStorageRoutes(plan, target, cfg, cityPath, rec)
	if err != nil {
		return nil, err
	}
	routes.bootVerdict, routes.target, routes.bootVerdictDuration = report, target, checkDuration
	if err := recordServedBinding(plan, cityPath, storage, target); err != nil {
		return nil, errors.Join(fmt.Errorf("%s: %w", logPrefix, err), routes.close())
	}
	// One read, here, because this is the single funnel both planes pass
	// through — the controller's boot and the one-shot CLI's memoized routes.
	// Taking it anywhere downstream would put a store read inside a per-tick
	// topology constructor.
	censusBindingRelics(routes)
	return routes, nil
}

// storageGateTransientFault marks a gate refusal that rests on a read that
// failed (infraMigrationReport.Transient), not on a verdict about the city.
// The refusal stands for this attempt — a check that could not run is not
// permission to serve — but it is not memoized, and the drain fence does not
// fail closed on it.
type storageGateTransientFault struct{ err error }

func (e storageGateTransientFault) Error() string { return e.err.Error() }
func (e storageGateTransientFault) Unwrap() error { return e.err }

// isTransientStorageGateFault reports whether err carries a transient gate
// fault anywhere in its chain.
func isTransientStorageGateFault(err error) bool {
	var fault storageGateTransientFault
	return errors.As(err, &fault)
}

// revertHoldingNote reports whether a city pointing its classes back at the
// work binding is held by a note saying it has served them somewhere else.
//
// One spelling, because two paths ask it: the shape that says every class is
// on work, and the plan failure that a half-finished revert produces before
// the shape is ever acted on.
func revertHoldingNote(shape storageSplitShape, cityPath string) (infraMigrationReport, bool) {
	if shape != storageSplitNone {
		return infraMigrationReport{}, false
	}
	// A cleared work store holds no infrastructure state at all, so a revert
	// there would start the city empty. It is held first, because its remedy —
	// restoring the backup — is the one that does not lose the pre-cutover rows.
	if note, present, err := readInfraClearedNote(cityPath); present {
		if err != nil {
			note = infraClearedNote{Backup: "(the note is unreadable: " + err.Error() + ")"}
		}
		return infraMigrationReport{
			Outcome:        infraMigrationGenesisBlocked,
			Cleared:        &note,
			ServedNotePath: infraClearedNotePath(cityPath),
			Target:         infraBindingTarget{Binding: config.StorageWorkBinding},
		}, true
	}
	blocked, held := servedBindingNoteHold(cityPath, config.StorageWorkBinding, "", "")
	if !held {
		return infraMigrationReport{}, false
	}
	blocked.Target = infraBindingTarget{Binding: config.StorageWorkBinding}
	return blocked, true
}

// recordServedBinding writes the durable record of which binding served this
// city's infrastructure classes, and where.
//
// It runs AFTER the binding opened, and the order is the whole point. The note
// is history: every later boot or migration that points the classes somewhere
// else refuses until an operator attests by deleting it. Written before the
// open, a city that never served — a mistyped configuration reference, a
// workspace that is not there — acquired that history anyway, and then fixing
// the typo was itself a re-point the note refused. Nothing is lost by waiting:
// the note exists so a later genesis cannot bless an empty store while the
// city's real state sits in a binding, and a binding that never opened holds
// no state to orphan.
func recordServedBinding(plan *storebinding.StoragePlan, cityPath string, storage config.StorageConfig, target infraBindingTarget) error {
	bindingCfg := storage.Bindings[target.Binding]
	location, err := servedBindingLocation(plan, target.Binding, bindingCfg)
	if err != nil {
		return err
	}
	note := bornSplitServedNote{Binding: target.Binding, Provider: bindingCfg.Provider, Location: location}
	if err := writeServedBindingNote(cityPath, note); err != nil {
		return fmt.Errorf("recording the served-binding note, the durable record of which binding serves this city's infrastructure classes: %w", err)
	}
	return nil
}

// writeServedBindingNote is the durable write of the served-binding note.
//
// It is a variable so a test can fail it AFTER a binding has opened. That is
// the one ordering the move to post-open created and nothing else can reach:
// the routes exist, the note does not, and whether the boot releases the
// engine it just opened is invisible from the returned error alone.
var writeServedBindingNote = writeBornSplitServedNote

// servedBindingLocation reports WHERE a binding serves from, in the one
// spelling every reader and writer of the served-binding note must agree on.
//
// The provider answers when it can, because only the provider knows how its
// own configuration becomes a location — and because a configuration reference
// is not an answer: two cities can carry the identical reference and serve
// from different directories, and a note holding the reference cannot tell
// them apart. A provider that offers no locator falls back to what it was
// configured with, which is what a city recorded before this seam existed.
//
// A locator that fails is a refusal, not a fallback: a provider that cannot
// say where it serves must not have a note written about it.
//
// One spelling remains outside this function: the built-in arm's own hold
// check in inspectInfraConvergence passes the migration's resolved database
// directly. The two agree by construction and are kept agreeing by
// TestServedBindingLocationIsWhereTheProviderOpens; they are not merged here
// because that call sites holds a resolved target and no plan.
func servedBindingLocation(plan *storebinding.StoragePlan, name string, binding config.StorageBindingConfig) (string, error) {
	if plan != nil {
		for _, planned := range plan.Bindings() {
			if string(planned.Name) != name {
				continue
			}
			locator, ok := storebinding.BindingLocatorFor(planned)
			if !ok {
				break
			}
			location, err := locator.BindingLocation(planned.Spec)
			if err != nil {
				return "", fmt.Errorf("resolving where binding %q serves from: %w", name, err)
			}
			return location, nil
		}
	}
	return configuredBindingLocation(binding), nil
}

// bornSplitServedNote records the durable fact that this city has served its
// infrastructure classes from a binding this build cannot read. It is not
// process state — it is history, the same durability class as the convergence
// marker, and the one input that keeps a later genesis from blessing an empty
// store while the city's real state lives in that binding.
type bornSplitServedNote struct {
	Binding  string `json:"binding"`
	Provider string `json:"provider"`
	// Location pins WHERE the binding serves from — the resolved database
	// path for this build's engine, the configured reference otherwise — so
	// a re-point that keeps the binding's name but moves its storage cannot
	// slip past a name-and-provider comparison.
	Location string `json:"location"`
}

// configuredBindingLocation is the location a note records for a binding this
// build cannot resolve: the opaque reference its provider does, or the path
// when a spec carries one.
func configuredBindingLocation(binding config.StorageBindingConfig) string {
	if binding.ConfigRef != "" {
		return binding.ConfigRef
	}
	return binding.Path
}

// bornSplitServedNotePath is where the note lives, under the city's own .gc.
func bornSplitServedNotePath(cityPath string) string {
	return filepath.Join(cityPath, ".gc", "storage-served-binding.json")
}

// readBornSplitServedNote reads the note if one exists. An unreadable or
// undecodable note is an error, never an absence: absence is the license
// genesis acts on, and a corrupt file must not grant it.
func readBornSplitServedNote(cityPath string) (bornSplitServedNote, bool, error) {
	data, err := os.ReadFile(bornSplitServedNotePath(cityPath))
	if errors.Is(err, fs.ErrNotExist) {
		return bornSplitServedNote{}, false, nil
	}
	if err != nil {
		return bornSplitServedNote{}, false, err
	}
	var note bornSplitServedNote
	if err := json.Unmarshal(data, &note); err != nil {
		return bornSplitServedNote{}, false, fmt.Errorf("decoding %s: %w", bornSplitServedNotePath(cityPath), err)
	}
	return note, true, nil
}

// writeBornSplitServedNote durably records the served binding before the first
// serve. Atomic replace, idempotent, and a failure refuses the boot: serving
// without the note is what re-opens the genesis hole this note closes.
func writeBornSplitServedNote(cityPath string, note bornSplitServedNote) error {
	path := bornSplitServedNotePath(cityPath)
	if existing, present, err := readBornSplitServedNote(cityPath); err != nil {
		return err
	} else if present && existing == note {
		return nil
	}
	data, err := json.Marshal(note)
	if err != nil {
		return fmt.Errorf("encoding the served-binding note: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".storage-served-binding-*")
	if err != nil {
		return fmt.Errorf("staging the served-binding note: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		_ = os.Remove(temp.Name())
		return fmt.Errorf("writing the served-binding note: %w", err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(temp.Name())
		return fmt.Errorf("closing the served-binding note: %w", err)
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		_ = os.Remove(temp.Name())
		return fmt.Errorf("installing the served-binding note: %w", err)
	}
	return nil
}

// servedBindingNoteHold is the one rule every serving and migrating path asks:
// does the served-binding note name a different binding or provider than the
// one this path is about to serve or migrate onto? A mismatch is a hold — the
// note's binding holds infrastructure state the new target cannot read — and
// an unreadable note holds exactly as a readable one would, because a corrupt
// file must not grant what its absence grants. The note's removal is the
// operator's attestation, and the refusal string carries everything.
func servedBindingNoteHold(cityPath, binding, provider, location string) (infraMigrationReport, bool) {
	note, present, err := readBornSplitServedNote(cityPath)
	if err != nil {
		return infraMigrationReport{
			Outcome:        infraMigrationGenesisBlocked,
			ServedNotePath: bornSplitServedNotePath(cityPath),
		}, true
	}
	if !present || (note.Binding == binding && note.Provider == provider && note.Location == location) {
		return infraMigrationReport{}, false
	}
	return infraMigrationReport{
		Outcome:        infraMigrationGenesisBlocked,
		ServedBinding:  note.Binding,
		ServedProvider: note.Provider,
		ServedNotePath: bornSplitServedNotePath(cityPath),
	}, true
}

// checkBornSplitDiscipline decides whether a binding served by a provider this
// build carries no migration discipline for may serve this city's split.
//
// Such a provider can still open the binding's bead engine — that is the
// EngineOpener seam — but nothing in this build can move a bead onto its
// binding, prove a marker about it, or read a manifest from it: the whole
// convergence apparatus is written against this build's own engine. What CAN
// be proven, from the work store alone, is the one invariant that matters for
// a city born on the split: no infrastructure bead has ever landed in the
// work store. So the discipline is containment with nothing persisted,
// re-proven on every boot — serve while the work store holds zero
// infrastructure beads, and refuse naming ids the moment one exists, whether
// it was written by an earlier configuration, by a writer that never saw this
// [storage] section, or by a city that in fact predates the split and needs a
// migration this build cannot perform.
//
// Failures to prove are reported as facts about the check, not the city: a
// work store that cannot be opened or listed decides nothing, and the
// uncheckable outcome withholds both serving and the revert instruction.
func checkBornSplitDiscipline(cityPath string, logPrefix string, stderr io.Writer) infraMigrationReport {
	source, err := openInfraMigrationSource(cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "%s: born-split check: opening the work store: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
		return infraMigrationReport{Outcome: infraMigrationUncheckable, Fault: fmt.Errorf("born-split check: opening the work store: %w", err), Transient: isTransientStoreFault(err)}
	}
	defer closeBeadStoreHandle(source) //nolint:errcheck // best-effort close
	infra, err := readInfraSnapshot(source)
	if err != nil {
		fmt.Fprintf(stderr, "%s: born-split check: %v\n", logPrefix, err) //nolint:errcheck // best-effort stderr
		return infraMigrationReport{Outcome: infraMigrationUncheckable, Fault: fmt.Errorf("born-split check: %w", err), Transient: isTransientStoreFault(err)}
	}
	if len(infra) == 0 {
		return infraMigrationReport{Outcome: infraMigrationConverged}
	}
	ids := make([]string, 0, len(infra))
	for _, b := range infra {
		ids = append(ids, b.ID)
	}
	sort.Strings(ids)
	return infraMigrationReport{Outcome: infraMigrationBornSplitBlocked, Stranded: ids}
}

// plannedBindingOpener returns the engine-opening hook for the named binding
// in a resolved plan, or nil when the plan does not carry the binding or its
// provider opens no engine.
func plannedBindingOpener(plan *storebinding.StoragePlan, name string) storebinding.EngineOpener {
	if plan == nil {
		return nil
	}
	for _, planned := range plan.Bindings() {
		if string(planned.Name) != name {
			continue
		}
		if opener, ok := storebinding.EngineOpenerFor(planned); ok {
			return opener
		}
		return nil
	}
	return nil
}

// nativeTransportBindingRefusal returns why the named binding must not open
// for this city under native transport "off", or nil when it may. Only
// beads-workspace is refused: it opens native Dolt, while other providers that
// open a bead engine, such as sqlite-beads, never use native transport. The
// deprecated GC_BEADS_FORCE_FALLBACK alias is checked first because it
// overrides every city's value, and it is the only cause a nil cfg can carry.
func nativeTransportBindingRefusal(binding string, provider storebinding.ProviderID, cfg *config.City) error {
	if provider != beadsworkspace.ProviderID {
		return nil
	}
	if beads.ForceNativeFallbackActive() {
		return fmt.Errorf("binding %q is served by provider %q, which opens native transport, and GC_BEADS_FORCE_FALLBACK is set: the deprecated alias forces native_transport \"off\" for every city in this process (unset GC_BEADS_FORCE_FALLBACK, or remove this binding, to proceed)",
			binding, provider)
	}
	if resolvedNativeTransportMode(cfg) == beads.NativeTransportOff {
		return fmt.Errorf("binding %q is served by provider %q, which opens native transport, and this city sets beads.native_transport = \"off\" (set native_transport to \"auto\", or remove this binding, to proceed)",
			binding, provider)
	}
	return nil
}

// storageBindingEventTypes maps a migration outcome to the event that reports
// it. Every outcome has one, and TestEveryMigrationOutcomeReachesARegisteredEventType
// keeps it that way: an unmapped outcome publishes nothing and does so silently,
// so a subscriber gating a deploy would read a verdict that was reached as no
// verdict at all.
//
// Several refusals share the unconverged type on purpose — a stranded city, a
// blocked born split and a blocked genesis are all "config and data disagree",
// and the sentence in the payload's invariant is what distinguishes them. The
// distinct types are the ones a subscriber would branch on rather than read.
var storageBindingEventTypes = map[infraMigrationOutcome]string{
	infraMigrationNotConfigured:    events.StorageBindingNotConfigured,
	infraMigrationConverged:        events.StorageBindingConverged,
	infraMigrationGenesis:          events.StorageBindingGenesis,
	infraMigrationUnconverged:      events.StorageBindingUnconverged,
	infraMigrationStranded:         events.StorageBindingStranded,
	infraMigrationBornSplitBlocked: events.StorageBindingUnconverged,
	infraMigrationGenesisBlocked:   events.StorageBindingUnconverged,
	infraMigrationRetained:         events.StorageBindingUnconverged,
	infraMigrationIdentityMismatch: events.StorageBindingUnconverged,
	infraMigrationBindingCorrupt:   events.StorageBindingUnconverged,
	infraMigrationUncheckable:      events.StorageBindingUncheckable,
}

// recordStorageBindingOutcome publishes what one operator command concluded
// about a binding. It carries no serving field: a command run is not a
// statement about whether any process serves the city (a migrate whose clear
// stopped exits 1 whatever the verdict would let a boot do).
//
// invariant is the operator-facing sentence a refusal printed, so a subscriber
// reads the same reason the terminal did rather than a paraphrase of it.
func recordStorageBindingOutcome(rec events.Recorder, report infraMigrationReport, invariant string) {
	publishStorageBindingOutcome(rec, report, invariant, nil, false)
}

// recordStorageGateOutcome publishes the boot gate's verdict, and is the one
// publisher that says whether the city is served: serving is what this gate
// did, not what the outcome would suggest.
func recordStorageGateOutcome(rec events.Recorder, report infraMigrationReport, invariant string, serving bool) {
	publishStorageBindingOutcome(rec, report, invariant, &serving, false)
}

// recordStrandRecheckOutcome publishes the controller's periodic recheck. It
// is marked as a recheck and claims nothing about serving: the running
// controller keeps serving whatever the recheck finds.
func recordStrandRecheckOutcome(rec events.Recorder, report infraMigrationReport, invariant string) {
	publishStorageBindingOutcome(rec, report, invariant, nil, true)
}

func publishStorageBindingOutcome(rec events.Recorder, report infraMigrationReport, invariant string, serving *bool, recheck bool) {
	if rec == nil {
		return
	}
	eventType, ok := storageBindingEventTypes[report.Outcome]
	if !ok {
		return
	}
	payload := storebinding.StorageBindingOutcomePayload{
		Binding:        report.Target.Binding,
		Database:       report.Target.Database,
		Outcome:        report.Outcome.String(),
		Invariant:      invariant,
		ProvenBeads:    report.ProvenBeads,
		LostCrossEdges: report.LostCrossEdges,
		Serving:        serving,
		Recheck:        recheck,
	}
	if report.Outcome == infraMigrationStranded {
		payload.Stranded = capStrandedIDs(report.Stranded)
		payload.StrandedCount = len(report.Stranded)
		payload.HeldDifferent = capStrandedIDs(report.HeldDifferent)
		payload.HeldDifferentCount = len(report.HeldDifferent)
		payload.PresumedReused = capStrandedIDs(report.PresumedReused)
		payload.PresumedReusedCount = len(report.PresumedReused)
		payload.Retained = capStrandedIDs(report.Retained)
		payload.RetainedCount = len(report.Retained)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	rec.Record(events.Event{
		Type:    eventType,
		Actor:   "gc",
		Subject: report.Target.Binding,
		Payload: raw,
	})
}

// capStrandedIDs bounds an id list a payload carries (storebinding.StrandedCap).
func capStrandedIDs(ids []string) []string {
	return ids[:min(len(ids), storebinding.StrandedCap)]
}

// storageWarningsPrinted holds every (writer, message) a gate warning has
// already gone to, so a process that resolves its routes again — the CLI
// funnel after a retire, a supervisor re-booting a city — warns once.
var (
	storageWarningsMu      sync.Mutex
	storageWarningsPrinted map[storageWarningKey]bool
)

type storageWarningKey struct {
	w   io.Writer
	msg string
}

// printStorageWarningOnce writes msg to w unless this process already has.
func printStorageWarningOnce(w io.Writer, msg string) {
	if w == nil {
		return
	}
	key := storageWarningKey{w: w, msg: msg}
	storageWarningsMu.Lock()
	if storageWarningsPrinted[key] {
		storageWarningsMu.Unlock()
		return
	}
	if storageWarningsPrinted == nil {
		storageWarningsPrinted = make(map[storageWarningKey]bool, 1)
	}
	storageWarningsPrinted[key] = true
	storageWarningsMu.Unlock()
	fmt.Fprintln(w, msg) //nolint:errcheck // best-effort stderr
}

// strandRecheckInterval seeds the FIRST interval of a controller's
// containment recheck (strandRecheck.run); every interval after that is
// adaptive (strandRecheckNextInterval, design doc §4.3, carry-over 1) —
// unless GC_STORAGE_CONTAINMENT_LEASE=off, in which case this is every
// interval, fixed, because the adaptive cadence exists to keep a published
// lease fresh and the kill switch stops anything from being published.
// Every one-shot gc process already pays one such read-only census; the
// controller pays one per interval. Zero disables it. A var so a test can
// shorten the first wait.
var strandRecheckInterval = 10 * time.Minute

// strandRecheckIntervalFloor is the adaptive cadence's minimum (design doc
// §4.3): even an instantaneous check is re-run at least this often, so a
// city that strands between ticks is caught within a bounded, non-trivial
// wait rather than being polled as fast as the machine allows. It is also
// what publishBootContainmentLease seeds the very first lease's freshness
// budget with (2×strandRecheckIntervalFloor + 2d for the boot check's own
// duration d — about 2 minutes by default, for a boot check cheap enough
// that d is negligible), so the boot lease is never served longer than the
// first recheck tick needs to refresh it.
const strandRecheckIntervalFloor = 60 * time.Second

// strandRecheckNextInterval is the adaptive cadence itself (design doc §4.3,
// carry-over 1): max(strandRecheckIntervalFloor, 10×lastCheckDuration). A
// check that takes d this long waits 10d before trying again, so a city
// whose check has gotten expensive is rechecked less often, in proportion —
// keeping the controller's own overhead bounded — while a cheap check (the
// common case) is rechecked at the floor.
func strandRecheckNextInterval(lastCheckDuration time.Duration) time.Duration {
	// Owner decision: GC_STORAGE_CONTAINMENT_LEASE=off reverts the recheck to
	// the fixed cadence (strandRecheckInterval, 10 minutes by default)
	// instead of the adaptive one — the adaptive formula exists to keep a
	// published lease fresh, and with the switch off nothing publishes one.
	if containmentLeaseDisabled() {
		return strandRecheckInterval
	}
	if adaptive := 10 * lastCheckDuration; adaptive > strandRecheckIntervalFloor {
		return adaptive
	}
	return strandRecheckIntervalFloor
}

// strandRecheckRefreshMargin is how much slower than the tick before it the
// next recheck of a remote work store may run and still publish its lease
// before the earlier one lapses (strandRecheckRefreshAhead).
const strandRecheckRefreshMargin = time.Minute

// strandRecheckRefreshAhead is how long a remote work store's recheck waits,
// after a tick that took d, before its next tick: early
// enough that the next tick, up to strandRecheckRefreshMargin slower than this
// one, publishes its lease before this one lapses. Such a lease is fresh for
// strandRecheckFreshCap once d passes half a minute (strandRecheckFreshness
// of the adaptive interval), and a remote store's census runs that long
// routinely, while the adaptive interval (10d) would leave its lease lapsed
// for most of each interval and send every one-shot to the shared verdict and
// its single census, behind which they wait. So the wait is the cap less two
// checks and the margin, d + wait + d staying inside the lease. It is never
// shorter than the floor, nor than d itself: past about three minutes no
// cadence keeps the lease alive, and a census that slow then runs at most half
// the time, never back to back.
func strandRecheckRefreshAhead(d time.Duration) time.Duration {
	return max(strandRecheckIntervalFloor, d, strandRecheckFreshCap-2*d-strandRecheckRefreshMargin)
}

// strandRecheckFreshCap bounds how long a lease is ever treated as fresh,
// regardless of interval or check duration (design doc §4.3) — the owner's
// bound on how long a stale verdict is served while rechecks keep failing
// (Q3): doctor's WARN past this point is slice 3.
const strandRecheckFreshCap = 10 * time.Minute

// strandRecheckFreshness is a lease's freshness budget (design doc §4.3):
//
//	fresh := min(strandRecheckFreshCap, 2×interval + d)
//
// d is this tick's own check duration; interval is the gap, from this tick,
// until the recheck that would refresh this very lease fires (publishLease
// always calls this with interval = strandRecheckNextInterval(d), the NEXT
// adaptive interval). The real requirement (carry-over 1's no-lapse
// property) is fresh >= d + interval + d_next, where d_next is however long
// that next check itself takes: the lease must still be fresh when the next
// tick's publish lands. 2×interval + d meets this whenever d_next <=
// interval + d — true for any check that has not more than doubled since
// this tick, which is the normal case (a check's cost tracks city size, and
// size does not double between two adjacent ticks).
//
// That guarantee holds only below strandRecheckFreshCap: once 2×interval+d
// would exceed it, freshness is pinned at the cap instead, and a lease
// taken right as a tick starts can then lapse before the next one
// publishes. With interval = max(floor, 10d), the required bound
// d+interval+d_next (d_next == d, the steady-state case) is comfortably
// under the uncapped 2×interval+d right up to the cap; it is only once
// freshness is pinned at strandRecheckFreshCap that the requirement can
// fail — cap >= d+interval+d_next == 12d (interval == 10d, d_next == d), so
// the lease does not lapse as long as d <= strandRecheckFreshCap/12 = 50s.
// Past that edge, d > 50s,
// a check as slow as the one before it can lapse the lease before the next
// publish lands, and the cap (Q3's bound on staleness) is what stops it
// from growing further rather than anything in this formula.
func strandRecheckFreshness(interval, d time.Duration) time.Duration {
	if fresh := 2*interval + d; fresh < strandRecheckFreshCap {
		return fresh
	}
	return strandRecheckFreshCap
}

// strandRecheck is the controller's periodic, read-only re-run of the boot
// gate's containment check (confirmInfraContainment). The controller runs the
// gate once, at boot, so before this a write that stranded rows after boot —
// an agent's plain `bd create` carrying gc.root_bead_id — was visible only to
// the one-shot processes that read it. Now it is an event.
//
// It REPORTS only. It never re-gates the running controller, and its events
// are marked as rechecks and claim nothing about serving.
//
// It publishes a change of DEFINITIVE verdict: storage.binding.stranded when
// the stranded set changes (by its ids), storage.binding.converged once it is
// empty again. A check that could not run is not a verdict: a transient read
// fault publishes nothing (it is logged), and a standing one publishes
// uncheckable once; the next definitive verdict after an uncheckable is
// published even if it equals the last one, so a subscriber sees the fault
// clear. The fault text is never part of the change key.
type strandRecheck struct {
	cityPath  string
	target    infraBindingTarget
	rec       events.Recorder
	stderr    io.Writer
	logPrefix string
	// last is the key of the last definitive verdict published (or served on
	// at boot); faulted is set while the last published verdict is uncheckable.
	last    string
	faulted bool
	// routes is where this recheck publishes its lease
	// (storage_containment_lease.go); nil in the tests that build a
	// strandRecheck without one, which simply never publish.
	routes *storageRoutes
	// quiescent reports whether this city's work store is currently
	// suspended (CityRuntime.beadsQuiescent.Load, wired by
	// startStrandRecheck). Nil means never quiescent, which is what every
	// direct construction of a strandRecheck in this package's own tests
	// (predating F3) keeps doing.
	quiescent func() bool
	// lastCheckDuration is what the most recent measured tick cost. It feeds
	// strandRecheckNextInterval (the next adaptive interval) and is the "d"
	// strandRecheckFreshness sizes the published lease's freshness budget
	// from.
	lastCheckDuration time.Duration
	// basisFault is the text of the basis-capture failure noteBasisCapture
	// last printed, or "" once a definitive tick captured a basis again.
	basisFault string
	// remote is set when this city's work store answers remotely
	// (workStoreReadsRemotely): its census may run for minutes, so the next
	// tick refreshes the lease ahead of its lapse (nextInterval). Read once at
	// construction: a work store's backend does not change under a running
	// controller.
	remote bool
}

// newStrandRecheck seeds the recheck with the verdict the gate served on, so
// its first tick publishes nothing boot already published. nil when there is
// no converged binding to recheck.
func newStrandRecheck(routes *storageRoutes, cityPath string, rec events.Recorder, stderr io.Writer, logPrefix string) *strandRecheck {
	if routes == nil || routes.target.Database == "" || cityPath == "" {
		return nil
	}
	switch routes.bootVerdict.Outcome {
	case infraMigrationConverged, infraMigrationGenesis, infraMigrationStranded:
	default:
		return nil
	}
	return &strandRecheck{
		cityPath: cityPath, target: routes.target, rec: rec, stderr: stderr, logPrefix: logPrefix,
		last: strandRecheckKey(routes.bootVerdict), routes: routes,
		remote: workStoreReadsRemotely(cityPath),
	}
}

// nextInterval is the wait before this recheck's next tick (run): the
// adaptive cadence, strandRecheckNextInterval. On a remote work store it is
// shortened to strandRecheckRefreshAhead after every tick, so the next tick
// refreshes the lease before it lapses — after a failed or panicked tick as
// after one that published. The adaptive cadence there would wait ten times
// as long as the failed attempt took: after a census that failed at three
// minutes, half an hour, with the last good lease lapsing at its cap
// (extendLeaseOnTransientFailure) long before and every one-shot left with no
// lease to accept. The refresh-ahead is never shorter than the floor, nor than
// the attempt itself, so a failing store is still not retried back to back. A
// local work store keeps the adaptive cadence always, as does the kill switch.
func (s *strandRecheck) nextInterval() time.Duration {
	next := strandRecheckNextInterval(s.lastCheckDuration)
	if !s.remote || containmentLeaseDisabled() {
		return next
	}
	return min(next, strandRecheckRefreshAhead(s.lastCheckDuration))
}

// strandRecheckKey is what a change is measured against: the outcome, and
// for a stranded verdict its ids and the facts that decide its serving
// verdict. It never includes fault text.
func strandRecheckKey(report infraMigrationReport) string {
	switch report.Outcome {
	case infraMigrationGenesis:
		return infraMigrationConverged.String()
	case infraMigrationStranded:
		return fmt.Sprintf("%s:%s|%s|%d|%v", report.Outcome, strings.Join(report.Stranded, ","), strings.Join(report.HeldDifferent, ","), len(report.Retained), report.ClearUnfinished)
	}
	return report.Outcome.String()
}

// tick runs one recheck and publishes the verdict if it changed. A panic is
// contained here: the recheck runs inside the supervisor that hosts every
// city, and a report-only probe must never take it down.
func (s *strandRecheck) tick() {
	takenAt := time.Now()
	defer func() {
		if r := recover(); r != nil {
			if s.stderr != nil {
				fmt.Fprintf(s.stderr, "%s: the strand recheck panicked and was skipped: %v\n", s.logPrefix, r) //nolint:errcheck // best-effort stderr
			}
			// Carry-over 6: a contained panic is a failed ATTEMPT, exactly
			// like a transient recheck fault (Q3) — this tick could not
			// re-confirm the verdict either way, so the last definitive
			// lease is kept and re-dated, up to strandRecheckFreshCap, same
			// as the report.Transient branch below, rather than left to age
			// on the normal cadence as though nothing had gone wrong.
			s.lastCheckDuration = time.Since(takenAt)
			s.extendLeaseOnTransientFailure(takenAt, true, false)
		}
	}()
	if s.quiescent != nil && s.quiescent() {
		// F3: a suspended city's work store must not be woken by a recheck it
		// never asked for (boot-check-design.md F3). The lease simply ages;
		// a lapsed one sends a caller back to the full check, same as if
		// this process were not running at all.
		return
	}
	report := confirmInfraContainment(s.cityPath, s.target, s.logPrefix, io.Discard)
	s.lastCheckDuration = time.Since(takenAt)
	report.Target = s.target
	report.CheckedAt = takenAt
	if report.Outcome == infraMigrationUncheckable {
		// A remote work store that refused or timed out the read gave no
		// answer about the ledger (workStoreGaveNoAnswer). That is transient
		// here even where the gate's own classification is not (a 429): the
		// last good lease is kept within its cap, flagged as resting on a
		// no-answer, rather than withdrawn.
		noAnswer := s.remote && !containmentLeaseDisabled() && workStoreGaveNoAnswer(report.Fault)
		if report.Transient || noAnswer || s.faulted {
			if (report.Transient || noAnswer) && s.stderr != nil {
				fmt.Fprintf(s.stderr, "%s: the strand recheck could not run this time: %v\n", s.logPrefix, report.Fault) //nolint:errcheck // best-effort stderr
			}
			// Q3: a transient failure must not drop the lease a definitive
			// verdict already published — the city it describes has not
			// stopped being contained just because this tick could not
			// re-confirm it. The lease is kept but re-dated and flagged, up
			// to strandRecheckFreshCap past its own TakenAt (owner decision
			// Q3): a lease never outlives that cap no matter how long the
			// recheck keeps failing.
			s.extendLeaseOnTransientFailure(takenAt, report.FaultFromWorkStore, noAnswer)
			return
		}
		// A standing (non-transient) fault is not a lease to keep stale: it
		// means this process no longer knows whether the binding still
		// holds, so a caller must fall back to its own full check rather
		// than trust one this recheck can no longer vouch for.
		s.faulted = true
		if s.routes != nil {
			s.routes.lease.Store(nil)
		}
		recordStrandRecheckOutcome(s.rec, report, infraMigrationOperatorAdvice(report, s.logPrefix))
		return
	}
	// Every definitive verdict publishes a lease, even one that repeats the
	// last one: a lease exists to be fresh, and withholding a republish
	// because nothing changed would let it age out while the city is in
	// fact still fine. Events stay change-only below; only the lease is
	// published on every tick. A verdict whose basis capture failed
	// publishes nil, withdrawing the lease. That includes a work store the
	// marker's recorded identity contradicts: boot refuses one
	// (markerWorkStoreIdentityHold), and this recheck learns of it only
	// from the capture (captureContainmentBasis).
	s.noteBasisCapture(report.basisErr)
	s.publishLease(report, takenAt)
	key := strandRecheckKey(report)
	if key == s.last && !s.faulted {
		return
	}
	s.last, s.faulted = key, false
	advice := ""
	if !report.serving() {
		advice = infraMigrationOperatorAdvice(report, s.logPrefix)
	}
	if report.Outcome == infraMigrationStranded && s.stderr != nil {
		fmt.Fprintf(s.stderr, "%s: the strand recheck found %d stranded infrastructure bead(s) (%s); a boot now would be %s\n", //nolint:errcheck // best-effort stderr
			s.logPrefix, len(report.Stranded), infraStrandedIDList(report.Stranded), infraStrandedServingLine(report))
	}
	recordStrandRecheckOutcome(s.rec, report, advice)
}

// publishLease stores whatever newContainmentLease makes of this report,
// including nil: a definitive verdict whose basis capture failed (or one
// newContainmentLease otherwise refuses) must not leave a stale, possibly no
// longer true, previously-published lease still being served — it withdraws
// it instead, the same way a standing fault does in tick(). No-op with no
// routes to publish to, which is every strandRecheck this package's own
// tests construct directly.
func (s *strandRecheck) publishLease(report infraMigrationReport, takenAt time.Time) {
	if s.routes == nil || containmentLeaseDisabled() {
		return
	}
	// The freshness budget is computed from the NEXT adaptive interval —
	// the gap until this very lease is next due for a refresh attempt — not
	// the one that governed the wait before THIS tick (strandRecheckFreshness's
	// comment).
	nextInterval := strandRecheckNextInterval(s.lastCheckDuration)
	freshMS := strandRecheckFreshness(nextInterval, s.lastCheckDuration).Milliseconds()
	s.routes.lease.Store(newContainmentLease(s.target, report, freshMS, takenAt))
}

// noteBasisCapture prints, once per distinct failure, why a definitive tick
// captured no containment basis (infraMigrationReport.basisErr). That tick
// publishes no lease, so a process asking for one over the controller
// socket gets no answer and takes its own full check, and without this line
// nothing would say why. A tick whose capture succeeds re-arms it, so a
// failure that returns is printed again.
func (s *strandRecheck) noteBasisCapture(basisErr error) {
	if basisErr == nil {
		s.basisFault = ""
		return
	}
	fault := basisErr.Error()
	if fault == s.basisFault {
		return
	}
	s.basisFault = fault
	if s.stderr != nil {
		fmt.Fprintf(s.stderr, "%s: the strand recheck serves no containment lease until this clears: %v\n", s.logPrefix, basisErr) //nolint:errcheck // best-effort stderr
	}
}

// extendLeaseOnTransientFailure re-stores the last definitive lease this
// recheck published, extending its freshness budget to the full
// strandRecheckFreshCap measured from its own TakenAt and marking it
// RecheckFailing, instead of letting it age on the normal interval while
// this process cannot confirm it either way (owner decision Q3). A no-op
// with no routes, or with no lease published — none yet, or one this
// recheck withdrew: a transient failure never brings a lease back, only a
// definitive tick does.
//
// fromWorkStore carries onto the extended lease as RecheckFailureFromWorkStore
// (design doc carry-over 3): slice 2's caller must be able to tell a
// transient fault that touched the work store itself from one that did not.
// Called from tick()'s panic recover with fromWorkStore = true unconditionally
// — a panic's origin is unknown, so it is attributed to the work store rather
// than assumed innocent of it — and from the report.Transient branch with
// report.FaultFromWorkStore.
//
// Sticky in fromWorkStore: once any attempt in a failing streak is
// attributed to the work store, the extended lease stays flagged for every
// attempt after it, even one that fails elsewhere (a deliberately drained
// basis-capture path, an unrelated transient). Only a definitive tick
// (publishLease) ever republishes a lease from scratch and so is the only
// place the flag clears. Without this, a panic or fault inside the
// work-store read could be followed by one attempt that fails for an
// unrelated reason, and the caller would then accept a lease whose
// staleness the work-store fault is still the true cause of.
//
// noAnswer, meaningful with fromWorkStore, says that work-store failure was a
// no-answer from a remote work store (workStoreGaveNoAnswer). It carries onto
// the lease as RecheckFailureNoAnswer only while every work-store failure in
// the streak was one: the first work-store failure sets it from noAnswer,
// and any later work-store failure that is not one clears it until a
// definitive tick. A failure elsewhere leaves it as it was.
func (s *strandRecheck) extendLeaseOnTransientFailure(attemptAt time.Time, fromWorkStore, noAnswer bool) {
	if s.routes == nil {
		return
	}
	current := s.routes.lease.Load()
	if current == nil {
		return
	}
	extended := *current
	extended.FreshMS = strandRecheckFreshCap.Milliseconds()
	extended.RecheckFailing = true
	extended.RecheckFailureFromWorkStore = current.RecheckFailureFromWorkStore || fromWorkStore
	switch {
	case !fromWorkStore:
	case current.RecheckFailureFromWorkStore:
		extended.RecheckFailureNoAnswer = current.RecheckFailureNoAnswer && noAnswer
	default:
		extended.RecheckFailureNoAnswer = noAnswer
	}
	extended.LastAttemptAt = attemptAt
	s.routes.lease.Store(&extended)
}

// run ticks every interval until ctx ends. interval seeds only the FIRST
// wait; after every tick the ticker is reset to nextInterval: the adaptive
// cadence (strandRecheckNextInterval, design doc §4.3, carry-over 1),
// computed from s.lastCheckDuration, refreshed ahead on a remote work store
// (nextInterval). A tick a quiescent city skipped (F3)
// leaves s.lastCheckDuration untouched, so the cadence simply holds at
// whatever it last measured; a tick that panicked (carry-over 6) DOES update
// it (to the time spent before the panic), same as a normal check. Ticks run
// one at a time on this goroutine, and the ticker is re-armed only once a
// tick has returned, so one recheck is ever in flight per city: a tick
// still running when the next would be due delays it rather than queueing
// or overlapping it.
func (s *strandRecheck) run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tick()
			ticker.Reset(s.nextInterval())
		}
	}
}

// startStrandRecheck starts the controller's strand recheck, when the city has
// a converged binding to recheck and the interval is positive, and returns the
// stop that cancels it and waits for it to exit. run() defers the stop, so the
// recheck never outlives the runtime: not on an early return, not past
// shutdown. The stop is a no-op when nothing started.
func (cr *CityRuntime) startStrandRecheck(ctx context.Context) (stop func()) {
	s := newStrandRecheck(cr.storageRoutes, cr.cityPath, cr.rec, cr.stderr, cr.logPrefix)
	if strandRecheckInterval <= 0 || s == nil {
		return func() {}
	}
	// F3: a suspended city's Dolt must not be woken by a recheck it never
	// asked for (boot-check-design.md F3). s.quiescent is read fresh on
	// every tick, so a city that un-suspends resumes rechecking on its very
	// next tick with no restart needed.
	s.quiescent = cr.beadsQuiescent.Load
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.run(ctx, strandRecheckFirstInterval())
	}()
	return func() {
		cancel()
		<-done
	}
}

// strandRecheckFirstInterval is the wait before the FIRST recheck tick. With
// the kill switch off (GC_STORAGE_CONTAINMENT_LEASE=off), that wait is the
// fixed cadence, strandRecheckInterval itself — same as every later tick
// (strandRecheckNextInterval), since nothing publishes a lease for the floor
// to protect. Otherwise it is min(strandRecheckInterval,
// strandRecheckIntervalFloor): in production, where strandRecheckInterval
// stays at its 10-minute default, this clips the first tick down to the
// floor (60s) so it runs well inside the boot lease's own freshness budget
// (publishBootContainmentLease, 2×strandRecheckIntervalFloor plus twice the
// boot check's own duration) — a boot lease must not lapse waiting for a
// recheck that has not had a reason yet to shorten its own cadence. A test
// that shortens strandRecheckInterval below the floor (to get a prompt
// first tick) keeps doing exactly that: min leaves it untouched.
func strandRecheckFirstInterval() time.Duration {
	if containmentLeaseDisabled() {
		return strandRecheckInterval
	}
	if strandRecheckInterval < strandRecheckIntervalFloor {
		return strandRecheckInterval
	}
	return strandRecheckIntervalFloor
}

// warnDegradedServing prints, once per process and writer, the one-line
// warning for routes the gate served degraded. Nothing for any other routes.
func warnDegradedServing(routes *storageRoutes, w io.Writer, logPrefix string) {
	if routes == nil || !routes.bootVerdict.servesDegraded() {
		return
	}
	printStorageWarningOnce(w, strandedDegradedWarning(routes.bootVerdict, logPrefix))
}

// strandedDegradedWarning is the one line a process serving a stranded city
// degraded prints: the count, the first ids, and where to read the rest.
func strandedDegradedWarning(report infraMigrationReport, logPrefix string) string {
	return fmt.Sprintf("%s: WARNING: serving degraded — %d infrastructure bead(s) stranded in the work store (%s) are invisible to their class readers until repaired; the rest of the city serves. Run `gc storage status` for the repair.",
		logPrefix, len(report.Stranded), infraStrandedIDList(report.Stranded))
}

// openStorageRoutes opens the planned non-work binding and keys its store by
// every class the plan assigns to it.
//
// The store comes from the provider's own EngineOpener rather than from a
// database this file opens by hand. That is the whole extension point: a
// downstream fork registers its factory and implements the same seam, and
// nothing here changes. A planned binding whose provider does not implement it
// is a refusal that names the provider — never a fall-through to the work
// store, which would serve a relocated class out of the ledger it was moved off.
//
// The engine is stamped with the city's beads.conditional_writes mode here,
// because no store factory opened it: unstamped, every fenced write to a
// relocated class resolves as legacy and lands unconditionally. An auto
// degrade goes to rec when the caller holds one (the controller) and to the
// city's event log otherwise. A nil cfg leaves the engine unstamped, which
// only the read-only census may ask for: unstamped resolves as legacy, and it
// never writes.
func openStorageRoutes(plan *storebinding.StoragePlan, target infraBindingTarget, cfg *config.City, cityPath string, rec events.Recorder) (*storageRoutes, error) {
	store, closer, planned, err := openPlannedBindingEngine(plan, target.Binding, cfg, cityPath, rec)
	if err != nil {
		return nil, err
	}
	routes := &storageRoutes{
		stores:  make(map[coordclass.Class]beads.Store, len(planned.AssignedClasses.Classes())),
		closers: []io.Closer{closer},
		binding: target.Binding,
	}
	for _, class := range planned.AssignedClasses.Classes() {
		routes.stores[class] = store
	}
	if target.Root != "" {
		markers := &rigGraphMarkers{bindingRoot: target.Root, cityPath: cityPath}
		if cfg != nil {
			markers.rigs = append([]config.Rig(nil), cfg.Rigs...)
		}
		routes.rigMarkers = markers
	}
	return routes, nil
}

// openPlannedBindingEngine opens the named binding of a resolved plan through
// its provider's EngineOpener and stamps it with the city's
// beads.conditional_writes mode, exactly as the runtime serves it: under the
// binding's mint prefix and its namespace fence. openStorageRoutes routes the
// classes through it, and `gc storage migrate`'s re-lowering step writes
// through it, so both reach the same database the same way. The caller closes
// the returned closer. A nil cfg leaves the engine unstamped (see
// openStorageRoutes).
func openPlannedBindingEngine(plan *storebinding.StoragePlan, binding string, cfg *config.City, cityPath string, rec events.Recorder) (beads.Store, io.Closer, storebinding.PlannedBinding, error) {
	if plan == nil {
		return nil, nil, storebinding.PlannedBinding{}, errors.New("storage routing: no resolved plan")
	}
	var planned storebinding.PlannedBinding
	found := false
	for _, b := range plan.Bindings() {
		if string(b.Name) == binding {
			planned = b
			found = true
			break
		}
	}
	if !found {
		return nil, nil, storebinding.PlannedBinding{}, fmt.Errorf("storage routing: the resolved plan carries no binding %q", binding)
	}
	opener, ok := storebinding.EngineOpenerFor(planned)
	if !ok {
		return nil, nil, storebinding.PlannedBinding{}, fmt.Errorf("storage routing: binding %q is served by provider %q, which does not open a bead engine, so the classes assigned to it cannot be served; %s",
			binding, planned.ProviderID, contract.BackendNotOpenedGuarantee)
	}
	// The boot gate refuses this before it records an outcome, and the
	// read-only census before it opens with a nil cfg; this check covers
	// every other caller.
	if err := nativeTransportBindingRefusal(binding, planned.ProviderID, cfg); err != nil {
		return nil, nil, storebinding.PlannedBinding{}, fmt.Errorf("storage routing: %w", err)
	}
	store, closer, err := opener.OpenEngine(planned.Spec, planned.AssignedClasses)
	if err != nil {
		return nil, nil, storebinding.PlannedBinding{}, fmt.Errorf("storage routing: opening binding %q: %w", binding, err)
	}
	if cfg != nil {
		storeID := "binding/" + binding
		flags, resolved := resolvedConditionalWritesFlags(cfg)
		onDegrade := lazyConditionalWritesDegradeEmitter(cityPath, storeID, flags, resolved)
		if rec != nil {
			onDegrade = conditionalWritesDegradedRecorder(rec, flags, storeID)
		}
		kind := conditionalWritesEventStoreKind(beads.InspectConditionalWrites(store).StoreKind)
		if err := beads.StampOpenedStore(store, kind, flags.BeadsConditionalWrites(), resolved && conditionalWritesDefaultAuto(flags), onDegrade, slog.Default()); err != nil {
			return nil, nil, storebinding.PlannedBinding{}, errors.Join(fmt.Errorf("storage routing: binding %q: %w", binding, err), closer.Close())
		}
	}
	return store, closer, planned, nil
}

// newStorageRegistryForPlan is the compiled registry this file resolves plans
// against. It is a variable so a test can COUNT constructions and prove the
// no-config path performs none — the compatibility claim is a negative, and a
// negative needs an observer.
var newStorageRegistryForPlan = newStorageProviderRegistry

// resolveCityStoragePlan resolves this city's storage plan exactly once against
// the frozen compiled registry.
func resolveCityStoragePlan(cityPath string, cfg *config.City) (*storebinding.StoragePlan, error) {
	registry, err := newStorageRegistryForPlan()
	if err != nil {
		return nil, err
	}
	// The city root is stamped into every binding specification here, once.
	// It is what a provider resolves its city-relative configuration against,
	// and it must be this city's path rather than the process's directory: one
	// supervisor process hosts every registered city, so the two are the same
	// only for a command run inside the city it is acting on.
	//
	// An empty city path is refused rather than absolutized, because
	// filepath.Abs("") is the working directory — the exact base this stamp
	// exists to stop a provider from using, reintroduced through the back door
	// by a caller that simply had no city to name.
	if strings.TrimSpace(cityPath) == "" {
		return nil, errors.New("resolving the storage plan: no city path, and a binding's location is resolved against the city that declares it")
	}
	root, err := filepath.Abs(cityPath)
	if err != nil {
		return nil, fmt.Errorf("resolving the city root %q: %w", cityPath, err)
	}
	plan, err := storebinding.ResolveStoragePlan(registry, cfg.EffectiveStorage(), cityStorageWorkPins(cityPath, cfg), root)
	if err != nil {
		return nil, fmt.Errorf("resolving the storage plan: %w", err)
	}
	return plan, nil
}

// cityStorageWorkPins describes this city's work scopes to the plan resolver.
//
// The plan pins the Work topology so a later phase cannot re-point a class at
// whatever mutable workspace metadata happens to say. What this build can pin
// is what its own configuration states: one HQ scope plus one scope per
// configured rig, each with the bead prefix that scope mints under and a
// physical identity derived from the store root it resolves to.
//
// Two scopes resolving the same root therefore carry the SAME physical
// identity, which is the durable statement that they are one workspace on disk
// and is what the drift check compares per scope. It is not a grouping:
// groupPinnedPhysical keys on the whole (opener, component, physical) triple,
// and each rig pins its own component, so two rigs sharing a root stay two
// pinned scopes and two groups. Nothing here declares otherwise.
//
// It reads no workspace metadata and performs no I/O, which is why Recorded is
// false and Observed is empty: this is a description, not a durable record, and
// a description must not be able to trip the drift refusal that exists to
// protect recorded pins.
func cityStorageWorkPins(cityPath string, cfg *config.City) storebinding.WorkPinInputs {
	// The pin has to state the prefix HQ actually mints under, which is the
	// full three-step resolution and not the resolved field alone: no default
	// city.toml declares [workspace] prefix, so an ordinary city derives its
	// prefix from its name. Reading the field alone sent every such city to
	// the fallback, and a fallback that repeats a rig's prefix collides with
	// it. The rig arm below already resolves through Rig.EffectivePrefix.
	//
	// The fallback now stands only where the city resolves no prefix at all,
	// rather than standing in for every city that leaves the field unset.
	pins := storebinding.WorkPinInputs{
		ConfigContext: storageWorkConfigContext(cityPath, cfg),
		HQ: storebinding.WorkScopePin{
			Scope:       storebinding.HQScope(),
			Prefix:      storageWorkPrefix(config.EffectiveHQPrefix(cfg), "gc"),
			OpenerID:    storageWorkOpenerID(cfg),
			ComponentID: "hq",
			PhysicalID:  storageWorkPhysicalID(cityPath),
		},
	}
	if cfg == nil {
		return pins
	}
	for _, rig := range cfg.Rigs {
		root := strings.TrimSpace(rig.Path)
		if root == "" {
			// An unbound rig has no workspace of its own to pin. Pinning one
			// would invent a second scope on the city's own root, which the
			// resolver would correctly read as an aliased prefix.
			continue
		}
		pins.Rigs = append(pins.Rigs, storebinding.WorkScopePin{
			Scope:       storebinding.RigScope(rig.Name),
			Prefix:      storageWorkPrefix(rig.EffectivePrefix(), "gr"),
			Suspended:   rig.Suspended,
			OpenerID:    storageWorkOpenerID(cfg),
			ComponentID: storageWorkComponentID(rig.Name),
			PhysicalID:  storageWorkPhysicalID(root),
		})
	}
	return pins
}

// storageWorkConfigContext digests the configuration the pins were derived
// from, so a plan carries a canonical reference to the inputs that produced it.
//
// It digests the same resolved values the pins carry, not the raw fields they
// were resolved from. Hashing a field the pin no longer reads would let two
// cities whose HQ pins genuinely differ share one digest, and the digest exists
// precisely to tell those two apart. The rig line already digests the resolved
// prefix for the same reason.
func storageWorkConfigContext(cityPath string, cfg *config.City) storebinding.ConfigRefDigest {
	sum := sha256.New()
	fmt.Fprintln(sum, cityPath) //nolint:errcheck // hashing a writer that cannot fail
	if cfg != nil {
		fmt.Fprintln(sum, config.EffectiveHQPrefix(cfg)) //nolint:errcheck // hashing a writer that cannot fail
		for _, rig := range cfg.Rigs {
			fmt.Fprintf(sum, "%s\x00%s\x00%s\x00%t\n", rig.Name, rig.EffectivePrefix(), rig.Path, rig.Suspended) //nolint:errcheck // hashing a writer that cannot fail
		}
	}
	return storebinding.ConfigRefDigest("sha256:" + hex.EncodeToString(sum.Sum(nil)))
}

// storageWorkOpenerID names the mechanism that opens this city's work scopes.
// It is a provider name rather than a path, so two scopes on the same root and
// the same opener group together and two on different openers do not.
func storageWorkOpenerID(cfg *config.City) string {
	if cfg != nil {
		if provider := storageWorkIdentifier(cfg.Beads.Provider); provider != "" {
			return provider
		}
	}
	return "default"
}

// storageWorkComponentID renders a rig name as a pin component identifier.
func storageWorkComponentID(name string) string {
	if id := storageWorkIdentifier(name); id != "" {
		return id
	}
	return "rig"
}

// storageWorkPhysicalID identifies one physical work workspace by the root it
// resolves to. It is a digest rather than the path because a pin identifier is
// a restricted-character token and a filesystem path is not.
func storageWorkPhysicalID(root string) string {
	clean := root
	if abs, err := filepath.Abs(root); err == nil {
		clean = abs
	}
	sum := sha256.Sum256([]byte(filepath.Clean(clean)))
	return hex.EncodeToString(sum[:])
}

// storageWorkPrefix returns a usable pinned bead prefix, falling back when the
// configuration does not state one.
func storageWorkPrefix(prefix, fallback string) string {
	trimmed := strings.ToLower(strings.TrimSpace(prefix))
	trimmed = strings.Trim(trimmed, "-")
	if trimmed == "" {
		return fallback
	}
	return trimmed
}

// storageWorkIdentifier reduces a configured name to the character set a pin
// identifier admits, or "" when nothing usable survives.
func storageWorkIdentifier(value string) string {
	var out strings.Builder
	for _, r := range strings.TrimSpace(value) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			out.WriteRune(r)
		default:
			out.WriteByte('-')
		}
	}
	return strings.Trim(out.String(), "-")
}

// storageClassOrder returns the coordination classes in a stable reporting
// order: work first, then the infrastructure classes in migration order.
func storageClassOrder() []config.StorageClass {
	classes := make([]config.StorageClass, 0, len(infraMigrationClasses)+1)
	classes = append(classes, config.StorageClassWork)
	return append(classes, infraMigrationClasses...)
}

// infraPurgeStores are the stores `gc storage recover-stranded --purge-type`,
// --restore-purge and --abandon-purge work on, as typed handles.
// openInfraPurgeStores is the storage-admin mint for the purge: the purge
// decides capabilities on the store under the bead-policy wrapper, which no
// router hands out, and reads the binding through the read-only opener, so
// its handles are minted here, once, rather than in the purge files.
type infraPurgeStores struct {
	// work is the city's work store as every production open hands it out,
	// under the bead-policy wrapper. The purge reads, deletes and puts back
	// rows and edges through it.
	work beads.WorkStore
	// underPolicy is the same work store under the bead-policy wrapper. The
	// wrapper declares every optional capability whatever the store under it
	// can do (asked through it, a bd store reads edge payloads and a native
	// Dolt store imports verbatim, and each fails only once called), so the
	// edge-payload read and write and the verbatim import are decided, and
	// used, on this handle: a dry run refuses exactly where the run would.
	underPolicy beads.WorkStore
	// engine is the type of the store under the policy wrapper, for a refusal
	// that names it: the handle itself would print as beads.WorkStore.
	engine string
	// openBinding opens the binding read-only as the mail-class store the
	// purge must never delete a row of, with its close. It is opened only
	// where the purge re-reads the binding, and closed right after, as a
	// separate open: a dry run never opens it.
	openBinding func() (beads.MailStore, func(), error)
	// closeWork closes the work store.
	closeWork func()
}

// openInfraPurgeStores opens the city's work store through
// openInfraMigrationSource and binds the read-only opener of target's
// binding. The caller closes the work store with closeWork.
func openInfraPurgeStores(cityPath string, target infraBindingTarget) (*infraPurgeStores, error) {
	source, err := openInfraMigrationSource(cityPath)
	if err != nil {
		return nil, err
	}
	under, _, _ := unwrapBeadPolicyStore(source)
	return &infraPurgeStores{
		work:        beads.WorkStore{Store: source},
		underPolicy: beads.WorkStore{Store: under},
		engine:      fmt.Sprintf("%T", under),
		openBinding: func() (beads.MailStore, func(), error) {
			binding, err := openInfraBindingReadOnly(target)
			if err != nil {
				return beads.MailStore{}, nil, err
			}
			return beads.MailStore{Store: binding}, func() { _ = closeBeadStoreHandle(binding) }, nil
		},
		closeWork: func() { _ = closeBeadStoreHandle(source) },
	}, nil
}
