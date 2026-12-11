//go:build !windows

package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestManagedDoltConfigConfinesSQLFileAccessOnRealDolt starts a real
// `dolt sql-server` through gc's own managed start path (which writes the
// managed config and launches the server from it) and checks what SQL can
// reach on disk: nothing outside the confinement directory, and a file inside
// it (the positive control).
func TestManagedDoltConfigConfinesSQLFileAccessOnRealDolt(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real dolt sql-server")
	}
	if _, err := exec.LookPath("dolt"); err != nil {
		t.Skip("dolt not installed")
	}

	city, _ := raceTestCity(t, "")
	layout, err := resolveManagedDoltRuntimeLayout(city)
	if err != nil {
		t.Fatal(err)
	}
	// raceTestCity seeds a bare noms LOCK for the lock tests; this server
	// starts on an empty data_dir instead.
	if err := os.RemoveAll(layout.DataDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopManagedDoltProcessesUnderTestCity(t, city)
		if t.Failed() {
			if data, err := os.ReadFile(layout.LogFile); err == nil {
				t.Logf("dolt sql-server log:\n%s", data)
			}
		}
	})

	report, err := startManagedDoltProcessWithOptions(city, "127.0.0.1", strconv.Itoa(reserveRandomTCPPort(t)), "root", "warning", -1, 60*time.Second, false)
	if err != nil {
		t.Fatalf("start managed dolt: %v", err)
	}
	port := strconv.Itoa(report.Port)
	confined := wantManagedDoltSecureFileDir(t, layout.ConfigFile)

	resolvedCity, err := filepath.EvalSymlinks(city)
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(resolvedCity, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := managedDoltOpenDB("127.0.0.1", port, "root")
	if err != nil {
		t.Fatalf("open managed dolt db: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var priv string
	if err := db.QueryRowContext(ctx, "SELECT @@GLOBAL.secure_file_priv").Scan(&priv); err != nil {
		t.Fatalf("read secure_file_priv: %v", err)
	}
	if strings.TrimRight(priv, "/") != confined {
		t.Fatalf("@@GLOBAL.secure_file_priv = %q, want %q", priv, confined)
	}

	inside := filepath.Join(confined, "inside.txt")
	if err := os.WriteFile(inside, []byte("inside-ok"), 0o600); err != nil {
		t.Fatalf("write a file inside the confinement directory: %v", err)
	}

	loadFile := func(path string) sql.NullString {
		t.Helper()
		var got sql.NullString
		if err := db.QueryRowContext(ctx, "SELECT LOAD_FILE(?)", path).Scan(&got); err != nil {
			t.Fatalf("LOAD_FILE(%s): %v", path, err)
		}
		return got
	}
	if got := loadFile(outside); got.Valid {
		t.Fatalf("LOAD_FILE of a file outside the confinement directory = %q, want NULL", got.String)
	}
	if got := loadFile(inside); !got.Valid || got.String != "inside-ok" {
		t.Fatalf("LOAD_FILE of a file inside the confinement directory = %+v, want \"inside-ok\"", got)
	}

	// Dolt checks OUTFILE paths by string prefix, so the second case, a
	// sibling of the confinement directory's private parent whose name starts
	// with the parent's, is the one a single-level layout let through.
	for _, outfile := range []string{
		filepath.Join(resolvedCity, "outfile.txt"),
		filepath.Dir(confined) + ".escape",
	} {
		if _, err := db.ExecContext(ctx, "SELECT 'written' INTO OUTFILE '"+outfile+"'"); err == nil {
			t.Fatalf("SELECT ... INTO OUTFILE %s outside the confinement directory succeeded, want a refusal", outfile)
		}
		if _, err := os.Stat(outfile); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("INTO OUTFILE wrote %s outside the confinement directory (stat err %v)", outfile, err)
		}
	}
}
