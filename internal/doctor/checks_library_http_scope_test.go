package doctor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	beadsbackend "github.com/steveyegge/beads/backend"
)

// gc 1.6 registers the beads library's http backend, so a `bd connect`ed scope
// is an opaque storage binding the library opens in process. It has no Dolt
// endpoint, runtime state or server to resolve, and the doctor's store checks
// must not report it as a broken Dolt target ("resolve dolt target: ...
// dolt-state.json: no such file"), which every Beads Cloud city showed.

// registerHTTPLibraryBackendForDoctorTest registers "http" with the linked
// beads library for the test, standing in for gc's startup registration.
func registerHTTPLibraryBackendForDoctorTest(t *testing.T) {
	t.Helper()
	if beadsbackend.Registered("http") {
		return
	}
	refuse := func(context.Context, string) (beadsbackend.DoltStorage, error) {
		return nil, errors.New("test backend does not open")
	}
	beadsbackend.Register("http", beadsbackend.Backend{Open: refuse, OpenReadOnly: refuse})
	t.Cleanup(func() { beadsbackend.Deregister("http") })
}

// writeConnectedHTTPScopeForDoctor writes what `bd connect` leaves in scope's
// .beads: metadata naming backend http with no storage fields, and the sidecar.
func writeConnectedHTTPScopeForDoctor(t *testing.T, scope string) {
	t.Helper()
	beadsDir := filepath.Join(scope, ".beads")
	if err := os.MkdirAll(beadsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beadsDir, "metadata.json"), []byte(`{"database":"beads.db","backend":"http"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beadsDir, "http_target.json"), []byte(`{"url":"http://127.0.0.1:1","expect_project_id":"prj_test","api":"v0","previous_backend":"dolt"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// bd connect keeps the workspace's config.yaml, which names its prefix.
	if err := os.WriteFile(filepath.Join(beadsDir, "config.yaml"), []byte("issue-prefix: \"server2\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func libraryStoreOpenResult() beads.StoreOpenResult {
	return beads.StoreOpenResult{
		Store: &spyPingStore{pingFunc: func() error { return nil }},
		Diagnostic: beads.BeadsDiagnostic{
			Store:               beads.BeadsStoreNameLibraryBackendStore,
			NativeStoreEligible: true,
		},
	}
}

func TestBeadsStoreCheck_LibraryHTTPCityHasNoDoltTarget(t *testing.T) {
	registerHTTPLibraryBackendForDoctorTest(t)
	dir := setupCity(t, "[workspace]\nname = \"test\"\n")
	writeConnectedHTTPScopeForDoctor(t, dir)

	c := NewBeadsStoreCheck(dir, func(_ string) (beads.StoreOpenResult, error) {
		return libraryStoreOpenResult(), nil
	})
	r := c.Run(&CheckContext{})
	if r.Status != StatusOK {
		t.Fatalf("status = %d, want OK for an in-process http city; msg = %s", r.Status, r.Message)
	}
	if strings.Contains(r.Message, "dolt") {
		t.Fatalf("message = %q, want no Dolt target for an http city", r.Message)
	}
}

// A connected scope is still opened and pinged: an unreachable server or a
// refused credential is the store's own failure and stays an error.
func TestBeadsStoreCheck_LibraryHTTPCityPingFailureStaysAnError(t *testing.T) {
	registerHTTPLibraryBackendForDoctorTest(t)
	dir := setupCity(t, "[workspace]\nname = \"test\"\n")
	writeConnectedHTTPScopeForDoctor(t, dir)

	c := NewBeadsStoreCheck(dir, func(_ string) (beads.StoreOpenResult, error) {
		res := libraryStoreOpenResult()
		res.Store = &spyPingStore{pingFunc: func() error { return errors.New("bd serve at http://127.0.0.1:1 answered 401 unauthenticated") }}
		return res, nil
	})
	r := c.Run(&CheckContext{})
	if r.Status != StatusError || !strings.Contains(r.Message, "store ping failed") {
		t.Fatalf("status = %d msg = %q, want the ping failure as an error", r.Status, r.Message)
	}
}

func TestRigBeadsCheck_LibraryHTTPRigHasNoDoltTarget(t *testing.T) {
	registerHTTPLibraryBackendForDoctorTest(t)
	dir := setupCity(t, "[workspace]\nname = \"test\"\n")
	rigPath := filepath.Join(dir, "frontend")
	writeConnectedHTTPScopeForDoctor(t, rigPath)

	c := NewRigBeadsCheck(dir, config.Rig{Name: "frontend", Path: rigPath, Prefix: "fe"}, func(_ string) (beads.Store, error) {
		return &spyPingStore{pingFunc: func() error { return nil }}, nil
	})
	r := c.Run(&CheckContext{})
	if r.Status == StatusError {
		t.Fatalf("status = error for an in-process http rig; msg = %s", r.Message)
	}
	if strings.Contains(r.Message, "resolve dolt target") {
		t.Fatalf("message = %q, want no Dolt target for an http rig", r.Message)
	}
}

// Without the backend registered (a build that wires nothing), a scope naming
// http is not a library extension; the check keeps today's answer for it.
func TestValidateBDStoreTargetIgnoresHTTPOnlyWhenRegistered(t *testing.T) {
	dir := setupCity(t, "[workspace]\nname = \"test\"\n")
	writeConnectedHTTPScopeForDoctor(t, dir)
	if scopeIsLibraryExtensionForDoctor(dir) {
		t.Fatal("scopeIsLibraryExtensionForDoctor = true with no http backend registered")
	}
	registerHTTPLibraryBackendForDoctorTest(t)
	if !scopeIsLibraryExtensionForDoctor(dir) {
		t.Fatal("scopeIsLibraryExtensionForDoctor = false for a connected scope with http registered")
	}
	if _, _, active, err := validateBDStoreTarget(dir, dir); active || err != nil {
		t.Fatalf("validateBDStoreTarget(http city) = (active %v, err %v), want inactive and no error", active, err)
	}
}
