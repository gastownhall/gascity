package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/configedit"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// writeStubBdForTest writes an executable bd into dir that prints version as
// its `version` line, and returns its path.
func writeStubBdForTest(t *testing.T, dir, version string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bd")
	body := "#!/bin/sh\nif [ \"${1:-}\" = version ]; then echo " + strconv.Quote("bd version "+version) + "; fi\nexit 0\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeBdPackCityForTest writes a city whose store runs through the bd pack's
// provider script on a managed Dolt server, with extraToml appended to its
// city.toml, and returns the city path and that provider.
func writeBdPackCityForTest(t *testing.T, extraToml string) (string, string) {
	t.Helper()
	clearInheritedBeadsEnv(t)
	resetWorkspaceEnvCache()
	t.Cleanup(resetWorkspaceEnvCache)
	city := t.TempDir()
	provider := "exec:" + gcBeadsBdScriptPath(city)
	body := "[workspace]\nname = \"demo\"\nprefix = \"gc\"\n\n[beads]\nprovider = " + strconv.Quote(provider) + "\n" + extraToml
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(city, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := contract.EnsureCanonicalMetadata(fsys.OSFS{}, filepath.Join(city, ".beads", "metadata.json"), contract.MetadataState{
		Database:     "dolt",
		Backend:      "dolt",
		DoltMode:     "server",
		DoltDatabase: "hq",
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_BEADS", provider)
	t.Setenv("GC_BEADS_SCOPE_ROOT", city)
	return city, provider
}

// writeBdPackRigScopeForTest writes a rig scope under city whose own bd
// commands resolveBdBinaryForScope answers with the bd on PATH, pinned city or
// not, and returns its root: a "proxied rig" in the shape bd leaves one
// (metadata naming the backend, a config.yaml carrying only the prefix), or an
// "explicit-endpoint rig" with a Dolt endpoint of its own.
func writeBdPackRigScopeForTest(t *testing.T, city, kind string) string {
	t.Helper()
	rig := filepath.Join(city, "rigs", "rr")
	if err := os.MkdirAll(filepath.Join(rig, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	mode := "server"
	switch kind {
	case "proxied rig":
		mode = "proxied-server"
		if err := os.WriteFile(filepath.Join(rig, ".beads", "config.yaml"), []byte("issue_prefix: rr\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	case "explicit-endpoint rig":
		writeRigEndpointCanonicalConfig(t, rig, contract.ConfigState{
			IssuePrefix:    "rr",
			EndpointOrigin: contract.EndpointOriginExplicit,
			EndpointStatus: contract.EndpointStatusVerified,
			DoltHost:       "127.0.0.1",
			DoltPort:       "3999",
		})
	default:
		t.Fatalf("unknown rig scope kind %q", kind)
	}
	if _, err := contract.EnsureCanonicalMetadata(fsys.OSFS{}, filepath.Join(rig, ".beads", "metadata.json"), contract.MetadataState{
		Database:     "dolt",
		Backend:      "dolt",
		DoltMode:     mode,
		DoltDatabase: "rr",
	}); err != nil {
		t.Fatal(err)
	}
	return rig
}

// TestBdPackLifecycleEnvCarriesResolvedBdBinary pins that the bd pack's ops
// run the one bd gc resolved for them (bdPackOpBdBinary): the scope's init env
// and the city's lifecycle env both carry it as an absolute BD_BIN. A
// workspace pin reaches the ops of every scope alike, a proxied or
// explicit-endpoint rig's too, though resolveBdBinaryForScope answers those
// rigs with the bd on PATH. Without a pin the ops get the bd on PATH, and a
// stale inherited BD_BIN never reaches them. With no bd anywhere BD_BIN stays
// empty, so the script reports the missing bd itself, and a provider outside
// the bd contract gets no PATH-resolved bd.
func TestBdPackLifecycleEnvCarriesResolvedBdBinary(t *testing.T) {
	for _, scope := range []string{"city", "proxied rig", "explicit-endpoint rig"} {
		for _, tc := range []struct {
			name       string
			pin        bool
			pathBd     bool
			ambient    string
			otherProv  bool
			wantPinned bool
			wantEmpty  bool
		}{
			{name: "no pin, bd on PATH", pathBd: true},
			{name: "workspace.env BD_BIN pin", pin: true, pathBd: true, wantPinned: true},
			{name: "stale relative inherited BD_BIN", pathBd: true, ambient: "stale/bd"},
			{name: "no bd anywhere", wantEmpty: true},
			{name: "provider outside the bd contract", pathBd: true, otherProv: true, wantEmpty: true},
		} {
			t.Run(scope+"/"+tc.name, func(t *testing.T) {
				pathDir := t.TempDir()
				pinnedBd := writeStubBdForTest(t, t.TempDir(), "9.9.9")
				extra := ""
				if tc.pin {
					extra = "\n[workspace.env]\nBD_BIN = " + strconv.Quote(pinnedBd) + "\n"
				}
				city, provider := writeBdPackCityForTest(t, extra)
				root := city
				if scope != "city" {
					root = writeBdPackRigScopeForTest(t, city, scope)
				}
				pathBd := ""
				if tc.pathBd {
					pathBd = writeStubBdForTest(t, pathDir, "9.9.9")
				}
				t.Setenv("PATH", pathDir)
				t.Setenv("BD_BIN", tc.ambient)
				if tc.otherProv {
					provider = "exec:" + filepath.Join(t.TempDir(), "other-provider")
				}

				want := pathBd
				if tc.wantPinned {
					want = pinnedBd
				}
				if tc.wantEmpty {
					want = ""
				} else if resolved, pinned, err := bdPackOpBdBinary(city, root); err != nil || resolved != want || pinned != tc.wantPinned {
					t.Fatalf("bdPackOpBdBinary = %q, pinned=%t, %v; want %q, pinned=%t", resolved, pinned, err, want, tc.wantPinned)
				}

				lifecycle, err := providerLifecycleProcessEnvWithError(city, provider)
				if err != nil {
					t.Fatalf("providerLifecycleProcessEnvWithError: %v", err)
				}
				scopeInit, err := providerLifecycleProcessEnvForScopeInitWithError(city, root, provider)
				if err != nil {
					t.Fatalf("providerLifecycleProcessEnvForScopeInitWithError: %v", err)
				}
				for name, env := range map[string][]string{"city lifecycle env": lifecycle, "scope init env": scopeInit} {
					got, ok := runtimeEnvEntriesToMap(env)["BD_BIN"]
					if want == "" {
						if got != "" {
							t.Errorf("%s BD_BIN = %q, want empty", name, got)
						}
						continue
					}
					if !ok || got != want || !filepath.IsAbs(got) {
						t.Errorf("%s BD_BIN = %q (present=%t), want the resolved %q", name, got, ok, want)
					}
				}
			})
		}
	}
}

// bootstrapGateFixture is a city whose own scope inits through a fake bd pack
// script on a managed Dolt port, with every seam the bootstrap schema gate and
// the steps after it reach replaced by a recorder.
type bootstrapGateFixture struct {
	city     string
	database string
	// bdPath is the bd the scope resolves, the stub first on PATH.
	bdPath string
	// preexisting lists the database in the catalog before the init;
	// listErr fails every catalog listing.
	preexisting bool
	listErr     error
	// gap is what the gate's schema read returns.
	gap      bdSchemaGap
	gapFound bool
	gapErr   error
	// lists counts managed catalog listings; reads counts schema reads.
	lists, reads, waits, verifies int
	initRan                       bool
	// initMarker gets a line each time the fake bd pack init runs.
	initMarker string
	// droppedAfter is how many inits had run when the operator dropped the
	// database: the catalog lists it again only once another init runs.
	droppedAfter int
}

const bootstrapGateStubBdVersion = "99.0.0"

// newBootstrapGateFixture builds the fixture; publishPort false leaves the
// managed port unresolvable.
func newBootstrapGateFixture(t *testing.T, publishPort bool) *bootstrapGateFixture {
	t.Helper()
	clearInheritedBeadsEnv(t)
	resetWorkspaceEnvCache()
	t.Cleanup(resetWorkspaceEnvCache)
	f := &bootstrapGateFixture{city: t.TempDir(), database: "hq", gapFound: true}
	body := "[workspace]\nname = \"demo\"\nprefix = \"gc\"\n"
	if err := os.WriteFile(filepath.Join(f.city, "city.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	beadsDir := filepath.Join(f.city, ".beads")
	if err := os.MkdirAll(filepath.Join(beadsDir, "hooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := contract.EnsureCanonicalMetadata(fsys.OSFS{}, filepath.Join(beadsDir, "metadata.json"), contract.MetadataState{
		Database:     "dolt",
		Backend:      "dolt",
		DoltMode:     "server",
		DoltDatabase: f.database,
	}); err != nil {
		t.Fatal(err)
	}
	// A gc-managed hook that installBeadHooks removes: still present after
	// init means hook install never ran.
	if err := os.WriteFile(filepath.Join(beadsDir, "hooks", "on_create"), []byte("#!/bin/sh\n# Installed by gc\n\"$GC_BIN\" event emit\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stubDir := t.TempDir()
	f.bdPath = writeStubBdForTest(t, stubDir, bootstrapGateStubBdVersion)
	t.Setenv("PATH", stubDir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	t.Setenv("BD_BIN", "")

	initMarker := filepath.Join(t.TempDir(), "init-ran")
	f.initMarker = initMarker
	script := filepath.Join(t.TempDir(), "gc-beads-bd")
	scriptBody := fmt.Sprintf(`#!/bin/sh
set -eu
case "$1" in
  init)
    echo init >> %q
    [ -e "$2/.beads/.local_version" ] || printf '%%s\n' "$BD_BIN" > "$2/.beads/.local_version"
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`, initMarker)
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", f.city)
	if publishPort {
		stop := publishRejectingManagedDoltRuntimeForTest(t, f.city)
		t.Cleanup(stop)
	}

	initRan := func() bool {
		_, err := os.Stat(initMarker)
		return err == nil
	}
	oldList := managedDoltListUserDatabases
	managedDoltListUserDatabases = func(string) ([]string, error) {
		f.lists++
		if f.listErr != nil {
			return nil, f.listErr
		}
		if f.preexisting || f.initRuns(t) > f.droppedAfter {
			return []string{f.database}, nil
		}
		return nil, nil
	}
	oldFinalize := finalizeCanonicalBdScopeInitForProvider
	finalizeCanonicalBdScopeInitForProvider = func(string, string, string, string) error { return nil }
	oldWait := initAndHookDirWaitForScopeReady
	initAndHookDirWaitForScopeReady = func(context.Context, string, string, time.Time) error {
		f.waits++
		return nil
	}
	oldVerify := verifyManagedDoltDatabaseExistsAfterInit
	verifyManagedDoltDatabaseExistsAfterInit = func(string, string, string) error {
		f.verifies++
		return nil
	}
	oldDeps := liveBdBootstrapGateDeps
	liveBdBootstrapGateDeps.read = func(_ string, scope bdSchemaScope) (bdSchemaGap, bool, error) {
		f.reads++
		f.initRan = initRan()
		if !samePath(scope.root, f.city) {
			t.Errorf("schema read for scope %q, want the city %q", scope.root, f.city)
		}
		return f.gap, f.gapFound, f.gapErr
	}
	t.Cleanup(func() {
		managedDoltListUserDatabases = oldList
		finalizeCanonicalBdScopeInitForProvider = oldFinalize
		initAndHookDirWaitForScopeReady = oldWait
		verifyManagedDoltDatabaseExistsAfterInit = oldVerify
		liveBdBootstrapGateDeps = oldDeps
	})
	return f
}

// setGap makes the gate's schema read report the database at observed.
func (f *bootstrapGateFixture) setGap(observed proxyendpoint.Cursors) {
	linked := linkedCursorsForTest()
	f.gap = bdSchemaGap{
		scope:    bdSchemaScope{root: f.city},
		database: f.database,
		observed: observed,
		linked:   linked,
	}
	f.gapFound = observed != linked
}

// witnessPath is the scope's bootstrap witness, which the fake init writes
// when it is absent.
func (f *bootstrapGateFixture) witnessPath() string {
	return filepath.Join(f.city, ".beads", ".local_version")
}

// putBackingStoreOnDisk puts a directory named name in the managed Dolt
// server's data directory, the way a store the server has not registered yet
// sits on its disk.
func (f *bootstrapGateFixture) putBackingStoreOnDisk(t *testing.T, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(f.city, ".beads", "dolt", name, ".dolt"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// hookInstallRan reports whether installBeadHooks ran over the scope.
func (f *bootstrapGateFixture) hookInstallRan() bool {
	_, err := os.Stat(filepath.Join(f.city, ".beads", "hooks", "on_create"))
	return os.IsNotExist(err)
}

// initRuns counts the runs of the fake bd pack init.
func (f *bootstrapGateFixture) initRuns(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(f.initMarker)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

// pinBd pins a stub bd through [workspace.env] BD_BIN in the city's
// city.toml.
func (f *bootstrapGateFixture) pinBd(t *testing.T) string {
	t.Helper()
	pinned := writeStubBdForTest(t, t.TempDir(), "98.0.0")
	body := "[workspace]\nname = \"demo\"\nprefix = \"gc\"\n\n[workspace.env]\nBD_BIN = " + strconv.Quote(pinned) + "\n"
	if err := os.WriteFile(filepath.Join(f.city, "city.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	resetWorkspaceEnvCache()
	return pinned
}

// wantRefused runs the scope's init and requires the gate's refusal.
func (f *bootstrapGateFixture) wantRefused(t *testing.T, why string) *bdBootstrapSchemaAheadError {
	t.Helper()
	err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil)
	var refused *bdBootstrapSchemaAheadError
	if !errors.As(err, &refused) {
		t.Fatalf("%s: initAndHookDirResolvingDatabase err = %v, want *bdBootstrapSchemaAheadError", why, err)
	}
	return refused
}

// wantAdopted runs the scope's init and requires it to adopt the store, with
// no refusal left kept for the scope.
func (f *bootstrapGateFixture) wantAdopted(t *testing.T, why string) {
	t.Helper()
	waits, verifies := f.waits, f.verifies
	if err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil); err != nil {
		t.Fatalf("%s: initAndHookDirResolvingDatabase: %v, want the store adopted", why, err)
	}
	if f.waits != waits+1 || f.verifies != verifies+1 || !f.hookInstallRan() {
		t.Fatalf("%s: readiness waits=%d (was %d) catalog verifies=%d (was %d) hook install ran=%t; want the store adopted", why, f.waits, waits, f.verifies, verifies, f.hookInstallRan())
	}
	if rec, err := readBdBootstrapRefusal(f.city, f.city); err != nil || rec != nil {
		t.Fatalf("%s: kept refusal = %+v, %v after the store was adopted; want none", why, rec, err)
	}
	if withheld := bdBootstrapRefusalWithholds(f.city, f.city); withheld != nil {
		t.Fatalf("%s: scope still withheld after the store was adopted: %v", why, withheld)
	}
}

// TestInitAndHookDirRefusesUnpinnedBootstrapAheadOfLinkedSchema pins the
// bootstrap schema gate: when an unpinned bd from PATH bootstraps a database
// that was not in the managed catalog and leaves it ahead of the linked
// library's schema on either lane, init refuses with a typed error naming the
// bd, its version, both schemas and the pin remedy, before the readiness wait,
// the catalog verify and hook install. A gap read error fails init rather than
// proceeding as verified, and with no managed port the gate never runs.
func TestInitAndHookDirRefusesUnpinnedBootstrapAheadOfLinkedSchema(t *testing.T) {
	linked := linkedCursorsForTest()
	for _, tc := range []struct {
		name     string
		observed proxyendpoint.Cursors
	}{
		{"main lane ahead", proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored}},
		{"only the ignored lane ahead", proxyendpoint.Cursors{Main: linked.Main, Ignored: linked.Ignored + 1}},
		{"main behind and ignored ahead", proxyendpoint.Cursors{Main: linked.Main - 1, Ignored: linked.Ignored + 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBootstrapGateFixture(t, true)
			f.setGap(tc.observed)

			err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil)
			var refused *bdBootstrapSchemaAheadError
			if !errors.As(err, &refused) {
				t.Fatalf("initAndHookDirResolvingDatabase err = %v, want *bdBootstrapSchemaAheadError", err)
			}
			if !f.initRan {
				t.Fatal("the gate read the schema before the bootstrap ran")
			}
			for _, want := range []string{f.bdPath, "bd version " + bootstrapGateStubBdVersion, `"hq"`, bdSchemaCursors(tc.observed), bdSchemaCursors(linked), "[workspace.env] BD_BIN"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refusal %q does not name %q", err, want)
				}
			}
			if f.waits != 0 || f.verifies != 0 || f.hookInstallRan() {
				t.Fatalf("after the refusal: readiness waits=%d, catalog verifies=%d, hook install ran=%t; want none", f.waits, f.verifies, f.hookInstallRan())
			}
		})
	}

	t.Run("gap read error", func(t *testing.T) {
		f := newBootstrapGateFixture(t, true)
		f.gapErr = errors.New("connection refused")
		err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil)
		if err == nil || !strings.Contains(err.Error(), `verifying the schema of database "hq" that this bootstrap created`) || !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("err = %v, want the schema read failure in context", err)
		}
		if f.waits != 0 || f.hookInstallRan() {
			t.Fatalf("init proceeded past an unverified bootstrap: waits=%d hook install ran=%t", f.waits, f.hookInstallRan())
		}
	})

	t.Run("catalog unreadable before init", func(t *testing.T) {
		f := newBootstrapGateFixture(t, true)
		f.setGap(proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored})
		f.listErr = errors.New("connection refused")
		err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil)
		for _, want := range []string{`database "hq"`, "before initializing scope", "listing the managed Dolt catalog", "connection refused"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want the catalog listing failure in context (%q)", err, want)
			}
		}
		if _, statErr := os.Stat(f.witnessPath()); !os.IsNotExist(statErr) {
			t.Fatalf("bootstrap witness stat = %v, want absent: init ran without knowing whether it creates the database", statErr)
		}
		if f.reads != 0 || f.waits != 0 || f.hookInstallRan() {
			t.Fatalf("init went on past an unreadable catalog: schema reads=%d readiness waits=%d hook install ran=%t", f.reads, f.waits, f.hookInstallRan())
		}
	})

	t.Run("managed port unresolvable before init", func(t *testing.T) {
		f := newBootstrapGateFixture(t, false)
		f.setGap(proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored})
		if err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil); err != nil {
			t.Fatalf("initAndHookDirResolvingDatabase: %v", err)
		}
		if f.lists != 0 || f.reads != 0 {
			t.Fatalf("gate ran without a managed port: catalog listings=%d schema reads=%d", f.lists, f.reads)
		}
	})
}

// TestBootstrapSchemaGateKeepsTheDatabaseItRefuses pins that a refusal is not
// a rollback, and that it outlives the start that made it. A client can write
// to the database as soon as the bootstrap creates it, so gc never drops it,
// and the scope's bootstrap witness stays as the init left it, whether the
// init wrote it or found it. The refusal says so, says gc refuses the database
// at every later start, and names the operator's two ways to settle it. gc
// keeps the refusal for the scope, and every later init judges the kept
// database before it runs bd over it again: while the database is still ahead
// and the bd still unpinned, the init refuses it again and nothing adopts it.
func TestBootstrapSchemaGateKeepsTheDatabaseItRefuses(t *testing.T) {
	linked := linkedCursorsForTest()
	ahead := proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored}
	for _, tc := range []struct {
		name           string
		witnessExisted bool
	}{
		{name: "witness the init wrote"},
		{name: "witness that existed before the init", witnessExisted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBootstrapGateFixture(t, true)
			f.setGap(ahead)
			wantWitness := f.bdPath + "\n"
			if tc.witnessExisted {
				wantWitness = "operator\n"
				if err := os.WriteFile(f.witnessPath(), []byte(wantWitness), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			refusal := f.wantRefused(t, "the bootstrap")
			for _, want := range []string{"gc keeps the database", "refuses it at every later start", `drop database "hq"`, "while the city is down or the rig still suspended", "[workspace.env] BD_BIN"} {
				if !strings.Contains(refusal.Error(), want) {
					t.Errorf("refusal %q does not say %q", refusal, want)
				}
			}
			if got, readErr := os.ReadFile(f.witnessPath()); readErr != nil || string(got) != wantWitness {
				t.Fatalf("bootstrap witness = %q, %v after the refusal; want %q, left as the init left it", got, readErr, wantWitness)
			}
			rec, err := readBdBootstrapRefusal(f.city, f.city)
			if err != nil || rec == nil || rec.Database != "hq" || rec.BdPath != f.bdPath || rec.Refusal != refusal.Error() {
				t.Fatalf("kept refusal = %+v, %v; want database \"hq\", bd %q and the refusal the operator was given", rec, err, f.bdPath)
			}
			if withheld := bdBootstrapRefusalWithholds(f.city, f.city); withheld == nil || !strings.Contains(withheld.Error(), refusal.Error()) {
				t.Fatalf("scope withheld = %v after the refusal, want it withheld with the refusal", withheld)
			}

			// Every later start finds the kept database and judges it before
			// the bd pack's init runs bd over it again.
			runs := f.initRuns(t)
			for _, start := range []string{"the next start", "the start after it"} {
				reads := f.reads
				again := f.wantRefused(t, start)
				if f.reads != reads+1 || f.initRuns(t) != runs {
					t.Fatalf("%s: schema reads=%d (was %d) bd pack inits=%d (was %d); want the kept database judged before the init", start, f.reads, reads, f.initRuns(t), runs)
				}
				if f.waits != 0 || f.verifies != 0 || f.hookInstallRan() {
					t.Fatalf("%s adopted the kept database: readiness waits=%d catalog verifies=%d hook install ran=%t", start, f.waits, f.verifies, f.hookInstallRan())
				}
				if again.bdPath != f.bdPath || !strings.Contains(again.Error(), "bd version "+bootstrapGateStubBdVersion) {
					t.Fatalf("%s: refusal %q does not name the bd %q that created the database", start, again, f.bdPath)
				}
			}
		})
	}
}

// TestBootstrapSchemaGateSettlesAKeptRefusal pins what ends a refusal gc kept:
// an operator's pin (the init adopts the database through the pinned bd), a
// gc whose linked library reads the database's schema (the init judges it
// before and after the bd pack's init, finds it no longer ahead, and adopts
// it), and a database dropped and bootstrapped again at the linked schema.
// Each adopts the store and removes the refusal, so the scope is no longer
// withheld. A refusal kept for another database of the scope does not hold the
// one the init names.
func TestBootstrapSchemaGateSettlesAKeptRefusal(t *testing.T) {
	linked := linkedCursorsForTest()
	ahead := proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored}
	for _, tc := range []struct {
		name   string
		settle func(t *testing.T, f *bootstrapGateFixture)
		// wantReads is the number of schema reads the settling init makes.
		wantReads int
	}{
		{"an operator's pin", func(t *testing.T, f *bootstrapGateFixture) { f.pinBd(t) }, 0},
		{"a gc linking the database's schema", func(_ *testing.T, f *bootstrapGateFixture) { f.setGap(linked) }, 2},
		{"the database dropped and bootstrapped again at the linked schema", func(t *testing.T, f *bootstrapGateFixture) {
			f.droppedAfter = f.initRuns(t)
			f.setGap(linked)
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBootstrapGateFixture(t, true)
			f.setGap(ahead)
			_ = f.wantRefused(t, "the bootstrap")

			tc.settle(t, f)
			reads := f.reads
			f.wantAdopted(t, "the settling start")
			if f.reads != reads+tc.wantReads {
				t.Fatalf("the settling start made %d schema read(s), want %d", f.reads-reads, tc.wantReads)
			}
		})
	}

	t.Run("a refusal kept for another database", func(t *testing.T) {
		f := newBootstrapGateFixture(t, true)
		f.preexisting = true
		f.setGap(ahead)
		if err := recordBdBootstrapRefusal(f.city, &bdBootstrapSchemaAheadError{scope: f.city, database: "old", bdPath: f.bdPath, observed: ahead, linked: linked}); err != nil {
			t.Fatal(err)
		}
		f.wantAdopted(t, "the start naming database \"hq\"")
		if f.reads != 0 {
			t.Fatalf("schema reads = %d, want the preexisting database adopted unjudged", f.reads)
		}
	})
}

// TestBootstrapSchemaGateKeptRefusalFailsClosed pins that an init which
// cannot judge a kept refusal does not adopt the store: with no managed Dolt
// port to read the kept database's schema through, whether the gate refused
// the bootstrap or never judged it, or a kept refusal that cannot be read, the
// init fails before the bd pack's init runs, and the scope stays withheld.
func TestBootstrapSchemaGateKeptRefusalFailsClosed(t *testing.T) {
	linked := linkedCursorsForTest()
	ahead := proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored}
	for _, tc := range []struct {
		name        string
		publishPort bool
		keep        func(t *testing.T, f *bootstrapGateFixture)
		want        []string
	}{
		{"no managed Dolt port", false, func(t *testing.T, f *bootstrapGateFixture) {
			if err := recordBdBootstrapRefusal(f.city, &bdBootstrapSchemaAheadError{scope: f.city, database: f.database, bdPath: f.bdPath, observed: ahead, linked: linked}); err != nil {
				t.Fatal(err)
			}
		}, []string{"whose refused bootstrap gc keeps", "the managed Dolt port does not resolve"}},
		{"no managed Dolt port for a bootstrap never judged", false, func(t *testing.T, f *bootstrapGateFixture) {
			if err := recordBdBootstrapPending(f.city, &bdBootstrapProvenance{scope: f.city, database: f.database, bdPath: f.bdPath}); err != nil {
				t.Fatal(err)
			}
		}, []string{"whose unjudged bootstrap gc keeps", "the managed Dolt port does not resolve"}},
		{"an unreadable kept refusal", true, func(t *testing.T, f *bootstrapGateFixture) {
			path := bdBootstrapRefusalPath(f.city, f.city)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, []string{"decoding the bootstrap refusal kept at"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBootstrapGateFixture(t, tc.publishPort)
			f.setGap(ahead)
			tc.keep(t, f)

			err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil)
			for _, want := range tc.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("initAndHookDirResolvingDatabase err = %v, want it to fail with %q", err, want)
				}
			}
			if f.initRuns(t) != 0 || f.waits != 0 || f.hookInstallRan() {
				t.Fatalf("init went on past a refusal it could not judge: bd pack inits=%d readiness waits=%d hook install ran=%t", f.initRuns(t), f.waits, f.hookInstallRan())
			}
			if withheld := bdBootstrapRefusalWithholds(f.city, f.city); withheld == nil {
				t.Fatal("scope served after an init that could not judge its kept refusal")
			}
		})
	}
}

// TestBootstrapSchemaGateJudgesABootstrapItNeverJudged pins that gc keeps a
// fresh bootstrap as a pending refusal until the gate judges it, so a start
// that fails after the bd pack's init created the database, and before the
// gate judged it, leaves the database to the next start's judgment rather
// than to its adoption as preexisting. The first start fails on the gate's own
// schema read, or on the provider's finalize after the bd pack's init. Its
// failure is not structural, so the supervisor retries it on the transient
// schedule, and the pending refusal withholds the scope meanwhile. The retry
// judges the database before the bd pack's init runs over it: a database
// ahead of the linked library is refused before any second init, readiness
// wait or hook install, and the gate's refusal replaces the pending one. A
// database at the linked schema is adopted, which settles the pending refusal.
// A database the retry's own init leaves ahead, finishing the interrupted
// bootstrap, is judged after that init too, and refused.
func TestBootstrapSchemaGateJudgesABootstrapItNeverJudged(t *testing.T) {
	linked := linkedCursorsForTest()
	ahead := proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored}
	failures := []struct {
		name string
		// fail makes the first start fail once the bd pack's init has
		// created the database and before the gate judges it; heal undoes it.
		fail, heal func(f *bootstrapGateFixture)
		want       string
	}{
		{
			name: "the gate's schema read fails",
			fail: func(f *bootstrapGateFixture) { f.gapErr = errors.New("connection refused") },
			heal: func(f *bootstrapGateFixture) { f.gapErr = nil },
			want: `verifying the schema of database "hq" that this bootstrap created`,
		},
		{
			name: "the provider's finalize fails",
			fail: func(*bootstrapGateFixture) {
				finalizeCanonicalBdScopeInitForProvider = func(string, string, string, string) error {
					return errors.New("finalize: connection refused")
				}
			},
			heal: func(*bootstrapGateFixture) {
				finalizeCanonicalBdScopeInitForProvider = func(string, string, string, string) error { return nil }
			},
			want: "finalize: connection refused",
		},
	}
	retries := []struct {
		name string
		// before is the schema the retry reads until its bd pack's init runs,
		// after the one that init leaves.
		before, after proxyendpoint.Cursors
		refused       bool
		// wantInits counts the bd pack's inits over both starts; wantReads
		// counts the retry's schema reads.
		wantInits, wantReads int
	}{
		{name: "retry finds the database ahead", before: ahead, after: ahead, refused: true, wantInits: 1, wantReads: 1},
		{name: "retry finds it at the linked schema", before: linked, after: linked, wantInits: 2, wantReads: 2},
		{name: "retry's own init leaves it ahead", after: ahead, refused: true, wantInits: 2, wantReads: 2},
	}
	for _, failure := range failures {
		for _, retry := range retries {
			t.Run(failure.name+"/"+retry.name, func(t *testing.T) {
				f := newBootstrapGateFixture(t, true)
				failure.fail(f)
				err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil)
				if err == nil || !strings.Contains(err.Error(), failure.want) {
					t.Fatalf("first start err = %v, want it to fail with %q", err, failure.want)
				}
				if isStructuralInitFailureMessage(err.Error()) {
					t.Fatalf("first start failure %q reads as structural, want it retried on the transient schedule", err)
				}
				if f.initRuns(t) != 1 || f.waits != 0 || f.hookInstallRan() {
					t.Fatalf("first start: bd pack inits=%d readiness waits=%d hook install ran=%t; want the database created and nothing adopted", f.initRuns(t), f.waits, f.hookInstallRan())
				}
				rec, err := readBdBootstrapRefusal(f.city, f.city)
				if err != nil || rec == nil || !rec.Pending || rec.Database != f.database || rec.BdPath != f.bdPath {
					t.Fatalf("kept refusal after the first start = %+v, %v; want the bootstrap of %q by %q kept pending", rec, err, f.database, f.bdPath)
				}
				if withheld := bdBootstrapRefusalWithholds(f.city, f.city); withheld == nil || !strings.Contains(withheld.Error(), "until its unjudged bootstrap is settled") || !strings.Contains(withheld.Error(), "has not been judged") {
					t.Fatalf("scope withheld = %v while its bootstrap is unjudged, want it withheld as unjudged", withheld)
				}

				failure.heal(f)
				counted := liveBdBootstrapGateDeps.read
				liveBdBootstrapGateDeps.read = func(cityPath string, scope bdSchemaScope) (bdSchemaGap, bool, error) {
					if f.initRuns(t) > 1 {
						f.setGap(retry.after)
					} else {
						f.setGap(retry.before)
					}
					return counted(cityPath, scope)
				}
				reads := f.reads
				if retry.refused {
					refusal := f.wantRefused(t, "the retry")
					if f.waits != 0 || f.verifies != 0 || f.hookInstallRan() {
						t.Fatalf("the retry adopted the database: readiness waits=%d catalog verifies=%d hook install ran=%t", f.waits, f.verifies, f.hookInstallRan())
					}
					if refusal.bdPath != f.bdPath || !strings.Contains(refusal.Error(), "bd version "+bootstrapGateStubBdVersion) {
						t.Fatalf("refusal %q does not name the bd %q that bootstrapped the database", refusal, f.bdPath)
					}
					if rec, err := readBdBootstrapRefusal(f.city, f.city); err != nil || rec == nil || rec.Pending || rec.Refusal != refusal.Error() {
						t.Fatalf("kept refusal after the retry = %+v, %v; want the gate's refusal in place of the pending one", rec, err)
					}
				} else {
					f.wantAdopted(t, "the retry")
				}
				if f.initRuns(t) != retry.wantInits || f.reads != reads+retry.wantReads {
					t.Fatalf("bd pack inits=%d schema reads at the retry=%d; want %d inits and %d reads", f.initRuns(t), f.reads-reads, retry.wantInits, retry.wantReads)
				}
			})
		}
	}
}

// TestBdBootstrapRefusalIsKeptPerScope pins where gc keeps a refusal: one
// record per scope under the city's runtime directory, not in the scope's
// .beads (a failed gc rig add removes that), found under any spelling of the
// scope's path (a path relative to the city, a symlink to the scope), and
// separate from every other scope's.
func TestBdBootstrapRefusalIsKeptPerScope(t *testing.T) {
	city := t.TempDir()
	rig := filepath.Join(city, "rigs", "rr")
	other := filepath.Join(city, "rigs", "other")
	for _, dir := range []string{rig, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "rr-link")
	if err := os.Symlink(rig, link); err != nil {
		t.Fatal(err)
	}
	linked := linkedCursorsForTest()
	refusal := &bdBootstrapSchemaAheadError{scope: rig, database: "rr", bdPath: "/usr/local/bin/bd", bdVersion: "bd version 1.4.0", observed: proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored}, linked: linked}
	if err := recordBdBootstrapRefusal(city, refusal); err != nil {
		t.Fatalf("recordBdBootstrapRefusal: %v", err)
	}
	path := bdBootstrapRefusalPath(city, rig)
	if !strings.HasPrefix(path, filepath.Join(city, ".gc", "runtime")+string(filepath.Separator)) {
		t.Fatalf("refusal kept at %s, want it under the city's runtime directory", path)
	}
	for _, spelling := range []string{rig, filepath.Join("rigs", "rr"), link} {
		rec, err := readBdBootstrapRefusal(city, spelling)
		if err != nil || rec == nil || rec.Database != "rr" || rec.BdVersion != "bd version 1.4.0" || rec.Refusal != refusal.Error() {
			t.Fatalf("readBdBootstrapRefusal(%q) = %+v, %v; want the refusal kept for the rig", spelling, rec, err)
		}
	}
	if rec, err := readBdBootstrapRefusal(city, other); err != nil || rec != nil {
		t.Fatalf("readBdBootstrapRefusal(another rig) = %+v, %v; want none", rec, err)
	}
	if withheld := bdBootstrapRefusalWithholds(city, other); withheld != nil {
		t.Fatalf("another rig withheld: %v", withheld)
	}
	if err := clearBdBootstrapRefusal(city, link); err != nil {
		t.Fatalf("clearBdBootstrapRefusal: %v", err)
	}
	if rec, err := readBdBootstrapRefusal(city, rig); err != nil || rec != nil {
		t.Fatalf("refusal after clearing = %+v, %v; want none", rec, err)
	}
	if err := clearBdBootstrapRefusal(city, rig); err != nil {
		t.Fatalf("clearing a scope with no refusal: %v", err)
	}
}

// TestBootstrapSchemaGateHonorsExplicitPin pins that an operator's pin is
// consent: a bootstrap by a bd pinned through [workspace.env] BD_BIN, or by
// an inherited absolute BD_BIN, that lands ahead of the linked library is not
// refused, the gate settles it from the pin before any catalog listing, and
// the bd-schema notice for the database names the pinned bd.
func TestBootstrapSchemaGateHonorsExplicitPin(t *testing.T) {
	linked := linkedCursorsForTest()
	for _, tc := range []struct {
		name string
		pin  func(t *testing.T, f *bootstrapGateFixture, pinned string)
	}{
		{"workspace.env BD_BIN", func(t *testing.T, f *bootstrapGateFixture, pinned string) {
			body := "[workspace]\nname = \"demo\"\nprefix = \"gc\"\n\n[workspace.env]\nBD_BIN = " + strconv.Quote(pinned) + "\n"
			if err := os.WriteFile(filepath.Join(f.city, "city.toml"), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			resetWorkspaceEnvCache()
		}},
		{"inherited absolute BD_BIN", func(t *testing.T, _ *bootstrapGateFixture, pinned string) {
			t.Setenv("BD_BIN", pinned)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBootstrapGateFixture(t, true)
			f.setGap(proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored})
			pinned := writeStubBdForTest(t, t.TempDir(), "98.0.0")
			tc.pin(t, f, pinned)

			if err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil); err != nil {
				t.Fatalf("initAndHookDirResolvingDatabase with a pinned bd: %v", err)
			}
			if f.lists != 0 || f.reads != 0 {
				t.Fatalf("gate acted on a pinned bootstrap: catalog listings=%d schema reads=%d", f.lists, f.reads)
			}
			if f.waits != 1 || !f.hookInstallRan() {
				t.Fatalf("init stopped short: readiness waits=%d hook install ran=%t", f.waits, f.hookInstallRan())
			}

			deps := liveBdSchemaDeps
			deps.read = func(string, bdSchemaScope) (bdSchemaGap, bool, error) { return f.gap, f.gapFound, nil }
			report := collectBdSchemaReport(newBdSchemaCity(f.city, nil), []bdSchemaScope{{label: "city", root: f.city}}, deps)
			if len(report.notices) != 1 {
				t.Fatalf("notices = %q, want one", report.notices)
			}
			// An ahead notice names the pinned bd by what it reports about
			// itself; the PATH bd that bootstrapped reports another version.
			if !strings.Contains(report.notices[0], `the pinned bd reports "bd version 98.0.0"`) || strings.Contains(report.notices[0], bootstrapGateStubBdVersion) {
				t.Fatalf("notice %q does not name the pinned bd %q alone (PATH bd %q at %s)", report.notices[0], pinned, f.bdPath, bootstrapGateStubBdVersion)
			}
		})
	}
}

// TestBootstrapSchemaGateSkipsPreexistingDatabase pins that the gate acts only
// on a database the init creates. A database that existed before the init is
// not refused at any schema (the bd-schema notice covers it): one already in
// the managed catalog, and one whose backing directory is on the managed
// server's disk but not yet in its catalog, which CREATE DATABASE IF NOT
// EXISTS adopts rather than creates, under any letter case, as the catalog
// check reads names. A fresh bootstrap at or behind the linked schema proceeds
// untouched.
func TestBootstrapSchemaGateSkipsPreexistingDatabase(t *testing.T) {
	linked := linkedCursorsForTest()
	ahead := proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored + 1}
	for _, tc := range []struct {
		name        string
		preexisting bool
		onDisk      string
		observed    proxyendpoint.Cursors
		wantReads   int
		wantLists   int
	}{
		{"preexisting database ahead", true, "", ahead, 0, 1},
		{"preexisting database behind", true, "", proxyendpoint.Cursors{Main: linked.Main - 1, Ignored: linked.Ignored}, 0, 1},
		{"database on disk but absent from the catalog, ahead", false, "hq", ahead, 0, 0},
		{"database on disk under another letter case, ahead", false, "HQ", ahead, 0, 0},
		{"fresh database at the linked schema", false, "", linked, 1, 1},
		{"fresh database behind", false, "", proxyendpoint.Cursors{Main: linked.Main - 1, Ignored: linked.Ignored}, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBootstrapGateFixture(t, true)
			f.preexisting = tc.preexisting
			f.setGap(tc.observed)
			if tc.onDisk != "" {
				f.putBackingStoreOnDisk(t, tc.onDisk)
			}

			if err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil); err != nil {
				t.Fatalf("initAndHookDirResolvingDatabase: %v", err)
			}
			if f.reads != tc.wantReads || f.lists != tc.wantLists {
				t.Fatalf("schema reads=%d catalog listings=%d, want %d reads and %d listings", f.reads, f.lists, tc.wantReads, tc.wantLists)
			}
			if f.waits != 1 || f.verifies != 1 || !f.hookInstallRan() {
				t.Fatalf("init stopped short: waits=%d verifies=%d hook install ran=%t", f.waits, f.verifies, f.hookInstallRan())
			}
			if _, err := os.Stat(f.witnessPath()); err != nil {
				t.Fatalf("bootstrap witness: %v", err)
			}
			// A fresh bootstrap kept pending until the gate passed it is
			// settled by the init that adopted the store.
			if rec, err := readBdBootstrapRefusal(f.city, f.city); err != nil || rec != nil {
				t.Fatalf("kept refusal = %+v, %v after the store was adopted; want none", rec, err)
			}
			if tc.wantReads == 0 && f.gap.aheadOfLinked() {
				// A database the gate does not judge keeps today's
				// bd-schema notice and CLI fallback.
				deps := liveBdSchemaDeps
				deps.read = func(string, bdSchemaScope) (bdSchemaGap, bool, error) { return f.gap, f.gapFound, nil }
				report := collectBdSchemaReport(newBdSchemaCity(f.city, nil), []bdSchemaScope{{label: "city", root: f.city}}, deps)
				if len(report.notices) != 1 || !strings.Contains(report.notices[0], bdSchemaCursors(f.gap.observed)) {
					t.Fatalf("notices = %q, want one carrying the preexisting database's %s", report.notices, bdSchemaCursors(f.gap.observed))
				}
			}
		})
	}
}

// TestBootstrapSchemaGateNeverListsForScopesItDoesNotServe pins that the
// gate's provenance sample never lists the managed catalog for a scope the
// managed lifecycle does not serve. With a managed port resolvable and a bd
// on PATH, the scope's kind alone keeps embedded, proxied, provider-owned,
// DoltLite and skip-managed scopes away from the listing.
func TestBootstrapSchemaGateNeverListsForScopesItDoesNotServe(t *testing.T) {
	for _, tc := range []struct {
		name     string
		backend  string
		metadata string
		journal  bool
	}{
		{"embedded scope", "", `{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"hq"}`, false},
		{"proxied-server scope", "", `{"database":"dolt","backend":"dolt","dolt_mode":"proxied-server","dolt_database":"hq"}`, false},
		{"provider-owned scope", "", `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`, true},
		{"DoltLite city", "doltlite", `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`, false},
		{"scope bound to a store gc does not serve", "", `{"backend":"dolt","storage_endpoint":"opaque-remote","storage_database":"work"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearInheritedBeadsEnv(t)
			t.Setenv("GC_BEADS", "")
			t.Setenv("GC_BEADS_SCOPE_ROOT", "")
			t.Setenv("GC_BEADS_BACKEND", tc.backend)
			t.Setenv("BD_BIN", "")
			cityPath := t.TempDir()
			if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(scopeMetadataJSONPath(cityPath), []byte(tc.metadata), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.journal {
				if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"owned\"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := writeProviderScopeOwnershipJournal(cityPath, providerScopeOwnershipJournal{
					Version: 1,
					Scopes: map[string]providerScopeOwnershipEntry{
						"city": {
							ScopePath:      normalizePathForCompare(cityPath),
							LifecycleOwner: providerScopeLifecycleOwner,
							State:          providerScopeReady,
						},
					},
				}); err != nil {
					t.Fatal(err)
				}
			}

			// Everything the sample needs besides eligibility: a bd on PATH
			// and a resolvable managed port.
			stubDir := t.TempDir()
			writeStubBdForTest(t, stubDir, bootstrapGateStubBdVersion)
			t.Setenv("PATH", stubDir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
			stop := publishRejectingManagedDoltRuntimeForTest(t, cityPath)
			defer stop()

			original := managedDoltListUserDatabases
			t.Cleanup(func() { managedDoltListUserDatabases = original })
			listed := 0
			managedDoltListUserDatabases = func(string) ([]string, error) {
				listed++
				return nil, nil
			}

			p, err := sampleBdBootstrapProvenance(cityPath, cityPath, "hq")
			if err != nil {
				t.Fatalf("sampleBdBootstrapProvenance: %v, want nil for a scope the gate does not serve", err)
			}
			if listed != 0 || p != nil {
				t.Fatalf("catalog listings=%d provenance=%+v, want no listing and no provenance for a scope the gate does not serve", listed, p)
			}
		})
	}
}

// TestBootstrapSchemaGateSamplesOnlyDatabasesOnTheCityManagedServer pins that
// the gate samples a rig only when its database lives on the city's managed
// Dolt server, whose disk and catalog the sample reads: a rig inheriting the
// city's managed endpoint is sampled, and a rig with an explicit endpoint of
// its own, whose database another server holds, is never listed or judged.
func TestBootstrapSchemaGateSamplesOnlyDatabasesOnTheCityManagedServer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		origin contract.EndpointOrigin
		want   bool
	}{
		{"rig inheriting the city's managed endpoint", contract.EndpointOriginInheritedCity, true},
		{"rig with an explicit endpoint", contract.EndpointOriginExplicit, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city, _ := writeBdPackCityForTest(t, "")
			writeRigEndpointCanonicalConfig(t, city, contract.ConfigState{
				IssuePrefix:    "gc",
				EndpointOrigin: contract.EndpointOriginManagedCity,
				EndpointStatus: contract.EndpointStatusVerified,
			})
			rig := filepath.Join(city, "rigs", "rr")
			state := contract.ConfigState{IssuePrefix: "rr", EndpointOrigin: tc.origin, EndpointStatus: contract.EndpointStatusVerified}
			if tc.origin == contract.EndpointOriginExplicit {
				state.DoltHost, state.DoltPort = "127.0.0.1", "3999"
			}
			writeRigEndpointCanonicalConfig(t, rig, state)
			if _, err := contract.EnsureCanonicalMetadata(fsys.OSFS{}, filepath.Join(rig, ".beads", "metadata.json"), contract.MetadataState{
				Database:     "dolt",
				Backend:      "dolt",
				DoltMode:     "server",
				DoltDatabase: "rr",
			}); err != nil {
				t.Fatal(err)
			}
			stubDir := t.TempDir()
			writeStubBdForTest(t, stubDir, bootstrapGateStubBdVersion)
			t.Setenv("PATH", stubDir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
			t.Setenv("BD_BIN", "")
			stop := publishRejectingManagedDoltRuntimeForTest(t, city)
			defer stop()
			original := managedDoltListUserDatabases
			t.Cleanup(func() { managedDoltListUserDatabases = original })
			listed := 0
			managedDoltListUserDatabases = func(string) ([]string, error) {
				listed++
				return nil, nil
			}

			p, err := sampleBdBootstrapProvenance(city, rig, "rr")
			if err != nil {
				t.Fatalf("sampleBdBootstrapProvenance: %v", err)
			}
			if sampled := p != nil; sampled != tc.want || (listed > 0) != tc.want {
				t.Fatalf("provenance=%+v catalog listings=%d, want sampled=%t", p, listed, tc.want)
			}
		})
	}
}

// TestManagedDoltBackingStoreExistsReadsNamesAsDoltServesThem pins the disk
// half of the gate's provenance sample: an entry of the managed Dolt server's
// data directory backs the database Dolt serves it as, '-' read as '_' and in
// any letter case, while a database Dolt dropped into its dropped-databases
// directory, another database, or a data directory that does not exist backs
// nothing.
func TestManagedDoltBackingStoreExistsReadsNamesAsDoltServesThem(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dirs      []string
		noDataDir bool
		database  string
		want      bool
	}{
		{name: "same name", dirs: []string{"hq"}, database: "hq", want: true},
		{name: "directory with '-' serving a database with '_'", dirs: []string{"my-rig"}, database: "my_rig", want: true},
		{name: "another letter case", dirs: []string{"HQ"}, database: "hq", want: true},
		{name: "other databases only", dirs: []string{"other", "hq-old"}, database: "hq"},
		{name: "dropped database", dirs: []string{filepath.Join(".dolt_dropped_databases", "hq")}, database: "hq"},
		{name: "no data directory", noDataDir: true, database: "hq"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := t.TempDir()
			dataDir := filepath.Join(city, ".beads", "dolt")
			if !tc.noDataDir {
				for _, dir := range append([]string{""}, tc.dirs...) {
					if err := os.MkdirAll(filepath.Join(dataDir, dir), 0o700); err != nil {
						t.Fatal(err)
					}
				}
			}
			got, err := managedDoltBackingStoreExists(city, tc.database)
			if err != nil || got != tc.want {
				t.Fatalf("managedDoltBackingStoreExists(%q) = %t, %v; want %t", tc.database, got, err, tc.want)
			}
		})
	}
}

// TestStartBeadsLifecycleWithholdsRefusedRig pins that a rig whose bootstrap
// the gate refused does not take the city down, and that the city does not
// serve it either. The lifecycle reports the refusal, suspends the rig, so
// that no agent is dispatched to it, and goes on to the rigs after it. The
// routes it writes carry no route to the refused rig, and the controller
// opens no store for it: the rig's entry in the store map is dark, like a
// rig whose store will not open, and every read or write of it fails with
// the refusal.
func TestStartBeadsLifecycleWithholdsRefusedRig(t *testing.T) {
	cityPath, cfg := startBeadsLifecycleFixtureForTest(t, "refused", "healthy")
	useBdSchemaNoticesForTest(t)
	refusedRoot, healthyRoot := cfg.Rigs[0].Path, cfg.Rigs[1].Path
	for i, prefix := range []string{"rf", "hl"} {
		cfg.Rigs[i].Prefix = prefix
		if err := os.MkdirAll(filepath.Join(cfg.Rigs[i].Path, ".beads"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := contract.EnsureCanonicalMetadata(fsys.OSFS{}, filepath.Join(cfg.Rigs[i].Path, ".beads", "metadata.json"), contract.MetadataState{
			Database:     "dolt",
			Backend:      "dolt",
			DoltMode:     "server",
			DoltDatabase: prefix,
		}); err != nil {
			t.Fatal(err)
		}
	}
	linked := linkedCursorsForTest()
	ahead := proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored}
	var inited []string
	old := startBeadsLifecycleInitRig
	startBeadsLifecycleInitRig = func(city, dir, _ string) error {
		inited = append(inited, dir)
		if dir != refusedRoot {
			return nil
		}
		// The gate's own check of the bootstrap: it keeps the refusal and
		// returns it.
		bootstrap := &bdBootstrapProvenance{scope: dir, database: "rf", bdPath: "/usr/local/bin/bd"}
		return bootstrap.check(city, bdBootstrapGateDeps{read: func(string, bdSchemaScope) (bdSchemaGap, bool, error) {
			return bdSchemaGap{observed: ahead, linked: linked}, true, nil
		}})
	}
	t.Cleanup(func() { startBeadsLifecycleInitRig = old })

	var stderr bytes.Buffer
	if err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr); err != nil {
		t.Fatalf("startBeadsLifecycle: %v", err)
	}
	if len(inited) != 2 || inited[1] != healthyRoot {
		t.Fatalf("rigs initialized = %v, want both, the healthy one after the refused one", inited)
	}
	for _, want := range []string{`init rig "refused" beads: refusing the bootstrap of scope`, "suspended the rig", "gc rig resume refused"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr does not say %q:\n%s", want, stderr.String())
		}
	}

	// No dispatch: the refused rig is suspended, the healthy one is not.
	st, err := loadSuspensionState(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatal(err)
	}
	if !suspensionstate.IsRigSuspended(st, "refused") || suspensionstate.IsRigSuspended(st, "healthy") {
		t.Fatalf("suspension state = %+v, want only the refused rig suspended", st.Rigs)
	}

	// No route: neither the routes the lifecycle wrote nor any later
	// collection reaches the refused rig.
	var prefixes []string
	for _, route := range collectRigRoutes(cityPath, cfg) {
		prefixes = append(prefixes, route.Prefix)
		if samePath(route.AbsDir, refusedRoot) {
			t.Fatalf("collectRigRoutes routes %q to the refused rig", route.Prefix)
		}
	}
	if len(prefixes) != 2 || prefixes[1] != "hl" {
		t.Fatalf("route prefixes = %v, want the city's and the healthy rig's", prefixes)
	}
	routes, err := os.ReadFile(filepath.Join(healthyRoot, ".beads", "routes.jsonl"))
	if err != nil || !strings.Contains(string(routes), `"prefix":"hl"`) || strings.Contains(string(routes), `"prefix":"rf"`) {
		t.Fatalf("healthy rig routes = %q, %v; want a route to itself and none to the refused rig", routes, err)
	}
	if _, err := os.Stat(filepath.Join(refusedRoot, ".beads", "routes.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("refused rig routes stat = %v, want none written", err)
	}

	// No store: the controller never opens the refused rig's store.
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	prevOpen := controllerStateOpenRigStoreAtForCity
	t.Cleanup(func() { controllerStateOpenRigStoreAtForCity = prevOpen })
	var opened []string
	controllerStateOpenRigStoreAtForCity = func(_ context.Context, opts beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		opened = append(opened, opts.ScopeRoot)
		return beads.StoreOpenResult{Store: beads.NewMemStore()}, nil
	}
	cs := &controllerState{cityPath: cityPath, cfg: cfg}
	stores := cs.buildStores(cfg)
	if len(opened) != 1 || !samePath(opened[0], healthyRoot) {
		t.Fatalf("store factory opened %v, want only the healthy rig %q", opened, healthyRoot)
	}
	if _, err := stores["healthy"].Create(beads.Bead{Title: "work", Type: "task"}); err != nil {
		t.Fatalf("healthy rig Create: %v", err)
	}
	refusedStore, ok := stores["refused"]
	if !ok {
		t.Fatal("buildStores has no entry for the refused rig, want a dark one that says why")
	}
	if _, err := refusedStore.Create(beads.Bead{Title: "work", Type: "task"}); err == nil || !strings.Contains(err.Error(), "refusing the bootstrap of scope") {
		t.Fatalf("refused rig Create err = %v, want the refusal", err)
	}
	if _, err := refusedStore.List(beads.ListQuery{AllowScan: true}); err == nil || !strings.Contains(err.Error(), "refusing the bootstrap of scope") {
		t.Fatalf("refused rig List err = %v, want the refusal", err)
	}
}

// TestRigResumeKeepsARefusedRigSuspended pins that gc rig resume's direct
// mutation, the one it makes when no API answers (doRigResume), does not lift
// the suspension of a rig whose bootstrap the schema gate refused while the
// refusal stands, since resuming it would dispatch agents to the database gc
// withholds. Once a start or reload settles the refusal, the rig resumes.
// TestControllerResumeRigKeepsARefusedRigSuspended pins the API's side.
func TestRigResumeKeepsARefusedRigSuspended(t *testing.T) {
	cityPath := t.TempDir()
	rigPath := filepath.Join(t.TempDir(), "frontend")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := "[workspace]\n\n[[rigs]]\nname = \"frontend\"\nsuspended_on_start = true\n"
	siteToml := "workspace_name = \"test-city\"\n\n[[rig]]\nname = \"frontend\"\npath = " + strconv.Quote(rigPath) + "\n"
	writeSchema2RigCity(t, cityPath, "test-city", cityToml, siteToml)
	linked := linkedCursorsForTest()
	if err := recordBdBootstrapRefusal(cityPath, &bdBootstrapSchemaAheadError{
		scope:    rigPath,
		database: "fe",
		bdPath:   "/usr/local/bin/bd",
		observed: proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored},
		linked:   linked,
	}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := doRigResume(fsys.OSFS{}, cityPath, "frontend", &stdout, &stderr); code != 1 {
		t.Fatalf("doRigResume = %d while the refusal stands, want 1; stdout:\n%s", code, stdout.String())
	}
	for _, want := range []string{`rig "frontend" stays suspended`, "refusing the bootstrap of scope"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("doRigResume stderr does not say %q:\n%s", want, stderr.String())
		}
	}
	st, err := suspensionstate.Load(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, explicit := suspensionstate.ExplicitRig(st, "frontend"); explicit {
		t.Fatalf("doRigResume recorded a resume while the refusal stands: %+v", st.Rigs)
	}

	if err := clearBdBootstrapRefusal(cityPath, rigPath); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := doRigResume(fsys.OSFS{}, cityPath, "frontend", &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Resumed rig 'frontend'") {
		t.Fatalf("doRigResume after the refusal was settled = %d, stdout %q, stderr %q; want the rig resumed", code, stdout.String(), stderr.String())
	}
}

// TestControllerResumeRigKeepsARefusedRigSuspended pins the side of gc rig
// resume that a running city and the dashboard reach, the controller's API
// (controllerState.ResumeRig): while gc keeps a refusal of the rig's
// bootstrap, one the gate refused or one it never judged, the resume fails as
// a validation error, which the API reports to the client as a 400 carrying
// the refusal. It records no resume and marks no config change, so the rig the
// lifecycle suspended stays suspended. Once the refusal is settled, the rig
// resumes.
func TestControllerResumeRigKeepsARefusedRigSuspended(t *testing.T) {
	linked := linkedCursorsForTest()
	for _, tc := range []struct {
		name string
		keep func(cityPath, rigPath string) error
		want string
	}{
		{"a refused bootstrap", func(cityPath, rigPath string) error {
			return recordBdBootstrapRefusal(cityPath, &bdBootstrapSchemaAheadError{
				scope:    rigPath,
				database: "rig1",
				bdPath:   "/usr/local/bin/bd",
				observed: proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored},
				linked:   linked,
			})
		}, "refusing the bootstrap of scope"},
		{"a bootstrap never judged", func(cityPath, rigPath string) error {
			return recordBdBootstrapPending(cityPath, &bdBootstrapProvenance{scope: rigPath, database: "rig1", bdPath: "/usr/local/bin/bd"})
		}, "has not been judged"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs, _ := newControllerStateMutationHarness(t)
			rigPath := filepath.Join(cs.cityPath, "rig1")
			// The lifecycle suspends a rig whose bootstrap it refused.
			if _, err := updateRigSuspension(fsys.OSFS{}, cs.cityPath, "rig1", suspendRigInState); err != nil {
				t.Fatal(err)
			}
			if err := tc.keep(cs.cityPath, rigPath); err != nil {
				t.Fatal(err)
			}

			err := cs.ResumeRig("rig1")
			if !errors.Is(err, configedit.ErrValidation) {
				t.Fatalf("ResumeRig err = %v while gc keeps the rig's refusal, want a validation error the API reports to the client", err)
			}
			for _, want := range []string{`rig "rig1" stays suspended`, tc.want} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("ResumeRig err %q does not say %q", err, want)
				}
			}
			st, err := suspensionstate.Load(fsys.OSFS{}, cs.cityPath)
			if err != nil {
				t.Fatal(err)
			}
			if suspended, explicit := suspensionstate.ExplicitRig(st, "rig1"); !explicit || !suspended {
				t.Fatalf("rig1 after the refused resume: explicit=%t suspended=%t, want it still explicitly suspended", explicit, suspended)
			}
			if cs.configDirty.Load() {
				t.Fatal("a refused resume marked the city config changed")
			}

			if err := clearBdBootstrapRefusal(cs.cityPath, rigPath); err != nil {
				t.Fatal(err)
			}
			if err := cs.ResumeRig("rig1"); err != nil {
				t.Fatalf("ResumeRig after the refusal was settled: %v", err)
			}
			st, err = suspensionstate.Load(fsys.OSFS{}, cs.cityPath)
			if err != nil {
				t.Fatal(err)
			}
			if suspended, explicit := suspensionstate.ExplicitRig(st, "rig1"); !explicit || suspended {
				t.Fatalf("rig1 after the settled resume: explicit=%t suspended=%t, want an explicit resume", explicit, suspended)
			}
		})
	}
}

// TestRigAddFailsWithBootstrapRefusal pins the other half of AC-6: gc rig add
// does not leave a refused rig behind as if it were served; it fails with the
// refusal, which names the remedy.
func TestRigAddFailsWithBootstrapRefusal(t *testing.T) {
	cityPath := t.TempDir()
	writeSchema2RigCity(t, cityPath, "test-city", "[workspace]\n", "")
	t.Setenv("GC_BEADS", "exec:"+filepath.Join(cityPath, "gc-beads-bd"))
	t.Setenv("GC_DOLT", "")
	rigPath := filepath.Join(t.TempDir(), "refused-rig")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}
	linked := linkedCursorsForTest()
	refusal := &bdBootstrapSchemaAheadError{
		scope:    rigPath,
		database: "rr",
		bdPath:   "/usr/local/bin/bd",
		observed: proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored},
		linked:   linked,
	}

	origEnsure := initDirIfReadyEnsureBeadsProvider
	origInit := initDirIfReadyInitAndHookDir
	origWait := initDirIfReadyWaitForManagedDolt
	t.Cleanup(func() {
		initDirIfReadyEnsureBeadsProvider = origEnsure
		initDirIfReadyInitAndHookDir = origInit
		initDirIfReadyWaitForManagedDolt = origWait
	})
	initDirIfReadyEnsureBeadsProvider = func(string) error { return nil }
	initDirIfReadyWaitForManagedDolt = func(string, time.Duration) error { return nil }
	var initCalls int
	initDirIfReadyInitAndHookDir = func(_, dir, _ string) error {
		initCalls++
		if samePath(dir, rigPath) {
			return refusal
		}
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := doRigAdd(fsys.OSFS{}, cityPath, rigPath, nil, "", "rr", "", false, false, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("doRigAdd returned 0 after a refused bootstrap; stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	if initCalls == 0 {
		t.Fatal("doRigAdd never reached the rig's init")
	}
	for _, want := range []string{"refusing the bootstrap of scope", "[workspace.env] BD_BIN"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("doRigAdd stderr does not carry the refusal (%q):\n%s", want, stderr.String())
		}
	}
}

// TestSupervisorParksBootstrapRefusalAsStructural pins the supervisor's side
// of a refused city bootstrap. The refusal, as the supervisor records the
// city's failed init, is a structural failure: the city is parked for the
// structural backoff, not the transient 10 s, so the patrols inside it leave
// it alone while bd and city.toml are unchanged, and a pin in city.toml, or
// another bd, retries it at once. (An init that does run judges the kept
// database again and refuses it: TestBootstrapSchemaGateKeepsTheDatabaseItRefuses.)
func TestSupervisorParksBootstrapRefusalAsStructural(t *testing.T) {
	linked := linkedCursorsForTest()
	refusal := &bdBootstrapSchemaAheadError{
		scope:    "/srv/city",
		database: "hq",
		bdPath:   "/usr/local/bin/bd",
		observed: proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored},
		linked:   linked,
	}
	// What supervisorPrepareCity's caller records for the failed lifecycle.
	lifecycle := fmt.Errorf("beads lifecycle: %w", fmt.Errorf("init city beads: %w", refusal))
	msg := fmt.Sprintf("init: %v", lifecycle)
	if !isStructuralInitFailureMessage(msg) {
		t.Fatalf("isStructuralInitFailureMessage(%q) = false, want the refusal structural", msg)
	}
	if got := initFailureBackoffDelay(1, msg); got != structuralInitFailureBackoff {
		t.Fatalf("initFailureBackoffDelay(1, refusal) = %s, want the structural %s", got, structuralInitFailureBackoff)
	}

	installSupervisorBDStub(t)
	h := newBDChangeBackoffHarness(t)
	h.firstFailure()
	h.park(msg)
	if left := time.Until(h.record().backoff); left < structuralInitFailureBackoff-time.Minute {
		t.Fatalf("refused city parked for %s, want the structural %s", left, structuralInitFailureBackoff)
	}
	h.wantParked("the next patrol")
	h.wantParked("the patrol after it")

	// The operator pins a bd in city.toml: the city is retried at once.
	edited := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Join(h.cityDir, "city.toml"), edited, edited); err != nil {
		t.Fatal(err)
	}
	if retried, stderr := h.attempt(); !retried {
		t.Fatalf("a city.toml edit left the refused city parked; stderr = %q", stderr)
	}
}
