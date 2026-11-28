package sling

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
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
