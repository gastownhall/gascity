package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

type captureListStore struct {
	beads.Store
	got beads.ListQuery
}

func (s *captureListStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.got = q
	return s.Store.List(q)
}

// bdCursor reads the seq:<n> labels MAX(seq) is computed from across an order's
// tracking beads. Within one event log's lifetime the seq cursor is
// forward-only — every new run records a seq >= all prior runs — so the max
// always lives among the newest runs and the read must be bounded
// (sr-dp9o: the unbounded IncludeClosed list scaled with the whole retained
// tracking corpus, ~0.3s per event order per tick).
func TestBdCursorBoundsItsTrackingRead(t *testing.T) {
	mem := beads.NewMemStore()
	if _, err := mem.Create(beads.Bead{Title: "run", Labels: []string{"order-run:digest", "order:digest", "seq:42", "order-tracking"}}); err != nil {
		t.Fatal(err)
	}
	store := &captureListStore{Store: mem}

	got, err := bdCursorAcrossStores("digest", nil, store)
	if err != nil {
		t.Fatalf("bdCursorAcrossStores: %v", err)
	}
	if got.Cursor != 42 {
		t.Fatalf("bdCursorAcrossStores().Cursor = %d, want 42", got.Cursor)
	}
	if store.got.Limit <= 0 {
		t.Fatalf("bdCursor list Limit = %d, want a bounded newest-first read", store.got.Limit)
	}
	if store.got.Sort != beads.SortCreatedDesc {
		t.Fatalf("bdCursor list Sort = %q, want SortCreatedDesc", store.got.Sort)
	}
	// bdCursor reduces the rows to MaxSeqFromLabels — a max over seq, NOT over the
	// created_at sort key — so it must NOT opt into the backing's bounded
	// created-desc read. The backing breaks created_at ties by id ASC, so a bounded
	// backing read would drop the newest largest-id row that carries the max seq
	// when a same-second burst exceeds the cap, regressing the event cursor into
	// replaying consumed events. The read stays exact by fetching the full candidate
	// set and letting ApplyListQuery cut the canonical (created_at DESC, id DESC)
	// prefix; the Limit is only a client-side result cap.
	if store.got.AllowBackingCreatedLimit {
		t.Fatal("bdCursor must NOT set AllowBackingCreatedLimit: its max(seq) reduction needs the canonical id-DESC prefix, which a bounded id-ASC backing read would truncate")
	}
}

// TestBdCursorIgnoresAForgedSeq (the #7766 review): a plain bead carrying an
// event order's order:<name> and seq:<n> labels, which the generic API still
// creates, moves no dispatcher cursor; the run record's seq is the cursor.
func TestBdCursorIgnoresAForgedSeq(t *testing.T) {
	mem := beads.NewMemStore()
	if _, err := mem.Create(beads.Bead{Title: "run", Labels: []string{"order-run:digest", "order:digest", "seq:5", "order-tracking"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Create(beads.Bead{Title: "forged", Type: "task", Labels: []string{"order-run:digest", "order:digest", "seq:999999"}}); err != nil {
		t.Fatal(err)
	}
	if got, err := bdCursorAcrossStores("digest", nil, mem); err != nil || got.Cursor != 5 {
		t.Fatalf("bdCursorAcrossStores().Cursor = %d (%v), want the run record's 5", got.Cursor, err)
	}
}

// TestBdCursorSurvivesAnOrderLabelFlood (trial, the #7766 review): more plain
// beads carrying order:<name> than the window holds, all newer than the run,
// neither reset nor move the dispatcher's cursor.
func TestBdCursorSurvivesAnOrderLabelFlood(t *testing.T) {
	mem := beads.NewMemStore()
	if _, err := mem.Create(beads.Bead{Title: "run", Labels: []string{"order-run:digest", "order:digest", "seq:5", "order-tracking"}}); err != nil {
		t.Fatal(err)
	}
	for range bdCursorRecentRunsLimit + 1 {
		if _, err := mem.Create(beads.Bead{Title: "flood", Type: "task", Labels: []string{"order:digest", "seq:999999"}}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := bdCursorAcrossStores("digest", nil, mem); err != nil || got.Cursor != 5 {
		t.Fatalf("bdCursorAcrossStores().Cursor = %d (%v), want the run record's 5", got.Cursor, err)
	}
}

// runStampingStore stamps a new run of order against ep while its first List
// is in flight: the run's event is recorded and its run record carries the
// head that event moved the log to.
type runStampingStore struct {
	beads.Store
	t       *testing.T
	ep      *events.Fake
	order   string
	stamped bool
}

func (s *runStampingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if !s.stamped {
		s.stamped = true
		s.ep.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
		head, err := s.ep.LatestSeq()
		if err != nil {
			s.t.Fatalf("LatestSeq: %v", err)
		}
		seedClosedRunRecord(s.t, s.Store, s.order, head)
	}
	return s.Store.List(q)
}

// TestBdCursorAcrossStoresBoundsByEventHead pins the event order cursor read:
// the highest run seq at or below the event head across every store, the
// highest one above it reported as discarded, and the head itself.
func TestBdCursorAcrossStoresBoundsByEventHead(t *testing.T) {
	logAt := func(t *testing.T, head int) *events.Fake {
		t.Helper()
		ep := events.NewFake()
		for range head {
			ep.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
		}
		return ep
	}
	storeWithRuns := func(t *testing.T, seqs ...uint64) beads.Store {
		t.Helper()
		store := beads.NewMemStore()
		for _, seq := range seqs {
			seedClosedRunRecord(t, store, "digest", seq)
		}
		return store
	}

	t.Run("mixed stores bound by head", func(t *testing.T) {
		got, err := bdCursorAcrossStores("digest", logAt(t, 5), storeWithRuns(t, 3, 999999), nil, storeWithRuns(t, 2))
		if err != nil {
			t.Fatal(err)
		}
		if want := (eventOrderCursor{Cursor: 3, Head: 5, Discarded: 999999}); got != want {
			t.Fatalf("cursor = %+v, want %+v", got, want)
		}
		if !got.hasRun() {
			t.Fatal("hasRun = false, want true")
		}
	})
	t.Run("seq equal to head is consumed", func(t *testing.T) {
		got, err := bdCursorAcrossStores("digest", logAt(t, 5), storeWithRuns(t, 5))
		if err != nil {
			t.Fatal(err)
		}
		if want := (eventOrderCursor{Cursor: 5, Head: 5}); got != want {
			t.Fatalf("cursor = %+v, want %+v", got, want)
		}
	})
	t.Run("empty log discards every run seq but keeps the run", func(t *testing.T) {
		got, err := bdCursorAcrossStores("digest", logAt(t, 0), storeWithRuns(t, 3))
		if err != nil {
			t.Fatal(err)
		}
		if want := (eventOrderCursor{Discarded: 3}); got != want {
			t.Fatalf("cursor = %+v, want %+v", got, want)
		}
		if !got.hasRun() {
			t.Fatal("hasRun = false, want true for an order whose runs predate the log")
		}
	})
	t.Run("never run", func(t *testing.T) {
		got, err := bdCursorAcrossStores("digest", logAt(t, 4), storeWithRuns(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		if want := (eventOrderCursor{Head: 4}); got != want {
			t.Fatalf("cursor = %+v, want %+v", got, want)
		}
		if got.hasRun() {
			t.Fatal("hasRun = true, want false")
		}
	})
	t.Run("nil provider is unbounded", func(t *testing.T) {
		got, err := bdCursorAcrossStores("digest", nil, storeWithRuns(t, 3, 999999))
		if err != nil {
			t.Fatal(err)
		}
		if want := (eventOrderCursor{Cursor: 999999}); got != want {
			t.Fatalf("cursor = %+v, want %+v", got, want)
		}
	})
	t.Run("malformed and overflowing seqs are ignored", func(t *testing.T) {
		store := beads.NewMemStore()
		if _, err := store.Create(beads.Bead{Title: "run", Labels: []string{"order-run:digest", "order:digest", "order-tracking", "seq:abc", "seq:18446744073709551616", "seq:2"}}); err != nil {
			t.Fatal(err)
		}
		got, err := bdCursorAcrossStores("digest", logAt(t, 5), store)
		if err != nil {
			t.Fatal(err)
		}
		if want := (eventOrderCursor{Cursor: 2, Head: 5}); got != want {
			t.Fatalf("cursor = %+v, want %+v", got, want)
		}
	})
	t.Run("partial tier rows still count", func(t *testing.T) {
		store := &partialListStore{
			Store: beads.NewMemStore(),
			rows:  []beads.Bead{{ID: "cursor-1", Labels: []string{"order-run:digest", "order:digest", "seq:42", "order-tracking"}}},
			err:   fmt.Errorf("wisps tier unavailable"),
		}
		got, err := bdCursorAcrossStores("digest", logAt(t, 1), store)
		if err != nil {
			t.Fatal(err)
		}
		if want := (eventOrderCursor{Head: 1, Discarded: 42}); got != want {
			t.Fatalf("cursor = %+v, want %+v", got, want)
		}
	})
	t.Run("store error names the store", func(t *testing.T) {
		failing := &partialListStore{Store: beads.NewMemStore(), err: fmt.Errorf("list failed")}
		_, err := bdCursorAcrossStores("digest", logAt(t, 1), storeWithRuns(t, 1), failing)
		if err == nil || !strings.Contains(err.Error(), "store 1") || !strings.Contains(err.Error(), "list failed") {
			t.Fatalf("err = %v, want the failing store 1's list error", err)
		}
	})
	t.Run("head error", func(t *testing.T) {
		_, err := bdCursorAcrossStores("digest", latestSeqFailProvider{Provider: logAt(t, 1)}, storeWithRuns(t, 1))
		if err == nil || !strings.Contains(err.Error(), "reading event head") || !strings.Contains(err.Error(), "latest seq failed") {
			t.Fatalf("err = %v, want a contextual head read error", err)
		}
	})
	t.Run("a run stamped during the read is not discarded", func(t *testing.T) {
		ep := logAt(t, 2)
		store := &runStampingStore{Store: storeWithRuns(t, 2), t: t, ep: ep, order: "digest"}
		got, err := bdCursorAcrossStores("digest", ep, store)
		if err != nil {
			t.Fatal(err)
		}
		if want := (eventOrderCursor{Cursor: 3, Head: 3}); got != want {
			t.Fatalf("cursor = %+v, want %+v: the head is read after the run records", got, want)
		}
	})
}
