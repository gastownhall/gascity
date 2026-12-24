package main

import (
	"os"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/contract"
	beadsbackend "github.com/steveyegge/beads/backend"
)

// registerHTTPBackend makes "http" a library extension gc recognizes, and a
// second call — mainExitCode run again in the same process — is a no-op
// rather than the library's duplicate-registration panic.
func TestRegisterHTTPBackendRegistersAnExtensionOnce(t *testing.T) {
	if !beadsbackend.Registered("http") {
		t.Cleanup(func() { beadsbackend.Deregister("http") })
	}
	registerHTTPBackend()
	registerHTTPBackend()
	if !beadsbackend.Registered("http") {
		t.Fatal(`registerHTTPBackend left no "http" backend registered with the beads library`)
	}
	if !contract.IsLibraryExtensionBackend("http") {
		t.Fatal(`IsLibraryExtensionBackend("http") = false after registerHTTPBackend`)
	}
}

// The registration runs from the startup path, before dispatch, so every
// command sees "http" and the User-Agent carries the version cmd_version.go's
// init() resolved.
func TestMainExitCodeRegistersHTTPBackend(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("reading main.go: %v", err)
	}
	body := string(source)
	start := strings.Index(body, "\nfunc mainExitCode(")
	if start < 0 {
		t.Fatal("could not find func mainExitCode in main.go")
	}
	fn := body[start+1:]
	if end := strings.Index(fn, "\nfunc "); end >= 0 {
		fn = fn[:end]
	}
	register := strings.Index(fn, "registerHTTPBackend()")
	dispatch := strings.Index(fn, "run(args, stdout, stderr)")
	if register < 0 || dispatch < 0 || register > dispatch {
		t.Fatal("mainExitCode must call registerHTTPBackend() before dispatching the command")
	}
}
