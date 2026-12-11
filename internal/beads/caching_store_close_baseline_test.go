package beads

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// These tests pin the eviction baseline's edge cases
// (gastownhall/gascity#5370): the open row a rejected conditional write keeps
// as its close baseline survives every path that does not resolve it, is
// consumed exactly once by the path that does, and never announces a close
// twice or a close that never happened. Each follows the design's edge-case
// list; none is a separate acceptance criterion.

// rejectViaAssignmentGuard performs the teardown-release rejection: a guarded
// update on the cached open row, refused by the backing because the row
// changed behind the cache. It fails the test when the guard is not refused.
func rejectViaAssignmentGuard(t *testing.T, cs *CachingStore, id string) {
	t.Helper()
	updated, err := cs.UpdateIfAssignment(id, "open", "", UpdateOpts{Metadata: StringMap{"gc.note": "value"}})
	if err != nil {
		t.Fatalf("UpdateIfAssignment: %v", err)
	}
	if updated {
		t.Fatal("UpdateIfAssignment updated, want the guard refused")
	}
}

// evictedOpenCount reads the number of eviction baselines the cache holds.
func evictedOpenCount(cs *CachingStore) int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return len(cs.evictedOpen)
}

// A reconcile point read that fails once defers the announce and counts a
// deferral; the next pass announces exactly once.
func TestCloseBaselinePointReadFailureDefersToTheNextPass(t *testing.T) {
	t.Parallel()
	backing, cs, rec, clock, seed := newCloseMatrixClockCache(t, nil)
	if err := backing.Close(seed.ID); err != nil {
		t.Fatalf("backing Close: %v", err)
	}
	rejectViaAssignmentGuard(t, cs, seed.ID)
	clock.Advance(6 * time.Second)

	backing.getErr = errors.New("point read failed")
	cs.ReconcileNowForTest()
	if got := rec.count("bead.closed", seed.ID, "closed"); got != 0 {
		t.Fatalf("bead.closed after the failed point read = %d, want 0; events=%s", got, rec)
	}
	if got := cs.Stats().ReconcileCloseDeferrals; got != 1 {
		t.Fatalf("ReconcileCloseDeferrals = %d, want 1", got)
	}

	cs.ReconcileNowForTest()
	assertOneBeadClosed(t, rec, seed.ID)
	if got := evictedOpenCount(cs); got != 0 {
		t.Fatalf("eviction baselines after the announce = %d, want 0", got)
	}
}

// A row deleted behind the cache after the rejection is announced as closed
// exactly once by the pass that finds it gone, and a RefreshRow that already
// found it gone neither announced nor consumed the baseline.
func TestCloseBaselineDeletedRowAnnouncesOnceAfterARefreshFoundItGone(t *testing.T) {
	t.Parallel()
	backing, cs, rec, clock, seed := newCloseMatrixClockCache(t, nil)
	if err := backing.Close(seed.ID); err != nil {
		t.Fatalf("backing Close: %v", err)
	}
	rejectViaAssignmentGuard(t, cs, seed.ID)
	if err := backing.Delete(seed.ID); err != nil {
		t.Fatalf("backing Delete: %v", err)
	}
	if _, err := cs.RefreshRow(seed.ID); err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatalf("RefreshRow after the delete: %v", err)
	}
	if got := rec.count("bead.closed", seed.ID, ""); got != 0 {
		t.Fatalf("bead.closed after the refresh = %d, want 0; events=%s", got, rec)
	}

	clock.Advance(6 * time.Second)
	cs.ReconcileNowForTest()
	cs.ReconcileNowForTest()
	assertOneBeadClosed(t, rec, seed.ID)
	if got := evictedOpenCount(cs); got != 0 {
		t.Fatalf("eviction baselines after the announce = %d, want 0", got)
	}
}

// A row closed and reopened behind the cache before any pass was never closed
// where the cache can observe it: nothing is announced, and the baseline the
// rejection left resolves as the row rejoins the cache.
func TestCloseBaselineReopenedRowAnnouncesNothing(t *testing.T) {
	t.Parallel()
	backing, cs, rec, clock, seed := newCloseMatrixClockCache(t, nil)
	if err := backing.Close(seed.ID); err != nil {
		t.Fatalf("backing Close: %v", err)
	}
	rejectViaAssignmentGuard(t, cs, seed.ID)
	if err := backing.Reopen(seed.ID); err != nil {
		t.Fatalf("backing Reopen: %v", err)
	}

	clock.Advance(6 * time.Second)
	cs.ReconcileNowForTest()
	cs.ReconcileNowForTest()
	settleCloseMatrix(t, cs)
	if got := rec.count("bead.closed", seed.ID, ""); got != 0 {
		t.Fatalf("bead.closed = %d, want 0 for a row reopened before any pass; events=%s", got, rec)
	}
	if got := evictedOpenCount(cs); got != 0 {
		t.Fatalf("eviction baselines = %d, want 0 once the reopened row is held again", got)
	}
}

// A pass whose scan began before the eviction is fenced by the write's
// sequence stamp: it installs nothing and announces nothing, and the next
// pass announces the close exactly once.
func TestCloseBaselinePassScanStartedBeforeTheEvictionIsFenced(t *testing.T) {
	t.Parallel()
	backing, cs, rec, clock, seed := newCloseMatrixClockCache(t, nil)

	inList := make(chan struct{})
	release := make(chan struct{})
	backing.onList = func() { close(inList); <-release }
	done := make(chan struct{})
	go func() {
		defer close(done)
		cs.ReconcileNowForTest()
	}()
	<-inList
	// The pass has scanned the row open; the close and the rejected release
	// land between its read and its merge.
	if err := backing.MemStore.Close(seed.ID); err != nil {
		t.Fatalf("backing Close during the scan: %v", err)
	}
	rejectViaAssignmentGuard(t, cs, seed.ID)
	close(release)
	<-done
	if got := rec.count("bead.closed", seed.ID, ""); got != 0 {
		t.Fatalf("bead.closed after the fenced pass = %d, want 0; events=%s", got, rec)
	}

	clock.Advance(6 * time.Second)
	cs.ReconcileNowForTest()
	cs.ReconcileNowForTest()
	assertOneBeadClosed(t, rec, seed.ID)
	if got := evictedOpenCount(cs); got != 0 {
		t.Fatalf("eviction baselines after the announce = %d, want 0", got)
	}
}

// A successful status-setting UpdateIfMatch whose post-write refetch reads
// the row closed — an external close landed between the write and its
// refetch — installs nothing itself; the settling read announces that close
// exactly once over the eviction baseline.
func TestCloseBaselineSuccessfulUpdateIfMatchRacingAnExternalClose(t *testing.T) {
	t.Parallel()
	backing, cs, rec, seed := newCloseMatrixCache(t, true)
	backing.afterWrite = func() {
		if err := backing.MemStore.Close(seed.ID); err != nil {
			panic(err)
		}
	}
	row, err := backing.MemStore.Get(seed.ID)
	if err != nil {
		t.Fatalf("Get before the write: %v", err)
	}
	inProgress := "in_progress"
	if err := cs.UpdateIfMatch(seed.ID, row.Revision, UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("UpdateIfMatch: %v", err)
	}
	if got := rec.count("bead.closed", seed.ID, ""); got != 0 {
		t.Fatalf("bead.closed after the write = %d, want 0 (the refetch did not install); events=%s", got, rec)
	}

	settleCloseMatrix(t, cs)
	assertOneBeadClosed(t, rec, seed.ID)
	if got := evictedOpenCount(cs); got != 0 {
		t.Fatalf("eviction baselines after the settle = %d, want 0", got)
	}
}

// A Prime that replaces the cache after the eviction: one whose census does
// not hold the row keeps the baseline for the next pass; one that lists the
// row open again makes the baseline inert and drops it.
func TestCloseBaselinePrimeReplaceAfterTheEviction(t *testing.T) {
	t.Run("absent row keeps the baseline", func(t *testing.T) {
		t.Parallel()
		backing, cs, rec, clock, seed := newCloseMatrixClockCache(t, nil)
		if err := backing.Close(seed.ID); err != nil {
			t.Fatalf("backing Close: %v", err)
		}
		rejectViaAssignmentGuard(t, cs, seed.ID)
		if err := cs.Prime(context.Background()); err != nil {
			t.Fatalf("Prime: %v", err)
		}
		if got := evictedOpenCount(cs); got != 1 {
			t.Fatalf("eviction baselines after the replace = %d, want the baseline kept", got)
		}

		clock.Advance(6 * time.Second)
		cs.ReconcileNowForTest()
		cs.ReconcileNowForTest()
		assertOneBeadClosed(t, rec, seed.ID)
		if got := evictedOpenCount(cs); got != 0 {
			t.Fatalf("eviction baselines after the announce = %d, want 0", got)
		}
	})
	t.Run("open row drops the baseline", func(t *testing.T) {
		t.Parallel()
		backing, cs, rec, clock, seed := newCloseMatrixClockCache(t, nil)
		if err := backing.Close(seed.ID); err != nil {
			t.Fatalf("backing Close: %v", err)
		}
		rejectViaAssignmentGuard(t, cs, seed.ID)
		if err := backing.Reopen(seed.ID); err != nil {
			t.Fatalf("backing Reopen: %v", err)
		}
		if err := cs.Prime(context.Background()); err != nil {
			t.Fatalf("Prime: %v", err)
		}
		if row, held, _ := cachedRowState(cs, seed.ID); !held || row.Status != "open" {
			t.Fatalf("cached row after the replace = %+v held %v, want the reopened row held open", row, held)
		}

		clock.Advance(6 * time.Second)
		cs.ReconcileNowForTest()
		cs.ReconcileNowForTest()
		settleCloseMatrix(t, cs)
		if got := rec.count("bead.closed", seed.ID, ""); got != 0 {
			t.Fatalf("bead.closed = %d, want 0 for a baseline the prime made inert; events=%s", got, rec)
		}
		if got := evictedOpenCount(cs); got != 0 {
			t.Fatalf("eviction baselines after the passes = %d, want the held row's pass to drop it", got)
		}
	})
}

// Two rejections on one id leave one baseline and one announce.
func TestCloseBaselineTwoRejectionsAnnounceOnce(t *testing.T) {
	t.Parallel()
	backing, cs, rec, clock, seed := newCloseMatrixClockCache(t, nil)
	if err := backing.Close(seed.ID); err != nil {
		t.Fatalf("backing Close: %v", err)
	}
	rejectViaAssignmentGuard(t, cs, seed.ID)
	rejectViaAssignmentGuard(t, cs, seed.ID)

	clock.Advance(6 * time.Second)
	cs.ReconcileNowForTest()
	cs.ReconcileNowForTest()
	assertOneBeadClosed(t, rec, seed.ID)
	if got := evictedOpenCount(cs); got != 0 {
		t.Fatalf("eviction baselines after the announce = %d, want 0", got)
	}
}

// Our own Delete or DeleteIfMatch after the rejection supersedes the pending
// close: bead.deleted only, never bead.closed, and the baseline is gone.
func TestCloseBaselineOwnDeleteAfterARejectionEmitsDeletedOnly(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		del  func(cs *CachingStore, backing *closeMatrixBacking, id string) error
	}{
		{"Delete", func(cs *CachingStore, _ *closeMatrixBacking, id string) error {
			return cs.Delete(id)
		}},
		{"DeleteIfMatch", func(cs *CachingStore, backing *closeMatrixBacking, id string) error {
			row, err := backing.MemStore.Get(id)
			if err != nil {
				return fmt.Errorf("Get before DeleteIfMatch: %w", err)
			}
			return cs.DeleteIfMatch(id, row.Revision)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			backing, cs, rec, clock, seed := newCloseMatrixClockCache(t, nil)
			if err := backing.Close(seed.ID); err != nil {
				t.Fatalf("backing Close: %v", err)
			}
			rejectViaAssignmentGuard(t, cs, seed.ID)
			if err := tc.del(cs, backing, seed.ID); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}

			clock.Advance(6 * time.Second)
			cs.ReconcileNowForTest()
			cs.ReconcileNowForTest()
			settleCloseMatrix(t, cs)
			if got := rec.count("bead.deleted", seed.ID, ""); got != 1 {
				t.Fatalf("bead.deleted = %d, want exactly 1; events=%s", got, rec)
			}
			if got := rec.count("bead.closed", seed.ID, ""); got != 0 {
				t.Fatalf("bead.closed = %d, want 0: the delete supersedes the pending close; events=%s", got, rec)
			}
			if got := evictedOpenCount(cs); got != 0 {
				t.Fatalf("eviction baselines after the delete = %d, want 0", got)
			}
		})
	}
}
