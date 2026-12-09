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
	"github.com/gastownhall/gascity/internal/runtime"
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
// provider under test, and counts the opens per scope root.
type rigStoreOpenCounter struct {
	mu     sync.Mutex
	counts map[string]int
}

func stubControllerRigStoreOpener(t *testing.T) *rigStoreOpenCounter {
	t.Helper()
	counter := &rigStoreOpenCounter{counts: map[string]int{}}
	prev := controllerStateOpenRigStoreAtForCity
	controllerStateOpenRigStoreAtForCity = func(_ context.Context, opts beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		counter.mu.Lock()
		counter.counts[filepath.Clean(opts.ScopeRoot)]++
		counter.mu.Unlock()
		return beads.StoreOpenResult{Store: beads.NewMemStore()}, nil
	}
	t.Cleanup(func() { controllerStateOpenRigStoreAtForCity = prev })
	return counter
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
	cs                   *controllerState
	opens                *rigStoreOpenCounter
	stdout, stderr       *bytes.Buffer
	bootRigs, reloadRigs []string
}

// newDegradeReloadHarness boots a city declaring bootRigs with A="1", wires
// the spy to fail "init" for failingScope (a path the harness picks by name:
// "city", "qcore" or "t3code"), and leaves city.toml rewritten to declare
// reloadRigs with A="2" — the reload's only other change.
func newDegradeReloadHarness(t *testing.T, failingScope string, bootRigs, reloadRigs []string) *degradeReloadHarness {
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

	h.cs = newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", h.cityPath)
	h.cs.cityBeadStore = beads.NewMemStore()
	h.cr.setControllerState(h.cs)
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

func (h *degradeReloadHarness) rigStore(name string) beads.Store {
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

	t.Run("a new rig whose init fails is left untouched", func(t *testing.T) {
		h := newDegradeReloadHarness(t, "qcore", []string{"t3code"}, []string{"qcore", "t3code"})
		oldRev := h.cr.configRev
		reply := h.reload()
		h.requireApplied(t, reply, oldRev)
		if _, err := os.Stat(filepath.Join(h.qcorePath, ".beads")); !os.IsNotExist(err) {
			t.Fatalf("stat %s/.beads err = %v, want the new unserved rig's scope left untouched", h.qcorePath, err)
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
