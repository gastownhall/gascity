package beads

// A full scan its caller names as one (ListFullScan) of a library-extension
// (http) store is one request (native_list_remote_one_read.go, #10321): the
// plan, the overflow fallback, the per-shape and per-ledger cool-downs, the
// failure rules, and the beads http client's own requests against a fake /v0
// server.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	beadslib "github.com/steveyegge/beads"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// The exact wire queries the beads http client sends for a full scan
// (url.Values.Encode order): the one request, and the first page of the walk
// (its followers add a cursor).
const (
	wantFullScanOneRequestQuery = "all=true&include_ephemeral=true&include_gates=true&include_infra=true&include_templates=true&limit=7501&sort=priority"
	wantFullScanWalkPageQuery   = "all=true&include_ephemeral=true&include_gates=true&include_infra=true&include_templates=true&limit=200"
)

// censusFullScan is the containment census's read of the work store, cmd/gc
// readInfraSnapshotRows, call for call.
func censusFullScan(store Store) ([]Bead, error) {
	return ListFullScan(store, ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true})
}

// cacheFullScan is the cache's prime and reconcile read, call for call.
func cacheFullScan(store Store) ([]Bead, error) {
	return ListFullScan(store, cacheFullScanQuery())
}

// ledgerRows is n rows of a whole ledger, every third one closed.
func ledgerRows(n int) []*beadslib.Issue {
	rows := openRows(n)
	for i := 0; i < n; i += 3 {
		rows[i].Status = beadslib.StatusClosed
	}
	return rows
}

// keyedRemoteStore is a library-extension store over reader that reads the
// remote ledger key, its full-scan cool-down on a fake clock, with a reopen
// hook as production installs one. The key is unique to the test, and its
// state is dropped when the test ends.
func keyedRemoteStore(t *testing.T, reader *recordingListReader, key string) (*NativeDoltStore, *oneReadClock) {
	t.Helper()
	store, clk := clockedRemoteStore(reader)
	if key != "" {
		store.noteRemoteLedger(key)
		state := nativeListRemoteFullScanStateFor(key)
		state.now = clk.Now
		t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(key) })
	} else {
		store.remoteFullScanOneRead.now = clk.Now
	}
	return store, clk
}

// ledgerKey is a remote ledger key unique to the test.
func ledgerKey(t *testing.T, ledger string) string {
	return "https://beads.example.test#" + t.Name() + "/" + ledger
}

func readFullScan(t *testing.T, store *NativeDoltStore, want int, when string) {
	t.Helper()
	got, err := censusFullScan(store)
	if err != nil {
		t.Fatalf("%s: %v", when, err)
	}
	if len(got) != want {
		t.Fatalf("%s: returned %d rows, want %d", when, len(got), want)
	}
}

// TestNativeListRemoteFullScanPlan: on a library-extension store a full scan
// its caller names as one, and only it, carries the full-scan limit; the same
// query as a plain List, any narrower or ordered scan, and every listing of a
// local store are planned as before.
func TestNativeListRemoteFullScanPlan(t *testing.T) {
	remote := (&recordingListReader{}).store(true)
	local := (&recordingListReader{}).store(false)
	full := nativeListRemoteFullScanOneReadLimit
	for _, tc := range []struct {
		name     string
		query    ListQuery
		fullScan bool
		remote   []int
	}{
		{name: "the census", query: ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true}, fullScan: true, remote: []int{full}},
		{name: "the cache's prime and reconcile", query: cacheFullScanQuery(), fullScan: true, remote: []int{full}},
		{name: "a full scan of the issues tier", query: ListQuery{IncludeClosed: true, AllowScan: true}, fullScan: true, remote: []int{full}},
		{name: "a Live full scan", query: ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true, Live: true}, fullScan: true, remote: []int{full}},
		{name: "the census as a plain List", query: ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true}, remote: []int{0}},
		{name: "the cache's scan as a plain List", query: cacheFullScanQuery(), remote: []int{0}},
		{name: "a full scan in created order", query: ListQuery{IncludeClosed: true, AllowScan: true, Sort: SortCreatedAsc}, fullScan: true, remote: []int{0}},
		{name: "a full scan newest first", query: ListQuery{IncludeClosed: true, AllowScan: true, Sort: SortCreatedDesc}, fullScan: true, remote: []int{0}},
		{name: "a limited scan", query: ListQuery{IncludeClosed: true, AllowScan: true, Limit: 5}, fullScan: true, remote: []int{0}},
		{name: "a scan under parents", query: ListQuery{IncludeClosed: true, AllowScan: true, ParentIDs: []string{"gc-1"}}, fullScan: true, remote: []int{0}},
		{name: "a typed scan", query: ListQuery{IncludeClosed: true, AllowScan: true, Type: "task"}, fullScan: true, remote: []int{0}},
		{name: "a closed listing", query: ListQuery{Status: "closed", IncludeClosed: true, AllowScan: true}, fullScan: true, remote: []int{0}},
		{name: "a labeled scan", query: ListQuery{Label: "gc:session", IncludeClosed: true, AllowScan: true}, fullScan: true, remote: []int{0}},
		{name: "the raw-open listing named a full scan keeps its own bound", query: demandRawOpenQuery, fullScan: true, remote: []int{nativeListRemoteOneReadLimit}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remotePlan, remoteOne := remote.listPlan(tc.query, nativeListDefaultPushableTypes, tc.fullScan)
			if got := planLimits(remotePlan); !slices.Equal(got, tc.remote) {
				t.Errorf("library-extension plan limits = %v, want %v", got, tc.remote)
			}
			if wantOne := tc.remote[0] > 0; remoteOne.active() != wantOne || (wantOne && remoteOne.limit != tc.remote[0]) {
				t.Errorf("library-extension plan one-request read = %+v, want limit %d", remoteOne, tc.remote[0])
			}
			want := planLimits(nativeListPlan(tc.query, nativeListDefaultPushableTypes))
			localPlan, localOne := local.listPlan(tc.query, nativeListDefaultPushableTypes, tc.fullScan)
			if got := planLimits(localPlan); !slices.Equal(got, want) || localOne.active() {
				t.Errorf("local plan limits = %v (one-request read %+v), want NativeListPlan's %v and none", got, localOne, want)
			}
		})
	}
	t.Run("the kill switch", func(t *testing.T) {
		t.Setenv(RemoteListOneReadEnv, "off")
		plan, one := remote.listPlan(ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true}, nativeListDefaultPushableTypes, true)
		if got := planLimits(plan); !slices.Equal(got, []int{0}) || one.active() {
			t.Fatalf("with %s=off the census plan limits = %v (one-request read %+v), want the unlimited request", RemoteListOneReadEnv, got, one)
		}
	})
}

// TestFullScanOneReadSendsOneBoundedRequest: the census and the cache's scan
// of a library-extension store each send one bounded request and answer with
// the rows, in the order, a local store's unlimited request answers with.
func TestFullScanOneReadSendsOneBoundedRequest(t *testing.T) {
	rows := randomPushdownFixture(rand.New(rand.NewSource(20261229)), 150)
	for name, read := range map[string]func(Store) ([]Bead, error){"census": censusFullScan, "cache": cacheFullScan} {
		t.Run(name, func(t *testing.T) {
			remoteReader := &recordingListReader{rows: rows}
			localReader := &recordingListReader{rows: rows}
			got, err := read(remoteReader.store(true))
			if err != nil {
				t.Fatalf("remote full scan: %v", err)
			}
			want, err := read(localReader.store(false))
			if err != nil {
				t.Fatalf("local full scan: %v", err)
			}
			if len(want) == 0 {
				t.Fatal("the fixture answers no row; the comparison proves nothing")
			}
			if g, w := beadIDsInOrder(got), beadIDsInOrder(want); !slices.Equal(g, w) {
				t.Fatalf("remote one-request answer\n got  %v\n want %v", g, w)
			}
			if sent := remoteReader.sent(); !slices.Equal(sent, []int{nativeListRemoteFullScanOneReadLimit}) {
				t.Fatalf("remote store sent limits %v, want one request at %d", sent, nativeListRemoteFullScanOneReadLimit)
			}
			if sent := localReader.sent(); !slices.Equal(sent, []int{0}) {
				t.Fatalf("local store sent limits %v, want one unlimited request", sent)
			}
		})
	}
}

// TestFullScanOneReadFallsBackOnOverflow: a one-request page that holds the
// whole limit, or that the server marks as having more, is never answered
// from; the scan is sent again unlimited, the walk, and every row comes back.
func TestFullScanOneReadFallsBackOnOverflow(t *testing.T) {
	limit := nativeListRemoteFullScanOneReadLimit
	for _, tc := range []struct {
		name    string
		rows    int
		hasMore int
		want    []int
	}{
		{name: "7502 rows: the page fills the limit", rows: limit + 1, want: []int{limit, 0}},
		{name: "7501 rows, exactly the limit, is still a fallback", rows: limit, want: []int{limit, 0}},
		{name: "the server says it has more", rows: 9, hasMore: 4, want: []int{limit, 0}},
		{name: "7500 rows, one under the limit, are answered from", rows: limit - 1, want: []int{limit}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &recordingListReader{rows: ledgerRows(tc.rows), hasMoreUnder: tc.hasMore}
			store := reader.store(true)
			got, err := censusFullScan(store)
			if err != nil {
				t.Fatalf("census: %v", err)
			}
			if len(got) != tc.rows {
				t.Fatalf("the census returned %d rows of %d: a cut page was answered from", len(got), tc.rows)
			}
			if sent := reader.sent(); !slices.Equal(sent, tc.want) {
				t.Fatalf("sent limits %v, want %v", sent, tc.want)
			}
		})
	}
}

// TestFullScanOneReadCooldownIsPerShape: an overflowing full scan sends the
// next full scans to the walk and leaves the raw-open listing bounded, and an
// overflowing raw-open listing leaves the full scan bounded.
func TestFullScanOneReadCooldownIsPerShape(t *testing.T) {
	full, open := nativeListRemoteFullScanOneReadLimit, nativeListRemoteOneReadLimit
	// A store reading a remote ledger key keeps its full-scan cool-down in
	// the process; one opened without a key keeps it on the store. Either
	// way it is not the raw-open listing's.
	for _, keyed := range []bool{true, false} {
		key := func(t *testing.T, ledger string) string {
			if !keyed {
				return ""
			}
			return ledgerKey(t, ledger)
		}
		t.Run(fmt.Sprintf("keyed=%v", keyed), func(t *testing.T) {
			t.Run("a ledger past the full-scan bound", func(t *testing.T) {
				// 7,501 rows, of which only 30 are open: the ledger overflows
				// its bound and the open set is far inside its own.
				rows := openRows(full + 1)
				for i := 30; i < len(rows); i++ {
					rows[i].Status = beadslib.StatusClosed
				}
				reader := &recordingListReader{rows: rows}
				store, _ := keyedRemoteStore(t, reader, key(t, "a"))
				readFullScan(t, store, len(rows), "the overflowing census")
				n := wantNewLimits(t, reader, 0, []int{full, 0}, "the overflowing census")
				readAll(t, store, 30, "the raw-open listing")
				n = wantNewLimits(t, reader, n, []int{open}, "the raw-open listing, after the full scan overflowed")
				readFullScan(t, store, len(rows), "the next census")
				wantNewLimits(t, reader, n, []int{0}, "the next census, inside the cool-down")
			})

			t.Run("an open set past the raw-open bound", func(t *testing.T) {
				reader := &recordingListReader{rows: openRows(open + 1)}
				store, _ := keyedRemoteStore(t, reader, key(t, "b"))
				readAll(t, store, open+1, "the overflowing raw-open listing")
				n := wantNewLimits(t, reader, 0, []int{open, 0}, "the overflowing raw-open listing")
				readFullScan(t, store, open+1, "the census")
				n = wantNewLimits(t, reader, n, []int{full}, "the census, after the open set overflowed")
				readAll(t, store, open+1, "the next raw-open listing")
				wantNewLimits(t, reader, n, []int{0}, "the next raw-open listing, inside its cool-down")
			})
		})
	}
}

// TestFullScanOneReadCooldownIsSharedAcrossStoresOfOneLedger: the census opens
// a fresh store for every census, so the full scan's cool-down is the
// process's, one per remote ledger. An overflow seen through one store sends
// every store of that ledger to the walk for the cool-down; a store of another
// ledger, or one opened without a key, stays bounded. A whole bounded page
// through any store of the ledger clears it.
func TestFullScanOneReadCooldownIsSharedAcrossStoresOfOneLedger(t *testing.T) {
	full := nativeListRemoteFullScanOneReadLimit
	key := ledgerKey(t, "shared")
	big := &recordingListReader{rows: ledgerRows(full + 1)}
	census1, clk := keyedRemoteStore(t, big, key)
	readFullScan(t, census1, full+1, "the first census")
	n := wantNewLimits(t, big, 0, []int{full, 0}, "the first census")

	// The next census opens its own store of the same ledger, as cmd/gc does.
	census2, _ := clockedRemoteStore(big)
	census2.noteRemoteLedger(key)
	readFullScan(t, census2, full+1, "the next census, on a fresh store")
	n = wantNewLimits(t, big, n, []int{0}, "the next census, on a fresh store of the same ledger")
	// The cache's backing of the same ledger walks too.
	cache := NewCachingStoreForTest(census2, nil)
	if _, err := cacheFullScan(cache); err != nil {
		t.Fatalf("the cache's scan: %v", err)
	}
	n = wantNewLimits(t, big, n, []int{0}, "the cache's scan of the same ledger")

	other := &recordingListReader{rows: ledgerRows(25)}
	otherStore, _ := keyedRemoteStore(t, other, ledgerKey(t, "other"))
	readFullScan(t, otherStore, 25, "a census of another ledger")
	wantNewLimits(t, other, 0, []int{full}, "a census of another ledger")
	unkeyed := &recordingListReader{rows: ledgerRows(25)}
	unkeyedStore, _ := keyedRemoteStore(t, unkeyed, "")
	readFullScan(t, unkeyedStore, 25, "a store opened without a key")
	wantNewLimits(t, unkeyed, 0, []int{full}, "a store opened without a key")

	// After the cool-down the bound is tried again, and a whole page clears
	// the ledger's cool-down for every store of it.
	big.mu.Lock()
	big.rows = ledgerRows(40)
	big.mu.Unlock()
	clk.advance(nativeListRemoteOneReadCooldown)
	readFullScan(t, census2, 40, "a census after the cool-down")
	n = wantNewLimits(t, big, n, []int{full}, "a census after the cool-down, the ledger shrunk")
	if nativeListRemoteFullScanStateFor(key).coolingDown() {
		t.Fatal("a whole bounded page left the ledger's cool-down set")
	}
	nativeListRemoteFullScanStateFor(key).startCooldown() // another store's failure
	readFullScan(t, census1, 40, "a census inside a new cool-down")
	wantNewLimits(t, big, n, []int{0}, "a census inside a cool-down another store started")
}

// TestFullScanOneReadFailureIsNotResent: a bounded full scan that fails
// without a server-described refusal (a transport error, a body cut
// mid-stream past the gateway's response cap, the client's own size refusal,
// a timeout) returns its error unchanged, with no walk and no re-send in the
// call, and starts the ledger's cool-down; the next full scan walks. A 503 or
// a 429 starts nothing, and the read's own context ending starts nothing.
func TestFullScanOneReadFailureIsNotResent(t *testing.T) {
	full := nativeListRemoteFullScanOneReadLimit
	for name, failure := range map[string]error{
		"transport error":     &url.Error{Op: "Get", URL: "https://beads.example.test/v0/beads/issues", Err: errors.New("connection reset by peer")},
		"body cut mid-stream": fmt.Errorf("listIssues: reading response body: %w", io.ErrUnexpectedEOF),
		"client size refusal": errors.New("listIssues: response body exceeds 33554432 bytes"),
		"timeout":             fmt.Errorf("listIssues: %w", context.DeadlineExceeded),
	} {
		t.Run(name, func(t *testing.T) {
			reader := &recordingListReader{rows: ledgerRows(25), failBounded: failure}
			key := ledgerKey(t, "failing")
			store, clk := keyedRemoteStore(t, reader, key)
			store.readRetryBudgetOverride = 2 * time.Second
			_, err := censusFullScan(store)
			if !errors.Is(err, failure) || err.Error() != failure.Error() {
				t.Fatalf("census error = %v, want the request's own failure %q, unchanged in text and chain", err, failure)
			}
			if !errors.Is(err, errNativeListOneReadNotReplayable) {
				t.Fatalf("census error = %v, want it marked not replayable", err)
			}
			if sent := reader.sent(); !slices.Equal(sent, []int{full}) {
				t.Fatalf("sent limits %v in the failed call, want the one bounded request alone", sent)
			}
			if !nativeListRemoteFullScanStateFor(key).coolingDown() {
				t.Fatal("the failure did not start the ledger's cool-down")
			}
			if store.remoteOneRead.coolingDown() {
				t.Fatal("a failed full scan started the raw-open listing's cool-down")
			}
			reader.mu.Lock()
			reader.failBounded = nil
			reader.mu.Unlock()
			clk.advance(time.Minute)
			readFullScan(t, store, 25, "the next census")
			wantNewLimits(t, reader, 1, []int{0}, "the next census, inside the cool-down")
		})
	}
	for _, tc := range []struct {
		status int
		code   string
		err    error
	}{
		{status: http.StatusServiceUnavailable, code: "unavailable", err: bdhttp.ErrBusy},
		{status: http.StatusTooManyRequests, code: "rate_limited", err: bdhttp.ErrBadRequest},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			refusal := fmt.Errorf("listIssues: %w", &bdhttp.ProblemError{
				Op: "listIssues", ServerURL: "https://beads.example.test", Status: tc.status, Code: tc.code, Err: tc.err,
			})
			reader := &recordingListReader{rows: ledgerRows(25), failBounded: refusal}
			key := ledgerKey(t, "refused")
			store, clk := keyedRemoteStore(t, reader, key)
			store.readRetryBudgetOverride = 100 * time.Millisecond
			if _, err := censusFullScan(store); err == nil {
				t.Fatal("a refused census returned no error")
			}
			for _, limit := range reader.sent() {
				if limit != full {
					t.Fatalf("sent limits %v: a server refusal was answered by the walk", reader.sent())
				}
			}
			if nativeListRemoteFullScanStateFor(key).coolingDown() {
				t.Fatalf("a %d started the ledger's cool-down", tc.status)
			}
			reader.mu.Lock()
			reader.failBounded = nil
			reader.mu.Unlock()
			clk.advance(time.Second)
			n := len(reader.sent())
			readFullScan(t, store, 25, "the next census")
			wantNewLimits(t, reader, n, []int{full}, "the next census")
		})
	}
	t.Run("the read's own context", func(t *testing.T) {
		reader := &recordingListReader{rows: ledgerRows(25), blockBounded: true}
		key := ledgerKey(t, "expired")
		store, _ := keyedRemoteStore(t, reader, key)
		store.readRetryBudgetOverride = 50 * time.Millisecond
		// ListFullScan runs to RemoteLedgerScanDeadline, so the full scan's
		// plan is driven here under the read budget's retry chain instead:
		// the same plan and request path, a context that ends in 50ms.
		done := make(chan error, 1)
		go func() {
			_, err := store.list(ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true}, true, store.withReadRetry)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("a census whose budget ran out returned no error")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the blocked census never ended")
		}
		for _, limit := range reader.sent() {
			if limit != full {
				t.Fatalf("sent limits %v: the expired bounded read was answered by the walk", reader.sent())
			}
		}
		if nativeListRemoteFullScanStateFor(key).coolingDown() {
			t.Fatal("the read's own context expiry started the ledger's cool-down")
		}
	})
}

// TestFullScanOneReadConcurrentScansAcrossAnOverflow: the census, the cache's
// reconcile and the storage commands can scan one ledger at once. Concurrent
// full scans of a ledger past the bound each return every row, each sends the
// bounded request and the walk or the walk alone, and the ledger ends in its
// cool-down. Run it under the race detector.
func TestFullScanOneReadConcurrentScansAcrossAnOverflow(t *testing.T) {
	const workers, reads = 6, 3
	full := nativeListRemoteFullScanOneReadLimit
	rows := ledgerRows(full + 1)
	key := ledgerKey(t, "concurrent")
	t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(key) })
	reader := &recordingListReader{rows: rows}
	var wg sync.WaitGroup
	errs := make(chan error, workers*reads)
	for range workers {
		store := reader.store(true)
		store.noteRemoteLedger(key)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range reads {
				got, err := censusFullScan(store)
				if err == nil && len(got) != len(rows) {
					err = fmt.Errorf("returned %d rows, want %d", len(got), len(rows))
				}
				if err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("a concurrent census: %v", err)
	}
	if !nativeListRemoteFullScanStateFor(key).coolingDown() {
		t.Fatal("the ledger is not in its cool-down after overflowing scans")
	}
	bounded, unlimited := 0, 0
	for _, limit := range reader.sent() {
		switch limit {
		case full:
			bounded++
		case 0:
			unlimited++
		default:
			t.Fatalf("unexpected limit %d", limit)
		}
	}
	if unlimited != workers*reads || bounded < 1 || bounded > workers {
		t.Fatalf("%d bounded and %d unlimited requests for %d scans: want one walk per scan and at most one bounded attempt per worker", bounded, unlimited, workers*reads)
	}
}

// TestFullScanOneReadOverTheHTTPClient drives the real beads http client
// against a fake /v0 server: the census of a library-extension store is ONE
// GET /v0/beads/issues (every status, type and plane, sort=priority,
// limit=7501) when the server advertises issues.list.sort, and the 200-row
// walk when it does not, which is what every census cost before; a store not
// marked as a library extension walks either way, as does the kill switch.
// All answer the same rows in the same order.
func TestFullScanOneReadOverTheHTTPClient(t *testing.T) {
	const ledger = 450
	rows := ledgerRows(ledger)
	walkPages := (ledger + 199) / 200

	type outcome struct {
		ids      []string
		listings []url.Values
	}
	run := func(t *testing.T, advertise, remote bool) outcome {
		t.Helper()
		f := &fakeV0{rows: rows, advertise: advertise}
		got, err := censusFullScan(openFakeV0Store(t, f, remote))
		if err != nil {
			t.Fatalf("census: %v", err)
		}
		if len(got) != ledger {
			t.Fatalf("the census returned %d rows, want the whole ledger's %d", len(got), ledger)
		}
		return outcome{ids: beadIDsInOrder(got), listings: f.sentListings()}
	}

	one := run(t, true, true)
	if len(one.listings) != 1 {
		t.Fatalf("an advertising server got %d listing requests, want ONE: %v", len(one.listings), one.listings)
	}
	if got := one.listings[0].Encode(); got != wantFullScanOneRequestQuery {
		t.Fatalf("the one request = %s\nwant %s", got, wantFullScanOneRequestQuery)
	}

	walk := run(t, false, true)
	if len(walk.listings) != walkPages {
		t.Fatalf("a server without issues.list.sort got %d listing requests, want the %d-page walk", len(walk.listings), walkPages)
	}
	assertFullScanWalk(t, walk.listings)

	local := run(t, true, false)
	if len(local.listings) != walkPages {
		t.Fatalf("a store that is not a library extension sent %d listing requests, want today's %d-page walk", len(local.listings), walkPages)
	}
	assertFullScanWalk(t, local.listings)

	if !slices.Equal(one.ids, walk.ids) || !slices.Equal(one.ids, local.ids) {
		t.Fatalf("the answers differ:\n one  %v\n walk %v\n local %v", head(one.ids), head(walk.ids), head(local.ids))
	}

	t.Run("kill switch", func(t *testing.T) {
		t.Setenv(RemoteListOneReadEnv, "off")
		off := run(t, true, true)
		if len(off.listings) != walkPages {
			t.Fatalf("with %s=off an advertising server got %d listing requests, want the %d-page walk", RemoteListOneReadEnv, len(off.listings), walkPages)
		}
		assertFullScanWalk(t, off.listings)
		if !slices.Equal(off.ids, one.ids) {
			t.Fatal("the kill switch changed the answer")
		}
	})

	t.Run("a plain List of the census's query", func(t *testing.T) {
		f := &fakeV0{rows: rows, advertise: true}
		store := openFakeV0Store(t, f, true)
		got, err := store.List(ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(got) != ledger {
			t.Fatalf("List returned %d rows, want %d", len(got), ledger)
		}
		assertFullScanWalk(t, f.sentListings())
	})
}

// assertFullScanWalk checks listings are the client's 200-row walk of a full
// scan exactly as production sends it: the first page with no cursor, each
// follower the same query plus the cursor the previous page returned.
func assertFullScanWalk(t *testing.T, listings []url.Values) {
	t.Helper()
	for i, q := range listings {
		cursor := q.Get("cursor")
		if (i == 0) != (cursor == "") {
			t.Fatalf("walk page %d carries cursor %q", i, cursor)
		}
		rest := url.Values{}
		for k, v := range q {
			if k != "cursor" {
				rest[k] = v
			}
		}
		if got := rest.Encode(); got != wantFullScanWalkPageQuery {
			t.Fatalf("walk page %d = %s\nwant %s (plus a cursor after the first)", i, got, wantFullScanWalkPageQuery)
		}
	}
}

// TestFullScanOneReadOverTheHTTPClientFailures: a gateway that aborts the one
// request's response reaches gc as a transport error: the census fails with no
// walk, and the ledger's next census walks.
func TestFullScanOneReadOverTheHTTPClientFailures(t *testing.T) {
	const ledger = 450
	walkPages := (ledger + 199) / 200
	f := &fakeV0{rows: ledgerRows(ledger), advertise: true, abortSorted: true}
	store := openFakeV0Store(t, f, true)
	key := ledgerKey(t, "aborted")
	store.noteRemoteLedger(key)
	t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(key) })
	store.readRetryBudgetOverride = 3 * time.Second
	_, err := censusFullScan(store)
	var prob *bdhttp.ProblemError
	if err == nil || errors.As(err, &prob) {
		t.Fatalf("a census over an aborted one-request response = %v, want a failure that is not a ProblemError", err)
	}
	first := f.sentListings()
	// The beads client re-sends an idempotent read whose response broke off
	// (its own transport retry); every send is the one request.
	if len(first) == 0 || len(first) > 2 {
		t.Fatalf("the failed census sent %d listings, want the beads client's own one or two sends and no re-send by gc", len(first))
	}
	for i, q := range first {
		if q.Encode() != wantFullScanOneRequestQuery {
			t.Fatalf("listing %d = %s: the aborted one request was answered by the walk in the same call", i, q.Encode())
		}
	}
	if !nativeListRemoteFullScanStateFor(key).coolingDown() {
		t.Fatal("an aborted one-request response did not start the ledger's cool-down")
	}
	got, err := censusFullScan(store)
	if err != nil {
		t.Fatalf("the next census, inside the cool-down: %v", err)
	}
	if len(got) != ledger {
		t.Fatalf("the next census returned %d rows, want %d", len(got), ledger)
	}
	next := f.sentListings()[len(first):]
	if len(next) != walkPages {
		t.Fatalf("the next census sent %d listings, want the %d-page walk and no bounded attempt", len(next), walkPages)
	}
	assertFullScanWalk(t, next)
}

// TestFullScanOneReadCensusBudgetOnAnHTTPStore: the census of a city whose
// whole ledger is a few thousand rows, and the prime of a cache over the same
// store, each cost one gateway listing request on a server that advertises
// issues.list.sort; the control, with the kill switch off, costs the walk.
func TestFullScanOneReadCensusBudgetOnAnHTTPStore(t *testing.T) {
	const ledger = 4800
	walk := (ledger + 199) / 200
	rows := ledgerRows(ledger)
	prime := func(store Store) ([]Bead, error) {
		cs := NewCachingStoreForTest(store, nil)
		if err := cs.Prime(context.Background()); err != nil {
			return nil, err
		}
		return nil, nil
	}
	for name, read := range map[string]func(Store) ([]Bead, error){"census": censusFullScan, "cache prime": prime} {
		t.Run(name, func(t *testing.T) {
			cost := func(t *testing.T) int {
				t.Helper()
				f := &fakeV0{rows: rows, advertise: true}
				if _, err := read(openFakeV0Store(t, f, true)); err != nil {
					t.Fatalf("full scan: %v", err)
				}
				return len(f.sentListings())
			}
			if reads := cost(t); reads != 1 {
				t.Fatalf("one full scan cost %d gateway listing requests, want 1; the walk costs %d", reads, walk)
			}
			t.Setenv(RemoteListOneReadEnv, "off")
			if reads := cost(t); reads != walk {
				t.Fatalf("control: with %s=off the full scan cost %d requests, want the %d-page walk", RemoteListOneReadEnv, reads, walk)
			}
		})
	}
}

// TestFactoryNotesTheRemoteLedger: the factory's library-extension arm tells
// the store which remote ledger it reads, keyed by the server URL and
// project the scope's http_target.json names, so scopes on one project share
// one full-scan cool-down and scopes on another do not.
func TestFactoryNotesTheRemoteLedger(t *testing.T) {
	t.Setenv(nativeForceFallbackEnv, "")
	open := func(t *testing.T, scope string) *NativeDoltStore {
		t.Helper()
		native := newNativeDoltStoreForTest(&nativeDoltReaderSpy{})
		result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
			ScopeRoot:        scope,
			Provider:         "bd",
			PreflightChecker: preflightMustNotRun(t),
			OpenBdStore: func() (Store, error) {
				t.Fatal("OpenBdStore called for a library extension backend that opened natively")
				return nil, nil
			},
			OpenNativeStore: func() (Store, error) { return native, nil },
		})
		if err != nil {
			t.Fatalf("OpenStoreAtForCity: %v", err)
		}
		if result.Store != native || !native.libraryExtension {
			t.Fatalf("the factory returned %T (library extension %v), want the marked native store", result.Store, native.libraryExtension)
		}
		return native
	}
	a := open(t, libraryBackendScopeFixture(t))
	b := open(t, libraryBackendScopeFixture(t))
	const want = "https://beads.example.test#proj-1"
	if a.remoteLedgerKey != want || b.remoteLedgerKey != want {
		t.Fatalf("remote ledger keys = %q and %q, want both %q", a.remoteLedgerKey, b.remoteLedgerKey, want)
	}
	other := t.TempDir()
	writeLibraryBackendScopeFiles(t, other, `{"database":"dolt","backend":"http","dolt_database":"gascity","project_id":"proj-1"}`)
	target := `{"url":"https://beads.example.test","expect_project_id":"proj-2","api":"v0"}`
	if err := os.WriteFile(filepath.Join(other, ".beads", "http_target.json"), []byte(target), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := open(t, other); c.remoteLedgerKey != "https://beads.example.test#proj-2" {
		t.Fatalf("a scope on another project keyed %q, want its own project's key", c.remoteLedgerKey)
	}
}

// sortedListingGate stands in for a server, or a gateway in front of it, that
// is slow to answer the one request: it counts every sorted listing that
// arrives, and holds the response headers of the first hold of them until the
// client gives up on them. With reset set it drops their connections instead,
// as a server that resets them does. Every other request is fakeV0's.
type sortedListingGate struct {
	mu        sync.Mutex
	hold      int
	reset     bool
	oversize  bool
	arrivals  int
	abandoned int
}

func (g *sortedListingGate) intercept(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/v0/beads/issues" || r.URL.Query().Get("sort") == "" {
		return false
	}
	g.mu.Lock()
	g.arrivals++
	held := g.hold > 0
	if held {
		g.hold--
	}
	oversize := g.oversize
	g.mu.Unlock()
	switch {
	case oversize:
		writeOversizeListing(w)
		return true
	case !held:
		return false
	case g.reset:
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	default:
		<-r.Context().Done() // the client abandoned the attempt
	}
	g.mu.Lock()
	g.abandoned++
	g.mu.Unlock()
	return true
}

func (g *sortedListingGate) counts() (arrivals, abandoned int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.arrivals, g.abandoned
}

// settled is counts once the server has seen the client give up on the
// abandoned attempts it expects, or after a few seconds: the handler learns
// of a disconnect after the client has already returned.
func (g *sortedListingGate) settled(abandoned int) (int, int) {
	deadline := time.After(5 * time.Second)
	for {
		a, b := g.counts()
		if b >= abandoned {
			return a, b
		}
		select {
		case <-deadline:
			return a, b
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// writeOversizeListing answers a listing with a well-formed page larger than
// the beads http client's 32 MiB response cap, streamed, as a server holding
// a ledger of heavy rows would.
func writeOversizeListing(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, `{"has_more":false,"items":[{"id":"gc-heavy","title":"`); err != nil {
		return
	}
	chunk := strings.Repeat("x", 64<<10)
	for written := 0; written <= 33<<20; written += len(chunk) {
		if _, err := io.WriteString(w, chunk); err != nil {
			return // the client stopped reading at its cap
		}
	}
	_, _ = io.WriteString(w, `"}]}`)
}

// TestFullScanOneReadStalledAttemptIsRetriedByTheClient: a server slow to send
// the one request's headers, or one that resets its connection, costs that
// attempt, not the full scan. The beads http client abandons the attempt (at
// its response-header timer, here 300ms, 15s in production) and sends the
// same request once more on another connection, and that retry's answer is
// the full scan's: every row, no walk, no cool-down. gc's own accounting
// counts the full scan as one request and its rows once.
func TestFullScanOneReadStalledAttemptIsRetriedByTheClient(t *testing.T) {
	for _, reset := range []bool{false, true} {
		name := "headers held past the timer"
		if reset {
			name = "connection reset"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("BEADS_HTTP_RESPONSE_HEADER_TIMEOUT", "300ms")
			const ledger = 450
			gate := &sortedListingGate{hold: 1, reset: reset}
			f := &fakeV0{rows: ledgerRows(ledger), advertise: true, intercept: gate.intercept}
			store := openFakeV0Store(t, f, true)
			key := ledgerKey(t, "stalled")
			store.noteRemoteLedger(key)
			t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(key) })

			got, err := censusFullScan(store)
			if err != nil {
				t.Fatalf("a census whose first attempt stalled: %v", err)
			}
			if len(got) != ledger {
				t.Fatalf("the census returned %d rows, want the whole ledger's %d", len(got), ledger)
			}
			if arrivals, abandoned := gate.settled(1); arrivals != 2 || abandoned != 1 {
				t.Fatalf("the server saw %d one-request arrivals, %d abandoned; want the abandoned attempt and its one retry", arrivals, abandoned)
			}
			listings := f.sentListings()
			if len(listings) != 1 || listings[0].Encode() != wantFullScanOneRequestQuery {
				t.Fatalf("answered listings %v, want the one request alone: no walk", listings)
			}
			if nativeListRemoteFullScanStateFor(key).coolingDown() || store.remoteOneRead.coolingDown() {
				t.Fatal("a stall the client retried started a cool-down")
			}
			if stats, _ := ListRequestStatsOf(store); stats != (ListRequestStats{Lists: 1, Requests: 1, Unkeyed: 1, Rows: ledger}) {
				t.Fatalf("ListRequestStatsOf = %+v, want one List of one request and %d rows: the abandoned attempt counted once", stats, ledger)
			}
		})
	}
}

// TestFullScanOneReadTimedOutTwiceCoolsDownToTheWalk: when the retry misses
// too, the full scan fails, with no rows and no walk in the call, and the
// ledger's next full scan walks. The retry has no header timer of its own: it
// runs on what is left of the client's overall timeout (60s in production,
// 3s here) counted from the first send, so the whole exchange ends at that
// timeout, not at the header timer plus a second overall timeout.
func TestFullScanOneReadTimedOutTwiceCoolsDownToTheWalk(t *testing.T) {
	t.Setenv("BEADS_HTTP_RESPONSE_HEADER_TIMEOUT", "1s")
	const ledger = 450
	const overall = 3 * time.Second
	gate := &sortedListingGate{hold: 2}
	f := &fakeV0{rows: ledgerRows(ledger), advertise: true, intercept: gate.intercept}
	store := openFakeV0StoreWith(t, f, true, bdhttp.Options{HTTPClient: &http.Client{Timeout: overall}})
	key := ledgerKey(t, "timed-out")
	store.noteRemoteLedger(key)
	t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(key) })

	started := time.Now()
	got, err := censusFullScan(store)
	elapsed := time.Since(started)
	if err == nil || got != nil {
		t.Fatalf("a census whose one request timed out twice = %d rows, %v; want no rows and its error", len(got), err)
	}
	if !strings.Contains(err.Error(), "no response headers") || !errors.Is(err, errNativeListOneReadNotReplayable) {
		t.Fatalf("census error = %v, want the client's header timeout, marked not replayable", err)
	}
	if arrivals, abandoned := gate.settled(2); arrivals != 2 || abandoned != 2 {
		t.Fatalf("the server saw %d one-request arrivals, %d abandoned; want the attempt and its one retry, both abandoned", arrivals, abandoned)
	}
	if listings := f.sentListings(); len(listings) != 0 {
		t.Fatalf("the failed census was answered by %d listings, want none: no walk in the call", len(listings))
	}
	if elapsed < overall-200*time.Millisecond || elapsed >= overall+600*time.Millisecond {
		t.Fatalf("the census failed after %s, want about the %s overall timeout from the first send (a retry with a fresh timeout would end near %s)", elapsed, overall, overall+time.Second)
	}
	if !nativeListRemoteFullScanStateFor(key).coolingDown() {
		t.Fatal("the timed-out one request did not start the ledger's cool-down")
	}
	next, err := censusFullScan(store)
	if err != nil {
		t.Fatalf("the next census: %v", err)
	}
	if len(next) != ledger {
		t.Fatalf("the next census returned %d rows, want %d", len(next), ledger)
	}
	assertFullScanWalk(t, f.sentListings())
	if arrivals, _ := gate.counts(); arrivals != 2 {
		t.Fatalf("the next census sent the one request again (%d arrivals), want the walk alone inside the cool-down", arrivals)
	}
}

// TestFullScanOneReadOverCapCoolsDownToTheWalk: a ledger whose rows are heavy
// enough to answer the one request with more than the client's 32 MiB cap is
// refused by the client, not cut: the full scan fails with no rows and no
// walk in the call, nothing re-sends it, and the ledger's next full scan
// walks.
func TestFullScanOneReadOverCapCoolsDownToTheWalk(t *testing.T) {
	const ledger = 450
	gate := &sortedListingGate{oversize: true}
	f := &fakeV0{rows: ledgerRows(ledger), advertise: true, intercept: gate.intercept}
	store := openFakeV0Store(t, f, true)
	key := ledgerKey(t, "over-cap")
	store.noteRemoteLedger(key)
	t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(key) })

	got, err := censusFullScan(store)
	if err == nil || got != nil {
		t.Fatalf("a census answered past the cap = %d rows, %v; want no rows and its error", len(got), err)
	}
	if !strings.Contains(err.Error(), "exceeds the 33554432-byte limit") || !errors.Is(err, errNativeListOneReadNotReplayable) {
		t.Fatalf("census error = %v, want the client's size refusal, marked not replayable", err)
	}
	if arrivals, _ := gate.counts(); arrivals != 1 {
		t.Fatalf("the over-cap one request arrived %d times, want once: nothing re-sends a size refusal", arrivals)
	}
	if listings := f.sentListings(); len(listings) != 0 {
		t.Fatalf("the failed census was answered by %d listings, want none: no walk in the call", len(listings))
	}
	if !nativeListRemoteFullScanStateFor(key).coolingDown() {
		t.Fatal("the over-cap one request did not start the ledger's cool-down")
	}
	next, err := censusFullScan(store)
	if err != nil {
		t.Fatalf("the next census: %v", err)
	}
	if len(next) != ledger {
		t.Fatalf("the next census returned %d rows, want %d", len(next), ledger)
	}
	assertFullScanWalk(t, f.sentListings())
}
