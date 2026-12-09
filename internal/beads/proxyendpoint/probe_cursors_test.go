package proxyendpoint

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// ReadCursorsOverConn is the exported half of the probe's cursor read, for the
// native-store preflight (cmd/gc schema_compat reader), which reads the same
// two cursors over its own pooled handle to a direct/server scope. It must use
// the same queries and the same existence-probe ordering as the probe.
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
