package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// proxiedRigMetadata is the metadata.json `gc rig add` writes for a rig of a
// born-split city: a proxied-server Dolt workspace with its own proxy root and
// database, which is gc's own managed store although it names a backend of its
// own.
const proxiedRigMetadata = `{"database":"dolt","backend":"dolt","dolt_mode":"proxied-server","dolt_database":"mp"}`

// #9262: on a rig of a born-split city, `gc bd` resolved bd with a bare PATH
// lookup, because the rig's own metadata names a backend, while gc's own store
// for the same rig runs the pinned bd (its runtime env starts from the city's,
// which carries BD_BIN). With a wrapper or shim first on PATH, the split-city
// inventory guard then refused the wrapper: the RC Gate's tutorial goldens 5/6.
// A gc-owned proxied rig resolves the workspace pin, as the city does.
func TestResolveBdBinaryForScopeProxiedRigResolvesThePin(t *testing.T) {
	t.Run("workspace PATH pin", func(t *testing.T) {
		cityDir := t.TempDir()
		pinDir := t.TempDir()
		pinned := filepath.Join(pinDir, "bd")
		writeExecutable(t, pinned, "#!/bin/sh\nexit 0\n")
		ambientDir := t.TempDir()
		writeExecutable(t, filepath.Join(ambientDir, "bd"), "#!/bin/sh\nexit 0\n")
		t.Setenv("PATH", ambientDir)
		t.Setenv("BD_BIN", "")
		cityTOML := "[workspace]\nname = \"demo\"\n[workspace.env]\nPATH = " + strconv.Quote(pinDir) + "\n"
		if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		rigDir := writeProxiedRig(t, cityDir, "my-project")

		got, err := resolveBdBinaryForScope(cityDir, rigDir)
		if err != nil {
			t.Fatalf("resolveBdBinaryForScope(city, proxied rig) error = %v", err)
		}
		if got != pinned {
			t.Fatalf("resolveBdBinaryForScope(city, proxied rig) = %q, want workspace-pinned %q", got, pinned)
		}
	})

	// The tutorial harness's shape: the real bd is an ambient BD_BIN and a
	// wrapper script leads PATH.
	t.Run("ambient BD_BIN over a PATH wrapper", func(t *testing.T) {
		cityDir := t.TempDir()
		realDir := t.TempDir()
		realBd := filepath.Join(realDir, "bd")
		writeExecutable(t, realBd, "#!/bin/sh\nexit 0\n")
		wrapperDir := t.TempDir()
		writeExecutable(t, filepath.Join(wrapperDir, "bd"), "#!/bin/sh\nexec "+realBd+" \"$@\"\n")
		t.Setenv("PATH", wrapperDir)
		t.Setenv("BD_BIN", realBd)
		if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		rigDir := writeProxiedRig(t, cityDir, "my-project")

		got, err := resolveBdBinaryForScope(cityDir, rigDir)
		if err != nil {
			t.Fatalf("resolveBdBinaryForScope(city, proxied rig) error = %v", err)
		}
		if got != realBd {
			t.Fatalf("resolveBdBinaryForScope(city, proxied rig) = %q, want the ambient BD_BIN %q, not the PATH wrapper", got, realBd)
		}
	})
}

// The same through the passthrough: `gc bd --rig` on a proxied rig execs the
// pinned bd, not the ambient one.
func TestGcBdPassthroughProxiedRigRunsThePinnedBd(t *testing.T) {
	cityDir := newGcBdBinaryProbeCity(t)
	pinDir := t.TempDir()
	writeGcBdProbeScript(t, filepath.Join(pinDir, "bd"), "pinned-bd")
	writeGcBdProbeCityTOML(t, cityDir, pinDir, "my-project")
	writeGcBdProbeRig(t, cityDir, "my-project", proxiedRigMetadata)

	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"--rig", "my-project", "list"}, &stdout, &stderr); got != 0 {
		t.Fatalf("doBd(--rig my-project) = %d, want 0; stdout=%q stderr=%q", got, stdout.String(), stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != "pinned-bd" {
		t.Fatalf("executed bd = %q, want workspace-pinned %q", got, "pinned-bd")
	}
}

// writeProxiedRig stages rigs/<name> carrying the proxied-server metadata a
// born-split city's `gc rig add` writes.
func writeProxiedRig(t *testing.T, cityDir, name string) string {
	t.Helper()
	rigDir := filepath.Join(cityDir, "rigs", name)
	if err := os.MkdirAll(filepath.Join(rigDir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scopeMetadataJSONPath(rigDir), []byte(proxiedRigMetadata), 0o600); err != nil {
		t.Fatal(err)
	}
	return rigDir
}
