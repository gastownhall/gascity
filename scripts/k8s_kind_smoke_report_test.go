package scripts_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These bindings are private fixture seams for the port. derive(text) keeps
// the investigator's existing parser contract; build_report consumes the
// actual run evidence and emits the agreed public report schema. Renaming a
// private helper can move these bindings without changing the assertions.
func TestKindSmokeInventoryParsesQualifiedMarkersAndRejectsAmbiguity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		ids    []string
		counts map[string]int
	}{
		{"comma-qualified", "# WORKAROUND(pullalways, pod.go:441)\n# WORKAROUND(env-leak, provider.go:200)\n", []string{"pullalways", "env-leak"}, map[string]int{"parsed_unique_ids": 2, "duplicates": 0, "malformed": 0}},
		{"header placeholder", "# WORKAROUND(<id>) describes the syntax\n# WORKAROUND(alpha)\n", []string{"alpha"}, map[string]int{"parsed_unique_ids": 1, "placeholders": 1}},
		{"duplicate", "# WORKAROUND(alpha)\n# WORKAROUND(alpha, second.go:2)\n", []string{"alpha"}, map[string]int{"parsed_unique_ids": 1, "duplicates": 1}},
		{"malformed", "# WORKAROUND(bad id)\n# WORKAROUND()\n", nil, map[string]int{"parsed_unique_ids": 0, "malformed": 2}},
		{"unterminated marker", "# WORKAROUND(truncated\n", nil, map[string]int{"parsed_unique_ids": 0, "malformed": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := callKindReportFixture(t, "derive", map[string]any{"source": tc.source})
			if got.Error != "" {
				t.Fatal(got.Error)
			}
			ids := kindReportIDs(t, got.Value["ids"])
			wantIDs := slices.Clone(tc.ids)
			slices.Sort(wantIDs)
			if strings.Join(ids, ",") != strings.Join(wantIDs, ",") {
				t.Errorf("derived ids = %v, want %v", ids, tc.ids)
			}
			counts := kindReportMap(t, got.Value["counts"])
			for key, want := range tc.counts {
				if counts[key] != float64(want) {
					t.Errorf("derived %s = %v, want %d", key, counts[key], want)
				}
			}
		})
	}
}

func TestKindSmokePortedInventoryBindsMarkersToDefectOwners(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "contrib/k8s/kind")
	source, err := os.ReadFile(filepath.Join(dir, "harness.sh"))
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "workaround-inventory.json"))
	if err != nil {
		t.Fatal(err)
	}
	var inventory struct {
		Schema  string `json:"schema"`
		Entries []struct {
			ID      string         `json:"id"`
			Owners  []string       `json:"owner_beads"`
			Modes   map[string]any `json:"modes"`
			Removal string         `json:"removal_condition"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(body, &inventory); err != nil {
		t.Fatal(err)
	}
	derived := callKindReportFixture(t, "derive", map[string]any{"source": string(source)})
	if derived.Error != "" {
		t.Fatal(derived.Error)
	}
	markers := kindReportIDs(t, derived.Value["ids"])
	counts := kindReportMap(t, derived.Value["counts"])
	if counts["duplicates"] != float64(0) || counts["malformed"] != float64(0) {
		t.Error("ported harness has ambiguous workaround markers")
	}
	seen := map[string]bool{}
	for _, entry := range inventory.Entries {
		if seen[entry.ID] || entry.ID == "" || len(entry.Owners) == 0 || entry.Removal == "" || len(entry.Modes) == 0 {
			t.Errorf("inventory entry %q lacks a unique id, owning defect, modes or removal condition", entry.ID)
		}
		seen[entry.ID] = true
		if !slices.Contains(markers, entry.ID) {
			t.Errorf("inventory id %q has no marker in the actual port", entry.ID)
		}
	}
	for _, id := range markers {
		if !seen[id] {
			t.Errorf("actual marker %q has no defect/removal inventory entry", id)
		}
	}
	for _, id := range []string{"session-k8s-env", "host-provider-readiness", "claude-secret-refresh-token"} {
		if !seen[id] {
			t.Errorf("port omitted investigator-identified accommodation %q", id)
		}
	}
	if inventory.Schema != "gascity.k8s-kind-smoke.workaround-inventory/v1" {
		t.Error("ported inventory lost the agreed schema")
	}
}

func TestKindSmokeReportKeepsRunIdentityAndRejectsFalsePass(t *testing.T) {
	for _, tc := range []struct {
		name    string
		closed  bool
		cleanup string
		pass    bool
	}{
		{"verified closure", true, "pass", true},
		{"bead not closed", false, "pass", false},
		{"cleanup failed", true, "fail", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := kindReportRunFixture("probe")
			run["smoke"].(map[string]any)["closed"] = tc.closed
			run["cleanup"].(map[string]any)["result"] = tc.cleanup
			got := callKindReportFixture(t, "build_report", map[string]any{"inventory": kindReportInventoryFixture(), "source": kindReportSourceFixture, "run": run})
			if got.Error != "" {
				t.Fatal(got.Error)
			}
			if (got.Value["outcome"] == "pass") != tc.pass {
				t.Errorf("outcome %v falsely classifies smoke/cleanup evidence", got.Value["outcome"])
			}
			for _, key := range []string{"schema", "run", "mode", "engine", "versions", "stages", "smoke", "cleanup", "workarounds", "injected_failure"} {
				if _, ok := got.Value[key]; !ok {
					t.Errorf("durable report omits %s", key)
				}
			}
			identity := kindReportMap(t, got.Value["run"])
			if identity["id"] != "41" || identity["attempt"] != "2" || identity["sha"] != strings.Repeat("a", 40) {
				t.Error("report does not identify the exact tested run/attempt/SHA")
			}
			if kindReportMap(t, got.Value["smoke"])["bead_id"] != "be-smoke-41" {
				t.Error("report lost the specific slung bead")
			}
		})
	}
}

func TestKindSmokeWorkaroundCountsFollowModeAndExecutedEvidence(t *testing.T) {
	for _, mode := range []string{"probe", "claude"} {
		t.Run(mode, func(t *testing.T) {
			run := kindReportRunFixture(mode)
			got := callKindReportFixture(t, "build_report", map[string]any{"inventory": kindReportInventoryFixture(), "source": kindReportSourceFixture, "run": run})
			if got.Error != "" {
				t.Fatal(got.Error)
			}
			if got.Value["schema"] != "gascity.k8s-kind-smoke.report/v1" || got.Value["mode"] != mode {
				t.Fatal("report lost its agreed schema/mode identity")
			}
			workarounds := kindReportMap(t, got.Value["workarounds"])
			applied := kindReportIDs(t, workarounds["applied"])
			want := "alpha"
			if mode == "claude" {
				want += ",oauth"
			}
			if strings.Join(applied, ",") != want {
				t.Errorf("%s applied ids = %v, want %s; a Claude-only path is not a probe workaround", mode, applied, want)
			}
			counts := kindReportMap(t, workarounds["counts"])
			if counts["applied"] != float64(len(applied)) {
				t.Error("workaround count was not derived from applicable applied ids")
			}
			if ids := kindReportIDs(t, workarounds["verified_needed"]); len(ids) != 0 {
				t.Error("an applied marker/comment was promoted to verified-needed without a removal experiment")
			}
			if ids := kindReportIDs(t, workarounds["removed_with_proof"]); len(ids) != 0 {
				t.Error("a workaround was removed without an exercised successful removal")
			}
		})
	}
}

func TestKindSmokeReportNeverTreatsMissingEvidenceAsZeroWorkarounds(t *testing.T) {
	for _, run := range []any{nil, map[string]any{"outcome": "incomplete", "failed_stage": "before-report", "mode": "probe"}} {
		got := callKindReportFixture(t, "build_report", map[string]any{"inventory": kindReportInventoryFixture(), "source": kindReportSourceFixture, "run": run})
		if got.Error != "" {
			t.Fatalf("missing run evidence needs a durable incomplete report, not only an exception: %s", got.Error)
		}
		if got.Value["outcome"] != "incomplete" {
			t.Error("a run that died before reporting was not marked incomplete")
		}
		counts := kindReportMap(t, kindReportMap(t, got.Value["workarounds"])["counts"])
		if counts["applied"] == float64(0) {
			t.Error("unknown/incomplete workaround evidence became a false zero")
		}
	}
}

func TestKindSmokeReportKeepsBeforeReportFailureExplicit(t *testing.T) {
	run := kindReportRunFixture("probe")
	run["outcome"], run["failed_stage"], run["injected_failure"] = "incomplete", "before-report", "before-report"
	delete(run, "workaround_evidence")
	got := callKindReportFixture(t, "build_report", map[string]any{"inventory": kindReportInventoryFixture(), "source": kindReportSourceFixture, "run": run})
	if got.Error != "" {
		t.Fatal(got.Error)
	}
	if got.Value["outcome"] != "incomplete" || got.Value["failed_stage"] != "before-report" || got.Value["injected_failure"] != "before-report" {
		t.Error("early injected failure lost its explicit incomplete/stage/injection identity")
	}
}

func TestKindSmokeRemovalRequiresPassingRelevantPath(t *testing.T) {
	for _, tc := range []struct {
		name      string
		exercised bool
		result    string
		removed   bool
	}{
		{"disabled but not exercised", false, "pass", false},
		{"disabled and failed", true, "fail", false},
		{"disabled and verified", true, "pass", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := kindReportRunFixture("probe")
			run["workaround_evidence"] = map[string]any{
				"alpha": map[string]any{"applied": false, "without_workaround": true, "exercised": tc.exercised, "result": tc.result, "sha": strings.Repeat("a", 40), "mode": "probe"},
			}
			if tc.result == "fail" {
				run["outcome"] = "fail"
			}
			got := callKindReportFixture(t, "build_report", map[string]any{"inventory": kindReportInventoryFixture(), "source": kindReportSourceFixture, "run": run})
			if got.Error != "" {
				t.Fatal(got.Error)
			}
			workarounds := kindReportMap(t, got.Value["workarounds"])
			removed := kindReportIDs(t, workarounds["removed_with_proof"])
			if (strings.Join(removed, ",") == "alpha") != tc.removed {
				t.Errorf("removed-with-proof = %v, verified removal = %t", removed, tc.removed)
			}
			if !tc.removed && kindReportMap(t, workarounds["counts"])["applied"] == float64(0) {
				t.Error("unverified disabling falsely decreased the active workaround count")
			}
		})
	}
}

// A removal experiment that fails at the stage an entry belongs to is the only
// evidence that the workaround is still needed. Without any experiment the
// report says "not measured" instead of printing a zero that reads as a result.
func TestKindSmokeVerifiedNeededComesFromAFailedRemovalExperimentAtItsStage(t *testing.T) {
	for _, tc := range []struct {
		name        string
		stage       string
		failedStage string
		exercised   bool
		result      string
		verified    bool
		measured    bool
	}{
		{"fails at the entry's stage", "deploy", "deploy", true, "fail", true, true},
		{"fails at one stage of a multi-stage entry", "up (kind containerd registry patch + local registry), push", "push", true, "fail", true, true},
		{"fails at another stage", "deploy", "city", true, "fail", false, true},
		{"fails without reaching the path", "deploy", "deploy", false, "fail", false, true},
		{"passes without the workaround", "deploy", "", true, "pass", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inventory := kindReportInventoryFixture()
			inventory["entries"].([]any)[0].(map[string]any)["stage"] = tc.stage
			run := kindReportRunFixture("probe")
			run["failed_stage"] = tc.failedStage
			if tc.result == "fail" {
				run["outcome"] = "fail"
			}
			run["workaround_evidence"] = map[string]any{
				"alpha": map[string]any{"applied": false, "without_workaround": true, "exercised": tc.exercised, "result": tc.result, "sha": strings.Repeat("a", 40), "mode": "probe"},
			}
			got := callKindReportFixture(t, "build_report", map[string]any{"inventory": inventory, "source": kindReportSourceFixture, "run": run})
			if got.Error != "" {
				t.Fatal(got.Error)
			}
			workarounds := kindReportMap(t, got.Value["workarounds"])
			verified := kindReportIDs(t, workarounds["verified_needed"])
			if (strings.Join(verified, ",") == "alpha") != tc.verified {
				t.Errorf("verified_needed = %v, want alpha present = %t", verified, tc.verified)
			}
			counts := kindReportMap(t, workarounds["counts"])
			if counts["verified_needed"] != float64(len(verified)) {
				t.Errorf("verified_needed count = %v for ids %v", counts["verified_needed"], verified)
			}
			if workarounds["verified_needed_measured"] != tc.measured {
				t.Errorf("verified_needed_measured = %v, want %t", workarounds["verified_needed_measured"], tc.measured)
			}
		})
	}
}

func TestKindSmokeVerifiedNeededIsNotMeasuredWithoutARemovalExperiment(t *testing.T) {
	got := callKindReportFixture(t, "build_report", map[string]any{"inventory": kindReportInventoryFixture(), "source": kindReportSourceFixture, "run": kindReportRunFixture("probe")})
	if got.Error != "" {
		t.Fatal(got.Error)
	}
	if kindReportMap(t, got.Value["workarounds"])["verified_needed_measured"] != false {
		t.Error("a run with no removal experiment claims to have measured verified-needed")
	}
	summary := callKindReportFixture(t, "markdown", map[string]any{"report": got.Value})
	if summary.Error != "" {
		t.Fatal(summary.Error)
	}
	text, _ := summary.Value["text"].(string)
	if strings.Contains(text, "verified needed: 0") {
		t.Errorf("summary prints an unmeasured quantity as zero:\n%s", text)
	}
	if !strings.Contains(text, "verified needed: not measured") {
		t.Errorf("summary does not say verified-needed was not measured:\n%s", text)
	}
	readme, err := os.ReadFile(filepath.Join(repoRoot(t), "contrib/k8s/kind/README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), "not measured") {
		t.Error("README does not tell a reader that verified-needed is unmeasured outside a removal experiment")
	}
}

func TestKindSmokeReportRejectsMissingDuplicateAndMalformedInventoryIDs(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		duplicate    bool
	}{
		{name: "inventory marker missing", source: "# WORKAROUND(alpha)\n"},
		{name: "unknown source marker", source: kindReportSourceFixture + "# WORKAROUND(unknown)\n"},
		{name: "duplicate marker", source: kindReportSourceFixture + "# WORKAROUND(alpha)\n"},
		{name: "malformed marker", source: kindReportSourceFixture + "# WORKAROUND(bad id)\n"},
		{name: "duplicate inventory id", source: kindReportSourceFixture, duplicate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inventory := kindReportInventoryFixture()
			if tc.duplicate {
				entries := inventory["entries"].([]any)
				inventory["entries"] = append(entries, entries[0])
			}
			got := callKindReportFixture(t, "build_report", map[string]any{"inventory": inventory, "source": tc.source, "run": kindReportRunFixture("probe")})
			if got.Error == "" {
				t.Error("invalid/missing/ambiguous workaround identity was accepted as trustworthy progress")
			}
		})
	}
}

const kindReportSourceFixture = "# WORKAROUND(<id>) syntax\n# WORKAROUND(alpha, example.go:1)\n# WORKAROUND(oauth)\n"

// The host's verdict on the pod-to-pod mail check: exactly one message from
// the sender to the reader, whose nonce the reader's close reason carries.
func TestKindSmokeMailVerdict(t *testing.T) {
	const nonce = "0f8fad5b-d9cb-469f-a165-70867728950e"
	cases := []struct {
		name    string
		mutate  func(count, message, bead map[string]any)
		wantErr string
	}{
		{name: "delivered", mutate: func(_, _, _ map[string]any) {}},
		{name: "no message", wantErr: "1 message", mutate: func(count, _, _ map[string]any) { count["total"] = 0 }},
		{name: "second message", wantErr: "1 message", mutate: func(count, _, _ map[string]any) { count["total"] = 2 }},
		{name: "another sender", wantErr: "from", mutate: func(_, message, _ map[string]any) { message["from"] = "human" }},
		{name: "another recipient", wantErr: "to", mutate: func(_, message, _ map[string]any) { message["to"] = "human" }},
		{name: "another message", wantErr: "message id", mutate: func(_, message, _ map[string]any) { message["id"] = "gm-2" }},
		{name: "body without nonce", wantErr: "nonce", mutate: func(_, message, _ map[string]any) { message["body"] = "hello" }},
		{name: "another nonce", wantErr: "nonce", mutate: func(_, message, _ map[string]any) {
			message["body"] = "k8s-mail-nonce:11111111-2222-3333-4444-555555555555"
		}},
		{name: "reader gave up", wantErr: "close reason", mutate: func(_, _, bead map[string]any) {
			bead["close_reason"] = "no mail before the deadline"
		}},
		{name: "reader bead open", wantErr: "not closed", mutate: func(_, _, bead map[string]any) { bead["status"] = "in_progress" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			count := map[string]any{"total": 1, "unread": 0}
			message := map[string]any{"id": "gm-1", "from": "mail-sender", "to": "mail-reader", "body": "k8s-mail-nonce:" + nonce}
			bead := map[string]any{"id": "gm-9", "status": "closed", "close_reason": "mail gm-1 nonce " + nonce}
			tc.mutate(count, message, bead)
			got := callKindReportFixture(t, "mail", map[string]any{
				"count":   count,
				"message": map[string]any{"message": message},
				"bead":    []any{bead},
			})
			if tc.wantErr == "" {
				if got.Error != "" {
					t.Fatalf("verdict rejected a delivered message: %s", got.Error)
				}
				return
			}
			if !strings.Contains(got.Error, tc.wantErr) {
				t.Fatalf("verdict error = %q, want one about %q", got.Error, tc.wantErr)
			}
		})
	}
}

func kindReportInventoryFixture() map[string]any {
	entry := func(id string, modes map[string]any) map[string]any {
		return map[string]any{"id": id, "source": "harness-marker", "owner_beads": []string{"ga-fixture-defect"}, "modes": modes, "removal_condition": "relevant path passes with this workaround disabled"}
	}
	return map[string]any{
		"schema":  "gascity.k8s-kind-smoke.workaround-inventory/v1",
		"entries": []any{entry("alpha", map[string]any{"probe": "applied", "claude": "applied"}), entry("oauth", map[string]any{"probe": "not-exercised", "claude": "applied"})},
	}
}

func kindReportRunFixture(mode string) map[string]any {
	return map[string]any{
		"outcome": "pass", "failed_stage": "", "mode": mode, "engine": "podman",
		"run":              map[string]any{"id": "41", "attempt": "2", "event": "pull_request", "sha": strings.Repeat("a", 40), "ref": "refs/pull/7/merge"},
		"versions":         map[string]any{"kind": "fixture-pinned"},
		"stages":           []any{map[string]any{"name": "smoke", "seconds": 1, "result": "pass"}},
		"smoke":            map[string]any{"bead_id": "be-smoke-41", "closed": true, "seconds_to_close": 1, "verified_by": "host-gc-bd-show"},
		"cleanup":          map[string]any{"result": "pass", "leftovers": []string{}},
		"injected_failure": "none",
		"workaround_evidence": map[string]any{
			"alpha": map[string]any{"applied": true, "exercised": true},
			"oauth": map[string]any{"applied": mode == "claude", "exercised": mode == "claude"},
		},
	}
}

type kindReportFixtureResult struct {
	Value map[string]any `json:"value"`
	Error string         `json:"error"`
}

func callKindReportFixture(t *testing.T, operation string, input map[string]any) kindReportFixtureResult {
	t.Helper()
	input = maps.Clone(input)
	input["operation"] = operation
	fixture, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repoRoot(t), "contrib/k8s/kind")
	log, err := runWorkflowStepScript(t, t.TempDir(), `python3 - <<'PY'
import importlib.util, json, os, pathlib, sys
case = json.loads(os.environ["CASE"])
name = {"derive": "derive-markers.py", "mail": "mail-verdict.py"}.get(case["operation"], "report.py")
path = pathlib.Path(os.environ["KIND_DIR"]) / name
sys.path.insert(0, str(path.parent))
spec = importlib.util.spec_from_file_location("kind_fixture", path)
module = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = module
spec.loader.exec_module(module)
try:
    if case["operation"] == "derive":
        value = module.derive(case["source"])
    elif case["operation"] == "mail":
        value = module.verdict(case["count"], case["message"], case["bead"], "mail-sender", "mail-reader")
    elif case["operation"] == "markdown":
        value = {"text": module.render_markdown(case["report"])}
    else:
        value = module.build_report(case["inventory"], case["source"], case["run"])
    print(json.dumps({"value": value, "error": ""}))
except ValueError as error:
    print(json.dumps({"value": None, "error": str(error)}))
PY
`, map[string]string{"PYTHONDONTWRITEBYTECODE": "1", "KIND_DIR": dir, "CASE": string(fixture)})
	if err != nil {
		t.Fatalf("actual kind parser/report fixture: %v\n%s", err, log)
	}
	var result kindReportFixtureResult
	if err := json.Unmarshal([]byte(log), &result); err != nil {
		t.Fatalf("parse actual report fixture result: %v\n%s", err, log)
	}
	return result
}

func kindReportMap(t *testing.T, value any) map[string]any {
	t.Helper()
	result, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("report field is %T, want an object", value)
	}
	return result
}

func kindReportIDs(t *testing.T, value any) []string {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("report id set is %T, want an array (including when empty)", value)
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if id, ok := item.(string); ok {
			ids = append(ids, id)
		} else {
			id, ok := kindReportMap(t, item)["id"].(string)
			if !ok {
				t.Fatal("report set member has no id")
			}
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}
