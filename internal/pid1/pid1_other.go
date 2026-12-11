//go:build !linux

package pid1

import "fmt"

// IsInit reports whether the calling process is PID 1 of its PID namespace.
// gc acts as an init only on Linux, so it is always false here.
func IsInit() bool {
	return false
}

// Run is unsupported off Linux; it writes why to spec.Stderr and returns 1.
// IsInit is false here, so gc never calls it.
func Run(spec Spec) int {
	fmt.Fprintf(spec.Stderr, "gc: pid-1 init: unsupported platform\n") //nolint:errcheck // best-effort diagnostic
	return 1
}
