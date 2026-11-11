package beads

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLiveListRefreshConvergesOnIndefinitelyDeferredBead pins the convergence
// contract of the live-missing refresh: once refreshCachedBeads has absorbed a
// fresh copy of a cached bead that the live list no longer returns, a
// subsequent identical live list must not re-Get that bead.
//
// bd's "deferred" status is the case that breaks it. mapBdStatus collapses bd's
// richer statuses onto Gas City's three, so bd's deferred normalizes to
// Status "open" with the deferral preserved out-of-band in
// Bead.IndefinitelyDeferred (bdstore.go normalizedBdReadState). ListQuery.Matches
// filters on Status alone, so the absorbed copy keeps matching a Status "open"
// query, while `bd list --status=open` keeps omitting it — the bead is stale
// again on the very next live list, forever.
func TestLiveListRefreshConvergesOnIndefinitelyDeferredBead(t *testing.T) {
	const beadID = "ga-deferred1"

	var mu sync.Mutex
	deferredNow := false
	showCalls := 0

	issue := func(status string) []byte {
		// Hand-written so the fixture is exactly the JSON bd emits. Marshaling
		// bdIssue instead serializes optionalBool is_blocked as {}, which the
		// decoder rejects as corrupt.
		return []byte(`[{"id":"` + beadID + `","title":"deferrable work","status":"` + status +
			`","issue_type":"task","assignee":"gascity/builder"}]`)
	}

	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			t.Fatalf("command name = %q, want bd", name)
		}
		if len(args) == 0 {
			return []byte(`[]`), nil
		}
		mu.Lock()
		defer mu.Unlock()
		switch args[0] {
		case "version":
			return []byte("bd version 1.3.0\n"), nil
		case "list":
			if !deferredNow {
				return issue("open"), nil
			}
			// bd filters on its OWN status vocabulary, before Gas City's
			// normalization: a deferred row is not an open row, so
			// --status=open stops returning it. An UNFILTERED bd list still
			// returns it, carrying bd's real status — which is why the
			// unfiltered reconcile scan can still see it.
			if hasArgPrefix(args, "--status=open") {
				return []byte(`[]`), nil
			}
			return issue("deferred"), nil
		case "show":
			showCalls++
			if deferredNow {
				return issue("deferred"), nil
			}
			return issue("open"), nil
		}
		return []byte(`[]`), nil
	}

	cache := NewCachingStore(NewBdStore("/city", runner), nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	// The bead is primed as open.
	if _, ok := cache.beads[beadID]; !ok {
		t.Fatalf("prime did not cache %s; cache holds %d beads", beadID, len(cache.beads))
	}

	// Someone defers it. bd list --status=open no longer returns it.
	mu.Lock()
	deferredNow = true
	showCalls = 0
	mu.Unlock()

	liveQuery := ListQuery{Status: "open", Live: true, TierMode: TierBoth}

	// First live list: discovering the deferral costs one Get. That is the
	// refresh doing its job.
	if _, err := cache.List(liveQuery); err != nil {
		t.Fatalf("first live List: %v", err)
	}
	mu.Lock()
	afterFirst := showCalls
	mu.Unlock()
	if afterFirst == 0 {
		t.Fatalf("first live List issued no bd show; the refresh never noticed the deferral")
	}

	// Subsequent live lists must converge: the absorbed copy is now current,
	// so there is nothing left to refresh.
	for i := 2; i <= 4; i++ {
		if _, err := cache.List(liveQuery); err != nil {
			t.Fatalf("live List #%d: %v", i, err)
		}
	}
	mu.Lock()
	total := showCalls
	cached := cache.beads[beadID]
	mu.Unlock()

	if extra := total - afterFirst; extra != 0 {
		t.Fatalf("live-list refresh never converges: 3 further identical live lists issued %d more bd show calls for %s (cached Status=%q IndefinitelyDeferred=%v). "+
			"Every indefinitely-deferred bead in the cache is re-Got on every live list.",
			extra, beadID, cached.Status, cached.IndefinitelyDeferred)
	}
}

// getCountingStore counts backing Gets per id, so a test can tell whether the
// live-list refresh read a row back from the backing store.
type getCountingStore struct {
	Store
	mu   sync.Mutex
	gets map[string]int
}

func (g *getCountingStore) Get(id string) (Bead, error) {
	g.mu.Lock()
	g.gets[id]++
	g.mu.Unlock()
	return g.Store.Get(id)
}

// TestLiveListRefreshSkipsIndefinitelyDeferredRowOnAnyBacking pins that the
// deferred skip does not depend on the backing store's status vocabulary. A
// MemStore row is indefinitely deferred and carries no SourceStatus, so the
// SourceStatus guard cannot spare it: only the Live open list's own rule
// (LiveOpenLeavesOut) leaves it out. Its absence from a Live "open" list is
// therefore not a signal worth a backing Get, and a close that happens behind
// the cache arrives by event instead.
func TestLiveListRefreshSkipsIndefinitelyDeferredRowOnAnyBacking(t *testing.T) {
	mem := NewMemStore()
	created, err := mem.Create(Bead{Title: "deferred work", IndefinitelyDeferred: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	backing := &getCountingStore{Store: mem, gets: map[string]int{}}
	cache := NewCachingStore(backing, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if cached, ok := cache.beads[created.ID]; !ok || !cached.IndefinitelyDeferred {
		t.Fatalf("prime did not cache %s as indefinitely deferred (cached=%+v ok=%v)", created.ID, cached, ok)
	}

	// Another process closes it, bypassing the cache.
	if err := mem.Close(created.ID); err != nil {
		t.Fatalf("backing Close: %v", err)
	}
	backing.mu.Lock()
	backing.gets = map[string]int{}
	backing.mu.Unlock()

	if _, err := cache.List(ListQuery{Status: "open", Live: true, TierMode: TierBoth}); err != nil {
		t.Fatalf("live List: %v", err)
	}

	backing.mu.Lock()
	gets := backing.gets[created.ID]
	backing.mu.Unlock()
	if gets != 0 {
		t.Fatalf("live open List read %s back from the backing store %d time(s); a deferred row is left out of that list by construction and must not be refreshed for it", created.ID, gets)
	}

	// The close reaches the cache as an event.
	cache.ApplyEvent("bead.closed", []byte(`{"id":"`+created.ID+`","status":"closed"}`))
	got, err := cache.Get(created.ID)
	if err != nil {
		t.Fatalf("Get after close event: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("Get(%s).Status = %q after the close event, want closed", created.ID, got.Status)
	}
}

// TestLiveListRefreshSkipsTimeDeferredBdRow pins that the skip covers a row
// deferred into the future (defer_until), not only bd's indefinite "deferred"
// status. Such a bd row is "open", so bd's own status filter and the cache's
// SourceStatus both agree it belongs in a --status=open list; only
// LiveOpenLeavesOut (IsDeferred) says the Live open list leaves it out. Its
// absence is then not a signal worth a bd show, and a close that happens
// behind the cache arrives by event.
func TestLiveListRefreshSkipsTimeDeferredBdRow(t *testing.T) {
	const beadID = "ga-timedefer1"
	deferUntil := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)

	var mu sync.Mutex
	closedNow := false
	showCalls := 0

	issue := func(status string) []byte {
		return []byte(`[{"id":"` + beadID + `","title":"time-deferred work","status":"` + status +
			`","issue_type":"task","assignee":"gascity/builder","defer_until":"` + deferUntil + `"}]`)
	}

	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			t.Fatalf("command name = %q, want bd", name)
		}
		if len(args) == 0 {
			return []byte(`[]`), nil
		}
		mu.Lock()
		defer mu.Unlock()
		switch args[0] {
		case "version":
			return []byte("bd version 1.3.0\n"), nil
		case "list":
			if !closedNow {
				return issue("open"), nil
			}
			if hasArgPrefix(args, "--status=open") {
				return []byte(`[]`), nil
			}
			return issue("closed"), nil
		case "show":
			showCalls++
			if closedNow {
				return issue("closed"), nil
			}
			return issue("open"), nil
		}
		return []byte(`[]`), nil
	}

	cache := NewCachingStore(NewBdStore("/city", runner), nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	cached, ok := cache.beads[beadID]
	if !ok {
		t.Fatalf("prime did not cache %s; cache holds %d beads", beadID, len(cache.beads))
	}
	if cached.IndefinitelyDeferred || cached.DeferUntil == nil {
		t.Fatalf("fixture cached %s with IndefinitelyDeferred=%v DeferUntil=%v, want a time-bound deferral only",
			beadID, cached.IndefinitelyDeferred, cached.DeferUntil)
	}

	// Someone closes it. bd list --status=open no longer returns it.
	mu.Lock()
	closedNow = true
	showCalls = 0
	mu.Unlock()

	if _, err := cache.List(ListQuery{Status: "open", Live: true, TierMode: TierBoth}); err != nil {
		t.Fatalf("live List: %v", err)
	}
	mu.Lock()
	shows := showCalls
	mu.Unlock()
	if shows != 0 {
		t.Fatalf("live List issued %d bd show call(s) for time-deferred %s; a row deferred into the future is left out of the Live open list by construction and must not be refreshed for it", shows, beadID)
	}

	// The close reaches the cache as an event.
	cache.ApplyEvent("bead.closed", []byte(`{"id":"`+beadID+`","status":"closed"}`))
	got, err := cache.Get(beadID)
	if err != nil {
		t.Fatalf("Get after close event: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("Get(%s).Status = %q after the close event, want closed", beadID, got.Status)
	}
}

// TestDeferredBdRowClosedElsewhereReadsClosedAfterEvent pins how a deferred row
// that another writer closes reaches the cache once the live-list refresh no
// longer reads it back. The live list stays silent about it (bd's --status
// filter omitted the row before and after the close), so the close arrives as
// bd's hook event, and Get must answer closed after that event.
func TestDeferredBdRowClosedElsewhereReadsClosedAfterEvent(t *testing.T) {
	const beadID = "ga-deferred2"

	var mu sync.Mutex
	status := "open"
	showCalls := 0

	issue := func(status string) []byte {
		return []byte(`[{"id":"` + beadID + `","title":"deferrable work","status":"` + status +
			`","issue_type":"task","assignee":"gascity/builder"}]`)
	}

	runner := func(_, name string, args ...string) ([]byte, error) {
		if name != "bd" {
			t.Fatalf("command name = %q, want bd", name)
		}
		if len(args) == 0 {
			return []byte(`[]`), nil
		}
		mu.Lock()
		defer mu.Unlock()
		switch args[0] {
		case "version":
			return []byte("bd version 1.3.0\n"), nil
		case "list":
			if hasArgPrefix(args, "--status=open") && status != "open" {
				return []byte(`[]`), nil
			}
			return issue(status), nil
		case "show":
			showCalls++
			return issue(status), nil
		}
		return []byte(`[]`), nil
	}

	cache := NewCachingStore(NewBdStore("/city", runner), nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	liveQuery := ListQuery{Status: "open", Live: true, TierMode: TierBoth}

	// Someone defers it; the first live list learns that with one Get.
	mu.Lock()
	status = "deferred"
	mu.Unlock()
	if _, err := cache.List(liveQuery); err != nil {
		t.Fatalf("live List after defer: %v", err)
	}
	cache.mu.RLock()
	cached := cache.beads[beadID]
	cache.mu.RUnlock()
	if !cached.IndefinitelyDeferred {
		t.Fatalf("cached %s IndefinitelyDeferred = false after the deferral was read; the fixture did not reach the skipped state", beadID)
	}

	// Another writer closes it, bypassing the cache. The status-filtered list
	// is silent before and after, so the refresh has nothing to notice.
	mu.Lock()
	status = "closed"
	showCalls = 0
	mu.Unlock()
	if _, err := cache.List(liveQuery); err != nil {
		t.Fatalf("live List after close: %v", err)
	}
	mu.Lock()
	shows := showCalls
	mu.Unlock()
	if shows != 0 {
		t.Fatalf("live List after the close issued %d bd show calls for %s; the deferred skip is not in effect", shows, beadID)
	}

	// bd's hook delivers the close.
	cache.ApplyEvent("bead.closed", []byte(`{"id":"`+beadID+`","status":"closed"}`))

	got, err := cache.Get(beadID)
	if err != nil {
		t.Fatalf("Get after close event: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("Get(%s).Status = %q after the close event, want closed", beadID, got.Status)
	}
	rows, err := cache.List(liveQuery)
	if err != nil {
		t.Fatalf("live List after close event: %v", err)
	}
	for _, row := range rows {
		if row.ID == beadID {
			t.Fatalf("live open List still returns %s after the close event", beadID)
		}
	}
}

func hasArgPrefix(args []string, prefix string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}
