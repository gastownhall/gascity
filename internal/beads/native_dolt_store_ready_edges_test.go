package beads_test

import (
	"slices"
	"testing"

	beadslib "github.com/steveyegge/beads"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
)

// readyEdgesCell holds ready candidates with an edge of every type gc reads,
// onto targets the cell does and does not hold.
func readyEdgesCell() *splittest.ServedCell {
	cell := splittest.NewServedCell()
	for _, id := range []string{"bc-1", "bc-2", "bc-3", "bc-4", "bc-5"} {
		cell.Add(id, "candidate", beadslib.StatusOpen, "")
	}
	cell.Add("bc-9", "closed parent", beadslib.StatusClosed, "")
	cell.Dep("bc-1", "gcg-7", beadslib.DepBlocks)                            // a target another store holds
	cell.Dep("bc-2", "gcg-8", beadslib.DependencyType("waits-for"))          // not judged by the cell's readiness
	cell.Dep("bc-3", "gcg-9", beadslib.DependencyType("conditional-blocks")) // a target the cell does not hold
	cell.Dep("bc-4", "bc-9", beadslib.DepParentChild)
	cell.Dep("bc-4", "external:other:capability", beadslib.DepBlocks)
	cell.Dep("bc-5", "bc-2", beadslib.DependencyType("related"))
	return cell
}

// Every row a native store's Ready returns carries the edges its work-outcome
// check read for it, every type, and vouches for them: the set its dependency
// read returns. On a served store, whose ready rows carry none, that is the only
// edge set the row has.
func TestNativeDoltStoreReadyRowsCarryTheEdgesTheirCheckRead(t *testing.T) {
	cell := readyEdgesCell()
	store := splittest.OpenServedStore(t, cell)
	reads := map[string]func() ([]beads.Bead, error){
		"Ready": func() ([]beads.Bead, error) { return store.Ready() },
		"ReadyOrdered": func() ([]beads.Bead, error) {
			rows, _, err := store.ReadyOrdered(beads.ReadyQuery{Limit: 10}, beads.ReadyOrderCanonical)
			return rows, err
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			rows, err := read()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if len(rows) != 5 {
				t.Fatalf("%s served %v, want the five candidates", name, sortedIDs(rows))
			}
			for _, row := range rows {
				if !row.DependenciesComplete {
					t.Errorf("%s row %s does not vouch for its edges", name, row.ID)
				}
				live, err := store.DepList(row.ID, "down")
				if err != nil {
					t.Fatalf("DepList(%s): %v", row.ID, err)
				}
				if got, want := depTargetsOf(row.Dependencies), depTargetsOf(live); !slices.Equal(got, want) {
					t.Errorf("%s row %s carries %v, its dependency read holds %v", name, row.ID, got, want)
				}
			}
		})
	}
}

// A candidate the edge read reports missing was removed between the ready read
// and the edge read. Its row keeps what it carried and does not vouch for it.
func TestNativeDoltStoreReadyRowMissingFromTheEdgeReadDoesNotVouch(t *testing.T) {
	cell := readyEdgesCell()
	cell.MissFromEdgeRead("bc-1")
	rows, err := splittest.OpenServedStore(t, cell).Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	for _, row := range rows {
		if row.ID == "bc-1" && row.DependenciesComplete {
			t.Fatalf("bc-1, missing from the edge read, vouches for %v", depTargetsOf(row.Dependencies))
		}
		if row.ID != "bc-1" && !row.DependenciesComplete {
			t.Errorf("%s does not vouch for its edges", row.ID)
		}
	}
}

// The Ready rows of every native store state the edges its dependency read
// holds, on every lane: over the library's own engines, over the in-memory
// fixture, and over a served backend whose listing rows carry none.
func TestNativeDoltStoreReadyRowsStateTheirDependencyRead(t *testing.T) {
	stores := map[string]func(t *testing.T) beads.Store{
		"native over the library's embedded engine": func(t *testing.T) beads.Store {
			return splittest.NewNativeWorkStore(t, "gc")
		},
		"native over the in-memory fixture": func(*testing.T) beads.Store {
			return beads.NewNativeDoltStoreForConformance()
		},
	}
	for name, open := range stores {
		t.Run(name, func(t *testing.T) {
			store := open(t)
			seedEdgeGraph(t, store)
			ready, err := store.Ready()
			if err != nil {
				t.Fatalf("Ready: %v", err)
			}
			assertRowsStateTheirDependencyRead(t, store, "Ready", ready)
		})
	}
	t.Run("native over a served backend", func(t *testing.T) {
		store := splittest.OpenServedStore(t, readyEdgesCell())
		ready, err := store.Ready()
		if err != nil {
			t.Fatalf("Ready: %v", err)
		}
		assertRowsStateTheirDependencyRead(t, store, "Ready", ready)
	})
}
