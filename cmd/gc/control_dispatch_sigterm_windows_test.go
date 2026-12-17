//go:build windows

package main

// maybeRunControlDispatchSigtermChild is the Windows twin of the helper in
// control_dispatch_sigterm_test.go. The SIGTERM re-exec scenario it serves is
// unix-only (Windows stops a process tree through a Job Object instead), so
// there is no child mode to enter: TestMain's call is a no-op here.
func maybeRunControlDispatchSigtermChild() {}
