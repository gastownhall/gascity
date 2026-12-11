//go:build linux

package packman

import (
	"fmt"
	"os"
	"syscall"
)

func processOwner(path string) (int, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("owner unavailable for %s", path)
	}
	return int(stat.Uid), nil
}
