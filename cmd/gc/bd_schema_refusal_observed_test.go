package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// bdRefusedRigReadForTest is bd 1.5.1 refusing to open a rig's database that
// bd 1.3 left at v66 (beads v1.5.1 internal/storage/schema/schema.go
// SchemaBehindError, verbatim), as a proxied-server `bd ping` prints it.
const bdRefusedRigReadForTest = "Error: failed to open uow provider: uow: init schema: schema version mismatch: database is at v66, binary expects v75; bd does not migrate a database without explicit consent — run `bd migrate schema` in that workspace to migrate, keep using a bd release that matches schema v66, or set BD_IGNORE_SCHEMA_SKEW=1 to open it anyway (queries that need what the pending migrations add still fail)"

// refusedRigCityForTest is a default (proxied) city with the rig hello-world,
// both provider-owned (the rig ready or still initializing), whose provider
// script prints the file stderrFile to stderr and exits $GC_TEST_EXIT. The
// city's pinned bd, as gc's schema notices resolve it, is the file bdPath, so
// a record is written and read under a real bd identity.
type refusedRigCityForTest struct {
	cityPath, rigPath, script, stderrFile, bdPath string
}

func newRefusedRigCityForTest(t *testing.T, rigReady bool) refusedRigCityForTest {
	t.Helper()
	c := refusedRigCityForTest{cityPath: bdSchemaObservedCityForTest(t)}
	c.rigPath = filepath.Join(t.TempDir(), "hello-world")
	writeScopeMetadataForTest(t, c.cityPath, proxiedScopeMetadataForTest)
	writeScopeMetadataForTest(t, c.rigPath, proxiedScopeMetadataForTest)
	c.script = filepath.Join(c.cityPath, "provider.sh")
	c.stderrFile = filepath.Join(c.cityPath, "stderr.txt")
	if err := os.WriteFile(c.script, []byte("#!/bin/sh\ncat \"$GC_TEST_STDERR_FILE\" >&2\nexit \"$GC_TEST_EXIT\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityTOML := "[workspace]\nname = \"bright-lights\"\n[beads]\nprovider = \"exec:" + c.script + "\"\n\n[[rigs]]\nname = \"hello-world\"\npath = \"" + c.rigPath + "\"\n"
	if err := os.WriteFile(filepath.Join(c.cityPath, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{c.cityPath, c.rigPath} {
		if err := persistProviderScopeOwnership(c.cityPath, scope, providerScopeIntent{Transport: "proxied", Target: "local"}); err != nil {
			t.Fatal(err)
		}
		if scope == c.rigPath && !rigReady {
			continue
		}
		if err := markProviderScopeOwnershipReady(c.cityPath, scope); err != nil {
			t.Fatal(err)
		}
	}
	useBdSchemaRefusalCityConfigForTest(t, &config.City{Rigs: []config.Rig{{Name: "hello-world", Path: c.rigPath}}})
	c.bdPath = filepath.Join(t.TempDir(), "bd")
	if err := os.WriteFile(c.bdPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	liveBdSchemaDeps.binary = func(string, string) string { return c.bdPath }
	t.Setenv("GC_TEST_STDERR_FILE", c.stderrFile)
	return c
}

// bdSays sets what the provider's bd prints and how it exits.
func (c refusedRigCityForTest) bdSays(t *testing.T, stderr, exit string) {
	t.Helper()
	if err := os.WriteFile(c.stderrFile, []byte(stderr), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_TEST_EXIT", exit)
}

// runRigOp runs the provider-owned op against the rig with its bd printing
// stderr and exiting exit.
func (c refusedRigCityForTest) runRigOp(t *testing.T, op, stderr, exit string) error {
	t.Helper()
	c.bdSays(t, stderr, exit)
	return runProviderOwnedScopeLifecycleOpContext(context.Background(), c.cityPath, c.rigPath, op)
}

// observed is what gc start and gc doctor read back for the rig.
func (c refusedRigCityForTest) observed() (*bdSchemaRefusal, bool) {
	r, cleanAt := observedBdSchemaRefusal(c.cityPath, c.rigPath, c.bdPath)
	return r, !cleanAt.IsZero()
}

// TestProviderOwnedOpRecordsBdsRefusalOfARig is #10456: after an upgrade the
// pinned bd refuses a rig's database, the boot lifecycle leaves the rig
// unserved and starts the city, and gc start exited 0 with no bd schema: line
// for the rig, while gc doctor said the pinned bd had reported nothing about
// it. bd had: the refusal of the rig's provider op. It is now kept as bd's
// warnings are, so the notices gc start, gc reload and the boot lifecycle
// print, and gc doctor's bd-schema check, name the rig with its steps. The
// op's failure itself is unchanged.
func TestProviderOwnedOpRecordsBdsRefusalOfARig(t *testing.T) {
	c := newRefusedRigCityForTest(t, true)

	err := c.runRigOp(t, "start", bdRefusedRigReadForTest+"\n", "1")
	if err == nil {
		t.Fatal("the rig's start succeeded, want bd's refusal")
	}
	var exit *providerOpExitError
	if !errors.As(err, &exit) || !strings.Contains(err.Error(), "provider-owned beads start: "+bdRefusedRigReadForTest) {
		t.Fatalf("err = %v, want bd's refusal, still unwrapping to the provider's exit", err)
	}
	if until, ok := bdSchemaUnservedUntil(err); !ok || until != "until its database is migrated" {
		t.Fatalf("bdSchemaUnservedUntil = %q, %v, want the lifecycle to leave the rig unserved until it is migrated", until, ok)
	}

	rig := bdSchemaScope{label: `rig "hello-world"`, root: c.rigPath, rig: "hello-world", proxied: true}
	forced := "BEADS_DIR=" + shellQuotePOSIXPath(c.rigPath) + "/.beads " + shellQuotePOSIXPath(c.bdPath) + " migrate schema --force"

	// gc doctor's bd-schema check flags the rig bd refused, instead of
	// warning that "the pinned bd has reported nothing about it".
	check := newBdSchemaDoctorCheckForTest([]bdSchemaScope{rig}, map[string]bdSchemaReadForTest{
		rig.label: {err: proxyendpoint.ErrDataAuthRequired},
	})
	check.deps.binary = func(string, string) string { return c.bdPath }
	check.deps.observed = observedBdSchemaRefusal
	r := check.Run(&doctor.CheckContext{CityPath: c.cityPath})
	if r.Status != doctor.StatusWarning || !strings.Contains(r.Message, "1 bd database(s) not at ") || !strings.Contains(r.Message, "or flagged by the pinned bd") {
		t.Fatalf("doctor = %+v, want a warning flagging the rig bd refused", r)
	}
	if len(r.Details) != 1 || !strings.HasPrefix(r.Details[0], `bd schema: rig "hello-world" database`) || !strings.Contains(r.Details[0], forced) {
		t.Fatalf("doctor details = %q, want the rig's bd schema: line with its command", r.Details)
	}

	// gc start's notice (and gc reload's, and the boot lifecycle's) names the
	// rig with its steps. gc cannot read a database behind bd's proxy.
	deps := bdSchemaDeps{
		read: func(string, bdSchemaScope) (bdSchemaGap, bool, error) {
			return bdSchemaGap{}, false, proxyendpoint.ErrDataAuthRequired
		},
		binary:   func(string, string) string { return c.bdPath },
		version:  func(string) string { return "" },
		observed: observedBdSchemaRefusal,
	}
	report := collectBdSchemaReport(bdSchemaCity{path: c.cityPath}, []bdSchemaScope{rig}, deps)
	if len(report.notices) != 1 || len(report.unreadable) != 0 {
		t.Fatalf("report = %+v, want one notice for the rig", report)
	}
	requireInOrder(t, report.notices[0],
		`bd schema: rig "hello-world" database (scope directory `+shellQuotePOSIXPath(c.rigPath)+") waits for an operator's migration",
		"1. stop every client of the workspace, with `gc stop "+shellQuotePOSIXPath(c.cityPath)+"`",
		forced,
		"4. restart the clients, with `gc start "+shellQuotePOSIXPath(c.cityPath)+"`",
		"The pinned bd reported at 2026-12-27T01:02:03Z: "+bdRefusedRigReadForTest,
	)

	// bd's refusal is recorded for the rig, as bd printed it.
	refusal, _ := c.observed()
	if refusal == nil {
		t.Fatal("bd's refusal of the rig's database was not recorded: gc start and gc doctor cannot name the rig")
	}
	if refusal.kind != bdRefusalMigrate || refusal.text != bdRefusedRigReadForTest {
		t.Fatalf("recorded %+v, want bd's consent refusal with bd's own line, without gc's prefix", refusal)
	}
}

// TestProviderOwnedInitRecordsBdsRefusal: the init op of a scope gc is still
// initializing records bd's refusal the same way, as its success records a
// warning.
func TestProviderOwnedInitRecordsBdsRefusal(t *testing.T) {
	c := newRefusedRigCityForTest(t, false)
	c.bdSays(t, bdRefusedRigReadForTest+"\n", "1")

	if _, err := runProviderOwnedScopeInit(c.cityPath, c.rigPath, "hw", c.script); err == nil || !strings.Contains(err.Error(), "provider-owned beads init: "+bdRefusedRigReadForTest) {
		t.Fatalf("init err = %v, want bd's refusal", err)
	}
	if refusal, _ := c.observed(); refusal == nil || refusal.kind != bdRefusalMigrate || refusal.text != bdRefusedRigReadForTest {
		t.Fatalf("recorded %+v, want bd's refusal of the rig's init", refusal)
	}
}

// TestProviderOwnedOpRefusalRecordBelongsToTheScopesBd pins whose record a
// refusal is: the bd gc resolves for the scope, as for bd's warnings, so a
// reader that resolves the same bd finds it and one that resolves another
// does not.
func TestProviderOwnedOpRefusalRecordBelongsToTheScopesBd(t *testing.T) {
	c := newRefusedRigCityForTest(t, true)
	if err := c.runRigOp(t, "start", bdRefusedRigReadForTest+"\n", "1"); err == nil {
		t.Fatal("the rig's start succeeded, want bd's refusal")
	}
	if r, _ := c.observed(); r == nil || r.text != bdRefusedRigReadForTest {
		t.Fatalf("observed = %+v, want the refusal recorded for the scope's bd", r)
	}
	other := filepath.Join(t.TempDir(), "bd")
	if err := os.WriteFile(other, []byte("#!/bin/sh\n# another bd\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, bd := range []string{"", other} {
		if r, _ := observedBdSchemaRefusal(c.cityPath, c.rigPath, bd); r != nil {
			t.Fatalf("observed = %+v for bd %q, want none: the record is the scope's bd's", r, bd)
		}
	}
}

// TestProviderOwnedOpRefusalRecordKeepsItsStateUntilBdReadsTheDatabase pins
// what a failed op does to the record: a failure with no schema message
// (bd never got to read the database) leaves it as it was, whether it holds a
// refusal or bd's clean read, and only an op whose bd opens the database
// replaces it, as after the operator's migration.
func TestProviderOwnedOpRefusalRecordKeepsItsStateUntilBdReadsTheDatabase(t *testing.T) {
	c := newRefusedRigCityForTest(t, true)
	const connectionRefused = "Error: dial tcp 127.0.0.1:41234: connect: connection refused\n"

	if err := c.runRigOp(t, "health", bdRefusedRigReadForTest+"\n", "1"); err == nil {
		t.Fatal("health succeeded, want bd's refusal")
	}
	if r, _ := c.observed(); r == nil {
		t.Fatal("bd's refusal on a health op was not recorded")
	}

	// The next failure says nothing about the schema: the refusal stays.
	if err := c.runRigOp(t, "health", connectionRefused, "1"); err == nil {
		t.Fatal("health succeeded, want the connection failure")
	}
	if r, clean := c.observed(); r == nil || r.text != bdRefusedRigReadForTest || clean {
		t.Fatalf("observed = %+v clean = %v, want the refusal kept across a failure that says nothing about the schema", r, clean)
	}

	// The operator migrates: the next open says nothing, and replaces it.
	if err := c.runRigOp(t, "start", "", "0"); err != nil {
		t.Fatalf("start after the migration: %v", err)
	}
	if r, clean := c.observed(); r != nil || !clean {
		t.Fatalf("observed = %+v clean = %v, want bd's clean read recorded", r, clean)
	}

	// A failure that says nothing does not turn that clean read into a
	// refusal, or drop it.
	if err := c.runRigOp(t, "health", connectionRefused, "1"); err == nil {
		t.Fatal("health succeeded, want the connection failure")
	}
	if r, clean := c.observed(); r != nil || !clean {
		t.Fatalf("observed = %+v clean = %v, want bd's clean read kept", r, clean)
	}
}
