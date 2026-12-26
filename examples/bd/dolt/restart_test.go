//go:build unix

package dolt_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const restartScript = "commands/restart/run.sh"

// writeFakeBeadsBDForRestart writes a stub gc-beads-bd that records each
// invocation's first argument and exits with the code specified for that
// op. ops that aren't in opExitCodes exit 0.
func writeFakeBeadsBDForRestart(t *testing.T, cityPath string, opExitCodes map[string]int) string {
	t.Helper()
	scriptDir := filepath.Join(cityPath, ".gc", "scripts")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatalf("mkdir fake bd dir: %v", err)
	}
	logPath := filepath.Join(cityPath, "bd.log")
	var cases strings.Builder
	for op, code := range opExitCodes {
		fmt.Fprintf(&cases, "  %s) exit %d ;;\n", op, code)
	}
	body := `#!/bin/sh
printf '%s\n' "$1" >> "` + logPath + `"
case "$1" in
` + cases.String() + `  *) exit 0 ;;
esac
`
	if err := writeFixtureFile(filepath.Join(scriptDir, "gc-beads-bd.sh"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake bd script: %v", err)
	}
	enospcHelper := `#!/bin/sh
recovery_should_skip_due_to_enospc() {
  [ -n "${LOG_FILE:-}" ] && [ -r "$LOG_FILE" ] || return 1
  tail -n 1000 "$LOG_FILE" 2>/dev/null \
    | grep -qE 'no space left on device|copy_file_range:.*no space|ENOSPC' \
    || return 1
  return 0
}
`
	if err := os.WriteFile(filepath.Join(scriptDir, "dolt-enospc.sh"), []byte(enospcHelper), 0o644); err != nil {
		t.Fatalf("write fake enospc helper: %v", err)
	}
	return logPath
}

func runRestart(t *testing.T, cityPath, root string, port int) ([]byte, error) {
	t.Helper()
	return runRestartWithEnv(t, cityPath, root, []string{fmt.Sprintf("GC_DOLT_PORT=%d", port)})
}

func runRestartWithEnv(t *testing.T, cityPath, root string, extraEnv []string, args ...string) ([]byte, error) {
	t.Helper()
	script := filepath.Join(root, restartScript)
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Env = append(filteredEnv(
		"PATH", "GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER",
		"GC_DOLT_PASSWORD", "GC_DOLT_DATA_DIR", "GC_CITY_PATH", "GC_PACK_DIR",
		"GC_CITY_RUNTIME_DIR", "GC_PACK_STATE_DIR", "GC_DOLT_LOG_FILE",
		"GC_BEADS_BD_SCRIPT",
	),
		"PATH="+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	return cmd.CombinedOutput()
}

func TestRestartCallsStopThenStart_HappyPath(t *testing.T) {
	root := repoRoot(t)
	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	bdLog := writeFakeBeadsBDForRestart(t, cityPath, map[string]int{"stop": 0, "start": 0})

	out, err := runRestart(t, cityPath, root, port)
	if err != nil {
		t.Fatalf("gc dolt restart failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(bdLog)
	if err != nil {
		t.Fatalf("read fake bd log: %v", err)
	}
	got := strings.Join(strings.Fields(string(data)), " ")
	if got != "stop start" {
		t.Fatalf("expected ops in order 'stop start', got %q\noutput:\n%s", got, out)
	}
}

func TestRestartCallsStartWhenStopReportsNothingRunning(t *testing.T) {
	root := repoRoot(t)
	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	// op_stop exits 2 when no managed dolt PID is found. restart must
	// treat that as success and still invoke start.
	bdLog := writeFakeBeadsBDForRestart(t, cityPath, map[string]int{"stop": 2, "start": 0})

	out, err := runRestart(t, cityPath, root, port)
	if err != nil {
		t.Fatalf("gc dolt restart failed when stop reported nothing-running: %v\n%s", err, out)
	}

	data, err := os.ReadFile(bdLog)
	if err != nil {
		t.Fatalf("read fake bd log: %v", err)
	}
	got := strings.Join(strings.Fields(string(data)), " ")
	if got != "stop start" {
		t.Fatalf("expected ops in order 'stop start' (exit 2 on stop is recoverable), got %q\noutput:\n%s", got, out)
	}
}

func TestRestartDoesNotRequirePortWhenStopReportsNothingRunning(t *testing.T) {
	root := repoRoot(t)
	cityPath := t.TempDir()
	bdLog := writeFakeBeadsBDForRestart(t, cityPath, map[string]int{"stop": 2, "start": 0})

	out, err := runRestartWithEnv(t, cityPath, root, nil)
	if err != nil {
		t.Fatalf("gc dolt restart failed without a resolved runtime port: %v\n%s", err, out)
	}

	data, err := os.ReadFile(bdLog)
	if err != nil {
		t.Fatalf("read fake bd log: %v", err)
	}
	got := strings.Join(strings.Fields(string(data)), " ")
	if got != "stop start" {
		t.Fatalf("expected ops in order 'stop start' without a runtime port, got %q\noutput:\n%s", got, out)
	}
}

func TestRestartAbortsAndDoesNotStartWhenStopFails(t *testing.T) {
	root := repoRoot(t)
	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	// op_stop exit code 1 is the genuine-failure path (e.g., couldn't kill
	// the managed PID). restart must abort without calling start so the
	// operator can investigate.
	bdLog := writeFakeBeadsBDForRestart(t, cityPath, map[string]int{"stop": 1, "start": 0})

	out, err := runRestart(t, cityPath, root, port)
	if err == nil {
		t.Fatalf("gc dolt restart unexpectedly succeeded when stop failed:\n%s", out)
	}

	data, err := os.ReadFile(bdLog)
	if err != nil {
		t.Fatalf("read fake bd log: %v", err)
	}
	if strings.Contains(string(data), "start") {
		t.Fatalf("restart called start after stop failed; ops log:\n%s\noutput:\n%s", data, out)
	}
}

func TestRestartPropagatesStartFailureWithDiagnostic(t *testing.T) {
	root := repoRoot(t)
	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	bdLog := writeFakeBeadsBDForRestart(t, cityPath, map[string]int{"stop": 0, "start": 1})

	out, err := runRestart(t, cityPath, root, port)
	if err == nil {
		t.Fatalf("gc dolt restart unexpectedly succeeded when start failed:\n%s", out)
	}
	if !strings.Contains(string(out), "gc dolt restart: start failed (exit 1)") {
		t.Fatalf("restart did not report start failure; output:\n%s", out)
	}

	data, err := os.ReadFile(bdLog)
	if err != nil {
		t.Fatalf("read fake bd log: %v", err)
	}
	got := strings.Join(strings.Fields(string(data)), " ")
	if got != "stop start" {
		t.Fatalf("expected restart to attempt stop and start before reporting start failure, got %q\noutput:\n%s", got, out)
	}
}

func TestRestartRefusesRecentENOSPCUnlessForced(t *testing.T) {
	root := repoRoot(t)
	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	bdLog := writeFakeBeadsBDForRestart(t, cityPath, map[string]int{"stop": 0, "start": 0})
	logPath := filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt", "dolt.log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatalf("mkdir dolt log dir: %v", err)
	}
	if err := os.WriteFile(logPath, []byte("fatal: no space left on device\n"), 0o644); err != nil {
		t.Fatalf("write dolt log: %v", err)
	}

	out, err := runRestart(t, cityPath, root, port)
	if err == nil {
		t.Fatalf("gc dolt restart unexpectedly ignored recent ENOSPC:\n%s", out)
	}
	if !strings.Contains(string(out), "recent Dolt log shows ENOSPC") {
		t.Fatalf("restart did not explain ENOSPC refusal; output:\n%s", out)
	}
	if data, err := os.ReadFile(bdLog); err == nil && strings.TrimSpace(string(data)) != "" {
		t.Fatalf("restart invoked gc-beads-bd despite ENOSPC refusal; ops log:\n%s\noutput:\n%s", data, out)
	}

	out, err = runRestartWithEnv(t, cityPath, root, []string{fmt.Sprintf("GC_DOLT_PORT=%d", port)}, "--force")
	if err != nil {
		t.Fatalf("gc dolt restart --force failed despite fake stop/start success: %v\n%s", err, out)
	}
	data, err := os.ReadFile(bdLog)
	if err != nil {
		t.Fatalf("read fake bd log: %v", err)
	}
	got := strings.Join(strings.Fields(string(data)), " ")
	if got != "stop start" {
		t.Fatalf("expected forced restart to call stop then start, got %q\noutput:\n%s", got, out)
	}
}

// TestRestartTreatsLoopbackAndWildcardHostsAsLocalManaged pins the P0.5
// host-classification contract: the managed-server bind default is
// 127.0.0.1, and 0.0.0.0 remains the explicit wildcard opt-out — both must
// be treated as a GC-managed local server (restart proceeds), exactly like
// an unset GC_DOLT_HOST. Without 127.0.0.1 in the local set, adopting the
// loopback bind default would break managed-server detection.
func TestRestartTreatsLoopbackAndWildcardHostsAsLocalManaged(t *testing.T) {
	root := repoRoot(t)

	for _, host := range []string{"127.0.0.1", "0.0.0.0", "localhost", "::1"} {
		t.Run(host, func(t *testing.T) {
			port, cleanup := startReachableTCPListener(t)
			defer cleanup()

			cityPath := t.TempDir()
			bdLog := writeFakeBeadsBDForRestart(t, cityPath, map[string]int{"stop": 0, "start": 0})

			out, err := runRestartWithEnv(t, cityPath, root, []string{
				fmt.Sprintf("GC_DOLT_PORT=%d", port),
				"GC_DOLT_HOST=" + host,
			})
			if err != nil {
				t.Fatalf("gc dolt restart refused GC_DOLT_HOST=%s as if remote: %v\n%s", host, err, out)
			}

			data, err := os.ReadFile(bdLog)
			if err != nil {
				t.Fatalf("read fake bd log: %v", err)
			}
			got := strings.Join(strings.Fields(string(data)), " ")
			if got != "stop start" {
				t.Fatalf("expected ops in order 'stop start' for local host %s, got %q\noutput:\n%s", host, got, out)
			}
		})
	}
}

func TestRestartRejectsRemoteHostWithDiagnostic(t *testing.T) {
	root := repoRoot(t)
	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	bdLog := writeFakeBeadsBDForRestart(t, cityPath, map[string]int{"stop": 0, "start": 0})

	out, err := runRestartWithEnv(t, cityPath, root, []string{
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_HOST=example.internal",
	})
	if err == nil {
		t.Fatalf("gc dolt restart unexpectedly succeeded for a remote host:\n%s", out)
	}
	if !strings.Contains(string(out), "gc dolt restart: not supported for remote dolt servers") {
		t.Fatalf("restart did not explain remote-host refusal; output:\n%s", out)
	}
	if data, err := os.ReadFile(bdLog); err == nil && strings.TrimSpace(string(data)) != "" {
		t.Fatalf("restart invoked gc-beads-bd despite remote-host refusal; ops log:\n%s\noutput:\n%s", data, out)
	}
}

// TestRestartENOSPCRefusalLiftsOnceDiskSpaceIsBack runs gc dolt restart with
// the real dolt-enospc.sh helper and a fake df: ENOSPC evidence refuses the
// restart while the data dir is short of space, and no longer refuses once
// space is back. df must be asked about GC_DOLT_DATA_DIR, not the log's
// directory.
func TestRestartENOSPCRefusalLiftsOnceDiskSpaceIsBack(t *testing.T) {
	root := repoRoot(t)
	helper, err := os.ReadFile(filepath.Join(root, "..", "assets", "scripts", "dolt-enospc.sh"))
	if err != nil {
		t.Fatalf("read real enospc helper: %v", err)
	}
	const gib = 1 << 20 // in the 1024-byte blocks df -Pk reports
	for _, tc := range []struct {
		name       string
		availKB    int
		wantRefuse bool
	}{
		{name: "disk still short", availKB: gib, wantRefuse: true},
		{name: "space is back", availKB: 3 * gib, wantRefuse: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			port, cleanup := startReachableTCPListener(t)
			defer cleanup()

			cityPath := t.TempDir()
			bdLog := writeFakeBeadsBDForRestart(t, cityPath, map[string]int{"stop": 0, "start": 0})
			// Replace the stub helper with the real one.
			if err := os.WriteFile(filepath.Join(cityPath, ".gc", "scripts", "dolt-enospc.sh"), helper, 0o644); err != nil {
				t.Fatalf("write real enospc helper: %v", err)
			}
			logPath := filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt", "dolt.log")
			if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
				t.Fatalf("mkdir dolt log dir: %v", err)
			}
			if err := os.WriteFile(logPath, []byte("fatal: no space left on device\n"), 0o644); err != nil {
				t.Fatalf("write dolt log: %v", err)
			}
			dataDir := filepath.Join(cityPath, "dolt-data")
			if err := os.MkdirAll(dataDir, 0o755); err != nil {
				t.Fatalf("mkdir data dir: %v", err)
			}
			binDir := filepath.Join(cityPath, "bin")
			if err := os.MkdirAll(binDir, 0o755); err != nil {
				t.Fatalf("mkdir bin: %v", err)
			}
			dfLog := filepath.Join(cityPath, "df.log")
			writeExecutable(t, filepath.Join(binDir, "df"), fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do last=$arg; done
printf '%%s\n' "$last" >> %q
echo "Filesystem 1024-blocks Used Available Capacity Mounted on"
echo "/dev/fake 99999999 1 %d 1%% /"
`, dfLog, tc.availKB))

			out, err := runRestartWithEnv(t, cityPath, root, []string{
				fmt.Sprintf("GC_DOLT_PORT=%d", port),
				"GC_DOLT_DATA_DIR=" + dataDir,
				"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
			})
			ops, _ := os.ReadFile(bdLog)
			gotOps := strings.Join(strings.Fields(string(ops)), " ")
			if tc.wantRefuse {
				if err == nil || !strings.Contains(string(out), "recent Dolt log shows ENOSPC") {
					t.Fatalf("restart with the disk short did not refuse (err=%v):\n%s", err, out)
				}
				if !strings.HasPrefix(string(out), "gc dolt restart: recent Dolt log shows ENOSPC") {
					t.Fatalf("refusal does not start with the ENOSPC prefix:\n%s", out)
				}
				for _, want := range []string{dataDir, fmt.Sprint(tc.availKB * 1024), "2147483648"} {
					if !strings.Contains(string(out), want) {
						t.Errorf("refusal does not state %q:\n%s", want, out)
					}
				}
				if gotOps != "" {
					t.Fatalf("restart invoked gc-beads-bd despite ENOSPC refusal: %q\n%s", gotOps, out)
				}
			} else {
				if err != nil {
					t.Fatalf("restart with space back failed without --force: %v\n%s", err, out)
				}
				if gotOps != "stop start" {
					t.Fatalf("expected restart to call stop then start, got %q\n%s", gotOps, out)
				}
			}
			dfArgs, err := os.ReadFile(dfLog)
			if err != nil {
				t.Fatalf("df was never called: %v\n%s", err, out)
			}
			if got := strings.TrimSpace(string(dfArgs)); got != dataDir {
				t.Fatalf("df measured %q, want GC_DOLT_DATA_DIR %q", got, dataDir)
			}
		})
	}
}

// TestRestartENOSPCMeasuresTheCityBeadsStoreWithoutDataDirOverride pins that,
// with GC_DOLT_DATA_DIR unset, the ENOSPC guard measures the same data
// directory the fsync-stall guard resolves (the city's .beads/dolt when it
// exists), not the log's directory.
func TestRestartENOSPCMeasuresTheCityBeadsStoreWithoutDataDirOverride(t *testing.T) {
	root := repoRoot(t)
	helper, err := os.ReadFile(filepath.Join(root, "..", "assets", "scripts", "dolt-enospc.sh"))
	if err != nil {
		t.Fatalf("read real enospc helper: %v", err)
	}
	const gib = 1 << 20 // in the 1024-byte blocks df -Pk reports
	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	bdLog := writeFakeBeadsBDForRestart(t, cityPath, map[string]int{"stop": 0, "start": 0})
	if err := os.WriteFile(filepath.Join(cityPath, ".gc", "scripts", "dolt-enospc.sh"), helper, 0o644); err != nil {
		t.Fatalf("write real enospc helper: %v", err)
	}
	logPath := filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt", "dolt.log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatalf("mkdir dolt log dir: %v", err)
	}
	if err := os.WriteFile(logPath, []byte("fatal: no space left on device\n"), 0o644); err != nil {
		t.Fatalf("write dolt log: %v", err)
	}
	dataDir := filepath.Join(cityPath, ".beads", "dolt")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}
	binDir := filepath.Join(cityPath, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	dfLog := filepath.Join(cityPath, "df.log")
	writeExecutable(t, filepath.Join(binDir, "df"), fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do last=$arg; done
printf '%%s\n' "$last" >> %q
echo "Filesystem 1024-blocks Used Available Capacity Mounted on"
echo "/dev/fake 99999999 1 %d 1%% /"
`, dfLog, gib))

	out, err := runRestartWithEnv(t, cityPath, root, []string{
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	})
	if err == nil || !strings.Contains(string(out), "recent Dolt log shows ENOSPC") {
		t.Fatalf("restart with the disk short did not refuse (err=%v):\n%s", err, out)
	}
	if ops, _ := os.ReadFile(bdLog); strings.TrimSpace(string(ops)) != "" {
		t.Fatalf("restart invoked gc-beads-bd despite ENOSPC refusal: %q\n%s", ops, out)
	}
	dfArgs, err := os.ReadFile(dfLog)
	if err != nil {
		t.Fatalf("df was never called: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(dfArgs)); got != dataDir {
		t.Fatalf("df measured %q, want the city beads store %q", got, dataDir)
	}
}
