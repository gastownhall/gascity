package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/supervisor"
	beadslib "github.com/steveyegge/beads"
)

// A city whose database bd refuses until an operator migrates it must not be
// parked for the structural hour: the operator migrates out of band, so the
// supervisor re-checks it every minute and the city starts about a minute
// after the last database is migrated (#9890 and #9897 on the 1.5.x line,
// #10461 on 1.6). These tests use only what gc had before the re-check, so
// they fail, rather than fail to build, without it.

// wantOperatorRecheck is the re-check interval for a database that waits for
// an operator (the re-check interval of gc 1.5.2).
const wantOperatorRecheck = time.Minute

// bd's schema refusals as bd 1.5.1, the bd gc pins, prints them: verbatim
// from beads v1.5.1 internal/storage/schema/schema.go SchemaBehindError,
// which the linked library does not export. The texts are the same from bd
// 1.4.0 through 1.5.1; the bd 1.4 rows below differ only in the schema bd
// 1.4 expects (v74).
const (
	bd15BehindRefusal = "schema version mismatch: database is at v66, binary expects v75; bd does not migrate a database without explicit consent — run `bd migrate schema` in that workspace to migrate, keep using a bd release that matches schema v66, or set BD_IGNORE_SCHEMA_SKEW=1 to open it anyway (queries that need what the pending migrations add still fail)"

	bd15BehindRemoteRefusal = "schema version mismatch: database is at v66, binary expects v75; bd does not migrate a database without explicit consent — this proxied-server workspace's database syncs with a Dolt remote, so the bare `bd migrate schema` refuses here: run `bd migrate schema --force` on ONE clone of that remote only, keep using a bd release that matches schema v66, or set BD_IGNORE_SCHEMA_SKEW=1 to open it anyway (queries that need what the pending migrations add still fail)"

	bd15GatewayRefusal = "schema version mismatch: database is at v66, binary expects v75; the gateway server owns this database's schema and bd never migrates it — ask the server administrator to upgrade the database, or keep using a bd release that matches schema v66"

	bd14BehindRefusal = "schema version mismatch: database is at v66, binary expects v74; bd does not migrate a database without explicit consent — run `bd migrate schema` in that workspace to migrate, keep using a bd release that matches schema v66, or set BD_IGNORE_SCHEMA_SKEW=1 to open it anyway (queries that need what the pending migrations add still fail)"

	// bd14ConsentJSON and bd14ConsentHuman are bd 1.4's consent refusals of
	// an embedded store (beads v1.4.0-rc.4 migrate_consent.go), as gc 1.5.x
	// pinned them.
	bd14ConsentJSON  = `exit status 1: {"error": "database schema is at v66; this bd requires v74 (8 pending migration(s)), and bd no longer migrates a database without explicit consent", "migrate_consent": {}}`
	bd14ConsentHuman = "exit status 1: This database is at schema v66; this bd release uses schema v74.\nbd no longer upgrades a database automatically (see the release notes)."

	// bdServerModeStartFailure is how a server-mode city's refused start
	// reaches the supervisor (#10461): the provider-owned start op's `bd ping`
	// refuses the city's database.
	bdServerModeStartFailure = "init: provider-owned bead store: provider-owned beads start: Error: failed to open database: " + bd15BehindRefusal
)

// bdSharedServerGateRefusalForTest is the remote-migrate gate's refusal to
// auto-apply a migration to a shared server database, as bd 1.5.1 prints it.
// Its body quotes "schema version mismatch".
func bdSharedServerGateRefusalForTest(t *testing.T) string {
	t.Helper()
	text := "Error: " + (&beadslib.RemoteMigrateGateError{CurrentVersion: 74, LatestVersion: 75, Pending: 1, Decision: "shared-no-remote", Shared: true}).UserMessage()
	if !strings.Contains(text, `"schema version mismatch"`) {
		t.Fatalf("the shared server gate's body no longer quotes \"schema version mismatch\"; this row no longer proves the wording it was added for:\n%s", text)
	}
	return text
}

// TestInitFailureBackoffDelayRechecksADatabaseThatWaitsForAnOperator pins the
// retry interval of each bd schema refusal the supervisor can record, in bd
// 1.5's words and in bd 1.4's: a pending migration and a database ahead of
// the city's bd re-check every minute, whatever the failure count; a schema a
// gateway owns, a database past the linked library and #4484's older skew
// stay structural; the remote-migrate gate's stops, which no migration
// answers, keep the transient backoff they always had.
func TestInitFailureBackoffDelayRechecksADatabaseThatWaitsForAnOperator(t *testing.T) {
	linked, _ := beads.PinnedSchemaCursors()
	consent := &beadslib.MigrateConsentError{CurrentVersion: 74, LatestVersion: 75, Pending: 1}
	gate := func(decision, fallback string) string {
		return "Error: " + (&beadslib.RemoteMigrateGateError{CurrentVersion: 74, LatestVersion: 75, Pending: 1, Decision: decision, FallbackReason: fallback, SkewVersions: []int{75}}).UserMessage()
	}
	skew := func(database, knows int) string {
		return "init: provider-owned bead store: provider-owned beads start: Error: failed to open database: " + (&beadslib.SchemaSkewError{DBVersion: database, BinaryVersion: knows}).Error()
	}
	const (
		recheck    = "re-check"
		structural = "structural"
		transient  = "transient"
	)
	tests := []struct {
		name string
		msg  string
		want string
	}{
		{"bd 1.5 server-mode read refusal (#10461)", bdServerModeStartFailure, recheck},
		{"bd 1.5 proxied read refusal", "init: init city beads: provider-owned beads start: Error: failed to open uow provider: uow: init schema: " + bd15BehindRefusal, recheck},
		{"bd 1.5 read refusal of a remote-backed proxied database (--force)", "init: " + bd15BehindRemoteRefusal, recheck},
		{"bd 1.5 consent refusal, error text", "init: " + consent.Error(), recheck},
		{"bd 1.5 consent refusal, as bd prints it", "init: " + "Error: " + consent.UserMessage(), recheck},
		{"bd 1.5 shared server gate, whose body quotes schema version mismatch", "init: " + bdSharedServerGateRefusalForTest(t), recheck},
		{"bd 1.5 remote-backed gate", "init: " + gate("", ""), recheck},
		{"bd 1.4 server-mode read refusal", "init: provider-owned bead store: provider-owned beads start: Error: failed to open database: " + bd14BehindRefusal, recheck},
		{"bd 1.4 consent refusal, JSON", "init: " + bd14ConsentJSON, recheck},
		{"bd 1.4 consent refusal, human", "init: " + bd14ConsentHuman, recheck},
		{"bd 1.4 over a database bd 1.5 migrated", skew(linked, linked-1), recheck},
		{"gateway-owned schema", "init: " + bd15GatewayRefusal, structural},
		{"database past the linked library", skew(linked+1, linked), structural},
		{"bd 1.3 over a bd 1.4 database", "beads store: schema version mismatch: database is at v74, binary knows up to v66", structural},
		{"older skew (#4484)", `init: beads lifecycle: init city beads: bd list: exit status 1: { "error": "schema version mismatch: database is at v53, binary knows up to v49 (4 migrations ahead)", "schema_skew": {"current_version":53,"delta":4,"required_version":49}, "schema_version": 1 }`, structural},
		{"out-of-range bd", "init: bd (found v1.3.4" + bdOutOfRangeMarker + "1.4.0 and < 1.6.0)", structural},
		{"adopt stop", "init: " + gate("adopt", ""), transient},
		{"forked schema stop", "init: " + gate("fork-skew", ""), transient},
		{"pull-first stop", "init: " + gate("", "data-behind"), transient},
		{"controller lock", "controller lock: lock held by another process", transient},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := isStructuralInitFailureMessage(tt.msg), tt.want == structural; got != want {
				t.Fatalf("isStructuralInitFailureMessage = %v, want %v", got, want)
			}
			switch tt.want {
			case recheck:
				for _, count := range []int{1, 2, 7, 30} {
					if got := initFailureBackoffDelay(count, tt.msg); got != wantOperatorRecheck {
						t.Fatalf("initFailureBackoffDelay(%d) = %s, want %s: the operator's migration must be noticed within a minute, never after the structural hour", count, got, wantOperatorRecheck)
					}
				}
			case structural:
				for _, count := range []int{1, 30} {
					if got := initFailureBackoffDelay(count, tt.msg); got != structuralInitFailureBackoff {
						t.Fatalf("initFailureBackoffDelay(%d) = %s, want the structural %s", count, got, structuralInitFailureBackoff)
					}
				}
			case transient:
				if got := initFailureBackoffDelay(1, tt.msg); got != 10*time.Second {
					t.Fatalf("initFailureBackoffDelay(1) = %s, want the transient 10s", got)
				}
				if got := initFailureBackoffDelay(7, tt.msg); got != 5*time.Minute {
					t.Fatalf("initFailureBackoffDelay(7) = %s, want the transient ceiling 5m", got)
				}
			}
		})
	}
}

// TestInitFailureBackoffDelayRechecksARefusalWithGcsRemediation: the failure
// the supervisor records for a refused database carries gc's bd schema:
// remediation after bd's own text (withBdSchemaRefusalRemediation), and that
// line must not change how bd's refusal is classified.
func TestInitFailureBackoffDelayRechecksARefusalWithGcsRemediation(t *testing.T) {
	useBdSchemaRefusalCityConfigForTest(t, &config.City{})
	cityPath := t.TempDir()
	for name, refusal := range map[string]string{
		"read refusal":       "provider-owned beads start: Error: failed to open database: " + bd15BehindRefusal,
		"remote read":        "provider-owned beads start: Error: failed to open uow provider: uow: init schema: " + bd15BehindRemoteRefusal,
		"consent refusal":    "provider-owned beads start: Error: " + (&beadslib.MigrateConsentError{CurrentVersion: 74, LatestVersion: 75, Pending: 1}).UserMessage(),
		"shared server gate": "provider-owned beads start: " + bdSharedServerGateRefusalForTest(t),
	} {
		t.Run(name, func(t *testing.T) {
			err := withBdSchemaRefusalRemediation(cityPath, cityPath, errors.New(refusal))
			msg := fmt.Sprintf("init: %v", fmt.Errorf("provider-owned bead store: %w", err))
			if !strings.Contains(msg, "bd schema: city database") {
				t.Fatalf("the recorded failure lacks gc's remediation, so this test proves nothing:\n%s", msg)
			}
			if got := initFailureBackoffDelay(3, msg); got != wantOperatorRecheck {
				t.Fatalf("initFailureBackoffDelay = %s, want %s:\n%s", got, wantOperatorRecheck, msg)
			}
			if isStructuralInitFailureMessage(msg) {
				t.Fatalf("a pending migration with gc's remediation is classified structural:\n%s", msg)
			}
		})
	}
}

// failSupervisorPrepare replaces the supervisor's city init with fail, which
// returns nil to let the real init run, and counts the calls.
func failSupervisorPrepare(t *testing.T, fail func() error) *int {
	t.Helper()
	calls := 0
	old := supervisorPrepareCity
	supervisorPrepareCity = func(cityPath, cityName string, cfg *config.City, stderr io.Writer, progress func(string)) error {
		calls++
		if err := fail(); err != nil {
			return err
		}
		return old(cityPath, cityName, cfg, stderr, progress)
	}
	t.Cleanup(func() { supervisorPrepareCity = old })
	return &calls
}

// supervisorInitFailure is the supervisor's recorded init failure for path,
// nil when there is none.
func supervisorInitFailure(cr *cityRegistry, path string) *initFailRecord {
	var out *initFailRecord
	cr.ReadCallback(func(
		_ map[string]*managedCity,
		_ map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		if rec := initFailures[path]; rec != nil {
			cp := *rec
			out = &cp
		}
	})
	return out
}

// requireRecheckInAMinute fails unless rec's backoff, set at or after before,
// is the operator re-check.
func requireRecheckInAMinute(t *testing.T, rec *initFailRecord, before time.Time) {
	t.Helper()
	if wait := rec.backoff.Sub(before); wait > wantOperatorRecheck+5*time.Second || wait < wantOperatorRecheck-5*time.Second {
		t.Fatalf("backoff = %s, want about %s, never the structural hour (record %+v)", wait, wantOperatorRecheck, rec)
	}
}

// TestReconcileCitiesRechecksAPendingMigrationEveryMinuteAndStartsAfterIt is
// #10461: a server-mode city whose start bd refused for a pending migration is
// re-checked every minute, and gets past init at the first check after the
// operator migrates, instead of staying parked for an hour.
func TestReconcileCitiesRechecksAPendingMigrationEveryMinuteAndStartsAfterIt(t *testing.T) {
	installSupervisorBDStub(t)
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	migrated := false
	calls := failSupervisorPrepare(t, func() error {
		if migrated {
			return nil
		}
		return errors.New(strings.TrimPrefix(bdServerModeStartFailure, "init: "))
	})

	var stdout, stderr bytes.Buffer
	before := time.Now()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	rec := supervisorInitFailure(cr, key)
	if rec == nil || *calls != 1 {
		t.Fatalf("first pass: record=%+v calls=%d, want one refused init (stderr: %s)", rec, *calls, stderr.String())
	}
	requireRecheckInAMinute(t, rec, before)
	first := stderr.String()
	if strings.Contains(first, "STRUCTURAL") {
		t.Fatalf("a pending migration must not log a STRUCTURAL park:\n%s", first)
	}
	if !strings.Contains(first, "beads store migration pending") || !strings.Contains(first, "gc never migrates") || !strings.Contains(first, "Re-checking every 1m0s") {
		t.Fatalf("the first refusal must log the pending migration and its re-check:\n%s", first)
	}

	// Inside the minute: still parked, no new attempt.
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 1 {
		t.Fatalf("a parked city was retried inside its minute (calls=%d)", *calls)
	}

	// After the minute, still not migrated: re-checked, and logged briefly
	// (the long line is once per transition).
	elapseInitBackoff(cr, key)
	stderr.Reset()
	before = time.Now()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 2 {
		t.Fatalf("the pending city was not re-checked after its minute (calls=%d)", *calls)
	}
	if got := stderr.String(); strings.Contains(got, "Re-checking every") || !strings.Contains(got, "beads store migration pending, next check in 1m0s") {
		t.Fatalf("second pending pass log:\n%s", got)
	}
	requireRecheckInAMinute(t, supervisorInitFailure(cr, key), before)

	// More minutes pass unmigrated: still a minute each, whatever the count.
	for want := 3; want <= 8; want++ {
		elapseInitBackoff(cr, key)
		before = time.Now()
		reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
		if *calls != want {
			t.Fatalf("the pending city was not re-checked after minute %d (calls=%d)", want, *calls)
		}
		requireRecheckInAMinute(t, supervisorInitFailure(cr, key), before)
	}

	// The operator migrates. The next check gets past init: this fixture's
	// runtime then fails for its own, unrelated reason, which proves the init
	// itself succeeded. That failure starts the transient backoff afresh,
	// at 10s, not at the ceiling the minute re-checks counted up to.
	migrated = true
	elapseInitBackoff(cr, key)
	stderr.Reset()
	before = time.Now()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 9 {
		t.Fatalf("the migrated city was not re-checked (calls=%d)", *calls)
	}
	rec = supervisorInitFailure(cr, key)
	if rec == nil || !strings.HasPrefix(rec.lastError, "city runtime:") {
		t.Fatalf("after the migration the city must get past init (record %+v; stderr: %s)", rec, stderr.String())
	}
	if wait := rec.backoff.Sub(before); rec.count != 1 || wait > 15*time.Second {
		t.Fatalf("the first transient failure after the migration: count %d, backoff %s; want a fresh count of 1 and the transient 10s", rec.count, wait)
	}
	if got := stderr.String(); !strings.Contains(got, "init failure #1, next retry in 10s") {
		t.Fatalf("the first transient failure after the migration must log a fresh count:\n%s", got)
	}
}

// TestReconcileCitiesKeepsThePendingLineOncePerTransition: a config change
// that cuts a pending city's minute short retries it, and a retry that is
// still pending logs only the short line; a city that leaves the class and
// comes back to it logs the long line again.
func TestReconcileCitiesKeepsThePendingLineOncePerTransition(t *testing.T) {
	installSupervisorBDStub(t)
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	failure := strings.TrimPrefix(bdServerModeStartFailure, "init: ")
	calls := failSupervisorPrepare(t, func() error {
		return errors.New(failure)
	})

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 1 || !strings.Contains(stderr.String(), "Re-checking every 1m0s") {
		t.Fatalf("first pass: calls=%d, stderr:\n%s", *calls, stderr.String())
	}

	// city.toml changes inside the minute: the city is retried at once.
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Join(cityPath, "city.toml"), future, future); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 2 {
		t.Fatalf("a config change did not retry the pending city (calls=%d)", *calls)
	}
	if got := stderr.String(); strings.Contains(got, "Re-checking every") || !strings.Contains(got, "beads store migration pending, next check in 1m0s") {
		t.Fatalf("a retry that is still pending must log only the short line:\n%s", got)
	}
	if rec := supervisorInitFailure(cr, key); rec == nil || rec.count != 1 {
		t.Fatalf("the retried record = %+v, want a fresh count of 1", rec)
	}

	// The city leaves the class (an ordinary failure), then bd refuses it
	// again: the long line comes back.
	failure = "bd init: exit status 1"
	elapseInitBackoff(cr, key)
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if got := stderr.String(); *calls != 3 || !strings.Contains(got, "init failure #1, next retry in 10s") {
		t.Fatalf("an ordinary failure after the pending ones: calls=%d, log:\n%s", *calls, got)
	}
	failure = strings.TrimPrefix(bdServerModeStartFailure, "init: ")
	elapseInitBackoff(cr, key)
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if got := stderr.String(); *calls != 4 || !strings.Contains(got, "beads store migration pending: ") || !strings.Contains(got, "Re-checking every 1m0s") {
		t.Fatalf("a city that comes back to a pending migration must log the long line again: calls=%d, log:\n%s", *calls, got)
	}
}

// TestReconcileCitiesRechecksADatabaseAheadOfBdEveryMinuteAndOnABdSwap: a
// city whose bd 1.4 refuses a database bd 1.5 migrated is re-checked every
// minute, never parked for the hour, and retried at once when the operator
// replaces bd.
func TestReconcileCitiesRechecksADatabaseAheadOfBdEveryMinuteAndOnABdSwap(t *testing.T) {
	t.Setenv("BD_BIN", "") // cityBDBinary falls back to an ambient BD_BIN: the city pins no bd
	stub := installSupervisorBDStub(t)
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	linked, _ := beads.PinnedSchemaCursors()
	calls := failSupervisorPrepare(t, func() error {
		return errors.New("provider-owned bead store: provider-owned beads start: Error: failed to open database: " + (&beadslib.SchemaSkewError{DBVersion: linked, BinaryVersion: linked - 1}).Error())
	})

	var stdout, stderr bytes.Buffer
	before := time.Now()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	rec := supervisorInitFailure(cr, key)
	if rec == nil || *calls != 1 {
		t.Fatalf("first pass: record=%+v calls=%d (stderr: %s)", rec, *calls, stderr.String())
	}
	requireRecheckInAMinute(t, rec, before)
	first := stderr.String()
	if strings.Contains(first, "STRUCTURAL") {
		t.Fatalf("a database ahead of the city's bd must not log a STRUCTURAL park:\n%s", first)
	}
	for _, want := range []string{
		"beads store ahead of bd",
		fmt.Sprintf("a newer bd has migrated a database to schema v%d, past the schema the city's bd (/opt/fake-bd/bin/bd) knows", linked),
		fmt.Sprintf("install or pin a bd that knows schema v%d", linked),
		"Re-checking every 1m0s, and at once when the bd binary changes",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("the first refusal's log lacks %q:\n%s", want, first)
		}
	}

	// Same bd, inside the minute: parked.
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 1 {
		t.Fatalf("a parked city was retried inside its minute (calls=%d)", *calls)
	}

	// After the minute: re-checked, logged briefly.
	elapseInitBackoff(cr, key)
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 2 {
		t.Fatalf("the city was not re-checked after its minute (calls=%d)", *calls)
	}
	if got := stderr.String(); strings.Contains(got, "Re-checking every") || !strings.Contains(got, "beads store ahead of bd, next check in 1m0s") {
		t.Fatalf("second pass log:\n%s", got)
	}

	// The operator upgrades bd: the next pass retries at once.
	stub.set(func(s *supervisorBDStub) { s.mtime = 2 })
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 3 || !strings.Contains(stderr.String(), "bd binary changed since the last init failure") {
		t.Fatalf("a changed bd binary did not retry the city at once (calls=%d; stderr: %s)", *calls, stderr.String())
	}
}

// TestReconcileCitiesKeepsAGatewayOwnedSchemaStructural: only the server's
// operator can migrate a database a gateway owns, so it stays parked for the
// structural hour, as before.
func TestReconcileCitiesKeepsAGatewayOwnedSchemaStructural(t *testing.T) {
	installSupervisorBDStub(t)
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	failSupervisorPrepare(t, func() error {
		return errors.New("provider-owned bead store: provider-owned beads start: Error: failed to open database: " + bd15GatewayRefusal)
	})

	var stdout, stderr bytes.Buffer
	before := time.Now()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	rec := supervisorInitFailure(cr, key)
	if rec == nil {
		t.Fatalf("no init failure recorded (stderr: %s)", stderr.String())
	}
	if wait := rec.backoff.Sub(before); wait < structuralInitFailureBackoff-time.Minute {
		t.Fatalf("gateway-owned schema backoff = %s, want the structural %s", wait, structuralInitFailureBackoff)
	}
	if got := stderr.String(); !strings.Contains(got, "STRUCTURAL init failure") || strings.Contains(got, "migration pending") {
		t.Fatalf("a gateway-owned schema must log the structural park:\n%s", got)
	}
}
