package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	"github.com/gastownhall/gascity/internal/runtime"
)

// WI-5 (gc v1.5.2 bridge): the controller re-runs the WI-2 checks against its
// live native handles and stands them down to the bd CLI when bd changes
// release series or the store's schema moves ahead of the linked library.

// fakeStandDownChecker scripts the WI-2 decisions and counts how often the
// monitor asks for them (bd_series is an exec of `bd version`).
type fakeStandDownChecker struct {
	mu          sync.Mutex
	series      contract.PreflightCheckState
	schema      map[string]contract.PreflightCheckState
	deferred    map[string]bool
	schemaDelay time.Duration
	seriesCalls int
	schemaCalls int
	schemaSeen  []string
	inFlight    int
	maxInFlight int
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
	delay := f.schemaDelay
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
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
		checker:     func() nativeStandDownChecker { return h.checker },
		held:        func() []*beads.NativeDoltStore { return h.held },
		reopen: func() {
			h.reopens++
			if h.onReopen != nil {
				h.onReopen()
			}
		},
		recorder: h.recorder,
		logf:     func(format string, args ...any) { h.logs = append(h.logs, fmt.Sprintf(format, args...)) },
		now:      func() time.Time { return h.now },
	}
	h.now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	return h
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
	h.now = h.now.Add(nativeStandDownReopenBackoffMin)
	h.monitor.tick()
	if h.reopens != 2 {
		t.Fatalf("reopens = %d after the backoff, want a retry", h.reopens)
	}
	h.now = h.now.Add(nativeStandDownReopenBackoffMin)
	h.monitor.tick()
	if h.reopens != 2 {
		t.Fatalf("reopens = %d; the backoff must grow after a second failure", h.reopens)
	}
	h.now = h.now.Add(nativeStandDownReopenBackoffMax)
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

// An external endpoint whose cursors gc cannot read (the deferred
// schema_compat PASS: its root login fails) is not re-read every tick; the
// library's open-time drift check is its gate. A readable one keeps being
// checked.
func TestNativeStandDownMonitorStopsReadingUnreadableExternalEndpoints(t *testing.T) {
	root := t.TempDir()
	local, external := filepath.Join(root, "local"), filepath.Join(root, "external")
	h := newStandDownHarness(t, local, external)
	h.checker.deferred = map[string]bool{filepath.Clean(external): true}
	for i := 0; i < 3; i++ {
		h.monitor.tick()
	}
	externalReads := 0
	for _, seen := range h.checker.schemaSeen {
		if seen == filepath.Clean(external) {
			externalReads++
		}
	}
	if externalReads != 1 {
		t.Fatalf("unreadable external endpoint read %d times over 3 ticks, want once", externalReads)
	}
	if h.checker.schemaCalls != 4 {
		t.Fatalf("schema checks = %d, want 4 (the local scope every tick, the external once)", h.checker.schemaCalls)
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
	h.checker.schemaDelay = 20 * time.Millisecond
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
	next.announced, next.markerGen, next.markerChecked, next.lastFingerprint = nil, 0, false, ""
	next.held = func() []*beads.NativeDoltStore { return nil }
	next.tick()
	marker, ok, err := beads.ReadNativeStandDownMarker(h.city)
	if err != nil || !ok || len(marker.StandDowns) != 1 || marker.StandDowns[0].Scope != filepath.Clean(scope) {
		t.Fatalf("marker after monitor replacement = %+v ok=%v err=%v; want the still-latched scope", marker, ok, err)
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

// The stand-down must run even on a tick the filesystem-pressure gate skips:
// it is the data-integrity guard, and its cost is two cursor rows per scope.
func TestCityRuntimeTickRunsNativeStandDownUnderFSPressure(t *testing.T) {
	withFakePressureFile(t, []byte(samplePressureHigh), nil)
	t.Setenv(fsPressureThresholdEnv, "")
	cs := &controllerState{cityPath: t.TempDir(), cfg: &config.City{}, beadStores: map[string]beads.Store{}}
	var heldCalls int
	var stderr strings.Builder
	cr := &CityRuntime{
		cityPath:  cs.cityPath,
		cityName:  "test-city",
		cfg:       &config.City{Workspace: config.Workspace{Name: "test-city"}},
		sp:        runtime.NewFake(),
		rec:       events.NewFake(),
		logPrefix: "gc test",
		stdout:    io.Discard,
		stderr:    &stderr,
		cs:        cs,
	}
	cr.nativeStandDownOwner = cs
	cr.nativeStandDown = &nativeStandDownMonitor{
		cityPath:    cs.cityPath,
		fingerprint: func() (string, error) { return "bd@1.3.4", nil },
		checker:     func() nativeStandDownChecker { return &fakeStandDownChecker{} },
		held:        func() []*beads.NativeDoltStore { heldCalls++; return nil },
		reopen:      func() {},
	}
	dirty := &atomic.Bool{}
	lastProviderName := ""
	prevPoolRunning := map[string]bool{}
	cr.tick(context.Background(), dirty, &lastProviderName, cr.cityPath, &prevPoolRunning, "patrol")
	if heldCalls == 0 {
		t.Fatal("the native stand-down check did not run on a pressure-skipped tick")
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
	monitor.checker = func() nativeStandDownChecker { return checker }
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
	}}); err != nil {
		t.Fatal(err)
	}
	checks := buildDoctorChecks(cityDir, cfg, nil, buildDoctorChecksOpts{SkipCityDoltCheck: true, SkipManagedDoltCheck: true, SkipRigDoltChecks: true})
	r := runDoctorCheckNamed(t, checks, "beads-native-standdown")
	if r.Status != doctor.StatusWarning || !strings.Contains(strings.Join(r.Details, "\n"), "bd_series") {
		t.Fatalf("beads-native-standdown = %v %q %q, want a warning naming bd_series", r.Status, r.Message, r.Details)
	}
}
