//go:build gascity_native_beads

package beads

import (
	"testing"
	"time"
)

// HasMetadataKey is applied Go-side by the doltlite read store, so every SQL
// row cut that runs before that filter has to be disabled for it, the same way
// it is for the exact Metadata filter.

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
