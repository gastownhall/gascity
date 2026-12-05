//go:build unix

package dolt_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// staleRuntimeStateCity writes a dolt-state.json that records running:true
// with an already-reaped pid and the given port: the record a crashed managed
// server leaves behind (#7294). It returns the city path.
func staleRuntimeStateCity(t *testing.T, port int) string {
	t.Helper()
	cityPath := t.TempDir()
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatalf("run short-lived process: %v", err)
	}
	writeRuntimeStateFileForScript(t, cityPath, "dolt-state.json", runtimeStateForScript{
		running: true,
		pid:     dead.Process.Pid,
		port:    port,
	})
	return cityPath
}

// healthStaleEnv is the environment for driving health against a stale-state
// city: no GC_DOLT_PORT seed, no zombie scan, and a short rig-list bound so
// the report never waits on a host gc.
func healthStaleEnv(t *testing.T, root, cityPath string, extra ...string) []string {
	t.Helper()
	env := append(filteredEnv("GC_CITY_PATH", "GC_PACK_DIR", "GC_DOLT_HOST", "GC_DOLT_PORT", "PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"PATH="+os.Getenv("PATH"),
		"GC_HEALTH_SKIP_ZOMBIE_SCAN=1",
		"GC_DOLT_RIG_LIST_TIMEOUT_SECS=2",
	)
	return append(env, extra...)
}

// validateHealthReportAgainstSchema checks a health --json document against
// the pack's published result schema.
func validateHealthReportAgainstSchema(t *testing.T, raw []byte) {
	t.Helper()
	schemaRaw, err := os.ReadFile(filepath.Join(repoRoot(t), "commands", "health", "schemas", "result.schema.json"))
	if err != nil {
		t.Fatalf("read result schema: %v", err)
	}
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaRaw))
	if err != nil {
		t.Fatalf("parse result schema: %v", err)
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse health report: %v\n%s", err, raw)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("health/result.schema.json", schemaDoc); err != nil {
		t.Fatalf("add result schema: %v", err)
	}
	compiled, err := compiler.Compile("health/result.schema.json")
	if err != nil {
		t.Fatalf("compile result schema: %v", err)
	}
	if err := compiled.Validate(instance); err != nil {
		t.Fatalf("health report does not validate: %v\n%s", err, raw)
	}
}

// healthServerSection extracts the server object of a health --json report.
func healthServerSection(t *testing.T, raw []byte) (running, reachable, external bool, pid, port, portHolderPID, latencyMS int) {
	t.Helper()
	var report struct {
		Server struct {
			Running       bool `json:"running"`
			Reachable     bool `json:"reachable"`
			External      bool `json:"external"`
			PID           int  `json:"pid"`
			Port          int  `json:"port"`
			PortHolderPID int  `json:"port_holder_pid"`
			LatencyMS     int  `json:"latency_ms"`
		} `json:"server"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatalf("parse health report: %v\n%s", err, raw)
	}
	s := report.Server
	return s.Running, s.Reachable, s.External, s.PID, s.Port, s.PortHolderPID, s.LatencyMS
}

// TestHealthScriptReportsStaleRuntimeStateAsUnreachable is AC-2 of the #7294
// fix: on a stale running:true record with a dead pid and nothing listening
// on the recorded port, gc dolt health must report the outage — exit 0 in
// --json mode with a schema-valid document whose server section says
// running=false, reachable=false, pid=0, port=<recorded> and
// port_holder_pid=0 — instead of exiting 78 while sourcing runtime.sh.
func TestHealthScriptReportsStaleRuntimeStateAsUnreachable(t *testing.T) {
	root := repoRoot(t)

	// Reserve a port and release it, so nothing listens on it for the report.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	cityPath := staleRuntimeStateCity(t, port)

	cmd := exec.Command("sh", filepath.Join(root, healthScript), "--json")
	cmd.Env = healthStaleEnv(t, root, cityPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("gc dolt health --json on stale state failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	validateHealthReportAgainstSchema(t, stdout.Bytes())
	running, reachable, external, pid, gotPort, holderPID, latency := healthServerSection(t, stdout.Bytes())
	if running || reachable || external {
		t.Fatalf("stale-state server section = running=%v reachable=%v external=%v, want all false\n%s", running, reachable, external, stdout.String())
	}
	if pid != 0 || holderPID != 0 || latency != 0 {
		t.Fatalf("stale-state server section = pid=%d port_holder_pid=%d latency_ms=%d, want 0/0/0\n%s", pid, holderPID, latency, stdout.String())
	}
	if gotPort != port {
		t.Fatalf("stale-state server.port = %d, want the recorded port %d\n%s", gotPort, port, stdout.String())
	}

	// Human mode reports the stale endpoint and keeps the exit-code contract
	// (non-zero for an unreachable data plane).
	human := exec.Command("sh", filepath.Join(root, healthScript))
	human.Env = healthStaleEnv(t, root, cityPath)
	out, err := human.CombinedOutput()
	if err == nil {
		t.Fatalf("human gc dolt health exited 0 on stale state:\n%s", out)
	}
	want := fmt.Sprintf("Server: not running (managed runtime state is stale; recorded port %d)", port)
	if !strings.Contains(string(out), want) {
		t.Fatalf("human report missing %q:\n%s", want, out)
	}
}

// TestHealthScriptStaleStateNamesRecordedPortHolder is AC-3 of the #7294
// fix: with stale state and a foreign process on the recorded port, the
// report names that process in port_holder_pid, sends no SQL probe to the
// port, and gc dolt health-check exits 1 with an unreachable line naming
// both the recorded port and the holder pid — the dolt-health order's
// order.failed message then says what squat on the endpoint.
func TestHealthScriptStaleStateNamesRecordedPortHolder(t *testing.T) {
	skipUnlessProcNetTCPReadable(t)
	root := repoRoot(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	port := ln.Addr().(*net.TCPAddr).Port
	cityPath := staleRuntimeStateCity(t, port)

	// A fake dolt records every invocation: in stale state the report must
	// not send even a SELECT 1 to the recorded port.
	bin := t.TempDir()
	doltLog := filepath.Join(bin, "dolt-invocations")
	writeExecutable(t, filepath.Join(bin, "dolt"),
		"#!/bin/sh\nprintf '%s\\n' \"$*\" >> "+shellQuote(doltLog)+"\nexit 1\n")

	env := healthStaleEnv(t, root, cityPath)
	for i, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			env[i] = "PATH=" + bin + string(os.PathListSeparator) + strings.TrimPrefix(entry, "PATH=")
		}
	}

	cmd := exec.Command("sh", filepath.Join(root, healthScript), "--json")
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("gc dolt health --json on stale state failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	validateHealthReportAgainstSchema(t, stdout.Bytes())
	running, reachable, _, _, gotPort, holderPID, _ := healthServerSection(t, stdout.Bytes())
	if running || reachable {
		t.Fatalf("stale-state server section = running=%v reachable=%v, want false/false with a holder on the recorded port\n%s", running, reachable, stdout.String())
	}
	if gotPort != port {
		t.Fatalf("stale-state server.port = %d, want the recorded port %d\n%s", gotPort, port, stdout.String())
	}
	if holderPID != os.Getpid() {
		t.Fatalf("stale-state server.port_holder_pid = %d, want this test's pid %d (it holds the recorded port)\n%s", holderPID, os.Getpid(), stdout.String())
	}
	if _, err := os.Stat(doltLog); !os.IsNotExist(err) {
		t.Fatalf("dolt CLI was invoked against the recorded port:\n%s", readFileOrEmpty(t, doltLog))
	}

	// The dolt-health order's pipeline names the port and its holder.
	pipeline := exec.Command("sh", "-c", //nolint:gosec // fixed pack script paths
		"sh "+shellQuote(filepath.Join(root, healthScript))+" --json | sh "+shellQuote(filepath.Join(root, "commands", "health-check", "run.sh")))
	pipeline.Env = env
	out, err := pipeline.CombinedOutput()
	exitErr := &exec.ExitError{}
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("health-check pipeline exit = %v, want 1 for an unreachable server\n%s", err, out)
	}
	for _, want := range []string{
		"Dolt server unreachable",
		fmt.Sprintf("port=%d", port),
		fmt.Sprintf("port_holder_pid=%d", os.Getpid()),
	} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("health-check output missing %q:\n%s", want, out)
		}
	}
}
