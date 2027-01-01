package beads

// A full scan its caller names as one (ListFullScan) of a library-extension
// (remote) store runs to RemoteLedgerScanDeadline rather than the read
// budget, while every other read, and every retry, keeps the budget.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
	beadslib "github.com/steveyegge/beads"
	"github.com/steveyegge/beads/issueops"
)

// remoteScanCensusQuery is the storage-class containment census's read of
// the work store (cmd/gc readInfraSnapshotRows).
var remoteScanCensusQuery = ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true}

// slowLedgerReader stands in for a remote store whose whole-ledger listing
// takes longer than the read budget: it answers with every row only when the
// read's context leaves it at least needs to finish, and otherwise fails the
// way a walk cut off by its deadline does. It records the time each listing
// had left.
func slowLedgerReader(rows []*beadslib.Issue, needs time.Duration, left *[]time.Duration) *nativeDoltReaderSpy {
	return &nativeDoltReaderSpy{
		list: func(ctx context.Context, _ issueops.ListRequest) (issueops.IssuePage, error) {
			deadline, ok := ctx.Deadline()
			if !ok {
				return issueops.IssuePage{}, errors.New("listing with no deadline at all")
			}
			remaining := time.Until(deadline)
			*left = append(*left, remaining)
			if remaining < needs {
				return issueops.IssuePage{}, fmt.Errorf("listIssues page 24 of 25: %w", context.DeadlineExceeded)
			}
			page := issueops.IssuePage{Items: make([]*issueops.IssueWithCounts, 0, len(rows))}
			for _, row := range rows {
				page.Items = append(page.Items, &issueops.IssueWithCounts{Issue: cloneNativeIssueForTest(row)})
			}
			return page, nil
		},
	}
}

func remoteScanLedger(n int) []*beadslib.Issue {
	rows := make([]*beadslib.Issue, 0, n)
	for i := range n {
		status := beadslib.StatusOpen
		if i%3 == 0 {
			status = beadslib.StatusClosed
		}
		rows = append(rows, &beadslib.Issue{
			ID: fmt.Sprintf("gc-%d", i), Title: fmt.Sprintf("bead %d", i),
			Status: status, IssueType: beadslib.TypeTask, Priority: 2,
		})
	}
	return rows
}

// TestLibraryExtensionWholeLedgerReadRunsPastTheReadBudget is the census on
// a slow remote store: its one whole-ledger listing needs more than the 90s
// read budget, and asked for as a full scan (ListFullScan) on a
// library-extension store it is given the time and answers with exactly the
// ledger a single read returns, every row, closed included. The same listing
// as a plain List, or on any other store, keeps the read budget and fails as
// before: the deadline is an explicit opt-in, not inferred from the shape.
func TestLibraryExtensionWholeLedgerReadRunsPastTheReadBudget(t *testing.T) {
	ledger := remoteScanLedger(7)
	needs := 2 * nativeReadRetryBudget

	var remoteLeft []time.Duration
	remote := newNativeDoltStoreForTest(slowLedgerReader(ledger, needs, &remoteLeft))
	remote.markLibraryExtensionStore()
	got, err := ListFullScan(remote, remoteScanCensusQuery)
	if err != nil {
		t.Fatalf("the census of a library-extension store whose listing needs %s failed: %v (time left: %v)", needs, err, remoteLeft)
	}
	var ids []string
	for _, b := range got {
		ids = append(ids, b.ID)
	}
	var want []string
	for _, row := range ledger {
		want = append(want, row.ID)
	}
	slices.Sort(ids)
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("the census returned %v, want every row of the ledger %v", ids, want)
	}

	if _, err := remote.List(remoteScanCensusQuery); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the same listing of the same store as a plain List = %v, want the read budget's deadline: only a full scan asked for as one is given longer", err)
	}

	var localLeft []time.Duration
	local := newNativeDoltStoreForTest(slowLedgerReader(ledger, needs, &localLeft))
	if _, err := ListFullScan(local, remoteScanCensusQuery); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the same census of a store that is not a library extension = %v, want the read budget's deadline: only a remote store's full scan is given longer", err)
	}
	for _, left := range localLeft {
		if left > nativeReadRetryBudget {
			t.Fatalf("a store that is not a library extension listed with %s left, past the %s read budget", left, nativeReadRetryBudget)
		}
	}
}

// TestLibraryExtensionCacheFullScanRunsPastTheReadBudget is the cache's prime
// and reconcile on a slow remote store: their one full scan of the active rows
// (cacheFullScanQuery) needs more than the read budget, and on a
// library-extension store it is given the time, so one prime completes where
// three attempts used to be cut off at the budget and thrown away. Every open
// row comes back and no closed one; any other store keeps the read budget.
func TestLibraryExtensionCacheFullScanRunsPastTheReadBudget(t *testing.T) {
	ledger := remoteScanLedger(9)
	needs := 2 * nativeReadRetryBudget

	var remoteLeft []time.Duration
	remote := newNativeDoltStoreForTest(slowLedgerReader(ledger, needs, &remoteLeft))
	remote.markLibraryExtensionStore()
	got, err := ListFullScan(remote, cacheFullScanQuery())
	if err != nil {
		t.Fatalf("the cache's full scan of a library-extension store whose listing needs %s failed: %v (time left: %v)", needs, err, remoteLeft)
	}
	var ids, want []string
	for _, b := range got {
		ids = append(ids, b.ID)
	}
	for _, row := range ledger {
		if row.Status != beadslib.StatusClosed {
			want = append(want, row.ID)
		}
	}
	slices.Sort(ids)
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("the cache's full scan returned %v, want every open row %v", ids, want)
	}

	var localLeft []time.Duration
	local := newNativeDoltStoreForTest(slowLedgerReader(ledger, needs, &localLeft))
	if _, err := ListFullScan(local, cacheFullScanQuery()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the same scan of a store that is not a library extension = %v, want the read budget's deadline", err)
	}
}

// fullScanRecordingStore tells a full scan asked for as one (ListFullScan)
// from a plain List of the same query.
type fullScanRecordingStore struct {
	*MemStore
	full, plain atomic.Int32
}

func (s *fullScanRecordingStore) ListFullScan(q ListQuery) ([]Bead, error) {
	s.full.Add(1)
	return s.MemStore.List(q)
}

func (s *fullScanRecordingStore) List(q ListQuery) ([]Bead, error) {
	if IsFullScan(q) {
		s.plain.Add(1)
	}
	return s.MemStore.List(q)
}

// TestCachePrimeAndReconcileAskForAFullScan: the cache's prime and its
// reconcile read their snapshot as a full scan asked for as one
// (ListFullScan), so a remote backing gives them RemoteLedgerScanDeadline.
func TestCachePrimeAndReconcileAskForAFullScan(t *testing.T) {
	backing := &fullScanRecordingStore{MemStore: NewMemStore()}
	cs := NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if got := backing.full.Load(); got != 1 {
		t.Fatalf("Prime made %d full scan(s) asked for as one, want 1 (plain full-scan Lists: %d)", got, backing.plain.Load())
	}
	cs.ReconcileNowForTest()
	if got := backing.full.Load(); got != 2 {
		t.Fatalf("Prime and a reconcile made %d full scan(s) asked for as one, want 2 (plain full-scan Lists: %d)", got, backing.plain.Load())
	}
	if got := backing.plain.Load(); got != 0 {
		t.Fatalf("the cache read its snapshot through %d plain List(s), want none", got)
	}
}

// TestLibraryExtensionNarrowedReadsKeepTheReadBudget: only a full scan is
// given longer, even asked for as one. A filtered, limited, parent-walking or
// scan-less listing of the same remote store keeps the read budget.
func TestLibraryExtensionNarrowedReadsKeepTheReadBudget(t *testing.T) {
	cases := map[string]ListQuery{
		"filtered":      {Status: "in_progress", IncludeClosed: true, TierMode: TierBoth, AllowScan: true},
		"limited":       {Limit: 1, IncludeClosed: true, TierMode: TierBoth, AllowScan: true},
		"labeled":       {Label: "gc:session", IncludeClosed: true},
		"a parent walk": {ParentIDs: []string{"gc-1"}, IncludeClosed: true, TierMode: TierBoth, AllowScan: true},
	}
	for name, query := range cases {
		t.Run(name, func(t *testing.T) {
			var left []time.Duration
			store := newNativeDoltStoreForTest(slowLedgerReader(remoteScanLedger(1), 0, &left))
			store.markLibraryExtensionStore()
			if _, err := ListFullScan(store, query); err != nil {
				t.Fatalf("ListFullScan(%+v): %v", query, err)
			}
			if len(left) == 0 {
				t.Fatal("the listing never reached the reader")
			}
			for _, l := range left {
				if l > nativeReadRetryBudget {
					t.Fatalf("List(%+v) ran with %s left, past the %s read budget: only a full scan is given longer", query, l, nativeReadRetryBudget)
				}
			}
		})
	}
}

// TestLibraryExtensionWholeLedgerReadStillGivesUpOnAFailingStore: the longer
// deadline is for a read that keeps making progress, not for retrying one
// that keeps failing. A remote store whose every listing fails transiently
// is given up on once the read budget — the retry window — has passed, as
// before, not retried until the whole-ledger deadline. It holds for the walk
// (the kill switch off) and for the census's one bounded request, whose dial
// failure is the one failure gc's read retry re-sends
// (native_list_remote_one_read.go); any other failure of that request is not
// re-sent at all (TestFullScanOneReadFailureIsNotResent).
func TestLibraryExtensionWholeLedgerReadStillGivesUpOnAFailingStore(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 7), Port: 443}, Err: errors.New("connect: connection refused")}
	for _, tc := range []struct {
		name    string
		oneRead string
		failure error
		limit   int // the limit every send must carry
	}{
		{name: "the walk", oneRead: "off", failure: errors.New("dial tcp 10.0.0.7:443: connect: connection refused"), limit: 0},
		{name: "the one bounded request", failure: fmt.Errorf("listIssues: %w", refused), limit: nativeListRemoteFullScanOneReadLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(RemoteListOneReadEnv, tc.oneRead)
			var attempts atomic.Int32
			var mu sync.Mutex
			var limits []int
			failing := closableReaderSpy{&nativeDoltReaderSpy{
				list: func(_ context.Context, req issueops.ListRequest) (issueops.IssuePage, error) {
					attempts.Add(1)
					mu.Lock()
					limits = append(limits, *req.Limit)
					mu.Unlock()
					return issueops.IssuePage{}, tc.failure
				},
			}}
			store := newNativeDoltStoreForTest(failing)
			store.markLibraryExtensionStore()
			store.readRetryBudgetOverride = 50 * time.Millisecond
			store.reopen = func(context.Context) (beadslib.Storage, error) { return failing, nil }

			// The bound below is the assertion itself (the census is given up on
			// soon after the read budget, not at the whole-ledger deadline), so the
			// listing runs beside it rather than taking the whole package down with
			// a timeout when the retry window is missing.
			started := time.Now()
			done := make(chan error, 1)
			go func() {
				_, err := ListFullScan(store, remoteScanCensusQuery)
				done <- err
			}()
			var err error
			select {
			case err = <-done:
			case <-time.After(3 * testutil.GoroutineRaceTimeout):
				t.Fatalf("a census of a store whose every listing fails was still retrying after %s (%d attempts): the retry window does not bound it", 3*testutil.GoroutineRaceTimeout, attempts.Load())
			}
			elapsed := time.Since(started)
			if err == nil {
				t.Fatal("a census of a store whose every listing fails succeeded")
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("census of a failing store = %v, want the read budget's exhaustion", err)
			}
			if !isNativeDoltTransientReadError(err) {
				t.Fatalf("census of a failing store = %v, want the last transient cause kept", err)
			}
			// One retry fits the 50ms window before the 200ms backoff; the next
			// failure lands past it. A deadline-only loop would keep retrying, every
			// 200ms, until RemoteLedgerScanDeadline.
			if n := attempts.Load(); n < 2 || n > 3 {
				t.Fatalf("the failing census was attempted %d times, want a retry or two inside the read budget's window", n)
			}
			if elapsed > 3*testutil.GoroutineRaceTimeout {
				t.Fatalf("the failing census took %s, want it given up on shortly after the read budget", elapsed)
			}
			mu.Lock()
			defer mu.Unlock()
			for _, limit := range limits {
				if limit != tc.limit {
					t.Fatalf("sent limits %v, want every send at %d: a retry inside the call changed its plan", limits, tc.limit)
				}
			}
		})
	}
}

// TestIsFullScan pins the shape NativeDoltStore.List gives longer.
func TestIsFullScan(t *testing.T) {
	cases := []struct {
		name  string
		query ListQuery
		want  bool
	}{
		{"the containment census", remoteScanCensusQuery, true},
		{"the census on the issues tier", ListQuery{IncludeClosed: true, AllowScan: true}, true},
		{"the cache's prime and reconcile (open rows)", cacheFullScanQuery(), true},
		{"a limited read", ListQuery{Limit: 1, IncludeClosed: true, TierMode: TierBoth, AllowScan: true}, false},
		{"a filtered read", ListQuery{Metadata: map[string]string{"k": "v"}, IncludeClosed: true, TierMode: TierBoth, AllowScan: true}, false},
		{"a parent walk", ListQuery{ParentIDs: []string{"gc-1"}, IncludeClosed: true, TierMode: TierBoth, AllowScan: true}, false},
		{"no scan allowed", ListQuery{IncludeClosed: true, TierMode: TierBoth}, false},
	}
	for _, tc := range cases {
		if got := IsFullScan(tc.query); got != tc.want {
			t.Errorf("%s: IsFullScan(%+v) = %v, want %v", tc.name, tc.query, got, tc.want)
		}
	}
}
