//go:build windows

package main

import (
	"io/fs"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/gastownhall/gascity/internal/platform/livefile"
)

// fileBasicInfo mirrors the Win32 FILE_BASIC_INFO that
// GetFileInformationByHandleEx(FileBasicInfo) fills in. x/sys/windows has the
// FileBasicInfo class and the call but not the struct. The four times are
// FILETIME values (100ns ticks since 1601) held as int64; the explicit pad
// makes the size 40 bytes on 386 and amd64 alike.
type fileBasicInfo struct {
	CreationTime   int64
	LastAccessTime int64
	LastWriteTime  int64
	ChangeTime     int64
	FileAttributes uint32
	_              uint32
}

// The mirror must be exactly FILE_BASIC_INFO's 40 bytes: each array length is
// a constant that overflows, and so stops the build, if the size differs
// either way.
var (
	_ [unsafe.Sizeof(fileBasicInfo{}) - 40]struct{}
	_ [40 - unsafe.Sizeof(fileBasicInfo{})]struct{}
)

// statContainmentFile reads path's identity, size and change times from one
// handle, following links. The handle asks for attribute access only and
// shares read, write and delete, so a file another process holds open (the
// Dolt server, a writer of the cleared note) does not make the stat fail;
// FILE_FLAG_BACKUP_SEMANTICS lets a directory (the database stamp) open. An
// open or query failure is a *fs.PathError, so errors.Is(err, fs.ErrNotExist)
// holds for a missing path, as it does for the unix stat. A path of 248 or
// more characters opens in the extended-length form; the *fs.PathError keeps
// the caller's own path.
//
// The times are LastWriteTime and ChangeTime. CreationTime is not used: it
// does not move when a file is rewritten, which the change-sensitive stamp
// exists to catch.
func statContainmentFile(path string) (containmentFileStat, error) {
	name, err := windows.UTF16PtrFromString(livefile.ExtendedLengthPath(path))
	if err != nil {
		return containmentFileStat{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return containmentFileStat{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	defer windows.CloseHandle(h) //nolint:errcheck // attribute-only handle

	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return containmentFileStat{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	var basic fileBasicInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo,
		(*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil {
		return containmentFileStat{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	return containmentFileStat{
		Dev:     uint64(info.VolumeSerialNumber),
		Ino:     uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow),
		Size:    int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow),
		MtimeNs: filetimeNanos(basic.LastWriteTime),
		CtimeNs: filetimeNanos(basic.ChangeTime),
	}, nil
}

// filetimeNanos converts a FILETIME held as int64 to nanoseconds since the
// Unix epoch.
func filetimeNanos(v int64) int64 {
	ft := windows.Filetime{LowDateTime: uint32(v), HighDateTime: uint32(v >> 32)}
	return ft.Nanoseconds()
}
