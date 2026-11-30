package molecule

import (
	"context"
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
)

// landedTestRecipe is a graph-workflow recipe with one work step.
func landedTestRecipe() *formula.Recipe {
	return &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}
}

func enableGraphApplyForTest(t *testing.T) {
	t.Helper()
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
}

// liveLandedRoots returns the open beads in store titled like the root of
// landedTestRecipe, across both tiers.
func liveLandedRoots(t *testing.T, store beads.Store) []beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{Status: "open", TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		t.Fatalf("listing open beads: %v", err)
	}
	var roots []beads.Bead
	for _, b := range all {
		if b.Title == "Workflow" {
			roots = append(roots, b)
		}
	}
	return roots
}

func TestInstantiateAdoptsLandedGraphApplyAfterTimeout(t *testing.T) {
	enableGraphApplyForTest(t)
	store := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyLand)

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if got := store.Calls(); got != 1 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 1 (the landed batch must be adopted, not re-applied)", got)
	}
	roots := liveLandedRoots(t, store)
	if len(roots) != 1 {
		t.Fatalf("live workflow roots = %d (%+v), want exactly 1", len(roots), roots)
	}
	if result.RootID != roots[0].ID {
		t.Fatalf("RootID = %q, want the landed root %q", result.RootID, roots[0].ID)
	}
	if !result.GraphWorkflow {
		t.Fatal("GraphWorkflow = false, want true for the adopted graph workflow")
	}
	step, ok := result.IDMapping["wf.step"]
	if !ok || step == "" {
		t.Fatalf("IDMapping = %v, want an entry for every plan node", result.IDMapping)
	}
	if result.IDMapping["wf"] != result.RootID {
		t.Fatalf("IDMapping[wf] = %q, want root %q", result.IDMapping["wf"], result.RootID)
	}
	stepBead, err := store.Get(step)
	if err != nil {
		t.Fatalf("Get(step %s): %v", step, err)
	}
	if stepBead.Metadata[beadmeta.RootBeadIDMetadataKey] != result.RootID {
		t.Fatalf("mapped step %s belongs to root %q, want %q", step, stepBead.Metadata[beadmeta.RootBeadIDMetadataKey], result.RootID)
	}
	if result.Created != len(result.IDMapping) {
		t.Fatalf("Created = %d, want len(IDMapping) = %d", result.Created, len(result.IDMapping))
	}
}

func TestInstantiateAdoptsLandedRetryBeforeSequentialFallback(t *testing.T) {
	enableGraphApplyForTest(t)
	store := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyFail, beadstest.GraphApplyLand)

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if got := store.Calls(); got != 2 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 2", got)
	}
	roots := liveLandedRoots(t, store)
	if len(roots) != 1 {
		t.Fatalf("live workflow roots = %d (%+v), want exactly 1: the sequential fallback must not run after the retry landed", len(roots), roots)
	}
	if result.RootID != roots[0].ID {
		t.Fatalf("RootID = %q, want the retry's landed root %q", result.RootID, roots[0].ID)
	}
	if !result.GraphWorkflow {
		t.Fatal("GraphWorkflow = false, want true for the adopted graph workflow")
	}
}

// cancelAfterCallsStore cancels a context once ApplyGraphPlan has run calls
// times.
type cancelAfterCallsStore struct {
	*beadstest.LandingGraphApplyStore
	calls  int
	cancel context.CancelFunc
}

func (s *cancelAfterCallsStore) ApplyGraphPlan(ctx context.Context, plan *beads.GraphApplyPlan) (*beads.GraphApplyResult, error) {
	result, err := s.LandingGraphApplyStore.ApplyGraphPlan(ctx, plan)
	if s.Calls() == s.calls {
		s.cancel()
	}
	return result, err
}

func landedLookups(store *beadstest.LandingGraphApplyStore) int {
	n := 0
	for _, query := range store.ListQueries() {
		if _, ok := query.Metadata[beadmeta.InstantiationIDMetadataKey]; ok {
			n++
		}
	}
	return n
}

func TestInstantiateCanceledBeforeSequentialFallbackWritesNothing(t *testing.T) {
	enableGraphApplyForTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	landing := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyFail)
	store := &cancelAfterCallsStore{LandingGraphApplyStore: landing, calls: 2, cancel: cancel}

	_, err := Instantiate(ctx, beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Instantiate error = %v, want context.Canceled", err)
	}
	if got := landing.Calls(); got != 2 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 2", got)
	}
	if got := landedLookups(landing); got != 1 {
		t.Fatalf("landed-attempt lookups = %d, want 1 (none after the canceled delay)", got)
	}
	if roots := liveLandedRoots(t, landing); len(roots) != 0 {
		t.Fatalf("live workflow roots = %+v, want none: a canceled call must not fall back", roots)
	}
}
