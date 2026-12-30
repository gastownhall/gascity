package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	beadslib "github.com/steveyegge/beads"
)

// fakeBdSchemaProxiedProbe is a proxied-scope probe over a fabricated proxy
// endpoint: no process table, no proxy and no Dolt. It counts the data-port
// probes it was asked for, so a test can prove a proxy that is not live is
// never dialed.
func fakeBdSchemaProxiedProbe(ep proxyendpoint.Endpoint, result proxyendpoint.ProbeResult, probes *int) bdSchemaProxiedProbe {
	return bdSchemaProxiedProbe{
		root:    func(scopeRoot string) (string, error) { return filepath.Join(scopeRoot, ".beads", "dolt"), nil },
		inspect: func(string) proxyendpoint.Endpoint { return ep },
		probe: func(_ context.Context, got proxyendpoint.Endpoint, database string) proxyendpoint.ProbeResult {
			*probes++
			if database != "mp" || got.Record.Port != ep.Record.Port {
				return proxyendpoint.ProbeResult{Err: errors.New("probed the wrong database or port")}
			}
			return result
		},
		database: func(string, string) string { return "mp" },
	}
}

func liveProxyEndpointForTest(port int) proxyendpoint.Endpoint {
	return proxyendpoint.Endpoint{Verdict: proxyendpoint.VerdictLive, Record: proxyendpoint.Record{PID: 4242, Port: port}}
}

// writeScopeMetadataForTest writes a scope's bd metadata.json.
func writeScopeMetadataForTest(t *testing.T, scopeRoot, metadata string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(scopeRoot, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scopeMetadataJSONPath(scopeRoot), []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
}

const (
	directScopeMetadataForTest     = `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"mp"}`
	proxiedScopeMetadataForTest    = `{"database":"dolt","backend":"dolt","dolt_mode":"proxied-server","dolt_database":"mp"}`
	teamServerScopeMetadataForTest = `{"database":"dolt","backend":"dolt","dolt_mode":"proxied-server","dolt_team_server":true,"dolt_database":"mp"}`
)

// useBdSchemaRefusalCityConfigForTest pins the city config a remediation
// line reads, and resolves no pinned bd, so its commands name bd.
func useBdSchemaRefusalCityConfigForTest(t *testing.T, cfg *config.City) {
	t.Helper()
	oldConfig, oldDeps := bdSchemaRefusalCityConfig, liveBdSchemaDeps
	bdSchemaRefusalCityConfig = func(string) *config.City { return cfg }
	liveBdSchemaDeps.binary = func(string, string) string { return "" }
	t.Cleanup(func() { bdSchemaRefusalCityConfig, liveBdSchemaDeps = oldConfig, oldDeps })
}

// bdSchemaObservedCityForTest is a city directory with a runtime directory,
// where provider-owned ops record what bd said, and a fixed clock.
func bdSchemaObservedCityForTest(t *testing.T) string {
	t.Helper()
	cityPath := t.TempDir()
	if err := os.MkdirAll(citylayout.RuntimeDataDir(cityPath), 0o700); err != nil {
		t.Fatal(err)
	}
	old := bdSchemaNow
	bdSchemaNow = func() time.Time { return time.Date(2026, 12, 27, 1, 2, 3, 0, time.UTC) }
	t.Cleanup(func() { bdSchemaNow = old })
	return cityPath
}

// requireInOrder fails unless every step appears in got, each after the end
// of the last.
func requireInOrder(t *testing.T, got string, steps ...string) {
	t.Helper()
	at := 0
	for _, step := range steps {
		i := strings.Index(got[at:], step)
		if i < 0 {
			if strings.Contains(got, step) {
				t.Fatalf("has %q out of order:\n%s", step, got)
			}
			t.Fatalf("lacks %q:\n%s", step, got)
		}
		at += i + len(step)
	}
}

// The bd messages gc reads, rendered by the beads library linked into gc
// wherever it exports the error type, in the text form bd prints them.
func bdConsentRefusalForTest() string {
	return "Error: " + (&beadslib.MigrateConsentError{CurrentVersion: 74, LatestVersion: 75, Pending: 1}).UserMessage()
}

func bdGateForTest(decision, fallback string) *beadslib.RemoteMigrateGateError {
	return &beadslib.RemoteMigrateGateError{CurrentVersion: 74, LatestVersion: 75, Pending: 1, Decision: decision, FallbackReason: fallback, SkewVersions: []int{75}}
}

// bdTeamServerRefusalForTest is the team-server lane's refusal of a behind
// schema, verbatim (beads uow/team_server_schema.go; not exported).
const bdTeamServerRefusalForTest = "Error: uow: database \"mp\" is at schema v74, this bd expects v75; the schema is managed by beads-team-server — ask your operator to run 'bts migrate', or use a bd built against schema v74"

// bdReadThroughWarningForTest is what a read-only bd open (a provider-owned
// scope's `bd ping`) prints to stderr when it reads through a refused
// migration, and then exits 0 (beads uow readThroughRefusedMigration).
func bdReadThroughWarningForTest(gate *beadslib.RemoteMigrateGateError) string {
	return "Warning: " + gate.UserMessage() + "  Read-only command: continuing on schema v74 without migrating.\n  Writes stay blocked until the steps above are done.\n"
}

// TestBdSchemaProxiedProbeNamesAGapBehindTheLinkedLibrary pins the proxied
// lane of the bd schema notice: a scope whose live proxy serves a database
// behind the linked library gets a notice located at the proxy's loopback
// listener and naming bd's proxied steps, while one at the linked schema gets
// none.
func TestBdSchemaProxiedProbeNamesAGapBehindTheLinkedLibrary(t *testing.T) {
	linked := linkedCursorsForTest()
	scope := bdSchemaScope{label: `rig "mp"`, root: "/srv/mp", rig: "mp", proxied: true}
	city := bdSchemaCity{path: "/city", seriesFloor: linked.Main - 10}

	t.Run("behind", func(t *testing.T) {
		probes := 0
		p := fakeBdSchemaProxiedProbe(liveProxyEndpointForTest(41234), proxyendpoint.ProbeResult{
			Outcome: proxyendpoint.ProbeServed,
			Cursors: proxyendpoint.Cursors{Main: linked.Main - 1, Ignored: linked.Ignored},
		}, &probes)
		report := collectBdSchemaReport(city, []bdSchemaScope{scope}, bdSchemaDeps{
			read:    p.read,
			binary:  func(string, string) string { return "" },
			version: func(string) string { return "" },
		})
		if probes != 1 || len(report.notices) != 1 || len(report.unreadable) != 0 {
			t.Fatalf("probes = %d, report = %+v, want one notice", probes, report)
		}
		notice := report.notices[0]
		requireInOrder(t, notice,
			`bd schema: rig "mp" database "mp" on 127.0.0.1:41234 is at schema `,
			"The migrator must move both lanes",
			"1. stop every client of the workspace, with `gc stop /city`",
			"run `cd /srv/mp && BEADS_DIR=/srv/mp/.beads bd migrate schema --force` "+bdShellNote(),
			"4. restart the clients, with `gc start /city`",
			"5. if the database has a Dolt remote, publish with `bd dolt push` from a workspace with direct access to the database: the proxied workspace refuses it",
		)
		if strings.Contains(notice, "gc bd") {
			t.Fatalf("notice names gc bd, want bd's own command:\n%s", notice)
		}
		if g := report.gaps[0]; g.host != "127.0.0.1" || g.port != "41234" || g.database != "mp" {
			t.Fatalf("gap locates the wrong database: %+v", g)
		}
	})

	t.Run("at the linked schema", func(t *testing.T) {
		probes := 0
		p := fakeBdSchemaProxiedProbe(liveProxyEndpointForTest(41234), proxyendpoint.ProbeResult{
			Outcome: proxyendpoint.ProbeServed, Cursors: linked,
		}, &probes)
		_, found, err := p.read("/city", scope)
		if err != nil || found || probes != 1 {
			t.Fatalf("found = %v, err = %v, probes = %d; want no gap after one probe", found, err, probes)
		}
	})
}

// TestBdSchemaProxiedProbeLeavesAScopeItCannotReadUnread pins what the
// proxied lane does when it cannot read the cursors: a proxy that is not live
// is reported unreadable without a single dial (gc never starts a proxy to
// read a schema), and one that does not serve the probe is unreadable with
// its outcome.
func TestBdSchemaProxiedProbeLeavesAScopeItCannotReadUnread(t *testing.T) {
	scope := bdSchemaScope{label: "city", root: "/city", proxied: true}
	for _, tc := range []struct {
		name       string
		ep         proxyendpoint.Endpoint
		result     proxyendpoint.ProbeResult
		wantProbes int
		wantErr    string
	}{
		{
			name:    "no proxy running",
			ep:      proxyendpoint.Endpoint{Verdict: proxyendpoint.VerdictNoRecord, Err: proxyendpoint.ErrNoProxy},
			wantErr: "no live bd proxy (no_record)",
		},
		{
			name:    "dead proxy",
			ep:      proxyendpoint.Endpoint{Verdict: proxyendpoint.VerdictDead, Record: proxyendpoint.Record{PID: 4242, Port: 41234}},
			wantErr: "gc does not start one to read its schema",
		},
		{
			name:       "proxy refuses the probe",
			ep:         liveProxyEndpointForTest(41234),
			result:     proxyendpoint.ProbeResult{Outcome: proxyendpoint.ProbeRefused, Err: errors.New("connection refused")},
			wantProbes: 1,
			wantErr:    "did not serve the schema probe (refused): connection refused",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probes := 0
			p := fakeBdSchemaProxiedProbe(tc.ep, tc.result, &probes)
			_, found, err := p.read("/city", scope)
			if err == nil || found {
				t.Fatalf("found = %v, err = %v, want the scope unreadable", found, err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
			}
			if probes != tc.wantProbes {
				t.Fatalf("data port probed %d time(s), want %d", probes, tc.wantProbes)
			}
		})
	}
}

// TestBdSchemaProxiedProbeNeverDialsADataAuthProxy pins that a live proxy
// whose record carries bd's control_proto marker is declined without a
// connection: a listener stands on the recorded port, and the real probe
// leaves it with nothing to accept.
func TestBdSchemaProxiedProbeNeverDialsADataAuthProxy(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close() //nolint:errcheck // test listener
	port := listener.Addr().(*net.TCPAddr).Port
	ep := proxyendpoint.Endpoint{Verdict: proxyendpoint.VerdictLive, Record: proxyendpoint.Record{PID: 4242, Port: port, ControlProto: 1}}
	probes := 0
	p := fakeBdSchemaProxiedProbe(ep, proxyendpoint.ProbeResult{}, &probes)
	p.probe = proxyendpoint.ProbeEndpoint

	_, found, err := p.read("/city", bdSchemaScope{label: "city", root: "/city", proxied: true})
	if err == nil || found || !errors.Is(err, proxyendpoint.ErrDataAuthRequired) {
		t.Fatalf("found = %v, err = %v, want the data-auth decline", found, err)
	}
	if !strings.Contains(err.Error(), "serves only bd's own handshake") {
		t.Fatalf("err = %v, want it to say why", err)
	}
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if conn, err := listener.Accept(); err == nil {
		conn.Close() //nolint:errcheck // test connection
		t.Fatal("the probe dialed a proxy that serves only bd's handshake")
	}
}

// TestBdSchemaProxiedScopeEligibleOnlyForGcServedProxiedScopes pins which
// scopes the proxied lane reads: a bd scope in proxied-server mode, and none
// whose migrations belong to bd itself (embedded, DoltLite), to a store gc
// does not serve (an opaque binding, an http backend) or to a hosted service.
func TestBdSchemaProxiedScopeEligibleOnlyForGcServedProxiedScopes(t *testing.T) {
	const proxied = `{"database":"dolt","backend":"dolt","dolt_mode":"proxied-server","dolt_database":"hq"}`
	for _, tc := range []struct {
		name        string
		backend     string
		metadata    string
		hosted      bool
		wantProxied bool
		wantDirect  bool
	}{
		{name: "bd scope in proxied-server mode", metadata: proxied, wantProxied: true},
		{name: "bd scope in server mode", metadata: `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"hq"}`, wantDirect: true},
		{name: "bd scope in embedded mode", metadata: `{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"hq"}`},
		{name: "bd scope on DoltLite", backend: "doltlite", metadata: proxied},
		{name: "bd scope on an http backend", metadata: `{"backend":"http","dolt_mode":"proxied-server"}`},
		{name: "bd scope bound to a store gc does not serve", metadata: `{"backend":"dolt","dolt_mode":"proxied-server","storage_endpoint":"opaque-remote","storage_database":"work"}`},
		{name: "proxied scope in a hosted city", metadata: proxied, hosted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_BEADS", "")
			t.Setenv("GC_BEADS_SCOPE_ROOT", "")
			t.Setenv("GC_BEADS_BACKEND", tc.backend)
			cityPath := t.TempDir()
			if tc.hosted {
				cityPath = writeHostedBeadsCity(t, "https://beads.example", config.StorageAuthCredentialProvider, false)
			}
			writeScopeMetadataForTest(t, cityPath, tc.metadata)
			if got := bdSchemaProxiedScopeEligible(cityPath, cityPath); got != tc.wantProxied {
				t.Fatalf("bdSchemaProxiedScopeEligible = %v, want %v", got, tc.wantProxied)
			}
			scopes := bdSchemaScopesFor(cityPath, nil)
			switch {
			case tc.wantProxied || tc.wantDirect:
				if len(scopes) != 1 || scopes[0].proxied != tc.wantProxied {
					t.Fatalf("scopes = %+v, want the city with proxied=%v", scopes, tc.wantProxied)
				}
			case len(scopes) != 0:
				t.Fatalf("scopes = %+v, want none", scopes)
			}
		})
	}
}

// TestBdSchemaNoticeStepsFollowTheScopeTopology pins the remedy each topology
// gets, step for step as the beads 1.4-to-1.5 upgrade guide gives it: a
// direct scope with no remote the plain verb once; a direct scope with a Dolt
// remote the bare verb first on one machine, the forced verb only if bd names
// it, then the publish, never bracketed with gc stop and gc start (that would
// stop gc's managed Dolt server too); a proxied scope the client-stopping
// forced flow; and a team-server scope no client step at all.
func TestBdSchemaNoticeStepsFollowTheScopeTopology(t *testing.T) {
	linked := linkedCursorsForTest()
	gap := func(scope bdSchemaScope) bdSchemaGap {
		return bdSchemaGap{
			scope: scope, database: "mp", endpoint: "127.0.0.1:41234",
			observed:  proxyendpoint.Cursors{Main: linked.Main - 1, Ignored: linked.Ignored},
			linked:    linked,
			direction: beads.ProxiedSkewDirBehind,
		}
	}
	city := bdSchemaCity{path: "/srv/my city", seriesFloor: linked.Main - 10}
	direct := bdSchemaScope{label: `rig "mp"`, root: "/srv/mp", rig: "mp"}
	proxied := bdSchemaScope{label: `rig "mp"`, root: "/srv/mp", rig: "mp", proxied: true}
	noClientStops := func(t *testing.T, got string) {
		t.Helper()
		for _, absent := range []string{"gc stop", "gc start", "BD_ALLOW", "gc bd"} {
			if strings.Contains(got, absent) {
				t.Fatalf("a direct scope's notice names %q:\n%s", absent, got)
			}
		}
	}

	t.Run("server mode without a Dolt remote", func(t *testing.T) {
		got := gap(direct).notice(city, "/opt/beads/bd", "")
		requireInOrder(t, got,
			"an operator migrates it with a bd at that schema: run `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd migrate schema` "+bdShellNote()+", once, from one workspace.",
			"If the Dolt server needs a password, export it as BEADS_DOLT_PASSWORD first: gc takes it from GC_DOLT_PASSWORD, or from '/srv/my city/.beads/.env' for a managed rig",
		)
		noClientStops(t, got)
		for _, absent := range []string{"--force", "dolt push", "BEADS_DOLT_* variables"} {
			if strings.Contains(got, absent) {
				t.Fatalf("a remote-less direct notice names %q:\n%s", absent, got)
			}
		}
	})

	t.Run("server mode with a Dolt remote", func(t *testing.T) {
		remote := gap(direct)
		remote.hasRemote = true
		got := remote.notice(city, "/opt/beads/bd", "")
		requireInOrder(t, got,
			"it has a Dolt remote, so migrate it from exactly one machine, the designated migrator.",
			"Every other clone of that remote does not migrate or force: once the migrator has pushed, it takes the migrated database with `bd dolt pull`. A clone still on its older bd pulls with that bd, then upgrades",
			"On the designated migrator: 1. run `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd migrate schema` "+bdShellNote()+" there first (in server mode a read command such as `bd list` does not show the remote-migrate gate's stops)",
			"if it prints an adopt, pull-first or forked-schema stop, follow that stop instead of forcing (an adopt stop means another clone already migrated and pushed that remote)",
			"2. if it refuses and names --force for the designated migrator, run `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd migrate schema --force`",
			"3. publish with `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd dolt push`",
		)
		noClientStops(t, got)
	})

	t.Run("proxied", func(t *testing.T) {
		got := gap(proxied).notice(city, "/opt/beads/bd", "")
		requireInOrder(t, got,
			"1. stop every client of the workspace, with `gc stop '/srv/my city'` (gc's controller, its native reads and its agents are clients of it)",
			"2. if the database has a Dolt remote, run `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd list` first, and if it prints a stop (adopt, pull first, or forked schema), follow it instead of forcing",
			"3. in the workspace (with a Dolt remote, on one clone of that remote only), run `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd migrate schema --force` "+bdShellNote(),
			"4. restart the clients, with `gc start '/srv/my city'`",
			"5. if the database has a Dolt remote, publish with `bd dolt push` from a workspace with direct access to the database: the proxied workspace refuses it",
			"Every other clone of that remote does not migrate: once the migrator has pushed, it takes the migrated database with `bd dolt pull` on the server host, from a workspace with direct access to the database, which adopts it",
		)
		for _, absent := range []string{"BD_ALLOW", "gc bd", "/opt/beads/bd dolt push", "If the Dolt server needs a password"} {
			if strings.Contains(got, absent) {
				t.Fatalf("proxied notice names %q:\n%s", absent, got)
			}
		}
	})

	t.Run("proxied, opted in to schema-behind migration", func(t *testing.T) {
		optedIn := city
		optedIn.allowBehind = true
		got := gap(bdSchemaScope{label: "city", root: "/srv/my city", proxied: true}).notice(optedIn, "", "")
		requireInOrder(t, got, "To migrate it first", "`gc stop '/srv/my city'`", "bd migrate schema --force", "`gc start '/srv/my city'`")
	})

	t.Run("configured migrate command with {{.Force}}", func(t *testing.T) {
		configured := city
		configured.migrateCommand = "cd {{shq .ScopeDir}} && /opt/migrator/bd migrate schema {{.Force}}"
		got := gap(proxied).notice(configured, "/opt/beads/bd", "")
		requireInOrder(t, got,
			"`gc stop '/srv/my city'`",
			"run `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd list` first",
			"run `cd /srv/mp && /opt/migrator/bd migrate schema --force`",
			"`gc start '/srv/my city'`",
		)
		remote := gap(direct)
		remote.hasRemote = true
		got = remote.notice(configured, "/opt/beads/bd", "")
		requireInOrder(t, got,
			"1. run `cd /srv/mp && /opt/migrator/bd migrate schema` "+bdShellNote(),
			"2. if it refuses and names --force for the designated migrator, run `cd /srv/mp && /opt/migrator/bd migrate schema --force`",
		)
	})

	t.Run("team server", func(t *testing.T) {
		got := gap(bdSchemaScope{label: "city", root: "/srv/my city", proxied: true, teamServer: true}).notice(city, "/opt/beads/bd", "")
		if !strings.Contains(got, "beads-team-server owns this database's schema and bd never migrates it, so there is no client-side step") {
			t.Fatalf("team-server notice must send the operator to the server:\n%s", got)
		}
		for _, absent := range []string{"migrate schema", "gc stop"} {
			if strings.Contains(got, absent) {
				t.Fatalf("team-server notice names %q, a client step:\n%s", absent, got)
			}
		}
	})
}

// TestClassifyBdSchemaOutputReadsBdsOwnMessages pins gc's one table of bd's
// schema messages against the linked library's own renderings: a consent
// refusal and the shared-store gate's no-remote arm ask for a migration, the
// plain remote stop for the designated migrator's flow, the adopt,
// fast-forward, fork-skew and data-behind stops for bd's stop and no
// migration, a server-owned schema for no client step, and a database ahead
// of bd, bd's JSON refusal code alone, or an unrelated failure for nothing.
func TestClassifyBdSchemaOutputReadsBdsOwnMessages(t *testing.T) {
	dataBehind := bdGateForTest("", "data-behind")
	proxiedDataBehind := bdGateForTest("", "data-behind")
	proxiedDataBehind.Proxied = true
	for _, tc := range []struct {
		name string
		text string
		want bdSchemaRefusalKind
	}{
		{"consent refusal, Error", (&beadslib.MigrateConsentError{CurrentVersion: 74, LatestVersion: 75, Pending: 1}).Error(), bdRefusalMigrate},
		{"consent refusal, text mode", bdConsentRefusalForTest(), bdRefusalMigrate},
		{"shared-store gate, read-through warning", bdReadThroughWarningForTest(bdGateForTest("shared-no-remote", "")), bdRefusalShared},
		{"shared-store gate, refusal", "Error: " + bdGateForTest("shared-no-remote", "").UserMessage(), bdRefusalShared},
		{"plain remote stop", "Error: " + bdGateForTest("", "").UserMessage(), bdRefusalRemote},
		{"adopt stop", bdReadThroughWarningForTest(bdGateForTest("adopt", "")), bdRefusalAdopt},
		{"lossless adopt stop", bdReadThroughWarningForTest(bdGateForTest("adopt-ff", "")), bdRefusalAdopt},
		{"fork-skew stop", "Error: " + bdGateForTest("fork-skew", "").UserMessage(), bdRefusalStop},
		{"data-behind stop", "Error: " + dataBehind.UserMessage(), bdRefusalStop},
		{"data-behind stop, proxied", bdReadThroughWarningForTest(proxiedDataBehind), bdRefusalStop},
		// SchemaBehindError and the proxied front door's refusal are not
		// exported by the linked library (internal/storage/schema, cmd/bd), so
		// these are bd's text verbatim.
		{"schema behind", "Error: schema version mismatch: database is at v74, binary expects v75; bd does not migrate a database without explicit consent — run `bd migrate schema` in that workspace to migrate", bdRefusalMigrate},
		{"schema behind, gateway", "Error: schema version mismatch: database is at v74, binary expects v75; the gateway server owns this database's schema and bd never migrates it — ask the server administrator to upgrade the database", bdRefusalServerOwned},
		{"team-server lane", bdTeamServerRefusalForTest, bdRefusalServerOwned},
		{"team-server front door", "Error: migrate schema is not supported in proxied-server mode without --force: on a team-server workspace the team server owns the schema, so this command only verifies it and migrates nothing. Run `bd migrate schema --force` to verify it; no client needs to stop", bdRefusalServerOwned},
		{"team server, no schema yet", "Error: uow: database \"mp\" has no beads schema — the schema is managed by beads-team-server; ask your operator to run 'bts init' first", bdRefusalNone},
		{"proxied front door", "Error: migrate schema is not supported in proxied-server mode without --force: it promotes the schema underneath every library client connected to this proxy's backend", bdRefusalMigrate},
		{"database ahead of bd", (&beadslib.SchemaSkewError{DBVersion: 75, BinaryVersion: 74}).Error(), bdRefusalNone},
		{"bd's JSON refusal code alone", `{"code":"proxy.migrate.unsupported"}`, bdRefusalNone},
		{"unrelated failure", "dial tcp 127.0.0.1:3307: connect: connection refused", bdRefusalNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := classifyBdSchemaOutput(tc.text); got != tc.want {
				t.Fatalf("classifyBdSchemaOutput = %v, want %v for:\n%s", got, tc.want, tc.text)
			}
		})
	}
}

// TestGcBeadsBdRemoteGatePatternsAreGcMarkers pins gc-beads-bd.sh's own match
// of bd's remote-migrate gate messages on its bootstrap path to gc's marker
// table, so the script and gc read the same messages the same way.
func TestGcBeadsBdRemoteGatePatternsAreGcMarkers(t *testing.T) {
	script, err := os.ReadFile(filepath.Join(repoRootForLint(t), "examples", "bd", "assets", "scripts", "gc-beads-bd.sh"))
	if err != nil {
		t.Fatal(err)
	}
	var caseLine string
	for _, line := range strings.Split(string(script), "\n") {
		if strings.Contains(line, `"refusing to `) && strings.HasSuffix(strings.TrimSpace(line), ")") {
			caseLine = strings.TrimSpace(line)
			break
		}
	}
	if caseLine == "" {
		t.Fatal("gc-beads-bd.sh no longer matches bd's remote-migrate gate messages; update this test")
	}
	quoted := regexp.MustCompile(`"([^"]*)"`)
	for _, alternative := range strings.Split(strings.TrimSuffix(caseLine, ")"), "|") {
		var fragments []string
		for _, m := range quoted.FindAllStringSubmatch(alternative, -1) {
			fragments = append(fragments, m[1])
		}
		found := false
		for _, marker := range bdSchemaRefusalMarkers {
			if strings.Join(marker.all, "\x00") == strings.Join(fragments, "\x00") {
				found = marker.kind == bdRefusalRemote || marker.kind.isStop()
			}
		}
		if !found {
			t.Fatalf("gc-beads-bd.sh pattern %q is not a remote-gate marker in bdSchemaRefusalMarkers", alternative)
		}
	}
}

// TestBdSchemaRefusalRemediationFollowsTheMessageAndTopology pins the
// error-path remediation: bd's text stays first and verbatim, and gc's line
// after it names the scope and its directory with the steps for bd's message
// and the scope's topology. A stop gets no migrate command, a direct scope
// whose remote gc cannot read covers the remote case, and a non-refusal is
// returned unchanged.
func TestBdSchemaRefusalRemediationFollowsTheMessageAndTopology(t *testing.T) {
	t.Setenv("GC_BEADS", "")
	cityPath := t.TempDir()
	rigPath := t.TempDir()
	useBdSchemaRefusalCityConfigForTest(t, &config.City{Rigs: []config.Rig{{Name: "mp", Path: rigPath}}})
	head := `bd schema: rig "mp" database (scope directory ` + rigPath + `)`
	plain := "`cd " + rigPath + " && BEADS_DIR=" + rigPath + "/.beads bd migrate schema` " + bdShellNote()
	forced := "`cd " + rigPath + " && BEADS_DIR=" + rigPath + "/.beads bd migrate schema --force`"
	push := "`cd " + rigPath + " && BEADS_DIR=" + rigPath + "/.beads bd dolt push`"
	remediate := func(t *testing.T, metadata, bdText string) string {
		t.Helper()
		writeScopeMetadataForTest(t, rigPath, metadata)
		bdErr := errors.New("provider-owned beads start: " + bdText)
		got := withBdSchemaRefusalRemediation(cityPath, rigPath, bdErr)
		if !errors.Is(got, bdErr) || !strings.HasPrefix(got.Error(), bdErr.Error()+"; "+head) {
			t.Fatalf("bd's text is not kept verbatim ahead of gc's scope line: %v", got)
		}
		if again := withBdSchemaRefusalRemediation(cityPath, rigPath, got); again.Error() != got.Error() {
			t.Fatalf("remediation appended twice: %v", again)
		}
		return got.Error()
	}

	t.Run("consent refusal, direct scope", func(t *testing.T) {
		got := remediate(t, directScopeMetadataForTest, bdConsentRefusalForTest())
		requireInOrder(t, got, "run "+plain+", once, from one workspace. If the database has a Dolt remote, migrate it from exactly one machine", "run "+forced+" there, then publish with "+push, "Every other clone of that remote does not migrate or force", "BEADS_DOLT_PASSWORD")
		if strings.Contains(got, "gc stop") {
			t.Fatalf("a direct scope is never bracketed with gc stop: %s", got)
		}
	})
	t.Run("shared-store gate, direct scope", func(t *testing.T) {
		got := remediate(t, directScopeMetadataForTest, "Error: "+bdGateForTest("shared-no-remote", "").UserMessage())
		_, gc, _ := strings.Cut(got, "; "+head)
		if !strings.Contains(gc, "run "+plain+", once, from one workspace.") || strings.Contains(gc, "--force") {
			t.Fatalf("bd found no remote, so the line is the plain verb alone: %s", gc)
		}
	})
	t.Run("plain remote stop, direct scope", func(t *testing.T) {
		got := remediate(t, directScopeMetadataForTest, "Error: "+bdGateForTest("", "").UserMessage())
		_, gc, _ := strings.Cut(got, "; "+head)
		requireInOrder(t, gc, "it has a Dolt remote, so migrate it from exactly one machine", "Every other clone of that remote does not migrate or force", "1. run "+plain, "2. if it refuses and names --force for the designated migrator, run "+forced, "3. publish with "+push)
	})
	for _, decision := range []string{"adopt", "adopt-ff", "fork-skew"} {
		t.Run(decision+" stop", func(t *testing.T) {
			got := remediate(t, directScopeMetadataForTest, "Error: "+bdGateForTest(decision, "").UserMessage())
			_, gc, _ := strings.Cut(got, "; "+head)
			want := "Follow the stop bd printed; do not migrate or force a migration here."
			if decision != "fork-skew" {
				// The linked library's adopt bodies name the pull that
				// adopts (from beads 1.5.0-rc.3), so gc defers to it.
				want = "Do not migrate or force a migration here: adopt it with the pull bd's message names"
			}
			if !strings.Contains(gc, want) || strings.Contains(gc, "migrate schema") {
				t.Fatalf("a stop gets bd's text and no migrate command (want %q): %s", want, gc)
			}
		})
	}
	t.Run("data-behind stop", func(t *testing.T) {
		got := remediate(t, directScopeMetadataForTest, "Error: "+bdGateForTest("", "data-behind").UserMessage())
		_, gc, _ := strings.Cut(got, "; "+head)
		if strings.Contains(gc, "migrate schema") {
			t.Fatalf("a data-behind stop gets no migrate command: %s", gc)
		}
	})
	t.Run("consent refusal, proxied scope", func(t *testing.T) {
		got := remediate(t, proxiedScopeMetadataForTest, bdConsentRefusalForTest())
		requireInOrder(t, got,
			"1. stop every client of the workspace, with `gc stop "+cityPath+"`",
			"BEADS_DIR="+rigPath+"/.beads bd list",
			"BEADS_DIR="+rigPath+"/.beads bd migrate schema --force",
			"4. restart the clients, with `gc start "+cityPath+"`",
			"5. if the database has a Dolt remote, publish with `bd dolt push` from a workspace with direct access to the database",
		)
	})
	t.Run("team server", func(t *testing.T) {
		got := remediate(t, teamServerScopeMetadataForTest, bdTeamServerRefusalForTest)
		_, gc, _ := strings.Cut(got, "; "+head)
		if !strings.Contains(gc, "there is no client-side step") || strings.Contains(gc, "migrate schema") || strings.Contains(gc, "gc stop") {
			t.Fatalf("team-server remediation names a client step: %s", gc)
		}
	})
	t.Run("not a bd schema message", func(t *testing.T) {
		writeScopeMetadataForTest(t, rigPath, directScopeMetadataForTest)
		other := errors.New("provider-owned beads start: dolt: connection refused")
		if got := withBdSchemaRefusalRemediation(cityPath, rigPath, other); got.Error() != other.Error() {
			t.Fatalf("non-refusal changed: %v", got)
		}
		ahead := errors.New("bd list: " + (&beadslib.SchemaSkewError{DBVersion: 75, BinaryVersion: 74}).Error())
		if got := withBdSchemaRefusalRemediation(cityPath, rigPath, ahead); got.Error() != ahead.Error() {
			t.Fatalf("a database ahead of bd got a migration remediation: %v", got)
		}
		if got := withBdSchemaRefusalRemediation(cityPath, rigPath, nil); got != nil {
			t.Fatalf("nil error became %v", got)
		}
	})
}

// TestBdSchemaNoticeComesFromBdsWarningOnASuccessfulOp pins the default
// proxied city's notice: gc cannot read a database behind a proxy that
// serves only bd's handshake, but the provider op's `bd ping` read through
// the pending migration and warned on stderr. That warning, kept in the
// city's runtime directory so another gc process (gc start, gc doctor) reads
// it too, becomes the scope's notice with bd's text verbatim; an op that
// opens the database and says nothing clears it, and one that does not open
// it (stop) leaves it.
func TestBdSchemaNoticeComesFromBdsWarningOnASuccessfulOp(t *testing.T) {
	cityPath := bdSchemaObservedCityForTest(t)
	scope := bdSchemaScope{label: "city", root: cityPath, proxied: true}
	city := bdSchemaCity{path: cityPath}
	deps := bdSchemaDeps{
		read: func(string, bdSchemaScope) (bdSchemaGap, bool, error) {
			return bdSchemaGap{}, false, proxyendpoint.ErrDataAuthRequired
		},
		binary:   func(string, string) string { return "" },
		version:  func(string) string { return "" },
		observed: observedBdSchemaRefusal,
	}
	warning := bdReadThroughWarningForTest(bdGateForTest("shared-no-remote", ""))

	noteBdSchemaOutput(cityPath, scope.root, "", "start", "some other stderr line\n"+warning)
	if _, err := os.Stat(bdSchemaObservedFile(cityPath)); err != nil {
		t.Fatalf("bd's warning was not kept in the city's runtime directory: %v", err)
	}
	report := collectBdSchemaReport(city, []bdSchemaScope{scope}, deps)
	if len(report.notices) != 1 || len(report.unreadable) != 0 {
		t.Fatalf("report = %+v, want one notice from bd's warning", report)
	}
	notice := report.notices[0]
	requireInOrder(t, notice,
		"bd schema: city database (scope directory "+shellQuotePOSIXPath(cityPath)+") waits for an operator's migration",
		"1. stop every client of the workspace, with `gc stop "+shellQuotePOSIXPath(cityPath)+"`",
		"bd migrate schema --force",
		"4. restart the clients, with `gc start "+shellQuotePOSIXPath(cityPath)+"`",
		"The pinned bd reported at 2026-12-27T01:02:03Z: Warning: refusing to auto-apply 1 pending schema migration to a shared server database (v74 -> v75)",
	)
	if strings.Contains(notice, "some other stderr line") || strings.Contains(notice, "Read-only command") {
		t.Fatalf("notice quotes more than bd's message line:\n%s", notice)
	}
	adopt := parseBdSchemaRefusal(bdReadThroughWarningForTest(bdGateForTest("adopt", "")))
	if adopt == nil || !strings.Contains(adopt.text, "        <older bd> dolt pull\n") {
		t.Fatalf("a stop must keep the remedy bd prints under it: %+v", adopt)
	}

	// A quoted stop body never carries a consent env var into gc's notice,
	// and gc's line adds the upgrade guide's pull route for another clone's
	// migration.
	stop := parseBdSchemaRefusal("Warning: refusing to migrate a remote-backed database (v74 -> v75): the remote is already migrated — adopt it instead of migrating here (#4259)\n  adopt it:\n        bd bootstrap\n  Scripted/CI consent: BD_ALLOW_MIGRATE=1 bd <command>\n        (or BD_ALLOW_REMOTE_MIGRATE=1 bd migrate in scripted/CI use)\n")
	stopNotice := stop.notice(city, scope, "")
	if strings.Contains(stopNotice, "BD_ALLOW_") || strings.Contains(stopNotice, "Scripted/CI consent") || !strings.Contains(stopNotice, "bd bootstrap") {
		t.Fatalf("stop notice must keep bd's body without its consent env lines:\n%s", stopNotice)
	}
	if !strings.Contains(stopNotice, "Do not migrate or force a migration here: take that migration with `bd dolt pull` on the server host, from a workspace with direct access to the database (the proxied workspace refuses the pull), which adopts it") ||
		!strings.Contains(stopNotice, "bd's suggested `bd bootstrap` re-clone fails on a shared server.") ||
		strings.Contains(stopNotice, "release that created") {
		t.Fatalf("stop notice lacks the pull route that adopts another clone's migration:\n%s", stopNotice)
	}

	noteBdSchemaOutput(cityPath, scope.root, "", "stop", "")
	if r, _ := observedBdSchemaRefusal(cityPath, scope.root, ""); r == nil {
		t.Fatal("a stop, which opens no database, forgot bd's warning")
	}
	noteBdSchemaOutput(cityPath, scope.root, "", "health", "")
	if r, cleanAt := observedBdSchemaRefusal(cityPath, scope.root, ""); r != nil || cleanAt.IsZero() {
		t.Fatalf("observed = %+v clean at %v, want a clean health ping recorded as clean", r, cleanAt)
	}
	report = collectBdSchemaReport(city, []bdSchemaScope{scope}, deps)
	if len(report.notices) != 0 || len(report.unreadable) != 0 || len(report.bdClean) != 1 {
		t.Fatalf("report = %+v, want the warning forgotten and the scope reported clean by bd, not read by gc", report)
	}

	// A server-mode ping opens read-only without bd's gate, so a clean one
	// says nothing: a direct scope gc could not read stays not checked.
	direct := bdSchemaScope{label: "city", root: cityPath, bdOwned: true}
	directDeps := deps
	directDeps.read = func(string, bdSchemaScope) (bdSchemaGap, bool, error) {
		return bdSchemaGap{}, false, errBdSchemaBdOwnedDown
	}
	report = collectBdSchemaReport(city, []bdSchemaScope{direct}, directDeps)
	if len(report.bdClean) != 0 || len(report.unreadable) != 1 {
		t.Fatalf("report = %+v, want a direct scope's clean ping ignored", report)
	}

	noRuntime := t.TempDir()
	noteBdSchemaOutput(noRuntime, noRuntime, "", "start", warning)
	if r, cleanAt := observedBdSchemaRefusal(noRuntime, noRuntime, ""); r != nil || !cleanAt.IsZero() {
		t.Fatal("a city with no runtime directory recorded an observation")
	}
}

// TestBdSchemaObservationIsPrivateAtomicAndTiedToItsBd pins the record's
// hygiene: the file is written whole, mode 0600, with no temporary left
// beside it, and a record one bd left is not read as another's (an upgrade in
// place gives the binary a new identity at the same path).
func TestBdSchemaObservationIsPrivateAtomicAndTiedToItsBd(t *testing.T) {
	cityPath := bdSchemaObservedCityForTest(t)
	bdPath := filepath.Join(t.TempDir(), "bd")
	if err := os.WriteFile(bdPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	warning := bdReadThroughWarningForTest(bdGateForTest("shared-no-remote", ""))
	noteBdSchemaOutput(cityPath, cityPath, bdPath, "start", warning)

	info, err := os.Stat(bdSchemaObservedFile(cityPath))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("observation file mode = %o, want 600", mode)
	}
	siblings, err := os.ReadDir(filepath.Dir(bdSchemaObservedFile(cityPath)))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range siblings {
		if e.Name() != filepath.Base(bdSchemaObservedFile(cityPath)) && strings.Contains(e.Name(), "bd-schema-observed") {
			t.Fatalf("a temporary file was left beside the record: %s", e.Name())
		}
	}
	if r, _ := observedBdSchemaRefusal(cityPath, cityPath, bdPath); r == nil {
		t.Fatal("the bd that printed the warning does not read it back")
	}

	// The same path, upgraded in place.
	later := time.Now().Add(time.Hour)
	if err := os.WriteFile(bdPath, []byte("#!/bin/sh\n# a newer bd\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(bdPath, later, later); err != nil {
		t.Fatal(err)
	}
	if r, cleanAt := observedBdSchemaRefusal(cityPath, cityPath, bdPath); r != nil || !cleanAt.IsZero() {
		t.Fatalf("a record another bd left was read as this one's: %+v", r)
	}
}

// TestProviderOwnedOpKeepsBdsSchemaWarningAndRefusal pins the provider-owned
// path both ways: an op whose bd warns about the schema and succeeds keeps
// the warning for the notices, and one whose bd refuses reports bd's text
// with the scope's remediation after it, still unwrapping to the exit.
func TestProviderOwnedOpKeepsBdsSchemaWarningAndRefusal(t *testing.T) {
	city := bdSchemaObservedCityForTest(t)
	writeScopeMetadataForTest(t, city, `{"backend":"dolt","dolt_mode":"server"}`)
	script := filepath.Join(city, "provider.sh")
	stderrFile := filepath.Join(city, "stderr.txt")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat \"$GC_TEST_STDERR_FILE\" >&2\nexit \"$GC_TEST_EXIT\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"test\"\n[beads]\nprovider = \"exec:"+script+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "direct", Target: "external"}); err != nil {
		t.Fatal(err)
	}
	if err := markProviderScopeOwnershipReady(city, city); err != nil {
		t.Fatal(err)
	}
	useBdSchemaRefusalCityConfigForTest(t, nil)
	t.Setenv("GC_TEST_STDERR_FILE", stderrFile)

	t.Run("warning on success", func(t *testing.T) {
		if err := os.WriteFile(stderrFile, []byte(bdReadThroughWarningForTest(bdGateForTest("shared-no-remote", ""))), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GC_TEST_EXIT", "0")
		if err := runProviderOwnedScopeLifecycleOpContext(context.Background(), city, city, "start"); err != nil {
			t.Fatalf("start: %v", err)
		}
		if r, _ := observedBdSchemaRefusal(city, city, liveBdSchemaDeps.binary(city, city)); r == nil || r.kind != bdRefusalShared {
			t.Fatalf("observed = %+v, want bd's shared-store warning kept", r)
		}
	})
	t.Run("refusal", func(t *testing.T) {
		if err := os.WriteFile(stderrFile, []byte(bdConsentRefusalForTest()), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GC_TEST_EXIT", "1")
		err := runProviderOwnedScopeLifecycleOpContext(context.Background(), city, city, "start")
		if err == nil {
			t.Fatal("provider start succeeded, want bd's refusal")
		}
		requireInOrder(t, err.Error(),
			"provider-owned beads start: Error: This database is at schema v74; this bd release uses schema v75.",
			"Scripted/CI consent: BD_ALLOW_MIGRATE=1 bd <command>",
			"; bd schema: city database (scope directory "+shellQuotePOSIXPath(city)+")",
			"cd "+shellQuotePOSIXPath(city)+" && BEADS_DIR="+shellQuotePOSIXPath(city)+"/.beads bd migrate schema",
		)
		var exit *providerOpExitError
		if !errors.As(err, &exit) {
			t.Fatalf("err = %v, want it to still unwrap to the provider's exit", err)
		}
	})
}

// TestScopeReadinessErrorNamesABdRefusalAsUnserved pins that a readiness
// failure carrying bd's schema message leaves the scope unserved with its
// remediation even when gc could not read the database's cursors itself.
func TestScopeReadinessErrorNamesABdRefusalAsUnserved(t *testing.T) {
	t.Setenv("GC_BEADS", "")
	rigPath := t.TempDir()
	writeScopeMetadataForTest(t, rigPath, directScopeMetadataForTest)
	useBdSchemaRefusalCityConfigForTest(t, &config.City{Rigs: []config.Rig{{Name: "mp", Path: rigPath}}})
	liveBdSchemaDeps.read = func(string, bdSchemaScope) (bdSchemaGap, bool, error) {
		return bdSchemaGap{}, false, errors.New("proxied scope: no live bd proxy (no_record)")
	}

	readinessErr := errors.New("bd list: " + bdConsentRefusalForTest())
	err := scopeReadinessError("/city", rigPath, readinessErr)
	var unserved *bdSchemaUnservedError
	if !errors.As(err, &unserved) || !errors.Is(err, readinessErr) {
		t.Fatalf("err = %v, want an unserved error wrapping the readiness failure", err)
	}
	requireInOrder(t, err.Error(), "waiting for initialized bead scope readiness: bd list: Error: This database is at schema v74", `bd schema: rig "mp" database`, "bd migrate schema")

	plain := scopeReadinessError("/city", rigPath, errors.New("bd list: timeout"))
	if errors.As(plain, &unserved) || strings.Contains(plain.Error(), "bd schema:") {
		t.Fatalf("non-refusal readiness failure changed: %v", plain)
	}
}

// TestStartBeadsLifecycleLeavesARigBdRefusedUnserved pins that a rig whose
// init failed with bd's schema message is left unserved rather than taking
// the city down, says what it waits for (a migration, or its server's
// upgrade), and carries the rig's remediation.
func TestStartBeadsLifecycleLeavesARigBdRefusedUnserved(t *testing.T) {
	for _, tc := range []struct {
		name      string
		metadata  string
		bdText    string
		wantUntil string
		want      string
	}{
		{"consent refusal", directScopeMetadataForTest, bdConsentRefusalForTest(), "leaving the rig unserved until its database is migrated", "bd migrate schema"},
		{"team server", teamServerScopeMetadataForTest, bdTeamServerRefusalForTest, "leaving the rig unserved until its server is upgraded", "there is no client-side step"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, cfg := startBeadsLifecycleFixtureForTest(t, "refused", "healthy")
			writeScopeMetadataForTest(t, cfg.Rigs[0].Path, tc.metadata)
			useBdSchemaNoticesForTest(t)
			useBdSchemaRefusalCityConfigForTest(t, cfg)
			var inited []string
			old := startBeadsLifecycleInitRig
			startBeadsLifecycleInitRig = func(city, dir, _ string) error {
				inited = append(inited, dir)
				if dir == cfg.Rigs[0].Path {
					return withBdSchemaRefusalRemediation(city, dir, errors.New("provider-owned beads init: "+tc.bdText))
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
			requireInOrder(t, stderr.String(), `init rig "refused" beads: provider-owned beads init: `+tc.bdText[:30], `bd schema: rig "refused" database`, tc.want, tc.wantUntil)
		})
	}
}

// TestBdSchemaDoctorCheckWarnsOnADataAuthProxy pins that gc doctor does not
// call a database it could not read because its proxy serves only bd's own
// handshake OK: the check warns and names the bd command that reads it,
// unless bd's own last read of it (gc's readiness ping) said nothing about the
// schema.
func TestBdSchemaDoctorCheckWarnsOnADataAuthProxy(t *testing.T) {
	city := bdSchemaScope{label: "city", root: "/city", proxied: true}
	c := newBdSchemaDoctorCheckForTest([]bdSchemaScope{city}, map[string]bdSchemaReadForTest{
		"city": {err: errors.Join(errors.New("proxied scope: the bd proxy on 127.0.0.1:41234 serves only bd's own handshake"), proxyendpoint.ErrDataAuthRequired)},
	})
	r := c.Run(&doctor.CheckContext{CityPath: "/city"})
	if r.Status != doctor.StatusWarning || len(r.Details) != 1 || !strings.Contains(r.Message, "not checked: gc could not read their schema, and the pinned bd has reported nothing about it") {
		t.Fatalf("got %+v, want a warning with the scope's detail", r)
	}
	if !strings.Contains(r.Details[0], "check it with `cd /city && BEADS_DIR=/city/.beads /opt/beads/bd list`") {
		t.Fatalf("detail does not name the bd command that reads the database: %q", r.Details[0])
	}

	cleanAt := time.Date(2026, 12, 27, 1, 2, 3, 0, time.UTC)
	c.deps.observed = func(string, string, string) (*bdSchemaRefusal, time.Time) { return nil, cleanAt }
	r = c.Run(&doctor.CheckContext{CityPath: "/city"})
	if r.Status != doctor.StatusOK || strings.Contains(r.Message, "each at") || !strings.Contains(r.Message, "reported no pending migration by the pinned bd; gc did not read their schema") {
		t.Fatalf("a database only bd read clean must not be called at the linked schema: %+v", r)
	}
	if len(r.Details) != 1 || !strings.Contains(r.Details[0], "city: schema not read by gc; the pinned bd's last open of it, gc's readiness check at 2026-12-27T01:02:03Z") {
		t.Fatalf("details = %q, want the scope named as read only by bd", r.Details)
	}

	// Next to a database gc read at the linked schema, the clean one is
	// counted apart, never in "each at".
	rig := bdSchemaScope{label: `rig "a"`, root: "/a", rig: "a"}
	mixed := newBdSchemaDoctorCheckForTest([]bdSchemaScope{city, rig}, map[string]bdSchemaReadForTest{
		"city": {err: proxyendpoint.ErrDataAuthRequired},
	})
	mixed.deps.observed = func(_, root, _ string) (*bdSchemaRefusal, time.Time) {
		if root == "/city" {
			return nil, cleanAt
		}
		return nil, time.Time{}
	}
	r = mixed.Run(&doctor.CheckContext{CityPath: "/city"})
	if r.Status != doctor.StatusOK || !strings.Contains(r.Message, "1 of 2 bd database(s) checked, each at ") || !strings.Contains(r.Message, "; 1 more reported no pending migration by the pinned bd, schema not read by gc") {
		t.Fatalf("mixed message = %q", r.Message)
	}

	dead := newBdSchemaDoctorCheckForTest([]bdSchemaScope{city}, map[string]bdSchemaReadForTest{
		"city": {err: errors.New("proxied scope: no live bd proxy (no_record)")},
	})
	if r := dead.Run(&doctor.CheckContext{CityPath: "/city"}); r.Status != doctor.StatusOK {
		t.Fatalf("a stopped proxy is not a warning: %+v", r)
	}
}

// TestBdSchemaScopesForListsAProviderOwnedDirectScope pins the shape
// `gc init --beads-transport direct` writes, a bd-owned server-mode scope
// with a provider-ownership record: neither the direct nor the proxied lane
// takes it, so it has a lane of its own, read as a direct (never proxied)
// scope.
func TestBdSchemaScopesForListsAProviderOwnedDirectScope(t *testing.T) {
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	t.Setenv("GC_BEADS_BACKEND", "")
	cityPath := t.TempDir()
	writeScopeMetadataForTest(t, cityPath, directScopeMetadataForTest)
	if err := persistProviderScopeOwnership(cityPath, cityPath, providerScopeIntent{Transport: "direct", Target: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := markProviderScopeOwnershipReady(cityPath, cityPath); err != nil {
		t.Fatal(err)
	}
	if bdSchemaScopeEligible(cityPath, cityPath) || bdSchemaProxiedScopeEligible(cityPath, cityPath) {
		t.Fatal("a provider-owned direct scope is taken by the direct or proxied lane")
	}
	scopes := bdSchemaScopesFor(cityPath, nil)
	if len(scopes) != 1 || scopes[0].proxied || !scopes[0].bdOwned {
		t.Fatalf("scopes = %+v, want the city as a bd-owned direct scope", scopes)
	}
	// With bd's server for the scope down, gc does not start it: the read
	// reports the scope not checked, and gc doctor warns, never OK, with the
	// way to check it (a server-mode bd read reports no pending migration).
	if _, found, err := readBdScopeSchemaGap(cityPath, scopes[0]); found || !errors.Is(err, errBdSchemaBdOwnedDown) {
		t.Fatalf("read found = %v err = %v, want errBdSchemaBdOwnedDown", found, err)
	}
	c := newBdSchemaDoctorCheckForTest(scopes, nil)
	c.deps.read = readBdScopeSchemaGap
	c.deps.observed = func(string, string, string) (*bdSchemaRefusal, time.Time) { return nil, time.Now() }
	r := c.Run(&doctor.CheckContext{CityPath: cityPath})
	if r.Status != doctor.StatusWarning || strings.Contains(r.Message, "each at") || len(r.Details) != 1 ||
		!strings.Contains(r.Details[0], "start the city with `gc start "+shellQuotePOSIXPath(cityPath)+"` and run `gc doctor --check bd-schema` again") {
		t.Fatalf("got %+v, want a not-checked warning naming how to check it, a clean ping notwithstanding", r)
	}
}

// TestProviderOwnedInitKeepsBdsSchemaWarning pins the init path: a scope's
// provider-owned init whose bd succeeds with a schema warning keeps it for
// the notices, as the lifecycle ops do.
func TestProviderOwnedInitKeepsBdsSchemaWarning(t *testing.T) {
	city := bdSchemaObservedCityForTest(t)
	script := filepath.Join(city, "provider.sh")
	stderrFile := filepath.Join(city, "stderr.txt")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat \"$GC_TEST_STDERR_FILE\" >&2\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"test\"\n[beads]\nprovider = \"exec:"+script+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "direct", Target: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stderrFile, []byte(bdReadThroughWarningForTest(bdGateForTest("shared-no-remote", ""))), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_TEST_STDERR_FILE", stderrFile)
	useBdSchemaRefusalCityConfigForTest(t, nil)

	if _, err := runProviderOwnedScopeInit(city, city, "hq", script); err != nil {
		t.Fatalf("init: %v", err)
	}
	if r, _ := observedBdSchemaRefusal(city, city, liveBdSchemaDeps.binary(city, city)); r == nil || r.kind != bdRefusalShared {
		t.Fatalf("observed = %+v, want the init's bd warning kept", r)
	}
}
