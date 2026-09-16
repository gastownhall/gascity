package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/config"
)

// TestNewBeadsPreflightCheckerWiresDatabaseSchemaCursors pins the
// constructor's wiring: newBeadsPreflightChecker, the production
// contract.PreflightChecker constructor, must wire a non-nil
// DatabaseSchemaCursors reader. A mutation that un-wires that field (deletes
// its line from the constructor, or wires it to nil) must fail this test — the
// resulting checker would silently skip the schema gate for every city it
// composes, exactly as if the database could never answer.
func TestNewBeadsPreflightCheckerWiresDatabaseSchemaCursors(t *testing.T) {
	checker := newBeadsPreflightChecker("/city", "", nil)

	if checker.DatabaseSchemaCursors == nil {
		t.Fatal("newBeadsPreflightChecker left DatabaseSchemaCursors nil: the schema gate would never run")
	}
	if checker.DatabaseProjectID == nil {
		t.Fatal("newBeadsPreflightChecker left DatabaseProjectID nil")
	}
	if checker.DeferIdentityToNativeOpen == nil {
		t.Fatal("newBeadsPreflightChecker left DeferIdentityToNativeOpen nil")
	}
	if checker.AllowSchemaBehindMigrate == nil {
		t.Fatal("newBeadsPreflightChecker left AllowSchemaBehindMigrate nil")
	}
	if checker.SchemaLatestIgnoredVersion != beads.SchemaCursorIgnored {
		t.Fatalf("SchemaLatestIgnoredVersion = %d, want beads.SchemaCursorIgnored (%d)", checker.SchemaLatestIgnoredVersion, beads.SchemaCursorIgnored)
	}
	if checker.BDContext == nil {
		t.Fatal("newBeadsPreflightChecker left BDContext nil")
	}
	// PHASE3 P3-03: the opt-in never crosses the linked beads series.
	if checker.SchemaSeriesFloor != beads.SchemaCursorSeriesFloor {
		t.Fatalf("SchemaSeriesFloor = %d, want beads.SchemaCursorSeriesFloor (%d)", checker.SchemaSeriesFloor, beads.SchemaCursorSeriesFloor)
	}
	if checker.SchemaSeries != beads.SchemaCursorSeries {
		t.Fatalf("SchemaSeries = %q, want beads.SchemaCursorSeries (%q)", checker.SchemaSeries, beads.SchemaCursorSeries)
	}
}

// TestPreflightSchemaCursorsFromReportUsesTheClampedIgnoredValue pins the
// ignored-lane mapping: preflightSchemaCursorsFromReport (and so
// preflightDatabaseSchemaCursorsReader, which delegates to it) must report the
// CLAMPED ignored-lane cursor (CursorReality.EffectiveIgnored), not the raw
// on-disk counter, whenever the reality is Limited and its Floor sits below
// the raw value. A mutation that compares/returns the raw
// report.Cursors.Ignored instead must fail this test.
func TestPreflightSchemaCursorsFromReportUsesTheClampedIgnoredValue(t *testing.T) {
	const rawIgnored = 42
	const floor = 7

	report := proxyendpoint.CursorReportForTest(
		proxyendpoint.Cursors{Main: 5, Ignored: rawIgnored},
		proxyendpoint.CursorReality{Limited: true, Floor: floor, Missing: "dolt_ignore"},
	)

	got := preflightSchemaCursorsFromReport(report)

	if got.Main != 5 {
		t.Errorf("Main = %d, want 5", got.Main)
	}
	if got.Ignored != floor {
		t.Errorf("Ignored = %d, want the clamped floor %d (raw was %d): a schema gate that reads the raw counter trusts a cursor the live schema does not corroborate", got.Ignored, floor, rawIgnored)
	}
	if !got.IgnoredChecked {
		t.Error("IgnoredChecked = false, want true: CursorReportForTest marks the reality checked")
	}
}

// TestPreflightSchemaCursorsFromReportTrustsAnUnlimitedRealityAsIs guards the
// other half of EffectiveIgnored's contract: when nothing was missing
// (Limited=false), the raw counter IS the believed one, so clamping must be a
// no-op rather than always substituting Floor.
func TestPreflightSchemaCursorsFromReportTrustsAnUnlimitedRealityAsIs(t *testing.T) {
	const rawIgnored = 42

	report := proxyendpoint.CursorReportForTest(
		proxyendpoint.Cursors{Main: 5, Ignored: rawIgnored},
		proxyendpoint.CursorReality{},
	)

	got := preflightSchemaCursorsFromReport(report)

	if got.Ignored != rawIgnored {
		t.Errorf("Ignored = %d, want the raw value %d unchanged: nothing was missing", got.Ignored, rawIgnored)
	}
}

// writeAllowSchemaBehindMigrateCity writes a city with one rig registered
// outside the city's directory tree, the shape in which a store's scope root
// is not the city path. extraTOML is placed between the city.toml's
// [workspace] header and its [[rigs]] entry.
func writeAllowSchemaBehindMigrateCity(t *testing.T, extraTOML string) (cityDir, rigDir string) {
	t.Helper()
	cityDir = t.TempDir()
	rigDir = filepath.Join(t.TempDir(), "my-rig")
	for _, scope := range []struct{ dir, config string }{
		{dir: cityDir, config: "issue_prefix: gc\ngc.endpoint_origin: city_canonical\ngc.endpoint_status: verified\ndolt.host: city-db.example.com\ndolt.port: 3307\n"},
		{dir: rigDir, config: "issue_prefix: myrig\ngc.endpoint_origin: explicit\ngc.endpoint_status: verified\ndolt.host: rig-db.example.com\ndolt.port: 4407\n"},
	} {
		if err := os.MkdirAll(filepath.Join(scope.dir, ".beads"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(scope.dir, ".beads", "config.yaml"), []byte(scope.config), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cityTOML := "[workspace]\nname = \"demo\"\n\n" + extraTOML + "\n[[rigs]]\nname = \"my-rig\"\npath = \"" + rigDir + "\"\nprefix = \"mr\"\n"
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	return cityDir, rigDir
}

// TestNativeOpenEnvCarriesTheCityAllowSchemaBehindMigrateDecision pins the
// beads.allow_schema_behind_migrate opt-in to one answer across its two
// readers, the native-store preflight and the native open env, for the city's
// own scope and for a rig outside the city's directory tree. A behind schema
// the preflight passes on the opt-in must open with BD_ALLOW_REMOTE_MIGRATE
// set, or the linked library refuses the migration the preflight admitted;
// without the opt-in the open must withhold it, whatever the ambient or
// workspace environment carries.
func TestNativeOpenEnvCarriesTheCityAllowSchemaBehindMigrateDecision(t *testing.T) {
	for _, tc := range []struct {
		name      string
		extraTOML string
		// configInHand passes the loaded city config to both readers, as a
		// store open does; otherwise they get nil and read it themselves, as
		// the native reopen hook does.
		configInHand bool
		ambient      string
		want         bool
	}{
		{name: "config opt-in, config in hand", extraTOML: "[beads]\nallow_schema_behind_migrate = true\n", configInHand: true, want: true},
		{name: "config opt-in, config reloaded", extraTOML: "[beads]\nallow_schema_behind_migrate = true\n", want: true},
		{name: "workspace env break-glass", extraTOML: "[workspace.env]\nGC_BEADS_ALLOW_SCHEMA_BEHIND_MIGRATE = \"1\"\n", want: true},
		{name: "no opt-in withholds an inherited unlock", extraTOML: "[workspace.env]\nBD_ALLOW_REMOTE_MIGRATE = \"1\"\n", ambient: "1", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.ambient == "" {
				unsetTestEnv(t, "BD_ALLOW_REMOTE_MIGRATE")
			} else {
				t.Setenv("BD_ALLOW_REMOTE_MIGRATE", tc.ambient)
			}
			cityDir, rigDir := writeAllowSchemaBehindMigrateCity(t, tc.extraTOML)
			var cfg *config.City
			if tc.configInHand {
				loaded, err := loadCityConfig(cityDir, io.Discard)
				if err != nil {
					t.Fatalf("loadCityConfig: %v", err)
				}
				cfg = loaded
			}
			for _, scope := range []struct{ name, root string }{
				{name: "city scope", root: cityDir},
				{name: "out-of-tree rig scope", root: rigDir},
			} {
				if got := newBeadsPreflightChecker(cityDir, "", cfg).AllowSchemaBehindMigrate(scope.root); got != tc.want {
					t.Errorf("%s: preflight AllowSchemaBehindMigrate = %v, want %v", scope.name, got, tc.want)
				}
				env, err := nativeDoltOpenEnvForScope(cityDir, cfg, scope.root)
				if err != nil {
					t.Fatalf("%s: nativeDoltOpenEnvForScope: %v", scope.name, err)
				}
				got, set := env["BD_ALLOW_REMOTE_MIGRATE"]
				if tc.want && got != "1" {
					t.Errorf("%s: open env BD_ALLOW_REMOTE_MIGRATE = %q (set=%v), want %q: the open must honor the opt-in the preflight admitted", scope.name, got, set, "1")
				}
				if !tc.want && set {
					t.Errorf("%s: open env carries BD_ALLOW_REMOTE_MIGRATE = %q, want it absent: without the city's opt-in the open must withhold the unlock", scope.name, got)
				}
			}
		})
	}
}

// TestNativeOpenEnvNeverCarriesBDAllowMigrate pins that gc never hands the
// linked library bd's general migrate consent (PHASE3 P3-03, OD-P3-1).
// beads.allow_schema_behind_migrate projects BD_ALLOW_REMOTE_MIGRATE and
// nothing else; a BD_ALLOW_MIGRATE from the workspace env or the ambient
// process env is dropped from the open env with or without the opt-in, for
// the city's own scope and for an out-of-tree rig.
func TestNativeOpenEnvNeverCarriesBDAllowMigrate(t *testing.T) {
	for _, tc := range []struct {
		name      string
		extraTOML string
	}{
		{name: "no opt-in", extraTOML: "[workspace.env]\nBD_ALLOW_MIGRATE = \"1\"\n"},
		{name: "config opt-in", extraTOML: "[beads]\nallow_schema_behind_migrate = true\n\n[workspace.env]\nBD_ALLOW_MIGRATE = \"1\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("BD_ALLOW_MIGRATE", "1")
			cityDir, rigDir := writeAllowSchemaBehindMigrateCity(t, tc.extraTOML)
			for _, scope := range []struct{ name, root string }{
				{name: "city scope", root: cityDir},
				{name: "out-of-tree rig scope", root: rigDir},
			} {
				env, err := nativeDoltOpenEnvForScope(cityDir, nil, scope.root)
				if err != nil {
					t.Fatalf("%s: nativeDoltOpenEnvForScope: %v", scope.name, err)
				}
				if got, set := env["BD_ALLOW_MIGRATE"]; set {
					t.Errorf("%s: open env carries BD_ALLOW_MIGRATE = %q, want it absent: gc never consents to a migration on an operator's behalf", scope.name, got)
				}
			}
		})
	}
}

// captureAllowSchemaBehindMigrateWarnings redirects the unresolved-opt-in
// warning to a buffer and resets its per-process dedupe so each test sees its
// own line.
func captureAllowSchemaBehindMigrateWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := allowSchemaBehindMigrateWarnOut
	allowSchemaBehindMigrateWarnOut = &buf
	allowSchemaBehindMigrateWarned.Clear()
	t.Cleanup(func() {
		allowSchemaBehindMigrateWarnOut = old
		allowSchemaBehindMigrateWarned.Clear()
	})
	return &buf
}

// TestCityAllowSchemaBehindMigrateWithoutConfigInHand pins how the opt-in
// resolves when the caller has no config in hand. An unreadable city.toml, or
// one naming an include that is missing, leaves the opt-in off and says so
// once per city and error, however many opens ask; only a city with no
// city.toml has no config opt-in and no warning, and it still honors the
// break-glass override from the environment.
func TestCityAllowSchemaBehindMigrateWithoutConfigInHand(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cityTOML string // "" writes no city.toml
		ambient  string // GC_BEADS_ALLOW_SCHEMA_BEHIND_MIGRATE; "" leaves it unset
		want     bool
		warns    bool
	}{
		{name: "unreadable city.toml", cityTOML: "[workspace\n", warns: true},
		{
			name:     "city.toml opts in but its include is missing",
			cityTOML: "include = [\"missing.toml\"]\n\n[workspace]\nname = \"test\"\n\n[beads]\nallow_schema_behind_migrate = true\n",
			warns:    true,
		},
		{name: "no city.toml"},
		{name: "no city.toml, break-glass override", ambient: "1", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			warnings := captureAllowSchemaBehindMigrateWarnings(t)
			if tc.ambient != "" {
				t.Setenv("GC_BEADS_ALLOW_SCHEMA_BEHIND_MIGRATE", tc.ambient)
			}
			cityDir := t.TempDir()
			if tc.cityTOML != "" {
				if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(tc.cityTOML), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			checker := newBeadsPreflightChecker(cityDir, "", nil)
			for call := 1; call <= 2; call++ {
				if got := checker.AllowSchemaBehindMigrate(cityDir); got != tc.want {
					t.Errorf("call %d: AllowSchemaBehindMigrate = %v, want %v", call, got, tc.want)
				}
			}
			line := "gc: warning: resolving beads.allow_schema_behind_migrate for " + cityDir + ": "
			wantLines := 0
			if tc.warns {
				wantLines = 1
			}
			if got := strings.Count(warnings.String(), line); got != wantLines {
				t.Errorf("warning %q printed %d times, want %d; output:\n%s", line, got, wantLines, warnings.String())
			}
		})
	}
}

// --- bd context probe memo (cr-uavzft) ---

const testBDContextJSON = `{"backend":"dolt","dolt_mode":"server","bd_version":"0.52.1","schema_version":7}`

// bdContextProbeStub stands in for the bd subprocess the preflight probe forks:
// it counts spawns, remembers the last call, and owns a clock the test advances
// instead of sleeping.
type bdContextProbeStub struct {
	spawns   atomic.Int32
	mu       sync.Mutex
	lastDir  string
	lastArgs []string
	now      time.Time
}

func (s *bdContextProbeStub) advance(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = s.now.Add(d)
}

func (s *bdContextProbeStub) lastCall() (string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastDir, append([]string(nil), s.lastArgs...)
}

func (s *bdContextProbeStub) clock() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

// stubBDContextProbe replaces the probe's runner and clock and starts from an
// empty memo, restoring all three on cleanup. respond sees the 1-based spawn
// ordinal so a test can make the first probe fail.
func stubBDContextProbe(t *testing.T, respond func(spawn int32) ([]byte, error)) *bdContextProbeStub {
	t.Helper()

	if respond == nil {
		respond = func(int32) ([]byte, error) { return []byte(testBDContextJSON), nil }
	}
	stub := &bdContextProbeStub{now: time.Unix(1_700_000_000, 0).UTC()}

	prevRunner, prevNow, prevEntries := preflightBDCommandRunner, preflightBDContextNow, preflightBDContexts
	preflightBDContexts = map[string]*preflightBDContextEntry{}
	preflightBDCommandRunner = func(string) beads.CommandRunner {
		return func(dir, name string, args ...string) ([]byte, error) {
			stub.mu.Lock()
			stub.lastDir, stub.lastArgs = dir, args
			stub.mu.Unlock()
			if name != "bd" {
				t.Errorf("probe ran %q, want bd", name)
			}
			return respond(stub.spawns.Add(1))
		}
	}
	preflightBDContextNow = stub.clock

	t.Cleanup(func() {
		preflightBDCommandRunner, preflightBDContextNow, preflightBDContexts = prevRunner, prevNow, prevEntries
	})
	return stub
}

// wantBDContext reads the scope through the reader under test and asserts the
// parsed answer. It takes the reader rather than the result so a test can call
// it on one expression (Go will not pass a multi-value call beside another arg).
func wantBDContext(t *testing.T, read func(string) (contract.PreflightBDContext, error), scope string) {
	t.Helper()
	got, err := read(scope)
	if err != nil {
		t.Fatalf("reader(%q) returned error: %v", scope, err)
	}
	want := contract.PreflightBDContext{Backend: "dolt", DoltMode: "server", BDVersion: "0.52.1"}
	if got != want {
		t.Fatalf("bd context = %+v, want %+v", got, want)
	}
}

// The whole point of the memo: a gc CLI call opens several stores and each open
// ran its own preflight, forking one bd per open to ask what backend the
// process was already about to open.
func TestPreflightBDContextReaderProbesOncePerTTL(t *testing.T) {
	stub := stubBDContextProbe(t, nil)
	read := preflightBDContextReader("/city/estate")

	for i := 0; i < 3; i++ {
		wantBDContext(t, read, "/city/estate")
	}

	if got := stub.spawns.Load(); got != 1 {
		t.Fatalf("spawns = %d over three reads, want 1", got)
	}
	dir, args := stub.lastCall()
	if dir != "/city/estate" || len(args) != 2 || args[0] != "context" || args[1] != "--json" {
		t.Fatalf("probe ran bd %v in %q, want context --json in the scope", args, dir)
	}
}

// One scope's answer must never answer for another: the scope is what bd
// resolves, and a city can hold several.
func TestPreflightBDContextReaderKeyedByScope(t *testing.T) {
	stub := stubBDContextProbe(t, nil)
	read := preflightBDContextReader("/city/estate")

	wantBDContext(t, read, "/city/estate")
	wantBDContext(t, read, "/city/estate/packs/gc")
	wantBDContext(t, read, "/city/estate")

	if got := stub.spawns.Load(); got != 2 {
		t.Fatalf("spawns = %d, want one per distinct scope", got)
	}
}

// A city path written two ways is one city, not two caches.
func TestPreflightBDContextReaderNormalizesCityPath(t *testing.T) {
	stub := stubBDContextProbe(t, nil)

	wantBDContext(t, preflightBDContextReader("/city/estate"), "/city/estate")
	wantBDContext(t, preflightBDContextReader("/city/estate/"), "/city/estate")

	if got := stub.spawns.Load(); got != 1 {
		t.Fatalf("spawns = %d for one city spelled two ways, want 1", got)
	}
}

// Fail-closed is the preflight's contract: an unreachable or mid-upgrade bd has
// to keep failing every later check, so a failed probe must not be remembered.
func TestPreflightBDContextReaderNeverCachesAFailedProbe(t *testing.T) {
	boom := errors.New("bd not installed")
	stub := stubBDContextProbe(t, func(spawn int32) ([]byte, error) {
		if spawn == 1 {
			return nil, boom
		}
		return []byte(testBDContextJSON), nil
	})
	read := preflightBDContextReader("/city/estate")

	if _, err := read("/city/estate"); !errors.Is(err, boom) {
		t.Fatalf("first read error = %v, want %v", err, boom)
	}
	wantBDContext(t, read, "/city/estate")
	if got := stub.spawns.Load(); got != 2 {
		t.Fatalf("spawns = %d after a failed probe, want the failure re-probed", got)
	}

	wantBDContext(t, read, "/city/estate")
	if got := stub.spawns.Load(); got != 2 {
		t.Fatalf("spawns = %d after a success was cached, want no further probe", got)
	}
}

// The TTL is what bounds staleness in the long-lived processes (controller, API
// server) that can outlive a bd upgrade.
func TestPreflightBDContextReaderReprobesAfterTTL(t *testing.T) {
	stub := stubBDContextProbe(t, nil)
	read := preflightBDContextReader("/city/estate")

	wantBDContext(t, read, "/city/estate")

	stub.advance(preflightBDContextTTL - time.Second)
	wantBDContext(t, read, "/city/estate")
	if got := stub.spawns.Load(); got != 1 {
		t.Fatalf("spawns = %d inside the TTL, want the cached answer", got)
	}

	stub.advance(2 * time.Second)
	wantBDContext(t, read, "/city/estate")
	if got := stub.spawns.Load(); got != 2 {
		t.Fatalf("spawns = %d past the TTL, want a fresh probe", got)
	}
}

// Store opens for one scope arrive from several goroutines; the entry mutex is
// what turns that crowd into one spawn rather than a stampede of bd children.
// Failures travel on a channel: t.Fatalf may not be called off the test goroutine.
func TestPreflightBDContextReaderConcurrentReadersSpawnOnce(t *testing.T) {
	stub := stubBDContextProbe(t, nil)
	read := preflightBDContextReader("/city/estate")

	errCh := make(chan error, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := read("/city/estate")
			if err != nil {
				errCh <- err
				return
			}
			if got.Backend != "dolt" || got.BDVersion != "0.52.1" {
				errCh <- fmt.Errorf("concurrent reader got %+v", got)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent reader: %v", err)
	}

	if got := stub.spawns.Load(); got != 1 {
		t.Fatalf("spawns = %d for eight concurrent readers, want 1", got)
	}
}
