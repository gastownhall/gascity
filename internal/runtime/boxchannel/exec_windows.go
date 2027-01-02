//go:build windows

package boxchannel

import (
	"errors"
	"os"
	"syscall"
)

var (
	terminateSignal os.Signal = os.Interrupt
	killSignal      os.Signal = os.Kill
)

// ownProcessGroup has no effect on Windows; the box agent targets Linux
// containers and only needs to compile elsewhere.
func ownProcessGroup() *syscall.SysProcAttr { return nil }

// signalProcessGroup is unsupported on Windows.
func signalProcessGroup(_ int, _ os.Signal) error {
	return errors.New("process-group signals are not supported on this platform")
}

// processGroupAlive is always false on Windows, which has no process groups here.
func processGroupAlive(_ int) bool { return false }

func exitStatus(state *os.ProcessState) int { return state.ExitCode() }
