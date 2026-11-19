package main

import (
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
