//go:build linux

package pid1

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// forwarded lists the signals the init passes on to its worker. Catching them
// also keeps the Go runtime's default action from ending PID 1, and with it
// the whole namespace, before the worker has shut down.
var forwarded = []os.Signal{
	syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM,
	syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGWINCH,
}

// IsInit reports whether the calling process is PID 1 of its PID namespace.
func IsInit() bool {
	return os.Getpid() == 1
}

// reapResult is the worker's wait status, or why reaping failed.
type reapResult struct {
	status syscall.WaitStatus
	err    error
}

// Run starts spec's worker as the only child of the calling process, reaps
// every child the process adopts until the worker exits, forwards each
// forwarded signal it receives to the worker once, and returns the worker's
// exit code, or 128 plus the signal that killed it. It returns 1, after writing the cause to spec.Stderr, when the
// worker cannot be started or reaping fails.
func Run(spec Spec) int {
	// Subscribe before the worker starts, so a signal that arrives meanwhile
	// waits in the buffer and is forwarded once the worker exists.
	signals := make(chan os.Signal, 32)
	signal.Notify(signals, forwarded...)
	defer signal.Stop(signals)

	// The worker gets its own process group, so a terminal's job-control
	// signals reach it once, directly, rather than also through the init's
	// forward. With a controlling terminal on stdin, that group becomes the
	// terminal's foreground group, as under `docker run -it`.
	tty := isControllingTerminal(0)
	worker, err := os.StartProcess(spec.Path, spec.Args, &os.ProcAttr{
		Env:   spec.Env,
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
		Sys:   &syscall.SysProcAttr{Setpgid: true, Foreground: tty, Ctty: 0},
	})
	if err != nil {
		fmt.Fprintf(spec.Stderr, "gc: pid-1 init: starting %s: %v\n", spec.Path, err) //nolint:errcheck // best-effort diagnostic
		return 1
	}
	defer worker.Release() //nolint:errcheck // the worker is reaped below; Release only frees its handle

	reaped := make(chan reapResult, 1)
	go func() {
		status, err := reapUntil(worker.Pid)
		reaped <- reapResult{status: status, err: err}
	}()
	for {
		select {
		case sig := <-signals:
			// The handle is a pidfd, so a forward that races the worker's
			// exit reports ErrProcessDone instead of hitting a reused pid.
			if err := worker.Signal(sig); err != nil && !errors.Is(err, os.ErrProcessDone) {
				fmt.Fprintf(spec.Stderr, "gc: pid-1 init: forwarding %v to worker %d: %v\n", sig, worker.Pid, err) //nolint:errcheck // best-effort diagnostic
			}
		case result := <-reaped:
			if result.err != nil {
				fmt.Fprintf(spec.Stderr, "gc: pid-1 init: %v\n", result.err) //nolint:errcheck // best-effort diagnostic
				return 1
			}
			return exitCode(result.status)
		}
	}
}

// exitCode maps the worker's wait status to the init's exit code: the
// worker's own code when it exited, 128 plus the signal number when a signal
// killed it, as shells and tini report it.
func exitCode(status syscall.WaitStatus) int {
	if status.Signaled() {
		return 128 + int(status.Signal())
	}
	return status.ExitStatus()
}

// isControllingTerminal reports whether fd is the caller's controlling
// terminal: only then does asking it for its foreground group succeed.
func isControllingTerminal(fd int) bool {
	_, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	return err == nil
}

// reapUntil reaps children of the calling process until it reaps workerPID,
// discarding every other child as an adopted orphan, and returns the
// worker's wait status.
func reapUntil(workerPID int) (syscall.WaitStatus, error) {
	for {
		var status syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &status, 0, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("reaping children while worker %d runs: %w", workerPID, err)
		}
		if pid == workerPID {
			return status, nil
		}
	}
}
