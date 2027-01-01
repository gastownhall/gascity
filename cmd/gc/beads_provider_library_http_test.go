package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// The in-process http lane: a build that registers the beads library's http
// backend (registerHTTPBackend) opens a `bd connect`ed scope through the
// library as an opaque storage binding. These tests pin what gc's provider
// lifecycle does for such a scope: it registers gc's custom bead types through
// bd (a fresh hosted project has none, #10096), and it never runs `bd init`,
// starts or publishes a managed Dolt, or rewrites the folder bd connect wrote.

// libraryHTTPCityMetadata and libraryHTTPCitySidecar are what `bd connect`
// leaves in a folder: gc must read them and never rewrite either.
const (
	libraryHTTPCityMetadata = `{"database":"beads.db","backend":"http"}`
	libraryHTTPCitySidecar  = `{"url":"http://127.0.0.1:1","project":"prj_test"}`
)

// writeLibraryHTTPScopeMetadata writes the metadata.json `bd connect` leaves in
// scope's .beads.
func writeLibraryHTTPScopeMetadata(t *testing.T, scope string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(scope, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope, ".beads", "metadata.json"), []byte(libraryHTTPCityMetadata), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeConnectedLibraryHTTPCity registers the http backend with the linked
// beads library for the test and lays out a `bd connect`ed city whose
// workspace pins BD_BIN to a recording stub. The stub answers the two
// custom-types reads with an empty registration and records every invocation
// in the returned log.
func writeConnectedLibraryHTTPCity(t *testing.T, provider string) (city, bdLog string) {
	t.Helper()
	registerLibraryBackendForTest(t, "http")
	clearInheritedBeadsEnv(t)
	city = t.TempDir()
	bdLog = filepath.Join(city, "bd-calls.log")
	stub := filepath.Join(city, "bd-stub")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + bdLog + "\n" +
		"case \"$1 $2\" in\n" +
		"  'config get') printf '{\"key\":\"types.custom\",\"value\":\"\"}\\n' ;;\n" +
		"  'types --json') printf '{\"core_types\":[]}\\n' ;;\n" +
		"esac\nexit 0\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := "[workspace]\nname = \"http-city\"\n\n[workspace.env]\nBD_BIN = \"" + stub + "\"\n"
	if provider != "" {
		cityToml += "\n[beads]\nprovider = \"" + provider + "\"\n"
	}
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	writeLibraryHTTPScopeMetadata(t, city)
	if err := os.WriteFile(filepath.Join(city, ".beads", "http_target.json"), []byte(libraryHTTPCitySidecar), 0o600); err != nil {
		t.Fatal(err)
	}
	return city, bdLog
}

// requireConnectedLibraryHTTPFolderUntouched asserts .beads still holds exactly
// what `bd connect` wrote: the metadata and sidecar unchanged, and nothing of a
// local Dolt store (no config.yaml, no dolt/ directory, no port mirror).
func requireConnectedLibraryHTTPFolderUntouched(t *testing.T, city string) {
	t.Helper()
	for name, want := range map[string]string{"metadata.json": libraryHTTPCityMetadata, "http_target.json": libraryHTTPCitySidecar} {
		got, err := os.ReadFile(filepath.Join(city, ".beads", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if !bytes.Equal(got, []byte(want)) {
			t.Fatalf("%s changed: got %s, want %s", name, got, want)
		}
	}
	for _, name := range []string{"config.yaml", "dolt", "dolt-server.port"} {
		if _, err := os.Stat(filepath.Join(city, ".beads", name)); !os.IsNotExist(err) {
			t.Fatalf(".beads/%s exists for an http city (stat err = %v)", name, err)
		}
	}
}

func readLibraryHTTPBdCalls(t *testing.T, bdLog string) []string {
	t.Helper()
	data, err := os.ReadFile(bdLog)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// #10096: a fresh Beads Cloud project has none of gc's custom bead types, so
// the first convoy or molecule create answers 400 until `gc doctor --fix`.
// initAndHookDir on an in-process http scope must register them through bd,
// under the scope's own binding env, and still never run `bd init`, which
// would disconnect the folder.
func TestInitAndHookDirLibraryHTTPScopeRegistersCustomTypes(t *testing.T) {
	city, bdLog := writeConnectedLibraryHTTPCity(t, "")

	if err := initAndHookDir(city, city, "gc"); err != nil {
		t.Fatalf("initAndHookDir(library http city): %v", err)
	}

	calls := readLibraryHTTPBdCalls(t, bdLog)
	joined := strings.Join(calls, "\n")
	for _, want := range []string{"config get --json types.custom", "types --json", "config set types.custom "} {
		if !strings.Contains(joined, want) {
			t.Errorf("bd calls = %q, want one containing %q", calls, want)
		}
	}
	for _, call := range calls {
		if strings.HasPrefix(call, "init") || strings.Contains(call, " init ") {
			t.Fatalf("bd init ran in a connected folder: %q", call)
		}
	}
	requireConnectedLibraryHTTPFolderUntouched(t, city)
}

// An http rig under a city initializes the same way: types registered in the
// rig's own scope, no bd init, the rig's connected folder untouched.
func TestInitAndHookDirLibraryHTTPRigRegistersCustomTypes(t *testing.T) {
	city, bdLog := writeConnectedLibraryHTTPCity(t, "")
	rig := filepath.Join(city, "frontend")
	writeLibraryHTTPScopeMetadata(t, rig)
	if err := os.WriteFile(filepath.Join(rig, ".beads", "http_target.json"), []byte(libraryHTTPCitySidecar), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := initAndHookDir(city, rig, "fe"); err != nil {
		t.Fatalf("initAndHookDir(library http rig): %v", err)
	}
	joined := strings.Join(readLibraryHTTPBdCalls(t, bdLog), "\n")
	if !strings.Contains(joined, "config set types.custom ") {
		t.Fatalf("bd calls = %q, want the rig's custom types registered", joined)
	}
	requireConnectedLibraryHTTPFolderUntouched(t, rig)
}

// A scope that names a backend nothing registered is not an http scope on this
// lane: initAndHookDir must not treat a merely-named "http" as one when the
// library has no such backend.
func TestLibraryExtensionScopeRequiresTheRegisteredBackend(t *testing.T) {
	scope := t.TempDir()
	writeLibraryHTTPScopeMetadata(t, scope)
	if scopeSelectsLibraryExtensionBackend(scope) {
		t.Fatal("scopeSelectsLibraryExtensionBackend = true with no http backend registered")
	}
	registerLibraryBackendForTest(t, "http")
	if !scopeSelectsLibraryExtensionBackend(scope) {
		t.Fatal("scopeSelectsLibraryExtensionBackend = false for a bd connect'ed scope with http registered")
	}
	if scopeSelectsLibraryExtensionBackend(t.TempDir()) {
		t.Fatal("scopeSelectsLibraryExtensionBackend = true for a scope with no metadata")
	}
}

func TestScopeSkipsManagedDoltForInitLibraryHTTPScope(t *testing.T) {
	city, _ := writeConnectedLibraryHTTPCity(t, "")
	got, err := scopeSkipsManagedDoltForInit(city, city)
	if err != nil {
		t.Fatalf("scopeSkipsManagedDoltForInit: %v", err)
	}
	if !got {
		t.Fatal("scopeSkipsManagedDoltForInit = false, want true for an in-process http scope")
	}
}

// An in-process http city has no local server: gc must not claim, start,
// publish, health check or clear a managed Dolt for it.
func TestLibraryHTTPCityOwnsNoManagedDoltLifecycle(t *testing.T) {
	city, _ := writeConnectedLibraryHTTPCity(t, "")

	if owned, err := managedDoltLifecycleOwned(city); err != nil || owned {
		t.Fatalf("managedDoltLifecycleOwned = (%v, %v), want (false, nil)", owned, err)
	}
	if err := ensureBeadsProvider(city); err != nil {
		t.Fatalf("ensureBeadsProvider: %v", err)
	}
	if err := healthBeadsProviderContext(context.Background(), city, false); err != nil {
		t.Fatalf("healthBeadsProviderContext: %v", err)
	}
	if err := clearManagedDoltRuntimeStateUnlessBound(city); err != nil {
		t.Fatalf("clearManagedDoltRuntimeStateUnlessBound: %v", err)
	}
	requireConnectedLibraryHTTPFolderUntouched(t, city)
}

// startBeadsLifecycle on an in-process http city runs no provider op (no Dolt
// start, no `bd init`) and leaves the connected folder as bd wrote it.
func TestStartBeadsLifecycleLibraryHTTPCityStartsNoDolt(t *testing.T) {
	callLog := filepath.Join(t.TempDir(), "provider-calls.log")
	script := writeManagedBdTestScript(t, "#!/bin/sh\necho \"$1\" >> "+callLog+"\nexit 99\n")
	city, _ := writeConnectedLibraryHTTPCity(t, "exec:"+script)
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", city)
	cfg := &config.City{Workspace: config.Workspace{Name: "http-city"}}

	if err := startBeadsLifecycle(city, "http-city", cfg, io.Discard); err != nil {
		t.Fatalf("startBeadsLifecycle: %v", err)
	}
	if data, err := os.ReadFile(callLog); !os.IsNotExist(err) {
		t.Fatalf("managed provider ran for an http city: %q (err = %v)", data, err)
	}
	if err := stopBeadsProviderBackend(city); err != nil {
		t.Fatalf("stopBeadsProviderBackend: %v", err)
	}
	if data, err := os.ReadFile(callLog); !os.IsNotExist(err) {
		t.Fatalf("managed provider ran on stop for an http city: %q (err = %v)", data, err)
	}
	requireConnectedLibraryHTTPFolderUntouched(t, city)
}

// syncConfiguredDoltPortFiles must not write a Dolt config.yaml (carrying gc's
// issue_prefix) or a port mirror into an in-process http city or http rig.
func TestSyncConfiguredDoltPortFilesSkipsLibraryHTTPScopes(t *testing.T) {
	callLog := filepath.Join(t.TempDir(), "provider-calls.log")
	script := writeManagedBdTestScript(t, "#!/bin/sh\necho \"$1\" >> "+callLog+"\nexit 0\n")
	city, _ := writeConnectedLibraryHTTPCity(t, "exec:"+script)
	t.Setenv("GC_BEADS", "exec:"+script)
	rig := filepath.Join(city, "frontend")
	writeLibraryHTTPScopeMetadata(t, rig)

	requireSyncConfiguredDoltPortFiles(t, city, "exec:"+script, config.DoltConfig{}, "gc", []config.Rig{{Name: "frontend", Path: rig, Prefix: "fe"}})

	for _, scope := range []string{city, rig} {
		for _, name := range []string{"config.yaml", "dolt-server.port"} {
			if _, err := os.Stat(filepath.Join(scope, ".beads", name)); !os.IsNotExist(err) {
				t.Fatalf("%s/.beads/%s written for an http scope (stat err = %v)", scope, name, err)
			}
		}
	}
}

// The custom-types env for an in-process http scope is the scope's own opaque
// binding: no forced backend (bd reads metadata.json and the sidecar itself),
// no Dolt endpoint, the pinned bd, and BEADS_DIR at the scope.
func TestLibraryHTTPScopeCustomTypesEnvProjectsNoDolt(t *testing.T) {
	city, _ := writeConnectedLibraryHTTPCity(t, "")
	env, err := libraryExtensionScopeCustomTypesEnv(city, city)
	if err != nil {
		t.Fatalf("libraryExtensionScopeCustomTypesEnv: %v", err)
	}
	for _, key := range []string{"BEADS_BACKEND", "GC_BEADS_BACKEND"} {
		if v := env[key]; v != "" {
			t.Fatalf("%s = %q projected for an http scope; bd must read metadata.json", key, v)
		}
	}
	for _, key := range []string{"GC_DOLT_HOST", "GC_DOLT_PORT", "BEADS_DOLT_SERVER_PORT", "BEADS_DOLT_SERVER_HOST"} {
		if env[key] != "" {
			t.Fatalf("%s = %q, want empty for an http scope", key, env[key])
		}
	}
	if got, want := env["BEADS_DIR"], filepath.Join(city, ".beads"); got != want {
		t.Fatalf("BEADS_DIR = %q, want %q", got, want)
	}
	if got := env["BD_BIN"]; got != filepath.Join(city, "bd-stub") {
		t.Fatalf("BD_BIN = %q, want the workspace pin", got)
	}
}
