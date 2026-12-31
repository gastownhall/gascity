package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/fsys"
)

// hookWithheldMemo remembers reads past withheld rows that found nothing to
// claim (claimPastWithheldRows), so a session polling a store whose windows
// the veto fills does not read past the same rows on every claim. An entry
// answers for its key only while the rows the veto withheld and the store's
// first answer are those it recorded, and for one TTL.
type hookWithheldMemo interface {
	// fresh reports how long ago a read past withheld for key, whose store
	// first answered frontier, found nothing to claim, and whether that is
	// still within the TTL at now.
	fresh(key, withheld, frontier string, now time.Time) (time.Duration, bool)
	// record notes, at now, that a read past withheld found nothing to claim.
	record(key, withheld, frontier string, now time.Time)
}

func hookWithheldMemoFresh(m hookWithheldMemo, key, withheld, frontier string, now time.Time) (time.Duration, bool) {
	if m == nil {
		return 0, false
	}
	return m.fresh(key, withheld, frontier, now)
}

func hookWithheldMemoRecord(m hookWithheldMemo, key, withheld, frontier string, now time.Time) {
	if m != nil {
		m.record(key, withheld, frontier, now)
	}
}

// hookWithheldMemoFileName is the memo's file under the city's runtime
// directory.
const hookWithheldMemoFileName = "hook-claim-withheld.json"

// hookWithheldMemoEntry is one remembered read past withheld rows.
type hookWithheldMemoEntry struct {
	Withheld string    `json:"withheld"`
	Frontier string    `json:"frontier"`
	At       time.Time `json:"at"`
}

// hookWithheldMemoFile keeps the memo in one file per city, since every claim
// is its own process. It is best-effort: a file that cannot be read remembers
// nothing, a write that fails is dropped, and two claims writing at once keep
// one of their entries. Each write drops the entries past the TTL.
type hookWithheldMemoFile struct {
	path string
	ttl  time.Duration
}

// newHookWithheldMemoFile is the memo of the city at cityPath, its entries
// fresh for ttl: one patrol interval, the cadence the controller re-counts
// demand at. Nil without a city or a TTL.
func newHookWithheldMemoFile(cityPath string, ttl time.Duration) hookWithheldMemo {
	if cityPath == "" || ttl <= 0 {
		return nil
	}
	return &hookWithheldMemoFile{path: filepath.Join(citylayout.RuntimeDataDir(cityPath), hookWithheldMemoFileName), ttl: ttl}
}

func (m *hookWithheldMemoFile) load() map[string]hookWithheldMemoEntry {
	entries := map[string]hookWithheldMemoEntry{}
	data, err := os.ReadFile(m.path)
	if err != nil {
		return entries
	}
	if err := json.Unmarshal(data, &entries); err != nil || entries == nil {
		return map[string]hookWithheldMemoEntry{}
	}
	return entries
}

func (m *hookWithheldMemoFile) fresh(key, withheld, frontier string, now time.Time) (time.Duration, bool) {
	entry, ok := m.load()[key]
	if !ok || entry.Withheld != withheld || entry.Frontier != frontier {
		return 0, false
	}
	age := now.Sub(entry.At)
	return age, age >= 0 && age < m.ttl
}

func (m *hookWithheldMemoFile) record(key, withheld, frontier string, now time.Time) {
	entries := m.load()
	for k, entry := range entries {
		if age := now.Sub(entry.At); age < 0 || age >= m.ttl {
			delete(entries, k)
		}
	}
	entries[key] = hookWithheldMemoEntry{Withheld: withheld, Frontier: frontier, At: now.UTC()}
	data, err := json.Marshal(entries)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return
	}
	_ = fsys.WriteFileAtomic(fsys.OSFS{}, m.path, data, 0o600)
}
