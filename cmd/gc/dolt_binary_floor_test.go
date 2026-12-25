package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// writeVersionedFakeDolt writes a dolt stub that reports version and records
// any sql-server launch. The stub never binds a port.
func writeVersionedFakeDolt(t *testing.T, version, marker string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fake requires POSIX sh")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		"case \"$1\" in\n" +
		"  version) echo 'dolt version " + version + "' ;;\n" +
		"  sql-server) echo SPAWN >> " + shellQuote(marker) + "; exit 1 ;;\n" +
		"  *) echo \"unexpected dolt args: $*\" >&2; exit 2 ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(dir, "dolt"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
	return dir
}

func TestStartManagedDoltProcessRefusesBelowFloorBinary(t *testing.T) {
	city, _ := raceTestCity(t, "")
	shimLockReleaseTimeout(t, 150*time.Millisecond)

	marker := filepath.Join(t.TempDir(), "spawn.log")
	fakeDir := writeVersionedFakeDolt(t, "2.2.3", marker)
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	origStart := managedDoltStartSQLServerFn
	t.Cleanup(func() { managedDoltStartSQLServerFn = origStart })
	spawned := false
	managedDoltStartSQLServerFn = func(string, string, string, *os.File) (managedDoltStartedProcess, error) {
		spawned = true
		return managedDoltStartedProcess{}, errors.New("must not spawn a below-floor dolt")
	}

	_, err := startManagedDoltProcessWithOptions(city, "127.0.0.1", "13317", "root", "warning", -1, 2*time.Second, false)
	if err == nil || !strings.Contains(err.Error(), "dolt (found v2.2.3, need v2.6.0+)") {
		t.Fatalf("start error = %v, want dolt (found v2.2.3, need v2.6.0+)", err)
	}
	if spawned {
		t.Fatal("start spawned dolt sql-server from a below-floor binary")
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("below-floor dolt sql-server was launched")
	}
}

func TestStartManagedDoltProcessAllowsFloorBinary(t *testing.T) {
	city, _ := raceTestCity(t, "")
	shimLockReleaseTimeout(t, 150*time.Millisecond)

	marker := filepath.Join(t.TempDir(), "spawn.log")
	fakeDir := writeVersionedFakeDolt(t, "2.6.0", marker)
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	origStart := managedDoltStartSQLServerFn
	t.Cleanup(func() { managedDoltStartSQLServerFn = origStart })
	sentinel := errors.New("spawn reached")
	managedDoltStartSQLServerFn = func(string, string, string, *os.File) (managedDoltStartedProcess, error) {
		return managedDoltStartedProcess{}, sentinel
	}

	_, err := startManagedDoltProcessWithOptions(city, "127.0.0.1", "13317", "root", "warning", -1, 2*time.Second, false)
	if !errors.Is(err, sentinel) {
		t.Fatalf("start error = %v, want the stubbed spawn error for a 2.6.0 binary", err)
	}
}

func TestStartManagedDoltSQLServerRefusesBelowFloorBinary(t *testing.T) {
	withManagedDoltTestMode(t, false)
	t.Setenv(managedDoltTestModeEnv, "")
	t.Setenv(managedDoltScopeWatchdogEnv, "0")

	marker := filepath.Join(t.TempDir(), "spawn.log")
	fakeDir := writeVersionedFakeDolt(t, "2.2.3", marker)
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	dir := t.TempDir()
	configPath := filepath.Join(dir, "dolt-config.yaml")
	logPath := filepath.Join(dir, "dolt.log")
	if err := os.WriteFile(configPath, []byte("log_level: warning\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("open log: %v", err)
	}
	defer logFile.Close() //nolint:errcheck

	_, err = startManagedDoltSQLServer("", configPath, logPath, logFile)
	if err == nil || !strings.Contains(err.Error(), "dolt (found v2.2.3, need v2.6.0+)") {
		t.Fatalf("direct spawn error = %v, want dolt (found v2.2.3, need v2.6.0+)", err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("direct spawn launched a below-floor dolt sql-server")
	}
}
