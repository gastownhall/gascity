package molecule

import (
	"maps"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// fenceTestBead re-creates on a live bead the state a client killed
// mid-instantiation leaves (#6179): open, gc.instantiating=true, type moved
// under gc.deferred_type, exactly as fenceGraphWorkflowBead writes them
// pre-Create.
func fenceTestBead(t *testing.T, store beads.Store, id string) {
	t.Helper()
	b, err := store.Get(id)
	if err != nil {
		t.Fatalf("reading %s to fence: %v", id, err)
	}
	gate := "gate"
	if err := store.Update(id, beads.UpdateOpts{Type: &gate, Metadata: map[string]string{
		beadmeta.InstantiatingMetadataKey: "true",
		beadmeta.DeferredTypeMetadataKey:  b.Type,
	}}); err != nil {
		t.Fatalf("fencing %s: %v", id, err)
	}
}

// recoverTestRoot creates one open graph.v2 workflow root under key.
func recoverTestRoot(t *testing.T, store *beads.MemStore, key string) beads.Bead {
	t.Helper()
	root, err := store.Create(beads.Bead{Title: "root", Type: "task", Metadata: map[string]string{
		beadmeta.Graphv2RootKeyMetadataKey:  key,
		beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// recoverTestStep creates one step bead under root; extra decorates it.
func recoverTestStep(t *testing.T, store *beads.MemStore, root beads.Bead, extra map[string]string) beads.Bead {
	t.Helper()
	meta := map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID}
	maps.Copy(meta, extra)
	step, err := store.Create(beads.Bead{Title: "step", Type: "task", Metadata: meta})
	if err != nil {
		t.Fatal(err)
	}
	return step
}

// assertBeadUnchanged fails unless after still equals the before snapshot:
// the pass made no write to this bead.
func assertBeadUnchanged(t *testing.T, label string, store beads.Store, before beads.Bead) {
	t.Helper()
	after, err := store.Get(before.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision {
		t.Errorf("%s %s revision = %d, want unchanged %d (a write happened)", label, before.ID, after.Revision, before.Revision)
	}
	if after.Status != before.Status {
		t.Errorf("%s %s status = %q, want unchanged %q", label, before.ID, after.Status, before.Status)
	}
	if !maps.Equal(after.Metadata, before.Metadata) {
		t.Errorf("%s %s metadata = %v, want unchanged %v", label, before.ID, after.Metadata, before.Metadata)
	}
}

// mustGetTestBead snapshots a bead.
func mustGetTestBead(t *testing.T, store beads.Store, id string) beads.Bead {
	t.Helper()
	b, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestRecoverKeyedRootsLeavesAttachOwnedFencedBeadsAlone (#6179, AC-5): when
// the only fenced beads under a healthy root are attach-owned — a sub-DAG
// step carrying gc.attach_root_id, or an attached root carrying the
// unprefixed idempotency_key — the pass writes nothing: attach sub-DAGs have
// their own recovery, so the root stays adoptable exactly as before.
func TestRecoverKeyedRootsLeavesAttachOwnedFencedBeadsAlone(t *testing.T) {
	store := beads.NewMemStore()
	root := recoverTestRoot(t, store, "k")
	attachedStep := recoverTestStep(t, store, root, map[string]string{
		beadmeta.AttachRootIDMetadataKey: "attach-1",
	})
	attachedRoot := recoverTestStep(t, store, root, map[string]string{
		"idempotency_key": "cook-1",
	})
	fenceTestBead(t, store, attachedStep.ID)
	fenceTestBead(t, store, attachedRoot.ID)

	if err := RecoverKeyedRoots(beadstest.GraphMolecule(store), beadmeta.Graphv2RootKeyMetadataKey, "k"); err != nil {
		t.Fatalf("RecoverKeyedRoots: %v", err)
	}
	assertBeadUnchanged(t, "healthy root", store, mustGetTestBead(t, store, root.ID))
	assertBeadUnchanged(t, "attach-owned step", store, mustGetTestBead(t, store, attachedStep.ID))
	assertBeadUnchanged(t, "attach-owned root", store, mustGetTestBead(t, store, attachedRoot.ID))
}

// TestRecoverKeyedRootsHealthyChainNoWriteFailedRootClosedAsToday (#6179,
// AC-7): a fully healthy chain under the key gets no write, and a root
// already marked molecule_failed is closed with gc.outcome=skipped exactly as
// the pre-fix passes closed it.
func TestRecoverKeyedRootsHealthyChainNoWriteFailedRootClosedAsToday(t *testing.T) {
	store := beads.NewMemStore()
	healthyRoot := recoverTestRoot(t, store, "healthy-k")
	healthyStep := recoverTestStep(t, store, healthyRoot, nil)

	if err := RecoverKeyedRoots(beadstest.GraphMolecule(store), beadmeta.Graphv2RootKeyMetadataKey, "healthy-k"); err != nil {
		t.Fatalf("RecoverKeyedRoots(healthy): %v", err)
	}
	assertBeadUnchanged(t, "healthy root", store, mustGetTestBead(t, store, healthyRoot.ID))
	assertBeadUnchanged(t, "healthy step", store, mustGetTestBead(t, store, healthyStep.ID))

	failedRoot := recoverTestRoot(t, store, "failed-k")
	failedStep := recoverTestStep(t, store, failedRoot, nil)
	if err := store.SetMetadata(failedRoot.ID, beadmeta.MoleculeFailedMetadataKey, "true"); err != nil {
		t.Fatal(err)
	}
	if err := RecoverKeyedRoots(beadstest.GraphMolecule(store), beadmeta.Graphv2RootKeyMetadataKey, "failed-k"); err != nil {
		t.Fatalf("RecoverKeyedRoots(failed): %v", err)
	}
	afterRoot := mustGetTestBead(t, store, failedRoot.ID)
	if afterRoot.Status != "closed" {
		t.Errorf("failed root %s status = %q, want closed", failedRoot.ID, afterRoot.Status)
	}
	if got := afterRoot.Metadata[beadmeta.OutcomeMetadataKey]; got != beadmeta.OutcomeSkipped {
		t.Errorf("failed root gc.outcome = %q, want %q", got, beadmeta.OutcomeSkipped)
	}
	if afterStep := mustGetTestBead(t, store, failedStep.ID); afterStep.Status != "closed" {
		t.Errorf("failed root step %s status = %q, want closed with the subtree", failedStep.ID, afterStep.Status)
	}
}
