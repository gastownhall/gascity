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
	return storedExclusions(t, store, result.IDMapping)
}

// storedExclusions returns the stored gc.exclude_claimants of each bead in
// idMapping by recipe step ID, with presence.
func storedExclusions(t *testing.T, store beads.Store, idMapping map[string]string) map[string]*string {
	t.Helper()
	got := make(map[string]*string, len(idMapping))
	for stepID, beadID := range idMapping {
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
			requireExclusions(t, storedExclusions(t, store, result.IDMapping), map[string]string{
				"attempt":       "alice",
				"attempt.run":   "alice,bob",
				"attempt.check": "alice",
			})
		})
	}
}

// An attempt grafted under a live workflow root also inherits the root's
// current exclusion set, which can have grown since the attach bead was
// created (a repeat cook's --meta union does that): an identity added to the
// root claims none of the attempt beads, and the attach bead's own members
// stay the floor. A root that has since closed is a dead pointer Attach
// self-roots past, so its set reaches no attempt bead. A duplicate Attach
// rewrites no attempt bead it returns. Both create paths and the fenced
// (epoch) path are covered.
func TestAttachInheritsTheLiveRootsCurrentExclusion(t *testing.T) {
	modes := []struct {
		name       string
		graphApply bool
		epoch      int
	}{
		{"per-bead", false, 0},
		{"graph-apply", true, 0},
		{"fenced", false, 1},
	}
	for _, mode := range modes {
		for _, tc := range []struct {
			name      string
			closeRoot bool
			want      map[string]string
		}{
			{name: "live root", want: map[string]string{
				"attempt":       "alice,carol,dave",
				"attempt.run":   "alice,bob,carol,dave",
				"attempt.check": "alice,carol,dave",
			}},
			{name: "closed root", closeRoot: true, want: map[string]string{
				"attempt":       "alice,dave",
				"attempt.run":   "alice,bob,dave",
				"attempt.check": "alice,dave",
			}},
		} {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				withGraphApply(t, mode.graphApply)
				store := beads.NewMemStore()
				root, err := store.Create(beads.Bead{Title: "Workflow", Type: "task", Metadata: map[string]string{
					beadmeta.KindMetadataKey:             beadmeta.KindWorkflow,
					beadmeta.ExcludeClaimantsMetadataKey: "alice",
				}})
				if err != nil {
					t.Fatalf("create root: %v", err)
				}
				// The control inherited the root's set at creation, next to a
				// member of its own.
				controlMeta := map[string]string{
					beadmeta.RootBeadIDMetadataKey:       root.ID,
					beadmeta.ExcludeClaimantsMetadataKey: "alice,dave",
				}
				if mode.epoch > 0 {
					controlMeta[beadmeta.ControlEpochMetadataKey] = "1"
				}
				control, err := store.Create(beads.Bead{Title: "Retry", Type: "task", ParentID: root.ID, Metadata: controlMeta})
				if err != nil {
					t.Fatalf("create control: %v", err)
				}
				if err := store.SetMetadata(root.ID, beadmeta.ExcludeClaimantsMetadataKey, "alice,carol"); err != nil {
					t.Fatalf("widen root: %v", err)
				}
				wantWorkflowRoot := root.ID
				if tc.closeRoot {
					if err := store.Close(root.ID); err != nil {
						t.Fatalf("close root: %v", err)
					}
					wantWorkflowRoot = control.ID
				}
				attach := func() *AttachResult {
					t.Helper()
					recipe := makeWorkflowRecipe("attempt", "run", "check")
					recipe.Steps[1].Metadata = map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "bob"}
					result, err := Attach(context.Background(), beadstest.GraphMolecule(store), recipe, control.ID, AttachOptions{
						IdempotencyKey: control.ID + ":attempt:2",
						ExpectedEpoch:  mode.epoch,
					})
					if err != nil {
						t.Fatalf("Attach: %v", err)
					}
					return result
				}

				result := attach()
				if result.WorkflowRootID != wantWorkflowRoot {
					t.Fatalf("WorkflowRootID = %q, want %q", result.WorkflowRootID, wantWorkflowRoot)
				}
				requireExclusions(t, storedExclusions(t, store, result.IDMapping), tc.want)

				if err := store.SetMetadata(root.ID, beadmeta.ExcludeClaimantsMetadataKey, "alice,carol,erin"); err != nil {
					t.Fatalf("widen root again: %v", err)
				}
				duplicate := attach()
				if !duplicate.Duplicate || duplicate.RootID != result.RootID {
					t.Fatalf("repeat Attach = root %s duplicate=%v, want a duplicate of %s", duplicate.RootID, duplicate.Duplicate, result.RootID)
				}
				requireExclusions(t, storedExclusions(t, store, duplicate.IDMapping), tc.want)
			})
		}
	}
}

// An AttachOptions.RootMetadata exclusion joins the attach bead's set on the
// sub-DAG root instead of replacing it, and every sub-DAG bead inherits the
// union next to its own authored members; the other RootMetadata entries land
// on the root alone. Both create paths are covered.
func TestAttachRootMetadataExclusionJoinsInheritedExclusions(t *testing.T) {
	for _, graphApply := range []bool{false, true} {
		withGraphApply(t, graphApply)
		store := beads.NewMemStore()
		control, err := store.Create(beads.Bead{Title: "Control", Type: "task", Metadata: map[string]string{
			beadmeta.ExcludeClaimantsMetadataKey: "alice",
		}})
		if err != nil {
			t.Fatalf("create attach bead: %v", err)
		}
		recipe := makeWorkflowRecipe("attempt", "run", "check")
		recipe.Steps[1].Metadata = map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "bob"}

		result, err := Attach(context.Background(), beadstest.GraphMolecule(store), recipe, control.ID, AttachOptions{
			RootMetadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "carol", "handoff": "v"},
		})
		if err != nil {
			t.Fatalf("graphApply=%v Attach: %v", graphApply, err)
		}
		for stepID, want := range map[string]string{
			"attempt":       "alice,carol",
			"attempt.run":   "alice,bob,carol",
			"attempt.check": "alice,carol",
		} {
			b, err := store.Get(result.IDMapping[stepID])
			if err != nil {
				t.Fatalf("get %s: %v", stepID, err)
			}
			if got := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != want {
				t.Errorf("graphApply=%v sub-DAG bead %s %s = %q, want %q", graphApply, stepID, beadmeta.ExcludeClaimantsMetadataKey, got, want)
			}
			wantHandoff := ""
			if stepID == "attempt" {
				wantHandoff = "v"
			}
			if got := b.Metadata["handoff"]; got != wantHandoff {
				t.Errorf("graphApply=%v sub-DAG bead %s handoff = %q, want %q", graphApply, stepID, got, wantHandoff)
			}
		}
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
