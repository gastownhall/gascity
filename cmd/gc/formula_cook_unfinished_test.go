package main

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// fenceCookChainAsKilledClient rewrites a live bead into the state
// molecule.Instantiate leaves before its activation loop reaches it.
func fenceCookChainAsKilledClient(t *testing.T, store beads.Store, id string) {
	t.Helper()
	b, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	meta := map[string]string{beadmeta.InstantiatingMetadataKey: "true"}
	update := beads.UpdateOpts{Metadata: meta}
	if !beads.IsReadyExcludedBead(b) {
		typ := b.Type
		if typ == "" {
			typ = "task"
		}
		meta[beadmeta.DeferredTypeMetadataKey] = typ
		gate := "gate"
		update.Type = &gate
	}
	if b.Assignee != "" {
		meta[beadmeta.DeferredAssigneeMetadataKey] = b.Assignee
		empty := ""
		update.Assignee = &empty
	}
	if v := b.Metadata[beadmeta.RoutedToMetadataKey]; v != "" {
		meta[beadmeta.DeferredRoutedToMetadataKey] = v
		meta[beadmeta.RoutedToMetadataKey] = ""
	}
	if err := store.Update(id, update); err != nil {
		t.Fatal(err)
	}
}

func cookChainMembers(t *testing.T, store beads.Store, rootID string) []beads.Bead {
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
		t.Fatalf("root %s has no step beads", rootID)
	}
	return out
}

// TestFormulaCookAttachNeverWiresToUnfinishedChain (#6179 AC-3): a re-cook
// under the same graph root key retires a chain whose root is still fenced and
// wires the attach bead to a fresh chain, and resumes a chain whose root was
// activated over fenced steps and wires to the original.
func TestFormulaCookAttachNeverWiresToUnfinishedChain(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fenceRoot   bool
		wantResumed bool
	}{
		{name: "root fenced", fenceRoot: true, wantResumed: false},
		{name: "root activated over fenced steps", fenceRoot: false, wantResumed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir := oneShotCookCity(t)
			seedCLIStorageRoutes(t, cityDir, nil)
			work, err := openStoreAtForCity(cityDir, cityDir)
			if err != nil {
				t.Fatalf("open work store: %v", err)
			}
			// A convoy target gives both cooks the same graph root key.
			target, err := work.Create(beads.Bead{Title: "attach target", Type: "convoy"})
			if err != nil {
				t.Fatalf("create attach bead: %v", err)
			}
			first := cookFormula(t, "graph-work", "--attach", target.ID)
			members := cookChainMembers(t, work, first.RootID)
			if tc.fenceRoot {
				fenceCookChainAsKilledClient(t, work, first.RootID)
			}
			for _, m := range members {
				fenceCookChainAsKilledClient(t, work, m.ID)
			}

			second := cookFormula(t, "graph-work", "--attach", target.ID)

			if tc.wantResumed && second.RootID != first.RootID {
				t.Fatalf("re-cook wired root %s, want the resumed original %s", second.RootID, first.RootID)
			}
			if !tc.wantResumed && second.RootID == first.RootID {
				t.Fatalf("re-cook wired the attach bead to fenced root %s", first.RootID)
			}
			deps, err := work.DepList(target.ID, "down")
			if err != nil {
				t.Fatalf("DepList(%s): %v", target.ID, err)
			}
			wiredToSecond := false
			for _, dep := range deps {
				if dep.Type != "blocks" {
					continue
				}
				if dep.DependsOnID == second.RootID {
					wiredToSecond = true
				}
				root, err := work.Get(dep.DependsOnID)
				if err != nil {
					t.Fatal(err)
				}
				if root.Status == "closed" {
					continue
				}
				if root.Metadata[beadmeta.InstantiatingMetadataKey] != "" {
					t.Fatalf("attach bead blocks on open root %s that is still fenced", root.ID)
				}
				for _, m := range cookChainMembers(t, work, root.ID) {
					if m.Status != "closed" && m.Metadata[beadmeta.InstantiatingMetadataKey] != "" {
						t.Fatalf("attach bead blocks on root %s whose step %s is still fenced", root.ID, m.ID)
					}
				}
			}
			if !wiredToSecond {
				t.Fatalf("attach bead %s deps = %+v, want a blocks dep on root %s", target.ID, deps, second.RootID)
			}
		})
	}
}
