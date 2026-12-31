//go:build windows

package fsys

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IsSymlinkPrivilegeError reports whether err says the process lacks the
// privilege to create a symbolic link (ERROR_PRIVILEGE_NOT_HELD). Windows
// returns it when Developer Mode is off and the shell is not elevated.
func IsSymlinkPrivilegeError(err error) bool {
	return errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD)
}

// IsDirJunction reports whether path, whose Lstat result is info, is an NTFS
// directory junction (a mount-point reparse point). Go reports a junction as
// os.ModeIrregular, not os.ModeSymlink, so callers that recognize their own
// links by mode must also ask this. Other reparse points that Go reports as
// irregular (cloud placeholders, dedup files) are not junctions.
func IsDirJunction(path string, info os.FileInfo) bool {
	if info == nil || info.Mode()&os.ModeIrregular == 0 {
		return false
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h) //nolint:errcheck // read-only query handle
	var tag struct {
		FileAttributes uint32
		ReparseTag     uint32
	}
	if err := windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo,
		(*byte)(unsafe.Pointer(&tag)), uint32(unsafe.Sizeof(tag))); err != nil {
		return false
	}
	return tag.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 &&
		tag.ReparseTag == windows.IO_REPARSE_TAG_MOUNT_POINT
}

// CheckDirJunctionTarget reports why CreateDirJunction would refuse target:
// it is not absolute, is not on a drive letter, or is too long. It does not
// touch the filesystem, so a caller replacing a link can check the new target
// before removing the old one.
func CheckDirJunctionTarget(target string) error {
	if !filepath.IsAbs(target) {
		return fmt.Errorf("junction target %q is not absolute", target)
	}
	target = filepath.Clean(target)
	if !hasDriveLetter(strings.TrimPrefix(target, `\\?\`)) {
		return fmt.Errorf("junction target %q is not on a drive letter: junctions need a local drive path", target)
	}
	if 8+junctionDataLen(junctionNames(target)) > windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE {
		return fmt.Errorf("junction target %q is too long", target)
	}
	return nil
}

// junctionNames returns the substitute and print names a junction to the
// clean path target stores.
func junctionNames(target string) (substituteName, printName []uint16) {
	return utf16.Encode([]rune(`\??\` + strings.TrimPrefix(target, `\\?\`))), utf16.Encode([]rune(target))
}

// junctionDataLen returns the reparse data length for the two names: four
// uint16 name offsets/lengths, then both names NUL-terminated.
func junctionDataLen(substituteName, printName []uint16) int {
	return 8 + len(substituteName)*2 + 2 + len(printName)*2 + 2
}

// CreateDirJunction creates a directory junction at link that points to the
// absolute directory target. Unlike a symbolic link, a junction needs no
// privilege, and it may point to another local volume, but not to a network
// (UNC) path. link must not exist.
// The target is not required to exist; a junction to a missing directory
// dangles the same way a symbolic link does.
func CreateDirJunction(target, link string) (err error) {
	if err := CheckDirJunctionTarget(target); err != nil {
		return err
	}
	target = filepath.Clean(target)
	substituteName, printName := junctionNames(target)

	// REPARSE_DATA_BUFFER for IO_REPARSE_TAG_MOUNT_POINT: an 8-byte header,
	// four uint16 name offsets/lengths, then both names NUL-terminated.
	subBytes := len(substituteName) * 2
	printBytes := len(printName) * 2
	dataLen := junctionDataLen(substituteName, printName)
	buf := make([]byte, 8+dataLen)
	le := binary.LittleEndian
	le.PutUint32(buf[0:], windows.IO_REPARSE_TAG_MOUNT_POINT)
	le.PutUint16(buf[4:], uint16(dataLen))
	le.PutUint16(buf[8:], 0)
	le.PutUint16(buf[10:], uint16(subBytes))
	le.PutUint16(buf[12:], uint16(subBytes+2))
	le.PutUint16(buf[14:], uint16(printBytes))
	off := 16
	for _, c := range substituteName {
		le.PutUint16(buf[off:], c)
		off += 2
	}
	off += 2
	for _, c := range printName {
		le.PutUint16(buf[off:], c)
		off += 2
	}

	if err := os.Mkdir(link, 0o755); err != nil {
		return fmt.Errorf("creating junction directory %q: %w", link, err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(link)
		}
	}()
	p, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return fmt.Errorf("encoding junction path %q: %w", link, err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return fmt.Errorf("opening junction directory %q: %w", link, err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // handle close after the ioctl decides the result
	var returned uint32
	if err := windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &buf[0], uint32(len(buf)), nil, 0, &returned, nil); err != nil {
		return fmt.Errorf("setting junction %q -> %q: %w", link, target, err)
	}
	return nil
}

// hasDriveLetter reports whether path's volume is a drive letter ("C:").
func hasDriveLetter(path string) bool {
	vol := filepath.VolumeName(path)
	if len(vol) != 2 || vol[1] != ':' {
		return false
	}
	letter := vol[0] | 0x20 // ASCII lower case
	return 'a' <= letter && letter <= 'z'
}

// maxJunctionHops bounds ResolveDirJunctions against junction cycles.
const maxJunctionHops = 64

// ResolveDirJunctions returns the absolute, clean path with every directory
// junction among its existing components replaced by the junction's
// target, so two spellings of one directory compare equal.
// filepath.EvalSymlinks leaves junctions in place. Components after the
// first missing one are kept as written. Volume mount points, whose target
// is a volume rather than a directory path, are left unresolved.
func ResolveDirJunctions(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	path = abs
	for hop := 0; hop < maxJunctionHops; hop++ {
		next, replaced, err := resolveFirstJunction(path)
		if err != nil || !replaced {
			return path, err
		}
		path = next
	}
	return "", fmt.Errorf("resolving junctions in %q: too many levels", path)
}

// resolveFirstJunction replaces the first junction component of the
// absolute path with its target.
func resolveFirstJunction(path string) (string, bool, error) {
	vol := filepath.VolumeName(path)
	parts := strings.Split(strings.Trim(path[len(vol):], `\`), `\`)
	cur := vol + `\`
	for i, part := range parts {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return path, false, nil
			}
			return "", false, err
		}
		if !IsDirJunction(cur, info) {
			continue
		}
		target, err := os.Readlink(cur)
		if err != nil {
			return "", false, err
		}
		if strings.HasPrefix(target, `\\?\`) || !filepath.IsAbs(target) {
			continue
		}
		return filepath.Join(append([]string{target}, parts[i+1:]...)...), true, nil
	}
	return path, false, nil
}
