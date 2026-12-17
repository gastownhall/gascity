package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/builtinpacks"
	"github.com/gastownhall/gascity/internal/fsys"
)

func TestResolveLockedRemoteImportAcceptsBundledSyntheticCache(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := bundledPackSource()
	commit := canonicalBundledCommit(source)
	writeBundledImportLock(t, cityDir, source, commit)
	cacheDir := bundledRepoCacheDir(home, source, commit)
	if err := builtinpacks.MaterializeSyntheticRepo(cacheDir, builtinpacks.Repository, commit); err != nil {
		t.Fatalf("materialize synthetic repo: %v", err)
	}

	got, ok, err := resolveLockedRemoteImport(source, cityDir, false)
	if err != nil {
		t.Fatalf("resolveLockedRemoteImport: %v", err)
	}
	if !ok {
		t.Fatal("resolveLockedRemoteImport ok = false, want true")
	}
	if got != cacheDir {
		t.Fatalf("cacheDir = %q, want %q", got, cacheDir)
	}
}

// TestResolveLockedRemoteImportFastPathToleratesBundledSyntheticContentDrift
// pins that the resolution hot path uses ValidateSyntheticRepoFast (marker-only).
// File-level content drift does not affect the marker, so the fast validator
// accepts the cache. Per-file content drift is caught by ValidateSyntheticRepo
// on install, doctor, and post-materialization paths — not on the resolution path.
func TestResolveLockedRemoteImportFastPathToleratesBundledSyntheticContentDrift(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := bundledPackSource()
	commit := canonicalBundledCommit(source)
	writeBundledImportLock(t, cityDir, source, commit)
	cacheDir := bundledRepoCacheDir(home, source, commit)
	if err := builtinpacks.MaterializeSyntheticRepo(cacheDir, builtinpacks.Repository, commit); err != nil {
		t.Fatalf("materialize synthetic repo: %v", err)
	}
	writeTestFile(t, cacheDir, "internal/bootstrap/packs/core/pack.toml", `
[pack]
name = "tampered"
schema = 1
`)

	_, ok, err := resolveLockedRemoteImport(source, cityDir, false)
	if err != nil {
		t.Fatalf("fast-path resolution must not reject content drift: %v", err)
	}
	if !ok {
		t.Fatal("resolveLockedRemoteImport ok = false, want true")
	}
}

// TestResolveLockedRemoteImportFastPathToleratesBundledSyntheticExtraFile
// pins that the resolution hot path uses ValidateSyntheticRepoFast (marker-only).
// Extra files in the cache directory do not affect the marker, so the fast
// validator accepts the cache. Unexpected-file detection is full-validator-only
// (ValidateSyntheticRepo) and runs on install, doctor, and post-materialization.
func TestResolveLockedRemoteImportFastPathToleratesBundledSyntheticExtraFile(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := bundledPackSource()
	commit := canonicalBundledCommit(source)
	writeBundledImportLock(t, cityDir, source, commit)
	cacheDir := bundledRepoCacheDir(home, source, commit)
	if err := builtinpacks.MaterializeSyntheticRepo(cacheDir, builtinpacks.Repository, commit); err != nil {
		t.Fatalf("materialize synthetic repo: %v", err)
	}
	writeTestFile(t, cacheDir, "internal/bootstrap/packs/core/agents/injected/prompt.md", "extra file")

	_, ok, err := resolveLockedRemoteImport(source, cityDir, false)
	if err != nil {
		t.Fatalf("fast-path resolution must not reject extra files: %v", err)
	}
	if !ok {
		t.Fatal("resolveLockedRemoteImport ok = false, want true")
	}
}

func TestResolveInstalledRemoteImportAcceptsBundledSyntheticCache(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := bundledPackSource()
	commit := canonicalBundledCommit(source)
	writeBundledImportLock(t, cityDir, source, commit)
	cacheDir := bundledRepoCacheDir(home, source, commit)
	if err := builtinpacks.MaterializeSyntheticRepo(cacheDir, builtinpacks.Repository, commit); err != nil {
		t.Fatalf("materialize synthetic repo: %v", err)
	}

	got, err := resolveInstalledRemoteImport(source, "", cityDir, false)
	if err != nil {
		t.Fatalf("resolveInstalledRemoteImport: %v", err)
	}
	if got != cacheDir {
		t.Fatalf("cacheDir = %q, want %q", got, cacheDir)
	}
}

func TestResolveImportPackRefAcceptsPublicGastownSyntheticCache(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := PublicGastownPackSource
	commit := strings.TrimPrefix(PublicGastownPackVersion, "sha:")
	writeBundledImportLock(t, cityDir, source, commit)
	cacheDir := bundledRepoCacheDir(home, source, commit)
	if err := builtinpacks.MaterializeSyntheticRepo(cacheDir, builtinpacks.PublicRepository, commit); err != nil {
		t.Fatalf("materialize synthetic repo: %v", err)
	}

	got, err := resolveImportPackRef(source, "", cityDir, cityDir, false)
	if err != nil {
		t.Fatalf("resolveImportPackRef: %v", err)
	}
	want := filepath.Join(cacheDir, "gastown")
	if got != want {
		t.Fatalf("import path = %q, want %q", got, want)
	}
}

// TestLoadWithIncludes_RigBundledImportSelfHealsOfflineWithoutLock pins the
// rig-scope analog of the city-scope no-lock bundled fallback: a rig-scoped
// [rigs.*.imports.*] entry naming a bundled source at its canonical pin must
// compose from the binary's embedded content when packs.lock is absent,
// exactly like the byte-identical source declared at city scope. It guards
// against rig imports resolving through the legacy resolvePackRef (which only
// consults packs.lock and the retired include cache, then hard-errors) instead
// of the bundled-aware resolveImportPackRef.
func TestLoadWithIncludes_RigBundledImportSelfHealsOfflineWithoutLock(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := PublicGastownPackSource
	commit := strings.TrimPrefix(PublicGastownPackVersion, "sha:")
	cacheDir := bundledRepoCacheDir(home, source, commit)
	if err := builtinpacks.MaterializeSyntheticRepo(cacheDir, builtinpacks.PublicRepository, commit); err != nil {
		t.Fatalf("materialize synthetic repo: %v", err)
	}

	writeTestFile(t, cityDir, "city.toml", fmt.Sprintf(`
[workspace]
name = "test"

[[rigs]]
name = "proj"
path = "/tmp/proj"

[rigs.imports.gs]
source = %q
version = %q
`, source, PublicGastownPackVersion))

	// Intentionally no packs.lock: the rig-scoped bundled import must
	// self-heal from embedded content offline, just like a city import does
	// before the first `gc import install` writes the lock.
	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes with no packs.lock: %v", err)
	}

	var fromBinding int
	for _, a := range explicitAgents(cfg.Agents) {
		if strings.Contains(a.QualifiedName(), "gs.") {
			fromBinding++
		}
	}
	if fromBinding == 0 {
		t.Fatalf("rig bundled import composed no agents under the gs binding offline; agents=%+v", explicitAgents(cfg.Agents))
	}
}

func TestPublicGastownPackSourceMapsToBundledGastownPack(t *testing.T) {
	name, ok := builtinpacks.NameForSource(PublicGastownPackSource)
	if !ok {
		t.Fatalf("PublicGastownPackSource %q is not recognized as a bundled pack source", PublicGastownPackSource)
	}
	if name != "gastown" {
		t.Fatalf("PublicGastownPackSource maps to bundled pack %q, want gastown", name)
	}
}

func TestResolvePackRefServesLockedImportEvenWithGitRef(t *testing.T) {
	// Regression test: a workspace.includes entry with an explicit "#ref"
	// (e.g., "#main") previously bypassed the import lock and required the
	// city-local .gc/cache/includes/ directory to exist. After the fix,
	// resolvePackRef checks the lock first regardless of the gitRef.
	home, cityDir := setupBundledImportTest(t)
	const source = "https://github.com/example/mypack.git"
	const commit = "abc123def456abc123def456abc123def456abc123de"

	// Write packs.lock so the source is treated as installed.
	writeTestFile(t, cityDir, "packs.lock", fmt.Sprintf(`
schema = 1

[packs.%q]
version = "1.0.0"
commit = %q
fetched = "2026-01-01T00:00:00Z"
`, source, commit))

	// Populate the shared repo cache with a fake git checkout.
	cacheRoot := filepath.Join(home, ".gc", "cache", "repos")
	cacheDir := filepath.Join(cacheRoot, RepoCacheKey(source, commit))
	mustMkdirAll(t, filepath.Join(cacheDir, ".git"), 0o755)
	writeTestFile(t, cacheDir, ".git/index", "idx")
	writeTestFile(t, cacheDir, "pack.toml", "[pack]\nname = \"mypack\"\nschema = 1\n")

	// Stub the git rev-parse / status calls used by validateInstalledRemoteCache.
	orig := runRepoCacheGit
	runRepoCacheGit = func(_ string, args ...string) (string, error) {
		if len(args) > 0 && args[0] == "rev-parse" {
			return commit + "\n", nil
		}
		return "", nil // status --porcelain: clean
	}
	t.Cleanup(func() { runRepoCacheGit = orig })

	// With a "#main" gitRef the old code skipped the lock entirely and
	// went to fetchRemoteInclude (which would fail with "not cached at ...").
	refWithGitRef := source + "#main"

	got, err := resolvePackRef(refWithGitRef, cityDir, cityDir, false)
	if err != nil {
		t.Fatalf("resolvePackRef(%q): %v", refWithGitRef, err)
	}
	if got != cacheDir {
		t.Fatalf("resolvePackRef = %q, want %q", got, cacheDir)
	}
}

func TestResolveLockedRemoteImportSurfacesInvalidBundledMarker(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := bundledPackSource()
	commit := canonicalBundledCommit(source)
	writeBundledImportLock(t, cityDir, source, commit)
	cacheDir := bundledRepoCacheDir(home, source, commit)
	writeTestFile(t, cacheDir, ".gc-bundled-pack-cache.toml", `
schema = 99
repository = "https://github.com/gastownhall/gascity.git"
commit = "abc123def456abc123def456abc123def456abc123de"
content_hash = "sha256:deadbeef"
`)

	_, _, err := resolveLockedRemoteImport(source, cityDir, false)
	if err == nil {
		t.Fatal("expected invalid marker error")
	}
	if !strings.Contains(err.Error(), "synthetic cache is invalid") || !strings.Contains(err.Error(), "unsupported bundled pack cache marker schema 99") {
		t.Fatalf("error = %v, want invalid marker detail", err)
	}
}

func TestResolveLockedRemoteImportRejectsSyntheticMarkerForNonBundledSource(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := "https://github.com/example/other.git//pack"
	commit := "abc123def456"
	writeBundledImportLock(t, cityDir, source, commit)
	cacheDir := bundledRepoCacheDir(home, source, commit)
	writeTestFile(t, cacheDir, ".gc-bundled-pack-cache.toml", fmt.Sprintf(`
schema = 1
repository = %q
commit = %q
content_hash = "sha256:deadbeef"
`, source, commit))

	_, _, err := resolveLockedRemoteImport(source, cityDir, false)
	if err == nil {
		t.Fatal("expected non-bundled synthetic cache to be rejected")
	}
	if !strings.Contains(err.Error(), "locked but not cached") {
		t.Fatalf("error = %v, want ordinary missing-cache error", err)
	}
}

func TestResolveLockedRemoteImportPrefersGitCacheOverInvalidBundledMarker(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := bundledPackSource()
	commit := canonicalBundledCommit(source)
	writeBundledImportLock(t, cityDir, source, commit)
	cacheDir := bundledRepoCacheDir(home, source, commit)
	mustMkdirAll(t, filepath.Join(cacheDir, ".git"), 0o755)
	writeTestFile(t, cacheDir, ".gc-bundled-pack-cache.toml", `
schema = 99
repository = "https://github.com/gastownhall/gascity.git"
commit = "different"
content_hash = "sha256:deadbeef"
`)
	oldRunRepoCacheGit := runRepoCacheGit
	t.Cleanup(func() { runRepoCacheGit = oldRunRepoCacheGit })
	runRepoCacheGit = func(dir string, args ...string) (string, error) {
		if dir != cacheDir {
			t.Fatalf("git dir = %q, want %q", dir, cacheDir)
		}
		switch strings.Join(args, " ") {
		case "rev-parse HEAD":
			return commit, nil
		case "status --porcelain":
			return "", nil
		default:
			t.Fatalf("unexpected git args %q", strings.Join(args, " "))
			return "", nil
		}
	}

	_, ok, err := resolveLockedRemoteImport(source, cityDir, false)
	if err != nil {
		t.Fatalf("resolveLockedRemoteImport: %v", err)
	}
	if !ok {
		t.Fatal("resolveLockedRemoteImport ok = false, want true")
	}
}

func TestValidateInstalledRemoteCacheTreatsBundledGitENOTDIRAsNonCheckout(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "cache")
	if err := os.WriteFile(cacheDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", cacheDir, err)
	}

	source := bundledPackSource()
	err := validateInstalledRemoteCache(source, cacheDir, canonicalBundledCommit(source))
	if err == nil {
		t.Fatal("validateInstalledRemoteCache accepted file cache")
	}
	if !strings.Contains(err.Error(), "synthetic cache is invalid") || !strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("error = %v, want synthetic validation context", err)
	}
	if strings.Contains(err.Error(), "checking cached import") {
		t.Fatalf("error = %v, want ENOTDIR classified as non-checkout", err)
	}
}

func setupBundledImportTest(t *testing.T) (home, cityDir string) {
	t.Helper()
	dir := t.TempDir()
	home = filepath.Join(dir, "home")
	t.Setenv("HOME", home)
	t.Setenv("GC_HOME", filepath.Join(home, ".gc"))
	cityDir = filepath.Join(dir, "city")
	mustMkdirAll(t, cityDir, 0o755)
	return home, cityDir
}

func bundledPackSource() string {
	source, ok := builtinpacks.Source("core")
	if !ok {
		panic("missing core bundled pack source")
	}
	return source
}

func writeBundledImportLock(t *testing.T, cityDir, source, commit string) {
	t.Helper()
	writeTestFile(t, cityDir, "packs.lock", fmt.Sprintf(`
schema = 1

[packs.%q]
version = "1.2.3"
commit = %q
fetched = "2026-04-10T00:00:00Z"
`, source, commit))
}

func bundledRepoCacheDir(home, source, commit string) string {
	return filepath.Join(home, ".gc", "cache", "repos", RepoCacheKey(source, commit))
}

// canonicalBundledCommit returns the only commit the running binary
// pre-seeds from embedded content for a bundled source. Any other commit
// on a bundled source behaves like an ordinary remote import.
func canonicalBundledCommit(source string) string {
	return strings.TrimPrefix(BundledSourcePinnedVersion(source), "sha:")
}

// TestIsBundledSourceAtCanonicalPin pins the gate that decides whether a
// bundled source is served from the binary's embedded content: only the
// source's canonical pin qualifies. Spellings are normalized per
// builtinpacks.SourceLayout — public gascity-packs sources carry the
// public registry pins, while gascity.git sources (including the legacy
// gascity.git gastown spelling) carry the bundled gascity.git pin.
func TestIsBundledSourceAtCanonicalPin(t *testing.T) {
	coreSource := bundledPackSource()
	gascityGitCommit := strings.TrimPrefix(BundledPackImportVersion, "sha:")
	publicGastownCommit := strings.TrimPrefix(PublicGastownPackVersion, "sha:")
	legacyGastownSource := builtinpacks.MustSource("gastown")

	tests := []struct {
		name   string
		source string
		commit string
		want   bool
	}{
		{"core at canonical gascity.git pin", coreSource, gascityGitCommit, true},
		{"core at non-canonical commit", coreSource, "abc123def456abc123def456abc123def456abc123de", false},
		{"public gastown tree URL at public pin", PublicGastownPackSource, publicGastownCommit, true},
		{"public gastown git subpath spelling at public pin", builtinpacks.PublicRepository + "//gastown", publicGastownCommit, true},
		{"public gastown at gascity.git pin", PublicGastownPackSource, gascityGitCommit, false},
		{"legacy gascity.git gastown at gascity.git pin", legacyGastownSource, gascityGitCommit, true},
		{"legacy gascity.git gastown at public pin", legacyGastownSource, publicGastownCommit, false},
		{"non-bundled URL", "https://github.com/example/other.git//pack", gascityGitCommit, false},
		{"empty commit", coreSource, "", false},
		{"core at superseded gascity.git canonical pin", coreSource, lastSupersededCommit(SupersededBundledPackImportVersions), true},
		{"public gastown at superseded public pin", PublicGastownPackSource, lastSupersededCommit(SupersededPublicGastownPackVersions), false},
		{"core at abbreviated superseded pin", coreSource, lastSupersededCommit(SupersededBundledPackImportVersions)[:10], true},
		{"core at uppercase superseded pin", coreSource, strings.ToUpper(lastSupersededCommit(SupersededBundledPackImportVersions)), true},
		{"core at too-short superseded prefix", coreSource, lastSupersededCommit(SupersededBundledPackImportVersions)[:6], false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsBundledSourceAtCanonicalPin(tt.source, tt.commit); got != tt.want {
				t.Fatalf("IsBundledSourceAtCanonicalPin(%q, %q) = %v, want %v", tt.source, tt.commit, got, tt.want)
			}
		})
	}
}

// TestReleasedBundledPinsServeEmbeddedContent pins every bundled pin a
// released gc wrote as canonical: each keeps meaning "the pack bundled with
// gc", so a city that release created loads on this build instead of reading
// as deliberately pinned to an old commit (RELEASING.md, "Re-pin the bundled
// packs"). Releases cut from a hotfix branch re-pin in [release-only]
// commits that never reach main, so main has to list their pins itself.
func TestReleasedBundledPinsServeEmbeddedContent(t *testing.T) {
	coreSource := bundledPackSource()
	for _, tc := range []struct{ release, commit string }{
		{"v1.5.0", "f895c0ff47d6ee9334ed282a416387eb5b084d24"},
		{"hotfix/1.5.1 274c1cfb70", "3dcfe0969e26aac651c5c65c0a5d73f2d8cc16c5"},
		{"hotfix/1.5.1 40404c6cfd", "505dcdcbce087c7b29c6a6eeb4ca37fe646b5e42"},
		{"v1.5.1", "2e643dc2eb5ff84d9853ecaa6961a87a8e4043ae"},
		{"v1.5.2", "5618ef7125124542c1765d6cfe50dfcd975b126a"},
	} {
		if !IsBundledSourceAtCanonicalPin(coreSource, tc.commit) {
			t.Errorf("%s's pin sha:%s is not canonical on this build: append it to SupersededBundledPackImportVersions", tc.release, tc.commit)
		}
	}
}

func lastSupersededCommit(pins []string) string {
	if len(pins) == 0 {
		return ""
	}
	return strings.TrimPrefix(pins[len(pins)-1], "sha:")
}

// TestSupersededGascityGitPinServesEmbeddedContent pins the upgrade path for
// a city whose core/bd/dolt imports carry a superseded gascity.git canonical
// pin (every city created by gc through v1.5.0 carries sha:f895c0ff47). Those
// pins only ever meant "the pack bundled with gc": the commit itself holds
// June 2026 content. Config load must keep serving the running binary's
// embedded content offline, with or without a lock entry, instead of failing
// until "gc doctor --fix" and pointing at "gc import install", which fetched
// the stale commit from git.
func TestSupersededGascityGitPinServesEmbeddedContent(t *testing.T) {
	source := bundledPackSource()
	superseded := lastSupersededCommit(SupersededBundledPackImportVersions)
	if superseded == "" || superseded == canonicalBundledCommit(source) {
		t.Fatalf("superseded pin %q must be set and differ from the canonical pin", superseded)
	}

	t.Run("locked", func(t *testing.T) {
		home, cityDir := setupBundledImportTest(t)
		writeBundledImportLock(t, cityDir, source, superseded)
		got, err := resolveInstalledRemoteImport(source, "sha:"+superseded, cityDir, false)
		if err != nil {
			t.Fatalf("resolveInstalledRemoteImport at superseded gascity.git pin: %v", err)
		}
		if want := bundledRepoCacheDir(home, source, superseded); got != want {
			t.Fatalf("cacheDir = %q, want %q", got, want)
		}
		if err := builtinpacks.ValidateSyntheticRepo(got, builtinpacks.Repository, superseded); err != nil {
			t.Fatalf("superseded pin was not served from embedded content: %v", err)
		}
	})

	t.Run("declared without lock", func(t *testing.T) {
		_, cityDir := setupBundledImportTest(t)
		got, err := resolveInstalledRemoteImport(source, "sha:"+superseded, cityDir, false)
		if err != nil {
			t.Fatalf("resolveInstalledRemoteImport without lock: %v", err)
		}
		if err := builtinpacks.ValidateSyntheticRepoFast(got, builtinpacks.Repository, superseded); err != nil {
			t.Fatalf("superseded declared pin was not served from embedded content: %v", err)
		}
	})
}

// TestBundledSourcePinnedVersionNormalizesSpellings pins the canonical-pin
// lookup across source spellings: every spelling addressing a pack through
// the public gascity-packs repository resolves to that pack's public
// registry pin, while gascity.git spellings resolve to the bundled
// gascity.git pin.
func TestBundledSourcePinnedVersionNormalizesSpellings(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{"public gastown tree URL", PublicGastownPackSource, PublicGastownPackVersion},
		{"public gastown git subpath spelling", builtinpacks.PublicRepository + "//gastown", PublicGastownPackVersion},
		{"public gascity tree URL", PublicGascityPackSource, PublicGascityPackVersion},
		{"public gascity canonical source", builtinpacks.MustSource("gascity"), PublicGascityPackVersion},
		{"core canonical source", bundledPackSource(), BundledPackImportVersion},
		{"legacy gascity.git gastown spelling", builtinpacks.MustSource("gastown"), BundledPackImportVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := BundledSourcePinnedVersion(tt.source); got != tt.want {
				t.Fatalf("BundledSourcePinnedVersion(%q) = %q, want %q", tt.source, got, tt.want)
			}
		})
	}
}

// TestValidateInstalledRemoteCacheRequiresGitForNonCanonicalBundledPin pins
// the new semantics for bundled sources locked at a non-canonical commit:
// they behave exactly like ordinary remote imports. With no cache present
// the load fails with the regular not-cached error — no synthetic-cache
// language — and the loader must not auto-materialize embedded content.
func TestValidateInstalledRemoteCacheRequiresGitForNonCanonicalBundledPin(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := bundledPackSource()
	commit := "abc123def456abc123def456abc123def456abc123de"
	if IsBundledSourceAtCanonicalPin(source, commit) {
		t.Fatalf("test commit %q unexpectedly matches the canonical pin for %q", commit, source)
	}
	writeBundledImportLock(t, cityDir, source, commit)
	cacheDir := bundledRepoCacheDir(home, source, commit)

	_, _, err := resolveLockedRemoteImport(source, cityDir, false)
	if err == nil {
		t.Fatal("expected non-canonical bundled pin without cache to fail")
	}
	if !strings.Contains(err.Error(), "locked but not cached") || !strings.Contains(err.Error(), `run "gc import install"`) {
		t.Fatalf("error = %v, want regular not-cached error", err)
	}
	if strings.Contains(err.Error(), "synthetic") {
		t.Fatalf("error = %v, must not mention the synthetic cache for a non-canonical pin", err)
	}
	if _, statErr := os.Stat(cacheDir); !os.IsNotExist(statErr) {
		t.Fatalf("cache dir %q exists (stat err = %v); non-canonical bundled pin must not auto-materialize embedded content", cacheDir, statErr)
	}
}

// TestResolveInstalledRemoteImportBundledFallbackWithoutLock pins the
// no-lock self-heal: a bundled source with no packs.lock resolves to the
// binary's canonical pin, hydrating the synthetic cache on demand.
func TestResolveInstalledRemoteImportBundledFallbackWithoutLock(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := bundledPackSource()
	commit := strings.TrimPrefix(BundledSourcePinnedVersion(source), "sha:")

	got, err := resolveInstalledRemoteImport(source, "", cityDir, false)
	if err != nil {
		t.Fatalf("resolveInstalledRemoteImport without lock: %v", err)
	}
	want := bundledRepoCacheDir(home, source, commit)
	if got != want {
		t.Fatalf("cacheDir = %q, want %q", got, want)
	}
	if err := builtinpacks.ValidateSyntheticRepo(got, builtinpacks.Repository, commit); err != nil {
		t.Fatalf("fallback did not hydrate a valid synthetic cache: %v", err)
	}
}

// TestResolveInstalledRemoteImportNonBundledStillRequiresLock pins that the
// no-lock fallback stays scoped to bundled sources.
func TestResolveInstalledRemoteImportNonBundledStillRequiresLock(t *testing.T) {
	_, cityDir := setupBundledImportTest(t)

	_, err := resolveInstalledRemoteImport("https://github.com/example/other.git", "", cityDir, false)
	if err == nil || !strings.Contains(err.Error(), "missing packs.lock") {
		t.Fatalf("err = %v, want missing packs.lock error", err)
	}
}

// TestResolveInstalledRemoteImportLockedBundledSelfHealsWhenCacheAbsent pins
// the fresh/upgraded-binary fix: a LOCKED bundled source at its canonical pin
// whose synthetic cache dir is ABSENT must rebuild offline from the binary's
// embedded packs instead of hard-failing with "gc import install". A freshly
// installed binary resolves a new content-hash cache dir (RepoCacheKey folds
// the embedded-content hash), so the locked import's cache legitimately does
// not exist yet — and the embedded content is always available offline, just
// like the no-lock fallback. Guards the tutorial-blocking gc-fatal a fresh
// rc binary hit on "gc start".
func TestResolveInstalledRemoteImportLockedBundledSelfHealsWhenCacheAbsent(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	source := bundledPackSource()
	commit := canonicalBundledCommit(source)
	writeBundledImportLock(t, cityDir, source, commit)
	cacheDir := bundledRepoCacheDir(home, source, commit)
	// Intentionally DO NOT materialize the cache: simulate the fresh-binary
	// content-hash cache dir that does not exist yet.
	if _, err := os.Stat(cacheDir); !os.IsNotExist(err) {
		t.Fatalf("precondition: cache dir should be absent, stat err = %v", err)
	}

	got, err := resolveInstalledRemoteImport(source, "", cityDir, false)
	if err != nil {
		t.Fatalf("resolveInstalledRemoteImport locked+absent bundled cache: %v", err)
	}
	if got != cacheDir {
		t.Fatalf("cacheDir = %q, want %q", got, cacheDir)
	}
	if err := builtinpacks.ValidateSyntheticRepo(got, builtinpacks.Repository, commit); err != nil {
		t.Fatalf("self-heal did not produce a valid synthetic cache: %v", err)
	}
}

// TestResolveInstalledRemoteImportRejectsDeclaredNonCanonicalPinWithoutLock
// pins the declared-version gate: a bundled source declared at a
// non-canonical pin with no lock entry must NOT silently fall back to the
// binary's embedded canonical content — it errors like any other
// uninstalled remote import.
func TestResolveInstalledRemoteImportRejectsDeclaredNonCanonicalPinWithoutLock(t *testing.T) {
	_, cityDir := setupBundledImportTest(t)
	source := bundledPackSource()

	_, err := resolveInstalledRemoteImport(source, "sha:0123456789abcdef0123456789abcdef01234567", cityDir, false)
	if err == nil || !strings.Contains(err.Error(), "missing packs.lock") {
		t.Fatalf("err = %v, want missing packs.lock error for declared non-canonical pin", err)
	}

	// The canonical declared pin (and an empty declaration) still falls back.
	if _, err := resolveInstalledRemoteImport(source, BundledSourcePinnedVersion(source), cityDir, false); err != nil {
		t.Fatalf("canonical declared pin should fall back to embedded content: %v", err)
	}
}

// TestSupersededBundledPinErrorsRecommendDoctorFix pins the upgrade
// remediation UX: a city pinned at a SUPERSEDED canonical public pin (one an
// older gc release wrote as canonical) hard-fails config load when nothing
// is cached for that commit. The error must lead with the offline repair
// purpose-built for this case — "gc doctor --fix" re-pins to the current
// canonical and serves embedded content — and keep "gc import install" as
// the exact-commit network fallback. Without the doctor pointer, every
// public-pin bump strands such cities on a network-only resolution path,
// the exact outcome the superseded-pin machinery exists to prevent.
func TestSupersededBundledPinErrorsRecommendDoctorFix(t *testing.T) {
	if len(SupersededPublicGastownPackVersions) == 0 {
		t.Skip("no superseded public gastown pins in this release")
	}
	superseded := SupersededPublicGastownPackVersions[0]
	source, ok := builtinpacks.CanonicalImportSource("gastown")
	if !ok {
		t.Fatal("bundled gastown pack not registered")
	}

	assertDoctorFirstRemediation := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected superseded pin without cache to fail")
		}
		if !strings.Contains(err.Error(), "superseded canonical") {
			t.Fatalf("error = %v, want the superseded-pin diagnosis", err)
		}
		if !strings.Contains(err.Error(), `run "gc doctor --fix"`) {
			t.Fatalf("error = %v, want gc doctor --fix as the primary (offline) remediation", err)
		}
		if !strings.Contains(err.Error(), `"gc import install"`) {
			t.Fatalf("error = %v, want gc import install as the exact-commit fallback", err)
		}
	}

	t.Run("locked but not cached", func(t *testing.T) {
		_, cityDir := setupBundledImportTest(t)
		writeBundledImportLock(t, cityDir, source, strings.TrimPrefix(superseded, "sha:"))
		_, err := resolveInstalledRemoteImport(source, superseded, cityDir, false)
		assertDoctorFirstRemediation(t, err)
	})

	t.Run("missing packs.lock", func(t *testing.T) {
		_, cityDir := setupBundledImportTest(t)
		_, err := resolveInstalledRemoteImport(source, superseded, cityDir, false)
		assertDoctorFirstRemediation(t, err)
	})

	t.Run("missing packs.lock entry", func(t *testing.T) {
		_, cityDir := setupBundledImportTest(t)
		writeBundledImportLock(t, cityDir, "https://github.com/example/other.git", "0123456789abcdef0123456789abcdef01234567")
		_, err := resolveInstalledRemoteImport(source, superseded, cityDir, false)
		assertDoctorFirstRemediation(t, err)
	})

	// A deliberate user pin at a commit that was never canonical keeps the
	// plain install remediation — the doctor re-pin would not honor it.
	t.Run("non-superseded pin stays plain", func(t *testing.T) {
		_, cityDir := setupBundledImportTest(t)
		_, err := resolveInstalledRemoteImport(source, "sha:0123456789abcdef0123456789abcdef01234567", cityDir, false)
		if err == nil || !strings.Contains(err.Error(), `run "gc import install"`) {
			t.Fatalf("err = %v, want the plain gc import install remediation", err)
		}
		if strings.Contains(err.Error(), "gc doctor --fix") {
			t.Fatalf("err = %v, must not recommend the doctor re-pin for a deliberate non-canonical pin", err)
		}
	})
}

// TestGascityRolesSubpackSharesGascityPinAndCache pins ga-73eoo's config side:
// the gascity template's default rig import (gascity/roles) is a bundled
// subpack of the gascity pack. It carries the gascity pin, is served from
// embedded content only at that pin, shares the gascity pack's synthetic
// cache directory (no second materialization), and moves with the gascity pin
// when the packv2-import-state doctor fix re-pins a superseded canonical one.
func TestGascityRolesSubpackSharesGascityPinAndCache(t *testing.T) {
	roles := PublicGascityRolesPackSource
	if got := BundledSourcePinnedVersion(roles); got != PublicGascityPackVersion {
		t.Fatalf("BundledSourcePinnedVersion(roles) = %q, want the gascity pin %q", got, PublicGascityPackVersion)
	}
	commit := strings.TrimPrefix(PublicGascityPackVersion, "sha:")
	if !IsBundledSourceAtCanonicalPin(roles, commit) {
		t.Fatalf("roles at the gascity pin must be served from embedded content")
	}
	const other = "0123456789abcdef0123456789abcdef01234567"
	if IsBundledSourceAtCanonicalPin(roles, other) {
		t.Fatalf("roles at a non-canonical commit must stay an ordinary remote import")
	}
	if a, b := RepoCacheKey(roles, commit), RepoCacheKey(PublicGascityPackSource, commit); a != b {
		t.Fatalf("roles cache key %s != gascity cache key %s; the subpack must share its parent's synthetic cache", a, b)
	}
	if RepoCacheKey(roles, other) == RepoCacheKey(roles, commit) {
		t.Fatalf("a non-canonical roles pin must not key into the synthetic cache")
	}
	for _, old := range SupersededPublicGascityPackVersions {
		current, ok := SupersededBundledPinTarget(roles, old)
		if !ok || current != PublicGascityPackVersion {
			t.Fatalf("SupersededBundledPinTarget(roles, %s) = (%q, %v), want (%q, true): roles must move with the gascity pin", old, current, ok, PublicGascityPackVersion)
		}
	}
	if _, ok := SupersededBundledPinTarget(roles, "sha:"+other); ok {
		t.Fatalf("a deliberate non-canonical roles pin must not be rewritten")
	}
}

// TestResolveGascityRolesWithoutLockIsOffline pins the ga-73eoo user-facing
// fix: with no packs.lock (a fresh gc init before install) the roles import
// resolves from the binary's embedded gascity tree, and the resolved pack
// root holds the roles pack.toml. No git runs: the cache is synthetic.
func TestResolveGascityRolesWithoutLockIsOffline(t *testing.T) {
	home, cityDir := setupBundledImportTest(t)
	roles := PublicGascityRolesPackSource
	commit := canonicalBundledCommit(roles)

	got, err := resolveInstalledRemoteImport(roles, PublicGascityPackVersion, cityDir, false)
	if err != nil {
		t.Fatalf("resolveInstalledRemoteImport(roles) without lock: %v", err)
	}
	if want := bundledRepoCacheDir(home, PublicGascityPackSource, commit); got != want {
		t.Fatalf("cacheDir = %q, want the gascity pack's synthetic cache %q", got, want)
	}
	if err := builtinpacks.ValidateSyntheticRepo(got, builtinpacks.PublicRepository, commit); err != nil {
		t.Fatalf("roles fallback did not hydrate a valid synthetic cache: %v", err)
	}
	if _, err := os.Stat(filepath.Join(got, "gascity", "roles", "pack.toml")); err != nil {
		t.Fatalf("roles pack root missing from the synthetic cache: %v", err)
	}
	if _, err := os.Stat(filepath.Join(got, ".git")); !os.IsNotExist(err) {
		t.Fatalf("synthetic roles cache must not be a git checkout (stat .git err = %v)", err)
	}
}

// TestMatchSupersededPinSpellings pins the spelling tolerance of the
// superseded-pin match: case-insensitive, "sha:" optional, and an
// abbreviation of at least 7 hex digits that names exactly one entry. Any
// other spelling stays a deliberate pin.
func TestMatchSupersededPinSpellings(t *testing.T) {
	list := []string{
		"sha:f895c0ff47d6ee9334ed282a416387eb5b084d24",
		"sha:f895c0f000000000000000000000000000000000",
		"sha:282d2bf26b1a9396016e90b0128c1cd16b719f4d3af7cd0ea06cf25fbc426d18",
	}
	tests := []struct {
		version string
		want    bool
	}{
		{"sha:f895c0ff47d6ee9334ed282a416387eb5b084d24", true},
		{"SHA:F895C0FF47D6EE9334ED282A416387EB5B084D24", true},
		{"f895c0ff47d6ee9334ed282a416387eb5b084d24", true},
		{"sha:f895c0ff47", true},
		{"sha:F895C0FF", true},
		{"sha:f895c0f", false}, // ambiguous: prefixes two entries
		{"sha:282d2bf", true},  // unique 7-digit prefix
		{"sha:282d2b", false},  // shorter than 7
		{"sha:f895c0ff48", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := matchSupersededPin(tt.version, list); got != tt.want {
			t.Errorf("matchSupersededPin(%q) = %v, want %v", tt.version, got, tt.want)
		}
	}
}
