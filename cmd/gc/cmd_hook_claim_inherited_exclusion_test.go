package main

import (
	"bytes"
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/molecule"
)

// A workflow step never names a claimant to exclude itself; it inherits the
// set its workflow root carries. Materialize a workflow whose root excludes
// one reviewer, then let both reviewers in the pool poll the step: only the
// other reviewer is handed it.
func TestHookClaimRefusesInheritedExclusion(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{
				beadmeta.KindMetadataKey:             beadmeta.KindWorkflow,
				beadmeta.ExcludeClaimantsMetadataKey: excludeTestReviewer,
			}},
			{ID: "wf.review", Title: "Review", Type: "task"},
		},
		Deps: []formula.RecipeDep{{StepID: "wf.review", DependsOnID: "wf", Type: "parent-child"}},
	}
	result, err := molecule.Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, molecule.Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	step, err := store.Get(result.IDMapping["wf.review"])
	if err != nil {
		t.Fatalf("get materialized step: %v", err)
	}
	step.Metadata[beadmeta.RoutedToMetadataKey] = excludeTestPool
	output := `[` + excludeTestRow(step.ID, "open", "", step.Metadata[beadmeta.ExcludeClaimantsMetadataKey]) + `]`
	canonical := map[string]beads.Bead{step.ID: step}

	excluded := &excludeTestRecorder{canonical: canonical}
	var stdout, stderr bytes.Buffer
	doHookClaim("query", "/rig", excludeTestOptions(excludeTestReviewer), excluded.ops(t, output), &stdout, &stderr)
	if got := decodeExcludeTestResult(t, stdout.String()); got.Action == "work" {
		t.Fatalf("excluded reviewer %s was handed inherited-exclusion step %s (step %s = %q)",
			excludeTestReviewer, got.BeadID, beadmeta.ExcludeClaimantsMetadataKey, step.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
	}

	eligible := &excludeTestRecorder{canonical: canonical}
	stdout.Reset()
	stderr.Reset()
	doHookClaim("query", "/rig", excludeTestOptions(excludeTestOther), eligible.ops(t, output), &stdout, &stderr)
	got := decodeExcludeTestResult(t, stdout.String())
	if got.Action != "work" || got.BeadID != step.ID || got.Assignee != excludeTestOther {
		t.Fatalf("eligible reviewer got action=%q bead=%q assignee=%q, want work %s for %s (stderr %q)",
			got.Action, got.BeadID, got.Assignee, step.ID, excludeTestOther, stderr.String())
	}
}
