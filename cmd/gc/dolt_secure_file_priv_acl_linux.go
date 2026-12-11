package main

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// posixACLAccessXattr is the extended attribute in which Linux keeps a file's
// POSIX access ACL. The kernel stores it only while the ACL holds an entry
// that the mode bits cannot show: a named user or group, or a mask.
const posixACLAccessXattr = "system.posix_acl_access"

// fileHasAccessACL reports whether path, not following a final symlink,
// carries a POSIX access ACL. Only "no such attribute" means it has none. Any
// other failure is an error, including a filesystem that does not support
// POSIX ACLs, since a network filesystem may enforce an ACL of its own there.
func fileHasAccessACL(path string) (bool, error) {
	_, err := unix.Lgetxattr(path, posixACLAccessXattr, nil)
	hasACL, err := accessACLFromLgetxattrErr(err)
	if err != nil {
		return false, fmt.Errorf("read %s of %s: %w", posixACLAccessXattr, path, err)
	}
	return hasACL, nil
}

// accessACLFromLgetxattrErr maps the error of an lgetxattr of
// system.posix_acl_access to whether the file carries an access ACL: none for
// ENODATA alone, and an error for every other errno.
func accessACLFromLgetxattrErr(err error) (bool, error) {
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, unix.ENODATA):
		return false, nil
	default:
		return false, err
	}
}
