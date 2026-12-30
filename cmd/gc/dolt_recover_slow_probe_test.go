//go:build !windows

package main

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	bdpack "github.com/gastownhall/gascity/examples/bd"
	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/beads"
)

// holdDoltTestPort binds a loopback port without listening on it, so no other
// process can take the port until the returned socket is handed to
// launchSilentDoltListener. Do not dial it before then: Linux refuses the
// connection, macOS drops it without an answer. A test that needs a refused
// connection uses holdRefusingDoltTestPort.
func holdDoltTestPort(t *testing.T) (int, *os.File) {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("socket: %v", err)
	}
	syscall.CloseOnExec(fd)
	socket := os.NewFile(uintptr(fd), "held-dolt-port")
	t.Cleanup(func() { _ = socket.Close() })
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	address, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatalf("getsockname: %v", err)
	}
	inet, ok := address.(*syscall.SockaddrInet4)
	if !ok {
		t.Fatalf("getsockname = %T, want *syscall.SockaddrInet4", address)
	}
	return inet.Port, socket
}

// listenOnHeldDoltTestPort makes a held port accept connections.
func listenOnHeldDoltTestPort(t *testing.T, socket *os.File) {
	t.Helper()
	if err := syscall.Listen(int(socket.Fd()), 16); err != nil {
		t.Fatalf("listen: %v", err)
	}
}

// holdRefusingDoltTestPort returns a loopback port that refuses connections on
// Linux and macOS and stays taken for the rest of the test: the port keeps one
// established connection and no listener. On Linux no other process can bind it
// meanwhile. macOS is only relied on to refuse a bind without SO_REUSEADDR.
// The listener is a raw socket because an accepted connection of a net.Listen
// listener inherits SO_REUSEADDR, which lets another such listener take the port.
func holdRefusingDoltTestPort(t *testing.T) int {
	t.Helper()
	port, socket := holdDoltTestPort(t)
	defer func() { _ = socket.Close() }()
	listenOnHeldDoltTestPort(t, socket)
	client, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 5*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	fd, _, err := syscall.Accept(int(socket.Fd()))
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	syscall.CloseOnExec(fd)
	t.Cleanup(func() { _ = syscall.Close(fd) })
	return port
}

func TestHoldRefusingDoltTestPortRefusesAndStaysTaken(t *testing.T) {
	port := holdRefusingDoltTestPort(t)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	for i := range 50 {
		conn, err := net.DialTimeout("tcp", address, 5*time.Second)
		if err == nil {
			_ = conn.Close()
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			t.Fatalf("dial %d of %s = %v, want connection refused", i+1, address, err)
		}
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("socket: %v", err)
	}
	syscall.CloseOnExec(fd)
	defer func() { _ = syscall.Close(fd) }()
	if runtime.GOOS == "linux" {
		// The stronger claim: a bind as net.Listen makes it is refused too.
		if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
			t.Fatalf("set SO_REUSEADDR: %v", err)
		}
	}
	err = syscall.Bind(fd, &syscall.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}})
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("bind of %s = %v, want address in use", address, err)
	}
}

type silentDoltListener struct {
	pid    int
	port   int
	exited chan struct{}
}

// launchSilentDoltListener starts a silent listener on socket whose argv names
// configPath, and hands it the only copy of the socket.
func launchSilentDoltListener(t *testing.T, configPath string, port int, socket *os.File, mode string) *silentDoltListener {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(configPath, []byte("silent dolt listener config\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", configPath, err)
	}
	listenOnHeldDoltTestPort(t, socket)
	cmd := launchFakeDoltSQLServer(t, configPath, fakeDoltSQLServerShape{
		env:   []string{fakeDoltSilentListenerEnv + "=" + mode},
		files: []*os.File{socket},
	})
	_ = socket.Close()
	listener := &silentDoltListener{pid: cmd.Process.Pid, port: port, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(listener.exited)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-listener.exited
	})
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 5*time.Second)
	if err != nil {
		t.Fatalf("silent dolt listener is not accepting: %v", err)
	}
	_ = conn.Close()
	return listener
}

func (l *silentDoltListener) requireRunning(t *testing.T) {
	t.Helper()
	select {
	case <-l.exited:
		t.Errorf("live listening server (pid %d, port %d) was terminated", l.pid, l.port)
	case <-time.After(200 * time.Millisecond):
	}
}

// startRecordedSilentDolt runs a silent listener owned by the city and records
// it as the city's running managed dolt server.
func startRecordedSilentDolt(t *testing.T, cityPath, mode string) *silentDoltListener {
	t.Helper()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port, socket := holdDoltTestPort(t)
	listener := launchSilentDoltListener(t, layout.ConfigFile, port, socket, mode)
	writeRecoveryRuntimeState(t, cityPath, listener.pid, port)
	return listener
}

func requireRecoveryStreakPID(t *testing.T, cityPath string, pid int) {
	t.Helper()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	state, diagnostic, err := readManagedDoltRecoveryState(managedDoltRecoveryStatePath(layout))
	if err != nil || diagnostic != "" {
		t.Fatalf("readManagedDoltRecoveryState: diagnostic=%q err=%v", diagnostic, err)
	}
	if state.Streak == nil || state.Streak.PID != pid {
		t.Errorf("recovery history streak = %+v, want one bound to pid %d", state.Streak, pid)
	}
}

type countedRecoveryOps struct {
	stops  int
	starts int
}

// recoveryOpsRefusingStart returns the production recovery ops with the real
// stop counted and start refused, so no replacement dolt is ever launched.
func recoveryOpsRefusingStart(counts *countedRecoveryOps) managedDoltRecoveryOps {
	ops := defaultManagedDoltRecoveryOps()
	stop := ops.stop
	ops.stop = func(cityPath, port string) (managedDoltStopReport, error) {
		counts.stops++
		return stop(cityPath, port)
	}
	ops.start = func(_, _, _, _, _ string, _ time.Duration) (managedDoltStartReport, error) {
		counts.starts++
		return managedDoltStartReport{}, errors.New("test refuses to launch a replacement dolt")
	}
	return ops
}

func TestRecoverManagedDoltDoesNotStopServerWhenPortHolderIsUnknown(t *testing.T) {
	// Runs recovery against a listening dolt stand-in.
	skipSlowCmdGCTest(t, "spawns real processes; run via make test-cmd-gc-process")
	tests := []struct {
		name string
		// hide makes the holder lookup inconclusive and returns how the
		// stand-in server must run for it.
		hide func(t *testing.T) string
	}{
		{name: "this platform's inspection", hide: unknowableHolderSilentMode},
		{name: "lsof times out on a host without kernel socket tables", hide: func(t *testing.T) string {
			previous := managedDoltKernelListenerPID
			managedDoltKernelListenerPID = func(int, ...int) (int, bool) { return 0, false }
			t.Cleanup(func() { managedDoltKernelListenerPID = previous })
			installStalledLsof(t)
			return silentDoltInspectable
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cityPath := setupRecoveryTestCity(t)
			server := startRecordedSilentDolt(t, cityPath, tt.hide(t))
			port := strconv.Itoa(server.port)
			if holder := findPortHolderPID(port, server.pid); holder != 0 {
				t.Fatalf("precondition: findPortHolderPID(%s) = %d, want 0 (holder unknown)", port, holder)
			}
			var counts countedRecoveryOps

			_, err := recoverManagedDoltProcessWithOps(cityPath, "127.0.0.1", port, "root", "warning", 2*time.Second, recoveryOpsRefusingStart(&counts))

			var deferred *managedDoltRecoveryDeferredError
			if !errors.As(err, &deferred) {
				t.Errorf("recover error = %v, want *managedDoltRecoveryDeferredError", err)
			}
			if counts.stops != 0 || counts.starts != 0 {
				t.Errorf("stop calls = %d, start calls = %d, want none", counts.stops, counts.starts)
			}
			server.requireRunning(t)
			if !t.Failed() {
				requireRecoveryStreakPID(t, cityPath, server.pid)
			}
		})
	}
}

func TestRecoverManagedDoltStillRecoversOwnedServerThatRefusesConnections(t *testing.T) {
	// Runs recovery against a dolt stand-in that is not listening.
	skipSlowCmdGCTest(t, "spawns real processes; run via make test-cmd-gc-process")
	cityPath := setupRecoveryTestCity(t)
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(layout.ConfigFile), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(layout.ConfigFile, []byte("config\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	server := launchFakeDoltSQLServer(t, layout.ConfigFile, fakeDoltSQLServerShape{})
	// The stand-in is this test's to end, whether or not recovery stops it.
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_ = server.Wait()
	})
	port := holdRefusingDoltTestPort(t)
	writeRecoveryRuntimeState(t, cityPath, server.Process.Pid, port)
	var counts countedRecoveryOps
	ops := recoveryOpsRefusingStart(&counts)
	stop := ops.stop
	ops.stop = func(cityPath, port string) (managedDoltStopReport, error) {
		report, err := stop(cityPath, port)
		// Recovery discards both, and they say what stop found.
		t.Logf("stop report = %+v, err = %v", report, err)
		return report, err
	}

	_, err = recoverManagedDoltProcessWithOps(cityPath, "127.0.0.1", strconv.Itoa(port), "root", "warning", 2*time.Second, ops)

	var deferred *managedDoltRecoveryDeferredError
	if errors.As(err, &deferred) {
		t.Fatalf("recover deferred for a server that refuses connections: %v", err)
	}
	if counts.stops != 1 || counts.starts != 1 {
		t.Errorf("stop calls = %d, start calls = %d, want 1 and 1", counts.stops, counts.starts)
	}
}

func TestRecoverManagedDoltKeepsReplacementWhoseFirstHealthCheckIsInconclusive(t *testing.T) {
	f := newUnresponsiveRecoveryFixture(t)
	replacement := managedDoltServerIdentity{PID: f.identity.PID + 1, StartTime: "999999", Port: f.identity.Port}
	ops := f.ops()
	ops.healthCheck = func(_, _, _ string) (managedDoltSQLHealthReport, error) {
		return managedDoltSQLHealthReport{}, errors.New("dolt health check: context deadline exceeded after 5s")
	}
	ops.liveListener = func(_ string, _ managedDoltRuntimeLayout, _ string) (managedDoltServerIdentity, bool) {
		if f.startCalls > 0 {
			return replacement, true
		}
		return f.identity, true
	}
	run := func() (managedDoltRecoverReport, error) {
		return recoverManagedDoltProcessWithOps(f.cityPath, "127.0.0.1", strconv.Itoa(f.identity.Port), "root", "warning", 2*time.Second, ops)
	}
	var deferred *managedDoltRecoveryDeferredError
	if _, err := run(); !errors.As(err, &deferred) {
		t.Fatalf("first recover error = %v, want *managedDoltRecoveryDeferredError", err)
	}
	f.now = f.now.Add(f.window + time.Second)

	report, err := run()

	if f.stopCalls != 1 || f.startCalls != 1 {
		t.Fatalf("stop calls = %d, start calls = %d, want 1 and 1", f.stopCalls, f.startCalls)
	}
	if f.cleanupCalls != 0 {
		t.Errorf("cleanup calls = %d, want the live replacement retained", f.cleanupCalls)
	}
	deferred = nil
	if !errors.As(err, &deferred) {
		t.Fatalf("recover error = %v, want *managedDoltRecoveryDeferredError", err)
	}
	if deferred.Identity != replacement || deferred.Elapsed != 0 {
		t.Errorf("deferral identity = %+v elapsed = %s, want %+v with a fresh window", deferred.Identity, deferred.Elapsed, replacement)
	}
	if report.Healthy {
		t.Error("report.Healthy = true for a server that was never measured query-ready")
	}
	if streak := f.history().Streak; streak == nil || streak.managedDoltServerIdentity != replacement || streak.Failures != 1 {
		t.Errorf("history streak = %+v, want one new failure for %+v", streak, replacement)
	}

	f.now = f.now.Add(30 * time.Second)
	if _, err := run(); !errors.As(err, &deferred) {
		t.Errorf("recover inside the replacement's window = %v, want a deferral", err)
	}
	if f.stopCalls != 1 || f.cleanupCalls != 0 {
		t.Errorf("stop calls = %d, cleanup calls = %d after the next check, want 1 and 0", f.stopCalls, f.cleanupCalls)
	}
}

func TestRecoverManagedDoltStillCleansUpReplacementThatIsNotRetainable(t *testing.T) {
	tests := []struct {
		name   string
		live   bool
		window time.Duration
	}{
		{name: "replacement is not listening", live: false, window: 180 * time.Second},
		{name: "window disabled", live: true, window: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUnresponsiveRecoveryFixture(t)
			f.window, f.live = tt.window, false
			ops := f.ops()
			healthErr := errors.New("dolt health check: context deadline exceeded after 5s")
			ops.healthCheck = func(_, _, _ string) (managedDoltSQLHealthReport, error) {
				f.live = tt.live
				return managedDoltSQLHealthReport{}, healthErr
			}

			_, err := recoverManagedDoltProcessWithOps(f.cityPath, "127.0.0.1", strconv.Itoa(f.identity.Port), "root", "warning", 2*time.Second, ops)

			if !errors.Is(err, healthErr) {
				t.Errorf("recover error = %v, want the health failure", err)
			}
			if f.cleanupCalls != 1 {
				t.Errorf("cleanup calls = %d, want 1", f.cleanupCalls)
			}
		})
	}
}

// TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess drives the real
// SQL probe, listener inspection and failed-start cleanup against a started
// process that listens but does not answer.
func TestRecoverManagedDoltFirstSlowHealthCheckOfStartedProcess(t *testing.T) {
	// Waits out SQL timeouts.
	skipSlowCmdGCTest(t, "spawns real processes; run via make test-cmd-gc-process")
	tests := []struct {
		name        string
		window      time.Duration
		wantRunning bool
	}{
		{name: "window enabled retains it", window: 180 * time.Second, wantRunning: true},
		{name: "window disabled terminates it", window: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cityPath := setupRecoveryTestCity(t)
			layout, err := resolveManagedDoltRuntimeLayout(cityPath)
			if err != nil {
				t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
			}
			port, socket := holdDoltTestPort(t)
			var server *silentDoltListener
			ops := defaultManagedDoltRecoveryOps()
			ops.unresponsiveWindow = func(string) (time.Duration, []string) { return tt.window, nil }
			ops.stop = func(_, _ string) (managedDoltStopReport, error) { return managedDoltStopReport{}, nil }
			ops.preflightCleanup = func(string) error { return nil }
			ops.start = func(_, _, _, _, _ string, _ time.Duration) (managedDoltStartReport, error) {
				server = launchSilentDoltListener(t, layout.ConfigFile, port, socket, silentDoltInspectable)
				writeRecoveryRuntimeState(t, cityPath, server.pid, port)
				ticks, identity := snapshotManagedDoltStartIdentity(server.pid)
				return managedDoltStartReport{Ready: true, PID: server.pid, Port: port, StartTimeTicks: ticks, StartIdentity: identity}, nil
			}

			report, err := recoverManagedDoltProcessWithOps(cityPath, "127.0.0.1", strconv.Itoa(port), "root", "warning", 2*time.Second, ops)

			if server == nil {
				t.Fatalf("recovery never started a server: %v", err)
			}
			if err == nil || report.Healthy {
				t.Errorf("recover = healthy %t, err %v; want an unhealthy report with an error", report.Healthy, err)
			}
			if !tt.wantRunning {
				select {
				case <-server.exited:
				case <-time.After(10 * time.Second):
					t.Error("server is still running after cleanup with the window disabled")
				}
				return
			}
			var deferred *managedDoltRecoveryDeferredError
			if !errors.As(err, &deferred) {
				t.Errorf("recover error = %v, want *managedDoltRecoveryDeferredError", err)
			}
			server.requireRunning(t)
			if !t.Failed() {
				requireRecoveryStreakPID(t, cityPath, server.pid)
			}
		})
	}
}

// newScriptedBdCity returns a bd-backed city with the production gc-beads-bd
// script and the built gc binary.
func newScriptedBdCity(t *testing.T) string {
	t.Helper()
	cityPath := t.TempDir()
	writeMinimalCityToml(t, cityPath)
	// gc-beads-bd sources the two guards from its own directory.
	scripts := map[string]string{}
	for _, name := range []string{"gc-beads-bd.sh", "dolt-enospc.sh", "dolt-fsync-stall.sh"} {
		content, err := bdpack.PackFS.ReadFile("assets/scripts/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		scripts[name] = string(content)
	}
	scriptDir := filepath.Dir(gcBeadsBdScriptPath(cityPath))
	for path, content := range map[string]string{
		filepath.Join(cityPath, ".beads", "config.yaml"):   "issue_prefix: gc\ngc.endpoint_origin: managed_city\ngc.endpoint_status: verified\n",
		filepath.Join(cityPath, ".beads", "metadata.json"): `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"gc"}` + "\n",
		gcBeadsBdScriptPath(cityPath):                      scripts["gc-beads-bd.sh"],
		filepath.Join(scriptDir, "dolt-enospc.sh"):         scripts["dolt-enospc.sh"],
		filepath.Join(scriptDir, "dolt-fsync-stall.sh"):    scripts["dolt-fsync-stall.sh"],
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	t.Setenv("GC_BEADS", "bd")
	// Not empty: a gc re-executed from this binary defaults an empty GC_DOLT
	// to "skip", which makes its health check a no-op.
	t.Setenv("GC_DOLT", "run")
	t.Setenv("GC_DOLT_PASSWORD", "test")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	// The built gc, never this test binary under another name: starting dolt
	// re-executes gc's own executable, which would rerun these tests.
	t.Setenv("GC_BIN", currentGCBinaryForTests(t))
	return cityPath
}

// newSilentDoltBdCity returns a scripted bd city whose recorded managed dolt
// server listens but does not answer.
func newSilentDoltBdCity(t *testing.T) (string, *silentDoltListener) {
	t.Helper()
	cityPath := newScriptedBdCity(t)
	return cityPath, startRecordedSilentDolt(t, cityPath, silentDoltInspectable)
}

// TestBeadsHealthProcessesKeepFrozenManagedDolt freezes a real private managed
// dolt server and runs separate `gc beads health` processes against it.
func TestBeadsHealthProcessesKeepFrozenManagedDolt(t *testing.T) {
	// Waits out SQL timeouts.
	skipSlowCmdGCTest(t, "spawns real processes; run via make test-cmd-gc-process")
	home := t.TempDir()
	if err := writeTestDoltIdentity(home); err != nil {
		t.Fatalf("write dolt identity: %v", err)
	}
	t.Setenv("HOME", home)
	// The pinned release bd, ahead of the testscript stand-in on PATH: the
	// health check pings the store after recovery.
	bd := bazeltest.DataPath(t, "GC_TEST_PINNED_BD_BIN")
	if bd == "" {
		t.Skip("needs the pinned release bd (GC_TEST_PINNED_BD_BIN, set by the integration build)")
	}
	binDir := t.TempDir()
	if err := os.Symlink(bd, filepath.Join(binDir, "bd")); err != nil {
		t.Fatalf("link pinned bd: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cityPath := newScriptedBdCity(t)
	// The private server's root user has no password.
	t.Setenv("GC_DOLT_PASSWORD", "")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	t.Cleanup(func() {
		if err := shutdownBeadsProvider(cityPath); err != nil {
			t.Logf("shutdownBeadsProvider: %v", err)
		}
	})
	// Initialized the way a city is, by the provider's own start and init.
	if err := os.Remove(filepath.Join(cityPath, ".beads", "metadata.json")); err != nil {
		t.Fatalf("remove stub metadata: %v", err)
	}
	if err := ensureBeadsProvider(cityPath); err != nil {
		t.Fatalf("ensureBeadsProvider: %v", err)
	}
	if err := initAndHookDir(cityPath, cityPath, "gc"); err != nil {
		t.Fatalf("initAndHookDir: %v", err)
	}
	state, err := readDoltRuntimeStateFile(providerManagedDoltStatePath(cityPath))
	if err != nil {
		t.Fatalf("read runtime state: %v", err)
	}
	port := strconv.Itoa(state.Port)
	server, live := managedDoltOwnedListenerIdentity(cityPath, layout, port)
	if !live || server.PID != state.PID {
		t.Fatalf("started server identity = %+v live %t, want pid %d", server, live, state.PID)
	}
	health := func() (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Getenv("GC_BIN"), "--city", cityPath, "beads", "health")
		cmd.Dir = cityPath
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := health(); err != nil {
		t.Fatalf("health of the running server: %v\n%s", err, out)
	}

	// Only the server this test started, identified by its private config.
	args, err := processArgs(server.PID)
	if err != nil || !containsProcessConfig(args, layout.ConfigFile) {
		t.Fatalf("pid %d args = %q, %v; refusing to stop a process this test does not own", server.PID, args, err)
	}
	if err := syscall.Kill(server.PID, syscall.SIGSTOP); err != nil {
		t.Fatalf("freeze test dolt: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Kill(server.PID, syscall.SIGCONT) })

	requireDeferred := func(label string, failures int) {
		t.Helper()
		current, live := managedDoltOwnedListenerIdentity(cityPath, layout, port)
		if !live || current != server {
			t.Fatalf("%s: server identity = %+v live %t, want %+v", label, current, live, server)
		}
		history, diagnostic, err := readManagedDoltRecoveryState(managedDoltRecoveryStatePath(layout))
		if err != nil || diagnostic != "" || history.Streak == nil {
			t.Fatalf("%s: history = %+v diagnostic %q err %v, want a streak", label, history, diagnostic, err)
		}
		if history.Streak.managedDoltServerIdentity != server || history.Streak.Failures != failures {
			t.Errorf("%s: streak = %+v, want %d failures of %+v", label, history.Streak, failures, server)
		}
		log, err := os.ReadFile(layout.LogFile)
		if err != nil {
			t.Fatalf("%s: read dolt log: %v", label, err)
		}
		if strings.Contains(string(log), "gc dolt recovery: action="+managedDoltJournalStop+" ") {
			t.Fatalf("%s: a stop was journaled:\n%s", label, log)
		}
		if got := strings.Count(string(log), "gc dolt recovery: action="+managedDoltJournalDefer+" "); got != failures {
			t.Errorf("%s: journaled deferrals = %d, want %d", label, got, failures)
		}
		for _, field := range []string{"reason=", "elapsed=", "window=3m0s", `caller="provider-health"`} {
			if !strings.Contains(string(log), field) {
				t.Errorf("%s: journal lacks %s:\n%s", label, field, log)
			}
		}
	}

	out, err := health()
	if err == nil || !strings.Contains(out, "deferring restart") {
		t.Errorf("first health = %v, want a failure reporting the deferral\n%s", err, out)
	}
	requireDeferred("first health process", 1)

	out, err = health()
	if err == nil {
		t.Errorf("second health succeeded against a frozen server\n%s", out)
	}
	requireDeferred("second health process inside the cooldown", 1)

	history, _, err := readManagedDoltRecoveryState(managedDoltRecoveryStatePath(layout))
	if err != nil || history.LastProviderAttemptAt == nil {
		t.Fatalf("history = %+v, %v; want a recorded provider attempt", history, err)
	}
	expired := history.LastProviderAttemptAt.Add(-time.Minute)
	history.LastProviderAttemptAt = &expired
	if err := writeManagedDoltRecoveryState(managedDoltRecoveryStatePath(layout), history); err != nil {
		t.Fatalf("expire provider cooldown: %v", err)
	}
	out, err = health()
	if err == nil || !strings.Contains(out, "deferring restart") {
		t.Errorf("third health = %v, want a failure reporting the deferral\n%s", err, out)
	}
	requireDeferred("third health process after the cooldown", 2)
}

// TestBdRetryAfterDeferredManagedDoltRecovery runs the production recover
// script, so a deferral crosses the same process boundary it does in a city.
func TestBdRetryAfterDeferredManagedDoltRecovery(t *testing.T) {
	// The recover operation runs against a listening dolt stand-in.
	skipSlowCmdGCTest(t, "spawns real processes; run via make test-cmd-gc-process")
	tests := []struct {
		name          string
		retryErr      string
		historyBroken bool
		wantAttempts  int
		wantErr       string
	}{
		{name: "retry succeeds", wantAttempts: 2},
		{name: "retry failure stays visible", retryErr: "retry: dial tcp: i/o timeout", wantAttempts: 2, wantErr: "retry: dial tcp"},
		{name: "recovery failure is not retried", historyBroken: true, wantAttempts: 1, wantErr: "first: dial tcp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cityPath, server := newSilentDoltBdCity(t)
			if tt.historyBroken {
				layout, err := resolveManagedDoltRuntimeLayout(cityPath)
				if err != nil {
					t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
				}
				if err := os.MkdirAll(managedDoltRecoveryStatePath(layout), 0o755); err != nil {
					t.Fatalf("block recovery history: %v", err)
				}
			}
			attempts := 0
			originalRunner, originalSleep := beadsExecCommandRunnerWithEnv, bdCommandRetrySleep
			t.Cleanup(func() { beadsExecCommandRunnerWithEnv, bdCommandRetrySleep = originalRunner, originalSleep })
			bdCommandRetrySleep = func(time.Duration) {}
			beadsExecCommandRunnerWithEnv = func(map[string]string) beads.CommandRunner {
				return func(string, string, ...string) ([]byte, error) {
					attempts++
					if attempts == 1 {
						return nil, errors.New("first: dial tcp: i/o timeout")
					}
					if tt.retryErr != "" {
						return nil, errors.New(tt.retryErr)
					}
					return []byte("ok"), nil
				}
			}
			runner := bdCommandRunnerWithManagedRetryErr(cityPath, func(string) (map[string]string, error) {
				return map[string]string{"GC_DOLT_HOST": "127.0.0.1", "GC_DOLT_PORT": strconv.Itoa(server.port)}, nil
			})

			out, err := runner(cityPath, "bd", "list")

			if attempts != tt.wantAttempts {
				t.Errorf("bd attempts = %d, want %d", attempts, tt.wantAttempts)
			}
			switch {
			case tt.wantErr == "" && (err != nil || string(out) != "ok"):
				t.Errorf("runner = %q, %v; want the retry's output", out, err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("runner error = %v, want %q", err, tt.wantErr)
			}
			server.requireRunning(t)
			if !tt.historyBroken {
				requireRecoveryStreakPID(t, cityPath, server.pid)
			}
		})
	}
}
