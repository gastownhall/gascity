package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFirstManagedDoltCSVValue(t *testing.T) {
	for name, tc := range map[string]struct {
		out  string
		want string
	}{
		"header + value":   {"@@datadir\n/var/db/dolt\n", "/var/db/dolt"},
		"quoted value":     {"@@datadir\n\"/var/db/dolt\"\n", "/var/db/dolt"},
		"crlf":             {"@@datadir\r\n/var/db/dolt\r\n", "/var/db/dolt"},
		"trailing blanks":  {"@@datadir\n/var/db/dolt\n\n", "/var/db/dolt"},
		"header only":      {"@@datadir\n", ""},
		"empty":            {"", ""},
		"whitespace value": {"@@datadir\n   /var/db/dolt   \n", "/var/db/dolt"},
	} {
		if got := firstManagedDoltCSVValue(tc.out); got != tc.want {
			t.Errorf("%s: firstManagedDoltCSVValue(%q) = %q, want %q", name, tc.out, got, tc.want)
		}
	}
}

func TestDataDirIsMismatch(t *testing.T) {
	expected := filepath.Join(t.TempDir(), ".beads", "dolt")
	for name, tc := range map[string]struct {
		serving string
		want    bool
	}{
		"same path":                           {expected, false},
		"same with whitespace":                {"  " + expected + "  ", false},
		"different path":                      {"/some/other/dolt", true},
		"serving empty":                       {"", false}, // cannot conclude → fail open
		"expected matches via trailing slash": {expected + "/", false},
	} {
		if got := dataDirIsMismatch(tc.serving, expected); got != tc.want {
			t.Errorf("%s: dataDirIsMismatch(%q, %q) = %v, want %v", name, tc.serving, expected, got, tc.want)
		}
	}
	if dataDirIsMismatch("/a/b", "") {
		t.Errorf("dataDirIsMismatch with empty expected = true, want false (fail open)")
	}
}

// TestManagedDoltDataDirMismatchForConn exercises the read+compare fix logic via
// the managedDoltServingDataDirFn seam (no live Dolt). This is the check whose
// absence let a port squatter drain the fleet.
func TestManagedDoltDataDirMismatchForConn(t *testing.T) {
	expected := filepath.Join(t.TempDir(), ".beads", "dolt")
	restore := managedDoltServingDataDirFn
	t.Cleanup(func() { managedDoltServingDataDirFn = restore })

	for name, tc := range map[string]struct {
		serving string
		err     error
		want    bool
	}{
		"store is ours":       {serving: expected, want: false},
		"squatter mismatch":   {serving: "/private/tmp/other/.beads/dolt", want: true},
		"probe error":         {err: errors.New("connection refused"), want: false}, // fail open
		"empty result":        {serving: "", want: false},                           // fail open
		"trailing-slash same": {serving: expected + "/", want: false},
	} {
		managedDoltServingDataDirFn = func(_ context.Context, _ string) (string, error) {
			return tc.serving, tc.err
		}
		got := managedDoltDataDirMismatchForConn(context.Background(), expected, "3306", nil)
		if got != tc.want {
			t.Errorf("%s: managedDoltDataDirMismatchForConn = %v, want %v", name, got, tc.want)
		}
	}
}

// TestStoreIdentityHold exercises the reconciler gate: it must hold ONLY when
// there is no assigned work, running sessions exist, AND the identity check
// confirms a mismatch. The identity check is stubbed via the seam so the gate
// is testable without a live store (this is the test that would have caught the
// original startup-only placement bug).
func TestStoreIdentityHold(t *testing.T) {
	restore := managedDoltDataDirMismatchFn
	t.Cleanup(func() { managedDoltDataDirMismatchFn = restore })

	for name, tc := range map[string]struct {
		drainPending bool
		mismatch     bool
		wantHold     bool
		wantProbed   bool
	}{
		"drain pending + mismatch":  {drainPending: true, mismatch: true, wantHold: true, wantProbed: true},
		"drain pending, store ours": {drainPending: true, mismatch: false, wantHold: false, wantProbed: true},
		"no drain skips probe":      {drainPending: false, mismatch: true, wantHold: false, wantProbed: false},
	} {
		probed := false
		managedDoltDataDirMismatchFn = func(_ context.Context, _ string, _ io.Writer) bool {
			probed = true
			return tc.mismatch
		}
		gotHold := storeIdentityHold(context.Background(), "/city", tc.drainPending, nil)
		if gotHold != tc.wantHold {
			t.Errorf("%s: storeIdentityHold = %v, want %v", name, gotHold, tc.wantHold)
		}
		if probed != tc.wantProbed {
			t.Errorf("%s: identity probed = %v, want %v (probe must be gated to a pending drain)", name, probed, tc.wantProbed)
		}
	}
}

// TestManagedDoltServingDataDirWithPasswordUsesDirectQuery pins that a
// configured managed password sends the @@datadir read through the pooled
// driver connection, not the dolt CLI, where a `default` dolt profile's
// password would outrank DOLT_CLI_PASSWORD (see runManagedDoltSQLContext).
func TestManagedDoltServingDataDirWithPasswordUsesDirectQuery(t *testing.T) {
	doltInvocations := installFailingDoltRecorder(t)
	t.Setenv("GC_DOLT_PASSWORD", "secret")
	restore := managedDoltServingDataDirDirectFn
	t.Cleanup(func() { managedDoltServingDataDirDirectFn = restore })
	var gotPort string
	managedDoltServingDataDirDirectFn = func(_ context.Context, port string) (string, error) {
		gotPort = port
		return "/srv/dolt", nil
	}

	got, err := managedDoltServingDataDir(context.Background(), "3311")
	if err != nil {
		t.Fatalf("managedDoltServingDataDir() error = %v", err)
	}
	if got != "/srv/dolt" || gotPort != "3311" {
		t.Fatalf("managedDoltServingDataDir() = %q from port %q, want /srv/dolt from the direct read on 3311", got, gotPort)
	}
	if invocations := doltInvocations(); invocations != "" {
		t.Fatalf("dolt CLI ran with GC_DOLT_PASSWORD set: %s", invocations)
	}
}

// TestManagedDoltServingDataDirWithPasswordAgainstRealServer reads @@datadir
// from a real passworded server while a failing dolt is first on PATH, so the
// read can only have gone over the driver connection. Dolt 2.1.x reports an
// empty @@datadir however the server is started, so the returned value is
// pinned by TestManagedDoltServingDataDirWithPasswordUsesDirectQuery; this test
// pins that the passworded read succeeds and never reports a mismatch.
func TestManagedDoltServingDataDirWithPasswordAgainstRealServer(t *testing.T) {
	realDolt, err := exec.LookPath("dolt")
	if err != nil {
		t.Skip("dolt not installed")
	}
	t.Setenv("GC_DOLT_REAL_BINARY", realDolt)
	doltInvocations := installFailingDoltRecorder(t)
	repoDir, port, _, cleanup := startPasswordedDoltServer(t, "")
	defer cleanup()

	got, err := managedDoltServingDataDir(context.Background(), strconv.Itoa(port))
	if err != nil {
		t.Fatalf("managedDoltServingDataDir() error = %v", err)
	}
	if dataDirIsMismatch(got, repoDir) {
		t.Fatalf("managedDoltServingDataDir() = %q, a mismatch with the server's data dir %q", got, repoDir)
	}
	if invocations := doltInvocations(); invocations != "" {
		t.Fatalf("dolt CLI ran with GC_DOLT_PASSWORD set: %s", invocations)
	}
}

// providerRecordCity returns a bd-store-contract city with no live managed
// port whose provider record is record, its data dir defaulting to the
// city's managed one.
func providerRecordCity(t *testing.T, record doltRuntimeState) string {
	t.Helper()
	t.Setenv("GC_BEADS", "bd")
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if record.DataDir == "" {
		record.DataDir = layout.DataDir
	}
	if err := writeDoltRuntimeStateFile(providerManagedDoltStatePath(cityPath), record); err != nil {
		t.Fatalf("write provider record: %v", err)
	}
	if got := currentResolvableManagedDoltPort(cityPath); got != "" {
		t.Fatalf("currentResolvableManagedDoltPort = %q, want none for record %+v", got, record)
	}
	return cityPath
}

// staleProviderRecordCity returns a bd-store-contract city with no live
// managed port whose provider record names port for dataDir (the city data
// dir when empty) with a pid that has exited, the record a managed Dolt crash
// leaves behind.
func staleProviderRecordCity(t *testing.T, port int, dataDir string) string {
	t.Helper()
	return providerRecordCity(t, doltRuntimeState{
		Running:   true,
		PID:       deadPID(t),
		Port:      port,
		DataDir:   dataDir,
		StartedAt: "2026-10-07T04:14:28Z",
	})
}

// listeningPort returns the port of a loopback listener that stays open
// until the test ends. The cleanup also keeps the listener referenced: a
// listener the test drops is closed by its finalizer at the next GC, which
// would leave the port vacant before the guard dials it.
func listeningPort(t *testing.T) int {
	t.Helper()
	ln := listenOnRandomPort(t)
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

// stubServingDataDir replaces the @@datadir read for the test and returns a
// func reporting the ports it was asked about.
func stubServingDataDir(t *testing.T, serving string, err error) func() []string {
	t.Helper()
	restore := managedDoltServingDataDirFn
	t.Cleanup(func() { managedDoltServingDataDirFn = restore })
	var ports []string
	managedDoltServingDataDirFn = func(_ context.Context, port string) (string, error) {
		ports = append(ports, port)
		return serving, err
	}
	return func() []string { return ports }
}

// TestStoreIdentityHoldProbesStaleRecordedPort pins gastownhall/gascity#7294
// cause 4: while the managed record is stale (dead pid), a foreign server on
// the recorded port must still be caught, or the reconciler drains the fleet
// from the wrong store exactly as in #2930.
func TestStoreIdentityHoldProbesStaleRecordedPort(t *testing.T) {
	port := listeningPort(t)
	cityPath := staleProviderRecordCity(t, port, "")
	probed := stubServingDataDir(t, "/private/tmp/rig/.beads/dolt", nil)

	if !storeIdentityHold(context.Background(), cityPath, true, io.Discard) {
		t.Fatal("storeIdentityHold = false, want a hold for a foreign server on the stale record's port")
	}
	if got := probed(); len(got) != 1 || got[0] != strconv.Itoa(port) {
		t.Fatalf("identity probed ports = %v, want [%d]", got, port)
	}
}

// TestStoreIdentityHoldProbesStalePublishedHint pins the published-hint arm
// of the stale-record fallback, the record a crash leaves in a city whose Dolt
// lifecycle gc owns: with no provider record, a foreign server on the port the
// hint names must still be caught.
func TestStoreIdentityHoldProbesStalePublishedHint(t *testing.T) {
	port := listeningPort(t)
	t.Setenv("GC_BEADS", "bd")
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), doltRuntimeState{
		Running:   true,
		PID:       deadPID(t),
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: "2026-10-07T04:14:28Z",
	}); err != nil {
		t.Fatalf("write published hint: %v", err)
	}
	if got := currentResolvableManagedDoltPort(cityPath); got != "" {
		t.Fatalf("currentResolvableManagedDoltPort = %q, want none for a dead pid", got)
	}
	probed := stubServingDataDir(t, "/private/tmp/rig/.beads/dolt", nil)

	if !storeIdentityHold(context.Background(), cityPath, true, io.Discard) {
		t.Fatal("storeIdentityHold = false, want a hold for a foreign server on the published hint's port")
	}
	if got := probed(); len(got) != 1 || got[0] != strconv.Itoa(port) {
		t.Fatalf("identity probed ports = %v, want [%d]", got, port)
	}
}

// TestStoreIdentityHoldStaleRecordedPortFailsOpen pins that the stale-record
// fallback keeps the guard's fail-open policy: a vacant recorded port is never
// probed, and a probe error never holds.
func TestStoreIdentityHoldStaleRecordedPortFailsOpen(t *testing.T) {
	t.Run("no listener on the recorded port", func(t *testing.T) {
		ln := listenOnRandomPort(t)
		port := ln.Addr().(*net.TCPAddr).Port
		if err := ln.Close(); err != nil {
			t.Fatalf("close listener: %v", err)
		}
		cityPath := staleProviderRecordCity(t, port, "")
		probed := stubServingDataDir(t, "/private/tmp/rig/.beads/dolt", nil)

		if storeIdentityHold(context.Background(), cityPath, true, io.Discard) {
			t.Fatal("storeIdentityHold = true, want false with nothing on the recorded port")
		}
		if got := probed(); len(got) != 0 {
			t.Fatalf("identity probed ports = %v, want no probe of a vacant port", got)
		}
	})
	t.Run("identity probe errors", func(t *testing.T) {
		port := listeningPort(t)
		cityPath := staleProviderRecordCity(t, port, "")
		probed := stubServingDataDir(t, "", errors.New("connection reset"))

		if storeIdentityHold(context.Background(), cityPath, true, io.Discard) {
			t.Fatal("storeIdentityHold = true, want false (fail open) when the probe errors")
		}
		if got := probed(); len(got) != 1 || got[0] != strconv.Itoa(port) {
			t.Fatalf("identity probed ports = %v, want [%d]", got, port)
		}
	})
	t.Run("record for a foreign data dir", func(t *testing.T) {
		port := listeningPort(t)
		cityPath := staleProviderRecordCity(t, port, filepath.Join(t.TempDir(), "other", ".beads", "dolt"))
		probed := stubServingDataDir(t, "/private/tmp/rig/.beads/dolt", nil)

		if storeIdentityHold(context.Background(), cityPath, true, io.Discard) {
			t.Fatal("storeIdentityHold = true, want false for a record of another data dir")
		}
		if got := probed(); len(got) != 0 {
			t.Fatalf("identity probed ports = %v, want no probe for a foreign record", got)
		}
	})
}

// TestStoreIdentityHoldRecordedPortRequiresManagedLifecycle pins that the
// stale-record fallback probes only a city whose Dolt lifecycle gc owns. A
// DoltLite or bd-owned city can keep the provider record a clean
// `gc-beads-bd stop` leaves behind (running false, pid 0, port kept), and a
// hold on whatever later listens on that port would defer every pool drain in
// a city whose store never reads it. When ownership cannot be determined, the
// guard fails open and says why.
func TestStoreIdentityHoldRecordedPortRequiresManagedLifecycle(t *testing.T) {
	t.Run("DoltLite city with a clean-stop record", func(t *testing.T) {
		port := listeningPort(t)
		t.Setenv("GC_BEADS_BACKEND", "doltlite")
		cityPath := providerRecordCity(t, doltRuntimeState{Port: port})
		probed := stubServingDataDir(t, "/private/tmp/rig/.beads/dolt", nil)

		if storeIdentityHold(context.Background(), cityPath, true, io.Discard) {
			t.Fatal("storeIdentityHold = true, want false for a city gc runs no Dolt for")
		}
		if got := probed(); len(got) != 0 {
			t.Fatalf("identity probed ports = %v, want no probe outside a gc-managed lifecycle", got)
		}
	})
	t.Run("ownership cannot be determined", func(t *testing.T) {
		port := listeningPort(t)
		cityPath := staleProviderRecordCity(t, port, "")
		metadataPath := scopeMetadataJSONPath(cityPath)
		if err := os.MkdirAll(filepath.Dir(metadataPath), 0o755); err != nil {
			t.Fatalf("mkdir metadata dir: %v", err)
		}
		if err := os.WriteFile(metadataPath, []byte("{"), 0o644); err != nil {
			t.Fatalf("write unreadable metadata: %v", err)
		}
		if _, err := managedDoltLifecycleOwned(cityPath); err == nil {
			t.Fatal("managedDoltLifecycleOwned succeeded on unreadable metadata, want an ownership error for this fixture")
		}
		probed := stubServingDataDir(t, "/private/tmp/rig/.beads/dolt", nil)
		var stderr bytes.Buffer

		if storeIdentityHold(context.Background(), cityPath, true, &stderr) {
			t.Fatal("storeIdentityHold = true, want false (fail open) when ownership cannot be determined")
		}
		if got := probed(); len(got) != 0 {
			t.Fatalf("identity probed ports = %v, want no probe when ownership cannot be determined", got)
		}
		if !strings.Contains(stderr.String(), "managed dolt ownership") {
			t.Fatalf("stderr = %q, want the ownership error logged", stderr.String())
		}
	})
}
