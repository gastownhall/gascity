//go:build unix

package dolt_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestSQLScriptEmbeddedModeRespectsDoltLock pins that `gc dolt sql` does not
// open the data dir in embedded mode while somebody holds dolt.lock exclusively,
// as a server start does before the server is reachable. A stub flock stands in for
// the lock state, so the cases also run where flock is not installed.
func TestSQLScriptEmbeddedModeRespectsDoltLock(t *testing.T) {
	cases := []struct {
		name      string
		lockFile  bool
		flockExit int
		wantExit  int
		wantDolt  bool
		wantErr   string
	}{
		{name: "held lock is refused", lockFile: true, flockExit: 1, wantExit: 75, wantErr: "dolt lock is held"},
		{name: "free lock opens the data dir", lockFile: true, flockExit: 0, wantDolt: true},
		{name: "unprobeable lock warns and opens", lockFile: true, flockExit: 2, wantDolt: true, wantErr: "cannot probe the dolt lock"},
		{name: "no lock file opens the data dir", lockFile: false, flockExit: 1, wantDolt: true},
	}

	root := repoRoot(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			argvFile := writeFakeDolt(t, binDir)
			writeExecutable(t, filepath.Join(binDir, "flock"), "#!/bin/sh\nexit "+strconv.Itoa(tc.flockExit)+"\n")

			cityPath := t.TempDir()
			dataDir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dataDir, "testdb", ".dolt"), 0o755); err != nil {
				t.Fatalf("mkdir db: %v", err)
			}
			stateDir := filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt")
			if err := os.MkdirAll(stateDir, 0o755); err != nil {
				t.Fatalf("mkdir state dir: %v", err)
			}
			lockFile := filepath.Join(stateDir, "dolt.lock")
			if tc.lockFile {
				if err := os.WriteFile(lockFile, nil, 0o644); err != nil {
					t.Fatalf("write lock file: %v", err)
				}
			}

			cmd := exec.Command("sh", filepath.Join(root, sqlScript), "-q", "SELECT 1")
			cmd.Env = append(filteredEnv("PATH",
				"GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER", "GC_DOLT_PASSWORD",
				"GC_DOLT_DATA_DIR", "GC_DOLT_LOCK_FILE", "GC_PACK_STATE_DIR",
				"GC_CITY_RUNTIME_DIR", "GC_CITY_PATH", "GC_PACK_DIR",
			),
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GC_CITY_PATH="+cityPath,
				"GC_PACK_DIR="+root,
				"GC_DOLT_DATA_DIR="+dataDir,
				// Not a port number, so the server probe fails and the script
				// takes the embedded branch.
				"GC_DOLT_PORT=unreachable",
			)

			out, err := cmd.CombinedOutput()
			exitCode := 0
			var exitErr *exec.ExitError
			switch {
			case errors.As(err, &exitErr):
				exitCode = exitErr.ExitCode()
			case err != nil:
				t.Fatalf("run sql script: %v", err)
			}
			if exitCode != tc.wantExit {
				t.Errorf("exit code = %d, want %d\n%s", exitCode, tc.wantExit, out)
			}
			if got := len(readArgv(t, argvFile)) > 0; got != tc.wantDolt {
				t.Errorf("dolt invoked = %v, want %v\n%s", got, tc.wantDolt, out)
			}
			if tc.wantErr != "" && !strings.Contains(string(out), tc.wantErr) {
				t.Errorf("output does not mention %q\n%s", tc.wantErr, out)
			}
			if !tc.lockFile {
				if _, err := os.Stat(lockFile); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("probing created the lock file (stat err = %v)", err)
				}
			}
		})
	}
}

// TestSQLScriptLockProbeIsShared pins, with the real flock, that a concurrent
// probe (a shared holder) does not refuse the command while an exclusive holder
// still does.
func TestSQLScriptLockProbeIsShared(t *testing.T) {
	if _, err := exec.LookPath("flock"); err != nil {
		t.Skip("flock is not installed")
	}
	cases := []struct {
		name     string
		hold     int
		wantExit int
		wantDolt bool
	}{
		{name: "another probe does not refuse", hold: syscall.LOCK_SH, wantDolt: true},
		{name: "exclusive holder refuses", hold: syscall.LOCK_EX, wantExit: 75},
	}

	root := repoRoot(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			argvFile := writeFakeDolt(t, binDir)

			cityPath := t.TempDir()
			dataDir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dataDir, "testdb", ".dolt"), 0o755); err != nil {
				t.Fatalf("mkdir db: %v", err)
			}
			stateDir := filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt")
			if err := os.MkdirAll(stateDir, 0o755); err != nil {
				t.Fatalf("mkdir state dir: %v", err)
			}
			holder, err := os.Create(filepath.Join(stateDir, "dolt.lock"))
			if err != nil {
				t.Fatalf("create lock file: %v", err)
			}
			t.Cleanup(func() { _ = holder.Close() })
			if err := syscall.Flock(int(holder.Fd()), tc.hold|syscall.LOCK_NB); err != nil {
				t.Fatalf("hold lock: %v", err)
			}

			cmd := exec.Command("sh", filepath.Join(root, sqlScript), "-q", "SELECT 1")
			cmd.Env = append(filteredEnv("PATH",
				"GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER", "GC_DOLT_PASSWORD",
				"GC_DOLT_DATA_DIR", "GC_DOLT_LOCK_FILE", "GC_PACK_STATE_DIR",
				"GC_CITY_RUNTIME_DIR", "GC_CITY_PATH", "GC_PACK_DIR",
			),
				"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GC_CITY_PATH="+cityPath,
				"GC_PACK_DIR="+root,
				"GC_DOLT_DATA_DIR="+dataDir,
				"GC_DOLT_PORT=unreachable",
			)

			out, err := cmd.CombinedOutput()
			exitCode := 0
			var exitErr *exec.ExitError
			switch {
			case errors.As(err, &exitErr):
				exitCode = exitErr.ExitCode()
			case err != nil:
				t.Fatalf("run sql script: %v", err)
			}
			if exitCode != tc.wantExit {
				t.Errorf("exit code = %d, want %d\n%s", exitCode, tc.wantExit, out)
			}
			if got := len(readArgv(t, argvFile)) > 0; got != tc.wantDolt {
				t.Errorf("dolt invoked = %v, want %v\n%s", got, tc.wantDolt, out)
			}
		})
	}
}
