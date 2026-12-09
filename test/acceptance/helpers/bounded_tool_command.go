package acceptancehelpers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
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
	// about 5x that: room for a worse host, still finite, and well inside the
	// 15 min a large bazel test is allowed, so a hung init fails its test
	// instead of hanging the target.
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

func boundedToolCommand(t *testing.T, timeout time.Duration, path string, args ...string) (*exec.Cmd, context.Context) {
	t.Helper()
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	cmd := exec.CommandContext(ctx, path, args...)
	prepareBoundedToolCommand(cmd)
	cmd.Cancel = func() error { return terminateBoundedToolCommand(cmd) }
	cmd.WaitDelay = time.Second
	t.Cleanup(func() {
		defer cancel()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Log(deadlineKillMessage(cmd.Args, timeout, time.Since(start)))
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
