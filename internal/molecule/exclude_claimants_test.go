package molecule

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
)

// exclusionRecipe is a graph workflow whose root optionally authors
// gc.exclude_claimants, with an authored work step, a work step that authors
// its own exclusion, and the control, scope-check and finalize steps a
// graph.v2 compile synthesizes.
func exclusionRecipe(rootExclusion string) *formula.Recipe {
	rootMeta := map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow}
	if rootExclusion != "" {
		rootMeta[beadmeta.ExcludeClaimantsMetadataKey] = rootExclusion
	}
	return &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: rootMeta},
			{ID: "wf.work", Title: "Work", Type: "task"},
			{ID: "wf.own", Title: "Own", Type: "task", Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "bob"}},
			{ID: "wf.control", Title: "Retry", Type: "task", Metadata: map[string]string{beadmeta.KindMetadataKey: "retry"}},
			{ID: "wf.scope", Title: "Scope check", Type: "task", Metadata: map[string]string{beadmeta.KindMetadataKey: "scope-check"}},
			{ID: "wf.finalize", Title: "Finalize", Type: "task", Metadata: map[string]string{beadmeta.KindMetadataKey: "workflow-finalize"}},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.work", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.own", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.control", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.scope", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.finalize", DependsOnID: "wf", Type: "parent-child"},
		},
	}
}

// instantiatedExclusions instantiates recipe through the per-bead or the
// graph-apply path and returns each created step's gc.exclude_claimants by
// recipe step ID, with presence.
func instantiatedExclusions(t *testing.T, graphApply bool, recipe *formula.Recipe, opts Options) map[string]*string {
	t.Helper()
	withGraphApply(t, graphApply)
	store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, opts)
	if err != nil {
		t.Fatalf("graphApply=%v Instantiate: %v", graphApply, err)
	}
	got := make(map[string]*string)
	if graphApply {
		if store.plan == nil {
			t.Fatal("ApplyGraphPlan was not called")
		}
		for _, node := range store.plan.Nodes {
			if v, ok := node.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; ok {
				got[node.Key] = &v
			} else {
				got[node.Key] = nil
			}
		}
		return got
	}
	for stepID, beadID := range result.IDMapping {
		b, err := store.Get(beadID)
		if err != nil {
			t.Fatalf("get %s (%s): %v", stepID, beadID, err)
		}
		if v, ok := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; ok {
			got[stepID] = &v
		} else {
			got[stepID] = nil
		}
	}
	return got
}

func requireExclusions(t *testing.T, got map[string]*string, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("created %d beads, want %d: %v", len(got), len(want), got)
	}
	for stepID, wantValue := range want {
		v, ok := got[stepID]
		if !ok {
			t.Fatalf("step %s was not created", stepID)
		}
		if v == nil {
			t.Fatalf("step %s has no %s, want %q", stepID, beadmeta.ExcludeClaimantsMetadataKey, wantValue)
		}
		if *v != wantValue {
			t.Fatalf("step %s %s = %q, want %q", stepID, beadmeta.ExcludeClaimantsMetadataKey, *v, wantValue)
		}
	}
}

// Every bead Instantiate creates carries the root's exclusion set, whether the
// formula authors it on the root or the caller supplies it as RootMetadata, in
// both create paths. A step's own authored members are kept alongside.
func TestInstantiateInheritsRootExclusionOnEveryStep(t *testing.T) {
	want := map[string]string{
		"wf":          "alice",
		"wf.work":     "alice",
		"wf.own":      "alice,bob",
		"wf.control":  "alice",
		"wf.scope":    "alice",
		"wf.finalize": "alice",
	}
	for _, graphApply := range []bool{false, true} {
		path := "per-bead"
		if graphApply {
			path = "graph-apply"
		}
		t.Run(path+"/authored", func(t *testing.T) {
			requireExclusions(t, instantiatedExclusions(t, graphApply, exclusionRecipe("alice"), Options{}), want)
		})
		t.Run(path+"/root metadata", func(t *testing.T) {
			requireExclusions(t, instantiatedExclusions(t, graphApply, exclusionRecipe(""), Options{
				RootMetadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
			}), want)
		})
	}
}

// A workflow with no root exclusion is unchanged: only a step that authors
// its own exclusion carries the key, with exactly the authored value.
func TestInstantiateWithoutExclusionsLeavesMetadataUntouched(t *testing.T) {
	for _, graphApply := range []bool{false, true} {
		got := instantiatedExclusions(t, graphApply, exclusionRecipe(""), Options{})
		for stepID, v := range got {
			switch stepID {
			case "wf.own":
				if v == nil || *v != "bob" {
					t.Fatalf("graphApply=%v step %s exclusion = %v, want its authored bob", graphApply, stepID, v)
				}
			default:
				if v != nil {
					t.Fatalf("graphApply=%v step %s carries %s=%q with no root exclusion", graphApply, stepID, beadmeta.ExcludeClaimantsMetadataKey, *v)
				}
			}
		}
	}
}

// Instantiate does not write the inherited set back into the caller's recipe.
func TestInstantiateExclusionInheritanceLeavesCallerRecipeUnchanged(t *testing.T) {
	withGraphApply(t, false)
	recipe := exclusionRecipe("alice")
	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(beads.NewMemStore()), recipe, Options{}); err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if v, ok := recipe.Steps[1].Metadata[beadmeta.ExcludeClaimantsMetadataKey]; ok {
		t.Fatalf("caller recipe step %s gained %s=%q", recipe.Steps[1].ID, beadmeta.ExcludeClaimantsMetadataKey, v)
	}
}

// A caller's RootMetadata exclusion unites with the formula root's authored
// members instead of overwriting them, on the root and on every step.
func TestInstantiateRootMetadataExclusionUnionsAuthored(t *testing.T) {
	for _, graphApply := range []bool{false, true} {
		got := instantiatedExclusions(t, graphApply, exclusionRecipe("dave"), Options{
			RootMetadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
		})
		requireExclusions(t, got, map[string]string{
			"wf":          "alice,dave",
			"wf.work":     "alice,dave",
			"wf.own":      "alice,bob,dave",
			"wf.control":  "alice,dave",
			"wf.scope":    "alice,dave",
			"wf.finalize": "alice,dave",
		})
	}
}
