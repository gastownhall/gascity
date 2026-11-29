package sling

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/dispatch"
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

func closeBead(t *testing.T, store beads.Store, id string) {
	t.Helper()
	if err := store.Close(id); err != nil {
		t.Fatalf("closing %s: %v", id, err)
	}
}

// workflowSteps returns the non-root step beads of workflow rootID in store,
// excluding the cross-store gates that carry its root.
func workflowSteps(t *testing.T, store beads.Store, rootID string) []beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{
		Metadata:      map[string]string{beadmeta.RootBeadIDMetadataKey: rootID},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		t.Fatalf("listing workflow %s: %v", rootID, err)
	}
	var steps []beads.Bead
	for _, b := range all {
		if b.ID == rootID || slices.Contains(b.Labels, dispatch.CrossStoreGateLabel) {
			continue
		}
		steps = append(steps, b)
	}
	if len(steps) == 0 {
		t.Fatalf("workflow %s has no step beads; the assertions would pass vacuously", rootID)
	}
	return steps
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

// readyEntryStep returns the one Ready bead of workflow rootID titled title.
func readyEntryStep(t *testing.T, store beads.Store, rootID, title string) beads.Bead {
	t.Helper()
	for _, b := range readyWorkflowBeads(t, store, rootID) {
		if b.Title == title {
			return b
		}
	}
	t.Fatalf("entry step %q of workflow %s is not Ready", title, rootID)
	return beads.Bead{}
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

// TestOnFormulaGraphV2EntryStepReadyWhenInputGateCloses covers AC-2: once the
// input's gate closes, the entry step is Ready and routed exactly as an
// ungated launch routes it.
func TestOnFormulaGraphV2EntryStepReadyWhenInputGateCloses(t *testing.T) {
	cfg := singleStoreGraphConfig(t)
	control := singleStoreDepsFor(t, cfg)
	ungated := createBead(t, control.Store, "ungated input", "task")
	controlRes := slingOnGraphWork(t, control, ungated.ID)
	want := readyEntryStep(t, control.Store, controlRes.WorkflowID, "Do work")

	deps := singleStoreDepsFor(t, cfg)
	store := beads.Store(deps.Store)
	prereq := createBead(t, store, "prerequisite", "task")
	gate := createBead(t, store, "await "+prereq.ID, "gate")
	input := createBead(t, store, "input", "task")
	addDep(t, store, input.ID, gate.ID, "blocks")
	res := slingOnGraphWork(t, deps, input.ID)
	assertNoWorkflowBeadReady(t, store, res.WorkflowID, "gate "+gate.ID+" is open")

	closeBead(t, store, prereq.ID)
	closeBead(t, store, gate.ID)

	got := readyEntryStep(t, store, res.WorkflowID, "Do work")
	if got.Metadata[beadmeta.RoutedToMetadataKey] != want.Metadata[beadmeta.RoutedToMetadataKey] {
		t.Errorf("released entry step %s routed to %q, want %q (as the ungated launch routes it)", got.ID, got.Metadata[beadmeta.RoutedToMetadataKey], want.Metadata[beadmeta.RoutedToMetadataKey])
	}
	if got.Assignee != want.Assignee {
		t.Errorf("released entry step %s assignee %q, want %q (as the ungated launch)", got.ID, got.Assignee, want.Assignee)
	}
	if got.Metadata[beadmeta.RoutedToMetadataKey] == "" {
		t.Errorf("released entry step %s carries no %s", got.ID, beadmeta.RoutedToMetadataKey)
	}
}

// TestOnFormulaGraphV2StepsWaitForInputPlainBlocker covers AC-3: a plain
// blocks edge to an open work bead holds every non-root step, including both
// entries of a parallel-entry formula, until the blocker closes.
func TestOnFormulaGraphV2StepsWaitForInputPlainBlocker(t *testing.T) {
	for _, tc := range []struct {
		formula string
		entry   string
	}{
		{formula: "graph-work", entry: "Do work"},
		{formula: "graph-pair", entry: "Right entry"},
	} {
		t.Run(tc.formula, func(t *testing.T) {
			deps := singleStoreGraphDeps(t)
			store := beads.Store(deps.Store)
			blocker := createBead(t, store, "upstream work", "task")
			input := createBead(t, store, "input", "task")
			addDep(t, store, input.ID, blocker.ID, "blocks")

			res, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: input.ID, OnFormula: tc.formula}, deps, deps.Store)
			if err != nil {
				t.Fatalf("DoSling --on %s: %v", tc.formula, err)
			}
			assertNoWorkflowBeadReady(t, store, res.WorkflowID, "blocker "+blocker.ID+" is open")

			closeBead(t, store, blocker.ID)
			readyEntryStep(t, store, res.WorkflowID, tc.entry)
		})
	}
}

// TestOnFormulaGraphV2UnblockedInputStartsReady covers AC-4: non-blocking
// dependencies of the input neither hold the workflow nor are copied onto it.
func TestOnFormulaGraphV2UnblockedInputStartsReady(t *testing.T) {
	deps := singleStoreGraphDeps(t)
	store := beads.Store(deps.Store)
	related := createBead(t, store, "related work", "task")
	input := createBead(t, store, "input", "task")
	addDep(t, store, input.ID, related.ID, "related")

	res := slingOnGraphWork(t, deps, input.ID)

	readyEntryStep(t, store, res.WorkflowID, "Do work")
	for _, step := range workflowSteps(t, store, res.WorkflowID) {
		edges, err := store.DepList(step.ID, "down")
		if err != nil {
			t.Fatalf("DepList(%s): %v", step.ID, err)
		}
		for _, e := range edges {
			if e.DependsOnID == related.ID {
				t.Errorf("step %s carries a %s edge to the input's non-blocking dependency %s", step.ID, e.Type, related.ID)
			}
		}
	}
}
