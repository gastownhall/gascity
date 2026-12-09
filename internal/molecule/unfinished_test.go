package molecule

import (
	"errors"
	"reflect"
	"strings"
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

var errInjectedRecoveryWrite = errors.New("injected store failure")

// recoveryWriteFailingStore refuses one kind of recovery write while armed.
type recoveryWriteFailingStore struct {
	beads.Store
	failUpdate, failStamp, failClose bool
}

func (s *recoveryWriteFailingStore) Update(id string, opts beads.UpdateOpts) error {
	if s.failUpdate {
		return errInjectedRecoveryWrite
	}
	return s.Store.Update(id, opts)
}

func (s *recoveryWriteFailingStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if s.failStamp {
		return errInjectedRecoveryWrite
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

func (s *recoveryWriteFailingStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	if s.failClose {
		return 0, errInjectedRecoveryWrite
	}
	return s.Store.CloseAll(ids, metadata)
}

// TestRecoverKeyedRootsSurfacesStoreFailuresAndConverges (#6179 AC-6): a
// refused resume, stamp or close is returned wrapped and naming the root, and
// a rerun against a healthy store finishes the same recovery.
func TestRecoverKeyedRootsSurfacesStoreFailuresAndConverges(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fenceRoot bool
		arm       func(*recoveryWriteFailingStore)
	}{
		{name: "resume update refused", fenceRoot: false, arm: func(s *recoveryWriteFailingStore) { s.failUpdate = true }},
		{name: "abandoned stamp refused", fenceRoot: true, arm: func(s *recoveryWriteFailingStore) { s.failStamp = true }},
		{name: "abandoned close refused", fenceRoot: true, arm: func(s *recoveryWriteFailingStore) { s.failClose = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newUnfinishedChain(t)
			if tc.fenceRoot {
				beadstest.FenceAsUnfinishedInstantiation(t, c.store, c.rootID)
			}
			beadstest.FenceAsUnfinishedInstantiation(t, c.store, c.stepID)
			failing := &recoveryWriteFailingStore{Store: c.store}
			tc.arm(failing)

			err := RecoverKeyedRoots(beadstest.GraphMolecule(failing), beadmeta.Graphv2RootKeyMetadataKey, unfinishedTestKey, beads.WithBothTiers)
			if !errors.Is(err, errInjectedRecoveryWrite) {
				t.Fatalf("RecoverKeyedRoots error = %v, want it to wrap the store failure", err)
			}
			if !strings.Contains(err.Error(), c.rootID) {
				t.Fatalf("RecoverKeyedRoots error %q does not name root %s", err, c.rootID)
			}

			if err := c.recover(); err != nil {
				t.Fatalf("RecoverKeyedRoots on a healthy store: %v", err)
			}
			root, step := c.get(t, c.rootID), c.get(t, c.stepID)
			if tc.fenceRoot {
				if root.Status != "closed" || root.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" || root.Metadata[beadmeta.FailureReasonMetadataKey] != InstantiationAbandonedReason {
					t.Fatalf("root after rerun = status %q metadata %v, want closed and marked abandoned", root.Status, root.Metadata)
				}
				if step.Status != "closed" {
					t.Fatalf("fenced step after rerun status = %q, want closed", step.Status)
				}
				return
			}
			if root.Status == "closed" || step.Status == "closed" {
				t.Fatalf("resumable chain was closed: root %q step %q", root.Status, step.Status)
			}
			if step.Metadata[InstantiatingMetadataKey] != "" || step.Type != "task" || step.Assignee != "rig/worker" || step.Metadata[beadmeta.RoutedToMetadataKey] != "rig/worker" {
				t.Fatalf("step after rerun = type %q assignee %q metadata %v, want the healthy activation", step.Type, step.Assignee, step.Metadata)
			}
		})
	}
}

// TestRecoverKeyedRootsKeepsHealthyAndFailedRootBehavior (#6179 AC-7): a
// healthy chain gets no write, and a molecule_failed root is still closed with
// gc.outcome=skipped.
func TestRecoverKeyedRootsKeepsHealthyAndFailedRootBehavior(t *testing.T) {
	t.Run("healthy chain", func(t *testing.T) {
		c := newUnfinishedChain(t)
		before := map[string]beads.Bead{c.rootID: c.get(t, c.rootID), c.stepID: c.get(t, c.stepID)}
		unfinished, err := FindUnfinishedInstantiation(c.target(), before[c.rootID])
		if err != nil {
			t.Fatal(err)
		}
		if unfinished != nil {
			t.Fatalf("FindUnfinishedInstantiation = %+v, want nil for a healthy chain", unfinished)
		}
		if err := c.recover(); err != nil {
			t.Fatalf("RecoverKeyedRoots: %v", err)
		}
		for id, want := range before {
			if got := c.get(t, id); !reflect.DeepEqual(got, want) {
				t.Fatalf("healthy bead %s was written:\n got  %+v\n want %+v", id, got, want)
			}
		}
	})
	t.Run("molecule_failed root", func(t *testing.T) {
		c := newUnfinishedChain(t)
		if err := c.store.SetMetadata(c.rootID, beadmeta.MoleculeFailedMetadataKey, "true"); err != nil {
			t.Fatal(err)
		}
		if err := c.recover(); err != nil {
			t.Fatalf("RecoverKeyedRoots: %v", err)
		}
		for _, id := range []string{c.rootID, c.stepID} {
			b := c.get(t, id)
			if b.Status != "closed" || b.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped {
				t.Fatalf("bead %s = status %q outcome %q, want closed with %s", id, b.Status, b.Metadata[beadmeta.OutcomeMetadataKey], beadmeta.OutcomeSkipped)
			}
		}
	})
}

// TestRecoverKeyedRootsClosesFencedStragglersUnderClosedRoot (#6179 AC-8): a
// closed root whose member was left open and fenced gets that member closed as
// abandoned (a wisp-tier member included), while the root itself, and a
// closed root with no fenced member, get no write.
func TestRecoverKeyedRootsClosesFencedStragglersUnderClosedRoot(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fenceStep  bool
		wantClosed bool
	}{
		{name: "open fenced member", fenceStep: true, wantClosed: true},
		{name: "no fenced member", fenceStep: false, wantClosed: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newUnfinishedChain(t)
			var wispID string
			if tc.fenceStep {
				beadstest.FenceAsUnfinishedInstantiation(t, c.store, c.stepID)
				wisp, err := c.store.Create(beads.Bead{Title: "wisp step", Type: "task", Ephemeral: true, Metadata: map[string]string{
					beadmeta.RootBeadIDMetadataKey: c.rootID,
				}})
				if err != nil {
					t.Fatal(err)
				}
				beadstest.FenceAsUnfinishedInstantiation(t, c.store, wisp.ID)
				wispID = wisp.ID
			}
			if err := c.store.Close(c.rootID); err != nil {
				t.Fatal(err)
			}
			rootBefore, stepBefore := c.get(t, c.rootID), c.get(t, c.stepID)

			if err := c.recover(); err != nil {
				t.Fatalf("RecoverKeyedRoots: %v", err)
			}
			if got := c.get(t, c.rootID); !reflect.DeepEqual(got, rootBefore) {
				t.Fatalf("closed root was written:\n got  %+v\n want %+v", got, rootBefore)
			}
			step := c.get(t, c.stepID)
			if !tc.wantClosed {
				if !reflect.DeepEqual(step, stepBefore) {
					t.Fatalf("unfenced member was written:\n got  %+v\n want %+v", step, stepBefore)
				}
				return
			}
			for _, id := range []string{c.stepID, wispID} {
				member := c.get(t, id)
				if member.Status != "closed" ||
					member.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped ||
					member.Metadata[beadmeta.FailureReasonMetadataKey] != InstantiationAbandonedReason {
					t.Fatalf("fenced member %s (ephemeral=%t) = status %q metadata %v, want closed skipped with %s", id, member.Ephemeral, member.Status, member.Metadata, InstantiationAbandonedReason)
				}
			}
		})
	}
}
