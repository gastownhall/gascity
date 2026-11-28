package sling

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/graphv2"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/runtime"
)

// writeExclusionGraphV2Formula writes a graph.v2 formula with a retried step,
// so the compile synthesizes control beads around the authored work.
func writeExclusionGraphV2Formula(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "excl-work.toml"), []byte(`
formula = "excl-work"
version = 2
contract = "graph.v2"

[[steps]]
id = "implement"
title = "Implement"

[steps.retry]
max_attempts = 2
on_exhausted = "hard_fail"

[[steps]]
id = "review"
title = "Review"
needs = ["implement"]
`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// workflowBeads returns the workflow root and every bead whose gc.root_bead_id
// names it.
func workflowBeads(t *testing.T, store beads.Store, rootID string) []beads.Bead {
	t.Helper()
	root, err := store.Get(rootID)
	if err != nil {
		t.Fatalf("get workflow root %s: %v", rootID, err)
	}
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	out := []beads.Bead{root}
	for _, b := range all {
		if b.ID != rootID && b.Metadata[beadmeta.RootBeadIDMetadataKey] == rootID {
			out = append(out, b)
		}
	}
	return out
}

// A bead slung through a graph.v2 formula hands its exclusion to the workflow
// root and to every bead materialized under it, authored and synthesized.
func TestGraphV2SlingStampsTargetExclusionOnEveryBead(t *testing.T) {
	for _, split := range []bool{false, true} {
		name := "single-store"
		if split {
			name = "split"
		}
		t.Run(name, func(t *testing.T) {
			cfg := graphV2SlingTestConfig(t, writeExclusionGraphV2Formula(t))
			deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
			graph := beads.Store(deps.GraphStore)
			if split {
				deps, _, graph = splitSlingDeps(t, cfg)
			}
			deps.CityPath = t.TempDir()
			src, err := deps.Store.Create(beads.Bead{
				Title: "work", Type: "task", Status: "open",
				Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
			})
			if err != nil {
				t.Fatal(err)
			}

			res, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: src.ID, OnFormula: "excl-work"}, deps, deps.Store)
			if err != nil {
				t.Fatalf("DoSling --on graph.v2: %v", err)
			}
			if res.WorkflowID == "" {
				t.Fatal("WorkflowID empty, want a graph.v2 root")
			}
			created := workflowBeads(t, graph, res.WorkflowID)
			kinds := map[string]bool{}
			for _, b := range created {
				kinds[b.Metadata[beadmeta.KindMetadataKey]] = true
				if !beadmeta.ExcludesClaimant(b.Metadata, "alice") {
					t.Errorf("bead %s (kind %q, title %q) %s = %q, want it to exclude alice",
						b.ID, b.Metadata[beadmeta.KindMetadataKey], b.Title, beadmeta.ExcludeClaimantsMetadataKey, b.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
				}
			}
			if len(created) < 4 || !kinds["retry"] {
				t.Fatalf("workflow materialized %d beads with kinds %v; want the root, authored steps and synthesized control beads", len(created), kinds)
			}
		})
	}
}

// A tracks edge whose member bead no longer exists contributes nothing to the
// root's exclusion set and does not fail the sling.
func TestGraphV2SlingIgnoresDanglingMember(t *testing.T) {
	cfg := graphV2SlingTestConfig(t, writeExclusionGraphV2Formula(t))
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.CityPath = t.TempDir()
	convoy, err := deps.Store.Create(beads.Bead{
		Title: "convoy", Type: "convoy",
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	member, err := deps.Store.Create(beads.Bead{Title: "member", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if err := deps.Store.DepAdd(convoy.ID, member.ID, "tracks"); err != nil {
		t.Fatal(err)
	}
	if err := deps.Store.DepAdd(convoy.ID, "gc-missing-member", "tracks"); err != nil {
		t.Fatal(err)
	}

	res, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: convoy.ID, OnFormula: "excl-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling convoy with a dangling member: %v", err)
	}
	root, err := deps.GraphStore.Get(res.WorkflowID)
	if err != nil {
		t.Fatalf("get root: %v", err)
	}
	if got := root.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice" {
		t.Fatalf("root %s = %q, want alice", beadmeta.ExcludeClaimantsMetadataKey, got)
	}
}

// newExclusionConvoy creates an input convoy with the given own exclusion and
// one open tracked member per member exclusion.
func newExclusionConvoy(t *testing.T, store beads.Store, convoyExclusion string, memberExclusions ...string) (convoyID string, memberIDs []string) {
	t.Helper()
	convoy, err := store.Create(beads.Bead{
		Title: "convoy", Type: "convoy",
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: convoyExclusion},
	})
	if err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	for _, exclusion := range memberExclusions {
		member, err := store.Create(beads.Bead{
			Title: "member", Type: "task", Status: "open",
			Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: exclusion},
		})
		if err != nil {
			t.Fatalf("create member: %v", err)
		}
		if err := store.DepAdd(convoy.ID, member.ID, "tracks"); err != nil {
			t.Fatalf("track member: %v", err)
		}
		memberIDs = append(memberIDs, member.ID)
	}
	return convoy.ID, memberIDs
}

// instantiateExclusionFormula compiles excl-work for convoyID, lets author
// edit the compiled root step, and instantiates it through sling's single
// graph instantiation chokepoint.
func instantiateExclusionFormula(t *testing.T, deps SlingDeps, formulaDir, convoyID string, author func(root *formula.RecipeStep)) (*molecule.Result, error) {
	t.Helper()
	vars := map[string]string{graphv2.ConvoyIDVar: convoyID}
	recipe, err := formula.CompileWithoutRuntimeVarValidation(context.Background(), "excl-work", []string{formulaDir}, vars)
	if err != nil {
		t.Fatalf("compile excl-work: %v", err)
	}
	if author != nil {
		author(&recipe.Steps[0])
	}
	return InstantiateCompiledSlingFormula(context.Background(), recipe, "excl-work", molecule.Options{Vars: vars}, "", "", "", slingWorker(), deps)
}

// The workflow root's exclusion is the sorted union of the formula root's
// authored members, the input convoy's and every tracked member's.
func TestGraphV2SlingUnionsConvoyAndMemberExclusions(t *testing.T) {
	formulaDir := writeExclusionGraphV2Formula(t)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.CityPath = t.TempDir()
	convoyID, _ := newExclusionConvoy(t, deps.Store, "alice", "bob", "carol, alice")

	res, err := instantiateExclusionFormula(t, deps, formulaDir, convoyID, func(root *formula.RecipeStep) {
		if root.Metadata == nil {
			root.Metadata = map[string]string{}
		}
		root.Metadata[beadmeta.ExcludeClaimantsMetadataKey] = "dave"
	})
	if err != nil {
		t.Fatalf("instantiate excl-work: %v", err)
	}
	root, err := deps.GraphStore.Get(res.RootID)
	if err != nil {
		t.Fatalf("get root: %v", err)
	}
	if got, want := root.Metadata[beadmeta.ExcludeClaimantsMetadataKey], "alice,bob,carol,dave"; got != want {
		t.Fatalf("root %s = %q, want %q", beadmeta.ExcludeClaimantsMetadataKey, got, want)
	}
}

// A closed member the input convoy still tracks keeps restricting its
// claimants: its exclusion joins the root's union next to an open,
// unrestricted member, and reaches every workflow bead.
func TestGraphV2SlingUnionsClosedMemberExclusion(t *testing.T) {
	formulaDir := writeExclusionGraphV2Formula(t)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.CityPath = t.TempDir()
	convoyID, memberIDs := newExclusionConvoy(t, deps.Store, "", "alice", "")
	if err := deps.Store.Close(memberIDs[0]); err != nil {
		t.Fatalf("close member %s: %v", memberIDs[0], err)
	}

	res, err := instantiateExclusionFormula(t, deps, formulaDir, convoyID, nil)
	if err != nil {
		t.Fatalf("instantiate excl-work: %v", err)
	}
	created := workflowBeads(t, deps.GraphStore, res.RootID)
	if len(created) < 4 {
		t.Fatalf("workflow materialized %d beads, want the root, authored steps and synthesized control beads", len(created))
	}
	for _, b := range created {
		if got := b.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice" {
			t.Errorf("bead %s (kind %q, title %q) %s = %q, want alice from closed member %s",
				b.ID, b.Metadata[beadmeta.KindMetadataKey], b.Title, beadmeta.ExcludeClaimantsMetadataKey, got, memberIDs[0])
		}
	}
}

// metadataParseStore is a store whose read of one bead fails the way the native
// store refuses a metadata column that is not a JSON object.
type metadataParseStore struct {
	*beads.MemStore
	malformed string
}

func (s *metadataParseStore) Get(id string) (beads.Bead, error) {
	if id == s.malformed {
		return beads.Bead{}, fmt.Errorf("parsing metadata for bead %q: %w", id, beads.ErrMetadataParse)
	}
	return s.MemStore.Get(id)
}

// A tracked member whose exclusion cannot be read fails the sling, naming the
// member, before any workflow bead exists: an unreadable exclusion must not
// silently drop out of the root's union.
func TestGraphV2SlingRejectsMalformedMemberExclusion(t *testing.T) {
	cfg := graphV2SlingTestConfig(t, writeExclusionGraphV2Formula(t))
	mem := beads.NewMemStore()
	store := &metadataParseStore{MemStore: mem}
	deps := withStore(testDeps(cfg, runtime.NewFake(), newFakeRunner().run), store)
	deps.CityPath = t.TempDir()
	convoyID, memberIDs := newExclusionConvoy(t, mem, "alice", "bob", "carol")
	store.malformed = memberIDs[1]
	before, err := mem.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}

	_, err = DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: convoyID, OnFormula: "excl-work"}, deps, deps.Store)
	if err == nil {
		t.Fatalf("DoSling succeeded with member %s's exclusion unreadable", store.malformed)
	}
	if !errors.Is(err, beads.ErrMetadataParse) || !strings.Contains(err.Error(), store.malformed) {
		t.Fatalf("DoSling error = %v, want it to name member %s and wrap ErrMetadataParse", err, store.malformed)
	}
	after, err := mem.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	for _, b := range after[len(before):] {
		t.Errorf("failed sling left bead %s (kind %q, title %q)", b.ID, b.Metadata[beadmeta.KindMetadataKey], b.Title)
	}
}

// A tracked member whose exclusion excludes every claimant
// (beadmeta.ExcludeEveryClaimant, how the store read edges render a stored
// value that is not a string) fails the sling, naming the member and its
// repair, before any workflow bead exists: every bead would inherit the member,
// and no one could claim one.
func TestGraphV2SlingRefusesMemberNoClaimantCanTake(t *testing.T) {
	cfg := graphV2SlingTestConfig(t, writeExclusionGraphV2Formula(t))
	store := beads.NewMemStore()
	deps := withStore(testDeps(cfg, runtime.NewFake(), newFakeRunner().run), store)
	deps.CityPath = t.TempDir()
	convoyID, memberIDs := newExclusionConvoy(t, store, "alice", "bob", "carol, "+beadmeta.ExcludeEveryClaimant)
	before, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}

	_, err = DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: convoyID, OnFormula: "excl-work"}, deps, deps.Store)
	if err == nil {
		t.Fatalf("DoSling succeeded over member %s, which excludes every claimant", memberIDs[1])
	}
	for _, want := range []string{memberIDs[1], "excludes every claimant", "bd update " + memberIDs[1] + " --set-metadata"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("DoSling error = %v, want it to contain %q", err, want)
		}
	}
	after, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	for _, b := range after[len(before):] {
		t.Errorf("refused sling left bead %s (kind %q, title %q)", b.ID, b.Metadata[beadmeta.KindMetadataKey], b.Title)
	}
}

// spoiledMemberCases are the ways a tracked member can change after its
// convoy's graph.v2 workflow launched so that reading the input again refuses
// a launch: the member now excludes every claimant, or its read now fails.
func spoiledMemberCases() []struct {
	name  string
	spoil func(t *testing.T, store *metadataParseStore, memberID string)
} {
	return []struct {
		name  string
		spoil func(t *testing.T, store *metadataParseStore, memberID string)
	}{
		{name: "member now excludes every claimant", spoil: func(t *testing.T, store *metadataParseStore, memberID string) {
			if err := store.SetMetadata(memberID, beadmeta.ExcludeClaimantsMetadataKey, beadmeta.ExcludeEveryClaimant); err != nil {
				t.Fatalf("set member %s exclusion: %v", memberID, err)
			}
		}},
		{name: "member read now fails", spoil: func(_ *testing.T, store *metadataParseStore, memberID string) {
			store.malformed = memberID
		}},
	}
}

// A same-formula re-sling of a convoy whose graph.v2 workflow is live returns
// the live root without reading the input again: the live root already
// carries the input's exclusions, so a member that has since come to exclude
// every claimant, or whose read now fails, does not turn the idempotent
// re-sling into a launch refusal.
func TestGraphV2ReslingOfALiveConvoyWorkflowReturnsTheLiveRoot(t *testing.T) {
	for _, tc := range spoiledMemberCases() {
		t.Run(tc.name, func(t *testing.T) {
			cfg := graphV2SlingTestConfig(t, writeExclusionGraphV2Formula(t))
			store := &metadataParseStore{MemStore: beads.NewMemStore()}
			deps := withStore(testDeps(cfg, runtime.NewFake(), newFakeRunner().run), store)
			deps.CityPath = t.TempDir()
			convoyID, memberIDs := newExclusionConvoy(t, store.MemStore, "alice", "bob")
			first, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: convoyID, OnFormula: "excl-work"}, deps, deps.Store)
			if err != nil {
				t.Fatalf("first DoSling: %v", err)
			}
			if first.WorkflowID == "" {
				t.Fatal("first DoSling WorkflowID empty, want a graph.v2 root")
			}

			tc.spoil(t, store, memberIDs[0])
			second, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: convoyID, OnFormula: "excl-work"}, deps, deps.Store)
			if err != nil {
				t.Fatalf("re-sling of convoy %s while workflow %s is live: %v", convoyID, first.WorkflowID, err)
			}
			if second.WorkflowID != first.WorkflowID {
				t.Fatalf("re-sling returned workflow %q, want the live root %q", second.WorkflowID, first.WorkflowID)
			}
		})
	}
}

// A forced re-sling of a convoy whose graph.v2 workflow is live reads the
// input for the root it would create, and a refused read fails the sling
// before the forced replace closes the live root: the live root stays open,
// with no graphv2_force_replaced reason, so the refusal leaves the workflow
// running rather than none.
func TestGraphV2ForcedReslingRefusalKeepsTheLiveRoot(t *testing.T) {
	for _, tc := range spoiledMemberCases() {
		t.Run(tc.name, func(t *testing.T) {
			cfg := graphV2SlingTestConfig(t, writeExclusionGraphV2Formula(t))
			store := &metadataParseStore{MemStore: beads.NewMemStore()}
			deps := withStore(testDeps(cfg, runtime.NewFake(), newFakeRunner().run), store)
			deps.CityPath = t.TempDir()
			convoyID, memberIDs := newExclusionConvoy(t, store.MemStore, "alice", "bob")
			first, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: convoyID, OnFormula: "excl-work"}, deps, deps.Store)
			if err != nil {
				t.Fatalf("first DoSling: %v", err)
			}
			if first.WorkflowID == "" {
				t.Fatal("first DoSling WorkflowID empty, want a graph.v2 root")
			}

			tc.spoil(t, store, memberIDs[0])
			_, err = DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: convoyID, OnFormula: "excl-work", Force: true}, deps, deps.Store)
			if err == nil {
				t.Fatalf("forced re-sling of convoy %s succeeded over spoiled member %s", convoyID, memberIDs[0])
			}
			if !strings.Contains(err.Error(), memberIDs[0]) {
				t.Fatalf("forced re-sling error = %v, want it to name member %s", err, memberIDs[0])
			}
			root, err := store.Get(first.WorkflowID)
			if err != nil {
				t.Fatalf("get live root %s: %v", first.WorkflowID, err)
			}
			if root.Status == "closed" || root.Metadata[beadmeta.FailureReasonMetadataKey] == "graphv2_force_replaced" {
				t.Fatalf("refused forced re-sling left live root %s status=%s %s=%q, want it open and not replaced",
					root.ID, root.Status, beadmeta.FailureReasonMetadataKey, root.Metadata[beadmeta.FailureReasonMetadataKey])
			}
		})
	}
}
