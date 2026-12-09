package sling

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/runtime"
)

// unfinishedLaunchFixture launches the graph-work formula once under a fresh
// input convoy and returns what a relaunch under the same root key needs.
type unfinishedLaunchFixture struct {
	deps       SlingDeps
	formulaDir string
	agent      config.Agent
	opts       molecule.Options
	rootID     string
	rootKey    string
}

func newUnfinishedLaunchFixture(t *testing.T) unfinishedLaunchFixture {
	t.Helper()
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.CityPath = t.TempDir()
	convoy, err := deps.Store.Create(beads.Bead{Title: "input", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	f := unfinishedLaunchFixture{
		deps:       deps,
		formulaDir: formulaDir,
		agent:      config.Agent{Name: "worker", MaxActiveSessions: intPtr(1)},
		opts:       molecule.Options{Vars: map[string]string{"convoy_id": convoy.ID}},
	}
	res, err := f.launch()
	if err != nil {
		t.Fatalf("first launch: %v", err)
	}
	root, err := deps.Store.Get(res.RootID)
	if err != nil {
		t.Fatal(err)
	}
	f.rootID = root.ID
	f.rootKey = root.Metadata[beadmeta.Graphv2RootKeyMetadataKey]
	if f.rootKey == "" {
		t.Fatalf("root %s carries no %s", root.ID, beadmeta.Graphv2RootKeyMetadataKey)
	}
	return f
}

func (f unfinishedLaunchFixture) launch() (*molecule.Result, error) {
	return InstantiateSlingFormula(context.Background(), "graph-work", []string{f.formulaDir}, f.opts, "", "default", "", f.agent, f.deps)
}

// chainMembers returns the root's own step beads (gc.root_bead_id=root).
func (f unfinishedLaunchFixture) chainMembers(t *testing.T) []beads.Bead {
	t.Helper()
	members, err := f.deps.Store.ListByMetadata(map[string]string{beadmeta.RootBeadIDMetadataKey: f.rootID}, 0, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		t.Fatal(err)
	}
	var out []beads.Bead
	for _, m := range members {
		if m.ID != f.rootID {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		t.Fatalf("root %s has no step beads", f.rootID)
	}
	return out
}

// fenceAsKilledClient rewrites a live bead into the state molecule.Instantiate
// leaves before its activation loop reaches it: readiness-excluded type,
// gc.instantiating set, assignee and routing parked under gc.deferred_*.
func fenceAsKilledClient(t *testing.T, store beads.Store, id string) {
	t.Helper()
	b, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	meta := map[string]string{beadmeta.InstantiatingMetadataKey: "true"}
	update := beads.UpdateOpts{Metadata: meta}
	if !beads.IsReadyExcludedBead(b) {
		typ := b.Type
		if typ == "" {
			typ = "task"
		}
		meta[beadmeta.DeferredTypeMetadataKey] = typ
		gate := "gate"
		update.Type = &gate
	}
	if b.Assignee != "" {
		meta[beadmeta.DeferredAssigneeMetadataKey] = b.Assignee
		empty := ""
		update.Assignee = &empty
	}
	for source, deferred := range map[string]string{
		beadmeta.RoutedToMetadataKey:          beadmeta.DeferredRoutedToMetadataKey,
		beadmeta.ExecutionRoutedToMetadataKey: beadmeta.DeferredExecutionRoutedToMetadataKey,
	} {
		if v := b.Metadata[source]; v != "" {
			meta[deferred] = v
			meta[source] = ""
		}
	}
	if err := store.Update(id, update); err != nil {
		t.Fatal(err)
	}
}

func liveRootsUnderKey(t *testing.T, store beads.Store, key string) []beads.Bead {
	t.Helper()
	var live []beads.Bead
	for _, root := range liveGraphV2Roots(t, store) {
		if root.Metadata[beadmeta.Graphv2RootKeyMetadataKey] == key {
			live = append(live, root)
		}
	}
	return live
}

// TestSlingRelaunchRetiresChainKilledBeforeActivation (#6179 AC-1): a chain
// whose root still carries the instantiation fence never started activation,
// so a same-key relaunch retires it and mints a fresh chain instead of
// adopting it.
func TestSlingRelaunchRetiresChainKilledBeforeActivation(t *testing.T) {
	f := newUnfinishedLaunchFixture(t)
	store := f.deps.Store
	members := f.chainMembers(t)
	fenceAsKilledClient(t, store, f.rootID)
	for _, m := range members {
		fenceAsKilledClient(t, store, m.ID)
	}

	res, err := f.launch()
	if err != nil {
		t.Fatalf("relaunch: %v", err)
	}
	if res.RootID == f.rootID {
		t.Fatalf("relaunch adopted fenced root %s as the live workflow", f.rootID)
	}

	old, err := store.Get(f.rootID)
	if err != nil {
		t.Fatal(err)
	}
	if old.Status != "closed" {
		t.Fatalf("abandoned root %s status = %q, want closed", old.ID, old.Status)
	}
	if got := old.Metadata[beadmeta.MoleculeFailedMetadataKey]; got != "true" {
		t.Fatalf("abandoned root %s molecule_failed = %q, want true", old.ID, got)
	}
	if got := old.Metadata[beadmeta.FailureReasonMetadataKey]; got != molecule.InstantiationAbandonedReason {
		t.Fatalf("abandoned root %s %s = %q, want %q", old.ID, beadmeta.FailureReasonMetadataKey, got, molecule.InstantiationAbandonedReason)
	}
	for _, m := range members {
		got, err := store.Get(m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "closed" {
			t.Fatalf("fenced step %s of abandoned root status = %q, want closed", m.ID, got.Status)
		}
	}

	live := liveRootsUnderKey(t, store, f.rootKey)
	if len(live) != 1 || live[0].ID != res.RootID {
		t.Fatalf("live roots under key = %+v, want only the fresh root %s", live, res.RootID)
	}
	fresh, err := store.Get(res.RootID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Metadata[beadmeta.InstantiatingMetadataKey] != "" {
		t.Fatalf("fresh root %s still fenced", fresh.ID)
	}
}
