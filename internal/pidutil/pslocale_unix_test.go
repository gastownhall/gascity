//go:build unix

package pidutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestPSCmdlineReadsANonASCIIPathUnderACLocale covers the ps argv fallback.
// ps renders a non-ASCII byte by the locale's character set (macOS prints "é"
// as "M-CM-)" under C, procps prints "?"), so psCmdline must run ps under a
// UTF-8 locale for an argument to come back as written.
func TestPSCmdlineReadsANonASCIIPathUnderACLocale(t *testing.T) {
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("ps not available")
	}
	if utf8Locale() == "" {
		t.Skip("no UTF-8 locale on this host to read ps output under")
	}
	dir := filepath.Join(t.TempDir(), "café")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "serve")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntrap 'exit 0' TERM\nwhile :; do sleep 0.1; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(script, "--config", filepath.Join(dir, "config.yaml"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", script, err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
	})

	t.Setenv("LC_ALL", "C")
	argv, err := psCmdline(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("psCmdline(%d): %v", cmd.Process.Pid, err)
	}
	if want := filepath.Join(dir, "config.yaml"); !strings.Contains(strings.Join(argv, " "), want) {
		t.Fatalf("psCmdline(%d) = %q, want it to name %s", cmd.Process.Pid, argv, want)
	}
}
