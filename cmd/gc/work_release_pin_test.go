package main

import (
	"context"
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
	"github.com/gastownhall/gascity/internal/rollout/gate"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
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

// A seat whose claims are all pinned to it reads stranded-only; a pin a live
// detached probe still holds, or a releasable claim beside the pin, keeps the
// seat's refusal (AC-4).
func TestOnlyStrandedWorkCountsSeatBoundClaims(t *testing.T) {
	cfg := servingCity("repo/worker")
	info := session.Info{ID: "gc-1", SessionNameMetadata: "s-1", Template: "repo/worker"}
	pinOnly := beads.NewMemStore()
	createWork(t, pinOnly, "in_progress", "gc-1", pinnedClaimMeta("repo/worker"))
	if !onlyStrandedWork(testSeatWork("", cfg, pinOnly, nil), info) {
		t.Fatal("a seat holding only a pinned claim does not read stranded-only")
	}
	held := beads.NewMemStore()
	heldMeta := pinnedClaimMeta("repo/worker")
	heldMeta[detachedProbeMetadataKey] = strandedDetachedSpec
	createWork(t, held, "in_progress", "gc-1", heldMeta)
	if onlyStrandedWork(testSeatWork("", cfg, held, nil), info) {
		t.Fatal("a pinned claim a detached probe holds reads stranded-only")
	}
	mixed := beads.NewMemStore()
	createWork(t, mixed, "in_progress", "gc-1", pinnedClaimMeta("repo/worker"))
	createWork(t, mixed, "in_progress", "gc-1", map[string]string{beadmeta.RoutedToMetadataKey: "repo/worker"})
	if onlyStrandedWork(testSeatWork("", cfg, mixed, nil), info) {
		t.Fatal("a releasable claim beside a pin reads stranded-only")
	}
}

// The confirmed-orphan close of a dead seat holding only a claim its formula
// pinned to it, on a served route, completes: the claim stays assigned with
// its pin, stamped for the seat, and the cascade alerts seat-bound. A pin a
// live detached probe holds keeps the seat open (AC-4).
func TestOrphanCloseCompletesOverSeatBoundClaims(t *testing.T) {
	for _, tc := range []struct {
		name       string
		detached   bool
		wantClosed bool
	}{
		{"pinned claim only", false, true},
		{"pinned claim a detached probe holds", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newCloseOrphanEnv(t)
			if err := beads.StampOpenedStore(env.store, "MemStore", gate.Auto, false, nil, nil); err != nil {
				t.Fatal(err) // the stamp is a fenced write
			}
			meta := pinnedClaimMeta("repo/polecat")
			if tc.detached {
				meta[detachedProbeMetadataKey] = strandedDetachedSpec
			}
			if err := env.store.SetMetadataBatch(env.work.ID, meta); err != nil {
				t.Fatal(err)
			}
			if err := env.store.Update(env.work.ID, beads.UpdateOpts{Status: stringPtr("in_progress")}); err != nil {
				t.Fatal(err)
			}
			rec := events.NewFake()
			cr := &CityRuntime{
				cityPath: env.cityDir, cityName: "trace-town", cfg: env.cfg, sp: env.sp, standaloneCityStore: env.store,
				sessionDrains: newDrainTracker(), rec: rec, stdout: io.Discard, stderr: io.Discard,
			}
			cr.beadReconcileTick(context.Background(), cr.newSeatWork(), DesiredStateResult{State: map[string]TemplateParams{}, AssignedWorkBeads: []beads.Bead{env.get(t, env.work.ID)}},
				newSessionBeadSnapshot([]beads.Bead{env.session}), nil, false)
			seat, work := env.get(t, env.session.ID), env.get(t, env.work.ID)
			if (seat.Status == "closed") != tc.wantClosed {
				t.Fatalf("seat status = %q, want closed %t", seat.Status, tc.wantClosed)
			}
			if work.Assignee != "polecat-1" || !beadmeta.IsContinuationPinned(work.Metadata) {
				t.Fatalf("claim assignee=%q meta=%v, want kept on the seat with its pin", work.Assignee, work.Metadata)
			}
			alerts := strandedAlerts(t, rec)
			if !tc.wantClosed {
				if work.Metadata[beadmeta.StrandedSessionMetadataKey] != "" || len(alerts) != 0 {
					t.Fatalf("held claim stamped %q with %d alerts, want neither", work.Metadata[beadmeta.StrandedSessionMetadataKey], len(alerts))
				}
				return
			}
			if work.Metadata[beadmeta.StrandedSessionMetadataKey] != env.session.ID {
				t.Fatalf("stranded_session = %q, want %q", work.Metadata[beadmeta.StrandedSessionMetadataKey], env.session.ID)
			}
			if len(alerts) != 1 || len(alerts[0].Claims) != 1 || alerts[0].Claims[0].Reason != keptSeatBound {
				t.Fatalf("alerts = %+v, want one naming the claim seat-bound", alerts)
			}
		})
	}
}

// A killed singleton seat holding only a continuation pin closes like one
// holding an unserved claim: the orphan close lands over it, the cascade
// keeps it seat-bound, stamps it, and the pin rides intact for reassignment
// (the pin-carrying row of TestKilledSingletonSeatClosesOverAStrandedClaim).
func TestKilledSingletonSeatClosesOverAContinuationPinnedClaim(t *testing.T) {
	agent := persistentWorker()
	agent.MaxActiveSessions = intPtr(1)
	e := newKilledSeatEnv(t, agent)
	if err := beads.StampOpenedStore(e.mem, "MemStore", gate.Auto, false, nil, nil); err != nil {
		t.Fatal(err) // the stamp is a fenced write
	}
	work := e.addWork(t, "open", e.seat.ID, map[string]string{
		beadmeta.RoutedToMetadataKey:          "repo/other",
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   beadmeta.SessionAffinityRequire,
	})
	e.tick(t, claims(e.reload(t, work.ID)))
	seat, w := e.reload(t, e.seat.ID), e.reload(t, work.ID)
	if seat.Status != "closed" {
		t.Fatalf("seat status = %q, want closed over the pinned claim", seat.Status)
	}
	if w.Assignee != e.seat.ID || w.Metadata[beadmeta.StrandedSessionMetadataKey] != e.seat.ID {
		t.Fatalf("claim assignee=%q stranded_session=%q, want kept on the closed seat and stamped", w.Assignee, w.Metadata[beadmeta.StrandedSessionMetadataKey])
	}
	if w.Metadata[beadmeta.ContinuationGroupMetadataKey] != "main" || w.Metadata[beadmeta.SessionAffinityMetadataKey] != beadmeta.SessionAffinityRequire {
		t.Fatalf("claim pin = %v, want the declared pin preserved", w.Metadata)
	}
}

// The killed close's work precheck counts only claims its release would
// actually give back: a continuation pin on a lane-direct route is kept
// seat-bound, so a killed seat holding only pins is not worth the effect,
// while one plain releasable claim beside the pin still is.
func TestCloseWorthRunningKilledSeatExcludesPins(t *testing.T) {
	cfg := &config.City{Workspace: config.Workspace{Name: "worth-town"}, Agents: []config.Agent{persistentWorker(), otherLane()}}
	info := session.Info{ID: "gc-1", SessionNameMetadata: "s-1", Template: "repo/worker"}
	store := beads.NewMemStore()
	createWork(t, store, "open", "gc-1", map[string]string{
		beadmeta.RoutedToMetadataKey:          "repo/other",
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   beadmeta.SessionAffinityRequire,
	})
	caps := aroundCaps{
		it:      intent{Closing: closeSpec{Kind: closePoolSlot, Killed: true, Row: info}},
		reads:   effectReads{legs: testWorkLegs(t.TempDir(), cfg, store, nil)},
		release: &closeReleases{cfg: cfg},
	}
	if closeWorthRunning(caps) {
		t.Fatal("a killed seat holding only a pin is worth the close effect")
	}
	createWork(t, store, "open", "gc-1", map[string]string{beadmeta.RoutedToMetadataKey: "repo/other"})
	if !closeWorthRunning(caps) {
		t.Fatal("a killed seat with a releasable claim beside the pin is not worth the close effect")
	}
}

// The detector keeps a stamped pinned claim on a served route stranded as
// seat-bound and re-alerts on the cadence while it stays assigned as stamped
// to its closed seat; reassignment, the seat reopening, or the claim closing
// ends it (AC-5).
func TestDetectorHoldsASeatBoundClaimOnAServedRoute(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	// closed strands the pin on a closed seat and returns the city, its
	// alerts and a detector run at the given number of cadence intervals.
	closed := func(t *testing.T) (*pinCity, func(intervals int, open []session.Info)) {
		t.Helper()
		c := newPinCity(t, "in_progress", nil)
		sw := testSeatWork("", c.cfg, c.store, nil)
		sw.alerts = &strandedClaimAlerts{rec: c.rec}
		if !closeBead(c.store, sw, decidedSessionInfo(c.store, c.seat.ID), "orphaned", now, io.Discard) {
			t.Fatal("the close refused")
		}
		c.assertSeatBoundStranded(t, "in_progress", "orphaned", 1)
		sw.alerts.scanned = now // a scan was due an interval ago
		return c, func(intervals int, open []session.Info) {
			detectStrandedClaims(testWorkLegs("", c.cfg, c.store, nil), c.store, open, sw.alerts, now.Add(time.Duration(intervals)*strandedRealertEvery))
		}
	}
	t.Run("re-alerts while kept", func(t *testing.T) {
		c, detect := closed(t)
		detect(1, nil)
		c.assertSeatBoundStranded(t, "in_progress", "orphaned", 2)
		detect(2, nil)
		c.assertSeatBoundStranded(t, "in_progress", "orphaned", 3)
	})
	for _, tc := range []struct {
		name  string
		end   func(t *testing.T, c *pinCity) []session.Info
		stamp bool // the stamp survives the end
	}{
		{"reassigned", func(t *testing.T, c *pinCity) []session.Info {
			if err := c.store.Update(c.pin.ID, beads.UpdateOpts{Assignee: stringPtr("gc-other")}); err != nil {
				t.Fatal(err)
			}
			return nil
		}, false},
		{"seat reopened", func(_ *testing.T, c *pinCity) []session.Info {
			return []session.Info{{ID: c.seat.ID, SessionNameMetadata: "repo--worker-1", Template: "repo/worker", MetadataState: "asleep"}}
		}, false},
		{"claim closed", func(t *testing.T, c *pinCity) []session.Info {
			if err := c.store.Close(c.pin.ID); err != nil {
				t.Fatal(err)
			}
			return nil
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, detect := closed(t)
			detect(1, tc.end(t, c))
			if got := len(strandedAlerts(t, c.rec)); got != 1 {
				t.Fatalf("session.stranded_claims = %d, want only the close's", got)
			}
			if stamped := c.get(t, c.pin.ID).Metadata[beadmeta.StrandedMetadataKey] == "true"; stamped != tc.stamp {
				t.Fatalf("pin stamped = %t, want %t", stamped, tc.stamp)
			}
		})
	}
}

// The dead-assignee sweep keeps a pinned claim whose seat closed outside a
// cascade, stamps it stranded on that seat (resolved from the assignee, by ID
// or by name), and reopens only the unpinned twin; a second unchanged sweep
// writes nothing to the pin (AC-6).
func TestReleaseOrphanedPoolAssignments_KeepsAndStampsAContinuationPinnedClaim(t *testing.T) {
	for _, tc := range []struct {
		name     string
		assignee func(c *pinCity) string
	}{
		{"assigned by seat ID", func(c *pinCity) string { return c.seat.ID }},
		{"assigned by session name", func(*pinCity) string { return "repo--worker-1" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newPinCity(t, "in_progress", nil)
			assignee := tc.assignee(c)
			if err := c.store.Update(c.pin.ID, beads.UpdateOpts{Assignee: stringPtr(assignee)}); err != nil {
				t.Fatal(err)
			}
			if err := c.store.Close(c.seat.ID); err != nil {
				t.Fatal(err)
			}
			sweep := func() []releasedPoolAssignment {
				work := []beads.Bead{c.get(t, c.pin.ID), c.get(t, c.twin.ID)}
				return releaseOrphanedPoolAssignmentsFromBeads(c.store, c.cfg, "", nil, work, []beads.Store{c.store, c.store}, nil, nil)
			}
			if released := sweep(); len(released) != 1 || released[0].ID != c.twin.ID {
				t.Fatalf("released = %v, want only the twin %s", released, c.twin.ID)
			}
			pin := c.get(t, c.pin.ID)
			if pin.Status != "in_progress" || pin.Assignee != assignee || !beadmeta.IsContinuationPinned(pin.Metadata) {
				t.Fatalf("pin status=%q assignee=%q meta=%v, want kept on %s with its pin", pin.Status, pin.Assignee, pin.Metadata, assignee)
			}
			if pin.Metadata[beadmeta.StrandedMetadataKey] != "true" || pin.Metadata[beadmeta.StrandedSessionMetadataKey] != c.seat.ID || pin.Metadata[beadmeta.StrandedAssigneeMetadataKey] != assignee {
				t.Fatalf("pin stamp = %q/%q/%q, want stranded on %s as assigned to %s", pin.Metadata[beadmeta.StrandedMetadataKey], pin.Metadata[beadmeta.StrandedSessionMetadataKey], pin.Metadata[beadmeta.StrandedAssigneeMetadataKey], c.seat.ID, assignee)
			}
			if released := sweep(); len(released) != 0 {
				t.Fatalf("second sweep released %v, want nothing", released)
			}
			if again := c.get(t, c.pin.ID); again.Revision != pin.Revision {
				t.Fatalf("second sweep wrote the pin: revision %d -> %d", pin.Revision, again.Revision)
			}
		})
	}
}

// A stamped pinned claim an operator reassigns to a live seat keeps that
// assignment and its pin: the dead-assignee sweep leaves it to its new
// holder, and the detector clears the obsolete stamp without alerting (AC-7).
func TestStrandedSeatBoundClaimReassignedByHandClearsItsStamp(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	c := newPinCity(t, "in_progress", nil)
	if err := c.store.Close(c.seat.ID); err != nil {
		t.Fatal(err)
	}
	sweep := func(open []beads.Bead) []releasedPoolAssignment {
		return releaseOrphanedPoolAssignmentsFromBeads(c.store, c.cfg, "", open, []beads.Bead{c.get(t, c.pin.ID)}, []beads.Store{c.store}, nil, nil)
	}
	if released := sweep(nil); len(released) != 0 {
		t.Fatalf("released = %v, want the pin kept", released)
	}
	if got := c.get(t, c.pin.ID); got.Metadata[beadmeta.StrandedSessionMetadataKey] != c.seat.ID {
		t.Fatalf("stranded_session = %q, want the sweep's stamp for %s", got.Metadata[beadmeta.StrandedSessionMetadataKey], c.seat.ID)
	}
	live, err := c.store.Create(beads.Bead{Title: "live seat", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{"session_name": "repo--worker-2", "template": "repo/worker", "state": "awake"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.store.Update(c.pin.ID, beads.UpdateOpts{Assignee: stringPtr(live.ID)}); err != nil {
		t.Fatal(err)
	}
	openRows := []beads.Bead{c.get(t, live.ID)}
	if released := sweep(openRows); len(released) != 0 {
		t.Fatalf("released = %v, want the reassigned pin left to its live seat", released)
	}
	alerts := &strandedClaimAlerts{rec: c.rec, scanned: now}
	detectStrandedClaims(testWorkLegs("", c.cfg, c.store, nil), c.store, sessionInfosFromBeads(openRows), alerts, now.Add(strandedRealertEvery))
	pin := c.get(t, c.pin.ID)
	if pin.Status != "in_progress" || pin.Assignee != live.ID || !beadmeta.IsContinuationPinned(pin.Metadata) {
		t.Fatalf("pin status=%q assignee=%q meta=%v, want kept on the live seat %s with its pin", pin.Status, pin.Assignee, pin.Metadata, live.ID)
	}
	if pin.Metadata[beadmeta.StrandedMetadataKey] != "" || pin.Metadata[beadmeta.StrandedSessionMetadataKey] != "" || pin.Metadata[beadmeta.StrandedAssigneeMetadataKey] != "" {
		t.Fatalf("pin stamp = %q/%q/%q, want cleared", pin.Metadata[beadmeta.StrandedMetadataKey], pin.Metadata[beadmeta.StrandedSessionMetadataKey], pin.Metadata[beadmeta.StrandedAssigneeMetadataKey])
	}
	if got := strandedAlerts(t, c.rec); len(got) != 0 {
		t.Fatalf("session.stranded_claims = %+v, want none for a reassigned claim", got)
	}
}
