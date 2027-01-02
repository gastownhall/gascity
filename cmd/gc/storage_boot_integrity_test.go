package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/storebinding"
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

// writeBindingSnapshotDirs makes a snapshot directory in dir for each id:
// complete ones with a manifest, interrupted ones without, which is all
// snapshotIDs reads to tell them apart.
func writeBindingSnapshotDirs(t *testing.T, dir string, complete, interrupted []string) {
	t.Helper()
	for _, id := range append(slices.Clone(complete), interrupted...) {
		if err := os.MkdirAll(filepath.Join(dir, id), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range complete {
		if err := os.WriteFile(filepath.Join(dir, id, storageSnapshotManifestName), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// bindingRestoreCommand is the restore command an operator runs for binding
// snapshot id in dir, spelled out so the tests pin what the refusal prints.
func bindingRestoreCommand(id, dir string) string {
	return "gc storage snapshot restore " + id + " --binding --fleet-stopped --to " + dir
}

// TestCorruptBindingRefusalNamesTheBindingSnapshotOrdersSnapshots is #9231's
// restore pointer in the default configuration: the only binding backups are
// the core binding-snapshot order's, in
// <city>/.gc/runtime/packs/core/binding-archive, and both the boot's refusal
// and the doctor check name the newest of them as the restore command that
// carries that directory's --to. An interrupted snapshot there is not offered.
func TestCorruptBindingRefusalNamesTheBindingSnapshotOrdersSnapshots(t *testing.T) {
	request, _ := corruptConvergedSplitCity(t)
	archive := filepath.Join(request.CityPath, ".gc", "runtime", "packs", "core", "binding-archive")
	const newest, older, interrupted = "20261208T060000Z", "20261208T000000Z", "20261208T120000Z"
	writeBindingSnapshotDirs(t, archive, []string{older, newest}, []string{interrupted})

	routes, err := controllerStorageBootGate(request.CityPath, request.Cfg, "gc start", events.NewFake(), io.Discard)
	if routes != nil {
		_ = routes.close()
		t.Fatal("the controller gate opened routes over a corrupt binding")
	}
	if err == nil {
		t.Fatal("the controller gate accepted the corrupt binding")
	}
	doctorResult := newStorageBindingIntegrityCheck(request.Cfg, request.CityPath).Run(&doctor.CheckContext{CityPath: request.CityPath})
	if doctorResult.Status != doctor.StatusError {
		t.Fatalf("storage-binding-integrity = %v over the corrupt binding: %s", doctorResult.Status, doctorResult.Message)
	}

	for surface, text := range map[string]string{"the boot's refusal": err.Error(), "the doctor check": doctorResult.Message} {
		newestAt := strings.Index(text, bindingRestoreCommand(newest, archive))
		olderAt := strings.Index(text, bindingRestoreCommand(older, archive))
		if newestAt < 0 || olderAt < 0 {
			t.Errorf("%s does not name the order's snapshots as their restore commands with --to %s:\n%s", surface, archive, text)
		} else if newestAt > olderAt {
			t.Errorf("%s names %s before the newer %s:\n%s", surface, older, newest, text)
		}
		if strings.Contains(text, interrupted) {
			t.Errorf("%s offers the interrupted snapshot %s:\n%s", surface, interrupted, text)
		}
		if want := storageSnapshotDefaultDir(request.CityPath) + " holds no complete snapshot"; !strings.Contains(text, want) {
			t.Errorf("%s does not say %q:\n%s", surface, want, text)
		}
	}
}

// TestBindingCorruptAdviceNamesEachDirectorysNewestSnapshots: the
// binding-corrupt advice lists the default snapshot directory and the
// binding-snapshot order's binding-archive, each by its newest complete
// snapshots, newest first and at most infraBindingSnapshotsNamed, every one as
// the restore command that carries its own --to. Interrupted snapshots are
// never offered, and a directory that cannot be listed says so.
func TestBindingCorruptAdviceNamesEachDirectorysNewestSnapshots(t *testing.T) {
	for _, tc := range []struct {
		name string
		// setup fills the city's two snapshot directories.
		setup func(t *testing.T, defaultDir, archive string)
		// named holds, per directory, the ids the advice must name, newest
		// first; omitted the ids it must not.
		named   map[string][]string
		omitted []string
		// says is a sentence the advice must carry, with {default} and
		// {archive} standing for the two directories.
		says []string
	}{
		{
			name: "the default directory's newest, capped",
			setup: func(t *testing.T, defaultDir, _ string) {
				writeBindingSnapshotDirs(t, defaultDir,
					[]string{"20260101T000000Z", "20260102T000000Z", "20260103T000000Z", "20260103T000000Z-2"},
					[]string{"20260104T000000Z"})
			},
			named:   map[string][]string{"default": {"20260103T000000Z-2", "20260103T000000Z", "20260102T000000Z"}},
			omitted: []string{"20260101T000000Z", "20260104T000000Z"},
			says:    []string{"{archive} holds no complete snapshot"},
		},
		{
			name: "both directories",
			setup: func(t *testing.T, defaultDir, archive string) {
				writeBindingSnapshotDirs(t, defaultDir, []string{"20261201T000000Z"}, nil)
				writeBindingSnapshotDirs(t, archive, []string{"20261208T000000Z", "20261208T060000Z"}, nil)
			},
			named: map[string][]string{
				"default": {"20261201T000000Z"},
				"archive": {"20261208T060000Z", "20261208T000000Z"},
			},
		},
		{
			name: "a directory that cannot be listed",
			setup: func(t *testing.T, defaultDir, archive string) {
				if err := os.MkdirAll(filepath.Dir(defaultDir), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(defaultDir, []byte("not a directory\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				writeBindingSnapshotDirs(t, archive, []string{"20261208T060000Z"}, nil)
			},
			named: map[string][]string{"archive": {"20261208T060000Z"}},
			says:  []string{"the snapshots in {default} could not be listed"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			dirs := map[string]string{
				"default": filepath.Join(cityPath, ".gc", "snapshots"),
				"archive": filepath.Join(cityPath, ".gc", "runtime", "packs", "core", "binding-archive"),
			}
			tc.setup(t, dirs["default"], dirs["archive"])
			target := infraBindingTarget{Binding: "infra", Database: filepath.Join(cityPath, "store", "beads.db")}

			advice := infraMigrationOperatorAdvice(infraBindingCorruptReport(cityPath, target, beads.ErrSQLiteCorrupt), "gc start")

			for dir, ids := range tc.named {
				last := -1
				for _, id := range ids {
					at := strings.Index(advice, bindingRestoreCommand(id, dirs[dir]))
					switch {
					case at < 0:
						t.Errorf("the advice does not name %s as %q:\n%s", id, bindingRestoreCommand(id, dirs[dir]), advice)
					case at < last:
						t.Errorf("the advice names %s out of newest-first order:\n%s", id, advice)
					}
					last = at
				}
			}
			for _, id := range tc.omitted {
				if strings.Contains(advice, id) {
					t.Errorf("the advice names %s:\n%s", id, advice)
				}
			}
			for _, says := range tc.says {
				want := strings.NewReplacer("{default}", dirs["default"], "{archive}", dirs["archive"]).Replace(says)
				if !strings.Contains(advice, want) {
					t.Errorf("the advice does not say %q:\n%s", want, advice)
				}
			}
		})
	}
}

// countInfraBindingQuickChecks wraps the binding probe for one test and
// returns the database paths it was asked to check, in call order.
func countInfraBindingQuickChecks(t *testing.T) *[]string {
	t.Helper()
	var probed []string
	prev := infraBindingQuickCheck
	infraBindingQuickCheck = func(ctx context.Context, path string) error {
		probed = append(probed, path)
		return prev(ctx, path)
	}
	t.Cleanup(func() { infraBindingQuickCheck = prev })
	return &probed
}

// storageGateEventSummary renders what a gate recorded, one line per event:
// its type and, for a storage binding outcome, the outcome, serving and
// database the payload carries.
func storageGateEventSummary(t *testing.T, rec *events.Fake) []string {
	t.Helper()
	var lines []string
	for _, e := range rec.Events {
		line := e.Type
		var payload storebinding.StorageBindingOutcomePayload
		if strings.HasPrefix(e.Type, "storage.binding.") && json.Unmarshal(e.Payload, &payload) == nil {
			serving := "unset"
			if payload.Serving != nil {
				serving = strconv.FormatBool(*payload.Serving)
			}
			line += fmt.Sprintf(" outcome=%s serving=%s database=%s", payload.Outcome, serving, payload.Database)
		}
		lines = append(lines, line)
	}
	return lines
}

// storageRoutesSummary renders the binding, target and routed classes of a
// gate's routes.
func storageRoutesSummary(routes *storageRoutes) string {
	classes := make([]string, 0, len(routes.stores))
	for class := range routes.stores {
		classes = append(classes, class.String())
	}
	sort.Strings(classes)
	return fmt.Sprintf("binding=%s target=%+v classes=%v verdict=%s", routes.binding, routes.target, classes, routes.bootVerdict.Outcome)
}

// TestControllerStorageBootGateServesAHealthyBindingAsTheGateDoes: on a
// healthy converged binding the controller gate probes target.Database once
// and then serves exactly as the non-probing gate does.
func TestControllerStorageBootGateServesAHealthyBindingAsTheGateDoes(t *testing.T) {
	request, target := convergedSplitCity(t)
	probed := countInfraBindingQuickChecks(t)

	plainRec := events.NewFake()
	plain, err := storageBootGate(request.CityPath, request.Cfg, "gc start", plainRec, io.Discard)
	if err != nil || plain == nil {
		t.Fatalf("the non-probing gate refused a healthy converged city: routes=%v err=%v", plain, err)
	}
	want := storageRoutesSummary(plain)
	if err := plain.close(); err != nil {
		t.Fatal(err)
	}
	if len(*probed) != 0 {
		t.Fatalf("the non-probing gate ran quick_check on %v", *probed)
	}

	rec := events.NewFake()
	var log bytes.Buffer
	routes, err := controllerStorageBootGate(request.CityPath, request.Cfg, "gc start", rec, &log)
	if err != nil || routes == nil {
		t.Fatalf("the controller gate refused a healthy converged city: routes=%v err=%v\n%s", routes, err, log.String())
	}
	defer routes.close() //nolint:errcheck // test cleanup

	if !slices.Equal(*probed, []string{target.Database}) {
		t.Errorf("quick_check ran on %v, want exactly once on %s", *probed, target.Database)
	}
	if routes.bootVerdict.Outcome != infraMigrationConverged {
		t.Errorf("the controller gate concluded %s, want converged", routes.bootVerdict.Outcome)
	}
	if got := storageRoutesSummary(routes); got != want {
		t.Errorf("the controller gate opened %s, the non-probing gate %s", got, want)
	}
	if got, want := storageGateEventSummary(t, rec), storageGateEventSummary(t, plainRec); !slices.Equal(got, want) {
		t.Errorf("the controller gate recorded %v, the non-probing gate %v", got, want)
	}
	if line := "PRAGMA quick_check of " + target.Database; !strings.Contains(log.String(), line) || !strings.Contains(log.String(), ") ok in ") {
		t.Errorf("the controller gate did not log the probe's verdict (%q ... ok in):\n%s", line, log.String())
	}
}

// TestOnlyTheControllerGateProbesAMarkedBinding: every gate caller but the
// controller's boot, and the controller's boot itself on an Absent or Stale
// binding, runs no quick_check.
func TestOnlyTheControllerGateProbesAMarkedBinding(t *testing.T) {
	closeRoutes := func(t *testing.T, routes *storageRoutes) {
		t.Helper()
		if routes != nil {
			if err := routes.close(); err != nil {
				t.Error(err)
			}
		}
	}
	for _, tc := range []struct {
		name string
		run  func(t *testing.T)
	}{
		{name: "storageBootGate", run: func(t *testing.T) {
			request, _ := convergedSplitCity(t)
			routes, err := storageBootGate(request.CityPath, request.Cfg, "gc start", events.NewFake(), io.Discard)
			if err != nil {
				t.Fatalf("storageBootGate refused a healthy converged city: %v", err)
			}
			closeRoutes(t, routes)
		}},
		{name: "CLI funnel", run: func(t *testing.T) {
			request, _ := convergedSplitCity(t)
			routes, unsettled := resolveCLIStorageRoutesFor(request.CityPath, request.Cfg)
			if unsettled {
				t.Fatal("the CLI funnel left a healthy converged city unsettled")
			}
			closeRoutes(t, routes)
		}},
		{name: "v2 boot probe", run: func(t *testing.T) {
			request, _ := convergedSplitCity(t)
			_ = v2DefaultBootRefusal(request.CityPath, "test-city", request.Cfg, events.NewFake())
		}},
		{name: "controller gate on an Absent binding", run: func(t *testing.T) {
			request, cfg, _ := preflightReadyCity(t, 0)
			target := mustResolveInfraTarget(t, request.CityPath, cfg)
			if state, err := readInfraConvergenceState(target); err != nil || state != infraConvergenceAbsent {
				t.Fatalf("precondition: binding state %v (%v), want absent", state, err)
			}
			routes, err := controllerStorageBootGate(request.CityPath, cfg, "gc start", events.NewFake(), io.Discard)
			if err != nil {
				t.Fatalf("the controller gate refused a genesis city: %v", err)
			}
			closeRoutes(t, routes)
		}},
		{name: "controller gate on a Stale binding", run: func(t *testing.T) {
			request, target := convergedSplitCity(t)
			if err := os.WriteFile(target.RecopyRecordPath(), []byte("re-copy in progress\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if state, err := readInfraConvergenceState(target); err != nil || state != infraConvergenceStale {
				t.Fatalf("precondition: binding state %v (%v), want stale", state, err)
			}
			routes, err := controllerStorageBootGate(request.CityPath, request.Cfg, "gc start", events.NewFake(), io.Discard)
			if err == nil {
				t.Error("the controller gate served a stale binding")
			}
			closeRoutes(t, routes)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probed := countInfraBindingQuickChecks(t)
			tc.run(t)
			if len(*probed) != 0 {
				t.Errorf("quick_check ran on %v, want none", *probed)
			}
		})
	}
}

// TestCorruptBindingFailsTheStartFast is issue #9231 through the start path: a
// supervisor building a corrupt city's runtime under start_ready_timeout=5m
// records the refusal as an init failure, and `gc start`'s wait surfaces it at
// once instead of waiting out the timeout. Nothing past the gate runs, so the
// supervisor log carries no stale name-claim sweep or startup watchdog line.
func TestCorruptBindingFailsTheStartFast(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	request, target := corruptConvergedSplitCity(t)
	cfg := request.Cfg
	cfg.Daemon.StartReadyTimeout = "5m"
	readyTimeout := cfg.Daemon.StartReadyTimeoutDuration()
	if readyTimeout != 5*time.Minute {
		t.Fatalf("precondition: start_ready_timeout = %s, want 5m", readyTimeout)
	}
	const restore = "gc storage snapshot restore <id> --binding --fleet-stopped"

	started := time.Now()
	var supervisorLog bytes.Buffer
	cr, err := newCityRuntime(CityRuntimeParams{
		CityPath: request.CityPath,
		CityName: "test-city",
		Cfg:      cfg,
		Stdout:   io.Discard,
		Stderr:   &supervisorLog,
	})
	if cr != nil {
		t.Fatal("newCityRuntime built a runtime over a corrupt binding")
	}
	if err == nil {
		t.Fatalf("newCityRuntime accepted the corrupt binding %s", target.Database)
	}
	initFailure := fmt.Sprintf("city runtime: %v", err)

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "init_failed", true },
		readyTimeout,
		time.Millisecond,
	)
	supervisorCityErrorHook = func(string) string { return initFailure }
	waitErr := waitForSupervisorCity(request.CityPath, true, readyTimeout, io.Discard)
	elapsed := time.Since(started)

	if waitErr == nil {
		t.Fatal("gc start's wait reported the corrupt city running")
	}
	if elapsed >= time.Minute {
		t.Errorf("the start failed after %s, want well within 60s of a 5m start_ready_timeout", elapsed)
	}
	text := waitErr.Error()
	for _, want := range []string{"city failed to start: city runtime: ", target.Database, restore} {
		if !strings.Contains(text, want) {
			t.Errorf("gc start's failure does not name %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"stale name-claim sweep", "startup watchdog"} {
		if strings.Contains(supervisorLog.String(), unwanted) {
			t.Errorf("the supervisor log has a %q line for the refused attempt:\n%s", unwanted, supervisorLog.String())
		}
	}
}
