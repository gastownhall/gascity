package main

import (
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// A store-blocked claim is one whose backing store records it blocked: bd
// folds that to "open" (SourceStatus "blocked"); an event-fed cache row or a
// MemStore carries "blocked" verbatim. Neither is listed by the release
// paths' status-filtered reads, so before ga-g7ou82 (#7685) every release
// path left it assigned to its dead holder for good.

// blockedHolder is the dead seat every bd-ledger case below releases.
const blockedHolder = "worker-dead"

// blockedLedger is a one-row bd ledger whose row bd records blocked, held by
// blockedHolder, routed to the served "worker" lane and carrying the
// scheduling state a release must leave alone.
func blockedLedger(deferUntil *time.Time) *bdGuardLedger {
	ledger := newBdGuardLedger("blocked", blockedHolder, map[string]string{
		"gc.hold_note": "waiting on review",
	})
	ledger.bead.DeferUntil = deferUntil
	return ledger
}

// blockedScope is blockedHolder's release scope and seat.
func blockedScope() (ReleaseScope, releaseSeat) {
	return ReleaseScope{ids: []string{blockedHolder}}, releaseSeat{id: blockedHolder}
}

// assertBlockedReleaseWrite checks the ledger took exactly one write, guarded
// on the raw blocked status and the old holder, that cleared the holder and
// its session ties without writing a status, and left the row blocked with
// its scheduling state.
func assertBlockedReleaseWrite(t *testing.T, ledger *bdGuardLedger, deferUntil *time.Time) {
	t.Helper()
	if len(ledger.updates) != 1 {
		t.Fatalf("bd updates = %v, want exactly one guarded write", ledger.updates)
	}
	update := ledger.updates[0]
	if got := testFlagValue(update, "--if-status"); got != "blocked" {
		t.Errorf("--if-status = %q, want the raw blocked status", got)
	}
	if got := testFlagValue(update, "--if-assignee"); got != blockedHolder {
		t.Errorf("--if-assignee = %q, want the old holder %q", got, blockedHolder)
	}
	if hasBdFlag(update, "--status") {
		t.Errorf("bd update %v writes a status; a blocked release must preserve it", update)
	}
	got := ledger.row()
	if got.Status != "blocked" || got.Assignee != "" {
		t.Fatalf("row = status %q assignee %q, want blocked and unassigned", got.Status, got.Assignee)
	}
	if got.Metadata["gc.hold_note"] != "waiting on review" || got.Metadata[beadmeta.RoutedToMetadataKey] != "worker" {
		t.Errorf("metadata = %v, want the hold note and route preserved", got.Metadata)
	}
	for key, want := range clearedSessionAffinityMetadata() {
		if got.Metadata[key] != want {
			t.Errorf("metadata[%q] = %q, want it cleared in the same write", key, got.Metadata[key])
		}
	}
	if deferUntil != nil && (got.DeferUntil == nil || !got.DeferUntil.Equal(*deferUntil)) {
		t.Errorf("defer_until = %v, want %v preserved", got.DeferUntil, *deferUntil)
	}
}

// AC-1: the close cascade, through bd and through the production cache over
// bd, releases a claim bd records blocked in one guarded write that keeps it
// blocked.
func TestReleaseClaimsStoreBlockedCachedBdCascade(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cache bool
	}{
		{name: "bd"},
		{name: "cached bd", cache: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			later := time.Now().UTC().Add(6 * time.Hour).Truncate(time.Second)
			ledger := blockedLedger(&later)
			var store beads.Store = beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd")
			if tc.cache {
				store = beads.NewCachingStoreForTest(store, nil)
			}
			scope, seat := blockedScope()
			legs := testWorkLegs("", servingCity("worker"), store, nil)

			out, err := ReleaseClaims(seatWorkFor(legs, scope), scope, seat, releaseCloseCascade, ReleaseOpts{Late: true})
			if err != nil {
				t.Fatalf("ReleaseClaims: %v", err)
			}
			if len(out.Released) != 1 || out.Released[0].bead.ID != ledger.row().ID {
				t.Fatalf("released %v (kept %v, failed %v, why %v), want the blocked claim", out.Released, out.Kept, out.Failed, out.Why)
			}
			assertBlockedReleaseWrite(t, ledger, &later)
		})
	}
}

// AC-1: every enabled policy releases a verbatim-blocked claim of a dead
// holder, keeping it blocked; the disabled ones leave it assigned.
func TestReleaseClaimsStoreBlockedPolicies(t *testing.T) {
	for why, enabled := range map[releaseWhy]bool{
		releaseKilledSeat:     true,
		releaseCloseCascade:   true,
		releaseStrandedRepair: true,
		releaseRetired:        true,
		releaseDrainAck:       false,
	} {
		store := fencedMemStore(t)
		claim := createWork(t, store, "blocked", blockedHolder, routedToWorker())
		scope, seat := blockedScope()
		out, err := ReleaseClaims(seatWorkFor(testWorkLegs("", servingCity("worker"), store, nil), scope), scope, seat, why, ReleaseOpts{})
		if err != nil {
			t.Fatalf("policy %d: ReleaseClaims: %v", why, err)
		}
		got, err := store.Get(claim.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "blocked" {
			t.Errorf("policy %d: status = %q, want blocked preserved", why, got.Status)
		}
		if enabled && (len(out.Released) != 1 || got.Assignee != "") {
			t.Errorf("policy %d: released %d, assignee %q; want the blocked claim released", why, len(out.Released), got.Assignee)
		}
		if !enabled && (len(out.Released) != 0 || got.Assignee != blockedHolder) {
			t.Errorf("policy %d: released %d, assignee %q; want the blocked claim kept", why, len(out.Released), got.Assignee)
		}
	}
}

// AC-2: the dead-assignee sweep releases a claim bd records blocked, which the
// census reads folded to open: its live verification reads the owning store's
// raw status, its write is guarded on it, and a repeated sweep over the same
// stale census row writes nothing more.
func TestOrphanSweepStoreBlockedUsesOwningLeg(t *testing.T) {
	t.Run("bd folded", func(t *testing.T) {
		ledger := blockedLedger(nil)
		store := beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd")
		wb, err := store.Get(ledger.row().ID)
		if err != nil {
			t.Fatal(err)
		}
		if wb.Status != "open" || wb.SourceStatus != "blocked" {
			t.Fatalf("census row status %q source %q, want bd's blocked folded to open", wb.Status, wb.SourceStatus)
		}
		if released := sweepOrphanedPoolRow(store, wb); len(released) != 1 {
			t.Fatalf("released = %v, want the blocked claim of the dead holder; bd updates %v", released, ledger.updates)
		}
		assertBlockedReleaseWrite(t, ledger, nil)
		if released := sweepOrphanedPoolRow(store, wb); len(released) != 0 {
			t.Fatalf("repeat sweep released %v, want nothing once ownership is cleared", released)
		}
		if len(ledger.updates) != 1 {
			t.Fatalf("bd updates = %v after the repeat sweep, want no further write", ledger.updates)
		}
	})
	t.Run("verbatim", func(t *testing.T) {
		store := fencedMemStore(t)
		wb := createWork(t, store, "blocked", blockedHolder, routedToWorker())
		if released := sweepOrphanedPoolRow(store, wb); len(released) != 1 {
			t.Fatalf("released = %v, want the verbatim-blocked claim", released)
		}
		got, err := store.Get(wb.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "blocked" || got.Assignee != "" {
			t.Fatalf("row = status %q assignee %q, want blocked and unassigned", got.Status, got.Assignee)
		}
		if released := sweepOrphanedPoolRow(store, wb); len(released) != 0 {
			t.Fatalf("repeat sweep released %v, want nothing once ownership is cleared", released)
		}
	})
}

// listRecordingStore records every List query it serves.
type listRecordingStore struct {
	*beads.MemStore
	queries []beads.ListQuery
}

func (s *listRecordingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.queries = append(s.queries, q)
	return s.MemStore.List(q)
}

// statusFreeLists counts the assignee lists with no status filter: the
// blocked discovery's shape.
func (s *listRecordingStore) statusFreeLists() int {
	n := 0
	for _, q := range s.queries {
		if q.Assignee != "" && q.Status == "" {
			n++
		}
	}
	return n
}

// AC-3: drain-ack keeps a blocked continuation claim and issues no blocked
// discovery list.
func TestDrainAckKeepsStoreBlockedContinuation(t *testing.T) {
	store := &listRecordingStore{MemStore: beads.NewMemStore()}
	blocked := createWork(t, store.MemStore, "blocked", "worker-1", routedToWorker())
	started := createWork(t, store.MemStore, "in_progress", "worker-1", routedToWorker())

	releaseUnexecutedClaimsOnDrainAck(testWorkLegs("", servingCity("worker"), store, nil), drainAckSessionBead(), drainAckReleaseBudget, io.Discard)

	if status, assignee := drainAckBeadStatus(t, store, blocked.ID); status != "blocked" || assignee != "worker-1" {
		t.Fatalf("blocked continuation became status=%q assignee=%q, want it kept", status, assignee)
	}
	if status, assignee := drainAckBeadStatus(t, store, started.ID); status != "open" || assignee != "" {
		t.Fatalf("unstarted in_progress claim status=%q assignee=%q, want it released", status, assignee)
	}
	if n := store.statusFreeLists(); n != 0 {
		t.Fatalf("drain-ack issued %d blocked-discovery list(s): %+v", n, store.queries)
	}
}

// AC-3: the work ladder and the stalled stop give back only the claim they
// release; a blocked claim among their hits, in either representation, stays
// with the seat.
func TestWorkLadderAndStalledStopKeepStoreBlockedContinuation(t *testing.T) {
	for _, tc := range []struct {
		name string
		why  releaseWhy
	}{
		{"work ladder", releaseLadder},
		{"stalled stop", releaseStalled},
	} {
		for _, folded := range []bool{false, true} {
			store := fencedMemStore(t)
			claim := createWork(t, store, "blocked", "worker-1", routedToWorker())
			hit := claim
			if folded {
				hit.Status, hit.SourceStatus = "open", "blocked"
			}
			out := releaseListed([]seatWorkHit{{store: store, bead: hit}}, tc.why, releaseSeat{id: "worker-1"}, servingCity("worker"), ReleaseOpts{})
			got, err := store.Get(claim.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Released) != 0 || got.Status != "blocked" || got.Assignee != "worker-1" {
				t.Errorf("%s (folded %v): released %d, status %q assignee %q; want the blocked claim kept", tc.name, folded, len(out.Released), got.Status, got.Assignee)
			}
		}
	}
}

// AC-4: a blocked claim takes each enabled path's existing keeps: the killed
// seat's started-work keep, the unserved-route keep, and the stranded
// repair's detached hold, which keeps the repair from closing past it.
func TestStoreBlockedReleaseKeepsProtectedClaims(t *testing.T) {
	scope, seat := blockedScope()
	t.Run("killed seat keeps everything beside started work", func(t *testing.T) {
		store := fencedMemStore(t)
		blocked := createWork(t, store, "blocked", blockedHolder, routedToWorker())
		createWork(t, store, "in_progress", blockedHolder, routedToWorker())
		out, err := ReleaseClaims(seatWorkFor(testWorkLegs("", servingCity("worker"), store, nil), scope), scope, seat, releaseKilledSeat, ReleaseOpts{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Why[blocked.ID] != keptStarted || len(out.Released) != 0 {
			t.Fatalf("why %v released %d, want the blocked claim kept with the started one", out.Why, len(out.Released))
		}
		assertWork(t, store, blocked.ID, "blocked", blockedHolder)
	})
	t.Run("unserved route", func(t *testing.T) {
		store := fencedMemStore(t)
		blocked := createWork(t, store, "blocked", blockedHolder, map[string]string{beadmeta.RoutedToMetadataKey: "nowhere/lane"})
		out, err := ReleaseClaims(seatWorkFor(testWorkLegs("", servingCity("worker"), store, nil), scope), scope, seat, releaseRetired, ReleaseOpts{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Why[blocked.ID] != keptUnservedRoute || len(out.Unserved()) != 1 {
			t.Fatalf("why %v unserved %v, want the blocked claim kept as unserved", out.Why, out.Unserved())
		}
		assertWork(t, store, blocked.ID, "blocked", blockedHolder)
	})
	t.Run("stranded repair holds a detached claim", func(t *testing.T) {
		resetDetachedProbeHoldLogForTest()
		t.Cleanup(resetDetachedProbeHoldLogForTest)
		store := fencedMemStore(t)
		meta := routedToWorker()
		meta[detachedProbeMetadataKey] = "tmux:" + filepath.Join(t.TempDir(), "gone") + ":soak-loop"
		blocked := createWork(t, store, "blocked", blockedHolder, meta)
		out, err := ReleaseClaims(seatWorkFor(testWorkLegs("", servingCity("worker"), store, nil), scope), scope, seat, releaseStrandedRepair, ReleaseOpts{})
		if err != nil {
			t.Fatal(err)
		}
		if out.HeldDetached() != 1 || len(out.Released) != 0 {
			t.Fatalf("held %d released %d (why %v), want the detached blocked claim held", out.HeldDetached(), len(out.Released), out.Why)
		}
		assertWork(t, store, blocked.ID, "blocked", blockedHolder)
	})
}

// AC-5: a blocked release that loses its fence, or meets a store without the
// guarded operation, overwrites nothing and is reported Kept or Failed, never
// Released.
func TestStoreBlockedReleaseFenceLossIsNotReleased(t *testing.T) {
	scope, seat := blockedScope()
	cfg := servingCity("worker")
	t.Run("bd guard lost to a claim", func(t *testing.T) {
		ledger := blockedLedger(nil)
		ledger.beforeUpdate = func(b *beads.Bead) { b.Assignee = "worker-live" }
		store := beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd")
		out, _ := ReleaseClaims(seatWorkFor(testWorkLegs("", cfg, store, nil), scope), scope, seat, releaseRetired, ReleaseOpts{})
		if len(out.Released) != 0 || out.Why[ledger.row().ID] != keptMoved {
			t.Fatalf("released %d why %v, want the claim kept as moved", len(out.Released), out.Why)
		}
		if got := ledger.row(); got.Status != "blocked" || got.Assignee != "worker-live" {
			t.Fatalf("row = status %q assignee %q, want the new claim untouched", got.Status, got.Assignee)
		}
	})
	t.Run("folded snapshot over a lost bd guard", func(t *testing.T) {
		ledger := blockedLedger(nil)
		ledger.beforeUpdate = func(b *beads.Bead) { b.Assignee = "worker-live" }
		store := beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd")
		hit, err := store.Get(ledger.row().ID)
		if err != nil {
			t.Fatal(err)
		}
		out := releaseListed([]seatWorkHit{{store: store, bead: hit}}, releaseCloseCascade, seat, cfg, ReleaseOpts{})
		if len(out.Released) != 0 {
			t.Fatalf("released %d (bd updates %v), want a lost fence never counted as released", len(out.Released), ledger.updates)
		}
		if got := ledger.row(); got.Assignee != "worker-live" {
			t.Fatalf("assignee = %q, want the new claim untouched", got.Assignee)
		}
	})
	t.Run("bd without guards", func(t *testing.T) {
		ledger := blockedLedger(nil)
		ledger.noGuards = true
		store := beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd")
		out, _ := ReleaseClaims(seatWorkFor(testWorkLegs("", cfg, store, nil), scope), scope, seat, releaseRetired, ReleaseOpts{})
		if len(out.Released) != 0 || len(out.Failed) != 1 {
			t.Fatalf("released %d failed %d, want the claim failed", len(out.Released), len(out.Failed))
		}
		if got := ledger.row(); got.Status != "blocked" || got.Assignee != blockedHolder {
			t.Fatalf("row = status %q assignee %q, want it left as it was", got.Status, got.Assignee)
		}
	})
	t.Run("revision moved since the snapshot", func(t *testing.T) {
		store := fencedMemStore(t)
		claim := createWork(t, store, "blocked", blockedHolder, routedToWorker())
		if err := store.SetMetadata(claim.ID, "gc.note", "written after the snapshot"); err != nil {
			t.Fatal(err)
		}
		out := releaseListed([]seatWorkHit{{store: store, bead: claim}}, releaseRetired, seat, cfg, ReleaseOpts{})
		if len(out.Released) != 0 || len(out.Failed) != 1 {
			t.Fatalf("released %d failed %d (why %v), want the stale snapshot failed", len(out.Released), len(out.Failed), out.Why)
		}
		assertWork(t, store, claim.ID, "blocked", blockedHolder)
	})
}

// AC-6: open and in_progress claims, and raw statuses other than blocked,
// keep their established release and reassignment writes.
func TestReleaseOrdinaryStatusCompatibility(t *testing.T) {
	scope, seat := blockedScope()
	cfg := servingCity("worker")
	t.Run("open claim", func(t *testing.T) {
		ledger := newBdGuardLedger("open", blockedHolder, nil)
		store := beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd")
		out, err := ReleaseClaims(seatWorkFor(testWorkLegs("", cfg, store, nil), scope), scope, seat, releaseRetired, ReleaseOpts{})
		if err != nil || len(out.Released) != 1 {
			t.Fatalf("released %d err %v, want the open claim released", len(out.Released), err)
		}
		if len(ledger.updates) != 1 || testFlagValue(ledger.updates[0], "--if-status") != "open" || hasBdFlag(ledger.updates[0], "--status") {
			t.Fatalf("bd updates = %v, want one write guarded on open with no status", ledger.updates)
		}
	})
	t.Run("in_progress claim reopens", func(t *testing.T) {
		store := fencedMemStore(t)
		claim := createWork(t, store, "in_progress", blockedHolder, routedToWorker())
		out, err := ReleaseClaims(seatWorkFor(testWorkLegs("", cfg, store, nil), scope), scope, seat, releaseRetired, ReleaseOpts{})
		if err != nil || len(out.Released) != 1 {
			t.Fatalf("released %d err %v, want the in_progress claim released", len(out.Released), err)
		}
		assertWork(t, store, claim.ID, "open", "")
	})
	t.Run("store-deferred claim stays", func(t *testing.T) {
		ledger := newBdGuardLedger("deferred", blockedHolder, nil)
		store := beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd")
		out, err := ReleaseClaims(seatWorkFor(testWorkLegs("", cfg, store, nil), scope), scope, seat, releaseRetired, ReleaseOpts{})
		if err != nil || len(out.Released)+len(out.Kept)+len(out.Failed) != 0 {
			t.Fatalf("outcome %+v err %v, want a deferred claim untouched", out, err)
		}
		if len(ledger.updates) != 0 {
			t.Fatalf("bd updates = %v, want none", ledger.updates)
		}
	})
	t.Run("reassignment fences on the snapshot status", func(t *testing.T) {
		ledger := newBdGuardLedger("open", blockedHolder, nil)
		store := beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd")
		if err := workAssignmentForStore(beads.WorkStore{Store: store}).ReassignWorkBead(ledger.row(), "worker-next"); err != nil {
			t.Fatal(err)
		}
		if len(ledger.updates) != 1 || testFlagValue(ledger.updates[0], "--if-status") != "open" || !strings.Contains(strings.Join(ledger.updates[0], " "), "worker-next") {
			t.Fatalf("bd updates = %v, want one reassign guarded on open", ledger.updates)
		}
	})
}

// A blocked release clears the holder and the session ties and preserves
// everything the claim waits on: its blocked status, dependency, deferral,
// labels, notes and routing metadata. A routeless claim takes the seat's
// fallback route under the ordinary path's rule, so the reopened hold stays
// reachable.
func TestReleaseBlockedWorkPreservesSchedulingState(t *testing.T) {
	c := newStrandCity(t, "blocked", nil)
	deferred := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	claim, err := c.store.Create(beads.Bead{
		Title: "parked on a dependency", Type: "task", Status: "open", Assignee: c.seat.ID,
		Description: "waiting on the rig gate", Labels: []string{"needs-review"}, DeferUntil: &deferred,
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey: "repo/other", "gc.custom": "keep",
			beadmeta.StrandedMetadataKey: "true", beadmeta.StrandedSessionMetadataKey: "gc-old", beadmeta.StrandedAssigneeMetadataKey: "gc-old",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	blocked := "blocked"
	if err := c.store.Update(claim.ID, beads.UpdateOpts{Status: &blocked}); err != nil {
		t.Fatal(err)
	}
	if err := c.store.DepAdd(claim.ID, c.claim["unserved route"].ID, "related"); err != nil {
		t.Fatal(err)
	}
	routeless := createWork(t, c.store, "blocked", c.seat.ID, nil)

	scope := releaseScopeOfBead(c.seat, c.cfg)
	if _, err := ReleaseClaims(c.sw(), scope, releaseSeatOfBead(c.seat), releaseRetired, ReleaseOpts{}); err != nil {
		t.Fatal(err)
	}
	got, err := c.store.Get(claim.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Assignee != "" || got.Status != "blocked" {
		t.Fatalf("blocked claim: status=%q assignee=%q; want the blocked hold kept and the holder cleared", got.Status, got.Assignee)
	}
	if got.Description != "waiting on the rig gate" || !slices.Equal(got.Labels, []string{"needs-review"}) {
		t.Fatalf("description=%q labels=%v; want the claim's own fields kept", got.Description, got.Labels)
	}
	if got.DeferUntil == nil || !got.DeferUntil.Equal(deferred) {
		t.Fatalf("defer_until=%v; want %v kept", got.DeferUntil, deferred)
	}
	if got.Metadata[beadmeta.RoutedToMetadataKey] != "repo/other" || got.Metadata["gc.custom"] != "keep" {
		t.Fatalf("metadata=%v; want the claim's routing and its own keys kept", got.Metadata)
	}
	for _, key := range []string{beadmeta.StrandedMetadataKey, beadmeta.StrandedSessionMetadataKey, beadmeta.StrandedAssigneeMetadataKey} {
		if got.Metadata[key] != "" {
			t.Fatalf("stranded stamp %q=%q on a released claim, want cleared", key, got.Metadata[key])
		}
	}
	deps, err := c.store.DepList(claim.ID, "down")
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 1 || deps[0].DependsOnID != c.claim["unserved route"].ID {
		t.Fatalf("deps=%v; want the dependency on %s kept", deps, c.claim["unserved route"].ID)
	}
	routed, err := c.store.Get(routeless.ID)
	if err != nil {
		t.Fatal(err)
	}
	if routed.Assignee != "" || routed.Status != "blocked" || routed.Metadata[beadmeta.RunTargetMetadataKey] != "repo/worker" {
		t.Fatalf("routeless claim: status=%q assignee=%q run_target=%q; want released blocked into the seat's route repo/worker",
			routed.Status, routed.Assignee, routed.Metadata[beadmeta.RunTargetMetadataKey])
	}
}
