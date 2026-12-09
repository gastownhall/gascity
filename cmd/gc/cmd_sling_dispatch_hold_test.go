package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/sling"
)

// TestSlingDispatchHoldBatchCLIOutput: gc sling reports a child a formula
// batch skipped for a dispatch hold by its hold, not as already routed, and
// counts held skips in the summary.
func TestSlingDispatchHoldBatchCLIOutput(t *testing.T) {
	result := sling.SlingResult{
		BeadID:        "gc-1",
		Target:        "worker",
		ContainerType: "convoy",
		Method:        "batch-on",
		Total:         2,
		Routed:        1,
		Skipped:       1,
		HeldCt:        1,
		BeadWarnings:  []string{"gc-2 carries dispatch hold hold:mayor; a formula launch over it is refused without --force"},
		Children: []sling.SlingChildResult{
			{BeadID: "gc-2", Skipped: true, Hold: beadmeta.HoldMayorLabel},
			{BeadID: "gc-3", Routed: true, WispRootID: "gc-9", FormulaName: "work"},
		},
	}
	var stdout, stderr bytes.Buffer
	printBatchSlingResult(result, &stdout, &stderr)
	out := stdout.String()
	if strings.Contains(out, "gc-2 — already routed") {
		t.Fatalf("held child reported as already routed:\n%s", out)
	}
	if !strings.Contains(out, "Skipped gc-2 — dispatch hold hold:mayor") {
		t.Errorf("stdout does not report gc-2's hold:\n%s", out)
	}
	if !strings.Contains(out, "(1 held)") {
		t.Errorf("summary does not count the held skip:\n%s", out)
	}
	if !strings.Contains(stderr.String(), "gc-2 carries dispatch hold hold:mayor") {
		t.Errorf("stderr does not carry the hold warning:\n%s", stderr.String())
	}
}

// TestSlingDispatchHoldDryRunBatchCLIOutput: gc sling --dry-run of a formula
// batch previews what the live batch does with held inputs. A held child is
// skipped for its hold, with no cook or route command for it, while its
// sibling is cooked and routed. A held container refuses the batch as a unit,
// so no child is cooked or routed. --force previews the launch over both.
func TestSlingDispatchHoldDryRunBatchCLIOutput(t *testing.T) {
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	newQuerier := func(containerLabels ...string) *fakeChildQuerier {
		q := newFakeChildQuerier()
		q.beadsByID["CVY-1"] = beads.Bead{ID: "CVY-1", Type: "convoy", Status: "open", Labels: containerLabels}
		q.childrenOf["CVY-1"] = []beads.Bead{
			{ID: "BL-1", Status: "open", Labels: []string{beadmeta.HoldMayorLabel}},
			{ID: "BL-2", Status: "open"},
		}
		return q
	}
	preview := func(t *testing.T, q *fakeChildQuerier, force bool) string {
		t.Helper()
		runner := newFakeRunner()
		deps, stdout, stderr := testDeps(cfg, runtime.NewFake(), runner.run)
		opts := testOpts(a, "CVY-1")
		opts.OnFormula = "code-review"
		opts.DryRun = true
		opts.Force = force
		if code := doSlingBatch(opts, deps, q, stdout, stderr); code != 0 {
			t.Fatalf("dry run returned %d; stderr: %s", code, stderr.String())
		}
		if len(runner.calls) != 0 {
			t.Fatalf("dry run executed commands: %v", runner.calls)
		}
		return stdout.String()
	}
	requireLines := func(t *testing.T, out string, want, notWant []string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("preview lacks %q:\n%s", w, out)
			}
		}
		for _, w := range notWant {
			if strings.Contains(out, w) {
				t.Errorf("preview has %q:\n%s", w, out)
			}
		}
	}
	t.Run("held child", func(t *testing.T) {
		out := preview(t, newQuerier(), false)
		requireLines(t, out,
			[]string{"BL-1 (open) → dispatch hold hold:mayor (skip)", "--attach BL-2", "bd update 'BL-2'"},
			[]string{"--attach BL-1", "bd update 'BL-1'"})
	})
	t.Run("held container", func(t *testing.T) {
		out := preview(t, newQuerier(beadmeta.HoldExternalLabel), false)
		requireLines(t, out,
			[]string{"Dispatch hold: hold:external — the formula batch is refused as a unit", "BL-2 (open) → not slung (convoy held)"},
			[]string{"--attach BL-", "bd update 'BL-"})
	})
	t.Run("forced", func(t *testing.T) {
		out := preview(t, newQuerier(beadmeta.HoldExternalLabel), true)
		requireLines(t, out,
			[]string{"--attach BL-1", "--attach BL-2"},
			[]string{"Dispatch hold:", "(skip)"})
	})
}

// TestSlingDispatchHoldJSONOutput: gc sling --json counts a formula batch's
// held skips in batch.held, locally and through a remote city, and the remote
// path keeps each held child's hold, so a script tells a parked child from an
// already-routed one without reading warnings.
func TestSlingDispatchHoldJSONOutput(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		payload := slingJSONFromResult(sling.SlingResult{
			BeadID: "gc-1", Target: "worker", ContainerType: "convoy",
			Total: 3, Routed: 1, Skipped: 2, IdempotentCt: 1, HeldCt: 1,
			Children: []sling.SlingChildResult{{BeadID: "gc-2", Skipped: true, Hold: beadmeta.HoldMayorLabel}},
		})
		if payload.Batch == nil || payload.Batch.Held != 1 || payload.Batch.Idempotent != 1 || payload.Batch.Skipped != 2 {
			t.Fatalf("batch = %+v, want held 1, idempotent 1, skipped 2", payload.Batch)
		}
	})
	remote := api.SlingResult{
		Status: api.SlingStatusSlung, Target: "worker", Bead: "gc-1",
		Batch: &api.SlingBatchSummary{ContainerType: "convoy", Total: 2, Routed: 1, Skipped: 1, Held: 1},
		Children: []api.SlingChildOutcome{
			{BeadID: "gc-2", Outcome: sling.ChildOutcomeSkipped, Hold: beadmeta.HoldMayorLabel},
			{BeadID: "gc-3", Outcome: sling.ChildOutcomeRouted},
		},
	}
	t.Run("remote json", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := renderRemoteSlingResult(remote, true, true, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d; stderr: %s", code, stderr.String())
		}
		var got struct {
			Batch    map[string]any   `json:"batch"`
			Children []map[string]any `json:"children"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
			t.Fatalf("decoding %q: %v", stdout.String(), err)
		}
		if got.Batch["held"] != float64(1) {
			t.Errorf("batch = %v, want held 1", got.Batch)
		}
		if len(got.Children) == 0 || got.Children[0]["hold"] != beadmeta.HoldMayorLabel {
			t.Errorf("children = %v, want gc-2 with hold %s", got.Children, beadmeta.HoldMayorLabel)
		}
	})
	t.Run("remote human", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := renderRemoteSlingResult(remote, true, false, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d; stderr: %s", code, stderr.String())
		}
		for _, want := range []string{"Skipped gc-2 — dispatch hold hold:mayor", "(1 held)"} {
			if !strings.Contains(stdout.String(), want) {
				t.Errorf("stdout lacks %q:\n%s", want, stdout.String())
			}
		}
	})
}
