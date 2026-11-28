package main

import (
	"maps"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// releasePaths is every release policy, by name.
var releasePaths = []struct {
	name string
	why  releaseWhy
}{
	{"killed seat", releaseKilledSeat},
	{"drain-ack", releaseDrainAck},
	{"close cascade", releaseCloseCascade},
	{"stranded repair", releaseStrandedRepair},
	{"orphan", releaseOrphan},
	{"retired", releaseRetired},
	{"ladder", releaseLadder},
	{"stalled", releaseStalled},
}

// pinnedClaimMeta is a served claim a formula pinned to its seat: a declared
// continuation group with required affinity, under a molecule root.
func pinnedClaimMeta(route string) map[string]string {
	return map[string]string{
		beadmeta.RoutedToMetadataKey:          route,
		beadmeta.RootBeadIDMetadataKey:        "gc-root",
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   beadmeta.SessionAffinityRequire,
	}
}

// A claim pinned by its formula's continuation group stays with its seat on
// every release path: kept seat-bound, its status, assignee, group and
// affinity untouched and no write landed on it. Its unpinned twin under the
// same root and route is released as it always was.
func TestReleaseListedKeepsAContinuationPinnedClaimOnEveryPath(t *testing.T) {
	if len(releasePaths) != len(releasePolicies) {
		t.Fatalf("%d paths for %d release policies: give the new policy a row", len(releasePaths), len(releasePolicies))
	}
	for _, path := range releasePaths {
		t.Run(path.name, func(t *testing.T) {
			store := beads.NewMemStore()
			status := "in_progress"
			if releasePolicies[path.why].startedKeeps {
				status = "open" // started work keeps a killed seat whole
			}
			pin := createWork(t, store, status, "worker-dead", pinnedClaimMeta("worker"))
			twinMeta := pinnedClaimMeta("worker")
			delete(twinMeta, beadmeta.ContinuationGroupMetadataKey)
			delete(twinMeta, beadmeta.SessionAffinityMetadataKey)
			twin := createWork(t, store, status, "worker-dead", twinMeta)

			out := releaseListed([]seatWorkHit{{store: store, bead: pin}, {store: store, bead: twin}}, path.why, releaseSeat{}, testPoolReleaseConfig(), ReleaseOpts{})

			got, err := store.Get(pin.ID)
			if err != nil {
				t.Fatal(err)
			}
			if out.Why[pin.ID] != keptSeatBound {
				t.Errorf("pinned claim why = %q, want %q", out.Why[pin.ID], keptSeatBound)
			}
			if got.Revision != pin.Revision || got.Status != status || got.Assignee != "worker-dead" || !maps.Equal(got.Metadata, pin.Metadata) {
				t.Errorf("pinned claim rev %d→%d status=%q assignee=%q meta=%v, want it untouched on its seat", pin.Revision, got.Revision, got.Status, got.Assignee, got.Metadata)
			}
			gotTwin, err := store.Get(twin.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Released) != 1 || out.Released[0].bead.ID != twin.ID || gotTwin.Status != "open" || gotTwin.Assignee != "" {
				t.Errorf("twin status=%q assignee=%q released=%d, want the unpinned twin released", gotTwin.Status, gotTwin.Assignee, len(out.Released))
			}
		})
	}
}

// An unpinned claim and a claim in a router-generated shared-drain group
// (replaceable bookkeeping, never a formula's pin) go back on every release
// path as they always have: reopened and unassigned, the drain claim's group
// and affinity cleared in the release's one write, never left on a claimable
// bead. The kept detached probe is the detached-hold paths' own outcome.
func TestReleaseListedReleasesUnpinnedAndSharedDrainClaimsOnEveryPath(t *testing.T) {
	for _, path := range releasePaths {
		for _, claim := range []struct {
			name string
			meta map[string]string
		}{
			{"unpinned", map[string]string{beadmeta.RoutedToMetadataKey: "worker", beadmeta.RootBeadIDMetadataKey: "gc-root"}},
			{"shared-drain group", map[string]string{
				beadmeta.RoutedToMetadataKey:          "worker",
				beadmeta.RootBeadIDMetadataKey:        "gc-root",
				beadmeta.ContinuationGroupMetadataKey: beadmeta.SharedDrainContinuationGroupPrefix + "gc-ctl",
				beadmeta.SessionAffinityMetadataKey:   beadmeta.SessionAffinityRequire,
			}},
		} {
			t.Run(path.name+"/"+claim.name, func(t *testing.T) {
				// A grouped claim's release must land in one write: the store
				// refuses a metadata-only second write.
				oneWrite := &failSecondWriteStore{MemStore: beads.NewMemStore()}
				var store beads.Store = oneWrite.MemStore
				grouped := claim.meta[beadmeta.ContinuationGroupMetadataKey] != ""
				if grouped {
					store = oneWrite
				}
				status := "in_progress"
				if releasePolicies[path.why].startedKeeps {
					status = "open"
				}
				b := createWork(t, store, status, "worker-dead", claim.meta)
				oneWrite.updateCalls = 0

				out := releaseListed([]seatWorkHit{{store: store, bead: b}}, path.why, releaseSeat{}, testPoolReleaseConfig(), ReleaseOpts{})

				got, err := store.Get(b.ID)
				if err != nil {
					t.Fatal(err)
				}
				if len(out.Released) != 1 || got.Status != "open" || got.Assignee != "" {
					t.Fatalf("why=%q status=%q assignee=%q, want released", out.Why[b.ID], got.Status, got.Assignee)
				}
				if got.Metadata[beadmeta.ContinuationGroupMetadataKey] != "" || got.Metadata[beadmeta.SessionAffinityMetadataKey] != "" {
					t.Fatalf("group=%q affinity=%q, want both cleared", got.Metadata[beadmeta.ContinuationGroupMetadataKey], got.Metadata[beadmeta.SessionAffinityMetadataKey])
				}
				if grouped && oneWrite.updateCalls != 1 {
					t.Fatalf("released in %d writes, want the group cleared in the release's one write", oneWrite.updateCalls)
				}
			})
		}
	}
}
