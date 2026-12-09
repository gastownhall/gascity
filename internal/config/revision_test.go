package config

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

func TestRevision_Deterministic(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)

	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}

	h1 := Revision(fsys.OSFS{}, prov, &City{}, dir)
	h2 := Revision(fsys.OSFS{}, prov, &City{}, dir)
	if h1 != h2 {
		t.Errorf("not deterministic: %q vs %q", h1, h2)
	}
	if h1 == "" {
		t.Error("hash should not be empty")
	}
}

func TestRevision_ChangesOnFileModification(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)

	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}

	h1 := Revision(fsys.OSFS{}, prov, &City{}, dir)

	writeFile(t, dir, "city.toml", `[workspace]
name = "changed"
`)

	h2 := Revision(fsys.OSFS{}, prov, &City{}, dir)
	if h1 == h2 {
		t.Error("hash should change when file content changes")
	}
}

func TestRevision_UsesLoadedSourceSnapshot(t *testing.T) {
	dir := t.TempDir()
	cityPath := filepath.Join(dir, "city.toml")
	writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)

	cfg, prov, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	loadedRevision := Revision(fsys.OSFS{}, prov, cfg, dir)

	writeFile(t, dir, "city.toml", `[workspace]
name = "changed"
`)
	afterWriteRevision := Revision(fsys.OSFS{}, prov, cfg, dir)
	if afterWriteRevision != loadedRevision {
		t.Fatalf("revision changed after source file write; got %q, want loaded snapshot %q", afterWriteRevision, loadedRevision)
	}

	reloadedCfg, reloadedProv, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("reloading config: %v", err)
	}
	reloadedRevision := Revision(fsys.OSFS{}, reloadedProv, reloadedCfg, dir)
	if reloadedRevision == loadedRevision {
		t.Fatal("revision did not change after reloading changed source file")
	}
}

func TestRevision_UsesLoadedSnapshotForResolvedInputs(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(t *testing.T, dir string)
		mutate func(t *testing.T, dir string)
	}{
		{
			name: "fragment",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "city.toml", `
include = ["agents.toml"]

[workspace]
name = "test"
`)
				writeFile(t, dir, "agents.toml", `[[agent]]
name = "builder"
`)
			},
			mutate: func(t *testing.T, dir string) {
				writeFile(t, dir, "agents.toml", `[[agent]]
name = "builder-renamed"
`)
			},
		},
		{
			name: "city pack.toml",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)
				writeFile(t, dir, "pack.toml", `[pack]
name = "citypack"
schema = 1

[[agent]]
name = "builder"
`)
			},
			mutate: func(t *testing.T, dir string) {
				writeFile(t, dir, "pack.toml", `[pack]
name = "citypack"
schema = 1

[[agent]]
name = "builder-renamed"
`)
			},
		},
		{
			name: "implicit imports file",
			setup: func(t *testing.T, dir string) {
				gcHome := filepath.Join(dir, "gc-home")
				t.Setenv("GC_HOME", gcHome)
				writeFile(t, gcHome, "implicit-import.toml", `schema = 1

[imports.core]
source = "github.com/gastownhall/gc-core"
version = "0.1.0"
`)
				writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)
			},
			mutate: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "gc-home"), "implicit-import.toml", `schema = 1

[imports.core]
source = "github.com/gastownhall/gc-core"
version = "0.1.1"
`)
			},
		},
		{
			name: "legacy city include pack tree",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "city.toml", `[workspace]
name = "test"
includes = ["packs/shared"]
`)
				writeFile(t, dir, "packs/shared/pack.toml", `[pack]
name = "shared"
schema = 1

[[agent]]
name = "builder"
prompt_template = "prompts/builder.template.md"
`)
				writeFile(t, dir, "packs/shared/prompts/builder.template.md", "first prompt\n")
			},
			mutate: func(t *testing.T, dir string) {
				writeFile(t, dir, "packs/shared/prompts/builder.template.md", "second prompt\n")
			},
		},
		{
			name: "legacy rig include pack tree",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "city.toml", `[workspace]
name = "test"

[[rigs]]
name = "frontend"
path = "../frontend"
includes = ["packs/rig"]
`)
				writeFile(t, dir, "packs/rig/pack.toml", `[pack]
name = "rigpack"
schema = 1

[[agent]]
name = "runner"
scope = "rig"
prompt_template = "prompts/runner.template.md"
`)
				writeFile(t, dir, "packs/rig/prompts/runner.template.md", "first prompt\n")
			},
			mutate: func(t *testing.T, dir string) {
				writeFile(t, dir, "packs/rig/prompts/runner.template.md", "second prompt\n")
			},
		},
		{
			name: "packs.lock",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "city.toml", `[workspace]
name = "test"

[imports.shared]
source = "./packs/shared"
`)
				writeFile(t, dir, "packs/shared/pack.toml", `[pack]
name = "shared"
schema = 1
`)
				writeFile(t, dir, "packs.lock", `schema = 1

[packs."./packs/shared"]
version = "1.0.0"
commit = "aaaa"
`)
			},
			mutate: func(t *testing.T, dir string) {
				writeFile(t, dir, "packs.lock", `schema = 1

[packs."./packs/shared"]
version = "1.0.1"
commit = "bbbb"
`)
			},
		},
		{
			name: "PackV2 city import tree",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "city.toml", `[workspace]
name = "test"

[imports.shared]
source = "./packs/shared"
`)
				writeFile(t, dir, "packs/shared/pack.toml", `[pack]
name = "shared"
schema = 1

[[agent]]
name = "builder"
prompt_template = "prompts/builder.template.md"
`)
				writeFile(t, dir, "packs/shared/prompts/builder.template.md", "first prompt\n")
			},
			mutate: func(t *testing.T, dir string) {
				writeFile(t, dir, "packs/shared/prompts/builder.template.md", "second prompt\n")
			},
		},
		{
			name: "PackV2 rig import tree",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "city.toml", `[workspace]
name = "test"

[[rigs]]
name = "frontend"
path = "../frontend"

[rigs.imports.shared]
source = "./packs/shared"
`)
				writeFile(t, dir, "packs/shared/pack.toml", `[pack]
name = "shared"
schema = 1

[[agent]]
name = "runner"
scope = "rig"
prompt_template = "prompts/runner.template.md"
`)
				writeFile(t, dir, "packs/shared/prompts/runner.template.md", "first prompt\n")
			},
			mutate: func(t *testing.T, dir string) {
				writeFile(t, dir, "packs/shared/prompts/runner.template.md", "second prompt\n")
			},
		},
		{
			name: "convention discovery tree",
			setup: func(t *testing.T, dir string) {
				writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)
				writeFile(t, dir, "agents/builder/prompt.template.md", "first prompt\n")
			},
			mutate: func(t *testing.T, dir string) {
				writeFile(t, dir, "agents/builder/prompt.template.md", "second prompt\n")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			cityPath := filepath.Join(dir, "city.toml")
			tt.setup(t, dir)

			cfg, prov, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
			if err != nil {
				t.Fatalf("LoadWithIncludes: %v", err)
			}
			loadedRevision := Revision(fsys.OSFS{}, prov, cfg, dir)

			tt.mutate(t, dir)
			afterWriteRevision := Revision(fsys.OSFS{}, prov, cfg, dir)
			if afterWriteRevision != loadedRevision {
				t.Fatalf("revision changed after post-load mutation; got %q, want loaded snapshot %q", afterWriteRevision, loadedRevision)
			}

			reloadedCfg, reloadedProv, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
			if err != nil {
				t.Fatalf("reloading config: %v", err)
			}
			reloadedRevision := Revision(fsys.OSFS{}, reloadedProv, reloadedCfg, dir)
			if reloadedRevision == loadedRevision {
				t.Fatal("revision did not change after reloading changed input")
			}
		})
	}
}

func TestRevision_IncludesFragments(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)
	writeFile(t, dir, "agents.toml", `[[agent]]
name = "mayor"
`)

	prov := &Provenance{
		Sources: []string{
			filepath.Join(dir, "city.toml"),
			filepath.Join(dir, "agents.toml"),
		},
	}

	h1 := Revision(fsys.OSFS{}, prov, &City{}, dir)

	// Change fragment.
	writeFile(t, dir, "agents.toml", `[[agent]]
name = "worker"
`)

	h2 := Revision(fsys.OSFS{}, prov, &City{}, dir)
	if h1 == h2 {
		t.Error("hash should change when fragment changes")
	}
}

func TestRevision_IncludesPack(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)
	writeFile(t, dir, "packs/gt/pack.toml", `[pack]
name = "gastown"
schema = 1
`)

	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}
	cfg := &City{Rigs: []Rig{{Name: "hw", Path: "/hw", Includes: []string{"packs/gt"}}}}

	h1 := Revision(fsys.OSFS{}, prov, cfg, dir)

	// Change pack file.
	writeFile(t, dir, "packs/gt/pack.toml", `[pack]
name = "gastown-v2"
schema = 1
`)

	h2 := Revision(fsys.OSFS{}, prov, cfg, dir)
	if h1 == h2 {
		t.Error("hash should change when pack file changes")
	}
}

func TestRevision_IncludesCityPack(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)
	writeFile(t, dir, "packs/shared/agents.toml", `[[agent]]
name = "worker"
`)

	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}
	cfg := &City{Workspace: Workspace{Includes: []string{"packs/shared"}}}

	h1 := Revision(fsys.OSFS{}, prov, cfg, dir)

	writeFile(t, dir, "packs/shared/agents.toml", `[[agent]]
name = "worker-v2"
`)

	h2 := Revision(fsys.OSFS{}, prov, cfg, dir)
	if h1 == h2 {
		t.Error("hash should change when city pack file changes")
	}
}

func TestRevision_IncludesPacksLockWhenPackV2ImportsPresent(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)
	writeFile(t, dir, "packs.lock", `schema = 1

[packs."https://example.com/shared.git"]
version = "1.0.0"
commit = "aaaa"
`)

	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}
	cfg := &City{
		Imports: map[string]Import{
			"shared": {
				Source:  "https://example.com/shared.git",
				Version: "^1.0",
			},
		},
	}

	h1 := Revision(fsys.OSFS{}, prov, cfg, dir)
	writeFile(t, dir, "packs.lock", `schema = 1

[packs."https://example.com/shared.git"]
version = "1.1.0"
commit = "bbbb"
`)
	h2 := Revision(fsys.OSFS{}, prov, cfg, dir)
	if h1 == h2 {
		t.Error("hash should change when packs.lock changes for PackV2 imports")
	}
}

func TestRevision_IncludesConventionDiscoveredCityAgents(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "city.toml", `[workspace]
name = "test"
`)
	writeFile(t, dir, "agents/mayor/prompt.template.md", "first prompt\n")

	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}

	h1 := Revision(fsys.OSFS{}, prov, &City{}, dir)
	writeFile(t, dir, "agents/mayor/prompt.template.md", "second prompt\n")
	h2 := Revision(fsys.OSFS{}, prov, &City{}, dir)
	if h1 == h2 {
		t.Error("hash should change when convention-discovered city agent files change")
	}
}

func TestWatchDirs_ConfigOnly(t *testing.T) {
	dir := t.TempDir()
	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}

	dirs := WatchDirs(prov, &City{}, dir)
	if len(dirs) != 1 {
		t.Fatalf("got %d dirs, want 1", len(dirs))
	}
	if dirs[0] != dir {
		t.Errorf("dir = %q, want %q", dirs[0], dir)
	}
}

func TestWatchDirs_WithFragments(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "conf/agents.toml", "")

	prov := &Provenance{
		Sources: []string{
			filepath.Join(dir, "city.toml"),
			filepath.Join(dir, "conf", "agents.toml"),
		},
	}

	dirs := WatchDirs(prov, &City{}, dir)
	sort.Strings(dirs)

	expected := []string{dir, filepath.Join(dir, "conf")}
	sort.Strings(expected)

	if len(dirs) != 2 {
		t.Fatalf("got %d dirs, want 2: %v", len(dirs), dirs)
	}
	for i := range expected {
		if dirs[i] != expected[i] {
			t.Errorf("dirs[%d] = %q, want %q", i, dirs[i], expected[i])
		}
	}
}

func TestWatchDirs_WithPack(t *testing.T) {
	dir := t.TempDir()
	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}
	cfg := &City{Rigs: []Rig{{Name: "hw", Path: "/hw", Includes: []string{"packs/gt"}}}}

	dirs := WatchDirs(prov, cfg, dir)

	// Should include city dir + pack dir.
	if len(dirs) != 2 {
		t.Fatalf("got %d dirs, want 2: %v", len(dirs), dirs)
	}

	found := false
	for _, d := range dirs {
		if d == filepath.Join(dir, "packs", "gt") {
			found = true
		}
	}
	if !found {
		t.Errorf("pack dir not in watch list: %v", dirs)
	}
}

func TestWatchDirs_WithCityPack(t *testing.T) {
	dir := t.TempDir()
	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}
	cfg := &City{Workspace: Workspace{Includes: []string{"packs/shared"}}}

	dirs := WatchDirs(prov, cfg, dir)

	found := false
	for _, d := range dirs {
		if d == filepath.Join(dir, "packs", "shared") {
			found = true
		}
	}
	if !found {
		t.Errorf("city pack dir not in watch list: %v", dirs)
	}
}

func TestWatchDirs_WithPackV2Imports(t *testing.T) {
	dir := t.TempDir()
	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}
	importDir := filepath.Join(dir, ".gc", "cache", "repos", "abc123", "packs", "base")
	cfg := &City{
		PackDirs: []string{importDir},
	}

	dirs := WatchDirs(prov, cfg, dir)

	found := false
	for _, d := range dirs {
		if d == importDir {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("watch dirs = %v, want PackV2 import dir %q", dirs, importDir)
	}
}

func TestWatchDirs_WithRigPackV2Imports(t *testing.T) {
	dir := t.TempDir()
	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}
	rigImportDir := filepath.Join(dir, ".gc", "cache", "repos", "abc123", "packs", "rig")
	cfg := &City{
		RigPackDirs: map[string][]string{
			"alpha": {rigImportDir},
		},
	}

	dirs := WatchDirs(prov, cfg, dir)

	found := false
	for _, d := range dirs {
		if d == rigImportDir {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("watch dirs = %v, want rig PackV2 import dir %q", dirs, rigImportDir)
	}
}

func TestWatchDirs_IncludesConventionDiscoveryRoots(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "agents/mayor/prompt.template.md", "prompt\n")
	writeFile(t, dir, "commands/reload/run.sh", "#!/bin/sh\n")
	writeFile(t, dir, "doctor/runtime/run.sh", "#!/bin/sh\n")

	prov := &Provenance{
		Sources: []string{filepath.Join(dir, "city.toml")},
	}

	dirs := WatchDirs(prov, &City{}, dir)
	sort.Strings(dirs)

	for _, want := range []string{
		filepath.Join(dir, "agents"),
		filepath.Join(dir, "commands"),
		filepath.Join(dir, "doctor"),
	} {
		found := false
		for _, got := range dirs {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("watch dirs = %v, want %q present", dirs, want)
		}
	}
}

func TestWatchDirs_Deduplicates(t *testing.T) {
	dir := t.TempDir()
	prov := &Provenance{
		Sources: []string{
			filepath.Join(dir, "city.toml"),
			filepath.Join(dir, "agents.toml"),
		},
	}

	dirs := WatchDirs(prov, &City{}, dir)
	if len(dirs) != 1 {
		t.Errorf("got %d dirs, want 1 (deduplicated): %v", len(dirs), dirs)
	}
}

// The revision snapshot is captured at load time so a later Revision() call can
// compare against the config as it was loaded rather than as it is now. Building
// it content-hashes every pack directory, which is pure cost for a caller that
// never computes a Revision — and cmd/gc's city-config loaders do not even
// return the Provenance. LoadOptions.SkipRevisionSnapshot lets those callers
// decline it.
//
// Every read of the snapshot already falls back to reading from disk
// (writeRevisionDirHash -> PackContentHashRecursive, revisionSnapshotFile ->
// fs.ReadFile, revisionConventionDirs -> existingConventionDiscoveryDirsFS), so
// declining it must not change a revision VALUE for anybody. The tests below pin
// that, and pin that the option stays opt-in.

// writeRevisionSnapshotOptCity builds a city whose revision covers more than
// city.toml: a city pack directory and a convention-discovered agents tree, so
// both the directory-hash and the convention-directory fallbacks are exercised.
func writeRevisionSnapshotOptCity(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "city.toml", `[workspace]
name = "revision-snapshot-opt"
includes = ["packs/shared"]
`)
	writeFile(t, dir, "packs/shared/pack.toml", `[pack]
name = "shared"
schema = 1
`)
	writeFile(t, dir, "packs/shared/prompts/worker.md", "worker prompt body\n")
	writeFile(t, dir, "agents/worker/prompt.template.md", "first prompt\n")
	return dir
}

func TestSkipRevisionSnapshot_PreservesRevisionValue(t *testing.T) {
	dir := writeRevisionSnapshotOptCity(t)
	cityPath := filepath.Join(dir, "city.toml")

	capturedCfg, capturedProv, err := LoadWithIncludesOptions(fsys.OSFS{}, cityPath, LoadOptions{})
	if err != nil {
		t.Fatalf("loading with snapshot: %v", err)
	}
	skippedCfg, skippedProv, err := LoadWithIncludesOptions(fsys.OSFS{}, cityPath, LoadOptions{SkipRevisionSnapshot: true})
	if err != nil {
		t.Fatalf("loading without snapshot: %v", err)
	}

	// Without these the test would compare two identical states and pass
	// vacuously.
	if capturedProv.revisionSnapshot == nil {
		t.Fatal("default load captured no snapshot; the two arms are not different states")
	}
	if skippedProv.revisionSnapshot != nil {
		t.Fatal("SkipRevisionSnapshot captured a snapshot anyway")
	}

	captured := Revision(fsys.OSFS{}, capturedProv, capturedCfg, dir)
	skipped := Revision(fsys.OSFS{}, skippedProv, skippedCfg, dir)
	if captured == "" {
		t.Fatal("revision is empty; the fixture is not exercising Revision")
	}
	if captured != skipped {
		t.Fatalf("revision differs without the snapshot:\n  with    %s\n  without %s", captured, skipped)
	}
}

// TestSkipRevisionSnapshot_StillDetectsPackContentChange pins that declining the
// prefetch does not blind revision comparison: editing a file inside a pack must
// still change the revision, which is the property the reconciler depends on
// (regression guard gastownhall/gascity#779). The default arm is a control — it
// proves the edited file participates in the revision at all, so a passing
// skipped arm means something.
func TestSkipRevisionSnapshot_StillDetectsPackContentChange(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts LoadOptions
	}{
		{name: "default", opts: LoadOptions{}},
		{name: "skip snapshot", opts: LoadOptions{SkipRevisionSnapshot: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeRevisionSnapshotOptCity(t)
			cityPath := filepath.Join(dir, "city.toml")

			cfg, prov, err := LoadWithIncludesOptions(fsys.OSFS{}, cityPath, tc.opts)
			if err != nil {
				t.Fatalf("loading: %v", err)
			}
			before := Revision(fsys.OSFS{}, prov, cfg, dir)

			// Revision reaches the pack tree through PackContentHashRecursive,
			// which memoizes each tree behind a cheap per-file (size, mtime)
			// stat fingerprint — so an edit preserving BOTH is served the stale
			// hash by design. The fixture body and the replacement used to be
			// the same length (19 bytes each), leaving mtime as the only
			// discriminator; on a runner whose timestamp granularity is coarser
			// than this subtest's runtime both writes share an mtime and the
			// revision does not move. That is the flake in gastownhall/gascity
			// ga-b675vk, which failed unrelated PRs #5357/#5358.
			//
			// Keep the replacement a different length so the fingerprint moves
			// at any mtime resolution — the same discipline
			// TestPackContentHashRecursiveCachesUnchangedTree already applies
			// with "prompt a (edited, longer)". The guard below fails loudly
			// rather than flakily if a later edit reintroduces a same-size body.
			const editedPrompt = "edited prompt body, deliberately a different length\n"
			promptPath := filepath.Join(dir, "packs", "shared", "prompts", "worker.md")
			info, err := os.Stat(promptPath)
			if err != nil {
				t.Fatalf("stat prompt: %v", err)
			}
			if info.Size() == int64(len(editedPrompt)) {
				t.Fatalf("replacement body must differ in length from the %d-byte original; "+
					"a same-size edit can reuse the memoized pack content hash and flake", info.Size())
			}
			writeFile(t, dir, "packs/shared/prompts/worker.md", editedPrompt)

			reloadedCfg, reloadedProv, err := LoadWithIncludesOptions(fsys.OSFS{}, cityPath, tc.opts)
			if err != nil {
				t.Fatalf("reloading: %v", err)
			}
			after := Revision(fsys.OSFS{}, reloadedProv, reloadedCfg, dir)

			if before == after {
				t.Fatal("pack content edit did not change the revision; reconciler change detection would be blind")
			}
		})
	}
}

// TestLoadWithIncludes_CapturesRevisionSnapshotByDefault pins that the option is
// opt-in, so every existing caller keeps today's load-time-faithful behavior.
func TestLoadWithIncludes_CapturesRevisionSnapshotByDefault(t *testing.T) {
	dir := writeRevisionSnapshotOptCity(t)

	_, prov, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(dir, "city.toml"))
	if err != nil {
		t.Fatalf("loading: %v", err)
	}
	if prov.revisionSnapshot == nil {
		t.Fatal("LoadWithIncludes captured no revision snapshot; the default changed")
	}
}

// editAfterReadFS simulates a config edit that lands while a load is in
// flight: the file is rewritten on disk right after the editAfter-th read of
// target (1-based) returns the original bytes.
type editAfterReadFS struct {
	fsys.OSFS
	target    string
	edited    []byte
	editAfter int
	reads     int
}

func (f *editAfterReadFS) ReadFile(name string) ([]byte, error) {
	data, err := f.OSFS.ReadFile(name)
	if err == nil && name == f.target {
		f.reads++
		if f.reads == f.editAfter {
			if werr := os.WriteFile(name, f.edited, 0o644); werr != nil {
				return nil, werr
			}
		}
	}
	return data, err
}

// Regression for ga-opn27h: a load that straddles an edit of a convention
// agent file must never pair the pre-edit content with the post-edit
// revision. If it does, the controller publishes (old config, new revision),
// never sees a revision change, and loses the edit permanently. Every
// interleaving point (the edit landing after each read the load makes of the
// file) is exercised.
func TestRevision_EditDuringLoadIsNotStampedWithNewRevision(t *testing.T) {
	const original = "scope = \"city\"\n"
	const edited = "scope = \"city\"\nsuspended = true\n"
	// setup writes a fresh city whose helper agent is not suspended.
	setup := func(t *testing.T) (dir, cityPath, agentPath string) {
		dir = t.TempDir()
		writeFile(t, dir, "city.toml", "[workspace]\nname = \"test\"\n")
		writeFile(t, dir, "pack.toml", "[pack]\nname = \"test\"\nschema = 2\n")
		writeFile(t, dir, "agents/helper/agent.toml", original)
		return dir, filepath.Join(dir, "city.toml"), filepath.Join(dir, "agents", "helper", "agent.toml")
	}
	// Count the reads one load makes of the agent file.
	_, cityPath, agentPath := setup(t)
	counter := &editAfterReadFS{target: agentPath}
	if _, _, err := LoadWithIncludes(counter, cityPath); err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if counter.reads == 0 {
		t.Fatal("loader never read the convention agent file; test setup is wrong")
	}

	for k := 1; k <= counter.reads; k++ {
		dir, cityPath, agentPath := setup(t)
		racing := &editAfterReadFS{target: agentPath, edited: []byte(edited), editAfter: k}
		cfg, prov, err := LoadWithIncludes(racing, cityPath)
		if err != nil {
			t.Fatalf("edit after read %d: LoadWithIncludes: %v", k, err)
		}
		loadedSuspended := false
		found := false
		for _, a := range cfg.Agents {
			if a.Name == "helper" {
				found, loadedSuspended = true, a.Suspended
			}
		}
		if !found {
			t.Fatalf("edit after read %d: helper agent not loaded", k)
		}
		loadedRev := Revision(fsys.OSFS{}, prov, cfg, dir)
		freshCfg, freshProv, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
		if err != nil {
			t.Fatalf("edit after read %d: reload: %v", k, err)
		}
		diskRev := Revision(fsys.OSFS{}, freshProv, freshCfg, dir)
		if !loadedSuspended && loadedRev == diskRev {
			t.Fatalf("edit after read %d of %d: load returned pre-edit agent content stamped with the post-edit revision; a reload would never be triggered", k, counter.reads)
		}
	}
}

// Binding a declared rig's path in .gc/site.toml changes the effective config
// (the rig's resolved path), so it must change the revision; otherwise a reload
// after writing site.toml reports "no config changes" and never runs the rig's
// bead lifecycle (gastownhall/gascity#9053).
func TestRevision_ChangesWhenSiteBindingBindsRigPath(t *testing.T) {
	dir := t.TempDir()
	cityPath := filepath.Join(dir, "city.toml")
	rigDir := filepath.Join(dir, "repos", "frontend")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "city.toml", `[workspace]
name = "test"

[[rigs]]
name = "frontend"
`)

	cfg, prov, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	if len(cfg.Rigs) != 1 || cfg.Rigs[0].Path != "" {
		t.Fatalf("before binding: rigs = %+v, want one unbound rig", cfg.Rigs)
	}
	before := Revision(fsys.OSFS{}, prov, cfg, dir)

	writeFile(t, dir, filepath.Join(".gc", "site.toml"), "[[rig]]\nname = \"frontend\"\npath = \""+rigDir+"\"\n")

	reloadedCfg, reloadedProv, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("reloading config: %v", err)
	}
	if len(reloadedCfg.Rigs) != 1 || reloadedCfg.Rigs[0].Path != rigDir {
		t.Fatalf("after binding: rigs = %+v, want frontend bound to %q", reloadedCfg.Rigs, rigDir)
	}
	after := Revision(fsys.OSFS{}, reloadedProv, reloadedCfg, dir)
	if after == before {
		t.Fatalf("revision unchanged (%q) after .gc/site.toml bound rig frontend to %q; reload would skip the rig's bead lifecycle", after, rigDir)
	}
}

// Revision must hash the site-binding bytes the loader actually applied, not
// the file's current bytes. A revision computed from a re-read can pair a
// post-edit file with the pre-edit config it never loaded, letting the runtime
// adopt a revision that already matches disk while its config lacks the
// binding — the same lost-edit shape TestRevision_EditDuringLoadIsNotStamped-
// WithNewRevision guards for convention agents.
func TestRevision_HashesSiteBindingBytesTheLoaderApplied(t *testing.T) {
	dir := t.TempDir()
	cityPath := filepath.Join(dir, "city.toml")
	rigDirA := filepath.Join(dir, "repos", "a")
	rigDirB := filepath.Join(dir, "repos", "b")
	for _, rigDir := range []string{rigDirA, rigDirB} {
		if err := os.MkdirAll(rigDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, dir, "city.toml", "[workspace]\nname = \"test\"\n\n[[rigs]]\nname = \"frontend\"\n")

	writeFile(t, dir, filepath.Join(".gc", "site.toml"), "[[rig]]\nname = \"frontend\"\npath = \""+rigDirA+"\"\n")
	cfgA, provA, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("load with binding A: %v", err)
	}
	revA := Revision(fsys.OSFS{}, provA, cfgA, dir)

	_, provA2, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("second load with binding A: %v", err)
	}

	writeFile(t, dir, filepath.Join(".gc", "site.toml"), "[[rig]]\nname = \"frontend\"\npath = \""+rigDirB+"\"\n")

	if got := Revision(fsys.OSFS{}, provA2, cfgA, dir); got != revA {
		t.Fatalf("revision of a load that applied binding A changed after the file was rewritten to binding B (%q != %q); the runtime could adopt a revision whose config lacks the binding it hashes", got, revA)
	}

	cfgB, provB, err := LoadWithIncludes(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("load with binding B: %v", err)
	}
	if got := Revision(fsys.OSFS{}, provB, cfgB, dir); got == revA {
		t.Fatalf("revision of a fresh load of binding B equals the revision of binding A (%q)", got)
	}
}

// TestRevision_SiteBindingInputs pins which changes to .gc/site.toml (and
// only those) move the revision.
func TestRevision_SiteBindingInputs(t *testing.T) {
	rigA := filepath.Join(t.TempDir(), "a")
	rigB := filepath.Join(t.TempDir(), "b")
	for _, rigDir := range []string{rigA, rigB} {
		if err := os.MkdirAll(rigDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bindA := "[[rig]]\nname = \"frontend\"\npath = \"" + rigA + "\"\n"
	bindB := "[[rig]]\nname = \"frontend\"\npath = \"" + rigB + "\"\n"
	bindAPrefix := "workspace_prefix = \"pp\"\n\n" + bindA

	cases := []struct {
		name string
		// site.toml content for each load; "" means the file is absent.
		first, second string
		// unrelatedBetween writes an unrelated .gc file between the loads.
		unrelatedBetween bool
		secondSkipSnap   bool
		secondHandBuilt  bool
		wantChanged      bool
	}{
		{name: "rebind to another path", first: bindA, second: bindB, wantChanged: true},
		{name: "remove the binding", first: bindA, second: "", wantChanged: true},
		{name: "workspace prefix only", first: bindA, second: bindAPrefix, wantChanged: true},
		{name: "identical bytes", first: bindA, second: bindA},
		{name: "unrelated .gc file changes", first: bindA, second: bindA, unrelatedBetween: true},
		{name: "no site.toml on either load"},
		{name: "skip snapshot same value", first: bindA, second: bindA, secondSkipSnap: true},
		{name: "hand-built provenance falls back to the file", first: bindA, second: bindA, secondHandBuilt: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cityPath := filepath.Join(dir, "city.toml")
			writeFile(t, dir, "city.toml", "[workspace]\nname = \"test\"\n\n[[rigs]]\nname = \"frontend\"\n")
			sitePath := filepath.Join(dir, ".gc", "site.toml")
			writeSite := func(content string) {
				if content == "" {
					if err := os.Remove(sitePath); err != nil && !os.IsNotExist(err) {
						t.Fatalf("remove site binding: %v", err)
					}
					return
				}
				writeFile(t, dir, filepath.Join(".gc", "site.toml"), content)
			}
			rev := func(skipSnapshot, handBuilt bool) string {
				if handBuilt {
					return Revision(fsys.OSFS{}, &Provenance{Sources: []string{cityPath}}, &City{}, dir)
				}
				cfg, prov, err := LoadWithIncludesOptions(fsys.OSFS{}, cityPath, LoadOptions{SkipRevisionSnapshot: skipSnapshot})
				if err != nil {
					t.Fatalf("load: %v", err)
				}
				return Revision(fsys.OSFS{}, prov, cfg, dir)
			}

			writeSite(tc.first)
			first := rev(false, false)
			if tc.unrelatedBetween {
				writeFile(t, dir, filepath.Join(".gc", "other.toml"), "note = true\n")
			}
			writeSite(tc.second)
			second := rev(tc.secondSkipSnap, tc.secondHandBuilt)

			if tc.wantChanged && first == second {
				t.Fatalf("revision unchanged (%q); want a change for %q", first, tc.name)
			}
			if !tc.wantChanged && first != second {
				t.Fatalf("revision changed across %q: %q -> %q", tc.name, first, second)
			}
		})
	}
}
