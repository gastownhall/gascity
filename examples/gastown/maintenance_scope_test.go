//go:build unix

package gastown_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// scopeFixture is a city whose bead scopes are served by the fake `gc bd`
// route (writeMaintenanceGCStub) over a `dolt` stub that plays the store.
// The stub answers every query with an empty result unless the test passes
// extra case arms, except the reaper's count of bd prune's candidates, which
// is as many as the bd double prunes (BD_PRUNE_COUNT). It refuses to answer
// when called outside the gc route (GC_FAKE_SCOPE unset): the maintenance
// orders must never dial Dolt.
type scopeFixture struct {
	cityDir     string
	binDir      string
	gcLog       string
	bdLog       string
	doltLog     string
	outcomeFile string
	env         map[string]string
}

func newScopeFixture(t *testing.T, storeCases string) scopeFixture {
	t.Helper()
	// The orders resolve the city path physically (pwd -P); resolve it here
	// too so path assertions hold where the temp dir is a symlink (macOS).
	cityDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks(city dir): %v", err)
	}
	f := scopeFixture{
		cityDir:     cityDir,
		binDir:      t.TempDir(),
		gcLog:       filepath.Join(t.TempDir(), "gc.log"),
		bdLog:       filepath.Join(t.TempDir(), "bd.log"),
		doltLog:     filepath.Join(t.TempDir(), "dolt.log"),
		outcomeFile: filepath.Join(t.TempDir(), "outcome.json"),
	}
	if err := os.MkdirAll(filepath.Join(f.cityDir, ".beads"), 0o755); err != nil {
		t.Fatalf("mkdir .beads: %v", err)
	}
	writeExecutable(t, filepath.Join(f.binDir, "dolt"), `#!/bin/sh
if [ -z "${GC_FAKE_SCOPE:-}" ]; then
  printf 'DIRECT DOLT CALL: %s\n' "$*" >> "$DOLT_ARGS_LOG"
  exit 97
fi
printf '%s|%s\n' "$GC_FAKE_SCOPE" "$*" >> "$DOLT_ARGS_LOG"
case "$*" in
`+storeCases+`
  *"session_prune_candidates"*)
    printf 'COUNT(*)\n%s\n' "${BD_PRUNE_COUNT:-0}"
    ;;
  *"COUNT("*)
    printf 'COUNT(*)\n0\n'
    ;;
  *"SELECT * FROM "[!\(]*".issues"*)
    printf '{}\n'
    ;;
  *"SELECT DISTINCT w.id"*)
    printf 'id,owner_id,depth,state,mode\n'
    ;;
  *"SELECT"*)
    printf 'id\n'
    ;;
esac
exit 0
`)
	writeMaintenanceGCStub(t, filepath.Join(f.binDir, "gc"), `#!/bin/sh
printf '%s\n' "$*" >> "$GC_CALL_LOG"
exit 0
`)
	f.env = map[string]string{
		"GC_CITY":               f.cityDir,
		"GC_CITY_PATH":          f.cityDir,
		"GC_CALL_LOG":           f.gcLog,
		"BD_CALL_LOG":           f.bdLog,
		"DOLT_ARGS_LOG":         f.doltLog,
		"GC_ORDER_OUTCOME_FILE": f.outcomeFile,
		// A fresh bd backup of the city scope, so the session-prune gate is
		// open unless a test says otherwise.
		"BD_BACKUP_STATUS_JSON": freshBackupStatusJSON(time.Hour, false),
		"PATH":                  f.binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	return f
}

func (f scopeFixture) read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	return string(data)
}

// runReaper runs the reaper over the fixture and returns its output.
func (f scopeFixture) runReaper(t *testing.T) string {
	t.Helper()
	out, err := runScriptResult(t, coreScriptPath("reaper.sh"), f.env)
	if err != nil {
		t.Fatalf("reaper.sh failed: %v\n%s", err, out)
	}
	if direct := f.read(t, f.doltLog); strings.Contains(direct, "DIRECT DOLT CALL") {
		t.Fatalf("reaper dialed Dolt directly instead of going through gc bd:\n%s", direct)
	}
	return string(out)
}

type scriptOutcome struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
	Scopes  []struct {
		Scope  string `json:"scope"`
		Reason string `json:"reason"`
	} `json:"scopes"`
}

func (f scopeFixture) outcome(t *testing.T) (scriptOutcome, bool) {
	t.Helper()
	data := f.read(t, f.outcomeFile)
	if strings.TrimSpace(data) == "" {
		return scriptOutcome{}, false
	}
	var out scriptOutcome
	if err := json.Unmarshal([]byte(data), &out); err != nil {
		t.Fatalf("outcome file is not the typed declaration: %v\n%s", err, data)
	}
	return out, true
}

func (o scriptOutcome) hasScope(scope, reason string) bool {
	for _, s := range o.Scopes {
		if s.Scope == scope && s.Reason == reason {
			return true
		}
	}
	return false
}

var tempNameSuffix = regexp.MustCompile(`\.(tmp\.[A-Za-z0-9]+|[A-Za-z0-9]{10})\b`)

// normalizedBdCalls strips the per-test city path and random temp-file
// suffixes so call logs from different fixtures compare equal.
func normalizedBdCalls(log, cityDir string) string {
	var lines []string
	for _, line := range strings.Split(log, "\n") {
		if !strings.HasPrefix(line, "bd ") && !strings.HasPrefix(line, "rig list") {
			continue
		}
		line = strings.ReplaceAll(line, cityDir, "<city>")
		lines = append(lines, tempNameSuffix.ReplaceAllString(line, ".<tmp>"))
	}
	return strings.Join(lines, "\n")
}

// TestMaintenanceOrdersIgnoreDoltTopology is the no-topology-branching proof:
// whatever the city's beads metadata says (bd-owned proxied, gc-managed
// server, nothing) and whatever Dolt runtime state or port the environment
// carries, the reaper and jsonl-export send the same bd calls through gc and
// never dial Dolt themselves.
func TestMaintenanceOrdersIgnoreDoltTopology(t *testing.T) {
	topologies := []struct {
		name  string
		setup func(t *testing.T, f scopeFixture)
	}{
		{"bd-owned proxied", func(t *testing.T, f scopeFixture) {
			writeScopeMetadata(t, f.cityDir, `{"backend":"dolt","dolt_mode":"proxied-server","dolt_database":"hq"}`)
		}},
		{"gc-managed server with runtime state and projected port", func(t *testing.T, f scopeFixture) {
			writeScopeMetadata(t, f.cityDir, `{"backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`)
			stateDir := filepath.Join(f.cityDir, ".gc", "runtime", "packs", "dolt")
			if err := os.MkdirAll(stateDir, 0o755); err != nil {
				t.Fatal(err)
			}
			state := `{"running":true,"pid":1,"port":4406,"data_dir":"` + filepath.Join(f.cityDir, ".beads", "dolt") + `"}`
			if err := os.WriteFile(filepath.Join(stateDir, "dolt-state.json"), []byte(state), 0o644); err != nil {
				t.Fatal(err)
			}
			f.env["GC_DOLT_PORT"] = "4406"
			f.env["GC_DOLT_HOST"] = "127.0.0.1"
		}},
		{"no metadata", func(_ *testing.T, f scopeFixture) {
			f.env["FAKE_SCOPE_DBS"] = "city=hq " + f.env["FAKE_SCOPE_DBS"]
		}},
	}
	scripts := []struct {
		name string
		path string
		env  func(t *testing.T, f scopeFixture) map[string]string
	}{
		{"reaper", coreScriptPath("reaper.sh"), func(_ *testing.T, _ scopeFixture) map[string]string {
			return nil
		}},
		{"jsonl-export", coreScriptPath("jsonl-export.sh"), func(t *testing.T, f scopeFixture) map[string]string {
			return map[string]string{
				"GC_JSONL_ARCHIVE_REPO":      filepath.Join(f.cityDir, "archive"),
				"GC_JSONL_MAX_PUSH_FAILURES": "99",
				"GIT_CONFIG_GLOBAL":          filepath.Join(t.TempDir(), "gitconfig"),
				"GIT_CONFIG_NOSYSTEM":        "1",
				"GIT_AUTHOR_NAME":            "t",
				"GIT_AUTHOR_EMAIL":           "t@example.invalid",
				"GIT_COMMITTER_NAME":         "t",
				"GIT_COMMITTER_EMAIL":        "t@example.invalid",
			}
		}},
	}
	for _, sc := range scripts {
		t.Run(sc.name, func(t *testing.T) {
			var want string
			for _, topo := range topologies {
				f := newScopeFixture(t, "")
				f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"hq","hq":true},{"name":"api","hq":false}]}`
				f.env["FAKE_SCOPE_DBS"] = strings.TrimSpace(f.env["FAKE_SCOPE_DBS"] + " rig:api=apidb")
				topo.setup(t, f)
				for k, v := range sc.env(t, f) {
					f.env[k] = v
				}
				runScript(t, sc.path, f.env)
				if direct := f.read(t, f.doltLog); strings.Contains(direct, "DIRECT DOLT CALL") {
					t.Fatalf("%s/%s dialed Dolt directly:\n%s", sc.name, topo.name, direct)
				}
				got := normalizedBdCalls(f.read(t, f.gcLog), f.cityDir)
				if !strings.Contains(got, "--rig api") {
					t.Fatalf("%s/%s never visited the rig scope:\n%s", sc.name, topo.name, got)
				}
				if want == "" {
					want = got
					continue
				}
				if got != want {
					t.Fatalf("%s sent different bd calls for topology %q:\n--- got\n%s\n--- want\n%s", sc.name, topo.name, got, want)
				}
			}
		})
	}
}

func writeScopeMetadata(t *testing.T, scopeDir, metadata string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(scopeDir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scopeDir, ".beads", "metadata.json"), []byte(metadata), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReaperVisitsEveryRigScopeAndClosesExpiredNudgesThere(t *testing.T) {
	f := newScopeFixture(t, `
  *"lbl.label = 'gc:nudge'"*"< UTC_TIMESTAMP()"*)
    if [ "$GC_FAKE_SCOPE" = "rig:api" ]; then
      printf 'id\napi-nudge\n'
    else
      printf 'id\n'
    fi
    ;;`)
	f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api","hq":false},{"name":"web","hq":false}]}`
	f.env["FAKE_SCOPE_DBS"] = "rig:api=apidb rig:web=webdb"
	f.runReaper(t)

	gcLog := f.read(t, f.gcLog)
	for _, want := range []string{
		"bd --city " + f.cityDir + " --rig api close --reason ttl:expired by reaper --json -- api-nudge",
		"--rig web sql --csv",
		"scopes:3",
		"expired:1",
	} {
		if !strings.Contains(gcLog, want) {
			t.Fatalf("gc log missing %q:\n%s", want, gcLog)
		}
	}
	if _, declared := f.outcome(t); declared {
		t.Fatalf("a clean run must not declare a skip:\n%s", f.read(t, f.outcomeFile))
	}
}

func TestReaperReportsUnreachableRigAndStillReapsTheCity(t *testing.T) {
	f := newScopeFixture(t, "")
	f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api","hq":false}]}`
	f.env["FAKE_UNREACHABLE_SCOPES"] = "rig:api"
	f.runReaper(t)

	gcLog := f.read(t, f.gcLog)
	if !strings.Contains(gcLog, "scopes:1") || !strings.Contains(gcLog, "rig:api: bead store unreachable through gc bd") {
		t.Fatalf("reaper did not reap the city and report the unreachable rig:\n%s", gcLog)
	}
	out, ok := f.outcome(t)
	if !ok || out.Outcome != "partial" || !out.hasScope("rig:api", "bead store unreachable") {
		t.Fatalf("outcome = %+v (declared %v), want partial naming rig:api", out, ok)
	}
}

func TestReaperDeclaresSkippedWhenNoScopeIsReachable(t *testing.T) {
	f := newScopeFixture(t, "")
	f.env["FAKE_UNREACHABLE_SCOPES"] = "city"
	f.env["FAKE_RIG_LIST_FAIL"] = "1"
	f.runReaper(t)

	out, ok := f.outcome(t)
	if !ok || out.Outcome != "skipped" || !out.hasScope("city", "bead store unreachable") || !out.hasScope("rigs", "rig list unavailable") {
		t.Fatalf("outcome = %+v (declared %v), want skipped naming city and the rig list", out, ok)
	}
}

func TestReaperPurgesClosedWispsThroughBdPurgeOverTheWispsPlane(t *testing.T) {
	f := newScopeFixture(t, "")
	f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api","hq":false}]}`
	f.env["FAKE_SCOPE_DBS"] = "rig:api=apidb"
	f.env["BD_PURGE_COUNT"] = "3"
	f.env["GC_REAPER_PURGE_AGE"] = "36h"
	f.runReaper(t)

	bdLog := f.read(t, f.bdLog)
	for _, scope := range []string{"scope=city", "scope=rig:api"} {
		if !strings.Contains(bdLog, scope+" args=purge --wisps-plane --older-than 36h --json --force --limit 500") {
			t.Fatalf("reaper did not purge %s through bd purge over the wisps plane:\n%s", scope, bdLog)
		}
	}
	if !strings.Contains(f.read(t, f.gcLog), "purged:6") {
		t.Fatalf("summary did not add both scopes' purge counts:\n%s", f.read(t, f.gcLog))
	}
}

func TestReaperDryRunPurgePreviewsOnly(t *testing.T) {
	f := newScopeFixture(t, "")
	f.env["GC_REAPER_DRY_RUN"] = "1"
	f.env["BD_PURGE_COUNT"] = "4"
	f.runReaper(t)

	bdLog := f.read(t, f.bdLog)
	if !strings.Contains(bdLog, "args=purge --wisps-plane --older-than 168h --json --dry-run") || strings.Contains(bdLog, "--force") {
		t.Fatalf("dry run must preview the purge without --force:\n%s", bdLog)
	}
	if !strings.Contains(f.read(t, f.gcLog), "would_purge:4") {
		t.Fatalf("dry-run summary missing would_purge:\n%s", f.read(t, f.gcLog))
	}
}

// TestReaperReportsPurgeUnsupportedWithoutEscalating covers a bd whose purge
// cannot select the wisps plane yet (bd v1.3.0): the step is declared skipped
// every run, and nothing escalates.
func TestReaperReportsPurgeUnsupportedWithoutEscalating(t *testing.T) {
	// bd v1.3.0 has neither flag; a build with --wisps-plane but no --limit
	// fails on the second one.
	for _, missing := range []string{"--wisps-plane", "--limit"} {
		t.Run(missing, func(t *testing.T) {
			f := newScopeFixture(t, "")
			f.env["BD_PURGE_FAIL"] = "Error: unknown flag: " + missing
			f.runReaper(t)

			if gcLog := f.read(t, f.gcLog); strings.Contains(gcLog, "ESCALATION") {
				t.Fatalf("an unsupported purge flag must not escalate:\n%s", gcLog)
			}
			out, ok := f.outcome(t)
			if !ok || out.Outcome != "partial" || !out.hasScope("city", "bd-purge-unsupported") {
				t.Fatalf("outcome = %+v (declared %v), want partial with bd-purge-unsupported", out, ok)
			}
		})
	}
}

func TestReaperStaleIssueSelectionIgnoresNullDependencyTargets(t *testing.T) {
	data, err := os.ReadFile(coreScriptPath("reaper.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	// A dependency pointing at a wisp or an external bead has a NULL
	// depends_on_issue_id; without these guards one such row turns the whole
	// NOT IN list to NULL and no stale issue is ever closed.
	for _, want := range []string{"AND d.issue_id IS NOT NULL", "AND d.depends_on_issue_id IS NOT NULL"} {
		if !strings.Contains(script, want) {
			t.Fatalf("stale-issue dependency exclusion missing %q", want)
		}
	}
}

func sessionPruneFixture(t *testing.T, storeCases string) scopeFixture {
	t.Helper()
	f := newScopeFixture(t, storeCases)
	f.env["BD_PRUNE_COUNT"] = "2"
	return f
}

func freshBackupStatusJSON(age time.Duration, fractional bool) string {
	ts := time.Now().UTC().Add(-age).Format(time.RFC3339)
	if fractional {
		ts = time.Now().UTC().Add(-age).Format(time.RFC3339Nano)
	}
	return fmt.Sprintf(`{"backup":{},"dolt":{"configured":true,"last_sync":%q}}`, ts)
}

func TestReaperSessionPruneBackupGateReadsBdBackupStatus(t *testing.T) {
	cases := []struct {
		name       string
		env        map[string]string
		wantPrune  bool
		wantAnom   bool
		wantReason string
	}{
		{"fresh dolt backup", map[string]string{"BD_BACKUP_STATUS_JSON": freshBackupStatusJSON(time.Hour, false)}, true, false, ""},
		{"fresh fractional timestamp", map[string]string{"BD_BACKUP_STATUS_JSON": freshBackupStatusJSON(time.Hour, true)}, true, false, ""},
		{"stale backup", map[string]string{"BD_BACKUP_STATUS_JSON": freshBackupStatusJSON(48*time.Hour, false)}, false, true, "session prune skipped: no fresh backup"},
		{"no backup", map[string]string{"BD_BACKUP_STATUS_JSON": `{"backup":{},"dolt":{"configured":false}}`}, false, true, "session prune skipped: no fresh backup"},
		{"backup unsupported by bd for this transport", map[string]string{"BD_BACKUP_STATUS_FAIL": `{"code":"proxy.backup.unsupported","error":"backup status is not supported in proxied-server mode"}`}, false, false, "session prune skipped: bd-backup-unsupported"},
		// A configured Dolt destination is judged on its Dolt sync only: a
		// fresh legacy backup state must not open the gate (doctor's
		// scanBackupFreshness rule).
		{"dolt destination never synced, legacy state fresh", map[string]string{"BD_BACKUP_STATUS_JSON": fmt.Sprintf(`{"backup":{"timestamp":%q},"dolt":{"configured":true}}`, time.Now().UTC().Format(time.RFC3339))}, false, true, "session prune skipped: no fresh backup"},
		{"dolt destination stale, legacy state fresh", map[string]string{"BD_BACKUP_STATUS_JSON": fmt.Sprintf(`{"backup":{"timestamp":%q},"dolt":{"configured":true,"last_sync":%q}}`, time.Now().UTC().Format(time.RFC3339), time.Now().UTC().Add(-72*time.Hour).Format(time.RFC3339))}, false, true, "session prune skipped: no fresh backup"},
		{"no dolt destination, legacy state fresh", map[string]string{"BD_BACKUP_STATUS_JSON": fmt.Sprintf(`{"backup":{"timestamp":%q},"dolt":{"configured":false}}`, time.Now().UTC().Format(time.RFC3339))}, true, false, ""},
		{"malformed backup status", map[string]string{"BD_BACKUP_STATUS_JSON": `not json`}, false, true, "session prune skipped: no fresh backup"},
		{"unparseable backup timestamp", map[string]string{"BD_BACKUP_STATUS_JSON": `{"dolt":{"configured":true,"last_sync":"yesterday"}}`}, false, true, "session prune skipped: no fresh backup"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := sessionPruneFixture(t, "")
			for k, v := range tc.env {
				f.env[k] = v
			}
			f.runReaper(t)

			bdLog := f.read(t, f.bdLog)
			pruned := strings.Contains(bdLog, "args=prune --pattern gm-* --older-than 720h --force --json")
			if pruned != tc.wantPrune {
				t.Fatalf("prune ran = %v, want %v:\n%s", pruned, tc.wantPrune, bdLog)
			}
			escalated := strings.Contains(f.read(t, f.gcLog), "bulk prune skipped: backup stale or absent")
			if escalated != tc.wantAnom {
				t.Fatalf("backup anomaly escalated = %v, want %v:\n%s", escalated, tc.wantAnom, f.read(t, f.gcLog))
			}
			out, declared := f.outcome(t)
			if tc.wantReason == "" {
				if declared {
					t.Fatalf("unexpected outcome declaration %+v", out)
				}
				return
			}
			if !declared || !out.hasScope("city", tc.wantReason) {
				t.Fatalf("outcome = %+v (declared %v), want city %q", out, declared, tc.wantReason)
			}
		})
	}
}

// TestReaperRaisesUnchangedAnomaliesAsOneIncident pins the reaper's incident
// fingerprint: a stale backup that only grows older notifies once, a change of
// state (no backup at all) notifies at once, and a clean run resolves the
// incident so the next anomaly notifies again.
func TestReaperRaisesUnchangedAnomaliesAsOneIncident(t *testing.T) {
	f := sessionPruneFixture(t, "")
	f.env["GC_ESCALATE_INCIDENT_DIR"] = filepath.Join(f.cityDir, ".gc", "incidents")
	f.env["GC_ESCALATE_REMINDER_SECONDS"] = "86400"
	const notified = "ESCALATION: Reaper anomalies detected"
	noBackup := `{"backup":{},"dolt":{"configured":false}}`
	steps := []struct {
		name   string
		status string
		want   int
	}{
		{"stale backup", freshBackupStatusJSON(48*time.Hour, false), 1},
		{"same backup, older", freshBackupStatusJSON(49*time.Hour, false), 1},
		{"no backup at all", noBackup, 2},
		{"fresh backup resolves", freshBackupStatusJSON(time.Hour, false), 2},
		{"no backup again", noBackup, 3},
	}
	for _, s := range steps {
		f.env["BD_BACKUP_STATUS_JSON"] = s.status
		f.runReaper(t)
		if got := strings.Count(f.read(t, f.gcLog), notified); got != s.want {
			t.Fatalf("after %q: %d anomaly notifications, want %d:\n%s", s.name, got, s.want, f.read(t, f.gcLog))
		}
	}
}

// Argument parsers an escalate.sh override written to the 1.5.0 contract,
// before incident keys, can have. Each is the shell an override runs for an
// argument it does not take, which it sees as $1.
const (
	// The 1.5.0 escalate.sh's own parser, which overrides were copied from.
	escalateRefusalV150 = `echo "escalate: unknown argument $1" >&2; exit 2`
	// A GNU getopt parser names the option it does not know and exits 1.
	escalateRefusalGetopt = `echo "escalate: unrecognized option '$1'" >&2; exit 1`
	// A usage message that names no flag, under the usage-error status.
	escalateRefusalUsage = `echo "usage: escalate.sh --subject S [--message M]" >&2; exit 2`
	// A lenient parser skips what it does not take.
	escalateSkipsUnknown = `shift`
)

// What an override does once it has read its arguments.
const (
	escalateDelivers  = `printf 'SENT %s\n' "$subject" >> "$ESCALATE_OVERRIDE_LOG"`
	escalateSendFails = `echo "escalate: pager unreachable" >&2; exit 1`
)

// writeEscalateOverride installs an escalate.sh override as the fixture's
// GC_ESCALATE_SCRIPT and returns its path and log. The override takes the
// 1.5.0 contract's flags (--subject, --message, --severity), runs refusal for
// any other argument, then runs deliver. Its log holds a "CALL <flags>" line
// per call and a "SENT <subject>" line per delivered alert.
func (f scopeFixture) writeEscalateOverride(t *testing.T, refusal, deliver string) (script, log string) {
	t.Helper()
	dir := t.TempDir()
	script = filepath.Join(dir, "escalate.sh")
	log = filepath.Join(dir, "escalate.log")
	writeExecutable(t, script, `#!/usr/bin/env bash
flags=""
for arg in "$@"; do
    case "$arg" in --*) flags="$flags $arg" ;; esac
done
printf 'CALL%s\n' "$flags" >> "$ESCALATE_OVERRIDE_LOG"
subject=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        --subject) subject="$2"; shift 2 ;;
        --message|-m|--severity) shift 2 ;;
        *) `+refusal+` ;;
    esac
done
`+deliver+"\n")
	f.env["GC_ESCALATE_SCRIPT"] = script
	f.env["ESCALATE_OVERRIDE_LOG"] = log
	return script, log
}

// TestReaperAlertsThroughAnEscalateOverrideThatPredatesIncidentKeys covers a
// city whose escalate.sh override was written before incident keys and
// refuses --incident-key as a usage error. The reaper sends the alert again
// in the 1.5.0 form, so it still arrives, undeduplicated, and the run says so
// in one line.
func TestReaperAlertsThroughAnEscalateOverrideThatPredatesIncidentKeys(t *testing.T) {
	cases := []struct {
		name    string
		refusal string
	}{
		{"1.5.0 escalate.sh parser, exit 2", escalateRefusalV150},
		{"getopt parser naming the flag, exit 1", escalateRefusalGetopt},
		{"usage error naming no flag, exit 2", escalateRefusalUsage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := sessionPruneFixture(t, "")
			f.env["BD_BACKUP_STATUS_JSON"] = freshBackupStatusJSON(48*time.Hour, false)
			script, log := f.writeEscalateOverride(t, tc.refusal, escalateDelivers)

			out := f.runReaper(t)

			want := "CALL --subject --message --incident-key --fingerprint\n" +
				"CALL --subject --message\n" +
				"SENT ESCALATION: Reaper anomalies detected [MEDIUM]\n"
			if got := f.read(t, log); got != want {
				t.Fatalf("override calls:\n%s\nwant the refused keyed call, then one call in the 1.5.0 form that delivers:\n%s", got, want)
			}
			if got := strings.Count(out, "predates incident keys"); got != 1 {
				t.Fatalf("%d warnings that the override predates incident keys, want 1:\n%s", got, out)
			}
			if !strings.Contains(out, script+" predates incident keys") {
				t.Fatalf("the warning must name the override:\n%s", out)
			}
		})
	}
}

// TestReaperClearsNoIncidentOnAnEscalateOverrideThatPredatesIncidentKeys: such
// an override refuses a clean run's --resolve-incident too. It keeps no
// incidents, so there is nothing to clear or resend: the run sends nothing and
// reports the override in one line instead of its usage error.
func TestReaperClearsNoIncidentOnAnEscalateOverrideThatPredatesIncidentKeys(t *testing.T) {
	f := sessionPruneFixture(t, "")
	_, log := f.writeEscalateOverride(t, escalateRefusalV150, escalateDelivers)

	out := f.runReaper(t)

	if got, want := f.read(t, log), "CALL --resolve-incident\n"; got != want {
		t.Fatalf("override calls:\n%s\nwant only the clean run's resolve:\n%s", got, want)
	}
	if got := strings.Count(out, "predates incident keys"); got != 1 {
		t.Fatalf("%d warnings that the override predates incident keys, want 1:\n%s", got, out)
	}
	if strings.Contains(out, "unknown argument") {
		t.Fatalf("the override's usage error must be replaced by the warning:\n%s", out)
	}
}

// TestReaperDoesNotResendWhenAnEscalateOverrideFailsToSend: an override that
// fails for a reason other than the incident flags is not sent the alert
// again, and its own error reaches the order log.
func TestReaperDoesNotResendWhenAnEscalateOverrideFailsToSend(t *testing.T) {
	f := sessionPruneFixture(t, "")
	f.env["BD_BACKUP_STATUS_JSON"] = freshBackupStatusJSON(48*time.Hour, false)
	_, log := f.writeEscalateOverride(t, escalateSkipsUnknown, escalateSendFails)

	out := f.runReaper(t)

	if got, want := f.read(t, log), "CALL --subject --message --incident-key --fingerprint\n"; got != want {
		t.Fatalf("override calls:\n%s\nwant the one keyed call:\n%s", got, want)
	}
	if strings.Contains(out, "predates incident keys") {
		t.Fatalf("a failed send is not a refusal of the incident flags:\n%s", out)
	}
	if !strings.Contains(out, "escalate: pager unreachable") {
		t.Fatalf("the override's error must reach the order log:\n%s", out)
	}
}

// TestReaperNeverResendsThroughItsOwnEscalateScript: the core escalate.sh
// takes the incident flags, so its failure, even under the usage-error
// status, is a failed send and the alert is not sent again without them.
func TestReaperNeverResendsThroughItsOwnEscalateScript(t *testing.T) {
	f := sessionPruneFixture(t, "")
	f.env["BD_BACKUP_STATUS_JSON"] = freshBackupStatusJSON(48*time.Hour, false)
	// No override and no installed packs: the reaper falls back to the
	// escalate.sh next to it.
	f.env["GC_ESCALATE_SCRIPT"] = ""
	f.env["GC_SYSTEM_PACKS_DIR"] = filepath.Join(f.cityDir, ".gc", "system", "packs")
	writeMaintenanceGCStub(t, filepath.Join(f.binDir, "gc"), `#!/bin/sh
printf '%s\n' "$*" >> "$GC_CALL_LOG"
case "${1:-}" in mail) exit 2 ;; esac
exit 0
`)

	out := f.runReaper(t)

	if got := strings.Count(f.read(t, f.gcLog), "mail send "); got != 1 {
		t.Fatalf("%d mail sends, want the one failed keyed escalation:\n%s", got, f.read(t, f.gcLog))
	}
	if strings.Contains(out, "predates incident keys") {
		t.Fatalf("the core escalate.sh takes the incident flags:\n%s", out)
	}
}

// TestReaperSessionPrunePatternGateRefusesUnsafePattern: a pattern outside the
// allowed charset is refused before any SQL is built from it, and the refusal
// is escalated whatever the backup state.
func TestReaperSessionPrunePatternGateRefusesUnsafePattern(t *testing.T) {
	cases := []struct {
		name   string
		backup string
	}{
		{"fresh backup", freshBackupStatusJSON(time.Hour, false)},
		{"no backup", `{"backup":{},"dolt":{"configured":false}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := sessionPruneFixture(t, "")
			f.env["BD_BACKUP_STATUS_JSON"] = tc.backup
			f.env["GC_REAPER_SESSION_BEAD_PATTERN"] = "gm-*' OR '1'='1"
			f.runReaper(t)

			if strings.Contains(f.read(t, f.bdLog), "args=prune") {
				t.Fatalf("an unsafe pattern must not reach bd prune:\n%s", f.read(t, f.bdLog))
			}
			if strings.Contains(f.read(t, f.doltLog), "id LIKE") {
				t.Fatalf("an unsafe pattern must not be spliced into SQL:\n%s", f.read(t, f.doltLog))
			}
			if !strings.Contains(f.read(t, f.gcLog), "outside the allowed pattern charset") {
				t.Fatalf("pattern refusal was not escalated:\n%s", f.read(t, f.gcLog))
			}
		})
	}
}

// TestReaperSessionPruneGatesOnlyAPruneThatWouldDelete: the backup gate
// protects what bd prune would delete, so the reaper first counts bd prune's
// own candidates (pattern, closed, past the retention age). With none, it
// skips the prune without consulting the backup and without an anomaly, so a
// city with no fresh backup of its city store is not escalated on every run
// for a prune that would delete nothing (#6284). A count that cannot be
// computed is reported and the gates decide as before.
func TestReaperSessionPruneGatesOnlyAPruneThatWouldDelete(t *testing.T) {
	noBackup := `{"backup":{},"dolt":{"configured":false}}`
	staleBackup := freshBackupStatusJSON(48*time.Hour, false)
	freshBackup := freshBackupStatusJSON(time.Hour, false)
	countFails := `
  *"session_prune_candidates"*)
    printf 'table wisps does not exist\n' >&2
    exit 1
    ;;`
	cases := []struct {
		name       string
		store      string
		candidates string
		backup     string
		wantGate   bool
		wantPrune  bool
		wantAnoms  []string
		wantSkip   string
	}{
		{name: "nothing to prune, no backup", candidates: "0", backup: noBackup},
		{name: "nothing to prune, stale backup", candidates: "0", backup: staleBackup},
		{
			name: "candidates, stale backup", candidates: "2", backup: staleBackup, wantGate: true,
			wantAnoms: []string{"bulk prune skipped: backup stale or absent"},
			wantSkip:  "session prune skipped: no fresh backup",
		},
		{
			name: "count fails, stale backup", store: countFails, candidates: "2", backup: staleBackup, wantGate: true,
			wantAnoms: []string{"session prune candidate count failed", "bulk prune skipped: backup stale or absent"},
			wantSkip:  "session prune skipped: no fresh backup",
		},
		{
			name: "count fails, fresh backup", store: countFails, candidates: "2", backup: freshBackup, wantGate: true, wantPrune: true,
			wantAnoms: []string{"session prune candidate count failed"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newScopeFixture(t, tc.store)
			f.env["BD_PRUNE_COUNT"] = tc.candidates
			f.env["BD_BACKUP_STATUS_JSON"] = tc.backup
			runOut := f.runReaper(t)

			bdLog := f.read(t, f.bdLog)
			if gate := strings.Contains(bdLog, "args=backup status"); gate != tc.wantGate {
				t.Fatalf("backup gate consulted = %v, want %v:\n%s", gate, tc.wantGate, bdLog)
			}
			if pruned := strings.Contains(bdLog, "args=prune "); pruned != tc.wantPrune {
				t.Fatalf("prune ran = %v, want %v:\n%s", pruned, tc.wantPrune, bdLog)
			}
			gcLog := f.read(t, f.gcLog)
			if escalated := strings.Contains(gcLog, "ESCALATION"); escalated != (len(tc.wantAnoms) > 0) {
				t.Fatalf("escalated = %v, want anomalies %q:\n%s", escalated, tc.wantAnoms, gcLog)
			}
			for _, want := range tc.wantAnoms {
				if !strings.Contains(gcLog, want) {
					t.Fatalf("escalation missing %q:\n%s", want, gcLog)
				}
			}
			out, declared := f.outcome(t)
			if tc.wantSkip == "" && declared {
				t.Fatalf("unexpected outcome declaration %+v", out)
			}
			if tc.wantSkip != "" && (!declared || !out.hasScope("city", tc.wantSkip)) {
				t.Fatalf("outcome = %+v (declared %v), want city %q", out, declared, tc.wantSkip)
			}
			if !tc.wantGate && !strings.Contains(runOut, "nothing to prune") {
				t.Fatalf("a skipped no-op prune is not reported in the run output:\n%s", runOut)
			}
		})
	}
}

func TestReaperSessionPruneTypeScopeGuard(t *testing.T) {
	cases := []struct {
		name      string
		store     string
		wantPrune bool
		wantText  string
	}{
		{"non-session beads match the pattern", `
  *"id LIKE 'gm-%'"*"issue_type != 'session'"*)
    printf 'COUNT(*)\n3\n'
    ;;`, false, "3 non-session bead(s) matching pattern=gm-* would be caught by prune"},
		{"guard count fails", `
  *"id LIKE 'gm-%'"*"issue_type != 'session'"*)
    printf 'table issues does not exist\n' >&2
    exit 1
    ;;`, false, "type-scope guard count could not be computed"},
		{"only sessions match", "", true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := sessionPruneFixture(t, tc.store)
			f.env["BD_BACKUP_STATUS_JSON"] = freshBackupStatusJSON(time.Hour, false)
			f.runReaper(t)

			pruned := strings.Contains(f.read(t, f.bdLog), "args=prune --pattern gm-*")
			if pruned != tc.wantPrune {
				t.Fatalf("prune ran = %v, want %v:\n%s", pruned, tc.wantPrune, f.read(t, f.bdLog))
			}
			if tc.wantText != "" && !strings.Contains(f.read(t, f.gcLog), tc.wantText) {
				t.Fatalf("gc log missing %q:\n%s", tc.wantText, f.read(t, f.gcLog))
			}
		})
	}
}

func TestReaperTypeSafeSessionPruneDeletesThroughBd(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "batches")
	f := newScopeFixture(t, `
  *"issue_type='session'"*"LIMIT 500"*)
    n=0
    [ -f "`+stateFile+`" ] && n=$(cat "`+stateFile+`")
    if [ "$n" = "0" ]; then
      printf '1' > "`+stateFile+`"
      printf 'id\ngc-session-1\ngc-session-2\n'
    else
      printf 'id\n'
    fi
    ;;`)
	f.env["GC_REAPER_SESSION_BEAD_PATTERN"] = ""
	f.runReaper(t)

	bdLog := f.read(t, f.bdLog)
	if !strings.Contains(bdLog, "args=delete --force --json --from-file ") {
		t.Fatalf("type-safe session prune did not delete through bd:\n%s", bdLog)
	}
	if strings.Contains(f.read(t, f.doltLog), "DELETE FROM") {
		t.Fatalf("type-safe session prune sent SQL DML:\n%s", f.read(t, f.doltLog))
	}
	gcLog := f.read(t, f.gcLog)
	if !strings.Contains(gcLog, "sessions-pruned:2") {
		t.Fatalf("summary did not count the deleted sessions:\n%s", gcLog)
	}
	if strings.Contains(gcLog, "ESCALATION") {
		t.Fatalf("a counted two-id batch was escalated as a reaper anomaly:\n%s", gcLog)
	}
}

// A one-id --from-file batch takes bd's single-id delete path, whose --json
// reply is {"deleted":"<id>",...} with no deleted_count. The reaper must
// count that batch as one deletion, not escalate it as a failed prune.
func TestReaperTypeSafeSessionPruneCountsSingleIDBatch(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "batches")
	f := newScopeFixture(t, `
  *"issue_type='session'"*"LIMIT 500"*)
    n=0
    [ -f "`+stateFile+`" ] && n=$(cat "`+stateFile+`")
    if [ "$n" = "0" ]; then
      printf '1' > "`+stateFile+`"
      printf 'id\ngc-session-1\n'
    else
      printf 'id\n'
    fi
    ;;`)
	f.env["GC_REAPER_SESSION_BEAD_PATTERN"] = ""
	f.runReaper(t)

	if !strings.Contains(f.read(t, f.bdLog), "args=delete --force --json --from-file ") {
		t.Fatalf("type-safe session prune did not delete through bd:\n%s", f.read(t, f.bdLog))
	}
	gcLog := f.read(t, f.gcLog)
	if strings.Contains(gcLog, "type-safe session prune failed") {
		t.Fatalf("a successful one-id delete was escalated as a failed prune:\n%s", gcLog)
	}
	if strings.Contains(gcLog, "ESCALATION") {
		t.Fatalf("a successful one-id delete raised a reaper escalation:\n%s", gcLog)
	}
	if !strings.Contains(gcLog, "sessions-pruned:1") {
		t.Fatalf("summary did not count the one deleted session:\n%s", gcLog)
	}
}

// A zero-exit delete reply with neither deleted_count nor a non-empty string
// deleted is not a counted deletion: the reaper records an anomaly and stops
// after that one call. A batch reply counting zero stops without an anomaly.
func TestReaperTypeSafeSessionPruneRejectsUncountedDeleteReply(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reply     string
		wantAnoms bool
	}{
		{name: "empty object", reply: `{}`, wantAnoms: true},
		{name: "empty deleted string", reply: `{"deleted":""}`, wantAnoms: true},
		{name: "not json", reply: `not json`, wantAnoms: true},
		{name: "zero count batch", reply: `{"deleted":["gc-session-1"],"deleted_count":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The selection returns a row twice so a reply wrongly counted as a
			// deletion would loop into a second delete call.
			stateFile := filepath.Join(t.TempDir(), "batches")
			f := newScopeFixture(t, `
  *"issue_type='session'"*"LIMIT 500"*)
    n=0
    [ -f "`+stateFile+`" ] && n=$(cat "`+stateFile+`")
    printf '%s' $((n + 1)) > "`+stateFile+`"
    if [ "$n" -lt 2 ]; then
      printf 'id\ngc-session-1\n'
    else
      printf 'id\n'
    fi
    ;;`)
			f.env["GC_REAPER_SESSION_BEAD_PATTERN"] = ""
			f.env["BD_DELETE_JSON"] = tc.reply
			f.runReaper(t)

			bdLog := f.read(t, f.bdLog)
			if got := strings.Count(bdLog, "args=delete --force --json --from-file "); got != 1 {
				t.Fatalf("delete calls = %d, want 1:\n%s", got, bdLog)
			}
			gcLog := f.read(t, f.gcLog)
			if failed := strings.Contains(gcLog, "type-safe session prune failed after 0 deletions"); failed != tc.wantAnoms {
				t.Fatalf("prune failure recorded = %v, want %v:\n%s", failed, tc.wantAnoms, gcLog)
			}
			if escalated := strings.Contains(gcLog, "ESCALATION: Reaper anomalies detected"); escalated != tc.wantAnoms {
				t.Fatalf("escalated = %v, want %v:\n%s", escalated, tc.wantAnoms, gcLog)
			}
			if !strings.Contains(gcLog, "sessions-pruned:0") {
				t.Fatalf("summary counted an uncounted delete reply:\n%s", gcLog)
			}
		})
	}
}

func TestReaperWritesNoOutcomeWithoutControllerFile(t *testing.T) {
	f := newScopeFixture(t, "")
	delete(f.env, "GC_ORDER_OUTCOME_FILE")
	f.env["FAKE_UNREACHABLE_SCOPES"] = "city"
	f.runReaper(t)
	if _, err := os.Stat(f.outcomeFile); !os.IsNotExist(err) {
		t.Fatalf("a manual run must not write an outcome file (stat err %v)", err)
	}
}

func jsonlScopeEnv(t *testing.T, f scopeFixture, archive string) {
	t.Helper()
	f.env["GC_JSONL_ARCHIVE_REPO"] = archive
	f.env["GC_JSONL_MAX_PUSH_FAILURES"] = "99"
	f.env["GC_JSONL_SCRUB"] = "false"
	f.env["GIT_CONFIG_GLOBAL"] = filepath.Join(t.TempDir(), "gitconfig")
	f.env["GIT_CONFIG_NOSYSTEM"] = "1"
	f.env["GIT_AUTHOR_NAME"] = "t"
	f.env["GIT_AUTHOR_EMAIL"] = "t@example.invalid"
	f.env["GIT_COMMITTER_NAME"] = "t"
	f.env["GIT_COMMITTER_EMAIL"] = "t@example.invalid"
}

func TestJsonlExportArchivesEveryScopeInBdExportFormat(t *testing.T) {
	f := newScopeFixture(t, `
  *"SELECT * FROM "*"hq"*".issues"*)
    printf '{"rows":[{"id":"hq-1","title":"city work","issue_type":"task"},{"id":"hq-w","title":"a wisp","issue_type":"task","ephemeral":true}]}\n'
    ;;
  *"SELECT * FROM "*"apidb"*".issues"*)
    printf '{"rows":[{"id":"api-1","title":"rig work","issue_type":"bug"}]}\n'
    ;;`)
	f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api","hq":false}]}`
	f.env["FAKE_SCOPE_DBS"] = "city=hq rig:api=apidb"
	archive := filepath.Join(f.cityDir, "archive")
	jsonlScopeEnv(t, f, archive)
	runScript(t, coreScriptPath("jsonl-export.sh"), f.env)

	for db, wantIDs := range map[string][]string{"hq": {"hq-1"}, "apidb": {"api-1"}} {
		data, err := exec.Command("git", "-C", archive, "show", "HEAD:"+db+"/issues.jsonl").CombinedOutput()
		if err != nil {
			t.Fatalf("git show %s/issues.jsonl: %v\n%s", db, err, data)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(lines) != len(wantIDs) {
			t.Fatalf("%s snapshot has %d records, want %d (wisps-plane rows are not archived):\n%s", db, len(lines), len(wantIDs), data)
		}
		for i, line := range lines {
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("%s snapshot line %d is not one JSON object: %v\n%s", db, i, err, line)
			}
			if rec["id"] != wantIDs[i] {
				t.Fatalf("%s snapshot line %d id = %v, want %s", db, i, rec["id"], wantIDs[i])
			}
		}
	}
	if !strings.Contains(f.read(t, f.gcLog), "bd --city "+f.cityDir+" --rig api export --all -o ") {
		t.Fatalf("jsonl-export did not export the rig through gc bd:\n%s", f.read(t, f.gcLog))
	}
}

func TestJsonlExportMovesLegacySnapshotToLegacyDirWithoutDeletingIt(t *testing.T) {
	f := newScopeFixture(t, `
  *"SELECT * FROM "*"beads"*".issues"*)
    printf '{"rows":[{"id":"b-1","title":"one"},{"id":"b-2","title":"two"}]}\n'
    ;;`)
	archive := filepath.Join(f.cityDir, "archive")
	seed := initSeedArchive(t, archive, 2)
	for name, body := range map[string]string{
		"beads/labels.jsonl":       `{"rows":[{"issue_id":"p0","label":"x"}]}`,
		"beads/dependencies.jsonl": `{"rows":[]}`,
		"beads.jsonl":              `{"rows":[{"id":"p0"},{"id":"p1"}]}`,
	} {
		if err := os.WriteFile(filepath.Join(archive, name), []byte(body+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGitIn(t, archive, "add", "-A")
	runGitIn(t, archive, "commit", "-q", "-m", "legacy supplemental files")
	jsonlScopeEnv(t, f, archive)
	runScript(t, coreScriptPath("jsonl-export.sh"), f.env)

	for _, path := range []string{"beads/legacy/issues.jsonl", "beads/legacy/labels.jsonl", "beads/legacy/dependencies.jsonl", "beads/legacy/beads.jsonl"} {
		if out, err := exec.Command("git", "-C", archive, "cat-file", "-e", "HEAD:"+path).CombinedOutput(); err != nil {
			t.Fatalf("legacy snapshot file %s missing from HEAD: %v\n%s", path, err, out)
		}
	}
	legacyIssues, err := exec.Command("git", "-C", archive, "show", "HEAD:beads/legacy/issues.jsonl").CombinedOutput()
	if err != nil || !strings.HasPrefix(string(legacyIssues), `{"rows":[`) {
		t.Fatalf("legacy issues snapshot not preserved verbatim: %v\n%s", err, legacyIssues)
	}
	current, err := exec.Command("git", "-C", archive, "show", "HEAD:beads/issues.jsonl").CombinedOutput()
	if err != nil || strings.Count(strings.TrimSpace(string(current)), "\n") != 1 {
		t.Fatalf("current snapshot should hold 2 bd-export lines: %v\n%s", err, current)
	}
	if out, err := exec.Command("git", "-C", archive, "log", "--format=%H", seed).CombinedOutput(); err != nil {
		t.Fatalf("seed history lost: %v\n%s", err, out)
	}
	// Spike detection read the old {"rows"} baseline (2) and matched it.
	if strings.Contains(f.read(t, f.gcLog), "JSONL spike") {
		t.Fatalf("switching formats must not trip the spike check:\n%s", f.read(t, f.gcLog))
	}
}

func TestJsonlExportDeclaresUnreachableScope(t *testing.T) {
	f := newScopeFixture(t, "")
	f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api","hq":false}]}`
	f.env["FAKE_UNREACHABLE_SCOPES"] = "rig:api"
	archive := filepath.Join(f.cityDir, "archive")
	jsonlScopeEnv(t, f, archive)
	runScript(t, coreScriptPath("jsonl-export.sh"), f.env)

	out, ok := f.outcome(t)
	if !ok || out.Outcome != "partial" || !out.hasScope("rig:api", "bead store unreachable") {
		t.Fatalf("outcome = %+v (declared %v), want partial naming rig:api", out, ok)
	}
	if !strings.Contains(f.read(t, f.gcLog), "failed: rig:api") {
		t.Fatalf("summary should list the unreachable scope as failed:\n%s", f.read(t, f.gcLog))
	}
}

func runGitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// TestMaintenanceOrdersSkipNonBdStoresQuietly covers a city whose beads
// provider is not bd (file- or exec-backed): gc bd refuses the scope, and the
// orders declare it skipped without escalating every cooldown.
func TestMaintenanceOrdersSkipNonBdStoresQuietly(t *testing.T) {
	for _, script := range []string{"reaper.sh", "jsonl-export.sh", "cross-rig-deps.sh"} {
		t.Run(script, func(t *testing.T) {
			f := newScopeFixture(t, "")
			f.env["FAKE_NOT_BD_SCOPES"] = "city"
			jsonlScopeEnv(t, f, filepath.Join(f.cityDir, "archive"))
			runScript(t, coreScriptPath(script), f.env)

			if gcLog := f.read(t, f.gcLog); strings.Contains(gcLog, "ESCALATION") {
				t.Fatalf("%s escalated a non-bd city:\n%s", script, gcLog)
			}
			out, ok := f.outcome(t)
			if !ok || out.Outcome != "skipped" || !out.hasScope("city", "not a bd bead store") {
				t.Fatalf("outcome = %+v (declared %v), want skipped with city not a bd bead store", out, ok)
			}
		})
	}
}

func TestReaperPurgesBacklogInBoundedBatches(t *testing.T) {
	f := newScopeFixture(t, "")
	f.env["BD_PURGE_COUNT"] = "500"
	f.env["BD_PURGE_STATE"] = filepath.Join(t.TempDir(), "purge-calls")
	f.env["BD_PURGE_MORE_BATCHES"] = "2"
	f.runReaper(t)

	if got := strings.Count(f.read(t, f.bdLog), "args=purge --wisps-plane"); got != 3 {
		t.Fatalf("purge ran %d batch(es), want 3 (two reported more, the third did not):\n%s", got, f.read(t, f.bdLog))
	}
	if !strings.Contains(f.read(t, f.gcLog), "purged:1500") {
		t.Fatalf("summary did not add every batch:\n%s", f.read(t, f.gcLog))
	}
	if _, declared := f.outcome(t); declared {
		t.Fatalf("a drained backlog must not declare a skip:\n%s", f.read(t, f.outcomeFile))
	}
}

func TestReaperStopsPurgingAtItsBudgetAndDeclaresTheBacklog(t *testing.T) {
	f := newScopeFixture(t, "")
	f.env["BD_PURGE_COUNT"] = "500"
	f.env["BD_PURGE_STATE"] = filepath.Join(t.TempDir(), "purge-calls")
	f.env["BD_PURGE_MORE_BATCHES"] = "99"
	f.env["GC_REAPER_PURGE_BUDGET_SECS"] = "0"
	f.runReaper(t)

	if got := strings.Count(f.read(t, f.bdLog), "args=purge --wisps-plane"); got != 1 {
		t.Fatalf("purge ran %d batch(es) with no budget left, want 1:\n%s", got, f.read(t, f.bdLog))
	}
	out, ok := f.outcome(t)
	if !ok || !out.hasScope("city", "purge backlog remains after this run's purge budget") {
		t.Fatalf("outcome = %+v (declared %v), want the remaining purge backlog declared", out, ok)
	}
	if strings.Contains(f.read(t, f.gcLog), "ESCALATION") {
		t.Fatalf("a purge backlog is not an anomaly:\n%s", f.read(t, f.gcLog))
	}
}

// writeChildAwareBdStub installs a bd double that, like real bd, refuses a
// bare `close` of a bead that still has open children (BD_CHILDREN="p:c ...",
// open until closed), rejects every close of an id in BD_REJECT_CLOSE (a
// bead re-claimed since selection), and records every close in order. A --force close of a
// bead with an open child is logged as FORCED-WITH-OPEN-CHILD so tests can
// assert the reaper never does that.
func writeChildAwareBdStub(t *testing.T, binDir string) (closedLog string) {
	t.Helper()
	closedLog = filepath.Join(t.TempDir(), "closed.log")
	writeExecutable(t, filepath.Join(binDir, "bd"), `#!/bin/sh
printf 'scope=%s args=%s\n' "${GC_FAKE_SCOPE:-}" "$*" >> "${BD_CALL_LOG:-/dev/null}"
case "$1" in
  purge) printf '{"purged_count":0,"has_more":false}\n'; exit 0 ;;
  prune) printf '{"pruned_count":0}\n'; exit 0 ;;
  backup) printf '%s\n' "$BD_BACKUP_STATUS_JSON"; exit 0 ;;
  close) ;;
  *) exit 0 ;;
esac
shift
force=""
ids=""
while [ $# -gt 0 ]; do
  case "$1" in
    --force) force=1 ;;
    --reason) shift ;;
    -*) ;;
    *) ids="$ids $1" ;;
  esac
  shift
done
sep=""
printf '['
for id in $ids; do
  open_child=""
  for pair in ${BD_CHILDREN:-}; do
    parent="${pair%%:*}"
    child="${pair#*:}"
    if [ "$parent" = "$id" ] && ! grep -qx "$child" "`+closedLog+`" 2>/dev/null; then
      open_child="$child"
    fi
  done
  case " ${BD_REJECT_CLOSE:-} " in
    *" $id "*)
      printf 'cannot close %s: claimed by another actor since it was selected\n' "$id" >&2
      continue
      ;;
  esac
  if [ -n "$open_child" ] && [ -z "$force" ]; then
    printf 'cannot close %s: 1 open child issue(s); close children first or use --force to override\n' "$id" >&2
    continue
  fi
  if [ -n "$open_child" ]; then
    printf 'FORCED-WITH-OPEN-CHILD %s\n' "$id" >> "`+closedLog+`.violations"
  fi
  printf '%s\n' "$id" >> "`+closedLog+`"
  printf '%s{"id":"%s"}' "$sep" "$id"
  sep=","
done
printf ']\n'
exit 0
`)
	return closedLog
}

// TestReaperClosesAnOrphanedWispSubtreeLeafFirst is the root closed -> mid
// open -> leaf open chain: bd refuses to close mid while leaf is open, so the
// subtree must be closed deepest-first. An assigned node is closed with
// --force only once its own children are closed.
func TestReaperClosesAnOrphanedWispSubtreeLeafFirst(t *testing.T) {
	f := newScopeFixture(t, `
  *"SELECT COUNT(*) FROM"*"wisps"*"issue_type NOT IN ('message')"*"created_at <"*)
    printf 'COUNT(*)\n4\n'
    ;;
  *"reap_roots"*)
    printf 'id,owner_id,depth,state,mode\n'
    printf 'w-mid,,0,ok,force\n'
    printf 'w-leaf,w-mid,1,ok,bare\n'
    printf 'w-leaf2,w-mid,1,ok,bare\n'
    printf 'w-grandleaf,w-leaf,2,ok,bare\n'
    ;;`)
	closed := writeChildAwareBdStub(t, f.binDir)
	f.env["BD_CHILDREN"] = "w-mid:w-leaf w-mid:w-leaf2 w-leaf:w-grandleaf"
	f.runReaper(t)

	got := strings.Fields(f.read(t, closed))
	want := []string{"w-grandleaf", "w-leaf", "w-leaf2", "w-mid"}
	if len(got) != 4 || got[0] != "w-grandleaf" || got[3] != "w-mid" {
		t.Fatalf("close order = %v, want deepest first ending with the subtree root (%v)\ngc log:\n%s\nbd log:\n%s", got, want, f.read(t, f.gcLog), f.read(t, f.bdLog))
	}
	if v := f.read(t, closed+".violations"); v != "" {
		t.Fatalf("reaper force-closed a bead that still had an open child:\n%s", v)
	}
	gcLog := f.read(t, f.gcLog)
	if strings.Contains(gcLog, "ESCALATION") || !strings.Contains(gcLog, "closed_wisps:4") {
		t.Fatalf("reaper did not close the whole subtree cleanly:\n%s", gcLog)
	}
	if !strings.Contains(f.read(t, f.bdLog), "args=close --force --reason stale wisp whose owning parent or root is closed, auto-closed by reaper --json -- w-mid\n") {
		t.Fatalf("the assigned subtree root was not force-closed after its children:\n%s", f.read(t, f.bdLog))
	}
}

// A subtree node with a descendant the reaper must not close (too young, not
// a wisp, or in a status the reaper leaves alone) keeps its whole ancestry
// open, without escalating: nothing is ever closed over a live child.
func TestReaperKeepsAncestorsOfALiveDescendantOpen(t *testing.T) {
	f := newScopeFixture(t, `
  *"SELECT COUNT(*) FROM"*"wisps"*"issue_type NOT IN ('message')"*"created_at <"*)
    printf 'COUNT(*)\n4\n'
    ;;
  *"reap_roots"*)
    printf 'id,owner_id,depth,state,mode\n'
    printf 'w-mid,,0,ok,bare\n'
    printf 'w-leaf,w-mid,1,ok,bare\n'
    printf 'w-young,w-leaf,2,keep,bare\n'
    printf 'w-other,,0,ok,bare\n'
    ;;`)
	closed := writeChildAwareBdStub(t, f.binDir)
	f.env["BD_CHILDREN"] = "w-mid:w-leaf w-leaf:w-young"
	// Two runs: the held subtree is reported every run (summary count and
	// outcome scope), never closed, and never escalated.
	for run := 1; run <= 2; run++ {
		for _, path := range []string{f.outcomeFile, closed} {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		f.runReaper(t)

		got := strings.Fields(f.read(t, closed))
		if len(got) != 1 || got[0] != "w-other" {
			t.Fatalf("run %d: closed = %v, want only the unrelated w-other (w-mid and w-leaf sit over a live wisp)", run, got)
		}
		gcLog := f.read(t, f.gcLog)
		if strings.Contains(gcLog, "ESCALATION") {
			t.Fatalf("run %d: holding a subtree over a live wisp is not an anomaly:\n%s", run, gcLog)
		}
		if strings.Count(gcLog, "held_wisps:2") != run {
			t.Fatalf("run %d: summary does not report held_wisps:2 on every run:\n%s", run, gcLog)
		}
		out, ok := f.outcome(t)
		if !ok || !out.hasScope("city", "2 stale wisp(s) held open under a live descendant") {
			t.Fatalf("run %d: outcome = %+v (declared %v), want the held subtree named", run, out, ok)
		}
	}
}

// TestReaperNeverClosesAnOwnerOverARejectedChildClose covers a close bd
// rejects at run time (the leaf was re-claimed after selection): the leaf
// stays open, so its owner -- even an assigned one that would go out with
// --force -- must not be closed this run.
func TestReaperNeverClosesAnOwnerOverARejectedChildClose(t *testing.T) {
	f := newScopeFixture(t, `
  *"SELECT COUNT(*) FROM"*"wisps"*"issue_type NOT IN ('message')"*"created_at <"*)
    printf 'COUNT(*)\n3\n'
    ;;
  *"reap_roots"*)
    printf 'id,owner_id,depth,state,mode\n'
    printf 'w-mid,,0,ok,force\n'
    printf 'w-leaf,w-mid,1,ok,bare\n'
    printf 'w-other,,0,ok,bare\n'
    ;;`)
	closed := writeChildAwareBdStub(t, f.binDir)
	f.env["BD_CHILDREN"] = "w-mid:w-leaf"
	f.env["BD_REJECT_CLOSE"] = "w-leaf"
	f.runReaper(t)

	got := strings.Fields(f.read(t, closed))
	if len(got) != 1 || got[0] != "w-other" {
		t.Fatalf("closed = %v, want only w-other: w-mid's child w-leaf is still open", got)
	}
	if v := f.read(t, closed+".violations"); v != "" {
		t.Fatalf("reaper force-closed a bead over its open child:\n%s", v)
	}
	if slices.Contains(loggedCloseIDs(f.read(t, f.bdLog)), "w-mid") {
		t.Fatalf("reaper tried to close w-mid after its child's close failed:\n%s", f.read(t, f.bdLog))
	}
	if !strings.Contains(f.read(t, f.gcLog), "w-leaf") {
		t.Fatalf("the rejected close was not reported:\n%s", f.read(t, f.gcLog))
	}
}

// TestReaperDryRunPreviewsTheSessionPrune: without --force bd prune refuses
// (exit 1, "would prune N"), so a dry run must ask for bd's --dry-run preview
// and report its count, not escalate.
func TestReaperDryRunPreviewsTheSessionPrune(t *testing.T) {
	f := sessionPruneFixture(t, "")
	f.env["GC_REAPER_DRY_RUN"] = "1"
	writeExecutable(t, filepath.Join(f.binDir, "bd"), `#!/bin/sh
printf 'args=%s\n' "$*" >> "${BD_CALL_LOG:-/dev/null}"
case "$1" in
  purge) printf '{"dry_run":true,"purge_count":0}\n' ;;
  backup) printf '%s\n' "$BD_BACKUP_STATUS_JSON" ;;
  prune)
    case " $* " in
      *" --dry-run "*) printf '{"dry_run":true,"prune_count":3}\n' ;;
      *" --force "*) printf '{"pruned_count":3}\n' ;;
      *) printf '{"error":"would prune 3 bead(s)"}\n'; exit 1 ;;
    esac
    ;;
esac
exit 0
`)
	f.runReaper(t)

	bdLog := f.read(t, f.bdLog)
	if !strings.Contains(bdLog, "args=prune --pattern gm-* --older-than 720h --dry-run --json") || strings.Contains(bdLog, "--force") {
		t.Fatalf("dry run did not preview the prune with --dry-run:\n%s", bdLog)
	}
	gcLog := f.read(t, f.gcLog)
	if strings.Contains(gcLog, "ESCALATION") {
		t.Fatalf("a dry-run prune preview must not escalate:\n%s", gcLog)
	}
	if !strings.Contains(gcLog, "sessions-pruned:3") {
		t.Fatalf("dry-run summary did not report bd's preview count:\n%s", gcLog)
	}
}

func TestReaperRunBudgetDeclaresPartialAndCarriesWorkForward(t *testing.T) {
	f := newScopeFixture(t, "")
	f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api","hq":false}]}`
	f.env["FAKE_SCOPE_DBS"] = "rig:api=apidb"
	f.env["GC_REAPER_RUN_BUDGET_SECS"] = "0"
	f.runReaper(t)

	if strings.Contains(f.read(t, f.gcLog), "--rig api purge") {
		t.Fatalf("a spent run budget must not start new work:\n%s", f.read(t, f.gcLog))
	}
	// Nothing was reaped at all, so the run is "skipped"; each scope it did
	// not reach is named and picked up by the next run.
	out, ok := f.outcome(t)
	if !ok || out.Outcome != "skipped" || !out.hasScope("rig:api", "run budget exhausted before this scope") {
		t.Fatalf("outcome = %+v (declared %v), want skipped carrying the rig to the next run", out, ok)
	}
	if gcLog := f.read(t, f.gcLog); !strings.Contains(gcLog, "budget_skipped:") || !strings.Contains(gcLog, "rig:api@all") {
		t.Fatalf("summary does not name the scope the budget skipped whole:\n%s", gcLog)
	}
	if strings.Contains(f.read(t, f.gcLog), "ESCALATION") {
		t.Fatalf("a spent run budget is not an anomaly:\n%s", f.read(t, f.gcLog))
	}
}

func TestReaperRecordsFailedSessionPruneAsAnAnomaly(t *testing.T) {
	f := sessionPruneFixture(t, "")
	writeExecutable(t, filepath.Join(f.binDir, "bd"), `#!/bin/sh
printf 'args=%s\n' "$*" >> "${BD_CALL_LOG:-/dev/null}"
case "$1" in
  purge) printf '{"purged_count":0,"has_more":false}\n' ;;
  backup) printf '%s\n' "$BD_BACKUP_STATUS_JSON" ;;
  prune) printf 'Error: prune failed: database is locked\n' >&2; exit 1 ;;
esac
exit 0
`)
	f.runReaper(t)

	if gcLog := f.read(t, f.gcLog); !strings.Contains(gcLog, "session bead prune failed (pattern=gm-*)") || !strings.Contains(gcLog, "database is locked") {
		t.Fatalf("a failed bd prune must be escalated with bd's error, not counted as 0:\n%s", gcLog)
	}
}

// TestMaintenanceOrdersSkipStoresThatServeNoSQLQuietly covers bd stores in
// embedded mode (bd init): gc bd serves their verbs, but bd refuses `bd sql`
// there. Such a store is reachable, so the orders must not report it
// unreachable or failed, and a fresh city must not mail an escalation for it
// (ga-ksebj). Neither order can select from it, so it is declared skipped. A
// store bd cannot reach at all is still escalated and failed when it follows
// an SQL-less one.
//
// jsonl-export cannot name such a store's database for the archive, so the
// store is not archived. Its summary and snapshot commit count the store and
// name it, on the first run and on a run with nothing new to commit, so the
// archive never claims coverage it does not have.
func TestMaintenanceOrdersSkipStoresThatServeNoSQLQuietly(t *testing.T) {
	const sqlLessReason = "bead store serves no SQL (bd embedded mode)"
	for _, tc := range []struct {
		name        string
		rigs        string // the rig objects gc rig list prints; none when empty
		sqlLess     string // scopes whose store refuses bd sql
		unreachable string // a scope bd cannot reach
		outcome     string
		summary     string // jsonl-export's summary on both runs
		subject     string // jsonl-export's snapshot commit after its timestamp; no commit when empty
	}{
		{
			name:    "embedded rig beside a server-mode city",
			rigs:    `{"name":"api"}`,
			sqlLess: "rig:api",
			outcome: "partial",
			summary: "jsonl — exported 1/2, records: 0, push: skipped (local-only), not archived (bd embedded mode): rig:api",
			subject: "exported=1/2 records=0, not archived (bd embedded mode): rig:api",
		},
		{
			name:        "embedded rig before an unreachable rig",
			rigs:        `{"name":"a"},{"name":"b"}`,
			sqlLess:     "rig:a",
			unreachable: "rig:b",
			outcome:     "partial",
			summary:     "jsonl — exported 1/3, records: 0, push: skipped (local-only), not archived (bd embedded mode): rig:a, failed: rig:b",
			subject:     "exported=1/3 records=0, not archived (bd embedded mode): rig:a, failed: rig:b",
		},
		{
			name:    "embedded city without rigs",
			sqlLess: "city",
			outcome: "skipped",
			summary: "jsonl — exported 0/1, records: 0, push: skipped, not archived (bd embedded mode): city",
		},
		{
			name:    "embedded city and rig",
			rigs:    `{"name":"api"}`,
			sqlLess: "city rig:api",
			outcome: "skipped",
			summary: "jsonl — exported 0/2, records: 0, push: skipped, not archived (bd embedded mode): city rig:api",
		},
	} {
		for _, script := range []string{"reaper.sh", "jsonl-export.sh"} {
			t.Run(tc.name+"/"+script, func(t *testing.T) {
				f := newScopeFixture(t, "")
				if tc.rigs != "" {
					f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[` + tc.rigs + `]}`
				}
				f.env["FAKE_SQL_UNSUPPORTED_SCOPES"] = tc.sqlLess
				f.env["FAKE_UNREACHABLE_SCOPES"] = tc.unreachable
				archive := filepath.Join(f.cityDir, "archive")
				jsonlScopeEnv(t, f, archive)
				runScript(t, coreScriptPath(script), f.env)

				gcLog := f.read(t, f.gcLog)
				out, ok := f.outcome(t)
				if !ok || out.Outcome != tc.outcome {
					t.Fatalf("outcome = %+v (declared %v), want %s", out, ok, tc.outcome)
				}
				for _, scope := range strings.Fields(tc.sqlLess) {
					if !out.hasScope(scope, sqlLessReason) || strings.Contains(gcLog, scope+": bead store unreachable") {
						t.Fatalf("%s must be skipped as serving no SQL, not as unreachable; outcome %+v:\n%s", scope, out, gcLog)
					}
				}
				if tc.unreachable != "" && !out.hasScope(tc.unreachable, "bead store unreachable") {
					t.Fatalf("outcome = %+v, want %s skipped as unreachable", out, tc.unreachable)
				}

				escalated := strings.Contains(gcLog, "ESCALATION")
				switch script {
				case "reaper.sh":
					if escalated != (tc.unreachable != "") || (escalated && !strings.Contains(gcLog, tc.unreachable+": bead store unreachable through gc bd")) {
						t.Fatalf("escalated = %v, want an escalation only for the unreachable store:\n%s", escalated, gcLog)
					}
					// The session-bead prune counts its candidates in the city
					// store, so an SQL-less city skips it without a query.
					if strings.Contains(" "+tc.sqlLess+" ", " city ") && strings.Contains(gcLog, "session_prune_candidates") {
						t.Fatalf("reaper queried an SQL-less city for session prune candidates:\n%s", gcLog)
					}
				case "jsonl-export.sh":
					if escalated {
						t.Fatalf("jsonl-export escalated:\n%s", gcLog)
					}
					// The second run has nothing new to commit.
					runScript(t, coreScriptPath(script), f.env)
					if got := maintenanceDoneSummaries(f.read(t, f.gcLog)); len(got) != 2 || got[0] != tc.summary || got[1] != tc.summary {
						t.Fatalf("summaries = %q, want %q on both runs", got, tc.summary)
					}
					if tc.subject != "" {
						if subject := runGitOut(t, archive, "log", "-1", "--format=%s"); !strings.HasSuffix(subject, ": "+tc.subject) {
							t.Fatalf("snapshot commit = %q, want it to end %q", subject, tc.subject)
						}
					}
				}
			})
		}
	}
}

// TestJsonlExportHaltNamesScopesItCannotArchive covers a run that halts on a
// spike after it visited an SQL-less scope: the halt summary and the [HALT]
// baseline commit still name the scope the archive does not hold.
func TestJsonlExportHaltNamesScopesItCannotArchive(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	gcLog := filepath.Join(t.TempDir(), "gc.log")
	archiveRepo := filepath.Join(cityDir, "archive")
	initSeedArchive(t, archiveRepo, 100)
	writeMultiRecordDoltStub(t, binDir, 10)
	writeJsonlExportGCStub(t, binDir)
	env := jsonlExportEnv(t, cityDir, binDir, t.TempDir(), archiveRepo, gcLog, filepath.Join(t.TempDir(), "gc-mail.log"))
	// The city store serves no SQL. The rig's store is the archived beads
	// database, whose drop from 100 records to 10 halts the run.
	env["FAKE_SQL_UNSUPPORTED_SCOPES"] = "city"
	env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api"}]}`
	env["FAKE_SCOPE_DBS"] = "rig:api=beads"
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	const gap = ", not archived (bd embedded mode): city"
	gcData, err := os.ReadFile(gcLog)
	if err != nil {
		t.Fatalf("ReadFile(gc log): %v", err)
	}
	if got, want := maintenanceDoneSummaries(string(gcData)), "jsonl — HALTED on spike detection"+gap; len(got) != 1 || got[0] != want {
		t.Fatalf("summaries = %q, want [%q]", got, want)
	}
	subject := runGitOut(t, archiveRepo, "log", "-1", "--format=%s")
	if want := "exported=1/2 records=10 (spike detected; push skipped)" + gap; !strings.HasPrefix(subject, "[HALT]") || !strings.HasSuffix(subject, want) {
		t.Fatalf("HALT baseline commit = %q, want a [HALT] commit ending %q", subject, want)
	}
}

// maintenanceDoneSummaries returns the MAINTENANCE_DONE summaries in a gc call
// log, in order, without the space a scope list leaves at the end.
func maintenanceDoneSummaries(gcLog string) []string {
	var summaries []string
	for _, line := range strings.Split(gcLog, "\n") {
		if _, summary, ok := strings.Cut(line, "MAINTENANCE_DONE: "); ok {
			summaries = append(summaries, strings.TrimSpace(summary))
		}
	}
	return summaries
}

// jsonlScopeExportEntry is one scope's entry in the scope_exports record that
// jsonl-export.sh keeps in its state file for gc doctor's jsonl-archive check.
type jsonlScopeExportEntry struct {
	LastExportAt string `json:"last_export_at,omitempty"`
	TrackedSince string `json:"tracked_since,omitempty"`
}

type jsonlScopeExportRecord struct {
	LastRunAt string                           `json:"last_run_at"`
	Scopes    map[string]jsonlScopeExportEntry `json:"scopes"`
}

// readJSONLExportState decodes a jsonl-export state file: the whole object,
// for unrelated keys, and its scope_exports record (nil when absent).
func readJSONLExportState(t *testing.T, path string) (map[string]any, *jsonlScopeExportRecord) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	var whole map[string]any
	if err := json.Unmarshal(data, &whole); err != nil {
		t.Fatalf("state %s is not a JSON object: %v\n%s", path, err, data)
	}
	var typed struct {
		ScopeExports *jsonlScopeExportRecord `json:"scope_exports"`
	}
	if err := json.Unmarshal(data, &typed); err != nil {
		t.Fatalf("state %s scope_exports is not the typed record: %v\n%s", path, err, data)
	}
	return whole, typed.ScopeExports
}

// requireRecentRun asserts the record's run time is a UTC RFC3339 stamp from
// this test run, not a seeded one.
func requireRecentRun(t *testing.T, rec *jsonlScopeExportRecord) time.Time {
	t.Helper()
	if rec == nil {
		t.Fatal("state has no scope_exports record")
	}
	runAt, err := time.Parse(time.RFC3339, rec.LastRunAt)
	if err != nil || !strings.HasSuffix(rec.LastRunAt, "Z") {
		t.Fatalf("last_run_at = %q, want a UTC RFC3339 stamp (%v)", rec.LastRunAt, err)
	}
	if age := time.Since(runAt); age < -time.Minute || age > time.Hour {
		t.Fatalf("last_run_at = %q is not from this run (age %s)", rec.LastRunAt, age)
	}
	return runAt
}

func writeJSONLExportState(t *testing.T, stateDir, body string) string {
	t.Helper()
	path := filepath.Join(stateDir, "jsonl-export-state.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
	return path
}

const seededStamp = "2020-01-02T03:04:05Z"

// AC-1: every scope that exported records its export time and the run time,
// whether or not its data changed, and unrelated state survives.
func TestJsonlExportRecordsSuccessfulScopeExports(t *testing.T) {
	f := newScopeFixture(t, `
  *"SELECT * FROM "*"hq"*".issues"*)
    printf '{"rows":[{"id":"hq-1","title":"city work","issue_type":"task"}]}\n'
    ;;
  *"SELECT * FROM "*"apidb"*".issues"*)
    printf '{"rows":[{"id":"api-1","title":"rig work","issue_type":"bug"}]}\n'
    ;;`)
	f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api","hq":false}]}`
	f.env["FAKE_SCOPE_DBS"] = "city=hq rig:api=apidb"
	archive := filepath.Join(f.cityDir, "archive")
	jsonlScopeEnv(t, f, archive)
	stateDir := t.TempDir()
	f.env["GC_PACK_STATE_DIR"] = stateDir
	seeded := `{"unrelated_key":"keep me","unrelated_object":{"nested":1},` +
		`"scope_exports":{"last_run_at":"` + seededStamp + `","scopes":{` +
		`"city":{"last_export_at":"` + seededStamp + `"},` +
		`"rig:api":{"tracked_since":"` + seededStamp + `"}}}}`
	statePath := writeJSONLExportState(t, stateDir, seeded)

	for _, run := range []string{"changed data", "unchanged data"} {
		runScript(t, coreScriptPath("jsonl-export.sh"), f.env)
		whole, rec := readJSONLExportState(t, statePath)
		requireRecentRun(t, rec)
		if whole["unrelated_key"] != "keep me" || whole["unrelated_object"] == nil {
			t.Fatalf("%s: unrelated state lost: %v", run, whole)
		}
		for _, scope := range []string{"city", "rig:api"} {
			got := rec.Scopes[scope]
			if got.LastExportAt != rec.LastRunAt || got.TrackedSince != "" {
				t.Fatalf("%s: scope %s = %+v, want last_export_at %s and no tracked_since", run, scope, got, rec.LastRunAt)
			}
		}
		if len(rec.Scopes) != 2 {
			t.Fatalf("%s: scopes = %v, want exactly city and rig:api", run, rec.Scopes)
		}
		if _, backup := readJSONLExportState(t, statePath+".bak"); backup == nil || backup.LastRunAt != rec.LastRunAt {
			t.Fatalf("%s: backup state record = %+v, want it to match the primary", run, backup)
		}
		// Age the record again so the unchanged-data run must advance it.
		_ = os.Remove(statePath + ".bak")
		writeJSONLExportState(t, stateDir, seeded)
	}
	if out := runGitOut(t, archive, "status", "--short"); strings.TrimSpace(out) != "" {
		t.Fatalf("archive left dirty:\n%s", out)
	}
}

// AC-1: the scope whose spike halts the run was archived by the HALT baseline
// commit, so it counts as exported.
func TestJsonlExportRecordsHaltScopeExport(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	archiveRepo := filepath.Join(cityDir, "archive")
	initSeedArchive(t, archiveRepo, 100)
	writeMultiRecordDoltStub(t, binDir, 10)
	writeJsonlExportGCStub(t, binDir)
	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, filepath.Join(t.TempDir(), "gc.log"), filepath.Join(t.TempDir(), "gc-mail.log"))
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	if subject := runGitOut(t, archiveRepo, "log", "-1", "--format=%s"); !strings.HasPrefix(subject, "[HALT]") {
		t.Fatalf("expected a HALT baseline commit, got %q", subject)
	}
	_, rec := readJSONLExportState(t, filepath.Join(stateDir, "jsonl-export-state.json"))
	requireRecentRun(t, rec)
	if got := rec.Scopes["city"]; got.LastExportAt != rec.LastRunAt {
		t.Fatalf("HALT scope city = %+v, want last_export_at %s", got, rec.LastRunAt)
	}
}

// AC-2: a scope that is unreachable or fails to export keeps its last
// successful export time, or starts being tracked when it has none, and a
// later successful export replaces the tracking with an export time.
func TestJsonlExportTracksFailingScopes(t *testing.T) {
	f := newScopeFixture(t, `
  *"SELECT * FROM "*"hq"*".issues"*)
    printf '{"rows":[{"id":"hq-1","title":"city work","issue_type":"task"}]}\n'
    ;;
  *"SELECT * FROM "*"webdb"*".issues"*)
    if [ -n "${FAKE_WEB_EXPORT_BROKEN:-}" ]; then printf 'not json\n'; else printf '{"rows":[{"id":"web-1","title":"web work","issue_type":"task"}]}\n'; fi
    ;;
  *"SELECT * FROM "*".issues"*)
    printf '{"rows":[{"id":"rig-1","title":"rig work","issue_type":"task"}]}\n'
    ;;`)
	f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api","hq":false},{"name":"web","hq":false},{"name":"fresh","hq":false},{"name":"old","hq":false}]}`
	f.env["FAKE_SCOPE_DBS"] = "city=hq rig:api=apidb rig:web=webdb rig:fresh=freshdb rig:old=olddb"
	f.env["FAKE_UNREACHABLE_SCOPES"] = "rig:api rig:fresh rig:old"
	f.env["FAKE_WEB_EXPORT_BROKEN"] = "1"
	archive := filepath.Join(f.cityDir, "archive")
	jsonlScopeEnv(t, f, archive)
	stateDir := t.TempDir()
	f.env["GC_PACK_STATE_DIR"] = stateDir
	const trackedStamp = "2020-02-03T04:05:06Z"
	statePath := writeJSONLExportState(t, stateDir, `{"scope_exports":{"last_run_at":"`+seededStamp+`","scopes":{`+
		`"rig:api":{"last_export_at":"`+seededStamp+`"},`+
		`"rig:web":{"tracked_since":"`+trackedStamp+`"},`+
		`"rig:old":{"tracked_since":"`+trackedStamp+`"}}}}`)

	runScript(t, coreScriptPath("jsonl-export.sh"), f.env)
	_, rec := readJSONLExportState(t, statePath)
	requireRecentRun(t, rec)
	for scope, want := range map[string]jsonlScopeExportEntry{
		"city":      {LastExportAt: rec.LastRunAt},
		"rig:api":   {LastExportAt: seededStamp},
		"rig:web":   {TrackedSince: trackedStamp},
		"rig:old":   {TrackedSince: trackedStamp},
		"rig:fresh": {TrackedSince: rec.LastRunAt},
	} {
		if got := rec.Scopes[scope]; got != want {
			t.Fatalf("failing run: scope %s = %+v, want %+v (all: %v)", scope, got, want, rec.Scopes)
		}
	}

	delete(f.env, "FAKE_UNREACHABLE_SCOPES")
	delete(f.env, "FAKE_WEB_EXPORT_BROKEN")
	runScript(t, coreScriptPath("jsonl-export.sh"), f.env)
	_, rec = readJSONLExportState(t, statePath)
	requireRecentRun(t, rec)
	for _, scope := range []string{"city", "rig:api", "rig:web", "rig:fresh", "rig:old"} {
		if got := rec.Scopes[scope]; got != (jsonlScopeExportEntry{LastExportAt: rec.LastRunAt}) {
			t.Fatalf("recovered run: scope %s = %+v, want only last_export_at %s", scope, got, rec.LastRunAt)
		}
	}
}

// A scope_exports value that is present but not the record's shape, null and
// false included, is reported and left exactly as it was, so gc doctor still
// sees the corrupt evidence instead of a fresh record that restarts every
// scope's tracking. Only an absent key starts a new record. The export itself
// still succeeds.
func TestJsonlExportLeavesMalformedScopeExportsUntouched(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"null record", `null`},
		{"false record", `false`},
		{"string record", `"yesterday"`},
		{"null scopes", `{"last_run_at":"` + seededStamp + `","scopes":null}`},
		{"false scopes", `{"last_run_at":"` + seededStamp + `","scopes":false}`},
		{"array scopes", `{"last_run_at":"` + seededStamp + `","scopes":[]}`},
		{"missing scopes", `{"last_run_at":"` + seededStamp + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newScopeFixture(t, `
  *"SELECT * FROM "*"hq"*".issues"*)
    printf '{"rows":[{"id":"hq-1","title":"city work","issue_type":"task"}]}\n'
    ;;`)
			f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[]}`
			f.env["FAKE_SCOPE_DBS"] = "city=hq"
			jsonlScopeEnv(t, f, filepath.Join(f.cityDir, "archive"))
			stateDir := t.TempDir()
			f.env["GC_PACK_STATE_DIR"] = stateDir
			statePath := writeJSONLExportState(t, stateDir, `{"unrelated_key":"keep me","scope_exports":`+tc.value+`}`)

			out, err := runScriptResult(t, coreScriptPath("jsonl-export.sh"), f.env)
			if err != nil {
				t.Fatalf("run err = %v, want the export to succeed; output:\n%s", err, out)
			}
			for _, diagnostic := range []string{
				"scope_exports must be an object whose scopes is an object",
				"recording scope export results failed; scope_exports left unchanged",
			} {
				if !strings.Contains(string(out), diagnostic) {
					t.Fatalf("output lacks %q:\n%s", diagnostic, out)
				}
			}

			data, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatalf("ReadFile(%s): %v", statePath, err)
			}
			var whole map[string]any
			if err := json.Unmarshal(data, &whole); err != nil {
				t.Fatalf("state is not a JSON object: %v\n%s", err, data)
			}
			var want any
			if err := json.Unmarshal([]byte(tc.value), &want); err != nil {
				t.Fatalf("seeded value %s: %v", tc.value, err)
			}
			got, present := whole["scope_exports"]
			if !present || !reflect.DeepEqual(got, want) {
				t.Fatalf("scope_exports = %#v (present %v), want the seeded %s untouched; state:\n%s", got, present, tc.value, data)
			}
			if whole["unrelated_key"] != "keep me" {
				t.Fatalf("unrelated state lost: %s", data)
			}
		})
	}
}

// AC-3: scopes with nothing of their own to export — removed or suspended
// rigs, non-bd stores, stores that serve no SQL, and a database an earlier
// scope already exported — leave the record, while an unread rig list or a
// HALT keeps the entries of scopes the run could not account for.
func TestJsonlExportDropsScopesWithNothingToTrack(t *testing.T) {
	f := newScopeFixture(t, `
  *"SELECT * FROM "*".issues"*)
    printf '{"rows":[{"id":"x-1","title":"work","issue_type":"task"}]}\n'
    ;;`)
	f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"keep","hq":false},{"name":"paused","hq":false,"suspended":true},` +
		`{"name":"notbd","hq":false},{"name":"dup","hq":false},{"name":"embedded","hq":false}]}`
	f.env["FAKE_SCOPE_DBS"] = "city=hq rig:keep=keepdb rig:dup=hq"
	f.env["FAKE_NOT_BD_SCOPES"] = "rig:notbd"
	f.env["FAKE_SQL_UNSUPPORTED_SCOPES"] = "rig:embedded"
	archive := filepath.Join(f.cityDir, "archive")
	jsonlScopeEnv(t, f, archive)
	stateDir := t.TempDir()
	f.env["GC_PACK_STATE_DIR"] = stateDir
	entry := `{"last_export_at":"` + seededStamp + `"}`
	statePath := writeJSONLExportState(t, stateDir, `{"scope_exports":{"last_run_at":"`+seededStamp+`","scopes":{`+
		`"rig:keep":`+entry+`,"rig:gone":`+entry+`,"rig:paused":`+entry+`,"rig:notbd":`+entry+`,`+
		`"rig:dup":`+entry+`,"rig:embedded":`+entry+`}}}`)

	runScript(t, coreScriptPath("jsonl-export.sh"), f.env)
	_, rec := readJSONLExportState(t, statePath)
	requireRecentRun(t, rec)
	want := jsonlScopeExportEntry{LastExportAt: rec.LastRunAt}
	if len(rec.Scopes) != 2 || rec.Scopes["city"] != want || rec.Scopes["rig:keep"] != want {
		t.Fatalf("scopes = %v, want only city and rig:keep exported at %s", rec.Scopes, rec.LastRunAt)
	}

	// An unread rig list says nothing about rigs: their entries stay.
	f.env["FAKE_RIG_LIST_FAIL"] = "1"
	writeJSONLExportState(t, stateDir, `{"scope_exports":{"last_run_at":"`+seededStamp+`","scopes":{`+
		`"rig:keep":`+entry+`,"rig:gone":`+entry+`}}}`)
	runScript(t, coreScriptPath("jsonl-export.sh"), f.env)
	_, rec = readJSONLExportState(t, statePath)
	requireRecentRun(t, rec)
	seeded := jsonlScopeExportEntry{LastExportAt: seededStamp}
	if len(rec.Scopes) != 3 || rec.Scopes["city"].LastExportAt != rec.LastRunAt || rec.Scopes["rig:keep"] != seeded || rec.Scopes["rig:gone"] != seeded {
		t.Fatalf("rig list unread: scopes = %v, want city exported and rig entries unchanged", rec.Scopes)
	}
}

// AC-3: a HALT stops the scope loop, so the scopes after the spike were never
// visited: an existing entry stays as it was and no entry is invented.
func TestJsonlExportHaltKeepsUnvisitedScopes(t *testing.T) {
	cityDir := t.TempDir()
	binDir := t.TempDir()
	stateDir := t.TempDir()
	archiveRepo := filepath.Join(cityDir, "archive")
	initSeedArchive(t, archiveRepo, 100)
	writeMultiRecordDoltStub(t, binDir, 10)
	writeJsonlExportGCStub(t, binDir)
	env := jsonlExportEnv(t, cityDir, binDir, stateDir, archiveRepo, filepath.Join(t.TempDir(), "gc.log"), filepath.Join(t.TempDir(), "gc-mail.log"))
	env["FAKE_RIG_LIST_JSON"] = `{"rigs":[{"name":"api"},{"name":"fresh"}]}`
	env["FAKE_SCOPE_DBS"] = "rig:api=apidb rig:fresh=freshdb"
	statePath := writeJSONLExportState(t, stateDir, `{"scope_exports":{"last_run_at":"`+seededStamp+`","scopes":{`+
		`"rig:api":{"tracked_since":"`+seededStamp+`"}}}}`)
	runScript(t, coreScriptPath("jsonl-export.sh"), env)

	if subject := runGitOut(t, archiveRepo, "log", "-1", "--format=%s"); !strings.HasPrefix(subject, "[HALT]") {
		t.Fatalf("expected the city spike to HALT the run, got %q", subject)
	}
	_, rec := readJSONLExportState(t, statePath)
	requireRecentRun(t, rec)
	if len(rec.Scopes) != 2 || rec.Scopes["city"].LastExportAt != rec.LastRunAt ||
		rec.Scopes["rig:api"] != (jsonlScopeExportEntry{TrackedSince: seededStamp}) {
		t.Fatalf("scopes = %v, want city exported, rig:api unchanged and no rig:fresh entry", rec.Scopes)
	}
}

// AC-7: when the archive cannot stage or commit the run's exports, nothing
// reached the archive, so the run records no export: the scope_exports record
// stays exactly as it was, and the run still fails with its usual diagnostic.
func TestJsonlExportRecordsNothingWhenArchiveWriteFails(t *testing.T) {
	agedState := `{"scope_exports":{"last_run_at":"` + seededStamp + `","scopes":{"city":{"last_export_at":"` + seededStamp + `"}}}}`
	requireUnrecorded := func(t *testing.T, statePath string, out []byte, runErr error, diagnostic, archive, prevHead string) {
		t.Helper()
		if runErr == nil || !strings.Contains(string(out), diagnostic) {
			t.Fatalf("run err = %v, want a failed run reporting %q; output:\n%s", runErr, diagnostic, out)
		}
		if head := strings.TrimSpace(runGitOut(t, archive, "rev-parse", "HEAD")); head != prevHead {
			t.Fatalf("HEAD = %s, want unchanged %s", head, prevHead)
		}
		_, rec := readJSONLExportState(t, statePath)
		if rec == nil || rec.LastRunAt != seededStamp || len(rec.Scopes) != 1 || rec.Scopes["city"] != (jsonlScopeExportEntry{LastExportAt: seededStamp}) {
			t.Fatalf("scope_exports = %+v, want the seeded record unchanged", rec)
		}
	}

	for _, tc := range []struct{ failing, diagnostic string }{
		{"add", "staging archive outputs failed"},
		{"commit", "archive snapshot commit failed"},
	} {
		t.Run("normal "+tc.failing, func(t *testing.T) {
			f := newScopeFixture(t, `
  *"SELECT * FROM "*"hq"*".issues"*)
    printf '{"rows":[{"id":"hq-1","title":"city work","issue_type":"task"}%s]}\n' "${FAKE_EXTRA_ROW:-}"
    ;;`)
			f.env["FAKE_RIG_LIST_JSON"] = `{"rigs":[]}`
			f.env["FAKE_SCOPE_DBS"] = "city=hq"
			archive := filepath.Join(f.cityDir, "archive")
			jsonlScopeEnv(t, f, archive)
			stateDir := t.TempDir()
			f.env["GC_PACK_STATE_DIR"] = stateDir
			statePath := filepath.Join(stateDir, "jsonl-export-state.json")

			// A successful run records, so the failing run below has a record
			// it must leave alone.
			runScript(t, coreScriptPath("jsonl-export.sh"), f.env)
			_, rec := readJSONLExportState(t, statePath)
			requireRecentRun(t, rec)
			writeJSONLExportState(t, stateDir, agedState)
			prevHead := strings.TrimSpace(runGitOut(t, archive, "rev-parse", "HEAD"))

			f.env["FAKE_EXTRA_ROW"] = `,{"id":"hq-2","title":"more work","issue_type":"task"}`
			writeGitSubcommandFailureStub(t, f.binDir, lookPathGit(t), tc.failing)
			out, runErr := runScriptResult(t, coreScriptPath("jsonl-export.sh"), f.env)
			requireUnrecorded(t, statePath, out, runErr, tc.diagnostic, archive, prevHead)
		})
	}

	t.Run("HALT commit", func(t *testing.T) {
		cityDir := t.TempDir()
		binDir := t.TempDir()
		stateDir := t.TempDir()
		archive := filepath.Join(cityDir, "archive")
		prevHead := initSeedArchive(t, archive, 100)
		writeMultiRecordDoltStub(t, binDir, 10)
		writeJsonlExportGCStub(t, binDir)
		writeGitSubcommandFailureStub(t, binDir, lookPathGit(t), "commit")
		env := jsonlExportEnv(t, cityDir, binDir, stateDir, archive, filepath.Join(t.TempDir(), "gc.log"), filepath.Join(t.TempDir(), "gc-mail.log"))
		statePath := writeJSONLExportState(t, stateDir, agedState)

		out, runErr := runScriptResult(t, coreScriptPath("jsonl-export.sh"), env)
		requireUnrecorded(t, statePath, out, runErr, "HALT baseline commit failed", archive, prevHead)
	})
}
