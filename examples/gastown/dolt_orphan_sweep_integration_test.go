//go:build integration || dolt_integration

package gastown_test

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/doltorphan"
)

// TestSweep_ReapsRealDoltDataDirAfterSIGKILL exercises acceptance criterion 3
// of ga-ntbpyb.2 against a real dolt sql-server rather than the synthetic
// fixtures in internal/doltorphan/sweep_test.go: those tests fake lsof, so
// none of them prove the heuristic behaves correctly against a live
// process's actual open files. This spawns a real `dolt sql-server
// --data-dir` (the same config-less shape startDoltServerForMaintenanceTest
// uses, which SIGKILL cannot cleanly shut down since a killed process gets
// no chance to release anything itself), then runs the sweep twice against
// the same deliberately-backdated clock: once while the server is still
// alive, to prove a sweep racing a still-running process — e.g. one
// triggered by a `go test -timeout` firing mid-run — cannot destroy live
// data just because it looks old and marker-tagged; and once after a direct
// SIGKILL, to prove the same directory is reaped once genuinely orphaned.
func TestSweep_ReapsRealDoltDataDirAfterSIGKILL(t *testing.T) {
	doltPath, err := exec.LookPath("dolt")
	if err != nil {
		t.Skipf("dolt not found: %v", err)
	}
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skipf("lsof not found: %v", err)
	}

	root := t.TempDir()
	dataDir := filepath.Join(root, "dolt-data")
	dbDir := filepath.Join(dataDir, "sweepdb")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", dbDir, err)
	}
	runDoltForMaintenanceTest(t, doltPath, dbDir, "init", "--name", "Gas City", "--email", "test@example.com")

	pid, port, killAndWait := startSweepDoltServer(t, doltPath, dataDir)
	t.Logf("dolt sql-server pid=%d port=%d dataDir=%s", pid, port, dataDir)
	waitForDoltServerForMaintenanceTest(t, doltPath, port, "sweepdb")

	// Backdate "now" past DefaultMinAge so both sweeps see an old-enough
	// candidate without a real 60-minute wait; the margin comfortably
	// covers however long this test takes to run.
	sweepCfg := doltorphan.SweepConfig{
		Root:  root,
		Clock: &clock.Fake{Time: time.Now().Add(doltorphan.DefaultMinAge + 5*time.Minute)},
	}

	before := doltorphan.Sweep(sweepCfg)
	if len(before.Errors) != 0 {
		t.Fatalf("sweep errored while the dolt sql-server was still alive: %v", before.Errors)
	}
	if len(before.Removed) != 0 {
		t.Fatalf("sweep removed a directory still held open by a live dolt sql-server: %v", before.Removed)
	}
	if before.Skipped != 1 {
		t.Fatalf("sweep.Skipped = %d, want 1 (dataDir held open by the live dolt sql-server)", before.Skipped)
	}
	if _, err := os.Stat(dataDir); err != nil {
		t.Fatalf("data dir vanished from a sweep pass that should have skipped it: %v", err)
	}

	if !killAndWait() {
		t.Fatalf("dolt sql-server (pid %d) did not exit within 10s of SIGKILL", pid)
	}

	after := doltorphan.Sweep(sweepCfg)
	if len(after.Errors) != 0 {
		t.Fatalf("sweep errored after the dolt sql-server was SIGKILLed: %v", after.Errors)
	}
	if len(after.Removed) != 1 || after.Removed[0] != dbDir {
		t.Fatalf("sweep.Removed = %v, want [%s] after the dolt sql-server was SIGKILLed", after.Removed, dbDir)
	}
	if _, err := os.Stat(dbDir); !os.IsNotExist(err) {
		t.Fatalf("dolt store dir %s still exists after sweep reported removing it (stat err = %v)", dbDir, err)
	}
	if _, err := os.Stat(dataDir); err != nil {
		t.Fatalf("top-level data dir %s should survive; only its nested dolt store dir is removed: %v", dataDir, err)
	}

	// The server's own bookkeeping .dolt in dataDir holds no noms/, so it is
	// not a store: a later pass, with the removal's fresh mtime on dataDir aged
	// past MinAge again, must leave dataDir alone.
	if _, err := os.Stat(filepath.Join(dataDir, ".dolt", "noms")); !os.IsNotExist(err) {
		t.Fatalf("dataDir/.dolt/noms exists (stat err = %v); the server's bookkeeping .dolt was expected to hold no store", err)
	}
	sweepCfg.Clock = &clock.Fake{Time: time.Now().Add(doltorphan.DefaultMinAge + 5*time.Minute)}
	again := doltorphan.Sweep(sweepCfg)
	if len(again.Errors) != 0 {
		t.Fatalf("second sweep errored: %v", again.Errors)
	}
	if len(again.Removed) != 0 {
		t.Fatalf("second sweep.Removed = %v, want none: dataDir's .dolt holds server bookkeeping, not a store", again.Removed)
	}
	if _, err := os.Stat(dataDir); err != nil {
		t.Fatalf("data dir %s was removed by the second sweep: %v", dataDir, err)
	}
}

// TestSweep_RealLsofKeepsHeldStores runs the real lsof scan against stores this
// process holds in ways a narrower scan misses: through a file that has since
// been unlinked, through an unlinked name whose file has another hard link
// elsewhere, and through a mapping whose descriptor is closed. The store
// nothing holds must still go, which shows the scan ran to completion.
func TestSweep_RealLsofKeepsHeldStores(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skipf("lsof not found: %v", err)
	}
	root, elsewhere := t.TempDir(), t.TempDir()
	open := func(store string) *os.File {
		t.Helper()
		noms := filepath.Join(root, store, ".dolt", "noms")
		if err := os.MkdirAll(noms, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", noms, err)
		}
		f, err := os.Create(filepath.Join(noms, "table"))
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		t.Cleanup(func() { f.Close() }) //nolint:errcheck // the mapped case closes it early
		return f
	}
	unlink := func(f *os.File) {
		t.Helper()
		if err := os.Remove(f.Name()); err != nil {
			t.Fatalf("Remove(%s): %v", f.Name(), err)
		}
	}

	open("linked")
	unlink(open("unlinked"))
	unlink(open("unlinked with space"))
	relinked := open("unlinked-other-link")
	if err := os.Link(relinked.Name(), filepath.Join(elsewhere, "table")); err != nil {
		t.Fatalf("Link: %v", err)
	}
	unlink(relinked)
	mapped := open("mapped")
	if err := mapped.Truncate(4096); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	mem, err := syscall.Mmap(int(mapped.Fd()), 0, 4096, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		t.Fatalf("Mmap: %v", err)
	}
	t.Cleanup(func() { syscall.Munmap(mem) }) //nolint:errcheck // best-effort test cleanup
	if err := mapped.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := open("orphan").Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	result := doltorphan.Sweep(doltorphan.SweepConfig{
		Root:  root,
		Clock: &clock.Fake{Time: time.Now().Add(doltorphan.DefaultMinAge + 5*time.Minute)},
	})

	if len(result.Errors) != 0 {
		t.Fatalf("Errors = %v, want none", result.Errors)
	}
	orphan := filepath.Join(root, "orphan")
	if len(result.Removed) != 1 || result.Removed[0] != orphan {
		t.Fatalf("Removed = %v, want only [%s]: every other store is held by this process", result.Removed, orphan)
	}
	if result.Skipped != 5 {
		t.Fatalf("Skipped = %d, want 5", result.Skipped)
	}
}

// startSweepDoltServer spawns a real dolt sql-server serving dataDir on a
// free localhost port, mirroring startDoltServerForMaintenanceTest's
// --data-dir-only shape. Unlike that helper, it hands back a killAndWait
// func the test calls directly — a real SIGKILL is the whole point of this
// test — guarded by sync.Once so the t.Cleanup safety net can call it again
// for free if the test never reaches its own call (e.g. an earlier Fatalf).
func startSweepDoltServer(t *testing.T, doltPath, dataDir string) (pid, port int, killAndWait func() bool) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	port = listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("Close listener: %v", err)
	}

	logPath := filepath.Join(dataDir, "sql-server.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("Create(%s): %v", logPath, err)
	}

	cmd := exec.Command(doltPath, "sql-server",
		"-H", "127.0.0.1",
		"-P", fmt.Sprintf("%d", port),
		"--data-dir", dataDir,
		"--loglevel", "warning",
	)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		t.Fatalf("Start dolt sql-server: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var once sync.Once
	var exited bool
	killAndWait = func() bool {
		once.Do(func() {
			_ = cmd.Process.Kill()
			select {
			case <-done:
				exited = true
			case <-time.After(10 * time.Second):
				exited = false
			}
			_ = logFile.Close()
		})
		return exited
	}
	t.Cleanup(func() { killAndWait() })
	return cmd.Process.Pid, port, killAndWait
}
