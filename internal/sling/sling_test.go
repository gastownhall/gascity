package sling

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/agentutil"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	beadsexec "github.com/gastownhall/gascity/internal/beads/exec"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/formulatest"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/pidutil"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// --- Test helpers ---

type fakeRunnerRule struct {
	prefix string
	out    string
	err    error
}

type fakeRunner struct {
	calls []string
	dirs  []string
	envs  []map[string]string
	rules []fakeRunnerRule
}

type getErrStore struct {
	beads.Store
	err error
}

func (s *getErrStore) Get(_ string) (beads.Bead, error) {
	return beads.Bead{}, s.err
}

func newFakeRunner() *fakeRunner { return &fakeRunner{} }

func (r *fakeRunner) on(prefix string, err error) {
	r.rules = append(r.rules, fakeRunnerRule{prefix: prefix, err: err})
}

func (r *fakeRunner) run(dir, command string, env map[string]string) (string, error) {
	r.calls = append(r.calls, command)
	r.dirs = append(r.dirs, dir)
	r.envs = append(r.envs, env)
	for _, rule := range r.rules {
		if strings.Contains(command, rule.prefix) {
			return rule.out, rule.err
		}
	}
	return "", nil
}

func intPtr(v int) *int          { return &v }
func stringPtr(v string) *string { return &v }

func seededStore(ids ...string) *beads.MemStore {
	seed := make([]beads.Bead, 0, len(ids))
	for _, id := range ids {
		seed = append(seed, beads.Bead{
			ID:       id,
			Title:    id,
			Type:     "task",
			Status:   "open",
			Metadata: map[string]string{},
		})
	}
	return beads.NewMemStoreFrom(0, seed, nil)
}

// testResolver implements AgentResolver for tests using exact match.
type testResolver struct{}

func (testResolver) ResolveAgent(cfg *config.City, name, _ string) (config.Agent, bool) {
	for _, a := range cfg.Agents {
		if a.QualifiedName() == name || a.Name == name {
			return a, true
		}
	}
	return config.Agent{}, false
}

// testNotifier implements Notifier as a no-op.
type testNotifier struct{}

func (testNotifier) PokeController(_ string)      {}
func (testNotifier) PokeControlDispatch(_ string) {}

func testDeps(cfg *config.City, sp runtime.Provider, runner SlingRunner) SlingDeps {
	if cfg != nil && len(cfg.FormulaLayers.City) == 0 {
		cfg.FormulaLayers.City = []string{sharedTestFormulaDir}
	}
	return withStore(SlingDeps{
		CityName: "test-city",
		CityPath: sharedTestCityDir,
		Cfg:      cfg,
		SP:       sp,
		Runner:   runner,
		StoreRef: "city:test-city",
		Resolver: testResolver{},
		Notify:   testNotifier{},
	}, beads.NewMemStore())
}

// withStore is deps over one store s, as a single-store city wires it at city
// scope: s is the work store, and the graph and sessions stores collapse onto
// it.
func withStore(deps SlingDeps, s beads.Store) SlingDeps {
	deps.Store, deps.GraphStore, deps.Sessions = beadstest.Work(s), beadstest.Graph(s), beadstest.Sessions(s)
	return deps
}

func testOpts(a config.Agent, beadOrFormula string) SlingOpts {
	return SlingOpts{Target: a, BeadOrFormula: beadOrFormula}
}

var (
	sharedTestFormulaDir string
	sharedTestCityDir    string
)

const (
	slingTestFormulaDirPrefix = "gc-sling-test-formulas-pid"
	slingTestCityDirPrefix    = "gc-sling-test-city-pid"
)

func init() {
	tmpRoot := os.TempDir()
	sweepOrphanSlingPIDPrefixedDirs(tmpRoot, slingTestFormulaDirPrefix)
	sweepOrphanSlingPIDPrefixedDirs(tmpRoot, slingTestCityDirPrefix)

	dir, err := os.MkdirTemp("", slingPIDPrefixedTempPattern(slingTestFormulaDirPrefix))
	if err != nil {
		panic(err)
	}
	for _, name := range []string{
		"code-review", "mol-feature", "mol-polecat-work", "mol-do-work",
		"mol-refinery-patrol", "review", "build", "test-formula",
		"bad-formula", "mol-polecat-pr", "custom-formula",
		"mol-digest", "mol-cleanup", "mol-db-health", "mol-health-check",
		"my-formula", "convoy-formula",
	} {
		content := fmt.Sprintf("formula = %q\nversion = 1\n\n[[steps]]\nid = \"work\"\ntitle = \"Work\"\n", name)
		_ = os.WriteFile(filepath.Join(dir, name+".toml"), []byte(content), 0o644)
	}
	sharedTestFormulaDir = dir

	cityDir, err := os.MkdirTemp("", slingPIDPrefixedTempPattern(slingTestCityDirPrefix))
	if err != nil {
		panic(err)
	}
	sharedTestCityDir = cityDir
}

func TestMain(m *testing.M) {
	code := m.Run()
	_ = os.RemoveAll(sharedTestFormulaDir)
	_ = os.RemoveAll(sharedTestCityDir)
	os.Exit(code)
}

func slingPIDPrefixedTempPattern(prefix string) string {
	return prefix + strconv.Itoa(os.Getpid()) + "-*"
}

func slingPIDFromPrefixedDirName(name, prefix string) (int, bool) {
	if !strings.HasPrefix(name, prefix) {
		return 0, false
	}
	suffix := strings.TrimPrefix(name, prefix)
	end := 0
	for end < len(suffix) && suffix[end] >= '0' && suffix[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	if end < len(suffix) && suffix[end] != '-' {
		return 0, false
	}
	pid, err := strconv.Atoi(suffix[:end])
	if err != nil {
		return 0, false
	}
	return pid, true
}

func sweepOrphanSlingPIDPrefixedDirs(root, prefix string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	self := os.Getpid()
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, ok := slingPIDFromPrefixedDirName(e.Name(), prefix)
		if !ok || pid <= 0 || pid == self {
			continue
		}
		if pidutil.Alive(pid) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, e.Name()))
	}
}

// --- Pure helper tests ---

func TestBuildSlingCommandSling(t *testing.T) {
	tests := []struct {
		template string
		beadID   string
		want     string
	}{
		{"bd update {} --set-metadata gc.routed_to=mayor", "BL-42", "bd update 'BL-42' --set-metadata gc.routed_to=mayor"},
		{"bd update {} --add-label=pool:hw/polecat", "XY-7", "bd update 'XY-7' --add-label=pool:hw/polecat"},
		{"custom {} script {}", "ID-1", "custom 'ID-1' script 'ID-1'"},
	}
	for _, tt := range tests {
		got := BuildSlingCommand(tt.template, tt.beadID)
		if got != tt.want {
			t.Errorf("BuildSlingCommand(%q, %q) = %q, want %q", tt.template, tt.beadID, got, tt.want)
		}
	}
}

// TestBuildSlingCommandQuotesForThePlatformInterpreter pins that a bead ID
// reaches the command as one literal argument of the interpreter the command
// runs under (runtime.ShellQuote, whose contract is proven against each real
// interpreter) rather than POSIX quoting, which PowerShell reads as code.
func TestBuildSlingCommandQuotesForThePlatformInterpreter(t *testing.T) {
	for _, id := range []string{"it's", "x\u2019; New-Item -ItemType File -Path pwned; \u2019"} {
		if got, want := BuildSlingCommand("custom {} --flag", id), "custom "+runtime.ShellQuote(id)+" --flag"; got != want {
			t.Errorf("BuildSlingCommand(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestBuildSlingCommandForAgentParseErrorRedactsTemplate(t *testing.T) {
	cityPath := filepath.Join(t.TempDir(), "demo-city")
	a := config.Agent{Name: "worker"}
	template := "custom {} --route={{.Rig"

	got, warning := BuildSlingCommandForAgent("sling_query", template, "BL-42", cityPath, "", a, nil)

	if got != "custom 'BL-42' --route={{.Rig" {
		t.Fatalf("BuildSlingCommandForAgent() = %q, want %q", got, "custom 'BL-42' --route={{.Rig")
	}
	if !strings.Contains(warning, "sling_query") {
		t.Fatalf("warning missing field name: %q", warning)
	}
	if strings.Contains(warning, template) {
		t.Fatalf("warning should redact raw template, got %q", warning)
	}
}

func TestBuildSlingCommandForAgentExpandsPathContextPlaceholders(t *testing.T) {
	cityPath := filepath.Join(t.TempDir(), "demo-city")
	rigPath := filepath.Join(cityPath, "frontend")
	a := config.Agent{Name: "worker", Dir: "frontend"}
	rigs := []config.Rig{{Name: "frontend", Path: rigPath}}

	got, _ := BuildSlingCommandForAgent(
		"sling_query",
		"custom {} --route={{.CityName}}/{{.Rig}}/{{.AgentBase}}",
		"BL-42",
		cityPath,
		"",
		a,
		rigs,
	)

	if want := "custom 'BL-42' --route=demo-city/frontend/worker"; got != want {
		t.Fatalf("BuildSlingCommandForAgent() = %q, want %q", got, want)
	}
}

func TestCheckBeadStateCustomBDQueryNoIdempotency(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:    "route me",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(): %v", err)
	}

	result := CheckBeadState(store, bead.ID, config.Agent{
		Name:       "mayor",
		SlingQuery: "bd update {} --set-metadata gc.routed_to=mayor --set-metadata owner=ops",
	}, SlingDeps{})

	if result.Idempotent {
		t.Fatal("expected Idempotent=false for user-defined bd sling_query")
	}
	if len(result.Warnings) != 1 {
		t.Fatalf("expected 1 warning, got %d: %v", len(result.Warnings), result.Warnings)
	}
	if !strings.Contains(result.Warnings[0], "already routed") {
		t.Fatalf("expected routing warning, got %q", result.Warnings[0])
	}
}

func TestCheckBeadStatePinnedDefaultBDQueryRemainsIdempotent(t *testing.T) {
	store := beads.NewMemStore()
	convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create(convoy): %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:    "route me",
		Type:     "task",
		Status:   "open",
		ParentID: convoy.ID,
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(): %v", err)
	}

	result := CheckBeadState(store, bead.ID, config.Agent{
		Name:       "mayor",
		SlingQuery: "bd   update {}   --set-metadata gc.routed_to=mayor",
	}, SlingDeps{})

	if !result.Idempotent {
		t.Fatalf("expected Idempotent=true for pinned default sling_query, got %+v", result)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("expected no warnings for pinned default sling_query, got %v", result.Warnings)
	}
}

// TestCheckBeadStateRoutedWithoutConvoyIsNotIdempotent guards the recovery
// path: a bead with gc.routed_to set (e.g. declared via bd create --metadata
// rather than routed through gc sling) but no convoy parent must not be
// treated as idempotent — otherwise the caller skips finalize() and the work
// sits orphaned.
func TestCheckBeadStateRoutedWithoutConvoyIsNotIdempotent(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:    "route me",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(): %v", err)
	}

	result := CheckBeadState(store, bead.ID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

	if result.Idempotent {
		t.Fatalf("expected Idempotent=false when routed bead has no convoy parent, got %+v", result)
	}
}

func TestCheckBeadStateRoutedWithLiveTrackingConvoyIsIdempotent(t *testing.T) {
	store := beads.NewMemStore()
	convoy, err := store.Create(beads.Bead{Title: "auto convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create(convoy): %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:    "route me",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	if err := store.DepAdd(convoy.ID, bead.ID, "tracks"); err != nil {
		t.Fatalf("store.DepAdd(tracks): %v", err)
	}

	result := CheckBeadState(store, bead.ID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

	if !result.Idempotent {
		t.Fatalf("expected Idempotent=true when routed bead has live tracking convoy, got %+v", result)
	}
}

func TestCheckBeadStateRoutedWithSyntheticTrackingConvoyIsIdempotent(t *testing.T) {
	store := beads.NewMemStore()
	convoy, err := store.Create(beads.Bead{
		Title:    "input convoy",
		Type:     "convoy",
		Status:   "open",
		Metadata: map[string]string{"gc.synthetic": "true"},
	})
	if err != nil {
		t.Fatalf("store.Create(convoy): %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:    "route me",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	if err := store.DepAdd(convoy.ID, bead.ID, "tracks"); err != nil {
		t.Fatalf("store.DepAdd(tracks): %v", err)
	}

	result := CheckBeadState(store, bead.ID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

	if !result.Idempotent {
		t.Fatalf("expected Idempotent=true when routed bead has a live tracking convoy, got %+v", result)
	}
}

// TestCheckBeadStatePoolInstanceRoutedToCollapsedIdentityIsIdempotent guards
// the ga-79uuwq PoolName-bypass regression: a pool-instance agent's bead is
// stamped with the pool's collapsed identity (agentutil.RoutedToIdentity),
// not the instance's own raw QualifiedName. The idempotency check must
// resolve that same collapsed identity to recognize the bead as already
// routed, or every pool-instance sling would spuriously re-route work that
// was already correctly dispatched to the pool.
func TestCheckBeadStatePoolInstanceRoutedToCollapsedIdentityIsIdempotent(t *testing.T) {
	store := beads.NewMemStore()
	convoy, err := store.Create(beads.Bead{Title: "auto convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create(convoy): %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:    "route me",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{"gc.routed_to": "myrig/polecat"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	if err := store.DepAdd(convoy.ID, bead.ID, "tracks"); err != nil {
		t.Fatalf("store.DepAdd(tracks): %v", err)
	}

	poolInstance := config.Agent{Name: "polecat-2", Dir: "myrig", PoolName: "myrig/polecat"}
	result := CheckBeadState(store, bead.ID, poolInstance, withStore(SlingDeps{}, store))

	if !result.Idempotent {
		t.Fatalf("expected Idempotent=true when pool-instance bead is routed to the collapsed pool identity, got %+v", result)
	}
}

func TestCheckBeadStateRoutedWithClosedTrackingConvoyIsNotIdempotent(t *testing.T) {
	store := beads.NewMemStore()
	convoy, err := store.Create(beads.Bead{Title: "old convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create(convoy): %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:    "route me",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	if err := store.DepAdd(convoy.ID, bead.ID, "tracks"); err != nil {
		t.Fatalf("store.DepAdd(tracks): %v", err)
	}
	if err := store.Close(convoy.ID); err != nil {
		t.Fatalf("store.Close(convoy): %v", err)
	}

	result := CheckBeadState(store, bead.ID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

	if result.Idempotent {
		t.Fatalf("expected Idempotent=false when routed bead has only closed tracking convoy, got %+v", result)
	}
}

// TestCheckBeadStateRoutedWithClosedConvoyIsNotIdempotent ensures a prior
// convoy whose run has finished does not count as a live attachment — the
// next sling should still create a fresh convoy and poke the controller.
func TestCheckBeadStateRoutedWithClosedConvoyIsNotIdempotent(t *testing.T) {
	store := beads.NewMemStore()
	convoy, err := store.Create(beads.Bead{Title: "old convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create(convoy): %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:    "route me",
		Type:     "task",
		Status:   "open",
		ParentID: convoy.ID,
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	if err := store.Close(convoy.ID); err != nil {
		t.Fatalf("store.Close(convoy): %v", err)
	}

	result := CheckBeadState(store, bead.ID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

	if result.Idempotent {
		t.Fatalf("expected Idempotent=false when convoy parent is closed, got %+v", result)
	}
}

// depListErrStore wraps a real store but forces DepList to fail, simulating a
// transient store hiccup during the tracking-convoy lookup (#2987).
type depListErrStore struct {
	beads.Store
	err error
}

func (s depListErrStore) DepList(string, string) ([]beads.Dep, error) {
	return nil, s.err
}

// TestCheckBeadStateConvoyLookupErrorFailsClosed proves the fail-closed fix:
// when the tracking-convoy lookup errors (transient store failure), the routed
// bead is reported Idempotent with a surfaced warning instead of re-running
// finalize and minting a duplicate auto-convoy. Without the fix, the same
// setup returns Idempotent=false (convoy recovery), the #2987 silent-duplicate
// vector.
func TestCheckBeadStateConvoyLookupErrorFailsClosed(t *testing.T) {
	backing := beads.NewMemStore()
	bead, err := backing.Create(beads.Bead{
		Title:    "route me",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(): %v", err)
	}

	store := depListErrStore{Store: backing, err: errors.New("boom: store unavailable")}

	result := CheckBeadState(store, bead.ID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

	if !result.Idempotent {
		t.Fatalf("expected Idempotent=true (fail closed) on convoy-lookup error, got %+v", result)
	}
	if len(result.Warnings) == 0 {
		t.Fatalf("expected a surfaced warning on convoy-lookup error, got %+v", result)
	}
}

// parentGetErrStore forces q.Get(parentID) to fail with a chosen error while
// serving every other bead from the backing store, isolating the parent-read
// error path in needsConvoyRecovery.
type parentGetErrStore struct {
	beads.Store
	parentID string
	err      error
}

func (s parentGetErrStore) Get(id string) (beads.Bead, error) {
	if id == s.parentID {
		return beads.Bead{}, s.err
	}
	return s.Store.Get(id)
}

// TestNeedsConvoyRecoveryDistinguishesDeletedParent proves the F3 fix: a routed
// child whose parent is genuinely deleted (ErrNotFound) still needs finalize to
// re-run (Idempotent=false), because a persistently-missing parent is not a
// transient hiccup. A transient parent-read error, by contrast, fails closed
// (Idempotent=true + warning) so a store blip never mints a duplicate
// auto-convoy (#2987).
func TestNeedsConvoyRecoveryDistinguishesDeletedParent(t *testing.T) {
	newRoutedChild := func(t *testing.T, store beads.Store, parentID string) string {
		t.Helper()
		bead, err := store.Create(beads.Bead{
			Title:    "routed child",
			Type:     "task",
			Status:   "open",
			ParentID: parentID,
			Metadata: map[string]string{"gc.routed_to": "mayor"},
		})
		if err != nil {
			t.Fatalf("store.Create(): %v", err)
		}
		return bead.ID
	}

	t.Run("deleted parent triggers recovery", func(t *testing.T) {
		store := beads.NewMemStore()
		beadID := newRoutedChild(t, store, "gcg-deleted-parent")

		result := CheckBeadState(store, beadID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

		if result.Idempotent {
			t.Fatalf("expected Idempotent=false (recovery needed) for a routed child with a deleted parent, got %+v", result)
		}
	})

	t.Run("transient parent error fails closed", func(t *testing.T) {
		backing := beads.NewMemStore()
		beadID := newRoutedChild(t, backing, "gcg-parent")
		store := parentGetErrStore{Store: backing, parentID: "gcg-parent", err: errors.New("boom: store unavailable")}

		result := CheckBeadState(store, beadID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

		if !result.Idempotent {
			t.Fatalf("expected Idempotent=true (fail closed) on a transient parent-read error, got %+v", result)
		}
		if len(result.Warnings) == 0 {
			t.Fatalf("expected a surfaced warning on transient parent-read error, got %+v", result)
		}
	})
}

func TestCheckBeadStateRoutedWithWorkflowParentIsIdempotent(t *testing.T) {
	tests := []struct {
		name     string
		metadata map[string]string
	}{
		{
			name: "workflow kind",
			metadata: map[string]string{
				"gc.kind": "workflow",
			},
		},
		{
			name: "graph v2 contract",
			metadata: map[string]string{
				"gc.formula_contract": "graph.v2",
			},
		},
		{
			name: "workflow kind and graph v2 contract",
			metadata: map[string]string{
				"gc.kind":             "workflow",
				"gc.formula_contract": "graph.v2",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()
			parent, err := store.Create(beads.Bead{
				Title:    "workflow",
				Type:     "workflow",
				Status:   "in_progress",
				Metadata: tt.metadata,
			})
			if err != nil {
				t.Fatalf("store.Create(parent): %v", err)
			}
			bead, err := store.Create(beads.Bead{
				Title:    "workflow step",
				Type:     "task",
				Status:   "open",
				ParentID: parent.ID,
				Metadata: map[string]string{"gc.routed_to": "mayor"},
			})
			if err != nil {
				t.Fatalf("store.Create(bead): %v", err)
			}

			result := CheckBeadState(store, bead.ID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

			if !result.Idempotent {
				t.Fatalf("expected Idempotent=true for routed bead under workflow parent, got %+v", result)
			}
		})
	}
}

func TestCheckBeadStateRoutedWithNormalParentWithoutTrackingConvoyRecovers(t *testing.T) {
	store := beads.NewMemStore()
	parent, err := store.Create(beads.Bead{Title: "epic", Type: "epic", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create(parent): %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:    "epic child",
		Type:     "task",
		Status:   "open",
		ParentID: parent.ID,
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}

	result := CheckBeadState(store, bead.ID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

	if result.Idempotent {
		t.Fatalf("expected Idempotent=false for routed bead under normal parent with no tracking convoy, got %+v", result)
	}
}

func TestCheckBeadStatePoolLabelWithoutConvoyIsNotIdempotent(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:  "pool work",
		Type:   "task",
		Status: "open",
		Labels: []string{"pool:hw/polecat"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	a := config.Agent{
		Name:              "polecat",
		Dir:               "hw",
		MinActiveSessions: intPtr(1),
		MaxActiveSessions: intPtr(3),
	}

	result := CheckBeadState(store, bead.ID, a, withStore(SlingDeps{}, store))

	if result.Idempotent {
		t.Fatalf("expected Idempotent=false for pool label without convoy parent, got %+v", result)
	}
}

// TestCheckBeadStateReportsReadStatusAlongsideVerdict guards the #5927 batch
// fix: the check reports the status it read without changing its routing
// verdict, so a closed bead already routed to the target stays idempotent for
// single-bead sling and dry-run while DoSlingBatch can still skip it as no
// longer open.
func TestCheckBeadStateReportsReadStatusAlongsideVerdict(t *testing.T) {
	tests := []struct {
		name           string
		bead           beads.Bead
		status         string // applied after create; empty keeps the bead open
		wantIdempotent bool
		wantStatus     string
	}{
		{
			name:           "closed bead routed to the target stays idempotent",
			bead:           beads.Bead{Title: "done", Type: "task", Metadata: map[string]string{"gc.routed_to": "mayor"}},
			status:         "closed",
			wantIdempotent: true,
			wantStatus:     "closed",
		},
		{
			name:       "tombstoned unrouted bead",
			bead:       beads.Bead{Title: "gone", Type: "task"},
			status:     "tombstone",
			wantStatus: "tombstone",
		},
		{
			name:       "bead claimed by another actor",
			bead:       beads.Bead{Title: "taken", Type: "task", Assignee: "alice"},
			status:     "in_progress",
			wantStatus: "in_progress",
		},
		{
			name:           "open bead routed to the target",
			bead:           beads.Bead{Title: "queued", Type: "task", Metadata: map[string]string{"gc.routed_to": "mayor"}},
			wantIdempotent: true,
			wantStatus:     "open",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()
			bead, err := store.Create(tt.bead)
			if err != nil {
				t.Fatalf("store.Create(): %v", err)
			}
			if tt.status != "" {
				if err := store.Update(bead.ID, beads.UpdateOpts{Status: &tt.status}); err != nil {
					t.Fatalf("store.Update(): %v", err)
				}
			}

			result := CheckBeadStateWithOptions(store, bead.ID, config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store), BeadCheckOptions{NoConvoy: true})

			if result.Idempotent != tt.wantIdempotent {
				t.Errorf("Idempotent = %v, want %v (status must not change the routing verdict): %+v", result.Idempotent, tt.wantIdempotent, result)
			}
			if result.Status != tt.wantStatus {
				t.Errorf("Status = %q, want %q", result.Status, tt.wantStatus)
			}
		})
	}
}

// TestCheckBeadStateUnreadableBeadReportsNoStatus pins the empty Status that
// DoSlingBatch reads as "unknown, keep dispatching" rather than "no longer
// open".
func TestCheckBeadStateUnreadableBeadReportsNoStatus(t *testing.T) {
	store := &getErrStore{Store: beads.NewMemStore(), err: errors.New("boom: store unavailable")}

	result := CheckBeadState(store, "BL-1", config.Agent{Name: "mayor"}, withStore(SlingDeps{}, store))

	if result.Status != "" || result.Idempotent {
		t.Fatalf("CheckBeadState on an unreadable bead = %+v, want an empty result", result)
	}
}

func TestBeadPrefixSling(t *testing.T) {
	tests := []struct {
		id   string
		want string
	}{
		{"BL-42", "bl"},
		{"HW-1", "hw"},
		{"FE-123", "fe"},
		{"DEMO--42", "demo"},
		{"projectwrenunity-abc", "projectwrenunity"},
		{"A-B-C", "a"},
		{"A-", "a"},
		{"", ""},
		{"nohyphen", ""},
		{"-1", ""},
		{"pieces-annotator-x8o", "pieces-annotator"},
		{"pieces-annotator-a3f", "pieces-annotator"},
		{"pieces-cli-5b8i", "pieces-cli"},
		{" pieces-annotator-x8o ", "pieces-annotator"},
		{"my-cool-app-123", "my-cool-app"},
		{"beads-vscode-1", "beads-vscode"},
		{"vc-baseline-test", "vc"},
		{"pieces-annotator-baseline", "pieces"},
		// All-letter suffixes are ambiguous without city config.
		{"pieces-annotator-gnpgief", "pieces"},
	}
	for _, tt := range tests {
		got := BeadPrefix(tt.id)
		if got != tt.want {
			t.Errorf("BeadPrefix(%q) = %q, want %q", tt.id, got, tt.want)
		}
	}
}

func TestBeadPrefixForCityLongestMatch(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "agent", Path: "/agent", Prefix: "agent"},
			{Name: "agent-diagnostics", Path: "/ad", Prefix: "agent-diagnostics"},
			{Name: "pieces-annotator", Path: "/pa", Prefix: "pieces-annotator"},
			{Name: "fe", Path: "/fe", Prefix: "fe"},
		},
	}
	tests := []struct {
		id   string
		want string
	}{
		{"agent-diagnostics-hnn", "agent-diagnostics"},
		{"agent-diagnostics-spawn-storm", "agent-diagnostics"},
		{"pieces-annotator-gnpgief", "pieces-annotator"},
		{"agent-x1", "agent"},
		{"fe-42", "fe"},
		{"unknown-7", "unknown"}, // falls back to BeadPrefix.
		{"", ""},
	}
	for _, tt := range tests {
		got := BeadPrefixForCity(cfg, tt.id)
		if got != tt.want {
			t.Errorf("BeadPrefixForCity(%q) = %q, want %q", tt.id, got, tt.want)
		}
	}
}

func TestBeadPrefixForCityFallsBackToBeadPrefix(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "fe", Path: "/fe", Prefix: "fe"}},
	}
	// Unknown prefix -> fall back to BeadPrefix's config-free heuristic.
	if got := BeadPrefixForCity(cfg, "unknown-7"); got != "unknown" {
		t.Errorf("BeadPrefixForCity(unknown-7) = %q, want unknown", got)
	}
	// Nil cfg → fall back to BeadPrefix.
	if got := BeadPrefixForCity(nil, "fe-42"); got != "fe" {
		t.Errorf("BeadPrefixForCity(nil, fe-42) = %q, want fe", got)
	}
}

func TestLooksLikeConfiguredBeadIDAcceptsHyphenatedPrefix(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "agent-diagnostics", Path: "/ad", Prefix: "agent-diagnostics"},
		},
	}
	tests := []struct {
		id   string
		want bool
	}{
		{"agent-diagnostics-hnn", true},
		{"agent-diagnostics-h1", true},
		{"agent-diagnostics-12345678", true},   // 8-char numeric suffix.
		{"agent-diagnostics-123456789", false}, // 9-char suffix exceeds cap.
		{"agent-diagnostics-", false},          // empty suffix.
		{"agent-diagnostics-h.1", true},        // hierarchical .child.
		{"agent-diagnostics-h.x", true},
		{"agent-diagnostics-h.", true}, // trailing dot accepted (matches BeadIDParts).
		{"agent-diagnostics", false},   // no suffix dash.
	}
	for _, tt := range tests {
		got := LooksLikeConfiguredBeadID(cfg, tt.id)
		if got != tt.want {
			t.Errorf("LooksLikeConfiguredBeadID(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}

func TestLooksLikeConfiguredBeadIDPrefersLongestPrefix(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "agent", Path: "/agent", Prefix: "agent"},
			{Name: "agent-diagnostics", Path: "/ad", Prefix: "agent-diagnostics"},
		},
	}
	// Both prefixes can match "agent-diagnostics-h1" via the prefix-then-validate
	// rule, but matchConfiguredBeadPrefix must pick the longest.
	if !LooksLikeConfiguredBeadID(cfg, "agent-diagnostics-h1") {
		t.Fatal("LooksLikeConfiguredBeadID(agent-diagnostics-h1) = false, want true")
	}
	// "agent-x1" only matches the shorter "agent" prefix.
	if !LooksLikeConfiguredBeadID(cfg, "agent-x1") {
		t.Fatal("LooksLikeConfiguredBeadID(agent-x1) = false, want true")
	}
}

func TestLooksLikeConfiguredBeadIDRejectsUnknownPrefix(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "fe", Path: "/fe", Prefix: "fe"}},
	}
	cases := []string{
		"unknown-42",
		"code-review-please", // no rig "code" or "code-review" configured.
		"hello-world",
		"",
		"   ",
		"fe foo",  // whitespace.
		"fe-foo!", // non-alphanumeric suffix char.
	}
	for _, c := range cases {
		if LooksLikeConfiguredBeadID(cfg, c) {
			t.Errorf("LooksLikeConfiguredBeadID(%q) = true, want false", c)
		}
	}
}

func TestLooksLikeConfiguredBeadIDAcceptsHQPrefix(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test", Prefix: "HQ"},
	}
	if !LooksLikeConfiguredBeadID(cfg, "HQ-42") {
		t.Fatal("HQ-42 should be a configured bead ID")
	}
	if !LooksLikeConfiguredBeadID(cfg, "hq-abc") {
		t.Fatal("hq-abc should match HQ prefix case-insensitively")
	}
}

// Underscored rig prefixes (e.g. "live_docs") are common in real cities
// but were rejected by BeadIDParts' alpha-only prefix charset. The
// config-aware path matches against cfg.Rigs literally, so the broken
// charset gate is bypassed for any prefix the city has actually
// declared. Coverage parallels the bug-report cases: live_docs,
// migration_evals, scix_experiments, EnterpriseBench.
func TestLooksLikeConfiguredBeadIDAcceptsUnderscoredPrefix(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "live_docs", Path: "/ld", Prefix: "live_docs"},
			{Name: "migration_evals", Path: "/me", Prefix: "migration_evals"},
			{Name: "scix_experiments", Path: "/sx", Prefix: "scix_experiments"},
			{Name: "EnterpriseBench", Path: "/eb", Prefix: "EnterpriseBench"},
		},
	}
	tests := []struct {
		id   string
		want bool
	}{
		{"live_docs-5du", true},
		{"migration_evals-cns", true},
		{"scix_experiments-wqr.9.3", true}, // hierarchical .child suffix.
		{"EnterpriseBench-0rv.18", true},
		{"EnterpriseBench-0rv", true},
		{"live_docs-", false},    // empty suffix.
		{"live_docs", false},     // no suffix dash.
		{"unknown_rig-7", false}, // not in config.
	}
	for _, tt := range tests {
		got := LooksLikeConfiguredBeadID(cfg, tt.id)
		if got != tt.want {
			t.Errorf("LooksLikeConfiguredBeadID(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}

func TestBeadPrefixForCityHandlesUnderscoredPrefix(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "live_docs", Path: "/ld", Prefix: "live_docs"},
			{Name: "migration_evals", Path: "/me", Prefix: "migration_evals"},
		},
	}
	tests := []struct {
		id   string
		want string
	}{
		{"live_docs-5du", "live_docs"},
		{"migration_evals-cns", "migration_evals"},
		{"migration_evals-cns.1", "migration_evals"},
	}
	for _, tt := range tests {
		got := BeadPrefixForCity(cfg, tt.id)
		if got != tt.want {
			t.Errorf("BeadPrefixForCity(%q) = %q, want %q", tt.id, got, tt.want)
		}
	}
}

func TestRigDirForBeadHonorsUnderscoredPrefix(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "live_docs", Path: "/live-docs-rig", Prefix: "live_docs"},
		},
	}
	if got := RigDirForBead(cfg, "live_docs-5du"); got != "/live-docs-rig" {
		t.Errorf("RigDirForBead(live_docs-5du) = %q, want /live-docs-rig", got)
	}
}

// RigDirForBead returns "" in two distinct ways: the prefix doesn't
// parse at all (BeadPrefixForCity returns "") and the prefix parses
// but doesn't match any configured rig (BeadPrefix falls back to
// the config-free heuristic for unknown prefixes). Cover both so a regression
// that conflates the branches is caught.
func TestRigDirForBeadEmptyPrefixAndUnknownRig(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "fe", Path: "/fe", Prefix: "fe"}},
	}
	// Empty input → BeadPrefixForCity returns "", short-circuits.
	if got := RigDirForBead(cfg, ""); got != "" {
		t.Errorf("RigDirForBead(\"\") = %q, want \"\"", got)
	}
	// Unknown prefix that BeadPrefix's fallback parses ("unknown")
	// but is not a configured rig: hits the FindRigByPrefix=false
	// branch.
	if got := RigDirForBead(cfg, "unknown-7"); got != "" {
		t.Errorf("RigDirForBead(unknown-7) = %q, want \"\" (no matching rig)", got)
	}
}

// configuredBeadPrefixes skips rigs whose effective prefix is empty.
// Reaching that branch requires both an empty Name and Prefix —
// validated configs reject this, but the guard exists so a malformed
// or partially-applied config can't produce an "" entry that confuses
// equal-length tiebreaks in matchConfiguredBeadPrefix.
func TestConfiguredBeadPrefixesSkipsEmptyRigPrefix(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test", Prefix: "HQ"},
		Rigs: []config.Rig{
			{Name: "fe", Path: "/fe", Prefix: "fe"},
			{Name: "", Path: "/empty", Prefix: ""},
		},
	}
	got := configuredBeadPrefixes(cfg)
	want := []string{"HQ", "fe"}
	if len(got) != len(want) {
		t.Fatalf("configuredBeadPrefixes = %v, want %v (empty-prefix rig must be skipped)", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("configuredBeadPrefixes[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestRigDirForBeadHonorsHyphenatedPrefix(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "agent", Path: "/agent", Prefix: "agent"},
			{Name: "agent-diagnostics", Path: "/agent-diag", Prefix: "agent-diagnostics"},
		},
	}
	if got := RigDirForBead(cfg, "agent-diagnostics-hnn"); got != "/agent-diag" {
		t.Errorf("RigDirForBead = %q, want /agent-diag (longest configured prefix)", got)
	}
	if got := RigDirForBead(cfg, "agent-x1"); got != "/agent" {
		t.Errorf("RigDirForBead = %q, want /agent", got)
	}
}

func TestCheckCrossRigDetectsHyphenatedPrefixMismatch(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "agent", Path: "/agent", Prefix: "agent"},
			{Name: "agent-diagnostics", Path: "/ad", Prefix: "agent-diagnostics"},
		},
	}
	// First-dash BeadPrefix yields "agent" for "agent-diagnostics-hnn",
	// which falsely matches a worker in rig "agent" and lets cross-rig
	// routing through silently. The longest-prefix resolver returns
	// "agent-diagnostics", so the guard fires correctly.
	a := config.Agent{Name: "worker", Dir: "agent"}
	if msg := CheckCrossRig("agent-diagnostics-hnn", a, cfg); msg == "" {
		t.Error("expected cross-rig warning: bead in rig 'agent-diagnostics' routed to worker in rig 'agent' must not be silently permitted")
	}
}

func TestCheckCrossRigSling(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "myrig", Path: "/myrig", Prefix: "BL"},
			{Name: "other", Path: "/other", Prefix: "OT"},
		},
	}

	t.Run("same rig allowed", func(t *testing.T) {
		a := config.Agent{Name: "worker", Dir: "myrig"}
		if msg := CheckCrossRig("BL-42", a, cfg); msg != "" {
			t.Errorf("expected no warning, got %q", msg)
		}
	})

	t.Run("different rig blocked", func(t *testing.T) {
		a := config.Agent{Name: "worker", Dir: "other"}
		if msg := CheckCrossRig("BL-42", a, cfg); msg == "" {
			t.Error("expected cross-rig warning")
		}
	})

	t.Run("city agent no block", func(t *testing.T) {
		a := config.Agent{Name: "mayor"}
		if msg := CheckCrossRig("BL-42", a, cfg); msg != "" {
			t.Errorf("expected no warning, got %q", msg)
		}
	})
}

// TestCheckCrossRigMessageStatesRefusalAndRemedy pins the exact wording of
// the cross-rig refusal. The message must read as a refusal with a remedy,
// not a bare noun phrase — see ga-pjqysm: the previous text ("cross-rig
// routing — bead X (prefix Y) → agent Z (rig prefix W)") never said the
// sling was refused, never said nothing was routed, and never mentioned
// --force, so a blocked sling read as one more advisory line on stderr
// instead of an explained failure.
func TestCheckCrossRigMessageStatesRefusalAndRemedy(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "hello-world", Path: "/tmp/hw"}},
	}
	a := config.Agent{Name: "polecat", Dir: "hello-world"}

	got := CheckCrossRig("FE-123", a, cfg)
	want := `gc sling: refusing cross-rig route: bead FE-123 (prefix "fe") does not belong to hello-world/polecat (rig prefix "hw"); nothing was routed. Re-file the bead in that rig, pick a city-scope target, or pass --force to override.`
	if got != want {
		t.Errorf("CheckCrossRig message =\n%q\nwant\n%q", got, want)
	}
}

// --- DoSling integration tests (structured result) ---

func TestDoSlingBeadToFixedAgent(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	deps := testDeps(cfg, sp, runner.run)
	deps = withStore(deps, seededStore("BL-42"))
	result, err := DoSling(testOpts(a, "BL-42"), deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if result.BeadID != "BL-42" {
		t.Errorf("BeadID = %q, want BL-42", result.BeadID)
	}
	if result.Target != "mayor" {
		t.Errorf("Target = %q, want mayor", result.Target)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("got %d runner calls, want 1", len(runner.calls))
	}
}

// testCustomWorkQuery stands in for a pack.toml work_query override. The probe
// is faked in these tests, so only its presence matters: the postcondition
// runs for agents that override work_query and for no others.
const testCustomWorkQuery = "bd ready --label=lane:custom --unassigned --json"

// TestDoSlingFailsWhenBeadNotVisibleToTargetWorkQuery covers the stranded-bead
// bug (gastownhall/gascity issue behind ga-wvtgnv): routing succeeds but the
// target's own work_query — e.g. a pack.toml override that filters on a label
// this bead lacks — never surfaces the bead, so no worker ever picks it up.
// DoSling must fail loudly instead of returning success.
func TestDoSlingFailsWhenBeadNotVisibleToTargetWorkQuery(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), WorkQuery: testCustomWorkQuery}

	deps := testDeps(cfg, sp, runner.run)
	deps.Store = beadstest.Work(seededStore("BL-42"))
	deps.WorkQueryProbe = func(_ config.Agent) (string, error) {
		// Simulates a work_query whose label filter excludes this bead.
		return "[]", nil
	}
	_, err := DoSling(testOpts(a, "BL-42"), deps, nil)
	if err == nil {
		t.Fatal("DoSling error = nil, want error: bead routed but not visible to target's work_query")
	}
	var invisible *WorkQueryInvisibleError
	if !errors.As(err, &invisible) {
		t.Fatalf("DoSling error = %T %q, want *WorkQueryInvisibleError", err, err)
	}
	if invisible.BeadID != "BL-42" || invisible.Target != "mayor" {
		t.Errorf("WorkQueryInvisibleError = %+v, want BeadID BL-42 and Target mayor", *invisible)
	}
	if !strings.Contains(err.Error(), "BL-42") || !strings.Contains(err.Error(), "mayor") || !strings.Contains(err.Error(), "work_query") {
		t.Errorf("DoSling error = %q, want it to name the bead, the target, and work_query", err.Error())
	}
	if !strings.Contains(err.Error(), "was routed") {
		t.Errorf("DoSling error = %q, want it to say the bead was routed", err.Error())
	}
}

// TestDoSlingSucceedsWhenBeadVisibleToTargetWorkQuery guards against a false
// positive from the new postcondition check: when the target's work_query
// output does include the routed bead, DoSling must succeed exactly as it
// did before the postcondition check existed.
func TestDoSlingSucceedsWhenBeadVisibleToTargetWorkQuery(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), WorkQuery: testCustomWorkQuery}

	deps := testDeps(cfg, sp, runner.run)
	deps.Store = beadstest.Work(seededStore("BL-42"))
	deps.WorkQueryProbe = func(_ config.Agent) (string, error) {
		return `[{"id":"BL-42","status":"open"}]`, nil
	}
	result, err := DoSling(testOpts(a, "BL-42"), deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if result.BeadID != "BL-42" {
		t.Errorf("BeadID = %q, want BL-42", result.BeadID)
	}
	if len(result.BeadWarnings) != 0 || len(result.MetadataErrors) != 0 {
		t.Errorf("BeadWarnings = %q, MetadataErrors = %q, want neither", result.BeadWarnings, result.MetadataErrors)
	}
}

// TestDoSlingSkipsWorkQueryProbeForBuiltInWorkQuery pins the probe's scope. The
// built-in work_query is a serve-next selector: it prints the target's
// in-progress bead, or the first of a bounded routed tier, and exits. A bead
// correctly routed to a busy target is routinely absent from that output, so
// probing it would fail correct slings. Built-in targets are covered instead
// by the pre-route store-reachability check.
func TestDoSlingSkipsWorkQueryProbeForBuiltInWorkQuery(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	deps := testDeps(cfg, sp, runner.run)
	deps.Store = beadstest.Work(seededStore("BL-42"))
	probed := 0
	deps.WorkQueryProbe = func(_ config.Agent) (string, error) {
		probed++
		return "[]", nil
	}
	if _, err := DoSling(testOpts(a, "BL-42"), deps, nil); err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if probed != 0 {
		t.Errorf("WorkQueryProbe called %d times, want 0 for a target on the built-in work_query", probed)
	}
}

// TestDoSlingWarnsWhenWorkQueryListsOtherWork covers a busy target: its
// work_query returns work, just not the routed bead. A serve-next query does
// that legitimately, so the sling succeeds and only warns.
func TestDoSlingWarnsWhenWorkQueryListsOtherWork(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), WorkQuery: testCustomWorkQuery}

	deps := testDeps(cfg, sp, runner.run)
	deps.Store = beadstest.Work(seededStore("BL-42"))
	deps.WorkQueryProbe = func(_ config.Agent) (string, error) {
		return `[{"id":"BL-7","status":"in_progress"}]`, nil
	}
	result, err := DoSling(testOpts(a, "BL-42"), deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if len(result.BeadWarnings) != 1 {
		t.Fatalf("BeadWarnings = %q, want exactly one work_query warning", result.BeadWarnings)
	}
	if w := result.BeadWarnings[0]; !strings.Contains(w, "BL-42") || !strings.Contains(w, "mayor") || !strings.Contains(w, "work_query") {
		t.Errorf("BeadWarnings[0] = %q, want it to name the bead, the target, and work_query", w)
	}
}

// TestDoSlingToleratesWorkQueryMissForBeadThatIsNotUnclaimedReadyWork covers
// every state in which a correctly routed bead is legitimately absent from a
// work_query that reports no work: it is waiting on a blocker, deferred, held
// for a person or an external condition, or a pool worker claimed it while the
// probe ran. Only an open, unassigned, unheld, ready bead is stranded.
func TestDoSlingToleratesWorkQueryMissForBeadThatIsNotUnclaimedReadyWork(t *testing.T) {
	bead := func(mutate func(*beads.Bead)) beads.Bead {
		b := beads.Bead{ID: "BL-42", Title: "BL-42", Type: "task", Status: "open", Metadata: map[string]string{}}
		if mutate != nil {
			mutate(&b)
		}
		return b
	}
	tests := []struct {
		name string
		seed []beads.Bead
		deps []beads.Dep
		// duringProbe runs inside the probe, after routing has committed.
		duringProbe func(*testing.T, *beads.MemStore)
	}{
		{
			name: "blocked by an open dependency",
			seed: []beads.Bead{bead(nil), {ID: "BL-1", Title: "BL-1", Type: "task", Status: "open", Metadata: map[string]string{}}},
			deps: []beads.Dep{{IssueID: "BL-42", DependsOnID: "BL-1", Type: "blocks"}},
		},
		{
			name: "deferred",
			seed: []beads.Bead{bead(func(b *beads.Bead) { b.IndefinitelyDeferred = true })},
		},
		{
			name: "held for an external condition",
			seed: []beads.Bead{bead(func(b *beads.Bead) { b.Labels = []string{beadmeta.HoldExternalLabel} })},
		},
		{
			name: "held by a label in another case",
			seed: []beads.Bead{bead(func(b *beads.Bead) { b.Labels = []string{"Hold:External"} })},
		},
		{
			name: "held by a padded label",
			seed: []beads.Bead{bead(func(b *beads.Bead) { b.Labels = []string{" hold:external "} })},
		},
		{
			name: "claimed while the probe ran",
			seed: []beads.Bead{bead(nil)},
			duringProbe: func(t *testing.T, store *beads.MemStore) {
				t.Helper()
				if err := store.Update("BL-42", beads.UpdateOpts{Status: stringPtr("in_progress"), Assignee: stringPtr("worker-1")}); err != nil {
					t.Fatalf("claiming BL-42: %v", err)
				}
			},
		},
		{
			name: "assigned while the probe ran",
			seed: []beads.Bead{bead(nil)},
			duringProbe: func(t *testing.T, store *beads.MemStore) {
				t.Helper()
				if err := store.Update("BL-42", beads.UpdateOpts{Assignee: stringPtr("worker-1")}); err != nil {
					t.Fatalf("assigning BL-42: %v", err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := newFakeRunner()
			sp := runtime.NewFake()
			cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
			a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), WorkQuery: testCustomWorkQuery}

			store := beads.NewMemStoreFrom(0, tt.seed, tt.deps)
			deps := testDeps(cfg, sp, runner.run)
			deps.Store = beadstest.Work(store)
			deps.WorkQueryProbe = func(_ config.Agent) (string, error) {
				if tt.duringProbe != nil {
					tt.duringProbe(t, store)
				}
				return "[]", nil
			}
			result, err := DoSling(testOpts(a, "BL-42"), deps, nil)
			if err != nil {
				t.Fatalf("DoSling error = %v, want nil: the bead is not unclaimed ready work", err)
			}
			if len(result.BeadWarnings) != 0 {
				t.Errorf("BeadWarnings = %q, want none", result.BeadWarnings)
			}
		})
	}
}

// TestDoSlingRecordsWorkQueryProbeErrorWithoutFailing pins the fail-open
// contract for probe infrastructure errors. By the time the probe runs the
// route is written and the controller poked, so a timeout or a flaky store
// read must not report the committed dispatch as a failure.
func TestDoSlingRecordsWorkQueryProbeErrorWithoutFailing(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), WorkQuery: testCustomWorkQuery}

	deps := testDeps(cfg, sp, runner.run)
	deps.Store = beadstest.Work(seededStore("BL-42"))
	deps.WorkQueryProbe = func(_ config.Agent) (string, error) {
		return "", errors.New("work query timed out")
	}
	result, err := DoSling(testOpts(a, "BL-42"), deps, nil)
	if err != nil {
		t.Fatalf("DoSling error = %v, want nil: a probe failure must not fail a committed route", err)
	}
	if result.BeadID != "BL-42" {
		t.Errorf("BeadID = %q, want BL-42", result.BeadID)
	}
	if len(result.MetadataErrors) != 1 {
		t.Fatalf("MetadataErrors = %q, want exactly one probe error", result.MetadataErrors)
	}
	if e := result.MetadataErrors[0]; !strings.Contains(e, "BL-42") || !strings.Contains(e, "mayor") || !strings.Contains(e, "work query timed out") {
		t.Errorf("MetadataErrors[0] = %q, want it to name the bead, the target, and the probe error", e)
	}
}

// readyErrStore fails Ready while delegating everything else.
type readyErrStore struct {
	beads.Store
	err error
}

func (s *readyErrStore) Ready(_ ...beads.ReadyQuery) ([]beads.Bead, error) {
	return nil, s.err
}

// TestDoSlingWarnsWhenReadinessOfUnsurfacedBeadIsUnknown covers the fallback
// when the store cannot say whether the unsurfaced bead is ready: the strand
// is unproven, so the sling succeeds with a warning instead of an error.
func TestDoSlingWarnsWhenReadinessOfUnsurfacedBeadIsUnknown(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), WorkQuery: testCustomWorkQuery}

	deps := testDeps(cfg, sp, runner.run)
	deps.Store = beadstest.Work(&readyErrStore{Store: seededStore("BL-42"), err: errors.New("ready read failed")})
	deps.WorkQueryProbe = func(_ config.Agent) (string, error) {
		return "[]", nil
	}
	result, err := DoSling(testOpts(a, "BL-42"), deps, nil)
	if err != nil {
		t.Fatalf("DoSling error = %v, want nil: readiness is unknown", err)
	}
	if len(result.BeadWarnings) != 1 {
		t.Fatalf("BeadWarnings = %q, want exactly one readiness warning", result.BeadWarnings)
	}
	if w := result.BeadWarnings[0]; !strings.Contains(w, "BL-42") || !strings.Contains(w, "ready read failed") {
		t.Errorf("BeadWarnings[0] = %q, want it to name the bead and the store error", w)
	}
}

// TestClassifyWorkQueryOutput pins how a work_query's raw output is read. The
// no-work verdicts are exactly the outputs gc hook treats as no ready work.
// JSON output is matched structurally on each entry's id, so a bead id that
// appears in another field or prefixes a longer id is not a match. Output gc
// hook cannot parse is matched on the bead id as a whole token instead of
// failing closed.
func TestClassifyWorkQueryOutput(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   workQueryVerdict
	}{
		{name: "empty", output: "", want: workQueryNoWork},
		{name: "whitespace", output: "  \n\t", want: workQueryNoWork},
		{name: "bd no-work line", output: "No ready work found\n", want: workQueryNoWork},
		{name: "empty array", output: "[]", want: workQueryNoWork},
		{name: "null", output: "null", want: workQueryNoWork},
		{name: "empty object", output: "{}", want: workQueryNoWork},
		{name: "single object is the bead", output: `{"id":"BL-42","status":"open"}`, want: workQueryListsBead},
		{name: "single object is another bead", output: `{"id":"BL-7"}`, want: workQueryListsOther},
		{name: "array lists the bead", output: `[{"id":"BL-7"},{"id":"BL-42"}]`, want: workQueryListsBead},
		{name: "array lists a longer id", output: `[{"id":"BL-421"}]`, want: workQueryListsOther},
		{name: "array mentions the bead outside id", output: `[{"id":"BL-7","parent":"BL-42"}]`, want: workQueryListsOther},
		{name: "plain id", output: "BL-42\n", want: workQueryListsBead},
		{name: "plain text naming the bead", output: "next: BL-42 (open)", want: workQueryListsBead},
		{name: "plain text ending a sentence with the bead", output: "serving BL-42.", want: workQueryListsBead},
		{name: "plain text naming a longer id", output: "next: BL-421", want: workQueryListsOther},
		{name: "plain text naming another bead", output: "next: BL-7", want: workQueryListsOther},
		{name: "json behind stray stdout", output: "cache warm\n[{\"id\":\"BL-42\"}]", want: workQueryListsBead},
		{name: "json string scalar", output: `"BL-42"`, want: workQueryListsBead},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyWorkQueryOutput(tt.output, "BL-42"); got != tt.want {
				t.Errorf("classifyWorkQueryOutput(%q) = %v, want %v", tt.output, got, tt.want)
			}
		})
	}
}

func TestDoSlingSuspendedAgentWarns(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), Suspended: true}

	deps := testDeps(cfg, sp, runner.run)
	deps = withStore(deps, seededStore("BL-42"))
	result, err := DoSling(testOpts(a, "BL-42"), deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if !result.AgentSuspended {
		t.Error("expected AgentSuspended=true")
	}
}

func TestDoSlingSuspendedRigWarns(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "myrig", Suspended: true}},
	}
	a := config.Agent{Name: "polecat", Dir: "myrig", MaxActiveSessions: intPtr(1)}

	deps := testDeps(cfg, sp, runner.run)
	deps = withStore(deps, seededStore("my-42"))
	result, err := DoSling(testOpts(a, "my-42"), deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if result.SuspendedRig != "myrig" {
		t.Errorf("SuspendedRig = %q, want %q", result.SuspendedRig, "myrig")
	}
	if result.AgentSuspended {
		t.Error("expected AgentSuspended=false: only the rig is suspended, not the agent")
	}
}

func TestDoSlingSuspendedRigForce(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "myrig", Suspended: true}},
	}
	a := config.Agent{Name: "polecat", Dir: "myrig", MaxActiveSessions: intPtr(1)}

	deps := testDeps(cfg, sp, runner.run)
	deps = withStore(deps, seededStore("my-42"))
	opts := testOpts(a, "my-42")
	opts.Force = true
	result, err := DoSling(opts, deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if result.SuspendedRig != "" {
		t.Errorf("SuspendedRig = %q, want empty with --force", result.SuspendedRig)
	}
}

func TestDoSlingLiveRigNoSuspendedRigWarning(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "myrig"}},
	}
	a := config.Agent{Name: "polecat", Dir: "myrig", MaxActiveSessions: intPtr(1)}

	deps := testDeps(cfg, sp, runner.run)
	deps = withStore(deps, seededStore("my-42"))
	result, err := DoSling(testOpts(a, "my-42"), deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if result.SuspendedRig != "" {
		t.Errorf("SuspendedRig = %q, want empty for live rig", result.SuspendedRig)
	}
}

func TestDoSlingSuspendedRigWarnsEvenOnFailure(t *testing.T) {
	// Mirrors TestDoSlingSuspendedAgentWarnsEvenOnFailure: the warning flag
	// must survive a routing failure so the CLI can still display it.
	runner := newFakeRunner()
	runner.on("bd update", fmt.Errorf("runner failed"))
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs:      []config.Rig{{Name: "myrig", Suspended: true}},
	}
	a := config.Agent{Name: "polecat", Dir: "myrig", MaxActiveSessions: intPtr(1)}

	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, seededStore("my-1"))
	result, err := DoSling(testOpts(a, "my-1"), deps, nil)

	if err == nil {
		t.Fatal("expected runner error")
	}
	if result.SuspendedRig != "myrig" {
		t.Errorf("SuspendedRig = %q, want %q even when routing fails", result.SuspendedRig, "myrig")
	}
}

func TestDoSlingRunnerError(t *testing.T) {
	runner := newFakeRunner()
	runner.on("bd update", fmt.Errorf("runner failed"))
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	deps := testDeps(cfg, sp, runner.run)
	deps = withStore(deps, seededStore("BL-42"))
	_, err := DoSling(testOpts(a, "BL-42"), deps, nil)

	if err == nil {
		t.Fatal("expected error from runner failure")
	}
}

func TestDoSlingFormulaToAgent(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	deps := testDeps(cfg, sp, runner.run)
	result, err := DoSling(SlingOpts{
		Target:        a,
		BeadOrFormula: "code-review",
		IsFormula:     true,
	}, deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if result.Method != "formula" {
		t.Errorf("Method = %q, want formula", result.Method)
	}
	if result.BeadID == "" {
		t.Error("expected non-empty BeadID (wisp root)")
	}
}

func TestDoSlingFormulaToPoolRejectsLegacyMoleculeRoot(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "polecat", MaxActiveSessions: intPtr(3)}

	deps := testDeps(cfg, sp, runner.run)
	_, err := DoSling(SlingOpts{
		Target:        a,
		BeadOrFormula: "code-review",
		IsFormula:     true,
	}, deps, nil)
	if err == nil {
		t.Fatal("DoSling error = nil, want legacy molecule-root pool rejection")
	}
	if !strings.Contains(err.Error(), "root is a molecule container") {
		t.Fatalf("DoSling error = %q, want Ready-visible root guidance", err.Error())
	}
}

func TestDoSlingFormulaToPoolAllowsRootOnlyReadySurface(t *testing.T) {
	formulaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(formulaDir, "root-only.toml"), []byte(`
formula = "root-only"
version = 1
phase = "vapor"

[[steps]]
id = "work"
title = "Work"
`), 0o644); err != nil {
		t.Fatalf("write root-only formula: %v", err)
	}

	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace:     config.Workspace{Name: "test-city"},
		FormulaLayers: config.FormulaLayers{City: []string{formulaDir}},
	}
	a := config.Agent{Name: "agent-a", MaxActiveSessions: intPtr(3)}

	deps := testDeps(cfg, sp, runner.run)
	result, err := DoSling(SlingOpts{
		Target:        a,
		BeadOrFormula: "root-only",
		IsFormula:     true,
	}, deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if result.Method != "formula" {
		t.Errorf("Method = %q, want formula", result.Method)
	}
	if result.BeadID == "" {
		t.Fatal("expected non-empty root-only wisp ID")
	}
}

func TestDoSlingFormulaToSingleSessionAgentSkipsPoolDemand(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	deps := testDeps(cfg, sp, runner.run)
	result, err := DoSling(SlingOpts{
		Target:        a,
		BeadOrFormula: "code-review",
		IsFormula:     true,
	}, deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	root, err := deps.Store.Get(result.BeadID)
	if err != nil {
		t.Fatalf("Get(%s): %v", result.BeadID, err)
	}
	if got, ok := root.Metadata["gc.pool_demand"]; ok {
		t.Errorf("wisp root gc.pool_demand = %q, want absent", got)
	}
}

func TestBuildSlingFormulaVarsSeedsRoutingNamespace(t *testing.T) {
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), newFakeRunner().run)

	vars := BuildSlingFormulaVars("mol-polecat-work", "HW-42", nil, config.Agent{
		Name:        "polecat",
		Dir:         "hw",
		BindingName: "gastown",
	}, deps)

	if got := vars["rig_name"]; got != "hw" {
		t.Fatalf("rig_name var = %q, want hw", got)
	}
	if got := vars["binding_name"]; got != "gastown" {
		t.Fatalf("binding_name var = %q, want gastown", got)
	}
	if got := vars["binding_prefix"]; got != "gastown." {
		t.Fatalf("binding_prefix var = %q, want gastown.", got)
	}
}

func TestBuildSlingFormulaVarsPreservesExplicitRoutingNamespace(t *testing.T) {
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), newFakeRunner().run)

	vars := BuildSlingFormulaVars("mol-polecat-work", "HW-42", []string{
		"rig_name=override-rig",
		"binding_name=override-binding",
		"binding_prefix=override.",
	}, config.Agent{
		Name:        "polecat",
		Dir:         "hw",
		BindingName: "gastown",
	}, deps)

	if got := vars["rig_name"]; got != "override-rig" {
		t.Fatalf("rig_name var = %q, want override-rig", got)
	}
	if got := vars["binding_name"]; got != "override-binding" {
		t.Fatalf("binding_name var = %q, want override-binding", got)
	}
	if got := vars["binding_prefix"]; got != "override." {
		t.Fatalf("binding_prefix var = %q, want override.", got)
	}
}

func TestBuildSlingFormulaVarsSeedsEmptyRoutingNamespaceForUnboundAgent(t *testing.T) {
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), newFakeRunner().run)

	vars := BuildSlingFormulaVars("mol-deacon-patrol", "CITY-42", nil, config.Agent{
		Name: "deacon",
	}, deps)

	for _, key := range []string{"rig_name", "binding_name", "binding_prefix"} {
		got, ok := vars[key]
		if !ok || got != "" {
			t.Fatalf("%s var = %q, %v; want empty string, true", key, got, ok)
		}
	}
}

func TestDoSlingCrossRigBlocks(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs: []config.Rig{
			{Name: "myrig", Path: "/myrig", Prefix: "BL"},
			{Name: "other", Path: "/other", Prefix: "OT"},
		},
	}
	a := config.Agent{Name: "worker", Dir: "other", MaxActiveSessions: intPtr(1)}

	deps := testDeps(cfg, sp, runner.run)
	deps = withStore(deps, seededStore("BL-42"))
	_, err := DoSling(testOpts(a, "BL-42"), deps, nil)

	if err == nil {
		t.Fatal("expected cross-rig error")
	}
	if len(runner.calls) != 0 {
		t.Error("runner should not have been called")
	}
}

func TestDoSlingIdempotent(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	store := beads.NewMemStore()
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy", Status: "open"})
	b, _ := store.Create(beads.Bead{
		Title:    "test",
		ParentID: convoy.ID,
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})

	deps := testDeps(cfg, sp, runner.run)
	deps = withStore(deps, store)
	result, err := DoSling(testOpts(a, b.ID), deps, store)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if !result.Idempotent {
		t.Error("expected Idempotent=true")
	}
	if len(runner.calls) != 0 {
		t.Error("runner should not have been called")
	}
}

// TestOnFormulaNeedsAttachmentAppliesToDefaultSlingFormula guards the
// broadened usesFormulaBackedRoute check in onFormulaNeedsAttachment: a
// target's configured default_sling_formula must reach the same
// routed-raw-needs-attach decision as an explicit --on formula. Before this
// guard covered both routes, a bead slung with no --on flag onto a target
// with default_sling_formula set would be treated as a settled idempotent
// no-op forever, even though it was only ever routed raw and never fanned
// into a molecule.
func TestOnFormulaNeedsAttachmentAppliesToDefaultSlingFormula(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:    "work",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create: %v", err)
	}

	a := config.Agent{Name: "mayor", DefaultSlingFormula: stringPtr("code-review")}
	opts := SlingOpts{Target: a, BeadOrFormula: bead.ID}
	deps := withStore(SlingDeps{}, store)

	decision, err := onFormulaNeedsAttachment(opts, store, deps)
	if err != nil {
		t.Fatalf("onFormulaNeedsAttachment error: %v", err)
	}
	if !decision.NeedsAttach {
		t.Fatalf("decision = %+v, want NeedsAttach=true via target's default_sling_formula (no explicit --on)", decision)
	}
}

// TestDoSlingSkippedForClaimWarningNamesDefaultFormula guards the
// SkippedForClaim warning text reached via a target's default_sling_formula
// (no explicit --on). The message interpolates opts.OnFormula, which is
// empty on this path — before this is fixed it renders "--on  was skipped"
// (double space, no formula named) instead of naming the default formula
// that was actually skipped.
func TestDoSlingSkippedForClaimWarningNamesDefaultFormula(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), DefaultSlingFormula: stringPtr("code-review")}

	store := beads.NewMemStore()
	convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create(convoy): %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:    "test",
		ParentID: convoy.ID,
		Assignee: "mayor",
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}

	deps := testDeps(cfg, sp, runner.run)
	deps = withStore(deps, store)
	result, err := DoSling(testOpts(a, bead.ID), deps, store)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if !result.Idempotent {
		t.Fatalf("expected Idempotent=true (claimed by target, no molecule attached: skip, not fail), got %+v", result)
	}
	if len(runner.calls) != 0 {
		t.Error("runner should not have been called")
	}

	var named bool
	for _, w := range result.BeadWarnings {
		if strings.Contains(w, "--on  was skipped") {
			t.Fatalf("BeadWarnings contains %q: still renders the empty explicit --on flag instead of the target's default_sling_formula name", w)
		}
		if strings.Contains(w, "code-review") {
			named = true
		}
	}
	if !named {
		t.Fatalf("BeadWarnings = %v, want a warning naming the skipped default formula %q", result.BeadWarnings, "code-review")
	}
}

// TestDoSlingClosedBeadKeepsSingleBeadVerdict guards the scope of the #5927
// fix: only DoSlingBatch skips on the status the check reads, so single-bead
// sling of a closed bead keeps its routing verdict. A closed bead already
// routed to or claimed by the target stays an idempotent no-op instead of
// being dispatched again under a new auto-convoy or getting a molecule
// attached to closed work.
func TestDoSlingClosedBeadKeepsSingleBeadVerdict(t *testing.T) {
	tests := []struct {
		name           string
		noConvoy       bool
		parentConvoy   bool
		assignee       string
		defaultFormula string
		wantWarning    string
	}{
		{name: "routed with no convoy", noConvoy: true},
		{name: "routed under an open parent convoy", parentConvoy: true},
		{
			name:           "claimed with a default formula",
			parentConvoy:   true,
			assignee:       "mayor",
			defaultFormula: "code-review",
			wantWarning:    "was skipped to avoid re-attaching",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := newFakeRunner()
			cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
			a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
			if tt.defaultFormula != "" {
				a.DefaultSlingFormula = stringPtr(tt.defaultFormula)
			}

			store := beads.NewMemStore()
			var parentID string
			if tt.parentConvoy {
				convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy", Status: "open"})
				if err != nil {
					t.Fatalf("store.Create(convoy): %v", err)
				}
				parentID = convoy.ID
			}
			bead, err := store.Create(beads.Bead{
				Title:    "done",
				ParentID: parentID,
				Assignee: tt.assignee,
				Metadata: map[string]string{"gc.routed_to": "mayor"},
			})
			if err != nil {
				t.Fatalf("store.Create(bead): %v", err)
			}
			if err := store.Close(bead.ID); err != nil {
				t.Fatalf("store.Close(): %v", err)
			}
			before, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
			if err != nil {
				t.Fatalf("store.List(): %v", err)
			}

			deps := testDeps(cfg, runtime.NewFake(), runner.run)
			deps = withStore(deps, store)
			opts := testOpts(a, bead.ID)
			opts.NoConvoy = tt.noConvoy
			result, err := DoSling(opts, deps, store)
			if err != nil {
				t.Fatalf("DoSling error: %v", err)
			}

			if !result.Idempotent {
				t.Errorf("expected Idempotent=true for a closed bead already routed to the target, got %+v", result)
			}
			if len(runner.calls) != 0 {
				t.Errorf("runner should not have been called, got %v", runner.calls)
			}
			after, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
			if err != nil {
				t.Fatalf("store.List(): %v", err)
			}
			if len(after) != len(before) {
				t.Errorf("store holds %d beads after DoSling, want %d: no convoy or molecule may be created", len(after), len(before))
			}
			got, err := store.Get(bead.ID)
			if err != nil {
				t.Fatalf("store.Get(): %v", err)
			}
			if mol := got.Metadata["molecule_id"]; mol != "" {
				t.Errorf("closed bead got molecule_id %q, want none", mol)
			}
			if tt.wantWarning != "" && !slices.ContainsFunc(result.BeadWarnings, func(w string) bool {
				return strings.Contains(w, tt.wantWarning)
			}) {
				t.Errorf("BeadWarnings = %v, want one containing %q", result.BeadWarnings, tt.wantWarning)
			}
		})
	}
}

func TestCheckBatchBurnOutputsWarn(t *testing.T) {
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		{ID: "BL-2", Type: "task", Status: "open"},
		{ID: "MOL-1", Type: "molecule", Status: "open", ParentID: "BL-2"},
	}, nil)
	child := beads.Bead{ID: "BL-2", Status: "open", Assignee: ""}
	var result SlingResult
	// Pass store as both the store and querier (MemStore implements BeadChildQuerier)
	err := checkBatchNoMoleculeChildren(store, []beads.Bead{child}, withStore(SlingDeps{}, store).attachmentScope(), &result, false)
	t.Logf("err=%v autoburned=%d", err, len(result.AutoBurned))
	if len(result.AutoBurned) == 0 {
		t.Error("expected auto-burn")
	}
	if result.AutoBurned[0] != "MOL-1" {
		t.Errorf("AutoBurned[0] = %q, want MOL-1", result.AutoBurned[0])
	}
}

func TestCheckNoMoleculeChildrenRejectsLiveWorkflowWithoutForce(t *testing.T) {
	store := beads.NewMemStore()
	source, err := store.Create(beads.Bead{Title: "source", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := store.Create(beads.Bead{
		Title:  "workflow",
		Type:   "task",
		Status: "in_progress",
		Metadata: map[string]string{
			"gc.kind":           "workflow",
			"gc.source_bead_id": source.ID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.Create(beads.Bead{
		Title:  "child",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			"gc.root_bead_id": root.ID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(source.ID, "workflow_id", root.ID); err != nil {
		t.Fatalf("SetMetadata(workflow_id): %v", err)
	}

	var result SlingResult
	err = checkNoMoleculeChildren(store, source.ID, withStore(SlingDeps{}, store).attachmentScope(), &result, false)
	if err == nil {
		t.Fatal("checkNoMoleculeChildren error = nil, want workflow conflict")
	}
	var conflictErr *sourceworkflow.ConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("checkNoMoleculeChildren error = %v, want ConflictError", err)
	}
	if conflictErr.SourceBeadID != source.ID || len(conflictErr.WorkflowIDs) != 1 || conflictErr.WorkflowIDs[0] != root.ID {
		t.Fatalf("ConflictError = %#v, want source=%s workflow=%s", conflictErr, source.ID, root.ID)
	}
	if len(result.AutoBurned) != 0 {
		t.Fatalf("AutoBurned = %#v, want empty", result.AutoBurned)
	}
	updatedRoot, err := store.Get(root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedRoot.Status != root.Status {
		t.Fatalf("root status = %q, want %q", updatedRoot.Status, root.Status)
	}
	updatedChild, err := store.Get(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedChild.Status != child.Status {
		t.Fatalf("child status = %q, want %q", updatedChild.Status, child.Status)
	}
	updatedSource, err := store.Get(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := updatedSource.Metadata["workflow_id"]; got != root.ID {
		t.Fatalf("source workflow_id = %q, want %q", got, root.ID)
	}
}

func TestDoSlingValidatesRequiredDeps(t *testing.T) {
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	opts := testOpts(a, "BL-42")

	t.Run("nil Cfg", func(t *testing.T) {
		deps := testDeps(nil, nil, nil)
		deps.Cfg = nil
		_, err := DoSling(opts, deps, nil)
		if err == nil || !strings.Contains(err.Error(), "Cfg") {
			t.Errorf("expected Cfg validation error, got %v", err)
		}
	})

	t.Run("nil Store", func(t *testing.T) {
		deps := testDeps(&config.City{}, nil, nil)
		deps = withStore(deps, nil)
		_, err := DoSling(opts, deps, nil)
		if err == nil || !strings.Contains(err.Error(), "Store") {
			t.Errorf("expected Store validation error, got %v", err)
		}
	})

	t.Run("nil Runner", func(t *testing.T) {
		deps := testDeps(&config.City{}, nil, nil)
		deps.Runner = nil
		_, err := DoSling(opts, deps, nil)
		if err == nil || !strings.Contains(err.Error(), "Runner") {
			t.Errorf("expected Runner validation error, got %v", err)
		}
	})
}

func TestDoSlingCustomSlingQueryExpandsTemplateContext(t *testing.T) {
	runner := newFakeRunner()
	cityPath := filepath.Join(t.TempDir(), "demo-city")
	rigPath := filepath.Join(cityPath, "frontend")
	a := config.Agent{
		Name:       "worker",
		Dir:        "frontend",
		SlingQuery: "custom-dispatch {} --route={{.Rig}}/{{.AgentBase}} --city={{.CityName}}",
	}
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "frontend", Path: rigPath}},
	}

	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps.CityPath = cityPath
	deps.CityName = ""
	deps = withStore(deps, seededStore("FR-99"))
	opts := testOpts(a, "FR-99")
	result, err := DoSling(opts, deps, nil)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if result.BeadID != "FR-99" {
		t.Fatalf("result.BeadID = %q, want %q", result.BeadID, "FR-99")
	}
	want := "custom-dispatch 'FR-99' --route=frontend/worker --city=demo-city"
	if len(runner.calls) != 1 || runner.calls[0] != want {
		t.Fatalf("runner calls = %#v, want %#v", runner.calls, []string{want})
	}
}

// --- Intent-based API tests ---

func TestNewSlingValidates(t *testing.T) {
	_, err := New(SlingDeps{})
	if err == nil {
		t.Error("expected validation error for empty deps")
	}
}

func TestNewSlingValid(t *testing.T) {
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), newFakeRunner().run)
	s, err := New(deps)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if s == nil {
		t.Fatal("expected non-nil Sling")
	}
}

func TestSlingRouteBead(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps = withStore(deps, seededStore("BL-42"))
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := s.RouteBead(context.Background(), "BL-42", a, RouteOpts{})
	if err != nil {
		t.Fatalf("RouteBead: %v", err)
	}
	if result.BeadID != "BL-42" {
		t.Errorf("BeadID = %q, want BL-42", result.BeadID)
	}
	if result.Target != "mayor" {
		t.Errorf("Target = %q, want mayor", result.Target)
	}
	if result.Method != "bead" {
		t.Errorf("Method = %q, want bead", result.Method)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("got %d runner calls, want 1", len(runner.calls))
	}
}

func TestSlingRouteBeadRejectsMissingBead(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps = withStore(deps, beads.NewMemStore())
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	_, err = s.RouteBead(context.Background(), "BL-404", a, RouteOpts{})
	if err == nil {
		t.Fatal("RouteBead error = nil, want missing bead error")
	}
	if !strings.Contains(err.Error(), "BL-404") || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("RouteBead error = %q, want missing bead diagnostic", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner calls = %#v, want none", runner.calls)
	}
}

func TestProbeBeadInStoreTreatsBackendNotFoundAsMissing(t *testing.T) {
	fileStore, err := beads.OpenFileStore(fsys.OSFS{}, filepath.Join(t.TempDir(), "beads.json"))
	if err != nil {
		t.Fatalf("OpenFileStore: %v", err)
	}
	bdStore := beads.NewBdStore(t.TempDir(), func(_, _ string, _ ...string) ([]byte, error) {
		return []byte(`[]`), nil
	})
	execScript := filepath.Join(t.TempDir(), "beads-provider")
	if err := os.WriteFile(execScript, []byte("#!/bin/sh\ncase \"$1\" in\n  get) echo 'not found' >&2; exit 1 ;;\n  *) exit 2 ;;\nesac\n"), 0o755); err != nil {
		t.Fatalf("write exec provider: %v", err)
	}

	tests := []struct {
		name  string
		store beads.Store
	}{
		{name: "mem", store: beads.NewMemStore()},
		{name: "file", store: fileStore},
		{name: "caching", store: beads.NewCachingStoreForTest(beads.NewMemStore(), nil)},
		{name: "bd", store: bdStore},
		{name: "exec", store: beadsexec.NewStore(execScript)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exists, err := ProbeBeadInStore(tt.store, "NOPE-1")
			if err != nil {
				t.Fatalf("ProbeBeadInStore error = %v, want nil", err)
			}
			if exists {
				t.Fatal("ProbeBeadInStore exists = true, want false")
			}
		})
	}
}

func TestSlingRouteBeadDryRunRejectsMissingBead(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps = withStore(deps, beads.NewMemStore())
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	_, err = s.RouteBead(context.Background(), "BL-404", a, RouteOpts{DryRun: true})
	if err == nil {
		t.Fatal("RouteBead dry-run error = nil, want missing bead error")
	}
	if !strings.Contains(err.Error(), "BL-404") || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("RouteBead dry-run error = %q, want missing bead diagnostic", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner calls = %#v, want none", runner.calls)
	}
}

func TestDoSlingDryRunInlineTextSkipsMissingBeadValidation(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps = withStore(deps, beads.NewMemStore())
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	result, err := DoSling(SlingOpts{
		Target:        a,
		BeadOrFormula: "write docs",
		DryRun:        true,
		InlineText:    true,
	}, deps, nil)
	if err != nil {
		t.Fatalf("DoSling dry-run inline text: %v", err)
	}
	if !result.DryRun {
		t.Fatalf("DryRun = false, want true")
	}
	if result.BeadID != "write docs" {
		t.Fatalf("BeadID = %q, want inline text", result.BeadID)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner calls = %#v, want none", runner.calls)
	}
}

func TestDoSlingBatchValidatesContainerInQuerierStore(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps = withStore(deps, beads.NewMemStore())
	querier := beads.NewMemStoreFrom(0, []beads.Bead{
		{ID: "BL-1", Title: "convoy", Type: "convoy", Status: "open", Metadata: map[string]string{}},
		{ID: "BL-2", Title: "child", Type: "task", Status: "open", ParentID: "BL-1", Metadata: map[string]string{}},
	}, nil)

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: "BL-1"}, deps, querier)
	if err != nil {
		t.Fatalf("DoSlingBatch: %v", err)
	}
	if result.Method != "batch" {
		t.Fatalf("Method = %q, want batch", result.Method)
	}
	if result.Routed != 1 {
		t.Fatalf("Routed = %d, want 1", result.Routed)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("runner calls = %#v, want one", runner.calls)
	}
}

func TestDoSlingBatchFallsBackToSelectedStoreForContainerExpansion(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	if _, err := deps.Store.Create(beads.Bead{Title: "child", Type: "task", Status: "open", ParentID: convoy.ID}); err != nil {
		t.Fatalf("create child: %v", err)
	}
	wrongQuerier := beads.NewMemStore()

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: convoy.ID}, deps, wrongQuerier)
	if err != nil {
		t.Fatalf("DoSlingBatch: %v", err)
	}
	if result.Method != "batch" {
		t.Fatalf("Method = %q, want batch", result.Method)
	}
	if result.Routed != 1 {
		t.Fatalf("Routed = %d, want 1", result.Routed)
	}
}

func TestDoSlingBatchUsesCallerQuerierChildrenWhenContainerExistsThere(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps = withStore(deps, beads.NewMemStoreFrom(0, []beads.Bead{
		{ID: "BL-1", Title: "convoy", Type: "convoy", Status: "open", Metadata: map[string]string{}},
		{ID: "BL-store-only", Title: "store child", Type: "task", Status: "open", ParentID: "BL-1", Metadata: map[string]string{}},
	}, nil))
	querier := beads.NewMemStoreFrom(0, []beads.Bead{
		{ID: "BL-1", Title: "convoy", Type: "convoy", Status: "open", Metadata: map[string]string{}},
		{ID: "BL-query-only", Title: "query child", Type: "task", Status: "open", ParentID: "BL-1", Metadata: map[string]string{}},
	}, nil)

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: "BL-1"}, deps, querier)
	if err != nil {
		t.Fatalf("DoSlingBatch: %v", err)
	}
	if result.Routed != 1 {
		t.Fatalf("Routed = %d, want 1", result.Routed)
	}
	if len(result.Children) != 1 || result.Children[0].BeadID != "BL-query-only" {
		t.Fatalf("children = %#v, want caller querier child", result.Children)
	}
}

func TestDoSlingBatchExpandsTracksConvoy(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	store := deps.Store
	convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	epic, err := store.Create(beads.Bead{Title: "epic", Type: "epic"})
	if err != nil {
		t.Fatalf("create epic: %v", err)
	}
	child, err := store.Create(beads.Bead{Title: "child", Type: "task", Status: "open", ParentID: epic.ID})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	if err := store.DepAdd(convoy.ID, child.ID, "tracks"); err != nil {
		t.Fatalf("track child: %v", err)
	}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: convoy.ID}, deps, store)
	if err != nil {
		t.Fatalf("DoSlingBatch: %v", err)
	}
	if result.Routed != 1 {
		t.Fatalf("Routed = %d, want 1", result.Routed)
	}
	if len(result.Children) != 1 || result.Children[0].BeadID != child.ID {
		t.Fatalf("children = %#v, want tracked child %s", result.Children, child.ID)
	}
}

func TestDoSlingBatchRoutesNonContainerFoundInQuerierStore(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps = withStore(deps, beads.NewMemStore())
	querier := beads.NewMemStoreFrom(0, []beads.Bead{
		{ID: "BL-1", Title: "task", Type: "task", Status: "open", Metadata: map[string]string{}},
	}, nil)

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: "BL-1"}, deps, querier)
	if err != nil {
		t.Fatalf("DoSlingBatch: %v", err)
	}
	if result.Method != "bead" {
		t.Fatalf("Method = %q, want bead", result.Method)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("runner calls = %#v, want one", runner.calls)
	}
	if result.ConvoyID != "" {
		t.Fatalf("ConvoyID = %q, want no local auto-convoy", result.ConvoyID)
	}
	if len(result.MetadataErrors) != 1 || !strings.Contains(result.MetadataErrors[0], "skipping auto-convoy") {
		t.Fatalf("MetadataErrors = %#v, want auto-convoy skip warning", result.MetadataErrors)
	}
}

func TestDoSlingBatchDoesNotFallbackOnQuerierLookupError(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps.StoreRef = "rig:selected"
	convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	if _, err := deps.Store.Create(beads.Bead{Title: "child", Type: "task", Status: "open", ParentID: convoy.ID}); err != nil {
		t.Fatalf("create child: %v", err)
	}
	querier := &getErrStore{Store: beads.NewMemStore(), err: fmt.Errorf("backend unavailable")}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	_, err = DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: convoy.ID}, deps, querier)
	if err == nil {
		t.Fatal("DoSlingBatch error = nil, want lookup error")
	}
	var lookup *BeadLookupError
	if !errors.As(err, &lookup) {
		t.Fatalf("DoSlingBatch error = %T %[1]v, want BeadLookupError", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner calls = %#v, want none", runner.calls)
	}
}

func TestSlingRouteBeadForceAllowsMissingBead(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps = withStore(deps, beads.NewMemStore())
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := s.RouteBead(context.Background(), "BL-404", a, RouteOpts{Force: true})
	if err != nil {
		t.Fatalf("RouteBead force: %v", err)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("runner calls = %#v, want one call", runner.calls)
	}
	if len(result.MetadataErrors) != 1 || !strings.Contains(result.MetadataErrors[0], "forced dispatch skipped missing-bead validation") {
		t.Fatalf("MetadataErrors = %#v, want forced missing-bead warning", result.MetadataErrors)
	}
	all, err := deps.Store.List(beads.ListQuery{AllowScan: true})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("stored beads = %#v, want no orphan auto-convoy", all)
	}
}

func TestSlingRouteDefaultFormulaForceStillRejectsMissingBead(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps = withStore(deps, beads.NewMemStore())
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	a := config.Agent{Name: "mayor", DefaultSlingFormula: stringPtr("code-review"), MaxActiveSessions: intPtr(1)}
	_, err = s.RouteBead(context.Background(), "BL-404", a, RouteOpts{Force: true})
	if err == nil {
		t.Fatal("RouteBead force with default formula error = nil, want missing bead error")
	}
	var missing *MissingBeadError
	if !errors.As(err, &missing) {
		t.Fatalf("RouteBead force with default formula error = %T %[1]v, want MissingBeadError", err)
	}
	all, listErr := deps.Store.List(beads.ListQuery{AllowScan: true})
	if listErr != nil {
		t.Fatalf("list beads: %v", listErr)
	}
	if len(all) != 0 {
		t.Fatalf("stored beads = %#v, want no orphan formula state", all)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner calls = %#v, want none", runner.calls)
	}
}

func TestValidateExistingBeadInQuerierNilIsLookupError(t *testing.T) {
	err := validateExistingBeadInQuerier("BL-42", "rig:missing", nil)
	var lookup *BeadLookupError
	if !errors.As(err, &lookup) {
		t.Fatalf("error = %T %[1]v, want BeadLookupError", err)
	}
	var missing *MissingBeadError
	if errors.As(err, &missing) {
		t.Fatalf("error = %T %[1]v, should not report missing bead for nil store", err)
	}
}

func TestSlingRouteBeadSurfacesStoreLookupError(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	deps = withStore(deps, &getErrStore{Store: beads.NewMemStore(), err: fmt.Errorf("backend unavailable")})
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	_, err = s.RouteBead(context.Background(), "BL-42", a, RouteOpts{})
	if err == nil {
		t.Fatal("RouteBead error = nil, want store lookup failure")
	}
	if !strings.Contains(err.Error(), "backend unavailable") {
		t.Fatalf("RouteBead error = %q, want backend failure", err)
	}
	if strings.Contains(err.Error(), "not found") {
		t.Fatalf("RouteBead error = %q, want store failure, not not-found", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner calls = %#v, want none", runner.calls)
	}
}

func TestSlingLaunchFormula(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	recorder := events.NewFake()
	deps.Events = recorder
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := s.LaunchFormula(context.Background(), "code-review", a, FormulaOpts{})
	if err != nil {
		t.Fatalf("LaunchFormula: %v", err)
	}
	if result.Method != "formula" {
		t.Errorf("Method = %q, want formula", result.Method)
	}
	if result.FormulaName != "code-review" {
		t.Errorf("FormulaName = %q, want code-review", result.FormulaName)
	}
	if result.BeadID == "" {
		t.Error("expected non-empty BeadID")
	}
	if len(recorder.Events) != 0 {
		t.Fatalf("non-graph formula emitted execution facts: %#v", recorder.Events)
	}
}

// --- Typed router tests ---

type fakeBeadRouter struct {
	routed []RouteRequest
}

func (r *fakeBeadRouter) Route(_ context.Context, req RouteRequest) error {
	r.routed = append(r.routed, req)
	return nil
}

func TestSlingRouteBeadWithTypedRouter(t *testing.T) {
	router := &fakeBeadRouter{}
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.Router = router
	deps = withStore(deps, seededStore("BL-42"))

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	_, err = s.RouteBead(context.Background(), "BL-42", a, RouteOpts{})
	if err != nil {
		t.Fatalf("RouteBead: %v", err)
	}

	if len(router.routed) != 1 {
		t.Fatalf("got %d route calls, want 1", len(router.routed))
	}
	if router.routed[0].BeadID != "BL-42" {
		t.Errorf("BeadID = %q, want BL-42", router.routed[0].BeadID)
	}
	if router.routed[0].Target != "mayor" {
		t.Errorf("Target = %q, want mayor", router.routed[0].Target)
	}
}

func TestSlingAttachFormulaRoutesSourceBeadWithTypedRouter(t *testing.T) {
	router := &fakeBeadRouter{}
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.Router = router
	b, _ := deps.Store.Create(beads.Bead{Title: "work", Type: "task"})

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := s.AttachFormula(context.Background(), "code-review", b.ID, a, FormulaOpts{})
	if err != nil {
		t.Fatalf("AttachFormula: %v", err)
	}

	if result.WispRootID == "" {
		t.Fatal("WispRootID is empty")
	}
	if len(router.routed) != 1 {
		t.Fatalf("got %d route calls, want 1", len(router.routed))
	}
	if router.routed[0].BeadID != b.ID {
		t.Fatalf("routed BeadID = %q, want source bead %q", router.routed[0].BeadID, b.ID)
	}
	got, err := deps.Store.Get(b.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", b.ID, err)
	}
	if got.Metadata["molecule_id"] != result.WispRootID {
		t.Fatalf("molecule_id metadata = %q, want %q", got.Metadata["molecule_id"], result.WispRootID)
	}
}

func TestSlingRouteBeadDefaultFormulaRoutesSourceBeadWithTypedRouter(t *testing.T) {
	router := &fakeBeadRouter{}
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.Router = router
	deps = withStore(deps, seededStore("BL-42"))

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	a := config.Agent{Name: "mayor", DefaultSlingFormula: stringPtr("code-review"), MaxActiveSessions: intPtr(1)}
	result, err := s.RouteBead(context.Background(), "BL-42", a, RouteOpts{})
	if err != nil {
		t.Fatalf("RouteBead: %v", err)
	}

	if result.WispRootID == "" {
		t.Fatal("WispRootID is empty")
	}
	if len(router.routed) != 1 {
		t.Fatalf("got %d route calls, want 1", len(router.routed))
	}
	if router.routed[0].BeadID != "BL-42" {
		t.Fatalf("routed BeadID = %q, want source bead BL-42", router.routed[0].BeadID)
	}
	got, err := deps.Store.Get("BL-42")
	if err != nil {
		t.Fatalf("Get(BL-42): %v", err)
	}
	if got.Metadata["molecule_id"] != result.WispRootID {
		t.Fatalf("molecule_id metadata = %q, want %q", got.Metadata["molecule_id"], result.WispRootID)
	}
}

func crossStoreSlingDeps(t *testing.T) (SlingDeps, *fakeBeadRouter, config.Agent) {
	t.Helper()
	router := &fakeBeadRouter{}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "myrig", Path: "/myrig", Prefix: "RW"},
		},
	}
	target := config.Agent{Name: "target", Dir: "myrig", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.Router = router
	deps.StoreRef = "city:test-city"
	return deps, router, target
}

func crossStoreSlingFixture(t *testing.T, assignee string) (SlingOpts, SlingDeps, *fakeBeadRouter, beads.Bead) {
	t.Helper()
	deps, router, target := crossStoreSlingDeps(t)
	bead, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Assignee: assignee})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	opts := SlingOpts{Target: target, BeadOrFormula: bead.ID, Force: true}
	return opts, deps, router, bead
}

func TestValidateBuiltInRouteStoreReachableAllowsCityScopedTarget(t *testing.T) {
	// vp-kvp stage i: the fail-loud cross-store route guard must refuse a
	// rig-scoped target that cannot reach the bead's store, but must NOT
	// false-positive on a city-scoped (cross-store-eligible) target, which
	// legitimately serves any store. Before the exemption the city singleton was
	// refused, blocking cross-store work delivery (stages ii/iii).
	deps, _, rigTarget := crossStoreSlingDeps(t) // deps.StoreRef = "city:test-city"

	if err := validateBuiltInRouteStoreReachable(deps, "RW-1", rigTarget); err == nil {
		t.Fatal("rig-scoped target routing a city-store bead must be refused (fail loud)")
	} else {
		requireCrossStoreRouteError(t, err)
	}

	cityTarget := config.Agent{Name: "platform-architect", Scope: "city", MaxActiveSessions: intPtr(1)}
	if err := validateBuiltInRouteStoreReachable(deps, "RW-1", cityTarget); err != nil {
		t.Fatalf("city-scoped target must not be refused as cross-store: %v", err)
	}
}

func requireCrossStoreRouteError(t *testing.T, err error) {
	t.Helper()
	var crossStoreErr *CrossStoreRouteError
	if !errors.As(err, &crossStoreErr) {
		t.Fatalf("error = %T %[1]v, want CrossStoreRouteError", err)
	}
}

func requireNoCrossStoreRouteMutation(t *testing.T, store beads.Store, beadID string, wantAssignee string) {
	t.Helper()
	got, err := store.Get(beadID)
	if err != nil {
		t.Fatalf("Get(%s): %v", beadID, err)
	}
	if got.Assignee != wantAssignee {
		t.Fatalf("Assignee = %q, want %q", got.Assignee, wantAssignee)
	}
	if got.Metadata["gc.routed_to"] != "" {
		t.Fatalf("gc.routed_to = %q, want unset after refusal", got.Metadata["gc.routed_to"])
	}
	if got.Metadata["molecule_id"] != "" {
		t.Fatalf("molecule_id = %q, want unset after refusal", got.Metadata["molecule_id"])
	}
}

func requireOnlySeedBeads(t *testing.T, store beads.Store, want int) {
	t.Helper()
	items, err := store.List(beads.ListQuery{AllowScan: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != want {
		t.Fatalf("store bead count = %d, want %d; items = %#v", len(items), want, items)
	}
}

// The cross-rig refusal offers --force only where --force routes the bead
// (#3707). A rig-scoped target with the built-in sling query cannot read a
// city-store bead, so the forced sling stops at the cross-store check and the
// refusal must not name --force. A custom sling_query skips the store check,
// so there --force does override and the remedy stays.
func TestDoSlingCrossRigOffersForceOnlyWhereItRoutes(t *testing.T) {
	for _, tt := range []struct {
		name      string
		query     string
		wantForce bool
	}{
		{name: "built-in sling query", wantForce: false},
		{name: "custom sling query", query: "bd update {} --set-metadata gc.routed_to=target --set-metadata owner=ops", wantForce: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deps, _, target := crossStoreSlingDeps(t) // rig prefix RW, bead store city:test-city
			target.SlingQuery = tt.query
			deps.Store = beadstest.Work(seededStore("DE-1"))

			_, err := DoSling(testOpts(target, "DE-1"), deps, deps.Store)
			var crossRig *CrossRigError
			if !errors.As(err, &crossRig) {
				t.Fatalf("error = %T %[1]v, want CrossRigError", err)
			}
			if got := strings.Contains(err.Error(), "--force to override"); got != tt.wantForce {
				t.Fatalf("refusal offers --force = %t, want %t: %v", got, tt.wantForce, err)
			}

			forced := testOpts(target, "DE-1")
			forced.Force = true
			_, err = DoSling(forced, deps, deps.Store)
			if tt.wantForce {
				if err != nil {
					t.Fatalf("forced sling: %v, want routed", err)
				}
				return
			}
			var crossStore *CrossStoreRouteError
			if !errors.As(err, &crossStore) {
				t.Fatalf("forced sling error = %T %[1]v, want CrossStoreRouteError", err)
			}
		})
	}
}

// The batch container refusal follows the same rule as a single bead: it
// offers --force only where --force would route the children (#3707).
func TestDoSlingBatchCrossRigOffersForceOnlyWhereItRoutes(t *testing.T) {
	for _, tt := range []struct {
		name      string
		query     string
		wantForce bool
	}{
		{name: "built-in sling query", wantForce: false},
		{name: "custom sling query", query: "bd update {} --set-metadata gc.routed_to=target --set-metadata owner=ops", wantForce: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deps, _, target := crossStoreSlingDeps(t) // rig prefix RW, bead store city:test-city
			target.SlingQuery = tt.query
			store := deps.Store
			convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
			if err != nil {
				t.Fatalf("create convoy: %v", err)
			}
			if _, err := store.Create(beads.Bead{Title: "one", Type: "task", ParentID: convoy.ID, Status: "open"}); err != nil {
				t.Fatalf("create child: %v", err)
			}

			_, err = DoSlingBatch(SlingOpts{Target: target, BeadOrFormula: convoy.ID}, deps, store)
			var crossRig *CrossRigError
			if !errors.As(err, &crossRig) {
				t.Fatalf("error = %T %[1]v, want CrossRigError", err)
			}
			if got := strings.Contains(err.Error(), "--force to override"); got != tt.wantForce {
				t.Fatalf("refusal offers --force = %t, want %t: %v", got, tt.wantForce, err)
			}
		})
	}
}

func TestDoSlingRefusesCrossStoreOnFormulaBeforeMutation(t *testing.T) {
	opts, deps, router, bead := crossStoreSlingFixture(t, "")
	opts.OnFormula = "code-review"

	_, err := DoSling(opts, deps, deps.Store)

	requireCrossStoreRouteError(t, err)
	requireNoCrossStoreRouteMutation(t, deps.Store, bead.ID, "")
	requireOnlySeedBeads(t, deps.Store, 1)
	if len(router.routed) != 0 {
		t.Fatalf("router calls = %d, want 0", len(router.routed))
	}
}

func TestDoSlingRefusesCrossStoreDefaultFormulaBeforeMutation(t *testing.T) {
	opts, deps, router, bead := crossStoreSlingFixture(t, "")
	opts.Target.DefaultSlingFormula = stringPtr("code-review")

	_, err := DoSling(opts, deps, deps.Store)

	requireCrossStoreRouteError(t, err)
	requireNoCrossStoreRouteMutation(t, deps.Store, bead.ID, "")
	requireOnlySeedBeads(t, deps.Store, 1)
	if len(router.routed) != 0 {
		t.Fatalf("router calls = %d, want 0", len(router.routed))
	}
}

func TestDoSlingRefusesCrossStoreForceBeforeRouting(t *testing.T) {
	opts, deps, router, bead := crossStoreSlingFixture(t, "")
	opts.NoFormula = true

	_, err := DoSling(opts, deps, deps.Store)

	requireCrossStoreRouteError(t, err)
	requireNoCrossStoreRouteMutation(t, deps.Store, bead.ID, "")
	requireOnlySeedBeads(t, deps.Store, 1)
	if len(router.routed) != 0 {
		t.Fatalf("router calls = %d, want 0", len(router.routed))
	}
}

func TestDoSlingRefusesCrossStoreReassignBeforeClearingAssignee(t *testing.T) {
	opts, deps, router, bead := crossStoreSlingFixture(t, "human@example.com")
	opts.NoFormula = true
	opts.Reassign = true

	_, err := DoSling(opts, deps, deps.Store)

	requireCrossStoreRouteError(t, err)
	requireNoCrossStoreRouteMutation(t, deps.Store, bead.ID, "human@example.com")
	requireOnlySeedBeads(t, deps.Store, 1)
	if len(router.routed) != 0 {
		t.Fatalf("router calls = %d, want 0", len(router.routed))
	}
}

func TestDoSlingDryRunRefusesCrossStoreBeforeMutation(t *testing.T) {
	opts, deps, router, bead := crossStoreSlingFixture(t, "")
	opts.NoFormula = true
	opts.DryRun = true

	_, err := DoSling(opts, deps, deps.Store)

	requireCrossStoreRouteError(t, err)
	for _, want := range []string{"bead " + bead.ID + " lives in city:test-city", `target "myrig/target" reads rig:myrig`, "re-file the bead in rig:myrig", "tr-6s7yx"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want %q", err, want)
		}
	}
	requireNoCrossStoreRouteMutation(t, deps.Store, bead.ID, "")
	requireOnlySeedBeads(t, deps.Store, 1)
	if len(router.routed) != 0 {
		t.Fatalf("router calls = %d, want 0", len(router.routed))
	}
}

// refusalWriteSpy records attempts, including writes that leave no state change.
type refusalWriteSpy struct {
	beads.Store
	writes []string
}

func (s *refusalWriteSpy) Create(b beads.Bead) (beads.Bead, error) {
	s.writes = append(s.writes, "Create")
	return s.Store.Create(b)
}

func (s *refusalWriteSpy) Update(id string, opts beads.UpdateOpts) error {
	s.writes = append(s.writes, "Update")
	return s.Store.Update(id, opts)
}

func (s *refusalWriteSpy) SetMetadata(id, key, value string) error {
	s.writes = append(s.writes, "SetMetadata")
	return s.Store.SetMetadata(id, key, value)
}

func (s *refusalWriteSpy) SetMetadataBatch(id string, kvs map[string]string) error {
	s.writes = append(s.writes, "SetMetadataBatch")
	return s.Store.SetMetadataBatch(id, kvs)
}

func (s *refusalWriteSpy) DepAdd(id, dependsOnID, depType string) error {
	s.writes = append(s.writes, "DepAdd")
	return s.Store.DepAdd(id, dependsOnID, depType)
}

type refusalNotifierSpy struct {
	calls []string
}

func (n *refusalNotifierSpy) PokeController(string) {
	n.calls = append(n.calls, "PokeController")
}

func (n *refusalNotifierSpy) PokeControlDispatch(string) {
	n.calls = append(n.calls, "PokeControlDispatch")
}

func TestDoSlingDryRunInlineTextCrossStoreRefusalIdentity(t *testing.T) {
	for _, tt := range []struct {
		name           string
		text           string
		force          bool
		onFormula      string
		defaultFormula string
	}{
		{name: "simple", text: "write docs"},
		{name: "quoted multiline", text: "write \"operator's guide\"\ninclude `gc sling` and $HOME"},
		{name: "force", text: "write docs", force: true},
		{name: "explicit formula", text: "write docs", onFormula: "code-review"},
		{name: "default formula", text: "write docs", defaultFormula: "code-review"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deps, router, target := crossStoreSlingDeps(t)
			if tt.defaultFormula != "" {
				target.DefaultSlingFormula = stringPtr(tt.defaultFormula)
			}
			store := &refusalWriteSpy{Store: seededStore("RW-keep")}
			deps.Store = beadstest.Work(store)
			deps.GraphStore = beadstest.Graph(store)
			runner := newFakeRunner()
			deps.Runner = runner.run
			notify := &refusalNotifierSpy{}
			deps.Notify = notify
			sp := runtime.NewFake()
			deps.SP = sp
			recorder := events.NewFake()
			deps.Events = recorder
			opts := SlingOpts{
				Target: target, BeadOrFormula: tt.text, InlineText: true, DryRun: true,
				Force: tt.force, OnFormula: tt.onFormula, Nudge: true, Reassign: true,
			}

			result, err := DoSling(opts, deps, store)

			requireCrossStoreRouteError(t, err)
			// Check the guard and all effects even when the identity is wrong.
			if len(store.writes) != 0 || len(runner.calls) != 0 || len(router.routed) != 0 {
				t.Errorf("writes=%v runner=%v routes=%v, want no side effects", store.writes, runner.calls, router.routed)
			}
			if len(notify.calls) != 0 || len(sp.SnapshotCalls()) != 0 || result.NudgeAgent != nil {
				t.Errorf("notify=%v runtime=%v nudge=%v, want no wake/nudge", notify.calls, sp.SnapshotCalls(), result.NudgeAgent)
			}
			if seq, seqErr := recorder.LatestSeq(); seqErr != nil || seq != 0 {
				t.Errorf("event sequence=%d error=%v, want no events", seq, seqErr)
			}
			if result.BeadID != "" || result.ConvoyID != "" || result.WorkflowID != "" || result.WispRootID != "" {
				t.Errorf("result=%+v, want no created or routed IDs", result)
			}
			requireOnlySeedBeads(t, store, 1)
			requireNoCrossStoreRouteMutation(t, store, "RW-keep", "")
			for _, want := range []string{"refusing cross-store route", "<new-bead-id>", "city:test-city", `target "myrig/target" reads rig:myrig`, "re-file", "tr-6s7yx"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want %q", err, want)
				}
			}
			if strings.Contains(err.Error(), " lives in ") || strings.Contains(err.Error(), "bead "+tt.text) {
				t.Errorf("error = %q, must identify a not-yet-created task preview", err)
			}
		})
	}
}

func TestDoSlingBatchDryRunRefusesCrossStoreBeforeMutation(t *testing.T) {
	deps, router, target := crossStoreSlingDeps(t)
	store := deps.Store
	convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	children := []beads.Bead{}
	for _, title := range []string{"one", "two"} {
		child, createErr := store.Create(beads.Bead{Title: title, Type: "task", ParentID: convoy.ID, Status: "open"})
		if createErr != nil {
			t.Fatalf("create child %s: %v", title, createErr)
		}
		children = append(children, child)
	}
	opts := SlingOpts{
		Target:        target,
		BeadOrFormula: convoy.ID,
		Force:         true,
		DryRun:        true,
		NoFormula:     true,
	}

	result, err := DoSlingBatch(opts, deps, store)

	requireCrossStoreRouteError(t, err)
	if !strings.Contains(err.Error(), "bead "+convoy.ID+" lives in city:test-city") || strings.Contains(err.Error(), "<new-bead-id>") {
		t.Errorf("error = %q, want the existing convoy ID", err)
	}
	requireOnlySeedBeads(t, store, 3)
	if result.Routed != 0 {
		t.Fatalf("Routed = %d, want 0", result.Routed)
	}
	for _, child := range children {
		requireNoCrossStoreRouteMutation(t, store, child.ID, "")
	}
	if len(router.routed) != 0 {
		t.Fatalf("router calls = %d, want 0", len(router.routed))
	}
}

func TestDoSlingBatchRefusesCrossStoreBeforeFormulaMutation(t *testing.T) {
	deps, router, target := crossStoreSlingDeps(t)
	store := deps.Store
	convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	childOne, err := store.Create(beads.Bead{Title: "one", Type: "task", ParentID: convoy.ID, Status: "open"})
	if err != nil {
		t.Fatalf("create child one: %v", err)
	}
	childTwo, err := store.Create(beads.Bead{Title: "two", Type: "task", ParentID: convoy.ID, Status: "open"})
	if err != nil {
		t.Fatalf("create child two: %v", err)
	}
	opts := SlingOpts{
		Target:        target,
		BeadOrFormula: convoy.ID,
		OnFormula:     "code-review",
		Force:         true,
	}

	result, err := DoSlingBatch(opts, deps, store)

	requireCrossStoreRouteError(t, err)
	if result.Failed != 2 {
		t.Fatalf("Failed = %d, want 2", result.Failed)
	}
	if result.Routed != 0 {
		t.Fatalf("Routed = %d, want 0", result.Routed)
	}
	for _, child := range []beads.Bead{childOne, childTwo} {
		requireNoCrossStoreRouteMutation(t, store, child.ID, "")
	}
	requireOnlySeedBeads(t, store, 3)
	if len(router.routed) != 0 {
		t.Fatalf("router calls = %d, want 0", len(router.routed))
	}
}

// --- Missing coverage tests ---

func TestSlingAttachFormula(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	// Create the bead in the store so attachment can find it.
	b, _ := deps.Store.Create(beads.Bead{Title: "work", Type: "task"})

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := s.AttachFormula(context.Background(), "code-review", b.ID, a, FormulaOpts{})
	if err != nil {
		t.Fatalf("AttachFormula: %v", err)
	}
	if result.Method != "on-formula" {
		t.Errorf("Method = %q, want on-formula", result.Method)
	}
	if result.WispRootID == "" {
		t.Error("expected non-empty WispRootID")
	}
	if result.FormulaName != "code-review" {
		t.Errorf("FormulaName = %q, want code-review", result.FormulaName)
	}
}

// TestSlingAttachFormulaWarnsWhenBeadDescriptionDropped is the regression
// for #3681: --on/AttachFormula never carries the target bead's own
// description into the formula's rendered context via the wisp root (its
// description is always the formula's own boilerplate). A caller relying
// on the bead's description as the actual build instructions silently gets
// a brainstorm that never saw them — unless some other route carries it
// in. Since 2026-08-02 the legacy path auto-stamps gc.var.issue = beadID,
// and every route-table formula resolves it back via `bd show` (Route B),
// so this test must explicitly void that route (issue=) to exercise the
// genuinely-silent case; see ga-tj5jbm. Warn instead of changing
// routing/materialization.
func TestSlingAttachFormulaWarnsWhenBeadDescriptionDropped(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	b, _ := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Description: "follow ~/rigs/ultimate-brain-mcp patterns"})

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := s.AttachFormula(context.Background(), "code-review", b.ID, a, FormulaOpts{Vars: []string{"issue="}})
	if err != nil {
		t.Fatalf("AttachFormula: %v", err)
	}
	found := false
	for _, w := range result.BeadWarnings {
		if strings.Contains(w, "not carried into the formula's rendered context") {
			found = true
		}
	}
	if !found {
		t.Errorf("BeadWarnings = %#v, want a hint that the bead's description is dropped", result.BeadWarnings)
	}
}

// TestSlingAttachFormulaNoWarningWhenContextPathProvided guards the
// #3681 hint's scope: a caller who already passes context_path (or
// requirements_path) has explicitly carried the instructions in some
// form, so the generic hint would be noise.
func TestSlingAttachFormulaNoWarningWhenContextPathProvided(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	b, _ := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Description: "follow ~/rigs/ultimate-brain-mcp patterns"})

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := s.AttachFormula(context.Background(), "code-review", b.ID, a, FormulaOpts{Vars: []string{"context_path=/tmp/spec"}})
	if err != nil {
		t.Fatalf("AttachFormula: %v", err)
	}
	for _, w := range result.BeadWarnings {
		if strings.Contains(w, "not carried into the formula's rendered context") {
			t.Errorf("BeadWarnings = %#v, want no drop hint once context_path is explicit", result.BeadWarnings)
		}
	}
}

// TestSlingAttachFormulaNoWarningWhenBeadHasNoDescription guards against
// noise on the common case: a bare bead with no description text has
// nothing to lose, so no hint should fire.
func TestSlingAttachFormulaNoWarningWhenBeadHasNoDescription(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	b, _ := deps.Store.Create(beads.Bead{Title: "work", Type: "task"})

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := s.AttachFormula(context.Background(), "code-review", b.ID, a, FormulaOpts{})
	if err != nil {
		t.Fatalf("AttachFormula: %v", err)
	}
	for _, w := range result.BeadWarnings {
		if strings.Contains(w, "not carried into the formula's rendered context") {
			t.Errorf("BeadWarnings = %#v, want no drop hint for a description-less bead", result.BeadWarnings)
		}
	}
}

func TestSlingAttachFormulaRejectsMissingBead(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, beads.NewMemStore())

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	_, err = s.AttachFormula(context.Background(), "code-review", "BL-404", a, FormulaOpts{})
	if err == nil {
		t.Fatal("AttachFormula error = nil, want missing bead error")
	}
	var missing *MissingBeadError
	if !errors.As(err, &missing) {
		t.Fatalf("AttachFormula error = %T %[1]v, want MissingBeadError", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner calls = %#v, want none", runner.calls)
	}
}

func TestSlingAttachFormulaForceStillRejectsMissingBead(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, beads.NewMemStore())

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	_, err = s.AttachFormula(context.Background(), "code-review", "BL-404", a, FormulaOpts{Force: true})
	if err == nil {
		t.Fatal("AttachFormula force error = nil, want missing bead error")
	}
	var missing *MissingBeadError
	if !errors.As(err, &missing) {
		t.Fatalf("AttachFormula force error = %T %[1]v, want MissingBeadError", err)
	}
	all, listErr := deps.Store.List(beads.ListQuery{AllowScan: true})
	if listErr != nil {
		t.Fatalf("list beads: %v", listErr)
	}
	if len(all) != 0 {
		t.Fatalf("stored beads = %#v, want no orphan formula state", all)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner calls = %#v, want none", runner.calls)
	}
}

func TestSlingAttachGraphFormulaCreatesConvoyFirstRoot(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.AttachFormula(context.Background(), "graph-work", source.ID, config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, FormulaOpts{})
	if err != nil {
		t.Fatalf("AttachFormula: %v", err)
	}
	root, err := deps.Store.Get(result.WorkflowID)
	if err != nil {
		t.Fatalf("Get(root): %v", err)
	}
	inputConvoyID := root.Metadata["gc.input_convoy_id"]
	if inputConvoyID == "" {
		t.Fatalf("root metadata = %#v, missing gc.input_convoy_id", root.Metadata)
	}
	if got := root.Metadata["gc.source_bead_id"]; got != "" {
		t.Fatalf("root gc.source_bead_id = %q, want empty", got)
	}
	sourceAfter, err := deps.Store.Get(source.ID)
	if err != nil {
		t.Fatalf("Get(source): %v", err)
	}
	if got := sourceAfter.Metadata["workflow_id"]; got != "" {
		t.Fatalf("source workflow_id = %q, want empty", got)
	}
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, inputConvoyID, true)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	if len(members) != 1 || members[0].ID != source.ID {
		t.Fatalf("members = %+v, want source %s", members, source.ID)
	}
	// restampWorkBeadRouting stamps ExecutionRoutedTo (gc.execution_routed_to),
	// not the claim-semantics gc.routed_to. Verify the correct key is set
	// and the claim key is NOT set.
	if got := sourceAfter.Metadata[beadmeta.ExecutionRoutedToMetadataKey]; got != "mayor" {
		t.Fatalf("source gc.execution_routed_to = %q, want mayor", got)
	}
	if got := sourceAfter.Metadata[beadmeta.RoutedToMetadataKey]; got != "" {
		t.Fatalf("source gc.routed_to = %q, want empty (must not be set on graph.v2 work bead)", got)
	}
}

// TestRestampWorkBeadRoutingCollapsesPoolInstanceResolvedViaResolveAgent
// guards the actual production resolution path for a pool-instance target.
// An agent obtained via agentutil.ResolveAgent -- as the real CLI/API
// dispatch paths do -- never has PoolName set on the returned copy:
// agentutil.DeepCopyAgent copies the base template's own (empty) PoolName
// rather than pointing the synthesized instance back at its template. A
// hand-constructed config.Agent{PoolName: "..."} literal masks this and
// would pass even without the NormalizePoolRouteTarget collapse in
// restampWorkBeadRouting, because RoutedToIdentity would already resolve
// correctly from the (test-only) pre-set PoolName.
func TestRestampWorkBeadRoutingCollapsesPoolInstanceResolvedViaResolveAgent(t *testing.T) {
	cfg := &config.City{
		Rigs:   []config.Rig{{Name: "myrig"}},
		Agents: []config.Agent{{Name: "polecat", Dir: "myrig", MaxActiveSessions: intPtr(4)}},
	}
	target := "myrig/polecat-2"
	a, ok := agentutil.ResolveAgent(cfg, target, agentutil.ResolveOpts{AllowPoolMembers: true})
	if !ok {
		t.Fatalf("ResolveAgent(%q) failed to resolve", target)
	}
	if a.PoolName != "" {
		t.Fatalf("fixture premise broken: resolved pool instance already has PoolName=%q; if DeepCopyAgent now sets it, this test no longer exercises the collapse path it targets", a.PoolName)
	}

	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create: %v", err)
	}

	deps := withStore(SlingDeps{Cfg: cfg}, store)
	result := &SlingResult{}
	restampWorkBeadRouting(deps, bead.ID, a, result)

	if len(result.MetadataErrors) != 0 {
		t.Fatalf("MetadataErrors = %v, want none", result.MetadataErrors)
	}
	after, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got := after.Metadata[beadmeta.ExecutionRoutedToMetadataKey]; got != "myrig/polecat" {
		t.Fatalf("gc.execution_routed_to = %q, want myrig/polecat (collapsed from slot-suffixed %s resolved via agentutil.ResolveAgent)", got, target)
	}
	if got := after.Metadata[beadmeta.RoutedToMetadataKey]; got != "" {
		t.Fatalf("gc.routed_to = %q, want empty", got)
	}
}

// TestRestampWorkBeadRoutingClearsStaleRoutedTo guards against a source bead
// that was routed by a plain sling (gc.routed_to=<pool>) keeping that claim key
// after a graph.v2 workflow wraps it: the stale key makes the pool count the
// source and the workflow's executable step as two units of demand. The clear
// is unconditional and takes gc.run_target with it, the carried route that
// route recovery would re-stamp gc.routed_to from.
func TestRestampWorkBeadRoutingClearsStaleRoutedTo(t *testing.T) {
	cfg := &config.City{
		Rigs:   []config.Rig{{Name: "myrig"}},
		Agents: []config.Agent{{Name: "polecat", Dir: "myrig", MaxActiveSessions: intPtr(4)}},
	}
	a, ok := agentutil.ResolveAgent(cfg, "myrig/polecat", agentutil.ResolveOpts{AllowPoolMembers: true})
	if !ok {
		t.Fatal("ResolveAgent(myrig/polecat) failed to resolve")
	}

	tests := []struct {
		name     string
		metadata map[string]string
	}{
		{name: "routed to the same target", metadata: map[string]string{beadmeta.RoutedToMetadataKey: "myrig/polecat"}},
		{name: "routed to a different target", metadata: map[string]string{beadmeta.RoutedToMetadataKey: "otherrig/worker"}},
		{name: "never routed"},
		{
			name: "run target is cleared too",
			metadata: map[string]string{
				beadmeta.RoutedToMetadataKey:  "myrig/polecat",
				beadmeta.RunTargetMetadataKey: "myrig/polecat",
			},
		},
		{name: "run target without a route", metadata: map[string]string{beadmeta.RunTargetMetadataKey: "myrig/polecat"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := beads.NewMemStore()
			bead, err := store.Create(beads.Bead{Title: "work", Type: "task", Status: "open", Metadata: tt.metadata})
			if err != nil {
				t.Fatalf("store.Create: %v", err)
			}

			result := &SlingResult{}
			restampWorkBeadRouting(withStore(SlingDeps{Cfg: cfg}, store), bead.ID, a, result)

			if len(result.MetadataErrors) != 0 {
				t.Fatalf("MetadataErrors = %v, want none", result.MetadataErrors)
			}
			after, err := store.Get(bead.ID)
			if err != nil {
				t.Fatalf("store.Get: %v", err)
			}
			if got := after.Metadata[beadmeta.ExecutionRoutedToMetadataKey]; got != "myrig/polecat" {
				t.Fatalf("gc.execution_routed_to = %q, want myrig/polecat", got)
			}
			if got := after.Metadata[beadmeta.RoutedToMetadataKey]; got != "" {
				t.Fatalf("gc.routed_to = %q after graph.v2 wrap, want cleared (stale pre-wrap route doubles pool demand)", got)
			}
			if got := after.Metadata[beadmeta.RunTargetMetadataKey]; got != "" {
				t.Fatalf("gc.run_target = %q after graph.v2 wrap, want cleared (route recovery re-stamps gc.routed_to from it)", got)
			}
		})
	}
}

// failingRestampStore wraps a beads.Store and rejects any metadata write to
// beadID that carries gc.execution_routed_to, through either SetMetadata or
// SetMetadataBatch, so the source restamp fails while every other launch
// write succeeds.
type failingRestampStore struct {
	beads.Store
	beadID string
	err    error
}

func (f *failingRestampStore) SetMetadata(id, key, value string) error {
	if id == f.beadID && key == beadmeta.ExecutionRoutedToMetadataKey {
		return f.err
	}
	return f.Store.SetMetadata(id, key, value)
}

func (f *failingRestampStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if _, ok := kvs[beadmeta.ExecutionRoutedToMetadataKey]; ok && id == f.beadID {
		return f.err
	}
	return f.Store.SetMetadataBatch(id, kvs)
}

// TestSlingAttachGraphFormulaReportsRestampWriteFailure pins the soft-failure
// policy of the source restamp: once the graph.v2 workflow is launched, a
// rejected routing write is surfaced in MetadataErrors and the attach still
// succeeds.
func TestSlingAttachGraphFormulaReportsRestampWriteFailure(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	source, err := deps.Store.Create(beads.Bead{
		Title:    "work",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "mayor"},
	})
	if err != nil {
		t.Fatal(err)
	}
	injected := errors.New("injected restamp failure")
	deps = withStore(deps, &failingRestampStore{Store: deps.Store, beadID: source.ID, err: injected})

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.AttachFormula(context.Background(), "graph-work", source.ID, config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, FormulaOpts{})
	if err != nil {
		t.Fatalf("AttachFormula: %v, want nil (restamp failure is advisory)", err)
	}
	if result.WorkflowID == "" {
		t.Fatal("result.WorkflowID is empty, want the launched workflow root")
	}
	if _, err := deps.Store.Get(result.WorkflowID); err != nil {
		t.Fatalf("Get(root %s): %v", result.WorkflowID, err)
	}
	if len(result.MetadataErrors) != 1 {
		t.Fatalf("MetadataErrors = %v, want exactly the restamp failure", result.MetadataErrors)
	}
	entry := result.MetadataErrors[0]
	if !strings.Contains(entry, source.ID) || !strings.Contains(entry, injected.Error()) {
		t.Fatalf("MetadataErrors entry %q must name the source bead %s and the store error %q", entry, source.ID, injected.Error())
	}
}

// TestPlainSlingClearsGraphTakeoverRoute: a bead a graph workflow took over
// keeps the gc.execution_routed_to the restamp left after the workflow ends,
// and the detached-orphan sweep reads that key on a bead outside any workflow
// as the takeover, so it never re-routes the bead. A plain sling hands the bead
// back to the pool, as a single bead or as a batch child, so it drops the key.
// A workflow member keeps it: its execution route is its workflow's routing.
func TestPlainSlingClearsGraphTakeoverRoute(t *testing.T) {
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	tests := []struct {
		name     string
		metadata map[string]string
		batch    bool
		wantExec string
	}{
		{name: "taken over", metadata: map[string]string{beadmeta.ExecutionRoutedToMetadataKey: "mayor"}},
		{name: "taken over batch child", metadata: map[string]string{beadmeta.ExecutionRoutedToMetadataKey: "mayor"}, batch: true},
		{
			name: "workflow member",
			metadata: map[string]string{
				beadmeta.ExecutionRoutedToMetadataKey: "mayor",
				beadmeta.RootBeadIDMetadataKey:        "wf-1",
			},
			wantExec: "mayor",
		},
		{
			name: "workflow member batch child",
			metadata: map[string]string{
				beadmeta.ExecutionRoutedToMetadataKey: "mayor",
				beadmeta.RootBeadIDMetadataKey:        "wf-1",
			},
			batch:    true,
			wantExec: "mayor",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := newFakeRunner()
			deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
			bead := beads.Bead{Title: "work", Type: "task", Status: "open", Metadata: tt.metadata}
			var result SlingResult
			var err error
			if tt.batch {
				convoy, cerr := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
				if cerr != nil {
					t.Fatalf("create convoy: %v", cerr)
				}
				bead.ParentID = convoy.ID
				if bead, err = deps.Store.Create(bead); err != nil {
					t.Fatalf("create child: %v", err)
				}
				result, err = DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: convoy.ID}, deps, deps.Store)
			} else {
				if bead, err = deps.Store.Create(bead); err != nil {
					t.Fatalf("create bead: %v", err)
				}
				result, err = DoSling(testOpts(a, bead.ID), deps, deps.Store)
			}
			if err != nil {
				t.Fatalf("sling: %v", err)
			}
			if len(runner.calls) != 1 {
				t.Fatalf("runner calls = %#v, want the one plain route", runner.calls)
			}
			if len(result.MetadataErrors) != 0 {
				t.Fatalf("MetadataErrors = %v, want none", result.MetadataErrors)
			}
			after, err := deps.Store.Get(bead.ID)
			if err != nil {
				t.Fatalf("Get(%s): %v", bead.ID, err)
			}
			if got := after.Metadata[beadmeta.ExecutionRoutedToMetadataKey]; got != tt.wantExec {
				t.Fatalf("gc.execution_routed_to = %q after the plain sling, want %q", got, tt.wantExec)
			}
		})
	}
}

// TestPlainSlingReportsGraphTakeoverClearFailure pins the clear as advisory:
// the bead is already routed, so a rejected write is reported in
// MetadataErrors and the sling still succeeds.
func TestPlainSlingReportsGraphTakeoverClearFailure(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	bead, err := deps.Store.Create(beads.Bead{
		Title:    "work",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{beadmeta.ExecutionRoutedToMetadataKey: "mayor"},
	})
	if err != nil {
		t.Fatal(err)
	}
	injected := errors.New("injected clear failure")
	deps = withStore(deps, &failingRestampStore{Store: deps.Store, beadID: bead.ID, err: injected})

	result, err := DoSling(testOpts(config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, bead.ID), deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling: %v, want nil (the clear is advisory)", err)
	}
	if len(result.MetadataErrors) != 1 {
		t.Fatalf("MetadataErrors = %v, want exactly the clear failure", result.MetadataErrors)
	}
	if entry := result.MetadataErrors[0]; !strings.Contains(entry, bead.ID) || !strings.Contains(entry, injected.Error()) {
		t.Fatalf("MetadataErrors entry %q must name the bead %s and the store error %q", entry, bead.ID, injected.Error())
	}
}

// rootHidingStore hides root from every read once the launch has restamped
// source's routing (written gc.execution_routed_to on it): a launch whose new
// root never becomes visible after finalize.
type rootHidingStore struct {
	beads.Store
	source, root string
	hidden       bool
}

func (s *rootHidingStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if _, ok := kvs[beadmeta.ExecutionRoutedToMetadataKey]; ok && id == s.source {
		s.hidden = true
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

func (s *rootHidingStore) Get(id string) (beads.Bead, error) {
	if s.hidden && id == s.root {
		return beads.Bead{}, beads.ErrNotFound
	}
	return s.Store.Get(id)
}

func (s *rootHidingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	got, err := s.Store.List(q)
	if s.hidden {
		got = slices.DeleteFunc(got, func(b beads.Bead) bool { return b.ID == s.root })
	}
	return got, err
}

// TestSourceWorkflowLaunchRollbackRestoresSourceRouting: a source workflow
// launch restamps the source's routing in finalize. When the new root is still
// not visible afterwards, the launch is rolled back, and the source must be the
// pool demand it was before: left with the restamped routing it would sit
// unrouted with no live workflow, and neither route recovery (no gc.run_target)
// nor the detached-orphan sweep (it reads gc.execution_routed_to as a takeover)
// would route it again.
func TestSourceWorkflowLaunchRollbackRestoresSourceRouting(t *testing.T) {
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), newFakeRunner().run)
	source, err := deps.Store.Create(beads.Bead{
		Title:  "work",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey:  "polecat",
			beadmeta.RunTargetMetadataKey: "polecat",
		},
	})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	root, err := deps.Store.Create(beads.Bead{
		Title:    "workflow",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow},
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	store := &rootHidingStore{Store: deps.Store, source: source.ID, root: root.ID}
	deps = withStore(deps, store)
	a := config.Agent{Name: "polecat", MaxActiveSessions: intPtr(5)}

	_, err = withSourceWorkflowLaunchLock(context.Background(), deps, source.ID, false, func() (pendingSourceWorkflowLaunch, error) {
		return pendingGraphWorkflowLaunch(root.ID, source.ID, source.ID, "", a, "batch", "graph-work", deps), nil
	})
	if err == nil || !strings.Contains(err.Error(), "not visible") {
		t.Fatalf("launch error = %v, want the not-visible invariant violation", err)
	}
	if !store.hidden {
		t.Fatal("precondition: the launch never restamped the source's routing")
	}
	after, err := store.Store.Get(source.ID)
	if err != nil {
		t.Fatalf("Get(source): %v", err)
	}
	for key, want := range map[string]string{
		beadmeta.RoutedToMetadataKey:          "polecat",
		beadmeta.RunTargetMetadataKey:         "polecat",
		beadmeta.ExecutionRoutedToMetadataKey: "",
		"workflow_id":                         "",
	} {
		if got := after.Metadata[key]; got != want {
			t.Errorf("source %s = %q after the rollback, want %q", key, got, want)
		}
	}
}

func TestSlingAttachGraphFormulaEmitsCurrentExecutionFacts(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	deps := testDeps(graphV2SlingTestConfig(t, formulaDir), runtime.NewFake(), newFakeRunner().run)
	recorder := events.NewFake()
	deps.Events = recorder
	source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AttachFormula(context.Background(), "graph-work", source.ID, config.Agent{Name: "worker", MaxActiveSessions: intPtr(1)}, FormulaOpts{}); err != nil {
		t.Fatalf("AttachFormula: %v", err)
	}

	if len(recorder.Events) != 3 {
		t.Fatalf("execution events = %#v, want work association and two step definitions", recorder.Events)
	}
	if recorder.Events[0].Type != events.ExecutionWorkAssociated || recorder.Events[1].Type != events.ExecutionStepDefined || recorder.Events[2].Type != events.ExecutionStepDefined {
		t.Fatalf("execution event types = %s, %s, %s, want association then definitions", recorder.Events[0].Type, recorder.Events[1].Type, recorder.Events[2].Type)
	}
}

func TestInstantiateGraphFormulaPreservesMaterializationWhenProjectionFails(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	deps := testDeps(graphV2SlingTestConfig(t, formulaDir), runtime.NewFake(), newFakeRunner().run)
	store := deps.Store
	deps.Events = events.NewFake()
	convoy, err := store.Create(beads.Bead{Title: "input", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := InstantiateSlingFormula(context.Background(), "graph-work", []string{formulaDir}, molecule.Options{Vars: map[string]string{"convoy_id": convoy.ID}}, "", "", "", config.Agent{Name: "worker"}, deps)
	if err != nil {
		t.Fatalf("InstantiateSlingFormula: %v", err)
	}
	var traces []string
	deps.Tracer = func(format string, args ...any) { traces = append(traces, fmt.Sprintf(format, args...)) }
	emitCurrentExecutionFacts(deps, beadstest.Graph(&getErrStore{Store: store, err: fmt.Errorf("projection store unavailable")}), result.RootID, "worker", "graph-work")
	if !slices.ContainsFunc(traces, func(trace string) bool { return strings.Contains(trace, "execution snapshot projection failed") }) {
		t.Fatalf("traces = %#v, want projection failure", traces)
	}
}

// TestSlingAttachGraphFormulaSecondBareBeadTargetLaunchBlocksAsDuplicate
// documents the #5420 fix: relaunching the SAME formula against the SAME
// bare bead target while its first launch's root is still live is a
// duplicate and must be blocked, not silently given a second fresh root.
// Before the fix this scenario was named
// "TestSlingAttachGraphFormulaCreatesFreshRootForBareBeadTarget" and
// asserted the opposite (a second, distinct live root) -- that assertion
// was pinning the bug itself: every bare-bead-target `--on` launch mints its
// own synthetic input convoy (graphv2.PrepareInvocation's Targeted branch),
// so nothing before this fix ever compared a new launch against a prior
// live one for the same (formula, bead) pair.
func TestSlingAttachGraphFormulaSecondBareBeadTargetLaunchBlocksAsDuplicate(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	first, err := s.AttachFormula(context.Background(), "graph-work", source.ID, a, FormulaOpts{})
	if err != nil {
		t.Fatalf("first AttachFormula: %v", err)
	}
	if first.WorkflowID == "" {
		t.Fatal("first launch: WorkflowID empty, want a live workflow root")
	}
	root, err := deps.Store.Get(first.WorkflowID)
	if err != nil {
		t.Fatal(err)
	}
	if got := root.Metadata[beadmeta.SourceBeadIDMetadataKey]; got != "" {
		t.Fatalf("root %s = %q, want empty -- convoy-first launches never stamp it", beadmeta.SourceBeadIDMetadataKey, got)
	}
	if got := root.Metadata[beadmeta.InputConvoyIDMetadataKey]; got == "" {
		t.Fatal("root gc.input_convoy_id = empty, want the launch's synthetic input convoy")
	}

	_, err = s.AttachFormula(context.Background(), "graph-work", source.ID, a, FormulaOpts{})
	if err == nil {
		t.Fatal("second AttachFormula error = nil, want conflict with the first launch's still-live root")
	}
	var conflictErr *sourceworkflow.ConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("second AttachFormula error = %v, want ConflictError", err)
	}
	if conflictErr.SourceBeadID != source.ID {
		t.Fatalf("ConflictError.SourceBeadID = %q, want %q", conflictErr.SourceBeadID, source.ID)
	}
	if !slices.Contains(conflictErr.WorkflowIDs, first.WorkflowID) {
		t.Fatalf("ConflictError.WorkflowIDs = %v, want to include %q", conflictErr.WorkflowIDs, first.WorkflowID)
	}
	if live := liveGraphV2Roots(t, deps.Store); len(live) != 1 {
		t.Fatalf("live graph roots = %d, want exactly 1 (no duplicate launched); roots=%+v", len(live), live)
	}
}

func TestSlingAttachGraphFormulaAllowsDifferentLiveBareBeadRoots(t *testing.T) {
	formulaDir := t.TempDir()
	writeNamedGraphV2ConvoyFormula(t, formulaDir, "graph-a")
	writeNamedGraphV2ConvoyFormula(t, formulaDir, "graph-b")
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	first, err := s.AttachFormula(context.Background(), "graph-a", source.ID, a, FormulaOpts{})
	if err != nil {
		t.Fatalf("first AttachFormula: %v", err)
	}
	second, err := s.AttachFormula(context.Background(), "graph-b", source.ID, a, FormulaOpts{})
	if err != nil {
		t.Fatalf("second AttachFormula: %v", err)
	}
	roots, err := deps.Store.ListByMetadata(map[string]string{"gc.formula_contract": "graph.v2"}, 0)
	if err != nil {
		t.Fatalf("ListByMetadata: %v", err)
	}
	var liveRoots []beads.Bead
	for _, root := range roots {
		if sourceworkflow.IsWorkflowRoot(root) && root.Status != "closed" {
			liveRoots = append(liveRoots, root)
		}
	}
	if len(liveRoots) != 2 {
		t.Fatalf("live graph roots = %+v, want two roots %s and %s", liveRoots, first.WorkflowID, second.WorkflowID)
	}
}

func TestInstantiateSlingFormulaForceReplacesGraphV2Root(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	convoy, err := deps.Store.Create(beads.Bead{Title: "input", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"convoy_id": convoy.ID}
	opts := molecule.Options{Vars: vars}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	first, err := InstantiateSlingFormula(context.Background(), "graph-work", []string{formulaDir}, opts, "", "default", "", a, deps)
	if err != nil {
		t.Fatalf("first InstantiateSlingFormula: %v", err)
	}
	second, err := InstantiateSlingFormula(context.Background(), "graph-work", []string{formulaDir}, opts, "", "default", "", a, deps, true)
	if err != nil {
		t.Fatalf("force InstantiateSlingFormula: %v", err)
	}
	if second.RootID == first.RootID {
		t.Fatalf("force RootID = %q, want fresh root", second.RootID)
	}
	oldRoot, err := deps.Store.Get(first.RootID)
	if err != nil {
		t.Fatalf("Get(old root): %v", err)
	}
	if oldRoot.Status != "closed" {
		t.Fatalf("old root status = %q, want closed", oldRoot.Status)
	}
	if got := oldRoot.Metadata["gc.failure_reason"]; got != "graphv2_force_replaced" {
		t.Fatalf("old root gc.failure_reason = %q, want graphv2_force_replaced", got)
	}
	newRoot, err := deps.Store.Get(second.RootID)
	if err != nil {
		t.Fatalf("Get(new root): %v", err)
	}
	if newRoot.Status == "closed" {
		t.Fatalf("new root status = %q, want live", newRoot.Status)
	}
}

func TestRollbackGraphV2ReplacementLaunchRestoresReplacedRoot(t *testing.T) {
	store := beads.NewMemStore()
	replaced, err := store.Create(beads.Bead{
		Title:    "old graph root",
		Type:     "task",
		Status:   "in_progress",
		Assignee: "worker-1",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.Create(beads.Bead{
		Title:    "old child",
		Type:     "task",
		Status:   "in_progress",
		ParentID: replaced.ID,
		Assignee: "worker-2",
		Metadata: map[string]string{
			"gc.root_bead_id": replaced.ID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshots, err := sourceworkflow.SnapshotOpenWorkflowBeads(beadstest.GraphMolecule(store), replaced.ID)
	if err != nil {
		t.Fatalf("SnapshotOpenWorkflowBeads: %v", err)
	}
	if _, err := sourceworkflow.CloseWorkflowSubtree(beadstest.GraphMolecule(store), replaced.ID); err != nil {
		t.Fatalf("CloseWorkflowSubtree(replaced): %v", err)
	}
	replacement, err := store.Create(beads.Bead{
		Title:  "new graph root",
		Type:   "task",
		Status: "in_progress",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	err = rollbackGraphV2ReplacementLaunch(beadstest.Graph(store), replacement.ID, graphV2ReplacementSnapshot{
		rootID:    replaced.ID,
		snapshots: snapshots,
	})
	if err != nil {
		t.Fatalf("rollbackGraphV2ReplacementLaunch: %v", err)
	}
	replacedAfter, err := store.Get(replaced.ID)
	if err != nil {
		t.Fatalf("Get(replaced): %v", err)
	}
	if replacedAfter.Status != "open" || replacedAfter.Assignee != "worker-1" {
		t.Fatalf("replaced root after rollback = %+v, want original state", replacedAfter)
	}
	childAfter, err := store.Get(child.ID)
	if err != nil {
		t.Fatalf("Get(child): %v", err)
	}
	if childAfter.Status != "open" || childAfter.Assignee != "worker-2" {
		t.Fatalf("child after rollback = %+v, want original state", childAfter)
	}
	replacementAfter, err := store.Get(replacement.ID)
	if err != nil {
		t.Fatalf("Get(replacement): %v", err)
	}
	if replacementAfter.Status != "closed" {
		t.Fatalf("replacement status = %q, want closed", replacementAfter.Status)
	}
}

func TestDoSlingDefaultGraphFormulaAllowsDifferentLiveBareBeadRoots(t *testing.T) {
	formulaDir := t.TempDir()
	writeNamedGraphV2ConvoyFormula(t, formulaDir, "graph-a")
	writeNamedGraphV2ConvoyFormula(t, formulaDir, "graph-b")
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.AttachFormula(context.Background(), "graph-a", source.ID, config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, FormulaOpts{})
	if err != nil {
		t.Fatalf("first AttachFormula: %v", err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), DefaultSlingFormula: stringPtr("graph-b")}
	result, err := DoSling(SlingOpts{Target: a, BeadOrFormula: source.ID}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	if result.WorkflowID == "" || result.WorkflowID == first.WorkflowID {
		t.Fatalf("WorkflowID = %q, want fresh root different from %s", result.WorkflowID, first.WorkflowID)
	}
}

func TestDoSlingBatchGraphFormulaTreatsConvoyAsSingleInput(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	runner := newFakeRunner()
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := deps.Store.Create(beads.Bead{Title: "child", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, convoy.ID, child.ID); err != nil {
		t.Fatal(err)
	}

	result, err := DoSlingBatch(SlingOpts{
		Target:        config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)},
		BeadOrFormula: convoy.ID,
		OnFormula:     "graph-work",
	}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSlingBatch: %v", err)
	}
	if result.Method != "on-formula" || result.WorkflowID == "" {
		t.Fatalf("result = %+v, want direct graph workflow attach", result)
	}
	root, err := deps.Store.Get(result.WorkflowID)
	if err != nil {
		t.Fatalf("Get(root): %v", err)
	}
	if got := root.Metadata["gc.input_convoy_id"]; got != convoy.ID {
		t.Fatalf("root input convoy = %q, want %q", got, convoy.ID)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner calls = %#v, want none for graph workflow launch", runner.calls)
	}
}

func writeGraphV2ConvoyFormula(t *testing.T, dir string) {
	t.Helper()
	writeNamedGraphV2ConvoyFormula(t, dir, "graph-work")
}

func writeNamedGraphV2ConvoyFormula(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name+".formula.toml"), []byte(fmt.Sprintf(`
formula = "%s"
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work for {{convoy_id}}"
`, name)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func graphV2SlingTestConfig(t *testing.T, formulaDir string) *config.City {
	t.Helper()
	formulatest.EnableV2ForTest(t)
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Daemon:    config.DaemonConfig{FormulaV2: boolPtr(true)},
		FormulaLayers: config.FormulaLayers{
			City: []string{formulaDir},
		},
		Agents: []config.Agent{slingControlDispatcherAgent()},
	}
	return cfg
}

func slingControlDispatcherAgent() config.Agent {
	return config.Agent{
		Name:              config.ControlDispatcherAgentName,
		StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
		ProcessNames:      []string{"gc"},
		MaxActiveSessions: intPtr(1),
	}
}

func TestSlingAttachGraphFormulaRejectsExistingLiveRoot(t *testing.T) {
	formulaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(formulaDir, "graph-work.toml"), []byte(`
formula = "graph-work"
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Daemon:    config.DaemonConfig{FormulaV2: boolPtr(true)},
		FormulaLayers: config.FormulaLayers{
			City: []string{formulaDir},
		},
		Agents: []config.Agent{slingControlDispatcherAgent()},
	}
	formulatest.EnableV2ForTest(t)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	source, err := deps.Store.Create(beads.Bead{ID: "BL-42", Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deps.Store.Create(beads.Bead{
		Title:  "existing workflow",
		Type:   "task",
		Status: "in_progress",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
			"gc.source_bead_id":   source.ID,
		},
	}); err != nil {
		t.Fatal(err)
	}

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.AttachFormula(context.Background(), "graph-work", source.ID, config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, FormulaOpts{})
	if err == nil {
		t.Fatal("AttachFormula error = nil, want conflict")
	}
	var conflictErr *sourceworkflow.ConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("AttachFormula error = %v, want ConflictError", err)
	}
	if conflictErr.SourceBeadID != source.ID {
		t.Fatalf("SourceBeadID = %q, want %q", conflictErr.SourceBeadID, source.ID)
	}
}

func TestSlingAttachNonGraphFormulaAllowsExistingLiveWorkflow(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		FormulaLayers: config.FormulaLayers{
			City: []string{sharedTestFormulaDir},
		},
	}
	config.InjectImplicitAgents(cfg)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	source, err := deps.Store.Create(beads.Bead{ID: "BL-42", Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deps.Store.Create(beads.Bead{
		Title:  "existing workflow",
		Type:   "task",
		Status: "in_progress",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
			"gc.source_bead_id":   source.ID,
		},
	}); err != nil {
		t.Fatal(err)
	}

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.AttachFormula(context.Background(), "code-review", source.ID, config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, FormulaOpts{})
	if err != nil {
		t.Fatalf("AttachFormula non-graph: %v", err)
	}
	if result.WispRootID == "" {
		t.Fatal("WispRootID = empty, want attached wisp")
	}
}

// graphV2ConvoyFirstSlingTestConfig builds a city config plus a plain (no
// {{convoy_id}} template reference) graph.v2 formula, matching the fixture
// TestSlingAttachGraphFormulaRejectsExistingLiveRoot uses for the legacy
// gc.source_bead_id-stamped scenario. A convoy-first `--on` launch mints its
// input convoy purely from being given a concrete target bead ID
// (graphv2.PrepareInvocation's Targeted branch) -- the formula need not
// reference convoy_id at all for that to happen.
func graphV2ConvoyFirstSlingTestConfig(t *testing.T) SlingDeps {
	t.Helper()
	formulaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(formulaDir, "graph-work.toml"), []byte(`
formula = "graph-work"
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.CityPath = t.TempDir()
	return deps
}

// TestSlingAttachGraphFormulaConvoyFirstNoExistingRootProceeds is the
// no-false-positive counterpart of
// TestSlingAttachGraphFormulaSecondBareBeadTargetLaunchBlocksAsDuplicate: a
// convoy-first `--on` launch against a bead with no prior workflow must
// launch normally. The new convoy-tracking lookup must not treat the launch's
// own freshly-minted (still rootless) input convoy, or an unrelated convoy
// that merely tracks the bead for other reasons, as a conflict.
func TestSlingAttachGraphFormulaConvoyFirstNoExistingRootProceeds(t *testing.T) {
	deps := graphV2ConvoyFirstSlingTestConfig(t)
	source, err := deps.Store.Create(beads.Bead{ID: "BL-42", Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	// An unrelated (non-synthetic) convoy already tracks the source bead --
	// e.g. an epic/auto-convoy grouping -- and tracks no workflow root. It
	// must not be mistaken for a blocking attachment.
	unrelated, err := deps.Store.Create(beads.Bead{Title: "grouping convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, unrelated.ID, source.ID); err != nil {
		t.Fatal(err)
	}

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.AttachFormula(context.Background(), "graph-work", source.ID, config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, FormulaOpts{})
	if err != nil {
		t.Fatalf("AttachFormula: %v", err)
	}
	if result.WorkflowID == "" {
		t.Fatal("WorkflowID = empty, want a live workflow root")
	}
	if live := liveGraphV2Roots(t, deps.Store); len(live) != 1 {
		t.Fatalf("live graph roots = %d, want exactly 1; roots=%+v", len(live), live)
	}
}

// TestSlingAttachGraphFormulaForceRelaunchesDespiteLiveConvoyTrackedRoot
// pins the --force escape hatch on the convoy-first path. The CLI advertises
// --force as the override for exactly this ConflictError, so the guard added
// for #5420 must not become the one conflict class --force cannot clear.
//
// Note what --force does here today: it launches a SECOND live root beside
// the first rather than superseding it. That is unchanged pre-existing
// behavior on this path -- snapshotGraphV2ReplacementRoot keys the
// replacement on RootKey(inputConvoyID, ...), and a bare-bead `--on` mints a
// fresh synthetic input convoy per launch, so the prior root is never the
// replacement candidate. Making --force supersede instead is filed as
// follow-up, not attempted here.
func TestSlingAttachGraphFormulaForceRelaunchesDespiteLiveConvoyTrackedRoot(t *testing.T) {
	deps := graphV2ConvoyFirstSlingTestConfig(t)
	source, err := deps.Store.Create(beads.Bead{ID: "BL-42", Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	first, err := s.AttachFormula(context.Background(), "graph-work", source.ID, a, FormulaOpts{})
	if err != nil {
		t.Fatalf("first AttachFormula: %v", err)
	}
	if first.WorkflowID == "" {
		t.Fatal("first launch: WorkflowID empty, want a live workflow root")
	}

	second, err := s.AttachFormula(context.Background(), "graph-work", source.ID, a, FormulaOpts{Force: true})
	if err != nil {
		t.Fatalf("forced AttachFormula: %v, want nil -- --force must override the convoy-tracked duplicate guard", err)
	}
	if second.WorkflowID == "" {
		t.Fatal("forced launch: WorkflowID empty, want a live workflow root")
	}
	if second.WorkflowID == first.WorkflowID {
		t.Fatalf("forced WorkflowID = %q, want a root distinct from the first launch's", second.WorkflowID)
	}
}

// TestCheckNoMoleculeChildrenConvoyLookupDoesNotShadowV1Children guards the
// v1 (legacy) molecule/wisp-child dedup path: a bead with a direct DB-child
// molecule attachment (the pre-#5420 detection route) must still be found
// exactly the same way when the new convoy-tracking lookup runs alongside it
// and has nothing to contribute (no convoy tracks the bead at all). The
// convoy-based addition to CollectAttachedBeads must be purely additive.
func TestCheckNoMoleculeChildrenConvoyLookupDoesNotShadowV1Children(t *testing.T) {
	store := beads.NewMemStore()
	// Assigned, so checkNoMoleculeChildren's auto-burn branch (reserved for an
	// unassigned parent's stale attachment) does not apply and the existing
	// molecule child must block instead.
	source, err := store.Create(beads.Bead{Title: "source", Type: "task", Status: "open", Assignee: "mayor"})
	if err != nil {
		t.Fatal(err)
	}
	molBead, err := store.Create(beads.Bead{
		Title:    "molecule",
		Type:     "molecule",
		Status:   "open",
		ParentID: source.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	var result SlingResult
	err = checkNoMoleculeChildren(store, source.ID, withStore(SlingDeps{}, store).attachmentScope(), &result, false)
	if err == nil {
		t.Fatal("checkNoMoleculeChildren error = nil, want blocking molecule child")
	}
	if want := fmt.Sprintf("bead %s already has attached molecule %s", source.ID, molBead.ID); err.Error() != want {
		t.Fatalf("checkNoMoleculeChildren error = %q, want %q", err.Error(), want)
	}

	label, id := withStore(SlingDeps{}, store).FindBlockingMolecule(store, source.ID)
	if label != "molecule" || id != molBead.ID {
		t.Fatalf("FindBlockingMolecule = (%q, %q), want (\"molecule\", %q)", label, id, molBead.ID)
	}
}

// trackedGraphV2Root creates a live graph.v2 workflow root stamped as if it
// had been launched from inputConvoyID by formulaName -- the exact durable
// shape stampGraphV2RootMetadata leaves behind for a convoy-first launch
// (no gc.source_bead_id, only gc.input_convoy_id).
func trackedGraphV2Root(t *testing.T, store beads.Store, inputConvoyID, formulaName, status string) beads.Bead {
	t.Helper()
	root, err := store.Create(beads.Bead{
		Title: "workflow root for " + inputConvoyID,
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
			beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
			beadmeta.FormulaNameMetadataKey:     formulaName,
			beadmeta.InputConvoyIDMetadataKey:   inputConvoyID,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Create fills in Status itself, so a terminal fixture has to be set
	// afterwards.
	if status != root.Status {
		if err := store.Update(root.ID, beads.UpdateOpts{Status: &status}); err != nil {
			t.Fatal(err)
		}
		if root, err = store.Get(root.ID); err != nil {
			t.Fatal(err)
		}
	}
	if root.Status != status {
		t.Fatalf("fixture root status = %q, want %q", root.Status, status)
	}
	return root
}

// TestSlingAttachGraphFormulaMultiItemConvoyRootDoesNotBlockMemberLaunch
// pins the scope of the #5420 guard to "(formula, THIS bead)". A workflow
// launched against a real multi-item convoy stamps gc.input_convoy_id with
// that convoy itself (graphv2.NormalizeInputConvoy returns a convoy target
// unchanged), and that convoy tracks each of its members -- so a lookup
// keyed on "any convoy tracking this bead" would let a convoy-level launch
// block a later per-member `--on` of the same formula, misattributing the
// ConflictError to the member bead. Only the launch's own synthetic
// single-item input convoy counts.
func TestSlingAttachGraphFormulaMultiItemConvoyRootDoesNotBlockMemberLaunch(t *testing.T) {
	deps := graphV2ConvoyFirstSlingTestConfig(t)
	member, err := deps.Store.Create(beads.Bead{ID: "BL-70", Title: "member", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	sibling, err := deps.Store.Create(beads.Bead{ID: "BL-71", Title: "sibling", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	// A real (non-synthetic) multi-item convoy, as a convoy-level launch
	// would use it: it tracks both members and carries no gc.synthetic stamp.
	convoy, err := deps.Store.Create(beads.Bead{Title: "release convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{member.ID, sibling.ID} {
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, convoy.ID, item); err != nil {
			t.Fatal(err)
		}
	}
	blocking := trackedGraphV2Root(t, deps.Store, convoy.ID, "graph-work", "open")

	roots, err := liveConvoyTrackedWorkflowRoots(deps.Store, deps.GraphStore, member.ID, "graph-work")
	if err != nil {
		t.Fatalf("liveConvoyTrackedWorkflowRoots: %v", err)
	}
	if len(roots) != 0 {
		t.Fatalf("liveConvoyTrackedWorkflowRoots = %+v, want none -- %s belongs to a multi-item convoy launch, not to %s", roots, blocking.ID, member.ID)
	}

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.AttachFormula(context.Background(), "graph-work", member.ID, config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, FormulaOpts{})
	if err != nil {
		t.Fatalf("AttachFormula on convoy member: %v", err)
	}
	if result.WorkflowID == "" {
		t.Fatal("WorkflowID = empty, want a live workflow root for the member launch")
	}
	if result.WorkflowID == blocking.ID {
		t.Fatalf("WorkflowID = %q, want a root distinct from the convoy-level launch's", result.WorkflowID)
	}
}

// TestLiveConvoyTrackedWorkflowRootsSkipsTerminalRoots covers both terminal
// statuses convoycore.IsTerminalStatus recognizes. A tombstoned root is as
// dead as a closed one, so neither may block a relaunch of the same formula
// against the same bead.
func TestLiveConvoyTrackedWorkflowRootsSkipsTerminalRoots(t *testing.T) {
	for _, tc := range []struct {
		status    string
		wantRoots int
	}{
		{status: "open", wantRoots: 1},
		{status: "closed", wantRoots: 0},
		{status: "tombstone", wantRoots: 0},
	} {
		t.Run(tc.status, func(t *testing.T) {
			deps := graphV2ConvoyFirstSlingTestConfig(t)
			source, err := deps.Store.Create(beads.Bead{ID: "BL-80", Title: "work", Type: "task", Status: "open"})
			if err != nil {
				t.Fatal(err)
			}
			// The synthetic single-item input convoy a prior bare-bead `--on`
			// launch of graph-work would have minted for this bead.
			convoy, err := deps.Store.Create(beads.Bead{
				Title:    "input convoy for " + source.ID,
				Type:     "convoy",
				Status:   "open",
				Metadata: map[string]string{beadmeta.SyntheticMetadataKey: "true"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, convoy.ID, source.ID); err != nil {
				t.Fatal(err)
			}
			trackedGraphV2Root(t, deps.Store, convoy.ID, "graph-work", tc.status)

			roots, err := liveConvoyTrackedWorkflowRoots(deps.Store, deps.GraphStore, source.ID, "graph-work")
			if err != nil {
				t.Fatalf("liveConvoyTrackedWorkflowRoots: %v", err)
			}
			if len(roots) != tc.wantRoots {
				t.Fatalf("liveConvoyTrackedWorkflowRoots = %d roots %+v, want %d for a %s root", len(roots), roots, tc.wantRoots, tc.status)
			}

			err = checkLegacySourceWorkflowConflict(deps, source.ID, "graph-work", false)
			var conflictErr *sourceworkflow.ConflictError
			if tc.wantRoots == 0 {
				if err != nil {
					t.Fatalf("checkLegacySourceWorkflowConflict error = %v, want nil -- a %s root must not block relaunch", err, tc.status)
				}
				return
			}
			if !errors.As(err, &conflictErr) {
				t.Fatalf("checkLegacySourceWorkflowConflict error = %v, want ConflictError for a live root", err)
			}
		})
	}
}

// TestCheckLegacySourceWorkflowConflictMarksConvoyTrackedRoots pins the
// information the cleanup hint needs (ga-x9hgdu). A root found only through the
// synthetic input convoy carries no gc.source_bead_id, so `gc workflow
// delete-source` cannot see it: the ConflictError must say which of its
// WorkflowIDs came by that route, or every renderer would suggest a remedy that
// cannot clear it.
func TestCheckLegacySourceWorkflowConflictMarksConvoyTrackedRoots(t *testing.T) {
	deps := graphV2ConvoyFirstSlingTestConfig(t)
	source, err := deps.Store.Create(beads.Bead{ID: "BL-81", Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	convoy, err := deps.Store.Create(beads.Bead{
		Title:    "input convoy for " + source.ID,
		Type:     "convoy",
		Status:   "open",
		Metadata: map[string]string{beadmeta.SyntheticMetadataKey: "true"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, convoy.ID, source.ID); err != nil {
		t.Fatal(err)
	}
	root := trackedGraphV2Root(t, deps.Store, convoy.ID, "graph-work", "open")

	err = checkLegacySourceWorkflowConflict(deps, source.ID, "graph-work", false)
	var conflictErr *sourceworkflow.ConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("checkLegacySourceWorkflowConflict error = %v, want ConflictError", err)
	}
	if !slices.Equal(conflictErr.WorkflowIDs, []string{root.ID}) {
		t.Fatalf("WorkflowIDs = %v, want [%s]", conflictErr.WorkflowIDs, root.ID)
	}
	if !slices.Equal(conflictErr.ConvoyTrackedWorkflowIDs, []string{root.ID}) {
		t.Fatalf("ConvoyTrackedWorkflowIDs = %v, want [%s]: the root is reachable only through the convoy-tracking route", conflictErr.ConvoyTrackedWorkflowIDs, root.ID)
	}
}

// TestSlingAttachGraphFormulaDistinctFormulasBothLaunch pins the other half
// of the "(formula, target bead)" contract: two DIFFERENT formulas against
// one bead are legitimate concurrent work (a review workflow and a build
// workflow on one source bead), not a duplicate, so the second must launch.
func TestSlingAttachGraphFormulaDistinctFormulasBothLaunch(t *testing.T) {
	formulaDir := t.TempDir()
	writeNamedGraphV2ConvoyFormula(t, formulaDir, "graph-work")
	writeNamedGraphV2ConvoyFormula(t, formulaDir, "graph-review")
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.CityPath = t.TempDir()

	source, err := deps.Store.Create(beads.Bead{ID: "BL-90", Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	first, err := s.AttachFormula(context.Background(), "graph-work", source.ID, a, FormulaOpts{})
	if err != nil {
		t.Fatalf("first AttachFormula(graph-work): %v", err)
	}
	second, err := s.AttachFormula(context.Background(), "graph-review", source.ID, a, FormulaOpts{})
	if err != nil {
		t.Fatalf("second AttachFormula(graph-review): %v", err)
	}
	if first.WorkflowID == "" || second.WorkflowID == "" {
		t.Fatalf("WorkflowIDs = (%q, %q), want both non-empty", first.WorkflowID, second.WorkflowID)
	}
	if first.WorkflowID == second.WorkflowID {
		t.Fatalf("WorkflowID = %q for both formulas, want a distinct root per formula", first.WorkflowID)
	}
	if live := liveGraphV2Roots(t, deps.Store); len(live) != 2 {
		t.Fatalf("live graph roots = %d, want 2 (one per formula); roots=%+v", len(live), live)
	}
}

func TestSourceWorkflowLockScopeUsesStorePath(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "alpha", Path: "rigs/alpha"},
		},
	}
	if got := sourceWorkflowLockScope(SlingDeps{
		CityPath: "/city",
		StoreRef: "city:test-city",
		Cfg:      cfg,
	}); got != filepath.Clean("/city") {
		t.Fatalf("city scope = %q, want /city", got)
	}
	if got := sourceWorkflowLockScope(SlingDeps{
		CityPath: "/city",
		StoreRef: "rig:alpha",
		Cfg:      cfg,
	}); got != filepath.Join("/city", "rigs", "alpha") {
		t.Fatalf("rig scope = %q, want %q", got, filepath.Join("/city", "rigs", "alpha"))
	}
	wantShared := sourceworkflow.LockScopeForStoreRef("/city", "", "rig:alpha", func(rigName string) (string, bool) {
		if rigName != "alpha" {
			return "", false
		}
		return "rigs/alpha", true
	})
	if got := sourceWorkflowLockScope(SlingDeps{
		CityPath: "/city",
		StoreRef: "rig:alpha",
		Cfg:      cfg,
	}); got != wantShared {
		t.Fatalf("rig scope = %q, want shared helper scope %q", got, wantShared)
	}
}

type sourceWorkflowListFailStore struct {
	beads.Store
	err error
}

func (s sourceWorkflowListFailStore) List(beads.ListQuery) ([]beads.Bead, error) {
	return nil, s.err
}

func TestListSourceWorkflowRootsSkipsNonSourceListFailureAndKeepsSingletonGuard(t *testing.T) {
	sourceStore := beads.NewMemStore()
	healthyStore := beads.NewMemStore()
	root, err := healthyStore.Create(beads.Bead{
		ID:     "wf-existing",
		Title:  "existing workflow",
		Type:   "task",
		Status: "in_progress",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:           beadmeta.KindWorkflow,
			beadmeta.SourceBeadIDMetadataKey:   "mc-source",
			beadmeta.SourceStoreRefMetadataKey: "city:test",
		},
	})
	if err != nil {
		t.Fatalf("Create(root): %v", err)
	}

	var warnings []string
	deps := withStore(SlingDeps{
		StoreRef: "city:test",
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			return []SourceWorkflowStore{
				{Store: sourceStore, StoreRef: "city:test"},
				{Store: sourceWorkflowListFailStore{Store: beads.NewMemStore(), err: errors.New("schema v54 has no revision")}, StoreRef: "rig:stale"},
				{Store: healthyStore, StoreRef: "rig:healthy"},
			}, nil
		},
		SourceWorkflowStoreScanWarning: func(storeRef string, err error) {
			warnings = append(warnings, storeRef+": "+err.Error())
		},
	}, sourceStore)

	err = checkLegacySourceWorkflowConflict(deps, "mc-source", "", false)
	var conflictErr *sourceworkflow.ConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("checkLegacySourceWorkflowConflict error = %v, want ConflictError", err)
	}
	if !slices.Equal(conflictErr.WorkflowIDs, []string{root.ID}) {
		t.Fatalf("conflicting workflow IDs = %v, want [%s]", conflictErr.WorkflowIDs, root.ID)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "rig:stale") || !strings.Contains(warnings[0], "revision") {
		t.Fatalf("scan warnings = %q, want one warning for rig:stale revision failure", warnings)
	}
}

func TestListSourceWorkflowRootsKeepsSourceStoreListFailureStrict(t *testing.T) {
	readErr := errors.New("source store read failed")
	var warned bool
	deps := withStore(SlingDeps{
		StoreRef: "city:test",
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			return []SourceWorkflowStore{
				{Store: sourceWorkflowListFailStore{Store: beads.NewMemStore(), err: readErr}, StoreRef: "city:test"},
				{Store: beads.NewMemStore(), StoreRef: "rig:healthy"},
			}, nil
		},
		SourceWorkflowStoreScanWarning: func(string, error) { warned = true },
	}, sourceWorkflowListFailStore{Store: beads.NewMemStore(), err: readErr})

	_, err := listSourceWorkflowRoots(deps, "mc-source")
	if !errors.Is(err, readErr) {
		t.Fatalf("listSourceWorkflowRoots error = %v, want source store error %v", err, readErr)
	}
	if warned {
		t.Fatal("source store failure was downgraded to a warning")
	}
}

func TestListSourceWorkflowRootsScansAlreadyOpenSourceStoreWhenListerOmitsIt(t *testing.T) {
	sourceStore := beads.NewMemStore()
	root, err := sourceStore.Create(beads.Bead{
		ID:     "wf-selected",
		Title:  "selected-store workflow",
		Type:   "task",
		Status: "in_progress",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:           beadmeta.KindWorkflow,
			beadmeta.SourceBeadIDMetadataKey:   "mc-source",
			beadmeta.SourceStoreRefMetadataKey: "city:test",
		},
	})
	if err != nil {
		t.Fatalf("Create(root): %v", err)
	}
	deps := withStore(SlingDeps{
		StoreRef: "city:test",
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			return []SourceWorkflowStore{{Store: beads.NewMemStore(), StoreRef: "rig:healthy"}}, nil
		},
		SourceWorkflowStoreScanWarning: func(string, error) {},
	}, sourceStore)

	err = checkLegacySourceWorkflowConflict(deps, "mc-source", "", false)
	var conflictErr *sourceworkflow.ConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("checkLegacySourceWorkflowConflict error = %v, want ConflictError from already-open source store", err)
	}
	if !slices.Equal(conflictErr.WorkflowIDs, []string{root.ID}) {
		t.Fatalf("conflicting workflow IDs = %v, want [%s]", conflictErr.WorkflowIDs, root.ID)
	}
}

func TestListSourceWorkflowRootsKeepsNonSourceFailureStrictWithoutWarningSink(t *testing.T) {
	readErr := errors.New("unreported stale store")
	deps := withStore(SlingDeps{
		StoreRef: "city:test",
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			return []SourceWorkflowStore{
				{Store: beads.NewMemStore(), StoreRef: "city:test"},
				{Store: sourceWorkflowListFailStore{Store: beads.NewMemStore(), err: readErr}, StoreRef: "rig:stale"},
			}, nil
		},
	}, beads.NewMemStore())

	_, err := listSourceWorkflowRoots(deps, "mc-source")
	if !errors.Is(err, readErr) {
		t.Fatalf("listSourceWorkflowRoots error = %v, want unreported scan failure %v", err, readErr)
	}
}

func TestListSourceWorkflowRootsFailsWhenSelectedAndNonSourceScansFail(t *testing.T) {
	selectedErr := errors.New("selected store failed")
	var warnings []string
	deps := withStore(SlingDeps{
		StoreRef: "city:test",
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			return []SourceWorkflowStore{
				{Store: sourceWorkflowListFailStore{Store: beads.NewMemStore(), err: errors.New("stale store failed")}, StoreRef: "rig:stale"},
				{Store: sourceWorkflowListFailStore{Store: beads.NewMemStore(), err: selectedErr}, StoreRef: "city:test"},
			}, nil
		},
		SourceWorkflowStoreScanWarning: func(storeRef string, _ error) {
			warnings = append(warnings, storeRef)
		},
	}, sourceWorkflowListFailStore{Store: beads.NewMemStore(), err: selectedErr})

	_, err := listSourceWorkflowRoots(deps, "mc-source")
	if !errors.Is(err, selectedErr) {
		t.Fatalf("listSourceWorkflowRoots error = %v, want selected scan error %v", err, selectedErr)
	}
	if !slices.Equal(warnings, []string{"rig:stale"}) {
		t.Fatalf("scan warnings = %v, want only the skipped non-source store", warnings)
	}
}

func TestListSourceWorkflowRootsFailsWhenListerHasNoUsableStores(t *testing.T) {
	deps := withStore(SlingDeps{
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			return []SourceWorkflowStore{{StoreRef: "rig:nil"}}, nil
		},
		SourceWorkflowStoreScanWarning: func(string, error) {},
	}, beads.NewMemStore())

	_, err := listSourceWorkflowRoots(deps, "mc-source")
	if err == nil || !strings.Contains(err.Error(), "no source workflow stores") {
		t.Fatalf("listSourceWorkflowRoots error = %v, want no-usable-store failure", err)
	}
}

func TestSlingExpandConvoy(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	store := deps.Store
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if _, err := store.Create(beads.Bead{Title: "task1", Type: "task", ParentID: convoy.ID, Status: "open"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{Title: "task2", Type: "task", ParentID: convoy.ID, Status: "open"}); err != nil {
		t.Fatal(err)
	}

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	result, err := s.ExpandConvoy(context.Background(), convoy.ID, a, RouteOpts{}, store)
	if err != nil {
		t.Fatalf("ExpandConvoy: %v", err)
	}
	if result.Routed != 2 {
		t.Errorf("Routed = %d, want 2", result.Routed)
	}
	if result.Total != 2 {
		t.Errorf("Total = %d, want 2", result.Total)
	}
	if len(result.Children) != 2 {
		t.Fatalf("Children = %d, want 2", len(result.Children))
	}
}

// TestExpandConvoyReassignClearsAssignee is a regression test for the
// local/remote inversion a Fable red-team caught (2026-07-08): the local
// plain-bead-no-formula sling path routes through ExpandConvoy, which dropped
// RouteOpts.Reassign, so `gc sling <bead> --reassign` silently kept a human
// assignee locally while the remote path (RouteBead->DoSling) honored it. A
// plain (non-container) bead in ExpandConvoy delegates to DoSling
// (sling_core.go:1163-1168), which clears the assignee only if Reassign
// threaded through. (Convoy-container children route via DoSlingBatch's own
// per-child loop, which does not clear assignees — a separate, unrelated path.)
func TestExpandConvoyReassignClearsAssignee(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	store := deps.Store
	bead, err := store.Create(beads.Bead{Title: "task", Type: "task", Status: "open", Assignee: "human-1"})
	if err != nil {
		t.Fatal(err)
	}

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	if _, err := s.ExpandConvoy(context.Background(), bead.ID, a, RouteOpts{Reassign: true}, store); err != nil {
		t.Fatalf("ExpandConvoy: %v", err)
	}
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Assignee != "" {
		t.Fatalf("Assignee = %q, want cleared — Reassign must thread through ExpandConvoy->DoSling", got.Assignee)
	}
}

// TestExpandConvoyNoFormulaSuppressesDefaultFormula is a regression test for
// the bug where ExpandConvoy did not propagate NoFormula into DoSlingBatch,
// causing the default_sling_formula to fire even when --no-formula was set.
func TestExpandConvoyNoFormulaSuppressesDefaultFormula(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	store := deps.Store

	// Agent with a default_sling_formula configured.
	a := config.Agent{Name: "mayor", DefaultSlingFormula: stringPtr("code-review"), MaxActiveSessions: intPtr(1)}

	bead, err := store.Create(beads.Bead{Title: "task", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}

	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}

	// NoFormula=true: formula must NOT be invoked.
	result, err := s.ExpandConvoy(context.Background(), bead.ID, a, RouteOpts{NoFormula: true}, store)
	if err != nil {
		t.Fatalf("ExpandConvoy with NoFormula=true: %v", err)
	}
	if result.WispRootID != "" || result.WorkflowID != "" {
		t.Errorf("expected no formula attachment; WispRootID=%q WorkflowID=%q", result.WispRootID, result.WorkflowID)
	}
	if len(runner.calls) != 1 {
		t.Errorf("expected 1 route call, got %d", len(runner.calls))
	}
}

func TestDoSlingPoolEmptyWarns(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "pool", MaxActiveSessions: intPtr(0)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, seededStore("BL-1"))
	result, err := DoSling(testOpts(a, "BL-1"), deps, nil)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	if !result.PoolEmpty {
		t.Error("expected PoolEmpty=true for max=0")
	}
}

func TestFinalizeAutoConvoy(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	b, _ := deps.Store.Create(beads.Bead{Title: "work", Type: "task"})

	result, err := DoSling(SlingOpts{
		Target: a, BeadOrFormula: b.ID,
	}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	if result.ConvoyID == "" {
		t.Error("expected auto-convoy creation")
	}
	// Verify convoy bead exists in store.
	if _, err := deps.Store.Get(result.ConvoyID); err != nil {
		t.Errorf("convoy %s not found in store: %v", result.ConvoyID, err)
	}
}

// TestFinalizeAutoConvoyPreservesEpicParent is a regression test for the
// bug where `gc sling` re-parented a bead to its auto-convoy via
// `bd update --parent`, silently evicting the bead's existing
// parent-child edge to its epic. After this fix, the auto-convoy links
// to the bead via a "tracks" dep instead, leaving the epic parent
// intact.
func TestFinalizeAutoConvoyPreservesEpicParent(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)

	epic, err := deps.Store.Create(beads.Bead{Title: "epic", Type: "epic"})
	if err != nil {
		t.Fatalf("create epic: %v", err)
	}
	child, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", ParentID: epic.ID})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}

	result, err := DoSling(SlingOpts{Target: a, BeadOrFormula: child.ID}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	if result.ConvoyID == "" {
		t.Fatal("expected auto-convoy creation")
	}

	got, err := deps.Store.Get(child.ID)
	if err != nil {
		t.Fatalf("get child: %v", err)
	}
	if got.ParentID != epic.ID {
		t.Errorf("child parent = %q, want %q (epic parent evicted by sling)", got.ParentID, epic.ID)
	}

	epicChildren, err := deps.Store.Children(epic.ID)
	if err != nil {
		t.Fatalf("epic children: %v", err)
	}
	var found bool
	for _, c := range epicChildren {
		if c.ID == child.ID {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("epic %s children missing %s; got %d children", epic.ID, child.ID, len(epicChildren))
	}

	convoyOut, err := deps.Store.DepList(result.ConvoyID, "down")
	if err != nil {
		t.Fatalf("DepList convoy: %v", err)
	}
	var tracks bool
	for _, d := range convoyOut {
		if d.DependsOnID == child.ID && d.Type == "tracks" {
			tracks = true
			break
		}
	}
	if !tracks {
		t.Errorf("convoy %s has no tracks dep to %s; got deps=%v", result.ConvoyID, child.ID, convoyOut)
	}
}

// failingDepAddStore wraps a beads.Store and returns an error when
// DepAdd is called with a specific dep type. Used to exercise error
// branches in code that links beads via DepAdd.
type failingDepAddStore struct {
	beads.Store
	failType string
	err      error
}

func (f *failingDepAddStore) DepAdd(issueID, dependsOnID, depType string) error {
	if depType == f.failType {
		return f.err
	}
	return f.Store.DepAdd(issueID, dependsOnID, depType)
}

// TestFinalizeAutoConvoyTracksDepAddError covers the error branch of
// the auto-convoy linking step: if DepAdd("tracks") fails, the failure
// is recorded in result.MetadataErrors rather than bubbled up.
func TestFinalizeAutoConvoyTracksDepAddError(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, &failingDepAddStore{
		Store:    deps.Store,
		failType: "tracks",
		err:      errors.New("injected DepAdd failure"),
	})

	b, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task"})
	if err != nil {
		t.Fatalf("create bead: %v", err)
	}

	result, err := DoSling(SlingOpts{Target: a, BeadOrFormula: b.ID}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	// When DepAdd fails, result.ConvoyID is intentionally left unset and
	// the error is appended to MetadataErrors (soft failure — sling
	// itself still succeeds).
	if result.ConvoyID != "" {
		t.Errorf("result.ConvoyID = %q, want empty (DepAdd failed)", result.ConvoyID)
	}

	var found bool
	for _, e := range result.MetadataErrors {
		if strings.Contains(e, "linking bead to convoy") && strings.Contains(e, "injected DepAdd failure") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected MetadataErrors to include tracks DepAdd failure; got %v", result.MetadataErrors)
	}
}

// TestFinalizeAutoConvoyTracksDepCreated is a regression test for
// "Field 'id' doesn't have a default value" on dependencies.id: Dolt strips
// DEFAULT (uuid()) when migration 0043 runs via PREPARE/EXECUTE, causing
// every DepAdd to fail silently via MetadataErrors. Verify that DoSling
// creates the convoy→bead tracks dependency with no metadata errors.
func TestFinalizeAutoConvoyTracksDepCreated(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)

	b, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task"})
	if err != nil {
		t.Fatalf("create bead: %v", err)
	}

	result, err := DoSling(SlingOpts{Target: a, BeadOrFormula: b.ID}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	if result.ConvoyID == "" {
		t.Fatal("expected auto-convoy creation")
	}
	if len(result.MetadataErrors) != 0 {
		t.Errorf("unexpected MetadataErrors (dep link failure?): %v", result.MetadataErrors)
	}

	downDeps, err := deps.Store.DepList(result.ConvoyID, "down")
	if err != nil {
		t.Fatalf("DepList convoy: %v", err)
	}
	var tracks bool
	for _, d := range downDeps {
		if d.DependsOnID == b.ID && d.Type == "tracks" {
			tracks = true
			break
		}
	}
	if !tracks {
		t.Errorf("convoy %s missing tracks dep to bead %s; deps=%v", result.ConvoyID, b.ID, downDeps)
	}
}

func TestFinalizeNoConvoyWhenSuppressed(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, seededStore("BL-1"))

	result, err := DoSling(SlingOpts{
		Target: a, BeadOrFormula: "BL-1", NoConvoy: true,
	}, deps, nil)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	if result.ConvoyID != "" {
		t.Errorf("expected no convoy, got %q", result.ConvoyID)
	}
}

func TestDoSlingBatchPartialFailure(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	store := deps.Store
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if _, err := store.Create(beads.Bead{Title: "t1", Type: "task", ParentID: convoy.ID, Status: "open"}); err != nil {
		t.Fatal(err)
	}
	b2, _ := store.Create(beads.Bead{Title: "t2", Type: "task", ParentID: convoy.ID, Status: "open"})
	if _, err := store.Create(beads.Bead{Title: "t3", Type: "task", ParentID: convoy.ID, Status: "open"}); err != nil {
		t.Fatal(err)
	}
	// Fail the runner for the second child's actual bead ID.
	runner.on(b2.ID, fmt.Errorf("runner failed"))

	result, err := DoSlingBatch(SlingOpts{
		Target: a, BeadOrFormula: convoy.ID,
	}, deps, store)
	// Partial failure returns error but result has per-child data.
	if err == nil {
		t.Fatal("expected error for partial failure")
	}
	if result.Routed != 2 {
		t.Errorf("Routed = %d, want 2", result.Routed)
	}
	if result.Failed != 1 {
		t.Errorf("Failed = %d, want 1", result.Failed)
	}
	// Find the failed child.
	for _, c := range result.Children {
		if c.BeadID == b2.ID && !c.Failed {
			t.Errorf("expected child %s to be failed", b2.ID)
		}
	}
}

// A child refused because its source bead already has a live workflow keeps
// that typed conflict on its result, so a caller holding only the per-child
// results (POST /sling's partial response) can still name the blocking
// workflows and the cleanup. Any other failure carries no conflict.
func TestDoSlingBatchPartialFailureKeepsChildConflict(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	store := deps.Store
	convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	var children []beads.Bead
	for _, title := range []string{"routed", "conflicted", "plain"} {
		child, err := store.Create(beads.Bead{Title: title, Type: "task", ParentID: convoy.ID, Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		children = append(children, child)
	}
	routed, conflicted, plain := children[0], children[1], children[2]
	conflict := &sourceworkflow.ConflictError{SourceBeadID: conflicted.ID, WorkflowIDs: []string{"wf-1"}}
	runner.on(conflicted.ID, fmt.Errorf("routing %s: %w", conflicted.ID, conflict))
	runner.on(plain.ID, errors.New("runner failed"))

	result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: convoy.ID}, deps, store)
	if err == nil {
		t.Fatal("expected an error for a partial failure")
	}
	byID := map[string]SlingChildResult{}
	for _, c := range result.Children {
		byID[c.BeadID] = c
	}
	if got := byID[conflicted.ID]; !got.Failed || got.Conflict != conflict {
		t.Fatalf("conflicted child: failed=%v conflict=%#v, want failed with the runner's ConflictError", got.Failed, got.Conflict)
	}
	if got := byID[plain.ID]; !got.Failed || got.Conflict != nil {
		t.Fatalf("plainly failed child: failed=%v conflict=%#v, want failed with no conflict", got.Failed, got.Conflict)
	}
	if got := byID[routed.ID]; !got.Routed || got.Conflict != nil {
		t.Fatalf("routed child: routed=%v conflict=%#v, want routed with no conflict", got.Routed, got.Conflict)
	}
}

func TestFindBlockingMolecule(t *testing.T) {
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		{ID: "BL-1", Type: "task", Status: "open"},
		{ID: "MOL-1", Type: "molecule", Status: "open", ParentID: "BL-1"},
	}, nil)
	label, id := withStore(SlingDeps{}, store).FindBlockingMolecule(store, "BL-1")
	if label != "molecule" {
		t.Errorf("label = %q, want molecule", label)
	}
	if id != "MOL-1" {
		t.Errorf("id = %q, want MOL-1", id)
	}
}

func TestFindBlockingMoleculeNone(t *testing.T) {
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		{ID: "BL-1", Type: "task", Status: "open"},
	}, nil)
	label, id := withStore(SlingDeps{}, store).FindBlockingMolecule(store, "BL-1")
	if label != "" || id != "" {
		t.Errorf("expected no blocking molecule, got %q %q", label, id)
	}
}

func TestFindBlockingAttachmentFindsAMoleculeChild(t *testing.T) {
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		{ID: "BL-1", Type: "task", Status: "open"},
		{ID: "MOL-1", Type: "molecule", Status: "open", ParentID: "BL-1"},
	}, nil)
	att, err := findBlockingAttachment(store, "BL-1", withStore(SlingDeps{}, store).attachmentScope())
	if err != nil {
		t.Fatalf("findBlockingAttachment: unexpected error %v", err)
	}
	if att == nil {
		t.Error("expected a blocking attachment")
	}
}

func TestDoSlingDryRun(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, seededStore("BL-1"))

	result, err := DoSling(SlingOpts{
		Target: a, BeadOrFormula: "BL-1", DryRun: true,
	}, deps, nil)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	if !result.DryRun {
		t.Error("expected DryRun=true")
	}
	if len(runner.calls) != 0 {
		t.Errorf("runner should not be called during dry-run, got %d calls", len(runner.calls))
	}
}

func TestDoSlingNudgeSignal(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, seededStore("BL-1"))

	result, err := DoSling(SlingOpts{
		Target: a, BeadOrFormula: "BL-1", Nudge: true,
	}, deps, nil)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	if result.NudgeAgent == nil {
		t.Error("expected NudgeAgent to be set")
	}
}

func TestDoSlingIdempotentHonorsNudge(t *testing.T) {
	// A warm pool slot may miss its wake, so re-slinging an already-routed bead
	// with --nudge must still surface a nudge signal even though the route is
	// idempotent (nothing to re-route). Without this the wake is silently lost.
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	// Seed a bead already routed to the target so the pre-flight check reports
	// idempotent. NoConvoy avoids the convoy-recovery branch, which would fall
	// through to a full (non-idempotent) finalize.
	routed := beads.Bead{
		ID:     "BL-1",
		Title:  "BL-1",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey: a.QualifiedName(),
		},
	}
	store := beads.NewMemStoreFrom(0, []beads.Bead{routed}, nil)
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, store)

	result, err := DoSling(SlingOpts{
		Target: a, BeadOrFormula: "BL-1", Nudge: true, NoConvoy: true,
	}, deps, store)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	if !result.Idempotent {
		t.Fatalf("expected idempotent route, got %+v", result)
	}
	if result.NudgeAgent == nil {
		t.Error("expected NudgeAgent to be set on an idempotent sling with Nudge")
	}
	if len(runner.calls) != 0 {
		t.Errorf("idempotent sling must not re-route, got %d runner calls", len(runner.calls))
	}
}

func TestDoSlingIdempotentDryRunSuppressesNudge(t *testing.T) {
	// Dry-run must never signal a nudge even with --nudge on an idempotent route.
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	routed := beads.Bead{
		ID:     "BL-1",
		Title:  "BL-1",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey: a.QualifiedName(),
		},
	}
	store := beads.NewMemStoreFrom(0, []beads.Bead{routed}, nil)
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, store)

	result, err := DoSling(SlingOpts{
		Target: a, BeadOrFormula: "BL-1", Nudge: true, NoConvoy: true, DryRun: true,
	}, deps, store)
	if err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	if result.NudgeAgent != nil {
		t.Error("dry-run idempotent sling must not set NudgeAgent")
	}
}

func TestDoSlingSuspendedAgentWarnsEvenOnFailure(t *testing.T) {
	// Matches gastown-sling tutorial: sling to suspended agent, runner fails,
	// but AgentSuspended should still be set so CLI prints the warning.
	runner := newFakeRunner()
	runner.on("bd update", fmt.Errorf("runner failed"))
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), Suspended: true}

	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, seededStore("BL-1"))
	result, err := DoSling(testOpts(a, "BL-1"), deps, nil)

	if err == nil {
		t.Fatal("expected runner error")
	}
	// Even on failure, the warning flags must be set so callers can display them.
	if !result.AgentSuspended {
		t.Error("expected AgentSuspended=true even when runner fails")
	}
}

// --- Tests matching tutorial scenarios (gastown-sling.txtar) ---

func TestDoSlingNonexistentTargetFails(_ *testing.T) {
	// Matches gastown-sling scenario 2: sling to nonexistent target.
	runner := newFakeRunner()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Agents:    []config.Agent{{Name: "mayor", MaxActiveSessions: intPtr(1)}},
	}
	nonexistent := config.Agent{Name: "nonexistent", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, seededStore("BL-1"))
	// Cross-rig and routing should still work even if agent doesn't exist in config.
	// The runner will fail, but the domain doesn't validate agent existence.
	result, err := DoSling(testOpts(nonexistent, "BL-1"), deps, nil)
	if err != nil {
		// Runner fails because bd can't find the agent, which is expected.
		_ = result
		return
	}
	// If no error, the bead was routed to the nonexistent agent -- also valid at domain level.
}

func TestDoSlingPoolEmptyWarnsOnFailure(t *testing.T) {
	// Matches gastown-sling scenario 4: sling to empty pool warns.
	runner := newFakeRunner()
	runner.on("bd update", fmt.Errorf("runner failed"))
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "empty-pool", MaxActiveSessions: intPtr(0)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, seededStore("BL-1"))

	result, err := DoSling(testOpts(a, "BL-1"), deps, nil)
	if err == nil {
		t.Fatal("expected runner error for max=0 pool")
	}
	if !result.PoolEmpty {
		t.Error("expected PoolEmpty=true even when runner fails")
	}
}

func TestDoSlingFormulaInstantiationError(t *testing.T) {
	// Matches gastown-sling scenario 5: formula not found.
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)

	_, err := DoSling(SlingOpts{
		Target: a, BeadOrFormula: "nonexistent-formula", IsFormula: true,
	}, deps, nil)
	if err == nil {
		t.Fatal("expected error for nonexistent formula")
	}
	if !strings.Contains(err.Error(), "nonexistent-formula") {
		t.Errorf("error = %q, want formula name in message", err.Error())
	}
}

func TestDoSlingBatchSkipsClosedChildren(t *testing.T) {
	// Matches gastown-convoy: convoy with mixed open/closed children.
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	store := deps.Store
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if _, err := store.Create(beads.Bead{Title: "open", Type: "task", ParentID: convoy.ID, Status: "open"}); err != nil {
		t.Fatal(err)
	}
	cb, _ := store.Create(beads.Bead{Title: "closed", Type: "task", ParentID: convoy.ID})
	if err := store.Close(cb.ID); err != nil {
		t.Fatal(err)
	}

	result, err := DoSlingBatch(SlingOpts{
		Target: a, BeadOrFormula: convoy.ID,
	}, deps, store)
	if err != nil {
		t.Fatalf("DoSlingBatch: %v", err)
	}
	if result.Routed != 1 {
		t.Errorf("Routed = %d, want 1 (only open child)", result.Routed)
	}
	if result.Skipped != 1 {
		t.Errorf("Skipped = %d, want 1 (closed child)", result.Skipped)
	}
}

// raceOnGetStore simulates the TOCTOU race from #5927 without real
// concurrency: it embeds a real store, and the first time raceID is read via
// Get it applies race to that bead first, then returns the changed bead. This
// stands in for a concurrent actor changing the bead between the batch
// dispatch loop's initial listing snapshot and this child's turn in the
// loop -- the same "flip status on a later read" style used by
// internal/dispatch/retry_test.go's stateful fake stores (e.g. failGetStore)
// to simulate races without goroutines.
type raceOnGetStore struct {
	beads.Store
	raceID string
	race   func(store beads.Store, id string) error
	raced  bool
}

func (s *raceOnGetStore) Get(id string) (beads.Bead, error) {
	if id == s.raceID && !s.raced {
		s.raced = true
		if err := s.race(s.Store, id); err != nil {
			return beads.Bead{}, err
		}
	}
	return s.Store.Get(id)
}

// TestDoSlingBatchRacesStatusChangeAgainstDispatch is the regression test for
// #5927: the batch dispatch loop lists open children once, then does real
// work (formula compilation, molecule checks, etc.) for each prior sibling
// before a given child's turn. If that child leaves the open status during
// the window, the fresh read in CheckBeadStateWithOptions sees it, and the
// child must be skipped with that status rather than dispatched or reported
// as a failure. The status skip also wins over idempotency for a child
// already routed to the target.
func TestDoSlingBatchRacesStatusChangeAgainstDispatch(t *testing.T) {
	closeBead := func(store beads.Store, id string) error { return store.Close(id) }
	setStatus := func(status, assignee string) func(beads.Store, string) error {
		return func(store beads.Store, id string) error {
			opts := beads.UpdateOpts{Status: &status}
			if assignee != "" {
				opts.Assignee = &assignee
			}
			return store.Update(id, opts)
		}
	}
	tests := []struct {
		name           string
		routed         bool
		defaultFormula string
		race           func(beads.Store, string) error
		wantStatus     string
	}{
		{name: "closed", race: closeBead, wantStatus: "closed"},
		{name: "tombstoned", race: setStatus("tombstone", ""), wantStatus: "tombstone"},
		{
			name:           "claimed by another actor under a default formula",
			defaultFormula: "code-review",
			race:           setStatus("in_progress", "alice"),
			wantStatus:     "in_progress",
		},
		{name: "closed after routing to the target", routed: true, race: closeBead, wantStatus: "closed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := newFakeRunner()
			cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
			a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
			if tt.defaultFormula != "" {
				a.DefaultSlingFormula = stringPtr(tt.defaultFormula)
			}
			deps := testDeps(cfg, runtime.NewFake(), runner.run)
			base := deps.Store

			convoy, err := base.Create(beads.Bead{Title: "convoy", Type: "convoy"})
			if err != nil {
				t.Fatal(err)
			}
			first, err := base.Create(beads.Bead{Title: "first", Type: "task", ParentID: convoy.ID, Status: "open"})
			if err != nil {
				t.Fatal(err)
			}
			racedBead := beads.Bead{Title: "raced", Type: "task", ParentID: convoy.ID, Status: "open"}
			if tt.routed {
				racedBead.Metadata = map[string]string{"gc.routed_to": "mayor"}
			}
			raced, err := base.Create(racedBead)
			if err != nil {
				t.Fatal(err)
			}

			querier := &raceOnGetStore{Store: base, raceID: raced.ID, race: tt.race}

			result, err := DoSlingBatch(SlingOpts{
				Target: a, BeadOrFormula: convoy.ID,
			}, deps, querier)
			if err != nil {
				t.Fatalf("DoSlingBatch: %v", err)
			}

			if result.Routed != 1 {
				t.Errorf("Routed = %d, want 1 (only %s, the non-raced child)", result.Routed, first.ID)
			}
			if result.Failed != 0 {
				t.Errorf("Failed = %d, want 0 -- a raced status change is a skip, not a failure", result.Failed)
			}
			if result.NotOpenCt != 1 || result.IdempotentCt != 0 || result.Skipped != 1 {
				t.Errorf("NotOpenCt = %d, IdempotentCt = %d, Skipped = %d, want 1, 0, 1 (raced child skipped as no longer open)",
					result.NotOpenCt, result.IdempotentCt, result.Skipped)
			}

			for _, cmd := range runner.calls {
				if strings.Contains(cmd, raced.ID) {
					t.Fatalf("dispatched raced child %s after it left the open status mid-loop: calls=%v", raced.ID, runner.calls)
				}
			}
			got, err := base.Get(raced.ID)
			if err != nil {
				t.Fatalf("store.Get(%s): %v", raced.ID, err)
			}
			if mol := got.Metadata["molecule_id"]; mol != "" {
				t.Errorf("raced child %s got molecule_id %q after it left the open status mid-loop", raced.ID, mol)
			}

			var sawRacedChild bool
			for _, c := range result.Children {
				if c.BeadID != raced.ID {
					continue
				}
				sawRacedChild = true
				if !c.Skipped || c.Routed || c.Failed || c.Status != tt.wantStatus {
					t.Errorf("raced child result = %+v, want Skipped=true, Routed=false, Failed=false, Status=%q", c, tt.wantStatus)
				}
			}
			if !sawRacedChild {
				t.Fatalf("raced child %s missing from batch result children: %+v", raced.ID, result.Children)
			}
		})
	}
}

// TestBatchSkipsSkip pins DoSlingBatch's per-child skip rule: a child whose
// fresh status is no longer open is skipped with that status, ahead of the
// idempotency test, and a child the check could not read (empty Status) is
// skipped only when idempotent.
func TestBatchSkipsSkip(t *testing.T) {
	tests := []struct {
		name       string
		check      BeadCheckResult
		wantSkip   bool
		wantStatus string
		want       batchSkips
	}{
		{name: "open", check: BeadCheckResult{Status: "open"}},
		{name: "open and idempotent", check: BeadCheckResult{Status: "open", Idempotent: true}, wantSkip: true, want: batchSkips{idempotent: 1}},
		{name: "in progress", check: BeadCheckResult{Status: "in_progress"}, wantSkip: true, wantStatus: "in_progress", want: batchSkips{notOpen: 1}},
		{name: "closed and idempotent", check: BeadCheckResult{Status: "closed", Idempotent: true}, wantSkip: true, wantStatus: "closed", want: batchSkips{notOpen: 1}},
		{name: "unread", check: BeadCheckResult{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var skips batchSkips
			child := SlingChildResult{BeadID: "BL-1"}

			if got := skips.skip(tt.check, &child); got != tt.wantSkip {
				t.Fatalf("skip(%+v) = %v, want %v", tt.check, got, tt.wantSkip)
			}
			if child.Skipped != tt.wantSkip || child.Status != tt.wantStatus {
				t.Errorf("child = %+v, want Skipped=%v, Status=%q", child, tt.wantSkip, tt.wantStatus)
			}
			if skips != tt.want {
				t.Errorf("counts = %+v, want %+v", skips, tt.want)
			}
		})
	}
}

func TestDoSlingBatchEmptyConvoyErrors(t *testing.T) {
	// Convoy with no open children should error.
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	store := deps.Store
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	cb, _ := store.Create(beads.Bead{Title: "closed", Type: "task", ParentID: convoy.ID})
	if err := store.Close(cb.ID); err != nil {
		t.Fatal(err)
	}

	_, err := DoSlingBatch(SlingOpts{
		Target: a, BeadOrFormula: convoy.ID,
	}, deps, store)
	if err == nil {
		t.Fatal("expected error for convoy with no open children")
	}
}

func TestDoSlingForceSkipsCrossRig(t *testing.T) {
	// --force should allow cross-rig routing.
	runner := newFakeRunner()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "myrig", Path: "/myrig", Prefix: "BL"},
			{Name: "other", Path: "/other", Prefix: "OT"},
		},
	}
	a := config.Agent{Name: "worker", Dir: "other", MaxActiveSessions: intPtr(1)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)

	_, err := DoSling(SlingOpts{
		Target: a, BeadOrFormula: "BL-42", Force: true,
	}, deps, nil)
	if err != nil {
		t.Fatalf("DoSling with --force should not error on cross-rig: %v", err)
	}
}

// reassignTestSetup builds a sling deps + store + a bead with the given
// assignee, configured for an in-rig agent so cross-rig guard does not
// fire and the reassign path can be exercised in isolation.
func reassignTestSetup(t *testing.T, assignee string) (SlingOpts, SlingDeps, beads.Store, beads.Bead) {
	t.Helper()
	runner := newFakeRunner()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "myrig", Path: "/myrig", Prefix: "gc"},
		},
	}
	a := config.Agent{Name: "polecat", Dir: "myrig", MaxActiveSessions: intPtr(2)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	bead, err := deps.Store.Create(beads.Bead{Title: "task", Type: "task", Assignee: assignee})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	opts := SlingOpts{Target: a, BeadOrFormula: bead.ID, NoFormula: true}
	return opts, deps, deps.Store, bead
}

// TestDoSling_Reassign_ClearsHumanAssignee: --reassign clears an existing
// human assignee on the bead before routing. Without this flag the bead
// stays assigned to the human and `gc hook` filters it out from pool
// claims, leaving the bead routed-but-unclaimable. See #1007.
func TestDoSling_Reassign_ClearsHumanAssignee(t *testing.T) {
	opts, deps, store, bead := reassignTestSetup(t, "stephanie")
	opts.Reassign = true
	if _, err := DoSling(opts, deps, nil); err != nil {
		t.Fatalf("DoSling with --reassign: %v", err)
	}
	got, _ := store.Get(bead.ID)
	if got.Assignee != "" {
		t.Fatalf("Assignee = %q, want empty after --reassign", got.Assignee)
	}
}

// TestDoSling_Reassign_PreservesAssigneeWithoutFlag: without --reassign
// the existing human assignee is preserved (current warn-only behavior).
// Locks in backward compatibility for the existing two-step flow.
func TestDoSling_Reassign_PreservesAssigneeWithoutFlag(t *testing.T) {
	opts, deps, store, bead := reassignTestSetup(t, "stephanie")
	if _, err := DoSling(opts, deps, nil); err != nil {
		t.Fatalf("DoSling: %v", err)
	}
	got, _ := store.Get(bead.ID)
	if got.Assignee != "stephanie" {
		t.Fatalf("Assignee = %q, want %q (preserved without --reassign)", got.Assignee, "stephanie")
	}
}

// TestDoSling_Reassign_NoOpWhenAlreadyEmpty: --reassign on a bead with no
// existing assignee is a no-op (no spurious store write, no error).
func TestDoSling_Reassign_NoOpWhenAlreadyEmpty(t *testing.T) {
	opts, deps, store, bead := reassignTestSetup(t, "")
	opts.Reassign = true
	if _, err := DoSling(opts, deps, nil); err != nil {
		t.Fatalf("DoSling with --reassign on unassigned bead: %v", err)
	}
	got, _ := store.Get(bead.ID)
	if got.Assignee != "" {
		t.Fatalf("Assignee = %q, want empty", got.Assignee)
	}
}

// TestDoSling_Reassign_DryRunSkipsClear: --reassign is suppressed under
// --dry-run so previewing the operation does not mutate state.
func TestDoSling_Reassign_DryRunSkipsClear(t *testing.T) {
	opts, deps, store, bead := reassignTestSetup(t, "stephanie")
	opts.Reassign = true
	opts.DryRun = true
	if _, err := DoSling(opts, deps, nil); err != nil {
		t.Fatalf("DoSling --dry-run --reassign: %v", err)
	}
	got, _ := store.Get(bead.ID)
	if got.Assignee != "stephanie" {
		t.Fatalf("Assignee = %q, want %q (dry-run must not mutate)", got.Assignee, "stephanie")
	}
}

// TestReopenForReassign_RigStore: reopenForReassign clears the assignee on
// a rig-prefixed bead whose record lives in a source-workflow (rig) store
// rather than the city primary store. Direct unit test of the multi-store
// fallback added for gastownhall/gascity#3408.
func TestReopenForReassign_RigStore(t *testing.T) {
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	bead, err := rigStore.Create(beads.Bead{Title: "task", Type: "task", Assignee: "human"})
	if err != nil {
		t.Fatalf("rig Create: %v", err)
	}
	deps := withStore(SlingDeps{
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			return []SourceWorkflowStore{{Store: rigStore, StoreRef: "rig:myrig"}}, nil
		},
	}, cityStore)
	if err := reopenForReassign(bead.ID, deps); err != nil {
		t.Fatalf("reopenForReassign: %v", err)
	}
	got, err := rigStore.Get(bead.ID)
	if err != nil {
		t.Fatalf("rig Get: %v", err)
	}
	if got.Assignee != "" {
		t.Fatalf("Assignee = %q, want empty after clear in rig store", got.Assignee)
	}
}

// TestReopenForReassign_PrimaryStoreReadError: a non-ErrNotFound failure from
// the city primary store must abort the clear with a contextual error rather
// than falling through to the source-workflow sweep. A real read failure under
// --force --reassign would otherwise be treated like a miss, so routing could
// proceed with the human assignee uncleared (or a same-ID bead cleared in a
// different store). Regression for the gastownhall/gascity#3408 review.
func TestReopenForReassign_PrimaryStoreReadError(t *testing.T) {
	rigStore := beads.NewMemStore()
	bead, err := rigStore.Create(beads.Bead{Title: "task", Type: "task", Assignee: "human"})
	if err != nil {
		t.Fatalf("rig Create: %v", err)
	}
	sourceSwept := false
	deps := withStore(SlingDeps{
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			sourceSwept = true
			return []SourceWorkflowStore{{Store: rigStore, StoreRef: "rig:myrig"}}, nil
		},
	}, &getErrStore{Store: beads.NewMemStore(), err: fmt.Errorf("backend unavailable")})
	err = reopenForReassign(bead.ID, deps)
	if err == nil {
		t.Fatal("reopenForReassign error = nil, want primary read failure")
	}
	if !strings.Contains(err.Error(), "backend unavailable") {
		t.Fatalf("error = %q, want wrapped primary read failure", err)
	}
	if strings.Contains(err.Error(), "not found") {
		t.Fatalf("error = %q, want store failure, not a not-found miss", err)
	}
	if sourceSwept {
		t.Fatal("source-workflow stores swept after a primary read failure; want abort before fallback")
	}
	got, err := rigStore.Get(bead.ID)
	if err != nil {
		t.Fatalf("rig Get: %v", err)
	}
	if got.Assignee != "human" {
		t.Fatalf("Assignee = %q, want unchanged (clear must not run after a primary read failure)", got.Assignee)
	}
}

// TestReopenForReassign_SourceStoreReadError: a non-ErrNotFound failure while
// reading a source-workflow store during the rig-store sweep aborts the clear
// with a store-ref-qualified error instead of silently skipping the store,
// which would leave the bead human-assigned and pool-invisible (the #3408
// symptom) under partial store failure.
func TestReopenForReassign_SourceStoreReadError(t *testing.T) {
	deps := withStore(SlingDeps{
		// bead is absent here, so the sweep runs
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			return []SourceWorkflowStore{
				{Store: &getErrStore{Store: beads.NewMemStore(), err: fmt.Errorf("rig store unreadable")}, StoreRef: "rig:myrig"},
			}, nil
		},
	}, beads.NewMemStore())
	err := reopenForReassign("gc-123", deps)
	if err == nil {
		t.Fatal("reopenForReassign error = nil, want source-store read failure")
	}
	if !strings.Contains(err.Error(), "rig store unreadable") {
		t.Fatalf("error = %q, want wrapped source-store read failure", err)
	}
	if !strings.Contains(err.Error(), "rig:myrig") {
		t.Fatalf("error = %q, want store-ref context to localize the failing store", err)
	}
}

// TestReopenForReassign_SourceStoreListError: a failure from the
// SourceWorkflowStores lister itself — the callback returning an error before
// any store can be scanned, distinct from a per-store Get failure — aborts the
// clear with a bead-qualified error instead of silently no-op'ing. This is the
// fail-loud guard for the #3408 --reassign contract: if the source-workflow
// stores cannot even be listed after a primary-store miss, routing must not
// proceed as though the bead were absent everywhere and leave it human-assigned.
func TestReopenForReassign_SourceStoreListError(t *testing.T) {
	deps := withStore(SlingDeps{
		// bead is absent here (ErrNotFound), so the sweep runs
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			return nil, fmt.Errorf("stores unavailable")
		},
	}, beads.NewMemStore())
	err := reopenForReassign("gc-456", deps)
	if err == nil {
		t.Fatal("reopenForReassign error = nil, want source-workflow store listing failure")
	}
	if !strings.Contains(err.Error(), "listing source-workflow stores") {
		t.Fatalf("error = %q, want wrapped source-workflow store listing failure", err)
	}
	if !strings.Contains(err.Error(), "stores unavailable") {
		t.Fatalf("error = %q, want underlying lister error preserved", err)
	}
	if !strings.Contains(err.Error(), "gc-456") {
		t.Fatalf("error = %q, want bead ID context to localize the failed clear", err)
	}
}

// TestReopenForReassign_NilPrimaryStore: with no city primary store, the clear
// still sweeps the source-workflow stores and clears the assignee where the
// bead lives, matching the multi-store behavior of sourceWorkflowRootByID. A
// nil deps.Store must not skip available rig stores.
func TestReopenForReassign_NilPrimaryStore(t *testing.T) {
	rigStore := beads.NewMemStore()
	bead, err := rigStore.Create(beads.Bead{Title: "task", Type: "task", Assignee: "human"})
	if err != nil {
		t.Fatalf("rig Create: %v", err)
	}
	deps := withStore(SlingDeps{
		SourceWorkflowStores: func() ([]SourceWorkflowStore, error) {
			return []SourceWorkflowStore{{Store: rigStore, StoreRef: "rig:myrig"}}, nil
		},
	}, nil)
	if err := reopenForReassign(bead.ID, deps); err != nil {
		t.Fatalf("reopenForReassign: %v", err)
	}
	got, err := rigStore.Get(bead.ID)
	if err != nil {
		t.Fatalf("rig Get: %v", err)
	}
	if got.Assignee != "" {
		t.Fatalf("Assignee = %q, want empty after clearing via the source-workflow sweep with a nil primary store", got.Assignee)
	}
}

// TestDoSling_Reassign_ClearsHumanAssignee_RigStore: --reassign clears a human
// assignee on a rig-prefixed bead whose record lives in the rig store, not the
// city primary store. Regression for gastownhall/gascity#3408 — the clear
// previously no-op'd because reopenForReassign only consulted deps.Store, so
// the bead stayed routed+human-assigned and invisible to the pool scaler.
func TestDoSling_Reassign_ClearsHumanAssignee_RigStore(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "myrig", Path: "/myrig", Prefix: "gc"},
		},
	}
	a := config.Agent{Name: "polecat", Dir: "myrig", MaxActiveSessions: intPtr(2)}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	rigStore := beads.NewMemStore()
	bead, err := rigStore.Create(beads.Bead{Title: "task", Type: "task", Assignee: "human"})
	if err != nil {
		t.Fatalf("rig Create: %v", err)
	}
	deps.SourceWorkflowStores = func() ([]SourceWorkflowStore, error) {
		return []SourceWorkflowStore{{Store: rigStore, StoreRef: "rig:myrig"}}, nil
	}
	// Force routing: the bead lives only in the rig store, so the city-store
	// existence validation must be bypassed to reach the reassign clear.
	opts := SlingOpts{
		Target:        a,
		BeadOrFormula: bead.ID,
		NoFormula:     true,
		NoConvoy:      true,
		Reassign:      true,
		Force:         true,
	}
	if _, err := DoSling(opts, deps, nil); err != nil {
		t.Fatalf("DoSling --reassign on rig-store bead: %v", err)
	}
	got, err := rigStore.Get(bead.ID)
	if err != nil {
		t.Fatalf("rig Get: %v", err)
	}
	if got.Assignee != "" {
		t.Fatalf("Assignee = %q, want empty after --reassign", got.Assignee)
	}
}

// TestSlingFormulaSearchPaths_RigNameKey: agent.Dir = rig name should
// resolve to the rig-specific FormulaLayers entry. This is the legacy
// shape and was already working pre-#1801.
func TestSlingFormulaSearchPaths_RigNameKey(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "gascity", Path: "/home/ds/gascity"},
		},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"gascity": {"/rig/formulas", "/pack/formulas"},
			},
		},
	}
	a := config.Agent{Name: "polecat", Dir: "gascity"}
	deps := SlingDeps{Cfg: cfg}

	got := SlingFormulaSearchPaths(deps, a)
	want := []string{"/rig/formulas", "/pack/formulas"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("SlingFormulaSearchPaths(rig-name agent) = %v, want %v", got, want)
	}
}

// TestSlingFormulaSearchPaths_RigPathKey: agent.Dir = filesystem path
// should ALSO resolve to the rig-specific FormulaLayers entry by mapping
// the path to the rig name. Prior to #1801 this fell through to
// fl.City silently, which made every pack-imported formula appear
// "not found in search paths" when sling tried to instantiate it.
func TestSlingFormulaSearchPaths_RigPathKey(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "gascity", Path: "/home/ds/gascity"},
		},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"gascity": {"/rig/formulas", "/pack/formulas"},
			},
		},
	}
	a := config.Agent{Name: "polecat", Dir: "/home/ds/gascity"}
	deps := SlingDeps{Cfg: cfg}

	got := SlingFormulaSearchPaths(deps, a)
	want := []string{"/rig/formulas", "/pack/formulas"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("SlingFormulaSearchPaths(rig-path agent) = %v, want %v (regression of #1801)", got, want)
	}
}

// TestSlingFormulaSearchPaths_CityScoped: agent with empty Dir should
// fall back to fl.City layers. Verifies the city-scoped path remains
// untouched by the #1801 fix.
func TestSlingFormulaSearchPaths_CityScoped(t *testing.T) {
	cfg := &config.City{
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"gascity": {"/rig/formulas"},
			},
		},
	}
	a := config.Agent{Name: "mayor", Dir: ""}
	deps := SlingDeps{Cfg: cfg}

	got := SlingFormulaSearchPaths(deps, a)
	want := []string{"/city/formulas"}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("SlingFormulaSearchPaths(city-scoped) = %v, want %v", got, want)
	}
}

// TestSlingFormulaSearchPaths_RigPathKey_TrailingSlash: agent.Dir with a
// trailing slash should match the rig path after normalization. Strict
// string equality (which the first version of this fix used) re-introduces
// the #1801 fall-through whenever the operator writes `dir =
// "/home/ds/gascity/"` in agent.toml.
func TestSlingFormulaSearchPaths_RigPathKey_TrailingSlash(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "gascity", Path: "/home/ds/gascity"},
		},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"gascity": {"/rig/formulas"},
			},
		},
	}
	a := config.Agent{Name: "polecat", Dir: "/home/ds/gascity/"}
	deps := SlingDeps{Cfg: cfg}

	got := SlingFormulaSearchPaths(deps, a)
	want := []string{"/rig/formulas"}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("SlingFormulaSearchPaths(trailing-slash dir) = %v, want %v", got, want)
	}
}

// TestSlingFormulaSearchPaths_UnknownDir: agent.Dir matching neither a
// rig name nor a rig path should fall back to fl.City (the existing
// SearchPaths fallback when the rig key is absent).
func TestSlingFormulaSearchPaths_UnknownDir(t *testing.T) {
	cfg := &config.City{
		Rigs: []config.Rig{
			{Name: "gascity", Path: "/home/ds/gascity"},
		},
		FormulaLayers: config.FormulaLayers{
			City: []string{"/city/formulas"},
			Rigs: map[string][]string{
				"gascity": {"/rig/formulas"},
			},
		},
	}
	a := config.Agent{Name: "mystery", Dir: "/some/other/place"}
	deps := SlingDeps{Cfg: cfg}

	got := SlingFormulaSearchPaths(deps, a)
	want := []string{"/city/formulas"}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("SlingFormulaSearchPaths(unknown dir) = %v, want %v", got, want)
	}
}

// fixedBranchResolver returns a constant branch regardless of dir.
type fixedBranchResolver struct{ branch string }

func (r fixedBranchResolver) DefaultBranch(string) string { return r.branch }

func (r fixedBranchResolver) BaseRefMissing(string, string) bool { return false }

func TestSlingFormulaTargetBranch_PrefersBeadMetadata(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "scamper", Path: "/scamper", Prefix: "SC", DefaultBranch: "master"},
		},
	}
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{Metadata: map[string]string{"target": "release/v2"}})
	if err != nil {
		t.Fatalf("seeding bead: %v", err)
	}
	deps := withStore(SlingDeps{
		Cfg:      cfg,
		Branches: fixedBranchResolver{branch: "main"},
	}, store)
	a := config.Agent{Name: "polecat", Dir: "scamper"}

	got := SlingFormulaTargetBranch(bead.ID, deps, a)
	if got != "release/v2" {
		t.Errorf("SlingFormulaTargetBranch = %q, want %q (bead metadata wins)", got, "release/v2")
	}
}

func TestSlingFormulaTargetBranch_UsesRigDefaultBranchByBead(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "scamper", Path: "/scamper", Prefix: "SC", DefaultBranch: "master"},
		},
	}
	deps := withStore(SlingDeps{
		Cfg:      cfg,
		Branches: fixedBranchResolver{branch: "main"},
	}, beads.NewMemStore())
	a := config.Agent{Name: "polecat"} // no Dir — bead-prefix lookup must win

	got := SlingFormulaTargetBranch("SC-1", deps, a)
	if got != "master" {
		t.Errorf("SlingFormulaTargetBranch = %q, want %q (rig stored default by bead prefix)", got, "master")
	}
}

func TestSlingFormulaTargetBranch_UsesRigDefaultBranchByHyphenatedBeadPrefix(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "agent-diagnostics", Path: "/agent-diagnostics", Prefix: "agent-diagnostics", DefaultBranch: "master"},
		},
	}
	deps := withStore(SlingDeps{
		Cfg:      cfg,
		Branches: fixedBranchResolver{branch: "main"},
	}, beads.NewMemStore())
	a := config.Agent{Name: "polecat"} // no Dir - bead-prefix lookup must handle hyphenated prefixes

	got := SlingFormulaTargetBranch("agent-diagnostics-hnn", deps, a)
	if got != "master" {
		t.Errorf("SlingFormulaTargetBranch = %q, want %q (hyphenated rig prefix stored default)", got, "master")
	}
}

func TestSlingFormulaTargetBranch_UsesRigDefaultBranchByAgent(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "scamper", Path: "/scamper", Prefix: "SC", DefaultBranch: "master"},
		},
	}
	deps := withStore(SlingDeps{
		Cfg:      cfg,
		Branches: fixedBranchResolver{branch: "main"},
	}, beads.NewMemStore())
	a := config.Agent{Name: "refinery", Dir: "scamper"}

	// No bead ID — agent.Dir lookup must find the rig.
	got := SlingFormulaTargetBranch("", deps, a)
	if got != "master" {
		t.Errorf("SlingFormulaTargetBranch = %q, want %q (rig stored default by agent.Dir)", got, "master")
	}
}

func TestSlingFormulaTargetBranch_UsesRigDefaultBranchByAgentPath(t *testing.T) {
	rigPath := t.TempDir()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "scamper", Path: rigPath, Prefix: "SC", DefaultBranch: "master"},
		},
	}
	deps := withStore(SlingDeps{
		Cfg:      cfg,
		Branches: fixedBranchResolver{branch: "main"},
	}, beads.NewMemStore())
	a := config.Agent{Name: "refinery", Dir: rigPath}

	got := SlingFormulaTargetBranch("", deps, a)
	if got != "master" {
		t.Errorf("SlingFormulaTargetBranch = %q, want %q (rig stored default by agent path)", got, "master")
	}
}

func TestSlingFormulaTargetBranch_FallsBackToProbeWhenUnset(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "scamper", Path: "/scamper", Prefix: "SC"}, // no DefaultBranch
		},
	}
	deps := withStore(SlingDeps{
		Cfg:      cfg,
		Branches: fixedBranchResolver{branch: "trunk"},
	}, beads.NewMemStore())
	a := config.Agent{Name: "refinery", Dir: "scamper"}

	got := SlingFormulaTargetBranch("SC-1", deps, a)
	if got != "trunk" {
		t.Errorf("SlingFormulaTargetBranch = %q, want %q (fallback to live probe)", got, "trunk")
	}
}

// TestBuildSlingFormulaVarsInjectsBaseBranchFromRigDefault covers a repo
// whose mainline differs from origin/HEAD: the live probe points at a
// mirror-only "main" while city.toml records default_branch = "develop".
// The recorded branch must reach the formula as base_branch.
//
// The tiers themselves are covered by the SlingFormulaTargetBranch tests
// above; what this locks is the wiring in buildSlingFormulaVars. If the
// injection stops firing, base_branch falls through to the formula's own
// "main" default and every polecat worktree is cut from the wrong branch
// silently, because a missing var is indistinguishable from an authored
// default at render time.
func TestBuildSlingFormulaVarsInjectsBaseBranchFromRigDefault(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "scamper", Path: "/scamper", Prefix: "SC", DefaultBranch: "develop"},
		},
	}
	deps := withStore(SlingDeps{
		Cfg:      cfg,
		Branches: fixedBranchResolver{branch: "main"},
	}, beads.NewMemStore())
	a := config.Agent{Name: "polecat", Dir: "scamper"}

	vars := BuildSlingFormulaVars("mol-polecat-work", "SC-1", nil, a, deps)

	if got := vars["base_branch"]; got != "develop" {
		t.Fatalf("base_branch var = %q, want %q (rig default_branch beats the origin/HEAD probe)", got, "develop")
	}
}

// TestBuildSlingFormulaVarsBaseBranchPrefersBeadTarget locks tier 1 at the
// wiring layer: an explicit metadata.target on the work bead overrides the
// rig's recorded default_branch. This is the per-bead escape hatch callers
// use to retarget a single piece of work (a release branch, an integration
// branch) without editing city.toml.
func TestBuildSlingFormulaVarsBaseBranchPrefersBeadTarget(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Rigs: []config.Rig{
			{Name: "scamper", Path: "/scamper", Prefix: "SC", DefaultBranch: "develop"},
		},
	}
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{Metadata: map[string]string{"target": "release/v2"}})
	if err != nil {
		t.Fatalf("seeding bead: %v", err)
	}
	deps := withStore(SlingDeps{
		Cfg:      cfg,
		Branches: fixedBranchResolver{branch: "main"},
	}, store)
	a := config.Agent{Name: "polecat", Dir: "scamper"}

	vars := BuildSlingFormulaVars("mol-polecat-work", bead.ID, nil, a, deps)

	if got := vars["base_branch"]; got != "release/v2" {
		t.Fatalf("base_branch var = %q, want %q (bead metadata.target wins)", got, "release/v2")
	}
}

// TestCheckBeadStateRoutedPoolWorkClaimedByPoolSessionIsIdempotent guards the
// double-mint the pool work_query used to produce. A bead routed to a
// multi-session pool keeps gc.routed_to after it is wrapped, so the pool query
//
//	bd ready --unassigned --metadata-field gc.routed_to=<pool> --exclude-type=epic
//
// can surface the ORIGINAL alongside its own wrapper's do-work step: one unit of
// work, two dispatchable rows, two sessions. Once a pool session has claimed the
// bead its assignee is a pool session identity ("<pool>-<session bead id>"), not
// the bare pool target — so the bare-equality check treated an already-claimed
// bead as un-slung and minted a second attempt. For a multi-session agent, a
// pool-session assignee must read as idempotent.
func TestCheckBeadStateRoutedPoolWorkClaimedByPoolSessionIsIdempotent(t *testing.T) {
	store := beads.NewMemStore()
	convoy, err := store.Create(beads.Bead{Title: "auto convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create(convoy): %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:    "pool work",
		Type:     "task",
		Status:   "open",
		Assignee: "smiths-sess1",
		Metadata: map[string]string{"gc.routed_to": "smiths"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	if err := store.DepAdd(convoy.ID, bead.ID, "tracks"); err != nil {
		t.Fatalf("store.DepAdd(tracks): %v", err)
	}
	a := config.Agent{
		Name:              "smiths",
		MinActiveSessions: intPtr(1),
		MaxActiveSessions: intPtr(4),
	}

	result := CheckBeadState(store, bead.ID, a, withStore(SlingDeps{}, store))

	if !result.Idempotent {
		t.Fatalf("expected Idempotent=true when pool work is already claimed by a pool session, got %+v", result)
	}
}

// TestCheckBeadStateRoutedSingletonForeignAssigneeStillWarns is the
// anti-inversion control for the case above: the pool-session-prefix reading is
// scoped to multi-session agents, so a SINGLETON agent is untouched by it and a
// prefix-shaped assignee on its routed bead must still warn.
//
// max_active_sessions=1 is what makes the agent a singleton here
// (UsesCanonicalSingletonPoolIdentity), and it is load-bearing for this control:
// an agent with no session limits at all reports IsMultiSessionAgent()==true,
// which is the branch the case above covers.
func TestCheckBeadStateRoutedSingletonForeignAssigneeStillWarns(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:    "routed work",
		Type:     "task",
		Status:   "open",
		Assignee: "mayor-sess1",
		Metadata: map[string]string{"gc.routed_to": "mayor"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	a := config.Agent{
		Name:              "mayor",
		MaxActiveSessions: intPtr(1),
	}

	result := CheckBeadState(store, bead.ID, a, withStore(SlingDeps{}, store))

	if result.Idempotent {
		t.Fatalf("expected Idempotent=false for a singleton agent with a foreign assignee, got %+v", result)
	}
	if len(result.Warnings) == 0 {
		t.Fatalf("expected a warning naming the conflicting assignee, got none")
	}
}

// TestCheckBeadStateRoutedPoolForeignAssigneeStillWarns is the second
// anti-inversion control: prefix matching must be anchored to this pool's
// target, not to any pool-shaped assignee. Work claimed by a DIFFERENT pool is
// still a conflict and must still warn.
func TestCheckBeadStateRoutedPoolForeignAssigneeStillWarns(t *testing.T) {
	store := beads.NewMemStore()
	bead, err := store.Create(beads.Bead{
		Title:    "pool work",
		Type:     "task",
		Status:   "open",
		Assignee: "novices-sess1",
		Metadata: map[string]string{"gc.routed_to": "smiths"},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	a := config.Agent{
		Name:              "smiths",
		MinActiveSessions: intPtr(1),
		MaxActiveSessions: intPtr(4),
	}

	result := CheckBeadState(store, bead.ID, a, withStore(SlingDeps{}, store))

	if result.Idempotent {
		t.Fatalf("expected Idempotent=false when another pool holds the bead, got %+v", result)
	}
	if len(result.Warnings) == 0 {
		t.Fatalf("expected a warning naming the conflicting assignee, got none")
	}
}

// TestCheckBeadStateRoutedPoolSiblingPrefixIsCurrentlyOverMatched pins a known
// gap in the target+"-" anchor rather than asserting the invariant the
// neighboring control claims. TestCheckBeadStateRoutedPoolForeignAssigneeStillWarns
// pairs "novices-sess1" against target "smiths" — two strings sharing no prefix —
// so it passes even with the anchor removed entirely and cannot detect an
// over-match. This case uses the real boundary: a sibling pool whose qualified
// name begins with this pool's qualified name plus "-".
//
// Current behavior is that the sibling's claim reads as this pool's own and the
// conflict warning is suppressed. That is a lost warning, not a double-mint —
// the over-match lands on the idempotent branch, which dispatches nothing. This
// test asserts that behavior so the gap is visible and any future tightening of
// the ownership predicate has to update it deliberately.
func TestCheckBeadStateRoutedPoolSiblingPrefixIsCurrentlyOverMatched(t *testing.T) {
	store := beads.NewMemStore()
	a := config.Agent{
		Name:              "smiths",
		Dir:               "myrig",
		MinActiveSessions: intPtr(1),
		MaxActiveSessions: intPtr(4),
	}
	target := agentutil.RoutedToIdentity(&a) // "myrig/smiths"

	convoy, err := store.Create(beads.Bead{Title: "auto convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create(convoy): %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:    "pool work",
		Type:     "task",
		Status:   "open",
		Assignee: target + "-ops-1", // sibling pool "myrig/smiths-ops", slot 1
		Metadata: map[string]string{"gc.routed_to": target},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	if err := store.DepAdd(convoy.ID, bead.ID, "tracks"); err != nil {
		t.Fatalf("store.DepAdd(tracks): %v", err)
	}

	result := CheckBeadState(store, bead.ID, a, withStore(SlingDeps{}, store))

	if !result.Idempotent {
		t.Fatalf("known over-match: expected Idempotent=true for a sibling-pool claim under the current anchor, got %+v", result)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("known over-match: expected the conflict warning to be suppressed, got %v", result.Warnings)
	}
}

// TestCheckBeadStateRoutedRigQualifiedPoolSessionIsNotMatched pins the
// complement of the anchor's reach. RoutedToIdentity returns the
// UNSANITIZED qualified name ("myrig/smiths"), but a pool session's
// runtime identity is sanitized — SanitizeQualifiedNameForSession
// encodes "/" as "--" — so the real assignee is "myrig--smiths-2" and
// target+"-" never matches it. The target+"-" anchor therefore only
// fires for Dir-less pools. This is a lost fix, not a regression: the
// pre-fix behavior for this shape is unchanged. Asserted so the gap is
// visible. Current claims are recorded under the session bead ID, which
// assigneeIsOwnPoolSession resolves to the pool for rig-qualified pools too
// (TestCheckBeadStateRoutedPoolClaimedBySessionBeadIDIsIdempotent); only this
// legacy sanitized session_name spelling stays unmatched.
func TestCheckBeadStateRoutedRigQualifiedPoolSessionIsNotMatched(t *testing.T) {
	store := beads.NewMemStore()
	a := config.Agent{
		Name:              "smiths",
		Dir:               "myrig",
		MinActiveSessions: intPtr(1),
		MaxActiveSessions: intPtr(4),
	}
	target := agentutil.RoutedToIdentity(&a) // "myrig/smiths"
	bead, err := store.Create(beads.Bead{
		Title:    "pool work",
		Type:     "task",
		Status:   "open",
		Assignee: agent.SanitizeQualifiedNameForSession(target + "-2"), // "myrig--smiths-2"
		Metadata: map[string]string{"gc.routed_to": target},
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}

	result := CheckBeadState(store, bead.ID, a, withStore(SlingDeps{}, store))

	if result.Idempotent {
		t.Fatalf("known gap: sanitized rig-qualified pool session is not matched by the target+\"-\" anchor; got %+v", result)
	}
	if len(result.Warnings) == 0 {
		t.Fatalf("expected the conflict warning for an unmatched pool-session claim, got none")
	}
}

// createPoolSessionBead creates a session bead as the reconciler stamps it for
// an unaliased pool worker (template = the pool's qualified name).
func createPoolSessionBead(t *testing.T, store beads.Store, template, status string) beads.Bead {
	t.Helper()
	sb, err := store.Create(beads.Bead{
		Title:    "pool session",
		Type:     "session",
		Status:   "open",
		Labels:   []string{"gc:session"},
		Metadata: map[string]string{"template": template, "pool_managed": "true"},
	})
	if err != nil {
		t.Fatalf("store.Create(session): %v", err)
	}
	if status == "closed" {
		if err := store.Close(sb.ID); err != nil {
			t.Fatalf("store.Close(session): %v", err)
		}
	}
	return sb
}

// Since #6324 an unaliased pool worker claims under its session bead ID, which
// carries no "<pool>-" prefix. A re-sling of a bead that such a worker already
// claimed must still read as idempotent (the #4785 double-mint), for Dir-less
// and rig-qualified pools alike; a claim by another pool's session, or by a
// closed session, must still warn.
func TestCheckBeadStateRoutedPoolClaimedBySessionBeadIDIsIdempotent(t *testing.T) {
	for _, tc := range []struct {
		name            string
		dir             string
		sessionTemplate func(target string) string
		sessionStatus   string
		wantIdempotent  bool
	}{
		{name: "own pool session", sessionTemplate: func(target string) string { return target }, sessionStatus: "open", wantIdempotent: true},
		{name: "own rig-qualified pool session", dir: "myrig", sessionTemplate: func(target string) string { return target }, sessionStatus: "open", wantIdempotent: true},
		{name: "other pool session", sessionTemplate: func(string) string { return "novices" }, sessionStatus: "open", wantIdempotent: false},
		{name: "closed own pool session", sessionTemplate: func(target string) string { return target }, sessionStatus: "closed", wantIdempotent: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			a := config.Agent{
				Name:              "smiths",
				Dir:               tc.dir,
				MinActiveSessions: intPtr(1),
				MaxActiveSessions: intPtr(4),
			}
			target := agentutil.RoutedToIdentity(&a)
			sb := createPoolSessionBead(t, store, tc.sessionTemplate(target), tc.sessionStatus)
			convoy, err := store.Create(beads.Bead{Title: "auto convoy", Type: "convoy", Status: "open"})
			if err != nil {
				t.Fatalf("store.Create(convoy): %v", err)
			}
			bead, err := store.Create(beads.Bead{
				Title:    "pool work",
				Type:     "task",
				Status:   "in_progress",
				Assignee: sb.ID,
				Metadata: map[string]string{"gc.routed_to": target},
			})
			if err != nil {
				t.Fatalf("store.Create(bead): %v", err)
			}
			if err := store.DepAdd(convoy.ID, bead.ID, "tracks"); err != nil {
				t.Fatalf("store.DepAdd(tracks): %v", err)
			}

			result := CheckBeadState(store, bead.ID, a, withStore(SlingDeps{}, store))

			if result.Idempotent != tc.wantIdempotent {
				t.Fatalf("Idempotent = %v, want %v (assignee %q, target %q); result %+v", result.Idempotent, tc.wantIdempotent, sb.ID, target, result)
			}
			if !tc.wantIdempotent && len(result.Warnings) == 0 {
				t.Fatalf("expected a warning naming the conflicting assignee, got none")
			}
		})
	}
}

// The undeliverable-hand-off warning shares the ownership predicate: a bead held
// by one of the target pool's own sessions under its session bead ID is not
// stranded, while one held by another pool's session is.
func TestUndeliverableHandoffWarningRecognizesPoolSessionBeadID(t *testing.T) {
	store := beads.NewMemStore()
	a := config.Agent{Name: "smiths", MinActiveSessions: intPtr(1), MaxActiveSessions: intPtr(4)}
	target := agentutil.RoutedToIdentity(&a)
	molErr := &MoleculeAttachedError{Label: "molecule", AttachmentID: "mol-1"}

	own := createPoolSessionBead(t, store, target, "open")
	held, err := store.Create(beads.Bead{Title: "held", Type: "task", Status: "in_progress", Assignee: own.ID})
	if err != nil {
		t.Fatal(err)
	}
	if msg, warn := undeliverableHandoffWarning(store, withStore(SlingDeps{}, store), held.ID, a, molErr); warn {
		t.Fatalf("own pool session claim reported undeliverable: %s", msg)
	}

	other := createPoolSessionBead(t, store, "novices", "open")
	foreign, err := store.Create(beads.Bead{Title: "foreign", Type: "task", Status: "in_progress", Assignee: other.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, warn := undeliverableHandoffWarning(store, withStore(SlingDeps{}, store), foreign.ID, a, molErr); !warn {
		t.Fatalf("another pool's session claim was not reported undeliverable")
	}
}

// assignedSingleSessionBead seeds an open bead inside a live convoy, assigned
// to "mayor" and carrying routedTo as gc.routed_to (unset when empty), so the
// only thing deciding idempotency is the route.
func assignedSingleSessionBead(t *testing.T, routedTo string) (*beads.MemStore, string) {
	t.Helper()
	store := beads.NewMemStore()
	convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy", Status: "open"})
	if err != nil {
		t.Fatalf("store.Create(convoy): %v", err)
	}
	metadata := map[string]string{}
	if routedTo != "" {
		metadata["gc.routed_to"] = routedTo
	}
	bead, err := store.Create(beads.Bead{
		Title:    "assigned work",
		Type:     "task",
		Status:   "open",
		ParentID: convoy.ID,
		Assignee: "mayor",
		Metadata: metadata,
	})
	if err != nil {
		t.Fatalf("store.Create(bead): %v", err)
	}
	return store, bead.ID
}

// TestCheckBeadStateSingleSessionAssignedButRoutedElsewhereIsNotIdempotent
// covers a bead handed to a single-session agent by assignee while
// gc.routed_to still names another target. Skipping it as idempotent leaves
// the route pointing at the old target, so the agent's routed work query never
// finds it; the sling must re-route.
func TestCheckBeadStateSingleSessionAssignedButRoutedElsewhereIsNotIdempotent(t *testing.T) {
	store, beadID := assignedSingleSessionBead(t, "reviewers")
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	result := CheckBeadState(store, beadID, a, withStore(SlingDeps{}, store))

	if result.Idempotent {
		t.Fatalf("expected Idempotent=false for a bead assigned to the target but routed elsewhere, got %+v", result)
	}
	want := fmt.Sprintf("bead %s was assigned to %q but routed to %q; re-routing", beadID, "mayor", "reviewers")
	found := false
	for _, w := range result.Warnings {
		if strings.Contains(w, want) {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected warning containing %q, got %v", want, result.Warnings)
	}
}

func TestCheckBeadStateSingleSessionAssignedAndRoutedIsIdempotent(t *testing.T) {
	store, beadID := assignedSingleSessionBead(t, "mayor")
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	result := CheckBeadState(store, beadID, a, withStore(SlingDeps{}, store))

	if !result.Idempotent {
		t.Fatalf("expected Idempotent=true for a bead assigned and routed to the target, got %+v", result)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("expected no warnings, got %v", result.Warnings)
	}
}

func TestCheckBeadStateSingleSessionAssignedUnroutedIsIdempotent(t *testing.T) {
	store, beadID := assignedSingleSessionBead(t, "")
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	result := CheckBeadState(store, beadID, a, withStore(SlingDeps{}, store))

	if !result.Idempotent {
		t.Fatalf("expected Idempotent=true for an unrouted bead assigned to the target, got %+v", result)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("expected no warnings, got %v", result.Warnings)
	}
}

// TestDoSlingReroutesClaimedBeadWithoutAttachingFormula covers the re-route of
// a bead the target already claims while gc.routed_to names another target,
// on a formula-backed target. The sling must re-stamp the route but must not
// attach the default formula onto the claimed work: that is the claim guard the
// idempotent path applies (SkippedForClaim), and the re-route must keep it.
func TestDoSlingReroutesClaimedBeadWithoutAttachingFormula(t *testing.T) {
	runner := newFakeRunner()
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), DefaultSlingFormula: stringPtr("code-review")}

	store, beadID := assignedSingleSessionBead(t, "reviewers")
	deps := testDeps(cfg, sp, runner.run)
	deps = withStore(deps, store)

	result, err := DoSling(testOpts(a, beadID), deps, store)
	if err != nil {
		t.Fatalf("DoSling error: %v", err)
	}
	if result.Idempotent {
		t.Fatalf("expected Idempotent=false (the route must be re-stamped), got %+v", result)
	}
	if result.Method != "bead" || result.WispRootID != "" {
		t.Fatalf("Method = %q, WispRootID = %q; want a plain re-route (\"bead\", no wisp) onto claimed work", result.Method, result.WispRootID)
	}
	att, err := findBlockingAttachment(store, beadID, withStore(SlingDeps{}, store).attachmentScope())
	if err != nil {
		t.Fatalf("findBlockingAttachment: %v", err)
	}
	hasMolecule := att != nil
	if hasMolecule {
		t.Fatalf("a molecule was attached to %s, which the target already claims", beadID)
	}
	if len(runner.calls) != 1 || !strings.Contains(runner.calls[0], beadID) {
		t.Fatalf("runner calls = %q, want one routing call for %s", runner.calls, beadID)
	}

	var rerouted, skipped bool
	for _, w := range result.BeadWarnings {
		if strings.Contains(w, "re-routing") {
			rerouted = true
		}
		if strings.Contains(w, "--on code-review was skipped") {
			skipped = true
		}
	}
	if !rerouted || !skipped {
		t.Fatalf("BeadWarnings = %v, want the re-routing warning and the skipped-formula warning", result.BeadWarnings)
	}
}

// TestDoSlingBatchReroutesClaimedChildWithoutAttachingFormula is the batch
// form of TestDoSlingReroutesClaimedBeadWithoutAttachingFormula: a child the
// target already claims, routed elsewhere, is re-routed without a formula.
func TestDoSlingBatchReroutesClaimedChildWithoutAttachingFormula(t *testing.T) {
	runner := newFakeRunner()
	deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
	store := deps.Store
	convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	child, err := store.Create(beads.Bead{
		Title:    "child",
		Type:     "task",
		Status:   "open",
		Assignee: "mayor",
		Metadata: map[string]string{"gc.routed_to": "reviewers"},
	})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	if err := store.DepAdd(convoy.ID, child.ID, "tracks"); err != nil {
		t.Fatalf("track child: %v", err)
	}

	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), DefaultSlingFormula: stringPtr("code-review")}
	result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: convoy.ID}, deps, store)
	if err != nil {
		t.Fatalf("DoSlingBatch: %v", err)
	}
	if result.Routed != 1 || result.IdempotentCt != 0 {
		t.Fatalf("Routed = %d, IdempotentCt = %d; want the claimed child re-routed", result.Routed, result.IdempotentCt)
	}
	if len(result.Children) != 1 || result.Children[0].WispRootID != "" || result.Children[0].WorkflowID != "" {
		t.Fatalf("children = %#v, want %s routed with no formula attached", result.Children, child.ID)
	}
	att, err := findBlockingAttachment(store, child.ID, withStore(SlingDeps{}, store).attachmentScope())
	if err != nil {
		t.Fatalf("findBlockingAttachment: %v", err)
	}
	hasMolecule := att != nil
	if hasMolecule {
		t.Fatalf("a molecule was attached to %s, which the target already claims", child.ID)
	}
}

// TestDoSlingReassignClaimedBeadRoutedElsewhereAttachesFormula covers --reassign
// on a bead the target already claims while gc.routed_to names another target.
// --reassign clears the claim, so the bead is no longer claimed work and the
// re-route-only path must not apply: the default formula attaches as on any
// unclaimed bead, and no warning says the bead is still claimed.
func TestDoSlingReassignClaimedBeadRoutedElsewhereAttachesFormula(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), DefaultSlingFormula: stringPtr("code-review")}

	store, beadID := assignedSingleSessionBead(t, "reviewers")
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, store)

	opts := testOpts(a, beadID)
	opts.Reassign = true
	result, err := DoSling(opts, deps, store)
	if err != nil {
		t.Fatalf("DoSling --reassign: %v", err)
	}
	if result.Method == "bead" {
		t.Fatalf("Method = %q; --reassign cleared the claim, so the default formula must attach", result.Method)
	}
	att, err := findBlockingAttachment(store, beadID, withStore(SlingDeps{}, store).attachmentScope())
	if err != nil {
		t.Fatalf("findBlockingAttachment: %v", err)
	}
	hasMolecule := att != nil
	if !hasMolecule {
		t.Fatalf("no molecule attached to %s after --reassign cleared its claim", beadID)
	}
	for _, w := range result.BeadWarnings {
		if strings.Contains(w, "was skipped") {
			t.Fatalf("BeadWarnings = %v; no skipped-formula warning after --reassign cleared the claim", result.BeadWarnings)
		}
	}
	got, err := store.Get(beadID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", beadID, err)
	}
	if got.Assignee != "" {
		t.Fatalf("Assignee = %q, want empty after --reassign", got.Assignee)
	}
}

// TestDoSlingDryRunReroutesClaimedBeadReportsBeadMethod checks that the dry run
// for a bead the target claims but that is routed elsewhere reports the method
// the live run uses: a plain re-route ("bead"), not a formula attach.
func TestDoSlingDryRunReroutesClaimedBeadReportsBeadMethod(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	store, beadID := assignedSingleSessionBead(t, "reviewers")
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, store)

	opts := testOpts(a, beadID)
	opts.OnFormula = "code-review"
	opts.DryRun = true
	result, err := DoSling(opts, deps, store)
	if err != nil {
		t.Fatalf("DoSling --dry-run: %v", err)
	}
	if !result.DryRun || result.Method != "bead" {
		t.Fatalf("DryRun = %v, Method = %q; want a dry run reporting the live re-route method \"bead\"", result.DryRun, result.Method)
	}

	// --reassign clears the claim in the live run, so its dry run keeps the
	// formula method.
	opts.Reassign = true
	result, err = DoSling(opts, deps, store)
	if err != nil {
		t.Fatalf("DoSling --dry-run --reassign: %v", err)
	}
	if result.Method != "on-formula" {
		t.Fatalf("Method = %q with --reassign; want \"on-formula\"", result.Method)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("dry run executed commands: %v", runner.calls)
	}
}

// TestDoSlingRouteOnlyConflictingOnFormulaReturnsConflict covers a bead the
// target already claims, routed elsewhere, that carries a live molecule for a
// different formula. An explicit --on naming another formula must fail with
// the live-attachment conflict, as on the idempotent path, rather than
// silently re-routing the bead and dropping the request.
func TestDoSlingRouteOnlyConflictingOnFormulaReturnsConflict(t *testing.T) {
	runner := newFakeRunner()
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	store, beadID := assignedSingleSessionBead(t, "reviewers")
	mol, err := store.Create(beads.Bead{
		Title:    "mol-a",
		Type:     "molecule",
		Status:   "open",
		ParentID: beadID,
		Metadata: map[string]string{"gc.formula_name": "mol-a"},
	})
	if err != nil {
		t.Fatalf("store.Create(molecule): %v", err)
	}
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	deps = withStore(deps, store)

	opts := testOpts(a, beadID)
	opts.OnFormula = "mol-b"
	_, err = DoSling(opts, deps, store)
	var molErr *MoleculeAttachedError
	if !errors.As(err, &molErr) {
		t.Fatalf("DoSling --on mol-b: err=%v, want *MoleculeAttachedError", err)
	}
	if molErr.AttachmentID != mol.ID {
		t.Fatalf("MoleculeAttachedError names %q, want the live attachment %q", molErr.AttachmentID, mol.ID)
	}
	got, err := store.Get(beadID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", beadID, err)
	}
	if routed := got.Metadata["gc.routed_to"]; routed != "reviewers" {
		t.Fatalf("gc.routed_to = %q, want it left at %q after the conflict", routed, "reviewers")
	}
	if len(runner.calls) != 0 {
		t.Fatalf("runner calls = %q, want none after the conflict", runner.calls)
	}
}
