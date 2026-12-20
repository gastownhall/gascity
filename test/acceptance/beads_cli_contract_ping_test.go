//go:build acceptance_bd_contract

package acceptance_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/beadstest"
	helpers "github.com/gastownhall/gascity/test/acceptance/helpers"
)

// These cases run under TestBdBasicCRUD so both pinned bd cells and the
// focused external-contract Makefile target exercise them.
func testBdPingDBFlagOutsideWorkspaceJSON(t *testing.T) {
	dbDir := filepath.Join(initBeadsDir(t), ".beads")
	cmd := bdPingOutsideWorkspaceCommand(t, "ping", "--db", dbDir, "--json")
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("bd ping selecting %s through --db alone: %v\nstdout: %s\nstderr: %s", dbDir, err, out, exitErr.Stderr)
		}
		t.Fatalf("bd ping selecting %s through --db alone: %v", dbDir, err)
	}
	trimmed := strings.TrimSpace(string(out))
	if !strings.HasPrefix(trimmed, "{") {
		t.Fatalf("bd ping stdout does not start with a JSON object: %s", out)
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		t.Fatalf("bd ping stdout is not a JSON object: %v\n%s", err, out)
	}
	if !strings.EqualFold(payload.Status, "ok") {
		t.Fatalf("bd ping status = %q, want ok:\n%s", payload.Status, out)
	}
}

func testBdPingWithoutSelectorOutsideWorkspaceFails(t *testing.T) {
	cmd := bdPingOutsideWorkspaceCommand(t, "ping", "--json")
	if out, err := cmd.Output(); err == nil {
		t.Fatalf("bd ping without a store selector exited 0:\n%s", out)
	}
}

func bdPingOutsideWorkspaceCommand(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	// ToolCommand supplies an isolated HOME and an unrelated cwd. Unlike
	// bdCommand, it never selects the fixture through cwd or BEADS_DIR.
	cmd := helpers.ToolCommand(t, helpers.RequireBD(t), args...)
	cmd.Env = slices.DeleteFunc(cmd.Env, func(entry string) bool {
		return strings.HasPrefix(entry, "BEADS_DIR=")
	})
	cmd.Env = append(cmd.Env, beadstest.EnvBeadsTestMode+"=1")
	return cmd
}

func testBdPingFailureIncludesStderr(t *testing.T) {
	const childDirEnv = "GC_TEST_PING_FAILURE_DIR"
	if dir := os.Getenv(childDirEnv); dir != "" {
		// Exercise the actual fatal assertion in a child so its parent can
		// inspect exactly the failure text a contract-radar user sees.
		assertBdPingOK(t, dir, "ping", "--json")
		return
	}

	dir := beadstest.GuardedTempDir(t)
	_, err := runBDStdout(t, dir, "ping", "--json")
	var pingErr *exec.ExitError
	if !errors.As(err, &pingErr) {
		t.Fatalf("ping without a store: got %v, want a bd exit error", err)
	}
	cause := strings.TrimSpace(string(pingErr.Stderr))
	if cause == "" {
		t.Fatal("failing bd ping produced no stderr for the diagnostic assertion")
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := helpers.ToolCommand(t, self,
		"-test.run=^TestBdBasicCRUD$/^PingFailureIncludesStderr$", "-test.v")
	child.Env = append(child.Env,
		childDirEnv+"="+dir,
		"GC_ACCEPTANCE_BD_BIN="+helpers.RequireBD(t),
		"TEST_TOTAL_SHARDS=1", "TEST_SHARD_INDEX=0")
	out, err := child.CombinedOutput()
	var childErr *exec.ExitError
	if !errors.As(err, &childErr) || !strings.Contains(string(out), "--- FAIL: TestBdBasicCRUD/PingFailureIncludesStderr") {
		t.Fatalf("child did not report the intended ping assertion failure: %v\n%s", err, out)
	}
	for _, line := range strings.Split(cause, "\n") {
		if !strings.Contains(string(out), line) {
			t.Fatalf("ping assertion lost bd stderr %q; reported:\n%s", cause, out)
		}
	}
}
