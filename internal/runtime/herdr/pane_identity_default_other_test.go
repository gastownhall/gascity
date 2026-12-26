//go:build !windows

package herdr

import "errors"

func init() {
	processIdentity = func(int) (string, error) {
		return "", errors.New("herdr tests: process identity is stubbed; use stubProcessIdentity")
	}
}
