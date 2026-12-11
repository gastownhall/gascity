package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/events"
)

// runStorageBindingIntegrityDoctor runs `gc doctor --check
// storage-binding-integrity` over cityPath as doDoctor does: the checks
// buildDoctorChecks registers for a controller that is or is not running,
// narrowed to the one check. It returns the report and the exit code doDoctor
// derives from it.
func runStorageBindingIntegrityDoctor(t *testing.T, cityPath string, cfg *config.City, controllerRunning bool) (*doctor.CheckResult, int) {
	t.Helper()
	registered := buildDoctorChecks(cityPath, cfg, nil, buildDoctorChecksOpts{
		Stderr:               io.Discard,
		ControllerRunning:    controllerRunning,
		SkipCityDoltCheck:    true,
		SkipManagedDoltCheck: true,
		SkipRigDoltChecks:    true,
	})
	selected, unmatched := doctor.SelectChecks(registered, []string{"storage-binding-integrity"})
	if len(unmatched) > 0 || len(selected) != 1 {
		t.Fatalf("storage-binding-integrity is not registered for a split city (selected %d, unmatched %v)", len(selected), unmatched)
	}
	d := &doctor.Doctor{}
	d.Register(selected[0])
	report := d.RunCollect(&doctor.CheckContext{CityPath: cityPath}, false)
	if len(report.Results) != 1 {
		t.Fatalf("doctor ran %d checks, want 1", len(report.Results))
	}
	code := 0
	if report.BlockingFailed > 0 {
		code = doctorBlockingFailureExitCode
	}
	return report.Results[0], code
}

// TestDoctorBlocksOnACorruptBindingWithoutStartingTheWorkStore is issue
// #9231's doctor half: on a stopped split city whose work-store proxy is down
// and whose binding is damaged, storage-binding-integrity reports a blocking
// error naming the database and the restore command, doctor exits non-zero,
// and the work-store proxy is still down afterwards.
func TestDoctorBlocksOnACorruptBindingWithoutStartingTheWorkStore(t *testing.T) {
	request, target := corruptConvergedSplitCity(t)
	writeDoctorProxiedScope(t, request.CityPath, "hq")
	t.Setenv("GC_DOLT", "skip")
	t.Setenv("PATH", t.TempDir())
	oldPreflight := doctorBeadStorePreflight
	t.Cleanup(func() { doctorBeadStorePreflight = oldPreflight })
	doctorBeadStorePreflight = func(string, func(string) (beads.Store, error)) error {
		t.Error("doctor ran the bead-store preflight against the stopped work store")
		return nil
	}
	if !doctor.ProxiedStoreNotRunning(request.CityPath) {
		t.Fatal("precondition: the city's work-store proxy reads as running")
	}

	result, code := runStorageBindingIntegrityDoctor(t, request.CityPath, request.Cfg, false)

	if result.Status != doctor.StatusError || result.Severity != doctor.SeverityBlocking {
		t.Errorf("storage-binding-integrity = status %v severity %v, want a blocking error: %s", result.Status, result.Severity, result.Message)
	}
	if code == 0 {
		t.Error("doctor exits zero over a corrupt binding")
	}
	report := result.Message + "\n" + result.FixHint + "\n" + strings.Join(result.Details, "\n")
	for _, want := range []string{target.Database, "corrupt", "gc storage snapshot restore <id> --binding --fleet-stopped"} {
		if !strings.Contains(report, want) {
			t.Errorf("storage-binding-integrity does not name %q:\n%s", want, report)
		}
	}
	if strings.Contains(result.Message, "the city is not started") {
		t.Errorf("storage-binding-integrity says the city is not started, which is the boot's refusal; doctor also checks a running city:\n%s", result.Message)
	}
	if !doctor.ProxiedStoreNotRunning(request.CityPath) {
		t.Error("the work-store proxy is running after doctor checked the binding")
	}
}

// TestStorageBindingIntegrityStaysQuietWhereItDoesNotApply walks the legs
// that must never alarm: a city with no split at all, and a split city whose
// binding has not converged (no marker, and no binding database yet: the
// state an unconverged city is in — the boot gate has its own refusal for
// that, and creating the file here would answer the check's own question).
func TestStorageBindingIntegrityStaysQuietWhereItDoesNotApply(t *testing.T) {
	// No split: every class on the work binding.
	cityPath := t.TempDir()
	res := newStorageBindingIntegrityCheck(&config.City{}, cityPath).Run(&doctor.CheckContext{CityPath: cityPath})
	if res.Status != doctor.StatusOK || !strings.Contains(res.Message, "not applicable") {
		t.Fatalf("an unsplit city reported %+v; want OK not applicable", res)
	}

	// A split city whose binding has not converged.
	split, _, _ := preflightReadyCity(t, 0)
	probed := countInfraBindingQuickChecks(t)
	res = newStorageBindingIntegrityCheck(split.Cfg, split.CityPath).Run(&doctor.CheckContext{CityPath: split.CityPath})
	if res.Status != doctor.StatusOK || !strings.Contains(res.Message, "has not converged") {
		t.Fatalf("an unconverged split city reported %+v; want OK naming the absence", res)
	}
	if len(*probed) != 0 {
		t.Errorf("quick_check ran on %v over an unconverged binding", *probed)
	}
}

// TestStorageBindingIntegrityReportsAStaleBindingAsTheBootRefusesIt: a marked
// binding whose database is gone, or whose re-copy has not finished, is
// stale, and the controller's boot refuses it. The doctor check reports it as
// a blocking error naming the same cause and the same remedy as that refusal,
// without probing the database.
func TestStorageBindingIntegrityReportsAStaleBindingAsTheBootRefusesIt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stale func(t *testing.T, target infraBindingTarget)
	}{
		{name: "database gone", stale: func(t *testing.T, target infraBindingTarget) {
			for _, path := range []string{target.Database, target.Database + "-wal", target.Database + "-shm"} {
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			}
		}},
		{name: "re-copy unfinished", stale: func(t *testing.T, target infraBindingTarget) {
			if err := os.WriteFile(target.RecopyRecordPath(), []byte("re-copy in progress\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, target := convergedSplitCity(t)
			tc.stale(t, target)
			if state, err := readInfraConvergenceState(target); err != nil || state != infraConvergenceStale {
				t.Fatalf("precondition: binding state %v (%v), want stale", state, err)
			}
			cause, remedy := infraStaleCause(target), infraStaleBindingRemedy(target)
			probed := countInfraBindingQuickChecks(t)

			result := newStorageBindingIntegrityCheck(request.Cfg, request.CityPath).Run(&doctor.CheckContext{CityPath: request.CityPath})

			if result.Status != doctor.StatusError || result.Severity != doctor.SeverityBlocking {
				t.Errorf("storage-binding-integrity = status %v severity %v over a stale binding, want a blocking error: %s", result.Status, result.Severity, result.Message)
			}
			if !strings.Contains(result.Message, cause) {
				t.Errorf("storage-binding-integrity does not name the stale cause %q:\n%s", cause, result.Message)
			}
			if !strings.Contains(result.FixHint, remedy) {
				t.Errorf("storage-binding-integrity's hint %q does not name the remedy %q", result.FixHint, remedy)
			}
			if len(*probed) != 0 {
				t.Errorf("quick_check ran on %v over a stale binding", *probed)
			}

			routes, err := controllerStorageBootGate(request.CityPath, request.Cfg, "gc start", events.NewFake(), io.Discard)
			if routes != nil {
				_ = routes.close()
				t.Fatal("the controller gate served the stale binding")
			}
			if err == nil {
				t.Fatal("precondition: the controller gate accepted the stale binding the doctor check reports")
			}
			for _, want := range []string{cause, remedy} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the boot's refusal does not name %q, which the doctor check reports:\n%v", want, err)
				}
			}
		})
	}
}

// TestDoctorPassesAHealthyBindingAndNamesIt: on a split city with a healthy
// binding, storage-binding-integrity passes whether the city is stopped or
// running, and names the database it checked.
func TestDoctorPassesAHealthyBindingAndNamesIt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		running bool
	}{
		{name: "stopped", running: false},
		{name: "running", running: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, target := convergedSplitCity(t)
			t.Setenv("GC_DOLT", "skip")
			oldPreflight := doctorBeadStorePreflight
			t.Cleanup(func() { doctorBeadStorePreflight = oldPreflight })
			doctorBeadStorePreflight = func(string, func(string) (beads.Store, error)) error { return nil }

			result, code := runStorageBindingIntegrityDoctor(t, request.CityPath, request.Cfg, tc.running)

			if result.Status != doctor.StatusOK {
				t.Errorf("storage-binding-integrity = status %v over a healthy binding: %s", result.Status, result.Message)
			}
			if code != 0 {
				t.Errorf("doctor exits %d over a healthy binding", code)
			}
			if !strings.Contains(result.Message, target.Database) {
				t.Errorf("storage-binding-integrity does not name the database %s it checked: %s", target.Database, result.Message)
			}
		})
	}
}
