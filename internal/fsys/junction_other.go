//go:build !windows

package fsys

import (
	"errors"
	"os"
)

// IsSymlinkPrivilegeError reports whether err says the process lacks the
// privilege to create a symbolic link. Only Windows has such a privilege.
func IsSymlinkPrivilegeError(error) bool { return false }

// IsDirJunction reports whether path is a directory junction. Junctions exist
// only on Windows.
func IsDirJunction(string, os.FileInfo) bool { return false }

// CheckDirJunctionTarget is unsupported outside Windows.
func CheckDirJunctionTarget(string) error { return errors.ErrUnsupported }

// CreateDirJunction is unsupported outside Windows.
func CreateDirJunction(string, string) error { return errors.ErrUnsupported }

// ResolveDirJunctions returns path unchanged: junctions exist only on
// Windows.
func ResolveDirJunctions(path string) (string, error) { return path, nil }
