package beads

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// TestVacuumSQLiteIntoCopiesALiveWALDatabase snapshots a binding while a
// writer keeps committing to it under WAL. The copy must pass
// integrity_check, open as a store, and hold a consistent prefix of the
// writer's rows: every row it holds has its edge, and it holds at least every
// row committed before the snapshot began.
func TestVacuumSQLiteIntoCopiesALiveWALDatabase(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenSQLiteStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.(interface{ CloseStore() error }).CloseStore() //nolint:errcheck // test cleanup
	anchor, err := store.Create(Bead{Title: "anchor"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		b, err := store.Create(Bead{Title: "before"})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.DepAdd(b.ID, anchor.ID, "blocks"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, sqliteStoreFilename+"-wal")); err != nil {
		t.Fatalf("the fixture is not a live WAL database: %v", err)
	}

	var stop atomic.Bool
	var wg sync.WaitGroup
	var writeErr atomic.Value
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			// The row and its edge in one transaction, so a consistent copy
			// holds both or neither.
			_, err := store.Create(Bead{Title: "during", Needs: []string{"blocks:" + anchor.ID}})
			if err != nil {
				writeErr.Store(err)
				return
			}
		}
	}()
	dst := filepath.Join(t.TempDir(), sqliteStoreFilename)
	snapErr := VacuumSQLiteInto(context.Background(), filepath.Join(dir, sqliteStoreFilename), dst)
	stop.Store(true)
	wg.Wait()
	if snapErr != nil {
		t.Fatalf("VacuumSQLiteInto under a live writer: %v", snapErr)
	}
	if err, _ := writeErr.Load().(error); err != nil {
		t.Fatalf("the snapshot blocked or broke the live writer: %v", err)
	}
	if err := SQLiteIntegrityCheck(context.Background(), dst); err != nil {
		t.Fatalf("the copy taken under a live writer: %v", err)
	}

	copied, err := OpenSQLiteStore(filepath.Dir(dst), WithSQLiteStoreReadOnly())
	if err != nil {
		t.Fatalf("opening the snapshot as a store: %v", err)
	}
	defer copied.(interface{ CloseStore() error }).CloseStore() //nolint:errcheck // test cleanup
	rows, err := copied.List(ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 51 {
		t.Fatalf("the snapshot holds %d rows, fewer than the 51 committed before it began", len(rows))
	}
	for _, b := range rows {
		if b.ID == anchor.ID {
			continue
		}
		deps, err := copied.DepList(b.ID, "down")
		if err != nil {
			t.Fatal(err)
		}
		if len(deps) != 1 {
			t.Fatalf("snapshot row %s has %d edges, want its 1: the copy is not one transaction", b.ID, len(deps))
		}
	}
}

// TestSQLiteIntegrityCheckRefusesACorruptCopy damages a page of a good copy;
// the check must fail rather than pass a file that merely opens.
func TestSQLiteIntegrityCheckRefusesACorruptCopy(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenSQLiteStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, err := store.Create(Bead{Title: strings.Repeat("x", 200)}); err != nil {
			t.Fatal(err)
		}
	}
	_ = store.(interface{ CloseStore() error }).CloseStore()
	dst := filepath.Join(t.TempDir(), "copy.sqlite")
	if err := VacuumSQLiteInto(context.Background(), filepath.Join(dir, sqliteStoreFilename), dst); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	// Overwrite the middle of the file, past the header and the schema page.
	for i := len(data) / 2; i < len(data)/2+4096 && i < len(data); i++ {
		data[i] = 0xA5
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SQLiteIntegrityCheck(context.Background(), dst); err == nil {
		t.Fatal("integrity_check passed a copy with a damaged page")
	}
}

// TestSQLiteSnapshotHelpers covers the restore's building blocks: a copy
// switched to WAL records it in its header; the no-mmap read-only store reads
// and refuses writes; ids list sorted; a checkpoint under another connection's
// open read is busy; the id floor only rises.
func TestSQLiteSnapshotHelpers(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := OpenSQLiteStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var created []string
	for range 3 {
		b, err := store.Create(Bead{Title: "row"})
		if err != nil {
			t.Fatal(err)
		}
		created = append(created, b.ID)
	}
	src := filepath.Join(dir, sqliteStoreFilename)
	if wal, err := SQLiteFileIsWAL(src); err != nil || !wal {
		t.Fatalf("a store's database is not WAL in its header: %v %v", wal, err)
	}

	// A reader holding a read transaction open keeps the checkpoint from
	// truncating the WAL.
	tx, err := store.(*SQLiteStore).readDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM beads").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Bead{Title: "after the reader"}); err != nil {
		t.Fatal(err)
	}
	if err := CheckpointSQLiteWAL(ctx, src); !errors.Is(err, ErrSQLiteCheckpointBusy) {
		t.Fatalf("checkpoint under an open read = %v, want ErrSQLiteCheckpointBusy", err)
	}
	_ = tx.Rollback()
	_ = store.(*SQLiteStore).CloseStore()

	dst := filepath.Join(t.TempDir(), sqliteStoreFilename)
	if err := VacuumSQLiteInto(ctx, src, dst); err != nil {
		t.Fatal(err)
	}
	if wal, _ := SQLiteFileIsWAL(dst); wal {
		t.Fatal("the VACUUM INTO copy is WAL; the snapshot documents rollback-journal")
	}
	ids, err := SQLiteBeadIDs(ctx, dst)
	if err != nil || len(ids) != 4 || !sort.StringsAreSorted(ids) {
		t.Fatalf("SQLiteBeadIDs = %v, %v", ids, err)
	}
	hw, err := SQLiteSequenceHighWaterAt(dst, sqliteDefaultPrefix)
	if err != nil || hw != 4 {
		t.Fatalf("high-water = %d, %v; want 4", hw, err)
	}
	copied, err := OpenSQLiteStore(filepath.Dir(dst), WithSQLiteStoreReadOnlyNoMmap())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := copied.Get(created[0]); err != nil || got.ID != created[0] {
		t.Fatalf("no-mmap read = %v, %v", got.ID, err)
	}
	if _, err := copied.Create(Bead{Title: "a write"}); err == nil {
		t.Fatal("the read-only no-mmap store accepted a write")
	}
	_ = copied.(*SQLiteStore).CloseStore()
	if err := SetSQLiteJournalModeWAL(ctx, dst); err != nil {
		t.Fatal(err)
	}
	if wal, _ := SQLiteFileIsWAL(dst); !wal {
		t.Fatal("SetSQLiteJournalModeWAL left the header in rollback-journal mode")
	}

	floorDir := t.TempDir()
	if got, err := RaiseSQLiteSequenceFloorPast(floorDir, "gcg", []int64{10}); err != nil || got != 10 {
		t.Fatalf("raise to 10 = %d, %v", got, err)
	}
	if got, err := RaiseSQLiteSequenceFloorPast(floorDir, "gcg", []int64{4}); err != nil || got != 10 {
		t.Fatalf("raise to 4 = %d, %v; want 10 (never lowered)", got, err)
	}
	if floor, err := SQLiteSequenceFloorAt(floorDir, "gcg"); err != nil || floor != 10 {
		t.Fatalf("floor = %d, %v; want 10", floor, err)
	}
}

// TestSQLiteMetadataValues reads the distinct values of one metadata key from
// a live database whose rows are still in its WAL: both tiers and closed rows
// count, each value once and sorted, and other keys and unstamped rows do not.
func TestSQLiteMetadataValues(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := OpenSQLiteStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.(*SQLiteStore).CloseStore() //nolint:errcheck // test cleanup
	for _, b := range []Bead{
		{Title: "committed", Metadata: map[string]string{"stamp": "rig:b"}},
		{Title: "ephemeral", Ephemeral: true, Metadata: map[string]string{"stamp": "rig:a"}},
		{Title: "the same stamp again", Metadata: map[string]string{"stamp": "rig:b"}},
		{Title: "another key", Metadata: map[string]string{"other": "rig:c"}},
		{Title: "unstamped"},
	} {
		if _, err := store.Create(b); err != nil {
			t.Fatal(err)
		}
	}
	closed, err := store.Create(Bead{Title: "closed", Metadata: map[string]string{"stamp": "work"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(closed.ID); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(dir, sqliteStoreFilename)
	if info, err := os.Stat(database + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("the fixture's rows are not in a live WAL: %v", err)
	}
	got, err := SQLiteMetadataValues(ctx, database, "stamp")
	if want := []string{"rig:a", "rig:b", "work"}; err != nil || strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("SQLiteMetadataValues = %v, %v; want %v", got, err, want)
	}
	if got, err := SQLiteMetadataValues(ctx, database, "absent"); err != nil || len(got) != 0 {
		t.Fatalf("values of a key no row holds = %v, %v; want none", got, err)
	}
	if _, err := SQLiteMetadataValues(ctx, filepath.Join(t.TempDir(), sqliteStoreFilename), "stamp"); err == nil {
		t.Fatal("reading a database that does not exist succeeded")
	}
}

// TestRaiseSQLiteSequenceFloorPastAWrappedRange is round-3 C: a database an
// older build wrapped holds negative auto ids, which come after every positive
// one in allocation order. With the floor sidecar gone, the raise must land
// on the wrapped high-water, not the positive one, or the next mint refuses
// (ErrSQLiteSequenceWrapped).
func TestRaiseSQLiteSequenceFloorPastAWrappedRange(t *testing.T) {
	dir := t.TempDir()
	opened, err := OpenSQLiteStore(dir, WithSQLiteStoreIDPrefix("gcg"))
	if err != nil {
		t.Fatal(err)
	}
	store := opened.(*SQLiteStore)
	for range 3 {
		if _, err := store.Create(Bead{Title: "positive"}); err != nil {
			t.Fatal(err)
		}
	}
	const wrapped = int64(-9223372036853998976)
	if _, err := store.CreateWithForeignID(Bead{ID: fmt.Sprintf("gcg-%d", wrapped), Title: "minted by a wrapping build"}); err != nil {
		t.Fatal(err)
	}
	_ = store.CloseStore()
	floors, _ := filepath.Glob(filepath.Join(dir, "*.seqfloor"))
	for _, f := range floors {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	db := filepath.Join(dir, sqliteStoreFilename)
	if hw, err := SQLiteSequenceHighWaterAt(db, "gcg"); err != nil || hw != wrapped {
		t.Fatalf("high-water = %d, %v; want the wrapped %d", hw, err, wrapped)
	}
	// A wrapped floor recorded elsewhere (a snapshot's) counts as later than
	// any positive one, with no database to read it from.
	if got, err := RaiseSQLiteSequenceFloorPast(t.TempDir(), "gcg", []int64{3, wrapped}); err != nil || got != wrapped {
		t.Fatalf("floor from a recorded wrapped floor = %d, %v; want %d", got, err, wrapped)
	}
	floor, err := RaiseSQLiteSequenceFloorPast(dir, "gcg", []int64{3}, db)
	if err != nil || floor != wrapped {
		t.Fatalf("floor = %d, %v; want the wrapped %d", floor, err, wrapped)
	}
	reopened, err := OpenSQLiteStore(dir, WithSQLiteStoreIDPrefix("gcg"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.(*SQLiteStore).CloseStore() //nolint:errcheck // test cleanup
	minted, err := reopened.Create(Bead{Title: "after the raise"})
	if err != nil {
		t.Fatalf("minting past the raised floor: %v", err)
	}
	if minted.ID != fmt.Sprintf("gcg-%d", wrapped+1) {
		t.Fatalf("minted %s, want the id after the wrapped high-water", minted.ID)
	}
}

// quickCheckFixture writes a closed, checkpointed SQLite store large enough
// that issue #9231's damage pattern lands on b-tree pages, and returns its
// database path.
func quickCheckFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	store, err := OpenSQLiteStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, err := store.Create(Bead{Title: strings.Repeat("x", 200)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.(interface{ CloseStore() error }).CloseStore(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, sqliteStoreFilename)
	if err := CheckpointSQLiteWAL(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	return path
}

// overwriteSQLiteBytes writes 0xA5 over n bytes at every offset from start to
// the end of the file, step bytes apart.
func overwriteSQLiteBytes(t *testing.T, path string, start, step int64, n int) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // test fixture
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	junk := []byte(strings.Repeat("\xa5", n))
	for off := start; off < info.Size(); off += step {
		if _, err := f.WriteAt(junk, off); err != nil {
			t.Fatal(err)
		}
		if step <= 0 {
			break
		}
	}
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
}

// TestSQLiteQuickCheckClassifiesDamage runs SQLiteQuickCheck over a healthy
// database, damaged b-tree pages (issue #9231's pattern), a damaged header,
// a missing file, a canceled context and an unreadable file: only the two
// damaged databases are ErrSQLiteCorrupt.
func TestSQLiteQuickCheckClassifiesDamage(t *testing.T) {
	ctx := context.Background()
	t.Run("healthy", func(t *testing.T) {
		path := quickCheckFixture(t)
		if err := SQLiteQuickCheck(ctx, path); err != nil {
			t.Fatalf("SQLiteQuickCheck of a healthy database: %v", err)
		}
	})
	for _, tc := range []struct {
		name        string
		start, step int64
		n           int
	}{
		{name: "damaged pages", start: 8192, step: 16384, n: 256},
		{name: "damaged header", start: 0, step: 0, n: 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := quickCheckFixture(t)
			overwriteSQLiteBytes(t, path, tc.start, tc.step, tc.n)
			err := SQLiteQuickCheck(ctx, path)
			if !errors.Is(err, ErrSQLiteCorrupt) {
				t.Fatalf("SQLiteQuickCheck of a %s database = %v, want ErrSQLiteCorrupt", tc.name, err)
			}
			text := err.Error()
			if !strings.Contains(text, path) {
				t.Errorf("the refusal %q does not name the database %s", text, path)
			}
			if _, finding, _ := strings.Cut(text, path+": "); strings.TrimSpace(finding) == "" {
				t.Errorf("the refusal %q carries no finding after the path", text)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "absent.sqlite")
		err := SQLiteQuickCheck(ctx, path)
		if err == nil || errors.Is(err, ErrSQLiteCorrupt) || !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("SQLiteQuickCheck of a missing file = %v, want fs.ErrNotExist and not ErrSQLiteCorrupt", err)
		}
		if _, statErr := os.Stat(path); !errors.Is(statErr, fs.ErrNotExist) {
			t.Fatalf("SQLiteQuickCheck created %s (stat: %v)", path, statErr)
		}
	})
	t.Run("canceled context", func(t *testing.T) {
		path := quickCheckFixture(t)
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		err := SQLiteQuickCheck(canceled, path)
		if err == nil || errors.Is(err, ErrSQLiteCorrupt) || !errors.Is(err, context.Canceled) {
			t.Fatalf("SQLiteQuickCheck under a canceled context = %v, want context.Canceled and not ErrSQLiteCorrupt", err)
		}
	})
	t.Run("permission denied", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads a mode-000 file")
		}
		path := quickCheckFixture(t)
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
		err := SQLiteQuickCheck(ctx, path)
		if err == nil || errors.Is(err, ErrSQLiteCorrupt) {
			t.Fatalf("SQLiteQuickCheck of an unreadable file = %v, want an unclassified error", err)
		}
	})
}

// TestSQLiteQuickCheckReportsABusyDatabaseUnclassified holds a rollback-mode
// database under BEGIN EXCLUSIVE and proves the probe answers busy — a fact
// about the lock, not about the pages — rather than corruption, once its
// busy_timeout has run out.
func TestSQLiteQuickCheckReportsABusyDatabaseUnclassified(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "busy.sqlite")
	db, err := sql.Open("sqlite", sqliteFileURI(path, url.Values{"mode": []string{"rwc"}}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck // test fixture
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close() //nolint:errcheck // test fixture
	if _, err := conn.ExecContext(context.Background(), "CREATE TABLE t (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatalf("taking the exclusive lock: %v", err)
	}
	err = SQLiteQuickCheck(context.Background(), path)
	if err == nil || errors.Is(err, ErrSQLiteCorrupt) {
		t.Fatalf("a busy database: %v; want an unclassified busy error", err)
	}
	if !strings.Contains(err.Error(), "locked") && !strings.Contains(err.Error(), "BUSY") {
		t.Fatalf("a busy database answered as something other than busy: %v", err)
	}
}

// TestSQLiteQuickCheckLeavesALiveWALDatabaseUntouched checks a WAL database
// while its writer holds it open with an un-checkpointed WAL: the check
// passes, the database file and its -wal are byte-for-byte unchanged, and the
// writer keeps committing afterwards.
func TestSQLiteQuickCheckLeavesALiveWALDatabaseUntouched(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenSQLiteStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.(interface{ CloseStore() error }).CloseStore() //nolint:errcheck // test cleanup
	for i := 0; i < 100; i++ {
		if _, err := store.Create(Bead{Title: strings.Repeat("w", 200)}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, sqliteStoreFilename)
	walPath := path + "-wal"
	if info, err := os.Stat(walPath); err != nil || info.Size() == 0 {
		t.Fatalf("the fixture has no un-checkpointed WAL (stat: %v)", err)
	}
	digest := func(p string) [sha256.Size]byte {
		t.Helper()
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256(data)
	}
	dbBefore, walBefore := digest(path), digest(walPath)

	if err := SQLiteQuickCheck(context.Background(), path); err != nil {
		t.Fatalf("SQLiteQuickCheck of a healthy live WAL database: %v", err)
	}

	if digest(path) != dbBefore {
		t.Error("SQLiteQuickCheck changed the database file")
	}
	if digest(walPath) != walBefore {
		t.Error("SQLiteQuickCheck changed the -wal file")
	}
	if _, err := store.Create(Bead{Title: "after"}); err != nil {
		t.Fatalf("the writer cannot commit after the check: %v", err)
	}
}
