package gastown_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// readJsonlExportState decodes the jsonl-export state file as a generic map so
// tests can assert on the exact keys the script wrote (and did not write).
func readJsonlExportState(t *testing.T, stateDir string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(stateDir, "jsonl-export-state.json"))
	if err != nil {
		t.Fatalf("reading jsonl-export state: %v", err)
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("jsonl-export state is not a JSON object: %v\n%s", err, data)
	}
	return state
}

func scopeExportsRecord(t *testing.T, state map[string]any) map[string]any {
	t.Helper()
	record, ok := state["scope_exports"].(map[string]any)
	if !ok {
		t.Fatalf("scope_exports record missing from state: %v", state)
	}
	return record
}

func scopeExportsEntry(t *testing.T, state map[string]any, label string) map[string]any {
	t.Helper()
	scopes, ok := scopeExportsRecord(t, state)["scopes"].(map[string]any)
	if !ok {
		t.Fatalf("scope_exports.scopes missing from state: %v", state)
	}
	entry, ok := scopes[label].(map[string]any)
	if !ok {
		t.Fatalf("scope_exports.scopes[%q] missing: %v", label, scopes)
	}
	return entry
}

func parseStateTimestamp(t *testing.T, value any) time.Time {
	t.Helper()
	s, ok := value.(string)
	if !ok {
		t.Fatalf("timestamp %v is not a string", value)
	}
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("timestamp %q is not RFC3339: %v", s, err)
	}
	return ts
}

// TestJsonlExportRecordsSuccessfulScopeExports covers #8520's state half: a
// successful export — including one whose data did not change — must stamp the
// scope and the run in jsonl-export-state.json without losing unrelated keys,
// so gc doctor can later tell a live archive from a dead one.
func TestJsonlExportRecordsSuccessfulScopeExports(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
	archiveRepo := filepath.Join(cityDir, "archive")
	testStart := time.Now().UTC()

	writeMultiRecordDoltStub(t, binDir, 3)
	writeJsonlExportGCStub(t, binDir)
	if err := os.WriteFile(filepath.Join(stateDir, "jsonl-export-state.json"),
		[]byte(`{"consecutive_push_failures":0,"operator_note":"preserved"}`), 0o644); err != nil {
		t.Fatalf("seeding state: %v", err)
	}

	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	state := readJsonlExportState(t, stateDir)
	if got := state["operator_note"]; got != "preserved" {
		t.Fatalf("unrelated state key lost: operator_note = %v", got)
	}
	record := scopeExportsRecord(t, state)
	runAt := parseStateTimestamp(t, record["last_run_at"])
	if runAt.Before(testStart.Add(-time.Minute)) {
		t.Fatalf("last_run_at = %v, want a timestamp from this run", runAt)
	}
	entry := scopeExportsEntry(t, state, "city")
	if _, ok := entry["tracked_since"]; ok {
		t.Fatalf("a successfully exported scope must not carry tracked_since: %v", entry)
	}
	if got, want := entry["last_export_at"], record["last_run_at"]; got != want {
		t.Fatalf("city last_export_at = %v, want the run time %v", got, want)
	}

	// Second run with identical data: nothing stages, the run takes the
	// no-changes path, and the stamps still refresh.
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	state2 := readJsonlExportState(t, stateDir)
	if got := state2["operator_note"]; got != "preserved" {
		t.Fatalf("unrelated state key lost on the no-changes path: %v", got)
	}
	record2 := scopeExportsRecord(t, state2)
	runAt2 := parseStateTimestamp(t, record2["last_run_at"])
	if runAt2.Before(runAt) {
		t.Fatalf("an unchanged export must refresh last_run_at: %v then %v", runAt, runAt2)
	}
	entry2 := scopeExportsEntry(t, state2, "city")
	if got, want := entry2["last_export_at"], record2["last_run_at"]; got != want {
		t.Fatalf("city last_export_at = %v, want the run time %v", got, want)
	}

	primary, err := os.ReadFile(filepath.Join(stateDir, "jsonl-export-state.json"))
	if err != nil {
		t.Fatalf("reading primary state: %v", err)
	}
	backup, err := os.ReadFile(filepath.Join(stateDir, "jsonl-export-state.json.bak"))
	if err != nil {
		t.Fatalf("reading state backup: %v", err)
	}
	if !strings.Contains(string(primary), "scope_exports") || string(primary) != string(backup) {
		t.Fatalf("state backup must mirror the primary state file")
	}
}

// TestJsonlExportTracksFailingScopeWithoutClaimingSuccess covers the #8520
// gap: a scope that cannot be reached (or whose export fails) every run must
// start tracking in scope_exports without ever getting a last_export_at, so
// its freshness clock starts at first observation instead of never starting.
func TestJsonlExportTracksFailingScopeWithoutClaimingSuccess(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
	archiveRepo := filepath.Join(cityDir, "archive")

	writeMultiRecordDoltStub(t, binDir, 3)
	writeJsonlExportGCStub(t, binDir)

	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
	env["FAKE_UNREACHABLE_SCOPES"] = "city"
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	state := readJsonlExportState(t, stateDir)
	record := scopeExportsRecord(t, state)
	entry := scopeExportsEntry(t, state, "city")
	if _, ok := entry["last_export_at"]; ok {
		t.Fatalf("an unreachable scope must not get last_export_at: %v", entry)
	}
	if got, want := entry["tracked_since"], record["last_run_at"]; got != want {
		t.Fatalf("city tracked_since = %v, want the run time %v", got, want)
	}
}

// TestJsonlExportFailedExportTracksScopeWithoutSuccess uses the export-failure
// flavor: the scope resolves through bd but gc bd export fails, which must
// track the scope the same way an unreachable one is tracked.
func TestJsonlExportFailedExportTracksScopeWithoutSuccess(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
	archiveRepo := filepath.Join(cityDir, "archive")

	writeIssuesExportFailureDoltStub(t, binDir)
	writeJsonlExportGCStub(t, binDir)

	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	state := readJsonlExportState(t, stateDir)
	entry := scopeExportsEntry(t, state, "city")
	if _, ok := entry["last_export_at"]; ok {
		t.Fatalf("a scope whose export failed must not get last_export_at: %v", entry)
	}
	if _, ok := entry["tracked_since"]; !ok {
		t.Fatalf("a failing scope must start tracking: %v", entry)
	}
}

// TestJsonlExportFailedScopeKeepsPriorSuccessStamp: a scope that exported
// successfully and then started failing keeps its last successful-export time
// exactly as it was — failure history must never be rewritten into success,
// and the aging stamp is what makes the doctor notice the regression.
func TestJsonlExportFailedScopeKeepsPriorSuccessStamp(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
	archiveRepo := filepath.Join(cityDir, "archive")

	writeMultiRecordDoltStub(t, binDir, 3)
	writeJsonlExportGCStub(t, binDir)

	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	healthy := scopeExportsEntry(t, readJsonlExportState(t, stateDir), "city")
	stamped, ok := healthy["last_export_at"].(string)
	if !ok || stamped == "" {
		t.Fatalf("healthy run must stamp city: %v", healthy)
	}

	env["FAKE_UNREACHABLE_SCOPES"] = "city"
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	entry := scopeExportsEntry(t, readJsonlExportState(t, stateDir), "city")
	if got := entry["last_export_at"]; got != stamped {
		t.Fatalf("failing run changed the successful-export stamp: %v then %v", stamped, got)
	}
	if _, ok := entry["tracked_since"]; ok {
		t.Fatalf("a scope with a success stamp must not also gain tracked_since: %v", entry)
	}
}

// TestJsonlExportRecordsFailingAndSucceedingScopesIndependently: while the
// city scope fails, a rig scope that exports fine still gets its success
// stamp — one scope's failure must not block or fake another's record.
func TestJsonlExportRecordsFailingAndSucceedingScopesIndependently(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
	archiveRepo := filepath.Join(cityDir, "archive")

	writeMultiRecordDoltStub(t, binDir, 3)
	writeJsonlExportGCStub(t, binDir)

	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
	env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api"}]}`
	env["FAKE_SCOPE_DBS"] = "rig:api=apidb"
	env["FAKE_UNREACHABLE_SCOPES"] = "city"
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	state := readJsonlExportState(t, stateDir)
	city := scopeExportsEntry(t, state, "city")
	if _, ok := city["last_export_at"]; ok {
		t.Fatalf("unreachable city must not be stamped: %v", city)
	}
	rig := scopeExportsEntry(t, state, "rig:api")
	if _, ok := rig["tracked_since"]; ok {
		t.Fatalf("exported rig must not carry tracked_since: %v", rig)
	}
	if _, ok := rig["last_export_at"]; !ok {
		t.Fatalf("exported rig must carry last_export_at: %v", rig)
	}
}
