//go:build gascity_native_beads

package beads

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// A DoltLite row whose gc.exclude_claimants is not a JSON string fails Get
// with ErrMetadataParse (never ErrNotFound or a coerced value), and a list
// read omits it while returning the other rows as a partial result.
func TestDoltliteRejectsNonStringExcludeClaimants(t *testing.T) {
	for _, value := range []string{`42`, `["alice","bob"]`, `true`, `null`} {
		t.Run(value, func(t *testing.T) {
			store := newDoltliteStoreWithMalformedExclusion(t, value)

			got, err := store.Get("gc-bad")
			if !errors.Is(err, ErrMetadataParse) {
				t.Fatalf("Get(gc-bad) = %+v, %v; want an error wrapping ErrMetadataParse", got.Metadata, err)
			}
			if errors.Is(err, ErrNotFound) {
				t.Fatalf("Get(gc-bad) error %v reads as ErrNotFound; the bead exists", err)
			}

			for _, query := range []ListQuery{
				{AllowScan: true},
				{AllowScan: true, TierMode: TierBoth, Limit: 5},
			} {
				list, err := store.List(query)
				if len(list) != 1 || list[0].ID != "gc-good" || list[0].Metadata[beadmeta.ExcludeClaimantsMetadataKey] != "alice" {
					t.Fatalf("List(%+v) = %+v, want only gc-good with its exclusion", query, list)
				}
				if !IsPartialResult(err) || !errors.Is(err, ErrMetadataParse) {
					t.Fatalf("List(%+v) error = %v, want a PartialResultError wrapping ErrMetadataParse", query, err)
				}
			}
		})
	}
}

// newDoltliteStoreWithMalformedExclusion builds a DoltLite read store holding
// gc-good, which excludes alice, and gc-bad, whose stored gc.exclude_claimants
// is the raw JSON value.
func newDoltliteStoreWithMalformedExclusion(t *testing.T, value string) *DoltliteReadStore {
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
		ID: "gc-bad", Title: "bad", Status: "open", IssueType: "task", Priority: 2, CreatedAt: created, UpdatedAt: created,
	})
	insertTestDoltliteIssue(t, db, "issues", "labels", "dependencies", testDoltliteIssue{
		ID: "gc-good", Title: "good", Status: "open", IssueType: "task", Priority: 2, CreatedAt: created.Add(time.Minute), UpdatedAt: created,
		Metadata: map[string]string{beadmeta.ExcludeClaimantsMetadataKey: "alice"},
	})
	raw := `{"` + beadmeta.ExcludeClaimantsMetadataKey + `":` + value + `}`
	if _, err := db.Exec(`UPDATE issues SET metadata = ? WHERE id = ?`, raw, "gc-bad"); err != nil {
		t.Fatalf("store malformed metadata: %v", err)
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

// A malformed gc.exclude_claimants on one ready bead does not blank the ready
// frontier: Ready returns the other ready beads with a PartialResultError, and
// a frontier holding only the malformed bead reports the refusal instead of a
// clean "no work".
func TestDoltliteReadyKeepsGoodBeadNextToMalformedExclusion(t *testing.T) {
	store := newDoltliteStoreWithMalformedExclusion(t, `["alice","bob"]`)

	ready, err := store.Ready()
	if len(ready) != 1 || ready[0].ID != "gc-good" {
		t.Fatalf("Ready() = %+v, want only gc-good", ready)
	}
	if !IsPartialResult(err) || !errors.Is(err, ErrMetadataParse) {
		t.Fatalf("Ready() error = %v, want a PartialResultError wrapping ErrMetadataParse", err)
	}

	writer := openTestDoltliteWriter(t, store.db)
	defer writer.Close() //nolint:errcheck // test cleanup
	if _, err := writer.Exec(`UPDATE issues SET status = 'closed' WHERE id = ?`, "gc-good"); err != nil {
		t.Fatalf("close gc-good: %v", err)
	}
	ready, err = store.Ready()
	if len(ready) != 0 {
		t.Fatalf("Ready() after closing gc-good = %+v, want no beads", ready)
	}
	if !errors.Is(err, ErrMetadataParse) {
		t.Fatalf("Ready() with only the malformed bead error = %v, want ErrMetadataParse", err)
	}
}
