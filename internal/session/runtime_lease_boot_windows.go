//go:build windows

package session

import (
	"strconv"

	"github.com/gastownhall/gascity/internal/runtime/proctable"
)

// readBootID identifies this Windows boot by the creation time of its System
// process (proctable.CurrentBoot), which is stable across clock steps. It
// returns "" when that cannot be read, so no runtime lease takeover is
// immediate, as on a platform with no boot ID.
func readBootID() string {
	boot, err := proctable.CurrentBoot()
	if err != nil {
		return ""
	}
	return strconv.FormatInt(boot, 10)
}
