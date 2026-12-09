package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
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

func stubSupervisorBDFingerprint(t *testing.T, fp *bdBinaryFingerprint) {
	t.Helper()
	old := supervisorBDFingerprint
	supervisorBDFingerprint = func(string) bdBinaryFingerprint { return *fp }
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
	stubSupervisorBDFingerprint(t, &fp)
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
	stubSupervisorBDFingerprint(t, &fp)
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
	stubSupervisorBDFingerprint(t, &fp)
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
	stubSupervisorBDFingerprint(t, &fp)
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
	stubSupervisorBDFingerprint(t, &now)
	const city = "/srv/city"
	if initFailureBDChanged(city, bdBinaryFingerprint{}) {
		t.Fatal("an unrecorded fingerprint is not a change")
	}
	if initFailureBDChanged(city, now) {
		t.Fatal("the same binary is not a change")
	}
	if !initFailureBDChanged(city, bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(9, 0)}) {
		t.Fatal("a new mtime is a change")
	}
	now = bdBinaryFingerprint{}
	if initFailureBDChanged(city, bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1}) {
		t.Fatal("an unreadable bd now is not a change")
	}
}

// A supervised city that pins bd runs that bd, so its init failures are the
// pin's: the backoff records the pinned binary, a new bd on PATH leaves a
// structural park alone, and replacing the pinned binary clears it at once.
func TestReconcileCitiesParksAPinnedCityUntilItsPinChanges(t *testing.T) {
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	p := stubBDPair(t, "bd version 1.4.0", "bd version 1.3.4")
	p.pinIn(t, cityPath)
	calls := stubSupervisorPrepare(t, func(int) error {
		return errors.New("beads lifecycle: init city beads: " + bd14GatewayRefusal)
	})

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	rec := initFailureRecordFor(cr, key)
	if rec == nil || *calls != 1 || !strings.Contains(stderr.String(), "STRUCTURAL") {
		t.Fatalf("first pass: record=%+v calls=%d, want one structural park (stderr: %s)", rec, *calls, stderr.String())
	}
	// The fingerprint records the symlink-resolved path (on macOS the temp
	// dir is under /var, a symlink to /private/var), so compare canonically.
	if canonicalTestPath(rec.bdFingerprint.Path) != canonicalTestPath(p.pinBD) {
		t.Fatalf("the park records bd %q, want the city's pinned %q", rec.bdFingerprint.Path, p.pinBD)
	}

	writeExecutable(t, p.pathBD, "#!/bin/sh\n# a newer bd on PATH\nexit 1\n")
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 1 {
		t.Fatalf("a new bd on PATH cleared the park of a city that pins another bd (calls=%d)", *calls)
	}

	writeExecutable(t, p.pinBD, "#!/bin/sh\n# the replaced pin, a newer bd\nexit 1\n")
	stderr.Reset()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	if *calls != 2 {
		t.Fatalf("replacing the pinned bd did not clear the park (calls=%d; stderr: %s)", *calls, stderr.String())
	}
	if !strings.Contains(stderr.String(), "bd binary changed since the last init failure") {
		t.Fatalf("missing the bd-change retry line:\n%s", stderr.String())
	}
}

// A city.toml edit or a bd swap cuts a pending city's backoff short and
// retries at once. That retry is still a re-check, not a transition: while bd
// refuses the same store, the supervisor records no second
// beads.schema.migration_pending event and logs the short line, not the
// pointer again. A retry that leaves the class still clears the latch.
func TestReconcileCitiesKeepsMigrationPendingLatchAcrossEarlyRetries(t *testing.T) {
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	fp := bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(1700000000, 0)}
	stubSupervisorBDFingerprint(t, &fp)
	failure := "beads lifecycle: init city beads: " + bd14ProxiedRead
	calls := stubSupervisorPrepare(t, func(int) error { return errors.New(failure) })

	var stdout, stderr bytes.Buffer
	pass := func(why string, wantCalls, wantEvents int) {
		t.Helper()
		stderr.Reset()
		reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
		if *calls != wantCalls {
			t.Fatalf("%s: calls = %d, want %d (stderr: %s)", why, *calls, wantCalls, stderr.String())
		}
		if n := len(migrationPendingEvents(t, cityPath)); n != wantEvents {
			t.Fatalf("%s: %d migration_pending events in total, want %d (stderr: %s)", why, n, wantEvents, stderr.String())
		}
	}
	bumpConfig := func(by time.Duration) {
		t.Helper()
		mtime := time.Now().Add(by)
		if err := os.Chtimes(filepath.Join(cityPath, "city.toml"), mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	const pointer = "Re-checking every"

	pass("entering the pending class", 1, 1)
	if !strings.Contains(stderr.String(), pointer) {
		t.Fatalf("entering the class must log the pointer:\n%s", stderr.String())
	}

	// Inside the minute, city.toml changes: retried at once, same refusal.
	bumpConfig(time.Minute)
	pass("config change while pending", 2, 1)
	if got := stderr.String(); strings.Contains(got, pointer) || !strings.Contains(got, "migration pending, next check in") {
		t.Fatalf("a config-change retry of the same refusal must log the short line only:\n%s", got)
	}

	// Inside the minute, the bd binary changes: retried at once, same refusal.
	fp = bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 2, ModTime: time.Unix(1700000600, 0)}
	pass("bd change while pending", 3, 1)
	if got := stderr.String(); !strings.Contains(got, "bd binary changed since the last init failure") || strings.Contains(got, pointer) {
		t.Fatalf("a bd-change retry of the same refusal must log the retry and the short line only:\n%s", got)
	}

	// An early retry that leaves the class clears the latch, so the next
	// entry is a new transition.
	failure = "controller lock: lock held by another process"
	bumpConfig(2 * time.Minute)
	pass("config change, then a transient failure", 4, 1)
	failure = "beads lifecycle: init city beads: " + bd14ProxiedRead
	elapseInitBackoff(cr, key)
	pass("re-entering the pending class", 5, 2)
	if !strings.Contains(stderr.String(), pointer) {
		t.Fatalf("re-entering the class must log the pointer again:\n%s", stderr.String())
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

// migrationPendingPayloads decodes the payload of every
// beads.schema.migration_pending event the city has recorded.
func migrationPendingPayloads(t *testing.T, cityPath string) []events.BeadsSchemaMigrationPendingPayload {
	t.Helper()
	var out []events.BeadsSchemaMigrationPendingPayload
	for _, e := range migrationPendingEvents(t, cityPath) {
		var payload events.BeadsSchemaMigrationPendingPayload
		if err := json.Unmarshal(e.Payload, &payload); err != nil {
			t.Fatalf("payload: %v (%s)", err, e.Payload)
		}
		out = append(out, payload)
	}
	return out
}

// The supervisor emits one beads.schema.migration_pending city event per
// transition into the pending class: never one per 60s re-check of the same
// store, and again for that store once the city has left the class and
// re-entered it. (A refusal that moves to another store is a transition too:
// see TestReconcileCitiesEmitsMigrationPendingEventPerRefusedStore.)
func TestReconcileCitiesEmitsMigrationPendingEventOncePerTransition(t *testing.T) {
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	fp := bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(1700000000, 0)}
	stubSupervisorBDFingerprint(t, &fp)
	failure := "beads lifecycle: init city beads: " + bd14RemoteRefusal
	calls := stubSupervisorPrepare(t, func(int) error { return errors.New(failure) })
	stubMigrationEventScopes(t, []schemaProbeScope{{Kind: "city", Root: cityPath}})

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
	want := events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "city", Command: "cd " + shellQuoteIfNeeded(cityPath) + " && BEADS_DIR=" + shellQuoteIfNeeded(filepath.Join(cityPath, ".beads")) + " " + bdMigrateSchemaForceCommand}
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
	// next entry is a new transition, even for the same store.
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
	payload = events.BeadsSchemaMigrationPendingPayload{}
	if err := json.Unmarshal(got[1].Payload, &payload); err != nil {
		t.Fatalf("second event payload: %v (%s)", err, got[1].Payload)
	}
	want = events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "city", Command: "cd " + shellQuoteIfNeeded(cityPath) + " && BEADS_DIR=" + shellQuoteIfNeeded(filepath.Join(cityPath, ".beads")) + " " + bdMigrateSchemaCommand}
	if payload != want {
		t.Fatalf("second event payload = %+v, want %+v (the plain command)", payload, want)
	}

	// The structural classes never emit it.
	failure = "beads lifecycle: init city beads: " + bd14GatewayRefusal
	pass(7)
	if n := len(migrationPendingEvents(t, cityPath)); n != 2 {
		t.Fatalf("a gateway-owned schema emitted a migration_pending event (total %d)", n)
	}
}

// After a bd upgrade every store needs the migration, and the lifecycle stops
// at the first store bd refuses: the city, then each rig in config order. The
// supervisor names each refused store in its own event, so an operator who
// runs the command one event names is told about the next store: one event
// when the city enters the pending class, one each time the refusal moves to
// another store, and none for a re-check that finds the same store.
func TestReconcileCitiesEmitsMigrationPendingEventPerRefusedStore(t *testing.T) {
	reg, cityPath := newWedgedInitCity(t)
	cr := newCityRegistry()
	key := canonicalTestPath(cityPath)
	fp := bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(1700000000, 0)}
	stubSupervisorBDFingerprint(t, &fp)
	backendRoot := filepath.Join(cityPath, "rigs", "backend")
	stubMigrationEventScopes(t, []schemaProbeScope{
		{Kind: "city", Root: cityPath, ViaGC: true},
		{Kind: "rig", Name: "frontend", Root: filepath.Join(cityPath, "rigs", "frontend"), ViaGC: true},
		{Kind: "rig", Name: "backend", Root: backendRoot},
	})
	var refused error
	calls := stubSupervisorPrepare(t, func(int) error { return fmt.Errorf("beads lifecycle: %w", refused) })

	var stdout, stderr bytes.Buffer
	recheck := func() {
		t.Helper()
		want := *calls + 1
		elapseInitBackoff(cr, key)
		reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
		if *calls != want {
			t.Fatalf("calls = %d, want %d (stderr: %s)", *calls, want, stderr.String())
		}
	}
	inCity := "cd " + shellQuoteIfNeeded(cityPath) + " && "
	cause := errors.New(bd14ProxiedRead)
	var want []events.BeadsSchemaMigrationPendingPayload
	for _, step := range []struct {
		refused error
		event   events.BeadsSchemaMigrationPendingPayload
	}{
		{initCityBeadsError(cause), events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "city", Command: inCity + "gc bd --city " + shellQuoteIfNeeded(cityPath) + " migrate schema"}},
		{initRigBeadsError("frontend", cause), events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "rig/frontend", Command: inCity + "gc bd --city " + shellQuoteIfNeeded(cityPath) + " --rig frontend migrate schema"}},
		{initRigBeadsError("backend", cause), events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "rig/backend", Command: "cd " + shellQuoteIfNeeded(backendRoot) + " && BEADS_DIR=" + shellQuoteIfNeeded(filepath.Join(backendRoot, ".beads")) + " " + bdMigrateSchemaCommand}},
	} {
		refused = step.refused
		want = append(want, step.event)
		recheck() // bd refuses another store: one event names it.
		recheck() // The same store, still unmigrated: no event.
		if got := migrationPendingPayloads(t, cityPath); !slices.Equal(got, want) {
			t.Fatalf("after %q:\n got %+v\nwant %+v", refused, got, want)
		}
	}
}

// stubMigrationEventScopes pins the scopes the migration_pending payload looks
// the failing scope up in.
func stubMigrationEventScopes(t *testing.T, scopes []schemaProbeScope) *[]string {
	t.Helper()
	var asked []string
	old := migrationEventScopes
	migrationEventScopes = func(cityPath string) []schemaProbeScope {
		asked = append(asked, cityPath)
		return scopes
	}
	t.Cleanup(func() { migrationEventScopes = old })
	return &asked
}

// The migration_pending payload names the scope bd refused and carries the
// same per-scope command gc start prints for it, so an operator reading the
// event runs the right command in the right directory.
func TestMigrationPendingEventPayloadPerScope(t *testing.T) {
	const city = "/srv/city"
	scopes := []schemaProbeScope{
		{Kind: "city", Root: city},
		{Kind: "rig", Name: "frontend", Root: "/srv/rigs/frontend", ViaGC: true},
		{Kind: "rig", Name: "my rig", Root: "/srv/rigs/my rig"},
		{Kind: "rig", Name: "city", Root: "/srv/rigs/city"},
	}
	tests := []struct {
		name string
		msg  string
		want events.BeadsSchemaMigrationPendingPayload
	}{
		{
			"proxied city",
			"init: beads lifecycle: init city beads: " + bd14ProxiedRead,
			events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "city", Command: "cd /srv/city && BEADS_DIR=/srv/city/.beads bd migrate schema"},
		},
		{
			"gc-managed rig",
			`init: beads lifecycle: init rig "frontend" beads: ` + bd14ProxiedRead,
			events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "rig/frontend", Command: "cd /srv/city && gc bd --city /srv/city --rig frontend migrate schema"},
		},
		{
			"gc-managed rig with a remote",
			`init: beads lifecycle: init rig "frontend" beads: ` + bd14RemoteRefusal,
			events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "rig/frontend", Command: "cd /srv/city && gc bd --city /srv/city --rig frontend migrate schema --force"},
		},
		{
			"proxied city with a remote",
			"init: beads lifecycle: init city beads: " + bd14RemoteRefusal,
			events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "city", Command: "cd /srv/city && BEADS_DIR=/srv/city/.beads bd migrate schema --force"},
		},
		{
			"rig name that needs quoting",
			`init: beads lifecycle: init rig "my rig" beads: ` + bd14ProxiedRead,
			events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "rig/my rig", Command: "cd '/srv/rigs/my rig' && BEADS_DIR='/srv/rigs/my rig/.beads' bd migrate schema"},
		},
		{
			"rig named city",
			`init: beads lifecycle: init rig "city" beads: ` + bd14ProxiedRead,
			events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "rig/city", Command: "cd /srv/rigs/city && BEADS_DIR=/srv/rigs/city/.beads bd migrate schema"},
		},
		{
			"unidentified scope",
			"init: " + bd14ProxiedRead,
			events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Command: bdMigrateSchemaCommand},
		},
		{
			"unidentified scope with a remote",
			"init: " + bd14RemoteRefusal,
			events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Command: bdMigrateSchemaForceCommand},
		},
		{
			"rig gc no longer lists",
			`init: beads lifecycle: init rig "gone" beads: ` + bd14ProxiedRead,
			events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "rig/gone", Command: bdMigrateSchemaCommand},
		},
		{
			"gateway-owned schema",
			"init: beads lifecycle: init city beads: " + bd14GatewayRefusal,
			events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "city", Command: "ask the gateway server's administrator to upgrade the database"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubMigrationEventScopes(t, scopes)
			if got := migrationPendingEventPayload(city, tt.msg, "bd"); got != tt.want {
				t.Fatalf("payload = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// A city that pins its bd gets the command gc start prints for its scope: the
// pinned bd for a store bd serves, and the pin's directory first on PATH for a
// `gc bd` row whose resolver runs another bd. A pin PATH cannot select (not
// named bd, or in a directory a PATH entry cannot name) leaves that row
// running the other bd: gc start prints it with a note on running the pin
// (gcBDPinNote) that the payload has no field for, so the event keeps the
// store in Scope and gives the bare verb run with the pin.
func TestMigrationPendingEventPayloadRunsTheCitysPinnedBD(t *testing.T) {
	cityPath, pinned := writeBDPinnedCity(t)
	bdBinary := cityBDBinary(cityPath)
	if bdBinary != pinned {
		t.Fatalf("cityBDBinary = %q, want the city's pin %q", bdBinary, pinned)
	}
	const notNamedBD = "/opt/bd-1.4.0"
	unnamableDir := "/opt/bd" + string(os.PathListSeparator) + "1.4/bd"
	scopes := []schemaProbeScope{
		{Kind: "city", Root: cityPath},
		{Kind: "rig", Name: "frontend", Root: "/srv/rigs/frontend", ViaGC: true, GCBDBinary: "/usr/bin/bd"},
		{Kind: "rig", Name: "backend", Root: "/srv/rigs/backend", ViaGC: true, GCBDBinary: pinned},
		{Kind: "rig", Name: "tools", Root: "/srv/rigs/tools", ViaGC: true, GCBDBinary: notNamedBD},
	}
	inCity := "cd " + shellQuoteIfNeeded(cityPath) + " && "
	cityBeadsDir := "BEADS_DIR=" + shellQuoteIfNeeded(filepath.Join(cityPath, ".beads")) + " "
	tests := []struct {
		name, msg, pin, scope, want string
	}{
		{
			"store bd serves: the pinned bd",
			"init: beads lifecycle: init city beads: " + bd14ProxiedRead, pinned, "city",
			inCity + cityBeadsDir + shellQuoteIfNeeded(pinned) + " migrate schema",
		},
		{
			"gc bd runs another bd: the pin's directory first on PATH",
			`init: beads lifecycle: init rig "frontend" beads: ` + bd14ProxiedRead, pinned, "rig/frontend",
			inCity + "PATH=" + shellQuoteIfNeeded(filepath.Dir(pinned)) + `:"$PATH" gc bd --city ` + shellQuoteIfNeeded(cityPath) + " --rig frontend migrate schema",
		},
		{
			"gc bd runs the pin: the plain gc bd row",
			`init: beads lifecycle: init rig "backend" beads: ` + bd14ProxiedRead, pinned, "rig/backend",
			inCity + "gc bd --city " + shellQuoteIfNeeded(cityPath) + " --rig backend migrate schema",
		},
		{
			"store bd serves, pin not named bd: the pinned bd",
			"init: beads lifecycle: init city beads: " + bd14ProxiedRead, notNamedBD, "city",
			inCity + cityBeadsDir + shellQuoteIfNeeded(notNamedBD) + " migrate schema",
		},
		{
			"gc bd runs another bd, pin not named bd: the bare verb run with the pin",
			`init: beads lifecycle: init rig "frontend" beads: ` + bd14ProxiedRead, notNamedBD, "rig/frontend",
			shellQuoteIfNeeded(notNamedBD) + " migrate schema",
		},
		{
			"gc bd runs another bd, pin in a directory PATH cannot name: the bare verb run with the pin",
			`init: beads lifecycle: init rig "frontend" beads: ` + bd14ProxiedRead, unnamableDir, "rig/frontend",
			shellQuoteIfNeeded(unnamableDir) + " migrate schema",
		},
		{
			"gc bd runs another bd, pin not named bd, store with a remote: the bare --force verb run with the pin",
			`init: beads lifecycle: init rig "frontend" beads: ` + bd14RemoteRefusal, notNamedBD, "rig/frontend",
			shellQuoteIfNeeded(notNamedBD) + " migrate schema --force",
		},
		{
			"gc bd runs a pin not named bd: the plain gc bd row",
			`init: beads lifecycle: init rig "tools" beads: ` + bd14ProxiedRead, notNamedBD, "rig/tools",
			inCity + "gc bd --city " + shellQuoteIfNeeded(cityPath) + " --rig tools migrate schema",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubMigrationEventScopes(t, scopes)
			got := migrationPendingEventPayload(cityPath, tt.msg, tt.pin)
			if got.Command != tt.want {
				t.Fatalf("command = %q, want %q", got.Command, tt.want)
			}
			if got.Scope != tt.scope {
				t.Fatalf("scope = %q, want %q", got.Scope, tt.scope)
			}
		})
	}
}

// An unidentified scope never loads the city config: the payload falls back
// to the bare command without a lookup.
func TestMigrationPendingEventPayloadSkipsLookupWithoutScope(t *testing.T) {
	asked := stubMigrationEventScopes(t, nil)
	_ = migrationPendingEventPayload("/srv/city", "init: "+bd14ProxiedRead, "bd")
	if len(*asked) != 0 {
		t.Fatalf("scope lookup ran for an unidentified scope: %v", *asked)
	}
}

// The default lookup is best-effort: a city whose config cannot be loaded
// still yields the city scope and its command, and a rig's failure falls back
// to the bare command.
func TestMigrationPendingEventPayloadUnloadableConfig(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[[[not toml"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldEligible, oldGC, oldProxied := schemaMigrationScopeEligible, schemaScopeOnGCManagedServer, schemaScopeProxied
	schemaMigrationScopeEligible = func(string, string) bool { return true }
	schemaScopeOnGCManagedServer = func(string, *config.City, string) bool { return false }
	schemaScopeProxied = func(string, string) bool { return false }
	t.Cleanup(func() {
		schemaMigrationScopeEligible, schemaScopeOnGCManagedServer, schemaScopeProxied = oldEligible, oldGC, oldProxied
	})

	got := migrationPendingEventPayload(cityPath, "init: beads lifecycle: init city beads: "+bd14ProxiedRead, "bd")
	want := events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "city", Command: "cd " + shellQuoteIfNeeded(cityPath) + " && BEADS_DIR=" + shellQuoteIfNeeded(filepath.Join(cityPath, ".beads")) + " " + bdMigrateSchemaCommand}
	if got != want {
		t.Fatalf("city payload = %+v, want %+v", got, want)
	}
	got = migrationPendingEventPayload(cityPath, `init: beads lifecycle: init rig "frontend" beads: `+bd14ProxiedRead, "bd")
	want = events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "rig/frontend", Command: bdMigrateSchemaCommand}
	if got != want {
		t.Fatalf("rig payload = %+v, want %+v", got, want)
	}
}

// The default lookup reads the rigs from the city's config, so a rig's event
// carries that rig's command: `gc bd --rig` for a rig on gc's managed Dolt
// server, and bd in the rig's own directory otherwise.
func TestMigrationPendingEventPayloadLoadsTheCityConfig(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`[workspace]
name = "demo"

[[rigs]]
name = "frontend"
path = "frontend"
prefix = "fe"

[[rigs]]
name = "backend"
path = "backend"
prefix = "be"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	viaGC := map[string]bool{filepath.Join(cityPath, "frontend"): true}
	oldEligible, oldGC, oldProxied := schemaMigrationScopeEligible, schemaScopeOnGCManagedServer, schemaScopeProxied
	schemaMigrationScopeEligible = func(string, string) bool { return true }
	schemaScopeOnGCManagedServer = func(_ string, _ *config.City, root string) bool { return viaGC[root] }
	schemaScopeProxied = func(string, string) bool { return false }
	t.Cleanup(func() {
		schemaMigrationScopeEligible, schemaScopeOnGCManagedServer, schemaScopeProxied = oldEligible, oldGC, oldProxied
	})

	inCity := "cd " + shellQuoteIfNeeded(cityPath) + " && "
	for _, tt := range []struct {
		failure error
		want    events.BeadsSchemaMigrationPendingPayload
	}{
		{initCityBeadsError(errors.New(bd14ProxiedRead)), events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "city", Command: inCity + "BEADS_DIR=" + shellQuoteIfNeeded(filepath.Join(cityPath, ".beads")) + " " + bdMigrateSchemaCommand}},
		{initRigBeadsError("frontend", errors.New(bd14ProxiedRead)), events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "rig/frontend", Command: inCity + "gc bd --city " + shellQuoteIfNeeded(cityPath) + " --rig frontend migrate schema"}},
		{initRigBeadsError("backend", errors.New(bd14RemoteRefusal)), events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "rig/backend", Command: "cd " + shellQuoteIfNeeded(filepath.Join(cityPath, "backend")) + " && BEADS_DIR=" + shellQuoteIfNeeded(filepath.Join(cityPath, "backend", ".beads")) + " " + bdMigrateSchemaForceCommand}},
	} {
		msg := fmt.Sprintf("init: %v", fmt.Errorf("beads lifecycle: %w", tt.failure))
		if got := migrationPendingEventPayload(cityPath, msg, "bd"); got != tt.want {
			t.Errorf("payload for %q = %+v, want %+v", msg, got, tt.want)
		}
	}
}

// A ready provider-owned city (a proxied city with a bd binding, the gc init
// default) is opened by its provider's start op before any init step runs, and
// that op's bd refuses a store still at the bd 1.3 schema. The lifecycle names
// the city for that step too, so the event carries the city scope and its
// command, not the bare one.
func TestMigrationPendingEventNamesAProviderOwnedCityRefusedAtStart(t *testing.T) {
	cityPath := t.TempDir()
	// The start op prints bd 1.4's refusal of the open, as the provider
	// script's `bd ping` does.
	script := writeNamedTestScript(t, "provider.sh", `#!/bin/sh
dir=$(dirname "$0")
printf '%s\n' "$1" >> "$dir/ops"
if [ "$1" = start ]; then
	cat "$dir/refusal" >&2
	exit 1
fi
`)
	refusal := "Error: failed to open uow provider: uow: init schema: " + bd14PlainRefusal + "\n"
	if err := os.WriteFile(filepath.Join(filepath.Dir(script), "refusal"), []byte(refusal), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"demo\"\n[beads]\nprovider = \"exec:"+script+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := persistProviderScopeOwnership(cityPath, cityPath, providerScopeIntent{Transport: "proxied", Target: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := markProviderScopeOwnershipReady(cityPath, cityPath); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	lifecycleErr := startBeadsLifecycle(cityPath, "", cfg, io.Discard)
	if lifecycleErr == nil {
		t.Fatal("startBeadsLifecycle succeeded, want the start op's refusal")
	}
	ops, err := os.ReadFile(filepath.Join(filepath.Dir(script), "ops"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(ops)); !slices.Equal(got, []string{"start"}) {
		t.Fatalf("provider ops = %v, want the start op alone (refused before any init step)", got)
	}
	// The supervisor records the lifecycle's failure in this form
	// (prepareCityForSupervisor, then startOneCity).
	msg := fmt.Sprintf("init: %v", fmt.Errorf("beads lifecycle: %w", lifecycleErr))
	if class := classifyInitFailureMessage(msg); class != initFailureMigrationPending {
		t.Fatalf("%q classifies as %v, want migration pending", msg, class)
	}
	stubMigrationEventScopes(t, []schemaProbeScope{{Kind: "city", Root: cityPath}})
	want := events.BeadsSchemaMigrationPendingPayload{DBSchema: 66, BinarySchema: 74, Scope: "city", Command: "cd " + shellQuoteIfNeeded(cityPath) + " && BEADS_DIR=" + shellQuoteIfNeeded(filepath.Join(cityPath, ".beads")) + " " + bdMigrateSchemaCommand}
	if got := migrationPendingEventPayload(cityPath, msg, "bd"); got != want {
		t.Fatalf("payload for %q = %+v, want %+v", msg, got, want)
	}
}

// The scope parser reads back the lifecycle's own wraps, as the supervisor
// reports them, for any rig name Go quoting carries.
func TestMigrationEventScopeReadsTheLifecycleWrap(t *testing.T) {
	cause := errors.New(bd14ProxiedRead)
	supervisorMessage := func(lifecycleErr error) string {
		return fmt.Sprintf("init: %v", fmt.Errorf("beads lifecycle: %w", lifecycleErr))
	}
	if kind, name, ok := migrationEventScopeFromMessage(supervisorMessage(initCityBeadsError(cause))); !ok || kind != "city" || name != "" {
		t.Fatalf("city wrap: scope = %q %q %v, want the city", kind, name, ok)
	}
	for _, rig := range []string{"frontend", "my rig", `a"b`, `back\slash`, "tab\there", "über", "ctl\x01", "city"} {
		if kind, name, ok := migrationEventScopeFromMessage(supervisorMessage(initRigBeadsError(rig, cause))); !ok || kind != "rig" || name != rig {
			t.Errorf("rig %q wrap: scope = %q %q %v, want that rig", rig, kind, name, ok)
		}
	}
}
