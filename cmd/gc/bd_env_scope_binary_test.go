package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// scopeBdStubOnPATH writes an executable bd stub into a directory of its own,
// puts that directory first on PATH, and returns the stub's absolute path.
// The stub answers `version` — the only thing gc runs it for in these tests —
// with a fixed line naming the stub build.
func scopeBdStubOnPATH(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	bdPath := filepath.Join(dir, "bd")
	const body = "#!/bin/sh\nif [ \"$1\" = version ]; then printf '%s\\n' 'bd version 1.3.4 (gc test stub)'; fi\nexit 0\n"
	if err := os.WriteFile(bdPath, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bdPath
}

// writeScopeBinaryEnvCity writes the minimal city.toml of a bd-contract city,
// appending extraTOML (for a [workspace.env] BD_BIN pin).
func writeScopeBinaryEnvCity(t *testing.T, extraTOML string) string {
	t.Helper()
	city := t.TempDir()
	toml := "[workspace]\nname = \"env-city\"\n\n[beads]\nprovider = \"bd\"\n" + extraTOML
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_BEADS_SCOPE_ROOT", city)
	return city
}

// envBDBinValue returns BD_BIN's value in a KEY=value entry slice.
func envBDBinValue(env []string) (string, bool) {
	for _, entry := range env {
		k, value, ok := strings.Cut(entry, "=")
		if ok && k == "BD_BIN" {
			return value, true
		}
	}
	return "", false
}

// TestBdPackLifecycleEnvCarriesResolvedBdBinary pins part 1 of #5348's fix:
// the bd pack's operations no longer run whichever bd the provider op's PATH
// resolves. The init env of a scope and the city lifecycle env both carry
// BD_BIN pinned to the one absolute bd resolveBdBinaryForScope answers — the
// pin when one is declared, else the PATH bd — never empty while a bd
// resolves and never a stale inherited value. Before the fix both carried
// BD_BIN="" whenever no pin was declared, so the version witness, `bd init`
// and `bd migrate schema` ran an unnamed ambient bd (#5348's cutover).
func TestBdPackLifecycleEnvCarriesResolvedBdBinary(t *testing.T) {
	t.Run("no pin, bd on PATH", func(t *testing.T) {
		city := writeScopeBinaryEnvCity(t, "")
		scope := filepath.Join(city, "rigs", "app")
		bdPath := scopeBdStubOnPATH(t)
		t.Setenv("BD_BIN", "")

		initEnv, err := providerLifecycleProcessEnvForScopeInitWithError(city, scope, "bd")
		if err != nil {
			t.Fatalf("providerLifecycleProcessEnvForScopeInitWithError: %v", err)
		}
		lifecycleEnv, err := providerLifecycleProcessEnvWithError(city, "bd")
		if err != nil {
			t.Fatalf("providerLifecycleProcessEnvWithError: %v", err)
		}
		for name, env := range map[string][]string{"scope init env": initEnv, "city lifecycle env": lifecycleEnv} {
			got, ok := envBDBinValue(env)
			if !ok || got != bdPath {
				t.Fatalf("%s BD_BIN = %q (present=%t), want the resolved PATH bd %q", name, got, ok, bdPath)
			}
		}
	})

	t.Run("workspace.env BD_BIN pin", func(t *testing.T) {
		pinDir := t.TempDir()
		pin := filepath.Join(pinDir, "pinned-bd")
		if err := os.WriteFile(pin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		pathBd := scopeBdStubOnPATH(t)
		city := writeScopeBinaryEnvCity(t, "[workspace.env]\nBD_BIN = \""+pin+"\"\n")
		scope := filepath.Join(city, "rigs", "app")
		t.Setenv("BD_BIN", "")

		initEnv, err := providerLifecycleProcessEnvForScopeInitWithError(city, scope, "bd")
		if err != nil {
			t.Fatalf("providerLifecycleProcessEnvForScopeInitWithError: %v", err)
		}
		lifecycleEnv, err := providerLifecycleProcessEnvWithError(city, "bd")
		if err != nil {
			t.Fatalf("providerLifecycleProcessEnvWithError: %v", err)
		}
		for name, env := range map[string][]string{"scope init env": initEnv, "city lifecycle env": lifecycleEnv} {
			got, _ := envBDBinValue(env)
			if got != pin {
				t.Fatalf("%s BD_BIN = %q, want the declared pin %q (PATH bd was %s)", name, got, pin, pathBd)
			}
		}
	})

	t.Run("stale relative inherited BD_BIN", func(t *testing.T) {
		city := writeScopeBinaryEnvCity(t, "")
		scope := filepath.Join(city, "rigs", "app")
		bdPath := scopeBdStubOnPATH(t)
		t.Setenv("BD_BIN", "leftover-relative-bd")

		initEnv, err := providerLifecycleProcessEnvForScopeInitWithError(city, scope, "bd")
		if err != nil {
			t.Fatalf("providerLifecycleProcessEnvForScopeInitWithError: %v", err)
		}
		got, _ := envBDBinValue(initEnv)
		if got != bdPath {
			t.Fatalf("scope init env BD_BIN = %q, want the resolved PATH bd %q, never the stale inherited value", got, bdPath)
		}
	})

	t.Run("no bd anywhere keeps BD_BIN empty without failing", func(t *testing.T) {
		city := writeScopeBinaryEnvCity(t, "")
		scope := filepath.Join(city, "rigs", "app")
		t.Setenv("PATH", t.TempDir())
		t.Setenv("BD_BIN", "")

		initEnv, err := providerLifecycleProcessEnvForScopeInitWithError(city, scope, "bd")
		if err != nil {
			t.Fatalf("providerLifecycleProcessEnvForScopeInitWithError: %v", err)
		}
		got, ok := envBDBinValue(initEnv)
		if !ok || got != "" {
			t.Fatalf("scope init env BD_BIN = %q (present=%t), want empty so the provider script reports the missing bd itself", got, ok)
		}
	})

	t.Run("a non-bd-contract provider's env is unchanged", func(t *testing.T) {
		city := writeScopeBinaryEnvCity(t, "")
		scope := filepath.Join(city, "rigs", "app")
		bdPath := scopeBdStubOnPATH(t)
		t.Setenv("BD_BIN", "")
		t.Setenv("GC_BEADS", "file")

		initEnv, err := providerLifecycleProcessEnvForScopeInitWithError(city, scope, "file")
		if err != nil {
			t.Fatalf("providerLifecycleProcessEnvForScopeInitWithError: %v", err)
		}
		if got, _ := envBDBinValue(initEnv); got == bdPath {
			t.Fatalf("file provider's env carries the resolved bd %q; the overlay belongs to bd pack ops only", got)
		}
	})
}
