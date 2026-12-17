//go:build !windows

package main

import "golang.org/x/sys/unix"

// statContainmentFile reads path's identity and change times with stat(2),
// following links. x/sys/unix, not os.Stat, the way statBdBinaryFile
// (bd_inventory_trust_unix.go) reads a binary's identity: os.FileInfo does
// not carry the inode or the status-change time portably.
func statContainmentFile(path string) (containmentFileStat, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return containmentFileStat{}, err
	}
	return containmentFileStat{
		Dev:     uint64(st.Dev), //nolint:unconvert // Darwin's field is signed int32.
		Ino:     st.Ino,
		Size:    st.Size,
		MtimeNs: st.Mtim.Nano(),
		CtimeNs: st.Ctim.Nano(),
	}, nil
}
