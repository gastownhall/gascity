package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/supervisor"
)

// A city whose store bd 1.4 refuses until `bd migrate schema` runs must not be
// parked for the structural hour: the operator migrates out of band, and the
// city must come back within a minute of the last store being migrated
// (owner decision Q2).

func TestInitFailureBackoffDelayMigrationPending(t *testing.T) {
	tests := []struct {
		name  string
		msg   string
		want  time.Duration
		class initFailureClass
	}{
		{"proxied pending", "init: beads lifecycle: init city beads: " + bd14ProxiedRead, migrationPendingRetryInterval, initFailureMigrationPending},
		{"remote pending (--force)", "init: " + bd14RemoteRefusal, migrationPendingRetryInterval, initFailureMigrationPending},
		{"embedded consent", "init: " + bd14EmbeddedJSON, migrationPendingRetryInterval, initFailureMigrationPending},
		{"gateway stays structural", "init: " + bd14GatewayRefusal, structuralInitFailureBackoff, initFailureStructural},
		{"ahead re-checks every minute", bd13AheadRefusal, migrationPendingRetryInterval, initFailureStoreAhead},
		{"older skew stays structural (#4484)", "init: bd list: exit status 1: schema version mismatch: database is at v53, binary knows up to v49 (4 migrations ahead)", structuralInitFailureBackoff, initFailureStructural},
		{"store past bd 1.4 stays structural", "init: schema version mismatch: database is at v80, binary knows up to v74 (6 migrations ahead)", structuralInitFailureBackoff, initFailureStructural},
		{"transient", "controller lock: lock held by another process", 10 * time.Second, initFailureTransient},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyInitFailureMessage(tt.msg); got != tt.class {
				t.Fatalf("class = %v, want %v", got, tt.class)
			}
			for _, count := range []int{1, 2, 30} {
				want := tt.want
				if tt.class == initFailureTransient && count > 1 {
					continue
				}
				if got := initFailureBackoffDelay(count, tt.msg); got != want {
					t.Fatalf("initFailureBackoffDelay(%d) = %s, want %s", count, got, want)
				}
			}
		})
	}
	if migrationPendingRetryInterval != 60*time.Second {
		t.Fatalf("migrationPendingRetryInterval = %s, want 60s (owner decision Q2)", migrationPendingRetryInterval)
	}
	if isStructuralInitFailureMessage("init: " + bd14ProxiedRead) {
		t.Fatal("a pending migration must not be classified structural")
	}
	if isStructuralInitFailureMessage(bd13AheadRefusal) {
		t.Fatal("a store ahead of bd must not be classified structural: installing bd 1.4 fixes it")
	}
}

// stubSupervisorPrepare replaces the supervisor's city init with fail and
// counts the calls.
func stubSupervisorPrepare(t *testing.T, fail func(call int) error) *int {
	t.Helper()
	calls := 0
	old := supervisorPrepareCity
	supervisorPrepareCity = func(cityPath, cityName string, cfg *config.City, stderr io.Writer, progress func(string)) error {
		calls++
		if err := fail(calls); err != nil {
			return err
		}
		return old(cityPath, cityName, cfg, stderr, progress)
	}
	t.Cleanup(func() { supervisorPrepareCity = old })
	return &calls
}

// stubSupervisorBDFingerprint answers fp for the bd binary of the city at
// wantCityPath, and fails the test if the supervisor fingerprints any other
// path: the init backoff must watch the bd that city runs.
func stubSupervisorBDFingerprint(t *testing.T, wantCityPath string, fp *bdBinaryFingerprint) {
	t.Helper()
	old := supervisorBDFingerprint
	supervisorBDFingerprint = func(cityPath string) bdBinaryFingerprint {
		if cityPath != wantCityPath {
			t.Errorf("supervisorBDFingerprint(%q), want the city's path %q", cityPath, wantCityPath)
		}
		return *fp
	}
	t.Cleanup(func() { supervisorBDFingerprint = old })
}

func initFailureRecordFor(cr *cityRegistry, path string) *initFailRecord {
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

func TestReconcileCitiesRetriesPendingMigrationEveryMinuteAndUnparksAfterMigration(t *testing.T) {
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	fp := bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(1700000000, 0)}
	stubSupervisorBDFingerprint(t, key, &fp)
	migrated := false
	calls := stubSupervisorPrepare(t, func(int) error {
		if migrated {
			return nil
		}
		return errors.New("beads lifecycle: init city beads: " + bd14ProxiedRead)
	})

	var stdout, stderr bytes.Buffer
	before := time.Now()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	rec := initFailureRecordFor(cr, key)
	if rec == nil || *calls != 1 {
		t.Fatalf("first pass: record=%+v calls=%d, want one pending failure (stderr: %s)", rec, *calls, stderr.String())
	}
	if wait := rec.backoff.Sub(before); wait > migrationPendingRetryInterval+5*time.Second || wait < migrationPendingRetryInterval-5*time.Second {
		t.Fatalf("pending migration backoff = %s, want ~%s, never the structural hour", wait, migrationPendingRetryInterval)
	}
	first := stderr.String()
	if strings.Contains(first, "STRUCTURAL") {
		t.Fatalf("a pending migration must not log a STRUCTURAL park:\n%s", first)
	}
	if !strings.Contains(first, "beads store migration pending") || !strings.Contains(first, "bd migrate schema") || !strings.Contains(first, "Re-checking every 1m0s") {
		t.Fatalf("first pass must log the pending class with its pointer:\n%s", first)
	}

	// Inside the minute: still parked, no new attempt.
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 1 {
		t.Fatalf("a parked city was retried before its minute (calls=%d)", *calls)
	}

	// After the minute, still unmigrated: retried, logged briefly (the long
	// pointer is once per transition).
	elapseInitBackoff(cr, key)
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 2 {
		t.Fatalf("pending city was not re-checked after its minute (calls=%d)", *calls)
	}
	if got := stderr.String(); strings.Contains(got, "Re-checking every") || !strings.Contains(got, "migration pending, next check in 1m0s") {
		t.Fatalf("second pending pass log:\n%s", got)
	}

	// The operator migrates. The next check (within the minute) gets past
	// init: the migration park is gone. This fixture's runtime then fails for
	// its own unrelated reason, which proves the init itself succeeded.
	migrated = true
	elapseInitBackoff(cr, key)
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 3 {
		t.Fatalf("migrated city was not re-checked (calls=%d)", *calls)
	}
	rec = initFailureRecordFor(cr, key)
	if rec != nil && isMigrationPendingRefusal(rec.lastError) {
		t.Fatalf("migrated city still parked for migration: %+v", rec)
	}
	if rec == nil || !strings.HasPrefix(rec.lastError, "city runtime:") {
		t.Fatalf("after migration the city must pass init (got record %+v; stderr: %s)", rec, stderr.String())
	}
}

func TestReconcileCitiesBDChangeClearsStructuralBackoff(t *testing.T) {
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	fp := bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(1700000000, 0)}
	stubSupervisorBDFingerprint(t, key, &fp)
	calls := stubSupervisorPrepare(t, func(int) error {
		return errors.New("beads lifecycle: init city beads: " + bd14GatewayRefusal)
	})

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if !strings.Contains(stderr.String(), "STRUCTURAL") {
		t.Fatalf("a gateway-owned schema stays structural:\n%s", stderr.String())
	}
	if rec := initFailureRecordFor(cr, key); rec == nil || rec.bdFingerprint != fp {
		t.Fatalf("record must carry the bd fingerprint: %+v", rec)
	}

	// Same bd: parked.
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 1 {
		t.Fatalf("structural park retried with the same bd (calls=%d)", *calls)
	}

	// `brew upgrade beads`: a new binary clears the hour at once.
	fp = bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 2, ModTime: time.Unix(1700000600, 0)}
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 2 {
		t.Fatalf("a changed bd binary did not clear the structural backoff (calls=%d; stderr: %s)", *calls, stderr.String())
	}
	if !strings.Contains(stderr.String(), "bd binary changed since the last init failure") {
		t.Fatalf("missing the bd-change retry line:\n%s", stderr.String())
	}
}

// D4: a store already migrated to the bd 1.4 schema while bd 1.3.x is on
// PATH is fixed by installing bd 1.4, not by waiting out the structural hour.
// The supervisor re-checks every minute, retries at once when the bd binary
// changes, and never logs a STRUCTURAL park or a migration_pending event (no
// migration is pending: the store is already migrated).
func TestReconcileCitiesRetriesStoreAheadEveryMinuteAndOnBDSwap(t *testing.T) {
	t.Setenv("BD_BIN", "") // the city pins no bd: its remedy installs one
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	fp := bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(1700000000, 0)}
	stubSupervisorBDFingerprint(t, key, &fp)
	calls := stubSupervisorPrepare(t, func(int) error {
		return errors.New("beads lifecycle: init city beads: bd list: exit status 1: schema version mismatch: database is at v74, binary knows up to v66 (8 migrations ahead)")
	})

	var stdout, stderr bytes.Buffer
	before := time.Now()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	rec := initFailureRecordFor(cr, key)
	if rec == nil || *calls != 1 {
		t.Fatalf("first pass: record=%+v calls=%d (stderr: %s)", rec, *calls, stderr.String())
	}
	if wait := rec.backoff.Sub(before); wait > migrationPendingRetryInterval+5*time.Second || wait < migrationPendingRetryInterval-5*time.Second {
		t.Fatalf("store-ahead backoff = %s, want ~%s, never the structural hour", wait, migrationPendingRetryInterval)
	}
	first := stderr.String()
	if strings.Contains(first, "STRUCTURAL") {
		t.Fatalf("a store ahead of bd must not log a STRUCTURAL park:\n%s", first)
	}
	if !strings.Contains(first, storeAheadRemedy) || !strings.Contains(first, "Re-checking every 1m0s") {
		t.Fatalf("first pass must log the ahead remedy:\n%s", first)
	}
	// It names the bd it judged, and sends the operator to gc start only: gc
	// doctor does not read the stopped stores of a city the supervisor refused.
	if !strings.Contains(first, "the city's bd (/usr/bin/bd)") || strings.Contains(first, "gc doctor") {
		t.Fatalf("first pass must name the city's bd and point at gc start only:\n%s", first)
	}
	if n := len(migrationPendingEvents(t, cityPath)); n != 0 {
		t.Fatalf("a store ahead of bd emitted %d migration_pending events, want 0", n)
	}

	// Same bd, inside the minute: parked.
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 1 {
		t.Fatalf("parked city retried before its minute (calls=%d)", *calls)
	}

	// After the minute: re-checked, logged briefly.
	elapseInitBackoff(cr, key)
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 2 {
		t.Fatalf("store-ahead city was not re-checked after its minute (calls=%d)", *calls)
	}
	if got := stderr.String(); strings.Contains(got, "Re-checking every") || !strings.Contains(got, "ahead of bd, next check in 1m0s") {
		t.Fatalf("second store-ahead pass log:\n%s", got)
	}

	// The operator installs bd 1.4: the next pass retries at once.
	fp = bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 2, ModTime: time.Unix(1700000600, 0)}
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 3 {
		t.Fatalf("a changed bd binary did not retry the store-ahead city (calls=%d; stderr: %s)", *calls, stderr.String())
	}
}

// A city that pins its bd runs that bd, so the supervisor's first store-ahead
// line asks for a bd 1.4.x pin and names the pin: installing bd 1.4 on PATH
// would not change the bd the city runs.
func TestReconcileCitiesStoreAheadLogAsksAPinnedCityForANewPin(t *testing.T) {
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	pinned := filepath.Join(t.TempDir(), "bd")
	writeExecutable(t, pinned, "#!/bin/sh\nexit 0\n")
	tomlPath := filepath.Join(cityPath, "city.toml")
	data, err := os.ReadFile(tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte("\n[workspace.env]\nBD_BIN = \""+pinned+"\"\n")...)
	if err := os.WriteFile(tomlPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	fp := bdBinaryFingerprint{Path: pinned, Size: 1, ModTime: time.Unix(1700000000, 0)}
	stubSupervisorBDFingerprint(t, canonicalTestPath(cityPath), &fp)
	stubSupervisorPrepare(t, func(int) error {
		return errors.New("beads lifecycle: init city beads: bd list: exit status 1: schema version mismatch: database is at v74, binary knows up to v66 (8 migrations ahead)")
	})

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	log := stderr.String()
	want := "the city's bd (" + pinned + ") must not be used on it: store needs bd >= 1.4; this city runs its pinned bd " + pinned +
		" (set by workspace.env BD_BIN or PATH, or by BD_BIN in gc's environment): pin a bd 1.4.x release instead" +
		" (and Dolt >= 2.6.0) — gc 1.5.2 supports migrated stores. Run `gc start"
	if !strings.Contains(log, want) || strings.Contains(log, "install bd 1.4.x") {
		t.Fatalf("first store-ahead log must ask the pinned city for a new pin:\n%s", log)
	}
}

func TestInitFailureBDChanged(t *testing.T) {
	now := bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(10, 0)}
	stubSupervisorBDFingerprint(t, "/srv/city", &now)
	if initFailureBDChanged("/srv/city", bdBinaryFingerprint{}) {
		t.Fatal("an unrecorded fingerprint is not a change")
	}
	if initFailureBDChanged("/srv/city", now) {
		t.Fatal("the same binary is not a change")
	}
	if !initFailureBDChanged("/srv/city", bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(9, 0)}) {
		t.Fatal("a new mtime is a change")
	}
	now = bdBinaryFingerprint{}
	if initFailureBDChanged("/srv/city", bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1}) {
		t.Fatal("an unreadable bd now is not a change")
	}
}

// migrationPendingEvents reads every beads.schema.migration_pending event the
// city has recorded.
func migrationPendingEvents(t *testing.T, cityPath string) []events.Event {
	t.Helper()
	all, err := events.ReadAll(filepath.Join(cityPath, citylayout.RuntimeRoot, "events.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read city events: %v", err)
	}
	var out []events.Event
	for _, e := range all {
		if e.Type == events.BeadsSchemaMigrationPending {
			out = append(out, e)
		}
	}
	return out
}

// The supervisor emits one beads.schema.migration_pending city event per
// transition into the pending class: never one per 60s re-check, and again
// only after the city has left the class.
func TestReconcileCitiesEmitsMigrationPendingEventOncePerTransition(t *testing.T) {
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	fp := bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(1700000000, 0)}
	stubSupervisorBDFingerprint(t, key, &fp)
	failure := "beads lifecycle: init city beads: " + bd14RemoteRefusal
	calls := stubSupervisorPrepare(t, func(int) error { return errors.New(failure) })

	var stdout, stderr bytes.Buffer
	pass := func(wantCalls int) {
		t.Helper()
		elapseInitBackoff(cr, key)
		reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
		if *calls != wantCalls {
			t.Fatalf("calls = %d, want %d (stderr: %s)", *calls, wantCalls, stderr.String())
		}
	}

	pass(1)
	got := migrationPendingEvents(t, cityPath)
	if len(got) != 1 {
		t.Fatalf("entering the pending class emitted %d migration_pending events, want 1 (stderr: %s)", len(got), stderr.String())
	}
	e := got[0]
	if e.Actor != "supervisor" || e.Subject != "wedged-city" {
		t.Fatalf("event actor/subject = %q/%q, want supervisor/wedged-city", e.Actor, e.Subject)
	}
	var payload events.BeadsSchemaMigrationPendingPayload
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		t.Fatalf("payload: %v (%s)", err, e.Payload)
	}
	want := events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Command: bdMigrateSchemaForceCommand}
	if payload != want {
		t.Fatalf("payload = %+v, want %+v", payload, want)
	}

	// Every 60s re-check that still finds the store unmigrated is a retry, not
	// a transition.
	pass(2)
	pass(3)
	if n := len(migrationPendingEvents(t, cityPath)); n != 1 {
		t.Fatalf("re-checks emitted %d migration_pending events in total, want still 1", n)
	}

	// Leaving the class (here: a transient failure) clears the latch, so the
	// next entry is a new transition.
	failure = "controller lock: lock held by another process"
	pass(4)
	if n := len(migrationPendingEvents(t, cityPath)); n != 1 {
		t.Fatalf("a non-pending failure emitted a migration_pending event (total %d)", n)
	}
	failure = "beads lifecycle: init city beads: " + bd14ProxiedRead
	pass(5)
	pass(6)
	got = migrationPendingEvents(t, cityPath)
	if len(got) != 2 {
		t.Fatalf("re-entering the pending class: %d events in total, want 2", len(got))
	}
	if err := json.Unmarshal(got[1].Payload, &payload); err != nil || payload.Command != bdMigrateSchemaCommand {
		t.Fatalf("second event payload = %+v (%v), want the plain command", payload, err)
	}

	// The structural classes never emit it.
	failure = "beads lifecycle: init city beads: " + bd14GatewayRefusal
	pass(7)
	if n := len(migrationPendingEvents(t, cityPath)); n != 2 {
		t.Fatalf("a gateway-owned schema emitted a migration_pending event (total %d)", n)
	}
}
