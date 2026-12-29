package beads

// The cache's full scan of a library-extension (http) store asks the server
// for active rows only (native_list_remote_active_scan.go): the plan, the
// wire, the cache it fills, the census beside it, the per-shape cool-downs,
// and a server that does not serve the exclusion.

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	beadslib "github.com/steveyegge/beads"
)

// The exact wire query of the cache's one request (url.Values.Encode order).
const wantActiveScanOneRequestQuery = "all=true&exclude_status=closed&include_ephemeral=true&include_gates=true&include_infra=true&include_templates=true&limit=7501&sort=priority"

// activeScanLedger is a 450-row ledger of open, in-progress, deferred,
// blocked and closed rows (300 of them active), one closed row a blocker that
// closed with an unsatisfying outcome and an open row that depends on it.
func activeScanLedger() []*beadslib.Issue {
	rows := ledgerRows(450)
	statuses := []beadslib.Status{beadslib.StatusOpen, beadslib.StatusClosed, beadslib.StatusInProgress, beadslib.StatusClosed, beadslib.StatusDeferred, beadslib.StatusBlocked}
	for i, row := range rows {
		row.Status = statuses[i%len(statuses)]
	}
	rows[1].Status = beadslib.StatusClosed
	rows[1].Metadata = json.RawMessage(`{"gc.work_outcome":"blocked"}`)
	rows[0].Status = beadslib.StatusOpen
	rows[0].Dependencies = []*beadslib.Dependency{{IssueID: rows[0].ID, DependsOnID: rows[1].ID, Type: beadslib.DepBlocks}}
	return rows
}

// TestActiveScanPlan: the cache's scan of a library-extension store carries
// the exclusion and the active-scan bound; the census keeps the whole-ledger
// request; a plain List and the kill switch send what they sent; a store whose
// server refused the exclusion sends the cache's scan as the whole-ledger scan.
// A local store's full scan carries the exclusion, named as one or not, unless
// it wants closed rows, and never the bound; its other listings send what they
// sent.
func TestActiveScanPlan(t *testing.T) {
	census := ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true}
	remote := (&recordingListReader{}).store(true)
	local := (&recordingListReader{}).store(false)
	for _, tc := range []struct {
		name     string
		store    *NativeDoltStore
		query    ListQuery
		fullScan bool
		exclude  []string
		limit    int
	}{
		{name: "the cache's scan", store: remote, query: cacheFullScanQuery(), fullScan: true, exclude: []string{"closed"}, limit: nativeListRemoteActiveScanOneReadLimit},
		{name: "an issues-tier scan of active rows", store: remote, query: ListQuery{AllowScan: true}, fullScan: true, exclude: []string{"closed"}, limit: nativeListRemoteActiveScanOneReadLimit},
		{name: "the census", store: remote, query: census, fullScan: true, limit: nativeListRemoteFullScanOneReadLimit},
		{name: "the cache's scan as a plain List", store: remote, query: cacheFullScanQuery()},
		{name: "the cache's scan of a local store", store: local, query: cacheFullScanQuery(), fullScan: true, exclude: []string{"closed"}},
		{name: "a plain List scan of a local store", store: local, query: ListQuery{AllowScan: true}, exclude: []string{"closed"}},
		{name: "the census of a local store", store: local, query: census, fullScan: true},
		{name: "a label on a local store", store: local, query: ListQuery{Label: "gc:session"}},
		{name: "a limited scan of a local store", store: local, query: ListQuery{AllowScan: true, Limit: 3}},
		{name: "a limited active scan", store: remote, query: ListQuery{AllowScan: true, Limit: 3}, fullScan: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, one := tc.store.listPlan(tc.query, nativeListDefaultPushableTypes, tc.fullScan)
			if len(plan) != 1 || !slices.Equal(plan[0].ExcludeStatus, tc.exclude) {
				t.Fatalf("plan = %+v, want one request excluding %v", plan, tc.exclude)
			}
			if one.limit != tc.limit {
				t.Fatalf("one-request limit = %d, want %d", one.limit, tc.limit)
			}
		})
	}
	t.Run("the kill switch", func(t *testing.T) {
		t.Setenv(RemoteListOneReadEnv, "off")
		plan, one := remote.listPlan(cacheFullScanQuery(), nativeListDefaultPushableTypes, true)
		if len(plan[0].ExcludeStatus) != 0 || one.active() {
			t.Fatalf("with %s=off the cache's scan = %+v (%+v), want the request as before: no exclusion, no bound", RemoteListOneReadEnv, plan, one)
		}
	})
	t.Run("a refused exclusion", func(t *testing.T) {
		store := (&recordingListReader{}).store(true)
		store.closedExclusionOff.Store(true)
		plan, one := store.listPlan(cacheFullScanQuery(), nativeListDefaultPushableTypes, true)
		if len(plan[0].ExcludeStatus) != 0 || one.limit != nativeListRemoteFullScanOneReadLimit || one.state != &store.remoteFullScanOneRead {
			t.Fatalf("after a refused exclusion the cache's scan = %+v (%+v), want the whole-ledger scan on the ledger's cool-down", plan, one)
		}
	})
}

// primeOver primes a cache over a library-extension store dialed at f and
// returns the cache and the listings the prime sent.
func primeOver(t *testing.T, f *fakeV0) (*CachingStore, []url.Values) {
	t.Helper()
	store := openFakeV0Store(t, f, true)
	cs := NewCachingStoreForTest(store, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	return cs, f.sentListings()
}

func cachedRows(cs *CachingStore) map[string]Bead {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return maps.Clone(cs.beads)
}

// TestActiveScanFillsTheSameCache: a cache primed through the exclusion holds
// exactly the rows, field for field, a cache primed through the whole-ledger
// scan holds: every active row and no closed one. The closed blocker is in
// neither (readiness vetoes from a closed blocker read it live, or from a row
// a close installed, as before), and reconciling changes nothing.
func TestActiveScanFillsTheSameCache(t *testing.T) {
	rows := activeScanLedger()
	withExclusion, listings := primeOver(t, &fakeV0{rows: rows, advertise: true, filters: true})
	if len(listings) != 1 || listings[0].Encode() != wantActiveScanOneRequestQuery {
		t.Fatalf("the prime sent %v, want the one active-rows request %s", listings, wantActiveScanOneRequestQuery)
	}
	t.Setenv(RemoteListOneReadEnv, "off")
	whole, wholeListings := primeOver(t, &fakeV0{rows: rows, advertise: true, filters: true})
	t.Setenv(RemoteListOneReadEnv, "")
	assertFullScanWalk(t, wholeListings)

	got, want := cachedRows(withExclusion), cachedRows(whole)
	if len(want) == 0 || len(got) != len(want) {
		t.Fatalf("the cache holds %d rows through the exclusion, %d through the whole ledger", len(got), len(want))
	}
	for id, b := range want {
		if b.Status == "closed" {
			t.Fatalf("the whole-ledger cache holds closed row %s; the fixture's premise is wrong", id)
		}
		if !reflect.DeepEqual(got[id], b) {
			t.Fatalf("cached row %s differs:\n through the exclusion %+v\n through the ledger    %+v", id, got[id], b)
		}
	}
	if _, held := got[rows[1].ID]; held {
		t.Fatalf("the closed blocker %s is cached through the exclusion", rows[1].ID)
	}
	withExclusion.ReconcileNowForTest()
	if after := cachedRows(withExclusion); !reflect.DeepEqual(after, got) {
		t.Fatal("a reconcile through the exclusion changed the cache")
	}
}

// TestActiveScanLeavesTheCensusWhole: beside the cache's active-rows request,
// the census of the same store still reads the whole ledger, closed rows
// included, in its own one request.
func TestActiveScanLeavesTheCensusWhole(t *testing.T) {
	rows := activeScanLedger()
	f := &fakeV0{rows: rows, advertise: true, filters: true}
	store := openFakeV0Store(t, f, true)
	if _, err := cacheFullScan(store); err != nil {
		t.Fatalf("the cache's scan: %v", err)
	}
	got, err := censusFullScan(store)
	if err != nil {
		t.Fatalf("census: %v", err)
	}
	if len(got) != len(rows) {
		t.Fatalf("the census returned %d rows, want the whole ledger's %d", len(got), len(rows))
	}
	listings := f.sentListings()
	if len(listings) != 2 || listings[0].Encode() != wantActiveScanOneRequestQuery || listings[1].Encode() != wantFullScanOneRequestQuery {
		t.Fatalf("listings %v, want the cache's active-rows request then the census's whole-ledger request", listings)
	}
}

// TestActiveScanCooldownIsItsOwn: an active set past the bound cools the
// cache's scan down and leaves the census bounded, and a census overflow
// leaves the cache's scan bounded.
func TestActiveScanCooldownIsItsOwn(t *testing.T) {
	bound := nativeListRemoteFullScanOneReadLimit
	t.Run("an overflowing active set", func(t *testing.T) {
		reader := &recordingListReader{rows: ledgerRows(bound + 1)}
		for _, row := range reader.rows {
			row.Status = beadslib.StatusOpen
		}
		store, _ := keyedRemoteStore(t, reader, ledgerKey(t, "active"))
		t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(ledgerKey(t, "active") + "#active") })
		if _, err := cacheFullScan(store); err != nil {
			t.Fatalf("the cache's scan: %v", err)
		}
		n := wantNewLimits(t, reader, 0, []int{bound, 0}, "the overflowing cache scan")
		readFullScan(t, store, bound+1, "the census")
		n = wantNewLimits(t, reader, n, []int{bound, 0}, "the census, after the active set overflowed")
		if _, err := cacheFullScan(store); err != nil {
			t.Fatalf("the next cache scan: %v", err)
		}
		wantNewLimits(t, reader, n, []int{0}, "the next cache scan, inside its cool-down")
	})
	t.Run("an overflowing ledger with few active rows", func(t *testing.T) {
		reader := &recordingListReader{rows: ledgerRows(bound + 1)}
		for i, row := range reader.rows {
			row.Status = beadslib.StatusClosed
			if i < 20 {
				row.Status = beadslib.StatusOpen
			}
		}
		key := ledgerKey(t, "ledger")
		store, _ := keyedRemoteStore(t, reader, key)
		t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(key + "#active") })
		readFullScan(t, store, bound+1, "the overflowing census")
		n := wantNewLimits(t, reader, 0, []int{bound, 0}, "the overflowing census")
		got, err := cacheFullScan(store)
		if err != nil {
			t.Fatalf("the cache's scan: %v", err)
		}
		if len(got) != 20 {
			t.Fatalf("the cache's scan returned %d rows, want the 20 active ones", len(got))
		}
		wantNewLimits(t, reader, n, []int{bound}, "the cache's scan, after the ledger overflowed")
	})
}

// TestActiveScanAgainstAServerWithoutTheExclusion: a server that does not
// advertise issues.list.filters gets the cache's scan without the exclusion:
// the client refuses the excluding request before sending it, the store sends
// the whole-ledger request at once and latches the exclusion off, with one
// warning, and the cache holds the same rows.
func TestActiveScanAgainstAServerWithoutTheExclusion(t *testing.T) {
	rows := activeScanLedger()
	f := &fakeV0{rows: rows, advertise: true}
	store := openFakeV0Store(t, f, true)
	var log bytes.Buffer
	store.logger = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelWarn}))
	cs := NewCachingStoreForTest(store, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if !store.closedExclusionOff.Load() {
		t.Fatal("a refused exclusion did not latch off")
	}
	listings := f.sentListings()
	if len(listings) != 1 || listings[0].Encode() != wantFullScanOneRequestQuery {
		t.Fatalf("the prime sent %v, want the whole-ledger one request alone: the refused one never left", listings)
	}
	if stats, _ := ListRequestStatsOf(store); stats.Requests != 1 || stats.Unkeyed != 1 {
		t.Fatalf("the prime counted %+v, want the one request it sent: the refused one was never issued", stats)
	}
	cs.ReconcileNowForTest()
	if listings := f.sentListings(); len(listings) != 2 || listings[1].Encode() != wantFullScanOneRequestQuery {
		t.Fatalf("the reconcile sent %v, want the whole-ledger request again with no refused attempt", listings)
	}
	if n := strings.Count(log.String(), "does not serve exclude_status"); n != 1 {
		t.Fatalf("the refusal warned %d times, want once:\n%s", n, log.String())
	}
	t.Setenv(RemoteListOneReadEnv, "off")
	whole, _ := primeOver(t, &fakeV0{rows: rows, advertise: true})
	if got, want := cachedRows(cs), cachedRows(whole); !reflect.DeepEqual(got, want) {
		t.Fatal("the cache behind a refused exclusion differs from the whole-ledger cache")
	}
}

// TestActiveScanWalkKeepsTheExclusion: an active set past its bound is walked,
// then and for the cool-down, and every page of either walk still asks for
// active rows only: the walk reads the active set, not the ledger.
func TestActiveScanWalkKeepsTheExclusion(t *testing.T) {
	const bound = 100
	rows := activeScanLedger()
	active := 0
	for _, row := range rows {
		if row.Status != beadslib.StatusClosed {
			active++
		}
	}
	f := &fakeV0{rows: rows, advertise: true, filters: true}
	store := openFakeV0Store(t, f, true)
	store.fullScanOneReadLimitOverride = bound + 1
	for _, when := range []string{"the overflowing cache scan", "the next cache scan, inside the cool-down"} {
		got, err := cacheFullScan(store)
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if len(got) != active {
			t.Fatalf("%s returned %d rows, want the %d active ones", when, len(got), active)
		}
	}
	walkPages := (active + 199) / 200
	listings := f.sentListings()
	if len(listings) != 1+2*walkPages {
		t.Fatalf("the two scans sent %d listings, want the bounded request and two %d-page walks: %v", len(listings), walkPages, listings)
	}
	if got := listings[0].Get("limit"); got != "101" {
		t.Fatalf("the first listing's limit = %q, want the bounded request's 101", got)
	}
	for i, q := range listings {
		if q.Get("exclude_status") != "closed" || q.Get("all") != "true" {
			t.Fatalf("listing %d (%s) does not ask for the active rows alone", i, q.Encode())
		}
	}
}

// TestActiveScanHeadroomIsItsOwn: the cache's scan measures the active set
// against its bound and says so in its own words, at most once per interval;
// the census of the same ledger, inside that interval, still warns for the
// ledger.
func TestActiveScanHeadroomIsItsOwn(t *testing.T) {
	bound, full := nativeListRemoteActiveScanOneReadLimit, nativeListRemoteFullScanOneReadLimit
	for _, tc := range []struct {
		name, want    string
		rows          int
		cache, census []int
	}{
		{name: "near the bound", want: "the active rows near the one-request scan bound", rows: nativeListRemoteFullScanNearRows, cache: []int{bound, bound}, census: []int{full}},
		{name: "past the bound", want: "the active rows are past the one-request scan bound", rows: bound + 1, cache: []int{bound, 0, 0}, census: []int{full, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &recordingListReader{rows: openRows(tc.rows)}
			key := ledgerKey(t, "active")
			store, _ := keyedRemoteStore(t, reader, key)
			t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(key + "#active") })
			log := headroomLog(store)
			for _, when := range []string{"the cache's scan", "the next cache scan, inside the interval"} {
				if _, err := cacheFullScan(store); err != nil {
					t.Fatalf("%s: %v", when, err)
				}
			}
			if n := strings.Count(log.String(), tc.want); n != 1 || headroomWarnings(log) != 0 {
				t.Fatalf("two cache scans of %d active rows logged %q, want one %q warning and none for the ledger", tc.rows, log, tc.want)
			}
			n := wantNewLimits(t, reader, 0, tc.cache, "the cache's scans")
			readFullScan(t, store, tc.rows, "the census")
			wantNewLimits(t, reader, n, tc.census, "the census")
			if strings.Count(log.String(), tc.want) != 1 || headroomWarnings(log) != 1 {
				t.Fatalf("the census inside the cache scan's interval logged %q, want its own warning beside the cache scan's", log)
			}
		})
	}
}
