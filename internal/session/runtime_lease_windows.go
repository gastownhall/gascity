//go:build windows

package session

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// runtimeLeaseFileID returns the volume serial number and file index of the
// open lock file f, Windows' counterpart of a device and inode, and whether
// they could be read.
func runtimeLeaseFileID(f *os.File, _ os.FileInfo) (dev, ino uint64, ok bool) {
	var d windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &d); err != nil {
		return 0, 0, false
	}
	return uint64(d.VolumeSerialNumber), uint64(d.FileIndexHigh)<<32 | uint64(d.FileIndexLow), true
}

// runtimeLeaseLockOffset is the byte the lease's lock covers: 1 TiB, far past
// the end of any holder note the lock file holds. LockFileEx locks are
// mandatory, so a lock on byte 0 would make a contender's read of the holder
// note fail while the lease is held. Locking a byte no read or write reaches
// leaves the note readable through other handles, as flock does on unix.
const runtimeLeaseLockOffset = 1 << 40

// tryLockRuntimeNameFile takes f's exclusive lock without blocking. busy
// reports that another holder has it. The lock lives as long as f's handle.
func tryLockRuntimeNameFile(f *os.File) (busy bool, err error) {
	ov := windows.Overlapped{
		Offset:     uint32(runtimeLeaseLockOffset & 0xFFFFFFFF),
		OffsetHigh: uint32(runtimeLeaseLockOffset >> 32),
	}
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov)
	if err != nil {
		return errors.Is(err, windows.ERROR_LOCK_VIOLATION), err
	}
	return false, nil
}

// releaseRuntimeNameFileLock is a no-op: closing f releases its lock.
func releaseRuntimeNameFileLock(*os.File) {}
