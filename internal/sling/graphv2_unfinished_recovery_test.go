package sling

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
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
	beadstest.FenceAsUnfinishedInstantiation(t, store, f.rootID)
	for _, m := range members {
		beadstest.FenceAsUnfinishedInstantiation(t, store, m.ID)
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

// activationView is the part of a bead a healthy activation decides: type,
// assignee and every non-empty metadata value (activation clears keys by
// writing "").
type activationView struct {
	Type     string
	Assignee string
	Metadata map[string]string
}

func activationViewOf(b beads.Bead) activationView {
	meta := map[string]string{}
	for k, v := range b.Metadata {
		if v != "" {
			meta[k] = v
		}
	}
	return activationView{Type: b.Type, Assignee: b.Assignee, Metadata: meta}
}

func countAllBeads(t *testing.T, store beads.Store) int {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatal(err)
	}
	return len(all)
}

// TestSlingRelaunchResumesChainKilledDuringActivation (#6179 AC-2): the root
// is activated only after every bead, edge and assignee exists, so a chain
// whose root is live over fenced steps is resumed in place: each step gets
// exactly the values a healthy activation writes, and no bead is created.
func TestSlingRelaunchResumesChainKilledDuringActivation(t *testing.T) {
	f := newUnfinishedLaunchFixture(t)
	store := f.deps.Store
	members := f.chainMembers(t)
	healthy := map[string]activationView{}
	for _, m := range members {
		healthy[m.ID] = activationViewOf(m)
		beadstest.FenceAsUnfinishedInstantiation(t, store, m.ID)
	}
	before := countAllBeads(t, store)

	res, err := f.launch()
	if err != nil {
		t.Fatalf("relaunch: %v", err)
	}
	if res.RootID != f.rootID {
		t.Fatalf("relaunch returned root %s, want the resumed original root %s", res.RootID, f.rootID)
	}
	if after := countAllBeads(t, store); after != before {
		t.Fatalf("bead count %d after resume, want %d (no bead created)", after, before)
	}
	for _, m := range members {
		got, err := store.Get(m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == "closed" {
			t.Fatalf("resumed step %s was closed", m.ID)
		}
		if view := activationViewOf(got); !reflect.DeepEqual(view, healthy[m.ID]) {
			t.Fatalf("resumed step %s = %+v, want the healthy activation %+v", m.ID, view, healthy[m.ID])
		}
	}
	root, err := store.Get(f.rootID)
	if err != nil {
		t.Fatal(err)
	}
	if root.Status == "closed" || root.Metadata[beadmeta.MoleculeFailedMetadataKey] != "" {
		t.Fatalf("resumed root %s = status %q molecule_failed %q, want open and unmarked", root.ID, root.Status, root.Metadata[beadmeta.MoleculeFailedMetadataKey])
	}
}

// TestSlingRelaunchAdoptsRootWhoseOnlyFencedBeadIsAttachOwned (#6179 AC-5): a
// fenced bead owned by an attached sub-DAG has its own recovery, so the
// relaunch adopts the healthy root exactly as before and leaves the bead as
// it was.
func TestSlingRelaunchAdoptsRootWhoseOnlyFencedBeadIsAttachOwned(t *testing.T) {
	f := newUnfinishedLaunchFixture(t)
	store := f.deps.Store
	attached, err := store.Create(beads.Bead{Title: "attached", Type: "task", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey:   f.rootID,
		beadmeta.AttachRootIDMetadataKey: "attach-owner",
	}})
	if err != nil {
		t.Fatal(err)
	}
	beadstest.FenceAsUnfinishedInstantiation(t, store, attached.ID)
	before, err := store.Get(attached.ID)
	if err != nil {
		t.Fatal(err)
	}

	res, err := f.launch()
	if err != nil {
		t.Fatalf("relaunch: %v", err)
	}
	if res.RootID != f.rootID {
		t.Fatalf("relaunch returned root %s, want the healthy root %s adopted", res.RootID, f.rootID)
	}
	after, err := store.Get(attached.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("attach-owned bead %s was written:\n got  %+v\n want %+v", attached.ID, after, before)
	}
}

// stampFailingStore refuses SetMetadataBatch while armed.
type stampFailingStore struct {
	beads.Store
	armed bool
}

func (s *stampFailingStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if s.armed {
		return errRefusedStamp
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

var errRefusedStamp = errorString("refusing the abandonment stamp")

// TestSlingRelaunchFailsClosedWhenRecoveryWriteIsRefused (#6179 AC-6): when
// the store refuses the recovery write, the relaunch returns that error
// naming the root and neither adopts nor mints; a later relaunch against a
// healthy store finishes the recovery and mints a fresh chain.
func TestSlingRelaunchFailsClosedWhenRecoveryWriteIsRefused(t *testing.T) {
	f := newUnfinishedLaunchFixture(t)
	store := f.deps.Store
	beadstest.FenceAsUnfinishedInstantiation(t, store, f.rootID)
	for _, m := range f.chainMembers(t) {
		beadstest.FenceAsUnfinishedInstantiation(t, store, m.ID)
	}
	guard := &stampFailingStore{Store: store, armed: true}
	f.deps.GraphStore = beadstest.Graph(guard)
	before := countAllBeads(t, store)

	res, err := f.launch()
	if !errors.Is(err, errRefusedStamp) {
		t.Fatalf("relaunch = (%+v, %v), want the refused stamp error", res, err)
	}
	if !strings.Contains(err.Error(), f.rootID) {
		t.Fatalf("relaunch error %q does not name root %s", err, f.rootID)
	}
	if after := countAllBeads(t, store); after != before {
		t.Fatalf("bead count %d after the refused recovery, want %d (nothing minted)", after, before)
	}

	guard.armed = false
	res, err = f.launch()
	if err != nil {
		t.Fatalf("relaunch on a healthy store: %v", err)
	}
	if res.RootID == f.rootID {
		t.Fatalf("relaunch adopted fenced root %s", f.rootID)
	}
	old, err := store.Get(f.rootID)
	if err != nil {
		t.Fatal(err)
	}
	if old.Status != "closed" || old.Metadata[beadmeta.FailureReasonMetadataKey] != molecule.InstantiationAbandonedReason {
		t.Fatalf("abandoned root %s = status %q failure_reason %q, want closed and %s", old.ID, old.Status, old.Metadata[beadmeta.FailureReasonMetadataKey], molecule.InstantiationAbandonedReason)
	}
}
