package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/readywork"
	beadslib "github.com/steveyegge/beads"
)

// The controller's demand evaluation on a split city gates a served work leg's
// ready rows (readyDemandCache.controllerDemandReady): the cache cannot vouch
// for the leg's edges, so the rows are the store's live Ready, which reads each
// candidate's edges once, one request per 100 candidates, for its work-outcome
// check. The gate judges the rows by those edges and reads none of them again,
// and the work bead behind an open binding step is not counted as demand.
func TestControllerDemandGateReadsNoServedEdgeTwice(t *testing.T) {
	const n = 230
	binding := splittest.NewBindingStore(t)
	step, err := binding.Create(beads.Bead{Title: "workflow step", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	cell := splittest.NewServedCell()
	for i := 1; i <= n; i++ {
		cell.Add(fmt.Sprintf("bc-%d", i), "work", beadslib.StatusOpen, "")
	}
	cell.Dep("bc-1", step.ID, beadslib.DepBlocks)
	cfg := &config.City{Workspace: config.Workspace{Name: "served-city"}}
	city := servedCityStore(t, splittest.OpenServedStore(t, cell), "policy-wrapped-caching-store", cfg)
	legs := []readywork.Leg{
		{Label: "city", Store: city},
		{Label: "class:graph", Store: binding, ClassBinding: true, ReservedPrefixes: config.ReservedClassPrefixesFor(config.BeadClassGraph)},
	}

	mark := len(cell.Requests())
	rows, err := newReadyDemandCache().withGateLegs(legs).controllerDemandReady(city, "city")
	if err != nil {
		t.Fatalf("controllerDemandReady: %v", err)
	}
	sent := cell.Requests()[mark:]
	if got, want := splittest.Count(sent, "/v0/beads/dependencies"), (n+99)/100; got != want {
		t.Errorf("one demand evaluation sent %d edge reads for %d ready candidates, want the Ready's own %d", got, n, want)
	}
	ids := beadIDsOf(rows)
	if slices.Contains(ids, "bc-1") {
		t.Errorf("demand counts bc-1 while its blocker %s is open in the binding", step.ID)
	}
	if len(ids) != n-1 {
		t.Errorf("demand counted %d rows, want the %d clean ones", len(ids), n-1)
	}
}
