//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDoltProcessArgsReadANonASCIIPathWhateverTheLocale covers the ps readers
// that recognize the managed dolt server by its command line. ps renders a
// non-ASCII byte by the locale's character set (macOS prints "é" as "M-CM-)"
// under C, procps prints "?"), so each reader must run ps under a UTF-8 locale
// for a city path with a non-ASCII byte to match as written. The orphan-reap
// scan is one of them: a mangled --config is not recognized as a test's.
func TestDoltProcessArgsReadANonASCIIPathWhateverTheLocale(t *testing.T) {
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("ps not available")
	}
	if !hostHasUTF8Locale() {
		t.Skip("no UTF-8 locale on this host to read ps output under")
	}

	dir := filepath.Join(t.TempDir(), "café")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "dolt-config.yaml")
	pid := startVerifyOurServerFake(t, config)

	for _, loc := range []struct{ name, key, value string }{
		{"LC_ALL=C", "LC_ALL", "C"},
		{"LANG unset", "LANG", ""},
	} {
		t.Run(loc.name, func(t *testing.T) {
			t.Setenv("LC_ALL", "")
			t.Setenv("LC_CTYPE", "")
			t.Setenv(loc.key, loc.value)

			args, err := processArgsFromPS(pid, processArgsPSTimeout)
			if err != nil {
				t.Fatalf("processArgsFromPS(%d): %v", pid, err)
			}
			if !containsProcessConfig(args, config) {
				t.Fatalf("processArgsFromPS(%d) = %q, want it to name --config %s", pid, args, config)
			}
			if got := managedPIDFromPSByConfig(config); got != pid {
				t.Fatalf("managedPIDFromPSByConfig(%s) = %d, want %d", config, got, pid)
			}
			if !strings.Contains(strings.Join(doltPSLines(), "\n"), config) {
				t.Fatalf("doltPSLines() does not name %s", config)
			}
			if got := psLStartConfigPath(t, pid); got != config {
				t.Fatalf("psLStartCommandLines() gives pid %d --config %q, want %q", pid, got, config)
			}
		})
	}
}

// psLStartConfigPath returns the --config path the orphan-reap scan reads for
// pid, or "" when the scan does not list pid as a dolt sql-server.
func psLStartConfigPath(t *testing.T, pid int) string {
	t.Helper()
	lines, err := psLStartCommandLines()
	if err != nil {
		t.Fatalf("psLStartCommandLines: %v", err)
	}
	for _, line := range lines {
		if proc, ok := parseDoltPSLine(line, nil); ok && proc.PID == pid {
			return extractConfigPath(proc.Argv)
		}
	}
	return ""
}
