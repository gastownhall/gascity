package main

// One-shot CLI storage routing: the same binding the controller serves, or a
// store that refuses.
//
// storage_boot.go decides where a long-running controller serves each
// coordination class from. This file decides it for the other half of the
// program — `gc mail`, `gc nudge`, `gc sling`, `gc formula`, `gc prime`, the
// control dispatcher's one-shot arm — which open the work store themselves and
// never build a CityRuntime.
//
// Both tiers take the same verdict from the same gate, and that is the whole
// content of this file. A one-shot command reading the work store while the
// controller reads the binding is two ledgers for one city, and every symptom of
// it — mail sent and never delivered, a nudge queued into a store nothing polls,
// a graph the CLI cannot see — looks like a bug in the feature rather than in
// the routing.
//
// # Once per process
//
// The gate resolves a plan and opens a database. A one-shot command touches
// several class resolvers, so the resolution is memoized per city and the open
// happens at most once, whichever call site arrives first. The routes are closed
// where the process ends (main.go), which is the only place that knows the last
// call site has run, or earlier in a long-lived process: registering or
// unregistering a runtime for the city retires its memo
// (retireCLIStorageRoutesFor), and while a runtime is registered the funnel
// answers with that runtime's routes and memoizes nothing.
//
// # It resolves the config itself
//
// The call sites disagree about what config they hold: some pass the city config
// their command loaded, one passes nil because it only ever had a path, and two
// pass whatever a load that ignores its own error returned. Where a city serves
// its coordination classes from is a property of the CITY, not of the caller's
// snapshot, so this file reads city.toml once and answers from that — otherwise
// the store a migrated city serves would depend on which call site got there
// first.
//
// # A refused city gets a store that refuses
//
// The verdict is three-valued exactly as it is at boot: serve, bypass, or
// refuse. What differs is how a refusal is DELIVERED, and the two obvious ways
// are both closed. A class resolver has no error to return — sixty-odd call
// sites could not carry one — and terminating the process is not this program's
// to do: the invocation lifecycle must keep control until run returns, which
// TestProductMetricsExitBypassCensus enforces against exactly four reviewed
// sites.
//
// So the refusal is delivered as the store. The five infrastructure classes
// route at refusedClassStore, whose every operation returns the boot refusal —
// the same sentence, from the same function, naming the same command — and the
// reason is printed once when the verdict is taken, so an operator sees it even
// on a path that discards the store error. Work is untouched: it stays on the
// work ledger, where a refused city's work still belongs.
//
// What this must never be is the work store. That is the answer that looks like
// success and reads the ledger the relocated class was moved off, and it is the
// defect this file exists to close.
//
// The command the refusal names is exempt, and structurally rather than by a
// carve-out: `gc storage migrate` and `gc storage status` resolve their own
// target and read it directly (cmd_storage.go), so they reach no class resolver
// and enter nothing here. That is what keeps the remedy runnable on exactly the
// city the refusal is about, and TestStorageStatusStaysOffTheOneShotFunnel
// fails if either one ever starts routing through a class instead.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
)

// cliStorageLogPrefix is what a one-shot command calls itself in a storage
// refusal. The controller says "gc start"; there is no single command name on
// this side, and the sentence that matters names the remedy rather than the
// caller.
const cliStorageLogPrefix = "gc"

// cliStorageStderr is where the one-shot gate's diagnostics and its refusal are
// written. It is the process's own stderr because a one-shot command's stderr is
// the process's; tests point it somewhere they can read.
var cliStorageStderr io.Writer = os.Stderr

// cliStorageRoutesEntry is one city's resolved answer, computed at most once.
type cliStorageRoutesEntry struct {
	once   sync.Once
	routes *storageRoutes
	// unsettled marks an answer that must not be memoized for the process:
	// the city's config failed to load, or the gate could not read what it
	// needed, so the answer is about the moment, not the city. It is reused
	// until expires and then resolved again.
	unsettled bool
	expires   time.Time
	// abandoned marks a slot a retirement or close completed the Once on
	// before any resolver ran it (retireCLIStorageRoutesFor,
	// closeCLIStorageRoutes): it holds no answer, so a resolver that finds it
	// forgets it and resolves again rather than reading its nil routes as a
	// city that relocates nothing.
	abandoned bool
}

// cliStorageRoutesUnsettledTTL is how long an unsettled answer is reused. A
// one-shot command reaches a class resolver many times within milliseconds;
// without this, each would reload the config (and re-run the builtin
// readiness retry) and repeat the refusal on stderr. A long-lived process sees
// a fix within this window. A var so a test can make every call re-resolve.
var cliStorageRoutesUnsettledTTL = 2 * time.Second

var (
	cliStorageRoutesMu     sync.Mutex
	cliStorageRoutesByCity map[string]*cliStorageRoutesEntry
)

// cliStorageRoutes returns the routes a one-shot CLI command must serve this
// city's relocated coordination classes from.
//
// Nil is the identity answer every city has today: no [storage] section, or one
// that leaves every class on the reserved work binding. It is what the class
// resolvers in class_store.go already take for granted, so a city that relocates
// nothing reaches none of the machinery below.
//
// A city this build cannot serve gets routes whose stores refuse. See
// refusedClassStore.
//
// A process that registered a runtime for the city (registerResidencyRoutes)
// gets that runtime's routes instead. The funnel memoizes for the life of the
// process, which is right for a one-shot command and wrong for a controller or
// supervisor that outlives a `gc storage migrate`: its memo would keep
// answering for the city as it was configured when the process first asked,
// and every in-process caller of a class resolver would read the wrong store.
// The registration is replaced on every boot, so it is what this process
// serves now; residencyRoutesForCity applies the same preference.
func cliStorageRoutes(cityPath string) *storageRoutes {
	if cityPath == "" {
		return nil
	}
	return cliStorageRoutesKeyed(cityPath, filepath.Clean(cityPath), resolveCLIStorageRoutes)
}

// observationStorageRoutes is cliStorageRoutes for a verify-only caller: the
// same routes, resolved by a gate whose born-split check reads the work store
// through the observation open (openObservationInfraSource), so resolving a
// city's routes can never start its Dolt. It memoizes under its own key, so an
// observation's answer is never lent to a mutating caller in the same process.
func observationStorageRoutes(cityPath string) *storageRoutes {
	if cityPath == "" {
		return nil
	}
	return cliStorageRoutesKeyed(cityPath, observationRoutesKeyPrefix+filepath.Clean(cityPath), resolveObservationStorageRoutes)
}

// observationRoutesKeyPrefix keys the observation memo slots apart from the
// recovering funnel's. closeCLIStorageRoutes closes every slot.
const observationRoutesKeyPrefix = "observation|"

// resolveObservationStorageRoutes is resolveCLIStorageRoutes under the
// verify-only boot gate.
func resolveObservationStorageRoutes(cityPath string) (routes *storageRoutes, unsettled bool) {
	return resolveCLIStorageRoutesWithGate(observationStorageBootGate, cityPath)
}

// observationStorageBootGate is storageBootGate with the work-store opens of
// its containment and born-split checks made verify-only, and the containment
// lease opted in (design doc §4.4, §4.5 slice 2). Fetching a lease only reads
// the controller's published answer, so it starts and recovers nothing; the
// observation commands that read the routes (hook, mail check, nudge drain)
// stay flat in ledger size, as they were before they went verify-only.
func observationStorageBootGate(cityPath string, cfg *config.City, logPrefix string, rec events.Recorder, stderr io.Writer) (*storageRoutes, error) {
	return storageBootGateWith(cityPath, cfg, logPrefix, rec, stderr, storageBootGateOpts{lease: true, openSource: openObservationInfraSource})
}

// cliStorageRoutesKeyed is the memoizing body of cliStorageRoutes and
// observationStorageRoutes: it resolves cityPath's routes with resolver,
// memoized under clean.
func cliStorageRoutesKeyed(cityPath, clean string, resolver func(string) (*storageRoutes, bool)) *storageRoutes {
	resolve := func(entry *cliStorageRoutesEntry) {
		entry.once.Do(func() {
			entry.routes, entry.unsettled = resolver(cityPath)
			if entry.unsettled {
				entry.expires = time.Now().Add(cliStorageRoutesUnsettledTTL)
			}
		})
	}
	for {
		if registered, ok := registeredResidencyEntry(cityPath); ok {
			return registered.routes
		}
		entry := cliStorageRoutesEntryFor(clean)
		resolve(entry)
		if entry.abandoned {
			forgetCLIStorageRoutesEntry(clean, entry)
			continue
		}
		if entry.unsettled && !time.Now().Before(entry.expires) {
			// An expired unsettled answer is resolved again exactly once; the
			// fresh answer is returned even if it is unsettled too.
			forgetCLIStorageRoutesEntry(clean, entry)
			entry = cliStorageRoutesEntryFor(clean)
			resolve(entry)
			if entry.abandoned {
				forgetCLIStorageRoutesEntry(clean, entry)
				continue
			}
		}
		// A runtime that registered while this resolution ran retired no slot
		// (there was none yet), so this one would stay open for the whole
		// registration: retire it now and answer with the runtime's routes.
		if registered, ok := registeredResidencyEntry(cityPath); ok {
			retireCLIStorageRoutesFor(clean, registered.routes)
			return registered.routes
		}
		return entry.routes
	}
}

// cliStorageRefusalsPrinted holds every refusal this process has already put
// on stderr, so a re-resolution that reaches the same refusal does not repeat
// it.
var (
	cliStorageRefusalsMu      sync.Mutex
	cliStorageRefusalsPrinted map[string]bool
)

// printCLIStorageRefusal writes a refusal to cliStorageStderr once per
// process (per distinct message).
func printCLIStorageRefusal(refusal error) {
	msg := refusal.Error()
	cliStorageRefusalsMu.Lock()
	if cliStorageRefusalsPrinted[msg] {
		cliStorageRefusalsMu.Unlock()
		return
	}
	if cliStorageRefusalsPrinted == nil {
		cliStorageRefusalsPrinted = make(map[string]bool, 1)
	}
	cliStorageRefusalsPrinted[msg] = true
	cliStorageRefusalsMu.Unlock()
	fmt.Fprintln(cliStorageStderr, msg) //nolint:errcheck // best-effort stderr
}

// printCLIStorageDiagnostics writes the gate diagnostics a refusing
// resolution buffered to cliStorageStderr, as the gate used to write them
// directly.
func printCLIStorageDiagnostics(diagnostics *bytes.Buffer) {
	if diagnostics.Len() > 0 {
		cliStorageStderr.Write(diagnostics.Bytes()) //nolint:errcheck // best-effort stderr
	}
}

// forgetCLIStorageRoutesEntry drops a memo slot whose unsettled answer has
// expired — a refusal because city.toml did not load, or because the gate
// could not read what it needed. The next
// resolution for the city starts over and reads the config again, so a
// long-lived process sees the operator's fix instead of the refusal it took
// while the edit was half-finished. Only the slot this call resolved is
// dropped: a racing close may already have detached it, and a newer slot is not
// this call's to forget.
func forgetCLIStorageRoutesEntry(cityPath string, entry *cliStorageRoutesEntry) {
	cliStorageRoutesMu.Lock()
	defer cliStorageRoutesMu.Unlock()
	if cliStorageRoutesByCity[cityPath] == entry {
		delete(cliStorageRoutesByCity, cityPath)
	}
}

// prewarmCLIStorageRoutes resolves cityPath's routes in the background and
// returns the wait for it. A session hook calls it right after its own city
// config load and before it opens the city store: the routing read composes
// the config again and opens the class binding (0.16 s on maintainer-city),
// and the store open is independent of it, so the two overlap. Every class
// resolver the hook reaches then takes the routes this resolved, which are
// exactly the routes it would have resolved itself (one resolution per city per
// process).
//
// It must follow a load that ran the builtin readiness pass
// (ensureBuiltinPacksForConfigLoad), as loadCityConfig does: the routing read's
// composition needs the builtin pack caches that pass prepares. A composition
// that fails is retried once after that pass and otherwise refuses every
// relocatable class (resolveCLIStorageRoutes); it never routes them to the work
// store.
func prewarmCLIStorageRoutes(cityPath string) (wait func()) {
	resolve := cliStorageRoutesPrewarm
	done := make(chan struct{})
	go func() {
		defer close(done)
		resolve(cityPath)
	}()
	return func() { <-done }
}

// prewarmObservationStorageRoutes is prewarmCLIStorageRoutes for a verify-only
// command: it resolves the observation routes, under the verify-only boot gate.
func prewarmObservationStorageRoutes(cityPath string) (wait func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		observationStorageRoutesPrewarm(cityPath)
	}()
	return func() { <-done }
}

// observationStorageRoutesPrewarm is the resolution prewarmObservationStorageRoutes
// runs: a seam, so a test can see when it starts.
var observationStorageRoutesPrewarm = func(cityPath string) { _ = observationStorageRoutes(cityPath) }

// cliStorageRoutesPrewarm is the resolution prewarmCLIStorageRoutes runs: a
// seam, so a test can see when it starts.
var cliStorageRoutesPrewarm = func(cityPath string) { _ = cliStorageRoutes(cityPath) }

// cliStorageRoutesLoad declines the load-time revision snapshot. This is a
// routing read for a one-shot command: nothing downstream ever calls
// config.Revision() on the result, and building the snapshot content-hashes
// every file of every pack directory. On maintainer-city that hash alone was
// 10 s of an 11 s `gc ready` once the bd-env loads were memoized (cherry,
// 2026-09-23). Same rule as cmd_agent.go and the bd_env.go probe (ga-s3cnmy);
// TestCLIStorageRoutesDeclineTheRevisionSnapshot pins it.
var cliStorageRoutesLoad = config.LoadOptions{SkipRevisionSnapshot: true}

// resolveCLIStorageRoutes takes the verdict for one city, exactly once, and
// turns each of its three arms into routes: nil for a city that relocates
// nothing, the opened binding for one that has converged, and refusing stores
// for one this build must not serve.
//
// The config load is the only thing this adds to a city that relocates nothing:
// storageBootGate owns the bypass, so a city with no [storage] section
// constructs no registry, resolves no plan and reads no byte of a binding root
// through this path either. The bypass does read the city's served-binding
// note — one failed open on a city that never served a split — which is what
// keeps deleting the [storage] section from being a way past every hold the
// gate has.
//
// A config that will not load is REFUSED unless the city is provably
// single-store, never silently read as a city with no [storage] (split-default
// audit R1; see cli_storage_config_failure.go for the evidence rule). Which
// store a class lives in is exactly what the unreadable file says, so falling
// back to the work store guesses — and on a split city the guess is wrong in the
// worst way: reads go silently empty, and writes (a `gc mail send`, a session
// materialize) strand in the work ledger, where the next boot's containment
// check refuses the whole city until a fleet-stopped recovery. The refusal
// covers the relocatable classes only; work beads keep their path, so the
// city's backlog stays readable while the operator fixes the file. Neither
// answer is memoized (the second return value): the next resolution reads the
// config again, so a long-lived process sees the fix.
//
// A city.toml that does not exist at all is a different answer: there is no
// config to have failed, so the absent-section verdict applies, including the
// served-binding note that holds a city which once served a split.
//
// The composition is read straight from config rather than through
// loadCityConfigWithoutBuiltinPackRefresh, whose extras are wrong for a routing
// read: it stomps the process-wide feature-flag globals from whatever city it
// was handed, and this runs underneath call sites a command may reach with a
// scope of its own. Reading where the classes live must not be able to change
// what the command does.
func resolveCLIStorageRoutes(cityPath string) (routes *storageRoutes, unsettled bool) {
	return resolveCLIStorageRoutesWithGate(cliLeasingBootGate, cityPath)
}

// cliLeasingBootGate is storageBootGate with the containment lease opted in
// (design doc §4.4, §4.5 slice 2). The CLI funnel's recovering gate is the
// only caller that ever opts in: a one-shot command, not a long-lived
// controller, is the process this slice exists to stop re-reading the whole
// work ledger. The verify-only observation gate opts in too, with its own
// opener (observationStorageBootGate).
func cliLeasingBootGate(cityPath string, cfg *config.City, logPrefix string, rec events.Recorder, stderr io.Writer) (*storageRoutes, error) {
	return storageBootGateWith(cityPath, cfg, logPrefix, rec, stderr, storageBootGateOpts{lease: true})
}

// storageBootGateFunc is storageBootGate's shape, so the routing read can run
// under the recovering gate or the verify-only one.
type storageBootGateFunc func(cityPath string, cfg *config.City, logPrefix string, rec events.Recorder, stderr io.Writer) (*storageRoutes, error)

// resolveCLIStorageRoutesWithGate is resolveCLIStorageRoutes under bootGate.
func resolveCLIStorageRoutesWithGate(bootGate storageBootGateFunc, cityPath string) (routes *storageRoutes, unsettled bool) {
	tomlPath := filepath.Join(cityPath, "city.toml")
	cfg, _, err := config.LoadWithIncludesOptions(fsys.OSFS{}, tomlPath, cliStorageRoutesLoad)
	if err != nil && cityTOMLPresent(tomlPath) {
		// One retry after the builtin readiness pass, before refusing: a caller
		// that reached a class resolver without the load that prepares the
		// builtin pack caches (see prewarmCLIStorageRoutes) must not be refused
		// for a cache that was merely cold. Only the failure path pays for it.
		if readyErr := cliStorageRoutesReadyBuiltins(fsys.OSFS{}, tomlPath, io.Discard); readyErr == nil {
			cfg, _, err = config.LoadWithIncludesOptions(fsys.OSFS{}, tomlPath, cliStorageRoutesLoad)
		}
	}
	if err != nil {
		if !cityTOMLPresent(tomlPath) {
			cfg = nil
		} else {
			refusal := cityConfigLoadRefusal(cityPath, err)
			if refusal == nil {
				// Provably single-store: the work store is where its classes
				// live, so the identity answer is the right one. Still not
				// memoized — the repaired config may add a [storage].
				return nil, true
			}
			printCLIStorageRefusal(refusal)
			return refusingStorageRoutes("", refusal), true
		}
	}
	return resolveCLIStorageRoutesForWithGate(bootGate, cityPath, cfg)
}

// cliStorageRoutesReadyBuiltins is the builtin readiness pass the routing read
// retries its config load after: a seam, so a test can stand in for a cold
// cache being prepared.
var cliStorageRoutesReadyBuiltins = ensureBuiltinPacksForConfigLoad

// cityTOMLPresent reports whether the root config file exists. Only a provably
// absent file counts as absent: a stat that fails any other way is a config
// that did not load.
func cityTOMLPresent(tomlPath string) bool {
	_, err := os.Stat(tomlPath)
	return !errors.Is(err, fs.ErrNotExist)
}

// resolveCLIStorageRoutesForWithGate is resolveCLIStorageRoutes under bootGate once the config has
// loaded (cfg) or provably does not exist (nil cfg).
//
// unsettled is true for a refusal resting on a read the gate could not make
// (isTransientStorageGateFault): it is not memoized, so the next resolution
// tries again.
func resolveCLIStorageRoutesForWithGate(bootGate storageBootGateFunc, cityPath string, cfg *config.City) (routes *storageRoutes, unsettled bool) {
	// The gate's diagnostics are buffered and printed only with a refusal.
	// A city served degraded would otherwise repeat the whole containment
	// paragraph in every gc process; it gets exactly one warning line.
	var diagnostics bytes.Buffer
	if cfg == nil {
		// The CLI funnel is the only caller that ever opts into the
		// containment lease (design doc §4.4, §4.5 slice 2): a one-shot
		// command, not a long-lived controller, is the process this slice
		// exists to stop re-reading the whole work ledger.
		// A nil cfg takes storageBootGateWith's "no [storage] section"
		// branch before it ever reaches a lease-consuming check, so
		// opts.lease can make no difference here.
		routes, err := bootGate(cityPath, nil, cliStorageLogPrefix, nil, &diagnostics)
		if err != nil {
			printCLIStorageDiagnostics(&diagnostics)
			printCLIStorageRefusal(err)
			return refusingStorageRoutes("", err), isTransientStorageGateFault(err)
		}
		warnDegradedServing(routes, cliStorageStderr, cliStorageLogPrefix)
		return routes, false
	}
	// The worker-site verdict comes first, so a binding the descriptor does not
	// attach is never opened, and never created, in the box (DES-CN §4.4,
	// invariant 6). It is a standing refusal: work ids still resolve to work.
	if refusal := workerSiteStorageRefusal(cityPath, cfg.EffectiveStorage()); refusal != nil {
		printCLIStorageRefusal(refusal)
		_, binding := storageSplitShapeOf(cfg.EffectiveStorage())
		return refusingStorageRoutes(binding, refusal), false
	}
	routes, err := bootGate(cityPath, cfg, cliStorageLogPrefix, nil, &diagnostics)
	if err == nil {
		warnDegradedServing(routes, cliStorageStderr, cliStorageLogPrefix)
		// The one and only place a class store is given an emit target. A
		// one-shot command has no live event bus, so without this its writes to
		// a relocated class land in a store nothing observes; the controller
		// resolves its routes through openStorageRoutes, never here, so its
		// side stays exactly as it was. See class_store_emit.go.
		return routes.withCLIEmission(cityPath), false
	}
	// Once, here, rather than at each call site: a command that discards the
	// store error still has to leave the operator holding the remedy.
	printCLIStorageDiagnostics(&diagnostics)
	printCLIStorageRefusal(err)
	_, binding := storageSplitShapeOf(cfg.EffectiveStorage())
	return refusingStorageRoutes(binding, err), isTransientStorageGateFault(err)
}

// cliStorageRoutesResolved reports whether this process has already entered
// the funnel for cityPath, WITHOUT entering it. A caller about to open the
// city's binding for itself uses it to stay off a root the funnel may hold.
func cliStorageRoutesResolved(cityPath string) bool {
	if cityPath == "" {
		return false
	}
	cliStorageRoutesMu.Lock()
	defer cliStorageRoutesMu.Unlock()
	_, ok := cliStorageRoutesByCity[filepath.Clean(cityPath)]
	return ok
}

// cliStorageRoutesEntryFor returns the memo slot for one city, creating it under
// the lock and resolving it outside — an open that takes a database lock must
// not be performed holding a mutex every other call site is waiting on.
func cliStorageRoutesEntryFor(cityPath string) *cliStorageRoutesEntry {
	cliStorageRoutesMu.Lock()
	defer cliStorageRoutesMu.Unlock()
	if cliStorageRoutesByCity == nil {
		cliStorageRoutesByCity = make(map[string]*cliStorageRoutesEntry, 1)
	}
	entry, ok := cliStorageRoutesByCity[cityPath]
	if !ok {
		entry = &cliStorageRoutesEntry{}
		cliStorageRoutesByCity[cityPath] = entry
	}
	return entry
}

// retireCLIStorageRoutesFor drops cityPath's funnel memo and closes the routes it
// opened, unless they are keep: the routes a runtime is registering, which the
// one-shot `gc start` pass registers straight from the funnel. Registration and
// unregistration call it, so a memo taken before a runtime booted (or while it
// was stopped, around a `gc storage migrate`) does not outlive the boundary:
// the next resolution reads the city's config again. A close failure is
// reported on cliStorageStderr; the memo is detached either way.
func retireCLIStorageRoutesFor(cityPath string, keep *storageRoutes) {
	if cityPath == "" {
		return
	}
	key := filepath.Clean(cityPath)
	cliStorageRoutesMu.Lock()
	entry, ok := cliStorageRoutesByCity[key]
	if !ok {
		cliStorageRoutesMu.Unlock()
		return
	}
	// A resolution in flight finishes before the entry is judged; sync.Once.Do
	// returns only after the resolving call has. A slot no resolver has entered
	// yet is marked abandoned instead, so the resolver about to enter it
	// resolves again rather than taking the empty answer.
	cliStorageRoutesMu.Unlock()
	entry.once.Do(func() { entry.abandoned = true })
	if keep != nil && entry.routes == keep {
		return
	}
	cliStorageRoutesMu.Lock()
	if cliStorageRoutesByCity[key] != entry {
		cliStorageRoutesMu.Unlock()
		return
	}
	delete(cliStorageRoutesByCity, key)
	cliStorageRoutesMu.Unlock()
	if err := entry.routes.close(); err != nil {
		fmt.Fprintf(cliStorageStderr, "%s: closing the one-shot storage routes of %s: %v\n", cliStorageLogPrefix, key, err) //nolint:errcheck // best-effort stderr
	}
}

// closeCLIStorageRoutes releases every binding the one-shot funnel opened in this
// process. It is wired into the CLI's own exit path (main.go), which is the only
// place that knows the last call site has run.
//
// The memo is detached under the lock before anything is closed, so a second
// call closes nothing and the next resolution starts from an empty memo and
// opens again. A resolution already in flight when the memo is detached is
// waited for and its routes closed, so its caller can get a closed store for
// that one call (it fails closed with the store's own error).
//
// The DERIVED memo goes with it. cliResidencyBindings caches the class-to-store
// grouping it read out of these routes, so leaving it behind would let the next
// by-id resolution plan legs over stores this call just closed — the memo one
// layer up outliving the one it was derived from.
func closeCLIStorageRoutes() error {
	cliStorageRoutesMu.Lock()
	entries := cliStorageRoutesByCity
	cliStorageRoutesByCity = nil
	cliStorageRoutesMu.Unlock()
	resetCLIResidencyBindings()
	cliStorageRefusalsMu.Lock()
	cliStorageRefusalsPrinted = nil
	cliStorageRefusalsMu.Unlock()
	storageWarningsMu.Lock()
	storageWarningsPrinted = nil
	storageWarningsMu.Unlock()

	var errs []error
	for _, entry := range entries {
		// A resolution still in flight owns a store this close would otherwise
		// leak: sync.Once.Do returns only after the resolving call has returned,
		// so waiting on it here is what makes the opened routes visible.
		entry.once.Do(func() { entry.abandoned = true })
		if err := entry.routes.close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// refusingStorageRoutes routes every infrastructure class at a store that
// refuses, leaving work where it is.
//
// It relocates the same set the supported split relocates — everything that is
// not work — rather than the set the config happens to name, because a refused
// city includes the arrangements this build cannot even read a class map out of.
// Under-refusing there would leave a class silently on the work store, which is
// the exact failure the refusal exists to prevent.
func refusingStorageRoutes(binding string, refusal error) *storageRoutes {
	store := refusedClassStore{err: standingStorageRefusal{err: refusal}}
	routes := &storageRoutes{stores: make(map[coordclass.Class]beads.Store), binding: binding}
	for _, class := range coordclass.Classes() {
		if class.IsInfrastructure() {
			routes.stores[class] = store
		}
	}
	return routes
}

// standingStorageRefusal marks an error as the verdict this build took about a
// CITY, rather than a fault a particular read ran into. The message is the
// refusal verbatim — wrapping adds no prefix — and the only thing the wrapper
// adds is that the two can be told apart.
//
// They are told apart because a caller can act on the difference. A refused
// city still serves its WORK beads from its work ledger, which is the whole
// reason this file leaves work unrouted; so a caller holding a work id has been
// told nothing about that id and must keep its existing path, while a caller
// holding an id only a relocated class could own has been told the one thing
// that matters. Answering both the same way turns a storage misconfiguration
// into a city where no `gc bd` write runs at all.
type standingStorageRefusal struct{ err error }

func (e standingStorageRefusal) Error() string { return e.err.Error() }
func (e standingStorageRefusal) Unwrap() error { return e.err }

// The predicate over this type is storeref.IsStandingRefusal, which matches on
// the StandingStorageRefusal() marker (declared in residency_topology.go)
// instead of on this concrete type. cmd/gc had its own errors.As spelling until
// the claim route stopped needing one: with the last production caller collapsed
// onto the resolver, a second predicate could only drift from the one the
// resolver's leg policy actually consults.

// refusedClassStore is the store a relocated class resolves to on a city this
// build must not serve: every operation fails with the refusal that says why and
// names the command that fixes it.
//
// It is deliberately a whole beads.Store and not a nil one. A nil store panics
// at the first read, and the panic names a line of Go rather than the city's
// storage state; this answers every call site — the ones that report the error
// and the ones that only stop — with the operator's own remedy.
//
// The optional capabilities below are implemented for the same reason: a caller
// that type-asserts one and finds it missing takes a fallback path, and every
// extra path is another chance to end up somewhere that does not refuse. Every
// method here, required or optional, returns the same refusal.
type refusedClassStore struct{ err error }

func (s refusedClassStore) Create(beads.Bead) (beads.Bead, error) { return beads.Bead{}, s.err }
func (s refusedClassStore) Get(string) (beads.Bead, error)        { return beads.Bead{}, s.err }
func (s refusedClassStore) Update(string, beads.UpdateOpts) error { return s.err }
func (s refusedClassStore) Close(string) error                    { return s.err }
func (s refusedClassStore) Reopen(string) error                   { return s.err }
func (s refusedClassStore) CloseAll([]string, map[string]string) (int, error) {
	return 0, s.err
}
func (s refusedClassStore) List(beads.ListQuery) ([]beads.Bead, error) { return nil, s.err }
func (s refusedClassStore) ListOpen(...string) ([]beads.Bead, error)   { return nil, s.err }
func (s refusedClassStore) Ready(...beads.ReadyQuery) ([]beads.Bead, error) {
	return nil, s.err
}

func (s refusedClassStore) Children(string, ...beads.QueryOpt) ([]beads.Bead, error) {
	return nil, s.err
}

func (s refusedClassStore) ListByLabel(string, int, ...beads.QueryOpt) ([]beads.Bead, error) {
	return nil, s.err
}

func (s refusedClassStore) ListByAssignee(string, string, int) ([]beads.Bead, error) {
	return nil, s.err
}

func (s refusedClassStore) ListByMetadata(map[string]string, int, ...beads.QueryOpt) ([]beads.Bead, error) {
	return nil, s.err
}
func (s refusedClassStore) SetMetadata(string, string, string) error { return s.err }
func (s refusedClassStore) SetMetadataBatch(string, map[string]string) error {
	return s.err
}

// Claim and ReleaseIfCurrent are the conditional-assignment pair. They are
// here for the reason the whole optional set is: the by-ID class front door
// discovers them by type assertion, and a refusing store that lacked them
// would answer "this store cannot claim" — a statement about a capability —
// where the truth is that this city must not be served at all.
func (s refusedClassStore) Claim(string, string) (beads.Bead, bool, error) { //nolint:unparam // a refusing store returns the refusal and never a value
	return beads.Bead{}, false, s.err
}

func (s refusedClassStore) ReleaseIfCurrent(string, string) (bool, error) { //nolint:unparam // a refusing store returns the refusal and never a value
	return false, s.err
}

func (s refusedClassStore) SetLocalString(string, string, string) error { return s.err }
func (s refusedClassStore) GetLocalString(string, string) (string, error) {
	return "", s.err
}
func (s refusedClassStore) Tx(string, func(beads.Tx) error) error { return s.err }
func (s refusedClassStore) Delete(string) error                   { return s.err }
func (s refusedClassStore) Ping() error                           { return s.err }
func (s refusedClassStore) DepAdd(string, string, string) error   { return s.err }
func (s refusedClassStore) DepRemove(string, string) error        { return s.err }
func (s refusedClassStore) DepList(string, string) ([]beads.Dep, error) {
	return nil, s.err
}

func (s refusedClassStore) ReadyContext(context.Context, ...beads.ReadyQuery) ([]beads.Bead, error) { //nolint:unparam // a refusing store returns the refusal and never a value
	return nil, s.err
}

func (s refusedClassStore) CreateWithStorage(beads.Bead, beads.StorageClass) (beads.Bead, error) { //nolint:unparam // a refusing store returns the refusal and never a value
	return beads.Bead{}, s.err
}

func (s refusedClassStore) ApplyGraphPlanWithStorage(context.Context, *beads.GraphApplyPlan, beads.StorageClass) (*beads.GraphApplyResult, error) { //nolint:unparam // a refusing store returns the refusal and never a value
	return nil, s.err
}

func (s refusedClassStore) WaitForParentProjection(context.Context, string, string, string) error {
	return s.err
}
