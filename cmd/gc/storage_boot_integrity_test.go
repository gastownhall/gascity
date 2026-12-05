package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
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

// TestNoQuickCheckOutsideControllerBoot is #9231's AC-4: the page probe is the
// controller boot's alone. The zero-opts gate — what v2DefaultBootRefusal and
// every operator command run — and the CLI funnel never run it, and a binding
// in the Absent or Stale state is not probed even by the controller's own
// prove=true entry point: those states are already refusals naming their own
// remedy, and reading pages the city will not serve buys the operator nothing.
// This pins an absence, so it cannot fail on base (nothing probed pages there
// at all); it fails the moment a non-controller path grows the probe.
func TestNoQuickCheckOutsideControllerBoot(t *testing.T) {
	probed := countBindingQuickChecks(t)

	t.Run("the zero-opts gate", func(t *testing.T) {
		request, _ := convergedSplitCity(t)
		routes, err := storageBootGateWith(request.CityPath, request.Cfg, "gc v2 boot probe", nil, io.Discard, storageBootGateOpts{})
		if err != nil {
			t.Fatalf("the zero-opts gate refused a healthy converged city: %v", err)
		}
		defer routes.close() //nolint:errcheck // test cleanup
		if n := len(*probed); n != 0 {
			t.Fatalf("the zero-opts gate ran the page probe %d time(s)", n)
		}
	})

	t.Run("the CLI funnel", func(t *testing.T) {
		request, _ := convergedSplitCity(t)
		routes, unsettled := resolveCLIStorageRoutesFor(request.CityPath, request.Cfg)
		if routes == nil || unsettled {
			t.Fatalf("the CLI funnel refused a healthy converged city: routes=%v unsettled=%v", routes, unsettled)
		}
		defer routes.close() //nolint:errcheck // test cleanup
		if n := len(*probed); n != 0 {
			t.Fatalf("the CLI funnel ran the page probe %d time(s)", n)
		}
	})

	t.Run("an absent binding is not probed", func(t *testing.T) {
		request, _, _ := preflightReadyCity(t, 2)
		probedSoFar := len(*probed)
		routes, err := storageBootGate(request.CityPath, request.Cfg, "gc start", nil, io.Discard)
		if routes != nil {
			_ = routes.close()
			t.Fatal("the controller's gate served a city that never migrated")
		}
		if err == nil || !strings.Contains(err.Error(), storageMigrationCommand) {
			t.Fatalf("the absent-state refusal does not name the migration command: %v", err)
		}
		if got := len(*probed) - probedSoFar; got != 0 {
			t.Fatalf("the absent state ran the page probe %d time(s)", got)
		}
	})

	t.Run("a stale binding is not probed", func(t *testing.T) {
		request, target := convergedSplitCity(t)
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := os.Remove(target.Database + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("removing %s: %v", target.Database+suffix, err)
			}
		}
		probedSoFar := len(*probed)
		routes, err := storageBootGate(request.CityPath, request.Cfg, "gc start", nil, io.Discard)
		if routes != nil {
			_ = routes.close()
			t.Fatal("the controller's gate served a stale binding")
		}
		if err == nil || !strings.Contains(err.Error(), "cannot serve until it is repaired") {
			t.Fatalf("the stale-state refusal does not name its repair: %v", err)
		}
		if got := len(*probed) - probedSoFar; got != 0 {
			t.Fatalf("the stale state ran the page probe %d time(s)", got)
		}
	})
}

// TestNewCityRuntimeRefusesACorruptBindingFast is #9231's AC-2: the runtime
// the supervisor builds under `building_city_runtime` — the same constructor
// `gc start --foreground` uses — refuses a corrupt binding at the storage
// gate, with the gate's own standing refusal, instead of building a city whose
// best-effort reads fail quietly until the startup watchdog. The supervisor's
// existing init-failure wiring turns that error into `init_failed` at once, so
// `gc start` exits non-zero well inside start_ready_timeout; what is new here
// is only that the runtime fails, and how fast.
func TestNewCityRuntimeRefusesACorruptBindingFast(t *testing.T) {
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_BEADS", "bd")
	stubManagedDoltStoreOpeners(t)

	request, _ := corruptConvergedBinding(t)
	sp := runtime.NewFake()

	started := time.Now()
	_, err := newCityRuntime(CityRuntimeParams{
		CityPath: request.CityPath,
		CityName: "test-city",
		Cfg:      request.Cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{State: map[string]TemplateParams{}}
		},
		Dops:   newDrainOps(sp),
		Rec:    events.NewFake(),
		Stdout: io.Discard,
		Stderr: io.Discard,
	})
	elapsed := time.Since(started)
	if err == nil {
		t.Fatal("the city runtime built on a corrupt binding")
	}
	if !strings.Contains(err.Error(), "gc storage snapshot restore") {
		t.Fatalf("the runtime's refusal does not name the restore command: %v", err)
	}
	if isTransientStorageGateFault(err) {
		t.Fatalf("the runtime's refusal is a transient fault the start would retry: %v", err)
	}
	if elapsed > 60*time.Second {
		t.Fatalf("the refusal took %s; want it well inside the 5m startup timeout", elapsed)
	}
}
