//go:build gascity_native_beads

package beads

import (
	"testing"
	"time"
)

// The native DoltLite leg of ga-q7x1ma's blocked-status pins: this file
// compiles with the store itself (the gascity_native_beads tag), like the
// rest of the TestDoltlite suite it joins.

// TestDoltliteReadStoreCarriesBlockedStatus pins the DoltLite scan path (the
// beads_native_doltlite_test suite): a row bd records as blocked reads its
// own status through Get and List, while deferred and review rows keep
// reading open (deferred with its deferral marker per the scan path).
func TestDoltliteReadStoreCarriesBlockedStatus(t *testing.T) {
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	store := newDoltliteStoreWithRows(t, []testDoltliteIssue{
		{ID: "gc-bs-open", Title: "open", Status: "open", CreatedAt: base},
		{ID: "gc-bs-blocked", Title: "blocked", Status: "blocked", CreatedAt: base},
		{ID: "gc-bs-review", Title: "review", Status: "review", CreatedAt: base},
	}, nil)

	for id, want := range map[string]string{
		"gc-bs-open":    "open",
		"gc-bs-blocked": "blocked",
		"gc-bs-review":  "open",
	} {
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get %s: %v", id, err)
		}
		if b.Status != want {
			t.Errorf("Get(%s).Status = %q, want %q", id, b.Status, want)
		}
	}

	// An unfiltered list sees the blocked row carrying its own status too.
	all, err := store.List(ListQuery{AllowScan: true, IncludeClosed: true, TierMode: TierBoth})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var blockedStatus string
	found := false
	for _, b := range all {
		if b.ID == "gc-bs-blocked" {
			found, blockedStatus = true, b.Status
		}
	}
	if !found {
		t.Fatalf("List did not return the blocked row: %v", all)
	}
	if blockedStatus != "blocked" {
		t.Errorf("List blocked row status = %q, want %q", blockedStatus, "blocked")
	}
}
