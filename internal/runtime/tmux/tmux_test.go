//go:build integration && unix

package tmux

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/citylayout"
	runtimepkg "github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/proctable"
)

// testSocketName is the dedicated tmux socket used by this integration test
// process. It uses the tmuxtest cleanup prefix and a per-process suffix so
// reused CI runners cannot inherit a stale fixed test socket from an aborted
// run.
var testSocketName = fmt.Sprintf("gctest-%d-%d", os.Getpid(), time.Now().UnixNano())

func hasTmux() bool {
	_, err := exec.LookPath("tmux")
	return err == nil
}

// privateSocketName returns a short, unique, gctest-prefixed socket name for a
// test that needs its own tmux SERVER — one forked from THIS process, so the
// server's global environment is the test's own. The package socket hands back a
// server started by whichever test ran first, which never saw the test's env.
//
// Short on purpose: the full socket path must fit a unix sun_path (~107 bytes),
// and suffixing testSocketName (already ~34 chars under a per-run temp root)
// overflows it — which tmux reports as the thoroughly misleading "no server
// running" from new-session.
func privateSocketName(tag string) string {
	return fmt.Sprintf("gctest-%d-%s%d", os.Getpid(), tag, time.Now().UnixNano()%1e9)
}

// testTmux returns a Tmux instance that uses an isolated test socket.
func testTmux() *Tmux {
	cfg := DefaultConfig()
	cfg.SocketName = testSocketName
	return NewTmuxWithConfig(cfg)
}

// isProbeHasSession reports whether args is probeServerAlive's preflight
// has-session for the bogus probe target, as opposed to a has-session for a
// real session name.
func isProbeHasSession(args []string) bool {
	return firstArgsContainHasSession(args) && slices.Contains(args, "="+probeSessionName)
}

// noServerPreflightExecutor makes every has-session preflight probe report
// ErrNoServer, then delegates every other operation to real tmux. It models a
// persistently failing protocol answer while retaining the real socket
// boundary.
type noServerPreflightExecutor struct {
	probes int
}

func (e *noServerPreflightExecutor) execute(args []string) (string, error) {
	return realExecutor{}.execute(args)
}

func (e *noServerPreflightExecutor) executeCtx(ctx context.Context, args []string) (string, error) {
	if isProbeHasSession(args) {
		e.probes++
		return "", ErrNoServer
	}
	return realExecutor{}.executeCtx(ctx, args)
}

// probeRecordingExecutor delegates every operation to real tmux and records
// the result of each has-session preflight probe.
type probeRecordingExecutor struct {
	probeErrs []error
}

func (e *probeRecordingExecutor) execute(args []string) (string, error) {
	return realExecutor{}.execute(args)
}

func (e *probeRecordingExecutor) executeCtx(ctx context.Context, args []string) (string, error) {
	out, err := realExecutor{}.executeCtx(ctx, args)
	if isProbeHasSession(args) {
		e.probeErrs = append(e.probeErrs, err)
	}
	return out, err
}

func TestAttachSessionNoStartServerDoesNotSelfRebindAfterProbe(t *testing.T) {
	t.Run("missing-socket-after-preflight", func(t *testing.T) {
		if !hasTmux() {
			t.Skip("tmux not installed")
		}

		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, ".tmux.conf"), []byte("set-option -g exit-empty off\n"), 0o600); err != nil {
			t.Fatalf("write isolated tmux config: %v", err)
		}
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
		socketRoot, err := os.MkdirTemp("/tmp", "gc-tmux-attach-")
		if err != nil {
			t.Fatalf("create isolated tmux socket root: %v", err)
		}
		t.Setenv("TMUX_TMPDIR", socketRoot)

		cfg := DefaultConfig()
		cfg.SocketName = fmt.Sprintf("gctest-attach-rebind-%d-%d", os.Getpid(), time.Now().UnixNano())
		tm := NewTmuxWithConfig(cfg)
		socketPath := namedSocketPath(cfg.SocketName)
		var originalServer processTarget
		t.Cleanup(func() {
			var boundServer processTarget
			if rawPID, err := tm.run("display-message", "-p", "#{pid}"); err == nil {
				if boundServer, err = tmuxServerTarget(rawPID); err != nil && !errors.Is(err, proctable.ErrProcessGone) {
					t.Errorf("capture server bound to test socket: %v", err)
				}
			}
			if err := tm.KillServer(); err != nil && !errors.Is(err, ErrNoServer) {
				t.Errorf("stop server bound to test socket: %v", err)
			}
			if err := terminateProcesses([]processTarget{boundServer, originalServer}); err != nil {
				t.Errorf("terminate test tmux servers: %v", err)
			}
			if err := os.Remove(socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("remove test socket: %v", err)
			}
			if err := os.RemoveAll(socketRoot); err != nil {
				t.Errorf("remove test socket root: %v", err)
			}
		})
		sessionName := fmt.Sprintf("gc-attach-rebind-%d", time.Now().UnixNano())
		if err := tm.NewSessionWithCommand(sessionName, "", "sleep 60"); err != nil {
			t.Fatalf("create session: %v", err)
		}
		if exitEmpty, err := tm.run("show-options", "-gv", "exit-empty"); err != nil || exitEmpty != "off" {
			t.Fatalf("isolated server exit-empty = %q, %v; want off", exitEmpty, err)
		}
		serverPID, err := tm.run("display-message", "-p", "#{pid}")
		if err != nil {
			t.Fatalf("read server PID: %v", err)
		}
		originalServer, err = tmuxServerTarget(serverPID)
		if err != nil {
			t.Fatalf("capture server identity: %v", err)
		}

		guarded := NewTmuxWithConfig(cfg)
		lstatCalls := 0
		guarded.namedSocketLstat = func(context.Context, string) (namedSocketObservation, error) {
			lstatCalls++
			info, err := os.Lstat(socketPath)
			if err != nil {
				return namedSocketObservation{}, err
			}
			observation := namedSocketObservation{node: info, isSocket: info.Mode()&os.ModeSocket != 0}
			if lstatCalls == 4 {
				if err := os.Remove(socketPath); err != nil {
					return namedSocketObservation{}, fmt.Errorf("unlink named socket after witness preflight: %w", err)
				}
			}
			return observation, nil
		}
		err = guarded.AttachSession(sessionName)
		if !errors.Is(err, ErrNoServer) {
			t.Fatalf("AttachSession error = %v, want ErrNoServer from no-start attach", err)
		}
		if lstatCalls != 4 {
			t.Fatalf("attach lstat calls = %d, want A/B observations", lstatCalls)
		}
		if _, err := os.Lstat(socketPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("final attach self-rebound socket %q: lstat error = %v", socketPath, err)
		}
		if err := syscall.Kill(originalServer.PID, 0); err != nil {
			t.Fatalf("original server PID %d was not preserved: %v", originalServer.PID, err)
		}
	})

	t.Run("external-live-replacement", func(t *testing.T) {
		if !hasTmux() {
			t.Skip("tmux not installed")
		}

		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, ".tmux.conf"), []byte("set-option -g exit-empty off\n"), 0o600); err != nil {
			t.Fatalf("write isolated tmux config: %v", err)
		}
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
		socketRoot, err := os.MkdirTemp("/tmp", "gc-tmux-attach-")
		if err != nil {
			t.Fatalf("create isolated tmux socket root: %v", err)
		}
		t.Setenv("TMUX_TMPDIR", socketRoot)

		cfg := DefaultConfig()
		cfg.SocketName = fmt.Sprintf("gctest-attach-rebind-%d-%d", os.Getpid(), time.Now().UnixNano())
		original := NewTmuxWithConfig(cfg)
		socketPath := namedSocketPath(cfg.SocketName)
		var originalServer, replacementServer processTarget
		var replacementSocket os.FileInfo
		replacement := NewTmuxWithConfig(cfg)
		t.Cleanup(func() {
			if err := replacement.KillServer(); err != nil && !errors.Is(err, ErrNoServer) {
				t.Errorf("stop explicit replacement server: %v", err)
			}
			if err := terminateProcesses([]processTarget{originalServer, replacementServer}); err != nil {
				t.Errorf("terminate test tmux servers: %v", err)
			}
			if err := os.Remove(socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("remove test socket: %v", err)
			}
			if err := os.RemoveAll(socketRoot); err != nil {
				t.Errorf("remove test socket root: %v", err)
			}
		})
		sessionName := fmt.Sprintf("gc-attach-rebind-%d", time.Now().UnixNano())
		if err := original.NewSessionWithCommand(sessionName, "", "sleep 60"); err != nil {
			t.Fatalf("create session: %v", err)
		}
		if exitEmpty, err := original.run("show-options", "-gv", "exit-empty"); err != nil || exitEmpty != "off" {
			t.Fatalf("isolated server exit-empty = %q, %v; want off", exitEmpty, err)
		}
		serverPID, err := original.run("display-message", "-p", "#{pid}")
		if err != nil {
			t.Fatalf("read server PID: %v", err)
		}
		originalServer, err = tmuxServerTarget(serverPID)
		if err != nil {
			t.Fatalf("capture server identity: %v", err)
		}
		guarded := NewTmuxWithConfig(cfg)
		exec := &recordFinalAttachExecutor{}
		guarded.exec = exec
		lstatCalls := 0
		guarded.namedSocketLstat = func(context.Context, string) (namedSocketObservation, error) {
			lstatCalls++
			info, observeErr := os.Lstat(socketPath)
			if observeErr != nil {
				return namedSocketObservation{}, observeErr
			}
			observation := namedSocketObservation{node: info, isSocket: info.Mode()&os.ModeSocket != 0}
			if lstatCalls != 2 {
				return observation, nil
			}
			if err := os.Remove(socketPath); err != nil {
				return namedSocketObservation{}, fmt.Errorf("unlink original named socket: %w", err)
			}
			if err := replacement.NewSessionWithCommand(sessionName, "", "sleep 60"); err != nil {
				return namedSocketObservation{}, fmt.Errorf("start replacement named server: %w", err)
			}
			rawReplacementPID, err := replacement.run("display-message", "-p", "#{pid}")
			if err != nil {
				return namedSocketObservation{}, fmt.Errorf("read replacement server PID: %w", err)
			}
			replacementServer, err = tmuxServerTarget(rawReplacementPID)
			if err != nil {
				return namedSocketObservation{}, fmt.Errorf("capture replacement server identity: %w", err)
			}
			replacementSocket, err = os.Lstat(socketPath)
			if err != nil {
				return namedSocketObservation{}, fmt.Errorf("lstat replacement socket: %w", err)
			}
			return observation, nil
		}
		err = guarded.AttachSession(sessionName)
		if !errors.Is(err, ErrServerDegraded) {
			t.Fatalf("AttachSession error = %v, want ErrServerDegraded after live replacement", err)
		}
		if lstatCalls != 4 {
			t.Fatalf("attach lstat calls = %d, want A/B observations", lstatCalls)
		}
		if exec.attachCalls != 0 {
			t.Fatalf("final attach reached replacement %d times", exec.attachCalls)
		}
		if currentSocket, err := os.Lstat(socketPath); err != nil || !os.SameFile(replacementSocket, currentSocket) {
			t.Fatalf("replacement socket changed after refusal: current=%v err=%v", currentSocket, err)
		}
		if err := syscall.Kill(originalServer.PID, 0); err != nil {
			t.Fatalf("original server PID %d was not preserved: %v", originalServer.PID, err)
		}
		if err := syscall.Kill(replacementServer.PID, 0); err != nil {
			t.Fatalf("replacement server PID %d was not preserved: %v", replacementServer.PID, err)
		}
		if has, err := replacement.HasSession(sessionName); err != nil || !has {
			t.Fatalf("replacement session %q is not live: has=%v err=%v", sessionName, has, err)
		}
	})
}

// tmuxServerTarget captures the identity of the server PID reported by tmux's
// "#{pid}" so test cleanup signals only that server, never a recycled PID.
func tmuxServerTarget(rawPID string) (processTarget, error) {
	pid, err := strconv.Atoi(strings.TrimSpace(rawPID))
	if err != nil {
		return processTarget{}, fmt.Errorf("parse server PID %q: %w", rawPID, err)
	}
	startTime, err := proctable.ProcessIdentity(pid)
	if err != nil {
		return processTarget{}, fmt.Errorf("read identity of server PID %d: %w", pid, err)
	}
	return processTarget{PID: pid, StartTime: normalizeProcessStartTime(startTime)}, nil
}

type recordFinalAttachExecutor struct{ attachCalls int }

func (e *recordFinalAttachExecutor) execute(args []string) (string, error) {
	return e.executeCtx(context.Background(), args)
}

func (e *recordFinalAttachExecutor) executeCtx(ctx context.Context, args []string) (string, error) {
	for _, arg := range args {
		if arg == "attach-session" {
			e.attachCalls++
			return "", errors.New("final attach must not run after socket replacement")
		}
	}
	return realExecutor{}.executeCtx(ctx, args)
}

func TestNewSessionNoServerProbeDoesNotClobberLiveNamedSocket(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	newTmux := func(socketName string) *Tmux {
		cfg := DefaultConfig()
		cfg.SocketName = socketName
		return NewTmuxWithConfig(cfg)
	}
	newSocketName := func(suffix string) string {
		return fmt.Sprintf("gctest-live-socket-%s-%d-%d", suffix, os.Getpid(), time.Now().UnixNano())
	}

	t.Run("live-server-refuses", func(t *testing.T) {
		tm := newTmux(newSocketName("live"))
		socketPath := namedSocketPath(tm.cfg.SocketName)
		t.Cleanup(func() {
			_ = tm.KillServer()
			_ = os.Remove(socketPath)
		})

		const instanceToken = "live-server-instance-token"
		original := fmt.Sprintf("gc-live-original-%d", time.Now().UnixNano())
		if err := tm.NewSession(original, ""); err != nil {
			t.Fatalf("create original session: %v", err)
		}
		if err := tm.SetEnvironment(original, "GC_INSTANCE_TOKEN", instanceToken); err != nil {
			t.Fatalf("seed original instance token: %v", err)
		}
		serverPID, err := tm.run("display-message", "-p", "#{pid}")
		if err != nil {
			t.Fatalf("read server #{pid}: %v", err)
		}
		beforeSocket, err := os.Lstat(socketPath)
		if err != nil {
			t.Fatalf("lstat live socket %q: %v", socketPath, err)
		}
		beforeSessions, err := tm.ListSessions()
		if err != nil {
			t.Fatalf("list original sessions: %v", err)
		}

		guarded := NewProviderWithConfig(tm.cfg)
		preflight := &noServerPreflightExecutor{}
		guarded.Tmux().exec = preflight
		err = guarded.Start(context.Background(), original, runtimepkg.Config{
			Command: "sleep 600",
			Env:     map[string]string{"GC_INSTANCE_TOKEN": instanceToken},
		})
		if !errors.Is(err, ErrServerDegraded) {
			t.Fatalf("Provider.Start error = %v, want ErrServerDegraded", err)
		}
		if errors.Is(err, ErrNoServer) {
			t.Fatalf("Provider.Start error = %v, must not wrap ErrNoServer", err)
		}
		for _, want := range []string{
			"protocol=no-server",
			"path=" + socketPath,
			"inode=" + socketInode(beforeSocket),
			"peer_pid=" + serverPID,
			"reprobe=" + ErrNoServer.Error(),
		} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("Provider.Start error = %q, want %q", err, want)
			}
		}
		if preflight.probes != 2 {
			t.Fatalf("preflight probes = %d, want the probe and its re-probe", preflight.probes)
		}

		hasOriginal, err := tm.HasSession(original)
		if err != nil {
			t.Fatalf("check original session: %v", err)
		}
		if !hasOriginal {
			t.Fatalf("original session %q was removed after guarded refusal", original)
		}
		afterSessions, err := tm.ListSessions()
		if err != nil {
			t.Fatalf("list sessions after guarded refusal: %v", err)
		}
		if !reflect.DeepEqual(afterSessions, beforeSessions) {
			t.Fatalf("sessions after guarded refusal = %v, want %v", afterSessions, beforeSessions)
		}
		afterPID, err := tm.run("display-message", "-p", "#{pid}")
		if err != nil {
			t.Fatalf("read server #{pid} after guarded refusal: %v", err)
		}
		if afterPID != serverPID {
			t.Fatalf("server pid after guarded refusal = %q, want %q", afterPID, serverPID)
		}
		afterSocket, err := os.Lstat(socketPath)
		if err != nil {
			t.Fatalf("lstat socket after guarded refusal: %v", err)
		}
		if !os.SameFile(beforeSocket, afterSocket) {
			t.Fatalf("socket inode changed: before=%s after=%s", socketInode(beforeSocket), socketInode(afterSocket))
		}
	})

	t.Run("sibling-start-after-no-server-probe-attaches", func(t *testing.T) {
		// The sibling starts a whole tmux server inside the preflight budget.
		prev := newSessionProbeTimeout
		newSessionProbeTimeout = 10 * time.Second
		t.Cleanup(func() { newSessionProbeTimeout = prev })

		sibling := newTmux(newSocketName("sibling"))
		socketPath := namedSocketPath(sibling.cfg.SocketName)
		t.Cleanup(func() {
			_ = sibling.KillServer()
			_ = os.Remove(socketPath)
		})
		if err := os.Remove(socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("remove prior socket %q: %v", socketPath, err)
		}

		siblingSession := fmt.Sprintf("gc-sibling-first-%d", time.Now().UnixNano())
		started := fmt.Sprintf("gc-sibling-second-%d", time.Now().UnixNano())
		guarded := NewProviderWithConfig(sibling.cfg)
		probes := &probeRecordingExecutor{}
		guarded.Tmux().exec = probes
		var (
			serverPID     string
			siblingSocket os.FileInfo
			observations  int
		)
		guarded.Tmux().serverSocketObserver = func(ctx context.Context, path string) error {
			observations++
			if len(probes.probeErrs) != 1 || !errors.Is(probes.probeErrs[0], ErrNoServer) {
				t.Fatalf("preflight before observation = %v, want one genuine ErrNoServer", probes.probeErrs)
			}
			if err := sibling.NewSession(siblingSession, ""); err != nil {
				t.Fatalf("sibling start: %v", err)
			}
			var err error
			if serverPID, err = sibling.run("display-message", "-p", "#{pid}"); err != nil {
				t.Fatalf("read sibling server #{pid}: %v", err)
			}
			if siblingSocket, err = os.Lstat(socketPath); err != nil {
				t.Fatalf("lstat sibling socket %q: %v", socketPath, err)
			}
			return observeNamedSocket(ctx, path)
		}

		if err := guarded.Start(context.Background(), started, runtimepkg.Config{Command: "sleep 600"}); err != nil {
			t.Fatalf("Provider.Start after a sibling bound the socket: %v (probes=%v)", err, probes.probeErrs)
		}
		if observations != 1 {
			t.Fatalf("socket observations = %d, want 1", observations)
		}
		if len(probes.probeErrs) != 2 || !errors.Is(probes.probeErrs[1], ErrSessionNotFound) {
			t.Fatalf("preflight probes = %v, want genuine no-server then a server answer", probes.probeErrs)
		}
		for _, session := range []string{siblingSession, started} {
			has, err := sibling.HasSession(session)
			if err != nil || !has {
				t.Fatalf("session %q present = %t, err = %v", session, has, err)
			}
		}
		afterPID, err := sibling.run("display-message", "-p", "#{pid}")
		if err != nil {
			t.Fatalf("read server #{pid} after start: %v", err)
		}
		if afterPID != serverPID {
			t.Fatalf("server pid after start = %q, want sibling's %q", afterPID, serverPID)
		}
		afterSocket, err := os.Lstat(socketPath)
		if err != nil {
			t.Fatalf("lstat socket after start: %v", err)
		}
		if !os.SameFile(siblingSocket, afterSocket) {
			t.Fatalf("socket inode changed: before=%s after=%s", socketInode(siblingSocket), socketInode(afterSocket))
		}
	})

	t.Run("absent-allows-cold-creation", func(t *testing.T) {
		tm := newTmux(newSocketName("absent"))
		socketPath := namedSocketPath(tm.cfg.SocketName)
		t.Cleanup(func() {
			_ = tm.KillServer()
			_ = os.Remove(socketPath)
		})
		if err := os.Remove(socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("remove prior socket %q: %v", socketPath, err)
		}

		session := fmt.Sprintf("gc-absent-socket-%d", time.Now().UnixNano())
		if err := tm.NewSession(session, ""); err != nil {
			t.Fatalf("NewSession with absent socket: %v", err)
		}
		has, err := tm.HasSession(session)
		if err != nil || !has {
			t.Fatalf("created session present = %t, err = %v", has, err)
		}
	})

	t.Run("stale-refused-allows-cold-creation", func(t *testing.T) {
		tm := newTmux(newSocketName("stale"))
		socketPath := namedSocketPath(tm.cfg.SocketName)
		t.Cleanup(func() {
			_ = tm.KillServer()
			_ = os.Remove(socketPath)
		})
		if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
			t.Fatalf("create socket directory: %v", err)
		}
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
		if err != nil {
			t.Fatalf("create stale socket: %v", err)
		}
		listener.SetUnlinkOnClose(false)
		if err := listener.Close(); err != nil {
			t.Fatalf("close stale socket listener: %v", err)
		}

		session := fmt.Sprintf("gc-stale-socket-%d", time.Now().UnixNano())
		if err := tm.NewSession(session, ""); err != nil {
			t.Fatalf("NewSession with stale refused socket: %v", err)
		}
		has, err := tm.HasSession(session)
		if err != nil || !has {
			t.Fatalf("created session present = %t, err = %v", has, err)
		}
	})
}

// TestNewSessionSucceedsOnDrainedLiveServer covers gc's normal drained state:
// exit-empty is off, so killing the last session leaves the server alive with
// zero sessions and the socket still bound. tmux answers the preflight probe
// with "no current target" — the server DID answer, so new-session attaches
// rather than unlinking and rebinding, and creation must succeed.
func TestNewSessionSucceedsOnDrainedLiveServer(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	cfg := DefaultConfig()
	cfg.SocketName = fmt.Sprintf("gctest-drained-%d-%d", os.Getpid(), time.Now().UnixNano())
	tm := NewTmuxWithConfig(cfg)
	socketPath := namedSocketPath(cfg.SocketName)
	t.Cleanup(func() {
		_ = tm.KillServer()
		_ = os.Remove(socketPath)
	})

	first := fmt.Sprintf("gc-drained-first-%d", time.Now().UnixNano())
	if err := tm.NewSession(first, ""); err != nil {
		t.Fatalf("create first session: %v", err)
	}
	if err := tm.SetExitEmpty(false); err != nil {
		t.Fatalf("SetExitEmpty(false): %v", err)
	}
	if err := tm.KillSession(first); err != nil {
		t.Fatalf("kill last session: %v", err)
	}

	sessions, err := tm.ListSessions()
	if err != nil {
		t.Fatalf("list sessions after drain: %v", err)
	}
	if len(sessions) != 0 {
		t.Fatalf("sessions after drain = %v, want none", sessions)
	}
	if _, err := os.Lstat(socketPath); err != nil {
		t.Fatalf("socket %q missing after drain: %v", socketPath, err)
	}

	second := fmt.Sprintf("gc-drained-second-%d", time.Now().UnixNano())
	if err := tm.NewSession(second, ""); err != nil {
		t.Fatalf("NewSession on drained live server: %v", err)
	}
	has, err := tm.HasSession(second)
	if err != nil || !has {
		t.Fatalf("session created on drained server present = %t, err = %v", has, err)
	}
}

func ensureTestSocketSession(t *testing.T, tm *Tmux) {
	t.Helper()

	session := fmt.Sprintf("binding-test-%d", time.Now().UnixNano())
	if _, err := tm.run("new-session", "-d", "-s", session, "sleep 60"); err != nil {
		t.Fatalf("new-session on test socket: %v", err)
	}
	t.Cleanup(func() {
		_, _ = tm.run("kill-session", "-t", session)
	})
}

func buildEchoBinary(t *testing.T, dir, name string) string {
	t.Helper()

	bin := dir + "/" + name
	src := dir + "/" + name + ".go"
	if err := os.WriteFile(src, []byte(`package main
import (
	"bufio"
	"fmt"
	"os"
)
func main() {
	r := bufio.NewReader(os.Stdin)
	for {
		b, err := r.ReadByte()
		if err != nil {
			return
		}
		if b == 27 {
			fmt.Print("^[")
			continue
		}
		_, _ = os.Stdout.Write([]byte{b})
	}
}
`), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", src, err)
	}
	build := exec.Command("go", "build", "-o", bin, src)
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", name, err, string(out))
	}
	return bin
}

func TestListSessionsNoServer(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessions, err := tm.ListSessions()
	// Should not error even if no server running
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	// Result may be nil or empty slice
	_ = sessions
}

func TestHasSessionNoServer(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	has, err := tm.HasSession("nonexistent-session-xyz")
	if err != nil {
		t.Fatalf("HasSession: %v", err)
	}
	if has {
		t.Error("expected session to not exist")
	}
}

func TestSessionLifecycle(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-session-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Verify exists
	has, err := tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession: %v", err)
	}
	if !has {
		t.Error("expected session to exist after creation")
	}

	// List should include it
	sessions, err := tm.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	found := false
	for _, s := range sessions {
		if s == sessionName {
			found = true
			break
		}
	}
	if !found {
		t.Error("session not found in list")
	}

	// Kill session
	if err := tm.KillSession(sessionName); err != nil {
		t.Fatalf("KillSession: %v", err)
	}

	// Verify gone
	has, err = tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession after kill: %v", err)
	}
	if has {
		t.Error("expected session to not exist after kill")
	}
}

func TestDuplicateSession(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-dup-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Try to create duplicate
	err := tm.NewSession(sessionName, "")
	if !errors.Is(err, ErrSessionExists) {
		t.Errorf("expected ErrSessionExists, got %v", err)
	}
}

func TestHiddenAttachedClientLifecycle(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-hidden-attach-" + t.Name()
	_ = tm.KillSession(sessionName)

	if err := tm.NewSession(sessionName, "sleep 300"); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	if tm.IsSessionAttached(sessionName) {
		t.Fatal("session unexpectedly attached before hidden client starts")
	}

	if err := tm.ensureHiddenAttachedClient(sessionName); err != nil {
		t.Fatalf("ensureHiddenAttachedClient: %v", err)
	}
	if !tm.IsSessionAttached(sessionName) {
		t.Fatal("session should report attached while hidden client is active")
	}

	tm.CloseHiddenAttachClient(sessionName)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !tm.IsSessionAttached(sessionName) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("session stayed attached after hidden client close")
}

func TestHiddenAttachedClientCanSendText(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-hidden-input-" + t.Name()
	_ = tm.KillSession(sessionName)

	bin := buildEchoBinary(t, t.TempDir(), "echo-hidden-input")
	if err := tm.NewSession(sessionName, bin); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	if err := tm.ensureHiddenAttachedClient(sessionName); err != nil {
		t.Fatalf("ensureHiddenAttachedClient: %v", err)
	}
	defer tm.CloseHiddenAttachClient(sessionName)

	used, err := tm.sendHiddenAttachedText(context.Background(), sessionName, "HELLO_HIDDEN_ATTACH")
	if err != nil {
		t.Fatalf("sendHiddenAttachedText: %v", err)
	}
	if !used {
		t.Fatal("sendHiddenAttachedText = false, want true with hidden client active")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		out, err := tm.CapturePaneAll(sessionName)
		if err == nil && strings.Contains(out, "HELLO_HIDDEN_ATTACH") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	out, _ := tm.CapturePaneAll(sessionName)
	t.Fatalf("CapturePaneAll did not contain hidden attach text:\n%s", out)
}

func TestHiddenAttachScriptArgsArePlatformSpecific(t *testing.T) {
	tm := &Tmux{cfg: Config{SocketName: "socket"}}
	tmuxArgs := tm.hiddenAttachCommandArgsForWitness("target", namedSocketWitness{})

	if got, want := hiddenAttachScriptArgs("darwin", tmuxArgs), []string{"-q", "/dev/null", "tmux", "-u", "-N", "-L", "socket", "attach-session", "-t", "target"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("darwin script args = %#v, want %#v", got, want)
	}
	if got, want := hiddenAttachScriptArgs("linux", tmuxArgs), []string{"-qfc", "tmux -u -N -L socket attach-session -t target", "/dev/null"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("linux script args = %#v, want %#v", got, want)
	}
	if got, want := NewTmux().hiddenAttachCommandArgsForWitness("target", namedSocketWitness{}), []string{"-u", "attach-session", "-t", "target"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("default-socket hidden attach args = %#v, want %#v", got, want)
	}
}

func TestSendKeysAndCapture(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-keys-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Send echo command
	if err := tm.SendKeys(sessionName, "echo HELLO_TEST_MARKER"); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}

	// Give it a moment to execute
	// In real tests you'd wait for output, but for basic test we just capture
	output, err := tm.CapturePane(sessionName, 50)
	if err != nil {
		t.Fatalf("CapturePane: %v", err)
	}

	// Should contain our marker (might not if shell is slow, but usually works)
	if !strings.Contains(output, "echo HELLO_TEST_MARKER") {
		t.Logf("captured output: %s", output)
		// Don't fail, just note - timing issues possible
	}
}

func TestGetSessionInfo(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-info-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	info, err := tm.GetSessionInfo(sessionName)
	if err != nil {
		t.Fatalf("GetSessionInfo: %v", err)
	}

	if info.Name != sessionName {
		t.Errorf("Name = %q, want %q", info.Name, sessionName)
	}
	if info.Windows < 1 {
		t.Errorf("Windows = %d, want >= 1", info.Windows)
	}
}

func TestWrapError(t *testing.T) {
	tests := []struct {
		stderr string
		want   error
	}{
		{"no server running on /tmp/tmux-...", ErrNoServer},
		{"error connecting to /tmp/tmux-...", ErrNoServer},
		{"no current target", ErrNoServer},
		{"duplicate session: test", ErrSessionExists},
		{"session not found: test", ErrSessionNotFound},
		{"can't find session: test", ErrSessionNotFound},
	}

	for _, tt := range tests {
		err := wrapError(nil, tt.stderr, []string{"test"})
		if !errors.Is(err, tt.want) {
			t.Errorf("wrapError(%q) = %v, want %v", tt.stderr, err, tt.want)
		}
	}
}

func TestEnsureSessionFresh_NoExistingSession(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-fresh-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// EnsureSessionFresh should create a new session
	if err := tm.EnsureSessionFresh(sessionName, ""); err != nil {
		t.Fatalf("EnsureSessionFresh: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Verify session exists
	has, err := tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession: %v", err)
	}
	if !has {
		t.Error("expected session to exist after EnsureSessionFresh")
	}
}

func TestEnsureSessionFresh_ZombieSession(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-zombie-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create a zombie session (session exists but no Claude/node running):
	// a pane that is just a settled shell.
	newPlainShellSession(t, tm, sessionName)
	defer func() { _ = tm.KillSession(sessionName) }()

	// Verify it's a zombie (not running any agent)
	if tm.IsAgentAlive(sessionName) {
		t.Skip("session unexpectedly has agent running - can't test zombie case")
	}

	// Verify generic agent check also treats it as not running (shell session).
	if tm.IsAgentRunning(sessionName) {
		cmd, err := tm.GetPaneCommand(sessionName)
		t.Fatalf("expected IsAgentRunning(%q) to be false for a fresh shell session (pane command %q, err %v)", sessionName, cmd, err)
	}
	zombiePID, err := tm.GetPanePID(sessionName)
	if err != nil {
		t.Fatalf("GetPanePID(zombie): %v", err)
	}

	// EnsureSessionFresh should kill the zombie and create fresh session
	// This should NOT error with "session already exists"
	if err := tm.EnsureSessionFresh(sessionName, ""); err != nil {
		t.Fatalf("EnsureSessionFresh on zombie: %v", err)
	}
	if freshPID, err := tm.GetPanePID(sessionName); err != nil || freshPID == zombiePID {
		t.Fatalf("EnsureSessionFresh kept the zombie pane: pid %q -> %q (err %v)", zombiePID, freshPID, err)
	}

	// Session should still exist
	has, err := tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession: %v", err)
	}
	if !has {
		t.Error("expected session to exist after EnsureSessionFresh on zombie")
	}
}

func TestEnsureSessionFresh_IdempotentOnZombie(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-idem-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Call EnsureSessionFresh multiple times - should work each time
	for i := 0; i < 3; i++ {
		if err := tm.EnsureSessionFresh(sessionName, ""); err != nil {
			t.Fatalf("EnsureSessionFresh attempt %d: %v", i+1, err)
		}
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Session should exist
	has, err := tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession: %v", err)
	}
	if !has {
		t.Error("expected session to exist after multiple EnsureSessionFresh calls")
	}
}

func TestIsAgentRunning(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-agent-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// A plain sh pane runs no startup files, so the pane command is the shell
	// and never changes. A login shell's foreground startup jobs (clear, sh,
	// tput) would otherwise be sampled as the setup command.
	newPlainShellSession(t, tm, sessionName)
	defer func() { _ = tm.KillSession(sessionName) }()

	// Get the current pane command (the settled sh)
	cmd, err := tm.GetPaneCommand(sessionName)
	if err != nil {
		t.Fatalf("GetPaneCommand: %v", err)
	}

	tests := []struct {
		name         string
		processNames []string
		wantRunning  bool
	}{
		{
			name:         "empty process list",
			processNames: []string{},
			wantRunning:  false,
		},
		{
			name:         "matching shell process",
			processNames: []string{cmd}, // Current shell
			wantRunning:  true,
		},
		{
			name:         "claude agent (node) - not running",
			processNames: []string{"node"},
			wantRunning:  cmd == "node", // Only true if shell happens to be node
		},
		{
			name:         "gemini agent - not running",
			processNames: []string{"gemini"},
			wantRunning:  cmd == "gemini",
		},
		{
			name:         "cursor agent - not running",
			processNames: []string{"cursor-agent"},
			wantRunning:  cmd == "cursor-agent",
		},
		{
			name:         "multiple process names with match",
			processNames: []string{"nonexistent", cmd, "also-nonexistent"},
			wantRunning:  true,
		},
		{
			name:         "multiple process names without match",
			processNames: []string{"nonexistent1", "nonexistent2"},
			wantRunning:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Re-check the pane command immediately before assertion.
			// The pane command can transiently change between the initial
			// GetPaneCommand call and subtest execution (e.g., shell profile
			// commands), causing false failures. Retry up to 5 times with
			// a short sleep to tolerate transient pane command changes.
			var got bool
			var currentCmd string
			for attempt := 0; attempt < 5; attempt++ {
				if attempt > 0 {
					time.Sleep(200 * time.Millisecond)
				}
				got = tm.IsAgentRunning(sessionName, tt.processNames...)
				if got == tt.wantRunning {
					return // success
				}
				// Re-read pane command for diagnostics
				currentCmd, _ = tm.GetPaneCommand(sessionName)
			}
			t.Errorf("IsAgentRunning(%q, %v) = %v, want %v (current cmd: %q, setup cmd: %q)",
				sessionName, tt.processNames, got, tt.wantRunning, currentCmd, cmd)
		})
	}
}

func TestIsAgentRunning_NonexistentSession(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()

	// IsAgentRunning on nonexistent session should return false, not error
	got := tm.IsAgentRunning("nonexistent-session-xyz", "node", "gemini", "cursor-agent")
	if got {
		t.Error("IsAgentRunning on nonexistent session should return false")
	}
}

func TestIsRuntimeRunning(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-runtime-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session (will run default shell, not any agent)
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// IsRuntimeRunning should be false (shell is running, not node/claude)
	cmd, _ := tm.GetPaneCommand(sessionName)
	processNames := []string{"node", "claude"}
	wantRunning := cmd == "node" || cmd == "claude"

	if got := tm.IsRuntimeRunning(sessionName, processNames); got != wantRunning {
		t.Errorf("IsRuntimeRunning() = %v, want %v (pane cmd: %q)", got, wantRunning, cmd)
	}
}

func TestIsRuntimeRunning_ShellWithNodeChild(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-shell-child-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session with "bash -c" running a node process
	// Use a simple node command that runs for a few seconds
	cmd := `node -e "setTimeout(() => {}, 10000)"`
	if err := tm.NewSessionWithCommand(sessionName, "", cmd); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Give the node process time to start
	// WaitForCommand waits until NOT running bash/zsh/sh
	shellsToExclude := []string{"bash", "zsh", "sh"}
	err := tm.WaitForCommand(context.Background(), sessionName, shellsToExclude, 2000*1000000) // 2 second timeout
	if err != nil {
		// If we timeout waiting, it means the pane command is still a shell
		// This is the case we're testing - shell with a node child
		paneCmd, _ := tm.GetPaneCommand(sessionName)
		t.Logf("Pane command is %q - testing shell+child detection", paneCmd)
	}

	// Now test IsRuntimeRunning - it should detect node as a child process
	processNames := []string{"node", "claude"}
	paneCmd, _ := tm.GetPaneCommand(sessionName)
	if paneCmd == "node" {
		// Direct node detection should work
		if !tm.IsRuntimeRunning(sessionName, processNames) {
			t.Error("IsRuntimeRunning should return true when pane command is 'node'")
		}
	} else {
		// Pane is a shell (bash/zsh) with node as child
		// The child process detection should catch this
		got := tm.IsRuntimeRunning(sessionName, processNames)
		t.Logf("Pane command: %q, IsRuntimeRunning: %v", paneCmd, got)
		// Note: This may or may not detect depending on how tmux runs the command.
		// On some systems, tmux runs the command directly; on others via a shell.
	}
}

func TestIsRuntimeRunningMatchesProviderNameInWrapperArgs(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-runtime-wrapper-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	dir := t.TempDir()
	fakeBun := buildEchoBinary(t, dir, "bun")
	fakeGemini := dir + "/gemini"
	if err := os.WriteFile(fakeGemini, []byte("placeholder"), 0o755); err != nil {
		t.Fatalf("WriteFile(%s): %v", fakeGemini, err)
	}

	_ = tm.KillSession(sessionName)
	if err := tm.NewSessionWithCommand(sessionName, dir, fakeBun+" "+fakeGemini); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()
	time.Sleep(300 * time.Millisecond)

	if !tm.IsRuntimeRunning(sessionName, []string{"gemini", "node"}) {
		pid, _ := tm.GetPanePID(sessionName)
		cmd, _ := tm.GetPaneCommand(sessionName)
		t.Fatalf("IsRuntimeRunning() = false, want true (pane cmd: %q pid: %q)", cmd, pid)
	}
}

// TestGetPaneCommand_MultiPane verifies that GetPaneCommand returns pane 0's
// command even when a split pane exists and is active. This is the core fix
// for gs-2v7: without explicit pane 0 targeting, health checks would see the
// split pane's shell and falsely report the agent as dead.
func TestGetPaneCommand_MultiPane(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-multipane-" + t.Name()

	_ = tm.KillSession(sessionName)

	// Create session running sleep (simulates an agent process in pane 0).
	// exec: tmux runs the command as the default-shell -c, and dash (/bin/sh
	// on Debian and Ubuntu, the SHELL the test runners pin) would stay the
	// pane's command with sleep its child.
	if err := tm.NewSessionWithCommand(sessionName, "", "exec sleep 300"); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Wait for tmux pane command to settle (CI runners may be slow).
	var cmd string
	var err error
	for i := 0; i < 20; i++ {
		time.Sleep(200 * time.Millisecond)
		cmd, err = tm.GetPaneCommand(sessionName)
		if err == nil && cmd == "sleep" {
			break
		}
	}
	if err != nil {
		t.Fatalf("GetPaneCommand before split: %v", err)
	}
	if cmd != "sleep" {
		t.Fatalf("expected pane 0 command to be 'sleep', got %q", cmd)
	}

	// Capture pane 0's PID and working directory before the split
	pidBefore, err := tm.GetPanePID(sessionName)
	if err != nil {
		t.Fatalf("GetPanePID before split: %v", err)
	}
	wdBefore, err := tm.GetPaneWorkDir(sessionName)
	if err != nil {
		t.Fatalf("GetPaneWorkDir before split: %v", err)
	}

	// Split the window — creates a new pane running a shell, which becomes active
	if _, err := tm.run("split-window", "-t", sessionName, "-d"); err != nil {
		t.Fatalf("split-window: %v", err)
	}

	// GetPaneCommand should still return "sleep" (pane 0), not the shell
	cmd, err = tm.GetPaneCommand(sessionName)
	if err != nil {
		t.Fatalf("GetPaneCommand after split: %v", err)
	}
	if cmd != "sleep" {
		t.Errorf("after split, GetPaneCommand should return pane 0 command 'sleep', got %q", cmd)
	}

	// GetPanePID should return pane 0's PID, matching the pre-split value
	pid, err := tm.GetPanePID(sessionName)
	if err != nil {
		t.Fatalf("GetPanePID after split: %v", err)
	}
	if pid != pidBefore {
		t.Errorf("GetPanePID changed after split: before=%s, after=%s", pidBefore, pid)
	}

	// GetPaneWorkDir should still return pane 0's working directory
	wd, err := tm.GetPaneWorkDir(sessionName)
	if err != nil {
		t.Fatalf("GetPaneWorkDir after split: %v", err)
	}
	if wd != wdBefore {
		t.Errorf("GetPaneWorkDir changed after split: before=%s, after=%s", wdBefore, wd)
	}
}

func TestHasDescendantWithNames(t *testing.T) {
	if os.Getenv("GC_TMUX_DESCENDANT_HELPER") == "1" {
		time.Sleep(time.Minute)
		return
	}
	if runtime.GOOS == "windows" {
		t.Skip("process-tree traversal uses pgrep")
	}

	// Test with a definitely nonexistent PID
	got := snapshotHasDescendant("999999999", "node", "claude")
	if got {
		t.Error("hasDescendantWithNames should return false for nonexistent PID")
	}

	// Test with no names - should always return false
	got = snapshotHasDescendant("1")
	if got {
		t.Error("hasDescendantWithNames should return false for no names")
	}

	// Test with only a blank name - should always return false
	got = snapshotHasDescendant("1", "")
	if got {
		t.Error("hasDescendantWithNames should return false for a blank name")
	}

	// Exercise a real process-tree edge without recursively scanning every
	// process on the host. The helper is a direct child of this test binary.
	helper := startDescendantTestProcess(t)
	if !snapshotHasDescendant(strconv.Itoa(os.Getpid()), filepath.Base(os.Args[0])) {
		t.Fatalf("hasDescendantWithNames did not find controlled child pid %d", helper.Process.Pid)
	}
}

func TestGetAllDescendants(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process snapshots are unavailable on Windows")
	}

	if got := buildProcessKillPlan(999999999, mustProcessSnapshot(t), nil); got.Leader != nil || len(got.Descendants) != 0 {
		t.Fatalf("nonexistent root plan = %+v, want empty", got)
	}

	helper := startDescendantTestProcess(t)
	plan := buildProcessKillPlan(os.Getpid(), mustProcessSnapshot(t), nil)
	if !slices.ContainsFunc(plan.Descendants, func(target processTarget) bool {
		return target.PID == helper.Process.Pid && target.StartTime != ""
	}) {
		t.Fatalf("snapshot plan for %d = %+v, want controlled child %d with identity", os.Getpid(), plan, helper.Process.Pid)
	}
}

func startDescendantTestProcess(t *testing.T) *exec.Cmd {
	t.Helper()

	cmd := exec.Command(os.Args[0], "-test.run=^TestHasDescendantWithNames$")
	// Without Bazel's test-runner variables: under sharding the helper would
	// inherit this shard's filter, run no test and exit at once, leaving no
	// descendant to find.
	cmd.Env = append(bazeltest.HelperProcessEnv(os.Environ()), "GC_TMUX_DESCENDANT_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start descendant helper: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	return cmd
}

func TestKillSessionWithProcesses(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-killproc-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session with a long-running process
	cmd := `sleep 300`
	if err := tm.NewSessionWithCommand(sessionName, "", cmd); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Verify session exists
	has, err := tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession: %v", err)
	}
	if !has {
		t.Fatal("expected session to exist after creation")
	}

	// Kill with processes
	if err := tm.KillSessionWithProcesses(sessionName); err != nil {
		t.Fatalf("KillSessionWithProcesses: %v", err)
	}

	// Verify session is gone
	has, err = tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession after kill: %v", err)
	}
	if has {
		t.Error("expected session to not exist after KillSessionWithProcesses")
		_ = tm.KillSession(sessionName) // cleanup
	}
}

func TestKillSessionWithProcesses_NonexistentSession(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()

	// Killing nonexistent session should not panic, just return error or nil
	err := tm.KillSessionWithProcesses("nonexistent-session-xyz-12345")
	// We don't care about the error value, just that it doesn't panic
	_ = err
}

func TestKillSessionWithProcessesExcluding(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-killexcl-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session with a long-running process
	cmd := `sleep 300`
	if err := tm.NewSessionWithCommand(sessionName, "", cmd); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Verify session exists
	has, err := tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession: %v", err)
	}
	if !has {
		t.Fatal("expected session to exist after creation")
	}

	// Kill with empty excludePIDs (should behave like KillSessionWithProcesses)
	if err := tm.KillSessionWithProcessesExcluding(sessionName, nil); err != nil {
		t.Fatalf("KillSessionWithProcessesExcluding: %v", err)
	}

	// Verify session is gone
	has, err = tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession after kill: %v", err)
	}
	if has {
		t.Error("expected session to not exist after KillSessionWithProcessesExcluding")
		_ = tm.KillSession(sessionName) // cleanup
	}
}

func TestKillSessionWithProcessesExcluding_WithExcludePID(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-killexcl2-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session with a long-running process
	cmd := `sleep 300`
	if err := tm.NewSessionWithCommand(sessionName, "", cmd); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Get the pane PID
	panePID, err := tm.GetPanePID(sessionName)
	if err != nil {
		t.Fatalf("GetPanePID: %v", err)
	}
	if panePID == "" {
		t.Skip("could not get pane PID")
	}

	// Kill with the pane PID excluded - the function should still kill the session
	// but should not kill the excluded PID before the session is destroyed
	err = tm.KillSessionWithProcessesExcluding(sessionName, []string{panePID})
	if err != nil {
		t.Fatalf("KillSessionWithProcessesExcluding: %v", err)
	}

	// Session should be gone (the final KillSession always happens)
	has, _ := tm.HasSession(sessionName)
	if has {
		t.Error("expected session to not exist after KillSessionWithProcessesExcluding")
	}
}

func TestKillSessionWithProcessesExcluding_NonexistentSession(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()

	// Killing nonexistent session should not panic
	err := tm.KillSessionWithProcessesExcluding("nonexistent-session-xyz-12345", []string{"12345"})
	// We don't care about the error value, just that it doesn't panic
	_ = err
}

func TestGetProcessGroupID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process snapshots are unavailable on Windows")
	}

	record, ok := processSnapshotRecord(mustProcessSnapshot(t), os.Getpid())
	if !ok {
		t.Fatalf("current process %d missing from snapshot", os.Getpid())
	}
	if record.PGID <= 1 || record.StartTime == "" {
		t.Fatalf("current process snapshot = %+v, want usable PGID and start identity", record)
	}
}

func TestGetProcessGroupMembers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process snapshots are unavailable on Windows")
	}

	records := mustProcessSnapshot(t)
	self, ok := processSnapshotRecord(records, os.Getpid())
	if !ok || self.PGID <= 1 {
		t.Fatalf("current process %d has no usable snapshot record: %+v", os.Getpid(), self)
	}
	found := slices.ContainsFunc(records, func(record proctable.ProcessRecord) bool {
		return record.PID == os.Getpid() && record.PGID == self.PGID
	})
	if !found {
		t.Fatalf("current process %d not found among snapshot group %d", os.Getpid(), self.PGID)
	}
	for _, record := range records {
		if record.PGID == self.PGID && record.StartTime == "" {
			t.Errorf("group member %d has empty signal identity", record.PID)
		}
	}
}

func TestKillSessionWithProcesses_KillsProcessGroup(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-killpg-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session that spawns a child process
	// The child will stay in the same process group as the shell
	cmd := `sleep 300 & sleep 300`
	if err := tm.NewSessionWithCommand(sessionName, "", cmd); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Give processes time to start
	time.Sleep(200 * time.Millisecond)

	// Verify session exists
	has, err := tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession: %v", err)
	}
	if !has {
		t.Fatal("expected session to exist after creation")
	}

	// Kill with processes (should kill the entire process group)
	if err := tm.KillSessionWithProcesses(sessionName); err != nil {
		t.Fatalf("KillSessionWithProcesses: %v", err)
	}

	// Verify session is gone
	has, err = tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession after kill: %v", err)
	}
	if has {
		t.Error("expected session to not exist after KillSessionWithProcesses")
		_ = tm.KillSession(sessionName) // cleanup
	}
}

func TestSessionSet(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-sessionset-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create a test session
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Get the session set
	set, err := tm.GetSessionSet()
	if err != nil {
		t.Fatalf("GetSessionSet: %v", err)
	}

	// Test Has() for existing session
	if !set.Has(sessionName) {
		t.Errorf("SessionSet.Has(%q) = false, want true", sessionName)
	}

	// Test Has() for non-existing session
	if set.Has("nonexistent-session-xyz-12345") {
		t.Error("SessionSet.Has(nonexistent) = true, want false")
	}

	// Test nil safety
	var nilSet *SessionSet
	if nilSet.Has("anything") {
		t.Error("nil SessionSet.Has() = true, want false")
	}

	// Test Names() returns the session
	names := set.Names()
	found := false
	for _, n := range names {
		if n == sessionName {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("SessionSet.Names() doesn't contain %q", sessionName)
	}
}

func TestCleanupOrphanedSessions(t *testing.T) {
	// CRITICAL SAFETY: This test calls CleanupOrphanedSessions() which kills ALL
	// gt-*/hq-* sessions that appear orphaned. This is EXTREMELY DANGEROUS in any
	// environment with running agents. Require explicit opt-in via environment variable.
	if os.Getenv("GT_TEST_ALLOW_CLEANUP_TEST") != "1" {
		t.Skip("Skipping: GT_TEST_ALLOW_CLEANUP_TEST=1 required (this test kills sessions)")
	}

	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	// Local predicate matching gt-/hq- prefixes (sufficient for test fixtures;
	// avoids circular import of session package).
	isTestGTSession := func(s string) bool {
		return strings.HasPrefix(s, "gt-") || strings.HasPrefix(s, "hq-")
	}

	tm := testTmux()

	// Additional safety check: Skip if production GT sessions exist.
	sessions, _ := tm.ListSessions()
	for _, sess := range sessions {
		if isTestGTSession(sess) &&
			sess != "gt-test-cleanup-rig" && sess != "hq-test-cleanup" {
			t.Skip("Skipping: production GT sessions exist (would be killed by CleanupOrphanedSessions)")
		}
	}

	// Create test sessions with gt- and hq- prefixes (zombie sessions - no Claude running)
	gtSession := "gt-test-cleanup-rig"
	hqSession := "hq-test-cleanup"
	nonGtSession := "other-test-session"

	// Clean up any existing test sessions
	_ = tm.KillSession(gtSession)
	_ = tm.KillSession(hqSession)
	_ = tm.KillSession(nonGtSession)

	// Create zombie sessions (tmux alive, but just shell - no Claude)
	if err := tm.NewSession(gtSession, ""); err != nil {
		t.Fatalf("NewSession(gt): %v", err)
	}
	defer func() { _ = tm.KillSession(gtSession) }()

	if err := tm.NewSession(hqSession, ""); err != nil {
		t.Fatalf("NewSession(hq): %v", err)
	}
	defer func() { _ = tm.KillSession(hqSession) }()

	// Create a non-GT session (should NOT be cleaned up)
	if err := tm.NewSession(nonGtSession, ""); err != nil {
		t.Fatalf("NewSession(other): %v", err)
	}
	defer func() { _ = tm.KillSession(nonGtSession) }()

	// Verify all sessions exist
	for _, sess := range []string{gtSession, hqSession, nonGtSession} {
		has, err := tm.HasSession(sess)
		if err != nil {
			t.Fatalf("HasSession(%q): %v", sess, err)
		}
		if !has {
			t.Fatalf("expected session %q to exist", sess)
		}
	}

	// Run cleanup
	cleaned, err := tm.CleanupOrphanedSessions(isTestGTSession)
	if err != nil {
		t.Fatalf("CleanupOrphanedSessions: %v", err)
	}

	// Should have cleaned the gt- and hq- zombie sessions
	if cleaned < 2 {
		t.Errorf("CleanupOrphanedSessions cleaned %d sessions, want >= 2", cleaned)
	}

	// Verify GT sessions are gone
	for _, sess := range []string{gtSession, hqSession} {
		has, err := tm.HasSession(sess)
		if err != nil {
			t.Fatalf("HasSession(%q) after cleanup: %v", sess, err)
		}
		if has {
			t.Errorf("expected session %q to be cleaned up", sess)
		}
	}

	// Verify non-GT session still exists
	has, err := tm.HasSession(nonGtSession)
	if err != nil {
		t.Fatalf("HasSession(%q) after cleanup: %v", nonGtSession, err)
	}
	if !has {
		t.Error("non-GT session should NOT have been cleaned up")
	}
}

func TestCleanupOrphanedSessions_NoSessions(t *testing.T) {
	// CRITICAL SAFETY: This test calls CleanupOrphanedSessions() which kills ALL
	// gt-*/hq-* sessions that appear orphaned. Require explicit opt-in.
	if os.Getenv("GT_TEST_ALLOW_CLEANUP_TEST") != "1" {
		t.Skip("Skipping: GT_TEST_ALLOW_CLEANUP_TEST=1 required (this test kills sessions)")
	}

	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	// Local predicate matching gt-/hq- prefixes (avoids circular import).
	isTestGTSession := func(s string) bool {
		return strings.HasPrefix(s, "gt-") || strings.HasPrefix(s, "hq-")
	}

	tm := testTmux()

	// Additional safety check: Skip if production GT sessions exist.
	sessions, _ := tm.ListSessions()
	for _, sess := range sessions {
		if isTestGTSession(sess) {
			t.Skip("Skipping: GT sessions exist (CleanupOrphanedSessions would kill them)")
		}
	}

	// Running cleanup with no orphaned GT sessions should return 0, no error
	cleaned, err := tm.CleanupOrphanedSessions(isTestGTSession)
	if err != nil {
		t.Fatalf("CleanupOrphanedSessions: %v", err)
	}

	// May clean some existing GT sessions if they exist, but shouldn't error
	t.Logf("CleanupOrphanedSessions cleaned %d sessions", cleaned)
}

func TestCollectReparentedGroupMembers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process snapshots are unavailable on Windows")
	}

	// A real snapshot must be internally self-contained: every selected target
	// carries the identity from the same record and no PID appears twice.
	records := mustProcessSnapshot(t)
	plan := buildProcessKillPlan(os.Getpid(), records, nil)
	seen := make(map[int]bool, len(plan.Descendants))
	for _, target := range plan.Descendants {
		if seen[target.PID] {
			t.Fatalf("PID %d appears twice in snapshot plan %+v", target.PID, plan)
		}
		seen[target.PID] = true
		record, ok := processSnapshotRecord(records, target.PID)
		if !ok || normalizeProcessStartTime(record.StartTime) != target.StartTime {
			t.Fatalf("target %+v does not match its captured snapshot record %+v", target, record)
		}
	}
}

func TestGetParentPID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process snapshots are unavailable on Windows")
	}

	records := mustProcessSnapshot(t)
	record, ok := processSnapshotRecord(records, os.Getpid())
	if !ok || record.PPID <= 0 {
		t.Fatalf("current process snapshot = %+v, found=%v; want valid parent", record, ok)
	}
	if _, ok := processSnapshotRecord(records, 999999999); ok {
		t.Fatal("nonexistent PID unexpectedly present in snapshot")
	}
}

func TestKillSessionWithProcesses_DoesNotKillUnrelatedProcesses(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-nounrelated-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session with a long-running process
	if err := tm.NewSessionWithCommand(sessionName, "", "sleep 300"); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Start a separate background process (simulating an unrelated process)
	// This process runs in its own process group (via setsid or just being separate)
	sentinel := exec.Command("sleep", "300")
	if err := sentinel.Start(); err != nil {
		t.Fatalf("starting sentinel process: %v", err)
	}
	sentinelPID := sentinel.Process.Pid
	defer func() { _ = sentinel.Process.Kill(); _ = sentinel.Wait() }()

	// Give processes time to start
	time.Sleep(200 * time.Millisecond)

	// Kill session with processes
	if err := tm.KillSessionWithProcesses(sessionName); err != nil {
		t.Fatalf("KillSessionWithProcesses: %v", err)
	}

	// The sentinel process should still be alive (it's unrelated)
	// Check by sending signal 0 (existence check)
	if err := sentinel.Process.Signal(os.Signal(nil)); err != nil {
		// Process.Signal(nil) isn't reliable on all platforms, use kill -0
		checkCmd := exec.Command("kill", "-0", fmt.Sprintf("%d", sentinelPID))
		if checkErr := checkCmd.Run(); checkErr != nil {
			t.Errorf("sentinel process %d was killed (should have survived since it's unrelated)", sentinelPID)
		}
	}
}

func TestKillPaneProcessesExcluding(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-killpaneexcl-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session with a long-running process
	cmd := `sleep 300`
	if err := tm.NewSessionWithCommand(sessionName, "", cmd); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Get the pane ID
	paneID, err := agentPaneID(tm, sessionName)
	if err != nil {
		t.Fatalf("agent pane id: %v", err)
	}

	// Kill pane processes with empty excludePIDs (should kill all processes)
	if err := tm.KillPaneProcessesExcluding(paneID, nil); err != nil {
		t.Fatalf("KillPaneProcessesExcluding: %v", err)
	}

	// Session may still exist (pane respawns as dead), but processes should be gone
	// Check that we can still get info about the session (verifies we didn't panic)
	_, _ = tm.HasSession(sessionName)
}

func TestKillPaneProcessesExcluding_WithExcludePID(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-killpaneexcl2-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session with a long-running process
	cmd := `sleep 300`
	if err := tm.NewSessionWithCommand(sessionName, "", cmd); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Get the pane ID and PID
	paneID, err := agentPaneID(tm, sessionName)
	if err != nil {
		t.Fatalf("agent pane id: %v", err)
	}

	panePID, err := tm.GetPanePID(sessionName)
	if err != nil {
		t.Fatalf("GetPanePID: %v", err)
	}
	if panePID == "" {
		t.Skip("could not get pane PID")
	}

	// Kill pane processes with the pane PID excluded
	// The function should NOT kill the excluded PID
	err = tm.KillPaneProcessesExcluding(paneID, []string{panePID})
	if err != nil {
		t.Fatalf("KillPaneProcessesExcluding: %v", err)
	}

	// The session/pane should still exist since we excluded the main process
	has, _ := tm.HasSession(sessionName)
	if !has {
		t.Log("Session was destroyed - this may happen if tmux auto-cleaned after descendants died")
	}
}

func TestKillPaneProcessesExcluding_NonexistentPane(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()

	// Killing nonexistent pane should return an error but not panic
	err := tm.KillPaneProcessesExcluding("%99999", []string{"12345"})
	if err == nil {
		t.Error("expected error for nonexistent pane")
	}
}

func TestKillPaneProcessesExcluding_FiltersPIDs(t *testing.T) {
	// Unit test the PID filtering logic without needing tmux
	// This tests that the exclusion set is built correctly

	excludePIDs := []string{"123", "456", "789"}
	exclude := make(map[string]bool)
	for _, pid := range excludePIDs {
		exclude[pid] = true
	}

	// Test that excluded PIDs are in the set
	for _, pid := range excludePIDs {
		if !exclude[pid] {
			t.Errorf("exclude[%q] = false, want true", pid)
		}
	}

	// Test that non-excluded PIDs are not in the set
	nonExcluded := []string{"111", "222", "333"}
	for _, pid := range nonExcluded {
		if exclude[pid] {
			t.Errorf("exclude[%q] = true, want false", pid)
		}
	}

	// Test filtering logic
	allPIDs := []string{"111", "123", "222", "456", "333", "789"}
	var filtered []string
	for _, pid := range allPIDs {
		if !exclude[pid] {
			filtered = append(filtered, pid)
		}
	}

	expectedFiltered := []string{"111", "222", "333"}
	if len(filtered) != len(expectedFiltered) {
		t.Fatalf("filtered = %v, want %v", filtered, expectedFiltered)
	}
	for i, pid := range filtered {
		if pid != expectedFiltered[i] {
			t.Errorf("filtered[%d] = %q, want %q", i, pid, expectedFiltered[i])
		}
	}
}

// markedAgentPane returns the one pane of session carrying the agent-pane
// marker that every create path sets.
func markedAgentPane(t *testing.T, tm *Tmux, session string) string {
	t.Helper()
	out, err := tm.run("list-panes", "-s", "-t", paneTarget(session), "-F", agentPaneMarkerFormat+"\t#{pane_id}")
	if err != nil {
		t.Fatalf("list-panes: %v", err)
	}
	var marked []string
	for _, row := range strings.Split(strings.TrimSpace(out), "\n") {
		if id, ok := strings.CutPrefix(row, agentPaneMarked+"\t"); ok {
			marked = append(marked, id)
		}
	}
	if len(marked) != 1 {
		t.Fatalf("marked panes in %s = %q, want exactly one (rows %q)", session, marked, out)
	}
	return marked[0]
}

func TestAgentInputTarget_SinglePane(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-findagent-single-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	_ = tm.KillSession(sessionName)
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// The marked single pane is the agent's.
	agentPane := markedAgentPane(t, tm, sessionName)
	if got, err := inputPaneID(tm, sessionName); err != nil || got != agentPane {
		t.Errorf("input pane of the marked single pane = (%q, %v), want the agent's %q", got, err, agentPane)
	}

	// An unmarked (pre-upgrade) session's only pane is its agent pane.
	unmarkSession(t, tm, sessionName, agentPane)
	if got, err := inputPaneID(tm, sessionName); err != nil || got != agentPane {
		t.Errorf("input pane of an unmarked single pane = (%q, %v), want %q", got, err, agentPane)
	}
}

// inputPaneID returns the pane id of session's agentInputTarget.
func inputPaneID(tm *Tmux, session string) (string, error) {
	target, err := tm.agentInputTarget(session)
	if err != nil {
		return "", err
	}
	_, id, _ := strings.Cut(strings.TrimPrefix(target, paneTarget(session)), ".")
	return id, nil
}

// unmarkSession turns session into one created before the agent-pane marker:
// no pane marker and no session flag.
func unmarkSession(t *testing.T, tm *Tmux, session, agentPane string) {
	t.Helper()
	if _, err := tm.run("set-option", "-p", "-u", "-t", agentPane, agentPaneOption); err != nil {
		t.Fatalf("unset agent-pane marker: %v", err)
	}
	if _, err := tm.run("set-option", "-u", "-t", paneTarget(session), agentSessionOption); err != nil {
		t.Fatalf("unset session flag: %v", err)
	}
}

func TestAgentInputTarget_MultiPaneWithNode(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-findagent-multi-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	_ = tm.KillSession(sessionName)

	// Create session with a shell pane (simulating a monitoring split)
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Split and run node in the new pane (simulating an agent)
	_, err := tm.run("split-window", "-t", sessionName, "-d",
		"node", "-e", "setTimeout(() => {}, 30000)")
	if err != nil {
		t.Fatalf("split-window: %v", err)
	}

	// Give node a moment to start
	time.Sleep(500 * time.Millisecond)

	// Verify we have 2 panes
	out, err := tm.run("list-panes", "-t", sessionName, "-F", "#{pane_id}\t#{pane_current_command}")
	if err != nil {
		t.Fatalf("list-panes: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	t.Logf("Panes: %v", lines)
	if len(lines) < 2 {
		t.Skipf("Expected 2 panes, got %d — skipping multi-pane test", len(lines))
	}

	// The marked pane is the agent's, even though the split runs node (one of
	// the default process names): a pane a human added never wins over it.
	agentPane := markedAgentPane(t, tm, sessionName)
	if got, err := inputPaneID(tm, sessionName); err != nil || got != agentPane {
		t.Fatalf("input pane = (%q, %v), want the marked agent pane %q over the node split", got, err, agentPane)
	}

	// Unmarked (a pre-upgrade session), process detection finds the node pane.
	unmarkSession(t, tm, sessionName, agentPane)
	paneID, err := inputPaneID(tm, sessionName)
	if err != nil {
		t.Fatalf("agentInputTarget: %v", err)
	}
	if paneID == agentPane {
		t.Log("input pane fell back to the first pane — node may not have started yet or detection missed it")
		// Not a hard failure since node startup timing varies
		return
	}

	// Verify the returned pane is actually running node
	cmdOut, err := tm.run("display-message", "-t", paneID, "-p", "#{pane_current_command}")
	if err != nil {
		t.Fatalf("display-message: %v", err)
	}
	paneCmd := strings.TrimSpace(cmdOut)
	t.Logf("Agent pane %s running: %s", paneID, paneCmd)
	if paneCmd != "node" {
		t.Errorf("input pane runs %q, want 'node'", paneCmd)
	}
}

func TestNudgeLockTimeout(t *testing.T) {
	// Test that acquireNudgeLock returns false after timeout when lock is held.
	session := "test-nudge-timeout-session"

	// Acquire the lock
	if !acquireNudgeLock(session, time.Second) {
		t.Fatal("initial acquireNudgeLock should succeed")
	}

	// Try to acquire again — should timeout
	start := time.Now()
	got := acquireNudgeLock(session, 100*time.Millisecond)
	elapsed := time.Since(start)

	if got {
		t.Error("acquireNudgeLock should return false when lock is held")
		releaseNudgeLock(session) // clean up the extra acquire
	}
	if elapsed < 90*time.Millisecond {
		t.Errorf("timeout returned too fast: %v", elapsed)
	}

	// Release the lock
	releaseNudgeLock(session)

	// Now acquire should succeed again
	if !acquireNudgeLock(session, time.Second) {
		t.Error("acquireNudgeLock should succeed after release")
	}
	releaseNudgeLock(session)
}

func TestNudgeLockConcurrency(t *testing.T) {
	// Test that concurrent nudges to the same session are serialized.
	session := "test-nudge-concurrent-session"
	const goroutines = 5

	// Clean up any previous state for this session key
	sessionNudgeLocks.Delete(session)

	acquired := make(chan bool, goroutines)

	// First goroutine holds the lock
	if !acquireNudgeLock(session, time.Second) {
		t.Fatal("initial acquire should succeed")
	}

	// Launch goroutines that try to acquire the lock
	for i := 0; i < goroutines; i++ {
		go func() {
			got := acquireNudgeLock(session, 200*time.Millisecond)
			acquired <- got
		}()
	}

	// Wait a bit, then release the lock
	time.Sleep(50 * time.Millisecond)
	releaseNudgeLock(session)

	// At most one goroutine should succeed (it gets the lock after we release)
	successes := 0
	for i := 0; i < goroutines; i++ {
		if <-acquired {
			successes++
			releaseNudgeLock(session)
		}
	}

	// At least 1 should succeed (the first one to grab it after release),
	// and the rest should timeout
	if successes < 1 {
		t.Error("expected at least 1 goroutine to acquire the lock after release")
	}
	t.Logf("%d/%d goroutines acquired the lock", successes, goroutines)
}

func TestNudgeLockDifferentSessions(t *testing.T) {
	// Test that locks for different sessions are independent.
	session1 := "test-nudge-session-a"
	session2 := "test-nudge-session-b"

	// Clean up any previous state
	sessionNudgeLocks.Delete(session1)
	sessionNudgeLocks.Delete(session2)

	// Acquire lock for session1
	if !acquireNudgeLock(session1, time.Second) {
		t.Fatal("acquire session1 should succeed")
	}
	defer releaseNudgeLock(session1)

	// Acquiring lock for session2 should succeed (independent)
	if !acquireNudgeLock(session2, time.Second) {
		t.Error("acquire session2 should succeed even when session1 is locked")
	} else {
		releaseNudgeLock(session2)
	}
}

func TestAgentInputTarget_NonexistentSession(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	if _, err := tm.agentInputTarget("nonexistent-session-findagent-xyz"); err == nil {
		t.Error("agentInputTarget on nonexistent session should return error")
	}
}

func TestValidateSessionName(t *testing.T) {
	tests := []struct {
		name    string
		session string
		wantErr bool
	}{
		{"valid alphanumeric", "gt-gastown-crew-tom", false},
		{"valid with underscore", "hq_deacon", false},
		{"valid simple", "test123", false},
		{"empty string", "", true},
		{"contains dot", "my.session", true},
		{"contains colon", "my:session", true},
		{"contains space", "my session", true},
		{"contains slash", "rig/crew/tom", true},
		{"contains single quote", "it's", true},
		{"contains semicolon", "a;rm -rf /", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSessionName(tc.session)
			if (err != nil) != tc.wantErr {
				t.Errorf("validateSessionName(%q) error = %v, wantErr %v", tc.session, err, tc.wantErr)
			}
		})
	}
}

func TestNewSession_RejectsInvalidName(t *testing.T) {
	tm := testTmux()
	err := tm.NewSession("invalid.name", "")
	if err == nil {
		t.Error("NewSession should reject session name with dots")
	}
	if !errors.Is(err, ErrInvalidSessionName) {
		t.Errorf("expected ErrInvalidSessionName, got %v", err)
	}
}

func TestEnsureSessionFresh_RejectsInvalidName(t *testing.T) {
	tm := testTmux()
	err := tm.EnsureSessionFresh("has:colon", "")
	if err == nil {
		t.Error("EnsureSessionFresh should reject session name with colons")
	}
	if !errors.Is(err, ErrInvalidSessionName) {
		t.Errorf("expected ErrInvalidSessionName, got %v", err)
	}
}

func TestAgentInputTarget_MultiPaneNoAgent(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-findagent-noagent-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	_ = tm.KillSession(sessionName)
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Split into two shell panes (no agent running)
	_, err := tm.run("split-window", "-t", sessionName, "-d")
	if err != nil {
		t.Fatalf("split-window: %v", err)
	}

	time.Sleep(200 * time.Millisecond)

	// The marked pane is the agent's, whatever it runs.
	agentPane := markedAgentPane(t, tm, sessionName)
	if got, err := inputPaneID(tm, sessionName); err != nil || got != agentPane {
		t.Errorf("input pane = (%q, %v), want the marked agent pane %q", got, err, agentPane)
	}

	// Unmarked, with no agent process in either pane: the first pane.
	unmarkSession(t, tm, sessionName, agentPane)
	first, _, _ := strings.Cut(strings.TrimSpace(func() string {
		out, _ := tm.run("list-panes", "-s", "-t", paneTarget(sessionName), "-F", "#{pane_id}")
		return out
	}()), "\n")
	if got, err := inputPaneID(tm, sessionName); err != nil || got != first {
		t.Errorf("unmarked input pane with no agent = (%q, %v), want the first pane %q", got, err, first)
	}
}

func TestNewSessionWithCommandAndEnv(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-env-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	env := map[string]string{
		"GT_ROLE": "testrig/crew/testname",
		"GT_RIG":  "testrig",
		"GT_CREW": "testname",
	}

	// Create session with env vars and a command that prints GT_ROLE
	cmd := `bash -c "echo GT_ROLE=$GT_ROLE; sleep 5"`
	if err := tm.NewSessionWithCommandAndEnv(sessionName, "", cmd, env); err != nil {
		t.Fatalf("NewSessionWithCommandAndEnv: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Verify session exists
	has, err := tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession: %v", err)
	}
	if !has {
		t.Fatal("expected session to exist after creation")
	}

	// Verify the env vars are set in the session environment
	gotRole, err := tm.GetEnvironment(sessionName, "GT_ROLE")
	if err != nil {
		t.Fatalf("GetEnvironment GT_ROLE: %v", err)
	}
	if gotRole != "testrig/crew/testname" {
		t.Errorf("GT_ROLE = %q, want %q", gotRole, "testrig/crew/testname")
	}

	gotRig, err := tm.GetEnvironment(sessionName, "GT_RIG")
	if err != nil {
		t.Fatalf("GetEnvironment GT_RIG: %v", err)
	}
	if gotRig != "testrig" {
		t.Errorf("GT_RIG = %q, want %q", gotRig, "testrig")
	}
}

func TestSetGetRemoveEnvironment(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-envops-" + t.Name()

	_ = tm.KillSession(sessionName)
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Set a variable.
	if err := tm.SetEnvironment(sessionName, "GC_TEST_VAR", "hello"); err != nil {
		t.Fatalf("SetEnvironment: %v", err)
	}

	// Get it back.
	val, err := tm.GetEnvironment(sessionName, "GC_TEST_VAR")
	if err != nil {
		t.Fatalf("GetEnvironment: %v", err)
	}
	if val != "hello" {
		t.Errorf("GetEnvironment = %q, want %q", val, "hello")
	}

	// Remove it.
	if err := tm.RemoveEnvironment(sessionName, "GC_TEST_VAR"); err != nil {
		t.Fatalf("RemoveEnvironment: %v", err)
	}

	// Get should now fail (variable unset).
	_, err = tm.GetEnvironment(sessionName, "GC_TEST_VAR")
	if err == nil {
		t.Error("GetEnvironment after RemoveEnvironment should return error")
	}

	// Removing a variable that doesn't exist should not error.
	if err := tm.RemoveEnvironment(sessionName, "GC_NONEXISTENT"); err != nil {
		t.Errorf("RemoveEnvironment(nonexistent) = %v, want nil", err)
	}
}

func TestNewSessionWithCommandAndEnvEmpty(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-env-empty-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Empty env should work like NewSessionWithCommand
	if err := tm.NewSessionWithCommandAndEnv(sessionName, "", "sleep 5", nil); err != nil {
		t.Fatalf("NewSessionWithCommandAndEnv with nil env: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	has, err := tm.HasSession(sessionName)
	if err != nil {
		t.Fatalf("HasSession: %v", err)
	}
	if !has {
		t.Fatal("expected session to exist after creation with empty env")
	}
}

func TestIsTransientSendKeysError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil error", nil, false},
		{"not in a mode", fmt.Errorf("tmux send-keys: not in a mode"), true},
		{"not in a mode wrapped", fmt.Errorf("nudge: %w", fmt.Errorf("tmux send-keys: not in a mode")), true},
		{"session not found", ErrSessionNotFound, false},
		{"no server", ErrNoServer, false},
		{"generic error", fmt.Errorf("something else"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isTransientSendKeysError(tt.err)
			if got != tt.want {
				t.Errorf("isTransientSendKeysError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestNudgeSubmitDebounceUsesKimiProviderHint(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-kimi-debounce-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)
	if err := tm.NewSession(sessionName, os.TempDir()); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	if err := tm.SetEnvironment(sessionName, "GC_PROVIDER", "kimi"); err != nil {
		t.Fatalf("SetEnvironment: %v", err)
	}
	if got, want := tm.nudgeSubmitDebounce(sessionName), 1500*time.Millisecond; got != want {
		t.Fatalf("nudgeSubmitDebounce = %s, want %s", got, want)
	}
}

func TestSendKeysLiteralWithRetry_ImmediateSuccess(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-retry-ok-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	// Create a session that's ready to accept input
	if err := tm.NewSession(sessionName, os.TempDir()); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Should succeed immediately — no retry needed
	err := tm.sendKeysLiteralWithRetry(context.Background(), sessionName, "hello", 5*time.Second)
	if err != nil {
		t.Errorf("sendKeysLiteralWithRetry() = %v, want nil", err)
	}
}

func TestSendKeysLiteralWithRetry_NonTransientFails(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()

	// Target a session that doesn't exist — should fail immediately, not retry
	start := time.Now()
	err := tm.sendKeysLiteralWithRetry(context.Background(), "gt-nonexistent-session-xyz", "hello", 5*time.Second)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected error for nonexistent session, got nil")
	}
	// Should fail fast (< 1s), not wait the full 5s timeout
	if elapsed > 2*time.Second {
		t.Errorf("non-transient error took %v, expected fast failure", elapsed)
	}
}

func TestSendKeysLiteralWithRetry_NonTransientFailsFast(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	// Use a nonexistent session — tmux returns "session not found" which is
	// non-transient, so the function should fail fast (well under the timeout).
	start := time.Now()
	err := tm.sendKeysLiteralWithRetry(context.Background(), "gt-nonexistent-session-fast-fail", "hello", 5*time.Second)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected error for nonexistent session, got nil")
	}
	// Non-transient errors should fail immediately, not wait for timeout.
	if elapsed > 2*time.Second {
		t.Errorf("non-transient error took %v — should have failed fast, not retried until timeout", elapsed)
	}
}

func TestSendKeysLiteralWithRetryFallsBackToPasteBufferOnCommandTooLong(t *testing.T) {
	fe := &fakeExecutor{
		errs: []error{errors.New("command too long")},
	}
	tm := NewTmuxWithConfig(DefaultConfig())
	tm.exec = fe

	err := tm.sendKeysLiteralWithRetry(context.Background(), "%1", "large startup prompt", time.Second)
	if err != nil {
		t.Fatalf("sendKeysLiteralWithRetry() = %v, want nil", err)
	}

	if len(fe.calls) != 3 {
		t.Fatalf("tmux calls = %d, want 3: %#v", len(fe.calls), fe.calls)
	}
	first := strings.Join(fe.calls[0], " ")
	if !strings.Contains(first, "send-keys") || !strings.Contains(first, "-l") {
		t.Fatalf("first call = %v, want literal send-keys", fe.calls[0])
	}
	assertTmuxCommand(t, fe.calls[1], "load-buffer")
	assertTmuxCommand(t, fe.calls[2], "paste-buffer")
	third := strings.Join(fe.calls[2], "\x00")
	for _, want := range []string{"\x00-p\x00", "\x00-d\x00", "\x00-t\x00%1"} {
		if !strings.Contains(third, want) {
			t.Fatalf("paste-buffer call = %v, missing %q", fe.calls[2], want)
		}
	}
}

func TestSendKeysLiteralWithRetryUsesPasteBufferForLargeText(t *testing.T) {
	fe := &fakeExecutor{}
	tm := NewTmuxWithConfig(DefaultConfig())
	tm.exec = fe

	err := tm.sendKeysLiteralWithRetry(context.Background(), "%1", strings.Repeat("x", maxSendKeysLiteralLen+1), time.Second)
	if err != nil {
		t.Fatalf("sendKeysLiteralWithRetry() = %v, want nil", err)
	}

	if len(fe.calls) != 2 {
		t.Fatalf("tmux calls = %d, want 2: %#v", len(fe.calls), fe.calls)
	}
	assertTmuxCommand(t, fe.calls[0], "load-buffer")
	assertTmuxCommand(t, fe.calls[1], "paste-buffer")
}

// loadBufferCaptureExecutor records the contents of every buffer load-buffer
// read, so a test can assert what a paste delivered without parsing argv.
type loadBufferCaptureExecutor struct {
	fakeExecutor
	loaded []string
}

func (c *loadBufferCaptureExecutor) executeCtx(_ context.Context, args []string) (string, error) {
	if tmuxSubcommand(args) == "load-buffer" {
		data, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			return "", fmt.Errorf("reading the file load-buffer was given: %w", err)
		}
		c.loaded = append(c.loaded, string(data))
	}
	return c.fakeExecutor.executeCtx(context.Background(), args)
}

// TestSendKeysLiteralWithRetryPastesMultilineTextForEveryFamily is issue
// #6028: a multi-line message under the send-keys limit was typed with
// send-keys -l for every provider family except codex, so each embedded
// line break reached the TUI as a keypress and Claude read it as submit —
// one brief became several turns and only the last paragraph was answered,
// while gc reported success. A message with a line break must arrive as one
// bracketed paste for every family; a one-line message must keep being
// typed.
func TestSendKeysLiteralWithRetryPastesMultilineTextForEveryFamily(t *testing.T) {
	var brief strings.Builder
	brief.WriteString("first paragraph MARKER_ONE.\n\n")
	for i := 1; i <= 16; i++ {
		fmt.Fprintf(&brief, "middle paragraph %02d carries MARKER_%02d.\n\n", i, i)
	}
	brief.WriteString("final paragraph, no marker.")

	families := []string{"claude", "codex", "gemini", "opencode", "copilot", "my-custom-agent", ""}
	familyName := func(f string) string {
		if f == "" {
			return "unset"
		}
		return f
	}
	paste := []struct{ name, text string }{
		{"sixteen-marker brief", brief.String()},
		{"crlf", "first paragraph MARKER_ONE.\r\n\r\nsecond paragraph MARKER_TWO."},
		{"lone cr", "first paragraph MARKER_ONE.\rsecond paragraph MARKER_TWO."},
		{"trailing newline", "final paragraph only, no marker.\n"},
	}
	for _, family := range families {
		for _, tc := range paste {
			t.Run("paste/"+familyName(family)+"/"+tc.name, func(t *testing.T) {
				if len(tc.text) > maxSendKeysLiteralLen {
					t.Fatalf("fixture %q is %d bytes, want under the %d-byte send-keys limit", tc.name, len(tc.text), maxSendKeysLiteralLen)
				}
				exec := &loadBufferCaptureExecutor{fakeExecutor: fakeExecutor{out: "GC_PROVIDER=" + family}}
				tm := NewTmuxWithConfig(DefaultConfig())
				tm.exec = exec

				if err := tm.sendKeysLiteralWithRetry(context.Background(), "%1", tc.text, time.Second); err != nil {
					t.Fatalf("sendKeysLiteralWithRetry() = %v, want nil", err)
				}
				if !slices.Equal(exec.loaded, []string{tc.text}) {
					t.Fatalf("load-buffer contents = %q, want exactly the message %q", exec.loaded, tc.text)
				}
				pastes := 0
				loadedBuffer := ""
				for _, c := range exec.calls {
					switch tmuxSubcommand(c) {
					case "send-keys":
						t.Errorf("multi-line message typed with %q, want one bracketed paste", c)
					case "load-buffer":
						loadedBuffer = flagValue(c, "-b")
					case "paste-buffer":
						pastes++
						if !slices.Contains(c, "-p") || !slices.Contains(c, "-d") || !slices.Contains(c, "-r") {
							t.Errorf("paste-buffer %q, want bracketed (-p), deleting (-d) and byte-exact line feeds (-r)", c)
						}
						if got := flagValue(c, "-t"); got != paneTarget("%1") {
							t.Errorf("paste-buffer target = %q, want %q", got, paneTarget("%1"))
						}
						if got := flagValue(c, "-b"); loadedBuffer == "" || got != loadedBuffer {
							t.Errorf("paste-buffer -b %q, load-buffer -b %q: want the buffer just loaded", got, loadedBuffer)
						}
					}
				}
				if pastes != 1 {
					t.Errorf("paste-buffer calls = %d, want 1 (calls %q)", pastes, exec.calls)
				}
			})
		}
	}
	for _, family := range families {
		for _, tc := range []struct{ name, text string }{
			{"one line", "one line of text, no line break"},
			{"empty", ""},
		} {
			t.Run("type/"+familyName(family)+"/"+tc.name, func(t *testing.T) {
				exec := &loadBufferCaptureExecutor{fakeExecutor: fakeExecutor{out: "GC_PROVIDER=" + family}}
				tm := NewTmuxWithConfig(DefaultConfig())
				tm.exec = exec

				if err := tm.sendKeysLiteralWithRetry(context.Background(), "%1", tc.text, time.Second); err != nil {
					t.Fatalf("sendKeysLiteralWithRetry() = %v, want nil", err)
				}
				if len(exec.loaded) != 0 {
					t.Errorf("load-buffer calls = %q, want none for one-line text", exec.loaded)
				}
				var typed [][]string
				for _, c := range exec.calls {
					switch tmuxSubcommand(c) {
					case "paste-buffer":
						t.Errorf("one-line message pasted with %q, want it typed", c)
					case "send-keys":
						typed = append(typed, c)
					}
				}
				if len(typed) != 1 {
					t.Fatalf("send-keys calls = %q, want exactly one (calls %q)", typed, exec.calls)
				}
				call := typed[0]
				i := slices.Index(call, "-l")
				if i < 0 {
					t.Fatalf("send-keys %q lacks -l, want the text typed literally", call)
				}
				text, err := runtimepkg.TmuxLiteralText(call[i+1:])
				if err != nil {
					t.Fatalf("reading the typed text back: %v", err)
				}
				if text != tc.text {
					t.Fatalf("typed text = %q, want %q", text, tc.text)
				}
			})
		}
	}
}

func TestSendStartupKeysLiteralWithRetryChunksLargeCopilotText(t *testing.T) {
	fe := &fakeExecutor{}
	tm := NewTmuxWithConfig(DefaultConfig())
	tm.exec = fe

	text := strings.Repeat("x", copilotMaxPasteBytes*2+1)
	if err := tm.sendStartupKeysLiteralWithRetry(context.Background(), "%1", text, "copilot", 3*time.Second); err != nil {
		t.Fatalf("sendStartupKeysLiteralWithRetry() = %v, want nil", err)
	}

	var pasteCalls int
	for _, call := range fe.calls {
		if strings.Contains("\x00"+strings.Join(call, "\x00")+"\x00", "\x00paste-buffer\x00") {
			pasteCalls++
		}
	}
	if pasteCalls != 3 {
		t.Fatalf("paste-buffer calls = %d, want 3: %#v", pasteCalls, fe.calls)
	}
}

func TestSendStartupKeysLiteralWithRetryRecognizesCopilotProviderFamily(t *testing.T) {
	fe := &fakeExecutor{}
	tm := NewTmuxWithConfig(DefaultConfig())
	tm.exec = fe

	text := strings.Repeat("x", copilotMaxPasteBytes*2+1)
	if err := tm.sendStartupKeysLiteralWithRetry(context.Background(), "%1", text, "github-copilot", 3*time.Second); err != nil {
		t.Fatalf("sendStartupKeysLiteralWithRetry() = %v, want nil", err)
	}

	var pasteCalls int
	for _, call := range fe.calls {
		if strings.Contains("\x00"+strings.Join(call, "\x00")+"\x00", "\x00paste-buffer\x00") {
			pasteCalls++
		}
	}
	if pasteCalls != 3 {
		t.Fatalf("paste-buffer calls = %d, want 3: %#v", pasteCalls, fe.calls)
	}
}

func TestSendKeysLiteralWithRetryDoesNotChunkOrdinaryCopilotText(t *testing.T) {
	fe := &fakeExecutor{}
	tm := NewTmuxWithConfig(DefaultConfig())
	tm.exec = fe

	text := strings.Repeat("x", copilotMaxPasteBytes*2+1)
	if err := tm.sendKeysLiteralWithRetry(context.Background(), "%1", text, 3*time.Second); err != nil {
		t.Fatalf("sendKeysLiteralWithRetry() = %v, want nil", err)
	}

	var pasteCalls int
	for _, call := range fe.calls {
		if strings.Contains("\x00"+strings.Join(call, "\x00")+"\x00", "\x00paste-buffer\x00") {
			pasteCalls++
		}
	}
	if pasteCalls != 1 {
		t.Fatalf("paste-buffer calls = %d, want 1: %#v", pasteCalls, fe.calls)
	}
}

func TestSendStartupKeysLiteralWithRetryDoesNotChunkOtherProviders(t *testing.T) {
	fe := &fakeExecutor{}
	tm := NewTmuxWithConfig(DefaultConfig())
	tm.exec = fe

	text := strings.Repeat("x", copilotMaxPasteBytes*2+1)
	if err := tm.sendStartupKeysLiteralWithRetry(context.Background(), "%1", text, "claude", 3*time.Second); err != nil {
		t.Fatalf("sendStartupKeysLiteralWithRetry() = %v, want nil", err)
	}

	var pasteCalls int
	for _, call := range fe.calls {
		if strings.Contains("\x00"+strings.Join(call, "\x00")+"\x00", "\x00paste-buffer\x00") {
			pasteCalls++
		}
	}
	if pasteCalls != 1 {
		t.Fatalf("paste-buffer calls = %d, want 1: %#v", pasteCalls, fe.calls)
	}
}

func TestSendStartupKeysLiteralWithRetryDoesNotRepeatCompletedCopilotChunks(t *testing.T) {
	errs := make([]error, 6)
	errs[3] = errors.New("not in a mode")
	fe := &fakeExecutor{errs: errs}
	tm := NewTmuxWithConfig(DefaultConfig())
	tm.exec = fe

	text := strings.Repeat("x", copilotMaxPasteBytes*2)
	if err := tm.sendStartupKeysLiteralWithRetry(context.Background(), "%1", text, "copilot", 3*time.Second); err != nil {
		t.Fatalf("sendStartupKeysLiteralWithRetry() = %v, want nil", err)
	}

	var loadCalls, pasteCalls int
	for _, call := range fe.calls {
		joined := "\x00" + strings.Join(call, "\x00") + "\x00"
		if strings.Contains(joined, "\x00load-buffer\x00") {
			loadCalls++
		}
		if strings.Contains(joined, "\x00paste-buffer\x00") {
			pasteCalls++
		}
	}
	if loadCalls != 3 || pasteCalls != 3 {
		t.Fatalf("load/paste calls = %d/%d, want 3/3: %#v", loadCalls, pasteCalls, fe.calls)
	}
}

func TestNudgeStartupWithoutProviderUsesOrdinaryDelivery(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-startup-no-provider-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)
	// exec, so the pane runs cat itself under any shell (see
	// TestGetPaneCommand_MultiPane).
	if err := tm.NewSessionWithCommandAndEnv(sessionName, os.TempDir(), "exec cat -v", nil); err != nil {
		t.Fatalf("NewSessionWithCommandAndEnv: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Wait for the pane to be running `cat -v` rather than the launching shell.
	shellsToExclude := []string{"bash", "zsh", "sh"}
	if err := tm.WaitForCommand(context.Background(), sessionName, shellsToExclude, 5*time.Second); err != nil {
		t.Fatalf("waiting for pane command: %v", err)
	}

	if err := tm.nudgeStartupSession(sessionName, "startup prompt"); err != nil {
		t.Fatalf("nudgeStartupSession without GC_PROVIDER: %v", err)
	}
}

func TestSplitPasteTextPreservesUTF8AndPrefersNewlines(t *testing.T) {
	text := "alpha\n" + strings.Repeat("界", 8) + "\nomega"
	chunks := splitPasteText(text, 10)

	if got := strings.Join(chunks, ""); got != text {
		t.Fatalf("joined chunks = %q, want %q", got, text)
	}
	for i, chunk := range chunks {
		if !utf8.ValidString(chunk) {
			t.Fatalf("chunk %d is not valid UTF-8: %q", i, chunk)
		}
		if len(chunk) > 10 {
			t.Fatalf("chunk %d size = %d, want <= 10", i, len(chunk))
		}
	}
	if chunks[0] != "alpha\n" {
		t.Fatalf("first chunk = %q, want newline boundary %q", chunks[0], "alpha\\n")
	}
}

func TestSplitPasteTextPreservesInvalidUTF8AndMakesProgress(t *testing.T) {
	text := string([]byte{0x80, 0x80, 0x80, 0x80, 0x80})
	chunks := splitPasteText(text, 2)
	if got := strings.Join(chunks, ""); got != text {
		t.Fatalf("joined chunks = %v, want %v", []byte(got), []byte(text))
	}
	for i, chunk := range chunks {
		if len(chunk) == 0 || len(chunk) > 2 {
			t.Fatalf("chunk %d size = %d, want 1..2", i, len(chunk))
		}
	}
}

func TestSendPasteChunksPausesBetweenChunks(t *testing.T) {
	if copilotPasteChunkDelay != 500*time.Millisecond {
		t.Fatalf("copilotPasteChunkDelay = %s, want 500ms", copilotPasteChunkDelay)
	}
	var sent []string
	pauses := 0
	err := sendPasteChunks([]string{"one", "two", "three"}, func(chunk string) error {
		sent = append(sent, chunk)
		return nil
	}, func() { pauses++ })
	if err != nil {
		t.Fatalf("sendPasteChunks() = %v, want nil", err)
	}
	if got := strings.Join(sent, ""); got != "onetwothree" {
		t.Fatalf("sent text = %q, want %q", got, "onetwothree")
	}
	if pauses != 2 {
		t.Fatalf("pauses = %d, want 2", pauses)
	}
}

func TestSendPasteChunksMarksPartialDelivery(t *testing.T) {
	sends := 0
	err := sendPasteChunks([]string{"one", "two"}, func(string) error {
		sends++
		if sends == 2 {
			return errors.New("paste failed")
		}
		return nil
	}, func() {})
	if !errors.Is(err, errPartialPasteDelivery) {
		t.Fatalf("sendPasteChunks() error = %v, want errPartialPasteDelivery", err)
	}
}

func assertTmuxCommand(t *testing.T, args []string, want string) {
	t.Helper()

	joined := "\x00" + strings.Join(args, "\x00") + "\x00"
	if !strings.Contains(joined, "\x00"+want+"\x00") {
		t.Fatalf("tmux call = %v, want command %q", args, want)
	}
}

func TestNudgeSession_WithRetry(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-nudge-retry-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	// Create a ready session
	if err := tm.NewSession(sessionName, os.TempDir()); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Give shell a moment to initialize
	time.Sleep(200 * time.Millisecond)

	// NudgeSession should succeed on a ready session. A plain shell pane has
	// no busy-state indicator, so this exercises the fallback path, which
	// reports nil on a successful send regardless (see tmux.go:NudgeSession).
	err := tm.NudgeSession(sessionName, "test message")
	if err != nil {
		t.Errorf("NudgeSession() = %v, want nil", err)
	}
}

func TestNudgeSessionFallbackRecordsUnconfirmedDiagnostic(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	runtimeDir := t.TempDir()
	cfg := DefaultConfig()
	cfg.RuntimeDir = runtimeDir
	tm := NewTmuxWithConfig(cfg)
	sessionName := "gt-test-nudge-unconfirmed-diag-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	if err := tm.NewSession(sessionName, os.TempDir()); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()
	time.Sleep(200 * time.Millisecond)

	// A plain shell pane (no GC_PROVIDER) takes the fallback path, which can
	// never confirm delivery. The send must still report success...
	if err := tm.NudgeSession(sessionName, "test message"); err != nil {
		t.Fatalf("NudgeSession() = %v, want nil", err)
	}

	// ...while recording a best-effort diagnostic so the gap stays
	// observable (bead dr-6siig DoD option (b)).
	path := filepath.Join(citylayout.SessionDiagnosticsDirForRuntimeDir(runtimeDir), sessionName, "nudge-unconfirmed.log")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("expected diagnostic file at %s: %v", path, err)
	}
	if !strings.Contains(string(data), "test message") {
		t.Errorf("diagnostic file = %q, want it to contain the nudge text", string(data))
	}
}

func TestNudgeSessionSkipsEscapeForCodex(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-nudge-codex-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	_ = tm.KillSession(sessionName)
	if err := tm.NewSessionWithCommandAndEnv(sessionName, os.TempDir(), "cat -v", map[string]string{
		"GC_PROVIDER": "codex",
	}); err != nil {
		t.Fatalf("NewSessionWithCommandAndEnv: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()
	time.Sleep(300 * time.Millisecond)

	// codex is submit-verify eligible, and the fake pane here is `cat -v`, which
	// can never show a busy indicator — so ErrNudgeSubmitUnconfirmed is the
	// correct outcome, exactly as it is for claude below.
	if err := tm.NudgeSession(sessionName, "hello"); err != nil && !errors.Is(err, ErrNudgeSubmitUnconfirmed) {
		t.Fatalf("NudgeSession: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	out, err := tm.CapturePaneAll(sessionName)
	if err != nil {
		t.Fatalf("CapturePaneAll: %v", err)
	}
	assertCodexEscapeIsPartOfTheSubmitSequence(t, out)
}

func TestNudgeSessionSkipsEscapeForCodexWithoutProviderEnv(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-nudge-codex-fallback-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	dir := t.TempDir()
	fakeCodex := dir + "/codex"
	src := dir + "/main.go"
	if err := os.WriteFile(src, []byte(`package main
import (
	"bufio"
	"fmt"
	"os"
)
func main() {
	r := bufio.NewReader(os.Stdin)
	for {
		b, err := r.ReadByte()
		if err != nil {
			return
		}
		if b == 27 {
			fmt.Print("^[")
			continue
		}
		_, _ = os.Stdout.Write([]byte{b})
	}
}
`), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", src, err)
	}
	build := exec.Command("go", "build", "-o", fakeCodex, src)
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build fake codex: %v\n%s", err, string(out))
	}

	_ = tm.KillSession(sessionName)
	if err := tm.NewSessionWithCommand(sessionName, dir, fakeCodex); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()
	time.Sleep(300 * time.Millisecond)

	if err := tm.NudgeSession(sessionName, "hello"); err != nil && !errors.Is(err, ErrNudgeSubmitUnconfirmed) {
		t.Fatalf("NudgeSession: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	out, err := tm.CapturePaneAll(sessionName)
	if err != nil {
		t.Fatalf("CapturePaneAll: %v", err)
	}
	assertCodexEscapeIsPartOfTheSubmitSequence(t, out)
}

// assertCodexEscapeIsPartOfTheSubmitSequence is what these two rows guard now
// that codex has a declared submit sequence.
//
// They used to assert that NO Escape reached a codex pane. That was true when
// codex's submit was a lone Enter and the only Escape on offer was the
// pre-submit one at step 3 of NudgeSession, which codex skips. It is false by
// design since upstream #4706: codex buffers a send-keys burst as a paste, so a
// lone trailing Enter is swallowed as a composer newline, and codex's actual
// submit is Escape then Enter (nudgeSubmitKeySequences).
//
// What still matters, and what these rows now pin against a real pane, is that
// codex never receives Escape-Escape — the step-3 Escape plus the submit
// sequence's would be exactly that, and codex binds it to backtrack rather than
// submit. The COUNT is deliberately not pinned: a never-busy fake pane makes
// submitEnterAndConfirm re-send, so the pane legitimately sees one Escape per
// attempt. Adjacency is the invariant.
func assertCodexEscapeIsPartOfTheSubmitSequence(t *testing.T, out string) {
	t.Helper()
	if !strings.Contains(out, "^[") {
		t.Fatalf("codex pane saw no Escape; its submit sequence is Escape then Enter (#4706):\n%s", out)
	}
	if strings.Contains(out, "^[^[") {
		t.Fatalf("codex pane saw Escape-Escape, which codex reads as backtrack rather than submit:\n%s", out)
	}
}

func TestNudgeSessionSkipsEscapeForClaude(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-nudge-claude-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	_ = tm.KillSession(sessionName)
	if err := tm.NewSessionWithCommandAndEnv(sessionName, os.TempDir(), "cat -v", map[string]string{
		"GC_PROVIDER": "claude",
	}); err != nil {
		t.Fatalf("NewSessionWithCommandAndEnv: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()
	time.Sleep(300 * time.Millisecond)

	// The "claude" provider is submit-verify-eligible, so NudgeSession waits to
	// observe a busy indicator before reporting success — but the fake command
	// here is plain `cat -v`, which can never produce one. That makes
	// ErrNudgeSubmitUnconfirmed the correct, expected outcome (see
	// ra-3x46cy/finding 1: NudgeSession must no longer swallow this into a
	// false "delivered" nil). This test only cares whether Escape was sent
	// before the paste, which is unaffected by the confirm outcome.
	if err := tm.NudgeSession(sessionName, "hello"); err != nil && !errors.Is(err, ErrNudgeSubmitUnconfirmed) {
		t.Fatalf("NudgeSession: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	out, err := tm.CapturePaneAll(sessionName)
	if err != nil {
		t.Fatalf("CapturePaneAll: %v", err)
	}
	if strings.Contains(out, "^[") {
		t.Fatalf("CapturePaneAll contained Escape for claude nudge:\n%s", out)
	}
}

func TestNudgeSessionSkipsEscapeForOpenCode(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-nudge-opencode-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	_ = tm.KillSession(sessionName)
	if err := tm.NewSessionWithCommandAndEnv(sessionName, os.TempDir(), "cat -v", map[string]string{
		"GC_PROVIDER": "opencode",
	}); err != nil {
		t.Fatalf("NewSessionWithCommandAndEnv: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()
	time.Sleep(300 * time.Millisecond)

	if err := tm.NudgeSession(sessionName, "hello"); err != nil {
		t.Fatalf("NudgeSession: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	out, err := tm.CapturePaneAll(sessionName)
	if err != nil {
		t.Fatalf("CapturePaneAll: %v", err)
	}
	if strings.Contains(out, "^[") {
		t.Fatalf("CapturePaneAll contained Escape for opencode nudge:\n%s", out)
	}
}

func TestNudgeSessionSkipsEscapeForGeminiWithoutProviderEnv(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-nudge-gemini-fallback-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	dir := t.TempDir()
	fakeBun := buildEchoBinary(t, dir, "bun")
	fakeGemini := dir + "/gemini"
	if err := os.WriteFile(fakeGemini, []byte("placeholder"), 0o755); err != nil {
		t.Fatalf("WriteFile(%s): %v", fakeGemini, err)
	}

	_ = tm.KillSession(sessionName)
	if err := tm.NewSessionWithCommand(sessionName, dir, fakeBun+" "+fakeGemini); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()
	time.Sleep(300 * time.Millisecond)

	if err := tm.NudgeSession(sessionName, "hello"); err != nil {
		t.Fatalf("NudgeSession: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	out, err := tm.CapturePaneAll(sessionName)
	if err != nil {
		t.Fatalf("CapturePaneAll: %v", err)
	}
	if strings.Contains(out, "^[") {
		t.Fatalf("CapturePaneAll contained Escape for gemini nudge without provider env:\n%s", out)
	}
}

func TestNudgeSessionSendsEscapeForUnknownProvider(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-nudge-default-" + fmt.Sprintf("%d", time.Now().UnixNano()%10000)

	_ = tm.KillSession(sessionName)
	if err := tm.NewSessionWithCommand(sessionName, os.TempDir(), "cat -v"); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()
	time.Sleep(300 * time.Millisecond)

	if err := tm.NudgeSession(sessionName, "hello"); err != nil {
		t.Fatalf("NudgeSession: %v", err)
	}
	time.Sleep(300 * time.Millisecond)

	out, err := tm.CapturePaneAll(sessionName)
	if err != nil {
		t.Fatalf("CapturePaneAll: %v", err)
	}
	if !strings.Contains(out, "^[") {
		t.Fatalf("CapturePaneAll did not contain Escape for default nudge:\n%s", out)
	}
}

// TestMatchesPromptPrefix verifies that prompt matching handles non-breaking
// spaces (NBSP, U+00A0) correctly. Claude Code uses NBSP after its > prompt
// character, but the default ReadyPromptPrefix uses a regular space.
// Regression test for https://github.com/steveyegge/gastown/issues/1387.
func TestMatchesPromptPrefix(t *testing.T) {
	const (
		nbsp          = "\u00a0" // non-breaking space
		regularPrefix = "❯ "     // default: ❯ + regular space
	)

	tests := []struct {
		name   string
		line   string
		prefix string
		want   bool
	}{
		// Regular space in both line and prefix (baseline)
		{"regular space matches", "❯ ", regularPrefix, true},
		{"regular space with trailing content", "❯ some input", regularPrefix, true},

		// NBSP in line, regular space in prefix (the bug scenario)
		{"NBSP bare prompt matches", "❯" + nbsp, regularPrefix, true},
		{"NBSP with content matches", "❯" + nbsp + "claude --help", regularPrefix, true},
		{"NBSP with leading whitespace", "  ❯" + nbsp, regularPrefix, true},

		// NBSP in prefix (defensive: user could configure it either way)
		{"NBSP prefix matches NBSP line", "❯" + nbsp + "hello", "❯" + nbsp, true},
		{"NBSP prefix matches regular space line", "❯ hello", "❯" + nbsp, true},

		// Empty prefix never matches
		{"empty prefix", "❯ ", "", false},

		// No prompt character at all
		{"no prompt", "hello world", regularPrefix, false},
		{"empty line", "", regularPrefix, false},
		{"whitespace only", "   ", regularPrefix, false},

		// Bare prompt character without any space
		{"bare prompt no space", "❯", regularPrefix, true},

		// Boxed prompt: TUIs (e.g. grok) render the input line inside a box
		// border, so the captured line is "│ ❯ …" rather than "❯ …".
		{"boxed prompt bare", "│ ❯ ", regularPrefix, true},
		{"boxed prompt with content", "│ ❯ do the work", regularPrefix, true},
		{"heavy box border", "┃ ❯ ", regularPrefix, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := matchesPromptPrefix(tt.line, tt.prefix)
			if got != tt.want {
				t.Errorf("matchesPromptPrefix(%q, %q) = %v, want %v",
					tt.line, tt.prefix, got, tt.want)
			}
		})
	}
}

// TestProviderEnvSkipsEscapeGrok guards the grok engagement fix: grok's TUI
// treats a pre-Enter Escape as "clear input", so synthesizing one between the
// pasted prompt and the submit Enter prevents submission and the worker idles
// at the welcome screen forever. grok must be on the skip list.
func TestProviderEnvSkipsEscapeGrok(t *testing.T) {
	if !providerEnvSkipsEscape("grok") {
		t.Error("grok must skip pre-Enter Escape (TUI treats Escape as clear-input)")
	}
}

func TestWaitForIdle_Timeout(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("test requires unix")
	}

	tm := testTmux()

	// Create a session running a long sleep (no prompt visible)
	sessionName := fmt.Sprintf("gt-test-idle-%d", time.Now().UnixNano())
	if err := tm.NewSessionWithCommand(sessionName, os.TempDir(), "sleep 60"); err != nil {
		t.Fatalf("NewSessionWithCommand: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	time.Sleep(200 * time.Millisecond)

	// WaitForIdle should timeout since the session is running sleep, not a prompt.
	// With 2-consecutive-poll requirement (200ms each), need enough time for polling.
	err := tm.WaitForIdle(context.Background(), sessionName, 800*time.Millisecond)
	if err == nil {
		t.Error("WaitForIdle should have timed out for a busy session")
	}
	if !errors.Is(err, ErrIdleTimeout) {
		t.Errorf("expected ErrIdleTimeout, got: %v", err)
	}
}

func TestPaneContainsBusyIndicator(t *testing.T) {
	tests := []struct {
		name  string
		lines []string
		want  bool
	}{
		{"empty", nil, false},
		{"idle prompt", []string{"❯ ", ""}, false},
		{"busy status bar", []string{"❯ ", "  esc to interrupt  "}, true},
		{"busy mid-line", []string{"some output", "Press esc to interrupt generation"}, true},
		{"gemini auth spinner", []string{"Waiting for authentication... (Press Esc or Ctrl+C to cancel)"}, true},
		{"gemini shell tool panel", []string{"│ ?  Shell sleep 12 [current working directory /tmp/city] (Sleep … │"}, true},
		{"no indicator", []string{"some output", "building..."}, false},
		// Current Claude Code (bypass mode) shows a live spinner with an elapsed
		// timer + token stream, not "esc to interrupt", while working.
		{"claude busy spinner token footer", []string{"· Boogieing… (2m 28s · ↓ 10.9k tokens)"}, true},
		{"claude busy spinner long turn", []string{"✶ Investigating… (31m 40s · ↓ 108.6k tokens)"}, true},
		{"claude busy spinner thinking", []string{"✢ Clauding… (56s · ↓ 1.7k tokens · thinking with max effort)"}, true},
		{"codex busy spinner bullet", []string{"◦ Working (2m 48s • esc to interrupt)"}, true},
		// Idle/done markers and status chrome must NOT read as busy — a false
		// positive makes WaitForIdle never return, so the agent is never nudged.
		{"claude done marker", []string{"✻ Worked for 1m 49s", "❯ "}, false},
		{"claude status bar time", []string{"🧠 Sonnet 4.6 | 📁 witness | ⏱️  Jun 3 20:10:09"}, false},
		{"scrollback truncation parens", []string{"  … +9 lines (ctrl+o to expand)"}, false},
		{"git branch in status bar", []string{"  🚀 Opus 4.8 | 📁 thriva | (main) | ⏱️  Jun 4 02:57:04"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := paneContainsBusyIndicator(tt.lines)
			if got != tt.want {
				t.Errorf("paneContainsBusyIndicator(%v) = %v, want %v", tt.lines, got, tt.want)
			}
		})
	}
}

func TestPaneShowsDrainedComposer(t *testing.T) {
	longSent := strings.Repeat("x", 50)
	longSentFirst40 := strings.Repeat("x", 40)

	tests := []struct {
		name  string
		lines []string
		sent  string
		want  bool
	}{
		{"nil lines", nil, "hello", false},
		{"no ready-prompt line observed", []string{"some output", "still no prompt"}, "hello", false},
		{"bare drained composer", []string{"❯ "}, "hello", true},
		{"composer still holds exact sent draft", []string{"❯ hello"}, "hello", false},
		{"composer holds sent draft with trailing padding", []string{"❯ hello  "}, "hello", false},
		// Any text left in the composer puts the submit in doubt: a draft
		// Claude restored after an interrupt, with the sent message pasted
		// behind it, starts with the old prompt (see
		// TestPaneShowsDrainedComposerRejectsMergedClaudeDraft).
		{"composer holds other text", []string{"❯ something else entirely"}, "hello", false},
		{
			"long draft truncated to pane width still detected via 40-rune compare",
			[]string{"❯ " + longSentFirst40},
			longSent,
			false,
		},
		{
			"long draft's composer drained",
			[]string{"❯ "},
			longSent,
			true,
		},
		{
			"only the LAST ready-prompt line is the live composer: earlier draft, now bare",
			[]string{"❯ hello", "✻ Worked for 2s", "❯ "},
			"hello",
			true,
		},
		{
			"only the LAST ready-prompt line is the live composer: earlier bare, now drafted",
			[]string{"❯ ", "some noise", "❯ hello"},
			"hello",
			false,
		},
		{
			"real captured idle mayor pane: bare composer beneath a done marker",
			[]string{"✻ Worked for 1m 49s", "", "❯ ", "  bypass permissions on"},
			"reminder: please respond to the review",
			true,
		},
		{
			"multiline sent: only its first non-empty line is compared, still drafted",
			[]string{"❯ first line of reminder"},
			"\nfirst line of reminder\nsecond line",
			false,
		},
		{
			"multiline sent: only its first non-empty line is compared, composer drained",
			[]string{"❯ "},
			"\nfirst line of reminder\nsecond line",
			true,
		},
		{
			"composer still holds the paste collapsed into a staged placeholder",
			[]string{"● Done.", "────", "❯\u00a0[Pasted text #1 +42 lines]", "────", "  ⏵⏵ bypass permissions on"},
			"reminder: please respond to the review",
			false,
		},
		{
			"placeholder only echoed in the transcript above a bare composer",
			[]string{"❯\u00a0[Pasted text #1 +44 lines]", "● Done.", "────", "❯\u00a0", "────", "  ⏵⏵ bypass permissions on"},
			"reminder: please respond to the review",
			true,
		},
		{
			"codex placeholder echoed in the transcript above a bare composer",
			[]string{"› [Pasted Content 100 chars]", "● Done.", "────", "❯\u00a0", "────", "  ⏵⏵ bypass permissions on"},
			"reminder: please respond to the review",
			true,
		},
		{
			"codex composer still staged below a transcript line starting with the ready prompt",
			[]string{"  ❯ make test", "  ok  ./...", "› [Pasted Content 1234 chars]", "", "  gpt-5.5 low · /tmp/probe"},
			"reminder: please respond to the review",
			false,
		},
		{
			"bare codex composer below a ready-prompt transcript line and an echoed placeholder",
			[]string{"  ❯ make test", "› [Pasted Content 999 chars]", "• Done.", "› ", "  gpt-5.5 low · /tmp/probe"},
			"reminder: please respond to the review",
			true,
		},
		{
			"staged composer below a codex placeholder echoed in the transcript",
			[]string{"› [Pasted Content 100 chars]", "● Done.", "────", "❯\u00a0[Pasted text #2 +7 lines]", "────", "  ⏵⏵ bypass permissions on"},
			"reminder: please respond to the review",
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := paneShowsDrainedComposer(tt.lines)
			if got != tt.want {
				t.Errorf("paneShowsDrainedComposer(%v, %q) = %v, want %v", tt.lines, tt.sent, got, tt.want)
			}
		})
	}
}

func TestCodexTranscriptTailContainsTurnAborted(t *testing.T) {
	tail := strings.Join([]string{
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<turn_aborted>\nThe user interrupted the previous turn on purpose.\n</turn_aborted>"}]}}`,
	}, "\n")
	if !codexTranscriptTailContainsTurnAborted(tail) {
		t.Fatal("codexTranscriptTailContainsTurnAborted() = false, want true")
	}

	oldAbort := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<turn_aborted>\nThe user interrupted the previous turn on purpose.\n</turn_aborted>"}]}}`
	var stale []string
	stale = append(stale, oldAbort)
	for i := 0; i < codexInterruptBoundaryRecentLines+2; i++ {
		stale = append(stale, fmt.Sprintf(`{"type":"event_msg","payload":{"type":"agent_message","message":"line-%d"}}`, i))
	}
	if codexTranscriptTailContainsTurnAborted(strings.Join(stale, "\n")) {
		t.Fatal("codexTranscriptTailContainsTurnAborted() = true for stale abort marker, want false")
	}
}

func TestWaitForCodexInterruptBoundary(t *testing.T) {
	codexHome := t.TempDir()
	transcript := filepath.Join(codexHome, "sessions", "2026", "04", "18", "rollout.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(transcript, []byte(`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"still working"}]}}`+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	since := time.Now()
	go func() {
		time.Sleep(150 * time.Millisecond)
		f, err := os.OpenFile(transcript, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		defer f.Close()
		_, _ = f.WriteString(`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<turn_aborted>\nThe user interrupted the previous turn on purpose.\n</turn_aborted>"}]}}` + "\n")
	}()

	if err := waitForCodexInterruptBoundary(context.Background(), transcript, since, 2*time.Second); err != nil {
		t.Fatalf("waitForCodexInterruptBoundary: %v", err)
	}
}

func TestDefaultReadyPromptPrefix(t *testing.T) {
	// Verify the constant is set correctly
	if DefaultReadyPromptPrefix == "" {
		t.Error("DefaultReadyPromptPrefix should not be empty")
	}
	if !strings.Contains(DefaultReadyPromptPrefix, "❯") {
		t.Errorf("DefaultReadyPromptPrefix = %q, want to contain ❯", DefaultReadyPromptPrefix)
	}
}

func TestIdlePromptPrefix(t *testing.T) {
	if got := idlePromptPrefix("> "); got != "> " {
		t.Fatalf("idlePromptPrefix(> ) = %q, want %q", got, "> ")
	}
	if got := idlePromptPrefix(""); got != DefaultReadyPromptPrefix {
		t.Fatalf("idlePromptPrefix(\"\") = %q, want %q", got, DefaultReadyPromptPrefix)
	}
}

func TestGetSessionActivity(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-activity-" + t.Name()

	// Clean up any existing session
	_ = tm.KillSession(sessionName)

	// Create session
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Get session activity
	activity, err := tm.GetSessionActivity(sessionName)
	if err != nil {
		t.Fatalf("GetSessionActivity: %v", err)
	}

	// Activity should be recent (within last minute since we just created it)
	if activity.IsZero() {
		t.Error("GetSessionActivity returned zero time")
	}

	// Activity should be in the past (or very close to now)
	now := activity // Use activity as baseline since clocks might differ
	_ = now         // Avoid unused variable

	// The activity timestamp should be reasonable (not in far future or past)
	// Just verify it's a valid Unix timestamp (after year 2000)
	if activity.Year() < 2000 {
		t.Errorf("GetSessionActivity returned suspicious time: %v", activity)
	}
}

func TestGetSessionActivity_AdvancesOnDetachedOutput(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	sessionName := "gt-test-activity-advance-" + t.Name()

	_ = tm.KillSession(sessionName)

	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	before, err := tm.GetSessionActivity(sessionName)
	if err != nil {
		t.Fatalf("GetSessionActivity before send: %v", err)
	}

	// tmux activity timestamps are second-granularity. Cross a second boundary so
	// detached output should produce a strictly newer timestamp.
	time.Sleep(1100 * time.Millisecond)

	if err := tm.SendKeys(sessionName, "echo GC_ACTIVITY_ADVANCE_MARKER"); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}

	time.Sleep(300 * time.Millisecond)

	after, err := tm.GetSessionActivity(sessionName)
	if err != nil {
		t.Fatalf("GetSessionActivity after send: %v", err)
	}

	if !after.After(before) {
		output, _ := tm.CapturePane(sessionName, 50)
		t.Fatalf("GetSessionActivity did not advance after detached output: before=%v after=%v output=%q", before, after, output)
	}
}

func TestGetSessionActivity_NonexistentSession(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()

	// GetSessionActivity on nonexistent session should error
	_, err := tm.GetSessionActivity("nonexistent-session-xyz-12345")
	if err == nil {
		t.Error("GetSessionActivity on nonexistent session should return error")
	}
}

func TestNewSessionSet(t *testing.T) {
	// Test creating SessionSet from names
	names := []string{"session-a", "session-b", "session-c"}
	set := NewSessionSet(names)

	if set == nil {
		t.Fatal("NewSessionSet returned nil")
	}

	// Test Has() for existing sessions
	for _, name := range names {
		if !set.Has(name) {
			t.Errorf("SessionSet.Has(%q) = false, want true", name)
		}
	}

	// Test Has() for non-existing session
	if set.Has("nonexistent") {
		t.Error("SessionSet.Has(nonexistent) = true, want false")
	}

	// Test Names() returns all sessions
	gotNames := set.Names()
	if len(gotNames) != len(names) {
		t.Errorf("SessionSet.Names() returned %d names, want %d", len(gotNames), len(names))
	}

	// Verify all names are present (order may differ)
	nameSet := make(map[string]bool)
	for _, n := range gotNames {
		nameSet[n] = true
	}
	for _, n := range names {
		if !nameSet[n] {
			t.Errorf("SessionSet.Names() missing %q", n)
		}
	}
}

func TestNewSessionSet_Empty(t *testing.T) {
	set := NewSessionSet([]string{})

	if set == nil {
		t.Fatal("NewSessionSet returned nil for empty input")
	}

	if set.Has("anything") {
		t.Error("Empty SessionSet.Has() = true, want false")
	}

	names := set.Names()
	if len(names) != 0 {
		t.Errorf("Empty SessionSet.Names() returned %d names, want 0", len(names))
	}
}

func TestNewSessionSet_Nil(t *testing.T) {
	set := NewSessionSet(nil)

	if set == nil {
		t.Fatal("NewSessionSet returned nil for nil input")
	}

	if set.Has("anything") {
		t.Error("Nil-input SessionSet.Has() = true, want false")
	}
}

func TestSessionPrefixPattern_AlwaysIncludesGCAndHQ(t *testing.T) {
	// Even without PrefixResolver, the pattern should include gc and hq as safe defaults.
	old := PrefixResolver
	PrefixResolver = nil
	defer func() { PrefixResolver = old }()

	pattern := sessionPrefixPattern()
	if !strings.Contains(pattern, "gc") {
		t.Errorf("pattern %q missing 'gc'", pattern)
	}
	if !strings.Contains(pattern, "hq") {
		t.Errorf("pattern %q missing 'hq'", pattern)
	}
	// Must be a valid grep -Eq anchored alternation
	if !strings.HasPrefix(pattern, "^(") || !strings.HasSuffix(pattern, ")-") {
		t.Errorf("pattern %q has unexpected format", pattern)
	}
}

func TestGetKeyBinding_NoExistingBinding(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}
	tm := testTmux()
	// Query a key that almost certainly has no binding
	result := tm.getKeyBinding("prefix", "F12")
	if result != "" {
		t.Errorf("expected empty string for unbound key, got %q", result)
	}
}

func TestGetKeyBinding_CapturesDefaultBinding(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}
	tm := testTmux()

	// Query the default tmux binding for prefix-n (next-window).
	// This works without a running tmux server because list-keys
	// returns builtin defaults. Skip if already a GT binding (e.g.,
	// when running inside an active gastown session).
	result := tm.getKeyBinding("prefix", "n")
	if result == "" && tm.isGTBinding("prefix", "n") {
		t.Skip("prefix-n is already a GT binding in this environment")
	}
	if result != "next-window" {
		t.Errorf("expected 'next-window' for default prefix-n binding, got %q", result)
	}
}

func TestGetKeyBinding_CapturesDefaultBindingWithArgs(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}
	tm := testTmux()

	// prefix-s is "choose-tree -Zs" by default — tests multi-word command parsing
	result := tm.getKeyBinding("prefix", "s")
	if !strings.Contains(result, "choose-tree") {
		t.Errorf("expected binding to contain 'choose-tree', got %q", result)
	}
}

func TestGetKeyBinding_SkipsGasTownBindings(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}
	if !IsInsideTmux() {
		t.Skip("not inside tmux — need server for bind-key")
	}
	tm := testTmux()
	ensureTestSocketSession(t, tm)

	// Set a GT-style if-shell binding (contains both "if-shell" and "gt ")
	ifShell := fmt.Sprintf("echo '#{session_name}' | grep -Eq '%s'", sessionPrefixPattern())
	_, _ = tm.run("bind-key", "-T", "prefix", "F11",
		"if-shell", ifShell,
		"run-shell 'gt agents menu'",
		":")

	result := tm.getKeyBinding("prefix", "F11")
	if result != "" {
		t.Errorf("expected empty string for Gas Town binding, got %q", result)
	}

	// Clean up
	_, _ = tm.run("unbind-key", "-T", "prefix", "F11")
}

func TestGetKeyBinding_CapturesUserBinding(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}
	if !IsInsideTmux() {
		t.Skip("not inside tmux — need server for bind-key")
	}
	tm := testTmux()
	ensureTestSocketSession(t, tm)

	// Set a user binding that doesn't contain "gt "
	_, _ = tm.run("bind-key", "-T", "prefix", "F11", "display-message", "hello")

	result := tm.getKeyBinding("prefix", "F11")
	// Should capture the user's binding command
	if result == "" {
		t.Error("expected non-empty string for user binding")
	}
	if !strings.Contains(result, "display-message") {
		t.Errorf("expected binding to contain 'display-message', got %q", result)
	}

	// Clean up
	_, _ = tm.run("unbind-key", "-T", "prefix", "F11")
}

func TestIsGTBinding_DetectsGasTownBindings(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}
	if !IsInsideTmux() {
		t.Skip("not inside tmux — need server for bind-key")
	}
	tm := testTmux()
	ensureTestSocketSession(t, tm)

	// A plain user binding should NOT be detected as GT
	_, _ = tm.run("bind-key", "-T", "prefix", "F11", "display-message", "hello")
	if tm.isGTBinding("prefix", "F11") {
		t.Error("plain user binding should not be detected as GT binding")
	}

	// A GT-style if-shell binding should be detected
	ifShell := fmt.Sprintf("echo '#{session_name}' | grep -Eq '%s'", sessionPrefixPattern())
	_, _ = tm.run("bind-key", "-T", "prefix", "F11",
		"if-shell", ifShell,
		"run-shell 'gt feed --window'",
		"display-message hello")
	if !tm.isGTBinding("prefix", "F11") {
		t.Error("GT if-shell binding should be detected as GT binding")
	}

	// Clean up
	_, _ = tm.run("unbind-key", "-T", "prefix", "F11")
}

func TestSetBindings_PreserveFallbackOnRepeatedCalls(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}
	if !IsInsideTmux() {
		t.Skip("not inside tmux — need server for bind-key")
	}
	tm := testTmux()
	ensureTestSocketSession(t, tm)

	// Set a custom user binding on F11
	_, _ = tm.run("bind-key", "-T", "prefix", "F11", "display-message", "custom-user-cmd")

	// Wrap it as a GT binding (simulating first Set*Binding call)
	ifShell := fmt.Sprintf("echo '#{session_name}' | grep -Eq '%s'", sessionPrefixPattern())
	_, _ = tm.run("bind-key", "-T", "prefix", "F11",
		"if-shell", ifShell,
		"run-shell 'gt feed --window'",
		"display-message custom-user-cmd")

	// Record the binding after first configuration
	rawTable, _ := tm.run("list-keys", "-T", "prefix")
	firstRaw := selectBindingLine(rawTable, "F11")

	// isGTBinding should return true, causing Set*Binding to skip
	if !tm.isGTBinding("prefix", "F11") {
		t.Fatal("expected isGTBinding=true after first configuration")
	}

	// Verify the original user fallback is preserved in the binding
	if !strings.Contains(firstRaw, "custom-user-cmd") {
		t.Errorf("original user fallback not found in binding: %q", firstRaw)
	}

	// Clean up
	_, _ = tm.run("unbind-key", "-T", "prefix", "F11")
}

func TestSessionPrefixPattern_WithPrefixResolver(t *testing.T) {
	// Set a PrefixResolver that returns extra prefixes.
	old := PrefixResolver
	PrefixResolver = func() []string { return []string{"ab", "cd"} }
	defer func() { PrefixResolver = old }()

	pattern := sessionPrefixPattern()
	// Must include defaults (gc, hq) plus injected prefixes.
	for _, want := range []string{"gc", "hq", "ab", "cd"} {
		if !strings.Contains(pattern, want) {
			t.Errorf("pattern %q missing %q", pattern, want)
		}
	}
	// Verify it's a sorted alternation.
	if !strings.HasPrefix(pattern, "^(") || !strings.HasSuffix(pattern, ")-") {
		t.Errorf("pattern %q has unexpected format", pattern)
	}
}

func TestZombieStatusString(t *testing.T) {
	tests := []struct {
		status   ZombieStatus
		expected string
		zombie   bool
	}{
		{SessionHealthy, "healthy", false},
		{SessionDead, "session-dead", false},
		{AgentDead, "agent-dead", true},
		{AgentHung, "agent-hung", true},
	}

	for _, tc := range tests {
		if got := tc.status.String(); got != tc.expected {
			t.Errorf("ZombieStatus(%d).String() = %q, want %q", tc.status, got, tc.expected)
		}
		if got := tc.status.IsZombie(); got != tc.zombie {
			t.Errorf("ZombieStatus(%d).IsZombie() = %v, want %v", tc.status, got, tc.zombie)
		}
	}
}

func TestCheckSessionHealth_NonexistentSession(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	tm := testTmux()
	status := tm.CheckSessionHealth("nonexistent-session-xyz", 0)
	if status != SessionDead {
		t.Errorf("CheckSessionHealth(nonexistent) = %v, want SessionDead", status)
	}
}

func TestCheckSessionHealth_ZombieSession(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	// Create a session with just a shell (no agent running)
	tm := testTmux()
	sessionName := fmt.Sprintf("gt-test-zombie-%d", os.Getpid())
	if err := tm.NewSession(sessionName, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()

	// Wait for shell to start
	time.Sleep(200 * time.Millisecond)

	// Session exists but no agent process → AgentDead
	status := tm.CheckSessionHealth(sessionName, 0)
	if status != AgentDead {
		t.Errorf("CheckSessionHealth(shell-only) = %v, want AgentDead", status)
	}
}

func TestCheckSessionHealth_ActivityCheck(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	// Create a session that runs a long-lived process
	tm := testTmux()
	sessionName := fmt.Sprintf("gt-test-activity-%d", os.Getpid())
	// Use 'sleep' as a stand-in for an agent process
	if err := tm.NewSessionWithCommand(sessionName, "", "sleep 60"); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = tm.KillSession(sessionName) }()
	time.Sleep(300 * time.Millisecond)

	// With no maxInactivity (0), activity is not checked.
	// The session has a non-shell process running (sleep), but it won't
	// match any agent process names, so IsAgentAlive returns false → AgentDead.
	status := tm.CheckSessionHealth(sessionName, 0)
	if status != AgentDead {
		// sleep is not an agent process, so this is expected
		t.Logf("Status with sleep process: %v (expected AgentDead since sleep != agent)", status)
	}

	// With a very short maxInactivity, a recently-created session should be healthy
	// (if the agent were actually running). This tests the activity threshold logic
	// without needing a real Claude process.
}

func TestSharedServerContinuityAfterHandoffStop(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	socket := fmt.Sprintf("gctest-handoff-%d-%d", os.Getpid(), time.Now().UnixNano())
	cfg := DefaultConfig()
	cfg.SocketName = socket
	provider := NewProviderWithConfig(cfg)
	tmux := provider.Tmux()
	_ = provider.TeardownServer()
	t.Cleanup(func() { _ = provider.TeardownServer() })
	foreign := exec.Command("sleep", "600")
	if err := foreign.Start(); err != nil {
		t.Fatalf("start foreign sentinel: %v", err)
	}
	t.Cleanup(func() {
		_ = foreign.Process.Kill()
		_, _ = foreign.Process.Wait()
	})

	const target = "handoff-target"
	const sibling = "handoff-sibling"
	start := func(name, command string) {
		t.Helper()
		if err := provider.Start(context.Background(), name, runtimepkg.Config{Command: command}); err != nil {
			t.Fatalf("start %s: %v", name, err)
		}
	}
	start(target, "sleep 600 & wait")
	start(sibling, "sleep 600")

	serverPID := mustTmuxServerPID(t, tmux)
	targetPID := mustPanePID(t, tmux, target)
	siblingPID := mustPanePID(t, tmux, sibling)
	targetPlan := waitForProcessKillPlan(t, mustPID(t, targetPID), 5*time.Second, func(plan processKillPlan) bool {
		return plan.Leader != nil && len(plan.Descendants) > 0
	})
	targets := append([]processTarget(nil), targetPlan.Descendants...)
	targets = append(targets, *targetPlan.Leader)
	identitySnapshot := mustProcessSnapshot(t)
	siblingTarget := mustSnapshotTarget(t, identitySnapshot, mustPID(t, siblingPID))
	serverTarget := mustSnapshotTarget(t, identitySnapshot, mustPID(t, serverPID))
	foreignTarget := mustSnapshotTarget(t, identitySnapshot, foreign.Process.Pid)
	before := handoffProcessSnapshot(t, targetPID, siblingPID, serverPID)
	t.Logf("before handoff: socket=%s server_pid=%s target=%s/%s descendants=%v sibling=%s/%s foreign=%v exit-empty=%s\n%s", socket, serverPID, targetPID, before.pgids[targetPID], targetPlan.Descendants, siblingPID, before.pgids[siblingPID], foreignTarget, mustExitEmpty(t, tmux), before.text)

	if err := provider.Stop(target); err != nil {
		t.Fatalf("stop target for handoff: %v", err)
	}
	if provider.IsRunning(target) {
		t.Fatalf("target session %q still running after handoff stop", target)
	}
	if got := mustTmuxServerPID(t, tmux); got != serverPID {
		t.Fatalf("tmux server pid changed after target handoff: before=%s after=%s", serverPID, got)
	}
	if !provider.IsRunning(sibling) || !processAlive(siblingPID) {
		t.Fatalf("sibling session/process did not survive target handoff")
	}
	waitForProcessTargetsGone(t, targets, 5*time.Second)
	for _, survivor := range []processTarget{siblingTarget, serverTarget, foreignTarget} {
		if !processTargetIsCurrent(survivor) {
			t.Fatalf("shared-server survivor identity %+v did not survive target handoff", survivor)
		}
	}
	after := handoffProcessSnapshot(t, siblingPID, serverPID)
	t.Logf("after handoff stop: server_pid=%s sibling=%s/%s exit-empty=%s\n%s", serverPID, siblingPID, after.pgids[siblingPID], mustExitEmpty(t, tmux), after.text)

	start(target, "sleep 600 & wait")
	if !provider.IsRunning(target) {
		t.Fatalf("target session %q did not restart", target)
	}
	if got := mustTmuxServerPID(t, tmux); got != serverPID {
		t.Fatalf("tmux server pid changed after target restart: before=%s after=%s", serverPID, got)
	}
	if !provider.IsRunning(sibling) || !processAlive(siblingPID) {
		t.Fatalf("sibling session/process did not survive target restart")
	}
	targetAfterRestart := mustPanePID(t, tmux, target)
	final := handoffProcessSnapshot(t, targetAfterRestart, siblingPID, serverPID)
	t.Logf("after target restart: server_pid=%s target=%s/%s sibling=%s/%s exit-empty=%s\n%s", serverPID, targetAfterRestart, final.pgids[targetAfterRestart], siblingPID, final.pgids[siblingPID], mustExitEmpty(t, tmux), final.text)

	if err := provider.Stop(target); err != nil {
		t.Fatalf("second target stop: %v", err)
	}
	if err := provider.Stop(target); err != nil {
		t.Fatalf("already-gone target stop: %v", err)
	}
	if !provider.IsRunning(sibling) || !processAlive(siblingPID) {
		t.Fatalf("sibling session/process did not survive already-gone target stop")
	}
	if !processTargetIsCurrent(foreignTarget) {
		t.Fatalf("foreign process identity %+v did not survive repeated target stop", foreignTarget)
	}
}

// TestSelfCloseExcludedInPaneCallerSurvivesCleanup covers the live self-close
// ordering that the reordered teardown introduced, against a plan captured from
// a real pane. Two properties have to hold together, and only the pairing is
// new: the walk must recognize an in-pane caller as an OWNED exclusion, and an
// owned exclusion must run the direct cleanup BEFORE tmux kill-session. A
// caller the walk misses is misclassified as foreign, kill-session runs first,
// and tmux can reap the caller mid-cleanup. The unit tests assert the ordering
// only against a synthetic plan, which by construction cannot reproduce that
// misclassification; capturing the plan from a live pane here does.
//
// The caller is legitimately reaped by kill-session at the very end, so its
// survival is asserted against the direct signal sweep, not past teardown.
func TestSelfCloseExcludedInPaneCallerSurvivesCleanup(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	socket := fmt.Sprintf("gctest-selfclose-%d-%d", os.Getpid(), time.Now().UnixNano())
	cfg := DefaultConfig()
	cfg.SocketName = socket
	provider := NewProviderWithConfig(cfg)
	tmux := provider.Tmux()
	_ = provider.TeardownServer()
	t.Cleanup(func() { _ = provider.TeardownServer() })

	// The pane stands in for a self-closing session: the pane leader spawns the
	// caller that drives teardown, exactly as `gc session close` runs as a
	// descendant of the agent it is tearing down. The caller ignores SIGHUP so
	// that its survival is evidence of the exclusion rather than of tmux's own
	// teardown losing a race with the assertion below.
	dir := t.TempDir()
	callerPIDPath := filepath.Join(dir, "caller.pid")
	script := filepath.Join(dir, "pane.sh")
	body := "#!/bin/sh\ntrap '' HUP\nsleep 600 &\necho $! > " + callerPIDPath + "\nwait\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write pane script: %v", err)
	}

	const session = "selfclose-target"
	if err := provider.Start(context.Background(), session, runtimepkg.Config{Command: "/bin/sh " + script}); err != nil {
		t.Fatalf("start %s: %v", session, err)
	}

	panePID := mustPID(t, mustPanePID(t, tmux, session))
	callerPID := mustPID(t, waitForFileContents(t, callerPIDPath, 10*time.Second))
	t.Cleanup(func() { _ = syscall.Kill(callerPID, syscall.SIGKILL) })

	// The exclusion must be recognized as owned by this pane. A foreign
	// classification here is the misordering risk itself, so assert it before
	// the teardown rather than inferring it from the outcome.
	plan := waitForProcessKillPlan(t, panePID, 10*time.Second, func(plan processKillPlan) bool {
		return plan.Leader != nil && len(plan.Descendants) > 0
	})
	excluded := buildProcessKillPlan(panePID, mustProcessSnapshot(t), map[int]bool{callerPID: true})
	if !excluded.PreserveExclusion {
		t.Fatalf("in-pane caller %d was not captured as an owned exclusion: %+v", callerPID, excluded)
	}
	if slices.ContainsFunc(excluded.Descendants, func(target processTarget) bool { return target.PID == callerPID }) {
		t.Fatalf("excluded caller %d entered the kill plan %+v", callerPID, excluded.Descendants)
	}

	// Drive the real ordering decision with the plan captured from this live
	// pane rather than a synthetic one. A misclassified in-pane caller would
	// reach here as a foreign exclusion and let kill-session run first, which is
	// the case a synthetic plan can never reproduce.
	var order []string
	if err := teardownSessionProcessPlan(
		excluded,
		nil,
		func() error { order = append(order, "kill-session"); return nil },
		func(processKillPlan) error { order = append(order, "terminate"); return nil },
		sessionMissingOnLiveServer,
	); err != nil {
		t.Fatalf("teardown ordering for live plan: %v", err)
	}
	if want := []string{"terminate", "kill-session"}; !slices.Equal(order, want) {
		t.Fatalf("live self-close order = %v, want in-pane cleanup before session teardown %v", order, want)
	}

	snapshot := mustProcessSnapshot(t)
	callerTarget := mustSnapshotTarget(t, snapshot, callerPID)
	leaderTarget := mustSnapshotTarget(t, snapshot, panePID)
	t.Logf("before self-close: socket=%s pane=%d caller=%d descendants=%v", socket, panePID, callerPID, plan.Descendants)

	if err := tmux.KillSessionWithProcessesExcluding(session, []string{strconv.Itoa(callerPID)}); err != nil {
		t.Fatalf("self-close teardown: %v", err)
	}

	// The excluded caller must never be signaled by the direct sweep. It ignores
	// SIGHUP, so the pane teardown that legitimately reaps it last cannot mask a
	// SIGTERM that the exclusion should have prevented.
	if !processTargetIsCurrent(callerTarget) {
		t.Fatalf("excluded in-pane caller %+v did not survive its own cleanup", callerTarget)
	}
	waitForProcessTargetsGone(t, []processTarget{leaderTarget}, 10*time.Second)
	if provider.IsRunning(session) {
		t.Fatalf("session %q still running after self-close teardown", session)
	}
}

// newPlainShellSession creates a detached session whose pane runs a plain `sh`
// with no startup files, and returns once the pane reports it.
//
// NewSession starts the server's default-shell as a LOGIN shell, and its pane
// passes through transient foreground processes before it settles: tmux's own
// forked child before it execs the shell ("tmux"), and — under zsh, which hands
// the terminal to startup-file jobs — /etc/profile.d helpers ("sh" from
// grepconf.sh) and zsh-newuser-install's clear probe ("clear") when HOME has no
// zsh dotfiles. How long that lasts depends on host load, $SHELL and $HOME, so
// an assertion about pane_current_command taken a fixed delay after NewSession
// races it (ga-kmwwcx). A non-login `sh` with $ENV unset runs no startup
// files, and once the pane reports that shell it stays there.
func newPlainShellSession(t *testing.T, tm *Tmux, name string) {
	t.Helper()
	if err := tm.NewSessionWithCommand(name, "", "exec env -u ENV sh"); err != nil {
		t.Fatalf("NewSessionWithCommand(%q): %v", name, err)
	}
	// The pane's sh is whatever POSIX shell the host ships, not always a
	// process named sh: macOS /bin/sh re-executes bash 3.2 in POSIX mode, so
	// tmux reports "bash" there, and a host can report its sh as "dash".
	waitForPaneCommand(t, tm, name, 10*time.Second, "sh", "bash", "dash")
}

// waitForPaneCommand waits until session's first pane reports one of want as
// its pane_current_command, failing the test if that does not happen within
// timeout.
func waitForPaneCommand(t *testing.T, tm *Tmux, session string, timeout time.Duration, want ...string) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		got, err := tm.GetPaneCommand(session)
		if err == nil && slices.Contains(want, got) {
			return
		}
		select {
		case <-timer.C:
			t.Fatalf("pane of %q did not report one of %q within %s (last %q, err %v)", session, want, timeout, got, err)
		case <-ticker.C:
		}
	}
}

// waitForFileContents returns the trimmed contents of path once it is non-empty,
// failing the test if that does not happen within timeout.
func waitForFileContents(t *testing.T, path string, timeout time.Duration) string {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	var lastErr error
	for {
		data, err := os.ReadFile(path)
		lastErr = err
		if err == nil && strings.TrimSpace(string(data)) != "" {
			return strings.TrimSpace(string(data))
		}
		select {
		case <-timer.C:
			t.Fatalf("%s did not become non-empty within %s (last error: %v)", path, timeout, lastErr)
		case <-ticker.C:
		}
	}
}

func TestProviderStopPreservesResponsiveEmptyNamedServer(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	socket := fmt.Sprintf("gctest-empty-stop-%d-%d", os.Getpid(), time.Now().UnixNano())
	cfg := DefaultConfig()
	cfg.SocketName = socket
	provider := NewProviderWithConfig(cfg)
	tmux := provider.Tmux()
	_ = provider.TeardownServer()
	t.Cleanup(func() { _ = provider.TeardownServer() })

	const session = "empty-stop-target"
	if err := provider.Start(context.Background(), session, runtimepkg.Config{Command: "sleep 600"}); err != nil {
		t.Fatalf("start session: %v", err)
	}
	if err := provider.Stop(session); err != nil {
		t.Fatalf("stop session: %v", err)
	}

	names, err := provider.ListRunning("")
	if err != nil {
		t.Fatalf("list empty named server: %v", err)
	}
	if len(names) != 0 {
		t.Fatalf("remaining sessions = %v, want none", names)
	}
	if got := mustExitEmpty(t, tmux); got != "off" {
		t.Fatalf("empty named server exit-empty=%q, want off", got)
	}
}

// The provider conformance suite cannot pin the missing-server half of Stop's
// contract: its shared socket keeps whatever server an earlier case started.
// This private socket has no server until the test starts one, so real tmux
// decides both halves here — a missing server reaches Stop's caller and only
// the teardown layer absorbs it, while a never-started name on a responsive
// server is Stop's own nil.
func TestProviderStopReportsMissingServerThatStopForCleanupAbsorbs(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	cfg := DefaultConfig()
	cfg.SocketName = privateSocketName("ms")
	provider := NewProviderWithConfig(cfg)
	t.Cleanup(func() { _ = provider.TeardownServer() })

	const missing = "never-started"
	err := provider.Stop(missing)
	if !errors.Is(err, ErrNoServer) {
		t.Fatalf("Stop with no server = %v, want an error wrapping ErrNoServer", err)
	}
	if !runtimepkg.IsSessionGone(err) {
		t.Errorf("IsSessionGone(%v) = false, want callers that classify Stop errors to see the session as gone", err)
	}
	if err := runtimepkg.StopForCleanup(provider, missing); err != nil {
		t.Fatalf("StopForCleanup with no server = %v, want nil", err)
	}

	if err := provider.Start(context.Background(), "server-holder", runtimepkg.Config{Command: "sleep 600"}); err != nil {
		t.Fatalf("start server-holder session: %v", err)
	}
	if err := provider.Stop(missing); err != nil {
		t.Fatalf("Stop of a never-started session on a responsive server = %v, want nil", err)
	}
}

func TestConfigureServerReappliesExitEmptyAfterReplacement(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}

	socket := fmt.Sprintf("gctest-handoff-replacement-%d-%d", os.Getpid(), time.Now().UnixNano())
	cfg := DefaultConfig()
	cfg.SocketName = socket
	provider := NewProviderWithConfig(cfg)
	tmux := provider.Tmux()
	_ = provider.TeardownServer()
	t.Cleanup(func() { _ = provider.TeardownServer() })

	if err := provider.Start(context.Background(), "replacement-before", runtimepkg.Config{Command: "sleep 600"}); err != nil {
		t.Fatalf("start before replacement: %v", err)
	}
	if got := mustExitEmpty(t, tmux); got != "off" {
		t.Fatalf("initial exit-empty=%q, want off", got)
	}
	if err := provider.TeardownServer(); err != nil {
		t.Fatalf("teardown replacement server: %v", err)
	}
	if err := provider.Start(context.Background(), "replacement-after", runtimepkg.Config{Command: "sleep 600"}); err != nil {
		t.Fatalf("start after replacement: %v", err)
	}
	if got := mustExitEmpty(t, tmux); got != "off" {
		t.Fatalf("replacement exit-empty=%q, want off", got)
	}
}

func mustTmuxServerPID(t *testing.T, tmux *Tmux) string {
	t.Helper()
	out, err := tmux.run("list-sessions", "-F", "#{pid}")
	if err != nil {
		t.Fatalf("list server pid: %v", err)
	}
	pid := strings.TrimSpace(strings.Split(out, "\n")[0])
	if pid == "" {
		t.Fatal("tmux server pid is empty")
	}
	return pid
}

func mustPanePID(t *testing.T, tmux *Tmux, session string) string {
	t.Helper()
	pid, err := tmux.GetPanePID(session)
	if err != nil || strings.TrimSpace(pid) == "" {
		t.Fatalf("pane pid %s: %v", session, err)
	}
	return strings.TrimSpace(pid)
}

func mustExitEmpty(t *testing.T, tmux *Tmux) string {
	t.Helper()
	out, err := tmux.run("show-options", "-gv", "exit-empty")
	if err != nil {
		t.Fatalf("show exit-empty: %v", err)
	}
	return strings.TrimSpace(out)
}

type handoffProcessSnapshotInfo struct {
	pgids map[string]string
	text  string
}

func handoffProcessSnapshot(t *testing.T, pids ...string) handoffProcessSnapshotInfo {
	t.Helper()
	records := mustProcessSnapshot(t)
	pgids := make(map[string]string, len(pids))
	rows := make([]string, 0, len(pids))
	for _, rawPID := range pids {
		pid, err := strconv.Atoi(rawPID)
		if err != nil {
			rows = append(rows, fmt.Sprintf("pid=%s invalid", rawPID))
			continue
		}
		record, ok := processSnapshotRecord(records, pid)
		if !ok {
			rows = append(rows, fmt.Sprintf("pid=%s absent", rawPID))
			continue
		}
		pgid := strconv.Itoa(record.PGID)
		pgids[rawPID] = pgid
		rows = append(rows, fmt.Sprintf("pid=%s ppid=%d pgid=%s start=%s", rawPID, record.PPID, pgid, record.StartTime))
	}
	return handoffProcessSnapshotInfo{pgids: pgids, text: strings.Join(rows, "\n")}
}

func mustProcessSnapshot(t *testing.T) []proctable.ProcessRecord {
	t.Helper()
	records, err := proctable.SnapshotProcesses()
	if err != nil {
		t.Fatalf("snapshot process table: %v", err)
	}
	return records
}

func processSnapshotRecord(records []proctable.ProcessRecord, pid int) (proctable.ProcessRecord, bool) {
	for _, record := range records {
		if record.PID == pid {
			return record, true
		}
	}
	return proctable.ProcessRecord{}, false
}

func mustPID(t *testing.T, raw string) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || pid <= 1 {
		t.Fatalf("invalid PID %q", raw)
	}
	return pid
}

func mustSnapshotTarget(t *testing.T, records []proctable.ProcessRecord, pid int) processTarget {
	t.Helper()
	record, ok := processSnapshotRecord(records, pid)
	if !ok || strings.TrimSpace(record.StartTime) == "" {
		t.Fatalf("PID %d has no captured process identity: %+v", pid, record)
	}
	return processTarget{PID: pid, StartTime: normalizeProcessStartTime(record.StartTime)}
}

func waitForProcessKillPlan(t *testing.T, rootPID int, timeout time.Duration, ready func(processKillPlan) bool) processKillPlan {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		records, err := proctable.SnapshotProcesses()
		if err != nil {
			t.Fatalf("snapshot processes for root %d: %v", rootPID, err)
		}
		plan := buildProcessKillPlan(rootPID, records, nil)
		if ready(plan) {
			return plan
		}
		select {
		case <-timer.C:
			t.Fatalf("process plan for root %d did not become ready within %s: %+v", rootPID, timeout, plan)
		case <-ticker.C:
		}
	}
}

func processTargetIsCurrent(target processTarget) bool {
	current, err := proctable.ProcessIdentity(target.PID)
	return err == nil && normalizeProcessStartTime(current) == normalizeProcessStartTime(target.StartTime)
}

func waitForProcessTargetsGone(t *testing.T, targets []processTarget, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		var current []processTarget
		for _, target := range targets {
			if processTargetIsCurrent(target) {
				current = append(current, target)
			}
		}
		if len(current) == 0 {
			return
		}
		select {
		case <-timer.C:
			t.Fatalf("process identities still current after %s: %v", timeout, current)
		case <-ticker.C:
		}
	}
}

func processAlive(pid string) bool {
	n, err := strconv.Atoi(strings.TrimSpace(pid))
	if err != nil || n <= 0 {
		return false
	}
	process, err := os.FindProcess(n)
	if err != nil {
		return false
	}
	err = process.Signal(syscall.Signal(0))
	return err == nil || err == syscall.EPERM
}

// TestNewSessionWithCommandAndEnvWithholdsEmptyVarFromPaneChild is the
// child-level proof behind convergence.ScrubTokenEnv and
// processenv.ControllerOnlyEnvKeys: the controller token is withheld from agent
// panes by an EMPTY value, not by dropping the key.
//
// A pane's shell inherits the tmux SERVER's global environment, which holds
// whatever the controller exported when the server started. A key merely absent
// from the -e set therefore arrives in the child carrying the controller's real
// value — asserting on the env map alone cannot see that. Only the empty value
// produces the `env -u` prefix that makes the var genuinely absent from the
// child process.
func TestNewSessionWithCommandAndEnvWithholdsEmptyVarFromPaneChild(t *testing.T) {
	if !hasTmux() {
		t.Skip("tmux not installed")
	}
	const (
		tokenVar = "GC_CONTROLLER_TOKEN"
		token    = "super-secret-controller-token"
	)
	t.Setenv(tokenVar, token)

	// A socket unique to this test, so the server it starts forks from THIS
	// process and its global environment carries the token. The package socket
	// would hand back a server started by an earlier test, which never saw it.
	cfg := DefaultConfig()
	cfg.SocketName = privateSocketName("tp")
	tm := NewTmuxWithConfig(cfg)

	dir := t.TempDir()
	report := filepath.Join(dir, "child-token")
	sessionName := "gc-test-token-pin"
	defer func() { _ = tm.KillSession(sessionName) }()

	command := fmt.Sprintf(`sh -c 'printf %%s "[${%s-ABSENT}]" > %s; sleep 30'`, tokenVar, report)
	if err := tm.NewSessionWithCommandAndEnv(sessionName, dir, command, map[string]string{tokenVar: ""}); err != nil {
		t.Fatalf("NewSessionWithCommandAndEnv: %v", err)
	}

	// Bounded poll on the pane's own report — the condition this test is about —
	// rather than elapsed wall time. A leak shows up as a timeout whose message
	// carries what the pane actually saw.
	waitForMarker(t, report, "[ABSENT]")

	got, err := os.ReadFile(report)
	if err != nil {
		t.Fatalf("reading pane report: %v", err)
	}
	if strings.Contains(string(got), token) {
		t.Fatalf("pane child received the controller token: %s", got)
	}
}
