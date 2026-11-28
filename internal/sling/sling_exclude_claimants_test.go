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

// metadataParseStore is a store whose read of one bead fails the way a store
// read edge rejects a non-string gc.exclude_claimants.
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
