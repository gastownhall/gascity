//go:build windows

package main

import "os"

// fileOwnerUID reports no owner on Windows, where ownership is an ACL rather
// than a uid; verifyManagedDoltSecureFileDir skips the uid and mode checks there.
func fileOwnerUID(_ os.FileInfo) (int, bool) {
	return 0, false
}
