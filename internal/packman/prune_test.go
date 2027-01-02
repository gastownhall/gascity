package packman

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // Pin a timezone-data fallback for the DST regression.

	"github.com/gastownhall/gascity/internal/config"
)

// writeCacheClone creates a fake clone dir with a single file and the given mtime.
func writeCacheClone(t *testing.T, cacheRoot, name string, mtime time.Time) string {
	t.Helper()
	dir := filepath.Join(cacheRoot, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte("[pack]\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chtimes(dir, mtime, mtime); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	return dir
}

func names(entries []PruneEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name)
	}
	sort.Strings(out)
	return out
}

func TestClassifyPruneEntries(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	recent := now.Add(-1 * time.Hour)

	tests := []struct {
		name       string
		clones     map[string]time.Time // dir name -> mtime
		referenced map[string]bool
		keepDays   int
		wantKeep   []string
		wantPrune  []string
	}{
		{
			name:       "referenced kept even when old",
			clones:     map[string]time.Time{"ref": old, "orphan": old},
			referenced: map[string]bool{"ref": true},
			keepDays:   7,
			wantKeep:   []string{"ref"},
			wantPrune:  []string{"orphan"},
		},
		{
			name:       "recent unreferenced protected by keep-days",
			clones:     map[string]time.Time{"fresh": recent, "stale": old},
			referenced: map[string]bool{},
			keepDays:   7,
			wantKeep:   []string{"fresh"},
			wantPrune:  []string{"stale"},
		},
		{
			name:       "keep-days zero disables age guard",
			clones:     map[string]time.Time{"fresh": recent, "stale": old},
			referenced: map[string]bool{},
			keepDays:   0,
			wantKeep:   nil,
			wantPrune:  []string{"fresh", "stale"},
		},
		{
			name:       "all referenced",
			clones:     map[string]time.Time{"a": old, "b": recent},
			referenced: map[string]bool{"a": true, "b": true},
			keepDays:   7,
			wantKeep:   []string{"a", "b"},
			wantPrune:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cacheRoot := t.TempDir()
			for name, mtime := range tt.clones {
				writeCacheClone(t, cacheRoot, name, mtime)
			}
			keep, prune, err := classifyPruneEntries(cacheRoot, tt.referenced, tt.keepDays, now)
			if err != nil {
				t.Fatalf("classifyPruneEntries: %v", err)
			}
			if got := names(keep); !equalStrings(got, tt.wantKeep) {
				t.Errorf("kept = %v, want %v", got, tt.wantKeep)
			}
			if got := names(prune); !equalStrings(got, tt.wantPrune) {
				t.Errorf("pruned = %v, want %v", got, tt.wantPrune)
			}
		})
	}
}

func TestClassifyPruneEntriesMissingRoot(t *testing.T) {
	keep, prune, err := classifyPruneEntries(filepath.Join(t.TempDir(), "absent"), nil, 7, time.Now())
	if err != nil {
		t.Fatalf("classifyPruneEntries on missing root: %v", err)
	}
	if len(keep) != 0 || len(prune) != 0 {
		t.Fatalf("missing root should yield no entries, got keep=%d prune=%d", len(keep), len(prune))
	}
}

func TestPruneDryRunDeletesNothing(t *testing.T) {
	cacheRoot := t.TempDir()
	old := time.Now().Add(-30 * 24 * time.Hour)
	orphan := writeCacheClone(t, cacheRoot, "orphan", old)
	ref := writeCacheClone(t, cacheRoot, RepoCacheKey("https://example.com/ref", "ref"), old)

	result, err := prune(cacheRoot, pruneTestReferences(t, "ref"), 7, false, unusedCache, os.RemoveAll)
	if err != nil {
		t.Fatalf("Prune dry-run: %v", err)
	}
	if result.Applied {
		t.Fatal("dry-run reported Applied=true")
	}
	if got := names(result.Pruned); !equalStrings(got, []string{"orphan"}) {
		t.Fatalf("pruned candidates = %v, want [orphan]", got)
	}
	if result.FreedBytes <= 0 {
		t.Fatalf("FreedBytes = %d, want > 0", result.FreedBytes)
	}
	// Nothing actually removed.
	for _, dir := range []string{orphan, ref} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("dry-run removed %q: %v", dir, err)
		}
	}
}

func TestPruneApplyRemovesOnlyUnreferencedAndOld(t *testing.T) {
	cacheRoot := t.TempDir()
	now := time.Now()
	old := now.Add(-30 * 24 * time.Hour)
	recent := now.Add(-1 * time.Hour)

	orphanOld := writeCacheClone(t, cacheRoot, "orphan-old", old)
	orphanFresh := writeCacheClone(t, cacheRoot, "orphan-fresh", recent)
	referenced := writeCacheClone(t, cacheRoot, RepoCacheKey("https://example.com/ref", "ref"), old)

	result, err := prune(cacheRoot, pruneTestReferences(t, "ref"), 7, true, unusedCache, os.RemoveAll)
	if err != nil {
		t.Fatalf("Prune apply: %v", err)
	}
	if !result.Applied {
		t.Fatal("apply reported Applied=false")
	}
	if got := names(result.Pruned); !equalStrings(got, []string{"orphan-old"}) {
		t.Fatalf("pruned = %v, want [orphan-old]", got)
	}
	if _, err := os.Stat(orphanOld); !os.IsNotExist(err) {
		t.Fatalf("orphan-old should be deleted, stat err = %v", err)
	}
	for _, dir := range []string{orphanFresh, referenced} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("apply removed protected dir %q: %v", dir, err)
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func unusedCache(string) (bool, string, error) { return false, "", nil }

func pruneTestReferences(t *testing.T, commit string) func() ([]PruneReference, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), LockfileName)
	if err := os.WriteFile(path, []byte("schema = 1\n[packs.\"https://example.com/ref\"]\ncommit = \""+commit+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return func() ([]PruneReference, error) {
		return []PruneReference{{Path: path, CityRoot: filepath.Dir(path)}}, nil
	}
}

func TestPruneSnapshotAndRefusals(t *testing.T) {
	for _, apply := range []bool{false, true} {
		t.Run(fmtBool(apply), func(t *testing.T) {
			root := t.TempDir()
			old := time.Now().Add(-30 * 24 * time.Hour)
			protectedKey := RepoCacheKey("https://example.com/ref", "rollback")
			protected := writeCacheClone(t, root, protectedKey, old)
			for _, name := range []string{"busy", "incomplete", "orphan"} {
				writeCacheClone(t, root, name, old)
			}
			writeCacheClone(t, root, "fresh", time.Now())
			load := pruneTestReferences(t, "rollback")
			sources, err := load()
			if err != nil {
				t.Fatal(err)
			}
			sources[0].Protected = true
			sources[0].CityRoot = ""
			called := false
			result, err := prune(root, func() ([]PruneReference, error) {
				// A competing read cannot enter an apply pass's write lock. This also
				// proves the source callback runs after lock acquisition, without sleeps.
				probe := config.TryWithRepoCacheReadLock(root, func() error { return nil })
				if apply && !errors.Is(probe, config.ErrRepoCacheBusy) {
					t.Fatalf("reference read outside exclusive lock: %v", probe)
				}
				if !apply && probe != nil {
					t.Fatal(probe)
				}
				called = true
				return sources, nil
			}, 7, apply, func(path string) (bool, string, error) {
				switch filepath.Base(path) {
				case "busy":
					return true, "pid 42 cwd", nil
				case "incomplete":
					return false, "", os.ErrPermission
				}
				return false, "", nil
			}, os.RemoveAll)
			if err != nil {
				t.Fatal(err)
			}
			if !called {
				t.Fatal("reference loader not called")
			}
			want := map[string]string{protectedKey: "kept-protected-lock", "busy": "kept-in-use", "incomplete": "kept-inspection-incomplete", "fresh": "kept-age", "orphan": "would-prune"}
			if apply {
				want["orphan"] = "pruned"
			}
			for _, entry := range result.Entries {
				if string(entry.Decision) != want[entry.Name] || entry.Cause == "" {
					t.Errorf("entry: %+v", entry)
				}
				delete(want, entry.Name)
			}
			if len(want) > 0 {
				t.Fatalf("missing: %v", want)
			}
			if _, err := os.Stat(protected); err != nil {
				t.Fatal(err)
			}
			_, err = os.Stat(filepath.Join(root, "orphan"))
			if apply != os.IsNotExist(err) {
				t.Fatalf("apply=%v stat=%v", apply, err)
			}
		})
	}
}

func fmtBool(b bool) string {
	if b {
		return "apply"
	}
	return "dry-run"
}

func TestPruneBadReferenceRefusesWholeRun(t *testing.T) {
	for _, contents := range []string{"missing", "directory", "schema = [", "unrelated = true", "schema = 99", "schema = 1\n[packs.bad]\nversion = \"1\""} {
		t.Run(contents, func(t *testing.T) {
			root := t.TempDir()
			candidate := writeCacheClone(t, root, "orphan", time.Now().Add(-30*24*time.Hour))
			path := filepath.Join(t.TempDir(), "rollback.lock")
			if contents == "directory" {
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
			} else if contents != "missing" {
				if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			_, err := prune(root, func() ([]PruneReference, error) { return []PruneReference{{Path: path, Protected: true}}, nil }, 7, true, unusedCache, os.RemoveAll)
			if err == nil {
				t.Fatal("invalid protect lock accepted")
			}
			if _, err := os.Stat(candidate); err != nil {
				t.Fatalf("removed before reference validation: %v", err)
			}
		})
	}
	// Read failures are never interpreted as an empty keep set.
	root := t.TempDir()
	writeCacheClone(t, root, "orphan", time.Now())
	_, err := prune(root, func() ([]PruneReference, error) { return nil, os.ErrPermission }, 0, true, unusedCache, os.RemoveAll)
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("error=%v", err)
	}
}

func TestPruneRemovalErrorReceipt(t *testing.T) {
	root := t.TempDir()
	writeCacheClone(t, root, "orphan", time.Now())
	result, err := prune(root, func() ([]PruneReference, error) { return nil, nil }, 0, true, unusedCache, func(string) error { return os.ErrPermission })
	if !errors.Is(err, os.ErrPermission) || len(result.Entries) != 1 || result.Entries[0].RemovalError == "" || result.FreedBytes != 0 || result.Entries[0].Decision != "would-prune" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestProcInspectionPaths(t *testing.T) {
	for _, kind := range []string{"cwd", "fd", "maps", "prefix-sibling", "deleted-map"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			candidate := writeCacheClone(t, root, "cache", time.Now())
			target := filepath.Join(candidate, "pack.toml")
			if kind == "prefix-sibling" {
				target = filepath.Join(writeCacheClone(t, root, "cache-other", time.Now()), "pack.toml")
			}

			proc := t.TempDir()
			pid := filepath.Join(proc, "42")
			if err := os.MkdirAll(filepath.Join(pid, "fd"), 0o755); err != nil {
				t.Fatal(err)
			}
			cwd := root
			if kind == "cwd" {
				cwd = candidate
			}
			if err := os.Symlink(cwd, filepath.Join(pid, "cwd")); err != nil {
				t.Fatal(err)
			}
			maps := ""
			switch kind {
			case "fd", "prefix-sibling":
				if err := os.Symlink(target, filepath.Join(pid, "fd", "3")); err != nil {
					t.Fatal(err)
				}
			case "maps", "deleted-map":
				if kind == "deleted-map" {
					target += ".removed (deleted)"
				}
				maps = "1000-2000 r--p 0000 00:00 0 " + target + "\n"
			}
			if err := os.WriteFile(filepath.Join(pid, "maps"), []byte(maps), 0o644); err != nil {
				t.Fatal(err)
			}
			used, cause, err := inspectProcUse(proc, candidate)
			if err != nil || used != (kind != "prefix-sibling") {
				t.Fatalf("used=%v cause=%s err=%v", used, cause, err)
			}
		})
	}
}

func TestProcInspectionIncomplete(t *testing.T) {
	proc := t.TempDir()
	pid := filepath.Join(proc, "42")
	if err := os.MkdirAll(pid, 0o755); err != nil {
		t.Fatal(err)
	}
	// A non-directory fd source cannot be a complete inspection, even when
	// tests run with privilege and mode 000 would still be readable.
	if err := os.WriteFile(filepath.Join(pid, "fd"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := inspectProcUse(proc, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "fd") {
		t.Fatalf("err=%v", err)
	}
}

func TestPruneUnsupportedPlatformRetains(t *testing.T) {
	root := t.TempDir()
	candidate := writeCacheClone(t, root, "orphan", time.Now())
	result, err := prune(root, func() ([]PruneReference, error) { return nil, nil }, 0, true, func(path string) (bool, string, error) { return inspectCacheUsePlatform("darwin", path) }, func(string) error { t.Fatal("removed without a supported inspector"); return nil })
	if err != nil || len(result.Entries) != 1 || result.Entries[0].Decision != PruneInspectionIncomplete || !strings.Contains(result.Entries[0].Cause, "darwin") {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if _, err := os.Stat(candidate); err != nil {
		t.Fatal(err)
	}
}

func TestProcInspectionMalformedMaps(t *testing.T) {
	proc := t.TempDir()
	pid := filepath.Join(proc, "42")
	if err := os.MkdirAll(filepath.Join(pid, "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pid, "maps"), []byte("truncated record\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := inspectProcUse(proc, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "incomplete mapping record") {
		t.Fatalf("err=%v", err)
	}
}

func TestClassifyPruneEntriesKeepsFullDaysAcrossDST(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2024, 3, 11, 12, 0, 0, 0, location)
	root := t.TempDir()
	writeCacheClone(t, root, "within-seven-days", now.Add(-7*24*time.Hour+30*time.Minute))
	kept, candidates, err := classifyPruneEntries(root, nil, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 1 || len(candidates) != 0 {
		t.Fatalf("seven full days must be retained across DST: kept=%v candidates=%v", names(kept), names(candidates))
	}
}

func TestPruneProcPermissionSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name          string
		caller, owner int
		deny          error
		used          bool
		incomplete    bool
		uninspected   int
	}{
		{"other uid", 1000, 0, os.ErrPermission, false, false, 1},
		{"same uid", 1000, 1000, os.ErrPermission, false, true, 0},
		{"root", 0, 1000, os.ErrPermission, false, true, 0},
		{"other nonpermission", 1000, 0, errors.New("I/O failure"), false, true, 0},
		{"definite use wins", 1000, 1000, os.ErrPermission, true, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			candidate := writeCacheClone(t, root, "clone", time.Now())
			proc := t.TempDir()
			pid := filepath.Join(proc, "42")
			if err := os.MkdirAll(filepath.Join(pid, "fd"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.used {
				if err := os.Symlink(candidate, filepath.Join(pid, "fd", "3")); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(pid, "maps"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			ops := procOps{uid: tc.caller, owner: func(string) (int, error) { return tc.owner, nil }, readlink: func(path string) (string, error) {
				if filepath.Base(path) == "cwd" {
					return "", tc.deny
				}
				return os.Readlink(path)
			}}
			snap := scanProc(proc, root, ops)
			used, _, err := snap.inspect(candidate)
			if used != tc.used || (err != nil) != tc.incomplete || snap.uninspected.Count != tc.uninspected {
				t.Fatalf("used=%v err=%v uninspected=%+v", used, err, snap.uninspected)
			}
			if tc.uninspected > 0 && (len(snap.uninspected.UIDs) != 1 || snap.uninspected.UIDs[0] != tc.owner) {
				t.Fatalf("uids=%v", snap.uninspected.UIDs)
			}
		})
	}
}

func TestPruneSingleSnapshotBeforeRemoval(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b"} {
		writeCacheClone(t, root, name, time.Now())
	}
	scans, removals := 0, 0
	result, err := pruneWithSnapshot(root, func() ([]PruneReference, error) { return nil, nil }, 0, true, func(_ string) processSnapshot {
		scans++
		if removals != 0 {
			t.Fatal("snapshot after removal")
		}
		if err := config.TryWithRepoCacheReadLock(root, func() error { return nil }); !errors.Is(err, config.ErrRepoCacheBusy) {
			t.Fatalf("snapshot outside write lock: %v", err)
		}
		return processSnapshot{targets: map[string]string{}, uninspected: UninspectedProcesses{Count: 1, UIDs: []int{0}}}
	}, func(path string) error { removals++; return os.RemoveAll(path) })
	if err != nil || scans != 1 || removals != 2 || result.UninspectedProcesses.Count != 1 || len(result.UninspectedProcesses.UIDs) != 1 || result.UninspectedProcesses.UIDs[0] != 0 {
		t.Fatalf("scans=%d removals=%d result=%+v err=%v", scans, removals, result, err)
	}
}

func TestPruneProcReadDenials(t *testing.T) {
	for _, kind := range []string{"fd", "maps", "root"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			candidate := writeCacheClone(t, root, "candidate", time.Now())
			proc := t.TempDir()
			pid := filepath.Join(proc, "42")
			if err := os.MkdirAll(filepath.Join(pid, "fd"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pid, "maps"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			ops := procOps{
				uid: 1000, owner: func(string) (int, error) { return 0, nil }, readlink: os.Readlink,
				readDir: func(path string) ([]os.DirEntry, error) {
					if (kind == "root" && path == proc) || (kind == "fd" && path == filepath.Join(pid, "fd")) {
						return nil, os.ErrPermission
					}
					return os.ReadDir(path)
				},
				open: func(path string) (*os.File, error) {
					if kind == "maps" {
						return nil, os.ErrPermission
					}
					return os.Open(path)
				},
			}
			snap := scanProc(proc, root, ops)
			used, _, err := snap.inspect(candidate)
			if used || (err != nil) != (kind == "root") || snap.uninspected.Count != map[bool]int{true: 0, false: 1}[kind == "root"] {
				t.Fatalf("used=%v err=%v receipt=%+v", used, err, snap.uninspected)
			}
		})
	}
}
