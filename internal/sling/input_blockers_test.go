package sling

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/beads/splittest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/molecule"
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

// splitGraphDeps is a split city: the input and its blockers live in the work
// store, the workflow in the graph binding.
func splitGraphDeps(t *testing.T) (SlingDeps, beads.Store, beads.Store) {
	t.Helper()
	deps, work, graph := splitSlingDeps(t, graphV2SlingTestConfig(t, writeInitiatorGraphV2Formula(t)))
	deps.CityPath = t.TempDir()
	return deps, work, graph
}

// TestSplitOnFormulaGraphV2MirrorsInputBlockerAsCrossStoreGate covers AC-5: a
// work-store blocker is mirrored by exactly one open cross-store gate in the
// binding, owned and rooted by the new workflow root; every non-root step has
// a blocks edge to the gate, and no dependency row anywhere in the binding
// names the work bead, which the binding cannot resolve.
func TestSplitOnFormulaGraphV2MirrorsInputBlockerAsCrossStoreGate(t *testing.T) {
	deps, work, graph := splitGraphDeps(t)
	blocker := createBead(t, work, "upstream work", "task")
	input := createBead(t, work, "input", "task")
	addDep(t, work, input.ID, blocker.ID, "blocks")

	res := slingOnGraphWork(t, deps, input.ID)

	allOpen, err := graph.List(beads.ListQuery{Label: dispatch.CrossStoreGateLabel, Status: "open", TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("listing open cross-store gates: %v", err)
	}
	if len(allOpen) != 1 {
		t.Fatalf("binding holds %d open cross-store gate(s), want exactly one for %s", len(allOpen), blocker.ID)
	}
	gate := allOpen[0]
	if got := gate.Metadata[beadmeta.CrossStoreBlockerMetadataKey]; got != blocker.ID {
		t.Errorf("gate %s names blocker %q, want %s", gate.ID, got, blocker.ID)
	}
	if got := gate.Metadata[beadmeta.CrossStoreGateOwnerMetadataKey]; got != res.WorkflowID {
		t.Errorf("gate %s owner = %q, want workflow root %s", gate.ID, got, res.WorkflowID)
	}
	if got := gate.Metadata[beadmeta.RootBeadIDMetadataKey]; got != res.WorkflowID {
		t.Errorf("gate %s %s = %q, want workflow root %s", gate.ID, beadmeta.RootBeadIDMetadataKey, got, res.WorkflowID)
	}
	for _, step := range workflowSteps(t, graph, res.WorkflowID) {
		edges, err := graph.DepList(step.ID, "down")
		if err != nil {
			t.Fatalf("DepList(%s): %v", step.ID, err)
		}
		if !slices.ContainsFunc(edges, func(e beads.Dep) bool { return e.DependsOnID == gate.ID && e.Type == "blocks" }) {
			t.Errorf("step %s (%q) has no blocks edge to cross-store gate %s; edges %+v", step.ID, step.Title, gate.ID, edges)
		}
	}
	all, err := graph.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("listing the binding: %v", err)
	}
	for _, b := range all {
		edges, err := graph.DepList(b.ID, "down")
		if err != nil {
			t.Fatalf("DepList(%s): %v", b.ID, err)
		}
		for _, e := range edges {
			if e.DependsOnID == blocker.ID || e.IssueID == blocker.ID {
				t.Errorf("binding dep row %s(%s) -> %s names work-store blocker %s", e.IssueID, e.Type, e.DependsOnID, blocker.ID)
			}
		}
	}
	assertNoWorkflowBeadReady(t, graph, res.WorkflowID, "work-store blocker "+blocker.ID+" is open")
}

func crossStoreGatesFor(t *testing.T, graph beads.Store, blockerID string) []beads.Bead {
	t.Helper()
	gates, err := graph.List(beads.ListQuery{
		Label:         dispatch.CrossStoreGateLabel,
		Metadata:      map[string]string{beadmeta.CrossStoreBlockerMetadataKey: blockerID},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		t.Fatalf("listing cross-store gates for %s: %v", blockerID, err)
	}
	return gates
}

// workStoreResolver reads every blocker id from the work store, the leg a
// controller's release pass over this two-store city would read.
func workStoreResolver(work beads.Store) dispatch.CrossStoreBlockerResolver {
	return func(ids []string) (dispatch.CrossStoreBlockerResolution, error) {
		resolution := dispatch.CrossStoreBlockerResolution{Copies: make(map[string][]beads.Bead)}
		for _, id := range ids {
			b, err := work.Get(id)
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			if err != nil {
				return dispatch.CrossStoreBlockerResolution{}, err
			}
			resolution.Copies[id] = append(resolution.Copies[id], b)
		}
		return resolution, nil
	}
}

// TestSplitOnFormulaGraphV2GateReleasesWhenBlockerCloses covers AC-6: a
// release pass while the work-store blocker is open releases nothing; once
// the blocker closes, the controller's release pass closes the mirrored gate
// in state released and the entry step enters the binding's Ready.
func TestSplitOnFormulaGraphV2GateReleasesWhenBlockerCloses(t *testing.T) {
	deps, work, graph := splitGraphDeps(t)
	blocker := createBead(t, work, "upstream work", "task")
	input := createBead(t, work, "input", "task")
	addDep(t, work, input.ID, blocker.ID, "blocks")
	res := slingOnGraphWork(t, deps, input.ID)
	assertNoWorkflowBeadReady(t, graph, res.WorkflowID, "work-store blocker "+blocker.ID+" is open")

	report, err := dispatch.ReleaseCrossStoreGates(beadstest.Graph(graph), workStoreResolver(work))
	if err != nil {
		t.Fatalf("release pass with the blocker open: %v", err)
	}
	if len(report.Released) != 0 {
		t.Fatalf("release pass released %v while blocker %s is open", report.Released, blocker.ID)
	}
	assertNoWorkflowBeadReady(t, graph, res.WorkflowID, "work-store blocker "+blocker.ID+" is still open after a release pass")

	closeBead(t, work, blocker.ID)
	report, err = dispatch.ReleaseCrossStoreGates(beadstest.Graph(graph), workStoreResolver(work))
	if err != nil {
		t.Fatalf("release pass after the blocker closed: %v", err)
	}
	if len(report.Released) != 1 {
		t.Fatalf("release pass released %v, want the one mirrored gate", report.Released)
	}

	gates := crossStoreGatesFor(t, graph, blocker.ID)
	if len(gates) != 1 {
		t.Fatalf("binding holds %d cross-store gate(s) for %s, want 1", len(gates), blocker.ID)
	}
	if gates[0].Status != "closed" || gates[0].Metadata[beadmeta.CrossStoreGateStateMetadataKey] != dispatch.CrossStoreGateStateReleased {
		t.Errorf("gate %s status=%q state=%q after its blocker closed, want closed/%s", gates[0].ID, gates[0].Status, gates[0].Metadata[beadmeta.CrossStoreGateStateMetadataKey], dispatch.CrossStoreGateStateReleased)
	}
	readyEntryStep(t, graph, res.WorkflowID, "Do work")
}

// TestSplitOnFormulaGraphV2ReleasedBlockerMintsNoGate covers AC-7: a blocker
// already closed (not closed blocked) needs no gate and holds nothing.
func TestSplitOnFormulaGraphV2ReleasedBlockerMintsNoGate(t *testing.T) {
	deps, work, graph := splitGraphDeps(t)
	blocker := createBead(t, work, "finished upstream work", "task")
	input := createBead(t, work, "input", "task")
	addDep(t, work, input.ID, blocker.ID, "blocks")
	closeBead(t, work, blocker.ID)

	res := slingOnGraphWork(t, deps, input.ID)

	if gates := crossStoreGatesFor(t, graph, blocker.ID); len(gates) != 0 {
		t.Errorf("binding holds %d cross-store gate(s) for already-closed blocker %s, want none", len(gates), blocker.ID)
	}
	readyEntryStep(t, graph, res.WorkflowID, "Do work")
}

// bdJoinWorkStore answers a one-row DepList the way bd's `bd dep list <id>`
// does: it joins each edge onto the bead it names, so an edge whose target
// this store holds no row for is left out. Its batched read returns the raw
// edge records, as bd's records shape does (BdStore.DepListBatch). leaf is
// the store below the strict checks, which the join reads so that probing a
// target held elsewhere is not recorded as a wrong-store read.
type bdJoinWorkStore struct {
	beads.Store
	leaf beads.Store
}

func (s *bdJoinWorkStore) DepList(id, direction string) ([]beads.Dep, error) {
	edges, err := s.Store.DepList(id, direction)
	if err != nil {
		return nil, err
	}
	var joined []beads.Dep
	for _, e := range edges {
		named := e.DependsOnID
		if direction == "up" {
			named = e.IssueID
		}
		if _, err := s.leaf.Get(named); err == nil {
			joined = append(joined, e)
		} else if !errors.Is(err, beads.ErrNotFound) {
			return nil, err
		}
	}
	return joined, nil
}

func (s *bdJoinWorkStore) DepListBatch(ids []string) (map[string][]beads.Dep, error) {
	batch, ok := beads.DepListBatchFor(s.Store)
	if !ok {
		return nil, errorString("wrapped store has no batched dep read")
	}
	return batch.DepListBatch(ids)
}

// TestSplitOnFormulaGraphV2SeesInputBlockersItsWorkStoreHoldsNoRowFor covers
// the blockers a split city's input waits on that its own work store holds no
// row for. On a work store bd serves, the one-row dep read drops exactly those
// edges, so the plan reads the store's raw edge records: a blocker the graph
// store holds is waited on through a blocks edge onto it (by status, as gc's
// split ready judges the input, whatever the edge's type), and an
// "external:<id>" blocker no store holds is mirrored by a cross-store gate.
func TestSplitOnFormulaGraphV2SeesInputBlockersItsWorkStoreHoldsNoRowFor(t *testing.T) {
	for _, tc := range []struct {
		name    string
		depType string
		// graphHeld blocks on a bead the graph store holds; otherwise on an
		// "external:" ref to a bead no store holds.
		graphHeld bool
	}{
		{name: "graph-store blocker", depType: "blocks", graphHeld: true},
		{name: "graph-store waits-for spawner", depType: "waits-for", graphHeld: true},
		{name: "external ref no store holds", depType: "blocks"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps, work, graph := splitGraphDeps(t)
			leaf := work.(*splittest.StrictStore).Store
			deps.Store = beadstest.Work(&bdJoinWorkStore{Store: work, leaf: leaf})
			input := createBead(t, work, "input", "task")
			blockerID, target := "gc-404404", "external:gc-404404"
			if tc.graphHeld {
				held, err := graph.Create(beads.Bead{
					Title:    "upstream workflow step",
					Type:     "task",
					Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "gcg-upstream"},
				})
				if err != nil {
					t.Fatalf("creating the graph-store blocker: %v", err)
				}
				blockerID, target = held.ID, held.ID
			}
			// Written below the strict checks: bd itself records an edge to
			// a bead its database does not hold.
			addDep(t, leaf, input.ID, target, tc.depType)
			if seen, err := deps.Store.DepList(input.ID, "down"); err != nil || len(seen) != 0 {
				t.Fatalf("fixture: one-row DepList(%s) = %+v, %v; want the edge dropped, as bd drops it", input.ID, seen, err)
			}

			res := slingOnGraphWork(t, deps, input.ID)

			gates := crossStoreGatesFor(t, graph, blockerID)
			waitOn := blockerID
			if tc.graphHeld {
				if len(gates) != 0 {
					t.Errorf("binding holds %d cross-store gate(s) for %s, which it holds itself; want none", len(gates), blockerID)
				}
			} else {
				if len(gates) != 1 {
					t.Fatalf("binding holds %d cross-store gate(s) for %s, want exactly one", len(gates), blockerID)
				}
				waitOn = gates[0].ID
			}
			for _, step := range workflowSteps(t, graph, res.WorkflowID) {
				edges, err := graph.DepList(step.ID, "down")
				if err != nil {
					t.Fatalf("DepList(%s): %v", step.ID, err)
				}
				if !slices.ContainsFunc(edges, func(e beads.Dep) bool { return e.DependsOnID == waitOn && e.Type == "blocks" }) {
					t.Errorf("step %s (%q) has no blocks edge to %s; edges %+v", step.ID, step.Title, waitOn, edges)
				}
			}
			assertNoWorkflowBeadReady(t, graph, res.WorkflowID, "input blocker "+target+" is open")
		})
	}
}

// TestSplitOnFormulaGraphV2RefusesInputWaitingForAWorkStoreSpawner covers a
// waits-for edge onto a spawner the input's own work store holds. bd opens
// that wait on the spawner's children, whatever the spawner's own status, and
// a cross-store gate opens only on its blocker's status, so no gate can
// mirror it: the sling is refused before it mints a gate or launches
// anything, for an open spawner whose children closed (bd reads the wait as
// open) and for a closed spawner with an open child (bd still holds it).
func TestSplitOnFormulaGraphV2RefusesInputWaitingForAWorkStoreSpawner(t *testing.T) {
	for _, tc := range []struct {
		name          string
		closeSpawner  bool
		closeChildren bool
	}{
		{name: "open spawner whose children closed", closeChildren: true},
		{name: "closed spawner with an open child", closeSpawner: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps, work, graph := splitGraphDeps(t)
			spawner := createBead(t, work, "spawner", "task")
			child, err := work.Create(beads.Bead{Title: "spawned child", Type: "task", Status: "open", ParentID: spawner.ID})
			if err != nil {
				t.Fatalf("creating the spawned child: %v", err)
			}
			input := createBead(t, work, "input", "task")
			addDep(t, work, input.ID, spawner.ID, "waits-for")
			if tc.closeChildren {
				closeBead(t, work, child.ID)
			}
			if tc.closeSpawner {
				closeBead(t, work, spawner.ID)
			}

			_, err = DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: input.ID, OnFormula: "graph-work"}, deps, deps.Store)
			if !errors.Is(err, errSplitInputWaitsFor) {
				t.Fatalf("DoSling error = %v, want %v", err, errSplitInputWaitsFor)
			}
			if gates := crossStoreGatesFor(t, graph, spawner.ID); len(gates) != 0 {
				t.Errorf("refused sling minted %d cross-store gate(s) for %s", len(gates), spawner.ID)
			}
			for _, r := range workflowRoots(t, graph) {
				t.Errorf("refused sling launched workflow root %s (%s)", r.ID, r.Status)
			}
			assertNoOpenConvoy(t, work)
		})
	}
}

// launchFaultStore fails one stage of a graph.v2 launch in the binding.
type launchFaultStore struct {
	beads.Store
	failInstantiate bool
	failAdopt       bool
	// failPromote refuses the root's promotion to in_progress, failing the
	// workflow's start.
	failPromote bool
	// failCloseAll fails every CloseAll, so an abandoned launch's subtree
	// stays open.
	failCloseAll bool
}

func (s *launchFaultStore) Update(id string, opts beads.UpdateOpts) error {
	if s.failPromote && opts.Status != nil && *opts.Status == "in_progress" {
		return errInjectedLaunchFault
	}
	return s.Store.Update(id, opts)
}

func (s *launchFaultStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	if s.failCloseAll {
		return 0, errInjectedLaunchFault
	}
	return s.Store.CloseAll(ids, metadata)
}

var errInjectedLaunchFault = errorString("injected launch fault")

func (s *launchFaultStore) Create(b beads.Bead) (beads.Bead, error) {
	if s.failInstantiate && b.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflow {
		return beads.Bead{}, errInjectedLaunchFault
	}
	return s.Store.Create(b)
}

func (s *launchFaultStore) ApplyGraphPlan(ctx context.Context, plan *beads.GraphApplyPlan) (*beads.GraphApplyResult, error) {
	if s.failInstantiate {
		return nil, errInjectedLaunchFault
	}
	applier, ok := beads.As[beads.GraphApplyStore](s.Store)
	if !ok {
		return nil, errorString("wrapped store applies no graph plan")
	}
	return applier.ApplyGraphPlan(ctx, plan)
}

func (s *launchFaultStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if _, adopting := kvs[beadmeta.CrossStoreGateOwnerMetadataKey]; s.failAdopt && adopting {
		return errInjectedLaunchFault
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

// TestSplitOnFormulaGraphV2FailedLaunchLeavesNoOpenGate covers AC-8: a split
// sling that mints a cross-store gate and then launches no new workflow leaves
// no open gate of its own and no open synthetic input convoy behind.
func TestSplitOnFormulaGraphV2FailedLaunchLeavesNoOpenGate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, deps *SlingDeps, graph beads.Store)
	}{
		{name: "instantiate error", setup: func(_ *testing.T, deps *SlingDeps, graph beads.Store) {
			deps.GraphStore = beadstest.Graph(&launchFaultStore{Store: graph, failInstantiate: true})
		}},
		{name: "adoption error", setup: func(_ *testing.T, deps *SlingDeps, graph beads.Store) {
			deps.GraphStore = beadstest.Graph(&launchFaultStore{Store: graph, failAdopt: true})
		}},
		{name: "start error", setup: func(_ *testing.T, deps *SlingDeps, graph beads.Store) {
			deps.GraphStore = beadstest.Graph(&promoteFailingStore{Store: graph, armed: true})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps, work, graph := splitGraphDeps(t)
			blocker := createBead(t, work, "upstream work", "task")
			input := createBead(t, work, "input", "task")
			addDep(t, work, input.ID, blocker.ID, "blocks")
			tc.setup(t, &deps, graph)

			if _, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: input.ID, OnFormula: "graph-work"}, deps, deps.Store); err == nil {
				t.Fatal("DoSling succeeded; the fixture must fail the launch")
			}

			gates := crossStoreGatesFor(t, graph, blocker.ID)
			if len(gates) == 0 {
				t.Fatal("no cross-store gate was minted; the launch failed before the stage this case covers")
			}
			for _, g := range openGates(gates) {
				t.Errorf("cross-store gate %s for %s is still open after the failed launch", g.ID, blocker.ID)
			}
			for _, g := range gates {
				if !dispatch.IsControllerClosedCrossStoreGate(g) {
					t.Errorf("gate %s closed with reason %q, which reads as an operator override", g.ID, g.Metadata["close_reason"])
				}
			}
			assertNoOpenConvoy(t, work)
			for _, b := range readyFromGraph(t, graph) {
				if b.Metadata[beadmeta.RoutedToMetadataKey] != "" {
					t.Errorf("bead %s (%q) of the failed launch is Ready", b.ID, b.Title)
				}
			}
		})
	}

	t.Run("existing live root", func(t *testing.T) {
		deps, work, graph := splitGraphDeps(t)
		blocker := createBead(t, work, "upstream work", "task")
		input := createBead(t, work, "input", "task")
		addDep(t, work, input.ID, blocker.ID, "blocks")
		first := slingOnGraphWork(t, deps, input.ID)

		_, _ = DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: input.ID, OnFormula: "graph-work"}, deps, deps.Store)

		gates := openGates(crossStoreGatesFor(t, graph, blocker.ID))
		if len(gates) != 1 {
			t.Fatalf("binding holds %d open cross-store gate(s) for %s after a second sling onto the live workflow, want only the first launch's", len(gates), blocker.ID)
		}
		if got := gates[0].Metadata[beadmeta.CrossStoreGateOwnerMetadataKey]; got != first.WorkflowID {
			t.Errorf("open gate %s owner = %q, want the live workflow %s", gates[0].ID, got, first.WorkflowID)
		}
	})
}

// TestSplitOnFormulaGraphV2AbandonedLaunchKeepsGatesWhileItsSubtreeStaysOpen
// covers a failed split launch whose subtree does not close: its cross-store
// gates are all that still holds its open steps, so they stay open, and the
// sling reports the failure.
func TestSplitOnFormulaGraphV2AbandonedLaunchKeepsGatesWhileItsSubtreeStaysOpen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fault launchFaultStore
	}{
		{name: "adoption error", fault: launchFaultStore{failAdopt: true, failCloseAll: true}},
		{name: "start error", fault: launchFaultStore{failPromote: true, failCloseAll: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps, work, graph := splitGraphDeps(t)
			blocker := createBead(t, work, "upstream work", "task")
			input := createBead(t, work, "input", "task")
			addDep(t, work, input.ID, blocker.ID, "blocks")
			fault := tc.fault
			fault.Store = graph
			deps.GraphStore = beadstest.Graph(&fault)

			_, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: input.ID, OnFormula: "graph-work"}, deps, deps.Store)
			if !errors.Is(err, errInjectedLaunchFault) {
				t.Fatalf("DoSling error = %v, want the injected launch fault", err)
			}

			gates := crossStoreGatesFor(t, graph, blocker.ID)
			if len(gates) != 1 {
				t.Fatalf("binding holds %d cross-store gate(s) for %s, want the one minted", len(gates), blocker.ID)
			}
			if gates[0].Status == "closed" {
				t.Errorf("gate %s was closed (state %q) although the failed launch's subtree stayed open behind it", gates[0].ID, gates[0].Metadata[beadmeta.CrossStoreGateStateMetadataKey])
			}
			roots := make(map[string]bool)
			for _, r := range workflowRoots(t, graph) {
				roots[r.ID] = true
			}
			if len(roots) == 0 {
				t.Fatal("the binding holds no workflow root; the launch failed before the stage this case covers")
			}
			// The root carries no input-blocker edge by design; its steps are
			// the claimable units the gates hold.
			for _, b := range readyFromGraph(t, graph) {
				if roots[b.Metadata[beadmeta.RootBeadIDMetadataKey]] && !roots[b.ID] {
					t.Errorf("step %s (%q) of the failed launch is Ready", b.ID, b.Title)
				}
			}
		})
	}
}

// workflowRoots returns every workflow root in graph, open or closed.
func workflowRoots(t *testing.T, graph beads.Store) []beads.Bead {
	t.Helper()
	roots, err := graph.List(beads.ListQuery{
		Metadata:      map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		t.Fatalf("listing workflow roots: %v", err)
	}
	return roots
}

func readyFromGraph(t *testing.T, graph beads.Store) []beads.Bead {
	t.Helper()
	ready, err := graph.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	return ready
}

func assertNoOpenConvoy(t *testing.T, work beads.Store) {
	t.Helper()
	convoys, err := work.List(beads.ListQuery{Type: "convoy", TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("listing convoys: %v", err)
	}
	for _, c := range convoys {
		if c.Status != "closed" {
			t.Errorf("synthetic input convoy %s is still %s after the failed launch", c.ID, c.Status)
		}
	}
}

// openGates returns the gates in gates that are not closed.
func openGates(gates []beads.Bead) []beads.Bead {
	return slices.DeleteFunc(slices.Clone(gates), func(g beads.Bead) bool { return g.Status == "closed" })
}

// TestSettleMintedInputGatesReusedRootRetiresGate covers AC-8's reused-root
// arm at its seam: when the pour hands back an existing live root (Created ==
// 0), the gates the plan minted for this call are retired as the controller's
// own close. Pre-flight conflict checks keep this arm out of an end-to-end
// re-sling, so it is driven directly.
func TestSettleMintedInputGatesReusedRootRetiresGate(t *testing.T) {
	deps, work, graph := splitGraphDeps(t)
	blocker := createBead(t, work, "upstream work", "task")
	input := createBead(t, work, "input", "task")
	addDep(t, work, input.ID, blocker.ID, "blocks")

	recipe, err := formula.CompileWithoutRuntimeVarValidation(context.Background(),
		"graph-work", []string{writeInitiatorGraphV2Formula(t)}, nil)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	plan, err := planInputBlockers(deps, recipe, input.ID)
	if err != nil {
		t.Fatalf("planInputBlockers: %v", err)
	}
	if len(plan.PendingGates) != 1 {
		t.Fatalf("plan minted %d gates, want exactly one for the open blocker", len(plan.PendingGates))
	}

	// The pour reused a live root and created nothing.
	warnings, err := settleMintedInputGates(deps, &plan, &molecule.Result{RootID: "gcg-live-root", Created: 0}, graphV2ReplacementSnapshot{})
	if err != nil {
		t.Fatalf("settleMintedInputGates: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("settleMintedInputGates warned %q, want a clean retire", warnings)
	}
	if len(plan.PendingGates) != 0 {
		t.Errorf("plan still tracks %d pending gate(s) after the discard", len(plan.PendingGates))
	}
	gates := crossStoreGatesFor(t, graph, blocker.ID)
	if open := openGates(gates); len(open) != 0 {
		t.Fatalf("discard for a reused root left %d open gate(s) behind", len(open))
	}
	if len(gates) != 1 {
		t.Fatalf("binding holds %d cross-store gate(s) for %s, want exactly the one minted", len(gates), blocker.ID)
	}
	if got := gates[0].Metadata[beadmeta.CrossStoreGateStateMetadataKey]; got != dispatch.CrossStoreGateStateRetired {
		t.Errorf("gate state = %q, want %q", got, dispatch.CrossStoreGateStateRetired)
	}
	if !dispatch.IsControllerClosedCrossStoreGate(gates[0]) {
		t.Errorf("gate %s closed with reason %q, which reads as an operator override", gates[0].ID, gates[0].Metadata["close_reason"])
	}
}
