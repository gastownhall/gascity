package beads

// The raw-open listing on a library-extension (http) store is one request
// (native_list_remote_one_read.go, #10321): the plan, the overflow fallback,
// the kill switch, and the beads http client's own request count against a
// fake /v0 server.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	beadslib "github.com/steveyegge/beads"
	bdhttp "github.com/steveyegge/beads/backend/http"
	"github.com/steveyegge/beads/issueops"
)

// controllerDemandRawOpen is the controller demand pass's live open listing,
// cmd/gc listOpenForControllerDemandLive, call for call. Every test below
// reads through it, so what they pin is what ships.
func controllerDemandRawOpen(store Store) ([]Bead, error) {
	return HandlesFor(store).Live.List(ControllerDemandRawOpenQuery())
}

// demandRawOpenQuery is the query controllerDemandRawOpen hands a store
// without explicit handles (TestControllerDemandRawOpenReachesTheStoreAsTheRawOpenShape).
var demandRawOpenQuery = ListQuery{Status: "open", AllowScan: true, Live: true, TierMode: TierBoth}

// The exact wire queries the beads http client sends for the controller's
// raw-open listing (url.Values.Encode order), as production sends them: the
// one request, and the first page of the walk (its followers add a cursor).
const (
	wantOneRequestQuery = "all=true&include_ephemeral=true&include_gates=true&include_infra=true&include_templates=true&limit=4001&sort=priority&status=open"
	wantWalkPageQuery   = "all=true&include_ephemeral=true&include_gates=true&include_infra=true&include_templates=true&limit=200&status=open"
)

// listQueryRecorder records the ListQuery each List reaches it with.
type listQueryRecorder struct {
	Store
	queries []ListQuery
}

func (s *listQueryRecorder) List(q ListQuery) ([]Bead, error) {
	s.queries = append(s.queries, q)
	return s.Store.List(q)
}

// TestControllerDemandRawOpenReachesTheStoreAsTheRawOpenShape: the production
// call reaches a store without explicit handles (a NativeDoltStore) as
// demandRawOpenQuery, which is the shape the one-request read serves.
func TestControllerDemandRawOpenReachesTheStoreAsTheRawOpenShape(t *testing.T) {
	rec := &listQueryRecorder{Store: NewMemStore()}
	if _, err := controllerDemandRawOpen(rec); err != nil {
		t.Fatalf("controllerDemandRawOpen: %v", err)
	}
	if len(rec.queries) != 1 || !reflect.DeepEqual(rec.queries[0], demandRawOpenQuery) {
		t.Fatalf("the production call reached the store as %+v, want %+v", rec.queries, demandRawOpenQuery)
	}
	if !nativeListRemoteOneReadShape(rec.queries[0]) {
		t.Fatalf("the production query %+v is not the one-request shape", rec.queries[0])
	}
}

// recordingListReader answers as filteringReader does over rows and records
// the limit of every listing it is sent (-1 for none).
type recordingListReader struct {
	rows []*beadslib.Issue
	// hasMoreUnder, when positive, marks a bounded page HasMore and cuts it to
	// that many rows, as a server that caps its own page would.
	hasMoreUnder int
	// failBounded, when set, is the answer to every bounded (limit > 0)
	// listing; failAll, to every listing.
	failBounded error
	failAll     error
	// blockBounded holds every bounded listing until its context ends, and
	// answers with the context's error: a read whose own budget ran out.
	blockBounded bool
	// onBounded, when set, runs as each bounded listing is answered.
	onBounded func()

	mu     sync.Mutex
	limits []int
}

func (r *recordingListReader) list(ctx context.Context, req issueops.ListRequest) (issueops.IssuePage, error) {
	limit := -1
	if req.Limit != nil {
		limit = *req.Limit
	}
	r.mu.Lock()
	r.limits = append(r.limits, limit)
	failBounded, failAll, blockBounded, onBounded := r.failBounded, r.failAll, r.blockBounded, r.onBounded
	r.mu.Unlock()
	if onBounded != nil && limit > 0 {
		onBounded()
	}
	if blockBounded && limit > 0 {
		<-ctx.Done()
		return issueops.IssuePage{}, ctx.Err()
	}
	if failAll != nil {
		return issueops.IssuePage{}, failAll
	}
	if failBounded != nil && limit > 0 {
		return issueops.IssuePage{}, failBounded
	}
	page, err := filteringReader{rows: r.rows}.list(ctx, req)
	if err == nil && r.hasMoreUnder > 0 && limit > 0 && len(page.Items) > r.hasMoreUnder {
		page.Items, page.HasMore = page.Items[:r.hasMoreUnder], true
	}
	return page, err
}

func (r *recordingListReader) sent() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.limits)
}

func (r *recordingListReader) store(remote bool) *NativeDoltStore {
	store := newNativeDoltStoreForTest(&nativeDoltReaderSpy{list: r.list})
	if remote {
		store.markLibraryExtensionStore()
	}
	return store
}

func openRows(n int) []*beadslib.Issue {
	rows := make([]*beadslib.Issue, 0, n)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range n {
		rows = append(rows, &beadslib.Issue{
			ID: fmt.Sprintf("gc-%05d", i), Title: fmt.Sprintf("bead %d", i),
			Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask,
			Priority: i % 4, CreatedAt: base.Add(time.Duration(i%37) * time.Second),
		})
	}
	return rows
}

func planLimits(plan []issueops.ListRequest) []int {
	out := make([]int, 0, len(plan))
	for _, req := range plan {
		if req.Limit == nil {
			out = append(out, -1)
			continue
		}
		out = append(out, *req.Limit)
	}
	return out
}

// TestNativeListRemoteOneReadPlan: on a library-extension store the raw-open
// listing, and only it, carries the one-request limit; a local store sends
// every listing as before, the raw-open one unlimited.
func TestNativeListRemoteOneReadPlan(t *testing.T) {
	remote := (&recordingListReader{}).store(true)
	local := (&recordingListReader{}).store(false)
	one := nativeListRemoteOneReadLimit
	for _, tc := range []struct {
		name   string
		query  ListQuery
		remote []int
	}{
		{name: "the demand pass's raw-open listing", query: demandRawOpenQuery, remote: []int{one}},
		{name: "a raw-open listing of the issues tier", query: ListQuery{Status: "open", AllowScan: true, Live: true}, remote: []int{one}},
		{name: "a folded (non-Live) open", query: ListQuery{Status: "open", AllowScan: true, TierMode: TierBoth}, remote: []int{0}},
		{name: "a raw open narrowed by assignee", query: ListQuery{Status: "open", Assignee: "worker", Live: true}, remote: []int{0}},
		{name: "a raw open narrowed by label", query: ListQuery{Status: "open", Label: "gc:session", Live: true}, remote: []int{0}},
		{name: "a raw open narrowed by type", query: ListQuery{Status: "open", Type: "session", Live: true}, remote: []int{0}},
		{name: "a raw open with metadata", query: ListQuery{Status: "open", Metadata: map[string]string{"gc.routed_to": "x"}, Live: true}, remote: []int{0}},
		{name: "a raw open by ids", query: ListQuery{Status: "open", IDs: []string{"gc-1"}, Live: true}, remote: []int{0}},
		{name: "a raw open under parents", query: ListQuery{Status: "open", ParentIDs: []string{"gc-1"}, AllowScan: true, Live: true}, remote: []int{0}},
		{name: "a raw open with a caller limit", query: ListQuery{Status: "open", AllowScan: true, Live: true, Limit: 5}, remote: []int{0}},
		{name: "a raw open in created order", query: ListQuery{Status: "open", AllowScan: true, Live: true, Sort: SortCreatedAsc}, remote: []int{0}},
		{name: "a live in_progress listing", query: ListQuery{Status: "in_progress", AllowScan: true, Live: true}, remote: []int{0}},
		{name: "a full scan", query: ListQuery{AllowScan: true, IncludeClosed: true, TierMode: TierBoth, Live: true}, remote: []int{0}},
		{name: "plural assignees fan out", query: ListQuery{Status: "open", Assignees: []string{"a", "b"}, Live: true}, remote: []int{0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remotePlan, remoteOne := remote.listPlan(tc.query, nativeListDefaultPushableTypes, false)
			if got := planLimits(remotePlan); !slices.Equal(got, tc.remote) {
				t.Errorf("library-extension plan limits = %v, want %v", got, tc.remote)
			}
			if wantOne := slices.Equal(tc.remote, []int{one}); remoteOne.active() != wantOne {
				t.Errorf("library-extension plan oneRead = %v, want %v", remoteOne.active(), wantOne)
			}
			want := planLimits(nativeListPlan(tc.query, nativeListDefaultPushableTypes))
			localPlan, localOne := local.listPlan(tc.query, nativeListDefaultPushableTypes, false)
			if got := planLimits(localPlan); !slices.Equal(got, want) || localOne.active() {
				t.Errorf("local plan limits = %v (oneRead %v), want NativeListPlan's %v and no one-request read", got, localOne, want)
			}
			for _, l := range want {
				if l == nativeListRemoteOneReadLimit {
					t.Errorf("NativeListPlan itself carries the one-request limit %v; only a library-extension store may", want)
				}
			}
		})
	}
}

// TestNativeDoltStoreListRemoteOneReadSendsOneBoundedRequest: List on a
// library-extension store sends the raw-open listing once, bounded, and
// answers with the same rows in the same order as the unlimited request a
// local store sends.
func TestNativeDoltStoreListRemoteOneReadSendsOneBoundedRequest(t *testing.T) {
	rows := randomPushdownFixture(rand.New(rand.NewSource(20261227)), 120)
	remoteReader := &recordingListReader{rows: rows}
	localReader := &recordingListReader{rows: rows}
	got, err := controllerDemandRawOpen(remoteReader.store(true))
	if err != nil {
		t.Fatalf("remote List: %v", err)
	}
	want, err := controllerDemandRawOpen(localReader.store(false))
	if err != nil {
		t.Fatalf("local List: %v", err)
	}
	if len(want) == 0 {
		t.Fatal("fixture holds no raw-open row; the comparison proves nothing")
	}
	if g, w := beadIDsInOrder(got), beadIDsInOrder(want); !slices.Equal(g, w) {
		t.Fatalf("remote one-request answer\n got  %v\n want %v", g, w)
	}
	if sent := remoteReader.sent(); !slices.Equal(sent, []int{nativeListRemoteOneReadLimit}) {
		t.Fatalf("remote store sent limits %v, want one request at %d", sent, nativeListRemoteOneReadLimit)
	}
	if sent := localReader.sent(); !slices.Equal(sent, []int{0}) {
		t.Fatalf("local store sent limits %v, want one unlimited request", sent)
	}
}

// TestNativeDoltStoreListRemoteOneReadFallsBackOnOverflow: a one-request page
// that holds the whole limit, or that the server marks as having more, is
// never answered from; the listing is sent again unlimited, the walk, and
// every row comes back.
func TestNativeDoltStoreListRemoteOneReadFallsBackOnOverflow(t *testing.T) {
	// The cap is written out: 4,000 open rows are one request, and the
	// 4,001st sends the walk.
	t.Run("4002 rows: the page fills the limit", func(t *testing.T) {
		rows := openRows(4002)
		reader := &recordingListReader{rows: rows}
		store := reader.store(true)
		got, err := controllerDemandRawOpen(store)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(got) != len(rows) {
			t.Fatalf("List returned %d rows of %d: a page cut at the limit was answered from", len(got), len(rows))
		}
		if sent := reader.sent(); !slices.Equal(sent, []int{nativeListRemoteOneReadLimit, 0}) {
			t.Fatalf("sent limits %v, want the bounded request then the unlimited walk", sent)
		}
		stats, _ := ListRequestStatsOf(store)
		if stats.Lists != 1 || stats.Requests != 2 {
			t.Fatalf("stats = %+v, want one List of two requests", stats)
		}
	})
	t.Run("4001 rows, exactly the limit, is still a fallback", func(t *testing.T) {
		rows := openRows(4001)
		reader := &recordingListReader{rows: rows}
		got, err := controllerDemandRawOpen(reader.store(true))
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(got) != len(rows) {
			t.Fatalf("List returned %d rows of %d", len(got), len(rows))
		}
		if sent := reader.sent(); !slices.Equal(sent, []int{nativeListRemoteOneReadLimit, 0}) {
			t.Fatalf("sent limits %v, want the bounded request then the unlimited walk", sent)
		}
	})
	t.Run("the server says it has more", func(t *testing.T) {
		rows := openRows(9)
		reader := &recordingListReader{rows: rows, hasMoreUnder: 4}
		got, err := controllerDemandRawOpen(reader.store(true))
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(got) != len(rows) {
			t.Fatalf("List returned %d rows of %d: a page marked has_more was answered from", len(got), len(rows))
		}
		if sent := reader.sent(); !slices.Equal(sent, []int{nativeListRemoteOneReadLimit, 0}) {
			t.Fatalf("sent limits %v, want the bounded request then the unlimited walk", sent)
		}
	})
	t.Run("4000 rows, one under the limit, are answered from", func(t *testing.T) {
		rows := openRows(4000)
		reader := &recordingListReader{rows: rows}
		got, err := controllerDemandRawOpen(reader.store(true))
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(got) != len(rows) {
			t.Fatalf("List returned %d rows of %d", len(got), len(rows))
		}
		if sent := reader.sent(); !slices.Equal(sent, []int{nativeListRemoteOneReadLimit}) {
			t.Fatalf("sent limits %v, want one bounded request", sent)
		}
	})
}

// TestNativeDoltStoreListRemoteOneReadKillSwitch: GC_REMOTE_LIST_ONE_READ=off
// sends the raw-open listing unlimited again, as before this change; any
// other value leaves the one request on.
func TestNativeDoltStoreListRemoteOneReadKillSwitch(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  []int
	}{
		{value: "off", want: []int{0}},
		{value: " OFF ", want: []int{0}},
		{value: "", want: []int{nativeListRemoteOneReadLimit}},
		{value: "on", want: []int{nativeListRemoteOneReadLimit}},
	} {
		t.Run(fmt.Sprintf("%q", tc.value), func(t *testing.T) {
			t.Setenv(RemoteListOneReadEnv, tc.value)
			reader := &recordingListReader{rows: openRows(5)}
			got, err := controllerDemandRawOpen(reader.store(true))
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(got) != 5 {
				t.Fatalf("List returned %d rows, want 5", len(got))
			}
			if sent := reader.sent(); !slices.Equal(sent, tc.want) {
				t.Fatalf("sent limits %v, want %v", sent, tc.want)
			}
		})
	}
}

// fakeV0 is a /v0 server for the beads http client: the handshake, with or
// without issues.list.sort, and GET /v0/beads/issues over rows. An unsorted
// request pages the created order by an offset cursor, as the hosted server
// pages by keyset; a sorted one answers its limit's worth in one page. It
// records each listing's query.
type fakeV0 struct {
	rows      []*beadslib.Issue
	advertise bool
	// filters advertises issues.list.filters, which exclude_status rides
	// behind; every listing honors exclude_status either way.
	filters bool
	// abortSorted closes the connection mid-response on a sorted listing, as
	// a gateway does past its response cap; refuseSorted answers it with a
	// 503 problem instead.
	abortSorted  bool
	refuseSorted bool
	// intercept, when set, sees every request first, and the request is
	// answered by it alone when it returns true.
	intercept func(w http.ResponseWriter, r *http.Request) bool

	mu       sync.Mutex
	listings []url.Values
}

func (f *fakeV0) serve(w http.ResponseWriter, r *http.Request) {
	if f.intercept != nil && f.intercept(w, r) {
		return
	}
	switch r.URL.Path {
	case "/v0/beads/context":
		caps := []string{"issues.list", "issues.get", "ready.list"}
		if f.advertise {
			caps = append(caps, "issues.list.sort")
		}
		if f.filters {
			caps = append(caps, "issues.list.filters")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"api_version": "v0", "backend": "dolt", "bd_version": "1.4.2",
			"capabilities": caps, "database": "beads", "dolt_mode": "server",
			"project_id": "proj-fake", "schema_version": 7,
		})
	case "/v0/beads/issues":
		f.listIssues(w, r)
	default:
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, `{"status":404,"code":"not_found","detail":"%s"}`, r.URL.Path)
	}
}

func (f *fakeV0) listIssues(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f.mu.Lock()
	f.listings = append(f.listings, q)
	f.mu.Unlock()

	var match []*beadslib.Issue
	for _, issue := range f.rows {
		if status := q.Get("status"); status != "" && string(issue.Status) != status {
			continue
		}
		if slices.Contains(q["exclude_status"], string(issue.Status)) {
			continue
		}
		match = append(match, issue)
	}
	sorted := q.Get("sort") != ""
	if sorted && f.refuseSorted {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"status":503,"code":"unavailable","detail":"the request was not sent and nothing was performed"}`)
		return
	}
	if sorted && f.abortSorted {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "1048576")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"has_more":false,"items":[`)
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
		return
	}
	if sorted {
		sort.SliceStable(match, func(i, j int) bool { return readerOrderLess(match[i], match[j], issueops.ListRequest{}) })
	} else {
		sort.SliceStable(match, func(i, j int) bool {
			return readerOrderLess(match[i], match[j], issueops.ListRequest{SortBy: "created"})
		})
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset := 0
	if c := q.Get("cursor"); c != "" {
		offset, _ = strconv.Atoi(c)
	}
	end := len(match)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	page := map[string]any{"has_more": end < len(match)}
	items := make([]issueops.IssueWithCounts, 0, end-offset)
	for _, issue := range match[offset:end] {
		items = append(items, issueops.IssueWithCounts{Issue: cloneNativeIssueForTest(issue)})
	}
	page["items"] = items
	if end < len(match) && !sorted {
		page["next_cursor"] = strconv.Itoa(end)
	}
	_ = json.NewEncoder(w).Encode(page)
}

func (f *fakeV0) sentListings() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.listings)
}

// openFakeV0Store opens a NativeDoltStore over the real beads http client
// dialed at a fakeV0, marked as a library-extension store when remote is set.
func openFakeV0Store(t *testing.T, f *fakeV0, remote bool) *NativeDoltStore {
	t.Helper()
	return openFakeV0StoreWith(t, f, remote, bdhttp.Options{})
}

// openFakeV0StoreWith is openFakeV0Store dialing with opts.
func openFakeV0StoreWith(t *testing.T, f *fakeV0, remote bool, opts bdhttp.Options) *NativeDoltStore {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	base, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	storage, err := bdhttp.Open(context.Background(), bdhttp.Target{BaseURL: base}, opts)
	if err != nil {
		t.Fatalf("bdhttp.Open: %v", err)
	}
	t.Cleanup(func() { _ = storage.Close() })
	// A reopen hook, as production installs one (cmd/gc), so withReadRetry
	// retries transient failures here as it does in a controller.
	reopen := WithNativeReopen(func(ctx context.Context) (NativeStorage, error) {
		return bdhttp.Open(ctx, bdhttp.Target{BaseURL: base}, opts)
	})
	store := newNativeDoltStoreForTest(storage, reopen)
	if remote {
		store.markLibraryExtensionStore()
	}
	return store
}

// TestNativeDoltStoreRemoteOneReadOverTheHTTPClient drives the real beads http
// client against a fake /v0 server: a library-extension store's raw-open
// listing is ONE GET /v0/beads/issues (status=open, sort=priority,
// limit=4001) when the server advertises issues.list.sort, and the 200-row
// walk when it does not, which is what every listing cost before; a store not
// marked as a library extension walks either way, as does the kill switch. All four answer the same
// rows in the same order.
func TestNativeDoltStoreRemoteOneReadOverTheHTTPClient(t *testing.T) {
	rows := openRows(450)
	for i := 0; i < 450; i += 5 {
		rows[i].Status = beadslib.StatusClosed // a closed row the status filter leaves out
	}
	wantOpen := 450 - 90
	walkPages := (wantOpen + 199) / 200

	type outcome struct {
		ids      []string
		listings []url.Values
	}
	run := func(t *testing.T, advertise, remote bool) outcome {
		t.Helper()
		f := &fakeV0{rows: rows, advertise: advertise}
		got, err := controllerDemandRawOpen(openFakeV0Store(t, f, remote))
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(got) != wantOpen {
			t.Fatalf("List returned %d rows, want the %d open ones", len(got), wantOpen)
		}
		return outcome{ids: beadIDsInOrder(got), listings: f.sentListings()}
	}

	one := run(t, true, true)
	if len(one.listings) != 1 {
		t.Fatalf("an advertising server got %d listing requests, want ONE: %v", len(one.listings), one.listings)
	}
	if got := one.listings[0].Encode(); got != wantOneRequestQuery {
		t.Fatalf("the one request = %s\nwant production's %s", got, wantOneRequestQuery)
	}

	walk := run(t, false, true)
	if len(walk.listings) != walkPages {
		t.Fatalf("a server without issues.list.sort got %d listing requests, want the %d-page walk", len(walk.listings), walkPages)
	}
	assertWalk(t, walk.listings)

	local := run(t, true, false)
	if len(local.listings) != walkPages {
		t.Fatalf("a store that is not a library extension sent %d listing requests, want today's %d-page walk", len(local.listings), walkPages)
	}
	assertWalk(t, local.listings)

	if !slices.Equal(one.ids, walk.ids) || !slices.Equal(one.ids, local.ids) {
		t.Fatalf("the answers differ:\n one  %v\n walk %v\n local %v", head(one.ids), head(walk.ids), head(local.ids))
	}

	t.Run("kill switch", func(t *testing.T) {
		t.Setenv(RemoteListOneReadEnv, "off")
		off := run(t, true, true)
		if len(off.listings) != walkPages {
			t.Fatalf("with %s=off an advertising server got %d listing requests, want the %d-page walk", RemoteListOneReadEnv, len(off.listings), walkPages)
		}
		assertWalk(t, off.listings)
		if !slices.Equal(off.ids, one.ids) {
			t.Fatal("the kill switch changed the answer")
		}
	})
}

// assertWalk checks listings are the client's 200-row walk exactly as
// production sends it: the first page with no cursor, each follower the same
// query plus the cursor the previous page returned.
func assertWalk(t *testing.T, listings []url.Values) {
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
		if got := rest.Encode(); got != wantWalkPageQuery {
			t.Fatalf("walk page %d = %s\nwant production's %s (plus a cursor after the first)", i, got, wantWalkPageQuery)
		}
	}
}

func head(ids []string) string {
	if len(ids) > 8 {
		ids = ids[:8]
	}
	return strings.Join(ids, ",") + ",..."
}

// The demand pass's raw-open read budget on an http work store (#10321).
//
// On a hosted http bead store whose sorted-list path is disabled, every
// listing request re-reads the whole open set and cuts its page by cursor, so
// the 200-row walk the beads http client runs for an unlimited listing costs
// one full open-set read per page: about eleven per demand pass on a city with
// ~2,200 open rows. fakeV0 models that cost one-for-one: each listing request
// it answers is one open-set read.
//
// TestControllerDemandRawOpenReadBudgetOnAnHTTPStore pins the pass's
// raw-open read, through both Live handles a controller holds (a bare store
// and a CachingStore's backing), at ONE request and one open-set read against
// a server that advertises issues.list.sort. The control runs the same read
// with the kill switch off and must cost the walk, so the budget is a property
// of the change and not of the fixture.
func TestControllerDemandRawOpenReadBudgetOnAnHTTPStore(t *testing.T) {
	const open = 2200 // maintainer-city's order of magnitude
	walk := (open + 199) / 200
	rows := openRows(open)

	readThrough := func(t *testing.T, cached bool) int {
		t.Helper()
		f := &fakeV0{rows: rows, advertise: true}
		var store Store = openFakeV0Store(t, f, true)
		if cached {
			store = NewCachingStoreForTest(store, nil)
		}
		got, err := controllerDemandRawOpen(store)
		if err != nil {
			t.Fatalf("raw-open List: %v", err)
		}
		if len(got) != open {
			t.Fatalf("raw-open List returned %d rows, want %d", len(got), open)
		}
		return len(f.sentListings())
	}

	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("caching_store=%v", cached), func(t *testing.T) {
			if reads := readThrough(t, cached); reads != 1 {
				t.Fatalf("one demand pass's raw-open read cost %d gateway listing requests (= full open-set reads on a cell with the sorted path disabled), want 1; the walk costs %d", reads, walk)
			}
			t.Setenv(RemoteListOneReadEnv, "off")
			if reads := readThrough(t, cached); reads != walk {
				t.Fatalf("control: with %s=off the read cost %d requests, want the %d-page walk", RemoteListOneReadEnv, reads, walk)
			}
		})
	}
}

// oneReadClock is a settable clock for the one-request cool-down.
type oneReadClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *oneReadClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *oneReadClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// clockedRemoteStore is a library-extension store over reader whose
// cool-down runs on a fake clock.
// clockedRemoteStore is a library-extension store over reader whose
// cool-down runs on a fake clock, with a reopen hook as production installs
// one (cmd/gc), so withReadRetry retries a transient failure here as it does
// in a controller rather than returning it on the first pass.
func clockedRemoteStore(reader *recordingListReader) (*NativeDoltStore, *oneReadClock) {
	clk := &oneReadClock{now: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)}
	open := func() NativeStorage { return closableReaderSpy{&nativeDoltReaderSpy{list: reader.list}} }
	store := newNativeDoltStoreForTest(open(), WithNativeReopen(func(context.Context) (NativeStorage, error) {
		return open(), nil
	}))
	store.markLibraryExtensionStore()
	store.remoteOneRead.now = clk.Now
	return store, clk
}

// wantNewLimits checks the limits reader was sent since it last had from
// sent, and returns the new total.
func wantNewLimits(t *testing.T, reader *recordingListReader, from int, want []int, when string) int {
	t.Helper()
	sent := reader.sent()
	if got := sent[from:]; !slices.Equal(got, want) {
		t.Fatalf("%s: sent limits %v, want %v", when, got, want)
	}
	return len(sent)
}

func readAll(t *testing.T, store *NativeDoltStore, want int, when string) {
	t.Helper()
	got, err := controllerDemandRawOpen(store)
	if err != nil {
		t.Fatalf("%s: %v", when, err)
	}
	if len(got) != want {
		t.Fatalf("%s: returned %d rows, want %d", when, len(got), want)
	}
}

// TestNativeDoltStoreListRemoteOneReadCooldownAfterOverflow: a store whose
// open set overflows the bound walks directly, with no bounded attempt, for
// the cool-down, so it never pays the bounded read plus the walk on every
// pass; after the cool-down it tries the bound again, and gets the one
// request back once its open set fits. The kill switch still wins.
func TestNativeDoltStoreListRemoteOneReadCooldownAfterOverflow(t *testing.T) {
	reader := &recordingListReader{rows: openRows(4002)}
	store, clk := clockedRemoteStore(reader)
	one := nativeListRemoteOneReadLimit

	readAll(t, store, 4002, "first read")
	n := wantNewLimits(t, reader, 0, []int{one, 0}, "the overflowing read")

	clk.advance(time.Minute)
	readAll(t, store, 4002, "a read inside the cool-down")
	n = wantNewLimits(t, reader, n, []int{0}, "a read inside the cool-down")

	clk.advance(nativeListRemoteOneReadCooldown - time.Minute - time.Second)
	readAll(t, store, 4002, "the last read inside the cool-down")
	n = wantNewLimits(t, reader, n, []int{0}, "the last read inside the cool-down")

	clk.advance(time.Second)
	readAll(t, store, 4002, "the first read after the cool-down")
	n = wantNewLimits(t, reader, n, []int{one, 0}, "the first read after the cool-down (still overflowing)")

	reader.rows = openRows(30)
	clk.advance(nativeListRemoteOneReadCooldown)
	readAll(t, store, 30, "a read after the open set shrank")
	n = wantNewLimits(t, reader, n, []int{one}, "a read after the open set shrank")
	readAll(t, store, 30, "the next read")
	n = wantNewLimits(t, reader, n, []int{one}, "the next read")

	t.Setenv(RemoteListOneReadEnv, "off")
	readAll(t, store, 30, "a read with the kill switch off")
	wantNewLimits(t, reader, n, []int{0}, "a read with the kill switch off")
}

// TestNativeDoltStoreListRemoteOneReadKillSwitchWinsInsideACooldown: with the
// kill switch off nothing is bounded, cool-down or not, and turning it back
// on inside a cool-down keeps walking until the cool-down ends.
func TestNativeDoltStoreListRemoteOneReadKillSwitchWinsInsideACooldown(t *testing.T) {
	reader := &recordingListReader{rows: openRows(4002)}
	store, clk := clockedRemoteStore(reader)
	readAll(t, store, 4002, "overflowing read")
	n := wantNewLimits(t, reader, 0, []int{nativeListRemoteOneReadLimit, 0}, "the overflowing read")
	t.Setenv(RemoteListOneReadEnv, "off")
	clk.advance(2 * nativeListRemoteOneReadCooldown)
	readAll(t, store, 4002, "kill switch off, past the cool-down")
	wantNewLimits(t, reader, n, []int{0}, "kill switch off, past the cool-down")
}

// TestNativeDoltStoreListRemoteOneReadCoolsDownAfterAFailureThatIsNotARefusal:
// a bounded request that fails without a server-described refusal (a
// transport error, a body cut mid-stream past the gateway's response cap, the
// client's own size refusal, a timeout) returns its error with no walk in that
// call, retries included, and starts the cool-down, so the store's next read
// walks directly with no bounded attempt; after the cool-down the bound is
// tried again.
func TestNativeDoltStoreListRemoteOneReadCoolsDownAfterAFailureThatIsNotARefusal(t *testing.T) {
	for name, failure := range map[string]error{
		"transport error":     &url.Error{Op: "Get", URL: "https://beads.example.test/v0/beads/issues", Err: errors.New("connection reset by peer")},
		"body cut mid-stream": fmt.Errorf("listIssues: reading response body: %w", io.ErrUnexpectedEOF),
		"mid-body tcp reset":  fmt.Errorf("listIssues: reading response body: %w", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}),
		"client size refusal": errors.New("listIssues: response body exceeds 33554432 bytes"),
		"timeout":             fmt.Errorf("listIssues: %w", context.DeadlineExceeded),
	} {
		t.Run(name, func(t *testing.T) {
			reader := &recordingListReader{rows: openRows(25), failBounded: failure}
			store, clk := clockedRemoteStore(reader)
			store.readRetryBudgetOverride = 2 * time.Second
			_, err := controllerDemandRawOpen(store)
			if err == nil {
				t.Fatal("a failed bounded read returned no error")
			}
			if !errors.Is(err, failure) || err.Error() != failure.Error() {
				t.Fatalf("List error = %q, want the request's own failure %q, unchanged in text and chain", err, failure)
			}
			// Exactly one send: no walk in the call, and no re-send by gc's
			// read retry (the beads client makes its own; this reader is
			// below it), though the store has a reopen hook.
			if sent := reader.sent(); !slices.Equal(sent, []int{nativeListRemoteOneReadLimit}) {
				t.Fatalf("sent limits %v in the failed call, want the one bounded request alone", sent)
			}
			sent := reader.sent()
			if !store.remoteOneRead.coolingDown() {
				t.Fatal("the failure did not start the cool-down")
			}
			n := len(sent)
			clk.advance(time.Minute)
			readAll(t, store, 25, "the next read")
			n = wantNewLimits(t, reader, n, []int{0}, "the next read, inside the cool-down")
			reader.mu.Lock()
			reader.failBounded = nil
			reader.mu.Unlock()
			clk.advance(nativeListRemoteOneReadCooldown)
			readAll(t, store, 25, "a read after the cool-down")
			wantNewLimits(t, reader, n, []int{nativeListRemoteOneReadLimit}, "a read after the cool-down")
		})
	}
}

// TestNativeDoltStoreListRemoteOneReadReturnsAServerRefusal: a bounded request
// the server refuses with a described problem fails as it does today, with no
// walk in that call. A refusal of the request's shape (400, 422, 501) starts
// the cool-down, so the next read walks; a 429 or another 5xx (500, 503) is
// the server refusing the read and starts nothing, so the next read is
// bounded again.
func TestNativeDoltStoreListRemoteOneReadReturnsAServerRefusal(t *testing.T) {
	for _, tc := range []struct {
		status   int
		code     string
		err      error
		coolDown bool
	}{
		{status: http.StatusBadRequest, code: "invalid_argument", err: bdhttp.ErrBadRequest, coolDown: true},
		{status: http.StatusUnprocessableEntity, code: "invalid_value", err: bdhttp.ErrBadRequest, coolDown: true},
		{status: http.StatusNotImplemented, code: "not_implemented", err: bdhttp.ErrServerFault, coolDown: true},
		{status: http.StatusTooManyRequests, code: "rate_limited", err: bdhttp.ErrBadRequest},
		{status: http.StatusInternalServerError, code: "internal", err: bdhttp.ErrServerFault},
		{status: http.StatusServiceUnavailable, code: "unavailable", err: bdhttp.ErrBusy},
	} {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			refusal := fmt.Errorf("listIssues: %w", &bdhttp.ProblemError{
				Op: "listIssues", ServerURL: "https://beads.example.test", Status: tc.status, Code: tc.code, Err: tc.err,
			})
			reader := &recordingListReader{rows: openRows(25), failBounded: refusal}
			store, clk := clockedRemoteStore(reader)
			store.readRetryBudgetOverride = 100 * time.Millisecond
			_, err := controllerDemandRawOpen(store)
			var prob *bdhttp.ProblemError
			if !errors.As(err, &prob) || prob.Status != tc.status {
				t.Fatalf("List error = %v, want the %d ProblemError", err, tc.status)
			}
			sent := reader.sent()
			for _, limit := range sent {
				if limit != nativeListRemoteOneReadLimit {
					t.Fatalf("sent limits %v: a server refusal was answered by the walk", sent)
				}
			}
			if got := store.remoteOneRead.coolingDown(); got != tc.coolDown {
				t.Fatalf("after a %d the store's cool-down is %v, want %v", tc.status, got, tc.coolDown)
			}
			if tc.coolDown && len(sent) != 1 {
				t.Fatalf("sent limits %v: a shape refusal was re-sent in the call", sent)
			}
			reader.mu.Lock()
			reader.failBounded = nil
			reader.mu.Unlock()
			clk.advance(time.Second)
			n := len(sent)
			readAll(t, store, 25, "the next read")
			want := []int{nativeListRemoteOneReadLimit}
			if tc.coolDown {
				want = []int{0}
			}
			wantNewLimits(t, reader, n, want, "the next read")
		})
	}
}

// TestNativeDoltStoreListLocalErrorUnchanged: a store that is not a library
// extension sends its raw-open listing unlimited and returns its error as
// before, with no bounded attempt and no second request of its own.
func TestNativeDoltStoreListLocalErrorUnchanged(t *testing.T) {
	boom := errors.New("dolt: table issues is locked")
	reader := &recordingListReader{rows: openRows(5), failAll: boom}
	store := reader.store(false)
	store.readRetryBudgetOverride = 50 * time.Millisecond
	_, err := controllerDemandRawOpen(store)
	if !errors.Is(err, boom) {
		t.Fatalf("List error = %v, want the store's own %v", err, boom)
	}
	for _, limit := range reader.sent() {
		if limit != 0 {
			t.Fatalf("a local store sent limits %v, want only unlimited requests", reader.sent())
		}
	}
	if store.remoteOneRead.coolingDown() {
		t.Fatal("a local store started the one-request cool-down")
	}
}

// TestNativeDoltStoreRemoteOneReadOverTheHTTPClientFailures drives the
// failure rule through the real beads http client. A gateway that aborts the
// one request's response (its response cap) reaches gc as a transport error,
// not a described refusal: the List fails with no walk, and the store's next
// read walks. A 503 problem on the one request reaches gc as a
// *bdhttp.ProblemError: the List fails with no walk and no cool-down.
func TestNativeDoltStoreRemoteOneReadOverTheHTTPClientFailures(t *testing.T) {
	rows := openRows(450)
	walkPages := (450 + 199) / 200

	t.Run("aborted response", func(t *testing.T) {
		f := &fakeV0{rows: rows, advertise: true, abortSorted: true}
		store := openFakeV0Store(t, f, true)
		store.readRetryBudgetOverride = 3 * time.Second
		_, err := controllerDemandRawOpen(store)
		var prob *bdhttp.ProblemError
		if err == nil || errors.As(err, &prob) {
			t.Fatalf("List over an aborted one-request response = %v, want a failure that is not a ProblemError", err)
		}
		first := f.sentListings()
		// The beads client re-sends an idempotent read whose response broke
		// off (its own transport retry), and the store's read retry may send
		// it again; every send is the one request.
		if len(first) == 0 || len(first) > 2 {
			t.Fatalf("the failed call sent %d listings, want the beads client's own one or two sends and no re-send by gc", len(first))
		}
		for i, q := range first {
			if q.Encode() != wantOneRequestQuery {
				t.Fatalf("listing %d = %s: the aborted one request was answered by the walk in the same call", i, q.Encode())
			}
		}
		t.Logf("the aborted one request was sent %d time(s): %v", len(first), err)
		if !store.remoteOneRead.coolingDown() {
			t.Fatal("an aborted one-request response did not start the cool-down")
		}
		got, err := controllerDemandRawOpen(store)
		if err != nil {
			t.Fatalf("the next List, inside the cool-down: %v", err)
		}
		if len(got) != 450 {
			t.Fatalf("the next List returned %d rows, want 450", len(got))
		}
		next := f.sentListings()[len(first):]
		if len(next) != walkPages {
			t.Fatalf("the next List sent %d listings, want the %d-page walk and no bounded attempt", len(next), walkPages)
		}
		assertWalk(t, next)
	})

	t.Run("503 problem", func(t *testing.T) {
		f := &fakeV0{rows: rows, advertise: true, refuseSorted: true}
		store := openFakeV0Store(t, f, true)
		store.readRetryBudgetOverride = 100 * time.Millisecond
		_, err := controllerDemandRawOpen(store)
		var prob *bdhttp.ProblemError
		if !errors.As(err, &prob) || prob.Status != http.StatusServiceUnavailable {
			t.Fatalf("List over a refused one request = %v, want the 503 ProblemError", err)
		}
		for i, q := range f.sentListings() {
			if q.Encode() != wantOneRequestQuery {
				t.Fatalf("listing %d = %s: a server refusal was answered by the walk", i, q.Encode())
			}
		}
		if store.remoteOneRead.coolingDown() {
			t.Fatal("a server refusal started the cool-down")
		}
	})
}

// TestNativeDoltStoreListRemoteOneReadOwnContextExpiryStartsNoCooldown: a
// bounded request cut off by the read's own context (the read budget, or a
// caller's cancellation) says nothing about the request, so it fails the read
// with no walk and starts no cool-down; the next read is bounded again.
func TestNativeDoltStoreListRemoteOneReadOwnContextExpiryStartsNoCooldown(t *testing.T) {
	reader := &recordingListReader{rows: openRows(25), blockBounded: true}
	store, clk := clockedRemoteStore(reader)
	store.readRetryBudgetOverride = 50 * time.Millisecond
	if _, err := controllerDemandRawOpen(store); err == nil {
		t.Fatal("a read whose budget ran out returned no error")
	}
	for _, limit := range reader.sent() {
		if limit != nativeListRemoteOneReadLimit {
			t.Fatalf("sent limits %v: the expired bounded read was answered by the walk", reader.sent())
		}
	}
	if store.remoteOneRead.coolingDown() {
		t.Fatal("the read's own context expiry started the cool-down")
	}
	reader.mu.Lock()
	reader.blockBounded = false
	reader.mu.Unlock()
	clk.advance(time.Second)
	n := len(reader.sent())
	readAll(t, store, 25, "the next read")
	wantNewLimits(t, reader, n, []int{nativeListRemoteOneReadLimit}, "the next read")
}

// TestNativeDoltStoreListRemoteOneReadConcurrentListsAcrossAnOverflow: List
// runs concurrently (the demand pass, route recovery, the orphan sweep, doctor
// checks, cache fallbacks). Concurrent raw-open listings of a store whose open
// set overflows the bound each return every row, each sends either the
// bounded request and the walk or the walk alone, and the store ends in its
// cool-down. Run it under the race detector.
func TestNativeDoltStoreListRemoteOneReadConcurrentListsAcrossAnOverflow(t *testing.T) {
	const workers, reads = 8, 5
	reader := &recordingListReader{rows: openRows(4002)}
	store, _ := clockedRemoteStore(reader)
	var wg sync.WaitGroup
	errs := make(chan error, workers*reads)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range reads {
				got, err := controllerDemandRawOpen(store)
				if err == nil && len(got) != 4002 {
					err = fmt.Errorf("returned %d rows, want 4002", len(got))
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
		t.Fatalf("a concurrent List: %v", err)
	}
	if !store.remoteOneRead.coolingDown() {
		t.Fatal("the store is not in its cool-down after overflowing reads")
	}
	bounded, unlimited := 0, 0
	for _, limit := range reader.sent() {
		switch limit {
		case nativeListRemoteOneReadLimit:
			bounded++
		case 0:
			unlimited++
		default:
			t.Fatalf("unexpected limit %d", limit)
		}
	}
	if unlimited != workers*reads || bounded < 1 || bounded > workers {
		t.Fatalf("%d bounded and %d unlimited requests for %d Lists: want one walk per List and at most one bounded attempt per worker before the cool-down", bounded, unlimited, workers*reads)
	}
}

// TestNativeDoltStoreListRemoteOneReadDialFailureStartsNoCooldown: a dial
// failure sent nothing and says nothing about the response's size. It is
// retried as before (the store has a reopen hook), every send in the call is
// the bounded request, and it starts no cool-down.
func TestNativeDoltStoreListRemoteOneReadDialFailureStartsNoCooldown(t *testing.T) {
	dial := fmt.Errorf("listIssues: TCP connection refused: %w", &net.OpError{
		Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused"),
	})
	reader := &recordingListReader{rows: openRows(25), failBounded: dial}
	store, clk := clockedRemoteStore(reader)
	store.readRetryBudgetOverride = 300 * time.Millisecond
	if _, err := controllerDemandRawOpen(store); err == nil {
		t.Fatal("a dial failure returned no error")
	}
	sent := reader.sent()
	for _, limit := range sent {
		if limit != nativeListRemoteOneReadLimit {
			t.Fatalf("sent limits %v: a dial failure was answered by the walk", sent)
		}
	}
	if len(sent) < 2 {
		t.Fatalf("sent limits %v: a dial failure under a reopen hook should be retried as before", sent)
	}
	if store.remoteOneRead.coolingDown() {
		t.Fatal("a dial failure started the cool-down")
	}
	reader.mu.Lock()
	reader.failBounded = nil
	reader.mu.Unlock()
	clk.advance(time.Second)
	n := len(reader.sent())
	readAll(t, store, 25, "the next read")
	wantNewLimits(t, reader, n, []int{nativeListRemoteOneReadLimit}, "the next read")
}

// TestNativeDoltStoreListRemoteOneReadWholePageClearsTheCooldown: a bounded
// page that comes back whole clears a cool-down another List started while it
// was in flight, so a store whose bounded read works is not held on the walk.
func TestNativeDoltStoreListRemoteOneReadWholePageClearsTheCooldown(t *testing.T) {
	reader := &recordingListReader{rows: openRows(25)}
	store, clk := clockedRemoteStore(reader)
	reader.onBounded = store.remoteOneRead.startCooldown // a concurrent List's failure
	readAll(t, store, 25, "the bounded read")
	n := wantNewLimits(t, reader, 0, []int{nativeListRemoteOneReadLimit}, "the bounded read")
	if store.remoteOneRead.coolingDown() {
		t.Fatal("a whole bounded page left the cool-down set")
	}
	reader.mu.Lock()
	reader.onBounded = nil
	reader.mu.Unlock()
	clk.advance(time.Second)
	readAll(t, store, 25, "the next read")
	wantNewLimits(t, reader, n, []int{nativeListRemoteOneReadLimit}, "the next read")
}

// TestNativeDoltStoreListRemoteOneReadRetryKeepsTheCallsPlan: a List call is
// planned once. Its bounded request fails retryably (a dial failure, which
// starts nothing) while a concurrent List starts the cool-down; withReadRetry
// re-sends, under a production-style reopen hook, the request the call was
// planned with, so every send in the call is the bounded request and the
// call never walks after a failure. Its whole page then clears the cool-down.
func TestNativeDoltStoreListRemoteOneReadRetryKeepsTheCallsPlan(t *testing.T) {
	reader := &recordingListReader{rows: openRows(25)}
	clk := &oneReadClock{now: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)}
	var store *NativeDoltStore
	var once sync.Once
	list := func(ctx context.Context, req issueops.ListRequest) (issueops.IssuePage, error) {
		page, err := reader.list(ctx, req)
		if req.Limit != nil && *req.Limit > 0 {
			failNow := false
			once.Do(func() { failNow = true })
			if failNow {
				store.remoteOneRead.startCooldown() // a concurrent List's failure
				return issueops.IssuePage{}, fmt.Errorf("listIssues: %w", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")})
			}
		}
		return page, err
	}
	open := func() NativeStorage { return closableReaderSpy{&nativeDoltReaderSpy{list: list}} }
	store = newNativeDoltStoreForTest(open(), WithNativeReopen(func(context.Context) (NativeStorage, error) { return open(), nil }))
	store.markLibraryExtensionStore()
	store.remoteOneRead.now = clk.Now

	readAll(t, store, 25, "the retried call")
	sent := reader.sent()
	if len(sent) < 2 {
		t.Fatalf("sent limits %v: the dial failure was not retried; the test proves nothing", sent)
	}
	for _, limit := range sent {
		if limit != nativeListRemoteOneReadLimit {
			t.Fatalf("sent limits %v: a retry inside the call re-planned and walked", sent)
		}
	}
	if store.remoteOneRead.coolingDown() {
		t.Fatal("the call's whole bounded page left the cool-down set")
	}
}
