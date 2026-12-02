//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestContainmentBasisStampMatchesLegacyUnixStat(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "basis")
	if err := os.WriteFile(file, []byte("containment basis\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, subject := range []struct {
		name string
		path string
	}{
		{name: "file", path: file},
		{name: "directory", path: dir},
	} {
		t.Run(subject.name, func(t *testing.T) {
			// Set mtime after all fixture writes so it differs from ctime
			// without depending on clock timing or filesystem precision.
			past := time.Unix(946684800, 0) // 2000-01-01 UTC.
			if err := os.Chtimes(subject.path, past, past); err != nil {
				t.Fatalf("setting %s timestamps (%q): %v", subject.name, subject.path, err)
			}
			for _, mode := range []struct {
				name            string
				changeSensitive bool
			}{
				{name: "identity only"},
				{name: "change sensitive", changeSensitive: true},
			} {
				t.Run(mode.name, func(t *testing.T) {
					var st unix.Stat_t
					if err := unix.Stat(subject.path, &st); err != nil {
						t.Fatalf("stat %s (%q): %v", subject.name, subject.path, err)
					}
					if st.Mtim.Nano() == st.Ctim.Nano() {
						t.Fatalf("%s fixture (%q) has equal mtime_ns and ctime_ns: %d", subject.name, subject.path, st.Mtim.Nano())
					}
					want := fmt.Sprintf("dev=%d;ino=%d", uint64(st.Dev), st.Ino) //nolint:unconvert // Darwin's field is signed int32.
					if mode.changeSensitive {
						want = fmt.Sprintf("dev=%d;ino=%d;size=%d;mtime_ns=%d;ctime_ns=%d",
							uint64(st.Dev), st.Ino, st.Size, st.Mtim.Nano(), st.Ctim.Nano()) //nolint:unconvert // Darwin's field is signed int32.
					}
					got, err := containmentBasisStamp(subject.path, mode.changeSensitive)
					if err != nil {
						t.Fatal(err)
					}
					if got != want {
						t.Fatalf("containmentBasisStamp() = %q, want legacy bytes %q", got, want)
					}
				})
			}
		})
	}
}

func TestContainmentBasisStampPreservesStatError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loop")
	if err := os.Symlink("loop", path); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []struct {
		name            string
		changeSensitive bool
	}{
		{name: "identity only"},
		{name: "change sensitive", changeSensitive: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			stamp, err := containmentBasisStamp(path, mode.changeSensitive)
			if stamp != "" || !errors.Is(err, unix.ELOOP) {
				t.Fatalf("containmentBasisStamp(symlink loop) = (%q, %v), want empty stamp and ELOOP", stamp, err)
			}
		})
	}
}
