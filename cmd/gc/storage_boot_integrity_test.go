package main

import (
	"context"
	"io"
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

// countBindingQuickChecks swaps the page probe's seam for one that records
// every path it is asked about and still runs the real probe, and returns the
// recording slice's pointer.
func countBindingQuickChecks(t *testing.T) *[]string {
	t.Helper()
	orig := infraBindingQuickCheck
	probed := &[]string{}
	infraBindingQuickCheck = func(ctx context.Context, path string) error {
		*probed = append(*probed, path)
		return orig(ctx, path)
	}
	t.Cleanup(func() { infraBindingQuickCheck = orig })
	return probed
}

// TestControllerStorageBootGateProvesHealthyPagesOnce is #9231's AC-3: on a
// healthy converged binding the controller's gate runs the page probe exactly
// once, on the binding's database, and serves the same verdict, the same
// routes' target and the same event as the gate every non-controller caller
// gets (storageBootGateWith at zero opts — the plain storageBootGate of the
// design, which the controller's entry point now wraps; see the AC-1
// deviation).
func TestControllerStorageBootGateProvesHealthyPagesOnce(t *testing.T) {
	probed := countBindingQuickChecks(t)
	request, target := convergedSplitCity(t)

	rec := events.NewFake()
	var stderr strings.Builder
	routes, err := storageBootGate(request.CityPath, request.Cfg, "gc start", rec, &stderr)
	if err != nil {
		t.Fatalf("the controller's gate refused a healthy converged city: %v", err)
	}
	defer routes.close() //nolint:errcheck // test cleanup
	if len(*probed) != 1 || (*probed)[0] != target.Database {
		t.Fatalf("the probe ran %d time(s) on %v; want exactly once on %s", len(*probed), *probed, target.Database)
	}
	if routes.bootVerdict.Outcome != infraMigrationConverged {
		t.Fatalf("the probing gate's verdict is %s; want converged", routes.bootVerdict.Outcome)
	}
	if !strings.Contains(stderr.String(), "PRAGMA quick_check") || !strings.Contains(stderr.String(), "ok in") {
		t.Errorf("the probe logged no ok line: %q", stderr.String())
	}
	probingEvent, probingPayload := decodeStorageBindingOutcome(t, rec)
	if probingEvent.Type != events.StorageBindingConverged {
		t.Fatalf("the probing gate published %s; want %s", probingEvent.Type, events.StorageBindingConverged)
	}
	if probingPayload.Outcome != "converged" || probingPayload.Serving == nil || !*probingPayload.Serving {
		t.Fatalf("the probing gate's event is %q serving=%v; want converged serving=true", probingPayload.Outcome, probingPayload.Serving)
	}

	// The same city through the non-probing gate — what the CLI funnel and the
	// v2 reconcile probe run — answers the same verdict and event without
	// touching a page.
	before := len(*probed)
	rec2 := events.NewFake()
	routes2, err := storageBootGateWith(request.CityPath, request.Cfg, "gc start", rec2, io.Discard, storageBootGateOpts{})
	if err != nil {
		t.Fatalf("the non-probing gate refused the healthy converged city: %v", err)
	}
	defer routes2.close() //nolint:errcheck // test cleanup
	if got := len(*probed) - before; got != 0 {
		t.Fatalf("the non-probing gate ran the page probe %d time(s)", got)
	}
	if routes2.bootVerdict.Outcome != infraMigrationConverged {
		t.Fatalf("the non-probing gate's verdict is %s; want converged", routes2.bootVerdict.Outcome)
	}
	if routes2.target.Database != routes.target.Database {
		t.Fatalf("the gates serve different databases: %s and %s", routes.target.Database, routes2.target.Database)
	}
	plainEvent, plainPayload := decodeStorageBindingOutcome(t, rec2)
	if plainEvent.Type != probingEvent.Type || plainPayload.Outcome != probingPayload.Outcome ||
		(plainPayload.Serving == nil) != (probingPayload.Serving == nil) ||
		(plainPayload.Serving != nil && *plainPayload.Serving != *probingPayload.Serving) {
		t.Fatalf("the non-probing gate's event (%s %q serving=%v) differs from the probing gate's (%s %q serving=%v)",
			plainEvent.Type, plainPayload.Outcome, plainPayload.Serving, probingEvent.Type, probingPayload.Outcome, probingPayload.Serving)
	}
}
