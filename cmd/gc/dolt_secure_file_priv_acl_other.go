//go:build !linux

package main

import (
	"fmt"
	"runtime"
)

// fileHasAccessACL fails off Linux: gc reads POSIX ACLs only through Linux's
// system.posix_acl_access attribute, so elsewhere it cannot tell that a
// directory has no ACL.
func fileHasAccessACL(path string) (bool, error) {
	return false, fmt.Errorf("gc cannot read the ACL of %s on %s", path, runtime.GOOS)
}
