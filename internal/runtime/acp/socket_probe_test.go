package acp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// dialError is the shape net.DialTimeout returns for a unix socket.
func dialError(err error) error {
	return &net.OpError{Op: "dial", Net: "unix", Err: &os.SyscallError{Syscall: "connect", Err: err}}
}

var (
	errDialMissing = dialError(syscall.ENOENT)
	errDialRefused = dialError(syscall.ECONNREFUSED)
	errDialTimeout = &net.OpError{Op: "dial", Net: "unix", Err: os.ErrDeadlineExceeded}
	errDialDenied  = dialError(syscall.EACCES)
	errDialBusy    = dialError(syscall.EAGAIN)
)

// socketOutcome is one fake dial result: an error, or a connection whose owner
// reads the ping and answers reply ("" answers nothing).
type socketOutcome struct {
	err   error
	reply string
}

var (
	socketMissing = socketOutcome{err: errDialMissing}
	socketOK      = socketOutcome{reply: "ok\n"}
)

// fakeSocketDial answers each dialed path from outcomes over net.Pipe, so no
// listener is bound. A path without an outcome is missing.
func fakeSocketDial(t *testing.T, outcomes map[string]socketOutcome) func(string, string, time.Duration) (net.Conn, error) {
	t.Helper()
	return func(_, addr string, _ time.Duration) (net.Conn, error) {
		o, ok := outcomes[addr]
		if !ok {
			return nil, errDialMissing
		}
		if o.err != nil {
			return nil, o.err
		}
		client, owner := net.Pipe()
		t.Cleanup(func() { _ = owner.Close() })
		go func() {
			r := bufio.NewReader(owner)
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
			if o.reply != "" {
				_, _ = owner.Write([]byte(o.reply))
			}
			_, _ = io.Copy(io.Discard, r)
		}()
		return client, nil
	}
}

func newProbeProvider(t *testing.T) *Provider {
	t.Helper()
	return NewProviderWithDir(filepath.Join(shortTempDir(t), "acp"), Config{})
}

// addSocketEntry makes ListRunning see a socket entry for name. It is a plain
// file: the fake dial, not the file, decides what the socket answers.
func addSocketEntry(t *testing.T, p *Provider, name string) {
	t.Helper()
	for path, data := range map[string]string{p.sockPath(name): "", p.sockNamePath(name): name} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatalf("WriteFile %q: %v", filepath.Base(path), err)
		}
	}
}

// Kills: a connected owner that is slow, silent or garbled read as dead (the
// old 500 ms ping rule), a missing or refusing socket read as unknown, and a
// failed dial (on either path) read as absent.
func TestProbeSessionSocketClassifies(t *testing.T) {
	const name = "worker"
	tests := []struct {
		desc              string
		canonical, legacy socketOutcome
		wantPresent       bool
		wantUnknown       bool
	}{
		{desc: "ping answered ok", canonical: socketOK, legacy: socketMissing, wantPresent: true},
		{desc: "connected but silent", canonical: socketOutcome{}, legacy: socketMissing, wantPresent: true},
		{desc: "connected but garbled", canonical: socketOutcome{reply: "busy\n"}, legacy: socketMissing, wantPresent: true},
		{desc: "legacy path connected", canonical: socketOutcome{err: errDialRefused}, legacy: socketOK, wantPresent: true},
		{desc: "ENOENT", canonical: socketMissing, legacy: socketMissing},
		{desc: "ECONNREFUSED", canonical: socketOutcome{err: errDialRefused}, legacy: socketMissing},
		{desc: "dial timeout", canonical: socketOutcome{err: errDialTimeout}, legacy: socketMissing, wantUnknown: true},
		{desc: "EACCES", canonical: socketOutcome{err: errDialDenied}, legacy: socketMissing, wantUnknown: true},
		{desc: "EAGAIN (full backlog)", canonical: socketOutcome{err: errDialBusy}, legacy: socketMissing, wantUnknown: true},
		{desc: "hashed refused, legacy EAGAIN", canonical: socketOutcome{err: errDialRefused}, legacy: socketOutcome{err: errDialBusy}, wantUnknown: true},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			p := newProbeProvider(t)
			p.dial = fakeSocketDial(t, map[string]socketOutcome{
				p.sockPath(name):       tt.canonical,
				p.legacySockPath(name): tt.legacy,
			})
			present, err := p.probeSessionSocket(name)
			if present != tt.wantPresent {
				t.Errorf("present = %v, want %v", present, tt.wantPresent)
			}
			if tt.wantUnknown {
				if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
					t.Errorf("err = %v, want ErrRuntimeUnavailable", err)
				}
				if runtime.IsSessionGone(err) {
					t.Errorf("err = %v reads as session gone", err)
				}
			} else if err != nil {
				t.Errorf("err = %v, want nil", err)
			}
		})
	}
}

// Kills: a ping miss or a failed dial reported as a confirmed absence.
func TestACPObserveLivenessWithError(t *testing.T) {
	const name = "worker"
	tests := []struct {
		desc    string
		outcome socketOutcome
		want    runtime.Liveness
		wantErr bool
	}{
		{desc: "connected but silent", outcome: socketOutcome{}, want: runtime.Liveness{Running: true, Alive: true}},
		{desc: "missing", outcome: socketMissing},
		{desc: "dial timeout", outcome: socketOutcome{err: errDialTimeout}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			p := newProbeProvider(t)
			p.dial = fakeSocketDial(t, map[string]socketOutcome{p.sockPath(name): tt.outcome})
			got, err := runtime.ObserveLivenessWithError(p, name, []string{"agent"})
			if got != tt.want {
				t.Errorf("liveness = %+v, want %+v", got, tt.want)
			}
			if tt.wantErr != errors.Is(err, runtime.ErrRuntimeUnavailable) || (!tt.wantErr && err != nil) {
				t.Errorf("err = %v, want unknown %v", err, tt.wantErr)
			}
			if running := p.IsRunning(name); running != tt.want.Running {
				t.Errorf("IsRunning = %v, want %v", running, tt.want.Running)
			}
		})
	}
}

// Kills: the silent drop of a busy live session from the listing.
func TestACPListRunningKeepsConnectedSlowSession(t *testing.T) {
	p := newProbeProvider(t)
	addSocketEntry(t, p, "slow")
	p.dial = fakeSocketDial(t, map[string]socketOutcome{p.sockPath("slow"): {}})

	names, err := p.ListRunning("")
	if err != nil || !slices.Equal(names, []string{"slow"}) {
		t.Fatalf("ListRunning = %v, %v; want [slow], nil", names, err)
	}
}

// Kills: a nil error with a name missing, which reads as a death to every list
// consumer.
func TestACPListRunningDialFailureIsPartial(t *testing.T) {
	p := newProbeProvider(t)
	addSocketEntry(t, p, "live")
	addSocketEntry(t, p, "stuck")
	p.dial = fakeSocketDial(t, map[string]socketOutcome{
		p.sockPath("live"):  socketOK,
		p.sockPath("stuck"): {err: errDialTimeout},
	})

	names, err := p.ListRunning("")
	if !runtime.IsPartialListError(err) || !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("ListRunning err = %v, want a partial list wrapping ErrRuntimeUnavailable", err)
	}
	if !slices.Equal(names, []string{"live"}) {
		t.Fatalf("ListRunning names = %v, want [live]", names)
	}
}

// Kills: over-correcting, so a dead socket stays listed or makes the listing
// partial.
func TestACPListRunningRefusedSocketIsAbsent(t *testing.T) {
	p := newProbeProvider(t)
	addSocketEntry(t, p, "dead")
	p.dial = fakeSocketDial(t, map[string]socketOutcome{p.sockPath("dead"): {err: errDialRefused}})

	names, err := p.ListRunning("")
	if err != nil || len(names) != 0 {
		t.Fatalf("ListRunning = %v, %v; want none, nil", names, err)
	}
}

// Kills: the three-outcome liveness lost behind the seam adapter, which only
// has the bool read.
func TestACPSeamForwardsLivenessObserver(t *testing.T) {
	raw := newProbeProvider(t)
	raw.dial = fakeSocketDial(t, map[string]socketOutcome{raw.sockPath("worker"): {err: errDialTimeout}})
	var sp runtime.Provider = seamBack(raw)
	if _, ok := sp.(runtime.LivenessObserverWithError); !ok {
		t.Fatalf("%T does not implement runtime.LivenessObserverWithError", sp)
	}
	if _, err := runtime.ObserveLivenessWithError(sp, "worker", nil); !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("ObserveLivenessWithError err = %v, want ErrRuntimeUnavailable", err)
	}
}

// Kills: an over-long socket path, where nothing can be bound and the dial
// fails with EINVAL, read as unknown. That left a dead long-named session
// unrestarted and a stale socket entry keeping the listing partial for good.
// The hashed path moves to the short fallback directory when the provider
// directory is this long, so the over-long path left to probe is the legacy
// name-based one. The real dial is used; no listener is bound.
func TestACPOverlongSocketPathIsAbsent(t *testing.T) {
	dir := filepath.Join(shortTempDir(t), strings.Repeat("d", 110))
	p := NewProviderWithDir(dir, Config{})
	t.Cleanup(func() { _ = os.RemoveAll(p.fallbackDir()) })
	const name = "worker"
	if len(p.legacySockPath(name)) < len(syscall.RawSockaddrUnix{}.Path) {
		t.Fatalf("legacy socket path %q is not over-long", p.legacySockPath(name))
	}
	if err := os.WriteFile(p.legacySockPath(name), nil, 0o600); err != nil {
		t.Fatalf("WriteFile legacy socket entry: %v", err)
	}

	if got, err := p.ObserveLivenessWithError(name, nil); err != nil || got.Running {
		t.Errorf("ObserveLivenessWithError = %+v, %v; want absent, nil", got, err)
	}
	if names, err := p.ListRunning(""); err != nil || len(names) != 0 {
		t.Errorf("ListRunning = %v, %v; want none, nil", names, err)
	}
	if err := p.Stop(name); err != nil {
		t.Errorf("Stop = %v, want nil", err)
	}
}

// newFallbackProbeProvider builds a Provider whose directory is too long to
// bind under, so its hashed sockets live in the shared fallback directory.
func newFallbackProbeProvider(t *testing.T) *Provider {
	t.Helper()
	dir := filepath.Join(shortTempDir(t), strings.Repeat("d", 110))
	p := NewProviderWithDir(dir, Config{})
	t.Cleanup(func() { _ = os.RemoveAll(p.fallbackDir()) })
	if p.socketDir() == p.dir {
		t.Fatalf("test setup: socketDir() = provider dir %q, want the fallback", p.dir)
	}
	return p
}

// Kills: a probe or command dialing a hashed socket in a fallback directory
// that is not private. Another local user who created that directory first
// could answer liveness probes and acknowledge stop or interrupt commands.
func TestACPProbeRefusesUntrustedFallbackDir(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	p := newFallbackProbeProvider(t)
	const name = "worker"
	fallback := p.fallbackDir()
	if err := os.RemoveAll(fallback); err != nil {
		t.Fatalf("RemoveAll fallback: %v", err)
	}
	if err := os.Symlink(t.TempDir(), fallback); err != nil {
		t.Fatalf("Symlink fallback: %v", err)
	}

	hashed := p.sockPath(name)
	var dialed []string
	fake := fakeSocketDial(t, map[string]socketOutcome{hashed: socketOK})
	p.dial = func(network, addr string, timeout time.Duration) (net.Conn, error) {
		dialed = append(dialed, addr)
		return fake(network, addr, timeout)
	}

	present, err := p.probeSessionSocket(name)
	if present || !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Errorf("probeSessionSocket = %v, %v; want false, ErrRuntimeUnavailable", present, err)
	}
	if slices.Contains(dialed, hashed) {
		t.Errorf("probeSessionSocket dialed %q in an untrusted fallback dir", hashed)
	}

	dialed = nil
	if err := p.sendSocketCommand(name, "ping", time.Second); err == nil {
		t.Error("sendSocketCommand = nil, want an error for an untrusted fallback dir")
	}
	if slices.Contains(dialed, hashed) {
		t.Errorf("sendSocketCommand dialed %q in an untrusted fallback dir", hashed)
	}
}

// Kills: a missing fallback directory read as unknown. It holds no socket, so
// the session is absent.
func TestACPProbeMissingFallbackDirIsAbsent(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("fallback ownership checks are Unix-specific here")
	}
	p := newFallbackProbeProvider(t)
	if err := os.RemoveAll(p.fallbackDir()); err != nil {
		t.Fatalf("RemoveAll fallback: %v", err)
	}
	if present, err := p.probeSessionSocket("worker"); present || err != nil {
		t.Errorf("probeSessionSocket = %v, %v; want false, nil", present, err)
	}
}

// Kills: a session this provider owns answered from its socket instead of its
// process.
func TestACPObserveLivenessPrefersOwnedProcess(t *testing.T) {
	p := newProbeProvider(t)
	exited := make(chan struct{})
	close(exited)
	p.conns["exited"] = &sessionConn{done: exited}
	p.conns["running"] = &sessionConn{done: make(chan struct{})}
	p.dial = fakeSocketDial(t, map[string]socketOutcome{p.sockPath("exited"): socketOK})

	if got, err := p.ObserveLivenessWithError("exited", nil); err != nil || got.Running {
		t.Errorf("exited: %+v, %v; want absent, nil", got, err)
	}
	if got, err := p.ObserveLivenessWithError("running", nil); err != nil || !got.Running {
		t.Errorf("running: %+v, %v; want present, nil", got, err)
	}
}

// Kills: Start taking a busy session's name (and removing its socket) because
// its owner did not answer the ping in time.
func TestACPStartRefusesConnectedSilentSocket(t *testing.T) {
	p := newProbeProvider(t)
	p.dial = fakeSocketDial(t, map[string]socketOutcome{p.sockPath("busy"): {}})
	err := p.Start(context.Background(), "busy", runtime.Config{Command: "true"})
	if !errors.Is(err, runtime.ErrSessionExists) {
		t.Fatalf("Start = %v, want ErrSessionExists", err)
	}
}

// Kills: a stale Stop of a dead connection removing the metadata of a busy
// replacement that did not answer the ping in time.
func TestACPStopKeepsSilentReplacementMeta(t *testing.T) {
	p := newProbeProvider(t)
	exited := make(chan struct{})
	close(exited)
	p.conns["worker"] = &sessionConn{cmd: &exec.Cmd{}, done: exited}
	if err := p.SetMeta("worker", "GC_SESSION_ID", "replacement"); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}
	p.dial = fakeSocketDial(t, map[string]socketOutcome{p.sockPath("worker"): {}})

	if err := p.Stop("worker"); err != nil {
		t.Fatalf("Stop = %v, want nil", err)
	}
	if got, err := p.GetMeta("worker", "GC_SESSION_ID"); err != nil || got != "replacement" {
		t.Fatalf("GetMeta after Stop = %q, %v; want the replacement's value", got, err)
	}
}

var acpIdentity = map[string]string{"GC_SESSION_ID": "bead-123", "GC_RUNTIME_EPOCH": "4", "GC_INSTANCE_TOKEN": "token-456"}

func seedACPSidecar(t *testing.T, p *Provider, name string, env map[string]string) {
	t.Helper()
	for key, value := range env {
		if err := p.SetMeta(name, key, value); err != nil {
			t.Fatalf("SetMeta %s: %v", key, err)
		}
	}
}

// stdinHook is an agent's stdin whose Close runs onClose. Stop closes stdin
// before it terminates, so the hook sees the runtime as its teardown begins.
type stdinHook struct{ onClose func() }

func (h stdinHook) Write(b []byte) (int, error) { return len(b), nil }

func (h stdinHook) Close() error {
	h.onClose()
	return nil
}

// ownedConn is a conn this provider tracks with no process behind it: signals
// to its never-started cmd are no-ops, and the process exits when done closes.
// Like Start's process waiter, it reports the exit once done closes, which
// Stop waits on before publishing the session's closed event.
func ownedConn(token string, done chan struct{}, onStdinClose func()) *sessionConn {
	sc := newSessionConn(&exec.Cmd{}, stdinHook{onClose: onStdinClose}, nil, 0, done)
	sc.token = token
	go func() {
		<-done
		sc.markExited()
	}()
	return sc
}

// v5 O2 (X3): Stop clears the sidecar only once the runtime reads not alive.
// The observer runs as Stop begins the teardown, with the conn already evicted
// so it reads the socket, and again after Stop returns.
// Kills: the sidecar cleared before the process is terminated.
func TestAcpStopKeepsIdentityUntilNotAlive(t *testing.T) {
	const name = "stopping"
	p := newProbeProvider(t)
	outcomes := map[string]socketOutcome{p.sockPath(name): socketOK}
	p.dial = fakeSocketDial(t, outcomes)
	seedACPSidecar(t, p, name, acpIdentity)
	observe := func() (bool, string) {
		obs, _ := p.ObserveLivenessWithError(name, nil)
		id, _ := p.GetMeta(name, "GC_SESSION_ID")
		return obs.Alive, id
	}
	done := make(chan struct{})
	p.conns[name] = ownedConn(acpIdentity["GC_INSTANCE_TOKEN"], done, func() {
		if alive, id := observe(); !alive || id == "" {
			t.Errorf("as Stop terminates: alive %v, session ID %q; want alive with its identity", alive, id)
		}
		delete(outcomes, p.sockPath(name)) // the agent exits on EOF, unbinding its socket
		close(done)
	})

	if err := p.Stop(name); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if alive, id := observe(); alive || id != "" {
		t.Errorf("after Stop: alive %v, session ID %q; want not alive and cleared", alive, id)
	}
}

// Stop clears the sidecar only while it still carries the stopped
// incarnation's token. The socket is unreachable, so the exited-conn rows take
// the cleanup path rather than the replacement eviction.
// Kills: an unconditional clear (the replacement rows) and a cleanup that
// never clears (the own rows).
func TestAcpStopClearsOnlyItsOwnIncarnation(t *testing.T) {
	const name = "reused"
	replacement := map[string]string{"GC_SESSION_ID": "bead-123", "GC_RUNTIME_EPOCH": "5", "GC_INSTANCE_TOKEN": "token-789"}
	tests := []struct {
		name      string
		live      bool
		sidecar   map[string]string
		wantClear bool
	}{
		{"own sidecar, exited conn", false, acpIdentity, true},
		{"own sidecar, live conn", true, acpIdentity, true},
		{"replacement beside an exited conn", false, replacement, false},
		{"replacement beside a live conn", true, replacement, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newProbeProvider(t)
			p.dial = fakeSocketDial(t, map[string]socketOutcome{p.sockPath(name): {err: errDialTimeout}})
			seedACPSidecar(t, p, name, tt.sidecar)
			done := make(chan struct{})
			if !tt.live {
				close(done)
			}
			p.conns[name] = ownedConn(acpIdentity["GC_INSTANCE_TOKEN"], done, func() { close(done) })

			if err := p.Stop(name); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			for key, want := range tt.sidecar {
				if tt.wantClear {
					want = ""
				}
				if got, _ := p.GetMeta(name, key); got != want {
					t.Errorf("sidecar %s after Stop = %q, want %q", key, got, want)
				}
			}
		})
	}
}

// Start seeds the token, then the epoch, then the session ID, so a read that
// straddles the seed never sees an ID without its token. Squatting a key's
// path makes its write fail; the first squatted key attempted names the order.
// Kills: the seed written in map order.
func TestAcpSeedsIdentityTokenEpochID(t *testing.T) {
	const name = "seeded"
	for _, squat := range [][]string{
		{"GC_INSTANCE_TOKEN", "GC_RUNTIME_EPOCH", "GC_SESSION_ID"},
		{"GC_RUNTIME_EPOCH", "GC_SESSION_ID"},
	} {
		for range 16 {
			p := newProbeProvider(t)
			p.dial = fakeSocketDial(t, nil)
			for _, key := range squat {
				if err := os.MkdirAll(filepath.Join(p.metaPath(name, key), "squat"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			err := p.Start(context.Background(), name, runtime.Config{Command: "true", Env: acpIdentity})
			if err == nil || !strings.Contains(err.Error(), "("+squat[0]+")") {
				t.Fatalf("squatting %v: Start error = %v, want the %s write to fail first", squat, err, squat[0])
			}
		}
	}
}
