package fsys

import "os"

// IsSymlinkOrJunction reports whether path, whose Lstat result is info, is a
// symbolic link or a Windows directory junction.
func IsSymlinkOrJunction(path string, info os.FileInfo) bool {
	return info != nil && (info.Mode()&os.ModeSymlink != 0 || IsDirJunction(path, info))
}
