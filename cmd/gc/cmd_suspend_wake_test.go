package main

import (
	"bytes"
	"strings"
	"sync"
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
