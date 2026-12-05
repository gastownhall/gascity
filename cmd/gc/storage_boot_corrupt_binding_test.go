package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// corruptSQLiteBindingPages applies issue #9231's damage pattern: 256 bytes
// overwritten every 16 KiB starting at offset 8192. The SQLite header stays
// readable, so the file still opens, but `PRAGMA integrity_check` fails.
func corruptSQLiteBindingPages(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	}()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	junk := []byte(strings.Repeat("\xa5", 256))
	for off := int64(8192); off < info.Size(); off += 16384 {
		if _, err := f.WriteAt(junk, off); err != nil {
			t.Fatal(err)
		}
	}
}

// TestStorageBootGateRefusesCorruptedBinding: a split city whose SQLite
// binding is malformed must be refused by the start gate at once, with the
// snapshot-restore command named, instead of starting and hanging until the
// startup watchdog (issue #9231).
func TestStorageBootGateRefusesCorruptedBinding(t *testing.T) {
	request, target := convergedSplitCity(t)
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(target.Database + suffix)
	}
	corruptSQLiteBindingPages(t, target.Database)
	if err := beads.SQLiteIntegrityCheck(context.Background(), target.Database); err == nil {
		t.Fatalf("precondition: integrity_check passes on %s after the damage; the fixture did not corrupt the binding", target.Database)
	}

	routes, err := storageBootGate(request.CityPath, request.Cfg, "gc start", nil, io.Discard)
	if routes != nil {
		_ = routes.close()
	}
	if err == nil {
		t.Fatalf("storageBootGate accepted a malformed binding at %s; want a refusal naming `gc storage snapshot restore`", target.Database)
	}
	if !strings.Contains(err.Error(), "snapshot restore") {
		t.Fatalf("storageBootGate refused with %q; want it to name `gc storage snapshot restore`", err)
	}
}
