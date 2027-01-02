//go:build unix

package dolt_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/orders"
)

func runDogScriptCommand(t *testing.T, scriptName, binDir, cityPath, dataDir string, extraEnv ...string) (string, error) {
	t.Helper()
	root := repoRoot(t)
	cmd := exec.Command("bash", filepath.Join(root, "assets", "scripts", scriptName))
	cmd.Env = append(filteredEnv(
		"PATH",
		"GC_CITY_PATH",
		"GC_PACK_DIR",
		"GC_DOLT_DATA_DIR",
		"GC_DOLT_PORT",
		"GC_DOLT_HOST",
		"GC_DOLT_USER",
		"GC_DOLT_PASSWORD",
		"GC_BACKUP_DATABASES",
		"GC_BACKUP_OFFSITE_PATH",
		"GC_BACKUP_OFFSITE_TIMEOUT",
		"GC_BACKUP_ARTIFACT_DIR",
		"GC_PHANTOM_DATA_DIR",
		"GC_ESCALATE_SCRIPT",
		"GC_ESCALATE_SEARCH_PACKS",
		"GC_ESCALATION_RECIPIENT",
		"GC_SYSTEM_PACKS_DIR",
		"DOLT_ESCALATE_SCRIPT",
		"GC_MAINTENANCE_DONE_TARGET",
	),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		"GC_DOLT_PORT=3307",
		"GC_DOLT_HOST=127.0.0.1",
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func runDogScript(t *testing.T, scriptName, binDir, cityPath, dataDir string, extraEnv ...string) string {
	t.Helper()
	out, err := runDogScriptCommand(t, scriptName, binDir, cityPath, dataDir, extraEnv...)
	if err != nil {
		t.Fatalf("%s failed: %v\n%s", scriptName, err, out)
	}
	return out
}

func writeDogFakeGC(t *testing.T, binDir string) string {
	t.Helper()
	logPath := filepath.Join(binDir, "gc.log")
	writeExecutable(t, filepath.Join(binDir, "gc"), fmt.Sprintf(`#!/bin/sh
printf 'gc %s\n' "$*" >> %s
exit 0
`, "%s", shellQuote(logPath)))
	return logPath
}

func TestDogExecScriptsAreBashSyntaxValid(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skipf("bash not found: %v", err)
	}
	root := repoRoot(t)
	for _, scriptName := range []string{
		"_notify.sh",
		"mol-dog-backup.sh",
		"mol-dog-doctor.sh",
		"mol-dog-phantom-db.sh",
	} {
		t.Run(scriptName, func(t *testing.T) {
			cmd := exec.Command("bash", "-n", filepath.Join(root, "assets", "scripts", scriptName))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("bash -n failed: %v\n%s", err, out)
			}
		})
	}
	commandScripts, err := filepath.Glob(filepath.Join(root, "commands", "*", "run.sh"))
	if err != nil {
		t.Fatalf("glob command scripts: %v", err)
	}
	for _, scriptPath := range commandScripts {
		name := strings.TrimPrefix(scriptPath, root+string(os.PathSeparator))
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("bash", "-n", scriptPath)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("bash -n failed: %v\n%s", err, out)
			}
		})
	}
}

type compactScriptFixture struct {
	root          string
	cityPath      string
	dataDir       string
	binDir        string
	doltLog       string
	gcLog         string
	mailFailFile  string
	stateFile     string
	hashStateFile string
	// tagStateFile holds the fake gc-compact-base tag hash. Fixtures start
	// with the watermark at rootcommit (a database this compactor already
	// owns), so pre-#5958 flatten scenarios keep their full-flatten shape;
	// watermark tests truncate or rewrite it.
	tagStateFile string
	// liveFaultDir holds the fake dolt's live-database fault controls; see
	// writeCompactFakeDolt and compact_live_database_test.go.
	liveFaultDir string
	port         int
}

const compactScriptTestParallelism = 8

// compactScriptTestSlots bounds real shell fan-out on high-core test hosts.
var compactScriptTestSlots = make(chan struct{}, compactScriptTestParallelism)

// compactScriptCallTimeoutSecs and compactScriptPushTimeoutSecs bound each
// individual `dolt` subprocess invocation the script under test makes
// (dolt_query's run_bounded wrapper in run.sh). The mocked dolt commands in
// this fixture are trivial shell scripts that answer instantly on an idle
// host, but under full-suite parallel load (LOCAL_TEST_JOBS=14: many
// concurrent go test binaries competing for CPU) fork/exec scheduling
// delays alone can stretch a single subprocess invocation past a few
// seconds even though the mock itself does no real work. A 5s budget was
// observed losing/killing mocked HEAD and table-value-hash probes under
// that load (ga-ssif8u), hard-blocking auto-clear and failing
// TestCompactScriptAutoClearsRaceClassQuarantineWhenDriftConfinedToKnownTables
// and TestCompactScriptSkipFetchPerDBList even though the underlying script
// logic was correct. Match the budget compact_real_dolt_test.go already
// uses for the same env vars against a real (slower) dolt server.
const (
	compactScriptCallTimeoutSecs = 20
	compactScriptPushTimeoutSecs = 20
)

// TestCompactScriptFixtureTimeoutsAccommodateLoadedHost guards the per-call
// dolt subprocess timeout budget every test in this file runs under. Keep
// the floor at the remediation target, not the old value, so a regression
// back to a tight budget fails this guard instead of only surfacing as
// sporadic, unrelated-looking probe failures under full-suite load.
func TestCompactScriptFixtureTimeoutsAccommodateLoadedHost(t *testing.T) {
	const minLoadedHostBudgetSecs = 20
	if compactScriptCallTimeoutSecs < minLoadedHostBudgetSecs {
		t.Errorf("compactScriptCallTimeoutSecs = %d, want >= %d (loaded-host dolt subprocess budget)",
			compactScriptCallTimeoutSecs, minLoadedHostBudgetSecs)
	}
	if compactScriptPushTimeoutSecs < minLoadedHostBudgetSecs {
		t.Errorf("compactScriptPushTimeoutSecs = %d, want >= %d (loaded-host dolt subprocess budget)",
			compactScriptPushTimeoutSecs, minLoadedHostBudgetSecs)
	}
}

// newCompactScriptFixture runs its hermetic shell scenario in parallel while
// holding one bounded process slot for the lifetime of the test.
func newCompactScriptFixture(t *testing.T) compactScriptFixture {
	t.Helper()
	t.Parallel()
	compactScriptTestSlots <- struct{}{}
	t.Cleanup(func() {
		<-compactScriptTestSlots
	})

	root := repoRoot(t)
	port, cleanup := startReachableTCPListener(t)
	t.Cleanup(cleanup)

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, ".beads", "dolt")
	if err := os.MkdirAll(filepath.Join(dataDir, "beads", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir dolt db: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o755); err != nil {
		t.Fatalf("mkdir city beads dir: %v", err)
	}
	writeManagedRuntimeStateForScriptWithPID(t, cityPath, port, os.Getpid())

	binDir := t.TempDir()
	gcLog, mailFailFile := writeCompactFakeGC(t, binDir)
	doltLog := writeCompactFakeDolt(t, binDir)
	writeCompactFakeDf(t, binDir)
	stateFile := filepath.Join(binDir, "head-state")
	if err := os.WriteFile(stateFile, []byte("headcommit\n"), 0o644); err != nil {
		t.Fatalf("write fake dolt state: %v", err)
	}
	hashStateFile := filepath.Join(binDir, "hash-state")
	if err := os.WriteFile(hashStateFile, []byte("hash-before\n"), 0o644); err != nil {
		t.Fatalf("write fake dolt hash state: %v", err)
	}
	tagStateFile := filepath.Join(binDir, "tag-state")
	if err := os.WriteFile(tagStateFile, []byte("rootcommit\n"), 0o644); err != nil {
		t.Fatalf("write fake dolt tag state: %v", err)
	}
	liveFaultDir := filepath.Join(binDir, "live-faults")
	if err := os.MkdirAll(liveFaultDir, 0o755); err != nil {
		t.Fatalf("mkdir fake dolt live fault dir: %v", err)
	}
	return compactScriptFixture{
		root:          root,
		cityPath:      cityPath,
		dataDir:       dataDir,
		binDir:        binDir,
		doltLog:       doltLog,
		gcLog:         gcLog,
		mailFailFile:  mailFailFile,
		stateFile:     stateFile,
		hashStateFile: hashStateFile,
		tagStateFile:  tagStateFile,
		liveFaultDir:  liveFaultDir,
		port:          port,
	}
}

func (f compactScriptFixture) run(t *testing.T, mode string, extraEnv ...string) (string, error) {
	t.Helper()
	return f.runWithArgs(t, mode, nil, extraEnv...)
}

func (f compactScriptFixture) runWithArgs(t *testing.T, mode string, args []string, extraEnv ...string) (string, error) {
	t.Helper()
	scriptArgs := append([]string{filepath.Join(f.root, "commands", "compact", "run.sh")}, args...)
	cmd := exec.Command("sh", scriptArgs...)
	cmd.Env = append(filteredEnv(
		"PATH",
		"GC_CITY_PATH",
		"GC_PACK_DIR",
		"GC_DOLT_DATA_DIR",
		"GC_DOLT_PORT",
		"GC_DOLT_HOST",
		"GC_DOLT_USER",
		"GC_DOLT_PASSWORD",
		"GC_DOLT_MANAGED_LOCAL",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS",
		"GC_DOLT_COMPACT_CALL_TIMEOUT_SECS",
		"GC_DOLT_COMPACT_PUSH_TIMEOUT_SECS",
		"GC_DOLT_COMPACT_LIVE_PROBE_ATTEMPTS",
		"GC_DOLT_COMPACT_LIVE_PROBE_DELAY_SECS",
		"GC_DOLT_COMPACT_DRY_RUN",
		"GC_DOLT_COMPACT_ONLY_DBS",
		"GC_DOLT_COMPACT_REMOTE",
		"GC_DOLT_COMPACT_BARE_GC",
		"GC_DOLT_COMPACT_ALLOW_FEDERATED",
		"GC_DOLT_COMPACT_SKIP_FETCH",
		"GC_DOLT_COMPACT_SKIP_FETCH_DBS",
		"GC_DOLT_RIG_LIST_TIMEOUT_SECS",
		"GC_DOLT_COMPACT_ALERT_TO",
		"GC_DOLT_CONFIG_FILE",
		"GC_FAKE_DOLT_COMPACT_MODE",
		"GC_FAKE_DOLT_COUNT_FILE",
		"GC_FAKE_DOLT_STATE_FILE",
		"GC_FAKE_DOLT_HASH_STATE_FILE",
		"GC_FAKE_DOLT_TAG_STATE_FILE",
		"GC_FAKE_DOLT_LIVE_FAULT_DIR",
		"GC_FAKE_PENDING_GC_MARKER",
		"GC_FAKE_DOLT_LIVE_SESSIONS",
		"GC_FAKE_DOLT_PROBE_FAIL",
		"GC_PACK_STATE_DIR",
		"GC_CITY_RUNTIME_DIR",
		"GC_DOLT_COMPACT_MIN_FREE_BYTES",
		"GC_FAKE_DF_MODE",
	),
		"PATH="+f.binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+f.cityPath,
		"GC_PACK_DIR="+f.root,
		"GC_DOLT_DATA_DIR="+f.dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", f.port),
		"GC_DOLT_HOST=127.0.0.1",
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
		"GC_DOLT_MANAGED_LOCAL=1",
		fmt.Sprintf("GC_DOLT_COMPACT_CALL_TIMEOUT_SECS=%d", compactScriptCallTimeoutSecs),
		fmt.Sprintf("GC_DOLT_COMPACT_PUSH_TIMEOUT_SECS=%d", compactScriptPushTimeoutSecs),
		// The fake dolt answers instantly, so live-probe retries need no delay.
		"GC_DOLT_COMPACT_LIVE_PROBE_DELAY_SECS=0",
		"GC_FAKE_DOLT_COMPACT_MODE="+mode,
		"GC_FAKE_DOLT_COUNT_FILE="+filepath.Join(f.binDir, "row-count-calls"),
		"GC_FAKE_DOLT_STATE_FILE="+f.stateFile,
		"GC_FAKE_DOLT_HASH_STATE_FILE="+f.hashStateFile,
		"GC_FAKE_DOLT_TAG_STATE_FILE="+f.tagStateFile,
		"GC_FAKE_DOLT_LIVE_FAULT_DIR="+f.liveFaultDir,
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func replaceCompactMarkerCreatedAt(t *testing.T, markerPath, createdAt string) {
	t.Helper()
	replaceCompactMarkerField(t, markerPath, "created_at", createdAt)
}

// replaceCompactMarkerField rewrites the first KEY=VALUE line of a compact
// marker in place, leaving every other line byte-for-byte intact.
func replaceCompactMarkerField(t *testing.T, markerPath, key, value string) {
	t.Helper()
	data, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatalf("read compact marker: %v", err)
	}
	lines := strings.Split(string(data), "\n")
	replaced := false
	for i, line := range lines {
		if strings.HasPrefix(line, key+"=") {
			lines[i] = key + "=" + value
			replaced = true
			break
		}
	}
	if !replaced {
		t.Fatalf("compact marker missing %s:\n%s", key, data)
	}
	if err := os.WriteFile(markerPath, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatalf("rewrite compact marker: %v", err)
	}
}

func compactMarkerValue(t *testing.T, markerPath, key string) string {
	t.Helper()
	data, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatalf("read compact marker: %v", err)
	}
	prefix := key + "="
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, prefix)
		}
	}
	t.Fatalf("compact marker missing %s:\n%s", key, data)
	return ""
}

func compactBeadsQuarantineNotifyStatePath(cityPath string) string {
	return filepath.Join(
		cityPath,
		".gc", "runtime", "packs", "dolt", "compact-notify-state",
		"compact-quarantine",
		"beads",
	)
}

func assertCompactMarkerHasEvidence(t *testing.T, markerPath string, want ...string) {
	t.Helper()
	data, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatalf("read compact marker: %v", err)
	}
	text := string(data)
	for _, fragment := range want {
		if !strings.Contains(text, fragment) {
			t.Fatalf("compact marker missing evidence %q:\n%s", fragment, text)
		}
	}
}

func compactLogQueryIndex(log, substr string) int {
	return compactLogQueryIndexFrom(log, substr, 0)
}

// compactLogQueryIndexFrom is compactLogQueryIndex for the log lines at index
// from or later.
func compactLogQueryIndexFrom(log, substr string, from int) int {
	for i, line := range strings.Split(log, "\n") {
		if i >= from && strings.Contains(line, substr) {
			return i
		}
	}
	return -1
}

func assertCompactQueryBefore(t *testing.T, log, earlier, later string) {
	t.Helper()
	ei := compactLogQueryIndex(log, earlier)
	li := compactLogQueryIndex(log, later)
	if ei < 0 {
		t.Fatalf("dolt log missing %q:\n%s", earlier, log)
	}
	if li < 0 {
		t.Fatalf("dolt log missing %q:\n%s", later, log)
	}
	if ei > li {
		t.Fatalf("want %q before %q (indices %d > %d)\n%s", earlier, later, ei, li, log)
	}
}

const compactPreflightEvidenceRefBeads = "__gc_compact_preflight_beads"

// compactPreResetEvidenceRefBeads is the branch compact pins the pre-reset
// HEAD to when a writer moved HEAD between the snapshot and the reset.
const compactPreResetEvidenceRefBeads = "__gc_compact_prereset_beads"

// compactLogHasQuery reports whether the fake dolt log holds query whole, not
// only as the prefix of a longer query.
func compactLogHasQuery(log, query string) bool {
	return strings.Contains(log, "query="+query+"\n")
}

// compactWriterTablesQueries returns diff_summary_tables' two listings of the
// tables a pre-reset writer changed, from the pinned snapshot to base: the
// tables that exist at base, and the tables the writer dropped or renamed
// away.
func compactWriterTablesQueries(base string) (present, gone string) {
	summary := "DOLT_DIFF_SUMMARY('" + compactPreflightEvidenceRefBeads + "', '" + base + "')"
	present = "SELECT DISTINCT to_table_name FROM " + summary + " WHERE to_table_name <> ''"
	gone = "SELECT DISTINCT from_table_name FROM " + summary + " WHERE from_table_name <> '' AND from_table_name NOT IN (SELECT to_table_name FROM " + summary + " WHERE to_table_name <> '')"
	return present, gone
}

// compactDeletedRowsQuery is flatten_kept_writer_changes' count of the rows of
// table deleted between the pinned snapshot and to.
func compactDeletedRowsQuery(to, table string) string {
	return "SELECT COALESCE(SUM(rows_deleted), 0) FROM DOLT_DIFF_STAT('" + compactPreflightEvidenceRefBeads + "', '" + to + "', '" + table + "')"
}

// compactDroppedTableBackQuery is flatten_kept_writer_changes' probe that a
// table the pre-reset writer dropped is still absent at the flatten commit.
func compactDroppedTableBackQuery(base, table string) string {
	return "SELECT COUNT(*) FROM DOLT_SCHEMA_DIFF('" + base + "', 'compactcommit', '" + table + "')"
}

func rewriteLegacyPendingPushMarker(t *testing.T, markerPath, createdAt string) {
	t.Helper()
	if err := os.WriteFile(markerPath, []byte(
		"db=beads\n"+
			"reason=flatten and full GC succeeded but remote push failed\n"+
			"created_at="+createdAt+"\n",
	), 0o600); err != nil {
		t.Fatalf("rewrite legacy pending-push marker: %v", err)
	}
}

func writeBSDOnlyDate(t *testing.T, binDir string) {
	t.Helper()
	writeExecutable(t, filepath.Join(binDir, "date"), `#!/bin/sh
case "$*" in
  "-u +%Y-%m-%dT%H:%M:%SZ")
    printf '2026-05-15T00:00:00Z\n'
    ;;
  "+%s"|"-u +%s")
    printf '1778803200\n'
    ;;
  "-ju -f %Y-%m-%dT%H:%M:%SZ 2026-05-15T00:00:00Z +%s")
    printf '1778803200\n'
    ;;
  "-u -d "*)
    exit 1
    ;;
  *)
    printf 'unexpected fake date args: %s\n' "$*" >&2
    exit 64
    ;;
esac
`)
}

func runCompactScriptCommand(t *testing.T, mode string) (string, string, error) {
	t.Helper()
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, mode, "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	return out, fixture.doltLog, err
}

// writeCompactFakeGC installs the fake `gc` used by the compact-script
// fixtures. It logs every invocation and, when the returned mail-failure
// sentinel file exists, fails `gc mail send` so tests can exercise the
// script's mail-delivery failure path. The sentinel does not exist by
// default, so mail succeeds unless a test opts in. On a successful mail
// send it prints a stdout confirmation line, mirroring real `gc mail
// send`'s stdout-on-success behavior, so callers can assert that the
// caller script actually surfaces it instead of swallowing it.
func writeCompactFakeGC(t *testing.T, binDir string) (logPath, mailFailPath string) {
	t.Helper()
	logPath = filepath.Join(binDir, "gc.log")
	mailFailPath = filepath.Join(binDir, "gc-mail-fail")
	writeExecutable(t, filepath.Join(binDir, "gc"), fmt.Sprintf(`#!/bin/sh
printf 'gc %%s\n' "$*" >> %s
if [ "${1:-}" = "rig" ] && [ "${2:-}" = "list" ]; then
  if [ -n "${GC_FAKE_RIG_LIST_REMOVES:-}" ]; then
    rm -f "$GC_FAKE_RIG_LIST_REMOVES"
  fi
  printf '{"rigs":[]}\n'
  exit 0
fi
if [ "${1:-}" = "mail" ] && [ "${2:-}" = "send" ] && [ -f %s ]; then
  printf 'fake gc: mail send failed\n' >&2
  exit 1
fi
if [ "${1:-}" = "mail" ] && [ "${2:-}" = "send" ]; then
  printf 'gc mail send: message sent\n'
  exit 0
fi
exit 0
`, shellQuote(logPath), shellQuote(mailFailPath)))
	return logPath, mailFailPath
}

func writeCompactFakeDf(t *testing.T, binDir string) {
	t.Helper()
	writeExecutable(t, filepath.Join(binDir, "df"), `#!/bin/sh
case "${GC_FAKE_DF_MODE:-}" in
  df_critical)
    printf 'Filesystem\t1024-blocks\tUsed\tAvailable\tCapacity\tMounted on\n'
    printf 'tmpfs\t104857600\t103809024\t1048576\t99%%\t/\n'
    exit 0
    ;;
  df_critical_spaced_names)
    printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\n'
    printf 'server:/volume name 104857600 103809024 1048576 99%% /mnt/dolt data\n'
    exit 0
    ;;
  df_ambiguous)
    printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\n'
    printf 'tmpfs 104857600 84457472 20971520 - /\n'
    exit 0
    ;;
  df_overcommitted)
    printf 'Filesystem\t1024-blocks\tUsed\tAvailable\tCapacity\tMounted on\n'
    printf '/dev/sda1\t104857600\t104980480\t-122880\t101%%\t/\n'
    exit 0
    ;;
  df_probe_failure)
    printf 'df: stat failed\n' >&2
    exit 1
    ;;
  df_malformed)
    printf 'Filesystem\t1024-blocks\tUsed\tAvailable\tCapacity\tMounted on\n'
    printf 'tmpfs\t104857600\t84457472\tunknown\t81%%\t/\n'
    exit 0
    ;;
  df_reject_option)
    case "${2:-}" in
      -*) printf 'df: option-like path received\n' >&2; exit 64 ;;
    esac
    printf 'Filesystem\t1024-blocks\tUsed\tAvailable\tCapacity\tMounted on\n'
    printf 'tmpfs\t104857600\t84457472\t20971520\t81%%\t/\n'
    exit 0
    ;;
  *)
    printf 'Filesystem\t1024-blocks\tUsed\tAvailable\tCapacity\tMounted on\n'
    printf 'tmpfs\t104857600\t84457472\t20971520\t81%%\t/\n'
    exit 0
    ;;
esac
`)
}

func readCompactGCLog(t *testing.T, fixture compactScriptFixture) string {
	t.Helper()
	data, err := os.ReadFile(fixture.gcLog)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	return string(data)
}

func resetCompactGCLog(t *testing.T, fixture compactScriptFixture) {
	t.Helper()
	if err := os.WriteFile(fixture.gcLog, nil, 0o644); err != nil {
		t.Fatalf("reset gc log: %v", err)
	}
}

func compactGCLogLinesWithPrefix(log, prefix string) []string {
	var matches []string
	for _, line := range strings.Split(log, "\n") {
		if strings.HasPrefix(line, prefix) {
			matches = append(matches, line)
		}
	}
	return matches
}

//nolint:unparam // marker type stays a parameter so the alert shape is explicit at each call site
func assertCompactBeadsQuarantineAlert(t *testing.T, fixture compactScriptFixture, recipient, markerPath, markerType, reason string) {
	t.Helper()
	log := readCompactGCLog(t, fixture)
	mailLines := compactGCLogLinesWithPrefix(log, "gc mail send ")
	if len(mailLines) != 1 {
		t.Fatalf("compact quarantine should send exactly one operator mail, got %d\nlog:\n%s", len(mailLines), log)
	}
	eventLines := compactGCLogLinesWithPrefix(log, "gc event emit dolt.compact.quarantine")
	if len(eventLines) != 1 {
		t.Fatalf("compact quarantine should emit exactly one dolt.compact.quarantine event, got %d\nlog:\n%s", len(eventLines), log)
	}

	for _, want := range []string{recipient, "beads", markerPath, markerType, reason, "--from controller"} {
		if !strings.Contains(mailLines[0], want) {
			t.Fatalf("mail alert line missing %q\nline:\n%s\nlog:\n%s", want, mailLines[0], log)
		}
	}
	for _, want := range []string{recipient, "beads", markerPath, markerType, reason, "--actor controller"} {
		if !strings.Contains(eventLines[0], want) {
			t.Fatalf("event alert line missing %q\nline:\n%s\nlog:\n%s", want, eventLines[0], log)
		}
	}
}

func writeCompactFakeDolt(t *testing.T, binDir string) string {
	t.Helper()
	logPath := filepath.Join(binDir, "dolt.log")
	writeExecutable(t, filepath.Join(binDir, "dolt"), fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
log=%s
mode="${GC_FAKE_DOLT_COMPACT_MODE:-success}"
# The mixed writer-race diff-fails variant behaves exactly like the mixed
# writer-race mode except that the same-count table's DOLT_DIFF proof reports
# a non-added row.
mixed_notes_diff_nonadditive=0
if [ "$mode" = "writer_race_with_mixed_same_count_hash_drift_diff_fails" ]; then
  mode="writer_race_with_mixed_same_count_hash_drift"
  mixed_notes_diff_nonadditive=1
fi
# ancestry_fault makes the commit_is_ancestor probe report a non-ancestor
# (not_descendant), fail (probe_failure) or return a non-count (non_numeric).
ancestry_fault=""
# Fault variants of the pre-reset same-count UPDATE race: diff_fault makes the
# flatten-window DOLT_DIFF from the pre-reset HEAD report a modified row
# (modified) or fail (probe_failure); ancestry_fault makes the pre-reset HEAD
# unprovable as a descendant of the snapshot HEAD.
diff_fault=""
case "$mode" in
  writer_race_before_flatten_same_count_update_flatten_modified)
    mode="writer_race_before_flatten_same_count_update"
    diff_fault="modified"
    ;;
  writer_race_before_flatten_same_count_update_diff_probe_failure)
    mode="writer_race_before_flatten_same_count_update"
    diff_fault="probe_failure"
    ;;
  writer_race_before_flatten_same_count_update_not_descendant)
    mode="writer_race_before_flatten_same_count_update"
    ancestry_fault="not_descendant"
    ;;
  writer_race_before_flatten_same_count_update_ancestry_probe_failure)
    mode="writer_race_before_flatten_same_count_update"
    ancestry_fault="probe_failure"
    ;;
  writer_race_before_flatten_same_count_update_ancestry_non_numeric)
    mode="writer_race_before_flatten_same_count_update"
    ancestry_fault="non_numeric"
    ;;
esac
# quarantine_autoclear_after_writer_update: a writer committed an UPDATE after
# the quarantined flatten, so the auto-clear's current-HEAD probe sees
# writercommit (a descendant of the marker's flatten head) and any
# DOLT_DIFF_STAT reaching writercommit reports beads rows_modified=1, while the
# recorded flatten window itself is preserved.
# Its _not_descendant/_ancestry_probe_failure variants make flatten_head
# unprovable as an ancestor of that HEAD; quarantine_autoclear_confined_
# ancestry_not_descendant fails every ancestry probe of the confined proof.
autoclear_writer_head=0
case "$mode" in
  quarantine_autoclear_after_writer_update)
    autoclear_writer_head=1
    ;;
  quarantine_autoclear_after_writer_update_not_descendant)
    mode="quarantine_autoclear_after_writer_update"
    autoclear_writer_head=1
    ancestry_fault="not_descendant"
    ;;
  quarantine_autoclear_after_writer_update_ancestry_probe_failure)
    mode="quarantine_autoclear_after_writer_update"
    autoclear_writer_head=1
    ancestry_fault="probe_failure"
    ;;
  quarantine_autoclear_confined_ancestry_not_descendant)
    mode="quarantine_autoclear_confined"
    ancestry_fault="not_descendant"
    ;;
esac
# stable_head_same_count_drift_diff_preserved answers every probe like the
# post-verify same-count UPDATE race, whose DOLT_DIFF proves preservation,
# except that no writer ever moves HEAD.
no_writer_head=0
if [ "$mode" = "stable_head_same_count_drift_diff_preserved" ]; then
  mode="writer_race_same_count_hash_drift_only"
  no_writer_head=1
fi
# schema_fault drives the flatten-window schema proof: altered makes
# DOLT_SCHEMA_DIFF report a table that existed at the window start as changed
# (a dropped index with every row intact), probe_failure makes it fail.
# prereset_collected models auto-GC collecting the pre-reset writer commit
# before anything pinned it: pinning it and every ancestry probe naming it fail
# with "target commit not found".
schema_fault=""
prereset_collected=0
case "$mode" in
  writer_race_before_flatten_same_count_update_schema_altered)
    mode="writer_race_before_flatten_same_count_update"
    schema_fault="altered"
    ;;
  writer_race_before_flatten_same_count_update_pre_reset_collected)
    mode="writer_race_before_flatten_same_count_update"
    prereset_collected=1
    ;;
  quarantine_autoclear_empty_window_schema_altered)
    mode="quarantine_autoclear_empty_window"
    schema_fault="altered"
    ;;
  quarantine_autoclear_confined_schema_probe_failure)
    mode="quarantine_autoclear_confined"
    schema_fault="probe_failure"
    ;;
  quarantine_autoclear_confined_pre_reset_collected)
    mode="quarantine_autoclear_confined"
    prereset_collected=1
    ;;
esac
# writer_window drives the tables the pre-reset writer changed besides its
# beads UPDATE, listed by DOLT_DIFF_SUMMARY(snapshot, P) in the pre-reset
# same-count UPDATE race and in the auto-clear of its quarantine. In each
# shape notes shows no drift against the snapshot:
# - reverted_table: the writer updated notes and the flatten reverted it, so
#   its DOLT_DIFF from P reports the reverted row.
# - schema_only_table: the writer only added an index to notes and the
#   flatten dropped it, so DOLT_SCHEMA_DIFF from P reports notes.
# - resurrected_row: the writer deleted a notes row and the flatten put it
#   back, which DOLT_DIFF from P reads as an added row: one row deleted from
#   the snapshot to P, none from the snapshot to the flatten commit.
# - dropped_table: the writer dropped notes, which is gone from the table
#   lists, and the flatten kept it dropped.
# - resurrected_table: the writer dropped notes and the flatten brought it
#   back, so DOLT_SCHEMA_DIFF(P, flatten_head, 'notes') reports it.
# - ignored_table: lists wisps, a dolt_ignore'd table a force-healed store
#   inlined, which every flatten drops.
# - probe_failure: makes the listing fail.
writer_window=""
case "$mode" in
  writer_race_before_flatten_same_count_update_reverted_table)
    mode="writer_race_before_flatten_same_count_update"
    writer_window="reverted_table"
    ;;
  writer_race_before_flatten_same_count_update_schema_only_table)
    mode="writer_race_before_flatten_same_count_update"
    writer_window="schema_only_table"
    ;;
  writer_race_before_flatten_same_count_update_resurrected_row)
    mode="writer_race_before_flatten_same_count_update"
    writer_window="resurrected_row"
    ;;
  writer_race_before_flatten_same_count_update_dropped_table)
    mode="writer_race_before_flatten_same_count_update"
    writer_window="dropped_table"
    ;;
  writer_race_before_flatten_same_count_update_resurrected_table)
    mode="writer_race_before_flatten_same_count_update"
    writer_window="resurrected_table"
    ;;
  writer_race_before_flatten_same_count_update_ignored_table)
    mode="writer_race_before_flatten_same_count_update"
    writer_window="ignored_table"
    ;;
  writer_race_before_flatten_same_count_update_writer_window_probe_failure)
    mode="writer_race_before_flatten_same_count_update"
    writer_window="probe_failure"
    ;;
  quarantine_autoclear_confined_resurrected_row)
    mode="quarantine_autoclear_confined"
    writer_window="resurrected_row"
    ;;
  quarantine_autoclear_confined_resurrected_table)
    mode="quarantine_autoclear_confined"
    writer_window="resurrected_table"
    ;;
  quarantine_autoclear_confined_writer_window_probe_failure)
    mode="quarantine_autoclear_confined"
    writer_window="probe_failure"
    ;;
esac
count_file="${GC_FAKE_DOLT_COUNT_FILE:-}"
state_file="${GC_FAKE_DOLT_STATE_FILE:-}"
hash_state_file="${GC_FAKE_DOLT_HASH_STATE_FILE:-}"
tag_state_file="${GC_FAKE_DOLT_TAG_STATE_FILE:-}"
pending_gc_marker="${GC_FAKE_PENDING_GC_MARKER:-}"
query=""
db=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --use-db)
      db="$2"
      shift 2
      ;;
    -q)
      query="$2"
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done
printf 'db=%%s query=%%s\n' "$db" "$query" >> "$log"
# Live-database faults. A file <live_fault_dir>/after-<gc|flatten>-<db> holding
# vanish, unserved, or transient:<n> fires once, after the next DOLT_GC or
# flatten DOLT_RESET on <db> finishes, whatever its exit status: vanish removes
# the database's data-dir entry, unserved makes every later live probe fail,
# and transient:<n> fails the next n live probes. A file
# <live_fault_dir>/unserved-<db> holding always or a count drives the live
# probe directly, and <live_fault_dir>/response-<db> replaces its answer.
live_fault_dir="${GC_FAKE_DOLT_LIVE_FAULT_DIR:-}"
fire_live_fault() {
  [ -n "$live_fault_dir" ] || return 0
  fault_file="$live_fault_dir/after-$1-$db"
  [ -f "$fault_file" ] || return 0
  fault="$(sed -n '1p' "$fault_file")"
  rm -f "$fault_file"
  case "$fault" in
    vanish)
      rm -rf -- "${GC_DOLT_DATA_DIR:-}/$db"
      ;;
    unserved)
      printf 'always\n' > "$live_fault_dir/unserved-$db"
      ;;
    transient:*)
      printf '%%s\n' "${fault#transient:}" > "$live_fault_dir/unserved-$db"
      ;;
  esac
}
case "$query" in
  *"CALL DOLT_GC("*)
    trap 'fire_live_fault gc' EXIT
    ;;
  *"CALL DOLT_RESET('--soft'"*)
    trap 'fire_live_fault flatten' EXIT
    ;;
esac
print_cell() {
  printf '+-------+\n'
  printf '| value |\n'
  printf '+-------+\n'
  printf '| %%s |\n' "$1"
  printf '+-------+\n'
}
print_cells() {
  printf '+-------+\n'
  printf '| value |\n'
  printf '+-------+\n'
  for value in "$@"; do
    printf '| %%s |\n' "$value"
  done
  printf '+-------+\n'
}
print_remote_rows() {
  printf '+------+-----+\n'
  printf '| name | url |\n'
  printf '+------+-----+\n'
  while [ "$#" -ge 2 ]; do
    printf '| %%s | %%s |\n' "$1" "$2"
    shift 2
  done
  printf '+------+-----+\n'
}
current_head() {
  if [ "$mode" = "head_changes_before_flatten" ]; then
    calls_file="$state_file.head-calls"
    calls=0
    if [ -f "$calls_file" ]; then
      calls="$(cat "$calls_file")"
    fi
    calls=$((calls + 1))
    printf '%%s\n' "$calls" > "$calls_file"
    if [ $((calls %% 2)) -eq 0 ]; then
      printf 'writercommit\n'
      return 0
    fi
  fi
  if [ "$mode" = "head_changes_once" ]; then
    calls_file="$state_file.head-calls"
    calls=0
    if [ -f "$calls_file" ]; then
      calls="$(cat "$calls_file")"
    fi
    calls=$((calls + 1))
    printf '%%s\n' "$calls" > "$calls_file"
    if [ "$calls" -eq 2 ]; then
      printf 'writercommit\n' > "$state_file"
      printf 'writercommit\n'
      return 0
    fi
  fi
  if [ -n "$state_file" ] && [ -f "$state_file" ]; then
    sed -n '1p' "$state_file"
  else
    printf 'headcommit\n'
  fi
}
set_head() {
  [ -n "$state_file" ] || return 0
  printf '%%s\n' "$1" > "$state_file"
}
current_hash() {
  if [ -n "$hash_state_file" ] && [ -f "$hash_state_file" ]; then
    sed -n '1p' "$hash_state_file"
  else
    printf 'hash-before\n'
  fi
}
set_hash() {
  [ -n "$hash_state_file" ] || return 0
  printf '%%s\n' "$1" > "$hash_state_file"
}
# state_head reads the head state without the call-counting side effects some
# modes attach to current_head, for the tip probes added around the push.
state_head() {
  if [ -n "$state_file" ] && [ -f "$state_file" ]; then
    sed -n '1p' "$state_file"
  else
    printf 'headcommit\n'
  fi
}
# The fake mirrors dolt's remote-tracking refs: a DOLT_PUSH that lands records
# the pushed tip per remote/branch and the dolt_remote_branches probes answer
# with it from then on. remote_push_tip_unmoved models the production incident
# shape — DOLT_PUSH exits 0 but the tracking ref never advances.
pushed_tip_file() {
  printf '%%s.pushed.%%s.%%s\n' "$state_file" "$1" "$2"
}
record_push() {
  [ -n "$state_file" ] || return 0
  [ "$mode" = "remote_push_tip_unmoved" ] && return 0
  state_head > "$(pushed_tip_file "$1" "$2")"
}
answer_pushed_tip() {
  [ -n "$state_file" ] && [ -f "$(pushed_tip_file "$1" "$2")" ] || return 1
  print_cell "$(sed -n '1p' "$(pushed_tip_file "$1" "$2")")"
}
case "$query" in
  *"SELECT CONCAT(DATABASE(), ':', HASHOF('HEAD'))"*)
    # Live-database probe. Reads the HEAD state directly so it never advances
    # the HEAD-probe counters the other modes key on.
    unserved_file="$live_fault_dir/unserved-$db"
    if [ -n "$live_fault_dir" ] && [ -f "$unserved_file" ]; then
      unserved="$(sed -n '1p' "$unserved_file")"
      case "$unserved" in
        always)
          printf 'database not found: %%s\n' "$db" >&2
          exit 1
          ;;
        ''|0)
          rm -f "$unserved_file"
          ;;
        *)
          printf '%%s\n' "$((unserved - 1))" > "$unserved_file"
          printf 'cannot resolve default branch head for database %%s\n' "$db" >&2
          exit 1
          ;;
      esac
    fi
    if [ -n "$live_fault_dir" ] && [ -f "$live_fault_dir/response-$db" ]; then
      print_cell "$(sed -n '1p' "$live_fault_dir/response-$db")"
      exit 0
    fi
    live_head=headcommit
    if [ -n "$state_file" ] && [ -f "$state_file" ]; then
      live_head="$(sed -n '1p' "$state_file")"
    fi
    print_cell "$db:$live_head"
    exit 0
    ;;
  *"information_schema.processlist"*)
    # Live-session quiescence probe issued before every CALL DOLT_GC. The
    # GC_FAKE_DOLT_LIVE_SESSIONS value is a space-separated db=count list (empty
    # by default: the server is quiescent); GC_FAKE_DOLT_PROBE_FAIL makes the
    # probe itself fail.
    if [ -n "${GC_FAKE_DOLT_PROBE_FAIL:-}" ]; then
      printf 'processlist unavailable\n' >&2
      exit 59
    fi
    live_count=0
    for entry in ${GC_FAKE_DOLT_LIVE_SESSIONS:-}; do
      case "$query" in
        *"db = '${entry%%=*}'"*) live_count="${entry#*=}" ;;
      esac
    done
    print_cell "$live_count"
    exit 0
    ;;
  *"FROM dolt_log ORDER BY date DESC LIMIT 1"*)
    # Legacy date-ordered "HEAD" probe. A future-dated (clock-skewed) commit
    # sorts first, so this is NOT the branch HEAD; compact must resolve HEAD
    # with HASHOF('HEAD') instead (#5958).
    print_cell futuredatedcommit
    exit 0
    ;;
  *"FROM dolt_log ORDER BY date ASC LIMIT 1"*)
    # Legacy date-ordered "root" probe; a past-dated commit sorts first.
    print_cell pastdatedcommit
    exit 0
    ;;
  *"FROM dolt_tags WHERE tag_name = 'gc-compact-base'"*)
    if [ "$mode" = "watermark_tag_probe_failure" ]; then
      printf 'dolt_tags unavailable\n' >&2
      exit 58
    fi
    tag=""
    if [ -n "$tag_state_file" ] && [ -f "$tag_state_file" ]; then
      tag="$(sed -n '1p' "$tag_state_file")"
    fi
    # Dolt prints no table at all for an empty result set.
    if [ -n "$tag" ]; then
      print_cell "$tag"
    fi
    exit 0
    ;;
  *"CALL DOLT_TAG("*"'gc-compact-base'"*)
    if [ "$mode" = "watermark_tag_write_failure" ]; then
      printf 'tag write refused\n' >&2
      exit 59
    fi
    tag="${query%%\')*}"
    tag="${tag##*\'}"
    if [ -n "$tag_state_file" ]; then
      printf '%%s\n' "$tag" > "$tag_state_file"
    fi
    exit 0
    ;;
  *"SELECT COUNT(*) FROM dolt_log l JOIN dolt_commit_ancestors a ON a.commit_hash = l.commit_hash WHERE a.parent_hash IS NULL"*)
    case "$mode" in
      root_count_failure)
        printf 'root count exploded\n' >&2
        exit 47
        ;;
      root_count_invalid)
        print_cell bogus
        ;;
      watermark_multiple_roots)
        print_cell 2
        ;;
      *)
        print_cell 1
        ;;
    esac
    exit 0
    ;;
  *"dolt_commit_ancestors"*"WHERE a.parent_hash = '"*)
    # Flatten-provenance probe: is root's child a compactor flatten commit?
    case "$mode" in
      watermark_owned_history|watermark_multiple_roots)
        print_cell 1
        ;;
      *)
        print_cell 0
        ;;
    esac
    exit 0
    ;;
  *"SELECT 1 FROM DOLT_LOG('"*"') LIMIT 1) AS t"*)
    # Ancestry probe (commit_is_ancestor): DOLT_LOG('<descendant>..<ancestor>')
    # lists the ancestor's commits the descendant lacks, so zero rows means the
    # ancestor is in the descendant's history. Must stay ordered before the
    # "..HEAD')" commit-count arm below and the generic "SELECT COUNT(*) FROM"
    # arms. ancestry_fault drives the unprovable-ancestry variants.
    ancestry_range="${query#*DOLT_LOG(\'}"
    ancestry_range="${ancestry_range%%%%\'*}"
    case "$ancestry_fault" in
      not_descendant)
        print_cell 1
        exit 0
        ;;
      probe_failure)
        printf 'ancestry probe unavailable\n' >&2
        exit 57
        ;;
      non_numeric)
        print_cell not-a-count
        exit 0
        ;;
    esac
    if [ "$prereset_collected" = "1" ]; then
      case "$ancestry_range" in
        writercommit..*)
          printf 'target commit not found\n' >&2
          exit 1
          ;;
      esac
    fi
    # The pending-GC marker-disappears fixtures rewind the fake HEAD to
    # headcommit only to replay a flatten; the quarantined flatten commit they
    # set up stays in history, so auto-clear's ancestry check holds.
    case "$mode" in
      pending_gc_marker_disappears|pending_gc_marker_disappears_remote)
        if [ "$ancestry_range" = "headcommit..compactcommit" ]; then
          print_cell 0
          exit 0
        fi
        ;;
    esac
    case "$ancestry_range" in
      writercommit..headcommit|writercommit..compactcommit)
        print_cell 0
        ;;
      *)
        printf 'unexpected ancestry query: %%s\n' "$query" >&2
        exit 64
        ;;
    esac
    exit 0
    ;;
  *"DOLT_SCHEMA_DIFF("*)
    # Flatten-window schema proof (flatten_window_schema_preserved): the count
    # of tables that existed at the window start and were dropped, renamed or
    # altered. Must stay ordered before the generic "SELECT COUNT(*) FROM"
    # arms, which match the table name it carries. flatten_kept_writer_changes
    # asks the same of a table the pre-reset writer dropped, without the
    # from_table_name filter: any row means the flatten brought it back.
    case "$writer_window:$query" in
      schema_only_table:*"'notes') WHERE from_table_name <> ''"*|resurrected_table:*"'notes')")
        print_cell 1
        exit 0
        ;;
    esac
    case "$schema_fault" in
      altered)
        print_cell 1
        ;;
      probe_failure)
        printf 'schema diff unavailable\n' >&2
        exit 60
        ;;
      *)
        print_cell 0
        ;;
    esac
    exit 0
    ;;
  *"FROM DOLT_DIFF_SUMMARY("*)
    # The tables the pre-reset writer changed (diff_summary_tables), from the
    # pinned snapshot to P, its pinned branch or raw hash: present lists the
    # to_table_name of each, gone each table the writer dropped. The writer
    # updated beads; the mixed race also wrote notes, and writer_window adds
    # or fails as described above. An empty list prints nothing, as Dolt does.
    case "$mode:$query" in
      writer_race_before_flatten_same_count_update:*|writer_race_before_flatten_mixed_insert_update:*|quarantine_autoclear_confined:*) ;;
      *)
        printf 'unexpected DOLT_DIFF_SUMMARY query: %%s\n' "$query" >&2
        exit 64
        ;;
    esac
    case "$query" in
      *"DOLT_DIFF_SUMMARY('__gc_compact_preflight_beads', '__gc_compact_prereset_beads')"*|*"DOLT_DIFF_SUMMARY('__gc_compact_preflight_beads', 'writercommit')"*) ;;
      *)
        printf 'unexpected DOLT_DIFF_SUMMARY window: %%s\n' "$query" >&2
        exit 64
        ;;
    esac
    if [ "$writer_window" = "probe_failure" ]; then
      printf 'writer window diff summary unavailable\n' >&2
      exit 61
    fi
    case "$query" in
      *"SELECT DISTINCT from_table_name"*)
        case "$writer_window" in
          dropped_table|resurrected_table) print_cell notes ;;
        esac
        ;;
      *"SELECT DISTINCT to_table_name"*)
        case "$writer_window:$mode" in
          reverted_table:*|schema_only_table:*|resurrected_row:*|*:writer_race_before_flatten_mixed_insert_update)
            print_cells beads notes
            ;;
          ignored_table:*)
            print_cells beads wisps
            ;;
          *)
            print_cell beads
            ;;
        esac
        ;;
      *)
        printf 'unexpected DOLT_DIFF_SUMMARY query: %%s\n' "$query" >&2
        exit 64
        ;;
    esac
    exit 0
    ;;
  *"FROM DOLT_LOG('"*"..HEAD')"*)
    since_base="${query#*DOLT_LOG(\'}"
    since_base="${since_base%%%%..HEAD*}"
    if [ "$since_base" = "$(current_head)" ]; then
      print_cell 0
      exit 0
    fi
    case "$mode" in
      watermark_since_below_threshold)
        print_cell 7
        ;;
      *)
        print_cell 600
        ;;
    esac
    exit 0
    ;;
  *"SELECT COUNT(*) FROM dolt_log WHERE commit_hash = 'rootcommit'"*|*"SELECT COUNT(*) FROM dolt_log WHERE commit_hash = 'basecommit'"*)
    if [ "$mode" = "watermark_not_ancestor" ]; then
      print_cell 0
    else
      print_cell 1
    fi
    exit 0
    ;;
  *"SELECT COUNT(*) FROM dolt_remotes WHERE name = 'origin'"*)
    case "$mode" in
      remote_exists_probe_failure|multiple_remotes_probe_failure)
        printf 'remote existence probe unavailable\n' >&2
        exit 60
        ;;
      below_threshold|remote_success|remote_active_branch|remote_invalid_active_branch|remote_ahead|remote_ahead_reconciled|remote_fetch_failure|remote_fetch_failure_once|remote_push_failure|remote_push_tip_unmoved|remote_advances_before_push|remote_gc_failure_once|remote_empty_head_push_failure|remote_ancestry_probe_failure|remote_writer_race_before_flatten|pending_gc_marker_disappears_remote|multiple_remotes_with_origin|backup_remote_reconcile|backup_remote_push_failure|backup_remote_filters_non_file_and_authoritative)
        print_cell 1
        ;;
      *)
        print_cell 0
        ;;
    esac
    exit 0
    ;;
  *"SELECT COUNT(*) FROM dolt_remotes WHERE name = 'backup'"*)
    case "$mode" in
      explicit_backup_remote)
        print_cell 1
        ;;
      *)
        print_cell 0
        ;;
    esac
    exit 0
    ;;
  *"SELECT COUNT(*) FROM dolt_remotes"*)
    if [ "$mode" = "pending_gc_marker_disappears_at_remote_probe" ] && [ -n "$pending_gc_marker" ]; then
      rm -f "$pending_gc_marker"
    fi
    case "$mode" in
      remote_count_failure)
        printf 'dolt_remotes unavailable\n' >&2
        exit 60
        ;;
      remote_count_invalid)
        print_cell many
        ;;
      remote_success|remote_active_branch|remote_invalid_active_branch|remote_ahead|remote_ahead_reconciled|remote_fetch_failure|remote_fetch_failure_once|remote_push_failure|remote_push_tip_unmoved|remote_advances_before_push|remote_gc_failure_once|remote_empty_head_push_failure|remote_ancestry_probe_failure|remote_writer_race_before_flatten|pending_gc_marker_disappears_remote)
        print_cell 1
        ;;
      multiple_remotes_with_origin|multiple_remotes_no_origin|multiple_remotes_probe_failure)
        print_cell 2
        ;;
      explicit_backup_remote)
        print_cell 1
        ;;
      backup_remote_reconcile|backup_remote_push_failure)
        print_cell 2
        ;;
      backup_remote_filters_non_file_and_authoritative)
        print_cell 3
        ;;
      *)
        print_cell 0
        ;;
    esac
    exit 0
    ;;
  *"SELECT name FROM dolt_remotes ORDER BY name LIMIT 1"*)
    case "$mode" in
      multiple_remotes_no_origin|multiple_remotes_probe_failure|backup_remote_reconcile|backup_remote_push_failure|backup_remote_filters_non_file_and_authoritative)
        # Real Dolt always names the first remote when any exist.
        print_cell backup
        ;;
      remote_success|remote_active_branch|remote_invalid_active_branch|remote_ahead|remote_ahead_reconciled|remote_fetch_failure|remote_fetch_failure_once|remote_push_failure|remote_push_tip_unmoved|remote_advances_before_push|remote_gc_failure_once|remote_empty_head_push_failure|remote_ancestry_probe_failure|remote_writer_race_before_flatten|pending_gc_marker_disappears_remote|multiple_remotes_with_origin)
        print_cell origin
        ;;
      explicit_backup_remote)
        print_cell backup
        ;;
      *)
        print_cell ""
        ;;
    esac
    exit 0
    ;;
  *"SELECT name, url FROM dolt_remotes ORDER BY name"*)
    case "$mode" in
      backup_remote_reconcile|backup_remote_push_failure)
        print_remote_rows origin "https://example.test/beads" backup "file:///data/backup/beads"
        ;;
      backup_remote_filters_non_file_and_authoritative)
        print_remote_rows backup "file:///data/backup/beads" mirror "https://mirror.test/beads" origin "https://example.test/beads"
        ;;
      *)
        print_remote_rows
        ;;
    esac
    exit 0
    ;;
  *"DOLT_FETCH('origin')"*)
    if [ "$mode" = "remote_fetch_failure" ]; then
      printf 'fetch unavailable\n' >&2
      exit 52
    fi
    if [ "$mode" = "remote_fetch_failure_once" ]; then
      calls_file="$state_file.fetch-calls"
      calls=0
      if [ -f "$calls_file" ]; then
        calls="$(cat "$calls_file")"
      fi
      calls=$((calls + 1))
      printf '%%s\n' "$calls" > "$calls_file"
      if [ "$calls" -eq 1 ]; then
        printf 'fetch unavailable once\n' >&2
        exit 52
      fi
    fi
    exit 0
    ;;
  *"DOLT_FETCH('backup')"*)
    exit 0
    ;;
  *"SELECT active_branch()"*)
    if [ "$mode" = "remote_active_branch" ]; then
      print_cell gascity-3
    elif [ "$mode" = "remote_invalid_active_branch" ]; then
      print_cell --force
    else
      print_cell main
    fi
    exit 0
    ;;
  *"SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/origin/main'"*)
    if answer_pushed_tip origin main; then
      exit 0
    fi
    if [ "$mode" = "remote_advances_before_push" ] || [ "$mode" = "remote_writer_race_before_flatten" ]; then
      calls_file="$state_file.remote-head-calls"
      calls=0
      if [ -f "$calls_file" ]; then
        calls="$(cat "$calls_file")"
      fi
      calls=$((calls + 1))
      printf '%%s\n' "$calls" > "$calls_file"
      if [ "$mode" = "remote_writer_race_before_flatten" ] && [ "$calls" -gt 1 ]; then
        print_cell writercommit
      elif [ "$calls" -gt 1 ]; then
        print_cell remotecommit
      else
        print_cell headcommit
      fi
    elif [ "$mode" = "remote_empty_head_push_failure" ]; then
      print_cell ""
    elif [ "$mode" = "remote_ahead" ] || [ "$mode" = "remote_ahead_reconciled" ] || [ "$mode" = "remote_ancestry_probe_failure" ]; then
      print_cell remotecommit
    else
      print_cell headcommit
    fi
    exit 0
    ;;
  *"SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/origin/gascity-3'"*)
    if answer_pushed_tip origin gascity-3; then
      exit 0
    fi
    print_cell headcommit
    exit 0
    ;;
  *"SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/origin/trunk'"*)
    if answer_pushed_tip origin trunk; then
      exit 0
    fi
    print_cell headcommit
    exit 0
    ;;
  *"SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/backup/main'"*)
    if answer_pushed_tip backup main; then
      exit 0
    fi
    print_cell headcommit
    exit 0
    ;;
  *"SELECT hash FROM dolt_branches WHERE name = '"*)
    print_cell "$(state_head)"
    exit 0
    ;;
  *"SELECT COUNT(*) FROM dolt_log WHERE commit_hash = 'remotecommit'"*)
    if [ "$mode" = "remote_ancestry_probe_failure" ]; then
      printf 'ancestry probe unavailable\n' >&2
      exit 54
    fi
    if [ "$mode" = "remote_ahead_reconciled" ]; then
      print_cell 1
    else
      print_cell 0
    fi
    exit 0
    ;;
  *"SELECT COUNT(*) FROM dolt_log WHERE commit_hash = 'headcommit'"*)
    if [ "$(current_head)" = "headcommit" ]; then
      print_cell 1
    else
      print_cell 0
    fi
    exit 0
    ;;
  *"SELECT COUNT(*) FROM dolt_log WHERE commit_hash = 'writercommit'"*)
    print_cell 0
    exit 0
    ;;
  *"SELECT COUNT(*) FROM (SELECT 1 FROM dolt_log"*)
    if [ "$mode" = "commit_count_failure" ]; then
      printf 'dolt_log unavailable\n' >&2
      exit 42
    fi
    if [ "$mode" = "below_threshold" ]; then
      print_cell 499
    else
      print_cell 600
    fi
    exit 0
    ;;
  *"SELECT HASHOF('HEAD')"*)
    if [ "$autoclear_writer_head" = "1" ]; then
      calls_file="$state_file.autoclear-head-calls"
      calls=0
      if [ -f "$calls_file" ]; then
        calls="$(cat "$calls_file")"
      fi
      calls=$((calls + 1))
      printf '%%s\n' "$calls" > "$calls_file"
      if [ "$calls" -eq 1 ]; then
        print_cell writercommit
        exit 0
      fi
    fi
    if { [ "$mode" = "pending_gc_marker_disappears" ] || [ "$mode" = "pending_gc_marker_disappears_remote" ]; } && [ -n "$pending_gc_marker" ]; then
      rm -f "$pending_gc_marker"
    fi
    if [ "$mode" = "second_db_post_flatten_head_empty" ] && [ "$db" = "zed" ]; then
      calls_file="$state_file.$db-head-calls"
      calls=0
      if [ -f "$calls_file" ]; then
        calls="$(cat "$calls_file")"
      fi
      calls=$((calls + 1))
      printf '%%s\n' "$calls" > "$calls_file"
      if [ "$calls" -eq 4 ]; then
        print_cell ""
        exit 0
      fi
    fi
    if [ "$mode" = "writer_race_db_hash_empty_pre_probe" ] && [ "$(current_head)" = "compactcommit" ]; then
      calls_file="$state_file.compact-head-calls"
      calls=0
      if [ -f "$calls_file" ]; then
        calls="$(cat "$calls_file")"
      fi
      calls=$((calls + 1))
      printf '%%s\n' "$calls" > "$calls_file"
      if [ "$calls" -eq 3 ]; then
        print_cell ""
        exit 0
      fi
    fi
    if [ "$mode" = "head_probe_failure_during_preflight_verify" ]; then
      # The compact retry loop probes HEAD once before preflight and once
      # after collecting counts/hash; fail the second probe to prove that
      # verify-time probe errors are not reported as HEAD movement.
      calls_file="$state_file.head-calls"
      calls=0
      if [ -f "$calls_file" ]; then
        calls="$(cat "$calls_file")"
      fi
      calls=$((calls + 1))
      printf '%%s\n' "$calls" > "$calls_file"
      if [ "$calls" -eq 2 ]; then
        printf 'head probe unavailable during preflight verify\n' >&2
        exit 49
      fi
    fi
    # writer_race_before_flatten: a normal MVCC writer commits inside the
    # residual window between the final stable pre-flight HEAD check and the
    # flatten's DOLT_RESET. The pre-flight loop stabilizes at headcommit, so the
    # pre-reset HEAD probe (the 3rd HEAD probe taken while still at headcommit)
    # reports writercommit. State stays at headcommit so the flatten still
    # advances HEAD to compactcommit and verify still observes the gain+drift.
    # This advance lives in the HEAD-probe arm (not current_head) so the
    # "$(current_head)" gate-checks in other arms keep seeing the real state.
    if { [ "$mode" = "writer_race_before_flatten" ] || [ "$mode" = "remote_writer_race_before_flatten" ] || [ "$mode" = "writer_race_before_flatten_same_count_update" ] || [ "$mode" = "writer_race_before_flatten_mixed_insert_update" ]; } && [ "$(current_head)" = "headcommit" ]; then
      calls_file="$state_file.prereset-head-calls"
      calls=0
      if [ -f "$calls_file" ]; then
        calls="$(cat "$calls_file")"
      fi
      calls=$((calls + 1))
      printf '%%s\n' "$calls" > "$calls_file"
      if [ "$calls" -ge 3 ]; then
        print_cell writercommit
        exit 0
      fi
    fi
    # writer_race_during_verify: a writer commits during/after the post-flatten
    # verify. The flatten advances HEAD to compactcommit; the 1st HEAD probe at
    # compactcommit is the flatten_head probe and the 2nd is the post-verify
    # probe, which reports writercommit so HEAD has moved past the flatten's own
    # commit. verify_counts still sees compactcommit (gain+drift) because it does
    # not probe HEAD and the "$(current_head)" gates read the real state.
    if { [ "$mode" = "writer_race_during_verify" ] || [ "$mode" = "writer_race_db_hash_during_verify" ] || [ "$mode" = "writer_race_with_mixed_same_count_hash_drift" ] || [ "$mode" = "row_count_decreases_with_writer_race" ] || [ "$mode" = "same_count_hash_drift_with_writer_race" ] || [ "$mode" = "writer_race_same_count_hash_drift_only" ] || [ "$mode" = "writer_race_same_count_hash_drift_diff_fails" ] || [ "$mode" = "writer_race_after_db_hash" ]; } && [ "$no_writer_head" != "1" ] && [ "$(current_head)" = "compactcommit" ]; then
      calls_file="$state_file.postverify-head-calls"
      calls=0
      if [ -f "$calls_file" ]; then
        calls="$(cat "$calls_file")"
      fi
      calls=$((calls + 1))
      printf '%%s\n' "$calls" > "$calls_file"
      if [ "$mode" = "writer_race_after_db_hash" ] && [ "$calls" -ge 5 ]; then
        print_cell writercommit
        exit 0
      fi
      if [ "$mode" != "writer_race_after_db_hash" ] && [ "$calls" -ge 2 ]; then
        print_cell writercommit
        exit 0
      fi
    fi
    print_cell "$(current_head)"
    exit 0
    ;;
  *"FROM dolt_log l JOIN dolt_commit_ancestors a ON a.commit_hash = l.commit_hash WHERE a.parent_hash IS NULL"*)
    if [ "$mode" = "root_commit_failure" ]; then
      printf 'root commit exploded\n' >&2
      exit 46
    fi
    print_cell rootcommit
    exit 0
    ;;
  *"DOLT_HASHOF_DB"*)
    case "$mode" in
      absorbed_ws_db_hash_drift|absorbed_ws_db_hash_drift_system_table|first_commit_probe_table_db_hash_drift|first_commit_table_nonadditive_diff|first_commit_table_diff_probe_failure|absorbed_ws_plus_first_commit_drift|dropped_ignored_table_db_hash_drift)
        # Standing uncommitted working-set state absorbed by the flatten's -Am:
        # the committed root legitimately differs across the flatten while HEAD
        # never moves and every per-table working-set hash stays stable. The
        # first_commit_* modes drift the same way because the flatten
        # first-commits a never-committed table.
        if [ "$(current_head)" = "compactcommit" ]; then
          print_cell hash-root-after-absorb
        else
          print_cell hash-root-before
        fi
        exit 0
        ;;
    esac
    if [ "$mode" = "ignored_table_db_hash_drift" ]; then
      case "$query" in
        *"DOLT_HASHOF_DB('HEAD')"*)
          # Committed root: stable across the flatten (no versioned change).
          print_cell "$(current_hash)"
          ;;
        *)
          # Bare working-set hash: drifts between preflight and postflight
          # because the ignored table churns, with no commit and no HEAD move.
          calls_file="$state_file.bare-db-hash-calls"
          calls=0
          if [ -f "$calls_file" ]; then
            calls="$(cat "$calls_file")"
          fi
          calls=$((calls + 1))
          printf '%%s\n' "$calls" > "$calls_file"
          if [ "$calls" -gt 1 ]; then
            print_cell hash-workingset-drift
          else
            print_cell hash-workingset-base
          fi
          ;;
      esac
      exit 0
    fi
    if [ "$mode" = "db_hash_failure" ]; then
      printf 'db hash exploded\n' >&2
      exit 48
    fi
    if [ "$mode" = "db_hash_empty" ]; then
      print_cell ""
      exit 0
    fi
    if [ "$mode" = "db_hash_empty_after_flatten" ] && [ "$(current_head)" = "compactcommit" ]; then
      print_cell ""
      exit 0
    fi
    if { [ "$mode" = "writer_race_after_postverify_before_db_hash" ] || [ "$mode" = "writer_race_db_hash_empty_pre_probe" ]; } && [ "$(current_head)" = "compactcommit" ]; then
      set_head writercommit
      set_hash hash-after-writer
      print_cell hash-after-writer
      exit 0
    fi
    # row_count_gain_with_stable_hashes models the narrow probe-ordering race
    # where the preflight row count is stale but the preflight value hashes
    # already match the post-flatten values.
    print_cell "$(current_hash)"
    exit 0
    ;;
  *"DOLT_HASHOF_TABLE('beads')"*)
    if [ "$mode" = "table_hash_empty" ]; then
      print_cell ""
      exit 0
    fi
    if [ "$mode" = "table_hash_empty_after_flatten" ] && [ "$(current_head)" = "compactcommit" ]; then
      print_cell ""
      exit 0
    fi
    if { [ "$mode" = "row_count_and_hash_diverges" ] || [ "$mode" = "same_table_replacement_with_row_gain" ] || [ "$mode" = "mixed_row_count_gain_and_same_count_hash_drift" ] || [ "$mode" = "writer_race_before_flatten" ] || [ "$mode" = "remote_writer_race_before_flatten" ] || [ "$mode" = "writer_race_during_verify" ] || [ "$mode" = "writer_race_with_mixed_same_count_hash_drift" ] || [ "$mode" = "writer_race_before_flatten_mixed_insert_update" ] || [ "$mode" = "row_count_decreases_with_writer_race" ] || [ "$mode" = "row_count_decreases_with_hash_change" ] || [ "$mode" = "same_count_hash_drift_with_writer_race" ]; } && [ "$(current_head)" = "compactcommit" ]; then
      print_cell hash-beads-after-writer
      exit 0
    fi
    if { [ "$mode" = "same_row_count_writer" ] || [ "$mode" = "writer_race_same_count_hash_drift_only" ] || [ "$mode" = "writer_race_same_count_hash_drift_diff_fails" ] || [ "$mode" = "writer_race_before_flatten_same_count_update" ]; } && [ "$(current_head)" = "compactcommit" ]; then
      print_cell hash-beads-after-writer
      exit 0
    fi
    print_cell hash-beads-before
    exit 0
    ;;
  *"DOLT_HASHOF_TABLE('notes')"*)
    if { [ "$mode" = "mixed_row_count_gain_and_same_count_hash_drift" ] || [ "$mode" = "writer_race_with_mixed_same_count_hash_drift" ] || [ "$mode" = "writer_race_before_flatten_mixed_insert_update" ] || [ "$mode" = "same_count_hash_drift_then_probe_failure" ] || [ "$mode" = "probe_failure_then_same_count_hash_drift" ]; } && [ "$(current_head)" = "compactcommit" ]; then
      print_cell hash-notes-after-writer
      exit 0
    fi
    print_cell hash-notes-before
    exit 0
    ;;
  *"DOLT_HASHOF_TABLE('blocked_issues')"*)
    print_cell hash-blocked-issues
    exit 0
    ;;
  *"DOLT_HASHOF_TABLE('wisps')"*)
    if { [ "$mode" = "ignored_table_drift" ] || [ "$mode" = "ignored_committed_table_drift" ]; } && [ "$(current_head)" = "compactcommit" ]; then
      print_cell hash-wisps-after-churn
      exit 0
    fi
    print_cell hash-wisps-before
    exit 0
    ;;
  *"SELECT pattern FROM dolt_ignore WHERE ignored"*)
    # ignored_committed_table_drift: wisps was force-inlined into HEAD by a
    # dolt#11131 heal but is still dolt_ignore'd — the fix must detect this and
    # exclude wisps from flatten verification (#3541).
    case "$mode:$writer_window" in
      ignored_committed_table_drift:*|dropped_ignored_table_db_hash_drift:*|*:ignored_table)
        print_cell wisps
        ;;
      *)
        print_cells
        ;;
    esac
    exit 0
    ;;
  *"FROM dolt_status WHERE table_name = 'dolt_ignore' AND staged = 1"*)
    case "$mode" in
      dirty_dolt_ignore_preflight|dirty_dolt_ignore_commit_failure)
        print_cell 1
        ;;
      *)
        print_cell 0
        ;;
    esac
    exit 0
    ;;
  *"FROM dolt_status WHERE table_name = 'dolt_ignore'"*)
    # dirty_dolt_ignore_preflight: gc's health probe registered its probe table
    # in dolt_ignore and left the row uncommitted, so the flatten's -Am would
    # first-commit dolt_ignore itself. The *_failure modes start from the same
    # dirty state but break the preamble that versions it.
    case "$mode" in
      dirty_dolt_ignore_preflight|dirty_dolt_ignore_add_failure|dirty_dolt_ignore_commit_failure)
        print_cell 1
        ;;
      *)
        print_cell 0
        ;;
    esac
    exit 0
    ;;
  *"DOLT_ADD('dolt_ignore')"*)
    if [ "$mode" = "dirty_dolt_ignore_add_failure" ]; then
      printf 'dolt_ignore staging refused\n' >&2
      exit 56
    fi
    exit 0
    ;;
  *"DOLT_COMMIT('-m', 'compaction: version dolt_ignore')"*)
    if [ "$mode" = "dirty_dolt_ignore_commit_failure" ]; then
      printf 'dolt_ignore commit refused\n' >&2
      exit 57
    fi
    set_head ignorecommit
    exit 0
    ;;
  *"SHOW TABLES AS OF"*|*"information_schema.tables"*)
    # The writer_window table is committed and live, so both queries list it;
    # dropped_table lists only beads, the writer's drop being in both lists.
    case "$writer_window" in
      reverted_table|schema_only_table|resurrected_row|resurrected_table)
        print_cells beads notes
        exit 0
        ;;
      ignored_table)
        print_cells beads wisps
        exit 0
        ;;
    esac
    # ignored_table_* modes model the production hq incident: "wisps" is a
    # dolt_ignore'd working-set-only table — visible in information_schema
    # but absent from every commit root, so SHOW TABLES AS OF omits it.
    if [ "$mode" = "ignored_table_drift" ] || [ "$mode" = "ignored_table_db_hash_drift" ]; then
      case "$query" in
        *"SHOW TABLES AS OF"*)
          print_cell beads
          ;;
        *)
          print_cells beads wisps
          ;;
      esac
      exit 0
    fi
    # ignored_committed_table_drift models a force-healed store (#3541): wisps
    # was inlined into HEAD by DOLT_ADD('--force',...)+commit, so SHOW TABLES
    # AS OF HEAD returns it — unlike the normal ignored_table_drift case where
    # wisps is absent from every commit root. Both queries return wisps here.
    if [ "$mode" = "ignored_committed_table_drift" ] || [ "$mode" = "dropped_ignored_table_db_hash_drift" ]; then
      print_cells beads wisps
      exit 0
    fi
    # first_commit_* modes model the daa incident (2026-08-04): gc's read-only
    # health probe creates __gc_read_only_probe in the working set and never
    # commits it, so information_schema returns it but SHOW TABLES AS OF HEAD
    # does not — and the flatten's -Am first-commits it.
    case "$mode" in
      first_commit_probe_table_db_hash_drift|first_commit_table_nonadditive_diff|first_commit_table_diff_probe_failure|absorbed_ws_plus_first_commit_drift)
        case "$query" in
          *"SHOW TABLES AS OF"*)
            print_cell beads
            ;;
          *)
            print_cells beads __gc_read_only_probe
            ;;
        esac
        exit 0
        ;;
    esac
    if [ "$mode" = "table_discovery_failure" ]; then
      printf 'information_schema unavailable\n' >&2
      exit 43
    fi
    if [ "$mode" = "post_flatten_table_list_failure" ] && [ "$(current_head)" = "compactcommit" ]; then
      printf 'information_schema unavailable after flatten\n' >&2
      exit 43
    fi
    if [ "$mode" = "invalid_table_name" ]; then
      print_cell 'bad/name'
      exit 0
    fi
    if [ "$mode" = "post_flatten_table_appears" ] && [ "$(current_head)" = "compactcommit" ]; then
      print_cells beads notes
      exit 0
    fi
    if [ "$mode" = "post_flatten_invalid_table_name" ] && [ "$(current_head)" = "compactcommit" ]; then
      print_cells beads 'bad/name'
      exit 0
    fi
    if [ "$mode" = "table_name_clobber" ]; then
      print_cell blocked_issues
      exit 0
    fi
    if [ "$mode" = "mixed_row_count_gain_and_same_count_hash_drift" ] || [ "$mode" = "writer_race_with_mixed_same_count_hash_drift" ] || [ "$mode" = "writer_race_before_flatten_mixed_insert_update" ]; then
      print_cells beads notes
      exit 0
    fi
    if [ "$mode" = "same_count_hash_drift_then_probe_failure" ]; then
      print_cells notes beads
      exit 0
    fi
    if [ "$mode" = "probe_failure_then_same_count_hash_drift" ]; then
      print_cells beads notes
      exit 0
    fi
    print_cell beads
    exit 0
    ;;
  *"DOLT_DIFF("*"'wisps')"*)
    # Same ordering requirement as the probe-table arm below: this query's
    # text also matches the generic "SELECT COUNT(*) FROM" arm, so it must be
    # dispatched first.
    # The flatten commit DROPS a dolt_ignore'd table, so its content diff
    # reports deletions: never added-only, by construction.
    print_cell 1
    exit 0
    ;;
  *"DOLT_DIFF("*"'__gc_read_only_probe')"*)
    # Must stay ordered before the generic "SELECT COUNT(*) FROM"*"beads"*
    # arm below: this query's text also contains "SELECT COUNT(*) FROM" and,
    # once the table argument is 'beads' (see next arm), also "beads" — case
    # is first-match-wins, so the DOLT_DIFF arms have to come first or the
    # generic row-count arm silently swallows them.
    # Content diff of the table the flatten first-committed. A table absent
    # from the pre-flatten committed root reports every row as added.
    case "$mode" in
      first_commit_probe_table_db_hash_drift|absorbed_ws_plus_first_commit_drift)
        print_cell 0
        ;;
      first_commit_table_nonadditive_diff)
        print_cell 1
        ;;
      first_commit_table_diff_probe_failure)
        printf 'probe table diff unavailable\n' >&2
        exit 55
        ;;
      *)
        printf 'unexpected DOLT_DIFF query: %%s\n' "$query" >&2
        exit 64
        ;;
    esac
    exit 0
    ;;
  *"DOLT_DIFF("*"'notes')"*)
    # Same ordering requirement as the probe-table arm above: dispatch before
    # the generic "SELECT COUNT(*) FROM"*"notes"* row-count arm.
    # Content diff of the same-count drifted table in the mixed INSERT+UPDATE
    # writer race: the mixed defer requires it to be additive-only.
    case "$mode" in
      writer_race_with_mixed_same_count_hash_drift)
        if [ "$mixed_notes_diff_nonadditive" = "1" ]; then
          print_cell 1
        else
          print_cell 0
        fi
        ;;
      writer_race_before_flatten_mixed_insert_update)
        # The pre-reset writer's UPDATE is folded into the flatten: modified
        # from the snapshot, unchanged from the pre-reset writer HEAD (its
        # pinned branch, or the raw hash when nothing pinned it).
        case "$query" in
          *"'writercommit'"*|*"'__gc_compact_prereset_beads'"*) print_cell 0 ;;
          *) print_cell 1 ;;
        esac
        ;;
      writer_race_before_flatten_same_count_update)
        # writer_window=reverted_table: the flatten reverted the pre-reset
        # writer's notes UPDATE to the snapshot value, so the table is
        # unchanged from the snapshot and modified from the pre-reset HEAD.
        # schema_only_table changed no notes row, and the row resurrected_row
        # put back is an added row from the pre-reset HEAD. A table the writer
        # dropped is never diffed: Dolt fails "table not found" on it.
        case "$writer_window:$query" in
          reverted_table:*"'writercommit'"*|reverted_table:*"'__gc_compact_prereset_beads'"*) print_cell 1 ;;
          reverted_table:*|schema_only_table:*|resurrected_row:*) print_cell 0 ;;
          *)
            printf 'unexpected DOLT_DIFF query: %%s\n' "$query" >&2
            exit 64
            ;;
        esac
        ;;
      *)
        printf 'unexpected DOLT_DIFF query: %%s\n' "$query" >&2
        exit 64
        ;;
    esac
    exit 0
    ;;
  *"DOLT_DIFF("*"'beads')"*)
    # Same ordering requirement as the probe-table arm above: this query's
    # text also matches "SELECT COUNT(*) FROM"*"beads"*, so it must be
    # dispatched before that generic arm.
    # Content diff of table "beads" between the pre-flight snapshot HEAD and
    # the flatten's own commit, used to prove same-count value-hash drift is
    # a concurrent writer's UPDATE rather than corruption (gastownhall/gascity
    # same-count-hash-drift defer). A zero count means the flatten commit
    # itself never touched the table's rows.
    case "$mode" in
      writer_race_same_count_hash_drift_only|same_count_hash_drift_with_writer_race|writer_race_with_mixed_same_count_hash_drift)
        print_cell 0
        ;;
      writer_race_before_flatten_mixed_insert_update)
        # The gained+drifted table in the pre-reset mixed race: the writer's
        # INSERT plus an UPDATE of a pre-existing row, folded into the flatten.
        case "$query" in
          *"'writercommit'"*|*"'__gc_compact_prereset_beads'"*) print_cell 0 ;;
          *) print_cell 1 ;;
        esac
        ;;
      writer_race_same_count_hash_drift_diff_fails)
        print_cell 1
        ;;
      writer_race_before_flatten_same_count_update)
        # The writer's committed UPDATE landed before the reset, so the
        # flatten commit absorbed it: diffed from the pre-flight snapshot the
        # table shows that one modified row, while diffed from the pre-reset
        # writer HEAD (its pinned branch or raw hash) the flatten changed
        # nothing (unless diff_fault says the flatten itself rewrote a row or
        # the probe fails).
        case "$diff_fault:$query" in
          probe_failure:*)
            printf 'flatten-window diff unavailable\n' >&2
            exit 58
            ;;
          modified:*) print_cell 1 ;;
          *"'writercommit'"*|*"'__gc_compact_prereset_beads'"*) print_cell 0 ;;
          *) print_cell 1 ;;
        esac
        ;;
      *)
        printf 'unexpected DOLT_DIFF query: %%s\n' "$query" >&2
        exit 64
        ;;
    esac
    exit 0
    ;;
  *"SELECT COUNT(*) FROM"*"blocked_issues"*)
    if [ "$db" = "blocked_issues" ]; then
      printf 'database not found: blocked_issues\n' >&2
      exit 1049
    fi
    print_cell 10
    exit 0
    ;;
  *"SELECT COUNT(*) FROM"*"notes"*)
    print_cell 10
    exit 0
    ;;
  *"SELECT COUNT(*) FROM"*"wisps"*)
    if { [ "$mode" = "ignored_table_drift" ] || [ "$mode" = "ignored_committed_table_drift" ]; } && [ "$(current_head)" = "compactcommit" ]; then
      print_cell 11
      exit 0
    fi
    print_cell 10
    exit 0
    ;;
  *"SELECT COUNT(*) FROM"*"beads"*)
    if [ "$mode" = "row_count_failure" ]; then
      printf 'row count exploded\n' >&2
      exit 47
    fi
    calls=0
    if [ -n "$count_file" ] && [ -f "$count_file" ]; then
      calls="$(cat "$count_file")"
    fi
    calls=$((calls + 1))
    if [ -n "$count_file" ]; then
      printf '%%s\n' "$calls" > "$count_file"
    fi
    if { [ "$mode" = "row_count_failure_after_flatten" ] || [ "$mode" = "same_count_hash_drift_then_probe_failure" ] || [ "$mode" = "probe_failure_then_same_count_hash_drift" ]; } && [ "$calls" -gt 1 ]; then
      printf 'row count exploded after flatten\n' >&2
      exit 47
    fi
    if { [ "$mode" = "row_count_gain_with_stable_hashes" ] || [ "$mode" = "row_count_gain_with_db_hash_drift" ] || [ "$mode" = "row_count_and_hash_diverges" ] || [ "$mode" = "same_table_replacement_with_row_gain" ] || [ "$mode" = "mixed_row_count_gain_and_same_count_hash_drift" ] || [ "$mode" = "writer_race_before_flatten" ] || [ "$mode" = "remote_writer_race_before_flatten" ] || [ "$mode" = "writer_race_during_verify" ] || [ "$mode" = "writer_race_db_hash_during_verify" ] || [ "$mode" = "writer_race_with_mixed_same_count_hash_drift" ] || [ "$mode" = "writer_race_before_flatten_mixed_insert_update" ]; } && [ "$calls" -gt 1 ]; then
      print_cell 11
    elif { [ "$mode" = "row_count_decreases" ] || [ "$mode" = "row_count_decreases_with_writer_race" ] || [ "$mode" = "row_count_decreases_with_hash_change" ]; } && [ "$calls" -gt 1 ]; then
      print_cell 9
    else
      print_cell 10
    fi
    exit 0
    ;;
  *"DOLT_DIFF_STAT"*)
    if [ "$mode" = "table_discovery_failure" ]; then
      printf 'diff stat table discovery unavailable\n' >&2
      exit 43
    fi
    # flatten_kept_writer_changes: the rows deleted from the pinned snapshot
    # up to the flatten commit and up to P (the pinned pre-reset branch, or
    # its raw hash). The pre-reset writer deleted none, except under
    # writer_window=resurrected_row, where it deleted a notes row the flatten
    # put back: one deleted row up to P, none up to the flatten commit.
    case "$mode:$query" in
      writer_race_before_flatten_same_count_update:*"SUM(rows_deleted), 0) FROM DOLT_DIFF_STAT('__gc_compact_preflight_beads', "*|writer_race_before_flatten_mixed_insert_update:*"SUM(rows_deleted), 0) FROM DOLT_DIFF_STAT('__gc_compact_preflight_beads', "*|quarantine_autoclear_confined:*"SUM(rows_deleted), 0) FROM DOLT_DIFF_STAT('__gc_compact_preflight_beads', "*)
        case "$writer_window:$query" in
          resurrected_row:*"'__gc_compact_prereset_beads', 'notes')"*|resurrected_row:*"'writercommit', 'notes')"*) print_cell 1 ;;
          *) print_cell 0 ;;
        esac
        exit 0
        ;;
    esac
    if [ "$mode" = "absorbed_ws_db_hash_drift" ]; then
      # Production hq 2026-09-17 (ga-f5n): flatten orphans the preflight
      # commit, auto-GC collects it, and DOLT_DIFF_STAT fails with
      # "target commit not found" unless compact pinned that commit first.
      if [ ! -f "${state_file}.preflight-pin" ]; then
        printf 'target commit not found\n' >&2
        exit 1
      fi
      print_cell beads
      exit 0
    fi
    if [ "$mode" = "absorbed_ws_db_hash_drift_system_table" ]; then
      print_cell dolt_schemas
      exit 0
    fi
    if [ "$mode" = "dropped_ignored_table_db_hash_drift" ]; then
      print_cell wisps
      exit 0
    fi
    case "$mode" in
      first_commit_probe_table_db_hash_drift|first_commit_table_nonadditive_diff|first_commit_table_diff_probe_failure)
        print_cell __gc_read_only_probe
        exit 0
        ;;
      absorbed_ws_plus_first_commit_drift)
        print_cells beads __gc_read_only_probe
        exit 0
        ;;
    esac
    if [ "$mode" = "quarantine_autoclear_empty_window" ]; then
      # The recorded flatten window changed no row: Dolt prints no table for
      # an empty DOLT_DIFF_STAT.
      exit 0
    fi
    if [ "$mode" = "quarantine_autoclear_confined" ] || [ "$mode" = "pending_gc_marker_disappears" ] || [ "$mode" = "pending_gc_marker_disappears_remote" ]; then
      case "$query" in
        *"rows_deleted"*|*"rows_modified"*)
          print_cell 0
          ;;
        *)
          print_cell beads
          ;;
      esac
      exit 0
    fi
    if [ "$mode" = "quarantine_autoclear_after_writer_update" ]; then
      case "$query" in
        *"rows_modified"*"'writercommit'"*)
          print_cell 1
          ;;
        *"rows_deleted"*|*"rows_modified"*)
          print_cell 0
          ;;
        *)
          print_cell beads
          ;;
      esac
      exit 0
    fi
    if [ "$mode" = "quarantine_autoclear_outside_known_tables" ]; then
      case "$query" in
        *"rows_deleted"*"'ghost_table'"*)
          print_cell 1
          ;;
        *"rows_modified"*"'ghost_table'"*)
          print_cell 0
          ;;
        *"rows_deleted"*|*"rows_modified"*)
          print_cell 0
          ;;
        *)
          print_cells beads ghost_table
          ;;
      esac
      exit 0
    fi
    if [ "$mode" = "quarantine_autoclear_content_not_preserved" ]; then
      case "$query" in
        *"rows_deleted"*)
          print_cell 0
          ;;
        *"rows_modified"*)
          print_cell 1
          ;;
        *)
          print_cell beads
          ;;
      esac
      exit 0
    fi
    printf 'unexpected DOLT_DIFF_STAT query: %%s\n' "$query" >&2
    exit 64
    ;;
  *"DOLT_BRANCH('-f', '__gc_compact_preflight_"*)
    # Pre-flight evidence pin (pin_preflight_evidence). Ordered before the
    # pre-reset arm: the same call points the pre-reset branch at the
    # pre-flight HEAD. .prereset-pin holds the commit the pre-reset branch
    # names, the last quoted argument of the call.
    if [ "$mode" = "preflight_pin_failure" ]; then
      printf 'could not create preflight evidence branch\n' >&2
      exit 46
    fi
    printf 'pinned\n' > "${state_file}.preflight-pin"
    case "$query" in
      *"'__gc_compact_prereset_"*)
        pin_target="${query##*\', \'}"
        printf '%%s\n' "${pin_target%%%%\'*}" > "${state_file}.prereset-pin"
        ;;
    esac
    exit 0
    ;;
  *"DOLT_BRANCH"*"__gc_compact_prereset_"*)
    # Pre-reset evidence pin (pin_prereset_evidence) and its unpin.
    case "$query" in
      *"'-D'"*)
        rm -f -- "${state_file}.prereset-pin"
        ;;
      *)
        if [ "$prereset_collected" = "1" ]; then
          printf 'target commit not found\n' >&2
          exit 1
        fi
        pin_target="${query##*\', \'}"
        printf '%%s\n' "${pin_target%%%%\'*}" > "${state_file}.prereset-pin"
        ;;
    esac
    exit 0
    ;;
  *"DOLT_BRANCH"*"-D"*)
    rm -f -- "${state_file}.preflight-pin"
    exit 0
    ;;
  *"DOLT_RESET"*)
    if [[ "$query" == *"--hard"* ]]; then
      set_head headcommit
      exit 0
    fi
    if [ "$mode" = "flatten_failure" ]; then
      printf 'reset exploded\n' >&2
      exit 44
    fi
    if [ "$mode" = "commit_failure_after_reset" ]; then
      set_head rootcommit
      printf 'commit rejected after reset\n' >&2
      exit 44
    fi
    if [ "$mode" = "commit_failure_after_external_head_advance" ]; then
      set_head writercommit
      printf 'commit rejected after external writer advanced HEAD\n' >&2
      exit 44
    fi
    if [ "$mode" = "gc_read_timeout_after_slow_flatten" ]; then
      sleep 3
    fi
    set_head compactcommit
    if [ "$mode" = "same_row_count_writer" ]; then
      set_hash hash-after-writer
    fi
    if [ "$mode" = "row_count_gain_with_db_hash_drift" ] || [ "$mode" = "same_count_db_hash_drift" ] || [ "$mode" = "row_count_and_hash_diverges" ] || [ "$mode" = "same_table_replacement_with_row_gain" ] || [ "$mode" = "writer_race_db_hash_during_verify" ]; then
      set_hash hash-after-writer
    fi
    exit 0
    ;;
  *"DOLT_GC"*)
    if [ "$mode" = "remote_gc_failure_once" ]; then
      calls_file="$state_file.gc-calls"
      calls=0
      if [ -f "$calls_file" ]; then
        calls="$(cat "$calls_file")"
      fi
      calls=$((calls + 1))
      printf '%%s\n' "$calls" > "$calls_file"
      if [ "$calls" -eq 1 ]; then
        printf 'gc exploded once\n' >&2
        exit 45
      fi
    fi
    if [ "$mode" = "gc_failure" ]; then
      printf 'gc exploded\n' >&2
      exit 45
    fi
    if [ "$mode" = "gc_read_timeout_slow" ]; then
      sleep 2
    fi
    if [ "$mode" = "gc_read_timeout" ] || [ "$mode" = "gc_read_timeout_slow" ] || [ "$mode" = "gc_read_timeout_after_slow_flatten" ]; then
      printf "error on line 1 for query CALL DOLT_GC('--full'): Error 1105 (HY000): Error in SaveHashes call: SaveHashes, error calling getManyCompressed: context canceled\n" >&2
      exit 1
    fi
    if [ "$mode" = "gc_connection_closed" ]; then
      printf "error on line 1 for query CALL DOLT_GC('--full'): Error 1105 (HY000): connection was closed\n" >&2
      exit 1
    fi
    if [ "$mode" = "gc_row_read_wait" ]; then
      printf "error on line 1 for query CALL DOLT_GC('--full'): Error 1105 (HY000): row read wait bigger than connection timeout\n" >&2
      exit 1
    fi
    rm -rf -- "${GC_DOLT_DATA_DIR:-}/$db/.dolt/noms/oldgen"
    exit 0
    ;;
  *"DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')"*)
    if [ "$mode" = "remote_push_failure" ] || [ "$mode" = "remote_empty_head_push_failure" ]; then
      printf 'push unavailable\n' >&2
      exit 53
    fi
    record_push origin main
    exit 0
    ;;
  *"DOLT_PUSH('--force', '--set-upstream', 'origin', 'gascity-3')"*)
    record_push origin gascity-3
    exit 0
    ;;
  *"DOLT_PUSH('--force', '--set-upstream', 'origin', 'gascity-3:trunk')"*)
    record_push origin trunk
    exit 0
    ;;
  *"DOLT_PUSH('--force', '--set-upstream', 'origin', 'main:gascity-3')"*)
    if [ "$mode" = "remote_push_failure" ] || [ "$mode" = "remote_empty_head_push_failure" ]; then
      printf 'push unavailable\n' >&2
      exit 53
    fi
    record_push origin gascity-3
    exit 0
    ;;
  *"DOLT_PUSH('--force', '--set-upstream', 'backup', 'main')"*)
    if [ "$mode" = "backup_remote_push_failure" ]; then
      printf 'push unavailable\n' >&2
      exit 53
    fi
    record_push backup main
    exit 0
    ;;
esac
printf 'unexpected query: %%s\n' "$query" >&2
exit 64
`, shellQuote(logPath)))
	return logPath
}

func TestCompactScriptSkipsBelowThresholdWithoutFlattening(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "below_threshold", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "below_threshold=500") {
		t.Fatalf("output missing below-threshold skip:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(data), "DOLT_RESET") || strings.Contains(string(data), "DOLT_COMMIT") {
		t.Fatalf("below-threshold compact must not flatten:\n%s", data)
	}
}

func TestCompactScriptDefaultThresholdIs2000(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success")
	if err != nil {
		t.Fatalf("compact failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "below_threshold=2000") {
		t.Fatalf("output missing default 2000 threshold:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(data), "DOLT_RESET") || strings.Contains(string(data), "DOLT_COMMIT") {
		t.Fatalf("default-threshold compact must not flatten a 600-commit db:\n%s", data)
	}
}

func TestCompactScriptToleratesSlowRigListDiscovery(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	// `gc rig list --json` regularly takes longer than the old 5s discovery
	// bound on busy hosts. When the bound expires the script silently falls
	// back to a city-only filesystem scan that misses external rig
	// databases, so they are never compacted (gascity#2740). Answer after
	// 7s and require discovery to still use the rig list.
	writeExecutable(t, filepath.Join(fixture.binDir, "gc"), `#!/bin/sh
if [ "${1:-}" = "rig" ] && [ "${2:-}" = "list" ]; then
  sleep 7
  printf '{"rigs":[]}\n'
  exit 0
fi
exit 0
`)
	out, err := fixture.run(t, "success")
	if err != nil {
		t.Fatalf("compact failed: %v\n%s", err, out)
	}
	if strings.Contains(out, "falling back to local filesystem metadata scan") {
		t.Fatalf("rig list answering within 30s must not trigger the filesystem fallback:\n%s", out)
	}
}

func TestCompactScriptFlattensAndVerifies(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "commits=600->600") || !strings.Contains(out, "— ok") {
		t.Fatalf("output missing success summary:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	for _, want := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_GC"} {
		if !strings.Contains(log, want) {
			t.Fatalf("dolt log missing %s:\n%s", want, log)
		}
	}
}

// Flatten soft-resets to the root commit, which orphans the preflight HEAD.
// Auto-GC then collects it, so later DOLT_DIFF_STAT(preflight, flatten) fails
// with "target commit not found" (hq 2026-09-17 / ga-f5n). Compact must pin
// that commit to a Dolt branch before the mutating reset.
func TestCompactScriptPinsPreflightHeadBeforeFlatten(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact failed: %v\n%s", err, out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	wantPin := "CALL DOLT_BRANCH('-f', '" + compactPreflightEvidenceRefBeads + "', 'headcommit')"
	if !strings.Contains(log, wantPin) {
		t.Fatalf("compact must pin the preflight HEAD before flatten:\n%s", log)
	}
	assertCompactQueryBefore(t, log, wantPin, "DOLT_RESET")
	// The same call points the pre-reset branch at the preflight HEAD, and with
	// HEAD stable up to the reset nothing moves it to a pre-reset commit.
	wantPreReset := "CALL DOLT_BRANCH('-f', '" + compactPreResetEvidenceRefBeads + "', 'headcommit')"
	if at := compactLogQueryIndex(log, wantPreReset); at < 0 || at != compactLogQueryIndex(log, wantPin) {
		t.Fatalf("the preflight pin must point the pre-reset branch at the preflight HEAD in the same call (%s):\n%s", wantPreReset, log)
	}
	if got := strings.Count(log, "CALL DOLT_BRANCH('-f', '"+compactPreResetEvidenceRefBeads+"'"); got != 1 {
		t.Fatalf("with HEAD stable up to the reset there is no pre-reset commit to pin, got %d pre-reset pins:\n%s", got, log)
	}
}

func TestCompactScriptDeletesPreflightPinAfterSuccessfulGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact failed: %v\n%s", err, out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	wantDelete := "CALL DOLT_BRANCH('-D', '" + compactPreflightEvidenceRefBeads + "')"
	if !strings.Contains(log, wantDelete) {
		t.Fatalf("successful flatten+GC must drop the preflight evidence branch:\n%s", log)
	}
	assertCompactQueryBefore(t, log, "DOLT_RESET", wantDelete)
	assertCompactQueryBefore(t, log, wantDelete, "DOLT_GC")
	// An earlier run that deferred on a writer race leaves its pre-reset pin
	// behind, so the drop does not depend on this run having pinned one.
	wantPreResetDelete := "CALL DOLT_BRANCH('-D', '" + compactPreResetEvidenceRefBeads + "')"
	assertCompactQueryBefore(t, log, "DOLT_RESET", wantPreResetDelete)
	assertCompactQueryBefore(t, log, wantPreResetDelete, "DOLT_GC")
}

func TestCompactScriptKeepsPreflightPinWhenQuarantining(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "same_table_replacement_with_row_gain", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite same-table row-count gain with value-hash drift:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	wantPin := "CALL DOLT_BRANCH('-f', '" + compactPreflightEvidenceRefBeads + "', 'headcommit')"
	if !strings.Contains(log, wantPin) {
		t.Fatalf("quarantine path must still pin preflight evidence:\n%s", log)
	}
	if strings.Contains(log, "CALL DOLT_BRANCH('-D'") {
		t.Fatalf("quarantine must keep the preflight evidence branch for manual DOLT_DIFF_STAT:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	assertCompactMarkerHasEvidence(t, marker,
		"flatten_preflight_ref="+compactPreflightEvidenceRefBeads,
	)
}

// The quarantine auto-clear proof must DOLT_DIFF_STAT from the pinned
// evidence branch the marker names, not the raw preflight hash flatten
// orphaned (ga-f5n), and must drop the pin once preservation is proven. A
// marker naming any other branch is not trusted: the proof falls back to the
// recorded preflight hash.
func TestCompactScriptAutoClearDiffsFromPinnedPreflightRef(t *testing.T) {
	for _, tc := range []struct {
		name         string
		markerRef    string
		wantDiffFrom string
	}{
		{"pinned_ref", "", compactPreflightEvidenceRefBeads},
		{"foreign_ref_falls_back_to_hash", "__gc_compact_preflight_other", "headcommit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			firstOut, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err == nil {
				t.Fatalf("cycle 1 should have quarantined, but compact succeeded:\n%s", firstOut)
			}
			marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
			if got := compactMarkerValue(t, marker, "flatten_preflight_ref"); got != compactPreflightEvidenceRefBeads {
				t.Fatalf("marker flatten_preflight_ref = %q, want %q", got, compactPreflightEvidenceRefBeads)
			}
			if got := compactMarkerValue(t, marker, "flatten_preflight_head"); got != "headcommit" {
				t.Fatalf("marker flatten_preflight_head = %q, want headcommit", got)
			}
			if tc.markerRef != "" {
				data, err := os.ReadFile(marker)
				if err != nil {
					t.Fatalf("read marker: %v", err)
				}
				rewritten := strings.Replace(string(data),
					"flatten_preflight_ref="+compactPreflightEvidenceRefBeads,
					"flatten_preflight_ref="+tc.markerRef, 1)
				if err := os.WriteFile(marker, []byte(rewritten), 0o644); err != nil {
					t.Fatalf("rewrite marker: %v", err)
				}
			}
			cycleOneLog, err := os.ReadFile(fixture.doltLog)
			if err != nil {
				t.Fatalf("read dolt log: %v", err)
			}

			secondOut, err := fixture.run(t, "quarantine_autoclear_confined", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err != nil {
				t.Fatalf("cycle 2 should auto-clear: %v\n%s", err, secondOut)
			}
			if !strings.Contains(secondOut, "quarantine marker auto-cleared") {
				t.Fatalf("output missing auto-clear notice:\n%s", secondOut)
			}
			data, err := os.ReadFile(fixture.doltLog)
			if err != nil {
				t.Fatalf("read dolt log: %v", err)
			}
			cycleTwoLog := strings.TrimPrefix(string(data), string(cycleOneLog))
			wantDiff := "DOLT_DIFF_STAT('" + tc.wantDiffFrom + "', "
			if !strings.Contains(cycleTwoLog, wantDiff) {
				t.Fatalf("auto-clear proof must diff from %q:\n%s", tc.wantDiffFrom, cycleTwoLog)
			}
			wantDelete := "CALL DOLT_BRANCH('-D', '" + compactPreflightEvidenceRefBeads + "')"
			wantPin := "CALL DOLT_BRANCH('-f', '" + compactPreflightEvidenceRefBeads + "', "
			assertCompactQueryBefore(t, cycleTwoLog, wantDiff, wantDelete)
			assertCompactQueryBefore(t, cycleTwoLog, wantDelete, wantPin)
		})
	}
}

func TestCompactScriptAbortsFlattenWhenPreflightPinFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "preflight_pin_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite failing to pin preflight evidence:\n%s", out)
	}
	if !strings.Contains(out, "failed to pin preflight HEAD") {
		t.Fatalf("output missing preflight pin failure:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	if strings.Contains(log, "DOLT_RESET") {
		t.Fatalf("flatten must not run when the preflight evidence pin fails:\n%s", log)
	}
}

func TestCompactScriptRefetchesAndForcePushesRemote(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote=origin") {
		t.Fatalf("output missing remote-awareness marker:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	for _, want := range []string{
		"CALL DOLT_FETCH('origin')",
		"SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/origin/main'",
		"CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("dolt log missing %q:\n%s", want, log)
		}
	}
	if strings.Count(log, "CALL DOLT_FETCH('origin')") < 2 {
		t.Fatalf("compact should re-fetch immediately before remote push:\n%s", log)
	}
}

func TestCompactScriptPushesActiveBranchToRemote(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_active_branch", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote=origin pushed compacted gascity-3") {
		t.Fatalf("output missing active-branch remote push success:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	for _, want := range []string{
		"SELECT active_branch()",
		"SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/origin/gascity-3'",
		"CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'gascity-3')",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("dolt log missing %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')") {
		t.Fatalf("compact must not hardcode main for non-main active branch:\n%s", log)
	}
}

func TestCompactScriptUsesRefspecEnvOverrideForRemoteBranch(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_active_branch", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_REFSPEC_BEADS=gascity-3:trunk",
	)
	if err != nil {
		t.Fatalf("compact failed with refspec override: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote=origin pushed compacted trunk") {
		t.Fatalf("output missing refspec remote push success:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	for _, want := range []string{
		"SELECT active_branch()",
		"SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/origin/trunk'",
		"CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'gascity-3:trunk')",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("dolt log missing %q:\n%s", want, log)
		}
	}
}

func TestCompactScriptRejectsRefspecEnvOverrideForDifferentActiveBranch(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_active_branch", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_REFSPEC_BEADS=main:trunk",
	)
	if err == nil {
		t.Fatalf("compact succeeded with mismatched refspec local branch:\n%s", out)
	}
	if !strings.Contains(out, "refspec override local branch=main does not match active branch=gascity-3") {
		t.Fatalf("output missing mismatched refspec error:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	for _, forbidden := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_PUSH"} {
		if strings.Contains(log, forbidden) {
			t.Fatalf("mismatched refspec must block compact before %s:\n%s", forbidden, log)
		}
	}
}

func TestCompactScriptRefspecOptionShapedOverrideFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_REFSPEC_BEADS=--force",
	)
	if err == nil {
		t.Fatalf("compact succeeded with option-shaped refspec override:\n%s", out)
	}
	if !strings.Contains(out, "invalid refspec override") {
		t.Fatalf("output missing invalid refspec override error:\n%s", out)
	}
}

func TestCompactScriptWarnsWhenActiveBranchFallbacksToMain(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_invalid_active_branch", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact failed after active-branch fallback: %v\n%s", err, out)
	}
	if !strings.Contains(out, "WARN: active branch unresolved; falling back to main") {
		t.Fatalf("output missing active-branch fallback warning:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')") {
		t.Fatalf("fallback should push main after warning:\n%s", log)
	}
}

func TestCompactScriptPrefersOriginWhenMultipleRemotesExist(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "multiple_remotes_with_origin", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact failed with origin available among multiple remotes: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote=origin") {
		t.Fatalf("output missing origin remote selection:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if !strings.Contains(string(data), "DOLT_FETCH('origin')") {
		t.Fatalf("compact did not fetch origin among multiple remotes:\n%s", data)
	}
}

func TestCompactScriptFailsWhenMultipleRemotesLackOrigin(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "multiple_remotes_no_origin", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite ambiguous remotes:\n%s", out)
	}
	if !strings.Contains(out, "multiple remotes found without origin") {
		t.Fatalf("output missing ambiguous remote failure:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	for _, forbidden := range []string{"DOLT_FETCH", "DOLT_RESET", "DOLT_PUSH"} {
		if strings.Contains(string(data), forbidden) {
			t.Fatalf("ambiguous remotes must block compaction before %s:\n%s", forbidden, data)
		}
	}
}

func TestCompactScriptUsesExplicitRemote(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "explicit_backup_remote", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500", "GC_DOLT_COMPACT_REMOTE=backup")
	if err != nil {
		t.Fatalf("compact failed with explicit remote: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote=backup") {
		t.Fatalf("output missing explicit remote selection:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	for _, want := range []string{
		"SELECT COUNT(*) FROM dolt_remotes WHERE name = 'backup'",
		"CALL DOLT_FETCH('backup')",
		"CALL DOLT_PUSH('--force', '--set-upstream', 'backup', 'main')",
	} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("dolt log missing %q:\n%s", want, data)
		}
	}
}

func TestCompactScriptRecordsPendingPushWhenRemoteHeadChangesAfterCompaction(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_advances_before_push", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact should keep local compaction successful when remote HEAD changes before push: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote=origin HEAD changed before push") {
		t.Fatalf("output missing remote compare-and-push marker:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	for _, want := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_GC"} {
		if !strings.Contains(log, want) {
			t.Fatalf("remote compare failure should happen after local compaction %s:\n%s", want, log)
		}
	}
	if strings.Count(log, "CALL DOLT_FETCH('origin')") < 2 {
		t.Fatalf("compact should re-fetch before deciding whether to push:\n%s", log)
	}
	if strings.Contains(log, "DOLT_PUSH") {
		t.Fatalf("remote HEAD drift must block push:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	markerData, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("remote drift after compaction should write pending-push marker: %v", err)
	}
	if !strings.Contains(string(markerData), "remote=origin") ||
		!strings.Contains(string(markerData), "expected_remote_head=headcommit") ||
		!strings.Contains(string(markerData), "expected_remote_head_verified=1") ||
		!strings.Contains(string(markerData), "compacted_from_head=headcommit") {
		t.Fatalf("pending-push marker should preserve pre-drift remote contract:\n%s", markerData)
	}
}

func TestCompactScriptPushesWhenPreflightFetchFailsOnceThenRemoteHeadIsLocal(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_fetch_failure_once", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact should self-heal when post-compaction fetch recovers to a local remote HEAD: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote=origin fetch failed") ||
		!strings.Contains(out, "pushed compacted main") {
		t.Fatalf("output should show fetch recovery and push:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	if strings.Count(log, "CALL DOLT_FETCH('origin')") < 2 {
		t.Fatalf("compact should retry fetch before push:\n%s", log)
	}
	if !strings.Contains(log, "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')") {
		t.Fatalf("recovered fetch should allow remote push:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("successful recovered fetch should not leave pending-push marker, stat err=%v", err)
	}
}

func TestCompactScriptCompactsFromLocalSourceOfTruthWhenRemoteAheadIsUnknown(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_ahead", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact should proceed from local source of truth despite unknown remote HEAD: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote HEAD=remotecommit is not in local history") {
		t.Fatalf("output missing remote divergence notice:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	for _, want := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_GC"} {
		if !strings.Contains(log, want) {
			t.Fatalf("remote divergence should not block local compaction; missing %s:\n%s", want, log)
		}
	}
	if strings.Contains(log, "DOLT_PUSH") {
		t.Fatalf("remote-only commits must block force push:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	markerData, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("remote divergence should write pending-push marker: %v", err)
	}
	if !strings.Contains(string(markerData), "expected_remote_head=remotecommit") ||
		!strings.Contains(string(markerData), "expected_remote_head_verified=0") ||
		!strings.Contains(string(markerData), "compacted_from_head=headcommit") {
		t.Fatalf("pending-push marker should preserve unsafe remote contract:\n%s", markerData)
	}
}

func TestCompactScriptFailsRetryWhenPendingPushRemoteHeadRemainsUnverified(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_ahead", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("initial compact should leave unverified remote push pending: %v\n%s", err, firstOut)
	}

	secondOut, err := fixture.run(t, "remote_ahead", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("pending-push retry succeeded despite still-unverified remote HEAD:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "pending_push=present") ||
		!strings.Contains(secondOut, "manual reconciliation required") {
		t.Fatalf("retry should surface a terminal manual-reconciliation state:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Count(log, "DOLT_RESET") != 1 {
		t.Fatalf("pending-push retry must not flatten again:\n%s", log)
	}
	if strings.Contains(log, "DOLT_PUSH") {
		t.Fatalf("unverified remote retry must not force-push:\n%s", log)
	}
}

func TestCompactScriptKeepsRetryDeferredWhenPendingPushAncestryProbeFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_ahead", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("initial compact should leave unverified remote push pending: %v\n%s", err, firstOut)
	}

	secondOut, err := fixture.run(t, "remote_ancestry_probe_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("pending-push retry should remain deferred when ancestry probe fails: %v\n%s", err, secondOut)
	}
	if !strings.Contains(secondOut, "pending_push=present") ||
		!strings.Contains(secondOut, "ancestry probe failed") {
		t.Fatalf("retry missing deferred ancestry-probe explanation:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Count(log, "DOLT_RESET") != 1 {
		t.Fatalf("pending-push retry must not flatten again:\n%s", log)
	}
	if strings.Contains(log, "DOLT_PUSH") {
		t.Fatalf("failed ancestry probe must not force-push:\n%s", log)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	if _, err := os.Stat(pendingPush); err != nil {
		t.Fatalf("deferred ancestry-probe retry should keep pending-push marker: %v", err)
	}
}

func TestCompactScriptRetriesPendingPushWhenRemoteHeadBecomesLocalLogAncestor(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_ahead", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("initial compact should leave unverified remote push pending: %v\n%s", err, firstOut)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	if _, err := os.Stat(pendingPush); err != nil {
		t.Fatalf("initial compact should write pending-push marker: %v", err)
	}

	secondOut, err := fixture.run(t, "remote_ahead_reconciled", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("pending-push retry should self-heal once remote HEAD is in local history: %v\n%s", err, secondOut)
	}
	if !strings.Contains(secondOut, "is now verified in local history") ||
		!strings.Contains(secondOut, "pushed compacted main") {
		t.Fatalf("retry missing self-heal push explanation:\n%s", secondOut)
	}
	if _, err := os.Stat(pendingPush); !os.IsNotExist(err) {
		t.Fatalf("successful self-healed retry should clear marker, stat err=%v", err)
	}
}

func TestCompactScriptRetriesPendingPushWithRefspecRemoteBranch(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_REFSPEC_BEADS=main:gascity-3",
	)
	if err != nil {
		t.Fatalf("initial compact should leave refspec remote push pending: %v\n%s", err, firstOut)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	marker, err := os.ReadFile(pendingPush)
	if err != nil {
		t.Fatalf("initial compact should write pending-push marker: %v", err)
	}
	if !strings.Contains(string(marker), "local_branch=main") ||
		!strings.Contains(string(marker), "remote_branch=gascity-3") {
		t.Fatalf("pending-push marker should preserve refspec branches:\n%s", marker)
	}

	secondOut, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("pending-push retry should use marker refspec: %v\n%s", err, secondOut)
	}
	if !strings.Contains(secondOut, "pending_push=present") ||
		!strings.Contains(secondOut, "pushed compacted gascity-3") {
		t.Fatalf("retry missing refspec remote push explanation:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if !strings.Contains(string(logData), "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main:gascity-3')") {
		t.Fatalf("pending-push retry should push stored refspec:\n%s", logData)
	}
	if _, err := os.Stat(pendingPush); !os.IsNotExist(err) {
		t.Fatalf("successful refspec retry should clear marker, stat err=%v", err)
	}
}

func TestCompactScriptAbortsWhenHeadKeepsMovingAcrossPreflightRetries(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "head_changes_before_flatten", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite HEAD moving across every preflight retry:\n%s", out)
	}
	if !strings.Contains(out, "HEAD kept moving across 3 preflight attempts") {
		t.Fatalf("compact should explain the bounded preflight abort:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	for _, forbidden := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_GC"} {
		if strings.Contains(log, forbidden) {
			t.Fatalf("continuously moving HEAD should abort before flatten; found %s:\n%s", forbidden, log)
		}
	}
}

func TestCompactScriptRetriesPreflightWhenHeadStabilizes(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "head_changes_once", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact should retry and flatten once HEAD stabilizes: %v\n%s", err, out)
	}
	if got := strings.Count(out, "HEAD moved during preflight attempt=1/3"); got != 1 {
		t.Fatalf("compact should log exactly one preflight retry, got %d:\n%s", got, out)
	}
	if strings.Contains(out, "HEAD moved during preflight attempt=2/3") ||
		strings.Contains(out, "HEAD kept moving across") {
		t.Fatalf("compact should stop retrying once HEAD stabilizes:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	if got := strings.Count(log, "DOLT_RESET"); got != 1 {
		t.Fatalf("stabilized HEAD should flatten exactly once; DOLT_RESET count=%d:\n%s", got, log)
	}
	for _, want := range []string{"DOLT_COMMIT", "DOLT_GC"} {
		if !strings.Contains(log, want) {
			t.Fatalf("stabilized HEAD should complete compaction; missing %s:\n%s", want, log)
		}
	}
}

func TestCompactScriptFailsWhenPreflightHeadVerifyProbeFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "head_probe_failure_during_preflight_verify", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite preflight HEAD verify probe failure:\n%s", out)
	}
	if strings.Contains(out, "HEAD kept moving") {
		t.Fatalf("probe failure must not be reported as moving HEAD:\n%s", out)
	}
	if !strings.Contains(out, "head probe unavailable during preflight verify") {
		t.Fatalf("compact should surface the underlying HEAD probe failure:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(data), "DOLT_RESET") || strings.Contains(string(data), "DOLT_COMMIT") {
		t.Fatalf("failed HEAD verify probe should abort before flatten:\n%s", data)
	}
}

func TestCompactScriptCompactsFromLocalSourceOfTruthWhenRemoteFetchFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_fetch_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact should proceed from local source of truth despite remote fetch failure: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote=origin fetch failed") {
		t.Fatalf("output missing fetch failure:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	if strings.Contains(log, "dolt_remote_branches") {
		t.Fatalf("fetch failure must skip remote-head comparison:\n%s", log)
	}
	for _, want := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_GC"} {
		if !strings.Contains(log, want) {
			t.Fatalf("fetch failure should not block local compaction; missing %s:\n%s", want, log)
		}
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	markerData, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("fetch failure before post-compaction push should write pending-push marker: %v", err)
	}
	if !strings.Contains(string(markerData), "remote=origin") ||
		!strings.Contains(string(markerData), "expected_remote_head=\n") ||
		!strings.Contains(string(markerData), "expected_remote_head_verified=0") ||
		!strings.Contains(string(markerData), "compacted_from_head=headcommit") {
		t.Fatalf("pending-push marker should preserve unknown remote contract:\n%s", markerData)
	}
}

func TestCompactScriptRetriesPendingPushWhenRemoteHeadEqualsCompactedSource(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_fetch_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("initial compact should leave fetch-failure push pending: %v\n%s", err, firstOut)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	firstMarker, err := os.ReadFile(pendingPush)
	if err != nil {
		t.Fatalf("initial fetch failure should write pending-push marker: %v", err)
	}
	if !strings.Contains(string(firstMarker), "expected_remote_head=\n") {
		t.Fatalf("initial marker should record unknown expected remote head:\n%s", firstMarker)
	}
	if !strings.Contains(string(firstMarker), "compacted_from_head=headcommit") {
		t.Fatalf("initial marker should record compacted source head:\n%s", firstMarker)
	}

	secondOut, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("pending-push retry should self-heal when remote fetch recovers: %v\n%s", err, secondOut)
	}
	if !strings.Contains(secondOut, "pending_push=present") ||
		!strings.Contains(secondOut, "matches compacted source head") ||
		!strings.Contains(secondOut, "pushed compacted main") {
		t.Fatalf("retry missing recovered-fetch self-heal explanation:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "SELECT COUNT(*) FROM dolt_log WHERE commit_hash = 'headcommit'") {
		t.Fatalf("compacted-source-head retry should not depend on post-flatten local log ancestry:\n%s", logData)
	}
	if _, err := os.Stat(pendingPush); !os.IsNotExist(err) {
		t.Fatalf("successful recovered retry should clear marker, stat err=%v", err)
	}
}

func TestCompactScriptPreservesPendingPushCreatedAtAcrossUnresolvedRetries(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_ahead", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("initial compact should leave unverified remote push pending: %v\n%s", err, firstOut)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	createdAt := compactMarkerValue(t, pendingPush, "created_at")

	time.Sleep(1100 * time.Millisecond)
	secondOut, err := fixture.run(t, "remote_ahead", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("second retry should remain manually deferred while remote HEAD is unverified:\n%s", secondOut)
	}
	if got := compactMarkerValue(t, pendingPush, "created_at"); got != createdAt {
		t.Fatalf("unresolved retry refreshed pending-push marker age: before=%s after=%s\n%s", createdAt, got, secondOut)
	}

	time.Sleep(1100 * time.Millisecond)
	thirdOut, err := fixture.run(t, "remote_ancestry_probe_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("ancestry-probe failure should keep retry deferred with marker intact: %v\n%s", err, thirdOut)
	}
	if got := compactMarkerValue(t, pendingPush, "created_at"); got != createdAt {
		t.Fatalf("deferred ancestry-probe retry refreshed pending-push marker age: before=%s after=%s\n%s", createdAt, got, thirdOut)
	}
}

func TestCompactScriptParsesPendingPushCreatedAtWithBSDDateFallback(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	writeBSDOnlyDate(t, fixture.binDir)
	firstOut, err := fixture.run(t, "remote_fetch_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("initial compact should leave fetch-failure push pending: %v\n%s", err, firstOut)
	}

	secondOut, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("pending-push retry should parse marker age with BSD date fallback: %v\n%s", err, secondOut)
	}
	if !strings.Contains(secondOut, "matches compacted source head") ||
		!strings.Contains(secondOut, "pushed compacted main") {
		t.Fatalf("retry missing compacted-source self-heal explanation:\n%s", secondOut)
	}
}

func TestCompactScriptRecordsUnverifiedPendingPushWhenRemoteHeadIsEmpty(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_empty_head_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact should keep local compaction successful despite remote push failure: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote=origin push failed") {
		t.Fatalf("output missing push failure:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	markerData, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("empty remote-head push failure should write pending-push marker: %v", err)
	}
	if !strings.Contains(string(markerData), "remote=origin") ||
		!strings.Contains(string(markerData), "expected_remote_head=\n") ||
		!strings.Contains(string(markerData), "expected_remote_head_verified=0") ||
		!strings.Contains(string(markerData), "compacted_from_head=headcommit") {
		t.Fatalf("pending-push marker should preserve unverified empty remote contract:\n%s", markerData)
	}
}

func TestCompactScriptRecordsPendingPushWhenRemotePushFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact should keep local compaction successful despite remote push failure: %v\n%s", err, out)
	}
	if !strings.Contains(out, "remote=origin push failed") {
		t.Fatalf("output missing push failure:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	for _, want := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_GC", "DOLT_PUSH"} {
		if !strings.Contains(log, want) {
			t.Fatalf("push failure test missing %s:\n%s", want, log)
		}
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	markerData, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("push failure should write pending-push marker: %v", err)
	}
	if !strings.Contains(string(markerData), "remote=origin") ||
		!strings.Contains(string(markerData), "expected_remote_head=headcommit") ||
		!strings.Contains(string(markerData), "expected_remote_head_verified=1") ||
		!strings.Contains(string(markerData), "compacted_from_head=headcommit") {
		t.Fatalf("pending-push marker should preserve remote push contract:\n%s", markerData)
	}
}

// TestCompactScriptBlocksStalePendingPushRetryAfterOneFailedAutomaticRetry pins
// the strand gate: a marker past GC_DOLT_COMPACT_PENDING_PUSH_MAX_AGE_SECS gets
// exactly one automatic retry (so a push that died once to a transient failure
// self-heals), and only when that retry leaves the marker in place does the
// gate fail closed with the manual-review message and stop force-pushing.
func TestCompactScriptBlocksStalePendingPushRetryAfterOneFailedAutomaticRetry(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("first compact should succeed locally despite remote push failure: %v\n%s", err, firstOut)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	replaceCompactMarkerCreatedAt(t, pendingPush, "1970-01-01T00:00:00Z")

	secondOut, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("stale marker must get one automatic retry, which defers like any failed push: %v\n%s", err, secondOut)
	}
	if !strings.Contains(secondOut, "pending_push marker is stale") ||
		!strings.Contains(secondOut, "attempting one automatic remote push retry") ||
		strings.Contains(secondOut, "manual review required") {
		t.Fatalf("first stale cycle should retry, not demand manual review:\n%s", secondOut)
	}
	if got := compactMarkerValue(t, pendingPush, "created_at"); got != "1970-01-01T00:00:00Z" {
		t.Fatalf("failed automatic retry must preserve marker age, got created_at=%s", got)
	}

	thirdOut, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("stale pending-push retry succeeded after its one automatic retry without manual review:\n%s", thirdOut)
	}
	if !strings.Contains(thirdOut, "pending_push marker is stale") ||
		!strings.Contains(thirdOut, "manual review required") {
		t.Fatalf("second stale cycle missing manual-review explanation:\n%s", thirdOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if got := strings.Count(string(logData), "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')"); got != 2 {
		t.Fatalf("stale marker should force-push exactly once more (initial + one automatic retry), got %d:\n%s", got, logData)
	}
	if _, err := os.Stat(pendingPush); err != nil {
		t.Fatalf("stale retry should keep pending-push marker: %v", err)
	}
}

// TestCompactScriptStalePendingPushMarkerAlertsDefaultMayorOnceAfterFailedAutomaticRetry
// pins the escalation contract: no alert while the one automatic retry runs,
// exactly one alert when the marker survives it, and silence on the cycle after.
func TestCompactScriptStalePendingPushMarkerAlertsDefaultMayorOnceAfterFailedAutomaticRetry(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("first compact should succeed locally despite remote push failure: %v\n%s", err, firstOut)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	replaceCompactMarkerCreatedAt(t, pendingPush, "1970-01-01T00:00:00Z")
	resetCompactGCLog(t, fixture)

	secondOut, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("automatic retry of a stale marker should defer like any failed push: %v\n%s", err, secondOut)
	}
	if log := readCompactGCLog(t, fixture); len(compactGCLogLinesWithPrefix(log, "gc mail send ")) != 0 {
		t.Fatalf("automatic retry must not page the operator:\n%s", log)
	}

	thirdOut, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("stale pending-push retry succeeded without manual review:\n%s", thirdOut)
	}
	if !strings.Contains(thirdOut, "pending_push marker is stale") ||
		!strings.Contains(thirdOut, "manual review required") {
		t.Fatalf("retry missing stale-marker manual-review explanation:\n%s", thirdOut)
	}
	assertCompactStaleMarkerAlertedOnce(t, fixture, "mayor", pendingPush, "compact-pending-push", "pending_push marker is stale", 1)

	fourthOut, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("stranded marker must keep failing the run until an operator acts:\n%s", fourthOut)
	}
	if !strings.Contains(fourthOut, "manual review required") ||
		!strings.Contains(fourthOut, "alert already sent") {
		t.Fatalf("later cycle should explain it is not re-alerting:\n%s", fourthOut)
	}
	assertCompactStaleMarkerAlertedOnce(t, fixture, "mayor", pendingPush, "compact-pending-push", "pending_push marker is stale", 2)
}

// TestCompactScriptDryRunReportsStalePendingPushMarker pins that --dry-run
// previews the strand gate without consuming the one automatic retry, writing
// bookkeeping, or paging the operator.
func TestCompactScriptDryRunReportsStalePendingPushMarker(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("first compact should succeed locally despite remote push failure: %v\n%s", err, firstOut)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	retryState := pendingPush + ".retry-state"
	replaceCompactMarkerCreatedAt(t, pendingPush, "1970-01-01T00:00:00Z")
	resetCompactGCLog(t, fixture)

	dryRunOut, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_DRY_RUN=1",
	)
	if err != nil {
		t.Fatalf("dry run of a stale marker that still has its automatic retry should succeed: %v\n%s", err, dryRunOut)
	}
	if !strings.Contains(dryRunOut, "pending_push marker is stale") ||
		!strings.Contains(dryRunOut, "would attempt one automatic remote push retry") ||
		!strings.Contains(dryRunOut, "would retry remote push") {
		t.Fatalf("dry-run should preview the one automatic retry:\n%s", dryRunOut)
	}
	if _, err := os.Stat(retryState); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not consume the automatic retry (stat err=%v)", err)
	}

	secondOut, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("automatic retry should defer on push failure: %v\n%s", err, secondOut)
	}
	if _, err := os.Stat(retryState); err != nil {
		t.Fatalf("real run should record the consumed automatic retry: %v", err)
	}

	dryRunOut, err = fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_DRY_RUN=1",
	)
	if err == nil {
		t.Fatalf("dry-run stale pending-push retry succeeded without manual review:\n%s", dryRunOut)
	}
	if !strings.Contains(dryRunOut, "pending_push marker is stale") ||
		!strings.Contains(dryRunOut, "manual review required") {
		t.Fatalf("dry-run missing stale-marker manual-review explanation:\n%s", dryRunOut)
	}
	if strings.Contains(dryRunOut, "would retry remote push") {
		t.Fatalf("dry-run should not claim it would retry a stranded pending push:\n%s", dryRunOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if got := strings.Count(string(logData), "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')"); got != 2 {
		t.Fatalf("dry runs must never force-push (want initial + one automatic retry = 2), got %d:\n%s", got, logData)
	}
	log := readCompactGCLog(t, fixture)
	if mails := compactGCLogLinesWithPrefix(log, "gc mail send "); len(mails) != 0 {
		t.Fatalf("dry-run must not page the operator, got %d mail(s):\n%s", len(mails), log)
	}
	if events := compactGCLogLinesWithPrefix(log, "gc event emit dolt.compact.quarantine"); len(events) != 0 {
		t.Fatalf("dry-run must not emit quarantine events, got %d:\n%s", len(events), log)
	}
}

func TestCompactScriptRecoversLegacyPendingPushMarkerWhenRemoteHeadIsLocal(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("first compact should succeed locally despite remote push failure: %v\n%s", err, firstOut)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	rewriteLegacyPendingPushMarker(t, pendingPush, "1970-01-01T00:00:00Z")

	secondOut, err := fixture.run(t, "remote_ahead_reconciled", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("legacy pending-push retry should recover from current remote state: %v\n%s", err, secondOut)
	}
	if !strings.Contains(secondOut, "legacy pending_push marker recovered") ||
		!strings.Contains(secondOut, "pushed compacted main") {
		t.Fatalf("retry missing legacy-marker recovery explanation:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Count(log, "DOLT_RESET") != 1 {
		t.Fatalf("legacy pending-push retry must not flatten again:\n%s", log)
	}
	if strings.Count(log, "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')") < 2 {
		t.Fatalf("legacy pending-push retry should attempt the deferred remote push:\n%s", log)
	}
	if _, err := os.Stat(pendingPush); !os.IsNotExist(err) {
		t.Fatalf("successful legacy retry should clear marker, stat err=%v", err)
	}
}

func TestCompactScriptLegacyPendingPushMarkerRequiresRemoteHeadInLocalHistory(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("first compact should succeed locally despite remote push failure: %v\n%s", err, firstOut)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	rewriteLegacyPendingPushMarker(t, pendingPush, "1970-01-01T00:00:00Z")

	secondOut, err := fixture.run(t, "remote_ahead", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("legacy pending-push retry succeeded with unverified remote HEAD:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "legacy pending_push marker recovery requires remote HEAD") ||
		!strings.Contains(secondOut, "manual intervention required") {
		t.Fatalf("retry missing legacy-marker verification failure:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Count(log, "DOLT_RESET") != 1 {
		t.Fatalf("legacy pending-push retry must not flatten again:\n%s", log)
	}
	if strings.Count(log, "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')") != 1 {
		t.Fatalf("unverified legacy pending-push retry must not attempt another force push:\n%s", log)
	}
	if _, err := os.Stat(pendingPush); err != nil {
		t.Fatalf("failed legacy retry should keep pending-push marker: %v", err)
	}
}

func TestCompactScriptFailsRetryWhenPendingPushRemoteHeadChangesAgain(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "remote_advances_before_push", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("initial compact should leave changed remote push pending: %v\n%s", err, firstOut)
	}

	secondOut, err := fixture.run(t, "remote_ahead", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("pending-push retry succeeded despite still-unverified changed remote HEAD:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "pending_push=present") ||
		!strings.Contains(secondOut, "manual reconciliation required") {
		t.Fatalf("retry should surface manual reconciliation for changed remote HEAD:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Count(log, "DOLT_RESET") != 1 {
		t.Fatalf("pending-push retry must not flatten again:\n%s", log)
	}
	if strings.Contains(log, "DOLT_PUSH") {
		t.Fatalf("unverified changed remote retry must not force-push:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	markerData, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("failed retry should keep pending-push marker: %v", err)
	}
	if !strings.Contains(string(markerData), "expected_remote_head=remotecommit") ||
		!strings.Contains(string(markerData), "expected_remote_head_verified=0") ||
		!strings.Contains(string(markerData), "compacted_from_head=headcommit") {
		t.Fatalf("failed retry should update marker to latest known remote head:\n%s", markerData)
	}
}

func TestCompactScriptRetriesPendingPushBeforeBelowThresholdSkip(t *testing.T) {
	fixture := newCompactScriptFixture(t)

	firstOut, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("first compact should succeed locally despite remote push failure: %v\n%s", err, firstOut)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	marker, err := os.ReadFile(pendingPush)
	if err != nil {
		t.Fatalf("push failure should write pending-push marker: %v", err)
	}
	if !strings.Contains(string(marker), "remote=origin") ||
		!strings.Contains(string(marker), "expected_remote_head=headcommit") ||
		!strings.Contains(string(marker), "expected_remote_head_verified=1") ||
		!strings.Contains(string(marker), "compacted_from_head=headcommit") {
		t.Fatalf("pending-push marker should preserve remote push contract:\n%s", marker)
	}

	secondOut, err := fixture.run(t, "below_threshold", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1")
	if err != nil {
		t.Fatalf("below-threshold compact should retry pending remote push: %v\n%s", err, secondOut)
	}
	if !strings.Contains(secondOut, "pending_push=present") ||
		!strings.Contains(secondOut, "pushed compacted main") {
		t.Fatalf("second compact missing pending-push retry explanation:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Count(log, "DOLT_RESET") != 1 {
		t.Fatalf("below-threshold pending-push retry must not flatten again:\n%s", log)
	}
	if strings.Count(log, "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')") < 2 {
		t.Fatalf("pending-push retry should attempt the deferred remote push:\n%s", log)
	}
	if _, err := os.Stat(pendingPush); !os.IsNotExist(err) {
		t.Fatalf("successful pending-push retry should clear marker, stat err=%v", err)
	}
}

func TestCompactScriptFailsBeforeFlattenWhenPendingPushMarkerCannotBeWritten(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	pendingPushDir := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push")
	if err := os.MkdirAll(filepath.Dir(pendingPushDir), 0o755); err != nil {
		t.Fatalf("mkdir compact state dir: %v", err)
	}
	if err := os.WriteFile(pendingPushDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("write marker-dir blocker: %v", err)
	}

	out, err := fixture.run(t, "remote_push_failure", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite required pending-push marker write failure:\n%s", out)
	}
	if !strings.Contains(out, "unable to create marker directory") {
		t.Fatalf("output missing marker write failure:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	for _, forbidden := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_GC", "DOLT_PUSH"} {
		if strings.Contains(log, forbidden) {
			t.Fatalf("marker write failure must fail before local mutation; saw %s:\n%s", forbidden, log)
		}
	}
	secondOut, secondErr := fixture.run(t, "below_threshold", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1")
	if secondErr != nil {
		t.Fatalf("below-threshold follow-up should not need hidden remote repair after preflight failure: %v\n%s", secondErr, secondOut)
	}
	if !strings.Contains(secondOut, "below_threshold") {
		t.Fatalf("follow-up run should make an explicit threshold decision:\n%s", secondOut)
	}
}

func TestCompactScriptFailsBeforeFlattenWhenPendingGCMarkerCannotBeWritten(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	pendingGCDir := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc")
	if err := os.MkdirAll(filepath.Dir(pendingGCDir), 0o755); err != nil {
		t.Fatalf("mkdir compact state dir: %v", err)
	}
	if err := os.WriteFile(pendingGCDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("write marker-dir blocker: %v", err)
	}

	out, err := fixture.run(t, "gc_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite required pending-GC marker write failure:\n%s", out)
	}
	if !strings.Contains(out, "unable to create marker directory") {
		t.Fatalf("output missing marker write failure:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_RESET") {
		t.Fatalf("pending-GC marker path failure must fail before flatten:\n%s", logData)
	}
}

func TestCompactScriptFailsBeforeFlattenWhenQuarantineMarkerCannotBeWritten(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	quarantineDir := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine")
	if err := os.MkdirAll(filepath.Dir(quarantineDir), 0o755); err != nil {
		t.Fatalf("mkdir compact state dir: %v", err)
	}
	if err := os.WriteFile(quarantineDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("write marker-dir blocker: %v", err)
	}

	out, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite required quarantine marker write failure:\n%s", out)
	}
	if !strings.Contains(out, "unable to create marker directory") {
		t.Fatalf("output missing marker write failure:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_RESET") {
		t.Fatalf("quarantine marker path failure must fail before flatten:\n%s", logData)
	}
}

func TestCompactScriptFailsOnTableDiscoveryProbeFailure(t *testing.T) {
	out, doltLog, err := runCompactScriptCommand(t, "table_discovery_failure")
	if err == nil {
		t.Fatalf("compact succeeded despite table discovery failure:\n%s", out)
	}
	if !strings.Contains(out, "table list probe failed") {
		t.Fatalf("output missing table discovery failure:\n%s", out)
	}
	if !strings.Contains(out, "information_schema unavailable") {
		t.Fatalf("output missing table discovery stderr:\n%s", out)
	}
	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(data), "DOLT_RESET") || strings.Contains(string(data), "DOLT_COMMIT") {
		t.Fatalf("table discovery failure must not flatten:\n%s", data)
	}
}

func TestCompactScriptFailsOnCommitCountProbeFailure(t *testing.T) {
	out, doltLog, err := runCompactScriptCommand(t, "commit_count_failure")
	if err == nil {
		t.Fatalf("compact succeeded despite commit count failure:\n%s", out)
	}
	if !strings.Contains(out, "commit count probe failed") {
		t.Fatalf("output missing commit count failure:\n%s", out)
	}
	if !strings.Contains(out, "dolt_log unavailable") {
		t.Fatalf("output missing commit count stderr:\n%s", out)
	}
	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(data), "DOLT_RESET") || strings.Contains(string(data), "DOLT_COMMIT") {
		t.Fatalf("commit count failure must not flatten:\n%s", data)
	}
}

func TestCompactScriptAllowsRowCountIncreaseWithStableValueHashes(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "row_count_gain_with_stable_hashes", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact should allow row-count increase with stable value hashes: %v\n%s", err, out)
	}
	if !strings.Contains(out, "gained rows during flatten") ||
		!strings.Contains(out, "pending value-hash verification") ||
		!strings.Contains(out, "row-count increase passed value-hash verification") ||
		!strings.Contains(out, "full GC allowed") {
		t.Fatalf("output missing row-count gain verification notices:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if !strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("row-count increase with stable value hashes should still run full GC:\n%s", data)
	}
}

func TestCompactScriptQuarantinesSameTableRowGainWithValueHashDriftBeforeFullGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "same_table_replacement_with_row_gain", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite same-table row-count gain with value-hash drift:\n%s", out)
	}
	if !strings.Contains(out, "table=beads gained rows during flatten") ||
		!strings.Contains(out, "value hash changed with row-count increase") ||
		!strings.Contains(out, "post-flatten INTEGRITY check failed") {
		t.Fatalf("output missing same-table drift quarantine notices:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "DOLT_HASHOF_TABLE('beads')") {
		t.Fatalf("same-table row-count gain test should probe table value hash:\n%s", log)
	}
	if strings.Contains(log, "DOLT_GC") {
		t.Fatalf("same-table row-count gain with value-hash drift must block full GC:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten table value hash changed with row-count increase" {
		t.Fatalf("quarantine reason should identify gained-table hash drift, got %q", reason)
	}
}

func TestCompactScriptQuarantinesMixedRowGainAndSameCountHashDriftBeforeFullGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "mixed_row_count_gain_and_same_count_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite mixed row gain and same-count hash drift:\n%s", out)
	}
	if !strings.Contains(out, "table=beads gained rows during flatten") {
		t.Fatalf("output missing row-count gain evidence:\n%s", out)
	}
	if !strings.Contains(out, "table=notes value hash changed after flatten without row-count increase") {
		t.Fatalf("output missing same-count hash drift warning:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if !strings.Contains(log, "DOLT_HASHOF_TABLE('beads')") || !strings.Contains(log, "DOLT_HASHOF_TABLE('notes')") {
		t.Fatalf("mixed drift test should probe table value hashes:\n%s", log)
	}
	if strings.Contains(log, "DOLT_GC") {
		t.Fatalf("mixed row gain and same-count hash drift must block full GC:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten table value hash changed with row-count increase" {
		t.Fatalf("quarantine reason should identify first table hash drift, got %q", reason)
	}
}

// A busy database's flatten window sees both concurrent INSERTs (row-count
// gain + hash drift on one table) and concurrent UPDATEs (same-count hash
// drift on another). That mixed signature is the production false-positive
// that quarantined hq (ga-mku / bo-89f4d7): events appended and issues rows
// updated while writers kept committing. HEAD movement past the flatten
// commit proves the writer; the mixed INSERT+UPDATE is concurrent-writer
// data, not corruption, so the run must defer rather than hard-quarantine.
// Mixed signals without a proven writer still quarantine (see
// TestCompactScriptQuarantinesMixedRowGainAndSameCountHashDriftBeforeFullGC).
func TestCompactScriptDefersMixedSignalsWhenWriterRace(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_with_mixed_same_count_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(out, "table=beads gained rows during flatten") ||
		!strings.Contains(out, "table=notes value hash changed after flatten without row-count increase") {
		t.Fatalf("output missing mixed integrity signals:\n%s", out)
	}
	if !strings.Contains(out, "post_verify_HEAD=writercommit") {
		t.Fatalf("defer message should report HEAD moving past the flatten commit:\n%s", out)
	}
	if !strings.Contains(out, "mixed row-gain and same-count table value hash drift proven additive-only") {
		t.Fatalf("output missing mixed INSERT+UPDATE defer message:\n%s", out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
}

// ga-daywc4 (#6245): one ordinary beads write commits an UPDATE to one table
// and an INSERT to another, so a HEAD-proven writer race reports a mixed
// verify result: one table gained rows with hash drift, another drifted with
// a flat row count. When every drifted table's DOLT_DIFF(P, flatten_head) has
// no removed or modified rows and its DOLT_SCHEMA_DIFF no change, the run
// defers, whether the writer committed after the flatten (P is the pinned
// snapshot) or before the reset (P is the pinned pre-reset HEAD, so the
// writer's absorbed UPDATE does not count against it).
func TestCompactScriptDefersProvenWriterMixedInsertUpdate(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mode      string
		proofBase string
		headProof string
	}{
		{"post_verify_race", "writer_race_with_mixed_same_count_hash_drift", compactPreflightEvidenceRefBeads, "post_verify_HEAD=writercommit"},
		{"pre_reset_race", "writer_race_before_flatten_mixed_insert_update", compactPreResetEvidenceRefBeads, "pre_reset_HEAD=writercommit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			out, err := fixture.run(t, tc.mode, "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if !strings.Contains(out, "table=beads gained rows during flatten") ||
				!strings.Contains(out, "table=notes value hash changed after flatten without row-count increase") {
				t.Fatalf("output missing mixed integrity signals:\n%s", out)
			}
			if !strings.Contains(out, tc.headProof) {
				t.Fatalf("defer message should report the HEAD movement that proves the writer:\n%s", out)
			}
			want := "mixed row-gain and same-count table value hash drift proven additive-only via DOLT_DIFF(" + tc.proofBase + "..compactcommit) for tables [beads notes]"
			if !strings.Contains(out, want) {
				t.Fatalf("defer message must name the mixed category, proof window and both tables (%q):\n%s", want, out)
			}
			assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
			logData, readErr := os.ReadFile(fixture.doltLog)
			if readErr != nil {
				t.Fatalf("read dolt log: %v", readErr)
			}
			log := string(logData)
			for _, table := range []string{"beads", "notes"} {
				for _, proof := range []string{"DOLT_DIFF('", "DOLT_SCHEMA_DIFF('"} {
					query := proof + tc.proofBase + "', 'compactcommit', '" + table + "')"
					if !strings.Contains(log, query) {
						t.Fatalf("mixed defer must prove every drifted table over the flatten window (%s):\n%s", query, log)
					}
				}
			}
		})
	}
}

// A proven writer does not by itself explain same-count hash drift: a real
// same-count row loss alongside a concurrent append produces the same mixed
// signature. When DOLT_DIFF shows the same-count table is not additive-only
// against the pre-flight commit, the mixed defer must not apply and the run
// quarantines before full GC.
func TestCompactScriptQuarantinesMixedSignalsWhenSameCountDiffProofFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_with_mixed_same_count_hash_drift_diff_fails", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite mixed signals with a failed same-count diff proof:\n%s", out)
	}
	if !strings.Contains(out, "table=beads gained rows during flatten") ||
		!strings.Contains(out, "table=notes value hash changed after flatten without row-count increase") {
		t.Fatalf("output missing mixed integrity signals:\n%s", out)
	}
	if !strings.Contains(out, "flatten-window proof failed for table=notes") {
		t.Fatalf("output missing refused mixed-defer proof:\n%s", out)
	}
	if strings.Contains(out, "concurrent-writer INSERT+UPDATE, not corruption") {
		t.Fatalf("mixed signals with a failed diff proof must not defer:\n%s", out)
	}
	logData, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	log := string(logData)
	if !strings.Contains(log, "DOLT_DIFF('"+compactPreflightEvidenceRefBeads+"', 'compactcommit', 'notes')") {
		t.Fatalf("mixed defer proof must diff the same-count table from the pinned preflight ref:\n%s", log)
	}
	if strings.Contains(log, "DOLT_GC") {
		t.Fatalf("mixed signals with a failed diff proof must block full GC:\n%s", log)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(quarantine); statErr != nil {
		t.Fatalf("mixed signals with a failed diff proof should write quarantine marker: %v", statErr)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if _, statErr := os.Stat(pendingGC); !os.IsNotExist(statErr) {
		t.Fatalf("mixed signals with a failed diff proof must not write pending-GC marker; stat=%v", statErr)
	}
}

// assertCompactWriterRaceDeferred encodes the shared expectations for a proven
// writer-race defer: the gain+drift quarantine is downgraded to a skip, so the
// run exits 0, logs the defer message, writes NO quarantine marker, and does not
// run DOLT_GC (GC is left for the next run after the writer settles).
func assertCompactWriterRaceDeferred(t *testing.T, fixture compactScriptFixture, out string, err error, expectedDeferMessage string) {
	t.Helper()
	if err != nil {
		t.Fatalf("writer-race defer must exit 0 (skip, not failure): %v\n%s", err, out)
	}
	if !strings.Contains(out, "writer race detected during flatten") ||
		!strings.Contains(out, expectedDeferMessage) {
		t.Fatalf("output missing writer-race defer message:\n%s", out)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(quarantine); !os.IsNotExist(statErr) {
		t.Fatalf("writer-race defer must NOT write a quarantine marker; stat=%v", statErr)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if reason := compactMarkerValue(t, pendingGC, "reason"); reason != "writer race during flatten deferred full GC" {
		t.Fatalf("writer-race defer should record pending-GC retry marker, got reason %q", reason)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("writer-race defer must skip GC this run:\n%s", string(data))
	}
}

// A normal MVCC writer that commits in the residual window between the final
// stable pre-flight HEAD check and the flatten's reset produces a post-flatten
// row-count gain + table value-hash drift that is indistinguishable, by value
// alone, from corruption. Because HEAD captured immediately before the reset
// differs from the stable pre-flight HEAD, the writer is proven and the run
// defers instead of writing the blocking quarantine marker.
func TestCompactScriptDefersWhenWriterCommitsBeforeFlatten(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_before_flatten", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(out, "table=beads gained rows during flatten") ||
		!strings.Contains(out, "value hash changed with row-count increase") {
		t.Fatalf("output missing the ambiguous gain+drift signal that the gate downgrades:\n%s", out)
	}
	if !strings.Contains(out, "pre_reset_HEAD=writercommit") {
		t.Fatalf("defer message should report the pre-reset writer HEAD:\n%s", out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
}

// ga-daywc4 (#6245 path 2): a normal beads UPDATE committed inside the
// flatten window, before the reset, leaves row counts flat and drifts the
// table value hash. The writer is HEAD-proven (pre-reset HEAD moved) and
// every pre-flight row is still present, only modified by the writer, so the
// run must defer and retry rather than write the GC-blocking quarantine. The
// flatten orphans the pre-reset commit, so compact pins it right after the
// flatten's HEAD probe and proves the window from that branch, rows and
// schema alike, for the drifted table and every table the writer changed,
// and proves the flatten kept every row the writer deleted.
func TestCompactScriptDefersWriterUpdateCommittedBeforeFlatten(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_before_flatten_same_count_update", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(out, "table=beads value hash changed after flatten without row-count increase") {
		t.Fatalf("output missing the same-count hash-drift signal:\n%s", out)
	}
	if !strings.Contains(out, "pre_reset_HEAD=writercommit") {
		t.Fatalf("defer message should report the pre-reset writer HEAD:\n%s", out)
	}
	if !strings.Contains(out, "DOLT_DIFF("+compactPreResetEvidenceRefBeads+"..compactcommit)") {
		t.Fatalf("defer must prove the flatten window from the pinned pre-reset writer HEAD:\n%s", out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
	logData, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	log := string(logData)
	wantPin := "CALL DOLT_BRANCH('-f', '" + compactPreResetEvidenceRefBeads + "', 'writercommit')"
	// The pin follows the flatten_head probe, the first HEAD probe after the
	// reset: a call between the flatten commit and that probe widens the gap
	// in which a writer's commit is read as the flatten's own.
	reset := compactLogQueryIndex(log, "CALL DOLT_RESET('--soft'")
	flattenHeadProbe := compactLogQueryIndexFrom(log, "SELECT HASHOF('HEAD')", reset+1)
	if pin := compactLogQueryIndex(log, wantPin); reset < 0 || flattenHeadProbe < 0 || pin < flattenHeadProbe {
		t.Fatalf("the pre-reset pin must run after the flatten and its flatten_head probe (reset=%d probe=%d pin=%d):\n%s", reset, flattenHeadProbe, pin, log)
	}
	if !strings.Contains(log, "DOLT_LOG('writercommit..headcommit')") {
		t.Fatalf("defer must prove the pre-reset HEAD descends from the snapshot HEAD:\n%s", log)
	}
	// With P past the snapshot the proof also covers every table the writer
	// changed, listed from the pinned snapshot to the pinned pre-reset HEAD,
	// and proves the flatten kept the writer's deleted rows: as many rows are
	// deleted from the snapshot up to the flatten commit as up to P.
	wantWriterTables, wantWriterDropped := compactWriterTablesQueries(compactPreResetEvidenceRefBeads)
	wantDiff := "DOLT_DIFF('" + compactPreResetEvidenceRefBeads + "', 'compactcommit', 'beads')"
	wantSchema := "DOLT_SCHEMA_DIFF('" + compactPreResetEvidenceRefBeads + "', 'compactcommit', 'beads')"
	assertCompactQueryBefore(t, log, wantPin, wantWriterTables)
	assertCompactQueryBefore(t, log, wantWriterTables, wantWriterDropped)
	assertCompactQueryBefore(t, log, wantWriterDropped, wantDiff)
	assertCompactQueryBefore(t, log, wantDiff, wantSchema)
	for _, to := range []string{"compactcommit", compactPreResetEvidenceRefBeads} {
		assertCompactQueryBefore(t, log, wantSchema, compactDeletedRowsQuery(to, "beads"))
	}
	if strings.Contains(log, "CALL DOLT_BRANCH('-D'") {
		t.Fatalf("a writer-race defer must keep its evidence branches:\n%s", log)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if compactedFrom := compactMarkerValue(t, pendingGC, "compacted_from_head"); compactedFrom != "writercommit" {
		t.Fatalf("pending-GC marker should record the pre-reset writer HEAD as the compaction source, got %q", compactedFrom)
	}
}

// ga-daywc4 (#6245): a HEAD-proven writer race does not by itself explain
// same-count hash drift. When the flatten-window proof finds a removed or
// modified row in DOLT_DIFF(P, flatten_head), a schema change in
// DOLT_SCHEMA_DIFF(P, flatten_head) with every row intact, or a probe fails,
// the run quarantines with the unchanged reason and evidence, and the log
// names the table whose proof failed. A pre-reset race's marker names the
// pinned pre-reset branch, so the next run's auto-clear can still read P.
func TestCompactScriptQuarantinesWriterRaceWhenFlattenWindowProofFails(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mode        string
		wantFailure string
		wantRef     string
	}{
		{"post_verify_race_modified_row", "writer_race_same_count_hash_drift_diff_fails", "flatten-window proof failed for table=beads", ""},
		{"pre_reset_race_flatten_modified_row", "writer_race_before_flatten_same_count_update_flatten_modified", "flatten-window proof failed for table=beads", compactPreResetEvidenceRefBeads},
		{"pre_reset_race_diff_probe_fails", "writer_race_before_flatten_same_count_update_diff_probe_failure", "flatten-window proof failed for table=beads", compactPreResetEvidenceRefBeads},
		{"pre_reset_race_schema_altered", "writer_race_before_flatten_same_count_update_schema_altered", "flatten-window schema proof failed for table=beads via DOLT_SCHEMA_DIFF(" + compactPreResetEvidenceRefBeads + "..compactcommit)", compactPreResetEvidenceRefBeads},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			out, err := fixture.run(t, tc.mode, "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err == nil {
				t.Fatalf("compact succeeded despite a failed flatten-window proof:\n%s", out)
			}
			if !strings.Contains(out, "writer race detected during flatten") ||
				!strings.Contains(out, tc.wantFailure) {
				t.Fatalf("output must name the table whose flatten-window proof failed (%q):\n%s", tc.wantFailure, out)
			}
			if strings.Contains(out, "deferring, will retry next run") {
				t.Fatalf("a failed flatten-window proof must not defer:\n%s", out)
			}
			logData, readErr := os.ReadFile(fixture.doltLog)
			if readErr != nil {
				t.Fatalf("read dolt log: %v", readErr)
			}
			if strings.Contains(string(logData), "DOLT_GC") {
				t.Fatalf("a failed flatten-window proof must block full GC:\n%s", logData)
			}
			marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
			if _, statErr := os.Stat(marker); statErr != nil {
				t.Fatalf("a failed flatten-window proof should write a quarantine marker: %v", statErr)
			}
			assertCompactMarkerHasEvidence(t, marker,
				"reason=post-flatten table value hash changed without row-count increase",
				"integrity_table_drift=table=beads,before_rows=10,after_rows=10,before_hash=hash-beads-before,after_hash=hash-beads-after-writer,category=same_row_count_hash_drift",
			)
			if got := compactMarkerValue(t, marker, "flatten_pre_reset_ref"); got != tc.wantRef {
				t.Fatalf("marker flatten_pre_reset_ref = %q, want %q", got, tc.wantRef)
			}
			pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
			if _, statErr := os.Stat(pendingGC); !os.IsNotExist(statErr) {
				t.Fatalf("a failed flatten-window proof must not write a pending-GC marker; stat=%v", statErr)
			}
		})
	}
}

// ga-daywc4 (#6245): P is the pre-reset HEAD only when it provably descends
// from the snapshot HEAD. A pre-reset HEAD on unrelated history (a reset or
// force-push in the window), an ancestry probe that fails or returns a
// non-count, or a pre-reset commit auto-GC collected before compact could pin
// it leaves the flatten window unprovable, so the same-count defer is refused
// and the run quarantines. The log tells a disproved ancestry from a failed
// probe.
func TestCompactScriptQuarantinesWriterRaceWhenPreResetHeadNotDescendant(t *testing.T) {
	const disproved = "pre-reset HEAD does not descend from snapshot HEAD"
	const unproven = "cannot prove pre-reset HEAD descends from snapshot HEAD: the ancestry probe failed"
	for _, tc := range []struct {
		name           string
		mode           string
		wantWhy        string
		wantRef        string
		wantPinFailure bool
	}{
		{"not_descendant", "writer_race_before_flatten_same_count_update_not_descendant", disproved, compactPreResetEvidenceRefBeads, false},
		{"ancestry_probe_failure", "writer_race_before_flatten_same_count_update_ancestry_probe_failure", unproven, compactPreResetEvidenceRefBeads, false},
		{"ancestry_non_numeric", "writer_race_before_flatten_same_count_update_ancestry_non_numeric", unproven, compactPreResetEvidenceRefBeads, false},
		{"pre_reset_commit_collected", "writer_race_before_flatten_same_count_update_pre_reset_collected", unproven, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			out, err := fixture.run(t, tc.mode, "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err == nil {
				t.Fatalf("compact succeeded although the pre-reset HEAD is not proven to descend from the snapshot:\n%s", out)
			}
			if !strings.Contains(out, tc.wantWhy) {
				t.Fatalf("output must name why the defer was refused (%q):\n%s", tc.wantWhy, out)
			}
			if tc.wantWhy == unproven && strings.Contains(out, disproved) {
				t.Fatalf("a failed ancestry probe must not be reported as disproved ancestry:\n%s", out)
			}
			if got := strings.Contains(out, "failed to pin pre-reset HEAD=writercommit at branch "+compactPreResetEvidenceRefBeads); got != tc.wantPinFailure {
				t.Fatalf("pre-reset pin failure reported = %v, want %v:\n%s", got, tc.wantPinFailure, out)
			}
			if strings.Contains(out, "deferring, will retry next run") {
				t.Fatalf("an unproven pre-reset HEAD must not defer:\n%s", out)
			}
			logData, readErr := os.ReadFile(fixture.doltLog)
			if readErr != nil {
				t.Fatalf("read dolt log: %v", readErr)
			}
			log := string(logData)
			if !strings.Contains(log, "DOLT_LOG('writercommit..headcommit')") {
				t.Fatalf("the defer must probe pre-reset HEAD ancestry:\n%s", log)
			}
			for _, base := range []string{"writercommit", compactPreResetEvidenceRefBeads} {
				if strings.Contains(log, "DOLT_DIFF('"+base+"'") {
					t.Fatalf("an unproven pre-reset HEAD must never become the proof base (%s):\n%s", base, log)
				}
			}
			if strings.Contains(log, "DOLT_GC") {
				t.Fatalf("an unproven pre-reset HEAD must block full GC:\n%s", log)
			}
			marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
			assertCompactMarkerHasEvidence(t, marker,
				"reason=post-flatten table value hash changed without row-count increase",
				"flatten_pre_reset_head=writercommit",
			)
			if got := compactMarkerValue(t, marker, "flatten_pre_reset_ref"); got != tc.wantRef {
				t.Fatalf("marker flatten_pre_reset_ref = %q, want %q", got, tc.wantRef)
			}
			pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
			if _, statErr := os.Stat(pendingGC); !os.IsNotExist(statErr) {
				t.Fatalf("an unproven pre-reset HEAD must not write a pending-GC marker; stat=%v", statErr)
			}
		})
	}
}

// ga-daywc4 (#6245): with P the pre-reset writer commit, drift against the
// snapshot no longer names every table the proof must cover. The writer
// updates beads and changes notes before the reset, and the flatten keeps the
// beads UPDATE but undoes the notes change, so notes shows no drift. The
// proof covers every table DOLT_DIFF_SUMMARY(snapshot, P) names, and the run
// quarantines, naming the check that caught the undone change:
//   - an UPDATE the flatten reverted is a modified row in
//     DOLT_DIFF(P, flatten_head);
//   - an index the flatten dropped is a schema change in
//     DOLT_SCHEMA_DIFF(P, flatten_head), on a table DOLT_DIFF_STAT does not
//     list because no row changed;
//   - a row the writer deleted and the flatten put back is an added row from
//     P, but fewer rows are deleted from the snapshot up to flatten_head than
//     up to P;
//   - a table the writer dropped and the flatten brought back is absent at P
//     and present at flatten_head.
//
// A listing that fails quarantines too, before any table is diffed.
func TestCompactScriptQuarantinesFlattenRevertingPreResetWriterTable(t *testing.T) {
	writerTables := "DOLT_DIFF_SUMMARY(" + compactPreflightEvidenceRefBeads + ".." + compactPreResetEvidenceRefBeads + ")"
	writerChange := "flatten-window proof of the pre-reset writer's changes failed for table=notes: "
	for _, tc := range []struct {
		name        string
		mode        string
		wantFailure []string
		wantQuery   string
		forbidQuery string
	}{
		{
			name:        "flatten_reverted_writer_table",
			mode:        "writer_race_before_flatten_same_count_update_reverted_table",
			wantFailure: []string{"flatten-window proof failed for table=notes via DOLT_DIFF(" + compactPreResetEvidenceRefBeads + "..compactcommit)"},
			wantQuery:   "SELECT COUNT(*) FROM DOLT_DIFF('" + compactPreResetEvidenceRefBeads + "', 'compactcommit', 'notes') WHERE diff_type <> 'added'",
		},
		{
			name:        "flatten_dropped_writer_index",
			mode:        "writer_race_before_flatten_same_count_update_schema_only_table",
			wantFailure: []string{"flatten-window schema proof failed for table=notes via DOLT_SCHEMA_DIFF(" + compactPreResetEvidenceRefBeads + "..compactcommit)"},
			wantQuery:   "SELECT COUNT(*) FROM DOLT_SCHEMA_DIFF('" + compactPreResetEvidenceRefBeads + "', 'compactcommit', 'notes') WHERE from_table_name <> ''",
		},
		{
			name: "flatten_resurrected_writer_deleted_row",
			mode: "writer_race_before_flatten_same_count_update_resurrected_row",
			wantFailure: []string{writerChange + "DOLT_DIFF_STAT(" + compactPreflightEvidenceRefBeads + "..compactcommit) shows fewer deleted rows than DOLT_DIFF_STAT(" +
				compactPreflightEvidenceRefBeads + ".." + compactPreResetEvidenceRefBeads + "), so the flatten put back a row the writer deleted"},
			wantQuery: compactDeletedRowsQuery(compactPreResetEvidenceRefBeads, "notes"),
		},
		{
			name:        "flatten_resurrected_writer_dropped_table",
			mode:        "writer_race_before_flatten_same_count_update_resurrected_table",
			wantFailure: []string{writerChange + "the writer dropped or renamed the table away and DOLT_SCHEMA_DIFF(" + compactPreResetEvidenceRefBeads + "..compactcommit) shows it back"},
			wantQuery:   compactDroppedTableBackQuery(compactPreResetEvidenceRefBeads, "notes"),
			// notes is absent at P, so a row diff from P has nothing to read.
			forbidQuery: "DOLT_DIFF('" + compactPreResetEvidenceRefBeads + "', 'compactcommit', 'notes')",
		},
		{
			name: "writer_table_listing_fails",
			mode: "writer_race_before_flatten_same_count_update_writer_window_probe_failure",
			wantFailure: []string{
				"cannot list the tables the pre-reset writer changed via " + writerTables,
				"writer window diff summary unavailable",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			out, err := fixture.run(t, tc.mode, "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err == nil {
				t.Fatalf("compact succeeded although the flatten-window proof does not cover the pre-reset writer's tables:\n%s", out)
			}
			if strings.Contains(out, "table=notes value hash changed") {
				t.Fatalf("notes must not drift against the snapshot, or the snapshot drift alone would catch it:\n%s", out)
			}
			if !strings.Contains(out, "writer race detected during flatten") {
				t.Fatalf("output missing the writer-race verdict:\n%s", out)
			}
			for _, want := range tc.wantFailure {
				if !strings.Contains(out, want) {
					t.Fatalf("output must name why the proof failed (%q):\n%s", want, out)
				}
			}
			if strings.Contains(out, "deferring, will retry next run") {
				t.Fatalf("a flatten that reverted a pre-reset writer table must not defer:\n%s", out)
			}
			logData, readErr := os.ReadFile(fixture.doltLog)
			if readErr != nil {
				t.Fatalf("read dolt log: %v", readErr)
			}
			log := string(logData)
			wantListing, _ := compactWriterTablesQueries(compactPreResetEvidenceRefBeads)
			if !strings.Contains(log, wantListing) {
				t.Fatalf("the proof must list the tables the writer changed from the pinned snapshot to the pinned pre-reset HEAD:\n%s", log)
			}
			if tc.wantQuery != "" {
				if !compactLogHasQuery(log, tc.wantQuery) {
					t.Fatalf("the proof must run %q:\n%s", tc.wantQuery, log)
				}
				assertCompactQueryBefore(t, log, wantListing, tc.wantQuery)
			} else if strings.Contains(log, "DOLT_DIFF('"+compactPreResetEvidenceRefBeads+"'") {
				t.Fatalf("a failed listing must fail the proof before any table is diffed:\n%s", log)
			}
			if tc.forbidQuery != "" && strings.Contains(log, tc.forbidQuery) {
				t.Fatalf("the proof must not run %q:\n%s", tc.forbidQuery, log)
			}
			if strings.Contains(log, "DOLT_GC") || strings.Contains(log, "CALL DOLT_BRANCH('-D'") {
				t.Fatalf("the quarantine must block full GC and keep both evidence branches:\n%s", log)
			}
			marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
			assertCompactMarkerHasEvidence(t, marker,
				"reason=post-flatten table value hash changed without row-count increase",
				"flatten_pre_reset_ref="+compactPreResetEvidenceRefBeads,
			)
			pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
			if _, statErr := os.Stat(pendingGC); !os.IsNotExist(statErr) {
				t.Fatalf("the quarantine must not write a pending-GC marker; stat=%v", statErr)
			}
		})
	}
}

// ga-daywc4 (#6245): a dolt_ignore'd table that a force-healed store inlined
// is dropped by every flatten, so the proof over the pre-reset writer's
// tables skips it, as the snapshot drift does: the writer's listing names it,
// and the run still defers without diffing it.
func TestCompactScriptPreResetWriterProofSkipsDoltIgnoredTable(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_before_flatten_same_count_update_ignored_table", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(out, "excluding dolt_ignored committed table(s) from flatten verification") {
		t.Fatalf("preflight must identify wisps as a force-inlined dolt_ignore'd table:\n%s", out)
	}
	want := "same-count table value hash drift proven additive-only via DOLT_DIFF(" + compactPreResetEvidenceRefBeads + "..compactcommit) for tables [beads]"
	if !strings.Contains(out, want) {
		t.Fatalf("defer must prove only the writer's versioned tables (%q):\n%s", want, out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
	logData, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	log := string(logData)
	wantListing, _ := compactWriterTablesQueries(compactPreResetEvidenceRefBeads)
	if !strings.Contains(log, wantListing) {
		t.Fatalf("the proof must list the tables the writer changed:\n%s", log)
	}
	for _, proof := range []string{"DOLT_DIFF('", "DOLT_SCHEMA_DIFF('"} {
		if strings.Contains(log, proof+compactPreResetEvidenceRefBeads+"', 'compactcommit', 'wisps')") {
			t.Fatalf("the proof must not diff the dolt_ignore'd wisps table every flatten drops:\n%s", log)
		}
	}
	if strings.Contains(log, compactDeletedRowsQuery("compactcommit", "wisps")) {
		t.Fatalf("the proof must not count the deleted rows of the dolt_ignore'd wisps table every flatten drops:\n%s", log)
	}
}

// ga-daywc4 (#6245): a table the pre-reset writer dropped is absent at P, and
// a flatten that kept the drop leaves it absent at flatten_head too. Dolt
// cannot diff a table absent at both ends ("table not found"), so the proof
// does not diff it from P: it proves through DOLT_SCHEMA_DIFF(P, flatten_head)
// that the table stayed gone, and the run defers.
func TestCompactScriptDefersPreResetWriterTableDrop(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_before_flatten_same_count_update_dropped_table", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	want := "same-count table value hash drift proven additive-only via DOLT_DIFF(" + compactPreResetEvidenceRefBeads + "..compactcommit) for tables [beads]"
	if !strings.Contains(out, want) {
		t.Fatalf("defer must prove the tables that exist at P (%q):\n%s", want, out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
	logData, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	log := string(logData)
	_, wantDropped := compactWriterTablesQueries(compactPreResetEvidenceRefBeads)
	stayedGone := compactDroppedTableBackQuery(compactPreResetEvidenceRefBeads, "notes")
	if !compactLogHasQuery(log, stayedGone) {
		t.Fatalf("the proof must check that the table the writer dropped stayed gone (%q):\n%s", stayedGone, log)
	}
	assertCompactQueryBefore(t, log, wantDropped, stayedGone)
	for _, query := range []string{
		"DOLT_DIFF('" + compactPreResetEvidenceRefBeads + "', 'compactcommit', 'notes')",
		compactDeletedRowsQuery("compactcommit", "notes"),
	} {
		if strings.Contains(log, query) {
			t.Fatalf("a table the writer dropped has no rows at P to prove, so the proof must not run %q:\n%s", query, log)
		}
	}
}

// ga-daywc4 (#6245): a writer-race defer keeps the pre-reset branch on its
// pre-reset commit, and the pending-GC retry that follows keeps it there. The
// next flatten's pre-flight pin moves the branch to that run's pre-flight
// HEAD, so a flatten without a pre-reset writer releases the earlier writer's
// orphaned history instead of keeping it through every later full GC.
func TestCompactScriptFlattenMovesPreResetBranchOffEarlierWriterCommit(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	prereset := func(t *testing.T) string {
		t.Helper()
		data, err := os.ReadFile(fixture.stateFile + ".prereset-pin")
		if err != nil {
			t.Fatalf("read fake pre-reset branch target: %v", err)
		}
		return strings.TrimSpace(string(data))
	}

	firstOut, err := fixture.run(t, "writer_race_before_flatten_same_count_update", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	assertCompactWriterRaceDeferred(t, fixture, firstOut, err, "deferring, will retry next run")
	if got := prereset(t); got != "writercommit" {
		t.Fatalf("after the pre-reset race the branch names %q, want writercommit", got)
	}
	retryOut, err := fixture.run(t, "success", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil || !strings.Contains(retryOut, "pending_gc=present — retrying DOLT_GC --full") {
		t.Fatalf("the next run should retry the deferred full GC: %v\n%s", err, retryOut)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if _, statErr := os.Stat(pendingGC); !os.IsNotExist(statErr) {
		t.Fatalf("a successful pending-GC retry should clear its marker; stat=%v", statErr)
	}

	if err := os.Truncate(fixture.doltLog, 0); err != nil {
		t.Fatalf("truncate dolt log: %v", err)
	}
	for path, value := range map[string]string{
		fixture.stateFile:     "headcommit\n",
		fixture.hashStateFile: "hash-before\n",
		fixture.tagStateFile:  "rootcommit\n",
	} {
		if err := os.WriteFile(path, []byte(value), 0o644); err != nil {
			t.Fatalf("reset fixture state %s: %v", path, err)
		}
	}
	thirdOut, err := fixture.run(t, "writer_race_same_count_hash_drift_only", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(thirdOut, "pre_reset_HEAD=headcommit") {
		t.Fatalf("the later flatten must see no pre-reset writer:\n%s", thirdOut)
	}
	assertCompactWriterRaceDeferred(t, fixture, thirdOut, err, "deferring, will retry next run")
	if got := prereset(t); got != "headcommit" {
		t.Fatalf("after a later flatten without a pre-reset writer the branch names %q, want that run's pre-flight HEAD headcommit", got)
	}
	logData, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	if log := string(logData); strings.Contains(log, "'"+compactPreResetEvidenceRefBeads+"', 'writercommit')") {
		t.Fatalf("the later flatten must not pin the earlier writer's commit:\n%s", log)
	}
}

// A writer that commits during/after the post-flatten verify moves HEAD past
// the flatten's own commit. That difference proves a concurrent writer and the
// gain+drift quarantine is downgraded to a defer.
func TestCompactScriptDefersWhenWriterCommitsDuringVerify(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_during_verify", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(out, "table=beads gained rows during flatten") ||
		!strings.Contains(out, "value hash changed with row-count increase") {
		t.Fatalf("output missing the ambiguous gain+drift signal that the gate downgrades:\n%s", out)
	}
	if !strings.Contains(out, "post_verify_HEAD=writercommit") {
		t.Fatalf("defer message should report HEAD moving past the flatten commit:\n%s", out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
}

// The whole-database value hash also drifts when a concurrent writer adds rows.
// When per-table checks pass but the database hash drifts with a row gain and a
// writer is proven (HEAD moved past the flatten commit), the database-hash
// gain+drift quarantine is likewise downgraded to a defer.
func TestCompactScriptDefersWhenWriterCommitsCausingDatabaseHashDrift(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_db_hash_during_verify", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(out, "database value hash drift with row-count increase") {
		t.Fatalf("output missing the database-hash writer-race defer:\n%s", out)
	}
	if !strings.Contains(out, "post_verify_HEAD=writercommit") {
		t.Fatalf("defer message should report HEAD moving past the flatten commit:\n%s", out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
}

func TestCompactScriptDefersWhenWriterCommitsDuringDatabaseHash(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_after_postverify_before_db_hash", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(out, "database value hash drift") {
		t.Fatalf("output missing database-hash drift evidence:\n%s", out)
	}
	if !strings.Contains(out, "post_db_hash_HEAD=writercommit") {
		t.Fatalf("defer message should report HEAD moving across the database hash probe:\n%s", out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
}

// A writer can commit after the database-hash probes have both completed but
// immediately before full GC. The final HEAD fence must defer that run when it
// observes that movement. This is not quiescence — a writer can still commit
// after the probe — it narrows the window in which full GC starts against a
// known-active store.
func TestCompactScriptDefersWhenWriterCommitsAfterDatabaseHashBeforeGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_after_db_hash", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(out, "writer race detected during flatten verification") ||
		!strings.Contains(out, "final_verify_HEAD=writercommit") {
		t.Fatalf("output missing final verification writer-race fence:\n%s", out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring full GC until the next quiet run")
}

func TestCompactScriptDefersWhenDatabaseHashPreHeadProbeIsEmptyButPostProbeProvesWriter(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_db_hash_empty_pre_probe", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(out, "database value hash drift") {
		t.Fatalf("output missing database-hash drift evidence:\n%s", out)
	}
	if !strings.Contains(out, "pre_db_hash_HEAD=<empty>") ||
		!strings.Contains(out, "post_db_hash_HEAD=writercommit") {
		t.Fatalf("defer message should report empty pre-probe HEAD and writer post-probe HEAD:\n%s", out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
}

// A concurrent UPDATE that lands during the post-flatten verify leaves the
// row count unchanged but drifts the table's value hash — the same signal as
// corruption. HEAD moving past the flatten's own commit proves a writer, and
// diffing the pre-flight snapshot against the flatten commit shows the
// flatten itself never touched the table's rows (zero non-added rows), so
// the drift is entirely the writer's UPDATE. That combination downgrades the
// same-count-hash-drift quarantine to a defer.
func TestCompactScriptDefersProvenWriterRaceSameCountHashDrift(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_same_count_hash_drift_only", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if !strings.Contains(out, "table=beads value hash changed after flatten without row-count increase") {
		t.Fatalf("output missing the same-count hash-drift signal that the gate downgrades:\n%s", out)
	}
	if !strings.Contains(out, "post_verify_HEAD=writercommit") {
		t.Fatalf("defer message should report HEAD moving past the flatten commit:\n%s", out)
	}
	assertCompactWriterRaceDeferred(t, fixture, out, err, "deferring, will retry next run")
}

// Same proven writer race (HEAD moves past the flatten commit) but the
// preflight-to-flatten diff proof itself fails — the flatten commit shows a
// removed/modified row for the drifted table, so the drift cannot be
// attributed entirely to the writer. The defer downgrade must not apply and
// the run quarantines exactly as an unproven same-count drift would.
func TestCompactScriptQuarantinesSameCountDriftWhenDiffProofFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "writer_race_same_count_hash_drift_diff_fails", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite a failed additive-only diff proof:\n%s", out)
	}
	if !strings.Contains(out, "table=beads value hash changed after flatten without row-count increase") {
		t.Fatalf("output missing value-hash drift warning:\n%s", out)
	}
	logData, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	if strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("same-count value-hash drift with a failed diff proof must block full GC:\n%s", logData)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("failed diff proof should still write quarantine marker: %v", statErr)
	}
	assertCompactMarkerHasEvidence(t, marker,
		"reason=post-flatten table value hash changed without row-count increase",
		"integrity_table_drift=table=beads,before_rows=10,after_rows=10,before_hash=hash-beads-before,after_hash=hash-beads-after-writer,category=same_row_count_hash_drift",
		"flatten_pre_reset_head=headcommit",
		"flatten_head=compactcommit",
		"flatten_post_verify_head=writercommit",
		"decision=preserve_marker_manual_review_required",
	)
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if _, statErr := os.Stat(pendingGC); !os.IsNotExist(statErr) {
		t.Fatalf("failed diff proof must not write a pending-GC retry marker; stat=%v", statErr)
	}
}

func TestCompactScriptRetriesPendingGCAfterWriterRaceDefer(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	oldgenFile := filepath.Join(fixture.dataDir, "beads", ".dolt", "noms", "oldgen", "archive")
	if err := os.MkdirAll(filepath.Dir(oldgenFile), 0o755); err != nil {
		t.Fatalf("mkdir oldgen fixture: %v", err)
	}
	if err := os.WriteFile(oldgenFile, []byte("orphaned oldgen data"), 0o644); err != nil {
		t.Fatalf("write oldgen fixture: %v", err)
	}

	firstOut, err := fixture.run(t, "writer_race_during_verify", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	assertCompactWriterRaceDeferred(t, fixture, firstOut, err, "deferring, will retry next run")
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if compactedFrom := compactMarkerValue(t, pendingGC, "compacted_from_head"); compactedFrom != "headcommit" {
		t.Fatalf("pending-GC marker should preserve compaction source HEAD, got %q", compactedFrom)
	}

	secondOut, err := fixture.run(t, "below_threshold")
	if err != nil {
		t.Fatalf("second compact should retry pending-GC path:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "pending_gc=present") {
		t.Fatalf("second compact missing pending-GC retry explanation:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Count(log, "DOLT_GC") != 1 {
		t.Fatalf("writer-race defer should skip GC once, then run full GC on retry:\n%s", log)
	}
	if strings.Count(log, "DOLT_RESET") != 1 {
		t.Fatalf("pending-GC retry must not flatten again:\n%s", log)
	}
	if _, err := os.Stat(oldgenFile); !os.IsNotExist(err) {
		t.Fatalf("successful pending-GC retry should reclaim oldgen fixture, stat err=%v", err)
	}
	if _, err := os.Stat(pendingGC); !os.IsNotExist(err) {
		t.Fatalf("successful pending-GC retry should clear marker, stat err=%v", err)
	}
}

func TestCompactScriptRetriesRemotePendingGCAfterBeforeFlattenWriterRace(t *testing.T) {
	fixture := newCompactScriptFixture(t)

	firstOut, err := fixture.run(t, "remote_writer_race_before_flatten", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	assertCompactWriterRaceDeferred(t, fixture, firstOut, err, "deferring, will retry next run")
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	marker, err := os.ReadFile(pendingGC)
	if err != nil {
		t.Fatalf("writer-race defer should write pending-GC marker: %v", err)
	}
	for _, want := range []string{
		"remote=origin",
		"expected_remote_head=headcommit",
		"expected_remote_head_verified=1",
		"compacted_from_head=writercommit",
	} {
		if !strings.Contains(string(marker), want) {
			t.Fatalf("pending-GC marker missing %q:\n%s", want, marker)
		}
	}

	secondOut, err := fixture.run(t, "remote_writer_race_before_flatten", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("pending-GC retry should accept remote writer HEAD as compacted source and push: %v\n%s", err, secondOut)
	}
	if !strings.Contains(secondOut, "pending_gc=present") ||
		!strings.Contains(secondOut, "HEAD=writercommit matches compacted source head") ||
		!strings.Contains(secondOut, "pushed compacted main") {
		t.Fatalf("pending-GC retry missing remote writer-head success evidence:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Count(log, "DOLT_RESET") != 1 {
		t.Fatalf("pending-GC retry must not flatten again:\n%s", log)
	}
	if !strings.Contains(log, "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')") {
		t.Fatalf("pending-GC retry should push the remote-backed compaction:\n%s", log)
	}
	if _, err := os.Stat(pendingGC); !os.IsNotExist(err) {
		t.Fatalf("successful pending-GC retry should clear marker, stat err=%v", err)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	if _, err := os.Stat(pendingPush); !os.IsNotExist(err) {
		t.Fatalf("successful pending-GC retry should not leave pending-push marker, stat err=%v", err)
	}
}

func TestCompactScriptWriterRaceGateUsesFlagNotReasonText(t *testing.T) {
	sourcePath := filepath.Join(repoRoot(t), "commands", "compact", "run.sh")
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatalf("read compact script: %v", err)
	}
	source := string(data)
	if !strings.Contains(source, "verify_counts_saw_gain_hash_drift=1") {
		t.Fatalf("writer-race gate needs a dedicated gain+hash-drift flag")
	}
	if strings.Contains(source, `verify_counts_failure_reason" = "post-flatten table value hash changed with row-count increase"`) {
		t.Fatalf("writer-race gate must not depend on the human-readable failure reason")
	}
}

// Control: the same gain+drift signal with a STABLE HEAD (no writer proven) is a
// genuine anomaly and must still write the blocking quarantine marker and fail.
// This guards against the writer-race gate weakening real-corruption detection.
func TestCompactScriptStillQuarantinesGainAndHashDriftWithStableHead(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "same_table_replacement_with_row_gain", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("stable-HEAD gain+drift must remain a blocking failure:\n%s", out)
	}
	if strings.Contains(out, "writer race detected") {
		t.Fatalf("stable HEAD must not be misclassified as a writer race:\n%s", out)
	}
	if !strings.Contains(out, "post-flatten INTEGRITY check failed") {
		t.Fatalf("stable-HEAD gain+drift should escalate as an integrity failure:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten table value hash changed with row-count increase" {
		t.Fatalf("stable-HEAD gain+drift must quarantine with the gain+drift reason, got %q", reason)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("stable-HEAD gain+drift must block full GC:\n%s", string(data))
	}
}

// Production incident (hq, 2026-06-12): bd marks its high-churn wisp tables
// dolt_ignore'd, so they live only in the working set and exist in no commit
// root. The flatten (soft reset + commit) cannot stage or touch them, yet they
// were included in flatten integrity verification: concurrent wisp churn read
// as gain+drift with a stable HEAD, and the Option A DOLT_DIFF preservation
// probe structurally fails on a table that exists in no commit ("table not
// found") — fail-closed permanent quarantine, GC starvation. Unversioned
// tables must be excluded from flatten integrity verification: the
// verification set is the tables committed at the stable pre-flight HEAD.
func TestCompactScriptExcludesUnversionedTableChurnFromVerification(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "ignored_table_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("unversioned-table churn must not fail compaction: %v\n%s", err, out)
	}
	if !strings.Contains(out, "excluding unversioned table(s) from flatten verification") ||
		!strings.Contains(out, "wisps") {
		t.Fatalf("output missing unversioned-table exclusion notice:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("unversioned-table churn must NOT write a quarantine marker; stat=%v", statErr)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_HASHOF_TABLE('wisps')") {
		t.Fatalf("unversioned table must not be count/hash-verified:\n%s", string(data))
	}
	if !strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("compact must reach full GC after excluding unversioned churn:\n%s", string(data))
	}
}

// Companion to the unversioned-table exclusion: when a force-healed store
// (dolt#11131) inlines a dolt_ignore'd table into HEAD via DOLT_ADD('--force')
// + commit, SHOW TABLES AS OF HEAD returns it. The -Am flatten still cannot
// stage it, so its live count/hash drifts freely under concurrent writers.
// The fix queries dolt_ignore and excludes any committed table matched by an
// ignored=1 pattern from flatten integrity verification (#3541).
func TestCompactScriptExcludesDoltIgnoredCommittedTableFromVerification(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "ignored_committed_table_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("dolt_ignored committed table churn must not fail compaction: %v\n%s", err, out)
	}
	if !strings.Contains(out, "excluding dolt_ignored committed table(s) from flatten verification") ||
		!strings.Contains(out, "wisps") {
		t.Fatalf("output missing dolt_ignored committed table exclusion notice:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("dolt_ignored committed table churn must NOT write a quarantine marker; stat=%v", statErr)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_HASHOF_TABLE('wisps')") {
		t.Fatalf("dolt_ignored committed table must not be hash-verified:\n%s", string(data))
	}
	if !strings.Contains(string(data), "SELECT pattern FROM dolt_ignore WHERE ignored") {
		t.Fatalf("compact must query dolt_ignore to detect ignored committed tables:\n%s", string(data))
	}
	if !strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("compact must reach full GC after excluding dolt_ignored committed table:\n%s", string(data))
	}
}

// Companion to the unversioned-table exclusion: the whole-database value hash
// must be pinned to the committed root (DOLT_HASHOF_DB('HEAD')), not the bare
// working-set hash, or dolt_ignore'd-table churn drifts the database hash with
// no HEAD movement and quarantines via the same-count db-hash path.
func TestCompactScriptPinsDatabaseHashToCommittedRoot(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "ignored_table_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("working-set db hash drift must not fail compaction: %v\n%s", err, out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("working-set db hash drift must NOT write a quarantine marker; stat=%v", statErr)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	if !strings.Contains(string(data), "DOLT_HASHOF_DB('HEAD')") {
		t.Fatalf("database value hash must be pinned to the committed root:\n%s", string(data))
	}
	if !strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("compact must reach full GC when the committed root is stable:\n%s", string(data))
	}
}

// Production incident (hq, 2026-06-12, second mode): a bd writer left one
// uncommitted cell in a tracked table's working set before the compact ran.
// Per-table verification compares working-set values, so it passed; but the
// flatten's -Am committed that standing state, so the committed root at the
// flatten head differs from the pre-flight HEAD root with no HEAD movement —
// the database-hash check quarantined a by-design absorption. When per-table
// verification passed and DOLT_DIFF_STAT(pre-flight head, flatten head) is
// confined to verified tables, the drift is proven to be absorbed working-set
// state: defer and retry, exactly like the proven writer-race paths.
func TestCompactScriptDefersAbsorbedWorkingSetDbHashDrift(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "absorbed_ws_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("absorbed working-set drift must defer, not fail: %v\n%s", err, out)
	}
	if !strings.Contains(out, "absorbed working-set state") ||
		!strings.Contains(out, "deferring, will retry next run") {
		t.Fatalf("output missing absorbed working-set defer message:\n%s", out)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(quarantine); !os.IsNotExist(statErr) {
		t.Fatalf("absorbed working-set drift must NOT write a quarantine marker; stat=%v", statErr)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if reason := compactMarkerValue(t, pendingGC, "reason"); reason != "writer race during flatten deferred full GC" {
		t.Fatalf("absorbed working-set defer should record pending-GC retry marker, got reason %q", reason)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("absorbed working-set defer must skip GC this run:\n%s", string(data))
	}
}

// The absorbed-working-set proof must stay narrow: a committed-root drift that
// touches anything OUTSIDE the verified table set (system tables such as
// dolt_schemas, or a table the preflight never verified) is unexplained and
// keeps the fail-closed quarantine.
func TestCompactScriptStillQuarantinesDbHashDriftBeyondVerifiedTables(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "absorbed_ws_db_hash_drift_system_table", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("root drift beyond verified tables must remain a blocking failure:\n%s", out)
	}
	if !strings.Contains(out, "value hash changed without row-count increase") {
		t.Fatalf("output missing same-count db hash drift quarantine notice:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten value hash changed without row-count increase" {
		t.Fatalf("quarantine reason should identify db hash drift, got %q", reason)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("unexplained db root drift must block full GC:\n%s", string(data))
	}
}

// Production incident (hq 2026-08-03, sysadmin 2026-08-04): a store force-healed
// per #3541/dolt#11131 has dolt_ignore'd tables inlined into the committed root
// via DOLT_ADD('--force')+commit. preflight_counts correctly drops them from
// per-table verification, but DOLT_HASHOF_DB('HEAD') still counts them -- and
// the flatten's DOLT_RESET('--soft', root) un-tracks them while -Am cannot
// re-stage a dolt_ignore'd table, so the flatten commit DROPS them. The
// committed root drifts with a stable HEAD, every verified table stays
// byte-identical, and DOLT_DIFF_STAT names a table whose diff is a deletion --
// so #5049's added-only proof can never admit it and the database hard-
// quarantines, blocking compaction and GC indefinitely.
//
// The drop is by construction rather than evidence of loss: the rows stay in
// the working set, which DOLT_GC keeps reachable. Admit it on preflight's own
// positive identification and take the existing defer path. That converges --
// the defer leaves the flatten HEAD in place, and that HEAD no longer carries
// the table, so the next run sees an ordinary never-committed table.
func TestCompactScriptDefersDroppedDoltIgnoredTableDbHashDrift(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "dropped_ignored_table_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("dropped dolt_ignore'd table drift must defer, not fail: %v\n%s", err, out)
	}
	if !strings.Contains(out, "dropped dolt_ignore'd table(s) [wisps]") ||
		!strings.Contains(out, "deferring, will retry next run") {
		t.Fatalf("output missing dropped dolt_ignore'd table defer message:\n%s", out)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(quarantine); !os.IsNotExist(statErr) {
		t.Fatalf("dropped dolt_ignore'd table drift must NOT write a quarantine marker; stat=%v", statErr)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if reason := compactMarkerValue(t, pendingGC, "reason"); reason != "writer race during flatten deferred full GC" {
		t.Fatalf("dropped dolt_ignore'd table defer should record pending-GC retry marker, got reason %q", reason)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_HASHOF_TABLE('wisps')") {
		t.Fatalf("dolt_ignore'd committed table must not be hash-verified:\n%s", string(data))
	}
}

// Production incident (daa, 2026-08-04; hq, 2026-06): gc's read-only health
// probe creates __gc_read_only_probe in every managed database and never
// commits it. The flatten's -Am first-commits that table, so the committed
// root drifts with a stable HEAD and DOLT_DIFF_STAT names a table the
// preflight deliberately excluded — a systematic one-shot quarantine on the
// first threshold-crossing flatten of every gc-managed database. A table
// absent from the pre-flatten committed root cannot lose committed data by
// being first-committed, so an added-only content diff proves the drift
// benign: defer, exactly like the other absorbed-state paths.
func TestCompactScriptDefersFirstCommittedProbeTableDbHashDrift(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "first_commit_probe_table_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("first-committed probe table drift must defer, not fail: %v\n%s", err, out)
	}
	if !strings.Contains(out, "first-committed unversioned table(s) [__gc_read_only_probe]") ||
		!strings.Contains(out, "absorbed working-set state") ||
		!strings.Contains(out, "deferring, will retry next run") {
		t.Fatalf("output missing first-committed table defer message:\n%s", out)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(quarantine); !os.IsNotExist(statErr) {
		t.Fatalf("first-committed probe table drift must NOT write a quarantine marker; stat=%v", statErr)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if reason := compactMarkerValue(t, pendingGC, "reason"); reason != "writer race during flatten deferred full GC" {
		t.Fatalf("first-committed table defer should record pending-GC retry marker, got reason %q", reason)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("first-committed table defer must skip GC this run:\n%s", string(data))
	}
}

// The first-committed exemption is only as strong as its added-only proof: a
// first-committed table whose content diff reports removed/modified rows is
// unexplained and keeps the fail-closed quarantine.
func TestCompactScriptQuarantinesFirstCommittedTableWithNonAdditiveDiff(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "first_commit_table_nonadditive_diff", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("non-additive first-commit diff must remain a blocking failure:\n%s", out)
	}
	if !strings.Contains(out, "committed-root drift includes unproven table(s)") ||
		!strings.Contains(out, "__gc_read_only_probe") {
		t.Fatalf("output must name the unproven first-committed table:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten value hash changed without row-count increase" {
		t.Fatalf("quarantine reason should identify db hash drift, got %q", reason)
	}
	if tables := compactMarkerValue(t, marker, "db_root_drift_stat_tables"); tables != "__gc_read_only_probe" {
		t.Fatalf("quarantine marker should record the drift table list, got %q", tables)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("unproven first-commit drift must block full GC:\n%s", string(data))
	}
}

// A failed content-diff probe proves nothing, so it quarantines — and the
// probe's own stderr must reach the operator, or the next incident of this
// class is undiagnosable from the run log alone.
func TestCompactScriptQuarantinesFirstCommittedTableWhenDiffProbeFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "first_commit_table_diff_probe_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first-commit diff probe failure must remain a blocking failure:\n%s", out)
	}
	if !strings.Contains(out, "probe table diff unavailable") {
		t.Fatalf("output missing the diff probe's stderr:\n%s", out)
	}
	if !strings.Contains(out, "committed-root drift includes unproven table(s)") {
		t.Fatalf("output missing unproven-table diagnosis:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten value hash changed without row-count increase" {
		t.Fatalf("quarantine reason should identify db hash drift, got %q", reason)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("unprovable first-commit drift must block full GC:\n%s", string(data))
	}
}

// The daa incident shape exactly: the committed-root drift covers both tables
// whose working-set values the preflight verified AND the first-committed
// probe table. Each table is proven independently, so the run defers.
func TestCompactScriptDefersMixedVerifiedAndFirstCommittedDrift(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "absorbed_ws_plus_first_commit_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("mixed verified + first-committed drift must defer, not fail: %v\n%s", err, out)
	}
	if !strings.Contains(out, "verified table(s) [beads]") ||
		!strings.Contains(out, "first-committed unversioned table(s) [__gc_read_only_probe]") {
		t.Fatalf("defer message must distinguish verified from first-committed tables:\n%s", out)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(quarantine); !os.IsNotExist(statErr) {
		t.Fatalf("mixed proven drift must NOT write a quarantine marker; stat=%v", statErr)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if reason := compactMarkerValue(t, pendingGC, "reason"); reason != "writer race during flatten deferred full GC" {
		t.Fatalf("mixed proven drift should record pending-GC retry marker, got reason %q", reason)
	}
}

// A dirty dolt_ignore is itself first-committed by the flatten's -Am, which
// just moves the trap from the probe table onto dolt_ignore. Version it in its
// own commit before the pre-flight snapshot so the flatten's diff stays
// confined to real tables.
func TestCompactScriptVersionsDirtyDoltIgnoreBeforeFlatten(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "dirty_dolt_ignore_preflight", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("dirty dolt_ignore must not fail compaction: %v\n%s", err, out)
	}
	if !strings.Contains(out, "versioned dirty dolt_ignore before flatten") {
		t.Fatalf("output missing dolt_ignore versioning notice:\n%s", out)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	log := string(data)
	addAt := strings.Index(log, "DOLT_ADD('dolt_ignore')")
	commitAt := strings.Index(log, "DOLT_COMMIT('-m', 'compaction: version dolt_ignore')")
	resetAt := strings.Index(log, "DOLT_RESET")
	if addAt < 0 || commitAt < 0 || resetAt < 0 {
		t.Fatalf("dirty dolt_ignore must be staged and committed before the flatten:\n%s", log)
	}
	if addAt > commitAt || commitAt > resetAt {
		t.Fatalf("dolt_ignore versioning must run before the flatten's reset:\n%s", log)
	}
	if !strings.Contains(log, "DOLT_GC") {
		t.Fatalf("compact must reach full GC after versioning dolt_ignore:\n%s", log)
	}
}

// The dolt_ignore preamble is an optimization, not a gate: if staging the
// dirty table fails the run must warn, surface the server's error, and flatten
// anyway. Blocking the flatten here would strand GC on every database whose
// dolt_status the server refuses to stage.
func TestCompactScriptProceedsWhenDoltIgnoreStagingFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "dirty_dolt_ignore_add_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("failed dolt_ignore staging must not block compaction: %v\n%s", err, out)
	}
	if !strings.Contains(out, "staging dirty dolt_ignore failed") {
		t.Fatalf("output missing dolt_ignore staging warning:\n%s", out)
	}
	if !strings.Contains(out, "dolt_ignore staging refused") {
		t.Fatalf("output missing the server error behind the staging failure:\n%s", out)
	}
	assertCompactReachedGCWithoutQuarantine(t, fixture)
}

// Same contract one step later: DOLT_ADD succeeded and staged the row, but the
// targeted commit failed. Warn, surface the error, flatten anyway.
func TestCompactScriptProceedsWhenDoltIgnoreCommitFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "dirty_dolt_ignore_commit_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("failed dolt_ignore commit must not block compaction: %v\n%s", err, out)
	}
	if !strings.Contains(out, "committing dirty dolt_ignore failed") {
		t.Fatalf("output missing dolt_ignore commit warning:\n%s", out)
	}
	if !strings.Contains(out, "dolt_ignore commit refused") {
		t.Fatalf("output missing the server error behind the commit failure:\n%s", out)
	}
	if strings.Contains(out, "versioned dirty dolt_ignore before flatten") {
		t.Fatalf("a failed commit must not claim dolt_ignore was versioned:\n%s", out)
	}
	assertCompactReachedGCWithoutQuarantine(t, fixture)
}

// assertCompactReachedGCWithoutQuarantine pins the shared tail of the
// dolt_ignore preamble failure cases: the flatten and full GC still ran, and
// nothing wrote a quarantine marker.
func assertCompactReachedGCWithoutQuarantine(t *testing.T, fixture compactScriptFixture) {
	t.Helper()
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	log := string(data)
	if !strings.Contains(log, "DOLT_GC") {
		t.Fatalf("compact must still flatten and GC after a failed dolt_ignore preamble:\n%s", log)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(quarantine); !os.IsNotExist(statErr) {
		t.Fatalf("a failed dolt_ignore preamble must NOT quarantine the database; stat=%v", statErr)
	}
}

// Dry-run must stay read-only: the dolt_ignore versioning preamble is a
// mutation and is skipped along with the flatten.
func TestCompactScriptDryRunSkipsDoltIgnoreVersioning(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "dirty_dolt_ignore_preflight",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500", "GC_DOLT_COMPACT_DRY_RUN=1")
	if err != nil {
		t.Fatalf("dry-run must succeed: %v\n%s", err, out)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read fake dolt log: %v", readErr)
	}
	log := string(data)
	if strings.Contains(log, "DOLT_ADD") || strings.Contains(log, "DOLT_COMMIT") {
		t.Fatalf("dry-run must not stage or commit dolt_ignore:\n%s", log)
	}
}

func TestCompactScriptFailsOnRowCountDecreaseBeforeGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite row-count decrease:\n%s", out)
	}
	if !strings.Contains(out, "post-flatten INTEGRITY check failed") {
		t.Fatalf("output missing integrity failure:\n%s", out)
	}
	if !strings.Contains(out, "row counts decreased; investigate before re-running") {
		t.Fatalf("integrity failure missing investigation guidance:\n%s", out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("row-count decrease must not run full GC:\n%s", data)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("row-count decrease should write quarantine marker: %v", err)
	}
}

func TestCompactScriptReportsPostFlattenRowCountProbeFailureSeparately(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "row_count_failure_after_flatten", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite post-flatten row count probe failure:\n%s", out)
	}
	if !strings.Contains(out, "post-flatten row count probe failed") {
		t.Fatalf("output missing post-flatten row-count probe failure:\n%s", out)
	}
	if strings.Contains(out, "row counts decreased; investigate before re-running") {
		t.Fatalf("probe failure must not be reported as a row-count decrease:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten row count probe failed" {
		t.Fatalf("quarantine reason should identify probe failure, got %q", reason)
	}
}

func TestCompactScriptQuarantinesPostFlattenTableListDriftBeforeFullGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "post_flatten_table_appears", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite a new table appearing after preflight:\n%s", out)
	}
	if !strings.Contains(out, "table=notes appeared after pre-flight snapshot") ||
		!strings.Contains(out, "post-flatten table list changed") {
		t.Fatalf("output missing post-flatten table-list drift quarantine:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("post-flatten table-list drift must block full GC:\n%s", logData)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten table list changed" {
		t.Fatalf("quarantine reason should identify table-list drift, got %q", reason)
	}
}

func TestCompactScriptReportsPostFlattenTableListProbeFailureSeparately(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "post_flatten_table_list_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite post-flatten table-list probe failure:\n%s", out)
	}
	if !strings.Contains(out, "post-flatten table list probe failed") ||
		!strings.Contains(out, "information_schema unavailable after flatten") {
		t.Fatalf("output missing post-flatten table-list probe failure:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("post-flatten table-list probe failure must block full GC:\n%s", logData)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten table list probe failed" {
		t.Fatalf("quarantine reason should identify table-list probe failure, got %q", reason)
	}
}

func TestCompactScriptQuarantinesPostFlattenInvalidTableNameBeforeFullGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "post_flatten_invalid_table_name", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite an invalid table name after preflight:\n%s", out)
	}
	if !strings.Contains(out, "invalid table name after flatten table=bad/name") ||
		!strings.Contains(out, "post-flatten table list changed") {
		t.Fatalf("output missing post-flatten invalid-table-name quarantine:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("post-flatten invalid table name must block full GC:\n%s", logData)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten table list changed" {
		t.Fatalf("quarantine reason should identify table-list drift, got %q", reason)
	}
}

func TestCompactScriptPreservesRowGainReasonForDatabaseHashDrift(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "row_count_gain_with_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite database value-hash drift after row-count gain:\n%s", out)
	}
	if !strings.Contains(out, "gained rows during flatten") ||
		!strings.Contains(out, "value hash changed with row-count increase") {
		t.Fatalf("output missing row-count-gain database hash drift reason:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("database hash drift after row-count gain must block full GC:\n%s", logData)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten value hash changed with row-count increase" {
		t.Fatalf("quarantine reason should identify DB hash drift after row-count gain, got %q", reason)
	}
}

func TestCompactScriptPreservesNoGainReasonForDatabaseHashDrift(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite database value-hash drift without row-count gain:\n%s", out)
	}
	if !strings.Contains(out, "value hash changed without row-count increase") {
		t.Fatalf("output missing no-gain database hash drift reason:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("database hash drift without row-count gain must block full GC:\n%s", logData)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten value hash changed without row-count increase" {
		t.Fatalf("quarantine reason should identify DB hash drift without row-count gain, got %q", reason)
	}
}

func TestCompactScriptPreservesPrimaryIntegrityReasonBeforeLaterProbeFailure(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "same_count_hash_drift_then_probe_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite same-count hash drift and later probe failure:\n%s", out)
	}
	if !strings.Contains(out, "table=notes value hash changed after flatten without row-count increase") {
		t.Fatalf("output missing primary hash-drift warning:\n%s", out)
	}
	if !strings.Contains(out, "post-flatten row count failed for table=beads") {
		t.Fatalf("output missing later probe failure:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten table value hash changed without row-count increase" {
		t.Fatalf("quarantine reason should preserve primary integrity failure, got %q", reason)
	}
}

func TestCompactScriptIntegrityReasonOutranksEarlierProbeFailure(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "probe_failure_then_same_count_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite probe failure and later hash drift:\n%s", out)
	}
	if !strings.Contains(out, "post-flatten row count failed for table=beads") {
		t.Fatalf("output missing initial probe failure:\n%s", out)
	}
	if !strings.Contains(out, "table=notes value hash changed after flatten without row-count increase") {
		t.Fatalf("output missing later hash-drift warning:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten table value hash changed without row-count increase" {
		t.Fatalf("quarantine reason should prefer integrity failure over earlier probe failure, got %q", reason)
	}
}

func TestCompactScriptQuarantinesSameRowCountWriterBeforeFullGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "same_row_count_writer", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite same-row-count value-hash drift:\n%s", out)
	}
	if !strings.Contains(out, "value hash changed after flatten") {
		t.Fatalf("output missing value-hash drift warning:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if !strings.Contains(log, "DOLT_HASHOF_DB") {
		t.Fatalf("same-row-count writer test should probe database value hash:\n%s", log)
	}
	if strings.Contains(log, "DOLT_GC") {
		t.Fatalf("same-row-count value-hash drift must block full GC:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("same-row-count value-hash drift should write quarantine marker: %v", err)
	}
	assertCompactMarkerHasEvidence(t, marker,
		"reason=post-flatten table value hash changed without row-count increase",
		"integrity_table_drift=table=beads,before_rows=10,after_rows=10,before_hash=hash-beads-before,after_hash=hash-beads-after-writer,category=same_row_count_hash_drift",
		"flatten_preflight_head=headcommit",
		"flatten_pre_reset_head=headcommit",
		"flatten_head=compactcommit",
		"preflight_db_value_hash=hash-before",
		"decision=preserve_marker_manual_review_required",
		"clear_decision=clear_only_after_clean_worktree_reachable_server_healthy_bead_queries_and_diff_hash_evidence_proves_no_loss",
	)
}

// ga-daywc4 (#6245): the flatten-window defer needs a HEAD-proven writer.
// With HEAD stable across pre-flight, the pre-reset probe and post-verify,
// same-count hash drift quarantines exactly as before, even when a diff would
// show the table preserved: the proof is never consulted.
func TestCompactScriptQuarantinesStableHeadSameCountDriftWithoutDiffProof(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "stable_head_same_count_drift_diff_preserved", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite same-count drift with no HEAD-proven writer:\n%s", out)
	}
	if !strings.Contains(out, "table=beads value hash changed after flatten without row-count increase") {
		t.Fatalf("output missing the same-count hash-drift signal:\n%s", out)
	}
	if strings.Contains(out, "writer race detected") || strings.Contains(out, "deferring, will retry next run") {
		t.Fatalf("a stable HEAD must not be treated as a writer race:\n%s", out)
	}
	logData, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	log := string(logData)
	for _, forbidden := range []string{"DOLT_DIFF(", "SELECT 1 FROM DOLT_LOG(", "DOLT_GC"} {
		if strings.Contains(log, forbidden) {
			t.Fatalf("stable-HEAD same-count drift must quarantine without %s:\n%s", forbidden, log)
		}
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	assertCompactMarkerHasEvidence(t, marker,
		"reason=post-flatten table value hash changed without row-count increase",
		"integrity_table_drift=table=beads,before_rows=10,after_rows=10,before_hash=hash-beads-before,after_hash=hash-beads-after-writer,category=same_row_count_hash_drift",
		"flatten_preflight_head=headcommit",
		"flatten_pre_reset_head=headcommit",
		"flatten_head=compactcommit",
		"flatten_post_verify_head=compactcommit",
	)
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if _, statErr := os.Stat(pendingGC); !os.IsNotExist(statErr) {
		t.Fatalf("stable-HEAD same-count drift must not write a pending-GC marker; stat=%v", statErr)
	}
}

func TestCompactScriptFailsOnEmptyPreflightValueHash(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "db_hash_empty", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite empty preflight value hash:\n%s", out)
	}
	if !strings.Contains(out, "pre-flatten value hash probe returned empty value") {
		t.Fatalf("output missing empty preflight hash failure:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_RESET") {
		t.Fatalf("empty preflight hash must fail before flatten:\n%s", logData)
	}
}

func TestCompactScriptFailsOnEmptyPreflightTableValueHash(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "table_hash_empty", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite empty preflight table value hash:\n%s", out)
	}
	if !strings.Contains(out, "pre-flight table value hash returned empty value") {
		t.Fatalf("output missing empty preflight table hash failure:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_RESET") {
		t.Fatalf("empty preflight table hash must fail before flatten:\n%s", logData)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("empty preflight table hash must not write quarantine marker")
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat quarantine marker: %v", err)
	}
}

func TestCompactScriptQuarantinesEmptyPostflightValueHashBeforeFullGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "db_hash_empty_after_flatten", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite empty postflight value hash:\n%s", out)
	}
	if !strings.Contains(out, "post-flatten value hash probe returned empty value") {
		t.Fatalf("output missing empty postflight hash failure:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if !strings.Contains(log, "DOLT_RESET") {
		t.Fatalf("postflight hash test should flatten before detecting empty hash:\n%s", log)
	}
	if strings.Contains(log, "DOLT_GC") {
		t.Fatalf("empty postflight hash must block full GC:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("empty postflight hash should write quarantine marker: %v", err)
	}
	assertCompactMarkerHasEvidence(t, marker,
		"reason=post-flatten value hash probe returned empty value",
		"flatten_preflight_head=headcommit",
		"flatten_head=compactcommit",
		"preflight_db_value_hash=hash-before",
		"postflight_db_value_hash=",
		"decision=preserve_marker_manual_review_required",
	)
}

func TestCompactScriptDoesNotCarryQuarantineEvidenceAcrossDatabases(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	if err := os.MkdirAll(filepath.Join(fixture.dataDir, "zed", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir second dolt db: %v", err)
	}

	out, err := fixture.run(t, "second_db_post_flatten_head_empty", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite second database HEAD probe failure:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "zed")
	if got := compactMarkerValue(t, marker, "postflight_db_value_hash"); got != "" {
		t.Fatalf("second database marker inherited postflight hash %q from the first database", got)
	}
}

func TestCompactScriptQuarantinesEmptyPostflightTableValueHashBeforeFullGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "table_hash_empty_after_flatten", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite empty postflight table value hash:\n%s", out)
	}
	if !strings.Contains(out, "post-flatten table value hash returned empty value") {
		t.Fatalf("output missing empty postflight table hash failure:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if !strings.Contains(log, "DOLT_RESET") {
		t.Fatalf("postflight table hash test should flatten before detecting empty hash:\n%s", log)
	}
	if strings.Contains(log, "DOLT_GC") {
		t.Fatalf("empty postflight table hash must block full GC:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten table value hash probe failed" {
		t.Fatalf("quarantine reason should identify table hash probe failure, got %q", reason)
	}
}

func TestCompactScriptSurfacesRootCommitProbeFailureStderr(t *testing.T) {
	out, doltLog, err := runCompactScriptCommand(t, "root_commit_failure")
	if err == nil {
		t.Fatalf("compact succeeded despite root commit failure:\n%s", out)
	}
	if !strings.Contains(out, "root commit probe failed") || !strings.Contains(out, "root commit exploded") {
		t.Fatalf("output missing root commit failure stderr:\n%s", out)
	}
	if strings.Contains(out, "root commit probe failed — skip") {
		t.Fatalf("root commit hard failure must not be logged as a skip:\n%s", out)
	}
	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(data), "DOLT_RESET") || strings.Contains(string(data), "DOLT_COMMIT") {
		t.Fatalf("root commit failure must not flatten:\n%s", data)
	}
}

func TestCompactScriptSurfacesRowCountProbeFailureStderr(t *testing.T) {
	out, doltLog, err := runCompactScriptCommand(t, "row_count_failure")
	if err == nil {
		t.Fatalf("compact succeeded despite row count failure:\n%s", out)
	}
	if !strings.Contains(out, "row count probe failed") || !strings.Contains(out, "row count exploded") {
		t.Fatalf("output missing row count failure stderr:\n%s", out)
	}
	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(data), "DOLT_RESET") || strings.Contains(string(data), "DOLT_COMMIT") {
		t.Fatalf("row count failure must not flatten:\n%s", data)
	}
}

func TestCompactScriptFailsOnInvalidTableNameBeforeRowCount(t *testing.T) {
	out, doltLog, err := runCompactScriptCommand(t, "invalid_table_name")
	if err == nil {
		t.Fatalf("compact succeeded despite invalid table name:\n%s", out)
	}
	if !strings.Contains(out, "invalid table name from information_schema") {
		t.Fatalf("output missing invalid table name failure:\n%s", out)
	}
	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(data), "SELECT COUNT(*) FROM `bad/name`") {
		t.Fatalf("invalid table name reached row-count SQL:\n%s", data)
	}
	if strings.Contains(string(data), "DOLT_RESET") || strings.Contains(string(data), "DOLT_COMMIT") {
		t.Fatalf("invalid table name must not flatten:\n%s", data)
	}
}

func TestCompactScriptRestoresHeadWhenFlattenCommitFails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "commit_failure_after_reset", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite reset-success commit failure:\n%s", out)
	}
	if !strings.Contains(out, "commit rejected after reset") {
		t.Fatalf("output missing commit failure stderr:\n%s", out)
	}
	if !strings.Contains(out, "restored pre-flatten HEAD=headcommit") {
		t.Fatalf("output missing restore confirmation:\n%s", out)
	}
	state, err := os.ReadFile(fixture.stateFile)
	if err != nil {
		t.Fatalf("read fake dolt state: %v", err)
	}
	if strings.TrimSpace(string(state)) != "headcommit" {
		t.Fatalf("HEAD not restored, state=%q", state)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if !strings.Contains(log, "DOLT_RESET('--hard', 'headcommit')") {
		t.Fatalf("flatten failure did not restore original HEAD:\n%s", log)
	}
	if strings.Contains(log, "DOLT_GC") {
		t.Fatalf("flatten failure must not run full GC:\n%s", log)
	}
}

func TestCompactScriptRefusesToRestoreOverExternalHeadAdvance(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "commit_failure_after_external_head_advance", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite reset-success commit failure after external writer:\n%s", out)
	}
	if !strings.Contains(out, "commit rejected after external writer advanced HEAD") {
		t.Fatalf("output missing commit failure stderr:\n%s", out)
	}
	if !strings.Contains(out, "manual repair required") {
		t.Fatalf("output missing manual repair warning:\n%s", out)
	}
	state, err := os.ReadFile(fixture.stateFile)
	if err != nil {
		t.Fatalf("read fake dolt state: %v", err)
	}
	if strings.TrimSpace(string(state)) != "writercommit" {
		t.Fatalf("external writer HEAD was overwritten, state=%q", state)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Contains(log, "DOLT_RESET('--hard', 'headcommit')") {
		t.Fatalf("flatten failure must not hard-reset over external writer HEAD:\n%s", log)
	}
	if strings.Contains(log, "DOLT_GC") {
		t.Fatalf("flatten failure must not run full GC:\n%s", log)
	}
}

func TestCompactScriptSurfacesFlattenFailureStderr(t *testing.T) {
	out, _, err := runCompactScriptCommand(t, "flatten_failure")
	if err == nil {
		t.Fatalf("compact succeeded despite flatten failure:\n%s", out)
	}
	if !strings.Contains(out, "reset exploded") {
		t.Fatalf("output missing Dolt reset/commit stderr:\n%s", out)
	}
}

func TestCompactScriptSurfacesGCFailureStderr(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "gc_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite DOLT_GC failure:\n%s", out)
	}
	if !strings.Contains(out, "gc exploded") {
		t.Fatalf("output missing Dolt GC stderr:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("GC failure should write pending-GC marker: %v", err)
	}
}

// writeCompactDoltConfig renders a sql-server config the way both managed
// config writers do, with the given listener.read_timeout_millis.
func writeCompactDoltConfig(t *testing.T, path, readTimeoutMillis string) {
	t.Helper()
	config := "listener:\n  port: 3307\n  read_timeout_millis: " + readTimeoutMillis + "\n  write_timeout_millis: 300000\n"
	if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
		t.Fatalf("write dolt config: %v", err)
	}
}

// The listener's read_timeout_millis is a wall-clock cap on any statement that
// produces no rows, and DOLT_GC produces none until it finishes. The server
// reports the kill as "context canceled", "connection was closed" or "row read
// wait bigger than connection timeout", which read like a network fault. A GC
// that ran as long as the rendered ceiling must be blamed on it, with the live
// value and the city.toml override. A GC canceled well short of the ceiling
// was ended by something else, so the ceiling must not be blamed. Either way
// the pending-GC marker stays behind.
func TestCompactScriptNamesReadTimeoutWhenFullGCIsCanceled(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mode        string
		serverError string
		// The fake GC fails at once unless its mode sleeps, so a 1000 ms
		// ceiling is one the run reached and a 120000 ms ceiling is one it
		// fell far short of. The slow modes pin which clock is compared: a
		// GC that sleeps 2s reaches a 2000 ms ceiling, while a 3s flatten
		// before an instant GC takes the whole run to a 4000 ms ceiling but
		// leaves the GC itself short of it.
		readTimeoutMillis string
		blamed            bool
	}{
		{name: "context_canceled", mode: "gc_read_timeout", serverError: "context canceled", readTimeoutMillis: "1000", blamed: true},
		{name: "connection_was_closed", mode: "gc_connection_closed", serverError: "connection was closed", readTimeoutMillis: "1000", blamed: true},
		{name: "row_read_wait", mode: "gc_row_read_wait", serverError: "row read wait bigger than connection timeout", readTimeoutMillis: "1000", blamed: true},
		{name: "canceled_before_ceiling", mode: "gc_read_timeout", serverError: "context canceled", readTimeoutMillis: "120000"},
		{name: "slow_gc_reaches_ceiling", mode: "gc_read_timeout_slow", serverError: "context canceled", readTimeoutMillis: "2000", blamed: true},
		{name: "slow_flatten_does_not_count", mode: "gc_read_timeout_after_slow_flatten", serverError: "context canceled", readTimeoutMillis: "4000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			stateDir := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt")
			managedConfig := filepath.Join(stateDir, "dolt-config.yaml")
			writeCompactDoltConfig(t, managedConfig, tc.readTimeoutMillis)

			out, err := fixture.run(t, tc.mode, "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err == nil {
				t.Fatalf("compact succeeded despite DOLT_GC cancellation:\n%s", out)
			}
			if !strings.Contains(out, tc.serverError) {
				t.Fatalf("output missing the server's own error text %q:\n%s", tc.serverError, out)
			}
			ceiling := "listener.read_timeout_millis=" + tc.readTimeoutMillis + " ceiling in " + managedConfig
			want := []string{
				"before the " + ceiling + ", so that timeout did not end it",
				"look in the sql-server log for a stop, restart, or dropped connection",
			}
			unwanted := []string{"ended DOLT_GC", "city.toml", "gc dolt restart"}
			if tc.blamed {
				want = []string{
					"the managed sql-server ended DOLT_GC after ",
					"s at its " + ceiling,
					"the next full GC hits the same ceiling",
					"raise it via city.toml [dolt] read_timeout_millis (keep it under half of write_timeout_millis), then gc dolt restart",
				}
				unwanted = []string{"so that timeout did not end it", "pending-GC retry fails"}
			}
			for _, w := range want {
				if !strings.Contains(out, w) {
					t.Fatalf("output missing %q:\n%s", w, out)
				}
			}
			for _, u := range unwanted {
				if strings.Contains(out, u) {
					t.Fatalf("output must not contain %q:\n%s", u, out)
				}
			}
			marker := filepath.Join(stateDir, "compact-pending-gc", "beads")
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("canceled GC should still write the pending-GC marker: %v", err)
			}
		})
	}
}

// Without a readable rendered config the run time cannot be checked against
// the ceiling, so the diagnostic names the setting, hedges, and sends the
// operator to the server log before the remedy.
func TestCompactScriptNamesReadTimeoutWithoutRenderedConfig(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "gc_read_timeout", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite DOLT_GC cancellation:\n%s", out)
	}
	for _, want := range []string{
		"most likely by the managed sql-server at its listener.read_timeout_millis ceiling",
		"if the sql-server log shows an i/o timeout on that connection, raise it via city.toml [dolt] read_timeout_millis",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"read_timeout_millis=", "ended DOLT_GC"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("no rendered config, so the output must not contain %q:\n%s", unwanted, out)
		}
	}
}

// An explicit external-local target is a sql-server Gas City does not manage.
// The server reads its own config, never the managed pack state, and
// city.toml cannot reconfigure it, so a leftover managed config must not be
// quoted and the remedy must be target-neutral. GC_DOLT_CONFIG_FILE names the
// server's config when the caller knows it.
func TestCompactScriptNamesReadTimeoutForExternalLocalTarget(t *testing.T) {
	for _, tc := range []struct {
		name string
		// configFile returns GC_DOLT_CONFIG_FILE, or "" to leave it unset.
		configFile func(t *testing.T, externalRoot string) string
		quoted     bool
	}{
		{
			name: "order_sentinel_config_absent",
			configFile: func(_ *testing.T, externalRoot string) string {
				return filepath.Join(externalRoot, "dolt-config.yaml")
			},
		},
		{
			name:       "config_file_unset",
			configFile: func(*testing.T, string) string { return "" },
		},
		{
			name: "server_config_rendered",
			configFile: func(t *testing.T, externalRoot string) string {
				path := filepath.Join(externalRoot, "server-config.yaml")
				writeCompactDoltConfig(t, path, "1000")
				return path
			},
			quoted: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			stateDir := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt")
			managedConfig := filepath.Join(stateDir, "dolt-config.yaml")
			writeCompactDoltConfig(t, managedConfig, "1000")
			externalRoot := filepath.Join(stateDir, "external-target")
			if err := os.MkdirAll(filepath.Join(externalRoot, "beads", ".dolt"), 0o755); err != nil {
				t.Fatalf("mkdir external target db: %v", err)
			}
			env := []string{
				"GC_DOLT_MANAGED_LOCAL=0",
				"GC_DOLT_HOST=127.0.0.2",
				"GC_DOLT_DATA_DIR=" + externalRoot,
				"GC_DOLT_STATE_FILE=" + filepath.Join(externalRoot, "dolt-state.json"),
				"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
			}
			configFile := tc.configFile(t, externalRoot)
			if configFile != "" {
				env = append(env, "GC_DOLT_CONFIG_FILE="+configFile)
			}

			out, err := fixture.run(t, "gc_read_timeout", env...)
			if err == nil {
				t.Fatalf("compact succeeded despite DOLT_GC cancellation:\n%s", out)
			}
			want := []string{"most likely by the sql-server at its listener.read_timeout_millis ceiling"}
			unwanted := []string{"read_timeout_millis="}
			if tc.quoted {
				want = []string{"the sql-server ended DOLT_GC after ", "s at its listener.read_timeout_millis=1000 ceiling in " + configFile}
				unwanted = nil
			}
			want = append(want, "raise it in that sql-server's own config, then restart the server")
			unwanted = append(unwanted, managedConfig, "managed sql-server", "city.toml", "gc dolt restart")
			for _, w := range want {
				if !strings.Contains(out, w) {
					t.Fatalf("output missing %q:\n%s", w, out)
				}
			}
			for _, u := range unwanted {
				if strings.Contains(out, u) {
					t.Fatalf("external-local target output must not contain %q:\n%s", u, out)
				}
			}
		})
	}
}

// An ordinary GC failure carries none of the read-deadline signatures and must
// not be blamed on the listener timeout.
func TestCompactScriptDoesNotBlameReadTimeoutForOtherGCFailures(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "gc_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite DOLT_GC failure:\n%s", out)
	}
	if strings.Contains(out, "read_timeout_millis") {
		t.Fatalf("plain GC failure must not mention the read timeout:\n%s", out)
	}
}

func TestCompactScriptRetriesFullGCForBelowThresholdPendingMarker(t *testing.T) {
	fixture := newCompactScriptFixture(t)

	firstOut, err := fixture.run(t, "gc_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact succeeded despite DOLT_GC failure:\n%s", firstOut)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	marker, err := os.ReadFile(pendingGC)
	if err != nil {
		t.Fatalf("GC failure should write pending-GC marker: %v", err)
	}
	if !strings.Contains(string(marker), "expected_remote_head_verified=0") ||
		!strings.Contains(string(marker), "compacted_from_head=headcommit") {
		t.Fatalf("pending-GC marker should preserve unverified empty remote contract:\n%s", marker)
	}

	secondOut, err := fixture.run(t, "below_threshold")
	if err != nil {
		t.Fatalf("second compact should retry pending-GC path:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "pending_gc=present") {
		t.Fatalf("second compact missing pending-GC retry explanation:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Count(log, "DOLT_GC") < 2 {
		t.Fatalf("expected initial full GC and below-threshold retry:\n%s", log)
	}
	if strings.Count(log, "DOLT_RESET") != 1 {
		t.Fatalf("below-threshold retry must not flatten again:\n%s", log)
	}
	if _, err := os.Stat(pendingGC); !os.IsNotExist(err) {
		t.Fatalf("successful pending-GC retry should clear marker, stat err=%v", err)
	}
}

func TestCompactScriptRetriesPendingGCThenPushesRemote(t *testing.T) {
	fixture := newCompactScriptFixture(t)

	firstOut, err := fixture.run(t, "remote_gc_failure_once", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact succeeded despite one-shot DOLT_GC failure:\n%s", firstOut)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	marker, err := os.ReadFile(pendingGC)
	if err != nil {
		t.Fatalf("GC failure should write pending-GC marker: %v", err)
	}
	if !strings.Contains(string(marker), "remote=origin") ||
		!strings.Contains(string(marker), "expected_remote_head=headcommit") ||
		!strings.Contains(string(marker), "expected_remote_head_verified=1") ||
		!strings.Contains(string(marker), "compacted_from_head=headcommit") {
		t.Fatalf("pending-GC marker should preserve remote push contract:\n%s", marker)
	}

	secondOut, err := fixture.run(t, "remote_gc_failure_once", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("second compact should retry pending-GC path and push remote:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "pending_gc=present") ||
		!strings.Contains(secondOut, "pushed compacted main") {
		t.Fatalf("second compact missing pending-GC remote push explanation:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Count(log, "DOLT_GC") < 2 {
		t.Fatalf("expected initial full GC and pending-GC retry:\n%s", log)
	}
	if strings.Count(log, "DOLT_RESET") != 1 {
		t.Fatalf("pending-GC retry must not flatten again:\n%s", log)
	}
	if !strings.Contains(log, "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')") {
		t.Fatalf("pending-GC retry should push remote-backed compaction:\n%s", log)
	}
	if _, err := os.Stat(pendingGC); !os.IsNotExist(err) {
		t.Fatalf("successful pending-GC retry should clear marker, stat err=%v", err)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	if _, err := os.Stat(pendingPush); !os.IsNotExist(err) {
		t.Fatalf("successful pending-GC retry should not leave pending-push marker, stat err=%v", err)
	}
}

func TestCompactScriptKeepsPendingGCWhenPendingPushHandoffCannotBeWritten(t *testing.T) {
	fixture := newCompactScriptFixture(t)

	firstOut, err := fixture.run(t, "remote_gc_failure_once", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact should fail after writing pending-GC marker:\n%s", firstOut)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if _, err := os.Stat(pendingGC); err != nil {
		t.Fatalf("GC failure should write pending-GC marker: %v", err)
	}
	pendingPushDir := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push")
	if err := os.RemoveAll(pendingPushDir); err != nil {
		t.Fatalf("remove pending-push dir before blocker install: %v", err)
	}
	if err := os.WriteFile(pendingPushDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("write pending-push dir blocker: %v", err)
	}

	secondOut, err := fixture.run(t, "remote_ahead", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("pending-GC retry should fail when replacement pending-push marker cannot be written:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "unable to create marker directory") {
		t.Fatalf("retry missing pending-push marker write failure:\n%s", secondOut)
	}
	if _, err := os.Stat(pendingGC); err != nil {
		t.Fatalf("failed pending-push handoff should keep pending-GC marker: %v\n%s", err, secondOut)
	}
}

func TestCompactScriptSkipsHealthyBelowThresholdOldgenWithoutPendingMarker(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	oldgen := filepath.Join(fixture.dataDir, "beads", ".dolt", "noms", "oldgen")
	if err := os.MkdirAll(oldgen, 0o755); err != nil {
		t.Fatalf("mkdir oldgen: %v", err)
	}
	if err := os.WriteFile(filepath.Join(oldgen, "archive"), []byte("healthy"), 0o644); err != nil {
		t.Fatalf("write oldgen archive marker: %v", err)
	}

	out, err := fixture.run(t, "below_threshold")
	if err != nil {
		t.Fatalf("healthy below-threshold oldgen should skip:\n%s", out)
	}
	if !strings.Contains(out, "oldgen_archives=present pending_gc=absent") {
		t.Fatalf("output missing healthy oldgen skip explanation:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("healthy below-threshold oldgen must not run full GC:\n%s", logData)
	}
}

func TestCompactScriptQuarantineBlocksSecondCycleAfterRowCountDecrease(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact succeeded despite row-count decrease:\n%s", firstOut)
	}
	secondOut, err := fixture.run(t, "below_threshold")
	if err == nil {
		t.Fatalf("second compact succeeded despite quarantine:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "integrity quarantine marker exists") {
		t.Fatalf("second compact missing quarantine explanation:\n%s", secondOut)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if !strings.Contains(secondOut, quarantine) ||
		!strings.Contains(secondOut, "reason=post-flatten row count decreased") {
		t.Fatalf("second compact missing quarantine marker details:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "quarantine recovery: keep marker unless git status is clean") ||
		!strings.Contains(secondOut, "gc dolt compact --gc-only --only-db beads") {
		t.Fatalf("second compact missing safe recovery guidance:\n%s", secondOut)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("quarantined database must not run full GC:\n%s", logData)
	}
}

func TestCompactScriptQuarantineAlertSuccessConfirmationIsVisible(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact succeeded despite row-count decrease:\n%s", firstOut)
	}

	// A successful quarantine alert send still has a live stdout stream;
	// capturing stderr for the failure path must not discard it.
	if !strings.Contains(firstOut, "gc mail send: message sent") {
		t.Fatalf("a successful quarantine alert send must surface its own confirmation, not swallow it:\n%s", firstOut)
	}
}

func TestCompactScriptExistingQuarantineMarkerAlertsOnceAcrossRepeatedCycles(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact succeeded despite row-count decrease:\n%s", firstOut)
	}
	secondOut, err := fixture.run(t, "below_threshold")
	if err == nil {
		t.Fatalf("second compact succeeded despite quarantine:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "integrity quarantine marker exists") {
		t.Fatalf("second compact missing quarantine explanation:\n%s", secondOut)
	}
	thirdOut, err := fixture.run(t, "below_threshold")
	if err == nil {
		t.Fatalf("third compact succeeded despite quarantine:\n%s", thirdOut)
	}

	// Two consecutive compact runs over an unchanged quarantine condition
	// must send exactly one operator mail — a stable, correct quarantine
	// should not page forever. The event stays unconditional (one per
	// cycle) so downstream automation can still observe every check.
	log := readCompactGCLog(t, fixture)
	mailLines := compactGCLogLinesWithPrefix(log, "gc mail send ")
	if len(mailLines) != 1 {
		t.Fatalf("three compact runs over an unchanged quarantine condition should send exactly one operator mail, got %d\nlog:\n%s", len(mailLines), log)
	}
	eventLines := compactGCLogLinesWithPrefix(log, "gc event emit dolt.compact.quarantine")
	if len(eventLines) != 3 {
		t.Fatalf("each compact cycle should still emit a dolt.compact.quarantine event even when the mail is suppressed, got %d\nlog:\n%s", len(eventLines), log)
	}
}

// TestCompactScriptAutoClearsRaceClassQuarantineWhenDriftConfinedToKnownTables
// covers all four known-false-positive race-class reasons (table/database x
// gain/no-gain). Cycle 1 runs a genuine fake-dolt scenario that reaches
// verify_counts and writes a real quarantine marker with authentic
// flatten_preflight_head/flatten_head fields. Cycle 2 drives the auto-clear
// gate's DOLT_DIFF_STAT proof to a confined, known-table result: the drift
// is proven to touch only tables verify_counts already checked, so the
// marker must be auto-cleared and the same cycle must proceed through a
// full flatten+GC.
func TestCompactScriptAutoClearsRaceClassQuarantineWhenDriftConfinedToKnownTables(t *testing.T) {
	cases := []struct {
		name       string
		createMode string
	}{
		{"database_no_gain", "same_count_db_hash_drift"},
		{"database_gain", "row_count_gain_with_db_hash_drift"},
		{"table_gain", "same_table_replacement_with_row_gain"},
		{"table_no_gain", "same_count_hash_drift_then_probe_failure"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			firstOut, err := fixture.run(t, tc.createMode, "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err == nil {
				t.Fatalf("cycle 1 (%s) should have quarantined, but compact succeeded:\n%s", tc.createMode, firstOut)
			}
			marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
			if _, statErr := os.Stat(marker); statErr != nil {
				t.Fatalf("cycle 1 should have written quarantine marker: %v", statErr)
			}
			reasonBefore := compactMarkerValue(t, marker, "reason")

			secondOut, err := fixture.run(t, "quarantine_autoclear_confined", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err != nil {
				t.Fatalf("cycle 2 should auto-clear a quarantine proven confined to known tables (reason=%q): %v\n%s", reasonBefore, err, secondOut)
			}
			if !strings.Contains(secondOut, "quarantine marker auto-cleared") {
				t.Fatalf("output missing auto-clear notice:\n%s", secondOut)
			}
			if strings.Contains(secondOut, "integrity quarantine marker exists") {
				t.Fatalf("auto-clear success must not also print the hard-block existing-quarantine notice:\n%s", secondOut)
			}
			if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
				t.Fatalf("auto-clear should remove the quarantine marker; stat err=%v", statErr)
			}
			doltLogData, err := os.ReadFile(fixture.doltLog)
			if err != nil {
				t.Fatalf("read dolt log: %v", err)
			}
			if !strings.Contains(string(doltLogData), "DOLT_GC") {
				t.Fatalf("auto-cleared quarantine should let flatten+GC proceed in the same cycle:\n%s", doltLogData)
			}

			// Creation (cycle 1) and auto-clear (cycle 2) each send exactly
			// one alert: neither is deduped against the other because the
			// marker's dedup state is fresh at creation and the marker is
			// deleted (not re-checked) on auto-clear.
			gcLog := readCompactGCLog(t, fixture)
			mailLines := compactGCLogLinesWithPrefix(gcLog, "gc mail send ")
			if len(mailLines) != 2 {
				t.Fatalf("expected 2 cumulative quarantine mail alerts (create + auto-clear), got %d\nlog:\n%s", len(mailLines), gcLog)
			}
			eventLines := compactGCLogLinesWithPrefix(gcLog, "gc event emit dolt.compact.quarantine")
			if len(eventLines) != 2 {
				t.Fatalf("expected 2 cumulative quarantine events (create + auto-clear), got %d\nlog:\n%s", len(eventLines), gcLog)
			}
		})
	}
}

// ga-daywc4 (#6245): auto-clear proves the recorded flatten window
// DOLT_DIFF_STAT(P, flatten_head), not P..current HEAD. A writer UPDATE
// committed after the quarantined flatten modifies rows between flatten_head
// and the current HEAD; that later traffic must not wedge the marker once
// flatten_head is proven an ancestor of the current HEAD.
func TestCompactScriptAutoClearsQuarantineDespiteLaterWriterUpdates(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("cycle 1 should have quarantined, but compact succeeded:\n%s", firstOut)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if got := compactMarkerValue(t, marker, "flatten_head"); got != "compactcommit" {
		t.Fatalf("cycle 1 marker flatten_head=%q, want compactcommit", got)
	}
	cycle1Log, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}

	secondOut, err := fixture.run(t, "quarantine_autoclear_after_writer_update", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("cycle 2 should auto-clear a quarantine whose flatten window is preserved despite later writer updates: %v\n%s", err, secondOut)
	}
	if !strings.Contains(secondOut, "integrity quarantine marker auto-cleared") {
		t.Fatalf("output missing auto-clear notice:\n%s", secondOut)
	}
	wantWindow := "DOLT_DIFF_STAT(" + compactPreflightEvidenceRefBeads + "..compactcommit)"
	if !strings.Contains(secondOut, wantWindow) {
		t.Fatalf("auto-clear notice must name the flatten window %s:\n%s", wantWindow, secondOut)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("auto-clear should remove the quarantine marker; stat err=%v", statErr)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	cycle2Log := strings.TrimPrefix(string(logData), string(cycle1Log))
	if !strings.Contains(cycle2Log, "DOLT_LOG('writercommit..compactcommit')") {
		t.Fatalf("auto-clear must prove flatten_head is an ancestor of the current HEAD:\n%s", cycle2Log)
	}
	if strings.Contains(cycle2Log, "DOLT_DIFF_STAT") && strings.Contains(cycle2Log, "'writercommit')") {
		t.Fatalf("auto-clear must not diff to the current HEAD past flatten_head:\n%s", cycle2Log)
	}
	if !strings.Contains(cycle2Log, "DOLT_GC") {
		t.Fatalf("auto-cleared quarantine should let flatten+GC proceed in the same cycle:\n%s", cycle2Log)
	}
	gcLog := readCompactGCLog(t, fixture)
	if mailLines := compactGCLogLinesWithPrefix(gcLog, "gc mail send "); len(mailLines) != 2 {
		t.Fatalf("expected 2 cumulative quarantine mail alerts (create + auto-clear), got %d\nlog:\n%s", len(mailLines), gcLog)
	}
	if eventLines := compactGCLogLinesWithPrefix(gcLog, "gc event emit dolt.compact.quarantine"); len(eventLines) != 2 {
		t.Fatalf("expected 2 cumulative quarantine events (create + auto-clear), got %d\nlog:\n%s", len(eventLines), gcLog)
	}
}

// ga-daywc4 (#6245): a quarantine written after a writer moved HEAD before
// the reset records the pre-reset branch compact pinned, and the next run's
// auto-clear proves the flatten window from that branch: the pre-reset HEAD
// descends from the snapshot (checked on the raw hashes, which resolve while
// pinned), and the window's DOLT_DIFF_STAT and DOLT_SCHEMA_DIFF run from the
// branch, never from the snapshot. As in the live proof, the writer's tables
// are listed from the snapshot to the branch, and the flatten must keep the
// rows the writer deleted. The clear drops both evidence branches before full
// GC. A marker naming any other branch is not trusted: the proof falls back
// to the recorded pre-reset hash.
func TestCompactScriptAutoClearsPreResetRaceQuarantineFromPinnedRef(t *testing.T) {
	for _, tc := range []struct {
		name         string
		markerRef    string
		wantDiffFrom string
	}{
		{"pinned_ref", "", compactPreResetEvidenceRefBeads},
		{"foreign_ref_falls_back_to_hash", "__gc_compact_prereset_other", "writercommit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			firstOut, err := fixture.run(t, "writer_race_before_flatten_same_count_update_flatten_modified", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err == nil {
				t.Fatalf("cycle 1 should have quarantined, but compact succeeded:\n%s", firstOut)
			}
			marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
			assertCompactMarkerHasEvidence(t, marker,
				"reason=post-flatten table value hash changed without row-count increase",
				"flatten_preflight_head=headcommit",
				"flatten_pre_reset_head=writercommit",
				"flatten_pre_reset_ref="+compactPreResetEvidenceRefBeads,
				"flatten_head=compactcommit",
			)
			if tc.markerRef != "" {
				replaceCompactMarkerField(t, marker, "flatten_pre_reset_ref", tc.markerRef)
			}
			cycle1Log, err := os.ReadFile(fixture.doltLog)
			if err != nil {
				t.Fatalf("read dolt log: %v", err)
			}

			secondOut, err := fixture.run(t, "quarantine_autoclear_confined", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err != nil {
				t.Fatalf("cycle 2 should auto-clear a pre-reset race quarantine whose flatten window is preserved: %v\n%s", err, secondOut)
			}
			wantWindow := "DOLT_DIFF_STAT(" + tc.wantDiffFrom + "..compactcommit)"
			if !strings.Contains(secondOut, "integrity quarantine marker auto-cleared") || !strings.Contains(secondOut, wantWindow) {
				t.Fatalf("auto-clear notice must name the flatten window %s:\n%s", wantWindow, secondOut)
			}
			if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
				t.Fatalf("auto-clear should remove the quarantine marker; stat err=%v", statErr)
			}
			logData, err := os.ReadFile(fixture.doltLog)
			if err != nil {
				t.Fatalf("read dolt log: %v", err)
			}
			cycle2Log := strings.TrimPrefix(string(logData), string(cycle1Log))
			// The writer's tables are listed, and its deleted rows counted,
			// from the snapshot to P; the window itself is proven from P.
			wantWriterTables, wantWriterDropped := compactWriterTablesQueries(tc.wantDiffFrom)
			for _, want := range []string{
				"DOLT_LOG('writercommit..headcommit')",
				"DOLT_DIFF_STAT('" + tc.wantDiffFrom + "', 'compactcommit')",
				"DOLT_SCHEMA_DIFF('" + tc.wantDiffFrom + "', 'compactcommit')",
				wantWriterTables,
				wantWriterDropped,
				compactDeletedRowsQuery("compactcommit", "beads"),
				compactDeletedRowsQuery(tc.wantDiffFrom, "beads"),
			} {
				if !strings.Contains(cycle2Log, want) {
					t.Fatalf("auto-clear proof missing %s:\n%s", want, cycle2Log)
				}
			}
			for _, snapshotWindow := range []string{
				"DOLT_DIFF_STAT('" + compactPreflightEvidenceRefBeads + "', 'compactcommit')",
				"SELECT rows_deleted FROM DOLT_DIFF_STAT('" + compactPreflightEvidenceRefBeads + "'",
				"SELECT rows_modified FROM DOLT_DIFF_STAT('" + compactPreflightEvidenceRefBeads + "'",
				"DOLT_SCHEMA_DIFF('" + compactPreflightEvidenceRefBeads + "'",
			} {
				if strings.Contains(cycle2Log, snapshotWindow) {
					t.Fatalf("a pre-reset race marker's window must not be proven from the snapshot (%s):\n%s", snapshotWindow, cycle2Log)
				}
			}
			if want := "no row or table the pre-reset writer deleted is back in table(s) [beads]"; !strings.Contains(secondOut, want) {
				t.Fatalf("auto-clear notice must report the writer-change proof (%q):\n%s", want, secondOut)
			}
			wantPreResetDelete := "CALL DOLT_BRANCH('-D', '" + compactPreResetEvidenceRefBeads + "')"
			wantPreflightDelete := "CALL DOLT_BRANCH('-D', '" + compactPreflightEvidenceRefBeads + "')"
			assertCompactQueryBefore(t, cycle2Log, "DOLT_DIFF_STAT('"+tc.wantDiffFrom+"', ", wantPreResetDelete)
			assertCompactQueryBefore(t, cycle2Log, wantPreflightDelete, "DOLT_GC")
			assertCompactQueryBefore(t, cycle2Log, wantPreResetDelete, "DOLT_GC")
		})
	}
}

// ga-daywc4 (#6245): a flatten window that changed no row has an empty
// DOLT_DIFF_STAT, the shape of a quarantine whose drift came from a writer
// outside the window. It clears only once DOLT_SCHEMA_DIFF also shows no
// table that existed at the window start dropped, renamed or altered: row
// diffs cannot see a dropped index or constraint.
func TestCompactScriptAutoClearsEmptyFlattenWindowOnlyAfterSchemaProof(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("cycle 1 should have quarantined, but compact succeeded:\n%s", firstOut)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	cycle1Log, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}

	secondOut, err := fixture.run(t, "quarantine_autoclear_empty_window", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("cycle 2 should auto-clear an empty flatten window with no schema change: %v\n%s", err, secondOut)
	}
	want := "flatten window DOLT_DIFF_STAT(" + compactPreflightEvidenceRefBeads + "..compactcommit) has no deleted or modified rows in table(s) [], DOLT_SCHEMA_DIFF shows no table dropped, renamed or altered"
	if !strings.Contains(secondOut, want) {
		t.Fatalf("auto-clear notice must name both window proofs (%q):\n%s", want, secondOut)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("auto-clear should remove the quarantine marker; stat err=%v", statErr)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	cycle2Log := strings.TrimPrefix(string(logData), string(cycle1Log))
	wantSchema := "DOLT_SCHEMA_DIFF('" + compactPreflightEvidenceRefBeads + "', 'compactcommit') WHERE from_table_name <> ''"
	assertCompactQueryBefore(t, cycle2Log, wantSchema, "CALL DOLT_BRANCH('-D', '"+compactPreflightEvidenceRefBeads+"')")
	assertCompactQueryBefore(t, cycle2Log, wantSchema, "DOLT_GC")
}

// ga-daywc4 (#6245): valid_database_name allows '-', so the evidence refs of
// a database such as my-db are __gc_compact_preflight_my-db and
// __gc_compact_prereset_my-db. A marker resolves its proof base P to one of
// them, so both flatten-window proofs must accept it or the marker can never
// auto-clear. SQL metacharacters in a marker-supplied ref are still refused
// before any query runs. The schema proof fails closed on a schema change
// inside the window, whether it checks the whole window or a table list, and
// on a non-numeric count. diff_stat_tables, which lists the window's tables
// for the row proof, fails closed and prints nothing on a refused ref or a
// table name valid_table_name refuses, before any per-table probe runs.
func TestFlattenWindowProofsAcceptHyphenatedEvidenceRef(t *testing.T) {
	t.Parallel()
	proofLib := filepath.Join(repoRoot(t), "assets", "scripts", "compact-gain-drift-proof.sh")
	for _, tc := range []struct {
		name         string
		from         string
		listed       string
		schemaCount  string
		wantRC       string
		wantSchemaRC string
		wantQuery    bool
	}{
		{name: "hyphenated preflight ref", from: "__gc_compact_preflight_my-db", schemaCount: "0", wantRC: "0", wantSchemaRC: "0", wantQuery: true},
		{name: "hyphenated pre-reset ref", from: "__gc_compact_prereset_my-db", schemaCount: "0", wantRC: "0", wantSchemaRC: "0", wantQuery: true},
		{name: "schema change in window", from: "__gc_compact_preflight_my-db", schemaCount: "1", wantRC: "0", wantSchemaRC: "1", wantQuery: true},
		{name: "non-numeric schema count", from: "__gc_compact_preflight_my-db", schemaCount: "not-a-count", wantRC: "0", wantSchemaRC: "1", wantQuery: true},
		{name: "quote in ref", from: "__gc_compact_preflight_my'db", schemaCount: "0", wantRC: "1", wantSchemaRC: "1", wantQuery: false},
		{name: "empty ref", from: "", schemaCount: "0", wantRC: "1", wantSchemaRC: "1", wantQuery: false},
		{name: "refused table name in window", from: "__gc_compact_prereset_my-db", listed: "bad'name", schemaCount: "0", wantRC: "1", wantSchemaRC: "0", wantQuery: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			listed := tc.listed
			if listed == "" {
				listed = "beads"
			}
			queryLog := filepath.Join(t.TempDir(), "queries")
			driver := fmt.Sprintf(`
dolt_query() {
  printf '%%s\n' "$2" >> "$QUERY_LOG"
  printf '+------------+\n| table_name |\n+------------+\n| %%s |\n+------------+\n' "$LISTED_TABLE"
}
query_single_cell() {
  printf '%%s\n' "$3" >> "$QUERY_LOG"
  case "$3" in
    *DOLT_SCHEMA_DIFF*) printf '%%s' "$SCHEMA_COUNT" ;;
    *) printf '0' ;;
  esac
}
valid_table_name() { [ "$1" = "beads" ]; }
. %s
list_status=0
list=$(diff_stat_tables my-db "$FROM_REF" compactcommit) || list_status=$?
rc=0
flatten_window_preserved my-db "$FROM_REF" compactcommit || rc=$?
window_rc=0
flatten_window_schema_preserved my-db "$FROM_REF" compactcommit || window_rc=$?
window_failed="$flatten_window_schema_failed_table"
table_rc=0
flatten_window_schema_preserved my-db "$FROM_REF" compactcommit beads || table_rc=$?
printf 'list_status=%%s list=[%%s] rc=%%s tables=%%s window_rc=%%s window_failed=%%s table_rc=%%s table_failed=%%s\n' \
  "$list_status" "$list" "$rc" "$flatten_window_tables" "$window_rc" "$window_failed" "$table_rc" "$flatten_window_schema_failed_table"
`, shellQuote(proofLib))
			out := runCompactProofDriver(t, driver,
				"QUERY_LOG="+queryLog, "FROM_REF="+tc.from, "SCHEMA_COUNT="+tc.schemaCount, "LISTED_TABLE="+listed)
			// The listing succeeds exactly when the row proof can: every
			// per-table probe of the mock passes.
			wantList, wantTables := "[beads]", "beads"
			if tc.wantRC != "0" {
				wantList, wantTables = "[]", ""
			}
			for _, want := range []string{
				"list_status=" + tc.wantRC + " list=" + wantList + " ",
				" rc=" + tc.wantRC + " tables=" + wantTables + " ",
				"window_rc=" + tc.wantSchemaRC + " ",
				"table_rc=" + tc.wantSchemaRC + " ",
			} {
				if !strings.Contains(string(out), want) {
					t.Fatalf("flatten-window proofs from %q: output %q, want %s", tc.from, out, want)
				}
			}
			if tc.wantQuery && tc.wantSchemaRC != "0" {
				if !strings.Contains(string(out), "window_failed=<window> ") || !strings.HasSuffix(strings.TrimSpace(string(out)), "table_failed=beads") {
					t.Fatalf("a failed schema proof must name what it failed on; output %q", out)
				}
			}
			queries, readErr := os.ReadFile(queryLog)
			if readErr != nil && !os.IsNotExist(readErr) {
				t.Fatalf("read query log: %v", readErr)
			}
			if !tc.wantQuery {
				if len(queries) != 0 {
					t.Fatalf("an invalid ref must be refused before any query; got:\n%s", queries)
				}
				return
			}
			for _, want := range []string{
				"DOLT_DIFF_STAT('" + tc.from + "', 'compactcommit')",
				"DOLT_SCHEMA_DIFF('" + tc.from + "', 'compactcommit') WHERE from_table_name <> ''",
				"DOLT_SCHEMA_DIFF('" + tc.from + "', 'compactcommit', 'beads') WHERE from_table_name <> ''",
			} {
				if !strings.Contains(string(queries), want) {
					t.Fatalf("flatten-window proofs must query %s from the hyphenated ref; got:\n%s", want, queries)
				}
			}
			perTable := "DOLT_DIFF_STAT('" + tc.from + "', 'compactcommit', '"
			if got := strings.Contains(string(queries), perTable); got != (tc.wantRC == "0") {
				t.Fatalf("per-table row probes ran = %v, want %v (a refused table name must stop the proof first); got:\n%s", got, tc.wantRC == "0", queries)
			}
		})
	}
}

// runCompactProofDriver runs driver, a POSIX sh script that sources the
// compact proof library over mocked Dolt probes, with vars (KEY=value) added
// to a scrubbed environment, and returns its combined output.
func runCompactProofDriver(t *testing.T, driver string, vars ...string) []byte {
	t.Helper()
	keys := make([]string, 0, len(vars))
	for _, v := range vars {
		key, _, _ := strings.Cut(v, "=")
		keys = append(keys, key)
	}
	cmd := exec.Command("sh", "-c", driver)
	cmd.Env = append(filteredEnv(keys...), vars...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("driver failed: %v\n%s", err, out)
	}
	return out
}

// readCompactProofQueryLog returns the queries a proof driver logged, one per
// line; none when the driver never queried.
func readCompactProofQueryLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read query log: %v", err)
	}
	return string(data)
}

// ga-daywc4 (#6245): diff_summary_tables lists a pre-reset writer's tables
// from DOLT_DIFF_SUMMARY, which also names a table whose only change is its
// schema. present lists every changed table that exists at the window end,
// gone every table that existed at its start and no longer does. A refused
// ref or side fails before any query; a failed probe or a name
// valid_table_name refuses prints nothing, so no caller proves part of the
// list.
func TestDiffSummaryTablesListsWriterTablesBySide(t *testing.T) {
	t.Parallel()
	proofLib := filepath.Join(repoRoot(t), "assets", "scripts", "compact-gain-drift-proof.sh")
	const from = "__gc_compact_preflight_my-db"
	summary := "DOLT_DIFF_SUMMARY('" + from + "', '__gc_compact_prereset_my-db')"
	presentQuery := "SELECT DISTINCT to_table_name FROM " + summary + " WHERE to_table_name <> ''"
	goneQuery := "SELECT DISTINCT from_table_name FROM " + summary + " WHERE from_table_name <> '' AND from_table_name NOT IN (SELECT to_table_name FROM " + summary + " WHERE to_table_name <> '')"
	for _, tc := range []struct {
		name       string
		from       string
		side       string
		listed     string
		listFails  bool
		wantRC     string
		wantList   string
		wantQuery  string
		wantOutput string
	}{
		{name: "present", from: from, side: "present", listed: "beads notes", wantRC: "0", wantList: "beads notes", wantQuery: presentQuery},
		{name: "gone", from: from, side: "gone", listed: "labels", wantRC: "0", wantList: "labels", wantQuery: goneQuery},
		{name: "empty window", from: from, side: "present", wantRC: "0", wantQuery: presentQuery},
		{
			name: "probe fails", from: from, side: "present", listed: "beads", listFails: true, wantRC: "1", wantQuery: presentQuery,
			wantOutput: "db=my-db DOLT_DIFF_SUMMARY(" + from + "..__gc_compact_prereset_my-db) present table list probe failed",
		},
		{name: "refused table name", from: from, side: "gone", listed: "beads bad'name", wantRC: "1", wantQuery: goneQuery},
		{name: "refused side", from: from, side: "both", wantRC: "1"},
		{name: "refused ref", from: "__gc_compact_preflight_my'db", side: "present", wantRC: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			queryLog := filepath.Join(t.TempDir(), "queries")
			listFails := ""
			if tc.listFails {
				listFails = "1"
			}
			driver := fmt.Sprintf(`
dolt_query() {
  printf '%%s\n' "$2" >> "$QUERY_LOG"
  if [ "$LIST_FAILS" = "1" ]; then
    printf 'summary unavailable\n' >&2
    return 1
  fi
  [ -n "$LISTED" ] || return 0
  printf '+-------+\n| value |\n+-------+\n'
  for listed_table in $LISTED; do
    printf '| %%s |\n' "$listed_table"
  done
  printf '+-------+\n'
}
emit_error_file() { printf 'compact: db=%%s %%s\n' "$1" "$(cat "$2")" >&2; }
valid_table_name() { case "$1" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac; }
. %s
rc=0
list=$(diff_summary_tables my-db "$FROM_REF" __gc_compact_prereset_my-db "$SIDE") || rc=$?
printf 'rc=%%s list=[%%s]\n' "$rc" "$list"
`, shellQuote(proofLib))
			out := string(runCompactProofDriver(t, driver,
				"QUERY_LOG="+queryLog, "FROM_REF="+tc.from, "SIDE="+tc.side, "LISTED="+tc.listed, "LIST_FAILS="+listFails))
			if want := "rc=" + tc.wantRC + " list=[" + tc.wantList + "]"; !strings.Contains(out, want) {
				t.Fatalf("diff_summary_tables %s from %q: output %q, want %q", tc.side, tc.from, out, want)
			}
			if tc.wantOutput != "" && !strings.Contains(out, tc.wantOutput) {
				t.Fatalf("a failed listing must say which listing failed (%q); output %q", tc.wantOutput, out)
			}
			queries := readCompactProofQueryLog(t, queryLog)
			if tc.wantQuery == "" {
				if queries != "" {
					t.Fatalf("a refused ref or side must fail before any query; got:\n%s", queries)
				}
				return
			}
			if queries != tc.wantQuery+"\n" {
				t.Fatalf("diff_summary_tables %s queried:\n%s\nwant:\n%s", tc.side, queries, tc.wantQuery)
			}
		})
	}
}

// ga-daywc4 (#6245): flatten_kept_writer_changes proves what the row and
// schema proofs from P cannot see a flatten undo. For each table that exists
// at P, the snapshot-to-flatten window must count as many deleted rows as the
// snapshot-to-P window: a smaller count means the flatten put back a row the
// writer deleted, which reads as an added row from P. Each table the writer
// dropped must have no DOLT_SCHEMA_DIFF row from P to the flatten commit. A
// failed probe or a non-numeric count fails closed; a refused ref or table
// name fails before any query. The failure names the table and the check.
func TestFlattenKeptWriterChangesProvesDeletedRowsAndDroppedTables(t *testing.T) {
	t.Parallel()
	proofLib := filepath.Join(repoRoot(t), "assets", "scripts", "compact-gain-drift-proof.sh")
	const base = "__gc_compact_prereset_my-db"
	keptQuery := func(table string) string {
		return "SELECT COALESCE(SUM(rows_deleted), 0) FROM DOLT_DIFF_STAT('snap', 'flat', '" + table + "')"
	}
	deletedQuery := func(table string) string {
		return "SELECT COALESCE(SUM(rows_deleted), 0) FROM DOLT_DIFF_STAT('snap', '" + base + "', '" + table + "')"
	}
	backQuery := func(table string) string {
		return "SELECT COUNT(*) FROM DOLT_SCHEMA_DIFF('" + base + "', 'flat', '" + table + "')"
	}
	deletedRowBack := "table=notes: DOLT_DIFF_STAT(snap..flat) shows fewer deleted rows than DOLT_DIFF_STAT(snap.." + base + "), so the flatten put back a row the writer deleted, or the probe failed"
	droppedTableBack := "table=labels: the writer dropped or renamed the table away and DOLT_SCHEMA_DIFF(" + base + "..flat) shows it back, or the probe failed"
	for _, tc := range []struct {
		name        string
		snapshot    string
		present     string
		gone        string
		kept        string
		deleted     string
		back        string
		failOn      string
		wantRC      string
		wantFailure string
		wantQueries []string
	}{
		{
			name: "deleted rows and dropped table kept", snapshot: "snap", present: "beads notes", gone: "labels",
			kept: "2", deleted: "2", back: "0", wantRC: "0",
			wantQueries: []string{keptQuery("beads"), deletedQuery("beads"), keptQuery("notes"), deletedQuery("notes"), backQuery("labels")},
		},
		{
			name: "deleted row put back", snapshot: "snap", present: "notes", kept: "0", deleted: "1", back: "0",
			wantRC: "1", wantFailure: deletedRowBack, wantQueries: []string{keptQuery("notes"), deletedQuery("notes")},
		},
		{
			name: "non-numeric deleted-row count", snapshot: "snap", present: "notes", kept: "NULL", deleted: "NULL", back: "0",
			wantRC: "1", wantFailure: deletedRowBack, wantQueries: []string{keptQuery("notes"), deletedQuery("notes")},
		},
		{
			name: "deleted-row probe fails", snapshot: "snap", present: "notes", kept: "1", deleted: "1", back: "0", failOn: deletedQuery("notes"),
			wantRC: "1", wantFailure: deletedRowBack, wantQueries: []string{keptQuery("notes"), deletedQuery("notes")},
		},
		{
			name: "dropped table back", snapshot: "snap", gone: "labels", back: "1",
			wantRC: "1", wantFailure: droppedTableBack, wantQueries: []string{backQuery("labels")},
		},
		{
			name: "dropped-table probe fails", snapshot: "snap", gone: "labels", back: "0", failOn: backQuery("labels"),
			wantRC: "1", wantFailure: droppedTableBack, wantQueries: []string{backQuery("labels")},
		},
		{name: "no writer tables", snapshot: "snap", wantRC: "0"},
		{name: "refused table name", snapshot: "snap", present: "bad'name", wantRC: "1", wantFailure: "table=bad'name: "},
		{name: "refused ref", snapshot: "snap'x", present: "notes", wantRC: "1", wantFailure: "refused ref in window snap'x.." + base + "..flat"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			queryLog := filepath.Join(t.TempDir(), "queries")
			driver := fmt.Sprintf(`
query_single_cell() {
  printf '%%s\n' "$3" >> "$QUERY_LOG"
  if [ -n "$FAIL_ON" ] && [ "$3" = "$FAIL_ON" ]; then
    return 1
  fi
  case "$3" in
    *"DOLT_DIFF_STAT('snap', 'flat', "*) printf '%%s' "$KEPT" ;;
    *DOLT_DIFF_STAT*) printf '%%s' "$DELETED" ;;
    *DOLT_SCHEMA_DIFF*) printf '%%s' "$BACK" ;;
  esac
}
valid_table_name() { case "$1" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac; }
. %s
rc=0
flatten_kept_writer_changes my-db "$SNAPSHOT" __gc_compact_prereset_my-db flat "$PRESENT" "$GONE" || rc=$?
printf 'rc=%%s failure=[%%s]\n' "$rc" "$writer_changes_failure"
`, shellQuote(proofLib))
			out := string(runCompactProofDriver(t, driver,
				"QUERY_LOG="+queryLog, "SNAPSHOT="+tc.snapshot, "PRESENT="+tc.present, "GONE="+tc.gone,
				"KEPT="+tc.kept, "DELETED="+tc.deleted, "BACK="+tc.back, "FAIL_ON="+tc.failOn))
			if !strings.Contains(out, "rc="+tc.wantRC+" ") {
				t.Fatalf("flatten_kept_writer_changes: output %q, want rc=%s", out, tc.wantRC)
			}
			wantFailure := "failure=[]"
			if tc.wantFailure != "" {
				wantFailure = "failure=[" + tc.wantFailure
			}
			if !strings.Contains(out, wantFailure) {
				t.Fatalf("flatten_kept_writer_changes: output %q, want %q", out, wantFailure)
			}
			queries := readCompactProofQueryLog(t, queryLog)
			wantQueries := ""
			for _, q := range tc.wantQueries {
				wantQueries += q + "\n"
			}
			if queries != wantQueries {
				t.Fatalf("flatten_kept_writer_changes queried:\n%s\nwant:\n%s", queries, wantQueries)
			}
		})
	}
}

// ga-daywc4 (#6245): every way the flatten-window auto-clear proof can fail
// keeps the marker byte-for-byte, refuses with the existing hard-block report
// and no GC, and names the cause: the recorded window shows a deleted or
// modified row, a schema change with every row intact (DOLT_DIFF_STAT is
// empty), or a probe failure; flatten_head is not an ancestor of the current
// HEAD; or the recorded pre-reset HEAD does not descend from the recorded
// snapshot HEAD. An ancestry probe that fails, as it does on a pre-reset
// commit auto-GC collected, is reported apart from ancestry it disproved.
// With P the pre-reset HEAD, a flatten that put back a row or a table that
// writer deleted keeps the marker too, as does a failed listing of the
// writer's tables.
func TestCompactScriptKeepsQuarantineWhenFlattenWindowAutoClearProofFails(t *testing.T) {
	cases := []struct {
		name         string
		mode         string
		preResetHead string
		wantCause    []string
		forbidCause  string
		forbidInLog  string
	}{
		{
			name:      "window_has_modified_row",
			mode:      "quarantine_autoclear_content_not_preserved",
			wantCause: []string{"flatten window DOLT_DIFF_STAT(", "..compactcommit) shows a deleted or modified row or its probe failed"},
		},
		{
			name:      "window_probe_fails",
			mode:      "table_discovery_failure",
			wantCause: []string{"flatten window DOLT_DIFF_STAT(", "..compactcommit) shows a deleted or modified row or its probe failed"},
		},
		{
			name:      "window_schema_loss_with_every_row_intact",
			mode:      "quarantine_autoclear_empty_window_schema_altered",
			wantCause: []string{"flatten window DOLT_SCHEMA_DIFF(" + compactPreflightEvidenceRefBeads + "..compactcommit) shows a table that existed at its start dropped, renamed or altered, or its probe failed"},
		},
		{
			name:      "window_schema_probe_fails",
			mode:      "quarantine_autoclear_confined_schema_probe_failure",
			wantCause: []string{"flatten window DOLT_SCHEMA_DIFF(" + compactPreflightEvidenceRefBeads + "..compactcommit) shows a table that existed at its start dropped, renamed or altered, or its probe failed"},
		},
		{
			name:        "flatten_head_not_ancestor_of_current_head",
			mode:        "quarantine_autoclear_after_writer_update_not_descendant",
			wantCause:   []string{"flatten_HEAD=compactcommit is not an ancestor of current HEAD=writercommit"},
			forbidInLog: "DOLT_DIFF_STAT",
		},
		{
			name:        "flatten_head_ancestry_probe_fails",
			mode:        "quarantine_autoclear_after_writer_update_ancestry_probe_failure",
			wantCause:   []string{"cannot prove flatten_HEAD=compactcommit is an ancestor of current HEAD=writercommit: the ancestry probe failed"},
			forbidCause: "is not an ancestor",
			forbidInLog: "DOLT_DIFF_STAT",
		},
		{
			name:         "pre_reset_head_not_descendant_of_snapshot",
			mode:         "quarantine_autoclear_confined_ancestry_not_descendant",
			preResetHead: "writercommit",
			wantCause:    []string{"recorded pre-reset HEAD=writercommit does not descend from snapshot HEAD=headcommit"},
			forbidInLog:  "DOLT_DIFF_STAT",
		},
		{
			name:         "pre_reset_commit_collected_without_pin",
			mode:         "quarantine_autoclear_confined_pre_reset_collected",
			preResetHead: "writercommit",
			wantCause:    []string{"cannot prove recorded pre-reset HEAD=writercommit descends from snapshot HEAD=headcommit: the ancestry probe failed"},
			forbidCause:  "does not descend",
			forbidInLog:  "DOLT_DIFF_STAT",
		},
		{
			name:         "pre_reset_writer_deleted_row_back",
			mode:         "quarantine_autoclear_confined_resurrected_row",
			preResetHead: "writercommit",
			wantCause: []string{"flatten window does not keep the recorded pre-reset writer's changes: table=notes: DOLT_DIFF_STAT(" + compactPreflightEvidenceRefBeads +
				"..compactcommit) shows fewer deleted rows than DOLT_DIFF_STAT(" + compactPreflightEvidenceRefBeads + "..writercommit), so the flatten put back a row the writer deleted"},
		},
		{
			name:         "pre_reset_writer_dropped_table_back",
			mode:         "quarantine_autoclear_confined_resurrected_table",
			preResetHead: "writercommit",
			wantCause:    []string{"flatten window does not keep the recorded pre-reset writer's changes: table=notes: the writer dropped or renamed the table away and DOLT_SCHEMA_DIFF(writercommit..compactcommit) shows it back"},
		},
		{
			name:         "pre_reset_writer_table_listing_fails",
			mode:         "quarantine_autoclear_confined_writer_window_probe_failure",
			preResetHead: "writercommit",
			wantCause: []string{
				"cannot list the tables the recorded pre-reset writer changed via DOLT_DIFF_SUMMARY(" + compactPreflightEvidenceRefBeads + "..writercommit)",
				"writer window diff summary unavailable",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			firstOut, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err == nil {
				t.Fatalf("cycle 1 should have quarantined, but compact succeeded:\n%s", firstOut)
			}
			marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
			if tc.preResetHead != "" {
				replaceCompactMarkerField(t, marker, "flatten_pre_reset_head", tc.preResetHead)
			}
			markerBefore, err := os.ReadFile(marker)
			if err != nil {
				t.Fatalf("read cycle 1 marker: %v", err)
			}
			cycle1Log, err := os.ReadFile(fixture.doltLog)
			if err != nil {
				t.Fatalf("read dolt log: %v", err)
			}

			secondOut, err := fixture.run(t, tc.mode, "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
			if err == nil {
				t.Fatalf("cycle 2 must not auto-clear when the flatten-window proof fails:\n%s", secondOut)
			}
			for _, want := range append([]string{"cannot auto-clear integrity quarantine marker", "integrity quarantine marker exists"}, tc.wantCause...) {
				if !strings.Contains(secondOut, want) {
					t.Fatalf("cycle 2 output missing %q:\n%s", want, secondOut)
				}
			}
			if strings.Contains(secondOut, "quarantine marker auto-cleared") {
				t.Fatalf("a failed flatten-window proof must never print the auto-clear notice:\n%s", secondOut)
			}
			if tc.forbidCause != "" && strings.Contains(secondOut, tc.forbidCause) {
				t.Fatalf("a failed probe must not be reported as %q:\n%s", tc.forbidCause, secondOut)
			}
			markerAfter, err := os.ReadFile(marker)
			if err != nil {
				t.Fatalf("a failed flatten-window proof must keep the marker: %v", err)
			}
			if string(markerAfter) != string(markerBefore) {
				t.Fatalf("a failed flatten-window proof must leave the marker unchanged:\nbefore:\n%s\nafter:\n%s", markerBefore, markerAfter)
			}
			logData, err := os.ReadFile(fixture.doltLog)
			if err != nil {
				t.Fatalf("read dolt log: %v", err)
			}
			cycle2Log := strings.TrimPrefix(string(logData), string(cycle1Log))
			if strings.Contains(cycle2Log, "DOLT_GC") {
				t.Fatalf("a failed flatten-window proof must not run full GC:\n%s", cycle2Log)
			}
			if tc.forbidInLog != "" && strings.Contains(cycle2Log, tc.forbidInLog) {
				t.Fatalf("a proof that fails before the window diff must not run %s:\n%s", tc.forbidInLog, cycle2Log)
			}
		})
	}
}

// ga-daywc4 (#6245): a marker written before flatten_head was recorded keeps
// today's snapshot-to-current-HEAD proof unchanged: no ancestry probe runs,
// and a later writer UPDATE still blocks the clear.
func TestCompactScriptAutoClearKeepsLegacyProofForMarkerWithoutFlattenHead(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("cycle 1 should have quarantined, but compact succeeded:\n%s", firstOut)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	replaceCompactMarkerField(t, marker, "flatten_head", "")
	cycle1Log, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}

	secondOut, err := fixture.run(t, "quarantine_autoclear_after_writer_update", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("a legacy marker must keep the snapshot-to-current-HEAD proof, which a later UPDATE fails:\n%s", secondOut)
	}
	for _, want := range []string{
		"cannot auto-clear integrity quarantine marker — preservation proof did not confirm drift is confined to content-preserved, verified tables",
		"integrity quarantine marker exists",
	} {
		if !strings.Contains(secondOut, want) {
			t.Fatalf("cycle 2 output missing %q:\n%s", want, secondOut)
		}
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("legacy proof failure must keep the marker: %v", statErr)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	cycle2Log := strings.TrimPrefix(string(logData), string(cycle1Log))
	if strings.Contains(cycle2Log, "SELECT 1 FROM DOLT_LOG(") {
		t.Fatalf("a legacy marker must not take the flatten-window ancestry proof:\n%s", cycle2Log)
	}
	if !strings.Contains(cycle2Log, "'writercommit')") {
		t.Fatalf("a legacy marker must diff to the current HEAD:\n%s", cycle2Log)
	}
	if strings.Contains(cycle2Log, "DOLT_GC") {
		t.Fatalf("a legacy marker that fails its proof must not run full GC:\n%s", cycle2Log)
	}
}

// TestCompactScriptQuarantineProbeFailureHardBlocksAutoClear covers exit
// point 4 of the auto-clear contract: when the preservation probe itself
// cannot run (table discovery fails), the marker must NOT be cleared, the
// function must fail closed, and the existing-quarantine hard-block notice
// must still be reported.
func TestCompactScriptQuarantineProbeFailureHardBlocksAutoClear(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("cycle 1 should have quarantined, but compact succeeded:\n%s", firstOut)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("cycle 1 should have written quarantine marker: %v", statErr)
	}
	reasonBefore := compactMarkerValue(t, marker, "reason")

	secondOut, err := fixture.run(t, "table_discovery_failure", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("cycle 2 should not auto-clear when the preservation probe cannot run:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "cannot auto-clear") {
		t.Fatalf("output missing probe-failure explanation:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "integrity quarantine marker exists") {
		t.Fatalf("probe failure must still report the existing quarantine:\n%s", secondOut)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("probe failure must not remove the quarantine marker: %v", statErr)
	}
	if reasonAfter := compactMarkerValue(t, marker, "reason"); reasonAfter != reasonBefore {
		t.Fatalf("probe failure must not alter the quarantine reason: before=%q after=%q", reasonBefore, reasonAfter)
	}
	doltLogData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(doltLogData), "DOLT_GC") {
		t.Fatalf("a quarantine that failed its auto-clear probe must not run full GC:\n%s", doltLogData)
	}
}

// TestCompactScriptQuarantineDriftOutsideKnownTablesHardBlocksAutoClear
// covers the case where the preservation probe RUNS successfully for every
// drifted table but does not prove confinement for all of them: two tables
// drift between the pre-flight and current heads (beads, ghost_table);
// DOLT_DIFF_STAT proves beads' content preserved (rows_deleted=0,
// rows_modified=0) but proves ghost_table's was NOT (rows_deleted=1). The
// loop must not stop at the first, confirmed-preserved table — it must keep
// checking and hard-block on the second, unconfirmed one, exactly like a
// probe that fails to run.
func TestCompactScriptQuarantineDriftOutsideKnownTablesHardBlocksAutoClear(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("cycle 1 should have quarantined, but compact succeeded:\n%s", firstOut)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("cycle 1 should have written quarantine marker: %v", statErr)
	}

	secondOut, err := fixture.run(t, "quarantine_autoclear_outside_known_tables", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("cycle 2 should not auto-clear when drift is proven outside the known table set:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "cannot auto-clear") {
		t.Fatalf("output missing drift-outside-known-tables explanation:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "integrity quarantine marker exists") {
		t.Fatalf("drift outside known tables must still report the existing quarantine:\n%s", secondOut)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("drift outside known tables must not remove the quarantine marker: %v", statErr)
	}
	doltLogData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(doltLogData), "DOLT_GC") {
		t.Fatalf("a quarantine with drift outside the known tables must not run full GC:\n%s", doltLogData)
	}
}

// TestCompactScriptHardBlockQuarantineReasonsDoNotAutoClearAndAlert proves
// the round-1 regression this rework fixes (ga-4hwttw): a table can be
// present at current HEAD — satisfying the old, presence-only
// committed_tables() check — while its content was NOT preserved.
// DOLT_DIFF_STAT('from','to','beads') proves rows_modified=1: a genuine
// UPDATE, the same same-row-count/hash-drift signature as a real corruption,
// not an absorbed working-set add. A gate that proves content, not
// presence, must still hard-block this case even though the table name is
// confined to the known/verified set and would have auto-cleared under the
// old mechanism.
func TestCompactScriptHardBlockQuarantineReasonsDoNotAutoClearAndAlert(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("cycle 1 should have quarantined, but compact succeeded:\n%s", firstOut)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("cycle 1 should have written quarantine marker: %v", statErr)
	}
	reasonBefore := compactMarkerValue(t, marker, "reason")

	secondOut, err := fixture.run(t, "quarantine_autoclear_content_not_preserved", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("cycle 2 must not auto-clear when DOLT_DIFF_STAT proves the table's content was not preserved (table present but rows_modified>0):\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "cannot auto-clear") {
		t.Fatalf("output missing content-not-preserved explanation:\n%s", secondOut)
	}
	if strings.Contains(secondOut, "quarantine marker auto-cleared") {
		t.Fatalf("content-not-preserved drift must never print the auto-clear notice:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "integrity quarantine marker exists") {
		t.Fatalf("content-not-preserved drift must still report the existing quarantine:\n%s", secondOut)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("content-not-preserved drift must not remove the quarantine marker: %v", statErr)
	}
	if reasonAfter := compactMarkerValue(t, marker, "reason"); reasonAfter != reasonBefore {
		t.Fatalf("content-not-preserved drift must not alter the quarantine reason: before=%q after=%q", reasonBefore, reasonAfter)
	}
	doltLogData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(doltLogData), "DOLT_GC") {
		t.Fatalf("a quarantine whose content was not actually preserved must not run full GC:\n%s", doltLogData)
	}
}

// TestCompactScriptNonRaceClassQuarantineReasonsNeverAutoClear covers exit
// point 6 of the auto-clear contract: reasons outside the four known
// race-class strings must keep hard-blocking via the existing default case,
// even when the DOLT_DIFF_STAT proof would otherwise succeed. Cycle 2
// deliberately uses the mode that proves confinement (from the success
// test above) to demonstrate the reason-string gate, not the proof itself,
// is what keeps these quarantines blocked.
func TestCompactScriptNonRaceClassQuarantineReasonsNeverAutoClear(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("cycle 1 should have quarantined, but compact succeeded:\n%s", firstOut)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	reasonBefore := compactMarkerValue(t, marker, "reason")
	if reasonBefore != "post-flatten row count decreased" {
		t.Fatalf("expected a non-race-class reason, got %q", reasonBefore)
	}

	secondOut, err := fixture.run(t, "quarantine_autoclear_confined", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("non-race-class quarantine must never auto-clear, even when drift would prove confined:\n%s", secondOut)
	}
	if !strings.Contains(secondOut, "integrity quarantine marker exists") {
		t.Fatalf("non-race-class quarantine must report the existing quarantine hard-block:\n%s", secondOut)
	}
	if strings.Contains(secondOut, "quarantine marker auto-cleared") {
		t.Fatalf("non-race-class quarantine must never print the auto-clear notice:\n%s", secondOut)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("non-race-class quarantine must not remove the marker: %v", statErr)
	}
	if reasonAfter := compactMarkerValue(t, marker, "reason"); reasonAfter != reasonBefore {
		t.Fatalf("non-race-class quarantine reason must be unchanged: before=%q after=%q", reasonBefore, reasonAfter)
	}
	doltLogData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(doltLogData), "DOLT_GC") {
		t.Fatalf("a non-race-class quarantine must not run full GC:\n%s", doltLogData)
	}
}

func TestCompactScriptExistingQuarantineNotificationDoesNotMutateEvidenceMarker(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatalf("mkdir quarantine dir: %v", err)
	}
	markerData := []byte("db=beads\nreason=manual repair pending\ncreated_at=2026-05-01T00:00:00Z\n")
	if err := os.WriteFile(marker, markerData, 0o600); err != nil {
		t.Fatalf("write quarantine marker: %v", err)
	}

	for run := 1; run <= 2; run++ {
		out, err := fixture.run(t, "below_threshold")
		if err == nil {
			t.Fatalf("compact run %d succeeded despite quarantine:\n%s", run, out)
		}
	}

	gotMarkerData, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("read quarantine marker: %v", err)
	}
	if string(gotMarkerData) != string(markerData) {
		t.Fatalf("notification bookkeeping mutated the evidence marker\nwant:\n%s\ngot:\n%s", markerData, gotMarkerData)
	}

	notifyState := compactBeadsQuarantineNotifyStatePath(fixture.cityPath)
	if got := compactMarkerValue(t, notifyState, "seen_count"); got != "2" {
		t.Fatalf("two quarantine checks should be recorded in the notify sidecar, got seen_count=%q", got)
	}
	if got := compactMarkerValue(t, notifyState, "notify_count"); got != "1" {
		t.Fatalf("unchanged quarantine should notify once, got notify_count=%q", got)
	}
}

func TestCompactScriptMigratesLegacyMarkerNotifyStateWithoutMutationOrRemail(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatalf("mkdir quarantine dir: %v", err)
	}

	const (
		reason    = "post-flatten table value hash changed without row-count increase"
		createdAt = "2026-08-29T07:11:12Z"
	)
	lastNotifiedAt := time.Now().UTC().Format(time.RFC3339)
	markerData := []byte(fmt.Sprintf(
		"db=beads\nreason=%s\ncreated_at=%s\nseen_count=1\nnotify_count=1\nlast_notified_ts=%s\nlast_notified_reason=%s\nlast_notify_error=\n",
		reason, createdAt, lastNotifiedAt, reason,
	))
	if err := os.WriteFile(marker, markerData, 0o600); err != nil {
		t.Fatalf("write legacy quarantine marker: %v", err)
	}

	out, err := fixture.run(t, "below_threshold")
	if err == nil {
		t.Fatalf("compact succeeded despite legacy quarantine marker:\n%s", out)
	}
	if !strings.Contains(out, "integrity quarantine marker exists") {
		t.Fatalf("compact missing quarantine refusal:\n%s", out)
	}

	gotMarkerData, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("read legacy quarantine marker: %v", err)
	}
	if string(gotMarkerData) != string(markerData) {
		t.Fatalf("legacy notify-state migration mutated the evidence marker\nwant:\n%s\ngot:\n%s", markerData, gotMarkerData)
	}

	log := readCompactGCLog(t, fixture)
	if mailLines := compactGCLogLinesWithPrefix(log, "gc mail send "); len(mailLines) != 0 {
		t.Fatalf("recent legacy notification state should migrate without re-mailing, got %d mail attempt(s)\nlog:\n%s", len(mailLines), log)
	}

	notifyState := compactBeadsQuarantineNotifyStatePath(fixture.cityPath)
	for key, want := range map[string]string{
		"seen_count":               "2",
		"notify_count":             "1",
		"last_notified_ts":         lastNotifiedAt,
		"last_notified_reason":     reason,
		"last_notified_created_at": createdAt,
		"last_notify_error":        "",
	} {
		if got := compactMarkerValue(t, notifyState, key); got != want {
			t.Fatalf("migrated notify sidecar %s=%q, want %q", key, got, want)
		}
	}
}

func TestCompactScriptQuarantineMailFailureIsRetriedNextCycle(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	if err := os.WriteFile(fixture.mailFailFile, nil, 0o644); err != nil {
		t.Fatalf("arm mail-failure sentinel: %v", err)
	}

	firstOut, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact succeeded despite row-count decrease:\n%s", firstOut)
	}

	// The mail that would have paged the operator failed to send. Dedup
	// bookkeeping must not record it as delivered, or the quarantine goes
	// unreported forever.
	if err := os.Remove(fixture.mailFailFile); err != nil {
		t.Fatalf("disarm mail-failure sentinel: %v", err)
	}
	secondOut, err := fixture.run(t, "below_threshold")
	if err == nil {
		t.Fatalf("second compact succeeded despite quarantine:\n%s", secondOut)
	}
	log := readCompactGCLog(t, fixture)
	if mailLines := compactGCLogLinesWithPrefix(log, "gc mail send "); len(mailLines) != 2 {
		t.Fatalf("a failed quarantine mail must be retried on the next cycle, want 2 attempts, got %d\nlog:\n%s", len(mailLines), log)
	}

	// Once a send finally succeeds, dedup takes over again.
	thirdOut, err := fixture.run(t, "below_threshold")
	if err == nil {
		t.Fatalf("third compact succeeded despite quarantine:\n%s", thirdOut)
	}
	log = readCompactGCLog(t, fixture)
	if mailLines := compactGCLogLinesWithPrefix(log, "gc mail send "); len(mailLines) != 2 {
		t.Fatalf("a successful retry should re-establish dedup, want 2 attempts, got %d\nlog:\n%s", len(mailLines), log)
	}
}

func TestCompactScriptUndeliverableQuarantineAlertRecordsWhyInNotifyState(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	if err := os.WriteFile(fixture.mailFailFile, nil, 0o644); err != nil {
		t.Fatalf("arm mail-failure sentinel: %v", err)
	}

	firstOut, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500", "GC_DOLT_COMPACT_ALERT_TO=nobody")
	if err == nil {
		t.Fatalf("first compact succeeded despite row-count decrease:\n%s", firstOut)
	}

	// An alert that never lands is how five cities stayed fail-closed for a
	// month: notify_count=0, and nothing anywhere saying why.
	notifyState := compactBeadsQuarantineNotifyStatePath(fixture.cityPath)
	if got := compactMarkerValue(t, notifyState, "last_notify_error"); !strings.Contains(got, "mail send failed") {
		t.Fatalf("notify sidecar must record why the alert did not land, got %q", got)
	}
	if !strings.Contains(firstOut, "quarantine alert did not reach recipient") || !strings.Contains(firstOut, "nobody") {
		t.Fatalf("compact must name the unreachable recipient:\n%s", firstOut)
	}

	// The field describes the CURRENT alerting state, so a delivered alert
	// has to clear it rather than leave a stale cause behind.
	if err := os.Remove(fixture.mailFailFile); err != nil {
		t.Fatalf("disarm mail-failure sentinel: %v", err)
	}
	secondOut, err := fixture.run(t, "below_threshold", "GC_DOLT_COMPACT_ALERT_TO=nobody")
	if err == nil {
		t.Fatalf("second compact succeeded despite quarantine:\n%s", secondOut)
	}
	if got := compactMarkerValue(t, notifyState, "last_notify_error"); got != "" {
		t.Fatalf("a delivered alert must clear last_notify_error, got %q", got)
	}
	if got := compactMarkerValue(t, notifyState, "notify_count"); got != "1" {
		t.Fatalf("delivered alert should count once, got %q", got)
	}
}

func TestCompactScriptQuarantineReasonChangeReMails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact succeeded despite row-count decrease:\n%s", firstOut)
	}
	secondOut, err := fixture.run(t, "below_threshold")
	if err == nil {
		t.Fatalf("second compact succeeded despite quarantine:\n%s", secondOut)
	}
	log := readCompactGCLog(t, fixture)
	if mailLines := compactGCLogLinesWithPrefix(log, "gc mail send "); len(mailLines) != 1 {
		t.Fatalf("dedup should be established after two cycles, want 1 mail, got %d\nlog:\n%s", len(mailLines), log)
	}

	// Dedup is keyed on the quarantine reason, not on the marker's mere
	// existence: a quarantine that changes cause is a new operator-visible
	// state and must page again.
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	const newReason = "manual repair pending"
	replaceCompactMarkerField(t, marker, "reason", newReason)

	thirdOut, err := fixture.run(t, "below_threshold")
	if err == nil {
		t.Fatalf("third compact succeeded despite quarantine:\n%s", thirdOut)
	}
	log = readCompactGCLog(t, fixture)
	mailLines := compactGCLogLinesWithPrefix(log, "gc mail send ")
	if len(mailLines) != 2 {
		t.Fatalf("a changed quarantine reason must send a fresh mail, want 2, got %d\nlog:\n%s", len(mailLines), log)
	}
	if !strings.Contains(mailLines[1], "reason="+newReason) {
		t.Fatalf("re-sent mail should carry the new reason\nline:\n%s\nlog:\n%s", mailLines[1], log)
	}
}

func TestCompactScriptReplacementMarkerWithSameReasonReMails(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact succeeded despite row-count decrease:\n%s", firstOut)
	}

	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	replaceCompactMarkerCreatedAt(t, marker, "2026-09-02T00:00:00Z")

	secondOut, err := fixture.run(t, "below_threshold")
	if err == nil {
		t.Fatalf("second compact succeeded despite replacement quarantine marker:\n%s", secondOut)
	}
	log := readCompactGCLog(t, fixture)
	mailLines := compactGCLogLinesWithPrefix(log, "gc mail send ")
	if len(mailLines) != 2 {
		t.Fatalf("a replacement marker with the same reason must send a fresh mail, want 2, got %d\nlog:\n%s", len(mailLines), log)
	}
}

func TestCompactScriptUnreadableQuarantineMarkerIsNotClobbered(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file mode")
	}
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact succeeded despite row-count decrease:\n%s", firstOut)
	}

	// The marker is the operator's only record of why the database was
	// quarantined. Notify bookkeeping must not rewrite a marker it cannot
	// read — doing so would erase exactly the evidence the recovery
	// instructions tell the operator to preserve.
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if err := os.Chmod(marker, 0o000); err != nil {
		t.Fatalf("chmod quarantine marker unreadable: %v", err)
	}
	secondOut, err := fixture.run(t, "below_threshold")
	if err == nil {
		t.Fatalf("second compact succeeded despite quarantine:\n%s", secondOut)
	}
	if err := os.Chmod(marker, 0o600); err != nil {
		t.Fatalf("restore quarantine marker mode: %v", err)
	}

	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten row count decreased" {
		t.Fatalf("unreadable quarantine marker lost its reason: %q", reason)
	}
	if createdAt := compactMarkerValue(t, marker, "created_at"); createdAt == "" {
		t.Fatal("unreadable quarantine marker lost its created_at")
	}
}

func TestCompactScriptFreshQuarantineMarkerAlertsDefaultMayor(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("compact succeeded despite row-count decrease:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if reason := compactMarkerValue(t, marker, "reason"); reason != "post-flatten row count decreased" {
		t.Fatalf("fresh quarantine marker reason = %q, want row-count decrease", reason)
	}
	assertCompactBeadsQuarantineAlert(t, fixture, "mayor", marker, "compact-quarantine", "post-flatten row count decreased")
}

func TestCompactScriptExistingQuarantineMarkerAlertsDefaultMayorBeforeFlattenAndBareGC(t *testing.T) {
	for _, tc := range []struct {
		name     string
		extraEnv []string
	}{
		{name: "flatten_database"},
		{name: "bare_gc_database", extraEnv: []string{"GC_DOLT_COMPACT_BARE_GC=1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
			if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
				t.Fatalf("mkdir quarantine dir: %v", err)
			}
			const reason = "manual repair pending"
			if err := os.WriteFile(marker, []byte("db=beads\nreason="+reason+"\ncreated_at=2026-05-01T00:00:00Z\n"), 0o600); err != nil {
				t.Fatalf("write quarantine marker: %v", err)
			}

			env := append([]string{"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500"}, tc.extraEnv...)
			out, err := fixture.run(t, "success", env...)
			if err == nil {
				t.Fatalf("%s must fail when quarantine marker exists:\n%s", tc.name, out)
			}
			if !strings.Contains(out, marker) || !strings.Contains(out, "reason="+reason) {
				t.Fatalf("%s output missing quarantine marker details:\n%s", tc.name, out)
			}
			assertCompactBeadsQuarantineAlert(t, fixture, "mayor", marker, "compact-quarantine", reason)
		})
	}
}

func TestCompactScriptQuarantineAlertRecipientCanBeOverridden(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatalf("mkdir quarantine dir: %v", err)
	}
	const reason = "manual repair pending"
	if err := os.WriteFile(marker, []byte("db=beads\nreason="+reason+"\ncreated_at=2026-05-01T00:00:00Z\n"), 0o600); err != nil {
		t.Fatalf("write quarantine marker: %v", err)
	}

	out, err := fixture.run(t, "success",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_ALERT_TO=gascity/operator",
	)
	if err == nil {
		t.Fatalf("compact must fail when quarantine marker exists:\n%s", out)
	}
	assertCompactBeadsQuarantineAlert(t, fixture, "gascity/operator", marker, "compact-quarantine", reason)
}

func TestCompactScriptDryRunSkipsMutations(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500", "GC_DOLT_COMPACT_DRY_RUN=1")
	if err != nil {
		t.Fatalf("dry-run compact failed:\n%s", out)
	}
	if !strings.Contains(out, "dry-run") {
		t.Fatalf("dry-run output missing explanation:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	for _, forbidden := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_GC"} {
		if strings.Contains(log, forbidden) {
			t.Fatalf("dry-run must not issue %s:\n%s", forbidden, log)
		}
	}
}

func TestCompactScriptAllowsExplicitLocalExternalEndpointWithoutManagedState(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	externalRoot := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "external-target")
	if err := os.MkdirAll(filepath.Join(externalRoot, "beads", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir external target db: %v", err)
	}

	out, err := fixture.run(t, "success",
		"GC_DOLT_MANAGED_LOCAL=0",
		"GC_DOLT_HOST=127.0.0.2",
		"GC_DOLT_DATA_DIR="+externalRoot,
		"GC_DOLT_STATE_FILE="+filepath.Join(externalRoot, "dolt-state.json"),
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_DRY_RUN=1",
	)
	if err != nil {
		t.Fatalf("dry-run compact against explicit local external endpoint failed:\n%s", out)
	}
	for _, unwanted := range []string{
		"managed local Dolt runtime is not applicable",
		"does not match managed runtime port",
	} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("explicit local endpoint should not be treated as inactive managed runtime:\n%s", out)
		}
	}
	if !strings.Contains(out, "dry-run") {
		t.Fatalf("dry-run output missing explanation:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if !strings.Contains(string(logData), "db=beads query=") {
		t.Fatalf("explicit local endpoint did not query discovered database:\n%s", logData)
	}
}

func TestCompactScriptSkipsNonLocalExternalEndpoint(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success",
		"GC_DOLT_MANAGED_LOCAL=0",
		"GC_DOLT_HOST=external.example.internal",
		"GC_DOLT_PORT=3307",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_DRY_RUN=1",
	)
	if err != nil {
		t.Fatalf("non-local external endpoint skip should exit cleanly:\n%s", out)
	}
	if !strings.Contains(out, "GC_DOLT_HOST=external.example.internal is not a local Dolt compaction target") {
		t.Fatalf("output missing non-local external skip:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.TrimSpace(string(logData)) != "" {
		t.Fatalf("non-local external endpoint should not be queried:\n%s", logData)
	}
}

func TestCompactScriptSkipsNonLocalExternalEndpointWithoutPort(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	externalRoot := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "external-target")
	if err := os.MkdirAll(externalRoot, 0o755); err != nil {
		t.Fatalf("mkdir external target root: %v", err)
	}

	out, err := fixture.run(t, "success",
		"GC_DOLT_MANAGED_LOCAL=0",
		"GC_DOLT_HOST=external.example.internal",
		"GC_DOLT_PORT=",
		"GC_DOLT_DATA_DIR="+externalRoot,
		"GC_DOLT_STATE_FILE="+filepath.Join(externalRoot, "dolt-state.json"),
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_DRY_RUN=1",
	)
	if err != nil {
		t.Fatalf("non-local external endpoint without a port should skip cleanly:\n%s", out)
	}
	if !strings.Contains(out, "GC_DOLT_PORT is empty") {
		t.Fatalf("output missing empty-port external skip:\n%s", out)
	}
	if strings.Contains(out, "cannot resolve runtime port") {
		t.Fatalf("runtime port resolution should not run before external skip:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.TrimSpace(string(logData)) != "" {
		t.Fatalf("non-local external endpoint without a port should not be queried:\n%s", logData)
	}
}

func TestCompactScriptOnlyDBsAllowlistFiltersDatabases(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	if err := os.MkdirAll(filepath.Join(fixture.dataDir, "cache", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir cache db: %v", err)
	}
	out, err := fixture.run(t, "success", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500", "GC_DOLT_COMPACT_ONLY_DBS=beads")
	if err != nil {
		t.Fatalf("allowlisted compact failed:\n%s", out)
	}
	if !strings.Contains(out, "db=cache not in GC_DOLT_COMPACT_ONLY_DBS") {
		t.Fatalf("output missing allowlist skip:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Contains(log, "db=cache query=") {
		t.Fatalf("non-allowlisted database should not receive dolt queries:\n%s", log)
	}
	if !strings.Contains(log, "db=beads query=") {
		t.Fatalf("allowlisted database was not queried:\n%s", log)
	}
}

func TestCompactScriptOnlyDBsCanTargetUndiscoveredDatabase(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_ONLY_DBS=ga",
		"GC_DOLT_COMPACT_DRY_RUN=1",
	)
	if err != nil {
		t.Fatalf("explicit allowlisted compact failed:\n%s", out)
	}
	if !strings.Contains(out, "db=beads not in GC_DOLT_COMPACT_ONLY_DBS") ||
		!strings.Contains(out, "db=ga commits=") ||
		!strings.Contains(out, "dry-run") {
		t.Fatalf("output missing explicit allowlist target or discovered-db skip:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Contains(log, "db=beads query=") {
		t.Fatalf("non-allowlisted discovered database should not receive dolt queries:\n%s", log)
	}
	if !strings.Contains(log, "db=ga query=") {
		t.Fatalf("explicit allowlisted database was not queried:\n%s", log)
	}
}

func TestCompactScriptTableNameDoesNotClobberDatabaseName(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "table_name_clobber", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("compact failed when table name looked like a database: %v\n%s", err, out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Contains(log, "db=blocked_issues query=") {
		t.Fatalf("table validation clobbered current database name:\n%s", log)
	}
	if !strings.Contains(log, "db=beads query=SELECT COUNT(*) FROM `blocked_issues`") {
		t.Fatalf("blocked_issues table should be counted in the beads database:\n%s", log)
	}
}

// Bare-GC mode (issue #2615): GC_DOLT_COMPACT_BARE_GC=1 must bypass the
// threshold + flatten path and run a single bare CALL DOLT_GC() per
// discovered database. The full DOLT_GC --full path is the wrong tool for
// the NBS journal range index — a working-set GC (bare DOLT_GC()) resets
// the index without rewriting history.

func TestCompactScriptBareGCBypassesThresholdAndSkipsFlatten(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "below_threshold",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_BARE_GC=1")
	if err != nil {
		t.Fatalf("bare-gc compact failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "db=beads bare-gc duration=") {
		t.Fatalf("bare-gc output missing success line:\n%s", out)
	}
	if strings.Contains(out, "below_threshold=") {
		t.Fatalf("bare-gc must skip the threshold gate:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	for _, forbidden := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_PUSH", "DOLT_FETCH"} {
		if strings.Contains(log, forbidden) {
			t.Fatalf("bare-gc must not issue %s:\n%s", forbidden, log)
		}
	}
	if !strings.Contains(log, "CALL DOLT_GC('--archive-level=0')") {
		t.Fatalf("bare-gc must issue CALL DOLT_GC('--archive-level=0'):\n%s", log)
	}
	if strings.Contains(log, "DOLT_GC('--full'") {
		t.Fatalf("bare-gc must NOT run --full:\n%s", log)
	}
}

func TestCompactScriptBareGCDryRunSkipsMutations(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_BARE_GC=1",
		"GC_DOLT_COMPACT_DRY_RUN=1")
	if err != nil {
		t.Fatalf("bare-gc dry-run failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "dry-run (would bare GC)") {
		t.Fatalf("bare-gc dry-run output missing explanation:\n%s", out)
	}
	// Bare-GC dry-run issues no dolt queries at all, so the fake dolt log
	// may not exist. Tolerate that and assert only on presence.
	if logData, err := os.ReadFile(fixture.doltLog); err == nil {
		if strings.Contains(string(logData), "DOLT_GC") {
			t.Fatalf("bare-gc dry-run must not issue DOLT_GC:\n%s", logData)
		}
	}
}

func TestCompactScriptBareGCHonorsOnlyDBsAllowlist(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	if err := os.MkdirAll(filepath.Join(fixture.dataDir, "cache", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir cache db: %v", err)
	}
	out, err := fixture.run(t, "success",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_BARE_GC=1",
		"GC_DOLT_COMPACT_ONLY_DBS=beads")
	if err != nil {
		t.Fatalf("bare-gc allowlist compact failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "db=cache not in GC_DOLT_COMPACT_ONLY_DBS") {
		t.Fatalf("bare-gc output missing allowlist skip:\n%s", out)
	}
	if !strings.Contains(out, "db=beads bare-gc duration=") {
		t.Fatalf("bare-gc output missing success for allowlisted db:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Contains(log, "db=cache query=") {
		t.Fatalf("non-allowlisted database should not receive dolt queries:\n%s", log)
	}
	if !strings.Contains(log, "db=beads query=CALL DOLT_GC('--archive-level=0')") {
		t.Fatalf("allowlisted database was not bare-GC'd:\n%s", log)
	}
}

func TestCompactScriptBareGCRefusesQuarantinedDatabase(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	quarantineMarker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if err := os.MkdirAll(filepath.Dir(quarantineMarker), 0o755); err != nil {
		t.Fatalf("mkdir quarantine dir: %v", err)
	}
	if err := os.WriteFile(quarantineMarker, []byte("db=beads\nreason=test\ncreated_at=2026-05-01T00:00:00Z\n"), 0o600); err != nil {
		t.Fatalf("write quarantine marker: %v", err)
	}
	out, err := fixture.run(t, "success",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_BARE_GC=1")
	if err == nil {
		t.Fatalf("bare-gc must fail when quarantine marker exists:\n%s", out)
	}
	if !strings.Contains(out, "integrity quarantine marker exists") {
		t.Fatalf("bare-gc output missing quarantine explanation:\n%s", out)
	}
	if !strings.Contains(out, quarantineMarker) ||
		!strings.Contains(out, "reason=test") ||
		!strings.Contains(out, "created_at=2026-05-01T00:00:00Z") {
		t.Fatalf("bare-gc output missing quarantine marker details:\n%s", out)
	}
	// Quarantine refusal exits before any dolt query, so the fake dolt log
	// may not exist. Tolerate that and assert only on presence.
	if logData, err := os.ReadFile(fixture.doltLog); err == nil {
		if strings.Contains(string(logData), "DOLT_GC") {
			t.Fatalf("quarantined database must not be bare-GC'd:\n%s", logData)
		}
	}
}

func TestCompactScriptBareGCSurfacesDoltGCFailureStderr(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "gc_failure",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_BARE_GC=1")
	if err == nil {
		t.Fatalf("bare-gc must fail when DOLT_GC fails:\n%s", out)
	}
	if !strings.Contains(out, "gc exploded") {
		t.Fatalf("bare-gc output missing Dolt GC stderr:\n%s", out)
	}
	if !strings.Contains(out, "bare-gc failed rc=") {
		t.Fatalf("bare-gc output missing failure summary:\n%s", out)
	}
	if !strings.Contains(out, "1 database(s) failed bare GC") {
		t.Fatalf("bare-gc output missing per-run failure tally:\n%s", out)
	}
	// Bare GC must NOT write flatten-bookkeeping markers — those describe
	// flatten remediation state that bare GC never enters.
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if _, err := os.Stat(pendingGC); !os.IsNotExist(err) {
		t.Fatalf("bare-gc failure must not write pending-GC marker, stat err=%v", err)
	}
	pendingPush := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	if _, err := os.Stat(pendingPush); !os.IsNotExist(err) {
		t.Fatalf("bare-gc failure must not write pending-push marker, stat err=%v", err)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, err := os.Stat(quarantine); !os.IsNotExist(err) {
		t.Fatalf("bare-gc failure must not write quarantine marker, stat err=%v", err)
	}
}

func TestCompactScriptBareGCRejectsInvalidValue(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_BARE_GC=bogus")
	if err == nil {
		t.Fatalf("bare-gc must reject invalid value:\n%s", out)
	}
	if !strings.Contains(out, "invalid GC_DOLT_COMPACT_BARE_GC=bogus") {
		t.Fatalf("bare-gc output missing invalid-value diagnostic:\n%s", out)
	}
	// Invalid env exits during validation, before any dolt query, so the
	// fake dolt log may not exist. Tolerate that and assert only on
	// presence.
	if logData, err := os.ReadFile(fixture.doltLog); err == nil {
		if strings.Contains(string(logData), "DOLT_GC") {
			t.Fatalf("invalid env value must exit before any DOLT_GC call:\n%s", logData)
		}
	}
}

func TestCompactScriptBareGCDisabledWhenEnvFalsy(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "below_threshold",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_BARE_GC=0")
	if err != nil {
		t.Fatalf("falsy bare-gc compact failed: %v\n%s", err, out)
	}
	// Falsy bare-gc must fall through to the normal threshold-gated path:
	// in below_threshold mode that means the standard "below_threshold" skip
	// line, NOT a bare-GC success.
	if !strings.Contains(out, "below_threshold=500") {
		t.Fatalf("falsy bare-gc must defer to the threshold path:\n%s", out)
	}
	if strings.Contains(out, "bare-gc") {
		t.Fatalf("falsy bare-gc must not execute the bare-GC path:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("falsy bare-gc + below threshold must not call DOLT_GC:\n%s", logData)
	}
}

// --gc-only reclaim flag (ga-zrs): an operator-invoked CALL DOLT_GC('--full')
// per database that bypasses the commit-count threshold and the flatten path.
// This is the sanctioned reclaim path for a database stranded below the flatten
// threshold with orphaned oldgen archives — the catch-22 where a prior flatten
// dropped commits below threshold so scheduled compaction skips it forever and
// never reclaims the orphaned chunks. Unlike bare-GC (working-set DOLT_GC()),
// --full rewrites oldgen so the orphaned history is actually reclaimed.

func TestCompactScriptGCOnlyFlagReclaimsBelowThresholdWithFullGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.runWithArgs(t, "below_threshold", []string{"--gc-only"},
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("gc-only reclaim failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "db=beads gc-only reclaim duration=") || !strings.Contains(out, "— ok") {
		t.Fatalf("gc-only output missing reclaim success line:\n%s", out)
	}
	if strings.Contains(out, "below_threshold=") {
		t.Fatalf("gc-only must bypass the threshold gate:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	for _, forbidden := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_PUSH", "DOLT_FETCH"} {
		if strings.Contains(log, forbidden) {
			t.Fatalf("gc-only must not issue %s:\n%s", forbidden, log)
		}
	}
	if !strings.Contains(log, "CALL DOLT_GC('--full', '--archive-level=0')") {
		t.Fatalf("gc-only must issue CALL DOLT_GC('--full', '--archive-level=0'):\n%s", log)
	}
}

func TestCompactScriptGCOnlyQuarantineRefusalStillReports(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "row_count_decreases", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("first compact succeeded despite row-count decrease:\n%s", firstOut)
	}
	before := len(compactGCLogLinesWithPrefix(readCompactGCLog(t, fixture), "gc event emit dolt.compact.quarantine"))

	out, err := fixture.runWithArgs(t, "below_threshold", []string{"--gc-only"})
	if err == nil {
		t.Fatalf("gc-only reclaim succeeded despite quarantine:\n%s", out)
	}
	if !strings.Contains(out, "integrity quarantine marker exists") {
		t.Fatalf("gc-only must explain the quarantine:\n%s", out)
	}

	// A gc-only refusal is the same operator-visible state as a scheduled
	// one. Reporting it to stdout alone is how four cities held a quarantine
	// for weeks with zero events on the bus (ga-u2wiy).
	log := readCompactGCLog(t, fixture)
	if after := len(compactGCLogLinesWithPrefix(log, "gc event emit dolt.compact.quarantine")); after != before+1 {
		t.Fatalf("gc-only refusal must emit a dolt.compact.quarantine event, want %d got %d\nlog:\n%s", before+1, after, log)
	}
	notifyState := compactBeadsQuarantineNotifyStatePath(fixture.cityPath)
	if got := compactMarkerValue(t, notifyState, "seen_count"); got != "2" {
		t.Fatalf("gc-only refusal must count as a sighting, got seen_count=%q", got)
	}
}

func TestCompactScriptGCOnlyFlagHonorsOnlyDBFlag(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	if err := os.MkdirAll(filepath.Join(fixture.dataDir, "cache", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir cache db: %v", err)
	}
	out, err := fixture.runWithArgs(t, "success", []string{"--gc-only", "--only-db", "beads"},
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("gc-only allowlist reclaim failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "db=cache not in GC_DOLT_COMPACT_ONLY_DBS") {
		t.Fatalf("gc-only output missing allowlist skip:\n%s", out)
	}
	if !strings.Contains(out, "db=beads gc-only reclaim duration=") {
		t.Fatalf("gc-only output missing reclaim success for allowlisted db:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(logData)
	if strings.Contains(log, "db=cache query=") {
		t.Fatalf("non-allowlisted database should not receive dolt queries:\n%s", log)
	}
	if !strings.Contains(log, "db=beads query=CALL DOLT_GC('--full', '--archive-level=0')") {
		t.Fatalf("allowlisted database was not reclaimed with full GC:\n%s", log)
	}
}

func TestCompactScriptGCOnlyFlagDryRunSkipsMutations(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.runWithArgs(t, "success", []string{"--gc-only", "--dry-run"},
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("gc-only dry-run failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "dry-run (would reclaim via DOLT_GC --full)") {
		t.Fatalf("gc-only dry-run output missing explanation:\n%s", out)
	}
	if logData, err := os.ReadFile(fixture.doltLog); err == nil {
		if strings.Contains(string(logData), "DOLT_GC") {
			t.Fatalf("gc-only dry-run must not issue DOLT_GC:\n%s", logData)
		}
	}
}

func TestCompactScriptGCOnlyFlagRefusesQuarantinedDatabase(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	quarantineMarker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if err := os.MkdirAll(filepath.Dir(quarantineMarker), 0o755); err != nil {
		t.Fatalf("mkdir quarantine dir: %v", err)
	}
	if err := os.WriteFile(quarantineMarker, []byte("db=beads\nreason=test\ncreated_at=2026-05-01T00:00:00Z\n"), 0o600); err != nil {
		t.Fatalf("write quarantine marker: %v", err)
	}
	out, err := fixture.runWithArgs(t, "success", []string{"--gc-only"},
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("gc-only must fail when quarantine marker exists:\n%s", out)
	}
	if !strings.Contains(out, "integrity quarantine marker exists") {
		t.Fatalf("gc-only output missing quarantine explanation:\n%s", out)
	}
	if logData, err := os.ReadFile(fixture.doltLog); err == nil {
		if strings.Contains(string(logData), "DOLT_GC") {
			t.Fatalf("quarantined database must not be reclaimed:\n%s", logData)
		}
	}
}

func TestCompactScriptGCOnlyFlagSurfacesDoltGCFailure(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.runWithArgs(t, "gc_failure", []string{"--gc-only"},
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("gc-only must fail when DOLT_GC fails:\n%s", out)
	}
	if !strings.Contains(out, "gc exploded") {
		t.Fatalf("gc-only output missing Dolt GC stderr:\n%s", out)
	}
	if !strings.Contains(out, "1 database(s) failed gc-only reclaim") {
		t.Fatalf("gc-only output missing per-run failure tally:\n%s", out)
	}
	// gc-only reclaim must NOT write flatten-bookkeeping markers — those
	// describe flatten remediation state that the reclaim path never enters.
	for _, dir := range []string{"compact-pending-gc", "compact-pending-push", "compact-quarantine"} {
		marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", dir, "beads")
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("gc-only failure must not write %s marker, stat err=%v", dir, err)
		}
	}
}

func TestCompactScriptGCOnlyFlagRejectsBareGCEnvCombination(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.runWithArgs(t, "success", []string{"--gc-only"},
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_BARE_GC=1")
	if err == nil {
		t.Fatalf("compact must reject --gc-only combined with bare GC:\n%s", out)
	}
	if !strings.Contains(out, "--gc-only cannot be combined with bare GC") {
		t.Fatalf("output missing mutual-exclusion diagnostic:\n%s", out)
	}
}

func TestCompactScriptRejectsUnknownFlag(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.runWithArgs(t, "success", []string{"--bogus"})
	if err == nil {
		t.Fatalf("compact must reject an unknown flag:\n%s", out)
	}
	if !strings.Contains(out, "unknown flag --bogus") {
		t.Fatalf("output missing unknown-flag diagnostic:\n%s", out)
	}
}

func TestCompactScriptOnlyDBFlagRequiresValue(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "missing value", args: []string{"--gc-only", "--only-db"}},
		{name: "empty separate value", args: []string{"--gc-only", "--only-db", ""}},
		{name: "empty inline value", args: []string{"--gc-only", "--only-db="}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			out, err := fixture.runWithArgs(t, "success", tt.args)
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
				t.Fatalf("compact must reject --only-db without a database name with exit 2: got err=%v\nout=%s", err, out)
			}
			if !strings.Contains(out, "--only-db requires a database name") {
				t.Fatalf("output missing --only-db value diagnostic:\n%s", out)
			}
		})
	}
}

func TestPhantomDBScriptEscalatesAndPreservesAllDatabases(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)

	for _, path := range []string{
		filepath.Join(dataDir, "valid", ".dolt", "noms"),
		filepath.Join(dataDir, "phantom", ".dolt"),
		filepath.Join(dataDir, "orders.replaced-20260509T010203Z", ".dolt", "noms"),
	} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
	}
	writeTestFile(t, filepath.Join(dataDir, "valid", ".dolt", "noms", "manifest"), "ok")
	writeTestFile(t, filepath.Join(dataDir, "orders.replaced-20260509T010203Z", ".dolt", "noms", "manifest"), "ok")

	out := runDogScript(t, "mol-dog-phantom-db.sh", binDir, cityPath, dataDir)
	if !strings.Contains(out, "phantoms: 1") || !strings.Contains(out, "retired: 1") || !strings.Contains(out, "escalated: 2") {
		t.Fatalf("unexpected phantom summary:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "phantom", ".dolt")); err != nil {
		t.Fatalf("phantom source moved unexpectedly: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "orders.replaced-20260509T010203Z", ".dolt", "noms", "manifest")); err != nil {
		t.Fatalf("retired replacement moved unexpectedly: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "valid", ".dolt", "noms", "manifest")); err != nil {
		t.Fatalf("valid database should remain: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(dataDir, ".quarantine", "*"))
	if err != nil {
		t.Fatalf("glob quarantine: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("quarantine directory non-empty: got %d entries: %v", len(matches), matches)
	}
	gcLogData, err := os.ReadFile(gcLogPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	gcLog := string(gcLogData)
	if !strings.Contains(gcLog, "unservable database directories") {
		t.Fatalf("escalation should use neutral unservable wording:\n%s", gcLog)
	}
	if !strings.Contains(gcLog, "Phantoms missing noms/manifest: 1 phantom") {
		t.Fatalf("escalation should report phantom directories separately:\n%s", gcLog)
	}
	if !strings.Contains(gcLog, "Retired replacement directories: 1 orders.replaced-20260509T010203Z") {
		t.Fatalf("escalation should report retired replacements separately:\n%s", gcLog)
	}
	if !strings.Contains(gcLog, "mail send human -s ESCALATION: Unservable Dolt databases detected [HIGH]") {
		t.Fatalf("phantom-db escalation must use the generic default recipient:\n%s", gcLog)
	}
	if strings.Contains(gcLog, "phantom database(s)") {
		t.Fatalf("escalation should not label all unservables as phantoms:\n%s", gcLog)
	}
}

func TestBackupOrderTimeoutCoversScriptBudget(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "orders", "mol-dog-backup.toml"))
	if err != nil {
		t.Fatalf("read backup order: %v", err)
	}
	order, err := orders.Parse(data)
	if err != nil {
		t.Fatalf("parse backup order: %v", err)
	}

	const intendedDBs = 10
	required := 30*time.Second + intendedDBs*120*time.Second + 300*time.Second
	if got := order.TimeoutOrDefault(); got < required {
		t.Fatalf("backup order timeout = %s, want at least %s for SQL probe + %d DB syncs + offsite rsync", got, required, intendedDBs)
	}
}

// doctorBackupStaleEnv sets the doctor's backup-staleness horizon for these
// fixtures.
//
// It used to be 1 second, which raced the harness: the fixtures set a backup's
// mtime to time.Now() and then exec the doctor script, so any delay above one
// second between those two steps aged a deliberately-FRESH backup past the
// horizon and the test failed. Under the parallel runner that delay is routine
// (measured ~400ms latency and 2s test durations), which is why these tests
// passed in isolation and failed nondeterministically in a full run — and why
// a different one of the five failed on each run (ga-w97tq).
//
// 300s is chosen to sit far above any plausible process-startup delay while
// staying far below the only STALE fixture in this file (-2h, in
// TestDoctorScriptChecksBackupArtifactFreshnessPerDatabase), so freshness
// discrimination is still exercised exactly as before.
const doctorBackupStaleEnv = "GC_DOCTOR_BACKUP_STALE_S=300"

func TestDoctorScriptChecksBackupArtifactFreshnessPerDatabase(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	artifactDir := filepath.Join(cityPath, ".dolt-backup")
	if err := os.MkdirAll(artifactDir, 0o755); err != nil {
		t.Fatalf("mkdir artifact dir: %v", err)
	}
	for _, db := range []string{"prod", "archive"} {
		if err := os.MkdirAll(filepath.Join(dataDir, db, ".dolt"), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", db, err)
		}
	}
	freshBackup := filepath.Join(artifactDir, "prod.backup")
	writeTestFile(t, freshBackup, "backup")
	fresh := time.Now()
	if err := os.Chtimes(freshBackup, fresh, fresh); err != nil {
		t.Fatalf("chtimes fresh backup: %v", err)
	}
	staleBackup := filepath.Join(artifactDir, "archive.backup")
	writeTestFile(t, staleBackup, "backup")
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(staleBackup, old, old); err != nil {
		t.Fatalf("chtimes stale backup: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeExecutable(t, filepath.Join(binDir, "dolt"), `#!/usr/bin/env bash
set -euo pipefail
case "$1" in
  backup)
    case "$(basename "$PWD")" in
      prod) printf 'prod-backup\n' ;;
      archive) printf 'archive-backup\n' ;;
    esac
    exit 0
    ;;
esac
case "$*" in
  *"COUNT(*) FROM information_schema.PROCESSLIST"*)
    printf 'COUNT(*)\n1\n'
    exit 0
    ;;
  *"SHOW DATABASES"*)
    printf 'Database\nprod\narchive\n'
    exit 0
    ;;
esac
exit 0
`)

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, doctorBackupStaleEnv)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("unexpected doctor output:\n%s", out)
	}
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	if !strings.Contains(string(gcLog), "archive backup is") {
		t.Fatalf("doctor did not report stale archive backup artifact, log:\n%s", gcLog)
	}
	if strings.Contains(string(gcLog), "prod backup is") {
		t.Fatalf("fresh prod backup should not be reported stale, log:\n%s", gcLog)
	}
}

// TestDoctorReadsBackupFreshnessFromTheManifestNotTheNewestChunk asserts the
// doctor ages a Dolt backup remote by its manifest rather than by whatever file
// in the directory was touched last.
//
// `dolt backup sync` writes chunk data first and adopts it by rewriting the
// manifest last, so a sync the server kills in between leaves chunk files newer
// than anything the manifest references. On the city that produced this test an
// hq remote held a chunk written at 21:04 beside a manifest still reading 15:04,
// and the manifest did not reference that chunk: the newest restorable backup
// was six hours old while the directory read as nine minutes old.
//
// Both directions are asserted from one fixture. The stale-manifest database
// has the fresher chunk, so a file-mtime reading calls it fresh; the
// fresh-manifest database has the older chunk, so a reading that took the
// oldest file instead would call it stale.
func TestDoctorReadsBackupFreshnessFromTheManifestNotTheNewestChunk(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	artifactDir := filepath.Join(cityPath, ".dolt-backup")
	for _, db := range []string{"prod", "archive"} {
		if err := os.MkdirAll(filepath.Join(dataDir, db, ".dolt"), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", db, err)
		}
		if err := os.MkdirAll(filepath.Join(artifactDir, db), 0o755); err != nil {
			t.Fatalf("mkdir backup remote %s: %v", db, err)
		}
	}
	now := time.Now()
	old := now.Add(-2 * time.Hour)

	// archive: the incident shape — a half-written sync left a fresh chunk
	// behind a manifest that never adopted it.
	writeBackupRemoteFile(t, filepath.Join(artifactDir, "archive", "manifest"), old)
	writeBackupRemoteFile(t, filepath.Join(artifactDir, "archive", "chunk.darc"), now)

	// prod: a sync that completed. Its chunk is the older file of the two.
	writeBackupRemoteFile(t, filepath.Join(artifactDir, "prod", "chunk.darc"), old)
	writeBackupRemoteFile(t, filepath.Join(artifactDir, "prod", "manifest"), now)

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeDoctorFakeDoltWithBackupRemotes(t, binDir, "prod", "archive")

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, doctorBackupStaleEnv)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("unexpected doctor output:\n%s", out)
	}
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	if !strings.Contains(string(gcLog), "archive backup is") {
		t.Fatalf("doctor read the fresh chunk instead of the stale manifest, log:\n%s", gcLog)
	}
	if strings.Contains(string(gcLog), "prod backup is") {
		t.Fatalf("a completed sync with an older chunk was reported stale, log:\n%s", gcLog)
	}
}

// TestDoctorReportsBackupRemoteWithNoManifestAsMissing asserts a Dolt remote
// directory holding chunk data but no manifest reports as missing rather than
// as a backup as fresh as its newest chunk. Nothing in it is restorable: the
// manifest is what names the root chunk, so without one there is no backup to
// restore however recently the chunks were written.
func TestDoctorReportsBackupRemoteWithNoManifestAsMissing(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	artifactDir := filepath.Join(cityPath, ".dolt-backup")
	if err := os.MkdirAll(filepath.Join(dataDir, "prod", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir prod: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(artifactDir, "prod"), 0o755); err != nil {
		t.Fatalf("mkdir backup remote: %v", err)
	}
	writeBackupRemoteFile(t, filepath.Join(artifactDir, "prod", "chunk.darc"), time.Now())

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeDoctorFakeDoltWithBackupRemotes(t, binDir, "prod")

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, doctorBackupStaleEnv)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("unexpected doctor output:\n%s", out)
	}
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	if !strings.Contains(string(gcLog), "prod backup missing") {
		t.Fatalf("a remote with chunks but no manifest should report missing, log:\n%s", gcLog)
	}
}

// writeBackupRemoteFile creates one file inside a fake Dolt backup remote and
// stamps it, so a fixture can order a manifest against the chunks around it.
func writeBackupRemoteFile(t *testing.T, path string, mtime time.Time) {
	t.Helper()
	writeTestFile(t, path, "backup")
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
}

// writeDoctorFakeDoltWithBackupRemotes stands in for the dolt CLI the doctor
// shells out to, reporting every named database as having its <db>-backup
// remote configured so each one reaches the freshness check.
func writeDoctorFakeDoltWithBackupRemotes(t *testing.T, binDir string, dbs ...string) {
	t.Helper()
	var backupCases strings.Builder
	var showDatabases strings.Builder
	showDatabases.WriteString("Database\\n")
	for _, db := range dbs {
		fmt.Fprintf(&backupCases, "      %s) printf '%s-backup\\n' ;;\n", db, db)
		fmt.Fprintf(&showDatabases, "%s\\n", db)
	}
	writeExecutable(t, filepath.Join(binDir, "dolt"), fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
case "$1" in
  backup)
    case "$(basename "$PWD")" in
%s
    esac
    exit 0
    ;;
esac
case "$*" in
  *"COUNT(*) FROM information_schema.PROCESSLIST"*)
    printf 'COUNT(*)\\n1\\n'
    exit 0
    ;;
  *"SHOW DATABASES"*)
    printf '%s'
    exit 0
    ;;
esac
exit 0
`, backupCases.String(), showDatabases.String()))
}

func TestDoctorScriptIgnoresDocumentedSystemSchemasForBackupFreshness(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	artifactDir := filepath.Join(cityPath, ".dolt-backup")
	if err := os.MkdirAll(artifactDir, 0o755); err != nil {
		t.Fatalf("mkdir artifact dir: %v", err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}
	freshBackup := filepath.Join(artifactDir, "prod.backup")
	writeTestFile(t, freshBackup, "backup")
	fresh := time.Now()
	if err := os.Chtimes(freshBackup, fresh, fresh); err != nil {
		t.Fatalf("chtimes fresh backup: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeExecutable(t, filepath.Join(binDir, "dolt"), `#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  *"COUNT(*) FROM information_schema.PROCESSLIST"*)
    printf 'COUNT(*)\n1\n'
    exit 0
    ;;
  *"SHOW DATABASES"*)
    printf 'Database\nprod\nperformance_schema\nsys\n'
    exit 0
    ;;
esac
exit 0
`)

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, doctorBackupStaleEnv)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("unexpected doctor output:\n%s", out)
	}
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read gc log: %v", err)
	}
	for _, systemDB := range []string{"performance_schema", "sys"} {
		if strings.Contains(string(gcLog), systemDB) {
			t.Fatalf("doctor should ignore %s for backup freshness, log:\n%s", systemDB, gcLog)
		}
	}
}

// TestDoctorWarnsOnUserDBsMissingBackupRemote asserts mol-dog-doctor reports
// user DBs lacking a "<db>-backup" remote as a coverage gap instead of
// silently excluding them from the backup-freshness scope. The exclusion is
// how unconfigured production DBs went unbacked-up until journal corruption
// made them unrecoverable (#3176). mol-dog-backup.sh auto-configures the
// missing remote on its next run, so the warning self-heals.
func TestDoctorWarnsOnUserDBsMissingBackupRemote(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	artifactDir := filepath.Join(cityPath, ".dolt-backup")
	if err := os.MkdirAll(artifactDir, 0o755); err != nil {
		t.Fatalf("mkdir artifact dir: %v", err)
	}
	for _, db := range []string{"prod", "archive"} {
		if err := os.MkdirAll(filepath.Join(dataDir, db, ".dolt"), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", db, err)
		}
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeExecutable(t, filepath.Join(binDir, "dolt"), `#!/usr/bin/env bash
set -euo pipefail
case "$1" in
  backup)
    if [ "$(basename "$PWD")" = "prod" ]; then
      printf 'prod-backup\n'
    fi
    exit 0
    ;;
esac
case "$*" in
  *"COUNT(*) FROM information_schema.PROCESSLIST"*)
    printf 'COUNT(*)\n1\n'
    exit 0
    ;;
  *"SHOW DATABASES"*)
    printf 'Database\nprod\narchive\n'
    exit 0
    ;;
esac
exit 0
`)

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, doctorBackupStaleEnv)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("unexpected doctor output:\n%s", out)
	}
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	if !strings.Contains(string(gcLog), "archive backup remote missing") {
		t.Fatalf("doctor did not warn about archive's missing <db>-backup remote (#3176 coverage gap):\n%s", gcLog)
	}
	if !strings.Contains(string(gcLog), "prod backup missing") {
		t.Fatalf("doctor did not warn about prod (eligible: has prod-backup remote, no artifact); scope filter should not exclude it:\n%s", gcLog)
	}
}

// TestDoctorTreatsBdDefaultBackupAsConfigured asserts mol-dog-doctor counts a
// database whose only backup is bd's "default" (what mol-dog-backup registers
// through `bd backup init`) as covered: no "backup remote missing" gap, and
// the database reaches the manifest-freshness check.
func TestDoctorTreatsBdDefaultBackupAsConfigured(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	artifactDir := filepath.Join(cityPath, ".dolt-backup")
	if err := os.MkdirAll(artifactDir, 0o755); err != nil {
		t.Fatalf("mkdir artifact dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "prod", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir prod: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeExecutable(t, filepath.Join(binDir, "dolt"), `#!/usr/bin/env bash
set -euo pipefail
case "$1" in
  backup)
    if [ "$(basename "$PWD")" = "prod" ]; then
      printf 'default\n'
    fi
    exit 0
    ;;
esac
case "$*" in
  *"COUNT(*) FROM information_schema.PROCESSLIST"*)
    printf 'COUNT(*)\n1\n'
    exit 0
    ;;
  *"SHOW DATABASES"*)
    printf 'Database\nprod\n'
    exit 0
    ;;
esac
exit 0
`)

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, doctorBackupStaleEnv)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("unexpected doctor output:\n%s", out)
	}
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	if strings.Contains(string(gcLog), "prod backup remote missing") {
		t.Fatalf("doctor reported prod's bd default backup as a missing remote:\n%s", gcLog)
	}
	if !strings.Contains(string(gcLog), "prod backup missing") {
		t.Fatalf("doctor did not apply the manifest-freshness check to prod (default backup registered, no artifact):\n%s", gcLog)
	}
}

func TestDoctorScriptDetectsDoctestOrphansWithBSDGrep(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	artifactDir := filepath.Join(cityPath, ".dolt-backup")
	if err := os.MkdirAll(artifactDir, 0o755); err != nil {
		t.Fatalf("mkdir artifact dir: %v", err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeBSDLikeGrep(t, binDir)
	writeExecutable(t, filepath.Join(binDir, "dolt"), `#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  *"COUNT(*) FROM information_schema.PROCESSLIST"*)
    printf 'COUNT(*)\n1\n'
    exit 0
    ;;
  *"SHOW DATABASES"*)
    printf 'Database\nprod\ndoctest_leftover\ndoctortest_leftover\n'
    exit 0
    ;;
esac
exit 0
`)

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, doctorBackupStaleEnv)
	if !strings.Contains(out, "orphans: 2") {
		t.Fatalf("doctor should report doctest/doctortest orphan databases, output:\n%s", out)
	}
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	if !strings.Contains(string(gcLog), "Orphan DBs: 2") {
		t.Fatalf("doctor advisory should report orphan count, log:\n%s", gcLog)
	}
}

func TestDoctorScriptDoesNotCreditSharedPrefixBackupToDatabase(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	artifactDir := filepath.Join(cityPath, ".dolt-backup")
	if err := os.MkdirAll(artifactDir, 0o755); err != nil {
		t.Fatalf("mkdir artifact dir: %v", err)
	}
	for _, db := range []string{"prod", "prod_dev"} {
		if err := os.MkdirAll(filepath.Join(dataDir, db, ".dolt"), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", db, err)
		}
	}
	freshSiblingBackup := filepath.Join(artifactDir, "prod_dev.backup")
	writeTestFile(t, freshSiblingBackup, "backup")
	fresh := time.Now()
	if err := os.Chtimes(freshSiblingBackup, fresh, fresh); err != nil {
		t.Fatalf("chtimes fresh sibling backup: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeExecutable(t, filepath.Join(binDir, "dolt"), `#!/usr/bin/env bash
set -euo pipefail
case "$1" in
  backup)
    case "$(basename "$PWD")" in
      prod) printf 'prod-backup\n' ;;
      prod_dev) printf 'prod_dev-backup\n' ;;
    esac
    exit 0
    ;;
esac
case "$*" in
  *"COUNT(*) FROM information_schema.PROCESSLIST"*)
    printf 'COUNT(*)\n1\n'
    exit 0
    ;;
  *"SHOW DATABASES"*)
    printf 'Database\nprod\nprod_dev\n'
    exit 0
    ;;
esac
exit 0
`)

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, doctorBackupStaleEnv)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("unexpected doctor output:\n%s", out)
	}
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	if !strings.Contains(string(gcLog), "prod backup missing") {
		t.Fatalf("doctor should not credit prod_dev backup to prod, log:\n%s", gcLog)
	}
	if strings.Contains(string(gcLog), "prod_dev backup") {
		t.Fatalf("fresh prod_dev backup should not be reported stale, log:\n%s", gcLog)
	}
}

// TestDoctorDatesADatabaseRemoteOnlyByItsOwnManifest asserts a db-named backup
// remote is aged by its own root manifest even when a sibling directory that
// the prefix arms of backup_path_matches_db also accept holds a fresher one.
// Bash case `*` spans `/`, so prod-dev/manifest (the remote of a database whose
// name merely starts with "prod-") and prod.broken/manifest (a remote moved
// aside) both match prod. Crediting either would report prod's stale or
// never-completed remote as fresh, which is the reading the manifest rule
// exists to prevent.
func TestDoctorDatesADatabaseRemoteOnlyByItsOwnManifest(t *testing.T) {
	for _, tc := range []struct {
		name      string
		databases []string
		stale     []string // remote files stamped two hours back
		fresh     []string // remote files stamped now
		want      string
		dontWant  string
	}{
		{
			name:      "stale manifest beside a fresh hyphenated sibling remote",
			databases: []string{"prod", "prod-dev"},
			stale:     []string{"prod/chunk.darc", "prod/manifest"},
			fresh:     []string{"prod-dev/chunk.darc", "prod-dev/manifest"},
			want:      "prod backup is 2h old",
			// The sibling is still dated by its own fresh manifest.
			dontWant: "prod-dev backup",
		},
		{
			name:      "no manifest beside a fresh moved-aside remote",
			databases: []string{"prod"},
			fresh:     []string{"prod/chunk.darc", "prod.broken/chunk.darc", "prod.broken/manifest"},
			want:      "prod backup missing",
			dontWant:  "prod backup is",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			dataDir := filepath.Join(cityPath, "dolt-data")
			artifactDir := filepath.Join(cityPath, ".dolt-backup")
			for _, db := range tc.databases {
				if err := os.MkdirAll(filepath.Join(dataDir, db, ".dolt"), 0o755); err != nil {
					t.Fatalf("mkdir %s: %v", db, err)
				}
			}
			now := time.Now()
			stamp := func(rel string, mtime time.Time) {
				path := filepath.Join(artifactDir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("mkdir backup remote for %s: %v", rel, err)
				}
				writeBackupRemoteFile(t, path, mtime)
			}
			for _, rel := range tc.stale {
				stamp(rel, now.Add(-2*time.Hour))
			}
			for _, rel := range tc.fresh {
				stamp(rel, now)
			}

			binDir := t.TempDir()
			gcLogPath := writeDogFakeGC(t, binDir)
			writeDoctorFakeDoltWithBackupRemotes(t, binDir, tc.databases...)

			out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, doctorBackupStaleEnv)
			if !strings.Contains(out, "server: ok") {
				t.Fatalf("unexpected doctor output:\n%s", out)
			}
			// No log means the doctor sent no advisory at all, which is how
			// the sibling's manifest hides prod; let the assertion report it.
			gcLog, err := os.ReadFile(gcLogPath)
			if err != nil && !os.IsNotExist(err) {
				t.Fatalf("read gc log: %v", err)
			}
			if !strings.Contains(string(gcLog), tc.want) {
				t.Fatalf("doctor dated prod by a sibling's manifest, want %q in log:\n%s", tc.want, gcLog)
			}
			if strings.Contains(string(gcLog), tc.dontWant) {
				t.Fatalf("unexpected %q in log:\n%s", tc.dontWant, gcLog)
			}
		})
	}
}

// TestDoctorFallbackScanReadsTheManifestNotTheNewestChunk asserts the fallback
// scan, which dates a database that has no db-named remote directory, still
// prefers a matched manifest over a fresher chunk. prod.backup/ holds the
// orphan-chunk shape of
// TestDoctorReadsBackupFreshnessFromTheManifestNotTheNewestChunk: a manifest
// two hours old beside a chunk written now. There is no prod/ directory, so
// the db-named branch never runs and only the manifest preference keeps the
// fresh chunk from dating prod.
func TestDoctorFallbackScanReadsTheManifestNotTheNewestChunk(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	artifactDir := filepath.Join(cityPath, ".dolt-backup")
	if err := os.MkdirAll(filepath.Join(dataDir, "prod", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir prod: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(artifactDir, "prod.backup"), 0o755); err != nil {
		t.Fatalf("mkdir prod.backup: %v", err)
	}
	now := time.Now()
	writeBackupRemoteFile(t, filepath.Join(artifactDir, "prod.backup", "manifest"), now.Add(-2*time.Hour))
	writeBackupRemoteFile(t, filepath.Join(artifactDir, "prod.backup", "chunk.darc"), now)

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeDoctorFakeDoltWithBackupRemotes(t, binDir, "prod")

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, doctorBackupStaleEnv)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("unexpected doctor output:\n%s", out)
	}
	// No log means the doctor sent no advisory at all, which is how the fresh
	// chunk hides prod's stale manifest; let the assertion report it.
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read gc log: %v", err)
	}
	if !strings.Contains(string(gcLog), "prod backup is 2h old") {
		t.Fatalf("fallback scan dated prod by its fresh chunk instead of its stale manifest, log:\n%s", gcLog)
	}
	if strings.Contains(string(gcLog), "prod backup missing") {
		t.Fatalf("fallback scan found no backup for prod.backup/, log:\n%s", gcLog)
	}
}

func TestDoctorScriptUsesServerMaxConnections(t *testing.T) {
	for _, tc := range []struct {
		name      string
		extraEnv  []string
		want      string
		wantQuery bool
	}{
		{
			name:      "server value",
			extraEnv:  []string{"GC_FAKE_MAX_CONNECTIONS=512", "GC_FAKE_CONN_COUNT=220"},
			want:      "conns: 220/512",
			wantQuery: true,
		},
		{
			name:      "explicit override",
			extraEnv:  []string{"GC_DOCTOR_CONN_MAX=100", "GC_FAKE_MAX_CONNECTIONS=512", "GC_FAKE_CONN_COUNT=70"},
			want:      "conns: 70/100",
			wantQuery: false,
		},
		{
			name:      "malformed server value fallback",
			extraEnv:  []string{"GC_FAKE_MAX_CONNECTIONS=not-a-number", "GC_FAKE_CONN_COUNT=220"},
			want:      "conns: 220/256",
			wantQuery: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			dataDir := filepath.Join(cityPath, "dolt-data")
			if err := os.MkdirAll(dataDir, 0o755); err != nil {
				t.Fatalf("mkdir data dir: %v", err)
			}

			binDir := t.TempDir()
			queryLogPath := filepath.Join(binDir, "dolt-queries.log")
			writeDogFakeGC(t, binDir)
			writeExecutable(t, filepath.Join(binDir, "dolt"), fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
printf '%%s\n' "$*" >> %s
case "$*" in
  *"SELECT active_branch()"*)
    printf 'active_branch()\nmain\n'
    exit 0
    ;;
  *"SELECT @@GLOBAL.max_connections"*)
    printf '@@GLOBAL.max_connections\n%%s\n' "${GC_FAKE_MAX_CONNECTIONS:-512}"
    exit 0
    ;;
  *"COUNT(*) FROM information_schema.PROCESSLIST"*)
    printf 'COUNT(*)\n%%s\n' "${GC_FAKE_CONN_COUNT:-1}"
    exit 0
    ;;
  *"SHOW DATABASES"*)
    printf 'Database\n'
    exit 0
    ;;
esac
exit 0
`, shellQuote(queryLogPath)))

			out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, tc.extraEnv...)
			if !strings.Contains(out, tc.want) {
				t.Fatalf("doctor summary mismatch: want %q, output:\n%s", tc.want, out)
			}
			queryLog, err := os.ReadFile(queryLogPath)
			if err != nil {
				t.Fatalf("read fake dolt query log: %v", err)
			}
			hasQuery := strings.Contains(string(queryLog), "SELECT @@GLOBAL.max_connections")
			if hasQuery != tc.wantQuery {
				t.Fatalf("max_connections query presence = %v, want %v, log:\n%s", hasQuery, tc.wantQuery, queryLog)
			}
		})
	}
}

// TestDoctorScriptAdvisoryMailUsesGenericEscalation asserts the latency-WARN
// advisory path goes through the generic escalation recipient.
func TestDoctorScriptAdvisoryMailUsesGenericEscalation(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeExecutable(t, filepath.Join(binDir, "dolt"), `#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  *"SELECT active_branch()"*)
    printf 'active_branch()\nmain\n'
    exit 0
    ;;
  *"COUNT(*) FROM information_schema.PROCESSLIST"*)
    printf 'COUNT(*)\n1\n'
    exit 0
    ;;
  *"SHOW DATABASES"*)
    printf 'Database\n'
    exit 0
    ;;
esac
exit 0
`)

	// LATENCY_WARN_S=0 makes the latency check fire on every run because
	// PROBE_END - PROBE_START >= 0 always. That guarantees the advisory
	// mail path executes regardless of probe duration.
	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, "GC_DOCTOR_LATENCY_WARN_S=0")
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("doctor should report server ok when probe succeeds, output:\n%s", out)
	}
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	if !strings.Contains(string(gcLog), "Dolt health advisory") {
		t.Fatalf("advisory mail did not fire; latency-WARN should have triggered, log:\n%s", gcLog)
	}
	if !strings.Contains(string(gcLog), "mail send human -s Dolt health advisory [MEDIUM]") {
		t.Fatalf("advisory escalation must use the generic default recipient, log:\n%s", gcLog)
	}
}

// writeDogHealthyFakeDolt writes a fake dolt whose probes all succeed with
// no-warning values: probe ok, one connection, no databases (so no orphans and
// no backup-eligible DBs).
func writeDogHealthyFakeDolt(t *testing.T, binDir string) {
	t.Helper()
	writeExecutable(t, filepath.Join(binDir, "dolt"), `#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  *"SELECT active_branch()"*)
    printf 'active_branch()\nmain\n'
    exit 0
    ;;
  *"COUNT(*) FROM information_schema.PROCESSLIST"*)
    printf 'COUNT(*)\n1\n'
    exit 0
    ;;
  *"SHOW DATABASES"*)
    printf 'Database\n'
    exit 0
    ;;
esac
exit 0
`)
}

// readDogGCLog returns the fake-gc invocation log, or "" when the script never
// invoked gc at all (the log file is only created on first invocation).
func readDogGCLog(t *testing.T, gcLogPath string) string {
	t.Helper()
	data, err := os.ReadFile(gcLogPath)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("read gc log: %v", err)
	}
	return string(data)
}

const dogAdvisorySweepInvocation = "mail archive --to human --subject-prefix Dolt health advisory --limit 100"

// TestDoctorScriptAdvisorySweepPrecedesFreshSend asserts that a fresh advisory
// send is preceded by a superseded-advisory sweep, so the mailbox converges to
// one standing advisory bead (and any pre-dedup backlog is archived) the
// moment a new snapshot lands.
func TestDoctorScriptAdvisorySweepPrecedesFreshSend(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeDogHealthyFakeDolt(t, binDir)

	// LATENCY_WARN_S=0 forces the advisory path on every run.
	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir, "GC_DOCTOR_LATENCY_WARN_S=0")
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("doctor should report server ok when probe succeeds, output:\n%s", out)
	}
	gcLog := readDogGCLog(t, gcLogPath)
	sweepAt := strings.Index(gcLog, dogAdvisorySweepInvocation)
	sendAt := strings.Index(gcLog, "mail send human -s Dolt health advisory [MEDIUM]")
	if sweepAt < 0 {
		t.Fatalf("advisory send did not sweep superseded advisories, log:\n%s", gcLog)
	}
	if sendAt < 0 {
		t.Fatalf("advisory mail did not fire; latency-WARN should have triggered, log:\n%s", gcLog)
	}
	if sweepAt > sendAt {
		t.Fatalf("sweep must precede the fresh send (or it would archive the new advisory), log:\n%s", gcLog)
	}
}

// TestDoctorScriptHealthySweepsRecordedAdvisory asserts the healthy transition
// archives the standing advisory recorded by an earlier tick and clears the
// dedup state so a future condition re-alerts.
func TestDoctorScriptHealthySweepsRecordedAdvisory(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeDogHealthyFakeDolt(t, binDir)

	statePath := filepath.Join(t.TempDir(), "doctor-advisory-state")
	if err := os.WriteFile(statePath, []byte("latency \n"), 0o600); err != nil {
		t.Fatalf("seed advisory state: %v", err)
	}

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir,
		"GC_DOCTOR_ADVISORY_STATE_FILE="+statePath)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("doctor should report server ok when probe succeeds, output:\n%s", out)
	}
	gcLog := readDogGCLog(t, gcLogPath)
	if !strings.Contains(gcLog, dogAdvisorySweepInvocation) {
		t.Fatalf("healthy transition with a recorded advisory must sweep it, log:\n%s", gcLog)
	}
	if strings.Contains(gcLog, "mail send") {
		t.Fatalf("healthy run must not send mail, log:\n%s", gcLog)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("healthy run must clear the advisory state file, stat err = %v", err)
	}
}

// TestDoctorScriptSteadyHealthySkipsSweep asserts a healthy tick with no
// recorded advisory (the steady state) makes no gc calls at all — the sweep
// only fires on the advisory->healthy transition.
func TestDoctorScriptSteadyHealthySkipsSweep(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeDogHealthyFakeDolt(t, binDir)

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("doctor should report server ok when probe succeeds, output:\n%s", out)
	}
	if gcLog := readDogGCLog(t, gcLogPath); strings.Contains(gcLog, "mail archive") {
		t.Fatalf("steady healthy tick must not invoke the sweep, log:\n%s", gcLog)
	}
}

// TestDoctorScriptSuppressedTickSkipsSweepAndSend asserts a tick whose
// condition set matches the recorded signature (the #3409 dedup suppression)
// neither re-sends nor re-sweeps — the standing advisory bead stays put.
func TestDoctorScriptSuppressedTickSkipsSweepAndSend(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	writeDogHealthyFakeDolt(t, binDir)

	statePath := filepath.Join(t.TempDir(), "doctor-advisory-state")
	// "latency " (trailing space) is the exact signature a latency-only warning
	// run records; seeding it makes the LATENCY_WARN_S=0 run below a suppressed
	// repeat tick.
	if err := os.WriteFile(statePath, []byte("latency \n"), 0o600); err != nil {
		t.Fatalf("seed advisory state: %v", err)
	}

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir,
		"GC_DOCTOR_LATENCY_WARN_S=0",
		"GC_DOCTOR_ADVISORY_STATE_FILE="+statePath)
	if !strings.Contains(out, "server: ok") {
		t.Fatalf("doctor should report server ok when probe succeeds, output:\n%s", out)
	}
	gcLog := readDogGCLog(t, gcLogPath)
	if strings.Contains(gcLog, "mail archive") || strings.Contains(gcLog, "mail send") {
		t.Fatalf("suppressed tick must neither sweep nor send, log:\n%s", gcLog)
	}
}

// TestDoctorScriptUnreachableEscalationUsesGenericEscalation asserts the
// server-unreachable path goes through the generic escalation recipient.
func TestDoctorScriptUnreachableEscalationUsesGenericEscalation(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}

	binDir := t.TempDir()
	gcLogPath := writeDogFakeGC(t, binDir)
	// Fake dolt fails the active_branch() probe, which forces the script
	// down the unreachable-server ESCALATION branch.
	writeExecutable(t, filepath.Join(binDir, "dolt"), `#!/usr/bin/env bash
exit 1
`)

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir)
	if !strings.Contains(out, "server unreachable") {
		t.Fatalf("doctor should report server unreachable when probe fails, output:\n%s", out)
	}
	gcLog, err := os.ReadFile(gcLogPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	if !strings.Contains(string(gcLog), "ESCALATION: Dolt server unreachable") {
		t.Fatalf("unreachable escalation mail did not fire, log:\n%s", gcLog)
	}
	if !strings.Contains(string(gcLog), "mail send human -s ESCALATION: Dolt server unreachable") {
		t.Fatalf("unreachable escalation must use the generic default recipient, log:\n%s", gcLog)
	}
}

func TestDoctorScriptUnreachableEscalationReportsMailFailure(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "dolt-data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data dir: %v", err)
	}

	binDir := t.TempDir()
	writeExecutable(t, filepath.Join(binDir, "gc"), `#!/usr/bin/env bash
if [ "$1" = "mail" ]; then
  echo 'mail dead' >&2
  exit 1
fi
exit 0
`)
	writeExecutable(t, filepath.Join(binDir, "dolt"), `#!/usr/bin/env bash
exit 1
`)

	out := runDogScript(t, "mol-dog-doctor.sh", binDir, cityPath, dataDir)
	if !strings.Contains(out, "doctor: escalation failed: mail dead") {
		t.Fatalf("doctor should surface escalation failure, output:\n%s", out)
	}
	if !strings.Contains(out, "server unreachable on port 3307 (escalation failed)") {
		t.Fatalf("doctor should not claim escalation success after escalation failure, output:\n%s", out)
	}
	if strings.Contains(out, "server unreachable on port 3307 (escalated)") {
		t.Fatalf("doctor claimed escalation success after escalation failure, output:\n%s", out)
	}
}

// A concurrent DELETE proven via HEAD movement produces a row-count decrease
// plus table-value-hash change. The new verify_counts_saw_decrease_hash_drift
// flag ensures these are NOT classified as same-count hash drift, so the
// writer-race defer path fires: exit 0, no quarantine, pending-GC marker written.
func TestCompactScriptDefersWhenWriterDeletesRows(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "row_count_decreases_with_writer_race", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("concurrent-DELETE defer must exit 0 (skip, not failure): %v\n%s", err, out)
	}
	if !strings.Contains(out, "row-count decrease is concurrent-writer DELETE, not corruption") {
		t.Fatalf("output missing concurrent-DELETE defer message:\n%s", out)
	}
	if !strings.Contains(out, "deferring, will retry next run") {
		t.Fatalf("output missing defer confirmation:\n%s", out)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(quarantine); !os.IsNotExist(statErr) {
		t.Fatalf("concurrent-DELETE defer must NOT write a quarantine marker; stat=%v", statErr)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if reason := compactMarkerValue(t, pendingGC, "reason"); reason != "writer race during flatten deferred full GC" {
		t.Fatalf("concurrent-DELETE defer should record pending-GC retry marker, got reason %q", reason)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("concurrent-DELETE defer must skip GC this run:\n%s", string(data))
	}
}

// A concurrent UPDATE during the flatten window changes a committed table's
// value hash while leaving its row count unchanged — the net-zero-row-count
// churn that dominates the busiest db's workload (ephemeral wisp pour/burn and
// bead/mail row updates). With a HEAD-proven concurrent writer this is benign
// writer data, not corruption, and must defer-and-retry rather than quarantine.
// The stable-HEAD control for the same signature is
// TestCompactScriptQuarantinesSameRowCountWriterBeforeFullGC.
func TestCompactScriptDefersWhenWriterCommitsCausingSameCountHashDrift(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "same_count_hash_drift_with_writer_race", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("concurrent-UPDATE same-count defer must exit 0 (skip, not failure): %v\n%s", err, out)
	}
	if !strings.Contains(out, "same-count table value hash drift proven additive-only via DOLT_DIFF") {
		t.Fatalf("output missing concurrent-UPDATE same-count defer message:\n%s", out)
	}
	if !strings.Contains(out, "deferring, will retry next run") {
		t.Fatalf("output missing defer confirmation:\n%s", out)
	}
	quarantine := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, statErr := os.Stat(quarantine); !os.IsNotExist(statErr) {
		t.Fatalf("concurrent-UPDATE same-count defer must NOT write a quarantine marker; stat=%v", statErr)
	}
	pendingGC := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", "beads")
	if reason := compactMarkerValue(t, pendingGC, "reason"); reason != "writer race during flatten deferred full GC" {
		t.Fatalf("concurrent-UPDATE same-count defer should record pending-GC retry marker, got reason %q", reason)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("concurrent-UPDATE same-count defer must skip GC this run:\n%s", string(data))
	}
}

// Control: a row-count decrease with a STABLE HEAD (no proven concurrent writer)
// must still quarantine. This guards the defer gate so it cannot fire on
// unexplained data loss.
func TestCompactScriptStillQuarantinesRowDecreaseWithStableHead(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	// row_count_decreases_with_hash_change: count drops + hash changes, HEAD stays
	// at compactcommit (no writer proven) — should quarantine, not defer.
	out, err := fixture.run(t, "row_count_decreases_with_hash_change", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("stable-HEAD row-decrease must remain a blocking failure:\n%s", out)
	}
	if strings.Contains(out, "writer race detected") {
		t.Fatalf("stable HEAD must not be misclassified as a writer race:\n%s", out)
	}
	if !strings.Contains(out, "post-flatten INTEGRITY check failed") {
		t.Fatalf("stable-HEAD row-decrease should escalate as an integrity failure:\n%s", out)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-quarantine", "beads")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("stable-HEAD row-decrease must write quarantine marker: %v", err)
	}
	data, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil {
		t.Fatalf("read dolt log: %v", readErr)
	}
	if strings.Contains(string(data), "DOLT_GC") {
		t.Fatalf("stable-HEAD row-decrease must block full GC:\n%s", string(data))
	}
}

// --skip-fetch opt-out (issue #2361): CALL DOLT_FETCH against an
// uncredentialed git+https remote crashes the managed dolt sql-server, which
// the shell cannot catch across the process boundary and which cascades to
// every remaining database. The only robust prevention is a declarative
// opt-out that bypasses the fetch entirely for known-uncredentialed databases.
// These tests assert the ABSENCE of the fetch (not just a green run), exercise
// both the flag and env forms, the per-db allowlist, the deferred-push
// contract, and invalid-value validation.

func TestCompactScriptSkipFetchFlagBypassesFetch(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		extraEnv []string
	}{
		{name: "flag", args: []string{"--skip-fetch"}},
		{name: "env", extraEnv: []string{"GC_DOLT_COMPACT_SKIP_FETCH=1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			env := append([]string{"GC_DOLT_COMPACT_ALLOW_FEDERATED=1", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500"}, tc.extraEnv...)
			out, err := fixture.runWithArgs(t, "remote_success", tc.args, env...)
			if err != nil {
				t.Fatalf("skip-fetch compact should succeed from local source of truth: %v\n%s", err, out)
			}
			if !strings.Contains(out, "skip-fetch set") {
				t.Fatalf("output should announce skip-fetch:\n%s", out)
			}
			data, err := os.ReadFile(fixture.doltLog)
			if err != nil {
				t.Fatalf("read dolt log: %v", err)
			}
			log := string(data)
			if strings.Contains(log, "DOLT_FETCH") {
				t.Fatalf("skip-fetch must bypass the fetch at every call site:\n%s", log)
			}
			for _, want := range []string{"DOLT_RESET", "DOLT_COMMIT", "DOLT_GC"} {
				if !strings.Contains(log, want) {
					t.Fatalf("skip-fetch must not block local compaction; missing %s:\n%s", want, log)
				}
			}
		})
	}
}

func TestCompactScriptSkipFetchPerDBList(t *testing.T) {
	// db "beads" is the sole database compacted in remote_success mode, so a
	// list naming it skips the fetch while a list that omits it does not. This
	// discriminates listed vs non-listed, not merely "green when listed".
	t.Run("listed_db_skips_fetch", func(t *testing.T) {
		fixture := newCompactScriptFixture(t)
		out, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1",
			"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
			"GC_DOLT_COMPACT_SKIP_FETCH_DBS=beads")
		if err != nil {
			t.Fatalf("listed-db skip-fetch compact should succeed: %v\n%s", err, out)
		}
		data, err := os.ReadFile(fixture.doltLog)
		if err != nil {
			t.Fatalf("read dolt log: %v", err)
		}
		if strings.Contains(string(data), "DOLT_FETCH") {
			t.Fatalf("db in skip-fetch list must bypass the fetch:\n%s", data)
		}
	})
	t.Run("unlisted_db_fetches", func(t *testing.T) {
		fixture := newCompactScriptFixture(t)
		out, err := fixture.run(t, "remote_success", "GC_DOLT_COMPACT_ALLOW_FEDERATED=1",
			"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
			"GC_DOLT_COMPACT_SKIP_FETCH_DBS=otherdb")
		if err != nil {
			t.Fatalf("unlisted-db compact should succeed: %v\n%s", err, out)
		}
		data, err := os.ReadFile(fixture.doltLog)
		if err != nil {
			t.Fatalf("read dolt log: %v", err)
		}
		if !strings.Contains(string(data), "CALL DOLT_FETCH('origin')") {
			t.Fatalf("db absent from skip-fetch list must still fetch:\n%s", data)
		}
	})
}

func TestCompactScriptSkipFetchDefersPush(t *testing.T) {
	// Skipping the fetch means we cannot verify the remote contract, so the
	// post-compaction push is deferred via a pending-push marker rather than
	// force-pushed blind — remote sync resumes once credentials are wired.
	fixture := newCompactScriptFixture(t)
	out, err := fixture.runWithArgs(t, "remote_success", []string{"--skip-fetch"}, "GC_DOLT_COMPACT_ALLOW_FEDERATED=1",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("skip-fetch compact should succeed: %v\n%s", err, out)
	}
	data, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	log := string(data)
	if strings.Contains(log, "DOLT_FETCH") {
		t.Fatalf("skip-fetch must bypass fetch at the pre-push site too:\n%s", log)
	}
	if strings.Contains(log, "DOLT_PUSH") {
		t.Fatalf("skip-fetch must defer the push, not force-push blind:\n%s", log)
	}
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-push", "beads")
	markerData, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("skip-fetch should write a pending-push marker instead of pushing: %v", err)
	}
	if !strings.Contains(string(markerData), "remote=origin") {
		t.Fatalf("pending-push marker should record the deferred remote:\n%s", markerData)
	}
}

func TestCompactScriptSkipFetchRejectsInvalidValue(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success",
		"GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		"GC_DOLT_COMPACT_SKIP_FETCH=bogus")
	if err == nil {
		t.Fatalf("skip-fetch must reject invalid value:\n%s", out)
	}
	if !strings.Contains(out, "invalid GC_DOLT_COMPACT_SKIP_FETCH=bogus") {
		t.Fatalf("skip-fetch output missing invalid-value diagnostic:\n%s", out)
	}
	// Invalid env exits during validation, before any dolt query, so the fake
	// dolt log may not exist. Tolerate that and assert only on presence.
	if logData, err := os.ReadFile(fixture.doltLog); err == nil {
		if strings.Contains(string(logData), "DOLT_GC") {
			t.Fatalf("invalid skip-fetch value must exit before any DOLT_GC call:\n%s", logData)
		}
	}
}

func writeBSDLikeGrep(t *testing.T, binDir string) {
	t.Helper()
	realGrep, err := exec.LookPath("grep")
	if err != nil {
		t.Fatalf("find grep: %v", err)
	}
	writeExecutable(t, filepath.Join(binDir, "grep"), fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
bre_alternation='\|'
if [ "$#" -ge 2 ] && { [ "$1" = "-vi" ] || [ "$1" = "-i" ]; } && [[ "$2" == *"$bre_alternation"* ]]; then
  if [ "$1" = "-vi" ]; then
    shift 2
    cat "$@"
    exit 0
  fi
  exit 1
fi
exec %s "$@"
`, shellQuote(realGrep)))
}

// writeCompactPendingGCMarker leaves the pending-GC marker a flatten whose
// full GC failed would leave for db, and returns its path.
func writeCompactPendingGCMarker(t *testing.T, fixture compactScriptFixture, db string) string {
	t.Helper()
	marker := filepath.Join(fixture.cityPath, ".gc", "runtime", "packs", "dolt", "compact-pending-gc", db)
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		t.Fatalf("mkdir pending-GC marker directory: %v", err)
	}
	if err := os.WriteFile(marker, []byte("db="+db+"\nreason=flatten succeeded but full GC failed\n"), 0o600); err != nil {
		t.Fatalf("write pending-GC marker: %v", err)
	}
	return marker
}

// newCompactOutcomeFile creates the empty per-run outcome file the order
// runner hands an exec order, and returns the env entry that names it.
func newCompactOutcomeFile(t *testing.T) (path, env string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "outcome.json")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("create outcome file: %v", err)
	}
	return path, orders.ExecOutcomeFileEnv + "=" + path
}

// readCompactOutcome decodes the run's declaration with the order runner's
// strict decoder; ok is false when the run declared nothing.
func readCompactOutcome(t *testing.T, path string) (outcome orders.ExecOutcome, ok bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read outcome file: %v", err)
	}
	outcome, ok, err = orders.DecodeExecOutcome(data)
	if err != nil {
		t.Fatalf("outcome file is not a valid declaration: %v\n%s", err, data)
	}
	return outcome, ok
}

// assertCompactDiskHoldOutcome requires a df_critical run to declare wantKind
// with the disk-floor reason and exactly wantScopes held.
func assertCompactDiskHoldOutcome(t *testing.T, path string, wantKind orders.ExecOutcomeKind, wantScopes ...orders.ExecOutcomeScope) {
	t.Helper()
	outcome, ok := readCompactOutcome(t, path)
	if !ok {
		t.Fatal("critical-disk hold wrote no order outcome declaration")
	}
	if outcome.Outcome != wantKind {
		t.Fatalf("outcome = %q, want %q: %+v", outcome.Outcome, wantKind, outcome)
	}
	const wantReason = "free disk below GC_DOLT_COMPACT_MIN_FREE_BYTES: free_bytes=1073741824 floor=5368709120"
	if outcome.Reason != wantReason {
		t.Fatalf("outcome reason = %q, want %q", outcome.Reason, wantReason)
	}
	if !slices.Equal(outcome.Scopes, wantScopes) {
		t.Fatalf("outcome scopes = %+v, want %+v", outcome.Scopes, wantScopes)
	}
}

func assertNoCompactOutcome(t *testing.T, path string) {
	t.Helper()
	if outcome, ok := readCompactOutcome(t, path); ok {
		t.Fatalf("run that held nothing declared an outcome: %+v", outcome)
	}
}

func TestCompactScriptDiskPreflightSufficientProceedsNormally(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	outcomeFile, outcomeEnv := newCompactOutcomeFile(t)
	out, err := fixture.run(t, "success", outcomeEnv)
	if err != nil {
		t.Fatalf("compact exited with error on sufficient disk: %v\nout=%s", err, out)
	}
	if strings.Contains(out, "disk CRITICAL") || strings.Contains(out, "pre-flight probe failed") {
		t.Fatalf("unexpected disk preflight output on sufficient disk:\n%s", out)
	}
	assertNoCompactOutcome(t, outcomeFile)
}

func TestCompactScriptDiskPreflightCriticalExitsZero(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	outcomeFile, outcomeEnv := newCompactOutcomeFile(t)
	out, err := fixture.run(t, "success", "GC_FAKE_DF_MODE=df_critical", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500", outcomeEnv)
	if err != nil {
		t.Fatalf("compact should exit 0 on critical disk: %v\nout=%s", err, out)
	}
	for _, want := range []string{"disk CRITICAL", "free_bytes=", "floor=", fixture.dataDir} {
		if !strings.Contains(out, want) {
			t.Fatalf("critical output missing %q:\n%s", want, out)
		}
	}
	logData, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("read dolt log: %v", readErr)
	}
	if strings.Contains(string(logData), "DOLT_RESET") || strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("critical disk must skip flatten and GC:\n%s", logData)
	}
	assertCompactDiskHoldOutcome(t, outcomeFile, orders.ExecOutcomeSkipped,
		orders.ExecOutcomeScope{Scope: "beads", Reason: "compaction held below the disk floor"})
}

func TestCompactScriptDiskPreflightOutcomeWriteFailureFailsRun(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	outcomeFile := filepath.Join(t.TempDir(), "missing", "outcome.json")
	out, err := fixture.run(t, "success", "GC_FAKE_DF_MODE=df_critical", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500",
		orders.ExecOutcomeFileEnv+"="+outcomeFile)
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("an unwritable outcome file must fail the run rather than hide the hold: got err=%v\nout=%s", err, out)
	}
	if !strings.Contains(out, "unable to write order outcome declaration") {
		t.Fatalf("expected outcome write failure output:\n%s", out)
	}
}

func TestCompactScriptDiskPreflightDoesNotBlockReclaimModes(t *testing.T) {
	tests := []struct {
		name string
		args []string
		env  []string
	}{
		{name: "gc-only", args: []string{"--gc-only"}},
		{name: "bare-gc", env: []string{"GC_DOLT_COMPACT_BARE_GC=1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			env := append([]string{"GC_FAKE_DF_MODE=df_critical"}, tt.env...)
			out, err := fixture.runWithArgs(t, "success", tt.args, env...)
			if err != nil {
				t.Fatalf("reclaim mode failed under low disk: %v\nout=%s", err, out)
			}
			if strings.Contains(out, "disk CRITICAL") {
				t.Fatalf("reclaim mode was blocked by disk preflight:\n%s", out)
			}
			logData, err := os.ReadFile(fixture.doltLog)
			if err != nil {
				t.Fatalf("read dolt log: %v", err)
			}
			if !strings.Contains(string(logData), "DOLT_GC") {
				t.Fatalf("reclaim mode did not issue DOLT_GC:\n%s", logData)
			}
		})
	}
}

func TestCompactScriptDiskPreflightAllowsScheduledSharedHistoryGC(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	outcomeFile, outcomeEnv := newCompactOutcomeFile(t)
	out, err := fixture.run(t, "remote_success", "GC_FAKE_DF_MODE=df_critical", outcomeEnv)
	if err != nil {
		t.Fatalf("shared-history GC failed under low disk: %v\nout=%s", err, out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if !strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("shared-history path did not issue DOLT_GC:\n%s", logData)
	}
	if strings.Contains(string(logData), "DOLT_RESET") {
		t.Fatalf("shared-history path must not flatten under low disk:\n%s", logData)
	}
	assertNoCompactOutcome(t, outcomeFile)
}

func TestCompactScriptDiskPreflightHoldsSharedHistoryPendingGCWithoutSelection(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "scheduled run", args: nil},
		{name: "multiple databases", args: []string{"--only-db", "beads", "--only-db", "zed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			marker := writeCompactPendingGCMarker(t, fixture, "beads")
			outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

			out, err := fixture.runWithArgs(t, "remote_success", tt.args, "GC_FAKE_DF_MODE=df_critical", outcomeEnv)
			if err != nil {
				t.Fatalf("unselected shared-history pending GC should stop safely: %v\nout=%s", err, out)
			}
			if !strings.Contains(out, "skipping full GC under critical disk") {
				t.Fatalf("shared-history pending GC did not report the critical-disk hold:\n%s", out)
			}
			logData, readErr := os.ReadFile(fixture.doltLog)
			if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
				t.Fatalf("read dolt log: %v", readErr)
			}
			if strings.Contains(string(logData), "DOLT_GC('--full'") || strings.Contains(string(logData), "DOLT_RESET") {
				t.Fatalf("unselected shared-history pending GC must not run full GC or flatten:\n%s", logData)
			}
			if !strings.Contains(string(logData), "db=beads query=CALL DOLT_GC('--archive-level=0')") {
				t.Fatalf("held shared-history database must still get its working-set GC:\n%s", logData)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("pending-GC marker must survive a held run: %v", err)
			}
			assertCompactDiskHoldOutcome(t, outcomeFile, orders.ExecOutcomePartial,
				orders.ExecOutcomeScope{Scope: "beads", Reason: "pending-GC full GC held below the disk floor, working-set GC only"})
		})
	}
}

func TestCompactScriptDiskPreflightAllowsSelectedSharedHistoryPendingGCRecovery(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	marker := writeCompactPendingGCMarker(t, fixture, "beads")
	outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

	out, err := fixture.runWithArgs(t, "remote_success", []string{"--only-db", "beads"}, "GC_FAKE_DF_MODE=df_critical", outcomeEnv)
	if err != nil {
		t.Fatalf("selected shared-history pending-GC recovery failed under low disk: %v\nout=%s", err, out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if !strings.Contains(string(logData), "DOLT_GC('--full', '--archive-level=0')") {
		t.Fatalf("selected shared-history pending-GC recovery did not run full GC:\n%s", logData)
	}
	if strings.Contains(string(logData), "DOLT_RESET") {
		t.Fatalf("shared-history recovery must not flatten:\n%s", logData)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("successful shared-history pending-GC recovery did not clear marker: %v", err)
	}
	assertNoCompactOutcome(t, outcomeFile)
}

func TestCompactScriptDiskPreflightParsesSpacedFilesystemNames(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_FAKE_DF_MODE=df_critical_spaced_names", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("critical disk with spaced filesystem names should skip safely: %v\nout=%s", err, out)
	}
	if !strings.Contains(out, "disk CRITICAL: free_bytes=1073741824 ") {
		t.Fatalf("spaced filesystem name was not parsed as critical disk:\n%s", out)
	}
	logData, readErr := os.ReadFile(fixture.doltLog)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("read dolt log: %v", readErr)
	}
	if strings.Contains(string(logData), "DOLT_RESET") || strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("spaced filesystem name must not bypass the disk guard:\n%s", logData)
	}
}

func TestCompactScriptDiskPreflightAmbiguousOutputExitsOne(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_FAKE_DF_MODE=df_ambiguous")
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("df output without a capacity column should exit 1: got err=%v\nout=%s", err, out)
	}
	if !strings.Contains(out, "disk pre-flight probe failed") {
		t.Fatalf("expected disk pre-flight failure output:\n%s", out)
	}
}

func TestCompactScriptDiskPreflightOvercommittedFilesystemIsCritical(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	marker := writeCompactPendingGCMarker(t, fixture, "beads")

	out, err := fixture.runWithArgs(t, "success", []string{"--only-db", "beads"}, "GC_FAKE_DF_MODE=df_overcommitted")
	if err != nil {
		t.Fatalf("negative available space should be critical, not a probe failure: %v\nout=%s", err, out)
	}
	if !strings.Contains(out, "disk CRITICAL: free_bytes=0 ") {
		t.Fatalf("negative available space was not reported as zero free bytes:\n%s", out)
	}
	if !strings.Contains(out, "retrying DOLT_GC --full") {
		t.Fatalf("pending-GC recovery did not run on an overcommitted filesystem:\n%s", out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("successful pending-GC recovery did not clear marker: %v", err)
	}
}

func TestCompactScriptDiskPreflightAllowsOnlySelectedPendingGCRecovery(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "single flag", args: []string{"--only-db", "beads"}},
		{name: "repeated flag", args: []string{"--only-db", "beads", "--only-db", "beads"}},
		{name: "repeated mixed flag forms", args: []string{"--only-db=beads", "--only-db", "beads"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			marker := writeCompactPendingGCMarker(t, fixture, "beads")
			outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

			out, err := fixture.runWithArgs(t, "success", tt.args, "GC_FAKE_DF_MODE=df_critical", outcomeEnv)
			if err != nil {
				t.Fatalf("pending-GC recovery failed under low disk: %v\nout=%s", err, out)
			}
			if !strings.Contains(out, "proceeding with recovery only under critical disk") || !strings.Contains(out, "retrying DOLT_GC --full") {
				t.Fatalf("pending-GC recovery did not execute:\n%s", out)
			}
			logData, err := os.ReadFile(fixture.doltLog)
			if err != nil {
				t.Fatalf("read dolt log: %v", err)
			}
			if !strings.Contains(string(logData), "DOLT_GC('--full', '--archive-level=0')") {
				t.Fatalf("pending-GC recovery did not issue DOLT_GC --full:\n%s", logData)
			}
			if strings.Contains(string(logData), "DOLT_RESET") {
				t.Fatalf("low-disk recovery must not start a new flatten:\n%s", logData)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("successful pending-GC recovery did not clear marker: %v", err)
			}
			assertNoCompactOutcome(t, outcomeFile)
		})
	}
}

func TestCompactScriptDiskPreflightOnlyDBsEnvDoesNotGrantPendingGCRecovery(t *testing.T) {
	tests := []struct {
		name        string
		mode        string
		args        []string
		wantKind    orders.ExecOutcomeKind
		wantReason  string
		wantWorkSet bool
	}{
		{
			name:       "local database",
			mode:       "success",
			wantKind:   orders.ExecOutcomeSkipped,
			wantReason: "pending-GC full GC held below the disk floor",
		},
		{
			name:       "env scope repeated by flag",
			mode:       "success",
			args:       []string{"--only-db", "beads"},
			wantKind:   orders.ExecOutcomeSkipped,
			wantReason: "pending-GC full GC held below the disk floor",
		},
		{
			name:        "remote-backed database",
			mode:        "remote_success",
			wantKind:    orders.ExecOutcomePartial,
			wantReason:  "pending-GC full GC held below the disk floor, working-set GC only",
			wantWorkSet: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			marker := writeCompactPendingGCMarker(t, fixture, "beads")
			outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

			out, err := fixture.runWithArgs(t, tt.mode, tt.args,
				"GC_FAKE_DF_MODE=df_critical", "GC_DOLT_COMPACT_ONLY_DBS=beads", outcomeEnv)
			if err != nil {
				t.Fatalf("env-scoped run should hold pending-GC recovery safely: %v\nout=%s", err, out)
			}
			for _, want := range []string{
				"GC_DOLT_COMPACT_ONLY_DBS does not grant recovery under critical disk; run gc dolt compact --only-db beads without it set",
				"select it alone with --only-db beads to recover",
			} {
				if !strings.Contains(out, want) {
					t.Fatalf("env-scoped hold output missing %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "proceeding with recovery only") {
				t.Fatalf("env scope must not grant pending-GC recovery:\n%s", out)
			}
			logData, readErr := os.ReadFile(fixture.doltLog)
			if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
				t.Fatalf("read dolt log: %v", readErr)
			}
			if strings.Contains(string(logData), "DOLT_GC('--full'") || strings.Contains(string(logData), "DOLT_RESET") {
				t.Fatalf("env scope must not run full GC or flatten under critical disk:\n%s", logData)
			}
			if got := strings.Contains(string(logData), "db=beads query=CALL DOLT_GC('--archive-level=0')"); got != tt.wantWorkSet {
				t.Fatalf("working-set GC issued = %v, want %v:\n%s", got, tt.wantWorkSet, logData)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("pending-GC marker must survive a held run: %v", err)
			}
			assertCompactDiskHoldOutcome(t, outcomeFile, tt.wantKind,
				orders.ExecOutcomeScope{Scope: "beads", Reason: tt.wantReason})
		})
	}
}

func TestCompactScriptDiskPreflightRejectsMismatchedPendingGCRecovery(t *testing.T) {
	tests := []struct {
		name       string
		markerName string
		args       []string
		wantScopes []orders.ExecOutcomeScope
	}{
		{
			name:       "different database",
			markerName: "zed",
			args:       []string{"--only-db", "beads"},
			wantScopes: []orders.ExecOutcomeScope{
				{Scope: "beads", Reason: "compaction held below the disk floor"},
			},
		},
		{
			name:       "multiple databases",
			markerName: "beads",
			args:       []string{"--only-db", "beads", "--only-db", "zed"},
			wantScopes: []orders.ExecOutcomeScope{
				{Scope: "beads", Reason: "pending-GC full GC held below the disk floor"},
				{Scope: "zed", Reason: "compaction held below the disk floor"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			writeCompactPendingGCMarker(t, fixture, tt.markerName)
			outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

			out, err := fixture.runWithArgs(t, "success", tt.args, "GC_FAKE_DF_MODE=df_critical", outcomeEnv)
			if err != nil {
				t.Fatalf("mismatched recovery selection should stop safely: %v\nout=%s", err, out)
			}
			logData, readErr := os.ReadFile(fixture.doltLog)
			if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
				t.Fatalf("read dolt log: %v", readErr)
			}
			if strings.Contains(string(logData), "DOLT_RESET") || strings.Contains(string(logData), "DOLT_GC") {
				t.Fatalf("mismatched recovery selection must not start work:\n%s", logData)
			}
			assertCompactDiskHoldOutcome(t, outcomeFile, orders.ExecOutcomeSkipped, tt.wantScopes...)
		})
	}
}

func TestCompactScriptDiskPreflightDoesNotFlattenAfterPendingGCMarkerDisappears(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("setup run should create a quarantine marker:\n%s", firstOut)
	}
	if err := os.Truncate(fixture.doltLog, 0); err != nil {
		t.Fatalf("truncate dolt log after setup: %v", err)
	}
	for path, value := range map[string]string{
		fixture.stateFile:     "headcommit\n",
		fixture.hashStateFile: "hash-before\n",
		fixture.tagStateFile:  "rootcommit\n",
	} {
		if err := os.WriteFile(path, []byte(value), 0o644); err != nil {
			t.Fatalf("reset fixture state %s: %v", path, err)
		}
	}
	marker := writeCompactPendingGCMarker(t, fixture, "beads")
	outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

	out, err := fixture.runWithArgs(t, "pending_gc_marker_disappears", []string{"--only-db", "beads"},
		"GC_FAKE_DF_MODE=df_critical", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500", "GC_FAKE_PENDING_GC_MARKER="+marker, outcomeEnv)
	if err != nil {
		t.Fatalf("critical-disk recovery should stop safely after marker removal: %v\nout=%s", err, out)
	}
	if !strings.Contains(out, "quarantine marker auto-cleared") {
		t.Fatalf("test did not reach post-preflight marker removal window:\n%s", out)
	}
	if !strings.Contains(out, "refusing non-recovery work under critical disk") {
		t.Fatalf("critical-disk recovery did not stop after marker removal:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_RESET") || strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("critical-disk recovery must not start work after marker removal:\n%s", logData)
	}
	assertCompactDiskHoldOutcome(t, outcomeFile, orders.ExecOutcomeSkipped,
		orders.ExecOutcomeScope{Scope: "beads", Reason: "pending-GC marker disappeared, recovery-only run held other work"})
}

func TestCompactScriptDiskPreflightDoesNotGCRemoteBackedDBAfterPendingGCMarkerDisappears(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	firstOut, err := fixture.run(t, "same_count_db_hash_drift", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err == nil {
		t.Fatalf("setup run should create a quarantine marker:\n%s", firstOut)
	}
	if err := os.Truncate(fixture.doltLog, 0); err != nil {
		t.Fatalf("truncate dolt log after setup: %v", err)
	}
	for path, value := range map[string]string{
		fixture.stateFile:     "headcommit\n",
		fixture.hashStateFile: "hash-before\n",
		fixture.tagStateFile:  "rootcommit\n",
	} {
		if err := os.WriteFile(path, []byte(value), 0o644); err != nil {
			t.Fatalf("reset fixture state %s: %v", path, err)
		}
	}
	marker := writeCompactPendingGCMarker(t, fixture, "beads")
	outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

	out, err := fixture.runWithArgs(t, "pending_gc_marker_disappears_remote", []string{"--only-db", "beads"},
		"GC_FAKE_DF_MODE=df_critical", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500", "GC_FAKE_PENDING_GC_MARKER="+marker, outcomeEnv)
	if err != nil {
		t.Fatalf("critical-disk recovery should stop safely after marker removal: %v\nout=%s", err, out)
	}
	if !strings.Contains(out, "quarantine marker auto-cleared") {
		t.Fatalf("test did not reach post-preflight marker removal window:\n%s", out)
	}
	if !strings.Contains(out, "refusing non-recovery work under critical disk") {
		t.Fatalf("critical-disk recovery did not stop after marker removal:\n%s", out)
	}
	logData, err := os.ReadFile(fixture.doltLog)
	if err != nil {
		t.Fatalf("read dolt log: %v", err)
	}
	if strings.Contains(string(logData), "DOLT_GC") {
		t.Fatalf("critical-disk recovery must not GC a remote-backed db after marker removal:\n%s", logData)
	}
	assertCompactDiskHoldOutcome(t, outcomeFile, orders.ExecOutcomeSkipped,
		orders.ExecOutcomeScope{Scope: "beads", Reason: "pending-GC marker disappeared, recovery-only run held other work"})
}

// The quarantine auto-clear tests above remove the pending-GC marker before the
// post-quarantine re-check. These rows remove it in the other two windows a
// granted recovery re-checks: after preflight but before flatten starts, and at
// the shared-history remote probe that follows the post-quarantine re-check.
// The fixture database has no remote, so the second row covers only the
// re-check after that probe; a remote-backed database whose marker vanishes
// there gets the working-set GC a scheduled run would give it, with no hold.
func TestCompactScriptDiskPreflightDeclaresHoldWhenPendingGCMarkerDisappears(t *testing.T) {
	tests := []struct {
		name       string
		mode       string
		removalEnv string
		windowLog  func(compactScriptFixture) string
		windowLine string
		wantOut    string
	}{
		{
			name:       "before flatten starts",
			mode:       "success",
			removalEnv: "GC_FAKE_RIG_LIST_REMOVES",
			windowLog:  func(f compactScriptFixture) string { return f.gcLog },
			windowLine: "gc rig list --json\n",
			wantOut:    "pending_gc marker disappeared — skipping under critical disk",
		},
		{
			name:       "at the shared-history remote probe",
			mode:       "pending_gc_marker_disappears_at_remote_probe",
			removalEnv: "GC_FAKE_PENDING_GC_MARKER",
			windowLog:  func(f compactScriptFixture) string { return f.doltLog },
			windowLine: "db=beads query=SELECT COUNT(*) FROM dolt_remotes\n",
			wantOut:    "pending_gc marker disappeared — refusing non-recovery work under critical disk",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newCompactScriptFixture(t)
			marker := writeCompactPendingGCMarker(t, fixture, "beads")
			outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

			out, err := fixture.runWithArgs(t, tt.mode, []string{"--only-db", "beads"},
				"GC_FAKE_DF_MODE=df_critical", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500", tt.removalEnv+"="+marker, outcomeEnv)
			if err != nil {
				t.Fatalf("critical-disk recovery should stop safely after marker removal: %v\nout=%s", err, out)
			}
			if !strings.Contains(out, "proceeding with recovery only under critical disk") {
				t.Fatalf("preflight did not grant recovery before the marker was removed:\n%s", out)
			}
			windowData, err := os.ReadFile(tt.windowLog(fixture))
			if err != nil {
				t.Fatalf("read marker removal window log: %v", err)
			}
			if !strings.Contains(string(windowData), tt.windowLine) {
				t.Fatalf("run never reached the marker removal window %q:\n%s", tt.windowLine, windowData)
			}
			if !strings.Contains(out, tt.wantOut) {
				t.Fatalf("critical-disk recovery did not stop after marker removal:\n%s", out)
			}
			logData, readErr := os.ReadFile(fixture.doltLog)
			if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
				t.Fatalf("read dolt log: %v", readErr)
			}
			if strings.Contains(string(logData), "DOLT_RESET") || strings.Contains(string(logData), "DOLT_GC") {
				t.Fatalf("critical-disk recovery must not start work after marker removal:\n%s", logData)
			}
			assertCompactDiskHoldOutcome(t, outcomeFile, orders.ExecOutcomeSkipped,
				orders.ExecOutcomeScope{Scope: "beads", Reason: "pending-GC marker disappeared, recovery-only run held other work"})
		})
	}
}

func TestCompactScriptDiskPreflightOversizedFloorSkipsCompaction(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_DOLT_COMPACT_MIN_FREE_BYTES=18446744073709551616", "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500")
	if err != nil {
		t.Fatalf("oversized disk floor should safely skip compaction: %v\nout=%s", err, out)
	}
	if !strings.Contains(out, "disk CRITICAL") {
		t.Fatalf("expected disk CRITICAL output:\n%s", out)
	}
}

func TestCompactScriptDiskPreflightProbeFailureExitsOne(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_FAKE_DF_MODE=df_probe_failure")
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("disk preflight probe failure should exit 1: got err=%v\nout=%s", err, out)
	}
	if !strings.Contains(out, "disk pre-flight probe failed") {
		t.Fatalf("expected disk pre-flight failure output:\n%s", out)
	}
}

func TestCompactScriptDiskPreflightMalformedOutputExitsOne(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_FAKE_DF_MODE=df_malformed")
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("malformed disk preflight output should exit 1: got err=%v\nout=%s", err, out)
	}
	if !strings.Contains(out, "disk pre-flight probe failed") {
		t.Fatalf("expected disk pre-flight failure output:\n%s", out)
	}
}

func TestCompactScriptDiskPreflightOptionLikePathIsNotAFlag(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_DOLT_DATA_DIR=--help", "GC_FAKE_DF_MODE=df_reject_option", "GC_DOLT_COMPACT_DRY_RUN=1")
	if err != nil {
		t.Fatalf("option-like data directory reached df as a flag: %v\nout=%s", err, out)
	}
	if strings.Contains(out, "option-like path received") {
		t.Fatalf("option-like data directory reached df as a flag:\n%s", out)
	}
}

func TestCompactScriptDiskPreflightSkipsExternalDataDirectory(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	externalRoot := filepath.Join(fixture.cityPath, "external-target")
	if err := os.MkdirAll(filepath.Join(externalRoot, "beads", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir external target: %v", err)
	}
	out, err := fixture.run(t, "success", "GC_DOLT_MANAGED_LOCAL=0", "GC_DOLT_HOST=127.0.0.2", "GC_DOLT_DATA_DIR="+externalRoot, "GC_DOLT_STATE_FILE="+filepath.Join(externalRoot, "dolt-state.json"), "GC_DOLT_COMPACT_THRESHOLD_COMMITS=500", "GC_DOLT_COMPACT_DRY_RUN=1", "GC_FAKE_DF_MODE=df_probe_failure")
	if err != nil {
		t.Fatalf("external compact should skip local disk preflight: %v\nout=%s", err, out)
	}
	if strings.Contains(out, "disk pre-flight probe failed") {
		t.Fatalf("external data directory must not run disk preflight:\n%s", out)
	}
}

func TestCompactScriptDiskPreflightZeroThresholdDisablesCheck(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_DOLT_COMPACT_MIN_FREE_BYTES=0")
	if err != nil {
		t.Fatalf("compact should proceed normally with zero threshold: %v\nout=%s", err, out)
	}
	if strings.Contains(out, "disk CRITICAL") || strings.Contains(out, "pre-flight probe failed") {
		t.Fatalf("zero threshold must disable disk preflight:\n%s", out)
	}
}

func TestCompactScriptDiskPreflightInvalidEnvExitsTwo(t *testing.T) {
	fixture := newCompactScriptFixture(t)
	out, err := fixture.run(t, "success", "GC_DOLT_COMPACT_MIN_FREE_BYTES=notanumber")
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("invalid minimum free bytes should exit 2: got err=%v\nout=%s", err, out)
	}
}
