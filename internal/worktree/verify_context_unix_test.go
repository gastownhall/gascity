//go:build unix

package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	// blockEveryGitCall and blockNoGitCall are the two non-positional values of
	// installScriptedGit's block argument.
	blockEveryGitCall = 0
	blockNoGitCall    = -1

	// blockedGitBound is well above what a bounded VerifyContext takes and
	// below the fake git's sleep, so only a call that waited the sleep out
	// exceeds it.
	blockedGitBound = 5 * time.Second
)

// installScriptedGit puts a fake git first on PATH. It appends each call's argv
// to a log and hands the call to the real git, except call number block
// (1-based), or every call for blockEveryGitCall, which execs sleep so a kill
// reaps the sleeper directly. With signalParent set, a blocked call first sends
// SIGUSR1 to the test process. It returns a reader of the logged calls.
func installScriptedGit(t *testing.T, block int, signalParent bool) func() []string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("LookPath(git): %v", err)
	}
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git-calls.log")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> \"$GC_TEST_GIT_LOG\"\n" +
		"if [ \"$GC_TEST_GIT_BLOCK\" -ne 0 ] && [ \"$(wc -l < \"$GC_TEST_GIT_LOG\")\" -ne \"$GC_TEST_GIT_BLOCK\" ]; then\n" +
		"  exec \"$GC_TEST_REAL_GIT\" \"$@\"\n" +
		"fi\n" +
		"if [ -n \"$GC_TEST_GIT_SIGNAL\" ]; then kill -s USR1 \"$PPID\"; fi\n" +
		"exec sleep 10\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	signalValue := ""
	if signalParent {
		signalValue = "1"
	}
	t.Setenv("GC_TEST_GIT_LOG", logPath)
	t.Setenv("GC_TEST_GIT_BLOCK", fmt.Sprint(block))
	t.Setenv("GC_TEST_GIT_SIGNAL", signalValue)
	t.Setenv("GC_TEST_REAL_GIT", realGit)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		t.Helper()
		data, err := os.ReadFile(logPath)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			t.Fatalf("read fake git log: %v", err)
		}
		return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	}
}

// ensureManagedWorktree publishes a managed worktree and returns the spec that
// verifies it.
func ensureManagedWorktree(t *testing.T) Spec {
	t.Helper()
	repo, base := initTestRepo(t)
	root := t.TempDir()
	spec := managedSpec(repo, root, filepath.Join(root, "gc-test"), "work/gc-test", base)
	if _, err := Ensure(spec); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	return spec
}

// requireUnansweredProbe requires that err reports a probe cut short by want,
// not a verdict about the worktree.
func requireUnansweredProbe(t *testing.T, rep Report, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("VerifyContext err = %v, want errors.Is(%v)", err, want)
	}
	if !strings.Contains(err.Error(), "git probe did not complete") {
		t.Errorf("VerifyContext err = %q, want it to say the probe did not complete", err)
	}
	for _, verdict := range []string{"not a git repository", "not inside a git repository", "HEAD is detached", "different repository", "not a worktree root"} {
		if strings.Contains(err.Error(), verdict) {
			t.Errorf("VerifyContext err = %q, must not carry the %q verdict", err, verdict)
		}
	}
	if !reflect.DeepEqual(rep, Report{}) {
		t.Errorf("VerifyContext report = %+v, want the zero report", rep)
	}
}

// An already-canceled ctx makes every git probe fail at once. IsRepo collapses
// that failure to false, which must not surface as "not a git repository".
func TestVerifyContextCanceledIsNotANotARepositoryVerdict(t *testing.T) {
	repo, base := initTestRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	runGit(t, repo, "worktree", "add", "-b", "feat", wt, base)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	rep, err := VerifyContext(ctx, Spec{RepoDir: repo, Path: wt, Branch: "feat"})

	requireUnansweredProbe(t, rep, err, context.Canceled)
}

// A git that never answers is cut off by the ctx deadline.
func TestVerifyContextDeadlineBoundsABlockedGit(t *testing.T) {
	spec := ensureManagedWorktree(t)
	calls := installScriptedGit(t, blockEveryGitCall, false)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()

	rep, err := VerifyContext(ctx, spec)

	if elapsed := time.Since(start); elapsed > blockedGitBound {
		t.Errorf("VerifyContext took %s, want it bounded by the deadline", elapsed)
	}
	requireUnansweredProbe(t, rep, err, context.DeadlineExceeded)
	if len(calls()) == 0 {
		t.Error("the fake git saw no call")
	}
}

// Every git subprocess a managed verification runs is bounded by the ctx: each
// one in turn is made to hang, and the fake cancels the ctx once it does.
func TestVerifyContextBoundsEveryGitCall(t *testing.T) {
	spec := ensureManagedWorktree(t)
	var all []string
	t.Run("record", func(t *testing.T) {
		calls := installScriptedGit(t, blockNoGitCall, false)
		if _, err := VerifyContext(context.Background(), spec); err != nil {
			t.Fatalf("VerifyContext: %v", err)
		}
		all = calls()
	})
	if len(all) == 0 {
		t.Fatal("a managed verification ran no git call")
	}

	for i, argv := range all {
		t.Run(fmt.Sprintf("%02d %s", i+1, argv), func(t *testing.T) {
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGUSR1)
			defer stop()
			calls := installScriptedGit(t, i+1, true)
			start := time.Now()

			rep, err := VerifyContext(ctx, spec)

			if elapsed := time.Since(start); elapsed > blockedGitBound {
				t.Errorf("VerifyContext took %s: git %s is not bounded by ctx", elapsed, argv)
			}
			if got := len(calls()); got < i+1 {
				t.Fatalf("fake git saw %d calls, want to reach call %d", got, i+1)
			}
			requireUnansweredProbe(t, rep, err, context.Canceled)
		})
	}
}

// A live ctx leaves a real verdict alone.
func TestVerifyContextStillReportsAGenuineNonRepository(t *testing.T) {
	repo, _ := initTestRepo(t)
	plain := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	for name, tc := range map[string]struct {
		spec Spec
		want string
	}{
		"path":     {Spec{RepoDir: repo, Path: plain, Branch: "feat"}, "path exists but is not inside a git repository"},
		"repo dir": {Spec{RepoDir: plain, Path: plain, Branch: "feat"}, "is not a git repository"},
	} {
		_, err := VerifyContext(ctx, tc.spec)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: VerifyContext err = %v, want %q", name, err, tc.want)
		}
	}
}
