package runtimecontract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime/runtimecontract/reference"
)

// detailWindow is the read window of the cases that assert on what the last
// peek showed, so one peek must finish inside it: wide enough for a slow
// sh, and still short since those cases wait it out.
const detailWindow = time.Second

// runNonTmuxIdle is the probe for a case expected not to pass. A peek that
// never shows the started command waits out the idle read window, so the
// window is short. Only the window: a short OpTimeout would bound the
// handshake and the other ops too, and on a CPU-starved host a handshake past
// it reads as an undeclared idle-boundary SKIP (ga-bizu6). A case expected to
// pass never waits the window out and calls runNonTmuxIdleOptions with the
// defaults.
func runNonTmuxIdle(t *testing.T, override map[string]string) Result {
	t.Helper()
	return runNonTmuxIdleOptions(t, override, Options{readWindow: 500 * time.Millisecond})
}

func runNonTmuxIdleOptions(t *testing.T, override map[string]string, opts Options) Result {
	t.Helper()
	b := reference.NonTmuxBodies()
	for k, v := range override {
		b[k] = v
	}
	state := t.TempDir()
	report, err := run(context.Background(), writeScript(t, state, b), opts, func(c Code) bool { return c == ReqConnectionIdleBoundary })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, "tmux-rejected")); !os.IsNotExist(err) {
		t.Error("ops probe invoked tmux")
	}
	for _, r := range report.Results {
		if r.Code == ReqConnectionIdleBoundary {
			return r
		}
	}
	t.Fatal("missing RPP-CONN-002")
	return Result{}
}

func TestNonTmuxIdleBoundaryIsGated(t *testing.T) {
	if r := runNonTmuxIdleOptions(t, nil, Options{}); r.Status != StatusPass || !strings.Contains(r.Detail, "get-meta answers the ready prompt") {
		t.Fatalf("golden = %s, %s", r.Status, r.Detail)
	}
	for _, tc := range []struct{ op, body string }{
		{"is-running", "echo false"},
		{"is-running", "echo maybe"},
		{"is-running", "exit 2"},
		{"peek", "exit 2"},
		{"peek", "exit 1"},
		{"peek", "echo unrelated fixed text"},
		{"peek", "exit 66"},
		// The ready-prompt store gc recovers a session's prompt from.
		{"set-meta", "cat >/dev/null; exit 2"},
		{"get-meta", "exit 2"},
		{"set-meta", "cat >/dev/null; exit 1"},
		{"get-meta", "exit 1"},
		{"set-meta", "cat >/dev/null"},
		{"get-meta", "echo '_ '"},
	} {
		t.Run(tc.op+tc.body, func(t *testing.T) {
			if r := runNonTmuxIdle(t, map[string]string{tc.op: tc.body}); r.Status != StatusFail {
				t.Errorf("mutant = %s, %s", r.Status, r.Detail)
			}
		})
	}
}

func TestNonTmuxIdleBoundaryWaitsForScreen(t *testing.T) {
	peek := `if [ ! -f "$S/peek-called" ]; then touch "$S/peek-called"; echo 'screen not rendered'; exit 0; fi
` + reference.NonTmuxBodies()["peek"]
	if r := runNonTmuxIdleOptions(t, map[string]string{"peek": peek}, Options{}); r.Status != StatusPass {
		t.Fatalf("delayed screen = %s, %s", r.Status, r.Detail)
	}
}

func TestNonTmuxIdleBoundaryFailureDetails(t *testing.T) {
	for _, tc := range []struct {
		name, op, body, detail string
	}{
		{"start-error", "start", "echo start-exploded >&2; exit 1", "start-exploded"},
		{"start-unsupported", "start", "exit 2", "start returned exit 2"},
		{"last-screen", "peek", "echo still-rendering", "still-rendering"},
		{"last-error", "peek", "echo peek-exploded >&2; exit 1", "peek-exploded"},
		{"store-set-unsupported", "set-meta", "cat >/dev/null; exit 2", "set-meta GC_READY_PROMPT_PREFIX failed: set-meta returned exit 2"},
		{"store-get-error", "get-meta", "echo get-exploded >&2; exit 1", "get-exploded"},
		{"store-lossy", "get-meta", "echo '_ '", `answered "_ "`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runNonTmuxIdleOptions(t, map[string]string{tc.op: tc.body}, Options{readWindow: detailWindow})
			if r.Status != StatusFail || !strings.Contains(r.Detail, tc.detail) {
				t.Errorf("got %s, %s; want FAIL with %q", r.Status, r.Detail, tc.detail)
			}
		})
	}
}

// A peek the window's deadline cuts short must not replace the last real
// read in the failure detail: the first peek shows the screen, every later
// one hangs past the window.
// Kills: a canceled peek's empty output or context error reported instead
// of the screen the pack actually showed.
func TestNonTmuxIdleBoundaryKeepsTheLastRealRead(t *testing.T) {
	peek := `if [ -f "$box/peeked" ]; then exec sleep 30; fi; : > "$box/peeked"; echo first-screen`
	r := runNonTmuxIdleOptions(t, map[string]string{"peek": peek}, Options{readWindow: detailWindow})
	if r.Status != StatusFail || !strings.Contains(r.Detail, "first-screen") || strings.Contains(r.Detail, "canceled") {
		t.Errorf("got %s, %s; want FAIL naming first-screen, not the canceled peek", r.Status, r.Detail)
	}
}

// A hung peek is cut at the read window, min(3s, OpTimeout), and reported as
// a timeout. A test's readWindow stands in for OpTimeout there, and its zero
// value changes nothing. It calls opsPeekShows directly, so only the peek runs under the
// 100ms bound: through run the bound also covered the handshake, and on a
// CPU-starved host a handshake past 100ms read as an undeclared idle-boundary
// SKIP (ga-8xk44z8s).
// Kills: a window not capped by the op timeout (3s), and a peek neither the
// window nor the op timeout bounds (the 30s sleep runs out); and an unset
// readWindow that moves the window off min(3s, OpTimeout).
func TestNonTmuxIdleBoundaryPeekBound(t *testing.T) {
	for _, tc := range []struct {
		opts Options
		want time.Duration
	}{
		{Options{OpTimeout: 100 * time.Millisecond}, 100 * time.Millisecond},
		{Options{OpTimeout: 30 * time.Second}, 3 * time.Second},
		{Options{OpTimeout: 30 * time.Second, readWindow: time.Second}, time.Second},
	} {
		if got := tc.opts.idleReadWindow(); got != tc.want {
			t.Errorf("window with OpTimeout %s, readWindow %s = %s, want %s", tc.opts.OpTimeout, tc.opts.readWindow, got, tc.want)
		}
	}

	b := reference.NonTmuxBodies()
	b["peek"] = "exec sleep 30"
	r := &runner{path: writeScript(t, t.TempDir(), b), opts: Options{OpTimeout: 100 * time.Millisecond}}
	start := time.Now()
	status, detail := opsPeekShows(context.Background(), r, "peek-bound", "GC_RPP_IDLE_READ_peek-bound")
	if status != StatusFail || !strings.Contains(detail, "carrier.ops idle read timed out after 100ms") {
		t.Errorf("hung peek = %s, %s", status, detail)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("peek exceeded short bound: %s", elapsed)
	}
}

func TestNonTmuxIdleBoundaryGatesOnTheDeclaration(t *testing.T) {
	for _, tc := range []struct {
		name, caps, peek string
		want             Status
	}{
		{"undeclared", `"carrier.ops"`, "exit 2", StatusSkip},
		{"missing peer broken", `"carrier.ops","idle-boundary"`, "exit 2", StatusFail},
		{"missing peer working", `"carrier.ops","idle-boundary"`, reference.NonTmuxBodies()["peek"], StatusPass},
		{"duplicate", `"carrier.ops","carrier.ops","idle-boundary","report-activity","report-attachment"`, reference.NonTmuxBodies()["peek"], StatusPass},
		{"unknown alongside", `"carrier.ops","carrier.future","idle-boundary","report-activity","report-attachment"`, reference.NonTmuxBodies()["peek"], StatusPass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runNonTmuxIdleOptions(t, map[string]string{"protocol": `echo '{"version":0,"capabilities":[` + tc.caps + `]}'`, "peek": tc.peek}, Options{})
			if r.Status != tc.want {
				t.Errorf("got %s, %s, want %s", r.Status, r.Detail, tc.want)
			}
			if tc.name == "missing peer working" && !strings.Contains(r.Detail, "takes effect only with") {
				t.Error("missing prerequisite note")
			}
		})
	}
}
