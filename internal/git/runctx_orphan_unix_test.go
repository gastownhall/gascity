//go:build !windows

package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// installScriptGit puts a fake git first on PATH whose script is body.
func installScriptGit(t *testing.T, body string) {
	t.Helper()
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// reportOrphanPid is the script fragment a fake git runs right after
// "sleep 30 &" to publish the orphan's pid: it writes the pid to a temp file and
// renames it onto GC_TEST_READY_FILE, so the file appears already complete.
//
// A FIFO handoff is not safe here: when the fake git exits right after writing,
// the macOS kernel can restart the reader's blocked open (SIGCHLD wakes it) and
// drop the unread pid with the vanished writer, so the reopened read blocks
// forever. A rename needs no rendezvous between the two processes.
const reportOrphanPid = "echo $! > \"$GC_TEST_READY_FILE.tmp\"\n" +
	"mv -f \"$GC_TEST_READY_FILE.tmp\" \"$GC_TEST_READY_FILE\"\n"

// startOrphanFake installs a fake git running body, with GC_TEST_READY_FILE
// naming the file the script publishes its orphan pid through (reportOrphanPid).
// It returns that path; the orphan is killed at cleanup once its pid is there.
func startOrphanFake(t *testing.T, body string) string {
	t.Helper()
	ready := filepath.Join(t.TempDir(), "ready")
	installScriptGit(t, body)
	t.Setenv("GC_TEST_READY_FILE", ready)
	t.Cleanup(func() {
		if pid, err := readOrphanPid(ready); err == nil {
			killOrphan(pid)
		}
	})
	return ready
}

// readOrphanPid reads the pid the fake git published. The file is renamed into
// place, so it is either absent (an error wrapping os.ErrNotExist) or complete.
func readOrphanPid(pidFile string) (int, error) {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("orphan pid file %s holds %q, want a positive pid", pidFile, data)
	}
	return pid, nil
}

func killOrphan(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

// waitOrphanPid polls pidFile until the fake git has published its orphan pid.
func waitOrphanPid(t *testing.T, pidFile string) int {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.After(30 * time.Second)
	for {
		pid, err := readOrphanPid(pidFile)
		if err == nil {
			t.Cleanup(func() { killOrphan(pid) })
			return pid
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fake git reported a bad orphan pid: %v", err)
		}
		select {
		case <-ticker.C:
		case <-timeout:
			t.Fatal("fake git did not report its orphan pid within 30s")
		}
	}
}

// A ctx that carries a deadline must not leave runCtx waiting on a descendant
// that inherited the output pipe: the deadline kills git, then WaitDelay bounds
// the wait. The orphan lives 30s; the call must return in well under that.
func TestRunCtx_DeadlineBoundsWaitForPipeHoldingOrphanElapsed(t *testing.T) {
	pidFile := startOrphanFake(t,
		"sleep 30 &\n"+
			reportOrphanPid+
			"exec sleep 60\n")

	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := New(t.TempDir()).runCtx(ctx, "status")
		done <- err
	}()

	waitOrphanPid(t, pidFile)
	start := time.Now()
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("runCtx err = %v, want errors.Is(context.Canceled)", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("runCtx still waiting %s after cancel: a deadline-carrying ctx must bound the wait for a pipe holder", time.Since(start))
	}
	if elapsed := time.Since(start); elapsed >= 10*time.Second {
		t.Fatalf("runCtx returned %s after cancel, want under 10s (WaitDelay bound, orphan lives 30s)", elapsed)
	}
}

// Without a deadline runCtx keeps the plain exec behavior: it waits for the
// pipe holder, so a slow-but-finishing git (a helper still writing) is not
// truncated. The orphan holds the pipe for 4s after git itself has exited.
func TestRunCtx_WithoutDeadlineStillWaitsForPipeHolder(t *testing.T) {
	installScriptGit(t,
		"sleep 4 &\n"+
			"echo ok\n"+
			"exit 0\n")

	start := time.Now()
	out, err := New(t.TempDir()).runCtx(context.Background(), "status")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("runCtx: %v", err)
	}
	if !strings.Contains(out, "ok") {
		t.Fatalf("out = %q, want the script output", out)
	}
	if elapsed < 3*time.Second {
		t.Fatalf("runCtx returned after %s, want it to wait out the 4s pipe holder (no WaitDelay without a deadline)", elapsed)
	}
}

// A git that exits while a descendant still holds its output pipe is an
// incomplete probe even under a live ctx: WaitDelay expires, and
// DefaultBranchCtx must return that error rather than walk on to a guessed
// "main". The orphan lives 30s; the call must return in well under that.
func TestDefaultBranchCtx_PipeHeldAfterExitReturnsErrorNotMain(t *testing.T) {
	holdPipe := "sleep 30 &\n" + reportOrphanPid
	cases := []struct {
		name string
		body string
	}{
		{
			name: "symbolic-ref",
			body: "case \"$1\" in symbolic-ref) " + holdPipe + "exit 0 ;; esac\n" +
				"exit 1\n",
		},
		{
			name: "show-ref",
			body: "case \"$1\" in symbolic-ref) exit 1 ;; show-ref) " + holdPipe + "exit 0 ;; esac\n" +
				"exit 1\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pidFile := startOrphanFake(t, tc.body)
			ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
			defer cancel()

			start := time.Now()
			branch, err := New(t.TempDir()).DefaultBranchCtx(ctx)
			elapsed := time.Since(start)
			pid := waitOrphanPid(t, pidFile)

			if !errors.Is(err, exec.ErrWaitDelay) {
				t.Fatalf("DefaultBranchCtx = %q, %v; want errors.Is(exec.ErrWaitDelay)", branch, err)
			}
			if branch != "" {
				t.Fatalf("branch = %q, want empty: an incomplete probe must not fall back to a guessed main", branch)
			}
			if elapsed >= 10*time.Second {
				t.Fatalf("DefaultBranchCtx returned after %s, want under 10s (WaitDelay bound, orphan lives 30s)", elapsed)
			}
			if err := syscall.Kill(pid, 0); err != nil {
				t.Fatalf("orphan %d gone when DefaultBranchCtx returned (%v): the pipe was not still held", pid, err)
			}
		})
	}
}

// A clone runs git outside runCtx, so it needs the same bound: a transport
// helper that outlives the git the deadline killed must not hold Clone open.
func TestClone_DeadlineBoundsWaitForPipeHoldingOrphan(t *testing.T) {
	pidCh := startOrphanFake(t,
		"sleep 30 &\n"+
			"echo $! > \"$GC_TEST_READY_FIFO\"\n"+
			"exec sleep 60\n")

	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Clone(ctx, "https://example.invalid/x.git", filepath.Join(t.TempDir(), "dst"), CloneOptions{})
	}()

	waitOrphanPid(t, pidCh)
	start := time.Now()
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Clone succeeded after its context was cancelled")
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("Clone still waiting %s after cancel: a deadline-carrying ctx must bound the wait for a pipe holder", time.Since(start))
	}
	if elapsed := time.Since(start); elapsed >= 10*time.Second {
		t.Fatalf("Clone returned %s after cancel, want under 10s (WaitDelay bound, orphan lives 30s)", elapsed)
	}
}
