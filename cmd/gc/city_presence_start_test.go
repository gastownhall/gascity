package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/citypresence"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/supervisor"
)

// seedForeignCityPresence writes another live city's presence record into the
// store gc opens for scopeRoot, as that city's running controller would.
func seedForeignCityPresence(t *testing.T, cityPath, scopeRoot string, scope citypresence.Scope) {
	t.Helper()
	store, err := openStoreAtForCityWithConfig(scopeRoot, cityPath, nil)
	if err != nil {
		t.Fatalf("opening the store at %s: %v", scopeRoot, err)
	}
	defer closeBeadStoreHandle(store) //nolint:errcheck // test cleanup
	snap, err := citypresence.Read(store)
	if err != nil {
		t.Fatalf("reading presence records: %v", err)
	}
	if _, err := citypresence.Publish(store, snap, southCity(), scope, time.Now(), citypresence.DefaultTTL, ""); err != nil {
		t.Fatalf("seeding south's presence record: %v", err)
	}
}

// stubStartRepairBlockedFlags records whether a start got past the shared
// store check: the blocked-flag repair is the first step after it that writes
// to the stores.
func stubStartRepairBlockedFlags(t *testing.T) *int {
	t.Helper()
	calls := new(int)
	prev := startRepairBlockedFlags
	t.Cleanup(func() { startRepairBlockedFlags = prev })
	startRepairBlockedFlags = func(string, *config.City, io.Writer, string) { *calls++ }
	return calls
}

// The supervisor refuses to start a city while another live city uses its
// city store, before anything writes to the store, and keeps retrying it like
// any other failed start rather than parking it for an hour.
func TestReconcileCitiesRefusesACityWhoseStoreAnotherLiveCityUses(t *testing.T) {
	cityPath, reg := newLockOrderCity(t)
	t.Setenv(sharedStoreGuardEnv, "")
	seedForeignCityPresence(t, cityPath, cityPath, citypresence.CityScope())
	repairs := stubStartRepairBlockedFlags(t)
	cr := newCityRegistry()

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	rec := bdRangeInitFailureRecord(cr, canonicalTestPath(cityPath))
	if rec == nil || rec.count != 1 {
		t.Fatalf("record = %+v, want one refused start (stderr: %s)", rec, stderr.String())
	}
	for _, want := range []string{
		`another live city uses a bead store of city "lock-city"`,
		`its city store: city "south" (south-host, /srv/south)`,
		"a city store of its own",
		"GC_SHARED_STORE_GUARD=warn",
	} {
		if !strings.Contains(rec.lastError, want) {
			t.Fatalf("the refused start does not say %q:\n%s", want, rec.lastError)
		}
	}
	if *repairs != 0 {
		t.Fatalf("a refused start reached the blocked-flag repair (%d call(s)): it must stop before writing to the store", *repairs)
	}
	if wait := time.Until(rec.backoff); wait > structuralInitFailureBackoff/2 {
		t.Fatalf("refusal backoff = %s; the city must be retried soon, when the other city may have stopped", wait)
	}
}

// Under GC_SHARED_STORE_GUARD=warn the supervisor's start goes on past the
// check, and says so.
func TestPrepareCityForSupervisorGoesOnUnderTheOverride(t *testing.T) {
	cityPath, _ := newLockOrderCity(t)
	t.Setenv(sharedStoreGuardEnv, "warn")
	seedForeignCityPresence(t, cityPath, cityPath, citypresence.CityScope())
	repairs := stubStartRepairBlockedFlags(t)
	cfg, err := loadCityConfig(cityPath)
	if err != nil {
		t.Fatalf("loadCityConfig: %v", err)
	}

	var stderr bytes.Buffer
	if err := prepareCityForSupervisor(cityPath, "lock-city", cfg, &stderr, nil); err != nil && strings.Contains(err.Error(), "another live city") {
		t.Fatalf("refused under %s=warn: %v", sharedStoreGuardEnv, err)
	}
	if *repairs != 1 {
		t.Fatalf("the start did not get past the shared store check under the override (repairs=%d, stderr: %s)", *repairs, stderr.String())
	}
	if !strings.Contains(stderr.String(), "gc supervisor: city 'lock-city': warning: another live city") || !strings.Contains(stderr.String(), "GC_SHARED_STORE_GUARD=warn lets the city start anyway") {
		t.Fatalf("the override did not warn:\n%s", stderr.String())
	}
}

// gc start --foreground refuses the same way, before its controller starts,
// and so does the --dry-run preview.
func TestStartStandaloneRefusesACityWhoseRigStoreAnotherLiveCityUses(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		name := "foreground"
		if dryRun {
			name = "dry-run"
		}
		t.Run(name, func(t *testing.T) {
			cityPath := t.TempDir()
			clearInheritedBeadsEnv(t)
			t.Setenv(sharedStoreGuardEnv, "")
			t.Setenv("GC_HOME", t.TempDir())
			t.Chdir(t.TempDir())
			if err := os.MkdirAll(filepath.Join(cityPath, citylayout.RuntimeRoot), 0o755); err != nil {
				t.Fatal(err)
			}
			rigPath := filepath.Join(cityPath, "rigs", "alpha")
			if err := os.MkdirAll(rigPath, 0o755); err != nil {
				t.Fatal(err)
			}
			cityTOML := "[workspace]\nname = \"north\"\n\n[beads]\nprovider = \"file\"\n\n[daemon]\nsession_reconciler = \"legacy\"\n\n[[rigs]]\nname = \"alpha\"\npath = \"rigs/alpha\"\n"
			if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityTOML), 0o644); err != nil {
				t.Fatal(err)
			}
			oldBuild := buildSessionProviderByName
			oldDry := dryRunMode
			t.Cleanup(func() {
				buildSessionProviderByName = oldBuild
				dryRunMode = oldDry
			})
			// The session provider is built after the check. A start that
			// gets that far fails here at once, instead of running a
			// controller the test would have to stop.
			providerBuilt := false
			buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
				providerBuilt = true
				return nil, errors.New("stop here: the start got past the shared bead store check")
			}
			dryRunMode = dryRun
			seedForeignCityPresence(t, cityPath, rigPath, citypresence.RigScope("alpha"))
			repairs := stubStartRepairBlockedFlags(t)

			var stdout, stderr bytes.Buffer
			if code := doStartStandalone([]string{cityPath}, !dryRun, &stdout, &stderr); code != 1 {
				t.Fatalf("doStartStandalone exit = %d, want 1\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
			}
			for _, want := range []string{
				`gc start: another live city uses a bead store of city "north"`,
				`rig alpha: city "south" (south-host, /srv/south) uses this store as rig alpha`,
				"rename rig alpha in one of the two cities",
			} {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("stderr does not say %q:\n%s", want, stderr.String())
				}
			}
			if providerBuilt || strings.Contains(stdout.String(), "Controller started") {
				t.Fatalf("the start went on past the refusal:\nstdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
			}
			if *repairs != 0 {
				t.Fatalf("a refused start reached the blocked-flag repair")
			}
		})
	}
}

// newSharedStoreRigAddCity is a file-provider city with a rig directory whose
// store, as the shared-store check opens it, already holds south's live
// record for rig scope.
func newSharedStoreRigAddCity(t *testing.T, scope citypresence.Scope) (cityPath, rigPath string) {
	t.Helper()
	cityPath = t.TempDir()
	writeSchema2RigCity(t, cityPath, "north", "[workspace]\n\n[beads]\nprovider = \"file\"\n", "")
	clearInheritedBeadsEnv(t)
	t.Setenv("GC_BEADS", "file")
	rigPath = filepath.Join(cityPath, "rigs", "alpha")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}
	f := &presenceFixture{city: cityPath, stores: map[string]*beads.MemStore{}, openErr: map[string]error{}}
	f.installOpener(t)
	f.otherCity(t, rigPath, southCity(), scope, time.Now())
	return cityPath, rigPath
}

// gc rig add refuses a rig whose store another live city uses as the same
// rig, before city.toml changes.
func TestRigAddRefusesAStoreAnotherLiveCityUsesAsTheSameRig(t *testing.T) {
	cityPath, rigPath := newSharedStoreRigAddCity(t, citypresence.RigScope("alpha"))
	t.Setenv(sharedStoreGuardEnv, "")

	var stdout, stderr bytes.Buffer
	if code := doRigAdd(fsys.OSFS{}, cityPath, rigPath, nil, "", "", "", false, false, &stdout, &stderr); code == 0 {
		t.Fatalf("gc rig add accepted a store another live city uses as the same rig\nstdout:\n%s", stdout.String())
	}
	for _, want := range []string{
		`gc rig add: another live city uses a bead store of city "north"`,
		`rig alpha: city "south" (south-host, /srv/south) uses this store as rig alpha`,
		"To add the rig anyway, run gc rig add with GC_SHARED_STORE_GUARD=warn",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr does not say %q:\n%s", want, stderr.String())
		}
	}
	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "alpha") {
		t.Fatalf("a refused rig add wrote city.toml:\n%s", data)
	}
}

// Under the override the rig is added, with the conflict as a warning.
func TestRigAddAddsASharedRigUnderTheOverride(t *testing.T) {
	cityPath, rigPath := newSharedStoreRigAddCity(t, citypresence.RigScope("alpha"))
	t.Setenv(sharedStoreGuardEnv, "warn")

	var stdout, stderr bytes.Buffer
	if code := doRigAdd(fsys.OSFS{}, cityPath, rigPath, nil, "", "", "", false, false, &stdout, &stderr); code != 0 {
		t.Fatalf("gc rig add refused under %s=warn:\n%s", sharedStoreGuardEnv, stderr.String())
	}
	if !strings.Contains(stderr.String(), "gc rig add: warning: another live city") || !strings.Contains(stderr.String(), "GC_SHARED_STORE_GUARD=warn lets the rig be added anyway") {
		t.Fatalf("the override did not warn:\n%s", stderr.String())
	}
}

// gc init warns when the city store it attached is another live city's, and
// goes on: the supervisor's start of the new city is what refuses.
func TestFinalizeInitWarnsWhenItsCityStoreIsAnotherLiveCitys(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	disableBootstrapForTests(t)
	cityPath := filepath.Join(t.TempDir(), "north")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureCityScaffold(cityPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"north\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	seedForeignCityPresence(t, cityPath, cityPath, citypresence.CityScope())
	registered := false
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(string, string, io.Writer, io.Writer) (bool, int) {
		registered = true
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	if code := finalizeInit(cityPath, &stdout, &stderr, initFinalizeOptions{commandName: "gc init", skipProviderReadiness: true}); code != 0 {
		t.Fatalf("finalizeInit = %d, want 0: %s", code, stderr.String())
	}
	for _, want := range []string{
		`gc init: warning: another live city uses a bead store of city "north"`,
		`its city store: city "south" (south-host, /srv/south)`,
		"gc init: warning: gc start refuses this city while it lasts",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr does not say %q:\n%s", want, stderr.String())
		}
	}
	if !registered {
		t.Fatal("a warning stopped init before it registered the city")
	}
}
