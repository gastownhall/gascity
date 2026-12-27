package beads

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// A reconcile and a full prime read the same full scan and install the same
// snapshot, and on a remote store that scan may run to
// RemoteLedgerScanDeadline: the two never run at once over one store.

// TestReconcileSkipsWhileAFullPrimeIsInFlight: a due reconcile does not scan
// the backing while a full prime holds the prime slot, and runs at its next
// poll once the prime has finished.
func TestReconcileSkipsWhileAFullPrimeIsInFlight(t *testing.T) {
	backing := &listCountingStore{MemStore: NewMemStore()}
	cs := NewCachingStoreForTest(backing, nil)
	cycle, owner := cs.beginFullPrime()
	if !owner {
		t.Fatal("fixture: could not claim the full-prime slot")
	}

	// Never primed, so a reconcile is due.
	cs.reconcileIfDue(time.Now())
	if got := backing.lists.Load(); got != 0 {
		t.Fatalf("a reconcile scanned the backing %d time(s) beside a full prime in flight, want none", got)
	}

	cs.finishFullPrime(cycle, nil)
	cs.reconcileIfDue(time.Now())
	if got := backing.lists.Load(); got == 0 {
		t.Fatal("the due reconcile did not run once the full prime had finished")
	}
}

// TestLazyFullPrimeIsSuppressedWhileAReconcileIsInFlight: a reader's lazy
// full prime does not start beside a reconcile in flight; it is suppressed,
// as a rate-limited one is, and its caller takes the live backing. Once the
// reconcile has finished, the next lazy prime runs.
func TestLazyFullPrimeIsSuppressedWhileAReconcileIsInFlight(t *testing.T) {
	backing := &listCountingStore{MemStore: NewMemStore()}
	cs := NewCachingStoreForTest(backing, nil)
	if !cs.beginReconcile() {
		t.Fatal("fixture: could not claim the reconcile slot")
	}

	if _, owner, suppressed := cs.beginLazyFullPrime(time.Now()); owner || !suppressed {
		t.Fatalf("a lazy full prime beside a reconcile in flight: owner=%v suppressed=%v, want suppressed", owner, suppressed)
	}
	if err := cs.ensureFullPrime(context.Background()); !errors.Is(err, ErrCacheUnavailable) {
		t.Fatalf("ensureFullPrime beside a reconcile in flight = %v, want ErrCacheUnavailable", err)
	}
	if got := backing.lists.Load(); got != 0 {
		t.Fatalf("a lazy full prime scanned the backing %d time(s) beside a reconcile in flight, want none", got)
	}

	cs.reconciling.Store(false)
	if err := cs.ensureFullPrime(context.Background()); err != nil {
		t.Fatalf("ensureFullPrime once the reconcile finished: %v", err)
	}
	if got := backing.lists.Load(); got == 0 {
		t.Fatal("the lazy full prime did not scan the backing once the reconcile had finished")
	}
}

// failingFullScanStore fails every full scan its caller asks for as one, each
// costing cost on a test clock.
type failingFullScanStore struct {
	*MemStore
	scans atomic.Int32
	cost  time.Duration
	now   *atomic.Int64
}

func (s *failingFullScanStore) ListFullScan(ListQuery) ([]Bead, error) {
	s.scans.Add(1)
	s.now.Add(int64(s.cost))
	return nil, errors.New("listIssues: page 24: net/http: timeout awaiting response headers")
}

// TestPrimeDoesNotRetryALongFailedFullScanAtOnce bounds a failing prime: its
// full scan is retried at once only while the prime is younger than
// cachePrimeRetryWindow, so failures at the read budget still get their three
// attempts, while a scan that ran longer before failing — a remote store's
// may run to RemoteLedgerScanDeadline — is left to the reconciler's failure
// backoff instead of being read twice more back to back.
func TestPrimeDoesNotRetryALongFailedFullScanAtOnce(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cost      time.Duration
		wantScans int32
	}{
		{"failures at the read budget retry as before", nativeReadRetryBudget, 3},
		{"a scan that failed past the retry window is not retried", cachePrimeRetryWindow, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var now atomic.Int64
			now.Store(time.Unix(1_000_000, 0).UnixNano())
			backing := &failingFullScanStore{MemStore: NewMemStore(), cost: tc.cost, now: &now}
			cs := NewCachingStoreForTest(backing, nil, WithClock(func() time.Time { return time.Unix(0, now.Load()) }))
			cs.SetPrimeRetryDelayForTest(func(int) time.Duration { return 0 })
			if err := cs.Prime(context.Background()); err == nil {
				t.Fatal("a prime whose every full scan fails succeeded")
			}
			if got := backing.scans.Load(); got != tc.wantScans {
				t.Fatalf("the prime read the backing %d time(s), want %d", got, tc.wantScans)
			}
		})
	}
}
