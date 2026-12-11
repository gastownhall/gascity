//go:build !linux

package packman

import "fmt"

func processOwner(path string) (int, error) {
	return 0, fmt.Errorf("process owner unavailable for %s", path)
}
