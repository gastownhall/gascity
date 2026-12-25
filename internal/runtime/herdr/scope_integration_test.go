//go:build integration && linux

package herdr

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/gastownhall/gascity/internal/userscope"
)

// TestHerdrScopesUnderRealSystemd proves, against a real systemd user
// manager, that the production server argv puts a stand-in server in its own
// scope without changing its pid, and that the production pane move puts a
// running shell, its present child and a later child in the session's scope.
// No herdr binary or server is involved. It skips without a user manager, or
// from a login session scope.
//
// Run it keeping the test runner local and passing the user bus through:
//
//	bazel test --config=ci --config=integration --strategy=TestRunner=local \
//	  --test_env=XDG_RUNTIME_DIR --test_env=DBUS_SESSION_BUS_ADDRESS \
//	  --test_filter=TestHerdrScopesUnderRealSystemd \
//	  //internal/runtime/herdr:herdr_test
func TestHerdrScopesUnderRealSystemd(t *testing.T) {
	const slice = "gascity-test.slice"
	t.Setenv(userscope.InfraSliceEnv, slice)
	t.Setenv(agentSliceEnv, slice)
	if err := (userscope.Host{}).Suits("/proc/self/cgroup", userscope.InfraSliceEnv, true); err != nil {
		t.Skipf("scoping does not apply to this caller: %v", err)
	}
	if err := userscope.Probe(slice); err != nil {
		t.Skipf("no systemd user manager reachable: %v", err)
	}
	previous := hostScopeProbe
	hostScopeProbe = userscope.Probe
	t.Cleanup(func() { hostScopeProbe = previous })

	// A stand-in reports each pid once it runs, so membership is already
	// settled when it is read. The server one then blocks, keeping one process.
	c := newClient("itest", t.TempDir())
	c.bin = filepath.Join(t.TempDir(), "herdr")
	if err := os.WriteFile(c.bin, []byte("#!/bin/sh\necho $$\nread -r _\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	argv := c.serverArgv([]string{c.bin, "--session", c.session, "server"})
	if argv[0] != "systemd-run" {
		t.Fatalf("server argv = %q, want it scoped", argv)
	}
	server, _, serverOut := startStandIn(t, argv...)
	if got := readPID(t, serverOut); got != server {
		t.Fatalf("scoped server runs as pid %d, spawned as %d", got, server)
	}
	unit := argv[slices.IndexFunc(argv, func(a string) bool { return strings.HasPrefix(a, "--unit=") })]
	assertCgroup(t, server, slice+"/"+strings.TrimPrefix(unit, "--unit="))

	shell, stdin, out := startStandIn(t, "sh", "-c", "sleep 60 & echo $!; read -r _; sleep 60 & echo $!; wait")
	present := readPID(t, out)
	// GC_AGENT_SLICE may name the slice without its suffix.
	scope := userscope.Scope{Slice: strings.TrimSuffix(slice, ".slice"), Unit: userscope.UnitName(agentUnitPrefix, "itest", "session")}
	if err := adoptPaneRoot(context.Background(), scope, []int{shell}); err != nil {
		t.Fatalf("adoptPaneRoot: %v", err)
	}
	if _, err := io.WriteString(stdin, "go\n"); err != nil {
		t.Fatal(err)
	}
	later := readPID(t, out)
	for _, pid := range []int{shell, present, later} {
		assertCgroup(t, pid, slice+"/"+scope.Unit)
	}
}

// startStandIn starts argv and returns its pid and pipes. Cleanup kills its
// process group, which empties the scope it was in.
func startStandIn(t *testing.T, argv ...string) (int, io.Writer, *bufio.Reader) {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	return cmd.Process.Pid, stdin, bufio.NewReader(stdout)
}

func readPID(t *testing.T, r *bufio.Reader) int {
	t.Helper()
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func assertCgroup(t *testing.T, pid int, suffix string) {
	t.Helper()
	cgroup, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(cgroup)), "/"+suffix) {
		t.Fatalf("pid %d cgroup = %q (%v), want it to end in %q", pid, cgroup, err, suffix)
	}
}
