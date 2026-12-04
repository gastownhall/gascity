package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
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
