package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	beadslib "github.com/steveyegge/beads"
	beadsbackend "github.com/steveyegge/beads/backend"
	bdhttp "github.com/steveyegge/beads/backend/http"
	"github.com/steveyegge/beads/issueops"
)

// The containment census over a hosted (http) work store read in one request
// (internal/beads native_list_remote_one_read.go). When the one request's
// first attempt is abandoned, the beads http client sends it once more on
// another connection, and the census answers from that retry: the same
// verdict as the census of the same rows read any other way, a serving lease
// that is not recheck_failing, and gc's own accounting counts one request.

// oneReadV0Transport is an in-memory /v0 server for the beads http client: the
// handshake, advertising issues.list.sort, and GET /v0/beads/issues over
// items. The first attempt of every other sorted listing (the first, the
// third, ...) is dropped as a reset connection, so each census's one request
// is answered by the client's own retry.
type oneReadV0Transport struct {
	items []issueops.IssueWithCounts

	mu       sync.Mutex
	sorted   int // sorted listings that arrived
	dropped  int // of those, the attempts dropped
	answered []url.Values
}

func (f *oneReadV0Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	switch r.URL.Path {
	case "/v0/beads/context":
		return oneReadV0JSON(r, http.StatusOK, map[string]any{
			"api_version": "v0", "backend": "dolt", "bd_version": "1.5.0",
			"capabilities": []string{"issues.list", "issues.get", "ready.list", "issues.list.sort"},
			"database":     "beads", "dolt_mode": "server", "project_id": "proj-one-read", "schema_version": 7,
		})
	case "/v0/beads/issues":
	default:
		return oneReadV0JSON(r, http.StatusNotFound, map[string]any{"status": 404, "code": "not_found", "detail": r.URL.Path})
	}
	q := r.URL.Query()
	f.mu.Lock()
	if q.Get("sort") != "" {
		f.sorted++
		if f.sorted%2 == 1 {
			f.dropped++
			f.mu.Unlock()
			return nil, io.ErrUnexpectedEOF
		}
	}
	f.answered = append(f.answered, q)
	f.mu.Unlock()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("cursor"))
	end := len(f.items)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	page := map[string]any{"items": f.items[offset:end], "has_more": end < len(f.items)}
	if end < len(f.items) && q.Get("sort") == "" {
		page["next_cursor"] = strconv.Itoa(end)
	}
	return oneReadV0JSON(r, http.StatusOK, page)
}

func oneReadV0JSON(r *http.Request, status int, body any) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	contentType := "application/json"
	if status >= 400 {
		contentType = "application/problem+json"
	}
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(bytes.NewReader(raw)),
		ContentLength: int64(len(raw)), Request: r,
	}, nil
}

func (f *oneReadV0Transport) counts() (sorted, dropped int, answered []url.Values) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sorted, f.dropped, slices.Clone(f.answered)
}

// oneReadWireItems is the work store's rows as the v0 wire lists them.
func oneReadWireItems(t *testing.T, rows []beads.Bead) []issueops.IssueWithCounts {
	t.Helper()
	items := make([]issueops.IssueWithCounts, 0, len(rows))
	for _, b := range rows {
		issue := &beadslib.Issue{
			ID: b.ID, Title: b.Title, IssueType: beadslib.IssueType(b.Type), Status: beadslib.Status(b.Status),
			Assignee: b.Assignee, Labels: b.Labels, Ephemeral: b.Ephemeral, CreatedAt: b.CreatedAt,
		}
		if len(b.Metadata) > 0 {
			raw, err := json.Marshal(b.Metadata)
			if err != nil {
				t.Fatal(err)
			}
			issue.Metadata = raw
		}
		items = append(items, issueops.IssueWithCounts{Issue: issue})
	}
	return items
}

// TestContainmentCensusOverAnAbandonedOneRequestAttempt: the census, as a
// one-shot runs it and as the controller's strand recheck runs it, of an http
// work store whose one full-scan request loses its first attempt. Each census
// opens its own store, as production does; the client retries the request
// once, the census answers from that retry with the verdict the same rows give
// when read from a plain store, the controller publishes a serving lease that
// is not recheck_failing and that a one-shot accepts over the wire, nothing
// walks, and each census store counts one listing request.
func TestContainmentCensusOverAnAbandonedOneRequestAttempt(t *testing.T) {
	if !beadsbackend.Registered("http") {
		t.Cleanup(func() { beadsbackend.Deregister("http") })
	}
	registerHTTPBackend()

	cityPath, _, source, target := convergedInfraCity(t)
	rows, err := source.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("listing the work store: %v", err)
	}
	for i := 0; i < 40; i++ { // ordinary work beside the infrastructure rows
		b, err := source.Create(beads.Bead{Title: "work " + strconv.Itoa(i), Type: "task"})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		rows = append(rows, b)
	}
	want := confirmInfraContainment(cityPath, target, "gc test", io.Discard)
	if want.Fault != nil || want.Outcome != infraMigrationConverged {
		t.Fatalf("fixture: the census of the plain work store = %v (%v), want converged", want.Outcome, want.Fault)
	}

	scope := t.TempDir()
	if err := os.MkdirAll(filepath.Join(scope, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"metadata.json":    `{"database":"dolt","backend":"http","dolt_database":"gascity","project_id":"proj-one-read"}`,
		"http_target.json": `{"url":"http://127.0.0.1:1","expect_project_id":"proj-one-read","api":"v0"}`,
	} {
		if err := os.WriteFile(filepath.Join(scope, ".beads", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wire := &oneReadV0Transport{items: oneReadWireItems(t, rows)}
	base, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	var opened []beads.Store
	setInfraMigrationSourceForTest(t, func(string) (beads.Store, error) {
		storage, err := bdhttp.Open(context.Background(), bdhttp.Target{BaseURL: base}, bdhttp.Options{HTTPClient: &http.Client{Transport: wire, Timeout: 30 * time.Second}})
		if err != nil {
			return nil, err
		}
		native := beads.NewNativeDoltStoreOverStorageForTest(storage)
		result, err := beads.OpenStoreAtForCity(context.Background(), beads.StoreOpenOptions{
			ScopeRoot: scope,
			Provider:  "bd",
			OpenBdStore: func() (beads.Store, error) {
				t.Error("the factory fell back to the bd CLI for an http scope")
				return nil, nil
			},
			OpenNativeStore: func() (beads.Store, error) { return native, nil },
		})
		if err != nil {
			return nil, err
		}
		opened = append(opened, result.Store)
		return result.Store, nil
	})

	oneShot := confirmInfraContainment(cityPath, target, "gc test", io.Discard)
	if oneShot.Fault != nil || oneShot.Outcome != want.Outcome {
		t.Fatalf("the one-shot census over the http store = %v (%v), want %v: an abandoned attempt the client retried reached the census as a failure", oneShot.Outcome, oneShot.Fault, want.Outcome)
	}
	if !slices.Equal(oneShot.Retained, want.Retained) || !slices.Equal(oneShot.Stranded, want.Stranded) || oneShot.ProvenBeads != want.ProvenBeads {
		t.Fatalf("the one-shot census over the http store = %+v, want the plain store's %+v", oneShot, want)
	}

	s := newStrandRecheckFixture(cityPath, target)
	s.tick()
	lease := s.routes.lease.Load()
	if lease == nil || !lease.Serving || lease.RecheckFailing {
		t.Fatalf("the controller's census over the http store published %+v, want a serving lease that is not recheck_failing", lease)
	}
	if !acceptsOverTheWire(t, cityPath, target, lease) {
		t.Fatal("a one-shot, over the wire, refused the lease the controller's census published")
	}

	sorted, dropped, answered := wire.counts()
	if sorted != 4 || dropped != 2 {
		t.Fatalf("the two censuses sent %d one-request attempts, %d dropped; want each census's attempt and its one retry", sorted, dropped)
	}
	for i, q := range answered {
		if q.Get("sort") != "priority" || q.Get("limit") != "7501" || q.Get("cursor") != "" {
			t.Fatalf("answered listing %d = %s, want the one request: nothing walked", i, q.Encode())
		}
	}
	if len(opened) != 2 {
		t.Fatalf("the censuses opened %d work stores, want one each", len(opened))
	}
	for i, store := range opened {
		stats, ok := beads.ListRequestStatsOf(store)
		if !ok {
			t.Fatalf("census store %d keeps no listing counts", i)
		}
		if stats.Requests != 1 || stats.Rows != int64(len(rows)) {
			t.Fatalf("census store %d counted %+v, want one listing request and %d rows: the abandoned attempt counted once", i, stats, len(rows))
		}
	}
}
