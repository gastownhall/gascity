package main

import (
	"io"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// Regression coverage for the hold-label wake/drain loop observed on
// maintainer-city (2026-10-03/04): the on-demand named session `olivia` owned two
// OPEN beads labeled hold:external (auto-undeferred by bd, assignee and hold
// label retained). The controller counted them as assigned-work wake demand, so
// it woke olivia; olivia's `gc hook --claim` refused to serve them
// (isHeldHookCandidate) and drain-acked with reason=no_work; the controller
// stopped the session, emitted session.drain_acked_with_assigned_work, and woke
// it again on the next tick — ~470 times in 24h.
//
// The rule these tests pin: an OPEN assigned bead parked on a dispatch hold is
// not work for its assignee (gas-kg6), so it is not wake demand either. The hook
// and the controller answer with the same predicate (beadmeta.HasDispatchHold).
// In_progress held work stays hold-transparent (ga-5736js): it is a claimed
// ownership fact and keeps its owner visible to recovery.

func heldAssignedOpenWorkCity() *config.City {
	return &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "olivia",
			StartCommand:      "true",
			MaxActiveSessions: intPtr(1),
			WorkQuery:         "printf ''",
		}},
		NamedSessions: []config.NamedSession{{
			Template: "olivia",
			Mode:     "on_demand",
		}},
	}
}

// heldLabelVariants is every canonical hold value plus a case/space variant the
// hook's EqualFold filter also strips.
func heldLabelVariants() []string {
	return append(append([]string(nil), beadmeta.DispatchHoldLabels...), " Hold:External ")
}

func TestDrainAckOpenArm_BudgetHeldOpenWorkIsProvablyNonClaimable(t *testing.T) {
	store := beads.NewMemStoreFrom(0, []beads.Bead{{
		ID: "budget-work", Type: "task", Status: "open", Assignee: "worker",
		Metadata: map[string]string{beadmeta.BudgetDeferredUntilMetadataKey: budgetStampNow().Add(time.Hour).Format(time.RFC3339)},
	}}, nil)
	got, found, err := firstOpenClaimableAssignedWorkBeadForReachableStore(testSeatWork("", nil, store, nil), sessionpkg.Info{ID: "worker"}, budgetStampNow())
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatalf("drain-ack reported budget-held bead %s as claimable", got.ID)
	}
}

func TestDrainAckOpenArm_ExpiredBudgetStampOpenWorkStillFires(t *testing.T) {
	store := beads.NewMemStoreFrom(0, []beads.Bead{{
		ID: "budget-work", Type: "task", Status: "open", Assignee: "worker",
		Metadata: map[string]string{beadmeta.BudgetDeferredUntilMetadataKey: budgetStampNow().Add(-time.Hour).Format(time.RFC3339)},
	}}, nil)
	got, found, err := firstOpenClaimableAssignedWorkBeadForReachableStore(testSeatWork("", nil, store, nil), sessionpkg.Info{ID: "worker"}, budgetStampNow())
	if err != nil {
		t.Fatal(err)
	}
	if !found || got.ID != "budget-work" {
		t.Fatalf("drain-ack open arm=(%q, %v), want expired budget-work", got.ID, found)
	}
}

func TestBuildDesiredState_OnDemandNamedSession_HeldAssignedOpenWorkIsNotWakeDemand(t *testing.T) {
	for _, label := range heldLabelVariants() {
		t.Run(label, func(t *testing.T) {
			store := beads.NewMemStore()
			held, err := store.Create(beads.Bead{
				Title:    "parked on an external actor",
				Type:     "task",
				Status:   "open",
				Assignee: "olivia",
				Labels:   []string{label},
			})
			if err != nil {
				t.Fatal(err)
			}
			cfg := heldAssignedOpenWorkCity()

			ds := buildDesiredState("test-city", t.TempDir(), time.Now().UTC(), cfg, runtime.NewFake(), store, io.Discard)
			if ds.NamedSessionDemand["olivia"] {
				t.Fatalf("NamedSessionDemand[olivia] = true for an assigned open bead labeled %q; the hook never serves held work, so waking for it is an endless wake/drain loop", label)
			}
			for key, ready := range ds.ReadyAssigned {
				if key.ID == held.ID && ready {
					t.Fatalf("ReadyAssigned[%+v] = true for held bead %s; held open work must carry no wake-demand readiness", key, held.ID)
				}
			}
		})
	}
}

// The control: the identical bead without a hold label still wakes olivia, and a
// held bead next to it does not mask it.
func TestBuildDesiredState_OnDemandNamedSession_UnheldAssignedOpenWorkStillWakesBesideHeld(t *testing.T) {
	store := beads.NewMemStore()
	for _, b := range []beads.Bead{
		{Title: "held", Type: "task", Status: "open", Assignee: "olivia", Labels: []string{beadmeta.HoldExternalLabel}},
		{Title: "actionable", Type: "task", Status: "open", Assignee: "olivia"},
	} {
		if _, err := store.Create(b); err != nil {
			t.Fatal(err)
		}
	}
	ds := buildDesiredState("test-city", t.TempDir(), time.Now().UTC(), heldAssignedOpenWorkCity(), runtime.NewFake(), store, io.Discard)
	if !ds.NamedSessionDemand["olivia"] {
		t.Fatal("NamedSessionDemand[olivia] = false; unheld assigned open work must still wake the named session")
	}
}

// ga-5736js scope pin: an in_progress held bead is a claimed ownership fact, so
// it keeps its owner's demand. Only OPEN held work loses wake readiness.
func TestBuildDesiredState_OnDemandNamedSession_HeldInProgressWorkKeepsDemand(t *testing.T) {
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{
		Title:    "claimed then parked",
		Type:     "task",
		Status:   "open",
		Assignee: "olivia",
		Labels:   []string{beadmeta.HoldExternalLabel},
	})
	if err != nil {
		t.Fatal(err)
	}
	inProgress := "in_progress"
	if err := store.Update(b.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatal(err)
	}
	ds := buildDesiredState("test-city", t.TempDir(), time.Now().UTC(), heldAssignedOpenWorkCity(), runtime.NewFake(), store, io.Discard)
	if !ds.NamedSessionDemand["olivia"] {
		t.Fatal("NamedSessionDemand[olivia] = false for held in_progress work; in_progress ownership stays hold-transparent (ga-5736js)")
	}
}

// The reconciler's own keep-awake probe (idle-timeout and reconciler-owned
// drain-cancel gates) must agree with desired state: held open work alone does
// not keep the session awake.
func TestSessionHasAwakeAssignedWork_HeldOpenWorkIsNotAwakeDemand(t *testing.T) {
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title: "held", Type: "task", Status: "open", Assignee: "olivia",
		Labels: []string{beadmeta.HoldExternalLabel},
	}); err != nil {
		t.Fatal(err)
	}
	has, err := sessionHasAwakeAssignedWorkInStoreByIdentifiers(store, []string{"olivia"})
	if err != nil {
		t.Fatal(err)
	}
	if has {
		t.Fatal("sessionHasAwakeAssignedWorkInStoreByIdentifiers = true for held open work only")
	}

	if _, err := store.Create(beads.Bead{Title: "actionable", Type: "task", Status: "open", Assignee: "olivia"}); err != nil {
		t.Fatal(err)
	}
	has, err = sessionHasAwakeAssignedWorkInStoreByIdentifiers(store, []string{"olivia"})
	if err != nil {
		t.Fatal(err)
	}
	if !has {
		t.Fatal("sessionHasAwakeAssignedWorkInStoreByIdentifiers = false with an unheld ready bead beside the held one")
	}
}

// Drain-ack mirror: a session that drained past held open work drained
// correctly (its hook could not serve it), so the open arm of the drain-ack
// anomaly classifier must not report it as a stranded, claimable bead.
func TestDrainAckOpenArm_HeldOpenWorkIsProvablyNonClaimable(t *testing.T) {
	for _, label := range heldLabelVariants() {
		t.Run(label, func(t *testing.T) {
			store := beads.NewMemStore()
			if _, err := store.Create(beads.Bead{
				Title: "held", Type: "task", Status: "open", Assignee: "olivia",
				Labels: []string{label},
			}); err != nil {
				t.Fatal(err)
			}
			got, found, err := firstOpenClaimableAssignedWorkBeadForReachableStore(testSeatWork("", nil, store, nil), sessionpkg.Info{ID: "olivia"}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if found {
				t.Fatalf("drain-ack open arm reported held bead %s (labels %q) as claimable; draining past held work is correct pull", got.ID, got.Labels)
			}
		})
	}
}

func TestDrainAckOpenArm_UnheldOpenWorkBesideHeldStillFires(t *testing.T) {
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title: "held", Type: "task", Status: "open", Assignee: "olivia",
		Labels: []string{beadmeta.HoldMayorLabel},
	}); err != nil {
		t.Fatal(err)
	}
	unheld, err := store.Create(beads.Bead{Title: "actionable", Type: "task", Status: "open", Assignee: "olivia"})
	if err != nil {
		t.Fatal(err)
	}
	got, found, err := firstOpenClaimableAssignedWorkBeadForReachableStore(testSeatWork("", nil, store, nil), sessionpkg.Info{ID: "olivia"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !found || got.ID != unheld.ID {
		t.Fatalf("drain-ack open arm = (%q, %v), want the unheld strand %q", got.ID, found, unheld.ID)
	}
}

// The hook's serve filter and the controller's wake/claimability gates must
// answer with the same predicate, or they drift and the loop returns.
func TestHeldHookCandidateAgreesWithDispatchHoldPredicate(t *testing.T) {
	cases := [][]string{
		nil,
		{"mysql-cutover"},
		{"needs-mayor", "mpr-human-hold"},
		{beadmeta.HoldExternalLabel},
		{"x", beadmeta.HoldMayorLabel},
		{" Hold:External "},
	}
	for _, labels := range cases {
		raw := make([]any, len(labels))
		for i, l := range labels {
			raw[i] = l
		}
		item := map[string]any{"labels": raw}
		bead := beads.Bead{Status: "open", Assignee: "olivia", Labels: labels}
		hook := isHeldHookCandidate(item)
		if want := beadmeta.HasDispatchHold(labels); hook != want {
			t.Errorf("labels %q: isHeldHookCandidate = %v, beadmeta.HasDispatchHold = %v", labels, hook, want)
		}
		if wakes := !assignedOpenWorkHeld(bead); wakes == hook {
			t.Errorf("labels %q: hook serves=%v but controller wake gate counts=%v; they must agree", labels, !hook, wakes)
		}
	}
}

// budgetHeldNamedWork is an assigned work bead for the on-demand named session
// olivia, stamped gc.budget_deferred_until=stamp when stamp is non-empty.
func budgetHeldNamedWork(id, status, stamp string) beads.Bead {
	b := beads.Bead{ID: id, Title: id, Type: "task", Status: status, Assignee: "olivia", Metadata: map[string]string{}}
	if stamp != "" {
		b.Metadata[beadmeta.BudgetDeferredUntilMetadataKey] = stamp
	}
	return b
}

// A budget-held OPEN assignment is not named wake demand: the claim hook skips
// a row held by a strictly-future gc.budget_deferred_until
// (hookCandidateBudgetDeferred), so waking the on-demand named session for it
// would drain-ack no_work and re-wake every tick. The hold is judged at the
// pass clock (poolDecisionTime), the stamp stays in the assignment snapshot,
// and in_progress ownership keeps its demand.
func TestBuildDesiredState_OnDemandNamedSession_BudgetHeldAssignedWork(t *testing.T) {
	now := budgetStampNow()
	future := now.Add(time.Hour).Format(time.RFC3339)
	for _, tc := range []struct {
		name       string
		rows       []beads.Bead
		wantDemand bool
	}{
		{name: "future stamp is not demand", rows: []beads.Bead{budgetHeldNamedWork("held", "open", future)}},
		{name: "expired stamp is demand", rows: []beads.Bead{budgetHeldNamedWork("expired", "open", now.Add(-time.Hour).Format(time.RFC3339))}, wantDemand: true},
		{name: "exactly-now stamp is demand", rows: []beads.Bead{budgetHeldNamedWork("boundary", "open", now.Format(time.RFC3339))}, wantDemand: true},
		{name: "eligible sibling is demand", rows: []beads.Bead{budgetHeldNamedWork("held", "open", future), budgetHeldNamedWork("eligible", "open", "")}, wantDemand: true},
		{name: "in_progress keeps ownership demand", rows: []beads.Bead{budgetHeldNamedWork("claimed", "in_progress", future)}, wantDemand: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStoreFrom(0, tc.rows, nil)
			ds := buildDesiredStateWithSessionBeadsAt("test-city", t.TempDir(), now, now,
				heldAssignedOpenWorkCity(), runtime.NewFake(), store, nil, newSessionBeadSnapshot(nil), nil, io.Discard)
			if got := ds.NamedSessionDemand["olivia"]; got != tc.wantDemand {
				t.Fatalf("NamedSessionDemand[olivia]=%v, want %v", got, tc.wantDemand)
			}
			// The assignment snapshot is preserved: the hold only removes
			// wake demand, never the row orphan release and recovery read.
			snapshot := map[string]bool{}
			for _, b := range ds.AssignedWorkBeads {
				snapshot[b.ID] = true
			}
			for _, row := range tc.rows {
				if !snapshot[row.ID] {
					t.Fatalf("assignment snapshot %v lost %s", assignedWorkIDs(ds.AssignedWorkBeads), row.ID)
				}
			}
		})
	}
}

// The legacy pool filter judges a budget stamp at the pass clock, as the
// collector and parked-seat check do, not at the wall clock. The pass clock
// here lies years after the wall clock and the stamp between the two: at the
// pass clock the stamp has expired, so the assigned row is pool demand and
// wakes its worker; a wall-clock read would see a future hold and drop it.
func TestBuildDesiredState_PoolAssignedBudgetStampJudgedAtPassClock(t *testing.T) {
	now := budgetStampNow()
	for _, tc := range []struct {
		name  string
		stamp string
		want  int
	}{
		{name: "stamp after wall clock but before pass clock", stamp: now.Add(-time.Hour).Format(time.RFC3339), want: 1},
		{name: "stamp after pass clock", stamp: now.Add(time.Hour).Format(time.RFC3339)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !time.Now().Before(now.Add(-time.Hour)) {
				t.Skip("the wall clock has passed the fixed pass clock")
			}
			b := budgetDemandWork("assigned-budget-work", tc.stamp)
			b.Assignee = "worker"
			store := beads.NewMemStoreFrom(0, []beads.Bead{b}, nil)
			got := buildDesiredStateWithSessionBeadsAt("budget-city", t.TempDir(), now, now,
				budgetDemandConfig(), runtime.NewFake(), store, nil, newSessionBeadSnapshot(nil), nil, io.Discard)
			seats := 0
			for _, desired := range got.State {
				if desired.TemplateName == "worker" {
					seats++
				}
			}
			if seats != tc.want {
				t.Fatalf("worker seats=%d, want %d", seats, tc.want)
			}
		})
	}
}
