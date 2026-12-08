//go:build windows

package runtimecontract

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// hostPIDLiveness reports whether pid is a live host process the caller can
// open. Windows has no signal 0: a process the caller is denied access to is
// reported as another user's (or an elevated) process, not as live, and any
// other failure to observe it fails the probe rather than passing it.
func hostPIDLiveness(pid int) (Status, string) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	switch {
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		return StatusFail, fmt.Sprintf("agent_pid %d is no process on this host (a pid from another pid namespace?)", pid)
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return StatusFail, fmt.Sprintf("agent_pid %d belongs to another user (access denied)", pid)
	case err != nil:
		return StatusFail, fmt.Sprintf("agent_pid %d: %v", pid, err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	ev, werr := windows.WaitForSingleObject(h, 0)
	switch {
	case werr != nil:
		return StatusFail, fmt.Sprintf("agent_pid %d: %v", pid, werr)
	case ev == uint32(windows.WAIT_OBJECT_0):
		return StatusFail, fmt.Sprintf("agent_pid %d is no process on this host (it has exited)", pid)
	case ev != uint32(windows.WAIT_TIMEOUT):
		return StatusFail, fmt.Sprintf("agent_pid %d: unexpected wait result %d", pid, ev)
	}
	return StatusPass, fmt.Sprintf("agent_pid %d is a live host process of the caller's user", pid)
}
