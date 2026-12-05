package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

// damageSQLiteBindingPages applies issue #9231's damage pattern to the binding
// database at path: 256 junk bytes every 16 KiB starting at offset 8192. The
// header stays readable, so the file still opens and its schema still reads —
// only the b-tree pages answer as damage, the shape of a binding corrupted
// while the city was stopped.
func damageSQLiteBindingPages(t *testing.T, path string) {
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

// corruptConvergedBinding returns a converged split city whose binding
// database holds issue #9231's damage, with every handle closed and the WAL
// folded in first, so the damage is in the pages this boot would read.
func corruptConvergedBinding(t *testing.T) (storageOperatorRequest, infraBindingTarget) {
	t.Helper()
	request, target := convergedSplitCity(t)
	if err := beads.CheckpointSQLiteWAL(context.Background(), target.Database); err != nil {
		t.Fatalf("folding the fixture binding's WAL: %v", err)
	}
	damageSQLiteBindingPages(t, target.Database)
	if err := beads.SQLiteIntegrityCheck(context.Background(), target.Database); err == nil {
		t.Fatalf("precondition: the damage left %s intact, so the fixture cannot prove the gate refuses corruption", target.Database)
	}
	return request, target
}

// TestControllerStorageBootGateRefusesCorruptBinding is #9231's AC-1: a
// converged binding whose pages are damaged must be refused by the boot gate
// at once — no routes, a standing (non-transient) refusal naming the database,
// the quick_check finding and the snapshot restore command, exactly one
// storage.binding.unconverged event with outcome binding-corrupt and
// serving=false, and no storage.binding.converged event. On the unfixed gate
// this same fixture serves and records converged, which is the bug.
func TestControllerStorageBootGateRefusesCorruptBinding(t *testing.T) {
	request, target := corruptConvergedBinding(t)

	rec := events.NewFake()
	var stderr strings.Builder
	routes, err := storageBootGate(request.CityPath, request.Cfg, "gc start", rec, &stderr)
	if routes != nil {
		_ = routes.close()
		t.Fatal("the gate opened routes on a corrupt binding")
	}
	if err == nil {
		t.Fatal("the gate served a corrupt binding instead of refusing it")
	}
	if isTransientStorageGateFault(err) {
		t.Fatalf("the refusal is memoized away as transient: %v", err)
	}
	for _, want := range []string{target.Database, "quick_check", "gc storage snapshot restore", "--binding --fleet-stopped"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q: %v", want, err)
		}
	}
	if !strings.Contains(stderr.String(), "PRAGMA quick_check") || !strings.Contains(stderr.String(), "failed") {
		t.Errorf("the probe logged no failed quick_check line: %q", stderr.String())
	}

	_, payload := decodeStorageBindingOutcome(t, rec)
	if rec.Events[0].Type != events.StorageBindingUnconverged {
		t.Fatalf("the refusal published %s; want %s", rec.Events[0].Type, events.StorageBindingUnconverged)
	}
	if payload.Outcome != "binding-corrupt" {
		t.Errorf("the event's outcome is %q; want binding-corrupt", payload.Outcome)
	}
	if payload.Serving == nil || *payload.Serving {
		t.Errorf("the event's serving is %v; want false", payload.Serving)
	}
	if !strings.Contains(payload.Invariant, "gc storage snapshot restore") {
		t.Errorf("the event's invariant does not name the restore command: %q", payload.Invariant)
	}
}
