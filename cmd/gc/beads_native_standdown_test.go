package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker"
)

// WI-5 (gc v1.5.2 bridge): the controller re-runs the WI-2 checks against its
// live native handles and stands them down to the bd CLI when bd changes
// release series or the store's schema moves ahead of the linked library.

// fakeStandDownChecker scripts the WI-2 decisions and counts how often the
// monitor asks for them (bd_series is an exec of `bd version`).
type fakeStandDownChecker struct {
	mu            sync.Mutex
	series        contract.PreflightCheckState
	schema        map[string]contract.PreflightCheckState
	deferred      map[string]bool
	schemaBarrier chan struct{}
	barrierOnce   sync.Once
	seriesCalls   int
	schemaCalls   int
	schemaSeen    []string
	inFlight      int
	maxInFlight   int
}

func (f *fakeStandDownChecker) CheckBDSeries() contract.PreflightCheckResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seriesCalls++
	state := f.series
	if state == "" {
		state = contract.PreflightCheckPass
	}
	return contract.PreflightCheckResult{ID: contract.PreflightCheckBDSeries, State: state, Summary: "bd 1.4.x is a newer release series than this gc's linked beads library v1.3.2; gc uses the bd CLI for this scope"}
}

func (f *fakeStandDownChecker) CheckSchemaCompat(scope string) contract.PreflightCheckResult {
	f.mu.Lock()
	f.inFlight++
	if f.inFlight > f.maxInFlight {
		f.maxInFlight = f.inFlight
	}
	barrier := f.schemaBarrier
	if barrier != nil && f.inFlight >= 2 {
		f.barrierOnce.Do(func() { close(barrier) })
	}
	f.mu.Unlock()
	if barrier != nil {
		// Hold each read until two run at once (proving concurrency), or give
		// up after a bound so a serial monitor fails the test, not hangs it.
		select {
		case <-barrier:
		case <-time.After(2 * time.Second):
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inFlight--
	f.schemaCalls++
	f.schemaSeen = append(f.schemaSeen, filepath.Clean(scope))
	if f.deferred[filepath.Clean(scope)] {
		return contract.PreflightCheckResult{ID: contract.PreflightCheckSchemaCompat, State: contract.PreflightCheckPass, Summary: "database schema deferred to native-open verification (external endpoint)"}
	}
	state := f.schema[filepath.Clean(scope)]
	if state == "" {
		state = contract.PreflightCheckPass
	}
	return contract.PreflightCheckResult{ID: contract.PreflightCheckSchemaCompat, State: state, Summary: "database main-lane schema is v74, ahead of the linked beads library's v66 (schema skew); gc uses the bd CLI"}
}

func (f *fakeStandDownChecker) set(series contract.PreflightCheckState) {
	f.mu.Lock()
	f.series = series
	f.mu.Unlock()
}

// unreachableStorage is a native storage handle that must never be reached:
// any method call panics through the nil embedded interface, failing the test.
type unreachableStorage struct{ beads.NativeStorage }

// Close lets a fenced store be released normally.
func (unreachableStorage) Close() error { return nil }

type standDownHarness struct {
	city     string
	held     []*beads.NativeDoltStore
	bindings []*beads.NativeDoltStore
	all      []*beads.NativeDoltStore
	fp       string
	checker  *fakeStandDownChecker
	reopens  int
	onReopen func()
	logs     []string
	recorder *events.Fake
	monitor  *nativeStandDownMonitor
	now      time.Time
}

func newStandDownHarness(t *testing.T, scopes ...string) *standDownHarness {
	t.Helper()
	h := &standDownHarness{
		city:     t.TempDir(),
		fp:       "bd@1.3.4",
		checker:  &fakeStandDownChecker{schema: map[string]contract.PreflightCheckState{}},
		recorder: events.NewFake(),
	}
	for _, scope := range scopes {
		store := beads.NewNativeDoltStoreForScopeForTest(scope, unreachableStorage{})
		t.Cleanup(func() { _ = store.CloseStore() })
		h.held = append(h.held, store)
	}
	h.all = append(h.all, h.held...)
	h.monitor = &nativeStandDownMonitor{
		cityPath:    h.city,
		fingerprint: func() (string, error) { return h.fp, nil },
		checker:     func(_, _ []*beads.NativeDoltStore) nativeStandDownChecker { return h.checker },
		held:        func() []*beads.NativeDoltStore { return h.held },
		bindings:    func() []*beads.NativeDoltStore { return h.bindings },
		reopen: func() {
			h.reopens++
			if h.onReopen != nil {
				h.onReopen()
			}
		},
		recorder:     h.recorder,
		logf:         func(format string, args ...any) { h.logs = append(h.logs, fmt.Sprintf(format, args...)) },
		now:          func() time.Time { return h.now },
		writesMarker: true,
	}
	h.now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	return h
}

// errTestBindingRefusal stands in for a binding provider's unsupported-schema
// error.
var errTestBindingRefusal = errors.New("test binding: schema not supported by the linked beads library")

// testBindingRefusal is the stand-down refusal a binding provider passes at
// open.
var testBindingRefusal = beads.WithNativeStandDownRefusal(func(record beads.NativeStandDown) error {
	return fmt.Errorf("%w (%s check); move the binding to the bd provider", errTestBindingRefusal, record.Gate)
})

// addBinding gives the harness a native storage-binding engine for scope.
func (h *standDownHarness) addBinding(t *testing.T, scope string) *beads.NativeDoltStore {
	t.Helper()
	store := beads.NewNativeDoltStoreForScopeForTest(scope, unreachableStorage{}, testBindingRefusal)
	t.Cleanup(func() { _ = store.CloseStore() })
	h.bindings = append(h.bindings, store)
	h.all = append(h.all, store)
	return store
}

func (h *standDownHarness) standDownEvents() []events.Event {
	var out []events.Event
	for _, e := range h.recorder.Events {
		if e.Type == events.BeadsStoreNativeStoodDown {
			out = append(out, e)
		}
	}
	return out
}

func TestNativeStandDownMonitorBDSeriesChangeStandsDownOnce(t *testing.T) {
	root := t.TempDir()
	city, rig := filepath.Join(root, "city"), filepath.Join(root, "rig")
	h := newStandDownHarness(t, city, rig)
	// After the reopen the controller no longer holds native handles.
	h.onReopen = func() { h.held = nil }

	h.monitor.tick()
	if h.checker.seriesCalls != 1 {
		t.Fatalf("first tick bd_series checks = %d, want 1 (baseline)", h.checker.seriesCalls)
	}
	h.monitor.tick()
	if h.checker.seriesCalls != 1 {
		t.Fatalf("bd_series re-ran with an unchanged bd fingerprint (%d calls); it must stat only", h.checker.seriesCalls)
	}
	if h.reopens != 0 {
		t.Fatalf("reopens = %d before bd changed", h.reopens)
	}

	// brew upgrade: bd on PATH is now 1.4.
	h.fp = "bd@1.4.0"
	h.checker.set(contract.PreflightCheckFail)
	h.monitor.tick()

	if h.checker.seriesCalls != 2 {
		t.Fatalf("bd_series checks after the bd change = %d, want 2", h.checker.seriesCalls)
	}
	for _, store := range h.all {
		if !beads.NativeDoltStoreStoodDown(store) {
			t.Fatalf("native store for %s was not fenced", beads.NativeDoltStoreScope(store))
		}
		if _, err := store.Create(beads.Bead{Title: "x", Type: "task"}); !errors.Is(err, beads.ErrNativeStoodDown) {
			t.Fatalf("Create through the stood-down handle = %v, want ErrNativeStoodDown", err)
		}
	}
	if h.reopens != 1 {
		t.Fatalf("reopens = %d, want 1", h.reopens)
	}
	got := h.standDownEvents()
	if len(got) != 2 {
		t.Fatalf("stood-down events = %d, want one per scope (2)", len(got))
	}
	for _, e := range got {
		if !strings.Contains(e.Message, "bd_series") {
			t.Fatalf("event message %q does not name the bd_series gate", e.Message)
		}
	}
	marker, ok, err := beads.ReadNativeStandDownMarker(h.city)
	if err != nil || !ok || len(marker.StandDowns) != 2 || marker.PID != os.Getpid() {
		t.Fatalf("marker = %+v ok=%v err=%v; want both scopes recorded for this pid", marker, ok, err)
	}

	logCount := len(h.logs)
	h.monitor.tick()
	h.monitor.tick()
	if h.reopens != 1 || len(h.standDownEvents()) != 2 || len(h.logs) != logCount {
		t.Fatalf("after stand-down: reopens=%d events=%d logs=%d->%d; want no repeat", h.reopens, len(h.standDownEvents()), logCount, len(h.logs))
	}
}

func TestNativeStandDownMonitorSameSeriesBDChangeReopensNothing(t *testing.T) {
	h := newStandDownHarness(t, filepath.Join(t.TempDir(), "city"))
	h.monitor.tick()
	h.fp = "bd@1.3.5" // a patch upgrade inside the linked series
	h.monitor.tick()
	if h.checker.seriesCalls != 2 {
		t.Fatalf("bd_series checks = %d, want a re-check on the fingerprint change", h.checker.seriesCalls)
	}
	if h.reopens != 0 || beads.NativeDoltStoreStoodDown(h.held[0]) || len(h.standDownEvents()) != 0 {
		t.Fatalf("same-series bd change stood down: reopens=%d fenced=%v events=%d", h.reopens, beads.NativeDoltStoreStoodDown(h.held[0]), len(h.standDownEvents()))
	}
	if _, ok, _ := beads.ReadNativeStandDownMarker(h.city); ok {
		t.Fatal("marker written without a stand-down")
	}
}

// The store moved ahead of the linked library mid-run (someone ran bd migrate
// schema). The handle is fenced BEFORE the reopen starts, so nothing writes
// through it while the factory selects the bd CLI.
func TestNativeStandDownMonitorSchemaAheadFencesBeforeReopen(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "city")
	h := newStandDownHarness(t, scope)
	h.monitor.tick()
	h.checker.schema[filepath.Clean(scope)] = contract.PreflightCheckFail
	store := h.held[0]
	h.onReopen = func() {
		if !beads.NativeDoltStoreStoodDown(store) {
			t.Fatal("reopen started while the native handle could still take writes")
		}
		_, err := store.Create(beads.Bead{Title: "x", Type: "task"})
		if !errors.Is(err, beads.ErrNativeSchemaSkew) {
			t.Fatalf("Create during reopen = %v, want ErrNativeSchemaSkew", err)
		}
		h.held = nil
	}
	h.monitor.tick()
	if h.reopens != 1 {
		t.Fatalf("reopens = %d, want 1", h.reopens)
	}
	rec, ok := beads.NativeStandDownFor(scope)
	if !ok || rec.Gate != string(contract.PreflightCheckSchemaCompat) {
		t.Fatalf("latch = %+v %v, want schema_compat", rec, ok)
	}
	if len(h.standDownEvents()) != 1 {
		t.Fatalf("events = %d, want 1", len(h.standDownEvents()))
	}
	if h.checker.seriesCalls != 1 {
		t.Fatalf("bd_series checks = %d; schema detection must not exec bd", h.checker.seriesCalls)
	}
}

// The store itself detected the skew (a reconnect got SchemaSkewError) and
// fenced the scope; the next tick reopens and announces it once.
func TestNativeStandDownMonitorReopensAfterStoreDetectedSkew(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "city")
	h := newStandDownHarness(t, scope)
	h.monitor.tick()
	beads.StandDownNativeScope(scope, beads.BeadsGateSchemaSkew, "schema skew: database v74 > binary v66")
	h.onReopen = func() { h.held = nil }
	h.monitor.tick()
	h.monitor.tick()
	if h.reopens != 1 || len(h.standDownEvents()) != 1 {
		t.Fatalf("reopens=%d events=%d, want 1/1", h.reopens, len(h.standDownEvents()))
	}
}

// A reopen that fails keeps the prior (fenced) store. It is retried with a
// backoff, not by a full store reload on every tick, and the stand-down is
// announced once.
func TestNativeStandDownMonitorBacksOffAFailedReopen(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "city")
	h := newStandDownHarness(t, scope)
	h.fp = "bd@1.4.0"
	h.checker.set(contract.PreflightCheckFail)
	h.monitor.tick()
	if h.reopens != 1 {
		t.Fatalf("reopens = %d, want 1", h.reopens)
	}
	for i := 0; i < 5; i++ {
		h.now = h.now.Add(time.Second)
		h.monitor.tick()
	}
	if h.reopens != 1 {
		t.Fatalf("reopens = %d within the backoff, want no full reload every tick", h.reopens)
	}
	h.now = h.now.Add(nativeStandDownReopenBackoffFloor)
	h.monitor.tick()
	if h.reopens != 2 {
		t.Fatalf("reopens = %d after the backoff, want a retry", h.reopens)
	}
	h.now = h.now.Add(nativeStandDownReopenBackoffFloor)
	h.monitor.tick()
	if h.reopens != 2 {
		t.Fatalf("reopens = %d; the backoff must grow after a second failure", h.reopens)
	}
	h.now = h.now.Add(nativeStandDownReopenBackoffCeiling)
	h.monitor.tick()
	if h.reopens != 3 {
		t.Fatalf("reopens = %d, want a retry once the grown backoff passed", h.reopens)
	}
	if len(h.standDownEvents()) != 1 {
		t.Fatalf("events = %d, want 1", len(h.standDownEvents()))
	}
}

// A bd_series WARN at a fingerprint change (bd version failed transiently,
// e.g. mid brew upgrade) must not record the fingerprint: the next tick
// re-checks and sees bd 1.4. (Final review B probe, inverted.)
func TestNativeStandDownMonitorRetriesATransientSeriesWarn(t *testing.T) {
	h := newStandDownHarness(t, filepath.Join(t.TempDir(), "city"))
	h.onReopen = func() { h.held = nil }
	h.monitor.tick()
	h.fp = "bd@1.4.0"
	h.checker.set(contract.PreflightCheckWarn)
	h.monitor.tick()
	h.checker.set(contract.PreflightCheckFail)
	h.monitor.tick()
	if !beads.NativeDoltStoreStoodDown(h.all[0]) || h.reopens != 1 {
		t.Fatalf("series calls=%d fenced=%v reopens=%d; a WARN must be re-checked on the next tick", h.checker.seriesCalls, beads.NativeDoltStoreStoodDown(h.all[0]), h.reopens)
	}
}

// externalReads counts the schema reads of scope a fake checker answered.
func externalReads(checker *fakeStandDownChecker, scope string) int {
	checker.mu.Lock()
	defer checker.mu.Unlock()
	reads := 0
	for _, seen := range checker.schemaSeen {
		if seen == filepath.Clean(scope) {
			reads++
		}
	}
	return reads
}

// An external endpoint whose cursors gc cannot read (the deferred
// schema_compat PASS: its root login fails) is not dropped from the check. A
// deferred read is retried on the next tick and, while it keeps deferring, on
// a growing backoff, so an endpoint gc can never read costs one failed login
// per backoff, not one per tick. A readable scope is read every tick.
func TestNativeStandDownMonitorBacksOffUnreadableExternalEndpoints(t *testing.T) {
	root := t.TempDir()
	local, external := filepath.Join(root, "local"), filepath.Join(root, "external")
	h := newStandDownHarness(t, local, external)
	h.checker.deferred = map[string]bool{filepath.Clean(external): true}
	tickAt := func(offset time.Duration) {
		h.now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC).Add(offset)
		h.monitor.tick()
	}
	tickAt(0)
	tickAt(time.Second) // the first deferral is re-read on the next tick
	if got := externalReads(h.checker, external); got != 2 {
		t.Fatalf("external reads after two ticks = %d, want 2 (one deferral is re-read on the next tick)", got)
	}
	for offset := 2 * time.Second; offset < time.Second+nativeStandDownDeferredReadFloor; offset += time.Second {
		tickAt(offset)
	}
	if got := externalReads(h.checker, external); got != 2 {
		t.Fatalf("external reads inside the backoff = %d, want 2 (consecutive deferrals back off)", got)
	}
	tickAt(time.Second + nativeStandDownDeferredReadFloor)
	if got := externalReads(h.checker, external); got != 3 {
		t.Fatalf("external reads once the backoff passed = %d, want 3", got)
	}
	tickAt(2*time.Second + nativeStandDownDeferredReadFloor)
	if got := externalReads(h.checker, external); got != 3 {
		t.Fatalf("external reads right after the third deferral = %d, want 3 (the backoff grows)", got)
	}
	if got := externalReads(h.checker, local); got != 33 {
		t.Fatalf("local reads = %d, want one per tick (33)", got)
	}
}

// A transient failure to read a readable external endpoint (a Dolt restart,
// a read timeout) must not take it off the check: the next tick reads it
// again and stands a migrated store down.
func TestNativeStandDownMonitorRereadsAnExternalEndpointAfterADeferral(t *testing.T) {
	external := filepath.Join(t.TempDir(), "external")
	h := newStandDownHarness(t, external)
	h.onReopen = func() { h.held = nil }
	h.checker.deferred = map[string]bool{filepath.Clean(external): true}
	h.monitor.tick()
	if beads.NativeDoltStoreStoodDown(h.all[0]) {
		t.Fatal("a deferred read stood the scope down")
	}
	// Someone ran bd migrate schema; the endpoint answers again, at v74.
	h.checker.mu.Lock()
	h.checker.deferred = nil
	h.checker.schema[filepath.Clean(external)] = contract.PreflightCheckFail
	h.checker.mu.Unlock()
	h.now = h.now.Add(time.Second)
	h.monitor.tick()
	if !beads.NativeDoltStoreStoodDown(h.all[0]) || h.reopens != 1 {
		t.Fatalf("fenced=%v reopens=%d after the endpoint read v74; want the scope stood down on the tick after the deferral", beads.NativeDoltStoreStoodDown(h.all[0]), h.reopens)
	}
	if rec, ok := beads.NativeStandDownFor(external); !ok || rec.Gate != string(contract.PreflightCheckSchemaCompat) {
		t.Fatalf("latch = %+v %v, want schema_compat", rec, ok)
	}
}

// A read that is not deferred ends the backoff: the next deferral starts over
// with a re-read on the following tick.
func TestNativeStandDownMonitorResetsTheDeferralBackoffOnARead(t *testing.T) {
	external := filepath.Join(t.TempDir(), "external")
	h := newStandDownHarness(t, external)
	setDeferred := func(deferred bool) {
		h.checker.mu.Lock()
		defer h.checker.mu.Unlock()
		h.checker.deferred = map[string]bool{filepath.Clean(external): deferred}
	}
	setDeferred(true)
	h.monitor.tick()
	h.now = h.now.Add(time.Second)
	h.monitor.tick() // second consecutive deferral: backs off
	h.now = h.now.Add(nativeStandDownDeferredReadFloor)
	setDeferred(false)
	h.monitor.tick() // read succeeds
	setDeferred(true)
	h.now = h.now.Add(time.Second)
	h.monitor.tick() // a new first deferral
	h.now = h.now.Add(time.Second)
	h.monitor.tick() // re-read on the next tick, not after the old backoff
	if got := externalReads(h.checker, external); got != 5 {
		t.Fatalf("external reads = %d, want 5: a successful read resets the deferral backoff", got)
	}
}

// Scopes are read concurrently, with a bound, so a city with many rigs does
// not pay one serial round trip chain per scope per tick.
func TestNativeStandDownMonitorReadsScopesConcurrentlyWithABound(t *testing.T) {
	root := t.TempDir()
	var scopes []string
	for i := 0; i < 3*nativeStandDownSchemaConcurrency; i++ {
		scopes = append(scopes, filepath.Join(root, fmt.Sprintf("rig%02d", i)))
	}
	h := newStandDownHarness(t, scopes...)
	h.checker.schemaBarrier = make(chan struct{})
	h.monitor.tick()
	if h.checker.schemaCalls != len(scopes) {
		t.Fatalf("schema checks = %d, want %d", h.checker.schemaCalls, len(scopes))
	}
	if h.checker.maxInFlight < 2 || h.checker.maxInFlight > nativeStandDownSchemaConcurrency {
		t.Fatalf("max concurrent schema reads = %d, want 2..%d", h.checker.maxInFlight, nativeStandDownSchemaConcurrency)
	}
}

// A replaced monitor (a supervisor restarting the city in the same process)
// keeps the doctor marker for scopes whose process latch is still set, so
// doctor does not go quiet while the scope is still off native.
func TestNativeStandDownMonitorReplacementKeepsMarkerForLiveLatches(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "city")
	h := newStandDownHarness(t, scope)
	h.fp = "bd@1.4.0"
	h.checker.set(contract.PreflightCheckFail)
	h.onReopen = func() { h.held = nil }
	h.monitor.tick()
	if _, ok, _ := beads.ReadNativeStandDownMarker(h.city); !ok {
		t.Fatal("no marker after the stand-down")
	}
	next := *h.monitor
	next.announced, next.markerGen, next.markerSynced, next.markerChecked, next.lastFingerprint = nil, 0, false, false, ""
	next.held = func() []*beads.NativeDoltStore { return nil }
	next.tick()
	marker, ok, err := beads.ReadNativeStandDownMarker(h.city)
	if err != nil || !ok || len(marker.StandDowns) != 1 || marker.StandDowns[0].Scope != filepath.Clean(scope) {
		t.Fatalf("marker after monitor replacement = %+v ok=%v err=%v; want the still-latched scope", marker, ok, err)
	}
}

// A new controller process that happens to get the pid a stale marker names
// starts with no latches. Its first tick rewrites the marker from its own
// state, whatever the process-wide latch generation happens to be, so doctor
// does not keep reporting a stand-down nobody holds.
func TestNativeStandDownMonitorReconcilesALeftoverMarkerOnItsFirstTick(t *testing.T) {
	h := newStandDownHarness(t)
	if err := beads.WriteNativeStandDownMarker(h.city, os.Getpid(), []beads.NativeStandDown{{
		Scope: filepath.Join(h.city, "never-latched"), Gate: "bd_series", Reason: "a previous process", At: time.Now().UTC(),
	}}, nil); err != nil {
		t.Fatal(err)
	}
	// The process-wide generation may equal the monitor's zero value, as it
	// does in a fresh process; the first sync must not depend on it.
	h.monitor.markerGen = beads.NativeStandDownGeneration()
	h.monitor.tick()
	if _, ok, err := beads.ReadNativeStandDownMarker(h.city); ok || err != nil {
		t.Fatalf("leftover marker still present after the first tick (err=%v); doctor would keep warning", err)
	}
}

// A marker write that fails (an unwritable runtime directory) is retried on
// the next tick, even though no latch changed in between, so doctor does not
// report OK while a scope is stood down.
func TestNativeStandDownMonitorRetriesAFailedMarkerWrite(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "city")
	h := newStandDownHarness(t, scope)
	h.onReopen = func() { h.held = nil }
	h.monitor.tick()
	// A file where the runtime directory belongs makes every marker write fail.
	if err := os.MkdirAll(filepath.Join(h.city, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(h.city, ".gc", "runtime")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.fp = "bd@1.4.0"
	h.checker.set(contract.PreflightCheckFail)
	h.monitor.tick()
	if _, ok, _ := beads.ReadNativeStandDownMarker(h.city); ok {
		t.Fatal("the fixture did not make the marker write fail")
	}
	if !strings.Contains(strings.Join(h.logs, "\n"), "native stand-down marker") {
		t.Fatalf("logs = %q, want the failed marker write reported", h.logs)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	h.monitor.tick()
	marker, ok, err := beads.ReadNativeStandDownMarker(h.city)
	if err != nil || !ok || len(marker.StandDowns) != 1 || marker.StandDowns[0].Scope != filepath.Clean(scope) {
		t.Fatalf("marker after the runtime directory recovered = %+v ok=%v err=%v; want the stood-down scope", marker, ok, err)
	}
}

// A storage binding's native engine is checked like the controller's own
// stores. It has no bd CLI fallback, so a bd release-series change fences it
// with the provider's refusal and announces it once, and it is never handed to
// the reopen (which could only bring back a fenced engine, every backoff).
func TestNativeStandDownMonitorFencesABindingEngineWithoutReopening(t *testing.T) {
	root := t.TempDir()
	h := newStandDownHarness(t)
	binding := h.addBinding(t, filepath.Join(root, "binding"))
	h.monitor.tick()
	if h.checker.seriesCalls != 1 {
		t.Fatalf("bd_series checks = %d, want the baseline for a binding-only city", h.checker.seriesCalls)
	}

	h.fp = "bd@1.4.0"
	h.checker.set(contract.PreflightCheckFail)
	h.monitor.tick()
	if !beads.NativeDoltStoreStoodDown(binding) {
		t.Fatal("the binding engine kept serving natively after bd moved to a newer release series")
	}
	_, err := binding.Create(beads.Bead{Title: "x", Type: "task"})
	if !errors.Is(err, errTestBindingRefusal) || !errors.Is(err, beads.ErrNativeStoodDown) {
		t.Fatalf("Create through the binding engine = %v, want the provider's refusal", err)
	}
	for i := 0; i < 3; i++ {
		h.now = h.now.Add(nativeStandDownReopenBackoffCeiling)
		h.monitor.tick()
	}
	if h.reopens != 0 {
		t.Fatalf("reopens = %d, want none: a binding has no bd CLI store to reopen onto", h.reopens)
	}
	got := h.standDownEvents()
	if len(got) != 1 || !strings.Contains(got[0].Message, "storage binding") || !strings.Contains(got[0].Message, "no bd CLI fallback") {
		t.Fatalf("events = %+v, want one announcement naming the binding and its missing bd CLI fallback", got)
	}
	marker, ok, err := beads.ReadNativeStandDownMarker(h.city)
	if err != nil || !ok || len(marker.StandDowns) != 1 || marker.StandDowns[0].Scope != beads.NativeDoltStoreScope(binding) ||
		len(marker.Bindings) != 1 || marker.Bindings[0] != beads.NativeDoltStoreScope(binding) {
		t.Fatalf("marker = %+v ok=%v err=%v, want the binding scope, marked as a binding, for doctor", marker, ok, err)
	}
}

// A binding engine whose store moved ahead of the linked library is fenced on
// its own schema_compat FAIL, while the city's stores, still compatible, keep
// serving natively.
func TestNativeStandDownMonitorFencesABindingEngineOnSchemaAhead(t *testing.T) {
	root := t.TempDir()
	city := filepath.Join(root, "city")
	h := newStandDownHarness(t, city)
	binding := h.addBinding(t, filepath.Join(root, "binding"))
	h.monitor.tick()
	h.checker.schema[beads.NativeDoltStoreScope(binding)] = contract.PreflightCheckFail
	h.monitor.tick()
	if !beads.NativeDoltStoreStoodDown(binding) || beads.NativeDoltStoreStoodDown(h.held[0]) {
		t.Fatalf("fenced binding=%v city=%v, want only the binding", beads.NativeDoltStoreStoodDown(binding), beads.NativeDoltStoreStoodDown(h.held[0]))
	}
	if h.reopens != 0 {
		t.Fatalf("reopens = %d, want none: no reopenable store stood down", h.reopens)
	}
}

// When bd changes series in a city that holds both a native city store and a
// binding engine, both are fenced; the reopen moves the city store to the bd
// CLI, and the binding engine that stays fenced does not make the monitor
// retry the reopen.
func TestNativeStandDownMonitorReopenIgnoresAFencedBindingEngine(t *testing.T) {
	root := t.TempDir()
	h := newStandDownHarness(t, filepath.Join(root, "city"))
	binding := h.addBinding(t, filepath.Join(root, "binding"))
	h.onReopen = func() { h.held = nil }
	h.fp = "bd@1.4.0"
	h.checker.set(contract.PreflightCheckFail)
	h.monitor.tick()
	if h.reopens != 1 || !beads.NativeDoltStoreStoodDown(binding) {
		t.Fatalf("reopens=%d bindingFenced=%v, want one reopen and the binding fenced", h.reopens, beads.NativeDoltStoreStoodDown(binding))
	}
	for i := 0; i < 3; i++ {
		h.now = h.now.Add(nativeStandDownReopenBackoffCeiling)
		h.monitor.tick()
	}
	if h.reopens != 1 {
		t.Fatalf("reopens = %d, want 1: the fenced binding engine is not the reopen's to fix", h.reopens)
	}
	messages := map[string]string{}
	for _, e := range h.standDownEvents() {
		messages[e.Subject] = e.Message
	}
	if len(messages) != 2 || !strings.Contains(messages[beads.NativeDoltStoreScope(binding)], "no bd CLI fallback") ||
		!strings.Contains(messages[beads.NativeDoltStoreScope(h.all[0])], "stood down to the bd CLI") {
		t.Fatalf("announcements = %v, want the city store moved to the bd CLI and the binding without a fallback", messages)
	}
	marker, ok, err := beads.ReadNativeStandDownMarker(h.city)
	if err != nil || !ok || len(marker.StandDowns) != 2 || len(marker.Bindings) != 1 || marker.Bindings[0] != beads.NativeDoltStoreScope(binding) {
		t.Fatalf("marker = %+v ok=%v err=%v, want both scopes with only the binding marked", marker, ok, err)
	}
}

// cursorStorage is native storage that exposes a SQL handle, as the linked
// library's server-mode store does, answering every query with one row of the
// two schema cursors, or failing it.
type cursorStorage struct {
	beads.NativeStorage
	db *sql.DB
}

func (s cursorStorage) DB() *sql.DB { return s.db }

func (cursorStorage) Close() error { return nil }

func newCursorStorage(t *testing.T, main, ignored int64) cursorStorage {
	t.Helper()
	return newCursorStorageFor(t, cursorConnector{main: main, ignored: ignored})
}

func newCursorStorageFor(t *testing.T, connector cursorConnector) cursorStorage {
	t.Helper()
	db := sql.OpenDB(connector)
	t.Cleanup(func() { _ = db.Close() })
	return cursorStorage{db: db}
}

// newLiveCursorStorage is cursor storage whose cursors the test moves mid-run.
func newLiveCursorStorage(t *testing.T, live *liveCursors) cursorStorage {
	t.Helper()
	return newCursorStorageFor(t, cursorConnector{live: live})
}

// liveCursors is a store's two schema cursors, which a test moves while the
// store is open, as `bd migrate schema` would. It counts the reads.
type liveCursors struct {
	mu            sync.Mutex
	main, ignored int64
	reads         int
}

func (l *liveCursors) set(main, ignored int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.main, l.ignored = main, ignored
}

func (l *liveCursors) get() (int64, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reads++
	return l.main, l.ignored
}

func (l *liveCursors) readCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reads
}

// cursorConnector answers every query with main and ignored (or live's
// current values, when set), or fails it with err when set.
type cursorConnector struct {
	main, ignored int64
	live          *liveCursors
	err           error
}

func (c cursorConnector) Connect(context.Context) (driver.Conn, error) { return cursorConn(c), nil }

func (c cursorConnector) Driver() driver.Driver { return cursorDriver{} }

type cursorDriver struct{}

func (cursorDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("cursor fixture: no DSN driver")
}

type cursorConn cursorConnector

func (cursorConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("cursor fixture: queries are answered directly")
}

func (cursorConn) Close() error { return nil }

func (cursorConn) Begin() (driver.Tx, error) { return nil, errors.New("cursor fixture: read-only") }

func (c cursorConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	if c.err != nil {
		return nil, c.err
	}
	main, ignored := c.main, c.ignored
	if c.live != nil {
		main, ignored = c.live.get()
	}
	return &cursorRows{values: []driver.Value{main, ignored}}, nil
}

type cursorRows struct {
	values []driver.Value
	done   bool
}

func (r *cursorRows) Columns() []string { return []string{"main", "ignored"} }

func (r *cursorRows) Close() error { return nil }

func (r *cursorRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	copy(dest, r.values)
	return nil
}

// The stand-down checker reads every native scope's cursors over the store's
// own handle, with the same decision and ceilings as preflight: a held city or
// rig store (preflight's root/plaintext probe cannot sign in to an external
// endpoint the store's handle already has) and a binding engine (gc cannot
// resolve a binding workspace's endpoint as a city or rig scope). Only a scope
// with no native store, or a held store with no SQL handle, goes to
// preflight's reader.
func TestControllerStandDownCheckerReadsNativeScopesOverTheirOwnHandles(t *testing.T) {
	root := t.TempDir()
	open := func(name string, main, ignored int64) *beads.NativeDoltStore {
		store := beads.NewNativeDoltStoreForScopeForTest(filepath.Join(root, name), newCursorStorage(t, main, ignored))
		t.Cleanup(func() { _ = store.CloseStore() })
		return store
	}
	heldAhead, heldCurrent, heldIgnoredAhead := open("rig-ahead", 74, 26), open("rig-current", 66, 26), open("rig-ignored", 66, 31)
	bindingAhead, bindingCurrent, bindingIgnoredAhead := open("ahead", 74, 31), open("current", 66, 26), open("ignored", 66, 31)
	probes := 0
	preflight := contract.PreflightChecker{
		DatabaseSchemaCursors: func(string) (int, int, bool, error) { probes++; return 66, 26, true, nil },
		SchemaCeilingMain:     beads.SchemaCursorMain,
		SchemaCeilingIgnored:  beads.SchemaCursorIgnored,
	}
	checker := newControllerStandDownChecker(preflight,
		[]*beads.NativeDoltStore{heldAhead, heldCurrent, heldIgnoredAhead},
		[]*beads.NativeDoltStore{bindingAhead, bindingCurrent, bindingIgnoredAhead})
	for store, want := range map[*beads.NativeDoltStore]contract.PreflightCheckState{
		heldAhead:           contract.PreflightCheckFail,
		heldCurrent:         contract.PreflightCheckPass,
		heldIgnoredAhead:    contract.PreflightCheckFail,
		bindingAhead:        contract.PreflightCheckFail,
		bindingCurrent:      contract.PreflightCheckPass,
		bindingIgnoredAhead: contract.PreflightCheckFail,
	} {
		scope := beads.NativeDoltStoreScope(store)
		if got := checker.CheckSchemaCompat(scope); got.State != want {
			t.Fatalf("CheckSchemaCompat(%s) = %s %q, want %s", scope, got.State, got.Summary, want)
		}
	}
	if probes != 0 {
		t.Fatalf("preflight's reader ran %d time(s) for scopes with a native store", probes)
	}
	if got := checker.CheckSchemaCompat(filepath.Join(root, "rig")); got.State != contract.PreflightCheckPass || probes != 1 {
		t.Fatalf("a scope with no native store = %s with %d preflight read(s), want preflight's PASS", got.State, probes)
	}

	embedded := beads.NewNativeDoltStoreForScopeForTest(filepath.Join(root, "embedded"), unreachableStorage{})
	failing := beads.NewNativeDoltStoreForScopeForTest(filepath.Join(root, "failing"),
		newCursorStorageFor(t, cursorConnector{err: errors.New("read tcp 127.0.0.1:3307: i/o timeout")}))
	t.Cleanup(func() { _ = embedded.CloseStore(); _ = failing.CloseStore() })

	// A held store with no SQL handle falls back to preflight's reader.
	checker = newControllerStandDownChecker(preflight, []*beads.NativeDoltStore{embedded}, nil)
	if got := checker.CheckSchemaCompat(beads.NativeDoltStoreScope(embedded)); got.State != contract.PreflightCheckPass || probes != 2 {
		t.Fatalf("a held store with no SQL handle = %s with %d preflight read(s), want preflight's PASS", got.State, probes)
	}

	// A held store whose own read fails is not re-read through preflight: it
	// defers for an external endpoint (read again, on a backoff) and WARNs
	// otherwise. Neither stands it down.
	external := preflight
	external.DeferIdentityToNativeOpen = func(string) bool { return true }
	if got := newControllerStandDownChecker(external, []*beads.NativeDoltStore{failing}, nil).CheckSchemaCompat(beads.NativeDoltStoreScope(failing)); !contract.SchemaCheckDeferred(got) {
		t.Fatalf("a held external store whose read failed = %s %q, want the deferred PASS", got.State, got.Summary)
	}
	if got := newControllerStandDownChecker(preflight, []*beads.NativeDoltStore{failing}, nil).CheckSchemaCompat(beads.NativeDoltStoreScope(failing)); got.State != contract.PreflightCheckWarn {
		t.Fatalf("a held local store whose read failed = %s %q, want a WARN", got.State, got.Summary)
	}
	if probes != 2 {
		t.Fatalf("preflight's reader ran %d time(s), want 2: a failed own-handle read is not retried through it", probes)
	}

	// A binding has no fallback and never defers: no SQL handle and a failed
	// read are both a WARN (no stand-down, read again next tick).
	checker = newControllerStandDownChecker(external, nil, []*beads.NativeDoltStore{embedded, failing})
	for name, store := range map[string]*beads.NativeDoltStore{"no SQL handle": embedded, "a failed read": failing} {
		if got := checker.CheckSchemaCompat(beads.NativeDoltStoreScope(store)); got.State != contract.PreflightCheckWarn || contract.SchemaCheckDeferred(got) {
			t.Fatalf("a binding engine with %s = %s %q, want a WARN (no stand-down, read again)", name, got.State, got.Summary)
		}
	}
	if probes != 2 {
		t.Fatalf("preflight's reader ran %d time(s) for binding scopes", probes-2)
	}
}

// A held city store on an external endpoint (a hosted beads-gateway) whose
// root/plaintext preflight probe can never sign in. The probe can only defer
// for it, so with preflight's reader the store would keep writing natively
// after a remote `bd migrate schema`. Read over its own signed-in handle, the
// migration is seen on the next tick: the store is fenced and the controller
// reopens onto the bd CLI.
func TestControllerStateNativeStandDownReadsAHeldStoreOverItsOwnHandle(t *testing.T) {
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	setControllerStateStoreCloseDelayForTest(t, time.Millisecond)
	prevCity, prevPreflight := newControllerStateOpenCityStore, standDownPreflightChecker
	t.Cleanup(func() { newControllerStateOpenCityStore, standDownPreflightChecker = prevCity, prevPreflight })

	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n\n[beads]\nprovider = \"file\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cursors := &liveCursors{main: 66, ignored: 26}
	nativeCity := beads.NewNativeDoltStoreForScopeForTest(cityDir, newLiveCursorStorage(t, cursors))
	t.Cleanup(func() { _ = nativeCity.CloseStore() })

	probes := 0
	standDownPreflightChecker = func(string) contract.PreflightChecker {
		return contract.PreflightChecker{
			DatabaseSchemaCursors: func(string) (int, int, bool, error) {
				probes++
				return 0, 0, false, errors.New("Error 1045 (28000): Access denied for user 'root'")
			},
			DeferIdentityToNativeOpen: func(string) bool { return true },
			SchemaCeilingMain:         beads.SchemaCursorMain,
			SchemaCeilingIgnored:      beads.SchemaCursorIgnored,
		}
	}
	bdCity := beads.NewMemStore()
	newControllerStateOpenCityStore = func(string, gate.Mode) (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{Store: bdCity, Diagnostic: beads.BeadsDiagnostic{Store: "BdStore", PreflightGate: beads.BeadsGateNativeStoodDown, ExpectedFallback: true}}, nil
	}

	cfg := &config.City{Workspace: config.Workspace{Name: "demo"}}
	cs := &controllerState{
		cfg:           cfg,
		sp:            runtime.NewFake(),
		cityPath:      cityDir,
		eventProv:     events.NewFake(),
		cityBeadStore: wrapStoreWithBeadPolicies(nativeCity, cfg),
		beadStores:    map[string]beads.Store{},
	}
	monitor := newControllerNativeStandDownMonitor(cs, func(string, ...any) {})
	// bd's series is not what this test is about; leave bd_series out.
	monitor.fingerprint = func() (string, error) { return "", errBdNotOnPath }

	monitor.tick()
	if beads.NativeDoltStoreStoodDown(nativeCity) {
		t.Fatal("a store at the library's schema stood down")
	}

	cursors.set(74, 31) // bd migrate schema, run against the hosted endpoint
	monitor.tick()
	if !beads.NativeDoltStoreStoodDown(nativeCity) {
		t.Fatal("the held store kept serving natively over a store at v74")
	}
	if rec, ok := beads.NativeStandDownFor(cityDir); !ok || rec.Gate != string(contract.PreflightCheckSchemaCompat) {
		t.Fatalf("latch = %+v %v, want schema_compat", rec, ok)
	}
	if got := nativeDoltStoreBehind(cs.CityBeadStore()); got != nil {
		t.Fatal("the city store is still native after the reopen")
	}
	if probes != 0 {
		t.Fatalf("preflight's probe ran %d time(s) for a store with its own SQL handle", probes)
	}
}

// A binding-only city: the city and rig stores are not native, the relocated
// classes are served by a native beads-workspace binding engine. The store
// behind that binding is migrated ahead of the linked library after it opened;
// the controller's monitor reads it over the engine's own handle, fences it,
// and every relocated class then fails with the provider's refusal. Nothing is
// reopened: the controller's own stores never left the bd CLI.
func TestControllerStateNativeStandDownFencesABindingOnlyCityEngine(t *testing.T) {
	cityDir := t.TempDir()
	bindingRoot := filepath.Join(t.TempDir(), "infra")
	engine := beads.NewNativeDoltStoreForScopeForTest(bindingRoot, newCursorStorage(t, 74, 31), testBindingRefusal)
	t.Cleanup(func() { _ = engine.CloseStore() })
	routes := &storageRoutes{stores: map[coordclass.Class]beads.Store{}, binding: "infra"}
	for _, class := range coordclass.Classes() {
		if class != coordclass.ClassWork {
			routes.stores[class] = engine
		}
	}
	cfg := &config.City{Workspace: config.Workspace{Name: "demo"}}
	recorder := events.NewFake()
	cs := &controllerState{
		cfg:           cfg,
		sp:            runtime.NewFake(),
		cityPath:      cityDir,
		eventProv:     recorder,
		cityBeadStore: wrapStoreWithBeadPolicies(beads.NewMemStore(), cfg),
		beadStores:    map[string]beads.Store{"frontend": wrapStoreWithBeadPolicies(beads.NewMemStore(), cfg)},
		storageRoutes: routes,
	}
	if held := cs.heldNativeStores(); len(held) != 0 {
		t.Fatalf("heldNativeStores = %d, want none in a binding-only city", len(held))
	}
	if engines := cs.nativeBindingEngines(); len(engines) != 1 || engines[0] != engine {
		t.Fatalf("nativeBindingEngines = %v, want the one binding engine", engines)
	}

	monitor := newControllerNativeStandDownMonitor(cs, func(string, ...any) {})
	monitor.fingerprint = func() (string, error) { return "", errors.New("no bd for this city") }
	reopens := 0
	monitor.reopen = func() { reopens++ }
	monitor.tick()

	if !beads.NativeDoltStoreStoodDown(engine) {
		t.Fatal("the binding engine kept serving natively over a store at v74")
	}
	if rec, ok := beads.NativeStandDownFor(bindingRoot); !ok || rec.Gate != string(contract.PreflightCheckSchemaCompat) {
		t.Fatalf("latch = %+v %v, want schema_compat", rec, ok)
	}
	graph, relocated := cs.storageRoutes.storeFor(coordclass.ClassGraph)
	if !relocated {
		t.Fatal("the graph class is not relocated in the fixture")
	}
	if _, err := graph.Create(beads.Bead{Title: "x", Type: "task"}); !errors.Is(err, errTestBindingRefusal) {
		t.Fatalf("Create on the relocated graph class = %v, want the provider's refusal", err)
	}
	if reopens != 0 {
		t.Fatalf("reopens = %d, want none: no controller store stood down", reopens)
	}
	var announced int
	for _, e := range recorder.Events {
		if e.Type == events.BeadsStoreNativeStoodDown && strings.Contains(e.Message, "storage binding") {
			announced++
		}
	}
	if announced != 1 {
		t.Fatalf("binding stand-down events = %d, want 1", announced)
	}
}

// writeTestBd writes an executable bd at path with the given mtime.
func writeTestBd(t *testing.T, path, content string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

// mkdirs creates each directory, parents included.
func mkdirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// A pinned bd: the per-tick fingerprint stats the pinned path. Deciding the
// selection loads the city config, so it happens once, and again only when
// the controller publishes a new config or the pinned bd stops resolving; an
// upgrade in place still changes the fingerprint on the next tick.
func TestBdFingerprinterDecidesThePinOnlyWhenTheConfigChanges(t *testing.T) {
	dir := t.TempDir()
	bd := filepath.Join(dir, "bd")
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	writeTestBd(t, bd, "#!/bin/sh\necho 1.3.4\n", at)
	t.Setenv("PATH", t.TempDir()) // a pinned city never searches PATH, and no bd is there
	cfg := &config.City{}
	selections := 0
	f := &bdFingerprinter{
		cityPath: dir,
		config:   func() *config.City { return cfg },
		selectBd: func(string, string) (bdSelection, error) { selections++; return bdSelection{pinned: bd}, nil },
	}
	first, err := f.fingerprint()
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	for i := 0; i < 3; i++ {
		if got, err := f.fingerprint(); err != nil || got != first {
			t.Fatalf("fingerprint = %q, %v; want the unchanged %q", got, err, first)
		}
	}
	if selections != 1 {
		t.Fatalf("selection decisions = %d over four ticks with one config, want 1", selections)
	}

	writeTestBd(t, bd, "#!/bin/sh\necho 1.4.0\n", at.Add(time.Hour)) // brew upgrade in place
	if got, err := f.fingerprint(); err != nil || got == first || selections != 1 {
		t.Fatalf("after an upgrade in place: fingerprint %q (was %q) err %v selections %d; want a new fingerprint from a stat alone", got, first, err, selections)
	}

	cfg = &config.City{} // a config reload publishes a new config
	if _, err := f.fingerprint(); err != nil || selections != 2 {
		t.Fatalf("after a config change: err %v selections %d, want the selection decided again", err, selections)
	}

	if err := os.Remove(bd); err != nil {
		t.Fatal(err)
	}
	if _, err := f.fingerprint(); err == nil {
		t.Fatal("fingerprint of a removed bd succeeded")
	}
	writeTestBd(t, bd, "#!/bin/sh\necho 1.4.0\n", at)
	if _, err := f.fingerprint(); err != nil || selections != 3 {
		t.Fatalf("after the pinned bd stopped resolving: err %v selections %d, want the selection decided again", err, selections)
	}
}

// An unpinned city runs the bd on the process PATH, so each tick searches PATH
// for it and never loads the config again: not while no bd resolves at all
// (the G1 topology, or a library-only binding city, whose ticks would
// otherwise each pay two config loads), and a bd installed earlier on PATH is
// seen on the next tick. A selection that failed is not kept: the pinned bd
// may yet be installed.
func TestBdFingerprinterLooksUpAnUnpinnedBdOnEveryTickWithoutLoadingConfig(t *testing.T) {
	root := t.TempDir()
	earlierDir, laterDir := filepath.Join(root, "opt-homebrew-bin"), filepath.Join(root, "usr-local-bin")
	mkdirs(t, earlierDir, laterDir)
	t.Setenv("PATH", earlierDir+string(os.PathListSeparator)+laterDir)
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	cfg := &config.City{}
	selections := 0
	f := &bdFingerprinter{
		cityPath: root,
		config:   func() *config.City { return cfg },
		selectBd: func(string, string) (bdSelection, error) { selections++; return bdSelection{}, nil },
	}
	for i := 0; i < 5; i++ {
		if _, err := f.fingerprint(); !errors.Is(err, errBdNotOnPath) {
			t.Fatalf("tick %d with no bd: err %v, want errBdNotOnPath", i, err)
		}
	}
	if selections != 1 {
		t.Fatalf("five ticks with no bd: selection decisions %d, want 1", selections)
	}

	writeTestBd(t, filepath.Join(laterDir, "bd"), "#!/bin/sh\necho 1.3.4\n", at) // bd installed on PATH
	first, err := f.fingerprint()
	if err != nil {
		t.Fatalf("fingerprint after bd was installed: %v", err)
	}
	writeTestBd(t, filepath.Join(earlierDir, "bd"), "#!/bin/sh\necho 1.4.0\n", at) // a newer bd placed earlier on PATH
	if got, err := f.fingerprint(); err != nil || got == first {
		t.Fatalf("fingerprint after a bd earlier on PATH = %q, %v; want a new one (was %q)", got, err, first)
	}
	if selections != 1 {
		t.Fatalf("selection decisions = %d, want 1: an unpinned city never decides the selection again under one config", selections)
	}

	broken := 0
	f = &bdFingerprinter{
		cityPath: root,
		config:   func() *config.City { return cfg },
		selectBd: func(string, string) (bdSelection, error) {
			broken++
			return bdSelection{}, errors.New("workspace.env BD_BIN \"/opt/bd/bin/bd\" is not executable")
		},
	}
	for i := 0; i < 3; i++ {
		// Both PATH directories now hold a bd: a selection that failed must
		// not fall back to them.
		if _, err := f.fingerprint(); err == nil {
			t.Fatal("fingerprint under a pin that does not resolve succeeded")
		}
	}
	if broken != 3 {
		t.Fatalf("failed selection decisions = %d over three ticks, want 3: a failed decision is not kept", broken)
	}
}

// A configured workspace.env PATH selects bd by being searched, and every bd
// subprocess's environment searches it afresh (applyWorkspacePinnedBdBinary).
// The monitor searches it on every tick too, rather than keeping the
// executable the search found when the selection was decided: a newer bd
// installed in an earlier directory of that PATH, with the older one left in
// place and the config untouched, changes the fingerprint on the next tick,
// and the bd_series check that follows, reading the bd a subprocess now runs,
// stands the store down. The store's schema has not moved, so only bd_series
// can see this.
func TestNativeStandDownMonitorSeesANewerBdEarlierOnTheWorkspacePath(t *testing.T) {
	root := t.TempDir()
	city := filepath.Join(root, "city")
	newerDir, olderDir := filepath.Join(root, "opt-new-bin"), filepath.Join(root, "opt-old-bin")
	mkdirs(t, filepath.Join(city, ".beads"), newerDir, olderDir)
	workspacePath := newerDir + string(os.PathListSeparator) + olderDir
	cityTOML := "[workspace]\nname = \"demo\"\n\n[workspace.env]\nPATH = " + strconv.Quote(workspacePath) + "\n"
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(cityTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir()) // only the workspace PATH may answer
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	olderBd, newerBd := filepath.Join(olderDir, "bd"), filepath.Join(newerDir, "bd")
	writeTestBd(t, olderBd, "#!/bin/sh\necho bd version 1.3.4\n", at)

	// bd_series reads `bd version` from the bd a bd subprocess runs: the pin
	// its environment carries.
	versions := map[string]string{olderBd: "bd version 1.3.4", newerBd: "bd version 1.4.0"}
	var versionReadFrom []string
	ceilingMain, ceilingIgnored := beads.PinnedSchemaCursors()
	checker := contract.PreflightChecker{
		BeadsLibraryVersion: beads.PinnedLibraryVersion,
		BDVersion: func() (string, error) {
			env := map[string]string{}
			if err := applyWorkspacePinnedBdBinary(env, city); err != nil {
				return "", err
			}
			versionReadFrom = append(versionReadFrom, env["BD_BIN"])
			return versions[env["BD_BIN"]], nil
		},
		DatabaseSchemaCursors: func(string) (int, int, bool, error) { return ceilingMain, ceilingIgnored, true, nil },
		SchemaCeilingMain:     ceilingMain,
		SchemaCeilingIgnored:  ceilingIgnored,
	}
	cfg := &config.City{}
	selections := 0
	bd := &bdFingerprinter{
		cityPath: city,
		config:   func() *config.City { return cfg },
		selectBd: func(cityPath, scopeRoot string) (bdSelection, error) {
			selections++
			return bdSelectionForScope(cityPath, scopeRoot)
		},
	}
	var fingerprints []string
	h := newStandDownHarness(t, city)
	store := h.held[0]
	h.onReopen = func() { h.held = nil }
	h.monitor.fingerprint = func() (string, error) {
		fp, err := bd.fingerprint()
		fingerprints = append(fingerprints, fp)
		return fp, err
	}
	h.monitor.checker = func(_, _ []*beads.NativeDoltStore) nativeStandDownChecker { return checker }

	h.monitor.tick()
	if beads.NativeDoltStoreStoodDown(store) || !slices.Equal(versionReadFrom, []string{olderBd}) {
		t.Fatalf("baseline tick: fenced=%v, bd version read from %q; want the older bd read and the store kept native", beads.NativeDoltStoreStoodDown(store), versionReadFrom)
	}

	writeTestBd(t, newerBd, "#!/bin/sh\necho bd version 1.4.0\n", at) // installed earlier on the workspace PATH
	newerResolved, err := filepath.EvalSymlinks(newerBd)
	if err != nil {
		t.Fatal(err)
	}
	h.monitor.tick()
	if len(fingerprints) != 2 || fingerprints[1] == fingerprints[0] || !strings.HasPrefix(fingerprints[1], newerResolved+"|") {
		t.Fatalf("fingerprints = %q, want the second to name the newer bd %s", fingerprints, newerResolved)
	}
	if !slices.Equal(versionReadFrom, []string{olderBd, newerBd}) {
		t.Fatalf("bd version read from %q, want the older bd, then the newer one a subprocess now runs", versionReadFrom)
	}
	if rec, ok := beads.NativeStandDownFor(beads.NativeDoltStoreScope(store)); !ok || rec.Gate != string(contract.PreflightCheckBDSeries) || !beads.NativeDoltStoreStoodDown(store) {
		t.Fatalf("latch = %+v %v, fenced=%v; want the store stood down on bd_series", rec, ok, beads.NativeDoltStoreStoodDown(store))
	}
	if h.reopens != 1 {
		t.Fatalf("reopens = %d, want 1", h.reopens)
	}
	if selections != 1 {
		t.Fatalf("selection decisions = %d, want 1: the config never changed", selections)
	}
}

func TestPreflightBDVersionReaderMarksAMissingBDAsNotFound(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		notFound bool
	}{
		{name: "gc resolver miss", err: errBdNotOnPath, notFound: true},
		{name: "exec not found", err: &exec.Error{Name: "bd", Err: exec.ErrNotFound}, notFound: true},
		{name: "killed", err: errors.New("signal: killed")},
		{name: "timeout", err: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := preflightBDVersionReaderWith(func(string, string, ...string) ([]byte, error) { return nil, tc.err }, "/city")
			_, err := read()
			if got := errors.Is(err, contract.ErrBDNotFound); got != tc.notFound {
				t.Fatalf("errors.Is(%v, ErrBDNotFound) = %v, want %v", err, got, tc.notFound)
			}
		})
	}
}

// The stand-down log names the native-only capabilities the bd CLI cannot
// carry (R9), so the degrade is loud rather than silent.
func TestNativeStandDownMonitorLogsLostNativeOnlyCapabilities(t *testing.T) {
	h := newStandDownHarness(t, filepath.Join(t.TempDir(), "city"))
	h.fp = "bd@1.4.0"
	h.checker.set(contract.PreflightCheckFail)
	h.onReopen = func() { h.held = nil }
	h.monitor.tick()
	joined := strings.Join(h.logs, "\n")
	for _, want := range []string{"stood down", "bd_series", "edge-payload", "gc stop"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("stand-down log %q missing %q", joined, want)
		}
	}
}

func TestControllerStateNativeStandDownSwapsCityAndRigStoresToBdCLI(t *testing.T) {
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	setControllerStateStoreCloseDelayForTest(t, time.Millisecond)
	prevCity := newControllerStateOpenCityStore
	prevRig := controllerStateOpenRigStoreAtForCity
	t.Cleanup(func() {
		newControllerStateOpenCityStore = prevCity
		controllerStateOpenRigStoreAtForCity = prevRig
	})

	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "frontend")
	if err := os.MkdirAll(filepath.Join(rigDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n\n[beads]\nprovider = \"file\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rigDir, ".beads", "metadata.json"), []byte(`{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"fe"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "demo"},
		Rigs:      []config.Rig{{Name: "frontend", Path: rigDir, Prefix: "fe"}},
	}

	nativeCity := beads.NewNativeDoltStoreForScopeForTest(cityDir, unreachableStorage{})
	nativeRig := beads.NewNativeDoltStoreForScopeForTest(rigDir, unreachableStorage{})
	t.Cleanup(func() { _ = nativeCity.CloseStore(); _ = nativeRig.CloseStore() })

	bdCity, bdRig := beads.NewMemStore(), beads.NewMemStore()
	bdDiag := beads.BeadsDiagnostic{Store: "BdStore", PreflightGate: "bd_series", ExpectedFallback: true}
	newControllerStateOpenCityStore = func(string, gate.Mode) (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{Store: bdCity, Diagnostic: bdDiag}, nil
	}
	controllerStateOpenRigStoreAtForCity = func(_ context.Context, opts beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		if opts.ScopeRoot != rigDir {
			t.Fatalf("rig reopen ScopeRoot = %q, want %q", opts.ScopeRoot, rigDir)
		}
		return beads.StoreOpenResult{Store: bdRig, Diagnostic: bdDiag}, nil
	}

	recorder := events.NewFake()
	cs := &controllerState{
		cfg:           cfg,
		sp:            runtime.NewFake(),
		cityPath:      cityDir,
		eventProv:     recorder,
		cityBeadStore: wrapStoreWithBeadPolicies(nativeCity, cfg),
		beadStores:    map[string]beads.Store{"frontend": wrapStoreWithBeadPolicies(nativeRig, cfg)},
	}
	if held := cs.heldNativeStores(); len(held) != 2 {
		t.Fatalf("heldNativeStores = %d, want the city and rig native stores", len(held))
	}

	checker := &fakeStandDownChecker{series: contract.PreflightCheckFail}
	monitor := newControllerNativeStandDownMonitor(cs, func(string, ...any) {})
	monitor.fingerprint = func() (string, error) { return "bd@1.4.0", nil }
	monitor.checker = func(_, _ []*beads.NativeDoltStore) nativeStandDownChecker { return checker }
	monitor.tick()

	if !beads.NativeDoltStoreStoodDown(nativeCity) || !beads.NativeDoltStoreStoodDown(nativeRig) {
		t.Fatalf("fenced city=%v rig=%v, want both", beads.NativeDoltStoreStoodDown(nativeCity), beads.NativeDoltStoreStoodDown(nativeRig))
	}
	if held := cs.heldNativeStores(); len(held) != 0 {
		t.Fatalf("controller still holds %d native stores after the stand-down", len(held))
	}
	if got := nativeDoltStoreBehind(cs.CityBeadStore()); got != nil {
		t.Fatal("city store is still native")
	}
	if diag := cs.CityBeadsDiagnostic(); diag == nil || diag.PreflightGate != "bd_series" {
		t.Fatalf("city diagnostic = %+v, want gate bd_series", diag)
	}
	var stoodDown int
	for _, e := range recorder.Events {
		if e.Type == events.BeadsStoreNativeStoodDown {
			stoodDown++
		}
	}
	if stoodDown != 2 {
		t.Fatalf("stood-down events = %d, want 2", stoodDown)
	}
	monitor.tick()
	if held := cs.heldNativeStores(); len(held) != 0 {
		t.Fatal("a later tick stood the controller back up natively")
	}
}

// gc doctor surfaces a stand-down made by the running controller, even while
// the store checks themselves are gated off (the marker needs no store).
func TestBuildDoctorChecksSurfacesNativeStandDown(t *testing.T) {
	cityDir, cfg := doctorStoreGateCity(t)
	stubDoctorStoreLiveness(t, "citystore", "rigstore")
	if err := beads.WriteNativeStandDownMarker(cityDir, os.Getpid(), []beads.NativeStandDown{{
		Scope: cityDir, Gate: "bd_series", Reason: "bd 1.4.x is a newer release series", At: time.Now().UTC(),
	}}, nil); err != nil {
		t.Fatal(err)
	}
	checks := buildDoctorChecks(cityDir, cfg, nil, buildDoctorChecksOpts{SkipCityDoltCheck: true, SkipManagedDoltCheck: true, SkipRigDoltChecks: true})
	r := runDoctorCheckNamed(t, checks, "beads-native-standdown")
	if r.Status != doctor.StatusWarning || !strings.Contains(strings.Join(r.Details, "\n"), "bd_series") {
		t.Fatalf("beads-native-standdown = %v %q %q, want a warning naming bd_series", r.Status, r.Message, r.Details)
	}
}

// serveBindingFixture is a control dispatcher process whose graph class
// resolves through a storage binding's native engine that the process
// memoized: the one-shot routes as its first city-scope dispatch leaves them,
// the engine under the bead.* emitter. Its serve guard sees no bd, so only
// schema_compat decides, never the host's bd. A work query returns one control
// bead while busy says so, and none otherwise. Each dispatch records whether
// the engine was fenced, and a dispatch through a fenced engine checks that
// its graph write is refused with the binding's error.
type serveBindingFixture struct {
	engine  *beads.NativeDoltStore
	cursors *liveCursors
	// fenced is whether the engine was fenced at each dispatch, in order.
	fenced []bool
	// onDispatch, when set, runs after the n-th dispatch (from 1) is recorded.
	onDispatch func(n int)
}

func newServeBindingFixture(t *testing.T, cityPath string, busy func(list int) bool) *serveBindingFixture {
	t.Helper()
	f := &serveBindingFixture{cursors: &liveCursors{main: 66, ignored: 26}}
	f.engine = beads.NewNativeDoltStoreForScopeForTest(filepath.Join(t.TempDir(), "infra"), newLiveCursorStorage(t, f.cursors), testBindingRefusal)
	t.Cleanup(func() { _ = f.engine.CloseStore() })
	seedCLIStorageRoutes(t, cityPath, messagingSplitRoutes(f.engine).withCLIEmission(cityPath))

	prevGuard, prevList, prevControl, prevAttempts := newWorkflowServeStandDownGuard, workflowServeList, controlDispatcherServe, workflowServeIdlePollAttempts
	t.Cleanup(func() {
		newWorkflowServeStandDownGuard, workflowServeList, controlDispatcherServe, workflowServeIdlePollAttempts = prevGuard, prevList, prevControl, prevAttempts
	})
	newWorkflowServeStandDownGuard = func(cityPath string, stderr io.Writer) *nativeStandDownMonitor {
		guard := newServeStandDownGuard(cityPath, stderr)
		guard.fingerprint = func() (string, error) { return "", errBdNotOnPath }
		return guard
	}
	workflowServeIdlePollAttempts = 0
	lists := 0
	workflowServeList = func(string, string, map[string]string) ([]hookBead, error) {
		lists++
		if !busy(lists) {
			return nil, nil
		}
		return []hookBead{{ID: fmt.Sprintf("gc-control-%d", lists), Metadata: map[string]string{"gc.kind": "check"}}}, nil
	}
	controlDispatcherServe = func(cityPath, _, _ string, _ io.Writer, _ io.Writer) error {
		fenced := beads.NativeDoltStoreStoodDown(f.engine)
		f.fenced = append(f.fenced, fenced)
		if f.onDispatch != nil {
			f.onDispatch(len(f.fenced))
		}
		if !fenced {
			return nil
		}
		graph, relocated := cliStorageRoutes(cityPath).storeFor(coordclass.ClassGraph)
		if !relocated {
			t.Fatal("the graph class is not relocated in the fixture")
		}
		if _, err := graph.Create(beads.Bead{Title: "x", Type: "task"}); !errors.Is(err, errTestBindingRefusal) {
			t.Fatalf("a graph write through the fenced binding engine = %v, want the binding's refusal", err)
		}
		return nil
	}
	return f
}

// migrateBinding moves the store behind the binding's engine to bd 1.4's
// schema (v74/v31), as `bd migrate schema` does.
func (f *serveBindingFixture) migrateBinding() { f.cursors.set(74, 31) }

// assertStoodDownByTheGuard checks that the serve guard latched the engine on
// schema_compat and logged the binding's stand-down, and that it wrote no
// doctor marker: the marker records the controller's PID.
func (f *serveBindingFixture) assertStoodDownByTheGuard(t *testing.T, cityPath, stderr string) {
	t.Helper()
	if rec, ok := beads.NativeStandDownFor(beads.NativeDoltStoreScope(f.engine)); !ok || rec.Gate != string(contract.PreflightCheckSchemaCompat) {
		t.Fatalf("latch = %+v %v, want schema_compat", rec, ok)
	}
	if !strings.Contains(stderr, "storage binding engine") || !strings.Contains(stderr, "no bd CLI fallback") {
		t.Fatalf("serve stderr = %q, want the binding's stand-down logged", stderr)
	}
	if _, ok, err := beads.ReadNativeStandDownMarker(cityPath); ok || err != nil {
		t.Fatalf("the dispatcher wrote the doctor marker (err=%v); it records the controller's PID", err)
	}
}

// stubServeFollowWaits gives runWorkflowServeFollow a test event provider and
// answers its n-th wait (from 1) with wait.
func stubServeFollowWaits(t *testing.T, wait func(n int) (bool, error)) {
	t.Helper()
	prevProvider, prevWait := workflowServeOpenEventsProvider, workflowServeWaitForWake
	t.Cleanup(func() { workflowServeOpenEventsProvider, workflowServeWaitForWake = prevProvider, prevWait })
	ep := newTestProvider(t, t.TempDir())
	workflowServeOpenEventsProvider = func(io.Writer) (events.Provider, error) { return ep, nil }
	waits := 0
	workflowServeWaitForWake = func(<-chan workflowWatchResult, time.Duration, int) (bool, error) {
		waits++
		return wait(waits)
	}
}

// The control dispatcher's serve loop (`gc convoy control --serve --follow`)
// lives as long as its session and memoizes the storage binding's engine:
// cliStorageRoutes opens it once per process, and the controller's monitor
// cannot fence it, since the latch is per process. When the store behind that
// engine is migrated ahead of the linked library mid-run, the next sweep
// fences the engine before it drains, so the dispatcher's graph writes refuse
// with the binding's error instead of landing in the migrated store. The
// guard only logs: the doctor marker records the controller's PID.
func TestRunWorkflowServeFollowFencesAMemoizedBindingEngineBeforeItsNextSweep(t *testing.T) {
	cityPath := t.TempDir()
	// Each drain call dispatches one control bead, then finds the queue empty.
	fx := newServeBindingFixture(t, cityPath, func(list int) bool { return list%2 == 1 })
	errStop := errors.New("test: stop the serve loop")
	stubServeFollowWaits(t, func(n int) (bool, error) {
		if n == 1 {
			fx.migrateBinding() // between sweeps
			return true, nil
		}
		return false, errStop
	})

	var stderr strings.Builder
	agent := config.Agent{Name: "control-dispatcher"}
	if err := runWorkflowServeFollow(agent, cityPath, cityPath, agent.EffectiveWorkQuery(), nil, &stderr); !errors.Is(err, errStop) {
		t.Fatalf("runWorkflowServeFollow = %v, want the test's stop", err)
	}
	if !slices.Equal(fx.fenced, []bool{false, true}) {
		t.Fatalf("engine fenced at each sweep's dispatch = %v, want [false true]: fenced before the sweep after the migration", fx.fenced)
	}
	fx.assertStoodDownByTheGuard(t, cityPath, stderr.String())
}

// One drain call is not one sweep: it lists the queue again after every cycle
// that dispatched a bead and returns only once a cycle dispatches nothing, so
// a busy dispatcher stays inside one call for minutes (919 s in one live
// trace). The guard runs before each cycle, so a migration that lands while
// the call is still dispatching fences the engine before the next cycle
// writes through it, not when the call returns.
func TestRunWorkflowServeFollowFencesABindingMigratedInsideOneBusyDrainCall(t *testing.T) {
	cityPath := t.TempDir()
	// One drain call: three busy cycles, then an empty queue.
	fx := newServeBindingFixture(t, cityPath, func(list int) bool { return list <= 3 })
	fx.onDispatch = func(n int) {
		if n == 1 {
			fx.migrateBinding() // during the first dispatch
		}
	}
	errStop := errors.New("test: stop the serve loop")
	waits := 0
	stubServeFollowWaits(t, func(n int) (bool, error) {
		waits = n
		return false, errStop
	})

	var stderr strings.Builder
	agent := config.Agent{Name: "control-dispatcher"}
	if err := runWorkflowServeFollow(agent, cityPath, cityPath, agent.EffectiveWorkQuery(), nil, &stderr); !errors.Is(err, errStop) {
		t.Fatalf("runWorkflowServeFollow = %v, want the test's stop", err)
	}
	if waits != 1 {
		t.Fatalf("waits = %d, want 1: all three cycles ran in the first drain call", waits)
	}
	if !slices.Equal(fx.fenced, []bool{false, true, true}) {
		t.Fatalf("engine fenced at each dispatch = %v, want [false true true]: fenced from the cycle after the migration, inside the same drain call", fx.fenced)
	}
	fx.assertStoodDownByTheGuard(t, cityPath, stderr.String())
}

// The one-shot serve path (`gc convoy control --serve` without --follow) runs
// a single drain call, which can run busy cycles for just as long through the
// binding engine it memoizes, so it runs the same guard before each cycle.
func TestRunWorkflowServeOneShotFencesABindingMigratedMidDrain(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n\n[daemon]\nformula_v2 = true\n"+testControlDispatcherAgentTOML("")), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY", cityDir)
	prevCityFlag := cityFlag
	cityFlag = ""
	t.Cleanup(func() { cityFlag = prevCityFlag })
	// The routes are memoized under the city path the serve command resolves.
	cityPath, err := resolveCity()
	if err != nil {
		t.Fatal(err)
	}
	fx := newServeBindingFixture(t, cityPath, func(list int) bool { return list <= 3 })
	fx.onDispatch = func(n int) {
		if n == 1 {
			fx.migrateBinding() // during the first dispatch
		}
	}

	var stderr strings.Builder
	if err := runWorkflowServe("", false, io.Discard, &stderr); err != nil {
		t.Fatalf("runWorkflowServe: %v", err)
	}
	if !slices.Equal(fx.fenced, []bool{false, true, true}) {
		t.Fatalf("engine fenced at each dispatch = %v, want [false true true]: fenced from the cycle after the migration", fx.fenced)
	}
	fx.assertStoodDownByTheGuard(t, cityPath, stderr.String())
}

// The serve guard checks only the binding engines its process already holds:
// on a dispatcher whose sweeps never reached a class resolver (a rig-scoped
// dispatcher), it neither resolves the city's routes nor opens the binding.
func TestServeStandDownGuardOpensNoBindingOfItsOwn(t *testing.T) {
	resetCLIStorageRoutes(t)
	cityPath := t.TempDir()
	guard := newServeStandDownGuard(cityPath, io.Discard)
	guard.fingerprint = func() (string, error) {
		t.Fatal("the guard looked for bd with no native engine to check")
		return "", nil
	}
	guard.tick()
	cliStorageRoutesMu.Lock()
	entries := len(cliStorageRoutesByCity)
	cliStorageRoutesMu.Unlock()
	if entries != 0 {
		t.Fatalf("the guard created %d memo slot(s); it must only inspect routes the process resolved", entries)
	}

	engine := beads.NewNativeDoltStoreForScopeForTest(filepath.Join(t.TempDir(), "infra"), newCursorStorage(t, 66, 26), testBindingRefusal)
	t.Cleanup(func() { _ = engine.CloseStore() })
	entry := cliStorageRoutesEntryFor(filepath.Clean(cityPath))
	if got := heldCLIStorageRoutes(cityPath); got != nil {
		t.Fatalf("held routes before resolution = %v, want nil", got)
	}
	routes := messagingSplitRoutes(engine)
	entry.resolve(func() *storageRoutes { return routes })
	if got := heldCLIStorageRoutes(cityPath); got != routes {
		t.Fatalf("held routes after resolution = %v, want the resolved routes", got)
	}
}

// closeCountingStorage is cursor storage that counts its closes.
type closeCountingStorage struct {
	cursorStorage
	closes *int
}

func (s closeCountingStorage) Close() error {
	*s.closes++
	return nil
}

// nudgePollFixture is a session's nudge poller (`gc nudge poll`), which every
// non-ACP session runs under the default legacy nudge dispatcher. The factory
// opens the poller's work store natively, over a store whose schema cursors
// the test moves, and opens a bd CLI store (a MemStore stands in) for a scope
// this process stood down. resolveNudgeTarget opens the store first, to read
// the session bead, and gets the real file store: the native fixture answers
// only the cursor query. The poller's guard sees no bd, so only schema_compat
// decides, never the host's bd. The session is observed idle while running
// says it runs, and stopped after that; each delivery attempt records the
// stores it was handed and answers with deliver.
type nudgePollFixture struct {
	cityDir   string
	sessionID string
	cursors   *liveCursors
	// native is the native work store the factory opened for the poller, and
	// nativeCloses counts the closes of its storage.
	native       *beads.NativeDoltStore
	nativeCloses int
	// bdCLI lists the stores the factory opened for a stood-down scope.
	bdCLI      []beads.Store
	deliveries []nudgePollDelivery
	// fencedObserves counts the observe reads handed a fenced native store.
	fencedObserves int
	running        func(observe int) bool
	deliver        func(attempt int) bool
}

// nudgePollDelivery is what one delivery attempt was handed, and whether the
// poller's native work store was fenced at that point.
type nudgePollDelivery struct {
	nudges, sessions beads.Store
	fenced           bool
}

// newNudgePollFixture builds the poller's city and session, with one nudge due
// when due is set.
func newNudgePollFixture(t *testing.T, due bool) *nudgePollFixture {
	t.Helper()
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	markNudgePollCityRunningForTest(t)
	resetCLIStorageRoutes(t)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")
	f := &nudgePollFixture{cityDir: t.TempDir(), cursors: &liveCursors{main: 66, ignored: 26}}
	writeNamedSessionCityTOML(t, f.cityDir)
	t.Setenv("GC_CITY", f.cityDir)
	store, err := openCityStoreAt(f.cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	created, err := store.Create(beads.Bead{
		Title:  "Session: worker",
		Type:   session.BeadType,
		Status: "open",
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name": "worker-session",
			"agent_name":   "worker",
			"template":     "worker",
			"state":        string(session.StateActive),
		},
	})
	if err != nil {
		t.Fatalf("store.Create session: %v", err)
	}
	f.sessionID = created.ID
	if due {
		item := newQueuedNudgeWithOptions("worker", "review the deploy logs", "session", time.Now().Add(-time.Minute), queuedNudgeOptions{SessionID: created.ID})
		if err := enqueueQueuedNudgeWithStore(f.cityDir, beads.NudgesStore{Store: store}, item); err != nil {
			t.Fatalf("enqueueQueuedNudgeWithStore: %v", err)
		}
	}

	prevGuard, prevOpen, prevObserve, prevDeliver := newNudgePollStandDownGuard, openNudgeWorkStore, nudgeObserveTarget, nudgePollDeliverQueued
	t.Cleanup(func() {
		newNudgePollStandDownGuard, openNudgeWorkStore, nudgeObserveTarget, nudgePollDeliverQueued = prevGuard, prevOpen, prevObserve, prevDeliver
	})
	newNudgePollStandDownGuard = func(cityPath string, stores *nudgePollStores, stderr io.Writer) *nativeStandDownMonitor {
		guard := newPollStandDownGuard(cityPath, stores, stderr)
		guard.fingerprint = func() (string, error) { return "", errBdNotOnPath }
		return guard
	}
	unlatchedOpens := 0
	openNudgeWorkStore = func(storePath, cityPath string) (beads.Store, error) {
		if _, latched := beads.NativeStandDownFor(storePath); latched {
			bd := beads.NewMemStore()
			f.bdCLI = append(f.bdCLI, bd)
			return bd, nil
		}
		unlatchedOpens++
		switch unlatchedOpens {
		case 1:
			return prevOpen(storePath, cityPath)
		case 2:
			f.native = beads.NewNativeDoltStoreForScopeForTest(storePath, closeCountingStorage{cursorStorage: newLiveCursorStorage(t, f.cursors), closes: &f.nativeCloses})
			t.Cleanup(func() { _ = f.native.CloseStore() })
			return f.native, nil
		default:
			t.Errorf("work store open %d with no stand-down latched; the poller opens it once", unlatchedOpens)
			return prevOpen(storePath, cityPath)
		}
	}
	observes := 0
	nudgeObserveTarget = func(_ nudgeTarget, sessStore beads.Store, _ runtime.Provider) (worker.LiveObservation, error) {
		observes++
		if beads.NativeDoltStoreStoodDown(nativeDoltStoreBehind(sessStore)) {
			f.fencedObserves++
		}
		if !f.running(observes) {
			return worker.LiveObservation{Running: false}, nil
		}
		idle := time.Now().Add(-time.Hour)
		return worker.LiveObservation{Running: true, LastActivity: &idle}, nil
	}
	nudgePollDeliverQueued = func(_ nudgeTarget, store, sessStore beads.Store, _ runtime.Provider, _ time.Duration, _ worker.LiveObservation) (bool, error) {
		f.deliveries = append(f.deliveries, nudgePollDelivery{nudges: store, sessions: sessStore, fenced: beads.NativeDoltStoreStoodDown(f.native)})
		return f.deliver(len(f.deliveries)), nil
	}
	return f
}

// drainQueue removes every queued nudge, as an acknowledged delivery does.
func (f *nudgePollFixture) drainQueue(t *testing.T) {
	t.Helper()
	if err := withNudgeQueueState(f.cityDir, func(state *nudgeQueueState) error {
		state.Pending, state.InFlight = nil, nil
		return nil
	}); err != nil {
		t.Errorf("draining the nudge queue: %v", err)
	}
}

// run runs the poller until it exits, and fails the test instead of hanging it
// when the poller does not exit.
func (f *nudgePollFixture) run(t *testing.T) (int, string) {
	t.Helper()
	var stderr strings.Builder
	done := make(chan int, 1)
	go func() {
		done <- cmdNudgePoll([]string{f.sessionID}, "worker-session", time.Millisecond, 0, true, io.Discard, &stderr)
	}()
	select {
	case code := <-done:
		return code, stderr.String()
	case <-time.After(10 * time.Second):
		t.Fatal("the nudge poller did not exit within 10s")
		return 0, ""
	}
}

// A session's nudge poller holds the work store it opened for the life of the
// session and writes session and nudge beads through it. The controller's
// stand-down cannot fence that handle (the latch is per process). When the
// store is migrated ahead of the linked library mid-run, the poller's own guard
// fences the handle at the next tick that has a nudge due, before that tick
// reads or writes, and reopens the poller's stores through the factory, which
// selects the bd CLI. The replaced handle is closed. The guard only logs: the
// doctor marker records the controller's PID.
func TestCmdNudgePollStandsDownAWorkStoreMigratedMidRun(t *testing.T) {
	f := newNudgePollFixture(t, true)
	drained := false
	f.running = func(int) bool { return !drained }
	f.deliver = func(attempt int) bool {
		if attempt == 1 {
			f.cursors.set(74, 26) // bd migrate schema moves the main lane; the nudge stays due
			return false
		}
		f.drainQueue(t)
		drained = true
		return true
	}

	code, stderr := f.run(t)
	if code != 0 {
		t.Fatalf("cmdNudgePoll = %d, want 0; stderr=%s", code, stderr)
	}
	if len(f.deliveries) != 2 {
		t.Fatalf("delivery attempts = %d, want 2", len(f.deliveries))
	}
	if first := f.deliveries[0]; nativeDoltStoreBehind(first.nudges) != f.native || first.fenced {
		t.Fatalf("first delivery: through the native work store = %v, fenced = %v; want the poller's live native store",
			nativeDoltStoreBehind(first.nudges) == f.native, first.fenced)
	}
	second := f.deliveries[1]
	if nativeDoltStoreBehind(second.nudges) != nil || nativeDoltStoreBehind(second.sessions) != nil {
		t.Fatal("the delivery after the migration went through a native store")
	}
	if len(f.bdCLI) != 1 || second.nudges != f.bdCLI[0] || second.sessions != f.bdCLI[0] {
		t.Fatalf("bd CLI opens = %d, want 1, and the second delivery's stores to be the store it opened", len(f.bdCLI))
	}
	if rec, ok := beads.NativeStandDownFor(beads.NativeDoltStoreScope(f.native)); !ok || rec.Gate != string(contract.PreflightCheckSchemaCompat) {
		t.Fatalf("latch = %+v %v, want schema_compat", rec, ok)
	}
	if !beads.NativeDoltStoreStoodDown(f.native) || f.nativeCloses != 1 {
		t.Fatalf("native work store fenced = %v, closes = %d; want fenced and closed once", beads.NativeDoltStoreStoodDown(f.native), f.nativeCloses)
	}
	if !strings.Contains(stderr, "stood down to the bd CLI") {
		t.Fatalf("poller stderr = %q, want the stand-down logged", stderr)
	}
	if _, ok, err := beads.ReadNativeStandDownMarker(f.cityDir); ok || err != nil {
		t.Fatalf("the poller wrote the doctor marker (err=%v); it records the controller's PID", err)
	}
}

// The store can stand down on its own: a reconnect after `bd migrate schema`
// that gets the library's SchemaSkewError fences its scope. The poller's guard
// runs before the tick's observe read, so the next tick that has a nudge due
// reopens the poller's stores onto the bd CLI before anything reads through the
// fenced handle, rather than failing that read until the poller gives up.
func TestCmdNudgePollReopensAWorkStoreThatStoodDownOnItsOwn(t *testing.T) {
	f := newNudgePollFixture(t, true)
	drained := false
	f.running = func(int) bool { return !drained }
	f.deliver = func(attempt int) bool {
		if attempt == 1 {
			beads.StandDownNativeScope(beads.NativeDoltStoreScope(f.native), beads.BeadsGateSchemaSkew, "schema skew: database v74 > binary v66")
			return false
		}
		f.drainQueue(t)
		drained = true
		return true
	}

	code, stderr := f.run(t)
	if code != 0 {
		t.Fatalf("cmdNudgePoll = %d, want 0; stderr=%s", code, stderr)
	}
	if f.fencedObserves != 0 {
		t.Fatalf("observe reads handed the fenced work store = %d, want 0: the guard reopens it first", f.fencedObserves)
	}
	if len(f.deliveries) != 2 || len(f.bdCLI) != 1 || f.deliveries[1].nudges != f.bdCLI[0] {
		t.Fatalf("deliveries = %d, bd CLI opens = %d; want the second delivery through the one bd CLI store", len(f.deliveries), len(f.bdCLI))
	}
	if !strings.Contains(stderr, "stood down to the bd CLI") {
		t.Fatalf("poller stderr = %q, want the stand-down logged", stderr)
	}
}

// Only a tick that has a nudge due writes, so the poller's guard reads no
// schema cursor on the ticks that only observe an idle session.
func TestCmdNudgePollChecksNothingOnIdleTicks(t *testing.T) {
	f := newNudgePollFixture(t, false)
	f.running = func(observe int) bool { return observe <= 3 }
	f.deliver = func(int) bool {
		t.Error("a delivery was attempted with nothing queued")
		return false
	}

	code, stderr := f.run(t)
	if code != 0 {
		t.Fatalf("cmdNudgePoll = %d, want 0; stderr=%s", code, stderr)
	}
	if f.native == nil {
		t.Fatal("the poller's work store is not native, so the test checks nothing")
	}
	if reads := f.cursors.readCount(); reads != 0 {
		t.Fatalf("schema cursor reads on idle ticks = %d, want 0", reads)
	}
}

// On a city whose classes are relocated onto a storage binding, a poller reads
// and writes sessions and nudges through the binding's engine, not through the
// work store it opened. When the store behind that engine is migrated mid-run,
// the guard fences the engine, whose writes then refuse with the binding's
// error. It reopens nothing: a binding has no bd CLI to move onto, and a reopen
// would hand back the same memoized engine.
func TestPollStandDownGuardFencesARelocatedBindingWithoutReopening(t *testing.T) {
	cityPath := t.TempDir()
	cursors := &liveCursors{main: 66, ignored: 26}
	engine := beads.NewNativeDoltStoreForScopeForTest(filepath.Join(t.TempDir(), "infra"), newLiveCursorStorage(t, cursors), testBindingRefusal)
	t.Cleanup(func() { _ = engine.CloseStore() })
	seedCLIStorageRoutes(t, cityPath, messagingSplitRoutes(engine).withCLIEmission(cityPath))
	prevOpen := openNudgeWorkStore
	t.Cleanup(func() { openNudgeWorkStore = prevOpen })
	opens := 0
	openNudgeWorkStore = func(string, string) (beads.Store, error) {
		opens++
		return beads.NewMemStore(), nil
	}

	stores, err := openNudgePollStores(cityPath, nil)
	if err != nil {
		t.Fatalf("openNudgePollStores: %v", err)
	}
	if nativeDoltStoreBehind(stores.nudges.Store) != engine || nativeDoltStoreBehind(stores.sessions) != engine {
		t.Fatal("the relocated nudges and sessions classes do not resolve to the binding's engine")
	}
	var stderr strings.Builder
	guard := newPollStandDownGuard(cityPath, stores, &stderr)
	guard.fingerprint = func() (string, error) { return "", errBdNotOnPath }

	guard.tick()
	if beads.NativeDoltStoreStoodDown(engine) {
		t.Fatal("an engine at the library's schema stood down")
	}
	cursors.set(66, 31) // a bd 1.4 peer migrated the binding's ignored lane
	guard.tick()
	if !beads.NativeDoltStoreStoodDown(engine) {
		t.Fatal("the binding engine kept serving natively over a store whose ignored lane is at v31")
	}
	if _, err := stores.nudges.Create(beads.Bead{Title: "x", Type: nudgeBeadType}); !errors.Is(err, errTestBindingRefusal) {
		t.Fatalf("a nudge write through the fenced engine = %v, want the binding's refusal", err)
	}
	if opens != 1 {
		t.Fatalf("work store opens = %d, want 1: a fenced binding reopens nothing", opens)
	}
	if !strings.Contains(stderr.String(), "storage binding engine") {
		t.Fatalf("guard log = %q, want the binding's stand-down", stderr.String())
	}
}
