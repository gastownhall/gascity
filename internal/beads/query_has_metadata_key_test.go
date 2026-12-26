package beads

import "testing"

// HasMetadataKey is an existence filter: a row matches when its metadata
// carries the key with ANY value, including an empty one. Metadata stays the
// exact key=value filter.

// TestListQueryHasMetadataKeyMatches pins ListQuery.Matches for the existence
// filter: present with a value, present and empty, absent, and nil metadata.
func TestListQueryHasMetadataKeyMatches(t *testing.T) {
	q := ListQuery{HasMetadataKey: "configured_named_identity", IncludeClosed: true}
	for _, tc := range []struct {
		name string
		bead Bead
		want bool
	}{
		{"key with a value", Bead{ID: "a", Status: "closed", Metadata: map[string]string{"configured_named_identity": "mayor"}}, true},
		{"key with an empty value", Bead{ID: "b", Status: "closed", Metadata: map[string]string{"configured_named_identity": ""}}, true},
		{"key absent, other keys present", Bead{ID: "c", Status: "closed", Metadata: map[string]string{"session_name": "x"}}, false},
		{"nil metadata", Bead{ID: "d", Status: "closed"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := q.Matches(tc.bead); got != tc.want {
				t.Fatalf("Matches(%s) = %v, want %v", tc.bead.ID, got, tc.want)
			}
		})
	}
}

// TestListQueryHasMetadataKeyIsConjunctiveWithMetadata pins that the existence
// key and the exact metadata pair must both hold.
func TestListQueryHasMetadataKeyIsConjunctiveWithMetadata(t *testing.T) {
	q := ListQuery{
		HasMetadataKey: "configured_named_identity",
		Metadata:       map[string]string{"state": "asleep"},
		IncludeClosed:  true,
	}
	if !q.Matches(Bead{Status: "closed", Metadata: map[string]string{"configured_named_identity": "", "state": "asleep"}}) {
		t.Fatal("bead with the key and the exact metadata pair must match")
	}
	if q.Matches(Bead{Status: "closed", Metadata: map[string]string{"state": "asleep"}}) {
		t.Fatal("bead lacking the key must not match even when the exact pair does")
	}
	if q.Matches(Bead{Status: "closed", Metadata: map[string]string{"configured_named_identity": "x", "state": "awake"}}) {
		t.Fatal("bead with the key but the wrong exact pair must not match")
	}
}

// TestListQueryHasMetadataKeyIsAFilter pins that the field alone counts as a
// filter, so such a query needs no AllowScan.
func TestListQueryHasMetadataKeyIsAFilter(t *testing.T) {
	if !(ListQuery{HasMetadataKey: "k"}).HasFilter() {
		t.Fatal("HasMetadataKey alone must count as a filter, so the query needs no AllowScan")
	}
}

// A backing store cannot push a bounded read below a residual filter: a limit
// taken before the existence check would cut rows the check later keeps. Every
// gate that already strips the limit for Metadata must strip it here too.
func TestHasMetadataKeyStripsBackingLimit(t *testing.T) {
	t.Run("native created limit", func(t *testing.T) {
		q := ListQuery{Sort: SortCreatedAsc, Limit: 5, HasMetadataKey: "k"}
		if got := nativeCreatedLimitPushdown(q); got != 0 {
			t.Fatalf("nativeCreatedLimitPushdown = %d, want 0", got)
		}
	})
	t.Run("native list limit", func(t *testing.T) {
		q := ListQuery{Sort: SortCreatedAsc, Limit: 5, IncludeClosed: true, TierMode: TierBoth, HasMetadataKey: "k"}
		if got := nativeListLimitPushdown(q); got != 0 {
			t.Fatalf("nativeListLimitPushdown = %d, want 0", got)
		}
	})
	t.Run("sqlite", func(t *testing.T) {
		if sqliteListCanPushLimit(ListQuery{HasMetadataKey: "k"}) {
			t.Fatal("sqliteListCanPushLimit = true, want false")
		}
	})
	t.Run("bd list client limit", func(t *testing.T) {
		q := ListQuery{Limit: 5, HasMetadataKey: "k"}
		if !bdListRequiresClientLimit(q, q, false) {
			t.Fatal("bdListRequiresClientLimit = false, want true")
		}
	})
	t.Run("bd wisps server limit", func(t *testing.T) {
		if canApplyWispsServerLimit(ListQuery{Limit: 5, HasMetadataKey: "k"}) {
			t.Fatal("canApplyWispsServerLimit = true, want false")
		}
	})
}

// A COUNT cannot reproduce a Go-side residual filter, so a native count over a
// HasMetadataKey query must be refused rather than answered with the
// unfiltered cardinality.
func TestHasMetadataKeyMakesNativeCountUnsupported(t *testing.T) {
	base := ListQuery{Type: "session"}
	if !nativeDoltCountSupported(base, nil) {
		t.Fatal("baseline query should be countable (test setup wrong)")
	}
	base.HasMetadataKey = "k"
	if nativeDoltCountSupported(base, nil) {
		t.Fatal("HasMetadataKey query must be count-unsupported")
	}
}

// CachingStore serves IncludeClosed lists from two places: the cache for the
// rows it holds and the backing store for closed history. The filter has to be
// right on both.
func TestCachingStoreHasMetadataKeyIncludeClosed(t *testing.T) {
	backing := NewMemStore()
	create := func(title string, md map[string]string, closed bool) Bead {
		t.Helper()
		b, err := backing.Create(Bead{Title: title, Type: "session", Metadata: md})
		if err != nil {
			t.Fatalf("Create(%s): %v", title, err)
		}
		if closed {
			if err := backing.Close(b.ID); err != nil {
				t.Fatalf("Close(%s): %v", title, err)
			}
		}
		return b
	}
	closedWithValue := create("closed-value", map[string]string{"k": "v"}, true)
	closedEmpty := create("closed-empty", map[string]string{"k": ""}, true)
	create("closed-absent", map[string]string{"other": "v"}, true)
	openWithValue := create("open-value", map[string]string{"k": "v"}, false)
	create("open-absent", nil, false)

	cache := NewCachingStoreForTest(backing, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}

	got, err := cache.List(ListQuery{Type: "session", HasMetadataKey: "k", IncludeClosed: true, Sort: SortCreatedDesc})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	ids := map[string]bool{}
	for _, b := range got {
		ids[b.ID] = true
	}
	for _, want := range []Bead{closedWithValue, closedEmpty, openWithValue} {
		if !ids[want.ID] {
			t.Errorf("List missing %s (%s)", want.ID, want.Title)
		}
	}
	if len(got) != 3 {
		t.Fatalf("List returned %d rows, want 3: %+v", len(got), got)
	}

	live, err := cache.List(ListQuery{Type: "session", HasMetadataKey: "k", IncludeClosed: true, Live: true})
	if err != nil {
		t.Fatalf("Live List: %v", err)
	}
	if len(live) != 3 {
		t.Fatalf("Live List returned %d rows, want 3", len(live))
	}
}
