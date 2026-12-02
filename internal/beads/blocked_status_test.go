package beads_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// TestIsOpenStatus pins Gas City's open set: open and blocked are pending
// work; in_progress, closed and every other status are not.
func TestIsOpenStatus(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   bool
	}{
		{status: "open", want: true},
		{status: "blocked", want: true},
		{status: "in_progress", want: false},
		{status: "closed", want: false},
		{status: "deferred", want: false},
		{status: "", want: false},
		{status: "Open", want: false},
	} {
		if got := beads.IsOpenStatus(tc.status); got != tc.want {
			t.Errorf("IsOpenStatus(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}
}

// statusFixture holds one bead per status a list test needs.
type statusFixture map[string]string

// newStatusFixtureStore creates an open, a blocked, an in-progress and a
// closed bead in a MemStore and returns the store and each bead's ID.
func newStatusFixtureStore(t *testing.T) (*beads.MemStore, statusFixture) {
	t.Helper()
	store := beads.NewMemStore()
	ids := statusFixture{}
	for _, status := range []string{"open", "blocked", "in_progress", "closed"} {
		created, err := store.Create(beads.Bead{Title: status + " bead", Type: "task"})
		if err != nil {
			t.Fatalf("Create(%s): %v", status, err)
		}
		if status != "open" {
			s := status
			if err := store.Update(created.ID, beads.UpdateOpts{Status: &s}); err != nil {
				t.Fatalf("Update(%s): %v", status, err)
			}
		}
		ids[status] = created.ID
	}
	return store, ids
}

// listedIDs returns the sorted IDs of rows and fails on a duplicate row.
func listedIDs(t *testing.T, op string, rows []beads.Bead) []string {
	t.Helper()
	seen := make(map[string]bool, len(rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if seen[row.ID] {
			t.Fatalf("%s returned %s twice: %+v", op, row.ID, rows)
		}
		seen[row.ID] = true
		ids = append(ids, row.ID)
	}
	slices.Sort(ids)
	return ids
}

// wantIDs returns the sorted IDs of the named fixture statuses.
func (f statusFixture) wantIDs(statuses ...string) []string {
	ids := make([]string, 0, len(statuses))
	for _, status := range statuses {
		ids = append(ids, f[status])
	}
	slices.Sort(ids)
	return ids
}

// TestListQueryOpenSetSemantics pins list membership around the open set: a
// non-Live Status "open" returns the open and the blocked bead, a Live one
// returns only the raw open bead, and Status "blocked" returns only the
// blocked bead, on MemStore and on a partially and a fully primed
// CachingStore served from its cache.
func TestListQueryOpenSetSemantics(t *testing.T) {
	cases := []struct {
		query beads.ListQuery
		want  []string
	}{
		{query: beads.ListQuery{Status: "open", AllowScan: true, TierMode: beads.TierBoth}, want: []string{"open", "blocked"}},
		{query: beads.ListQuery{Status: "open", Live: true, AllowScan: true, TierMode: beads.TierBoth}, want: []string{"open"}},
		{query: beads.ListQuery{Status: "blocked", AllowScan: true, TierMode: beads.TierBoth}, want: []string{"blocked"}},
	}

	t.Run("MemStore", func(t *testing.T) {
		store, ids := newStatusFixtureStore(t)
		for _, tc := range cases {
			rows, err := store.List(tc.query)
			if err != nil {
				t.Fatalf("List(%+v): %v", tc.query, err)
			}
			if got, want := listedIDs(t, "List", rows), ids.wantIDs(tc.want...); !slices.Equal(got, want) {
				t.Errorf("List(Status %q, Live %v) = %v, want %v", tc.query.Status, tc.query.Live, got, want)
			}
		}
	})

	for _, prime := range []struct {
		name string
		run  func(*beads.CachingStore) error
	}{
		{name: "PartialPrime", run: func(c *beads.CachingStore) error { return c.PrimeActive() }},
		{name: "FullPrime", run: func(c *beads.CachingStore) error { return c.Prime(context.Background()) }},
	} {
		t.Run(prime.name, func(t *testing.T) {
			backing, ids := newStatusFixtureStore(t)
			cache := beads.NewCachingStoreForTest(backing, nil)
			if err := prime.run(cache); err != nil {
				t.Fatalf("prime: %v", err)
			}
			for _, tc := range cases {
				if tc.query.Live {
					rows, err := cache.List(tc.query)
					if err != nil {
						t.Fatalf("List(%+v): %v", tc.query, err)
					}
					if got, want := listedIDs(t, "Live List", rows), ids.wantIDs(tc.want...); !slices.Equal(got, want) {
						t.Errorf("Live List(Status %q) = %v, want %v", tc.query.Status, got, want)
					}
					continue
				}
				rows, ok := cache.CachedList(tc.query)
				if !ok {
					t.Fatalf("CachedList(Status %q) refused; the primed cache must serve it", tc.query.Status)
				}
				if got, want := listedIDs(t, "CachedList", rows), ids.wantIDs(tc.want...); !slices.Equal(got, want) {
					t.Errorf("CachedList(Status %q) = %v, want %v", tc.query.Status, got, want)
				}
			}
		})
	}
}

// TestCachingStoreBlockedRowReopensInCache pins that a cached blocked row an
// Update moves to open is replaced: it leaves the blocked list and stays in
// the open set.
func TestCachingStoreBlockedRowReopensInCache(t *testing.T) {
	backing, ids := newStatusFixtureStore(t)
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}
	open := "open"
	if err := cache.Update(ids["blocked"], beads.UpdateOpts{Status: &open}); err != nil {
		t.Fatalf("Update(blocked -> open): %v", err)
	}
	blocked, ok := cache.CachedList(beads.ListQuery{Status: "blocked", AllowScan: true, TierMode: beads.TierBoth})
	if !ok {
		t.Fatal("CachedList(blocked) refused after the update")
	}
	if len(blocked) != 0 {
		t.Fatalf("CachedList(blocked) = %+v, want none after the bead reopened", blocked)
	}
	got, err := cache.Get(ids["blocked"])
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "open" {
		t.Fatalf("Status = %q, want open after the update", got.Status)
	}
}

// TestBdStoreListCarriesBlockedStatus pins that a BdStore Status "blocked"
// list asks bd for its blocked rows and returns them as blocked instead of
// relabeling them open and filtering them back out.
func TestBdStoreListCarriesBlockedStatus(t *testing.T) {
	var commands []string
	runner := func(_, name string, args ...string) ([]byte, error) {
		command := name + " " + strings.Join(args, " ")
		commands = append(commands, command)
		if !strings.HasPrefix(command, "bd list ") {
			return nil, fmt.Errorf("unexpected command: %s", command)
		}
		return []byte(`[{"id":"bd-b","title":"parked","status":"blocked","issue_type":"task","created_at":"2025-01-15T10:30:00Z"}]`), nil
	}
	store := beads.NewBdStore("/city", runner)

	rows, err := store.List(beads.ListQuery{Status: "blocked", AllowScan: true})
	if err != nil {
		t.Fatalf("List(Status: blocked): %v", err)
	}
	if len(commands) != 1 || !strings.Contains(commands[0], "--status=blocked") {
		t.Fatalf("bd commands = %q, want one bd list with --status=blocked", commands)
	}
	if len(rows) != 1 || rows[0].ID != "bd-b" || rows[0].Status != "blocked" {
		t.Fatalf("List(Status: blocked) = %+v, want bd-b with status blocked", rows)
	}
	if rows[0].SourceStatus != "blocked" {
		t.Fatalf("SourceStatus = %q, want bd's blocked", rows[0].SourceStatus)
	}
}

// TestBlockedBeadEventRoundTrip pins that a blocked bead crosses the cache
// event wire as blocked: the encoder does not rewrite it (only an
// indefinitely deferred open bead becomes "deferred") and the decoder keeps
// it.
func TestBlockedBeadEventRoundTrip(t *testing.T) {
	payload, err := beads.EncodeBeadEventPayload(beads.Bead{ID: "gc-1", Title: "parked", Status: "blocked", Type: "task"})
	if err != nil {
		t.Fatalf("EncodeBeadEventPayload: %v", err)
	}
	var wire struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(payload, &wire); err != nil {
		t.Fatalf("decoding payload %s: %v", payload, err)
	}
	if wire.Status != "blocked" {
		t.Fatalf("wire status = %q, want blocked", wire.Status)
	}
	got, ok := beads.DecodeBeadEventPayload(payload)
	if !ok {
		t.Fatalf("DecodeBeadEventPayload(%s) refused the payload", payload)
	}
	if got.Status != "blocked" || got.IndefinitelyDeferred {
		t.Fatalf("decoded = status %q, IndefinitelyDeferred %v; want blocked, false", got.Status, got.IndefinitelyDeferred)
	}
}

// openSQLiteStatusStore opens a throwaway SQLite store closed at cleanup.
func openSQLiteStatusStore(t *testing.T) beads.Store {
	t.Helper()
	store, err := beads.OpenSQLiteStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenSQLiteStore: %v", err)
	}
	t.Cleanup(func() {
		if closer, ok := store.(interface{ CloseStore() error }); ok {
			_ = closer.CloseStore()
		}
	})
	return store
}

// createBlockedBead creates an unassigned, undeferred task and moves it to
// blocked.
func createBlockedBead(t *testing.T, store beads.Store) string {
	t.Helper()
	b, err := store.Create(beads.Bead{Title: "blocked task", Type: "task"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	blocked := "blocked"
	if err := store.Update(b.ID, beads.UpdateOpts{Status: &blocked}); err != nil {
		t.Fatalf("Update(-> blocked): %v", err)
	}
	return b.ID
}

// TestBlockedBeadIsNeitherReadyNorClaimable pins that joining the open set
// does not make a blocked bead ready work or claimable: Ready and Claim keep
// their exact raw-open guard.
func TestBlockedBeadIsNeitherReadyNorClaimable(t *testing.T) {
	now := time.Now().UTC()
	if beads.IsReadyCandidateForTier(beads.Bead{ID: "gc-1", Status: "blocked", Type: "task"}, now, beads.TierIssues) {
		t.Fatal("IsReadyCandidateForTier(blocked) = true, want false")
	}

	store := openSQLiteStatusStore(t)
	id := createBlockedBead(t, store)
	ready, err := store.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	for _, b := range ready {
		if b.ID == id {
			t.Fatalf("Ready returned blocked bead %s: %+v", id, b)
		}
	}

	claimer, ok := store.(interface {
		Claim(id, assignee string) (beads.Bead, bool, error)
	})
	if !ok {
		t.Fatalf("SQLite store %T has no Claim", store)
	}
	if _, claimed, err := claimer.Claim(id, "worker-1"); err != nil || claimed {
		t.Fatalf("Claim(blocked) = claimed %v, err %v; want refused without error", claimed, err)
	}
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "blocked" || got.Assignee != "" {
		t.Fatalf("after refused claim: status %q assignee %q, want blocked and unassigned", got.Status, got.Assignee)
	}
}

// TestReopenBlockedBeadYieldsOpen pins that Reopen moves a blocked bead to
// exactly "open" on every engine, not to another open-set member.
func TestReopenBlockedBeadYieldsOpen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store func(t *testing.T) beads.Store
	}{
		{name: "MemStore", store: func(*testing.T) beads.Store { return beads.NewMemStore() }},
		{name: "SQLiteStore", store: openSQLiteStatusStore},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.store(t)
			id := createBlockedBead(t, store)
			if err := store.Reopen(id); err != nil {
				t.Fatalf("Reopen: %v", err)
			}
			got, err := store.Get(id)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got.Status != "open" {
				t.Fatalf("Status after Reopen = %q, want open", got.Status)
			}
		})
	}
}
