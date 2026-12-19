package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// degradeCityAgent is the city-scoped named agent of the reload degrade
// fixture: it has no dir, so it runs at city scope and touches no rig store.
const degradeCityAgent = "city-agent"

// degradeCityTOML renders a city.toml declaring rigs by name and one
// city-scoped named agent whose provider env carries A=<aValue>. Rig paths
// live in .gc/site.toml (degradeSiteTOML), the canonical v2 layout, so the
// config loader raises no legacy-surface warning: the only warning the reload
// may legitimately raise is the one about a rig whose bead lifecycle failed.
//
// [beads] provider = "file" matches the neighboring reload tests; the bead
// lifecycle itself resolves its provider through rawBeadsProvider, where the
// GC_BEADS env var takes precedence, which is how the exec spy is wired in.
func degradeCityTOML(aValue string, rigs ...string) []byte {
	var b strings.Builder
	b.WriteString("[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[session]\nprovider = \"fake\"\n\n[daemon]\nshutdown_timeout = \"1s\"\n\n")
	for _, rig := range rigs {
		fmt.Fprintf(&b, "[[rigs]]\nname = %q\n\n", rig)
	}
	fmt.Fprintf(&b, "[[agent]]\nname = %q\n\n[agent.env]\nA = %q\n", degradeCityAgent, aValue)
	return []byte(b.String())
}

// degradeSiteTOML renders the machine-local .gc/site.toml binding each rig
// name to its path.
func degradeSiteTOML(paths map[string]string) []byte {
	var b strings.Builder
	for _, name := range []string{"qcore", "t3code"} {
		if path, ok := paths[name]; ok {
			fmt.Fprintf(&b, "[[rig]]\nname = %q\npath = %q\n\n", name, path)
		}
	}
	return []byte(b.String())
}

// cityAgentEnvA returns the value of the city-scoped agent's env var A in cfg
// and whether the agent and the key were found.
func cityAgentEnvA(cfg *config.City) (string, bool) {
	if cfg == nil {
		return "", false
	}
	for _, a := range cfg.Agents {
		if a.Name != degradeCityAgent {
			continue
		}
		v, ok := a.Env["A"]
		return v, ok
	}
	return "", false
}

// rigStoreOpenCounter swaps the controller's rig-store factory seam for
// in-memory stores, the way stubManagedDoltStoreOpeners does for the city and
// sweep stores, so the harness's own store opens never reach the exec
// provider under test, and counts the opens per scope root. An open of a
// scope marked down fails, as an open does while the rig's store is down.
type rigStoreOpenCounter struct {
	mu     sync.Mutex
	counts map[string]int
	down   map[string]bool
}

func stubControllerRigStoreOpener(t *testing.T) *rigStoreOpenCounter {
	t.Helper()
	counter := &rigStoreOpenCounter{counts: map[string]int{}, down: map[string]bool{}}
	prev := controllerStateOpenRigStoreAtForCity
	controllerStateOpenRigStoreAtForCity = counter.openResult
	t.Cleanup(func() { controllerStateOpenRigStoreAtForCity = prev })
	return counter
}

// openResult is open in the shape of a store factory.
func (c *rigStoreOpenCounter) openResult(_ context.Context, opts beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
	store, err := c.open(opts.ScopeRoot)
	return beads.StoreOpenResult{Store: store}, err
}

// open counts an open of scopeRoot's store and returns a fresh in-memory
// store, or an error while the scope is marked down.
func (c *rigStoreOpenCounter) open(scopeRoot string) (beads.Store, error) {
	scopeRoot = filepath.Clean(scopeRoot)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts[scopeRoot]++
	if c.down[scopeRoot] {
		return nil, fmt.Errorf("rig store %s is down", scopeRoot)
	}
	return beads.NewMemStore(), nil
}

// setDown makes every later open of scopeRoot's store fail while down is true.
func (c *rigStoreOpenCounter) setDown(scopeRoot string, down bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.down[filepath.Clean(scopeRoot)] = down
}

func (c *rigStoreOpenCounter) opens(scopeRoot string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[filepath.Clean(scopeRoot)]
}

// degradeReloadHarness is a running city whose bead provider is the exec spy
// of writeOneRigFailingBeadsSpy, ready for one reload.
type degradeReloadHarness struct {
	cityPath, tomlPath   string
	qcorePath, t3cdPath  string
	logFile              string
	cr                   *CityRuntime
	cs                   *controllerState // nil for a runtime without one
	opens                *rigStoreOpenCounter
	stdout, stderr       *bytes.Buffer
	bootRigs, reloadRigs []string
}

// newDegradeReloadHarness boots a city declaring bootRigs with A="1", wires
// the spy to fail "init" for failingScope (a path the harness picks by name:
// "city", "qcore" or "t3code"), and leaves city.toml rewritten to declare
// reloadRigs with A="2" — the reload's only other change. Its runtime
// serves the API's controller state.
func newDegradeReloadHarness(t *testing.T, failingScope string, bootRigs, reloadRigs []string) *degradeReloadHarness {
	t.Helper()
	return buildDegradeReloadHarness(t, failingScope, bootRigs, reloadRigs, true)
}

// newStandaloneDegradeReloadHarness is newDegradeReloadHarness for a runtime
// with no controller state (API disabled), which holds its own store handles.
func newStandaloneDegradeReloadHarness(t *testing.T, failingScope string, bootRigs, reloadRigs []string) *degradeReloadHarness {
	t.Helper()
	return buildDegradeReloadHarness(t, failingScope, bootRigs, reloadRigs, false)
}

func buildDegradeReloadHarness(t *testing.T, failingScope string, bootRigs, reloadRigs []string, withControllerState bool) *degradeReloadHarness {
	t.Helper()
	clearGCEnv(t)
	h := &degradeReloadHarness{bootRigs: bootRigs, reloadRigs: reloadRigs}
	h.cityPath = t.TempDir()
	h.tomlPath = filepath.Join(h.cityPath, "city.toml")
	h.qcorePath = filepath.Join(h.cityPath, "rigs", "qcore")
	h.t3cdPath = filepath.Join(h.cityPath, "rigs", "t3code")
	for _, dir := range []string{h.qcorePath, h.t3cdPath, filepath.Dir(config.SiteBindingPath(h.cityPath))} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %q: %v", dir, err)
		}
	}
	failing := map[string]string{"city": h.cityPath, "qcore": h.qcorePath, "t3code": h.t3cdPath}[failingScope]
	if failing == "" {
		t.Fatalf("unknown failing scope %q", failingScope)
	}
	h.logFile = filepath.Join(t.TempDir(), "beads-ops.log")
	t.Setenv("GC_BEADS", "exec:"+writeOneRigFailingBeadsSpy(t, h.logFile, failing))
	// Registered after the GC_BEADS Setenv so its LIFO cleanup still sees the
	// spy provider and its "stop" op lands there.
	cleanupManagedDoltTestCity(t, h.cityPath)
	stubManagedDoltStoreOpeners(t)
	h.opens = stubControllerRigStoreOpener(t)
	writeSite := func(rigs []string) {
		t.Helper()
		all := map[string]string{"qcore": h.qcorePath, "t3code": h.t3cdPath}
		bound := map[string]string{}
		for _, rig := range rigs {
			bound[rig] = all[rig]
		}
		if err := os.WriteFile(config.SiteBindingPath(h.cityPath), degradeSiteTOML(bound), 0o644); err != nil {
			t.Fatalf("write site binding: %v", err)
		}
	}
	writeSite(bootRigs)
	if err := os.WriteFile(h.tomlPath, degradeCityTOML("1", bootRigs...), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := config.Load(osFS{}, h.tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	// config.Load skips the site-binding overlay that the reload path applies;
	// apply it here so the booted config carries the same rig paths.
	siteWarnings, err := config.ApplySiteBindings(osFS{}, h.cityPath, cfg)
	if err != nil {
		t.Fatalf("apply site bindings: %v", err)
	}
	if len(siteWarnings) != 0 {
		t.Fatalf("site binding warnings = %v, want none", siteWarnings)
	}
	if got, ok := cityAgentEnvA(cfg); !ok || got != "1" {
		t.Fatalf("precondition: %s env A = %q (present=%v), want \"1\"", degradeCityAgent, got, ok)
	}
	sp := runtime.NewFake()
	h.stdout, h.stderr = &bytes.Buffer{}, &bytes.Buffer{}
	h.cr = newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  h.cityPath,
		CityName:  "test-city",
		TomlPath:  h.tomlPath,
		LogPrefix: "gc reload",
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: h.stdout,
		Stderr: h.stderr,
	})

	if withControllerState {
		h.cs = newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", h.cityPath)
		h.cs.cityBeadStore = beads.NewMemStore()
		h.cr.setControllerState(h.cs)
	} else {
		// A runtime with no controller state opens its own rig stores
		// through the shared store factory, and reopens its city store on a
		// reload.
		prevFactory, prevCityStore := openStoreFactoryForCity, reloadOpenCityStore
		openStoreFactoryForCity = h.opens.openResult
		reloadOpenCityStore = func(string) (beads.Store, error) { return beads.NewMemStore(), nil }
		t.Cleanup(func() { openStoreFactoryForCity, reloadOpenCityStore = prevFactory, prevCityStore })
	}
	h.cr.sessionDrains = newDrainTracker()

	writeSite(reloadRigs)
	if err := os.WriteFile(h.tomlPath, degradeCityTOML("2", reloadRigs...), 0o644); err != nil {
		t.Fatalf("write updated config: %v", err)
	}
	return h
}

func (h *degradeReloadHarness) reload() reloadControlReply {
	lastProviderName := "fake"
	return h.cr.reloadConfigTraced(context.Background(), &lastProviderName, h.cityPath, nil, reloadSourceManual)
}

// rigStore returns the runtime's handle on rig name's store: its controller
// state's, or the runtime's own when it has none.
func (h *degradeReloadHarness) rigStore(name string) beads.Store {
	if h.cs == nil {
		h.cr.serviceStateMu.RLock()
		defer h.cr.serviceStateMu.RUnlock()
		return h.cr.standaloneRigStores[name]
	}
	h.cs.mu.RLock()
	defer h.cs.mu.RUnlock()
	return h.cs.beadStores[name]
}

// requireApplied fails unless the reload applied A="2" at a new revision with
// a warning reporting qcore as unserved and no whole-city refusal.
func (h *degradeReloadHarness) requireApplied(t *testing.T, reply reloadControlReply, oldRev string) {
	t.Helper()
	scopes := recordedInitScopes(readSpyOps(t, h.logFile))
	if !initScopeRecorded(scopes, h.cityPath) {
		t.Fatalf("the exec provider was never asked to init the city scope %q on the reload path; reply=%+v stderr=%q", h.cityPath, reply, h.stderr.String())
	}
	if reply.Outcome != reloadOutcomeApplied {
		got, _ := cityAgentEnvA(h.cr.cfg)
		t.Fatalf(`reload outcome=%q err=%q, want applied; %s env A=%q although the change touches no rig store; spy init scopes=%v`,
			reply.Outcome, reply.Error, degradeCityAgent, got, scopes)
	}
	if reply.Error != "" {
		t.Fatalf("reply.Error = %q, want empty", reply.Error)
	}
	if !warningsContain(reply.Warnings, `init rig "qcore" beads:`) || !warningsContain(reply.Warnings, "leaving the rig unserved") {
		t.Fatalf("reply.Warnings = %v, want qcore reported unserved", reply.Warnings)
	}
	if !warningsContain(reply.Warnings, managedDoltUnreachableFragment) {
		t.Fatalf("reply.Warnings = %v, want the provider's refusal %q", reply.Warnings, managedDoltUnreachableFragment)
	}
	requireUnservedRigsReplied(t, reply, "qcore")
	if got, ok := cityAgentEnvA(h.cr.cfg); !ok || got != "2" {
		t.Fatalf("%s env A after reload = %q (present=%v), want \"2\"", degradeCityAgent, got, ok)
	}
	if h.cr.configRev == oldRev {
		t.Fatalf("configRev = %q, want a new revision", h.cr.configRev)
	}
	if !strings.Contains(h.stdout.String(), "Config reloaded:") {
		t.Fatalf("stdout = %q, want reload success message", h.stdout.String())
	}
	if strings.Contains(h.stderr.String(), "keeping old config") {
		t.Fatalf("stderr = %q, want no whole-city reload refusal", h.stderr.String())
	}
}

// requireUnservedRigsReplied fails unless reply names exactly the rigs in
// names as unserved, in order, each with the provider's refusal as its reason.
func requireUnservedRigsReplied(t *testing.T, reply reloadControlReply, names ...string) {
	t.Helper()
	if len(reply.UnservedRigs) != len(names) {
		t.Fatalf("reply.UnservedRigs = %+v, want exactly %v", reply.UnservedRigs, names)
	}
	for i, name := range names {
		rig := reply.UnservedRigs[i]
		if rig.Name != name || !strings.Contains(rig.Reason, managedDoltUnreachableFragment) {
			t.Fatalf("reply.UnservedRigs[%d] = %+v, want %q with the provider's refusal %q", i, rig, name, managedDoltUnreachableFragment)
		}
	}
}

// TestCityRuntimeReloadAppliesCityScopedProviderEnvWhenOneRigBeadsInitFails
// pins that a reload whose only change is a city-scoped agent's provider env
// is applied when exactly one rig's bead store cannot be initialized, with
// that rig reported by name as unserved, rather than refused for the whole
// city with "(keeping old config)".
//
// The failure is injected at the per-scope exec provider boundary so the
// real cityRuntimeStartBeadsLifecycle runs on the reload path.
func TestCityRuntimeReloadAppliesCityScopedProviderEnvWhenOneRigBeadsInitFails(t *testing.T) {
	t.Run("rig fails", func(t *testing.T) {
		h := newDegradeReloadHarness(t, "qcore", []string{"qcore", "t3code"}, []string{"qcore", "t3code"})
		oldRev := h.cr.configRev
		reply := h.reload()
		h.requireApplied(t, reply, oldRev)
		if !initScopeRecorded(recordedInitScopes(readSpyOps(t, h.logFile)), h.t3cdPath) {
			t.Fatal("healthy rig t3code was not initialized on reload")
		}
	})

	t.Run("a whitelisted transient failure is retried before the rig is left unserved", func(t *testing.T) {
		h := newDegradeReloadHarness(t, "qcore", []string{"qcore", "t3code"}, []string{"qcore", "t3code"})
		prevDelay := cityRuntimeReloadLifecycleRetryDelay
		cityRuntimeReloadLifecycleRetryDelay = 0
		t.Cleanup(func() { cityRuntimeReloadLifecycleRetryDelay = prevDelay })
		prev := cityRuntimeStartBeadsLifecycle
		calls := 0
		cityRuntimeStartBeadsLifecycle = func(cityPath, cityName string, cfg *config.City, rec cityStoreRecord, stderr io.Writer) error {
			calls++
			if calls == 1 {
				return errors.New("init city beads: dolt server exited during startup")
			}
			return prev(cityPath, cityName, cfg, rec, stderr)
		}
		t.Cleanup(func() { cityRuntimeStartBeadsLifecycle = prev })

		oldRev := h.cr.configRev
		reply := h.reload()
		h.requireApplied(t, reply, oldRev)
		if calls != 2 {
			t.Fatalf("lifecycle ran %d time(s), want the transient failure retried once", calls)
		}
		retryAt, unservedAt := -1, -1
		for i, w := range reply.Warnings {
			if strings.Contains(w, "transient bead lifecycle failure") && retryAt < 0 {
				retryAt = i
			}
			if strings.Contains(w, `init rig "qcore" beads:`) && unservedAt < 0 {
				unservedAt = i
			}
		}
		if retryAt < 0 || unservedAt < retryAt {
			t.Fatalf("warnings = %v, want the retry warning, then the unserved-rig warning", reply.Warnings)
		}
	})

	t.Run("a new rig whose init fails gets no store binding and no routes", func(t *testing.T) {
		h := newDegradeReloadHarness(t, "qcore", []string{"t3code"}, []string{"qcore", "t3code"})
		// A city-local formula, which every rig inherits: a real city has
		// formula layers, and the reload links them into each rig's .beads.
		formulas := filepath.Join(h.cityPath, "formulas")
		if err := os.MkdirAll(formulas, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(formulas, "degrade-probe.toml"), []byte("formula = \"degrade-probe\"\n\n[[steps]]\nid = \"only\"\ntitle = \"Only step\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		oldRev := h.cr.configRev
		reply := h.reload()
		h.requireApplied(t, reply, oldRev)
		beadsDir := filepath.Join(h.qcorePath, ".beads")
		// The formula layer reached the unserved rig, so the assertions below
		// hold with every writer of a reload running against it.
		if _, err := os.Stat(filepath.Join(beadsDir, "formulas", "degrade-probe.toml")); err != nil {
			t.Fatalf("precondition: the city formula was not linked into the unserved rig: %v", err)
		}
		for _, name := range []string{"metadata.json", "config.yaml", "routes.jsonl"} {
			if _, err := os.Stat(filepath.Join(beadsDir, name)); !os.IsNotExist(err) {
				t.Fatalf("stat %s err = %v, want the new unserved rig given no %s", filepath.Join(beadsDir, name), err, name)
			}
		}
	})
}

// TestCityRuntimeReloadKeepsAnUnservedRigsStoreHandle pins that a reload
// applied around a rig whose init failed, in which no scope's metadata.json
// changes, keeps the controller's existing store for that rig: the same
// instance, and the rig store opener not called for it again.
func TestCityRuntimeReloadKeepsAnUnservedRigsStoreHandle(t *testing.T) {
	h := newDegradeReloadHarness(t, "qcore", []string{"qcore", "t3code"}, []string{"qcore", "t3code"})
	before := h.rigStore("qcore")
	if before == nil {
		t.Fatal("precondition: controller has no store for qcore")
	}
	opensBefore := h.opens.opens(h.qcorePath)
	oldRev := h.cr.configRev

	reply := h.reload()
	h.requireApplied(t, reply, oldRev)

	if after := h.rigStore("qcore"); after != before {
		t.Fatalf("controller store for qcore = %p, want the pre-reload instance %p kept", after, before)
	}
	if got := h.opens.opens(h.qcorePath); got != opensBefore {
		t.Fatalf("rig store opener called %d more time(s) for qcore, want 0", got-opensBefore)
	}
}

// TestBeadLifecycleCityScopeInitFailureStaysFatal pins that only rigs are
// left unserved: a city whose own scope cannot be initialized still refuses
// to start, and a reload over it is refused with the old config kept.
func TestBeadLifecycleCityScopeInitFailureStaysFatal(t *testing.T) {
	t.Run("boot", func(t *testing.T) {
		clearGCEnv(t)
		cityPath := filepath.Join(t.TempDir(), "city")
		t3codePath := filepath.Join(cityPath, "rigs", "t3code")
		if err := os.MkdirAll(t3codePath, 0o755); err != nil {
			t.Fatal(err)
		}
		logFile := filepath.Join(t.TempDir(), "beads-ops.log")
		t.Setenv("GC_BEADS", "exec:"+writeOneRigFailingBeadsSpy(t, logFile, cityPath))
		cleanupManagedDoltTestCity(t, cityPath)
		cfg := config.DefaultCity("test-city")
		cfg.Rigs = []config.Rig{{Name: "t3code", Path: t3codePath}}

		var stderr bytes.Buffer
		err := prepareCityForSupervisor(cityPath, "test-city", &cfg, &stderr, func(string) {})
		if err == nil || !strings.HasPrefix(err.Error(), "beads lifecycle: init city beads: ") {
			t.Fatalf("prepareCityForSupervisor err = %v, want `beads lifecycle: init city beads: …`", err)
		}
		if !strings.Contains(err.Error(), managedDoltUnreachableFragment) {
			t.Fatalf("err = %v, want the provider's refusal in it", err)
		}
		// The rig loop is never reached: no rig was initialized.
		if scopes := recordedInitScopes(readSpyOps(t, logFile)); initScopeRecorded(scopes, t3codePath) {
			t.Fatalf("rig t3code was initialized although the city scope failed: %v", scopes)
		}
		if _, ok := bootCityStores.Load(filepath.Clean(cityPath)); ok {
			t.Fatal("bootCityStores holds a record although the city never booted")
		}
	})

	t.Run("reload", func(t *testing.T) {
		h := newDegradeReloadHarness(t, "city", []string{"qcore", "t3code"}, []string{"qcore", "t3code"})
		oldRev := h.cr.configRev
		reply := h.reload()
		if reply.Outcome != reloadOutcomeFailed {
			t.Fatalf("reload outcome = %q, want failed", reply.Outcome)
		}
		if !strings.Contains(reply.Error, "init city beads: ") {
			t.Fatalf("reply.Error = %q, want the city init failure", reply.Error)
		}
		if !strings.Contains(h.stderr.String(), "(keeping old config)") {
			t.Fatalf("stderr = %q, want (keeping old config)", h.stderr.String())
		}
		if got, _ := cityAgentEnvA(h.cr.cfg); got != "1" {
			t.Fatalf("%s env A = %q, want the old config's \"1\" kept", degradeCityAgent, got)
		}
		if h.cr.configRev != oldRev {
			t.Fatalf("configRev = %q, want the old revision %q kept", h.cr.configRev, oldRev)
		}
	})
}

// TestCityRuntimeUnchangedReloadRetriesAnUnservedRig pins that an operator's
// reload retries the init of every rig the last bead lifecycle left
// unserved even when the config did not change, which is the remedy once
// the rig's store is back, and that a watch-triggered reload of an
// unchanged config does not. A reload whose lifecycle fails before it
// reaches the rigs keeps them, so the next one still retries them.
func TestCityRuntimeUnchangedReloadRetriesAnUnservedRig(t *testing.T) {
	rigs := []string{"qcore", "t3code"}
	// degraded applies the harness's reload, which leaves qcore unserved, and
	// returns how many spy ops were logged by then: the next reload's ops
	// come after them.
	degraded := func(t *testing.T) (*degradeReloadHarness, int) {
		t.Helper()
		h := newDegradeReloadHarness(t, "qcore", rigs, rigs)
		oldRev := h.cr.configRev
		h.requireApplied(t, h.reload(), oldRev)
		return h, len(readSpyOps(t, h.logFile))
	}
	// cityScopeFails makes the spy fail the city scope's init, which ends a
	// lifecycle run before its rig loop, and returns the provider it replaced.
	cityScopeFails := func(t *testing.T, h *degradeReloadHarness) string {
		t.Helper()
		qcoreFails := os.Getenv("GC_BEADS")
		t.Setenv("GC_BEADS", "exec:"+writeOneRigFailingBeadsSpy(t, h.logFile, h.cityPath))
		return qcoreFails
	}
	// requireQcoreStillRetried puts provider back and requires the next
	// unchanged reload to retry qcore's init: the runtime still holds it.
	requireQcoreStillRetried := func(t *testing.T, h *degradeReloadHarness, provider string) {
		t.Helper()
		t.Setenv("GC_BEADS", provider)
		seen := len(readSpyOps(t, h.logFile))
		reply := h.reload()
		if !initScopeRecorded(recordedInitScopes(readSpyOps(t, h.logFile)[seen:]), h.qcorePath) {
			t.Fatalf("the unchanged reload after the failure did not retry qcore's init; reply=%+v", reply)
		}
		requireUnservedRigsReplied(t, reply, "qcore")
	}

	t.Run("the rig's store is back", func(t *testing.T) {
		h, seen := degraded(t)
		t.Setenv("GC_BEADS", "exec:"+writeOneRigFailingBeadsSpy(t, h.logFile, filepath.Join(h.cityPath, "no-such-scope")))
		rev := h.cr.configRev

		reply := h.reload()

		if !initScopeRecorded(recordedInitScopes(readSpyOps(t, h.logFile)[seen:]), h.qcorePath) {
			t.Fatalf("an unchanged reload did not retry qcore's init; reply=%+v", reply)
		}
		if reply.Outcome != reloadOutcomeNoChange || h.cr.configRev != rev {
			t.Fatalf("reply = %+v, configRev %q -> %q; want no_change at the same revision", reply, rev, h.cr.configRev)
		}
		if warningsContain(reply.Warnings, "leaving the rig unserved") || len(reply.UnservedRigs) != 0 {
			t.Fatalf("reply = %+v, want qcore served: no unserved-rig warning and no rig named unserved", reply)
		}

		// With every rig served, the next unchanged reload runs no lifecycle.
		seen = len(readSpyOps(t, h.logFile))
		h.reload()
		if ops := readSpyOps(t, h.logFile)[seen:]; len(recordedInitScopes(ops)) != 0 {
			t.Fatalf("an unchanged reload with every rig served ran the bead lifecycle: %v", spyOpSummaries(ops))
		}
	})

	t.Run("the rig's store still fails", func(t *testing.T) {
		h, seen := degraded(t)
		rev := h.cr.configRev

		reply := h.reload()

		if !initScopeRecorded(recordedInitScopes(readSpyOps(t, h.logFile)[seen:]), h.qcorePath) {
			t.Fatalf("an unchanged reload did not retry qcore's init; reply=%+v", reply)
		}
		if reply.Outcome != reloadOutcomeNoChange || h.cr.configRev != rev {
			t.Fatalf("reply = %+v, configRev %q -> %q; want no_change at the same revision", reply, rev, h.cr.configRev)
		}
		if !warningsContain(reply.Warnings, `init rig "qcore" beads:`) {
			t.Fatalf("reply.Warnings = %v, want qcore reported unserved again", reply.Warnings)
		}
		requireUnservedRigsReplied(t, reply, "qcore")
	})

	t.Run("a watch-triggered reload does not retry", func(t *testing.T) {
		h, seen := degraded(t)
		lastProviderName := "fake"

		reply := h.cr.reloadConfigTraced(context.Background(), &lastProviderName, h.cityPath, nil, reloadSourceWatch)

		if ops := readSpyOps(t, h.logFile)[seen:]; len(recordedInitScopes(ops)) != 0 {
			t.Fatalf("a watch-triggered reload of an unchanged config ran the bead lifecycle: %v", spyOpSummaries(ops))
		}
		requireUnservedRigsReplied(t, reply, "qcore")
	})

	t.Run("a retry that fails at the city scope keeps the rig", func(t *testing.T) {
		h, _ := degraded(t)
		provider := cityScopeFails(t, h)

		reply := h.reload()

		if !warningsContain(reply.Warnings, "config reload: retrying unserved rigs: ") {
			t.Fatalf("reply.Warnings = %v, want the failed retry reported", reply.Warnings)
		}
		requireUnservedRigsReplied(t, reply, "qcore")
		requireQcoreStillRetried(t, h, provider)
	})

	t.Run("a changed-config reload that fails at the city scope keeps the rig", func(t *testing.T) {
		h, _ := degraded(t)
		applied, err := os.ReadFile(h.tomlPath)
		if err != nil {
			t.Fatal(err)
		}
		provider := cityScopeFails(t, h)
		if err := os.WriteFile(h.tomlPath, degradeCityTOML("3", rigs...), 0o644); err != nil {
			t.Fatal(err)
		}

		reply := h.reload()

		if reply.Outcome != reloadOutcomeFailed {
			t.Fatalf("reply = %+v, want the changed config refused", reply)
		}
		requireUnservedRigsReplied(t, reply, "qcore")
		// Back on the applied config, the next reload is an unchanged one.
		if err := os.WriteFile(h.tomlPath, applied, 0o644); err != nil {
			t.Fatal(err)
		}
		requireQcoreStillRetried(t, h, provider)
	})
}

// requireRigStoreAnswers fails unless store, the runtime's handle on rig's
// bead store, takes a write and reads it back.
func requireRigStoreAnswers(t *testing.T, rig string, store beads.Store) {
	t.Helper()
	if store == nil {
		t.Fatalf("the runtime holds no store handle for rig %q", rig)
	}
	created, err := store.Create(beads.Bead{Title: "reopen probe"})
	if err != nil {
		t.Fatalf("rig %q store: Create: %v", rig, err)
	}
	if _, err := store.Get(created.ID); err != nil {
		t.Fatalf("rig %q store: Get(%q): %v", rig, created.ID, err)
	}
}

// requireConvergenceScopeOnPublishedStore fails unless the runtime's
// convergence scope for rig holds the store handle the runtime publishes for
// that rig, the one a scope built now would get, and lists the rig's
// convergence loops through it. A scope left on a handle a reload replaced
// reads a dead store, a retired cache or a store nothing else reads.
func requireConvergenceScopeOnPublishedStore(t *testing.T, h *degradeReloadHarness, rig string) {
	t.Helper()
	scope := h.cr.convScope(rig)
	if scope == nil {
		t.Fatalf("the runtime has no convergence scope for rig %q", rig)
	}
	published := h.cr.rigBeadStores()[rig]
	if published == nil {
		t.Fatalf("the runtime publishes no store handle for rig %q", rig)
	}
	if scope.store != published {
		t.Fatalf("rig %q convergence scope holds a store handle the runtime no longer publishes", rig)
	}
	if _, err := scope.adapter.listConvergence(); err != nil {
		t.Fatalf("rig %q convergence scope cannot list its loops: %v", rig, err)
	}
}

// TestCityRuntimeReloadReopensTheStoreOfARigItServesAgain pins that a reload
// whose bead lifecycle serves a rig again also reopens the runtime's handle
// on that rig's store, opened while the store was down, and keeps every other
// rig's handle, with a controller state and without one. The convergence
// scopes, which hold the handles they were built on, move to the reopened
// handle, also when it replaced a healthy one. The spy's init writes no
// metadata.json, as a re-init leaves an existing rig's unchanged, so no store
// metadata change rebuilds the handle; one subtest writes it, as the first
// init of a rig's store does, so that the reload republishes every handle.
func TestCityRuntimeReloadReopensTheStoreOfARigItServesAgain(t *testing.T) {
	// unservedWithDeadHandle applies a reload that adds qcore while its store
	// is down: its init fails, and the runtime's open of its store fails too.
	unservedWithDeadHandle := func(t *testing.T, newHarness func(*testing.T, string, []string, []string) *degradeReloadHarness) *degradeReloadHarness {
		t.Helper()
		h := newHarness(t, "qcore", []string{"t3code"}, []string{"qcore", "t3code"})
		h.opens.setDown(h.qcorePath, true)
		oldRev := h.cr.configRev
		h.requireApplied(t, h.reload(), oldRev)
		if store := h.rigStore("qcore"); store != nil && store.Ping() == nil {
			t.Fatal("precondition: qcore's handle answers although its store was down when it was opened")
		}
		return h
	}
	// storeBack brings qcore's store back: its init and its open succeed.
	storeBack := func(t *testing.T, h *degradeReloadHarness) {
		t.Helper()
		t.Setenv("GC_BEADS", "exec:"+writeOneRigFailingBeadsSpy(t, h.logFile, filepath.Join(h.cityPath, "no-such-scope")))
		h.opens.setDown(h.qcorePath, false)
	}

	for _, rt := range []struct {
		name       string
		newHarness func(*testing.T, string, []string, []string) *degradeReloadHarness
	}{
		{"with a controller state", newDegradeReloadHarness},
		{"without a controller state", newStandaloneDegradeReloadHarness},
	} {
		t.Run(rt.name, func(t *testing.T) {
			t.Run("an unchanged reload", func(t *testing.T) {
				h := unservedWithDeadHandle(t, rt.newHarness)
				t3code, t3codeOpens := h.rigStore("t3code"), h.opens.opens(h.t3cdPath)
				storeBack(t, h)

				reply := h.reload()

				if reply.Outcome != reloadOutcomeNoChange || len(reply.UnservedRigs) != 0 {
					t.Fatalf("reply = %+v, want no_change with every rig served", reply)
				}
				requireRigStoreAnswers(t, "qcore", h.rigStore("qcore"))
				if h.rigStore("t3code") != t3code || h.opens.opens(h.t3cdPath) != t3codeOpens {
					t.Fatal("the reload reopened t3code's healthy store handle, want it kept")
				}
				requireConvergenceScopeOnPublishedStore(t, h, "qcore")
				requireConvergenceScopeOnPublishedStore(t, h, "t3code")
			})

			// qcore's init is refused while its store opens fine, so its
			// convergence loops run on a working handle, which the reload
			// that serves it again replaces and retires.
			t.Run("a rig whose init was refused while its store opened", func(t *testing.T) {
				h := rt.newHarness(t, "qcore", []string{"t3code"}, []string{"qcore", "t3code"})
				oldRev := h.cr.configRev
				h.requireApplied(t, h.reload(), oldRev)
				healthy := h.rigStore("qcore")
				requireConvergenceScopeOnPublishedStore(t, h, "qcore")
				storeBack(t, h)

				reply := h.reload()

				if reply.Outcome != reloadOutcomeNoChange || len(reply.UnservedRigs) != 0 {
					t.Fatalf("reply = %+v, want no_change with every rig served", reply)
				}
				if h.rigStore("qcore") == healthy {
					t.Fatal("precondition: the reload kept qcore's handle; this subtest needs one it replaces")
				}
				requireRigStoreAnswers(t, "qcore", h.rigStore("qcore"))
				requireConvergenceScopeOnPublishedStore(t, h, "qcore")
			})

			t.Run("a store that does not reopen keeps the rig unserved", func(t *testing.T) {
				h := unservedWithDeadHandle(t, rt.newHarness)
				storeBack(t, h)
				h.opens.setDown(h.qcorePath, true) // its init succeeds; its open does not

				reply := h.reload()

				qcore, ok := unservedRigNamed(reply.UnservedRigs, "qcore")
				if !ok || !strings.Contains(qcore.Reason, "did not reopen") {
					t.Fatalf("reply.UnservedRigs = %+v, want qcore unserved because its store did not reopen", reply.UnservedRigs)
				}
				if !warningsContain(reply.Warnings, `init rig "qcore" beads: its store did not reopen`) {
					t.Fatalf("reply.Warnings = %v, want qcore reported unserved", reply.Warnings)
				}

				// The next reload retries it and serves it once its store opens.
				h.opens.setDown(h.qcorePath, false)
				if reply := h.reload(); len(reply.UnservedRigs) != 0 {
					t.Fatalf("reply.UnservedRigs = %+v, want qcore served once its store opens", reply.UnservedRigs)
				}
				requireRigStoreAnswers(t, "qcore", h.rigStore("qcore"))
			})

			t.Run("a suspended rig's store is left cold", func(t *testing.T) {
				h := rt.newHarness(t, "qcore", []string{"t3code"}, []string{"qcore", "t3code"})
				suspended := true
				if err := suspensionstate.SetRigSuspended(fsys.OSFS{}, h.cityPath, "qcore", &suspended); err != nil {
					t.Fatal(err)
				}
				h.opens.setDown(h.qcorePath, true)
				oldRev := h.cr.configRev
				h.requireApplied(t, h.reload(), oldRev)
				storeBack(t, h)
				opens := h.opens.opens(h.qcorePath)

				reply := h.reload()

				if len(reply.UnservedRigs) != 0 {
					t.Fatalf("reply.UnservedRigs = %+v, want none", reply.UnservedRigs)
				}
				if got := h.opens.opens(h.qcorePath); got != opens {
					t.Fatalf("the reload opened suspended qcore's store %d time(s), want it left cold", got-opens)
				}
			})
		})
	}

	// A runtime without a controller state reopens every rig's store on a
	// changed config anyway; a controller state reuses every handle whose
	// rig keeps its topology and metadata.json.
	t.Run("with a controller state, a changed-config reload", func(t *testing.T) {
		h := unservedWithDeadHandle(t, newDegradeReloadHarness)
		t3code := h.rigStore("t3code")
		storeBack(t, h)
		if err := os.WriteFile(h.tomlPath, degradeCityTOML("3", h.reloadRigs...), 0o644); err != nil {
			t.Fatal(err)
		}

		reply := h.reload()

		if reply.Outcome != reloadOutcomeApplied || len(reply.UnservedRigs) != 0 {
			t.Fatalf("reply = %+v, want the config applied with every rig served", reply)
		}
		requireRigStoreAnswers(t, "qcore", h.rigStore("qcore"))
		if h.rigStore("t3code") != t3code {
			t.Fatal("the reload reopened t3code's healthy store handle, want it kept")
		}
	})

	// The first init of a rig's store writes its metadata.json, so the
	// unchanged reload that serves the rig again also finds the store
	// metadata changed and republishes every handle.
	t.Run("with a controller state, a retry whose init writes the rig's metadata.json", func(t *testing.T) {
		h := unservedWithDeadHandle(t, newDegradeReloadHarness)
		t3code := h.rigStore("t3code")
		storeBack(t, h)
		metadata := scopeMetadataJSONPath(h.qcorePath)
		if err := os.MkdirAll(filepath.Dir(metadata), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(metadata, []byte(`{"backend":"dolt"}`), 0o644); err != nil {
			t.Fatal(err)
		}

		reply := h.reload()

		if reply.Outcome != reloadOutcomeApplied || len(reply.UnservedRigs) != 0 {
			t.Fatalf("reply = %+v, want the store metadata change applied with every rig served", reply)
		}
		if h.rigStore("t3code") == t3code {
			t.Fatal("precondition: the reload kept t3code's handle; this subtest needs every handle republished")
		}
		for _, rig := range []string{"qcore", "t3code"} {
			requireRigStoreAnswers(t, rig, h.rigStore(rig))
			requireConvergenceScopeOnPublishedStore(t, h, rig)
		}
	})
}

// TestNewCityRuntimeStartsFromTheRigsItsBootLeftUnserved pins that a runtime
// starts from the rigs its city's boot lifecycle left unserved, so that its
// first unchanged reload retries them.
func TestNewCityRuntimeStartsFromTheRigsItsBootLeftUnserved(t *testing.T) {
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeConfig(t, tomlPath, "fake")
	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	booted := []unservedRig{{name: "qcore", err: errors.New("exec beads init: unreachable")}}
	recordBootUnservedRigs(cityPath, booted)
	t.Cleanup(func() { bootUnservedRigs.Delete(filepath.Clean(cityPath)) })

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

	if len(cr.unservedRigs) != 1 || cr.unservedRigs[0] != booted[0] {
		t.Fatalf("runtime's unserved rigs = %+v, want the boot lifecycle's %+v", cr.unservedRigs, booted)
	}
}
