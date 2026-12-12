package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"golang.org/x/sys/unix"
)

// The tags and the version of a POSIX ACL as Linux stores it in
// system.posix_acl_access (include/uapi/linux/posix_acl_xattr.h,
// include/uapi/linux/posix_acl.h). Entries are little-endian.
const (
	posixACLXattrVersion = 2
	posixACLTagUserObj   = 0x01
	posixACLTagUser      = 0x02
	posixACLTagGroupObj  = 0x04
	posixACLTagMask      = 0x10
	posixACLTagOther     = 0x20
	posixACLUndefinedID  = ^uint32(0)
)

// shellGetfattrHost defines no getfattr for the shell harness: it runs the one
// PATH finds, if any. It lives here because only the Linux ACL tests use it;
// in the !windows shell test file it is unused on darwin and fails lint.
const shellGetfattrHost = ""

// Permissions of the named-user entry the tests add.
const (
	posixACLSearch          = 0o1
	posixACLReadWriteSearch = 0o7
)

// aclNamedUserForTest is the user the test ACLs name: nobody, as the reviewers'
// setfacl -m u:nobody:... reproductions did.
const aclNamedUserForTest = 65534

// setNamedUserACLForTest gives directory dir the POSIX access ACL that
// setfacl -m u:<uid>:<perm> <dir> stores: an entry granting user uid perm
// (rwx bits) beside the owner, group and other entries of dir's mode, and a
// mask equal to its group permission, so the mode does not change. It skips
// the test where dir cannot carry such an ACL.
func setNamedUserACLForTest(t *testing.T, dir string, uid uint32, perm uint16) {
	t.Helper()
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	mode := uint16(info.Mode().Perm())
	entries := []struct {
		tag, perm uint16
		id        uint32
	}{
		{posixACLTagUserObj, (mode >> 6) & 7, posixACLUndefinedID},
		{posixACLTagUser, perm, uid},
		{posixACLTagGroupObj, (mode >> 3) & 7, posixACLUndefinedID},
		{posixACLTagMask, (mode >> 3) & 7, posixACLUndefinedID},
		{posixACLTagOther, mode & 7, posixACLUndefinedID},
	}
	value := binary.LittleEndian.AppendUint32(nil, posixACLXattrVersion)
	for _, e := range entries {
		value = binary.LittleEndian.AppendUint16(value, e.tag)
		value = binary.LittleEndian.AppendUint16(value, e.perm)
		value = binary.LittleEndian.AppendUint32(value, e.id)
	}
	switch err := unix.Lsetxattr(dir, posixACLAccessXattr, value, 0); {
	case err == nil:
	case errors.Is(err, unix.EOPNOTSUPP):
		t.Skipf("the filesystem of %s does not support POSIX ACLs: %v", dir, err)
	case errors.Is(err, unix.EINVAL):
		t.Skipf("uid %d cannot be named in an ACL here (not mapped in this user namespace): %v", uid, err)
	default:
		t.Fatalf("set the POSIX ACL of %s: %v", dir, err)
	}
}

// TestFileHasAccessACLReadsLinuxPOSIXACLs pins gc's ACL check to the
// attribute Linux keeps: a directory without an ACL has none, one with a
// named-user entry has one, and a path gc cannot read is an error, never "no
// ACL".
func TestFileHasAccessACLReadsLinuxPOSIXACLs(t *testing.T) {
	root := t.TempDir()
	plain := filepath.Join(root, "plain")
	withACL := filepath.Join(root, "acl")
	mkdirMode(t, plain, 0o775)
	mkdirMode(t, withACL, 0o775)
	setNamedUserACLForTest(t, withACL, aclNamedUserForTest, posixACLReadWriteSearch)

	if has, err := fileHasAccessACL(plain); err != nil || has {
		t.Fatalf("fileHasAccessACL(%s) = %v, %v; want false, nil", plain, has, err)
	}
	if has, err := fileHasAccessACL(withACL); err != nil || !has {
		t.Fatalf("fileHasAccessACL(%s) = %v, %v; want true, nil", withACL, has, err)
	}
	if has, err := fileHasAccessACL(filepath.Join(root, "missing")); err == nil {
		t.Fatalf("fileHasAccessACL of a missing directory = %v, nil; want an error", has)
	}
}

// TestAccessACLFromLgetxattrErr pins how gc reads lgetxattr's answer for
// system.posix_acl_access: an attribute is an ACL, only ENODATA means none,
// and any other errno, a filesystem without POSIX ACL support included, is an
// error, never "no ACL".
func TestAccessACLFromLgetxattrErr(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		wantACL bool
		wantErr bool
	}{
		{name: "attribute present", err: nil, wantACL: true},
		{name: "no such attribute", err: unix.ENODATA},
		{name: "filesystem without POSIX ACLs", err: unix.EOPNOTSUPP, wantErr: true},
		{name: "permission denied", err: unix.EACCES, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			has, err := accessACLFromLgetxattrErr(tc.err)
			if has != tc.wantACL || (err != nil) != tc.wantErr {
				t.Fatalf("accessACLFromLgetxattrErr(%v) = %v, %v; want %v, error %v", tc.err, has, err, tc.wantACL, tc.wantErr)
			}
			if tc.wantErr && !errors.Is(err, tc.err) {
				t.Fatalf("accessACLFromLgetxattrErr(%v) error %v does not wrap the errno", tc.err, err)
			}
		})
	}
}

// managedDoltACLCase is one real-filesystem layout for the ACL rule: the
// user's directory acl, in its user-private group, gets a named-user ACL
// entry granting perm, and the refusal then names refusedAt.
type managedDoltACLCase struct {
	name string
	// layout creates the directories below base and returns the user's
	// directory that gets the ACL, the directory the refusal names, and the
	// directory the city goes in.
	layout func(t *testing.T, base string) (acl, refusedAt, below string)
	perm   uint16
}

// managedDoltACLCases are the reviewers' two reproductions: a named-user write
// ACL on the user's 0775 directory, and a named-user search ACL on the user's
// 0750 home above a 0777 directory that the home would otherwise hide.
var managedDoltACLCases = []managedDoltACLCase{
	{
		name: "named-user write ACL on the user's 0775 directory",
		layout: func(t *testing.T, base string) (string, string, string) {
			projects := filepath.Join(base, "projects")
			mkdirMode(t, projects, 0o775)
			return projects, projects, projects
		},
		perm: posixACLReadWriteSearch,
	},
	{
		name: "named-user search ACL on the user's 0750 home above a 0777 directory",
		layout: func(t *testing.T, base string) (string, string, string) {
			home := filepath.Join(base, "home")
			mkdirMode(t, home, 0o750)
			shared := filepath.Join(home, "shared")
			mkdirMode(t, shared, 0o777)
			return home, shared, shared
		},
		perm: posixACLSearch,
	},
}

// TestWriteManagedDoltConfigFileUserPrivateGroupAncestorPOSIXACL runs gc's
// writer over real directories with real ACLs; only ownership is faked, and
// the ACL check is gc's own. The layout passes until the ACL is set.
func TestWriteManagedDoltConfigFileUserPrivateGroupAncestorPOSIXACL(t *testing.T) {
	for _, tc := range managedDoltACLCases {
		t.Run(tc.name, func(t *testing.T) {
			acl, refusedAt, below := tc.layout(t, nonPrivateTempDir(t))
			gid := fileGroupForTest(t, acl)
			fakeManagedDoltOwners(t, map[string]fakeManagedDoltDirOwner{filepath.Base(acl): {ownedByUser: true, gid: gid}}, gid, nil)
			managedDoltSecureFileHasAccessACL = fileHasAccessACL
			configPath := filepath.Join(below, "city", "dolt", "dolt-config.yaml")
			write := func() error {
				return writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
			}
			if err := write(); err != nil {
				t.Fatalf("writeManagedDoltConfigFile without an ACL: %v", err)
			}

			setNamedUserACLForTest(t, acl, aclNamedUserForTest, tc.perm)
			err := write()
			wantLooseAncestorRefusal(t, err, refusedAt)
			if refusedAt == acl && !strings.Contains(err.Error(), fmt.Sprintf("its group (gid %d) is your user-private group, but it carries a POSIX ACL", gid)) {
				t.Fatalf("refusal %q does not say that the ACL takes the user-private-group exception away", err)
			}
		})
	}
}

// TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestorPOSIXACL is the shell
// twin over the same directories. The harness's getfattr reports no ACL, so the
// layout passes until the ACL is set; then the "+" that ls -l prints refuses
// it. Where ls prints no "+", as BusyBox ls does, the host's own getfattr
// decides: it reads the ACL, or it is missing and the walk cannot check the
// directory. Either way the layout is refused.
func TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestorPOSIXACL(t *testing.T) {
	_, lookErr := exec.LookPath("getfattr")
	hostHasGetfattr := lookErr == nil
	for _, tc := range managedDoltACLCases {
		t.Run(tc.name, func(t *testing.T) {
			acl, refusedAt, below := tc.layout(t, nonPrivateTempDir(t))
			gid := fileGroupForTest(t, acl)
			configFile := shellConfigFixture(t, below)
			dataDir := filepath.Join(below, "data")
			out, status := runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(acl, gid))
			wantShellConfigWriterConfined(t, out, status, configFile)
			if err := os.Remove(configFile); err != nil {
				t.Fatal(err)
			}

			setNamedUserACLForTest(t, acl, aclNamedUserForTest, tc.perm)
			aclNote := fmt.Sprintf("its group (gid %d) is your user-private group, but it carries a POSIX ACL", gid)
			out, status = runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(acl, gid))
			wantShellConfigWriterRefusal(t, out, status, configFile, refusedAt)
			if refusedAt == acl && !strings.Contains(out, aclNote) {
				t.Fatalf("refusal does not say that the ACL takes the user-private-group exception away:\n%s", out)
			}

			out, status = runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetupACL(acl, gid, shellACLMarkHidden, shellGetfattrHost))
			wantShellConfigWriterRefusal(t, out, status, configFile, refusedAt)
			note := fmt.Sprintf("its group (gid %d) is your user-private group, but gc-beads-bd could not check it for a POSIX ACL", gid)
			if hostHasGetfattr {
				note = aclNote
			}
			if refusedAt == acl && !strings.Contains(out, note) {
				t.Fatalf("with an ls that marks no ACL (host getfattr: %v), refusal does not say %q:\n%s", hostHasGetfattr, note, out)
			}
		})
	}
}
