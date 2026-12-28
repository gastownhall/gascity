package beads

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/fsys"
)

func TestMemoryBackedReadyReturnsCanonicalPrefixes(t *testing.T) {
	all := []string{"gc-urgent-early", "gc-urgent-late", "gc-no-history", "gc-a-tie", "gc-z-tie", "gc-nil-late", "gc-low"}
	for _, name := range []string{"MemStore", "FileStore"} {
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				name  string
				query ReadyQuery
				want  []string
			}{
				{"default", ReadyQuery{}, all},
				{"one", ReadyQuery{Limit: 1}, all[:1]},
				{"two", ReadyQuery{Limit: 2}, all[:2]},
				{"oversized", ReadyQuery{Limit: 100}, all},
				{"negative-is-unlimited", ReadyQuery{Limit: -1}, all},
				{"both-tiers", ReadyQuery{TierMode: TierBoth}, append([]string{"gc-wisp"}, all...)},
				{"both-tiers-prefix", ReadyQuery{TierMode: TierBoth, Limit: 2}, []string{"gc-wisp", "gc-urgent-early"}},
				{"wisps", ReadyQuery{TierMode: TierWisps}, []string{"gc-wisp", "gc-no-history"}},
				{"wisps-prefix", ReadyQuery{TierMode: TierWisps, Limit: 1}, []string{"gc-wisp"}},
				{"assignee", ReadyQuery{Assignee: "worker"}, all[1:]},
				{"assignee-prefix", ReadyQuery{Assignee: "worker", Limit: 2}, all[1:3]},
				{"absent-assignee", ReadyQuery{Assignee: "nobody", Limit: 1}, nil},
			} {
				t.Run(tc.name, func(t *testing.T) {
					store := seededMemoryReadyStore(t, name, canonicalMemoryReadyRows(), nil)
					rows, err := store.Ready(tc.query)
					if err != nil {
						t.Fatalf("Ready(%+v): %v", tc.query, err)
					}
					if got := memoryReadyIDs(rows); !slices.Equal(got, tc.want) {
						t.Fatalf("Ready(%+v) IDs = %v, want canonical prefix %v", tc.query, got, tc.want)
					}
				})
			}
		})
	}
}

func TestMemoryBackedCachedReadyPreservesStepVerdictsAfterRescan(t *testing.T) {
	for _, name := range []string{"MemStore", "FileStore"} {
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				name     string
				metadata map[string]string
				want     []string
			}{
				{"blocked-work", map[string]string{beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked}, nil},
				{"passed-step", map[string]string{
					beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked,
					beadmeta.StepRefMetadataKey:     "review",
					beadmeta.OutcomeMetadataKey:     beadmeta.OutcomePass,
				}, []string{"gc-dependent"}},
				{"pass-without-step", map[string]string{
					beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked,
					beadmeta.OutcomeMetadataKey:     beadmeta.OutcomePass,
				}, nil},
			} {
				t.Run(tc.name, func(t *testing.T) {
					store := seededMemoryReadyStore(t, name, []Bead{
						{ID: "gc-dependent", Title: "dependent", Type: "task", Status: "open"},
						{ID: "gc-blocker", Title: "blocker", Type: "task", Status: "open"},
					}, []Dep{{IssueID: "gc-dependent", DependsOnID: "gc-blocker", Type: "blocks"}})
					cache := NewCachingStoreForTest(store, nil)
					if err := cache.Prime(context.Background()); err != nil {
						t.Fatalf("Prime: %v", err)
					}
					if _, err := store.CloseAll([]string{"gc-blocker"}, tc.metadata); err != nil {
						t.Fatalf("CloseAll: %v", err)
					}
					cache.ReconcileForTest()
					rows, err := cache.ReadyContext(context.Background())
					if err != nil {
						t.Fatalf("cached ReadyContext after blocker eviction: %v", err)
					}
					if got := memoryReadyIDs(rows); !slices.Equal(got, tc.want) {
						t.Fatalf("cached ready IDs after blocker eviction = %v, want %v", got, tc.want)
					}
				})
			}
		})
	}
}

func TestFileStoreReadyProjectionRefreshesAcrossOpenInstances(t *testing.T) {
	for _, removing := range []bool{false, true} {
		name := "external-add"
		if removing {
			name = "external-remove"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "beads.json")
			writer := openMemoryReadyFile(t, path)
			target, err := writer.Create(Bead{Title: "dependent"})
			if err != nil {
				t.Fatal(err)
			}
			if removing {
				if err := writer.DepAdd(target.ID, "foreign-1", "blocks"); err != nil {
					t.Fatal(err)
				}
			}
			reader := openMemoryReadyFile(t, path)
			if removing {
				err = writer.DepRemove(target.ID, "foreign-1")
			} else {
				err = writer.DepAdd(target.ID, "foreign-1", "blocks")
			}
			if err != nil {
				t.Fatal(err)
			}
			// Call the FileStore capability before any reader method refreshes
			// its embedded MemStore. A promoted projection would be stale here.
			projection, ok := any(reader).(readyProjectionEnrichmentStore)
			if !ok {
				t.Fatal("FileStore cannot project the fresh missing-blocker readiness verdict for its cache")
			}
			rows, err := projection.enrichReadyProjectionForCache([]Bead{target})
			if err != nil {
				t.Fatalf("project after external dependency change: %v", err)
			}
			if len(rows) != 1 || rows[0].ID != target.ID || rows[0].IsBlocked == nil || *rows[0].IsBlocked != !removing {
				t.Fatalf("fresh projection = %+v, want %s with IsBlocked=%v", rows, target.ID, !removing)
			}
		})
	}
}

func TestFileStoreReadyProjectionReportsRefreshErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "beads.json")
	store := openMemoryReadyFile(t, path)
	target, err := store.Create(Bead{Title: "dependent"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("invalid store JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	projection, ok := any(store).(readyProjectionEnrichmentStore)
	if !ok {
		t.Fatal("FileStore cannot report a failed refresh of its cache readiness projection")
	}
	if _, err := projection.enrichReadyProjectionForCache([]Bead{target}); err == nil {
		t.Fatal("ready projection succeeded after corrupt on-disk JSON replaced the store")
	}
}

func canonicalMemoryReadyRows() []Bead {
	early := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	late := early.Add(time.Minute)
	zero, one, two, three := 0, 1, 2, 3
	future := time.Date(9999, time.January, 1, 0, 0, 0, 0, time.UTC)
	return []Bead{
		{ID: "gc-low", Type: "task", Status: "open", Priority: &three, CreatedAt: early, Assignee: "worker"},
		{ID: "gc-nil-late", Type: "task", Status: "open", CreatedAt: late, Assignee: "worker"},
		{ID: "gc-z-tie", Type: "task", Status: "open", Priority: &two, CreatedAt: early, Assignee: "worker"},
		{ID: "gc-urgent-late", Type: "task", Status: "open", Priority: &zero, CreatedAt: late, Assignee: "worker"},
		{ID: "gc-urgent-early", Type: "task", Status: "open", Priority: &zero, CreatedAt: early, Assignee: "other"},
		{ID: "gc-a-tie", Type: "task", Status: "open", CreatedAt: early, Assignee: "worker"},
		{ID: "gc-no-history", Type: "task", Status: "open", Priority: &one, CreatedAt: early, NoHistory: true, Assignee: "worker"},
		{ID: "gc-wisp", Type: "task", Status: "open", Priority: &zero, CreatedAt: early.Add(-time.Minute), Ephemeral: true, Assignee: "worker"},
		{ID: "gc-deferred", Type: "task", Status: "open", Priority: &zero, CreatedAt: early, DeferUntil: &future},
		{ID: "gc-message", Type: "message", Status: "open", Priority: &zero, CreatedAt: early},
		{ID: "gc-session", Type: "task", Status: "open", Priority: &zero, CreatedAt: early, Labels: []string{"gc:session"}},
	}
}

func seededMemoryReadyStore(t *testing.T, name string, rows []Bead, deps []Dep) Store {
	t.Helper()
	if name == "MemStore" {
		return NewMemStoreFrom(len(rows), rows, deps)
	}
	// Persist fixed timestamps: Create deliberately replaces caller CreatedAt.
	path := filepath.Join(t.TempDir(), "beads.json")
	data, err := json.Marshal(fileData{Seq: len(rows), Beads: rows, Deps: deps})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return openMemoryReadyFile(t, path)
}

func openMemoryReadyFile(t *testing.T, path string) *FileStore {
	t.Helper()
	store, err := OpenFileStore(fsys.OSFS{}, path)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func memoryReadyIDs(rows []Bead) []string {
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids
}
