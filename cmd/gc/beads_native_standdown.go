package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
)

// Native stand-down (gc v1.5.2 bridge, WI-5).
//
// The controller holds native beads handles on direct scopes for its whole
// lifetime, and both the WI-2 gate and the library's own forward-drift guard
// run only at open. Each controller tick this monitor re-runs the same WI-2
// checks against the scopes the controller still serves natively:
//
//   - bd_series, only when the bd binary's identity changed (a stat of the bd
//     the city resolves, found the way its bd subprocesses find it; how the
//     city selects bd is decided again only when the controller's config
//     changes; no exec otherwise), so a `brew upgrade` to bd 1.4, or a bd 1.4
//     installed earlier on a searched PATH, while the city runs is seen
//     within one tick;
//   - schema_compat, per native scope, so a store migrated ahead of the linked
//     library (`bd migrate schema`) is seen within one tick. It reads two
//     cursor rows over the store's own live handle, signed in the way the
//     store is, so an external endpoint whose root/plaintext login preflight
//     cannot make is read like any other. Preflight's reader serves only a
//     store with no SQL handle (an embedded engine). A read that defers (an
//     external endpoint that did not answer) is retried on the next tick and
//     then on a backoff; it never leaves the check.
//
// On a FAIL the scope is latched and its native handles fenced first (no write
// after detection; in-flight operations finish), then the controller reopens
// its stores through the factory by the config-reload path, which selects the
// bd CLI. A store that detected the skew itself (a reconnect refused with
// SchemaSkewError) is reopened the same way. Each stand-down is logged and
// emitted once, and recorded in a runtime marker `gc doctor` reads. The
// residual window is one tick: "gc stop before migrating" stays the procedure.
//
// The native engines of the city's storage binding (the store its relocated
// classes are served from) are checked the same way, but they have no bd CLI
// fallback and storage boot opens them once per process: a failing binding is
// fenced for good, its operations fail with the provider's unsupported-schema
// refusal, and it is announced but never reopened.
//
// The latch is per process, so the controller cannot fence a native handle
// another long-lived process holds. Two kinds of process hold one for the life
// of a session, and each runs the same checks on what it holds:
//
//   - the control dispatcher's serve loop (`gc convoy control --serve
//     --follow`) memoizes the binding's engine and is the busiest writer of the
//     graph class: it checks that engine before each drain cycle
//     (newServeStandDownGuard);
//   - a session's nudge poller (`gc nudge poll`, which every non-ACP session
//     runs under the default legacy nudge dispatcher) opens the city store
//     once and writes session and nudge beads through it: it checks that store
//     and the binding engines its classes resolve to before each tick that has
//     a nudge due, and on a FAIL reopens its stores through the factory, which
//     selects the bd CLI (newPollStandDownGuard).
//
// Every other gc process opens its stores per command through the factory,
// whose preflight runs the same checks at open.

// nativeStandDownChecker is the WI-2 decision the monitor re-runs.
// contract.PreflightChecker implements it.
type nativeStandDownChecker interface {
	CheckBDSeries() contract.PreflightCheckResult
	CheckSchemaCompat(scope string) contract.PreflightCheckResult
}

const (
	// nativeStandDownSchemaConcurrency bounds the per-tick schema_compat reads
	// that run at once, so a city with many native rigs pays roughly one
	// round trip of latency per tick rather than one per scope.
	nativeStandDownSchemaConcurrency = 4
	// nativeStandDownReopenBackoffFloor and ...Ceiling bound the wait between store
	// reopens while a fenced store is still held because a reopen failed. A
	// reopen is a full store reload; the fence already stops every write.
	nativeStandDownReopenBackoffFloor   = 30 * time.Second
	nativeStandDownReopenBackoffCeiling = 5 * time.Minute
	// nativeStandDownDeferredReadFloor and ...Ceiling space the schema_compat
	// re-reads of an external endpoint whose cursors gc could not read (the
	// deferred PASS). The first deferral is re-read on the next tick, so a
	// transient failure (a Dolt restart, a read timeout) delays detection by
	// one tick; consecutive deferrals back off, so an endpoint that stays
	// unreachable costs one failed read per backoff rather than one per tick.
	nativeStandDownDeferredReadFloor   = 30 * time.Second
	nativeStandDownDeferredReadCeiling = 5 * time.Minute
)

// standDownPreflightChecker builds the preflight checker the stand-down checks
// take bd_series, the schema ceilings and the deferral rule from, and whose
// cursor reader serves a native store with no SQL handle. A seam for tests.
var standDownPreflightChecker = func(cityPath string) contract.PreflightChecker {
	return newBeadsPreflightChecker(cityPath, "bd")
}

// nativeStandDownBackoff is the wait after the n-th consecutive failure
// (n >= 1): floor, doubling with each further failure, capped at ceiling.
func nativeStandDownBackoff(n int, floor, ceiling time.Duration) time.Duration {
	wait := floor
	for i := 1; i < n && wait < ceiling; i++ {
		wait *= 2
	}
	return min(wait, ceiling)
}

// deferredSchemaRead tracks an external endpoint whose last schema_compat
// reads were deferred.
type deferredSchemaRead struct {
	// deferrals counts consecutive deferred results.
	deferrals int
	// nextAt is when the scope is read again; zero means the next tick.
	nextAt time.Time
}

// nativeStandDownLostCapabilities names what a scope loses when it leaves the
// native store mid-run (R9). The bd CLI has no equivalent for these, so the
// stand-down says so instead of degrading silently.
const nativeStandDownLostCapabilities = "dependency edge-payload reads now refuse (no bd CLI equivalent); " +
	"atomic conditional close and multi-write transactions run as separate bd writes, as on proxied cities; " +
	"counts fall back to list scans"

type nativeStandDownMonitor struct {
	cityPath string
	// fingerprint identifies the bd binary the city resolves (path, size,
	// mtime) without executing it.
	fingerprint func() (string, error)
	// checker builds the WI-2 checker for the native stores a tick checks;
	// called at most once per tick, and only when there is something to check.
	checker func(held, bindings []*beads.NativeDoltStore) nativeStandDownChecker
	// held lists the native stores the controller currently serves and
	// reopens through the factory: the city store and every rig store. Nil
	// means none.
	held func() []*beads.NativeDoltStore
	// bindings lists the native engines of the city's storage binding. They
	// are checked like held stores, but have no bd CLI fallback and are never
	// reopened. Nil means none.
	bindings func() []*beads.NativeDoltStore
	// reopen re-selects every controller store through the factory.
	reopen   func()
	recorder events.Recorder
	logf     func(format string, args ...any)
	now      func() time.Time
	// writesMarker reports that this monitor mirrors its stand-downs into the
	// city's doctor marker. Only the controller's does: the marker records the
	// controller's PID, and gc doctor trusts it while that process lives.
	writesMarker bool

	// lastFingerprint is the bd identity whose series check gave a definite
	// PASS or FAIL. A WARN (bd version failed, e.g. mid-upgrade) leaves it
	// unset so the next tick checks again.
	lastFingerprint string
	reopenFailures  int
	nextReopenAt    time.Time
	// deferred holds external endpoints whose cursors gc could not read (the
	// deferred schema_compat PASS: the read over the store's own handle
	// failed). They stay in the check: re-read on the next tick, then on a
	// growing backoff while the reads keep deferring. A read that is not
	// deferred removes the scope from the map.
	deferred map[string]deferredSchemaRead
	// announced is the stand-downs this monitor logged and emitted, by scope;
	// bindingScopes marks those that are a storage binding's engine, so the
	// doctor marker can say they have no bd CLI fallback.
	announced     map[string]beads.NativeStandDown
	bindingScopes map[string]bool
	// markerGen is the latch generation the doctor marker last mirrored, and
	// markerSynced reports that a sync succeeded at all. The first tick always
	// syncs, whatever the generation happens to be, and a failed write leaves
	// both unchanged, so the next tick writes again.
	markerGen    uint64
	markerSynced bool
	// markerChecked records that a marker left before this monitor started was
	// reconciled: every scope it names whose process-wide latch is still set
	// (a supervisor restarted the city in this process) is adopted, and the
	// first sync rewrites or removes the rest. A new process has no latches,
	// so it adopts nothing and re-evaluates native eligibility from scratch.
	markerChecked bool
}

func newControllerNativeStandDownMonitor(cs *controllerState, logf func(format string, args ...any)) *nativeStandDownMonitor {
	cityPath := cs.cityPath
	var recorder events.Recorder
	if cs.eventProv != nil {
		recorder = cs.eventProv
	}
	bd := &bdFingerprinter{cityPath: cityPath, config: cs.Config, selectBd: bdSelectionForScope}
	return &nativeStandDownMonitor{
		cityPath:     cityPath,
		fingerprint:  bd.fingerprint,
		checker:      controllerStandDownCheckerFor(cityPath),
		held:         cs.heldNativeStores,
		bindings:     cs.nativeBindingEngines,
		reopen:       cs.reopenStoresAfterNativeStandDown,
		recorder:     recorder,
		logf:         logf,
		now:          time.Now,
		writesMarker: true,
	}
}

// newWorkflowServeStandDownGuard builds the stand-down check the control
// dispatcher's serve drain runs before each cycle. A seam for tests.
var newWorkflowServeStandDownGuard = newServeStandDownGuard

// newServeStandDownGuard builds the stand-down check the control dispatcher's
// serve loop runs on the storage-binding engines it holds open: its graph
// class resolves through cliStorageRoutes, which opens the binding's engine
// once per process. The serve drain runs the checks on that engine before each
// cycle and fences it on a FAIL; its writes then refuse with the binding's
// unsupported-schema error. One drain call is not one cycle: it lists the
// queue again after every cycle that processed a bead, so a busy dispatcher
// stays inside one call for minutes, and a check per call would leave that
// whole call unfenced. It holds no city or rig store (each dispatch opens its
// scope store through the factory, which gates the open), so it reopens
// nothing.
func newServeStandDownGuard(cityPath string, stderr io.Writer) *nativeStandDownMonitor {
	return newSessionProcessStandDownGuard(cityPath, stderr)
}

// newNudgePollStandDownGuard builds the stand-down check a nudge poller runs
// before each tick that has a nudge due. A seam for tests.
var newNudgePollStandDownGuard = newPollStandDownGuard

// newPollStandDownGuard builds the stand-down check a nudge poller (`gc nudge
// poll`) runs on the stores it reads and writes through. It checks the work
// store the poller opened, and reopens the poller's stores through the factory
// once that store is fenced; the factory then selects the bd CLI for the
// stood-down scope. A class relocated onto a storage binding is served by the
// binding's engine instead, which is checked as a binding: fenced for good,
// never reopened.
func newPollStandDownGuard(cityPath string, stores *nudgePollStores, stderr io.Writer) *nativeStandDownMonitor {
	guard := newSessionProcessStandDownGuard(cityPath, stderr)
	guard.held = stores.heldNative
	guard.reopen = func() { stores.reopen(guard.logf) }
	return guard
}

// newSessionProcessStandDownGuard builds the stand-down check a process other
// than the controller runs on the native handles it holds for the life of its
// session. The controller's monitor cannot fence them (the latch is per
// process), so the process runs the same checks itself.
//
// It checks only the routes this process already holds open, so it opens no
// binding of its own. It only logs: the controller announces the same
// stand-down on the event bus and in the doctor marker, which records the
// controller's PID. How the city selects bd is decided once per process, which
// is enough: workspace.env is part of the session's launch identity, so a
// change to it relaunches the session. The selection is still resolved on
// every check, so a bd installed earlier on a searched PATH is seen.
func newSessionProcessStandDownGuard(cityPath string, stderr io.Writer) *nativeStandDownMonitor {
	bd := &bdFingerprinter{
		cityPath: cityPath,
		config:   func() *config.City { return nil },
		selectBd: bdSelectionForScope,
	}
	return &nativeStandDownMonitor{
		cityPath:    cityPath,
		fingerprint: bd.fingerprint,
		checker:     controllerStandDownCheckerFor(cityPath),
		bindings: func() []*beads.NativeDoltStore {
			return nativeBindingEnginesOf(heldCLIStorageRoutes(cityPath))
		},
		logf: func(format string, args ...any) {
			fmt.Fprintf(stderr, format, args...) //nolint:errcheck // best-effort stderr
		},
		now: time.Now,
	}
}

// nudgePollStores is what a nudge poller reads and writes through for the life
// of its session: the nudges-class store its deliveries record queued nudges
// in, the session-class store resolved from it (the observe read and the
// delivery stamp), and the work store the open returned, which is the one
// handle the poller owns. On a city that relocates neither class, all three
// are that work store.
type nudgePollStores struct {
	cityPath string
	cfg      *config.City
	nudges   beads.NudgesStore
	sessions beads.Store
	opened   beads.Store
}

// openNudgePollStores opens a nudge poller's stores through the factory.
func openNudgePollStores(cityPath string, cfg *config.City) (*nudgePollStores, error) {
	nudges, opened, err := openNudgeBeadStoreOwned(cityPath)
	if err != nil {
		return nil, err
	}
	stores := &nudgePollStores{cityPath: cityPath, cfg: cfg}
	stores.set(nudges, opened)
	return stores, nil
}

func (s *nudgePollStores) set(nudges beads.NudgesStore, opened beads.Store) {
	s.nudges, s.opened = nudges, opened
	s.sessions = cliSessionStore(nudges.Store, s.cfg, s.cityPath)
}

// heldNative lists the native store behind the work store the poller opened,
// the one store its stand-down guard reopens through the factory.
func (s *nudgePollStores) heldNative() []*beads.NativeDoltStore {
	if native := nativeDoltStoreBehind(s.opened); native != nil {
		return []*beads.NativeDoltStore{native}
	}
	return nil
}

// reopen opens the stores again through the factory, which selects the bd CLI
// for a scope this process stood down, and closes the work store it replaces.
// A failed open keeps the current stores: their fenced handle refuses every
// operation, and the guard retries the reopen on a backoff.
func (s *nudgePollStores) reopen(logf func(format string, args ...any)) {
	nudges, opened, err := openNudgeBeadStoreOwned(s.cityPath)
	if err != nil {
		logf("gc nudge poll: reopening the nudge store after a native stand-down: %v\n", err)
		return
	}
	replaced := s.opened
	s.set(nudges, opened)
	if err := closeBeadStoreHandle(replaced); err != nil {
		logf("gc nudge poll: closing the stood-down nudge store: %v\n", err)
	}
}

// controllerStandDownCheckerFor returns the monitor's checker builder for a
// city: preflight's checks, with each native scope's schema read over its own
// store.
func controllerStandDownCheckerFor(cityPath string) func(held, bindings []*beads.NativeDoltStore) nativeStandDownChecker {
	return func(held, bindings []*beads.NativeDoltStore) nativeStandDownChecker {
		return newControllerStandDownChecker(standDownPreflightChecker(cityPath), held, bindings)
	}
}

// tick runs one stand-down pass. It is cheap when nothing is native: no stat,
// no exec, no query.
func (m *nativeStandDownMonitor) tick() {
	if m == nil {
		return
	}
	held, bindings := m.heldStores(), m.bindingEngines()
	if live := liveNativeScopes(held, bindings); len(live) > 0 {
		m.check(live, m.checker(held, bindings))
	}
	// A stood-down binding engine stays fenced: there is no bd CLI store to
	// reopen it onto, so it is only announced.
	m.announceBindings(fencedNativeScopes(bindings))
	if fenced := fencedNativeScopes(held); len(fenced) > 0 {
		m.announce(fenced, storeStandDownMessage)
		m.reopenWithBackoff()
	} else {
		m.reopenFailures, m.nextReopenAt = 0, time.Time{}
	}
	if m.writesMarker {
		m.syncMarker()
	}
}

func (m *nativeStandDownMonitor) heldStores() []*beads.NativeDoltStore {
	if m.held == nil {
		return nil
	}
	return m.held()
}

func (m *nativeStandDownMonitor) bindingEngines() []*beads.NativeDoltStore {
	if m.bindings == nil {
		return nil
	}
	return m.bindings()
}

// check re-runs the WI-2 checks against the scopes still served natively and
// latches (fences) every scope that fails one.
func (m *nativeStandDownMonitor) check(live []string, checker nativeStandDownChecker) {
	if fp, err := m.fingerprint(); err == nil && fp != m.lastFingerprint {
		result := checker.CheckBDSeries()
		switch result.State {
		case contract.PreflightCheckFail:
			m.lastFingerprint = fp
			for _, scope := range live {
				beads.StandDownNativeScope(scope, string(result.ID), result.Summary)
			}
		case contract.PreflightCheckPass:
			m.lastFingerprint = fp
		}
	}
	now := m.clock()
	var scopes []string
	for _, scope := range live {
		if _, latched := beads.NativeStandDownFor(scope); latched {
			continue
		}
		if now.Before(m.deferred[scope].nextAt) {
			continue
		}
		scopes = append(scopes, scope)
	}
	results := make([]contract.PreflightCheckResult, len(scopes))
	sem := make(chan struct{}, nativeStandDownSchemaConcurrency)
	var wg sync.WaitGroup
	for i, scope := range scopes {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, scope string) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = checker.CheckSchemaCompat(scope)
		}(i, scope)
	}
	wg.Wait()
	for i, result := range results {
		if contract.SchemaCheckDeferred(result) {
			m.deferSchemaRead(scopes[i], now)
			continue
		}
		delete(m.deferred, scopes[i])
		if result.State == contract.PreflightCheckFail {
			beads.StandDownNativeScope(scopes[i], string(result.ID), result.Summary)
		}
	}
}

// deferSchemaRead records a deferred schema_compat result for scope: the
// first is re-read on the next tick, each further consecutive one after a
// growing wait.
func (m *nativeStandDownMonitor) deferSchemaRead(scope string, now time.Time) {
	if m.deferred == nil {
		m.deferred = map[string]deferredSchemaRead{}
	}
	read := m.deferred[scope]
	read.deferrals++
	read.nextAt = time.Time{}
	if read.deferrals > 1 {
		read.nextAt = now.Add(nativeStandDownBackoff(read.deferrals-1, nativeStandDownDeferredReadFloor, nativeStandDownDeferredReadCeiling))
	}
	m.deferred[scope] = read
}

// reopenWithBackoff reopens the controller's stores while a fenced store is
// still held. A reopen that leaves a fenced store in place (the factory or a
// store open failed) is retried after a growing wait, not on every tick.
func (m *nativeStandDownMonitor) reopenWithBackoff() {
	now := m.clock()
	if !m.nextReopenAt.IsZero() && now.Before(m.nextReopenAt) {
		return
	}
	m.reopen()
	if len(fencedNativeScopes(m.heldStores())) == 0 {
		m.reopenFailures, m.nextReopenAt = 0, time.Time{}
		return
	}
	m.reopenFailures++
	wait := nativeStandDownBackoff(m.reopenFailures, nativeStandDownReopenBackoffFloor, nativeStandDownReopenBackoffCeiling)
	m.nextReopenAt = now.Add(wait)
	if m.logf != nil {
		m.logf("beads: store reopen after a native stand-down left a stood-down store in place; retrying in %s (fenced stores refuse every operation meanwhile)\n", wait)
	}
}

func (m *nativeStandDownMonitor) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// storeStandDownMessage describes the stand-down of a city or rig store, which
// the reopen moves onto the bd CLI.
func storeStandDownMessage(record beads.NativeStandDown) string {
	return fmt.Sprintf("beads: native store for %s stood down to the bd CLI (%s: %s). Lost while it stays on the bd CLI: %s. "+
		"Follow the bd upgrade guidance (gc stop before bd migrate schema). The scope returns to native only when bd_series and schema_compat both pass again at a store reopen (gc stop && gc start), or after the supervisor restarts.",
		record.Scope, record.Gate, record.Reason, nativeStandDownLostCapabilities)
}

// bindingStandDownMessage describes the stand-down of a storage binding's
// engine, which has no bd CLI store to move onto.
func bindingStandDownMessage(record beads.NativeStandDown) string {
	return fmt.Sprintf("beads: storage binding engine for %s stood down mid-run (%s failed: %s). Unlike a city or rig store, a storage binding has no bd CLI fallback: "+
		"every operation on the classes it serves now fails with the binding's unsupported-schema error for the life of this process (for the controller, the supervisor when one hosts the city). "+
		"Return bd to the linked release series and the store to a schema the linked library supports, or move the binding to the bd provider, then restart.",
		record.Scope, record.Gate, record.Reason)
}

// announceBindings announces stood-down storage-binding engines, and marks
// them as bindings for the doctor marker.
func (m *nativeStandDownMonitor) announceBindings(scopes []string) {
	for _, scope := range scopes {
		m.markBinding(scope)
	}
	m.announce(scopes, bindingStandDownMessage)
}

func (m *nativeStandDownMonitor) markBinding(scope string) {
	if m.bindingScopes == nil {
		m.bindingScopes = map[string]bool{}
	}
	m.bindingScopes[scope] = true
}

// announce logs and emits each newly stood-down scope once, in the words
// describe gives it.
func (m *nativeStandDownMonitor) announce(scopes []string, describe func(beads.NativeStandDown) string) {
	if len(scopes) == 0 {
		return
	}
	if m.announced == nil {
		m.announced = map[string]beads.NativeStandDown{}
	}
	for _, scope := range scopes {
		record, ok := beads.NativeStandDownFor(scope)
		if !ok {
			continue
		}
		if prior, seen := m.announced[scope]; seen && prior.At.Equal(record.At) {
			continue
		}
		m.announced[scope] = record
		message := describe(record)
		if m.logf != nil {
			m.logf("%s\n", message)
		}
		if m.recorder == nil {
			continue
		}
		payload, _ := json.Marshal(map[string]any{
			"scope":  scope,
			"gate":   record.Gate,
			"reason": record.Reason,
			"at":     record.At.Format(time.RFC3339),
		})
		m.recorder.Record(events.Event{
			Type:    events.BeadsStoreNativeStoodDown,
			Ts:      time.Now().UTC(),
			Actor:   "gc",
			Subject: scope,
			Message: message,
			Payload: payload,
		})
	}
}

// syncMarker mirrors this city's stood-down scopes into the doctor marker on
// the monitor's first tick, whenever a process-wide latch changes, and after a
// write that failed, dropping scopes whose latch the factory cleared. An empty
// set removes the marker.
func (m *nativeStandDownMonitor) syncMarker() {
	if !m.markerChecked {
		m.markerChecked = true
		m.adoptMarker()
	}
	gen := beads.NativeStandDownGeneration()
	if m.markerSynced && gen == m.markerGen {
		return
	}
	current, bindings := m.currentStandDowns()
	if err := beads.WriteNativeStandDownMarker(m.cityPath, os.Getpid(), current, bindings); err != nil {
		if m.logf != nil {
			m.logf("beads: native stand-down marker: %v\n", err)
		}
		return
	}
	m.markerGen, m.markerSynced = gen, true
}

// adoptMarker takes over, from a marker written before this monitor started,
// every scope whose latch is still set in this process.
func (m *nativeStandDownMonitor) adoptMarker() {
	marker, exists, _ := beads.ReadNativeStandDownMarker(m.cityPath)
	if !exists {
		return
	}
	if m.announced == nil {
		m.announced = map[string]beads.NativeStandDown{}
	}
	for _, sd := range marker.StandDowns {
		if record, ok := beads.NativeStandDownFor(sd.Scope); ok {
			m.announced[record.Scope] = record
		}
	}
	for _, scope := range marker.Bindings {
		if _, adopted := m.announced[scope]; adopted {
			m.markBinding(scope)
		}
	}
}

// currentStandDowns lists, by scope, the announced stand-downs whose latch is
// still set, and the binding scopes among them, and forgets the rest.
func (m *nativeStandDownMonitor) currentStandDowns() ([]beads.NativeStandDown, []string) {
	current := make([]beads.NativeStandDown, 0, len(m.announced))
	var bindings []string
	for scope := range m.announced {
		record, ok := beads.NativeStandDownFor(scope)
		if !ok {
			delete(m.announced, scope)
			delete(m.bindingScopes, scope)
			continue
		}
		current = append(current, record)
		if m.bindingScopes[scope] {
			bindings = append(bindings, scope)
		}
	}
	sort.Slice(current, func(i, j int) bool { return current[i].Scope < current[j].Scope })
	sort.Strings(bindings)
	return current, bindings
}

// liveNativeScopes is the distinct scopes of the given stores that are not
// fenced.
func liveNativeScopes(groups ...[]*beads.NativeDoltStore) []string {
	return nativeScopes(false, groups...)
}

// fencedNativeScopes is the distinct scopes of the given stores that are
// fenced.
func fencedNativeScopes(groups ...[]*beads.NativeDoltStore) []string {
	return nativeScopes(true, groups...)
}

func nativeScopes(fenced bool, groups ...[]*beads.NativeDoltStore) []string {
	seen := map[string]bool{}
	var out []string
	for _, group := range groups {
		for _, store := range group {
			scope := beads.NativeDoltStoreScope(store)
			if scope == "" || seen[scope] || beads.NativeDoltStoreStoodDown(store) != fenced {
				continue
			}
			seen[scope] = true
			out = append(out, scope)
		}
	}
	sort.Strings(out)
	return out
}

// controllerStandDownChecker is the WI-2 checker for one stand-down pass. Its
// schema_compat reads each native scope's cursors over the store's own live
// handle, the database the store writes to, signed in the way the store is,
// and takes preflight's decision against preflight's ceilings:
//
//   - a held city or rig store falls back to preflight's reader only when it
//     has no SQL handle (an embedded engine). Preflight's root/plaintext probe
//     cannot sign in to an external endpoint, which a held store's own handle
//     already has, so the probe would only ever defer for one.
//   - a storage binding's workspace is not a city or rig scope, so gc cannot
//     resolve its endpoint the way preflight resolves a scope's: a binding
//     scope is read over its engine alone, and a read that fails is a WARN.
type controllerStandDownChecker struct {
	contract.PreflightChecker
	held     map[string]*beads.NativeDoltStore
	bindings map[string]*beads.NativeDoltStore
}

func newControllerStandDownChecker(preflight contract.PreflightChecker, held, bindings []*beads.NativeDoltStore) controllerStandDownChecker {
	return controllerStandDownChecker{
		PreflightChecker: preflight,
		held:             nativeStoresByScope(held),
		bindings:         nativeStoresByScope(bindings),
	}
}

func nativeStoresByScope(stores []*beads.NativeDoltStore) map[string]*beads.NativeDoltStore {
	byScope := make(map[string]*beads.NativeDoltStore, len(stores))
	for _, store := range stores {
		if scope := beads.NativeDoltStoreScope(store); scope != "" {
			byScope[scope] = store
		}
	}
	return byScope
}

// CheckSchemaCompat runs schema_compat for scope over its native store's own
// handle, and through preflight's reader for a scope with no native store.
func (c controllerStandDownChecker) CheckSchemaCompat(scope string) contract.PreflightCheckResult {
	check := c.PreflightChecker
	if store, ok := c.bindings[scope]; ok {
		check.DatabaseSchemaCursors = nativeStoreSchemaCursorsReader(store, nil)
		check.DeferIdentityToNativeOpen = nil
	} else if store, ok := c.held[scope]; ok {
		check.DatabaseSchemaCursors = nativeStoreSchemaCursorsReader(store, c.DatabaseSchemaCursors)
	}
	return check.CheckSchemaCompat(scope)
}

// nativeStoreSchemaCursorsReader reads a native store's two schema cursors
// over the store's own live handle. A store with no SQL handle is read by
// fallback instead, when there is one. A read that fails reports its error,
// which schema_compat turns into a WARN, or into a deferred PASS for an
// external endpoint: no stand-down, and the scope is read again.
func nativeStoreSchemaCursorsReader(store *beads.NativeDoltStore, fallback func(string) (int, int, bool, error)) func(string) (int, int, bool, error) {
	return func(scope string) (int, int, bool, error) {
		ctx, cancel := context.WithTimeout(context.Background(), schemaCursorReadTimeout)
		defer cancel()
		main, ignored, err := beads.ReadNativeDoltStoreSchemaCursors(ctx, store)
		if fallback != nil && errors.Is(err, beads.ErrNativeStoreNoSQLHandle) {
			return fallback(scope)
		}
		if err != nil {
			return 0, 0, false, err
		}
		return main, ignored, true, nil
	}
}

// bdFingerprinter identifies the bd binary the city resolves, without executing
// it. Which bd that is has two halves. The selection (workspace.env BD_BIN or
// PATH, or an ambient BD_BIN, else the process PATH) is read from the city
// config, which costs up to two config loads, so it is decided once per
// published config (workspace.env can change it); a decision that failed is
// not kept, since a pinned bd may yet be installed. The selection is resolved
// on every tick, as each bd subprocess's environment resolves it: an explicit
// BD_BIN is used as is, and a configured workspace PATH, or else the process
// PATH, is searched (a stat per entry, nothing more when no bd is there). So a
// bd installed in an earlier directory of either PATH is seen on the next
// tick, as is an upgrade in place. Every tick then costs one EvalSymlinks and
// one Stat of the bd it found.
type bdFingerprinter struct {
	cityPath string
	// config returns the config the selection is decided under: the
	// controller's published config. A decision is kept while it returns the
	// same pointer.
	config func() *config.City
	// selectBd is bdSelectionForScope: how the city's configuration selects
	// bd.
	selectBd func(cityPath, scopeRoot string) (bdSelection, error)

	// selection is the selection decided under selectedFor; selected is false
	// before the first decision and after one is dropped.
	selection   bdSelection
	selectedFor *config.City
	selected    bool
}

func (f *bdFingerprinter) fingerprint() (string, error) {
	path, err := f.binary()
	if err != nil {
		return "", err
	}
	fingerprint, err := bdBinaryFingerprintAt(path)
	if err != nil {
		if f.selection.pinned != "" {
			// An explicit bd that no longer stats is decided again, as a bd
			// subprocess decides it: an inherited BD_BIN that stopped
			// resolving is then ignored, and the city runs the bd on PATH.
			f.selected = false
		}
		return "", err
	}
	return fingerprint, nil
}

// binary returns the bd executable the city resolves on this tick.
func (f *bdFingerprinter) binary() (string, error) {
	if cfg := f.config(); !f.selected || cfg != f.selectedFor {
		selection, err := f.selectBd(f.cityPath, f.cityPath)
		if err != nil {
			f.selected = false
			return "", err
		}
		f.selection, f.selectedFor, f.selected = selection, cfg, true
	}
	return f.selection.executable()
}

// bdBinaryFingerprintAt identifies the bd binary at path by its resolved path,
// size and mtime. A `brew upgrade` re-points the symlink at a new keg, which
// changes all three. (bdBinaryFingerprint is the bd version range guard's
// fingerprint type.)
func bdBinaryFingerprintAt(path string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s|%d|%d", path, info.Size(), info.ModTime().UnixNano()), nil
}

// nativeDoltStoreBehind returns the native store under gc's wrappers (the
// controller's bead policy and caching, the one-shot routes' bead.* emitter),
// or nil when the store is not native.
func nativeDoltStoreBehind(store beads.Store) *beads.NativeDoltStore {
	for depth := 0; depth < 8 && store != nil; depth++ {
		if native, ok := store.(*beads.NativeDoltStore); ok {
			return native
		}
		if base, _, ok := unwrapBeadPolicyStore(store); ok {
			store = base
			continue
		}
		if cached, ok := store.(*beads.CachingStore); ok {
			store = cached.Backing()
			continue
		}
		if emitting, ok := store.(*emittingClassStore); ok {
			store = emitting.Store
			continue
		}
		return nil
	}
	return nil
}

// nativeBindingEngines lists the native engines of the city's storage binding:
// the store its relocated classes (sessions, graph work, mail, orders, nudges)
// are served from. storageRoutes is written once at construction, so this
// reads it without the lock.
func (cs *controllerState) nativeBindingEngines() []*beads.NativeDoltStore {
	return nativeBindingEnginesOf(cs.storageRoutes)
}

// nativeBindingEnginesOf lists the native engines behind routes, once each.
// Engines that are not native are not listed.
func nativeBindingEnginesOf(routes *storageRoutes) []*beads.NativeDoltStore {
	var out []*beads.NativeDoltStore
	for _, store := range routes.distinctEngines() {
		if native := nativeDoltStoreBehind(store); native != nil {
			out = append(out, native)
		}
	}
	return out
}

// heldNativeStores lists the native stores the controller currently serves:
// the city store and every rig store.
func (cs *controllerState) heldNativeStores() []*beads.NativeDoltStore {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	var out []*beads.NativeDoltStore
	if native := nativeDoltStoreBehind(cs.cityBeadStore); native != nil {
		out = append(out, native)
	}
	names := make([]string, 0, len(cs.beadStores))
	for name := range cs.beadStores {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if native := nativeDoltStoreBehind(cs.beadStores[name]); native != nil {
			out = append(out, native)
		}
	}
	return out
}

// reopenStoresAfterNativeStandDown re-selects every controller store through
// the factory, by the same path a config reload takes, under the current
// published config. The factory sees the stood-down scopes' latches and picks
// the bd CLI; a failed city reopen keeps the prior (fenced) store, and the next
// tick retries.
func (cs *controllerState) reopenStoresAfterNativeStandDown() {
	cs.publishMu.Lock()
	defer cs.publishMu.Unlock()
	cs.mu.RLock()
	cfg, sp := cs.cfg, cs.sp
	cs.mu.RUnlock()
	if cfg == nil {
		return
	}
	cs.update(cfg, sp)
}
