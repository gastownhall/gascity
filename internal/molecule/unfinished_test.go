package molecule

import (
	"reflect"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

const unfinishedTestKey = "graphv2-root:test"

// unfinishedChain is a keyed graph.v2 root with one ordinary step, created
// healthy; tests fence parts of it to model a killed instantiation.
type unfinishedChain struct {
	store  *beads.MemStore
	rootID string
	stepID string
}

func newUnfinishedChain(t *testing.T) unfinishedChain {
	t.Helper()
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Title: "root", Type: "task", Metadata: map[string]string{
		beadmeta.Graphv2RootKeyMetadataKey:  unfinishedTestKey,
		beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
	}})
	if err != nil {
		t.Fatal(err)
	}
	step, err := store.Create(beads.Bead{Title: "step", Type: "task", Assignee: "rig/worker", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey: root.ID,
		beadmeta.RoutedToMetadataKey:   "rig/worker",
	}})
	if err != nil {
		t.Fatal(err)
	}
	return unfinishedChain{store: store, rootID: root.ID, stepID: step.ID}
}

func (c unfinishedChain) target() beads.MoleculeTarget {
	return beadstest.GraphMolecule(c.store)
}

func (c unfinishedChain) recover() error {
	return RecoverKeyedRoots(c.target(), beadmeta.Graphv2RootKeyMetadataKey, unfinishedTestKey, beads.WithBothTiers)
}

func (c unfinishedChain) get(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := c.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestRecoverKeyedRootsLeavesAttachOwnedFencedBeadsUntouched (#6179 AC-5): an
// attached sub-DAG shares the root's gc.root_bead_id but has its own recovery,
// so a fenced bead owned by an attach does not make a healthy root unfinished
// and is never written by the keyed pass.
func TestRecoverKeyedRootsLeavesAttachOwnedFencedBeadsUntouched(t *testing.T) {
	for _, ownerKey := range []string{
		beadmeta.AttachRootIDMetadataKey,
		beadmeta.IdempotencyKeyMetadataKey,
		"idempotency_key",
	} {
		t.Run(ownerKey, func(t *testing.T) {
			c := newUnfinishedChain(t)
			attached, err := c.store.Create(beads.Bead{Title: "attached", Type: "task", Assignee: "rig/other", Metadata: map[string]string{
				beadmeta.RootBeadIDMetadataKey: c.rootID,
				ownerKey:                       "attach-owner",
			}})
			if err != nil {
				t.Fatal(err)
			}
			beadstest.FenceAsUnfinishedInstantiation(t, c.store, attached.ID)
			before := map[string]beads.Bead{}
			for _, id := range []string{c.rootID, c.stepID, attached.ID} {
				before[id] = c.get(t, id)
			}

			unfinished, err := FindUnfinishedInstantiation(c.target(), before[c.rootID])
			if err != nil {
				t.Fatal(err)
			}
			if unfinished != nil {
				t.Fatalf("FindUnfinishedInstantiation = %+v, want nil for a healthy root whose only fenced bead is attach-owned", unfinished)
			}
			if err := c.recover(); err != nil {
				t.Fatalf("RecoverKeyedRoots: %v", err)
			}
			for id, want := range before {
				if got := c.get(t, id); !reflect.DeepEqual(got, want) {
					t.Fatalf("bead %s was written by the keyed pass:\n got  %+v\n want %+v", id, got, want)
				}
			}
		})
	}
}
