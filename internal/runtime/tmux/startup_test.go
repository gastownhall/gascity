package tmux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
)

func boolPtr(b bool) *bool { return &b }

func fallbackPromptDir(tmpRoot string) string {
	return filepath.Join(tmpRoot, fmt.Sprintf(".gc-%d", os.Getuid()), "tmux-prompts")
}

// startCall records a single invocation on fakeStartOps with full arguments.
type startCall struct {
	method       string
	name         string
	workDir      string
	command      string
	env          map[string]string
	processNames []string
	rc           *RuntimeConfig
	timeout      time.Duration
	// ctxErr is the context's Err() when the call was made, so a test can
	// prove a step ran on a live context.
	ctxErr error
	// exitStatus and exitSignal are the dead-pane facts recordStartCrash was
	// handed, so a test can prove the artifact records what was classified.
	exitStatus string
	exitSignal string
	// mouseOn is the value applyMouseMode was handed.
	mouseOn bool
}

// fakeStartOps records calls with full arguments and simulates outcomes
// for doStartSession tests.
type fakeStartOps struct {
	calls []startCall

	// createSession returns errors from this slice sequentially.
	// First call returns createErrs[0], second call returns createErrs[1], etc.
	// If the slice is exhausted, returns nil.
	createErrs []error
	createIdx  int

	respawnErr  error
	respawnHook func()

	isSessionRunningResult     *bool
	isRuntimeRunningResult     bool
	isRuntimeRunningErr        error
	killErr                    error
	waitCommandErr             error
	acceptStartupDialogsErr    error
	waitReadyErr               error
	createSessionHook          func()
	waitCommandHook            func()
	acceptStartupDialogsHook   func()
	waitReadyHook              func()
	hasSessionHook             func()
	sendKeysHook               func()
	runSetupCommandHook        func(string)
	hasSessionResult           bool
	hasSessionErr              error
	setRemainOnExitErr         error
	disableMouseAndActivityErr error
	applyMouseModeErr          error
	runSetupCommandErr         error
	sendKeysErr                error
	// sendKeysErrs, if non-empty, is consumed sequentially across calls
	// (like createErrs) and takes priority over sendKeysErr — used to
	// simulate a startup nudge that confirms on a later retry attempt.
	sendKeysErrs               []error
	sendKeysIdx                int
	capturePaneText            string
	capturePaneErr             error
	recordStartCrashPath       string
	recordUnconfirmedNudgePath string
	paneDeadStatus             string
	paneDeadSignal             string

	paneBusyResult bool
	paneBusyErr    error
}

type errReader struct{}

func (errReader) Read(_ []byte) (int, error) {
	return 0, io.ErrUnexpectedEOF
}

func (f *fakeStartOps) createSession(name, workDir, command string, env map[string]string) error {
	f.calls = append(f.calls, startCall{
		method:  "createSession",
		name:    name,
		workDir: workDir,
		command: command,
		env:     env,
	})
	if f.createSessionHook != nil {
		f.createSessionHook()
	}
	if f.createIdx < len(f.createErrs) {
		err := f.createErrs[f.createIdx]
		f.createIdx++
		return err
	}
	return nil
}

func (f *fakeStartOps) respawnAgent(name, workDir, command string, env map[string]string) error {
	f.calls = append(f.calls, startCall{
		method:  "respawnAgent",
		name:    name,
		workDir: workDir,
		command: command,
		env:     env,
	})
	if f.respawnHook != nil {
		f.respawnHook()
	}
	return f.respawnErr
}

func (f *fakeStartOps) isSessionRunning(name string) bool {
	f.calls = append(f.calls, startCall{
		method: "isSessionRunning",
		name:   name,
	})
	if f.isSessionRunningResult == nil {
		return true
	}
	return *f.isSessionRunningResult
}

func (f *fakeStartOps) isRuntimeRunning(name string, processNames []string) (bool, error) {
	f.calls = append(f.calls, startCall{
		method:       "isRuntimeRunning",
		name:         name,
		processNames: processNames,
	})
	return f.isRuntimeRunningResult, f.isRuntimeRunningErr
}

func (f *fakeStartOps) killSession(name string) error {
	f.calls = append(f.calls, startCall{method: "killSession", name: name})
	return f.killErr
}

func (f *fakeStartOps) waitForCommand(_ context.Context, name string, timeout time.Duration) error {
	f.calls = append(f.calls, startCall{
		method:  "waitForCommand",
		name:    name,
		timeout: timeout,
	})
	if f.waitCommandHook != nil {
		f.waitCommandHook()
	}
	return f.waitCommandErr
}

func (f *fakeStartOps) acceptStartupDialogs(_ context.Context, name string) error {
	f.calls = append(f.calls, startCall{method: "acceptStartupDialogs", name: name})
	if f.acceptStartupDialogsHook != nil {
		f.acceptStartupDialogsHook()
	}
	return f.acceptStartupDialogsErr
}

func (f *fakeStartOps) waitForReady(_ context.Context, name string, rc *RuntimeConfig, timeout time.Duration) error {
	f.calls = append(f.calls, startCall{
		method:  "waitForReady",
		name:    name,
		rc:      rc,
		timeout: timeout,
	})
	if f.waitReadyHook != nil {
		f.waitReadyHook()
	}
	return f.waitReadyErr
}

func (f *fakeStartOps) hasSession(name string) (bool, error) {
	f.calls = append(f.calls, startCall{method: "hasSession", name: name})
	if f.hasSessionHook != nil {
		f.hasSessionHook()
	}
	return f.hasSessionResult, f.hasSessionErr
}

func (f *fakeStartOps) sendKeys(name, text string) error {
	f.calls = append(f.calls, startCall{method: "sendKeys", name: name, command: text})
	if f.sendKeysHook != nil {
		f.sendKeysHook()
	}
	if f.sendKeysIdx < len(f.sendKeysErrs) {
		err := f.sendKeysErrs[f.sendKeysIdx]
		f.sendKeysIdx++
		return err
	}
	return f.sendKeysErr
}

func (f *fakeStartOps) paneBusy(name string) (bool, error) {
	f.calls = append(f.calls, startCall{method: "paneBusy", name: name})
	return f.paneBusyResult, f.paneBusyErr
}

func (f *fakeStartOps) setRemainOnExit(name string) error {
	f.calls = append(f.calls, startCall{method: "setRemainOnExit", name: name})
	return f.setRemainOnExitErr
}

func (f *fakeStartOps) disableMouseAndActivity(name string) error {
	f.calls = append(f.calls, startCall{method: "disableMouseAndActivity", name: name})
	return f.disableMouseAndActivityErr
}

func (f *fakeStartOps) applyMouseMode(name string, mouseOn bool) error {
	f.calls = append(f.calls, startCall{method: "applyMouseMode", name: name, mouseOn: mouseOn})
	return f.applyMouseModeErr
}

func (f *fakeStartOps) capturePane(name string, _ int) (string, error) {
	f.calls = append(f.calls, startCall{method: "capturePane", name: name})
	return f.capturePaneText, f.capturePaneErr
}

func (f *fakeStartOps) paneDeadInfo(name string) (string, string) {
	f.calls = append(f.calls, startCall{method: "paneDeadInfo", name: name})
	return f.paneDeadStatus, f.paneDeadSignal
}

func (f *fakeStartOps) recordStartCrash(name, _, status, signal string) string {
	f.calls = append(f.calls, startCall{method: "recordStartCrash", name: name, exitStatus: status, exitSignal: signal})
	return f.recordStartCrashPath
}

func (f *fakeStartOps) recordUnconfirmedNudge(name, _ string, _ error) string {
	f.calls = append(f.calls, startCall{method: "recordUnconfirmedNudge", name: name})
	return f.recordUnconfirmedNudgePath
}

func (f *fakeStartOps) runSetupCommand(ctx context.Context, cmd string, env map[string]string, timeout time.Duration) error {
	f.calls = append(f.calls, startCall{
		method:  "runSetupCommand",
		command: cmd,
		env:     env,
		timeout: timeout,
		ctxErr:  ctx.Err(),
	})
	if f.runSetupCommandHook != nil {
		f.runSetupCommandHook(cmd)
	}
	if f.runSetupCommandErr != nil {
		return f.runSetupCommandErr
	}
	return nil
}

// callMethods returns just the method names for sequence assertions.
func (f *fakeStartOps) callMethods() []string {
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = c.method
	}
	return out
}

// assertCallSequence is a helper that verifies the method call sequence.
func assertCallSequence(t *testing.T, ops *fakeStartOps, want []string) {
	t.Helper()
	got := ops.callMethods()
	if len(got) != len(want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	for i, c := range got {
		if c != want[i] {
			t.Errorf("call %d = %q, want %q", i, c, want[i])
		}
	}
}

func containsMethod(methods []string, method string) bool {
	return methodIndex(methods, method) >= 0
}

func methodIndex(methods []string, method string) int {
	for i, got := range methods {
		if got == method {
			return i
		}
	}
	return -1
}

func callsByMethod(t *testing.T, ops *fakeStartOps, method string, wantCount int) []startCall {
	t.Helper()
	var matches []startCall
	for _, call := range ops.calls {
		if call.method == method {
			matches = append(matches, call)
		}
	}
	if len(matches) != wantCount {
		t.Fatalf("%s calls = %d, want %d; all calls = %v", method, len(matches), wantCount, ops.callMethods())
	}
	return matches
}

// ---------------------------------------------------------------------------
// doStartSession tests
// ---------------------------------------------------------------------------

func TestDoStartSession_FireAndForget(t *testing.T) {
	ops := &fakeStartOps{}

	err := doStartSession(context.Background(), ops, "test-sess", runtime.Config{
		WorkDir: "/w",
		Command: "sleep 300",
	}, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// No hints → createSession + session-level tmux options.
	assertCallSequence(t, ops, []string{"createSession", "setRemainOnExit", "disableMouseAndActivity"})

	// Verify arguments were passed through.
	c := ops.calls[0]
	if c.name != "test-sess" {
		t.Errorf("createSession name = %q, want %q", c.name, "test-sess")
	}
	if c.workDir != "/w" {
		t.Errorf("createSession workDir = %q, want %q", c.workDir, "/w")
	}
	if c.command != "sleep 300" {
		t.Errorf("createSession command = %q, want %q", c.command, "sleep 300")
	}
}

func TestDoStartSession_MouseOffDefaultDisables(t *testing.T) {
	ops := &fakeStartOps{}

	err := doStartSession(context.Background(), ops, "test-sess", runtime.Config{
		WorkDir: "/w",
		Command: "sleep 300",
	}, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	methods := ops.callMethods()
	if !containsMethod(methods, "disableMouseAndActivity") {
		t.Fatalf("disableMouseAndActivity not called; calls = %v", methods)
	}
	remainIdx := methodIndex(methods, "setRemainOnExit")
	disableIdx := methodIndex(methods, "disableMouseAndActivity")
	if remainIdx == -1 || disableIdx == -1 || disableIdx != remainIdx+1 {
		t.Fatalf("disableMouseAndActivity should immediately follow setRemainOnExit; calls = %v", methods)
	}
}

func TestDoStartSession_MouseOnSkipsDisable(t *testing.T) {
	ops := &fakeStartOps{}

	err := doStartSession(context.Background(), ops, "test-sess", runtime.Config{
		WorkDir: "/w",
		Command: "sleep 300",
		MouseOn: true,
	}, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	methods := ops.callMethods()
	if containsMethod(methods, "disableMouseAndActivity") {
		t.Fatalf("disableMouseAndActivity called with MouseOn=true; calls = %v", methods)
	}
}

func TestEnsureInstanceTokenReturnsErrorWhenReaderFails(t *testing.T) {
	oldReader := instanceTokenReader
	instanceTokenReader = errReader{}
	defer func() {
		instanceTokenReader = oldReader
	}()

	if _, err := ensureInstanceToken(nil); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("ensureInstanceToken error = %v, want %v", err, io.ErrUnexpectedEOF)
	}
}

func TestInjectSessionRuntimeHintsEnvAddsReadyPromptPrefix(t *testing.T) {
	env := injectSessionRuntimeHintsEnv(map[string]string{"GC_PROVIDER": "gemini"}, runtime.Config{
		ReadyPromptPrefix: "> ",
	})
	if got := env[sessionReadyPromptEnvKey]; got != "> " {
		t.Fatalf("%s = %q, want %q", sessionReadyPromptEnvKey, got, "> ")
	}
	if got := env["GC_PROVIDER"]; got != "gemini" {
		t.Fatalf("GC_PROVIDER = %q, want %q", got, "gemini")
	}
}

func TestInjectSessionRuntimeHintsEnvAddsProviderName(t *testing.T) {
	env := injectSessionRuntimeHintsEnv(nil, runtime.Config{
		ProviderName: "kimi",
	})
	if got := env["GC_PROVIDER"]; got != "kimi" {
		t.Fatalf("GC_PROVIDER = %q, want %q", got, "kimi")
	}
}

func TestInjectSessionRuntimeHintsEnvPreservesExplicitProvider(t *testing.T) {
	env := injectSessionRuntimeHintsEnv(map[string]string{"GC_PROVIDER": "custom"}, runtime.Config{
		ProviderName: "kimi",
	})
	if got := env["GC_PROVIDER"]; got != "custom" {
		t.Fatalf("GC_PROVIDER = %q, want %q", got, "custom")
	}
}

func TestDoStartSession_FullSequence(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		WorkDir:                "/proj",
		Command:                "claude",
		Env:                    map[string]string{"GC_AGENT": "mayor"},
		ReadyPromptPrefix:      "> ",
		ReadyDelayMs:           5000,
		ProcessNames:           []string{"claude", "node"},
		EmitsPermissionWarning: true,
	}

	err := doStartSession(context.Background(), ops, "gc-city-mayor", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"waitForReady",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
	})

	// Verify createSession got full config.
	create := ops.calls[0]
	if create.workDir != "/proj" {
		t.Errorf("createSession workDir = %q, want %q", create.workDir, "/proj")
	}
	if create.command != "env -u CI -u NO_COLOR claude" {
		t.Errorf("createSession command = %q, want %q", create.command, "env -u CI -u NO_COLOR claude")
	}
	if create.env["GC_AGENT"] != "mayor" {
		t.Errorf("createSession env = %v, want GC_AGENT=mayor", create.env)
	}

	// Verify session name flows to all ops.
	for i, c := range ops.calls {
		if c.name != "gc-city-mayor" {
			t.Errorf("call %d (%s): name = %q, want %q", i, c.method, c.name, "gc-city-mayor")
		}
	}

	// Verify waitForCommand got the right timeout.
	wfc := ops.calls[3]
	if wfc.timeout != 30*time.Second {
		t.Errorf("waitForCommand timeout = %v, want %v", wfc.timeout, 30*time.Second)
	}

	// Verify waitForReady got correct RuntimeConfig and timeout.
	wfr := ops.calls[5]
	if wfr.timeout != 10*time.Second {
		t.Errorf("waitForReady timeout = %v, want %v", wfr.timeout, 10*time.Second)
	}
	if wfr.rc == nil || wfr.rc.Tmux == nil {
		t.Fatal("waitForReady rc is nil")
	}
	if wfr.rc.Tmux.ReadyPromptPrefix != "> " {
		t.Errorf("rc.ReadyPromptPrefix = %q, want %q", wfr.rc.Tmux.ReadyPromptPrefix, "> ")
	}
	if wfr.rc.Tmux.ReadyDelayMs != 5000 {
		t.Errorf("rc.ReadyDelayMs = %d, want %d", wfr.rc.Tmux.ReadyDelayMs, 5000)
	}
	if len(wfr.rc.Tmux.ProcessNames) != 2 || wfr.rc.Tmux.ProcessNames[0] != "claude" {
		t.Errorf("rc.ProcessNames = %v, want [claude node]", wfr.rc.Tmux.ProcessNames)
	}
}

func TestDoStartSession_ReturnsContextCanceledAfterBestEffortReadyWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ops := &fakeStartOps{
		hasSessionResult: true,
		waitReadyHook:    cancel,
	}

	cfg := runtime.Config{
		WorkDir:                "/proj",
		Command:                "claude",
		ReadyPromptPrefix:      "> ",
		ReadyDelayMs:           5000,
		ProcessNames:           []string{"claude"},
		EmitsPermissionWarning: true,
	}

	err := doStartSession(ctx, ops, "gc-city-mayor", cfg, DefaultConfig().SetupTimeout)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context canceled", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"waitForReady",
	})
}

func TestDoStartSession_DoesNotRunSessionSetupAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ops := &fakeStartOps{
		hasSessionResult: true,
		hasSessionHook:   cancel,
	}

	cfg := runtime.Config{
		Command:                "claude",
		ProcessNames:           []string{"claude"},
		ReadyPromptPrefix:      "> ",
		ReadyDelayMs:           1,
		EmitsPermissionWarning: true,
		SessionSetup:           []string{"echo setup"},
	}

	err := doStartSession(ctx, ops, "test", cfg, DefaultConfig().SetupTimeout)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context canceled", err)
	}
	for _, call := range ops.calls {
		if call.method == "runSetupCommand" {
			t.Fatalf("runSetupCommand should not execute after cancellation: %#v", ops.calls)
		}
	}
}

func TestDoStartSession_DoesNotNudgeAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ops := &fakeStartOps{
		hasSessionResult:    true,
		runSetupCommandHook: func(_ string) { cancel() },
	}

	cfg := runtime.Config{
		Command:                "claude",
		ProcessNames:           []string{"claude"},
		ReadyPromptPrefix:      "> ",
		ReadyDelayMs:           1,
		EmitsPermissionWarning: true,
		SessionSetup:           []string{"echo setup"},
		Nudge:                  "hello",
	}

	err := doStartSession(ctx, ops, "test", cfg, DefaultConfig().SetupTimeout)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context canceled", err)
	}
	for _, call := range ops.calls {
		if call.method == "sendKeys" {
			t.Fatalf("sendKeys should not execute after cancellation: %#v", ops.calls)
		}
	}
}

func TestDoStartSession_DoesNotRunSessionLiveAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ops := &fakeStartOps{
		hasSessionResult: true,
		sendKeysHook:     cancel,
	}

	cfg := runtime.Config{
		Command:                "claude",
		ProcessNames:           []string{"claude"},
		ReadyPromptPrefix:      "> ",
		ReadyDelayMs:           1,
		EmitsPermissionWarning: true,
		SessionSetup:           []string{"echo setup"},
		Nudge:                  "hello",
		SessionLive:            []string{"echo live"},
	}

	err := doStartSession(ctx, ops, "test", cfg, DefaultConfig().SetupTimeout)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context canceled", err)
	}
	liveCalls := 0
	for _, call := range ops.calls {
		if call.method == "runSetupCommand" && call.command == "echo live" {
			liveCalls++
		}
	}
	if liveCalls != 0 {
		t.Fatalf("session_live should not execute after cancellation: %#v", ops.calls)
	}
}

func TestDoStartSession_CreateFails(t *testing.T) {
	ops := &fakeStartOps{
		createErrs: []error{errors.New("tmux not found")},
	}

	err := doStartSession(context.Background(), ops, "test", runtime.Config{Command: "sleep 300"}, DefaultConfig().SetupTimeout)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "creating session") {
		t.Errorf("error = %q, want 'creating session'", err)
	}

	assertCallSequence(t, ops, []string{"createSession"})
}

func TestDoStartSession_CreateRetriesNoServer(t *testing.T) {
	ops := &fakeStartOps{
		createErrs: []error{ErrNoServer, nil},
	}

	err := doStartSession(context.Background(), ops, "test", runtime.Config{Command: "sleep 300"}, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{"createSession", "createSession", "setRemainOnExit", "disableMouseAndActivity"})
}

func TestDoStartSession_SessionDiesDuringStartup(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: false, // session died
	}

	cfg := runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "died during startup") {
		t.Errorf("error = %q, want 'died during startup'", err)
	}
	if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
		t.Errorf("error = %v, want ErrSessionDiedDuringStartup", err)
	}
}

func TestDoStartSession_MissingFinalSessionDoesNotCapturePrefixSibling(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: false,
		capturePaneText:  "prefix sibling output must not leak",
	}

	cfg := runtime.Config{
		Command:      "codex",
		ProcessNames: []string{"codex"},
	}

	err := doStartSession(context.Background(), ops, "mayor", cfg, DefaultConfig().SetupTimeout)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
		t.Fatalf("error = %v, want ErrSessionDiedDuringStartup", err)
	}
	if !strings.Contains(err.Error(), "session \"mayor\"") {
		t.Fatalf("error = %v, want session name", err)
	}
	if strings.Contains(err.Error(), "prefix sibling output") || strings.Contains(err.Error(), "last pane output") {
		t.Fatalf("error = %v, should not include pane output for missing exact session", err)
	}
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"acceptStartupDialogs",
		"hasSession",
	})
}

func TestDoStartSession_ReadyDeadlineWithDeadPaneReportsProviderCrash(t *testing.T) {
	running := false
	ops := &fakeStartOps{
		waitReadyErr:           context.DeadlineExceeded,
		hasSessionResult:       true,
		isSessionRunningResult: &running,
		capturePaneText: "WARNING: proceeding, even though we could not update PATH: Operation not permitted (os error 1)\n" +
			"Error: Operation not permitted (os error 1)\n" +
			"Pane is dead",
	}

	cfg := runtime.Config{
		Command:           "codex",
		ProcessNames:      []string{"codex"},
		ReadyPromptPrefix: "› ",
	}

	err := doStartSession(context.Background(), ops, "mayor", cfg, DefaultConfig().SetupTimeout)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
		t.Fatalf("error = %v, want ErrSessionDiedDuringStartup", err)
	}
	if strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
		t.Fatalf("error = %v, should not surface generic deadline after pane died", err)
	}
	for _, want := range []string{"session \"mayor\"", "Operation not permitted", "Pane is dead"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want substring %q", err, want)
		}
	}
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"waitForReady",
		"hasSession",
		"isSessionRunning",
		"capturePane",
		"paneDeadInfo",
		"recordStartCrash",
	})
}

func TestDoStartSession_FinalDeadPaneReportsProviderCrash(t *testing.T) {
	running := false
	ops := &fakeStartOps{
		hasSessionResult:       true,
		isSessionRunningResult: &running,
		capturePaneText:        "panic: startup failed\nPane is dead",
	}

	cfg := runtime.Config{
		Command:      "codex",
		ProcessNames: []string{"codex"},
	}

	err := doStartSession(context.Background(), ops, "mayor", cfg, DefaultConfig().SetupTimeout)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
		t.Fatalf("error = %v, want ErrSessionDiedDuringStartup", err)
	}
	for _, want := range []string{"session \"mayor\"", "startup failed", "Pane is dead"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want substring %q", err, want)
		}
	}
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
		"capturePane",
		"paneDeadInfo",
		"recordStartCrash",
	})
}

func TestDoStartSession_FinalDeadPaneCaptureErrorFallsBack(t *testing.T) {
	running := false
	ops := &fakeStartOps{
		hasSessionResult:       true,
		isSessionRunningResult: &running,
		capturePaneErr:         errors.New("capture failed"),
	}

	cfg := runtime.Config{
		Command:      "codex",
		ProcessNames: []string{"codex"},
	}

	err := doStartSession(context.Background(), ops, "mayor", cfg, DefaultConfig().SetupTimeout)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
		t.Fatalf("error = %v, want ErrSessionDiedDuringStartup", err)
	}
	if !strings.Contains(err.Error(), "session \"mayor\"") {
		t.Fatalf("error = %v, want session name", err)
	}
	if strings.Contains(err.Error(), "last pane output") || strings.Contains(err.Error(), "capture failed") {
		t.Fatalf("error = %v, want fallback without pane/capture detail", err)
	}
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
		"capturePane",
		"paneDeadInfo",
		"recordStartCrash",
	})
}

func TestDoStartSession_DeadPaneRecordsDurableDiagnostic(t *testing.T) {
	running := false
	ops := &fakeStartOps{
		hasSessionResult:       true,
		isSessionRunningResult: &running,
		capturePaneText:        "panic: startup failed\nPane is dead",
		recordStartCrashPath:   "/city/.gc/runtime/sessions/mayor/start-stderr.log",
	}

	cfg := runtime.Config{
		Command:      "codex",
		ProcessNames: []string{"codex"},
	}

	err := doStartSession(context.Background(), ops, "mayor", cfg, DefaultConfig().SetupTimeout)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
		t.Fatalf("error = %v, want ErrSessionDiedDuringStartup", err)
	}
	for _, want := range []string{"diagnostic written to", "start-stderr.log", "startup failed"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want substring %q", err, want)
		}
	}
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
		"capturePane",
		"paneDeadInfo",
		"recordStartCrash",
	})
}

func TestDoStartSession_HasSessionError(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionErr: errors.New("tmux crashed"),
	}

	cfg := runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "verifying session") {
		t.Errorf("error = %q, want 'verifying session'", err)
	}
}

// ---------------------------------------------------------------------------
// Individual hint tests — each hint field activates specific steps
// ---------------------------------------------------------------------------

func TestDoStartSession_ProcessNamesOnly(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:      "codex",
		ProcessNames: []string{"codex"},
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// ProcessNames → waitForCommand + acceptStartupDialogs + hasSession.
	// No waitForReady.
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
	})

	// Verify isRuntimeRunning sees the process names in zombie detection path.
	// (Here create succeeded, so isRuntimeRunning isn't called.)
}

func TestDoStartSession_KimiSkipsStartupDialogAcceptance(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:              "sh -c 'exec kimi --yolo --no-thinking'",
		ProviderName:         "wrapped-kimi",
		ProcessNames:         []string{"kimi", "python"},
		ReadyDelayMs:         5000,
		AcceptStartupDialogs: boolPtr(false),
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"waitForReady",
		"hasSession",
		"isSessionRunning",
	})
}

func TestDoStartSessionReturnsNudgeDeliveryError(t *testing.T) {
	wantCalls := []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"hasSession",
		"isSessionRunning",
		"sendKeys",
	}

	t.Run("generic delivery error is fatal", func(t *testing.T) {
		ops := &fakeStartOps{
			hasSessionResult: true,
			sendKeysErr:      errors.New("command too long"),
		}

		cfg := runtime.Config{
			Command: "kimi",
			Nudge:   strings.Repeat("startup prompt\n", 100),
		}

		err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
		if err == nil {
			t.Fatal("expected startup nudge delivery error, got nil")
		}
		if !strings.Contains(err.Error(), "sending startup nudge") {
			t.Fatalf("error = %v, want startup nudge context", err)
		}
		if !strings.Contains(err.Error(), "command too long") {
			t.Fatalf("error = %v, want original nudge error", err)
		}

		assertCallSequence(t, ops, wantCalls)
	})

	// The startup nudge has no retry-capable caller beyond
	// sendStartupNudgeWithRetry's own bounded ladder, so an unconfirmed
	// submit that never clears — even after exhausting every backoff — must
	// not fail the start: the keystrokes reached tmux and the session is
	// already verified alive. Only genuine delivery errors are fatal (above).
	t.Run("unconfirmed submit is not fatal but is durably recorded after exhausting retries", func(t *testing.T) {
		origBackoffs := startupNudgeRetryBackoffs
		startupNudgeRetryBackoffs = []time.Duration{time.Millisecond, time.Millisecond}
		defer func() { startupNudgeRetryBackoffs = origBackoffs }()
		ops := &fakeStartOps{
			hasSessionResult:           true,
			sendKeysErr:                fmt.Errorf("%w: session %q", ErrNudgeSubmitUnconfirmed, "test"),
			recordUnconfirmedNudgePath: "/city/.gc/sessions/test/startup-nudge-unconfirmed.log",
		}

		cfg := runtime.Config{
			Command: "claude",
			Nudge:   "startup prompt",
		}

		if err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout); err != nil {
			t.Fatalf("doStartSession = %v, want nil for an unconfirmed startup nudge", err)
		}

		// One initial attempt plus one retry per shrunk backoff.
		callsByMethod(t, ops, "sendKeys", len(startupNudgeRetryBackoffs)+1)
		// dr-6siig: an unconfirmed startup nudge has no retry-capable caller
		// (Start returns nil, so nothing requeues it), so it must leave a
		// durable artifact for a later observer instead of only a stderr
		// line that vanishes with the process.
		callsByMethod(t, ops, "recordUnconfirmedNudge", 1)
	})

	// Same reasoning as above: a submit proven delivered but never observed
	// busy (composer drained before the confirm budget saw it) must not fail
	// the start either. It also gets the same durable artifact as the
	// unconfirmed case above — the stderr warning alone vanishes with the
	// process, and this case never retries (see adapter.go), so the artifact
	// is the only trace left for a later observer.
	t.Run("delivered-but-unobserved submit is not fatal", func(t *testing.T) {
		ops := &fakeStartOps{
			hasSessionResult:           true,
			sendKeysErr:                fmt.Errorf("%w: session %q", ErrNudgeSubmitDeliveredUnobserved, "test"),
			recordUnconfirmedNudgePath: "/city/.gc/sessions/test/startup-nudge-unconfirmed.log",
		}

		cfg := runtime.Config{
			Command: "claude",
			Nudge:   "startup prompt",
		}

		if err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout); err != nil {
			t.Fatalf("doStartSession = %v, want nil for a delivered-but-unobserved startup nudge", err)
		}

		// Exactly one attempt: unlike the unconfirmed case, this ladder never
		// retries a delivered-but-unobserved submit (refs ga-civwyz).
		callsByMethod(t, ops, "sendKeys", 1)
		callsByMethod(t, ops, "recordUnconfirmedNudge", 1)
	})

	// An auth-dead pane cannot recover in-process: unlike an unconfirmed
	// submit, this must fail the start rather than warn, so the session never
	// comes up reported active on an account that cannot answer. It is not
	// retried either — every resend would die on the same banner — and it
	// leaves no unconfirmed-nudge artifact, because the start itself fails.
	t.Run("auth failure is fatal and never retried", func(t *testing.T) {
		ops := &fakeStartOps{
			hasSessionResult: true,
			sendKeysErr:      fmt.Errorf("%w: session %q", ErrNudgeSubmitAuthFailed, "test"),
		}

		cfg := runtime.Config{
			Command: "claude",
			Nudge:   "startup prompt",
		}

		err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
		if !errors.Is(err, ErrNudgeSubmitAuthFailed) {
			t.Fatalf("doStartSession = %v, want an ErrNudgeSubmitAuthFailed chain", err)
		}

		callsByMethod(t, ops, "sendKeys", 1)
		callsByMethod(t, ops, "recordUnconfirmedNudge", 0)
	})

	// A startup turn (prompt_mode = "arg") that outlasts the ladder holds
	// every attempt's interrupting submit, so the nudge was never delivered.
	// The busy pane is that turn, not the nudge landing: the start must not
	// read it as delivery, and it must not fail either. It warns and leaves
	// the durable artifact, as an unconfirmed nudge does.
	t.Run("busy deferral is not fatal and never read as delivered", func(t *testing.T) {
		origBackoffs := startupNudgeRetryBackoffs
		startupNudgeRetryBackoffs = []time.Duration{time.Millisecond, time.Millisecond}
		defer func() { startupNudgeRetryBackoffs = origBackoffs }()
		ops := &fakeStartOps{
			hasSessionResult:           true,
			sendKeysErr:                fmt.Errorf("%w: session %q: its submit keys were held back", runtime.ErrSessionBusy, "test"),
			paneBusyResult:             true,
			recordUnconfirmedNudgePath: "/city/.gc/sessions/test/startup-nudge-unconfirmed.log",
		}

		cfg := runtime.Config{
			Command: "codex",
			Nudge:   "startup prompt",
		}

		if err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout); err != nil {
			t.Fatalf("doStartSession = %v, want nil for a deferred startup nudge", err)
		}
		callsByMethod(t, ops, "sendKeys", len(startupNudgeRetryBackoffs)+1)
		callsByMethod(t, ops, "paneBusy", 0)
		callsByMethod(t, ops, "recordUnconfirmedNudge", 1)
	})

	// A held submit whose draft would not clear left the nudge typed but
	// unsent: no retry (a re-paste would land on that draft), no start
	// failure, and the durable artifact.
	t.Run("held draft that would not clear is not fatal", func(t *testing.T) {
		ops := &fakeStartOps{
			hasSessionResult:           true,
			sendKeysErr:                fmt.Errorf("%w: session %q", errNudgeSubmitHeld, "test"),
			recordUnconfirmedNudgePath: "/city/.gc/sessions/test/startup-nudge-unconfirmed.log",
		}

		cfg := runtime.Config{
			Command: "codex",
			Nudge:   "startup prompt",
		}

		if err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout); err != nil {
			t.Fatalf("doStartSession = %v, want nil for a held startup nudge", err)
		}
		callsByMethod(t, ops, "sendKeys", 1)
		callsByMethod(t, ops, "recordUnconfirmedNudge", 1)
	})
}

// TestSendStartupNudgeWithRetry_BusyDeferralIsRetriedNeverDelivered: an
// attempt deferred because a turn held its interrupting submit
// (runtime.ErrSessionBusy) sent no submit, so the pane reading busy after it
// is the turn that held it, not the nudge landing. The ladder re-runs the
// delivery instead of returning nil, and hands the deferral back once its
// backoffs are spent.
func TestSendStartupNudgeWithRetry_BusyDeferralIsRetriedNeverDelivered(t *testing.T) {
	calls, busyCalls := 0, 0
	send := func() error {
		calls++
		return fmt.Errorf("%w: session %q: its submit keys were held back", runtime.ErrSessionBusy, "test")
	}
	busy := func() (bool, error) {
		busyCalls++
		return true, nil
	}
	err := sendStartupNudgeWithRetry(context.Background(), send, func(time.Duration) {}, busy)
	if !errors.Is(err, runtime.ErrSessionBusy) {
		t.Fatalf("err = %v, want runtime.ErrSessionBusy: a held submit is not a delivery", err)
	}
	if want := len(startupNudgeRetryBackoffs) + 1; calls != want {
		t.Fatalf("send calls = %d, want %d", calls, want)
	}
	if busyCalls != 0 {
		t.Fatalf("busy calls = %d, want 0: busy after a deferral proves nothing about the nudge", busyCalls)
	}
}

// TestSendStartupNudgeWithRetry_DeliversAfterABusyDeferral: once the turn
// that held the submit ends, a later attempt delivers.
func TestSendStartupNudgeWithRetry_DeliversAfterABusyDeferral(t *testing.T) {
	calls := 0
	send := func() error {
		calls++
		if calls < 3 {
			return fmt.Errorf("%w: session %q", runtime.ErrSessionBusy, "test")
		}
		return nil
	}
	busy := func() (bool, error) { return true, nil }
	if err := sendStartupNudgeWithRetry(context.Background(), send, func(time.Duration) {}, busy); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if calls != 3 {
		t.Fatalf("send calls = %d, want 3", calls)
	}
}

// TestSendStartupNudgeWithRetry_HeldDraftIsNotRetried: a held submit whose
// draft would not clear left the message typed; re-running the delivery would
// paste onto it, so the ladder returns it at once.
func TestSendStartupNudgeWithRetry_HeldDraftIsNotRetried(t *testing.T) {
	calls, slept := 0, false
	send := func() error {
		calls++
		return fmt.Errorf("%w: session %q", errNudgeSubmitHeld, "test")
	}
	err := sendStartupNudgeWithRetry(context.Background(), send, func(time.Duration) { slept = true }, nil)
	if !errors.Is(err, errNudgeSubmitHeld) {
		t.Fatalf("err = %v, want errNudgeSubmitHeld", err)
	}
	if calls != 1 || slept {
		t.Fatalf("send calls = %d, slept = %t; want one attempt and no backoff", calls, slept)
	}
}

// TestSendStartupNudgeWithRetry_ConfirmsOnLaterAttempt is the fail-before/
// pass-after proof for the retry-with-backoff fix: a submitter that only
// confirms on its 3rd attempt must eventually succeed, sleeping between each
// unconfirmed attempt.
func TestSendStartupNudgeWithRetry_ConfirmsOnLaterAttempt(t *testing.T) {
	calls := 0
	var sleeps []time.Duration
	send := func() error {
		calls++
		if calls < 3 {
			return ErrNudgeSubmitUnconfirmed
		}
		return nil
	}
	err := sendStartupNudgeWithRetry(context.Background(), send, func(d time.Duration) { sleeps = append(sleeps, d) }, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 3 {
		t.Fatalf("send calls = %d, want 3", calls)
	}
	if len(sleeps) != 2 {
		t.Fatalf("sleeps = %v, want 2 backoff waits", sleeps)
	}
	if sleeps[0] != startupNudgeRetryBackoffs[0] || sleeps[1] != startupNudgeRetryBackoffs[1] {
		t.Fatalf("sleeps = %v, want %v", sleeps, startupNudgeRetryBackoffs[:2])
	}
}

// TestSendStartupNudgeWithRetry_StopsRetryingOncePaneGoesBusy proves the
// gastownhall/gascity#5019 review-discussion fix: if busy reports true once
// a backoff has elapsed, the ladder stops instead of re-running send's
// C-u/paste/submit cycle against a pane that has since gone busy — a Claude
// Code pane already mid-turn queues input rather than rejecting it, so a
// blind resend would enqueue a second copy of the nudge behind whichever
// submit actually landed.
func TestSendStartupNudgeWithRetry_StopsRetryingOncePaneGoesBusy(t *testing.T) {
	calls := 0
	send := func() error {
		calls++
		return ErrNudgeSubmitUnconfirmed
	}
	busyCalls := 0
	busy := func() (bool, error) {
		busyCalls++
		return true, nil
	}
	err := sendStartupNudgeWithRetry(context.Background(), send, func(time.Duration) {}, busy)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("send calls = %d, want 1 (busy after the first backoff should stop the ladder)", calls)
	}
	if busyCalls != 1 {
		t.Fatalf("busy calls = %d, want 1", busyCalls)
	}
}

// TestSendStartupNudgeWithRetry_KeepsRetryingWhilePaneStaysIdle proves busy
// alone does not change behavior when it keeps reporting false (or errors):
// the ladder still exhausts exactly as it did before this check existed.
func TestSendStartupNudgeWithRetry_KeepsRetryingWhilePaneStaysIdle(t *testing.T) {
	calls := 0
	send := func() error {
		calls++
		return ErrNudgeSubmitUnconfirmed
	}
	busy := func() (bool, error) { return false, nil }
	err := sendStartupNudgeWithRetry(context.Background(), send, func(time.Duration) {}, busy)
	if !errors.Is(err, ErrNudgeSubmitUnconfirmed) {
		t.Fatalf("err = %v, want ErrNudgeSubmitUnconfirmed", err)
	}
	wantCalls := len(startupNudgeRetryBackoffs) + 1
	if calls != wantCalls {
		t.Fatalf("send calls = %d, want %d", calls, wantCalls)
	}
}

// TestSendStartupNudgeWithRetry_FailsAfterExhaustingBackoffs proves the retry
// is bounded: a submitter that never confirms must still return
// ErrNudgeSubmitUnconfirmed once every backoff is spent, not retry forever.
// (The call site treats this as a warning rather than a start failure — see
// TestDoStartSessionReturnsNudgeDeliveryError's "even after exhausting
// retries" case — but the helper itself must still surface the sentinel.)
func TestSendStartupNudgeWithRetry_FailsAfterExhaustingBackoffs(t *testing.T) {
	calls := 0
	send := func() error {
		calls++
		return ErrNudgeSubmitUnconfirmed
	}
	err := sendStartupNudgeWithRetry(context.Background(), send, func(time.Duration) {}, nil)
	if !errors.Is(err, ErrNudgeSubmitUnconfirmed) {
		t.Fatalf("err = %v, want ErrNudgeSubmitUnconfirmed", err)
	}
	wantCalls := len(startupNudgeRetryBackoffs) + 1
	if calls != wantCalls {
		t.Fatalf("send calls = %d, want %d", calls, wantCalls)
	}
}

// TestSendStartupNudgeWithRetry_NonRetryableErrorFailsFast proves a healthy
// fast boot (or a genuinely non-retryable failure) never pays the backoff
// cost: only ErrNudgeSubmitUnconfirmed is retried.
func TestSendStartupNudgeWithRetry_NonRetryableErrorFailsFast(t *testing.T) {
	calls := 0
	wantErr := errors.New("command too long")
	slept := false
	send := func() error {
		calls++
		return wantErr
	}
	err := sendStartupNudgeWithRetry(context.Background(), send, func(time.Duration) { slept = true }, nil)
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if calls != 1 {
		t.Fatalf("send calls = %d, want 1 (no retry for non-unconfirmed errors)", calls)
	}
	if slept {
		t.Error("should not sleep for a non-retryable error")
	}
}

// TestSendStartupNudgeWithRetry_DeliveredButUnobservedNeverRetried proves the
// ga-civwyz composition mayor flagged as the interaction to get right: a
// submit already proven delivered (composer drained) but never observed busy
// — arriving through the exact same send closure as ErrNudgeSubmitUnconfirmed
// — must never be retried or re-pasted by the ladder. Retrying would
// re-inject a message the session already received: the ga-civwyz
// duplicate-reminder failure mode (up to 5 copies of one reminder, 1201
// occurrences in 5 days of production logs). Unlike
// NonRetryableErrorFailsFast's generic stand-in error, this uses the real
// sentinel so a future change to the ladder's retry allowlist that
// accidentally widens to include ErrNudgeSubmitDeliveredUnobserved fails
// here first, not just at the doStartSession call-site level (see
// TestDoStartSessionReturnsNudgeDeliveryError's "delivered-but-unobserved
// submit is not fatal" case, which proves the caller's classification but
// not the ladder's retry decision in isolation).
func TestSendStartupNudgeWithRetry_DeliveredButUnobservedNeverRetried(t *testing.T) {
	calls := 0
	slept := false
	busyCalls := 0
	send := func() error {
		calls++
		return fmt.Errorf("%w: session %q", ErrNudgeSubmitDeliveredUnobserved, "test")
	}
	busy := func() (bool, error) {
		busyCalls++
		return false, nil
	}
	err := sendStartupNudgeWithRetry(context.Background(), send, func(time.Duration) { slept = true }, busy)
	if !errors.Is(err, ErrNudgeSubmitDeliveredUnobserved) {
		t.Fatalf("err = %v, want ErrNudgeSubmitDeliveredUnobserved", err)
	}
	if calls != 1 {
		t.Fatalf("send calls = %d, want 1 (a delivered-but-unobserved submit must never be retried or re-pasted)", calls)
	}
	if slept {
		t.Error("should not sleep for a delivered-but-unobserved submit")
	}
	if busyCalls != 0 {
		t.Fatalf("busy calls = %d, want 0 (a proven-delivered submit fails fast before any busy check)", busyCalls)
	}
}

// TestSendStartupNudgeWithRetry_SucceedsImmediatelyNeverSleeps proves the
// common healthy-boot path incurs zero backoff cost.
func TestSendStartupNudgeWithRetry_SucceedsImmediatelyNeverSleeps(t *testing.T) {
	calls := 0
	slept := false
	send := func() error {
		calls++
		return nil
	}
	if err := sendStartupNudgeWithRetry(context.Background(), send, func(time.Duration) { slept = true }, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("send calls = %d, want 1", calls)
	}
	if slept {
		t.Error("should not sleep when the first attempt confirms")
	}
}

// TestSendStartupNudgeWithRetry_CanceledContextStopsWithoutSleeping proves
// that a start already being canceled elsewhere (e.g. the supervising
// startup_timeout deadline) does not sleep through the remainder of the
// backoff ladder: the helper must notice cancellation and return the current
// unconfirmed error immediately instead of burning up to ~20s of retries
// against a start that is already being torn down.
func TestSendStartupNudgeWithRetry_CanceledContextStopsWithoutSleeping(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	var sleeps []time.Duration
	send := func() error {
		calls++
		if calls == 1 {
			cancel()
		}
		return ErrNudgeSubmitUnconfirmed
	}
	err := sendStartupNudgeWithRetry(ctx, send, func(d time.Duration) { sleeps = append(sleeps, d) }, nil)
	if !errors.Is(err, ErrNudgeSubmitUnconfirmed) {
		t.Fatalf("err = %v, want ErrNudgeSubmitUnconfirmed", err)
	}
	if calls != 1 {
		t.Fatalf("send calls = %d, want 1 (cancellation should stop further attempts)", calls)
	}
	if len(sleeps) != 0 {
		t.Fatalf("sleeps = %v, want none (a canceled context must not sleep through the backoff ladder)", sleeps)
	}
}

// TestSendStartupNudgeWithRetry_CancelsDuringBackoff covers the other half of
// the cancellation contract: cancellation that arrives while a backoff is
// already in progress. Production passes sleepWithContext, which returns
// early on cancellation rather than running the timer down, so the ladder
// must re-check ctx after the sleep returns — otherwise an interrupted
// backoff falls straight through into another full C-u/paste/submit cycle
// against a start that is already being torn down. The sleep fake here
// stands in for that early return: it cancels and returns immediately,
// exactly as sleepWithContext does when its ctx is done mid-wait.
func TestSendStartupNudgeWithRetry_CancelsDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	var sleeps []time.Duration
	send := func() error {
		calls++
		return ErrNudgeSubmitUnconfirmed
	}
	sleep := func(d time.Duration) {
		sleeps = append(sleeps, d)
		cancel()
	}
	busyCalls := 0
	busy := func() (bool, error) {
		busyCalls++
		return false, nil
	}
	err := sendStartupNudgeWithRetry(ctx, send, sleep, busy)
	if !errors.Is(err, ErrNudgeSubmitUnconfirmed) {
		t.Fatalf("err = %v, want ErrNudgeSubmitUnconfirmed", err)
	}
	if calls != 1 {
		t.Fatalf("send calls = %d, want 1 (cancellation during the backoff must not trigger another resend)", calls)
	}
	if len(sleeps) != 1 {
		t.Fatalf("sleeps = %v, want exactly the one interrupted backoff", sleeps)
	}
	if busyCalls != 0 {
		t.Fatalf("busy calls = %d, want 0 (a canceled start must not keep polling the pane)", busyCalls)
	}
}

// TestSendStartupNudgeWithRetry_BoundedByRemainingContextDeadline proves the
// ladder never spends more than startupNudgeRetryBudgetFraction of ctx's
// remaining deadline on retries: a caller with a short startup_timeout must
// keep the majority of its remaining budget for the steps after the nudge
// (see launchOrchestration's warning-and-continue path), even when the busy
// indicator never appears and every attempt comes back unconfirmed.
//
// send itself advances the fake clock a little on every call, standing in
// for NudgeSession/submitEnterAndConfirm's real busy-indicator polling,
// which is the dominant cost of an unconfirmed attempt in production — not
// the backoff between attempts. A budget that only bounded the sum of the
// backoffs (ignoring how long each send call actually took) would let a
// handful of slow, always-unconfirmed sends alone blow through the ctx
// deadline; this proves wall-clock time (as sendStartupNudgeWithRetry
// observes it through startupNudgeNow) is what's actually bounded. The
// clock is faked rather than really slept: the resourcecensus fixed_sleep
// ratchet forbids new untagged time.Sleep call sites, and the fake makes
// the bound deterministic instead of scheduler-dependent.
func TestSendStartupNudgeWithRetry_BoundedByRemainingContextDeadline(t *testing.T) {
	origBackoffs := startupNudgeRetryBackoffs
	const perSendCost = 30 * time.Millisecond
	startupNudgeRetryBackoffs = []time.Duration{perSendCost, perSendCost, perSendCost, perSendCost}
	defer func() { startupNudgeRetryBackoffs = origBackoffs }()

	// Fake clock, anchored at the real present so the ctx deadline below
	// still lies in its future. Every fake send/sleep advances it.
	start := time.Now()
	now := start
	origNow := startupNudgeNow
	startupNudgeNow = func() time.Time { return now }
	defer func() { startupNudgeNow = origNow }()

	// Deliberately short so the ladder's own worst case (4 sends + 4
	// backoffs, each perSendCost) is well over budget for this deadline, so
	// the bound must cut retries short. The real ctx timer never fires —
	// nothing here really sleeps — only its deadline value matters.
	const ctxTimeout = 80 * time.Millisecond
	ctx, cancel := context.WithDeadline(context.Background(), start.Add(ctxTimeout))
	defer cancel()

	calls := 0
	send := func() error {
		calls++
		now = now.Add(perSendCost) // stand-in for submitEnterAndConfirm's real polling cost
		return ErrNudgeSubmitUnconfirmed
	}
	var sleeps []time.Duration
	err := sendStartupNudgeWithRetry(ctx, send, func(d time.Duration) {
		sleeps = append(sleeps, d)
		now = now.Add(d)
	}, nil)
	elapsed := now.Sub(start)
	if !errors.Is(err, ErrNudgeSubmitUnconfirmed) {
		t.Fatalf("err = %v, want ErrNudgeSubmitUnconfirmed", err)
	}

	budget := time.Duration(float64(ctxTimeout) * startupNudgeRetryBudgetFraction)
	if elapsed > budget+perSendCost {
		// Allow one perSendCost of slack: the mandatory first attempt always
		// runs regardless of budget, so total elapsed = first attempt + the
		// bounded retries.
		t.Fatalf("elapsed = %v, want <= ~%v (budget %v + first attempt): ladder must leave room for the rest of startup", elapsed, budget+perSendCost, budget)
	}
	if calls >= len(startupNudgeRetryBackoffs)+1 {
		t.Fatalf("calls = %d, want fewer than the full ladder (%d): the deadline should have cut retries short", calls, len(startupNudgeRetryBackoffs)+1)
	}
	if calls != len(sleeps)+1 {
		t.Fatalf("calls = %d, want %d (one send per sleep plus the initial attempt)", calls, len(sleeps)+1)
	}
}

// TestDoStartSession_RetriesUnconfirmedStartupNudge is the call-site
// integration proof: doStartSession's Step 6 wires sendKeys through
// sendStartupNudgeWithRetry, so a nudge that confirms on retry still lets the
// session start succeed. Backoffs are shrunk to keep the test fast.
func TestDoStartSession_RetriesUnconfirmedStartupNudge(t *testing.T) {
	origBackoffs := startupNudgeRetryBackoffs
	startupNudgeRetryBackoffs = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { startupNudgeRetryBackoffs = origBackoffs }()

	ops := &fakeStartOps{
		hasSessionResult: true,
		sendKeysErrs:     []error{ErrNudgeSubmitUnconfirmed, nil},
	}
	cfg := runtime.Config{
		Command: "claude",
		Nudge:   "start working",
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	nudgeCalls := callsByMethod(t, ops, "sendKeys", 2)
	if nudgeCalls[0].command != "start working" || nudgeCalls[1].command != "start working" {
		t.Fatalf("nudge calls = %#v, want both to carry the nudge text", nudgeCalls)
	}
}

// TestDoStartSession_WarnsAfterExhaustingNudgeRetries proves the start still
// SUCCEEDS once every retry attempt comes back unconfirmed: the startup
// nudge has no retry-capable caller beyond this bounded ladder, so exhausting
// it is a warning (the agent may sit with the nudge drafted-but-unsubmitted),
// not a start failure — matching TestDoStartSessionReturnsNudgeDeliveryError's
// "unconfirmed submit is not fatal even after exhausting retries" case, and
// distinct from a genuine delivery error (also covered there), which is
// fatal.
func TestDoStartSession_WarnsAfterExhaustingNudgeRetries(t *testing.T) {
	origBackoffs := startupNudgeRetryBackoffs
	startupNudgeRetryBackoffs = []time.Duration{time.Millisecond}
	defer func() { startupNudgeRetryBackoffs = origBackoffs }()

	ops := &fakeStartOps{
		hasSessionResult: true,
		sendKeysErrs:     []error{ErrNudgeSubmitUnconfirmed, ErrNudgeSubmitUnconfirmed},
	}
	cfg := runtime.Config{
		Command: "claude",
		Nudge:   "start working",
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("doStartSession = %v, want nil: exhausting nudge retries must warn, not fail the start", err)
	}
	callsByMethod(t, ops, "sendKeys", 2)
}

// nudgeDeadlineCtx stays healthy until trip, then reports
// context.DeadlineExceeded. Startup steps before the nudge must see a live
// context; the deadline shows up only once the nudge itself has run.
type nudgeDeadlineCtx struct {
	context.Context
	tripped bool
}

func (n *nudgeDeadlineCtx) Err() error {
	if n.tripped {
		return context.DeadlineExceeded
	}
	return n.Context.Err()
}

func (n *nudgeDeadlineCtx) Deadline() (time.Time, bool) {
	if n.tripped {
		return time.Now().Add(-time.Millisecond), true
	}
	return n.Context.Deadline()
}

func (n *nudgeDeadlineCtx) Done() <-chan struct{} {
	if n.tripped {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return n.Context.Done()
}

// TestDoStartSession_DeadlineAfterUnconfirmedNudgeKeepsLiveSession is the
// load-gate failure of TestPhase2WorkerCoreRealTransportProof/claude/tmux-cli:
// claude submit confirmation never sees a busy shell, the retry ladder's
// pane polls do not watch ctx, and the parent deadline expires after the
// nudge was already classified unconfirmed. That deadline must not fail a
// session that is still alive — Provider.Start would tear it down. A
// deadline with a dead session, and a real cancel, still fail the start.
func TestDoStartSession_DeadlineAfterUnconfirmedNudgeKeepsLiveSession(t *testing.T) {
	origBackoffs := startupNudgeRetryBackoffs
	startupNudgeRetryBackoffs = []time.Duration{time.Millisecond}
	defer func() { startupNudgeRetryBackoffs = origBackoffs }()

	t.Run("live session", func(t *testing.T) {
		ctx := &nudgeDeadlineCtx{Context: context.Background()}
		ops := &fakeStartOps{
			hasSessionResult: true,
			sendKeysErr:      ErrNudgeSubmitUnconfirmed,
			sendKeysHook: func() {
				ctx.tripped = true
			},
		}
		cfg := runtime.Config{
			Command:     "claude",
			Nudge:       "start working",
			SessionLive: []string{"echo live"},
		}

		err := doStartSession(ctx, ops, "test", cfg, DefaultConfig().SetupTimeout)
		if err != nil {
			t.Fatalf("doStartSession = %v, want nil: a deadline during an unconfirmed startup nudge must not fail a live session", err)
		}
		callsByMethod(t, ops, "sendKeys", 1)
		callsByMethod(t, ops, "recordUnconfirmedNudge", 1)
		live := callsByMethod(t, ops, "runSetupCommand", 1)
		if live[0].command != "echo live" {
			t.Fatalf("session_live command = %q, want %q", live[0].command, "echo live")
		}
		if live[0].ctxErr != nil {
			t.Fatalf("session_live ran on a context with Err() = %v, want a live context: the kept session must still get its session_live commands", live[0].ctxErr)
		}
	})

	t.Run("dead session", func(t *testing.T) {
		ctx := &nudgeDeadlineCtx{Context: context.Background()}
		ops := &fakeStartOps{
			hasSessionResult: true,
			sendKeysErr:      ErrNudgeSubmitUnconfirmed,
		}
		ops.sendKeysHook = func() {
			ctx.tripped = true
			ops.hasSessionResult = false
		}
		cfg := runtime.Config{
			Command:     "claude",
			Nudge:       "start working",
			SessionLive: []string{"echo live"},
		}

		err := doStartSession(ctx, ops, "test", cfg, DefaultConfig().SetupTimeout)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("doStartSession = %v, want context.DeadlineExceeded for a dead session", err)
		}
		callsByMethod(t, ops, "recordUnconfirmedNudge", 1)
		callsByMethod(t, ops, "runSetupCommand", 0)
	})

	t.Run("dead pane", func(t *testing.T) {
		ctx := &nudgeDeadlineCtx{Context: context.Background()}
		running := true
		ops := &fakeStartOps{
			hasSessionResult:       true,
			isSessionRunningResult: &running,
			sendKeysErr:            ErrNudgeSubmitUnconfirmed,
		}
		ops.sendKeysHook = func() {
			ctx.tripped = true
			running = false
		}
		cfg := runtime.Config{
			Command:     "claude",
			Nudge:       "start working",
			SessionLive: []string{"echo live"},
		}

		err := doStartSession(ctx, ops, "test", cfg, DefaultConfig().SetupTimeout)
		if err == nil {
			t.Fatal("doStartSession = nil, want an error: a deadline with a dead pane must not be forgiven")
		}
		if !errors.Is(err, runtime.ErrSessionDiedDuringStartup) {
			t.Fatalf("doStartSession = %v, want runtime.ErrSessionDiedDuringStartup for a present session with a dead pane", err)
		}
		callsByMethod(t, ops, "recordUnconfirmedNudge", 1)
		callsByMethod(t, ops, "runSetupCommand", 0)
	})

	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ops := &fakeStartOps{
			hasSessionResult: true,
			sendKeysErr:      ErrNudgeSubmitUnconfirmed,
			sendKeysHook:     cancel,
		}
		cfg := runtime.Config{
			Command: "claude",
			Nudge:   "start working",
		}

		err := doStartSession(ctx, ops, "test", cfg, DefaultConfig().SetupTimeout)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("doStartSession = %v, want context.Canceled", err)
		}
	})
}

func TestDoStartSession_AcceptStartupDialogsOnly(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:              "custom-agent",
		AcceptStartupDialogs: boolPtr(true),
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"acceptStartupDialogs",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
	})
}

func TestShouldAcceptStartupDialogsProviderResolution(t *testing.T) {
	tests := []struct {
		name string
		cfg  runtime.Config
		want bool
	}{
		{
			name: "explicit runtime config skips startup dialogs",
			cfg: runtime.Config{
				ProviderName:         "custom-kimi",
				Command:              "sh -c 'kimi --yolo'",
				ProcessNames:         []string{"kimi"},
				AcceptStartupDialogs: boolPtr(false),
			},
			want: false,
		},
		{
			name: "explicit runtime config accepts startup dialogs",
			cfg: runtime.Config{
				ProviderName:         "custom-provider",
				ProcessNames:         []string{"custom"},
				AcceptStartupDialogs: boolPtr(true),
			},
			want: true,
		},
		{
			name: "empty command keeps conservative dialog acceptance",
			cfg: runtime.Config{
				ProcessNames: []string{"unknown"},
			},
			want: true,
		},
		{
			name: "explicit non-kimi accepts startup dialogs",
			cfg: runtime.Config{
				ProviderName: "codex",
				ProcessNames: []string{"codex"},
			},
			want: true,
		},
		{
			name: "no startup dialog hint skips acceptance",
			cfg:  runtime.Config{},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := runtime.ShouldAcceptStartupDialogs(tt.cfg); got != tt.want {
				t.Fatalf("runtime.ShouldAcceptStartupDialogs() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDoStartSession_ReadyPromptPrefixOnly(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:           "gemini",
		ReadyPromptPrefix: "❯ ",
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// ReadyPromptPrefix → waitForReady + hasSession.
	// No waitForCommand (no ProcessNames), no acceptBypassWarning.
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForReady",
		"hasSession",
		"isSessionRunning",
	})

	// Verify RuntimeConfig carries the prefix.
	wfr := ops.calls[3]
	if wfr.rc.Tmux.ReadyPromptPrefix != "❯ " {
		t.Errorf("rc.ReadyPromptPrefix = %q, want %q", wfr.rc.Tmux.ReadyPromptPrefix, "❯ ")
	}
}

func TestDoStartSession_ReadyDelayOnly(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:      "gemini",
		ReadyDelayMs: 3000,
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForReady",
		"hasSession",
		"isSessionRunning",
	})

	// Verify RuntimeConfig carries the delay.
	wfr := ops.calls[3]
	if wfr.rc.Tmux.ReadyDelayMs != 3000 {
		t.Errorf("rc.ReadyDelayMs = %d, want %d", wfr.rc.Tmux.ReadyDelayMs, 3000)
	}
}

// The two deadline tests below expire their context from inside the step under
// test (newExpiringCtx) instead of arming a wall-clock timeout: a timer can
// fire during an earlier startup step on a loaded host, which fails the start
// at that step instead of reaching the one the test names.
func TestDoStartSession_TreatsDeadlineAfterReadyAsSuccessWhenSessionAlive(t *testing.T) {
	ctx := newExpiringCtx()
	ops := &fakeStartOps{
		hasSessionResult: true,
		waitReadyHook:    ctx.expire,
	}

	cfg := runtime.Config{
		WorkDir:                "/proj",
		Command:                "claude",
		ReadyPromptPrefix:      "> ",
		ReadyDelayMs:           5000,
		ProcessNames:           []string{"claude"},
		EmitsPermissionWarning: true,
	}

	err := doStartSession(ctx, ops, "gc-city-mayor", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"waitForReady",
		"hasSession",
		"isSessionRunning",
	})
}

func TestDoStartSession_TreatsDeadlineAfterPostReadyAsSuccessWhenSessionAlive(t *testing.T) {
	ctx := newExpiringCtx()
	ops := &fakeStartOps{
		hasSessionResult:         true,
		acceptStartupDialogsHook: expireOnCall(2, ctx.expire),
	}

	cfg := runtime.Config{
		WorkDir:                "/proj",
		Command:                "claude",
		ReadyPromptPrefix:      "> ",
		ReadyDelayMs:           5000,
		ProcessNames:           []string{"claude"},
		EmitsPermissionWarning: true,
	}

	err := doStartSession(ctx, ops, "gc-city-mayor", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"waitForReady",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
	})
}

func TestDoStartSession_EmitsPermissionWarningOnly(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:                "claude",
		EmitsPermissionWarning: true,
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// EmitsPermissionWarning → acceptStartupDialogs + hasSession.
	// No waitForCommand (no ProcessNames), no waitForReady (no prefix/delay).
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"acceptStartupDialogs",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
	})
}

func TestDoStartSession_ProcessNamesAndReadyPrefix(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:           "claude",
		ProcessNames:      []string{"claude"},
		ReadyPromptPrefix: "> ",
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Both ProcessNames and ReadyPromptPrefix — acceptStartupDialogs always runs.
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"waitForReady",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
	})
}

func TestDoStartSession_CursorReadinessHintsTriggerRuntimeWait(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:           "cursor-agent",
		ProcessNames:      []string{"cursor-agent"},
		ReadyPromptPrefix: "\u2192 ",
		ReadyDelayMs:      10000,
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"waitForReady",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
	})

	wfr := ops.calls[5]
	if wfr.rc.Tmux.ReadyPromptPrefix != "\u2192 " {
		t.Errorf("rc.ReadyPromptPrefix = %q, want %q", wfr.rc.Tmux.ReadyPromptPrefix, "\u2192 ")
	}
	if wfr.rc.Tmux.ReadyDelayMs != 10000 {
		t.Errorf("rc.ReadyDelayMs = %d, want %d", wfr.rc.Tmux.ReadyDelayMs, 10000)
	}
	if len(wfr.rc.Tmux.ProcessNames) != 1 || wfr.rc.Tmux.ProcessNames[0] != "cursor-agent" {
		t.Errorf("rc.ProcessNames = %v, want [cursor-agent]", wfr.rc.Tmux.ProcessNames)
	}
}

func TestDoStartSession_ProcessNamesAndReadyDelayRechecksDialogs(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:      "codex",
		ProcessNames: []string{"codex"},
		ReadyDelayMs: 3000,
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"waitForReady",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
	})
}

func TestDoStartSession_SetRemainOnExit(t *testing.T) {
	// Even fire-and-forget agents get remain-on-exit.
	ops := &fakeStartOps{}

	err := doStartSession(context.Background(), ops, "test-sess", runtime.Config{
		WorkDir: "/w",
		Command: "sleep 300",
	}, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{"createSession", "setRemainOnExit", "disableMouseAndActivity"})

	// Verify session name passed through.
	c := ops.calls[1]
	if c.name != "test-sess" {
		t.Errorf("setRemainOnExit name = %q, want %q", c.name, "test-sess")
	}
}

func TestDoStartSession_SetRemainOnExitErrorIgnored(t *testing.T) {
	// setRemainOnExit error is best-effort — startup still succeeds.
	ops := &fakeStartOps{
		setRemainOnExitErr: errors.New("tmux option not supported"),
	}

	err := doStartSession(context.Background(), ops, "test", runtime.Config{
		WorkDir: "/w",
		Command: "sleep 300",
	}, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{"createSession", "setRemainOnExit", "disableMouseAndActivity"})
}

func TestStartupReadyProbeTimeoutUsesReadyDelayBudget(t *testing.T) {
	cfg := runtime.Config{
		ReadyPromptPrefix: "> ",
		ReadyDelayMs:      2500,
	}
	if got, want := startupReadyProbeTimeout(cfg), 7500*time.Millisecond; got != want {
		t.Fatalf("startupReadyProbeTimeout() = %v, want %v", got, want)
	}
}

func TestStartupReadyProbeTimeoutFallsBackForPromptOnly(t *testing.T) {
	cfg := runtime.Config{
		ReadyPromptPrefix: "> ",
	}
	if got, want := startupReadyProbeTimeout(cfg), 15*time.Second; got != want {
		t.Fatalf("startupReadyProbeTimeout() = %v, want %v", got, want)
	}
}

func TestDoStartSession_OneShotLifecycleSkipsPostStartNudgeChecks(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult:   false,
		setRemainOnExitErr: ErrNoServer,
	}

	err := doStartSession(context.Background(), ops, "test", runtime.Config{
		WorkDir:   "/w",
		Command:   "true",
		Lifecycle: runtime.LifecycleOneShot,
		Nudge:     "start working",
	}, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{"createSession", "setRemainOnExit", "disableMouseAndActivity"})
}

// ---------------------------------------------------------------------------
// ensureFreshSession tests
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Session setup tests
// ---------------------------------------------------------------------------

func TestDoStartSession_SessionSetupRunsAfterAlive(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
		SessionSetup: []string{
			"tmux set-option -t test status-style 'bg=blue'",
			"tmux set-option -t test mouse on",
		},
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Setup commands run between hasSession and sendKeys (no nudge here).
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
		"runSetupCommand",
		"runSetupCommand",
	})

	setupCalls := callsByMethod(t, ops, "runSetupCommand", 2)
	cmd1 := setupCalls[0]
	if cmd1.command != "tmux set-option -t test status-style 'bg=blue'" {
		t.Errorf("setup cmd[0] = %q, want status-style command", cmd1.command)
	}
	cmd2 := setupCalls[1]
	if cmd2.command != "tmux set-option -t test mouse on" {
		t.Errorf("setup cmd[1] = %q, want mouse command", cmd2.command)
	}

	// Verify GC_SESSION env var.
	if cmd1.env["GC_SESSION"] != "test" {
		t.Errorf("GC_SESSION = %q, want %q", cmd1.env["GC_SESSION"], "test")
	}
}

func TestDoStartSession_SessionSetupScriptRunsAfterCommands(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:            "claude",
		ProcessNames:       []string{"claude"},
		SessionSetup:       []string{"tmux set mouse on"},
		SessionSetupScript: "/city/scripts/setup.sh",
		Nudge:              "start working",
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Order: create, remain, wait, dialogs, hasSession, setup cmd, setup script, nudge.
	assertCallSequence(t, ops, []string{
		"createSession",
		"setRemainOnExit",
		"disableMouseAndActivity",
		"waitForCommand",
		"acceptStartupDialogs",
		"acceptStartupDialogs",
		"hasSession",
		"isSessionRunning",
		"runSetupCommand",
		"runSetupCommand",
		"sendKeys",
	})

	setupCalls := callsByMethod(t, ops, "runSetupCommand", 2)
	nudgeCalls := callsByMethod(t, ops, "sendKeys", 1)

	// First runSetupCommand = inline command.
	if setupCalls[0].command != "tmux set mouse on" {
		t.Errorf("setup[0] = %q, want inline command", setupCalls[0].command)
	}
	// Second runSetupCommand = script.
	if setupCalls[1].command != "/city/scripts/setup.sh" {
		t.Errorf("setup[1] = %q, want script", setupCalls[1].command)
	}
	// sendKeys = nudge.
	if nudgeCalls[0].command != "start working" {
		t.Errorf("nudge = %q, want %q", nudgeCalls[0].command, "start working")
	}
}

func TestDoStartSession_NoSetupConfigured(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// No setup commands should appear.
	for _, c := range ops.calls {
		if c.method == "runSetupCommand" {
			t.Error("unexpected runSetupCommand call with no setup configured")
		}
	}
}

func TestDoStartSession_SessionSetupFailureNonFatal(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult:   true,
		runSetupCommandErr: errors.New("tmux option not supported"),
	}

	cfg := runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
		SessionSetup: []string{"tmux bad-command"},
		Nudge:        "continue",
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("setup failure should be non-fatal, got: %v", err)
	}

	// Nudge should still run after failed setup.
	methods := ops.callMethods()
	last := methods[len(methods)-1]
	if last != "sendKeys" {
		t.Errorf("last call = %q, want sendKeys (nudge after setup failure)", last)
	}
}

func TestDoStartSession_SetupOnlyTriggersHints(t *testing.T) {
	// session_setup alone should trigger the hints path (not fire-and-forget).
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:      "sleep 300",
		SessionSetup: []string{"tmux set mouse on"},
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should include hasSession (verify alive) and runSetupCommand.
	var hasSetup, hasVerify bool
	for _, c := range ops.calls {
		if c.method == "runSetupCommand" {
			hasSetup = true
		}
		if c.method == "hasSession" {
			hasVerify = true
		}
	}
	if !hasVerify {
		t.Error("expected hasSession call (verify alive)")
	}
	if !hasSetup {
		t.Error("expected runSetupCommand call")
	}
}

func TestDoStartSession_SetupScriptOnlyTriggersHints(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:            "sleep 300",
		SessionSetupScript: "/city/scripts/setup.sh",
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var hasSetup bool
	for _, c := range ops.calls {
		if c.method == "runSetupCommand" {
			hasSetup = true
		}
	}
	if !hasSetup {
		t.Error("expected runSetupCommand call for script")
	}
}

func TestDoStartSession_PreStartRunsBeforeCreate(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:  "claude",
		WorkDir:  "/proj",
		PreStart: []string{"setup-worktree"},
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{"runSetupCommand", "createSession", "setRemainOnExit", "disableMouseAndActivity", "hasSession", "isSessionRunning"})

	pre := ops.calls[0]
	if pre.command != "setup-worktree" {
		t.Errorf("pre_start command = %q, want %q", pre.command, "setup-worktree")
	}
	if pre.timeout != DefaultConfig().SetupTimeout {
		t.Errorf("pre_start timeout = %v, want %v", pre.timeout, DefaultConfig().SetupTimeout)
	}
}

func TestDoStartSession_PreStartFailureIsFatal(t *testing.T) {
	ops := &fakeStartOps{
		runSetupCommandErr: errors.New("context canceled"),
	}

	cfg := runtime.Config{
		Command:  "claude",
		WorkDir:  "/proj",
		PreStart: []string{"setup-worktree"},
	}

	err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "running pre_start") {
		t.Fatalf("error = %q, want running pre_start", err)
	}

	assertCallSequence(t, ops, []string{"runSetupCommand"})
}

func TestDoRelaunchSession_PreStartRunsBeforeRespawn(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:  "claude",
		WorkDir:  "/proj",
		PreStart: []string{"setup-worktree"},
	}

	err := doRelaunchSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// pre_start runs after the alive-check (hasSession) and before respawn.
	methods := ops.callMethods()
	if len(methods) < 3 || methods[0] != "hasSession" || methods[1] != "runSetupCommand" || methods[2] != "respawnAgent" {
		t.Fatalf("call prefix = %v, want [hasSession runSetupCommand respawnAgent ...]", methods)
	}

	pre := ops.calls[1]
	if pre.command != "setup-worktree" {
		t.Errorf("pre_start command = %q, want %q", pre.command, "setup-worktree")
	}
	if pre.timeout != DefaultConfig().SetupTimeout {
		t.Errorf("pre_start timeout = %v, want %v", pre.timeout, DefaultConfig().SetupTimeout)
	}
}

func TestDoRelaunchSession_PreStartFailureIsFatal(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult:   true,
		runSetupCommandErr: errors.New("context canceled"),
	}

	cfg := runtime.Config{
		Command:  "claude",
		WorkDir:  "/proj",
		PreStart: []string{"setup-worktree"},
	}

	err := doRelaunchSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "relaunch: running pre_start") {
		t.Fatalf("error = %q, want relaunch: running pre_start", err)
	}

	// respawnAgent must never run when pre_start fails.
	if containsMethod(ops.callMethods(), "respawnAgent") {
		t.Errorf("respawnAgent was called; want it skipped on pre_start failure: %v", ops.callMethods())
	}
	assertCallSequence(t, ops, []string{"hasSession", "runSetupCommand"})
}

func TestRunSetupCommandIncludesStderrOnFailure(t *testing.T) {
	ops := &tmuxStartOps{tm: &Tmux{}}

	err := ops.runSetupCommand(
		context.Background(),
		"printf 'OpenBao read failed for secret/path' >&2; exit 3",
		map[string]string{},
		time.Second,
	)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("error = %q, want exit status", err)
	}
	if !strings.Contains(err.Error(), "stderr: OpenBao read failed for secret/path") {
		t.Fatalf("error = %q, want stderr detail", err)
	}
}

func TestRunSetupCommandFallsBackToStdoutDetail(t *testing.T) {
	ops := &tmuxStartOps{tm: &Tmux{}}

	err := ops.runSetupCommand(
		context.Background(),
		"printf 'wrote state to /tmp/x'; exit 4",
		map[string]string{},
		time.Second,
	)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "exit status 4") {
		t.Fatalf("error = %q, want exit status", err)
	}
	if !strings.Contains(err.Error(), "stdout: wrote state to /tmp/x") {
		t.Fatalf("error = %q, want stdout detail", err)
	}
}

func TestRunSetupCommandIncludesBothStreamDetails(t *testing.T) {
	ops := &tmuxStartOps{tm: &Tmux{}}

	err := ops.runSetupCommand(
		context.Background(),
		"printf 'actionable stdout'; printf 'noisy stderr' >&2; exit 5",
		map[string]string{},
		time.Second,
	)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "stderr: noisy stderr") {
		t.Fatalf("error = %q, want stderr detail", err)
	}
	if !strings.Contains(err.Error(), "stdout: actionable stdout") {
		t.Fatalf("error = %q, want stdout detail", err)
	}
}

func TestRunSetupCommandTimeoutMatchesDeadlineExceeded(t *testing.T) {
	ops := &tmuxStartOps{tm: &Tmux{}}

	err := ops.runSetupCommand(
		context.Background(),
		"echo started; sleep 30",
		map[string]string{},
		500*time.Millisecond,
	)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %q, want errors.Is DeadlineExceeded", err)
	}
	if !strings.Contains(err.Error(), "stdout: started") {
		t.Fatalf("error = %q, want partial output captured before timeout", err)
	}
}

// TestRunSetupCommandBackgroundChildSucceedsBounded is the regression for
// setup commands that daemonize a child inheriting stdio: without
// Cmd.WaitDelay the capture pipes never reach EOF and Run blocks until the
// descendant exits, far past setup_timeout. The command itself exits 0, so
// it must be reported as success once the pipes are force-closed.
func TestRunSetupCommandBackgroundChildSucceedsBounded(t *testing.T) {
	ops := &tmuxStartOps{tm: &Tmux{}}

	start := time.Now()
	err := ops.runSetupCommand(
		context.Background(),
		"sleep 30 & exit 0",
		map[string]string{},
		5*time.Second,
	)
	elapsed := time.Since(start)
	if elapsed >= 10*time.Second {
		t.Fatalf("runSetupCommand blocked %v on a background child holding stdio", elapsed)
	}
	if err != nil {
		t.Fatalf("daemonizing setup command exiting 0 should succeed, got %v", err)
	}
}

func TestRunSetupCommandBackgroundChildFailureBounded(t *testing.T) {
	ops := &tmuxStartOps{tm: &Tmux{}}

	start := time.Now()
	err := ops.runSetupCommand(
		context.Background(),
		"printf 'daemon prestart broke' >&2; sleep 30 & exit 7",
		map[string]string{},
		5*time.Second,
	)
	elapsed := time.Since(start)
	if elapsed >= 10*time.Second {
		t.Fatalf("runSetupCommand blocked %v on a background child holding stdio", elapsed)
	}
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "exit status 7") {
		t.Fatalf("error = %q, want exit status", err)
	}
	if !strings.Contains(err.Error(), "stderr: daemon prestart broke") {
		t.Fatalf("error = %q, want stderr detail", err)
	}
}

func TestCommandOutputTail(t *testing.T) {
	cases := []struct {
		name   string
		limit  int
		writes []string
		label  string
		want   string
	}{
		{name: "no output", limit: 8, writes: nil, label: "stderr", want: ""},
		{name: "whitespace only", limit: 8, writes: []string{" \n\t "}, label: "stderr", want: ""},
		{name: "under limit", limit: 8, writes: []string{"abc"}, label: "stderr", want: "stderr: abc"},
		{name: "exact limit has no marker", limit: 4, writes: []string{"abcd"}, label: "stderr", want: "stderr: abcd"},
		{name: "oversized single write keeps tail", limit: 4, writes: []string{"abcdefgh"}, label: "stderr", want: "stderr: ... efgh"},
		{name: "rollover across writes", limit: 4, writes: []string{"abc", "def"}, label: "stderr", want: "stderr: ... cdef"},
		{name: "many small writes", limit: 3, writes: []string{"a", "b", "c", "d", "e"}, label: "stdout", want: "stdout: ... cde"},
		{name: "zero limit drops content", limit: 0, writes: []string{"abc"}, label: "stderr", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tail := newCommandOutputTail(tc.limit)
			for _, w := range tc.writes {
				n, err := tail.Write([]byte(w))
				if err != nil {
					t.Fatalf("Write(%q) error: %v", w, err)
				}
				if n != len(w) {
					t.Fatalf("Write(%q) = %d, want %d", w, n, len(w))
				}
			}
			if got := tail.Detail(tc.label, nil); got != tc.want {
				t.Fatalf("Detail(%q) = %q, want %q", tc.label, got, tc.want)
			}
		})
	}
}

// TestCommandOutputTailRetainsEnoughToRedact is the drift guard on this
// package's copy of commandOutputTail.
//
// It is a near-duplicate of internal/runtime's, deliberately. The two writers
// are byte-identical today, but they are separate code, and the retain > limit
// relationship they share is a security invariant rather than a tuning choice:
// the writer drops bytes as they stream, long before anyone knows what the
// secrets are, so retaining exactly the reported limit puts the head of a
// straddling credential beyond recovery and leaves its tail rendered verbatim.
// A test in only one copy would let this one regress silently. (Folding them
// into one implementation is ga-cvvks.)
func TestCommandOutputTailRetainsEnoughToRedact(t *testing.T) {
	const sentinel = "sk-test-NOT-A-REAL-CREDENTIAL-8f3a21"
	const limit = 4096
	// Place the cut inside the sentinel: the last limit bytes begin partway
	// through it, so only retention beyond limit keeps it whole.
	filler := strings.Repeat("f", limit+20-len(sentinel))
	tail := newCommandOutputTail(limit)
	if _, err := tail.Write([]byte(strings.Repeat("s", 10) + sentinel + filler)); err != nil {
		t.Fatalf("Write: %v", err)
	}

	got := tail.Detail("stderr", []string{sentinel})
	if strings.Contains(got, "CREDENTIAL") {
		t.Errorf("a credential straddling the truncation boundary leaked: %q", got)
	}
	if !strings.Contains(got, runtime.RedactedValue) {
		t.Fatalf("the secret was not in the retained buffer at all: %q", got)
	}
	// The controls. The detail must still be bounded and still be marked as a
	// partial tail, or this passes on a writer that simply kept everything.
	if len(got) > limit+len("stderr: ... ") {
		t.Errorf("Detail returned %d bytes, so the limit is not being applied", len(got))
	}
	if !strings.HasPrefix(got, "stderr: ... ") {
		t.Errorf("Detail did not mark the output as truncated: %q", got[:min(40, len(got))])
	}
}

func TestDoStartSession_SetupEnvPassthrough(t *testing.T) {
	ops := &fakeStartOps{
		hasSessionResult: true,
	}

	cfg := runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
		Env:          map[string]string{"GC_AGENT": "mayor", "GC_CITY": "/city"},
		SessionSetup: []string{"echo setup"},
	}

	err := doStartSession(context.Background(), ops, "test-sess", cfg, DefaultConfig().SetupTimeout)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Find runSetupCommand call.
	for _, c := range ops.calls {
		if c.method == "runSetupCommand" {
			if c.env["GC_SESSION"] != "test-sess" {
				t.Errorf("GC_SESSION = %q, want %q", c.env["GC_SESSION"], "test-sess")
			}
			if c.env["GC_AGENT"] != "mayor" {
				t.Errorf("GC_AGENT = %q, want %q", c.env["GC_AGENT"], "mayor")
			}
			if c.env["GC_CITY"] != "/city" {
				t.Errorf("GC_CITY = %q, want %q", c.env["GC_CITY"], "/city")
			}
			return
		}
	}
	t.Error("no runSetupCommand call found")
}

// ---------------------------------------------------------------------------
// doRelaunchSession tests (the un-weld relaunch-into-a-warm-box path, B1)
// ---------------------------------------------------------------------------

// A managed relaunch respawns the agent in the existing box and re-runs the
// post-launch orchestration — WITHOUT createSession/setRemainOnExit/
// disableMouseAndActivity (those are box/provision-half, already applied).
func TestDoRelaunchSession_RespawnsThenOrchestrates(t *testing.T) {
	ops := &fakeStartOps{hasSessionResult: true}

	cfg := runtime.Config{
		WorkDir:           "/proj",
		Command:           "claude",
		ReadyPromptPrefix: "> ",
		ReadyDelayMs:      5000,
		ProcessNames:      []string{"claude", "node"},
	}

	if err := doRelaunchSession(context.Background(), ops, "gc-city-agent-a", cfg, DefaultConfig().SetupTimeout); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{
		"hasSession", // box must already exist
		"respawnAgent",
		"applyMouseMode",
		"waitForCommand",
		"acceptStartupDialogs",
		"waitForReady",
		"acceptStartupDialogs",
		"hasSession", // step 5: verify survived
		"isSessionRunning",
	})

	respawn := callsByMethod(t, ops, "respawnAgent", 1)[0]
	if respawn.name != "gc-city-agent-a" {
		t.Errorf("respawnAgent name = %q, want %q", respawn.name, "gc-city-agent-a")
	}
	if respawn.workDir != "/proj" {
		t.Errorf("respawnAgent workDir = %q, want %q", respawn.workDir, "/proj")
	}
	if respawn.command != "env -u CI -u NO_COLOR claude" {
		t.Errorf("respawnAgent command = %q, want %q", respawn.command, "env -u CI -u NO_COLOR claude")
	}
}

// A missing box is an error (not a silent re-provision), and the agent is NOT
// respawned — the caller must Provision first.
func TestDoRelaunchSession_MissingBoxIsError(t *testing.T) {
	ops := &fakeStartOps{hasSessionResult: false}

	err := doRelaunchSession(context.Background(), ops, "gone", runtime.Config{Command: "claude"}, DefaultConfig().SetupTimeout)
	if !errors.Is(err, runtime.ErrSessionNotFound) {
		t.Fatalf("error = %v, want wrapping ErrSessionNotFound", err)
	}
	assertCallSequence(t, ops, []string{"hasSession"})
}

// A respawn failure surfaces and stops before the orchestration runs.
func TestDoRelaunchSession_RespawnErrorSurfaces(t *testing.T) {
	sentinel := errors.New("respawn boom")
	ops := &fakeStartOps{hasSessionResult: true, respawnErr: sentinel}

	cfg := runtime.Config{Command: "claude", ProcessNames: []string{"claude"}}
	err := doRelaunchSession(context.Background(), ops, "sess", cfg, DefaultConfig().SetupTimeout)
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want wrapping %v", err, sentinel)
	}
	assertCallSequence(t, ops, []string{"hasSession", "respawnAgent"})
}

// A one-shot relaunch respawns then returns — the same lifecycle gating as Start,
// so no post-launch orchestration.
func TestDoRelaunchSession_OneShotSkipsOrchestration(t *testing.T) {
	ops := &fakeStartOps{hasSessionResult: true}

	cfg := runtime.Config{Command: "claude --once", Lifecycle: runtime.LifecycleOneShot, ProcessNames: []string{"claude"}}
	if err := doRelaunchSession(context.Background(), ops, "sess", cfg, DefaultConfig().SetupTimeout); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertCallSequence(t, ops, []string{"hasSession", "respawnAgent", "applyMouseMode"})
}

// With no managed startup hints the relaunch is fire-and-forget after respawn.
func TestDoRelaunchSession_FireAndForget(t *testing.T) {
	ops := &fakeStartOps{hasSessionResult: true}

	if err := doRelaunchSession(context.Background(), ops, "sess", runtime.Config{Command: "sleep 300"}, DefaultConfig().SetupTimeout); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertCallSequence(t, ops, []string{"hasSession", "respawnAgent", "applyMouseMode"})
}

// A relaunch reuses the box whose mouse options doStartSession set for the
// old MouseOn, so it applies the new value after the respawn (ga-1rin4uzs).
func TestDoRelaunchSession_AppliesMouseMode(t *testing.T) {
	for _, mouseOn := range []bool{false, true} {
		t.Run(fmt.Sprintf("MouseOn=%v", mouseOn), func(t *testing.T) {
			ops := &fakeStartOps{hasSessionResult: true}
			cfg := runtime.Config{Command: "sleep 300", MouseOn: mouseOn}
			if err := doRelaunchSession(context.Background(), ops, "sess", cfg, DefaultConfig().SetupTimeout); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertCallSequence(t, ops, []string{"hasSession", "respawnAgent", "applyMouseMode"})
			if got := callsByMethod(t, ops, "applyMouseMode", 1)[0]; got.name != "sess" || got.mouseOn != mouseOn {
				t.Errorf("applyMouseMode(%q, %v), want (%q, %v)", got.name, got.mouseOn, "sess", mouseOn)
			}
		})
	}
}

// Mouse options are best-effort, as in doStartSession: a failure to apply
// them never fails the relaunch.
func TestDoRelaunchSession_MouseModeFailureIsBestEffort(t *testing.T) {
	ops := &fakeStartOps{hasSessionResult: true, applyMouseModeErr: errors.New("tmux: no server")}
	if err := doRelaunchSession(context.Background(), ops, "sess", runtime.Config{Command: "sleep 300"}, DefaultConfig().SetupTimeout); err != nil {
		t.Fatalf("doRelaunchSession = %v, want nil (mouse options are best-effort)", err)
	}
}

// The relaunch reuses buildLaunchCommand, so a long prompt is respawned via the
// $(cat ...) file-expansion form — identical to box creation.
func TestDoRelaunchSession_LongPromptUsesFileExpansion(t *testing.T) {
	workDir := t.TempDir()
	ops := &fakeStartOps{hasSessionResult: true}

	cfg := runtime.Config{
		WorkDir:      workDir,
		Command:      "claude",
		PromptFlag:   "-p",
		PromptSuffix: "'" + strings.Repeat("x", maxInlinePromptLen+100) + "'",
	}
	if err := doRelaunchSession(context.Background(), ops, "sess", cfg, DefaultConfig().SetupTimeout); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	respawn := callsByMethod(t, ops, "respawnAgent", 1)[0]
	if !strings.Contains(respawn.command, "$(cat") {
		t.Errorf("respawnAgent command = %q, want $(cat ...) file expansion", respawn.command)
	}
}

// ---------------------------------------------------------------------------
// ensureFreshSession tests
// ---------------------------------------------------------------------------

func TestEnsureFreshSession_Success(t *testing.T) {
	ops := &fakeStartOps{}

	cfg := runtime.Config{
		WorkDir: "/proj",
		Command: "claude",
		Env:     map[string]string{"GC_AGENT": "mayor"},
	}
	err := ensureFreshSession(ops, "gc-test", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{"createSession"})

	// Verify config passed through.
	c := ops.calls[0]
	if c.name != "gc-test" {
		t.Errorf("name = %q, want %q", c.name, "gc-test")
	}
	if c.workDir != "/proj" {
		t.Errorf("workDir = %q, want %q", c.workDir, "/proj")
	}
	if c.command != "env -u CI -u NO_COLOR claude" {
		t.Errorf("command = %q, want %q", c.command, "env -u CI -u NO_COLOR claude")
	}
	if c.env["GC_AGENT"] != "mayor" {
		t.Errorf("env = %v, want GC_AGENT=mayor", c.env)
	}
}

func TestEnsureFreshSession_ZombieDetection(t *testing.T) {
	running := true
	ops := &fakeStartOps{
		isSessionRunningResult: &running,
		createErrs:             []error{ErrSessionExists},
		isRuntimeRunningResult: false, // zombie
	}

	cfg := runtime.Config{
		WorkDir:      "/proj",
		Command:      "claude",
		ProcessNames: []string{"claude", "node"},
	}
	err := ensureFreshSession(ops, "gc-test", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"isSessionRunning",
		"isRuntimeRunning",
		"killSession",
		"createSession",
	})

	// Verify isRuntimeRunning received the ProcessNames from config.
	irt := ops.calls[2]
	if len(irt.processNames) != 2 || irt.processNames[0] != "claude" || irt.processNames[1] != "node" {
		t.Errorf("isRuntimeRunning processNames = %v, want [claude node]", irt.processNames)
	}

	// Verify recreate (second createSession) passes same config as initial.
	first := ops.calls[0]
	second := ops.calls[4]
	if first.workDir != second.workDir {
		t.Errorf("recreate workDir = %q, initial = %q", second.workDir, first.workDir)
	}
	if first.command != second.command {
		t.Errorf("recreate command = %q, initial = %q", second.command, first.command)
	}
}

func TestEnsureFreshSession_HealthyExisting(t *testing.T) {
	running := true
	ops := &fakeStartOps{
		isSessionRunningResult: &running,
		createErrs:             []error{ErrSessionExists},
		isRuntimeRunningResult: true, // alive
	}

	err := ensureFreshSession(ops, "test", runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
	})
	if err == nil {
		t.Fatal("expected error for duplicate session")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error = %q, want 'already exists'", err)
	}

	// Should not kill or recreate.
	assertCallSequence(t, ops, []string{"createSession", "isSessionRunning", "isRuntimeRunning"})
}

// A held session whose agent liveness cannot be read (the process table did
// not answer) is refused like a live one: the error says the name is taken
// and carries the runtime.ErrRuntimeUnavailable cause, and nothing is killed
// or recreated. Kills reading a failed liveness read as a zombie.
func TestEnsureFreshSession_UnknownLivenessRefusesHeldName(t *testing.T) {
	running := true
	ops := &fakeStartOps{
		isSessionRunningResult: &running,
		createErrs:             []error{ErrSessionExists},
		isRuntimeRunningErr:    fmt.Errorf("%w: reading the process table: signal: killed", runtime.ErrRuntimeUnavailable),
	}

	err := ensureFreshSession(ops, "test", runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
	})
	if !errors.Is(err, runtime.ErrSessionExists) || !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Fatalf("ensureFreshSession = %v, want runtime.ErrSessionExists carrying runtime.ErrRuntimeUnavailable", err)
	}
	assertCallSequence(t, ops, []string{"createSession", "isSessionRunning", "isRuntimeRunning"})
}

func TestEnsureFreshSession_DuplicateNoProcessNames(t *testing.T) {
	running := true
	ops := &fakeStartOps{
		isSessionRunningResult: &running,
		createErrs:             []error{ErrSessionExists},
	}

	// Without ProcessNames, a live session is still treated as a duplicate.
	err := ensureFreshSession(ops, "test", runtime.Config{
		Command: "sleep 300",
	})
	if err == nil {
		t.Fatal("expected error for duplicate session")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error = %q, want 'already exists'", err)
	}

	// Should not call isRuntimeRunning or kill.
	assertCallSequence(t, ops, []string{"createSession", "isSessionRunning"})
}

func TestEnsureFreshSession_DeadPaneWithoutProcessNames(t *testing.T) {
	running := false
	ops := &fakeStartOps{
		isSessionRunningResult: &running,
		createErrs:             []error{ErrSessionExists},
	}

	err := ensureFreshSession(ops, "test", runtime.Config{
		Command: "sleep 300",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{
		"createSession",
		"isSessionRunning",
		"killSession",
		"createSession",
	})
}

func TestEnsureFreshSession_ZombieKillFails(t *testing.T) {
	running := true
	ops := &fakeStartOps{
		isSessionRunningResult: &running,
		createErrs:             []error{ErrSessionExists},
		isRuntimeRunningResult: false, // zombie
		killErr:                errors.New("permission denied"),
	}

	err := ensureFreshSession(ops, "test", runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "killing zombie session") {
		t.Errorf("error = %q, want 'killing zombie session'", err)
	}
}

func TestEnsureFreshSession_RecreateRace(t *testing.T) {
	// After zombie kill, recreate gets ErrSessionExists from a concurrent process.
	running := true
	ops := &fakeStartOps{
		isSessionRunningResult: &running,
		createErrs:             []error{ErrSessionExists, ErrSessionExists},
		isRuntimeRunningResult: false, // zombie
	}

	err := ensureFreshSession(ops, "test", runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v (race should be tolerated)", err)
	}
}

func TestEnsureFreshSession_RecreateFails(t *testing.T) {
	running := true
	ops := &fakeStartOps{
		isSessionRunningResult: &running,
		createErrs:             []error{ErrSessionExists, errors.New("out of memory")},
		isRuntimeRunningResult: false, // zombie
	}

	err := ensureFreshSession(ops, "test", runtime.Config{
		Command:      "claude",
		ProcessNames: []string{"claude"},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "creating session after zombie cleanup") {
		t.Errorf("error = %q, want 'creating session after zombie cleanup'", err)
	}
}

func TestEnsureFreshSession_DeadPaneCleanupRetriesNoServer(t *testing.T) {
	running := false
	ops := &fakeStartOps{
		isSessionRunningResult: &running,
		createErrs:             []error{ErrSessionExists, ErrNoServer, nil},
	}

	err := ensureFreshSession(ops, "test", runtime.Config{
		Command: "sleep 300",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertCallSequence(t, ops, []string{"createSession", "isSessionRunning", "killSession", "createSession", "createSession"})
}

// ---------------------------------------------------------------------------
// ensureFreshSession prompt suffix tests
// ---------------------------------------------------------------------------

// TestEnsureFreshSession_PromptSuffixAppendedToCommand verifies that
// PromptSuffix is appended to the command as a positional argument.
// This is the behavior that caused OpenCode to crash: the prompt text
// (beacon + instructions) was passed as argv[1], which OpenCode interprets
// as a project directory path.
func TestEnsureFreshSession_PromptSuffixAppendedToCommand(t *testing.T) {
	ops := &fakeStartOps{}

	cfg := runtime.Config{
		WorkDir:      "/proj",
		Command:      "opencode",
		PromptSuffix: "'You are an agent. Do work.'",
	}
	err := ensureFreshSession(ops, "gc-test-prompt", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertCallSequence(t, ops, []string{"createSession"})

	// The command passed to createSession should have the prompt appended.
	c := ops.calls[0]
	if c.command != "opencode 'You are an agent. Do work.'" {
		t.Errorf("createSession command = %q, want %q", c.command, "opencode 'You are an agent. Do work.'")
	}
}

// A Codex positional startup prompt is itself the first user turn. Sending the
// configured startup nudge through tmux immediately afterwards can interrupt
// that turn while Codex is still starting MCP servers, dropping the behavioral
// prime from the transcript. Keep the prime and first task in one argv turn.
func TestEnsureFreshSession_CodexEmbedsNudgeInPrompt(t *testing.T) {
	ops := &fakeStartOps{}
	cfg := runtime.Config{
		WorkDir:      "/proj",
		Command:      "codex --model gpt-5.6-terra",
		ProviderName: "codex",
		PromptSuffix: shellquote.Quote("ROLE PRIME"),
		Nudge:        "CLAIM WORK",
	}

	if err := ensureFreshSession(ops, "gc-test-codex-prime", cfg); err != nil {
		t.Fatalf("ensureFreshSession: %v", err)
	}

	args := shellquote.Split(ops.calls[0].command)
	if got, want := args[len(args)-1], "ROLE PRIME\n\nCLAIM WORK"; got != want {
		t.Fatalf("initial Codex prompt = %q, want %q", got, want)
	}
}

func TestDoStartSession_CodexEmbeddedNudgeIsNotSentAgain(t *testing.T) {
	ops := &fakeStartOps{hasSessionResult: true}
	cfg := runtime.Config{
		Command:      "codex --model gpt-5.6-terra",
		ProviderName: "codex",
		PromptSuffix: shellquote.Quote("ROLE PRIME"),
		Nudge:        "CLAIM WORK",
	}

	if err := doStartSession(context.Background(), ops, "gc-test-codex-prime", cfg, DefaultConfig().SetupTimeout); err != nil {
		t.Fatalf("doStartSession: %v", err)
	}
	if containsMethod(ops.callMethods(), "sendKeys") {
		t.Fatalf("startup nudge was sent separately after being embedded: %v", ops.callMethods())
	}
}

func TestDoStartSession_NonCodexKeepsSeparateNudge(t *testing.T) {
	ops := &fakeStartOps{hasSessionResult: true}
	cfg := runtime.Config{
		Command:      "claude --model sonnet",
		PromptSuffix: shellquote.Quote("ROLE PRIME"),
		Nudge:        "CLAIM WORK",
	}

	if err := doStartSession(context.Background(), ops, "gc-test-claude-prime", cfg, DefaultConfig().SetupTimeout); err != nil {
		t.Fatalf("doStartSession: %v", err)
	}
	sends := callsByMethod(t, ops, "sendKeys", 1)
	if got, want := sends[0].command, "CLAIM WORK"; got != want {
		t.Fatalf("separate startup nudge = %q, want %q", got, want)
	}
}

func TestCodexStartupUsesResolvedProvider(t *testing.T) {
	cfg := runtime.Config{Command: "wrapper --agent custom", ProviderName: "codex", PromptSuffix: shellquote.Quote("ROLE PRIME"), Nudge: "CLAIM WORK"}
	ops := &fakeStartOps{hasSessionResult: true}
	if err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout); err != nil {
		t.Fatal(err)
	}
	if containsMethod(ops.callMethods(), "sendKeys") || containsMethod(ops.callMethods(), "recordUnconfirmedNudge") {
		t.Fatalf("folded nudge entered delivery ladder: %v", ops.callMethods())
	}
	command, _, err := buildLaunchCommand("test", cfg)
	if err != nil {
		t.Fatal(err)
	}
	args := shellquote.Split(command)
	if got := args[len(args)-1]; got != "ROLE PRIME\n\nCLAIM WORK" {
		t.Fatalf("prompt = %q", got)
	}
}

func TestCodexCommandWithOtherProviderKeepsSeparateNudge(t *testing.T) {
	cfg := runtime.Config{Command: "codex", ProviderName: "other", PromptSuffix: shellquote.Quote("ROLE"), Nudge: "WORK"}
	ops := &fakeStartOps{hasSessionResult: true}
	if err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout); err != nil {
		t.Fatal(err)
	}
	callsByMethod(t, ops, "sendKeys", 1)
}

func TestCodexStartupLongFoldedPromptUsesFile(t *testing.T) {
	prime := strings.Repeat("x", maxInlinePromptLen)
	cfg := runtime.Config{WorkDir: t.TempDir(), Command: "wrapper", ProviderName: "codex", PromptSuffix: shellquote.Quote(prime), Nudge: "claim's work"}
	_, path, err := buildLaunchCommand("test", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if path == "" {
		t.Fatal("folded prompt did not use a file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), prime+"\n\nclaim's work"; got != want {
		t.Fatalf("file contents = %q, want %q", got, want)
	}
}

func TestCodexStartupArgumentLimit(t *testing.T) {
	// Linux MAX_ARG_STRLEN includes the terminating NUL. Include a multibyte
	// character and a quote to check unquoted byte length, not runes or shell text.
	const maxTextBytes = 131071
	prime := "role's π"
	for _, tc := range []struct {
		name        string
		foldedBytes int
		fold        bool
	}{
		{"last fits", maxTextBytes, true},
		{"first too large", maxTextBytes + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nudge := strings.Repeat("n", tc.foldedBytes-len(prime)-2)
			cfg := runtime.Config{WorkDir: t.TempDir(), Command: "codex", ProviderName: "codex", PromptSuffix: shellquote.Quote(prime), Nudge: nudge}
			command, path, err := buildLaunchCommand("limit", cfg)
			if err != nil {
				t.Fatal(err)
			}
			var got string
			if path != "" {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				got = string(data)
			} else {
				args := shellquote.Split(command)
				got = args[len(args)-1]
			}
			want := prime
			if tc.fold {
				want += "\n\n" + nudge
			}
			if got != want {
				t.Fatalf("launch prompt length = %d, want %d", len(got), len(want))
			}
			ops := &fakeStartOps{hasSessionResult: true}
			if err := doStartSession(context.Background(), ops, "limit", cfg, DefaultConfig().SetupTimeout); err != nil {
				t.Fatal(err)
			}
			if tc.fold {
				if containsMethod(ops.callMethods(), "sendKeys") {
					t.Fatal("folded nudge sent separately")
				}
			} else {
				sends := callsByMethod(t, ops, "sendKeys", 1)
				if sends[0].command != nudge {
					t.Fatal("separate nudge differs")
				}
			}
		})
	}
}

// A one-shot launch never delivers its startup nudge (finishLaunch returns
// before that step), so folding must not add it to the command line either.
func TestCodexOneShotLaunchLeavesPromptUnchanged(t *testing.T) {
	cfg := runtime.Config{Command: "codex exec", ProviderName: "codex", Lifecycle: runtime.LifecycleOneShot, PromptSuffix: shellquote.Quote("ROLE PRIME"), Nudge: "CLAIM WORK"}
	command, _, err := buildLaunchCommand("test", cfg)
	if err != nil {
		t.Fatal(err)
	}
	args := shellquote.Split(command)
	if got, want := args[len(args)-1], "ROLE PRIME"; got != want {
		t.Fatalf("one-shot prompt = %q, want %q", got, want)
	}
}

func TestCodexResumeKeepsSeparateNudge(t *testing.T) {
	cfg := runtime.Config{Command: "wrapper resume", ProviderName: "codex", Nudge: "CLAIM WORK"}
	ops := &fakeStartOps{hasSessionResult: true}
	if err := doStartSession(context.Background(), ops, "test", cfg, DefaultConfig().SetupTimeout); err != nil {
		t.Fatal(err)
	}
	callsByMethod(t, ops, "sendKeys", 1)
}

// TestEnsureFreshSession_PromptSuffixWithFlagPrefix verifies that when
// PromptFlag is set, the flag is prepended to PromptSuffix in the
// command. This is the correct behavior for providers that accept
// prompts via named flags.
func TestEnsureFreshSession_PromptSuffixWithFlagPrefix(t *testing.T) {
	ops := &fakeStartOps{}

	cfg := runtime.Config{
		WorkDir:      "/proj",
		Command:      "myprovider",
		PromptSuffix: "'You are an agent.'",
		PromptFlag:   "--prompt",
	}
	err := ensureFreshSession(ops, "gc-test-flag", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	c := ops.calls[0]
	want := "myprovider --prompt 'You are an agent.'"
	if c.command != want {
		t.Errorf("createSession command = %q, want %q", c.command, want)
	}
}

// TestEnsureFreshSession_EmptyPromptSuffix verifies that when PromptSuffix
// is empty (PromptMode "none"), the command is passed through unchanged.
// This is the correct behavior for OpenCode and Codex.
func TestEnsureFreshSession_EmptyPromptSuffix(t *testing.T) {
	ops := &fakeStartOps{}

	cfg := runtime.Config{
		WorkDir: "/proj",
		Command: "opencode",
	}
	err := ensureFreshSession(ops, "gc-test-none", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	c := ops.calls[0]
	if c.command != "opencode" {
		t.Errorf("createSession command = %q, want %q — no prompt should be appended", c.command, "opencode")
	}
}

// TestEnsureFreshSession_LongPromptSuffixUsesFileExpansion verifies that
// prompts exceeding maxInlinePromptLen are written to a temp file and
// loaded via $(cat ...) shell expansion to avoid tmux protocol limits.
func TestEnsureFreshSession_LongPromptSuffixUsesFileExpansion(t *testing.T) {
	ops := &fakeStartOps{}

	longPrompt := "'" + strings.Repeat("x", maxInlinePromptLen+100) + "'"
	cfg := runtime.Config{
		WorkDir:      t.TempDir(),
		Command:      "claude --dangerously-skip-permissions",
		PromptSuffix: longPrompt,
	}
	err := ensureFreshSession(ops, "gc-test-long", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	c := ops.calls[0]
	// Should use sh -c with $(cat ...) expansion rather than inline.
	_ = longPromptScriptFromCommand(t, c.command)
	if !strings.Contains(c.command, "$(cat ") {
		t.Errorf("long prompt should use $(cat ...) file expansion, got %q", c.command)
	}
}

// TestEnsureFreshSession_LongPromptWithFlagUsesFileExpansion verifies that
// the flag-mode file-expansion path preserves the flag as a separate
// argument. Without this fix, the flag would be lost when the prompt
// spills to a temp file.
func TestEnsureFreshSession_LongPromptWithFlagUsesFileExpansion(t *testing.T) {
	ops := &fakeStartOps{}

	longPrompt := "'" + strings.Repeat("x", maxInlinePromptLen+100) + "'"
	cfg := runtime.Config{
		WorkDir:      t.TempDir(),
		Command:      "myprovider",
		PromptSuffix: longPrompt,
		PromptFlag:   "--prompt",
	}
	err := ensureFreshSession(ops, "gc-test-flag-long", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	c := ops.calls[0]
	// Should use sh -c with $(cat ...) expansion.
	if !strings.HasPrefix(c.command, "sh -c '") {
		t.Fatalf("long prompt should use sh -c wrapper, got %q", c.command)
	}
	// The flag must appear as a separate token before the loaded prompt.
	if !strings.Contains(c.command, `--prompt "$__gc_prompt"`) {
		t.Errorf("flag-mode long prompt should pass the loaded prompt after --prompt, got %q", c.command)
	}
}

func longPromptScriptFromCommand(t *testing.T, command string) string {
	t.Helper()
	args := shellquote.Split(command)
	if len(args) >= 5 && args[0] == "env" && args[1] == "-u" && args[2] == "CI" && args[3] == "-u" && args[4] == "NO_COLOR" {
		args = args[5:]
	}
	if len(args) != 3 || args[0] != "sh" || args[1] != "-c" {
		t.Fatalf("long-prompt command should be sh -c <script>, got args %#v from %q", args, command)
	}
	return args[2]
}

func promptFileFromLongPromptCommand(t *testing.T, command string) string {
	t.Helper()
	script := longPromptScriptFromCommand(t, command)
	const marker = `$(cat `
	start := strings.Index(script, marker)
	if start < 0 {
		t.Fatalf("long-prompt script missing cat expansion: %q", script)
	}
	start += len(marker)
	end := strings.Index(script[start:], ` && printf .)`)
	if end < 0 {
		t.Fatalf("long-prompt script has unterminated prompt path: %q", script)
	}
	args := shellquote.Split(script[start : start+end])
	if len(args) != 1 {
		t.Fatalf("long-prompt script has invalid prompt path expression %q parsed as %#v", script[start:start+end], args)
	}
	return args[0]
}

func TestEnsureFreshSession_LongPromptRemovesPromptFileBeforeExec(t *testing.T) {
	ops := &fakeStartOps{}

	longPrompt := "'" + strings.Repeat("x", maxInlinePromptLen+100) + "'"
	cfg := runtime.Config{
		WorkDir:      t.TempDir(),
		Command:      "claude --dangerously-skip-permissions",
		PromptSuffix: longPrompt,
	}
	if err := ensureFreshSession(ops, "gc-test-clean-before-exec", cfg); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	c := ops.calls[0]
	script := longPromptScriptFromCommand(t, c.command)
	readIdx := strings.Index(script, "$(cat ")
	rmIdx := strings.Index(script, "rm -f ")
	execIdx := strings.Index(script, "exec ")
	if readIdx < 0 || rmIdx < 0 || execIdx < 0 {
		t.Fatalf("long-prompt script missing read/remove/exec sequence: %q", script)
	}
	if readIdx >= rmIdx || rmIdx >= execIdx {
		t.Fatalf("prompt file must be read and removed before exec replaces the shell, got %q", script)
	}
}

func TestLongPromptCommandPreservesTrailingNewlines(t *testing.T) {
	tmp := t.TempDir()
	promptDir := filepath.Join(tmp, "dir$HOME")
	if err := os.MkdirAll(promptDir, 0o700); err != nil {
		t.Fatalf("create prompt dir: %v", err)
	}
	promptFile := filepath.Join(promptDir, "prompt.txt")
	outFile := filepath.Join(tmp, "out.txt")
	rawPrompt := "first line\nsecond line\n\n"
	if err := os.WriteFile(promptFile, []byte(rawPrompt), 0o600); err != nil {
		t.Fatalf("write prompt: %v", err)
	}

	receiver := "sh -c " + shellquote.Quote(`printf %s "$1" > "$0"`) + " " + shellquote.Quote(outFile)
	command := longPromptCommand(receiver, "", promptFile)
	cmd := exec.Command("sh", "-c", command)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("running long prompt command: %v\n%s", err, output)
	}

	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if string(got) != rawPrompt {
		t.Fatalf("prompt payload mismatch:\ngot  %q\nwant %q", string(got), rawPrompt)
	}
	if _, err := os.Stat(promptFile); !os.IsNotExist(err) {
		t.Fatalf("prompt file should be removed by wrapper, stat err = %v", err)
	}
}

func TestEnsureFreshSession_LongPromptShellWrapperQuotesScript(t *testing.T) {
	ops := &fakeStartOps{}

	tmpRoot := filepath.Join(t.TempDir(), "o'brien")
	if err := os.MkdirAll(tmpRoot, 0o700); err != nil {
		t.Fatalf("setup: %v", err)
	}
	t.Setenv("TMPDIR", tmpRoot)

	cfg := runtime.Config{
		WorkDir:      "",
		Command:      "claude",
		PromptSuffix: "'" + strings.Repeat("x", maxInlinePromptLen+100) + "'",
	}
	if err := ensureFreshSession(ops, "gc-test-quoted-tempdir", cfg); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	promptFile := promptFileFromLongPromptCommand(t, ops.calls[0].command)
	if !strings.HasPrefix(promptFile, tmpRoot+string(os.PathSeparator)) {
		t.Fatalf("quoted wrapper should preserve temp path prefix %q, got %q", tmpRoot, promptFile)
	}
}

func TestEnsureFreshSession_CreateSessionFailureRemovesPromptFile(t *testing.T) {
	ops := &fakeStartOps{createErrs: []error{errors.New("tmux create failed")}}

	workDir := t.TempDir()
	longPrompt := "'" + strings.Repeat("x", maxInlinePromptLen+100) + "'"
	cfg := runtime.Config{
		WorkDir:      workDir,
		Command:      "claude",
		PromptSuffix: longPrompt,
	}
	err := ensureFreshSession(ops, "gc-test-create-fails", cfg)
	if err == nil {
		t.Fatal("expected createSession error")
	}

	promptFile := promptFileFromLongPromptCommand(t, ops.calls[0].command)
	if _, statErr := os.Stat(promptFile); !os.IsNotExist(statErr) {
		t.Fatalf("prompt file should be removed after createSession failure, stat err = %v", statErr)
	}
}

func TestEnsureFreshSession_RecreateRaceRemovesUnusedPromptFile(t *testing.T) {
	running := true
	ops := &fakeStartOps{
		isSessionRunningResult: &running,
		createErrs:             []error{ErrSessionExists, ErrSessionExists},
		isRuntimeRunningResult: false,
	}

	cfg := runtime.Config{
		WorkDir:      t.TempDir(),
		Command:      "claude",
		PromptSuffix: "'" + strings.Repeat("x", maxInlinePromptLen+100) + "'",
		ProcessNames: []string{"claude"},
	}
	if err := ensureFreshSession(ops, "gc-test-recreate-race", cfg); err != nil {
		t.Fatalf("unexpected error: %v (race should be tolerated)", err)
	}

	promptFile := promptFileFromLongPromptCommand(t, ops.calls[0].command)
	if _, statErr := os.Stat(promptFile); !os.IsNotExist(statErr) {
		t.Fatalf("unused prompt file should be removed after tolerated recreate race, stat err = %v", statErr)
	}
}

// TestEnsureFreshSession_LongPromptUnusableWorkDirReturnsError verifies that
// a non-empty invalid WorkDir remains fatal. Falling back to OS temp for the
// prompt file would let real tmux start the pane in its default directory,
// which can put agents in the wrong checkout.
func TestEnsureFreshSession_LongPromptUnusableWorkDirReturnsError(t *testing.T) {
	ops := &fakeStartOps{}

	// A deep path whose ancestors can't be created (os.MkdirAll fails on a
	// path that descends into a regular file).
	tmp := t.TempDir()
	regularFile := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(regularFile, []byte("sentinel"), 0o644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	unusableWorkDir := filepath.Join(regularFile, "worktree-that-cannot-exist")

	longPromptRaw := strings.Repeat("x", maxInlinePromptLen+100)
	longPrompt := "'" + longPromptRaw + "'"
	cfg := runtime.Config{
		WorkDir:      unusableWorkDir,
		Command:      "claude --dangerously-skip-permissions",
		PromptSuffix: longPrompt,
	}
	err := ensureFreshSession(ops, "gc-test-unusable-workdir", cfg)
	if err == nil {
		t.Fatal("expected invalid workdir error")
	}
	if !strings.Contains(err.Error(), "workdir unavailable") {
		t.Fatalf("expected workdir unavailable error, got %v", err)
	}
	if len(ops.calls) != 0 {
		t.Fatalf("createSession should not be called for invalid WorkDir, calls = %#v", ops.calls)
	}
}

func TestEnsureFreshSession_LongPromptValidWorkDirUnusableTmpFallsBackToOSTemp(t *testing.T) {
	ops := &fakeStartOps{}
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, ".gc"), []byte("not a dir"), 0o644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	longPromptRaw := strings.Repeat("x", maxInlinePromptLen+100)
	cfg := runtime.Config{
		WorkDir:      workDir,
		Command:      "claude --dangerously-skip-permissions",
		PromptSuffix: "'" + longPromptRaw + "'",
	}
	if err := ensureFreshSession(ops, "gc-test-workdir-tmp-fallback", cfg); err != nil {
		t.Fatalf("expected OS temp dir fallback, got error: %v", err)
	}

	c := ops.calls[0]
	if strings.Contains(c.command, longPromptRaw) {
		t.Errorf("raw prompt leaked into tmux command, command = %q", c.command)
	}
	promptFile := promptFileFromLongPromptCommand(t, c.command)
	expectedDir := fallbackPromptDir(tmpRoot)
	if !strings.HasPrefix(promptFile, expectedDir+string(os.PathSeparator)) {
		t.Errorf("expected OS fallback prompt under %q, got %q", expectedDir, promptFile)
	}
}

// TestEnsureFreshSession_LongPromptEmptyWorkDirFallsBackToOSTemp verifies
// that when WorkDir is empty the long-prompt path still writes to OS temp
// instead of silently falling back to inline embedding.
func TestEnsureFreshSession_LongPromptEmptyWorkDirFallsBackToOSTemp(t *testing.T) {
	ops := &fakeStartOps{}
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	longPromptRaw := strings.Repeat("y", maxInlinePromptLen+100)
	longPrompt := "'" + longPromptRaw + "'"
	cfg := runtime.Config{
		WorkDir:      "",
		Command:      "claude",
		PromptSuffix: longPrompt,
	}
	err := ensureFreshSession(ops, "gc-test-empty-workdir", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	c := ops.calls[0]

	_ = longPromptScriptFromCommand(t, c.command)
	if strings.Contains(c.command, longPromptRaw) {
		t.Errorf("raw prompt leaked into tmux command, command = %q", c.command)
	}
	promptFile := promptFileFromLongPromptCommand(t, c.command)
	expectedDir := fallbackPromptDir(tmpRoot)
	if !strings.HasPrefix(promptFile, expectedDir+string(os.PathSeparator)) {
		t.Errorf("expected OS fallback prompt under %q, got %q", expectedDir, promptFile)
	}
}

func TestEnsureFreshSession_LongPromptFileWriteFailureDoesNotCreateSession(t *testing.T) {
	ops := &fakeStartOps{}

	tmp := t.TempDir()
	regularFile := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(regularFile, []byte("sentinel"), 0o644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	t.Setenv("TMPDIR", regularFile)

	cfg := runtime.Config{
		WorkDir:      filepath.Join(regularFile, "worktree-that-cannot-exist"),
		Command:      "claude",
		PromptSuffix: "'" + strings.Repeat("x", maxInlinePromptLen+100) + "'",
	}
	err := ensureFreshSession(ops, "gc-test-no-prompt-file", cfg)
	if err == nil {
		t.Fatal("expected prompt file write failure")
	}
	if len(ops.calls) != 0 {
		t.Fatalf("createSession should not be called when prompt file creation fails, calls = %#v", ops.calls)
	}
}

// TestEnsureFreshSession_LongPromptWorkDirPreferredOverOSTemp verifies that
// when the configured WorkDir is usable, the prompt file lands inside it
// (not OS temp). This preserves the session-scoped lifetime of the file so
// it gets cleaned up alongside the session.
func TestEnsureFreshSession_LongPromptWorkDirPreferredOverOSTemp(t *testing.T) {
	ops := &fakeStartOps{}

	workDir := t.TempDir()
	longPrompt := "'" + strings.Repeat("z", maxInlinePromptLen+100) + "'"
	cfg := runtime.Config{
		WorkDir:      workDir,
		Command:      "claude",
		PromptSuffix: longPrompt,
	}
	err := ensureFreshSession(ops, "gc-test-prefer-workdir", cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	c := ops.calls[0]
	// The prompt file path appears inside the sh -c wrapper. It should be
	// rooted at workDir/.gc/tmp rather than os.TempDir.
	expectedDir := filepath.Join(workDir, ".gc", "tmp")
	if !strings.Contains(c.command, expectedDir) {
		t.Errorf("expected prompt file under %q, got command %q", expectedDir, c.command)
	}
}

func TestTmuxStartOpsRunSetupCommandUsesGC_DIRAsWorkingDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	ops := &tmuxStartOps{tm: &Tmux{cfg: DefaultConfig()}}

	if err := ops.runSetupCommand(context.Background(), "touch prestart-marker", map[string]string{
		"GC_DIR": tmpDir,
	}, time.Second); err != nil {
		t.Fatalf("runSetupCommand: %v", err)
	}

	if _, err := os.Stat(filepath.Join(tmpDir, "prestart-marker")); err != nil {
		t.Fatalf("prestart-marker not created in GC_DIR: %v", err)
	}
}

func TestPaneDeadInfoParsesStatusAndSignal(t *testing.T) {
	tm := NewTmux()
	exec := &fakeExecutor{out: "pane\t139|SIGSEGV\n"}
	tm.exec = exec

	status, signal := tm.PaneDeadInfo("mayor")
	if status != "139" || signal != "SIGSEGV" {
		t.Fatalf("PaneDeadInfo = (%q, %q), want (139, SIGSEGV)", status, signal)
	}
	if len(exec.calls) == 0 {
		t.Fatal("no tmux call recorded")
	}
	last := exec.calls[len(exec.calls)-1]
	if joined := strings.Join(last, " "); !strings.Contains(joined, "#{pane_dead_status}|#{pane_dead_signal}") {
		t.Fatalf("display-message args = %v, want pane_dead format", last)
	}
}

func TestPaneDeadInfoErrorReturnsEmpty(t *testing.T) {
	tm := NewTmux()
	tm.exec = &fakeExecutor{err: errors.New("no such pane")}
	if status, signal := tm.PaneDeadInfo("mayor"); status != "" || signal != "" {
		t.Fatalf("PaneDeadInfo = (%q, %q), want empty on error", status, signal)
	}
}

func TestRecordStartCrashWritesDurableArtifact(t *testing.T) {
	dir := t.TempDir()
	tm := NewTmux()
	o := &tmuxStartOps{tm: tm, runtimeDir: dir}

	path := o.recordStartCrash("mayor", "panic: startup failed\nPane is dead", "139", "SIGSEGV")
	want := filepath.Join(citylayout.SessionDiagnosticsDirForRuntimeDir(dir), "mayor", "start-stderr.log")
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading artifact: %v", err)
	}
	for _, sub := range []string{"session: mayor", "exit-status: 139", "signal: SIGSEGV", "panic: startup failed", "Pane is dead"} {
		if !strings.Contains(string(data), sub) {
			t.Fatalf("artifact = %q, want substring %q", data, sub)
		}
	}
}

func TestRecordStartCrashDisabledWhenNoRuntimeDir(t *testing.T) {
	tm := NewTmux()
	o := &tmuxStartOps{tm: tm, runtimeDir: ""}
	if path := o.recordStartCrash("mayor", "x", "139", "SIGSEGV"); path != "" {
		t.Fatalf("path = %q, want empty when runtimeDir unset", path)
	}
}

// ── Activity-aware setup budget ([session] setup_max_timeout) ────────────────

// TestRunSetupCommandActivityIdleKillsSilentHang proves the hung-command
// protection survives the activity mode: a command producing no output still
// dies after the idle budget, well before its own runtime.
func TestRunSetupCommandActivityIdleKillsSilentHang(t *testing.T) {
	ops := &tmuxStartOps{tm: &Tmux{}, setupMaxTimeout: 30 * time.Second}

	start := time.Now()
	err := ops.runSetupCommand(
		context.Background(),
		"sleep 30",
		map[string]string{},
		300*time.Millisecond,
	)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("silent hang must fail the setup command")
	}
	// Idle (300ms) + cancel grace (10s) is the worst case; sleep 30 dying to
	// the group interrupt ends it far earlier, but bound loosely for CI.
	if elapsed >= 15*time.Second {
		t.Fatalf("silent hang outlived the idle budget: %v", elapsed)
	}
	if !strings.Contains(err.Error(), "no output within the idle timeout") {
		t.Fatalf("error should name the idle budget, got: %v", err)
	}
}

// TestRunSetupCommandActivityCeilingKillsRunaway proves the runaway backstop:
// continuous output must not extend a command past the absolute ceiling.
func TestRunSetupCommandActivityCeilingKillsRunaway(t *testing.T) {
	ops := &tmuxStartOps{tm: &Tmux{}, setupMaxTimeout: 700 * time.Millisecond}

	start := time.Now()
	err := ops.runSetupCommand(
		context.Background(),
		"while true; do echo spinning; sleep 0.1; done",
		map[string]string{},
		300*time.Millisecond,
	)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("runaway streamer must fail the setup command at the ceiling")
	}
	if elapsed >= 15*time.Second {
		t.Fatalf("runaway streamer outlived the ceiling: %v", elapsed)
	}
	if !strings.Contains(err.Error(), "maximum runtime ceiling") {
		t.Fatalf("error should name the ceiling, got: %v", err)
	}
}

// TestRunSetupCommandCancellationRunsRollbackTrap is the pre_start-level
// regression for the staged-content data-loss class: a setup script that
// staged files aside and registered a rollback trap must get to run that trap
// when its deadline expires. Go's default context-cancel (SIGKILL) never let
// it; the cooperative group interrupt must.
func TestRunSetupCommandCancellationRunsRollbackTrap(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "restored")
	ops := &tmuxStartOps{tm: &Tmux{}, setupMaxTimeout: 30 * time.Second}

	err := ops.runSetupCommand(
		context.Background(),
		`trap 'echo restored > "$MARKER"; exit 130' INT TERM; sleep 30`,
		map[string]string{"MARKER": marker},
		300*time.Millisecond,
	)
	if err == nil {
		t.Fatal("expected the canceled setup command to report an error")
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("rollback trap never ran — staged state would have been lost: %v", statErr)
	}
}

// TestRunSetupCommandFailureOmitsCredentials pins the redaction on this
// adapter's own copy of the runner. A session_setup command is handed the
// session env and inherits the controller's, and both halves come back out of
// any command that traces itself (`set -x`) or prints a request it failed to
// make. The failure it lands in is durable — logs, event bus, bead notes — so
// unlike argv, a credential rendered here outlives the process.
//
// The session env value and the inherited one are separate assertions because
// they arrive by different routes: the caller assembled one and os.Environ()
// supplied the other, and a fix covering only the first is the shape this
// package shipped with.
func TestRunSetupCommandFailureOmitsCredentials(t *testing.T) {
	const inherited = "inherited-NOT-A-REAL-CREDENTIAL"
	const sentinel = "sk-test-NOT-A-REAL-CREDENTIAL-8f3a21"
	t.Setenv("ANTHROPIC_AUTH_TOKEN", inherited)
	ops := &tmuxStartOps{tm: &Tmux{}}

	err := ops.runSetupCommand(
		context.Background(),
		`echo "session=$GH_TOKEN" >&2; echo "inherited=$ANTHROPIC_AUTH_TOKEN"; exit 3`,
		map[string]string{"GH_TOKEN": sentinel},
		10*time.Second,
	)
	if err == nil {
		t.Fatal("a setup command exiting 3 must fail")
	}
	if strings.Contains(err.Error(), sentinel) {
		t.Errorf("the session env credential reached the failure: %v", err)
	}
	if strings.Contains(err.Error(), inherited) {
		t.Errorf("the inherited credential reached the failure: %v", err)
	}
	// The controls. Without them the assertions above pass on any error that
	// never captured the command's output at all.
	if !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("the command did not run as expected: %v", err)
	}
	for _, want := range []string{"stderr: session=" + runtime.RedactedValue, "stdout: inherited=" + runtime.RedactedValue} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("failure detail missing %q, so nothing here was scrubbed: %v", want, err)
		}
	}
}

func TestDiscardPartialStartup(t *testing.T) {
	partialErr := fmt.Errorf("%w: second chunk", errPartialPasteDelivery)
	cleanupErr := errors.New("process cleanup failed")
	fallbackErr := errors.New("fallback kill failed")

	t.Run("unrelated error does not kill", func(t *testing.T) {
		calls := 0
		err := discardPartialStartup(errors.New("other"), func() error { calls++; return nil }, func() error { calls++; return nil })
		if err == nil || calls != 0 {
			t.Fatalf("discardPartialStartup() = %v, kill calls = %d; want original error and no kills", err, calls)
		}
	})

	t.Run("process cleanup succeeds", func(t *testing.T) {
		fallbackCalls := 0
		err := discardPartialStartup(partialErr, func() error { return nil }, func() error { fallbackCalls++; return nil })
		if !errors.Is(err, errPartialPasteDelivery) || fallbackCalls != 0 {
			t.Fatalf("discardPartialStartup() = %v, fallback calls = %d", err, fallbackCalls)
		}
	})

	t.Run("session already gone skips fallback", func(t *testing.T) {
		fallbackCalls := 0
		err := discardPartialStartup(partialErr, func() error { return ErrSessionNotFound }, func() error { fallbackCalls++; return nil })
		if !errors.Is(err, errPartialPasteDelivery) || errors.Is(err, ErrSessionNotFound) || fallbackCalls != 0 {
			t.Fatalf("discardPartialStartup() = %v, fallback calls = %d", err, fallbackCalls)
		}
	})

	t.Run("fallback kill succeeds and cleanup failure is reported", func(t *testing.T) {
		err := discardPartialStartup(partialErr, func() error { return cleanupErr }, func() error { return nil })
		if !errors.Is(err, errPartialPasteDelivery) || !errors.Is(err, cleanupErr) {
			t.Fatalf("discardPartialStartup() = %v, want partial and cleanup errors", err)
		}
	})

	t.Run("both kill paths fail and both failures are reported", func(t *testing.T) {
		err := discardPartialStartup(partialErr, func() error { return cleanupErr }, func() error { return fallbackErr })
		if !errors.Is(err, errPartialPasteDelivery) || !errors.Is(err, cleanupErr) || !errors.Is(err, fallbackErr) {
			t.Fatalf("discardPartialStartup() = %v, want partial, cleanup, and fallback errors", err)
		}
	})
}

// partialPasteExecutor drives (*tmuxStartOps).sendKeys through the real Copilot
// chunking path. It reports GC_PROVIDER=copilot so the startup prompt is split,
// then fails one chosen paste with a non-transient error so delivery stops after
// an earlier chunk already landed — the partial-delivery state the discard is
// for. It records whether any kill reached tmux.
type partialPasteExecutor struct {
	mu        sync.Mutex
	pastes    int
	failPaste int
	kills     int
}

func (f *partialPasteExecutor) execute(args []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// The discard signals the pane's process for real, so the pane must name a
	// pid no process can have.
	if row, ok := fakeAgentPaneRowWithPID(args, noPaneProcess); ok {
		return row, nil
	}
	// tmux invocations carry leading flags (-u, socket selection), so match the
	// subcommand anywhere in the argument list rather than at a fixed index.
	switch {
	case tmuxArgsContain(args, "show-environment"):
		return "GC_PROVIDER=copilot", nil
	case tmuxArgsContain(args, "paste-buffer"):
		f.pastes++
		if f.pastes == f.failPaste {
			// Non-transient so sendTextWithRetry fails fast rather than
			// retrying this chunk until the deadline.
			return "", errors.New("no such session")
		}
	case tmuxArgsContain(args, "kill-session"):
		f.kills++
	}
	return "", nil
}

func tmuxArgsContain(args []string, verb string) bool {
	for _, arg := range args {
		if arg == verb {
			return true
		}
	}
	return false
}

func (f *partialPasteExecutor) executeCtx(_ context.Context, args []string) (string, error) {
	return f.execute(args)
}

func (f *partialPasteExecutor) killCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.kills
}

// largeCopilotPrompt is big enough to force more than one paste chunk.
func largeCopilotPrompt() string { return strings.Repeat("x", copilotMaxPasteBytes*2+1) }

// TestStartOpsSendKeysDiscardsPartialStartupOnFreshStart is the fresh-start half
// of the scope contract: Provider.Start created this box, so a prompt that only
// half-arrived must not be left running for reconciliation to accept.
func TestStartOpsSendKeysDiscardsPartialStartupOnFreshStart(t *testing.T) {
	fe := &partialPasteExecutor{failPaste: 2}
	tm := NewTmuxWithConfig(DefaultConfig())
	tm.exec = fe
	ops := newTmuxStartOps(tm, "", 0, runtime.Config{}, true)

	// The discard signals the pane's process for real, so stop before it if the
	// fake's pane names a pid that a process on this host could have.
	const session = "gc-test-partial-fresh"
	pane, err := tm.paneProcessState(session)
	if err != nil || fmt.Sprint(pane.PID) != noPaneProcess {
		t.Fatalf("fake pane process = %+v, %v; want pid %s, or the discard signals whatever process has it", pane, err, noPaneProcess)
	}

	err = ops.sendKeys(session, largeCopilotPrompt())
	if !errors.Is(err, errPartialPasteDelivery) {
		t.Fatalf("sendKeys() = %v, want errPartialPasteDelivery", err)
	}
	if fe.killCount() == 0 {
		t.Fatal("fresh start with a partial startup paste must discard the session, but no kill reached tmux")
	}
}

// TestStartOpsSendKeysKeepsWarmBoxOnRelaunch is the half that regressed: this
// PR's discard originally fired on every path through launchOrchestration,
// including Relaunch and RunLive, which drive an already-warm box that
// Provider.Relaunch documents it leaves in place on failure.
func TestStartOpsSendKeysKeepsWarmBoxOnRelaunch(t *testing.T) {
	fe := &partialPasteExecutor{failPaste: 2}
	tm := NewTmuxWithConfig(DefaultConfig())
	tm.exec = fe
	ops := newTmuxStartOps(tm, "", 0, runtime.Config{}, false)

	err := ops.sendKeys("gc-test-partial-relaunch", largeCopilotPrompt())
	if !errors.Is(err, errPartialPasteDelivery) {
		t.Fatalf("sendKeys() = %v, want errPartialPasteDelivery surfaced to the caller", err)
	}
	if got := fe.killCount(); got != 0 {
		t.Fatalf("relaunch issued %d kill(s); the warm box must survive a failed startup prompt", got)
	}
}

func TestDoStartSession_WarnsWhenTrustDialogLeftUnconfirmed(t *testing.T) {
	var warnings bytes.Buffer
	old := startupDialogWarningOut
	startupDialogWarningOut = &warnings
	t.Cleanup(func() { startupDialogWarningOut = old })

	ops := &fakeStartOps{
		hasSessionResult:        true,
		acceptStartupDialogsErr: fmt.Errorf("workspace trust dialog: %w", runtime.ErrWorkspaceTrustUnconfirmed),
	}
	cfg := runtime.Config{Command: "claude", ReadyPromptPrefix: "> ", ProcessNames: []string{"claude"}}

	if err := doStartSession(context.Background(), ops, "gc-city-mayor", cfg, DefaultConfig().SetupTimeout); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Both passes fail; only the final (post-readiness) pass reports it.
	if got := strings.Count(warnings.String(), "never reached the trust option"); got != 1 {
		t.Fatalf("warnings = %q, want exactly one unconfirmed-trust warning", warnings.String())
	}
	if !strings.Contains(warnings.String(), `"gc-city-mayor"`) {
		t.Fatalf("warning %q does not name the session", warnings.String())
	}
}

// expiringCtx is a context whose deadline passes exactly when expire is
// called, so a test can end it inside a chosen startup step without racing a
// timer.
type expiringCtx struct {
	context.Context
	done chan struct{}
	once sync.Once
}

func newExpiringCtx() *expiringCtx {
	return &expiringCtx{Context: context.Background(), done: make(chan struct{})}
}

func (c *expiringCtx) expire() { c.once.Do(func() { close(c.done) }) }

func (c *expiringCtx) Done() <-chan struct{} { return c.done }

func (c *expiringCtx) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// stageDeadlineConfig enables every startup step that can observe an expired
// context.
func stageDeadlineConfig() runtime.Config {
	return runtime.Config{
		WorkDir:                "/proj",
		Command:                "agent-cli",
		ProcessNames:           []string{"agent-cli"},
		ReadyPromptPrefix:      "> ",
		ReadyDelayMs:           5000,
		EmitsPermissionWarning: true,
		PreStart:               []string{"prep"},
		SessionSetup:           []string{"setup"},
		Nudge:                  "hello",
		SessionLive:            []string{"live"},
	}
}

// stageDeadlineCase arms ops (and the context) so the deadline passes in one
// startup step, and names the error that step must return.
type stageDeadlineCase struct {
	name string
	arm  func(ops *fakeStartOps, expire func())
	// want is the full error text; empty means the start succeeds.
	want string
}

// expireOnCall returns a hook that expires the context on its nth call.
func expireOnCall(n int, expire func()) func() {
	calls := 0
	return func() {
		calls++
		if calls == n {
			expire()
		}
	}
}

func expireOnSetupCommand(cmd string, expire func()) func(string) {
	return func(got string) {
		if got == cmd {
			expire()
		}
	}
}

func runStageDeadlineCases(t *testing.T, start func(ctx context.Context, ops startOps) error, cases []stageDeadlineCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newExpiringCtx()
			ops := &fakeStartOps{}
			tc.arm(ops, ctx.expire)
			err := start(ctx, ops)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("err = nil, want %q", tc.want)
			}
			if err.Error() != tc.want {
				t.Errorf("err = %q, want %q", err.Error(), tc.want)
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("errors.Is(%v, context.DeadlineExceeded) = false", err)
			}
		})
	}
}

// TestDoStartSession_DeadlineErrorNamesStage pins that a start whose context
// expires names the step that was running, so a deadline_exceeded start
// failure says where the time went. Readiness and the post-readiness dialog
// pass still succeed while the session is alive.
func TestDoStartSession_DeadlineErrorNamesStage(t *testing.T) {
	const deadline = ": context deadline exceeded"
	runStageDeadlineCases(t, func(ctx context.Context, ops startOps) error {
		return doStartSession(ctx, ops, "s", stageDeadlineConfig(), DefaultConfig().SetupTimeout)
	}, []stageDeadlineCase{
		{
			name: "entry",
			arm:  func(_ *fakeStartOps, expire func()) { expire() },
			want: `tmux start for "s"` + deadline,
		},
		{
			name: "pre_start",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.runSetupCommandHook = expireOnSetupCommand("prep", expire)
			},
			want: "running pre_start" + deadline,
		},
		{
			name: "session creation",
			arm:  func(ops *fakeStartOps, expire func()) { ops.createSessionHook = expire },
			want: "creating session" + deadline,
		},
		{
			name: "agent command wait",
			arm:  func(ops *fakeStartOps, expire func()) { ops.waitCommandHook = expire },
			want: "waiting for agent command" + deadline,
		},
		{
			name: "startup dialogs",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.acceptStartupDialogsHook = expireOnCall(1, expire)
			},
			want: "accepting startup dialogs" + deadline,
		},
		{
			name: "readiness with session gone",
			arm:  func(ops *fakeStartOps, expire func()) { ops.waitReadyHook = expire },
			want: "waiting for readiness" + deadline,
		},
		{
			name: "readiness with session alive",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.hasSessionResult = true
				ops.waitReadyHook = expire
			},
		},
		{
			name: "post-readiness dialogs with session gone",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.acceptStartupDialogsHook = expireOnCall(2, expire)
			},
			want: "accepting startup dialogs after readiness" + deadline,
		},
		{
			name: "post-readiness dialogs with session alive",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.hasSessionResult = true
				ops.acceptStartupDialogsHook = expireOnCall(2, expire)
			},
		},
		{
			name: "session verification",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.hasSessionResult = true
				ops.hasSessionHook = expire
			},
			want: "verifying session" + deadline,
		},
		{
			name: "session_setup",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.hasSessionResult = true
				ops.runSetupCommandHook = expireOnSetupCommand("setup", expire)
			},
			want: "running session_setup" + deadline,
		},
		{
			name: "startup nudge with session gone",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.hasSessionResult = true
				ops.sendKeysHook = func() {
					expire()
					ops.hasSessionResult = false
				}
			},
			want: "sending startup nudge" + deadline,
		},
		{
			name: "startup nudge with session alive",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.hasSessionResult = true
				ops.sendKeysHook = expire
			},
		},
	})
}

// TestDoRelaunchSession_DeadlineErrorNamesStage is the relaunch twin of
// TestDoStartSession_DeadlineErrorNamesStage: the relaunch-only steps carry
// the relaunch prefix, and the shared launch tail names its own steps.
func TestDoRelaunchSession_DeadlineErrorNamesStage(t *testing.T) {
	const deadline = ": context deadline exceeded"
	runStageDeadlineCases(t, func(ctx context.Context, ops startOps) error {
		return doRelaunchSession(ctx, ops, "s", stageDeadlineConfig(), DefaultConfig().SetupTimeout)
	}, []stageDeadlineCase{
		{
			name: "entry",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.hasSessionResult = true
				expire()
			},
			want: `relaunch for "s"` + deadline,
		},
		{
			name: "pre_start",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.hasSessionResult = true
				ops.runSetupCommandHook = expireOnSetupCommand("prep", expire)
			},
			want: "relaunch: running pre_start" + deadline,
		},
		{
			name: "agent respawn",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.hasSessionResult = true
				ops.respawnHook = expire
			},
			want: `relaunch: respawning agent in session "s"` + deadline,
		},
		{
			name: "agent command wait",
			arm: func(ops *fakeStartOps, expire func()) {
				ops.hasSessionResult = true
				ops.waitCommandHook = expire
			},
			want: "waiting for agent command" + deadline,
		},
	})
}
