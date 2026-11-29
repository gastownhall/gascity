package dispatch

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// failHaltsPred describes one direct needs predecessor of the step under test.
type failHaltsPred struct {
	// root selects the predecessor's workflow: "" is the step's own workflow,
	// "other" another workflow, "self" the root bead itself, and "missing" a
	// dependency on an id the store cannot resolve.
	root   string
	status string
	meta   map[string]string
}

func closedPred(meta map[string]string) failHaltsPred {
	return failHaltsPred{status: "closed", meta: meta}
}

// failHaltsFixture builds a workflow root holding one step that needs preds,
// in order, and returns the store, the step and the predecessor ids.
func failHaltsFixture(t *testing.T, preds []failHaltsPred) (*beads.MemStore, beads.Bead, []string) {
	t.Helper()
	store := beads.NewMemStore()
	root := mustCreateWorkflowBead(t, store, beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
		"gc.kind": "workflow", "gc.formula_contract": "graph.v2",
	}})
	other := mustCreateWorkflowBead(t, store, beads.Bead{Title: "other workflow", Type: "task", Metadata: map[string]string{
		"gc.kind": "workflow", "gc.formula_contract": "graph.v2",
	}})
	step := mustCreateWorkflowBead(t, store, beads.Bead{Title: "step", Type: "task", Metadata: map[string]string{
		"gc.root_bead_id": root.ID,
	}})
	ids := make([]string, 0, len(preds))
	for _, pred := range preds {
		var id string
		switch pred.root {
		case "self":
			id = root.ID
		case "missing":
			id = "gc-missing"
		default:
			meta := map[string]string{"gc.root_bead_id": root.ID}
			if pred.root == "other" {
				meta["gc.root_bead_id"] = other.ID
			}
			for k, v := range pred.meta {
				meta[k] = v
			}
			id = mustCreateWorkflowBead(t, store, beads.Bead{Title: "predecessor", Type: "task", Status: pred.status, Metadata: meta}).ID
		}
		mustDepAdd(t, store, step.ID, id, "blocks")
		ids = append(ids, id)
	}
	return store, mustGetBead(t, store, step.ID), ids
}

// TestFailedPredecessor pins which direct needs predecessors halt a step under
// [workflows] fail_halts: a closed same-workflow predecessor with a failed
// outcome, of any failure class, and nothing else.
func TestFailedPredecessor(t *testing.T) {
	for _, tc := range []struct {
		name  string
		preds []failHaltsPred
		want  int // index into preds of the predecessor returned, -1 for none
	}{
		{name: "fail", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail", "gc.failure_class": "hard"})}, want: 0},
		{name: "fail transient", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail", "gc.failure_class": "transient"})}, want: 0},
		{name: "fail without class", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail"})}, want: 0},
		{name: "pass", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "pass"})}, want: -1},
		{name: "skipped", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "skipped"})}, want: -1},
		{name: "canceled", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "canceled"})}, want: -1},
		{name: "missing outcome", preds: []failHaltsPred{closedPred(nil)}, want: -1},
		{name: "missing outcome under abort_scope", preds: []failHaltsPred{closedPred(map[string]string{"gc.on_fail": "abort_scope"})}, want: 0},
		{name: "fail still open", preds: []failHaltsPred{{status: "open", meta: map[string]string{"gc.outcome": "fail"}}}, want: -1},
		{name: "fail in another workflow", preds: []failHaltsPred{{root: "other", status: "closed", meta: map[string]string{"gc.outcome": "fail"}}}, want: -1},
		{name: "root itself", preds: []failHaltsPred{{root: "self"}}, want: -1},
		{name: "not found", preds: []failHaltsPred{{root: "missing"}}, want: -1},
		{
			name: "first failed in dependency order",
			preds: []failHaltsPred{
				closedPred(map[string]string{"gc.outcome": "pass"}),
				closedPred(map[string]string{"gc.outcome": "fail"}),
				closedPred(map[string]string{"gc.outcome": "fail"}),
			},
			want: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, step, ids := failHaltsFixture(t, tc.preds)

			got, found, err := FailedPredecessor(beadstest.Graph(store), step)
			if err != nil {
				t.Fatalf("FailedPredecessor: %v", err)
			}
			if tc.want < 0 {
				if found {
					t.Fatalf("FailedPredecessor = %s, want none", got.ID)
				}
				return
			}
			if !found || got.ID != ids[tc.want] {
				t.Fatalf("FailedPredecessor = %q (found %v), want %s", got.ID, found, ids[tc.want])
			}
		})
	}
}

// TestFailedPredecessorOutsideWorkflow: a bead with no workflow root, or a
// root bead itself, is never halted.
func TestFailedPredecessorOutsideWorkflow(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	failed := mustCreateWorkflowBead(t, store, beads.Bead{Title: "failed", Type: "task", Status: "closed", Metadata: map[string]string{"gc.outcome": "fail"}})
	plain := mustCreateWorkflowBead(t, store, beads.Bead{Title: "plain", Type: "task"})
	mustDepAdd(t, store, plain.ID, failed.ID, "blocks")

	if got, found, err := FailedPredecessor(beadstest.Graph(store), plain); err != nil || found {
		t.Fatalf("FailedPredecessor(plain) = %q, %v, %v; want none", got.ID, found, err)
	}
}

// TestHaltCloseMetadata pins the halt verdict: the drain's predecessor_failed
// stamp naming the failed step, with a close_reason bd accepts.
func TestHaltCloseMetadata(t *testing.T) {
	t.Parallel()
	got := HaltCloseMetadata(beads.Bead{ID: "gc-7"})
	want := map[string]string{
		"gc.outcome":         "fail",
		"gc.failure_class":   "hard",
		"gc.failure_reason":  "predecessor_failed",
		"gc.failure_subject": "gc-7",
		"close_reason":       "halted: needed step gc-7 closed with a failed outcome",
	}
	if len(got) != len(want) {
		t.Fatalf("HaltCloseMetadata = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("HaltCloseMetadata[%s] = %q, want %q", k, got[k], v)
		}
	}
}
