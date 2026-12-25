package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestDoltStateWaitReadyChecksDeletedFilesOnlyInTheExplicitCity(t *testing.T) {
	f := newDoltStateCityBoundary(t)
	clearManagedDoltRuntimeEnvForTest(t, map[string]string{
		"GC_CITY_RUNTIME_DIR": filepath.Dir(filepath.Dir(f.a.PackStateDir)),
		"GC_PACK_STATE_DIR":   f.a.PackStateDir,
		"GC_DOLT_DATA_DIR":    f.a.DataDir,
		"PATH":                t.TempDir(),
	})
	path := filepath.Join(f.a.DataDir, "test-owned-deleted-file")
	if err := os.WriteFile(path, []byte("owned only by this test"), 0o600); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	oldDial := managedDoltDialFn
	managedDoltDialFn = func(string, string, time.Duration) (net.Conn, error) {
		return nil, errors.New("test-owned fixture has no listener")
	}
	t.Cleanup(func() { managedDoltDialFn = oldDial })
	beforeA, beforeB := doltStateCityFiles(t, f.cityA), doltStateCityFiles(t, f.cityB)
	var stdout, stderr bytes.Buffer
	cmd := newDoltStateCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"wait-ready", "--city", f.cityB, "--port", "0", "--pid", strconv.Itoa(os.Getpid()), "--check-deleted", "--timeout-ms", "1"})
	if err := cmd.Execute(); err == nil {
		t.Error("no-listener fixture unexpectedly became ready")
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["deleted_inodes"] != "false" {
		t.Errorf("explicit city B inherited city A's deleted-file check: report=%v stderr=%s", got, stderr.String())
	}
	assertDoltStateCityFiles(t, f.cityA, beforeA)
	assertDoltStateCityFiles(t, f.cityB, beforeB)
}
