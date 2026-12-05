package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// TestCmdSuspendResumeDirectWriteWakesController is AC-3 of PR #5696: with
// no usable API client (GC_NO_API) and a controller listening on the city's
// controller socket, a direct runtime-state write must wake that controller
// with the bare "reload" verb — the config watcher never sees the write (it
// skips .gc/) — and the state change must already be in the runtime state
// file when the socket receives the line. Each command exits 0 with its
// normal success output and a quiet stderr.
func TestCmdSuspendResumeDirectWriteWakesController(t *testing.T) {
	t.Setenv("GC_NO_API", "1")
	root := shortSocketTempDir(t, "suspend-wake-")
	dir := filepath.Join(root, "t")
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultCity("t")
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	type receipt struct {
		line      string
		suspended bool
	}
	var receipts []receipt
	startFakeUnixSocket(t, controllerSocketPath(dir), func(line string) string {
		// Load the runtime state at receipt: the AC pins that the state
		// change precedes the wake.
		st, stErr := suspensionstate.Load(fsys.OSFS{}, dir)
		mu.Lock()
		receipts = append(receipts, receipt{
			line:      line,
			suspended: stErr == nil && suspensionstate.IsCitySuspended(st),
		})
		mu.Unlock()
		switch line {
		case "ping":
			// retireSuspendedScopesWithoutController probes liveness; a
			// numeric PID means a live controller, so it retires nothing.
			return "4242\n"
		default:
			return "ok\n"
		}
	})

	var stdout, stderr bytes.Buffer
	if code := cmdSuspend([]string{dir}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSuspend code = %d; stderr: %s", code, stderr.String())
	}
	suspendOut := stdout.String()
	if code := cmdResume([]string{dir}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdResume code = %d; stderr: %s", code, stderr.String())
	}

	if !strings.Contains(suspendOut, "City suspended") || !strings.Contains(stdout.String(), "City resumed") {
		t.Fatalf("stdout = %q, want the normal suspend/resume success output", stdout.String())
	}
	if stderr.Len() > 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}

	mu.Lock()
	defer mu.Unlock()
	var reloads []bool
	for _, r := range receipts {
		if r.line == "reload" {
			reloads = append(reloads, r.suspended)
		}
	}
	if len(reloads) != 2 {
		t.Fatalf("controller received %d reload line(s) (receipts %v), want exactly one per command", len(reloads), receipts)
	}
	if !reloads[0] || reloads[1] {
		t.Fatalf("reload receipts = %v, want suspended=true from gc suspend then suspended=false from gc resume (state must change before the wake)", reloads)
	}
	st, err := suspensionstate.Load(fsys.OSFS{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if suspensionstate.IsCitySuspended(st) {
		t.Fatal("city still suspended after gc resume")
	}
}

// TestFinishDirectCitySuspensionOutcomes pins the outcome table of
// finishDirectCitySuspension: a controller wake that finds no controller
// (missing socket, refused connection) is silent, and any other wake
// failure still exits 0 — the suspension is already saved — with a stderr
// warning naming the failure and gc reload. A failed mutation's code is
// returned unchanged and never wakes.
func TestFinishDirectCitySuspensionOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		err        error
		want       int
		wantStderr string
	}{
		{name: "awake controller", err: nil, want: 0},
		{name: "missing socket", err: controllerCommandError{op: "connecting to controller", err: fmt.Errorf("%w (is the controller running?)", &net.OpError{Op: "dial", Net: "unix", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ENOENT}}), unavailable: true}, want: 0},
		{name: "stale socket", err: controllerCommandError{op: "connecting to controller", err: syscall.ECONNREFUSED, unavailable: true}, want: 0},
		{name: "unresponsive", err: errControllerUnresponsive, want: 0, wantStderr: "run gc reload to apply now"},
		{name: "unavailable", err: errControllerUnavailable, want: 0, wantStderr: "run gc reload to apply now"},
		{name: "dial timeout", err: controllerCommandError{op: "connecting to controller", err: os.ErrDeadlineExceeded, unavailable: true}, want: 0, wantStderr: "run gc reload to apply now"},
		{name: "generic", err: errors.New("socket misbehaved"), want: 0, wantStderr: "socket misbehaved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orig := citySuspensionWakeHook
			t.Cleanup(func() { citySuspensionWakeHook = orig })
			citySuspensionWakeHook = func(string) error { return tc.err }
			var stderr bytes.Buffer
			if code := finishDirectCitySuspension(t.TempDir(), "gc suspend", 0, &stderr); code != tc.want {
				t.Fatalf("finishDirectCitySuspension = %d, want %d; stderr=%q", code, tc.want, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tc.wantStderr)
			}
			if tc.wantStderr == "" && stderr.Len() > 0 {
				t.Fatalf("stderr = %q, want empty", stderr.String())
			}
		})
	}

	t.Run("failed mutation skips wake", func(t *testing.T) {
		orig := citySuspensionWakeHook
		t.Cleanup(func() { citySuspensionWakeHook = orig })
		called := false
		citySuspensionWakeHook = func(string) error { called = true; return nil }
		var stderr bytes.Buffer
		if code := finishDirectCitySuspension(t.TempDir(), "gc suspend", 1, &stderr); code != 1 {
			t.Fatalf("finishDirectCitySuspension = %d, want the incoming failure code 1", code)
		}
		if called {
			t.Fatal("wake hook called for a failed mutation")
		}
		if stderr.Len() > 0 {
			t.Fatalf("stderr = %q, want empty", stderr.String())
		}
	})
}
