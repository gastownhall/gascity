package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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

	lastFingerprint string
	// announced is the stand-downs this monitor logged and emitted, by scope.
	announced map[string]beads.NativeStandDown
	markerGen uint64
	// markerChecked records that a marker left by an earlier controller
	// process was cleared; a new process re-evaluates native eligibility from
	// scratch, so that marker no longer describes anything.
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
		fingerprint: func() (string, error) { return bdBinaryFingerprint(cityPath) },
		checker: func() nativeStandDownChecker {
			return newBeadsPreflightChecker(cityPath, "bd")
		},
		held:     cs.heldNativeStores,
		reopen:   cs.reopenStoresAfterNativeStandDown,
		recorder: recorder,
		logf:     logf,
	}
}

// tick runs one stand-down pass. It is cheap when nothing is native: no stat,
// no exec, no query.
func (m *nativeStandDownMonitor) tick() {
	if m == nil {
		return
	}
	held := m.held()
	live := liveNativeScopes(held)
	if len(live) > 0 {
		var checker nativeStandDownChecker
		check := func() nativeStandDownChecker {
			if checker == nil {
				checker = m.checker()
			}
			return checker
		}
		if fp, err := m.fingerprint(); err == nil && fp != m.lastFingerprint {
			m.lastFingerprint = fp
			if result := check().CheckBDSeries(); result.State == contract.PreflightCheckFail {
				for _, scope := range live {
					beads.StandDownNativeScope(scope, string(result.ID), result.Summary)
				}
			}
		}
		for _, scope := range live {
			if _, latched := beads.NativeStandDownFor(scope); latched {
				continue
			}
			if result := check().CheckSchemaCompat(scope); result.State == contract.PreflightCheckFail {
				beads.StandDownNativeScope(scope, string(result.ID), result.Summary)
			}
		}
	}
	if fenced := fencedNativeScopes(held); len(fenced) > 0 {
		m.announce(fenced)
		m.reopen()
	}
	m.syncMarker()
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
		message := fmt.Sprintf("beads: native store for %s stood down to the bd CLI (%s: %s). Lost until gc restarts: %s. "+
			"Follow the bd upgrade guidance (gc stop before bd migrate schema), then restart the city.",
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
		if marker, exists, _ := beads.ReadNativeStandDownMarker(m.cityPath); exists && marker.PID != os.Getpid() {
			if err := beads.WriteNativeStandDownMarker(m.cityPath, 0, nil); err != nil && m.logf != nil {
				m.logf("beads: clear stale native stand-down marker: %v\n", err)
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

// bdBinaryFingerprint identifies the bd binary the city resolves by its
// resolved path, size and mtime, without executing it. A `brew upgrade`
// re-points the symlink at a new keg, which changes all three.
func bdBinaryFingerprint(cityPath string) (string, error) {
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
