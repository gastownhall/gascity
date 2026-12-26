//go:build unix

// Every case drives managed dolt's lock/SIGKILL race through a shell shim
// that ignores SIGTERM, and asserts on signal-delivery outcomes. Managed dolt
// is gated off on Windows, and the signal semantics under test do not exist
// there.

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Regression coverage for gastownhall/gascity#3174: a new `dolt sql-server`
// must never bind a data_dir whose exclusive store lock is still held by a
// prior instance, and lifecycle stops must never SIGKILL a process that is
// mid-journal-write (still holding the store lock).

// raceTestCity builds a minimal city whose managed-dolt layout is pinned to
// test-local paths via the GC_DOLT_* env overrides, with one database whose
// noms LOCK file exists. Returns the city path and the lock path.
func raceTestCity(t *testing.T, cityToml string) (string, string) {
	t.Helper()
	city := t.TempDir()
	if cityToml != "" {
		if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(cityToml), 0o644); err != nil {
			t.Fatalf("write city.toml: %v", err)
		}
	}
	dataDir := filepath.Join(city, ".beads", "dolt")
	stateDir := filepath.Join(city, ".gc", "runtime", "packs", "dolt")
	for key, value := range map[string]string{
		"GC_PACK_STATE_DIR":   stateDir,
		"GC_CITY_RUNTIME_DIR": "",
		"GC_DOLT_DATA_DIR":    dataDir,
		"GC_DOLT_LOG_FILE":    filepath.Join(stateDir, "dolt.log"),
		"GC_DOLT_STATE_FILE":  filepath.Join(stateDir, "dolt-provider-state.json"),
		"GC_DOLT_PID_FILE":    filepath.Join(stateDir, "dolt.pid"),
		"GC_DOLT_LOCK_FILE":   filepath.Join(stateDir, "dolt.lock"),
		"GC_DOLT_CONFIG_FILE": filepath.Join(stateDir, "dolt-config.yaml"),
	} {
		t.Setenv(key, value)
	}
	nomsDir := filepath.Join(dataDir, "dolt", ".dolt", "noms")
	if err := os.MkdirAll(nomsDir, 0o755); err != nil {
		t.Fatalf("mkdir noms dir: %v", err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatalf("mkdir state dir: %v", err)
	}
	lockPath := filepath.Join(nomsDir, "LOCK")
	if err := os.WriteFile(lockPath, nil, 0o644); err != nil {
		t.Fatalf("write lock file: %v", err)
	}
	return city, lockPath
}

// shimLockReleaseTimeout pins the lock-release window so held-lock tests fail
// closed quickly instead of waiting the production default.
func shimLockReleaseTimeout(t *testing.T, window time.Duration) {
	t.Helper()
	orig := managedDoltLockReleaseTimeoutFn
	t.Cleanup(func() { managedDoltLockReleaseTimeoutFn = orig })
	managedDoltLockReleaseTimeoutFn = func(string) time.Duration { return window }
}

// startSigtermIgnoringProcess spawns a shell that ignores SIGTERM, simulating
// a dolt server stuck in a long flush. cwd is set to dir so the managed-dolt
// ownership check (processCWDMatches) attributes it to the data dir.
func startSigtermIgnoringProcess(t *testing.T, dir string) int {
	t.Helper()
	ready := filepath.Join(t.TempDir(), "trap-ready")
	cmd := exec.Command("sh", "-c", "trap '' TERM; : > \"$1\"; while :; do sleep 0.05; done", "sh", ready)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sigterm-ignoring process: %v", err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
	})
	go func() { _ = cmd.Wait() }()
	// Wait until the trap is installed; signaling earlier would kill the
	// child before it starts ignoring SIGTERM.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			return pid
		}
		if time.Now().After(deadline) {
			t.Fatal("sigterm-ignoring process never installed its trap")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStartManagedDoltFailsClosedWhenDataDirLockHeld(t *testing.T) {
	city, lockPath := raceTestCity(t, "")
	holdFlock(t, lockPath)
	shimLockReleaseTimeout(t, 150*time.Millisecond)

	origStart := managedDoltStartSQLServerFn
	t.Cleanup(func() { managedDoltStartSQLServerFn = origStart })
	spawned := false
	managedDoltStartSQLServerFn = func(string, string, string, *os.File) (managedDoltStartedProcess, error) {
		spawned = true
		return managedDoltStartedProcess{}, errors.New("must not spawn while the store lock is held")
	}

	_, err := startManagedDoltProcessWithOptions(city, "127.0.0.1", "13317", "root", "warning", -1, 2*time.Second, false)
	if err == nil {
		t.Fatal("expected start to fail closed while the dolt store lock is held")
	}
	if !strings.Contains(err.Error(), lockPath) {
		t.Fatalf("expected error to name the held lock %q, got %v", lockPath, err)
	}
	if spawned {
		t.Fatal("start spawned dolt sql-server despite a held store lock")
	}
}

func TestStartManagedDoltGuardPassesWhenLockFree(t *testing.T) {
	city, _ := raceTestCity(t, "")
	shimLockReleaseTimeout(t, 150*time.Millisecond)

	origStart := managedDoltStartSQLServerFn
	t.Cleanup(func() { managedDoltStartSQLServerFn = origStart })
	spawned := false
	sentinel := errors.New("spawn reached")
	managedDoltStartSQLServerFn = func(string, string, string, *os.File) (managedDoltStartedProcess, error) {
		spawned = true
		return managedDoltStartedProcess{}, sentinel
	}

	_, err := startManagedDoltProcessWithOptions(city, "127.0.0.1", "13317", "root", "warning", -1, 2*time.Second, false)
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected the stubbed spawn error, got %v", err)
	}
	if !spawned {
		t.Fatal("guard blocked the start path even though the store lock was free")
	}
}

func TestTerminateManagedDoltPIDRefusesSIGKILLWhileLockHeld(t *testing.T) {
	skipSlowCmdGCTest(t, "spawns real processes; run via make test-cmd-gc-process")
	city, lockPath := raceTestCity(t, "[workspace]\nname = \"race-test\"\n\n[daemon]\ndolt_stop_timeout = \"0s\"\n\n[dolt]\ndolt_lock_release_timeout = \"0s\"\n")
	release := holdFlock(t, lockPath)

	dataDir := filepath.Join(city, ".beads", "dolt")
	pid := startSigtermIgnoringProcess(t, dataDir)

	err := terminateManagedDoltPID(city, pid)
	if err == nil {
		t.Fatal("expected terminate to refuse SIGKILL while the store lock is held")
	}
	if !strings.Contains(err.Error(), lockPath) {
		t.Fatalf("expected error to name the held lock %q, got %v", lockPath, err)
	}
	if !pidAlive(pid) {
		t.Fatal("process was killed despite the held store lock")
	}

	release()
}

func TestStopManagedDoltRefusesSIGKILLWhileLockHeld(t *testing.T) {
	skipSlowCmdGCTest(t, "spawns real processes; run via make test-cmd-gc-process")
	city, lockPath := raceTestCity(t, "[workspace]\nname = \"race-test\"\n\n[daemon]\ndolt_stop_timeout = \"0s\"\n\n[dolt]\ndolt_lock_release_timeout = \"0s\"\n")
	release := holdFlock(t, lockPath)

	dataDir := filepath.Join(city, ".beads", "dolt")
	pid := startSigtermIgnoringProcess(t, dataDir)
	pidFile := os.Getenv("GC_DOLT_PID_FILE")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}

	report, err := stopManagedDoltProcessWithOptions(city, "", false)
	if err == nil {
		t.Fatal("expected stop to refuse SIGKILL while the store lock is held")
	}
	if !strings.Contains(err.Error(), lockPath) {
		t.Fatalf("expected error to name the held lock %q, got %v", lockPath, err)
	}
	if report.Forced {
		t.Fatal("stop reported a forced kill despite refusing SIGKILL")
	}
	if !pidAlive(pid) {
		t.Fatal("process was killed despite the held store lock")
	}

	// Once the lock is free, the wedged (but non-writing) process is still
	// force-killed — the legacy escape hatch for hung servers stays intact.
	release()
	report, err = stopManagedDoltProcessWithOptions(city, "", false)
	if err != nil {
		t.Fatalf("expected stop to force-kill once the lock is free, got %v", err)
	}
	if !report.Forced {
		t.Fatal("expected a forced kill for the sigterm-ignoring process")
	}
	if pidAlive(pid) {
		t.Fatal("process still alive after lock-free stop")
	}
}

func TestStopManagedDoltNoControllablePIDStillGatesOnLockRelease(t *testing.T) {
	city, lockPath := raceTestCity(t, "")
	release := holdFlock(t, lockPath)
	shimLockReleaseTimeout(t, 150*time.Millisecond)

	// No PID file and no port holder: a crashed server left a flushing
	// descendant behind. The stop contract says success means the data dir
	// is released — stop must fail closed while the store lock is held, or
	// anything keyed on stop's success (backup, move, delete) can act
	// mid-flush (gastownhall/gascity#3174).
	report, err := stopManagedDoltProcessWithOptions(city, "", false)
	if err == nil {
		t.Fatal("expected stop to fail while the store lock is held with no controllable pid")
	}
	if !strings.Contains(err.Error(), lockPath) {
		t.Fatalf("expected error to name the held lock %q, got %v", lockPath, err)
	}
	if report.HadPID {
		t.Fatal("expected no controllable pid in the report")
	}

	release()
	if _, err := stopManagedDoltProcessWithOptions(city, "", false); err != nil {
		t.Fatalf("expected stop to succeed once the lock is free, got %v", err)
	}
}

func TestStopManagedDoltWaitsForLockReleaseAfterExit(t *testing.T) {
	skipSlowCmdGCTest(t, "spawns real processes; run via make test-cmd-gc-process")
	city, lockPath := raceTestCity(t, "[workspace]\nname = \"race-test\"\n\n[daemon]\ndolt_stop_timeout = \"5s\"\n")
	// The test itself holds the lock, simulating a descendant (e.g. a dolt
	// gc worker) that outlives the server process and is still flushing.
	holdFlock(t, lockPath)
	shimLockReleaseTimeout(t, 200*time.Millisecond)

	dataDir := filepath.Join(city, ".beads", "dolt")
	cmd := exec.Command("sh", "-c", "while :; do sleep 0.05; done")
	cmd.Dir = dataDir
	if err := cmd.Start(); err != nil {
		t.Fatalf("start process: %v", err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
	})
	go func() { _ = cmd.Wait() }()
	pidFile := os.Getenv("GC_DOLT_PID_FILE")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}

	_, err := stopManagedDoltProcessWithOptions(city, "", false)
	if err == nil {
		t.Fatal("expected stop to report the data dir as not yet released")
	}
	if !strings.Contains(err.Error(), lockPath) {
		t.Fatalf("expected error to name the held lock %q, got %v", lockPath, err)
	}
	if pidAlive(pid) {
		t.Fatal("expected the SIGTERM-respecting process to have exited")
	}
}

// TestManagedDoltProcessControllableGatesForcedStopByOwnership pins the decision
// the normal-stop forced kill now gates on (PR #4004 attempt-4). Before SIGKILL,
// stopManagedDoltProcessWithOptions re-checks managedDoltProcessControllable, so
// a PID reused by an unrelated process after our server exited during the SIGTERM
// grace is never force-killed. An owned live server is controllable; a live
// process that is not our managed dolt server is not — that is exactly the
// reused-PID case the escalation must skip.
func TestManagedDoltProcessControllableGatesForcedStopByOwnership(t *testing.T) {
	city, _ := raceTestCity(t, "")
	layout, err := resolveManagedDoltRuntimeLayout(city)
	if err != nil {
		t.Fatalf("resolve layout: %v", err)
	}
	dataDir := filepath.Join(city, ".beads", "dolt")

	// Owned: cwd is the managed data dir, so the ownership inspection
	// (processCWDMatchesForOwnership) attributes it to our server.
	owned := startSigtermIgnoringProcess(t, dataDir)
	// Unowned: a live process whose cwd is unrelated to the data dir stands in
	// for the stranger that reused the PID after our server exited; the forced
	// kill must skip it.
	unownedDir := t.TempDir()
	unowned := startSigtermIgnoringProcess(t, unownedDir)
	// The case under test is the gate's decision from each cwd, so the cwds
	// are reported directly rather than through a darwin lsof that a loaded
	// host can starve past its deadline, which leaves ownership undecided.
	stubProcessCWD(t, func(pid int) (string, bool, error) {
		switch pid {
		case owned:
			return dataDir, true, nil
		case unowned:
			return unownedDir, true, nil
		}
		return processCWD(pid)
	})

	ownedControllable, err := managedDoltProcessControllable(owned, layout)
	if err != nil {
		t.Fatalf("ownership inspection for pid %d: %v", owned, err)
	}
	if !ownedControllable {
		t.Fatalf("owned managed dolt process pid %d reported not controllable; a genuine forced stop would be skipped", owned)
	}

	unownedControllable, err := managedDoltProcessControllable(unowned, layout)
	if err != nil {
		t.Fatalf("ownership inspection for pid %d: %v", unowned, err)
	}
	if unownedControllable {
		t.Fatalf("unrelated process pid %d (cwd %s) reported controllable; forced stop would SIGKILL a reused PID", unowned, unownedDir)
	}
}

// stubProcessCWD replaces the cwd read the ownership check falls back to.
func stubProcessCWD(t *testing.T, fn func(int) (string, bool, error)) {
	t.Helper()
	orig := processCWDFn
	t.Cleanup(func() { processCWDFn = orig })
	processCWDFn = fn
}

// TestManagedDoltOwnershipUndecidedWhenLiveCWDUnreadable pins the
// unreadable-cwd case at the ownership check. A live process whose ownership
// comes down to its cwd, and whose cwd cannot be read (darwin lsof starved
// past its deadline), is undecided, not "not ours". A checked "no cwd" and an
// exited process stay "not ours".
func TestManagedDoltOwnershipUndecidedWhenLiveCWDUnreadable(t *testing.T) {
	city, _ := raceTestCity(t, "")
	layout, err := resolveManagedDoltRuntimeLayout(city)
	if err != nil {
		t.Fatalf("resolve layout: %v", err)
	}
	pid := startSigtermIgnoringProcess(t, filepath.Join(city, ".beads", "dolt"))

	stubProcessCWD(t, func(int) (string, bool, error) {
		return "", false, fmt.Errorf("lsof: %w", context.DeadlineExceeded)
	})
	owned, err := managedDoltProcessOwnedWithStateDir(pid, layout, "")
	if !errors.Is(err, errManagedDoltIdentityUnavailable) {
		t.Fatalf("ownership of live pid %d with unreadable cwd = (%t, %v), want errManagedDoltIdentityUnavailable", pid, owned, err)
	}
	if _, _, err := inspectManagedDoltOwnership(pid, layout); !errors.Is(err, errManagedDoltIdentityUnavailable) {
		t.Fatalf("inspectManagedDoltOwnership of live pid %d with unreadable cwd: err = %v, want errManagedDoltIdentityUnavailable", pid, err)
	}

	stubProcessCWD(t, func(int) (string, bool, error) { return "", false, nil })
	if owned, err := managedDoltProcessOwnedWithStateDir(pid, layout, ""); err != nil || owned {
		t.Fatalf("ownership with a checked empty cwd = (%t, %v), want (false, nil)", owned, err)
	}

	stubProcessCWD(t, func(int) (string, bool, error) { return "", false, errors.New("lsof failed") })
	dead := startSigtermIgnoringProcess(t, t.TempDir())
	if err := syscall.Kill(dead, syscall.SIGKILL); err != nil {
		t.Fatalf("kill pid %d: %v", dead, err)
	}
	waitForManagedDoltProcessExit(dead, 5*time.Second, pidAlive)
	if pidAlive(dead) {
		t.Fatalf("pid %d still alive 5s after SIGKILL", dead)
	}
	if matched, err := processCWDMatchesForOwnership(dead, layout.DataDir); err != nil || matched {
		t.Fatalf("cwd match of exited pid %d = (%t, %v), want (false, nil)", dead, matched, err)
	}
}

// TestStopManagedDoltRefusesToClearStateWhenCWDUnreadable is the
// unreadable-cwd failure end to end. On darwin the managed server's ownership
// comes from its cwd through lsof; when that read fails, stop must refuse
// with the identity error and leave the PID file, the runtime state and the
// process alone. It used to report the server unowned and clear the record of
// a live process.
func TestStopManagedDoltRefusesToClearStateWhenCWDUnreadable(t *testing.T) {
	city, _ := raceTestCity(t, "[workspace]\nname = \"race-test\"\n\n[daemon]\ndolt_stop_timeout = \"0s\"\n")
	shimLockReleaseTimeout(t, 150*time.Millisecond)

	dataDir := filepath.Join(city, ".beads", "dolt")
	pid := startSigtermIgnoringProcess(t, dataDir)
	pidFile := os.Getenv("GC_DOLT_PID_FILE")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}
	stateFile := os.Getenv("GC_DOLT_STATE_FILE")
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{Running: true, PID: pid, DataDir: dataDir}); err != nil {
		t.Fatalf("write runtime state: %v", err)
	}
	stubProcessCWD(t, func(int) (string, bool, error) {
		return "", false, fmt.Errorf("lsof: %w", context.DeadlineExceeded)
	})

	_, err := stopManagedDoltProcessWithOptions(city, "", false)
	if !errors.Is(err, errManagedDoltIdentityUnavailable) {
		t.Fatalf("stop with the server's cwd unreadable = %v, want errManagedDoltIdentityUnavailable", err)
	}
	if _, err := os.Stat(pidFile); err != nil {
		t.Errorf("pid file was removed despite undecided ownership: %v", err)
	}
	state, err := readDoltRuntimeStateFile(stateFile)
	if err != nil {
		t.Fatalf("read runtime state: %v", err)
	}
	if !state.Running || state.PID != pid {
		t.Errorf("runtime state was cleared despite undecided ownership: %+v", state)
	}
	if !pidAlive(pid) {
		t.Error("process was killed despite undecided ownership")
	}
}

// TestStopManagedDoltRefusesToClearStateWhenOwnershipUnreadableAfterSIGTERM
// pins that an ownership read failing after SIGTERM is not mistaken for a
// reused PID. The process is still alive and may still be our server, so stop
// must fail with the identity error and leave the PID and runtime-state
// records in place instead of clearing them.
func TestStopManagedDoltRefusesToClearStateWhenOwnershipUnreadableAfterSIGTERM(t *testing.T) {
	city, _ := raceTestCity(t, "[workspace]\nname = \"race-test\"\n\n[daemon]\ndolt_stop_timeout = \"0s\"\n")
	shimLockReleaseTimeout(t, 150*time.Millisecond)

	dataDir := filepath.Join(city, ".beads", "dolt")
	pid := startSigtermIgnoringProcess(t, dataDir)
	pidFile := os.Getenv("GC_DOLT_PID_FILE")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}
	stateFile := os.Getenv("GC_DOLT_STATE_FILE")
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{Running: true, PID: pid, DataDir: dataDir}); err != nil {
		t.Fatalf("write runtime state: %v", err)
	}
	// The case under test is the post-SIGTERM re-check, so the first
	// inspection must find the process owned without depending on a darwin
	// lsof read that a loaded host can starve past its deadline.
	stubProcessCWD(t, func(p int) (string, bool, error) {
		if p == pid {
			return dataDir, true, nil
		}
		return processCWD(p)
	})

	orig := managedDoltProcessControllableFn
	t.Cleanup(func() { managedDoltProcessControllableFn = orig })
	calls := 0
	managedDoltProcessControllableFn = func(int, managedDoltRuntimeLayout) (bool, error) {
		calls++
		if calls == 1 {
			return true, nil
		}
		return false, fmt.Errorf("%w: test", errManagedDoltIdentityUnavailable)
	}

	_, err := stopManagedDoltProcessWithOptions(city, "", false)
	if !errors.Is(err, errManagedDoltIdentityUnavailable) {
		t.Fatalf("stop with ownership unreadable after SIGTERM = %v, want errManagedDoltIdentityUnavailable", err)
	}
	if calls < 2 {
		t.Fatalf("ownership check ran %d times; the test did not reach the post-SIGTERM re-check", calls)
	}
	if _, err := os.Stat(pidFile); err != nil {
		t.Errorf("pid file was removed despite undecided ownership: %v", err)
	}
	state, err := readDoltRuntimeStateFile(stateFile)
	if err != nil {
		t.Fatalf("read runtime state: %v", err)
	}
	if !state.Running || state.PID != pid {
		t.Errorf("runtime state was cleared despite undecided ownership: %+v", state)
	}
	if !pidAlive(pid) {
		t.Error("process was killed despite undecided ownership")
	}
}

// TestStopManagedDoltReportCarriesStartIdentity pins that the stop report
// records the stopped process's start identity, snapshotted when the target is
// chosen: a read after the SIGTERM lands finds the process gone and yields
// nothing, which would leave recovery's pre-start cleanup unguarded.
func TestStopManagedDoltReportCarriesStartIdentity(t *testing.T) {
	city, _ := raceTestCity(t, "[workspace]\nname = \"stop-identity\"\n\n[daemon]\ndolt_stop_timeout = \"2s\"\n")
	child := exec.Command("sleep", "60")
	child.Dir = filepath.Join(city, ".beads", "dolt")
	if err := child.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	pid := child.Process.Pid
	go func() { _ = child.Wait() }()
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := os.WriteFile(os.Getenv("GC_DOLT_PID_FILE"), []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}

	// Only a live process has a start identity: a snapshot taken after the
	// SIGTERM (process gone) reads zero.
	oldTicks := managedDoltTestReadStartTimeTicks
	managedDoltTestReadStartTimeTicks = func(p int) uint64 {
		if p == pid && syscall.Kill(p, 0) == nil {
			return 4444
		}
		return 0
	}
	t.Cleanup(func() { managedDoltTestReadStartTimeTicks = oldTicks })

	report, err := stopManagedDoltProcessWithOptions(city, "", false)
	if err != nil {
		t.Fatalf("stop error = %v, want nil", err)
	}
	if report.PID != pid || report.StartTimeTicks != 4444 {
		t.Fatalf("stop report pid/ticks = %d/%d, want %d/4444 (identity must be snapshotted before the SIGTERM)", report.PID, report.StartTimeTicks, pid)
	}
	if report.StartIdentity != "" {
		t.Fatalf("stop report StartIdentity = %q, want empty when ticks were read (ticks and ps-lstart identity are either/or)", report.StartIdentity)
	}
}

// TestStopManagedDoltReportCarriesPsStartIdentityWithoutProc pins the no-/proc
// route: when the start-ticks read yields zero, the stop report falls back to
// the ps-lstart identity, snapshotted while the process is still alive, so
// recovery's pre-start cleanup stays guarded on hosts without /proc.
func TestStopManagedDoltReportCarriesPsStartIdentityWithoutProc(t *testing.T) {
	city, _ := raceTestCity(t, "[workspace]\nname = \"stop-identity-ps\"\n\n[daemon]\ndolt_stop_timeout = \"2s\"\n")
	child := exec.Command("sleep", "60")
	child.Dir = filepath.Join(city, ".beads", "dolt")
	if err := child.Start(); err != nil {
		t.Fatalf("start child: %v", err)
	}
	pid := child.Process.Pid
	go func() { _ = child.Wait() }()
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := os.WriteFile(os.Getenv("GC_DOLT_PID_FILE"), []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}

	oldTicks := managedDoltTestReadStartTimeTicks
	managedDoltTestReadStartTimeTicks = func(int) uint64 { return 0 }
	t.Cleanup(func() { managedDoltTestReadStartTimeTicks = oldTicks })
	// Only a live process has a start identity, as above.
	oldIdentity := managedDoltTestReadStartIdentity
	managedDoltTestReadStartIdentity = func(p int) string {
		if p == pid && syscall.Kill(p, 0) == nil {
			return "lstart-4444"
		}
		return ""
	}
	t.Cleanup(func() { managedDoltTestReadStartIdentity = oldIdentity })

	report, err := stopManagedDoltProcessWithOptions(city, "", false)
	if err != nil {
		t.Fatalf("stop error = %v, want nil", err)
	}
	if report.PID != pid || report.StartTimeTicks != 0 || report.StartIdentity != "lstart-4444" {
		t.Fatalf("stop report pid/ticks/identity = %d/%d/%q, want %d/0/%q (identity must be snapshotted before the SIGTERM)", report.PID, report.StartTimeTicks, report.StartIdentity, pid, "lstart-4444")
	}
}
