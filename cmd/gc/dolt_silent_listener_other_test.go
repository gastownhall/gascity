//go:build !linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// hideProcessDescriptors does nothing where holder inspection goes through
// lsof; unknowableHolderSilentMode stalls lsof instead.
func hideProcessDescriptors() error { return nil }

// unknowableHolderSilentMode puts an lsof that outlives gc's inspection
// timeout first on PATH, so gc cannot determine which process holds the port.
func unknowableHolderSilentMode(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatalf("write stalled lsof: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return silentDoltInspectable
}
