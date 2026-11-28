package molecule

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
)

// Claimant exclusions survive graph materialization: every bead created under
// a workflow root carries at least the root's gc.exclude_claimants (the
// AGENTS.md layering invariant). Instantiate is where recipe steps become
// beads, so inheritance runs here, on both creation paths.

// exclusionRecipe is a two-step workflow whose root excludes alice.
func exclusionRecipe() *formula.Recipe {
	return &formula.Recipe{
		Name: "excl",
		Steps: []formula.RecipeStep{
			{ID: "excl", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{
				beadmeta.KindMetadataKey:             beadmeta.KindWorkflow,
				beadmeta.ExcludeClaimantsMetadataKey: "alice",
			}},
			{ID: "excl.step", Title: "Work", Type: "task", Assignee: "worker"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "excl.step", DependsOnID: "excl", Type: "parent-child"},
		},
	}
}

func requireExcludes(t *testing.T, metadata map[string]string, id string, identity string, want bool) {
	t.Helper()
	if got := beadmeta.ExcludesClaimant(metadata, identity); got != want {
		t.Errorf("%s gc.exclude_claimants excludes %s = %v, want %v (metadata %q)", id, identity, got, want, metadata[beadmeta.ExcludeClaimantsMetadataKey])
	}
}

func TestInstantiateInheritsRootExclusionOnEveryStep(t *testing.T) {
	for _, tc := range []struct {
		name       string
		graphApply bool
	}{
		{name: "per-bead", graphApply: false},
		{name: "graph-apply", graphApply: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := IsGraphApplyEnabled()
			SetGraphApplyEnabled(tc.graphApply)
			t.Cleanup(func() { SetGraphApplyEnabled(prev) })
			store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
			result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), exclusionRecipe(), Options{})
			if err != nil {
				t.Fatalf("Instantiate: %v", err)
			}
			if result.RootID == "" {
				t.Fatal("RootID is empty")
			}
			if tc.graphApply {
				if store.plan == nil {
					t.Fatal("graph apply was not used")
				}
				for _, node := range store.plan.Nodes {
					requireExcludes(t, node.Metadata, node.Key, "alice", true)
					requireExcludes(t, node.Metadata, node.Key, "bob", false)
				}
				return
			}
			for stepID, beadID := range result.IDMapping {
				b, err := store.Get(beadID)
				if err != nil {
					t.Fatalf("Get(%s for step %s): %v", beadID, stepID, err)
				}
				requireExcludes(t, b.Metadata, stepID, "alice", true)
				requireExcludes(t, b.Metadata, stepID, "bob", false)
			}
		})
	}
}

// A step that authors its own members keeps them: inheritance unions, never
// overwrites.
func TestInstantiateUnionsStepAuthoredExclusionsWithRoot(t *testing.T) {
	store := beads.NewMemStore()
	recipe := exclusionRecipe()
	recipe.Steps[1].Metadata = map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "bob"}
	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	step := result.IDMapping["excl.step"]
	b, err := store.Get(step)
	if err != nil {
		t.Fatalf("Get step: %v", err)
	}
	if got := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,bob" {
		t.Fatalf("step gc.exclude_claimants = %q, want %q", got, "alice,bob")
	}
}

// A caller's RootMetadata cannot drop a formula-authored exclusion: the two
// union on the root bead, the one key withRootMetadata merges instead of
// overwriting.
func TestInstantiateRootMetadataExclusionUnionsAuthored(t *testing.T) {
	for _, tc := range []struct {
		name       string
		graphApply bool
	}{
		{name: "per-bead", graphApply: false},
		{name: "graph-apply", graphApply: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := IsGraphApplyEnabled()
			SetGraphApplyEnabled(tc.graphApply)
			t.Cleanup(func() { SetGraphApplyEnabled(prev) })
			store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
			recipe := exclusionRecipe()
			recipe.Steps[0].Metadata[beadmeta.ExcludeClaimantsMetadataKey] = "dave"
			opts := Options{RootMetadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"}}
			result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, opts)
			if err != nil {
				t.Fatalf("Instantiate: %v", err)
			}
			if tc.graphApply {
				root := store.plan.Nodes[0]
				if got := root.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,dave" {
					t.Fatalf("graph-apply root gc.exclude_claimants = %q, want %q", got, "alice,dave")
				}
				return
			}
			root, err := store.Get(result.RootID)
			if err != nil {
				t.Fatalf("Get root: %v", err)
			}
			if got := root.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,dave" {
				t.Fatalf("root gc.exclude_claimants = %q, want %q", got, "alice,dave")
			}
		})
	}
}

// A workflow with no exclusions anywhere is byte-for-byte unchanged: no bead
// carries the key, and other RootMetadata still lands.
func TestInstantiateWithoutExclusionsLeavesMetadataUntouched(t *testing.T) {
	store := beads.NewMemStore()
	recipe := exclusionRecipe()
	delete(recipe.Steps[0].Metadata, beadmeta.ExcludeClaimantsMetadataKey)
	opts := Options{RootMetadata: map[string]string{beadmeta.InitiatorMetadataKey: "launcher"}}
	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, opts)
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	for stepID, beadID := range result.IDMapping {
		b, err := store.Get(beadID)
		if err != nil {
			t.Fatalf("Get(%s for step %s): %v", beadID, stepID, err)
		}
		if _, ok := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; ok {
			t.Errorf("%s carries gc.exclude_claimants = %q; a workflow with no exclusions must not gain the key", stepID, b.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
		}
	}
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get root: %v", err)
	}
	if got := root.Metadata[beadmeta.InitiatorMetadataKey]; got != "launcher" {
		t.Fatalf("root gc.initiator = %q, want launcher (unrelated RootMetadata must still land)", got)
	}
}
