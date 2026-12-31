package beads_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"sync"
	"testing"

	beadslib "github.com/steveyegge/beads"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
)

// A CachingStore over a NativeDoltStore whose storage a served backend opened:
// the backend's listing and ready rows carry no edges, its edge read carries
// them all (splittest.ServedCell).

func depTargetsOf(deps []beads.Dep) []string {
	out := []string{}
	for _, d := range deps {
		out = append(out, d.Type+":"+d.DependsOnID)
	}
	sort.Strings(out)
	return out
}

func sortedIDs(rows []beads.Bead) []string {
	out := []string{}
	for _, b := range rows {
		out = append(out, b.ID)
	}
	sort.Strings(out)
	return out
}

// workOutcomeCell holds bc-1, whose only blocker bc-2 closed with
// gc.work_outcome=blocked and so releases nothing; bc-3, whose blocker bc-4 is
// open here; bc-5, clean; and bc-6, whose blocker is a cross-prefix id the cell
// does not hold.
func workOutcomeCell() *splittest.ServedCell {
	cell := splittest.NewServedCell()
	cell.Add("bc-1", "dependent of a blocked-outcome close", beadslib.StatusOpen, "")
	cell.Add("bc-2", "step closed blocked", beadslib.StatusClosed, `{"gc.work_outcome":"blocked"}`)
	cell.Add("bc-3", "dependent of an open blocker", beadslib.StatusOpen, "")
	cell.Add("bc-4", "open blocker", beadslib.StatusOpen, "")
	cell.Add("bc-5", "clean", beadslib.StatusOpen, "")
	cell.Add("bc-6", "dependent of a cross-store step", beadslib.StatusOpen, "")
	cell.Dep("bc-1", "bc-2", beadslib.DepBlocks)
	cell.Dep("bc-3", "bc-4", beadslib.DepBlocks)
	cell.Dep("bc-6", "gcg-7", beadslib.DepBlocks)
	return cell
}

func primedServedCache(t *testing.T, cell *splittest.ServedCell, onChange func(eventType, beadID string, payload json.RawMessage)) *beads.CachingStore {
	t.Helper()
	cache := beads.NewCachingStoreForTest(splittest.OpenServedStore(t, cell), onChange)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	return cache
}

// The cache's edge and readiness reads answer what the store's own reads do,
// and its strict cache-only reads decline rather than judge from rows that
// carry no edges.
func TestServedStoreCacheReadsEdgesAndReadinessFromTheStore(t *testing.T) {
	cache := primedServedCache(t, workOutcomeCell(), nil)

	deps, err := cache.DepList("bc-6", "down")
	if err != nil {
		t.Fatalf("DepList: %v", err)
	}
	if got, want := depTargetsOf(deps), []string{"blocks:gcg-7"}; !slices.Equal(got, want) {
		t.Errorf("DepList(bc-6) = %v, want %v", got, want)
	}
	batch, err := cache.DepListBatch([]string{"bc-1", "bc-6"})
	if err != nil {
		t.Fatalf("DepListBatch: %v", err)
	}
	if got, want := depTargetsOf(batch["bc-1"]), []string{"blocks:bc-2"}; !slices.Equal(got, want) {
		t.Errorf("DepListBatch[bc-1] = %v, want %v", got, want)
	}
	if got, want := depTargetsOf(batch["bc-6"]), []string{"blocks:gcg-7"}; !slices.Equal(got, want) {
		t.Errorf("DepListBatch[bc-6] = %v, want %v", got, want)
	}

	ready := func(label string, rows []beads.Bead, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		ids := sortedIDs(rows)
		if slices.Contains(ids, "bc-1") {
			t.Errorf("%s = %v offers bc-1, whose blocker closed with gc.work_outcome=blocked", label, ids)
		}
		if slices.Contains(ids, "bc-3") {
			t.Errorf("%s = %v offers bc-3, whose blocker bc-4 is open", label, ids)
		}
		if !slices.Contains(ids, "bc-5") {
			t.Errorf("%s = %v dropped the clean row bc-5", label, ids)
		}
	}
	rows, err := cache.Ready()
	ready("Ready()", rows, err)
	rows, err = cache.ReadyPreferCache(beads.ReadyQuery{})
	ready("ReadyPreferCache", rows, err)

	if rows, err := beads.HandlesFor(cache).Cached.Ready(beads.ReadyQuery{TierMode: beads.TierBoth}); !errors.Is(err, beads.ErrCacheUnavailable) {
		t.Errorf("Cached.Ready = %v, %v; want ErrCacheUnavailable", sortedIDs(rows), err)
	}
	if rows, ok := cache.CachedReady(); ok {
		t.Errorf("CachedReady = %v, true; want it to decline", sortedIDs(rows))
	}
	if deps, err := beads.HandlesFor(cache).Cached.DepList("bc-6", "down"); !errors.Is(err, beads.ErrCacheUnavailable) {
		t.Errorf("Cached.DepList(bc-6) = %v, %v; want ErrCacheUnavailable", depTargetsOf(deps), err)
	}
}

// A claim or close is a status change, which invalidates the verdicts of the
// rows that wait on the bead. The cache cannot tell which those are from rows
// that carry no edges, and it used to drop every verdict it held instead; the
// next reconcile then re-announced every active row of the store.
func TestServedStoreCacheStatusChangeDoesNotReannounceTheStore(t *testing.T) {
	cell := splittest.NewServedCell()
	const rows = 30
	for i := 1; i <= rows; i++ {
		cell.Add("bc-"+strconv.Itoa(i), "row", beadslib.StatusOpen, "")
	}
	cell.Dep("bc-2", "bc-1", beadslib.DepBlocks)
	cell.Dep("bc-3", "gcg-9", beadslib.DepBlocks)

	var mu sync.Mutex
	var announced []string
	cache := primedServedCache(t, cell, func(eventType, beadID string, _ json.RawMessage) {
		mu.Lock()
		announced = append(announced, eventType+":"+beadID)
		mu.Unlock()
	})
	cache.ReconcileForTest()
	mu.Lock()
	announced = nil
	mu.Unlock()

	event := func(eventType, id string, status beadslib.Status, assignee string) {
		t.Helper()
		cell.SetStatus(id, status, assignee)
		payload, err := json.Marshal(map[string]any{"id": id, "title": "row", "issue_type": "task", "status": string(status), "assignee": assignee})
		if err != nil {
			t.Fatal(err)
		}
		cache.ApplyEvent(eventType, payload)
	}
	event("bead.updated", "bc-7", beadslib.StatusInProgress, "seat-1")
	event("bead.closed", "bc-8", beadslib.StatusClosed, "")
	mu.Lock()
	announced = nil
	mu.Unlock()

	cache.ReconcileForTest()
	mu.Lock()
	defer mu.Unlock()
	for _, a := range announced {
		if a != "bead.updated:bc-7" && a != "bead.closed:bc-8" && a != "bead.updated:bc-8" {
			t.Fatalf("the reconcile after one claim and one close announced untouched rows: %v", announced)
		}
	}
}

// A Get row vouches for its edge set, so refreshing a row that has no edges
// reads its edges once: the store's Get reads them beside the row, and the
// cache does not ask again.
func TestServedStoreCacheRefreshReadsEachRowsEdgesOnce(t *testing.T) {
	cell := workOutcomeCell()
	cache := primedServedCache(t, cell, nil)
	for _, id := range []string{"bc-5", "bc-1"} {
		mark := len(cell.Requests())
		if _, err := cache.RefreshRow(id); err != nil {
			t.Fatalf("RefreshRow(%s): %v", id, err)
		}
		sent := cell.Requests()[mark:]
		if n := splittest.Count(sent, "/v0/beads/dependencies"); n != 1 {
			t.Errorf("RefreshRow(%s) sent %d edge reads %v, want 1", id, n, sent)
		}
		if n := splittest.Count(sent, "/v0/beads/issues/"+id); n != 1 {
			t.Errorf("RefreshRow(%s) sent %d row reads %v, want 1", id, n, sent)
		}
	}
}

// The reconciler's full scan, whose rows carry no edges, leaves the edges a
// row read installed answering DepList.
func TestServedStoreDepListAfterReconcileAnswersTheEdges(t *testing.T) {
	cell := splittest.NewServedCell()
	cell.Add("bc-1", "dependent", beadslib.StatusOpen, "")
	cell.Add("bc-2", "same-store blocker", beadslib.StatusOpen, "")
	cell.Dep("bc-1", "bc-2", beadslib.DepBlocks)
	cache := primedServedCache(t, cell, nil)
	if _, err := cache.RefreshRow("bc-1"); err != nil {
		t.Fatalf("RefreshRow: %v", err)
	}
	cache.ReconcileForTest()
	deps, err := cache.DepList("bc-1", "down")
	if err != nil {
		t.Fatalf("DepList: %v", err)
	}
	if got, want := depTargetsOf(deps), []string{"blocks:bc-2"}; !slices.Equal(got, want) {
		t.Errorf("DepList(bc-1) after a reconcile = %v, want %v", got, want)
	}
}

// A CachingStore never hands out a row that vouches for edges the cache keeps
// beside the row (Bead.DependenciesComplete): the rows it installs, from a Get
// that vouched included, are served without the mark.
func TestCachingStoreRowsDoNotVouchForTheirEdges(t *testing.T) {
	store := splittest.OpenServedStore(t, workOutcomeCell())
	fresh, err := store.Get("bc-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !fresh.DependenciesComplete {
		t.Fatal("precondition: a native Get row vouches for its edges")
	}
	cache := beads.NewCachingStoreForTest(store, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	// RefreshRow installs the vouching Get row as the cache's own copy.
	if _, err := cache.RefreshRow("bc-1"); err != nil {
		t.Fatalf("RefreshRow: %v", err)
	}
	cached, err := cache.Get("bc-1")
	if err != nil {
		t.Fatalf("cache Get: %v", err)
	}
	if cached.DependenciesComplete {
		t.Fatal("the cache's Get served a row that vouches for its edges")
	}
	strict, err := beads.HandlesFor(cache).Cached.Get("bc-1")
	if err != nil {
		t.Fatalf("Cached.Get: %v", err)
	}
	if strict.DependenciesComplete {
		t.Fatal("the cache's stored copy vouches for its edges")
	}
	listed, err := cache.List(beads.ListQuery{Status: "open"})
	if err != nil {
		t.Fatalf("cache List: %v", err)
	}
	for _, row := range listed {
		if row.DependenciesComplete {
			t.Fatalf("the cache listed %s vouching for its edges", row.ID)
		}
	}
}
