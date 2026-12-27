//go:build unix

package scripts_test

import (
	"os"
	"syscall"
)

// writeFixtureFile is os.WriteFile for a fixture file a test later execs. It
// holds syscall.ForkLock for reading across the whole open, write and close.
//
// Tests run in parallel inside one process and fork helper commands. A fork
// that lands while this file's write descriptor is open gives its child a copy
// of that descriptor until the child's exec closes it, and an exec of this file
// in that window fails with ETXTBSY ("Text file busy"). Go's fork path takes
// ForkLock for writing around the fork itself (syscall.forkExec), so no fork
// can overlap a read-held interval: every child is created either before the
// file was opened or after it was closed, and holds no writable descriptor.
//
// Renaming the written file does not remove an inherited descriptor, because
// the child still holds the same inode; the exclusion has to cover the write.
//
// The read lock covers only these file-system calls and is released on every
// return path. Nothing here starts a process, runs a callback or takes
// ForkLock again, which is what keeps a waiting writer from deadlocking it.
func writeFixtureFile(path string, data []byte, perm os.FileMode) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, data, perm)
}
