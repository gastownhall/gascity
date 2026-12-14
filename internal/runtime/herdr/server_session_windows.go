//go:build windows

package herdr

import "syscall"

// serverSysProcAttr returns nil: Windows has no Unix sessions, so the herdr
// session server starts with the default process attributes.
func serverSysProcAttr() *syscall.SysProcAttr {
	return nil
}
