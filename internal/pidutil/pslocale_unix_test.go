//go:build unix

package pidutil

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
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
	want := filepath.Join(t.TempDir(), "café", "sleep")
	cmd, _ := longLivedTestCommand()
	// argv[0] is free text to the kernel, so the path need not exist.
	cmd.Args[0] = want
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", want, err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	t.Setenv("LC_ALL", "C")
	// Start can return before the kernel has laid out the new image's argv.
	// The ASCII last argument shows it has, whatever ps made of the path.
	last := cmd.Args[len(cmd.Args)-1]
	deadline := time.Now().Add(10 * time.Second)
	for {
		argv, err := psCmdline(cmd.Process.Pid)
		if err == nil && len(argv) > 0 && argv[len(argv)-1] == last {
			if argv[0] != want {
				t.Fatalf("psCmdline(%d) = %q, want argv[0] %s", cmd.Process.Pid, argv, want)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("psCmdline(%d) = %q, %v; child never showed its argv", cmd.Process.Pid, argv, err)
		}
	}
}
