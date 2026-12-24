package worker

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/sessionlog"
	"github.com/gastownhall/gascity/internal/usage"
)

// I3/I8: attribution is descriptive. The constructor keeps the session key
// whatever run, or no run, an invocation is attributed to.
func TestModelUsageFactKeepsSessionKeyAcrossRunMetadata(t *testing.T) {
	u := sessionlog.TailUsage{EntryUUID: "entry-1", MessageID: "msg-1", InputTokens: 7}
	build := func(attr runAttribution) usage.Fact {
		return modelUsageFact(u, "session-1", "worker-1", "claude", 0.01, true, time.Unix(1, 0), attr)
	}
	f := build(runAttribution{RunRootID: "run-A", StepID: "design", FormulaName: "mol-a"})
	if f.RunID != "session-1" || f.SessionID != "session-1" {
		t.Fatalf("model fact changed the legacy session join: run_id=%q session_id=%q", f.RunID, f.SessionID)
	}
	if want := usage.ModelIdempotencyKey("session-1", "msg-1"); f.IdempotencyKey != want {
		t.Fatalf("attribution changed model key: %q, want %q", f.IdempotencyKey, want)
	}
	secondRun := build(runAttribution{RunRootID: "run-B", StepID: "review", FormulaName: "mol-b"})
	if secondRun.IdempotencyKey != f.IdempotencyKey {
		t.Fatalf("changing attribution from A to B changed invocation key: %q != %q", secondRun.IdempotencyKey, f.IdempotencyKey)
	}
	noRun := build(runAttribution{})
	if noRun.IdempotencyKey != f.IdempotencyKey {
		t.Fatalf("missing attribution changed invocation key: %q != %q", noRun.IdempotencyKey, f.IdempotencyKey)
	}
	data, err := json.Marshal(noRun)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["identity_version"] != float64(1) {
		t.Fatalf("new model fact needs revision marker: %s", data)
	}
	if _, ok := wire["run_root_id"]; ok {
		t.Fatalf("an unattributed fact must not name a run: %s", data)
	}
	if _, ok := wire["step_id"]; ok {
		t.Fatalf("an unattributed fact must not name a step: %s", data)
	}
}
