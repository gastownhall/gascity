//go:build windows

package main

import "os"

// fileOwnerUID reports no owner on Windows, where ownership is an ACL rather
// than a uid; the secure_file_priv checks skip uids and modes there.
func fileOwnerUID(_ os.FileInfo) (int, bool) {
	return 0, false
}

// fileOwnerGID reports no group on Windows, for the same reason.
func fileOwnerGID(_ os.FileInfo) (int, bool) {
	return 0, false
}
