package packman

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/gastownhall/gascity/internal/config"
)

// Pruning invariants. Pruning reads reference sources, lock pins and cache
// entries under the same cache lock that covers removal: exclusive for apply,
// shared for a dry run. Keep registry selection inside that boundary. City
// locks cover the combined root and rig import closure; suspended cities remain
// reference sources. Rollback policy belongs to the caller, which supplies
// explicit protected lock files.
//
// Validate every protected lock before deleting anything. Missing or invalid
// protected locks refuse the pass. Take one process snapshot under the cache
// lock after classification and before removals. Inspect cwd, file descriptors
// and mappings for processes the caller can inspect. Permission-denied
// processes owned by another UID are counted by UID in the receipt; root has no
// exemption. Other incomplete inspection retains entries with a cause,
// including on unsupported platforms. Other mount namespaces are out of scope.
// The snapshot is not a lease against subsequent unrelated process opens.
//
// Receipts distinguish reference, protected-lock, age and process retention. A
// failed removal stays would-prune with RemovalError set and contributes no
// freed bytes; return the partial receipt together with the error. Live-use
// subprocess fixtures use the test binary with explicit readiness and cleanup;
// inject inspection failures in unit tests.

// PruneDecision records why a cache entry was retained or selected for removal.
type PruneDecision string

// Cache retention and removal outcomes, shared by text and JSON receipts.
const (
	PruneReferenced           PruneDecision = "kept-referenced"
	PruneProtectedLock        PruneDecision = "kept-protected-lock"
	PruneAge                  PruneDecision = "kept-age"
	PruneInUse                PruneDecision = "kept-in-use"
	PruneInspectionIncomplete PruneDecision = "kept-inspection-incomplete"
	PruneRemoved              PruneDecision = "pruned"
	PruneWouldRemove          PruneDecision = "would-prune"
)

// PruneReference identifies a city lock or an explicitly protected lock file.
// A missing city lock is empty; a missing protected lock refuses the pass.
type PruneReference struct {
	Path      string `json:"path"`
	CityRoot  string `json:"city_root,omitempty"`
	Protected bool   `json:"protected"`
	Missing   bool   `json:"missing,omitempty"`
}

// PruneEntry describes a cache clone and its final decision. A failed removal
// remains would-prune, with RemovalError set; it never counts as freed bytes.
type PruneEntry struct {
	Name         string        `json:"name"`
	Path         string        `json:"path"`
	Bytes        int64         `json:"bytes"`
	ModTime      time.Time     `json:"mtime"`
	Referenced   bool          `json:"referenced"`
	Decision     PruneDecision `json:"decision"`
	Cause        string        `json:"cause"`
	RemovalError string        `json:"removal_error,omitempty"`
}

// PruneResult is the receipt for one lock-consistent cache prune pass.
type PruneResult struct {
	CacheRoot            string               `json:"cache_root"`
	ReferenceSources     []PruneReference     `json:"reference_sources"`
	KeepDays             int                  `json:"keep_days"`
	Mode                 string               `json:"mode"`
	Entries              []PruneEntry         `json:"entries"`
	FreedBytes           int64                `json:"freed_bytes"`
	UninspectedProcesses UninspectedProcesses `json:"uninspected_processes"`
	// Kept and Pruned are convenient views over Entries for text consumers.
	Kept    []PruneEntry `json:"-"`
	Pruned  []PruneEntry `json:"-"`
	Applied bool         `json:"-"`
}

func classifyPruneEntries(cacheRoot string, referenced map[string]bool, keepDays int, now time.Time) ([]PruneEntry, []PruneEntry, error) {
	dirents, err := os.ReadDir(cacheRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("reading repo cache root %q: %w", cacheRoot, err)
	}
	var keep, prune []PruneEntry
	cutoff := now.Add(-time.Duration(keepDays) * 24 * time.Hour)
	for _, d := range dirents {
		if !d.IsDir() {
			continue
		}
		path := filepath.Join(cacheRoot, d.Name())
		info, err := d.Info()
		if err != nil {
			return nil, nil, fmt.Errorf("stat repo cache entry %q: %w", path, err)
		}
		size, err := dirSize(path)
		if err != nil {
			return nil, nil, err
		}
		entry := PruneEntry{Name: d.Name(), Path: path, Bytes: size, ModTime: info.ModTime(), Referenced: referenced[d.Name()], Decision: PruneWouldRemove, Cause: "unreferenced and outside the age guard"}
		switch {
		case entry.Referenced:
			entry.Decision = PruneReferenced
			entry.Cause = "pinned by a city packs.lock"
		case keepDays > 0 && entry.ModTime.After(cutoff):
			entry.Decision = PruneAge
			entry.Cause = fmt.Sprintf("modified within %d days", keepDays)
		}
		if entry.Decision != PruneWouldRemove {
			keep = append(keep, entry)
		} else {
			prune = append(prune, entry)
		}
	}
	return keep, prune, nil
}

// Prune loads all reference sources and their pins under the cache lock, then
// takes one process snapshot before any deletion (or dry-run reporting).
// The source callback must not acquire the cache lock itself. Apply holds the
// exclusive lock; dry runs hold a shared lock. Incomplete process inspection,
// including unsupported non-Linux platforms, retains the candidate with a cause.
func Prune(cacheRoot string, references func() ([]PruneReference, error), keepDays int, apply bool) (PruneResult, error) {
	return pruneWithSnapshot(cacheRoot, references, keepDays, apply, inspectCacheSnapshot, os.RemoveAll)
}

func prune(cacheRoot string, references func() ([]PruneReference, error), keepDays int, apply bool, inspect func(string) (bool, string, error), remove func(string) error) (PruneResult, error) {
	return pruneWithSnapshot(cacheRoot, references, keepDays, apply, func(string) processSnapshot {
		return processSnapshot{inspectOverride: inspect, uninspected: UninspectedProcesses{UIDs: []int{}}}
	}, remove)
}

func pruneWithSnapshot(cacheRoot string, references func() ([]PruneReference, error), keepDays int, apply bool, scan func(string) processSnapshot, remove func(string) error) (PruneResult, error) {
	result := PruneResult{UninspectedProcesses: UninspectedProcesses{UIDs: []int{}}, KeepDays: keepDays, Mode: "dry-run", Applied: apply, Entries: []PruneEntry{}, ReferenceSources: []PruneReference{}}
	if apply {
		result.Mode = "applied"
	}
	if keepDays < 0 {
		return result, fmt.Errorf("keep-days must be >= 0")
	}
	var err error
	result.CacheRoot, err = filepath.Abs(cacheRoot)
	if err != nil {
		return result, fmt.Errorf("resolving cache root: %w", err)
	}
	run := func() error {
		if references == nil {
			return fmt.Errorf("reference source loader is required")
		}
		sources, err := references()
		if err != nil {
			return fmt.Errorf("loading reference sources: %w", err)
		}
		current := map[string]string{}
		protected := map[string]string{}
		all := map[string]bool{}
		// Validate every source before classifying or deleting anything.
		for _, source := range sources {
			source.Path, err = filepath.Abs(source.Path)
			if err != nil {
				return fmt.Errorf("resolving reference path: %w", err)
			}
			data, readErr := os.ReadFile(source.Path)
			if readErr != nil {
				if !source.Protected && os.IsNotExist(readErr) {
					source.Missing = true
					result.ReferenceSources = append(result.ReferenceSources, source)
					continue
				}
				return fmt.Errorf("reading reference lock %q: %w", source.Path, readErr)
			}
			var lock Lockfile
			md, err := toml.Decode(string(data), &lock)
			if err != nil {
				return fmt.Errorf("parsing reference lock %q: %w", source.Path, err)
			}
			if lock.Schema != LockfileSchema || len(md.Undecoded()) != 0 {
				return fmt.Errorf("invalid reference lock %q: expected packs.lock schema %d with no unknown fields", source.Path, LockfileSchema)
			}
			for name, pin := range lock.Packs {
				if pin.Commit == "" {
					return fmt.Errorf("reference lock %q: source %q is missing commit", source.Path, name)
				}
				key := RepoCacheKey(name, pin.Commit)
				all[key] = true
				if source.Protected {
					protected[key] = source.Path
				} else {
					current[key] = source.Path
				}
			}
			result.ReferenceSources = append(result.ReferenceSources, source)
		}
		keep, candidates, err := classifyPruneEntries(result.CacheRoot, all, keepDays, time.Now())
		if err != nil {
			return err
		}
		for _, entry := range keep {
			if source, ok := current[entry.Name]; ok {
				entry.Cause = "pinned by " + source
			} else if source, ok := protected[entry.Name]; ok {
				entry.Decision = PruneProtectedLock
				entry.Cause = "pinned by protected lock " + source
				entry.Referenced = false
			}
			result.Kept = append(result.Kept, entry)
			result.Entries = append(result.Entries, entry)
		}
		var removalErrors []error
		var snapshot processSnapshot
		if len(candidates) > 0 {
			snapshot = scan(result.CacheRoot)
			result.UninspectedProcesses = snapshot.uninspected
		}
		for _, entry := range candidates {
			used, cause, err := snapshot.inspect(entry.Path)
			switch {
			case used:
				entry.Decision = PruneInUse
				entry.Cause = cause
			case err != nil:
				entry.Decision = PruneInspectionIncomplete
				entry.Cause = err.Error()
			default:
				if apply {
					if err := remove(entry.Path); err != nil {
						entry.RemovalError = err.Error()
						entry.Cause = "removal failed"
						removalErrors = append(removalErrors, fmt.Errorf("removing cache clone %q: %w", entry.Path, err))
					} else {
						entry.Decision = PruneRemoved
					}
				}
				if entry.RemovalError == "" {
					result.Pruned = append(result.Pruned, entry)
					result.FreedBytes += entry.Bytes
				}
			}
			if entry.Decision == PruneInUse || entry.Decision == PruneInspectionIncomplete {
				result.Kept = append(result.Kept, entry)
			}
			result.Entries = append(result.Entries, entry)
		}
		sort.Slice(result.Entries, func(i, j int) bool { return result.Entries[i].Name < result.Entries[j].Name })
		return errors.Join(removalErrors...)
	}
	if apply {
		_, err = config.WithRepoCacheWriteLock(result.CacheRoot, func() (string, error) { return "", run() })
	} else {
		err = config.WithRepoCacheReadLock(result.CacheRoot, run)
	}
	return result, err
}

// dirSize counts regular-file bytes without following symlinks outside a clone.
func dirSize(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("sizing %q: %w", root, err)
	}
	return total, nil
}
