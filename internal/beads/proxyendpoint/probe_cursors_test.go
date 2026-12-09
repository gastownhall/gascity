package proxyendpoint

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

// ReadCursorsOverConn is the exported half of the probe's cursor read, with the
// probe's queries and existence-probe ordering, over a connection the caller
// owns.
func TestReadCursorsOverConnReadsBothLanes(t *testing.T) {
	fake := &fakeProbeConnector{cursors: map[string]int64{mainCursorQuery: 74, ignoredCursorQuery: 31}}
	db := sql.OpenDB(fake)
	defer db.Close() //nolint:errcheck // test handle
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer conn.Close() //nolint:errcheck // test handle

	cursors, err := ReadCursorsOverConn(context.Background(), conn)
	if err != nil {
		t.Fatalf("ReadCursorsOverConn: %v", err)
	}
	if cursors != (Cursors{Main: 74, Ignored: 31}) {
		t.Fatalf("cursors = %v, want main=74 ignored=31", cursors)
	}
}

func TestReadCursorsOverConnSurfacesReadErrors(t *testing.T) {
	fake := &fakeProbeConnector{queryErr: errors.New("Error 1105: boom")}
	db := sql.OpenDB(fake)
	defer db.Close() //nolint:errcheck // test handle
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	defer conn.Close() //nolint:errcheck // test handle

	if _, err := ReadCursorsOverConn(context.Background(), conn); err == nil {
		t.Fatal("ReadCursorsOverConn reported success for a failing read")
	}
}

// openFakeConn hands out one connection of a fake probe connector.
func openFakeConn(t *testing.T, fake *fakeProbeConnector) *sql.Conn {
	t.Helper()
	db := sql.OpenDB(fake)
	t.Cleanup(func() { _ = db.Close() })
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatalf("db.Conn: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// ReadCursorsDirect is the reader behind schema_compat at every native open and
// every controller stand-down tick (cmd/gc's preflight cursor reader, and the
// reader over a binding engine's own handle). With both lanes present it reads
// them in one round trip, with no existence probe.
func TestReadCursorsDirectReadsBothLanesInOneRoundTrip(t *testing.T) {
	fake := &fakeProbeConnector{both: []int64{74, 31}}
	cursors, err := ReadCursorsDirect(context.Background(), openFakeConn(t, fake))
	if err != nil {
		t.Fatalf("ReadCursorsDirect: %v", err)
	}
	if cursors != (Cursors{Main: 74, Ignored: 31}) {
		t.Fatalf("cursors = %v, want main=74 ignored=31", cursors)
	}
	if asked := fake.asked(); !reflect.DeepEqual(asked, []string{bothCursorsQuery}) {
		t.Fatalf("statements = %q, want only the one-round-trip read", asked)
	}
}

// A database that predates the ignored lane has no ignored-lane table: that
// lane reads as v0, whether the server reports the missing table as MySQL's
// ER_NO_SUCH_TABLE or in Dolt's own words.
func TestReadCursorsDirectReadsAMissingIgnoredLaneAsZero(t *testing.T) {
	for name, missing := range map[string]error{
		"mysql 1146": &mysql.MySQLError{Number: 1146, Message: "Table 'gascity.ignored_schema_migrations' doesn't exist"},
		"dolt":       errors.New("table not found: ignored_schema_migrations"),
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeProbeConnector{
				cursors:   map[string]int64{mainCursorQuery: 66},
				queryErrs: map[string]error{bothCursorsQuery: missing, ignoredCursorQuery: missing},
			}
			cursors, err := ReadCursorsDirect(context.Background(), openFakeConn(t, fake))
			if err != nil {
				t.Fatalf("ReadCursorsDirect: %v", err)
			}
			if cursors != (Cursors{Main: 66, Ignored: 0}) {
				t.Fatalf("cursors = %v, want main=66 ignored=0", cursors)
			}
		})
	}
}

// Any other failure is an error, never a cursor of 0: a cursor misread as 0
// would read a store ahead of the library as one behind it.
func TestReadCursorsDirectReturnsOtherErrorsRatherThanZero(t *testing.T) {
	missing := &mysql.MySQLError{Number: 1146, Message: "Table 'gascity.ignored_schema_migrations' doesn't exist"}
	for name, fake := range map[string]*fakeProbeConnector{
		"the combined read": {queryErrs: map[string]error{bothCursorsQuery: &mysql.MySQLError{Number: 1105, Message: "connection reset"}}},
		"a per-lane read": {
			cursors:   map[string]int64{ignoredCursorQuery: 31},
			queryErrs: map[string]error{bothCursorsQuery: missing, mainCursorQuery: errors.New("i/o timeout")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			cursors, err := ReadCursorsDirect(context.Background(), openFakeConn(t, fake))
			if err == nil || !strings.Contains(err.Error(), "schema") {
				t.Fatalf("ReadCursorsDirect = %v, %v; want the read error", cursors, err)
			}
			if cursors != (Cursors{}) {
				t.Fatalf("cursors = %v alongside an error, want none", cursors)
			}
		})
	}
}
