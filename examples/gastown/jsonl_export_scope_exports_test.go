package gastown_test

import (
	"encoding/json"
	"os"
	"os/exec"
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

// jsonlExportRigListJSON builds a gc rig list payload with the given rigs.
func jsonlExportRigListJSON(rigs ...string) string {
	entries := make([]string, 0, len(rigs))
	for _, name := range rigs {
		entries = append(entries, `{"name":"`+name+`"}`)
	}
	return `{"rigs":[` + strings.Join(entries, ",") + `]}`
}

// TestJsonlExportPrunesScopeExportsForRemovedAndSuspendedRigs: entries for
// rigs that are no longer exported — removed from the city or suspended — are
// dropped once rig enumeration succeeds, while the city entry survives.
func TestJsonlExportPrunesScopeExportsForRemovedAndSuspendedRigs(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
	archiveRepo := filepath.Join(cityDir, "archive")

	writeMultiRecordDoltStub(t, binDir, 3)
	writeJsonlExportGCStub(t, binDir)

	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
	env["FAKE_RIG_LIST_JSON"] = jsonlExportRigListJSON("api")
	env["FAKE_SCOPE_DBS"] = "rig:api=apidb"
	runScript(t, coreScriptPath("jsonl-export.sh"), env)
	scopeExportsEntry(t, readJsonlExportState(t, stateDir), "rig:api")

	env["FAKE_RIG_LIST_JSON"] = jsonlExportRigListJSON()
	runScript(t, coreScriptPath("jsonl-export.sh"), env)
	state := readJsonlExportState(t, stateDir)
	scopes := scopeExportsRecord(t, state)["scopes"].(map[string]any)
	if _, ok := scopes["rig:api"]; ok {
		t.Fatalf("removed rig's entry must be pruned: %v", scopes)
	}
	scopeExportsEntry(t, state, "city")

	env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api","suspended":true}]}`
	runScript(t, coreScriptPath("jsonl-export.sh"), env)
	scopes = scopeExportsRecord(t, readJsonlExportState(t, stateDir))["scopes"].(map[string]any)
	if _, ok := scopes["rig:api"]; ok {
		t.Fatalf("suspended rig's entry must be pruned: %v", scopes)
	}
}

// TestJsonlExportDropsUntrackableScopeLabels: scopes the archive cannot hold
// a fact for — not a bd store, embedded mode, or a duplicate of an
// already-visited database — stop being tracked; the first scope owns the
// shared database's result.
func TestJsonlExportDropsUntrackableScopeLabels(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"not-bd", map[string]string{"FAKE_RIG_LIST_JSON": jsonlExportRigListJSON("api"), "FAKE_NOT_BD_SCOPES": "rig:api"}},
		{"embedded", map[string]string{"FAKE_RIG_LIST_JSON": jsonlExportRigListJSON("api"), "FAKE_SQL_UNSUPPORTED_SCOPES": "rig:api"}},
		{"duplicate-db", map[string]string{
			"FAKE_RIG_LIST_JSON": jsonlExportRigListJSON("api"),
			"FAKE_SCOPE_DBS":     "city=shared rig:api=shared",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir := t.TempDir()
			binDir := t.TempDir()
			stateDir := t.TempDir()
			gcLog := filepath.Join(t.TempDir(), "gc.log")
			mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
			archiveRepo := filepath.Join(cityDir, "archive")

			writeMultiRecordDoltStub(t, binDir, 3)
			writeJsonlExportGCStub(t, binDir)
			if err := os.WriteFile(filepath.Join(stateDir, "jsonl-export-state.json"),
				[]byte(`{"scope_exports":{"last_run_at":"2026-12-01T00:00:00Z","scopes":{"rig:api":{"tracked_since":"2026-12-01T00:00:00Z"}}}}`), 0o644); err != nil {
				t.Fatalf("seeding state: %v", err)
			}

			env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
			for k, v := range tc.env {
				env[k] = v
			}
			runScript(t, coreScriptPath("jsonl-export.sh"), env)

			state := readJsonlExportState(t, stateDir)
			scopes := scopeExportsRecord(t, state)["scopes"].(map[string]any)
			if _, ok := scopes["rig:api"]; ok {
				t.Fatalf("untrackable rig:api entry must be dropped: %v", scopes)
			}
			if _, ok := scopes["city"]; !ok {
				t.Fatalf("city entry missing: %v", scopes)
			}
		})
	}
}

// TestJsonlExportRetainsRigEntriesWhenEnumerationFails: when gc rig list
// fails, rig scopes were not visited and their prior entries must survive —
// a failed enumeration must not read as rigs removed.
func TestJsonlExportRetainsRigEntriesWhenEnumerationFails(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
	archiveRepo := filepath.Join(cityDir, "archive")

	writeMultiRecordDoltStub(t, binDir, 3)
	writeJsonlExportGCStub(t, binDir)

	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
	env["FAKE_RIG_LIST_JSON"] = jsonlExportRigListJSON("api")
	env["FAKE_SCOPE_DBS"] = "rig:api=apidb"
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	env["FAKE_RIG_LIST_JSON"] = ""
	env["FAKE_RIG_LIST_FAIL"] = "1"
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	state := readJsonlExportState(t, stateDir)
	rig := scopeExportsEntry(t, state, "rig:api")
	if _, ok := rig["last_export_at"]; !ok {
		t.Fatalf("prior rig entry must survive failed enumeration: %v", rig)
	}
	scopeExportsEntry(t, state, "city")
}

// TestJsonlExportPreservesUnvisitedHaltScopeEntries: when a spike HALTs the
// run on the city scope, planned rig scopes were never visited — their
// entries survive as they were, and no success is invented for them.
func TestJsonlExportPreservesUnvisitedHaltScopeEntries(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
	archiveRepo := filepath.Join(cityDir, "archive")

	// prev=100 vs current=10: a 90% drop that HALTs the run on the city scope.
	initSeedArchive(t, archiveRepo, 100)
	writeMultiRecordDoltStub(t, binDir, 10)
	writeJsonlExportGCStub(t, binDir)
	if err := os.WriteFile(filepath.Join(stateDir, "jsonl-export-state.json"),
		[]byte(`{"scope_exports":{"last_run_at":"2026-12-01T00:00:00Z","scopes":{"rig:one":{"tracked_since":"2026-12-01T00:00:00Z"}}}}`), 0o644); err != nil {
		t.Fatalf("seeding state: %v", err)
	}

	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
	env["FAKE_RIG_LIST_JSON"] = jsonlExportRigListJSON("one")
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	gcData, err := os.ReadFile(gcLog)
	if err != nil || !strings.Contains(string(gcData), "HALTED on spike detection") {
		t.Fatalf("expected a spike HALT; err=%v gc log:\n%s", err, gcData)
	}

	state := readJsonlExportState(t, stateDir)
	rig := scopeExportsEntry(t, state, "rig:one")
	if got := rig["tracked_since"]; got != "2026-12-01T00:00:00Z" {
		t.Fatalf("unvisited HALT scope's entry changed: %v", rig)
	}
	if _, ok := rig["last_export_at"]; ok {
		t.Fatalf("success invented for an unvisited scope: %v", rig)
	}
	city := scopeExportsEntry(t, state, "city")
	if _, ok := city["last_export_at"]; !ok {
		t.Fatalf("the HALT-triggering city scope did export and must be stamped: %v", city)
	}
}

// seedScopeExportState writes a state file whose city scope last exported
// long before this run and whose unrelated key must survive everything.
// A run that records scope exports would replace the city stamp with a fresh
// one, so the old stamp surviving is proof that it did not.
func seedScopeExportState(t *testing.T, stateDir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(stateDir, "jsonl-export-state.json"),
		[]byte(`{"operator_note":"preserved","scope_exports":{"last_run_at":"2026-12-01T00:00:00Z","scopes":{"city":{"last_export_at":"2026-12-01T00:00:00Z"}}}}`), 0o644); err != nil {
		t.Fatalf("seeding state: %v", err)
	}
}

// assertNoFreshScopeRecording checks that a run which failed before an
// archive convergence point left the scope_exports record exactly as it was:
// no fresh stamps, no rewritten run time, no lost neighboring keys.
func assertNoFreshScopeRecording(t *testing.T, stateDir string) {
	t.Helper()
	state := readJsonlExportState(t, stateDir)
	if got := state["operator_note"]; got != "preserved" {
		t.Fatalf("unrelated state key lost: operator_note = %v", got)
	}
	record := scopeExportsRecord(t, state)
	if got := record["last_run_at"]; got != "2026-12-01T00:00:00Z" {
		t.Fatalf("last_run_at = %v, want the seeded value — the record must not be rewritten", got)
	}
	entry := scopeExportsEntry(t, state, "city")
	want, _ := json.Marshal(map[string]string{"last_export_at": "2026-12-01T00:00:00Z"})
	got, _ := json.Marshal(entry)
	if string(got) != string(want) {
		t.Fatalf("city entry = %s, want exactly the seeded %s — no success may be recorded for an unarchived export", got, want)
	}
}

// TestJsonlExportStagingFailureRecordsNoScopeExports pins where the scope
// recording sits: staging happens first, and a run that dies at git add never
// reaches an archive convergence point, so it must record no fresh export
// facts while leaving the prior record intact.
func TestJsonlExportStagingFailureRecordsNoScopeExports(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
	archiveRepo := filepath.Join(cityDir, "archive")

	writeMultiRecordDoltStub(t, binDir, 3)
	writeJsonlExportGCStub(t, binDir)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("LookPath(git): %v", err)
	}
	writeGitSubcommandFailureStub(t, binDir, realGit, "add")
	seedScopeExportState(t, stateDir)

	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
	out, runErr := runScriptResult(t, coreScriptPath("jsonl-export.sh"), env)
	if runErr == nil {
		t.Fatalf("expected the script to fail when git add fails; output:\n%s", out)
	}
	if !strings.Contains(string(out), "staging archive outputs failed") {
		t.Fatalf("expected staging failure diagnostic, got:\n%s", out)
	}
	assertNoFreshScopeRecording(t, stateDir)
}

// TestJsonlExportCommitFailureRecordsNoScopeExports is the commit twin: an
// export whose snapshot commit fails is not in the archive, so recording a
// fresh last_export_at for it would be exactly the false success #8520 is
// about. The run must die before any convergence point records anything.
func TestJsonlExportCommitFailureRecordsNoScopeExports(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	mailLog := filepath.Join(t.TempDir(), "gc-mail.log")
	archiveRepo := filepath.Join(cityDir, "archive")

	writeMultiRecordDoltStub(t, binDir, 3)
	writeJsonlExportGCStub(t, binDir)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("LookPath(git): %v", err)
	}
	writeGitSubcommandFailureStub(t, binDir, realGit, "commit")
	seedScopeExportState(t, stateDir)

	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, gcLog, mailLog)
	out, runErr := runScriptResult(t, coreScriptPath("jsonl-export.sh"), env)
	if runErr == nil {
		t.Fatalf("expected the script to fail when git commit fails; output:\n%s", out)
	}
	if !strings.Contains(string(out), "archive snapshot commit failed") {
		t.Fatalf("expected commit failure diagnostic, got:\n%s", out)
	}
	assertNoFreshScopeRecording(t, stateDir)
}
