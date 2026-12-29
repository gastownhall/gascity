//go:build !linux

package main

import "testing"

// hideProcessDescriptors does nothing where holder inspection goes through
// lsof; unknowableHolderSilentMode stalls lsof instead.
func hideProcessDescriptors() error { return nil }

// unknowableHolderSilentMode puts an lsof that outlives gc's inspection
// timeout first on PATH, so gc cannot determine which process holds the port.
func unknowableHolderSilentMode(t *testing.T) string {
	t.Helper()
	installStalledLsof(t)
	return silentDoltInspectable
}
