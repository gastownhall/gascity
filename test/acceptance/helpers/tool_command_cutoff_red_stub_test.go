//go:build unix

package acceptancehelpers

// RED scaffolding (removed in GREEN): the seam the cutoff tests need, carrying
// the behavior boundedToolCommand has today, so those tests compile and fail on
// the defect instead of on a missing symbol (ga-2fscfnmk).

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

type toolCommandT interface {
	Helper()
	Cleanup(func())
	Log(args ...any)
	Logf(format string, args ...any)
}

func newBoundedToolCommand(t toolCommandT, timeout time.Duration, path string, args ...string) (*exec.Cmd, context.Context) {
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
		if cmd.ProcessState == nil {
			stopped := make(chan error, 1)
			go func() { stopped <- terminateBoundedToolCommand(cmd) }()
			_ = cmd.Wait()
			<-stopped
		} else if err := terminateBoundedToolCommand(cmd); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Logf("stop descendants left by %s: %v", path, err)
		}
	})
	return cmd, ctx
}
