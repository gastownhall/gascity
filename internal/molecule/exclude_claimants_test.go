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

// Attach hands the attach bead's exclusion set to every attempt bead it
// creates, the executable attempt root included, keeping each step's own
// authored members. Both create paths and the fenced (epoch) path are covered.
func TestAttachInheritsAttachBeadExclusion(t *testing.T) {
	cases := []struct {
		name       string
		graphApply bool
		epoch      int
	}{
		{"per-bead", false, 0},
		{"graph-apply", true, 0},
		{"fenced", false, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withGraphApply(t, tc.graphApply)
			store := beads.NewMemStore()
			root, err := store.Create(beads.Bead{Title: "Workflow", Type: "task", Metadata: map[string]string{
				beadmeta.KindMetadataKey:             beadmeta.KindWorkflow,
				beadmeta.ExcludeClaimantsMetadataKey: "alice",
			}})
			if err != nil {
				t.Fatalf("create root: %v", err)
			}
			controlMeta := map[string]string{
				beadmeta.RootBeadIDMetadataKey:       root.ID,
				beadmeta.ExcludeClaimantsMetadataKey: "alice",
			}
			if tc.epoch > 0 {
				controlMeta[beadmeta.ControlEpochMetadataKey] = "1"
			}
			control, err := store.Create(beads.Bead{Title: "Retry", Type: "task", ParentID: root.ID, Metadata: controlMeta})
			if err != nil {
				t.Fatalf("create control: %v", err)
			}
			recipe := makeWorkflowRecipe("attempt", "run", "check")
			recipe.Steps[1].Metadata = map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "bob"}

			result, err := Attach(context.Background(), beadstest.GraphMolecule(store), recipe, control.ID, AttachOptions{ExpectedEpoch: tc.epoch})
			if err != nil {
				t.Fatalf("Attach: %v", err)
			}
			want := map[string]string{
				"attempt":       "alice",
				"attempt.run":   "alice,bob",
				"attempt.check": "alice",
			}
			if len(result.IDMapping) != len(want) {
				t.Fatalf("IDMapping = %v, want steps %v", result.IDMapping, want)
			}
			for stepID, wantValue := range want {
				b, err := store.Get(result.IDMapping[stepID])
				if err != nil {
					t.Fatalf("get %s: %v", stepID, err)
				}
				if got := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != wantValue {
					t.Fatalf("attempt bead %s %s = %q, want %q", stepID, beadmeta.ExcludeClaimantsMetadataKey, got, wantValue)
				}
			}
		})
	}
}

// InstantiateFragment hands the workflow root's exclusion set to every
// fragment bead, with or without a priority override, in both create paths.
func TestInstantiateFragmentInheritsRootExclusion(t *testing.T) {
	for _, graphApply := range []bool{false, true} {
		for _, override := range []*int{nil, priorityPtr(3)} {
			withGraphApply(t, graphApply)
			store := beads.NewMemStore()
			root, err := store.Create(beads.Bead{Title: "Workflow", Type: "task", Priority: priorityPtr(1), Metadata: map[string]string{
				beadmeta.KindMetadataKey:             beadmeta.KindWorkflow,
				beadmeta.ExcludeClaimantsMetadataKey: "alice",
			}})
			if err != nil {
				t.Fatalf("create root: %v", err)
			}
			recipe := &formula.FragmentRecipe{
				Steps: []formula.RecipeStep{
					{ID: "frag.scope", Title: "Scope", Type: "task"},
					{ID: "frag.work", Title: "Work", Type: "task", Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "bob"}},
				},
				Deps: []formula.RecipeDep{{StepID: "frag.work", DependsOnID: "frag.scope", Type: "blocks"}},
			}
			result, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), recipe, FragmentOptions{RootID: root.ID, PriorityOverride: override})
			if err != nil {
				t.Fatalf("graphApply=%v override=%v InstantiateFragment: %v", graphApply, override, err)
			}
			for stepID, wantValue := range map[string]string{"frag.scope": "alice", "frag.work": "alice,bob"} {
				b, err := store.Get(result.IDMapping[stepID])
				if err != nil {
					t.Fatalf("get %s: %v", stepID, err)
				}
				if got := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != wantValue {
					t.Fatalf("graphApply=%v override=%v fragment bead %s %s = %q, want %q", graphApply, override != nil, stepID, beadmeta.ExcludeClaimantsMetadataKey, got, wantValue)
				}
			}
			if v, ok := recipe.Steps[0].Metadata[beadmeta.ExcludeClaimantsMetadataKey]; ok {
				t.Fatalf("caller fragment recipe gained %s=%q", beadmeta.ExcludeClaimantsMetadataKey, v)
			}
		}
	}
}
