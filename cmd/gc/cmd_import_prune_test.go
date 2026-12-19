package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/packman"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// writePruneCacheClone creates a fake cache clone directory with the given mtime.
func writePruneCacheClone(t *testing.T, cacheRoot, name string, mtime time.Time) string {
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

// pruneTestCacheRoot isolates the os.UserHomeDir-based pack cache into a temp
// HOME and returns the resolved cache root, creating it. clearGCEnv must already
// have run so GC_HOME (the supervisor registry home) is isolated separately.
func pruneTestCacheRoot(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root, err := packman.RepoCacheRoot()
	if err != nil {
		t.Fatalf("RepoCacheRoot: %v", err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", root, err)
	}
	return root
}

// registerPruneCity writes a minimal city with a packs.lock pinning source@commit
// and registers it in the supervisor registry.
func registerPruneCity(t *testing.T, name, source, commit string) string {
	t.Helper()
	cityDir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll city: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \""+name+"\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile city.toml: %v", err)
	}
	lock := "schema = 1\n\n[packs.\"" + source + "\"]\ncommit = \"" + commit + "\"\nversion = \"1.0.0\"\n"
	if err := os.WriteFile(filepath.Join(cityDir, packman.LockfileName), []byte(lock), 0o644); err != nil {
		t.Fatalf("WriteFile packs.lock: %v", err)
	}
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityDir, name); err != nil {
		t.Fatalf("Register(%q): %v", name, err)
	}
	return cityDir
}

func TestDoImportPruneDryRunReportsWithoutDeleting(t *testing.T) {
	clearGCEnv(t)
	cacheRoot := pruneTestCacheRoot(t)

	source := "https://github.com/example/repo"
	commit := "abc123"
	registerPruneCity(t, "alpha", source, commit)

	old := time.Now().Add(-30 * 24 * time.Hour)
	refDir := writePruneCacheClone(t, cacheRoot, packman.RepoCacheKey(source, commit), old)
	orphanDir := writePruneCacheClone(t, cacheRoot, "orphankey0000", old)

	var stdout, stderr bytes.Buffer
	if rc := doImportPrune(true, false, 7, nil, false, &stdout, &stderr); rc != 0 {
		t.Fatalf("doImportPrune rc=%d stderr=%s", rc, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "(1 referenced)") {
		t.Fatalf("unexpected summary: %q", out)
	}
	if !strings.Contains(out, "[dry-run]") {
		t.Fatalf("expected dry-run marker: %q", out)
	}
	// Dry run deletes nothing.
	for _, dir := range []string{refDir, orphanDir} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("dry-run removed %q: %v", dir, err)
		}
	}
}

func TestDoImportPruneApplyRemovesUnreferencedOnly(t *testing.T) {
	clearGCEnv(t)
	cacheRoot := pruneTestCacheRoot(t)

	source := "https://github.com/example/repo"
	commit := "abc123"
	registerPruneCity(t, "beta", source, commit)

	now := time.Now()
	old := now.Add(-30 * 24 * time.Hour)
	recent := now.Add(-1 * time.Hour)

	refDir := writePruneCacheClone(t, cacheRoot, packman.RepoCacheKey(source, commit), old)
	orphanOld := writePruneCacheClone(t, cacheRoot, "orphanold0000", old)
	orphanFresh := writePruneCacheClone(t, cacheRoot, "orphanfresh00", recent)

	var stdout, stderr bytes.Buffer
	if rc := doImportPrune(true, true, 7, nil, false, &stdout, &stderr); rc != 0 {
		t.Fatalf("doImportPrune rc=%d stderr=%s", rc, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "[applied]") {
		t.Fatalf("expected applied marker: %q", out)
	}
	if _, err := os.Stat(orphanOld); !os.IsNotExist(err) {
		// Host /proc permissions can require retaining eligible entries. Exact
		// deletion behavior is covered by packman's complete-inspection seam.
		if err != nil || !strings.Contains(out, "kept-inspection-incomplete") {
			t.Fatalf("unexplained retained orphan: %v; %s", err, out)
		}
	}
	for _, dir := range []string{refDir, orphanFresh} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("apply removed protected dir %q: %v", dir, err)
		}
	}
}

func TestDoImportPruneRejectsNegativeKeepDays(t *testing.T) {
	clearGCEnv(t)
	var stdout, stderr bytes.Buffer
	if rc := doImportPrune(true, false, -1, nil, false, &stdout, &stderr); rc == 0 {
		t.Fatalf("expected non-zero rc for negative keep-days")
	}
	if !strings.Contains(stderr.String(), "keep-days") {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
}

func TestImportPruneProtectLockJSON(t *testing.T) {
	clearGCEnv(t)
	cacheRoot := pruneTestCacheRoot(t)
	source := "https://example.com/packs.git"
	registerPruneCity(t, "alpha", source, "current")
	suspendedCity := registerPruneCity(t, "beta", source, "other")
	suspended := true
	if err := suspensionstate.SetCitySuspended(fsys.OSFS{}, suspendedCity, &suspended); err != nil {
		t.Fatal(err)
	}
	rollback := filepath.Join(t.TempDir(), "rollback.lock")
	if err := os.WriteFile(rollback, []byte("schema = 1\n[packs.\""+source+"\"]\ncommit = \"rollback\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(t.TempDir(), "second.lock")
	if err := os.WriteFile(second, []byte("schema = 1\n[packs.\""+source+"\"]\ncommit = \"rollback2\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	for _, commit := range []string{"current", "other", "rollback", "rollback2"} {
		writePruneCacheClone(t, cacheRoot, packman.RepoCacheKey(source, commit), old)
	}
	writePruneCacheClone(t, cacheRoot, "fresh", time.Now())
	var stdout, stderr bytes.Buffer
	if code := run([]string{"import", "prune", "--all-cities", "--protect-lock", rollback, "--protect-lock", second, "--json"}, &stdout, &stderr); code != 0 {
		t.Fatalf("prune code=%d: %s; %s", code, stderr.String(), stdout.String())
	}
	validateJSONResultSchema(t, []string{"import", "prune"}, stdout.Bytes())
	var receipt struct {
		SchemaVersion string `json:"schema_version"`
		OK            bool   `json:"ok"`
		CacheRoot     string `json:"cache_root"`
		Mode          string `json:"mode"`
		KeepDays      int    `json:"keep_days"`
		Sources       []struct {
			Path string `json:"path"`
		} `json:"reference_sources"`
		Entries []struct {
			Name     string    `json:"name"`
			Decision string    `json:"decision"`
			Cause    string    `json:"cause"`
			Bytes    int64     `json:"bytes"`
			ModTime  time.Time `json:"mtime"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.SchemaVersion != "1" || !receipt.OK || receipt.CacheRoot != cacheRoot || receipt.Mode != "dry-run" || receipt.KeepDays != 7 || len(receipt.Sources) != 4 {
		t.Fatalf("receipt: %+v", receipt)
	}
	decisions := map[string]string{}
	for _, entry := range receipt.Entries {
		decisions[entry.Name] = entry.Decision
		if entry.Cause == "" || entry.Bytes == 0 || entry.ModTime.IsZero() {
			t.Fatalf("missing entry detail: %+v", entry)
		}
	}
	for _, commit := range []string{"current", "other"} {
		if decisions[packman.RepoCacheKey(source, commit)] != "kept-referenced" {
			t.Fatalf("decisions: %v", decisions)
		}
	}
	if decisions[packman.RepoCacheKey(source, "rollback")] != "kept-protected-lock" || decisions["fresh"] != "kept-age" || decisions[packman.RepoCacheKey(source, "rollback2")] != "kept-protected-lock" {
		t.Fatalf("decisions: %v", decisions)
	}
}

func TestImportPruneRigPinsUseCityLock(t *testing.T) {
	clearGCEnv(t)
	cacheRoot := pruneTestCacheRoot(t)
	source := "https://example.com/rig-pack.git"
	city := registerPruneCity(t, "rigcity", "https://example.com/root.git", "root")
	writeCityToml(t, city, `[workspace]
name = "rigcity"
[[rigs]]
name = "frontend"
path = "./frontend"
`)
	previousRig, previousSync := rigFlag, syncImports
	rigFlag = "frontend"
	t.Cleanup(func() { rigFlag = previousRig; syncImports = previousSync })
	syncImports = func(root string, imports map[string]config.Import, _ packman.InstallMode) (*packman.Lockfile, error) {
		if root != city || imports["rig:frontend:rigpack"].Source != source {
			t.Fatalf("rig import not in city closure: %s %v", root, imports)
		}
		return &packman.Lockfile{Schema: packman.LockfileSchema, Packs: map[string]packman.LockedPack{source: {Commit: "rig-pin", Version: "1.0.0"}}}, nil
	}
	var stdout, stderr bytes.Buffer
	if rc := doImportAdd(fsys.OSFS{}, city, source, "rigpack", "^1.0", &stdout, &stderr); rc != 0 {
		t.Fatalf("add rig import: %s", stderr.String())
	}
	lock, err := packman.ReadLockfile(fsys.OSFS{}, city)
	if err != nil || lock.Packs[source].Commit != "rig-pin" {
		t.Fatalf("city lock=%+v err=%v", lock, err)
	}
	if _, err := os.Stat(filepath.Join(city, "frontend", packman.LockfileName)); !os.IsNotExist(err) {
		t.Fatalf("unexpected rig lock: %v", err)
	}
	writePruneCacheClone(t, cacheRoot, packman.RepoCacheKey(source, "rig-pin"), time.Now().Add(-30*24*time.Hour))
	stdout.Reset()
	stderr.Reset()
	if rc := doImportPrune(true, true, 0, nil, true, &stdout, &stderr); rc != 0 {
		t.Fatalf("prune: %s", stderr.String())
	}
	var result packman.PruneResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range result.Entries {
		if entry.Name == packman.RepoCacheKey(source, "rig-pin") {
			found = true
			if entry.Decision != packman.PruneReferenced {
				t.Fatalf("rig pin decision: %+v", entry)
			}
		}
	}
	if !found {
		t.Fatalf("rig pin missing from receipt: %+v", result)
	}
}

func TestImportPruneInvalidProtectedLock(t *testing.T) {
	clearGCEnv(t)
	root := pruneTestCacheRoot(t)
	registerPruneCity(t, "alpha", "https://example.com/root.git", "root")
	candidate := writePruneCacheClone(t, root, "orphan", time.Now().Add(-30*24*time.Hour))
	path := filepath.Join(t.TempDir(), "bad.lock")
	if err := os.WriteFile(path, []byte("schema = ["), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, protect := range []string{path, path + ".missing"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{"import", "prune", "--all-cities", "--apply", "--protect-lock", protect, "--json"}, &stdout, &stderr); code == 0 {
			t.Fatal("invalid protect lock accepted")
		}
		var receipt importPruneJSON
		if err := json.Unmarshal(stdout.Bytes(), &receipt); err != nil {
			t.Fatal(err)
		}
		if receipt.OK || receipt.SchemaVersion != "1" || receipt.Error == nil || receipt.Error.Code != "prune_failed" || receipt.Mode != "applied" || receipt.Entries == nil {
			t.Fatalf("failure lost its receipt: %s", stdout.String())
		}
		if !strings.Contains(stderr.String(), protect) {
			t.Fatalf("missing source context: %s", stderr.String())
		}
		if _, err := os.Stat(candidate); err != nil {
			t.Fatalf("prune removed candidate on invalid reference: %v", err)
		}
	}
}
