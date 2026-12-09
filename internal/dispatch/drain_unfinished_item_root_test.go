package dispatch

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formulatest"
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
			formulatest.EnableV2ForTest(t)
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
