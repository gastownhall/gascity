package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/events"
)

// Native stand-down (gc v1.5.2 bridge, WI-5).
//
// The controller holds native beads handles on direct scopes for its whole
// lifetime, and both the WI-2 gate and the library's own forward-drift guard
// run only at open. Each controller tick this monitor re-runs the same WI-2
// checks against the scopes the controller still serves natively:
//
//   - bd_series, only when the bd binary's identity changed (a stat of the
//     resolved bd path; no exec otherwise), so a `brew upgrade` to bd 1.4 while
//     the city runs is seen within one tick;
//   - schema_compat, per native scope, so a store migrated ahead of the linked
//     library (`bd migrate schema`) is seen within one tick. It reads two
//     cursor rows over the pooled handle the preflight already uses.
//
// On a FAIL the scope is latched and its native handles fenced first (no write
// after detection; in-flight operations finish), then the controller reopens
// its stores through the factory by the config-reload path, which selects the
// bd CLI. A store that detected the skew itself (a reconnect refused with
// SchemaSkewError) is reopened the same way. Each stand-down is logged and
// emitted once, and recorded in a runtime marker `gc doctor` reads. The
// residual window is one tick: "gc stop before migrating" stays the procedure.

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
)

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
	// checker builds the WI-2 checker; called at most once per tick, and only
	// when there is something to check.
	checker func() nativeStandDownChecker
	// held lists the native stores the controller currently serves.
	held func() []*beads.NativeDoltStore
	// reopen re-selects every controller store through the factory.
	reopen   func()
	recorder events.Recorder
	logf     func(format string, args ...any)
	now      func() time.Time

	// lastFingerprint is the bd identity whose series check gave a definite
	// PASS or FAIL. A WARN (bd version failed, e.g. mid-upgrade) leaves it
	// unset so the next tick checks again.
	lastFingerprint string
	reopenFailures  int
	nextReopenAt    time.Time
	// unreadable holds external endpoints whose cursors gc could not read
	// (the deferred schema_compat PASS: their root/plaintext login fails).
	// They are not re-read every tick; the library's open-time drift check is
	// their gate. A readable external endpoint keeps being checked.
	unreadable map[string]bool
	// announced is the stand-downs this monitor logged and emitted, by scope.
	announced map[string]beads.NativeStandDown
	markerGen uint64
	// markerChecked records that a marker left before this monitor started was
	// reconciled: one from another process is cleared (a new process
	// re-evaluates native eligibility from scratch); one from this process (a
	// supervisor restarted the city) is adopted for every scope whose
	// process-wide latch is still set.
	markerChecked bool
}

func newControllerNativeStandDownMonitor(cs *controllerState, logf func(format string, args ...any)) *nativeStandDownMonitor {
	cityPath := cs.cityPath
	var recorder events.Recorder
	if cs.eventProv != nil {
		recorder = cs.eventProv
	}
	return &nativeStandDownMonitor{
		cityPath:    cityPath,
		fingerprint: func() (string, error) { return bdBinaryFingerprintForCity(cityPath) },
		checker: func() nativeStandDownChecker {
			return newBeadsPreflightChecker(cityPath, "bd")
		},
		held:     cs.heldNativeStores,
		reopen:   cs.reopenStoresAfterNativeStandDown,
		recorder: recorder,
		logf:     logf,
		now:      time.Now,
	}
}

// tick runs one stand-down pass. It is cheap when nothing is native: no stat,
// no exec, no query.
func (m *nativeStandDownMonitor) tick() {
	if m == nil {
		return
	}
	held := m.held()
	if live := liveNativeScopes(held); len(live) > 0 {
		m.check(live)
	}
	if fenced := fencedNativeScopes(held); len(fenced) > 0 {
		m.announce(fenced)
		m.reopenWithBackoff()
	} else {
		m.reopenFailures, m.nextReopenAt = 0, time.Time{}
	}
	m.syncMarker()
}

// check re-runs the WI-2 checks against the scopes still served natively and
// latches (fences) every scope that fails one.
func (m *nativeStandDownMonitor) check(live []string) {
	checker := m.checker()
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
	var scopes []string
	for _, scope := range live {
		if _, latched := beads.NativeStandDownFor(scope); latched {
			continue
		}
		if m.unreadable[scope] {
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
			if m.unreadable == nil {
				m.unreadable = map[string]bool{}
			}
			m.unreadable[scopes[i]] = true
			continue
		}
		if result.State == contract.PreflightCheckFail {
			beads.StandDownNativeScope(scopes[i], string(result.ID), result.Summary)
		}
	}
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
	if len(fencedNativeScopes(m.held())) == 0 {
		m.reopenFailures, m.nextReopenAt = 0, time.Time{}
		return
	}
	m.reopenFailures++
	wait := nativeStandDownReopenBackoffFloor
	for i := 1; i < m.reopenFailures && wait < nativeStandDownReopenBackoffCeiling; i++ {
		wait *= 2
	}
	if wait > nativeStandDownReopenBackoffCeiling {
		wait = nativeStandDownReopenBackoffCeiling
	}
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

// announce logs and emits each newly stood-down scope once.
func (m *nativeStandDownMonitor) announce(scopes []string) {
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
		message := fmt.Sprintf("beads: native store for %s stood down to the bd CLI (%s: %s). Lost while it stays on the bd CLI: %s. "+
			"Follow the bd upgrade guidance (gc stop before bd migrate schema). The scope returns to native only when bd_series and schema_compat both pass again at a store reopen (gc stop && gc start), or after the supervisor restarts.",
			scope, record.Gate, record.Reason, nativeStandDownLostCapabilities)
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

// syncMarker rewrites the doctor marker whenever this city's set of stood-down
// scopes changes, dropping scopes whose latch the factory cleared.
func (m *nativeStandDownMonitor) syncMarker() {
	if !m.markerChecked {
		m.markerChecked = true
		if marker, exists, _ := beads.ReadNativeStandDownMarker(m.cityPath); exists {
			if marker.PID != os.Getpid() {
				if err := beads.WriteNativeStandDownMarker(m.cityPath, 0, nil); err != nil && m.logf != nil {
					m.logf("beads: clear stale native stand-down marker: %v\n", err)
				}
			} else {
				if m.announced == nil {
					m.announced = map[string]beads.NativeStandDown{}
				}
				for _, sd := range marker.StandDowns {
					if record, ok := beads.NativeStandDownFor(sd.Scope); ok {
						m.announced[record.Scope] = record
					}
				}
			}
		}
	}
	gen := beads.NativeStandDownGeneration()
	if gen == m.markerGen {
		return
	}
	m.markerGen = gen
	current := make([]beads.NativeStandDown, 0, len(m.announced))
	for scope := range m.announced {
		record, ok := beads.NativeStandDownFor(scope)
		if !ok {
			delete(m.announced, scope)
			continue
		}
		current = append(current, record)
	}
	sort.Slice(current, func(i, j int) bool { return current[i].Scope < current[j].Scope })
	if len(current) == 0 {
		if _, exists, _ := beads.ReadNativeStandDownMarker(m.cityPath); !exists {
			return
		}
	}
	if err := beads.WriteNativeStandDownMarker(m.cityPath, os.Getpid(), current); err != nil && m.logf != nil {
		m.logf("beads: native stand-down marker: %v\n", err)
	}
}

// liveNativeScopes is the distinct scopes of held stores that are not fenced.
func liveNativeScopes(held []*beads.NativeDoltStore) []string {
	return nativeScopes(held, false)
}

// fencedNativeScopes is the distinct scopes of held stores that are fenced.
func fencedNativeScopes(held []*beads.NativeDoltStore) []string {
	return nativeScopes(held, true)
}

func nativeScopes(held []*beads.NativeDoltStore, fenced bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, store := range held {
		scope := beads.NativeDoltStoreScope(store)
		if scope == "" || seen[scope] || beads.NativeDoltStoreStoodDown(store) != fenced {
			continue
		}
		seen[scope] = true
		out = append(out, scope)
	}
	sort.Strings(out)
	return out
}

// bdBinaryFingerprintForCity identifies the bd binary the city resolves by its
// resolved path, size and mtime, without executing it. A `brew upgrade`
// re-points the symlink at a new keg, which changes all three.
func bdBinaryFingerprintForCity(cityPath string) (string, error) {
	path, err := resolveBdBinaryForScope(cityPath, cityPath)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s|%d|%d", path, info.Size(), info.ModTime().UnixNano()), nil
}

// nativeDoltStoreBehind returns the native store under the controller's
// wrappers (bead policy, caching), or nil when the store is not native.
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
		return nil
	}
	return nil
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
