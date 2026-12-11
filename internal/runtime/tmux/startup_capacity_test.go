package tmux

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// deadPaneOps is a startOps fake whose pane has already died with the given
// exit facts, the shape startupDeadSessionError sees during the readiness wait.
func deadPaneOps(pane, status, signal string) *fakeStartOps {
	running := false
	return &fakeStartOps{
		hasSessionResult:       true,
		isSessionRunningResult: &running,
		capturePaneText:        pane,
		recordStartCrashPath:   "/city/.gc/runtime/sessions/worker/start-stderr.log",
		paneDeadStatus:         status,
		paneDeadSignal:         signal,
	}
}

func countCalls(ops *fakeStartOps, method string) int {
	n := 0
	for _, c := range ops.calls {
		if c.method == method {
			n++
		}
	}
	return n
}

// A launcher that exits EX_TEMPFAIL during startup declares an endpoint-wide
// refusal. The error must say so structurally while remaining the startup
// death it has always been, and the durable artifact must record the same exit
// status the classification used (read once, so the two cannot disagree).
func TestStartupDeadSessionError_ExitTempFailIsCapacity(t *testing.T) {
	ops := deadPaneOps("native broker tunnel 127.0.0.1:58443 is not listening", "75", "")

	err := startupDeadSessionError(ops, "worker")

	if !runtime.IsProviderCapacity(err) {
		t.Fatalf("error = %v, want a typed capacity refusal", err)
	}
	var capErr *runtime.CapacityError
	if !errors.As(err, &capErr) || capErr.ExitCode != runtime.ExitCodeTempFail || capErr.Source != runtime.CapacitySourceExitStatus {
		t.Fatalf("CapacityError = %+v, want ExitCode 75 from exit_status", capErr)
	}
	if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
		t.Fatalf("error = %v, want it to remain ErrSessionDiedDuringStartup", err)
	}
	if !strings.Contains(err.Error(), "is not listening") {
		t.Fatalf("error = %v, want the pane diagnostic preserved", err)
	}
	if got := countCalls(ops, "paneDeadInfo"); got != 1 {
		t.Fatalf("paneDeadInfo read %d times, want exactly once", got)
	}
	for _, c := range ops.calls {
		if c.method == "recordStartCrash" && (c.exitStatus != "75" || c.exitSignal != "") {
			t.Fatalf("recordStartCrash got status=%q signal=%q, want the classified 75", c.exitStatus, c.exitSignal)
		}
	}
	if countCalls(ops, "recordStartCrash") != 1 {
		t.Fatalf("calls = %+v, want one durable crash record", ops.calls)
	}
}

// The measured broker refusal exits 1 with an HTTP 503 in the pane. Pane text
// is never a capacity signal: only the exit status is.
func TestStartupDeadSessionError_BrokerTextWithExitOneIsNotCapacity(t *testing.T) {
	ops := deadPaneOps("native broker refused: HTTP 503 Service Unavailable", "1", "")

	err := startupDeadSessionError(ops, "worker")

	if runtime.IsProviderCapacity(err) {
		t.Fatalf("error = %v, want a session-specific startup death, not capacity", err)
	}
	if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
		t.Fatalf("error = %v, want ErrSessionDiedDuringStartup", err)
	}
}

// Only a clean exit 75 is a refusal. A missing status (no remain-on-exit
// corpse), a signal, or any other code stays session-specific. Signals are
// numeric, as tmux reports #{pane_dead_signal} on Linux.
func TestStartupDeadSessionError_SignalOrMissingStatusIsNotCapacity(t *testing.T) {
	cases := map[string]struct{ status, signal string }{
		"missing status":   {"", ""},
		"signal with 75":   {"75", "15"},
		"signal only":      {"", "9"},
		"killed exit code": {"137", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := startupDeadSessionError(deadPaneOps("boom", tc.status, tc.signal), "worker")
			if runtime.IsProviderCapacity(err) {
				t.Fatalf("status=%q signal=%q: error = %v, want not capacity", tc.status, tc.signal, err)
			}
			if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
				t.Fatalf("error = %v, want ErrSessionDiedDuringStartup", err)
			}
		})
	}
}

// Provider.Start skips the token-fenced teardown only for ErrServerDegraded and
// for runtime.ErrSessionExists, a name already held that this attempt did not
// create. A capacity refusal leaves a dead pane behind and must still be torn
// down.
func TestCapacityErrorIsNotServerDegraded(t *testing.T) {
	err := startupDeadSessionError(deadPaneOps("tunnel down", "75", ""), "worker")
	if !runtime.IsProviderCapacity(err) {
		t.Fatalf("precondition: error = %v, want capacity", err)
	}
	if errors.Is(err, ErrServerDegraded) {
		t.Fatalf("error = %v matches ErrServerDegraded; the failed start would not be cleaned up", err)
	}
}

// A launcher that exits 81 during startup postpones only its own session.
// The error is a typed postponement that still is the startup death it has
// always been, never capacity, and a signal-ended pane never postpones.
func TestStartupDeadSessionError_Exit81IsPostponed(t *testing.T) {
	ops := deadPaneOps("waiting for the workspace lease", "81", "")

	err := startupDeadSessionError(ops, "worker")

	if !runtime.IsStartPostponed(err) || runtime.IsProviderCapacity(err) {
		t.Fatalf("error = %v, want a postponement that is not capacity", err)
	}
	var postponed *runtime.StartPostponedError
	if !errors.As(err, &postponed) || postponed.ExitCode != runtime.ExitCodeStartPostponed {
		t.Fatalf("StartPostponedError = %+v, want ExitCode 81", postponed)
	}
	if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
		t.Fatalf("error = %v, want it to remain ErrSessionDiedDuringStartup", err)
	}
	if !strings.Contains(err.Error(), "waiting for the workspace lease") {
		t.Fatalf("error = %v, want the pane diagnostic preserved", err)
	}
	if countCalls(ops, "recordStartCrash") != 1 {
		t.Fatalf("calls = %+v, want one durable crash record", ops.calls)
	}

	signaled := startupDeadSessionError(deadPaneOps("killed", "81", "15"), "worker")
	if runtime.IsStartPostponed(signaled) || !errors.Is(signaled, runtime.ErrSessionDiedDuringStartup) {
		t.Fatalf("signaled error = %v, want a plain startup death", signaled)
	}
}

// Kills remain-on-exit left to a later tmux call: tmux reaps a pane whose
// command exits at once (a launcher's exit 81 or 75) before any later call
// lands, and with the pane goes the exit status the start classifies. So the
// create's own command list turns remain-on-exit on, right after new-session
// and ahead of any capture arm, on the argv path and the command-file path.
func TestNewSessionSetsRemainOnExitInTheCreateList(t *testing.T) {
	remain := []string{"set-option", "-t", "=gc-hold:", "remain-on-exit", "on"}
	for _, tc := range []struct {
		name string
		env  map[string]string
		mode runtime.ProgramStatusMode
	}{
		{"argv", map[string]string{"GC_RIG": "r"}, runtime.ProgramStatusOff},
		{"command file", map[string]string{testSecretKey: testSecret}, runtime.ProgramStatusOff},
		{"armed", map[string]string{"GC_RIG": "r"}, runtime.ProgramStatusOn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tm, rec, _, _ := captureTestTmux(t)
			tm.cfg.ProgramStatus = tc.mode
			rec.outs = []string{"%1"}
			if err := tm.newSessionWithCommandAndEnv("gc-hold", "/w", "launcher", tc.env, runtime.ProgramStatusArm{Capture: true}); err != nil {
				t.Fatal(err)
			}
			if len(rec.staged) == 1 {
				lines := strings.Split(rec.staged[0], " ; ")
				if len(lines) != 2 || !strings.HasPrefix(lines[0], "'new-session' ") || lines[1] != tmuxCommandLine(remain) {
					t.Fatalf("staged create %q, want new-session then remain-on-exit", rec.staged[0])
				}
				return
			}
			create := rec.calls[0]
			i := slices.Index(create, ";")
			if i < 0 || !slices.Contains(create[:i], "new-session") || len(create) < i+1+len(remain) || !slices.Equal(create[i+1:i+1+len(remain)], remain) {
				t.Fatalf("create %q, want remain-on-exit right after new-session", create)
			}
			rest := create[i+1+len(remain):]
			if armed := slices.Contains(rest, programTapOption); armed != (tc.mode == runtime.ProgramStatusOn) || (!armed && len(rest) != 0) {
				t.Fatalf("create %q: after remain-on-exit %q, want the capture arm under on and nothing under off", create, rest)
			}
		})
	}
}

// A create list whose remain-on-exit fails after new-session printed the new
// pane leaves the session created: the create succeeds, the session is marked
// like any other and the failure is logged (Start sets remain-on-exit again).
func TestNewSessionRemainOnExitFailureStillCreates(t *testing.T) {
	tm, rec, warnings, _ := captureTestTmux(t)
	tm.cfg.ProgramStatus = runtime.ProgramStatusOff
	rec.errs = []error{&tmuxOutputError{Stdout: "%9", Err: errors.New("tmux set-option: no such window")}}

	if err := tm.NewSessionWithCommandAndEnv("gc-hold", "", "launcher", map[string]string{"GC_RIG": "r"}); err != nil {
		t.Fatalf("create = %v, want nil: the session exists", err)
	}

	marked := false
	for _, c := range rec.calls[1:] {
		marked = marked || strings.Contains(strings.Join(c, " "), "set-option -p -F -t %9 "+agentPaneOption)
	}
	if !marked {
		t.Fatalf("the created pane was not marked: %q", rec.calls)
	}
	if !strings.Contains(warnings.String(), "gc-hold") || !strings.Contains(warnings.String(), "no such window") {
		t.Fatalf("the failed remain-on-exit was not logged: %q", warnings.String())
	}
}
