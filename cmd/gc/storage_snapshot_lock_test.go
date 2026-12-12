package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/gastownhall/gascity/internal/platform/filelock"
)

func TestLockSnapshotDirIsReleasedByClose(t *testing.T) {
	dir := t.TempDir()
	held, err := lockSnapshotDir(dir)
	if err != nil {
		t.Fatalf("first acquisition: %v", err)
	}
	t.Cleanup(func() { _ = held.Close() })

	second, err := lockSnapshotDir(dir)
	if err == nil {
		_ = second.Close()
		t.Fatal("second acquisition succeeded while the first lock was held")
	}
	want := fmt.Sprintf("another snapshot or restore is using %s; run this again when it is done", dir)
	if err.Error() != want {
		t.Fatalf("second acquisition error = %q, want %q", err, want)
	}
	if err := held.Close(); err != nil {
		t.Fatalf("closing first lock: %v", err)
	}

	third, err := lockSnapshotDir(dir)
	// Reacquisition must follow Close, never a finalizer releasing a leaked file.
	runtime.KeepAlive(held)
	if err != nil {
		t.Fatalf("acquiring after Close: %v", err)
	}
	if err := third.Close(); err != nil {
		t.Fatalf("closing reacquired lock: %v", err)
	}
}

func TestLockSnapshotDirUsesSnapshotLockFile(t *testing.T) {
	dir := t.TempDir()
	held, err := lockSnapshotDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close() //nolint:errcheck // test cleanup

	path := filepath.Join(dir, storageSnapshotLockName)
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("opening the held lock file independently: %v", err)
	}
	defer f.Close() //nolint:errcheck // test cleanup
	lock, err := filelock.Acquire(f, filelock.Options{Mode: filelock.Exclusive, NonBlocking: true, Label: path})
	if err == nil {
		_ = lock.Release()
		t.Fatal("the snapshot lock did not exclude an independent lock on .snapshot.lock")
	}
	if !errors.Is(err, filelock.ErrBusy) {
		t.Fatalf("independent lock error = %v, want filelock.ErrBusy", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != storageSnapshotLockName {
		t.Fatalf("lock files = %v, want only %s without a sidecar", entries, storageSnapshotLockName)
	}
}

func TestLockSnapshotDirPreservesOpenError(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	lock, err := lockSnapshotDir(dir)
	if err == nil {
		_ = lock.Close()
		t.Fatal("acquisition in a missing directory succeeded")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("acquisition error = %v, want the original missing-path error", err)
	}
	if want := filepath.Join(dir, storageSnapshotLockName); pathErr.Op != "open" || pathErr.Path != want {
		t.Fatalf("acquisition PathError = %+v, want open %s", pathErr, want)
	}
}
