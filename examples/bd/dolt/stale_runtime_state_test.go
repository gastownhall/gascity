//go:build unix

package dolt_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Gastownhall/gascity#7294: after the managed Dolt server dies, its runtime
// state file still records running:true with the dead pid. These tests pin
// how each pack command treats that stale record.

// staleRuntimeStateCity writes a city whose dolt-state.json records
// running:true on port with a pid that has already exited and been reaped,
// and returns the state file's path.
func staleRuntimeStateCity(t *testing.T, cityPath string, port int) string {
	t.Helper()
	writeRuntimeStateFileForScript(t, cityPath, "dolt-state.json", runtimeStateForScript{
		running: true,
		pid:     reapedPID(t),
		port:    port,
	})
	return filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt", "dolt-state.json")
}

// reapedPID returns the pid of a process that has exited and been reaped.
func reapedPID(t *testing.T) int {
	t.Helper()
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatalf("run short-lived process: %v", err)
	}
	return dead.Process.Pid
}

// exitCode returns the exit status of a finished command, failing the test
// when the command could not run at all.
func exitCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("command did not run: %v", err)
	}
	return exitErr.ExitCode()
}

// TestDoltStartDelegatesWhenRuntimeStateIsStale pins that `gc dolt start`,
// the operator's recovery command, hands stale managed state to the
// provider's start op (which handles it) instead of exiting 78 while it
// sources runtime.sh.
func TestDoltStartDelegatesWhenRuntimeStateIsStale(t *testing.T) {
	root := repoRoot(t)
	cityPath := t.TempDir()
	stateFile := staleRuntimeStateCity(t, cityPath, 42534)

	seen := filepath.Join(cityPath, "start-calls.log")
	scriptsDir := filepath.Join(cityPath, ".gc", "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatalf("mkdir fake gc-beads-bd dir: %v", err)
	}
	writeExecutable(t, filepath.Join(scriptsDir, "gc-beads-bd.sh"),
		"#!/bin/sh\nprintf '%s %s\\n' \"$1\" \"${GC_DOLT_JOURNAL_RESTORE_TIMEOUT_SECONDS-unset}\" >> '"+seen+"'\nexit 0\n")

	cmd := exec.Command("sh", filepath.Join(root, "commands", "start", "run.sh"))
	cmd.Env = append(filteredEnv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_STATE_FILE="+stateFile,
		"PATH="+os.Getenv("PATH"),
	)
	out, err := cmd.CombinedOutput()
	if code := exitCode(t, err); code != 0 {
		t.Fatalf("gc dolt start on stale running:true state exited %d, want the provider's 0\n%s", code, out)
	}
	if strings.Contains(string(out), "cannot resolve runtime port") {
		t.Fatalf("gc dolt start printed the port-resolution failure:\n%s", out)
	}
	if got := strings.TrimSpace(readFileOrEmpty(t, seen)); got != "start 0" {
		t.Fatalf("gc-beads-bd calls = %q, want %q\n%s", got, "start 0", out)
	}
}

// TestDoltStartOnStaleStateExitsWithProviderStatus pins that the start
// wrapper reports the provider's own status on stale state.
func TestDoltStartOnStaleStateExitsWithProviderStatus(t *testing.T) {
	root := repoRoot(t)
	cityPath := t.TempDir()
	stateFile := staleRuntimeStateCity(t, cityPath, 42534)

	scriptsDir := filepath.Join(cityPath, ".gc", "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatalf("mkdir fake gc-beads-bd dir: %v", err)
	}
	writeExecutable(t, filepath.Join(scriptsDir, "gc-beads-bd.sh"), "#!/bin/sh\nexit 2\n")

	cmd := exec.Command("sh", filepath.Join(root, "commands", "start", "run.sh"))
	cmd.Env = append(filteredEnv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_STATE_FILE="+stateFile,
		"PATH="+os.Getenv("PATH"),
	)
	out, err := cmd.CombinedOutput()
	if code := exitCode(t, err); code != 2 {
		t.Fatalf("gc dolt start exited %d, want the provider's 2\n%s", code, out)
	}
}

// TestRuntimeCommandsWithoutOptInStillExit78OnStaleState pins that a command
// that does not handle stale state itself keeps the fatal port resolution and
// its byte-identical error.
func TestRuntimeCommandsWithoutOptInStillExit78OnStaleState(t *testing.T) {
	root := repoRoot(t)
	cityPath := t.TempDir()
	stateFile := staleRuntimeStateCity(t, cityPath, 42534)

	scriptsDir := filepath.Join(cityPath, ".gc", "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatalf("mkdir fake gc-beads-bd dir: %v", err)
	}
	writeExecutable(t, filepath.Join(scriptsDir, "gc-beads-bd.sh"), "#!/bin/sh\nexit 0\n")

	cmd := exec.Command("sh", filepath.Join(root, "commands", "status", "run.sh"))
	cmd.Env = append(filteredEnv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_STATE_FILE="+stateFile,
		"PATH="+os.Getenv("PATH"),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	code := exitCode(t, cmd.Run())
	if code != 78 {
		t.Fatalf("gc dolt status exited %d, want 78\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	if want := expectedPortResolveError(stateFile, cityPath, "present but not running"); stderr.String() != want {
		t.Fatalf("gc dolt status stderr = %q, want %q", stderr.String(), want)
	}
}
