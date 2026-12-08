package main

import (
	"errors"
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
	calls := census.all()
	want := []string{
		"/srv/city: bd sql --csv " + schemaCursorQuery,
		"/srv/rigs/frontend: bd sql --csv " + schemaCursorQuery,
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
// has opened, and an output it cannot parse is unknown, never current.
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
	if got := strings.Join(states, ","); got != "city=ahead,frontend=unknown,backend=current" {
		t.Fatalf("states = %s", got)
	}
	if !res.Scopes[0].OpenedByNewerBD {
		t.Fatalf("city = %+v, want opened by a newer bd", res.Scopes[0])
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
// detection. Without warn such a bd is refused before the probe, and an
// unparsed version (a dev build) is never probed.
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

	stubSchemaProbe(t, "bd version dev", nil, nil)
	stubSchemaProbeGuardWarn(t, true)
	if res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{}); res.Probed {
		t.Fatalf("dev build probed: %+v", res)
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
	if strings.Contains(text, "cannot use these stores") {
		t.Fatalf("guidance claims bd 1.3.x cannot use the stores:\n%s", text)
	}
	if !strings.Contains(text, "Do not use bd 1.3.4 on these stores") || !strings.Contains(text, "restore") {
		t.Fatalf("guidance must forbid bd 1.3.x and point at the backup:\n%s", text)
	}
}

// The supervisor starts a city only after the same ahead-only probe under
// bd 1.3.x: bd 1.3.x would otherwise serve a migrated proxied store. The
// failure it returns classifies as store-ahead (the 60s class).
func TestSupervisorStoreAheadCheck(t *testing.T) {
	oldApplies := supervisorStoreAheadApplies
	supervisorStoreAheadApplies = func(string) bool { return true }
	t.Cleanup(func() { supervisorStoreAheadApplies = oldApplies })
	for _, tt := range []struct {
		name  string
		bd    string
		res   schemaProbeResult
		ahead bool
	}{
		{"cursor ahead", "bd version 1.3.4 (x)", aheadCityProbe("/srv/city"), true},
		{"opened by a newer bd", "bd version 1.3.4 (x)", openedByNewerBDProbe("/srv/city"), true},
		{"nothing ahead", "bd version 1.3.4 (x)", schemaProbeResult{BDVersion: "1.3.4", Probed: true, AheadOnly: true}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stubSchemaProbe(t, tt.bd, nil, nil)
			calls := 0
			old := supervisorSchemaProbe
			supervisorSchemaProbe = func(string, *config.City) schemaProbeResult { calls++; return tt.res }
			t.Cleanup(func() { supervisorSchemaProbe = old })
			err := supervisorStoreAheadCheck("/srv/city", twoRigCity())
			if calls != 1 {
				t.Fatalf("probe calls = %d, want 1", calls)
			}
			if !tt.ahead {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("a store ahead of bd 1.3 must fail the supervisor init")
			}
			if got := classifyInitFailureMessage("beads lifecycle: " + err.Error()); got != initFailureStoreAhead {
				t.Fatalf("class of %q = %v, want store-ahead", err.Error(), got)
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
