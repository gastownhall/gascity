package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// stubSchemaProbeOutputs answers each scope's bd call with out (keyed by
// scope root, then by verb: "count" or "sql"); absent = `{"count":3}`.
// It replaces stubSchemaProbe's runner and returns its own census.
func stubSchemaProbeOutputs(t *testing.T, outs map[string]map[string]string, errs map[string]string) *probeCensus {
	t.Helper()
	census := &probeCensus{}
	old := schemaProbeRunner
	schemaProbeRunner = func(_ string, _ *config.City, _ schemaProbeScope, noRecovery bool) beads.CommandRunner {
		return func(dir, name string, args ...string) ([]byte, error) {
			census.record(dir, name, args, noRecovery)
			if e, ok := errs[dir]; ok {
				return nil, errors.New(e)
			}
			verb := ""
			if len(args) > 0 {
				verb = args[0]
			}
			if out, ok := outs[dir][verb]; ok {
				return []byte(out), nil
			}
			return []byte(`{"count":3}`), nil
		}
	}
	t.Cleanup(func() { schemaProbeRunner = old })
	return census
}

// bd 1.3.x opens a proxied store already migrated to the bd 1.4 schema
// without any refusal (its proxied open has no forward skew guard), so a
// successful read proves nothing there. Under bd 1.3.x the probe reads a
// proxied scope's schema cursor through gc's bd runner instead; a cursor past
// the bd 1.3 schema is a store ahead of bd. A scope that is not proxied keeps
// the one `bd count`, whose open bd 1.3.x does guard.
func TestProbeCitySchemaStatesBd13ReadsProxiedSchemaCursor(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.3.4 (Build: release/1.3.4@1a2b3c)", nil, nil)
	stubSchemaScopeProxied(t, map[string]bool{"/srv/city": true, "/srv/rigs/frontend": true})
	census := stubSchemaProbeOutputs(t, map[string]map[string]string{
		"/srv/city":          {"sql": "schema_cursor\n74\n"},
		"/srv/rigs/frontend": {"sql": "schema_cursor\n66\n"},
	}, nil)
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	var states []string
	for _, s := range res.Scopes {
		states = append(states, s.Label()+"="+string(s.State))
	}
	if got := strings.Join(states, ","); got != "city=ahead,frontend=current,backend=current" {
		t.Fatalf("states = %s", got)
	}
	if c := res.Scopes[0]; c.DBMain != 74 || c.BinaryMain != 66 || c.OpenedByNewerBD {
		t.Fatalf("city = %+v, want v74 vs v66", c)
	}
	// --json=false pins bd's CSV output: a scope's bd config (`json: true`)
	// or BD_JSON in the environment would otherwise turn it into JSON.
	calls := census.all()
	want := []string{
		"/srv/city: bd sql --json=false --csv " + schemaCursorQuery,
		"/srv/rigs/frontend: bd sql --json=false --csv " + schemaCursorQuery,
		"/srv/rigs/backend: bd count --json",
	}
	if len(calls) != len(want) {
		t.Fatalf("bd calls = %q, want %q", calls, want)
	}
	for _, w := range want {
		found := false
		for _, c := range calls {
			found = found || c == w
		}
		if !found {
			t.Fatalf("bd calls = %q, missing %q", calls, w)
		}
	}
}

// The cursor read also meets the open failure of a proxied store a newer bd
// has opened (ahead). Any other failure, and an output it cannot parse, leave
// the store's schema unverified, never current or unknown: the cursor is the
// only schema evidence bd 1.3.x gives for a proxied store, so it blocks.
func TestProbeCitySchemaStatesBd13CursorReadFailures(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.3.4 (x)", nil, nil)
	stubSchemaScopeProxied(t, map[string]bool{"/srv/city": true, "/srv/rigs/frontend": true, "/srv/rigs/backend": true})
	stubSchemaProbeOutputs(t, map[string]map[string]string{
		"/srv/rigs/frontend": {"sql": "(0 rows)\n"},
		"/srv/rigs/backend":  {"sql": "schema_cursor\n66\n"},
	}, map[string]string{"/srv/city": bd13ProxiedNewerBDOpened})
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	var states []string
	for _, s := range res.Scopes {
		states = append(states, s.Label()+"="+string(s.State))
	}
	if got := strings.Join(states, ","); got != "city=ahead,frontend=unverified,backend=current" {
		t.Fatalf("states = %s", got)
	}
	if !res.Scopes[0].OpenedByNewerBD {
		t.Fatalf("city = %+v, want opened by a newer bd", res.Scopes[0])
	}
	if d := res.Scopes[1].Detail; d != "unreadable schema cursor: (0 rows)" {
		t.Fatalf("frontend detail = %q, want the unreadable output", d)
	}
	var blocking []string
	for _, s := range res.blocking() {
		blocking = append(blocking, s.Label())
	}
	if got := strings.Join(blocking, ","); got != "city,frontend" {
		t.Fatalf("blocking = %s, want the ahead city and the unverified frontend", got)
	}
}

// The city's only store is proxied, under bd 1.3.x. A cursor read that fails,
// or prints anything but the CSV cursor (bd's JSON output among them),
// refuses gc start with the read's diagnostic, and fails the supervisor's city
// preparation before any bead store starts, as a failure it retries (not the
// structural hour, not store-ahead). A readable cursor at bd 1.3's schema
// starts.
func TestBd13UnreadableProxiedSchemaCursorBlocksTheStart(t *testing.T) {
	for _, tt := range []struct {
		name, out, err, wantDetail string
	}{
		{name: "query error", err: "bd sql --json=false --csv: exit status 1: Error: Dolt server unreachable", wantDetail: "bd sql --json=false --csv: exit status 1: Error: Dolt server unreachable"},
		{name: "no cursor row", out: "(0 rows)\n", wantDetail: "unreadable schema cursor: (0 rows)"},
		{name: "JSON output", out: `[{"schema_cursor":"74"}]` + "\n", wantDetail: `unreadable schema cursor: [{"schema_cursor":"74"}]`},
		{name: "readable cursor", out: "schema_cursor\n66\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cityPath := t.TempDir()
			stubSchemaProbe(t, "bd version 1.3.4 (x)", nil, nil)
			stubSchemaScopeProxied(t, map[string]bool{cityPath: true})
			errs := map[string]string{}
			if tt.err != "" {
				errs[cityPath] = tt.err
			}
			stubSchemaProbeOutputs(t, map[string]map[string]string{cityPath: {"sql": tt.out}}, errs)
			oldStart := startSchemaProbe
			startSchemaProbe = func(cityPath string, _ bool) schemaProbeResult {
				return probeCitySchemaStates(cityPath, nil, schemaProbeOptions{})
			}
			t.Cleanup(func() { startSchemaProbe = oldStart })
			oldApplies := supervisorStoreAheadApplies
			supervisorStoreAheadApplies = func(string) bool { return true }
			t.Cleanup(func() { supervisorStoreAheadApplies = oldApplies })

			var stderr bytes.Buffer
			refused := refuseStartForPendingMigration(cityPath, &stderr, false)
			if tt.wantDetail == "" {
				if refused || stderr.Len() != 0 {
					t.Fatalf("a readable cursor must start silently; stderr=%q", stderr.String())
				}
				if err := supervisorStoreAheadCheck(cityPath, nil); err != nil {
					t.Fatalf("supervisor check = %v, want nil", err)
				}
				return
			}
			text := stderr.String()
			if !refused {
				t.Fatalf("gc start went ahead on an unverified proxied store:\n%s", text)
			}
			for _, want := range []string{"city  " + cityPath + "   " + tt.wantDetail, "gc start: refusing to start"} {
				if !strings.Contains(text, want) {
					t.Fatalf("gc start stderr missing %q:\n%s", want, text)
				}
			}

			// The real supervisor preparation: it must refuse before the
			// bead store lifecycle, which would run the spy provider.
			spyLog := filepath.Join(t.TempDir(), "beads.log")
			t.Setenv("GC_BEADS", "exec:"+writeSpyScript(t, spyLog))
			cfg := config.DefaultCity("unverified")
			err := prepareCityForSupervisor(cityPath, "unverified", &cfg, io.Discard, nil)
			if err == nil || !strings.Contains(err.Error(), tt.wantDetail) {
				t.Fatalf("supervisor prepare = %v, want a refusal carrying %q", err, tt.wantDetail)
			}
			if _, statErr := os.Stat(spyLog); statErr == nil {
				t.Fatalf("the bead store lifecycle ran on an unverified proxied store (supervisor prepare = %v)", err)
			}
			if got := classifyInitFailureMessage("init: " + err.Error()); got != initFailureTransient {
				t.Fatalf("class of %q = %v, want a transient (retried) failure", err.Error(), got)
			}
		})
	}
}

// The probe, the supervisor's store-ahead gate and its init-failure note
// classify the bd gc's runners exec for the city: its workspace pin, else the
// bd on PATH. With bd 1.3.4 on PATH and the city pinned to bd 1.4.0, a
// proxied store at v74 is current (bd 1.4's count reads it) and nothing
// refuses it. With bd 1.4.0 on PATH and the city pinned to bd 1.3.4, the
// cursor guard runs and refuses the store.
func TestSchemaProbeClassifiesTheCitysPinnedBd(t *testing.T) {
	for _, tt := range []struct {
		name, ambient, pinned string
		wantAhead             bool
	}{
		{"bd 1.3 on PATH, city pinned to bd 1.4", "bd version 1.3.4 (x)", "bd version 1.4.0 (x)", false},
		{"bd 1.4 on PATH, city pinned to bd 1.3", "bd version 1.4.0 (x)", "bd version 1.3.4 (x)", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cityPath, pinned := writeBDPinnedCity(t)
			production := schemaProbeBDVersion
			stubSchemaProbe(t, "", nil, nil)
			schemaProbeBDVersion = production // keep gc's own resolver; stubSchemaProbe restores it
			stubBDVersionLines(t, tt.ambient, map[string]string{pinned: tt.pinned})
			stubSchemaScopeProxied(t, map[string]bool{cityPath: true})
			census := stubSchemaProbeOutputs(t, map[string]map[string]string{cityPath: {"sql": "schema_cursor\n74\n"}}, nil)
			oldApplies, oldProxied := supervisorStoreAheadApplies, initFailureScopeProxied
			supervisorStoreAheadApplies = func(string) bool { return true }
			initFailureScopeProxied = func(string, string) bool { return true }
			t.Cleanup(func() { supervisorStoreAheadApplies, initFailureScopeProxied = oldApplies, oldProxied })

			res := probeCitySchemaStates(cityPath, nil, schemaProbeOptions{})
			wantRead, wantState := "bd count --json", schemaCurrent
			if tt.wantAhead {
				wantRead, wantState = "bd sql --json=false --csv "+schemaCursorQuery, schemaAhead
			}
			if res.AheadOnly != tt.wantAhead || len(res.Scopes) != 1 || res.Scopes[0].State != wantState {
				t.Fatalf("probe = %+v, want ahead-only=%v and the store %s", res, tt.wantAhead, wantState)
			}
			if calls := census.all(); len(calls) != 1 || calls[0] != cityPath+": "+wantRead {
				t.Fatalf("bd calls = %q, want %q", calls, wantRead)
			}
			if err := supervisorStoreAheadCheck(cityPath, nil); (err != nil) != tt.wantAhead {
				t.Fatalf("supervisor check = %v, want a refusal: %v", err, tt.wantAhead)
			}
			noted := noteInitFailureStoreAheadOfBD13(cityPath, bd13ProxiedNewerBDOpenedInit)
			if got := strings.Contains(noted, storeOpenedByNewerBDNote); got != tt.wantAhead {
				t.Fatalf("init failure noted as a store a newer bd opened = %v, want %v", got, tt.wantAhead)
			}
		})
	}
}

// The guidance names the bd the probe classified. With the city pinned to bd
// 1.4 and bd 1.3 on PATH, a pending proxied store's command runs the pin: the
// operator's bare `bd migrate schema` would run bd 1.3, which has nothing to
// apply, and gc start would refuse again. With the city pinned to bd 1.3 and
// bd 1.4 on PATH, a store ahead asks for a new pin, naming it, in gc start's
// text, the doctor report and the supervisor's refusal: bd 1.4 is installed
// already, and installing it again changes nothing.
func TestSchemaGuidanceRunsTheCitysPinnedBd(t *testing.T) {
	setup := func(t *testing.T, ambient, pinnedLine string) (string, string) {
		t.Helper()
		cityPath, pinned := writeBDPinnedCity(t)
		production := schemaProbeBDVersion
		stubSchemaProbe(t, "", nil, nil)
		schemaProbeBDVersion = production // gc's own resolver and version read; stubSchemaProbe restores it
		stubBDVersionLines(t, ambient, map[string]string{pinned: pinnedLine})
		stubSchemaScopeProxied(t, map[string]bool{cityPath: true})
		oldStart := startSchemaProbe
		startSchemaProbe = func(cityPath string, _ bool) schemaProbeResult {
			return probeCitySchemaStates(cityPath, nil, schemaProbeOptions{})
		}
		t.Cleanup(func() { startSchemaProbe = oldStart })
		return cityPath, pinned
	}

	t.Run("pending: bd 1.3 on PATH, the city pinned to bd 1.4", func(t *testing.T) {
		cityPath, pinned := setup(t, "bd version 1.3.4 (x)", "bd version 1.4.0 (x)")
		stubSchemaProbeOutputs(t, nil, map[string]string{cityPath: bd14ProxiedRead})
		command := "cd " + shellQuoteIfNeeded(cityPath) + " && " + shellQuoteIfNeeded(pinned) + " migrate schema"

		var stderr bytes.Buffer
		if !refuseStartForPendingMigration(cityPath, &stderr, false) {
			t.Fatalf("a pending store must refuse the start:\n%s", stderr.String())
		}
		text := stderr.String()
		for _, want := range []string{
			"gc: this city's pinned bd, " + pinned + ", is bd 1.4.0, and these beads stores",
			"schema v66 -> v74   " + command + "\n",
			"`" + shellQuoteIfNeeded(pinned) + " dolt stop` in each store's directory, pin bd 1.3.4 instead",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("gc start stderr missing %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "&& bd ") || strings.Contains(text, "install bd 1.3.4") {
			t.Fatalf("the guidance runs the bd on PATH, not the city's pin:\n%s", text)
		}
		rep := beadsSchemaMigrationReport(cityPath, startSchemaProbe(cityPath, false))
		if len(rep.Scopes) != 1 || rep.Scopes[0].Command != command || !strings.Contains(rep.Guidance, command) {
			t.Fatalf("doctor report = %+v, want the command %q", rep, command)
		}
	})

	t.Run("ahead: bd 1.4 on PATH, the city pinned to bd 1.3", func(t *testing.T) {
		cityPath, pinned := setup(t, "bd version 1.4.0 (x)", "bd version 1.3.4 (x)")
		stubSchemaProbeOutputs(t, map[string]map[string]string{cityPath: {"sql": "schema_cursor\n74\n"}}, nil)
		oldApplies := supervisorStoreAheadApplies
		supervisorStoreAheadApplies = func(string) bool { return true }
		t.Cleanup(func() { supervisorStoreAheadApplies = oldApplies })
		remedy := "store needs bd >= 1.4; this city runs its pinned bd " + pinned +
			" (set by workspace.env BD_BIN or PATH, or by BD_BIN in gc's environment): pin a bd 1.4.x release instead" +
			" (and Dolt >= 2.6.0) — gc 1.5.2 supports migrated stores"

		var stderr bytes.Buffer
		if !refuseStartForPendingMigration(cityPath, &stderr, false) {
			t.Fatalf("a store ahead must refuse the start:\n%s", stderr.String())
		}
		if text := stderr.String(); !strings.Contains(text, remedy+".\n") || strings.Contains(text, "install bd 1.4.x") {
			t.Fatalf("gc start stderr must ask for a new pin, not a bd 1.4 install:\n%s", text)
		}
		rep := beadsSchemaMigrationReport(cityPath, startSchemaProbe(cityPath, false))
		r := doctor.NewBeadsSchemaMigrationCheck(func() (doctor.BeadsSchemaMigrationReport, error) { return rep, nil }).Run(&doctor.CheckContext{})
		if r.Status != doctor.StatusError || !strings.Contains(r.FixHint, remedy) {
			t.Fatalf("doctor = %v, fix hint %q, want the pinned remedy", r.Status, r.FixHint)
		}
		err := supervisorStoreAheadCheck(cityPath, nil)
		if err == nil || !strings.Contains(err.Error(), remedy) || strings.Contains(err.Error(), "install bd 1.4.x") {
			t.Fatalf("supervisor check = %v, want the pinned remedy", err)
		}
		if got := classifyInitFailureMessage("beads lifecycle: " + err.Error()); got != initFailureStoreAhead {
			t.Fatalf("class of %q = %v, want store-ahead", err.Error(), got)
		}
	})
}

// A store migrated past bd 1.4's schema, in a city that pins bd 1.3, asks for
// a pin of the bd release that migrated it, and each remedy names the pin.
func TestStoreAheadGuidanceAsksAPinnedCityForANewPin(t *testing.T) {
	const pin = "/opt/bd-1.3/bd"
	text := migrationGuidanceText("/srv/city", "1.3.4", []scopeSchemaState{
		{Kind: "city", Root: "/srv/city", CityPath: "/srv/city", State: schemaAhead, DBMain: 74, BinaryMain: 66, BDExe: pin},
		{Kind: "rig", Name: "frontend", Root: "/srv/rigs/frontend", CityPath: "/srv/city", State: schemaAhead, DBMain: 80, BinaryMain: 66, BDExe: pin},
		{Kind: "rig", Name: "backend", Root: "/srv/rigs/backend", CityPath: "/srv/city", State: schemaAhead, OpenedByNewerBD: true, BDExe: pin},
	})
	for _, want := range []string{
		"\nstore needs bd >= 1.4; this city runs its pinned bd /opt/bd-1.3/bd (set by workspace.env BD_BIN or PATH, or by BD_BIN in gc's environment): pin a bd 1.4.x release instead (and Dolt >= 2.6.0) — gc 1.5.2 supports migrated stores.\n",
		"\nstore needs a newer bd than bd 1.3.4; this city runs its pinned bd /opt/bd-1.3/bd (set by workspace.env BD_BIN or PATH, or by BD_BIN in gc's environment): pin the bd release that migrated it instead.\n",
	} {
		if strings.Count(text, want) != 1 {
			t.Fatalf("guidance must carry %q once:\n%s", want, text)
		}
	}
	if strings.Contains(text, "install ") {
		t.Fatalf("a pinned city is told to install a bd:\n%s", text)
	}
}

// writeJSONConfiguredBD writes an executable bd at path that answers like bd
// 1.3.4 under its json setting (BD_JSON, or `json: true` in the user's or a
// scope's bd config): JSON, unless --json=false is on its command line. Each
// run appends its arguments to path+".argv".
func writeJSONConfiguredBD(t *testing.T, path string) {
	t.Helper()
	writeExecutable(t, path, `#!/bin/sh
printf '%s\n' "$*" >> "$0.argv"
for arg in "$@"; do
  if [ "$arg" = --json=false ]; then
    echo 'bd version 1.3.4 (Build: release/1.3.4@1a2b3c)'
    exit 0
  fi
done
printf '{\n  "version": "1.3.4"\n}\n'
`)
}

// gc's `bd version` read decides whether the bd 1.3 proxied guard runs at
// all, and bd takes that command's output format from its json setting
// unless --json is on the command line: JSON classifies as no version, under
// which gc start, the supervisor and doctor would all skip the guard. gc
// reads the version of the bd on PATH, and of a city's pinned bd, with
// --json=false, so under a JSON-configured bd 1.3.4 a proxied store at v74 is
// still refused.
func TestBd13ProxiedGuardRunsUnderJSONConfiguredBd(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		name := "bd on PATH"
		if pinned {
			name = "the city's pinned bd"
		}
		t.Run(name, func(t *testing.T) {
			resetBDVersionCache()
			t.Cleanup(resetBDVersionCache)
			cityPath, bd := t.TempDir(), filepath.Join(t.TempDir(), "bd")
			pathDir := filepath.Dir(bd)
			if pinned {
				cityPath, bd = writeBDPinnedCity(t)
				pathDir = t.TempDir() // no bd on PATH: the pin is the only bd
			}
			t.Setenv("PATH", pathDir)
			writeJSONConfiguredBD(t, bd)
			production := schemaProbeBDVersion
			stubSchemaProbe(t, "", nil, nil)
			schemaProbeBDVersion = production // gc's own version read; stubSchemaProbe restores it
			stubSchemaScopeProxied(t, map[string]bool{cityPath: true})
			stubSchemaProbeOutputs(t, map[string]map[string]string{cityPath: {"sql": "schema_cursor\n74\n"}}, nil)
			oldApplies := supervisorStoreAheadApplies
			supervisorStoreAheadApplies = func(string) bool { return true }
			t.Cleanup(func() { supervisorStoreAheadApplies = oldApplies })

			// The stand-in is faithful: a plain `bd version` prints JSON,
			// which classifies as no version.
			if line, err := initRunVersion(bd); err != nil || classifyBDVersionLine(line).Parsed {
				t.Fatalf("plain version read = (%q, %v), want bd's JSON", line, err)
			}

			res := probeCitySchemaStates(cityPath, nil, schemaProbeOptions{})
			if !res.Probed || !res.AheadOnly || res.BDVersion != "1.3.4" || len(res.Scopes) != 1 || res.Scopes[0].State != schemaAhead {
				t.Fatalf("probe = %+v, want bd 1.3.4's ahead-only probe to find the v74 store ahead", res)
			}
			if err := supervisorStoreAheadCheck(cityPath, nil); err == nil || classifyInitFailureMessage("beads lifecycle: "+err.Error()) != initFailureStoreAhead {
				t.Fatalf("supervisor check = %v, want a store-ahead refusal", err)
			}
			argv, err := os.ReadFile(bd + ".argv")
			if err != nil {
				t.Fatal(err)
			}
			runs := strings.Split(strings.TrimSpace(string(argv)), "\n")
			if len(runs) < 2 || runs[0] != "version" {
				t.Fatalf("bd runs = %q, want the plain read, then gc's", runs)
			}
			for _, r := range runs[1:] {
				if r != "version "+bdVersionTextFlag {
					t.Fatalf("gc ran `bd %s`, want every version read with %s (runs: %q)", r, bdVersionTextFlag, runs)
				}
			}
		})
	}
}

func TestParseSchemaCursorCSV(t *testing.T) {
	for out, want := range map[string]int{
		"schema_cursor\n74\n":             74,
		"schema_cursor\r\n66\r\n":         66,
		"warning: x\nschema_cursor\n74\n": 74,
	} {
		if got, ok := parseSchemaCursorCSV([]byte(out)); !ok || got != want {
			t.Errorf("parseSchemaCursorCSV(%q) = %d, %v; want %d", out, got, ok, want)
		}
	}
	for _, out := range []string{"", "(0 rows)\n", "schema_cursor\n", "schema_cursor\nv74\n", `[{"schema_cursor":74}]`} {
		if got, ok := parseSchemaCursorCSV([]byte(out)); ok {
			t.Errorf("parseSchemaCursorCSV(%q) = %d, ok; want not ok", out, got)
		}
	}
}

// Under bd 1.4 the cursor read never runs: bd 1.4 reports both directions.
func TestProbeCitySchemaStatesBd14NeverReadsCursor(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.4.0 (x)", nil, nil)
	stubSchemaScopeProxied(t, map[string]bool{"/srv/city": true})
	census := stubSchemaProbeOutputs(t, nil, nil)
	probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	for _, c := range census.all() {
		if !strings.HasSuffix(c, ": bd count --json") {
			t.Fatalf("bd 1.4 probe ran %q", c)
		}
	}
}

// GC_BD_VERSION_GUARD=warn lets gc run on a bd outside the supported series;
// the migration probe still runs there, with full (pending and ahead)
// detection. Without warn such a bd is refused before the probe, and a
// version line gc cannot parse (here the first line of bd's JSON) is never
// probed.
func TestProbeCitySchemaStatesGuardWarnProbesOutOfSeriesBd(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.5.0 (x)", nil, map[string]string{"/srv/city": bd14ProxiedRead})
	stubSchemaProbeGuardWarn(t, true)
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	if !res.Probed || res.AheadOnly {
		t.Fatalf("probe = %+v, want a full probe under warn", res)
	}
	if res.Scopes[0].State != schemaPending {
		t.Fatalf("city = %+v, want pending", res.Scopes[0])
	}

	stubSchemaProbe(t, "{", nil, nil)
	stubSchemaProbeGuardWarn(t, true)
	if res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{}); res.Probed {
		t.Fatalf("unparsed version probed: %+v", res)
	}
}

// A store ahead of a bd 1.4 (migrated by an even newer bd) needs a newer bd
// than the installed one, not "install bd 1.4.x".
func TestStoreAheadOfBD14GuidanceNamesANewerBD(t *testing.T) {
	res := schemaProbeResult{BDVersion: "1.4.0", Probed: true, Scopes: []scopeSchemaState{
		{Kind: "city", Root: "/srv/city", CityPath: "/srv/city", State: schemaAhead, DBMain: 80, BinaryMain: 74},
	}}
	text := migrationGuidanceText("/srv/city", res.BDVersion, res.Scopes)
	if strings.Contains(text, storeAheadRemedy) || strings.Contains(text, "install bd 1.4.x") {
		t.Fatalf("guidance tells a bd 1.4 operator to install bd 1.4:\n%s", text)
	}
	if !strings.Contains(text, "a newer bd than bd 1.4.0") {
		t.Fatalf("guidance must ask for a newer bd than the installed one:\n%s", text)
	}
	rep := beadsSchemaMigrationReport("/srv/city", res)
	r := doctor.NewBeadsSchemaMigrationCheck(func() (doctor.BeadsSchemaMigrationReport, error) { return rep, nil }).Run(&doctor.CheckContext{})
	if r.Status != doctor.StatusError || strings.Contains(r.Message, "needs bd >= 1.4") || !strings.Contains(r.Message, "a newer bd than bd 1.4.0") {
		t.Fatalf("doctor = %v %q", r.Status, r.Message)
	}
}

// The ahead text never claims bd 1.3.x refuses a migrated store (bd 1.3.x
// can open a migrated proxied store); it tells the operator never to use it
// and that the way back is the backup.
func TestStoreAheadGuidanceNeverPromisesARefusal(t *testing.T) {
	text := migrationGuidanceText("/srv/city", "1.3.4", aheadCityProbe("/srv/city").Scopes)
	if strings.Contains(text, "cannot use these stores") || strings.Contains(text, "refuses every read and write") {
		t.Fatalf("guidance claims bd 1.3.x cannot use the stores:\n%s", text)
	}
	if !strings.Contains(text, "Do not use bd 1.3.4 on these stores") || !strings.Contains(text, "restore") {
		t.Fatalf("guidance must forbid bd 1.3.x and point at the backup:\n%s", text)
	}
}

// gc start's refusal line does not claim bd refuses an ahead store either.
func TestRefuseStartForStoreAheadNeverClaimsBdRefuses(t *testing.T) {
	stubStartSchemaProbe(t, aheadCityProbe("/srv/city"))
	var stderr bytes.Buffer
	if !refuseStartForPendingMigration("/srv/city", &stderr, false) {
		t.Fatal("want a refusal")
	}
	if strings.Contains(stderr.String(), "bd would refuse") || !strings.Contains(stderr.String(), "gc start: refusing to start") {
		t.Fatalf("refusal text:\n%s", stderr.String())
	}
}

// The supervisor starts a city only after the same ahead-only probe under
// bd 1.3.x: bd 1.3.x would otherwise serve a migrated proxied store. A store
// ahead fails the init as store-ahead (the 60s class), with each scope's
// remedy; a proxied store whose schema it cannot read fails it as a
// transient failure the supervisor retries.
func TestSupervisorStoreAheadCheck(t *testing.T) {
	oldApplies := supervisorStoreAheadApplies
	supervisorStoreAheadApplies = func(string) bool { return true }
	t.Cleanup(func() { supervisorStoreAheadApplies = oldApplies })
	past14 := schemaProbeResult{BDVersion: "1.3.4", Probed: true, AheadOnly: true, Scopes: []scopeSchemaState{
		{Kind: "city", Root: "/srv/city", CityPath: "/srv/city", State: schemaAhead, DBMain: 80, BinaryMain: 66},
	}}
	unverified := schemaProbeResult{BDVersion: "1.3.4", Probed: true, AheadOnly: true, Scopes: []scopeSchemaState{
		{Kind: "city", Root: "/srv/city", CityPath: "/srv/city", State: schemaCurrent},
		{Kind: "rig", Name: "frontend", Root: "/srv/rigs/frontend", CityPath: "/srv/city", State: schemaUnverified, Detail: "unreadable schema cursor: (0 rows)"},
	}}
	for _, tt := range []struct {
		name     string
		res      schemaProbeResult
		fail     bool
		class    initFailureClass
		wantText string
		notText  string
	}{
		{name: "cursor ahead", res: aheadCityProbe("/srv/city"), fail: true, class: initFailureStoreAhead, wantText: storeAheadRemedy},
		{name: "opened by a newer bd", res: openedByNewerBDProbe("/srv/city"), fail: true, class: initFailureStoreAhead, wantText: storeAheadRemedy},
		{name: "past bd 1.4's schema", res: past14, fail: true, class: initFailureStoreAhead, wantText: "a newer bd than bd 1.3.4", notText: "install bd 1.4.x"},
		{name: "unverified", res: unverified, fail: true, class: initFailureTransient, wantText: "frontend: unreadable schema cursor: (0 rows)", notText: "schema version mismatch"},
		{name: "nothing ahead", res: schemaProbeResult{BDVersion: "1.3.4", Probed: true, AheadOnly: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stubSchemaProbe(t, "bd version 1.3.4 (x)", nil, nil)
			calls := 0
			old := supervisorSchemaProbe
			supervisorSchemaProbe = func(string, *config.City) schemaProbeResult { calls++; return tt.res }
			t.Cleanup(func() { supervisorSchemaProbe = old })
			err := supervisorStoreAheadCheck("/srv/city", twoRigCity())
			if calls != 1 {
				t.Fatalf("probe calls = %d, want 1", calls)
			}
			if !tt.fail {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("want the supervisor init to fail")
			}
			if got := classifyInitFailureMessage("beads lifecycle: " + err.Error()); got != tt.class {
				t.Fatalf("class of %q = %v, want %v", err.Error(), got, tt.class)
			}
			if !strings.Contains(err.Error(), tt.wantText) || (tt.notText != "" && strings.Contains(err.Error(), tt.notText)) {
				t.Fatalf("err = %q, want %q and not %q", err.Error(), tt.wantText, tt.notText)
			}
		})
	}
	// Under bd 1.4 the supervisor runs no probe: bd 1.4 refuses on its own.
	stubSchemaProbe(t, "bd version 1.4.0 (x)", nil, nil)
	old := supervisorSchemaProbe
	supervisorSchemaProbe = func(string, *config.City) schemaProbeResult {
		t.Fatal("probe ran under bd 1.4")
		return schemaProbeResult{}
	}
	t.Cleanup(func() { supervisorSchemaProbe = old })
	if err := supervisorStoreAheadCheck("/srv/city", twoRigCity()); err != nil {
		t.Fatalf("bd 1.4: err = %v", err)
	}
}

func stubSchemaProbeGuardWarn(t *testing.T, warn bool) {
	t.Helper()
	old := schemaProbeGuardWarn
	schemaProbeGuardWarn = func() bool { return warn }
	t.Cleanup(func() { schemaProbeGuardWarn = old })
}

// A store bd serves with its own Dolt sql-server (`--beads-transport
// direct`) keeps running after `gc stop`, so the backup would not be cold:
// the guidance stops each such server with `bd dolt stop` in the store's
// directory, and asks the operator to check before copying.
func TestMigrationGuidanceStopsBdServedStoresBeforeTheBackup(t *testing.T) {
	scopes := []scopeSchemaState{
		{Kind: "city", Root: "/srv/city", CityPath: "/srv/city", State: schemaPending, DBMain: 66, BinaryMain: 74, Remedy: remedyPlain, ViaGC: true, BdServer: true},
		{Kind: "rig", Name: "rig3", Root: "/srv/rigs/rig3", CityPath: "/srv/city", State: schemaPending, DBMain: 66, BinaryMain: 74, Remedy: remedyPlain, ViaGC: true, BdServer: true},
	}
	text := migrationGuidanceText("/srv/city", "1.4.0", scopes)
	stop := strings.Index(text, "  1. gc stop /srv/city")
	city := strings.Index(text, "cd /srv/city && bd dolt stop")
	rig := strings.Index(text, "cd /srv/rigs/rig3 && bd dolt stop")
	check := strings.Index(text, "no dolt sql-server is still running for these stores")
	if !strings.Contains(text, `"dolt server is not running"`) {
		t.Fatalf("the stop lines must say an already-stopped server is fine:\n%s", text)
	}
	if sup := strings.Index(text, "`gc supervisor stop`"); sup < stop || sup > strings.Index(text, "  2. Back up") {
		t.Fatalf("want the supervisor stop line in step 1:\n%s", text)
	}
	backup := strings.Index(text, "  2. Back up")
	if stop < 0 || city < stop || rig < stop || check < rig || backup < check {
		t.Fatalf("want gc stop, then each store's bd dolt stop and the check, before the backup:\n%s", text)
	}
	// Without a bd-served store the steps are unchanged.
	if plain := migrationGuidanceText("/srv/city", "1.4.0", scopes[:0]); strings.Contains(plain, "bd dolt stop") {
		t.Fatalf("unexpected stop lines:\n%s", plain)
	}
}

// A rig on gc's legacy managed Dolt server keeps its database inside the
// city's Dolt data dir; its own .beads/dolt is empty. Its backup is the
// city's data dir, copied once.
func TestMigrationGuidanceBacksUpASharedCityDataDirOnce(t *testing.T) {
	pending := func(kind, name, root string, shares bool) scopeSchemaState {
		return scopeSchemaState{Kind: kind, Name: name, Root: root, CityPath: "/srv/city", State: schemaPending, DBMain: 66, BinaryMain: 74, Remedy: remedyPlain, ViaGC: true, SharesCityDataDir: shares}
	}
	text := migrationGuidanceText("/srv/city", "1.4.0", []scopeSchemaState{
		pending("city", "", "/srv/city", false),
		pending("rig", "backend", "/srv/rigs/backend", true),
	})
	if n := strings.Count(text, `cp -a /srv/city/.beads/dolt "$BACKUP/city-dolt"`); n != 1 {
		t.Fatalf("city data dir copied %d times, want once:\n%s", n, text)
	}
	if strings.Contains(text, "/srv/rigs/backend/.beads/dolt") {
		t.Fatalf("backup copies the rig's empty .beads/dolt:\n%s", text)
	}
	if !strings.Contains(text, "rig backend's database is inside the city copy") {
		t.Fatalf("backup must say where the rig's database is:\n%s", text)
	}
	// Only the rig pending: the city's data dir is still the copy.
	text = migrationGuidanceText("/srv/city", "1.4.0", []scopeSchemaState{pending("rig", "backend", "/srv/rigs/backend", true)})
	if !strings.Contains(text, `cp -a /srv/city/.beads/dolt "$BACKUP/city-dolt"`) {
		t.Fatalf("rig-only backup must copy the city's data dir:\n%s", text)
	}
}

// The probe records both facts per scope.
func TestProbeCitySchemaStatesRecordsServerAndDataDirTopology(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.4.0 (x)", map[string]bool{"/srv/city": true, "/srv/rigs/frontend": true, "/srv/rigs/backend": true}, nil)
	oldBd, oldShares := schemaScopeBdServer, schemaScopeSharesCityDataDir
	schemaScopeBdServer = func(_, root string) bool { return root == "/srv/rigs/frontend" }
	schemaScopeSharesCityDataDir = func(_, root string) bool { return root == "/srv/rigs/backend" }
	t.Cleanup(func() { schemaScopeBdServer, schemaScopeSharesCityDataDir = oldBd, oldShares })
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	got := []string{}
	for _, s := range res.Scopes {
		got = append(got, s.Label()+":"+boolWord(s.BdServer)+"/"+boolWord(s.SharesCityDataDir))
	}
	if strings.Join(got, ",") != "city:no/no,frontend:yes/no,backend:no/yes" {
		t.Fatalf("topology = %v", got)
	}
}

// The probe records, for each scope on gc's managed Dolt server, the bd
// `gc bd` runs there: the guidance's row for the scope is a `gc bd` command.
// A scope with a plain-bd row records none.
func TestProbeCitySchemaStatesRecordsTheBdGCBDRuns(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.4.0 (x)", map[string]bool{"/srv/city": true, "/srv/rigs/backend": true}, nil)
	oldGCBD := schemaScopeGCBDBinary
	schemaScopeGCBDBinary = func(_, root string) string { return "/bd-for" + root }
	t.Cleanup(func() { schemaScopeGCBDBinary = oldGCBD })
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	got := []string{}
	for _, s := range res.Scopes {
		got = append(got, s.Label()+":"+s.GCBDBinary)
	}
	if want := "city:/bd-for/srv/city,frontend:,backend:/bd-for/srv/rigs/backend"; strings.Join(got, ",") != want {
		t.Fatalf("recorded gc bd binaries = %v, want %s", got, want)
	}
}

func boolWord(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
