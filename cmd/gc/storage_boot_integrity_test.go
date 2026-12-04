package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

// damageSQLitePages applies issue #9231's damage to the closed SQLite
// database at path: 256 bytes overwritten every 16 KiB from offset 8192. The
// header stays readable, so the file still opens. It fails the test unless
// PRAGMA integrity_check then fails, so no caller can pass vacuously on a
// fixture the damage missed.
func damageSQLitePages(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	junk := []byte(strings.Repeat("\xa5", 256))
	for off := int64(8192); off < info.Size(); off += 16384 {
		if _, err := f.WriteAt(junk, off); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := beads.SQLiteIntegrityCheck(context.Background(), path); err == nil {
		t.Fatalf("precondition: integrity_check passes on %s after the damage; the fixture did not corrupt the binding", path)
	}
}

// corruptConvergedSplitCity is a converged split city whose work store holds
// no infrastructure bead and whose binding database, closed with its WAL
// folded in, has damaged b-tree pages.
func corruptConvergedSplitCity(t *testing.T) (storageOperatorRequest, infraBindingTarget) {
	t.Helper()
	request, target := convergedSplitCity(t)
	if err := beads.CheckpointSQLiteWAL(context.Background(), target.Database); err != nil {
		t.Fatalf("folding the binding's WAL: %v", err)
	}
	damageSQLitePages(t, target.Database)
	return request, target
}

// TestControllerStorageBootGateRefusesCorruptBinding is issue #9231: a
// converged binding damaged while the city was stopped must be refused by the
// controller's boot gate, naming the database, the damage and the restore
// command, instead of booting into reads that fail until the startup
// watchdog.
func TestControllerStorageBootGateRefusesCorruptBinding(t *testing.T) {
	request, target := corruptConvergedSplitCity(t)
	finding := beads.SQLiteQuickCheck(context.Background(), target.Database)
	if !errors.Is(finding, beads.ErrSQLiteCorrupt) {
		t.Fatalf("precondition: quick_check of the damaged binding = %v, want ErrSQLiteCorrupt", finding)
	}

	rec := events.NewFake()
	routes, err := controllerStorageBootGate(request.CityPath, request.Cfg, "gc start", rec, io.Discard)
	if routes != nil {
		_ = routes.close()
		t.Fatal("the controller gate opened routes over a corrupt binding")
	}
	if err == nil {
		t.Fatalf("the controller gate accepted the corrupt binding %s", target.Database)
	}
	if isTransientStorageGateFault(err) {
		t.Errorf("the refusal is transient, so the supervisor would retry a binding no retry can repair: %v", err)
	}
	text := err.Error()
	for _, want := range []string{target.Database, finding.Error(), "gc storage snapshot restore <id> --binding --fleet-stopped"} {
		if !strings.Contains(text, want) {
			t.Errorf("the refusal does not name %q:\n%s", want, text)
		}
	}
	event, payload := decodeStorageBindingOutcome(t, rec)
	if event.Type != events.StorageBindingUnconverged {
		t.Errorf("recorded %s, want %s", event.Type, events.StorageBindingUnconverged)
	}
	if payload.Outcome != "binding-corrupt" {
		t.Errorf("recorded outcome %q, want binding-corrupt", payload.Outcome)
	}
	if payload.Serving == nil || *payload.Serving {
		t.Errorf("recorded serving=%v, want false", payload.Serving)
	}
	if payload.Database != target.Database {
		t.Errorf("recorded database %q, want %q", payload.Database, target.Database)
	}
}
