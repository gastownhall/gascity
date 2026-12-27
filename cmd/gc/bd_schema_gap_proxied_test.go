package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/config"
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

// TestBdSchemaProxiedProbeNamesAGapBehindTheLinkedLibrary pins the proxied
// lane of the bd schema notice: a scope whose live proxy serves a database
// behind the linked library gets the same notice a direct scope gets, located
// at the proxy's loopback listener and naming gc bd's migrate command, while
// one at the linked schema gets none.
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
		for _, want := range []string{
			`bd schema: rig "mp" database "mp" on 127.0.0.1:41234 is at schema `,
			"The migrator must move both lanes",
			"1. stop every client of the database, with `gc stop /city`",
			"cd /srv/mp && BEADS_DIR=/srv/mp/.beads bd migrate schema --force (from a shell with no BEADS_DOLT_* variables set)",
			"4. if this database has a Dolt remote, publish the migrated schema with `bd dolt push` from a workspace with direct access to the database (this proxied-server workspace refuses it), so the other clones see it",
			"5. restart the clients, with `gc start /city`",
		} {
			if !strings.Contains(notice, want) {
				t.Fatalf("notice lacks %q:\n%s", want, notice)
			}
		}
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
// read a schema), one that serves only bd's BDPROXY1 handshake is declined by
// the real probe without a dial, and one that does not serve the probe is
// unreadable with its outcome.
func TestBdSchemaProxiedProbeLeavesAScopeItCannotReadUnread(t *testing.T) {
	scope := bdSchemaScope{label: "city", root: "/city", proxied: true}
	for _, tc := range []struct {
		name       string
		ep         proxyendpoint.Endpoint
		result     proxyendpoint.ProbeResult
		realProbe  bool
		wantProbes int
		wantErr    string
		wantIs     error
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
			name:      "proxy requires bd's data auth",
			ep:        proxyendpoint.Endpoint{Verdict: proxyendpoint.VerdictLive, Record: proxyendpoint.Record{PID: 4242, Port: 41234, ControlProto: 1}},
			realProbe: true,
			wantErr:   "the bd proxy on 127.0.0.1:41234 serves only bd's own handshake",
			wantIs:    proxyendpoint.ErrDataAuthRequired,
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
			if tc.realProbe {
				p.probe = proxyendpoint.ProbeEndpoint
			}
			_, found, err := p.read("/city", scope)
			if err == nil || found {
				t.Fatalf("found = %v, err = %v, want the scope unreadable", found, err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
			}
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
				t.Fatalf("err = %v, want it to wrap %v", err, tc.wantIs)
			}
			if probes != tc.wantProbes {
				t.Fatalf("data port probed %d time(s), want %d", probes, tc.wantProbes)
			}
		})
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
			if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(scopeMetadataJSONPath(cityPath), []byte(tc.metadata), 0o600); err != nil {
				t.Fatal(err)
			}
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
	directScopeMetadataForTest  = `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"mp"}`
	proxiedScopeMetadataForTest = `{"database":"dolt","backend":"dolt","dolt_mode":"proxied-server","dolt_database":"mp"}`
)

// bdConsentRefusalForTest is bd 1.5's refusal to migrate without consent, as
// it reaches gc through bd's stderr.
const bdConsentRefusalForTest = "Error: bd no longer upgrades a database automatically. bd no longer migrates a database without explicit consent: run `bd migrate schema`"

// useBdMigrateConsentCityConfigForTest pins the city config a consent
// remediation reads, and resolves no pinned bd, so the command names bd.
func useBdMigrateConsentCityConfigForTest(t *testing.T, cfg *config.City) {
	t.Helper()
	oldConfig, oldDeps := bdMigrateConsentCityConfig, liveBdSchemaDeps
	bdMigrateConsentCityConfig = func(string) *config.City { return cfg }
	liveBdSchemaDeps.binary = func(string, string) string { return "" }
	t.Cleanup(func() { bdMigrateConsentCityConfig, liveBdSchemaDeps = oldConfig, oldDeps })
}

// TestBdMigrateConsentRefusalNamesTheScopeAndItsCommand pins the error-driven
// remediation: bd's refusal to migrate without consent, either way bd words
// it, keeps bd's text and gains the scope and the command that migrates it,
// the same command a notice names (honoring beads.migrate_command); any other
// failure is returned unchanged.
func TestBdMigrateConsentRefusalNamesTheScopeAndItsCommand(t *testing.T) {
	t.Setenv("GC_BEADS", "")
	rigPath := t.TempDir()
	writeScopeMetadataForTest(t, rigPath, directScopeMetadataForTest)
	useBdMigrateConsentCityConfigForTest(t, &config.City{Rigs: []config.Rig{{Name: "mp", Path: rigPath}}})

	for _, refusal := range []string{
		"bd no longer migrates a database without explicit consent",
		"Error: bd no longer upgrades a database automatically",
		"Error: proxy.migrate.unsupported: migrate schema is not supported in proxied-server mode without --force: it promotes the schema",
	} {
		if !bdMigrateConsentRefused(errors.New("provider-owned beads start: " + refusal)) {
			t.Fatalf("bdMigrateConsentRefused(%q) = false", refusal)
		}
	}

	refusal := errors.New("provider-owned beads start: " + bdConsentRefusalForTest)
	err := withBdMigrateConsentRemediation("/city", rigPath, refusal)
	if !errors.Is(err, refusal) || !strings.HasPrefix(err.Error(), refusal.Error()+"; ") {
		t.Fatalf("err = %v, want bd's text kept ahead of the remediation", err)
	}
	rigCommand := "cd " + rigPath + " && BEADS_DIR=" + rigPath + "/.beads bd migrate schema (from a shell with no BEADS_DOLT_* variables set)"
	for _, want := range []string{`bd schema: rig "mp" database`, rigCommand} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err lacks %q: %v", want, err)
		}
	}
	if again := withBdMigrateConsentRemediation("/city", rigPath, err); again.Error() != err.Error() {
		t.Fatalf("remediation appended twice: %v", again)
	}
	if strings.Contains(err.Error(), "--force") || strings.Contains(err.Error(), "gc stop") {
		t.Fatalf("a direct scope's remediation needs neither --force nor a city stop: %v", err)
	}
	if city := withBdMigrateConsentRemediation("/city", "/city", refusal); !strings.Contains(city.Error(), "bd schema: city database") || !strings.HasSuffix(city.Error(), "cd /city && BEADS_DIR=/city/.beads bd migrate schema (from a shell with no BEADS_DOLT_* variables set)") {
		t.Fatalf("city remediation = %v", city)
	}

	other := errors.New("provider-owned beads start: dolt: connection refused")
	if got := withBdMigrateConsentRemediation("/city", rigPath, other); got.Error() != other.Error() {
		t.Fatalf("non-refusal changed: %v", got)
	}
	if got := withBdMigrateConsentRemediation("/city", rigPath, nil); got != nil {
		t.Fatalf("nil error became %v", got)
	}

	useBdMigrateConsentCityConfigForTest(t, &config.City{
		Rigs:  []config.Rig{{Name: "mp", Path: rigPath}},
		Beads: config.BeadsConfig{MigrateCommand: "cd {{.ScopeDir}} && {{.Bd}} migrate schema"},
	})
	configured := withBdMigrateConsentRemediation("/city", rigPath, refusal)
	if !strings.Contains(configured.Error(), "cd "+rigPath+" && bd migrate schema") {
		t.Fatalf("remediation does not honor beads.migrate_command: %v", configured)
	}
}

// TestScopeReadinessErrorNamesAConsentRefusalAsUnserved pins that a readiness
// failure carrying bd's consent refusal leaves the scope unserved with its
// remediation even when gc could not read the database's cursors itself.
func TestScopeReadinessErrorNamesAConsentRefusalAsUnserved(t *testing.T) {
	t.Setenv("GC_BEADS", "")
	rigPath := t.TempDir()
	writeScopeMetadataForTest(t, rigPath, directScopeMetadataForTest)
	useBdMigrateConsentCityConfigForTest(t, &config.City{Rigs: []config.Rig{{Name: "mp", Path: rigPath}}})
	old := liveBdSchemaDeps
	liveBdSchemaDeps.read = func(string, bdSchemaScope) (bdSchemaGap, bool, error) {
		return bdSchemaGap{}, false, errors.New("proxied scope: no live bd proxy (no_record)")
	}
	t.Cleanup(func() { liveBdSchemaDeps = old })

	readinessErr := errors.New("bd list: " + bdConsentRefusalForTest)
	err := scopeReadinessError("/city", rigPath, readinessErr)
	var unserved *bdSchemaUnservedError
	if !errors.As(err, &unserved) || !errors.Is(err, readinessErr) {
		t.Fatalf("err = %v, want an unserved error wrapping the readiness failure", err)
	}
	if !strings.Contains(err.Error(), bdConsentRefusalForTest) || !strings.Contains(err.Error(), "cd "+rigPath+" && BEADS_DIR="+rigPath+"/.beads bd migrate schema") {
		t.Fatalf("err = %v, want bd's text and the migrate command", err)
	}

	plain := scopeReadinessError("/city", rigPath, errors.New("bd list: timeout"))
	if errors.As(plain, &unserved) || strings.Contains(plain.Error(), "bd schema:") {
		t.Fatalf("non-refusal readiness failure changed: %v", plain)
	}
}

// TestProviderOwnedOpSurfacesBdConsentRefusalWithItsRemediation pins the
// provider-owned start path: a scope whose provider script fails with bd's
// consent refusal reports bd's text with the scope's migrate command after it,
// and still unwraps to the provider's exit.
func TestProviderOwnedOpSurfacesBdConsentRefusalWithItsRemediation(t *testing.T) {
	city := t.TempDir()
	if err := os.MkdirAll(filepath.Join(city, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(city, ".beads", "metadata.json"), []byte(`{"backend":"dolt","dolt_mode":"server"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(city, "provider.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho '"+bdConsentRefusalForTest+"' >&2\nexit 1\n"), 0o755); err != nil {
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
	useBdMigrateConsentCityConfigForTest(t, nil)
	err := runProviderOwnedScopeLifecycleOpContext(context.Background(), city, city, "start")
	if err == nil {
		t.Fatal("provider start succeeded, want bd's refusal")
	}
	if !strings.Contains(err.Error(), "provider-owned beads start: "+bdConsentRefusalForTest+"; bd schema: city database") {
		t.Fatalf("err = %v, want bd's text followed by the remediation", err)
	}
	if !strings.Contains(err.Error(), "cd "+shellQuotePOSIXPath(city)+" && BEADS_DIR="+shellQuotePOSIXPath(city)+"/.beads bd migrate schema") {
		t.Fatalf("err = %v, want the city's migrate command", err)
	}
	var exit *providerOpExitError
	if !errors.As(err, &exit) {
		t.Fatalf("err = %v, want it to still unwrap to the provider's exit", err)
	}
}

// TestStartBeadsLifecycleLeavesARigBdRefusedForConsentUnserved pins that a
// rig whose provider-owned init failed with bd's consent refusal is left
// unserved, as a rig with a read schema gap is, rather than taking the city
// down, and that the lifecycle's line carries the rig's migrate command.
func TestStartBeadsLifecycleLeavesARigBdRefusedForConsentUnserved(t *testing.T) {
	cityPath, cfg := startBeadsLifecycleFixtureForTest(t, "refused", "healthy")
	writeScopeMetadataForTest(t, cfg.Rigs[0].Path, directScopeMetadataForTest)
	useBdSchemaNoticesForTest(t)
	useBdMigrateConsentCityConfigForTest(t, cfg)
	var inited []string
	old := startBeadsLifecycleInitRig
	startBeadsLifecycleInitRig = func(city, dir, _ string) error {
		inited = append(inited, dir)
		if dir == cfg.Rigs[0].Path {
			return withBdMigrateConsentRemediation(city, dir, errors.New("provider-owned beads init: "+bdConsentRefusalForTest))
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
	for _, want := range []string{
		`init rig "refused" beads: provider-owned beads init: ` + bdConsentRefusalForTest,
		`bd schema: rig "refused" database`,
		"BEADS_DIR=" + cfg.Rigs[0].Path + "/.beads bd migrate schema",
		"leaving the rig unserved until its database is migrated",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr lacks %q:\n%s", want, stderr.String())
		}
	}
}

// TestBdSchemaNoticeCommandFollowsTheScopeTopology pins the remedy each
// topology gets, as bd itself prescribes it: a direct scope the plain
// `bd migrate schema` in its directory; a proxied scope, where bd refuses the
// bare verb because it changes the schema under every library client of the
// proxy, gc's own included, the forced migration bracketed by gc stop and gc
// start with a read first for a remote-backed database, and a configured
// beads.migrate_command in place of only the migrate step; and a team-server
// scope no client migration at all.
func TestBdSchemaNoticeCommandFollowsTheScopeTopology(t *testing.T) {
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
	const shellNote = " (from a shell with no BEADS_DOLT_* variables set)"

	t.Run("server mode without a Dolt remote", func(t *testing.T) {
		got := gap(bdSchemaScope{label: `rig "mp"`, root: "/srv/mp", rig: "mp"}).notice(city, "/opt/beads/bd", "")
		if !strings.HasSuffix(got, ": cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd migrate schema"+shellNote) {
			t.Fatalf("direct notice does not end with bd's plain migrate command:\n%s", got)
		}
		for _, absent := range []string{"--force", "gc stop", "gc start", "dolt push", "gc bd"} {
			if strings.Contains(got, absent) {
				t.Fatalf("direct notice names %q:\n%s", absent, got)
			}
		}
	})

	t.Run("server mode with a Dolt remote", func(t *testing.T) {
		remote := gap(bdSchemaScope{label: `rig "mp"`, root: "/srv/mp", rig: "mp"})
		remote.hasRemote = true
		got := remote.notice(city, "/opt/beads/bd", "")
		steps := []string{
			"1. stop every client of the database, with `gc stop '/srv/my city'`",
			"2. it has a Dolt remote, so run `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd list` first",
			"if it prints a stop (adopt, pull first, or forked schema), follow it instead of forcing",
			"3. in the scope, on one clone per remote, run cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd migrate schema --force" + shellNote,
			"4. publish the migrated schema with `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd dolt push`, so the other clones see it",
			"5. restart the clients, with `gc start '/srv/my city'`",
		}
		at := -1
		for _, step := range steps {
			i := strings.Index(got, step)
			if i < 0 {
				t.Fatalf("remote-backed notice lacks %q:\n%s", step, got)
			}
			if i <= at {
				t.Fatalf("remote-backed notice has %q out of order:\n%s", step, got)
			}
			at = i
		}
	})

	t.Run("proxied", func(t *testing.T) {
		got := gap(bdSchemaScope{label: `rig "mp"`, root: "/srv/mp", rig: "mp", proxied: true}).notice(city, "/opt/beads/bd", "")
		steps := []string{
			"1. stop every client of the database, with `gc stop '/srv/my city'`",
			"(gc's controller, its native reads and its agents are among them)",
			"2. if the database has a Dolt remote, run `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd list` first",
			"if it prints a stop (adopt, pull first, or forked schema), follow it instead of forcing",
			"3. in the scope, on one clone per remote, run cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd migrate schema --force" + shellNote,
			"4. if this database has a Dolt remote, publish the migrated schema with `bd dolt push` from a workspace with direct access to the database (this proxied-server workspace refuses it), so the other clones see it",
			"5. restart the clients, with `gc start '/srv/my city'`",
		}
		at := -1
		for _, step := range steps {
			i := strings.Index(got, step)
			if i < 0 {
				t.Fatalf("proxied notice lacks %q:\n%s", step, got)
			}
			if i <= at {
				t.Fatalf("proxied notice has %q out of order:\n%s", step, got)
			}
			at = i
		}
		if strings.Contains(got, "gc bd") || strings.Contains(got, "/opt/beads/bd dolt push") {
			t.Fatalf("proxied notice names a command bd does not prescribe there:\n%s", got)
		}
	})

	t.Run("proxied, opted in to schema-behind migration", func(t *testing.T) {
		optedIn := city
		optedIn.allowBehind = true
		got := gap(bdSchemaScope{label: "city", root: "/srv/my city", proxied: true}).notice(optedIn, "", "")
		if !strings.Contains(got, "To migrate it first") || !strings.Contains(got, "`gc stop '/srv/my city'`") || !strings.Contains(got, "bd migrate schema --force") {
			t.Fatalf("an opted-in proxied notice must still give the stop/force/start route:\n%s", got)
		}
	})

	t.Run("proxied, configured migrate command", func(t *testing.T) {
		configured := city
		configured.migrateCommand = "cd {{shq .ScopeDir}} && /opt/migrator/bd migrate schema --force"
		got := gap(bdSchemaScope{label: `rig "mp"`, root: "/srv/mp", rig: "mp", proxied: true}).notice(configured, "/opt/beads/bd", "")
		for _, step := range []string{
			"1. stop every client of the database, with `gc stop '/srv/my city'`",
			"run `cd /srv/mp && BEADS_DIR=/srv/mp/.beads /opt/beads/bd list` first",
			"3. in the scope, on one clone per remote, run cd /srv/mp && /opt/migrator/bd migrate schema --force (from a shell with no other BEADS_DOLT_* variables set)",
			"4. if this database has a Dolt remote, publish the migrated schema with `bd dolt push` from a workspace with direct access to the database (this proxied-server workspace refuses it), so the other clones see it",
			"5. restart the clients, with `gc start '/srv/my city'`",
		} {
			if !strings.Contains(got, step) {
				t.Fatalf("configured proxied notice lacks %q:\n%s", step, got)
			}
		}
		if strings.Contains(got, "/opt/beads/bd migrate schema") {
			t.Fatalf("the configured command must replace the default migrate step:\n%s", got)
		}
	})

	t.Run("team server", func(t *testing.T) {
		got := gap(bdSchemaScope{label: "city", root: "/srv/my city", proxied: true, teamServer: true}).notice(city, "/opt/beads/bd", "")
		if !strings.Contains(got, "beads-team-server owns this database's schema and bd only verifies it") || !strings.Contains(got, "the store's server must be upgraded") {
			t.Fatalf("team-server notice must send the operator to the server:\n%s", got)
		}
		for _, absent := range []string{"migrate schema", "--force", "gc stop"} {
			if strings.Contains(got, absent) {
				t.Fatalf("team-server notice names %q, a client migration:\n%s", absent, got)
			}
		}
	})
}

// TestBdMigrateConsentRemediationFollowsTheScopeTopology pins the
// error-driven remediation per topology: bd's refusal stays verbatim, and the
// line after it gives a proxied scope the stop/force/start route and a
// team-server scope the server upgrade instead of a client migration.
func TestBdMigrateConsentRemediationFollowsTheScopeTopology(t *testing.T) {
	t.Setenv("GC_BEADS", "")
	cityPath := t.TempDir()
	rigPath := t.TempDir()
	useBdMigrateConsentCityConfigForTest(t, &config.City{Rigs: []config.Rig{{Name: "mp", Path: rigPath}}})
	refusal := errors.New("bd list: Error: proxy.migrate.unsupported: migrate schema is not supported in proxied-server mode without --force")

	t.Run("proxied", func(t *testing.T) {
		writeScopeMetadataForTest(t, rigPath, proxiedScopeMetadataForTest)
		got := withBdMigrateConsentRemediation(cityPath, rigPath, refusal).Error()
		if !strings.HasPrefix(got, refusal.Error()+"; bd schema: rig \"mp\" database (scope directory "+rigPath+")") {
			t.Fatalf("bd's refusal is not kept verbatim ahead of gc's scope line: %s", got)
		}
		for _, want := range []string{
			"1. stop every client of the database, with `gc stop " + cityPath + "`",
			"BEADS_DIR=" + rigPath + "/.beads bd list",
			"BEADS_DIR=" + rigPath + "/.beads bd migrate schema --force",
			"4. if this database has a Dolt remote, publish the migrated schema with `bd dolt push` from a workspace with direct access to the database (this proxied-server workspace refuses it), so the other clones see it",
			"5. restart the clients, with `gc start " + cityPath + "`",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("proxied remediation lacks %q: %s", want, got)
			}
		}
	})

	t.Run("team server", func(t *testing.T) {
		writeScopeMetadataForTest(t, rigPath, `{"database":"dolt","backend":"dolt","dolt_mode":"proxied-server","dolt_team_server":true,"dolt_database":"mp"}`)
		got := withBdMigrateConsentRemediation(cityPath, rigPath, refusal).Error()
		if !strings.HasPrefix(got, refusal.Error()+"; ") || !strings.Contains(got, "the store's server must be upgraded") {
			t.Fatalf("team-server remediation = %s", got)
		}
		if strings.Contains(got, "migrate schema --force") || strings.Contains(got, "gc stop") {
			t.Fatalf("team-server remediation names a client migration: %s", got)
		}
	})
}
