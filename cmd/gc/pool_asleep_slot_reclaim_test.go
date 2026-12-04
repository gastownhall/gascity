package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// The issue #9117 characterization pins: a bounded pool held by an open,
// asleep, freeable, pool-managed slot row whose runtime is gone, while
// unassigned work is routed to the pool. The reconciler must free the slot so
// a replacement session can claim the routed work — through the legacy
// orphan close when nothing else of the template is desired, through the pool
// reap when a sibling slot keeps the template desired.

// poolAsleepSlotFixture is a legacy city runtime over the real tick phases,
// a pool template "worker" (min 0, max 2), one open asleep slot-1 row
// (city-stop, its runtime never started) and one open routed work bead;
// tests add the second asleep or running row that fills the pool. max=2 with
// both slots asleep is the #9117 world: the demand pass cannot reuse an
// asleep row and has no free slot, so only the reconciler's closes can free
// one. spOverride and storeOverride replace the fixture's provider and city
// bead store (nil keeps the defaults); seeding goes through storeOverride
// when present so its wrapped store holds the seeded rows.
type poolAsleepSlotFixture struct {
	cr    *CityRuntime
	store beads.Store
	fake  *runtime.Fake
	slot1 string // the asleep row's bead ID
}

func newPoolAsleepSlotFixture(t *testing.T, spOverride runtime.Provider, storeOverride beads.Store) *poolAsleepSlotFixture {
	t.Helper()
	// Host IO pressure must not skip the fixture's passes.
	t.Setenv(fsPressureThresholdEnv, "100")
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeSoftReloadConfig(t, tomlPath, "")
	f, err := os.OpenFile(tomlPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open config: %v", err)
	}
	if _, err := fmt.Fprintf(f, "\n[daemon]\nsession_reconciler = \"legacy\"\n\n[[agent]]\nname = \"worker\"\nstart_command = \"true\"\nmin_active_sessions = 0\nmax_active_sessions = 2\n"); err != nil {
		_ = f.Close()
		t.Fatalf("append config: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close config: %v", err)
	}
	cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)

	var seedStore beads.Store = beads.NewMemStore()
	if storeOverride != nil {
		seedStore = storeOverride
	}
	fx := &poolAsleepSlotFixture{store: seedStore}
	fx.slot1 = fx.addAsleepRow(t, 1)
	if _, err := seedStore.Create(beads.Bead{
		Title:    "routed work",
		Type:     "task",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}); err != nil {
		t.Fatalf("Create(routed work): %v", err)
	}

	// The asleep rows' runtimes are intentionally never started: they are
	// gone, not corpses, so only the reconciler's close gates can free the
	// slots.
	fake := runtime.NewFake()
	var sp runtime.Provider
	sp = runtime.NewFakeProfile(runtime.ProfileTmux, runtime.FullFake{Fake: fake})
	if spOverride != nil {
		sp = spOverride
	}
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath:                cityPath,
		CityName:                "test-city",
		TomlPath:                tomlPath,
		ConfigRev:               configRev,
		Cfg:                     cfg,
		SP:                      sp,
		BuildFnWithSessionBeads: supervisorBuildAgentsFnWithSessionBeads(cityPath, "test-city", io.Discard),
		Dops:                    newDrainOps(sp),
		Rec:                     events.Discard,
		Stdout:                  io.Discard,
		Stderr:                  io.Discard,
	})
	cr.od = nil
	cs := newControllerState(context.Background(), cfg, sp, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = seedStore
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()
	cr.trace = newSessionReconcilerTraceManager(cityPath, "test-city", io.Discard)
	fx.cr, fx.fake = cr, fake
	return fx
}

// addAsleepRow seeds an open asleep slot-N row (city-stop, runtime never
// started) and returns its bead ID.
func (fx *poolAsleepSlotFixture) addAsleepRow(t *testing.T, slot int) string {
	t.Helper()
	row, err := fx.store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
	})
	if err != nil {
		t.Fatalf("Create(asleep slot %d): %v", slot, err)
	}
	name := "worker-" + row.ID
	if err := fx.store.SetMetadataBatch(row.ID, map[string]string{
		"template":       "worker",
		"session_name":   name,
		"session_origin": "ephemeral",
		"pool_managed":   "true",
		"pool_slot":      fmt.Sprintf("%d", slot),
		"generation":     "1",
		"instance_token": fmt.Sprintf("tok-%d", slot),
		"state":          "asleep",
		"sleep_reason":   string(sessionpkg.SleepReasonCityStop),
		"slept_at":       time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("SetMetadataBatch(asleep slot %d): %v", slot, err)
	}
	return row.ID
}

// openSessionRows lists every session bead, closed rows included. A partial
// census still returns its rows, so the assertion read keeps them.
func (fx *poolAsleepSlotFixture) openSessionRows(t *testing.T) []beads.Bead {
	t.Helper()
	rows, err := fx.store.List(beads.ListQuery{Label: sessionBeadLabel, IncludeClosed: true})
	if err != nil {
		var partial *beads.PartialResultError
		if !errors.As(err, &partial) {
			t.Fatalf("List(sessions): %v", err)
		}
	}
	return rows
}

// fakeStarts counts the runtime Start calls the fake provider saw.
func (fx *poolAsleepSlotFixture) fakeStarts() int {
	n := 0
	for _, c := range fx.fake.SnapshotCalls() {
		if c.Method == "Start" {
			n++
		}
	}
	return n
}

// TestPoolAsleepSlotReclaimLegacyTicks pins AC-1 of the #9117
// characterization: with max_active_sessions=2 and both slots held by open
// asleep rows (city-stop, runtimes gone, liveness readable) while one routed
// work bead waits, the first steady tick frees the slots — the
// undesired-pool sweep closes both rows (gc_swept: no assigned work; nothing
// of the template is desired, so the demand pass cannot reuse an asleep row
// and has no free slot for a fresh one) ahead of the reconciler's own orphan
// close — and the second tick's demand pass plans exactly one fresh slot-1
// create for the routed work.
func TestPoolAsleepSlotReclaimLegacyTicks(t *testing.T) {
	fx := newPoolAsleepSlotFixture(t, nil, nil)
	slot2 := fx.addAsleepRow(t, 2)

	runFixtureTick(fx.cr, "patrol")

	want := sessionpkg.CanonicalCloseReason("gc_swept")
	for _, id := range []string{fx.slot1, slot2} {
		seed, err := fx.store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if seed.Status != "closed" || seed.Metadata["close_reason"] != want {
			t.Fatalf("asleep row %s status %q close_reason %q, want closed with %q (the undesired-pool sweep)", id, seed.Status, seed.Metadata["close_reason"], want)
		}
	}
	if starts := fx.fakeStarts(); starts != 0 {
		t.Fatalf("runtime Start calls after tick 1 = %d, want 0 (no slot was free to create into)", starts)
	}
	if rows := fx.openSessionRows(t); len(rows) != 2 {
		t.Fatalf("session rows after tick 1 = %d, want the two seeds alone", len(rows))
	}

	runFixtureTick(fx.cr, "patrol")
	if !fx.cr.waitForAsyncStarts() {
		t.Fatal("async starts did not settle after tick 2")
	}

	rows := fx.openSessionRows(t)
	successors := 0
	for _, r := range rows {
		if r.ID == fx.slot1 || r.ID == slot2 {
			continue
		}
		successors++
		if r.Status != "open" || r.Metadata["pool_slot"] != "1" {
			t.Fatalf("successor %s status %q pool_slot %q, want open in slot 1", r.ID, r.Status, r.Metadata["pool_slot"])
		}
	}
	if successors != 1 {
		t.Fatalf("successor session rows after tick 2 = %d, want exactly one fresh slot-1 create (rows %v)", successors, rows)
	}
	if starts := fx.fakeStarts(); starts != 1 {
		t.Fatalf("runtime Start calls after tick 2 = %d, want the one replacement start", starts)
	}
}

// TestPoolAsleepSlotReclaimHoldsKeepTheRow pins AC-1's edge table at the
// unit seam the #9117 repro established: a freeable asleep pool row whose
// runtime is gone is reaped for each freeable sleep marker (and with no
// marker at all once it has slept), while every deliberate hold — an
// operator's suspend, a user or wait hold, a leased pending create, a named
// row, a manual row — keeps the slot, and open assigned work refuses the
// free-slot close (the wake it earns is the awake set's, pinned with its
// WorkBeads input in compute_awake_set_test.go).
func TestPoolAsleepSlotReclaimHoldsKeepTheRow(t *testing.T) {
	now := "2026-03-08T12:00:00Z"
	cases := []struct {
		name    string
		meta    map[string]string
		nonPool bool
		close   bool
	}{
		{name: "city-stop", meta: map[string]string{"state": "asleep", "sleep_reason": string(sessionpkg.SleepReasonCityStop)}, close: true},
		{name: "idle-timeout", meta: map[string]string{"state": "asleep", "sleep_reason": string(sessionpkg.SleepReasonIdleTimeout)}, close: true},
		{name: "runtime-missing", meta: map[string]string{"state": "asleep", "sleep_reason": string(sessionpkg.SleepReasonRuntimeMissing)}, close: true},
		{name: "drained", meta: map[string]string{"state": "drained"}, close: true},
		{name: "marker-less-slept", meta: map[string]string{"state": "asleep", "slept_at": "2026-03-08T11:00:00Z"}, close: true},
		{name: "user-hold", meta: map[string]string{"state": "asleep", "sleep_reason": string(sessionpkg.SleepReasonUserHold)}},
		{name: "wait-hold", meta: map[string]string{"state": "asleep", "sleep_reason": string(sessionpkg.SleepReasonWaitHold)}},
		{name: "operator-suspend", meta: map[string]string{"state": "suspended", "sleep_intent": string(sessionpkg.SleepReasonUserHold), "suspended_at": now, "held_until": "2026-03-08T13:00:00Z"}},
		{name: "leased-pending-create", meta: map[string]string{"state": "start-pending", "pending_create_claim": boolMetadata(true), "pending_create_started_at": now}},
		{name: "named-row", meta: map[string]string{"state": "asleep", "sleep_reason": string(sessionpkg.SleepReasonCityStop), namedSessionMetadataKey: boolMetadata(true), namedSessionIdentityMetadata: "worker"}},
		{name: "manual-row", meta: map[string]string{"state": "asleep", "sleep_reason": string(sessionpkg.SleepReasonCityStop), "session_origin": "manual"}, nonPool: true},
		{name: "assigned-work-refuses-the-close", meta: map[string]string{"state": "asleep", "sleep_reason": string(sessionpkg.SleepReasonCityStop)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			maxOne := 1
			env.cfg = &config.City{
				Agents: []config.Agent{{Name: "worker", MaxActiveSessions: &maxOne}},
			}
			env.addDesired("worker-1", "worker", false) // dead runtime
			session := env.createSessionBead("worker-1", "worker")
			meta := map[string]string{}
			if !tc.nonPool {
				meta[poolManagedMetadataKey] = boolMetadata(true)
				meta["pool_slot"] = "1"
			}
			for k, v := range tc.meta {
				meta[k] = v
			}
			env.setSessionMetadata(&session, meta)

			if tc.name == "assigned-work-refuses-the-close" {
				if _, err := env.store.Create(beads.Bead{
					Title:    "assigned work",
					Type:     "task",
					Assignee: "worker-1",
				}); err != nil {
					t.Fatalf("creating assigned work: %v", err)
				}
			} else {
				if _, err := env.store.Create(beads.Bead{
					Title:    "routed work",
					Type:     "task",
					Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
				}); err != nil {
					t.Fatalf("creating routed work: %v", err)
				}
			}
			env.clk.Time = env.clk.Time.Add(time.Minute)

			env.reconcile([]beads.Bead{session})

			got, err := env.store.Get(session.ID)
			if err != nil {
				t.Fatalf("Get(%s): %v", session.ID, err)
			}
			switch {
			case tc.close && got.Status != "closed":
				t.Fatalf("asleep %s pool row status = %q, want closed: the freeable slot must be reaped so routed work can get a replacement session", tc.name, got.Status)
			case !tc.close && got.Status == "closed":
				t.Fatalf("asleep %s pool row status = closed, want the hold (or the assigned work) to keep the slot", tc.name)
			}
		})
	}
}

// addActiveSlot2 seeds a second open slot-2 row whose runtime the fixture
// starts, with one open work bead assigned to it: the sibling that keeps the
// template desired. It returns the slot-2 row's runtime name.
func (fx *poolAsleepSlotFixture) addActiveSlot2(t *testing.T) string {
	t.Helper()
	row, err := fx.store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
	})
	if err != nil {
		t.Fatalf("Create(session 2): %v", err)
	}
	name := "worker-" + row.ID
	if err := fx.store.SetMetadataBatch(row.ID, map[string]string{
		"template":             "worker",
		"session_name":         name,
		"session_origin":       "ephemeral",
		"pool_managed":         "true",
		"pool_slot":            "2",
		"generation":           "1",
		"instance_token":       "tok-2",
		"state":                "awake",
		"state_reason":         "creation_complete",
		"creation_complete_at": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("SetMetadataBatch(session 2): %v", err)
	}
	if _, err := fx.store.Create(beads.Bead{
		Title:    "assigned work",
		Type:     "task",
		Assignee: name,
	}); err != nil {
		t.Fatalf("Create(assigned work): %v", err)
	}
	if err := fx.fake.Start(context.Background(), name, runtime.Config{Command: "true"}); err != nil {
		t.Fatalf("Start(%s): %v", name, err)
	}
	return name
}

// TestPoolAsleepSlotReclaimPoolReapTicks pins AC-2: with max=2 and a second
// slot running assigned work (the template desired), the asleep slot-1 row is
// discovered into the desired state and the first steady tick frees it
// through the pool reap (the freeable-slot close, which keeps the sleep
// reason as its close code), not the orphan close; the second tick plans the
// fresh slot-1 create for the routed work.
func TestPoolAsleepSlotReclaimPoolReapTicks(t *testing.T) {
	fx := newPoolAsleepSlotFixture(t, nil, nil)
	slot2 := fx.addActiveSlot2(t)

	runFixtureTick(fx.cr, "patrol")

	seed, err := fx.store.Get(fx.slot1)
	if err != nil {
		t.Fatalf("Get(%s): %v", fx.slot1, err)
	}
	if want := sessionpkg.CanonicalCloseReason(string(sessionpkg.SleepReasonCityStop)); seed.Status != "closed" || seed.Metadata["close_reason"] != want {
		t.Fatalf("asleep slot-1 row %s status %q close_reason %q, want closed with %q (the pool reap keeps the sleep reason)", fx.slot1, seed.Status, seed.Metadata["close_reason"], want)
	}
	second, err := fx.store.Get(beadIDOfName(fx.openSessionRows(t), slot2))
	if err != nil || second.Status != "open" {
		t.Fatalf("running slot-2 row status %q (%v), want open", second.Status, err)
	}
	if starts := fx.fakeStarts(); starts != 1 {
		t.Fatalf("runtime Start calls after tick 1 = %d, want the fixture's slot-2 start only", starts)
	}

	runFixtureTick(fx.cr, "patrol")
	if !fx.cr.waitForAsyncStarts() {
		t.Fatal("async starts did not settle after tick 2")
	}

	successors := 0
	for _, r := range fx.openSessionRows(t) {
		if r.ID == fx.slot1 || r.Metadata["session_name"] == slot2 {
			continue
		}
		successors++
		if r.Status != "open" || r.Metadata["pool_slot"] != "1" {
			t.Fatalf("successor %s status %q pool_slot %q, want open in slot 1", r.ID, r.Status, r.Metadata["pool_slot"])
		}
	}
	if successors != 1 {
		t.Fatal("successor session rows after tick 2 != 1, want exactly one fresh slot-1 create")
	}
	if starts := fx.fakeStarts(); starts != 2 {
		t.Fatalf("runtime Start calls after tick 2 = %d, want the replacement start beside the fixture's", starts)
	}
}

// beadIDOfName finds the session row whose session_name is name.
func beadIDOfName(rows []beads.Bead, name string) string {
	for _, r := range rows {
		if r.Metadata["session_name"] == name {
			return r.ID
		}
	}
	return ""
}

// TestPoolAsleepSlotReclaimLivenessErrorHoldsSlot pins AC-4's steady-tick
// half: while the liveness read of the asleep rows errors (wrapping
// ErrRuntimeUnavailable), no tick closes either row and no tick creates a
// replacement — the slots stay held until the observation recovers.
func TestPoolAsleepSlotReclaimLivenessErrorHoldsSlot(t *testing.T) {
	fake := runtime.NewFake()
	sp := &startUnavailableLivenessProvider{Fake: fake}
	fx := newPoolAsleepSlotFixture(t, sp, nil)
	slot2 := fx.addAsleepRow(t, 2)

	for tick := 0; tick < 3; tick++ {
		runFixtureTick(fx.cr, "patrol")
		for _, id := range []string{fx.slot1, slot2} {
			seed, err := fx.store.Get(id)
			if err != nil {
				t.Fatalf("Get(%s): %v", id, err)
			}
			if seed.Status != "open" {
				t.Fatalf("tick %d closed asleep row %s under a liveness observation error (status %q), want the fail-closed skip", tick, id, seed.Status)
			}
		}
	}
	if rows := fx.openSessionRows(t); len(rows) != 2 {
		t.Fatalf("session rows = %d, want the two seeds alone (no fresh create under the error)", len(rows))
	}
	if starts := fx.fakeStarts(); starts != 0 {
		t.Fatalf("runtime Start calls = %d, want 0 (no fresh create in any tick)", starts)
	}
}

// TestPoolAsleepSlotReclaimLivenessErrorRecordsSkippedClose pins AC-4's
// trace half at the unit seam: the same tick records an orphan-close decision
// with outcome skipped_liveness_error for the row it held.
func TestPoolAsleepSlotReclaimLivenessErrorRecordsSkippedClose(t *testing.T) {
	env := newReconcilerTestEnv(t)
	maxOne := 1
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker", MaxActiveSessions: &maxOne}}}
	session := env.createSessionBead("worker-1", "worker")
	env.setSessionMetadata(&session, map[string]string{
		poolManagedMetadataKey: boolMetadata(true),
		"pool_slot":            "1",
		"state":                "asleep",
		"sleep_reason":         string(sessionpkg.SleepReasonCityStop),
	})
	if _, err := env.store.Create(beads.Bead{
		Title:    "routed work",
		Type:     "task",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}); err != nil {
		t.Fatalf("creating routed work: %v", err)
	}
	env.clk.Time = env.clk.Time.Add(time.Minute)

	trace := env.interruptedCloseTick(t, &startUnavailableLivenessProvider{Fake: env.sp}, false)

	rec := poolTraceDecision(t, trace, TraceSiteReconcilerCloseOrphan)
	if rec.OutcomeCode != TraceOutcomeSkippedLivenessError {
		t.Fatalf("close-orphan decision outcome = %q, want %q (the fail-closed liveness skip)", rec.OutcomeCode, TraceOutcomeSkippedLivenessError)
	}
	if rec.SessionName != "worker-1" {
		t.Fatalf("close-orphan decision session = %q, want worker-1", rec.SessionName)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status != "open" {
		t.Fatalf("row status = %q, want open under the observation error", got.Status)
	}
}

// degradedSessionCensusStore degrades the session census legs: while
// degraded is set, every List shaped like a session-census leg (the session
// type or the gc:session label) answers with its rows and a
// PartialResultError — the degraded tier's read AC-6 pins.
type degradedSessionCensusStore struct {
	beads.Store
	degraded bool
}

func (s *degradedSessionCensusStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	rows, err := s.Store.List(q)
	if !s.degraded || (q.Type != sessionBeadType && q.Label != sessionBeadLabel) {
		return rows, err
	}
	return rows, &beads.PartialResultError{Op: "list", Err: errors.New("sim: session leg degraded")}
}

// TestPoolAsleepSlotReclaimStorePartialHoldsCloseAndCreate pins AC-6's
// steady-tick half: while the session census reads degraded (partial), one
// steady tick neither closes the asleep rows nor creates a replacement; once
// the census reads complete again, the AC-1 close-then-create sequence
// follows on the next two ticks.
func TestPoolAsleepSlotReclaimStorePartialHoldsCloseAndCreate(t *testing.T) {
	store := &degradedSessionCensusStore{Store: beads.NewMemStore(), degraded: true}
	fx := newPoolAsleepSlotFixture(t, nil, store)
	slot2 := fx.addAsleepRow(t, 2)

	runFixtureTick(fx.cr, "patrol")
	for _, id := range []string{fx.slot1, slot2} {
		seed, err := fx.store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if seed.Status != "open" {
			t.Fatalf("asleep row %s status under a partial census = %q, want open", id, seed.Status)
		}
	}
	if rows := fx.openSessionRows(t); len(rows) != 2 || fx.fakeStarts() != 0 {
		t.Fatalf("session rows = %d, starts = %d, want the two seeds alone and no create under the partial census", len(rows), fx.fakeStarts())
	}

	store.degraded = false
	runFixtureTick(fx.cr, "patrol")
	for _, id := range []string{fx.slot1, slot2} {
		seed, err := fx.store.Get(id)
		if err != nil || seed.Status != "closed" {
			t.Fatalf("asleep row %s status after the first complete tick = %q (%v), want closed", id, seed.Status, err)
		}
	}

	runFixtureTick(fx.cr, "patrol")
	if !fx.cr.waitForAsyncStarts() {
		t.Fatal("async starts did not settle after the second complete tick")
	}
	successors := 0
	for _, r := range fx.openSessionRows(t) {
		if r.ID != fx.slot1 && r.ID != slot2 {
			successors++
		}
	}
	if successors != 1 || fx.fakeStarts() != 1 {
		t.Fatalf("successors = %d, starts = %d, want the one fresh slot-1 create once the census completed", successors, fx.fakeStarts())
	}
}

// TestPoolAsleepSlotReclaimStorePartialRecordsSkippedClose pins AC-6's trace
// half at the unit seam: a partial store view skips the orphan close with
// store_query_partial=true, and the next complete pass closes the row.
func TestPoolAsleepSlotReclaimStorePartialRecordsSkippedClose(t *testing.T) {
	env := newReconcilerTestEnv(t)
	maxOne := 1
	env.cfg = &config.City{Agents: []config.Agent{{Name: "worker", MaxActiveSessions: &maxOne}}}
	session := env.createSessionBead("worker-1", "worker")
	env.setSessionMetadata(&session, map[string]string{
		poolManagedMetadataKey: boolMetadata(true),
		"pool_slot":            "1",
		"state":                "asleep",
		"sleep_reason":         string(sessionpkg.SleepReasonCityStop),
	})
	if _, err := env.store.Create(beads.Bead{
		Title:    "routed work",
		Type:     "task",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}); err != nil {
		t.Fatalf("creating routed work: %v", err)
	}
	env.clk.Time = env.clk.Time.Add(time.Minute)

	trace := env.interruptedCloseTick(t, env.sp, true)

	rec := poolTraceDecision(t, trace, TraceSiteReconcilerCloseOrphan)
	if rec.OutcomeCode != TraceOutcomeSkipped {
		t.Fatalf("close-orphan decision outcome = %q, want %q", rec.OutcomeCode, TraceOutcomeSkipped)
	}
	if rec.Fields["store_query_partial"] != true {
		t.Fatalf("close-orphan skip fields = %+v, want store_query_partial=true", rec.Fields)
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", session.ID, err)
	}
	if got.Status != "open" {
		t.Fatalf("row status = %q, want open under the partial census", got.Status)
	}

	env.interruptedCloseTick(t, env.sp, false)
	if got, err = env.store.Get(session.ID); err != nil || got.Status != "closed" {
		t.Fatalf("row status after the complete pass = %q (%v), want closed", got.Status, err)
	}
}

// TestPoolAsleepSlotReclaimBootDefersClose pins AC-5: the controller's boot
// reconcile defers session closes, so AC-1's world survives startup with the
// asleep rows open; the first steady tick after boot closes them and the
// second plans the fresh slot-1 create.
func TestPoolAsleepSlotReclaimBootDefersClose(t *testing.T) {
	fx := newPoolAsleepSlotFixture(t, nil, nil)
	slot2 := fx.addAsleepRow(t, 2)

	if !fx.cr.startupReconcile(context.Background()) {
		t.Fatal("the startup step did not complete")
	}
	for _, id := range []string{fx.slot1, slot2} {
		seed, err := fx.store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if seed.Status != "open" {
			t.Fatalf("asleep row %s status after boot = %q, want open (boot defers session closes)", id, seed.Status)
		}
	}
	if rows := fx.openSessionRows(t); len(rows) != 2 || fx.fakeStarts() != 0 {
		t.Fatalf("session rows = %d, starts = %d, want the two seeds alone and no starts after boot", len(rows), fx.fakeStarts())
	}

	runFixtureTick(fx.cr, "patrol")
	for _, id := range []string{fx.slot1, slot2} {
		seed, err := fx.store.Get(id)
		if err != nil || seed.Status != "closed" {
			t.Fatalf("asleep row %s status after tick 1 = %q (%v), want closed", id, seed.Status, err)
		}
	}

	runFixtureTick(fx.cr, "patrol")
	if !fx.cr.waitForAsyncStarts() {
		t.Fatal("async starts did not settle after tick 2")
	}
	successors := 0
	for _, r := range fx.openSessionRows(t) {
		if r.ID != fx.slot1 && r.ID != slot2 {
			successors++
		}
	}
	if successors != 1 || fx.fakeStarts() != 1 {
		t.Fatalf("successors = %d, starts = %d, want the one fresh slot-1 create", successors, fx.fakeStarts())
	}
}
