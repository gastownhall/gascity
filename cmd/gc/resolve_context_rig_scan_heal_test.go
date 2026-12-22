//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/builtinpacks"
	"github.com/gastownhall/gascity/internal/config"
)

// TestRigBindingScanHealsARejectedBuiltinCache pins the rig scan's self-heal:
// a bundled cache whose marker composition rejects fails the no-refresh load,
// so the scan falls back to the full load, whose refresh rewrites the cache,
// and the rig still resolves both by name and from its directory.
func TestRigBindingScanHealsARejectedBuiltinCache(t *testing.T) {
	cityDir := newBdTrimsTestCity(t)
	registerBdTrimsCity(t, cityDir)
	t.Setenv("GC_CITY_PATH", "")

	source, ok := builtinpacks.Source("bd")
	if !ok {
		t.Fatal("no bundled source for the bd pack")
	}
	commit := strings.TrimPrefix(config.BundledSourcePinnedVersion(source), "sha:")
	cacheDir := config.GlobalRepoCachePath(os.Getenv("GC_HOME"), source, commit)
	marker := filepath.Join(cacheDir, ".gc-bundled-pack-cache.toml")
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("reading the bundled cache marker: %v", err)
	}
	corrupted := []byte(strings.Replace(string(data), "repository = ", "repository = \"github.com/wrong/repo\"\nunused = ", 1))
	corrupt := func() {
		t.Helper()
		if err := os.WriteFile(marker, corrupted, 0o644); err != nil {
			t.Fatal(err)
		}
		config.ResetRemoteCacheValidationCache()
		resetBuiltinRuntimeReadyCacheFor(cityDir)
	}

	corrupt()
	if _, err := loadCityConfigWithoutBuiltinPackRefresh(cityDir); err == nil {
		t.Fatal("the corrupted marker does not fail composition; the fixture no longer reaches the fallback")
	}
	config.ResetRemoteCacheValidationCache()

	matches, _, err := registeredRigBindingsByName("frontend", false, authoritativeResolution)
	if err != nil {
		t.Fatalf("registeredRigBindingsByName over a rejected cache: %v", err)
	}
	if len(matches) != 1 || matches[0].Rig.Name != "frontend" {
		t.Fatalf("registeredRigBindingsByName = %#v; want one frontend match", matches)
	}

	corrupt()
	if got := rigFromCwdDir(cityDir, filepath.Join(cityDir, "frontend"), authoritativeResolution); got != "frontend" {
		t.Fatalf("rigFromCwdDir over a rejected cache = %q; want frontend", got)
	}

	repository, _ := builtinpacks.RepositoryForSource(source)
	if err := builtinpacks.ValidateSyntheticRepo(cacheDir, repository, commit); err != nil {
		t.Fatalf("the rig scan's fallback did not heal the cache: %v", err)
	}
}
