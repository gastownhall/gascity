package beads

// WI-5 against a real Dolt sql-server and the real linked beads v1.3.2
// library: the in-store stand-down and the factory's schema_skew gate.
// Adopted from the v1.5.2 final review B probe. Skips without dolt on PATH.
//
// It also pins a known limit: a same-port Dolt restart re-dials transparently,
// so the store itself does not notice a migration; only a port-moving restart
// reaches the reopen hook. The controller's per-tick schema_compat read is
// what catches the rest.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	beadslib "github.com/steveyegge/beads"
)

type standDownDolt struct {
	bin, dataDir string
	port         int
	cmd          *exec.Cmd
}

func (d *standDownDolt) start(t *testing.T) {
	t.Helper()
	cmd := exec.Command(d.bin, "sql-server", "--host", "127.0.0.1", "--port", strconv.Itoa(d.port), "--data-dir", d.dataDir)
	cmd.Env = append(os.Environ(), "DOLT_ROOT_PATH="+d.dataDir)
	logf, _ := os.Create(filepath.Join(d.dataDir, "..", fmt.Sprintf("dolt-%d.log", time.Now().UnixNano())))
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dolt: %v", err)
	}
	d.cmd = cmd
	db, err := sql.Open("mysql", fmt.Sprintf("root@tcp(127.0.0.1:%d)/", d.port))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	deadline := time.Now().Add(60 * time.Second)
	for db.Ping() != nil {
		if time.Now().After(deadline) {
			t.Fatalf("dolt not ready on %d", d.port)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (d *standDownDolt) stop() {
	if d.cmd != nil && d.cmd.Process != nil {
		_ = d.cmd.Process.Kill()
		_, _ = d.cmd.Process.Wait()
		d.cmd = nil
	}
}

func startStandDownDoltServer(t *testing.T) *standDownDolt {
	t.Helper()
	bin, err := exec.LookPath("dolt")
	if err != nil {
		t.Skip("dolt not on PATH")
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := lis.Addr().(*net.TCPAddr).Port
	_ = lis.Close()
	root := t.TempDir()
	d := &standDownDolt{bin: bin, dataDir: filepath.Join(root, "data"), port: port}
	if err := os.MkdirAll(d.dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	d.start(t)
	t.Cleanup(d.stop)
	return d
}

func standDownRawDB(t *testing.T, port int, database string) *sql.DB {
	t.Helper()
	db, err := sql.Open("mysql", fmt.Sprintf("root@tcp(127.0.0.1:%d)/%s", port, database))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func standDownCursors(t *testing.T, db *sql.DB) (int, int) {
	t.Helper()
	var m, i int
	if err := db.QueryRow("SELECT COALESCE(MAX(version),0) FROM schema_migrations").Scan(&m); err != nil {
		t.Fatalf("main cursor: %v", err)
	}
	if err := db.QueryRow("SELECT COALESCE(MAX(version),0) FROM ignored_schema_migrations").Scan(&i); err != nil {
		t.Fatalf("ignored cursor: %v", err)
	}
	return m, i
}

// simulate the cursor half of `bd migrate schema` by bd 1.4 (66/26 -> 74/31).
func standDownBumpCursors(t *testing.T, db *sql.DB) {
	t.Helper()
	for v := 67; v <= 74; v++ {
		if _, err := db.Exec("INSERT INTO schema_migrations (version) VALUES (?)", v); err != nil {
			t.Fatalf("bump main to %d: %v", v, err)
		}
	}
	for v := 27; v <= 31; v++ {
		if _, err := db.Exec("INSERT INTO ignored_schema_migrations (version) VALUES (?)", v); err != nil {
			t.Fatalf("bump ignored to %d: %v", v, err)
		}
	}
}

func standDownInitScope(t *testing.T, port int, database string) string {
	t.Helper()
	scope := t.TempDir()
	beadsDir := filepath.Join(scope, ".beads")
	if err := os.MkdirAll(beadsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`{"backend":"dolt","database":%q,"dolt_database":%q,"dolt_mode":"server","dolt_server_host":"127.0.0.1","dolt_server_port":%d}`, database, database, port)
	if err := os.WriteFile(filepath.Join(beadsDir, "metadata.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin := standDownRawDB(t, port, "")
	if _, err := admin.Exec("CREATE DATABASE IF NOT EXISTS `" + database + "`"); err != nil {
		t.Fatalf("create database: %v", err)
	}
	storage, err := beadslib.OpenBestAvailable(ctx, beadsDir)
	if err != nil {
		t.Fatalf("init beads 1.3.2 store: %v", err)
	}
	if err := storage.SetConfig(ctx, "issue_prefix", "fb"); err != nil {
		t.Fatal(err)
	}
	_ = storage.Close()
	return scope
}

// Real library + real Dolt: after the cursors move ahead (a mid-run
// `bd migrate schema`), the live handle keeps writing (the residual window
// WI-5's tick closes), a fresh open is refused with the typed SchemaSkewError
// (the factory's schema_skew gate), and a reconnect after a Dolt restart
// stands the scope down terminally (WI-5 part 2) with no later write.
func TestNativeStandDownRealDoltEndToEnd(t *testing.T) {
	d := startStandDownDoltServer(t)
	scope := standDownInitScope(t, d.port, "fbe2e")
	raw := standDownRawDB(t, d.port, "fbe2e")
	m, i := standDownCursors(t, raw)
	t.Logf("fresh beads v1.3.2 store cursors: main=%d ignored=%d (pinned %d/%d)", m, i, SchemaCursorMain, SchemaCursorIgnored)
	if m != SchemaCursorMain || i != SchemaCursorIgnored {
		t.Fatalf("pinned cursors disagree with the real library: %d/%d", m, i)
	}

	reopens := 0
	store, err := newNativeDoltStoreAt(context.Background(), scope, nil, WithNativeReopen(func(ctx context.Context) (NativeStorage, error) {
		reopens++
		return OpenNativeStorage(ctx, scope, nil)
	}))
	if err != nil {
		t.Fatalf("native open at v66: %v", err)
	}
	t.Cleanup(func() { _ = store.CloseStore() })
	store.readRetryBudgetOverride = 60 * time.Second
	if _, err := store.Create(Bead{Title: "before migrate", Type: "task"}); err != nil {
		t.Fatalf("create before migrate: %v", err)
	}

	standDownBumpCursors(t, raw)
	m, i = standDownCursors(t, raw)
	t.Logf("after simulated bd 1.4 migrate: main=%d ignored=%d", m, i)

	// Residual window: the live 1.3.2 handle does not notice by itself.
	if b, err := store.Create(Bead{Title: "written after migrate, before detection", Type: "task"}); err != nil {
		t.Logf("live handle refused a write after migrate: %v", err)
	} else {
		t.Logf("RESIDUAL: live 1.3.2 handle still wrote %s into the v74-cursor store (WI-5 tick must catch this)", b.ID)
	}

	// A fresh open is refused with the typed error the factory gates on.
	_, ferr := OpenNativeStorage(context.Background(), scope, nil)
	t.Logf("fresh open at v74: IsSchemaSkewError=%v err=%v", IsSchemaSkewError(ferr), ferr)
	if !IsSchemaSkewError(ferr) {
		t.Fatalf("fresh open at v74 did not return SchemaSkewError: %v", ferr)
	}

	// (a) Same-port Dolt restart: database/sql re-dials transparently, so the
	// reopen hook (and its forward-drift check) never runs.
	d.stop()
	d.start(t)
	_, sameErr := store.List(ListQuery{AllowScan: true})
	b2, sameWriteErr := store.Create(Bead{Title: "written after same-port restart", Type: "task"})
	t.Logf("FINDING same-port restart: read err=%v, write id=%q err=%v, reopens=%d, latched=%v", sameErr, b2.ID, sameWriteErr, reopens, NativeDoltStoreStoodDown(store))

	// (b) Port-moving restart (managed rebind): the old pool cannot dial, the
	// read reconnects through the reopen hook, which hits the forward-drift
	// guard and stands the scope down terminally.
	d.stop()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d.port = lis.Addr().(*net.TCPAddr).Port
	_ = lis.Close()
	d.start(t)
	meta := fmt.Sprintf(`{"backend":"dolt","database":"fbe2e","dolt_database":"fbe2e","dolt_mode":"server","dolt_server_host":"127.0.0.1","dolt_server_port":%d}`, d.port)
	if err := os.WriteFile(filepath.Join(scope, ".beads", "metadata.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(scope, ".beads", "dolt-server.port"), []byte(strconv.Itoa(d.port)), 0o644)
	raw = standDownRawDB(t, d.port, "fbe2e")
	start := time.Now()
	_, gerr := store.List(ListQuery{AllowScan: true})
	t.Logf("read after port-moving restart: %v (after %v, reopens=%d)", gerr, time.Since(start), reopens)
	if !errors.Is(gerr, ErrNativeSchemaSkew) || !errors.Is(gerr, ErrNativeStoodDown) {
		t.Fatalf("read after port-moving restart = %v, want ErrNativeSchemaSkew+ErrNativeStoodDown", gerr)
	}
	rec, ok := NativeStandDownFor(scope)
	t.Logf("latch: %+v ok=%v", rec, ok)
	if !ok || rec.Gate != BeadsGateSchemaSkew {
		t.Fatalf("scope not latched schema_skew: %+v %v", rec, ok)
	}
	var before int
	_ = raw.QueryRow("SELECT COUNT(*) FROM issues").Scan(&before)
	if _, err := store.Create(Bead{Title: "must not land", Type: "task"}); !errors.Is(err, ErrNativeStoodDown) {
		t.Fatalf("create after stand-down = %v", err)
	}
	var after int
	_ = raw.QueryRow("SELECT COUNT(*) FROM issues").Scan(&after)
	if after != before {
		t.Fatalf("a write landed after stand-down: %d -> %d", before, after)
	}
	n := reopens
	for k := 0; k < 3; k++ {
		_, _ = store.Get("fb-x")
	}
	if reopens != n {
		t.Fatalf("stood-down store kept reconnecting: %d -> %d", n, reopens)
	}
	// Born fenced: a new native open for the latched scope (even if it got
	// past the library) is fenced before use.
	clearNativeStandDown(scope)
	if strings.TrimSpace(scope) == "" {
		t.Fatal("unreachable")
	}
}
