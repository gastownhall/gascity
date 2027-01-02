//go:build unix

package scripts_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFanOutWorkerReceivesExportedGitConfigGlobal exercises the real
// run_fan_out xargs/bash -c dispatch end to end instead of asserting on
// source text: it extracts the live gc_test_gitconfig preamble and the
// run_fan_out function body from the current file content and runs them
// under a minimal synthetic harness. This catches an unexported
// gc_test_gitconfig (ga-9t7vpl) by the worker actually failing, a class of
// regression TestShardTestEnvsIgnoreUserGitConfiguration above cannot
// detect since it only counts a string, not the variable's export scope.
func TestFanOutWorkerReceivesExportedGitConfigGlobal(t *testing.T) {
	logDir := t.TempDir()
	probeCmd := `if [ -n "${GIT_CONFIG_GLOBAL:-}" ] && [ -f "$GIT_CONFIG_GLOBAL" ] && [ -w "$GIT_CONFIG_GLOBAL" ]; then printf "GIT_CONFIG_GLOBAL_OK=%s\n" "$GIT_CONFIG_GLOBAL"; else printf "GIT_CONFIG_GLOBAL_MISSING\n"; exit 1; fi`

	out, runErr := runFanOut(t, logDir, 1, []string{"probe::" + probeCmd}, nil)
	probeLog := filepath.Join(logDir, "probe.log")
	probeOut, readErr := os.ReadFile(probeLog)

	if runErr != nil {
		t.Fatalf("run_fan_out worker did not receive a usable GIT_CONFIG_GLOBAL: %v\nharness output:\n%s\nprobe log (err=%v):\n%s",
			runErr, out, readErr, probeOut)
	}
	if readErr != nil {
		t.Fatalf("read probe log %s: %v\nharness output:\n%s", probeLog, readErr, out)
	}
	if !strings.Contains(string(probeOut), "GIT_CONFIG_GLOBAL_OK=") {
		t.Fatalf("probe job did not confirm GIT_CONFIG_GLOBAL; probe log:\n%s\nharness output:\n%s", probeOut, out)
	}
}

// runFanOut runs the live run_fan_out function of scripts/test-local-parallel
// over jobspecs, with its job logs in logDir, and returns the shared output.
// env holds extra "NAME=value" settings the script exports to its workers.
func runFanOut(t *testing.T, logDir string, parallel int, jobspecs, env []string) ([]byte, error) {
	t.Helper()
	repoRoot := repoRoot(t)
	scriptPath := filepath.Join(repoRoot, "scripts", "test-local-parallel")
	data, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read %s: %v", scriptPath, err)
	}
	content := string(data)

	const assignLine = `gc_test_gitconfig="$("$repo_root/scripts/test-gitconfig-path")"`
	if !strings.Contains(content, assignLine) {
		t.Fatalf("%s: gc_test_gitconfig assignment line not found (expected exact text %q)", scriptPath, assignLine)
	}
	preamble := assignLine
	if strings.Contains(content, "\nexport gc_test_gitconfig\n") {
		preamble += "\nexport gc_test_gitconfig"
	}

	const fanOutOpen = "run_fan_out() {\n"
	startIdx := strings.Index(content, fanOutOpen)
	if startIdx == -1 {
		t.Fatalf("%s: run_fan_out() function not found", scriptPath)
	}
	bodyStart := startIdx + len(fanOutOpen)
	endIdx := strings.Index(content[bodyStart:], "\n}\n")
	if endIdx == -1 {
		t.Fatalf("%s: run_fan_out() closing brace not found", scriptPath)
	}
	fanOutBody := content[bodyStart : bodyStart+endIdx]

	quoted := make([]string, 0, len(jobspecs))
	for _, spec := range jobspecs {
		quoted = append(quoted, shellQuote(spec))
	}
	exports := make([]string, 0, len(env))
	for _, setting := range env {
		name, value, _ := strings.Cut(setting, "=")
		exports = append(exports, "export "+name+"="+shellQuote(value))
	}
	lines := []string{
		"#!/usr/bin/env bash",
		"set -euo pipefail",
		"repo_root=" + shellQuote(repoRoot),
		preamble,
		"run_fan_out() {",
		fanOutBody,
		"}",
		`gate_fd=""`,
		fmt.Sprintf("local_jobs=%d", parallel),
		"jobspecs=(" + strings.Join(quoted, " ") + ")",
		"export LOCAL_TEST_LOG_DIR=" + shellQuote(logDir),
		`export TEST_LOCAL_NICE=""`,
		"export TEST_LOCAL_GOPATH=" + shellQuote(goEnvValue(t, "GOPATH")),
		"export TEST_LOCAL_GOCACHE=" + shellQuote(goEnvValue(t, "GOCACHE")),
		"export TEST_LOCAL_GOMODCACHE=" + shellQuote(goEnvValue(t, "GOMODCACHE")),
		"export TEST_LOCAL_GOTMPDIR=" + shellQuote(goEnvValue(t, "GOTMPDIR")),
		"export TEST_LOCAL_GOROOT=" + shellQuote(goEnvValue(t, "GOROOT")),
		strings.Join(exports, "\n"),
		"set +e",
		"run_fan_out",
		"status=$?",
		"set -e",
		`exit "$status"`,
	}
	harnessPath := filepath.Join(t.TempDir(), "run_fan_out_harness.sh")
	if err := os.WriteFile(harnessPath, []byte(strings.Join(lines, "\n")+"\n"), 0o755); err != nil {
		t.Fatalf("write harness script: %v", err)
	}

	return testCommand("bash", harnessPath).CombinedOutput()
}
