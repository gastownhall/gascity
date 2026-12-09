package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
)

// twoRigCityTOML renders a city.toml declaring two rigs by name and one
// city-scoped named agent ("city-agent" — no dir, so it is instantiated at
// city scope) whose provider env carries A=<aValue>. Rig paths live in
// .gc/site.toml (twoRigSiteTOML), the canonical v2 layout, so the config
// loader raises no legacy-surface warning: the only warning the reload may
// legitimately raise is the one about the rig whose bead lifecycle failed.
//
// [beads] provider = "file" matches the neighboring reload tests; the bead
// lifecycle itself resolves its provider through rawBeadsProvider, where the
// GC_BEADS env var takes precedence, which is how the exec spy is wired in.
func twoRigCityTOML(aValue string) []byte {
	return []byte(fmt.Sprintf(`[workspace]
name = "test-city"

[beads]
provider = "file"

[session]
provider = "fake"

[daemon]
shutdown_timeout = "1s"

[[rigs]]
name = "qcore"

[[rigs]]
name = "t3code"

[[agent]]
name = "city-agent"

[agent.env]
A = %q
`, aValue))
}

// twoRigSiteTOML renders the machine-local .gc/site.toml binding the two rigs
// declared by twoRigCityTOML to their paths.
func twoRigSiteTOML(qcorePath, t3codePath string) []byte {
	return []byte(fmt.Sprintf("[[rig]]\nname = \"qcore\"\npath = %q\n\n[[rig]]\nname = \"t3code\"\npath = %q\n", qcorePath, t3codePath))
}

// writeTwoRigCityAndSite lays down the two-rig city the degrade reload tests
// reload: city.toml plus its site bindings, at revision aValue of the
// city-scoped agent's provider env.
func writeTwoRigCityAndSite(t *testing.T, cityPath, qcorePath, t3codePath, aValue string) {
	t.Helper()
	for _, dir := range []string{qcorePath, t3codePath, filepath.Dir(config.SiteBindingPath(cityPath))} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %q: %v", dir, err)
		}
	}
	if err := os.WriteFile(config.SiteBindingPath(cityPath), twoRigSiteTOML(qcorePath, t3codePath), 0o644); err != nil {
		t.Fatalf("write site binding: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), twoRigCityTOML(aValue), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

// cityAgentEnvA returns the value of the city-scoped agent's env var A in cfg
// and whether the agent and the key were found.
func cityAgentEnvA(cfg *config.City) (string, bool) {
	if cfg == nil {
		return "", false
	}
	for _, a := range cfg.Agents {
		if a.Name != "city-agent" {
			continue
		}
		v, ok := a.Env["A"]
		return v, ok
	}
	return "", false
}

// stubControllerRigStoreOpener swaps the controller's rig-store factory seam
// for in-memory stores, the way stubManagedDoltStoreOpeners does for the
// city and sweep stores, so the harness's own store opens — and any rebuild
// a reload triggers — never reach the exec provider under test. It returns
// the live log of scope roots the seam was asked to open.
func stubControllerRigStoreOpener(t *testing.T) *[]string {
	t.Helper()
	var opened []string
	prev := controllerStateOpenRigStoreAtForCity
	controllerStateOpenRigStoreAtForCity = func(_ context.Context, opts beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		opened = append(opened, opts.ScopeRoot)
		return beads.StoreOpenResult{Store: beads.NewMemStore()}, nil
	}
	t.Cleanup(func() { controllerStateOpenRigStoreAtForCity = prev })
	return &opened
}

// newTwoRigReloadRuntime builds the reload harness around a two-rig city: a
// CityRuntime plus a hand-built controller state, with every real store
// opener stubbed so the only provider traffic is the exec spy's lifecycle
// ops. It returns the runtime, its controller state, and the rig-store
// opener's scope-root log.
func newTwoRigReloadRuntime(t *testing.T, cityPath string, cfg *config.City, stdout, stderr *bytes.Buffer) (*CityRuntime, *controllerState, *[]string) {
	t.Helper()
	stubManagedDoltStoreOpeners(t)
	opened := stubControllerRigStoreOpener(t)
	sp := runtime.NewFake()
	tomlPath := filepath.Join(cityPath, "city.toml")
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:  cityPath,
		CityName:  "test-city",
		TomlPath:  tomlPath,
		LogPrefix: "gc reload",
		Cfg:       cfg,
		SP:        sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.Discard,
		Stdout: stdout,
		Stderr: stderr,
	})
	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = beads.NewMemStore()
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()
	return cr, cs, opened
}

// TestCityRuntimeReloadAppliesCityScopedProviderEnvWhenOneRigBeadsInitFails
// pins the desired degrade behavior of config reload when exactly one rig's
// bead store cannot be initialized: a change that touches only a city-scoped
// agent's provider env — no rig store is involved — must still be applied to
// the city, with the failed rig reported by name as a warning rather than
// refusing the whole reload with "(keeping old config)".
//
// The failure is injected at the per-scope exec provider boundary (the spy
// from city_start_degrade_test.go, wired through GC_BEADS) so the REAL
// cityRuntimeStartBeadsLifecycle runs on the reload path: a per-rig degrade
// implemented inside startBeadsLifecycle is exercised, not bypassed. The
// provider error is the incident's shape: the bd provider's data-safety
// refusal for one rig while the city scope and the other rig are healthy.
func TestCityRuntimeReloadAppliesCityScopedProviderEnvWhenOneRigBeadsInitFails(t *testing.T) {
	cityPath, qcorePath, t3codePath, logFile := newTwoRigDegradeCity(t, degradeFailQcore)
	writeTwoRigCityAndSite(t, cityPath, qcorePath, t3codePath, "1")
	tomlPath := filepath.Join(cityPath, "city.toml")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	// config.Load skips the site-binding overlay that the reload path applies;
	// apply it here so the booted config carries the same rig paths.
	siteWarnings, err := config.ApplySiteBindings(osFS{}, cityPath, cfg)
	if err != nil {
		t.Fatalf("apply site bindings: %v", err)
	}
	if len(siteWarnings) != 0 {
		t.Fatalf("site binding warnings = %v, want none", siteWarnings)
	}
	for name, want := range map[string]string{"qcore": qcorePath, "t3code": t3codePath} {
		found := false
		for _, r := range cfg.Rigs {
			if r.Name == name {
				found = true
				if r.Path != want {
					t.Fatalf("precondition: rig %q path = %q, want %q", name, r.Path, want)
				}
			}
		}
		if !found {
			t.Fatalf("precondition: rig %q not declared", name)
		}
	}
	if got, ok := cityAgentEnvA(cfg); !ok || got != "1" {
		t.Fatalf("precondition: city agent env A = %q (present=%v), want \"1\"", got, ok)
	}
	var stdout, stderr bytes.Buffer
	cr, _, _ := newTwoRigReloadRuntime(t, cityPath, cfg, &stdout, &stderr)
	oldRev := cr.configRev

	// The only change: the city-scoped agent's provider env A goes 1 → 2.
	writeTwoRigCityAndSite(t, cityPath, qcorePath, t3codePath, "2")
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceManual)

	ops := readSpyOps(t, logFile)
	scopes := recordedInitScopes(ops)
	if !initScopeRecorded(scopes, cityPath) {
		t.Fatalf("the exec provider was never asked to init the city scope %q on the reload path; ops=%v reply=%+v stderr=%q", cityPath, spyOpSummaries(ops), reply, stderr.String())
	}
	if reply.Outcome == reloadOutcomeFailed {
		got, _ := cityAgentEnvA(cr.cfg)
		t.Fatalf(`reload refused for the whole city because rig "qcore" beads init failed: outcome=%q err=%q; the city-scoped agent's provider env (A=%q) was not applied although it touches no rig store; spy init scopes=%v`,
			reply.Outcome, reply.Error, got, scopes)
	}
	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeApplied)
	}
	if reply.Error != "" {
		t.Fatalf("reply.Error = %q, want empty", reply.Error)
	}
	if !warningsContain(reply.Warnings, "qcore") {
		t.Fatalf("reply.Warnings = %v, want the failed rig reported by name (qcore)", reply.Warnings)
	}
	if !warningsContain(reply.Warnings, managedDoltUnreachableFragment) {
		t.Fatalf("reply.Warnings = %v, want the provider's own refusal carried into the warning", reply.Warnings)
	}
	if got, ok := cityAgentEnvA(cr.cfg); !ok || got != "2" {
		t.Fatalf("city agent env A after reload = %q (present=%v), want \"2\"", got, ok)
	}
	if cr.configRev == oldRev {
		t.Fatalf("configRev = %q, want new revision", cr.configRev)
	}
	if lastProviderName != "fake" {
		t.Fatalf("lastProviderName = %q, want fake", lastProviderName)
	}
	if !strings.Contains(stdout.String(), "Config reloaded:") {
		t.Fatalf("stdout = %q, want reload success message", stdout.String())
	}
	if strings.Contains(stderr.String(), "keeping old config") {
		t.Fatalf("stderr = %q, want no whole-city reload refusal", stderr.String())
	}
}

// countScopeOpens counts how many times the opener log names scopeRoot.
func countScopeOpens(opened *[]string, scopeRoot string) int {
	n := 0
	for _, root := range *opened {
		if root == scopeRoot {
			n++
		}
	}
	return n
}

// TestCityRuntimeReloadKeepsAnUnservedRigsStoreHandle pins the store side of
// the reload degrade: the rig the lifecycle could not serve keeps the store
// handle the controller already holds, and is not re-opened. Its scope was
// left untouched on disk (no metadata was materialized for it), so a rebuild
// would neither find better data nor serve the rig — only drop the working
// handle and re-run the provider op the refusal just came from.
func TestCityRuntimeReloadKeepsAnUnservedRigsStoreHandle(t *testing.T) {
	cityPath, qcorePath, t3codePath, _ := newTwoRigDegradeCity(t, degradeFailQcore)
	writeTwoRigCityAndSite(t, cityPath, qcorePath, t3codePath, "1")

	cfg, err := config.Load(osFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if _, err := config.ApplySiteBindings(osFS{}, cityPath, cfg); err != nil {
		t.Fatalf("apply site bindings: %v", err)
	}
	var stdout, stderr bytes.Buffer
	cr, cs, opened := newTwoRigReloadRuntime(t, cityPath, cfg, &stdout, &stderr)

	qcoreStore := cs.beadStores["qcore"]
	if qcoreStore == nil {
		t.Fatal("precondition: controller state holds no store for rig qcore")
	}
	qcoreScope := resolveStoreScopeRoot(cityPath, qcorePath)
	opensBefore := countScopeOpens(opened, qcoreScope)

	writeTwoRigCityAndSite(t, cityPath, qcorePath, t3codePath, "2")
	lastProviderName := "fake"
	reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceManual)

	if reply.Outcome != reloadOutcomeApplied {
		t.Fatalf("reply.Outcome = %q (err=%q), want %q; stderr=%q", reply.Outcome, reply.Error, reloadOutcomeApplied, stderr.String())
	}
	if !warningsContain(reply.Warnings, "qcore") {
		t.Fatalf("reply.Warnings = %v, want the failed rig reported by name (qcore)", reply.Warnings)
	}
	if got := cs.beadStores["qcore"]; got == nil || got != qcoreStore {
		t.Fatal("the unserved rig's store handle was replaced by the reload; the untouched scope must keep the handle the controller already holds")
	}
	if n := countScopeOpens(opened, qcoreScope); n != opensBefore {
		t.Fatalf("rig store opener ran %d time(s) for qcore's scope across the reload, want the %d from construction (no re-open of the unserved rig)", n, opensBefore)
	}
}
