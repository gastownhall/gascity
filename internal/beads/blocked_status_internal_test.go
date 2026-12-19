package beads

import (
	"context"
	"testing"
	"time"

	beadslib "github.com/steveyegge/beads"
)

// TestMapBdStatusCarriesBlocked pins the status vocabulary map: blocked is
// the one parked bd status besides closed and in_progress that keeps its own
// value; every other parked status folds to open.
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

// TestCachingStoreAppliesBlockedEvent pins the event leg of AC-1: a cache
// that applies a blocked bead event — one whose backing now records the bead
// blocked, as a bd hook's update event does — serves the blocked status, in
// agreement with a backing re-read.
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
	// verification re-reads the backing, which must agree.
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
