package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
