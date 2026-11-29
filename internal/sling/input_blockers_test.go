package sling

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

// Issue #9535: a graph.v2 workflow slung --on an input bead waits for the
// input's open blockers. Its step beads are created with the input's
// ready-blocking edges (single-store) or with edges to cross-store gates
// mirroring them (split city), so no step is claimable while the input is not.

// writeParallelEntryGraphV2Formula writes "graph-pair": two entry steps with no
// prerequisite and a third that needs the first.
func writeParallelEntryGraphV2Formula(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "graph-pair.toml"), []byte(`
formula = "graph-pair"
version = 2
contract = "graph.v2"

[[steps]]
id = "left"
title = "Left entry"

[[steps]]
id = "right"
title = "Right entry"

[[steps]]
id = "after"
title = "After left"
needs = ["left"]
`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func createBead(t *testing.T, store beads.Store, title, typ string) beads.Bead {
	t.Helper()
	b, err := store.Create(beads.Bead{Title: title, Type: typ, Status: "open"})
	if err != nil {
		t.Fatalf("creating %s: %v", title, err)
	}
	return b
}

func addDep(t *testing.T, store beads.Store, from, to, depType string) {
	t.Helper()
	if err := store.DepAdd(from, to, depType); err != nil {
		t.Fatalf("DepAdd(%s -> %s, %s): %v", from, to, depType, err)
	}
}

// readyWorkflowBeads returns the beads of workflow rootID in store's Ready().
func readyWorkflowBeads(t *testing.T, store beads.Store, rootID string) []beads.Bead {
	t.Helper()
	ready, err := store.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	var out []beads.Bead
	for _, b := range ready {
		if b.ID == rootID || b.Metadata[beadmeta.RootBeadIDMetadataKey] == rootID {
			out = append(out, b)
		}
	}
	return out
}

func assertNoWorkflowBeadReady(t *testing.T, store beads.Store, rootID, why string) {
	t.Helper()
	for _, b := range readyWorkflowBeads(t, store, rootID) {
		t.Errorf("workflow %s bead %s (%q, step_ref=%q) is Ready while %s", rootID, b.ID, b.Title, b.Metadata["gc.step_ref"], why)
	}
}

func slingOnGraphWork(t *testing.T, deps SlingDeps, inputID string) SlingResult {
	t.Helper()
	res, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: inputID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling --on graph-work: %v", err)
	}
	if res.WorkflowID == "" {
		t.Fatal("WorkflowID empty, want a graph.v2 root")
	}
	return res
}

// singleStoreGraphConfig enables graph.v2 for the test (once per test: the
// flag's lock is not reentrant) and serves both test formulas.
func singleStoreGraphConfig(t *testing.T) *config.City {
	t.Helper()
	dir := writeInitiatorGraphV2Formula(t)
	writeParallelEntryGraphV2Formula(t, dir)
	return graphV2SlingTestConfig(t, dir)
}

// singleStoreDepsFor is a single-store city over its own fresh store.
func singleStoreDepsFor(t *testing.T, cfg *config.City) SlingDeps {
	t.Helper()
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.CityPath = t.TempDir()
	return deps
}

func singleStoreGraphDeps(t *testing.T) SlingDeps {
	t.Helper()
	return singleStoreDepsFor(t, singleStoreGraphConfig(t))
}

// TestOnFormulaGraphV2EntryStepWaitsForInputGate covers AC-1: an input held
// by an open bead-type gate (the shape `bd gate create --type bead --await-id
// P --blocks I` writes) does not make any step of the slung workflow Ready.
func TestOnFormulaGraphV2EntryStepWaitsForInputGate(t *testing.T) {
	deps := singleStoreGraphDeps(t)
	store := beads.Store(deps.Store)
	prereq := createBead(t, store, "prerequisite", "task")
	gate := createBead(t, store, "await "+prereq.ID, "gate")
	input := createBead(t, store, "input", "task")
	addDep(t, store, input.ID, gate.ID, "blocks")

	res := slingOnGraphWork(t, deps, input.ID)

	assertNoWorkflowBeadReady(t, store, res.WorkflowID, "gate "+gate.ID+" holding input "+input.ID+" is open")
}
