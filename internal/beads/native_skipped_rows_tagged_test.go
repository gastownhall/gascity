//go:build gascity_native_beads

package beads_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	beadslib "github.com/steveyegge/beads"
)

// The native-tag lane requires the TestDoltlite prefix. This witness opens
// an embedded workspace and exercises its NativeDoltStore adapter. The branch
// matrix lives in the shared suite; here the unreadable row is actually
// persisted by the linked library, in a temporary store with no SKIP.
func TestDoltliteNativeSkippedRowsStoredFixture(t *testing.T) {
	root := t.TempDir()
	storage, err := beads.OpenNativeStorage(t.Context(), root, nil)
	if err != nil {
		t.Fatalf("open native fixture storage: %v", err)
	}
	t.Cleanup(func() {
		if err := storage.Close(); err != nil {
			t.Errorf("close fixture storage: %v", err)
		}
	})
	if err := storage.SetConfig(t.Context(), "issue_prefix", "sr"); err != nil {
		t.Fatal(err)
	}
	for _, row := range []*beadslib.Issue{
		{ID: "sr-ok", Title: "readable", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask},
		{ID: "sr-bad", Title: "PRIVATE-SKIPPED-ROW", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask, Metadata: json.RawMessage(`["PRIVATE-SKIPPED-ROW"]`)},
		{ID: "sr-closed", Title: "PRIVATE-SKIPPED-ROW", Status: beadslib.StatusClosed, IssueType: beadslib.TypeTask, Metadata: json.RawMessage(`["PRIVATE-SKIPPED-ROW"]`)},
	} {
		if err := storage.CreateIssue(t.Context(), row, "skipped-rows-test"); err != nil {
			t.Fatalf("seed %s: %v", row.ID, err)
		}
	}
	store := beads.NewNativeDoltStoreOverStorageForTest(storage)
	rows, err := store.List(beads.ListQuery{AllowScan: true, TierMode: beads.TierBoth})
	if err != nil || len(rows) != 1 || rows[0].ID != "sr-ok" {
		t.Fatalf("fixture List = %v err=%v; want sr-ok alone", rows, err)
	}
	reader := beadstest.RequireSkippedRowReader(t, store)
	got, err := reader.SkippedRows(t.Context())
	if err != nil || !reflect.DeepEqual(got, map[string]string{"sr-bad": "metadata-not-object"}) {
		t.Fatalf("stored native row report = %v err=%v, want sr-bad alone", got, err)
	}
}
