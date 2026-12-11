package beads

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
)

// The post-open half of a library pin (PHASE3 P3-21).
//
// A BDPROXY1 proxy (beads v1.4.0) is pinned from its record for the linked
// library's own proxied arm and never probed: its data port serves only bd's
// handshake, and gc's probe speaks plain MySQL. So the cursor gate a probed
// pin passes BEFORE the library open runs AFTER it for a library pin, over the
// handle the open just built: the library's pool, whose connections speak
// BDPROXY1 (beads uowstore.Store.UnderlyingDB). That costs a few statements on
// a connection gc already holds, and never a session of its own.
//
// Running it after the open bounds less than running it before, and the gap is
// the one design risk 8 names. The library's own open refuses a MAIN lane
// behind it (migrate consent, which never reaches the window) or ahead of it
// (schema skew), so a main-lane mismatch never opens. The IGNORED lane the
// library applies in place when the main lane is current, without consent and
// without a commit (clone-local, the same thing bd 1.4's own next command
// does); this gate cannot stop that, but it keeps main's rule that gc serves
// natively only a database at exactly this binary's pinned pair, so such a
// store is refused here as it always was.

// ProxiedLibraryOpenedCursors reads both cursor lanes, the ignored lane's
// sentinel reality and DATABASE() over a handle the linked library's proxied
// arm just opened, through that handle's own pool, on one pinned connection.
//
// The first statement on that connection only advances it: the connection the
// open's checks ran on answers its first statement from the pre-open session
// root (be-itm5, see ProxiedOpenedObservation), so the report is read after it.
func ProxiedLibraryOpenedCursors(ctx context.Context, storage NativeStorage) (proxyendpoint.CursorReport, string, error) {
	accessor, ok := storage.(interface{ UnderlyingDB() *sql.DB })
	if !ok {
		return proxyendpoint.CursorReport{}, "", fmt.Errorf(
			"read the cursors after the library-proxied open: the linked library's %T exports no UnderlyingDB", storage)
	}
	db := accessor.UnderlyingDB()
	if db == nil {
		return proxyendpoint.CursorReport{}, "", fmt.Errorf("read the cursors after the library-proxied open: %w", proxyendpoint.ErrPostOpenNoPool)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return proxyendpoint.CursorReport{}, "", fmt.Errorf("read the cursors after the library-proxied open: pinning a pooled connection: %w", err)
	}
	defer conn.Close() //nolint:errcheck // returns the connection to the library's pool
	var advance sql.NullString
	if err := conn.QueryRowContext(ctx, "SELECT DOLT_HASHOF('HEAD')").Scan(&advance); err != nil {
		return proxyendpoint.CursorReport{}, "", fmt.Errorf("read the cursors after the library-proxied open (advancing statement): %w", err)
	}
	var database sql.NullString
	if err := conn.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&database); err != nil {
		return proxyendpoint.CursorReport{}, "", fmt.Errorf("read the database after the library-proxied open: %w", err)
	}
	report, err := proxyendpoint.ReadCursorReportOverConn(ctx, conn)
	if err != nil {
		return proxyendpoint.CursorReport{}, "", fmt.Errorf("read the cursors after the library-proxied open: %w", err)
	}
	return report, strings.TrimSpace(database.String), nil
}

// ProxiedLibraryLeafCursors is ProxiedLibraryOpenedCursors for a leaf the open
// has already wrapped in a NativeDoltStore.
func ProxiedLibraryLeafCursors(ctx context.Context, store *NativeDoltStore) (proxyendpoint.CursorReport, string, error) {
	return ProxiedLibraryLeafCursorsWith(ctx, store, ProxiedLibraryOpenedCursors)
}

// ProxiedLibraryLeafCursorsWith runs read over the storage a wrapped leaf
// holds, so an opener can inject the storage-level read once and use it for
// both a fresh leaf and a reopened storage handle.
func ProxiedLibraryLeafCursorsWith(ctx context.Context, store *NativeDoltStore,
	read func(context.Context, NativeStorage) (proxyendpoint.CursorReport, string, error),
) (proxyendpoint.CursorReport, string, error) {
	if store == nil {
		return proxyendpoint.CursorReport{}, "", fmt.Errorf("read the cursors after the library-proxied open: no native leaf")
	}
	storage, release, err := store.acquireStorage()
	if err != nil {
		return proxyendpoint.CursorReport{}, "", err
	}
	defer release()
	return read(ctx, storage)
}

// ProxiedLibraryOpenGate holds what a library-proxied open read (report, over
// the handle's pool, and the database it is connected to) to admission's
// cursor gate, and returns the pin carrying the observed pair, which the guard
// tick later compares against. A mismatch is the same typed verdict admission
// gives a probed pin; the caller closes the handle.
func ProxiedLibraryOpenGate(pin Pin, report proxyendpoint.CursorReport, database string) (Pin, error) {
	if !pin.ViaLibrary() {
		return Pin{}, NewProxiedVerdictError(ProxiedVerdictSchemaUnverified,
			"the library-proxied open gate was given a pin admission probed; its cursors came from the probe", nil)
	}
	if !strings.EqualFold(database, pin.Database()) {
		return Pin{}, NewProxiedVerdictError(ProxiedVerdictNotOurs, fmt.Sprintf(
			"the linked library opened database %q through bd's proxy, but admission pinned %q", database, pin.Database()), nil)
	}
	if !report.Reality.Checked() {
		return Pin{}, NewProxiedVerdictError(ProxiedVerdictSchemaUnverified,
			"the post-open read never evaluated the ignored lane's cursor reality, so the gate cannot tell which cursor the linked library acts on", nil)
	}
	if ok, lane, dir := CursorsMatchPinned(report.Cursors, report.Reality); !ok {
		detail := fmt.Sprintf("database %s after the library-proxied open, this binary pins main=%d ignored=%d",
			report.Cursors, SchemaCursorMain, SchemaCursorIgnored)
		if clamp := report.Reality.String(); clamp != "" {
			detail += "; " + clamp
		}
		return Pin{}, NewSchemaSkewVerdictError(lane, dir, detail)
	}
	pin.cursors = report.Cursors
	return pin, nil
}

// proxiedGuardLibraryCursors is the guard tick's cursor re-read for a library
// pin, over the native leaf's own pool: the EFFECTIVE pair, as
// proxiedGuardReadCursors returns for a probed pin.
func proxiedGuardLibraryCursors(ctx context.Context, native *NativeDoltStore) (proxyendpoint.Cursors, error) {
	report, _, err := ProxiedLibraryLeafCursors(ctx, native)
	if err != nil {
		return proxyendpoint.Cursors{}, fmt.Errorf("guard cursor read over the library pool: %w", err)
	}
	if !report.Reality.Checked() {
		return proxyendpoint.Cursors{}, fmt.Errorf("guard cursor read over the library pool: the ignored lane's reality was not evaluated")
	}
	return proxyendpoint.Cursors{
		Main:    report.Cursors.Main,
		Ignored: report.Reality.EffectiveIgnored(report.Cursors.Ignored),
	}, nil
}
