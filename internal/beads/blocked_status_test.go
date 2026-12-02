package beads

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	beadslib "github.com/steveyegge/beads"
)

// This file pins ga-q7x1ma: bd's explicit blocked status carries through the
// read model instead of collapsing to open, while every other parked status
// (deferred, review, testing, hooked, pinned, custom) keeps folding to open.
// One event snapshot and one backing re-read must agree on the same bead.

// TestMapBdStatusCarriesBlocked pins the status vocabulary map: blocked is
// the one parked bd status besides closed and in_progress that keeps its own
// value, and is no longer a member of the fold-to-open default arm.
func TestMapBdStatusCarriesBlocked(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"open":        "open",
		"in_progress": "in_progress",
		"blocked":     "blocked",
		"closed":      "closed",
		"deferred":    "open",
		"review":      "open",
		"testing":     "open",
		"hooked":      "open",
		"pinned":      "open",
		"custom":      "open",
	} {
		if got := mapBdStatus(raw); got != want {
			t.Errorf("mapBdStatus(%q) = %q, want %q", raw, got, want)
		}
	}
}

// TestNormalizedBdReadStateBlockedIsNotADeferral pins that blocked carries a
// normalized status of its own with no deferral marker, while deferred keeps
// restoring its IndefinitelyDeferred marker over a folded "open".
func TestNormalizedBdReadStateBlockedIsNotADeferral(t *testing.T) {
	t.Parallel()
	if status, deferred := normalizedBdReadState("blocked"); status != "blocked" || deferred {
		t.Errorf("normalizedBdReadState(blocked) = (%q, %v), want (%q, false)", status, deferred, "blocked")
	}
	if status, deferred := normalizedBdReadState("review"); status != "open" || deferred {
		t.Errorf("normalizedBdReadState(review) = (%q, %v), want (%q, false)", status, deferred, "open")
	}
	if status, deferred := normalizedBdReadState("deferred"); status != "open" || !deferred {
		t.Errorf("normalizedBdReadState(deferred) = (%q, %v), want (%q, true)", status, deferred, "open")
	}
}

// TestIsOpenStatus pins the open set the guards ask about: open itself, plus
// blocked. Everything else — in_progress, closed, and an unknown status — is
// outside it.
func TestIsOpenStatus(t *testing.T) {
	t.Parallel()
	for status, want := range map[string]bool{
		"open":        true,
		"blocked":     true,
		"in_progress": false,
		"closed":      false,
		"deferred":    false,
		"":            false,
	} {
		if got := IsOpenStatus(status); got != want {
			t.Errorf("IsOpenStatus(%q) = %v, want %v", status, got, want)
		}
	}
}

// TestBeadFromNativeIssueCarriesBlockedStatus pins the native store's decode:
// blocked hydrates as its own status, review keeps folding to open, and only
// deferred restores an IndefinitelyDeferred marker.
func TestBeadFromNativeIssueCarriesBlockedStatus(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		raw       beadslib.Status
		want      string
		wantDefrd bool
	}{
		{raw: beadslib.StatusBlocked, want: "blocked"},
		{raw: beadslib.StatusOpen, want: "open"},
		{raw: beadslib.StatusInProgress, want: "in_progress"},
		{raw: "review", want: "open"},
		{raw: beadslib.StatusDeferred, want: "open", wantDefrd: true},
	} {
		b, err := beadFromNativeIssue(&beadslib.Issue{
			ID:        "gc-ns-x",
			Title:     "x",
			Status:    tc.raw,
			IssueType: beadslib.TypeTask,
			CreatedAt: base,
		})
		if err != nil {
			t.Fatalf("beadFromNativeIssue(%q): %v", tc.raw, err)
		}
		if b.Status != tc.want {
			t.Errorf("beadFromNativeIssue(status=%q).Status = %q, want %q", tc.raw, b.Status, tc.want)
		}
		if b.IndefinitelyDeferred != tc.wantDefrd {
			t.Errorf("beadFromNativeIssue(status=%q).IndefinitelyDeferred = %v, want %v", tc.raw, b.IndefinitelyDeferred, tc.wantDefrd)
		}
	}
}

// fakeScanRows and scanTestRow live with the native DoltLite suite in
// blocked_status_native_test.go, behind the gascity_native_beads tag that
// compiles the store itself.

// TestEncodeBeadEventPayloadCarriesBlocked pins the event wire: a blocked
// snapshot encodes (and re-decodes) with its status intact, so an
// event-patched cache row and a backing re-read agree — the two could say
// blocked and open for the same bead before. The dated deferral rewrite is
// untouched: only an indefinitely-deferred open bead re-encodes as deferred.
func TestEncodeBeadEventPayloadCarriesBlocked(t *testing.T) {
	t.Parallel()
	blocked := Bead{ID: "gc-ev-x", Title: "x", Status: "blocked", Type: "task"}
	payload, err := EncodeBeadEventPayload(blocked)
	if err != nil {
		t.Fatalf("EncodeBeadEventPayload: %v", err)
	}
	var raw struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(payload, &raw); err != nil {
		t.Fatalf("decoding encoded payload: %v", err)
	}
	if raw.Status != "blocked" {
		t.Errorf("encoded status = %q, want %q", raw.Status, "blocked")
	}
	decoded, ok := DecodeBeadEventPayload(payload)
	if !ok || decoded.Status != "blocked" {
		t.Errorf("DecodeBeadEventPayload = (%q, ok=%v), want (%q, true)", decoded.Status, ok, "blocked")
	}

	deferred := Bead{ID: "gc-ev-y", Status: "open", IndefinitelyDeferred: true}
	payload, err = EncodeBeadEventPayload(deferred)
	if err != nil {
		t.Fatalf("EncodeBeadEventPayload(deferred): %v", err)
	}
	if err := json.Unmarshal(payload, &raw); err != nil {
		t.Fatalf("decoding encoded deferred payload: %v", err)
	}
	if raw.Status != "deferred" {
		t.Errorf("encoded deferred status = %q, want %q", raw.Status, "deferred")
	}
}

// seedStatusStore seeds one bead in each status on a fresh MemStore and
// returns the store with the IDs keyed by status.
func seedStatusStore(t *testing.T) (*MemStore, map[string]string) {
	t.Helper()
	store := NewMemStore()
	ids := make(map[string]string, 4)
	for _, status := range []string{"open", "blocked", "in_progress", "closed"} {
		b, err := store.Create(Bead{Title: status + " bead", Type: "task"})
		if err != nil {
			t.Fatalf("Create(%s): %v", status, err)
		}
		ids[status] = b.ID
		if status != "open" {
			if err := store.Update(b.ID, UpdateOpts{Status: &status}); err != nil {
				t.Fatalf("Update(%s): %v", status, err)
			}
		}
	}
	return store, ids
}

func listIDs(t *testing.T, s interface {
	List(ListQuery) ([]Bead, error)
}, query ListQuery,
) []string {
	t.Helper()
	rows, err := s.List(query)
	if err != nil {
		t.Fatalf("List(%+v): %v", query, err)
	}
	ids := make([]string, 0, len(rows))
	for _, b := range rows {
		ids = append(ids, b.ID)
	}
	slices.Sort(ids)
	return ids
}

// TestListQueryNonLiveOpenIsTheOpenSet pins AC-2's query contract on the
// store whose List is pure Matches: a non-Live Status "open" keeps open and
// blocked rows (blocked now carrying its own status instead of folding),
// every other status value matches exactly, and a Status "blocked" list
// works like any other exact status.
func TestListQueryNonLiveOpenIsTheOpenSet(t *testing.T) {
	t.Parallel()
	store, ids := seedStatusStore(t)

	wantOpenSet := []string{ids["open"], ids["blocked"]}
	if got := listIDs(t, store, ListQuery{Status: "open"}); !slices.Equal(got, wantOpenSet) {
		t.Errorf("non-Live List(open) = %v, want the open set %v", got, wantOpenSet)
	}
	if got := listIDs(t, store, ListQuery{Status: "blocked"}); !slices.Equal(got, []string{ids["blocked"]}) {
		t.Errorf("List(blocked) = %v, want [%s]", got, ids["blocked"])
	}
	if got := listIDs(t, store, ListQuery{Status: "in_progress"}); !slices.Equal(got, []string{ids["in_progress"]}) {
		t.Errorf("List(in_progress) = %v, want [%s]", got, ids["in_progress"])
	}
	if got := listIDs(t, store, ListQuery{Status: "closed"}); !slices.Equal(got, []string{ids["closed"]}) {
		t.Errorf("List(closed) = %v, want [%s]", got, ids["closed"])
	}
}

// TestMemStoreLiveOpenIsRawOpen pins the Live half: a Live Status "open"
// stays exact — the backing's own raw answer — so a blocked bead is not in
// it even though the non-Live open set keeps it.
func TestMemStoreLiveOpenIsRawOpen(t *testing.T) {
	t.Parallel()
	store, ids := seedStatusStore(t)

	if got := listIDs(t, store, ListQuery{Status: "open", Live: true}); !slices.Equal(got, []string{ids["open"]}) {
		t.Errorf("Live List(open) = %v, want only the raw-open row [%s]", got, ids["open"])
	}
	// A Live blocked read stays exact as well: it is a named status, not the
	// open set.
	if got := listIDs(t, store, ListQuery{Status: "blocked", Live: true}); !slices.Equal(got, []string{ids["blocked"]}) {
		t.Errorf("Live List(blocked) = %v, want [%s]", got, ids["blocked"])
	}
}

// TestCachingStorePartialAndFullPrimeServeOpenSetList pins the cache's share
// of AC-2: a partial prime (PrimeActive) and a full prime both answer a
// non-Live Status "open" with the open set — blocked rows served from the
// cache carrying status "blocked" — and a Status "blocked" list answers
// exactly.
func TestCachingStorePartialAndFullPrimeServeOpenSetList(t *testing.T) {
	t.Parallel()
	backing, ids := seedStatusStore(t)
	cache := NewCachingStoreForTest(backing, nil)

	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}
	wantOpenSet := []string{ids["open"], ids["blocked"]}
	if got := listIDs(t, cache, ListQuery{Status: "open"}); !slices.Equal(got, wantOpenSet) {
		t.Fatalf("partial prime: List(open) = %v, want the open set %v", got, wantOpenSet)
	}
	if got := listIDs(t, cache, ListQuery{Status: "blocked"}); !slices.Equal(got, []string{ids["blocked"]}) {
		t.Fatalf("partial prime: List(blocked) = %v, want [%s]", got, ids["blocked"])
	}
	for _, b := range mustListAll(t, cache, ListQuery{Status: "open"}) {
		if b.ID == ids["blocked"] && b.Status != "blocked" {
			t.Fatalf("partial prime: blocked row served with status %q, want blocked", b.Status)
		}
	}

	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if got := listIDs(t, cache, ListQuery{Status: "open"}); !slices.Equal(got, wantOpenSet) {
		t.Fatalf("full prime: List(open) = %v, want the open set %v", got, wantOpenSet)
	}
	if got := listIDs(t, cache, ListQuery{Status: "blocked"}); !slices.Equal(got, []string{ids["blocked"]}) {
		t.Fatalf("full prime: List(blocked) = %v, want [%s]", got, ids["blocked"])
	}

	// The Live answer stays the backing's own: raw open only.
	if got := listIDs(t, cache, ListQuery{Status: "open", Live: true}); !slices.Equal(got, []string{ids["open"]}) {
		t.Fatalf("full prime: Live List(open) = %v, want only [%s]", got, ids["open"])
	}
}

func mustListAll(t *testing.T, s interface {
	List(ListQuery) ([]Bead, error)
}, query ListQuery,
) []Bead {
	t.Helper()
	rows, err := s.List(query)
	if err != nil {
		t.Fatalf("List(%+v): %v", query, err)
	}
	return rows
}

// TestCachingStoreAppliesBlockedEvent pins the last read path of ga-q7x1ma's
// AC-1: a cache that applies a blocked bead event — one whose backing now
// records the bead blocked, as a bd hook's update event does — serves the
// blocked status, in agreement with a backing re-read.
func TestCachingStoreAppliesBlockedEvent(t *testing.T) {
	t.Parallel()
	backing := NewMemStore()
	cache := NewCachingStoreForTest(backing, nil)
	created, err := backing.Create(Bead{Title: "handoff-blocked", Type: "task"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	// The backing moves first: an agent blocked the bead in bd, whose hook
	// then emits the update event this cache applies. The cache's conflict
	// verification re-reads the backing, which must now agree.
	blocked := "blocked"
	if err := backing.Update(created.ID, UpdateOpts{Status: &blocked}); err != nil {
		t.Fatalf("backing Update to blocked: %v", err)
	}
	fresh, err := backing.Get(created.ID)
	if err != nil {
		t.Fatalf("backing Get: %v", err)
	}
	payload, err := EncodeBeadEventPayload(fresh)
	if err != nil {
		t.Fatalf("EncodeBeadEventPayload: %v", err)
	}
	cache.ApplyEvent("bead.updated", payload)

	cached, err := cache.Get(created.ID)
	if err != nil {
		t.Fatalf("cache Get: %v", err)
	}
	if cached.Status != "blocked" {
		t.Errorf("cache Status after event = %q, want %q (backing and event both say blocked)", cached.Status, "blocked")
	}
}

// TestIsReadyCandidateForTierExcludesBlocked pins AC-4's store-independent
// half: bd's own ready semantics exclude a blocked bead, so a blocked bead is
// not offered work even though a demand or liveness guard still counts it as
// open-set work.
func TestIsReadyCandidateForTierExcludesBlocked(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if IsReadyCandidateForTier(Bead{Status: "open", Type: "task"}, now, TierIssues) != true {
		t.Errorf("an open task bead should be a ready candidate")
	}
	if IsReadyCandidateForTier(Bead{Status: "blocked", Type: "task"}, now, TierIssues) {
		t.Errorf("a blocked bead must not be a ready candidate: bd excludes it from bd ready")
	}
}
