package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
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

// onlyStrandedWork counts a declared continuation pin as work a close may
// land over — the cascade keeps it seat-bound — unless its gc.detached probe
// names a runtime that may still be alive (ga-ll6s8s AC-4).
func TestOnlyStrandedWorkCountsContinuationPins(t *testing.T) {
	cfg := servingCity("repo/worker")
	info := session.Info{ID: "gc-1", SessionNameMetadata: "s-1", Template: "repo/worker"}
	pin := func(extra ...string) map[string]string {
		meta := map[string]string{
			beadmeta.RunTargetMetadataKey:         "repo/worker",
			beadmeta.ContinuationGroupMetadataKey: "main",
			beadmeta.SessionAffinityMetadataKey:   "require",
		}
		for i := 0; i+1 < len(extra); i += 2 {
			meta[extra[i]] = extra[i+1]
		}
		return meta
	}
	store := beads.NewMemStore()
	createWork(t, store, "in_progress", "gc-1", pin())
	if !onlyStrandedWork(testSeatWork("", cfg, store, nil), info) {
		t.Fatal("a pinned claim alone does not read stranded-only")
	}
	// A served unpinned claim beside the pin still refuses the close.
	createWork(t, store, "in_progress", "gc-1", map[string]string{beadmeta.RunTargetMetadataKey: "repo/worker"})
	if onlyStrandedWork(testSeatWork("", cfg, store, nil), info) {
		t.Fatal("a served claim beside the pin reads stranded-only")
	}
	// A pin whose gc.detached probe names a runtime may still be running
	// elsewhere: the release holds it, so a close may not land over it.
	held := beads.NewMemStore()
	createWork(t, held, "in_progress", "gc-1", pin(detachedProbeMetadataKey, strandedDetachedSpec))
	if onlyStrandedWork(testSeatWork("", cfg, held, nil), info) {
		t.Fatal("a pin carrying a gc.detached spec reads stranded-only")
	}
}

// A killed singleton seat holding only a continuation pin closes like one
// holding an unserved claim: the orphan close lands over it, the cascade
// keeps it seat-bound, stamps it, and the pin rides intact for reassignment
// (ga-ll6s8s AC-4; the pin-carrying row of
// TestKilledSingletonSeatClosesOverAStrandedClaim).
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
		beadmeta.SessionAffinityMetadataKey:   "require",
	})
	e.tick(t, claims(e.reload(t, work.ID)))
	seat, w := e.reload(t, e.seat.ID), e.reload(t, work.ID)
	if seat.Status != "closed" {
		t.Fatalf("seat status = %q, want closed over the pinned claim", seat.Status)
	}
	if w.Assignee != e.seat.ID || w.Metadata[beadmeta.StrandedSessionMetadataKey] != e.seat.ID {
		t.Fatalf("claim assignee=%q stranded_session=%q, want kept on the closed seat and stamped", w.Assignee, w.Metadata[beadmeta.StrandedSessionMetadataKey])
	}
	if w.Metadata[beadmeta.ContinuationGroupMetadataKey] != "main" || w.Metadata[beadmeta.SessionAffinityMetadataKey] != "require" {
		t.Fatalf("claim pin = %v, want the declared pin preserved", w.Metadata)
	}
}

// The killed close's work precheck counts only claims its release would
// actually give back: a continuation pin on a lane-direct route is kept
// seat-bound, so a killed seat holding only pins is not worth the effect,
// while one plain releasable claim beside the pin still is (ga-ll6s8s AC-4).
func TestCloseWorthRunningKilledSeatExcludesPins(t *testing.T) {
	cfg := &config.City{Workspace: config.Workspace{Name: "worth-town"}, Agents: []config.Agent{persistentWorker(), otherLane()}}
	info := session.Info{ID: "gc-1", SessionNameMetadata: "s-1", Template: "repo/worker"}
	store := beads.NewMemStore()
	createWork(t, store, "open", "gc-1", map[string]string{
		beadmeta.RoutedToMetadataKey:          "repo/other",
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   "require",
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

// The detector holds a stamped continuation pin even on a route a lane
// serves — the pin, not the route, keeps it — reporting it seat-bound with
// no route, re-alerting on D6's cadence while it stays, and ending its
// episode when the claim is taken over by hand (ga-ll6s8s AC-5).
func TestDetectorHoldsASeatBoundClaimOnAServedRoute(t *testing.T) {
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	store := fencedMemStore(t)
	seat, err := store.Create(beads.Bead{Title: "seat", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{"session_name": "s-1", "template": "repo/worker"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(seat.ID); err != nil {
		t.Fatal(err)
	}
	pin := createWork(t, store, "in_progress", seat.ID, map[string]string{
		beadmeta.RoutedToMetadataKey:          "repo/other",
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   "require",
		beadmeta.StrandedMetadataKey:          "true",
		beadmeta.StrandedSessionMetadataKey:   seat.ID,
		beadmeta.StrandedAssigneeMetadataKey:  seat.ID,
	})
	rec := events.NewFake()
	alerts := &strandedClaimAlerts{rec: rec, scanned: now.Add(-strandedRealertEvery)}
	legs := testWorkLegs("", &config.City{Agents: []config.Agent{persistentWorker(), otherLane()}}, store, nil)
	detectStrandedClaims(legs, store, nil, alerts, now)
	if cl := pinnedAlertReason(t, rec, pin.ID); cl.Reason != keptSeatBound || cl.Route != "" {
		t.Fatalf("alert entry for the pin = %+v, want reason %q and no route", cl, keptSeatBound)
	}
	// Before the cadence comes round the scan is skipped: no repeat.
	detectStrandedClaims(legs, store, nil, alerts, now.Add(strandedRealertEvery/2))
	if evts, _ := rec.List(events.Filter{Type: events.SessionStrandedClaims}); len(evts) != 1 {
		t.Fatalf("session.stranded_claims = %d before the cadence, want only the first", len(evts))
	}
	// On the cadence the episode repeats while the pin stays.
	detectStrandedClaims(legs, store, nil, alerts, now.Add(strandedRealertEvery))
	if evts, _ := rec.List(events.Filter{Type: events.SessionStrandedClaims}); len(evts) != 2 {
		t.Fatalf("session.stranded_claims = %d, want the episode's repeat", len(evts))
	}
	// Taken over by hand, the stamp is stale: cleared, the episode ends
	// without another alert, and the claim keeps its pin for its new owner.
	if err := store.Update(pin.ID, beads.UpdateOpts{Assignee: strPtr("gc-live")}); err != nil {
		t.Fatal(err)
	}
	detectStrandedClaims(legs, store, nil, alerts, now.Add(2*strandedRealertEvery))
	if evts, _ := rec.List(events.Filter{Type: events.SessionStrandedClaims}); len(evts) != 2 {
		t.Fatalf("session.stranded_claims = %d after the takeover, want no new alert", len(evts))
	}
	got, err := store.Get(pin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata[beadmeta.StrandedMetadataKey] == "true" || got.Metadata[beadmeta.StrandedSessionMetadataKey] != "" {
		t.Fatalf("stamp after the takeover = %v, want cleared", got.Metadata)
	}
	if got.Metadata[beadmeta.ContinuationGroupMetadataKey] != "main" || got.Metadata[beadmeta.SessionAffinityMetadataKey] != "require" {
		t.Fatalf("pin after the takeover = %v, want the declared pin preserved", got.Metadata)
	}
}

// The dead-assignee sweep keeps a continuation pinned claim on its dead
// seat and stamps it as that seat's stranded claim — one fenced write a
// later sweep does not replay — and only a release, never a keep, reports
// bead.dead_assignee_reopened (ga-ll6s8s AC-6).
func TestReleaseOrphanedPoolAssignments_KeepsAndStampsAContinuationPinnedClaim(t *testing.T) {
	store := fencedMemStore(t)
	seat, err := store.Create(beads.Bead{Title: "dead seat", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{"session_name": "s-1", "template": "repo/worker"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(seat.ID); err != nil {
		t.Fatal(err)
	}
	watched := &watchedWriteStore{MemStore: store}
	pin := createWork(t, watched, "in_progress", seat.ID, map[string]string{
		beadmeta.RoutedToMetadataKey:          "repo/worker",
		beadmeta.SessionIDMetadataKey:         seat.ID,
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   "require",
	})
	watched.watch = pin.ID
	snapshot, err := watched.Get(pin.ID)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{Workspace: config.Workspace{Name: "sweep-town"}, Agents: []config.Agent{persistentWorker()}}
	sweep := func() []releasedPoolAssignment {
		return releaseOrphanedPoolAssignments(watched, beads.SessionStore{Store: watched}, cfg, "", nil, []beads.Bead{snapshot}, nil, nil, nil, nil, nil, nil)
	}
	if released := sweep(); len(released) != 0 {
		t.Fatalf("released = %v, want the pin kept on its dead seat", released)
	}
	got, err := watched.Get(pin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Assignee != seat.ID || got.Status != "in_progress" {
		t.Fatalf("pin assignee=%q status=%q, want kept in_progress on the dead seat", got.Assignee, got.Status)
	}
	if got.Metadata[beadmeta.StrandedMetadataKey] != "true" ||
		got.Metadata[beadmeta.StrandedSessionMetadataKey] != seat.ID ||
		got.Metadata[beadmeta.StrandedAssigneeMetadataKey] != seat.ID {
		t.Fatalf("pin stamp = %v, want stranded on %s as its own assignee", got.Metadata, seat.ID)
	}
	if got.Metadata[beadmeta.ContinuationGroupMetadataKey] != "main" || got.Metadata[beadmeta.SessionAffinityMetadataKey] != "require" {
		t.Fatalf("pin metadata = %v, want the declared pin preserved", got.Metadata)
	}
	if watched.writes != 1 {
		t.Fatalf("writes on the pin = %d after the first sweep, want the one stamp", watched.writes)
	}
	// The second sweep replays nothing: the stamp already says exactly this.
	if released := sweep(); len(released) != 0 || watched.writes != 1 {
		t.Fatalf("second sweep released=%v writes=%d, want neither", released, watched.writes)
	}
	// Only a release reports bead.dead_assignee_reopened; a keep is silent.
	rec := events.NewFake()
	emitDeadAssigneeReopenedEvents(rec, []beads.Bead{got}, nil, time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC))
	if evts, _ := rec.List(events.Filter{Type: events.BeadDeadAssigneeReopened}); len(evts) != 0 {
		t.Fatalf("bead.dead_assignee_reopened = %d for a keep, want none", len(evts))
	}
}

// A stamped seat-bound pin taken over by hand for a live seat keeps its
// new assignment and pin: the detector clears the obsolete stamp without
// an alert, and the dead-assignee sweep — the same pass that stamped it —
// preserves the claim its live owner now holds (ga-ll6s8s AC-7).
func TestStrandedSeatBoundClaimReassignedByHandClearsItsStamp(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	store := fencedMemStore(t)
	deadSeat, err := store.Create(beads.Bead{Title: "dead seat", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{"session_name": "s-1", "template": "repo/worker"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(deadSeat.ID); err != nil {
		t.Fatal(err)
	}
	liveSeat, err := store.Create(beads.Bead{Title: "live seat", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{"session_name": "s-2", "template": "repo/worker"}})
	if err != nil {
		t.Fatal(err)
	}
	watched := &watchedWriteStore{MemStore: store}
	pin := createWork(t, watched, "in_progress", deadSeat.ID, map[string]string{
		beadmeta.RoutedToMetadataKey:          "repo/worker",
		beadmeta.SessionIDMetadataKey:         deadSeat.ID,
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   "require",
	})
	watched.watch = pin.ID
	cfg := &config.City{Workspace: config.Workspace{Name: "takeover-town"}, Agents: []config.Agent{persistentWorker()}}
	live := sessionInfosFromBeads([]beads.Bead{liveSeat})
	snapshot := func() beads.Bead {
		b, err := watched.Get(pin.ID)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	// The sweep finds the dead seat and stamps the pin it keeps.
	if released := releaseOrphanedPoolAssignments(watched, beads.SessionStore{Store: watched}, cfg, "", nil, []beads.Bead{snapshot()}, nil, nil, nil, nil, nil, nil); len(released) != 0 {
		t.Fatalf("released = %v, want the pin kept on its dead seat", released)
	}
	if watched.writes != 1 || snapshot().Metadata[beadmeta.StrandedSessionMetadataKey] != deadSeat.ID {
		t.Fatalf("writes = %d stamp = %v, want the pin stamped once", watched.writes, snapshot().Metadata)
	}
	// Taken over by hand for the live seat.
	if err := watched.Update(pin.ID, beads.UpdateOpts{Assignee: strPtr(liveSeat.ID), Metadata: map[string]string{beadmeta.SessionIDMetadataKey: liveSeat.ID}}); err != nil {
		t.Fatal(err)
	}
	rec := events.NewFake()
	alerts := &strandedClaimAlerts{rec: rec, scanned: now.Add(-strandedRealertEvery)}
	detectStrandedClaims(testWorkLegs("", cfg, watched, nil), watched, live, alerts, now)
	if evts, _ := rec.List(events.Filter{Type: events.SessionStrandedClaims}); len(evts) != 0 {
		t.Fatalf("session.stranded_claims = %d, want none for a claim a live seat holds", len(evts))
	}
	got := snapshot()
	if got.Assignee != liveSeat.ID || got.Status != "in_progress" {
		t.Fatalf("claim assignee=%q status=%q, want the live seat's, in progress", got.Assignee, got.Status)
	}
	if got.Metadata[beadmeta.StrandedMetadataKey] == "true" || got.Metadata[beadmeta.StrandedSessionMetadataKey] != "" {
		t.Fatalf("stamp after the takeover = %v, want cleared", got.Metadata)
	}
	if got.Metadata[beadmeta.ContinuationGroupMetadataKey] != "main" || got.Metadata[beadmeta.SessionAffinityMetadataKey] != "require" {
		t.Fatalf("pin after the takeover = %v, want the declared pin preserved", got.Metadata)
	}
	if watched.writes != 3 {
		t.Fatalf("writes = %d, want the stamp, the takeover and its clear and nothing else", watched.writes)
	}
	// The sweep over the live-assigned pin preserves it: no release, no
	// new stamp.
	if released := releaseOrphanedPoolAssignments(watched, beads.SessionStore{Store: watched}, cfg, "", live, []beads.Bead{snapshot()}, nil, nil, nil, nil, nil, nil); len(released) != 0 {
		t.Fatalf("released = %v, want the live owner's claim preserved", released)
	}
	if watched.writes != 3 || snapshot().Metadata[beadmeta.StrandedMetadataKey] == "true" {
		t.Fatalf("writes = %d stamp = %v, want the live-assigned pin untouched", watched.writes, snapshot().Metadata)
	}
}

// The confirmed-orphan close lands over a continuation pin on a served
// route: onlyStrandedWork counts it, the close's cascade keeps it seat-bound,
// stamps it and alerts (ga-ll6s8s AC-4; the pin-carrying row of
// TestOrphanCloseCompletesOverStrandedClaims).
func TestOrphanCloseCompletesOverAContinuationPinnedClaim(t *testing.T) {
	env := newCloseOrphanEnv(t)
	if err := beads.StampOpenedStore(env.store, "MemStore", gate.Auto, false, nil, nil); err != nil {
		t.Fatal(err) // the stamp is a fenced write
	}
	if err := env.store.SetMetadataBatch(env.work.ID, map[string]string{
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   "require",
	}); err != nil {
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
	if got := env.get(t, env.session.ID); got.Status != "closed" {
		t.Fatalf("seat status = %q, want closed over the pinned claim", got.Status)
	}
	work := env.get(t, env.work.ID)
	if work.Assignee != "polecat-1" || work.Metadata[beadmeta.StrandedSessionMetadataKey] != env.session.ID {
		t.Fatalf("claim assignee=%q stranded_session=%q, want kept on the closed seat and stamped", work.Assignee, work.Metadata[beadmeta.StrandedSessionMetadataKey])
	}
	if work.Metadata[beadmeta.ContinuationGroupMetadataKey] != "main" || work.Metadata[beadmeta.SessionAffinityMetadataKey] != "require" {
		t.Fatalf("claim pin = %v, want the declared pin preserved", work.Metadata)
	}
	evts, _ := rec.List(events.Filter{Type: events.SessionStrandedClaims})
	if len(evts) != 1 || !strings.Contains(string(evts[0].Payload), `"reason":"`+keptSeatBound+`"`) {
		t.Fatalf("session.stranded_claims = %+v, want one naming the pin seat-bound", evts)
	}
}
