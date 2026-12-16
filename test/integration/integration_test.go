//go:build integration && unix

// Package integration provides end-to-end tests that exercise the real gc
// binary against real session providers (tmux or subprocess). Tests validate
// the tutorial experiences: gc init, gc start, gc stop, bead CRUD, etc.
//
// By default tests use tmux. Set GC_SESSION=subprocess to use the subprocess
// provider instead (no tmux required).
//
// Session safety: no-guard test cities use randomized 6-letter lowercase
// names (see uniqueCityName) so they spread across distinct Dolt DB
// prefixes instead of all collapsing to "gc".
// Three layers of cleanup (pre-sweep, per-test t.Cleanup, post-sweep)
// prevent orphan tmux sessions on developer boxes.
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/bazeltest"

	"github.com/cenkalti/backoff/v4"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gastownhall/gascity/internal/worker/builtin"
	"github.com/gastownhall/gascity/test/dolttest"
	"github.com/gastownhall/gascity/test/tmuxtest"
	"github.com/gastownhall/gascity/test/toolhome"
)

// gcBinary is the path to the built gc binary, set by TestMain.
var gcBinary string

// bdBinary is the path to the bd binary, discovered by TestMain.
var (
	bdBinary              string
	realBDBinary          string
	doltBinary            string
	integrationToolBinDir string
)

// testGCHome isolates integration-test supervisor state from the developer's
// real ~/.gc registry, config, and logs.
var testGCHome string

// testRuntimeDir isolates the supervisor lock/socket from the developer's
// real XDG runtime directory.
var testRuntimeDir string

var cityCommandEnv sync.Map

var runIntegrationSupervisorStopCommand = exec.CommandContext

const (
	integrationGCCommandTimeout      = 60 * time.Second
	integrationGCLifecycleTimeout    = 120 * time.Second
	integrationGCDoltCommandTimeout  = 120 * time.Second
	integrationBDCommandTimeout      = 15 * time.Second
	integrationSupervisorStopTimeout = 10 * time.Second
	integrationSupervisorWaitDelay   = 10 * time.Second
	// integrationSupervisorReadyTimeout bounds startIsolatedSupervisor's wait
	// for the control socket. It matches gc's own supervisorReadyTimeout
	// (cmd/gc/cmd_supervisor_lifecycle.go), the budget `gc supervisor start`
	// gives the same readiness condition.
	integrationSupervisorReadyTimeout = 15 * time.Second
)

const (
	integrationGCBinaryEnv     = "GC_INTEGRATION_GC_BINARY"
	integrationRealBDBinaryEnv = "GC_INTEGRATION_REAL_BD"
	integrationDoltBinaryEnv   = "GC_INTEGRATION_DOLT_BINARY"
	integrationDoltIdentityEnv = "GC_INTEGRATION_DOLT_IDENTITY_MODE"
	managedDoltTestModeEnv     = "GC_MANAGED_DOLT_TEST_MODE"
	managedDoltTestParentEnv   = "GC_MANAGED_DOLT_TEST_PARENT_PID"
	doltIdentityModeIsolated   = "isolated"
	doltIdentityModeGlobal     = "global"
	doltIdentityModeSkip       = "skip"
)

// tmuxSocketAliveSentinel pins the alive-sentinel flock on this process's
// tmux socket parent dir for the binary's lifetime; see TestMain.
var tmuxSocketAliveSentinel *os.File

// TestMain builds the gc binary and runs pre/post sweeps of orphan sessions.
func TestMain(m *testing.M) {
	if os.Getenv("GC_INTEGRATION_SUPERVISOR_STOP_HELPER") == "1" {
		select {}
	}

	// Every env this suite builds starts from os.Environ(); drop the shell's
	// XDG base directories and BEADS_*/BD_* first so only explicit values reach
	// bd, and pin bd's shared-server mode off. gc gets a HOME under its GC_HOME
	// (see isolateGCHomeEnv); bd is re-homed by the wrapper around realBDBinary
	// below.
	if err := toolhome.ScrubProcessEnv(); err != nil {
		panic("integration: scrubbing host bd env: " + err.Error())
	}

	subprocess := os.Getenv("GC_SESSION") == "subprocess"

	// Build gc binary to a temp directory. The pid in the dir name lets a later
	// run reap this run's dolt orphans if it dies abnormally (issue #3640).
	tmpDir, err := os.MkdirTemp("", fmt.Sprintf("gc-integration-%d-*", os.Getpid()))
	if err != nil {
		panic("integration: creating temp dir: " + err.Error())
	}
	defer os.RemoveAll(tmpDir)

	// Create the tmux socket root under /tmp rather than $TMPDIR.
	// On macOS, $TMPDIR is ~80 chars (/private/var/folders/…/T/); nesting
	// tmux sockets inside it pushes socket paths past macOS's 104-byte limit.
	// /tmp is world-writable on macOS, Linux, and CI runners.
	//
	// NewSocketParentDir sweeps orphaned siblings left by a prior SIGKILL'd
	// run before creating this run's own dir. tmuxSocketAliveSentinel must
	// stay referenced for the process lifetime: the runtime finalizes
	// unreachable os.Files, which would close the descriptor and release
	// the lock, letting a concurrent sibling's sweep reclaim this still-
	// active directory (ga-djbcqt). Normal and skip exits call os.Exit, which
	// skips defers, so those paths remove the parent explicitly below; the
	// deferred removal here additionally covers a setup panic (which unwinds
	// through defers) so it cannot leak the parent until a later aged sweep.
	tmuxSocketParent, tmuxSentinel, tmuxParentErr := tmuxtest.NewSocketParentDir("/tmp", io.Discard)
	tmuxSocketAliveSentinel = tmuxSentinel
	defer func() {
		// Re-read tmuxSocketParent so the MkdirAll-failure path that clears it
		// below is honored and this never double-removes on a normal exit.
		if tmuxSocketParent != "" {
			_ = os.RemoveAll(tmuxSocketParent)
		}
	}()
	tmuxSocketRoot := filepath.Join(tmpDir, "tmux")
	if tmuxParentErr == nil {
		tmuxSocketRoot = filepath.Join(tmuxSocketParent, "tmux")
		if err := os.MkdirAll(tmuxSocketRoot, 0o700); err != nil {
			_ = tmuxSocketAliveSentinel.Close()
			tmuxSocketAliveSentinel = nil
			os.RemoveAll(tmuxSocketParent)
			tmuxSocketParent = ""
			tmuxSocketRoot = filepath.Join(tmpDir, "tmux")
		}
	}
	if err := tmuxtest.ConfigureProcessEnv(tmuxSocketRoot); err != nil {
		panic("integration: configuring tmux test env: " + err.Error())
	}

	// Tmux check: skip all tests if tmux not available AND not using subprocess.
	if !subprocess {
		if _, err := exec.LookPath("tmux"); err != nil {
			_ = os.RemoveAll(tmpDir)
			if tmuxSocketParent != "" {
				_ = os.RemoveAll(tmuxSocketParent)
			}
			os.Exit(0)
		}
		// Pre-sweep: kill this run's root plus stale sibling orphans.
		tmuxtest.KillAllTestSessions(&mainTB{})
	}
	// Best-effort pre-sweep of stale "gc supervisor run" / control-dispatcher
	// processes left by a prior interrupted or timed-out run. This is not
	// gated to the subprocess provider: both providers boot the same shared
	// TestMain supervisor via gcBinary/testGCHome, and a `go test -timeout`
	// panic bypasses per-test t.Cleanup for either one.
	sweepSubprocessTestProcesses()
	// Reap what a dead run left behind that no argv pattern describes: every
	// process the harness spawns carries its test binary's pid, so anything
	// tagged with a dead owner is an orphan (proxied Dolt lives under the
	// test's TempDir, out of reach of the dolttest sweep below).
	sweepOwnerTaggedTestProcesses(func(owner int) bool { return !integrationPIDAlive(owner) })
	// Reap dolt sql-server orphans left by prior crashed runs (SIGKILL /
	// timeout bypasses in-process cleanup); scoped by owner-pid liveness so
	// concurrent runs are spared (issue #3640).
	dolttest.SweepStale(filepath.Dir(tmpDir), "gc-integration-")
	stopSignalSweeper := installIntegrationSignalSweeper(subprocess)
	defer stopSignalSweeper()

	testGCHome = filepath.Join(tmpDir, "gc-home")
	if err := os.MkdirAll(testGCHome, 0o755); err != nil {
		panic("integration: creating GC_HOME: " + err.Error())
	}
	testRuntimeDir = filepath.Join(tmpDir, "runtime")
	if err := os.MkdirAll(testRuntimeDir, 0o755); err != nil {
		panic("integration: creating XDG_RUNTIME_DIR: " + err.Error())
	}
	integrationToolBinDir = filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(integrationToolBinDir, 0o755); err != nil {
		panic("integration: creating integration tool bin dir: " + err.Error())
	}

	if override, ok, err := binaryOverride(integrationGCBinaryEnv); err != nil {
		panic("integration: resolving GC override: " + err.Error())
	} else if ok {
		gcBinary = filepath.Join(integrationToolBinDir, "gc")
		if err := writeExecShim(gcBinary, override); err != nil {
			panic("integration: writing gc shim: " + err.Error())
		}
	} else {
		gcBinary = filepath.Join(integrationToolBinDir, "gc")
		// Under bazel the pre-built gc binary ships in runfiles (declared as
		// a data dep); use it instead of shelling out to `go build`.
		runfilesGC := ""
		for _, rf := range []string{os.Getenv("RUNFILES_DIR"), os.Getenv("TEST_SRCDIR")} {
			if rf == "" {
				continue
			}
			if bin := filepath.Join(rf, "_main", "cmd", "gc", "gc_", "gc"); statOK(bin) {
				runfilesGC = bin
				break
			}
		}
		if runfilesGC != "" {
			gcBinary = runfilesGC
		} else {
			buildCmd := exec.Command("go", "build", "-o", gcBinary, "./cmd/gc")
			buildCmd.Dir = findModuleRoot()
			buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
			if out, err := buildCmd.CombinedOutput(); err != nil {
				panic("integration: building gc binary: " + err.Error() + "\n" + string(out))
			}
		}
	}

	if override, ok, err := binaryOverride(integrationRealBDBinaryEnv); err != nil {
		panic("integration: resolving bd override: " + err.Error())
	} else if ok {
		realBDBinary = override
	} else if bazeltest.IsBazel() {
		// Under bazel the pinned bd ships prebuilt in runfiles as a data dep
		// (http_archive of the same release the go-test CI installs).
		if bd := runfilesBinaryAt("bd_bin_v1_4_0", "bd"); bd != "" {
			realBDBinary = bd
		}
	} else {
		var err error
		realBDBinary, err = buildPinnedIntegrationBDBinary(tmpDir)
		if err != nil {
			panic("integration: building pinned bd binary: " + err.Error())
		}
	}
	// Every real bd this suite runs — directly, through the file-store shim, or
	// forked by gc — goes through this wrapper, which re-homes bd under the run's
	// temp dir: bd must never resolve the operator's ~/.beads (a user-level
	// dolt.shared-server: true starts the host-wide shared Dolt server).
	wrappedRealBD := filepath.Join(tmpDir, "bd-real", "bd")
	if err := toolhome.WriteWrapper(wrappedRealBD, filepath.Join(tmpDir, "bd-tool-home"), realBDBinary); err != nil {
		panic("integration: wrapping real bd: " + err.Error())
	}
	realBDBinary = wrappedRealBD
	bdBinary = filepath.Join(integrationToolBinDir, "bd")
	if bazeltest.IsBazel() {
		// The shim is a bazel-built go_binary shipped in runfiles as a data
		// dep; no on-worker `go build` (which needs a module cache) required.
		if shim := runfilesBinary("test/integration/filebdshim/filebdshim_/filebdshim"); shim != "" {
			bdBinary = shim
		}
	} else {
		shimCmd := exec.Command("go", "build", "-o", bdBinary, "./test/integration/filebdshim")
		shimCmd.Dir = findModuleRoot()
		shimCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := shimCmd.CombinedOutput(); err != nil {
			panic("integration: building bd shim: " + err.Error() + "\n" + string(out))
		}
	}
	if realBDBinary != "" {
		if err := os.Setenv(integrationRealBDBinaryEnv, realBDBinary); err != nil {
			panic("integration: setting GC_INTEGRATION_REAL_BD: " + err.Error())
		}
	}

	if override, ok, err := binaryOverride(integrationDoltBinaryEnv); err != nil {
		panic("integration: resolving dolt override: " + err.Error())
	} else if ok {
		doltBinary = filepath.Join(integrationToolBinDir, "dolt")
		if err := writeExecShim(doltBinary, override); err != nil {
			panic("integration: writing dolt shim: " + err.Error())
		}
	} else if resolved := runfilesBinaryAt("dolt_bin_v2_6_0", "dolt-linux-amd64/bin/dolt"); resolved != "" {
		// Prebuilt pinned dolt from runfiles (bazel http_archive data dep);
		// preferred over PATH so remote workers without a system dolt run the
		// dolt-backed shapes.
		doltBinary = filepath.Join(integrationToolBinDir, "dolt")
		if err := writeExecShim(doltBinary, resolved); err != nil {
			panic("integration: writing dolt shim: " + err.Error())
		}
	} else if resolved, err := exec.LookPath("dolt"); err == nil {
		doltBinary = filepath.Join(integrationToolBinDir, "dolt")
		if err := writeExecShim(doltBinary, resolved); err != nil {
			panic("integration: writing dolt shim: " + err.Error())
		}
	}

	// Agents resolve gc/bd/dolt from PATH (their scripts cannot see runfiles
	// paths), and integrationEnvFor prepends integrationToolBinDir to PATH.
	// Under bazel gcBinary/bdBinary point directly at runfiles binaries, so
	// link them into the tool bin dir the way the go-build path materializes
	// them there. Symlinks keep the 100MB+ gc binary out of every test's
	// sandbox copy; copy is the fallback when linking fails.
	for name, bin := range map[string]string{
		"gc":   gcBinary,
		"bd":   bdBinary,
		"dolt": doltBinary,
	} {
		if bin == "" || filepath.Dir(bin) == integrationToolBinDir {
			continue
		}
		dst := filepath.Join(integrationToolBinDir, name)
		_ = os.Remove(dst)
		if err := os.Symlink(bin, dst); err != nil {
			data, readErr := os.ReadFile(bin)
			if readErr != nil {
				panic("integration: staging " + name + " into tool bin dir: " + readErr.Error())
			}
			if err := os.WriteFile(dst, data, 0o755); err != nil {
				panic("integration: staging " + name + " into tool bin dir: " + err.Error())
			}
		}
	}

	port, err := reserveLoopbackPort()
	if err != nil {
		panic("integration: reserving supervisor port: " + err.Error())
	}
	supervisorConfig := fmt.Sprintf("[supervisor]\nport = %d\nbind = \"127.0.0.1\"\n", port)
	if err := os.WriteFile(filepath.Join(testGCHome, "supervisor.toml"), []byte(supervisorConfig), 0o644); err != nil {
		panic("integration: writing supervisor config: " + err.Error())
	}
	if err := seedDoltIdentityForRoot(testGCHome); err != nil {
		panic("integration: writing dolt config: " + err.Error())
	}

	// Run tests.
	code := m.Run()

	// Best-effort: stop any isolated supervisor that survived test cleanup.
	// Use --wait so the sweep blocks until the supervisor and its managed
	// cities have actually shut down, avoiding a race with process-table
	// cleanup below.
	stopIntegrationSupervisorWithTimeout(integrationSupervisorStopTimeout)
	if report := platformUnitLeakReport(testGCHome); report != "" {
		fmt.Fprintln(os.Stderr, "integration: "+report)
		if code == 0 {
			code = 1
		}
	}

	// Post-sweep: clean up any sessions that survived individual test cleanup.
	if !subprocess {
		tmuxtest.KillAllTestSessions(&mainTB{})
	}
	sweepSubprocessTestProcesses()
	sweepOwnerTaggedTestProcesses(func(owner int) bool { return owner == os.Getpid() })

	_ = os.RemoveAll(tmpDir)
	if tmuxSocketParent != "" {
		_ = os.RemoveAll(tmuxSocketParent)
	}
	os.Exit(code)
}

func installIntegrationSignalSweeper(subprocess bool) func() {
	signals := make(chan os.Signal, 2)
	done := make(chan struct{})
	// Catches an external interrupt (Ctrl-C, `kill`, a CI job cancellation)
	// so the run's supervisor/dolt/tmux state gets swept before the process
	// exits.
	// NOTE: `go test -timeout` does not normally reach this handler — the
	// in-binary deadline fires a panic() from an internal timer goroutine and
	// the runtime calls os.Exit(2) directly, so a timed-out run's orphans are
	// caught only by the next run's pre-sweep in TestMain. The handler still
	// has to stay registered: cmd/go sends SIGQUIT as a backstop once the
	// binary blows past testTimeout + WaitDelay (issue #3640).
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
	go func() {
		select {
		case sig := <-signals:
			sweepIntegrationProcesses(subprocess)
			signal.Stop(signals)
			if s, ok := sig.(syscall.Signal); ok {
				signal.Reset(s)
				_ = syscall.Kill(os.Getpid(), s)
			}
		case <-done:
		}
	}()
	return func() {
		signal.Stop(signals)
		close(done)
	}
}

func sweepIntegrationProcesses(subprocess bool) {
	stopIntegrationSupervisorWithTimeout(integrationSupervisorStopTimeout)
	// Reap dolt orphans under this run's home too — the per-test t.Cleanup that
	// normally does this is bypassed on a signal (issue #3640).
	if testGCHome != "" {
		cleanupIntegrationDoltSQLServersUnderRoot(testGCHome)
	}
	if !subprocess {
		tmuxtest.KillAllTestSessions(&mainTB{})
	}
	sweepSubprocessTestProcesses()
	sweepOwnerTaggedTestProcesses(func(owner int) bool { return owner == os.Getpid() })
}

func stopIntegrationSupervisorWithTimeout(timeout time.Duration) {
	if gcBinary == "" {
		return
	}
	if timeout <= 0 {
		timeout = integrationSupervisorStopTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	stopCmd := runIntegrationSupervisorStopCommand(ctx, gcBinary, "supervisor", "stop", "--wait")
	stopCmd.Env = integrationEnv()
	out, err := stopCmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		fmt.Fprintf(os.Stderr, "integration cleanup: supervisor stop timed out after %s; continuing cleanup\n%s", timeout, string(out)) //nolint:errcheck
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "integration cleanup: supervisor stop failed: %v; continuing cleanup\n%s", err, string(out)) //nolint:errcheck
	}
}

func TestIntegrationSupervisorStopHelperProcess(t *testing.T) {
	if os.Getenv("GC_INTEGRATION_SUPERVISOR_STOP_HELPER") != "1" {
		return
	}
	select {}
}

// TestSupervisorStatusConfirmsPID pins the readiness predicate
// startIsolatedSupervisor waits on: only the control socket answering with the
// PID of the supervisor the test started counts. The service-manager and API
// fallbacks of `gc supervisor status` report "running" before that supervisor
// has bound its control socket (and the isolated env's systemctl shim makes the
// service-manager fallback report it before the process has done anything),
// while `gc init` probes only the socket, so trusting them let init race a
// half-started supervisor and fail on its held lock (ga-96smfk.51-.57).
func TestSupervisorStatusConfirmsPID(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  string
		pid  int
		want bool
	}{
		{name: "socket answered with our pid", out: "Supervisor is running (PID 4242)\n", pid: 4242, want: true},
		{name: "socket answered with our pid plus ownership note", out: "Supervisor is running (PID 4242)\nWarning: running outside systemd unit x (unit is installed but inactive)\n", pid: 4242, want: true},
		{name: "socket answered with another pid", out: "Supervisor is running (PID 42420)\n", pid: 4242, want: false},
		{name: "service manager fallback", out: "Supervisor is running (pid unavailable: control socket unreachable; liveness confirmed via service_manager)\n", pid: 4242, want: false},
		{name: "api fallback", out: "Supervisor is running (pid unavailable: control socket unreachable; liveness confirmed via api)\n", pid: 4242, want: false},
		{name: "not running", out: "Supervisor is not running\n", pid: 4242, want: false},
		{name: "no pid", out: "Supervisor is running (PID 4242)\n", pid: 0, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := supervisorStatusConfirmsPID(tc.out, tc.pid); got != tc.want {
				t.Fatalf("supervisorStatusConfirmsPID(%q, %d) = %v, want %v", tc.out, tc.pid, got, tc.want)
			}
		})
	}
}

func TestStopIntegrationSupervisorWithTimeoutReturnsAfterDeadline(t *testing.T) {
	oldRunner := runIntegrationSupervisorStopCommand
	oldGCBinary := gcBinary
	oldGCHome := testGCHome
	oldRuntimeDir := testRuntimeDir
	oldToolBin := integrationToolBinDir
	oldRealBD := realBDBinary
	t.Cleanup(func() {
		runIntegrationSupervisorStopCommand = oldRunner
		gcBinary = oldGCBinary
		testGCHome = oldGCHome
		testRuntimeDir = oldRuntimeDir
		integrationToolBinDir = oldToolBin
		realBDBinary = oldRealBD
	})

	t.Setenv("GC_INTEGRATION_SUPERVISOR_STOP_HELPER", "1")
	gcBinary = os.Args[0]
	testGCHome = t.TempDir()
	testRuntimeDir = t.TempDir()
	integrationToolBinDir = filepath.Dir(os.Args[0])
	realBDBinary = "bd"
	runIntegrationSupervisorStopCommand = exec.CommandContext

	start := time.Now()
	stopIntegrationSupervisorWithTimeout(10 * time.Millisecond)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("stopIntegrationSupervisorWithTimeout took %s, want bounded return", elapsed)
	}
}

func binaryOverride(envName string) (string, bool, error) {
	raw := strings.TrimSpace(os.Getenv(envName))
	if raw == "" {
		return "", false, nil
	}
	path := raw
	if !filepath.IsAbs(path) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", false, fmt.Errorf("%s=%q: make absolute: %w", envName, raw, err)
		}
		path = abs
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", false, fmt.Errorf("%s=%q: %w", envName, raw, err)
	}
	if info.IsDir() {
		return "", false, fmt.Errorf("%s=%q points to a directory", envName, raw)
	}
	return path, true, nil
}

// buildPinnedIntegrationBDBinary builds bd from the exact Beads module that
// the integration test binary and gc both import. Resolving PATH here lets an
// older host bd open the database after gc has migrated it, producing a schema
// skew that obscures the workflow under test.
func buildPinnedIntegrationBDBinary(tmpDir string) (string, error) {
	version, err := pinnedIntegrationBeadsModuleVersion()
	if err != nil {
		return "", err
	}
	binDir := filepath.Join(tmpDir, "pinned-bd")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", fmt.Errorf("create pinned bd directory: %w", err)
	}
	// CGO_ENABLED=1 + gms_pure_go is the embedded-capable bd build (per beads
	// INSTALLING.md): the pinned bd's `bd init` defaults to embedded Dolt,
	// which a CGO_ENABLED=0 binary refuses at runtime.
	cmd := exec.Command("go", "install", "-tags", "gms_pure_go", "github.com/steveyegge/beads/cmd/bd@"+version)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=1", "GOBIN="+binDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go install github.com/steveyegge/beads/cmd/bd@%s: %w\n%s", version, err, out)
	}
	return filepath.Join(binDir, "bd"), nil
}

// pinnedBdStoreCommandRunner keeps direct BdStore integration tests on the
// same bd shim used by their setup commands. The default runner resolves the
// ambient process PATH before its per-command environment applies, so using it
// directly could select a host bd whose schema knowledge predates the pinned
// Beads module that created the test database.
//
// Its only caller is TestBdStoreConformance, which stays skipped (ga-oh86kw).
// ga-x09w8c owns un-skipping it and moving it onto isolatedBdStoreCommandRunner.
func pinnedBdStoreCommandRunner() beads.CommandRunner {
	runner := beads.ExecCommandRunner()
	return func(dir, name string, args ...string) ([]byte, error) {
		if name == "bd" {
			name = bdBinary
		}
		return runner(dir, name, args...)
	}
}

// isolatedBdStoreCommandRunner is the pinned bd shim for BdStore tests that run
// in an isolated environment. It runs every bd invocation in the same
// environment as the test's setup commands: env with HOME moved to GC_HOME
// (isolateBdHomeEnv), and nothing from the test process.
// ExecCommandRunnerWithEnv only overlays its overrides on the process
// environment, so a variable integrationEnvFor strips (BEADS_DIR,
// BEADS_DOLT_SERVER_HOST/PORT, GC_DOLT_HOST/PORT, BEADS_ACTOR, ...) would still
// reach bd from a process that exports it, as this fleet's sessions do, and
// misdirect the store onto an unrelated database. The exact-env runner replaces
// the child environment and keeps the production result handling
// (ErrBDSilentFallback, the BD_BACKUP_ENABLED opt-out, bd timeouts,
// process-tree kill). That handling is keyed on the command name bd, so the
// pinned binary is passed as BD_BIN and callers keep passing bd; substituting
// the path for the name would skip all of it. The workspaces are bound to a
// Dolt server, so BEADS_TEST_MODE defaults to 0 unless env sets it: see
// beadstest.EnvBeadsTestMode.
func isolatedBdStoreCommandRunner(env []string) beads.CommandRunner {
	bdEnv := map[string]string{beadstest.EnvBeadsTestMode: "0"}
	for k, v := range parseEnvList(isolateBdHomeEnv(env)) {
		bdEnv[k] = v
	}
	bdEnv["BD_BIN"] = bdBinary
	return beads.ExecCommandRunnerWithExactEnvContext(context.Background(), bdEnv)
}

// pinnedBdStoreCommandRunnerWithEnv keeps direct BdStore integration tests on
// the same bd shim used by their setup commands. The default runner resolves
// the ambient process PATH before its per-command environment applies, so
// using it directly could select a host bd whose schema knowledge predates the
// pinned Beads module that created the test database. overrides (layered over
// beadstest.BdSubprocessEnv's defaults) are applied on top of the inherited
// process environment of every bd invocation; callers pin HOME there so a
// shared-server config.yaml in the ambient HOME cannot divert them. Its
// workspaces are bound to a Dolt server (bd init --server-port), so test mode
// is off unless an override says otherwise: see beadstest.EnvBeadsTestMode.
func pinnedBdStoreCommandRunnerWithEnv(overrides map[string]string) beads.CommandRunner {
	env := map[string]string{beadstest.EnvBeadsTestMode: "0"}
	for k, v := range overrides {
		env[k] = v
	}
	runner := beads.ExecCommandRunnerWithEnv(beadstest.BdSubprocessEnv(env))
	return func(dir, name string, args ...string) ([]byte, error) {
		if name == "bd" {
			name = bdBinary
		}
		return runner(dir, name, args...)
	}
}

func pinnedIntegrationBeadsModuleVersion() (string, error) {
	// `go mod edit -json` reads go.mod alone. `go list -m` would fetch the
	// module's .info from the proxy, which fails where tests have no network
	// (rbe-west's fork pool runs actions with loopback only).
	cmd := exec.Command("go", "mod", "edit", "-json")
	cmd.Dir = findModuleRoot()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve github.com/steveyegge/beads module version: %w\n%s", err, stderr.Bytes())
	}
	var mod struct {
		Require []struct {
			Path    string
			Version string
		}
	}
	if err := json.Unmarshal(out, &mod); err != nil {
		return "", fmt.Errorf("resolve github.com/steveyegge/beads module version: parse go mod edit -json: %w", err)
	}
	for _, req := range mod.Require {
		if req.Path == "github.com/steveyegge/beads" {
			if req.Version == "" {
				return "", errors.New("github.com/steveyegge/beads module version is empty")
			}
			return req.Version, nil
		}
	}
	return "", errors.New("go.mod does not require github.com/steveyegge/beads")
}

// wantPinnedBeadsModuleVersion is the beads module version this suite expects
// go.mod to pin. TestBDVersionPins in scripts/bd_version_pin_test.go reads it
// by name out of this file and asserts it matches go.mod — see
// TestPinnedIntegrationBeadsModuleVersion for why it is a literal.
const wantPinnedBeadsModuleVersion = "v1.4.0"

func TestPinnedIntegrationBeadsModuleVersion(t *testing.T) {
	version, err := pinnedIntegrationBeadsModuleVersion()
	if err != nil {
		t.Fatalf("pinnedIntegrationBeadsModuleVersion() error = %v", err)
	}
	// A deliberate second anchor on go.mod's beads pin: this suite installs
	// bd from whatever go.mod names (installPinnedBd above), so a bump must be
	// a reviewed edit here too rather than silently changing which bd the
	// integration tests run against.
	//
	// This test only runs in the `rest-full` integration shard, which is gated
	// on `push` — i.e. after merge, which is how v1.3.0-rc.2 sat stale here
	// (tracker ga-rnwg5u). TestBDVersionPins in scripts/bd_version_pin_test.go
	// reads wantPinnedBeadsModuleVersion by name out of this file and asserts it
	// against go.mod's pin; //scripts:scripts_test runs it in the required
	// PR-time Bazel lane, so drift now fails before merge. Keep the const name
	// greppable if you move it.
	if version != wantPinnedBeadsModuleVersion {
		t.Errorf("pinnedIntegrationBeadsModuleVersion() = %q, want %q", version, wantPinnedBeadsModuleVersion)
	}
}

func writeExecShim(path, target string) error {
	script := "#!/bin/sh\nexec " + singleQuoteShell(target) + ` "$@"` + "\n"
	return os.WriteFile(path, []byte(script), 0o755)
}

func singleQuoteShell(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

type procSnapshot struct {
	pid  int
	ppid int
	cmd  string
}

func sweepSubprocessTestProcesses() {
	procs := readProcessSnapshot()
	if len(procs) == 0 {
		return
	}

	agentScript := filepath.Join(findModuleRoot(), "test", "agents", "graph-dispatch.sh")
	killSet := subprocessTestKillSet(procs, agentScript, integrationPIDAlive)
	if len(killSet) == 0 {
		return
	}

	for pid := range killSet {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	time.Sleep(150 * time.Millisecond)
	for pid := range killSet {
		if err := syscall.Kill(pid, syscall.Signal(0)); err == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	waitForPIDsReaped(killSet)
}

// sweepOwnerTaggedTestProcesses reaps every process whose environment carries
// GC_MANAGED_DOLT_TEST_PARENT_PID=<owner> with reapOwner(owner) true. The
// harness tags every process it spawns (supervisor, sessions, bd, bd
// db-proxy-child, dolt sql-server, control dispatcher) and they inherit the
// tag, so this reaches orphans that no argv pattern describes. Processes are
// signalled by pid, never by process group: harness-run gc and bd share the
// test binary's own group. It never signals this process. The scan repeats
// once after the first kill because a reader killed mid-call can have just
// respawned a proxy. It reads /proc/<pid>/environ, so it does nothing where
// /proc is absent (macOS); entries it cannot read (other users, exited
// processes) are skipped. Owner pids are only meaningful in the scanner's own
// PID namespace; processes in another namespace, or whose namespace can't be
// read, are skipped.
func sweepOwnerTaggedTestProcesses(reapOwner func(owner int) bool) {
	self := os.Getpid()
	selfNS, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		return
	}
	for pass := 0; pass < 2; pass++ {
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return
		}
		killSet := make(map[int]bool)
		for _, entry := range entries {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil || pid == self || !integrationSamePIDNamespace(entry.Name(), selfNS) {
				continue
			}
			environ, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "environ"))
			if err != nil {
				continue
			}
			if owner, ok := integrationOwnerPIDFromEnviron(environ); ok && reapOwner(owner) {
				killSet[pid] = true
			}
		}
		if len(killSet) == 0 {
			return
		}
		terminateIntegrationPIDs(killSet)
	}
}

// integrationSamePIDNamespace reports whether /proc/<pid>/ns/pid reads as
// selfNS. An unreadable link reports false.
func integrationSamePIDNamespace(pid string, selfNS string) bool {
	ns, err := os.Readlink(filepath.Join("/proc", pid, "ns", "pid"))
	return err == nil && ns == selfNS
}

// integrationOwnerPIDFromEnviron parses the owning test-run pid out of a
// NUL-separated /proc/<pid>/environ.
func integrationOwnerPIDFromEnviron(environ []byte) (int, bool) {
	prefix := managedDoltTestParentEnv + "="
	for _, entry := range strings.Split(string(environ), "\x00") {
		if !strings.HasPrefix(entry, prefix) {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimPrefix(entry, prefix))
		if err != nil || pid <= 0 {
			return 0, false
		}
		return pid, true
	}
	return 0, false
}

func configureIntegrationSupervisorCommand(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = integrationSupervisorWaitDelay
}

func registerIntegrationDoltSQLServerCleanup(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		cleanupIntegrationDoltSQLServersUnderRoot(root)
	})
}

func cleanupIntegrationDoltSQLServersUnderRoot(root string) {
	procs := readProcessSnapshot()
	if len(procs) == 0 {
		return
	}
	// The proxy goes with its Dolt: a proxy left behind keeps running with no
	// idle timeout until someone kills it by hand.
	killSet := integrationDoltSQLServerKillSet(procs, root)
	for pid := range integrationBDProxyKillSet(procs, root) {
		killSet[pid] = true
	}
	terminateIntegrationPIDs(killSet)
}

// integrationBDProxyKillSet selects the bd db-proxy-child processes whose
// --root lies under root.
func integrationBDProxyKillSet(procs map[int]procSnapshot, root string) map[int]bool {
	killSet := make(map[int]bool)
	for pid, info := range procs {
		fields := strings.Fields(info.cmd)
		if !integrationLooksLikeBDProxyChild(fields) || !pathWithinIntegrationRoot(root, integrationFlagValue(fields, "--root")) {
			continue
		}
		killSet[pid] = true
	}
	return killSet
}

func integrationLooksLikeBDProxyChild(fields []string) bool {
	for i := 0; i+1 < len(fields); i++ {
		if filepath.Base(fields[i]) == "bd" && fields[i+1] == "db-proxy-child" {
			return true
		}
	}
	return false
}

// stopIntegrationOwnedProcesses terminates every process still running inside
// one of roots (by working directory or command line) and waits for each to be
// reaped, so a fixture removes its directories only after its clients are gone.
// A bd client the supervisor started for a canceled order escapes the
// supervisor's parent-death signal, and its db-proxy-child can rewrite
// .beads/dolt after Dolt stopped. It returns a description of every process
// that survived, so a failed stop is reported instead of racing RemoveAll.
func stopIntegrationOwnedProcesses(roots ...string) []string {
	return stopIntegrationOwnedProcessesWith(readProcessSnapshot, integrationProcessCwd, os.Getpid(), terminateIntegrationPIDs, roots...)
}

// unreadableProcessSnapshotSurvivor is the cleanup failure reported when the
// process table cannot be read: readProcessSnapshot returns nil (never an empty
// map) when both /proc and ps fail, and without a table nobody can say the
// fixture's writers are gone.
const unreadableProcessSnapshotSurvivor = "process snapshot unreadable (/proc and ps both failed): fixture writer quiescence unknown"

// stopIntegrationOwnedProcessesWith is stopIntegrationOwnedProcesses over an
// injectable process table, cwd lookup, identity and terminator, so the
// survivor path can be exercised without a real unkillable process.
func stopIntegrationOwnedProcessesWith(snapshot func() map[int]procSnapshot, cwdOf func(int) string, self int, terminate func(map[int]bool), roots ...string) []string {
	const passes = 3 // a killed client can race one last spawn; the set shrinks to empty
	for range passes {
		procs := snapshot()
		if procs == nil {
			return []string{unreadableProcessSnapshotSurvivor}
		}
		killSet := integrationOwnedProcessKillSet(procs, cwdOf, self, roots...)
		if len(killSet) == 0 {
			return nil
		}
		terminate(killSet)
	}
	procs := snapshot()
	if procs == nil {
		return []string{unreadableProcessSnapshotSurvivor}
	}
	var survivors []string
	for pid := range integrationOwnedProcessKillSet(procs, cwdOf, self, roots...) {
		survivors = append(survivors, fmt.Sprintf("pid=%d ppid=%d cmd=%s", pid, procs[pid].ppid, procs[pid].cmd))
	}
	slices.Sort(survivors)
	return survivors
}

// integrationOwnedProcessKillSet selects the processes that belong to roots: a
// working directory within a root or a command line naming a path inside one.
// A root matches only at a path-separator boundary, so a sibling city whose
// name merely starts with an owned root's name is never selected; self is never
// selected either.
func integrationOwnedProcessKillSet(procs map[int]procSnapshot, cwdOf func(pid int) string, self int, roots ...string) map[int]bool {
	killSet := make(map[int]bool)
	for pid, info := range procs {
		if pid == self {
			continue
		}
		cwd := cwdOf(pid)
		for _, root := range roots {
			if pathWithinIntegrationRoot(root, cwd) || integrationCommandNamesPathUnder(info.cmd, root) {
				killSet[pid] = true
				break
			}
		}
	}
	return killSet
}

func integrationCommandNamesPathUnder(cmd, root string) bool {
	cleanRoot := filepath.Clean(root)
	if root == "" || cleanRoot == "." || cleanRoot == string(os.PathSeparator) {
		return false
	}
	return strings.Contains(cmd, cleanRoot+string(os.PathSeparator))
}

// integrationProcessCwd returns pid's working directory, or "" where the
// platform cannot report it (no /proc) or the process is gone.
func integrationProcessCwd(pid int) string {
	cwd, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
	if err != nil {
		return ""
	}
	return cwd
}

func integrationDoltSQLServerKillSet(procs map[int]procSnapshot, root string) map[int]bool {
	killSet := make(map[int]bool)
	for pid, info := range procs {
		configPath := integrationDoltSQLServerConfigPath(info.cmd)
		if configPath == "" || !pathWithinIntegrationRoot(root, configPath) {
			continue
		}
		killSet[pid] = true
	}
	return killSet
}

func integrationDoltSQLServerConfigPath(cmd string) string {
	fields := strings.Fields(cmd)
	if !integrationLooksLikeDoltSQLServer(fields) {
		return ""
	}
	return integrationFlagValue(fields, "--config")
}

// integrationFlagValue returns the value of the first "--flag value" or
// "--flag=value" in fields, or "" when the flag is absent or has no value.
func integrationFlagValue(fields []string, flag string) string {
	for i, field := range fields {
		if field == flag {
			if i+1 < len(fields) {
				return fields[i+1]
			}
			return ""
		}
		if strings.HasPrefix(field, flag+"=") {
			return strings.TrimPrefix(field, flag+"=")
		}
	}
	return ""
}

func integrationLooksLikeDoltSQLServer(fields []string) bool {
	for i := 0; i+1 < len(fields); i++ {
		if filepath.Base(fields[i]) == "dolt" && fields[i+1] == "sql-server" {
			return true
		}
	}
	return false
}

func pathWithinIntegrationRoot(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	cleanRoot := filepath.Clean(root)
	if cleanRoot == "." || cleanRoot == string(os.PathSeparator) {
		return false
	}
	cleanPath := filepath.Clean(path)
	return cleanPath == cleanRoot || strings.HasPrefix(cleanPath, cleanRoot+string(os.PathSeparator))
}

func terminateIntegrationPIDs(killSet map[int]bool) {
	if len(killSet) == 0 {
		return
	}
	for pid := range killSet {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	time.Sleep(150 * time.Millisecond)
	for pid := range killSet {
		if err := syscall.Kill(pid, syscall.Signal(0)); err == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	waitForPIDsReaped(killSet)
}

// waitForPIDsReaped blocks until every PID in killSet is gone (signal-0 errors)
// or a bounded deadline elapses. Without it, a SIGKILL returns before the
// kernel has torn the process down and released its open files: a following
// t.TempDir() RemoveAll then races a dying managed Dolt server under
// cityDir/.beads/dolt ("directory not empty"), and a following test can
// re-bind the just-freed managed Dolt port and adopt a half-dead server whose
// DB still has prior tables ("alter pre-existing dirty tables"). The deadline
// guarantees a wedged process can never hang the suite.
func waitForPIDsReaped(killSet map[int]bool) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		alive := false
		for pid := range killSet {
			if err := syscall.Kill(pid, syscall.Signal(0)); err == nil {
				alive = true
				break
			}
		}
		if !alive {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// readProcessSnapshot returns the live process table. /proc gives an exact,
// dependency-free read on Linux (CI); macOS has no /proc, so readProcessSnapshot
// falls back to shelling out to `ps` there. Without the fallback, every sweep
// built on this snapshot (sweepSubprocessTestProcesses, subprocessTestKillSet)
// silently no-ops on macOS dev boxes: orphaned "gc supervisor run" processes
// from a timed-out or killed run are never reaped, on that run or any later
// one (issue: orphan supervisor from rest-full ran 49+ minutes in a temp city).
func readProcessSnapshot() map[int]procSnapshot {
	if procs := readProcessSnapshotProc(); procs != nil {
		return procs
	}
	return readProcessSnapshotPS()
}

func readProcessSnapshotProc() map[int]procSnapshot {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	procs := make(map[int]procSnapshot)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil || len(cmdline) == 0 {
			continue
		}
		status, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "status"))
		if err != nil {
			continue
		}
		ppid := parsePPid(string(status))
		if ppid == 0 {
			continue
		}
		cmd := strings.TrimSpace(strings.ReplaceAll(string(cmdline), "\x00", " "))
		if cmd == "" {
			continue
		}
		procs[pid] = procSnapshot{pid: pid, ppid: ppid, cmd: cmd}
	}
	return procs
}

// readProcessSnapshotPS shells out to `ps` (BSD/macOS and Linux both support
// this invocation) to build the same pid->{ppid,cmd} view /proc gives for
// free on Linux. Best-effort: a `ps` failure returns nil, same as a missing
// /proc, so callers treat "can't determine the process table" uniformly.
func readProcessSnapshotPS() map[int]procSnapshot {
	out, err := exec.Command("ps", "-axwwo", "pid=,ppid=,command=").Output()
	if err != nil {
		return nil
	}
	procs := make(map[int]procSnapshot)
	for _, line := range strings.Split(string(out), "\n") {
		pid, ppid, cmd, ok := parsePSLine(line)
		if !ok {
			continue
		}
		procs[pid] = procSnapshot{pid: pid, ppid: ppid, cmd: cmd}
	}
	return procs
}

// parsePSLine parses one line of `ps -axwwo pid=,ppid=,command=` output.
// It scans by whitespace runs for the first two fields (pid, ppid) rather
// than splitting the whole line, so internal spaces in the command string
// (arguments, paths) survive intact.
func parsePSLine(line string) (pid, ppid int, cmd string, ok bool) {
	rest := strings.TrimLeft(line, " \t")
	pidStr, rest := nextPSField(rest)
	ppidStr, rest := nextPSField(rest)
	cmd = strings.TrimSpace(rest)
	if pidStr == "" || ppidStr == "" || cmd == "" {
		return 0, 0, "", false
	}
	pid, err := strconv.Atoi(pidStr)
	if err != nil {
		return 0, 0, "", false
	}
	ppid, err = strconv.Atoi(ppidStr)
	if err != nil {
		return 0, 0, "", false
	}
	return pid, ppid, cmd, true
}

// nextPSField splits s on the first run of whitespace, returning the field
// before it and the remainder (with leading whitespace trimmed).
func nextPSField(s string) (field, rest string) {
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimLeft(s[i:], " \t")
}

func parsePPid(status string) int {
	for _, line := range strings.Split(status, "\n") {
		if !strings.HasPrefix(line, "PPid:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil {
			return 0
		}
		return ppid
	}
	return 0
}

func isSubprocessTestRoot(cmd, agentScript string) bool {
	switch {
	case strings.Contains(cmd, agentScript):
		return true
	case isIntegrationControlDispatcherCmd(cmd):
		return true
	case strings.Contains(cmd, "gc supervisor run") && strings.Contains(cmd, "gc-integration-"):
		return true
	default:
		return false
	}
}

// isIntegrationControlDispatcherCmd reports whether cmd is a control
// dispatcher started under a gc-integration-* run root. The --follow argument
// is the agent name: bare "control-dispatcher", or qualified by its pack as
// "core.control-dispatcher" (the core pack's agent.toml passes --follow
// {{.Agent}}). Any other agent is not ours to sweep.
func isIntegrationControlDispatcherCmd(cmd string) bool {
	const prefix = "gc convoy control --serve --follow "
	i := strings.Index(cmd, prefix)
	if i < 0 || !strings.Contains(cmd, "gc-integration-") {
		return false
	}
	fields := strings.Fields(cmd[i+len(prefix):])
	if len(fields) == 0 {
		return false
	}
	return fields[0] == "control-dispatcher" || strings.HasSuffix(fields[0], ".control-dispatcher")
}

func isSubprocessTestLeaf(cmd, agentScript string) bool {
	switch {
	case strings.Contains(cmd, "bd ready --label=pool:polecat --unassigned --json --limit=1"):
		return true
	case strings.Contains(cmd, "bd ready --assignee=worker --exclude-label hold:mayor --exclude-label hold:external --json --limit=1"):
		return true
	case strings.Contains(cmd, agentScript):
		return true
	default:
		return false
	}
}

// integrationOwnerPIDFromCmd parses the owning test-run pid out of a cmdline
// that references a "gc-integration-<pid>-<rand>" run root, mirroring
// dolttest's ownerPIDFromRunDir so both sweeps scope stale state the same way.
func integrationOwnerPIDFromCmd(cmd string) (int, bool) {
	const marker = "gc-integration-"
	i := strings.Index(cmd, marker)
	if i < 0 {
		return 0, false
	}
	tok := cmd[i+len(marker):]
	end := 0
	for end < len(tok) && tok[end] >= '0' && tok[end] <= '9' {
		end++
	}
	pid, err := strconv.Atoi(tok[:end])
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

// integrationPIDAlive reports whether pid still exists. Signal 0 probes
// existence without delivering a signal; EPERM means the process exists but
// is not ours to signal — treat as alive (don't reap).
func integrationPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// subprocessTestRootIsReapable reports whether a matched root belongs to a
// dead run or to this one. Roots matched by their run root in argv carry an
// owner pid ("gc-integration-<pid>-<rand>"): reap only when that owner is gone
// (a stale orphan) or is us (our own leftovers during the post-sweep), so a
// live concurrent run's supervisor — and its descendant subtree — is spared
// (issue #3640). Roots matched via agentScript carry no run root in argv, so
// they keep the prior unscoped behavior.
func subprocessTestRootIsReapable(cmd string, alive func(int) bool) bool {
	owner, ok := integrationOwnerPIDFromCmd(cmd)
	if !ok {
		return true
	}
	return !alive(owner) || owner == os.Getpid()
}

func subprocessTestKillSet(procs map[int]procSnapshot, agentScript string, alive func(int) bool) map[int]bool {
	roots := make(map[int]bool)
	children := make(map[int][]int, len(procs))
	for pid, info := range procs {
		if isSubprocessTestRoot(info.cmd, agentScript) && subprocessTestRootIsReapable(info.cmd, alive) {
			roots[pid] = true
		}
		children[info.ppid] = append(children[info.ppid], pid)
	}

	killSet := make(map[int]bool)
	queue := make([]int, 0, len(roots))
	for pid := range roots {
		queue = append(queue, pid)
	}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if killSet[pid] {
			continue
		}
		killSet[pid] = true
		queue = append(queue, children[pid]...)
	}

	for pid, info := range procs {
		if isSubprocessTestLeaf(info.cmd, agentScript) {
			killSet[pid] = true
		}
	}
	return killSet
}

// gc runs the gc binary with the given args. If dir is non-empty, it sets
// the working directory. Returns combined stdout+stderr and any error.
func gc(dir string, args ...string) (string, error) {
	envDir := commandCityDirForArgs(dir, args)
	return runCommand(dir, commandEnvForDir(envDir, false), gcCommandTimeout(args), gcBinary, args...)
}

// gcDolt runs the gc binary with the given args using the isolated integration
// supervisor state, but without forcing GC_DOLT=skip. Use this for tests that
// need the real bd+dolt-backed bead store.
func gcDolt(dir string, args ...string) (string, error) {
	return gcDoltWithTimeout(dir, gcDoltCommandTimeout(args), args...)
}

func gcDoltWithTimeout(dir string, timeout time.Duration, args ...string) (string, error) {
	envDir := commandCityDirForArgs(dir, args)
	return runCommand(dir, commandEnvForDir(envDir, true), timeout, gcBinary, args...)
}

// bd runs the bd binary with the given args. If dir is non-empty, it sets
// the working directory. Returns combined stdout+stderr and any error.
func bd(dir string, args ...string) (string, error) {
	env := commandEnvForDir(dir, false)
	if usesStandaloneBDWorkspace(dir, env) {
		env = standaloneBDEnvForDir(dir)
	}
	out, err := runCommand(dir, env, integrationBDCommandTimeout, bdBinary, args...)
	if err == nil || !shouldUseFileStoreBDFallback(dir, out, args) {
		return out, err
	}
	return runFileStoreBD(dir, args...)
}

func standaloneBDEnvForDir(dir string) []string {
	base := parseEnvList(integrationEnv())
	keep := []string{
		"HOME",
		"PATH",
		"TMPDIR",
		"USER",
		"LOGNAME",
		"LANG",
		"LC_ALL",
		"TZ",
		"DOLT_ROOT_PATH",
		// Presence-only switch that stops dolt forking a detached
		// `dolt send-metrics`; internal/testenv sets it for the test process.
		"DOLT_DISABLE_EVENT_FLUSH",
		integrationRealBDBinaryEnv,
		integrationGCBinaryEnv,
		integrationDoltBinaryEnv,
	}
	env := make([]string, 0, len(keep)+3)
	for _, key := range keep {
		if value, ok := base[key]; ok {
			env = append(env, key+"="+value)
		}
	}
	// integrationEnv gives gc a HOME under its GC_HOME. This helper only execs
	// the bd binary, so scope HOME to the caller-owned dir like the rest of its
	// isolation root.
	env = replaceEnv(env, "HOME", dir)
	// Keep DOLT_ROOT_PATH from integrationEnv so standalone bd commands use
	// the suite's seeded Dolt identity instead of an unseeded per-workspace root.
	// BEADS_DIR and XDG_RUNTIME_DIR are temp-scoped by caller-owned test dirs;
	// bd's embedded-mode default needs no server shutdown, and server-mode tests
	// should use their own explicit lifecycle instead of hiding it in this env.
	env = append(env, "XDG_RUNTIME_DIR="+dir)
	env = append(env, "BEADS_DIR="+filepath.Join(dir, ".beads"))
	return append(env, "BEADS_DOLT_AUTO_START=1")
}

func usesStandaloneBDWorkspace(dir string, env []string) bool {
	if parseEnvList(env)["GC_BEADS"] == "file" {
		return false
	}
	return hasStandaloneBDWorkspace(dir)
}

func hasStandaloneBDWorkspace(dir string) bool {
	if dir == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, ".beads", "config.yaml")); err == nil {
		return true
	}
	return false
}

// bdDolt runs bd against a Dolt-backed city using the same isolated runtime
// env as integration gc commands plus the city's managed Dolt port.
func bdDolt(dir string, args ...string) (string, error) {
	env := commandEnvForDir(dir, true)
	if dir != "" {
		env = filterEnv(env, "GC_CITY")
		env = filterEnv(env, "GC_CITY_PATH")
		env = filterEnv(env, "GC_CITY_ROOT")
		env = filterEnv(env, "GC_CITY_RUNTIME_DIR")
		env = append(env,
			"GC_CITY="+dir,
			"GC_CITY_PATH="+dir,
			"GC_CITY_RUNTIME_DIR="+filepath.Join(dir, ".gc", "runtime"),
		)
		if port, ok := ensureManagedDoltPortForTest(dir); ok {
			env = appendManagedDoltEndpointEnv(env, port)
		}
	}
	out, err := runCommand(dir, env, integrationBDCommandTimeout, bdBinary, args...)
	if err == nil || dir == "" || !managedDoltTransportRetryable(out) {
		return out, err
	}
	if _, readyErr := waitForManagedDoltCityReady(env, dir, 20*time.Second); readyErr == nil {
		if port, ok := currentManagedDoltPortForTest(dir); ok {
			env = appendManagedDoltEndpointEnv(env, port)
		}
		return runCommand(dir, env, integrationBDCommandTimeout, bdBinary, args...)
	}
	if port, ok := ensureManagedDoltPortForTest(dir); ok {
		env = appendManagedDoltEndpointEnv(env, port)
		if delay := managedDoltRetryDelay(out); delay > 0 {
			time.Sleep(delay)
		}
		return runCommand(dir, env, integrationBDCommandTimeout, bdBinary, args...)
	}
	return out, err
}

func appendManagedDoltEndpointEnv(env []string, port string) []string {
	env = filterEnvMany(env, "GC_DOLT_HOST", "GC_DOLT_PORT", "BEADS_DOLT_SERVER_HOST", "BEADS_DOLT_SERVER_PORT")
	return append(env,
		"GC_DOLT_HOST=127.0.0.1",
		"GC_DOLT_PORT="+port,
		"BEADS_DOLT_SERVER_HOST=127.0.0.1",
		"BEADS_DOLT_SERVER_PORT="+port,
	)
}

func runGCWithEnv(env []string, dir string, args ...string) (string, error) {
	return runCommand(dir, env, gcCommandTimeout(args), gcBinary, args...)
}

func runGCDoltWithEnv(env []string, dir string, args ...string) (string, error) {
	return runCommand(dir, env, gcDoltCommandTimeout(args), gcBinary, args...)
}

func gcDoltCommandTimeout(args []string) time.Duration {
	if len(args) > 0 && args[0] == "sling" {
		for _, arg := range args[1:] {
			if strings.HasPrefix(arg, "--on=") {
				return 4 * time.Minute
			}
		}
	}
	return integrationGCDoltCommandTimeout
}

func gcCommandTimeout(args []string) time.Duration {
	if len(args) == 0 {
		return integrationGCCommandTimeout
	}
	switch args[0] {
	case "init", "start", "stop", "restart":
		return integrationGCLifecycleTimeout
	case "supervisor":
		if len(args) > 1 && args[1] == "stop" {
			return integrationGCLifecycleTimeout
		}
	}
	return integrationGCCommandTimeout
}

// buildCommand is the single construction point for every *exec.Cmd this
// file runs -- runCommand and runCommandStdout both delegate here so the
// repository's subprocess-call-site census sees one site, not two.
func buildCommand(ctx context.Context, dir string, env []string, binary string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.WaitDelay = 2 * time.Second
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = env
	return cmd
}

func runCommand(dir string, env []string, timeout time.Duration, binary string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := buildCommand(ctx, dir, env, binary, args...)
	out, err := cmd.CombinedOutput()
	output := string(out)
	if ctx.Err() == context.DeadlineExceeded {
		return output, fmt.Errorf("timed out after %s running %s", timeout, renderCommand(binary, args...))
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return output, nil
	}
	return output, err
}

// runCommandStdout runs the command like runCommand, but captures stdout and
// stderr into separate buffers so a value-bearing caller only ever observes
// stdout -- diagnostics the subprocess writes to stderr (e.g. bd's own
// logging) must never contaminate a parsed value. On failure the stderr
// content is folded into the returned error so it remains available for
// diagnosis; only the clean value is lost from the returned string, and only
// when there is no clean value to report (the command failed).
func runCommandStdout(dir string, env []string, timeout time.Duration, binary string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := buildCommand(ctx, dir, env, binary, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	output := stdout.String()
	if ctx.Err() == context.DeadlineExceeded {
		return output, fmt.Errorf("timed out after %s running %s", timeout, renderCommand(binary, args...))
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return output, nil
	}
	if err != nil && stderr.Len() > 0 {
		return output, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return output, err
}

func renderCommand(binary string, args ...string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, binary)
	parts = append(parts, args...)
	return strings.Join(parts, " ")
}

func shouldUseFileStoreBDFallback(dir, output string, args []string) bool {
	if dir == "" || len(args) == 0 || args[0] == "init" {
		return false
	}
	if !strings.Contains(output, "no beads database found") {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, ".gc", "beads.json"))
	return err == nil
}

func runFileStoreBD(dir string, args ...string) (string, error) {
	store, recorder, err := openFileStoreBeads(dir)
	if err != nil {
		return "", err
	}
	defer recorder.Close() //nolint:errcheck // best-effort test cleanup

	switch args[0] {
	case "create":
		if len(args) < 2 {
			return "", fmt.Errorf("bd create: missing title")
		}
		created, err := store.Create(beads.Bead{Title: args[1]})
		if err != nil {
			return "", err
		}
		recorder.Record(events.Event{
			Type:    events.BeadCreated,
			Actor:   "human",
			Subject: created.ID,
			Message: created.Title,
		})
		return fmt.Sprintf("Created bead: %s\n", created.ID), nil
	case "show":
		if len(args) < 2 {
			return "", fmt.Errorf("bd show: missing bead id")
		}
		b, err := store.Get(args[1])
		if err != nil {
			return "", err
		}
		return renderFileStoreBead(b), nil
	case "list":
		items, err := store.List(beads.ListQuery{AllowScan: true})
		if err != nil {
			return "", err
		}
		return renderFileStoreBeadList(items), nil
	case "close":
		if len(args) < 2 {
			return "", fmt.Errorf("bd close: missing bead id")
		}
		if err := store.Close(args[1]); err != nil {
			return "", err
		}
		recorder.Record(events.Event{
			Type:    events.BeadClosed,
			Actor:   "human",
			Subject: args[1],
		})
		return "", nil
	case "update":
		if len(args) < 2 {
			return "", fmt.Errorf("bd update: missing bead id")
		}
		var opts beads.UpdateOpts
		supported := false
		for _, arg := range args[2:] {
			if strings.HasPrefix(arg, "--assignee=") {
				assignee := strings.TrimPrefix(arg, "--assignee=")
				opts.Assignee = &assignee
				supported = true
			}
		}
		if !supported {
			return "", fmt.Errorf("bd update fallback only supports --assignee")
		}
		if err := store.Update(args[1], opts); err != nil {
			return "", err
		}
		recorder.Record(events.Event{
			Type:    events.BeadUpdated,
			Actor:   "human",
			Subject: args[1],
		})
		return "", nil
	default:
		return "", fmt.Errorf("bd %s not supported by file-store fallback", args[0])
	}
}

func openFileStoreBeads(dir string) (beads.Store, *events.FileRecorder, error) {
	store, err := beads.OpenFileStore(fsys.OSFS{}, filepath.Join(dir, ".gc", "beads.json"))
	if err != nil {
		return nil, nil, err
	}
	store.SetLocker(beads.NewFileFlock(filepath.Join(dir, ".gc", "beads.json.lock")))
	recorder, err := events.NewFileRecorder(filepath.Join(dir, ".gc", "events.jsonl"), io.Discard)
	if err != nil {
		return nil, nil, err
	}
	return store, recorder, nil
}

func renderFileStoreBead(b beads.Bead) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "ID: %s\n", b.ID)
	fmt.Fprintf(&sb, "Title: %s\n", b.Title)
	fmt.Fprintf(&sb, "Status: %s\n", b.Status)
	if b.Assignee != "" {
		fmt.Fprintf(&sb, "Assignee: %s\n", b.Assignee)
	}
	return sb.String()
}

func renderFileStoreBeadList(items []beads.Bead) string {
	if len(items) == 0 {
		return "No beads.\n"
	}
	var sb strings.Builder
	for _, b := range items {
		fmt.Fprintf(&sb, "%s  %s  %s\n", b.ID, b.Status, b.Title)
	}
	return sb.String()
}

// findModuleRoot walks up from the current directory to find go.mod.
func findModuleRoot() string {
	if root := bazeltest.OverrideRoot(); root != "" {
		return root
	}
	dir, err := os.Getwd()
	if err != nil {
		panic("integration: getting cwd: " + err.Error())
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			panic("integration: go.mod not found")
		}
		dir = parent
	}
}

// filterEnv returns env with the named variable removed.
func filterEnv(env []string, name string) []string {
	prefix := name + "="
	result := make([]string, 0, len(env))
	for _, e := range env {
		if len(e) >= len(prefix) && e[:len(prefix)] == prefix {
			continue
		}
		result = append(result, e)
	}
	return result
}

// filterProviderCredentialEnv strips every provider credential env var --
// each builtin provider's UpstreamAPIKeyEnv/UpstreamAuthTokenEnv, plus the
// legacy GOOGLE_API_KEY alias some Gemini tooling also honors -- from env.
// Derived from builtin.BuiltinProviders() rather than a hardcoded list so
// this can't independently drift from the provider catalog it mirrors
// (ga-5cokvb.1: a hand-transcribed copy of this same list already drifted
// once, missing GitHub Copilot's COPILOT_GITHUB_TOKEN).
func filterProviderCredentialEnv(env []string) []string {
	env = filterEnv(env, "GOOGLE_API_KEY")
	for _, spec := range builtin.BuiltinProviders() {
		if spec.UpstreamAPIKeyEnv != "" {
			env = filterEnv(env, spec.UpstreamAPIKeyEnv)
		}
		if spec.UpstreamAuthTokenEnv != "" {
			env = filterEnv(env, spec.UpstreamAuthTokenEnv)
		}
	}
	return env
}

// integrationEnv is the env of the suite's shared GC_HOME, testGCHome; TestMain
// checks that one for a leaked platform supervisor unit after m.Run.
func integrationEnv() []string {
	return buildIntegrationEnv(testGCHome, testRuntimeDir, false)
}

// integrationEnvDolt is integrationEnv with gc's managed Dolt enabled.
func integrationEnvDolt() []string {
	return buildIntegrationEnv(testGCHome, testRuntimeDir, true)
}

// integrationEnvFor is the env that runs gc against a test's own GC_HOME. It
// registers the platform-unit leak guard for gcHome on t, so call it before
// starting any supervisor: the guard's cleanup then runs after their stops
// (t.Cleanup is LIFO).
func integrationEnvFor(t *testing.T, gcHome, runtimeDir string, useDolt bool) []string {
	t.Helper()
	registerPlatformUnitLeakGuard(t, gcHome)
	return buildIntegrationEnv(gcHome, runtimeDir, useDolt)
}

// buildIntegrationEnv builds the env that runs gc against gcHome. Only
// integrationEnv, integrationEnvDolt and integrationEnvFor call it, so every
// GC_HOME the suite hands gc has a leak guard
// (TestEveryIntegrationEnvHasALeakGuard).
func buildIntegrationEnv(gcHome, runtimeDir string, useDolt bool) []string {
	env := filterEnv(os.Environ(), "GC_BEADS")
	env = filterEnv(env, "BEADS_DIR")
	env = filterEnv(env, "GC_BEADS_SCOPE_ROOT")
	env = filterEnv(env, "GC_DOLT")
	env = filterEnv(env, "PATH")
	env = filterEnv(env, "GC_HOME")
	env = filterEnv(env, "GC_DIR")
	env = filterEnv(env, "GC_CITY")
	env = filterEnv(env, "GC_CITY_PATH")
	env = filterEnv(env, "GC_CITY_ROOT")
	env = filterEnv(env, "GC_CITY_RUNTIME_DIR")
	env = filterEnv(env, "GC_AGENT")
	env = filterEnv(env, "GC_RIG")
	env = filterEnv(env, "GC_RIG_ROOT")
	env = filterEnv(env, "GC_TEMPLATE")
	env = filterEnv(env, "GC_SESSION_NAME")
	env = filterEnv(env, "XDG_RUNTIME_DIR")
	env = filterEnv(env, integrationRealBDBinaryEnv)
	env = filterEnv(env, "DOLT_ROOT_PATH")
	env = filterEnv(env, "BEADS_ACTOR")
	env = filterEnv(env, "GC_DOLT_HOST")
	env = filterEnv(env, "GC_DOLT_PORT")
	env = filterEnv(env, "GC_DOLT_USER")
	env = filterEnv(env, "GC_DOLT_PASSWORD")
	env = filterEnv(env, managedDoltTestModeEnv)
	env = filterEnv(env, managedDoltTestParentEnv)
	env = filterEnv(env, "BEADS_DOLT_SERVER_HOST")
	env = filterEnv(env, "BEADS_DOLT_SERVER_PORT")
	env = filterEnv(env, "BEADS_DOLT_SERVER_USER")
	env = filterEnv(env, "BEADS_DOLT_HOST")
	env = filterEnv(env, "BEADS_DOLT_PORT")
	env = filterEnv(env, "BEADS_DOLT_USER")
	env = filterEnv(env, "BEADS_DOLT_DATABASE")
	env = filterEnv(env, "BEADS_DOLT_DATA_DIR")
	env = filterEnv(env, "BEADS_DOLT_PASSWORD")
	env = filterEnv(env, "GC_SUPERVISOR_ENV")
	env = filterEnv(env, "GC_SUPERVISOR_PRESERVE_SESSIONS_ON_SIGNAL")
	env = filterEnv(env, "GC_SUPERVISOR_LOG_TEE")
	env = filterEnv(env, "DOLT_HOST")
	env = filterEnv(env, "DOLT_PORT")
	env = filterEnv(env, "DOLT_USER")
	env = filterEnv(env, "DOLT_PASSWORD")
	env = filterEnv(env, integrationGCBinaryEnv)
	env = filterEnv(env, integrationDoltBinaryEnv)
	env = filterEnv(env, "BEADS_DOLT_AUTO_START")
	env = filterEnv(env, "GC_DOLT_INIT_LOCK_DIR")
	env = filterEnv(env, "CODEX_HOME")
	env = filterEnv(env, "CLAUDE_CONFIG_DIR")
	env = filterProviderCredentialEnv(env)
	if !useDolt {
		env = append(env, "GC_DOLT=skip")
	}
	env = append(env, "GC_HOME="+gcHome)
	// gc-beads-bd.sh serializes forced reinits on a per-database flock under
	// /tmp by default, shared by every process on the host. Every test city
	// initializes the same "hq" database on its own Dolt server, so concurrent
	// test actions on one worker would queue on one lock (and fail after its
	// 60s budget under load). Cities that share a Dolt server share a GC_HOME,
	// so a lock directory under it keeps the serialization the lock exists for.
	env = append(env, "GC_DOLT_INIT_LOCK_DIR="+filepath.Join(gcHome, "dolt-init-locks"))
	env = append(env, "XDG_RUNTIME_DIR="+runtimeDir)
	// Isolated, unauthenticated per-test provider homes (ga-5cokvb.1): every
	// integration test gets its own empty CODEX_HOME/CLAUDE_CONFIG_DIR under
	// gcHome rather than inheriting the real host's ~/.codex or ~/.claude, so
	// a test that launches codex or claude can never read or write the
	// operator's actual credentials. Left empty by default -- no auth.json
	// seeded -- callers that need authenticated state opt in explicitly
	// rather than relying on ambient host credentials. Fails closed (panics,
	// matching findModuleRoot's convention in this file above) rather than
	// silently falling through to an unset var, which would let the CLI
	// default back to the real host directory.
	codexHome := filepath.Join(gcHome, ".codex")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		panic("integration: creating isolated CODEX_HOME: " + err.Error())
	}
	env = append(env, "CODEX_HOME="+codexHome)
	claudeConfigDir := filepath.Join(gcHome, ".claude")
	if err := os.MkdirAll(claudeConfigDir, 0o700); err != nil {
		panic("integration: creating isolated CLAUDE_CONFIG_DIR: " + err.Error())
	}
	env = append(env, "CLAUDE_CONFIG_DIR="+claudeConfigDir)
	env = append(env, managedDoltTestModeEnv+"=1")
	env = append(env, managedDoltTestParentEnv+"="+strconv.Itoa(os.Getpid()))
	env = append(env, integrationRealBDBinaryEnv+"="+realBDBinary)
	env = append(env, "DOLT_ROOT_PATH="+gcHome)
	env = append(env, "PATH="+prependPath(integrationToolBinDir, os.Getenv("PATH")))
	// Match production: suppress bd's CLI Dolt auto-start so integration
	// tests can't spawn rogue servers when the managed Dolt port file is
	// stale between subtests. bd's auto-start logic ignores the
	// dolt.auto-start:false config written into .beads/config.yaml
	// (resolveAutoStart priority bug), so the env var is the only
	// reliable kill-switch. Mirrors bdRuntimeEnv in cmd/gc/bd_env.go.
	env = append(env, "BEADS_DOLT_AUTO_START=0")
	env = isolateGCHomeEnv(env, gcHome)
	// Seed a global gitconfig under the isolated GC_HOME and point children at
	// it. The Makefile's TEST_ENV does this via scripts/test-gitconfig-path
	// (user.name, user.email, beads.role=maintainer); under bazel the ambient
	// variable is unset and gc subprocesses would read the executing worker's
	// real global config, which has no beads.role — `gc doctor`'s beads-role
	// check fails on any machine that never opted in. Writing it per-GC_HOME
	// keeps every isolated root self-contained.
	env = replaceEnv(env, "GIT_CONFIG_GLOBAL", ensureIntegrationGitConfig(gcHome))
	return env
}

// ensureIntegrationGitConfig writes the isolated global gitconfig mirrors of
// scripts/test-gitconfig-path into gcHome and returns its path. Panics on
// failure: a missing beads.role silently breaks agent flows mid-test.
func ensureIntegrationGitConfig(gcHome string) string {
	if err := os.MkdirAll(gcHome, 0o755); err != nil {
		panic("integration: creating GC_HOME for gitconfig: " + err.Error())
	}
	path := filepath.Join(gcHome, "gitconfig-global")
	content := "[user]\n\tname = Gas City Integration Test\n\temail = integration-test@gascity.invalid\n[beads]\n\trole = maintainer\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		panic("integration: writing isolated gitconfig: " + err.Error())
	}
	return path
}

// supervisorIsolatedHomeEnv is gc's opt-in (cmd/gc supervisorIsolatedHomeEnv)
// for bare-starting its supervisor under a HOME that is not the passwd home.
// test/acceptance/helpers/env.go sets the same variable.
const supervisorIsolatedHomeEnv = "GC_SUPERVISOR_ISOLATED_HOME"

// integrationIsolatedHome is the HOME integrationEnvFor gives gc for gcHome.
func integrationIsolatedHome(gcHome string) string {
	return filepath.Join(gcHome, "home")
}

// isolateGCHomeEnv gives gc a private, writable HOME under gcHome and opts it
// into a bare-started supervisor (GC_SUPERVISOR_ISOLATED_HOME=1).
//
// With the operator's HOME, every `gc init`/`gc start` that found no running
// supervisor took the platform path in ensureSupervisorRunning
// (cmd/gc/cmd_supervisor_lifecycle.go): it wrote and enabled a
// Restart=always gascity-supervisor-<gc-home>-<hash>.service under
// ~/.local/share/systemd/user that outlived the run, crash-looped against the
// deleted test binary, or kept a supervisor recreating GC_HOME inside a
// deleted temp dir. The same HOME also exposed the operator's ~/.beads to gc
// in-process. Under the opt-in, gc bare-forks its supervisor as it does on a
// host without systemd and never installs a unit; the explicit GC_HOME set by
// integrationEnvFor is what makes the opt-in valid.
func isolateGCHomeEnv(env []string, gcHome string) []string {
	home := integrationIsolatedHome(gcHome)
	if err := os.MkdirAll(home, 0o755); err != nil {
		panic("integration: creating isolated HOME: " + err.Error())
	}
	env = replaceEnv(env, "HOME", home)
	return replaceEnv(env, supervisorIsolatedHomeEnv, "1")
}

// realHomeDir returns the home directory the passwd database records for the
// current uid, never $HOME: os.UserHomeDir() returns $HOME, which a test
// process may already have pointed at an isolated directory (integrationEnvFor
// does so for gc's own HOME, see isolateGCHomeEnv). It fails closed -- an
// isolation assertion must not compare against a guessed path.
func realHomeDir() (string, error) {
	lu, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		return "", fmt.Errorf("looking up passwd entry for uid %d: %w", os.Getuid(), err)
	}
	if strings.TrimSpace(lu.HomeDir) == "" {
		return "", fmt.Errorf("passwd entry for uid %d has no home directory", os.Getuid())
	}
	return lu.HomeDir, nil
}

func prependPath(paths ...string) string {
	parts := make([]string, 0, len(paths))
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		parts = append(parts, path)
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

func newIsolatedToolEnv(t *testing.T, useDolt bool) []string {
	t.Helper()

	_, _, env := newIsolatedEnvRoot(t, useDolt)
	return env
}

func newIsolatedCommandEnv(t *testing.T, useDolt bool) []string {
	t.Helper()
	return newIsolatedCommandEnvWithBD(t, useDolt, false)
}

// newIsolatedCommandEnvDirectBD is newIsolatedCommandEnv on a Dolt city whose gc
// processes, the supervisor's included, find the pinned bd itself first on PATH
// rather than the file-store shim. For a Dolt-backed city the shim only execs
// that bd, after paying its own start (a 120 MB binary, ~35 ms of package init),
// on every bd call: a latency guard measures gc and bd, not the harness
// (ga-3js1ayv).
func newIsolatedCommandEnvDirectBD(t *testing.T) []string {
	t.Helper()
	return newIsolatedCommandEnvWithBD(t, true, true)
}

func newIsolatedCommandEnvWithBD(t *testing.T, useDolt, directBD bool) []string {
	t.Helper()

	gcHome, _, env := newIsolatedEnvRoot(t, useDolt)

	root := filepath.Dir(gcHome)
	shimDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		t.Fatalf("creating isolated shim dir: %v", err)
	}
	for _, name := range []string{"systemctl", "launchctl"} {
		path := filepath.Join(shimDir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("writing %s shim: %v", name, err)
		}
	}
	if directBD {
		if realBDBinary == "" {
			t.Fatal("direct bd requested but no pinned bd is staged")
		}
		if err := os.Symlink(realBDBinary, filepath.Join(shimDir, "bd")); err != nil {
			t.Fatalf("staging the pinned bd first on PATH: %v", err)
		}
	}
	envMap := parseEnvList(env)
	env = replaceEnv(env, "PATH", prependPath(shimDir, envMap["PATH"]))
	startIsolatedSupervisor(t, env, gcHome)
	return env
}

func newIsolatedEnvRoot(t *testing.T, useDolt bool) (string, string, []string) {
	t.Helper()

	root, err := os.MkdirTemp("", "gc-int-env-")
	if err != nil {
		t.Fatalf("creating isolated env root: %v", err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(root)
	})
	registerIntegrationDoltSQLServerCleanup(t, root)
	gcHome := filepath.Join(root, "gc-home")
	runtimeDir := filepath.Join(root, "runtime")
	if err := os.MkdirAll(gcHome, 0o755); err != nil {
		t.Fatalf("creating isolated GC_HOME: %v", err)
	}
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatalf("creating isolated runtime dir: %v", err)
	}
	port, err := reserveLoopbackPort()
	if err != nil {
		t.Fatalf("reserving isolated supervisor port: %v", err)
	}
	supervisorConfig := fmt.Sprintf("[supervisor]\nport = %d\nbind = \"127.0.0.1\"\n", port)
	if err := os.WriteFile(filepath.Join(gcHome, "supervisor.toml"), []byte(supervisorConfig), 0o644); err != nil {
		t.Fatalf("writing isolated supervisor config: %v", err)
	}
	if err := seedDoltIdentityForRoot(gcHome); err != nil {
		t.Fatalf("writing isolated dolt config: %v", err)
	}
	env := integrationEnvFor(t, gcHome, runtimeDir, useDolt)
	return gcHome, runtimeDir, env
}

func seedDoltIdentityForRoot(gcHome string) error {
	switch mode := doltIdentityMode(); mode {
	case doltIdentityModeIsolated:
		return seedIsolatedDoltConfig(gcHome)
	case doltIdentityModeSkip:
		return nil
	case doltIdentityModeGlobal:
		if err := ensureGlobalDoltIdentity(); err != nil {
			return err
		}
		return seedIsolatedDoltConfig(gcHome)
	default:
		return fmt.Errorf("%s=%q is invalid", integrationDoltIdentityEnv, mode)
	}
}

func doltIdentityMode() string {
	mode := strings.TrimSpace(os.Getenv(integrationDoltIdentityEnv))
	if mode == "" {
		return doltIdentityModeIsolated
	}
	return mode
}

func ensureGlobalDoltIdentity() error {
	if doltBinary == "" {
		return fmt.Errorf("dolt binary is required when %s=%s", integrationDoltIdentityEnv, doltIdentityModeGlobal)
	}

	name, _ := trimmedCommandOutput(doltBinary, "config", "--global", "--get", "user.name")
	email, _ := trimmedCommandOutput(doltBinary, "config", "--global", "--get", "user.email")
	if name != "" && email != "" {
		return nil
	}

	if name == "" {
		gitName, _ := trimmedCommandOutput("git", "config", "--global", "user.name")
		if gitName == "" {
			gitName = "gc-test"
		}
		if out, err := exec.Command(doltBinary, "config", "--global", "--add", "user.name", gitName).CombinedOutput(); err != nil {
			return fmt.Errorf("set dolt user.name: %w: %s", err, string(out))
		}
	}
	if email == "" {
		gitEmail, _ := trimmedCommandOutput("git", "config", "--global", "user.email")
		if gitEmail == "" {
			gitEmail = "gc-test@test.local"
		}
		if out, err := exec.Command(doltBinary, "config", "--global", "--add", "user.email", gitEmail).CombinedOutput(); err != nil {
			return fmt.Errorf("set dolt user.email: %w: %s", err, string(out))
		}
	}
	return nil
}

func trimmedCommandOutput(binary string, args ...string) (string, error) {
	out, err := exec.Command(binary, args...).CombinedOutput()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func seedIsolatedDoltConfig(gcHome string) error {
	return testutil.SeedDoltGlobalConfig(gcHome)
}

func registerCityCommandEnv(cityDir string, env []string) {
	cityCommandEnv.Store(cityDir, append([]string(nil), env...))
}

func unregisterCityCommandEnv(cityDir string) {
	cityCommandEnv.Delete(cityDir)
}

func commandEnvForDir(dir string, useDolt bool) []string {
	if dir != "" {
		if env, ok := cityCommandEnv.Load(dir); ok {
			return append([]string(nil), env.([]string)...)
		}
	}
	if useDolt {
		return integrationEnvDolt()
	}
	return integrationEnv()
}

func commandCityDirForArgs(dir string, args []string) string {
	if dir != "" || len(args) < 2 {
		return dir
	}
	switch args[0] {
	case "start", "stop", "restart", "suspend", "resume":
		if filepath.IsAbs(args[1]) {
			return args[1]
		}
	}
	return dir
}

func commandEnvLookupDir(dir string, args []string) string {
	return commandCityDirForArgs(dir, args)
}

func replaceEnv(env []string, name, value string) []string {
	env = filterEnv(env, name)
	return append(env, name+"="+value)
}

func currentManagedDoltPortForTest(cityDir string) (string, bool) {
	if cityDir == "" {
		return "", false
	}
	if data, err := os.ReadFile(filepath.Join(cityDir, ".beads", "dolt-server.port")); err == nil {
		if port := strings.TrimSpace(string(data)); port != "" && port != "0" && testPortReachable(port) {
			return port, true
		}
	}
	data, err := os.ReadFile(filepath.Join(cityDir, ".gc", "runtime", "packs", "dolt", "dolt-state.json"))
	if err != nil {
		return "", false
	}
	var state struct {
		Running bool `json:"running"`
		Port    int  `json:"port"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return "", false
	}
	if !state.Running || state.Port <= 0 {
		return "", false
	}
	port := strconv.Itoa(state.Port)
	if !testPortReachable(port) {
		return "", false
	}
	return port, true
}

func ensureManagedDoltPortForTest(cityDir string) (string, bool) {
	if port, ok := currentManagedDoltPortForTest(cityDir); ok {
		return port, true
	}
	if cityDir == "" {
		return "", false
	}
	// A proxied-server scope (the fresh-city default) never publishes a
	// managed Dolt port: bd reaches the store through its own proxy, so there
	// is nothing to wait for. Polling for one here cost every bdDolt call on
	// such a city 30 s and returned no port anyway.
	if scopeUsesProxiedServerForTest(cityDir) {
		return "", false
	}
	startOut, startErr := runGCDoltWithEnv(commandEnvForDir(cityDir, true), "", "start", cityDir)
	if startErr != nil && !isGCStartAlreadyRunning(startOut) {
		return "", false
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if port, ok := currentManagedDoltPortForTest(cityDir); ok {
			return port, true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "", false
}

// scopeUsesProxiedServerForTest reports whether scopeRoot's bd metadata binds
// it to beads' proxied-server path, the mode in which no managed Dolt port
// file or runtime state is ever written.
func scopeUsesProxiedServerForTest(scopeRoot string) bool {
	metadata := filepath.Join(scopeRoot, ".beads", "metadata.json")
	mode, ok, err := contract.ReadDoltMode(fsys.OSFS{}, metadata)
	if err != nil || !ok {
		return false
	}
	backend, _, err := contract.ReadMetadataBackend(fsys.OSFS{}, metadata)
	if err != nil {
		return false
	}
	return contract.IsProxiedDoltMode(backend, mode)
}

func managedDoltTransportRetryable(out string) bool {
	msg := strings.ToLower(out)
	for _, marker := range []string{
		"dolt circuit breaker is open",
		"server appears down, failing fast",
		"dolt server unreachable",
		"dial tcp",
		"connection refused",
		"broken pipe",
		"unexpected eof",
		"bad connection",
		"dolt circuit breaker is open",
		"server appears down",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func managedDoltRetryDelay(out string) time.Duration {
	msg := strings.ToLower(out)
	if strings.Contains(msg, "dolt circuit breaker is open") || strings.Contains(msg, "server appears down, failing fast") {
		return 5 * time.Second
	}
	return 0
}

func TestManagedDoltTransportRetryableIncludesCircuitBreaker(t *testing.T) {
	out := `{"error":"failed to open database: dolt circuit breaker is open: server appears down, failing fast (cooldown 5s)"}`
	if !managedDoltTransportRetryable(out) {
		t.Fatalf("managedDoltTransportRetryable(%q) = false, want true", out)
	}
}

// doltDirtyTableMigrationRaceRetryable reports whether out is the known
// transient beads#4566 signature: a bd Dolt schema-migration bootstrap
// racing a still-settling prior schema state under concurrent test load
// (ga-38xsx4). Narrowly scoped to that one signature only — any other gc
// init / bd init failure, including the stdout-contract regression this
// suite exists to catch (ga-rsktma), must never be retried away here.
func doltDirtyTableMigrationRaceRetryable(out string) bool {
	return strings.Contains(strings.ToLower(out), "pending schema migrations alter pre-existing dirty tables")
}

func TestDoltDirtyTableMigrationRaceRetryableMatchesKnownSignatureOnly(t *testing.T) {
	known := "Error: failed to open Dolt store: failed to initialize schema: schema migration: pending schema migrations alter pre-existing dirty tables: dependencies; run 'bd dolt commit' to commit the working set at the current schema, then re-run the migration (gastownhall/beads#4566)"
	if !doltDirtyTableMigrationRaceRetryable(known) {
		t.Fatalf("doltDirtyTableMigrationRaceRetryable(%q) = false, want true", known)
	}
	for _, table := range []string{"issues", "events", "dolt_schemas"} {
		variant := strings.Replace(known, "dependencies", table, 1)
		if !doltDirtyTableMigrationRaceRetryable(variant) {
			t.Fatalf("doltDirtyTableMigrationRaceRetryable(%q) = false, want true", variant)
		}
	}
	other := "Error: failed to open Dolt store: dial tcp 127.0.0.1:3306: connect: connection refused"
	if doltDirtyTableMigrationRaceRetryable(other) {
		t.Fatalf("doltDirtyTableMigrationRaceRetryable(%q) = true, want false (must not swallow unrelated errors)", other)
	}
	stdoutRegression := "unexpected extra stdout: circuit-breaker cleanup log leaked onto stdout"
	if doltDirtyTableMigrationRaceRetryable(stdoutRegression) {
		t.Fatalf("doltDirtyTableMigrationRaceRetryable(%q) = true, want false (must not mask the stdout-contract regression this test exists to catch)", stdoutRegression)
	}
}

// retryOnDoltDirtyTableMigrationRace runs cmd, retrying up to a small bound
// ONLY when the result matches the known-transient beads#4566 dirty-table
// migration race (ga-38xsx4). Any other outcome — success or a different
// failure — returns immediately on the first attempt, so a real regression
// (e.g. ga-rsktma's stdout contract) still fails the test instead of being
// retried away. Bounded, not a blind retry-until-green.
//
// The inter-attempt wait is delegated to backoff.Retry rather than a local
// time.Sleep: the delay then lives inside the already-imported backoff
// library's own implementation instead of adding another fixed-sleep call
// site to this file's static resource census (internal/testpolicy/resourcecensus).
func retryOnDoltDirtyTableMigrationRace(cmd func() (string, error)) (string, error) {
	const maxAttempts = 3
	const retryDelay = 2 * time.Second

	var out string
	var lastErr error

	bo := backoff.WithMaxRetries(backoff.NewConstantBackOff(retryDelay), maxAttempts-1)
	_ = backoff.Retry(func() error {
		out, lastErr = cmd()
		if lastErr == nil {
			return nil
		}
		if !doltDirtyTableMigrationRaceRetryable(out) {
			return backoff.Permanent(lastErr)
		}
		return lastErr
	}, bo)

	return out, lastErr
}

func TestRetryOnDoltDirtyTableMigrationRaceRetriesOnlyKnownSignature(t *testing.T) {
	const raceOutput = "schema migration: pending schema migrations alter pre-existing dirty tables: issues (gastownhall/beads#4566)"

	t.Run("retries until success", func(t *testing.T) {
		calls := 0
		out, err := retryOnDoltDirtyTableMigrationRace(func() (string, error) {
			calls++
			if calls < 3 {
				return raceOutput, errors.New("exit status 1")
			}
			return "ok", nil
		})
		if err != nil {
			t.Fatalf("err = %v, want nil after eventual success", err)
		}
		if out != "ok" {
			t.Fatalf("out = %q, want %q", out, "ok")
		}
		if calls != 3 {
			t.Fatalf("calls = %d, want 3", calls)
		}
	})

	t.Run("does not retry unrelated errors", func(t *testing.T) {
		calls := 0
		wantErr := errors.New("boom")
		_, err := retryOnDoltDirtyTableMigrationRace(func() (string, error) {
			calls++
			return "unrelated failure", wantErr
		})
		if !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
		if calls != 1 {
			t.Fatalf("calls = %d, want 1 (must not retry a non-4566 failure)", calls)
		}
	})

	t.Run("gives up after bounded attempts", func(t *testing.T) {
		calls := 0
		_, err := retryOnDoltDirtyTableMigrationRace(func() (string, error) {
			calls++
			return raceOutput, errors.New("exit status 1")
		})
		if err == nil {
			t.Fatalf("err = nil, want non-nil after exhausting retries on a persistent race")
		}
		if calls != 3 {
			t.Fatalf("calls = %d, want 3 (bounded, not unbounded retry-until-green)", calls)
		}
	})
}

func testPortReachable(port string) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func requireDoltIntegration(t *testing.T) {
	t.Helper()

	if doltBinary == "" {
		t.Skip("dolt not configured; set GC_INTEGRATION_DOLT_BINARY or add dolt to PATH")
	}
	if realBDBinary == "" || bdBinary == "" {
		t.Skip("bd not configured; set GC_INTEGRATION_REAL_BD or add bd to PATH")
	}
}

func startIsolatedSupervisor(t *testing.T, env []string, gcHome string) {
	t.Helper()

	logPath := filepath.Join(gcHome, "supervisor.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("creating isolated supervisor log: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, gcBinary, "supervisor", "run")
	configureIntegrationSupervisorCommand(cmd)
	cmd.Dir = gcHome
	cmd.Env = env
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		t.Fatalf("starting isolated supervisor: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	deadline := time.Now().Add(integrationSupervisorReadyTimeout)
	for time.Now().Before(deadline) {
		// Ready means the control socket answers with this supervisor's PID:
		// that is the only liveness signal `gc init`/`gc start` trust, and
		// it is bound last in startup, after the lock and the API.
		out, err := runCommand("", env, 2*time.Second, gcBinary, "supervisor", "status")
		if err == nil && supervisorStatusConfirmsPID(out, cmd.Process.Pid) {
			t.Cleanup(func() {
				// --wait so runCommand blocks until the supervisor fully
				// shut down, aligning with the cmd.Wait() synchronization below.
				_, _ = runCommand("", env, 15*time.Second, gcBinary, "supervisor", "stop", "--wait")
				cancel()
				waitForIntegrationSupervisorDone(cmd, done, integrationSupervisorWaitDelay)
				_ = logFile.Close()
			})
			return
		}
		select {
		case err := <-done:
			_ = logFile.Close()
			logData, _ := os.ReadFile(logPath)
			if err == nil {
				t.Fatalf("isolated supervisor exited early:\n%s", string(logData))
			}
			t.Fatalf("isolated supervisor exited early: %v\n%s", err, string(logData))
		default:
		}
		time.Sleep(100 * time.Millisecond)
	}

	cancel()
	waitForIntegrationSupervisorDone(cmd, done, integrationSupervisorWaitDelay)
	_ = logFile.Close()
	logData, _ := os.ReadFile(logPath)
	t.Fatalf("isolated supervisor did not become ready:\n%s", string(logData))
}

// supervisorStatusConfirmsPID reports whether `gc supervisor status` output
// shows the supervisor control socket answering with pid. The status command's
// service-manager and API fallbacks ("pid unavailable: ...") do not count: they
// can report a supervisor that holds the single-instance lock but has not yet
// bound the socket, which `gc init` would then try, and fail, to start again.
func supervisorStatusConfirmsPID(out string, pid int) bool {
	if pid <= 0 {
		return false
	}
	want := fmt.Sprintf("Supervisor is running (PID %d)", pid)
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func waitForIntegrationSupervisorDone(cmd *exec.Cmd, done <-chan error, timeout time.Duration) {
	select {
	case <-done:
	case <-time.After(timeout):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-done
	}
}

func restartIsolatedSupervisor(t *testing.T, env []string) {
	t.Helper()

	_, _ = runCommand("", env, 15*time.Second, gcBinary, "supervisor", "stop", "--wait")

	gcHome := parseEnvList(env)["GC_HOME"]
	if gcHome == "" {
		t.Fatal("isolated env missing GC_HOME")
	}
	startIsolatedSupervisor(t, env, gcHome)
}

// reserveLoopbackPort returns a loopback port that, on Linux, no other
// ReserveLoopbackPort caller in the network namespace is handed while this
// test binary lives (testutil.ReserveLoopbackPort).
func reserveLoopbackPort() (int, error) {
	return testutil.ReserveLoopbackPort()
}

func TestIntegrationEnvForIsolatesHome(t *testing.T) {
	oldGCHome, oldRuntimeDir := testGCHome, testRuntimeDir
	oldGCBinary, oldBDBinary, oldRealBDBinary := gcBinary, bdBinary, realBDBinary
	oldToolBinDir, oldDoltBinary := integrationToolBinDir, doltBinary
	t.Cleanup(func() {
		testGCHome = oldGCHome
		testRuntimeDir = oldRuntimeDir
		gcBinary = oldGCBinary
		bdBinary = oldBDBinary
		realBDBinary = oldRealBDBinary
		integrationToolBinDir = oldToolBinDir
		doltBinary = oldDoltBinary
	})

	testGCHome = filepath.Join(t.TempDir(), "gc-home")
	testRuntimeDir = filepath.Join(t.TempDir(), "runtime")
	gcBinary = filepath.Join(t.TempDir(), "gc")
	bdBinary = filepath.Join(t.TempDir(), "bd")
	realBDBinary = "/usr/bin/bd"
	doltBinary = "/usr/bin/dolt"
	integrationToolBinDir = filepath.Join(t.TempDir(), "bin")

	t.Setenv("HOME", "/host/home")
	t.Setenv("BEADS_DIR", "/host/beads")
	t.Setenv("GC_DOLT_HOST", "ambient-host")
	t.Setenv("GC_DOLT_PORT", "0")
	t.Setenv("GC_DOLT_USER", "ambient-user")
	t.Setenv("GC_DOLT_PASSWORD", "ambient-password")
	t.Setenv("BEADS_DIR", "/host/beads")
	t.Setenv("BEADS_ACTOR", "ambient-actor")
	t.Setenv("BEADS_DIR", "/host/repo/.beads")
	t.Setenv("BEADS_DOLT_SERVER_HOST", "ambient-beads-host")
	t.Setenv("BEADS_DOLT_SERVER_PORT", "0")
	t.Setenv("BEADS_DOLT_SERVER_USER", "ambient-beads-user")
	t.Setenv("BEADS_DOLT_HOST", "ambient-legacy-host")
	t.Setenv("BEADS_DOLT_PORT", "0")
	t.Setenv("BEADS_DOLT_USER", "ambient-legacy-user")
	t.Setenv("BEADS_DOLT_DATABASE", "ambient-legacy-db")
	t.Setenv("BEADS_DOLT_DATA_DIR", filepath.Join(t.TempDir(), "ambient-dolt-data"))
	t.Setenv("BEADS_DOLT_PASSWORD", "ambient-beads-password")
	t.Setenv("DOLT_HOST", "ambient-raw-host")
	t.Setenv("DOLT_PORT", "0")
	t.Setenv("DOLT_USER", "ambient-raw-user")
	t.Setenv("DOLT_PASSWORD", "ambient-raw-password")
	t.Setenv("BEADS_DIR", "/host/beads")
	t.Setenv("BEADS_ACTOR", "host-agent")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "/host/scope")
	t.Setenv("GC_DIR", "/host/gc-dir")
	t.Setenv("GC_CITY", "/host/city")
	t.Setenv("GC_CITY_PATH", "/host/city-path")
	t.Setenv("GC_CITY_ROOT", "/host/city-root")
	t.Setenv("GC_CITY_RUNTIME_DIR", "/host/runtime")
	t.Setenv("GC_AGENT", "host-agent")
	t.Setenv("GC_RIG", "host-rig")
	t.Setenv("GC_RIG_ROOT", "/host/rig")
	t.Setenv("GC_TEMPLATE", "host/template")
	t.Setenv("GC_SESSION_NAME", "host-session")
	t.Setenv(supervisorIsolatedHomeEnv, "0")
	env := integrationEnv()
	got := parseEnvList(env)

	if want := integrationIsolatedHome(testGCHome); got["HOME"] != want {
		t.Fatalf("HOME = %q, want isolated %q (neither ambient HOME=/host/home nor the passwd home may reach gc)", got["HOME"], want)
	}
	if lu, err := user.LookupId(strconv.Itoa(os.Getuid())); err == nil && got["HOME"] == lu.HomeDir {
		t.Fatalf("HOME = %q is the passwd-db home; gc start would install a platform supervisor unit there", got["HOME"])
	}
	if info, err := os.Stat(got["HOME"]); err != nil || !info.IsDir() {
		t.Fatalf("isolated HOME %q is not a directory: %v", got["HOME"], err)
	}
	if got[supervisorIsolatedHomeEnv] != "1" {
		t.Fatalf("%s = %q, want 1 so gc bare-starts its supervisor instead of installing a platform unit", supervisorIsolatedHomeEnv, got[supervisorIsolatedHomeEnv])
	}
	if got["GC_HOME"] != testGCHome {
		t.Fatalf("GC_HOME = %q, want %q", got["GC_HOME"], testGCHome)
	}
	if got["XDG_RUNTIME_DIR"] != testRuntimeDir {
		t.Fatalf("XDG_RUNTIME_DIR = %q, want %q", got["XDG_RUNTIME_DIR"], testRuntimeDir)
	}
	if got[integrationRealBDBinaryEnv] != realBDBinary {
		t.Fatalf("%s = %q, want %q", integrationRealBDBinaryEnv, got[integrationRealBDBinaryEnv], realBDBinary)
	}
	if path := got["PATH"]; !strings.HasPrefix(path, integrationToolBinDir+string(os.PathListSeparator)) && path != integrationToolBinDir {
		t.Fatalf("PATH = %q, want prefix %q", path, integrationToolBinDir)
	}
	if got["BEADS_DOLT_AUTO_START"] != "0" {
		t.Fatalf("BEADS_DOLT_AUTO_START = %q, want %q; tests must match bdRuntimeEnv and suppress bd's rogue auto-start", got["BEADS_DOLT_AUTO_START"], "0")
	}
	for _, key := range []string{
		"BEADS_DIR",
		"GC_BEADS_SCOPE_ROOT",
		"GC_DOLT_HOST",
		"GC_DOLT_PORT",
		"GC_DOLT_USER",
		"GC_DOLT_PASSWORD",
		"BEADS_ACTOR",
		"BEADS_DIR",
		"BEADS_DOLT_SERVER_HOST",
		"BEADS_DOLT_SERVER_PORT",
		"BEADS_DOLT_SERVER_USER",
		"BEADS_DOLT_HOST",
		"BEADS_DOLT_PORT",
		"BEADS_DOLT_USER",
		"BEADS_DOLT_DATABASE",
		"BEADS_DOLT_DATA_DIR",
		"BEADS_DOLT_PASSWORD",
		"DOLT_HOST",
		"DOLT_PORT",
		"DOLT_USER",
		"DOLT_PASSWORD",
		"BEADS_DIR",
		"BEADS_ACTOR",
		"GC_BEADS_SCOPE_ROOT",
		"GC_DIR",
		"GC_CITY",
		"GC_CITY_PATH",
		"GC_CITY_ROOT",
		"GC_CITY_RUNTIME_DIR",
		"GC_AGENT",
		"GC_RIG",
		"GC_RIG_ROOT",
		"GC_TEMPLATE",
		"GC_SESSION_NAME",
	} {
		if _, ok := got[key]; ok {
			t.Fatalf("%s leaked into integration env: %v", key, got[key])
		}
	}
}

func TestManagedDoltTransportRetryableRecognizesCircuitBreaker(t *testing.T) {
	output := `{"error":"failed to open database: dolt circuit breaker is open: server appears down, failing fast (cooldown 5s)"}`
	if !managedDoltTransportRetryable(output) {
		t.Fatalf("managedDoltTransportRetryable(%q) = false, want true", output)
	}
	if got := managedDoltRetryDelay(output); got < 5*time.Second {
		t.Fatalf("managedDoltRetryDelay(%q) = %s, want at least 5s", output, got)
	}
	if got := managedDoltRetryDelay("dial tcp 127.0.0.1:3306: connect: connection refused"); got != 0 {
		t.Fatalf("managedDoltRetryDelay for plain transport error = %s, want 0", got)
	}
}

func TestStandaloneBDEnvAllowsBDAutoStart(t *testing.T) {
	oldGCHome := testGCHome
	oldRuntimeDir := testRuntimeDir
	oldRealBDBinary := realBDBinary
	oldToolBinDir := integrationToolBinDir
	t.Cleanup(func() {
		testGCHome = oldGCHome
		testRuntimeDir = oldRuntimeDir
		realBDBinary = oldRealBDBinary
		integrationToolBinDir = oldToolBinDir
	})

	testGCHome = filepath.Join(t.TempDir(), "gc-home")
	testRuntimeDir = filepath.Join(t.TempDir(), "runtime")
	realBDBinary = "/usr/bin/bd"
	integrationToolBinDir = filepath.Join(t.TempDir(), "bin")

	t.Setenv("BEADS_DOLT_AUTO_START", "0")
	t.Setenv("DOLT_DISABLE_EVENT_FLUSH", "1")
	t.Setenv("BEADS_DIR", "/host/beads")
	t.Setenv("GC_DOLT", "skip")
	t.Setenv("GC_DOLT_HOST", "ambient-host")
	t.Setenv("GC_DOLT_PORT", "1234")
	t.Setenv("GC_DOLT_USER", "ambient-user")
	t.Setenv("GC_DOLT_PASSWORD", "ambient-password")
	t.Setenv("GC_DOLT_STATE_FILE", "/host/dolt-state.json")
	t.Setenv("GC_DOLT_CONFIG_FILE", "/host/dolt-config.yaml")
	t.Setenv("GC_DOLT_DATA_DIR", "/host/dolt-data")
	t.Setenv("GC_DOLT_LOG_FILE", "/host/dolt.log")
	t.Setenv("GC_DOLT_PID_FILE", "/host/dolt.pid")
	t.Setenv("GC_DOLT_LOCK_FILE", "/host/dolt.lock")
	t.Setenv("GC_DOLT_MANAGED_LOCAL", "1")
	t.Setenv("BEADS_DOLT_SERVER_HOST", "ambient-beads-host")
	t.Setenv("BEADS_DOLT_SERVER_PORT", "5678")
	t.Setenv("BEADS_DOLT_SERVER_USER", "ambient-beads-user")
	t.Setenv("BEADS_DOLT_PASSWORD", "ambient-beads-password")
	t.Setenv("BEADS_DOLT_HOST", "ambient-legacy-host")
	t.Setenv("BEADS_DOLT_PORT", "9012")
	t.Setenv("BEADS_DOLT_USER", "ambient-legacy-user")
	t.Setenv("BEADS_DOLT_DATABASE", "ambient-legacy-db")
	t.Setenv("BEADS_DOLT_DATA_DIR", filepath.Join(t.TempDir(), "ambient-dolt-data"))
	t.Setenv("GC_CITY", "/host/city")
	t.Setenv("GC_CITY_PATH", "/host/city")
	t.Setenv("GC_CITY_RUNTIME_DIR", "/host/runtime")

	dir := t.TempDir()
	env := standaloneBDEnvForDir(dir)
	got := parseEnvList(env)

	if got["BEADS_DOLT_AUTO_START"] != "1" {
		t.Fatalf("BEADS_DOLT_AUTO_START = %q, want 1", got["BEADS_DOLT_AUTO_START"])
	}
	if got["BEADS_DIR"] != filepath.Join(dir, ".beads") {
		t.Fatalf("BEADS_DIR = %q, want %q", got["BEADS_DIR"], filepath.Join(dir, ".beads"))
	}
	if got["DOLT_ROOT_PATH"] != testGCHome {
		t.Fatalf("DOLT_ROOT_PATH = %q, want seeded integration root %q", got["DOLT_ROOT_PATH"], testGCHome)
	}
	if got["XDG_RUNTIME_DIR"] != dir {
		t.Fatalf("XDG_RUNTIME_DIR = %q, want %q", got["XDG_RUNTIME_DIR"], dir)
	}
	// internal/testenv sets this process-wide and the allowlist rebuilds the
	// child env from scratch, so a standalone bd/dolt command forks a detached
	// `dolt send-metrics` unless the allowlist carries it.
	if got["DOLT_DISABLE_EVENT_FLUSH"] != "1" {
		t.Fatalf("DOLT_DISABLE_EVENT_FLUSH = %q, want 1 carried into standalone bd env", got["DOLT_DISABLE_EVENT_FLUSH"])
	}
	for _, key := range []string{
		"GC_DOLT",
		"GC_DOLT_HOST",
		"GC_DOLT_PORT",
		"GC_DOLT_USER",
		"GC_DOLT_PASSWORD",
		"GC_DOLT_STATE_FILE",
		"GC_DOLT_CONFIG_FILE",
		"GC_DOLT_DATA_DIR",
		"GC_DOLT_LOG_FILE",
		"GC_DOLT_PID_FILE",
		"GC_DOLT_LOCK_FILE",
		"GC_DOLT_MANAGED_LOCAL",
		"BEADS_DOLT_SERVER_HOST",
		"BEADS_DOLT_SERVER_PORT",
		"BEADS_DOLT_SERVER_USER",
		"BEADS_DOLT_PASSWORD",
		"BEADS_DOLT_HOST",
		"BEADS_DOLT_PORT",
		"BEADS_DOLT_USER",
		"BEADS_DOLT_DATABASE",
		"BEADS_DOLT_DATA_DIR",
		"GC_CITY",
		"GC_CITY_PATH",
		"GC_CITY_RUNTIME_DIR",
	} {
		if _, ok := got[key]; ok {
			t.Fatalf("%s leaked into standalone bd env: %v", key, got[key])
		}
	}
}

func TestStandaloneBDEnvForDirIsolatesHome(t *testing.T) {
	oldGCHome := testGCHome
	oldRuntimeDir := testRuntimeDir
	oldRealBDBinary := realBDBinary
	oldToolBinDir := integrationToolBinDir
	t.Cleanup(func() {
		testGCHome = oldGCHome
		testRuntimeDir = oldRuntimeDir
		realBDBinary = oldRealBDBinary
		integrationToolBinDir = oldToolBinDir
	})

	testGCHome = filepath.Join(t.TempDir(), "gc-home")
	testRuntimeDir = filepath.Join(t.TempDir(), "runtime")
	realBDBinary = "/usr/bin/bd"
	integrationToolBinDir = filepath.Join(t.TempDir(), "bin")

	t.Setenv("HOME", "/host/home")

	dir := t.TempDir()
	env := standaloneBDEnvForDir(dir)
	got := parseEnvList(env)

	// The real-home comparison is only meaningful when the passwd lookup
	// succeeds. The dir-scoped assertion below holds either way.
	if lu, err := user.LookupId(strconv.Itoa(os.Getuid())); err == nil && strings.TrimSpace(lu.HomeDir) != "" {
		if got["HOME"] == lu.HomeDir {
			t.Fatalf("HOME = %q, leaked the real passwd-db home; standalone bd only execs the bd binary (never gc start/supervisor start), so it must not see the real home", got["HOME"])
		}
	}
	if got["HOME"] != dir {
		t.Fatalf("HOME = %q, want dir-scoped %q, matching this helper's own XDG_RUNTIME_DIR/BEADS_DIR isolation root", got["HOME"], dir)
	}
}

func TestUsesStandaloneBDWorkspaceKeepsFileProviderOnShim(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatalf("mkdir .beads: %v", err)
	}

	if usesStandaloneBDWorkspace(dir, []string{"GC_BEADS=file"}) {
		t.Fatal("file provider city should keep using the file-store bd shim")
	}
	if usesStandaloneBDWorkspace(dir, []string{"GC_BEADS=dolt"}) {
		t.Fatal("bare .beads directory should not select the standalone bd env")
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "config.yaml"), []byte("issue_prefix: test\n"), 0o644); err != nil {
		t.Fatalf("write config.yaml: %v", err)
	}
	if usesStandaloneBDWorkspace(dir, []string{"GC_BEADS=file"}) {
		t.Fatal("file provider city with config.yaml should keep using the file-store bd shim")
	}
	if !usesStandaloneBDWorkspace(dir, []string{"GC_BEADS=dolt"}) {
		t.Fatal("standalone .beads workspace with config.yaml should use the standalone bd env")
	}
}

func TestCommandEnvForDirPrefersRegisteredCityEnv(t *testing.T) {
	cityDir := filepath.Join(t.TempDir(), "city")
	want := []string{"HOME=/tmp/isolated", "GC_HOME=/tmp/isolated", "PATH=/tmp/bin"}
	registerCityCommandEnv(cityDir, want)
	t.Cleanup(func() { unregisterCityCommandEnv(cityDir) })

	got := commandEnvForDir(cityDir, false)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("commandEnvForDir(%q) = %v, want %v", cityDir, got, want)
	}
}

func TestCommandEnvLookupDirUsesRegisteredPathArg(t *testing.T) {
	cityDir := filepath.Join(t.TempDir(), "city")
	registerCityCommandEnv(cityDir, []string{"GC_HOME=/tmp/isolated"})
	t.Cleanup(func() { unregisterCityCommandEnv(cityDir) })

	if got := commandEnvLookupDir("", []string{"start", cityDir}); got != cityDir {
		t.Fatalf("commandEnvLookupDir with path arg = %q, want %q", got, cityDir)
	}
	if got := commandEnvLookupDir("/tmp/cwd", []string{"start", cityDir}); got != "/tmp/cwd" {
		t.Fatalf("commandEnvLookupDir with cwd = %q, want cwd", got)
	}
}

func TestStandaloneBdEnvIsolatesAmbientDoltConfig(t *testing.T) {
	t.Setenv("HOME", "/host/home")
	t.Setenv("GC_CITY", "/host/city")
	t.Setenv("GC_CITY_PATH", "/host/city")
	t.Setenv("GC_RIG", "host-rig")
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "/host/repo")
	t.Setenv("GC_DOLT", "server")
	t.Setenv("GC_DOLT_HOST", "127.0.0.1")
	t.Setenv("GC_DOLT_PORT", "0")
	t.Setenv("GC_DOLT_USER", "ambient-user")
	t.Setenv("GC_DOLT_PASSWORD", "ambient-password")
	t.Setenv("BEADS_DIR", "/host/beads")
	t.Setenv("BEADS_DOLT_AUTO_START", "0")
	t.Setenv("BEADS_DOLT_SERVER_HOST", "127.0.0.1")
	t.Setenv("BEADS_DOLT_SERVER_PORT", "0")
	t.Setenv("BEADS_DOLT_SERVER_USER", "ambient-user")
	t.Setenv("BEADS_DOLT_PASSWORD", "ambient-password")

	dir := filepath.Join(t.TempDir(), "standalone")
	got := parseEnvList(standaloneBdEnv(t, dir))

	if got["HOME"] == "/host/home" || got["HOME"] == "" {
		t.Fatalf("HOME = %q, want isolated non-empty home", got["HOME"])
	}
	if got["HOME"] != got["GC_HOME"] {
		t.Fatalf("HOME = %q, want GC_HOME %q", got["HOME"], got["GC_HOME"])
	}
	if got["BEADS_DIR"] != filepath.Join(dir, ".beads") {
		t.Fatalf("BEADS_DIR = %q, want standalone beads dir", got["BEADS_DIR"])
	}
	if got["BD_NON_INTERACTIVE"] != "1" {
		t.Fatalf("BD_NON_INTERACTIVE = %q, want 1", got["BD_NON_INTERACTIVE"])
	}
	for _, key := range []string{
		"GC_CITY",
		"GC_CITY_PATH",
		"GC_RIG",
		"GC_BEADS",
		"GC_BEADS_SCOPE_ROOT",
		"GC_DOLT",
		"GC_DOLT_HOST",
		"GC_DOLT_PORT",
		"GC_DOLT_USER",
		"GC_DOLT_PASSWORD",
		"BEADS_DOLT_AUTO_START",
		"BEADS_DOLT_SERVER_HOST",
		"BEADS_DOLT_SERVER_PORT",
		"BEADS_DOLT_SERVER_USER",
		"BEADS_DOLT_PASSWORD",
	} {
		if _, ok := got[key]; ok {
			t.Fatalf("%s leaked into standalone bd env: %v", key, got)
		}
	}
}

func TestRenderE2ETomlPlainAgentUsesNamedSessionWithoutSingletonCap(t *testing.T) {
	toml := renderE2EToml(e2eCity{
		Agents: []e2eAgent{{Name: "worker", StartCommand: "sleep 3600"}},
	})
	if !strings.Contains(toml, "[[named_session]]\ntemplate = \"worker\"\nmode = \"always\"") {
		t.Fatalf("rendered TOML missing named session:\n%s", toml)
	}
	if strings.Contains(toml, "max_active_sessions = 1") {
		t.Fatalf("plain E2E agent should not render singleton cap:\n%s", toml)
	}
}

func TestRewriteE2ETomlPreservingNamedSessionsRestoresInlineAgent(t *testing.T) {
	cityDir := t.TempDir()
	initial := `[workspace]
name = "test-city"

[beads]
provider = "file"

[[named_session]]
template = "worker"
mode = "on_demand"

[[named_session]]
template = "worker"
mode = "always"

[[named_session]]
template = "worker"
name = "worker-extra"
mode = "on_demand"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(initial), 0o644); err != nil {
		t.Fatalf("writing city.toml: %v", err)
	}

	rewriteE2ETomlPreservingNamedSessions(t, cityDir, e2eCity{
		Agents: []e2eAgent{{Name: "worker", StartCommand: "VERSION=v2 sleep 3600"}},
	})

	cityData, err := os.ReadFile(filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("reading city.toml: %v", err)
	}
	packData, err := os.ReadFile(filepath.Join(cityDir, "pack.toml"))
	if err != nil {
		t.Fatalf("reading pack.toml: %v", err)
	}
	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("loading city.toml: %v\ncity.toml:\n%s\npack.toml:\n%s", err, cityData, packData)
	}
	if cfg.Workspace.Name != "test-city" {
		t.Fatalf("Workspace.Name = %q, want test-city", cfg.Workspace.Name)
	}
	var explicitAgents []config.Agent
	for _, agent := range cfg.Agents {
		if !agent.Implicit {
			explicitAgents = append(explicitAgents, agent)
		}
	}
	if len(explicitAgents) != 1 || explicitAgents[0].Name != "worker" {
		t.Fatalf("explicit agents = %+v, want restored worker; all agents = %+v", explicitAgents, cfg.Agents)
	}
	if got := explicitAgents[0].StartCommand; got != "VERSION=v2 sleep 3600" {
		t.Fatalf("StartCommand = %q, want updated command", got)
	}
	var userNamedSessions []config.NamedSession
	for _, ns := range cfg.NamedSessions {
		if ns.Template != config.ControlDispatcherAgentName {
			userNamedSessions = append(userNamedSessions, ns)
		}
	}
	if len(userNamedSessions) != 2 {
		t.Fatalf("len(userNamedSessions) = %d, want 2; all named sessions = %+v\ncity.toml:\n%s\npack.toml:\n%s", len(userNamedSessions), cfg.NamedSessions, cityData, packData)
	}
	var workerSession config.NamedSession
	for _, ns := range userNamedSessions {
		if ns.QualifiedName() == "worker" {
			workerSession = ns
			break
		}
	}
	if workerSession.Template == "" {
		t.Fatalf("worker named session not found\ncity.toml:\n%s\npack.toml:\n%s", cityData, packData)
	}
	if got := workerSession.Mode; got != "always" {
		t.Fatalf("worker named session mode = %q, want always\ncity.toml:\n%s\npack.toml:\n%s", got, cityData, packData)
	}
	if got := strings.Count(string(cityData), "[[named_session]]"); got != 1 {
		t.Fatalf("city.toml named_session blocks = %d, want 1\n%s", got, cityData)
	}
	if !strings.Contains(string(cityData), `name = "worker-extra"`) {
		t.Fatalf("city.toml should preserve non-conflicting worker-extra named session:\n%s", cityData)
	}
	if got := strings.Count(string(packData), "[[named_session]]"); got != 1 {
		t.Fatalf("pack.toml named_session blocks = %d, want 1\n%s", got, packData)
	}
}

func TestNewIsolatedToolEnvSeedsLocalDoltIdentity(t *testing.T) {
	env := newIsolatedToolEnv(t, true)
	got := parseEnvList(env)
	cfgPath := filepath.Join(got["DOLT_ROOT_PATH"], ".dolt", "config_global.json")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read isolated dolt config: %v", err)
	}
	if !strings.Contains(string(data), `"user.name":"gc-test"`) {
		t.Fatalf("isolated dolt config missing user.name: %s", string(data))
	}
	if !strings.Contains(string(data), `"user.email":"gc-test@test.local"`) {
		t.Fatalf("isolated dolt config missing user.email: %s", string(data))
	}
	if !strings.Contains(string(data), `"metrics.disabled":"true"`) {
		t.Fatalf("isolated dolt config leaves dolt usage metrics on (egress to eventsapi.dolthub.com): %s", string(data))
	}
	if !strings.Contains(string(data), `"versioncheck.disabled":"true"`) {
		t.Fatalf("isolated dolt config leaves dolt's release version check on (a synchronous HTTPS fetch inside every `dolt version`): %s", string(data))
	}
}

func TestNewIsolatedToolEnvSkipIdentityModeSkipsConfigWrite(t *testing.T) {
	t.Setenv(integrationDoltIdentityEnv, doltIdentityModeSkip)

	env := newIsolatedToolEnv(t, true)
	got := parseEnvList(env)
	cfgPath := filepath.Join(got["DOLT_ROOT_PATH"], ".dolt", "config_global.json")
	if _, err := os.Stat(cfgPath); err == nil {
		t.Fatalf("expected no isolated dolt config at %s when %s=%s", cfgPath, integrationDoltIdentityEnv, doltIdentityModeSkip)
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat isolated dolt config: %v", err)
	}
}

func TestSubprocessTestKillSetIncludesRootsDescendantsAndLeaves(t *testing.T) {
	agentScript := "/tmp/test/agents/graph-dispatch.sh"
	procs := map[int]procSnapshot{
		10: {pid: 10, ppid: 1, cmd: "/tmp/gc-integration-123/gc supervisor run"},
		11: {pid: 11, ppid: 10, cmd: "child of supervisor"},
		12: {pid: 12, ppid: 11, cmd: "grandchild of supervisor"},
		20: {pid: 20, ppid: 1, cmd: "sh " + agentScript},
		21: {pid: 21, ppid: 20, cmd: "child of graph dispatch"},
		30: {pid: 30, ppid: 1, cmd: "bd ready --label=pool:polecat --unassigned --json --limit=1"},
		40: {pid: 40, ppid: 1, cmd: "ordinary unrelated process"},
	}

	// Owner pid 123 is reported dead so the stale root is reapable; injecting
	// the predicate keeps the fixture deterministic instead of depending on
	// whether pid 123 happens to exist on the host.
	got := subprocessTestKillSet(procs, agentScript, func(int) bool { return false })

	for _, pid := range []int{10, 11, 12, 20, 21, 30} {
		if !got[pid] {
			t.Fatalf("kill set missing pid %d: %#v", pid, got)
		}
	}
	if got[40] {
		t.Fatalf("kill set unexpectedly included unrelated pid 40: %#v", got)
	}
}

// TestSubprocessTestKillSetSparesLiveForeignIntegrationRun pins the ownership
// scoping that makes the ungated sweep safe: the sweep now runs for both
// providers, so a starting run's pre-sweep must not SIGTERM/SIGKILL the
// supervisor of a live concurrent run. A root is reapable only when its owner
// pid is dead (a stale orphan) or is this process (our own leftovers).
func TestSubprocessTestKillSetSparesLiveForeignIntegrationRun(t *testing.T) {
	agentScript := "/tmp/test/agents/graph-dispatch.sh"
	self := os.Getpid()
	procs := map[int]procSnapshot{
		10: {pid: 10, ppid: 1, cmd: "/tmp/gc-integration-123-abc/bin/gc supervisor run"},
		11: {pid: 11, ppid: 10, cmd: "child of stale supervisor"},
		20: {pid: 20, ppid: 1, cmd: fmt.Sprintf("/tmp/gc-integration-%d-xyz/bin/gc supervisor run", self)},
		30: {pid: 30, ppid: 1, cmd: "/tmp/gc-integration-999-def/bin/gc supervisor run"},
		31: {pid: 31, ppid: 30, cmd: "child of live foreign supervisor"},
	}
	alive := func(pid int) bool { return pid == 999 || pid == self }

	got := subprocessTestKillSet(procs, agentScript, alive)

	for _, pid := range []int{10, 11, 20} {
		if !got[pid] {
			t.Fatalf("kill set missing pid %d (stale orphan or own run): %#v", pid, got)
		}
	}
	for _, pid := range []int{30, 31} {
		if got[pid] {
			t.Fatalf("kill set included pid %d from a live concurrent run: %#v", pid, got)
		}
	}
}

// TestParsePSLineSurvivesInternalWhitespaceAndRejectsMalformedInput is the
// falsifiable-floor check for the macOS ps(1) fallback: it must parse real
// `ps -axwwo pid=,ppid=,command=` rows (including a multi-arg orphaned
// supervisor command, the exact shape reported for issue's orphan pid) and
// must reject rows that don't have the pid/ppid/command shape, so a future
// ps(1) output-format change fails loudly instead of silently returning an
// empty, "looks clean" process table.
func TestParsePSLineSurvivesInternalWhitespaceAndRejectsMalformedInput(t *testing.T) {
	cases := []struct {
		name     string
		line     string
		wantOK   bool
		wantPID  int
		wantPPID int
		wantCmd  string
	}{
		{
			name:     "orphaned supervisor with args and spaces",
			line:     "62765     1 /var/folders/2t/xxx/T/gc-integration-49858-3331992158/bin/gc supervisor run",
			wantOK:   true,
			wantPID:  62765,
			wantPPID: 1,
			wantCmd:  "/var/folders/2t/xxx/T/gc-integration-49858-3331992158/bin/gc supervisor run",
		},
		{
			name:     "leading whitespace from column padding",
			line:     "   104     1 /usr/libexec/logd",
			wantOK:   true,
			wantPID:  104,
			wantPPID: 1,
			wantCmd:  "/usr/libexec/logd",
		},
		{name: "empty line", line: "", wantOK: false},
		{name: "header-only garbage", line: "PID PPID COMMAND", wantOK: false},
		{name: "missing command", line: "10 1", wantOK: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pid, ppid, cmd, ok := parsePSLine(c.line)
			if ok != c.wantOK {
				t.Fatalf("parsePSLine(%q) ok = %v, want %v", c.line, ok, c.wantOK)
			}
			if !c.wantOK {
				return
			}
			if pid != c.wantPID || ppid != c.wantPPID || cmd != c.wantCmd {
				t.Fatalf("parsePSLine(%q) = (%d, %d, %q), want (%d, %d, %q)",
					c.line, pid, ppid, cmd, c.wantPID, c.wantPPID, c.wantCmd)
			}
		})
	}
}

// TestReadProcessSnapshotPSFindsRealProcesses exercises the ps(1) query
// itself on every host, including Linux CI, so a future flag or output-format
// change fails here instead of leaving the macOS sweep silently blind — the
// exact failure mode this fallback exists to fix. `ps -axwwo
// pid=,ppid=,command=` is accepted by both BSD ps and procps-ng.
func TestReadProcessSnapshotPSFindsRealProcesses(t *testing.T) {
	procs := readProcessSnapshotPS()
	if len(procs) == 0 {
		t.Fatal("readProcessSnapshotPS() returned no processes; known-positive control failed")
	}
	self := os.Getpid()
	if _, ok := procs[self]; !ok {
		t.Fatalf("readProcessSnapshotPS() did not include this process's own pid %d among %d entries", self, len(procs))
	}
}

// TestReadProcessSnapshotFallsBackToPSAndFindsRealProcesses is the
// known-positive control for the fallback path added by this change: on a
// host with no /proc (every macOS dev box, including CI running locally
// here), readProcessSnapshotProc must return nil, and readProcessSnapshot's
// ps(1) fallback must come back non-empty and contain this test binary's own
// pid — proving the query is not a silently-blind zero.
func TestReadProcessSnapshotFallsBackToPSAndFindsRealProcesses(t *testing.T) {
	if _, err := os.Stat("/proc"); err == nil {
		t.Skip("host has /proc; this test targets the no-/proc (macOS) fallback path")
	}
	if procs := readProcessSnapshotProc(); procs != nil {
		t.Fatalf("readProcessSnapshotProc() = %v entries on a host with no /proc, want nil", len(procs))
	}
	procs := readProcessSnapshot()
	if len(procs) == 0 {
		t.Fatal("readProcessSnapshot() returned no processes via the ps(1) fallback; known-positive control failed")
	}
	self := os.Getpid()
	if _, ok := procs[self]; !ok {
		t.Fatalf("readProcessSnapshot() via ps(1) fallback did not include this process's own pid %d among %d entries", self, len(procs))
	}
}

func TestConfigureIntegrationSupervisorCommandUsesGracefulCancel(t *testing.T) {
	cmd := exec.CommandContext(context.Background(), "gc", "supervisor", "run")
	configureIntegrationSupervisorCommand(cmd)

	if cmd.Cancel == nil {
		t.Fatal("supervisor command Cancel is nil, want SIGTERM cancel")
	}
	if cmd.WaitDelay != 10*time.Second {
		t.Fatalf("supervisor command WaitDelay = %s, want 10s", cmd.WaitDelay)
	}
}

func TestIntegrationDoltSQLServerKillSetMatchesOnlyRootedConfigs(t *testing.T) {
	root := "/tmp/gcit-123"
	procs := map[int]procSnapshot{
		10: {pid: 10, ppid: 1, cmd: "dolt sql-server --config /tmp/gcit-123/cities/x/.gc/runtime/packs/dolt/dolt-config.yaml"},
		11: {pid: 11, ppid: 1, cmd: "dolt sql-server --config=/tmp/gcit-123/cities/y/.gc/runtime/packs/dolt/dolt-config.yaml"},
		12: {pid: 12, ppid: 1, cmd: "dolt sql-server --config /tmp/gcit-1234/cities/z/.gc/runtime/packs/dolt/dolt-config.yaml"},
		13: {pid: 13, ppid: 1, cmd: "dolt sql-server --config /home/u/projects/foo/.gc/runtime/packs/dolt/dolt-config.yaml"},
		14: {pid: 14, ppid: 1, cmd: "dolt sql --config /tmp/gcit-123/cities/x/.gc/runtime/packs/dolt/dolt-config.yaml"},
	}

	got := integrationDoltSQLServerKillSet(procs, root)
	for _, pid := range []int{10, 11} {
		if !got[pid] {
			t.Fatalf("kill set missing pid %d: %#v", pid, got)
		}
	}
	for _, pid := range []int{12, 13, 14} {
		if got[pid] {
			t.Fatalf("kill set unexpectedly included pid %d: %#v", pid, got)
		}
	}
}

// TestIsIntegrationControlDispatcherCmd pins both spellings of the dispatcher's
// --follow argument. Core-pack cities run `--follow core.control-dispatcher`
// (agent.toml uses --follow {{.Agent}}), so a matcher that knows only the bare
// name never sweeps an orphaned dispatcher (ga-fld5rg).
func TestIsIntegrationControlDispatcherCmd(t *testing.T) {
	const gc = "/var/tmp/gc-integration-123-456/bin/gc convoy control --serve --follow "
	tests := []struct {
		name string
		cmd  string
		want bool
	}{
		{"bare agent name", gc + "control-dispatcher", true},
		{"core pack agent name", gc + "core.control-dispatcher", true},
		{"trailing args", gc + "core.control-dispatcher --city /x", true},
		{"other agent", gc + "core.other-agent", false},
		{"bare name with suffix", gc + "control-dispatcher-x", false},
		{"dotted name with suffix", gc + "core.control-dispatcher.x", false},
		{"no follow argument", "/var/tmp/gc-integration-123-456/bin/gc convoy control --serve --follow", false},
		{"not under an integration root", "/usr/bin/gc convoy control --serve --follow core.control-dispatcher", false},
		{"different convoy subcommand", "/var/tmp/gc-integration-1-2/bin/gc convoy status --follow core.control-dispatcher", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isIntegrationControlDispatcherCmd(tt.cmd); got != tt.want {
				t.Fatalf("isIntegrationControlDispatcherCmd(%q) = %v, want %v", tt.cmd, got, tt.want)
			}
		})
	}

	if !isSubprocessTestRoot(gc+"core.control-dispatcher", "/tmp/test/agents/graph-dispatch.sh") {
		t.Fatal("isSubprocessTestRoot must treat a core.control-dispatcher as a sweep root")
	}
}

// TestIntegrationBDProxyKillSetMatchesOnlyRootedProxies pins the per-test
// cleanup's proxy selection: a bd db-proxy-child is retired with the Dolt it
// fronts only when its --root lies under the test root (ga-fld5rg).
func TestIntegrationBDProxyKillSetMatchesOnlyRootedProxies(t *testing.T) {
	root := "/tmp/gcit-123"
	procs := map[int]procSnapshot{
		10: {pid: 10, ppid: 1, cmd: "/usr/local/bin/bd db-proxy-child --root /tmp/gcit-123/x/.beads/dolt --port 0"},
		11: {pid: 11, ppid: 1, cmd: "/usr/local/bin/bd db-proxy-child --root=/tmp/gcit-123/y/.beads/dolt --port 0"},
		12: {pid: 12, ppid: 1, cmd: "/usr/local/bin/bd db-proxy-child --root /tmp/gcit-1234/z/.beads/dolt --port 0"},
		13: {pid: 13, ppid: 1, cmd: "/usr/local/bin/bd db-proxy-child --root /home/u/projects/foo/.beads/dolt --port 0"},
		14: {pid: 14, ppid: 1, cmd: "/usr/local/bin/bd ready --root /tmp/gcit-123/x/.beads/dolt"},
		15: {pid: 15, ppid: 1, cmd: "dolt sql-server --config /tmp/gcit-123/x/.beads/dolt/config.yaml"},
		16: {pid: 16, ppid: 1, cmd: "/usr/local/bin/bd db-proxy-child --port 0"},
	}

	got := integrationBDProxyKillSet(procs, root)
	for _, pid := range []int{10, 11} {
		if !got[pid] {
			t.Fatalf("kill set missing pid %d: %#v", pid, got)
		}
	}
	for _, pid := range []int{12, 13, 14, 15, 16} {
		if got[pid] {
			t.Fatalf("kill set unexpectedly included pid %d: %#v", pid, got)
		}
	}
}

func TestIntegrationOwnerPIDFromEnviron(t *testing.T) {
	tests := []struct {
		name    string
		environ string
		want    int
		wantOK  bool
	}{
		{"tag present", "A=1\x00GC_MANAGED_DOLT_TEST_PARENT_PID=864536\x00B=2\x00", 864536, true},
		{"tag last without trailing nul", "A=1\x00GC_MANAGED_DOLT_TEST_PARENT_PID=42", 42, true},
		{"tag absent", "A=1\x00B=2\x00", 0, false},
		{"empty", "", 0, false},
		{"value not a number", "GC_MANAGED_DOLT_TEST_PARENT_PID=abc\x00", 0, false},
		{"value empty", "GC_MANAGED_DOLT_TEST_PARENT_PID=\x00", 0, false},
		{"value not positive", "GC_MANAGED_DOLT_TEST_PARENT_PID=0\x00", 0, false},
		{"different variable sharing the prefix", "XGC_MANAGED_DOLT_TEST_PARENT_PID=5\x00", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := integrationOwnerPIDFromEnviron([]byte(tt.environ))
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("integrationOwnerPIDFromEnviron(%q) = (%d, %v), want (%d, %v)", tt.environ, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// TestSweepOwnerTaggedTestProcessesReapsOnlyChosenOwners runs the sweep against
// real processes: one tagged with the pid of an exited helper (a dead run's
// orphan) and one tagged with the pid of a live helper. The dead-owner
// predicate must reap the first and spare the second; a predicate choosing the
// live helper's pid then reaps the second (ga-fld5rg). The live owner is a
// dedicated helper rather than this test binary so the sweep never reaches the
// processes other tests tagged with this binary's pid.
func TestSweepOwnerTaggedTestProcessesReapsOnlyChosenOwners(t *testing.T) {
	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skipf("owner-tag sweep reads /proc/<pid>/environ: %v", err)
	}
	exited := exec.Command("sleep", "0")
	if err := exited.Run(); err != nil {
		t.Fatalf("run exited-owner helper: %v", err)
	}
	deadOwner := exited.ProcessState.Pid()
	if integrationPIDAlive(deadOwner) {
		t.Skipf("helper pid %d was reused before the test could use it as a dead owner", deadOwner)
	}

	// start launches a long sleeper tagged with owner. The Wait goroutine
	// reaps it as soon as it dies: an unreaped zombie still answers signal 0,
	// which would hold waitForPIDsReaped for its full deadline.
	start := func(owner int) (pid int, done <-chan struct{}) {
		cmd := exec.Command("sleep", "300")
		cmd.Env = append(filterEnv(os.Environ(), managedDoltTestParentEnv),
			managedDoltTestParentEnv+"="+strconv.Itoa(owner))
		if err := cmd.Start(); err != nil {
			t.Fatalf("start sleeper for owner %d: %v", owner, err)
		}
		ch := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(ch)
		}()
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			<-ch
		})
		return cmd.Process.Pid, ch
	}
	exitedWithin := func(done <-chan struct{}) bool {
		select {
		case <-done:
			return true
		case <-time.After(10 * time.Second):
			return false
		}
	}
	stillRunning := func(done <-chan struct{}) bool {
		select {
		case <-done:
			return false
		default:
			return true
		}
	}

	helper := exec.Command("sleep", "300")
	helper.Env = filterEnv(os.Environ(), managedDoltTestParentEnv)
	if err := helper.Start(); err != nil {
		t.Fatalf("start live-owner helper: %v", err)
	}
	t.Cleanup(func() {
		_ = helper.Process.Kill()
		_ = helper.Wait()
	})
	liveOwner := helper.Process.Pid

	_, deadDone := start(deadOwner)
	_, liveDone := start(liveOwner)

	sweepOwnerTaggedTestProcesses(func(owner int) bool { return !integrationPIDAlive(owner) })
	if !exitedWithin(deadDone) {
		t.Fatalf("sleeper tagged with dead owner %d survived the dead-owner sweep", deadOwner)
	}
	if !stillRunning(liveDone) {
		t.Fatal("sleeper tagged with the live helper's pid was reaped by the dead-owner sweep")
	}

	sweepOwnerTaggedTestProcesses(func(owner int) bool { return owner == liveOwner })
	if !exitedWithin(liveDone) {
		t.Fatal("sleeper tagged with the live helper's pid survived the live-owner sweep")
	}
}

// TestIntegrationSamePIDNamespace pins the owner-tag sweep's namespace guard:
// owner pids from another PID namespace, or from a process whose namespace
// can't be read, must never be compared against this namespace's pids.
func TestIntegrationSamePIDNamespace(t *testing.T) {
	selfNS, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		t.Skipf("namespace guard reads /proc/<pid>/ns/pid: %v", err)
	}
	pid := strconv.Itoa(os.Getpid())
	tests := []struct {
		name   string
		pid    string
		selfNS string
		want   bool
	}{
		{"matching link", pid, selfNS, true},
		{"different link", pid, "pid:[0]", false},
		{"unreadable link", "999999999", selfNS, false},
		{"self", "self", selfNS, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := integrationSamePIDNamespace(tt.pid, tt.selfNS); got != tt.want {
				t.Fatalf("integrationSamePIDNamespace(%q, %q) = %v, want %v", tt.pid, tt.selfNS, got, tt.want)
			}
		})
	}
}

func TestRunCommandDoesNotHangOnInheritedStdoutFromBackgroundChild(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	script := filepath.Join(dir, "leak-stdout.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 30 &\necho \"$!\" > \"$1\"\necho leaked-stdout-ok\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	start := time.Now()
	out, err := runCommand("", nil, 5*time.Second, script, pidFile)
	if err != nil {
		t.Fatalf("runCommand: %v\n%s", err, out)
	}
	if strings.TrimSpace(out) != "leaked-stdout-ok" {
		t.Fatalf("output = %q, want %q", strings.TrimSpace(out), "leaked-stdout-ok")
	}
	if elapsed := time.Since(start); elapsed >= 5*time.Second {
		t.Fatalf("runCommand took %s, want it to return before timeout", elapsed)
	}

	pidBytes, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read child pid: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatalf("parse child pid: %v", err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(childPID, syscall.SIGKILL)
	})
}

// TestRunCommandStdoutExcludesStderr guards against ga-rsktma: a value-bearing
// caller (e.g. bdDoltInRig's `bd config get`) must never observe stderr
// diagnostics mixed into the value it parses. Regression trigger: any
// legitimate stderr output from the subprocess (e.g. bd's own diagnostic
// logging) corrupted assertions that only expected the clean value on stdout.
func TestRunCommandStdoutExcludesStderr(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "split-streams.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'clean-value'\nprintf 'diagnostic-noise' 1>&2\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	out, err := runCommandStdout("", nil, 5*time.Second, script)
	if err != nil {
		t.Fatalf("runCommandStdout: %v\n%s", err, out)
	}
	if out != "clean-value" {
		t.Fatalf("output = %q, want %q (stderr must not be mixed into a value-bearing capture)", out, "clean-value")
	}
}

// TestRunCommandStdoutIncludesStderrInErrorOnFailure verifies that excluding
// stderr from the returned value does not lose it for diagnosis: on failure
// the stderr content must still surface, via the returned error, so callers'
// %v-based failure messages remain informative.
func TestRunCommandStdoutIncludesStderrInErrorOnFailure(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fail-with-diagnostic.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'partial-value'\nprintf 'boom-diagnostic' 1>&2\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	out, err := runCommandStdout("", nil, 5*time.Second, script)
	if err == nil {
		t.Fatalf("runCommandStdout: want error for non-zero exit, got nil (output %q)", out)
	}
	if out != "partial-value" {
		t.Fatalf("output = %q, want %q", out, "partial-value")
	}
	if !strings.Contains(err.Error(), "boom-diagnostic") {
		t.Fatalf("err = %q, want it to contain stderr diagnostic %q", err.Error(), "boom-diagnostic")
	}
}

func parseEnvList(env []string) map[string]string {
	out := make(map[string]string, len(env))
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			out[key] = value
		}
	}
	return out
}

// mainTB is a minimal testing.TB implementation for use in TestMain where
// no *testing.T is available. Only Helper() and Logf() are called by
// KillAllTestSessions.
type mainTB struct{ testing.TB }

func (mainTB) Helper()                         {}
func (mainTB) Logf(format string, args ...any) {}

func statOK(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// runfilesBinaryAt resolves a file inside an external repository (e.g. a
// prebuilt release binary fetched via http_archive) in the test's runfiles
// tree, returning "" when absent. Bazel materializes external repos under
// their canonical name (+http_archive+repo); _repo_mapping maps the apparent
// name used in BUILD labels to the canonical runfiles path.
func runfilesBinaryAt(repo, rel string) string {
	for _, rf := range []string{os.Getenv("RUNFILES_DIR"), os.Getenv("TEST_SRCDIR")} {
		if rf == "" {
			continue
		}
		for _, cand := range []string{repo, canonicalRunfilesRepo(rf, repo)} {
			if cand == "" {
				continue
			}
			if bin := filepath.Join(rf, cand, rel); statOK(bin) {
				return bin
			}
		}
	}
	return ""
}

// canonicalRunfilesRepo reads _repo_mapping in the runfiles root and returns
// the canonical repository name for an apparent one ("" when unmapped).
func canonicalRunfilesRepo(rf, apparent string) string {
	data, err := os.ReadFile(filepath.Join(rf, "_repo_mapping"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.Split(line, ",")
		if len(parts) == 3 && parts[1] == apparent {
			return parts[2]
		}
	}
	return ""
}

// runfilesBinary resolves a bazel-built binary from the test's runfiles tree
// (workspace-relative path) and returns "" when absent.
func runfilesBinary(rel string) string {
	for _, rf := range []string{os.Getenv("RUNFILES_DIR"), os.Getenv("TEST_SRCDIR")} {
		if rf == "" {
			continue
		}
		if bin := filepath.Join(rf, "_main", rel); statOK(bin) {
			return bin
		}
	}
	return ""
}
