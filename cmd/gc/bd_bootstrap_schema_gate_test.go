package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
)

// writeStubBdForTest writes an executable bd into dir that prints version as
// its `version` line, and returns its path.
func writeStubBdForTest(t *testing.T, dir, version string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bd")
	body := "#!/bin/sh\nif [ \"${1:-}\" = version ]; then echo " + strconv.Quote("bd version "+version) + "; fi\nexit 0\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeBdPackCityForTest writes a city whose store runs through the bd pack's
// provider script on a managed Dolt server, with extraToml appended to its
// city.toml, and returns the city path and that provider.
func writeBdPackCityForTest(t *testing.T, extraToml string) (string, string) {
	t.Helper()
	clearInheritedBeadsEnv(t)
	resetWorkspaceEnvCache()
	t.Cleanup(resetWorkspaceEnvCache)
	city := t.TempDir()
	provider := "exec:" + gcBeadsBdScriptPath(city)
	body := "[workspace]\nname = \"demo\"\nprefix = \"gc\"\n\n[beads]\nprovider = " + strconv.Quote(provider) + "\n" + extraToml
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(city, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := contract.EnsureCanonicalMetadata(fsys.OSFS{}, filepath.Join(city, ".beads", "metadata.json"), contract.MetadataState{
		Database:     "dolt",
		Backend:      "dolt",
		DoltMode:     "server",
		DoltDatabase: "hq",
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_BEADS", provider)
	t.Setenv("GC_BEADS_SCOPE_ROOT", city)
	return city, provider
}

// TestBdPackLifecycleEnvCarriesResolvedBdBinary pins that the bd pack's ops
// run the one bd gc resolved for the scope: the scope's init env and the
// city's lifecycle env both carry it as an absolute BD_BIN, whether it came
// from a workspace pin or from PATH, and a stale inherited BD_BIN never
// reaches them. With no bd anywhere BD_BIN stays empty, so the script reports
// the missing bd itself, and a provider outside the bd contract gets no
// PATH-resolved bd.
func TestBdPackLifecycleEnvCarriesResolvedBdBinary(t *testing.T) {
	for _, tc := range []struct {
		name       string
		pin        bool
		pathBd     bool
		ambient    string
		otherProv  bool
		wantPinned bool
		wantEmpty  bool
	}{
		{name: "no pin, bd on PATH", pathBd: true},
		{name: "workspace.env BD_BIN pin", pin: true, pathBd: true, wantPinned: true},
		{name: "stale relative inherited BD_BIN", pathBd: true, ambient: "stale/bd"},
		{name: "no bd anywhere", wantEmpty: true},
		{name: "provider outside the bd contract", pathBd: true, otherProv: true, wantEmpty: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pathDir := t.TempDir()
			pinnedBd := writeStubBdForTest(t, t.TempDir(), "9.9.9")
			extra := ""
			if tc.pin {
				extra = "\n[workspace.env]\nBD_BIN = " + strconv.Quote(pinnedBd) + "\n"
			}
			city, provider := writeBdPackCityForTest(t, extra)
			pathBd := ""
			if tc.pathBd {
				pathBd = writeStubBdForTest(t, pathDir, "9.9.9")
			}
			t.Setenv("PATH", pathDir)
			t.Setenv("BD_BIN", tc.ambient)
			if tc.otherProv {
				provider = "exec:" + filepath.Join(t.TempDir(), "other-provider")
			}

			want := pathBd
			if tc.wantPinned {
				want = pinnedBd
			}
			if tc.wantEmpty {
				want = ""
			} else if resolved, err := resolveBdBinaryForScope(city, city); err != nil || resolved != want {
				t.Fatalf("resolveBdBinaryForScope = %q, %v; want %q", resolved, err, want)
			}

			lifecycle, err := providerLifecycleProcessEnvWithError(city, provider)
			if err != nil {
				t.Fatalf("providerLifecycleProcessEnvWithError: %v", err)
			}
			scopeInit, err := providerLifecycleProcessEnvForScopeInitWithError(city, city, provider)
			if err != nil {
				t.Fatalf("providerLifecycleProcessEnvForScopeInitWithError: %v", err)
			}
			for name, env := range map[string][]string{"city lifecycle env": lifecycle, "scope init env": scopeInit} {
				got, ok := runtimeEnvEntriesToMap(env)["BD_BIN"]
				if want == "" {
					if got != "" {
						t.Errorf("%s BD_BIN = %q, want empty", name, got)
					}
					continue
				}
				if !ok || got != want || !filepath.IsAbs(got) {
					t.Errorf("%s BD_BIN = %q (present=%t), want the resolved %q", name, got, ok, want)
				}
			}
		})
	}
}
