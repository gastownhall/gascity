//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// startVerifyOurServerFake starts a stand-in dolt sql-server whose command
// line reads "<dir>/dolt sql-server --config <config>", like the server
// gc-beads-bd.sh launches, and stops it when the test ends.
func startVerifyOurServerFake(t *testing.T, dir, config string) int {
	t.Helper()
	fakeDolt := filepath.Join(dir, "dolt")
	if _, err := os.Stat(fakeDolt); err != nil {
		writeExecutable(t, fakeDolt, "#!/bin/sh\ntrap 'exit 0' TERM\nwhile :; do sleep 0.1; done\n")
	}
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
	return cmd.Process.Pid
}

// hostHasUTF8Locale reports whether `locale -a` lists a UTF-8 locale the
// script knows to read ps output under.
func hostHasUTF8Locale() bool {
	out, err := exec.Command("locale", "-a").Output()
	if err != nil {
		return false
	}
	for _, loc := range strings.Fields(string(out)) {
		switch loc {
		case "C.UTF-8", "C.utf8", "en_US.UTF-8", "en_US.utf8":
			return true
		}
	}
	return false
}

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
	if !hostHasUTF8Locale() {
		t.Skip("no UTF-8 locale on this host to read ps output under")
	}

	scriptBytes, err := os.ReadFile(gcBinGuardScriptPath(t))
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	var fnSrc strings.Builder
	for _, name := range []string{"canonical_dir", "same_dir_path", "ps_utf8", "ps_args_utf8", "verify_our_server"} {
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
	ours := startVerifyOurServerFake(t, dir, ourConfig)
	foreign := startVerifyOurServerFake(t, dir, filepath.Join(dir, "other-config.yaml"))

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

// TestFindDoltPIDFindsItsServerByPSWhateverTheLocale covers find_dolt_pid's
// ps fallback, reached when there is no PID file and nothing holds the port
// yet. It greps ps output for the server's --config, so for a city path with
// a non-ASCII byte the server must be found under every locale, and a server
// started with another config must not be.
func TestFindDoltPIDFindsItsServerByPSWhateverTheLocale(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("ps not available")
	}
	if !hostHasUTF8Locale() {
		t.Skip("no UTF-8 locale on this host to read ps output under")
	}

	scriptBytes, err := os.ReadFile(gcBinGuardScriptPath(t))
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	harness := strings.Join([]string{
		"find_port_holder() { :; }",
		extractShellFunction(t, string(scriptBytes), "ps_utf8"),
		extractShellFunction(t, string(scriptBytes), "find_dolt_pid"),
		"find_dolt_pid",
	}, "\n") + "\n"

	dir := filepath.Join(t.TempDir(), "café")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ourConfig := filepath.Join(dir, "dolt-config.yaml")
	ours := startVerifyOurServerFake(t, dir, ourConfig)
	startVerifyOurServerFake(t, dir, filepath.Join(dir, "other-config.yaml"))

	for _, loc := range []struct {
		name string
		env  []string
	}{
		{"LC_ALL=C", []string{"LC_ALL=C"}},
		{"LANG unset", nil},
		{"LANG=C.UTF-8", []string{"LANG=C.UTF-8"}},
	} {
		t.Run(loc.name, func(t *testing.T) {
			env := append([]string{
				"PATH=" + os.Getenv("PATH"),
				"CONFIG_FILE=" + ourConfig,
				"DATA_DIR=" + filepath.Join(dir, "data"),
				"PID_FILE=" + filepath.Join(dir, "dolt.pid"),
			}, loc.env...)
			stdout, stderr, runErr := runGCBeadsBdCommand(t, env, "sh", "-c", harness)
			if runErr != nil {
				t.Fatalf("find_dolt_pid: %v\nstderr:\n%s", runErr, stderr)
			}
			if got := strings.TrimSpace(stdout); got != strconv.Itoa(ours) {
				t.Fatalf("find_dolt_pid = %q, want %d (the server started with --config %s)\nstderr:\n%s", got, ours, ourConfig, stderr)
			}
		})
	}
}
