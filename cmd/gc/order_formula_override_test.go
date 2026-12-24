package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/orders"
)

// The order's own discovery layer (a.FormulaLayer) records where the ORDER FILE
// was found. It is not a claim of priority over the layers the city configured
// for formulas: a pack ships `mol-x` and its order in the same builtin layer,
// and the city overrides `mol-x` in a higher layer. Order
// dispatch must resolve the formula the way `gc formula show`, sling and
// convergence do — highest configured layer wins — or the molecule silently
// materializes from the stale builtin copy.

func writeOverrideFormula(t *testing.T, dir, name, marker string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".toml")
	body := "formula = \"" + name + "\"\nversion = 1\ndescription = \"" + marker + "\"\n\n[[steps]]\nid = \"work\"\ntitle = \"Work\"\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOrderFormulaSearchPathsHigherConfiguredLayerBeatsOrderLayer(t *testing.T) {
	root := t.TempDir()
	builtin := filepath.Join(root, "builtin", "formulas")
	override := filepath.Join(root, "override-pack", "formulas")
	writeOverrideFormula(t, builtin, "mol-digest-x", "STALE-BUILTIN")
	want := writeOverrideFormula(t, override, "mol-digest-x", "OVERRIDE")

	cfg := &config.City{FormulaLayers: config.FormulaLayers{
		City: []string{builtin, override}, // lowest -> highest priority
	}}
	a := orders.Order{Name: "digest-x", Formula: "mol-digest-x", FormulaLayer: builtin}

	got, ok := formula.Resolve(orderFormulaSearchPaths(cfg, a), "mol-digest-x")
	if !ok {
		t.Fatal("formula did not resolve")
	}
	if got != want {
		t.Fatalf("order formula resolved to %q, want the higher configured layer %q", got, want)
	}
}

func TestOrderFormulaSearchPathsRigScopedOverrideBeatsOrderLayer(t *testing.T) {
	root := t.TempDir()
	builtin := filepath.Join(root, "builtin", "formulas")
	override := filepath.Join(root, "override-pack", "formulas")
	writeOverrideFormula(t, builtin, "mol-rig-x", "STALE-BUILTIN")
	want := writeOverrideFormula(t, override, "mol-rig-x", "OVERRIDE")

	cfg := &config.City{FormulaLayers: config.FormulaLayers{
		City: []string{builtin, override},
		Rigs: map[string][]string{"demo": {builtin, override}},
	}}
	a := orders.Order{Name: "rig-x", Rig: "demo", Formula: "mol-rig-x", FormulaLayer: builtin}

	got, ok := formula.Resolve(orderFormulaSearchPaths(cfg, a), "mol-rig-x")
	if !ok {
		t.Fatal("formula did not resolve")
	}
	if got != want {
		t.Fatalf("rig order formula resolved to %q, want the higher configured layer %q", got, want)
	}
}

// An order whose own layer is not part of the configured layers (ad-hoc or test
// layers) still resolves from it, as the lowest-priority entry: a configured
// layer with the same formula name wins over it.
func TestOrderFormulaSearchPathsAdHocOrderLayerIsLowestPriorityFallback(t *testing.T) {
	root := t.TempDir()
	adHoc := filepath.Join(root, "adhoc", "formulas")
	configured := filepath.Join(root, "configured", "formulas")
	adHocOnly := writeOverrideFormula(t, adHoc, "mol-only-here", "ADHOC")
	writeOverrideFormula(t, adHoc, "mol-shared", "ADHOC")
	wantShared := writeOverrideFormula(t, configured, "mol-shared", "CONFIGURED")

	cfg := &config.City{FormulaLayers: config.FormulaLayers{City: []string{configured}}}
	a := orders.Order{Name: "adhoc", Formula: "mol-only-here", FormulaLayer: adHoc}
	paths := orderFormulaSearchPaths(cfg, a)

	if got, ok := formula.Resolve(paths, "mol-only-here"); !ok || got != adHocOnly {
		t.Fatalf("ad-hoc layer formula resolved to (%q, %v), want %q", got, ok, adHocOnly)
	}
	if got, ok := formula.Resolve(paths, "mol-shared"); !ok || got != wantShared {
		t.Fatalf("shared formula resolved to (%q, %v), want the configured layer %q", got, ok, wantShared)
	}
}

func TestOrderFormulaSearchPathsNilConfigUsesOrderLayerOnly(t *testing.T) {
	a := orders.Order{Name: "x", Formula: "mol-x", FormulaLayer: "/layer/formulas"}
	if got := orderFormulaSearchPaths(nil, a); !slices.Equal(got, []string{"/layer/formulas"}) {
		t.Fatalf("paths = %#v, want only the order layer", got)
	}
	if got := orderFormulaSearchPaths(nil, orders.Order{Name: "x", Formula: "mol-x"}); len(got) != 0 {
		t.Fatalf("paths = %#v, want none", got)
	}
}

// The configured slices are shared with cfg.FormulaLayers; adding the order's
// layer must not write through their spare capacity.
func TestOrderFormulaSearchPathsDoesNotMutateConfiguredLayers(t *testing.T) {
	backing := make([]string, 1, 4)
	backing[0] = "/configured/formulas"
	cfg := &config.City{FormulaLayers: config.FormulaLayers{City: backing}}
	a := orders.Order{Name: "x", Formula: "mol-x", FormulaLayer: "/adhoc/formulas"}

	_ = orderFormulaSearchPaths(cfg, a)

	if !slices.Equal(cfg.FormulaLayers.City, []string{"/configured/formulas"}) {
		t.Fatalf("cfg.FormulaLayers.City mutated: %#v", cfg.FormulaLayers.City)
	}
	if full := backing[:2]; full[1] != "" {
		t.Fatalf("spare capacity of the configured slice was written through: %#v", full)
	}
}

// End to end: the dispatcher compiles the molecule from the override.
func TestOrderDispatchWispUsesHigherConfiguredLayerFormula(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")

	cityDir := t.TempDir()
	builtinPack := filepath.Join(cityDir, "packs", "builtin")
	builtin := filepath.Join(builtinPack, "formulas")
	override := filepath.Join(cityDir, "packs", "override-pack", "formulas")
	writeOverrideFormula(t, builtin, "mol-digest-x", "STALE-BUILTIN")
	writeOverrideFormula(t, override, "mol-digest-x", "OVERRIDE")
	orderDir := filepath.Join(builtinPack, "orders")
	if err := os.MkdirAll(orderDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The order itself exists only in the builtin pack: no override of the order
	// file, only of the formula it references.
	writeFile(t, filepath.Join(orderDir, "digest-x.toml"), `[order]
formula = "mol-digest-x"
trigger = "cooldown"
interval = "1m"
pool = "worker"
`)

	cfg := &config.City{FormulaLayers: config.FormulaLayers{
		City: []string{builtin, override},
	}}

	var stderr bytes.Buffer
	ad := buildOrderDispatcher(nil, cityDir, cfg, events.Discard, &stderr)
	if ad == nil {
		t.Fatalf("expected non-nil dispatcher; stderr: %s", stderr.String())
	}
	mad := ad.(*memoryOrderDispatcher)
	if len(mad.aa) != 1 || mad.aa[0].FormulaLayer != builtin {
		t.Fatalf("fixture: want one order found in the builtin layer %q, got %#v", builtin, mad.aa)
	}

	ad.dispatch(context.Background(), cityDir, time.Now())
	ad.drain(context.Background())

	store, err := openStoreAtForCity(cityDir, cityDir)
	if err != nil {
		t.Fatalf("openStoreAtForCity: %v", err)
	}
	work := workBeadByOrderLabel(t, store, "order-run:digest-x")
	if strings.Contains(work.Description, "STALE-BUILTIN") || !strings.Contains(work.Description, "OVERRIDE") {
		t.Fatalf("molecule root description = %q, want it compiled from the override", work.Description)
	}
}
