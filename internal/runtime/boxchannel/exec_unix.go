//go:build !windows

package boxchannel

import (
	"os"
	"syscall"
)

var (
	terminateSignal os.Signal = syscall.SIGTERM
	killSignal      os.Signal = syscall.SIGKILL
)

// ownProcessGroup puts the child in a new process group so cancellation can
// signal it and everything it spawned without touching the box agent.
func ownProcessGroup() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

// signalProcessGroup signals the group named by a negative target pid.
func signalProcessGroup(target int, sig os.Signal) error {
	number, ok := sig.(syscall.Signal)
	if !ok {
		return syscall.EINVAL
	}
	return syscall.Kill(target, number)
}

// exitStatus maps a finished process to a shell-style status: a signaled
// child reports 128 plus the signal number.
func exitStatus(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return state.ExitCode()
}
