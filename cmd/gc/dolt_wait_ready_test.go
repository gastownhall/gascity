package main

import (
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// requireProcTCPTables skips a test that needs findPortHolderPID to resolve a
// listener through /proc, as the other port-holder tests do.
func requireProcTCPTables(t *testing.T) {
	t.Helper()
	if _, err4 := os.Stat("/proc/net/tcp"); err4 != nil {
		if _, err6 := os.Stat("/proc/net/tcp6"); err6 != nil {
			t.Skip("requires Linux /proc TCP tables")
		}
	}
}

// startLiveBystander returns a live pid that holds no socket, so a test can
// name it as "the pid we started" while the test process itself holds the port.
// The test process's parent fits: it is alive for the whole test and spawns
// nothing, which keeps the subprocess resource census flat.
func startLiveBystander(t *testing.T) int {
	t.Helper()
	pid := os.Getppid()
	if pid <= 1 || pid == os.Getpid() || !pidAlive(pid) {
		t.Skipf("no live parent pid to stand in for the Dolt process (ppid %d)", pid)
	}
	return pid
}

func listenerPort(l net.Listener) string {
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func TestWaitForManagedDoltReadyRefusesPortHeldByAnotherProcess(t *testing.T) {
	requireProcTCPTables(t)
	listener := listenOnRandomPort(t)
	defer func() { _ = listener.Close() }()
	port := listenerPort(listener)
	ourPID := startLiveBystander(t)

	const timeout = 20 * time.Second
	start := time.Now()
	report, err := waitForManagedDoltReady(t.TempDir(), "127.0.0.1", port, "root", ourPID, timeout, false)
	elapsed := time.Since(start)

	if report.Ready {
		t.Fatalf("waitForManagedDoltReady() = %+v, want not ready: port %s is held by pid %d, not %d", report, port, os.Getpid(), ourPID)
	}
	var held *managedDoltPortHeldByOtherError
	if !errors.As(err, &held) {
		t.Fatalf("waitForManagedDoltReady() error = %v, want a *managedDoltPortHeldByOtherError, not a generic timeout", err)
	}
	if held.HolderPID != os.Getpid() || held.PID != ourPID {
		t.Fatalf("error = %+v, want holder pid %d and started pid %d", held, os.Getpid(), ourPID)
	}
	for _, want := range []string{port, strconv.Itoa(os.Getpid()), strconv.Itoa(ourPID)} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not name %q", err, want)
		}
	}
	if elapsed >= timeout {
		t.Fatalf("waitForManagedDoltReady took %s, want an immediate refusal rather than polling to the %s timeout", elapsed, timeout)
	}
}

func TestConfirmManagedDoltStillReadyFailsWhenPortHolderChanged(t *testing.T) {
	requireProcTCPTables(t)
	listener := listenOnRandomPort(t)
	defer func() { _ = listener.Close() }()
	port := listenerPort(listener)
	ourPID := startLiveBystander(t)

	stable, err := confirmManagedDoltStillReady(t.TempDir(), "127.0.0.1", port, "root", ourPID, false, 0)
	if stable {
		t.Fatal("confirmManagedDoltStillReady() = true, want false when another pid holds the port")
	}
	var held *managedDoltPortHeldByOtherError
	if !errors.As(err, &held) || held.HolderPID != os.Getpid() {
		t.Fatalf("confirmManagedDoltStillReady() error = %v, want held-by-other naming pid %d", err, os.Getpid())
	}
}

func TestCheckManagedDoltPortOwner(t *testing.T) {
	requireProcTCPTables(t)
	listener := listenOnRandomPort(t)
	port := listenerPort(listener)
	defer func() { _ = listener.Close() }()
	bystander := startLiveBystander(t)

	t.Run("owner is the started pid", func(t *testing.T) {
		if err := checkManagedDoltPortOwner(port, os.Getpid()); err != nil {
			t.Fatalf("checkManagedDoltPortOwner() error = %v, want nil", err)
		}
	})
	t.Run("another live pid holds the port", func(t *testing.T) {
		err := checkManagedDoltPortOwner(port, bystander)
		var held *managedDoltPortHeldByOtherError
		if !errors.As(err, &held) || held.HolderPID != os.Getpid() || held.PID != bystander {
			t.Fatalf("checkManagedDoltPortOwner() error = %v, want held-by-other naming pid %d", err, os.Getpid())
		}
	})
	t.Run("nobody holds the port yet", func(t *testing.T) {
		free := listenOnRandomPort(t)
		freePort := listenerPort(free)
		_ = free.Close()
		err := checkManagedDoltPortOwner(freePort, os.Getpid())
		if err == nil {
			t.Fatal("checkManagedDoltPortOwner() error = nil, want not-yet-owned when no listener exists")
		}
		var held *managedDoltPortHeldByOtherError
		if errors.As(err, &held) {
			t.Fatalf("checkManagedDoltPortOwner() error = %v, want a retryable error, not held-by-other", err)
		}
	})
	t.Run("non-positive pid is never the owner", func(t *testing.T) {
		free := listenOnRandomPort(t)
		freePort := listenerPort(free)
		_ = free.Close()
		err := checkManagedDoltPortOwner(freePort, 0)
		if err == nil {
			t.Fatal("checkManagedDoltPortOwner(port, 0) error = nil, want an error: pid 0 must never own a port")
		}
		var held *managedDoltPortHeldByOtherError
		if errors.As(err, &held) {
			t.Fatalf("checkManagedDoltPortOwner(port, 0) error = %v, want an invalid-pid error, not held-by-other", err)
		}
	})
}
