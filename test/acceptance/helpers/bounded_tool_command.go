package acceptancehelpers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	// acceptanceToolCommandTimeout bounds every external tool command a test
	// runs to assert something (bd show, bd list, a version probe).
	acceptanceToolCommandTimeout = 60 * time.Second

	// acceptanceSetupCommandTimeout bounds a one-time setup command (bd init,
	// database provisioning) that runs before the behavior under test and so
	// cannot be skipped or retried. On a loaded host those commands outrun the
	// per-assertion deadline: the inits killed on 2026-10-31 and 2026-12-09 ran
	// 60.2-61.0 s at a load average of about 100, peaking at 129 (ga-2y7do7uf).
	// The evidence is a lower bound only, since they were killed, so this is
	// about 5x that: room for a worse host, still finite. It fits inside the
	// 15 min of the large acceptance targets (//test/acceptance:*), where a hung
	// init fails its own test. It does not fit inside the 5 min of the medium
	// //test/acceptance/helpers:helpers_test: a hung init there (only
	// TestRealBdProvisionLeavesTheHostHomeAlone runs a real one) ends at the
	// target's timeout instead, as it did before this deadline existed. The kill
	// line boundedToolCommand logs carries the elapsed time, so the first hit
	// after this change says whether the host was slow or the init hung
	// (ga-2fscfnmk).
	acceptanceSetupCommandTimeout = 5 * time.Minute
)

// toolCommandTimeout is the deadline for a tool command with these arguments:
// the setup deadline for an init, the per-assertion deadline for the rest. The
// subcommand is the first argument, as for bd and dolt alike.
func toolCommandTimeout(args ...string) time.Duration {
	if len(args) > 0 && args[0] == "init" {
		return acceptanceSetupCommandTimeout
	}
	return acceptanceToolCommandTimeout
}

// deadlineKillMessage names the command a deadline killed and how long it ran,
// so a killed setup command reads as a slow host or a hang from the log alone.
func deadlineKillMessage(args []string, deadline, elapsed time.Duration) string {
	return fmt.Sprintf("%s was killed at its %s deadline (elapsed %s)", strings.Join(args, " "), deadline, elapsed.Round(time.Millisecond))
}

// toolCommandT is the part of *testing.T the bounded command helpers use, so a
// test can read back what they log.
type toolCommandT interface {
	Helper()
	Cleanup(func())
	Log(args ...any)
	Logf(format string, args ...any)
}

func boundedToolCommand(t *testing.T, timeout time.Duration, path string, args ...string) (*exec.Cmd, context.Context) {
	t.Helper()
	return newBoundedToolCommand(t, timeout, path, args...)
}

// newBoundedToolCommand is a command that its deadline stops and whose
// descendants the test's cleanup stops. The cleanup logs a kill only when the
// deadline ended a command still running: os/exec calls cmd.Cancel only then,
// so a command that exited, or never started, before the test outlived the
// deadline is not reported as killed.
func newBoundedToolCommand(t toolCommandT, timeout time.Duration, path string, args ...string) (*exec.Cmd, context.Context) {
	t.Helper()
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	cmd := exec.CommandContext(ctx, path, args...)
	prepareBoundedToolCommand(cmd)
	var cutOffAfter atomic.Int64 // nanoseconds from start; 0 until the deadline cut the command off
	cmd.Cancel = func() error {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			cutOffAfter.CompareAndSwap(0, max(1, int64(time.Since(start))))
		}
		return terminateBoundedToolCommand(cmd)
	}
	cmd.WaitDelay = time.Second
	t.Cleanup(func() {
		defer cancel()
		if elapsed := cutOffAfter.Load(); elapsed != 0 {
			t.Log(deadlineKillMessage(cmd.Args, timeout, time.Duration(elapsed)))
		}
		if cmd.Process == nil {
			return
		}
		var err error
		if cmd.ProcessState == nil {
			stopped := make(chan error, 1)
			go func() { stopped <- terminateBoundedToolCommand(cmd) }()
			_ = cmd.Wait()
			err = <-stopped
		} else {
			err = terminateBoundedToolCommand(cmd)
		}
		if err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Logf("stop descendants left by %s: %v", path, err)
		}
	})
	return cmd, ctx
}
