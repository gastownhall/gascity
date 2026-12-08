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

	"github.com/gastownhall/gascity/internal/config"
)

// TestManagedDoltConfigConfinesSQLFileAccessOnRealDolt starts a real
// `dolt sql-server` from the config gc writes for its managed server and
// checks what SQL can reach on disk: nothing outside the confinement
// directory, and a file inside it (the positive control).
func TestManagedDoltConfigConfinesSQLFileAccessOnRealDolt(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real dolt sql-server")
	}
	doltPath, err := exec.LookPath("dolt")
	if err != nil {
		t.Skip("dolt not installed")
	}
	if out, err := exec.Command(doltPath, "version").CombinedOutput(); err == nil {
		t.Logf("%s", strings.TrimSpace(string(out)))
	}

	city := t.TempDir()
	home := filepath.Join(city, "home")
	dataDir := filepath.Join(city, ".beads", "dolt")
	for _, dir := range []string{home, dataDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(city, ".gc", "runtime", "packs", "dolt", "dolt-config.yaml")
	port := strconv.Itoa(reserveRandomTCPPort(t))
	if err := writeManagedDoltConfigFile(configPath, "127.0.0.1", port, dataDir, "warning", config.DoltConfig{}); err != nil {
		t.Fatalf("writeManagedDoltConfigFile: %v", err)
	}
	confined := wantManagedDoltSecureFileDir(t, configPath)

	resolvedCity, err := filepath.EvalSymlinks(city)
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(resolvedCity, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside-secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(city, "dolt.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close() //nolint:errcheck
	server := exec.Command(doltPath, "sql-server", "--config", configPath)
	server.Dir = dataDir
	server.Env = append(os.Environ(), "HOME="+home, "DOLT_ROOT_PATH="+home)
	server.Stdout = logFile
	server.Stderr = logFile
	if err := server.Start(); err != nil {
		t.Fatalf("start dolt sql-server: %v", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- server.Wait() }()
	t.Cleanup(func() {
		_ = server.Process.Kill()
		<-exited
		if t.Failed() {
			if data, err := os.ReadFile(logPath); err == nil {
				t.Logf("dolt sql-server log:\n%s", data)
			}
		}
	})

	db, err := managedDoltOpenDB("127.0.0.1", port, "root")
	if err != nil {
		t.Fatalf("open managed dolt db: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ready := time.NewTicker(100 * time.Millisecond)
	defer ready.Stop()
	for {
		if err := db.PingContext(ctx); err == nil {
			break
		}
		select {
		case err := <-exited:
			exited <- err
			t.Fatalf("dolt sql-server exited during startup: %v", err)
		case <-ctx.Done():
			t.Fatalf("dolt sql-server on port %s never became ready", port)
		case <-ready.C:
		}
	}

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

	outfile := filepath.Join(resolvedCity, "outfile.txt")
	if _, err := db.ExecContext(ctx, "SELECT 'written' INTO OUTFILE '"+outfile+"'"); err == nil {
		t.Fatalf("SELECT ... INTO OUTFILE %s outside the confinement directory succeeded, want a refusal", outfile)
	}
	if _, err := os.Stat(outfile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("INTO OUTFILE wrote %s outside the confinement directory (stat err %v)", outfile, err)
	}
}
