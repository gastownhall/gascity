package main

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// An unpinned claim and a router-generated shared-drain group keep the
// release contract they always had (ga-ll6s8s AC-2): every policy releases
// them with their group and affinity cleared. A claim still carrying the
// group's routing vector takes the single-write release (the CAS window's
// rule), so the drain-group claim is released in exactly one write that
// clears the assignment and the affinity keys together — never an open,
// unassigned bead still carrying the vector. The mol-do-work drain-finalize
// hand-off (whose step declares no pin) is pinned end to end by
// TestSplitStoreCascade_DrainFinalizeReleasesTheOwnDrainStep.
func TestReleaseListedReleasesUnpinnedAndSharedDrainGroupClaimsOnEveryPath(t *testing.T) {
	for _, path := range everyReleasePath() {
		t.Run(path.name, func(t *testing.T) {
			store := &watchedWriteStore{MemStore: beads.NewMemStore()}
			status := workStatusForPath(path.why)
			// A shared-drain group: the router's namespace with the require
			// affinity it stamps, the replaceable bookkeeping shape.
			drain := createWork(t, store, status, "worker-dead", map[string]string{
				beadmeta.RoutedToMetadataKey:          "worker",
				beadmeta.ContinuationGroupMetadataKey: beadmeta.DrainContinuationGroupPrefix + "gc-drain-1",
				beadmeta.SessionAffinityMetadataKey:   "require",
			})
			affinityOnly := createWork(t, store, status, "worker-dead", map[string]string{
				beadmeta.RoutedToMetadataKey:        "worker",
				beadmeta.SessionAffinityMetadataKey: "prefer",
			})
			store.watch, store.writes = drain.ID, 0

			out := releaseListed([]seatWorkHit{{store: store, bead: drain}, {store: store, bead: affinityOnly}}, path.why, releaseSeat{}, testPoolReleaseConfig(), ReleaseOpts{})

			if len(out.Released) != 2 {
				t.Fatalf("released %d of 2, whys %q/%q, want both released", len(out.Released), out.Why[drain.ID], out.Why[affinityOnly.ID])
			}
			for _, id := range []string{drain.ID, affinityOnly.ID} {
				got, err := store.Get(id)
				if err != nil {
					t.Fatal(err)
				}
				if got.Assignee != "" || got.Status != "open" {
					t.Fatalf("claim %s: status=%q assignee=%q, want released", id, got.Status, got.Assignee)
				}
				if g := got.Metadata[beadmeta.ContinuationGroupMetadataKey]; g != "" {
					t.Fatalf("claim %s: continuation_group=%q, want cleared by the release", id, g)
				}
				if a := got.Metadata[beadmeta.SessionAffinityMetadataKey]; a != "" {
					t.Fatalf("claim %s: session_affinity=%q, want cleared by the release", id, a)
				}
			}
			if store.writes != 1 {
				t.Fatalf("writes on the drain-group claim = %d, want 1: one atomic release clearing assignment and affinity keys together", store.writes)
			}
		})
	}
}
