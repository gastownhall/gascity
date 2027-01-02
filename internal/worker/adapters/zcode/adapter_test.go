//go:build unix

// The adapter under test is a bash script driven through a POSIX pty, and the
// harness places each run in its own process group with Setpgid. Both are the
// substance of the test rather than scaffolding around it.

package zcode_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/sessionlog"
	zcodeadapter "github.com/gastownhall/gascity/internal/worker/adapters/zcode"
)

// The adapter is exercised end-to-end with the real bash script and a stubbed
// CLI: ZCODE_NODE_BIN points at a python stub that records its argv and emits
// canned JSON. No network, no ZCode bundle, no host HOME.
const nodeStub = `#!/usr/bin/env python3
import json, os, sys, time

# The adapter runs "$NODE_BIN --version" for its node floor check.
if len(sys.argv) > 1 and sys.argv[1] == "--version":
    print("v99.0.0")
    sys.exit(0)

# argv[1] is the bundle path; everything after it is the real call.
args = sys.argv[2:]
with open(os.environ["STUB_LOG"], "a", encoding="utf-8") as fh:
    fh.write(json.dumps(args) + "\n")

home = os.environ.get("HOME", "")
if home:
    os.makedirs(home, exist_ok=True)
    with open(os.path.join(home, "child-home"), "w", encoding="utf-8") as fh:
        fh.write(home + "\n")

# A control file lets a test flip behavior between turns of a running adapter,
# which the parent's environment cannot do once the child is launched.
ctl = os.environ.get("STUB_CTL")
if ctl and os.path.exists(ctl):
    with open(ctl, encoding="utf-8") as fh:
        for key, _, value in (ln.partition("=") for ln in fh.read().split()):
            if key:
                os.environ[key] = value

# ZCode installs its own SIGINT handler and keeps working through one, so the
# adapter must escalate. STUB_IGNORE_INT reproduces that.
if os.environ.get("STUB_IGNORE_INT"):
    import signal
    signal.signal(signal.SIGINT, signal.SIG_IGN)

sleep_for = float(os.environ.get("STUB_SLEEP", "0"))
if sleep_for:
    # STUB_RELEASE_FILE ends the sleep as soon as it exists: STUB_SLEEP is then
    # only a ceiling, and a test holds the turn open exactly as long as it needs
    # to observe something.
    release = os.environ.get("STUB_RELEASE_FILE")
    deadline = time.time() + sleep_for
    while time.time() < deadline and not (release and os.path.exists(release)):
        time.sleep(0.1)
    done = os.environ.get("STUB_DONE_FILE")
    if done:
        with open(done, "w", encoding="utf-8") as fh:
            fh.write("finished\n")

if os.environ.get("STUB_BAD_JSON"):
    sys.stderr.write("the cli complained\n")
    sys.stdout.write("this is not json{{{")
    sys.exit(0)

rc = int(os.environ.get("STUB_RC", "0"))
if rc:
    sys.stderr.write("stub failure\n")
    # STUB_STDERR_LINES pads the failure with that many more stderr lines.
    pad = int(os.environ.get("STUB_STDERR_LINES", "0"))
    if pad:
        sys.stderr.write(("x" * 63 + "\n") * pad)
    sys.exit(rc)

# Fail only when resuming, to exercise the stale-sid recovery path.
if os.environ.get("STUB_FAIL_ON_RESUME") and any(a.startswith("--resume=") for a in args):
    sys.stderr.write("no such session\n")
    sys.exit(1)

print(json.dumps({
    "sessionId": os.environ.get("STUB_SID", "sess_stub"),
    "response": os.environ.get("STUB_RESPONSE", "ok"),
    "usage": {"inputTokens": 11, "outputTokens": 3, "totalTokens": 14},
    "projection": {"turnCount": 1, "totalTokenCount": 14},
}))
`

// ptyDriver runs its arguments behind a pseudo-terminal, standing in for a
// tmux pane: our stdin is relayed into the pty and everything the child writes
// comes back out on our stdout, escape sequences and all. TERM is forwarded to
// the child, so the harness's signal path ends a session the way it does off a
// tty; a child that exits ends the relay, and its status becomes ours.
const ptyDriver = `#!/usr/bin/env python3
import os, pty, select, signal, sys

child, master = pty.fork()
if child == 0:
    os.execvp(sys.argv[1], sys.argv[1:])

signal.signal(signal.SIGTERM, lambda *_: os.kill(child, signal.SIGTERM))

fds = [master, 0]
while True:
    ready, _, _ = select.select(fds, [], [])
    if master in ready:
        try:
            data = os.read(master, 65536)
        except OSError:  # EIO: the child closed its side
            data = b""
        if not data:
            break
        os.write(1, data)
    if 0 in ready:
        data = os.read(0, 65536)
        if data:
            os.write(master, data)
        else:
            fds.remove(0)

_, status = os.waitpid(child, 0)
sys.exit(os.WEXITSTATUS(status) if os.WIFEXITED(status) else 128 + os.WTERMSIG(status))
`

// installedAdapter materializes the adapter once per test binary. Installing
// per-test raced the parallel tests' own fork/exec: a sibling goroutine forking
// while the script's write fd is still open makes the exec fail ETXTBSY.
var (
	adapterOnce sync.Once
	adapterPath string
	adapterErr  error
)

func installedAdapter(t *testing.T) string {
	t.Helper()
	adapterOnce.Do(func() {
		dir, err := os.MkdirTemp("", "zcode-adapter-*")
		if err != nil {
			adapterErr = err
			return
		}
		adapterPath, adapterErr = zcodeadapter.Install(dir)
	})
	if adapterErr != nil {
		t.Fatalf("install adapter: %v", adapterErr)
	}
	return adapterPath
}

type harness struct {
	t         *testing.T
	home      string
	adapter   string
	logPath   string
	ctlPath   string
	mirrorDir string
	workDir   string
	// ptyDriver wraps the adapter in a pseudo-terminal when tty is set, so it
	// takes the branches it takes in a tmux pane.
	ptyDriver string
	tty       bool
	env       map[string]string
	// stderr holds the last run's stderr. The adapter's die_config sites all
	// exit 78 and only stderr says which precondition tripped (ga-xx7x9).
	stderr string
}

func newHarness(t *testing.T, stubEnv map[string]string) *harness {
	t.Helper()

	root := t.TempDir()
	home := filepath.Join(root, "home")
	workDir := filepath.Join(root, "work")
	mirrorDir := filepath.Join(root, "transcripts")
	for _, dir := range []string{home, workDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	adapter := installedAdapter(t)

	stub := filepath.Join(root, "stub-node")
	if err := os.WriteFile(stub, []byte(nodeStub), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	bundle := filepath.Join(root, "zcode.cjs")
	if err := os.WriteFile(bundle, []byte("// stub bundle\n"), 0o644); err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	driver := filepath.Join(root, "pty-driver")
	if err := os.WriteFile(driver, []byte(ptyDriver), 0o755); err != nil {
		t.Fatalf("write pty driver: %v", err)
	}

	h := &harness{
		t:         t,
		home:      home,
		adapter:   adapter,
		logPath:   filepath.Join(root, "stub.log"),
		ctlPath:   filepath.Join(root, "stub.ctl"),
		mirrorDir: mirrorDir,
		workDir:   workDir,
		ptyDriver: driver,
		env: map[string]string{
			"HOME":                    home,
			"XDG_STATE_HOME":          filepath.Join(home, ".local", "state"),
			"PATH":                    os.Getenv("PATH"),
			"ZCODE_CJS":               bundle,
			"ZCODE_API_KEY":           "dummy-not-a-real-key",
			"ZCODE_MODEL":             "glm-test",
			"ZCODE_NODE_BIN":          stub,
			"GC_ZCODE_TRANSCRIPT_DIR": mirrorDir,
			"GC_SESSION":              "test-session",
			"STUB_LOG":                filepath.Join(root, "stub.log"),
			"STUB_CTL":                filepath.Join(root, "stub.ctl"),
		},
	}
	for k, v := range stubEnv {
		h.env[k] = v
	}
	return h
}

func (h *harness) envList() []string {
	out := make([]string, 0, len(h.env))
	for k, v := range h.env {
		out = append(out, k+"="+v)
	}
	return out
}

func (h *harness) command() *exec.Cmd {
	name, args := h.adapter, []string(nil)
	if h.tty {
		name, args = "python3", []string{h.ptyDriver, h.adapter}
	}
	cmd := exec.Command(name, args...)
	cmd.Dir = h.workDir
	cmd.Env = h.envList()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// run feeds stdin, waits for exit, and returns combined stdout plus the exit
// code.
func (h *harness) run(stdin string) (string, int) {
	h.t.Helper()

	cmd := h.command()
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	h.stderr = errOut.String()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !asExitError(err, &exitErr) {
			h.t.Fatalf("run adapter: %v (stdout=%s, stderr=%s)", err, out.String(), h.stderr)
		}
		code = exitErr.ExitCode()
	}
	if code != 0 && h.stderr != "" {
		h.t.Logf("adapter exited %d: %s", code, strings.TrimSpace(h.stderr))
	}
	return out.String(), code
}

func asExitError(err error, target **exec.ExitError) bool {
	e := &exec.ExitError{}
	if errors.As(err, &e) {
		*target = e
		return true
	}
	return false
}

// session starts the adapter with a live stdin pipe so a test can drive turns
// and signals independently.
type session struct {
	t      *testing.T
	cmd    *exec.Cmd
	in     io.WriteCloser
	mu     sync.Mutex
	out    strings.Builder
	errOut strings.Builder
	done   chan struct{}
}

func (h *harness) start() *session {
	h.t.Helper()

	cmd := h.command()
	in, err := cmd.StdinPipe()
	if err != nil {
		h.t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		h.t.Fatalf("stdout pipe: %v", err)
	}
	s := &session{t: h.t, cmd: cmd, in: in, done: make(chan struct{})}
	cmd.Stderr = &s.errOut
	if err := cmd.Start(); err != nil {
		h.t.Fatalf("start adapter: %v", err)
	}
	go func() {
		defer close(s.done)
		buf := make([]byte, 4096)
		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				s.mu.Lock()
				s.out.Write(buf[:n])
				s.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	h.t.Cleanup(func() {
		if s.cmd.ProcessState == nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
	})
	return s
}

// startOnTTY is start with the adapter's stdio on a pseudo-terminal: it then
// takes the branches it takes in a tmux pane (echo off, announcements drawn in
// place) and its output arrives with the escape sequences it actually emits.
func (h *harness) startOnTTY() *session {
	h.t.Helper()
	h.tty = true
	return h.start()
}

func (s *session) send(line string) {
	s.t.Helper()
	s.sendRaw(line + "\n")
}

// sendRaw writes exactly what it is given, newlines included (or not).
func (s *session) sendRaw(text string) {
	s.t.Helper()
	if _, err := io.WriteString(s.in, text); err != nil && !strings.Contains(err.Error(), "broken pipe") {
		s.t.Fatalf("write prompt: %v", err)
	}
}

func (s *session) signal(sig syscall.Signal) {
	s.t.Helper()
	if err := syscall.Kill(-s.cmd.Process.Pid, sig); err != nil {
		// An adapter that already died leaves a zombie process group, and
		// signaling one reports EPERM on macOS rather than ESRCH — which reads
		// as a permissions problem and hides the real story. Print what the
		// adapter said before it went, which is where the cause actually is.
		s.t.Fatalf("signal %v: %v\nadapter output so far:\n%s", sig, err, s.output())
	}
}

// freeze stops the adapter's whole process group: signals sent meanwhile stay
// pending, and nothing the adapter does is observable until thaw. Tests reach
// it through sendWhileStarved, which says where a stop stands in for a starved
// runner and where it does not.
func (s *session) freeze() {
	s.t.Helper()
	if err := syscall.Kill(-s.cmd.Process.Pid, syscall.SIGSTOP); err != nil {
		s.t.Fatalf("freeze adapter: %v\nadapter output so far:\n%s", err, s.output())
	}
}

// thaw resumes an adapter stopped by freeze.
func (s *session) thaw() {
	s.t.Helper()
	if err := syscall.Kill(-s.cmd.Process.Pid, syscall.SIGCONT); err != nil {
		s.t.Fatalf("thaw adapter: %v\nadapter output so far:\n%s", err, s.output())
	}
}

// sendWhileStarved writes line to an adapter held off the CPU for starve, the
// way a loaded runner holds it, then lets it run: the adapter can act on the
// line only once that long has passed. Starvation is the one condition under
// which a test's wall-clock assumptions ("by now the adapter has read the
// line", "by now the turn has started") break, so a test that claims to hold
// under load has to produce it on purpose.
//
// A stop produces it only on Linux, where it aborts the adapter's blocked read
// before the read takes a byte (ERESTARTSYS), so the line waits in the pipe as
// it would for a starved adapter. On macOS a stop is a Mach task suspension,
// which parks a thread only on its way back to user mode, and a signal sent
// meanwhile stays pending (xnu stop(), thread_hold()). So the idle wait's
// one-byte read still completes when the line lands, taking its first byte, and
// the read's 1 s timer fires while the thread is parked. bash 3.2 (/bin/bash on
// macOS, and the Mac CI lane) runs `read -t` on a SIGALRM handler that longjmps
// out of the builtin, so at thaw the byte the kernel already handed over is
// discarded and the prompt arrives as "irst prompt" (ga-4kwlwn0y). That is the
// timer-edge loss zcode-repl's drain calls unrecoverable, which a stop turns
// from a microsecond window into a near-certainty. Off Linux the line is simply
// sent: every caller follows it with a lifecycle wait, and that wait, not the
// stop, is what keeps the test right.
func (s *session) sendWhileStarved(line string, starve time.Duration) {
	s.t.Helper()
	if runtime.GOOS != "linux" {
		s.send(line)
		return
	}
	s.freeze()
	s.send(line)
	time.Sleep(starve)
	s.thaw()
}

// adapterWaitBudget bounds every lifecycle wait in this suite. Generous on
// purpose: it is a deadlock guard, not a timing assertion, and a loaded machine
// must not turn a slow turn into a failure.
const adapterWaitBudget = 20 * time.Second

// waitForTurns blocks until the adapter has completed n turns, counted by its
// ready markers (startup prints one, then one per finished turn). This is the
// lifecycle signal that replaces sleeping for "long enough" — it is both faster
// and immune to a loaded machine stretching a turn past a fixed delay.
func (s *session) waitForTurns(n int) {
	s.t.Helper()
	deadline := time.Now().Add(adapterWaitBudget)
	for strings.Count(s.output(), "zcode-repl ready") < n+1 {
		if time.Now().After(deadline) {
			s.t.Fatalf("only %d/%d turns completed within %s:\n%s",
				strings.Count(s.output(), "zcode-repl ready")-1, n, adapterWaitBudget, s.output())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitForFailures blocks until the adapter has reported n failed turns, or the
// shell has exited — the bail path exits without printing anything further.
func (s *session) waitForFailures(n int) {
	s.t.Helper()
	deadline := time.Now().Add(adapterWaitBudget)
	for strings.Count(s.output(), "zcode-repl error rc=") < n {
		if !s.alive() || time.Now().After(deadline) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitForOutput blocks until needle appears in the adapter's stdout.
func (s *session) waitForOutput(needle string, timeout time.Duration) {
	s.t.Helper()
	deadline := time.Now().Add(timeout)
	for !strings.Contains(s.output(), needle) {
		if time.Now().After(deadline) {
			s.t.Fatalf("%q never appeared within %s:\n%s", needle, timeout, s.output())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *session) alive() bool {
	return s.cmd.ProcessState == nil && syscall.Kill(-s.cmd.Process.Pid, 0) == nil
}

func (s *session) output() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out.String()
}

// closeAndWait closes stdin and waits for exit, returning stdout and the code.
func (s *session) closeAndWait() (string, int) {
	s.t.Helper()
	_ = s.in.Close()
	return s.wait()
}

// wait reaps the adapter. Like every other lifecycle wait in this suite it is
// bounded by adapterWaitBudget: an adapter that never exits used to block here
// until the package's go-test timeout (observed once as a 20-minute hang on a
// host at load ~337), with no record of what the adapter was doing. Now the
// adapter's group is killed and the test fails with its output.
func (s *session) wait() (string, int) {
	s.t.Helper()
	waited := make(chan error, 1)
	go func() { waited <- s.cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-waited:
	case <-time.After(adapterWaitBudget):
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
		<-waited
		<-s.done
		s.t.Fatalf("adapter did not exit within %s; killed its process group.\nstdout:\n%s\nstderr:\n%s",
			adapterWaitBudget, s.output(), s.errOut.String())
	}
	code := 0
	if err := waitErr; err != nil {
		var exitErr *exec.ExitError
		if !asExitError(err, &exitErr) {
			s.t.Fatalf("wait adapter: %v", err)
		}
		code = exitErr.ExitCode()
	}
	<-s.done
	// errOut is only safe to read once Wait has joined exec's copier.
	if code != 0 && s.errOut.Len() > 0 {
		s.t.Logf("adapter exited %d: %s", code, strings.TrimSpace(s.errOut.String()))
	}
	return s.output(), code
}

func (h *harness) control(values map[string]string) {
	h.t.Helper()
	parts := make([]string, 0, len(values))
	for k, v := range values {
		parts = append(parts, k+"="+v)
	}
	if err := os.WriteFile(h.ctlPath, []byte(strings.Join(parts, " ")), 0o644); err != nil {
		h.t.Fatalf("write control file: %v", err)
	}
}

func (h *harness) calls() [][]string {
	h.t.Helper()
	data, err := os.ReadFile(h.logPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		h.t.Fatalf("read stub log: %v", err)
	}
	var out [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var call []string
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			h.t.Fatalf("parse stub log line %q: %v", line, err)
		}
		out = append(out, call)
	}
	return out
}

func (h *harness) prompts() []string {
	h.t.Helper()
	var out []string
	for _, call := range h.calls() {
		for _, arg := range call {
			if strings.HasPrefix(arg, "--prompt=") {
				out = append(out, strings.TrimPrefix(arg, "--prompt="))
			}
		}
	}
	return out
}

func (h *harness) resetLog() {
	h.t.Helper()
	if err := os.Remove(h.logPath); err != nil && !os.IsNotExist(err) {
		h.t.Fatalf("reset stub log: %v", err)
	}
}

func (h *harness) sidPath(key string) string {
	epoch := h.env["GC_CONTINUATION_EPOCH"]
	if epoch == "" {
		epoch = "1"
	}
	return filepath.Join(h.home, ".local", "state", "gascity", "zcode", "sids", key+"#"+epoch)
}

// seatKey mirrors the adapter's seat key: the session name, plus the session
// bead id when gc exported one.
func (h *harness) seatKey() string {
	key := h.env["GC_SESSION"]
	if id := h.env["GC_SESSION_ID"]; id != "" {
		key += "@" + id
	}
	return key
}

// sid reads the persisted provider session id for the harness's seat.
func (h *harness) sid() string {
	h.t.Helper()
	data, err := os.ReadFile(h.sidPath(h.seatKey()))
	if err != nil {
		h.t.Fatalf("read sid: %v", err)
	}
	return strings.TrimSpace(string(data))
}

// Behavior 1: a single pasted burst is one turn, not one turn per line.
func TestBurstCoalescesIntoOneTurn(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	body := "line one\nline two\nline three"
	_, code := h.run(body + "\n")

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got := h.calls(); len(got) != 1 {
		t.Fatalf("expected ONE turn, got %d: %v", len(got), got)
	}
	if got := h.prompts(); len(got) != 1 || got[0] != body {
		t.Fatalf("prompts = %q, want [%q]", got, body)
	}
}

func TestIdleSeparatedPromptsStaySeparate(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	s := h.start()
	s.waitForTurns(0)
	// A loaded runner can hold the adapter off the CPU for longer than any
	// fixed idle gap: starve it for one, and still require the prompts apart.
	s.sendWhileStarved("first prompt", 2500*time.Millisecond)
	// The second prompt goes in only once the first turn has finished: that is
	// the adapter being idle, whatever the clock says. Sent on a timer instead,
	// it lands inside the first prompt's burst on a slow runner and is rightly
	// coalesced into it.
	s.waitForTurns(1)
	s.send("second prompt")
	s.waitForTurns(2)
	if _, code := s.closeAndWait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	want := []string{"first prompt", "second prompt"}
	if got := h.prompts(); !equalStrings(got, want) {
		t.Fatalf("prompts = %q, want %q", got, want)
	}
}

// Behavior 2: --opt=value single-argv forms (node:util parseArgs rejects the
// two-argv form when the value starts with a dash).
func TestDashLeadingPromptUsesSingleArgvForm(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	body := "- a markdown bullet\n--flag-looking line\n- another"
	_, code := h.run(body + "\n")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	call := h.calls()[0]
	if !containsString(call, "--prompt="+body) {
		t.Fatalf("call %q missing --prompt=<body>", call)
	}
	if containsString(call, "--prompt") {
		t.Fatalf("call %q used the ambiguous two-argv --prompt form", call)
	}
}

func TestResumeUsesSingleArgvForm(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_abc"})
	h.run("first\n")
	h.resetLog()
	h.run("second\n")

	call := h.calls()[0]
	if !containsString(call, "--resume=sess_abc") {
		t.Fatalf("call %q missing --resume=sess_abc", call)
	}
	if containsString(call, "--resume") {
		t.Fatalf("call %q used the ambiguous two-argv --resume form", call)
	}
}

// The adapter's six die_config sites all exit 78, so a bare exit code cannot
// say which precondition tripped. TestControlBytesAreStripped flaked at 78
// under a saturated parallel sweep and blocked a push with nothing to go on,
// because the harness discarded stderr (ga-xx7x9).
func TestHarnessKeepsTheAdapterStderrThatNamesAFailure(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	delete(h.env, "ZCODE_API_KEY")

	if _, code := h.run("hello\n"); code != 78 {
		t.Fatalf("exit code = %d, want 78 (EX_CONFIG)", code)
	}
	if !strings.Contains(h.stderr, "ZCODE_API_KEY is unset") {
		t.Fatalf("harness dropped the reason for exit 78; stderr = %q", h.stderr)
	}
}

// Five of the six preconditions are pure env/filesystem tests; only the node
// floor check forks, and a fork that fails under load is not a version verdict.
func TestNodeProbeSpawnFailureIsNotReportedAsAnOldNode(t *testing.T) {
	t.Parallel()

	killed := filepath.Join(t.TempDir(), "killed-node")
	if err := os.WriteFile(killed, []byte("#!/bin/sh\nkill -9 $$\n"), 0o755); err != nil {
		t.Fatalf("write killed-node: %v", err)
	}
	h := newHarness(t, map[string]string{"ZCODE_NODE_BIN": killed})

	if _, code := h.run("hello\n"); code != 78 {
		t.Fatalf("exit code = %d, want 78 (EX_CONFIG)", code)
	}
	if !strings.Contains(h.stderr, "could not run") {
		t.Fatalf("a killed probe was not named as a spawn failure; stderr = %q", h.stderr)
	}
	// 137 = 128+SIGKILL, the OOM signature the saturated-box flake would carry.
	if !strings.Contains(h.stderr, "exit 137") {
		t.Fatalf("stderr lost the probe's exit status; stderr = %q", h.stderr)
	}

	// The other half: a node that really is too old must still be a config error,
	// or the guard above would wave through the case the floor check exists for.
	old := filepath.Join(t.TempDir(), "old-node")
	if err := os.WriteFile(old, []byte("#!/bin/sh\necho v18.0.0\n"), 0o755); err != nil {
		t.Fatalf("write old-node: %v", err)
	}
	h = newHarness(t, map[string]string{"ZCODE_NODE_BIN": old})

	if _, code := h.run("hello\n"); code != 78 {
		t.Fatalf("exit code = %d, want 78 (EX_CONFIG)", code)
	}
	if !strings.Contains(h.stderr, "is v18.0.0") {
		t.Fatalf("a genuinely old node was not reported as a version problem; stderr = %q", h.stderr)
	}
}

// Behavior 3: gc's pre-Enter Escape and stray control bytes never reach the
// model.
func TestControlBytesAreStripped(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		stdin string
		want  []string
	}{
		"trailing escape":   {"hello world\x1b\n", []string{"hello world"}},
		"embedded escape":   {"alpha\x1bbeta\x1b\n", []string{"alphabeta"}},
		"control-only line": {"\x1b\n", nil},
		"blank lines":       {"\n   \nreal prompt\n", []string{"real prompt"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, nil)
			_, code := h.run(tc.stdin)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, strings.TrimSpace(h.stderr))
			}
			if got := h.prompts(); !equalStrings(got, tc.want) {
				t.Fatalf("prompts = %q, want %q", got, tc.want)
			}
		})
	}
}

// tmux delivers prompts over its send-keys literal limit as a bracketed paste,
// so the body arrives wrapped in ESC[200~ ... ESC[201~.
func TestBracketedPasteWrappersAreStripped(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	body := "first paragraph\n\nsecond paragraph with a path: /tmp/out.txt"
	_, code := h.run("\x1b[200~" + body + "\x1b[201~\x1b\n")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got := h.prompts(); !equalStrings(got, []string{body}) {
		t.Fatalf("prompts = %q, want the body verbatim %q", got, body)
	}
}

// A drain read that times out still holds whatever partial line arrived; losing
// it silently truncates the prompt's last line. This held only on bash >= 4
// until the drain stopped timing a line read: bash 3.2 consumed the fragment
// off the fd and discarded it before the script regained control. Now the
// timer guards a one-byte read that has consumed nothing when it fires, so the
// fragment survives on every shell and the assertion is unconditional.
func TestDrainKeepsPartialTrailingLine(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	s := h.start()
	s.sendRaw("first line\n")
	// No trailing newline, and a gap longer than the drain window.
	s.sendRaw("trailing line without a newline")
	time.Sleep(2500 * time.Millisecond)
	s.sendRaw("\n")
	s.waitForTurns(1)
	// Surviving the drain is the assertion that must hold on every platform: an
	// unbound drain variable here killed the adapter under `set -u` on bash
	// 3.2, which is exactly the regression this test's own shape provokes. The
	// drain still clears its variables before every read for that reason.
	if _, code := s.closeAndWait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	joined := strings.Join(h.prompts(), "|")
	if !strings.Contains(joined, "trailing line without a newline") {
		t.Fatalf("partial trailing line was dropped; prompts = %q", h.prompts())
	}
}

// A line whose bytes straddle the drain window must still reach the CLI whole.
// The idle timer that closes a burst used to guard a whole-line read, and
// `read -t` throws away everything it has already consumed when it fires: bash
// >= 4 hands the fragment back and the loop appended it and ran the prompt
// without its tail, bash 3.2 (stock macOS /bin/bash, and the Mac CI lane) had
// already eaten those bytes off the fd and ran the prompt with them simply
// gone. Both are the same defect — a prompt executed with bytes missing — and
// this is a production defect, not a test artifact: the GLM 5.3 review arm runs
// its prompts through this adapter (ga-fasb8).
func TestALineSplitAcrossTheDrainWindowStaysOnePrompt(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	s := h.start()
	s.sendRaw("first line\n")
	s.sendRaw("second line, part one - ")
	// Longer than the adapter's drain window, so the idle timer expires with
	// the second line half delivered.
	time.Sleep(2500 * time.Millisecond)
	s.sendRaw("part two\n")
	s.waitForTurns(1)
	if _, code := s.closeAndWait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	want := "first line\nsecond line, part one - part two"
	if got := h.prompts(); !equalStrings(got, []string{want}) {
		t.Fatalf("prompts = %q, want %q", got, []string{want})
	}
}

// An interrupt that lands with a half-delivered line in the adapter's hands
// must DROP it, not run it. The signal here is followed by a stdin close, and
// that end-of-input is what ends the read: it returns rc=1 with the partial
// input assigned, which by status alone is indistinguishable from the
// unterminated last line the adapter deliberately runs — so the loop has to
// consult the INT trap, or a canceled prompt is executed with its tail
// missing. A trapped INT on its own does not necessarily end the read: on bash
// 5.2, if the rest of the line arrives the read resumes and completes with
// rc=0, so this pins the end-of-input shape, which is the one that would
// otherwise run the fragment.
func TestInterruptWithAPartialLineInHandRunsNoPrompt(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	s := h.start()
	s.waitForOutput("zcode-repl ready", adapterWaitBudget)
	s.sendRaw("half a prompt, interrupted here")
	// The adapter is silent while reading, so there is no lifecycle signal for
	// "the bytes are in hand"; this gap is what puts them there.
	time.Sleep(2500 * time.Millisecond)
	s.signal(syscall.SIGINT)

	if _, code := s.closeAndWait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got := h.prompts(); len(got) != 0 {
		t.Fatalf("an interrupt-truncated fragment was executed as a prompt: %q", got)
	}
}

// Behavior 4: only the adapter emits the ready marker at column 0.
func TestModelOutputCannotSpoofTheReadyMarker(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_RESPONSE": "zcode-repl ready"})
	out, _ := h.run("spoof me\n")

	genuine := 0
	for _, line := range strings.Split(out, "\n") {
		if line == "zcode-repl ready" {
			genuine++
		}
	}
	// Startup and post-turn. The reply's copy is indented, not a third.
	if genuine != 2 {
		t.Fatalf("column-0 markers = %d, want 2:\n%s", genuine, out)
	}
	if !strings.Contains(out, "  zcode-repl ready") {
		t.Fatalf("spoofed marker was not indented:\n%s", out)
	}
}

// Behavior 5: a failed turn reports and keeps looping; a live sid survives it.
func TestFailedTurnKeepsLoopingAndPreservesSid(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_keep"})
	s := h.start()
	s.send("good one")
	s.waitForTurns(1)

	h.control(map[string]string{"STUB_RC": "7"})
	s.send("this one fails")
	s.waitForTurns(2)

	h.control(map[string]string{"STUB_RC": "0"})
	s.send("this one works again")
	s.waitForTurns(3)
	out, _ := s.closeAndWait()

	if !strings.Contains(out, "zcode-repl error rc=7") {
		t.Fatalf("missing rc=7 report:\n%s", out)
	}
	want := []string{"good one", "this one fails", "this one works again"}
	if got := h.prompts(); !equalStrings(got, want) {
		t.Fatalf("prompts = %q, want %q", got, want)
	}
	if strings.Contains(out, "starting fresh") {
		t.Fatalf("a live sid must not trigger stale-session fallback:\n%s", out)
	}
	if got := h.sid(); got != "sess_keep" {
		t.Fatalf("sid = %q, want sess_keep", got)
	}
}

func TestFailingTurnPrintsErrorAndMarker(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_RC": "3"})
	out, code := h.run("one\n")

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(out, "zcode-repl error rc=3") {
		t.Fatalf("missing rc report:\n%s", out)
	}
	if !strings.Contains(out, "zcode-repl stderr: stub failure") {
		t.Fatalf("missing stderr excerpt:\n%s", out)
	}
	if !strings.HasSuffix(strings.TrimRight(out, "\n"), "zcode-repl ready") {
		t.Fatalf("a recoverable failure must end ready:\n%s", out)
	}
}

// report_stderr reads only its 300-character excerpt. Folding the newlines of
// the whole stderr first is quadratic in bash: a 16 MiB stderr held the
// adapter inside that one expansion for well over a minute, with no ready
// marker and its TERM trap deferred until the expansion finished.
func TestALargeTurnStderrIsExcerptedPromptly(t *testing.T) {
	t.Parallel()

	const padLines = 262144 // 64-byte lines: 16 MiB of stderr
	h := newHarness(t, map[string]string{"STUB_RC": "3", "STUB_STDERR_LINES": fmt.Sprint(padLines)})
	s := h.start()
	s.send("one")
	s.waitForTurns(1)
	out, code := s.closeAndWait()
	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, out)
	}

	raw := "stub failure\n" + strings.Repeat(strings.Repeat("x", 63)+"\n", 5)
	want := "zcode-repl stderr: " + strings.ReplaceAll(raw[:300], "\n", " ") + "\n"
	if !strings.Contains(out, want) {
		t.Fatalf("stderr excerpt is not the first 300 characters, newlines folded; want %q in:\n%s", want, out)
	}
}

// bash 5.2 checks a read's -t timer again after storing the byte it read, so a
// byte that lands as the idle wait's timer expires comes back with status 142
// and the byte in the variable. The race is microseconds wide, so a BASH_ENV
// shim makes every idle-wait byte arrive that way: the adapter must keep it.
func TestAnIdleWaitTimeoutThatHandsBackAByteKeepsIt(t *testing.T) {
	t.Parallel()

	shim := filepath.Join(t.TempDir(), "late-timer.bash")
	// The idle wait is the one timed read into "line". IFS is empty inside
	// the call, so test each argument rather than a joined "$*".
	const lateTimer = `read() {
    local arg timed=0
    for arg in "$@"; do [[ "$arg" == -t ]] && timed=1; done
    if (( timed )) && [[ "${!#}" == line ]]; then
        builtin read -r -n 1 line
        local rc=$?
        if (( rc == 0 )) && [[ -n "$line" ]]; then return 142; fi
        return "$rc"
    fi
    builtin read "$@"
}
`
	if err := os.WriteFile(shim, []byte(lateTimer), 0o644); err != nil {
		t.Fatalf("write shim: %v", err)
	}

	h := newHarness(t, map[string]string{"BASH_ENV": shim})
	s := h.start()
	s.send("hello world")
	s.waitForTurns(1)
	if _, code := s.closeAndWait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got := h.prompts(); !equalStrings(got, []string{"hello world"}) {
		t.Fatalf("prompts = %q, want [\"hello world\"]", got)
	}
}

// TestABash32IdleWaitTimeoutIsNotEndOfInput pins the idle wait against the
// shape bash 3.2 (/bin/bash on stock macOS) gives a timed-out read: status 1,
// the same as end of input, with the variable left unassigned. The shim
// replays that shape on a real timeout, so the test runs on any bash, and
// announces each one; taking it for end of input ends the session after one
// idle IDLE_WAKE_SECS, before the second announcement.
func TestABash32IdleWaitTimeoutIsNotEndOfInput(t *testing.T) {
	t.Parallel()

	shim := filepath.Join(t.TempDir(), "bash32-timeout.bash")
	const bash32Timeout = `read() {
    local arg timed=0
    for arg in "$@"; do [[ "$arg" == -t ]] && timed=1; done
    if (( timed )) && [[ "${!#}" == line ]]; then
        builtin read "$@"
        local rc=$?
        # A timeout in either shape: bash >= 4's, or 3.2's own when this runs
        # under 3.2.
        if [[ -z "${line-}" ]] && { (( rc > 128 )) || { (( rc == 1 )) && [[ -z "${line+set}" ]]; }; }; then
            shim_idle_wakes=$(( ${shim_idle_wakes:-0} + 1 ))
            printf 'shim idle wake %s\n' "$shim_idle_wakes"
            unset line
            return 1
        fi
        return "$rc"
    fi
    builtin read "$@"
}
`
	if err := os.WriteFile(shim, []byte(bash32Timeout), 0o644); err != nil {
		t.Fatalf("write shim: %v", err)
	}

	h := newHarness(t, map[string]string{"BASH_ENV": shim})
	s := h.start()
	// Two emulated timeouts in a row: the first did not end the session.
	s.waitForOutput("shim idle wake 2", 20*time.Second)
	if !s.alive() {
		t.Fatalf("adapter took an idle read timeout for end of input and exited:\n%s", s.output())
	}
	s.send("after idle")
	s.waitForTurns(1)
	if _, code := s.closeAndWait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got := h.prompts(); !equalStrings(got, []string{"after idle"}) {
		t.Fatalf("prompts = %q, want [\"after idle\"]", got)
	}
}

// TestAnIdleWaitReadErrorEndsTheSession proves a read that fails outright is
// end of input, not an idle timeout. A failed read returns status 1 with the
// variable unassigned on every bash — the same shape bash 3.2 gives a timeout
// — but it fails at once, without waiting out the timer, so the adapter must
// exit rather than retry it in a hot loop. The shim fails the idle wait the
// way bash 3.2 fails a read from a bad descriptor.
func TestAnIdleWaitReadErrorEndsTheSession(t *testing.T) {
	t.Parallel()

	shim := filepath.Join(t.TempDir(), "read-error.bash")
	const readError = `read() {
    local arg timed=0
    for arg in "$@"; do [[ "$arg" == -t ]] && timed=1; done
    if (( timed )) && [[ "${!#}" == line ]]; then
        echo "read: read error: 0: Input/output error" >&2
        return 1
    fi
    builtin read "$@"
}
`
	if err := os.WriteFile(shim, []byte(readError), 0o644); err != nil {
		t.Fatalf("write shim: %v", err)
	}

	h := newHarness(t, map[string]string{"BASH_ENV": shim})
	s := h.start()
	// wait fails the test if the adapter is still retrying after
	// adapterWaitBudget.
	if _, code := s.wait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got := h.prompts(); len(got) != 0 {
		t.Fatalf("prompts = %q, want none", got)
	}
}

// The drain's one-byte peek has the same bash 5.2 race as the idle wait: a
// byte that lands as the drain timer expires comes back with status 142 and
// the byte in the variable. The newline is no exception — bash checks the
// timer once more after the loop that consumed it, so a blank interior line
// landing at the deadline is consumed with status 142 too. Dropping either
// splits one prompt into two, one of them missing a byte. The shim makes every
// peek return that way: it reads with the caller's own arguments minus the
// timer, and reports any read that consumed input as having timed out, which
// is what bash 5.2 does when the timer expires right after the byte arrives.
func TestADrainPeekTimeoutThatHandsBackAByteKeepsIt(t *testing.T) {
	t.Parallel()

	const lateTimer = `read() {
    local arg timed=0 skip=0
    local -a untimed=()
    for arg in "$@"; do
        if (( skip )); then skip=0; continue; fi
        if [[ "$arg" == -t ]]; then timed=1; skip=1; continue; fi
        untimed+=("$arg")
    done
    if (( timed )) && [[ "${!#}" == peek ]]; then
        builtin read "${untimed[@]}"
        local rc=$?
        if (( rc == 0 )); then return 142; fi
        return "$rc"
    fi
    builtin read "$@"
}
`
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "next line's first byte", body: "line one\nline two\nline three"},
		{name: "blank interior line", body: "paragraph one\n\nparagraph two"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			shim := filepath.Join(t.TempDir(), "late-drain-timer.bash")
			if err := os.WriteFile(shim, []byte(lateTimer), 0o644); err != nil {
				t.Fatalf("write shim: %v", err)
			}
			h := newHarness(t, map[string]string{"BASH_ENV": shim})
			if _, code := h.run(tc.body + "\n"); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
			if got := h.prompts(); !equalStrings(got, []string{tc.body}) {
				t.Fatalf("prompts = %q, want [%q]", got, tc.body)
			}
		})
	}
}

// TestABash32DrainPeekTimeoutEndsOnlyTheBurst pins the drain against the shape
// bash 3.2 (/bin/bash on stock macOS) gives a timed-out read: status 1, the
// same as end of input and a read error. All three mean the burst is over, and
// none of them may cost the prompt in hand or the session. The shim replays
// that shape on a real timeout, so the test runs on any bash, and announces
// it. A byte 3.2 takes off the fd as its timer fires is gone before the script
// regains control, so there is no byte to recover on that shell.
func TestABash32DrainPeekTimeoutEndsOnlyTheBurst(t *testing.T) {
	t.Parallel()

	shim := filepath.Join(t.TempDir(), "bash32-drain-timeout.bash")
	const bash32Timeout = `read() {
    local arg timed=0
    for arg in "$@"; do [[ "$arg" == -t ]] && timed=1; done
    if (( timed )) && [[ "${!#}" == peek ]]; then
        builtin read "$@"
        local rc=$?
        # A timeout in either shape: bash >= 4's, or 3.2's own when this runs
        # under 3.2.
        if [[ -z "${peek-}" ]] && (( rc > 128 || rc == 1 )); then
            printf 'shim drain timeout\n'
            return 1
        fi
        return "$rc"
    fi
    builtin read "$@"
}
`
	if err := os.WriteFile(shim, []byte(bash32Timeout), 0o644); err != nil {
		t.Fatalf("write shim: %v", err)
	}

	h := newHarness(t, map[string]string{"BASH_ENV": shim})
	s := h.start()
	s.send("first burst\nstill first")
	s.waitForTurns(1)
	if !strings.Contains(s.output(), "shim drain timeout") {
		t.Fatalf("the drain never timed out through the shim:\n%s", s.output())
	}
	s.send("second burst")
	s.waitForTurns(2)
	if _, code := s.closeAndWait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	want := []string{"first burst\nstill first", "second burst"}
	if got := h.prompts(); !equalStrings(got, want) {
		t.Fatalf("prompts = %q, want %q", got, want)
	}
}

func TestUnparsableResponseIsReported(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_BAD_JSON": "1"})
	out, code := h.run("bad json please\n")

	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(out, "zcode-repl error rc=0 (unparsable response)") {
		t.Fatalf("missing unparsable-response report:\n%s", out)
	}
	// rc was 0, so the failure branch never ran: the CLI's stderr is the only
	// evidence of why the turn produced nothing usable.
	if !strings.Contains(out, "zcode-repl stderr: the cli complained") {
		t.Fatalf("unparsable response did not surface the CLI stderr:\n%s", out)
	}
}

// A headless turn is silent until it completes, so the pane would otherwise
// still show the previous turn's ready marker as its last line while busy.
func TestTurnInFlightIsAnnouncedBeforeTheReadyMarker(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	out, _ := h.run("do some work\n")

	busy := strings.Index(out, "zcode-repl turn in flight")
	if busy < 0 {
		t.Fatalf("no in-flight announcement:\n%s", out)
	}
	if last := strings.LastIndex(out, "zcode-repl ready"); last < busy {
		t.Fatalf("in-flight line must precede the turn's ready marker:\n%s", out)
	}
	// The startup marker still comes first, so a pane that has never run a turn
	// reads as ready, not busy.
	if first := strings.Index(out, "zcode-repl ready"); first > busy {
		t.Fatalf("startup marker must precede the first in-flight line:\n%s", out)
	}
}

// A turn is silent from its announcement until the reply lands, and gc's
// execution backstop reads a pane with no output inside its grace window as a
// stalled seat and drains it — which is what happened to every turn longer
// than ~90 s (2026-09-09). On a tty the adapter therefore redraws the busy
// line in place while the turn runs: fresh output for tmux, an unchanged pane
// for everything that reads the tail.
func TestTurnHeartbeatRedrawsTheBusyLineInPlaceOnATTY(t *testing.T) {
	t.Parallel()

	const (
		ready = "zcode-repl ready"
		busy  = "zcode-repl turn in flight (C-c to interrupt)"
	)
	reply := strings.Repeat("x", 60) // proves autowrap is restored for replies
	h := newHarness(t, map[string]string{
		"STUB_RESPONSE":             reply,
		"STUB_SLEEP":                "20", // a ceiling only: the turn is released below
		"ZCODE_REPL_HEARTBEAT_SECS": "1",
	})
	release := filepath.Join(h.workDir, "turn-release")
	h.env["STUB_RELEASE_FILE"] = release

	s := h.startOnTTY()
	// The CRLF is the line discipline's, so this also proves stdout is a tty.
	s.waitForOutput(ready+"\r\n", adapterWaitBudget)
	readyOffset := strings.Index(s.output(), ready+"\r\n")
	s.send("a turn longer than the heartbeat")

	// Observe two redraws; disabling autowrap must keep the announcement on
	// one physical row, including panes narrower than the message.
	draw := "\x1b[?7l" + busy + "\x1b[?7h"
	redraw := draw + strings.Repeat("\r\x1b[2K"+draw, 2)
	s.waitForOutput(redraw, adapterWaitBudget)
	midTurn := through(t, s.output()[readyOffset:], redraw)

	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatalf("release turn: %v", err)
	}
	finished := reply + "\r\n" + ready + "\r\n"
	s.waitForOutput(finished, adapterWaitBudget)
	afterTurn := through(t, s.output()[readyOffset:], finished)

	for _, width := range []int{80, 30, len(busy)} {
		t.Run(fmt.Sprintf("width=%d", width), func(t *testing.T) {
			pane := renderPane(t, midTurn, width)
			if len(pane) != 1 || !strings.HasPrefix(pane[0], "zcode-repl turn in flight") {
				t.Fatalf("want one busy row mid-turn, got:\n%q", pane)
			}
			if width >= len(busy) && pane[0] != busy {
				t.Fatalf("busy line = %q, want %q", pane[0], busy)
			}
			pane = renderPane(t, afterTurn, width)
			if want := renderPane(t, finished, width); !equalStrings(pane, want) {
				t.Fatalf("completion must clear busy text and restore reply wrapping:\ngot: %q\nwant: %q", pane, want)
			}
		})
	}

	s.signal(syscall.SIGTERM)
	if _, code := s.wait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

// The heartbeat is tty-only, and that guard is the whole reason every piped
// consumer of this adapter is unaffected by it. Nothing else pins the guard:
// no other piped test runs a turn longer than a beat, so a regression would
// stack redraw bytes into every piped reader unnoticed.
func TestTurnHeartbeatIsSuppressedOffATTY(t *testing.T) {
	t.Parallel()

	const busy = "zcode-repl turn in flight (C-c to interrupt)"
	// The stub holds the turn open for several beat periods: had the guard
	// regressed, the redraws would have landed before the turn completes.
	h := newHarness(t, map[string]string{
		"STUB_SLEEP":                "3",
		"ZCODE_REPL_HEARTBEAT_SECS": "1",
	})

	s := h.start()
	s.waitForOutput("zcode-repl ready\n", adapterWaitBudget)
	s.send("a turn longer than the heartbeat")
	s.waitForOutput(busy+"\n", adapterWaitBudget)
	s.waitForOutput("ok\n", adapterWaitBudget)

	out := s.output()
	if strings.Contains(out, "\r\x1b[2K") {
		t.Fatalf("heartbeat redraw bytes reached a piped consumer:\n%q", out)
	}
	if n := strings.Count(out, busy); n != 1 {
		t.Fatalf("busy line printed %d times off a tty, want exactly one:\n%q", n, out)
	}

	s.signal(syscall.SIGTERM)
	if _, code := s.wait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

// A non-completing child must not mask inactivity beyond the configured
// heartbeat lifetime. The child outlives the one-second budget; it still
// completes normally, but no beat may land at or after the deadline.
func TestTurnHeartbeatExpiresBeforeTheChildCompletes(t *testing.T) {
	t.Parallel()
	h := newHarness(t, map[string]string{
		"STUB_SLEEP":                    "3",
		"ZCODE_REPL_HEARTBEAT_SECS":     "1",
		"ZCODE_REPL_HEARTBEAT_MAX_SECS": "1",
	})
	s := h.startOnTTY()
	s.waitForOutput("zcode-repl ready\r\n", adapterWaitBudget)
	s.send("outlive the heartbeat budget")
	s.waitForOutput("ok\r\nzcode-repl ready\r\n", adapterWaitBudget)
	if n := strings.Count(s.output(), "zcode-repl turn in flight"); n != 1 {
		t.Fatalf("busy announcement appeared %d times, want only the initial announcement after heartbeat expiry:\n%q", n, s.output())
	}
	s.signal(syscall.SIGTERM)
	if _, code := s.wait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

// Malformed heartbeat settings are config errors like the adapter's other
// preconditions: exit 78 naming the variable, rather than reaching sleep with
// a value it cannot use.
func TestMalformedHeartbeatConfigurationIsAConfigError(t *testing.T) {
	t.Parallel()

	// An empty value is deliberately absent: ${ZCODE_REPL_HEARTBEAT_SECS:-30}
	// treats unset and empty alike, so both take the default rather than dying.
	for _, key := range []string{"ZCODE_REPL_HEARTBEAT_SECS", "ZCODE_REPL_HEARTBEAT_MAX_SECS"} {
		for _, value := range []string{"0", "-1", "30s", "abc", "9999999999999999999999"} {
			t.Run(key+"="+value, func(t *testing.T) {
				t.Parallel()

				h := newHarness(t, map[string]string{key: value})
				if _, code := h.run("hello\n"); code != 78 {
					t.Fatalf("%s=%q exit code = %d, want 78 (EX_CONFIG)", key, value, code)
				}
				if !strings.Contains(h.stderr, key) {
					t.Fatalf("exit 78 did not name the rejected variable; stderr = %q", h.stderr)
				}
			})
		}
	}
}

// Behavior 6: five consecutive failures exit 1 with no trailing marker, so
// liveness and readiness both go red.
func TestFiveConsecutiveFailuresBailWithoutMarker(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_RC": "4"})
	s := h.start()
	for i := 0; i < 6; i++ {
		if !s.alive() {
			break
		}
		s.send(fmt.Sprintf("failing prompt %d", i))
		// The fifth failure bails without a trailing marker, so count reported
		// failures rather than completed turns and stop once the shell is gone.
		s.waitForFailures(i + 1)
	}
	out, code := s.wait()

	if code != 1 {
		t.Fatalf("exit code = %d, want 1:\n%s", code, out)
	}
	if !strings.HasSuffix(strings.TrimRight(out, "\n"), "zcode-repl fatal: 5 consecutive turn failures") {
		t.Fatalf("bail line must be last (no ready marker after it):\n%s", out)
	}
}

// Behavior 7: INT interrupts the turn, TERM ends the session.
func TestInterruptMidTurnContinuesTheLoop(t *testing.T) {
	t.Parallel()

	// STUB_SLEEP is only a ceiling here: the turn is held open until the
	// interrupt kills it, so how late the interrupt arrives cannot let the turn
	// finish on its own and turn the test into a race against the stub.
	h := newHarness(t, map[string]string{"STUB_SLEEP": "60", "STUB_SID": "sess_int"})
	s := h.start()
	s.waitForTurns(0)
	// A loaded runner can delay the turn's start by seconds: starve the adapter
	// across the moment a fixed delay would have interrupted, and still
	// interrupt only a turn that is in flight.
	s.sendWhileStarved("slow turn", 3*time.Second)
	s.waitForOutput("zcode-repl turn in flight", adapterWaitBudget)
	s.signal(syscall.SIGINT)
	s.waitForFailures(1)

	if !s.alive() {
		t.Fatalf("adapter exited on SIGINT; it must absorb it:\n%s", s.output())
	}
	h.control(map[string]string{"STUB_SLEEP": "0"})
	s.send("after the interrupt")
	s.waitForTurns(2)
	out, _ := s.closeAndWait()

	if !strings.Contains(out, "zcode-repl error rc=") {
		t.Fatalf("interrupted turn was not reported:\n%s", out)
	}
	if !containsString(h.prompts(), "after the interrupt") {
		t.Fatalf("adapter stopped accepting work after SIGINT: %q", h.prompts())
	}
	if strings.Contains(out, "starting fresh") {
		t.Fatalf("an interrupted turn is not a stale-session signal:\n%s", out)
	}
}

// The CLI ignoring SIGINT must not leave an orphaned turn running: the adapter
// escalates until the turn's process group is gone.
func TestInterruptKillsASigintIgnoringTurn(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SLEEP": "30", "STUB_IGNORE_INT": "1"})
	doneFile := filepath.Join(h.workDir, "turn-finished")
	h.env["STUB_DONE_FILE"] = doneFile

	s := h.start()
	s.send("a turn that ignores interrupts")
	// Interrupt the instant the pane says busy. That is what an observer
	// watching for the in-flight line does, so the announcement must not
	// precede the child it describes.
	s.waitForOutput("zcode-repl turn in flight", 20*time.Second)
	s.signal(syscall.SIGINT)

	// The adapter must report the turn as failed rather than block until the
	// stub's own deadline.
	deadline := time.Now().Add(15 * time.Second)
	for !strings.Contains(s.output(), "zcode-repl error rc=") {
		if time.Now().After(deadline) {
			t.Fatalf("adapter did not report an interrupted turn within 15s:\n%s", s.output())
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !s.alive() {
		t.Fatalf("adapter exited on SIGINT; it must absorb it:\n%s", s.output())
	}
	if _, err := os.Stat(doneFile); err == nil {
		t.Fatal("the interrupted turn ran to completion; it must be killed, not orphaned")
	}
	if !strings.Contains(s.output(), "zcode-repl interrupting turn") {
		t.Fatalf("the interrupt was not announced in the pane:\n%s", s.output())
	}

	s.signal(syscall.SIGTERM)
	if _, code := s.wait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	// Still absent after the adapter is gone: nothing survived to finish.
	if _, err := os.Stat(doneFile); err == nil {
		t.Fatal("an orphaned turn outlived the adapter and completed")
	}
}

func TestInterruptWhileIdleDoesNotExit(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	s := h.start()
	time.Sleep(2 * time.Second) // idle, blocked in read
	s.signal(syscall.SIGINT)
	time.Sleep(2 * time.Second)

	if !s.alive() {
		t.Fatalf("adapter exited on an idle SIGINT:\n%s", s.output())
	}
	s.send("still working")
	s.waitForTurns(1)
	if _, code := s.closeAndWait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	if got := h.prompts(); !equalStrings(got, []string{"still working"}) {
		t.Fatalf("prompts = %q, want [still working]", got)
	}
}

func TestTerminateExitsCleanly(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	s := h.start()
	s.waitForOutput("zcode-repl ready", 20*time.Second)
	s.signal(syscall.SIGTERM)
	if _, code := s.wait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

// workdirOf returns the scratch dir of the adapter process pid, or "" when it
// has none. The adapter keeps it at $XDG_STATE_HOME/gascity/zcode/work/<host>/<pid>.
func (h *harness) workdirOf(pid int) string {
	h.t.Helper()
	matches, err := filepath.Glob(filepath.Join(h.env["XDG_STATE_HOME"], "gascity", "zcode", "work", "*", fmt.Sprint(pid)))
	if err != nil {
		h.t.Fatalf("glob workdir: %v", err)
	}
	switch len(matches) {
	case 0:
		return ""
	case 1:
		return matches[0]
	default:
		h.t.Fatalf("pid %d owns %d workdirs: %q", pid, len(matches), matches)
		return ""
	}
}

// mustWorkdir is workdirOf for a live adapter, which always has one.
func (h *harness) mustWorkdir(s *session) string {
	h.t.Helper()
	dir := h.workdirOf(s.cmd.Process.Pid)
	if dir == "" {
		h.t.Fatalf("adapter pid %d has no workdir under the zcode work root", s.cmd.Process.Pid)
	}
	return dir
}

func TestTerminateRemovesTheWorkdir(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	s := h.start()
	s.waitForOutput("zcode-repl ready", adapterWaitBudget)
	dir := h.mustWorkdir(s)
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat workdir: %v", err)
	}
	// It holds the prompt and the reply in plaintext.
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("workdir mode = %o, want 700", perm)
	}
	s.signal(syscall.SIGTERM)
	if _, code := s.wait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("workdir %s survived a TERM (stat err = %v)", dir, err)
	}
}

// A SIGKILL runs no trap: tmux escalates to it when a TERM goes unanswered,
// and a TERM can go unanswered with a partial line pending. The next adapter
// to start on the host — any seat, not just this one — removes the dead
// process's workdir, prompt and reply included.
func TestAKilledAdaptersWorkdirIsRemovedByTheNextStart(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	s := h.start()
	s.send("first turn")
	s.waitForTurns(1)
	s.sendRaw("a partial line, no newline")
	dir := h.mustWorkdir(s)
	if _, err := os.Stat(filepath.Join(dir, "prompt.txt")); err != nil {
		t.Fatalf("the turn's prompt is not in the workdir: %v", err)
	}
	s.signal(syscall.SIGKILL)
	s.wait()
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("a SIGKILL ran cleanup, so this test proves nothing: %v", err)
	}

	h.env["GC_SESSION"] = "another-seat"
	next := h.start()
	next.waitForOutput("zcode-repl ready", adapterWaitBudget)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("killed adapter's workdir %s survived the next start (stat err = %v)", dir, err)
	}
	h.mustWorkdir(next)
	if _, code := next.closeAndWait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

// The sweep removes only the dirs of processes that are gone: a second seat
// starting on the host leaves a running adapter's workdir, and its turns,
// alone.
func TestARunningAdaptersWorkdirSurvivesAnotherStart(t *testing.T) {
	t.Parallel()

	h := newHarness(t, nil)
	first := h.start()
	first.waitForOutput("zcode-repl ready", adapterWaitBudget)
	dir := h.mustWorkdir(first)

	h.env["GC_SESSION"] = "another-seat"
	second := h.start()
	second.waitForOutput("zcode-repl ready", adapterWaitBudget)
	if _, err := os.Stat(filepath.Join(dir, "turn.py")); err != nil {
		t.Fatalf("a second start swept a running adapter's workdir: %v", err)
	}
	if h.mustWorkdir(second) == dir {
		t.Fatalf("two running adapters share workdir %s", dir)
	}

	first.send("still mine")
	first.waitForTurns(1)
	if strings.Contains(first.output(), "zcode-repl error") {
		t.Fatalf("first adapter's turn failed after the second start:\n%s", first.output())
	}
	for _, s := range []*session{first, second} {
		if _, code := s.closeAndWait(); code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
	}
}

// TERM must end the session even when it lands after bash's last trap check
// for the idle wait's read and before read(2) blocks. bash runs a trap only
// between commands, or when a signal interrupts the read(2) it is blocked in,
// so a TERM in that window gets neither: its trap waits for the next byte of
// input, which an idle pane never sends (ga-f4lela, #7088). What runs it is
// the idle wait's timer: the read gives up every IDLE_WAKE_SECS, and the next
// command runs the pending trap. TestTerminateExitsCleanly sends its TERM
// after the ready marker, which aims at the window but almost never lands in
// it, so a BASH_ENV shim puts the TERM there on every run.
//
// The shim sends the TERM from a command substitution in the arguments of the
// idle wait's `builtin read`. bash checks for traps before it expands a
// command's words and not again before read(2), so the trap is still pending
// when the read starts: without the timer the adapter hangs on every run, on
// bash 3.2, 5.2 and 5.3 alike. The signal comes from the substitution's own
// child, after bash has parsed the substitution, so the trap cannot run inside
// the expansion (the hazard TestNoSubstitutionsWhileSignalTrapsAreArmed keeps
// out of the adapter). A TERM sent as a command of its own proves nothing: its
// trap runs at the next command, before the read, with or without the timer.
// The shim finds the idle wait by its variable, not by its -t, so it still
// fires if the timer is gone.
func TestTermBeforeTheIdleReadBlocksStillEndsTheSession(t *testing.T) {
	t.Parallel()

	const termBeforeIdleRead = `read() {
    if [[ "${!#}" == line && -z "${term_shim_fired-}" ]]; then
        term_shim_fired=1
        builtin read "$@" $(kill -TERM $$; echo "shim: sent TERM ahead of the idle read" >&2)
        return
    fi
    builtin read "$@"
}
`
	for _, tc := range []struct {
		name string
		tty  bool
	}{
		{name: "piped"},
		{name: "tty", tty: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			shim := filepath.Join(t.TempDir(), "term-before-idle-read.bash")
			if err := os.WriteFile(shim, []byte(termBeforeIdleRead), 0o644); err != nil {
				t.Fatalf("write shim: %v", err)
			}
			h := newHarness(t, map[string]string{"BASH_ENV": shim})
			start := h.start
			if tc.tty {
				start = h.startOnTTY
			}
			// stdin stays open and gets nothing, so only the TERM's trap can end
			// the session; wait fails the test if it outlives adapterWaitBudget.
			out, code := start().wait()
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 from the TERM trap:\n%s", code, out)
			}
			if !strings.Contains(out, "zcode-repl ready") {
				t.Fatalf("adapter exited before it reached the idle wait:\n%s", out)
			}
		})
	}
}

// Behavior 8: sid persistence across restarts, with the unvalidated gate.
func TestSidRoundTripsAcrossRestarts(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_persisted"})
	h.run("first process\n")

	if got := h.sid(); got != "sess_persisted" {
		t.Fatalf("sid = %q, want sess_persisted", got)
	}

	h.resetLog()
	h.run("second process\n")
	if call := h.calls()[0]; !containsString(call, "--resume=sess_persisted") {
		t.Fatalf("second process did not resume on its first turn: %q", call)
	}
}

func TestStaleSidFallsBackToAFreshSession(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{
		"STUB_SID":            "sess_new",
		"STUB_FAIL_ON_RESUME": "1",
	})
	sidPath := h.sidPath("test-session")
	if err := os.MkdirAll(filepath.Dir(sidPath), 0o755); err != nil {
		t.Fatalf("mkdir sid dir: %v", err)
	}
	if err := os.WriteFile(sidPath, []byte("sess_stale\n"), 0o600); err != nil {
		t.Fatalf("seed stale sid: %v", err)
	}

	out, code := h.run("recover please\n")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(out, "zcode-repl: resume of sess_stale failed, starting fresh") {
		t.Fatalf("missing stale-sid recovery notice:\n%s", out)
	}
	want := []string{"recover please", "recover please"}
	if got := h.prompts(); !equalStrings(got, want) {
		t.Fatalf("prompts = %q, want the same prompt retried once: %q", got, want)
	}
}

// A conversation reset must not resume: gc bumps GC_CONTINUATION_EPOCH when it
// commits one, and a plain restart leaves it alone.
func TestContinuationEpochScopesTheSid(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_epoch_1"})
	h.env["GC_CONTINUATION_EPOCH"] = "1"
	h.run("first conversation\n")
	if got := h.sid(); got != "sess_epoch_1" {
		t.Fatalf("sid = %q, want sess_epoch_1", got)
	}

	// Restart at the same epoch resumes.
	h.resetLog()
	h.run("same conversation\n")
	if call := h.calls()[0]; !containsString(call, "--resume=sess_epoch_1") {
		t.Fatalf("restart at the same epoch did not resume: %q", call)
	}

	// Reset bumps the epoch: the first turn must be a fresh session.
	h.resetLog()
	h.env["GC_CONTINUATION_EPOCH"] = "2"
	h.env["STUB_SID"] = "sess_epoch_2"
	h.run("fresh conversation\n")
	for _, arg := range h.calls()[0] {
		if strings.HasPrefix(arg, "--resume=") {
			t.Fatalf("reset still resumed the prior conversation: %q", arg)
		}
	}
	if got := h.sid(); got != "sess_epoch_2" {
		t.Fatalf("post-reset sid = %q, want sess_epoch_2", got)
	}
	// The superseded epoch's sid file is pruned, not left to accumulate.
	stale := filepath.Join(h.home, ".local", "state", "gascity", "zcode", "sids", "test-session#1")
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("superseded epoch sid file still present: %v", err)
	}
}

func TestSessionKeyComesFromGCSession(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_keyed"})
	h.env["GC_SESSION"] = "gascity/gc.worker-9"
	h.run("key me\n")

	// Path-unsafe characters are folded to underscores.
	if _, err := os.Stat(h.sidPath("gascity_gc.worker-9")); err != nil {
		t.Fatalf("sid file not written under the folded session key: %v", err)
	}
}

// The adapter's `tr -c` walks bytes and the reader's sanitizer must walk the
// same bytes, or a non-ASCII session name folds to a different width on each
// side and the reader looks in a scope the adapter never wrote. LC_ALL=C pins
// tr to bytes on every platform; the reader test pins the Go side.
func TestNonASCIISessionNameSanitizesByteWiseOnBothSides(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_utf8"})
	h.env["GC_SESSION"] = "wörker"
	h.env["GC_SESSION_ID"] = "gcg-sessïon"
	h.run("non-ascii name\n")

	// "ö" and "ï" are two UTF-8 bytes each: two underscores, not one.
	scope := "w__rker@gcg-sess__on#1"
	if _, err := os.Stat(h.sidPath("w__rker@gcg-sess__on")); err != nil {
		t.Fatalf("sid not written under the byte-wise folded key: %v", err)
	}
	mirror := filepath.Join(h.mirrorDir, scope, "sess_utf8.json")
	if _, err := os.Stat(mirror); err != nil {
		t.Fatalf("mirror not written under the byte-wise folded scope: %v", err)
	}
	if got := sessionlog.FindZCodeSessionFileByScope([]string{h.mirrorDir}, h.workDir, "wörker", "gcg-sessïon", "1"); got != mirror {
		t.Fatalf("reader resolved %q for the non-ASCII seat, want the adapter's %q", got, mirror)
	}
}

// Behavior 9: the export mirror the sessionlog zcode reader consumes.
func TestExportMirrorAccumulatesTurns(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_mirror", "STUB_RESPONSE": "the anchor"})
	h.run("first turn\n")

	export := h.readExport("sess_mirror")
	if export.Info.ID != "sess_mirror" {
		t.Fatalf("info.id = %q, want sess_mirror", export.Info.ID)
	}
	// The adapter reports the shell's $PWD, which bash derives from getcwd()
	// because the harness hands it an env with no PWD to inherit — so it is the
	// physical path. h.workDir is whatever t.TempDir() handed out, which on
	// macOS is the /var symlink to the same directory. Same directory, two
	// spellings: compare by path identity, not by string.
	if !pathutil.SamePath(export.Info.Directory, h.workDir) {
		t.Fatalf("info.directory = %q, want %q", export.Info.Directory, h.workDir)
	}
	if len(export.Messages) != 2 {
		t.Fatalf("messages = %d, want 2 (user + assistant)", len(export.Messages))
	}
	first := export.Messages[0]
	if first.Info.Role != "user" || first.Parts[0].Text != "first turn" {
		t.Fatalf("first message = %+v, want the user prompt", first)
	}
	second := export.Messages[1]
	if second.Info.Role != "assistant" || second.Parts[0].Text != "the anchor" {
		t.Fatalf("second message = %+v, want the assistant reply", second)
	}
	if second.Info.ParentID != first.Info.ID {
		t.Fatalf("assistant parentID = %q, want %q", second.Info.ParentID, first.Info.ID)
	}
	if second.Info.Time.Created == 0 {
		t.Fatalf("assistant timestamp is unset")
	}
	if second.Info.Usage == nil || second.Info.Usage["totalTokens"] == nil {
		t.Fatalf("usage was not recorded: %+v", second.Info.Usage)
	}

	// A second process appends rather than truncating.
	h.env["STUB_RESPONSE"] = "the recall"
	h.run("second turn\n")

	export = h.readExport("sess_mirror")
	if len(export.Messages) != 4 {
		t.Fatalf("messages = %d, want 4 after a second turn", len(export.Messages))
	}
	if got := export.Messages[2].Parts[0].Text; got != "second turn" {
		t.Fatalf("third message = %q, want the second prompt", got)
	}
	if export.Messages[2].Info.ParentID != export.Messages[1].Info.ID {
		t.Fatalf("append did not chain parentID across turns")
	}
}

// A turn must be visible in the mirror while it runs, not only once it lands:
// nothing can observe — or interrupt — a turn that leaves no trace until it
// returns.
func TestExportMirrorPublishesTheUserTurnBeforeTheReply(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_pending"})
	h.run("establish the session\n")

	// Second turn: the session id is known, so the prompt lands in the mirror
	// before the reply does.
	h.env["STUB_SLEEP"] = "30"
	s := h.start()
	s.send("the long turn")
	s.waitForOutput("zcode-repl turn in flight", 20*time.Second)

	deadline := time.Now().Add(10 * time.Second)
	for {
		export := h.readExport("sess_pending")
		if len(export.Messages) == 3 {
			last := export.Messages[2]
			if last.Info.Role != "user" || last.Parts[0].Text != "the long turn" {
				t.Fatalf("pending entry = %+v, want the in-flight user turn", last)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("in-flight turn never appeared in the mirror")
		}
		time.Sleep(200 * time.Millisecond)
	}

	// Interrupting now leaves the user turn unpaired — exactly what an
	// interrupted turn looks like for every other family.
	s.signal(syscall.SIGINT)
	s.waitForOutput("zcode-repl error rc=", 15*time.Second)
	s.signal(syscall.SIGTERM)
	if _, code := s.wait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	// The interrupted turn is closed out, not left dangling: a trailing user
	// message would read as "still in flight" to every consumer of the mirror.
	export := h.readExport("sess_pending")
	if len(export.Messages) != 4 {
		t.Fatalf("messages = %d, want the interrupted turn recorded and closed", len(export.Messages))
	}
	if got := export.Messages[2].Info.ParentID; got != export.Messages[1].Info.ID {
		t.Fatalf("pending user parentID = %q, want %q", got, export.Messages[1].Info.ID)
	}
	if got := export.Messages[3].Info.Role; got != "assistant" {
		t.Fatalf("interrupted turn tail role = %q, want assistant", got)
	}
}

// A conversation reset must move the prior conversation out of the directory the
// model browses — that adjacency is the leak that was actually observed (GLM
// reproduced a pre-reset anchor byte-exact out of a stale mirror sitting beside
// the fresh one). It must NOT destroy it: gc reads the pre-reset transcript
// after the reset is issued, so the record has to survive somewhere resolvable.
func TestResetArchivesTheSupersededEpochsState(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_epoch_one"})
	h.env["GC_CONTINUATION_EPOCH"] = "1"
	h.run("first conversation\n")

	oldMirror := filepath.Join(h.mirrorDir, h.epochScope(), "sess_epoch_one.json")
	if _, err := os.Stat(oldMirror); err != nil {
		t.Fatalf("epoch 1 mirror missing: %v", err)
	}
	oldHome := filepath.Join(h.home, ".local", "state", "gascity", "zcode", "homes", h.epochScope())
	if _, err := os.Stat(oldHome); err != nil {
		t.Fatalf("epoch 1 CLI home missing: %v", err)
	}

	h.env["GC_CONTINUATION_EPOCH"] = "2"
	h.env["STUB_SID"] = "sess_epoch_two"
	h.run("fresh conversation\n")

	// Gone from the live tree the model reads...
	if _, err := os.Stat(oldMirror); !os.IsNotExist(err) {
		t.Fatalf("superseded epoch's transcript stayed adjacent to the fresh one: %v", err)
	}
	// ...but preserved in the archive, still keyed by its own scope.
	archived := filepath.Join(h.home, ".local", "state", "gascity", "zcode",
		"archived-transcripts", "test-session#1", "sess_epoch_one.json")
	if _, err := os.Stat(archived); err != nil {
		t.Fatalf("superseded epoch's transcript was destroyed rather than archived: %v", err)
	}
	// The CLI's own database has no preservation contract and is the copy the
	// CLI itself would reattach to, so it is still deleted.
	if _, err := os.Stat(oldHome); !os.IsNotExist(err) {
		t.Fatalf("superseded epoch's CLI state survived the reset: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.mirrorDir, h.epochScope(), "sess_epoch_two.json")); err != nil {
		t.Fatalf("epoch 2 mirror missing: %v", err)
	}
	// The live tree carries exactly one scope: the current one.
	entries, err := os.ReadDir(h.mirrorDir)
	if err != nil {
		t.Fatalf("read live mirror root: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != h.epochScope() {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("live mirror root = %v, want only the current scope %q", names, h.epochScope())
	}
}

// The CLI child must not write its session database into the pane's HOME, or a
// reset cannot orphan it.
func TestCLIChildGetsAPerEpochHome(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_home"})
	h.run("a turn\n")

	want := filepath.Join(h.home, ".local", "state", "gascity", "zcode", "homes", h.epochScope())
	data, err := os.ReadFile(filepath.Join(want, "child-home"))
	if err != nil {
		t.Fatalf("CLI child did not run with the per-epoch HOME: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != want {
		t.Fatalf("child HOME = %q, want %q", got, want)
	}
}

// The first turn of a session is the boot/priming turn — the one gc is most
// likely to interrupt — and it has no session id yet to key a mirror by. It
// still must not vanish.
func TestCancelledFirstTurnStaysVisibleAndIsAdopted(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SLEEP": "30", "STUB_SID": "sess_after_cancel"})
	s := h.start()
	s.send("the boot prompt")
	s.waitForOutput("zcode-repl turn in flight", 20*time.Second)
	s.signal(syscall.SIGINT)
	s.waitForOutput("zcode-repl error rc=", 15*time.Second)

	pending := h.readExport(h.pendingSessionID())
	if len(pending.Messages) != 2 || pending.Messages[0].Parts[0].Text != "the boot prompt" {
		t.Fatalf("canceled first turn left no usable trace: %+v", pending.Messages)
	}
	if got := pending.Messages[1].Info.Role; got != "assistant" {
		t.Fatalf("canceled first turn was left open (tail role %q)", got)
	}

	// The next successful turn adopts it, so the conversation reads in order.
	h.env["STUB_SLEEP"] = "0"
	h.control(map[string]string{"STUB_SLEEP": "0"})
	s.send("the turn that lands")
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(h.mirrorDir, h.epochScope(), "sess_after_cancel.json")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session mirror never appeared:\n%s", s.output())
		}
		time.Sleep(200 * time.Millisecond)
	}
	s.signal(syscall.SIGTERM)
	if _, code := s.wait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	export := h.readExport("sess_after_cancel")
	if len(export.Messages) < 4 {
		t.Fatalf("adopted history = %d messages, want the closed canceled turn plus the pair", len(export.Messages))
	}
	if got := export.Messages[0].Parts[0].Text; got != "the boot prompt" {
		t.Fatalf("first message = %q, want the canceled boot prompt carried forward", got)
	}
	if got := export.Messages[0].Info.SessionID; got != "sess_after_cancel" {
		t.Fatalf("adopted message sessionID = %q, want sess_after_cancel", got)
	}
	if _, err := os.Stat(filepath.Join(h.mirrorDir, h.epochScope(), h.pendingSessionID()+".json")); !os.IsNotExist(err) {
		t.Fatalf("placeholder export survived adoption: %v", err)
	}
}

// A turn that fails or is interrupted must CLOSE in the mirror. The user
// message was published when the turn started, so leaving it unpaired reads as
// "a turn is in flight" forever while the pane sits idle at its marker.
func TestFailedTurnClosesTheMirrorEntry(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_closes"})
	// One process: the first turn validates the sid, so the failing turn takes
	// the plain failure path rather than the stale-sid recovery path.
	s := h.start()
	s.send("establish the session")
	s.waitForTurns(1)
	h.control(map[string]string{"STUB_RC": "1"})
	s.send("a turn that fails")
	s.waitForTurns(2)
	if _, code := s.closeAndWait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	export := h.readExport("sess_closes")
	last := export.Messages[len(export.Messages)-1]
	if last.Info.Role != "assistant" {
		t.Fatalf("mirror tail role = %q, want assistant so the turn reads as finished", last.Info.Role)
	}
	if !strings.Contains(last.Parts[0].Text, "rc=1") {
		t.Fatalf("closing entry = %q, want the failure outcome", last.Parts[0].Text)
	}
	if prev := export.Messages[len(export.Messages)-2]; prev.Info.Role != "user" {
		t.Fatalf("failed turn's prompt was not recorded: %+v", prev)
	}
}

// The same invariant for an interrupt, which takes the identical path.
func TestInterruptedTurnClosesTheMirrorEntry(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_int_closes"})
	h.run("establish the session\n")

	h.env["STUB_SLEEP"] = "30"
	s := h.start()
	s.send("a turn to interrupt")
	s.waitForOutput("zcode-repl turn in flight", 20*time.Second)
	s.signal(syscall.SIGINT)
	s.waitForOutput("zcode-repl error rc=", 15*time.Second)
	s.signal(syscall.SIGTERM)
	if _, code := s.wait(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	export := h.readExport("sess_int_closes")
	last := export.Messages[len(export.Messages)-1]
	if last.Info.Role != "assistant" {
		t.Fatalf("mirror tail role = %q, want assistant after an interrupt", last.Info.Role)
	}
	if !strings.Contains(last.Parts[0].Text, "interrupted") {
		t.Fatalf("closing entry = %q, want the interrupt outcome", last.Parts[0].Text)
	}
}

// Once the adapter's signal traps are armed, no shell code may expand a
// command or process substitution. On bash 5.2 a trapped signal that lands
// while bash is expanding one runs the trap inside that expansion: the trap's
// own text then fails to parse ("trap: line 2: unexpected EOF while looking
// for matching `)'"), so `exit 0` never runs, and the shell either exits 1 or
// wedges for good — spinning, or blocked reading a comsub pipe whose write end
// it still holds. Observed as TestInterruptedTurnClosesTheMirrorEntry failing
// at its wait deadline on a loaded host, with exactly that stderr: its TERM
// lands right after the error line, inside report_stderr's substitution.
// `$(<file)` is affected too (it hung 36 of 400 standalone runs). The race is
// a few instructions wide, so this pins the invariant structurally instead.
func TestNoSubstitutionsWhileSignalTrapsAreArmed(t *testing.T) {
	t.Parallel()

	lines := strings.Split(string(zcodeadapter.Script()), "\n")
	armed := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "trap ") && strings.HasSuffix(line, " TERM") {
			armed = i
			break
		}
	}
	if armed < 0 {
		t.Fatal("no top-level TERM trap found in zcode-repl")
	}

	heredocEnd := ""
	for i := armed; i < len(lines); i++ {
		line := lines[i]
		if heredocEnd != "" {
			if line == heredocEnd {
				heredocEnd = ""
			}
			continue
		}
		code := strings.TrimSpace(line)
		if strings.HasPrefix(code, "#") {
			continue
		}
		if _, tag, ok := strings.Cut(code, "<<'"); ok {
			heredocEnd, _, _ = strings.Cut(tag, "'")
		}
		code = strings.ReplaceAll(code, "$((", "")
		for _, form := range []string{"$(", "`", "<(", ">("} {
			if strings.Contains(code, form) {
				t.Errorf("zcode-repl:%d expands %q after the signal traps are armed: %s", i+1, form, code)
			}
		}
	}
}

// Entry ids are identities to gc: HistorySnapshot.Cursor.AfterEntryID is one,
// and history comparison short-circuits on id equality. Positional ids alone
// made every conversation emit the same sequence, so two unrelated
// conversations compared as the same history and a cursor from one addressed a
// position in the other.
func TestMirrorEntryIDsAreUniqueAcrossConversations(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_first"})
	h.run("turn one\n")
	h.run("turn two\n")
	first := h.readExport("sess_first")

	// A second conversation, same length, same prompts, same scope.
	h.env["GC_CONTINUATION_EPOCH"] = "2"
	h.env["STUB_SID"] = "sess_second"
	h.run("turn one\n")
	h.run("turn two\n")
	second := h.readExport("sess_second")

	if len(first.Messages) == 0 || len(first.Messages) != len(second.Messages) {
		t.Fatalf("expected two equal-length conversations, got %d and %d",
			len(first.Messages), len(second.Messages))
	}
	seen := map[string]string{}
	for _, m := range first.Messages {
		seen[m.Info.ID] = "first"
	}
	for _, m := range second.Messages {
		if owner, clash := seen[m.Info.ID]; clash {
			t.Fatalf("entry id %q appears in both the %s and second conversation", m.Info.ID, owner)
		}
	}
	// And each id still names its own session, so an id is self-describing.
	for _, m := range first.Messages {
		if !strings.HasPrefix(m.Info.ID, "sess_first-") {
			t.Fatalf("entry id %q is not namespaced by its session", m.Info.ID)
		}
	}
}

// Config preconditions fail closed with EX_CONFIG, never a half-live pane.
func TestMissingConfigExitsSeventyEight(t *testing.T) {
	t.Parallel()

	for name, drop := range map[string]string{
		"missing bundle": "ZCODE_CJS",
		"missing key":    "ZCODE_API_KEY",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, nil)
			delete(h.env, drop)
			_, code := h.run("anything\n")
			if code != 78 {
				t.Fatalf("exit code = %d, want 78 (EX_CONFIG)", code)
			}
			if len(h.calls()) != 0 {
				t.Fatalf("adapter called the CLI despite missing %s", drop)
			}
		})
	}
}

type mirrorExport struct {
	Info struct {
		ID        string `json:"id"`
		Directory string `json:"directory"`
	} `json:"info"`
	Messages []struct {
		Info struct {
			ID        string         `json:"id"`
			SessionID string         `json:"sessionID"`
			Role      string         `json:"role"`
			ParentID  string         `json:"parentID"`
			Usage     map[string]any `json:"usage"`
			Time      struct {
				Created int64 `json:"created"`
			} `json:"time"`
		} `json:"info"`
		Parts []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"parts"`
	} `json:"messages"`
}

// pendingSessionID mirrors the adapter's scope-derived placeholder id for turns
// canceled before a session id existed, folding the scope byte-wise the way
// the adapter's writers and the engine's reader do.
func (h *harness) pendingSessionID() string {
	scope := []byte(h.epochScope())
	for i, c := range scope {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			scope[i] = '_'
		}
	}
	return "pending-" + string(scope)
}

// assertLiveScopes fails unless the live mirror root holds exactly scopes.
func (h *harness) assertLiveScopes(scopes ...string) {
	h.t.Helper()
	entries, err := os.ReadDir(h.mirrorDir)
	if err != nil {
		h.t.Fatalf("read live mirror root: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !equalStrings(names, scopes) {
		h.t.Fatalf("live mirror root = %v, want exactly %v", names, scopes)
	}
}

// archiveRoot is where the adapter moves superseded mirror scopes.
func (h *harness) archiveRoot() string {
	return filepath.Join(h.home, ".local", "state", "gascity", "zcode", "archived-transcripts")
}

// epochScope mirrors the adapter's per-seat, per-epoch mirror directory, which
// is how a conversation reset orphans the prior conversation's plaintext and
// how two seats of one session name stay apart.
func (h *harness) epochScope() string {
	epoch := h.env["GC_CONTINUATION_EPOCH"]
	if epoch == "" {
		epoch = "1"
	}
	return h.seatKey() + "#" + epoch
}

func (h *harness) readExport(sessionID string) mirrorExport {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.mirrorDir, h.epochScope(), sessionID+".json"))
	if err != nil {
		h.t.Fatalf("read export mirror: %v", err)
	}
	var export mirrorExport
	if err := json.Unmarshal(data, &export); err != nil {
		h.t.Fatalf("parse export mirror: %v", err)
	}
	return export
}

func containsString(haystack []string, needle string) bool {
	for _, item := range haystack {
		if item == needle {
			return true
		}
	}
	return false
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// through returns raw up to and including its last occurrence of needle, so a
// pane rendered from it is the pane the instant that output landed rather than
// whatever a later chunk had half-delivered. An absent needle fails the test
// rather than returning a silently truncated prefix, the same way renderPane
// refuses to misrender input it does not understand.
func through(t *testing.T, raw, needle string) string {
	t.Helper()
	i := strings.LastIndex(raw, needle)
	if i < 0 {
		t.Fatalf("needle %q never arrived in the output:\n%q", needle, raw)
	}
	return raw[:i+len(needle)]
}

// renderPane replays a tty byte stream at a bounded terminal width, for the
// controls the adapter emits: CR, LF, erase-line (ESC[2K), cursor-up
// (ESC[1A), and autowrap (ESC[?7l/h). Any other escape fails the test rather
// than misrendering. Trailing empty rows are dropped, as tmux capture-pane
// drops them.
func renderPane(t *testing.T, raw string, width int) []string {
	t.Helper()
	rows := []string{""}
	row, col := 0, 0
	autowrap := true
	for i := 0; i < len(raw); i++ {
		switch c := raw[i]; c {
		case '\r':
			col = 0
		case '\n':
			row++
			if row == len(rows) {
				rows = append(rows, "")
			}
		case 0x1b:
			switch {
			case strings.HasPrefix(raw[i:], "\x1b[?7l"), strings.HasPrefix(raw[i:], "\x1b[?7h"):
				autowrap = raw[i+4] == 'h'
				i += 4
				continue
			case strings.HasPrefix(raw[i:], "\x1b[2K"):
				rows[row] = ""
			case strings.HasPrefix(raw[i:], "\x1b[1A"):
				if row == 0 {
					t.Fatalf("cursor moved above the pane at byte %d:\n%q", i, raw)
				}
				row--
			default:
				t.Fatalf("unrendered escape at byte %d: %q", i, raw[i:])
			}
			i += 3
		default:
			if width > 0 && col >= width {
				if !autowrap {
					col = width - 1
				} else {
					row++
					col = 0
					if row == len(rows) {
						rows = append(rows, "")
					}
				}
			}
			line := rows[row]
			for len(line) < col {
				line += " "
			}
			if col < len(line) {
				line = line[:col] + string([]byte{c}) + line[col+1:]
			} else {
				line += string([]byte{c})
			}
			rows[row] = line
			col++
		}
	}
	for len(rows) > 1 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	return rows
}

// extractPyFunc slices a top-level function definition out of the embedded
// adapter script so a test can exercise it in isolation, without the script's
// argv dispatch running. Top-level defs are separated by blank lines.
func extractPyFunc(t *testing.T, name string) string {
	t.Helper()
	src := string(zcodeadapter.Script())
	start := strings.Index(src, "\ndef "+name+"(")
	if start < 0 {
		t.Fatalf("function %q not found in adapter script", name)
	}
	start++ // step past the newline onto the def
	body := src[start:]
	end := strings.Index(body, "\n\ndef ")
	if end < 0 {
		t.Fatalf("could not bound function %q in adapter script", name)
	}
	return body[:end]
}

// TestLastUserTextScansBackwardForTheLastUserMessage pins the helper's
// documented contract: it returns the text of the LAST user message anywhere in
// the history, not only when the final message happens to be the user's. The
// dedup guard in mode_reply relies on that backward scan to avoid re-publishing
// a user turn mode_prompt already wrote; a version that inspects only the final
// message returns None the moment an assistant reply sits at the tail.
func TestLastUserTextScansBackwardForTheLastUserMessage(t *testing.T) {
	t.Parallel()

	driver := extractPyFunc(t, "last_user_text") + "\n\n" +
		"import json, sys\n" +
		"val = last_user_text(json.load(open(sys.argv[1])))\n" +
		"sys.stdout.write('NONE' if val is None else val)\n"
	driverPath := filepath.Join(t.TempDir(), "driver.py")
	if err := os.WriteFile(driverPath, []byte(driver), 0o644); err != nil {
		t.Fatalf("write driver: %v", err)
	}

	cases := []struct {
		name     string
		messages string
		want     string
	}{
		{
			name:     "user before assistant tail",
			messages: `[{"info":{"role":"user"},"parts":[{"text":"hello"}]},{"info":{"role":"assistant"},"parts":[{"text":"hi"}]}]`,
			want:     "hello",
		},
		{
			name:     "most recent of several user turns",
			messages: `[{"info":{"role":"user"},"parts":[{"text":"first"}]},{"info":{"role":"assistant"},"parts":[{"text":"a"}]},{"info":{"role":"user"},"parts":[{"text":"second"}]},{"info":{"role":"assistant"},"parts":[{"text":"b"}]}]`,
			want:     "second",
		},
		{
			name:     "no user message",
			messages: `[{"info":{"role":"assistant"},"parts":[{"text":"only"}]}]`,
			want:     "NONE",
		},
		{
			name:     "empty history",
			messages: `[]`,
			want:     "NONE",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exportPath := filepath.Join(t.TempDir(), "export.json")
			if err := os.WriteFile(exportPath, []byte(`{"info":{"id":"s"},"messages":`+tc.messages+`}`), 0o644); err != nil {
				t.Fatalf("write export: %v", err)
			}
			out, err := exec.Command("python3", driverPath, exportPath).Output()
			if err != nil {
				t.Fatalf("run driver: %v", err)
			}
			if got := string(out); got != tc.want {
				t.Fatalf("last_user_text = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestUnparsableResponseClosesTheMirrorEntry is the rc=0 twin of
// TestFailedTurnClosesTheMirrorEntry. An unparsable reply still finishes the
// turn, so the user message mode_prompt published when the turn started must be
// closed out — a trailing user tail reads as "still in flight" to every
// consumer of the mirror even though the pane is idle at its marker.
func TestUnparsableResponseClosesTheMirrorEntry(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_unparsable"})
	h.run("establish the session\n")

	h.env["STUB_BAD_JSON"] = "1"
	out, code := h.run("go dark\n")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(out, "zcode-repl error rc=0 (unparsable response)") {
		t.Fatalf("missing unparsable-response report:\n%s", out)
	}

	export := h.readExport("sess_unparsable")
	if len(export.Messages) != 4 {
		t.Fatalf("messages = %d, want 4 (turn 1 pair + published + closed-out unparsable turn):\n%+v", len(export.Messages), export.Messages)
	}
	if third := export.Messages[2]; third.Info.Role != "user" || third.Parts[0].Text != "go dark" {
		t.Fatalf("third message = %+v, want the published user turn", third)
	}
	last := export.Messages[3]
	if last.Info.Role != "assistant" {
		t.Fatalf("tail role = %q, want assistant so the turn reads as finished", last.Info.Role)
	}
	if !strings.Contains(last.Parts[0].Text, "unparsable response") {
		t.Fatalf("tail note = %q, want the unparsable-response outcome", last.Parts[0].Text)
	}
}

// Two seats can share a session name and continuation epoch — a pool slot
// re-seated within one run does exactly that — and keyed by name alone they
// resumed each other's conversation and wrote one mirror between them, so one
// seat's transcript showed for both. gc exports the session bead id to the
// pane as GC_SESSION_ID; that is the seat, and every piece of per-conversation
// state is keyed by it.
func TestSeatsSharingASessionNameKeepSeparateConversations(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_seat_a"})
	h.env["GC_SESSION_ID"] = "gcg-session-575a839d"
	h.run("seat a speaks\n")
	if got := h.sid(); got != "sess_seat_a" {
		t.Fatalf("seat a sid = %q, want sess_seat_a", got)
	}
	seatASid := h.sidPath(h.seatKey())
	seatAMirror := filepath.Join(h.mirrorDir, h.epochScope(), "sess_seat_a.json")
	if _, err := os.Stat(seatAMirror); err != nil {
		t.Fatalf("seat a mirror missing: %v", err)
	}
	seatAHome := filepath.Join(h.home, ".local", "state", "gascity", "zcode", "homes", h.epochScope())
	if _, err := os.Stat(seatAHome); err != nil {
		t.Fatalf("seat a CLI home missing: %v", err)
	}

	// A second seat of the same name starts its own conversation: it must
	// neither resume seat a's session nor sweep seat a's state as superseded.
	h.resetLog()
	h.env["GC_SESSION_ID"] = "gcg-session-b2f5746a"
	h.env["STUB_SID"] = "sess_seat_b"
	h.run("seat b speaks\n")
	for _, arg := range h.calls()[0] {
		if strings.HasPrefix(arg, "--resume=") {
			t.Fatalf("seat b resumed a sibling seat's conversation: %q", arg)
		}
	}
	if got := h.sid(); got != "sess_seat_b" {
		t.Fatalf("seat b sid = %q, want sess_seat_b", got)
	}
	if _, err := os.Stat(filepath.Join(h.mirrorDir, h.epochScope(), "sess_seat_b.json")); err != nil {
		t.Fatalf("seat b mirror missing: %v", err)
	}
	for _, kept := range []string{seatASid, seatAMirror, seatAHome} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("seat b's start swept seat a's state %s: %v", kept, err)
		}
	}
	// Nothing lands under the name-only scope once a seat is known.
	if _, err := os.Stat(h.sidPath("test-session")); !os.IsNotExist(err) {
		t.Fatalf("name-only sid still written alongside the seat's: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.mirrorDir, "test-session#1")); !os.IsNotExist(err) {
		t.Fatalf("name-only mirror scope still written alongside the seat's: %v", err)
	}
}

// State persisted before the scope carried the seat belongs to the one seat
// that then had the name. A RESTARTED seat's first start under the seat scope
// takes it over — gc bumps GC_RUNTIME_EPOCH on every wake, so a generation
// above one says this seat already ran — and the conversation resumes across
// the adapter upgrade with no stale mirror left adjacent to the live one.
func TestSeatAdoptsStateLeftUnderTheNameOnlyScope(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_before_upgrade"})
	h.env["GC_RUNTIME_EPOCH"] = "1"
	h.run("before the upgrade\n")
	stateRoot := filepath.Join(h.home, ".local", "state", "gascity", "zcode")
	legacy := []string{
		h.sidPath("test-session"),
		filepath.Join(h.mirrorDir, "test-session#1"),
		filepath.Join(stateRoot, "homes", "test-session#1"),
	}
	for _, path := range legacy {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("name-only state missing before the upgrade: %v", err)
		}
	}

	h.resetLog()
	h.env["GC_SESSION_ID"] = "gcg-session-575a839d"
	h.env["GC_RUNTIME_EPOCH"] = "2"
	h.run("after the upgrade\n")
	if call := h.calls()[0]; !containsString(call, "--resume=sess_before_upgrade") {
		t.Fatalf("seat did not resume the conversation it inherited: %q", call)
	}
	if got := h.sid(); got != "sess_before_upgrade" {
		t.Fatalf("seat sid = %q, want the inherited sess_before_upgrade", got)
	}
	export := h.readExport("sess_before_upgrade")
	var prompts []string
	for _, message := range export.Messages {
		if message.Info.Role == "user" {
			prompts = append(prompts, message.Parts[0].Text)
		}
	}
	if want := []string{"before the upgrade", "after the upgrade"}; !equalStrings(prompts, want) {
		t.Fatalf("seat mirror prompts = %q, want the inherited history continued: %q", prompts, want)
	}
	// The CLI child's HOME followed too — its session database is what
	// --resume actually reattaches to.
	seatHome := filepath.Join(stateRoot, "homes", h.epochScope())
	data, err := os.ReadFile(filepath.Join(seatHome, "child-home"))
	if err != nil {
		t.Fatalf("CLI child did not run with the seat's HOME: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != seatHome {
		t.Fatalf("child HOME = %q, want %q", got, seatHome)
	}
	for _, path := range legacy {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("name-only state left behind after adoption: %s (%v)", path, err)
		}
	}
}

// A fresh seat re-seated into a closed sibling's slot shares the sibling's
// session name and epoch, and starts on its first generation. Name-only state
// of that name is the DEAD sibling's, not this seat's: adopting it would
// --resume the dead conversation and rekey the dead seat's transcript under
// the wrong bead. The fresh seat leaves it alone, and the sibling's transcript
// stays readable under the name-only scope its own bead falls back to.
func TestFreshSeatDoesNotAdoptAClosedSiblingsNameOnlyState(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_closed_sibling"})
	h.env["GC_RUNTIME_EPOCH"] = "1"
	h.run("the sibling speaks\n")

	h.resetLog()
	h.env["GC_SESSION_ID"] = "gcg-session-b2f5746a"
	h.env["STUB_SID"] = "sess_fresh_seat"
	h.run("the fresh seat speaks\n")
	for _, arg := range h.calls()[0] {
		if strings.HasPrefix(arg, "--resume=") {
			t.Fatalf("fresh seat resumed the closed sibling's conversation: %q", arg)
		}
	}
	if got := h.sid(); got != "sess_fresh_seat" {
		t.Fatalf("fresh seat sid = %q, want its own sess_fresh_seat", got)
	}
	if _, err := os.Stat(filepath.Join(h.mirrorDir, h.epochScope(), "sess_closed_sibling.json")); !os.IsNotExist(err) {
		t.Fatalf("closed sibling's mirror rekeyed under the fresh seat's scope: %v", err)
	}
	export := h.readExport("sess_fresh_seat")
	var prompts []string
	for _, message := range export.Messages {
		if message.Info.Role == "user" {
			prompts = append(prompts, message.Parts[0].Text)
		}
	}
	if want := []string{"the fresh seat speaks"}; !equalStrings(prompts, want) {
		t.Fatalf("fresh seat mirror prompts = %q, want only its own: %q", prompts, want)
	}

	// The sibling's bead never wrote a seat scope, so gc resolves its transcript
	// through the name-only scope (live root or archive). It must still be the
	// sibling's file, not the fresh seat's.
	sibling := sessionlog.FindZCodeSessionFileByScope(
		[]string{h.mirrorDir, h.archiveRoot()}, h.workDir, "test-session", "gcg-session-575a839d", "1")
	if filepath.Base(sibling) != "sess_closed_sibling.json" {
		t.Fatalf("closed sibling's transcript resolved to %q, want its own sess_closed_sibling.json", sibling)
	}
	// It is served from the archive: the live root the model browses carries
	// only the fresh seat's scope, and the sibling's sid and CLI state are gone.
	if want := filepath.Join(h.archiveRoot(), "test-session#1", "sess_closed_sibling.json"); sibling != want {
		t.Fatalf("closed sibling's transcript at %q, want archived at %q", sibling, want)
	}
	h.assertLiveScopes(h.epochScope())
	stateRoot := filepath.Join(h.home, ".local", "state", "gascity", "zcode")
	for _, gone := range []string{h.sidPath("test-session"), filepath.Join(stateRoot, "homes", "test-session#1")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("closed sibling's name-only state survived the seat's start: %s (%v)", gone, err)
		}
	}
}

// Name-only state at an epoch the seat is not on — a reset happened since the
// previous adapter wrote it — matches no per-seat sweep, so it lingered in the
// live tree forever. A seat-keyed start sweeps every name-only entry of its
// own session name: sids and CLI homes are dropped, mirrors are archived.
func TestSeatSweepsStaleNameOnlyStateOfItsName(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_epoch_four"})
	stateRoot := filepath.Join(h.home, ".local", "state", "gascity", "zcode")
	staleSid := filepath.Join(stateRoot, "sids", "test-session#3")
	staleHome := filepath.Join(stateRoot, "homes", "test-session#3")
	staleMirror := filepath.Join(h.mirrorDir, "test-session#3")
	for _, dir := range []string{filepath.Dir(staleSid), staleHome, staleMirror} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(staleSid, []byte("sess_old\n"), 0o600); err != nil {
		t.Fatalf("seed stale sid: %v", err)
	}
	if err := os.WriteFile(filepath.Join(staleHome, "child-home"), []byte(staleHome+"\n"), 0o644); err != nil {
		t.Fatalf("seed stale home: %v", err)
	}
	body := `{"info":{"id":"sess_old","directory":"` + filepath.ToSlash(h.workDir) + `"},"messages":[]}`
	if err := os.WriteFile(filepath.Join(staleMirror, "sess_old.json"), []byte(body), 0o644); err != nil {
		t.Fatalf("seed stale mirror: %v", err)
	}

	h.env["GC_SESSION_ID"] = "gcg-session-575a839d"
	h.env["GC_CONTINUATION_EPOCH"] = "4"
	h.env["GC_RUNTIME_EPOCH"] = "2"
	h.run("epoch four\n")
	for _, arg := range h.calls()[0] {
		if strings.HasPrefix(arg, "--resume=") {
			t.Fatalf("seat resumed a stale name-only conversation: %q", arg)
		}
	}
	for _, gone := range []string{staleSid, staleHome} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("stale name-only state survived: %s (%v)", gone, err)
		}
	}
	h.assertLiveScopes(h.epochScope())
	archived := filepath.Join(h.archiveRoot(), "test-session#3", "sess_old.json")
	if _, err := os.Stat(archived); err != nil {
		t.Fatalf("stale name-only transcript was destroyed rather than archived: %v", err)
	}
	// And it still resolves for the bead that wrote it, by its own scope.
	if got := sessionlog.FindZCodeSessionFileByScope(
		[]string{h.mirrorDir, h.archiveRoot()}, h.workDir, "test-session", "", "3"); got != archived {
		t.Fatalf("archived name-only transcript resolved to %q, want %q", got, archived)
	}
}

// Name-only scopes collide across beads: an earlier occupant of this session
// name was archived under the scope before a later one wrote a fresh live
// scope of the same name. Archiving the later one adds to the archived scope;
// it must not replace it, because the earlier bead's transcript has no other
// copy.
func TestArchiveMergesIntoAnAlreadyArchivedNameOnlyScope(t *testing.T) {
	t.Parallel()

	h := newHarness(t, map[string]string{"STUB_SID": "sess_epoch_four"})
	archivedScope := filepath.Join(h.archiveRoot(), "test-session#3")
	liveScope := filepath.Join(h.mirrorDir, "test-session#3")
	for _, dir := range []string{archivedScope, liveScope} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	mirror := func(id string) []byte {
		return []byte(`{"info":{"id":"` + id + `","directory":"` + filepath.ToSlash(h.workDir) + `"},"messages":[]}`)
	}
	if err := os.WriteFile(filepath.Join(archivedScope, "sess_earlier.json"), mirror("sess_earlier"), 0o644); err != nil {
		t.Fatalf("seed archived mirror: %v", err)
	}
	if err := os.WriteFile(filepath.Join(liveScope, "sess_later.json"), mirror("sess_later"), 0o644); err != nil {
		t.Fatalf("seed live mirror: %v", err)
	}

	h.env["GC_SESSION_ID"] = "gcg-session-575a839d"
	h.env["GC_CONTINUATION_EPOCH"] = "4"
	h.env["GC_RUNTIME_EPOCH"] = "2"
	h.run("epoch four\n")

	h.assertLiveScopes(h.epochScope())
	for _, name := range []string{"sess_earlier.json", "sess_later.json"} {
		if _, err := os.Stat(filepath.Join(archivedScope, name)); err != nil {
			t.Fatalf("archived scope lost %s: %v", name, err)
		}
	}
}

// A failed merge into an occupied archive slot must not take the live scope
// with it. Removing the source unconditionally meant one unwritable or full
// archive tree destroyed the only copy of a transcript, on exactly the I/O
// failure archiving exists to survive.
func TestArchiveKeepsTheLiveScopeWhenTheMergeCopyFails(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root ignores the permission bits this fault injection relies on")
	}

	h := newHarness(t, map[string]string{"STUB_SID": "sess_epoch_four"})
	archivedScope := filepath.Join(h.archiveRoot(), "test-session#3")
	liveScope := filepath.Join(h.mirrorDir, "test-session#3")
	for _, dir := range []string{archivedScope, liveScope} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	mirror := func(id string) []byte {
		return []byte(`{"info":{"id":"` + id + `","directory":"` + filepath.ToSlash(h.workDir) + `"},"messages":[]}`)
	}
	archived := filepath.Join(archivedScope, "sess_earlier.json")
	if err := os.WriteFile(archived, mirror("sess_earlier"), 0o644); err != nil {
		t.Fatalf("seed archived mirror: %v", err)
	}
	live := filepath.Join(liveScope, "sess_later.json")
	if err := os.WriteFile(live, mirror("sess_later"), 0o644); err != nil {
		t.Fatalf("seed live mirror: %v", err)
	}
	// Readable and searchable but not writable: the merge copy fails partway,
	// the way a full or root-owned archive tree does.
	if err := os.Chmod(archivedScope, 0o500); err != nil {
		t.Fatalf("chmod archived scope: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(archivedScope, 0o755) })

	h.env["GC_SESSION_ID"] = "gcg-session-575a839d"
	h.env["GC_CONTINUATION_EPOCH"] = "4"
	h.env["GC_RUNTIME_EPOCH"] = "2"
	h.run("epoch four\n")

	if _, err := os.Stat(live); err != nil {
		t.Fatalf("live transcript destroyed by a failed archive copy: %v", err)
	}
	if _, err := os.Stat(archived); err != nil {
		t.Fatalf("already-archived transcript lost: %v", err)
	}
	// The seat still started: a failed archive is a leak to report, not a
	// reason to strand the pane.
	if _, err := os.Stat(filepath.Join(h.mirrorDir, h.epochScope(), "sess_epoch_four.json")); err != nil {
		t.Fatalf("seat did not mirror its own turn after the failed archive: %v", err)
	}
}
