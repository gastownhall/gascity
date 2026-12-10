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

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/fsys"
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

// TestBdPackLifecycleEnvCarriesResolvedBdBinary pins that the bd pack's ops
// run the one bd gc resolved for the scope: the scope's init env and the
// city's lifecycle env both carry it as an absolute BD_BIN, whether it came
// from a workspace pin or from PATH, and a stale inherited BD_BIN never
// reaches them. With no bd anywhere BD_BIN stays empty, so the script reports
// the missing bd itself, and a provider outside the bd contract gets no
// PATH-resolved bd.
func TestBdPackLifecycleEnvCarriesResolvedBdBinary(t *testing.T) {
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
		t.Run(tc.name, func(t *testing.T) {
			pathDir := t.TempDir()
			pinnedBd := writeStubBdForTest(t, t.TempDir(), "9.9.9")
			extra := ""
			if tc.pin {
				extra = "\n[workspace.env]\nBD_BIN = " + strconv.Quote(pinnedBd) + "\n"
			}
			city, provider := writeBdPackCityForTest(t, extra)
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
			} else if resolved, err := resolveBdBinaryForScope(city, city); err != nil || resolved != want {
				t.Fatalf("resolveBdBinaryForScope = %q, %v; want %q", resolved, err, want)
			}

			lifecycle, err := providerLifecycleProcessEnvWithError(city, provider)
			if err != nil {
				t.Fatalf("providerLifecycleProcessEnvWithError: %v", err)
			}
			scopeInit, err := providerLifecycleProcessEnvForScopeInitWithError(city, city, provider)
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
	// issueCount and countErr are what the gate's issue count returns;
	// dropErr is what its drop returns.
	issueCount int
	countErr   error
	dropErr    error
	// lists counts managed catalog listings; reads counts schema reads;
	// drops records each database the gate dropped.
	lists, reads, waits, verifies int
	drops                         []string
	initRan                       bool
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
	script := filepath.Join(t.TempDir(), "gc-beads-bd")
	scriptBody := fmt.Sprintf(`#!/bin/sh
set -eu
case "$1" in
  init)
    : > %q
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
		if f.preexisting || initRan() {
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
	liveBdBootstrapGateDeps.countIssues = func(_, database string) (int, error) {
		if database != f.database {
			t.Errorf("issue count for database %q, want %q", database, f.database)
		}
		return f.issueCount, f.countErr
	}
	liveBdBootstrapGateDeps.drop = func(_, database string) error {
		if f.dropErr != nil {
			return f.dropErr
		}
		f.drops = append(f.drops, database)
		return nil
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

// hookInstallRan reports whether installBeadHooks ran over the scope.
func (f *bootstrapGateFixture) hookInstallRan() bool {
	_, err := os.Stat(filepath.Join(f.city, ".beads", "hooks", "on_create"))
	return os.IsNotExist(err)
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
		if err == nil || !strings.Contains(err.Error(), "listing the managed Dolt catalog before initializing scope") || !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("err = %v, want the catalog listing failure in context", err)
		}
		if _, statErr := os.Stat(f.witnessPath()); !os.IsNotExist(statErr) {
			t.Fatalf("bootstrap witness stat = %v, want absent: init ran without knowing whether it creates the database", statErr)
		}
		if f.reads != 0 || len(f.drops) != 0 || f.waits != 0 || f.hookInstallRan() {
			t.Fatalf("init went on past an unreadable catalog: schema reads=%d drops=%q readiness waits=%d hook install ran=%t", f.reads, f.drops, f.waits, f.hookInstallRan())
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

// TestBootstrapSchemaGateRollsBackOnlyAnEmptyDatabaseItCreated pins the
// refusal's rollback: a refused bootstrap whose database holds no issues is
// dropped, and the bootstrap witness is removed only when the init wrote it.
// A database holding an issue, or whose issues cannot be counted, is kept,
// and the refusal says so.
func TestBootstrapSchemaGateRollsBackOnlyAnEmptyDatabaseItCreated(t *testing.T) {
	linked := linkedCursorsForTest()
	ahead := proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored}
	for _, tc := range []struct {
		name           string
		witnessExisted bool
		issueCount     int
		countErr       error
		dropErr        error
		wantDrop       bool
		wantWitness    bool
		wantMessage    string
	}{
		{name: "empty database it created", wantDrop: true, wantWitness: false, wantMessage: `dropped the empty database "hq"`},
		{name: "empty database, witness existed before init", witnessExisted: true, wantDrop: true, wantWitness: true, wantMessage: `dropped the empty database "hq"`},
		{name: "database holding an issue", issueCount: 1, wantWitness: true, wantMessage: `kept database "hq": it holds 1 issues`},
		{name: "issue count unreadable", countErr: errors.New("table not found: issues"), wantWitness: true, wantMessage: `kept database "hq": counting its issues failed: table not found: issues`},
		{name: "drop fails", dropErr: errors.New("database is locked"), wantWitness: true, wantMessage: `kept database "hq": dropping it failed: database is locked`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBootstrapGateFixture(t, true)
			f.setGap(ahead)
			f.issueCount, f.countErr, f.dropErr = tc.issueCount, tc.countErr, tc.dropErr
			if tc.witnessExisted {
				if err := os.WriteFile(f.witnessPath(), []byte("operator\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil)
			var refused *bdBootstrapSchemaAheadError
			if !errors.As(err, &refused) {
				t.Fatalf("initAndHookDirResolvingDatabase err = %v, want *bdBootstrapSchemaAheadError", err)
			}
			if !strings.Contains(err.Error(), tc.wantMessage) {
				t.Errorf("refusal %q does not say %q", err, tc.wantMessage)
			}
			wantDrops := 0
			if tc.wantDrop {
				wantDrops = 1
			}
			if len(f.drops) != wantDrops || (wantDrops == 1 && f.drops[0] != f.database) {
				t.Errorf("drops = %q, want %d drop of %q", f.drops, wantDrops, f.database)
			}
			_, statErr := os.Stat(f.witnessPath())
			if gotWitness := statErr == nil; gotWitness != tc.wantWitness {
				t.Errorf("witness present = %t, want %t", gotWitness, tc.wantWitness)
			}
			if tc.witnessExisted {
				if b, _ := os.ReadFile(f.witnessPath()); string(b) != "operator\n" {
					t.Errorf("pre-existing witness rewritten: %q", b)
				}
			}
		})
	}
}

// TestBootstrapSchemaGateHonorsExplicitPin pins that an operator's pin is
// consent: a bootstrap by a bd pinned through [workspace.env] BD_BIN, or by
// an inherited absolute BD_BIN, that lands ahead of the linked library is
// neither refused nor rolled back, and the bd-schema notice for the database
// names the pinned bd.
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
			if len(f.drops) != 0 || f.reads != 0 {
				t.Fatalf("gate acted on a pinned bootstrap: drops=%q schema reads=%d", f.drops, f.reads)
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
// on a database the init creates: a database already in the managed catalog
// before the init is neither refused nor dropped at any schema (the bd-schema
// notice covers it), and a fresh bootstrap at or behind the linked schema
// proceeds untouched.
func TestBootstrapSchemaGateSkipsPreexistingDatabase(t *testing.T) {
	linked := linkedCursorsForTest()
	for _, tc := range []struct {
		name        string
		preexisting bool
		observed    proxyendpoint.Cursors
		wantReads   int
	}{
		{"preexisting database ahead", true, proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored + 1}, 0},
		{"preexisting database behind", true, proxyendpoint.Cursors{Main: linked.Main - 1, Ignored: linked.Ignored}, 0},
		{"fresh database at the linked schema", false, linked, 1},
		{"fresh database behind", false, proxyendpoint.Cursors{Main: linked.Main - 1, Ignored: linked.Ignored}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBootstrapGateFixture(t, true)
			f.preexisting = tc.preexisting
			f.setGap(tc.observed)

			if err := initAndHookDirResolvingDatabase(f.city, f.city, "gc", nil); err != nil {
				t.Fatalf("initAndHookDirResolvingDatabase: %v", err)
			}
			if f.reads != tc.wantReads || len(f.drops) != 0 {
				t.Fatalf("schema reads=%d drops=%q, want %d reads and no drop", f.reads, f.drops, tc.wantReads)
			}
			if f.waits != 1 || f.verifies != 1 || !f.hookInstallRan() {
				t.Fatalf("init stopped short: waits=%d verifies=%d hook install ran=%t", f.waits, f.verifies, f.hookInstallRan())
			}
			if _, err := os.Stat(f.witnessPath()); err != nil {
				t.Fatalf("bootstrap witness: %v", err)
			}
			if tc.preexisting && f.gap.aheadOfLinked() {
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

// TestStartBeadsLifecycleLeavesRefusedRigUnserved pins that a rig whose
// bootstrap the gate refused does not take the city down: the lifecycle
// reports the refusal on stderr, leaves that rig unserved, and serves the
// rigs after it.
func TestStartBeadsLifecycleLeavesRefusedRigUnserved(t *testing.T) {
	cityPath, cfg := startBeadsLifecycleFixtureForTest(t, "refused", "healthy")
	useBdSchemaNoticesForTest(t)
	linked := linkedCursorsForTest()
	refusal := &bdBootstrapSchemaAheadError{
		scope:    cfg.Rigs[0].Path,
		database: "refused",
		bdPath:   "/usr/local/bin/bd",
		observed: proxyendpoint.Cursors{Main: linked.Main + 1, Ignored: linked.Ignored},
		linked:   linked,
		dropped:  true,
	}
	var inited []string
	old := startBeadsLifecycleInitRig
	startBeadsLifecycleInitRig = func(_ string, dir, _ string) error {
		inited = append(inited, dir)
		if dir == cfg.Rigs[0].Path {
			return fmt.Errorf("init beads for %s: %w", dir, refusal)
		}
		return nil
	}
	t.Cleanup(func() { startBeadsLifecycleInitRig = old })

	var stderr bytes.Buffer
	if err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr); err != nil {
		t.Fatalf("startBeadsLifecycle: %v", err)
	}
	if len(inited) != 2 || inited[1] != cfg.Rigs[1].Path {
		t.Fatalf("rigs initialized = %v, want both, the healthy one after the refused one", inited)
	}
	for _, want := range []string{`init rig "refused" beads:`, refusal.Error(), "leaving the rig unserved until a compatible bd is pinned"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr does not say %q:\n%s", want, stderr.String())
		}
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
		dropped:  true,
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
