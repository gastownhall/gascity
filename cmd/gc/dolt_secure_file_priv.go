package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// managedDoltSecureFileDirName is the private directory, beside the generated
// dolt-config.yaml, that holds the managed server's secure_file_priv
// directory (managedDoltSecureFileSubdirName) and nothing else.
//
// secure_file_priv names the only directory the server's SQL may read files
// from (LOAD_FILE, LOAD DATA INFILE) or write them to (SELECT ... INTO OUTFILE
// / INTO DUMPFILE). Dolt's default is "", which lets those statements reach
// any path the server process can. gc never reads or writes a file through
// SQL, so the managed server confines them to an empty directory. The variable
// is read-only from SQL and sql-server has no flag for it, so the config file
// is the one place to set it. It sits next to the config (the pack state dir),
// never inside data_dir, so the server cannot mistake it for a database.
//
// secure_file_priv names a child of this directory rather than the directory
// itself because Dolt checks INTO OUTFILE, INTO DUMPFILE and LOAD DATA INFILE
// paths with a plain string-prefix match: "<dir>.x" passes as well as
// "<dir>/x". Every path with the child's prefix stays inside this private
// parent.
const managedDoltSecureFileDirName = "dolt-sql-files"

// managedDoltSecureFileSubdirName is the directory, inside
// managedDoltSecureFileDirName, that the managed server's secure_file_priv
// names.
const managedDoltSecureFileSubdirName = "files"

// These are package-level so tests can exercise the ownership, group and ACL
// rules without running as another user, editing the account databases or
// relying on the filesystem's ACL support.
var (
	managedDoltSecureFileCurrentUID       = os.Getuid
	managedDoltSecureFileOwnerUID         = fileOwnerUID
	managedDoltSecureFileOwnerGID         = fileOwnerGID
	managedDoltSecureFileUserPrivateGroup = lookupUserPrivateGroup
	managedDoltSecureFileHasAccessACL     = fileHasAccessACL
)

// prepareManagedDoltSecureFileDir creates (if needed) and verifies the
// managed server's secure_file_priv directory for the config at configPath and
// returns the absolute path to write into the config.
//
// It fails closed: a directory gc cannot verify as private is an error, and the
// caller must not start the server, rather than start one with unconfined SQL
// file access. The checks:
//   - the path is absolute, with symlinked ancestors resolved, so the value the
//     server reads cannot be redirected by swapping an ancestor link later;
//   - it is not inside data_dir;
//   - the directory and its parent (managedDoltSecureFileDirName) are real
//     directories (not symlinks) owned by the current user, mode 0700 (a
//     looser mode on gc's own directories is tightened);
//   - no ancestor of the parent lets another user replace the subtree below it
//     (verifyManagedDoltSecureFileAncestors).
func prepareManagedDoltSecureFileDir(configPath, dataDir string) (string, error) {
	absConfig, err := filepath.Abs(configPath)
	if err != nil {
		return "", fmt.Errorf("resolve secure_file_priv directory: %w", err)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(absConfig))
	if err != nil {
		return "", fmt.Errorf("resolve secure_file_priv directory: %w", err)
	}
	root := filepath.Join(parent, managedDoltSecureFileDirName)
	if dataDir != "" {
		if within, err := managedDoltPathWithin(root, dataDir); err != nil {
			return "", fmt.Errorf("resolve secure_file_priv directory: %w", err)
		} else if within {
			return "", fmt.Errorf("refusing secure_file_priv directory %s: it is inside the Dolt data_dir %s", root, dataDir)
		}
	}
	if err := prepareManagedDoltPrivateDir(root); err != nil {
		return "", err
	}
	if err := verifyManagedDoltSecureFileAncestors(root, managedDoltSecureFileCurrentUID()); err != nil {
		return "", err
	}
	dir := filepath.Join(root, managedDoltSecureFileSubdirName)
	if err := prepareManagedDoltPrivateDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// prepareManagedDoltPrivateDir creates dir (mode 0700) unless it exists, and
// verifies that it is a real directory, not a symlink, owned by the current
// user, tightening a looser mode to 0700.
func prepareManagedDoltPrivateDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return fmt.Errorf("create secure_file_priv directory: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("verify secure_file_priv directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing secure_file_priv directory %s: it is a symlink", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing secure_file_priv directory %s: not a directory", dir)
	}
	if runtime.GOOS == "windows" {
		// Unix mode bits and uids do not describe Windows ACLs; the directory
		// is still a real, non-symlink directory gc created.
		return nil
	}
	uid := managedDoltSecureFileCurrentUID()
	if owner, ok := managedDoltSecureFileOwnerUID(info); !ok || owner != uid {
		return fmt.Errorf("refusing secure_file_priv directory %s: not owned by the current user (uid %d)", dir, uid)
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("restrict secure_file_priv directory %s to 0700: %w", dir, err)
		}
	}
	return nil
}

// verifyManagedDoltSecureFileAncestors walks the ancestors of dir from the
// root down. An ancestor that another user can write, without the sticky bit,
// lets that user replace the subtree that holds dir, so it is refused. The
// walk ends, accepted, at the first ancestor private to the current user (one
// it owns that no other user can enter), since no other user reaches anything
// below that.
//
// Group permission counts as the user's own when the directory is the user's,
// belongs to the user's user-private group (lookupUserPrivateGroup) and
// carries no POSIX ACL (managedDoltAncestorTrust.groupDenial). Debian, Ubuntu
// and Fedora pair such groups with umask 002, so a 0775 directory the user
// made, or a 0750 home, is as closed to other users as a 0755 or 0700 one.
func verifyManagedDoltSecureFileAncestors(dir string, uid int) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	var ancestors []string
	for p := filepath.Dir(dir); ; p = filepath.Dir(p) {
		ancestors = append(ancestors, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	trust := newManagedDoltAncestorTrust(uid)
	for i := len(ancestors) - 1; i >= 0; i-- {
		p := ancestors[i]
		info, err := os.Lstat(p)
		if err != nil {
			return fmt.Errorf("verify secure_file_priv ancestor %s: %w", p, err)
		}
		private, loose, groupDenial := trust.classify(p, info)
		if private {
			return nil
		}
		if loose {
			return looseAncestorError(dir, p, info.Mode(), groupDenial)
		}
	}
	return nil
}

// managedDoltAncestorTrust is who the ancestor walk counts as the current
// user: its uid, and its user-private group when it has one.
type managedDoltAncestorTrust struct {
	uid        int
	privateGID int
	// noPrivateGID says why the user has no user-private group gc can vouch
	// for; nil when privateGID is that group.
	noPrivateGID error
}

func newManagedDoltAncestorTrust(uid int) managedDoltAncestorTrust {
	gid, err := managedDoltSecureFileUserPrivateGroup(uid)
	return managedDoltAncestorTrust{uid: uid, privateGID: gid, noPrivateGID: err}
}

// classify reports whether ancestor p (info) is private to the user (it owns
// it, and no other user can enter it) and whether it is loose (another user
// can replace its entries: writable by others, without the sticky bit). For
// the user's own directory, groupDenial says why its group permission does
// not count as the user's own; it is nil when it does.
func (t managedDoltAncestorTrust) classify(p string, info os.FileInfo) (private, loose bool, groupDenial error) {
	mode := info.Mode()
	owned := t.ownedByUser(info)
	if owned {
		groupDenial = t.groupDenial(p, info)
	}
	userGroup := owned && groupDenial == nil
	private = owned && mode&0o001 == 0 && (mode&0o010 == 0 || userGroup)
	writable := mode&0o002 != 0 || (mode&0o020 != 0 && !userGroup)
	loose = writable && mode&os.ModeSticky == 0
	return private, loose, groupDenial
}

func (t managedDoltAncestorTrust) ownedByUser(info os.FileInfo) bool {
	owner, ok := managedDoltSecureFileOwnerUID(info)
	return ok && owner == t.uid
}

// groupDenial returns nil when the group permission of the user's directory p
// counts as the user's own, and otherwise why it does not. It counts only when
// p belongs to the user's user-private group and gc has read that p carries no
// POSIX ACL. Under an ACL the group permission bits are the ACL mask: the most
// that any user or group the ACL names may get, so they no longer describe
// that group alone.
func (t managedDoltAncestorTrust) groupDenial(p string, info os.FileInfo) error {
	gid, ok := managedDoltSecureFileOwnerGID(info)
	switch {
	case !ok:
		return errors.New("gc cannot read its group")
	case t.noPrivateGID != nil:
		return fmt.Errorf("its group (gid %d) counts only if it is your user-private group, and gc found none: %w", gid, t.noPrivateGID)
	case gid != t.privateGID:
		return fmt.Errorf("its group (gid %d) is not your user-private group (gid %d)", gid, t.privateGID)
	}
	hasACL, err := managedDoltSecureFileHasAccessACL(p)
	if err != nil {
		return fmt.Errorf("its group (gid %d) is your user-private group, but gc could not check it for a POSIX ACL: %w", gid, err)
	}
	if hasACL {
		return fmt.Errorf("its group (gid %d) is your user-private group, but it carries a POSIX ACL, which can give other users that group permission", gid)
	}
	return nil
}

// looseAncestorError is the refusal for dir's loose ancestor p (mode). When
// only group write refused the user's own directory, groupDenial says why that
// group permission did not count as the user's own.
func looseAncestorError(dir, p string, mode os.FileMode, groupDenial error) error {
	groupNote := ""
	if groupDenial != nil && mode&0o002 == 0 {
		groupNote = "; " + groupDenial.Error()
	}
	return fmt.Errorf("refusing secure_file_priv directory %s: ancestor %s is writable by group or other without the sticky bit (mode %s)%s; remove that write permission (chmod go-w %s) or make a directory above it private to you (chmod 700)", dir, p, mode.Perm(), groupNote, p)
}

// managedDoltPathWithin reports whether path is root or inside it, comparing
// symlink-resolved forms when root exists.
func managedDoltPathWithin(path, root string) (bool, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false, err
	}
	if resolved, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = resolved
	}
	rel, err := filepath.Rel(absRoot, path)
	if err != nil {
		return false, nil
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))), nil
}

// managedDoltYAMLString renders s as a YAML double-quoted scalar that survives
// Dolt's config-file environment interpolation, which expands ${VAR} and turns
// $$ into $ before the YAML is parsed.
func managedDoltYAMLString(s string) string {
	return strings.ReplaceAll(strconv.Quote(s), "$", "$$")
}
