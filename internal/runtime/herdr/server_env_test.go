//go:build !windows

package herdr

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/userscope"
)

// fakeServer is a stand-in herdr binary for startServer. Run as the server, it
// records whether the socket path existed at launch, writes its exec-time
// environment (NUL-separated) to env, then touches ready. Every path is
// absolute and written into the script, so a scrubbed environment cannot break
// it.
type fakeServer struct {
	bin   string
	env   string
	ready string
	sock  string // "present" or "absent": the socket path at launch
}

func newFakeServer(t *testing.T, socketPath string) *fakeServer {
	t.Helper()
	dir := t.TempDir()
	f := &fakeServer{
		bin:   filepath.Join(dir, "herdr"),
		env:   filepath.Join(dir, "server.env"),
		ready: filepath.Join(dir, "ready"),
		sock:  filepath.Join(dir, "socket-at-launch"),
	}
	// /proc/$$/environ is the environment exactly as exec'd: Linux dash
	// replaces an inherited PWD that does not match its cwd, so `env` would
	// not show what herdr received.
	script := `#!/bin/sh
if [ -e '` + socketPath + `' ]; then echo present > '` + f.sock + `'; else echo absent > '` + f.sock + `'; fi
if [ -r /proc/$$/environ ]; then
	cat /proc/$$/environ > '` + f.env + `.tmp'
else
	env | tr '\n' '\000' > '` + f.env + `.tmp'
fi
mv -f '` + f.env + `.tmp' '` + f.env + `'
touch '` + f.ready + `'
`
	if err := os.WriteFile(f.bin, []byte(script), 0o755); err != nil {
		t.Fatalf("writing fake herdr server: %v", err)
	}
	return f
}

// dial is a client connect stub: once the fake server is ready it connects,
// and before that it fails with before.
func (f *fakeServer) dial(before error) func(context.Context, string) (net.Conn, error) {
	return func(context.Context, string) (net.Conn, error) {
		if _, err := os.Stat(f.ready); err == nil {
			a, b := net.Pipe()
			_ = b.Close()
			return a, nil
		}
		return nil, before
	}
}

func (f *fakeServer) launched() bool {
	_, err := os.Stat(f.ready)
	return err == nil
}

// serverEnviron returns the launched server's environment as key → value.
func (f *fakeServer) serverEnviron(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(f.env)
	if err != nil {
		t.Fatalf("reading the fake server's environment: %v", err)
	}
	env := map[string]string{}
	for _, entry := range strings.Split(string(raw), "\x00") {
		if entry == "" {
			continue
		}
		k, v, _ := strings.Cut(entry, "=")
		env[k] = v
	}
	return env
}

// startFakeServer runs startServer with nothing at the socket path and returns
// the launched server's environment.
func startFakeServer(t *testing.T, c *client, f *fakeServer) map[string]string {
	t.Helper()
	c.dialUnix = f.dial(dialErr(syscall.ENOENT))
	c.unixListening = func(string) (bool, error) { return false, nil }
	if err := c.startServer(); err != nil {
		t.Fatalf("startServer: %v", err)
	}
	return f.serverEnviron(t)
}

// leaveStaleSocket creates a real socket inode at sock with no listener behind
// it, the state an uncleanly-exited server leaves.
func leaveStaleSocket(t *testing.T, sock string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
}

func dialErr(err error) error {
	return &net.OpError{Op: "dial", Net: "unix", Err: &os.SyscallError{Syscall: "connect", Err: err}}
}

// newServerTestClient is a client on an isolated config dir whose server is a
// fakeServer.
func newServerTestClient(t *testing.T, session, cityRoot string) (*client, *fakeServer) {
	t.Helper()
	shortHome(t)
	c := newClient(session, cityRoot)
	f := newFakeServer(t, c.socketPath())
	c.bin = f.bin
	return c, f
}

// A socket whose server neither answers the probe nor is proven dead may still
// be a live server that missed the 500ms probe. startServer must not unlink it
// or launch a second server over it: it fails as runtime unavailable, which
// the reconciler defers and retries.
func TestStartServerLeavesAServerItCannotConfirmDead(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dial      error
		listening bool
		listenErr error
	}{
		{name: "dial_timeout", dial: &net.OpError{Op: "dial", Net: "unix", Err: context.DeadlineExceeded}},
		{name: "dial_eagain", dial: dialErr(syscall.EAGAIN)},
		{name: "dial_eacces", dial: dialErr(syscall.EACCES)},
		{name: "refused_with_listener", dial: dialErr(syscall.ECONNREFUSED), listening: true},
		{name: "refused_listener_table_unreadable", dial: dialErr(syscall.ECONNREFUSED), listenErr: os.ErrPermission},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, f := newServerTestClient(t, "undead", "")
			c.scopeWrapper = &userscope.Wrapper{Probe: func(string) error {
				t.Error("scope probe ran before the existing server was confirmed dead")
				return errors.New("must preserve existing server")
			}}
			sock := c.socketPath()
			leaveStaleSocket(t, sock)
			c.dialUnix = f.dial(tc.dial)
			c.unixListening = func(string) (bool, error) { return tc.listening, tc.listenErr }

			err := c.startServer()
			if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
				t.Fatalf("startServer() = %v; want an error wrapping runtime.ErrRuntimeUnavailable", err)
			}
			if msg := err.Error(); !strings.Contains(msg, `"undead"`) || !strings.Contains(msg, sock) {
				t.Errorf("startServer() error %q does not name the session and the socket %q", msg, sock)
			}
			if f.launched() {
				t.Error("startServer launched a second herdr server over one it could not confirm dead")
			}
			if _, err := os.Stat(f.env); err == nil {
				t.Error("the fake herdr server ran")
			}
			if fi, err := os.Stat(sock); err != nil || fi.Mode()&os.ModeSocket == 0 {
				t.Errorf("startServer removed the socket inode of a server it could not confirm dead: %v", err)
			}
		})
	}
}

// A socket that refuses the connect with no kernel listener behind it is a dead
// server's leftover: startServer removes it before launch, or the new server
// could not bind (the provider-swap recovery staleserver_test.go documents).
func TestStartServerReplacesAConfirmedDeadSocket(t *testing.T) {
	c, f := newServerTestClient(t, "dead", "")
	leaveStaleSocket(t, c.socketPath())
	c.dialUnix = f.dial(dialErr(syscall.ECONNREFUSED))
	c.unixListening = func(string) (bool, error) { return false, nil }

	if err := c.startServer(); err != nil {
		t.Fatalf("startServer() = %v over a confirmed-dead socket; want nil", err)
	}
	if !f.launched() {
		t.Fatal("startServer did not launch a server over a confirmed-dead socket")
	}
	if at, err := os.ReadFile(f.sock); err != nil || strings.TrimSpace(string(at)) != "absent" {
		t.Errorf("the socket at launch was %q (%v); want it removed before the launch", at, err)
	}
}

// Nothing at the socket path proves nothing is there: startServer launches at
// once, without reading the kernel listener table.
func TestStartServerLaunchesAtOnceWithNoSocket(t *testing.T) {
	c, f := newServerTestClient(t, "fresh", "")
	c.dialUnix = f.dial(dialErr(syscall.ENOENT))
	c.unixListening = func(string) (bool, error) {
		t.Error("startServer read the listener table with nothing at the socket path")
		return false, nil
	}

	if err := c.startServer(); err != nil {
		t.Fatalf("startServer() = %v with nothing at the socket path; want nil", err)
	}
	if !f.launched() {
		t.Fatal("startServer did not launch a server with nothing at the socket path")
	}
}

// The herdr server outlives the gc that launches it, and every pane, including
// one it restores after a restart, inherits its environment. A gc run from an
// agent's or a herdr pane's shell must not stamp that session's identity or its
// rig and agent scope on the city's shared server, and panes boot /bin/sh; the city-wide environment stays as it is.
func TestStartServerScrubsTheServerEnvironment(t *testing.T) {
	c, f := newServerTestClient(t, "scrub", t.TempDir())
	var dropped []string
	for _, k := range slices.Concat(
		execenv.SessionScopedEnvKeys,
		execenv.AgentScopedEnvKeys,
		[]string{"HERDR_PANE_ID", "HERDR_PROBE_OTHER", "GC_BEADS", "GC_BEADS_SCOPE_ROOT", "ENV"},
	) {
		t.Setenv(k, "LEAKED-"+k)
		dropped = append(dropped, k)
	}
	t.Setenv("SHELL", "/leaked/zsh")
	t.Setenv("GC_CITY", "/keep-city")
	t.Setenv("GC_HOME", "/keep-home")
	t.Setenv("GC_BIN", "/keep-bin/gc")
	t.Setenv("GC_HERDR_PROBE", "keep-gc-herdr")
	t.Setenv("HOME", t.TempDir())
	kept := []string{"GC_CITY", "GC_HOME", "GC_BIN", "GC_HERDR_PROBE", "PATH", "HOME", "XDG_CONFIG_HOME"}

	env := startFakeServer(t, c, f)
	for _, k := range dropped {
		if v, ok := env[k]; ok {
			t.Errorf("the herdr server inherited the caller's %s=%q", k, v)
		}
	}
	for _, k := range kept {
		want, ok := os.LookupEnv(k)
		if !ok {
			t.Fatalf("test setup: %s is unset", k)
		}
		if got, ok := env[k]; !ok || got != want {
			t.Errorf("the herdr server's %s = %q (set %v); want %q", k, got, ok, want)
		}
	}
	if got := env["SHELL"]; got != "/bin/sh" {
		t.Errorf("the herdr server's SHELL = %q; want /bin/sh", got)
	}
}

func TestServerEnvDropsCallerIdentity(t *testing.T) {
	scoped := make([]string, 0, len(execenv.SessionScopedEnvKeys))
	for _, k := range execenv.SessionScopedEnvKeys {
		scoped = append(scoped, k+"=leaked")
	}
	for _, tc := range []struct {
		name string
		env  []string
		dir  string
		want []string
	}{
		{
			name: "drops_session_identity_and_herdr_keeps_the_rest_in_order",
			env: append(append([]string{"PATH=/bin", "GC_CITY=/city"}, scoped...),
				"HERDR_PANE_ID=w1:p2", "HERDR_SOCKET_PATH=/s", "GC_HOME=/home", "GC_HERDR_X=1", "XHERDR_Y=2", "HERDR=3", "PWD=/gc"),
			want: []string{"PATH=/bin", "GC_CITY=/city", "GC_HOME=/home", "GC_HERDR_X=1", "XHERDR_Y=2", "HERDR=3", "PWD=/gc"},
		},
		{
			name: "drops_a_scoped_key_with_an_empty_value",
			env:  []string{"GC_SESSION_ID=", "HERDR_PANE_ID=", "HOME=/h"},
			want: []string{"HOME=/h"},
		},
		{
			// Spelled out, so a key removed from execenv.AgentScopedEnvKeys fails.
			name: "drops_agent_scope",
			env: []string{
				"PATH=/bin", "GC_RIG=r", "GC_RIG_ROOT=/r", "GC_PROVIDER=p", "GC_READY_PROMPT_PREFIX=>",
				"GC_AGENT_SLICE=s", "GC_DIR=/d", "BEADS_DIR=/b", "GT_CREW=c", "GT_RIG=r", "GT_ROLE=o",
				"GT_PROCESS_NAMES=n", "GC_RIG_OTHER=1", "GC_DIRX=2", "HOME=/h",
			},
			want: []string{"PATH=/bin", "GC_RIG_OTHER=1", "GC_DIRX=2", "HOME=/h"},
		},
		{
			name: "drops_a_scoped_beads_provider_with_its_scope_root",
			env:  []string{"GC_BEADS=file", "HOME=/h", "GC_BEADS_SCOPE_ROOT=/rig"},
			want: []string{"HOME=/h"},
		},
		{
			name: "keeps_a_city_wide_beads_provider",
			env:  []string{"GC_BEADS=file", "HOME=/h"},
			want: []string{"GC_BEADS=file", "HOME=/h"},
		},
		{
			name: "keeps_a_beads_provider_with_an_empty_scope_root",
			env:  []string{"GC_BEADS=file", "GC_BEADS_SCOPE_ROOT=", "HOME=/h"},
			want: []string{"GC_BEADS=file", "HOME=/h"},
		},
		{
			name: "keeps_a_beads_provider_with_a_blank_scope_root",
			env:  []string{"GC_BEADS_SCOPE_ROOT=  ", "GC_BEADS=file", "HOME=/h"},
			want: []string{"GC_BEADS=file", "HOME=/h"},
		},
		{
			name: "pins_pwd_to_dir",
			env:  []string{"PWD=/gc", "HOME=/h", "PWD=/again"},
			dir:  "/city",
			want: []string{"HOME=/h", "PWD=/city"},
		},
		{
			name: "adds_pwd_for_dir_when_unset",
			env:  []string{"HOME=/h"},
			dir:  "/city",
			want: []string{"HOME=/h", "PWD=/city"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := slices.Clone(tc.env)
			got := serverEnv(in, tc.dir)
			if !slices.Equal(got, tc.want) {
				t.Errorf("serverEnv(%q, %q) = %q; want %q", tc.env, tc.dir, got, tc.want)
			}
			if !slices.Equal(in, tc.env) {
				t.Errorf("serverEnv modified its input: %q; want %q", in, tc.env)
			}
		})
	}
}

// A native beads store open projects its environment onto the process for a
// window. A herdr server launched inside one belongs to the city, not to that
// store, so it gets the ambient environment.
func TestStartServerLaunchesWithTheAmbientEnvDuringAProjection(t *testing.T) {
	c, f := newServerTestClient(t, "projection", "")
	holdProcessEnvProjection(t)

	env := startFakeServer(t, c, f)
	if got := env[processEnvProbe]; got != "ambient" {
		t.Errorf("the herdr server's %s = %q; want the ambient value", processEnvProbe, got)
	}
}

// The server runs in the city root, and its PWD must say so: a shell that
// trusts an inherited PWD (macOS /bin/sh) would show restored panes gc's stale
// directory instead.
func TestStartServerKeepsTheCityRootAsPWD(t *testing.T) {
	cityRoot := t.TempDir()
	c, f := newServerTestClient(t, "pwd", cityRoot)
	t.Setenv("PWD", "/")

	env := startFakeServer(t, c, f)
	if got := env["PWD"]; got != cityRoot {
		t.Errorf("the herdr server's PWD = %q; want the city root %q", got, cityRoot)
	}
}
