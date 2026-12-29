package readywork

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
	beadslib "github.com/steveyegge/beads"
)

// servedReadyCell holds n open work beads: bc-1 blocks on graph step a and bc-2
// waits for graph step b, both held open in the binding; the rest are clean.
func servedReadyCell(n int, a, b string) *splittest.ServedCell {
	cell := splittest.NewServedCell()
	for i := 1; i <= n; i++ {
		cell.Add(fmt.Sprintf("bc-%d", i), "work", beadslib.StatusOpen, "")
	}
	cell.Dep("bc-1", a, beadslib.DepBlocks)
	cell.Dep("bc-2", b, beadslib.DependencyType("waits-for"))
	return cell
}

// The store's Ready reads every candidate's edges for its work-outcome check,
// one request per 100 candidates, and its rows carry them. The cross-store gate
// judges those rows by those edges and reads none of them again: on every path
// that gates a served leg's ready rows, the only edge reads are the Ready's
// own, and both cross-store dependents stay held.
func TestServedStoreGateReadsNoReadyCandidateEdgeTwice(t *testing.T) {
	const n = 230 // three edge-read chunks of at most 100 candidates
	wantEdgeReads := (n + 99) / 100
	paths := map[string]func(t *testing.T, city beads.Store, legs []Leg) []string{
		"gc ready": func(t *testing.T, _ beads.Store, legs []Leg) []string {
			return readyIDs(t, legs, Query{})
		},
		"demand live snapshot": func(t *testing.T, city beads.Store, legs []Leg) []string {
			rows, err := beads.LiveFor(city).Ready(beads.ReadyQuery{TierMode: beads.TierBoth})
			if err != nil {
				t.Fatalf("live Ready: %v", err)
			}
			gated, err := NewLegGate(legs, beads.ReadyQuery{TierMode: beads.TierBoth}).Gate(context.Background(), 0, rows)
			if err != nil {
				t.Fatalf("Gate: %v", err)
			}
			return beadIDsOf(gated)
		},
		"api ready": func(t *testing.T, city beads.Store, legs []Leg) []string {
			rows, err := beads.ReadyPreferCache(city, beads.ReadyQuery{TierMode: beads.TierBoth})
			if err != nil {
				t.Fatalf("ReadyPreferCache: %v", err)
			}
			gated, err := NewLegGate(legs, beads.ReadyQuery{TierMode: beads.TierBoth}).Gate(context.Background(), 0, rows)
			if err != nil {
				t.Fatalf("Gate: %v", err)
			}
			return beadIDsOf(gated)
		},
	}
	for name, read := range paths {
		t.Run(name, func(t *testing.T) {
			binding := sqliteBinding(t)
			a := mustCreate(t, binding, beads.Bead{Title: "graph step a", Type: "task"})
			b := mustCreate(t, binding, beads.Bead{Title: "graph step b", Type: "task"})
			cell := servedReadyCell(n, a.ID, b.ID)
			cache := beads.NewCachingStoreForTest(splittest.OpenServedStore(t, cell), nil)
			if err := cache.Prime(context.Background()); err != nil {
				t.Fatalf("Prime: %v", err)
			}
			legs := splitLegsOver(cache, binding)

			mark := len(cell.Requests())
			got := read(t, cache, legs)
			sent := cell.Requests()[mark:]
			if edgeReads := splittest.Count(sent, "/v0/beads/dependencies"); edgeReads != wantEdgeReads {
				t.Errorf("%s sent %d edge reads for %d ready candidates, want the Ready's own %d", name, edgeReads, n, wantEdgeReads)
			}
			for _, held := range []string{"bc-1", "bc-2"} {
				if slices.Contains(got, held) {
					t.Errorf("%s serves %s while its blocker in the graph binding is open", name, held)
				}
			}
			work := 0
			for _, id := range got {
				if strings.HasPrefix(id, "bc-") {
					work++
				}
			}
			if work != n-2 {
				t.Errorf("%s served %d work rows, want the %d clean ones", name, work, n-2)
			}
		})
	}
}
