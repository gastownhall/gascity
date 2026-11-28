package sling

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/runtime"
)

// A graph.v2 workflow materialized from an input that carries
// gc.exclude_claimants keeps the restriction everywhere: the workflow root,
// every authored step and every synthesized bead under it inherit the input's
// union, so an excluded identity cannot claim a step it could not claim on the
// input bead (AGENTS.md layering invariant).

// graphV2ExclusionBeads returns every bead belonging to workflow root: the
// root itself and every bead stamped with its gc.root_bead_id.
func graphV2ExclusionBeads(t *testing.T, graph beads.Store, rootID string) []beads.Bead {
	t.Helper()
	all, err := graph.List(beads.ListQuery{IncludeClosed: true, TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		t.Fatalf("listing graph store: %v", err)
	}
	var out []beads.Bead
	for _, b := range all {
		if b.ID == rootID || b.Metadata[beadmeta.RootBeadIDMetadataKey] == rootID {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		t.Fatalf("no beads found under workflow root %s", rootID)
	}
	return out
}

func TestGraphV2SlingStampsTargetExclusionOnEveryBead(t *testing.T) {
	for _, split := range []bool{false, true} {
		name := "single-store"
		if split {
			name = "split"
		}
		t.Run(name, func(t *testing.T) {
			cfg := graphV2SlingTestConfig(t, writeInitiatorGraphV2Formula(t))
			deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
			graph := beads.Store(deps.GraphStore)
			if split {
				deps, _, graph = splitSlingDeps(t, cfg)
			}
			deps.CityPath = t.TempDir()
			src, err := deps.Store.Create(beads.Bead{
				Title:    "work",
				Type:     "task",
				Status:   "open",
				Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
			})
			if err != nil {
				t.Fatal(err)
			}

			res, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: src.ID, OnFormula: "graph-work"}, deps, deps.Store)
			if err != nil {
				t.Fatalf("DoSling --on graph.v2: %v", err)
			}
			if res.WorkflowID == "" {
				t.Fatal("WorkflowID empty, want a graph.v2 root")
			}
			for _, b := range graphV2ExclusionBeads(t, graph, res.WorkflowID) {
				requireExcludesClaimant(t, b, "alice", true)
				requireExcludesClaimant(t, b, "bob", false)
			}
		})
	}
}

func requireExcludesClaimant(t *testing.T, b beads.Bead, identity string, want bool) {
	t.Helper()
	if got := beadmeta.ExcludesClaimant(b.Metadata, identity); got != want {
		t.Errorf("bead %s (%s) gc.exclude_claimants excludes %s = %v, want %v (value %q)",
			b.ID, b.Title, identity, got, want, b.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
	}
}

// writeExclusionAuthoringGraphV2Formula is graph-work whose step authors its
// own exclusion member (dave). The workflow root is synthesized by the
// compiler, so a step-authored exclusion lands on the step, not the root.
func writeExclusionAuthoringGraphV2Formula(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "graph-work.toml"), []byte(`
formula = "graph-work"
version = 2
contract = "graph.v2"

[[steps]]
id = "step"
title = "Do work"
metadata = {"gc.exclude_claimants" = "dave"}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The workflow root's exclusion set is the exact union of everything the sling
// input carries: the convoy's own value and every tracked member's, deduped.
// A step-authored exclusion stays scoped to the step that authored it — it
// unions with the inherited set there but never flows up to the root, which
// would restrict sibling steps the formula author left unrestricted.
func TestGraphV2SlingUnionsConvoyAndMemberExclusions(t *testing.T) {
	cfg := graphV2SlingTestConfig(t, writeExclusionAuthoringGraphV2Formula(t))
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.CityPath = t.TempDir()

	convoyBead, err := deps.Store.Create(beads.Bead{
		Title:    "convoy",
		Type:     "convoy",
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, exclusion := range []string{"bob", "carol, alice"} {
		member, err := deps.Store.Create(beads.Bead{
			Title:    "member",
			Type:     "task",
			Status:   "open",
			Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: exclusion},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: deps.Store}, convoyBead.ID, member.ID); err != nil {
			t.Fatal(err)
		}
	}

	res, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: convoyBead.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling --on graph.v2: %v", err)
	}
	if res.WorkflowID == "" {
		t.Fatal("WorkflowID empty, want a graph.v2 root")
	}
	root, err := deps.GraphStore.Get(res.WorkflowID)
	if err != nil {
		t.Fatalf("Get root: %v", err)
	}
	if got := root.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,bob,carol" {
		t.Fatalf("root gc.exclude_claimants = %q, want %q", got, "alice,bob,carol")
	}
	requireExcludesClaimant(t, root, "alice", true)
	requireExcludesClaimant(t, root, "dave", false)
	var authored beads.Bead
	for _, b := range graphV2ExclusionBeads(t, deps.GraphStore, res.WorkflowID) {
		requireExcludesClaimant(t, b, "alice", true)
		requireExcludesClaimant(t, b, "bob", true)
		requireExcludesClaimant(t, b, "carol", true)
		requireExcludesClaimant(t, b, "erin", false)
		if b.Title == "Do work" {
			authored = b
		}
	}
	if authored.ID == "" {
		t.Fatal("authored step bead (title \"Do work\") not found under workflow root")
	}
	if got := authored.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,bob,carol,dave" {
		t.Fatalf("authored step gc.exclude_claimants = %q, want %q (authored dave unions with inherited set)", got, "alice,bob,carol,dave")
	}
}

// exclusionRefusingStore simulates, over an in-memory store, what the real
// read edges answer for a member whose stored gc.exclude_claimants cannot be
// decoded (beads.ErrMetadataParse) or whose tracked target no longer exists
// (beads.ErrNotFound): Get refuses the id while every other operation behaves.
type exclusionRefusingStore struct {
	*beads.MemStore
	getErrs map[string]error
}

func (s *exclusionRefusingStore) Get(id string) (beads.Bead, error) {
	if err, ok := s.getErrs[id]; ok {
		return beads.Bead{}, err
	}
	return s.MemStore.Get(id)
}

// graphV2ExclusionSlingDeps wires single-store graph.v2 sling deps over a
// store whose Get refuses the ids named in getErrs (which the caller may keep
// mutating after beads are created).
func graphV2ExclusionSlingDeps(t *testing.T, getErrs map[string]error) SlingDeps {
	t.Helper()
	cfg := graphV2SlingTestConfig(t, writeInitiatorGraphV2Formula(t))
	deps := testDeps(cfg, runtime.NewFake(), newFakeRunner().run)
	deps.CityPath = t.TempDir()
	return withStore(deps, &exclusionRefusingStore{MemStore: beads.NewMemStore(), getErrs: getErrs})
}

// A tracked member whose stored exclusion cannot be decoded fails the sling
// before any bead is created. The membership read reports such a member as an
// unresolved placeholder, and the direct re-read that resolves placeholders
// surfaces the refusal: a malformed gc.exclude_claimants must not silently
// narrow into nothing, and no workflow bead may exist for work whose input
// restriction is unknowable.
func TestGraphV2SlingRejectsMalformedMemberExclusion(t *testing.T) {
	getErrs := map[string]error{}
	deps := graphV2ExclusionSlingDeps(t, getErrs)
	convoyBead, err := deps.Store.Create(beads.Bead{
		Title:    "convoy",
		Type:     "convoy",
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	member, err := deps.Store.Create(beads.Bead{
		Title:  "member",
		Type:   "task",
		Status: "open",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: deps.Store}, convoyBead.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	getErrs[member.ID] = fmt.Errorf("metadata %s must be a string: %w", beadmeta.ExcludeClaimantsMetadataKey, beads.ErrMetadataParse)

	res, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: convoyBead.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err == nil {
		t.Fatalf("DoSling --on graph.v2 succeeded (workflow %q), want a failure naming the undecodable member", res.WorkflowID)
	}
	if !strings.Contains(err.Error(), member.ID) {
		t.Fatalf("DoSling --on graph.v2 error = %v, want it to name member %s", err, member.ID)
	}
	if res.WorkflowID != "" {
		t.Fatalf("DoSling --on graph.v2 reported workflow %s, want none", res.WorkflowID)
	}
	all, err := deps.GraphStore.List(beads.ListQuery{IncludeClosed: true, TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		t.Fatalf("listing graph store: %v", err)
	}
	for _, b := range all {
		if b.Metadata[beadmeta.Graphv2RootKeyMetadataKey] != "" || b.Metadata[beadmeta.RootBeadIDMetadataKey] != "" {
			t.Fatalf("bead %s (%s) carries workflow stamping after a failed sling; want no workflow materialized", b.ID, b.Title)
		}
	}
}

// A tracked member that no longer exists contributes nothing to the union:
// the dangling tracks edge is the drain's problem, not the exclusion stamp's,
// and an absent bead excludes nobody. The convoy's and the surviving member's
// exclusions still reach the workflow root.
func TestGraphV2SlingIgnoresDanglingMember(t *testing.T) {
	getErrs := map[string]error{}
	deps := graphV2ExclusionSlingDeps(t, getErrs)
	convoyBead, err := deps.Store.Create(beads.Bead{
		Title:    "convoy",
		Type:     "convoy",
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	goodMember, err := deps.Store.Create(beads.Bead{
		Title:    "member",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "bob"},
	})
	if err != nil {
		t.Fatal(err)
	}
	danglingMember, err := deps.Store.Create(beads.Bead{
		Title:  "gone",
		Type:   "task",
		Status: "open",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{goodMember.ID, danglingMember.ID} {
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: deps.Store}, convoyBead.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	getErrs[danglingMember.ID] = fmt.Errorf("getting bead %q: %w", danglingMember.ID, beads.ErrNotFound)

	res, err := DoSling(SlingOpts{Target: slingWorker(), BeadOrFormula: convoyBead.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil {
		t.Fatalf("DoSling --on graph.v2: %v", err)
	}
	if res.WorkflowID == "" {
		t.Fatal("WorkflowID empty, want a graph.v2 root")
	}
	root, err := deps.GraphStore.Get(res.WorkflowID)
	if err != nil {
		t.Fatalf("Get root: %v", err)
	}
	if got := root.Metadata[beadmeta.ExcludeClaimantsMetadataKey]; got != "alice,bob" {
		t.Fatalf("root gc.exclude_claimants = %q, want %q (the dangling member contributes nothing)", got, "alice,bob")
	}
	requireExcludesClaimant(t, root, "carol", false)
}
