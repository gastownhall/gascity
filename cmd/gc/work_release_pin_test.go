package main

import (
	"encoding/json"
	"io"
	"maps"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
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

// pinCity is a fenced store serving repo/worker, with one seat holding a
// pinned claim and its unpinned twin on that served route.
type pinCity struct {
	store     *beads.MemStore
	cfg       *config.City
	seat      beads.Bead
	pin, twin beads.Bead
	rec       *events.Fake
}

func newPinCity(t *testing.T, status string, seatMeta map[string]string) *pinCity {
	t.Helper()
	c := &pinCity{store: fencedMemStore(t), cfg: servingCity("repo/worker"), rec: events.NewFake()}
	meta := map[string]string{"session_name": "repo--worker-1", "template": "repo/worker", "state": "asleep"}
	maps.Copy(meta, seatMeta)
	seat, err := c.store.Create(beads.Bead{Title: "seat", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: meta})
	if err != nil {
		t.Fatal(err)
	}
	c.seat = seat
	c.pin = createWork(t, c.store, status, seat.ID, pinnedClaimMeta("repo/worker"))
	c.twin = createWork(t, c.store, status, seat.ID, map[string]string{beadmeta.RoutedToMetadataKey: "repo/worker", beadmeta.RootBeadIDMetadataKey: "gc-root"})
	return c
}

func (c *pinCity) get(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := c.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// strandedAlerts are the session.stranded_claims payloads rec holds.
func strandedAlerts(t *testing.T, rec *events.Fake) []api.SessionStrandedClaimsPayload {
	t.Helper()
	var got []api.SessionStrandedClaimsPayload
	for _, e := range rec.Events {
		if e.Type != events.SessionStrandedClaims {
			continue
		}
		var p api.SessionStrandedClaimsPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatal(err)
		}
		got = append(got, p)
	}
	return got
}

// assertSeatBoundStranded checks the pin kept on the seat with its group and
// affinity, stamped for the seat, and named seat-bound (no route) in the last
// of want session.stranded_claims alerts for kind; the twin released.
func (c *pinCity) assertSeatBoundStranded(t *testing.T, status, kind string, want int) {
	t.Helper()
	pin := c.get(t, c.pin.ID)
	if pin.Status != status || pin.Assignee != c.seat.ID || !beadmeta.IsContinuationPinned(pin.Metadata) {
		t.Fatalf("pin status=%q assignee=%q meta=%v, want it kept %s on %s with its pin", pin.Status, pin.Assignee, pin.Metadata, status, c.seat.ID)
	}
	if pin.Metadata[beadmeta.StrandedMetadataKey] != "true" || pin.Metadata[beadmeta.StrandedSessionMetadataKey] != c.seat.ID || pin.Metadata[beadmeta.StrandedAssigneeMetadataKey] != c.seat.ID {
		t.Fatalf("pin stamp = %q/%q/%q, want stranded on %s as assigned to it", pin.Metadata[beadmeta.StrandedMetadataKey], pin.Metadata[beadmeta.StrandedSessionMetadataKey], pin.Metadata[beadmeta.StrandedAssigneeMetadataKey], c.seat.ID)
	}
	if twin := c.get(t, c.twin.ID); twin.Status != "open" || twin.Assignee != "" {
		t.Fatalf("twin status=%q assignee=%q, want released", twin.Status, twin.Assignee)
	}
	alerts := strandedAlerts(t, c.rec)
	if len(alerts) != want {
		t.Fatalf("session.stranded_claims = %d, want %d", len(alerts), want)
	}
	last := alerts[len(alerts)-1]
	if last.Kind != kind || last.SessionID != c.seat.ID || len(last.Claims) != 1 {
		t.Fatalf("alert = %+v, want kind %q for %s naming one claim", last, kind, c.seat.ID)
	}
	if cl := last.Claims[0]; cl.BeadID != c.pin.ID || cl.Reason != keptSeatBound || cl.Route != "" {
		t.Fatalf("alert claim = %+v, want %s seat-bound with no route", cl, c.pin.ID)
	}
}

// A close cascade, a retired-session sweep and a manual close that keep a
// pinned claim seat-bound stamp it for the seat and name it in
// session.stranded_claims as seat-bound: kept work is never silent.
func TestCloseRetiredAndManualStrandASeatBoundClaim(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	t.Run("close cascade", func(t *testing.T) {
		c := newPinCity(t, "in_progress", nil)
		sw := testSeatWork("", c.cfg, c.store, nil)
		sw.alerts = &strandedClaimAlerts{rec: c.rec}
		if !closeBead(c.store, sw, decidedSessionInfo(c.store, c.seat.ID), "orphaned", now, io.Discard) {
			t.Fatal("the close refused")
		}
		c.assertSeatBoundStranded(t, "in_progress", "orphaned", 1)
	})
	t.Run("retired session", func(t *testing.T) {
		c := newPinCity(t, "in_progress", map[string]string{
			namedSessionMetadataKey: "true", namedSessionIdentityMetadata: "reviewer", namedSessionModeMetadata: "on_demand",
		})
		sw := testSeatWork("", c.cfg, c.store, nil)
		sw.alerts = &strandedClaimAlerts{rec: c.rec}
		if !retireRemovedConfiguredNamedSessionBead(t.TempDir(), c.store, sw, runtime.NewFake(), c.seat, now, io.Discard) {
			t.Fatal("retire failed")
		}
		c.assertSeatBoundStranded(t, "in_progress", "retired", 1)
	})
	t.Run("manual close", func(t *testing.T) {
		// `gc session close`'s release and strand, as cmdSessionClose runs them.
		c := newPinCity(t, "open", nil)
		if err := c.store.Close(c.seat.ID); err != nil {
			t.Fatal(err)
		}
		seat := c.get(t, c.seat.ID)
		out := unclaimWorkAssignedToRetiredSessionBeadVia(testWorkLegs("", c.cfg, c.store, nil), c.store, seat, retiredSessionFallbackRoute(seat), nil, io.Discard)
		strand(&strandedClaimAlerts{rec: c.rec}, releaseSeatOfBead(seat), "manual", out, now, io.Discard)
		c.assertSeatBoundStranded(t, "open", "manual", 1)
	})
}
