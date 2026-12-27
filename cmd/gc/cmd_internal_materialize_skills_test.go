package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/materialize"
)

// TestInternalMaterializeSkillsMaterializesClaude exercises the happy
// path: a claude-provider agent in a city with a pack skill ends up
// with a symlink at <workdir>/.claude/skills/<name> pointing at the
// city skill directory.
func TestInternalMaterializeSkillsMaterializesClaude(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir()) // isolate bootstrap discovery
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	// Pack.toml enables PackSkillsDir discovery. Without it, the
	// materializer sees no shared city catalog and the sink stays empty.
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")
	writeBuiltinImportsFixture(t, cityDir, "core")
	writeSkillSource(t, filepath.Join(cityDir, "skills", "plan"))

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	// Symlink should exist at <workdir>/.claude/skills/plan -> <cityDir>/skills/plan
	link := filepath.Join(workdir, ".claude", "skills", "plan")
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat(%s): %v", link, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is not a symlink", link)
	}
	tgt, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("readlink: %v", err)
	}
	wantTarget := filepath.Join(cityDir, "skills", "plan")
	if tgt != wantTarget {
		t.Fatalf("symlink target = %q, want %q", tgt, wantTarget)
	}

	absWorkdir, err := filepath.Abs(workdir)
	if err != nil {
		t.Fatalf("filepath.Abs(%s): %v", workdir, err)
	}
	sinkDir, ok := materialize.VendorSink("claude")
	if !ok {
		t.Fatal("materialize.VendorSink(claude) = not found")
	}
	wantStdout := fmt.Sprintf(
		"materialized 8 skill(s) into %s: core.gc-agents, core.gc-city, core.gc-dashboard, core.gc-dispatch, core.gc-mail, core.gc-rigs, core.gc-work, plan\n",
		filepath.Join(absWorkdir, sinkDir),
	)
	if stdout.String() != wantStdout {
		t.Errorf("stdout = %q, want %q", stdout.String(), wantStdout)
	}
}

func TestInternalMaterializeSkillsMaterializesImportedSharedSkills(t *testing.T) {
	clearGCEnv(t)
	rootDir := t.TempDir()
	cityDir := filepath.Join(rootDir, "city")
	packDir := filepath.Join(rootDir, "helper")
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"city\"\nversion = \"0.1.0\"\nschema = 2\n\n[imports.helper]\nsource = \"../helper\"\n")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(helper): %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.toml"), []byte("[pack]\nname = \"helper\"\nversion = \"0.1.0\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(helper/pack.toml): %v", err)
	}
	writeSkillSource(t, filepath.Join(packDir, "skills", "plan"))

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	link := filepath.Join(workdir, ".claude", "skills", "helper.plan")
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat(%s): %v", link, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is not a symlink", link)
	}
	tgt, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("readlink: %v", err)
	}
	wantTarget := filepath.Join(packDir, "skills", "plan")
	if tgt != wantTarget {
		t.Fatalf("symlink target = %q, want %q", tgt, wantTarget)
	}
}

func TestInternalMaterializeSkillsCityScopedDirMatchingRigDoesNotMaterializeRigSharedSkills(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	helperDir := filepath.Join(cityDir, "assets", "helper")
	rigDir := filepath.Join(cityDir, "fe")
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(rig): %v", err)
	}
	if err := os.MkdirAll(helperDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(helper): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"

[[rigs]]
name = "fe"

[rigs.imports.helper]
source = "./assets/helper"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")
	writeMaterializeTestCityFile(t, filepath.Join(cityDir, ".gc"), "site.toml", fmt.Sprintf("[[rig]]\nname = \"fe\"\npath = %q\n", rigDir))
	writeMaterializeTestMayor(t, cityDir, "scope = \"city\"\ndir = \"fe\"\nprovider = \"claude\"\nstart_command = \"echo\"\n")
	writeMaterializeTestCityFile(t, helperDir, "pack.toml", "[pack]\nname = \"helper\"\nversion = \"0.1.0\"\nschema = 2\n")
	writeSkillSource(t, filepath.Join(helperDir, "skills", "plan"))

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	if _, err := os.Lstat(filepath.Join(workdir, ".claude", "skills", "helper.plan")); !os.IsNotExist(err) {
		t.Fatalf("city-scoped agent should not receive rig-shared skill, lstat err=%v", err)
	}
}

func TestInternalMaterializeSkillsSharedCatalogFailurePrunesStaleSharedSymlink(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")
	skillsDir := filepath.Join(cityDir, "skills")
	writeSkillSource(t, filepath.Join(skillsDir, "plan"))

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("initial exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	link := filepath.Join(workdir, ".claude", "skills", "plan")
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("initial shared symlink missing: %v", err)
	}

	if err := os.Chmod(skillsDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(skillsDir, 0o755) })
	if _, err := os.ReadDir(skillsDir); err == nil {
		t.Skip("environment ignores chmod 000 (likely running as root)")
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("second exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	if !strings.Contains(stderr.String(), "shared skill catalog unavailable") {
		t.Fatalf("stderr = %q, want shared catalog warning", stderr.String())
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("stale shared symlink should be pruned on catalog failure, lstat err=%v", err)
	}
}

func TestInternalMaterializeSkillsUsesSharedCatalogSnapshotEnvWhenLiveCatalogFails(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")
	skillsDir := filepath.Join(cityDir, "skills")
	writeSkillSource(t, filepath.Join(skillsDir, "plan"))
	sharedCat, err := materialize.LoadCityCatalog(skillsDir)
	if err != nil {
		t.Fatalf("LoadCityCatalog: %v", err)
	}
	snapshot, err := encodeSharedCatalogSnapshot(sharedCat)
	if err != nil {
		t.Fatalf("encodeSharedCatalogSnapshot: %v", err)
	}
	t.Setenv(sharedSkillCatalogSnapshotEnvVar, snapshot)

	if err := os.Chmod(skillsDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(skillsDir, 0o755) })
	if _, err := os.ReadDir(skillsDir); err == nil {
		t.Skip("environment ignores chmod 000 (likely running as root)")
	}

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	link := filepath.Join(workdir, ".claude", "skills", "plan")
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat(%s): %v", link, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is not a symlink", link)
	}
	if strings.Contains(stderr.String(), "shared skill catalog unavailable") {
		t.Fatalf("snapshot-backed run should not reload the live catalog, stderr=%q", stderr.String())
	}
}

// TestInternalMaterializeSkillsUsesSharedCatalogSnapshotFile verifies the
// post-fix path: when the snapshot is provided via --shared-catalog-snapshot-file,
// the materializer reads the base64 blob from disk instead of the env or
// inline argv. This is the path used by stage-2 PreStart for catalogs
// large enough that env injection would overflow tmux's imsg buffer.
func TestInternalMaterializeSkillsUsesSharedCatalogSnapshotFile(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")
	skillsDir := filepath.Join(cityDir, "skills")
	writeSkillSource(t, filepath.Join(skillsDir, "plan"))
	sharedCat, err := materialize.LoadCityCatalog(skillsDir)
	if err != nil {
		t.Fatalf("LoadCityCatalog: %v", err)
	}
	snapshot, err := encodeSharedCatalogSnapshot(sharedCat)
	if err != nil {
		t.Fatalf("encodeSharedCatalogSnapshot: %v", err)
	}
	snapshotFile := filepath.Join(t.TempDir(), "snapshot.b64")
	if err := os.WriteFile(snapshotFile, []byte(snapshot), 0o600); err != nil {
		t.Fatalf("WriteFile(snapshot): %v", err)
	}

	// Make the live catalog unreadable so the test definitively proves the
	// snapshot-file path is what produced the materialization (not a
	// silent fallback to disk).
	if err := os.Chmod(skillsDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(skillsDir, 0o755) })
	if _, err := os.ReadDir(skillsDir); err == nil {
		t.Skip("environment ignores chmod 000 (likely running as root)")
	}

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
		"--shared-catalog-snapshot-file", snapshotFile,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	link := filepath.Join(workdir, ".claude", "skills", "plan")
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat(%s): %v", link, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is not a symlink", link)
	}
	if strings.Contains(stderr.String(), "shared skill catalog unavailable") {
		t.Fatalf("snapshot-file run should not reload the live catalog, stderr=%q", stderr.String())
	}
}

// TestInternalMaterializeSkillsUsesDefaultSharedCatalogSnapshotFile verifies
// the upgrade-compatible path used by resolveTemplate: materialize-skills is
// invoked with its legacy flags, then discovers the staged snapshot via the
// deterministic workdir-local path.
func TestInternalMaterializeSkillsUsesDefaultSharedCatalogSnapshotFile(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")
	skillsDir := filepath.Join(cityDir, "skills")
	writeSkillSource(t, filepath.Join(skillsDir, "plan"))
	sharedCat, err := materialize.LoadCityCatalog(skillsDir)
	if err != nil {
		t.Fatalf("LoadCityCatalog: %v", err)
	}
	snapshot, err := encodeSharedCatalogSnapshot(sharedCat)
	if err != nil {
		t.Fatalf("encodeSharedCatalogSnapshot: %v", err)
	}

	workdir := t.TempDir()
	snapshotFile := skillSnapshotFilePath(workdir, "mayor")
	if err := os.MkdirAll(filepath.Dir(snapshotFile), 0o700); err != nil {
		t.Fatalf("MkdirAll(snapshot dir): %v", err)
	}
	if err := os.WriteFile(snapshotFile, []byte(snapshot), 0o600); err != nil {
		t.Fatalf("WriteFile(snapshot): %v", err)
	}

	if err := os.Chmod(skillsDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(skillsDir, 0o755) })
	if _, err := os.ReadDir(skillsDir); err == nil {
		t.Skip("environment ignores chmod 000 (likely running as root)")
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	link := filepath.Join(workdir, ".claude", "skills", "plan")
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat(%s): %v", link, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is not a symlink", link)
	}
	if strings.Contains(stderr.String(), "shared skill catalog unavailable") {
		t.Fatalf("default snapshot-file run should not reload the live catalog, stderr=%q", stderr.String())
	}
}

func TestInternalMaterializeSkillsExplicitSnapshotFileOverridesInlineSnapshot(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")
	skillsDir := filepath.Join(cityDir, "skills")
	writeSkillSource(t, filepath.Join(skillsDir, "plan"))
	fileSnapshotCat, err := materialize.LoadCityCatalog(skillsDir)
	if err != nil {
		t.Fatalf("LoadCityCatalog: %v", err)
	}
	fileSnapshot, err := encodeSharedCatalogSnapshot(fileSnapshotCat)
	if err != nil {
		t.Fatalf("encodeSharedCatalogSnapshot(file): %v", err)
	}
	inlineSnapshot, err := encodeSharedCatalogSnapshot(materialize.CityCatalog{})
	if err != nil {
		t.Fatalf("encodeSharedCatalogSnapshot(inline): %v", err)
	}
	snapshotFile := filepath.Join(t.TempDir(), "snapshot.b64")
	if err := os.WriteFile(snapshotFile, []byte(fileSnapshot), 0o600); err != nil {
		t.Fatalf("WriteFile(snapshot): %v", err)
	}

	if err := os.Chmod(skillsDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(skillsDir, 0o755) })
	if _, err := os.ReadDir(skillsDir); err == nil {
		t.Skip("environment ignores chmod 000 (likely running as root)")
	}

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
		"--shared-catalog-snapshot", inlineSnapshot,
		"--shared-catalog-snapshot-file", snapshotFile,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	link := filepath.Join(workdir, ".claude", "skills", "plan")
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("explicit file should win over inline snapshot, lstat(%s): %v", link, err)
	}
}

// TestInternalMaterializeSkillsSnapshotFileMissingFallsBackToLiveCatalog
// verifies graceful degradation when the snapshot file is missing — the
// command must not abort; it should warn and try the live catalog instead.
func TestInternalMaterializeSkillsSnapshotFileMissingFallsBackToLiveCatalog(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")
	skillsDir := filepath.Join(cityDir, "skills")
	writeSkillSource(t, filepath.Join(skillsDir, "plan"))

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
		"--shared-catalog-snapshot-file", "/nonexistent/path/that/does/not/exist.b64",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	if !strings.Contains(stderr.String(), "shared-catalog-snapshot-file") {
		t.Errorf("expected warning about unreadable snapshot file, got stderr=%q", stderr.String())
	}
	// Live catalog fallback should still produce the materialization.
	link := filepath.Join(workdir, ".claude", "skills", "plan")
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("lstat(%s): %v (live catalog fallback should have materialized)", link, err)
	}
}

func TestInternalMaterializeSkillsInvalidSharedCatalogSnapshotFallsBackToLiveCatalog(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv(sharedSkillCatalogSnapshotEnvVar, "not-base64")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")
	writeSkillSource(t, filepath.Join(cityDir, "skills", "plan"))

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	link := filepath.Join(workdir, ".claude", "skills", "plan")
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat(%s): %v", link, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is not a symlink", link)
	}
	if !strings.Contains(stderr.String(), "decoding shared catalog snapshot") {
		t.Fatalf("stderr = %q, want snapshot decode warning", stderr.String())
	}
	if strings.Contains(stderr.String(), "shared skill catalog unavailable") {
		t.Fatalf("invalid snapshot should fall back to live catalog, stderr=%q", stderr.String())
	}
}

// TestInternalMaterializeSkillsUnsupportedProvider confirms that an
// agent with no vendor sink (e.g. copilot in v0.15.1) exits 0 and logs
// a skip line to stdout — not an error.
func TestInternalMaterializeSkillsUnsupportedProvider(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"copilot\"\nstart_command = \"echo\"\n")
	// Pack.toml enables PackSkillsDir discovery. Without it, the
	// materializer sees no shared city catalog and the sink stays empty.
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")

	workdir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	if !strings.Contains(stdout.String(), "has no skill sink") {
		t.Errorf("expected skip line, stdout=%q", stdout.String())
	}
	// No sink directory should have been created.
	for _, vendor := range []string{".copilot", ".claude"} {
		if _, err := os.Stat(filepath.Join(workdir, vendor, "skills")); err == nil {
			t.Errorf("unexpected sink dir created at %s", filepath.Join(workdir, vendor))
		}
	}
}

func TestInternalMaterializeSkillsUnknownAgent(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	// Pack.toml enables PackSkillsDir discovery. Without it, the
	// materializer sees no shared city catalog and the sink stays empty.
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")

	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "nonexistent",
		"--workdir", t.TempDir(),
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected non-zero exit for unknown agent; stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "unknown agent") {
		t.Errorf("stderr missing 'unknown agent': %q", stderr.String())
	}
}

func TestInternalMaterializeSkillsMissingFlags(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())

	// No --agent
	var stdout, stderr bytes.Buffer
	code := run([]string{"internal", "materialize-skills", "--workdir", t.TempDir()}, &stdout, &stderr)
	if code == 0 {
		t.Errorf("expected non-zero exit when --agent missing; stderr=%q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "--agent is required") {
		t.Errorf("stderr missing '--agent is required': %q", stderr.String())
	}

	// No --workdir
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"internal", "materialize-skills", "--agent", "mayor"}, &stdout, &stderr)
	if code == 0 {
		t.Errorf("expected non-zero exit when --workdir missing; stderr=%q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "--workdir is required") {
		t.Errorf("stderr missing '--workdir is required': %q", stderr.String())
	}
}

// TestInternalMaterializeSkillsSecondRunIsIdempotent exercises the
// supervisor-tick use case: repeated materialization passes converge.
func TestInternalMaterializeSkillsSecondRunIsIdempotent(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityToml := `[workspace]
name = "test-city"

[beads]
provider = "file"
`
	writeMaterializeTestCityFile(t, cityDir, "city.toml", cityToml)
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	// Pack.toml enables PackSkillsDir discovery. Without it, the
	// materializer sees no shared city catalog and the sink stays empty.
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")
	writeSkillSource(t, filepath.Join(cityDir, "skills", "plan"))
	writeSkillSource(t, filepath.Join(cityDir, "skills", "code-review"))

	workdir := t.TempDir()

	// Pass 1.
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("pass 1 exit %d: %s", code, stderr.String())
	}

	// Pass 2 — observes converged state, creates nothing new.
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"internal", "materialize-skills",
		"--agent", "mayor",
		"--workdir", workdir,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("pass 2 exit %d: %s", code, stderr.String())
	}
	// Both passes should report materialization of both skills (the
	// materializer records a "kept" match as materialized).
	for _, want := range []string{"plan", "code-review"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("pass 2 stdout missing %q: %q", want, stdout.String())
		}
	}
}

func writeSkillSource(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + filepath.Base(dir) + "\ndescription: test\n---\nbody\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeMaterializeTestCityFile(t *testing.T, rootDir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(rootDir, name), []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", name, err)
	}
}

func writeMaterializeTestMayor(t *testing.T, cityDir, body string) {
	t.Helper()
	agentDir := filepath.Join(cityDir, "agents", "mayor")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", agentDir, err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "agent.toml"), []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", filepath.Join("agents", "mayor", "agent.toml"), err)
	}
}

// TestInternalMaterializeSkillsBestEffortSkipsUnknownAgent guards the pre_start
// robustness fix: a session identity that can't be resolved to a config template
// (named/wisp expansions like "rig/executor-vc-eswi4") must be FATAL for a direct
// call but a warn-and-exit-0 skip under --best-effort, so the materialize-skills
// pre_start command can't make session start fatal.
func TestInternalMaterializeSkillsBestEffortSkipsUnknownAgent(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	writeMaterializeTestCityFile(t, cityDir, "city.toml", "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n")
	writeMaterializeTestMayor(t, cityDir, "provider = \"claude\"\nstart_command = \"echo\"\n")
	writeMaterializeTestCityFile(t, cityDir, "pack.toml", "[pack]\nname = \"test\"\nversion = \"0.1.0\"\nschema = 2\n")

	workdir := t.TempDir()
	const unresolvable = "rig/executor-vc-eswi4"

	// Direct call (no --best-effort): unresolvable agent is fatal.
	var so, se bytes.Buffer
	if code := run([]string{"internal", "materialize-skills", "--agent", unresolvable, "--workdir", workdir}, &so, &se); code == 0 {
		t.Fatalf("unknown agent without --best-effort: got exit 0, want non-zero; stderr=%q", se.String())
	}

	// --best-effort: warn and exit 0 so pre_start (session start) is not fatal.
	so.Reset()
	se.Reset()
	if code := run([]string{"internal", "materialize-skills", "--best-effort", "--agent", unresolvable, "--workdir", workdir}, &so, &se); code != 0 {
		t.Fatalf("unknown agent with --best-effort: exit %d, want 0; stderr=%q", code, se.String())
	}
	if !strings.Contains(se.String(), "best-effort") {
		t.Fatalf("expected a best-effort skip warning on stderr, got %q", se.String())
	}
}

// TestInternalMaterializeSkillsBestEffortExitsZeroOnResolveCityError guards
// the pre_start robustness fix: when the city itself can't be resolved (e.g.
// GC_CITY unset, cwd outside any city, city directory missing), --best-effort
// must warn and exit 0 so session start is not fatal.
func TestInternalMaterializeSkillsBestEffortExitsZeroOnResolveCityError(t *testing.T) {
	clearGCEnv(t)
	// Change cwd to an isolated tempdir so all city-discovery steps fail:
	// no GC_CITY, no GC_DIR, no registered cities (GC_HOME is also a fresh
	// tempdir set by clearGCEnv), and the walk-up from cwd finds nothing.
	t.Chdir(t.TempDir())

	workdir := t.TempDir()
	const agent = "some-agent"

	// Direct call (no --best-effort): unresolvable city is fatal.
	var so, se bytes.Buffer
	if code := run([]string{"internal", "materialize-skills", "--agent", agent, "--workdir", workdir}, &so, &se); code == 0 {
		t.Fatalf("city not found without --best-effort: got exit 0, want non-zero; stderr=%q", se.String())
	}

	// --best-effort: warn and exit 0 so pre_start is not fatal.
	so.Reset()
	se.Reset()
	if code := run([]string{"internal", "materialize-skills", "--best-effort", "--agent", agent, "--workdir", workdir}, &so, &se); code != 0 {
		t.Fatalf("city not found with --best-effort: exit %d, want 0; stderr=%q", code, se.String())
	}
	if !strings.Contains(se.String(), "best-effort") {
		t.Fatalf("expected a best-effort skip warning on stderr, got %q", se.String())
	}
}

// TestInternalMaterializeSkillsBestEffortExitsZeroOnLoadCityConfigError guards
// the case where the city directory exists (has .gc/) but city.toml is absent
// or unreadable. Under --best-effort this must warn and exit 0.
func TestInternalMaterializeSkillsBestEffortExitsZeroOnLoadCityConfigError(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	// .gc/ present → passes validateCityPath; no city.toml → loadCityConfig fails.
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	t.Setenv("GC_CITY", cityDir)

	workdir := t.TempDir()
	var so, se bytes.Buffer
	if code := run([]string{"internal", "materialize-skills", "--best-effort", "--agent", "some-agent", "--workdir", workdir}, &so, &se); code != 0 {
		t.Fatalf("missing city.toml with --best-effort: exit %d, want 0; stderr=%q", code, se.String())
	}
	if !strings.Contains(se.String(), "best-effort") {
		t.Fatalf("expected a best-effort skip warning on stderr, got %q", se.String())
	}
}

// TestInternalMaterializeSkillsNonBestEffortFailsOnLoadCityConfigError guards
// that the hard-fail path (no --best-effort) still returns non-zero when
// city.toml is missing, so direct invocations get a clear error.
func TestInternalMaterializeSkillsNonBestEffortFailsOnLoadCityConfigError(t *testing.T) {
	clearGCEnv(t)
	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	t.Setenv("GC_CITY", cityDir)

	var so, se bytes.Buffer
	if code := run([]string{"internal", "materialize-skills", "--agent", "some-agent", "--workdir", t.TempDir()}, &so, &se); code == 0 {
		t.Fatalf("missing city.toml without --best-effort: got exit 0, want non-zero; stderr=%q", se.String())
	}
}

// TestSharedCatalogSnapshotFrontmatterNameCompatibility pins that the
// shared-catalog snapshot carries FrontmatterName and that a snapshot
// written before the field existed still decodes to the same skill
// identity, with an empty FrontmatterName.
func TestSharedCatalogSnapshotFrontmatterNameCompatibility(t *testing.T) {
	t.Parallel()
	current := materialize.CityCatalog{
		Entries: []materialize.SkillEntry{{
			Name:            "core.gc-work",
			Source:          "/packs/core/skills/gc-work",
			Origin:          "core",
			Description:     "Working with beads",
			FrontmatterName: "gc-work",
		}},
		OwnedRoots: []string{"/packs/core/skills"},
	}
	encoded, err := encodeSharedCatalogSnapshot(current)
	if err != nil {
		t.Fatalf("encodeSharedCatalogSnapshot: %v", err)
	}
	roundTrip, err := decodeSharedCatalogSnapshot(encoded)
	if err != nil {
		t.Fatalf("decodeSharedCatalogSnapshot: %v", err)
	}
	if !reflect.DeepEqual(roundTrip, current) {
		t.Fatalf("round trip = %+v, want %+v", roundTrip, current)
	}

	old := `{"Entries":[{"Name":"core.gc-work","Source":"/packs/core/skills/gc-work","Origin":"core","Description":"Working with beads"}],"OwnedRoots":["/packs/core/skills"],"Shadowed":null}`
	decoded, err := decodeSharedCatalogSnapshot(base64.StdEncoding.EncodeToString([]byte(old)))
	if err != nil {
		t.Fatalf("decoding pre-FrontmatterName snapshot: %v", err)
	}
	want := current
	want.Entries = []materialize.SkillEntry{current.Entries[0]}
	want.Entries[0].FrontmatterName = ""
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("pre-FrontmatterName snapshot decoded = %+v, want %+v", decoded, want)
	}
}

// The wrapper may pick either CLI at launch; both startup paths must refresh
// both sinks, including links to a retired pack cache, without claiming user data.
func TestWrapperSkillVendorsRefreshBothSinks(t *testing.T) {
	for _, stage1 := range []bool{false, true} {
		t.Run(fmt.Sprintf("stage1=%v", stage1), func(t *testing.T) {
			clearGCEnv(t)
			t.Setenv("GC_HOME", t.TempDir())
			city, work := t.TempDir(), t.TempDir()
			standalone := ""
			cfg := &config.City{
				Session:   config.SessionConfig{Provider: "tmux"},
				Providers: map[string]config.ProviderSpec{"launcher": {Base: &standalone, Command: "launcher", SkillVendors: []string{"claude", "codex", "pi"}}},
				Agents:    []config.Agent{{Name: "worker", Scope: "city", Provider: "launcher"}},
			}
			if stage1 {
				work = city
			}
			var stdout, stderr bytes.Buffer
			run := func() {
				t.Helper()
				var err error
				if stage1 {
					err = runStage1SkillMaterialization(city, cfg, &stderr)
				} else {
					err = materializeSkillsIntoWorkdir(cfg, &cfg.Agents[0], city, work, nil, &stdout, &stderr)
				}
				if err != nil {
					t.Fatalf("materialize: %v; %s", err, stderr.String())
				}
			}
			oldRoot := filepath.Join(t.TempDir(), "old-cache", "skills")
			cfg.PackSkillsDir = oldRoot
			writeSkillSource(t, filepath.Join(oldRoot, "plan"))
			writeSkillSource(t, filepath.Join(oldRoot, "retired"))
			run()
			userRoot := t.TempDir()
			writeSkillSource(t, filepath.Join(userRoot, "notes"))
			for _, sink := range []string{".claude/skills", ".agents/skills"} {
				dir := filepath.Join(work, sink)
				if err := os.Symlink(filepath.Join(userRoot, "notes"), filepath.Join(dir, "user-link")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "user-file"), []byte("keep"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.RemoveAll(filepath.Dir(oldRoot)); err != nil {
				t.Fatal(err)
			}
			cfg.PackSkillsDir = filepath.Join(t.TempDir(), "new-cache", "skills")
			writeSkillSource(t, filepath.Join(cfg.PackSkillsDir, "plan"))
			run()
			for _, sink := range []string{".claude/skills", ".agents/skills"} {
				dir := filepath.Join(work, sink)
				target, err := os.Readlink(filepath.Join(dir, "plan"))
				if err != nil || target != filepath.Join(cfg.PackSkillsDir, "plan") {
					t.Errorf("plan target = %q, %v", target, err)
				}
				if _, err := os.Lstat(filepath.Join(dir, "retired")); !os.IsNotExist(err) {
					t.Errorf("retired link remains: %v", err)
				}
				if b, err := os.ReadFile(filepath.Join(dir, "user-file")); err != nil || string(b) != "keep" {
					t.Errorf("user file changed: %q %v", b, err)
				}
				target, err = os.Readlink(filepath.Join(dir, "user-link"))
				if err != nil || target != filepath.Join(userRoot, "notes") {
					t.Errorf("user link changed: %q %v", target, err)
				}
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range entries {
					if e.Type()&os.ModeSymlink != 0 {
						if _, err := os.Stat(filepath.Join(dir, e.Name())); err != nil {
							t.Errorf("dangling link %s: %v", e.Name(), err)
						}
					}
				}
			}
			if stage1 && len(stage1SkillRequests(city, cfg, &stderr)) != 2 {
				t.Fatal("shared codex/pi sink was not deduplicated")
			}
		})
	}
}

func TestWrapperSkillVendorsContinueAfterSinkFailure(t *testing.T) {
	clearGCEnv(t)
	t.Setenv("GC_HOME", t.TempDir())
	for _, stage1 := range []bool{false, true} {
		city := t.TempDir()
		writeSkillSource(t, filepath.Join(city, "skills", "plan"))
		if err := os.WriteFile(filepath.Join(city, ".claude"), []byte("user file blocking sink"), 0o644); err != nil {
			t.Fatal(err)
		}
		standalone := ""
		cfg := &config.City{PackSkillsDir: filepath.Join(city, "skills"), Providers: map[string]config.ProviderSpec{"launcher": {Base: &standalone, SkillVendors: []string{"claude", "codex"}}}, Agents: []config.Agent{{Name: "worker", Scope: "city", Provider: "launcher"}}}
		var stdout, stderr bytes.Buffer
		if stage1 {
			_ = runStage1SkillMaterialization(city, cfg, &stderr)
		} else if err := materializeSkillsIntoWorkdir(cfg, &cfg.Agents[0], city, city, nil, &stdout, &stderr); err == nil {
			t.Error("expected failure for blocked sink")
		}
		if _, err := os.Stat(filepath.Join(city, ".agents", "skills", "plan", "SKILL.md")); err != nil {
			t.Errorf("second sink not materialized: %v; stderr: %s", err, stderr.String())
		}
		if stderr.Len() == 0 {
			t.Error("sink failure was not reported")
		}
	}
}

func TestWrapperSkillVendorsInvalidSettingRefused(t *testing.T) {
	cfg := &config.City{Providers: map[string]config.ProviderSpec{"launcher": {SkillVendors: []string{"cursor"}}}}
	if err := checkSkillCollisions(cfg, t.TempDir()); err == nil || !strings.Contains(err.Error(), "launcher") || !strings.Contains(err.Error(), "claude") {
		t.Fatalf("bad vendor setting = %v", err)
	}
}
