package dispatch

import (
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/molecule"
)

// drainItemRootMembers returns the item root's own step beads.
func drainItemRootMembers(t *testing.T, store beads.Store, rootID string) []beads.Bead {
	t.Helper()
	members, err := store.ListByMetadata(map[string]string{beadmeta.RootBeadIDMetadataKey: rootID}, 0, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		t.Fatal(err)
	}
	var out []beads.Bead
	for _, m := range members {
		if m.ID != rootID {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		t.Fatalf("item root %s has no step beads", rootID)
	}
	return out
}

// TestProcessDrainReplayRecoversUnfinishedItemRoot (#6179 AC-4): a drain
// replay whose row key matches an item root a killed client left fenced
// retires a fenced-root chain and records a fresh item root, and resumes a
// chain whose root was activated over fenced steps and records that root.
func TestProcessDrainReplayRecoversUnfinishedItemRoot(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fenceRoot   bool
		wantResumed bool
	}{
		{name: "root fenced", fenceRoot: true, wantResumed: false},
		{name: "root activated over fenced steps", fenceRoot: false, wantResumed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDrainItemFormula(t, dir)
			store, drain := seedDrainWorkflow(t)

			if _, err := ProcessControl(beadstest.Graph(store), drain, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
				t.Fatalf("ProcessControl(drain expand): %v", err)
			}
			drain = mustGetBead(t, store, drain.ID)
			manifest := mustDrainManifest(t, drain)
			unfinishedRootID := manifest.Rows[0].ItemRootID
			members := drainItemRootMembers(t, store, unfinishedRootID)
			if tc.fenceRoot {
				beadstest.FenceAsUnfinishedInstantiation(t, store, unfinishedRootID)
			}
			for _, m := range members {
				beadstest.FenceAsUnfinishedInstantiation(t, store, m.ID)
			}
			manifest.Rows[0].ItemRootID = ""
			manifest.Rows[0].Status = "unit-created"
			if err := persistDrainManifest(beadstest.Graph(store), drain.ID, manifest, map[string]string{"gc.drain_state": "expanding"}); err != nil {
				t.Fatalf("persist rewound manifest: %v", err)
			}

			if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil {
				t.Fatalf("ProcessControl(drain replay): %v", err)
			}
			replayed := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
			got := replayed.Rows[0].ItemRootID
			if tc.wantResumed {
				if got != unfinishedRootID {
					t.Fatalf("replayed item root = %q, want resumed root %q", got, unfinishedRootID)
				}
			} else {
				if got == "" || got == unfinishedRootID {
					t.Fatalf("replayed item root = %q, want a fresh root distinct from fenced %q", got, unfinishedRootID)
				}
				old := mustGetBead(t, store, unfinishedRootID)
				if old.Status != "closed" || old.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" || old.Metadata[beadmeta.FailureReasonMetadataKey] != molecule.InstantiationAbandonedReason {
					t.Fatalf("fenced item root %s = status %q molecule_failed %q failure_reason %q, want closed, true, %s", old.ID, old.Status, old.Metadata[beadmeta.MoleculeFailedMetadataKey], old.Metadata[beadmeta.FailureReasonMetadataKey], molecule.InstantiationAbandonedReason)
				}
			}
			recorded := mustGetBead(t, store, got)
			if recorded.Metadata[beadmeta.InstantiatingMetadataKey] != "" {
				t.Fatalf("recorded item root %s is still fenced", got)
			}
			for _, m := range drainItemRootMembers(t, store, got) {
				if m.Status != "closed" && m.Metadata[beadmeta.InstantiatingMetadataKey] != "" {
					t.Fatalf("recorded item root %s has step %s still fenced", got, m.ID)
				}
			}
		})
	}
}

// itemRootRaceStore stands in for a second drain processor in another
// process: right after the first item root's first step is created, it runs
// that processor's same-key recovery pass, which finds the item root still
// fenced and retires it while this processor is minting it.
type itemRootRaceStore struct {
	*beads.MemStore
	itemRootKey string
	ran         bool
	passErr     error
}

func (s *itemRootRaceStore) Create(b beads.Bead) (beads.Bead, error) {
	created, err := s.MemStore.Create(b)
	if err != nil || s.ran {
		return created, err
	}
	if s.itemRootKey == "" {
		s.itemRootKey = created.Metadata[beadmeta.ItemRootKeyMetadataKey]
		return created, nil
	}
	s.ran = true
	s.passErr = molecule.RecoverKeyedRoots(beadstest.GraphMolecule(s.MemStore), beadmeta.ItemRootKeyMetadataKey, s.itemRootKey, beads.WithBothTiers)
	return created, nil
}

// TestProcessDrainReentersWhenAnotherProcessorRetiresItsItemRootMidMint: a
// drain whose item-root mint loses its root to another processor's recovery
// pass stays pending instead of failing, leaves no live work under the
// retired root, and records a fresh, activated item root on its next pass.
func TestProcessDrainReentersWhenAnotherProcessorRetiresItsItemRootMidMint(t *testing.T) {
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	store, drain := seedDrainWorkflow(t)
	race := &itemRootRaceStore{MemStore: store}

	_, err := ProcessControl(beadstest.Graph(race), drain, ProcessOptions{Work: beadstest.Work(race), FormulaSearchPaths: []string{dir}})
	if !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(drain expand, item root retired mid-mint) error = %v, want ErrControlPending", err)
	}
	if !race.ran || race.passErr != nil {
		t.Fatalf("the other processor's recovery pass ran=%t err=%v, want one clean pass", race.ran, race.passErr)
	}
	if got := mustGetBead(t, store, drain.ID); got.Status == "closed" || got.Metadata[beadmeta.FinalDispositionMetadataKey] != "" {
		t.Fatalf("drain %s = status %q disposition %q, want it open and pending", got.ID, got.Status, got.Metadata[beadmeta.FinalDispositionMetadataKey])
	}
	retired, err := store.ListByMetadata(map[string]string{beadmeta.ItemRootKeyMetadataKey: race.itemRootKey}, 0, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		t.Fatal(err)
	}
	if len(retired) != 1 {
		t.Fatalf("item roots under %s after the lost mint = %d, want the one retired root", race.itemRootKey, len(retired))
	}
	retiredRoot := retired[0]
	if retiredRoot.Status != "closed" || retiredRoot.Metadata[beadmeta.FailureReasonMetadataKey] != molecule.InstantiationAbandonedReason {
		t.Fatalf("retired item root %s = status %q failure_reason %q, want closed and %s", retiredRoot.ID, retiredRoot.Status, retiredRoot.Metadata[beadmeta.FailureReasonMetadataKey], molecule.InstantiationAbandonedReason)
	}
	for _, m := range drainItemRootMembers(t, store, retiredRoot.ID) {
		if m.Status != "closed" {
			t.Fatalf("step %s of retired item root %s = status %q type %q assignee %q, want closed", m.ID, retiredRoot.ID, m.Status, m.Type, m.Assignee)
		}
	}

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, drain.ID), ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}); err != nil && !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(drain re-entry): %v", err)
	}
	manifest := mustDrainManifest(t, mustGetBead(t, store, drain.ID))
	var fresh beads.Bead
	for _, row := range manifest.Rows {
		if row.ItemRootKey == race.itemRootKey {
			fresh = mustGetBead(t, store, row.ItemRootID)
		}
	}
	if fresh.ID == "" || fresh.ID == retiredRoot.ID {
		t.Fatalf("re-entry recorded item root %q for %s, want a fresh root distinct from retired %s", fresh.ID, race.itemRootKey, retiredRoot.ID)
	}
	if fresh.Status == "closed" || fresh.Metadata[beadmeta.InstantiatingMetadataKey] != "" {
		t.Fatalf("fresh item root %s = status %q fence %q, want open and activated", fresh.ID, fresh.Status, fresh.Metadata[beadmeta.InstantiatingMetadataKey])
	}
	for _, m := range drainItemRootMembers(t, store, fresh.ID) {
		if m.Metadata[beadmeta.InstantiatingMetadataKey] != "" {
			t.Fatalf("fresh item root %s has step %s still fenced", fresh.ID, m.ID)
		}
	}
}
