//go:build linux

package pid1

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/testutil"
)

// roleEnv selects the role a re-executed test binary plays: "init" marks
// itself a child subreaper and calls Run on a worker, "worker:<kind>" is that
// worker. A subreaper stands in for PID 1: it adopts the orphans of its
// descendants the way PID 1 adopts every orphan of its namespace, so the
// tests exercise Run without a PID namespace and the test binary's own
// children never enter the reaper's scope.
const roleEnv = "GC_PID1_TEST_ROLE"

// TestMain runs a helper role in place of the tests when roleEnv is set.
func TestMain(m *testing.M) {
	role := os.Getenv(roleEnv)
	switch {
	case role == "":
		os.Exit(m.Run())
	case role == "init":
		os.Exit(runInitRole())
	case strings.HasPrefix(role, "worker:"):
		os.Exit(runWorkerRole(strings.TrimPrefix(role, "worker:")))
	default:
		fmt.Fprintf(os.Stderr, "unknown %s=%q\n", roleEnv, role)
		os.Exit(2)
	}
}

// workerKindEnv carries the worker kind from the test through the init.
const workerKindEnv = "GC_PID1_TEST_WORKER"

func runInitRole() int {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		fmt.Fprintf(os.Stderr, "PR_SET_CHILD_SUBREAPER: %v\n", err)
		return 2
	}
	env := withEnv(os.Environ(), roleEnv, "worker:"+os.Getenv(workerKindEnv))
	return Run(Spec{Path: os.Args[0], Args: []string{os.Args[0]}, Env: env, Stderr: os.Stderr})
}

// withEnv returns env with key set to value, replacing any earlier value:
// getenv reads the first of duplicate entries.
func withEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return append(out, key+"="+value)
}

func runWorkerRole(kind string) int {
	switch kind {
	case "orphans":
		return workerOrphans()
	case "execwait":
		return workerExecWait()
	case "signals":
		return workerSignals()
	case "exit7":
		fmt.Printf("pid %d\n", os.Getpid())
		return 7
	case "sigkill":
		fmt.Printf("pid %d\n", os.Getpid())
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	default:
		fmt.Fprintf(os.Stderr, "unknown worker kind %q\n", kind)
		return 2
	}
}

// orphanCount is how many orphans a churning worker creates.
const orphanCount = 25

// workerOrphans releases orphanCount short-lived children the way bd
// releases its send-metrics flusher, waits until every one has exited,
// reports "ready" and stays alive until its stdin closes, so the test can
// inspect the init's children while the init still runs.
func workerOrphans() int {
	pids := make([]int, 0, orphanCount)
	for range orphanCount {
		pid, err := releaseOrphan("sleep 0.05")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		pids = append(pids, pid)
	}
	deadline := time.Now().Add(10 * time.Second)
	for _, pid := range pids {
		for processRuns(pid) {
			if time.Now().After(deadline) {
				fmt.Fprintf(os.Stderr, "orphan %d still runs\n", pid)
				return 2
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

// execWaitRuns is how many children a waiting worker runs and waits on.
const execWaitRuns = 200

// workerExecWait runs execWaitRuns children through os/exec while orphans
// it keeps releasing are reaped by the init, and fails unless every Wait
// returns the child's own exit status 3.
func workerExecWait() int {
	stop := make(chan struct{})
	churned := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				churned <- nil
				return
			default:
			}
			if _, err := releaseOrphan("true"); err != nil {
				churned <- err
				return
			}
		}
	}()
	failures := 0
	for i := range execWaitRuns {
		err := exec.Command("sh", "-c", "exit 3").Run()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
			failures++
			fmt.Fprintf(os.Stderr, "run %d: Wait = %v, want exit status 3\n", i, err)
		}
	}
	close(stop)
	if err := <-churned; err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if failures > 0 {
		return 1
	}
	return 0
}

// forwardedSignals are the signals the init forwards to its worker.
var forwardedSignals = []syscall.Signal{
	syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM,
	syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGWINCH,
}

// workerSignals prints "got <n>" for every forwarded signal it receives.
// When its stdin closes it waits briefly for late duplicates, then prints
// "count <n>=<times>" for each forwarded signal and exits.
func workerSignals() int {
	received := make(chan os.Signal, 64)
	notify := make([]os.Signal, 0, len(forwardedSignals))
	for _, sig := range forwardedSignals {
		notify = append(notify, sig)
	}
	signal.Notify(received, notify...)
	counts := map[syscall.Signal]int{}
	var mu sync.Mutex
	go func() {
		for sig := range received {
			n := sig.(syscall.Signal)
			mu.Lock()
			counts[n]++
			mu.Unlock()
			fmt.Printf("got %d\n", n)
		}
	}()
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	for _, sig := range forwardedSignals {
		fmt.Printf("count %d=%d\n", sig, counts[sig])
	}
	return 0
}

// releaseOrphan runs script in the background of a shell that exits at once,
// so the script's process is orphaned and adopted by the nearest subreaper,
// and returns its pid.
func releaseOrphan(script string) (int, error) {
	out, err := exec.Command("sh", "-c", "("+script+") </dev/null >/dev/null 2>&1 & echo $!").Output()
	if err != nil {
		return 0, fmt.Errorf("releasing orphan: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("orphan pid %q: %w", out, err)
	}
	return pid, nil
}

// procStat returns the state and parent pid of pid from /proc/<pid>/stat.
func procStat(pid int) (state string, ppid int, ok bool) {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", 0, false
	}
	// The command name is parenthesized and may hold spaces; fields after
	// its closing parenthesis are state, then ppid.
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return "", 0, false
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 2 {
		return "", 0, false
	}
	ppid, err = strconv.Atoi(fields[1])
	if err != nil {
		return "", 0, false
	}
	return fields[0], ppid, true
}

// processRuns reports whether pid exists and has not exited.
func processRuns(pid int) bool {
	state, _, ok := procStat(pid)
	return ok && state != "Z" && state != "X"
}

// zombieChildren lists the zombie children of parent.
func zombieChildren(parent int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var zombies []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		if state, ppid, ok := procStat(pid); ok && ppid == parent && state == "Z" {
			zombies = append(zombies, pid)
		}
	}
	return zombies
}

// initHelper is a running init helper whose worker is of one kind.
type initHelper struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  <-chan string
	stderr *syncBuffer
}

// syncBuffer is a bytes.Buffer safe for the concurrent writes of exec's
// stderr copier and the test's reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// lineTimeout bounds how long the test waits for one worker line.
const lineTimeout = 10 * time.Second

// startInit starts an init helper whose worker is of kind. The helper leads
// a process group of its own, so a test can signal that group the way a
// terminal signals its foreground group without reaching the test binary.
func startInit(t *testing.T, kind string) *initHelper {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = withEnv(withEnv(bazeltest.HelperProcessEnv(os.Environ()), roleEnv, "init"), workerKindEnv, kind)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting init helper: %v", err)
	}
	lines := make(chan string)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	h := &initHelper{cmd: cmd, stdin: stdin, lines: lines, stderr: stderr}
	t.Cleanup(func() {
		_ = stdin.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return h
}

// expectLine reads the worker's next stdout line and fails unless it is want.
func (h *initHelper) expectLine(t *testing.T, want string) {
	t.Helper()
	select {
	case got, ok := <-h.lines:
		if !ok {
			t.Fatalf("worker ended before printing %q\nstderr:\n%s", want, h.stderr)
		}
		if got != want {
			t.Fatalf("worker printed %q, want %q\nstderr:\n%s", got, want, h.stderr)
		}
	case <-time.After(lineTimeout):
		t.Fatalf("worker did not print %q within %v\nstderr:\n%s", want, lineTimeout, h.stderr)
	}
}

// nextLine returns the worker's next stdout line.
func (h *initHelper) nextLine(t *testing.T) string {
	t.Helper()
	select {
	case line, ok := <-h.lines:
		if !ok {
			t.Fatalf("worker ended before printing a line\nstderr:\n%s", h.stderr)
		}
		return line
	case <-time.After(lineTimeout):
		t.Fatalf("worker printed nothing within %v\nstderr:\n%s", lineTimeout, h.stderr)
	}
	return ""
}

// finish closes the worker's stdin and returns the init's exit code.
func (h *initHelper) finish(t *testing.T) int {
	t.Helper()
	_ = h.stdin.Close()
	for line := range h.lines {
		t.Logf("worker: %s", line)
	}
	err := h.cmd.Wait()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("waiting for init helper: %v", err)
	}
	return exitErr.ExitCode()
}

// Orphans adopted by the init are reaped as they exit: once every orphan the
// worker released has exited, none of the init's children stays a zombie.
func TestRunReapsAdoptedOrphans(t *testing.T) {
	h := startInit(t, "orphans")
	h.expectLine(t, "ready")
	initPID := h.cmd.Process.Pid
	var zombies []int
	for deadline := time.Now().Add(testutil.GoroutineRaceTimeout); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if zombies = zombieChildren(initPID); len(zombies) == 0 {
			break
		}
	}
	if len(zombies) > 0 {
		t.Fatalf("init %d left %d adopted orphans as zombies after %v: %v", initPID, len(zombies), testutil.GoroutineRaceTimeout, zombies)
	}
	if code := h.finish(t); code != 0 {
		t.Fatalf("init exit code = %d, want 0\nstderr:\n%s", code, h.stderr)
	}
}

// The init's reaping never takes an exit status from the worker's own
// os/exec children: while orphans churn, every Wait sees its child's status.
func TestRunWorkerExecWaitKeepsExitStatus(t *testing.T) {
	h := startInit(t, "execwait")
	if code := h.finish(t); code != 0 {
		t.Fatalf("init exit code = %d, want 0: a worker Wait lost its child's status\nstderr:\n%s", code, h.stderr)
	}
}

// Every signal the init forwards reaches the worker exactly once.
func TestRunForwardsEachSignalOnce(t *testing.T) {
	h := startInit(t, "signals")
	h.expectLine(t, "ready")
	for _, sig := range forwardedSignals {
		if err := h.cmd.Process.Signal(sig); err != nil {
			t.Fatalf("signaling init with %v: %v", sig, err)
		}
		h.expectLine(t, fmt.Sprintf("got %d", sig))
	}
	_ = h.stdin.Close()
	for _, sig := range forwardedSignals {
		h.expectLine(t, fmt.Sprintf("count %d=1", sig))
	}
	if code := h.finish(t); code != 0 {
		t.Fatalf("init exit code = %d, want 0\nstderr:\n%s", code, h.stderr)
	}
}

// A signal sent to the init's process group, the way a terminal delivers
// Ctrl-C to its foreground group, reaches the worker once: the worker leads a
// process group of its own, so the init's forward is its only way in.
func TestRunForwardsGroupSignalOnce(t *testing.T) {
	h := startInit(t, "signals")
	h.expectLine(t, "ready")
	initPID := h.cmd.Process.Pid
	sent := []syscall.Signal{syscall.SIGINT, syscall.SIGTERM}
	for _, sig := range sent {
		if err := syscall.Kill(-initPID, sig); err != nil {
			t.Fatalf("signaling init process group %d with %v: %v", initPID, sig, err)
		}
		h.expectLine(t, fmt.Sprintf("got %d", sig))
	}
	_ = h.stdin.Close()
	for _, sig := range forwardedSignals {
		want := 0
		if slices.Contains(sent, sig) {
			want = 1
		}
		h.expectLine(t, fmt.Sprintf("count %d=%d", sig, want))
	}
	if code := h.finish(t); code != 0 {
		t.Fatalf("init exit code = %d, want 0\nstderr:\n%s", code, h.stderr)
	}
}

// The init exits only once its worker has, with the worker's exit code, or
// 128 plus the signal that killed the worker.
func TestRunPropagatesExitCodeAndSignal(t *testing.T) {
	for _, tc := range []struct {
		kind string
		want int
	}{
		{kind: "exit7", want: 7},
		{kind: "sigkill", want: 128 + int(syscall.SIGKILL)},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := startInit(t, tc.kind)
			var workerPID int
			if _, err := fmt.Sscanf(h.nextLine(t), "pid %d", &workerPID); err != nil {
				t.Fatalf("reading worker pid: %v", err)
			}
			if code := h.finish(t); code != tc.want {
				t.Fatalf("init exit code = %d, want %d\nstderr:\n%s", code, tc.want, h.stderr)
			}
			if processRuns(workerPID) {
				t.Fatalf("worker %d still runs after the init exited", workerPID)
			}
		})
	}
}

// A worker that cannot start leaves no reaper behind: Run reports the cause
// and the external-init remedy and fails rather than carry on.
func TestRunStartFailureReportsRemedy(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-gc")
	var stderr bytes.Buffer
	code := Run(Spec{Path: missing, Args: []string{missing, "supervisor", "run"}, Env: os.Environ(), Stderr: &stderr})
	if code == 0 {
		t.Fatalf("Run with a missing executable returned 0")
	}
	for _, want := range []string{missing, "no such file or directory", "docker run --init", "tini"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), want)
		}
	}
}
