//go:build windows

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

var (
	nativeFakeBdOnce sync.Once
	nativeFakeBdPath string
	nativeFakeBdErr  error
)

// nativeFakeBd is the recording fake as bd.exe: one copy of this test binary,
// shared by the run and removed with its fixture root.
//
// Both halves matter. internal/testenv scrubs BEADS_DIR, GC_CITY_PATH and the
// Dolt endpoint variables from any process named like a test binary, which is
// the very environment the fake is there to record; under another name it
// keeps them. And a copy, unlike a hard link, is not the running image, so
// Windows lets the run delete it.
func nativeFakeBd(t *testing.T) string {
	t.Helper()
	nativeFakeBdOnce.Do(func() {
		if sharedTestFixtureRoot == "" {
			nativeFakeBdErr = errors.New("no shared fixture root; TestMain did not run")
			return
		}
		exe, err := os.Executable()
		if err != nil {
			nativeFakeBdErr = err
			return
		}
		dst := filepath.Join(sharedTestFixtureRoot, "native-fake-bd", "bd.exe")
		if err := copyExecutable(exe, dst); err != nil {
			nativeFakeBdErr = err
			return
		}
		nativeFakeBdPath = dst
	})
	if nativeFakeBdErr != nil {
		t.Fatalf("native fake bd: %v", nativeFakeBdErr)
	}
	return nativeFakeBdPath
}

func copyExecutable(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close() //nolint:errcheck
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close() //nolint:errcheck
		return err
	}
	return out.Close()
}
