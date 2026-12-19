//go:build gascity_native_beads

package beads

import (
	"testing"
	"time"
)

// HasMetadataKey is applied Go-side by the doltlite read store, so every SQL
// row cut that runs before that filter has to be disabled for it, the same way
// it is for the exact Metadata filter.

// TestDoltliteBoundedTopNDisqualifiesHasMetadataKey pins that a HasMetadataKey
// query never takes the SQL top-N path, whose LIMIT would cut rows before the
// Go-side existence filter.
func TestDoltliteBoundedTopNDisqualifiesHasMetadataKey(t *testing.T) {
	sets := []doltliteTableSet{doltliteIssueTables, doltliteWispTables}
	base := ListQuery{Type: "task", Sort: SortCreatedDesc}
	if !doltliteCanSelectBoundedTopN(base, sets, "", 10, "") {
		t.Fatal("baseline bounded query should qualify for SQL top-N (test setup wrong)")
	}
	base.HasMetadataKey = "k"
	if doltliteCanSelectBoundedTopN(base, sets, "", 10, "") {
		t.Fatal("HasMetadataKey query must not take the SQL top-N path — the SQL LIMIT would cut before the existence filter")
	}
}

// TestDoltliteCountUnsupportedForHasMetadataKey pins that a SQL count cannot
// answer a HasMetadataKey query, which is filtered Go-side.
func TestDoltliteCountUnsupportedForHasMetadataKey(t *testing.T) {
	base := ListQuery{Type: "task"}
	if !doltliteCountSupported(base) {
		t.Fatal("baseline query should be countable (test setup wrong)")
	}
	base.HasMetadataKey = "k"
	if doltliteCountSupported(base) {
		t.Fatal("HasMetadataKey query must be count-unsupported")
	}
}

// TestDoltliteListHasMetadataKey pins that the doltlite read store keeps rows
// whose key is present, with a value or an empty one, and drops rows without it.
func TestDoltliteListHasMetadataKey(t *testing.T) {
	created := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	issue := func(id string, offset time.Duration, md map[string]string) testDoltliteIssue {
		return testDoltliteIssue{
			ID: id, Title: id, Status: "closed", IssueType: "task",
			CreatedAt: created.Add(offset), UpdatedAt: created.Add(offset),
			Metadata: md,
		}
	}
	store := newDoltliteStoreWithIssues(t, []testDoltliteIssue{
		issue("dl-value", 0, map[string]string{"k": "v"}),
		issue("dl-empty", time.Minute, map[string]string{"k": ""}),
		issue("dl-absent", 2*time.Minute, map[string]string{"other": "v"}),
		issue("dl-nometa", 3*time.Minute, nil),
	})

	got, err := store.List(ListQuery{Type: "task", HasMetadataKey: "k", IncludeClosed: true, Sort: SortCreatedAsc})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var ids []string
	for _, b := range got {
		ids = append(ids, b.ID)
	}
	if len(ids) != 2 || ids[0] != "dl-value" || ids[1] != "dl-empty" {
		t.Fatalf("List ids = %v, want [dl-value dl-empty]", ids)
	}

	limited, err := store.List(ListQuery{Type: "task", HasMetadataKey: "k", IncludeClosed: true, Sort: SortCreatedDesc, Limit: 1})
	if err != nil {
		t.Fatalf("limited List: %v", err)
	}
	if len(limited) != 1 || limited[0].ID != "dl-empty" {
		t.Fatalf("limited List = %+v, want the newest row that carries the key (dl-empty)", limited)
	}
}

// TestDoltliteWispsOnlyLimitedListHasMetadataKeyFindsOlderMatch pins the
// single-table-set read: a wisps-only read touches one table set, so only the
// HasMetadataKey clause keeps the per-table SQL LIMIT from cutting rows before
// the Go-side key filter. The newest wisp lacks the key and the older one has
// it; a LIMIT 1 taken first would fetch only the newest and the filter would
// then drop it, returning nothing.
func TestDoltliteWispsOnlyLimitedListHasMetadataKeyFindsOlderMatch(t *testing.T) {
	created := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	wisp := func(id string, offset time.Duration, md map[string]string) testDoltliteIssue {
		return testDoltliteIssue{
			ID: id, Title: id, Status: "open", IssueType: "task",
			CreatedAt: created.Add(offset), UpdatedAt: created.Add(offset),
			Metadata: md, Ephemeral: true,
		}
	}
	store := newDoltliteStoreWithRows(t, nil, []testDoltliteIssue{
		wisp("dl-w-old-keyed", 0, map[string]string{"k": "v"}),
		wisp("dl-w-new-plain", time.Minute, map[string]string{"other": "v"}),
	})

	got, err := store.List(ListQuery{
		Type:           "task",
		HasMetadataKey: "k",
		TierMode:       TierWisps,
		Sort:           SortCreatedDesc,
		Limit:          1,
	})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].ID != "dl-w-old-keyed" {
		t.Fatalf("List = %+v, want exactly dl-w-old-keyed (the only wisp carrying the key)", got)
	}
}
