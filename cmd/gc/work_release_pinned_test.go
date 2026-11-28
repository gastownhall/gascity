package main

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// everyReleasePath is the eight rows of releasePolicies, by name.
func everyReleasePath() []struct {
	name string
	why  releaseWhy
} {
	return []struct {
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
}

// workStatusForPath picks the claim status a path acts on: a startedKeeps
// path would keep an in_progress claim as started work, so its claim is open;
// every other path gives back an in_progress claim.
func workStatusForPath(why releaseWhy) string {
	if releasePolicies[why].startedKeeps {
		return "open"
	}
	return "in_progress"
}

// watchedWriteStore counts every write that lands on one watched bead id.
type watchedWriteStore struct {
	*beads.MemStore
	watch  string
	writes int
}

func (s *watchedWriteStore) Update(id string, opts beads.UpdateOpts) error {
	if id == s.watch {
		s.writes++
	}
	return s.MemStore.Update(id, opts)
}

func (s *watchedWriteStore) UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error {
	if id == s.watch {
		s.writes++
	}
	return s.MemStore.UpdateIfMatch(id, expectedRevision, opts)
}

func (s *watchedWriteStore) SetMetadata(id, key, value string) error {
	if id == s.watch {
		s.writes++
	}
	return s.MemStore.SetMetadata(id, key, value)
}

func (s *watchedWriteStore) SetMetadataBatch(id string, meta map[string]string) error {
	if id == s.watch {
		s.writes++
	}
	return s.MemStore.SetMetadataBatch(id, meta)
}

// A formula's declared continuation pin keeps an assigned claim on its seat
// on every release path: released, the claim would be open, unassigned and
// claimable by any session its route serves, separated from the siblings and
// execution context its group pins together (ga-ll6s8s). The claim keeps its
// status, assignee, group and affinity, and no release write lands on it;
// its unpinned twin under the same root is released as before.
func TestReleaseListedKeepsAContinuationPinnedClaimOnEveryPath(t *testing.T) {
	for _, path := range everyReleasePath() {
		t.Run(path.name, func(t *testing.T) {
			store := &watchedWriteStore{MemStore: beads.NewMemStore()}
			root, err := store.Create(beads.Bead{Title: "molecule root", Type: "task"})
			if err != nil {
				t.Fatal(err)
			}
			status := workStatusForPath(path.why)
			pinMeta := map[string]string{
				beadmeta.RoutedToMetadataKey:          "worker",
				beadmeta.RootBeadIDMetadataKey:        root.ID,
				beadmeta.StepRefMetadataKey:           "mol-polecat-work.self-review",
				beadmeta.ContinuationGroupMetadataKey: "main",
				beadmeta.SessionAffinityMetadataKey:   "require",
			}
			pin := createWork(t, store, status, "worker-dead", pinMeta)
			store.watch = pin.ID
			twin := createWork(t, store, status, "worker-dead", map[string]string{
				beadmeta.RoutedToMetadataKey:   "worker",
				beadmeta.RootBeadIDMetadataKey: root.ID,
			})

			out := releaseListed([]seatWorkHit{{store: store, bead: pin}, {store: store, bead: twin}}, path.why, releaseSeat{}, testPoolReleaseConfig(), ReleaseOpts{})

			got, err := store.Get(pin.ID)
			if err != nil {
				t.Fatal(err)
			}
			if out.Why[pin.ID] != "seat-bound" || got.Assignee != "worker-dead" || got.Status != status {
				t.Fatalf("pin: why=%q status=%q assignee=%q, want kept seat-bound as %s by worker-dead", out.Why[pin.ID], got.Status, got.Assignee, status)
			}
			if g, a := got.Metadata[beadmeta.ContinuationGroupMetadataKey], got.Metadata[beadmeta.SessionAffinityMetadataKey]; g != "main" || a != "require" {
				t.Fatalf("pin metadata group=%q affinity=%q, want the pin intact", g, a)
			}
			twinGot, err := store.Get(twin.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Released) != 1 || out.Released[0].bead.ID != twin.ID || twinGot.Assignee != "" || twinGot.Status != "open" {
				t.Fatalf("released=%d (twin assignee=%q status=%q), want only the unpinned twin released", len(out.Released), twinGot.Assignee, twinGot.Status)
			}
			if store.writes != 0 {
				t.Fatalf("writes on the pinned claim = %d, want none: keeping it writes nothing", store.writes)
			}
		})
	}
}
