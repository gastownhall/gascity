package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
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
		if err := checkManagedDoltPortOwner(t.TempDir(), port, os.Getpid()); err != nil {
			t.Fatalf("checkManagedDoltPortOwner() error = %v, want nil", err)
		}
	})
	t.Run("another live pid holds the port", func(t *testing.T) {
		err := checkManagedDoltPortOwner(t.TempDir(), port, bystander)
		var held *managedDoltPortHeldByOtherError
		if !errors.As(err, &held) || held.HolderPID != os.Getpid() || held.PID != bystander {
			t.Fatalf("checkManagedDoltPortOwner() error = %v, want held-by-other naming pid %d", err, os.Getpid())
		}
	})
	t.Run("nobody holds the port yet", func(t *testing.T) {
		free := listenOnRandomPort(t)
		freePort := listenerPort(free)
		_ = free.Close()
		err := checkManagedDoltPortOwner(t.TempDir(), freePort, os.Getpid())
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
		err := checkManagedDoltPortOwner(t.TempDir(), freePort, 0)
		if err == nil {
			t.Fatal("checkManagedDoltPortOwner(port, 0) error = nil, want an error: pid 0 must never own a port")
		}
		var held *managedDoltPortHeldByOtherError
		if errors.As(err, &held) {
			t.Fatalf("checkManagedDoltPortOwner(port, 0) error = %v, want an invalid-pid error, not held-by-other", err)
		}
	})
}

var (
	errStubLookup    = errors.New("lsof: context deadline exceeded")
	errStubInspect   = errors.New("cannot read process arguments")
	errStubNoProcess = errors.New("process identity unsupported")
)

// portOwnerStub fixes what the port-owner lookup, the platform gate and the
// process check answer, so the owner rule runs the same on every OS.
type portOwnerStub struct {
	holder      int
	unknown     error
	unsupported error
	owned       bool
	deleted     bool
	inspectErr  error
}

func (s portOwnerStub) install(t *testing.T) {
	t.Helper()
	lookup, supported, inspect := managedDoltPortOwnerLookupFn, managedDoltNativeIdentitySupportedFn, managedDoltOwnershipInspectFn
	t.Cleanup(func() {
		managedDoltPortOwnerLookupFn, managedDoltNativeIdentitySupportedFn, managedDoltOwnershipInspectFn = lookup, supported, inspect
	})
	managedDoltPortOwnerLookupFn = func(string, int) (int, error) { return s.holder, s.unknown }
	managedDoltNativeIdentitySupportedFn = func() error { return s.unsupported }
	managedDoltOwnershipInspectFn = func(int, managedDoltRuntimeLayout) (bool, bool, error) {
		return s.owned, s.deleted, s.inspectErr
	}
}

func TestCheckManagedDoltPortOwnerAnswers(t *testing.T) {
	const (
		ready   = "ready"
		wait    = "keep waiting"
		refused = "refused"
	)
	me := os.Getpid()
	for name, tc := range map[string]struct {
		stub portOwnerStub
		want string
	}{
		"named our pid":                           {portOwnerStub{holder: me}, ready},
		"named another pid":                       {portOwnerStub{holder: me + 1, owned: true}, refused},
		"named another pid, identity unsupported": {portOwnerStub{holder: me + 1, unsupported: errStubNoProcess}, refused},
		"nobody, our pid is our own dolt":         {portOwnerStub{owned: true}, wait},
		"nobody, identity unsupported":            {portOwnerStub{unsupported: errStubNoProcess}, ready},
		"unknown, identity unsupported":           {portOwnerStub{unknown: errStubLookup, unsupported: errStubNoProcess}, ready},
		"unknown, our pid is our own dolt":        {portOwnerStub{unknown: errStubLookup, owned: true}, ready},
		"unknown, our pid is a foreign process":   {portOwnerStub{unknown: errStubLookup}, refused},
		"unknown, our pid holds deleted data":     {portOwnerStub{unknown: errStubLookup, owned: true, deleted: true}, refused},
		"unknown, our pid cannot be identified":   {portOwnerStub{unknown: errStubLookup, inspectErr: errStubInspect}, wait},
	} {
		t.Run(name, func(t *testing.T) {
			tc.stub.install(t)
			err := checkManagedDoltPortOwner(t.TempDir(), "3307", me)
			var held *managedDoltPortHeldByOtherError
			got := wait
			switch {
			case err == nil:
				got = ready
			case errors.As(err, &held):
				got = refused
			}
			if got != tc.want {
				t.Fatalf("checkManagedDoltPortOwner() = %s (%v), want %s", got, err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "pid 0") {
				t.Fatalf("error %q names pid 0 as a process", err)
			}
		})
	}
}

func TestWaitForManagedDoltReadyTimeoutNamesOwnerCheckReason(t *testing.T) {
	listener := listenOnRandomPort(t)
	defer func() { _ = listener.Close() }()
	portOwnerStub{unknown: errStubLookup, inspectErr: errStubInspect}.install(t)

	_, err := waitForManagedDoltReady(t.TempDir(), "127.0.0.1", listenerPort(listener), "root", os.Getpid(), 10*time.Millisecond, false)
	if !errors.Is(err, errStubLookup) || !errors.Is(err, errStubInspect) {
		t.Fatalf("waitForManagedDoltReady() error = %v, want both reasons the owner could not be confirmed", err)
	}
	for _, want := range []string{"timed out", "could not be identified"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not say %q", err, want)
		}
	}
}

func TestWaitForManagedDoltReadyRefusesUnownedProcessAtOnce(t *testing.T) {
	listener := listenOnRandomPort(t)
	defer func() { _ = listener.Close() }()
	portOwnerStub{unknown: errStubLookup}.install(t)

	const timeout = 20 * time.Second
	start := time.Now()
	_, err := waitForManagedDoltReady(t.TempDir(), "127.0.0.1", listenerPort(listener), "root", os.Getpid(), timeout, false)
	var held *managedDoltPortHeldByOtherError
	if !errors.As(err, &held) {
		t.Fatalf("waitForManagedDoltReady() error = %v, want a *managedDoltPortHeldByOtherError", err)
	}
	if elapsed := time.Since(start); elapsed >= timeout {
		t.Fatalf("waitForManagedDoltReady took %s, want an immediate refusal", elapsed)
	}
}

type lsofStubExit int

func (e lsofStubExit) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func (e lsofStubExit) ExitCode() int { return int(e) }

func TestLsofRunError(t *testing.T) {
	for name, tc := range map[string]struct {
		err        error
		incomplete bool
	}{
		"ran and exited zero":         {nil, false},
		"ran and found nothing (1)":   {lsofStubExit(1), false},
		"killed by a signal":          {lsofStubExit(-1), true},
		"deadline":                    {fmt.Errorf("lsof: %w", context.DeadlineExceeded), true},
		"not on PATH":                 {&exec.Error{Name: "lsof", Err: exec.ErrNotFound}, true},
		"failed to start":             {&fs.PathError{Op: "fork/exec", Path: "lsof", Err: fs.ErrPermission}, true},
		"output pipes left held open": {exec.ErrWaitDelay, true},
	} {
		t.Run(name, func(t *testing.T) {
			if got := lsofRunError(tc.err); (got != nil) != tc.incomplete {
				t.Fatalf("lsofRunError(%v) = %v, want incomplete=%v", tc.err, got, tc.incomplete)
			}
		})
	}
}

func TestFindPortHolderPIDFromLsofWithoutLsofIsUnknown(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	pid, err := findPortHolderPIDFromLsof("3307")
	if pid != 0 || !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("findPortHolderPIDFromLsof() = %d, %v, want 0 and exec.ErrNotFound", pid, err)
	}
}

func TestProcPortOwnerUnknown(t *testing.T) {
	const pid = 4242
	listening := map[string]struct{}{"17": {}}
	for name, tc := range map[string]struct {
		inodes   map[string]struct{}
		holdsErr error
		unknown  bool
	}{
		"nothing is listening":              {holdsErr: fs.ErrPermission},
		"our descriptors were read":         {inodes: listening},
		"our descriptors could not be read": {inodes: listening, holdsErr: fs.ErrPermission, unknown: true},
	} {
		t.Run(name, func(t *testing.T) {
			err := procPortOwnerUnknown(pid, tc.inodes, func(int, map[string]struct{}) (bool, error) {
				return false, tc.holdsErr
			})
			if tc.unknown != errors.Is(err, fs.ErrPermission) || (!tc.unknown && err != nil) {
				t.Fatalf("procPortOwnerUnknown() = %v, want unknown=%v", err, tc.unknown)
			}
		})
	}
}

func TestFindPortHolderPIDFromLsofRuns(t *testing.T) {
	deadline := fmt.Errorf("lsof: %w", context.DeadlineExceeded)
	me := os.Getpid()
	type run struct {
		out string
		err error
	}
	for name, tc := range map[string]struct {
		runs    []run
		holder  int
		unknown bool
	}{
		"first run names the holder":     {runs: []run{{out: fmt.Sprintf("%d\n", me)}}, holder: me},
		"both runs complete, nobody":     {runs: []run{{err: lsofStubExit(1)}, {err: lsofStubExit(1)}}},
		"first run cut off, then nobody": {runs: []run{{err: deadline}, {err: lsofStubExit(1)}}, unknown: true},
		"second run cut off":             {runs: []run{{err: lsofStubExit(1)}, {err: deadline}}, unknown: true},
		"first cut off, second names it": {runs: []run{{err: deadline}, {out: fmt.Sprintf("dolt %d u 3u IPv4 0 0t0 TCP *:3307 (LISTEN)\n", me)}}, holder: me},
	} {
		t.Run(name, func(t *testing.T) {
			prev := portOwnerLsofFn
			t.Cleanup(func() { portOwnerLsofFn = prev })
			calls := 0
			portOwnerLsofFn = func(...string) ([]byte, error) {
				r := tc.runs[calls]
				calls++
				return []byte(r.out), r.err
			}
			pid, err := findPortHolderPIDFromLsof("3307")
			if pid != tc.holder || (err != nil) != tc.unknown {
				t.Fatalf("findPortHolderPIDFromLsof() = %d, %v, want pid %d unknown=%v", pid, err, tc.holder, tc.unknown)
			}
		})
	}
}
