package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestGitHubRunsEvaluateDryRunReportsEachMonitorOnStdout pins the other half
// of --dry-run's promise, "evaluate and report without mutating any episode
// bead": the per-monitor streak line a real run prints appears on stdout, and
// the run still writes nothing.
func TestGitHubRunsEvaluateDryRunReportsEachMonitorOnStdout(t *testing.T) {
	h := newGitHubRunsContractHarness(t)
	h.client.evaluations["nightly-red-streak"] = testRedStreakEvaluation(
		"nightly-red-streak", 1401, "failure", 3, 0,
	)
	var stdout, stderr bytes.Buffer
	args := []string{"--city", h.cityPath, "github", "runs", "evaluate", "--monitor", "nightly-red-streak", "--dry-run"}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("run %v code = %d, want 0\nstdout=%q\nstderr=%q", args, code, stdout.String(), stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"nightly-red-streak", "3 consecutive failure(s)", "0 consecutive success(es)", "1401"} {
		if !strings.Contains(out, want) {
			t.Fatalf("--dry-run stdout = %q, want it to contain %q", out, want)
		}
	}
	if calls := h.store.Calls(); len(calls) != 0 {
		t.Fatalf("--dry-run mutations = %#v, want none", calls)
	}
}
