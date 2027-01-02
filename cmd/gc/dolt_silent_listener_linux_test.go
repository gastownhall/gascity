//go:build linux

package main

import (
	"testing"

	"golang.org/x/sys/unix"
)

// hideProcessDescriptors makes /proc/<pid>/fd unreadable to other processes
// of the same user while leaving the command line and start time readable.
func hideProcessDescriptors() error {
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}

// unknowableHolderSilentMode returns the silent listener mode under which gc
// cannot determine which process holds the port.
func unknowableHolderSilentMode(*testing.T) string {
	return silentDoltUninspectable
}
