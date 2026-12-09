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

// recoverTestStep creates one step bead under root; extra decorates it and
// ephemeral routes it to the wisp tier.
func recoverTestStep(t *testing.T, store *beads.MemStore, root beads.Bead, extra map[string]string, ephemeral bool) beads.Bead {
	t.Helper()
	meta := map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID}
	maps.Copy(meta, extra)
	step, err := store.Create(beads.Bead{Title: "step", Type: "task", Metadata: meta, Ephemeral: ephemeral})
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
	}, false)
	attachedRoot := recoverTestStep(t, store, root, map[string]string{
		"idempotency_key": "cook-1",
	}, false)
	fenceTestBead(t, store, attachedStep.ID)
	fenceTestBead(t, store, attachedRoot.ID)

	if err := RecoverKeyedRoots(beadstest.GraphMolecule(store), beadmeta.Graphv2RootKeyMetadataKey, "k"); err != nil {
		t.Fatalf("RecoverKeyedRoots: %v", err)
	}
	assertBeadUnchanged(t, "healthy root", store, mustGetTestBead(t, store, root.ID))
	assertBeadUnchanged(t, "attach-owned step", store, mustGetTestBead(t, store, attachedStep.ID))
	assertBeadUnchanged(t, "attach-owned root", store, mustGetTestBead(t, store, attachedRoot.ID))
}
