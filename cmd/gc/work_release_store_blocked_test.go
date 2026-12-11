package main

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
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
// blocked. The cached leg is a controller's once its full prime landed: the
// blocked read answers from the cache and lists no bd live; an uncached bd
// leg (a one-shot command's) is listed live, per identity, with no status.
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
			// A bd that predates the ready projection: the full prime keeps
			// every row and leaves only readiness to live reads.
			ledger.version = "1.0.0"
			var store beads.Store = beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd")
			if tc.cache {
				cache := beads.NewCachingStoreForTest(store, nil)
				if err := cache.Prime(context.Background()); err != nil {
					t.Fatalf("prime: %v", err)
				}
				store = cache
			}
			scope, seat := blockedScope()
			legs := testWorkLegs("", servingCity("worker"), store, nil)
			primed := len(ledger.listed())

			out, err := ReleaseClaims(seatWorkFor(legs, scope), scope, seat, releaseCloseCascade, ReleaseOpts{Late: true})
			if err != nil {
				t.Fatalf("ReleaseClaims: %v", err)
			}
			if len(out.Released) != 1 || out.Released[0].bead.ID != ledger.row().ID {
				t.Fatalf("released %v (kept %v, failed %v, why %v), want the blocked claim", out.Released, out.Kept, out.Failed, out.Why)
			}
			assertBlockedReleaseWrite(t, ledger, &later)
			statusFree := slices.DeleteFunc(ledger.listed()[primed:], listsStatus)
			if tc.cache && len(statusFree) != 0 {
				t.Fatalf("bd lists %v: the cached leg's blocked read listed bd live", statusFree)
			}
			if !tc.cache && (len(statusFree) != 1 || !slices.Contains(statusFree[0], "--assignee="+blockedHolder)) {
				t.Fatalf("bd lists with no status %v, want one live list of the holder", statusFree)
			}
		})
	}
}

// AC-1: every enabled policy releases a verbatim-blocked claim of a dead
// holder, keeping it blocked; the disabled ones leave it assigned, unread.
// The killed seat and the stranded repair are disabled: inside a tick they
// release from the tick's read alone, and the close a seat ends in runs the
// cascade, which gives the claim back.
func TestReleaseClaimsStoreBlockedPolicies(t *testing.T) {
	for why, enabled := range map[releaseWhy]bool{
		releaseCloseCascade:   true,
		releaseRetired:        true,
		releaseOrphan:         true,
		releaseKilledSeat:     false,
		releaseStrandedRepair: false,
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
		if !enabled && (len(out.Released)+len(out.Kept)+len(out.Failed) != 0 || got.Assignee != blockedHolder) {
			t.Errorf("policy %d: outcome %+v, assignee %q; want the blocked claim left unread with its holder", why, out, got.Assignee)
		}
	}
}

// AC-2: the dead-assignee sweep releases a claim bd records blocked, which the
// census reads folded to open: its live verification reads the owning store's
// raw status, its write is guarded on it, and a repeated sweep over the same
// stale census row writes nothing more. Its stderr line and its
// bead.dead_assignee_reopened event say the claim stays blocked, never that
// it was reopened for the pool.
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
		released := sweepOrphanedPoolRow(store, wb)
		if len(released) != 1 {
			t.Fatalf("released = %v, want the blocked claim of the dead holder; bd updates %v", released, ledger.updates)
		}
		assertBlockedReleaseWrite(t, ledger, nil)
		assertBlockedOrphanReleaseSaysSo(t, wb, released[0])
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
		released := sweepOrphanedPoolRow(store, wb)
		if len(released) != 1 {
			t.Fatalf("released = %v, want the verbatim-blocked claim", released)
		}
		assertBlockedOrphanReleaseSaysSo(t, wb, released[0])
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

// assertBlockedOrphanReleaseSaysSo checks the operator signals of r, the
// orphan release of the store-blocked census row wb: the stderr line and the
// bead.dead_assignee_reopened message say only its dead assignee was cleared
// and that it stays blocked.
func assertBlockedOrphanReleaseSaysSo(t *testing.T, wb beads.Bead, r releasedPoolAssignment) {
	t.Helper()
	if !r.Blocked {
		t.Fatalf("released %+v, want it marked blocked", r)
	}
	if line, want := releasedOrphanedPoolWorkLine(r), "released orphaned pool work: "+wb.ID+" (assignee cleared; it stays blocked until its hold is lifted)"; line != want {
		t.Errorf("stderr line = %q, want %q", line, want)
	}
	rec := events.NewFake()
	emitDeadAssigneeReopenedEvents(rec, []beads.Bead{wb}, []releasedPoolAssignment{r}, time.Now())
	want := "released blocked work " + wb.ID + " assigned to dead session " + blockedHolder +
		" (route worker); assignee cleared, and it stays blocked until its hold is lifted"
	if len(rec.Events) != 1 || rec.Events[0].Type != events.BeadDeadAssigneeReopened || rec.Events[0].Message != want {
		t.Fatalf("events = %+v, want one %s saying %q", rec.Events, events.BeadDeadAssigneeReopened, want)
	}
}

// listRecordingStore records every List query it serves. A SeatWork lists
// its legs concurrently, so the record is guarded; the lists themselves still
// run at once.
type listRecordingStore struct {
	*beads.MemStore
	mu      sync.Mutex
	queries []beads.ListQuery
}

func (s *listRecordingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.mu.Lock()
	s.queries = append(s.queries, q)
	s.mu.Unlock()
	return s.MemStore.List(q)
}

// recorded is a copy of the queries served so far.
func (s *listRecordingStore) recorded() []beads.ListQuery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.queries)
}

// statusFreeLists counts the assignee lists with no status filter: the
// blocked read's shape.
func (s *listRecordingStore) statusFreeLists() int {
	n := 0
	for _, q := range s.recorded() {
		if q.Assignee != "" && q.Status == "" {
			n++
		}
	}
	return n
}

// AC-3: drain-ack keeps a blocked continuation claim and issues no blocked
// read.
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
		t.Fatalf("drain-ack issued %d blocked-read list(s): %+v", n, store.recorded())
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

// AC-4: a blocked claim takes each enabled path's existing keeps: the
// unserved-route keep and the orphan release's detached hold. The killed
// seat's started-work keep and the stranded repair's detached hold never
// meet one: those paths leave a blocked claim to the cascade of the close
// they end in, so it neither keeps the killed seat's open claims nor holds
// the repair's close.
func TestStoreBlockedReleaseKeepsProtectedClaims(t *testing.T) {
	scope, seat := blockedScope()
	t.Run("killed seat gives back its open claim and leaves the blocked one", func(t *testing.T) {
		store := fencedMemStore(t)
		blocked := createWork(t, store, "blocked", blockedHolder, routedToWorker())
		open := createWork(t, store, "open", blockedHolder, routedToWorker())
		out, err := ReleaseClaims(seatWorkFor(testWorkLegs("", servingCity("worker"), store, nil), scope), scope, seat, releaseKilledSeat, ReleaseOpts{})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Released) != 1 || out.Released[0].bead.ID != open.ID || out.Why[blocked.ID] != "" {
			t.Fatalf("released %v why %v, want the open claim released and the blocked one unread", out.Released, out.Why)
		}
		assertWork(t, store, open.ID, "open", "")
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
	t.Run("orphan release holds a detached claim", func(t *testing.T) {
		resetDetachedProbeHoldLogForTest()
		t.Cleanup(resetDetachedProbeHoldLogForTest)
		store := fencedMemStore(t)
		meta := routedToWorker()
		meta[detachedProbeMetadataKey] = "tmux:" + filepath.Join(t.TempDir(), "gone") + ":soak-loop"
		blocked := createWork(t, store, "blocked", blockedHolder, meta)
		out, err := ReleaseClaims(seatWorkFor(testWorkLegs("", servingCity("worker"), store, nil), scope), scope, seat, releaseOrphan, ReleaseOpts{})
		if err != nil {
			t.Fatal(err)
		}
		if out.HeldDetached() != 1 || len(out.Released) != 0 {
			t.Fatalf("held %d released %d (why %v), want the detached blocked claim held", out.HeldDetached(), len(out.Released), out.Why)
		}
		assertWork(t, store, blocked.ID, "blocked", blockedHolder)
	})
	t.Run("stranded repair leaves a detached blocked claim to its close", func(t *testing.T) {
		store := fencedMemStore(t)
		meta := routedToWorker()
		meta[detachedProbeMetadataKey] = "tmux:" + filepath.Join(t.TempDir(), "gone") + ":soak-loop"
		blocked := createWork(t, store, "blocked", blockedHolder, meta)
		out, err := ReleaseClaims(seatWorkFor(testWorkLegs("", servingCity("worker"), store, nil), scope), scope, seat, releaseStrandedRepair, ReleaseOpts{})
		if err != nil {
			t.Fatal(err)
		}
		if out.HeldDetached() != 0 || len(out.Released)+len(out.Kept)+len(out.Failed) != 0 {
			t.Fatalf("outcome %+v, want the blocked claim unread: nothing to hold the repair's close", out)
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

// bdGuardSeat creates a live-looking session bead in sessions, the seat a
// ledger's row is assigned to.
func bdGuardSeat(t *testing.T, sessions beads.Store) beads.Bead {
	t.Helper()
	seat, err := sessions.Create(beads.Bead{
		Title:    "worker",
		Type:     sessionBeadType,
		Labels:   []string{sessionBeadLabel},
		Metadata: map[string]string{"session_name": "worker-1", "template": "worker", "state": "active"},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}
	return seat
}

// A bd-backed leg with a cache answers the cascade's blocked read from that
// cache alone (mc-3ixn3.16). When the cache cannot answer not-closed (never
// primed, or primed in part: PrimeActive, as a controller's cache is until
// its full prime lands, lists bd's raw open and in_progress, which leave the
// blocked claim out), the read lists no bd live, and the release log names
// the leg it left unread rather than missing the claim in silence. The claim
// stays assigned for a later read.
func TestCloseCascadeReportsBlockedClaimsItCannotReadOnABdLeg(t *testing.T) {
	for _, tc := range []struct {
		name  string
		prime func(*beads.CachingStore) error
	}{
		{name: "never primed", prime: func(*beads.CachingStore) error { return nil }},
		{name: "primed in part", prime: (*beads.CachingStore).PrimeActive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions := beads.NewMemStore()
			seat := bdGuardSeat(t, sessions)
			ledger := newBdGuardLedger("blocked", seat.ID, nil)
			cache := beads.NewCachingStore(beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd"), nil)
			if err := tc.prime(cache); err != nil {
				t.Fatalf("prime: %v", err)
			}

			var stderr bytes.Buffer
			out := releaseWorkFromClosedSessionBeadExcept(sessions, testSeatWork("", servingCity("worker"), cache, nil), seat, nil, &stderr)

			if len(out.Released) != 0 || len(ledger.updates) != 0 {
				t.Fatalf("released %d, bd updates %v; want nothing released from a leg the read could not list", len(out.Released), ledger.updates)
			}
			if !strings.Contains(stderr.String(), "leg city work store: store-blocked claims not read in full") {
				t.Fatalf("stderr = %q, want the unread leg named", stderr.String())
			}
			if statusFree := slices.DeleteFunc(ledger.listed(), listsStatus); len(statusFree) != 0 {
				t.Fatalf("bd lists %v: the blocked read listed the bd leg live", statusFree)
			}
			if got := ledger.row(); got.Status != "blocked" || got.Assignee != seat.ID {
				t.Fatalf("row = status %q assignee %q, want it left blocked on %s", got.Status, got.Assignee, seat.ID)
			}
		})
	}
}

// A work store cache primed in part, over a store bd does not back, answers
// the blocked read with its open rows and says it read in part: those rows
// leave out a claim an event blocked since the prime. The cascade does not
// take them for every store-blocked claim: it names the leg in the release
// log, and the claim stays assigned for a later read.
func TestCloseCascadeNamesTheLegAPartialCacheReadsInPart(t *testing.T) {
	backing := beads.NewMemStore()
	cache := beads.NewCachingStoreForTest(backing, nil)
	seat := bdGuardSeat(t, backing)
	claim, err := backing.Create(beads.Bead{Title: "claim", Assignee: seat.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("prime active: %v", err)
	}
	// The holder blocks its claim in another process; the cache learns of it
	// from the event, not from a read.
	blocked := "blocked"
	if err := backing.Update(claim.ID, beads.UpdateOpts{Status: &blocked}); err != nil {
		t.Fatalf("block claim: %v", err)
	}
	row, err := backing.Get(claim.ID)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := beads.EncodeBeadEventPayload(row)
	if err != nil {
		t.Fatal(err)
	}
	cache.ApplyEvent("bead.updated", payload)
	if got, err := cache.Get(claim.ID); err != nil || got.Status != "blocked" {
		t.Fatalf("cache row status %q (%v), want the event-patched blocked claim", got.Status, err)
	}

	var stderr bytes.Buffer
	out := releaseWorkFromClosedSessionBeadExcept(cache, testSeatWork("", servingCity("worker"), cache, nil), seat, nil, &stderr)

	if len(out.Released) != 0 {
		t.Fatalf("released %v, want nothing: the read cannot see the claim", out.Released)
	}
	if !strings.Contains(stderr.String(), "leg city work store: store-blocked claims not read in full") {
		t.Fatalf("stderr = %q, want the leg read in part named", stderr.String())
	}
	assertWork(t, backing, claim.ID, "blocked", seat.ID)
}

// A controller's work store cache, fully primed, answers the cascade's
// blocked read from memory: a corpse close gives the seat's store-blocked
// claim back, still blocked, and lists the work store's backing per identity
// not once (mc-3ixn3.16).
func TestCloseCascadeGivesBackABlockedClaimFromAFullCache(t *testing.T) {
	cityPath := t.TempDir()
	cfg := &config.City{Workspace: config.Workspace{Name: "kill-town"}, Agents: []config.Agent{persistentWorker()}}
	sessions := beads.NewMemStore()
	backing := &killRaceStore{Store: fencedMemStore(t)}
	seat := sessionInfosFromBeads([]beads.Bead{createCanonicalPoolSession(t, sessions, &cfg.Agents[0], seatWorkNow.Add(-time.Hour), 1)})[0]
	claim := createWork(t, backing.Store, "blocked", seat.ID, nil)
	cache := beads.NewCachingStore(backing, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("prime: %v", err)
	}
	registerWorkShapeWith(t, cityPath, "split", sessions, cache)
	var mu sync.Mutex
	var perIdentity []beads.ListQuery
	backing.afterList = func(q beads.ListQuery, _ []beads.Bead) {
		if q.Assignee != "" || len(q.Assignees) > 0 {
			mu.Lock()
			perIdentity = append(perIdentity, q)
			mu.Unlock()
		}
	}

	if !closeBead(sessions, testSeatWork(cityPath, cfg, sessions, nil), seat, "dead-runtime", seatWorkNow, io.Discard) {
		t.Fatal("corpse close refused")
	}
	assertWork(t, backing.Store, claim.ID, "blocked", "")
	mu.Lock()
	defer mu.Unlock()
	if len(perIdentity) != 0 {
		t.Fatalf("the close listed the work store's backing per identity %d times (first %+v); want the cache only", len(perIdentity), perIdentity[0])
	}
}

// The stranded repair's half of #7685: a stranded seat that also holds a
// store-blocked claim loses that claim with the seat, and the claim keeps its
// hold. The repair's own release does not read blocked claims (inside a tick
// it releases from the tick's index alone), so it leaves the claim assigned
// and counts nothing failed or held, even over a bd leg its cache cannot
// answer: a failure there would hold the seat open on every tick. The repair
// then closes the seat, and the close's cascade gives the claim back.
func TestStrandedRepairLeavesABlockedClaimToItsCascade(t *testing.T) {
	now := time.Date(2026, 5, 23, 12, 0, 0, 0, time.UTC)
	seatWithBlockedClaim := func(t *testing.T) (*beads.MemStore, beads.Bead, beads.Bead, beads.Bead) {
		t.Helper()
		store := fencedMemStore(t)
		seat, err := store.Create(beads.Bead{
			Title: "worker session", Type: sessionBeadType, Status: "open",
			Metadata: map[string]string{"session_name": "worker-mc-dead", "pool_managed": "true"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return store, seat, createWork(t, store, "in_progress", seat.ID, routedToWorker()), createWork(t, store, "blocked", seat.ID, routedToWorker())
	}

	t.Run("the repair's release leaves it", func(t *testing.T) {
		store, seat, started, blocked := seatWithBlockedClaim(t)
		var stderr bytes.Buffer
		res := unclaimWorkAssignedToRetiredSessionInfo(testSeatWork("", servingCity("worker"), store, nil), store, seedSessionInfo(seat), &stderr)
		if res.Failed != 0 || res.Held != 0 || res.Released != 1 {
			t.Fatalf("unclaim = %+v, want the started claim released and nothing failed or held (stderr: %s)", res, stderr.String())
		}
		assertWork(t, store, started.ID, "open", "")
		assertWork(t, store, blocked.ID, "blocked", seat.ID)
	})
	t.Run("over a bd leg its cache cannot answer", func(t *testing.T) {
		sessions := beads.NewMemStore()
		seat := bdGuardSeat(t, sessions)
		ledger := newBdGuardLedger("blocked", seat.ID, nil)
		cold := beads.NewCachingStore(beads.NewBdStoreWithPrefix(t.TempDir(), ledger.run, "bd"), nil)
		var stderr bytes.Buffer
		res := unclaimWorkAssignedToRetiredSessionInfo(testSeatWork("", servingCity("worker"), cold, nil), sessions, seedSessionInfo(seat), &stderr)
		if res.Failed != 0 || res.Held != 0 {
			t.Fatalf("unclaim = %+v, want nothing failed or held (stderr: %s)", res, stderr.String())
		}
		if got := ledger.row(); got.Status != "blocked" || got.Assignee != seat.ID || len(ledger.updates) != 0 {
			t.Fatalf("row = status %q assignee %q, bd updates %v; want the blocked claim left to the cascade", got.Status, got.Assignee, ledger.updates)
		}
	})
	t.Run("the close's cascade gives it back", func(t *testing.T) {
		store, seat, started, blocked := seatWithBlockedClaim(t)
		seat.Metadata[strandedEventEmittedKey] = now.Add(-strandedRepairConfirmGrace - time.Minute).Format(time.RFC3339)
		var stderr bytes.Buffer
		if !repairStrandedPoolWorkerBead(testSeatWork("", servingCity("worker"), store, nil), store, seedSessionInfo(seat), &clock.Fake{Time: now}, &stderr) {
			t.Fatalf("repair = false, want the seat closed (stderr: %s)", stderr.String())
		}
		assertWork(t, store, started.ID, "open", "")
		assertWork(t, store, blocked.ID, "blocked", "")
		if row, _ := store.Get(seat.ID); row.Status != "closed" {
			t.Fatalf("session status = %q, want closed", row.Status)
		}
	})
}

// The v2 orphan close's release gives back an orphaned seat's store-blocked
// claim with its blocked read, and words its bead.dead_assignee_reopened as
// the dead-assignee sweep does: the claim was not reopened, only cleared of
// its dead assignee.
func TestCloseReleaseWordsABlockedOrphanReleaseAsKeptBlocked(t *testing.T) {
	store := fencedMemStore(t)
	claim := createWork(t, store, "blocked", blockedHolder, routedToWorker())
	scope, seat := blockedScope()
	c := &closeReleases{legs: testWorkLegs("", servingCity("worker"), store, nil), now: time.Date(2026, 12, 9, 2, 0, 0, 0, time.UTC), stderr: io.Discard}

	done, err := c.release(closeRelease{why: releaseOrphan, scope: scope, seat: seat})
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	want := "released blocked work " + claim.ID + " assigned to dead session " + blockedHolder +
		" (route worker); assignee cleared, and it stays blocked until its hold is lifted"
	if len(done.events) != 1 || done.events[0].Type != events.BeadDeadAssigneeReopened || done.events[0].Message != want {
		t.Fatalf("events = %+v, want one %s saying %q", done.events, events.BeadDeadAssigneeReopened, want)
	}
	assertWork(t, store, claim.ID, "blocked", "")
}

// A killed seat (B1) holding a store-blocked claim beside an open routed one
// loses both in one tick over a controller's fully primed work store cache:
// B1 gives back the open claim from the tick's read and leaves the blocked
// one, and the seat's close then gives that back from the cache, still
// blocked. No read lists the work store's backing per identity.
func TestKilledSeatCloseGivesBackItsBlockedClaim(t *testing.T) {
	e := newKilledSeatEnv(t, persistentWorker())
	work := &killRaceStore{Store: fencedMemStore(t)}
	routed := createWork(t, work.Store, "open", e.seat.ID, routedClaim())
	blocked := createWork(t, work.Store, "blocked", e.seat.ID, routedClaim())
	cache := beads.NewCachingStore(work, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("prime: %v", err)
	}
	registerWorkShapeWith(t, e.city, "split", e.store, cache)

	var mu sync.Mutex
	var perIdentity []beads.ListQuery
	tickAtCityWatching(t, e, claims(routed), func(reconcile func()) {
		work.afterList = func(q beads.ListQuery, _ []beads.Bead) {
			if q.Assignee != "" || len(q.Assignees) > 0 {
				mu.Lock()
				perIdentity = append(perIdentity, q)
				mu.Unlock()
			}
		}
		defer func() { work.afterList = nil }()
		reconcile()
	})

	assertWork(t, work.Store, routed.ID, "open", "")
	assertWork(t, work.Store, blocked.ID, "blocked", "")
	assertClosedAsKilled(t, e.reload(t, e.seat.ID))
	mu.Lock()
	defer mu.Unlock()
	if len(perIdentity) != 0 {
		t.Fatalf("the tick listed the work store's backing per identity %d times (first %+v); want the index and the cache only", len(perIdentity), perIdentity[0])
	}
}
