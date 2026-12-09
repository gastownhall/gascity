package main

import (
	"database/sql"
	"errors"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
)

// The production checker must carry both bridge gates: without the bd version
// reader bd_series only WARNs, and without the ceilings schema_compat gates no
// lane, so a wiring regression would silently re-open the native split-brain.
func TestNewBeadsPreflightCheckerWiresSchemaGates(t *testing.T) {
	checker := newBeadsPreflightChecker(t.TempDir(), "bd")
	if checker.BDVersion == nil {
		t.Fatal("BDVersion reader is not wired")
	}
	if checker.DatabaseSchemaCursors == nil {
		t.Fatal("DatabaseSchemaCursors reader is not wired")
	}
	wantMain, wantIgnored := beads.PinnedSchemaCursors()
	if checker.SchemaCeilingMain != wantMain || checker.SchemaCeilingIgnored != wantIgnored {
		t.Fatalf("ceilings = (%d, %d), want the pinned cursors (%d, %d)", checker.SchemaCeilingMain, checker.SchemaCeilingIgnored, wantMain, wantIgnored)
	}
	if checker.PinnedBeadsLibraryVersion != beads.PinnedLibraryVersion {
		t.Fatalf("PinnedBeadsLibraryVersion = %q, want %q", checker.PinnedBeadsLibraryVersion, beads.PinnedLibraryVersion)
	}
}

func TestPreflightBDVersionReaderRunsBdVersionAndKeepsFirstLine(t *testing.T) {
	var gotDir, gotName string
	var gotArgs []string
	read := preflightBDVersionReaderWith(func(dir, name string, args ...string) ([]byte, error) {
		gotDir, gotName, gotArgs = dir, name, args
		return []byte("bd version 1.4.0 (Homebrew)\nextra line\n"), nil
	}, "/city")
	line, err := read()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if line != "bd version 1.4.0 (Homebrew)" {
		t.Fatalf("line = %q, want the first line only", line)
	}
	if gotDir != "/city" || gotName != "bd" || !slices.Equal(gotArgs, []string{"version"}) {
		t.Fatalf("ran %q %v in %q, want bd version in /city", gotName, gotArgs, gotDir)
	}

	wantErr := errors.New("exec: bd: not found")
	read = preflightBDVersionReaderWith(func(string, string, ...string) ([]byte, error) { return nil, wantErr }, "/city")
	if _, err := read(); !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}

// A proxied scope's data port belongs to bd (bd 1.4 accepts only its BDPROXY1
// handshake there), so the schema reader must never dial it; nor may it dial a
// scope whose config is not gc's to resolve.
func TestPreflightDatabaseSchemaCursorsReaderNeverDialsProxiedOrUnresolvedScopes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target contract.DoltConnectionTarget
		ok     bool
	}{
		{name: "proxied", target: contract.DoltConnectionTarget{DoltMode: "proxied-server"}, ok: true},
		{name: "unresolved", ok: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := preflightDatabaseSchemaCursorsReaderWith(
				func(string) (contract.DoltConnectionTarget, bool, error) { return tc.target, tc.ok, nil },
				func(contract.DoltConnectionTarget) (*sql.DB, error) {
					t.Fatal("schema cursor reader dialed a scope it must not")
					return nil, nil
				},
			)
			_, _, ok, err := read("/city")
			if ok || err != nil {
				t.Fatalf("read = ok %v err %v, want ok=false err=nil", ok, err)
			}
		})
	}
}

// A direct/server scope's cursors are read over the pooled handle, both lanes
// in one round trip, and handed to schema_compat as read.
func TestPreflightDatabaseSchemaCursorsReaderReadsBothLanes(t *testing.T) {
	db := sql.OpenDB(cursorConnector{main: 74, ignored: 31})
	t.Cleanup(func() { _ = db.Close() })
	read := preflightDatabaseSchemaCursorsReaderWith(
		func(string) (contract.DoltConnectionTarget, bool, error) {
			return contract.DoltConnectionTarget{Host: "127.0.0.1", Port: "3307", Database: "gascity", DoltMode: "server"}, true, nil
		},
		func(contract.DoltConnectionTarget) (*sql.DB, error) { return db, nil },
	)
	main, ignored, ok, err := read("/city")
	if err != nil || !ok || main != 74 || ignored != 31 {
		t.Fatalf("read = main %d ignored %d ok %v err %v, want 74/31 read", main, ignored, ok, err)
	}
}

func TestPreflightDatabaseSchemaCursorsReaderSurfacesOpenErrors(t *testing.T) {
	wantErr := errors.New("dial tcp 127.0.0.1:3307: connection refused")
	read := preflightDatabaseSchemaCursorsReaderWith(
		func(string) (contract.DoltConnectionTarget, bool, error) {
			return contract.DoltConnectionTarget{Host: "127.0.0.1", Port: "3307", Database: "gascity", DoltMode: "server"}, true, nil
		},
		func(contract.DoltConnectionTarget) (*sql.DB, error) { return nil, wantErr },
	)
	if _, _, ok, err := read("/city"); ok || !errors.Is(err, wantErr) {
		t.Fatalf("read = ok %v err %v, want ok=false and the open error", ok, err)
	}
}
