package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// wakeLine is one line a fake controller socket received, with the city's
// runtime suspension state as it was on disk when the line arrived.
type wakeLine struct {
	line          string
	citySuspended bool
}

// TestCmdSuspendResumeDirectWriteWakesController pins that a direct
// runtime-state write (no usable API client) wakes the running controller with
// one bare "reload" per command, sent only after the state change is on disk:
// the config watcher skips .gc/, so without the wake a v2 controller would not
// apply the change until its next patrol tick.
func TestCmdSuspendResumeDirectWriteWakesController(t *testing.T) {
	t.Setenv("GC_NO_API", "1")
	dir := newRealCityDir(t, "wake")

	var mu sync.Mutex
	var got []wakeLine
	startFakeUnixSocket(t, controllerSocketPath(dir), func(line string) string {
		st, err := suspensionstate.Load(fsys.OSFS{}, dir)
		if err != nil {
			t.Errorf("load runtime state at wake: %v", err)
		}
		mu.Lock()
		got = append(got, wakeLine{line: line, citySuspended: suspensionstate.IsCitySuspended(st)})
		mu.Unlock()
		return "ok\n"
	})
	// Only reload lines count: the direct suspend path also pings the socket
	// to learn whether a controller is alive.
	received := func() []wakeLine {
		mu.Lock()
		defer mu.Unlock()
		var reloads []wakeLine
		for _, l := range got {
			if strings.HasPrefix(l.line, "reload") {
				reloads = append(reloads, l)
			}
		}
		return reloads
	}

	var stdout, stderr bytes.Buffer
	if code := cmdSuspend([]string{dir}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSuspend code = %d; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "City suspended (") {
		t.Fatalf("cmdSuspend stdout = %q, want the success line", stdout.String())
	}
	if lines := received(); len(lines) != 1 || lines[0].line != "reload" || !lines[0].citySuspended {
		t.Fatalf("after gc suspend the controller socket got %+v, want one bare reload sent after the suspension was saved", lines)
	}

	stdout.Reset()
	if code := cmdResume([]string{dir}, false, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdResume code = %d; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "City resumed (") {
		t.Fatalf("cmdResume stdout = %q, want the success line", stdout.String())
	}
	if lines := received(); len(lines) != 2 || lines[1].line != "reload" || lines[1].citySuspended {
		t.Fatalf("after gc resume the controller socket got %+v, want a second bare reload sent after the resume was saved", lines)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want no wake warning when the controller answered", stderr.String())
	}
}

// TestFinishDirectCitySuspensionOutcomes pins how the direct city path treats
// the controller wake's result: the state is already saved, so the command
// always keeps its exit code, and only a controller that is there but could
// not be woken earns a warning.
func TestFinishDirectCitySuspensionOutcomes(t *testing.T) {
	missingSocket := controllerCommandError{op: "connecting to controller", err: fmt.Errorf("%w (is the controller running?)", &net.OpError{Op: "dial", Net: "unix", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ENOENT}}), unavailable: true}
	refused := controllerCommandError{op: "connecting to controller", err: fmt.Errorf("%w (is the controller running?)", &net.OpError{Op: "dial", Net: "unix", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}), unavailable: true}
	for _, tc := range []struct {
		name        string
		err         error
		wantWarning bool
	}{
		{name: "woken", err: nil},
		{name: "missing socket", err: missingSocket},
		{name: "bare not-exist", err: os.ErrNotExist},
		{name: "stale socket refuses", err: refused},
		{name: "unresponsive controller", err: controllerCommandError{op: "reading response", err: io.ErrUnexpectedEOF, unresponsive: true}, wantWarning: true},
		{name: "unavailable controller", err: controllerCommandError{op: "connecting to controller", err: os.ErrDeadlineExceeded, unavailable: true}, wantWarning: true},
		{name: "generic error", err: errors.New("sending command: broken pipe"), wantWarning: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := citySuspensionWakeHook
			t.Cleanup(func() { citySuspensionWakeHook = old })
			calls := 0
			citySuspensionWakeHook = func(string) error {
				calls++
				return tc.err
			}
			var stderr bytes.Buffer
			if code := finishDirectCitySuspension(t.TempDir(), "gc suspend", 0, &stderr); code != 0 {
				t.Fatalf("finishDirectCitySuspension = %d, want 0; stderr=%q", code, stderr.String())
			}
			if calls != 1 {
				t.Fatalf("wake hook called %d times, want 1", calls)
			}
			if gotWarning := stderr.Len() != 0; gotWarning != tc.wantWarning {
				t.Fatalf("stderr = %q, want warning=%t", stderr.String(), tc.wantWarning)
			}
			if tc.wantWarning {
				for _, want := range []string{"gc suspend: city suspension saved, but waking the controller failed", tc.err.Error(), "gc reload"} {
					if !strings.Contains(stderr.String(), want) {
						t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), want)
					}
				}
			}
		})
	}

	t.Run("failed write skips the wake", func(t *testing.T) {
		old := citySuspensionWakeHook
		t.Cleanup(func() { citySuspensionWakeHook = old })
		citySuspensionWakeHook = func(string) error {
			t.Error("a failed direct write woke the controller")
			return nil
		}
		var stderr bytes.Buffer
		if code := finishDirectCitySuspension(t.TempDir(), "gc resume", 1, &stderr); code != 1 {
			t.Fatalf("finishDirectCitySuspension = %d, want the write's code 1; stderr=%q", code, stderr.String())
		}
	})
}

// TestCmdSuspendResumeWithoutControllerIsQuiet pins that with no usable API
// client and no controller listening, the direct write lands and the command
// succeeds silently: the next controller start reads the saved state.
func TestCmdSuspendResumeWithoutControllerIsQuiet(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, cityPath string)
	}{
		{name: "missing socket", setup: func(*testing.T, string) {}},
		{name: "stale socket refuses", setup: func(t *testing.T, cityPath string) {
			sockPath := controllerSocketPath(cityPath)
			if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
				t.Fatal(err)
			}
			lis, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			lis.SetUnlinkOnClose(false)
			if err := lis.Close(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(sockPath) })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_NO_API", "1")
			dir := newRealCityDir(t, "quiet")
			tc.setup(t, dir)

			var stdout, stderr bytes.Buffer
			if code := cmdSuspend([]string{dir}, false, &stdout, &stderr); code != 0 {
				t.Fatalf("cmdSuspend code = %d; stderr: %s", code, stderr.String())
			}
			st, err := suspensionstate.Load(fsys.OSFS{}, dir)
			if err != nil {
				t.Fatal(err)
			}
			if !suspensionstate.IsCitySuspended(st) {
				t.Fatal("gc suspend did not record the suspension in runtime state")
			}
			if code := cmdResume([]string{dir}, false, &stdout, &stderr); code != 0 {
				t.Fatalf("cmdResume code = %d; stderr: %s", code, stderr.String())
			}
			st, err = suspensionstate.Load(fsys.OSFS{}, dir)
			if err != nil {
				t.Fatal(err)
			}
			if v, ok := suspensionstate.ExplicitCity(st); !ok || v {
				t.Fatalf("gc resume recorded (%v, %v), want an explicit resume", v, ok)
			}
			if strings.Contains(stderr.String(), "waking the controller") {
				t.Fatalf("stderr = %q, want no wake warning without a listening controller", stderr.String())
			}
		})
	}
}

// TestCmdSuspendWakeFailureWarns pins that a controller which accepts the wake
// but never answers leaves the suspension saved and the command successful,
// with a stderr warning naming the failure and gc reload; with --json, stdout
// still carries only the success object.
func TestCmdSuspendWakeFailureWarns(t *testing.T) {
	t.Setenv("GC_NO_API", "1")
	dir := newRealCityDir(t, "unresponsive")
	// An empty reply closes the connection without answering.
	startFakeUnixSocket(t, controllerSocketPath(dir), func(string) string { return "" })

	var stdout, stderr bytes.Buffer
	if code := cmdSuspend([]string{dir}, true, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSuspend code = %d; stderr: %s", code, stderr.String())
	}
	st, err := suspensionstate.Load(fsys.OSFS{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !suspensionstate.IsCitySuspended(st) {
		t.Fatal("gc suspend did not record the suspension in runtime state")
	}
	for _, want := range []string{"waking the controller failed", "controller", "gc reload"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), want)
		}
	}
	var obj lifecycleActionJSON
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &obj); err != nil {
		t.Fatalf("stdout = %q, want only the JSON success object: %v", stdout.String(), err)
	}
	if !obj.OK || obj.Action != "suspend" {
		t.Fatalf("stdout JSON = %+v, want an ok suspend object", obj)
	}
}
