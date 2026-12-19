//go:build unix

package doctor

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestManagedDoltDoctorProcCmdlineReadsANonASCIIPathUnderACLocale covers the
// ps fallback used where there is no /proc. ps renders a non-ASCII byte by the
// locale's character set (macOS prints "é" as "M-CM-)" under C), so the doctor
// must read the command line under a UTF-8 locale to match the managed
// server's config path as written.
func TestManagedDoltDoctorProcCmdlineReadsANonASCIIPathUnderACLocale(t *testing.T) {
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("ps not available")
	}
	out, err := exec.Command("locale", "-a").Output()
	if err != nil || !strings.Contains(strings.ToLower(string(out)), "utf") {
		t.Skip("no UTF-8 locale on this host to read ps output under")
	}
	dir := filepath.Join(t.TempDir(), "café")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeDolt := filepath.Join(dir, "dolt")
	if err := os.WriteFile(fakeDolt, []byte("#!/bin/sh\ntrap 'exit 0' TERM\nwhile :; do sleep 0.1; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "dolt-config.yaml")
	cmd := exec.Command(fakeDolt, "sql-server", "--config", config)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fake dolt: %v", err)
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
	pid := cmd.Process.Pid
	if got := managedDoltDoctorProcCmdline(pid); !strings.Contains(got, config) {
		t.Fatalf("managedDoltDoctorProcCmdline(%d) = %q, want it to name %s", pid, got, config)
	}
	if !managedDoltDoctorProcessOwnsRuntime(pid, filepath.Join(dir, "data"), config) {
		t.Fatalf("managedDoltDoctorProcessOwnsRuntime(%d) = false for the server started with --config %s", pid, config)
	}
}
