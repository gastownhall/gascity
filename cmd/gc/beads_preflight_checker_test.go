package main

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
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

// A bd-owned direct scope is what `gc init --beads-transport direct
// --beads-target local` and a plain `gc rig add` beside it leave: bd's own
// .beads/config.yaml, empty, which names no gc endpoint and so resolves as
// ScopeConfigLegacyMinimal, plus the server bd started, recorded in the
// scope's .beads/dolt-server.pid and .port. The identity preflight has to probe
// that server. Without that, the reader answers "could not be confirmed"
// without dialing anything, and every such scope falls back to the bd CLI
// under gate=identity_match although its _project_id row matches.
//
// The test drives the real reader and resolver over a temp scope. The listener
// stands in for bd's server: it sends a MySQL greeting and counts the peers
// that answer it with a handshake response, which only a SQL client does (the
// resolver's own reachability dial connects and closes). The assertion is that
// the probe logs in to the endpoint bd recorded, and that it writes nothing.
func TestPreflightDatabaseProjectIDReaderProbesBdOwnedServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Windows record checks want a dolt.exe process, which this stand-in is not")
	}
	for _, tc := range []struct {
		name string
		rig  bool
	}{
		{name: "city", rig: false},
		{name: "rig", rig: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logins atomic.Int32
			cityPath, scope, port := newBdOwnedDirectScope(t, tc.rig, &logins)

			_, _, _ = preflightDatabaseProjectIDReader(cityPath)(scope)

			if logins.Load() == 0 {
				t.Fatalf("identity probe never logged in to the server bd recorded at 127.0.0.1:%s for a scope with an empty config.yaml", port)
			}
			requireBdConfigsEmpty(t, cityPath, scope)
		})
	}
}

// newBdOwnedDirectScope builds a bd-owned direct scope whose recorded server is
// a listener in this process that counts SQL logins. The city is the scope
// unless rig is set. It returns the recorded port.
func newBdOwnedDirectScope(t *testing.T, rig bool, logins *atomic.Int32) (cityPath, scope, port string) {
	t.Helper()
	t.Setenv(contract.ManagedCityHostEnv, "")
	cityPath = t.TempDir()
	scope = cityPath
	if rig {
		scope = t.TempDir()
	}
	writeEmptyBdConfig(t, cityPath)
	writeEmptyBdConfig(t, scope)
	writeBdMetadata(t, scope)
	// The ownership record gc init and gc rig add leave.
	if err := persistProviderScopeOwnership(cityPath, scope, providerScopeIntent{Transport: "direct", Target: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := markProviderScopeOwnershipReady(cityPath, scope); err != nil {
		t.Fatal(err)
	}

	port = listenCountingSQLLogins(t, logins)
	beadsDir := filepath.Join(scope, ".beads")
	if err := os.WriteFile(filepath.Join(beadsDir, "dolt-server.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beadsDir, "dolt-server.port"), []byte(port), 0o600); err != nil {
		t.Fatal(err)
	}
	return cityPath, scope, port
}

func requireBdConfigsEmpty(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		info, err := os.Stat(filepath.Join(dir, ".beads", "config.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() != 0 {
			t.Fatalf("%s/.beads/config.yaml was written (%d bytes); the scope must stay bd's", dir, info.Size())
		}
	}
}

// The schema cursor check reads the same database as the identity check, so it
// has to reach the same server. If it resolves no endpoint for a bd-owned
// direct scope, the scope passes identity_match and still falls back to the bd
// CLI under gate=version_compat. The listener never completes the login, so
// the assertion is the login attempt, not the cursors.
func TestPreflightDatabaseSchemaCursorsReaderProbesBdOwnedServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Windows record checks want a dolt.exe process, which this stand-in is not")
	}
	for _, tc := range []struct {
		name string
		rig  bool
	}{
		{name: "city", rig: false},
		{name: "rig", rig: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logins atomic.Int32
			cityPath, scope, port := newBdOwnedDirectScope(t, tc.rig, &logins)

			_, _, _ = preflightDatabaseSchemaCursorsReader(cityPath)(scope)

			if logins.Load() == 0 {
				t.Fatalf("schema probe never logged in to the server bd recorded at 127.0.0.1:%s for a scope with an empty config.yaml", port)
			}
			requireBdConfigsEmpty(t, cityPath, scope)
		})
	}
}

// The schema gap notice shares the schema reader's connection helper but is
// about the databases gc manages. It must not start reading bd's server.
func TestReadBdScopeSchemaGapLeavesBdOwnedServerAlone(t *testing.T) {
	for _, tc := range []struct {
		name string
		rig  bool
	}{
		{name: "city", rig: false},
		{name: "rig", rig: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logins atomic.Int32
			cityPath, scope, _ := newBdOwnedDirectScope(t, tc.rig, &logins)

			_, found, err := readBdScopeSchemaGap(cityPath, bdSchemaScope{label: tc.name, root: scope})

			if !errors.Is(err, errBdSchemaNoEndpoint) || found {
				t.Fatalf("readBdScopeSchemaGap = found %v, err %v; want errBdSchemaNoEndpoint", found, err)
			}
			if got := logins.Load(); got != 0 {
				t.Fatalf("readBdScopeSchemaGap logged in to bd's server %d times; want 0", got)
			}
			requireBdConfigsEmpty(t, cityPath, scope)
		})
	}
}

// Each case takes a scope whose recorded server is probed and breaks one thing.
func TestProviderOwnedDirectProbeTargetRefusesUnverifiedServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Windows record checks have their own tests")
	}
	recordPID := func(pid func(*testing.T) int) func(*testing.T, string, string) {
		return func(t *testing.T, _, scope string) {
			t.Helper()
			path := filepath.Join(scope, ".beads", "dolt-server.pid")
			if err := os.WriteFile(path, []byte(strconv.Itoa(pid(t))), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, cityPath, scope string)
	}{
		{name: "ownership record not ready", change: func(t *testing.T, cityPath, _ string) {
			t.Helper()
			journal, _, err := loadProviderScopeOwnershipJournal(cityPath)
			if err != nil {
				t.Fatal(err)
			}
			for key, entry := range journal.Scopes {
				entry.State = providerScopeInitializing
				entry.Intent = providerScopeIntent{Transport: "direct", Target: "local"}
				journal.Scopes[key] = entry
			}
			if err := writeProviderScopeOwnershipJournal(cityPath, journal); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "dead pid", change: recordPID(deadPID)},
		{name: "port held by another process", change: recordPID(func(*testing.T) int { return os.Getppid() })},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logins atomic.Int32
			cityPath, scope, port := newBdOwnedDirectScope(t, false, &logins)
			if target, ok := providerOwnedDirectProbeTarget(cityPath, scope); !ok || target.Port != port {
				t.Fatalf("before the change: target %+v, ok %v; want ok on port %s", target, ok, port)
			}

			tc.change(t, cityPath, scope)

			if target, ok := providerOwnedDirectProbeTarget(cityPath, scope); ok {
				t.Fatalf("providerOwnedDirectProbeTarget accepted %+v", target)
			}
		})
	}
}

func writeEmptyBdConfig(t *testing.T, scope string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(scope, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope, ".beads", "config.yaml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeBdMetadata(t *testing.T, scope string) {
	t.Helper()
	meta := `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"probe","project_id":"00000000-0000-4000-8000-000000000001"}`
	if err := os.WriteFile(filepath.Join(scope, ".beads", "metadata.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
}

// listenCountingSQLLogins opens a loopback listener that greets each
// connection as a MySQL server would and counts the peers that send a
// handshake response back. It then closes the connection. It returns the port.
func listenCountingSQLLogins(t *testing.T, logins *atomic.Int32) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close() //nolint:errcheck // test stand-in
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				if _, err := conn.Write(mysqlGreetingPacket()); err != nil {
					return
				}
				buf := make([]byte, 4)
				if _, err := io.ReadFull(conn, buf); err == nil {
					logins.Add(1)
				}
			}(conn)
		}
	}()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

// mysqlGreetingPacket is a minimal protocol-41 HandshakeV10 packet. It names
// no auth plugin, so the client answers with its default one.
func mysqlGreetingPacket() []byte {
	salt := []byte("abcdefghijklmnopqrst")
	payload := []byte{0x0a}
	payload = append(payload, []byte("8.0.33\x00")...)
	payload = append(payload, 1, 0, 0, 0)
	payload = append(payload, salt[:8]...)
	payload = append(payload, 0)
	payload = append(payload, 0x09, 0xa2) // capability flags, lower half: protocol 4.1 with a 20-byte scramble
	payload = append(payload, 0x21, 0x02, 0x00)
	payload = append(payload, 0x00, 0x00) // capability flags, upper half: none
	payload = append(payload, 0)
	payload = append(payload, make([]byte, 10)...)
	payload = append(payload, salt[8:]...)
	payload = append(payload, 0)
	n := len(payload)
	return append([]byte{byte(n), byte(n >> 8), byte(n >> 16), 0}, payload...)
}
