//go:build !windows

package herdr

import "syscall"

// serverSysProcAttr starts the herdr session server as the leader of a new
// Unix session. herdr counts its server as a detached daemon only when
// getsid(0) == getpid() holds inside it (herdr src/platform/mod.rs
// current_process_is_detached_server_daemon); for a server that shares gc's
// session, herdr's remote attach (src/remote/restart_policy.rs) asks to restart
// it on every `herdr --remote … --session <name>`, and the restart kills every
// pane.
func serverSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
