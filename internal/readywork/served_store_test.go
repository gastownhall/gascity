package readywork

import (
	"context"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
	beadslib "github.com/steveyegge/beads"
)

func beadIDsOf(rows []beads.Bead) []string {
	out := make([]string, 0, len(rows))
	for _, b := range rows {
		out = append(out, b.ID)
	}
	return out
}

// On a split city whose work store is a served backend (listing and ready rows
// carry no edges) and whose graph binding is SQLite, a work bead with an open
// blocks edge onto a binding step is neither served by `gc ready` (Read) nor
// counted by the controller's demand gate (LegGate), whether the city leg is
// the raw native store or the cache production wraps it in.
func TestServedStoreCrossStoreGateHoldsTheDependent(t *testing.T) {
	for _, cached := range []bool{false, true} {
		name := "raw-native-leg"
		if cached {
			name = "caching-store-leg"
		}
		t.Run(name, func(t *testing.T) {
			binding := sqliteBinding(t)
			step := mustCreate(t, binding, beads.Bead{Title: "graph step", Type: "task"})

			cell := splittest.NewServedCell()
			cell.Add("bc-1", "dependent of the graph step", beadslib.StatusOpen, "")
			cell.Add("bc-2", "clean", beadslib.StatusOpen, "")
			cell.Dep("bc-1", step.ID, beadslib.DepBlocks)
			native := splittest.OpenServedStore(t, cell)

			var city beads.Store = native
			if cached {
				cache := beads.NewCachingStoreForTest(native, nil)
				if err := cache.Prime(context.Background()); err != nil {
					t.Fatalf("Prime: %v", err)
				}
				city = cache
			}
			legs := splitLegsOver(city, binding)

			got := readyIDs(t, legs, Query{})
			if slices.Contains(got, "bc-1") {
				t.Errorf("Read (gc ready) = %v serves bc-1 while its blocker %s is open in the graph binding", got, step.ID)
			}
			if !slices.Contains(got, "bc-2") {
				t.Errorf("Read (gc ready) = %v dropped the clean row bc-2", got)
			}

			snapshot, err := city.Ready()
			if err != nil {
				t.Fatalf("city Ready: %v", err)
			}
			if countID(snapshot, "bc-1") != 1 {
				t.Fatalf("precondition: the store's own ready snapshot %v should serve bc-1 (a target it does not hold never blocks there)", beadIDsOf(snapshot))
			}
			gated, err := NewLegGate(legs, beads.ReadyQuery{TierMode: beads.TierBoth}).Gate(context.Background(), 0, snapshot)
			if err != nil {
				t.Fatalf("Gate: %v", err)
			}
			if countID(gated, "bc-1") != 0 {
				t.Errorf("LegGate.Gate (controller demand) = %v counts bc-1 while its blocker %s is open in the graph binding", beadIDsOf(gated), step.ID)
			}

			closeBead(t, binding, step.ID)
			if got := readyIDs(t, legs, Query{}); !slices.Contains(got, "bc-1") {
				t.Errorf("Read after %s closed = %v, want bc-1 served", step.ID, got)
			}
		})
	}
}
