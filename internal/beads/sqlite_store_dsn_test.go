package beads

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func dsnPragmas(t *testing.T, dsn string) []string {
	t.Helper()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parsing DSN %q: %v", dsn, err)
	}
	return parsed.Query()["_pragma"]
}

// sqliteTuningPragma is the one pragma this store tunes away from the SQLite
// default. Everything else on the DSN predates the tuning work.
const sqliteTuningPragma = "mmap_size(268435456)"

func TestSQLiteStoreDSNCarriesTuningPragmas(t *testing.T) {
	cases := []struct {
		name     string
		dsn      string
		wantMode string
	}{
		{name: "read-write", dsn: sqliteStoreDSN("/city/.gc/store/graph/beads.sqlite", false)},
		{name: "read-only", dsn: sqliteStoreDSN("/city/.gc/store/graph/beads.sqlite", true), wantMode: "ro"},
		{name: "private recovery", dsn: sqliteStorePrivateRecoveryDSN("/snapshot/.beads/beads.sqlite"), wantMode: "rw"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pragmas := dsnPragmas(t, tc.dsn)
			for _, pragma := range []string{"busy_timeout(5000)", "foreign_keys(1)", sqliteTuningPragma} {
				if !slices.Contains(pragmas, pragma) {
					t.Errorf("DSN %s is missing _pragma=%s (got %v)", tc.dsn, pragma, pragmas)
				}
			}
			parsed, err := url.Parse(tc.dsn)
			if err != nil {
				t.Fatalf("parsing DSN %q: %v", tc.dsn, err)
			}
			if got := parsed.Query().Get("mode"); got != tc.wantMode {
				t.Errorf("DSN mode = %q, want %q", got, tc.wantMode)
			}
		})
	}
}

// sqliteMeasuredOutPragmas are the pragmas that were tried on this DSN and
// removed, each with the reason a future reader needs before re-adding it from
// general SQLite advice. The reason is in the failure message deliberately: the
// point of this test is not to freeze a pragma list, it is to make sure the
// next person to reach for one of these reads the measurement first.
var sqliteMeasuredOutPragmas = map[string]string{
	"cache_size": "the page cache is per-connection, so this DSN charges it 9x " +
		"(1 writer + 8 pooled readers): cache_size(-64000) measured 1.19 GB of anonymous " +
		"memory and was SLOWER than no pragma at all, because every page-cache allocation " +
		"goes through modernc/libc's one global allocator mutex that all 8 readers share",
	"temp_store": "modernc skips the sorter's bump arena when the temp store is in memory, " +
		"so temp_store(MEMORY) makes every sorter record an individual malloc behind that same " +
		"global mutex: concurrent Ready() measured ~1.8x SLOWER than no pragma at all",
	"synchronous": "NORMAL lets a host crash discard the WAL tail, which regresses " +
		"recoverSequence's MAX-suffix allocator and reissues bead IDs that already escaped this " +
		"store; graph.seqfloor does not cover it because it is genesis-only, trails the " +
		"allocator, and exists only for the graph prefix",
}

// TestSQLiteStoreDSNOmitsMeasuredOutPragmas is the F1/F2/F3 guard. Every pragma
// on this DSN is multiplied by sqliteStorePerStoreConnections, and these three
// were each measured to be neutral or harmful at that multiplier.
func TestSQLiteStoreDSNOmitsMeasuredOutPragmas(t *testing.T) {
	dsns := []string{
		sqliteStoreDSN("/city/.gc/store/graph/beads.sqlite", false),
		sqliteStoreDSN("/city/.gc/store/graph/beads.sqlite", true),
		sqliteStorePrivateRecoveryDSN("/snapshot/.beads/beads.sqlite"),
	}
	for _, dsn := range dsns {
		for _, pragma := range dsnPragmas(t, dsn) {
			name, _, found := strings.Cut(pragma, "(")
			if !found {
				t.Errorf("DSN %s has malformed _pragma=%s", dsn, pragma)
				continue
			}
			if reason, measuredOut := sqliteMeasuredOutPragmas[name]; measuredOut {
				t.Errorf("DSN %s carries _pragma=%s across %d connections: %s",
					dsn, pragma, sqliteStorePerStoreConnections, reason)
			}
		}
	}
}

func sqlitePragmaValue(t *testing.T, conn *sql.Conn, pragma string) string {
	t.Helper()
	var value string
	if err := conn.QueryRowContext(context.Background(), "PRAGMA "+pragma).Scan(&value); err != nil {
		t.Fatalf("reading PRAGMA %s: %v", pragma, err)
	}
	return value
}

// checkoutAllConns holds every connection the pool will hand out at once, so
// the assertions below cover each one rather than whichever the pool reuses.
// That is the whole reason the pragmas ride the DSN instead of a post-open Exec.
//
// The context is bounded: asking for more connections than the pool will hand
// out blocks forever on database/sql's waiter queue, which surfaces as a
// package-wide test-binary timeout panic instead of a failure here.
func checkoutAllConns(t *testing.T, db *sql.DB, n int) []*sql.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conns := make([]*sql.Conn, 0, n)
	t.Cleanup(func() {
		for _, conn := range conns {
			_ = conn.Close()
		}
	})
	for i := 0; i < n; i++ {
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatalf("checking out connection %d of %d: %v", i, n, err)
		}
		conns = append(conns, conn)
	}
	return conns
}

// assertTuningPragmas checks the values every connection must report: the one
// tuned pragma, and the SQLite defaults the measured-out pragmas must leave in
// place. Checking the defaults behaviourally is what catches a pragma restated
// somewhere other than the DSN — the creation schema statements, for instance,
// which run on the store's only write connection.
func assertTuningPragmas(t *testing.T, conns []*sql.Conn) {
	t.Helper()
	for i, conn := range conns {
		for pragma, want := range map[string]string{
			"mmap_size":    "268435456",
			"cache_size":   "-2000", // SQLite's default.
			"temp_store":   "0",     // SQLite's default.
			"synchronous":  "2",     // FULL.
			"busy_timeout": "5000",
			"foreign_keys": "1",
		} {
			if got := sqlitePragmaValue(t, conn, pragma); got != want {
				t.Errorf("connection %d: PRAGMA %s = %s, want %s", i, pragma, got, want)
			}
		}
	}
}

func TestSQLiteStoreConnectionsApplyTuningPragmas(t *testing.T) {
	dir := t.TempDir()
	opened, err := OpenSQLiteStore(dir, WithSQLiteStoreIDPrefix(sqliteGraphPrefix))
	if err != nil {
		t.Fatalf("OpenSQLiteStore: %v", err)
	}
	store := opened.(*SQLiteStore)
	t.Cleanup(func() { _ = store.CloseStore() })

	// The write connection is created by applySchema on a brand-new database,
	// so this also guards the creation statements against drifting out of
	// lockstep with the DSN and silently overriding it for the process's only
	// writer.
	t.Run("write connection", func(t *testing.T) {
		assertTuningPragmas(t, checkoutAllConns(t, store.db, 1))
	})
	t.Run("read pool", func(t *testing.T) {
		assertTuningPragmas(t, checkoutAllConns(t, store.readDB, sqliteReadPoolSize))
	})
}

func TestSQLiteStoreReadOnlyConnectionsApplyTuningPragmas(t *testing.T) {
	dir := t.TempDir()
	opened, err := OpenSQLiteStore(dir, WithSQLiteStoreIDPrefix(sqliteGraphPrefix))
	if err != nil {
		t.Fatalf("OpenSQLiteStore writer: %v", err)
	}
	if err := opened.(*SQLiteStore).CloseStore(); err != nil {
		t.Fatalf("CloseStore writer: %v", err)
	}

	opened, err = OpenSQLiteStore(dir, WithSQLiteStoreReadOnly(), WithSQLiteStoreIDPrefix(sqliteGraphPrefix))
	if err != nil {
		t.Fatalf("OpenSQLiteStore read-only: %v", err)
	}
	store := opened.(*SQLiteStore)
	t.Cleanup(func() { _ = store.CloseStore() })

	if _, err := store.List(ListQuery{AllowScan: true, IncludeClosed: true}); err != nil {
		t.Fatalf("List through tuned read-only store: %v", err)
	}

	// Checking out the whole pool has to come last: it leaves no connection
	// for List.
	assertTuningPragmas(t, checkoutAllConns(t, store.readDB, sqliteReadPoolSize))
}

// TestSQLiteStoreKeepsFullSynchronousUntilTheSequenceFloorLeads states the
// invariant behind the synchronous entry in sqliteMeasuredOutPragmas rather
// than restating the pragma value.
//
// The allocator used to be rebuilt at open from durable rows alone, so NORMAL
// (which can drop the WAL tail on a host crash) would regress it and reissue
// ids that had already escaped. The persisted floor now leads the allocator: a
// block is fsynced before any id in it is handed out. The test pins that
// premise (floor >= every id handed out) and keeps FULL pinned too — rows the
// caller was told exist are a separate durability decision, not this one.
func TestSQLiteStoreKeepsFullSynchronousUntilTheSequenceFloorLeads(t *testing.T) {
	dir := t.TempDir()
	opened, err := OpenSQLiteStore(dir, WithSQLiteStoreIDPrefix(sqliteGraphPrefix))
	if err != nil {
		t.Fatalf("OpenSQLiteStore: %v", err)
	}
	store := opened.(*SQLiteStore)
	t.Cleanup(func() { _ = store.CloseStore() })

	escaped := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		created, err := store.Create(Bead{Title: fmt.Sprintf("escaped %d", i), Status: "open", Type: "task"})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		escaped = append(escaped, created.ID)
	}
	floor, err := store.SequenceFloor()
	if err != nil {
		t.Fatalf("SequenceFloor: %v", err)
	}
	store.sequenceFloorMu.Lock()
	minted := store.seq
	store.sequenceFloorMu.Unlock()
	if minted == 0 {
		t.Fatal("no ids were minted, so the guard below would be vacuous")
	}
	if floor < minted {
		t.Fatalf("sequence floor %d trails the allocator at %d after minting %v; a crash could reissue them", floor, minted, escaped)
	}

	conn := checkoutAllConns(t, store.db, 1)[0]
	if got := sqlitePragmaValue(t, conn, "synchronous"); got != "2" {
		t.Errorf("write connection PRAGMA synchronous = %s, want 2 (FULL): committed rows must survive a host crash (floor %d, minted %d, ids %v)", got, floor, minted, escaped)
	}
}

// sqliteDSNBuilders are every DSN construction a store, a writer, a snapshot
// and a restore open a database through, with the mode each one pins.
var sqliteDSNBuilders = []struct {
	name     string
	build    func(path string) string
	wantMode string
}{
	{name: "read-write", build: func(p string) string { return sqliteStoreDSN(p, false) }},
	{name: "read-only", build: func(p string) string { return sqliteStoreDSN(p, true) }, wantMode: "ro"},
	{name: "writer", build: sqliteStoreWriterDSN, wantMode: "rw"},
	{name: "private recovery", build: sqliteStorePrivateRecoveryDSN, wantMode: "rw"},
	{name: "snapshot source", build: sqliteSnapshotSourceDSN, wantMode: "ro"},
}

// A Windows drive-letter path has to come out as file:///C:/..., an empty
// authority and a leading "/" before the drive letter. url.URL renders a path
// with no leading "/" as file://C:..., and SQLite reads everything up to the
// next "/" as the authority and refuses it ("invalid uri authority"). The cases
// are lexical so they run on every OS.
func TestSQLiteDSNRendersWindowsDrivePathsWithAnEmptyAuthority(t *testing.T) {
	const want = "/C:/Users/Jim Wordelman/city/.gc/store/graph/beads.sqlite"
	paths := map[string]string{
		"backslashes":   `C:\Users\Jim Wordelman\city\.gc\store\graph\beads.sqlite`,
		"forward slash": "C:/Users/Jim Wordelman/city/.gc/store/graph/beads.sqlite",
	}
	for pathName, path := range paths {
		for _, b := range sqliteDSNBuilders {
			t.Run(pathName+"/"+b.name, func(t *testing.T) {
				dsn := b.build(path)
				parsed, err := url.Parse(dsn)
				if err != nil {
					t.Fatalf("parsing DSN %q: %v", dsn, err)
				}
				if parsed.Scheme != "file" {
					t.Errorf("DSN %q scheme = %q, want file", dsn, parsed.Scheme)
				}
				if parsed.Host != "" {
					t.Errorf("DSN %q host = %q, want an empty authority (SQLite refuses file://C:...)", dsn, parsed.Host)
				}
				if parsed.Path != want {
					t.Errorf("DSN %q path = %q, want %q", dsn, parsed.Path, want)
				}
				if got := parsed.Query().Get("mode"); got != b.wantMode {
					t.Errorf("DSN %q mode = %q, want %q", dsn, got, b.wantMode)
				}
				if !slices.Contains(dsnPragmas(t, dsn), "busy_timeout(5000)") {
					t.Errorf("DSN %q lost its busy_timeout pragma", dsn)
				}
			})
		}
	}
}

// A POSIX path renders as it always has: file:///city/..., with the path and
// the query encoded independently so a space, '#', '?' or '%' in a directory
// name cannot leak into the query or fragment.
func TestSQLiteDSNKeepsPOSIXPathsUnchanged(t *testing.T) {
	const path = "/city dir/a#b?c%d/beads.sqlite"
	for _, b := range sqliteDSNBuilders {
		t.Run(b.name, func(t *testing.T) {
			dsn := b.build(path)
			if !strings.HasPrefix(dsn, "file:///city%20dir/a%23b%3Fc%25d/beads.sqlite?") {
				t.Errorf("DSN %q does not start with the percent-encoded POSIX path", dsn)
			}
			parsed, err := url.Parse(dsn)
			if err != nil {
				t.Fatalf("parsing DSN %q: %v", dsn, err)
			}
			if parsed.Host != "" || parsed.Path != path || parsed.Fragment != "" {
				t.Errorf("DSN %q parsed to host=%q path=%q fragment=%q, want an empty host, path %q and no fragment", dsn, parsed.Host, parsed.Path, parsed.Fragment, path)
			}
		})
	}
}
