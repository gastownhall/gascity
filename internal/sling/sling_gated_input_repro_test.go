package sling

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
)

// Issue #9535: slinging a graph.v2 formula onto an input bead that is held by
// an open blocking gate must not make the workflow's entry step Ready while the
// gate is still open.
func TestSlingOnGraphV2GatedInputKeepsEntryStepOutOfReady(t *testing.T) {
	cfg := graphV2SlingTestConfig(t, writeInitiatorGraphV2Formula(t))
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.CityPath = t.TempDir()
	graph := beads.Store(deps.GraphStore)

	prereq, err := deps.Store.Create(beads.Bead{Title: "prerequisite", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	gate, err := deps.Store.Create(beads.Bead{Title: "await " + prereq.ID, Type: "gate", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	input, err := deps.Store.Create(beads.Bead{Title: "input", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if err := deps.Store.DepAdd(input.ID, gate.ID, "blocks"); err != nil {
		t.Fatal(err)
	}

	before, err := deps.Store.Ready()
	if err != nil {
		t.Fatalf("Ready before sling: %v", err)
	}
	for _, b := range before {
		if b.ID == input.ID {
			t.Fatalf("precondition: gated input %s is already Ready", input.ID)
		}
	}

	res, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: input.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling --on graph.v2: %v", err)
	}
	if res.WorkflowID == "" {
		t.Fatal("WorkflowID empty, want a graph.v2 root")
	}

	ready, err := graph.Ready()
	if err != nil {
		t.Fatalf("Ready after sling: %v", err)
	}
	for _, b := range ready {
		if b.ID == input.ID {
			t.Errorf("gated input %s became Ready after sling", input.ID)
		}
		if b.ID == res.WorkflowID || b.Metadata["gc.root_bead_id"] == res.WorkflowID {
			t.Errorf("workflow %s bead %s (%q, step_ref=%q) is Ready while gate %s blocking input %s is still open",
				res.WorkflowID, b.ID, b.Title, b.Metadata["gc.step_ref"], gate.ID, input.ID)
		}
	}
}
