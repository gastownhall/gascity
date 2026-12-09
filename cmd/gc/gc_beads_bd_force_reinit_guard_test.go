//go:build unix

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// Exit codes of bd_runtime_store_holds_bd_tables. Named here so the table below
// reads as the three-way answer it is rather than as bare integers.
const (
	bdTablesPresent = 0
	bdTablesAbsent  = 1
	bdTablesUnknown = 2
)

// TestStoreHoldsBdTablesDistinguishesEmptyFromUndetermined pins the guard that
// decides whether op_init may answer a negative bd_runtime_schema_ready probe
// with a DESTRUCTIVE `bd init --force`.
//
// The probe swallows every error, so "the bd schema is absent" and "the server
// hiccuped mid-query" arrive at the call site as the same false. server_reachable
// narrows that only to the case where the whole server is down: it runs earlier,
// on a different connection, and without a database context, so a blip during
// the schema probe itself still reads as a missing schema. Forcing a reinit
// there re-runs bd's migrations over a working set that already holds
// uncommitted rows, beads refuses to migrate a dirty table
// (gastownhall/beads#4566), and city init dies with a bare "bd init failed"
// naming neither the database nor the reason.
//
// The three-way answer is the point. "Absent" authorizes the reinit and is the
// ordinary fresh-init path, "present" forbids it, and "undetermined" is neither.
// Folding undetermined into present would refuse to initialize a fresh city
// whenever the count query is unavailable; folding it into absent would restore
// the destructive guess this guard exists to stop.
func TestStoreHoldsBdTablesDistinguishesEmptyFromUndetermined(t *testing.T) {
	t.Parallel()

	src := readGCBeadsBdScript(t)
	validSQLName := extractShellFunction(t, src, "valid_sql_name")
	doltClient := extractShellFunction(t, src, "dolt_client")
	tableCount := extractShellFunction(t, src, "bd_runtime_bd_table_count")
	schemaCursor := extractShellFunction(t, src, "bd_runtime_schema_cursor")
	migrationCount := extractShellFunction(t, src, "bd_runtime_schema_migration_count")
	holdsTables := extractShellFunction(t, src, "bd_runtime_store_holds_bd_tables")

	cases := []struct {
		name     string
		stdout   string
		exitCode int
		want     int
		why      string
	}{
		{
			name:     "empty_database_authorizes_reinit",
			stdout:   "cnt\n0\n",
			exitCode: 0,
			want:     bdTablesAbsent,
			why:      "no bd tables is the fresh store this branch serves, so reinit only creates schema and must not be delayed",
		},
		{
			name:     "populated_database_forbids_reinit",
			stdout:   "cnt\n3\n",
			exitCode: 0,
			want:     bdTablesPresent,
			why:      "bd tables exist, so the negative schema probe contradicts the database and a forced reinit would migrate over live rows",
		},
		{
			name:     "unanswered_query_is_undetermined",
			stdout:   "",
			exitCode: 1,
			want:     bdTablesUnknown,
			why:      "a query that did not answer is evidence of nothing, and must read as neither an empty nor a populated store",
		},
		{
			name:     "empty_output_with_success_is_undetermined",
			stdout:   "",
			exitCode: 0,
			want:     bdTablesUnknown,
			why:      "a server or stub that exits 0 without printing a count has still told us nothing",
		},
		{
			name:     "unparseable_count_is_undetermined",
			stdout:   "cnt\nnot-a-number\n",
			exitCode: 0,
			want:     bdTablesUnknown,
			why:      "a count that is not a number says nothing about what the reinit would destroy",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			writeFakeCountDolt(t, binDir, tc.stdout, tc.exitCode)

			// connect_host is overridden so the test exercises only the
			// safety decision, not host resolution.
			script := "connect_host() { printf '127.0.0.1'; }\n" +
				validSQLName + "\n" +
				doltClient + "\n" +
				tableCount + "\n" +
				schemaCursor + "\n" +
				migrationCount + "\n" +
				holdsTables + "\n" +
				"bd_runtime_store_holds_bd_tables hq\n"

			got := exitCodeOf(t, runGCBeadsBdSnippet(t, script, binDir))
			if got != tc.want {
				t.Fatalf("bd_runtime_store_holds_bd_tables = %d, want %d (fake dolt stdout=%q exit=%d): %s",
					got, tc.want, tc.stdout, tc.exitCode, tc.why)
			}
		})
	}
}

// TestStoreHoldsBdTablesNamesTheReadThatLeftItUndetermined pins what the
// emptiness refusal tells an operator. Three reads can leave
// bd_runtime_store_holds_bd_tables undetermined, and they fail for different
// reasons: the catalog can answer the bd-table count while a lost chunk keeps
// schema_migrations unreadable. So BD_TABLES_PROBE_ERROR names the read that
// failed, and a determined answer clears a reason an earlier call left.
func TestStoreHoldsBdTablesNamesTheReadThatLeftItUndetermined(t *testing.T) {
	t.Parallel()

	src := readGCBeadsBdScript(t)
	var functions strings.Builder
	for _, fn := range []string{
		"valid_sql_name",
		"dolt_client",
		"bd_runtime_bd_table_count",
		"bd_runtime_schema_cursor",
		"bd_runtime_schema_migration_count",
		"bd_runtime_store_holds_bd_tables",
	} {
		functions.WriteString(extractShellFunction(t, src, fn) + "\n")
	}

	for _, tc := range []struct {
		failing    string
		want       int
		wantReason string
	}{
		{"count", bdTablesUnknown, "the bd-table count query gave no count"},
		{"cursor", bdTablesUnknown, "the schema_migrations cursor read gave no version"},
		{"rows", bdTablesUnknown, "the schema_migrations row count read gave no count"},
		{"none", bdTablesAbsent, ""},
	} {
		t.Run(tc.failing, func(t *testing.T) {
			binDir := t.TempDir()
			writeFakeEmptinessReadsDolt(t, binDir, tc.failing)
			reasonFile := filepath.Join(t.TempDir(), "reason")
			// The stale reason stands in for an earlier undetermined call;
			// connect_host is overridden so only the reads are exercised.
			script := "connect_host() { printf '127.0.0.1'; }\n" +
				functions.String() +
				"BD_TABLES_PROBE_ERROR='stale reason from an earlier call'\n" +
				"rc=0\n" +
				"bd_runtime_store_holds_bd_tables hq || rc=$?\n" +
				"printf '%s' \"$BD_TABLES_PROBE_ERROR\" > \"$1\"\n" +
				"exit \"$rc\"\n"

			got := exitCodeOf(t, runGCBeadsBdSnippet(t, script, binDir, reasonFile))
			if got != tc.want {
				t.Fatalf("bd_runtime_store_holds_bd_tables = %d, want %d with the %q read failing", got, tc.want, tc.failing)
			}
			reason, err := os.ReadFile(reasonFile)
			if err != nil {
				t.Fatalf("read BD_TABLES_PROBE_ERROR: %v", err)
			}
			if string(reason) != tc.wantReason {
				t.Fatalf("BD_TABLES_PROBE_ERROR = %q, want %q with the %q read failing", reason, tc.wantReason, tc.failing)
			}
		})
	}
}

// writeFakeEmptinessReadsDolt installs a dolt stub for the three reads
// bd_runtime_store_holds_bd_tables makes, over a database whose
// schema_migrations table exists: the bd-table count ("count"), the
// schema_migrations cursor ("cursor") and its row count ("rows"). The read
// named by failing exits 1 like a server that did not answer, and every other
// read answers zero.
func writeFakeEmptinessReadsDolt(t *testing.T, dir, failing string) {
	t.Helper()
	writeExecutable(t, filepath.Join(dir, "dolt"), fmt.Sprintf(`#!/bin/sh
failing=%q
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
case "$query" in
  *"IN ('issues',"*) read=count ;;
  *"table_name = 'schema_migrations'"*)
    printf 'cnt\n1\n'
    exit 0
    ;;
  *"MAX(version)"*) read=cursor ;;
  *"FROM "*"schema_migrations"*) read=rows ;;
  *)
    echo "unexpected query: $query" >&2
    exit 64
    ;;
esac
if [ "$read" = "$failing" ]; then
  echo "query timed out" >&2
  exit 1
fi
printf 'cnt\n0\n'
`, failing))
}

// TestBdRuntimeBdTableCountRejectsUnsafeDatabaseNames keeps the count query's
// database argument on the same allowlist the rest of the script interpolates
// under. The name reaches a SQL string directly, so one that valid_sql_name
// would reject must never get that far.
func TestBdRuntimeBdTableCountRejectsUnsafeDatabaseNames(t *testing.T) {
	t.Parallel()

	src := readGCBeadsBdScript(t)
	validSQLName := extractShellFunction(t, src, "valid_sql_name")
	doltClient := extractShellFunction(t, src, "dolt_client")
	tableCount := extractShellFunction(t, src, "bd_runtime_bd_table_count")

	cases := []struct {
		name string
		db   string
	}{
		{"empty", ""},
		{"statement_separator", "hq; DROP DATABASE hq"},
		{"single_quote", "hq'"},
		{"backtick", "hq`"},
		{"whitespace", "hq hq"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			// A clean count and exit 0: were the name guard missing, the call
			// would succeed and this test would catch it.
			writeFakeCountDolt(t, binDir, "cnt\n0\n", 0)

			script := "connect_host() { printf '127.0.0.1'; }\n" +
				validSQLName + "\n" +
				doltClient + "\n" +
				tableCount + "\n" +
				"bd_runtime_bd_table_count \"$1\"\n"

			if err := runGCBeadsBdSnippet(t, script, binDir, tc.db); err == nil {
				t.Fatalf("bd_runtime_bd_table_count accepted unsafe database name %q", tc.db)
			}
		})
	}
}

// readGCBeadsBdScript returns the provider script's source.
func readGCBeadsBdScript(t *testing.T) string {
	t.Helper()
	scriptPath := filepath.Join(repoRootForLint(t), "examples", "bd", "assets", "scripts", "gc-beads-bd.sh")
	scriptBytes, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	return string(scriptBytes)
}

// runGCBeadsBdSnippet runs extracted shell functions with binDir first on PATH,
// passing args as $1, $2, … and returning the snippet's exit status as an error.
func runGCBeadsBdSnippet(t *testing.T, script, binDir string, args ...string) error {
	t.Helper()
	_, _, err := runGCBeadsBdCommand(t, append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DOLT_PORT=42188",
		"DOLT_USER=root",
		"DOLT_PASSWORD=",
	), "bash", append([]string{"-c", script, "bash"}, args...)...)
	return err
}

// exitCodeOf turns runGCBeadsBdSnippet's error back into the shell exit status,
// failing the test on an error that carries no status (the snippet never ran).
func exitCodeOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	t.Fatalf("running shell snippet: %v", err)
	return -1
}

// writeFakeCountDolt installs a dolt stub that prints the given CSV on stdout
// and exits with the given code, standing in for the count query's server. The
// payload goes through a file so no shell quoting of the CSV is needed.
func writeFakeCountDolt(t *testing.T, dir, stdout string, exitCode int) {
	t.Helper()
	payload := filepath.Join(dir, "count.csv")
	if err := os.WriteFile(payload, []byte(stdout), 0o600); err != nil {
		t.Fatalf("write fake dolt payload: %v", err)
	}
	body := "#!/bin/sh\ncat '" + payload + "'\nexit " + strconv.Itoa(exitCode) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
}

// TestGcBeadsBdInitRefusesForcedReinitWhenDatabaseHoldsBdTables drives op_init
// itself rather than the helper underneath it. The table above pins what
// bd_runtime_store_holds_bd_tables answers; this pins what op_init does with a
// "present", which is where the answer either prevents a destructive reinit or
// does nothing at all.
//
// The scenario is the one from the failing job: a database holding bd tables
// whose schema probe keeps coming back negative. op_init used to answer that
// with `bd init --force`, beads then refused to migrate the dirty tables the
// reinit had to touch (gastownhall/beads#4566), and city init died naming
// neither the database nor the cause. Three things are asserted, and the last
// is the one carrying the data-safety property: init stops, it says which
// database and why, and bd init never ran. A refusal message on its own would
// not have saved the store.
//
// Neither existing force-reinit test covers this branch. Their fake dolt logs
// the count query and answers nothing on stdout, so both land on "undetermined"
// and proceed to the reinit, which leaves "present" wired to the refusal by
// nothing but inspection.
func TestGcBeadsBdInitRefusesForcedReinitWhenDatabaseHoldsBdTables(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".beads", "metadata.json"),
		[]byte(`{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	materializeBuiltinPacksForTest(t, cityPath)
	script := gcBeadsBdScriptPath(cityPath)

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// bd init exits 0 rather than failing, so a regression surfaces as this
	// test's own assertion rather than as an unrelated downstream error.
	initMarker := filepath.Join(t.TempDir(), "bd-init-ran")
	fakeBd := fmt.Sprintf(`#!/bin/sh
set -eu
if [ "${1:-}" = "init" ]; then
  printf '%%s\n' "$@" > %q
fi
exit 0
`, initMarker)
	if err := os.WriteFile(filepath.Join(binDir, "bd"), []byte(fakeBd), 0o755); err != nil {
		t.Fatal(err)
	}

	// The count says four bd tables are present; the schema probe never
	// succeeds. That pair is the contradiction the guard exists to notice.
	fakeDolt := `#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
case "$query" in
  *information_schema.tables*)
    printf 'cnt\n4\n'
    exit 0
    ;;
  *"FROM config"*)
    echo "table not found: config" >&2
    exit 1
    ;;
  *)
    exit 0
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(binDir, "dolt"), []byte(fakeDolt), 0o755); err != nil {
		t.Fatal(err)
	}

	// sleep_ms shells out to sleep, so stubbing it spends the retry budget at
	// no wall-clock cost.
	if err := os.WriteFile(filepath.Join(binDir, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runGCBeadsBdCommand(t, sanitizedBaseEnv(append(gcBeadsBdTestHomeEnv(t),
		"GC_CITY_PATH="+cityPath,
		"PATH="+strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)),
	)...), script, "init", cityPath, "gc", "hq")
	// The refusal is written to stderr and the progress lines to stdout; the
	// assertions below are all substring checks, so reading them as one body
	// keeps this independent of how the two streams interleave.
	out := stdout + stderr
	if err == nil {
		t.Fatalf("init should refuse to force-reinitialize a database holding bd tables, but it succeeded:\n%s", out)
	}

	got := out
	for _, want := range []string{
		"holds bd tables but its bd schema stayed unreadable across retries",
		"refusing to initialize",
		"'hq'",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("refusal is not self-describing, missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "missing bd schema; re-initializing") {
		t.Fatalf("init fell through to the destructive reinit instead of refusing:\n%s", got)
	}
	if _, statErr := os.Stat(initMarker); statErr == nil {
		argv, _ := os.ReadFile(initMarker)
		t.Fatalf("bd init ran despite the refusal, so the guard reported without preventing:\nargv:\n%s\noutput:\n%s", argv, got)
	}
}

// TestStoreHoldsBdTablesConsidersMigrationCursor extends the guard above to
// the bug that let a mid-migration database slip through as "empty": the
// four bd tables genuinely are absent while a concurrent `bd init` is still
// running its own migrations, but schema_migrations already carries a
// non-zero cursor. bd_runtime_store_holds_bd_tables must read that cursor
// and answer "present" (0) rather than "absent" (1), because op_init treats
// 1 as license to force a reinit immediately, without even trying
// wait_for_bd_runtime_schema first — exactly the fast path that raced the
// concurrent initializer in the failing job (a random vNN database force-
// reinits and beads then refuses to migrate the dirty tables).
//
// writeFakeCountDolt cannot express this: it returns one canned response no
// matter which query is sent, so a case needing the table count and the
// migration cursor to disagree needs a fake that dispatches on the SQL
// text. writeFakeSchemaCursorDolt below is that sibling; it does not
// replace writeFakeCountDolt, and the existing cases above stay independent
// of query order exactly as before.
func TestStoreHoldsBdTablesConsidersMigrationCursor(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available; skipping shell-function test")
	}

	src := readGCBeadsBdScript(t)
	validSQLName := extractShellFunction(t, src, "valid_sql_name")
	doltClient := extractShellFunction(t, src, "dolt_client")
	tableCount := extractShellFunction(t, src, "bd_runtime_bd_table_count")
	schemaCursor := extractShellFunction(t, src, "bd_runtime_schema_cursor")
	migrationCount := extractShellFunction(t, src, "bd_runtime_schema_migration_count")
	holdsTables := extractShellFunction(t, src, "bd_runtime_store_holds_bd_tables")

	cases := []struct {
		name           string
		tableCountCSV  string
		tableCountExit int
		migExistsCSV   string
		migExistsExit  int
		cursorCSV      string
		cursorExit     int
		want           int
		why            string
	}{
		{
			name:           "genuinely_fresh_store_still_authorizes_reinit",
			tableCountCSV:  "cnt\n0\n",
			tableCountExit: 0,
			migExistsCSV:   "cnt\n0\n",
			migExistsExit:  0,
			cursorCSV:      "cur\n0\n",
			cursorExit:     0,
			want:           bdTablesAbsent,
			why:            "no bd tables and no migration history at all is the ordinary fresh-init path and must not gain latency or a different answer from the new cursor check",
		},
		{
			name:           "mid_migration_store_counts_as_present",
			tableCountCSV:  "cnt\n0\n",
			tableCountExit: 0,
			migExistsCSV:   "cnt\n1\n",
			migExistsExit:  0,
			cursorCSV:      "cur\n6\n",
			cursorExit:     0,
			want:           bdTablesPresent,
			why:            "a concurrent initializer's migration has advanced the cursor before creating the four bd tables; reading this as empty is the exact bug (ga-e2z1zb) that force-reinits a mid-migration database",
		},
		{
			name:           "populated_store_is_present_regardless_of_cursor",
			tableCountCSV:  "cnt\n3\n",
			tableCountExit: 0,
			migExistsCSV:   "cnt\n1\n",
			migExistsExit:  0,
			cursorCSV:      "cur\n0\n",
			cursorExit:     0,
			want:           bdTablesPresent,
			why:            "the four-table count alone already proves the store is populated; the cursor is irrelevant here and must not flip this to absent",
		},
		{
			name:           "table_count_query_failure_is_undetermined",
			tableCountCSV:  "",
			tableCountExit: 1,
			migExistsCSV:   "cnt\n0\n",
			migExistsExit:  0,
			cursorCSV:      "cur\n0\n",
			cursorExit:     0,
			want:           bdTablesUnknown,
			why:            "the pre-existing undetermined path must survive the cursor-aware rewrite unchanged",
		},
		{
			name:           "cursor_value_query_failure_is_undetermined_not_absent",
			tableCountCSV:  "cnt\n0\n",
			tableCountExit: 0,
			migExistsCSV:   "cnt\n1\n",
			migExistsExit:  0,
			cursorCSV:      "",
			cursorExit:     1,
			want:           bdTablesUnknown,
			why:            "a cursor query that does not answer is evidence of nothing and must not be read as cursor=0, which would silently re-authorize the destructive reinit",
		},
		{
			name:           "migration_table_existence_query_failure_is_undetermined_not_absent",
			tableCountCSV:  "cnt\n0\n",
			tableCountExit: 0,
			migExistsCSV:   "",
			migExistsExit:  1,
			cursorCSV:      "cur\n0\n",
			cursorExit:     0,
			want:           bdTablesUnknown,
			why:            "the existence probe is as much a part of reading the cursor as the value query, and its failure must not be silently treated as cursor=0 either",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			writeFakeSchemaCursorDolt(t, binDir,
				tc.tableCountCSV, tc.tableCountExit,
				tc.migExistsCSV, tc.migExistsExit,
				tc.cursorCSV, tc.cursorExit)

			script := "connect_host() { printf '127.0.0.1'; }\n" +
				validSQLName + "\n" +
				doltClient + "\n" +
				tableCount + "\n" +
				schemaCursor + "\n" +
				migrationCount + "\n" +
				holdsTables + "\n" +
				"bd_runtime_store_holds_bd_tables hq\n"

			got := exitCodeOf(t, runGCBeadsBdSnippet(t, script, binDir))
			if got != tc.want {
				t.Fatalf("bd_runtime_store_holds_bd_tables = %d, want %d (table count=%q/%d, migrations exist=%q/%d, cursor=%q/%d): %s",
					got, tc.want,
					tc.tableCountCSV, tc.tableCountExit,
					tc.migExistsCSV, tc.migExistsExit,
					tc.cursorCSV, tc.cursorExit,
					tc.why)
			}
		})
	}
}

// writeFakeSchemaCursorDolt installs a dolt stub that answers three distinct
// queries differently by dispatching on the SQL text sent via -q: the
// four-table count query (same shape writeFakeCountDolt answers), the
// schema_migrations existence probe, and the schema_migrations cursor value
// query. writeFakeCountDolt answers every query identically and so cannot
// drive a case where the count and the cursor need to disagree; this is the
// sibling the cursor-awareness tests need instead.
func writeFakeSchemaCursorDolt(t *testing.T, dir string,
	tableCountCSV string, tableCountExit int,
	migExistsCSV string, migExistsExit int,
	cursorCSV string, cursorExit int,
) {
	t.Helper()

	tableCountFile := filepath.Join(dir, "table-count.csv")
	migExistsFile := filepath.Join(dir, "migrations-exist.csv")
	cursorFile := filepath.Join(dir, "cursor.csv")
	if err := os.WriteFile(tableCountFile, []byte(tableCountCSV), 0o600); err != nil {
		t.Fatalf("write fake dolt payload: %v", err)
	}
	if err := os.WriteFile(migExistsFile, []byte(migExistsCSV), 0o600); err != nil {
		t.Fatalf("write fake dolt payload: %v", err)
	}
	if err := os.WriteFile(cursorFile, []byte(cursorCSV), 0o600); err != nil {
		t.Fatalf("write fake dolt payload: %v", err)
	}

	body := fmt.Sprintf(`#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
case "$query" in
  *"'issues'"*)
    cat %q
    exit %d
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    cat %q
    exit %d
    ;;
  *"schema_migrations"*)
    cat %q
    exit %d
    ;;
  *)
    exit 0
    ;;
esac
`, tableCountFile, tableCountExit, migExistsFile, migExistsExit, cursorFile, cursorExit)
	if err := os.WriteFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
}

// TestStoreHoldsBdTablesConsidersParkedMigrationHistory pins the other half
// of ga-m1qxc8: a parked store — no bd tables, no active migration cursor,
// but real migration history left behind by a migrator that has since
// exited — must not be misread as a genuinely fresh database. ga-3jssfa
// already protects the actively-migrating case (cursor>0); the mayor's exit
// contract for ga-m1qxc8 calls out a second case separately, where the
// cursor itself reads 0 but schema_migrations still holds rows. Reading
// that as fresh sends op_init down the same destructive `bd init --force`
// path TestGcBeadsBdInitRefusesForcedReinitWhenDatabaseHoldsBdTables guards
// against for the cursor>0 case.
//
// bd_runtime_schema_migration_count does not exist yet: this test names it
// deliberately, before it is implemented, so bd_runtime_store_holds_bd_tables
// gains a third signal to consult once table count and cursor both read
// empty.
func TestStoreHoldsBdTablesConsidersParkedMigrationHistory(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available; skipping shell-function test")
	}

	src := readGCBeadsBdScript(t)
	validSQLName := extractShellFunction(t, src, "valid_sql_name")
	doltClient := extractShellFunction(t, src, "dolt_client")
	tableCount := extractShellFunction(t, src, "bd_runtime_bd_table_count")
	schemaCursor := extractShellFunction(t, src, "bd_runtime_schema_cursor")
	migrationCount := extractShellFunction(t, src, "bd_runtime_schema_migration_count")
	holdsTables := extractShellFunction(t, src, "bd_runtime_store_holds_bd_tables")

	cases := []struct {
		name           string
		tableCountCSV  string
		tableCountExit int
		migExistsCSV   string
		migExistsExit  int
		cursorCSV      string
		cursorExit     int
		migCountCSV    string
		migCountExit   int
		want           int
		why            string
	}{
		{
			name:          "parked_store_with_migration_history_counts_as_present",
			tableCountCSV: "cnt\n0\n", tableCountExit: 0,
			migExistsCSV: "cnt\n1\n", migExistsExit: 0,
			cursorCSV: "cur\n0\n", cursorExit: 0,
			migCountCSV: "cnt\n3\n", migCountExit: 0,
			want: bdTablesPresent,
			why:  "a migrator that already ran and exited left real history behind; the cursor reading 0 must not be read as fresh when schema_migrations still holds rows (ga-m1qxc8's parked-DB case)",
		},
		{
			name:          "empty_migration_table_still_authorizes_reinit",
			tableCountCSV: "cnt\n0\n", tableCountExit: 0,
			migExistsCSV: "cnt\n1\n", migExistsExit: 0,
			cursorCSV: "cur\n0\n", cursorExit: 0,
			migCountCSV: "cnt\n0\n", migCountExit: 0,
			want: bdTablesAbsent,
			why:  "a created-but-empty schema_migrations table is still the ordinary fresh-init path; only actual rows make a parked store present, matching the exit contract's \"ZERO rows\" wording",
		},
		{
			name:          "populated_store_short_circuits_before_row_count_query",
			tableCountCSV: "cnt\n3\n", tableCountExit: 0,
			migExistsCSV: "cnt\n1\n", migExistsExit: 0,
			cursorCSV: "cur\n0\n", cursorExit: 0,
			migCountCSV: "", migCountExit: 1,
			want: bdTablesPresent,
			why:  "the four-table count alone already proves the store is populated; the row-count query must never even run, so a failing canned response here must not change the answer",
		},
		{
			name:          "active_cursor_short_circuits_before_row_count_query",
			tableCountCSV: "cnt\n0\n", tableCountExit: 0,
			migExistsCSV: "cnt\n1\n", migExistsExit: 0,
			cursorCSV: "cur\n5\n", cursorExit: 0,
			migCountCSV: "", migCountExit: 1,
			want: bdTablesPresent,
			why:  "ga-3jssfa's active-migrator protection must still resolve the answer by itself; the new row-count signal is only consulted when count and cursor both read empty, so a failing canned response here must not change the answer",
		},
		{
			name:          "migration_row_count_query_failure_is_undetermined_not_absent",
			tableCountCSV: "cnt\n0\n", tableCountExit: 0,
			migExistsCSV: "cnt\n1\n", migExistsExit: 0,
			cursorCSV: "cur\n0\n", cursorExit: 0,
			migCountCSV: "", migCountExit: 1,
			want: bdTablesUnknown,
			why:  "a row-count query that does not answer is evidence of nothing and must not be read as zero rows, which would silently re-authorize the destructive reinit",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			writeFakeParkedMigrationDolt(t, binDir,
				tc.tableCountCSV, tc.tableCountExit,
				tc.migExistsCSV, tc.migExistsExit,
				tc.cursorCSV, tc.cursorExit,
				tc.migCountCSV, tc.migCountExit)

			script := "connect_host() { printf '127.0.0.1'; }\n" +
				validSQLName + "\n" +
				doltClient + "\n" +
				tableCount + "\n" +
				schemaCursor + "\n" +
				migrationCount + "\n" +
				holdsTables + "\n" +
				"bd_runtime_store_holds_bd_tables hq\n"

			got := exitCodeOf(t, runGCBeadsBdSnippet(t, script, binDir))
			if got != tc.want {
				t.Fatalf("bd_runtime_store_holds_bd_tables = %d, want %d (table count=%q/%d, migrations exist=%q/%d, cursor=%q/%d, migration row count=%q/%d): %s",
					got, tc.want,
					tc.tableCountCSV, tc.tableCountExit,
					tc.migExistsCSV, tc.migExistsExit,
					tc.cursorCSV, tc.cursorExit,
					tc.migCountCSV, tc.migCountExit,
					tc.why)
			}
		})
	}
}

// writeFakeParkedMigrationDolt installs a dolt stub that answers four
// distinct queries differently by dispatching on the SQL text sent via -q:
// the four-table count query, the schema_migrations existence probe (shared
// verbatim by bd_runtime_schema_cursor and bd_runtime_schema_migration_count
// — both ask it identically), the MAX(version) cursor value query, and the
// COUNT(*) row-count value query. The cursor and row-count queries both
// contain the literal "schema_migrations", so MAX(version) must be matched
// before the row-count catch-all or every row-count case would silently
// read the cursor's canned response instead of its own.
func writeFakeParkedMigrationDolt(t *testing.T, dir string,
	tableCountCSV string, tableCountExit int,
	migExistsCSV string, migExistsExit int,
	cursorCSV string, cursorExit int,
	migCountCSV string, migCountExit int,
) {
	t.Helper()

	tableCountFile := filepath.Join(dir, "table-count.csv")
	migExistsFile := filepath.Join(dir, "migrations-exist.csv")
	cursorFile := filepath.Join(dir, "cursor.csv")
	migCountFile := filepath.Join(dir, "migration-count.csv")
	if err := os.WriteFile(tableCountFile, []byte(tableCountCSV), 0o600); err != nil {
		t.Fatalf("write fake dolt payload: %v", err)
	}
	if err := os.WriteFile(migExistsFile, []byte(migExistsCSV), 0o600); err != nil {
		t.Fatalf("write fake dolt payload: %v", err)
	}
	if err := os.WriteFile(cursorFile, []byte(cursorCSV), 0o600); err != nil {
		t.Fatalf("write fake dolt payload: %v", err)
	}
	if err := os.WriteFile(migCountFile, []byte(migCountCSV), 0o600); err != nil {
		t.Fatalf("write fake dolt payload: %v", err)
	}

	body := fmt.Sprintf(`#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
case "$query" in
  *"'issues'"*)
    cat %q
    exit %d
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    cat %q
    exit %d
    ;;
  *"MAX(version)"*)
    cat %q
    exit %d
    ;;
  *"schema_migrations"*)
    cat %q
    exit %d
    ;;
  *)
    exit 0
    ;;
esac
`, tableCountFile, tableCountExit,
		migExistsFile, migExistsExit,
		cursorFile, cursorExit,
		migCountFile, migCountExit)
	if err := os.WriteFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
}

// TestForceReinitGuardWaitOutlastsCursorAdvancing pins the other half of the
// same bug: even once bd_runtime_store_holds_bd_tables correctly answers
// "present" for a mid-migration store, op_init only avoids the destructive
// reinit if wait_for_bd_runtime_schema actually waits for that migration to
// finish. The pre-fix loop gives up after a fixed 8 attempts with no regard
// for whether the concurrent initializer is still making progress; a
// migration slower than 8 short backoff steps still loses the race. This
// drives a fake schema_migrations cursor that advances on every call and
// never repeats, with schema_ready only turning true once the cursor has
// moved well past that old fixed budget — proving the wait outlives it.
func TestForceReinitGuardWaitOutlastsCursorAdvancing(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available; skipping shell-function test")
	}

	src := readGCBeadsBdScript(t)
	validSQLName := extractShellFunction(t, src, "valid_sql_name")
	doltClient := extractShellFunction(t, src, "dolt_client")
	serverSQL := extractShellFunction(t, src, "server_sql")
	schemaReady := extractShellFunction(t, src, "bd_runtime_schema_ready")
	tableCount := extractShellFunction(t, src, "bd_runtime_bd_table_count")
	schemaCursor := extractShellFunction(t, src, "bd_runtime_schema_cursor")
	sleepMs := extractShellFunction(t, src, "sleep_ms")
	waitForSchema := extractShellFunction(t, src, "wait_for_bd_runtime_schema")

	binDir := t.TempDir()
	counterFile := filepath.Join(binDir, "cursor-counter")

	const readyAtCursor = 12 // past the old fixed 8-attempt budget
	fakeDolt := fmt.Sprintf(`#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
counter_file=%q
case "$query" in
  *"FROM config"*)
    n=$(cat "$counter_file" 2>/dev/null || echo 0)
    [ "$n" -ge %d ]
    exit $?
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    printf 'cnt\n1\n'
    exit 0
    ;;
  *"schema_migrations"*)
    n=$(cat "$counter_file" 2>/dev/null || echo 0)
    n=$((n + 1))
    echo "$n" > "$counter_file"
    printf 'cur\n%%d\n' "$n"
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, counterFile, readyAtCursor)
	if err := os.WriteFile(filepath.Join(binDir, "dolt"), []byte(fakeDolt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	script := "connect_host() { printf '127.0.0.1'; }\n" +
		validSQLName + "\n" +
		doltClient + "\n" +
		serverSQL + "\n" +
		schemaReady + "\n" +
		tableCount + "\n" +
		schemaCursor + "\n" +
		sleepMs + "\n" +
		waitForSchema + "\n" +
		"wait_for_bd_runtime_schema hq\n"

	if err := runGCBeadsBdSnippet(t, script, binDir); err != nil {
		counterContents, _ := os.ReadFile(counterFile)
		t.Fatalf("wait_for_bd_runtime_schema gave up while the migration cursor was still advancing (last cursor seen: %s): %v", counterContents, err)
	}
}

// TestForceReinitGuardWaitGivesUpOnStalledCursor is the other side of the
// same behavior: when the cursor stops moving — a genuinely stuck or
// crashed concurrent initializer, not just a slow one — the wait must still
// give up rather than hang, and must return failure so op_init's caller can
// die instead of silently proceeding.
func TestForceReinitGuardWaitGivesUpOnStalledCursor(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available; skipping shell-function test")
	}

	src := readGCBeadsBdScript(t)
	validSQLName := extractShellFunction(t, src, "valid_sql_name")
	doltClient := extractShellFunction(t, src, "dolt_client")
	serverSQL := extractShellFunction(t, src, "server_sql")
	schemaReady := extractShellFunction(t, src, "bd_runtime_schema_ready")
	tableCount := extractShellFunction(t, src, "bd_runtime_bd_table_count")
	schemaCursor := extractShellFunction(t, src, "bd_runtime_schema_cursor")
	sleepMs := extractShellFunction(t, src, "sleep_ms")
	waitForSchema := extractShellFunction(t, src, "wait_for_bd_runtime_schema")

	binDir := t.TempDir()
	callCountFile := filepath.Join(binDir, "cursor-call-count")

	fakeDolt := fmt.Sprintf(`#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
call_count_file=%q
case "$query" in
  *"FROM config"*)
    exit 1
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    printf 'cnt\n1\n'
    exit 0
    ;;
  *"schema_migrations"*)
    n=$(cat "$call_count_file" 2>/dev/null || echo 0)
    n=$((n + 1))
    echo "$n" > "$call_count_file"
    printf 'cur\n6\n'
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, callCountFile)
	if err := os.WriteFile(filepath.Join(binDir, "dolt"), []byte(fakeDolt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	script := "connect_host() { printf '127.0.0.1'; }\n" +
		validSQLName + "\n" +
		doltClient + "\n" +
		serverSQL + "\n" +
		schemaReady + "\n" +
		tableCount + "\n" +
		schemaCursor + "\n" +
		sleepMs + "\n" +
		waitForSchema + "\n" +
		"wait_for_bd_runtime_schema hq\n"

	err := runGCBeadsBdSnippet(t, script, binDir)
	if err == nil {
		t.Fatalf("wait_for_bd_runtime_schema succeeded against a cursor that never moved from 6; a stalled migration must not read as ready")
	}

	raw, readErr := os.ReadFile(callCountFile)
	if readErr != nil {
		t.Fatalf("cursor was never queried at all (%v); wait_for_bd_runtime_schema must retry a stalled cursor before giving up, not fail on the first check", readErr)
	}
	calls, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if convErr != nil {
		t.Fatalf("unreadable call count %q: %v", raw, convErr)
	}
	if calls < 2 {
		t.Fatalf("cursor was read only %d time(s); wait_for_bd_runtime_schema must retry a stalled cursor at least once before giving up", calls)
	}
	if calls > 100 {
		t.Fatalf("cursor was read %d times; wait_for_bd_runtime_schema must give up on a stalled cursor within a bounded number of attempts, not spin indefinitely", calls)
	}
}

// TestForceReinitGuardWaitOutlastsSettleTimeoutWhileCursorAdvances asserts
// the acceptance criterion directly: op_init "must stop random vNN -> v66
// forced reinitializations when another initializer advances
// schema_migrations" (release-gates/ga-3jssfa-op-init-force-reinit-race-gate.md
// criterion 2), with no exception for how long that takes. The full suite
// reproduced exactly this: TestGraphWorkflowFailureRunsCleanup's gc init
// forced a reinit that bd then refused for 13 pending migrations (v53 ->
// v66) — a live migration that was still moving, just not fast enough to
// finish inside a fixed wall-clock window under load.
//
// wait_for_bd_runtime_schema computes its GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS
// deadline once, up front, and checks "now >= deadline" every iteration
// regardless of whether the cursor just advanced. A cursor that advances on
// every single poll (stalls always reset to 0, never approaching
// stall_budget=8) must still be waited out; the settle-timeout cap is
// documented (gc-beads-bd.sh's GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS comment) as
// bounding a stalled wait, not a live one. This test sets that cap to 0 so
// the deadline is exhausted before the loop's first iteration completes,
// then drives a cursor that advances on every attempt: the wait must still
// reach readiness, not give up on the first check.
func TestForceReinitGuardWaitOutlastsSettleTimeoutWhileCursorAdvances(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available; skipping shell-function test")
	}

	src := readGCBeadsBdScript(t)
	validSQLName := extractShellFunction(t, src, "valid_sql_name")
	doltClient := extractShellFunction(t, src, "dolt_client")
	serverSQL := extractShellFunction(t, src, "server_sql")
	schemaReady := extractShellFunction(t, src, "bd_runtime_schema_ready")
	tableCount := extractShellFunction(t, src, "bd_runtime_bd_table_count")
	schemaCursor := extractShellFunction(t, src, "bd_runtime_schema_cursor")
	sleepMs := extractShellFunction(t, src, "sleep_ms")
	waitForSchema := extractShellFunction(t, src, "wait_for_bd_runtime_schema")

	binDir := t.TempDir()
	counterFile := filepath.Join(binDir, "cursor-counter")

	const readyAtCursor = 3 // any value > 1 exposes the bug: the buggy wait gives up after its first iteration
	fakeDolt := fmt.Sprintf(`#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
counter_file=%q
case "$query" in
  *"FROM config"*)
    n=$(cat "$counter_file" 2>/dev/null || echo 0)
    [ "$n" -ge %d ]
    exit $?
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    printf 'cnt\n1\n'
    exit 0
    ;;
  *"schema_migrations"*)
    n=$(cat "$counter_file" 2>/dev/null || echo 0)
    n=$((n + 1))
    echo "$n" > "$counter_file"
    printf 'cur\n%%d\n' "$n"
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, counterFile, readyAtCursor)
	if err := os.WriteFile(filepath.Join(binDir, "dolt"), []byte(fakeDolt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	script := "connect_host() { printf '127.0.0.1'; }\n" +
		"GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS=0\n" +
		validSQLName + "\n" +
		doltClient + "\n" +
		serverSQL + "\n" +
		schemaReady + "\n" +
		tableCount + "\n" +
		schemaCursor + "\n" +
		sleepMs + "\n" +
		waitForSchema + "\n" +
		"wait_for_bd_runtime_schema hq\n"

	if err := runGCBeadsBdSnippet(t, script, binDir); err != nil {
		counterContents, _ := os.ReadFile(counterFile)
		t.Fatalf("wait_for_bd_runtime_schema gave up under an exhausted GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS even though the migration cursor was still advancing on every attempt (last cursor seen: %s); a live, advancing cursor must not be cut off by the wall-clock cap alone: %v", counterContents, err)
	}
}

// TestGcBeadsBdInitRefusesForcedReinitWhenMigrationCursorIsAdvancing drives
// op_init through the exact scenario in the failing job: a target database
// with zero of the four bd tables (so the pre-fix guard read it as
// genuinely empty) but a schema_migrations cursor already at a non-zero
// value, left behind by a concurrent initializer's own bd init that has not
// finished. op_init's fast path for "absent" skips wait_for_bd_runtime_schema
// entirely and forces a reinit immediately —
// TestGcBeadsBdInitRefusesForcedReinitWhenDatabaseHoldsBdTables above only
// covers the count>0 branch of the guard, never this one, which is why the
// bug shipped.
//
// The die message is asserted to differ from the count>0 case's message: a
// store with a stalled migration does not "hold bd tables" in the sense
// that message describes, and conflating the two would mislead whoever
// reads the failure while triaging it.
func TestGcBeadsBdInitRefusesForcedReinitWhenMigrationCursorIsAdvancing(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".beads", "metadata.json"),
		[]byte(`{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	materializeBuiltinPacksForTest(t, cityPath)
	script := gcBeadsBdScriptPath(cityPath)

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// bd init exits 0 rather than failing, so a regression surfaces as this
	// test's own assertion rather than as an unrelated downstream error.
	initMarker := filepath.Join(t.TempDir(), "bd-init-ran")
	fakeBd := fmt.Sprintf(`#!/bin/sh
set -eu
if [ "${1:-}" = "init" ]; then
  printf '%%s\n' "$@" > %q
fi
exit 0
`, initMarker)
	if err := os.WriteFile(filepath.Join(binDir, "bd"), []byte(fakeBd), 0o755); err != nil {
		t.Fatal(err)
	}

	// Zero of the four bd tables, but schema_migrations already exists with
	// a stalled non-zero cursor: a concurrent initializer's migration that
	// has made progress but not finished, or has crashed partway. The
	// schema readiness probe never succeeds either, matching a store that
	// is not yet queryable.
	fakeDolt := `#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
case "$query" in
  *"'issues'"*)
    printf 'cnt\n0\n'
    exit 0
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    printf 'cnt\n1\n'
    exit 0
    ;;
  *"schema_migrations"*)
    printf 'cur\n6\n'
    exit 0
    ;;
  *"FROM config"*)
    echo "table not found: config" >&2
    exit 1
    ;;
  *)
    exit 0
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(binDir, "dolt"), []byte(fakeDolt), 0o755); err != nil {
		t.Fatal(err)
	}

	// sleep_ms shells out to sleep, so stubbing it spends the retry budget
	// at no wall-clock cost.
	if err := os.WriteFile(filepath.Join(binDir, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runGCBeadsBdCommand(t, sanitizedBaseEnv(append(gcBeadsBdTestHomeEnv(t),
		"GC_CITY_PATH="+cityPath,
		"GC_DOLT_INIT_LOCK_DIR="+t.TempDir(),
		"PATH="+strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)),
	)...), script, "init", cityPath, "gc", "hq")
	out := stdout + stderr
	if err == nil {
		t.Fatalf("init should refuse to force-reinitialize a database with an advancing migration cursor, but it succeeded:\n%s", out)
	}

	for _, want := range []string{
		"refusing to initialize",
		"'hq'",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("refusal is not self-describing, missing %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "concurrent") && !strings.Contains(out, "migration") {
		t.Fatalf("refusal does not name a concurrent/in-progress migration, so it is indistinguishable from the unrelated count>0 refusal while triaging:\n%s", out)
	}
	if strings.Contains(out, "holds bd tables but its bd schema stayed unreadable across retries") {
		t.Fatalf("refusal reused the count>0 message for a store with zero bd tables, which misdescribes what is actually there:\n%s", out)
	}
	if strings.Contains(out, "missing bd schema; re-initializing") {
		t.Fatalf("init fell through to the destructive reinit instead of refusing:\n%s", out)
	}
	if _, statErr := os.Stat(initMarker); statErr == nil {
		argv, _ := os.ReadFile(initMarker)
		t.Fatalf("bd init ran despite the refusal, so the guard reported without preventing:\nargv:\n%s\noutput:\n%s", argv, out)
	}
}

// TestGcBeadsBdInitRefusesForcedReinitWhenCursorAdvancesBetweenClassificationAndForce
// pins the actual TOCTOU gap the deployer's integration gate caught after
// TestGcBeadsBdInitRefusesForcedReinitWhenMigrationCursorIsAdvancing shipped:
// that sibling test's fake dolt answers "schema_migrations exists with a
// stalled cursor" from op_init's very first classification read onward, so
// it never exercises the case where the store is genuinely empty AT
// classification time and only stops being empty afterward. Real wall-clock
// work happens between bd_runtime_store_holds_bd_tables's classification
// call and the destructive run_bd_init_pinned call that actually executes
// the force -- a second ensure_database_registered call and, when the
// database was freshly created, seed_fresh_managed_bd_version_witness both
// run in that gap -- during which a concurrent initializer can create
// schema_migrations and start advancing its cursor. This fake dolt counts
// calls to the schema_migrations existence probe and answers "does not
// exist" (genuinely fresh) on the first call but "exists, cursor stalled at
// 6" on every call after, simulating exactly that concurrent write landing
// inside the gap. op_init must revalidate immediately before forcing, not
// rely solely on the one classification read from earlier in the function.
func TestGcBeadsBdInitRefusesForcedReinitWhenCursorAdvancesBetweenClassificationAndForce(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".beads", "metadata.json"),
		[]byte(`{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	materializeBuiltinPacksForTest(t, cityPath)
	script := gcBeadsBdScriptPath(cityPath)

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// bd init exits 0 rather than failing, so a regression surfaces as this
	// test's own assertion rather than as an unrelated downstream error.
	initMarker := filepath.Join(t.TempDir(), "bd-init-ran")
	fakeBd := fmt.Sprintf(`#!/bin/sh
set -eu
if [ "${1:-}" = "init" ]; then
  printf '%%s\n' "$@" > %q
fi
exit 0
`, initMarker)
	if err := os.WriteFile(filepath.Join(binDir, "bd"), []byte(fakeBd), 0o755); err != nil {
		t.Fatal(err)
	}

	// The schema_migrations existence probe answers "does not exist" (the
	// store reads as genuinely empty) on its first call -- the
	// classification read at op_init's original call site -- and "exists,
	// with a stalled non-zero cursor" on every call after, simulating a
	// concurrent initializer that created and started advancing
	// schema_migrations during the gap between classification and the force
	// decision. Table count stays zero throughout: this models a migration
	// in progress that has not yet reached bd's own four tables, matching
	// the sibling advancing-cursor scenario. The config-table probe (which
	// backs bd_runtime_schema_ready) fails until bd init actually runs, then
	// succeeds -- so an unguarded op_init that forces the reinit anyway sees
	// its own force "work" (schema now reads ready) and exits 0 instead of
	// dying on an unrelated post-init verification failure. That keeps the
	// regression's signal on the one thing this test exists to catch: did
	// op_init revalidate immediately before forcing, or did it act on a
	// stale classification. A fix that revalidates before run_bd_init_pinned
	// never reaches bd init at all, so init_marker never exists and this
	// probe's gate never matters on the fixed path.
	existsCounterFile := filepath.Join(binDir, "schema-migrations-exists-calls")
	fakeDolt := fmt.Sprintf(`#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
counter_file=%q
init_marker=%q
case "$query" in
  *"'issues'"*)
    printf 'cnt\n0\n'
    exit 0
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    n=$(cat "$counter_file" 2>/dev/null || echo 0)
    n=$((n + 1))
    echo "$n" > "$counter_file"
    if [ "$n" -le 1 ]; then
      printf 'cnt\n0\n'
    else
      printf 'cnt\n1\n'
    fi
    exit 0
    ;;
  *"schema_migrations"*)
    printf 'cur\n6\n'
    exit 0
    ;;
  *"FROM config"*)
    if [ -f "$init_marker" ]; then
      printf 'cnt\n1\n'
      exit 0
    fi
    echo "table not found: config" >&2
    exit 1
    ;;
  *)
    exit 0
    ;;
esac
`, existsCounterFile, initMarker)
	if err := os.WriteFile(filepath.Join(binDir, "dolt"), []byte(fakeDolt), 0o755); err != nil {
		t.Fatal(err)
	}

	// sleep_ms shells out to sleep, so stubbing it spends any retry budget
	// at no wall-clock cost.
	if err := os.WriteFile(filepath.Join(binDir, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runGCBeadsBdCommand(t, sanitizedBaseEnv(append(gcBeadsBdTestHomeEnv(t),
		"GC_CITY_PATH="+cityPath,
		"GC_DOLT_INIT_LOCK_DIR="+t.TempDir(),
		"PATH="+strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)),
	)...), script, "init", cityPath, "gc", "hq")
	out := stdout + stderr
	if err == nil {
		t.Fatalf("init should refuse to force-reinitialize once revalidation finds the store no longer empty, but it succeeded:\n%s", out)
	}

	calls := 0
	if raw, readErr := os.ReadFile(existsCounterFile); readErr == nil {
		calls, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
	}
	if calls < 2 {
		t.Fatalf("schema_migrations existence probe was called only %d time(s); op_init classified the store as empty and forced reinit without ever revalidating immediately before the force decision, so this test did not exercise the classification-to-force race window:\n%s", calls, out)
	}

	for _, want := range []string{
		"refusing to initialize",
		"'hq'",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("refusal is not self-describing, missing %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "concurrent") && !strings.Contains(out, "migration") {
		t.Fatalf("refusal does not name a concurrent/in-progress migration, so it is indistinguishable from the unrelated count>0 refusal while triaging:\n%s", out)
	}
	if strings.Contains(out, "holds bd tables but its bd schema stayed unreadable across retries") {
		t.Fatalf("refusal reused the count>0 message for a store with zero bd tables, which misdescribes what is actually there:\n%s", out)
	}
	if _, statErr := os.Stat(initMarker); statErr == nil {
		argv, _ := os.ReadFile(initMarker)
		t.Fatalf("bd init ran despite the store no longer being empty by the time of the force decision, so a classification-time-only freshness check did not close the race:\nargv:\n%s\noutput:\n%s", argv, out)
	}
}

// TestGcBeadsBdInitVerifiedEmptyStoreInitializesWithoutForce pins the fix for
// ga-h8haz6 / ga-k8l7y9: once op_init's post-lock revalidation confirms the
// target database is genuinely empty (bd_runtime_store_holds_bd_tables
// answers bdTablesAbsent, not merely "undetermined"), the fall-through init
// must not run `bd init --force`. --force is bd's --reinit-local, and
// --reinit-local runs a writable, 5-second-bounded countExistingIssues
// preflight that migrates a cursor-0 database and can be cut mid-migration on
// a loaded host -- the #5920 shared-store gate then refuses bd's own main
// open on the resulting partial schema (a random vNN < v66). There is
// nothing on a verified-empty store for --force to protect: bd's own
// local-data guard is the only thing --force was getting past, and it is gc's
// own pre-seeded metadata.json stub that trips that guard. Setting the stub
// aside before a PLAIN bd init clears the guard without ever invoking the
// destructive reinit preflight.
//
// Fails today: op_init still runs the fall-through `run_bd_init_pinned`
// unconditionally with the force flag the classification set, so the
// recorded invocation shows metadata.json still present ("metadata=yes") and
// argv carrying --force, not the plain "init --quiet --server -p gc
// --database hq" this test requires.
func TestGcBeadsBdInitVerifiedEmptyStoreInitializesWithoutForce(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".beads", "metadata.json"),
		[]byte(`{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	materializeBuiltinPacksForTest(t, cityPath)
	script := gcBeadsBdScriptPath(cityPath)

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(binDir, "sleep"), "#!/bin/sh\nexit 0\n")

	// The fake bd records, for every `init` invocation, whether
	// .beads/metadata.json existed at that moment and the full argv it ran
	// with, then flips readyMarker so the config-table probe backing
	// bd_runtime_schema_ready starts succeeding -- standing in for a real bd
	// init that actually created the schema.
	stateFile := filepath.Join(t.TempDir(), "bd-init-state")
	readyMarker := filepath.Join(t.TempDir(), "config-ready")
	fakeBd := filepath.Join(binDir, "bd")
	fakeBdScript := fmt.Sprintf(`#!/bin/sh
set -eu
case "${1:-}" in
  init)
    if [ -f "$BEADS_DIR/metadata.json" ]; then
      printf 'metadata=yes args=%%s\n' "$*" >> %q
    else
      printf 'metadata=no args=%%s\n' "$*" >> %q
    fi
    touch %q
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, stateFile, stateFile, readyMarker)
	if err := os.WriteFile(fakeBd, []byte(fakeBdScript), 0o755); err != nil {
		t.Fatal(err)
	}

	// The database is registered and genuinely empty throughout: zero bd
	// tables, and no schema_migrations table ever -- not "stalled", not
	// "settled", never created at all -- matching a store gc CREATE
	// DATABASE'd a moment ago. Both op_init's classification read and its
	// post-lock revalidation read see the same unchanging answer: there is
	// no concurrent writer in this scenario, only the TOCTOU window itself.
	fakeDolt := filepath.Join(binDir, "dolt")
	fakeDoltScript := fmt.Sprintf(`#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
case "$query" in
  *"'issues'"*)
    printf 'cnt\n0\n'
    exit 0
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    printf 'cnt\n0\n'
    exit 0
    ;;
  *"schema_migrations"*)
    printf 'cur\n0\n'
    exit 0
    ;;
  *"FROM config"*)
    if [ -f %q ]; then
      printf 'cnt\n1\n'
      exit 0
    fi
    echo "table not found: config" >&2
    exit 1
    ;;
  *)
    exit 0
    ;;
esac
`, readyMarker)
	if err := os.WriteFile(fakeDolt, []byte(fakeDoltScript), 0o755); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runGCBeadsBdCommand(t, sanitizedBaseEnv(append(gcBeadsBdTestHomeEnv(t),
		"GC_CITY_PATH="+cityPath,
		"GC_DOLT_INIT_LOCK_DIR="+t.TempDir(),
		"PATH="+strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)),
	)...), script, "init", cityPath, "gc", "hq")
	out := stdout + stderr
	if err != nil {
		t.Fatalf("init on a verified-empty store should succeed, got error %v:\n%s", err, out)
	}

	stateData, readErr := os.ReadFile(stateFile)
	if readErr != nil {
		t.Fatalf("read init state: %v", readErr)
	}
	gotState := string(stateData)
	if !strings.Contains(gotState, "metadata=no") {
		t.Fatalf("bd init ran with metadata.json still present; the stub must be set aside before a plain init on a verified-empty store:\n%s", gotState)
	}
	if !strings.Contains(gotState, "args=init --quiet --server -p gc --database hq") {
		t.Fatalf("bd init did not run as a plain init with the expected flags:\n%s", gotState)
	}
	if strings.Contains(gotState, "--force") || strings.Contains(gotState, "--reinit-local") {
		t.Fatalf("bd init ran with --force/--reinit-local against a verified-empty store; there is nothing there for --force to protect, and --reinit-local is what triggers bd's 5s writable countExistingIssues preflight (#5920):\n%s", gotState)
	}

	if _, statErr := os.Stat(filepath.Join(cityPath, ".beads", "metadata.json.gc-init-stub")); statErr == nil {
		t.Fatalf("metadata.json.gc-init-stub left behind after a successful plain init; it must be removed once bd init succeeds")
	}
}

// TestGcBeadsBdInitRestoresMetadataStubWhenPlainInitFails pins the failure
// side of the same fix: the helper that sets gc's pre-seeded metadata.json
// stub aside before a plain bd init over a verified-empty store must restore
// that stub if the plain init fails, rather than leaving the scope with no
// metadata.json at all -- which would erase the only on-disk record of this
// scope's topology (backend/dolt_mode/dolt_database) for every later probe in
// this function and for any other process that reads this scope.
//
// Fails today for the same reason the success-path sibling does: op_init has
// no stub-aside step at all, so the recorded bd init invocation shows
// metadata.json still present and argv carrying --force, not the plain,
// metadata-absent invocation this test requires.
func TestGcBeadsBdInitRestoresMetadataStubWhenPlainInitFails(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	originalMetadata := []byte(`{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`)
	metadataPath := filepath.Join(cityPath, ".beads", "metadata.json")
	if err := os.WriteFile(metadataPath, originalMetadata, 0o644); err != nil {
		t.Fatal(err)
	}

	materializeBuiltinPacksForTest(t, cityPath)
	script := gcBeadsBdScriptPath(cityPath)

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(binDir, "sleep"), "#!/bin/sh\nexit 0\n")

	// Same metadata-presence/argv recording as the success-path sibling, but
	// the plain init fails outright -- standing in for a real bd init that
	// dies partway through (disk full, killed, a bug in bd itself). The
	// helper under test must restore the stub on this path too, not only on
	// success.
	stateFile := filepath.Join(t.TempDir(), "bd-init-state")
	fakeBd := filepath.Join(binDir, "bd")
	fakeBdScript := fmt.Sprintf(`#!/bin/sh
set -eu
case "${1:-}" in
  init)
    if [ -f "$BEADS_DIR/metadata.json" ]; then
      printf 'metadata=yes args=%%s\n' "$*" >> %q
    else
      printf 'metadata=no args=%%s\n' "$*" >> %q
    fi
    exit 1
    ;;
  *)
    exit 0
    ;;
esac
`, stateFile, stateFile)
	if err := os.WriteFile(fakeBd, []byte(fakeBdScript), 0o755); err != nil {
		t.Fatal(err)
	}

	// Genuinely empty store, identical to the success-path sibling: this
	// exercises the failure branch of the same over-verified-empty path, not
	// a different classification.
	fakeDolt := filepath.Join(binDir, "dolt")
	fakeDoltScript := `#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
case "$query" in
  *"'issues'"*)
    printf 'cnt\n0\n'
    exit 0
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    printf 'cnt\n0\n'
    exit 0
    ;;
  *"schema_migrations"*)
    printf 'cur\n0\n'
    exit 0
    ;;
  *"FROM config"*)
    echo "table not found: config" >&2
    exit 1
    ;;
  *)
    exit 0
    ;;
esac
`
	if err := os.WriteFile(fakeDolt, []byte(fakeDoltScript), 0o755); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runGCBeadsBdCommand(t, sanitizedBaseEnv(append(gcBeadsBdTestHomeEnv(t),
		"GC_CITY_PATH="+cityPath,
		"GC_DOLT_INIT_LOCK_DIR="+t.TempDir(),
		"PATH="+strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)),
	)...), script, "init", cityPath, "gc", "hq")
	out := stdout + stderr
	if err == nil {
		t.Fatalf("init should fail when the plain bd init over a verified-empty store fails, but it succeeded:\n%s", out)
	}
	if !strings.Contains(out, "bd init failed for") {
		t.Fatalf("failure does not name the bd init failure it hit:\n%s", out)
	}

	stateData, readErr := os.ReadFile(stateFile)
	if readErr != nil {
		t.Fatalf("read init state: %v", readErr)
	}
	gotState := string(stateData)
	if !strings.Contains(gotState, "metadata=no") {
		t.Fatalf("bd init ran with metadata.json still present; the stub must be set aside before a plain init even on the path that goes on to fail:\n%s", gotState)
	}
	if strings.Contains(gotState, "--force") || strings.Contains(gotState, "--reinit-local") {
		t.Fatalf("bd init ran with --force/--reinit-local against a verified-empty store:\n%s", gotState)
	}

	restored, statErr := os.ReadFile(metadataPath)
	if statErr != nil {
		t.Fatalf("metadata.json missing after a failed plain init; the aside copy must be restored so the scope is not left without any metadata: %v", statErr)
	}
	if !bytes.Equal(restored, originalMetadata) {
		t.Fatalf("restored metadata.json does not match the original byte-for-byte:\noriginal: %s\nrestored: %s", originalMetadata, restored)
	}

	if _, statErr := os.Stat(metadataPath + ".gc-init-stub"); statErr == nil {
		t.Fatalf("metadata.json.gc-init-stub left behind after restoring; the aside copy must be removed once it is moved back")
	}
}

// TestGcBeadsBdScriptDocumentsSchemaSettleTimeoutOverride pins the exit
// contract's requirement that wait_for_bd_runtime_schema's wall-clock hard
// cap has an env override, and that the override is documented in the
// script's own header block the way every other GC_DOLT_*_TIMEOUT_MS
// variable already is (GC_DOLT_LOCK_RELEASE_TIMEOUT_MS,
// GC_DOLT_CONCURRENT_START_READY_TIMEOUT_MS). Deliberately does not drive
// the cap with real wall-clock timing — that would make the suite slow and
// flaky for no behavioral benefit over the stall/advance tests above; this
// only checks the override exists and is wired in.
func TestGcBeadsBdScriptDocumentsSchemaSettleTimeoutOverride(t *testing.T) {
	src := readGCBeadsBdScript(t)

	headerEnd := strings.Index(src, "\nset -e")
	if headerEnd == -1 {
		t.Fatalf("could not locate end of script header comment block")
	}
	header := src[:headerEnd]
	if !strings.Contains(header, "GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS") {
		t.Fatalf("script header does not document GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS, unlike every other GC_DOLT_*_TIMEOUT_MS override:\n%s", header)
	}

	waitForSchema := extractShellFunction(t, src, "wait_for_bd_runtime_schema")
	if !strings.Contains(waitForSchema, "GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS") {
		t.Fatalf("wait_for_bd_runtime_schema does not read GC_DOLT_SCHEMA_SETTLE_TIMEOUT_MS, so the documented override in the header has no effect:\n%s", waitForSchema)
	}
	if !strings.Contains(waitForSchema, "120000") {
		t.Fatalf("wait_for_bd_runtime_schema does not default the hard cap to >=120s (120000ms), the minimum the exit contract requires:\n%s", waitForSchema)
	}
}

// TestGcBeadsBdInitConcurrentInvocationsDoNotBothForceReinit drives two real
// op_init invocations against the same target Dolt database concurrently, as
// separate OS processes, rather than the single-process call-counter
// sequencing every other test in this file uses (including
// TestGcBeadsBdInitRefusesForcedReinitWhenCursorAdvancesBetweenClassificationAndForce
// above, which closes the gap between op_init's OWN revalidation and its OWN
// force call within one process). That single-process fix does nothing for
// this shape of race: nothing today serializes two SEPARATE op_init
// processes against each other. Each classifies the same, still genuinely
// empty database as absent, each revalidates against that same still-empty
// database immediately before forcing, and each proceeds to force — because
// neither process's revalidation can observe the other process's in-flight
// force until that force has actually completed and mutated visible state.
// Two concurrent `bd init --force` calls against one live database is the
// corruption this whole guard exists to prevent (gastownhall/beads#4566).
//
// The two processes' fake dolt binaries share one on-disk "has anything
// forced yet" marker, so a force by either process becomes visible, as
// "present", to whichever process next queries after that force lands — the
// same signal a real Dolt server would give a second initializer once the
// first's `bd init` has actually created the schema. Pre-fix, both processes
// still race past that signal: revalidation only re-checks currently visible
// state, so if neither process's revalidation query happens to land after
// the other's force, both see "still empty" and both force anyway. Post-fix,
// a lock around the revalidate-through-force critical section should
// serialize the two processes so the second one's revalidation cannot run
// until the first one's force has already landed and mutated the shared
// marker — at which point the second correctly reads "present" and refuses,
// and exactly one of the two ever forces.
//
// The 150ms sleep in the fake dolt's schema_migrations-existence handler
// (hit twice per process: once during classification, once during
// revalidation) is deliberate. Without it, two freshly started OS processes
// racing through a handful of stubbed, near-instant queries would overlap
// only by luck, making the test flaky in either direction — including
// "passing" pre-fix for the wrong reason, if process B never gets far enough
// to query anything until after process A has already finished and forced.
// The sleep widens every dolt round trip enough that both processes are
// reliably still in-flight, concurrently, through their own classification
// and revalidation, regardless of OS scheduling jitter — turning a
// probabilistic race into a deterministic one.
func TestGcBeadsBdInitConcurrentInvocationsDoNotBothForceReinit(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available; skipping shell-function test")
	}

	sharedDir := t.TempDir()
	forcedMarker := filepath.Join(sharedDir, "forced")
	markerA := filepath.Join(sharedDir, "bd-init-ran-a")
	markerB := filepath.Join(sharedDir, "bd-init-ran-b")

	binDir := filepath.Join(sharedDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Every bd init call records its own process's argv (via $INIT_MARKER,
	// set differently per process below) and marks the shared database as
	// forced, so a query landing after this point reads "present" no matter
	// which of the two processes' dolt stub invocations answers it.
	fakeBd := fmt.Sprintf(`#!/bin/sh
set -eu
if [ "${1:-}" = "init" ]; then
  printf '%%s\n' "$@" > "$INIT_MARKER"
  : > %q
fi
exit 0
`, forcedMarker)
	if err := os.WriteFile(filepath.Join(binDir, "bd"), []byte(fakeBd), 0o755); err != nil {
		t.Fatal(err)
	}

	// Dispatches on the query text following -q, exactly like the other
	// fakes in this file. Answers reflect "empty" until forcedMarker exists,
	// then "present" (four tables, a migrations row, a readable config
	// table) from then on — regardless of which process's stub is asked.
	fakeDolt := fmt.Sprintf(`#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
case "$query" in
  *"'issues'"*)
    if [ -e %q ]; then
      printf 'cnt\n4\n'
    else
      printf 'cnt\n0\n'
    fi
    exit 0
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    sleep 0.15
    if [ -e %q ]; then
      printf 'cnt\n1\n'
    else
      printf 'cnt\n0\n'
    fi
    exit 0
    ;;
  *"schema_migrations"*)
    printf 'cur\n6\n'
    exit 0
    ;;
  *"FROM config"*)
    if [ -e %q ]; then
      exit 0
    fi
    echo "table not found: config" >&2
    exit 1
    ;;
  *)
    exit 0
    ;;
esac
`, forcedMarker, forcedMarker, forcedMarker)
	if err := os.WriteFile(filepath.Join(binDir, "dolt"), []byte(fakeDolt), 0o755); err != nil {
		t.Fatal(err)
	}

	newCity := func() string {
		t.Helper()
		cityPath := t.TempDir()
		if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cityPath, ".beads", "metadata.json"),
			[]byte(`{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		materializeBuiltinPacksForTest(t, cityPath)
		return cityPath
	}
	// Separate cities (as two worktrees of the same checkout would have),
	// but the same target dolt_database ("hq") — the shape that actually
	// bit the failing job: independent initializers, one shared backing
	// store.
	cityA := newCity()
	cityB := newCity()
	scriptA := gcBeadsBdScriptPath(cityA)
	scriptB := gcBeadsBdScriptPath(cityB)

	pathEnv := "PATH=" + strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator))
	// One lock directory shared by both processes, so they contend on the
	// same per-database lock file without touching the host-wide default.
	lockDir := filepath.Join(sharedDir, "locks")

	newCmd := func(script, cityPath, initMarker string) *exec.Cmd {
		cmd := exec.Command(script, "init", cityPath, "gc", "hq")
		cmd.Env = sanitizedBaseEnv(append(gcBeadsBdTestHomeEnv(t),
			"GC_CITY_PATH="+cityPath,
			pathEnv,
			"GC_DOLT_INIT_LOCK_DIR="+lockDir,
			"INIT_MARKER="+initMarker,
		)...)
		return cmd
	}

	cmdA := newCmd(scriptA, cityA, markerA)
	cmdB := newCmd(scriptB, cityB, markerB)
	var outA, errA, outB, errB bytes.Buffer
	cmdA.Stdout, cmdA.Stderr = &outA, &errA
	cmdB.Stdout, cmdB.Stderr = &outB, &errB

	// Started back-to-back, not sequenced: the sleep inside the dolt stub
	// (not any coordination here) is what guarantees the overlap this test
	// depends on.
	if err := cmdA.Start(); err != nil {
		t.Fatalf("start process A: %v", err)
	}
	if err := cmdB.Start(); err != nil {
		t.Fatalf("start process B: %v", err)
	}
	waitErrA := cmdA.Wait()
	waitErrB := cmdB.Wait()

	forcedCount := 0
	var forcedBy []string
	if _, statErr := os.Stat(markerA); statErr == nil {
		forcedCount++
		forcedBy = append(forcedBy, "A")
	}
	if _, statErr := os.Stat(markerB); statErr == nil {
		forcedCount++
		forcedBy = append(forcedBy, "B")
	}

	if forcedCount > 1 {
		t.Fatalf("both concurrent op_init processes force-reinitialized the same database (forced by: %v); "+
			"only one process's revalidation should ever be allowed to observe \"still empty\" immediately before forcing — "+
			"the other must see the first process's force and refuse\n"+
			"process A (err=%v):\nstdout:\n%s\nstderr:\n%s\n"+
			"process B (err=%v):\nstdout:\n%s\nstderr:\n%s",
			forcedBy,
			waitErrA, outA.String(), errA.String(),
			waitErrB, outB.String(), errB.String())
	}
	if forcedCount == 0 {
		t.Fatalf("neither concurrent op_init process force-reinitialized the database; the test's fakes did not exercise the force path at all\n"+
			"process A (err=%v):\nstdout:\n%s\nstderr:\n%s\n"+
			"process B (err=%v):\nstdout:\n%s\nstderr:\n%s",
			waitErrA, outA.String(), errA.String(),
			waitErrB, outB.String(), errB.String())
	}
}

// gcBeadsBdFailsClosedCity writes the canonical pre-seeded server-mode scope
// (metadata.json naming "hq") the two undetermined-emptiness tests below run
// against, and returns its path and the materialized provider script.
func gcBeadsBdFailsClosedCity(t *testing.T) (cityPath, script string) {
	t.Helper()
	cityPath = t.TempDir()
	for _, d := range []string{".gc", ".beads"} {
		if err := os.MkdirAll(filepath.Join(cityPath, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".beads", "metadata.json"),
		[]byte(`{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	materializeBuiltinPacksForTest(t, cityPath)
	return cityPath, gcBeadsBdScriptPath(cityPath)
}

// gcBeadsBdCountQueryDolt writes a dolt stub whose bd-table count (the
// 'issues' IN-list query) fails like a timed-out server for the first
// failBudget queries and answers zero afterwards; every 'issues' count query
// is appended to countLog. The schema_migrations existence probes always
// answer zero, so a store whose table count reads zero is verified empty, and
// every other query is answered with the body of the config probe: until
// ready exists, "table not found: config" (a schema-less database), and
// nothing after.
func gcBeadsBdCountQueryDolt(t *testing.T, binDir, countLog string, failBudget int, ready string) {
	t.Helper()
	seenFile := filepath.Join(filepath.Dir(countLog), "count-seen")
	writeExecutable(t, filepath.Join(binDir, "dolt"), fmt.Sprintf(`#!/bin/sh
set -eu
query=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "-q" ]; then
    query="$arg"
    break
  fi
  prev="$arg"
done
case "$query" in
  *"IN ('issues',"*)
    printf '%%s\n' "$query" >> %q
    seen=0
    if [ -f %q ]; then
      seen=$(cat %q)
    fi
    seen=$((seen + 1))
    printf '%%s\n' "$seen" > %q
    if [ "$seen" -le %d ]; then
      echo "query timed out" >&2
      exit 1
    fi
    printf 'cnt\n0\n'
    exit 0
    ;;
  *"information_schema.tables"*"schema_migrations"*)
    printf 'cnt\n0\n'
    exit 0
    ;;
  *"FROM config"*)
    if [ -f %q ]; then
      printf 'cnt\n1\n'
      exit 0
    fi
    echo "table not found: config" >&2
    exit 1
    ;;
  *)
    exit 0
    ;;
esac
`, countLog, seenFile, seenFile, seenFile, failBudget, ready))
}

// TestGcBeadsBdInitFailsClosedWhenBdTableCountIsUndetermined pins the
// fail-closed half of gastownhall/gascity#6631: a registered database whose
// bd schema probe fails and whose bd-table count cannot be read is not proven
// empty, so op_init must refuse rather than run bd's destructive
// `bd init --force` (--reinit-local) over it. The classification stage may
// defer (its answer is re-read under the init lock before anything runs),
// but the revalidation under the exclusive lock is the single authority: it
// retries the probe a bounded number of times and then dies, leaving
// metadata.json in place, never invoking bd init, and releasing the lock it
// died holding.
func TestGcBeadsBdInitFailsClosedWhenBdTableCountIsUndetermined(t *testing.T) {
	requireFlockForTest(t)
	cityPath, script := gcBeadsBdFailsClosedCity(t)

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(binDir, "sleep"), "#!/bin/sh\nexit 0\n")

	stateFile := filepath.Join(t.TempDir(), "bd-init-state")
	fakeBd := filepath.Join(binDir, "bd")
	writeExecutable(t, fakeBd, fmt.Sprintf(`#!/bin/sh
set -eu
case "${1:-}" in
  init)
    printf 'args=%%s\n' "$*" >> %q
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, stateFile))

	// The server answers, the database is registered, bd's config table is
	// absent, and the bd-table count query never answers: there is no
	// evidence the database is empty, on any attempt.
	countLog := filepath.Join(t.TempDir(), "count-queries.log")
	ready := filepath.Join(t.TempDir(), "config-ready")
	gcBeadsBdCountQueryDolt(t, binDir, countLog, 1000, ready)

	lockDir := t.TempDir()
	stdout, stderr, err := runGCBeadsBdCommand(t, sanitizedBaseEnv(append(gcBeadsBdTestHomeEnv(t),
		"GC_CITY_PATH="+cityPath,
		"GC_DOLT_INIT_LOCK_DIR="+lockDir,
		"PATH="+strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)),
	)...), script, "init", cityPath, "gc", "hq")
	out := stdout + stderr

	if err == nil {
		t.Fatalf("init over a database with an undetermined bd-table count should fail closed, got success:\n%s", out)
	}
	// A plain init that runs before a later die would also leave err != nil;
	// the guard has to prevent the bd init call itself, not just fail after
	// it. The state file's absence is that proof.
	if stateData, readErr := os.ReadFile(stateFile); readErr == nil {
		t.Fatalf("bd init ran over a database whose emptiness could not be established; it must fail closed:\nbd init calls:\n%s\nscript output:\n%s", stateData, out)
	} else if !os.IsNotExist(readErr) {
		t.Fatalf("read bd init state: %v", readErr)
	}
	// The refusal names the read that kept failing, so an operator can tell
	// a catalog that does not answer from an unreadable schema_migrations.
	for _, want := range []string{
		"'hq'",
		"could not be proven empty (the bd-table count query gave no count)",
		"refusing to initialize",
		"data-safety",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("refusal is not self-describing, missing %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{
		"proceeding on the earlier classification",
		"reinitializing on an unverified schema probe",
	} {
		if strings.Contains(out, banned) {
			t.Fatalf("the undetermined probe must defer to the locked revalidation, not warn-and-proceed (%q):\n%s", banned, out)
		}
	}
	if _, statErr := os.Stat(filepath.Join(cityPath, ".beads", "metadata.json")); statErr != nil {
		t.Fatalf("the pre-seeded metadata.json must be left in place by the refusal: %v", statErr)
	}
	// One first-stage read plus three revalidation attempts: the retry loop
	// under the lock must run out of attempts, not fold "unknown" into
	// "empty" after the first try.
	countData, readErr := os.ReadFile(countLog)
	if readErr != nil {
		t.Fatalf("read count queries: %v", readErr)
	}
	if got := strings.Count(string(countData), "\n"); got != 4 {
		t.Fatalf("bd-table count queries = %d, want 4 (one first-stage read plus three revalidation attempts):\n%s", got, countData)
	}
	// gc's error matchers must not mistake the refusal for a retryable or
	// benign outcome: it is a hard stop whose remedy is an operator or a
	// later retry once the server answers, never another init right now.
	refusal := errors.New(out)
	if shouldRetryExecBdInit(refusal) {
		t.Fatalf("shouldRetryExecBdInit must not retry the fail-closed refusal:\n%s", out)
	}
	if isBdAlreadyInitializedError(refusal) {
		t.Fatalf("isBdAlreadyInitializedError must not treat the fail-closed refusal as success:\n%s", out)
	}
	if isBdInitDirtyTablesError(refusal) {
		t.Fatalf("isBdInitDirtyTablesError must not start the commit-and-retry recovery on the fail-closed refusal:\n%s", out)
	}
	// The refusal dies while holding the exclusive init lock; the process
	// exit must have released it, or every later initializer would time out
	// on a lock nobody holds. The lock file is opened without O_CREATE, so
	// the claim below cannot pass on a file this test made: the run must
	// have taken the lock in the first place.
	lockFile, openErr := os.OpenFile(filepath.Join(lockDir, "hq.lock"), os.O_RDWR, 0)
	if openErr != nil {
		t.Fatalf("open the init lock file (the revalidation under the lock must have created it): %v", openErr)
	}
	t.Cleanup(func() { _ = lockFile.Close() })
	if lockErr := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); lockErr != nil {
		t.Fatalf("init lock still held after the failed run (a die under the lock must release it via process exit): %v", lockErr)
	}
}

// TestGcBeadsBdInitRetriesUndeterminedEmptinessThenInitializesPlainly pins the
// other half of the same contract: a transiently unreadable count is retried
// under the init lock, and once it answers zero bd tables with no
// schema_migrations history, the store is verified empty and the fall-through
// init is the plain pinned bd init with gc's metadata stub set aside — never
// bd's destructive --force/--reinit-local.
func TestGcBeadsBdInitRetriesUndeterminedEmptinessThenInitializesPlainly(t *testing.T) {
	requireFlockForTest(t)
	cityPath, script := gcBeadsBdFailsClosedCity(t)

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(binDir, "sleep"), "#!/bin/sh\nexit 0\n")

	// The fake bd records, for every `init` invocation, whether
	// .beads/metadata.json existed at that moment and the full argv, then
	// flips readyMarker so the config-table probe starts succeeding —
	// standing in for a real bd init that created the schema.
	stateFile := filepath.Join(t.TempDir(), "bd-init-state")
	readyMarker := filepath.Join(t.TempDir(), "config-ready")
	fakeBd := filepath.Join(binDir, "bd")
	writeExecutable(t, fakeBd, fmt.Sprintf(`#!/bin/sh
set -eu
case "${1:-}" in
  init)
    if [ -f "$BEADS_DIR/metadata.json" ]; then
      printf 'metadata=yes args=%%s\n' "$*" >> %q
    else
      printf 'metadata=no args=%%s\n' "$*" >> %q
    fi
    touch %q
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, stateFile, stateFile, readyMarker))

	// The count fails for the first-stage read and the first revalidation
	// attempt, then answers zero: a store that was always empty behind a
	// blip.
	countLog := filepath.Join(t.TempDir(), "count-queries.log")
	gcBeadsBdCountQueryDolt(t, binDir, countLog, 2, readyMarker)

	stdout, stderr, err := runGCBeadsBdCommand(t, sanitizedBaseEnv(append(gcBeadsBdTestHomeEnv(t),
		"GC_CITY_PATH="+cityPath,
		"GC_DOLT_INIT_LOCK_DIR="+t.TempDir(),
		"PATH="+strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)),
	)...), script, "init", cityPath, "gc", "hq")
	out := stdout + stderr
	if err != nil {
		t.Fatalf("init over a store that answers empty on retry should succeed, got error %v:\n%s", err, out)
	}

	stateData, readErr := os.ReadFile(stateFile)
	if readErr != nil {
		t.Fatalf("read init state: %v", readErr)
	}
	gotState := string(stateData)
	if got := strings.Count(gotState, "args="); got != 1 {
		t.Fatalf("bd init invocations = %d, want exactly 1:\n%s", got, gotState)
	}
	if !strings.Contains(gotState, "metadata=no args=init --quiet --server -p gc --database hq") {
		t.Fatalf("bd init must be the plain pinned init with gc's metadata stub set aside:\n%s", gotState)
	}
	if strings.Contains(gotState, "--force") || strings.Contains(gotState, "--reinit-local") {
		t.Fatalf("bd init ran with --force/--reinit-local over a store the locked revalidation just verified empty:\n%s", gotState)
	}
	if _, statErr := os.Stat(filepath.Join(cityPath, ".beads", "metadata.json.gc-init-stub")); statErr == nil {
		t.Fatalf("metadata.json.gc-init-stub left behind after a successful plain init; it must be removed once bd init succeeds")
	}
	countData, readErr := os.ReadFile(countLog)
	if readErr != nil {
		t.Fatalf("read count queries: %v", readErr)
	}
	if got := strings.Count(string(countData), "\n"); got != 3 {
		t.Fatalf("bd-table count queries = %d, want 3 (one first-stage read, one failed revalidation attempt, one that answers zero):\n%s", got, countData)
	}
}

// TestGcBeadsBdServerInitArgvNeverCarriesForce is the static guard for the
// issue's first requested outcome: no server-mode bd init the provider script
// issues may carry bd's destructive reinit flags. With the fail-closed
// revalidation in place, nothing can reach a forced init, so the arm is gone
// entirely — which is what makes this assertion possible: a dead --force
// branch kept "just in case" would put the destructive argv back one edited
// condition away.
func TestGcBeadsBdServerInitArgvNeverCarriesForce(t *testing.T) {
	src := readGCBeadsBdScript(t)
	for _, fn := range []string{"run_bd_init_pinned", "run_bd_init_pinned_over_verified_empty"} {
		body := extractShellFunction(t, src, fn)
		if strings.Contains(body, "--force") || strings.Contains(body, "--reinit-local") {
			t.Fatalf("%s must not carry --force/--reinit-local: every server-mode init is either plain or runs over a store reconfirmed empty under the init lock, and a verified-empty store has nothing for bd's destructive reinit preflight to protect (gastownhall/gascity#6631):\n%s", fn, body)
		}
	}
}
