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
