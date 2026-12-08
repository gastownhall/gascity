package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// managedDoltSecureFileDirName is the directory, beside the generated
// dolt-config.yaml, that the managed server's secure_file_priv names: the only
// directory its SQL may read files from (LOAD_FILE, LOAD DATA INFILE) or write
// them to (SELECT ... INTO OUTFILE / INTO DUMPFILE).
//
// Dolt's default secure_file_priv is "", which lets those statements reach any
// path the server process can. gc never reads or writes a file through SQL, so
// the managed server confines them to this private, otherwise empty directory.
// The variable is read-only from SQL and sql-server has no flag for it, so the
// config file is the one place to set it. It sits next to the config (the pack
// state dir), never inside data_dir, so the server cannot mistake it for a
// database.
const managedDoltSecureFileDirName = "dolt-sql-files"

// managedDoltSecureFileCurrentUID and managedDoltSecureFileOwnerUID are
// package-level so tests can exercise the ownership refusal without running as
// another user.
var (
	managedDoltSecureFileCurrentUID = os.Getuid
	managedDoltSecureFileOwnerUID   = fileOwnerUID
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
//   - it is a real directory (not a symlink) owned by the current user, mode
//     0700 (a looser mode on gc's own directory is tightened);
//   - no ancestor is writable by group or other without the sticky bit, unless
//     a private ancestor above it (owned by the current user, no group/other
//     search permission) already keeps every other user out of the subtree.
func prepareManagedDoltSecureFileDir(configPath, dataDir string) (string, error) {
	absConfig, err := filepath.Abs(configPath)
	if err != nil {
		return "", fmt.Errorf("resolve secure_file_priv directory: %w", err)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(absConfig))
	if err != nil {
		return "", fmt.Errorf("resolve secure_file_priv directory: %w", err)
	}
	dir := filepath.Join(parent, managedDoltSecureFileDirName)
	if dataDir != "" {
		if within, err := managedDoltPathWithin(dir, dataDir); err != nil {
			return "", fmt.Errorf("resolve secure_file_priv directory: %w", err)
		} else if within {
			return "", fmt.Errorf("refusing secure_file_priv directory %s: it is inside the Dolt data_dir %s", dir, dataDir)
		}
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return "", fmt.Errorf("create secure_file_priv directory: %w", err)
	}
	if err := verifyManagedDoltSecureFileDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// verifyManagedDoltSecureFileDir checks dir and its ancestors as described on
// prepareManagedDoltSecureFileDir.
func verifyManagedDoltSecureFileDir(dir string) error {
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
	return verifyManagedDoltSecureFileAncestors(dir, uid)
}

// verifyManagedDoltSecureFileAncestors walks the ancestors of dir from the
// root down. A group- or other-writable ancestor without the sticky bit lets
// another user replace the subtree that holds dir, so it is refused, unless a
// higher ancestor is private to the current user, which keeps every other user
// from reaching it at all.
func verifyManagedDoltSecureFileAncestors(dir string, uid int) error {
	var ancestors []string
	for p := filepath.Dir(dir); ; p = filepath.Dir(p) {
		ancestors = append(ancestors, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	for i := len(ancestors) - 1; i >= 0; i-- {
		p := ancestors[i]
		info, err := os.Lstat(p)
		if err != nil {
			return fmt.Errorf("verify secure_file_priv ancestor %s: %w", p, err)
		}
		mode := info.Mode()
		if owner, ok := managedDoltSecureFileOwnerUID(info); ok && owner == uid && mode.Perm()&0o011 == 0 {
			return nil
		}
		if mode.Perm()&0o022 != 0 && mode&os.ModeSticky == 0 {
			return fmt.Errorf("refusing secure_file_priv directory %s: ancestor %s is writable by group or other (mode %s) without the sticky bit; remove group/other write permission from it", dir, p, mode.Perm())
		}
	}
	return nil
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
