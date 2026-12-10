//go:build unix

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// stallMinGCVersionRead makes the city's gc version floor (.gc/min-gc-version)
// a named pipe that a writer holds open, so every read of it waits until
// release. The one-shot storage-routes resolution reads the floor first
// (storageBootGateWith), so this stalls that resolution inside the sync.Once
// its close waits on, as a class binding that does not answer would. release
// removes the pipe, so a later read finds no floor, then closes the writer, so
// a read already waiting sees end of file. It also runs at cleanup.
func stallMinGCVersionRead(t *testing.T, cityDir string) (release func()) {
	t.Helper()
	floor := minGCVersionPath(cityDir)
	if err := os.MkdirAll(filepath.Dir(floor), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(floor), err)
	}
	if err := syscall.Mkfifo(floor, 0o600); err != nil {
		t.Fatalf("mkfifo %s: %v", floor, err)
	}
	// Opened read-write, the pipe has a writer from here on: a reader's open
	// returns at once, and its read waits for data that never comes.
	writer, err := os.OpenFile(floor, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open %s: %v", floor, err)
	}
	release = sync.OnceFunc(func() {
		if err := os.Remove(floor); err != nil {
			t.Errorf("remove %s: %v", floor, err)
		}
		if err := writer.Close(); err != nil {
			t.Errorf("close %s: %v", floor, err)
		}
	})
	t.Cleanup(release)
	return release
}

// TestConvoyStatusRunReturnsWhileTheAbandonedLegHoldsTheStorageRoutes pins
// #5715 on the path a by-id local read takes first: locating the convoy enters
// the one-shot storage-routes resolution, and when that resolution stalls the
// deadline abandons the leg inside it. run() must then return, failed and
// with the --json failure document, instead of waiting in its deferred close
// of the routes for the resolution the abandoned leg still holds.
func TestConvoyStatusRunReturnsWhileTheAbandonedLegHoldsTheStorageRoutes(t *testing.T) {
	cityDir := convoyStatusRunCity(t)
	// Warm the city before arming the deadline, so the first-run self-heal
	// and the config load cannot eat the 50ms budget. run() closes the routes
	// this resolves, so the bounded run resolves them again.
	run([]string{"convoy", "status", "tc-1", "--json"}, io.Discard, io.Discard)
	release := stallMinGCVersionRead(t, cityDir)
	abandoned := stubLocalReadDeadline(t)
	t.Cleanup(func() {
		release()
		select {
		case <-abandoned:
		case <-time.After(convoyStatusReturnSlack):
			t.Error("the abandoned leg did not finish after the storage-routes read was released")
		}
	})

	got := runConvoyStatusBounded(t, func(stdout, stderr io.Writer) int {
		return run([]string{"convoy", "status", "tc-1", "--json"}, stdout, stderr)
	})

	if got.code == 0 {
		t.Fatalf("exit = 0, want non-zero; stdout=%q stderr=%q", got.stdout, got.stderr)
	}
	if want := "timed out after " + convoyStatusTestDeadline.String() + " while locating tc-1"; !strings.Contains(got.stderr, want) {
		t.Fatalf("the deadline did not fire inside the storage-routes resolution; stderr missing %q:\n%s", want, got.stderr)
	}
	requireConvoyStatusFailureDocument(t, got)
}
