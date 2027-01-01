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

// refusedRigCityForTest is a default (proxied) city with the rig
// hello-world, both provider-owned and ready, whose provider script prints
// the file $GC_TEST_STDERR_FILE to stderr and exits $GC_TEST_EXIT. It returns
// the city, the rig, and the file the script prints.
func refusedRigCityForTest(t *testing.T) (cityPath, rigPath, stderrFile string) {
	t.Helper()
	cityPath = bdSchemaObservedCityForTest(t)
	rigPath = filepath.Join(t.TempDir(), "hello-world")
	writeScopeMetadataForTest(t, cityPath, proxiedScopeMetadataForTest)
	writeScopeMetadataForTest(t, rigPath, proxiedScopeMetadataForTest)
	script := filepath.Join(cityPath, "provider.sh")
	stderrFile = filepath.Join(cityPath, "stderr.txt")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat \"$GC_TEST_STDERR_FILE\" >&2\nexit \"$GC_TEST_EXIT\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityTOML := "[workspace]\nname = \"bright-lights\"\n[beads]\nprovider = \"exec:" + script + "\"\n\n[[rigs]]\nname = \"hello-world\"\npath = \"" + rigPath + "\"\n"
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{cityPath, rigPath} {
		if err := persistProviderScopeOwnership(cityPath, scope, providerScopeIntent{Transport: "proxied", Target: "local"}); err != nil {
			t.Fatal(err)
		}
		if err := markProviderScopeOwnershipReady(cityPath, scope); err != nil {
			t.Fatal(err)
		}
	}
	useBdSchemaRefusalCityConfigForTest(t, &config.City{Rigs: []config.Rig{{Name: "hello-world", Path: rigPath}}})
	t.Setenv("GC_TEST_STDERR_FILE", stderrFile)
	return cityPath, rigPath, stderrFile
}

// runRigOpForTest runs the provider-owned op against the rig with its bd
// printing stderr and exiting exit.
func runRigOpForTest(t *testing.T, cityPath, rigPath, stderrFile, op, stderr, exit string) error {
	t.Helper()
	if err := os.WriteFile(stderrFile, []byte(stderr), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_TEST_EXIT", exit)
	return runProviderOwnedScopeLifecycleOpContext(context.Background(), cityPath, rigPath, op)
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
	cityPath, rigPath, stderrFile := refusedRigCityForTest(t)

	err := runRigOpForTest(t, cityPath, rigPath, stderrFile, "start", bdRefusedRigReadForTest+"\n", "1")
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

	rig := bdSchemaScope{label: `rig "hello-world"`, root: rigPath, rig: "hello-world", proxied: true}

	// gc doctor's bd-schema check flags the rig bd refused, instead of
	// warning that "the pinned bd has reported nothing about it".
	check := newBdSchemaDoctorCheckForTest([]bdSchemaScope{rig}, map[string]bdSchemaReadForTest{
		rig.label: {err: proxyendpoint.ErrDataAuthRequired},
	})
	check.deps.observed = observedBdSchemaRefusal
	r := check.Run(&doctor.CheckContext{CityPath: cityPath})
	if r.Status != doctor.StatusWarning || !strings.Contains(r.Message, "1 bd database(s) not at ") || !strings.Contains(r.Message, "or flagged by the pinned bd") {
		t.Fatalf("doctor = %+v, want a warning flagging the rig bd refused", r)
	}
	if len(r.Details) != 1 || !strings.HasPrefix(r.Details[0], `bd schema: rig "hello-world" database`) || !strings.Contains(r.Details[0], "bd migrate schema --force") {
		t.Fatalf("doctor details = %q, want the rig's bd schema: line with its command", r.Details)
	}

	// gc start's notice (and gc reload's, and the boot lifecycle's) names the
	// rig with its steps. gc cannot read a database behind bd's proxy.
	deps := bdSchemaDeps{
		read: func(string, bdSchemaScope) (bdSchemaGap, bool, error) {
			return bdSchemaGap{}, false, proxyendpoint.ErrDataAuthRequired
		},
		binary:   func(string, string) string { return "" },
		version:  func(string) string { return "" },
		observed: observedBdSchemaRefusal,
	}
	report := collectBdSchemaReport(bdSchemaCity{path: cityPath}, []bdSchemaScope{rig}, deps)
	if len(report.notices) != 1 || len(report.unreadable) != 0 {
		t.Fatalf("report = %+v, want one notice for the rig", report)
	}
	requireInOrder(t, report.notices[0],
		`bd schema: rig "hello-world" database (scope directory `+shellQuotePOSIXPath(rigPath)+") waits for an operator's migration",
		"1. stop every client of the workspace, with `gc stop "+shellQuotePOSIXPath(cityPath)+"`",
		"BEADS_DIR="+shellQuotePOSIXPath(rigPath)+"/.beads bd migrate schema --force",
		"4. restart the clients, with `gc start "+shellQuotePOSIXPath(cityPath)+"`",
		"The pinned bd reported at 2026-12-27T01:02:03Z: "+bdRefusedRigReadForTest,
	)

	// bd's refusal is recorded for the rig, as bd printed it.
	refusal, _ := observedBdSchemaRefusal(cityPath, rigPath, "")
	if refusal == nil {
		t.Fatal("bd's refusal of the rig's database was not recorded: gc start and gc doctor cannot name the rig")
	}
	if refusal.kind != bdRefusalMigrate || refusal.text != bdRefusedRigReadForTest {
		t.Fatalf("recorded %+v, want bd's consent refusal with bd's own line, without gc's prefix", refusal)
	}
}

// TestProviderOwnedOpRefusalRecordKeepsItsStateUntilBdReadsTheDatabase pins
// what a failed op does to the record: a failure with no schema message
// (bd never got to read the database) leaves it as it was, whether it holds a
// refusal or bd's clean read, and only an op whose bd opens the database
// replaces it, as after the operator's migration.
func TestProviderOwnedOpRefusalRecordKeepsItsStateUntilBdReadsTheDatabase(t *testing.T) {
	cityPath, rigPath, stderrFile := refusedRigCityForTest(t)

	if err := runRigOpForTest(t, cityPath, rigPath, stderrFile, "health", bdRefusedRigReadForTest+"\n", "1"); err == nil {
		t.Fatal("health succeeded, want bd's refusal")
	}
	if r, _ := observedBdSchemaRefusal(cityPath, rigPath, ""); r == nil {
		t.Fatal("bd's refusal on a health op was not recorded")
	}

	// The next failure says nothing about the schema: the refusal stays.
	if err := runRigOpForTest(t, cityPath, rigPath, stderrFile, "health", "Error: dial tcp 127.0.0.1:41234: connect: connection refused\n", "1"); err == nil {
		t.Fatal("health succeeded, want the connection failure")
	}
	if r, cleanAt := observedBdSchemaRefusal(cityPath, rigPath, ""); r == nil || r.text != bdRefusedRigReadForTest || !cleanAt.IsZero() {
		t.Fatalf("observed = %+v clean at %v, want the refusal kept across a failure that says nothing about the schema", r, cleanAt)
	}

	// The operator migrates: the next open says nothing, and replaces it.
	if err := runRigOpForTest(t, cityPath, rigPath, stderrFile, "start", "", "0"); err != nil {
		t.Fatalf("start after the migration: %v", err)
	}
	if r, cleanAt := observedBdSchemaRefusal(cityPath, rigPath, ""); r != nil || cleanAt.IsZero() {
		t.Fatalf("observed = %+v clean at %v, want bd's clean read recorded", r, cleanAt)
	}

	// A failure that says nothing does not turn that clean read into a
	// refusal, or drop it.
	if err := runRigOpForTest(t, cityPath, rigPath, stderrFile, "health", "Error: dial tcp 127.0.0.1:41234: connect: connection refused\n", "1"); err == nil {
		t.Fatal("health succeeded, want the connection failure")
	}
	if r, cleanAt := observedBdSchemaRefusal(cityPath, rigPath, ""); r != nil || cleanAt.IsZero() {
		t.Fatalf("observed = %+v clean at %v, want bd's clean read kept", r, cleanAt)
	}
}
