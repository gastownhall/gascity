//go:build unix

package session_test

import (
	"crypto/sha256"
	"os"
	"reflect"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	storebindingsqlite "github.com/gastownhall/gascity/internal/storebinding/sqlite"
)

// Unix only: storebindingsqlite.ReadLegacySessionsSnapshot pins the legacy
// database by file descriptor and refuses elsewhere ("legacy sessions snapshot
// requires unix descriptor pinning"), so there is nothing for this test to read
// on Windows. The Windows gap is that refusal itself, not a test omission; the
// portable absent-database case stays in transcript_meta_legacy_test.go.

// TestPersistedTranscriptMetaSnapshotReadsLegacySessionsDB keeps the historical
// supervisor pass compatible with cities that still have their authoritative
// session identities in .gc/store/sessions.db. The current store wins an ID
// collision: the legacy database is an additive recovery source, never a way
// to overwrite the active store's identity.
func TestPersistedTranscriptMetaSnapshotReadsLegacySessionsDB(t *testing.T) {
	city := t.TempDir()
	databasePath := legacyTranscriptMetaDatabase(t, city)
	legacyTranscriptMetaInsert(t, databasePath, "legacy-codex", "codex", "codex-key")
	legacyTranscriptMetaInsert(t, databasePath, "legacy-claude", "claude", "claude-key")
	legacyTranscriptMetaInsert(t, databasePath, "current", "legacy-overwrite", "wrong-key")

	before := legacyTranscriptMetaHash(t, databasePath)
	manager := session.NewManagerWithOptions(beadstest.Sessions(beads.NewMemStoreFrom(1, []beads.Bead{{
		ID: "current", Type: session.BeadType, Status: "closed", Labels: []string{session.LabelSession},
		Metadata: map[string]string{"provider": "current-provider", "session_key": "current-key", "work_dir": "/current"},
	}}, nil)), runtime.NewFake(), session.WithCityPath(city))

	legacy, err := storebindingsqlite.ReadLegacySessionsSnapshot(city)
	if err != nil {
		t.Fatalf("ReadLegacySessionsSnapshot: %v", err)
	}
	infos, err := manager.PersistedTranscriptMetaSnapshotWithSupplemental(legacy)
	if err != nil {
		t.Fatalf("PersistedTranscriptMetaSnapshot: %v", err)
	}
	if got, want := transcriptMetaIDs(infos), []string{"current", "legacy-claude", "legacy-codex"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot IDs = %v, want %v", got, want)
	}
	byID := make(map[string]session.Info, len(infos))
	for _, info := range infos {
		byID[info.ID] = info
	}
	if got := byID["legacy-codex"]; got.Provider != "codex" || got.SessionKey != "codex-key" {
		t.Errorf("legacy Codex = %+v, want persisted exact key", got)
	}
	if got := byID["legacy-claude"]; got.Provider != "claude" || got.SessionKey != "claude-key" {
		t.Errorf("legacy Claude = %+v, want persisted exact key", got)
	}
	if got := byID["current"]; got.Provider != "current-provider" || got.SessionKey != "current-key" {
		t.Errorf("current collision row = %+v, want active-store row unchanged", got)
	}
	if after := legacyTranscriptMetaHash(t, databasePath); after != before {
		t.Fatalf("legacy sessions.db changed during snapshot: before=%x after=%x", before, after)
	}
}

func legacyTranscriptMetaHash(t *testing.T, path string) [sha256.Size]byte {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile legacy sessions db: %v", err)
	}
	return sha256.Sum256(contents)
}

func transcriptMetaIDs(infos []session.Info) []string {
	ids := make([]string, len(infos))
	for i, info := range infos {
		ids[i] = info.ID
	}
	return ids
}
