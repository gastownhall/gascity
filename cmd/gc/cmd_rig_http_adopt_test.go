package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

// gastownhall/gascity#10101 item 2: `gc rig add <folder>` on a folder that
// `bd connect` attached to a remote project registers it without --adopt.
// With the #8601 backport (items 3 and 4) underneath, this is the issue's
// verification step verbatim: no --adopt, no config.yaml, no --prefix.
func TestDoRigAddAdoptsBdConnectedFolderWithoutAdoptFlag(t *testing.T) {
	cityPath := t.TempDir()
	writeSchema2RigCity(t, cityPath, "test-city", "[workspace]\n", "")

	rigPath := filepath.Join(t.TempDir(), "app")
	beads := filepath.Join(rigPath, ".beads")
	if err := os.MkdirAll(beads, 0o755); err != nil {
		t.Fatal(err)
	}
	// Exactly what bd 1.4.0's `bd connect` writes: no config.yaml.
	for name, body := range map[string]string{
		"metadata.json":    adoptHTTPMetadata,
		"http_target.json": `{"url":"https://beads.example.test/v0/projects/p1"}`,
		".gitignore":       "http_target.json\n",
	} {
		if err := os.WriteFile(filepath.Join(beads, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// A stale gc-managed bead event hook: the adopt-only post-provision step
	// (installBeadHooks) removes it, so its absence proves the CLI saw the
	// implicit adopt Provision reported.
	hooksDir := filepath.Join(beads, "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	staleHook := filepath.Join(hooksDir, "on_create")
	if err := os.WriteFile(staleHook, []byte("#!/bin/sh\n# Installed by gc\n\"$GC_BIN\" event emit bead.created\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	orig := rigAdoptStorePrefix
	t.Cleanup(func() { rigAdoptStorePrefix = orig })
	asked := 0
	rigAdoptStorePrefix = func(_, _ string) (string, error) {
		asked++
		return "cloud", nil
	}
	t.Setenv("GC_DOLT", "skip")
	t.Setenv("GC_BEADS", "bd")

	var stdout, stderr bytes.Buffer
	code := doRigAdd(fsys.OSFS{}, cityPath, rigPath, nil, "", "", "", false, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doRigAdd without --adopt on a bd-connected folder returned %d, stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"Prefix: cloud", "Detected a bd connect (http) store", "Adopted existing beads database", "Rig added."} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}
	if asked != 1 {
		t.Errorf("store prefix asked %d times, want once", asked)
	}
	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `prefix = "cloud"`) {
		t.Errorf("city.toml does not pin the project's prefix:\n%s", data)
	}
	if _, err := os.Stat(filepath.Join(beads, "http_target.json")); err != nil {
		t.Fatalf("connected store must be left in place: %v", err)
	}
	if _, err := os.Stat(staleHook); !os.IsNotExist(err) {
		t.Fatalf("the adopt-only bead hook step did not run for the implicit adopt (stat err = %v)", err)
	}
	if _, err := os.Stat(filepath.Join(beads, "dolt")); !os.IsNotExist(err) {
		t.Fatalf("no local Dolt store may be created in a connected folder (stat err = %v)", err)
	}
}

// A Dolt store still needs the explicit flag: the v1.5.3 refusal is unchanged.
func TestDoRigAddStillRefusesDoltStoreWithoutAdoptFlag(t *testing.T) {
	cityPath := t.TempDir()
	writeSchema2RigCity(t, cityPath, "test-city", "[workspace]\n", "")
	rigPath := filepath.Join(t.TempDir(), "webapp")
	writeAdoptPrefixStore(t, rigPath, `{"backend":"dolt","dolt_mode":"embedded","dolt_database":"hv"}`)
	t.Setenv("GC_DOLT", "skip")
	t.Setenv("GC_BEADS", "bd")

	var stdout, stderr bytes.Buffer
	if code := doRigAdd(fsys.OSFS{}, cityPath, rigPath, nil, "", "", "", false, false, &stdout, &stderr); code != 1 {
		t.Fatalf("doRigAdd returned %d, want 1; stdout: %s", code, stdout.String())
	}
	if want := "already contains a beads store; use --adopt to register it"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}
