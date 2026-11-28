package main

import (
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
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

// assertPinStranded checks a pinned claim a stranding close kept: still
// assigned to the closed seat with its status, stamped as the seat's
// stranded claim.
func assertPinStranded(t *testing.T, store *beads.MemStore, pin beads.Bead, status, seat string) {
	t.Helper()
	got, err := store.Get(pin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != status || got.Assignee != seat {
		t.Fatalf("pin %s: status=%q assignee=%q, want kept %s on %s", pin.ID, got.Status, got.Assignee, status, seat)
	}
	if got.Metadata[beadmeta.StrandedMetadataKey] != "true" ||
		got.Metadata[beadmeta.StrandedSessionMetadataKey] != seat ||
		got.Metadata[beadmeta.StrandedAssigneeMetadataKey] != seat {
		t.Fatalf("pin %s stamp = %v, want stranded on %s as its own assignee", pin.ID, got.Metadata, seat)
	}
}

// pinnedAlertReason reads the one session.stranded_claims event rec recorded
// and returns its entry naming pin.
func pinnedAlertReason(t *testing.T, rec *events.Fake, pin string) api.StrandedClaim {
	t.Helper()
	evts, err := rec.List(events.Filter{Type: events.SessionStrandedClaims})
	if err != nil {
		t.Fatal(err)
	}
	if len(evts) != 1 {
		t.Fatalf("session.stranded_claims events = %d, want 1", len(evts))
	}
	var p api.SessionStrandedClaimsPayload
	if err := json.Unmarshal(evts[0].Payload, &p); err != nil {
		t.Fatal(err)
	}
	for _, cl := range p.Claims {
		if cl.BeadID == pin {
			return cl
		}
	}
	t.Fatalf("alert claims = %+v, want %s named", p.Claims, pin)
	return api.StrandedClaim{}
}

// A close cascade over a seat holding a continuation pin lands (O5: a close
// never refuses over kept claims), keeps the pin on the closed seat, stamps
// it as the seat's stranded claim, and names it in session.stranded_claims
// with reason seat-bound and no route: its route is served; the pin is what
// keeps it (ga-ll6s8s AC-3).
func TestCloseCascadeStrandsAContinuationPinnedClaim(t *testing.T) {
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	c := newStrandCity(t, "open", nil)
	pin := createWork(t, c.store, "open", c.seat.ID, map[string]string{
		beadmeta.RoutedToMetadataKey:          "repo/other",
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   "require",
	})
	if !closeBead(c.store, c.sw(), c.info(), "orphaned", now, io.Discard) {
		t.Fatal("the close refused over a continuation pin")
	}
	assertPinStranded(t, c.store, pin, "open", c.seat.ID)
	// The strand table itself is unchanged: the served control released,
	// every claim no lane serves kept (TestReleasePathsKeepEveryStrand).
	c.assertStrandTable(t, "open")
	if cl := pinnedAlertReason(t, c.rec, pin.ID); cl.Reason != keptSeatBound || cl.Route != "" {
		t.Fatalf("alert entry for the pin = %+v, want reason %q and no route", cl, keptSeatBound)
	}
}

// Retiring a removed named session keeps its continuation pin on the retired
// seat, stamps it, and names it with reason seat-bound (ga-ll6s8s AC-3).
func TestRetiringASessionStrandsItsContinuationPinnedClaim(t *testing.T) {
	store := beads.NewMemStore()
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	b, err := store.Create(beads.Bead{Title: "retired reviewer", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{
		"session_name": "reviewer-runtime", "template": "worker", "state": "asleep",
		namedSessionMetadataKey: "true", namedSessionIdentityMetadata: "reviewer", namedSessionModeMetadata: "on_demand",
	}})
	if err != nil {
		t.Fatal(err)
	}
	pin := createWork(t, store, "in_progress", b.ID, map[string]string{
		beadmeta.RoutedToMetadataKey:          "worker",
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   "require",
	})
	rec := events.NewFake()
	sw := testSeatWork(t.TempDir(), servingCity("worker"), store, nil)
	sw.alerts = &strandedClaimAlerts{rec: rec}
	if !retireRemovedConfiguredNamedSessionBead(t.TempDir(), store, sw, runtime.NewFake(), b, now, io.Discard) {
		t.Fatal("retire failed")
	}
	assertPinStranded(t, store, pin, "in_progress", b.ID)
	if cl := pinnedAlertReason(t, rec, pin.ID); cl.Reason != keptSeatBound || cl.Route != "" {
		t.Fatalf("alert entry for the pin = %+v, want reason %q and no route", cl, keptSeatBound)
	}
}
