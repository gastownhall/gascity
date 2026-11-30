package molecule

import (
	"context"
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
