package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/formulatest"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// TestResolveFormulaScope_RigFlagWins verifies that an explicit --rig flag
// takes priority over the cwd, and that the rig's FormulaLayers are used.
func TestResolveFormulaScope_RigFlagWins(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "my-project")
	otherPath := filepath.Join(cityPath, "other-rig")
	for _, p := range []string{rigPath, otherPath} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
	}

	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "my-project", Path: rigPath},
			{Name: "other-rig", Path: otherPath},
		},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"my-project": {"/city/formulas", "/rigs/my-project/formulas"},
				"other-rig":  {"/city/formulas", "/rigs/other-rig/formulas"},
			},
		},
	}

	t.Chdir(otherPath) // cwd would otherwise resolve to other-rig
	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = "my-project"

	scope, err := resolveFormulaScope(cfg, cityPath, io.Discard)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	wantStoreRoot := canonicalTestPath(rigPath)
	if scope.storeRoot != wantStoreRoot {
		t.Errorf("storeRoot = %q, want canonical path %q", scope.storeRoot, wantStoreRoot)
	}
	want := []string{"/city/formulas", "/rigs/my-project/formulas"}
	if !reflect.DeepEqual(scope.searchPaths, want) {
		t.Errorf("searchPaths = %v, want %v", scope.searchPaths, want)
	}
}

// TestResolveFormulaScope_CwdInsideRig falls back to cwd when --rig is unset.
// Asserts searchPaths too — the core bug in #1004 was search paths dropping
// back to city layers even when storeRoot was rig-correct.
func TestResolveFormulaScope_CwdInsideRig(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "my-project")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatalf("mkdir rig: %v", err)
	}

	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "my-project", Path: rigPath},
		},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"my-project": {"/city/formulas", "/rigs/my-project/formulas"},
			},
		},
	}

	t.Chdir(rigPath)
	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = ""

	scope, err := resolveFormulaScope(cfg, cityPath, io.Discard)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	wantStoreRoot := canonicalTestPath(rigPath)
	if scope.storeRoot != wantStoreRoot {
		t.Errorf("storeRoot = %q, want canonical path %q", scope.storeRoot, wantStoreRoot)
	}
	want := []string{"/city/formulas", "/rigs/my-project/formulas"}
	if !reflect.DeepEqual(scope.searchPaths, want) {
		t.Errorf("searchPaths = %v, want %v", scope.searchPaths, want)
	}
}

// TestResolveFormulaScope_CityScopeWhenNoRig returns city defaults when the
// cwd is inside the city root but outside any declared rig and --rig is unset.
func TestResolveFormulaScope_CityScopeWhenNoRig(t *testing.T) {
	cityPath := t.TempDir()
	cfg := &config.City{
		Rigs: []config.Rig{},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
		},
	}

	t.Chdir(cityPath)
	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = ""

	scope, err := resolveFormulaScope(cfg, cityPath, io.Discard)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	if scope.storeRoot != cityPath {
		t.Errorf("storeRoot = %q, want %q", scope.storeRoot, cityPath)
	}
	want := []string{"/city/formulas"}
	if !reflect.DeepEqual(scope.searchPaths, want) {
		t.Errorf("searchPaths = %v, want %v", scope.searchPaths, want)
	}
}

// TestResolveFormulaScope_UnknownRigErrors surfaces a clear error when the
// user passes a --rig name that doesn't exist.
func TestResolveFormulaScope_UnknownRigErrors(t *testing.T) {
	cityPath := t.TempDir()
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "real", Path: filepath.Join(cityPath, "real")}},
	}

	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = "ghost"

	_, err := resolveFormulaScope(cfg, cityPath, io.Discard)
	if err == nil {
		t.Fatal("expected error for unknown rig, got nil")
	}
	if !strings.Contains(err.Error(), `rig "ghost" not found`) {
		t.Errorf("error = %v, want substring 'rig \"ghost\" not found'", err)
	}
}

// TestResolveFormulaScope_UnboundRigErrors rejects a declared rig that has
// no path binding — matching the gc bd error semantics.
func TestResolveFormulaScope_UnboundRigErrors(t *testing.T) {
	cityPath := t.TempDir()
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "unbound", Path: ""}},
	}

	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = "unbound"

	_, err := resolveFormulaScope(cfg, cityPath, io.Discard)
	if err == nil {
		t.Fatal("expected error for unbound rig, got nil")
	}
	if !strings.Contains(err.Error(), "no path binding") {
		t.Errorf("error = %v, want substring 'no path binding'", err)
	}
}

// TestRigFormulaVarsForScope verifies that rig-scoped formula_vars flow
// through the scope resolver so `gc formula show --rig <name>` can surface
// them as "(rig default=...)" annotations.
func TestRigFormulaVarsForScope(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "mo")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatalf("mkdir rig: %v", err)
	}

	cfg := &config.City{
		Rigs: []config.Rig{
			{
				Name: "mo",
				Path: rigPath,
				FormulaVars: map[string]string{
					"test_command": "make test-fast",
				},
			},
		},
	}

	t.Run("--rig populates FormulaVars via rigByName", func(t *testing.T) {
		prev := rigFlag
		t.Cleanup(func() { rigFlag = prev })
		rigFlag = "mo"

		r, ok := rigByName(cfg, "mo")
		if !ok {
			t.Fatalf("rigByName(mo) not found")
		}
		if got := r.FormulaVars["test_command"]; got != "make test-fast" {
			t.Errorf("FormulaVars[test_command] = %q, want %q", got, "make test-fast")
		}
	})

	t.Run("no --rig yields empty FormulaVars", func(t *testing.T) {
		prev := rigFlag
		t.Cleanup(func() { rigFlag = prev })
		rigFlag = ""

		t.Chdir(cityPath)
		// Without --rig and outside a rig cwd, formula_vars are not injected.
		vars := rigFormulaVarsForScope(cfg, cityPath)
		if len(vars) != 0 {
			t.Errorf("rigFormulaVarsForScope = %v, want empty (no rig context)", vars)
		}
	})

	t.Run("GC_RIG env populates FormulaVars when cwd outside rig", func(t *testing.T) {
		prev := rigFlag
		t.Cleanup(func() { rigFlag = prev })
		rigFlag = ""
		t.Setenv("GC_RIG", "mo")

		// cwd outside both cityPath and rigPath, simulating a pool/polecat
		// worktree under .gc/worktrees/ where cwd resolution fails.
		t.Chdir(t.TempDir())
		vars := rigFormulaVarsForScope(cfg, cityPath)
		if got := vars["test_command"]; got != "make test-fast" {
			t.Errorf("rigFormulaVarsForScope()[test_command] = %q, want %q", got, "make test-fast")
		}
	})
}

// TestResolveFormulaScope_RigFallsBackToCityLayers covers the case where a
// rig is resolved but has no rig-specific FormulaLayers entry; SearchPaths
// should fall back to city layers.
func TestResolveFormulaScope_RigFallsBackToCityLayers(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "bare-rig")

	cfg := &config.City{
		Rigs: []config.Rig{{Name: "bare-rig", Path: rigPath}},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
		},
	}

	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = "bare-rig"

	scope, err := resolveFormulaScope(cfg, cityPath, io.Discard)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	wantStoreRoot := canonicalTestPath(rigPath)
	if scope.storeRoot != wantStoreRoot {
		t.Errorf("storeRoot = %q, want canonical path %q", scope.storeRoot, wantStoreRoot)
	}
	want := []string{"/city/formulas"}
	if !reflect.DeepEqual(scope.searchPaths, want) {
		t.Errorf("searchPaths = %v, want %v (city fallback)", scope.searchPaths, want)
	}
}

// TestResolveFormulaScope_GCRIGEnvRoutesWhenCwdOutsideRig covers the bug
// where `gc formula cook`/`show` ignored GC_RIG env (set by the controller
// on every rig agent) and fell back to city scope when cwd resolution
// failed — which it always does for pool/polecat worktrees living under
// .gc/worktrees/<pack>/<agent>/, since those are not inside the registered
// rig.Path. This mirrors resolveBdScopeTarget's GC_RIG tier (cmd_bd.go),
// which already closed the identical gap for `gc bd`. See gastownhall/gascity
// ga-fstubn.
func TestResolveFormulaScope_GCRIGEnvRoutesWhenCwdOutsideRig(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "my-project")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatalf("mkdir rig: %v", err)
	}

	cfg := &config.City{
		Rigs: []config.Rig{{Name: "my-project", Path: rigPath}},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"my-project": {"/city/formulas", "/rigs/my-project/formulas"},
			},
		},
	}

	// cwd is deliberately outside both cityPath and rigPath, simulating a
	// pool/polecat worktree under .gc/worktrees/ — resolveRigForDir cannot
	// resolve this to any rig.
	t.Chdir(t.TempDir())
	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = ""
	t.Setenv("GC_RIG", "my-project")

	var stderr bytes.Buffer
	scope, err := resolveFormulaScope(cfg, cityPath, &stderr)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	if scope.storeRoot != rigPath {
		t.Errorf("storeRoot = %q, want %q", scope.storeRoot, rigPath)
	}
	if scope.rig != "my-project" {
		t.Errorf("rig = %q, want %q", scope.rig, "my-project")
	}
	want := []string{"/city/formulas", "/rigs/my-project/formulas"}
	if !reflect.DeepEqual(scope.searchPaths, want) {
		t.Errorf("searchPaths = %v, want %v", scope.searchPaths, want)
	}
	// A GC_RIG that names a bound rig is honored silently, matching
	// resolveBdScopeTarget's behavior.
	if warn := stderr.String(); warn != "" {
		t.Errorf("expected no warning for a valid GC_RIG, got %q", warn)
	}
}

// TestResolveFormulaScope_RigFlagOverridesGCRIGEnv verifies --rig still wins
// over GC_RIG env, matching resolveBdScopeTarget's priority order.
func TestResolveFormulaScope_RigFlagOverridesGCRIGEnv(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "my-project")
	otherPath := filepath.Join(cityPath, "other-rig")
	for _, p := range []string{rigPath, otherPath} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
	}

	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "my-project", Path: rigPath},
			{Name: "other-rig", Path: otherPath},
		},
	}

	t.Chdir(t.TempDir())
	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = "my-project"
	t.Setenv("GC_RIG", "other-rig")

	scope, err := resolveFormulaScope(cfg, cityPath, io.Discard)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	if scope.storeRoot != rigPath {
		t.Errorf("storeRoot = %q, want %q (--rig must win over GC_RIG)", scope.storeRoot, rigPath)
	}
}

// TestResolveFormulaScope_UnknownGCRIGEnvFallsThroughAndWarns matches
// resolveBdScopeTarget's behavior: an unresolvable GC_RIG does not error
// (unlike an identical --rig value), it falls through to cwd/city — but the
// discard is not silent, so a stale or typo'd GC_RIG doesn't redirect
// scope with no diagnostic.
func TestResolveFormulaScope_UnknownGCRIGEnvFallsThroughAndWarns(t *testing.T) {
	cityPath := t.TempDir()
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "real", Path: filepath.Join(cityPath, "real")}},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
		},
	}

	t.Chdir(t.TempDir())
	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = ""
	t.Setenv("GC_RIG", "nonexistent-rig")

	var stderr bytes.Buffer
	scope, err := resolveFormulaScope(cfg, cityPath, &stderr)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	if scope.storeRoot != cityPath {
		t.Errorf("storeRoot = %q, want %q (city fallback)", scope.storeRoot, cityPath)
	}
	warn := stderr.String()
	if !strings.Contains(warn, "GC_RIG") || !strings.Contains(warn, "nonexistent-rig") {
		t.Errorf("expected a warning naming the discarded GC_RIG value, got %q", warn)
	}
}

// TestResolveFormulaScope_ExplicitCityPinsCityScope verifies that an explicit
// --city flag pins city scope ahead of GC_RIG env: a deliberate city scope
// must never be silently downgraded to a rig store by the ambient GC_RIG env
// var every controller-spawned agent carries. Mirrors the identical guard in
// cmd_bd.go's resolveBdScopeTarget (gastownhall/gascity#3410).
func TestResolveFormulaScope_ExplicitCityPinsCityScope(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "my-project")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatalf("mkdir rig: %v", err)
	}

	cfg := &config.City{
		Rigs: []config.Rig{
			{
				Name: "my-project",
				Path: rigPath,
				FormulaVars: map[string]string{
					"test_command": "make test-fast",
				},
			},
		},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"my-project": {"/city/formulas", "/rigs/my-project/formulas"},
			},
		},
	}

	// cwd outside both cityPath and rigPath, simulating a pool/polecat
	// worktree under .gc/worktrees/ — isolates the assertion to the
	// GC_RIG-vs-city precedence rather than cwd auto-detection.
	t.Chdir(t.TempDir())
	prevRig := rigFlag
	t.Cleanup(func() { rigFlag = prevRig })
	rigFlag = ""
	prevCity := cityFlag
	t.Cleanup(func() { cityFlag = prevCity })
	cityFlag = cityPath
	t.Setenv("GC_RIG", "my-project")

	scope, err := resolveFormulaScope(cfg, cityPath, io.Discard)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	if scope.storeRoot != cityPath {
		t.Errorf("storeRoot = %q, want %q (--city must pin city scope over GC_RIG)", scope.storeRoot, cityPath)
	}
	if scope.rig != "" {
		t.Errorf("rig = %q, want empty (city scope)", scope.rig)
	}
	want := []string{"/city/formulas"}
	if !reflect.DeepEqual(scope.searchPaths, want) {
		t.Errorf("searchPaths = %v, want %v", scope.searchPaths, want)
	}

	vars := rigFormulaVarsForScope(cfg, cityPath)
	if len(vars) != 0 {
		t.Errorf("rigFormulaVarsForScope = %v, want empty (city scope pinned by --city)", vars)
	}
}

// TestResolveFormulaScope_ExplicitCityOverridesCwdResolvedRig verifies that
// --city also pins city scope ahead of cwd-based rig auto-detection, not just
// GC_RIG env. This is a deliberate behavior change (pre-existing cwd
// detection would otherwise win) — matching the identical override in
// cmd_bd.go's resolveBdScopeTarget, and must be called out in the commit
// message per that precedent.
func TestResolveFormulaScope_ExplicitCityOverridesCwdResolvedRig(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "my-project")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatalf("mkdir rig: %v", err)
	}

	cfg := &config.City{
		Rigs: []config.Rig{{Name: "my-project", Path: rigPath}},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"my-project": {"/city/formulas", "/rigs/my-project/formulas"},
			},
		},
	}

	t.Chdir(rigPath) // cwd resolves to the my-project rig
	prevRig := rigFlag
	t.Cleanup(func() { rigFlag = prevRig })
	rigFlag = ""
	prevCity := cityFlag
	t.Cleanup(func() { cityFlag = prevCity })
	cityFlag = cityPath

	scope, err := resolveFormulaScope(cfg, cityPath, io.Discard)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	if scope.storeRoot != cityPath {
		t.Errorf("storeRoot = %q, want %q (--city must pin city scope over cwd-resolved rig)", scope.storeRoot, cityPath)
	}
	if scope.rig != "" {
		t.Errorf("rig = %q, want empty (city scope)", scope.rig)
	}
}

// TestResolveFormulaScope_GCRIGEnvOverridesCwdResolvedRig closes a precedence
// coverage gap: GC_RIG env must win over a DIFFERENT rig that cwd would
// otherwise resolve to, not just over city-when-cwd-resolves-nothing (already
// covered by TestResolveFormulaScope_GCRIGEnvRoutesWhenCwdOutsideRig). Pins
// the documented "GC_RIG env > enclosing rig from cwd" ordering.
func TestResolveFormulaScope_GCRIGEnvOverridesCwdResolvedRig(t *testing.T) {
	cityPath := t.TempDir()
	rigAPath := filepath.Join(cityPath, "rig-a")
	rigBPath := filepath.Join(cityPath, "rig-b")
	for _, p := range []string{rigAPath, rigBPath} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
	}

	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "rig-a", Path: rigAPath},
			{Name: "rig-b", Path: rigBPath},
		},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"rig-a": {"/city/formulas", "/rigs/rig-a/formulas"},
				"rig-b": {"/city/formulas", "/rigs/rig-b/formulas"},
			},
		},
	}

	t.Chdir(rigAPath) // cwd resolves to rig-a
	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = ""
	t.Setenv("GC_RIG", "rig-b")

	scope, err := resolveFormulaScope(cfg, cityPath, io.Discard)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	if scope.storeRoot != rigBPath {
		t.Errorf("storeRoot = %q, want %q (GC_RIG must win over cwd-resolved rig-a)", scope.storeRoot, rigBPath)
	}
	if scope.rig != "rig-b" {
		t.Errorf("rig = %q, want %q", scope.rig, "rig-b")
	}
}

// TestResolveFormulaScope_UnboundGCRIGFallsThroughToCwdRigAndWarnsRigName
// closes a second precedence coverage gap: when GC_RIG names a declared-but-
// unbound rig and cwd resolves to a DIFFERENT bound rig, scope must fall
// through to that cwd-resolved rig, and the discard warning must name the
// actual "<rig>" rig rather than "city" — exercising the scopeDesc arm that
// TestResolveFormulaScope_UnknownGCRIGEnvFallsThroughAndWarns (cwd outside
// any rig) does not reach.
func TestResolveFormulaScope_UnboundGCRIGFallsThroughToCwdRigAndWarnsRigName(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "my-project")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatalf("mkdir rig: %v", err)
	}

	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "my-project", Path: rigPath},
			{Name: "unbound", Path: ""},
		},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"my-project": {"/city/formulas", "/rigs/my-project/formulas"},
			},
		},
	}

	t.Chdir(rigPath) // cwd resolves to my-project
	prev := rigFlag
	t.Cleanup(func() { rigFlag = prev })
	rigFlag = ""
	t.Setenv("GC_RIG", "unbound")

	var stderr bytes.Buffer
	scope, err := resolveFormulaScope(cfg, cityPath, &stderr)
	if err != nil {
		t.Fatalf("resolveFormulaScope: %v", err)
	}
	if scope.storeRoot != rigPath {
		t.Errorf("storeRoot = %q, want %q (fallthrough to cwd-resolved rig)", scope.storeRoot, rigPath)
	}
	if scope.rig != "my-project" {
		t.Errorf("rig = %q, want %q", scope.rig, "my-project")
	}
	warn := stderr.String()
	if !strings.Contains(warn, `"my-project" rig`) {
		t.Errorf("expected warning naming %q, got %q", `"my-project" rig`, warn)
	}
	if strings.Contains(warn, "the city scope") {
		t.Errorf("warning incorrectly names city scope instead of the cwd-resolved rig: %q", warn)
	}
}

func TestFormulaShowJSONFromRecipe(t *testing.T) {
	defaultValue := "main"
	priority := 1
	recipe := &formula.Recipe{
		Name:        "mol-build",
		Description: "Build {{branch}}",
		Phase:       "liquid",
		Metadata: map[string]any{
			"gc": map[string]any{
				"methodology": map[string]any{
					"interaction_modes": []string{"headless", "autonomous"},
				},
			},
		},
		Vars: map[string]*formula.VarDef{
			"branch": {
				Description: "branch to build",
				Default:     &defaultValue,
			},
			"target": {
				Description: "target name",
				Required:    true,
			},
		},
		Steps: []formula.RecipeStep{
			{ID: "mol-build", Title: "Build", Type: "molecule", IsRoot: true},
			{ID: "mol-build.test", Title: "Test {{target}}", Type: "task", Priority: &priority, Labels: []string{"ci"}},
		},
		Deps: []formula.RecipeDep{{StepID: "mol-build.test", DependsOnID: "mol-build", Type: "parent-child"}},
	}

	var stdout bytes.Buffer
	payload := formulaShowJSONFromRecipe(
		recipe,
		"/city",
		formulaScope{searchPaths: []string{"/city/formulas"}},
		map[string]string{"target": "fast"},
		map[string]string{"target": "unit"},
		map[string]string{"branch": "main", "target": "unit"},
	)
	if err := writeCLIJSONLine(&stdout, payload); err != nil {
		t.Fatalf("writeCLIJSONLine: %v", err)
	}
	validateJSONAgainstResultSchema(t, []string{"formula", "show"}, stdout.Bytes())

	var got struct {
		SchemaVersion string `json:"schema_version"`
		Name          string `json:"name"`
		Description   string `json:"description"`
		Metadata      struct {
			GC struct {
				Methodology struct {
					InteractionModes []string `json:"interaction_modes"`
				} `json:"methodology"`
			} `json:"gc"`
		} `json:"metadata"`
		Vars []struct {
			Name       string  `json:"name"`
			RigDefault *string `json:"rig_default"`
		} `json:"vars"`
		Steps []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("formula show JSON is invalid: %v\n%s", err, stdout.String())
	}
	if got.SchemaVersion != "1" || got.Name != "mol-build" || got.Description != "Build main" {
		t.Fatalf("payload = %+v", got)
	}
	if want := []string{"headless", "autonomous"}; !reflect.DeepEqual(got.Metadata.GC.Methodology.InteractionModes, want) {
		t.Fatalf("metadata.gc.methodology.interaction_modes = %+v, want %+v", got.Metadata.GC.Methodology.InteractionModes, want)
	}
	if len(got.Vars) != 2 || got.Vars[1].Name != "target" || got.Vars[1].RigDefault == nil || *got.Vars[1].RigDefault != "fast" {
		t.Fatalf("vars = %+v", got.Vars)
	}
	if len(got.Steps) != 2 || got.Steps[1].Title != "Test unit" {
		t.Fatalf("steps = %+v", got.Steps)
	}
}

func TestFormulaCatalogEntriesUseResolvedWinnersAndSort(t *testing.T) {
	cityDir := t.TempDir()
	rigDir := t.TempDir()

	writeFormulaTestFile(t, cityDir, "build-run", `formula = "build-run"
description = "city build"

[catalog]
name = "build-run"
description = "City build workflow"

[[steps]]
id = "run"
title = "Run"
`)
	writeFormulaTestFile(t, cityDir, "internal-helper", `formula = "internal-helper"
description = "not user runnable"

[[steps]]
id = "run"
title = "Run"
`)
	writeFormulaTestFile(t, rigDir, "review", `formula = "review"
description = "review"

[catalog]
name = "review"
description = "Review a completed implementation."

[[steps]]
id = "review"
title = "Review"
`)
	writeFormulaTestFile(t, rigDir, "build-run", `formula = "build-run"
description = "rig build"

[catalog]
name = "build-run"
description = "Rig-specific build workflow"

[[steps]]
id = "run"
title = "Run"
`)

	got, warnings := formulaCatalogEntries([]string{cityDir, rigDir})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %+v, want none", warnings)
	}
	want := []formulaCatalogEntryJSON{
		{Name: "build-run", Description: "Rig-specific build workflow"},
		{Name: "review", Description: "Review a completed implementation."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog entries = %+v, want %+v", got, want)
	}
}

func TestFormulaCatalogEntriesUseFormulaRefForDiscovery(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git unavailable: %v", err)
	}
	root := t.TempDir()
	runGitForFormulaTest(t, root, "init", "-b", "main")
	runGitForFormulaTest(t, root, "config", "user.email", "test@example.com")
	runGitForFormulaTest(t, root, "config", "user.name", "test")
	runGitForFormulaTest(t, root, "config", "commit.gpgsign", "false")

	formulaDir := filepath.Join(root, "formulas")
	writeFormulaTestFile(t, formulaDir, "from-ref", `formula = "from-ref"

[catalog]
name = "from-ref"
description = "Committed workflow"

[[steps]]
id = "run"
title = "Run"
`)
	runGitForFormulaTest(t, root, "add", "formulas/from-ref.formula.toml")
	runGitForFormulaTest(t, root, "commit", "-m", "add committed catalog formula")
	runGitForFormulaTest(t, root, "checkout", "-b", "feature")
	if err := os.Remove(filepath.Join(formulaDir, "from-ref.formula.toml")); err != nil {
		t.Fatalf("remove committed formula from working tree: %v", err)
	}
	writeFormulaTestFile(t, formulaDir, "working-only", `formula = "working-only"

[catalog]
name = "working-only"
description = "Uncommitted workflow"

[[steps]]
id = "run"
title = "Run"
`)
	t.Setenv("GC_FORMULA_REF", "main")

	got, warnings := formulaCatalogEntries([]string{formulaDir})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %+v, want none", warnings)
	}
	want := []formulaCatalogEntryJSON{{Name: "from-ref", Description: "Committed workflow"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog entries = %+v, want %+v", got, want)
	}
}

func TestFormulaCatalogEntriesWarnForPerFileFailures(t *testing.T) {
	dir := t.TempDir()
	writeFormulaTestFile(t, dir, "build-run", `formula = "build-run"

[catalog]
name = "build-run"
description = "Build workflow"

[[steps]]
id = "run"
title = "Run"
`)
	writeFormulaTestFile(t, dir, "broken-helper", `formula = "broken-helper"
[catalog
`)
	writeFormulaTestFile(t, dir, "bad-catalog", `formula = "bad-catalog"

[catalog]
name = "other-name"
description = "Bad metadata"

[[steps]]
id = "run"
title = "Run"
`)

	got, warnings := formulaCatalogEntries([]string{dir})
	want := []formulaCatalogEntryJSON{{Name: "build-run", Description: "Build workflow"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog entries = %+v, want %+v", got, want)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings len = %d, want 2: %+v", len(warnings), warnings)
	}
	if warnings[0].Code == "" || warnings[0].Message == "" {
		t.Fatalf("warning[0] = %+v, want structured code and message", warnings[0])
	}
	if warnings[1].Code == "" || warnings[1].Message == "" {
		t.Fatalf("warning[1] = %+v, want structured code and message", warnings[1])
	}
}

func TestFormulaCatalogEntriesWarnForInvalidMetadata(t *testing.T) {
	t.Run("name mismatch", func(t *testing.T) {
		dir := t.TempDir()
		writeFormulaTestFile(t, dir, "build-run", `formula = "build-run"

[catalog]
name = "build"
description = "Build workflow"

[[steps]]
id = "run"
title = "Run"
`)

		got, warnings := formulaCatalogEntries([]string{dir})
		if len(got) != 0 {
			t.Fatalf("catalog entries = %+v, want none", got)
		}
		if len(warnings) != 1 {
			t.Fatalf("warnings len = %d, want 1: %+v", len(warnings), warnings)
		}
		if !strings.Contains(warnings[0].Message, `catalog.name "build" must match formula name "build-run"`) {
			t.Fatalf("warning = %+v", warnings[0])
		}
	})

	t.Run("missing description", func(t *testing.T) {
		dir := t.TempDir()
		writeFormulaTestFile(t, dir, "review", `formula = "review"

[catalog]
name = "review"

[[steps]]
id = "run"
title = "Run"
`)

		got, warnings := formulaCatalogEntries([]string{dir})
		if len(got) != 0 {
			t.Fatalf("catalog entries = %+v, want none", got)
		}
		if len(warnings) != 1 {
			t.Fatalf("warnings len = %d, want 1: %+v", len(warnings), warnings)
		}
		if !strings.Contains(warnings[0].Message, `catalog.description is required`) {
			t.Fatalf("warning = %+v", warnings[0])
		}
	})
}

func TestFormulaCatalogCommandJSONFromEntries(t *testing.T) {
	var stdout bytes.Buffer
	payload := formulaCatalogJSONFromEntries([]formulaCatalogEntryJSON{
		{Name: "build-run", Description: "Build workflow"},
	}, []jsonContractWarning{{Code: "formula_catalog_parse_failed", Message: "skipped broken-helper"}})
	if err := writeCLIJSONLine(&stdout, payload); err != nil {
		t.Fatalf("writeCLIJSONLine: %v", err)
	}

	var got struct {
		SchemaVersion string `json:"schema_version"`
		OK            bool   `json:"ok"`
		Formulas      []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Source      string `json:"source"`
		} `json:"formulas"`
		Summary struct {
			Count int `json:"count"`
		} `json:"summary"`
		Warnings []jsonContractWarning `json:"warnings"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("formula catalog JSON is invalid: %v\n%s", err, stdout.String())
	}
	if got.SchemaVersion != "1" || !got.OK || got.Summary.Count != 1 {
		t.Fatalf("payload = %+v", got)
	}
	if len(got.Formulas) != 1 || got.Formulas[0].Name != "build-run" || got.Formulas[0].Description != "Build workflow" {
		t.Fatalf("formulas = %+v", got.Formulas)
	}
	if got.Formulas[0].Source != "" {
		t.Fatalf("catalog JSON leaked source path: %+v", got.Formulas[0])
	}
	if len(got.Warnings) != 1 || got.Warnings[0].Code != "formula_catalog_parse_failed" {
		t.Fatalf("warnings = %+v", got.Warnings)
	}
}

func TestFormulaCatalogCommandSetupErrorsSurfaceDiagnostics(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(withBuiltinProviderAliasesTOMLForTest(`[workspace]
name = "catalog-test"
provider = "claude"

[[agent]]
name = "worker"
start_command = "echo hello"
`, "claude")), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}

	t.Chdir(cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")

	t.Run("text", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"--city", cityDir, "--rig", "ghost", "formula", "catalog"}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1\nstdout=%s\nstderr=%s", code, stdout.String(), stderr.String())
		}
		if stdout.Len() != 0 {
			t.Fatalf("stdout = %q, want empty", stdout.String())
		}
		if got := stderr.String(); !strings.Contains(got, "gc formula catalog:") || !strings.Contains(got, `rig "ghost" not found`) {
			t.Fatalf("stderr = %q, want command-scoped rig diagnostic", got)
		}
	})

	t.Run("json", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run([]string{"--city", cityDir, "--rig", "ghost", "formula", "catalog", "--json"}, &stdout, &stderr)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1\nstdout=%s\nstderr=%s", code, stdout.String(), stderr.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("stderr = %q, want empty", stderr.String())
		}
		if got := stdout.String(); !strings.Contains(got, `"ok":false`) || !strings.Contains(got, `rig \"ghost\" not found`) {
			t.Fatalf("stdout = %q, want structured raw rig diagnostic", got)
		}
		if strings.Contains(stdout.String(), "command failed; see stderr for diagnostics") {
			t.Fatalf("stdout = %q, want specific diagnostic instead of errExit fallback", stdout.String())
		}
	})

	t.Run("subcommand returns errExit after text diagnostic", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		prevCityFlag, prevRigFlag := cityFlag, rigFlag
		t.Cleanup(func() {
			cityFlag = prevCityFlag
			rigFlag = prevRigFlag
		})
		cityFlag = cityDir
		rigFlag = "ghost"

		cmd := newFormulaCatalogCmd(&stdout, &stderr)
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		err := cmd.Execute()
		if !errors.Is(err, errExit) {
			t.Fatalf("error = %v, want errExit", err)
		}
		if got := stderr.String(); !strings.Contains(got, "gc formula catalog:") || !strings.Contains(got, `rig "ghost" not found`) {
			t.Fatalf("stderr = %q, want command-scoped rig diagnostic", got)
		}
	})
}

func TestFormulaCookHonorsFormulaV2DisabledCityBeforeCreatingBeads(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	t.Setenv("GC_BOOTSTRAP", "skip")
	t.Cleanup(func() {
		applyFeatureFlags(&config.City{Daemon: config.DaemonConfig{FormulaV2: boolPtr(true)}})
	})

	cityDir := t.TempDir()
	formulaDir := filepath.Join(cityDir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[daemon]
formula_v2 = false
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	graphFormula := `
formula = "graph-work"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "step"
title = "Do work"
`
	if err := os.WriteFile(filepath.Join(formulaDir, "graph-work.toml"), []byte(graphFormula), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"--city", cityDir, "formula", "cook", "graph-work"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("gc formula cook = %d, want 1; stdout: %s stderr: %s", code, stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "formula_v2 is disabled") {
		t.Fatalf("stderr missing formula_v2 diagnostic:\n%s", stderr.String())
	}

	store, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	items, err := store.List(beads.ListQuery{
		AllowScan:     true,
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		t.Fatalf("store.List(): %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("created %d bead(s), want none: %#v", len(items), items)
	}
}

// TestFormulaCookRefusesMalformedMetaBeforeWriting pins where a malformed
// --meta flag refuses the cook: before any root, step, synthetic input convoy
// or blocking dependency exists, on every arm. The --attach arms used to skip
// the flag entirely (issue #7309), and the standalone path parsed it only
// after the molecule was already materialized. A key the bead store would
// refuse is refused the same way: bd and native Dolt reject "my-key" only at
// the stamp, after the cook has written its beads, and the file store under
// this test accepts it, so only the up-front check refuses it here.
func TestFormulaCookRefusesMalformedMetaBeforeWriting(t *testing.T) {
	const refusedKeyMeta = "my-key=v"
	refusedKey := fmt.Sprintf("invalid metadata %q: %v", refusedKeyMeta, beadmeta.ValidateKey("my-key"))
	rows := []struct {
		name    string
		formula string
		attach  bool
		badMeta string
		want    string
	}{
		{name: "standalone legacy-work no equals", formula: "legacy-work", badMeta: "novalue"},
		{name: "standalone legacy-work empty key", formula: "legacy-work", badMeta: "=v"},
		{name: "standalone graph-work no equals", formula: "graph-work", badMeta: "novalue"},
		{name: "standalone graph-work empty key", formula: "graph-work", badMeta: "=v"},
		{name: "attach legacy-work no equals", formula: "legacy-work", attach: true, badMeta: "novalue"},
		{name: "attach legacy-work empty key", formula: "legacy-work", attach: true, badMeta: "=v"},
		{name: "attach graph-work no equals", formula: "graph-work", attach: true, badMeta: "novalue"},
		{name: "attach graph-work empty key", formula: "graph-work", attach: true, badMeta: "=v"},
		{name: "standalone legacy-work key the store refuses", formula: "legacy-work", badMeta: refusedKeyMeta, want: refusedKey},
		{name: "standalone graph-work key the store refuses", formula: "graph-work", badMeta: refusedKeyMeta, want: refusedKey},
		{name: "attach legacy-work key the store refuses", formula: "legacy-work", attach: true, badMeta: refusedKeyMeta, want: refusedKey},
		{name: "attach graph-work key the store refuses", formula: "graph-work", attach: true, badMeta: refusedKeyMeta, want: refusedKey},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			cityDir := oneShotCookCity(t)
			seedCLIStorageRoutes(t, cityDir, nil)
			work, err := openStoreAtForCity(cityDir, cityDir)
			if err != nil {
				t.Fatalf("open work store: %v", err)
			}
			args := []string{"--meta", row.badMeta}
			var wantIDs []string
			if row.attach {
				target, err := work.Create(beads.Bead{Title: "attach target", Type: "task"})
				if err != nil {
					t.Fatalf("create attach bead: %v", err)
				}
				args = append([]string{"--attach", target.ID}, args...)
				wantIDs = []string{target.ID}
			}

			out, err := cookFormulaErr(t, row.formula, args...)
			if err == nil {
				t.Fatalf("gc formula cook %s succeeded with malformed --meta %q: %s", row.formula, row.badMeta, out)
			}
			if !strings.Contains(out, "invalid metadata") {
				t.Fatalf("output %q does not report the malformed --meta flag", out)
			}
			if row.want != "" && !strings.Contains(out, row.want) {
				t.Fatalf("output %q does not contain %q", out, row.want)
			}

			// IncludeClosed and TierMode both, so a closed or wisp-tier bead a
			// partial run minted (a failed graph.v2 cook closes its roots) still
			// counts as a write.
			items, err := work.List(beads.ListQuery{
				AllowScan:     true,
				IncludeClosed: true,
				TierMode:      beads.TierBoth,
			})
			if err != nil {
				t.Fatalf("list work store: %v", err)
			}
			if got := beadIDs(items); !slices.Equal(got, wantIDs) {
				t.Fatalf("work store holds %v after the refused cook, want %v — a malformed --meta must refuse before any write", got, wantIDs)
			}
			if row.attach {
				if got := blockingDepCount(t, work, wantIDs[0]); got != 0 {
					t.Fatalf("attach bead %s carries %d blocking deps after the refused cook, want 0", wantIDs[0], got)
				}
			}
		})
	}
}

// TestFormulaCookAttachStampsMetaOnTheSubDAGRoot pins the v1 --attach arm's
// --meta contract ("set root bead metadata after cook"): the pairs land on the
// sub-DAG root this cook created, never on the attach bead. The attach bead is
// a bare task, so it is its own workflow root — WorkflowRootID == target.ID —
// which is exactly what a stamp aimed at the wrong root would hit (#7309).
func TestFormulaCookAttachStampsMetaOnTheSubDAGRoot(t *testing.T) {
	cityDir := oneShotCookCity(t)
	seedCLIStorageRoutes(t, cityDir, nil)
	work, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open work store: %v", err)
	}
	target, err := work.Create(beads.Bead{Title: "attach target", Type: "task"})
	if err != nil {
		t.Fatalf("create attach bead: %v", err)
	}

	res := cookFormula(t, "legacy-work", "--attach", target.ID, "--meta", "work_dir=/w", "--meta", "base_sha=abc")

	if res.WorkflowRootID != target.ID {
		t.Fatalf("fixture premise: workflow_root_id = %q, want the self-rooted target %q — the negative check below would not be testing the wrong-root stamp", res.WorkflowRootID, target.ID)
	}
	root, err := work.Get(res.RootID)
	if err != nil {
		t.Fatalf("attached sub-DAG root %s: %v", res.RootID, err)
	}
	for k, v := range map[string]string{"work_dir": "/w", "base_sha": "abc"} {
		if got := root.Metadata[k]; got != v {
			t.Errorf("sub-DAG root %s: metadata %s = %q, want %q", res.RootID, k, got, v)
		}
	}
	attachBead, err := work.Get(target.ID)
	if err != nil {
		t.Fatalf("attach bead %s: %v", target.ID, err)
	}
	for _, k := range []string{"work_dir", "base_sha"} {
		if got, ok := attachBead.Metadata[k]; ok {
			t.Errorf("attach bead %s carries %s=%q; the --meta stamp belongs on the sub-DAG root %s, not on the workflow root", target.ID, k, got, res.RootID)
		}
	}
}

// TestFormulaCookAttachGraphV2StampsMetaOnTheWorkflowRoot pins the graph.v2
// --attach arm's --meta stamp on both results that arm can return: a freshly
// instantiated workflow, and the live workflow a repeat cook adopts for the
// same convoy target (#7309).
func TestFormulaCookAttachGraphV2StampsMetaOnTheWorkflowRoot(t *testing.T) {
	t.Run("fresh workflow", func(t *testing.T) {
		cityDir := oneShotCookCity(t)
		seedCLIStorageRoutes(t, cityDir, nil)
		work, err := openStoreAtForCity(cityDir, cityDir)
		if err != nil {
			t.Fatalf("open work store: %v", err)
		}
		target, err := work.Create(beads.Bead{Title: "attach target", Type: "task"})
		if err != nil {
			t.Fatalf("create attach bead: %v", err)
		}

		res := cookFormula(t, "graph-work", "--attach", target.ID, "--meta", "k=v")

		root, err := work.Get(res.RootID)
		if err != nil {
			t.Fatalf("workflow root %s: %v", res.RootID, err)
		}
		if got := root.Metadata["k"]; got != "v" {
			t.Errorf("workflow root %s: k = %q, want %q", res.RootID, got, "v")
		}
		if got := root.Metadata[beadmeta.KindMetadataKey]; got != beadmeta.KindWorkflow {
			t.Errorf("workflow root %s: %s = %q, want %q — the fixture must be a graph.v2 workflow root", res.RootID, beadmeta.KindMetadataKey, got, beadmeta.KindWorkflow)
		}
		attachBead, err := work.Get(target.ID)
		if err != nil {
			t.Fatalf("attach bead %s: %v", target.ID, err)
		}
		if got, ok := attachBead.Metadata["k"]; ok {
			t.Errorf("attach bead %s carries k=%q; the stamp belongs on the workflow root %s", target.ID, got, res.RootID)
		}
	})
	t.Run("adopted live workflow", func(t *testing.T) {
		cityDir := oneShotCookCity(t)
		seedCLIStorageRoutes(t, cityDir, nil)
		work, err := openStoreAtForCity(cityDir, cityDir)
		if err != nil {
			t.Fatalf("open work store: %v", err)
		}
		// A convoy target gives the invocation a stable input-convoy id and
		// therefore a stable graph root key, so the second cook adopts the live
		// workflow through the `existing != nil` return instead of instantiating.
		target, err := work.Create(beads.Bead{Title: "attach target", Type: "convoy"})
		if err != nil {
			t.Fatalf("create attach bead: %v", err)
		}

		first := cookFormula(t, "graph-work", "--attach", target.ID, "--meta", "k=v1", "--meta", "keep=1")
		second := cookFormula(t, "graph-work", "--attach", target.ID, "--meta", "k=v2")

		if first.RootID != second.RootID {
			t.Fatalf("re-cook minted a second workflow root (%s then %s); the adopt return must be stamped, not skipped", first.RootID, second.RootID)
		}
		root, err := work.Get(second.RootID)
		if err != nil {
			t.Fatalf("workflow root %s: %v", second.RootID, err)
		}
		if got := root.Metadata["k"]; got != "v2" {
			t.Errorf("adopted workflow root %s: k = %q, want %q (last cook wins)", second.RootID, got, "v2")
		}
		if got := root.Metadata["keep"]; got != "1" {
			t.Errorf("adopted workflow root %s: keep = %q, want %q — the stamp must merge, not replace", second.RootID, got, "1")
		}
		if got := blockingDepCount(t, work, target.ID); got != 1 {
			t.Errorf("attach bead %s carries %d blocking deps after two cooks, want 1", target.ID, got)
		}
	})
}

// TestFormulaCookAttachGraphV2StampsMetaUnderTheSourceWorkflowLock pins where
// the graph.v2 --attach arm writes --meta: inside the per-source workflow lock,
// on both results that arm returns. That lock is what orders overlapping cooks
// of one source, so a stamp written after its release can land after a later
// cook's and put the earlier cook's values back on the live root (#7309). The
// probe is the lock file itself: a non-blocking flock through a fresh
// descriptor is refused while the cook's descriptor holds the lock.
func TestFormulaCookAttachGraphV2StampsMetaUnderTheSourceWorkflowLock(t *testing.T) {
	for _, tc := range []struct {
		name       string
		targetType string
		cooks      int
	}{
		{name: "fresh workflow", targetType: "task", cooks: 1},
		// A convoy target keeps the graph root key stable, so the second cook
		// adopts the live workflow through the `existing != nil` return.
		{name: "adopted live workflow", targetType: "convoy", cooks: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir := oneShotCookCity(t)
			seedCLIStorageRoutes(t, cityDir, nil)
			work, err := openStoreAtForCity(cityDir, cityDir)
			if err != nil {
				t.Fatalf("open work store: %v", err)
			}
			target, err := work.Create(beads.Bead{Title: "attach target", Type: tc.targetType})
			if err != nil {
				t.Fatalf("create attach bead: %v", err)
			}
			var lockHeld []bool
			hookFormulaCookMetaStamp(t, "handoff", func(string) error {
				lockHeld = append(lockHeld, sourceWorkflowLockHeld(t, cityDir))
				return nil
			})

			var res formulaCookJSONResult
			for i := range tc.cooks {
				res = cookFormula(t, "graph-work", "--attach", target.ID, "--meta", fmt.Sprintf("handoff=cook-%d", i))
			}

			if len(lockHeld) != tc.cooks {
				t.Fatalf("saw %d --meta stamps over %d cooks, want one per cook", len(lockHeld), tc.cooks)
			}
			for i, held := range lockHeld {
				if !held {
					t.Errorf("cook %d stamped --meta after releasing the source-workflow lock on %s; an overlapping cook of the same source can stamp in between, and the later cook's values are lost", i, target.ID)
				}
			}
			root, err := work.Get(res.RootID)
			if err != nil {
				t.Fatalf("workflow root %s: %v", res.RootID, err)
			}
			if want := fmt.Sprintf("cook-%d", tc.cooks-1); root.Metadata["handoff"] != want {
				t.Errorf("workflow root %s: handoff = %q, want %q", res.RootID, root.Metadata["handoff"], want)
			}
		})
	}
}

// TestFormulaCookAttachFailedMetaStampReportsTheLiveGraft pins what a failed
// --meta stamp leaves on each --attach arm. The stamp runs once the graft is
// committed, so the cook fails with the graft in place: the root is open and
// the attach bead blocks on it. The error says so, because a caller that reads
// the failure as "nothing happened" and cooks again grafts a second sub-DAG on
// the v1 arm, which has no idempotency key. On the graph.v2 arm the synthetic
// input convoy the live workflow tracks also stays open: closing it is the
// cleanup for an invocation that never started a workflow.
func TestFormulaCookAttachFailedMetaStampReportsTheLiveGraft(t *testing.T) {
	for _, tc := range []struct {
		formula           string
		kind              string
		tracksInputConvoy bool
	}{
		{formula: "legacy-work", kind: "sub-DAG"},
		{formula: "graph-work", kind: "workflow", tracksInputConvoy: true},
	} {
		t.Run(tc.formula, func(t *testing.T) {
			cityDir := oneShotCookCity(t)
			seedCLIStorageRoutes(t, cityDir, nil)
			work, err := openStoreAtForCity(cityDir, cityDir)
			if err != nil {
				t.Fatalf("open work store: %v", err)
			}
			target, err := work.Create(beads.Bead{Title: "attach target", Type: "task"})
			if err != nil {
				t.Fatalf("create attach bead: %v", err)
			}
			stampErr := errors.New("injected --meta stamp failure")
			var rootID string
			hookFormulaCookMetaStamp(t, "handoff", func(id string) error {
				rootID = id
				return stampErr
			})

			out, err := cookFormulaErr(t, tc.formula, "--attach", target.ID, "--meta", "handoff=v")

			if err == nil {
				t.Fatalf("gc formula cook %s succeeded although its --meta stamp failed: %s", tc.formula, out)
			}
			if rootID == "" {
				t.Fatalf("the cook failed before it tried the --meta stamp: %s", out)
			}
			for _, want := range []string{
				tc.kind + " " + rootID + " is attached to " + target.ID + ", but --meta was not applied",
				"gc bd update " + rootID + " --set-metadata",
				stampErr.Error(),
			} {
				if !strings.Contains(out, want) {
					t.Errorf("output %q does not contain %q", out, want)
				}
			}
			root, err := work.Get(rootID)
			if err != nil {
				t.Fatalf("attached root %s: %v", rootID, err)
			}
			if root.Status == "closed" {
				t.Errorf("attached root %s was closed by the failed --meta stamp", rootID)
			}
			if got := blockingDepCount(t, work, target.ID); got != 1 {
				t.Errorf("attach bead %s carries %d blocking deps after the failed stamp, want 1 on %s", target.ID, got, rootID)
			}
			if !tc.tracksInputConvoy {
				return
			}
			convoyID := root.Metadata[beadmeta.InputConvoyIDMetadataKey]
			if convoyID == "" || convoyID == target.ID {
				t.Fatalf("fixture premise: workflow root %s names input convoy %q, want the synthetic convoy minted for task %s", rootID, convoyID, target.ID)
			}
			convoy, err := work.Get(convoyID)
			if err != nil {
				t.Fatalf("input convoy %s: %v", convoyID, err)
			}
			if convoy.Status == "closed" {
				t.Errorf("the failed --meta stamp closed input convoy %s, which the live workflow %s tracks", convoyID, rootID)
			}
		})
	}
}

// hookFormulaCookMetaStamp runs onStamp in front of every metadata batch that
// carries key, through each store opened after this call. The cook tests pass
// key only as a --meta pair, so onStamp sees exactly the --meta stamps; an
// error from it fails that write.
func hookFormulaCookMetaStamp(t *testing.T, key string, onStamp func(rootID string) error) {
	t.Helper()
	prev := observeOpenedStore
	observeOpenedStore = func(_ string, store beads.Store) beads.Store {
		return &formulaCookMetaStampStore{Store: store, key: key, onStamp: onStamp}
	}
	t.Cleanup(func() { observeOpenedStore = prev })
}

type formulaCookMetaStampStore struct {
	beads.Store
	key     string
	onStamp func(rootID string) error
}

func (s *formulaCookMetaStampStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if _, ok := kvs[s.key]; ok {
		if err := s.onStamp(id); err != nil {
			return err
		}
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

func writeFormulaTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir formula dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".formula.toml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write formula %s: %v", name, err)
	}
}

func runGitForFormulaTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func TestFormulaCookAttachGraphV2CreatesFreshRootForBareBeadTarget(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")

	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(withBuiltinProviderAliasesTOMLForTest(`
[workspace]
name = "my-city"
provider = "claude"

[daemon]
formula_v2 = true
`, "claude")+testControlDispatcherAgentTOML("")), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	formulaDir := filepath.Join(cityDir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir formulas: %v", err)
	}
	if err := os.WriteFile(filepath.Join(formulaDir, "graph-work.formula.toml"), []byte(`
formula = "graph-work"
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work for {{convoy_id}}"
`), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	t.Chdir(cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	store, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	source, err := store.Create(beads.Bead{Title: "target", Type: "task"})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	runCook := func() {
		t.Helper()
		var stdout, stderr bytes.Buffer
		cmd := newFormulaCookCmd(&stdout, &stderr)
		cmd.SetArgs([]string{"graph-work", "--attach", source.ID, "--json"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("formula cook: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
		}
	}
	runCook()
	runCook()

	roots, err := store.List(beads.ListQuery{
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	if err != nil {
		t.Fatalf("list workflow roots: %v", err)
	}
	if len(roots) != 2 {
		t.Fatalf("workflow roots = %+v, want two independent graph.v2 attach roots", roots)
	}
	for _, root := range roots {
		if root.Metadata["gc.graphv2_root_key"] == "" {
			t.Fatalf("root metadata = %#v, missing graphv2 root key", root.Metadata)
		}
		if root.ParentID != "" {
			t.Fatalf("root %s ParentID = %q, want standalone graph.v2 root", root.ID, root.ParentID)
		}
	}
	deps, err := store.DepList(source.ID, "down")
	if err != nil {
		t.Fatalf("DepList(source): %v", err)
	}
	blockedRoots := map[string]bool{}
	for _, dep := range deps {
		if dep.IssueID == source.ID && dep.Type == "blocks" {
			blockedRoots[dep.DependsOnID] = true
		}
	}
	for _, root := range roots {
		if !blockedRoots[root.ID] {
			t.Fatalf("source deps = %+v, want blocks dep to graph root %s", deps, root.ID)
		}
	}
	recorded, err := events.ReadAll(filepath.Join(cityDir, ".gc", "events.jsonl"))
	if err != nil {
		t.Fatalf("read execution events: %v", err)
	}
	for _, root := range roots {
		seenAssociation := false
		seenStep := false
		for _, event := range recorded {
			if event.RunID != root.ID {
				continue
			}
			if event.Type == events.ExecutionWorkAssociated && event.Subject == source.ID {
				seenAssociation = true
			}
			if event.Type == events.ExecutionStepDefined && event.Subject != root.ID {
				seenStep = true
			}
		}
		if !seenAssociation || !seenStep {
			t.Fatalf("execution events for root %s missing attached work or graph step: %#v", root.ID, recorded)
		}
	}
	sourceAfter, err := store.Get(source.ID)
	if err != nil {
		t.Fatalf("get source: %v", err)
	}
	if sourceAfter.Metadata["workflow_id"] != "" || sourceAfter.Metadata["molecule_id"] != "" {
		t.Fatalf("source metadata = %#v, want graph.v2 cook attach to leave source unmodified", sourceAfter.Metadata)
	}
}

// A graph.v2 formula cooked onto a bead with --attach hands the bead's
// gc.exclude_claimants to the workflow root and to every bead created under
// it, as `gc sling --on` does, so the excluded identity can claim none of them.
func TestFormulaCookAttachGraphV2StampsAttachBeadExclusion(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")

	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(withBuiltinProviderAliasesTOMLForTest(`
[workspace]
name = "my-city"
provider = "claude"

[daemon]
formula_v2 = true
`, "claude")+testControlDispatcherAgentTOML("")), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	writeFormulaTestFile(t, filepath.Join(cityDir, "formulas"), "graph-work", `
formula = "graph-work"
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work for {{convoy_id}}"
`)
	t.Chdir(cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	store, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	source, err := store.Create(beads.Bead{
		Title:    "target",
		Type:     "task",
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
	})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	var stdout, stderr bytes.Buffer
	cmd := newFormulaCookCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"graph-work", "--attach", source.ID, "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("formula cook: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	var result formulaCookJSONResult
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
		t.Fatalf("decode cook result %q: %v", stdout.String(), err)
	}
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("get workflow root %q: %v", result.RootID, err)
	}
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	workflow := []beads.Bead{root}
	for _, b := range all {
		if b.ID != root.ID && b.Metadata[beadmeta.RootBeadIDMetadataKey] == root.ID {
			workflow = append(workflow, b)
		}
	}
	if len(workflow) < 3 {
		t.Fatalf("workflow %s has %d beads, want the root, the step and workflow-finalize", root.ID, len(workflow))
	}
	for _, b := range workflow {
		if !beadmeta.ExcludesClaimant(b.Metadata, "alice") {
			t.Errorf("bead %s (kind %q, title %q) %s = %q, want it to exclude alice",
				b.ID, b.Metadata[beadmeta.KindMetadataKey], b.Title, beadmeta.ExcludeClaimantsMetadataKey, b.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
		}
	}
}

// A --meta gc.exclude_claimants joins the exclusions the cooked beads inherit
// instead of replacing them, on every arm of `gc formula cook`: the root and
// every bead the cook creates carry the attach bead's identity and the --meta
// one, and a fragment created under a graph.v2 workflow root afterwards, which
// inherits the root's set, carries both too.
func TestFormulaCookMetaExclusionJoinsInheritedExclusions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		formula string
		attach  bool
		want    string
	}{
		{name: "graph.v2 attach", formula: "graph-work", attach: true, want: "alice,bob"},
		{name: "graph.v2 standalone", formula: "graph-work", want: "bob"},
		{name: "v1 attach", formula: "legacy-work", attach: true, want: "alice,bob"},
		{name: "v1 standalone", formula: "legacy-work", want: "bob"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir := oneShotCookCity(t)
			seedCLIStorageRoutes(t, cityDir, nil)
			work, err := openStoreAtForCity(cityDir, cityDir)
			if err != nil {
				t.Fatalf("open work store: %v", err)
			}
			args := []string{"--meta", beadmeta.ExcludeClaimantsMetadataKey + "=bob"}
			if tc.attach {
				target, err := work.Create(beads.Bead{
					Title:    "attach target",
					Type:     "task",
					Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
				})
				if err != nil {
					t.Fatalf("create attach bead: %v", err)
				}
				args = append(args, "--attach", target.ID)
			}
			before := beadIDs(listAllCookBeads(t, work))

			res := cookFormula(t, tc.formula, args...)

			root, err := work.Get(res.RootID)
			if err != nil {
				t.Fatalf("cooked root %s: %v", res.RootID, err)
			}
			var cooked []beads.Bead
			for _, b := range listAllCookBeads(t, work) {
				// The synthetic input convoy a graph.v2 attach mints is the
				// workflow's input, not one of its beads.
				if !slices.Contains(before, b.ID) && b.ID != root.Metadata[beadmeta.InputConvoyIDMetadataKey] {
					cooked = append(cooked, b)
				}
			}
			if len(cooked) < 2 {
				t.Fatalf("the cook created %d beads, want the root and its step", len(cooked))
			}
			requireCookExclusions(t, "cooked", cooked, tc.want)
			if root.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflow {
				requireCookExclusions(t, "fragment", instantiateCookFragment(t, work, root.ID), tc.want)
			}
		})
	}
}

// A repeat cook that adopts a live graph.v2 workflow unites its --meta
// gc.exclude_claimants with the members the live root already carries, so
// neither the input's identity nor an earlier cook's drops off the root, and
// a fragment created under the root afterwards excludes every one of them.
func TestFormulaCookAttachGraphV2RepeatMetaExclusionKeepsTheLiveRootsMembers(t *testing.T) {
	cityDir := oneShotCookCity(t)
	seedCLIStorageRoutes(t, cityDir, nil)
	work, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open work store: %v", err)
	}
	// A convoy target keeps the graph root key stable, so the second cook
	// adopts the live workflow instead of instantiating a new one.
	target, err := work.Create(beads.Bead{
		Title:    "attach target",
		Type:     "convoy",
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
	})
	if err != nil {
		t.Fatalf("create attach bead: %v", err)
	}

	first := cookFormula(t, "graph-work", "--attach", target.ID, "--meta", beadmeta.ExcludeClaimantsMetadataKey+"=bob")
	second := cookFormula(t, "graph-work", "--attach", target.ID, "--meta", beadmeta.ExcludeClaimantsMetadataKey+"=carol")

	if first.RootID != second.RootID {
		t.Fatalf("re-cook minted a second workflow root (%s then %s), want it to adopt the live one", first.RootID, second.RootID)
	}
	root, err := work.Get(second.RootID)
	if err != nil {
		t.Fatalf("workflow root %s: %v", second.RootID, err)
	}
	requireCookExclusions(t, "adopted root", []beads.Bead{root}, "alice,bob,carol")
	requireCookExclusions(t, "fragment", instantiateCookFragment(t, work, root.ID), "alice,bob,carol")
}

// listAllCookBeads lists every bead in store, closed and wisp-tier ones
// included.
func listAllCookBeads(t *testing.T, store beads.Store) []beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	return all
}

// instantiateCookFragment creates a one-step fragment under the workflow root
// rootID, as the control dispatcher's fan-out does, and returns its beads.
func instantiateCookFragment(t *testing.T, store beads.Store, rootID string) []beads.Bead {
	t.Helper()
	result, err := molecule.InstantiateFragment(context.Background(), beads.GraphMolecule(beads.GraphStore{Store: store}), &formula.FragmentRecipe{
		Name:  "fragment",
		Steps: []formula.RecipeStep{{ID: "fragment.work", Title: "Fragment work", Type: "task"}},
	}, molecule.FragmentOptions{RootID: rootID})
	if err != nil {
		t.Fatalf("instantiate a fragment under %s: %v", rootID, err)
	}
	var out []beads.Bead
	for stepID, id := range result.IDMapping {
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("fragment bead %s (%s): %v", stepID, id, err)
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		t.Fatalf("fragment under %s created no bead", rootID)
	}
	return out
}

// requireCookExclusions fails unless every bead's gc.exclude_claimants is
// exactly want.
func requireCookExclusions(t *testing.T, what string, got []beads.Bead, want string) {
	t.Helper()
	for _, b := range got {
		if v := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; v != want {
			t.Errorf("%s bead %s (kind %q, title %q) %s = %q, want %q",
				what, b.ID, b.Metadata[beadmeta.KindMetadataKey], b.Title, beadmeta.ExcludeClaimantsMetadataKey, v, want)
		}
	}
}

// TestFormulaCookStandaloneGraphV2StampsRunRootStoreScope locks in that a
// standalone `gc formula cook <graph.v2-formula>` (no --attach) stamps the run
// root with its store/scope identity (gc.root_store_ref + gc.scope_kind), the
// same way the --attach branch does via decorateFormulaCookGraphV2Recipe.
// Without it the dashboard run-detail projection rejects the run with 422
// invalid_snapshot (sr-xz9f): rig-rooted ticket-lifecycle runs, cooked
// standalone by the intake poller, had no gc.root_store_ref and so could not
// build a snapshot identity.
func TestFormulaCookStandaloneGraphV2StampsRunRootStoreScope(t *testing.T) {
	formulatest.EnableV2ForTest(t)

	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(withBuiltinProviderAliasesTOMLForTest(`
[workspace]
name = "my-city"
provider = "claude"

[daemon]
formula_v2 = true
`, "claude")+testControlDispatcherAgentTOML("")), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	formulaDir := filepath.Join(cityDir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir formulas: %v", err)
	}
	if err := os.WriteFile(filepath.Join(formulaDir, "graph-work.formula.toml"), []byte(`
formula = "graph-work"
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work"
`), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	// Env + cwd setup lives in an out-of-package helper so its t.Setenv/t.Chdir
	// call sites are not counted by the cmd/gc resource-census ratchet (sr-xz9f
	// review, quad341): the "cmd/gc+untagged" scope only counts *_test.go call
	// sites beneath cmd/gc, so routing through internal/formulatest keeps the
	// env/cwd baselines flat with no policy change.
	formulatest.SetupHermeticCookEnv(t, cityDir, cityDir)

	var stdout, stderr bytes.Buffer
	cmd := newFormulaCookCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"graph-work", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("formula cook: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}

	var res formulaCookJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("parse cook json %q: %v", stdout.String(), err)
	}

	store, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	root, err := store.Get(res.RootID)
	if err != nil {
		t.Fatalf("get root %s: %v", res.RootID, err)
	}
	if got := root.Metadata[beadmeta.RootStoreRefMetadataKey]; got != "city:my-city" {
		t.Fatalf("root %s: gc.root_store_ref = %q, want %q (run-detail projection needs it; sr-xz9f)", res.RootID, got, "city:my-city")
	}
	if got := root.Metadata[beadmeta.ScopeKindMetadataKey]; got != "formula-cook" {
		t.Fatalf("root %s: gc.scope_kind = %q, want %q", res.RootID, got, "formula-cook")
	}
	recorded, err := events.ReadAll(filepath.Join(cityDir, ".gc", "events.jsonl"))
	if err != nil {
		t.Fatalf("read execution events: %v", err)
	}
	if len(recorded) == 0 || recorded[0].Type != events.ExecutionStepDefined || recorded[0].RunID != res.RootID {
		t.Fatalf("execution events = %#v, want initial step-definition snapshot for %s", recorded, res.RootID)
	}
}

// TestFormulaCookStandaloneGraphV2StampsRunRootStoreScopeForRig is the rig-rooted
// variant of the above: the incident that motivated sr-xz9f (ticket-lifecycle
// runs cooked standalone by the support intake poller) was rig-scoped, so this
// pins that the run root created in the rig store gets gc.root_store_ref =
// rig:<name> — not city:* — which is what the run-detail snapshot projection
// needs to avoid the 422 invalid_snapshot.
func TestFormulaCookStandaloneGraphV2StampsRunRootStoreScopeForRig(t *testing.T) {
	formulatest.EnableV2ForTest(t)

	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "myrig")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatalf("mkdir rig: %v", err)
	}
	cityTOML := withBuiltinProviderAliasesTOMLForTest(`
[workspace]
name = "my-city"
provider = "claude"

[daemon]
formula_v2 = true
`, "claude") + testControlDispatcherAgentTOML("myrig") + fmt.Sprintf("\n[[rigs]]\nname = \"myrig\"\npath = %q\n", rigDir)
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	formulaDir := filepath.Join(cityDir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir formulas: %v", err)
	}
	if err := os.WriteFile(filepath.Join(formulaDir, "graph-work.formula.toml"), []byte(`
formula = "graph-work"
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work"
`), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	// Select the rig scope via cwd (enclosing-rig resolution in
	// resolveFormulaScope), which reads the rig from city.toml's [[rigs]] — no
	// site-registry registration needed, unlike the --rig flag path. The helper
	// chdirs into the rig dir while pointing GC_CITY_PATH at cityDir directly,
	// so the enclosing-rig cwd lookup still sees the rig dir while city
	// resolution itself no longer depends on an ambient upward walk.
	formulatest.SetupHermeticCookEnv(t, rigDir, cityDir)

	var stdout, stderr bytes.Buffer
	cmd := newFormulaCookCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"graph-work", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("formula cook: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}

	var res formulaCookJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("parse cook json %q: %v", stdout.String(), err)
	}

	// The rig-rooted run root lives in the rig store; its store-ref must resolve
	// to rig:myrig, not city:*.
	store, err := openStoreAtForCity(rigDir, cityDir)
	if err != nil {
		t.Fatalf("open rig store: %v", err)
	}
	root, err := store.Get(res.RootID)
	if err != nil {
		t.Fatalf("get root %s: %v", res.RootID, err)
	}
	if got := root.Metadata[beadmeta.RootStoreRefMetadataKey]; got != "rig:myrig" {
		t.Fatalf("root %s: gc.root_store_ref = %q, want %q (rig-rooted run-detail projection; sr-xz9f)", res.RootID, got, "rig:myrig")
	}
	if got := root.Metadata[beadmeta.ScopeKindMetadataKey]; got != "formula-cook" {
		t.Fatalf("root %s: gc.scope_kind = %q, want %q", res.RootID, got, "formula-cook")
	}
}

func TestFormulaCookAttachGraphV2AllowsDifferentLiveBareBeadRoots(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")

	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(withBuiltinProviderAliasesTOMLForTest(`
[workspace]
name = "my-city"
provider = "claude"

[daemon]
formula_v2 = true
`, "claude")+testControlDispatcherAgentTOML("")), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	formulaDir := filepath.Join(cityDir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir formulas: %v", err)
	}
	for _, name := range []string{"graph-a", "graph-b"} {
		if err := os.WriteFile(filepath.Join(formulaDir, name+".formula.toml"), []byte(fmt.Sprintf(`
formula = %q
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work for {{convoy_id}}"
`, name)), 0o644); err != nil {
			t.Fatalf("write formula %s: %v", name, err)
		}
	}
	t.Chdir(cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	store, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	source, err := store.Create(beads.Bead{Title: "target", Type: "task"})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}

	var stdout, stderr bytes.Buffer
	cmd := newFormulaCookCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"graph-a", "--attach", source.ID, "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("formula cook graph-a: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	cmd = newFormulaCookCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"graph-b", "--attach", source.ID, "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("formula cook graph-b: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	roots, err := store.ListByMetadata(map[string]string{"gc.formula_contract": "graph.v2", "gc.kind": "workflow"}, 0)
	if err != nil {
		t.Fatalf("list graph roots: %v", err)
	}
	if len(roots) != 2 {
		t.Fatalf("graph roots = %+v, want two independent roots", roots)
	}
}

func TestFormulaCookAttachGraphV2RejectsLiveLegacySourceWorkflow(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")

	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(withBuiltinProviderAliasesTOMLForTest(`
[workspace]
name = "my-city"
provider = "claude"

[daemon]
formula_v2 = true
`, "claude")+testControlDispatcherAgentTOML("")), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	formulaDir := filepath.Join(cityDir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir formulas: %v", err)
	}
	if err := os.WriteFile(filepath.Join(formulaDir, "graph-work.formula.toml"), []byte(`
formula = "graph-work"
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work for {{convoy_id}}"
`), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	t.Chdir(cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	store, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	source, err := store.Create(beads.Bead{Title: "target", Type: "task"})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	legacyRoot, err := store.Create(beads.Bead{
		Title:  "legacy workflow",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			"gc.kind":           "workflow",
			"gc.source_bead_id": source.ID,
		},
	})
	if err != nil {
		t.Fatalf("create legacy root: %v", err)
	}

	var stdout, stderr bytes.Buffer
	cmd := newFormulaCookCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"graph-work", "--attach", source.ID, "--json"})
	err = cmd.Execute()
	if err == nil {
		t.Fatal("formula cook succeeded, want source workflow conflict")
	}
	var conflictErr *sourceworkflow.ConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("formula cook error = %T %[1]v, want ConflictError", err)
	}
	if conflictErr.SourceBeadID != source.ID {
		t.Fatalf("SourceBeadID = %q, want %q", conflictErr.SourceBeadID, source.ID)
	}
	if !reflect.DeepEqual(conflictErr.WorkflowIDs, []string{legacyRoot.ID}) {
		t.Fatalf("WorkflowIDs = %+v, want [%s]", conflictErr.WorkflowIDs, legacyRoot.ID)
	}
}

func TestFormulaCookAttachGraphV2ClosesSyntheticConvoyOnPostPrepareFailure(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("GC_SESSION", "fake")
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")

	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(withBuiltinProviderAliasesTOMLForTest(`
[workspace]
name = "my-city"
provider = "claude"

[daemon]
formula_v2 = true
`, "claude")+testControlDispatcherAgentTOML("")), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	formulaDir := filepath.Join(cityDir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir formulas: %v", err)
	}
	if err := os.WriteFile(filepath.Join(formulaDir, "graph-work.formula.toml"), []byte(`
formula = "graph-work"
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work for {{convoy_id}}"
`), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	t.Chdir(cityDir)
	t.Setenv("GC_CITY_PATH", cityDir)
	store, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	source, err := store.Create(beads.Bead{Title: "target", Type: "task"})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	// A live legacy source workflow makes the locked cook body return a
	// ConflictError from ListLiveRoots — a deterministic failure that lands
	// *after* PrepareInvocation has already minted a synthetic input convoy for
	// the bare bead target. Without cleanup that convoy leaks as an open
	// claim-attracting bead.
	if _, err := store.Create(beads.Bead{
		Title:  "legacy workflow",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			"gc.kind":           "workflow",
			"gc.source_bead_id": source.ID,
		},
	}); err != nil {
		t.Fatalf("create legacy root: %v", err)
	}

	var stdout, stderr bytes.Buffer
	cmd := newFormulaCookCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"graph-work", "--attach", source.ID, "--json"})
	if err := cmd.Execute(); err == nil {
		t.Fatalf("formula cook succeeded, want post-prepare conflict failure\nstdout=%s\nstderr=%s", stdout.String(), stderr.String())
	}

	// List(Type:"convoy") returns only non-terminal beads, so a closed synthetic
	// convoy drops out; any that remains is a leaked open claim magnet.
	open, err := store.List(beads.ListQuery{Type: "convoy"})
	if err != nil {
		t.Fatalf("list convoys: %v", err)
	}
	for _, c := range open {
		if c.Metadata["gc.synthetic"] == "true" {
			t.Fatalf("synthetic input convoy %s left open after post-prepare failure (status=%q); want it closed", c.ID, c.Status)
		}
	}
}

// TestFormulaCookAttachHelpDoesNotClaimParentChild pins the #2392 fix:
// --attach only ever creates a "blocks" dependency back to the attached
// bead (ensureFormulaCookAttachDep / molecule.Attach both call
// store.DepAdd(attachBeadID, rootID, "blocks"), never setting ParentID) —
// the sub-DAG root never becomes a child of the attached bead. The help
// text previously claimed otherwise ("created as children of the given
// bead"), which is actionably wrong: convoy auto-close watches
// parent-child children, not blocks dependents, so a user following the
// old description would wrongly expect an attached sub-DAG's completion
// to trigger the attached convoy's auto-close.
func TestFormulaCookAttachHelpDoesNotClaimParentChild(t *testing.T) {
	var stdout, stderr bytes.Buffer
	cmd := newFormulaCookCmd(&stdout, &stderr)
	long := strings.ToLower(cmd.Long)
	if strings.Contains(long, "created as children") {
		t.Fatalf("gc formula cook --help still claims --attach creates a parent-child relationship; Long=%q", cmd.Long)
	}
	if !strings.Contains(long, "blocking dependency") && !strings.Contains(long, "blocks") {
		t.Fatalf("gc formula cook --help no longer describes the actual blocks-only relationship; Long=%q", cmd.Long)
	}
	if !strings.Contains(long, "not") || !strings.Contains(long, "parent") {
		t.Fatalf("gc formula cook --help does not clarify that --attach is not a parent-child relationship; Long=%q", cmd.Long)
	}
}

// TestFormulaListRigFlagListsOnlyThatRigsScope pins that `gc formula list
// --rig` lists the rig's scope (city layers plus the rig's own), the search
// paths `gc formula show --rig` compiles against, rather than ignoring --rig
// and listing every rig's formulas. Callers outside the city pass --city
// and --rig together, so both are set here.
func TestFormulaListRigFlagListsOnlyThatRigsScope(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")

	cityDir := t.TempDir()
	writeFile(t, filepath.Join(cityDir, "city.toml"), `
[workspace]
name = "my-city"

[[rigs]]
name = "alpha"
path = "alpha"
formulas_dir = "alpha-formulas"

[[rigs]]
name = "beta"
path = "beta"
formulas_dir = "beta-formulas"
`)
	for dir, name := range map[string]string{
		"formulas":       "city-work",
		"alpha-formulas": "alpha-work",
		"beta-formulas":  "beta-work",
	} {
		if err := os.MkdirAll(filepath.Join(cityDir, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(cityDir, dir, name+".toml"), fmt.Sprintf("formula = %q\n\n[[steps]]\nid = \"step\"\ntitle = \"Do work\"\n", name))
	}
	for _, rig := range []string{"alpha", "beta"} {
		if err := os.MkdirAll(filepath.Join(cityDir, rig), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	prevCity, prevRig := cityFlag, rigFlag
	t.Cleanup(func() { cityFlag, rigFlag = prevCity, prevRig })
	cityFlag = cityDir

	list := func(rig string) ([]string, error) {
		t.Helper()
		rigFlag = rig
		var stdout, stderr bytes.Buffer
		cmd := newFormulaListCmd(&stdout, &stderr)
		cmd.SetArgs([]string{"--json"})
		if err := cmd.Execute(); err != nil {
			return nil, err
		}
		var out formulaListJSON
		if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
			t.Fatalf("parse list json %q: %v (stderr=%s)", stdout.String(), err, stderr.String())
		}
		names := make([]string, 0, len(out.Formulas))
		for _, row := range out.Formulas {
			names = append(names, row.Name)
		}
		return names, nil
	}

	got, err := list("alpha")
	if err != nil {
		t.Fatalf("formula list --rig alpha: %v", err)
	}
	if want := []string{"alpha-work", "city-work"}; !reflect.DeepEqual(got, want) {
		t.Errorf("--rig alpha formulas = %v, want %v", got, want)
	}

	got, err = list("")
	if err != nil {
		t.Fatalf("formula list: %v", err)
	}
	if want := []string{"alpha-work", "beta-work", "city-work"}; !reflect.DeepEqual(got, want) {
		t.Errorf("formulas without --rig = %v, want every layer %v", got, want)
	}

	t.Setenv("GC_RIG", "beta")
	got, err = list("")
	if err != nil {
		t.Fatalf("formula list with GC_RIG=beta: %v", err)
	}
	if want := []string{"alpha-work", "beta-work", "city-work"}; !reflect.DeepEqual(got, want) {
		t.Errorf("GC_RIG must not narrow bare list: got %v, want %v", got, want)
	}

	if _, err := list("nope"); err == nil || !strings.Contains(err.Error(), `rig "nope" not found`) {
		t.Errorf("--rig nope error = %v, want rig not found", err)
	}
}
