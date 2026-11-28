package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// setHookRunExecutableForTest stubs the re-exec target of `gc hook run` to the
// shell so tests can drive the wrapper with `sh -c` scripts instead of the real
// gc binary. The stub is restored on cleanup.
func setHookRunExecutableForTest(t *testing.T) func() {
	t.Helper()
	previous := hookRunExecutable
	hookRunExecutable = func() (string, error) { return "sh", nil }
	restore := func() { hookRunExecutable = previous }
	t.Cleanup(restore)
	return restore
}

func TestNewHookCmdUsesRoutedWorkHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	cmd := newHookCmd(&stdout, &stderr)

	if got, want := cmd.Short, "Find routed work for an agent"; got != want {
		t.Fatalf("Short = %q, want %q", got, want)
	}
	if !strings.Contains(cmd.Long, "Finds routed work using the agent's work_query config.") {
		t.Fatalf("Long = %q, want routed-work description", cmd.Long)
	}
}

func TestHookClaimJSONPassesRootJSONContract(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
work_query = ` + strconv.Quote(printJSONCommand(`[]`)) + `
` + builtinImportsTOML("core", "bd")
	writeBuiltinImportsLock(t, cityDir, "core", "bd")
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_SESSION_NAME", "worker-session")

	var stdout, stderr bytes.Buffer
	code := run([]string{"--city", cityDir, "hook", "worker", "--claim", "--json"}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("run(hook worker --claim --json) = 0, want no-work exit")
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	var payload struct {
		OK      bool   `json:"ok"`
		Command string `json:"command"`
		Action  string `json:"action"`
		Reason  string `json:"reason"`
		Error   struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("hook claim payload is not JSON: %v\n%s", err, stdout.String())
	}
	if payload.Error.Code == "json_unsupported" {
		t.Fatalf("hook claim was rejected by global JSON contract gate: %s", stdout.String())
	}
	if !payload.OK || payload.Command != "hook" || payload.Action != "drain" || payload.Reason != "no_work" {
		t.Fatalf("payload = %+v, want hook drain no_work", payload)
	}
}

// TestShellWorkQueryTimeoutClassifiesTransient guards the contract the
// control-dispatcher --follow loop depends on: a work-query timeout must be
// classifiable as a transient store error (wrapping context.DeadlineExceeded)
// so the loop retries instead of dying when the bead store is briefly loaded.
func TestShellWorkQueryTimeoutClassifiesTransient(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	prev := hookWorkQueryTimeout
	hookWorkQueryTimeout = 50 * time.Millisecond
	t.Cleanup(func() { hookWorkQueryTimeout = prev })

	_, err := shellWorkQueryWithEnv("sleep 5", "", nil)
	if err == nil {
		t.Fatal("shellWorkQueryWithEnv err = nil, want timeout error")
	}
	if !strings.Contains(err.Error(), "timed out after") {
		t.Fatalf("err = %v, want human-facing timed-out message preserved", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want errors.Is(err, context.DeadlineExceeded)", err)
	}
	if !dispatch.IsTransientControllerError(err) {
		t.Fatalf("dispatch.IsTransientControllerError(%v) = false, want true", err)
	}
}

func TestCmdHookQueryKillEmitsCurrentSessionTemplate(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}

	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
work_query = "kill -9 $$"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_TEMPLATE", "worker")
	t.Setenv("GC_SESSION_ID", "sess-hook-123")
	t.Setenv("GC_SESSION_NAME", "worker-1")

	var stdout, stderr bytes.Buffer
	code := cmdHookWithFormat(nil, false, "", &stdout, &stderr)
	if code != 2 {
		t.Fatalf("cmdHookWithFormat() = %d, want 2 (store unavailable) for killed work query; stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), hookStoreUnavailableToken) {
		t.Fatalf("stderr = %q, want %s for killed work query", stderr.String(), hookStoreUnavailableToken)
	}
	evts, err := events.ReadFiltered(filepath.Join(cityDir, ".gc", "events.jsonl"), events.Filter{Type: events.SessionWorkQueryFailed})
	if err != nil {
		t.Fatalf("read work-query failure events: %v", err)
	}
	if len(evts) != 1 {
		t.Fatalf("work-query failure events = %d, want 1: %+v", len(evts), evts)
	}
	if evts[0].Subject != "worker" {
		t.Fatalf("event subject = %q, want current session template", evts[0].Subject)
	}
	if strings.Contains(evts[0].Message, "kill -9") {
		t.Fatalf("event message leaked raw work query command: %q", evts[0].Message)
	}
	payload := decodeSessionLifecyclePayload(t, evts[0])
	if payload.SessionID != "sess-hook-123" {
		t.Fatalf("payload SessionID = %q, want sess-hook-123", payload.SessionID)
	}
	if payload.Template != "worker" {
		t.Fatalf("payload Template = %q, want current session template", payload.Template)
	}
	if payload.Reason != "work query killed (signal: killed)" {
		t.Fatalf("payload Reason = %q, want work query killed (signal: killed)", payload.Reason)
	}
}

func TestCmdHookExplicitDifferentTargetSuppressesSessionFailureEvent(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}

	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
work_query = "printf '[]'"

[[agent]]
name = "other"
work_query = "kill -9 $$"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_TEMPLATE", "worker")
	t.Setenv("GC_SESSION_ID", "sess-hook-456")
	t.Setenv("GC_SESSION_NAME", "worker-1")

	var stdout, stderr bytes.Buffer
	code := cmdHookWithFormat([]string{"other"}, false, "", &stdout, &stderr)
	if code != 2 {
		t.Fatalf("cmdHookWithFormat(explicit other) = %d, want 2 (store unavailable) for killed work query; stderr=%s", code, stderr.String())
	}
	evts, err := events.ReadFiltered(filepath.Join(cityDir, ".gc", "events.jsonl"), events.Filter{Type: events.SessionWorkQueryFailed})
	if err != nil {
		t.Fatalf("read work-query failure events: %v", err)
	}
	if len(evts) != 0 {
		t.Fatalf("work-query failure events = %d, want 0 for explicit different target: %+v", len(evts), evts)
	}
}

// TestCmdHookPoolInstanceFallsBackToTemplate verifies that when gc hook is
// called with an explicit pool-instance name (e.g. "rig/polecat-adhoc-XYZ")
// that is not in the city config, but GC_TEMPLATE points to the pool binding
// that IS in config, the hook resolves via GC_TEMPLATE and returns work.
// This covers the pack-script pattern "gc hook $GC_AGENT" for pool agents.
func TestCmdHookPoolInstanceFallsBackToTemplate(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}

	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Only the pool binding "polecat" is in config — instances are not.
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "polecat"
work_query = ` + strconv.Quote(printJSONCommand(`[{"id":"ga-pool1","status":"open","title":"work item"}]`)) + `
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY", cityDir)
	// Pool instance env: GC_AGENT/GC_ALIAS = instance name, GC_TEMPLATE = binding.
	t.Setenv("GC_AGENT", "polecat-adhoc-abc123")
	t.Setenv("GC_ALIAS", "polecat-adhoc-abc123")
	t.Setenv("GC_TEMPLATE", "polecat")
	t.Setenv("GC_SESSION_NAME", "polecat-mc-abc")
	t.Setenv("GC_SESSION_ID", "mc-abc123")

	var stdout, stderr bytes.Buffer
	// Simulate "gc hook $GC_AGENT" — positional arg is the instance name.
	code := cmdHookWithFormat([]string{"polecat-adhoc-abc123"}, false, "", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHookWithFormat(pool instance arg) = %d, want 0; stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	if !strings.Contains(stdout.String(), "ga-pool1") {
		t.Errorf("stdout = %q, want to contain work item ga-pool1", stdout.String())
	}
}

// TestCmdHookUnrelatedExplicitTargetDoesNotFallBackToTemplate verifies that
// the GC_TEMPLATE fallback does NOT fire for an unrelated explicit target that
// is not this instance's own runtime identity. An unresolved explicit arg that
// matches none of GC_ALIAS/GC_AGENT/GC_SESSION_NAME must error with "not found
// in config" rather than silently reinterpreting as the template agent.
func TestCmdHookUnrelatedExplicitTargetDoesNotFallBackToTemplate(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}

	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Only the pool binding "polecat" is in config.
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "polecat"
work_query = "printf '[{\"id\":\"ga-pool1\",\"status\":\"open\",\"title\":\"work item\"}]'"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY", cityDir)
	// Pool instance env: GC_TEMPLATE resolves to "polecat", but the explicit
	// arg below is neither the instance name nor any runtime identity env.
	t.Setenv("GC_AGENT", "polecat-adhoc-abc123")
	t.Setenv("GC_ALIAS", "polecat-adhoc-abc123")
	t.Setenv("GC_TEMPLATE", "polecat")
	t.Setenv("GC_SESSION_NAME", "polecat-mc-abc")
	t.Setenv("GC_SESSION_ID", "mc-abc123")

	var stdout, stderr bytes.Buffer
	// An unrelated, unresolved explicit target must NOT fall back to the template.
	code := cmdHookWithFormat([]string{"some-other-missing-agent"}, false, "", &stdout, &stderr)
	if code != 1 {
		t.Fatalf("cmdHookWithFormat(unrelated target) = %d, want 1; stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	if !strings.Contains(stderr.String(), "not found in config") {
		t.Errorf("stderr = %q, want to contain \"not found in config\"", stderr.String())
	}
}

func TestHookNoWork(t *testing.T) {
	runner := func(string, string) (string, error) { return "", nil }
	var stdout, stderr bytes.Buffer
	code := doHook("bd ready", "", false, runner, &stdout, &stderr, hookVisibility{})
	if code != 1 {
		t.Errorf("doHook(no work) = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
}

func TestHookHasWork(t *testing.T) {
	runner := func(string, string) (string, error) { return "hw-1  open  Fix the bug\n", nil }
	var stdout, stderr bytes.Buffer
	code := doHook("bd ready", "", false, runner, &stdout, &stderr, hookVisibility{})
	if code != 0 {
		t.Errorf("doHook(has work) = %d, want 0", code)
	}
	if !strings.Contains(stdout.String(), "hw-1") {
		t.Errorf("stdout = %q, want to contain %q", stdout.String(), "hw-1")
	}
}

func TestDoHookClaimReturnsExistingAssignment(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[{"id":"hw-1","status":"in_progress","assignee":"worker-1","metadata":{"gc.routed_to":"worker","gc.root_bead_id":"root-1","gc.continuation_group":"body"}}]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(context.Context, string, []string, string, string) (beads.Bead, bool, error) {
			t.Fatal("claim must not run for existing assigned in-progress work")
			return beads.Bead{}, false, nil
		},
		ListContinuation: func(context.Context, string, []string, string, string) ([]beads.Bead, error) {
			return nil, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(existing) = %d, want 0; stderr=%s", code, stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "work" || result.Reason != "existing_assignment" || result.BeadID != "hw-1" || result.Assignee != "worker-1" {
		t.Fatalf("unexpected claim result: %+v", result)
	}
	if result.RootBeadID != "root-1" || result.ContinuationGroup != "body" {
		t.Fatalf("claim context = {%q %q}, want {root-1 body}", result.RootBeadID, result.ContinuationGroup)
	}
}

func TestDoHookClaimPromotesReadyAssignment(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[{"id":"hw-ready","status":"open","assignee":"worker-alias","metadata":{"gc.routed_to":"worker","gc.root_bead_id":"root-1","gc.continuation_group":"body"}}]`, nil
	}
	claimCalls := 0
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimCalls++
			if beadID != "hw-ready" || assignee != "worker-alias" {
				t.Fatalf("claim = (%q, %q), want (hw-ready, worker-alias)", beadID, assignee)
			}
			return beads.Bead{
				ID:       beadID,
				Status:   "in_progress",
				Assignee: assignee,
				Metadata: map[string]string{"gc.routed_to": "worker"},
			}, true, nil
		},
		ListContinuation: func(context.Context, string, []string, string, string) ([]beads.Bead, error) {
			return nil, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-canonical",
		IdentityCandidates: []string{"worker-canonical", "worker-alias"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(ready assignment) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if claimCalls != 1 {
		t.Fatalf("claim calls = %d, want 1 to promote assigned open work to in_progress", claimCalls)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "work" || result.Reason != "ready_assignment" || result.BeadID != "hw-ready" || result.Assignee != "worker-alias" {
		t.Fatalf("unexpected claim result: %+v", result)
	}
	if result.RootBeadID != "root-1" || result.ContinuationGroup != "body" {
		t.Fatalf("claim context = {%q %q}, want {root-1 body}", result.RootBeadID, result.ContinuationGroup)
	}
}

func TestDoHookClaimRejectsInvalidReadyAssignmentReadback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		claimed beads.Bead
		wantErr string
	}{
		{
			name:    "status remains open",
			claimed: beads.Bead{ID: "hw-ready", Status: "open", Assignee: "worker-alias"},
			wantErr: `status="open"`,
		},
		{
			name:    "assignee changes identity",
			claimed: beads.Bead{ID: "hw-ready", Status: "in_progress", Assignee: "worker-canonical"},
			wantErr: `assignee="worker-canonical"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := func(string, string) (string, error) {
				return `[{"id":"hw-ready","status":"open","assignee":"worker-alias","metadata":{"gc.routed_to":"worker"}}]`, nil
			}
			ops := hookClaimOps{
				Runner: runner,
				Claim: func(_ context.Context, _ string, _ []string, _, _ string) (beads.Bead, bool, error) {
					return tc.claimed, true, nil
				},
			}
			opts := hookClaimOptions{
				Assignee:           "worker-canonical",
				IdentityCandidates: []string{"worker-canonical", "worker-alias"},
				RouteTargets:       []string{"worker"},
				JSON:               true,
			}

			var stdout, stderr bytes.Buffer
			code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
			if code != 1 {
				t.Fatalf("doHookClaim(invalid ready assignment readback) = %d, want 1", code)
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want no successful work receipt", stdout.String())
			}
			if !strings.Contains(stderr.String(), tc.wantErr) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tc.wantErr)
			}
		})
	}
}

func TestDoHookClaimReadyAssignmentErrorDoesNotClaimFreshWork(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[
			{"id":"hw-ready","status":"open","assignee":"worker-1","metadata":{"gc.routed_to":"worker"}},
			{"id":"hw-fresh","status":"open","metadata":{"gc.routed_to":"worker"}}
		]`, nil
	}
	var attempts []string
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, _ string) (beads.Bead, bool, error) {
			attempts = append(attempts, beadID)
			return beads.Bead{}, false, errors.New("store unavailable")
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doHookClaim(ready assignment error) = %d, want 1", code)
	}
	if got := strings.Join(attempts, ","); got != "hw-ready" {
		t.Fatalf("claim attempts = %q, want only assigned bead", got)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want no successful work receipt", stdout.String())
	}
	if !strings.Contains(stderr.String(), "store unavailable") {
		t.Fatalf("stderr = %q, want mutation failure", stderr.String())
	}
}

// TestDoHookClaimReadyAssignmentLostRaceFallsThrough pins the deliberate
// asymmetry between the two failure branches of claimFirstReadyHookAssignment.
// A rejected claim (ok=false, err=nil) means another claimant genuinely owns
// the bead, so ownership is resolved and this session is free to take other
// routed work; an operational mutation failure (err != nil) leaves ownership
// unresolved and fails closed instead — see
// TestDoHookClaimReadyAssignmentErrorDoesNotClaimFreshWork.
func TestDoHookClaimReadyAssignmentLostRaceFallsThrough(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[
			{"id":"hw-ready","status":"open","assignee":"worker-1","metadata":{"gc.routed_to":"worker"}},
			{"id":"hw-fresh","status":"open","metadata":{"gc.routed_to":"worker"}}
		]`, nil
	}
	var attempts []string
	var rejected [][3]string
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			attempts = append(attempts, beadID)
			if beadID == "hw-ready" {
				// Lost race: bd reports the bead is already claimed by someone else.
				return beads.Bead{ID: beadID, Status: "in_progress", Assignee: "other-worker"}, false, nil
			}
			return beads.Bead{
				ID:       beadID,
				Status:   "in_progress",
				Assignee: assignee,
				Metadata: map[string]string{"gc.routed_to": "worker"},
			}, true, nil
		},
		EmitClaimRejected: func(beadID, existingClaimant, attemptedClaimant string) {
			rejected = append(rejected, [3]string{beadID, existingClaimant, attemptedClaimant})
		},
		ListContinuation: func(context.Context, string, []string, string, string) ([]beads.Bead, error) {
			return nil, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(ready assignment lost race) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got, want := len(rejected), 1; got != want {
		t.Fatalf("claim_rejected emissions = %d, want %d: %v", got, want, rejected)
	}
	if got, want := rejected[0], [3]string{"hw-ready", "other-worker", "worker-1"}; got != want {
		t.Fatalf("claim_rejected args = %v, want %v", got, want)
	}
	if got := strings.Join(attempts, ","); got != "hw-ready,hw-fresh" {
		t.Fatalf("claim attempts = %q, want %q", got, "hw-ready,hw-fresh")
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "work" || result.Reason != "claimed" || result.BeadID != "hw-fresh" || result.Assignee != "worker-1" {
		t.Fatalf("unexpected claim result: %+v", result)
	}
}

func TestReadyHookAssignmentDeadlineDoesNotFallThroughToFreshWork(t *testing.T) {
	oldTimeout := hookClaimMutationTimeout
	hookClaimMutationTimeout = 0
	t.Cleanup(func() { hookClaimMutationTimeout = oldTimeout })

	candidates := []beads.Bead{
		{ID: "hw-ready", Status: "open", Assignee: "worker-1"},
		{ID: "hw-fresh", Status: "open", Metadata: map[string]string{"gc.routed_to": "worker"}},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}
	ops := hookClaimOps{
		Claim: func(context.Context, string, []string, string, string) (beads.Bead, bool, error) {
			t.Fatal("claim must not run after the assigned-work deadline is exhausted")
			return beads.Bead{}, false, nil
		},
	}

	var stdout, stderr bytes.Buffer
	result := claimFirstReadyHookAssignment(candidates, opts, ops, "/tmp/work", &stdout, &stderr)
	if !result.terminal || result.code != 1 {
		t.Fatalf("result = %+v, want terminal code 1", result)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want no successful work receipt", stdout.String())
	}
	if !strings.Contains(stderr.String(), "claim deadline exhausted") {
		t.Fatalf("stderr = %q, want deadline diagnostic", stderr.String())
	}
}

func TestDoHookClaimClaimsRoutedUnassignedWork(t *testing.T) {
	var claimedID string
	runner := func(string, string) (string, error) {
		return `[{"id":"hw-2","status":"open","metadata":{"gc.routed_to":"worker","gc.root_bead_id":"root-2","gc.continuation_group":"body"}}]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimedID = beadID
			// bd update --claim may return only a partial metadata projection.
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}, true, nil
		},
		ListContinuation: func(context.Context, string, []string, string, string) ([]beads.Bead, error) {
			return nil, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(claim) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if claimedID != "hw-2" {
		t.Fatalf("claimed ID = %q, want hw-2", claimedID)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "work" || result.Reason != "claimed" || result.BeadID != "hw-2" || result.Assignee != "worker-1" {
		t.Fatalf("unexpected claim result: %+v", result)
	}
	if result.RootBeadID != "root-2" || result.ContinuationGroup != "body" {
		t.Fatalf("claim context = {%q %q}, want {root-2 body}", result.RootBeadID, result.ContinuationGroup)
	}
}

func TestDoHookClaimRetriesAfterClaimConflict(t *testing.T) {
	var attempts []string
	runner := func(string, string) (string, error) {
		return `[
			{"id":"hw-raced","status":"open","metadata":{"gc.routed_to":"worker"}},
			{"id":"hw-won","status":"open","metadata":{"gc.routed_to":"worker"}}
		]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			attempts = append(attempts, beadID)
			if beadID == "hw-raced" {
				return beads.Bead{}, false, nil
			}
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}, true, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(conflict) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := strings.Join(attempts, ","); got != "hw-raced,hw-won" {
		t.Fatalf("claim attempts = %q, want hw-raced,hw-won", got)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.BeadID != "hw-won" || result.Reason != "claimed" {
		t.Fatalf("unexpected claim result: %+v", result)
	}
}

// TestDoHookClaimEmitsRejectedOnLostClaim covers ADR-0009 acceptance (a): a
// second claim on a bead already live-claimed by another worker is rejected as
// a no-op and surfaces a bead.claim_rejected event naming the winner.
func TestDoHookClaimEmitsRejectedOnLostClaim(t *testing.T) {
	type rejection struct{ bead, existing, attempted string }
	var rejected []rejection
	runner := func(string, string) (string, error) {
		return `[
			{"id":"hw-lost","status":"open","metadata":{"gc.routed_to":"worker"}},
			{"id":"hw-won","status":"open","metadata":{"gc.routed_to":"worker"}}
		]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			if beadID == "hw-lost" {
				// Lost the race: the re-read shows the bead owned by worker-2.
				return beads.Bead{ID: beadID, Status: "in_progress", Assignee: "worker-2", Metadata: map[string]string{"gc.routed_to": "worker"}}, false, nil
			}
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}, true, nil
		},
		EmitClaimRejected: func(beadID, existing, attempted string) {
			rejected = append(rejected, rejection{beadID, existing, attempted})
		},
		ResolveWorkBranch: func(hookClaimWorkTree) string { return "" }, // suppress stamp noise
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(lost claim) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if len(rejected) != 1 {
		t.Fatalf("expected exactly one rejection, got %+v", rejected)
	}
	if got := rejected[0]; got.bead != "hw-lost" || got.existing != "worker-2" || got.attempted != "worker-1" {
		t.Fatalf("rejection = %+v, want {hw-lost worker-2 worker-1}", got)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.BeadID != "hw-won" || result.Reason != "claimed" {
		t.Fatalf("unexpected claim result: %+v", result)
	}
}

// TestDoHookClaimStampsWorkBranch covers ADR-0009 acceptance (d): the worker's
// branch is stamped onto the bead as gc.work_branch at claim time.
func TestDoHookClaimStampsWorkBranch(t *testing.T) {
	var stampedBead, stampedBranch, stampedAssignee string
	runner := func(string, string) (string, error) {
		return `[{"id":"hw-stamp","status":"open","metadata":{"gc.routed_to":"worker"}}]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			// gc.work_dir is what gc.work_branch is resolved from; the "/tmp/work"
			// store dir this test passes to doHookClaim is deliberately not it (gc-j4sr).
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{
				"gc.routed_to": "worker",
				"gc.work_dir":  "/worktrees/hw-stamp",
			}}, true, nil
		},
		ResolveWorkBranch: func(hookClaimWorkTree) string { return "bd-hw-stamp" },
		StampWorkMeta: func(_ context.Context, _ string, _ []string, beadID, assignee string, patch map[string]string) error {
			stampedBead, stampedAssignee, stampedBranch = beadID, assignee, patch["gc.work_branch"]
			return nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(stamp) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if stampedBead != "hw-stamp" || stampedBranch != "bd-hw-stamp" || stampedAssignee != "worker-1" {
		t.Fatalf("stamp = bead %q branch %q assignee %q, want hw-stamp/bd-hw-stamp/worker-1", stampedBead, stampedBranch, stampedAssignee)
	}
}

// TestDoHookClaimSkipsStampWhenBranchUnchanged guards the idempotent path: a
// claim whose bead already carries the resolved branch AND a prior
// gc.claimed_at performs no stamp write. gc.claimed_at must be preset here too
// (write-once): without it, this bead's "first claim" would always add the
// key to the patch and falsely fail the "no write" assertion.
func TestDoHookClaimSkipsStampWhenBranchUnchanged(t *testing.T) {
	var stampCalls int
	runner := func(string, string) (string, error) {
		return `[{"id":"hw-idem","status":"open","metadata":{"gc.routed_to":"worker","gc.work_branch":"bd-hw-idem","gc.claimed_at":"2026-01-01T00:00:00Z"}}]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker", "gc.work_branch": "bd-hw-idem", "gc.claimed_at": "2026-01-01T00:00:00Z"}}, true, nil
		},
		ResolveWorkBranch: func(hookClaimWorkTree) string { return "bd-hw-idem" },
		StampWorkMeta: func(_ context.Context, _ string, _ []string, _, _ string, _ map[string]string) error {
			stampCalls++
			return nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	if code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr); code != 0 {
		t.Fatalf("doHookClaim(idempotent stamp) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if stampCalls != 0 {
		t.Fatalf("stamp write count = %d, want 0 (branch already current)", stampCalls)
	}
}

func TestDoHookClaimClaimsLegacyRunTargetWorkflowRoot(t *testing.T) {
	var claimedID string
	runner := func(string, string) (string, error) {
		return `[{"id":"hw-legacy","status":"open","metadata":{"gc.kind":"workflow","gc.run_target":"worker"}}]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimedID = beadID
			return beads.Bead{
				ID:       beadID,
				Status:   "in_progress",
				Assignee: assignee,
				Metadata: map[string]string{"gc.kind": "workflow", "gc.run_target": "worker"},
			}, true, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(run_target) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if claimedID != "hw-legacy" {
		t.Fatalf("claimed ID = %q, want hw-legacy", claimedID)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.BeadID != "hw-legacy" || result.Route != "worker" {
		t.Fatalf("unexpected claim result: %+v", result)
	}
}

func TestDoHookClaimRejectsNonJSONWorkQueryOutput(t *testing.T) {
	runner := func(string, string) (string, error) { return "hw-1  open  Fix the bug\n", nil }
	ops := hookClaimOps{Runner: runner}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready", "", opts, ops, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doHookClaim(text output) = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "requires JSON work_query output") {
		t.Fatalf("stderr = %q, want JSON requirement diagnostic", stderr.String())
	}
}

func TestDoHookClaimToleratesMalformedMetadataBead(t *testing.T) {
	var claimedID string
	runner := func(string, string) (string, error) {
		// First element is undecodable — "status" is a number where beads.Bead
		// declares a string — so it is skipped; second is plain, claimable pool
		// work and must still be claimed.
		//
		// Deliberately NOT a nested-object metadata value: beads.Bead.Metadata
		// is a StringMap that coerces those to strings during decode, so such a
		// bead decodes fine and is claimed normally rather than skipped (the
		// stronger outcome). The skip path this test guards is for type errors
		// outside metadata, which that coercion does not repair.
		return `[
			{"id":"poison-1","status":5,"metadata":{"gc.routed_to":"worker"}},
			{"id":"good-1","status":"open","metadata":{"gc.routed_to":"worker"}}
		]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimedID = beadID
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}, true, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(malformed+good) = %d, want 0 (poison skipped, good claimed); stderr=%s", code, stderr.String())
	}
	if claimedID != "good-1" {
		t.Fatalf("claimed ID = %q, want good-1 (the well-formed bead)", claimedID)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "work" || result.Reason != "claimed" || result.BeadID != "good-1" {
		t.Fatalf("unexpected claim result: %+v", result)
	}
	// The skip must be observable (logged) and name the offending bead — a
	// silently-dropped bead would mask the upstream filer bug.
	if !strings.Contains(stderr.String(), "poison-1") {
		t.Fatalf("stderr = %q, want it to log the skipped malformed bead id poison-1", stderr.String())
	}
}

func TestDecodeHookClaimBeadsSkipsUndecodableBead(t *testing.T) {
	// Middle element is undecodable: "status" is a number where beads.Bead
	// declares a string. The well-formed beads on either side must still
	// decode, so one bad bead cannot halt dispatch city-wide.
	//
	// Deliberately NOT a non-string *metadata* value: beads.Bead.Metadata is a
	// StringMap that coerces those to strings during decode, so such a bead
	// decodes successfully and is never skipped — pinned by
	// TestDecodeHookClaimBeadsToleratesNonStringMetadata and
	// TestDecodeHookClaimBeadsOneBadBeadDoesNotPoisonBatch. The per-element
	// split this test covers is what protects the batch from type errors
	// OUTSIDE metadata, which that coercion does not repair.
	output := `[
		{"id":"ok-1","status":"open","metadata":{"gc.routed_to":"worker"}},
		{"id":"bad-1","status":5},
		{"id":"ok-2","status":"open"}
	]`
	candidates, skipped, err := decodeHookClaimBeads(output)
	if err != nil {
		t.Fatalf("decodeHookClaimBeads returned error %v, want nil (one malformed bead must be skipped, not fatal)", err)
	}
	gotIDs := make([]string, 0, len(candidates))
	for _, c := range candidates {
		gotIDs = append(gotIDs, c.ID)
	}
	if got, want := strings.Join(gotIDs, ","), "ok-1,ok-2"; got != want {
		t.Fatalf("decoded candidate ids = %q, want %q", got, want)
	}
	if len(skipped) != 1 || skipped[0].ID != "bad-1" {
		t.Fatalf("skipped = %+v, want exactly one skip naming bad-1", skipped)
	}
	if skipped[0].Err == nil {
		t.Fatal("skipped[0].Err = nil, want the underlying decode error for diagnostics")
	}
}

func TestDecodeHookClaimBeadsNonJSONStillErrors(t *testing.T) {
	// Plain command text (not JSON at all) must remain a hard error — the
	// per-element tolerance only relaxes decoding within a valid JSON array.
	if _, _, err := decodeHookClaimBeads("hw-1  open  Fix the bug"); err == nil {
		t.Fatal("decodeHookClaimBeads(text) = nil error, want a non-JSON error")
	}
}

func TestDoHookClaimCommandErrorKeepsProtocolStdoutEmpty(t *testing.T) {
	runner := func(string, string) (string, error) {
		return "[]\n", fmt.Errorf("timed out after 15s with partial stdout")
	}
	ops := hookClaimOps{Runner: runner}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "", opts, ops, &stdout, &stderr)
	// A timed-out read got no answer from the store, so the claim door reports
	// it as store-unavailable: exit 2 with the token, like plain gc hook.
	if code != 2 {
		t.Fatalf("doHookClaim(error) = %d, want 2", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty protocol stdout on work-query error", stdout.String())
	}
	if !strings.Contains(stderr.String(), hookStoreUnavailableToken) {
		t.Fatalf("stderr = %q, want the %s token", stderr.String(), hookStoreUnavailableToken)
	}
	if !strings.Contains(stderr.String(), "partial stdout") {
		t.Fatalf("stderr = %q, want timeout diagnostic", stderr.String())
	}
}

func TestDoHookClaimDrainAckOnNoWork(t *testing.T) {
	drained := false
	runner := func(string, string) (string, error) { return "[]", nil }
	ops := hookClaimOps{
		Runner: runner,
		DrainAck: func(io.Writer) error {
			drained = true
			return nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		DrainAck:           true,
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(no work drain) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if !drained {
		t.Fatal("drain ack was not called")
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "drain" || result.Reason != "no_work" {
		t.Fatalf("unexpected drain result: %+v", result)
	}
}

// TestClaimHookWorkRetriesLaterStoreWhenSelectedStoreLosesClaimRace is the
// post-merge regression for the federated claim race: when the discovery-
// selected store still reports ready work at claim-time re-validation but every
// claimable row is lost to another claimant before the mutation, the claim must
// drop that store and reselect across the remaining federated stores instead of
// draining as "no work" while a later store still has claimable routed work.
func TestClaimHookWorkRetriesLaterStoreWhenSelectedStoreLosesClaimRace(t *testing.T) {
	stores := []hookStore{
		{dir: "city", env: []string{"GC_STORE=city"}},
		{dir: "riga", env: []string{"GC_STORE=riga"}},
	}
	// Both stores report ready routed work on every query, so the selected
	// store's claim-time re-validation succeeds; the only reason the city claim
	// fails is the lost race below, not an emptied store.
	run := func(_, dir string, _ []string) (string, error) {
		switch dir {
		case "city":
			return `[{"id":"hw-city","status":"open","metadata":{"gc.routed_to":"worker"}}]`, nil
		case "riga":
			return `[{"id":"hw-riga","status":"open","metadata":{"gc.routed_to":"worker"}}]`, nil
		default:
			t.Fatalf("unexpected store dir %q", dir)
			return "", nil
		}
	}
	var claimDir string
	ops := hookClaimOps{
		Claim: func(_ context.Context, dir string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			if beadID == "hw-city" {
				// Lost the race: a different worker already owns the city row.
				return beads.Bead{ID: beadID, Status: "in_progress", Assignee: "worker-2", Metadata: map[string]string{"gc.routed_to": "worker"}}, false, nil
			}
			claimDir = dir
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}, true, nil
		},
		EmitClaimRejected: func(string, string, string) {},              // suppress event side effect
		ResolveWorkBranch: func(hookClaimWorkTree) string { return "" }, // suppress stamp noise
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := claimHookWorkWithRunner("bd ready --json", "city", stores[0].env, stores, opts, ops, run, func(string, error) {}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("claimHookWorkWithRunner = %d, want 0; stderr=%s", code, stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.BeadID != "hw-riga" || result.Reason != "claimed" {
		t.Fatalf("claim result = %+v, want hw-riga claimed (later store after lost city race)", result)
	}
	if claimDir != "riga" {
		t.Fatalf("winning claim ran against dir %q, want riga", claimDir)
	}
}

// TestClaimHookWorkReportsFederatedStoreErrorAfterPrimaryLosesRace is the
// post-merge regression for the primary-store error contract: once the agent's
// own (primary) store loses its claim race and is dropped from the working set,
// a later federated store must not inherit the primary's semantics — its error
// is not emitted as this session's work-query failure (the original bug:
// bestStoreWithWork keyed "own store" on slice position, so the federated store
// became index 0 after the primary was removed). It is recorded under that
// store's own name instead (hookStoreFailureReport).
//
// It used to also pin that the claim then drained as "no work". That half is
// gone: the only store left could not be read, so "no work" was never
// established, and draining retired a seat on a read that did not happen. The
// claim now exits 1 with no drain and names the store.
func TestClaimHookWorkReportsFederatedStoreErrorAfterPrimaryLosesRace(t *testing.T) {
	zeroClaimRetryPacing(t)
	stores := []hookStore{
		{dir: "city", env: []string{"GC_STORE=city"}}, // primary (own) store
		{dir: "riga", env: []string{"GC_STORE=riga"}}, // best-effort federated store
	}
	// The primary store always reports ready work, so discovery and claim-time
	// re-validation both select it; the federated store errors whenever queried.
	run := func(_, dir string, _ []string) (string, error) {
		switch dir {
		case "city":
			return `[{"id":"hw-city","status":"open","metadata":{"gc.routed_to":"worker"}}]`, nil
		case "riga":
			return "", errTestStoreTimeout
		default:
			t.Fatalf("unexpected store dir %q", dir)
			return "", nil
		}
	}
	ops := hookClaimOps{
		Claim: func(_ context.Context, _ string, _ []string, beadID, _ string) (beads.Bead, bool, error) {
			// Lost the race: a different worker already owns the only city row.
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: "worker-2", Metadata: map[string]string{"gc.routed_to": "worker"}}, false, nil
		},
		EmitClaimRejected: func(string, string, string) {},
		ResolveWorkBranch: func(hookClaimWorkTree) string { return "" },
		DrainAck:          func(io.Writer) error { return nil },
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		DrainAck:           true,
		JSON:               true,
	}

	var emitted []error
	var stdout, stderr bytes.Buffer
	code := claimHookWorkWithRunner("bd ready --json", "city", stores[0].env, stores, opts, ops, run, func(_ string, err error) { emitted = append(emitted, err) }, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("claimHookWorkWithRunner = %d, want 1 (failed read, no drain); stdout=%q stderr=%s", code, stdout.String(), stderr.String())
	}
	var store *hookStoreReadError
	if len(emitted) != 1 || !errors.As(emitted[0], &store) || store.dir != "riga" {
		t.Fatalf("emitted %v; a federated-store error after the primary lost its race must be recorded once as that store's, not as this session's own work-query failure", emitted)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want no drain result over an unread store", stdout.String())
	}
	if !strings.Contains(stderr.String(), "riga") {
		t.Fatalf("stderr = %q, want the unread federated store named", stderr.String())
	}
}

// TestClaimHookWorkUsesFallbackStoreDirEnvAndOutput covers the load-bearing
// fallback-store handoff directly at the claim entrypoint: when the discovery-
// selected store has emptied by claim-time re-validation, the claim mutation
// must run against the LATER federated store's dir, env, and captured rows — not
// the original selected store's coordinates.
func TestClaimHookWorkUsesFallbackStoreDirEnvAndOutput(t *testing.T) {
	stores := []hookStore{
		{dir: "city", env: []string{"GC_STORE=city"}},
		{dir: "riga", env: []string{"GC_STORE=riga"}},
	}
	cityCalls := 0
	run := func(_, dir string, _ []string) (string, error) {
		switch dir {
		case "city":
			cityCalls++
			if cityCalls == 1 {
				// Discovery sees ready work in the city store...
				return `[{"id":"hw-city","status":"open","metadata":{"gc.routed_to":"worker"}}]`, nil
			}
			// ...but it has emptied by claim-time re-validation (and stays empty).
			return `[]`, nil
		case "riga":
			return `[{"id":"hw-riga","status":"open","metadata":{"gc.routed_to":"worker"}}]`, nil
		default:
			t.Fatalf("unexpected store dir %q", dir)
			return "", nil
		}
	}
	var claimDir string
	var claimEnv []string
	ops := hookClaimOps{
		Claim: func(_ context.Context, dir string, env []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimDir, claimEnv = dir, env
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}, true, nil
		},
		ResolveWorkBranch: func(hookClaimWorkTree) string { return "" },
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := claimHookWorkWithRunner("bd ready --json", "city", stores[0].env, stores, opts, ops, run, func(string, error) {}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("claimHookWorkWithRunner = %d, want 0; stderr=%s", code, stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.BeadID != "hw-riga" {
		t.Fatalf("claim result = %+v, want hw-riga (fallback store's captured row)", result)
	}
	if claimDir != "riga" {
		t.Fatalf("claim ran against dir %q, want riga (fallback store dir)", claimDir)
	}
	if len(claimEnv) != 1 || claimEnv[0] != "GC_STORE=riga" {
		t.Fatalf("claim ran with env %v, want [GC_STORE=riga] (fallback store env)", claimEnv)
	}
}

func TestDoHookClaimPreassignsContinuationGroupSiblings(t *testing.T) {
	var assigned []string
	runner := func(string, string) (string, error) {
		return `[{"id":"hw-3","status":"open","metadata":{"gc.routed_to":"worker","gc.root_bead_id":"root-1","gc.continuation_group":"body"}}]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			return beads.Bead{
				ID:       beadID,
				Status:   "in_progress",
				Assignee: assignee,
				Metadata: map[string]string{
					"gc.routed_to":          "worker",
					"gc.root_bead_id":       "root-1",
					"gc.continuation_group": "body",
				},
			}, true, nil
		},
		ListContinuation: func(context.Context, string, []string, string, string) ([]beads.Bead, error) {
			return []beads.Bead{
				{ID: "hw-3", Status: "open", Metadata: map[string]string{"gc.routed_to": "worker"}},
				{ID: "hw-4", Status: "open", Metadata: map[string]string{"gc.routed_to": "worker"}},
				{ID: "hw-other", Status: "open", Metadata: map[string]string{"gc.routed_to": "other"}},
				{ID: "hw-taken", Status: "open", Assignee: "other-session", Metadata: map[string]string{"gc.routed_to": "worker"}},
			}, nil
		},
		AssignContinuation: func(_ context.Context, _ string, _ []string, beadID, assignee string) error {
			assigned = append(assigned, beadID+"="+assignee)
			return nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(continuation) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := strings.Join(assigned, ","); got != "hw-4=worker-1" {
		t.Fatalf("assigned continuation siblings = %q, want hw-4=worker-1", got)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if got := strings.Join(result.ContinuationAssigned, ","); got != "hw-4" {
		t.Fatalf("continuation assigned in result = %q, want hw-4", got)
	}
	if result.RootBeadID != "root-1" || result.ContinuationGroup != "body" {
		t.Fatalf("claim context = {%q %q}, want {root-1 body}", result.RootBeadID, result.ContinuationGroup)
	}
	validateJSONAgainstResultSchema(t, []string{"hook"}, stdout.Bytes())
}

func TestHookCommandError(t *testing.T) {
	runner := func(string, string) (string, error) { return "", fmt.Errorf("command failed") }
	var stdout, stderr bytes.Buffer
	code := doHook("bd ready", "", false, runner, &stdout, &stderr, hookVisibility{})
	// A failed query is not the no-work exit 1.
	if code != hookExitWorkQueryFailed {
		t.Errorf("doHook(error) = %d, want %d", code, hookExitWorkQueryFailed)
	}
	if !strings.Contains(stderr.String(), "command failed") {
		t.Errorf("stderr = %q, want to contain %q", stderr.String(), "command failed")
	}
}

// TestHookCommandErrorPrintsPartialOutput pins that an ordinary work-query
// failure still prints whatever output the runner returned with it before
// exiting 1. TestDoHookStoreUnavailableSuppressesPartialStdout is the companion:
// a store-unavailable failure, such as a timed-out query, prints none of it.
func TestHookCommandErrorPrintsPartialOutput(t *testing.T) {
	runner := func(string, string) (string, error) {
		return "[]\n", fmt.Errorf("running work query %q: exit status 1: invalid value for --limit", "bd ready")
	}
	var stdout, stderr bytes.Buffer
	code := doHook("bd ready", "", false, runner, &stdout, &stderr, hookVisibility{})
	// The partial stdout may read "[]"; the exit code is what keeps a timeout
	// from reading as an empty queue.
	if code != hookExitWorkQueryFailed {
		t.Errorf("doHook(error with output) = %d, want %d", code, hookExitWorkQueryFailed)
	}
	if got := stdout.String(); got != "[]" {
		t.Errorf("stdout = %q, want partial JSON output", got)
	}
	if !strings.Contains(stderr.String(), "invalid value for --limit") {
		t.Errorf("stderr = %q, want the work-query diagnostic", stderr.String())
	}
	if strings.Contains(stderr.String(), hookStoreUnavailableToken) {
		t.Errorf("stderr = %q carries the store-unavailable token for an ordinary failure", stderr.String())
	}
}

func TestShellWorkQueryWithEnvTimeoutReportsPartialOutput(t *testing.T) {
	oldTimeout := hookWorkQueryTimeout
	hookWorkQueryTimeout = 200 * time.Millisecond
	if goruntime.GOOS == "windows" {
		// PowerShell takes longer than that to start, so it would print nothing.
		hookWorkQueryTimeout = 10 * time.Second
	}
	t.Cleanup(func() { hookWorkQueryTimeout = oldTimeout })

	out, err := shellWorkQueryWithEnv(platformCommand("printf '[]\\n'; sleep 1", "Write-Output '[]'; Start-Sleep -Seconds 60"), "", nil)
	if err == nil {
		t.Fatal("shellWorkQueryWithEnv() error = nil, want timeout")
	}
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("stdout = %q, want partial JSON output", out)
	}
	if !strings.Contains(err.Error(), "partial stdout") {
		t.Fatalf("error = %v, want partial stdout diagnostic", err)
	}
}

func TestHookInjectNoWork(t *testing.T) {
	runner := func(string, string) (string, error) { return "", nil }
	var stdout, stderr bytes.Buffer
	code := doHook("bd ready", "", true, runner, &stdout, &stderr, hookVisibility{})
	if code != 0 {
		t.Errorf("doHook(inject, no work) = %d, want 0", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
}

func TestHookNoReadyMessagePrintsButExitsOne(t *testing.T) {
	runner := func(string, string) (string, error) {
		return "✨ No ready work found (all issues have blocking dependencies)\n", nil
	}
	var stdout, stderr bytes.Buffer
	code := doHook("bd ready", "", false, runner, &stdout, &stderr, hookVisibility{})
	if code != 1 {
		t.Errorf("doHook(no-ready-message) = %d, want 1", code)
	}
	if !strings.Contains(stdout.String(), "No ready work found") {
		t.Errorf("stdout = %q, want no-ready message", stdout.String())
	}
}

func TestHookInjectSuppressesNoReadyMessage(t *testing.T) {
	runner := func(string, string) (string, error) {
		return "✨ No ready work found (all issues have blocking dependencies)\n", nil
	}
	var stdout, stderr bytes.Buffer
	code := doHook("bd ready", "", true, runner, &stdout, &stderr, hookVisibility{})
	if code != 0 {
		t.Errorf("doHook(inject, no-ready-message) = %d, want 0", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
}

func TestHookInjectIsNonIntrusiveWithWork(t *testing.T) {
	runner := func(string, string) (string, error) { return "hw-1  open  Fix the bug\n", nil }
	var stdout, stderr bytes.Buffer
	code := doHook("bd ready", "", true, runner, &stdout, &stderr, hookVisibility{})
	if code != 0 {
		t.Errorf("doHook(inject, work) = %d, want 0", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty non-intrusive inject output", stdout.String())
	}
}

func TestHookInjectDoesNotRunWorkQuery(t *testing.T) {
	called := false
	runner := func(string, string) (string, error) {
		called = true
		return "hw-1  open  Fix the bug\n", nil
	}
	var stdout, stderr bytes.Buffer
	code := doHook("bd ready", "", true, runner, &stdout, &stderr, hookVisibility{})
	if code != 0 {
		t.Errorf("doHook(inject, work) = %d, want 0", code)
	}
	if called {
		t.Fatal("inject mode ran the work query even though its output is ignored")
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty non-intrusive inject output", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}

func TestHookRunTimesOutAndFailsOpenWhenConfigured(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	restore := setHookRunExecutableForTest(t)
	defer restore()

	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := cmdHookRun([]string{"-c", "sleep 10"}, hookRunOptions{
		Timeout:         50 * time.Millisecond,
		TimeoutExitCode: 0,
	}, nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHookRun timeout code = %d, want fail-open 0; stderr=%s", code, stderr.String())
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cmdHookRun timeout took %s, want bounded below provider hook timeout", elapsed)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "timed out after 50ms") {
		t.Fatalf("stderr = %q, want timeout diagnostic", stderr.String())
	}
}

func TestHookRunPreservesChildExitCodeAndOutput(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	restore := setHookRunExecutableForTest(t)
	defer restore()

	var stdout, stderr bytes.Buffer
	code := cmdHookRun([]string{"-c", "printf ok; exit 7"}, hookRunOptions{
		Timeout:         time.Second,
		TimeoutExitCode: 124,
	}, nil, &stdout, &stderr)
	if code != 7 {
		t.Fatalf("cmdHookRun code = %d, want child exit 7; stderr=%s", code, stderr.String())
	}
	if stdout.String() != "ok" {
		t.Fatalf("stdout = %q, want ok", stdout.String())
	}
}

// TestHookRunForwardsStdinToChild guards the regression where `gc hook run`
// left cmd.Stdin nil, so wrapped commands such as `nudge drain --inject` saw
// /dev/null instead of the provider UserPromptSubmit JSON and silently dropped
// context-pressure injection. The child here echoes its stdin; the wrapper must
// forward the piped input through to it.
func TestHookRunForwardsStdinToChild(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	restore := setHookRunExecutableForTest(t)
	defer restore()

	const payload = `{"transcript_path":"/tmp/transcript.jsonl"}`
	var stdout, stderr bytes.Buffer
	code := cmdHookRun([]string{"-c", "cat"}, hookRunOptions{
		Timeout:         time.Second,
		TimeoutExitCode: 124,
	}, strings.NewReader(payload), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHookRun code = %d, want 0; stderr=%s", code, stderr.String())
	}
	if stdout.String() != payload {
		t.Fatalf("child stdin not forwarded: stdout = %q, want %q", stdout.String(), payload)
	}
}

// TestHookRunDiscardsPartialStdoutOnTimeout guards the fail-open contract: a
// child that prints partial injectable output and then wedges past the timeout
// must not leak that partial output to the provider. The wrapper buffers child
// stdout and discards it when the deadline fires.
func TestHookRunDiscardsPartialStdoutOnTimeout(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	restore := setHookRunExecutableForTest(t)
	defer restore()

	var stdout, stderr bytes.Buffer
	code := cmdHookRun([]string{"-c", "printf partial; sleep 10"}, hookRunOptions{
		Timeout:         50 * time.Millisecond,
		TimeoutExitCode: 0,
	}, nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHookRun timeout code = %d, want fail-open 0; stderr=%s", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("partial stdout leaked on timeout: stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "timed out after 50ms") {
		t.Fatalf("stderr = %q, want timeout diagnostic", stderr.String())
	}
}

// TestHookRunCommandForwardsStdinAndArgsAfterDoubleDash exercises the full
// production wiring through the real Cobra command: flags before `--` are
// parsed by `gc hook run`, the args after `--` reach the wrapped child
// verbatim, and the command's stdin (defaulting to os.Stdin in production,
// injected here via SetIn) is forwarded to the child. The child echoes its
// stdin, so a passthrough failure shows up as empty stdout.
func TestHookRunCommandForwardsStdinAndArgsAfterDoubleDash(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	restore := setHookRunExecutableForTest(t)
	defer restore()

	const payload = `{"transcript_path":"/tmp/transcript.jsonl"}`
	var stdout, stderr bytes.Buffer
	cmd := newHookCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"run", "--timeout", "5s", "--timeout-exit-code", "0", "--", "-c", "cat"})
	cmd.SetIn(strings.NewReader(payload))
	if err := cmd.Execute(); err != nil {
		t.Fatalf("gc hook run failed: %v; stderr=%s", err, stderr.String())
	}
	if stdout.String() != payload {
		t.Fatalf("cobra hook run did not forward stdin through `--`: stdout = %q, want %q", stdout.String(), payload)
	}
}

func TestHookCommandCodexInjectDoesNotBlockStop(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
work_query = "printf '[{\"id\":\"hw-1\",\"title\":\"Fix the bug\"}]'"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY", cityDir)

	var stdout, stderr bytes.Buffer
	cmd := newHookCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"worker", "--inject", "--hook-format", "codex"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("gc hook command failed: %v; stderr=%s", err, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty non-blocking Stop hook output", stdout.String())
	}
}

func TestHookCommandInjectSkipsConfiguredWorkQuery(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "work-query-ran")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := fmt.Sprintf(`[workspace]
name = "test-city"

[[agent]]
name = "worker"
work_query = "printf ran > %q"
`, marker)
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY", cityDir)

	var stdout, stderr bytes.Buffer
	cmd := newHookCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"worker", "--inject", "--hook-format", "codex"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("gc hook command failed: %v; stderr=%s", err, stderr.String())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("inject mode ran configured work_query; marker stat err=%v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty non-blocking Stop hook output", stdout.String())
	}
}

func TestHookCommandHookFormatIsIgnoredForNonInjectOutput(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
work_query = ` + strconv.Quote(printJSONCommand(`[{"id":"hw-1","title":"Fix the bug"}]`)) + `
` + builtinImportsTOML("core", "bd")
	writeBuiltinImportsLock(t, cityDir, "core", "bd")
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY", cityDir)

	run := func(args ...string) (string, string, error) {
		var stdout, stderr bytes.Buffer
		cmd := newHookCmd(&stdout, &stderr)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return stdout.String(), stderr.String(), err
	}

	rawOut, rawErr, err := run("worker")
	if err != nil {
		t.Fatalf("gc hook worker failed: %v; stderr=%s", err, rawErr)
	}
	formattedOut, formattedErr, err := run("worker", "--hook-format", "codex")
	if err != nil {
		t.Fatalf("gc hook worker --hook-format codex failed: %v; stderr=%s", err, formattedErr)
	}
	if formattedOut != rawOut {
		t.Fatalf("hook-format changed non-inject output:\nraw:       %q\nformatted: %q", rawOut, formattedOut)
	}
	if formattedErr != rawErr {
		t.Fatalf("hook-format changed non-inject stderr:\nraw:       %q\nformatted: %q", rawErr, formattedErr)
	}
	if strings.Contains(formattedOut, "system-reminder") {
		t.Fatalf("non-inject hook output was provider-formatted: %q", formattedOut)
	}
}

func TestHookCommandClaimUsesCanonicalActorAndPreassignsContinuation(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	fakeBin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "bd.log")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeBD := filepath.Join(fakeBin, "bd")
	script := fmt.Sprintf(`#!/bin/sh
printf 'actor=%%s args=%%s\n' "${BEADS_ACTOR:-}" "$*" >> %q
case "$*" in
  *"update hw-claim --claim --json"*)
    printf '[{"id":"hw-claim","status":"in_progress","assignee":"%%s","metadata":{"gc.routed_to":"worker","gc.root_bead_id":"root-1","gc.continuation_group":"body"}}]' "${BEADS_ACTOR:-}"
    ;;
  *"show --json hw-claim"*)
    printf '[{"id":"hw-claim","status":"in_progress","assignee":"%%s","metadata":{"gc.routed_to":"worker","gc.root_bead_id":"root-1","gc.continuation_group":"body"}}]' "${BEADS_ACTOR:-}"
    ;;
  *"list --json --status=open"*"gc.continuation_group=body"*"gc.root_bead_id=root-1"*)
    printf '[{"id":"hw-claim","status":"open","metadata":{"gc.routed_to":"worker","gc.root_bead_id":"root-1","gc.continuation_group":"body"}},{"id":"hw-next","status":"open","metadata":{"gc.routed_to":"worker","gc.root_bead_id":"root-1","gc.continuation_group":"body"}},{"id":"hw-other","status":"open","metadata":{"gc.routed_to":"other","gc.root_bead_id":"root-1","gc.continuation_group":"body"}}]'
    ;;
  *"update --json hw-next --assignee session-id-1"*)
    printf '[{"id":"hw-next","status":"open","assignee":"worker-1","metadata":{"gc.routed_to":"worker"}}]'
    ;;
  *"query --json ephemeral=true AND status=open --limit 0"*)
    printf '[]'
    ;;
  *"gc.routed_to=worker"* )
    printf '[{"id":"hw-claim","status":"open","metadata":{"gc.routed_to":"worker","gc.root_bead_id":"root-1","gc.continuation_group":"body"}}]'
    ;;
  *)
    printf '[]'
    ;;
esac
`, logPath)
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_TEMPLATE", "worker")
	t.Setenv("GC_ALIAS", "worker-1")
	t.Setenv("GC_SESSION_ID", "session-id-1")
	t.Setenv("GC_SESSION_NAME", "test-city--worker-1")
	t.Setenv("GC_SESSION_ORIGIN", "ephemeral")

	var stdout, stderr bytes.Buffer
	code := cmdHookWithOptions(nil, hookCommandOptions{Claim: true, JSON: true}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHookWithOptions(--claim) = %d, want 0; stdout=%q stderr=%s", code, stdout.String(), stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.BeadID != "hw-claim" || result.Assignee != "worker-1" || result.Reason != "claimed" {
		t.Fatalf("unexpected claim result: %+v", result)
	}
	if result.RootBeadID != "root-1" || result.ContinuationGroup != "body" {
		t.Fatalf("claim context = {%q %q}, want {root-1 body}", result.RootBeadID, result.ContinuationGroup)
	}
	if got := strings.Join(result.ContinuationAssigned, ","); got != "hw-next" {
		t.Fatalf("continuation assigned = %q, want hw-next", got)
	}
	validateJSONAgainstResultSchema(t, []string{"hook"}, stdout.Bytes())
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", logPath, err)
	}
	logText := string(logData)
	if !strings.Contains(logText, "actor=worker-1 args=update hw-claim --claim --json") {
		t.Fatalf("bd claim did not use canonical BEADS_ACTOR=worker-1; log:\n%s", logText)
	}
	if !strings.Contains(logText, "actor=worker-1 args=show --json hw-claim") {
		t.Fatalf("bd canonical read did not use BEADS_ACTOR=worker-1; log:\n%s", logText)
	}
	// The claim itself is actored and assigned as worker-1 (the alias read paths
	// query through GC_AGENT), but the continuation pin is a session binding: the
	// sibling must name GC_SESSION_ID so wake demand and the continuation
	// backstop can both resolve it back to this session.
	if !strings.Contains(logText, "args=update --json hw-next --assignee session-id-1") {
		t.Fatalf("continuation sibling was not preassigned to the session id; log:\n%s", logText)
	}
	if strings.Contains(logText, "args=update hw-other --assignee") {
		t.Fatalf("continuation preassignment crossed route target; log:\n%s", logText)
	}
}

func TestHookSessionAgentForQueryPrefersOwnershipIdentity(t *testing.T) {
	for _, tc := range []struct {
		name        string
		alias       string
		actor       string
		agent       string
		sessionName string
		want        string
	}{
		{name: "alias", alias: "rig/worker", actor: "session-id", agent: "stale", sessionName: "rig--worker", want: "rig/worker"},
		{name: "durable actor fallback", actor: "session-id", agent: "stale", sessionName: "s-session-id", want: "session-id"},
		{name: "compatibility fallback", agent: "session-id", sessionName: "s-session-id", want: "session-id"},
		{name: "runtime fallback", sessionName: "rig--worker", want: "rig--worker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearGCEnv(t)
			t.Setenv("GC_ALIAS", tc.alias)
			t.Setenv("BEADS_ACTOR", tc.actor)
			t.Setenv("GC_AGENT", tc.agent)
			t.Setenv("GC_SESSION_NAME", tc.sessionName)
			if got := hookSessionAgentForQuery(); got != tc.want {
				t.Fatalf("hookSessionAgentForQuery() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCmdHookSessionTemplateContextDoesNotScanSessionsForName(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	fakeBin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "bd.log")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeBD := filepath.Join(fakeBin, "bd")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\nprintf '[]'\n", logPath)
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_TEMPLATE", "worker")
	t.Setenv("GC_ALIAS", "worker-1")
	t.Setenv("GC_SESSION_ID", "mc-session")
	t.Setenv("GC_SESSION_NAME", "runtime-session")

	var stdout, stderr bytes.Buffer
	code := cmdHookWithFormat(nil, false, "", &stdout, &stderr)
	if code != 1 {
		t.Fatalf("cmdHookWithFormat() = %d, want 1 for empty work; stderr=%s", code, stderr.String())
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", logPath, err)
	}
	logText := string(logData)
	if strings.Contains(logText, "--label=gc:session") {
		t.Fatalf("gc hook scanned all session beads before running work_query:\n%s", logText)
	}
	if !strings.Contains(logText, "--assignee=runtime-session") {
		t.Fatalf("gc hook did not pass runtime session name into work_query; bd log:\n%s", logText)
	}
}

func TestCmdHookExplicitTargetDoesNotInheritCallerSessionOrigin(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	clearInheritedCityRoutingEnv(t)
	cityDir := t.TempDir()
	fakeBin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "bd.log")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeBD := filepath.Join(fakeBin, "bd")
	script := fmt.Sprintf(`#!/bin/sh
printf 'origin=%%s alias=%%s session_id=%%s template=%%s args=%%s\n' "${GC_SESSION_ORIGIN:-}" "${GC_ALIAS:-}" "${GC_SESSION_ID:-}" "${GC_TEMPLATE:-}" "$*" >> %q
case "$*" in
  *"--metadata-field gc.routed_to=worker"*) printf '[{"id":"hw-1","title":"routed work"}]' ;;
  *) printf '[]' ;;
esac
`, logPath)
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_ALIAS", "gastown.mayor")
	t.Setenv("GC_AGENT", "gastown.mayor")
	t.Setenv("GC_SESSION_ID", "mayor-session-id")
	t.Setenv("GC_SESSION_NAME", "mayor-session")
	t.Setenv("GC_SESSION_ORIGIN", "attached")
	t.Setenv("GC_TEMPLATE", "gastown.mayor")

	var stdout, stderr bytes.Buffer
	code := cmdHook([]string{"worker"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook(explicit target) = %d, want 0; stdout=%q stderr=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"hw-1"`) {
		t.Fatalf("stdout = %q, want routed work", stdout.String())
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", logPath, err)
	}
	logText := string(logData)
	var workQueryLog strings.Builder
	for _, line := range strings.Split(logText, "\n") {
		if strings.Contains(line, "args=list --status") || strings.Contains(line, "args=ready ") {
			workQueryLog.WriteString(line)
			workQueryLog.WriteByte('\n')
		}
	}
	workQueryText := workQueryLog.String()
	if !strings.Contains(workQueryText, "--metadata-field gc.routed_to=worker") {
		t.Fatalf("explicit hook target did not reach routed queue tier; bd log:\n%s", workQueryText)
	}
	for _, leaked := range []string{
		"origin=attached",
		"alias=gastown.mayor",
		"session_id=mayor-session-id",
		"template=gastown.mayor",
	} {
		if strings.Contains(workQueryText, leaked) {
			t.Fatalf("caller session env leaked into explicit hook target (%s):\n%s", leaked, workQueryText)
		}
	}
}

// TestCmdHookClaimsRoutedToRoot is the #2763 end-to-end regression (writer-side
// fix; ga-eld2x): a graph.v2 workflow root routed to a pool stamps gc.routed_to
// — the sole persisted routing key — and `gc hook <pool>` must surface it via
// the worker claim query. Before the writer fix the root stamped only
// gc.run_target, which the claim query does not read, so the routed root was
// never claimed and the spawned worker idle-reaped with the work orphaned.
func TestCmdHookClaimsRoutedToRoot(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	clearInheritedCityRoutingEnv(t)
	cityDir := t.TempDir()
	fakeBin := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	// Fake bd returns the routed root only for the gc.routed_to predicate.
	script := `#!/bin/sh
case "$*" in
  *"--metadata-field gc.routed_to=worker"*) printf '[{"id":"graph-root","title":"routed work"}]' ;;
  *) printf '[]' ;;
esac
`
	if err := os.WriteFile(filepath.Join(fakeBin, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_SESSION_ORIGIN", "ephemeral")

	var stdout, stderr bytes.Buffer
	code := cmdHook([]string{"worker"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook(worker) = %d, want 0; stdout=%q stderr=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"graph-root"`) {
		t.Fatalf("gc hook did not surface the routed_to graph root: stdout=%q", stdout.String())
	}
}

func TestCmdHookPoolDemandOriginGate(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	fakeBin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "bd.log")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
max_active_sessions = 3

[[named_session]]
template = "worker"
mode = "on_demand"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
case "$*" in
  *"--metadata-field gc.routed_to=worker"*) printf '[{"id":"pool-work","title":"routed work"}]' ;;
  *) printf '[]' ;;
esac
`, logPath)
	if err := os.WriteFile(filepath.Join(fakeBin, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		origin     string
		alias      string
		session    string
		wantCode   int
		wantRouted bool
	}{
		// Ephemeral pool seat: the routed tier runs unconditionally (unchanged).
		{name: "demand-created pool", origin: "ephemeral", alias: "worker-1", session: "test-city--worker-1", wantCode: 0, wantRouted: true},
		// API-created adhoc seat (issue #5009): origin stays ephemeral once the
		// controller honors session_origin_explicit, so the gate itself needs
		// no change — this row pins that the admission is the origin's, not a
		// pool-marker's (the seat carries none).
		{name: "api adhoc seat", origin: "ephemeral", alias: "worker-adhoc-api", session: "test-city--worker-adhoc-api", wantCode: 0, wantRouted: true},
		// Manual session whose probe target (poolDemandTarget() == "worker") is NOT
		// its own alias: the origin gate keeps it out of another queue's generic
		// routed demand. Self-target admit does not fire ("worker" != alias).
		{name: "manual", origin: "manual", alias: "worker-adhoc-manual", session: "worker-adhoc-manual", wantCode: 1},
		// Named session probing its OWN claim identity (GC_ALIAS == poolDemandTarget()
		// == "worker"): the gate admits self-routed discovery so the session can
		// claim work routed to itself. This is the C2 fix (ga-6wkhl) and the direct
		// analog of the live olivia specimen (origin=named, alias=olivia,
		// routed_to=olivia); before the fix the gate exit-0'd here and the named
		// session deadlocked on its own frontier bead.
		{name: "named", origin: "named", alias: "worker", session: "test-city--worker", wantCode: 0, wantRouted: true},
		// Manual session an operator deliberately aliased as the queue identity
		// (`gc session new worker --alias worker`; a user-supplied alias forces
		// origin=manual, sessionOriginForConfiguredNamed). Admission is keyed on
		// claim identity, not origin: GC_ALIAS == poolDemandTarget(), so the same
		// self-target admit fires and the routed tier runs. This row pins the
		// widened population as intent — a future tightening scoped to
		// origin=named would redden here instead of silently regressing.
		{name: "manual self-target", origin: "manual", alias: "worker", session: "worker", wantCode: 0, wantRouted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearGCEnv(t)
			clearInheritedCityRoutingEnv(t)
			t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("GC_BEADS", "exec:"+filepath.Join(fakeBin, "bd"))
			t.Setenv("GC_CITY", cityDir)
			t.Setenv("GC_TEMPLATE", "worker")
			t.Setenv("GC_ALIAS", tc.alias)
			t.Setenv("GC_SESSION_ID", "session-"+strings.ReplaceAll(tc.name, " ", "-"))
			t.Setenv("GC_SESSION_NAME", tc.session)
			t.Setenv("GC_SESSION_ORIGIN", tc.origin)
			if err := os.WriteFile(logPath, nil, 0o644); err != nil {
				t.Fatal(err)
			}

			var stdout, stderr bytes.Buffer
			code := cmdHook(nil, &stdout, &stderr)
			if code != tc.wantCode {
				t.Fatalf("cmdHook() = %d, want %d; stdout=%q stderr=%s", code, tc.wantCode, stdout.String(), stderr.String())
			}
			if got := strings.Contains(stdout.String(), `"pool-work"`); got != tc.wantRouted {
				t.Fatalf("routed work visible = %v, want %v; stdout=%q", got, tc.wantRouted, stdout.String())
			}
			logData, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(logData), "--metadata-field gc.routed_to=worker"); got != tc.wantRouted {
				t.Fatalf("routed query executed = %v, want %v; bd log:\n%s", got, tc.wantRouted, logData)
			}
		})
	}
}

// TestCmdHookAPICreatedAgentSeatClaimsRoutedWorkAfterSync is the #5009
// end-to-end proof: a configured-agent API create persists an adhoc
// pool-marker-free row (session_origin=ephemeral, session_origin_explicit),
// the controller reconciles it once (desired-state build plus sync — the
// legacy-manual classifier's home turf), and a hook run whose env derives
// from the re-read row still sees the routed-pool tier: the origin gate
// admits the seat and it exits with the routed work. Before the fix the
// reconciliation rewrote the origin to manual and the gate exited first.
func TestCmdHookAPICreatedAgentSeatClaimsRoutedWorkAfterSync(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	fakeBin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "bd.log")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
max_active_sessions = 3

[[named_session]]
template = "worker"
mode = "on_demand"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
case "$*" in
  *"--metadata-field gc.routed_to=worker"*) printf '[{"id":"pool-work","title":"routed work"}]' ;;
  *) printf '[]' ;;
esac
`, logPath)
	if err := os.WriteFile(filepath.Join(fakeBin, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Seed the row exactly as the kind=agent API create persists it.
	const sessionName = "test-city--worker-adhoc-api"
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), sessionName, runtime.Config{}); err != nil {
		t.Fatalf("start fake session: %v", err)
	}
	clk := &clock.Fake{Time: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	bead, err := store.Create(beads.Bead{
		Title:  "adhoc worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:worker"},
		Metadata: map[string]string{
			"template":                               "worker",
			"session_name":                           sessionName,
			"agent_name":                             "worker-adhoc-api",
			"state":                                  "active",
			"session_origin":                         "ephemeral",
			session.SessionOriginExplicitMetadataKey: "true",
		},
	})
	if err != nil {
		t.Fatalf("creating api-shaped bead: %v", err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:         "worker",
			StartCommand: "true",
			WorkQuery:    "printf ''",
		}},
	}

	// One controller reconciliation pass over the row.
	var buildErr, syncErr bytes.Buffer
	ds := buildDesiredState("test-city", cityDir, clk.Now(), cfg, sp, store, &buildErr)
	if _, ok := ds.State[sessionName]; !ok {
		t.Fatalf("api-created agent session missing from desired state; stderr=%s", buildErr.String())
	}
	syncSessionBeads(cityDir, store, ds.State, sp, allConfiguredDS(ds.State), cfg, clk, &syncErr, false)
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", bead.ID, err)
	}
	if origin := got.Metadata["session_origin"]; origin != "ephemeral" {
		t.Fatalf("session_origin = %q after sync, want ephemeral", origin)
	}

	// The hook's env is what a start under this row would export.
	env := session.RuntimeEnvWithSessionContext(sessionInfoFromBead(got), 1, 1, "tok")
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_BEADS", "exec:"+filepath.Join(fakeBin, "bd"))
	t.Setenv("GC_CITY", cityDir)
	for _, key := range []string{"GC_TEMPLATE", "GC_ALIAS", "GC_SESSION_ID", "GC_SESSION_NAME", "GC_SESSION_ORIGIN"} {
		t.Setenv(key, env[key])
	}
	if err := os.WriteFile(logPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdHook(nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook() = %d, want 0 (routed work visible); stdout=%q stderr=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"pool-work"`) {
		t.Fatalf("routed work not visible in stdout: %q", stdout.String())
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logData), "--metadata-field gc.routed_to=worker") {
		t.Fatalf("routed query not executed; bd log:\n%s", logData)
	}
}

// TestCmdHookGenuineManualSessionStaysExcludedFromRoutedPoolDemand is the
// counterpart pin of TestCmdHookAPICreatedAgentSeatClaimsRoutedWorkAfterSync:
// a genuine manual seat (`gc session new` shape — session_origin=manual, no
// marker, adhoc alias) goes through the same controller reconciliation and
// hook run and must stay OUT of the routed-pool tier: no routed query ever
// reaches bd, the hook exits with no work. The #5009 fix may not widen the
// gate's population; this row passes before and after it by design.
func TestCmdHookGenuineManualSessionStaysExcludedFromRoutedPoolDemand(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	fakeBin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "bd.log")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
max_active_sessions = 3

[[named_session]]
template = "worker"
mode = "on_demand"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
case "$*" in
  *"--metadata-field gc.routed_to=worker"*) printf '[{"id":"pool-work","title":"routed work"}]' ;;
  *) printf '[]' ;;
esac
`, logPath)
	if err := os.WriteFile(filepath.Join(fakeBin, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Seed the row the way `gc session new` persists it.
	const sessionName = "test-city--worker-adhoc-manual"
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), sessionName, runtime.Config{}); err != nil {
		t.Fatalf("start fake session: %v", err)
	}
	clk := &clock.Fake{Time: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	bead, err := store.Create(beads.Bead{
		Title:  "manual worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:worker"},
		Metadata: map[string]string{
			"template":       "worker",
			"session_name":   sessionName,
			"agent_name":     "worker-adhoc-manual",
			"state":          "active",
			"session_origin": "manual",
		},
	})
	if err != nil {
		t.Fatalf("creating manual-shaped bead: %v", err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:         "worker",
			StartCommand: "true",
			WorkQuery:    "printf ''",
		}},
	}

	// One controller reconciliation pass over the row.
	var buildErr, syncErr bytes.Buffer
	ds := buildDesiredState("test-city", cityDir, clk.Now(), cfg, sp, store, &buildErr)
	if _, ok := ds.State[sessionName]; !ok {
		t.Fatalf("manual session missing from desired state; stderr=%s", buildErr.String())
	}
	syncSessionBeads(cityDir, store, ds.State, sp, allConfiguredDS(ds.State), cfg, clk, &syncErr, false)
	got, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", bead.ID, err)
	}
	if origin := got.Metadata["session_origin"]; origin != "manual" {
		t.Fatalf("session_origin = %q after sync, want manual", origin)
	}

	env := session.RuntimeEnvWithSessionContext(sessionInfoFromBead(got), 1, 1, "tok")
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_BEADS", "exec:"+filepath.Join(fakeBin, "bd"))
	t.Setenv("GC_CITY", cityDir)
	for _, key := range []string{"GC_TEMPLATE", "GC_ALIAS", "GC_SESSION_ID", "GC_SESSION_NAME", "GC_SESSION_ORIGIN"} {
		t.Setenv(key, env[key])
	}
	if err := os.WriteFile(logPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdHook(nil, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("cmdHook() = %d, want 1 (no work for a manual seat); stdout=%q stderr=%s", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), `"pool-work"`) {
		t.Fatalf("routed work leaked to a manual seat: %q", stdout.String())
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(logData), "--metadata-field gc.routed_to=worker") {
		t.Fatalf("routed query executed for a manual seat; bd log:\n%s", logData)
	}
}

// TestCmdHookClaimSuffixedPoolWorkerDoesNotAdoptBareTemplateInProgressWork is
// the ga-80pen8 end-to-end regression: "builder" is BOTH a [[named_session]]
// holder's own identity AND a pool template shared by suffixed instances
// (max_active_sessions > 1), mirroring the config shape confirmed in the
// field incident. A suffixed pool worker resolves its config via the
// GC_TEMPLATE fallback, so its resolvedAgentName is the bare template — which
// is ALSO the named holder's identity. Before the fix, that let the worker
// adopt the holder's in_progress bead through hookClaimExistingAssignment
// without ever going through the store.Claim CAS, so two identities worked
// (and closed) the same bead. The worker must instead drain no_work, and the
// claim mutation must never run for a bead it does not own.
func TestCmdHookClaimSuffixedPoolWorkerDoesNotAdoptBareTemplateInProgressWork(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "builder"
max_active_sessions = 3
work_query = ` + strconv.Quote(printJSONCommand(`[{"id":"ga-frpt4k","status":"in_progress","assignee":"builder","metadata":{"gc.routed_to":"builder"}}]`)) + `

[[named_session]]
template = "builder"
mode = "on_demand"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(t.TempDir(), "bd.log")
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
printf '[]'
`, logPath)
	if recorded := installFakeBdOnPath(t, script, map[string]nativeFakeBdReply{"": {Stdout: "[]"}}); recorded != "" {
		logPath = recorded
	}

	t.Setenv("GC_CITY", cityDir)
	// Suffixed pool worker: GC_TEMPLATE is the bare pool binding, GC_ALIAS and
	// GC_SESSION_NAME are this instance's own suffixed runtime identity.
	t.Setenv("GC_TEMPLATE", "builder")
	t.Setenv("GC_ALIAS", "builder-1")
	t.Setenv("GC_SESSION_NAME", "builder-1")
	t.Setenv("GC_SESSION_ID", "session-builder-1")

	var stdout, stderr bytes.Buffer
	code := cmdHookWithOptions(nil, hookCommandOptions{Claim: true, JSON: true}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("cmdHookWithOptions(--claim, suffixed pool worker) = %d, want 1 (no_work drain); stdout=%q stderr=%s", code, stdout.String(), stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action == "work" && result.Reason == "existing_assignment" {
		t.Fatalf("REGRESSION ga-80pen8: suffixed pool worker %q adopted named holder %q's in_progress bead %q (%+v)",
			"builder-1", "builder", result.BeadID, result)
	}
	if result.Action != "drain" || result.Reason != "no_work" {
		t.Fatalf("result = %+v, want action=drain reason=no_work", result)
	}
	// A foreign in_progress bead must never reach the claim mutation. bd may
	// not run at all once the candidate is excluded from both the adoption
	// and fresh-claim paths — that's an even stronger signal than an empty
	// log, so a missing log file is not a failure.
	logData, err := os.ReadFile(logPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("ReadFile(%s): %v", logPath, err)
	}
	if strings.Contains(string(logData), "--claim") {
		t.Fatalf("claim mutation ran for a foreign in_progress bead; bd log:\n%s", logData)
	}
}

// TestCmdHookClaimNamedHolderStillAdoptsOwnInProgressWork is the companion
// guard for ga-80pen8: the named-session holder (or a canonical max=1 pool
// slot) whose own runtime identity IS the bare template must still adopt its
// own in_progress bead. Its alias/assignee already carry the bare qualified
// name via GC_ALIAS independent of resolvedAgentName, so the fix (dropping
// resolvedAgentName from the suffixed-worker IdentityCandidates) must not
// change this case.
func TestCmdHookClaimNamedHolderStillAdoptsOwnInProgressWork(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "builder"
max_active_sessions = 3
work_query = ` + strconv.Quote(printJSONCommand(`[{"id":"ga-frpt4k","status":"in_progress","assignee":"builder","metadata":{"gc.routed_to":"builder"}}]`)) + `

[[named_session]]
template = "builder"
mode = "on_demand"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	installFakeBdOnPath(t, "#!/bin/sh\nprintf '[]'\n", map[string]nativeFakeBdReply{"": {Stdout: "[]"}})

	t.Setenv("GC_CITY", cityDir)
	// Named holder / canonical slot: GC_ALIAS IS the bare template.
	t.Setenv("GC_TEMPLATE", "builder")
	t.Setenv("GC_ALIAS", "builder")
	t.Setenv("GC_SESSION_NAME", "builder-session")
	t.Setenv("GC_SESSION_ID", "session-builder")

	var stdout, stderr bytes.Buffer
	code := cmdHookWithOptions(nil, hookCommandOptions{Claim: true, JSON: true}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHookWithOptions(--claim, named holder) = %d, want 0; stdout=%q stderr=%s", code, stdout.String(), stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "work" || result.Reason != "existing_assignment" || result.BeadID != "ga-frpt4k" {
		t.Fatalf("over-fix regression: named holder no longer adopts its own in_progress bead: %+v", result)
	}
}

// TestPoolWorkerIdentityCandidatesExcludeBareTemplate is a mechanism-level
// guard for ga-80pen8, pinned to the post-fix contract: a suffixed pool
// worker's claim IdentityCandidates must never include the bare pool
// template, because the bare template is also the [[named_session]] holder's
// own identity. Including it let a suffixed worker adopt the holder's
// in_progress bead via hookClaimExistingAssignment without ever reaching the
// store.Claim CAS.
func TestPoolWorkerIdentityCandidatesExcludeBareTemplate(t *testing.T) {
	const (
		poolTemplate  = "gascity/builder"   // bare template == named-session holder's identity
		workerReal    = "gascity/builder-1" // this suffixed pool worker's own identity
		foreignBeadID = "ga-frpt4k"
	)
	// Fixed contract: cmd_hook.go's --claim block passes only this session's
	// own runtime identity (assignee, sessionID, sessionName, alias,
	// agentForQuery) into hookClaimIdentityCandidates — never the bare
	// template resolved via the GC_TEMPLATE fallback.
	identityCandidates := hookClaimIdentityCandidates(workerReal, "", workerReal, workerReal, workerReal)
	runner := func(string, string) (string, error) {
		return `[{"id":"` + foreignBeadID + `","status":"in_progress","assignee":"` + poolTemplate +
			`","metadata":{"gc.routed_to":"` + poolTemplate + `"}}]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(context.Context, string, []string, string, string) (beads.Bead, bool, error) {
			t.Fatal("store.Claim ran: a foreign in_progress bead must never reach the CAS")
			return beads.Bead{}, false, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           workerReal,
		IdentityCandidates: identityCandidates,
		RouteTargets:       hookClaimRouteTargets(poolTemplate, poolTemplate),
		JSON:               true,
	}
	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action == "work" && result.Reason == "existing_assignment" {
		t.Fatalf("REGRESSION ga-80pen8: pool worker %q adopted %q's in_progress bead %q (%+v)",
			workerReal, poolTemplate, result.BeadID, result)
	}
	if result.Action != "drain" || result.Reason != "no_work" || code != 1 {
		t.Fatalf("want no_work drain, got action=%q reason=%q code=%d", result.Action, result.Reason, code)
	}
}

// TestHookClaimSkipsMessageBeadsAheadOfRoutedWork guards against #4419:
// the ready-assignment path matched any OPEN candidate whose Assignee
// equaled one of the session's identity strings, with no type check. A mail
// message bead (issue_type="message") addressed to this session has exactly
// that shape, so it was returned as "ready_assignment" work ahead of real
// routed work waiting in the same work-query batch -- not by race, by
// construction: the message-bead-matching loop runs before
// claimFirstEligibleHookCandidate ever sees the routed work. A build lane
// that consumed the response would attempt to execute a mail wisp instead
// of its actual task.
func TestHookClaimSkipsMessageBeadsAheadOfRoutedWork(t *testing.T) {
	const (
		identity = "builder"
		mailID   = "ra-wisp-qgcfg1"
		workID   = "ga-real-work"
	)
	runner := func(string, string) (string, error) {
		return `[
			{"id":"` + mailID + `","status":"open","issue_type":"message","assignee":"` + identity + `"},
			{"id":"` + workID + `","status":"open","issue_type":"task","assignee":"","metadata":{"gc.routed_to":"` + identity + `"}}
		]`, nil
	}
	claimed := false
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, id, assignee string) (beads.Bead, bool, error) {
			if id != workID {
				t.Fatalf("store.Claim called for %q, want the routed work bead %q (a mail bead must never reach the claim mutation)", id, workID)
			}
			claimed = true
			return beads.Bead{ID: id, Status: "in_progress", Assignee: assignee, Type: "task"}, true, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           identity,
		IdentityCandidates: hookClaimIdentityCandidates(identity, "", identity, identity, identity),
		RouteTargets:       hookClaimRouteTargets(identity, identity),
		JSON:               true,
	}
	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.BeadID == mailID {
		t.Fatalf("REGRESSION #4419: hook returned mail bead %q as work instead of routed work %q (%+v)", mailID, workID, result)
	}
	if result.Action != "work" || result.Reason != "claimed" || result.BeadID != workID {
		t.Fatalf("want claimed routed work %q, got action=%q reason=%q bead=%q code=%d", workID, result.Action, result.Reason, result.BeadID, code)
	}
	if !claimed {
		t.Fatal("store.Claim was never called for the routed work bead")
	}
}

func TestHookInjectAlwaysExitsZero(t *testing.T) {
	// Even on command failure, inject mode exits 0.
	runner := func(string, string) (string, error) { return "", fmt.Errorf("command failed") }
	var stdout, stderr bytes.Buffer
	code := doHook("bd ready", "", true, runner, &stdout, &stderr, hookVisibility{})
	if code != 0 {
		t.Errorf("doHook(inject, error) = %d, want 0", code)
	}
}

func TestHookPassesWorkQuery(t *testing.T) {
	// Verify the runner receives the correct work query string.
	var receivedCmd, receivedDir string
	runner := func(cmd, dir string) (string, error) {
		receivedCmd = cmd
		receivedDir = dir
		return "item-1\n", nil
	}
	var stdout, stderr bytes.Buffer
	doHook("bd ready --assignee=mayor", "/tmp/work", false, runner, &stdout, &stderr, hookVisibility{})
	if receivedCmd != "bd ready --assignee=mayor" {
		t.Errorf("runner command = %q, want %q", receivedCmd, "bd ready --assignee=mayor")
	}
	if receivedDir != "/tmp/work" {
		t.Errorf("runner dir = %q, want %q", receivedDir, "/tmp/work")
	}
}

func TestShellWorkQueryTimesOutPromptly(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}

	oldTimeout := hookWorkQueryTimeout
	hookWorkQueryTimeout = 50 * time.Millisecond
	t.Cleanup(func() {
		hookWorkQueryTimeout = oldTimeout
	})

	start := time.Now()
	_, err := shellWorkQueryWithEnv("sleep 5", t.TempDir(), nil)
	if err == nil {
		t.Fatal("shellWorkQueryWithEnv(sleep) err = nil, want timeout")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v, want timeout diagnostic", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("shellWorkQueryWithEnv timeout elapsed %s, want under 1s", elapsed)
	}
}

func TestWorkQueryHasReadyWorkEmptyJSONArray(t *testing.T) {
	if workQueryHasReadyWork("[]") {
		t.Fatal("workQueryHasReadyWork([]) = true, want false")
	}
}

func TestWorkQueryHasReadyWorkNonEmptyJSONArray(t *testing.T) {
	if !workQueryHasReadyWork(`[{"id":"abc"}]`) {
		t.Fatal("workQueryHasReadyWork(non-empty array) = false, want true")
	}
}

func TestCmdHookUsesAgentCityAndRigRoot(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_TMUX_SESSION", "host-session")
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "myrig-repo")
	workDir := filepath.Join(cityDir, ".gc", "worktrees", "myrig", "polecat-1")
	fakeBin := t.TempDir()

	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := fmt.Sprintf(`[workspace]
name = "test-city"

[[rigs]]
name = "myrig"
path = %q

[[agent]]
name = "polecat"
dir = "myrig"

[agent.pool]
min = 0
max = 5
`, rigDir)
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeBD := filepath.Join(fakeBin, "bd")
	script := "#!/bin/sh\nprintf 'pwd=%s\nstore_root=%s\nstore_scope=%s\nprefix=%s\nrig=%s\nrig_root=%s\nargs=%s\n' \"$PWD\" \"${GC_STORE_ROOT:-}\" \"${GC_STORE_SCOPE:-}\" \"${GC_BEADS_PREFIX:-}\" \"${GC_RIG:-}\" \"${GC_RIG_ROOT:-}\" \"$*\"\n"
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	origPath := os.Getenv("PATH")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+origPath)
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_AGENT", "myrig/polecat")

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdHook(nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook() = %d, want 0; stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "pwd="+rigDir) {
		t.Fatalf("stdout = %q, want command to run from rig root %q", out, rigDir)
	}
	if !strings.Contains(out, "store_root="+rigDir) {
		t.Fatalf("stdout = %q, want GC_STORE_ROOT=%q", out, rigDir)
	}
	if !strings.Contains(out, "store_scope=rig") {
		t.Fatalf("stdout = %q, want GC_STORE_SCOPE=rig", out)
	}
	if !strings.Contains(out, "prefix=my") {
		t.Fatalf("stdout = %q, want GC_BEADS_PREFIX=my", out)
	}
	if !strings.Contains(out, "rig=myrig") {
		t.Fatalf("stdout = %q, want GC_RIG=myrig", out)
	}
	if !strings.Contains(out, "rig_root="+rigDir) {
		t.Fatalf("stdout = %q, want GC_RIG_ROOT=%q", out, rigDir)
	}
	// Tiered query: first tier checks in_progress assigned to session name.
	if !strings.Contains(out, "args=list --status in_progress --assignee=host-session --json --limit=1") {
		t.Fatalf("stdout = %q, want pool work_query args", out)
	}
}

// TestCmdHookOverridesInheritedCityBeadsDir is a regression test for #514:
// when the gc hook process inherits a city-scoped BEADS_DIR from its parent,
// the work query subprocess must still run against the rig-scoped bead store
// for rig-backed agents. Without the fix, the subprocess reads the city
// store and returns [] for rig-routed work.
func TestCmdHookOverridesInheritedCityBeadsDir(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_TMUX_SESSION", "host-session")
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "myrig-repo")
	fakeBin := t.TempDir()

	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := fmt.Sprintf(`[workspace]
name = "test-city"

[[rigs]]
name = "myrig"
path = %q

[[agent]]
name = "worker"
dir = "myrig"
`, rigDir)
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeBD := filepath.Join(fakeBin, "bd")
	script := "#!/bin/sh\nprintf 'beads_dir=%s\\nrig_root=%s\\nrig=%s\\n' \"$BEADS_DIR\" \"$GC_RIG_ROOT\" \"$GC_RIG\"\n"
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	origPath := os.Getenv("PATH")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+origPath)
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_DIR", rigDir)
	// Pollute parent env with a city-scoped BEADS_DIR. Without the fix,
	// this value leaks into the fake-bd subprocess and the hook reads the
	// city store instead of the rig store.
	cityBeads := filepath.Join(cityDir, ".beads")
	t.Setenv("BEADS_DIR", cityBeads)

	var stdout, stderr bytes.Buffer
	code := cmdHook([]string{"worker"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook() = %d, want 0; stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	wantBeads := filepath.Join(rigDir, ".beads")
	if !strings.Contains(out, "beads_dir="+wantBeads) {
		t.Fatalf("stdout = %q, want BEADS_DIR=%s (rig store), not inherited city value", out, wantBeads)
	}
	if strings.Contains(out, "beads_dir="+cityBeads) {
		t.Fatalf("stdout = %q, inherited city BEADS_DIR leaked into subprocess", out)
	}
	if !strings.Contains(out, "rig_root="+rigDir) {
		t.Fatalf("stdout = %q, want GC_RIG_ROOT=%s", out, rigDir)
	}
	if !strings.Contains(out, "rig=myrig") {
		t.Fatalf("stdout = %q, want GC_RIG=myrig", out)
	}
}

// TestCmdHookRigScopedAgentFindsCityStoreWork guards the rig→city read
// federation: a root-only (city-store) bead assigned to a rig-scoped agent
// must surface through gc hook. The rig store is the agent's primary entry,
// and a rig-backed agent's own work-query env is ALSO rig-scoped
// (controllerWorkQueryEnv switches to rig coordinates when the agent has a
// configured rig), so without a federated city entry the hook reports empty
// while assigned city work sits invisible — e.g. singleton patrol wisps
// created in the city store for a rig-scoped witness. Mirror of the #2877
// city→rig federation in the opposite direction.
func TestCmdHookRigScopedAgentFindsCityStoreWork(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_TMUX_SESSION", "host-session")
	cityDir := t.TempDir()
	fakeBin := t.TempDir()
	rigDir := filepath.Join(cityDir, "myrig")

	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := fmt.Sprintf(`[workspace]
name = "test-city"

[[rigs]]
name = "myrig"
path = %q

[[agent]]
name = "worker"
dir = "myrig"
`, rigDir)
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	// The fake bd answers with one ready row ONLY when queried against the
	// CITY store; every rig-scoped query sees []. This simulates a root-only
	// bead assigned to the rig-scoped agent.
	cityBeads := filepath.Join(cityDir, ".beads")
	fakeBD := filepath.Join(fakeBin, "bd")
	script := fmt.Sprintf(`#!/bin/sh
case "$BEADS_DIR" in
  %s*) printf '[{"id":"td-city1","status":"open","assignee":"myrig/worker","title":"root-only city work"}]' ;;
  *) printf '[]' ;;
esac
`, cityBeads)
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	origPath := os.Getenv("PATH")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+origPath)
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_DIR", rigDir)

	var stdout, stderr bytes.Buffer
	code := cmdHook([]string{"worker"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook() = %d, want 0 (city-store work must surface); stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "td-city1") {
		t.Fatalf("stdout = %q, want the city-store bead td-city1", stdout.String())
	}
}

// TestCmdHookResolvesRelativeRigPath guards the relative-rig-path handling:
// when `[[rigs]].path` is relative (e.g. "myrig-repo"), cmdHook must
// normalize it to an absolute path before building the rig env, or
// BEADS_DIR/GC_RIG_ROOT land as relative garbage and bdRuntimeEnvForRig's
// rig-matching loop misses the rig entirely (skipping GC_RIG and any
// per-rig Dolt overrides).
func TestCmdHookResolvesRelativeRigPath(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_TMUX_SESSION", "host-session")
	cityDir := t.TempDir()
	fakeBin := t.TempDir()

	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	rigAbs := filepath.Join(cityDir, "myrig-repo")
	if err := os.MkdirAll(rigAbs, 0o755); err != nil {
		t.Fatal(err)
	}
	// Relative rig path — the fix normalizes this to cityDir/myrig-repo.
	cityToml := `[workspace]
name = "test-city"

[[rigs]]
name = "myrig"
path = "myrig-repo"

[[agent]]
name = "worker"
dir = "myrig"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeBD := filepath.Join(fakeBin, "bd")
	script := "#!/bin/sh\nprintf 'beads_dir=%s\\nrig_root=%s\\nrig=%s\\n' \"$BEADS_DIR\" \"$GC_RIG_ROOT\" \"$GC_RIG\"\n"
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	origPath := os.Getenv("PATH")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+origPath)
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_DIR", rigAbs)

	var stdout, stderr bytes.Buffer
	code := cmdHook([]string{"worker"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook() = %d, want 0; stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	wantBeads := filepath.Join(rigAbs, ".beads")
	if !strings.Contains(out, "beads_dir="+wantBeads) {
		t.Fatalf("stdout = %q, want absolute BEADS_DIR=%s (relative rig path should be resolved)", out, wantBeads)
	}
	if !strings.Contains(out, "rig_root="+rigAbs) {
		t.Fatalf("stdout = %q, want absolute GC_RIG_ROOT=%s", out, rigAbs)
	}
	// GC_RIG is only set when bdRuntimeEnvForRig's loop finds a matching
	// rig config. With unresolved relative paths, samePath() fails and
	// GC_RIG stays empty — this assertion catches that regression.
	if !strings.Contains(out, "rig=myrig") {
		t.Fatalf("stdout = %q, want GC_RIG=myrig (rig-matching loop must find the rig)", out)
	}
}

func TestCmdHookExpandsTemplateCommandsWithCityFallback(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_TMUX_SESSION", "host-session")
	cityDir := filepath.Join(t.TempDir(), "demo-city")
	rigDir := filepath.Join(cityDir, "frontend")

	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := fmt.Sprintf(`[[rigs]]
name = "frontend"
path = %q

[[agent]]
name = "worker"
dir = "frontend"
work_query = "bd {{.CityName}} {{.Rig}} {{.AgentBase}}"
`, rigDir)
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	installFakeBdOnPath(t, "#!/bin/sh\nprintf 'args=%s\\n' \"$*\"\n", map[string]nativeFakeBdReply{
		"demo-city frontend worker": {Stdout: "args=demo-city frontend worker\n"},
	})
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_DIR", rigDir)

	var stdout, stderr bytes.Buffer
	code := cmdHook([]string{"worker"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook() = %d, want 0; stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "args=demo-city frontend worker") {
		t.Fatalf("stdout = %q, want expanded city/rig/agent-base template", stdout.String())
	}
}

// TestCmdHookNonRigDirAgentUsesCityStore guards the rig-detection heuristic
// in hookQueryEnv: agents whose `dir` is a plain path (not a configured
// rig) must fall back to the city-scoped bead store, not mistakenly be
// treated as rig-backed and pointed at `<dir>/.beads`.
func TestCmdHookNonRigDirAgentUsesCityStore(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_TMUX_SESSION", "host-session")
	cityDir := t.TempDir()
	fakeBin := t.TempDir()

	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityDir, "workdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	// No [[rigs]] section — "workdir" is a plain agent dir, not a rig.
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
dir = "workdir"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeBD := filepath.Join(fakeBin, "bd")
	script := "#!/bin/sh\nprintf 'beads_dir=%s\\nrig_root=%s\\n' \"$BEADS_DIR\" \"$GC_RIG_ROOT\"\n"
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	origPath := os.Getenv("PATH")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+origPath)
	t.Setenv("GC_CITY", cityDir)

	var stdout, stderr bytes.Buffer
	code := cmdHook([]string{"worker"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook() = %d, want 0; stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	wantBeads := filepath.Join(cityDir, ".beads")
	if !strings.Contains(out, "beads_dir="+wantBeads) {
		t.Fatalf("stdout = %q, want BEADS_DIR=%s (city store), non-rig agent must not be pointed at <dir>/.beads", out, wantBeads)
	}
	// Non-rig agents must not receive GC_RIG_ROOT. doHook strips trailing
	// whitespace, so the empty value lands at the very end of the output.
	if !strings.HasSuffix(out, "rig_root=") {
		t.Fatalf("stdout = %q, want empty GC_RIG_ROOT for non-rig agent", out)
	}
}

func TestCmdHookPoolInstanceUsesTemplatePoolLabel(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_TMUX_SESSION", "host-session")
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "myrig-repo")
	workDir := filepath.Join(cityDir, ".gc", "worktrees", "myrig", "polecat-1")
	fakeBin := t.TempDir()

	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := fmt.Sprintf(`[workspace]
name = "test-city"

[[rigs]]
name = "myrig"
path = %q

[[agent]]
name = "polecat"
dir = "myrig"

[agent.pool]
min = 0
max = 5
`, rigDir)
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeBD := filepath.Join(fakeBin, "bd")
	script := "#!/bin/sh\nprintf 'pwd=%s\\nargs=%s\\n' \"$PWD\" \"$*\"\n"
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	origPath := os.Getenv("PATH")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+origPath)
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_AGENT", "myrig/polecat-1")
	t.Setenv("GC_SESSION_NAME", "myrig--polecat-1")

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdHook(nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook() = %d, want 0; stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "pwd="+rigDir) {
		t.Fatalf("stdout = %q, want command to run from rig root %q", out, rigDir)
	}
	// Tiered query: first tier checks in_progress assigned to session name.
	if !strings.Contains(out, "args=list --status in_progress --assignee=host-session --json --limit=1") {
		t.Fatalf("stdout = %q, want pool template work_query args", out)
	}
}

func TestWorkQueryEnvForDirOverridesInheritedPWD(t *testing.T) {
	env := []string{
		"PATH=/tmp/bin",
		"PWD=/tmp/stale",
		"GC_CITY=/tmp/city",
	}

	got := workQueryEnvForDir(env, "/tmp/rig")

	if strings.Contains(strings.Join(got, "\n"), "PWD=/tmp/stale") {
		t.Fatalf("workQueryEnvForDir preserved stale PWD: %v", got)
	}
	if !strings.Contains(strings.Join(got, "\n"), "PWD=/tmp/rig") {
		t.Fatalf("workQueryEnvForDir missing updated PWD: %v", got)
	}
	if !strings.Contains(strings.Join(got, "\n"), "PATH=/tmp/bin") {
		t.Fatalf("workQueryEnvForDir dropped unrelated env: %v", got)
	}
}

func TestCmdHookExportsResolvedIdentityForFixedAgentQuery(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_TMUX_SESSION", "host-session")
	cityDir := t.TempDir()
	fakeBin := t.TempDir()

	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeBD := filepath.Join(fakeBin, "bd")
	script := "#!/bin/sh\nprintf 'agent=%s\\nsession=%s\\nargs=%s\\n' \"$GC_AGENT\" \"$GC_SESSION_NAME\" \"$*\"\n"
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	origPath := os.Getenv("PATH")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+origPath)
	t.Setenv("GC_CITY", cityDir)

	var stdout, stderr bytes.Buffer
	code := cmdHook([]string{"worker"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook() = %d, want 0; stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "agent=worker") {
		t.Fatalf("stdout = %q, want GC_AGENT=worker", out)
	}
	if !strings.Contains(out, "session=host-session") {
		t.Fatalf("stdout = %q, want GC_SESSION_NAME=host-session", out)
	}
	// Tiered query: first tier checks in_progress assigned to session name.
	if !strings.Contains(out, `args=list --status in_progress --assignee=host-session --json --limit=1`) {
		t.Fatalf("stdout = %q, want metadata-routed work query", out)
	}
}

func TestCmdHookExportsResolvedIdentityFromRigContext(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_TMUX_SESSION", "host-session")
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "myrig-repo")
	fakeBin := t.TempDir()

	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := fmt.Sprintf(`[workspace]
name = "test-city"

[[rigs]]
name = "myrig"
path = %q

[[agent]]
name = "worker"
dir = "myrig"
`, rigDir)
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeBD := filepath.Join(fakeBin, "bd")
	script := "#!/bin/sh\nprintf 'agent=%s\\nsession=%s\\nargs=%s\\n' \"$GC_AGENT\" \"$GC_SESSION_NAME\" \"$*\"\n"
	if err := os.WriteFile(fakeBD, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	origPath := os.Getenv("PATH")
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+origPath)
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_DIR", rigDir)

	wantAgent := "myrig/worker"
	wantSession := cliSessionName(cityDir, "test-city", wantAgent, "")

	var stdout, stderr bytes.Buffer
	code := cmdHook([]string{"worker"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdHook() = %d, want 0; stderr=%s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "agent="+wantAgent) {
		t.Fatalf("stdout = %q, want GC_AGENT=%s", out, wantAgent)
	}
	if !strings.Contains(out, "session="+wantSession) {
		t.Fatalf("stdout = %q, want GC_SESSION_NAME=%s", out, wantSession)
	}
	// Tiered query: first tier checks in_progress assigned to session name.
	if !strings.Contains(out, `args=list --status in_progress --assignee=host-session --json --limit=1`) {
		t.Fatalf("stdout = %q, want metadata-routed work query", out)
	}
}

func TestDoHookNormalizesSingleObjectOutputToArray(t *testing.T) {
	var stdout, stderr bytes.Buffer
	runner := func(_, _ string) (string, error) {
		return `{"id":"bd-1","title":"Work"}`, nil
	}

	code := doHook("bd ready", ".", false, runner, &stdout, &stderr, hookVisibility{})
	if code != 0 {
		t.Fatalf("doHook() = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != `[{"id":"bd-1","title":"Work"}]` {
		t.Fatalf("stdout = %q, want normalized JSON array", got)
	}
}

func TestDoHookClaimSkipsUnclaimableCandidateError(t *testing.T) {
	// A candidate whose claim errors (e.g. a routed id that no longer resolves
	// in the store this context can reach) must not wedge the whole hook: log
	// the error, skip it, and claim the next eligible candidate.
	var attempts []string
	runner := func(string, string) (string, error) {
		return `[
			{"id":"hw-unresolvable","status":"open","metadata":{"gc.routed_to":"worker"}},
			{"id":"hw-live","status":"open","metadata":{"gc.routed_to":"worker"}}
		]`, nil
	}
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			attempts = append(attempts, beadID)
			if beadID == "hw-unresolvable" {
				return beads.Bead{}, false, errors.New(`Error resolving hw-unresolvable: no issue found matching "hw-unresolvable"`)
			}
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}, true, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(skip error) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := strings.Join(attempts, ","); got != "hw-unresolvable,hw-live" {
		t.Fatalf("claim attempts = %q, want hw-unresolvable,hw-live", got)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.BeadID != "hw-live" || result.Reason != "claimed" {
		t.Fatalf("unexpected claim result: %+v", result)
	}
	if !strings.Contains(stderr.String(), "hw-unresolvable") {
		t.Fatalf("expected stderr to record the skipped claim error; got %q", stderr.String())
	}
}

// TestDoHookClaimSkipsReadyAssignmentThatResolvesToAWisp pins the wisp skip in
// the ready tier (claimFirstReadyHookAssignment), which fences every claim error
// it does not recognize as benign with a terminal failure (ownership would
// otherwise be left unresolved on a bead this session already owns).
// beads.ErrWispNotClaimable is a routed id resolving, through the claim-time
// class route, to a wisp row — refused before any write, so nothing is left
// outstanding — and must be skipped like hookClaimBeadIsElsewhere and
// hookClaimBindingRefusedTheClaim are, not treated as an unresolved operational
// failure.
func TestDoHookClaimSkipsReadyAssignmentThatResolvesToAWisp(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[{"id":"hw-wisp","status":"open","assignee":"worker-alias","metadata":{"gc.routed_to":"worker"}}]`, nil
	}
	claimCalls := 0
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimCalls++
			if beadID != "hw-wisp" || assignee != "worker-alias" {
				t.Fatalf("claim = (%q, %q), want (hw-wisp, worker-alias)", beadID, assignee)
			}
			return beads.Bead{}, false, fmt.Errorf("claiming bead %q: %w", beadID, beads.ErrWispNotClaimable)
		},
		DrainAck: func(io.Writer) error { return nil },
	}
	opts := hookClaimOptions{
		Assignee:           "worker-canonical",
		IdentityCandidates: []string{"worker-canonical", "worker-alias"},
		RouteTargets:       []string{"worker"},
		DrainAck:           true,
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(ready assignment resolves to a wisp) = %d, want 0 (skip, not terminal); stderr=%s", code, stderr.String())
	}
	if claimCalls != 1 {
		t.Fatalf("claim calls = %d, want 1", claimCalls)
	}
	if !strings.Contains(stderr.String(), "skipping ready assignment hw-wisp") {
		t.Fatalf("expected stderr to record the skipped wisp claim; got %q", stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "drain" || result.Reason != "claims_errored" {
		t.Fatalf("claim result = %+v, want drain/claims_errored (a wisp that no front door can ever claim must not fail the whole hook)", result)
	}
}

// TestDoHookClaimSkipsReadyAssignmentWhoseBindingCannotClaim pins that the
// ready tier skips a routed claim refused with beads.ErrClaimUnsupported — the
// pre-write capability veto a forwarding wrapper returns for a claim-less
// engine behind it — instead of failing the whole hook invocation.
func TestDoHookClaimSkipsReadyAssignmentWhoseBindingCannotClaim(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[{"id":"hw-nocas","status":"open","assignee":"worker-alias","metadata":{"gc.routed_to":"worker"}}]`, nil
	}
	claimCalls := 0
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, _ string) (beads.Bead, bool, error) {
			claimCalls++
			return beads.Bead{}, false, fmt.Errorf("claiming bead %q: %w", beadID, beads.ErrClaimUnsupported)
		},
		DrainAck: func(io.Writer) error { return nil },
	}
	opts := hookClaimOptions{
		Assignee:           "worker-canonical",
		IdentityCandidates: []string{"worker-canonical", "worker-alias"},
		RouteTargets:       []string{"worker"},
		DrainAck:           true,
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(ready assignment on a claim-less binding) = %d, want 0 (skip, not terminal); stderr=%s", code, stderr.String())
	}
	if claimCalls != 1 {
		t.Fatalf("claim calls = %d, want 1", claimCalls)
	}
	if !strings.Contains(stderr.String(), "skipping ready assignment hw-nocas") {
		t.Fatalf("expected stderr to record the skipped claim; got %q", stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "drain" || result.Reason != "claims_errored" {
		t.Fatalf("claim result = %+v, want drain/claims_errored", result)
	}
}

func TestDoHookClaimDrainsClaimsErroredWhenEveryCandidateErrors(t *testing.T) {
	// When a store reports ready work but EVERY eligible candidate's claim
	// mutation errors — the can-read-but-can't-write window of store contention
	// or a controller-socket flap between the work query and the claim — the hook
	// must still drain (the work is reclaimed next tick via NDI) but must surface
	// a distinct claims_errored reason. Laundering an operational write failure
	// into a healthy no_work idle would hide sustained contention from any monitor
	// keying on the drain reason.
	var attempts []string
	runner := func(string, string) (string, error) {
		return `[
			{"id":"hw-a","status":"open","metadata":{"gc.routed_to":"worker"}},
			{"id":"hw-b","status":"open","metadata":{"gc.routed_to":"worker"}}
		]`, nil
	}
	drained := false
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, _ string) (beads.Bead, bool, error) {
			attempts = append(attempts, beadID)
			return beads.Bead{}, false, fmt.Errorf("claiming %s: store write timeout", beadID)
		},
		DrainAck: func(io.Writer) error {
			drained = true
			return nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		DrainAck:           true,
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim(all candidates error) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if !drained {
		t.Fatal("drain ack was not called")
	}
	if got := strings.Join(attempts, ","); got != "hw-a,hw-b" {
		t.Fatalf("claim attempts = %q, want hw-a,hw-b (every eligible candidate attempted before drain)", got)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "drain" || result.Reason != "claims_errored" {
		t.Fatalf("claim result = %+v, want drain/claims_errored (operational write failure kept visible)", result)
	}
}

func TestClaimHookWorkDrainsClaimsErroredWhenEveryCandidateErrors(t *testing.T) {
	// The federated drain must carry the claims_errored signal too: a store
	// reports ready work, but every claim against its captured rows errors, so the
	// store is exhausted and the shared drain fires. The reason must distinguish
	// the write-path failure from an ordinary idle no_work.
	stores := []hookStore{
		{dir: "city", env: []string{"GC_STORE=city"}},
	}
	run := func(_, dir string, _ []string) (string, error) {
		if dir != "city" {
			t.Fatalf("unexpected store dir %q", dir)
		}
		return `[{"id":"hw-city","status":"open","metadata":{"gc.routed_to":"worker"}}]`, nil
	}
	ops := hookClaimOps{
		Claim: func(_ context.Context, _ string, _ []string, beadID, _ string) (beads.Bead, bool, error) {
			return beads.Bead{}, false, fmt.Errorf("claiming %s: store write timeout", beadID)
		},
		EmitClaimRejected: func(string, string, string) {},
		ResolveWorkBranch: func(hookClaimWorkTree) string { return "" },
		DrainAck:          func(io.Writer) error { return nil },
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		DrainAck:           true,
		JSON:               true,
	}

	emitted := false
	var stdout, stderr bytes.Buffer
	code := claimHookWorkWithRunner("bd ready --json", "city", stores[0].env, stores, opts, ops, run, func(string, error) { emitted = true }, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("claimHookWorkWithRunner(all candidates error) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if emitted {
		t.Fatal("a skipped claim error is not a work-query failure and must not emit one")
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "drain" || result.Reason != "claims_errored" {
		t.Fatalf("claim result = %+v, want drain/claims_errored", result)
	}
}

// TestFilterUnreadyHookCandidatesExcludesClosedBeads guards against upstream
// Dolt status-index drift where bd list --status=open returns closed beads
// (gcy-1on). filterUnreadyHookCandidates must strip them before they reach the
// agent hook output.
func TestFilterUnreadyHookCandidatesExcludesClosedBeads(t *testing.T) {
	now := time.Now()
	input := `[{"id":"gc-closed","status":"closed","title":"Already done"},{"id":"gc-open","status":"open","title":"Real work"}]`
	got := filterUnreadyHookCandidates(input, now)

	var items []map[string]any
	if err := json.Unmarshal([]byte(got), &items); err != nil {
		t.Fatalf("unmarshal result: %v; raw=%q", err, got)
	}
	if len(items) != 1 {
		t.Fatalf("filterUnreadyHookCandidates returned %d items, want 1; got %q", len(items), got)
	}
	if id, _ := items[0]["id"].(string); id != "gc-open" {
		t.Fatalf("remaining bead id = %q, want gc-open", id)
	}
}

// TestFilterUnreadyHookCandidatesExcludesClosedBeadsFromReworkDrift verifies
// that a closed bead with started_at set (the rework probe shape) is stripped
// even when it carries gc.routed_to, simulating the phantom-witness-escalation
// scenario from gcy-1on.
func TestFilterUnreadyHookCandidatesExcludesClosedBeadsFromReworkDrift(t *testing.T) {
	now := time.Now()
	input := `[{"id":"gcy-oqf","status":"closed","started_at":"2026-06-01T00:00:00Z","metadata":{"gc.routed_to":"gascity-source/gastown.refinery"}}]`
	got := filterUnreadyHookCandidates(input, now)

	var items []map[string]any
	if err := json.Unmarshal([]byte(got), &items); err != nil {
		t.Fatalf("unmarshal result: %v; raw=%q", err, got)
	}
	if len(items) != 0 {
		t.Fatalf("filterUnreadyHookCandidates returned %d items for closed bead, want 0; got %q", len(items), got)
	}
}
