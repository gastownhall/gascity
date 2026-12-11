package boxchannel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
)

// Supervise runs argv as the box's one child and returns its exit status. The
// child's argv, stdout and stderr pass through byte for byte. A signal read
// from signals is forwarded to the child unchanged; canceling ctx asks the
// child to terminate. A child killed by a signal reports 128 plus the signal
// number. Supervise never starts a second child, and the child's own status is
// the only status it returns: reaping orphans is the PID-1 init's job.
func Supervise(ctx context.Context, argv []string, stdout, stderr io.Writer, signals <-chan os.Signal) (int, error) {
	if len(argv) == 0 || argv[0] == "" {
		return 2, errors.New("supervising child: no child command after --")
	}
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec // the child command is the operator-supplied workload
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Start(); err != nil {
		return 127, fmt.Errorf("starting supervised child %q: %w", argv[0], err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	done := ctx.Done()
	for {
		select {
		case err := <-waited:
			return childStatus(cmd, err)
		case sig := <-signals:
			// The child may already have exited; its status arrives next.
			_ = cmd.Process.Signal(sig)
		case <-done:
			done = nil
			_ = cmd.Process.Signal(terminateSignal)
		}
	}
}

// childStatus maps the result of waiting for the child to an exit status.
func childStatus(cmd *exec.Cmd, waitErr error) (int, error) {
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		return 1, fmt.Errorf("waiting for supervised child: %w", waitErr)
	}
	return exitStatus(cmd.ProcessState), nil
}
