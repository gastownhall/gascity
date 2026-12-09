package sling

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/runtime"
)

// TestExistingGraphV2RootTakesOnlyARoot (architecture B): a task carrying a
// launch's gc.graphv2_root_key neither stands in for its root nor makes the
// launch ambiguous ("multiple live roots"): with none, the launch mints;
// with the real root, it resumes that one.
func TestExistingGraphV2RootTakesOnlyARoot(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{Steps: []formula.RecipeStep{{ID: "root", Metadata: map[string]string{beadmeta.Graphv2RootKeyMetadataKey: "k"}}}}
	if _, err := store.Create(beads.Bead{Title: "forged", Type: "task", Metadata: map[string]string{beadmeta.Graphv2RootKeyMetadataKey: "k"}}); err != nil {
		t.Fatal(err)
	}
	if got, err := existingGraphV2Root(beadstest.Graph(store), recipe); err != nil || got != nil {
		t.Fatalf("existingGraphV2Root = %+v (%v), want none", got, err)
	}
	root, err := store.Create(beads.Bead{Title: "root", Type: "task", Metadata: map[string]string{beadmeta.Graphv2RootKeyMetadataKey: "k", beadmeta.KindMetadataKey: beadmeta.KindWorkflow, beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2}})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := existingGraphV2Root(beadstest.Graph(store), recipe); err != nil || got == nil || got.RootID != root.ID {
		t.Fatalf("existingGraphV2Root = %+v (%v), want %s", got, err, root.ID)
	}
}

// TestDoSlingBatchRefusesAControllerOwnedChild (architecture B, the #7742
// review): a convoy tracking a controller-owned row (a session row, a
// startup-health episode, a convergence root) slings its work children and
// refuses each owned one on its own, untouched, with sling's force too.
func TestDoSlingBatchRefusesAControllerOwnedChild(t *testing.T) {
	for _, force := range []bool{false, true} {
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		store := deps.Store
		convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
		if err != nil {
			t.Fatal(err)
		}
		work, err := store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.DepAdd(convoy.ID, work.ID, "tracks"); err != nil {
			t.Fatal(err)
		}
		owned := map[string]beads.Bead{}
		for _, typ := range []string{"startup-health-episode", "Convergence", "task", "message", "order-run"} {
			b, err := store.Create(beads.Bead{Title: typ, Type: "task", Status: "open"})
			if err != nil {
				t.Fatal(err)
			}
			switch typ {
			case "task":
				if err := store.Update(b.ID, beads.UpdateOpts{Labels: []string{"gc:session"}}); err != nil {
					t.Fatal(err)
				}
			case "order-run": // a coordination row by its run label (the #7766 review)
				if err := store.Update(b.ID, beads.UpdateOpts{Labels: []string{"order-run:digest"}}); err != nil {
					t.Fatal(err)
				}
			default:
				if err := store.Update(b.ID, beads.UpdateOpts{Type: &typ}); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.DepAdd(convoy.ID, b.ID, "tracks"); err != nil {
				t.Fatal(err)
			}
			owned[b.ID], _ = store.Get(b.ID)
		}
		a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
		result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: convoy.ID, Force: force}, deps, store)
		if err != nil && result.Routed == 0 {
			t.Fatalf("force %t: DoSlingBatch: %v", force, err)
		}
		if result.Routed != 1 || result.Failed != len(owned) {
			t.Fatalf("force %t: routed %d failed %d, want 1 and %d", force, result.Routed, result.Failed, len(owned))
		}
		for _, c := range result.Children {
			if before, ok := owned[c.BeadID]; ok {
				if !c.Failed || !strings.Contains(c.FailReason, "is owned") {
					t.Fatalf("force %t: owned child %+v, want refused", force, c)
				}
				if got, _ := store.Get(c.BeadID); got.Assignee != before.Assignee || got.Status != before.Status || !maps.Equal(got.Metadata, before.Metadata) {
					t.Fatalf("force %t: owned child %+v -> %+v, want untouched", force, before, got)
				}
			}
		}
	}
}

// fenceUnfinishedBead re-creates on a live bead the state a client killed
// mid-instantiation leaves (#6179): open, gc.instantiating=true, type and
// routing moved under the gc.deferred_* keys, exactly as fenceGraphWorkflowBead
// writes them pre-Create. The bead's healthy values are returned so a test can
// assert a resume restored them.
func fenceUnfinishedBead(t *testing.T, store beads.Store, id string) beads.Bead {
	t.Helper()
	b, err := store.Get(id)
	if err != nil {
		t.Fatalf("reading %s to fence: %v", id, err)
	}
	meta := map[string]string{
		beadmeta.InstantiatingMetadataKey: "true",
		beadmeta.DeferredTypeMetadataKey:  b.Type,
	}
	if routed := b.Metadata[beadmeta.RoutedToMetadataKey]; routed != "" {
		meta[beadmeta.DeferredRoutedToMetadataKey] = routed
		meta[beadmeta.RoutedToMetadataKey] = ""
	}
	if routed := b.Metadata[beadmeta.ExecutionRoutedToMetadataKey]; routed != "" {
		meta[beadmeta.DeferredExecutionRoutedToMetadataKey] = routed
		meta[beadmeta.ExecutionRoutedToMetadataKey] = ""
	}
	empty := ""
	gate := "gate"
	update := beads.UpdateOpts{Type: &gate, Metadata: meta}
	if b.Assignee != "" {
		meta[beadmeta.DeferredAssigneeMetadataKey] = b.Assignee
		update.Assignee = &empty
	}
	if err := store.Update(id, update); err != nil {
		t.Fatalf("fencing %s: %v", id, err)
	}
	return b
}

// unfinishedChainFixture returns a store holding one graph.v2 workflow chain
// under key k in the shape a client killed mid-instantiation leaves (#6179).
// rootFenced names whether the root itself is still fenced (killed before the
// activation loop) or already activated over a fenced step (killed inside it).
func unfinishedChainFixture(t *testing.T, key string, rootFenced bool) (store *beads.MemStore, root, step beads.Bead) {
	t.Helper()
	store = beads.NewMemStore()
	rootMeta := map[string]string{
		beadmeta.Graphv2RootKeyMetadataKey:  key,
		beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
	}
	root, err := store.Create(beads.Bead{Title: "root", Type: "task", Metadata: rootMeta})
	if err != nil {
		t.Fatal(err)
	}
	step, err = store.Create(beads.Bead{Title: "step", Type: "task", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey: root.ID,
	}})
	if err != nil {
		t.Fatal(err)
	}
	fenceUnfinishedBead(t, store, step.ID)
	if rootFenced {
		fenceUnfinishedBead(t, store, root.ID)
	}
	return store, root, step
}

// TestExistingGraphV2RootRefusesAnUnfinishedChain (#6179): a chain left fenced by a
// client killed mid-instantiation (gc.instantiating=true, never
// molecule_failed) is not a live workflow, so the same-key idempotent lookup
// must not adopt it — whether the root itself is still fenced or the root was
// activated over a step that is still fenced.
func TestExistingGraphV2RootRefusesAnUnfinishedChain(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rootFenced bool
	}{
		{name: "whole chain fenced", rootFenced: true},
		{name: "root activated over fenced step", rootFenced: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, _, step := unfinishedChainFixture(t, "k", tc.rootFenced)
			recipe := &formula.Recipe{Steps: []formula.RecipeStep{{ID: "root", Metadata: map[string]string{beadmeta.Graphv2RootKeyMetadataKey: "k"}}}}
			got, err := existingGraphV2Root(beadstest.Graph(store), recipe)
			if err == nil && got != nil {
				t.Fatalf("same-key launch adopted root %s as the live workflow while bead %s of that chain is still fenced (gc.instantiating=true, no molecule_failed)", got.RootID, step.ID)
			}
		})
	}
}

// TestSlingLaunchRetiresAFencedRootAndMintsAFreshChain (#6179, AC-1): a root
// left fenced by a client killed mid-instantiation is abandoned, not live
// work: launching the same key again retires it (molecule_failed,
// instantiation_abandoned, subtree closed) and instantiates a fresh chain that
// is the only open root under the key.
func TestSlingLaunchRetiresAFencedRootAndMintsAFreshChain(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps, work, graph := splitSlingDeps(t, cfg)
	deps.CityPath = t.TempDir()

	convoy, err := work.Create(beads.Bead{Title: "input", Type: "convoy"})
	if err != nil {
		t.Fatalf("creating the input convoy: %v", err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	first, err := DoSling(SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("first launch: %v", err)
	}
	if first.WorkflowID == "" {
		t.Fatal("the first launch started no workflow; there is nothing to abandon")
	}
	// Kill-mid-instantiation shape: the root itself never activated.
	fenceUnfinishedBead(t, graph, first.WorkflowID)
	step, err := graph.ListByMetadata(map[string]string{beadmeta.RootBeadIDMetadataKey: first.WorkflowID}, 0)
	if err != nil || len(step) == 0 {
		t.Fatalf("listing the chain's steps: %v (%d)", err, len(step))
	}
	for _, s := range step {
		fenceUnfinishedBead(t, graph, s.ID)
	}

	second, err := DoSling(SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("relaunch over the abandoned chain: %v", err)
	}
	if second.WorkflowID == "" || second.WorkflowID == first.WorkflowID {
		t.Fatalf("relaunch returned workflow %q, want a fresh root beside the retired %s", second.WorkflowID, first.WorkflowID)
	}
	retired, err := graph.Get(first.WorkflowID)
	if err != nil {
		t.Fatal(err)
	}
	if retired.Status != "closed" {
		t.Errorf("abandoned root %s status = %q, want closed", retired.ID, retired.Status)
	}
	if got := retired.Metadata[beadmeta.MoleculeFailedMetadataKey]; got != "true" {
		t.Errorf("abandoned root molecule_failed = %q, want true", got)
	}
	if got := retired.Metadata[beadmeta.FailureReasonMetadataKey]; got != "instantiation_abandoned" {
		t.Errorf("abandoned root gc.failure_reason = %q, want %q", got, "instantiation_abandoned")
	}
	if got := retired.Metadata[beadmeta.OutcomeMetadataKey]; got != beadmeta.OutcomeSkipped {
		t.Errorf("abandoned root gc.outcome = %q, want %q", got, beadmeta.OutcomeSkipped)
	}
	for _, s := range step {
		after, err := graph.Get(s.ID)
		if err != nil {
			t.Fatal(err)
		}
		if after.Status != "closed" {
			t.Errorf("fenced step %s status = %q, want closed with the retired chain", s.ID, after.Status)
		}
	}
	if live := liveGraphV2Roots(t, graph); len(live) != 1 || live[0].ID != second.WorkflowID {
		ids := make([]string, 0, len(live))
		for _, r := range live {
			ids = append(ids, r.ID)
		}
		t.Fatalf("live graph.v2 roots = %v, want exactly the fresh root %s", ids, second.WorkflowID)
	}
}

// TestCollectAttachedBeadsSkipsAControllerOwnedRow (the #7742 review): an
// owned row a parent's molecule_id or workflow_id names, or an owned child
// marked as an attached root, is no attachment: no autoclose, sling force,
// burn or GC that walks attachments sees it; a real attachment is returned.
func TestCollectAttachedBeadsSkipsAControllerOwnedRow(t *testing.T) {
	store := beads.NewMemStore()
	parent, err := store.Create(beads.Bead{Title: "work", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	ownedBy := func(typ string, labels []string, meta map[string]string, parentID string) beads.Bead {
		b, err := store.Create(beads.Bead{Title: "owned", Type: "task", Labels: labels, Metadata: meta, ParentID: parentID})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Update(b.ID, beads.UpdateOpts{Type: &typ}); err != nil {
			t.Fatal(err)
		}
		return b
	}
	byMolecule := ownedBy("session", []string{"gc:session"}, nil, "")
	byWorkflow := ownedBy("startup-health-episode", nil, nil, "")
	ownedChild := ownedBy("convergence", nil, map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow}, parent.ID)
	attached, err := store.Create(beads.Bead{Title: "wf", Type: "task", ParentID: parent.ID, Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadataBatch(parent.ID, map[string]string{beadmeta.MoleculeIDMetadataKey: byMolecule.ID, "workflow_id": byWorkflow.ID}); err != nil {
		t.Fatal(err)
	}
	parent, _ = store.Get(parent.ID)
	got, err := CollectAttachedBeads(parent, store, store)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != attached.ID {
		ids := make([]string, 0, len(got))
		for _, b := range got {
			ids = append(ids, b.ID)
		}
		t.Fatalf("attachments %v, want only %s (owned %s %s %s skipped)", ids, attached.ID, byMolecule.ID, byWorkflow.ID, ownedChild.ID)
	}
}

// assertBeadMatchesHealthyActivation checks that bead id carries exactly the
// values a healthy activation writes: the pre-fence type, assignee and routing
// metadata restored, and neither the fence key nor any gc.deferred_* key left.
func assertBeadMatchesHealthyActivation(t *testing.T, store beads.Store, id string, healthy beads.Bead) {
	t.Helper()
	after, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if after.Type != healthy.Type || after.Assignee != healthy.Assignee {
		t.Errorf("bead %s type/assignee = %q/%q, want the healthy %q/%q", id, after.Type, after.Assignee, healthy.Type, healthy.Assignee)
	}
	if got, want := after.Metadata[beadmeta.RoutedToMetadataKey], healthy.Metadata[beadmeta.RoutedToMetadataKey]; got != want {
		t.Errorf("bead %s gc.routed_to = %q, want the healthy %q", id, got, want)
	}
	if got, want := after.Metadata[beadmeta.ExecutionRoutedToMetadataKey], healthy.Metadata[beadmeta.ExecutionRoutedToMetadataKey]; got != want {
		t.Errorf("bead %s gc.execution_routed_to = %q, want the healthy %q", id, got, want)
	}
	if got := after.Metadata[beadmeta.InstantiatingMetadataKey]; got != "" {
		t.Errorf("bead %s gc.instantiating = %q, want cleared", id, got)
	}
	for _, key := range []string{
		beadmeta.DeferredTypeMetadataKey,
		beadmeta.DeferredAssigneeMetadataKey,
		beadmeta.DeferredRoutedToMetadataKey,
		beadmeta.DeferredExecutionRoutedToMetadataKey,
	} {
		if got := after.Metadata[key]; got != "" {
			t.Errorf("bead %s %s = %q, want cleared", id, key, got)
		}
	}
}

// TestSlingLaunchResumesARootActivatedOverFencedSteps (#6179, AC-2): a root
// activated over steps still carrying the fence is resumable, not failed work:
// every create, wire and assignee write completed before the creator died
// inside the activation loop. Launching the same key again replays activation
// — each fenced step carries exactly the values a healthy activation writes —
// returns the original root and creates no bead.
func TestSlingLaunchResumesARootActivatedOverFencedSteps(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps, work, graph := splitSlingDeps(t, cfg)
	deps.CityPath = t.TempDir()

	convoy, err := work.Create(beads.Bead{Title: "input", Type: "convoy"})
	if err != nil {
		t.Fatalf("creating the input convoy: %v", err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	first, err := DoSling(SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("first launch: %v", err)
	}
	if first.WorkflowID == "" {
		t.Fatal("the first launch started no workflow; there is nothing to resume")
	}
	steps, err := graph.ListByMetadata(map[string]string{beadmeta.RootBeadIDMetadataKey: first.WorkflowID}, 0)
	if err != nil || len(steps) == 0 {
		t.Fatalf("listing the chain's steps: %v (%d)", err, len(steps))
	}
	// The root activated; the creator died inside the activation loop, so the
	// steps still carry the fence.
	healthy := make(map[string]beads.Bead, len(steps))
	for _, s := range steps {
		healthy[s.ID] = fenceUnfinishedBead(t, graph, s.ID)
	}

	second, err := DoSling(SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("relaunch over the resumable chain: %v", err)
	}
	if second.WorkflowID != first.WorkflowID {
		t.Fatalf("relaunch returned workflow %q, want the original root %q resumed with no bead created", second.WorkflowID, first.WorkflowID)
	}
	for _, s := range steps {
		assertBeadMatchesHealthyActivation(t, graph, s.ID, healthy[s.ID])
	}
	if live := liveGraphV2Roots(t, graph); len(live) != 1 || live[0].ID != first.WorkflowID {
		ids := make([]string, 0, len(live))
		for _, r := range live {
			ids = append(ids, r.ID)
		}
		t.Fatalf("live graph.v2 roots = %v, want only the resumed root %s", ids, first.WorkflowID)
	}
}

// errStampWriteRefused is the sentinel a stampFailingStore returns from the
// write the retirement stamp makes, so a test can prove the launch path
// surfaces that store error rather than swallowing it.
var errStampWriteRefused = errors.New("stamp write refused by test store")

// stampFailingStore is a graph store whose SetMetadataBatch fails for one
// bead id only — the retire stamp RecoverKeyedRoots writes on an abandoned
// root. Every other write passes through.
type stampFailingStore struct {
	beads.Store
	failID string
}

func (s *stampFailingStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if id == s.failID {
		return errStampWriteRefused
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

// TestSlingLaunchRecoveryStoreErrorAdoptsNothing (#6179, AC-6): when the
// recovery pass's retire stamp fails, the relaunch returns an error that
// wraps the store error and names the abandoned root, adopts the fenced chain
// as nothing, mints nothing, and a later run against the healthy store
// completes the same recovery.
func TestSlingLaunchRecoveryStoreErrorAdoptsNothing(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps, work, graph := splitSlingDeps(t, cfg)
	deps.CityPath = t.TempDir()

	convoy, err := work.Create(beads.Bead{Title: "input", Type: "convoy"})
	if err != nil {
		t.Fatalf("creating the input convoy: %v", err)
	}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	first, err := DoSling(SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("first launch: %v", err)
	}
	if first.WorkflowID == "" {
		t.Fatal("the first launch started no workflow; there is nothing to abandon")
	}
	// Kill-mid-instantiation shape: the whole chain is still fenced.
	fenceUnfinishedBead(t, graph, first.WorkflowID)
	steps, err := graph.ListByMetadata(map[string]string{beadmeta.RootBeadIDMetadataKey: first.WorkflowID}, 0)
	if err != nil || len(steps) == 0 {
		t.Fatalf("listing the chain's steps: %v (%d)", err, len(steps))
	}
	for _, s := range steps {
		fenceUnfinishedBead(t, graph, s.ID)
	}
	fencedRoot, err := graph.Get(first.WorkflowID)
	if err != nil {
		t.Fatal(err)
	}

	flakyDeps := deps
	flakyDeps.GraphStore = beadstest.Graph(&stampFailingStore{Store: graph, failID: first.WorkflowID})
	_, err = DoSling(SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}, flakyDeps, flakyDeps.Store)
	if err == nil {
		t.Fatal("relaunch over the abandoned chain succeeded despite the failing retire stamp")
	}
	if !errors.Is(err, errStampWriteRefused) {
		t.Fatalf("relaunch error = %v, want it to wrap the store error %v", err, errStampWriteRefused)
	}
	if !strings.Contains(err.Error(), first.WorkflowID) {
		t.Fatalf("relaunch error %q does not name the abandoned root %s", err, first.WorkflowID)
	}
	// Nothing was adopted or minted: the fenced chain is untouched and is
	// still the only live root under the key.
	still, err := graph.Get(first.WorkflowID)
	if err != nil {
		t.Fatal(err)
	}
	if still.Revision != fencedRoot.Revision || still.Type != fencedRoot.Type || still.Status != fencedRoot.Status {
		t.Errorf("abandoned root after the failed pass = status %q type %q revision %d, want the untouched fence (status %q type %q revision %d)", still.Status, still.Type, still.Revision, fencedRoot.Status, fencedRoot.Type, fencedRoot.Revision)
	}
	if got := still.Metadata[beadmeta.MoleculeFailedMetadataKey]; got == "true" {
		t.Error("abandoned root carries molecule_failed although the retire stamp failed")
	}
	if live := liveGraphV2Roots(t, graph); len(live) != 1 || live[0].ID != first.WorkflowID {
		ids := make([]string, 0, len(live))
		for _, r := range live {
			ids = append(ids, r.ID)
		}
		t.Fatalf("live graph.v2 roots after the failed pass = %v, want only the untouched %s", ids, first.WorkflowID)
	}

	// A later run against the healthy store completes the same recovery.
	second, err := DoSling(SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("relaunch over the abandoned chain with a healthy store: %v", err)
	}
	if second.WorkflowID == "" || second.WorkflowID == first.WorkflowID {
		t.Fatalf("healthy relaunch returned workflow %q, want a fresh root beside the retired %s", second.WorkflowID, first.WorkflowID)
	}
	retired, err := graph.Get(first.WorkflowID)
	if err != nil {
		t.Fatal(err)
	}
	if retired.Status != "closed" {
		t.Errorf("abandoned root %s status = %q, want closed", retired.ID, retired.Status)
	}
	if got := retired.Metadata[beadmeta.MoleculeFailedMetadataKey]; got != "true" {
		t.Errorf("abandoned root molecule_failed = %q, want true", got)
	}
}
