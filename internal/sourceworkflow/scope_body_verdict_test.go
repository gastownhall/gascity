package sourceworkflow

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// bareClosedBodyWorkflow is a running workflow whose scope body was closed out
// of band with no gc.outcome, a member still open and a teardown step that
// needs the body.
type bareClosedBodyWorkflow struct {
	store    *beads.MemStore
	root     beads.Bead
	body     beads.Bead
	teardown beads.Bead
}

func newBareClosedBodyWorkflow(t *testing.T) bareClosedBodyWorkflow {
	t.Helper()
	store := beads.NewMemStore()
	create := func(b beads.Bead) beads.Bead {
		t.Helper()
		created, err := store.Create(b)
		if err != nil {
			t.Fatalf("Create(%s): %v", b.Title, err)
		}
		return created
	}
	root := create(beads.Bead{Title: "root", Type: "task", Metadata: map[string]string{"gc.kind": "workflow"}})
	member := func(title string, meta map[string]string) beads.Bead {
		meta["gc.root_bead_id"] = root.ID
		return create(beads.Bead{Title: title, Type: "task", ParentID: root.ID, Metadata: meta})
	}
	body := member("body", map[string]string{"gc.kind": "scope", "gc.scope_role": "body"})
	member("implement", map[string]string{"gc.scope_ref": "body", "gc.scope_role": "member"})
	teardown := member("cleanup-worktree", map[string]string{"gc.scope_ref": "body", "gc.scope_role": "teardown"})
	if err := store.DepAdd(teardown.ID, body.ID, "blocks"); err != nil {
		t.Fatalf("teardown needs body: %v", err)
	}
	if err := store.Close(body.ID); err != nil {
		t.Fatalf("closing body out of band: %v", err)
	}
	return bareClosedBodyWorkflow{store: store, root: root, body: body, teardown: teardown}
}

func (w bareClosedBodyWorkflow) get(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := w.store.Get(id)
	if err != nil {
		t.Fatalf("Get(%s): %v", id, err)
	}
	return b
}

func (w bareClosedBodyWorkflow) sparesTeardown(b beads.Bead) bool {
	return b.ID == w.teardown.ID
}

// TestCloseWorkflowSubtreeSparingTeardownRecordsTheBodyVerdict is the run
// cancel shape: the close spares the teardown tail, which needs the scope body.
// A body closed out of band without a verdict would withhold that teardown
// forever, so the close records its own outcome as the body's verdict.
func TestCloseWorkflowSubtreeSparingTeardownRecordsTheBodyVerdict(t *testing.T) {
	w := newBareClosedBodyWorkflow(t)

	if _, err := CloseWorkflowSubtreeAsExcept(beadstest.GraphMolecule(w.store), w.root.ID, "canceled", "run canceled", map[string]string{"gc.cancel_requested": "true"}, w.sparesTeardown); err != nil {
		t.Fatalf("CloseWorkflowSubtreeAsExcept: %v", err)
	}

	if got := w.get(t, w.body.ID).Metadata["gc.outcome"]; got != "canceled" {
		t.Fatalf("body gc.outcome = %q, want canceled recorded by the close that spared its teardown", got)
	}
	if root := w.get(t, w.root.ID); root.Status != "closed" {
		t.Fatalf("root status = %q, want closed", root.Status)
	}
	if teardown := w.get(t, w.teardown.ID); teardown.Status != "open" {
		t.Fatalf("teardown status = %q, want it spared", teardown.Status)
	}
	ready, err := w.store.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	if len(ready) != 1 || ready[0].ID != w.teardown.ID {
		t.Fatalf("Ready() = %v, want only the spared teardown %s", ready, w.teardown.ID)
	}
}

// TestCloseWorkflowSubtreeSparingNothingLeavesTheBodyAlone pins that a close
// sparing nothing writes nothing to a closed body: it closes every dependent
// itself, and force-replacement, which closes this way, rolls back by
// restoring only the beads it snapshotted open. A verdict written here would
// outlive that rollback and release the body's dependents under its members.
func TestCloseWorkflowSubtreeSparingNothingLeavesTheBodyAlone(t *testing.T) {
	w := newBareClosedBodyWorkflow(t)

	if _, err := CloseWorkflowSubtree(beadstest.GraphMolecule(w.store), w.root.ID); err != nil {
		t.Fatalf("CloseWorkflowSubtree: %v", err)
	}

	if got, ok := w.get(t, w.body.ID).Metadata["gc.outcome"]; ok {
		t.Fatalf("body gc.outcome = %q, want none written by a close that spared nothing", got)
	}
	if teardown := w.get(t, w.teardown.ID); teardown.Status != "closed" {
		t.Fatalf("teardown status = %q, want closed with the rest of the subtree", teardown.Status)
	}
}
