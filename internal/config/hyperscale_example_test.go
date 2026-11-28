package config

import (
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/fsys"
)

// TestShippedHyperscaleCityLoads requires the real shipped demo to compose
// without unknown-field diagnostics, before init can rewrite its config.
func TestShippedHyperscaleCityLoads(t *testing.T) {
	setupBundledImportTest(t)
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	repoRoot := bazeltest.OverrideRoot()
	if repoRoot == "" {
		repoRoot = filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
	}
	exampleDir := filepath.Join(repoRoot, "examples", "hyperscale")
	cityPath := filepath.Join(exampleDir, "city.toml")

	cfg, prov, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("LoadWithIncludes(%s): %v", cityPath, err)
	}
	for _, warning := range prov.Warnings {
		if strings.Contains(warning, "unknown field") {
			t.Errorf("shipped hyperscale config has an unsupported key: %s", warning)
		}
	}
	providerBase := cfg.Providers["claude"].Base
	if cfg.Workspace.Provider != "claude" || providerBase == nil || *providerBase != "builtin:claude" {
		t.Errorf("demo provider = %q (%+v), want claude based on builtin:claude",
			cfg.Workspace.Provider, cfg.Providers["claude"])
	}
	if got, want := cfg.PackDirByName("hyperscale"), filepath.Join(exampleDir, "packs", "hyperscale"); got != want {
		t.Errorf("hyperscale pack directory = %q, want %q", got, want)
	}
	if got := cfg.EffectiveStorage(); !got.Equal(defaultStorageConfig()) {
		t.Errorf("demo storage = %+v, want the default single-store configuration", got)
	}
	if cfg.Session.Provider != "k8s" {
		t.Errorf("session provider = %q, want k8s", cfg.Session.Provider)
	}
	wantK8s := K8sConfig{
		Namespace:  "gc",
		CPURequest: "50m",
		MemRequest: "128Mi",
		CPULimit:   "200m",
		MemLimit:   "256Mi",
		Prebaked:   true,
	}
	if !reflect.DeepEqual(cfg.Session.K8s, wantK8s) {
		t.Errorf("demo k8s settings = %+v, want %+v", cfg.Session.K8s, wantK8s)
	}
}

// TestHyperscaleWorkspaceIsolationRejected keeps unsupported keys visible on
// load and refuses the config rewrite that would silently discard them.
func TestHyperscaleWorkspaceIsolationRejected(t *testing.T) {
	_, cityDir := setupBundledImportTest(t)
	writeTestFile(t, cityDir, "city.toml", `[workspace]
name = "hyperscale"
isolation = "none"
`)
	cityPath := filepath.Join(cityDir, "city.toml")
	_, prov, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("LoadWithIncludes(%s): %v", cityPath, err)
	}
	warnings := strings.Join(prov.Warnings, "\n")
	for _, want := range []string{cityPath, `unknown field "workspace.isolation"`} {
		if !strings.Contains(warnings, want) {
			t.Errorf("LoadWithIncludes warnings = %v, want %q", prov.Warnings, want)
		}
	}
	err = GuardCityRewriteKeyLoss(fsys.OSFS{}, cityPath)
	if err == nil {
		t.Fatal("GuardCityRewriteKeyLoss accepted unsupported workspace.isolation")
	}
	for _, want := range []string{cityPath, "workspace.isolation"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("GuardCityRewriteKeyLoss error = %v, want %q", err, want)
		}
	}
}
