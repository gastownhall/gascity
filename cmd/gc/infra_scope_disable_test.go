package main

import (
	"errors"

	"github.com/gastownhall/gascity/internal/userscope"
)

// disableInfraScopeForTests makes infrastructure spawns run unscoped without
// probing the host's systemd user manager. TestMain calls it.
func disableInfraScopeForTests() {
	infraScope = &userscope.Wrapper{Probe: func(string) error {
		return errors.New("systemd user scopes disabled in tests")
	}}
}
