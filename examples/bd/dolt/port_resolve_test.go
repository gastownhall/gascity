//go:build unix

package dolt_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPortResolveOrDieEnvOverride(t *testing.T) {
	result := runPortResolveOrDie(t, portResolveCase{
		stateFile: filepath.Join(t.TempDir(), "missing-state.json"),
		dataDir:   filepath.Join(t.TempDir(), "data"),
		cityPath:  t.TempDir(),
		env:       []string{"GC_DOLT_PORT=4242"},
	})

	assertPortResolveResult(t, result, 0, "4242\n", "")
}

func TestPortResolveOrDieDiscoverySuccess(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "dolt-state.json")
	dataDir := filepath.Join(t.TempDir(), "d")
	cityPath := t.TempDir()
	if err := os.WriteFile(stateFile, []byte(fmt.Sprintf(
		`{"running":true,"pid":%d,"port":47823,"data_dir":%q}`,
		os.Getpid(),
		dataDir,
	)), 0o644); err != nil {
		t.Fatalf("write state fixture: %v", err)
	}

	result := runPortResolveOrDie(t, portResolveCase{
		stateFile:   stateFile,
		dataDir:     dataDir,
		cityPath:    cityPath,
		managedPort: "47823",
	})

	assertPortResolveResult(t, result, 0, "47823\n", "")
}

func TestPortResolveOrDieProviderDiscoverySuccess(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "dolt-state.json")
	providerStateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	dataDir := filepath.Join(t.TempDir(), "d")
	cityPath := t.TempDir()
	if err := os.WriteFile(stateFile, []byte(`{"running":false}`), 0o644); err != nil {
		t.Fatalf("write state fixture: %v", err)
	}
	if err := os.WriteFile(providerStateFile, []byte(fmt.Sprintf(
		`{"running":true,"pid":%d,"port":47824,"data_dir":%q}`,
		os.Getpid(),
		dataDir,
	)), 0o644); err != nil {
		t.Fatalf("write provider state fixture: %v", err)
	}

	result := runPortResolveOrDie(t, portResolveCase{
		stateFile:           stateFile,
		providerStateFile:   providerStateFile,
		dataDir:             dataDir,
		cityPath:            cityPath,
		providerManagedPort: "47824",
	})

	assertPortResolveResult(t, result, 0, "47824\n", "")
}

func TestPortResolveOrDieExplicitStateSkipsProviderFallback(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "dolt-state.json")
	providerStateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	cityPath := t.TempDir()

	result := runPortResolveOrDie(t, portResolveCase{
		stateFile:           stateFile,
		providerStateFile:   providerStateFile,
		dataDir:             filepath.Join(t.TempDir(), "data"),
		cityPath:            cityPath,
		providerManagedPort: "47824",
		env:                 []string{"GC_DOLT_STATE_FILE=" + stateFile},
	})

	assertPortResolveResult(t, result, 78, "", expectedPortResolveError(stateFile, cityPath, "missing"))
}

func TestPortResolveOrDieMissingState(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "dolt-state.json")
	cityPath := t.TempDir()

	result := runPortResolveOrDie(t, portResolveCase{
		stateFile: stateFile,
		dataDir:   filepath.Join(t.TempDir(), "data"),
		cityPath:  cityPath,
	})

	assertPortResolveResult(t, result, 78, "", expectedPortResolveError(stateFile, cityPath, "missing"))
}

func TestPortResolveOrDieStatePresentNotRunning(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "dolt-state.json")
	cityPath := t.TempDir()
	if err := os.WriteFile(stateFile, []byte(`{"running":false}`), 0o644); err != nil {
		t.Fatalf("write state fixture: %v", err)
	}

	result := runPortResolveOrDie(t, portResolveCase{
		stateFile: stateFile,
		dataDir:   filepath.Join(t.TempDir(), "data"),
		cityPath:  cityPath,
	})

	assertPortResolveResult(t, result, 78, "", expectedPortResolveError(stateFile, cityPath, "present but not running"))
}

func TestPortResolveOrDieExit78OnEmptyState(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "dolt-state.json")
	dataDir := filepath.Join(t.TempDir(), "d")
	cityPath := t.TempDir()
	if err := os.WriteFile(stateFile, []byte(fmt.Sprintf(
		`{"running":true,"pid":99999999,"port":47823,"data_dir":%q}`,
		dataDir,
	)), 0o644); err != nil {
		t.Fatalf("write state fixture: %v", err)
	}

	result := runPortResolveOrDie(t, portResolveCase{
		stateFile: stateFile,
		dataDir:   dataDir,
		cityPath:  cityPath,
	})

	assertPortResolveResult(t, result, 78, "", expectedPortResolveError(stateFile, cityPath, "present but not running"))
}

func TestRuntimeShUsesPortResolve(t *testing.T) {
	root := repoRoot(t)
	assertScriptSourcesPortResolveOnce(t, filepath.Join(root, "assets", "scripts", "runtime.sh"))
}

// writeStaleRuntimeStateCity creates a city whose dolt-state.json records
// running:true with an already-reaped pid, port 42534 and the city's managed
// data dir — the state a crashed managed server leaves behind (#7294).
func writeStaleRuntimeStateCity(t *testing.T) (cityPath string, deadPID int) {
	t.Helper()
	cityPath = t.TempDir()
	stateDir := filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt")
	dataDir := filepath.Join(cityPath, ".beads", "dolt")
	scriptsDir := filepath.Join(cityPath, ".gc", "scripts")
	for _, dir := range []string{stateDir, dataDir, scriptsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatalf("run short-lived process: %v", err)
	}
	deadPID = dead.Process.Pid
	state := fmt.Sprintf(`{"running":true,"pid":%d,"port":42534,"data_dir":%q,"started_at":"2026-10-07T04:14:28Z"}`, deadPID, dataDir)
	if err := os.WriteFile(filepath.Join(stateDir, "dolt-state.json"), []byte(state), 0o644); err != nil {
		t.Fatalf("write stale state: %v", err)
	}
	return cityPath, deadPID
}

// TestDoltStartReachesProviderOnStaleRunningState pins gastownhall/gascity#7294
// root cause 2: after the managed server dies, dolt-state.json still says
// running:true with the dead pid. `gc dolt start` is the operator's recovery
// command, so it must still delegate to the provider's start op (which handles
// stale state) instead of exiting 78 while sourcing runtime.sh.
func TestDoltStartReachesProviderOnStaleRunningState(t *testing.T) {
	root := repoRoot(t)
	cityPath := t.TempDir()
	stateDir := filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt")
	dataDir := filepath.Join(cityPath, ".beads", "dolt")
	scriptsDir := filepath.Join(cityPath, ".gc", "scripts")
	for _, dir := range []string{stateDir, dataDir, scriptsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatalf("run short-lived process: %v", err)
	}
	deadPID := dead.Process.Pid
	state := fmt.Sprintf(`{"running":true,"pid":%d,"port":42534,"data_dir":%q,"started_at":"2026-10-07T04:14:28Z"}`, deadPID, dataDir)
	if err := os.WriteFile(filepath.Join(stateDir, "dolt-state.json"), []byte(state), 0o644); err != nil {
		t.Fatalf("write stale state: %v", err)
	}

	seen := filepath.Join(cityPath, "provider-calls.log")
	writeExecutable(t, filepath.Join(scriptsDir, "gc-beads-bd.sh"),
		"#!/bin/sh\nprintf '%s\\n' \"$1\" >> '"+seen+"'\n")

	cmd := exec.Command("sh", filepath.Join(root, "commands", "start", "run.sh"))
	cmd.Env = append(filteredEnv("GC_CITY_PATH", "GC_PACK_DIR", "GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_STATE_FILE", "GC_DOLT_DATA_DIR", "PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"PATH="+os.Getenv("PATH"),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt start on stale running:true state (dead pid %d) failed: %v\n%s", deadPID, err, out)
	}
	if got := strings.TrimSpace(readFileOrEmpty(t, seen)); got != "start" {
		t.Fatalf("provider calls = %q, want %q\n%s", got, "start", out)
	}
}

// TestDoltStartDelegatesWhenRuntimeStateIsStale is AC-1 of the #7294 fix:
// gc dolt start opts into handling stale managed state itself, so on a stale
// running:true record with no GC_DOLT_PORT it reaches gc-beads-bd start with
// the no-limit journal-restore timeout and exits with the provider's status
// instead of dying in runtime.sh's source-time port resolution.
func TestDoltStartDelegatesWhenRuntimeStateIsStale(t *testing.T) {
	root := repoRoot(t)
	cityPath, deadPID := writeStaleRuntimeStateCity(t)

	seen := filepath.Join(cityPath, "provider-calls.log")
	writeExecutable(t, filepath.Join(cityPath, ".gc", "scripts", "gc-beads-bd.sh"),
		"#!/bin/sh\nprintf '%s %s\\n' \"$1\" \"${GC_DOLT_JOURNAL_RESTORE_TIMEOUT_SECONDS-unset}\" >> '"+seen+"'\nexit 3\n")

	cmd := exec.Command("sh", filepath.Join(root, "commands", "start", "run.sh"))
	cmd.Env = append(filteredEnv("GC_CITY_PATH", "GC_PACK_DIR", "GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_STATE_FILE", "GC_DOLT_DATA_DIR", "PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"PATH="+os.Getenv("PATH"),
	)
	out, err := cmd.CombinedOutput()
	exitErr := &exec.ExitError{}
	if errors.As(err, &exitErr) {
		if exitErr.ExitCode() != 3 {
			t.Fatalf("gc dolt start on stale state (dead pid %d) exited %d, want the provider's status 3\n%s", deadPID, exitErr.ExitCode(), out)
		}
	} else {
		t.Fatalf("gc dolt start on stale running:true state (dead pid %d) failed: %v\n%s", deadPID, err, out)
	}
	if got := strings.TrimSpace(readFileOrEmpty(t, seen)); got != "start 0" {
		t.Fatalf("provider calls = %q, want %q\n%s", got, "start 0", out)
	}
	if strings.Contains(string(out), "cannot resolve runtime port") {
		t.Fatalf("gc dolt start printed the fatal port-resolution error on stale state:\n%s", out)
	}
}

// TestRuntimeCommandWithoutStaleOptInStillExits78 is AC-4 of the #7294 fix:
// GC_DOLT_STALE_STATE_HANDLED is an explicit opt-in, so a command that does
// not set it — gc dolt status — keeps the pre-fix source-time failure on
// stale state: exit 78 with the byte-identical cannot-resolve-runtime-port
// template, before any command body runs.
func TestRuntimeCommandWithoutStaleOptInStillExits78(t *testing.T) {
	root := repoRoot(t)
	cityPath, deadPID := writeStaleRuntimeStateCity(t)

	cmd := exec.Command("sh", filepath.Join(root, "commands", "status", "run.sh"))
	cmd.Env = append(filteredEnv("GC_CITY_PATH", "GC_PACK_DIR", "GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_STATE_FILE", "GC_DOLT_DATA_DIR", "PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"PATH="+os.Getenv("PATH"),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exitErr := &exec.ExitError{}
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 78 {
		t.Fatalf("gc dolt status without the stale-state opt-in on stale state (dead pid %d) exit = %v, want 78\nstdout:\n%s\nstderr:\n%s", deadPID, err, stdout.String(), stderr.String())
	}
	stateFile := filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt", "dolt-state.json")
	want := expectedPortResolveErrorWithProvider(stateFile, cityPath, runtimeStateFileStatus(t, stateFile))
	if stderr.String() != want {
		t.Fatalf("stderr = %q, want the byte-identical template:\n%s", stderr.String(), want)
	}
	if stdout.String() != "" {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
}

type portResolveCase struct {
	stateFile           string
	providerStateFile   string
	dataDir             string
	cityPath            string
	managedPort         string
	providerManagedPort string
	env                 []string
}

type portResolveResult struct {
	code   int
	stdout string
	stderr string
}

func runPortResolveOrDie(t *testing.T, tc portResolveCase) portResolveResult {
	t.Helper()
	root := repoRoot(t)
	driver := fmt.Sprintf(`
managed_runtime_port() {
    if [ "$1" = "$STATE_FILE" ] && [ -n "${TEST_MANAGED_PORT:-}" ]; then
        printf '%%s\n' "$TEST_MANAGED_PORT"
        return 0
    fi
    if [ -n "${PROVIDER_STATE_FILE:-}" ] && [ "$1" = "$PROVIDER_STATE_FILE" ] && [ -n "${TEST_PROVIDER_MANAGED_PORT:-}" ]; then
        printf '%%s\n' "$TEST_PROVIDER_MANAGED_PORT"
        return 0
    fi
    return 0
}
. %s
if [ -n "${PROVIDER_STATE_FILE:-}" ]; then
    resolve_dolt_port_or_die "$STATE_FILE" "$PROVIDER_STATE_FILE" "$DATA_DIR" "$CITY_PATH"
else
    resolve_dolt_port_or_die "$STATE_FILE" "$DATA_DIR" "$CITY_PATH"
fi
`, shellQuote(filepath.Join(root, "assets", "scripts", "port_resolve.sh")))

	cmd := exec.Command("sh", "-c", driver)
	cmd.Env = filteredEnv("GC_DOLT_PORT", "GC_DOLT_STATE_FILE", "STATE_FILE", "PROVIDER_STATE_FILE", "DATA_DIR", "CITY_PATH", "TEST_MANAGED_PORT", "TEST_PROVIDER_MANAGED_PORT")
	cmd.Env = append(cmd.Env,
		"STATE_FILE="+tc.stateFile,
		"PROVIDER_STATE_FILE="+tc.providerStateFile,
		"DATA_DIR="+tc.dataDir,
		"CITY_PATH="+tc.cityPath,
		"TEST_MANAGED_PORT="+tc.managedPort,
		"TEST_PROVIDER_MANAGED_PORT="+tc.providerManagedPort,
	)
	cmd.Env = append(cmd.Env, tc.env...)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		exitErr := &exec.ExitError{}
		ok := errors.As(err, &exitErr)
		if !ok {
			t.Fatalf("port_resolve driver failed to run: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
		}
		code = exitErr.ExitCode()
	}
	return portResolveResult{
		code:   code,
		stdout: stdout.String(),
		stderr: stderr.String(),
	}
}

func assertPortResolveResult(t *testing.T, got portResolveResult, wantCode int, wantStdout, wantStderr string) {
	t.Helper()
	if got.code != wantCode {
		t.Fatalf("exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s", got.code, wantCode, got.stdout, got.stderr)
	}
	if got.stdout != wantStdout {
		t.Fatalf("stdout = %q, want %q\nstderr:\n%s", got.stdout, wantStdout, got.stderr)
	}
	if got.stderr != wantStderr {
		t.Fatalf("stderr = %q, want %q", got.stderr, wantStderr)
	}
}

func expectedPortResolveError(stateFile, cityPath, stateStatus string) string {
	return fmt.Sprintf(`gc dolt: cannot resolve runtime port
  state_file: %s (%s)
  city_path:  %s
  consulted:  GC_DOLT_PORT (unset), GC_DOLT_STATE_FILE
  remediation: run `+"`"+`gc start`+"`"+` to bring up the city, or set
               GC_DOLT_PORT explicitly to an already-running
               server.
`, stateFile, stateStatus, cityPath)
}

// runtimeStateFileStatus mirrors resolve_dolt_port_or_die's state-file
// status line: "missing" when the file is absent, "present but not running"
// when it exists.
func runtimeStateFileStatus(t *testing.T, stateFile string) string {
	t.Helper()
	if _, err := os.Stat(stateFile); err != nil {
		return "missing"
	}
	return "present but not running"
}

func expectedPortResolveErrorWithProvider(stateFile, cityPath, stateStatus string) string {
	return fmt.Sprintf(`gc dolt: cannot resolve runtime port
  state_file: %s (%s)
  city_path:  %s
  consulted:  GC_DOLT_PORT (unset), GC_DOLT_STATE_FILE, dolt-provider-state.json
  remediation: run `+"`"+`gc start`+"`"+` to bring up the city, or set
               GC_DOLT_PORT explicitly to an already-running
               server.
`, stateFile, stateStatus, cityPath)
}

func assertScriptSourcesPortResolveOnce(t *testing.T, scriptPath string) {
	t.Helper()
	data, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read %s: %v", scriptPath, err)
	}
	re := regexp.MustCompile(`(?m)^\.\s+.*port_resolve\.sh`)
	matches := re.FindAllString(string(data), -1)
	if len(matches) != 1 {
		t.Fatalf("%s port_resolve.sh source count = %d, want 1\nmatches: %s", scriptPath, len(matches), strings.Join(matches, "\n"))
	}
}
