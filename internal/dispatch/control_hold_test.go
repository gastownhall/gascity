package dispatch

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/formula"
)

// TestBuildAttemptRecipeStampsNestedRetryOnHardFail verifies that a retry
// child of a ralph body carries its on_hard_fail opt-in onto the nested retry
// control exactly as the top-level compiler does, and that a child without the
// opt-in carries no key.
func TestBuildAttemptRecipeStampsNestedRetryOnHardFail(t *testing.T) {
	t.Parallel()

	step := &formula.Step{
		ID:    "self-review",
		Title: "Self Review",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 5},
		Children: []*formula.Step{
			{
				ID:    "approve",
				Title: "Approve",
				Type:  "task",
				Retry: &formula.RetrySpec{MaxAttempts: 1, OnHardFail: "hold"},
			},
			{
				ID:    "apply",
				Title: "Apply",
				Type:  "task",
				Needs: []string{"approve"},
				Retry: &formula.RetrySpec{MaxAttempts: 2},
			},
		},
	}
	control := beads.Bead{
		ID: "gc-1",
		Metadata: map[string]string{
			"gc.step_id":  "self-review",
			"gc.step_ref": "mol-demo.self-review",
		},
	}

	recipe := buildAttemptRecipe(step, control, 1)

	approve := recipe.StepByID("mol-demo.self-review.iteration.1.approve")
	if approve == nil {
		t.Fatal("approve child step not found in recipe")
	}
	if got := approve.Metadata["gc.on_hard_fail"]; got != "hold" {
		t.Fatalf("approve gc.on_hard_fail = %q, want hold", got)
	}
	apply := recipe.StepByID("mol-demo.self-review.iteration.1.apply")
	if apply == nil {
		t.Fatal("apply child step not found in recipe")
	}
	if got, ok := apply.Metadata["gc.on_hard_fail"]; ok {
		t.Fatalf("apply gc.on_hard_fail = %q, want absent", got)
	}
}
