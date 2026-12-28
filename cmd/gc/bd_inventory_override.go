package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/gastownhall/gascity/internal/fsys"
)

// The override file: an operator's record that one bd binary (exact path and
// sha256) in a pinned bd series may be admitted although neither the exact
// rule nor the pinned-subset rule admits it, with the commands and flags it
// changed refused (the quarantine, recomputed at every admission, never read
// from here). `gc storage vouch-bd --override` will write it; this gc only
// defines the record.
//
// It is a separate file from the vouch, by design: every gc since the vouch
// reads .gc/bd-inventory-vouch.json and admits a binary whose path, sha256,
// inventory set and inventory match, with no quarantine. An override must
// never be readable that way, so it lives in its own file, under its own
// top-level key ("overrides", not "vouches"), and names its inventory
// series_inventory, never inventory, with no inventory_set: even copied into
// the vouch file, no older gc matches it (TestBdTrustNewRecordsRefusedByLegacyGc).

// bdOverride is one overridden binary.
type bdOverride struct {
	BinaryPath string `json:"binary_path"`
	SHA256     string `json:"sha256"`
	// Version is the version the binary reported (bd version).
	Version string `json:"version"`
	// SeriesInventory is the pinned inventory of the binary's series that
	// argv resolves against.
	SeriesInventory string `json:"series_inventory"`
	Note            string `json:"note,omitempty"`
	// Reasons are why the pinned-subset rule refused the binary when the
	// override was written; for display only.
	Reasons   []string  `json:"reasons,omitempty"`
	WrittenAt time.Time `json:"written_at"`
	// WrittenBy is advisory: it comes from the environment.
	WrittenBy string `json:"written_by"`
}

type bdOverrideFile struct {
	Overrides []bdOverride `json:"overrides"`
}

func bdOverridePath(cityPath string) string {
	return filepath.Join(cityPath, ".gc", "bd-inventory-override.json")
}

// loadBdOverrides reads the city's overrides. A missing file is no
// overrides; an unreadable or malformed one is an error.
func loadBdOverrides(cityPath string) ([]bdOverride, error) {
	data, err := os.ReadFile(bdOverridePath(cityPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f bdOverrideFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s does not parse: %w", bdOverridePath(cityPath), err)
	}
	return f.Overrides, nil
}

// writeBdOverride records o, replacing any override for the same binary
// path, under the verdict cache's lock (the vouch's lock).
func writeBdOverride(cityPath string, o bdOverride) error {
	unlock, err := lockBdTrustCache(cityPath)
	if err != nil {
		return err
	}
	defer unlock()
	overrides, err := loadBdOverrides(cityPath)
	if err != nil {
		overrides = nil // a malformed file is replaced, not merged
	}
	kept := overrides[:0]
	for _, old := range overrides {
		if old.BinaryPath != o.BinaryPath {
			kept = append(kept, old)
		}
	}
	kept = append(kept, o)
	sort.Slice(kept, func(i, j int) bool { return kept[i].BinaryPath < kept[j].BinaryPath })
	data, err := json.MarshalIndent(bdOverrideFile{Overrides: kept}, "", "  ")
	if err != nil {
		return err
	}
	path := bdOverridePath(cityPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsys.WriteFileIfChangedAtomic(fsys.OSFS{}, path, append(data, '\n'), 0o644)
}
