//go:build !windows

package herdr

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// fakeServerLaunch is what a fake herdr recorded when startServer launched it.
type fakeServerLaunch struct {
	pid      int    // the server process's pid
	args     string // the server's argv after the binary, space-joined
	cwd      string // the server's physical working directory
	cityRoot string // the city root the client was built with
	probedUp bool   // a probe connect succeeded before startServer returned
	startErr error  // startServer's result
}

// launchFakeHerdrServer runs startServer against a fake herdr binary and
// returns what that fake recorded. The fake writes its pid only for the
// `server` subcommand and then stays alive, and the injected connect reports
// the server reachable once that pid file exists, so no socket is bound. The
// fake is SIGKILLed and reaped at cleanup: a session leader has left the test's
// process group, so nothing else would end it if the test fails.
func launchFakeHerdrServer(t *testing.T) fakeServerLaunch {
	t.Helper()
	dir := t.TempDir()
	cityRoot := filepath.Join(dir, "city")
	if err := os.Mkdir(cityRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(dir, "args")
	cwdFile := filepath.Join(dir, "cwd")
	pidFile := filepath.Join(dir, "server.pid")
	bin := filepath.Join(dir, "herdr")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> '" + argsFile + "'\n" +
		"if [ \"$3\" != server ]; then exit 2; fi\n" +
		"pwd -P > '" + cwdFile + "'\n" +
		"echo $$ > '" + pidFile + ".tmp' && mv -f '" + pidFile + ".tmp' '" + pidFile + "'\n" +
		"exec sleep 30\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err != nil || pid <= 0 {
			return
		}
		_ = syscall.Kill(pid, syscall.SIGKILL)
		var ws syscall.WaitStatus
		_, _ = syscall.Wait4(pid, &ws, 0, nil)
	})

	var probedUp atomic.Bool
	c := newClient("sidtest", cityRoot)
	c.bin = bin
	c.sockPath = filepath.Join(dir, "herdr.sock")
	c.dialUnix = func(context.Context, string) (net.Conn, error) {
		if _, err := os.Stat(pidFile); err != nil {
			return nil, errors.New("nothing is listening")
		}
		a, b := net.Pipe()
		_ = b.Close()
		probedUp.Store(true)
		return a, nil
	}

	launch := fakeServerLaunch{cityRoot: cityRoot}
	launch.startErr = c.startServer()
	launch.probedUp = probedUp.Load()
	if launch.startErr != nil {
		return launch
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("startServer returned nil but the fake server never recorded its pid: %v", err)
	}
	if launch.pid, err = strconv.Atoi(strings.TrimSpace(string(raw))); err != nil {
		t.Fatalf("parse fake server pid %q: %v", raw, err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read fake herdr args: %v", err)
	}
	launch.args = strings.TrimRight(string(args), "\n")
	cwd, err := os.ReadFile(cwdFile)
	if err != nil {
		t.Fatalf("read fake server cwd: %v", err)
	}
	launch.cwd = strings.TrimSpace(string(cwd))
	return launch
}

// TestStartServerLaunchesServerAsSessionLeader: herdr counts its server as a
// detached daemon only when getsid(0) == getpid() holds inside it. A server
// left in gc's session is asked to restart by every
// `herdr --remote … --session <name>`, and each restart kills every pane.
func TestStartServerLaunchesServerAsSessionLeader(t *testing.T) {
	launch := launchFakeHerdrServer(t)
	if launch.startErr != nil {
		t.Fatalf("startServer = %v", launch.startErr)
	}
	sid, err := unix.Getsid(launch.pid)
	if err != nil {
		t.Fatalf("getsid(%d): %v", launch.pid, err)
	}
	if sid != launch.pid {
		t.Errorf("herdr server pid %d is in session %d; want it to lead its own session (sid == pid)", launch.pid, sid)
	}
}

// TestStartServerLaunchesServerInCityRoot: starting the server in its own
// session leaves the rest of the launch as it was. The server is invoked as
// `<bin> --session <name> server` in the city root, and startServer returns
// nil only once a probe has reached it.
func TestStartServerLaunchesServerInCityRoot(t *testing.T) {
	launch := launchFakeHerdrServer(t)
	if launch.startErr != nil {
		t.Fatalf("startServer = %v", launch.startErr)
	}
	if !launch.probedUp {
		t.Error("startServer returned nil before any probe reached the server")
	}
	if want := "--session sidtest server"; launch.args != want {
		t.Errorf("herdr invocations = %q; want exactly %q", launch.args, want)
	}
	wantCwd, err := filepath.EvalSymlinks(launch.cityRoot)
	if err != nil {
		t.Fatal(err)
	}
	if launch.cwd != wantCwd {
		t.Errorf("herdr server cwd = %q; want the city root %q", launch.cwd, wantCwd)
	}
}
