package dispatch

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// A top-level retry step that exhausts as hard_fail must fail the workflow
// even when a downstream authored step is still open: the open step is
// skipped, the finalizer settles, and the root closes gc.outcome=fail
// (issue #5869, ga-wbkedk).
func TestRetryHardFailWithOpenDownstreamFinalizesWorkflowFailed(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	root := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
		},
	})
	draft := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "draft",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "retry",
			"gc.root_bead_id":     root.ID,
			"gc.step_ref":         "demo.draft",
			"gc.step_id":          "draft",
			"gc.max_attempts":     "1",
			"gc.on_exhausted":     "hard_fail",
			"gc.source_step_spec": `{"id":"draft","title":"Draft","type":"task","retry":{"max_attempts":1}}`,
			"gc.control_epoch":    "1",
		},
	})
	attempt := mustCreateWorkflowBead(t, store, beads.Bead{
		Title:  "draft attempt 1",
		Type:   "task",
		Status: "closed",
		Metadata: map[string]string{
			"gc.root_bead_id":    root.ID,
			"gc.logical_bead_id": draft.ID,
			"gc.step_ref":        "demo.draft.attempt.1",
			"gc.step_id":         "draft",
			"gc.attempt":         "1",
			"gc.outcome":         "fail",
			"gc.failure_class":   "transient",
			"gc.failure_reason":  "rate_limited",
		},
	})
	stepB := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "review",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": root.ID,
			"gc.step_ref":     "demo.review",
			"gc.step_id":      "review",
		},
	})
	finalizer := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "Finalize workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":         "workflow-finalize",
			"gc.root_bead_id": root.ID,
			"gc.step_ref":     "demo.workflow-finalize",
		},
	})
	mustDepAdd(t, store, draft.ID, attempt.ID, "blocks")
	mustDepAdd(t, store, stepB.ID, draft.ID, "blocks")
	mustDepAdd(t, store, finalizer.ID, stepB.ID, "blocks")
	mustDepAdd(t, store, root.ID, finalizer.ID, "blocks")

	opts := ProcessOptions{Work: beadstest.Work(store)}
	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, draft.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl(retry): %v", err)
	}
	if !result.Processed {
		t.Fatalf("retry result = %+v, want processed exhaustion", result)
	}
	draftAfter := mustGetBead(t, store, draft.ID)
	if draftAfter.Status != "closed" || draftAfter.Metadata["gc.outcome"] != "fail" || draftAfter.Metadata["gc.final_disposition"] != "hard_fail" {
		t.Fatalf("logical retry = status %q outcome %q disposition %q, want closed/fail/hard_fail", draftAfter.Status, draftAfter.Metadata["gc.outcome"], draftAfter.Metadata["gc.final_disposition"])
	}

	// The dispatcher may settle the workflow from either control; give the
	// finalizer its turn after the retry control ran.
	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, finalizer.ID), opts); err != nil {
		t.Logf("ProcessControl(workflow-finalize): %v", err)
	}

	stepBAfter := mustGetBead(t, store, stepB.ID)
	if stepBAfter.Status != "closed" || stepBAfter.Metadata["gc.outcome"] != "skipped" {
		t.Errorf("downstream step = status %q outcome %q, want closed/skipped after upstream retry hard_fail", stepBAfter.Status, stepBAfter.Metadata["gc.outcome"])
	}
	finalizerAfter := mustGetBead(t, store, finalizer.ID)
	if finalizerAfter.Status != "closed" {
		t.Errorf("finalizer status = %q, want closed (stranded behind open downstream step)", finalizerAfter.Status)
	}
	rootAfter := mustGetBead(t, store, root.ID)
	if rootAfter.Status != "closed" || rootAfter.Metadata["gc.outcome"] != "fail" {
		t.Errorf("root = status %q outcome %q, want closed/fail after terminal retry hard_fail", rootAfter.Status, rootAfter.Metadata["gc.outcome"])
	}
}
