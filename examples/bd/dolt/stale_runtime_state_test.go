//go:build unix

package dolt_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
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
		pid:     reapedChildPID(t),
		port:    port,
	})
	return filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt", "dolt-state.json")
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

	cmd := newPackScriptCmd(root, "commands/start/run.sh", append(filteredEnv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_STATE_FILE="+stateFile,
		"PATH="+os.Getenv("PATH"),
	))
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

	cmd := newPackScriptCmd(root, "commands/start/run.sh", append(filteredEnv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_STATE_FILE="+stateFile,
		"PATH="+os.Getenv("PATH"),
	))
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

	cmd := newPackScriptCmd(root, "commands/status/run.sh", append(filteredEnv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_STATE_FILE="+stateFile,
		"PATH="+os.Getenv("PATH"),
	))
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

// staleHealthReport is the server section of `gc dolt health --json` that
// the stale-state tests read.
type staleHealthReport struct {
	Server struct {
		Running       bool `json:"running"`
		Reachable     bool `json:"reachable"`
		External      bool `json:"external"`
		PID           int  `json:"pid"`
		Port          int  `json:"port"`
		LatencyMS     int  `json:"latency_ms"`
		PortHolderPID *int `json:"port_holder_pid"`
	} `json:"server"`
}

// staleHealthEnv returns the environment for running the health command
// against cityPath's stale state file, with a gc that fails (so rig
// discovery falls back to the filesystem) and a dolt that logs every
// invocation to the returned file and fails.
func staleHealthEnv(t *testing.T, root, cityPath, stateFile string) ([]string, string) {
	t.Helper()
	binDir := t.TempDir()
	doltCalls := filepath.Join(t.TempDir(), "dolt-calls.log")
	writeExecutable(t, filepath.Join(binDir, "gc"), "#!/bin/sh\nexit 1\n")
	writeExecutable(t, filepath.Join(binDir, "dolt"),
		"#!/bin/sh\nprintf '%s\\n' \"$*\" >> '"+doltCalls+"'\nexit 1\n")
	env := append(filteredEnv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_STATE_FILE="+stateFile,
		"GC_HEALTH_SKIP_ZOMBIE_SCAN=1",
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	return env, doltCalls
}

// closedLoopbackPort returns a loopback port nothing listens on: the port
// of a listener that has been closed.
func closedLoopbackPort(t *testing.T) int {
	t.Helper()
	port, closeListener := startReachableTCPListener(t)
	closeListener()
	return port
}

// runStaleHealthJSON runs `gc dolt health --json`, requires exit 0 and a
// report that validates against the command's result schema, and returns
// the raw report with its server section.
func runStaleHealthJSON(t *testing.T, root string, env []string) ([]byte, staleHealthReport) {
	t.Helper()
	cmd := newHealthScriptCmd(root, env, "--json")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if code := exitCode(t, err); code != 0 {
		t.Fatalf("gc dolt health --json on stale state exited %d, want 0\nstdout:\n%s\nstderr:\n%s", code, out, stderr.String())
	}
	validateHealthReportSchema(t, root, out)
	var report staleHealthReport
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("parse health JSON: %v\n%s", err, out)
	}
	return out, report
}

// validateHealthReportSchema validates a `gc dolt health --json` report
// against commands/health/schemas/result.schema.json.
func validateHealthReportSchema(t *testing.T, root string, report []byte) {
	t.Helper()
	schemaRaw, err := os.ReadFile(filepath.Join(root, "commands", "health", "schemas", "result.schema.json"))
	if err != nil {
		t.Fatalf("read health result schema: %v", err)
	}
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaRaw))
	if err != nil {
		t.Fatalf("parse health result schema: %v", err)
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(report))
	if err != nil {
		t.Fatalf("parse health report: %v\n%s", err, report)
	}
	compiler := jsonschema.NewCompiler()
	const schemaURL = "dolt/health/result.schema.json"
	if err := compiler.AddResource(schemaURL, schemaDoc); err != nil {
		t.Fatalf("add health result schema: %v", err)
	}
	compiled, err := compiler.Compile(schemaURL)
	if err != nil {
		t.Fatalf("compile health result schema: %v", err)
	}
	if err := compiled.Validate(instance); err != nil {
		t.Fatalf("health report does not validate: %v\n%s", err, report)
	}
}

// TestHealthScriptReportsStaleRuntimeStateAsUnreachable pins that
// `gc dolt health` reports a dead managed server against the port its stale
// state records, instead of exiting 78 before the dolt-health order gets a
// report.
func TestHealthScriptReportsStaleRuntimeStateAsUnreachable(t *testing.T) {
	root := repoRoot(t)
	cityPath := t.TempDir()
	port := closedLoopbackPort(t)
	stateFile := staleRuntimeStateCity(t, cityPath, port)
	env, doltCalls := staleHealthEnv(t, root, cityPath, stateFile)

	out, report := runStaleHealthJSON(t, root, env)
	if calls := readFileOrEmpty(t, doltCalls); strings.Contains(calls, fmt.Sprintf("--port %d", port)) {
		t.Fatalf("health sent dolt to the recorded port of a stale state:\n%s", calls)
	}
	server := report.Server
	if server.Running || server.Reachable || server.PID != 0 || server.Port != port {
		t.Fatalf("server = running=%t reachable=%t pid=%d port=%d, want running=false reachable=false pid=0 port=%d\n%s",
			server.Running, server.Reachable, server.PID, server.Port, port, out)
	}
	if server.PortHolderPID == nil || *server.PortHolderPID != 0 {
		t.Fatalf("server.port_holder_pid = %v, want 0 with nothing on the recorded port\n%s", server.PortHolderPID, out)
	}

	human := newHealthScriptCmd(root, env)
	humanOut, err := human.CombinedOutput()
	if code := exitCode(t, err); code != 1 {
		t.Fatalf("gc dolt health on stale state exited %d, want 1\n%s", code, humanOut)
	}
	want := fmt.Sprintf("Server: not running (managed runtime state is stale; recorded port %d)\n", port)
	if !strings.Contains(string(humanOut), want) {
		t.Fatalf("gc dolt health output missing %q:\n%s", want, humanOut)
	}
}

// TestHealthScriptStaleStateWithoutRecordedPortReportsPortZero pins that a
// stale state the command cannot take a port from still yields a report.
func TestHealthScriptStaleStateWithoutRecordedPortReportsPortZero(t *testing.T) {
	root := repoRoot(t)
	cityPath := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "dolt-state.json")
	writeRuntimeStateFileForScript(t, cityPath, "dolt-state.json", runtimeStateForScript{running: true, pid: reapedChildPID(t), port: 42534})
	if err := os.WriteFile(stateFile, []byte(fmt.Sprintf(
		`{"running":true,"pid":%d,"port":42534,"data_dir":%q}`, reapedChildPID(t), filepath.Join(t.TempDir(), "foreign"),
	)), 0o644); err != nil {
		t.Fatalf("write foreign stale state: %v", err)
	}
	env, _ := staleHealthEnv(t, root, cityPath, stateFile)

	out, report := runStaleHealthJSON(t, root, env)
	if report.Server.Running || report.Server.Reachable || report.Server.Port != 0 {
		t.Fatalf("server = running=%t reachable=%t port=%d, want running=false reachable=false port=0\n%s",
			report.Server.Running, report.Server.Reachable, report.Server.Port, out)
	}
}

// TestHealthScriptStaleStateNamesRecordedPortHolder pins that, while the
// managed state is stale, a foreign listener on the recorded port is named
// in the report and in the dolt-health order's failure message, and is never
// SQL-probed: a squatter answering SELECT 1 would make the outage look
// healthy. An inherited GC_DOLT_PORT that only repeats the recorded port is a
// copy of the dead server's endpoint, so it changes none of that.
func TestHealthScriptStaleStateNamesRecordedPortHolder(t *testing.T) {
	for _, tc := range []struct {
		name          string
		seedsRecorded bool
	}{
		{name: "GC_DOLT_PORT unset"},
		{name: "GC_DOLT_PORT repeats the recorded port", seedsRecorded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := repoRoot(t)
			cityPath := t.TempDir()
			port, closeListener := startReachableTCPListener(t)
			t.Cleanup(closeListener)
			stateFile := staleRuntimeStateCity(t, cityPath, port)
			env, doltCalls := staleHealthEnv(t, root, cityPath, stateFile)
			if tc.seedsRecorded {
				env = append(env, fmt.Sprintf("GC_DOLT_PORT=%d", port))
			}

			out, report := runStaleHealthJSON(t, root, env)
			server := report.Server
			if server.Running || server.Reachable || server.Port != port {
				t.Fatalf("server = running=%t reachable=%t port=%d, want running=false reachable=false port=%d\n%s",
					server.Running, server.Reachable, server.Port, port, out)
			}
			if server.PortHolderPID == nil || *server.PortHolderPID != os.Getpid() {
				t.Fatalf("server.port_holder_pid = %v, want the listener's pid %d\n%s", server.PortHolderPID, os.Getpid(), out)
			}
			if calls := readFileOrEmpty(t, doltCalls); strings.Contains(calls, fmt.Sprintf("--port %d", port)) {
				t.Fatalf("health sent dolt to the recorded port of a stale state:\n%s", calls)
			}

			check := newPackScriptCmd(root, "commands/health-check/run.sh", env)
			check.Stdin = bytes.NewReader(out)
			var stderr bytes.Buffer
			check.Stderr = &stderr
			if code := exitCode(t, check.Run()); code != 1 {
				t.Fatalf("health-check exited %d, want 1\nstderr:\n%s", code, stderr.String())
			}
			for _, want := range []string{fmt.Sprintf("port=%d", port), fmt.Sprintf("port_holder_pid=%d", os.Getpid())} {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("health-check stderr missing %q:\n%s", want, stderr.String())
				}
			}
		})
	}
}

// TestHealthScriptStaleStateProbesAnotherSeededPort pins that a GC_DOLT_PORT
// naming another port than the stale state recorded stays the endpoint
// health probes: the operator pointed it at a server of their own.
func TestHealthScriptStaleStateProbesAnotherSeededPort(t *testing.T) {
	root := repoRoot(t)
	cityPath := t.TempDir()
	recorded := closedLoopbackPort(t)
	seeded, closeListener := startReachableTCPListener(t)
	t.Cleanup(closeListener)
	stateFile := staleRuntimeStateCity(t, cityPath, recorded)
	env, doltCalls := staleHealthEnv(t, root, cityPath, stateFile)
	env = append(env, fmt.Sprintf("GC_DOLT_PORT=%d", seeded))

	out, report := runStaleHealthJSON(t, root, env)
	if report.Server.Port != seeded {
		t.Fatalf("server.port = %d, want the seeded port %d\n%s", report.Server.Port, seeded, out)
	}
	if calls := readFileOrEmpty(t, doltCalls); !strings.Contains(calls, fmt.Sprintf("--port %d", seeded)) {
		t.Fatalf("health did not probe the seeded port %d; dolt calls:\n%s", seeded, calls)
	}
}

// TestHealthScriptReportsStoppedRuntimeStateAsStopped pins that a managed
// state recording a stop (what `gc stop` leaves: running false, pid 0, port
// kept) is reported as a stopped server, not as stale state.
func TestHealthScriptReportsStoppedRuntimeStateAsStopped(t *testing.T) {
	root := repoRoot(t)
	cityPath := t.TempDir()
	port := closedLoopbackPort(t)
	writeRuntimeStateFileForScript(t, cityPath, "dolt-state.json", runtimeStateForScript{port: port})
	stateFile := filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt", "dolt-state.json")
	env, doltCalls := staleHealthEnv(t, root, cityPath, stateFile)

	out, report := runStaleHealthJSON(t, root, env)
	server := report.Server
	if server.Running || server.Reachable || server.PID != 0 || server.Port != port {
		t.Fatalf("server = running=%t reachable=%t pid=%d port=%d, want running=false reachable=false pid=0 port=%d\n%s",
			server.Running, server.Reachable, server.PID, server.Port, port, out)
	}
	if calls := readFileOrEmpty(t, doltCalls); strings.Contains(calls, fmt.Sprintf("--port %d", port)) {
		t.Fatalf("health sent dolt to the recorded port of a stopped server:\n%s", calls)
	}

	humanOut, err := newHealthScriptCmd(root, env).CombinedOutput()
	if code := exitCode(t, err); code != 1 {
		t.Fatalf("gc dolt health on stopped state exited %d, want 1\n%s", code, humanOut)
	}
	want := fmt.Sprintf("Server: not running (managed server stopped; recorded port %d)\n", port)
	if !strings.Contains(string(humanOut), want) {
		t.Fatalf("gc dolt health output missing %q:\n%s", want, humanOut)
	}
}

// TestStaleStateHandlingSkipsRemoteHosts pins that the commands handling
// stale state keep the exit 78 and its byte-identical explanation for a
// remote GC_DOLT_HOST without a port: there a missing port is a
// configuration error, not a dead managed server.
func TestStaleStateHandlingSkipsRemoteHosts(t *testing.T) {
	for _, script := range []string{"commands/health/run.sh", "commands/start/run.sh"} {
		t.Run(script, func(t *testing.T) {
			root := repoRoot(t)
			cityPath := t.TempDir()
			stateFile := staleRuntimeStateCity(t, cityPath, 42534)

			cmd := newPackScriptCmd(root, script, append(filteredEnv("PATH"),
				"GC_CITY_PATH="+cityPath,
				"GC_PACK_DIR="+root,
				"GC_DOLT_STATE_FILE="+stateFile,
				"GC_DOLT_HOST=db.example.com",
				"PATH="+os.Getenv("PATH"),
			))
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if code := exitCode(t, cmd.Run()); code != 78 {
				t.Fatalf("%s exited %d, want 78\nstdout:\n%s\nstderr:\n%s", script, code, stdout.String(), stderr.String())
			}
			if want := expectedPortResolveError(stateFile, cityPath, "present but not running"); stderr.String() != want {
				t.Fatalf("%s stderr = %q, want %q", script, stderr.String(), want)
			}
		})
	}
}
