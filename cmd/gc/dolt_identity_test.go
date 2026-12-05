package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"strconv"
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

// scrubManagedDoltGateEnv empties every environment override the squatter
// gate consults, so a test city's provider and layout resolve purely from
// cityPath (env values left over from the host city would redirect them).
func scrubManagedDoltGateEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"GC_BEADS", "GC_BEADS_SCOPE_ROOT", "GC_BEADS_BACKEND",
		"GC_PACK_STATE_DIR", "GC_CITY_RUNTIME_DIR",
		"GC_DOLT_STATE_FILE", "GC_DOLT_PORT", "GC_DOLT_DATA_DIR",
	} {
		t.Setenv(key, "")
	}
}

// writeStaleProviderDoltState records a crashed managed server in the city's
// provider state: running:true with a pid beyond any live process and the
// given port (#7294).
func writeStaleProviderDoltState(t *testing.T, cityPath, dataDir string, port int) {
	t.Helper()
	if err := writeDoltRuntimeStateFile(providerManagedDoltStatePath(cityPath), doltRuntimeState{
		Running:   true,
		PID:       999999,
		Port:      port,
		DataDir:   dataDir,
		StartedAt: "2026-10-07T04:14:28Z",
	}); err != nil {
		t.Fatalf("write stale provider state: %v", err)
	}
}

// TestStoreIdentityHoldProbesRecordedPortWhenStateIsStale is AC-5 of the
// #7294 fix: after the managed server crashes, currentResolvableManagedDoltPort
// returns "" (the record's pid is dead), which made the squatter gate a no-op
// exactly when a foreign server could be sitting on the vacated recorded port.
// The gate now falls back to the recorded port, TCP-gates it, and runs the
// @@datadir mismatch read there: a foreign data dir still holds the drain.
func TestStoreIdentityHoldProbesRecordedPortWhenStateIsStale(t *testing.T) {
	scrubManagedDoltGateEnv(t)
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	port := ln.Addr().(*net.TCPAddr).Port
	writeStaleProviderDoltState(t, cityPath, layout.DataDir, port)

	restore := managedDoltServingDataDirFn
	t.Cleanup(func() { managedDoltServingDataDirFn = restore })
	var probedPort string
	managedDoltServingDataDirFn = func(_ context.Context, port string) (string, error) {
		probedPort = port
		return filepath.Join(t.TempDir(), ".beads", "dolt"), nil // foreign squatter
	}

	if !storeIdentityHold(context.Background(), cityPath, true, nil) {
		t.Fatal("storeIdentityHold on stale state with a squatter on the recorded port = false, want true (the drain must hold)")
	}
	if probedPort != strconv.Itoa(port) {
		t.Fatalf("identity probe port = %q, want the recorded port %d", probedPort, port)
	}
}

// TestStoreIdentityHoldFailsOpenWhenRecordedPortIsVacantOrProbesError is AC-6
// of the #7294 fix: the stale-state fallback must not manufacture a hold.
// When nothing listens on the recorded port there is no squatter to name and
// the probe must not run at all; when the probe runs on a live listener but
// errors, the gate fails open exactly like the live-path probe does.
func TestStoreIdentityHoldFailsOpenWhenRecordedPortIsVacantOrProbesError(t *testing.T) {
	t.Run("vacant recorded port skips the probe", func(t *testing.T) {
		scrubManagedDoltGateEnv(t)
		cityPath := t.TempDir()
		layout, err := resolveManagedDoltRuntimeLayout(cityPath)
		if err != nil {
			t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
		}

		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		if err := ln.Close(); err != nil {
			t.Fatalf("close listener: %v", err)
		}
		writeStaleProviderDoltState(t, cityPath, layout.DataDir, port)

		restore := managedDoltServingDataDirFn
		t.Cleanup(func() { managedDoltServingDataDirFn = restore })
		probed := false
		managedDoltServingDataDirFn = func(_ context.Context, _ string) (string, error) {
			probed = true
			return "/some/other/dolt", nil
		}

		if storeIdentityHold(context.Background(), cityPath, true, nil) {
			t.Fatal("storeIdentityHold on a vacant recorded port = true, want false (nothing is squatting)")
		}
		if probed {
			t.Fatal("identity probe ran against a vacant recorded port; the TCP gate should have stopped it")
		}
	})

	t.Run("probe error on the recorded port fails open", func(t *testing.T) {
		scrubManagedDoltGateEnv(t)
		cityPath := t.TempDir()
		layout, err := resolveManagedDoltRuntimeLayout(cityPath)
		if err != nil {
			t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
		}

		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		port := ln.Addr().(*net.TCPAddr).Port
		writeStaleProviderDoltState(t, cityPath, layout.DataDir, port)

		restore := managedDoltServingDataDirFn
		t.Cleanup(func() { managedDoltServingDataDirFn = restore })
		var probedPort string
		managedDoltServingDataDirFn = func(_ context.Context, port string) (string, error) {
			probedPort = port
			return "", errors.New("connection refused")
		}

		if storeIdentityHold(context.Background(), cityPath, true, nil) {
			t.Fatal("storeIdentityHold with a failing probe on the recorded port = true, want false (fail open)")
		}
		if probedPort != strconv.Itoa(port) {
			t.Fatalf("identity probe port = %q, want the recorded port %d (the listener gates it through)", probedPort, port)
		}
	})
}
