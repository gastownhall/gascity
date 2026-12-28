//go:build !windows

package main

import (
	"os"
	"syscall"
)

// fileOwnerUID returns the uid that owns info's file.
func fileOwnerUID(info os.FileInfo) (int, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(stat.Uid), true
}

// fileOwnerGID returns the gid of the group that owns info's file.
func fileOwnerGID(info os.FileInfo) (int, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(stat.Gid), true
}
