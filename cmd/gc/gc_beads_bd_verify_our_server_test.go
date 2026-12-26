//go:build unix

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// startVerifyOurServerFake starts a stand-in dolt sql-server whose command
// line reads "dolt sql-server --config <config>", like the server
// gc-beads-bd.sh launches, and stops it when the test ends.
func startVerifyOurServerFake(t *testing.T, config string) int {
	t.Helper()
	cmd := launchFakeDoltSQLServer(t, config, fakeDoltSQLServerShape{})
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}

// noUTF8LocaleExit is the status requireUTF8LocaleSh exits with. It is
// neither of verify_our_server's own verdicts, 0 and 1.
const noUTF8LocaleExit = 77

// requireUTF8LocaleSh ends a shell harness with noUTF8LocaleExit when the host
// has none of the UTF-8 locales the script reads ps output under.
const requireUTF8LocaleSh = "locale -a 2>/dev/null | grep -qxE 'C\\.UTF-8|C\\.utf8|en_US\\.UTF-8|en_US\\.utf8' || exit 77\n"

// TestVerifyOurServerRecognizesItsServerWhateverTheLocale covers the
// --config match in verify_our_server. ps renders a non-ASCII byte in a
// command line by locale: under C or an unset LANG, macOS prints "é" as
// "M-CM-)" and procps as "?". For a city path with a non-ASCII byte, the
// server must be recognized under every locale, and a server started with
// another config must still be refused.
func TestVerifyOurServerRecognizesItsServerWhateverTheLocale(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("ps not available")
	}

	scriptBytes, err := os.ReadFile(gcBinGuardScriptPath(t))
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	var fnSrc strings.Builder
	fnSrc.WriteString(requireUTF8LocaleSh)
	for _, name := range []string{"canonical_dir", "same_dir_path", "ps_args_utf8", "verify_our_server"} {
		fnSrc.WriteString(extractShellFunction(t, string(scriptBytes), name))
		fnSrc.WriteString("\n")
	}
	// No state file: the verdict rests on the server's command line alone.
	fnSrc.WriteString("load_state_field() { :; }\n")
	fnSrc.WriteString("verify_our_server \"$1\"\n")

	dir := filepath.Join(t.TempDir(), "café")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ourConfig := filepath.Join(dir, "dolt-config.yaml")
	ours := startVerifyOurServerFake(t, ourConfig)
	foreign := startVerifyOurServerFake(t, filepath.Join(dir, "other-config.yaml"))

	locales := []struct {
		name string
		env  []string
	}{
		{"LC_ALL=C", []string{"LC_ALL=C"}},
		{"LANG unset", nil},
		{"LANG=C.UTF-8", []string{"LANG=C.UTF-8"}},
	}
	for _, loc := range locales {
		for _, srv := range []struct {
			name string
			pid  int
			ours bool
		}{{"own server", ours, true}, {"foreign server", foreign, false}} {
			t.Run(loc.name+"/"+srv.name, func(t *testing.T) {
				env := append([]string{
					"PATH=" + os.Getenv("PATH"),
					"CONFIG_FILE=" + ourConfig,
					"DATA_DIR=" + filepath.Join(dir, "data"),
				}, loc.env...)
				_, stderr, runErr := runGCBeadsBdCommand(t, env, "sh", "-c", fnSrc.String(), "verify", strconv.Itoa(srv.pid))
				var exitErr *exec.ExitError
				if errors.As(runErr, &exitErr) && exitErr.ExitCode() == noUTF8LocaleExit {
					t.Skip("no UTF-8 locale on this host to read ps output under")
				}
				if srv.ours && runErr != nil {
					t.Fatalf("verify_our_server refused its own server (pid %d, --config %s): %v\nstderr:\n%s", srv.pid, ourConfig, runErr, stderr)
				}
				if !srv.ours && runErr == nil {
					t.Fatalf("verify_our_server accepted a server started with another config (pid %d)", srv.pid)
				}
			})
		}
	}
}
