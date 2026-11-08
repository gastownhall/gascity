package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// seedCLIStorageRoutes installs routes for cityPath in the one-shot memo, so a
// test can drive the CLI class resolvers without standing up a real binding.
func seedCLIStorageRoutes(t *testing.T, cityPath string, routes *storageRoutes) {
	t.Helper()
	resetCLIStorageRoutes(t)
	// Both memo slots: a verify-only caller resolves the same city through
	// observationStorageRoutes, which keeps its own slot.
	for _, key := range []string{filepath.Clean(cityPath), observationRoutesKeyPrefix + filepath.Clean(cityPath)} {
		entry := cliStorageRoutesEntryFor(key)
		entry.once.Do(func() { entry.routes = routes })
	}
}

// newOrphanControlFixture writes a control bead whose workflow root was
// canceled. Both are graph class. The returned ids are identical in whichever
// store they are written to, so the same fixture models the live binding copy
// and the stale copy the migration retained in the work ledger.
func newControlBead(t *testing.T, store beads.Store, rootID string) beads.Bead {
	t.Helper()
	bead, err := store.Create(beads.Bead{
		Title: "check 1",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:          "check",
			beadmeta.RootBeadIDMetadataKey:    rootID,
			beadmeta.RootStoreRefMetadataKey:  "city:test-city",
			beadmeta.StepIDMetadataKey:        "implement",
			beadmeta.CheckModeMetadataKey:     "exec",
			beadmeta.MaxAttemptsMetadataKey:   "1",
			beadmeta.LogicalBeadIDMetadataKey: "logical-1",
		},
	})
	if err != nil {
		t.Fatalf("create control bead: %v", err)
	}
	return bead
}

func beadByID(t *testing.T, store beads.Store, id string) beads.Bead {
	t.Helper()
	b, err := store.Get(id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	return b
}

// TestControlDispatchReadsAndWritesTheGraphStoreOnSplitCity pins both halves of
// the control-dispatch class hop on a split city.
//
// The fixture is the shape a converged city actually has: the migration COPIES
// infrastructure into the binding and retains the source, so the same control
// bead id exists in both stores. Only the binding's copy is live.
//
// Both directions are asserted, and the disposition is what separates them.
// The dispatcher closes a control bead differently depending on where it finds
// the workflow root: root present and canceled means gc.outcome=canceled, root
// absent means gc.final_disposition=orphaned_workflow. Writing the canceled root
// ONLY into the graph store therefore makes the outcome a direct readout of
// which store the dispatcher READ. Which copy ends up closed is the readout of
// which store it WROTE.
func TestControlDispatchReadsAndWritesTheGraphStoreOnSplitCity(t *testing.T) {
	cityPath := t.TempDir()
	scopeStore := beads.NewMemStore()
	graphStore := beads.NewMemStore()
	seedCLIStorageRoutes(t, cityPath, messagingSplitRoutes(graphStore))

	// Both stores hold the workflow root, because the migration copied it and
	// retained the source. Only the BINDING's copy carries the cancellation:
	// the operator canceled after cutover, through the graph-routed API, so the
	// retained source still holds the pre-cutover version.
	staleRoot, err := scopeStore.Create(beads.Bead{
		Title:    "workflow",
		Type:     "task",
		Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow},
	})
	if err != nil {
		t.Fatalf("create retained workflow root: %v", err)
	}
	root, err := graphStore.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
			beadmeta.CancelRequestedMetadataKey: "operator",
		},
	})
	if err != nil {
		t.Fatalf("create workflow root: %v", err)
	}
	if staleRoot.ID != root.ID {
		t.Fatalf("fixture root ids diverged (%s vs %s)", staleRoot.ID, root.ID)
	}
	stale := newControlBead(t, scopeStore, root.ID)
	live := newControlBead(t, graphStore, root.ID)
	if live.ID != stale.ID {
		t.Fatalf("fixture ids diverged (%s vs %s); the retained copy must share the binding copy's id", live.ID, stale.ID)
	}

	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	var stdout, stderr bytes.Buffer
	if err := runControlDispatcherWithStoreAndConfig(cityPath, cityPath, scopeStore, live.ID, cfg, &stdout, &stderr); err != nil {
		t.Fatalf("control dispatch: %v", err)
	}

	// READ: the root was resolved from the graph store, so the control bead was
	// closed as canceled rather than as an orphan of a missing root.
	got := beadByID(t, graphStore, live.ID)
	if disposition := got.Metadata[beadmeta.FinalDispositionMetadataKey]; disposition == beadmeta.DispositionOrphanedWorkflow {
		t.Fatalf("control bead closed as %q; the dispatcher read the scope store, where the canceled root does not exist", disposition)
	}
	if outcome := got.Metadata[beadmeta.OutcomeMetadataKey]; outcome != beadmeta.OutcomeCanceled {
		t.Fatalf("gc.outcome = %q, want %q from the canceled root in the graph binding", outcome, beadmeta.OutcomeCanceled)
	}

	// WRITE: the binding's copy advanced.
	if got.Status != "closed" {
		t.Fatalf("graph-store control bead status = %q, want closed; the dispatcher's mutation went somewhere else", got.Status)
	}

	// And the retained source did NOT: a write there is invisible to every
	// graph-routed reader and becomes a strand at the next boot.
	if stayed := beadByID(t, scopeStore, stale.ID); stayed.Status == "closed" {
		t.Fatalf("retained work-store copy was closed too; control mutations must not land in the source the migration left behind")
	}
}

// TestControlDispatchSingleStoreUsesTheOneStore is the compatibility guarantee.
// A city that relocates nothing routes nothing, so control dispatch runs against
// the exact scope store it always did — same instance, so the bd command runner,
// the scope issue prefix and the optional-capability assertion the scope-skip
// paths make (DepListBatch) all still land on the store they used to.
//
// Green before and after by design; its teeth are proven by mutation.
func TestControlDispatchSingleStoreUsesTheOneStore(t *testing.T) {
	cityPath := t.TempDir()
	store := beads.NewMemStore()
	seedCLIStorageRoutes(t, cityPath, nil)

	if got := controlGraphStore(cityPath, cityPath, nil, store); got != beads.Store(store) {
		t.Fatalf("controlGraphStore returned %T(%p), want the identical scope store %p", got, got, store)
	}

	root, err := store.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
			beadmeta.CancelRequestedMetadataKey: "operator",
		},
	})
	if err != nil {
		t.Fatalf("create workflow root: %v", err)
	}
	control := newControlBead(t, store, root.ID)

	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	var stdout, stderr bytes.Buffer
	if err := runControlDispatcherWithStoreAndConfig(cityPath, cityPath, store, control.ID, cfg, &stdout, &stderr); err != nil {
		t.Fatalf("control dispatch: %v", err)
	}
	got := beadByID(t, store, control.ID)
	if got.Status != "closed" {
		t.Fatalf("control bead status = %q, want closed in the single store", got.Status)
	}
	if outcome := got.Metadata[beadmeta.OutcomeMetadataKey]; outcome != beadmeta.OutcomeCanceled {
		t.Fatalf("gc.outcome = %q, want %q", outcome, beadmeta.OutcomeCanceled)
	}
}

// newRoutedControlBead writes a control bead routed to the control dispatcher,
// so the readiness scan's route filter admits it.
func newRoutedControlBead(t *testing.T, store beads.Store, rootID, route string) beads.Bead {
	t.Helper()
	bead := newControlBead(t, store, rootID)
	if err := store.Update(bead.ID, beads.UpdateOpts{
		Metadata: map[string]string{beadmeta.RunTargetMetadataKey: route},
	}); err != nil {
		t.Fatalf("route control bead: %v", err)
	}
	return beadByID(t, store, bead.ID)
}

// controlReadyScan runs the production readiness scan the serve loop's queue
// comes from, for a control dispatcher whose scope directory is dir.
func controlReadyScan(t *testing.T, dir string, agentCfg config.Agent, beadsCfg config.BeadsConfig) []string {
	t.Helper()
	queue, handled, err := tryControlReadyScan(
		workflowServeControlReadyQueryForBeads(agentCfg, beadsCfg), dir, nil)
	if err != nil {
		t.Fatalf("control-ready scan: %v", err)
	}
	if !handled {
		t.Fatal("control-ready scan: the generated query was not recognized as a control-ready query")
	}
	ids := make([]string, 0, len(queue))
	for _, item := range queue {
		ids = append(ids, item.ID)
	}
	return ids
}

// TestControlReadyScanEnumeratesTheGraphBindingOnSplitCity pins the producer
// side of the control dispatcher against the same ledger the consumer mutates.
//
// The dispatch hop is only half a fix. The serve loop's queue comes from
// nextWorkflowServeBeads -> tryControlReadyScan, and if that scan
// keeps reading the work store while the dispatch closes the binding's copy, the
// retained work copy stays open and ready forever: it is re-offered on every
// sweep, ProcessControl no-ops on the already-closed binding copy, and
// drainWorkflowServeWork pays a full dispatch each time to skip it.
// Symmetrically, the beads a dispatch CREATES land in the binding, which a
// work-store scan never reads, so the workflow cannot advance past its first
// hop.
//
// Both bd compatibility modes are covered: the scan must read the resolved
// class store in-process under either, rather than shell `bd ready` in a
// directory that no longer holds the class.
func TestControlReadyScanEnumeratesTheGraphBindingOnSplitCity(t *testing.T) {
	agentCfg := config.Agent{Name: config.ControlDispatcherAgentName}
	route := agentCfg.QualifiedName()

	for _, tc := range []struct {
		name  string
		beads config.BeadsConfig
	}{
		{name: "bd-1.0.4 compatibility", beads: config.BeadsConfig{}},
		{name: "bd-1.0.5 compatibility", beads: config.BeadsConfig{BDCompatibility: config.BeadsBDCompatibility105}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			graphStore := beads.NewMemStore()
			seedCLIStorageRoutes(t, cityPath, messagingSplitRoutes(graphStore))

			root, err := graphStore.Create(beads.Bead{
				Title:    "workflow",
				Type:     "task",
				Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow},
			})
			if err != nil {
				t.Fatalf("create workflow root: %v", err)
			}
			live := newRoutedControlBead(t, graphStore, root.ID, route)

			got := controlReadyScan(t, cityPath, agentCfg, tc.beads)
			if len(got) != 1 || got[0] != live.ID {
				t.Fatalf("control-ready queue = %v, want [%s] from the graph binding; the scan read a ledger the dispatch does not write", got, live.ID)
			}
		})
	}
}

// TestControlReadyScanStopsOfferingAControlBeadTheDispatchClosed is the
// property that keeps the drain loop from re-dispatching a control bead it
// already finished, asserted directly.
//
// drainWorkflowServeWork dispatches every control bead its queue offers, on
// every sweep. What keeps a finished one out of the queue is that the copy it
// enumerates is the copy the dispatch closes. On a converged split city the
// migration retains the source verbatim, so the same control-bead id is open in
// the work store and live in the binding; a scan pointed at the work store
// therefore keeps returning an id the dispatch has already finished, and every
// sweep pays a full dispatch to skip it.
//
// The assertion is the fixed point: after the dispatch, a fresh scan is empty
// even though the retained work copy is still open.
func TestControlReadyScanStopsOfferingAControlBeadTheDispatchClosed(t *testing.T) {
	agentCfg := config.Agent{Name: config.ControlDispatcherAgentName}
	route := agentCfg.QualifiedName()

	cityPath := t.TempDir()
	scopeStore := beads.NewMemStore()
	graphStore := beads.NewMemStore()
	seedCLIStorageRoutes(t, cityPath, messagingSplitRoutes(graphStore))

	staleRoot, err := scopeStore.Create(beads.Bead{
		Title:    "workflow",
		Type:     "task",
		Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow},
	})
	if err != nil {
		t.Fatalf("create retained workflow root: %v", err)
	}
	root, err := graphStore.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
			beadmeta.CancelRequestedMetadataKey: "operator",
		},
	})
	if err != nil {
		t.Fatalf("create workflow root: %v", err)
	}
	stale := newRoutedControlBead(t, scopeStore, staleRoot.ID, route)
	live := newRoutedControlBead(t, graphStore, root.ID, route)
	if live.ID != stale.ID {
		t.Fatalf("fixture ids diverged (%s vs %s); the retained copy must share the binding copy's id", live.ID, stale.ID)
	}

	if got := controlReadyScan(t, cityPath, agentCfg, config.BeadsConfig{}); len(got) != 1 || got[0] != live.ID {
		t.Fatalf("control-ready queue before dispatch = %v, want [%s]", got, live.ID)
	}

	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	var stdout, stderr bytes.Buffer
	if err := runControlDispatcherWithStoreAndConfig(cityPath, cityPath, scopeStore, live.ID, cfg, &stdout, &stderr); err != nil {
		t.Fatalf("control dispatch: %v", err)
	}
	if closed := beadByID(t, graphStore, live.ID); closed.Status != "closed" {
		t.Fatalf("binding control bead status = %q, want closed", closed.Status)
	}
	// The precondition that makes this test meaningful: the work-store copy the
	// unrouted scan reads is still open, exactly as the migration left it.
	if retained := beadByID(t, scopeStore, stale.ID); retained.Status != "open" {
		t.Fatalf("retained work-store copy status = %q, want open; the fixture no longer models a converged city", retained.Status)
	}

	if got := controlReadyScan(t, cityPath, agentCfg, config.BeadsConfig{}); len(got) != 0 {
		t.Fatalf("control-ready queue after dispatch = %v, want empty; the serve loop re-dispatches a bead the dispatch already finished on every sweep", got)
	}
}

// TestControlDispatchRigScopeTakesTheBindingAndDispatchesRelicsInPlace guards
// the scope half of the class hop under the S4 placement rule.
//
// A split city creates every graph root in the binding at every scope, so a
// rig dispatcher's primary graph ledger is the binding. A rig-resident control
// bead — a tree the rig minted before S4 — is still found, through the relic
// leg, and dispatched where it lives: "bead not found" there would be fatal to
// the drain loop (IsTransientControllerError does not match it).
func TestControlDispatchRigScopeTakesTheBindingAndDispatchesRelicsInPlace(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "rigs", "fixture")
	rigStore := beads.NewMemStore()
	graphStore := beads.NewMemStoreFrom(100, nil, nil)
	seedCLIStorageRoutes(t, cityPath, messagingSplitRoutes(graphStore))

	if got := controlGraphStore(cityPath, rigPath, nil, rigStore); !sameStorePtr(got, graphStore) {
		t.Fatalf("controlGraphStore for a split rig scope returned %T(%p), want the city binding; new rig trees are born there", got, got)
	}
	if !controlGraphRelocated(cityPath, rigPath) {
		t.Fatal("controlGraphRelocated for a split rig scope = false; the readiness scan would read only the rig store and miss every tree born since S4")
	}

	// End to end: a rig-scoped control bead dispatches against the rig store,
	// with the city binding empty throughout.
	root, err := rigStore.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
			beadmeta.CancelRequestedMetadataKey: "operator",
		},
	})
	if err != nil {
		t.Fatalf("create workflow root: %v", err)
	}
	control := newControlBead(t, rigStore, root.ID)

	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	var stdout, stderr bytes.Buffer
	if err := runControlDispatcherWithStoreAndConfig(cityPath, rigPath, rigStore, control.ID, cfg, &stdout, &stderr); err != nil {
		t.Fatalf("rig-scoped control dispatch: %v", err)
	}
	if got := beadByID(t, rigStore, control.ID); got.Status != "closed" {
		t.Fatalf("rig control bead status = %q, want closed in the rig's own store", got.Status)
	}
	empty, err := graphStore.List(beads.ListQuery{AllowScan: true})
	if err != nil {
		t.Fatalf("list city binding: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("city binding holds %d bead(s) after a rig-scoped dispatch, want 0", len(empty))
	}
}

// TestControlDispatchGatesOnTheStoreItMutates pins the idempotence gate to the
// copy the dispatch is about to write.
//
// ProcessControl decides whether to act from bead.Status and per-kind spawn
// metadata. The manual `gc convoy control <id>` path resolves its bead through
// findBeadAcrossStores, which opens unrouted scope stores, so on a split city
// that value is the frozen copy the migration retained. Gating on it while
// mutating the binding re-enters a control kind the graph store had already
// finished: a finished check re-runs its gate command, a finished fanout
// re-enters its spawn branch and the resulting quarantine rewrites a terminal
// outcome. runControlDispatcherWithStoreAndConfig therefore reads the bead
// itself, from graphStore, rather than accepting a caller's value.
func TestControlDispatchGatesOnTheStoreItMutates(t *testing.T) {
	cityPath := t.TempDir()
	scopeStore := beads.NewMemStore()
	graphStore := beads.NewMemStore()
	seedCLIStorageRoutes(t, cityPath, messagingSplitRoutes(graphStore))

	staleRoot, err := scopeStore.Create(beads.Bead{
		Title:    "workflow",
		Type:     "task",
		Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow},
	})
	if err != nil {
		t.Fatalf("create retained workflow root: %v", err)
	}
	root, err := graphStore.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
			beadmeta.CancelRequestedMetadataKey: "operator",
		},
	})
	if err != nil {
		t.Fatalf("create workflow root: %v", err)
	}
	stale := newControlBead(t, scopeStore, staleRoot.ID)
	live := newControlBead(t, graphStore, root.ID)
	if live.ID != stale.ID {
		t.Fatalf("fixture ids diverged (%s vs %s)", live.ID, stale.ID)
	}

	// The binding's copy is already finished; the retained work copy is not.
	// This is what a split city looks like on the second `gc convoy control`.
	closed := "closed"
	if err := graphStore.Update(live.ID, beads.UpdateOpts{
		Status:   &closed,
		Metadata: map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass},
	}); err != nil {
		t.Fatalf("close the binding copy: %v", err)
	}

	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	var stdout, stderr bytes.Buffer
	if err := runControlDispatcherWithStoreAndConfig(cityPath, cityPath, scopeStore, live.ID, cfg, &stdout, &stderr); err != nil {
		t.Fatalf("control dispatch: %v", err)
	}
	if action := stdout.String(); action != "" {
		t.Fatalf("control dispatch acted (%q) on a bead the graph store had already finished; the idempotence gate read the retained work copy", strings.TrimSpace(action))
	}
	if got := beadByID(t, graphStore, live.ID); got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("gc.outcome = %q, want the terminal %q left untouched", got.Metadata[beadmeta.OutcomeMetadataKey], beadmeta.OutcomePass)
	}
}

// splitClassDrainFormulaDir writes the item formula a drain expands into and
// returns the search path the city config exposes for it.
func splitClassDrainFormulaDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	content := `formula = "drain-item"
version = 1
contract = "graph.v2"
type = "workflow"

[[steps]]
id = "work"
title = "Work {{convoy_id}}"
`
	if err := os.WriteFile(filepath.Join(dir, "drain-item.formula.toml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write drain item formula: %v", err)
	}
	return dir
}

// TestControlDispatchDrainNamesTheWorkLegForConvoyMembership drives the real
// dispatcher entry point on a converged split city and pins that a drain still
// sees its convoy.
//
// A drain is the one control kind that reads beads it did not create. Its
// control and item roots are graph class and the dispatch hops them to the
// binding, but the graph.v2 input convoy is minted alongside its work members
// and stays in the scope store — the same store this function hands to
// EmitCurrent as the work leg that owns that convoy's tracks edges. If the
// dispatch does not name that leg, the membership read runs entirely against the
// binding, which has never seen the convoy and answers EMPTY rather than
// failing. A zero-member drain is a drain SUCCESS: it closes gc.outcome=pass with
// an empty manifest, the whole convoy is left open and never dispatched, and the
// command exits 0 with no operator signal — strictly worse than the loud
// orphaned_workflow the unrouted read produced before.
//
// The assertion is therefore on the expansion, not on the drain completing:
// the first pass must leave the drain open and expanded with one manifest row
// per member, so the pass-with-nothing-expanded state is not reachable over a
// convoy that has members. A resume pass must then find the unit convoys the
// first pass minted.
func TestControlDispatchDrainNamesTheWorkLegForConvoyMembership(t *testing.T) {
	cityPath := t.TempDir()
	scopeStore := beads.NewMemStore()
	graphStore := beads.NewMemStoreFrom(1000, nil, nil)
	seedCLIStorageRoutes(t, cityPath, messagingSplitRoutes(graphStore))

	convoy, err := scopeStore.Create(beads.Bead{
		Title:    "input convoy",
		Type:     "convoy",
		Metadata: map[string]string{beadmeta.SyntheticMetadataKey: "true"},
	})
	if err != nil {
		t.Fatalf("create input convoy: %v", err)
	}
	var memberIDs []string
	for _, title := range []string{"first", "second"} {
		member, err := scopeStore.Create(beads.Bead{Title: title, Type: "task"})
		if err != nil {
			t.Fatalf("create member: %v", err)
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(scopeStore)}, convoy.ID, member.ID); err != nil {
			t.Fatalf("track member: %v", err)
		}
		memberIDs = append(memberIDs, member.ID)
	}

	root, err := graphStore.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey: beadmeta.KindWorkflow,
			"gc.formula_contract":    "graph.v2",
			"gc.input_convoy_id":     convoy.ID,
		},
	})
	if err != nil {
		t.Fatalf("create workflow root: %v", err)
	}
	drain, err := graphStore.Create(beads.Bead{
		Title: "drain",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       "drain",
			beadmeta.RootBeadIDMetadataKey: root.ID,
			"gc.drain_context":             "separate",
			"gc.drain_formula":             "drain-item",
			"gc.drain_member_access":       "read",
		},
	})
	if err != nil {
		t.Fatalf("create drain control: %v", err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		// The drain item roots route to the control dispatcher.
		Agents: []config.Agent{{Name: config.ControlDispatcherAgentName, StartCommand: "gc convoy control --serve"}},
	}
	cfg.FormulaLayers.City = []string{splitClassDrainFormulaDir(t)}
	var stdout, stderr bytes.Buffer
	if err := runControlDispatcherWithStoreAndConfig(cityPath, cityPath, scopeStore, drain.ID, cfg, &stdout, &stderr); err != nil {
		t.Fatalf("control dispatch: %v; stderr=%q", err, stderr.String())
	}

	got := beadByID(t, graphStore, drain.ID)
	raw := got.Metadata[beadmeta.DrainManifestMetadataKey]
	if strings.TrimSpace(raw) == "" {
		t.Fatalf("drain recorded no manifest at all; status=%q outcome=%q stderr=%q", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], stderr.String())
	}
	// A quarantine reports on stderr and returns nil, so the drain's own state
	// is what says the expansion went through.
	if got.Status != "open" || got.Metadata[beadmeta.DrainStateMetadataKey] != beadmeta.DrainStateExpanded {
		t.Fatalf("after the first pass: status=%q gc.drain_state=%q, want open and %q; stderr=%q", got.Status, got.Metadata[beadmeta.DrainStateMetadataKey], beadmeta.DrainStateExpanded, stderr.String())
	}
	manifest := parseDrainManifestRows(t, raw)
	if len(manifest) != len(memberIDs) {
		t.Fatalf("manifest rows = %d, want %d — one per convoy member; the dispatch did not name the work leg that owns this convoy's tracks edges", len(manifest), len(memberIDs))
	}
	for i, id := range memberIDs {
		if manifest[i].MemberID != id {
			t.Fatalf("manifest row %d member = %q, want %q", i, manifest[i].MemberID, id)
		}
		if manifest[i].UnitConvoyID == "" {
			t.Fatalf("manifest row %d has no unit convoy; manifest=%s stderr=%q", i, raw, stderr.String())
		}
	}

	// A resume pass reads the unit convoys the first pass minted. They are
	// work beads minted through the work leg, so a resume that reads them
	// anywhere else reports them missing and the drain is quarantined, or
	// mints a second set.
	if err := graphStore.SetMetadata(drain.ID, beadmeta.DrainStateMetadataKey, beadmeta.DrainStateExpanding); err != nil {
		t.Fatalf("rewind gc.drain_state: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if err := runControlDispatcherWithStoreAndConfig(cityPath, cityPath, scopeStore, drain.ID, cfg, &stdout, &stderr); err != nil {
		t.Fatalf("resume dispatch: %v; stderr=%q", err, stderr.String())
	}
	// As after the first pass, the drain's own state says the resume went
	// through.
	after := beadByID(t, graphStore, drain.ID)
	if after.Status != "open" || after.Metadata[beadmeta.DrainStateMetadataKey] != beadmeta.DrainStateExpanded {
		t.Fatalf("after the resume pass: status=%q gc.drain_state=%q, want open and %q; stderr=%q", after.Status, after.Metadata[beadmeta.DrainStateMetadataKey], beadmeta.DrainStateExpanded, stderr.String())
	}
	resumed := parseDrainManifestRows(t, after.Metadata[beadmeta.DrainManifestMetadataKey])
	if len(resumed) != len(manifest) {
		t.Fatalf("resumed manifest rows = %d, want %d", len(resumed), len(manifest))
	}
	for i := range manifest {
		if resumed[i].UnitConvoyID != manifest[i].UnitConvoyID {
			t.Fatalf("resumed row %d unit convoy = %q, want the first pass's %q", i, resumed[i].UnitConvoyID, manifest[i].UnitConvoyID)
		}
	}
}

// TestConvoyCheckRetiresTheUnitsOfADrainTheRootGateClosed is the end-to-end
// regression for the paths #8173's leak continued through, on a converged split
// city. The real dispatcher expands a drain, which mints its unit convoys in the
// scope store. The workflow root is then canceled or settled, and the next
// dispatch closes the drain through the root gate without running the drain, so
// the drain never retires its units and is never processed again. `gc convoy
// check`, reading the drain control from the class binding, is what retires
// them: skipped, since no row reached a verdict, with the retirement reason.
func TestConvoyCheckRetiresTheUnitsOfADrainTheRootGateClosed(t *testing.T) {
	for _, tc := range []struct {
		name         string
		stop         func(t *testing.T, graph beads.Store, rootID string)
		drainOutcome string
	}{
		{
			name: "canceled root",
			stop: func(t *testing.T, graph beads.Store, rootID string) {
				if err := graph.SetMetadata(rootID, beadmeta.CancelRequestedMetadataKey, "true"); err != nil {
					t.Fatalf("cancel workflow root: %v", err)
				}
			},
			drainOutcome: beadmeta.OutcomeCanceled,
		},
		{
			name: "settled root",
			stop: func(t *testing.T, graph beads.Store, rootID string) {
				if err := graph.Close(rootID); err != nil {
					t.Fatalf("close workflow root: %v", err)
				}
			},
			drainOutcome: beadmeta.OutcomeSkipped,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			scopeStore := beads.NewMemStore()
			graphStore := beads.NewMemStoreFrom(1000, nil, nil)
			seedCLIStorageRoutes(t, cityPath, messagingSplitRoutes(graphStore))

			convoy, err := scopeStore.Create(beads.Bead{
				Title:    "input convoy",
				Type:     "convoy",
				Metadata: map[string]string{beadmeta.SyntheticMetadataKey: "true"},
			})
			if err != nil {
				t.Fatalf("create input convoy: %v", err)
			}
			var memberIDs []string
			for _, title := range []string{"first", "second"} {
				member, err := scopeStore.Create(beads.Bead{Title: title, Type: "task"})
				if err != nil {
					t.Fatalf("create member: %v", err)
				}
				if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(scopeStore)}, convoy.ID, member.ID); err != nil {
					t.Fatalf("track member: %v", err)
				}
				memberIDs = append(memberIDs, member.ID)
			}
			root, err := graphStore.Create(beads.Bead{
				Title: "workflow",
				Type:  "task",
				Metadata: map[string]string{
					beadmeta.KindMetadataKey: beadmeta.KindWorkflow,
					"gc.formula_contract":    "graph.v2",
					"gc.input_convoy_id":     convoy.ID,
				},
			})
			if err != nil {
				t.Fatalf("create workflow root: %v", err)
			}
			drain, err := graphStore.Create(beads.Bead{
				Title: "drain",
				Type:  "task",
				Metadata: map[string]string{
					beadmeta.KindMetadataKey:         "drain",
					beadmeta.RootBeadIDMetadataKey:   root.ID,
					beadmeta.RootStoreRefMetadataKey: "city:test-city",
					"gc.drain_context":               "separate",
					"gc.drain_formula":               "drain-item",
					"gc.drain_member_access":         "read",
				},
			})
			if err != nil {
				t.Fatalf("create drain control: %v", err)
			}
			cfg := &config.City{
				Workspace: config.Workspace{Name: "test-city"},
				Agents:    []config.Agent{{Name: config.ControlDispatcherAgentName, StartCommand: "gc convoy control --serve"}},
			}
			cfg.FormulaLayers.City = []string{splitClassDrainFormulaDir(t)}

			var stdout, stderr bytes.Buffer
			if err := runControlDispatcherWithStoreAndConfig(cityPath, cityPath, scopeStore, drain.ID, cfg, &stdout, &stderr); err != nil {
				t.Fatalf("control dispatch (expand): %v; stderr=%q", err, stderr.String())
			}
			expanded := beadByID(t, graphStore, drain.ID)
			if expanded.Status != "open" || expanded.Metadata[beadmeta.DrainStateMetadataKey] != beadmeta.DrainStateExpanded {
				t.Fatalf("after the first pass: status=%q gc.drain_state=%q, want open and %q; stderr=%q", expanded.Status, expanded.Metadata[beadmeta.DrainStateMetadataKey], beadmeta.DrainStateExpanded, stderr.String())
			}
			rows := parseDrainManifestRows(t, expanded.Metadata[beadmeta.DrainManifestMetadataKey])
			if len(rows) != len(memberIDs) {
				t.Fatalf("manifest rows = %d, want %d", len(rows), len(memberIDs))
			}

			tc.stop(t, graphStore, root.ID)
			stdout.Reset()
			stderr.Reset()
			if err := runControlDispatcherWithStoreAndConfig(cityPath, cityPath, scopeStore, drain.ID, cfg, &stdout, &stderr); err != nil {
				t.Fatalf("control dispatch (stopped root): %v; stderr=%q", err, stderr.String())
			}
			closed := beadByID(t, graphStore, drain.ID)
			if closed.Status != "closed" || closed.Metadata[beadmeta.OutcomeMetadataKey] != tc.drainOutcome {
				t.Fatalf("drain = status %q outcome %q, want closed/%s by the root gate; stderr=%q", closed.Status, closed.Metadata[beadmeta.OutcomeMetadataKey], tc.drainOutcome, stderr.String())
			}
			for _, row := range rows {
				if unit := beadByID(t, scopeStore, row.UnitConvoyID); unit.Status == "closed" {
					t.Fatalf("unit convoy %s closed with the drain; this test exercises the units a gate-closed drain leaves for the check", unit.ID)
				}
			}

			stdout.Reset()
			stderr.Reset()
			views := []convoyStoreView{{store: scopeStore}, {store: graphStore, role: convoyViewClassBinding}}
			if code := doConvoyCheckAcrossStores(views, events.Discard, &stdout, &stderr); code != 0 {
				t.Fatalf("gc convoy check exited %d: %s", code, stderr.String())
			}
			for _, row := range rows {
				unit := beadByID(t, scopeStore, row.UnitConvoyID)
				if unit.Status != "closed" || unit.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped || unit.Metadata["close_reason"] != dispatch.DrainUnitRetiredCloseReason {
					t.Errorf("unit convoy %s = status %q gc.outcome %q close_reason %q, want closed/skipped with the retirement reason",
						unit.ID, unit.Status, unit.Metadata[beadmeta.OutcomeMetadataKey], unit.Metadata["close_reason"])
				}
			}
			for _, id := range append([]string{convoy.ID}, memberIDs...) {
				if bead := beadByID(t, scopeStore, id); bead.Status == "closed" {
					t.Errorf("%s closed; the check retires the drain's units, not its input convoy or the items", id)
				}
			}
		})
	}
}

// drainManifestRow is the slice of a gc.drain_manifest row the split-city
// drain tests read.
type drainManifestRow struct {
	MemberID     string `json:"member_id"`
	UnitConvoyID string `json:"unit_convoy_id"`
}

func parseDrainManifestRows(t *testing.T, raw string) []drainManifestRow {
	t.Helper()
	var manifest struct {
		Rows []drainManifestRow `json:"rows"`
	}
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		t.Fatalf("parse drain manifest %q: %v", raw, err)
	}
	return manifest.Rows
}

// TestSourceWorkflowStoresScanTheLedgerThatHoldsWorkflowRoots pins the
// precondition that guards a destructive close.
//
// workflow-finalize will not close a source bead while another live workflow
// root still references it — that is what keeps an "Adopt PR" request open while
// its second workflow is still executing. Workflow roots are graph class, so on
// a converged split city they live in the binding, while the source bead they
// were launched from stays in the work store. Feed that scan the work store and
// it answers "no live roots" for exactly the arrangement it exists to catch, and
// the answer is acted on: the source bead is closed and terminally stamped under
// a running workflow. The launch-side singleton guard is work-store-only too, so
// a split city reaches the two-live-roots state without --force.
//
// The assertion is behavioral rather than structural: the store this lister
// hands the scan must actually find a root that exists only in the binding.
func TestSourceWorkflowStoresScanTheLedgerThatHoldsWorkflowRoots(t *testing.T) {
	cityPath := t.TempDir()
	graphStore := beads.NewMemStoreFrom(1000, nil, nil)
	seedCLIStorageRoutes(t, cityPath, messagingSplitRoutes(graphStore))

	const sourceBeadID = "gc-1"
	const storeRef = "city:test-city"
	live, err := graphStore.Create(beads.Bead{
		Title: "workflow B",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:           beadmeta.KindWorkflow,
			beadmeta.SourceBeadIDMetadataKey:   sourceBeadID,
			beadmeta.SourceStoreRefMetadataKey: storeRef,
		},
	})
	if err != nil {
		t.Fatalf("create live workflow root: %v", err)
	}

	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	stores, err := makeSourceWorkflowStoresLister(cityPath, cfg)()
	if err != nil {
		t.Fatalf("source workflow stores: %v", err)
	}
	if len(stores) == 0 {
		t.Fatal("no source workflow stores to scan")
	}

	var found []string
	for _, info := range stores {
		roots, err := sourceworkflow.ListLiveRoots(beadstest.GraphMolecule(info.Store), sourceBeadID, storeRef, storeRef)
		if err != nil {
			t.Fatalf("ListLiveRoots(%s): %v", info.StoreRef, err)
		}
		for _, root := range roots {
			found = append(found, root.ID)
		}
	}
	if !slices.Contains(found, live.ID) {
		t.Fatalf("live-root scan found %v, want the binding-resident root %s; the scan reads a ledger that holds no workflow roots, so the guard answers \"none live\" and workflow-finalize closes the source bead under a running workflow", found, live.ID)
	}
}

// TestSourceWorkflowStoresStayOnTheScopeStoreWithNoRelocation is the
// compatibility half: a city that relocates nothing resolves the same scope
// store the scan always used, and no graph binding is consulted.
func TestSourceWorkflowStoresStayOnTheScopeStoreWithNoRelocation(t *testing.T) {
	cityPath := t.TempDir()
	resetCLIStorageRoutes(t)
	graphStore := beads.NewMemStoreFrom(1000, nil, nil)

	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	stores, err := makeSourceWorkflowStoresLister(cityPath, cfg)()
	if err != nil {
		t.Fatalf("source workflow stores: %v", err)
	}
	if len(stores) == 0 {
		t.Fatal("no source workflow stores to scan")
	}
	for _, info := range stores {
		if info.Store == beads.Store(graphStore) {
			t.Fatal("a city with no [storage] resolved a graph binding for the live-root scan")
		}
		if info.Store == nil {
			t.Fatal("nil store in the live-root scan set")
		}
	}
}
