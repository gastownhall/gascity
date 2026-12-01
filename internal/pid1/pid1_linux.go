//go:build linux

package pid1

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// IsInit reports whether the calling process is PID 1 of its PID namespace.
func IsInit() bool {
	return os.Getpid() == 1
}

// Run starts spec's worker as the only child of the calling process, reaps
// every child the process adopts until the worker exits, and returns the
// worker's exit code. It returns 1, after writing the cause to spec.Stderr,
// when the worker cannot be started or reaping fails.
func Run(spec Spec) int {
	worker, err := os.StartProcess(spec.Path, spec.Args, &os.ProcAttr{
		Env:   spec.Env,
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
	})
	if err != nil {
		fmt.Fprintf(spec.Stderr, "gc: pid-1 init: starting %s: %v\n", spec.Path, err) //nolint:errcheck // best-effort diagnostic
		return 1
	}
	defer worker.Release() //nolint:errcheck // the worker is reaped below; Release only frees its handle
	status, err := reapUntil(worker.Pid)
	if err != nil {
		fmt.Fprintf(spec.Stderr, "gc: pid-1 init: %v\n", err) //nolint:errcheck // best-effort diagnostic
		return 1
	}
	return status.ExitStatus()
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
