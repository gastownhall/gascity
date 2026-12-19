package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// asleepSlotTemplate is the pool template every asleep-slot reclaim fixture
// configures.
const asleepSlotTemplate = "worker"

// asleepSlotEnv is a legacy controller over one bounded pool: an asleep
// slot-1 row whose runtime is gone and one unassigned work bead routed to the
// pool. Each tick runs the production legacy tick phases in order.
type asleepSlotEnv struct {
	t       *testing.T
	cityDir string
	cfg     *config.City
	store   *beads.MemStore
	census  *partialCensusStore
	fake    *runtime.Fake
	cr      *CityRuntime
	// buildErr captures the demand build's stderr.
	buildErr *syncBuffer
	row      beads.Bead
	work     beads.Bead
	// seeded holds the session rows the fixture created.
	seeded map[string]bool
	// seen counts the close-orphan decisions for the slot-1 row already
	// returned by an earlier tick.
	seen int
}

// partialCensusStore wraps the city store for the demand build. While
// partial is set, its session-census lists return their rows together with a
// PartialResultError, as a bd list that failed to parse some rows does.
type partialCensusStore struct {
	beads.Store
	partial atomic.Bool
}

func (s *partialCensusStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	rows, err := s.Store.List(q)
	if err != nil || !s.partial.Load() {
		return rows, err
	}
	if q.Type == sessionBeadType || q.Label == sessionBeadLabel {
		return rows, &beads.PartialResultError{Op: "bd list", Err: errors.New("unparseable session row")}
	}
	return rows, nil
}

// asleepSlotOption adjusts an asleepSlotEnv before its runtime is built.
type asleepSlotOption func(*asleepSlotEnv)

// withMaxActive sets the pool's max_active_sessions (default 1).
func withMaxActive(n int) asleepSlotOption {
	return func(e *asleepSlotEnv) { e.cfg.Agents[0].MaxActiveSessions = intPtr(n) }
}

func newAsleepSlotEnv(t *testing.T, rowMeta map[string]string, opts ...asleepSlotOption) *asleepSlotEnv {
	t.Helper()
	cityDir := t.TempDir()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "reclaim-town"},
		Session:   config.SessionConfig{Provider: "fake"},
		Agents: []config.Agent{{
			Name:              asleepSlotTemplate,
			StartCommand:      "true",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(1),
		}},
	}
	store := beads.NewMemStore()
	now := time.Now().UTC()
	row := createCanonicalPoolSession(t, store, &cfg.Agents[0], now.Add(-time.Hour), 1)
	meta := map[string]string{
		"state":                     "asleep",
		"sleep_reason":              string(sessionpkg.SleepReasonCityStop),
		"slept_at":                  now.Add(-30 * time.Minute).Format(time.RFC3339),
		"pending_create_claim":      "",
		"pending_create_started_at": "",
	}
	for k, v := range rowMeta {
		meta[k] = v
	}
	if err := store.SetMetadataBatch(row.ID, meta); err != nil {
		t.Fatalf("setting asleep row metadata: %v", err)
	}
	row, err := store.Get(row.ID)
	if err != nil {
		t.Fatalf("reloading asleep row: %v", err)
	}
	work, err := store.Create(beads.Bead{
		Title:    "routed work",
		Type:     "task",
		Status:   "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: asleepSlotTemplate},
	})
	if err != nil {
		t.Fatalf("creating routed work: %v", err)
	}

	tracer := newSessionReconcilerTracer(cityDir, cfg.Workspace.Name, io.Discard)
	if _, err := tracer.armStore.upsertArm(TraceArm{
		ScopeType:      TraceArmScopeTemplate,
		ScopeValue:     asleepSlotTemplate,
		Source:         TraceArmSourceManual,
		Level:          TraceModeDetail,
		ArmedAt:        now,
		ExpiresAt:      now.Add(time.Hour),
		LastExtendedAt: now,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("arming trace: %v", err)
	}
	t.Cleanup(func() { _ = tracer.Close() })

	e := &asleepSlotEnv{
		t:        t,
		cityDir:  cityDir,
		cfg:      cfg,
		store:    store,
		census:   &partialCensusStore{Store: store},
		fake:     runtime.NewFake(),
		buildErr: newSyncBuffer(),
		row:      row,
		work:     work,
		seeded:   map[string]bool{row.ID: true},
	}
	build := standaloneBuildAgentsFnWithSessionBeads(cfg.Workspace.Name, cityDir, now, e.buildErr)
	e.cr = &CityRuntime{
		cityPath:            cityDir,
		cityName:            cfg.Workspace.Name,
		cfg:                 cfg,
		sp:                  e.fake,
		trace:               tracer,
		standaloneCityStore: store,
		sessionDrains:       newDrainTracker(),
		wg:                  fixedWispGC{},
		rec:                 events.Discard,
		logPrefix:           "test",
		stdout:              io.Discard,
		stderr:              io.Discard,
		buildFnWithSessionBeads: func(c *config.City, sp runtime.Provider, _ beads.Store, rigStores map[string]beads.Store, sb *sessionBeadSnapshot, cycle *sessionReconcilerTraceCycle) DesiredStateResult {
			return build(c, sp, e.census, rigStores, sb, cycle)
		},
	}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

// withRuntime replaces the runtime provider the controller observes.
func withRuntime(sp func(*runtime.Fake) runtime.Provider) asleepSlotOption {
	return func(e *asleepSlotEnv) { e.cr.sp = sp(e.fake) }
}

// startup runs the controller's boot reconcile.
func (e *asleepSlotEnv) startup() {
	e.t.Helper()
	if !e.cr.startupReconcile(context.Background()) {
		e.t.Fatal("startup reconcile did not complete")
	}
	if !e.cr.waitForAsyncStarts() {
		e.t.Fatal("boot reconcile's async session starts did not finish")
	}
}

// tick runs one steady patrol tick through the production legacy phases.
func (e *asleepSlotEnv) tick() {
	e.t.Helper()
	var dirty atomic.Bool
	lastProviderName := "fake"
	var prevPoolRunning map[string]bool
	e.cr.tick(context.Background(), &dirty, &lastProviderName, e.cityDir, &prevPoolRunning, "patrol")
	if !e.cr.waitForAsyncStarts() || !e.cr.waitForAsyncStops() {
		e.t.Fatal("tick's async session starts or stops did not finish")
	}
}

// rowBead reads the slot-1 row's current bead.
func (e *asleepSlotEnv) rowBead() beads.Bead {
	e.t.Helper()
	got, err := e.store.Get(e.row.ID)
	if err != nil {
		e.t.Fatalf("reading slot-1 row: %v", err)
	}
	return got
}

// freshCreates returns the open pool rows the demand pass created: every
// open worker row the fixture did not seed. A max_active_sessions=1 pool's
// fresh row takes the template's canonical identity and stamps no pool_slot.
func (e *asleepSlotEnv) freshCreates() []beads.Bead {
	e.t.Helper()
	rows, err := e.store.List(beads.ListQuery{Type: sessionBeadType})
	if err != nil {
		e.t.Fatalf("listing session rows: %v", err)
	}
	var fresh []beads.Bead
	for _, b := range rows {
		if e.seeded[b.ID] || b.Status == "closed" {
			continue
		}
		if b.Metadata["template"] == asleepSlotTemplate {
			fresh = append(fresh, b)
		}
	}
	return fresh
}

// closeOrphanDecisions returns the close-orphan decisions recorded for the
// slot-1 row since the previous call.
func (e *asleepSlotEnv) closeOrphanDecisions() []SessionReconcilerTraceRecord {
	e.t.Helper()
	records, err := ReadTraceRecords(traceCityRuntimeDir(e.cityDir), TraceFilter{SiteCode: TraceSiteReconcilerCloseOrphan})
	if err != nil {
		e.t.Fatalf("reading trace records: %v", err)
	}
	name := e.row.Metadata["session_name"]
	var mine []SessionReconcilerTraceRecord
	for _, r := range records {
		if r.SessionName == name {
			mine = append(mine, r)
		}
	}
	fresh := mine[e.seen:]
	e.seen = len(mine)
	return fresh
}

func outcomesOf(records []SessionReconcilerTraceRecord) []TraceOutcomeCode {
	out := make([]TraceOutcomeCode, 0, len(records))
	for _, r := range records {
		out = append(out, r.OutcomeCode)
	}
	return out
}

// requireFreedUndesired asserts the tick just run closed the undesired
// slot-1 row through the free-slot close of sweepUndesiredPoolSessionBeads
// (the gc_swept sweep, bead_reconcile_tick's
// bead_reconcile.sweep_undesired_pool_sessions sub-phase), which runs before
// the reconciler's orphan close and leaves it nothing to decide.
func (e *asleepSlotEnv) requireFreedUndesired(tick string) {
	e.t.Helper()
	got := e.rowBead()
	if got.Status != "closed" {
		e.t.Fatalf("%s: slot-1 row status = %q, want closed", tick, got.Status)
	}
	if reason, want := got.Metadata["close_reason"], sessionpkg.CanonicalCloseReason("gc_swept"); reason != want {
		e.t.Fatalf("%s: slot-1 close_reason = %q, want the undesired pool sweep's %q", tick, reason, want)
	}
	if decisions := e.closeOrphanDecisions(); len(decisions) != 0 {
		e.t.Fatalf("%s: close-orphan decisions = %v, want none (the sweep already closed the row)", tick, outcomesOf(decisions))
	}
}

// requireFreshCreates asserts the number of open fresh slot-1 rows.
func (e *asleepSlotEnv) requireFreshCreates(tick string, want int) {
	e.t.Helper()
	if fresh := e.freshCreates(); len(fresh) != want {
		rows, _ := e.store.List(beads.ListQuery{Type: sessionBeadType, IncludeClosed: true})
		var desc []string
		for _, b := range rows {
			desc = append(desc, fmt.Sprintf("%s status=%s state=%s slot=%s template=%s reason=%q", b.ID, b.Status, b.Metadata["state"], b.Metadata["pool_slot"], b.Metadata["template"], b.Metadata["close_reason"])+fmt.Sprintf(" name=%s agent=%s managed=%s origin=%s", b.Metadata["session_name"], b.Metadata["agent_name"], b.Metadata["pool_managed"], b.Metadata["session_origin"]))
		}
		e.t.Fatalf("%s: fresh creates = %d, want %d; session rows:\n%s\ndemand stderr:\n%s", tick, len(fresh), want, strings.Join(desc, "\n"), e.buildErr.String())
	}
}

// TestPoolAsleepSlotReclaimLegacyUndesiredCloseThenCreate covers AC-1: with
// the pool template not desired, tick 1 closes the freeable asleep row (the
// undesired pool sweep, sweepUndesiredPoolSessionBeads, closes it in
// bead_reconcile_tick before the reconciler's orphan close reaches it) and
// tick 2's demand pass creates a fresh slot-1 session for the routed work. An
// operator's suspend and rows the sweep never takes (a leased create, a
// manual row) keep the slot; a row holding work resumes.
func TestPoolAsleepSlotReclaimLegacyUndesiredCloseThenCreate(t *testing.T) {
	sleptAt := time.Now().UTC().Add(-30 * time.Minute).Format(time.RFC3339)
	freeable := []struct {
		name string
		meta map[string]string
	}{
		{"city-stop row", nil},
		{"idle-timeout row", map[string]string{"sleep_reason": string(sessionpkg.SleepReasonIdleTimeout)}},
		{"runtime-missing row", map[string]string{"sleep_reason": string(sessionpkg.SleepReasonRuntimeMissing)}},
		{"empty sleep_reason with slept_at", map[string]string{"sleep_reason": "", "slept_at": sleptAt}},
		{"marker-less slot-named row", map[string]string{poolManagedMetadataKey: "", "pool_slot": "", "session_origin": ""}},
	}
	for _, f := range freeable {
		t.Run(f.name+" closes then fresh create", func(t *testing.T) {
			e := newAsleepSlotEnv(t, f.meta)
			e.tick()
			e.requireFreedUndesired("tick 1")
			e.requireFreshCreates("tick 1", 0)
			e.tick()
			e.requireFreshCreates("tick 2", 1)
		})
	}

	future := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	holds := []struct {
		name string
		meta map[string]string
	}{
		{"operator suspend", map[string]string{"sleep_reason": string(sessionpkg.SleepReasonUserHold), "sleep_intent": string(sessionpkg.SleepReasonUserHold)}},
		{"operator suspend until a future held_until", map[string]string{"sleep_reason": string(sessionpkg.SleepReasonUserHold), "sleep_intent": string(sessionpkg.SleepReasonUserHold), "held_until": future}},
		{"leased pending create claim", map[string]string{"pending_create_claim": "true", "pending_create_started_at": time.Now().UTC().Format(time.RFC3339)}},
		{"manual row", map[string]string{"session_origin": "manual"}},
	}
	for _, h := range holds {
		t.Run("hold keeps slot: "+h.name, func(t *testing.T) {
			e := newAsleepSlotEnv(t, h.meta)
			for _, tick := range []string{"tick 1", "tick 2"} {
				e.tick()
				if got := e.rowBead(); got.Status == "closed" {
					t.Fatalf("%s: held slot-1 row closed (close_reason=%q), want it kept", tick, got.Metadata["close_reason"])
				}
				e.requireFreshCreates(tick, 0)
			}
		})
	}

	// The free-slot allowlist keeps a wait hold and a named row on the
	// desired route, but this route has no desired session for the
	// template. Here the undesired pool sweep closes the wait-hold row, and
	// the orphan close takes the named row because no configured named
	// session claims its identity. Both then free the slot for a fresh
	// create. These cases characterize that route; they are not holds here.
	undesiredCloses := []struct {
		name   string
		meta   map[string]string
		reason string
	}{
		{"wait hold", map[string]string{"sleep_reason": string(sessionpkg.SleepReasonWaitHold)}, "gc_swept"},
		{"named row with no configured named session", map[string]string{namedSessionMetadataKey: boolMetadata(true), namedSessionIdentityMetadata: asleepSlotTemplate}, "orphaned"},
	}
	for _, u := range undesiredCloses {
		t.Run("undesired route closes: "+u.name, func(t *testing.T) {
			e := newAsleepSlotEnv(t, u.meta)
			e.tick()
			got := e.rowBead()
			if got.Status != "closed" {
				t.Fatalf("tick 1: slot-1 row status = %q, want closed on the undesired route", got.Status)
			}
			if reason, want := got.Metadata["close_reason"], sessionpkg.CanonicalCloseReason(u.reason); reason != want {
				t.Fatalf("tick 1: slot-1 close_reason = %q, want %q", reason, want)
			}
			e.requireFreshCreates("tick 1", 0)
			e.tick()
			e.requireFreshCreates("tick 2", 1)
		})
	}

	t.Run("row holding assigned work resumes", func(t *testing.T) {
		e := newAsleepSlotEnv(t, nil)
		if err := e.store.Update(e.work.ID, beads.UpdateOpts{
			Status:   strPtr("in_progress"),
			Assignee: strPtr(e.row.Metadata["session_name"]),
		}); err != nil {
			t.Fatalf("assigning work to the row: %v", err)
		}
		// The work's work_dir lets the tick's assigned-work snapshot resolve
		// the resumed start's directory. Without one, the start falls back to
		// resolveTaskWorkDir, which lists the work through the sessions store:
		// a cross-class read the split-strict ratchet flags.
		if err := e.store.SetMetadataBatch(e.work.ID, map[string]string{"work_dir": t.TempDir()}); err != nil {
			t.Fatalf("stamping the work's work_dir: %v", err)
		}
		e.tick()
		got := e.rowBead()
		if got.Status == "closed" {
			t.Fatalf("row holding work closed (close_reason=%q), want resumed", got.Metadata["close_reason"])
		}
		if !e.fake.IsRunning(got.Metadata["session_name"]) {
			t.Fatalf("row holding work not resumed: runtime %q not running, state=%q", got.Metadata["session_name"], got.Metadata["state"])
		}
		e.requireFreshCreates("tick 1", 0)
	})
}

// TestPoolAsleepSlotReclaimLegacyPoolReapThenCreate covers AC-2: with the
// pool template desired (slot 2 runs with assigned work), the legacy pool
// reap frees the asleep slot 1 on tick 1 and tick 2 creates a fresh slot-1
// session.
func TestPoolAsleepSlotReclaimLegacyPoolReapThenCreate(t *testing.T) {
	e := newAsleepSlotEnv(t, nil, withMaxActive(2))
	slotTwo := createCanonicalPoolSession(t, e.store, &e.cfg.Agents[0], time.Now().UTC().Add(-time.Hour), 2)
	slotTwoName := slotTwo.Metadata["session_name"]
	e.seeded[slotTwo.ID] = true
	if err := e.store.SetMetadataBatch(slotTwo.ID, map[string]string{
		"state":                     "active",
		"pending_create_claim":      "",
		"pending_create_started_at": "",
	}); err != nil {
		t.Fatalf("activating slot 2: %v", err)
	}
	if err := e.fake.Start(context.Background(), slotTwoName, runtime.Config{Command: "true"}); err != nil {
		t.Fatalf("starting slot 2 runtime: %v", err)
	}
	t.Cleanup(func() { _ = e.fake.Stop(slotTwoName) })
	if _, err := e.store.Create(beads.Bead{
		Title:    "slot 2 work",
		Type:     "task",
		Status:   "in_progress",
		Assignee: slotTwoName,
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: asleepSlotTemplate},
	}); err != nil {
		t.Fatalf("creating slot 2 work: %v", err)
	}

	e.tick()
	got := e.rowBead()
	if got.Status != "closed" {
		t.Fatalf("tick 1: slot-1 row status = %q, want closed", got.Status)
	}
	if reason, want := got.Metadata["close_reason"], sessionpkg.CanonicalCloseReason(string(sessionpkg.SleepReasonCityStop)); reason != want {
		t.Fatalf("tick 1: slot-1 close_reason = %q, want the pool reap's %q", reason, want)
	}
	if decisions := e.closeOrphanDecisions(); len(decisions) != 0 {
		t.Fatalf("tick 1: close-orphan decisions = %v, want none (the pool reap closes a desired template's slot)", outcomesOf(decisions))
	}
	e.requireFreshCreates("tick 1", 0)

	e.tick()
	e.requireFreshCreates("tick 2", 1)
}

// TestPoolAsleepSlotReclaimLegacyLivenessErrorKeepsSlot covers AC-4: when the
// liveness read for the asleep row fails with ErrRuntimeUnavailable, the
// orphan close fails closed every tick and says so in the trace.
func TestPoolAsleepSlotReclaimLegacyLivenessErrorKeepsSlot(t *testing.T) {
	e := newAsleepSlotEnv(t, nil, withRuntime(func(f *runtime.Fake) runtime.Provider {
		return &startUnavailableLivenessProvider{Fake: f}
	}))
	for _, tick := range []string{"tick 1", "tick 2", "tick 3"} {
		e.tick()
		if got := e.rowBead(); got.Status == "closed" {
			t.Fatalf("%s: slot-1 row closed despite a liveness error", tick)
		}
		e.requireFreshCreates(tick, 0)
		decisions := e.closeOrphanDecisions()
		if len(decisions) != 1 || decisions[0].OutcomeCode != TraceOutcomeSkippedLivenessError {
			t.Fatalf("%s: close-orphan decisions = %v, want one %q", tick, outcomesOf(decisions), TraceOutcomeSkippedLivenessError)
		}
		if msg, _ := decisions[0].Fields["liveness_error"].(string); !strings.Contains(msg, runtime.ErrRuntimeUnavailable.Error()) {
			t.Fatalf("%s: liveness_error = %q, want it to name %q", tick, msg, runtime.ErrRuntimeUnavailable)
		}
	}
}

// TestPoolAsleepSlotReclaimLegacyBootDefersClose covers AC-5: the boot
// reconcile defers every close, then the first steady tick closes the asleep
// row and the second creates a fresh slot-1 session.
func TestPoolAsleepSlotReclaimLegacyBootDefersClose(t *testing.T) {
	e := newAsleepSlotEnv(t, nil)
	e.startup()
	if got := e.rowBead(); got.Status == "closed" {
		t.Fatalf("boot: slot-1 row closed (close_reason=%q), want boot to close nothing", got.Metadata["close_reason"])
	}
	e.requireFreshCreates("boot", 0)
	for _, d := range e.closeOrphanDecisions() {
		if d.OutcomeCode == TraceOutcomeClosed {
			t.Fatalf("boot: recorded a close-orphan %q decision", d.OutcomeCode)
		}
	}

	e.tick()
	e.requireFreedUndesired("tick 1")
	e.requireFreshCreates("tick 1", 0)
	e.tick()
	e.requireFreshCreates("tick 2", 1)
}

// TestPoolAsleepSlotReclaimLegacyPartialCensusDefers covers AC-6: a partial
// session census blocks the fresh create and the orphan close for the tick;
// once the census is complete, close-then-create follows.
func TestPoolAsleepSlotReclaimLegacyPartialCensusDefers(t *testing.T) {
	e := newAsleepSlotEnv(t, nil)
	e.census.partial.Store(true)
	e.tick()
	if got := e.rowBead(); got.Status == "closed" {
		t.Fatal("partial tick: slot-1 row closed on a partial census")
	}
	e.requireFreshCreates("partial tick", 0)
	if !strings.Contains(e.buildErr.String(), "partial demand read, fresh create blocked") {
		t.Fatalf("partial tick: demand build stderr does not report the partial-read create block:\n%s", e.buildErr.String())
	}
	decisions := e.closeOrphanDecisions()
	if len(decisions) != 1 || decisions[0].OutcomeCode != TraceOutcomeSkipped {
		t.Fatalf("partial tick: close-orphan decisions = %v, want one %q", outcomesOf(decisions), TraceOutcomeSkipped)
	}
	if partial, _ := decisions[0].Fields["store_query_partial"].(bool); !partial {
		t.Fatalf("partial tick: store_query_partial = %v, want true", decisions[0].Fields["store_query_partial"])
	}

	e.census.partial.Store(false)
	e.tick()
	e.requireFreedUndesired("tick 1 after recovery")
	e.requireFreshCreates("tick 1 after recovery", 0)
	e.tick()
	e.requireFreshCreates("tick 2 after recovery", 1)
}

// TestPoolAsleepSlotReclaimV2CloseThenCreate covers AC-3: on the v2
// reconciler, pass 1 refuses the fresh create for want of a slot (traced
// gateNoSlot) while the asleep row holds it, and A21 proposes the row's
// close (close-orphan when no session of the template is desired,
// close-pool-slot when a sibling is). Pass 2, with the row closed, plans one
// fresh slot-1 create.
func TestPoolAsleepSlotReclaimV2CloseThenCreate(t *testing.T) {
	asleepRow := func(agentName string) beads.Bead {
		return poolRow("gc-1", asleepSlotTemplate, 1, "asleep", "agent_name", agentName,
			"sleep_reason", string(sessionpkg.SleepReasonCityStop), "slept_at", ago(30*time.Minute))
	}
	sibling := poolRow("gc-2", asleepSlotTemplate, 2, "active")
	cases := []struct {
		name      string
		maxActive int
		siblings  []beads.Bead
		alive     []string
		assigned  []beads.Bead
		want      string
		// instance is the pool's slot-1 identity: a max_active_sessions=1
		// pool's one session takes the template's name.
		instance string
	}{
		{name: "no session of the template desired", maxActive: 1, want: decideCloseOrphan, instance: asleepSlotTemplate},
		{
			name: "a sibling desired", maxActive: 2, siblings: []beads.Bead{sibling},
			alive:    []string{sibling.Metadata["session_name"]},
			assigned: []beads.Bead{{ID: "w-2", Status: "in_progress", Assignee: sibling.Metadata["session_name"]}},
			want:     decideClosePoolSlot, instance: asleepSlotTemplate + "-1",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pass := func(rows ...beads.Bead) (allocInputs, allocDecision) {
				f := newAllocFixture(t, &config.City{Agents: []config.Agent{allocPoolAgent(asleepSlotTemplate, c.maxActive)}}).
					sessions(rows...).demand(asleepSlotTemplate, "w-1")
				for _, name := range c.alive {
					f = f.alive(name, InventoryAttrs{AttachedKnown: true})
				}
				for _, w := range c.assigned {
					f.in.Demand.AssignedWork = append(f.in.Demand.AssignedWork, w)
					f.in.Demand.AssignedStoreRefs = append(f.in.Demand.AssignedStoreRefs, "")
				}
				in := f.inputs()
				return in, mustDecide(t, in)
			}

			in, d := pass(append([]beads.Bead{asleepRow(c.instance)}, c.siblings...)...)
			if len(d.Plans) != 0 {
				t.Fatalf("pass 1: plans %+v, want none while the asleep row holds the slot", d.Plans)
			}
			if !traceHas(d, gateNoSlot) {
				t.Fatalf("pass 1: traced no %s refusal of the fresh create; trace: %+v", gateNoSlot, d.Trace)
			}
			w := &World{Now: allocNow, Census: in.Census, Mislabelled: map[rowKey]bool{}}
			if it, _ := decideRow(w, &d, entryOf(t, d, "gc-1").Key); it.Kind != intentClose || it.Reason != c.want {
				t.Fatalf("pass 1: A21 on the asleep row = (%q, %q), want (%q, %q)", it.Kind, it.Reason, intentClose, c.want)
			}

			_, d = pass(c.siblings...)
			if len(d.Plans) != 1 || d.Plans[0].Template != asleepSlotTemplate || d.Plans[0].Plan.qualifiedInstance != c.instance {
				t.Fatalf("pass 2: plans %+v, want one fresh %q create", d.Plans, c.instance)
			}
		})
	}
}
