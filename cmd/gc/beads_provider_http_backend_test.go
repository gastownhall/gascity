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

// httpCityMetadata and httpCitySidecar are what `bd connect` leaves in a
// folder: gc must read them and never rewrite either.
const (
	httpCityMetadata = `{"database":"beads.db","backend":"http"}`
	httpCitySidecar  = `{"url":"http://127.0.0.1:1","project":"prj_test"}`
)

// writeConnectedHTTPCity lays out a `bd connect`ed city whose workspace pins
// BD_BIN to a recording stub. The stub answers the two custom-types reads with
// an empty registration and records every invocation in the returned log.
func writeConnectedHTTPCity(t *testing.T, provider string) (city, bdLog string) {
	t.Helper()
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
	writeHTTPScopeMetadata(t, city)
	if err := os.WriteFile(filepath.Join(city, ".beads", "http_target.json"), []byte(httpCitySidecar), 0o600); err != nil {
		t.Fatal(err)
	}
	return city, bdLog
}

// requireConnectedFolderUntouched asserts .beads still holds exactly what
// `bd connect` wrote: the metadata and sidecar unchanged, and nothing of a
// local Dolt store (no config.yaml, no dolt/ directory, no port mirror).
func requireConnectedFolderUntouched(t *testing.T, city string) {
	t.Helper()
	for name, want := range map[string]string{"metadata.json": httpCityMetadata, "http_target.json": httpCitySidecar} {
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

func readBdCalls(t *testing.T, bdLog string) []string {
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

// initAndHookDir on a connected folder registers gc's custom types through bd
// (a fresh hosted project has none, and convoy creation answers 400 without
// them) and never runs `bd init`, which would silently disconnect it.
func TestInitAndHookDirHTTPScopeRegistersCustomTypesWithoutBdInit(t *testing.T) {
	city, bdLog := writeConnectedHTTPCity(t, "")

	if err := initAndHookDir(city, city, "gc"); err != nil {
		t.Fatalf("initAndHookDir(http city): %v", err)
	}

	calls := readBdCalls(t, bdLog)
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
	requireConnectedFolderUntouched(t, city)
}

func TestScopeSkipsManagedDoltForInitHTTPScope(t *testing.T) {
	city, _ := writeConnectedHTTPCity(t, "")
	got, err := scopeSkipsManagedDoltForInit(city, city)
	if err != nil {
		t.Fatalf("scopeSkipsManagedDoltForInit: %v", err)
	}
	if !got {
		t.Fatal("scopeSkipsManagedDoltForInit = false, want true for an http scope")
	}
}

// An http city has no local server: gc must not claim, start, publish, health
// check or clear a managed Dolt for it.
func TestHTTPCityOwnsNoManagedDoltLifecycle(t *testing.T) {
	city, _ := writeConnectedHTTPCity(t, "")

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
	requireConnectedFolderUntouched(t, city)
}

// startBeadsLifecycle on an http city runs no provider op (no Dolt start, no
// `bd init`) and leaves the connected folder as bd wrote it.
func TestStartBeadsLifecycleHTTPCityStartsNoDolt(t *testing.T) {
	callLog := filepath.Join(t.TempDir(), "provider-calls.log")
	script := writeManagedBdTestScript(t, "#!/bin/sh\necho \"$1\" >> "+callLog+"\nexit 99\n")
	city, _ := writeConnectedHTTPCity(t, "exec:"+script)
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
	requireConnectedFolderUntouched(t, city)
}

// syncConfiguredDoltPortFiles must not write a Dolt config.yaml (carrying gc's
// issue_prefix) or a port mirror into an http city or an http rig.
func TestSyncConfiguredDoltPortFilesSkipsHTTPScopes(t *testing.T) {
	callLog := filepath.Join(t.TempDir(), "provider-calls.log")
	script := writeManagedBdTestScript(t, "#!/bin/sh\necho \"$1\" >> "+callLog+"\nexit 0\n")
	city, _ := writeConnectedHTTPCity(t, "exec:"+script)
	t.Setenv("GC_BEADS", "exec:"+script)
	rig := filepath.Join(city, "frontend")
	writeHTTPScopeMetadata(t, rig)

	requireSyncConfiguredDoltPortFiles(t, city, "exec:"+script, config.DoltConfig{}, "gc", []config.Rig{{Name: "frontend", Path: rig, Prefix: "fe"}})

	for _, scope := range []string{city, rig} {
		for _, name := range []string{"config.yaml", "dolt-server.port"} {
			if _, err := os.Stat(filepath.Join(scope, ".beads", name)); !os.IsNotExist(err) {
				t.Fatalf("%s/.beads/%s written for an http scope (stat err = %v)", scope, name, err)
			}
		}
	}
}

// Custom types for an http rig under a Dolt city run under the rig's own http
// env, not the city's Dolt projection.
func TestProviderOwnedCustomTypesEnvProjectsHTTPForAnHTTPScope(t *testing.T) {
	city, _ := writeConnectedHTTPCity(t, "")
	env, err := providerOwnedScopeCustomTypesEnv(city, city)
	if err != nil {
		t.Fatalf("providerOwnedScopeCustomTypesEnv: %v", err)
	}
	for _, key := range []string{"BEADS_BACKEND", "GC_BEADS_BACKEND"} {
		if _, ok := env[key]; ok {
			t.Fatalf("%s = %q projected for an http scope; bd must read metadata.json", key, env[key])
		}
	}
	for _, key := range []string{"GC_DOLT_HOST", "GC_DOLT_PORT", "BEADS_DOLT_SERVER_PORT"} {
		if env[key] != "" {
			t.Fatalf("%s = %q, want empty for an http scope", key, env[key])
		}
	}
	if got, want := env["BEADS_DIR"], filepath.Join(city, ".beads"); got != want {
		t.Fatalf("BEADS_DIR = %q, want %q", got, want)
	}
}

// #10096: a build that registers the linked library's http client serves the
// scope in process (an opaque storage binding), but the hosted project still
// starts with none of gc's custom types. initAndHookDir must register them on
// that lane too, through the scope's own binding env, and still never run
// `bd init`.
func TestInitAndHookDirLibraryHTTPScopeRegistersCustomTypes(t *testing.T) {
	registerLibraryBackendForTest(t, "http")
	city, bdLog := writeConnectedHTTPCity(t, "")

	if err := initAndHookDir(city, city, "gc"); err != nil {
		t.Fatalf("initAndHookDir(library http city): %v", err)
	}

	calls := readBdCalls(t, bdLog)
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
	requireConnectedFolderUntouched(t, city)
}
