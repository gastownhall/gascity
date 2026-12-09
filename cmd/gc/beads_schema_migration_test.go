package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// Verbatim bd refusals (beads v1.4.0-rc.4 internal/storage/schema/schema.go
// SchemaBehindError, internal/storage/schema/migrate_consent.go, and v1.3.4
// SchemaSkewError), as gc's bd runner reports them. bd 1.3.x refuses a store
// ahead of it only on the direct and embedded paths (cmd/bd/direct_mode.go
// wraps the refusal as "failed to open database"); its proxied open never
// checks.
const (
	bd14PlainRefusal   = "schema version mismatch: database is at v66, binary expects v74; bd does not migrate a database without explicit consent — run `bd migrate schema` in that workspace to migrate, keep using a bd release that matches schema v66, or set BD_IGNORE_SCHEMA_SKEW=1 to open it anyway (queries that need what the pending migrations add still fail)"
	bd14RemoteRefusal  = "schema version mismatch: database is at v66, binary expects v74; bd does not migrate a database without explicit consent — this proxied-server workspace's database syncs with a Dolt remote, so the bare `bd migrate schema` refuses here: run `bd migrate schema --force` on ONE clone of that remote only, keep using a bd release that matches schema v66, or set BD_IGNORE_SCHEMA_SKEW=1 to open it anyway (queries that need what the pending migrations add still fail)"
	bd14GatewayRefusal = "schema version mismatch: database is at v66, binary expects v74; the gateway server owns this database's schema and bd never migrates it — ask the server administrator to upgrade the database, or keep using a bd release that matches schema v66"
	bd14ProxiedRead    = "bd count --json: exit status 1: Error: failed to open uow provider: uow: init schema: " + bd14PlainRefusal
	bd14ServerRead     = "bd count --json: exit status 1: Error: failed to open database: " + bd14PlainRefusal
	bd14EmbeddedJSON   = `exit status 1: {"error": "database schema is at v66; this bd requires v74 (8 pending migration(s)), and bd no longer migrates a database without explicit consent", "migrate_consent": {}}`
	bd14EmbeddedHuman  = "exit status 1: This database is at schema v66; this bd release uses schema v74.\nbd no longer upgrades a database automatically (see the release notes)."
	bd13CountAhead     = "bd count --json: exit status 1: Error: failed to open database: schema version mismatch: database is at v74, binary knows up to v66 (8 migrations ahead)"
	bd13ReadOnlyBehind = "bd count --json: exit status 1: Error: schema version mismatch: database is at v60, binary expects v66, and the read-only open cannot migrate it; run any bd write command in that workspace to migrate, or set BD_IGNORE_SCHEMA_SKEW=1 to read anyway (queries touching newer schema may fail)"
	bd13AheadRefusal   = `init: beads lifecycle: init city beads: bd list: exit status 1: { "error": "schema version mismatch: database is at v74, binary knows up to v66 (8 migrations ahead)", "schema_skew": {"current_version":74,"delta":8,"required_version":66}, "schema_version": 1 }`
)

func TestClassifyBDSchemaRefusal(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		ok     bool
		state  schemaState
		db     int
		bin    int
		remedy migrateRemedy
	}{
		{"plain", bd14PlainRefusal, true, schemaPending, 66, 74, remedyPlain},
		{"proxied read prefix", bd14ProxiedRead, true, schemaPending, 66, 74, remedyPlain},
		{"server read", bd14ServerRead, true, schemaPending, 66, 74, remedyPlain},
		{"remote force one clone", bd14RemoteRefusal, true, schemaPending, 66, 74, remedyForceOneClone},
		{"gateway", bd14GatewayRefusal, true, schemaPending, 66, 74, remedyGatewayAdmin},
		{"embedded consent json", bd14EmbeddedJSON, true, schemaPending, 66, 74, remedyPlain},
		{"embedded consent human", bd14EmbeddedHuman, true, schemaPending, 66, 74, remedyPlain},
		{"bd 1.3 ahead", bd13AheadRefusal, true, schemaAhead, 74, 66, ""},
		{"bd 1.3 ahead plain", "schema version mismatch: database is at v53, binary knows up to v49 (4 migrations ahead)", true, schemaAhead, 53, 49, ""},
		{"unrelated", "controller lock: lock held by another process", false, "", 0, 0, ""},
		{"empty", "", false, "", 0, 0, ""},
		{"dolt unreachable", "Error: failed to open database: Dolt server unreachable at 127.0.0.1:3307: dial tcp: connection refused", false, "", 0, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, ok := classifyBDSchemaRefusal(tt.text)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v (%+v)", ok, tt.ok, r)
			}
			if !ok {
				return
			}
			if r.State != tt.state || r.DBVersion != tt.db || r.BinaryVersion != tt.bin || r.Remedy != tt.remedy {
				t.Fatalf("refusal = %+v, want state=%s db=%d bin=%d remedy=%q", r, tt.state, tt.db, tt.bin, tt.remedy)
			}
		})
	}
}

func TestIsMigrationPendingRefusal(t *testing.T) {
	for text, want := range map[string]bool{
		bd14ProxiedRead:    true,
		bd14RemoteRefusal:  true,
		bd14EmbeddedJSON:   true,
		bd14GatewayRefusal: false, // only the gateway's administrator can migrate it
		bd13AheadRefusal:   false, // needs a newer bd, not a migration
		"lock held":        false,
	} {
		if got := isMigrationPendingRefusal(text); got != want {
			t.Errorf("isMigrationPendingRefusal(%.60q...) = %v, want %v", text, got, want)
		}
	}
}

// stubSchemaProbe pins bd's version and every scope's topology, and answers
// each scope's read from replies (keyed by scope root; absent = success).
// It returns the argv census of every bd call the probe made, and of which
// ones went through the runner with managed-Dolt recovery.
func stubSchemaProbe(t *testing.T, bdLine string, viaGC map[string]bool, replies map[string]string) *probeCensus {
	t.Helper()
	oldVersion := schemaProbeBDVersion
	schemaProbeBDVersion = func(string) (bdVersionVerdict, error) { return classifyBDVersionLine(bdLine), nil }
	t.Cleanup(func() { schemaProbeBDVersion = oldVersion })
	oldEligible := schemaMigrationScopeEligible
	schemaMigrationScopeEligible = func(string, string) bool { return true }
	t.Cleanup(func() { schemaMigrationScopeEligible = oldEligible })
	oldGC := schemaScopeOnGCManagedServer
	schemaScopeOnGCManagedServer = func(_ string, _ *config.City, root string) bool { return viaGC[root] }
	t.Cleanup(func() { schemaScopeOnGCManagedServer = oldGC })
	oldProxied := schemaScopeProxied
	schemaScopeProxied = func(string, string) bool { return false }
	t.Cleanup(func() { schemaScopeProxied = oldProxied })
	oldWarn := schemaProbeGuardWarn
	schemaProbeGuardWarn = func() bool { return false }
	t.Cleanup(func() { schemaProbeGuardWarn = oldWarn })
	oldBdServer, oldShares := schemaScopeBdServer, schemaScopeSharesCityDataDir
	schemaScopeBdServer = func(string, string) bool { return false }
	schemaScopeSharesCityDataDir = func(string, string) bool { return false }
	t.Cleanup(func() { schemaScopeBdServer, schemaScopeSharesCityDataDir = oldBdServer, oldShares })
	oldGCBD := schemaScopeGCBDBinary
	schemaScopeGCBDBinary = func(string, string) string { return "" }
	t.Cleanup(func() { schemaScopeGCBDBinary = oldGCBD })
	census := &probeCensus{}
	oldRunner := schemaProbeRunner
	schemaProbeRunner = func(_ string, _ *config.City, _ schemaProbeScope, noRecovery bool) beads.CommandRunner {
		return func(dir, name string, args ...string) ([]byte, error) {
			census.record(dir, name, args, noRecovery)
			if reply, ok := replies[dir]; ok {
				return nil, errors.New(reply)
			}
			return []byte(`{"count":3}`), nil
		}
	}
	t.Cleanup(func() { schemaProbeRunner = oldRunner })
	return census
}

type probeCensus struct {
	mu         sync.Mutex
	calls      []string
	recovering []string
}

func (c *probeCensus) record(dir, name string, args []string, noRecovery bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, dir+": "+name+" "+strings.Join(args, " "))
	if !noRecovery {
		c.recovering = append(c.recovering, dir)
	}
}

func (c *probeCensus) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.calls...)
}

// withRecovery lists the scopes read through the runner that recovers (and so
// can start) gc's managed Dolt server.
func (c *probeCensus) withRecovery() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.recovering...)
}

func twoRigCity() *config.City {
	return &config.City{Rigs: []config.Rig{
		{Name: "frontend", Path: "/srv/rigs/frontend"},
		{Name: "backend", Path: "/srv/rigs/backend"},
	}}
}

func TestProbeCitySchemaStatesListsCityAndEveryRig(t *testing.T) {
	census := stubSchemaProbe(t, "bd version 1.4.0-rc.4 (Build: release/1.4.0@7c0e969e2)", nil, map[string]string{
		"/srv/city":          bd14ProxiedRead,
		"/srv/rigs/frontend": bd14ProxiedRead,
		"/srv/rigs/backend":  "bd count --json: exit status 1: Error: failed to open uow provider: uow: init schema: " + bd14RemoteRefusal,
	})

	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	if !res.Probed || res.BDVersion != "1.4.0-rc.4" {
		t.Fatalf("probe = %+v, want probed with bd 1.4.0-rc.4", res)
	}
	if len(res.Scopes) != 3 {
		t.Fatalf("scopes = %+v, want city + 2 rigs", res.Scopes)
	}
	want := []struct {
		label  string
		remedy migrateRemedy
	}{{"city", remedyPlain}, {"frontend", remedyPlain}, {"backend", remedyForceOneClone}}
	for i, w := range want {
		s := res.Scopes[i]
		if s.Label() != w.label || s.State != schemaPending || s.DBMain != 66 || s.BinaryMain != 74 || s.Remedy != w.remedy {
			t.Errorf("scope %d = %+v, want %s pending 66->74 remedy %q", i, s, w.label, w.remedy)
		}
	}
	if got := len(res.blocking()); got != 3 {
		t.Fatalf("blocking = %d, want 3", got)
	}

	// The guidance names every scope, city and rigs, each on one line with
	// its own command (the bridge gate matches per line).
	text := migrationGuidanceText("/srv/city", res.BDVersion, res.Scopes)
	for _, want := range []string{
		"city  /srv/city   schema v66 -> v74   cd /srv/city && bd migrate schema\n",
		"rig frontend  /srv/rigs/frontend   schema v66 -> v74   cd /srv/rigs/frontend && bd migrate schema\n",
		"rig backend  /srv/rigs/backend   schema v66 -> v74   cd /srv/rigs/backend && bd migrate schema --force\n",
		"run it on ONE clone of that remote only",
		"ONE-WAY",
		"Back up",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("guidance missing %q:\n%s", want, text)
		}
	}

	// Nothing the probe ran migrates: one read per scope, and no other verb.
	calls := census.all()
	if len(calls) != 3 {
		t.Fatalf("bd calls = %q, want one read per scope", calls)
	}
	for _, c := range calls {
		if !strings.HasSuffix(c, ": bd count --json") || strings.Contains(c, "migrate") {
			t.Errorf("probe ran %q, want only `bd count --json`", c)
		}
	}
}

// A store already migrated to the bd 1.4 schema while a bd 1.3.x is on PATH
// (owner scenario D4) is detected on bd 1.3 cities too: one read per scope,
// which bd 1.3.x refuses with its "knows up to" skew error. A store bd 1.3
// can read is current; anything else it says is not a reason to refuse a
// start (a bd 1.3 behind-schema read refusal is fixed by the start's own
// writes), so only "ahead" blocks.
func TestProbeCitySchemaStatesBd13DetectsAStoreAhead(t *testing.T) {
	census := stubSchemaProbe(t, "bd version 1.3.4 (Build: release/1.3.4@1a2b3c)", nil, map[string]string{
		"/srv/city":          bd13CountAhead,
		"/srv/rigs/frontend": bd13ReadOnlyBehind,
	})
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	if !res.Probed || !res.AheadOnly || res.BDVersion != "1.3.4" {
		t.Fatalf("probe = %+v, want an ahead-only probe under bd 1.3.4", res)
	}
	var states []string
	for _, s := range res.Scopes {
		states = append(states, s.Label()+"="+string(s.State))
	}
	if got := strings.Join(states, ","); got != "city=ahead,frontend=unknown,backend=current" {
		t.Fatalf("states = %s", got)
	}
	if c := res.Scopes[0]; c.DBMain != 74 || c.BinaryMain != 66 {
		t.Fatalf("city = %+v, want v74 vs v66", c)
	}
	if b := res.blocking(); len(b) != 1 || b[0].Label() != "city" {
		t.Fatalf("blocking = %+v, want only the city (ahead)", b)
	}
	calls := census.all()
	if len(calls) != 3 {
		t.Fatalf("bd calls = %q, want one read per scope", calls)
	}
	for _, c := range calls {
		if !strings.HasSuffix(c, ": bd count --json") {
			t.Errorf("probe ran %q, want only `bd count --json`", c)
		}
	}
}

// Under bd 1.3.x a proxied store is read through its schema cursor: bd 1.3.x
// opens one without checking its schema, so a `bd count` that succeeds proves
// nothing there. gc doctor's real never-start probe reads a running city's
// proxied stores the same way, through the runner without managed-Dolt
// recovery, and its OK leaves no store unchecked. bd 1.4 reads every scope
// with `bd count`.
func TestProbeCitySchemaStatesBd13ReadsAProxiedStoreThroughItsCursor(t *testing.T) {
	proxied := map[string]bool{"/srv/city": true, "/srv/rigs/frontend": true}
	cursors := map[string]map[string]string{
		"/srv/city":          {"sql": "schema_cursor\n66\n"},
		"/srv/rigs/frontend": {"sql": "schema_cursor\n66\n"},
	}
	wantReads := "/srv/city: bd sql --json=false --csv " + schemaCursorQuery + "\n" +
		"/srv/rigs/backend: bd count --json\n" +
		"/srv/rigs/frontend: bd sql --json=false --csv " + schemaCursorQuery
	reads := func(c *probeCensus) string {
		calls := c.all()
		sort.Strings(calls)
		return strings.Join(calls, "\n")
	}
	stubSchemaProbe(t, "bd version 1.3.4 (Build: release/1.3.4@1a2b3c)", nil, nil)
	stubSchemaScopeProxied(t, proxied)
	census := stubSchemaProbeOutputs(t, cursors, nil)

	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	var states []string
	for _, s := range res.Scopes {
		states = append(states, s.Label()+"="+string(s.State))
	}
	if got := strings.Join(states, ","); got != "city=current,frontend=current,backend=current" {
		t.Fatalf("states = %s, want every store read and current", got)
	}
	if got := reads(census); got != wantReads {
		t.Fatalf("bd calls:\n%s\nwant:\n%s", got, wantReads)
	}

	// gc doctor, through its real never-start probe on a running city.
	stubSchemaProbe(t, "bd version 1.3.4 (Build: release/1.3.4@1a2b3c)", nil, nil)
	stubSchemaScopeProxied(t, proxied)
	census = stubSchemaProbeOutputs(t, cursors, nil)
	oldStopped := doctorProxiedStoreNotRunning
	doctorProxiedStoreNotRunning = func(string) bool { return false }
	t.Cleanup(func() { doctorProxiedStoreNotRunning = oldStopped })
	check := newBeadsSchemaMigrationDoctorCheck("/srv/city", twoRigCity(), nil, newDoctorStoreGate(true)).Run(&doctor.CheckContext{})
	if check.Status != doctor.StatusOK || check.Message != "bd 1.3.4: no checked beads store is ahead of it" {
		t.Fatalf("doctor = %+v, want OK with no store left unchecked", check)
	}
	if got := reads(census); got != wantReads {
		t.Fatalf("doctor read:\n%s\nwant:\n%s", got, wantReads)
	}
	if got := census.withRecovery(); len(got) != 0 {
		t.Fatalf("doctor read %q through the runner that recovers gc's managed Dolt server", got)
	}

	// bd 1.4 reads every proxied scope with bd count.
	census = stubSchemaProbe(t, "bd version 1.4.0 (x)", nil, map[string]string{"/srv/city": bd14ProxiedRead})
	stubSchemaScopeProxied(t, proxied)
	res = probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	if b := res.blocking(); len(b) != 1 || b[0].Label() != "city" || b[0].State != schemaPending {
		t.Fatalf("bd 1.4: blocking = %+v, want the proxied city pending", b)
	}
	if got := len(census.all()); got != 3 {
		t.Fatalf("bd 1.4: %d reads, want one per scope", got)
	}
}

// Outside the supported bd range (WI-1 refuses those) and with an unreadable
// bd version, the probe runs no bd at all.
func TestProbeCitySchemaStatesOutOfRangeBdRunsNoBd(t *testing.T) {
	for _, line := range []string{"bd version 1.2.2 (x)", "bd version 1.5.0 (x)", "bd version dev"} {
		census := stubSchemaProbe(t, line, nil, map[string]string{"/srv/city": bd13CountAhead})
		res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
		if res.Probed || len(res.Scopes) != 0 {
			t.Fatalf("%s: probe = %+v, want no probe", line, res)
		}
		if calls := census.all(); len(calls) != 0 {
			t.Fatalf("%s: ran %q, want no bd call", line, calls)
		}
	}
}

func TestProbeCitySchemaStatesSkippedScopeRunsNoBd(t *testing.T) {
	census := stubSchemaProbe(t, "bd version 1.4.0 (x)", nil, map[string]string{"/srv/city": bd14ProxiedRead})
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{
		skip: func(scope schemaProbeScope) (string, bool) {
			return doctor.StoreNotRunningMessage, scope.Root != "/srv/rigs/backend"
		},
	})
	var states []string
	for _, s := range res.Scopes {
		states = append(states, s.Label()+"="+string(s.State))
	}
	if got := strings.Join(states, ","); got != "city=not_checked,frontend=not_checked,backend=current" {
		t.Fatalf("states = %s", got)
	}
	if calls := census.all(); len(calls) != 1 || !strings.HasPrefix(calls[0], "/srv/rigs/backend:") {
		t.Fatalf("bd calls = %q, want only the running backend scope", calls)
	}
}

// The probe follows the city's bd, whichever bd PATH has first: a city pinned
// to bd 1.4 gets the full probe under a bd 1.3 or 1.5 on PATH, a city pinned
// to bd 1.3 gets the ahead-only probe (D4) under a bd 1.4 on PATH, and a city
// pinned outside the range runs no bd read under a supported bd on PATH.
func TestProbeCitySchemaStatesFollowsTheCityPinnedBd(t *testing.T) {
	for _, tt := range []struct {
		name          string
		pathLine      string
		pinLine       string
		wantProbed    bool
		wantAheadOnly bool
		wantVersion   string
	}{
		{name: "pinned 1.4 under PATH 1.3", pathLine: "bd version 1.3.4", pinLine: "bd version 1.4.0", wantProbed: true, wantVersion: "1.4.0"},
		{name: "pinned 1.3 under PATH 1.4", pathLine: "bd version 1.4.0", pinLine: "bd version 1.3.4", wantProbed: true, wantAheadOnly: true, wantVersion: "1.3.4"},
		{name: "pinned 1.4 under PATH 1.5", pathLine: "bd version 1.5.0", pinLine: "bd version 1.4.0", wantProbed: true, wantVersion: "1.4.0"},
		{name: "pinned 1.5 under PATH 1.4", pathLine: "bd version 1.4.0", pinLine: "bd version 1.5.0", wantVersion: "1.5.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cityPath, _ := cityWithPinnedAndPathBD(t, tt.pathLine, tt.pinLine)
			census := stubSchemaProbe(t, "", nil, nil)
			// The real read of the city's bd; stubSchemaProbe's cleanup
			// restores the variable.
			schemaProbeBDVersion = cityBDVersion

			res := probeCitySchemaStates(cityPath, &config.City{}, schemaProbeOptions{})
			if res.Probed != tt.wantProbed || res.AheadOnly != tt.wantAheadOnly || res.BDVersion != tt.wantVersion {
				t.Fatalf("probe = %+v, want probed %t (ahead-only %t) with bd %s", res, tt.wantProbed, tt.wantAheadOnly, tt.wantVersion)
			}
			if got := len(census.all()); (got != 0) != tt.wantProbed {
				t.Fatalf("probe ran %d bd reads, want reads only when probed (%t)", got, tt.wantProbed)
			}
		})
	}
}

// D4 under a pin: a city pinned to bd 1.3.4 whose store bd 1.4 migrated, with
// bd 1.4 first on PATH. The probe judges the city's bd, finds the store ahead
// of it, and the guidance names that bd, not the one on PATH.
func TestProbeCitySchemaStatesFindsAStoreAheadOfThePinnedBd13(t *testing.T) {
	cityPath, _ := cityWithPinnedAndPathBD(t, "bd version 1.4.0", "bd version 1.3.4")
	stubSchemaProbe(t, "", nil, map[string]string{cityPath: bd13CountAhead})
	schemaProbeBDVersion = cityBDVersion

	res := probeCitySchemaStates(cityPath, &config.City{}, schemaProbeOptions{})
	if !res.AheadOnly || len(res.Scopes) != 1 || res.Scopes[0].State != schemaAhead {
		t.Fatalf("probe = %+v, want the city's store ahead of the pinned bd 1.3.4", res)
	}
	text := migrationGuidanceText(cityPath, res.BDVersion, res.Scopes)
	if !strings.Contains(text, "schema v74, bd 1.3.4 knows up to v66") || strings.Contains(text, "1.4.0") {
		t.Fatalf("guidance must name the pinned bd 1.3.4, not the bd 1.4.0 on PATH:\n%s", text)
	}
}

// A city pinned to bd 1.4 under a PATH bd 1.3: the probe judges the pin, so
// the command it prints must run the pin too. A bare `bd migrate schema` in
// the operator's shell runs the PATH bd 1.3, which finds nothing to migrate
// and exits 0, and the next gc start refuses again.
func TestMigrationGuidanceRunsTheCityPinnedBd(t *testing.T) {
	cityPath, pin := cityWithPinnedAndPathBD(t, "bd version 1.3.4", "bd version 1.4.0")
	stubSchemaProbe(t, "", nil, map[string]string{cityPath: bd14ProxiedRead})
	schemaProbeBDVersion = cityBDVersion

	res := probeCitySchemaStates(cityPath, &config.City{}, schemaProbeOptions{})
	if len(res.blocking()) != 1 {
		t.Fatalf("probe = %+v, want the city's store pending", res)
	}
	want := "cd " + shellQuoteIfNeeded(cityPath) + " && " + shellQuoteIfNeeded(pin) + " migrate schema"
	if text := migrationGuidanceText(cityPath, res.BDVersion, res.Scopes); !strings.Contains(text, want) {
		t.Fatalf("gc start guidance must run the pinned bd (%q):\n%s", want, text)
	}
	if rep := beadsSchemaMigrationReport(cityPath, res); len(rep.Scopes) != 1 || rep.Scopes[0].Command != want {
		t.Fatalf("doctor's command = %+v, want %q", rep.Scopes, want)
	}
}

func TestProbeCitySchemaStatesUnknownAndCurrent(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.4.0 (x)", nil, map[string]string{
		"/srv/rigs/frontend": "bd count --json: exit status 1: Error: failed to open database: Dolt server unreachable",
	})
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	if res.Scopes[0].State != schemaCurrent || res.Scopes[1].State != schemaUnknown || res.Scopes[2].State != schemaCurrent {
		t.Fatalf("scopes = %+v", res.Scopes)
	}
	if len(res.blocking()) != 0 {
		t.Fatal("an unreadable scope must not block a start")
	}
	if got := migrationGuidanceText("/srv/city", res.BDVersion, res.Scopes); got != "" {
		t.Fatalf("guidance = %q, want none", got)
	}
}

func TestMigrationCommandForEachTopology(t *testing.T) {
	tests := []struct {
		name string
		s    scopeSchemaState
		want string
	}{
		{"proxied city", scopeSchemaState{Kind: "city", Root: "/c", CityPath: "/c"}, "cd /c && bd migrate schema"},
		{"proxied rig", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c"}, "cd /r/fe && bd migrate schema"},
		{"proxied rig with remote", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", Remedy: remedyForceOneClone}, "cd /r/fe && bd migrate schema --force"},
		{"direct city", scopeSchemaState{Kind: "city", Root: "/c", CityPath: "/c", ViaGC: true}, "cd /c && gc bd migrate schema"},
		{"direct rig", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", ViaGC: true}, "cd /c && gc bd --rig fe migrate schema"},
		{"direct rig with remote", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", ViaGC: true, Remedy: remedyForceOneClone}, "cd /c && gc bd --rig fe migrate schema --force"},
		{"path with a space", scopeSchemaState{Kind: "city", Root: "/my city", CityPath: "/my city"}, "cd '/my city' && bd migrate schema"},
		{"gateway", scopeSchemaState{Kind: "city", Root: "/c", Remedy: remedyGatewayAdmin}, "ask the gateway server's administrator to upgrade the database"},
		// The operator's shell does not apply workspace.env: a pinned city's
		// plain-bd commands name the pin. A `gc bd` row names no bd when gc's
		// resolver runs the pin for the scope
		// (TestSchemaGuidanceGCBDRigRowRunsTheCitysPinnedBd), and puts the
		// pin's directory first on PATH when it runs another bd
		// (TestSchemaGuidanceGCBDRowRunsThePinForABdServedRig).
		{"proxied city, pinned bd", scopeSchemaState{Kind: "city", Root: "/c", CityPath: "/c", BDExe: "/opt/bd/bd"}, "cd /c && /opt/bd/bd migrate schema"},
		{"proxied rig with remote, pinned bd on a spaced path", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", Remedy: remedyForceOneClone, BDExe: "/opt/my bd/bd"}, "cd /r/fe && '/opt/my bd/bd' migrate schema --force"},
		{"direct city, pinned bd: gc bd runs the pin", scopeSchemaState{Kind: "city", Root: "/c", CityPath: "/c", ViaGC: true, BDExe: "/opt/bd/bd", GCBDBinary: "/opt/bd/bd"}, "cd /c && gc bd migrate schema"},
		{"direct rig, pinned bd: gc bd runs the pin", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", ViaGC: true, BDExe: "/opt/bd/bd", GCBDBinary: "/opt/bd/bd"}, "cd /c && gc bd --rig fe migrate schema"},
		{"direct rig, gc bd runs another bd", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", ViaGC: true, BDExe: "/opt/bd-1.4/bd", GCBDBinary: "/usr/bin/bd"}, `cd /c && PATH=/opt/bd-1.4:"$PATH" gc bd --rig fe migrate schema`},
		{"direct rig with remote, gc bd runs another bd", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", ViaGC: true, Remedy: remedyForceOneClone, BDExe: "/opt/bd-1.4/bd", GCBDBinary: "/usr/bin/bd"}, `cd /c && PATH=/opt/bd-1.4:"$PATH" gc bd --rig fe migrate schema --force`},
		{"direct rig, gc bd unresolved", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", ViaGC: true, BDExe: "/opt/bd-1.4/bd"}, `cd /c && PATH=/opt/bd-1.4:"$PATH" gc bd --rig fe migrate schema`},
		{"direct rig, gc bd runs another bd, pin dir with a space", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", ViaGC: true, BDExe: "/opt/my bd/bd", GCBDBinary: "/usr/bin/bd"}, `cd /c && PATH='/opt/my bd':"$PATH" gc bd --rig fe migrate schema`},
		// PATH can select only an executable named bd; gcBDPinNote says what
		// to do instead.
		{"direct rig, gc bd runs another bd, pin not named bd", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", ViaGC: true, BDExe: "/opt/bd-1.4.0", GCBDBinary: "/usr/bin/bd"}, "cd /c && gc bd --rig fe migrate schema"},
		{"direct rig, bd from PATH", scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", ViaGC: true, GCBDBinary: "/usr/bin/bd"}, "cd /c && gc bd --rig fe migrate schema"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := migrationCommandFor(tt.s); got != tt.want {
				t.Fatalf("migrationCommandFor = %q, want %q", got, tt.want)
			}
		})
	}
}

// gcBDRowPins are the two ways a city pins its bd in [workspace.env].
var gcBDRowPins = []struct {
	name string
	pin  func(pinDir string) string // the city's [workspace.env] pin line
}{
	{"workspace.env BD_BIN", func(pinDir string) string {
		return "BD_BIN = " + strconv.Quote(filepath.Join(pinDir, "bd"))
	}},
	{"workspace.env PATH", func(pinDir string) string {
		return "PATH = " + strconv.Quote(pinDir+string(os.PathListSeparator)+"$PATH")
	}},
}

// newPinnedGCBDRowCity stages a city that pins its bd (pinLine) with one rig,
// backend, whose .beads holds rigBeads (file name to content). The bd on PATH
// prints gcBdAmbientProbeIdentity; the pin prints "pinned-bd" and its
// arguments.
func newPinnedGCBDRowCity(t *testing.T, pinLine func(pinDir string) string, rigBeads map[string]string) (cityDir, pin, rigDir string, cfg *config.City) {
	t.Helper()
	cityDir = newGcBdBinaryProbeCity(t)
	pinDir := t.TempDir()
	pin = filepath.Join(pinDir, "bd")
	writeExecutable(t, pin, "#!/bin/sh\necho pinned-bd \"$@\"\n")
	rigDir = filepath.Join(cityDir, "rigs", "backend")
	files := map[string]string{
		filepath.Join(cityDir, "city.toml"): "[workspace.env]\n" + pinLine(pinDir) +
			"\n\n[[rigs]]\nname = \"backend\"\nprefix = \"be\"\n",
		filepath.Join(cityDir, ".gc", "site.toml"): "workspace_name = \"demo\"\n\n[[rig]]\nname = \"backend\"\npath = " +
			strconv.Quote(rigDir) + "\n",
	}
	for name, body := range rigBeads {
		files[filepath.Join(rigDir, ".beads", name)] = body
	}
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := loadCityConfig(cityDir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return cityDir, pin, rigDir, cfg
}

// pendingGCBDRigState is the probe's state for the backend rig, pending: its
// topology from newSchemaProbeScope and the city's pinned bd from
// pinnedCityBDExecutable. The rig must be on gc's managed Dolt server, where
// the guidance prints a `gc bd --rig` row.
func pendingGCBDRigState(t *testing.T, cityDir string, cfg *config.City, rigDir string) scopeSchemaState {
	t.Helper()
	scope := newSchemaProbeScope(cityDir, cfg, "rig", "backend", rigDir)
	if !scope.ViaGC {
		t.Fatal("the rig must be on gc's managed Dolt server, where the guidance prints a `gc bd --rig` row")
	}
	st := scope.state(cityDir, pinnedCityBDExecutable(cityDir))
	st.State = schemaPending
	return st
}

// runGCBDRowThroughDoBd runs a printed `cd <city> && [PATH=<dir>:"$PATH"] gc bd
// ...` row as the operator's shell does: the PATH prefix, if any, goes into
// gc's environment, and doBd runs the `gc bd` arguments. It returns what the
// bd that ran printed.
func runGCBDRowThroughDoBd(t *testing.T, cityDir, row string) string {
	t.Helper()
	rest, ok := strings.CutPrefix(row, "cd "+shellQuoteIfNeeded(cityDir)+" && ")
	if !ok {
		t.Fatalf("row = %q, want a command run from the city", row)
	}
	if prefixed, ok := strings.CutPrefix(rest, "PATH="); ok {
		dir, cmd, ok := strings.Cut(prefixed, `:"$PATH" `)
		if !ok {
			t.Fatalf("row = %q: unparsed PATH prefix", row)
		}
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		rest = cmd
	}
	args, ok := strings.CutPrefix(rest, "gc bd ")
	if !ok {
		t.Fatalf("row = %q, want a `gc bd` command", row)
	}
	var stdout, stderr bytes.Buffer
	if code := doBd(strings.Fields(args), &stdout, &stderr); code != 0 {
		t.Fatalf("%s: exit %d, stderr: %s", row, code, &stderr)
	}
	return strings.TrimSpace(stdout.String())
}

// The guidance's row for a pending rig on gc's managed Dolt server is
// `gc bd --rig <name> migrate schema`, run from the city. It must run the bd
// the probe judged for the rig (scopeSchemaState.BDExe): in a city that pins
// its bd, the pin. A bd 1.3.x on PATH has nothing to migrate, so gc start
// would refuse again with the same row. The rig is in the canonical form gc
// writes for every rig on its managed Dolt server (metadata naming the dolt
// backend, config inheriting the city's endpoint), where gc's resolver runs
// the pin, so the row names no bd. It runs through doBd as the operator runs
// it, with another bd on PATH.
func TestSchemaGuidanceGCBDRigRowRunsTheCitysPinnedBd(t *testing.T) {
	for _, tt := range gcBDRowPins {
		t.Run(tt.name, func(t *testing.T) {
			// ensureCanonicalScopeMetadata and inheritedRigDoltConfigState's
			// form for a rig on gc's managed Dolt server.
			cityDir, pin, rigDir, cfg := newPinnedGCBDRowCity(t, tt.pin, map[string]string{
				"metadata.json": `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"be"}`,
				"config.yaml":   "issue_prefix: be\ngc.endpoint_origin: inherited_city\ngc.endpoint_status: verified\ndolt.auto-start: false\n",
			})
			s := pendingGCBDRigState(t, cityDir, cfg, rigDir)
			if s.BDExe != pin || s.GCBDBinary != pin {
				t.Fatalf("the probe judged %q for the rig and recorded that `gc bd` runs %q, want the city's pin %q for both", s.BDExe, s.GCBDBinary, pin)
			}
			row := migrationCommandFor(s)
			if want := "cd " + shellQuoteIfNeeded(cityDir) + " && gc bd --rig backend migrate schema"; row != want {
				t.Fatalf("row = %q, want %q", row, want)
			}
			if got := runGCBDRowThroughDoBd(t, cityDir, row); got != "pinned-bd migrate schema" {
				t.Fatalf("%s ran %q, want the city's pinned bd running `migrate schema`, not the bd on PATH", row, got)
			}
			if text := migrationGuidanceText(cityDir, "1.4.0", []scopeSchemaState{s}); strings.Contains(text, "not the city's pin") {
				t.Fatalf("the row runs the pin, so the guidance must not say otherwise:\n%s", text)
			}
		})
	}
}

// A bd-served rig the provider owns keeps the files bd wrote (`bd init
// --server`): metadata naming the dolt backend in server mode, a config with
// no gc.endpoint_origin, and bd's own .beads/dolt-server-config.yaml. gc never
// canonicalizes such a rig, so gc's resolver keeps `gc bd --rig` on the bd
// from PATH there. In a city that pins its bd the guidance's row must still
// run the pin, the bd gc checked the store with: it puts the pin's directory
// first on PATH, and a note names the bd `gc bd` would run otherwise. The row
// runs through doBd as the operator runs it, with another bd on PATH.
func TestSchemaGuidanceGCBDRowRunsThePinForABdServedRig(t *testing.T) {
	for _, tt := range gcBDRowPins {
		t.Run(tt.name, func(t *testing.T) {
			cityDir, pin, rigDir, cfg := newPinnedGCBDRowCity(t, tt.pin, map[string]string{
				"metadata.json":           `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_database":"be"}`,
				"config.yaml":             "issue-prefix: be\n",
				"dolt-server-config.yaml": "listener:\n  host: 127.0.0.1\n  port: 3307\n",
			})
			s := pendingGCBDRigState(t, cityDir, cfg, rigDir)
			if !s.BdServer {
				t.Fatal("the rig must be bd-served")
			}
			if s.BDExe != pin {
				t.Fatalf("the probe judged %q for the rig, want the city's pin %q", s.BDExe, pin)
			}
			if s.GCBDBinary == "" || samePath(s.GCBDBinary, pin) {
				t.Fatalf("recorded that `gc bd` runs %q in the rig, want the bd on PATH, which gc's resolver keeps this rig on", s.GCBDBinary)
			}
			bare := "cd " + shellQuoteIfNeeded(cityDir) + " && gc bd --rig backend migrate schema"
			if got := runGCBDRowThroughDoBd(t, cityDir, bare); got != gcBdAmbientProbeIdentity {
				t.Fatalf("%s ran %q, want the bd on PATH: the row this guidance printed before ran the wrong bd", bare, got)
			}
			row := migrationCommandFor(s)
			if want := "cd " + shellQuoteIfNeeded(cityDir) + " && PATH=" + shellQuoteIfNeeded(filepath.Dir(pin)) + `:"$PATH" gc bd --rig backend migrate schema`; row != want {
				t.Fatalf("row = %q, want %q", row, want)
			}
			if got := runGCBDRowThroughDoBd(t, cityDir, row); got != "pinned-bd migrate schema" {
				t.Fatalf("%s ran %q, want the city's pinned bd running `migrate schema`, not the bd on PATH", row, got)
			}
			text := migrationGuidanceText(cityDir, "1.4.0", []scopeSchemaState{s})
			if note := "(`gc bd` runs " + s.GCBDBinary + " for this store, not the city's pin; the PATH prefix shown makes it run " + pin + ")"; !strings.Contains(text, note) {
				t.Fatalf("guidance missing %q:\n%s", note, text)
			}
		})
	}
}

// PATH can select only an executable named bd, in a directory a PATH entry can
// name. For any other pin the row keeps the `gc bd` form and the note says how
// to run it with the pin; a bd gc could not resolve is named as such.
func TestSchemaGuidanceGCBDPinNote(t *testing.T) {
	rig := func(pin, gcBD string) scopeSchemaState {
		return scopeSchemaState{Kind: "rig", Name: "fe", Root: "/r/fe", CityPath: "/c", State: schemaPending, DBMain: 66, BinaryMain: 74, Remedy: remedyPlain, ViaGC: true, BdServer: true, BDExe: pin, GCBDBinary: gcBD}
	}
	for _, tt := range []struct {
		name     string
		s        scopeSchemaState
		wantNote string // "" = no note
	}{
		{"gc bd runs the pin", rig("/opt/bd-1.4/bd", "/opt/bd-1.4/bd"), ""},
		{"bd from PATH", rig("", "/usr/bin/bd"), ""},
		{
			"gc bd runs another bd", rig("/opt/bd-1.4/bd", "/usr/bin/bd"),
			"(`gc bd` runs /usr/bin/bd for this store, not the city's pin; the PATH prefix shown makes it run /opt/bd-1.4/bd)",
		},
		{
			"gc bd unresolved", rig("/opt/bd-1.4/bd", ""),
			"(gc could not resolve the bd `gc bd` runs for this store; the PATH prefix shown makes it run /opt/bd-1.4/bd)",
		},
		{
			"pin not named bd", rig("/opt/bd-1.4.0", "/usr/bin/bd"),
			"(`gc bd` runs /usr/bin/bd for this store, not the city's pin: run it with a link named bd to /opt/bd-1.4.0 in a directory first on PATH)",
		},
		{
			"pin in a directory PATH cannot name", rig("/opt/bd"+string(os.PathListSeparator)+"1.4/bd", "/usr/bin/bd"),
			"(`gc bd` runs /usr/bin/bd for this store, not the city's pin: run it with a link named bd to /opt/bd" + string(os.PathListSeparator) + "1.4/bd in a directory first on PATH)",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := migrationGuidanceText("/c", "1.4.0", []scopeSchemaState{tt.s})
			if tt.wantNote == "" {
				if strings.Contains(text, "not the city's pin") || strings.Contains(text, "could not resolve") {
					t.Fatalf("unexpected pin note:\n%s", text)
				}
				return
			}
			if !strings.Contains(text, "\n      "+tt.wantNote+"\n") {
				t.Fatalf("guidance missing note %q:\n%s", tt.wantNote, text)
			}
			if strings.Contains(tt.wantNote, "link named bd") && strings.Contains(migrationCommandFor(tt.s), "PATH=") {
				t.Fatalf("row %q: PATH cannot select this pin", migrationCommandFor(tt.s))
			}
		})
	}
}

// wantMigrationGuidanceGolden is the operator text for a proxied city with
// one rig and a direct (gc-managed Dolt) rig. The CHANGELOG and the bridge
// gate quote it.
const wantMigrationGuidanceGolden = `gc: bd 1.4.0 is installed, and these beads stores still use the bd 1.3 schema.
bd 1.4 refuses every read and write on them until each one is migrated:

  city  /srv/city   schema v66 -> v74   cd /srv/city && bd migrate schema
  rig frontend  /srv/rigs/frontend   schema v66 -> v74   cd /srv/rigs/frontend && bd migrate schema
  rig backend  /srv/rigs/backend   schema v66 -> v74   cd /srv/city && gc bd --rig backend migrate schema
      (gc-managed Dolt server: ` + "`gc bd`" + ` starts it for the migration; a plain bd cannot reach it)

The migration is ONE-WAY. Never use bd 1.3.x, or a Gas City release before 1.5.2,
on a migrated store: going back means restoring the backup from step 2. Gas City
1.5.2 supports migrated stores (it uses the bd CLI for them).

  1. gc stop /srv/city
     If a supervisor manages the city, also run ` + "`gc supervisor stop`" + ` (it stops every city it manages).
  2. Back up every store listed while the city is stopped (a cold copy, outside .beads/):
       BACKUP="$HOME/gc-beads-backup-$(date +%Y%m%d-%H%M%S)" && mkdir -p "$BACKUP"
       cp -a /srv/city/.beads/dolt "$BACKUP/city-dolt"
       cp -a /srv/rigs/frontend/.beads/dolt "$BACKUP/rig-frontend-dolt"
       cp -a /srv/rigs/backend/.beads/dolt "$BACKUP/rig-backend-dolt"
  3. Run each store's command shown above. Do not set BD_IGNORE_SCHEMA_SKEW or
     BD_ALLOW_MIGRATE, and migrate every store listed before starting the city.
  4. gc start /srv/city

To stay on bd 1.3.x instead: do not run bd 1.4, or gc start with bd 1.4
installed, against this city at all. bd 1.3.x may refuse a store that any bd
1.4.x has opened, this check included. If that has happened, restore each store
from a backup taken before bd 1.4 first ran, in this order. Stop first, while
bd 1.4 is still installed: until ` + "`gc stop`" + `, a running city or the supervisor's
re-check (at once when the bd binary changes) reopens the stores, and a bd 1.3
cannot replace a proxy that bd 1.4 started (it times out after 15s).

  1. gc stop /srv/city
     If a supervisor manages the city, also run ` + "`gc supervisor stop`" + ` (it stops every city it manages).
  2. Install bd 1.3.4.
  3. Restore every store listed from that backup.
  4. gc start /srv/city
`

func TestRenderMigrationGuidanceGolden(t *testing.T) {
	pending := func(kind, name, root string, viaGC bool) scopeSchemaState {
		return scopeSchemaState{Kind: kind, Name: name, Root: root, CityPath: "/srv/city", State: schemaPending, DBMain: 66, BinaryMain: 74, Remedy: remedyPlain, ViaGC: viaGC}
	}
	scopes := []scopeSchemaState{
		pending("city", "", "/srv/city", false),
		pending("rig", "frontend", "/srv/rigs/frontend", false),
		pending("rig", "backend", "/srv/rigs/backend", true),
		{Kind: "rig", Name: "docs", Root: "/srv/rigs/docs", State: schemaCurrent},
	}
	if got := migrationGuidanceText("/srv/city", "1.4.0", scopes); got != wantMigrationGuidanceGolden {
		t.Fatalf("guidance mismatch.\n--- got ---\n%s\n--- want ---\n%s", got, wantMigrationGuidanceGolden)
	}
}

// wantPinnedMigrationGuidanceGolden is the operator text for a city that
// pins bd 1.4 (workspace.env BD_BIN /opt/bd-1.4/bd): a proxied city, a
// proxied rig that syncs with a Dolt remote and a bd-served rig on gc's
// managed Dolt server. Every plain-bd command runs the pin, since the
// operator's shell can find another bd (a bd 1.3.x has nothing to migrate).
// gc's resolver keeps `gc bd` for the bd-served rig, which the provider owns,
// on the bd from PATH (/usr/bin/bd), so its row puts the pin's directory first
// on PATH and says why (TestSchemaGuidanceGCBDRowRunsThePinForABdServedRig).
const wantPinnedMigrationGuidanceGolden = `gc: this city's pinned bd, /opt/bd-1.4/bd, is bd 1.4.0, and these beads stores still use the bd 1.3 schema.
bd 1.4 refuses every read and write on them until each one is migrated:

  city  /srv/city   schema v66 -> v74   cd /srv/city && /opt/bd-1.4/bd migrate schema
  rig frontend  /srv/rigs/frontend   schema v66 -> v74   cd /srv/rigs/frontend && /opt/bd-1.4/bd migrate schema --force
      (this database syncs with a Dolt remote: run it on ONE clone of that remote only)
  rig backend  /srv/rigs/backend   schema v66 -> v74   cd /srv/city && PATH=/opt/bd-1.4:"$PATH" gc bd --rig backend migrate schema
      (bd runs this store's Dolt server; the ` + "`gc bd`" + ` command shown migrates it)
      (` + "`gc bd`" + ` runs /usr/bin/bd for this store, not the city's pin; the PATH prefix shown makes it run /opt/bd-1.4/bd)

The migration is ONE-WAY. Never use bd 1.3.x, or a Gas City release before 1.5.2,
on a migrated store: going back means restoring the backup from step 2. Gas City
1.5.2 supports migrated stores (it uses the bd CLI for them).

  1. gc stop /srv/city
     If a supervisor manages the city, also run ` + "`gc supervisor stop`" + ` (it stops every city it manages).
     ` + "`gc stop`" + ` can leave running the Dolt server bd runs for each of these stores; stop it
     ("dolt server is not running" from bd means it is already stopped):
       cd /srv/rigs/backend && /opt/bd-1.4/bd dolt stop
     Make sure no dolt sql-server is still running for these stores before copying.
  2. Back up every store listed while the city is stopped (a cold copy, outside .beads/):
       BACKUP="$HOME/gc-beads-backup-$(date +%Y%m%d-%H%M%S)" && mkdir -p "$BACKUP"
       cp -a /srv/city/.beads/dolt "$BACKUP/city-dolt"
       cp -a /srv/rigs/frontend/.beads/dolt "$BACKUP/rig-frontend-dolt"
       cp -a /srv/rigs/backend/.beads/dolt "$BACKUP/rig-backend-dolt"
  3. Run each store's command shown above. Do not set BD_IGNORE_SCHEMA_SKEW or
     BD_ALLOW_MIGRATE, and migrate every store listed before starting the city.
  4. gc start /srv/city

To stay on bd 1.3.x instead: do not run bd 1.4, or gc start with bd 1.4
installed, against this city at all. bd 1.3.x may refuse a store that any bd
1.4.x has opened, this check included. If that has happened, restore each store
from a backup taken before bd 1.4 first ran, in this order. Stop first, while
bd 1.4 is still installed: until ` + "`gc stop`" + `, a running city or the supervisor's
re-check (at once when the bd binary changes) reopens the stores, and a bd 1.3
cannot replace a proxy that bd 1.4 started (it times out after 15s).

  1. gc stop /srv/city
     If a supervisor manages the city, also run ` + "`gc supervisor stop`" + ` (it stops every city it manages).
     ` + "`gc stop`" + ` can leave running the Dolt server bd runs for each of these stores; stop it
     ("dolt server is not running" from bd means it is already stopped):
       cd /srv/rigs/backend && /opt/bd-1.4/bd dolt stop
     Make sure no dolt sql-server is still running for these stores before restoring.
  2. Point the city's bd pin at bd 1.3.4.
  3. Restore every store listed from that backup.
  4. gc start /srv/city
`

func TestRenderMigrationGuidancePinnedBdGolden(t *testing.T) {
	const pin = "/opt/bd-1.4/bd"
	pending := func(kind, name, root string) scopeSchemaState {
		return scopeSchemaState{Kind: kind, Name: name, Root: root, CityPath: "/srv/city", State: schemaPending, DBMain: 66, BinaryMain: 74, Remedy: remedyPlain, BDExe: pin}
	}
	frontend := pending("rig", "frontend", "/srv/rigs/frontend")
	frontend.Remedy = remedyForceOneClone
	backend := pending("rig", "backend", "/srv/rigs/backend")
	backend.ViaGC, backend.BdServer, backend.GCBDBinary = true, true, "/usr/bin/bd"
	scopes := []scopeSchemaState{pending("city", "", "/srv/city"), frontend, backend}
	if got := migrationGuidanceText("/srv/city", "1.4.0", scopes); got != wantPinnedMigrationGuidanceGolden {
		t.Fatalf("guidance mismatch.\n--- got ---\n%s\n--- want ---\n%s", got, wantPinnedMigrationGuidanceGolden)
	}
	// A pin the shell would split is quoted in every command it starts.
	for i := range scopes {
		scopes[i].BDExe = "/opt/my bd/bd"
	}
	text := migrationGuidanceText("/srv/city", "1.4.0", scopes)
	for _, want := range []string{
		"cd /srv/city && '/opt/my bd/bd' migrate schema",
		`cd /srv/city && PATH='/opt/my bd':"$PATH" gc bd --rig backend migrate schema`,
		"cd /srv/rigs/backend && '/opt/my bd/bd' dolt stop",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("guidance missing %q:\n%s", want, text)
		}
	}
	if _, wayBack, _ := strings.Cut(text, "To stay on bd 1.3.x instead:"); !strings.Contains(wayBack, "cd /srv/rigs/backend && '/opt/my bd/bd' dolt stop") {
		t.Fatalf("the way back to bd 1.3.x does not stop the bd-served store with the quoted pin:\n%s", text)
	}
}

// The way back to bd 1.3.x is a procedure whose order is load-bearing: the
// city stops, with the Dolt server bd runs for a bd-served store, while bd 1.4
// is still installed; then bd, or the city's pin, moves to bd 1.3.4; then the
// stores are restored; then the city starts. A bd swap before the stop makes
// the supervisor re-check the city at once (a changed bd binary clears its
// backoff), and that re-check reopens the stores the operator is restoring. A
// city that pins its bd moves its pin: a bd 1.3.4 on PATH would change nothing.
func TestStayOnBD13WayBackStopsTheCityBeforeTheSwapAndTheRestore(t *testing.T) {
	for _, tt := range []struct {
		name, pin, bd, swap, notSwap string
	}{
		{"bd on PATH", "", "bd", "  2. Install bd 1.3.4.\n", "pin"},
		{"the city's pinned bd", "/opt/bd-1.4/bd", "/opt/bd-1.4/bd", "  2. Point the city's bd pin at bd 1.3.4.\n", "Install bd 1.3.4"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			city := scopeSchemaState{Kind: "city", Root: "/srv/city", CityPath: "/srv/city", State: schemaPending, DBMain: 66, BinaryMain: 74, Remedy: remedyPlain, BDExe: tt.pin}
			served := city
			served.Kind, served.Name, served.Root = "rig", "backend", "/srv/rigs/backend"
			served.ViaGC, served.BdServer, served.GCBDBinary = true, true, tt.pin
			text := migrationGuidanceText("/srv/city", "1.4.0", []scopeSchemaState{city, served})
			_, wayBack, ok := strings.Cut(text, "To stay on bd 1.3.x instead:")
			if !ok {
				t.Fatalf("the guidance has no way back to bd 1.3.x:\n%s", text)
			}
			at := 0
			for _, step := range []string{
				"  1. gc stop /srv/city\n",
				"also run `gc supervisor stop`",
				"       cd /srv/rigs/backend && " + tt.bd + " dolt stop\n",
				"no dolt sql-server is still running for these stores before restoring.\n",
				tt.swap,
				"  3. Restore every store listed from that backup.\n",
				"  4. gc start /srv/city\n",
			} {
				i := strings.Index(wayBack[at:], step)
				if i < 0 {
					t.Fatalf("the way back to bd 1.3.x is missing %q, or has it out of order (after byte %d):\n%s", step, at, wayBack)
				}
				at += i + len(step)
			}
			if strings.Contains(wayBack, tt.notSwap) {
				t.Fatalf("the way back to bd 1.3.x says %q:\n%s", tt.notSwap, wayBack)
			}
		})
	}
}

func TestRenderMigrationGuidanceAhead(t *testing.T) {
	text := migrationGuidanceText("/srv/city", "1.3.4", aheadCityProbe("/srv/city").Scopes)
	for _, want := range []string{
		"city  /srv/city   schema v74, bd 1.3.4 knows up to v66",
		"rig gaterig  /srv/gaterig   schema v74, bd 1.3.4 knows up to v66",
		storeAheadRemedy,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("guidance missing %q:\n%s", want, text)
		}
	}
	if storeAheadRemedy != "store needs bd >= 1.4; install bd 1.4.x (and Dolt >= 2.6.0) — gc 1.5.2 supports migrated stores" {
		t.Fatalf("storeAheadRemedy = %q: the release notes and the bridge gate quote it", storeAheadRemedy)
	}
	if strings.Contains(text, "migrate schema") {
		t.Fatalf("ahead guidance must not tell the operator to migrate:\n%s", text)
	}
}

func aheadCityProbe(cityPath string) schemaProbeResult {
	return schemaProbeResult{BDVersion: "1.3.4", Probed: true, AheadOnly: true, Scopes: []scopeSchemaState{
		{Kind: "city", Root: cityPath, CityPath: cityPath, State: schemaAhead, DBMain: 74, BinaryMain: 66},
		{Kind: "rig", Name: "gaterig", Root: "/srv/gaterig", CityPath: cityPath, State: schemaAhead, DBMain: 74, BinaryMain: 66},
		{Kind: "rig", Name: "docs", Root: "/srv/docs", CityPath: cityPath, State: schemaCurrent},
	}}
}

// D4: gc start refuses a city whose stores are ahead of the bd on PATH, with
// guidance naming each ahead scope, before the city is registered.
func TestRefuseStartForStoreAhead(t *testing.T) {
	stubStartSchemaProbe(t, aheadCityProbe("/srv/city"))
	var stderr bytes.Buffer
	if !refuseStartForPendingMigration("/srv/city", &stderr, false) {
		t.Fatal("a store ahead of bd must refuse the start")
	}
	text := stderr.String()
	for _, want := range []string{
		"city  /srv/city   schema v74",
		"rig gaterig  /srv/gaterig   schema v74",
		storeAheadRemedy,
		"gc start: refusing to start",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "docs") {
		t.Fatalf("a current scope must not be listed:\n%s", text)
	}
}

func TestDoStartRefusesStoreAheadBeforeSupervisorRegistration(t *testing.T) {
	clearInheritedBeadsEnv(t)
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_DOLT", "")
	stubInitDependencyChecks(t)
	stubInitDoltAuthorIdentity(t, map[string]string{"user.name": "Gate", "user.email": "gate@example.com"})
	cityPath := writeBootstrappedManagedBdCity(t)
	stubStartSchemaProbe(t, aheadCityProbe(cityPath))

	calledRegister := false
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		calledRegister = true
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	if code := doStart([]string{cityPath}, false, &stdout, &stderr); code != 1 {
		t.Fatalf("doStart code = %d, want 1; stderr=%q", code, stderr.String())
	}
	if calledRegister {
		t.Fatal("a city with a store ahead of bd must not be registered with the supervisor")
	}
	if !strings.Contains(stderr.String(), storeAheadRemedy) || !strings.Contains(stderr.String(), "rig gaterig") {
		t.Fatalf("stderr missing the per-scope ahead guidance:\n%s", stderr.String())
	}
}

func TestBeadsSchemaMigrationDoctorReportAhead(t *testing.T) {
	rep := beadsSchemaMigrationReport("/srv/city", aheadCityProbe("/srv/city"))
	if !rep.AheadOnly {
		t.Fatalf("report must carry the ahead-only probe: %+v", rep)
	}
	res := doctor.NewBeadsSchemaMigrationCheck(func() (doctor.BeadsSchemaMigrationReport, error) { return rep, nil }).Run(&doctor.CheckContext{})
	if res.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error: %+v", res.Status, res)
	}
	if !strings.Contains(res.Message, "city, rig gaterig") || !strings.Contains(res.Message, "needs bd >= 1.4") {
		t.Fatalf("message must name every ahead scope: %q", res.Message)
	}
	if !strings.Contains(res.FixHint, storeAheadRemedy) {
		t.Fatalf("fix hint = %q, want the ahead remedy", res.FixHint)
	}
}

func stubStartSchemaProbe(t *testing.T, res schemaProbeResult) *int {
	t.Helper()
	calls := 0
	old := startSchemaProbe
	startSchemaProbe = func(string, bool) schemaProbeResult {
		calls++
		return res
	}
	t.Cleanup(func() { startSchemaProbe = old })
	return &calls
}

func pendingCityProbe(cityPath string) schemaProbeResult {
	return schemaProbeResult{BDVersion: "1.4.0-rc.4", Probed: true, Scopes: []scopeSchemaState{
		{Kind: "city", Root: cityPath, CityPath: cityPath, State: schemaPending, DBMain: 66, BinaryMain: 74, Remedy: remedyPlain},
		{Kind: "rig", Name: "gaterig", Root: "/srv/gaterig", CityPath: cityPath, State: schemaPending, DBMain: 66, BinaryMain: 74, Remedy: remedyPlain},
	}}
}

func TestRefuseStartForPendingMigration(t *testing.T) {
	stubStartSchemaProbe(t, pendingCityProbe("/srv/city"))
	var stderr bytes.Buffer
	if !refuseStartForPendingMigration("/srv/city", &stderr, false) {
		t.Fatal("a pending migration must refuse the start")
	}
	text := stderr.String()
	for _, want := range []string{
		"city  /srv/city   schema v66 -> v74   cd /srv/city && bd migrate schema",
		"rig gaterig  /srv/gaterig   schema v66 -> v74   cd /srv/gaterig && bd migrate schema",
		"gc start: refusing to start",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}

	stderr.Reset()
	if refuseStartForPendingMigration("/srv/city", &stderr, true) {
		t.Fatal("--dry-run prints the guidance and continues")
	}
	if !strings.Contains(stderr.String(), "rig gaterig") {
		t.Fatalf("--dry-run must still print the guidance:\n%s", stderr.String())
	}

	stubStartSchemaProbe(t, schemaProbeResult{BDVersion: "1.4.0", Probed: true, Scopes: []scopeSchemaState{{Kind: "city", State: schemaCurrent}}})
	stderr.Reset()
	if refuseStartForPendingMigration("/srv/city", &stderr, false) || stderr.Len() != 0 {
		t.Fatalf("a migrated city must start silently; stderr=%q", stderr.String())
	}
}

func TestDoStartRefusesPendingMigrationBeforeSupervisorRegistration(t *testing.T) {
	clearInheritedBeadsEnv(t)
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_DOLT", "")
	stubInitDependencyChecks(t)
	stubInitDoltAuthorIdentity(t, map[string]string{"user.name": "Gate", "user.email": "gate@example.com"})
	cityPath := writeBootstrappedManagedBdCity(t)
	probes := stubStartSchemaProbe(t, pendingCityProbe(cityPath))

	calledRegister := false
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		calledRegister = true
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	if code := doStart([]string{cityPath}, false, &stdout, &stderr); code != 1 {
		t.Fatalf("doStart code = %d, want 1; stderr=%q", code, stderr.String())
	}
	if calledRegister {
		t.Fatal("a city with a pending migration must not be registered with the supervisor")
	}
	if *probes == 0 {
		t.Fatal("gc start did not probe the stores")
	}
	if !strings.Contains(stderr.String(), "rig gaterig") || !strings.Contains(stderr.String(), "bd migrate schema") {
		t.Fatalf("stderr missing the per-scope guidance:\n%s", stderr.String())
	}
}

func TestBeadsSchemaMigrationDoctorReport(t *testing.T) {
	rep := beadsSchemaMigrationReport("/srv/city", pendingCityProbe("/srv/city"))
	res := doctor.NewBeadsSchemaMigrationCheck(func() (doctor.BeadsSchemaMigrationReport, error) { return rep, nil }).Run(&doctor.CheckContext{})
	if res.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error: %+v", res.Status, res)
	}
	if !strings.Contains(res.Message, "rig gaterig") || !strings.Contains(res.Message, "migration") {
		t.Fatalf("message must name every scope and the migration: %q", res.Message)
	}
	found := false
	for _, d := range res.Details {
		if strings.Contains(d, "gaterig") && strings.Contains(d, "bd migrate schema") {
			found = true
		}
	}
	if !found {
		t.Fatalf("details must carry the rig's command line: %q", res.Details)
	}
}

// Doctor never starts a server: a scope on gc's managed Dolt server is not
// read while the city is stopped (gc's runner would restart that server), and
// a stopped proxied store is not read either.
func TestBeadsSchemaMigrationDoctorCheckNeverStartsAStore(t *testing.T) {
	census := stubSchemaProbe(t, "bd version 1.4.0 (x)",
		map[string]bool{"/srv/city": true, "/srv/rigs/frontend": true},
		map[string]string{"/srv/rigs/backend": bd14ProxiedRead})
	oldStopped := doctorProxiedStoreNotRunning
	doctorProxiedStoreNotRunning = func(string) bool { return false }
	t.Cleanup(func() { doctorProxiedStoreNotRunning = oldStopped })

	res := newBeadsSchemaMigrationDoctorCheck("/srv/city", twoRigCity(), nil, newDoctorStoreGate(false)).Run(&doctor.CheckContext{})
	if res.Status != doctor.StatusError || !strings.Contains(res.Message, "rig backend") {
		t.Fatalf("the running proxied rig must still be reported pending: %+v", res)
	}
	calls := census.all()
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "/srv/rigs/backend:") {
		t.Fatalf("doctor read %q, want only the proxied rig (managed scopes of a stopped city are not read)", calls)
	}
	if got := census.withRecovery(); len(got) != 0 {
		t.Fatalf("doctor read %q through the runner that recovers gc's managed Dolt server", got)
	}

	// A running city's managed scopes are read.
	census = stubSchemaProbe(t, "bd version 1.4.0 (x)",
		map[string]bool{"/srv/city": true, "/srv/rigs/frontend": true}, nil)
	newBeadsSchemaMigrationDoctorCheck("/srv/city", twoRigCity(), nil, newDoctorStoreGate(true)).Run(&doctor.CheckContext{})
	if got := len(census.all()); got != 3 {
		t.Fatalf("running city: %d reads, want 3", got)
	}
	if got := census.withRecovery(); len(got) != 0 {
		t.Fatalf("running city: doctor read %q through the runner that recovers gc's managed Dolt server", got)
	}
}

// gc start --dry-run previews without the controller lock, so its migration
// probe (the real startSchemaProbe, not a stub) must never start a store: a
// stopped proxied store, and a scope on gc's managed Dolt server while the
// city is stopped, are not read at all, and a running store is read through
// the runner without managed-Dolt recovery. A real start reads every store
// with gc's normal runner.
func TestRefuseStartForPendingMigrationDryRunNeverStartsAStore(t *testing.T) {
	cityPath := t.TempDir()
	for _, tt := range []struct {
		name         string
		dryRun       bool
		viaGC        bool
		stopped      bool
		wantRead     bool
		wantRecovery bool
		wantRefused  bool
	}{
		{name: "dry run, stopped proxied store", dryRun: true, stopped: true},
		{name: "dry run, gc-managed Dolt server of a stopped city", dryRun: true, viaGC: true},
		{name: "dry run, running proxied store", dryRun: true, wantRead: true},
		{name: "real start, stopped proxied store", stopped: true, wantRead: true, wantRecovery: true, wantRefused: true},
		{name: "real start, gc-managed Dolt server", viaGC: true, wantRead: true, wantRecovery: true, wantRefused: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			census := stubSchemaProbe(t, "bd version 1.4.0 (x)", map[string]bool{cityPath: tt.viaGC}, map[string]string{cityPath: bd14ProxiedRead})
			oldStopped := doctorProxiedStoreNotRunning
			doctorProxiedStoreNotRunning = func(string) bool { return tt.stopped }
			t.Cleanup(func() { doctorProxiedStoreNotRunning = oldStopped })

			var stderr bytes.Buffer
			if refused := refuseStartForPendingMigration(cityPath, &stderr, tt.dryRun); refused != tt.wantRefused {
				t.Fatalf("refused = %t, want %t; stderr=%q", refused, tt.wantRefused, stderr.String())
			}
			if got := len(census.all()) == 1; got != tt.wantRead {
				t.Fatalf("bd reads = %q, want a read %t", census.all(), tt.wantRead)
			}
			if got := len(census.withRecovery()) != 0; got != tt.wantRecovery {
				t.Fatalf("reads through the recovering runner = %q, want %t", census.withRecovery(), tt.wantRecovery)
			}
			if tt.dryRun && tt.wantRead && !strings.Contains(stderr.String(), "--dry-run: a real start refuses") {
				t.Fatalf("a dry run that reads a pending store must still print the guidance:\n%s", stderr.String())
			}
		})
	}
}

// stubSchemaProbeLockWitness wraps the probe runner so each read records
// whether the city's controller lock was held at that moment.
func stubSchemaProbeLockWitness(t *testing.T, cityPath string) func() []bool {
	t.Helper()
	stubbed := schemaProbeRunner
	var mu sync.Mutex
	var held []bool
	schemaProbeRunner = func(c string, cfg *config.City, scope schemaProbeScope, noRecovery bool) beads.CommandRunner {
		run := stubbed(c, cfg, scope, noRecovery)
		return func(dir, name string, args ...string) ([]byte, error) {
			locked := doctor.IsControllerRunning(cityPath)
			mu.Lock()
			held = append(held, locked)
			mu.Unlock()
			return run(dir, name, args...)
		}
	}
	t.Cleanup(func() { schemaProbeRunner = stubbed })
	return func() []bool {
		mu.Lock()
		defer mu.Unlock()
		return append([]bool(nil), held...)
	}
}

// holdControllerLock takes the city's controller lock for the rest of the
// test, as a running controller or a gc stop retiring the stores holds it.
func holdControllerLock(t *testing.T, cityPath string) {
	t.Helper()
	lock, err := acquireControllerLock(cityPath)
	if err != nil {
		t.Fatalf("holding the controller lock: %v", err)
	}
	t.Cleanup(func() { lock.Close() }) //nolint:errcheck // test cleanup
}

// A default gc start is not the controller, yet its migration probe can start
// a stopped store: bd starts a proxied store's proxy to serve a read, and gc's
// runner recovers its managed Dolt server. gc stop retires those stores while
// it holds the controller lock, so the probe reads with gc's normal runner only
// while this start holds that lock, and lets it go before the city is handed to
// the supervisor. A start that cannot take the lock reads no store at all,
// running or stopped, and says nothing: registration reports the holder. A
// lock file that cannot even be opened is reported, not passed over in
// silence, and nothing is read either.
func TestRefuseSupervisorStartProbesStoresOnlyUnderTheControllerLock(t *testing.T) {
	for _, tt := range []struct {
		name         string
		lockHeld     bool
		noRuntimeDir bool
		stopped      bool
		wantRead     bool
		wantRecovery bool
		wantRefused  bool
	}{
		{name: "lock held elsewhere, stopped proxied store", lockHeld: true, stopped: true},
		{name: "lock held elsewhere, running proxied store", lockHeld: true},
		{name: "lock free, stopped proxied store", stopped: true, wantRead: true, wantRecovery: true, wantRefused: true},
		{name: "lock file cannot be opened, running proxied store", noRuntimeDir: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cityPath := t.TempDir()
			if !tt.noRuntimeDir {
				if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			census := stubSchemaProbe(t, "bd version 1.4.0 (x)", nil, map[string]string{cityPath: bd14ProxiedRead})
			lockedDuringReads := stubSchemaProbeLockWitness(t, cityPath)
			oldStopped := doctorProxiedStoreNotRunning
			doctorProxiedStoreNotRunning = func(string) bool { return tt.stopped }
			t.Cleanup(func() { doctorProxiedStoreNotRunning = oldStopped })
			if tt.lockHeld {
				holdControllerLock(t, cityPath)
			}

			var stderr bytes.Buffer
			if refused := refuseSupervisorStartForPendingMigration(cityPath, &stderr); refused != tt.wantRefused {
				t.Fatalf("refused = %t, want %t; stderr=%q", refused, tt.wantRefused, stderr.String())
			}
			if got := len(census.all()) == 1; got != tt.wantRead {
				t.Fatalf("bd reads = %q, want a read %t", census.all(), tt.wantRead)
			}
			if got := len(census.withRecovery()) != 0; got != tt.wantRecovery {
				t.Fatalf("reads through the recovering runner = %q, want %t", census.withRecovery(), tt.wantRecovery)
			}
			for _, locked := range lockedDuringReads() {
				if !locked {
					t.Fatal("the probe read a store while nothing held the controller lock")
				}
			}
			if warned := strings.Contains(stderr.String(), "warning: opening controller lock") && strings.Contains(stderr.String(), "the beads schema check was skipped"); warned != tt.noRuntimeDir {
				t.Fatalf("lock-open warning = %t, want %t; stderr=%q", warned, tt.noRuntimeDir, stderr.String())
			}
			if tt.lockHeld && stderr.Len() != 0 {
				t.Fatalf("a start that loses the lock printed %q, want nothing (registration reports the holder)", stderr.String())
			}
			if !tt.lockHeld && !tt.noRuntimeDir {
				lock, err := acquireControllerLock(cityPath)
				if err != nil {
					t.Fatalf("the start kept the controller lock after its probe: %v", err)
				}
				lock.Close() //nolint:errcheck // test probe
			}
		})
	}
}

// The interleaving a liveness check cannot close: gc stop holds the controller
// lock, the start sees the city's proxied store running, and gc stop retires
// the store right after that check. A read from then on starts the retired
// store's proxy again behind gc stop's back, so a start without the lock runs
// no store-opening command at all, however recently it saw the store running.
func TestRefuseSupervisorStartWithoutTheLockReadsNoStoreGcStopRetires(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	census := stubSchemaProbe(t, "bd version 1.4.0 (x)", nil, map[string]string{cityPath: bd14ProxiedRead})
	var mu sync.Mutex
	retired := false
	oldStopped := doctorProxiedStoreNotRunning
	doctorProxiedStoreNotRunning = func(string) bool {
		mu.Lock()
		defer mu.Unlock()
		wasRetired := retired
		retired = true // gc stop retires the store right after this check
		return wasRetired
	}
	t.Cleanup(func() { doctorProxiedStoreNotRunning = oldStopped })
	holdControllerLock(t, cityPath)

	var stderr bytes.Buffer
	refused := refuseSupervisorStartForPendingMigration(cityPath, &stderr)
	if calls := census.all(); len(calls) != 0 {
		t.Fatalf("a start without the lock ran %q against a store gc stop retired after the start saw it running", calls)
	}
	if refused {
		t.Fatalf("refused = true with no store read; stderr=%q", stderr.String())
	}
}

// The default gc start runs its migration probe under the controller lock: with
// the lock held elsewhere (by gc stop retiring the stores, say) and the city's
// store stopped, the start reads no store, so it cannot start one. Its later
// registration check then refuses the unknown lock holder, as it always has.
func TestDoStartWithTheControllerLockHeldStartsNoStore(t *testing.T) {
	clearInheritedBeadsEnv(t)
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_DOLT", "")
	stubInitDependencyChecks(t)
	stubInitDoltAuthorIdentity(t, map[string]string{"user.name": "Gate", "user.email": "gate@example.com"})
	cityPath := writeBootstrappedManagedBdCity(t)
	census := stubSchemaProbe(t, "bd version 1.4.0 (x)", nil, map[string]string{cityPath: bd14ProxiedRead})
	oldStopped := doctorProxiedStoreNotRunning
	doctorProxiedStoreNotRunning = func(string) bool { return true }
	t.Cleanup(func() { doctorProxiedStoreNotRunning = oldStopped })
	holdControllerLock(t, cityPath)

	calledRegister := false
	oldRegister := registerCityWithSupervisorTestHook
	registerCityWithSupervisorTestHook = func(_ string, _ string, _ io.Writer, _ io.Writer) (bool, int) {
		calledRegister = true
		return true, 0
	}
	t.Cleanup(func() { registerCityWithSupervisorTestHook = oldRegister })

	var stdout, stderr bytes.Buffer
	code := doStart([]string{cityPath}, false, &stdout, &stderr)
	if calls := census.all(); len(calls) != 0 {
		t.Fatalf("gc start read %q with the controller lock held elsewhere; a stopped store must not be read (code %d, stderr=%q)", calls, code, stderr.String())
	}
	if code == 0 || calledRegister {
		t.Fatalf("doStart code = %d, registered = %t; want the held lock to stop the registration; stderr=%q", code, calledRegister, stderr.String())
	}
}

// The never-start probe's runner returns a transport error as it is. gc's
// normal runner answers the same error with managed-Dolt recovery, which starts
// the managed server, and a retry; the control below proves this fixture
// reaches that recovery, so the probe runner's zero is not vacuous.
func TestBdCommandRunnerOnceNeverRecoversTheManagedServer(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	origRunner, origRecover := beadsExecCommandRunnerWithEnv, recoverManagedBDCommand
	t.Cleanup(func() { beadsExecCommandRunnerWithEnv, recoverManagedBDCommand = origRunner, origRecover })
	transportErr := errors.New("server unreachable at 127.0.0.1:3307")
	attempts, recoverCalls := 0, 0
	beadsExecCommandRunnerWithEnv = func(map[string]string) beads.CommandRunner {
		return func(string, string, ...string) ([]byte, error) {
			attempts++
			return nil, transportErr
		}
	}
	recoverManagedBDCommand = func(string) error {
		recoverCalls++
		return nil
	}
	cityPath := t.TempDir()
	envFn := func(string) (map[string]string, error) { return map[string]string{"GC_DOLT_PORT": "3307"}, nil }

	if _, err := bdCommandRunnerWithManagedRetryErr(cityPath, envFn)(cityPath, "bd", "count", "--json"); err == nil || recoverCalls != 1 {
		t.Fatalf("control: managed runner err=%v recoverCalls=%d, want the error after one recovery", err, recoverCalls)
	}

	attempts, recoverCalls = 0, 0
	_, err := bdCommandRunnerOnce(cityPath, envFn)(cityPath, "bd", "count", "--json")
	if !errors.Is(err, transportErr) {
		t.Fatalf("err = %v, want the transport error as it is", err)
	}
	if attempts != 1 || recoverCalls != 0 {
		t.Fatalf("attempts=%d recoverCalls=%d, want one attempt and no recovery", attempts, recoverCalls)
	}
}

// Every probe test above replaces schemaProbeRunner, so the never-start
// promise of gc doctor and gc start --dry-run rests on a dispatch they never
// execute. This runs the real one for a city and a rig scope on gc's managed
// Dolt server, whose bd answers with a transport error: with noRecovery the
// scope's bd runs once and the error comes back as it is. The control without
// noRecovery reaches gc's normal runner, which recovers the managed server and
// retries, so the zero is not vacuous.
func TestSchemaProbeRunnerWithoutRecoveryNeverRecoversTheManagedServer(t *testing.T) {
	t.Setenv("GC_BEADS", "bd")
	cityPath := t.TempDir()
	port := writeReachableManagedDoltState(t, cityPath)
	if err := os.WriteFile(filepath.Join(cityPath, ".beads", "config.yaml"), []byte("issue_prefix: city\ngc.endpoint_origin: managed_city\ngc.endpoint_status: verified\ndolt.auto-start: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rigDir := writeInheritingRigFixture(t, cityPath, "repo")
	cfg := &config.City{Rigs: []config.Rig{{Name: "repo", Path: rigDir, Prefix: "rig"}}}

	origRunner, origRecover, origSleep := beadsExecCommandRunnerWithEnv, recoverManagedBDCommand, bdCommandRetrySleep
	t.Cleanup(func() {
		beadsExecCommandRunnerWithEnv, recoverManagedBDCommand, bdCommandRetrySleep = origRunner, origRecover, origSleep
	})
	transportErr := fmt.Errorf("server unreachable at 127.0.0.1:%d", port)
	attempts, recoverCalls := 0, 0
	beadsExecCommandRunnerWithEnv = func(map[string]string) beads.CommandRunner {
		return func(string, string, ...string) ([]byte, error) {
			attempts++
			return nil, transportErr
		}
	}
	recoverManagedBDCommand = func(string) error {
		recoverCalls++
		return nil
	}
	bdCommandRetrySleep = func(time.Duration) {}

	for _, scope := range []schemaProbeScope{
		{Kind: "city", Root: cityPath, ViaGC: true},
		{Kind: "rig", Name: "repo", Root: rigDir, ViaGC: true},
	} {
		attempts, recoverCalls = 0, 0
		if _, err := schemaProbeRunner(cityPath, cfg, scope, false)(scope.Root, "bd", "count", "--json"); err == nil || attempts != 2 || recoverCalls != 1 {
			t.Fatalf("%s control: err=%v attempts=%d recoverCalls=%d, want the error after one recovery and one retry", scope.Kind, err, attempts, recoverCalls)
		}

		attempts, recoverCalls = 0, 0
		_, err := schemaProbeRunner(cityPath, cfg, scope, true)(scope.Root, "bd", "count", "--json")
		if !errors.Is(err, transportErr) {
			t.Fatalf("%s: err = %v, want the transport error as it is", scope.Kind, err)
		}
		if attempts != 1 || recoverCalls != 0 {
			t.Fatalf("%s: attempts=%d recoverCalls=%d, want one attempt and no recovery", scope.Kind, attempts, recoverCalls)
		}
	}
}
