//go:build gascity_native_beads

package beads

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// A DoltLite row whose stored gc.exclude_claimants is not a JSON string stays
// readable and reads as excluding every claimant: Get returns it, and list and
// ready reads return it beside the other rows as a complete result, so the
// read cache and the controller's demand reads see no partial read. A stored
// null reads as no value.
func TestDoltliteReadsStoredExcludeClaimants(t *testing.T) {
	for _, tc := range storedExclusionCases {
		t.Run(tc.name, func(t *testing.T) {
			store := newDoltliteStoreWithStoredExclusion(t, tc.metadata)

			got, err := store.Get("gc-bead")
			if err != nil {
				t.Fatalf("Get(gc-bead): %v", err)
			}
			checkStoredExclusion(t, "DoltLite Get", got.Metadata, tc.present, tc.want)

			for _, query := range []ListQuery{
				{AllowScan: true},
				{AllowScan: true, TierMode: TierBoth, Limit: 5},
			} {
				list, err := store.List(query)
				if err != nil {
					t.Fatalf("List(%+v): %v", query, err)
				}
				checkDoltliteStoredExclusionRows(t, "List", list, tc.present, tc.want)
			}
			ready, err := store.Ready()
			if err != nil {
				t.Fatalf("Ready(): %v", err)
			}
			checkDoltliteStoredExclusionRows(t, "Ready", ready, tc.present, tc.want)
		})
	}
}

// checkDoltliteStoredExclusionRows fails t unless rows are gc-bead, rendered as
// the stored case requires, and gc-good with its own exclusion.
func checkDoltliteStoredExclusionRows(t *testing.T, read string, rows []Bead, present bool, want string) {
	t.Helper()
	if len(rows) != 2 {
		t.Fatalf("%s = %+v, want gc-bead and gc-good", read, rows)
	}
	for _, b := range rows {
		switch b.ID {
		case "gc-bead":
			checkStoredExclusion(t, "DoltLite "+read, b.Metadata, present, want)
		case "gc-good":
			if b.Metadata[beadmeta.ExcludeClaimantsMetadataKey] != "carol" {
				t.Fatalf("%s gc-good %s = %q, want carol", read, beadmeta.ExcludeClaimantsMetadataKey, b.Metadata[beadmeta.ExcludeClaimantsMetadataKey])
			}
		default:
			t.Fatalf("%s returned unexpected bead %s", read, b.ID)
		}
	}
}

// newDoltliteStoreWithStoredExclusion builds a DoltLite read store holding
// gc-good, which excludes carol, and gc-bead, whose stored metadata column is
// the raw JSON object metadata.
func newDoltliteStoreWithStoredExclusion(t *testing.T, metadata string) *DoltliteReadStore {
	t.Helper()
	dir := t.TempDir()
	beadsDir := filepath.Join(dir, ".beads")
	dbDir := filepath.Join(beadsDir, "doltlite")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatalf("mkdir doltlite dir: %v", err)
	}
	meta := []byte(`{"backend":"doltlite","database":"doltlite","dolt_database":"hq"}`)
	if err := os.WriteFile(filepath.Join(beadsDir, "metadata.json"), meta, 0o600); err != nil {
		t.Fatalf("write metadata: %v", err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dbDir, "hq.db")+"?_busy_timeout=10000")
	if err != nil {
		t.Fatalf("open doltlite fixture db: %v", err)
	}
	defer db.Close() //nolint:errcheck // test cleanup
	createTestDoltliteSchema(t, db)
	created := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	insertTestDoltliteIssue(t, db, "issues", "labels", "dependencies", testDoltliteIssue{
		ID: "gc-bead", Title: "bead", Status: "open", IssueType: "task", Priority: 2, CreatedAt: created, UpdatedAt: created,
	})
	insertTestDoltliteIssue(t, db, "issues", "labels", "dependencies", testDoltliteIssue{
		ID: "gc-good", Title: "good", Status: "open", IssueType: "task", Priority: 2, CreatedAt: created.Add(time.Minute), UpdatedAt: created,
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "carol"},
	})
	if _, err := db.Exec(`UPDATE issues SET metadata = ? WHERE id = ?`, metadata, "gc-bead"); err != nil {
		t.Fatalf("store raw metadata: %v", err)
	}
	backing := NewBdStore(dir, func(string, string, ...string) ([]byte, error) {
		t.Fatal("backing bd runner should not be called by DoltLite read tests")
		return nil, nil
	})
	store, err := NewDoltliteReadStore(dir, backing)
	if err != nil {
		t.Fatalf("NewDoltliteReadStore: %v", err)
	}
	t.Cleanup(func() { _ = store.CloseStore() })
	return store
}
