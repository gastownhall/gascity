package boxchannel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"
)

var (
	errOutputTooLarge = errors.New("output_too_large")
	errExecTimeout    = errors.New("exec timeout")
	errExecStart      = errors.New("exec start failed")
)

// execResult is a finished process: its exit status and captured streams.
type execResult struct {
	Exit int
	Out  []byte
	Err  []byte
}

// execOptions tunes runExec. The hooks exist so tests can observe the owned
// process group and control the cancellation grace without wall-clock waits.
type execOptions struct {
	outputCap   int
	cancelGrace time.Duration
	started     func(int)
	signalGroup func(int, os.Signal) error
	graceTimer  func(time.Duration) (<-chan time.Time, func())
}

// outputCapture collects stdout and stderr under one shared raw-byte budget.
// Bytes beyond the budget are dropped but still consumed, so the child is
// never blocked on a full pipe.
type outputCapture struct {
	mu        sync.Mutex
	remaining int
	overflow  bool
}

type captureStream struct {
	capture *outputCapture
	buffer  bytes.Buffer
}

func (s *captureStream) Write(data []byte) (int, error) {
	c := s.capture
	c.mu.Lock()
	defer c.mu.Unlock()
	keep := min(len(data), c.remaining)
	s.buffer.Write(data[:keep])
	c.remaining -= keep
	if keep < len(data) {
		c.overflow = true
	}
	return len(data), nil
}

// runExec runs argv without a shell, in its own process group. Canceling ctx
// sends TERM to the group, then KILL after cancelGrace; the child is always
// reaped before return. A nonzero exit is a result, not an error.
func runExec(ctx context.Context, argv []string, stdin []byte, options execOptions) (execResult, error) {
	if len(argv) == 0 || argv[0] == "" {
		return execResult{}, fmt.Errorf("%w: empty argv", errExecStart)
	}
	if ctx.Err() != nil {
		return execResult{}, fmt.Errorf("%w: canceled before start", errExecTimeout)
	}
	capture := &outputCapture{remaining: options.outputCap}
	stdout, stderr := &captureStream{capture: capture}, &captureStream{capture: capture}
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec // argv is the operation; there is no shell
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = ownProcessGroup()
	cmd.WaitDelay = options.cancelGrace
	if err := cmd.Start(); err != nil {
		return execResult{}, fmt.Errorf("%w: %w", errExecStart, err)
	}
	pid := cmd.Process.Pid
	if options.started != nil {
		options.started(pid)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()

	var waitErr error
	canceled := false
	select {
	case waitErr = <-waited:
	case <-ctx.Done():
		canceled = true
		waitErr = terminateGroup(pid, waited, options)
	}
	result := execResult{Out: stdout.buffer.Bytes(), Err: stderr.buffer.Bytes()}
	if cmd.ProcessState != nil {
		result.Exit = exitStatus(cmd.ProcessState)
	}
	switch {
	case canceled:
		return result, fmt.Errorf("%w: canceled", errExecTimeout)
	case capture.overflow:
		return result, errOutputTooLarge
	}
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) && !errors.Is(waitErr, exec.ErrWaitDelay) {
		return result, fmt.Errorf("waiting for exec: %w", waitErr)
	}
	return result, nil
}

// groupPollInterval is how often terminateGroup looks for descendants that
// outlived the child.
const groupPollInterval = 10 * time.Millisecond

// terminateGroup asks the owned process group to stop, escalates to KILL when
// the grace elapses, and returns once the child has been reaped and the rest
// of its group is gone or has been sent KILL.
func terminateGroup(pid int, waited <-chan error, options execOptions) error {
	signal := options.signalGroup
	if signal == nil {
		signal = signalProcessGroup
	}
	timer := options.graceTimer
	if timer == nil {
		timer = realGraceTimer
	}
	_ = signal(-pid, terminateSignal)
	expired, stop := timer(options.cancelGrace)
	defer stop()
	select {
	case err := <-waited:
		if !groupExits(pid, expired) {
			_ = signal(-pid, killSignal)
		}
		return err
	case <-expired:
	}
	_ = signal(-pid, killSignal)
	return <-waited
}

// groupExits reports whether the process group led by the reaped child pid
// empties before expired.
func groupExits(pid int, expired <-chan time.Time) bool {
	if !processGroupAlive(pid) {
		return true
	}
	ticker := time.NewTicker(groupPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-expired:
			return !processGroupAlive(pid)
		case <-ticker.C:
			if !processGroupAlive(pid) {
				return true
			}
		}
	}
}

func realGraceTimer(delay time.Duration) (<-chan time.Time, func()) {
	timer := time.NewTimer(delay)
	return timer.C, func() { timer.Stop() }
}
