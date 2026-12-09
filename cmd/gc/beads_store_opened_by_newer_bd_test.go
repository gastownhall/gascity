package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/supervisor"
)

// bd 1.3.x opening a proxied store that a newer bd has already opened fails
// at its MySQL login, before any schema check, so its error never carries the
// "knows up to" skew text. As gc's bd runner reports it:
const bd13ProxiedNewerBDOpened = "bd count --json: exit status 1: Error: failed to open uow provider: open proxied store: Access denied for user 'root'@'localhost'"

// The same refusal as the supervisor's init step reports it.
const bd13ProxiedNewerBDOpenedInit = "init city beads: bd list: exit status 1: Error: failed to open uow provider: Access denied for user 'root'@'localhost'"

func TestNoteStoreAheadOfBD13(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		proxied bool
		series  string
		ahead   bool
	}{
		{"proxied scope, bd 1.3", bd13ProxiedNewerBDOpened, true, "1.3", true},
		{"proxied scope, bd 1.3, init step", bd13ProxiedNewerBDOpenedInit, true, "1.3", true},
		{"direct scope, bd 1.3", bd13ProxiedNewerBDOpened, false, "1.3", false},
		{"proxied scope, bd 1.4", bd13ProxiedNewerBDOpened, true, "1.4", false},
		{"proxied scope, bd unknown", bd13ProxiedNewerBDOpened, true, "", false},
		{"another user", strings.ReplaceAll(bd13ProxiedNewerBDOpened, "'root'", "'gc'"), true, "1.3", false},
		{"unrelated failure", "bd count --json: exit status 1: Error: Dolt server unreachable", true, "1.3", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			noted := noteStoreAheadOfBD13(tt.text, tt.proxied, tt.series)
			if !tt.ahead {
				if noted != tt.text {
					t.Fatalf("text changed to %q, want it unchanged", noted)
				}
				if isStoreAheadOfBD13Refusal(noted) {
					t.Fatal("classified as a store ahead of bd 1.3")
				}
				return
			}
			if !strings.Contains(noted, tt.text) {
				t.Fatalf("noted text %q lost the original %q", noted, tt.text)
			}
			r, ok := classifyBDSchemaRefusal(noted)
			if !ok || r.State != schemaAhead || !r.OpenedByNewerBD {
				t.Fatalf("classifyBDSchemaRefusal = %+v, %v; want ahead, opened by a newer bd", r, ok)
			}
			if !isStoreAheadOfBD13Refusal(noted) {
				t.Fatal("isStoreAheadOfBD13Refusal = false, want true")
			}
			if isMigrationPendingRefusal(noted) {
				t.Fatal("a store a newer bd opened is not a pending migration")
			}
			// Idempotent: the supervisor re-classifies its recorded message.
			if again := noteStoreAheadOfBD13(noted, tt.proxied, tt.series); again != noted {
				t.Fatalf("second note changed the text:\n%s\n%s", noted, again)
			}
		})
	}
	// A real skew refusal keeps its versions.
	if noted := noteStoreAheadOfBD13(bd13CountAhead, true, "1.3"); noted != bd13CountAhead {
		t.Fatalf("a skew refusal was rewritten: %q", noted)
	}
}

// The bare refusal, without gc's note, is not a store-ahead: the condition
// (proxied scope, bd 1.3.x on PATH) is gc's, not bd's text.
func TestBareProxiedRootRefusalIsNotStoreAhead(t *testing.T) {
	if _, ok := classifyBDSchemaRefusal(bd13ProxiedNewerBDOpened); ok {
		t.Fatal("bare refusal classified as a schema refusal")
	}
	if got := classifyInitFailureMessage(bd13ProxiedNewerBDOpenedInit); got != initFailureTransient {
		t.Fatalf("bare refusal class = %v, want transient", got)
	}
}

// Under bd 1.3.x, a proxied scope whose open fails at the login is a store a
// newer bd has opened: it blocks like a store ahead. The same failure on a
// scope that is not proxied, or under bd 1.4, stays unknown.
func TestProbeCitySchemaStatesBd13ProxiedStoreOpenedByNewerBD(t *testing.T) {
	stubSchemaProbe(t, "bd version 1.3.4 (Build: release/1.3.4@1a2b3c)", nil, map[string]string{
		"/srv/city":          bd13ProxiedNewerBDOpened,
		"/srv/rigs/frontend": bd13ProxiedNewerBDOpened,
	})
	stubSchemaScopeProxied(t, map[string]bool{"/srv/city": true})
	res := probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	var states []string
	for _, s := range res.Scopes {
		states = append(states, s.Label()+"="+string(s.State))
	}
	if got := strings.Join(states, ","); got != "city=ahead,frontend=unknown,backend=current" {
		t.Fatalf("states = %s", got)
	}
	if c := res.Scopes[0]; !c.OpenedByNewerBD {
		t.Fatalf("city = %+v, want opened by a newer bd", c)
	}
	if b := res.blocking(); len(b) != 1 || b[0].Label() != "city" {
		t.Fatalf("blocking = %+v, want only the city", b)
	}

	stubSchemaProbe(t, "bd version 1.4.0 (x)", nil, map[string]string{"/srv/city": bd13ProxiedNewerBDOpened})
	stubSchemaScopeProxied(t, map[string]bool{"/srv/city": true})
	res = probeCitySchemaStates("/srv/city", twoRigCity(), schemaProbeOptions{})
	if res.Scopes[0].State != schemaUnknown || len(res.blocking()) != 0 {
		t.Fatalf("bd 1.4: city = %+v, want unknown and no block", res.Scopes[0])
	}
}

func openedByNewerBDProbe(cityPath string) schemaProbeResult {
	return schemaProbeResult{BDVersion: "1.3.4", Probed: true, AheadOnly: true, Scopes: []scopeSchemaState{
		{Kind: "city", Root: cityPath, CityPath: cityPath, State: schemaAhead, OpenedByNewerBD: true},
		{Kind: "rig", Name: "docs", Root: "/srv/docs", CityPath: cityPath, State: schemaCurrent},
	}}
}

// gc start refuses with the store-ahead remedy, and names the scope without
// inventing schema versions it never read.
func TestRefuseStartForStoreOpenedByNewerBD(t *testing.T) {
	stubStartSchemaProbe(t, openedByNewerBDProbe("/srv/city"))
	var stderr bytes.Buffer
	if !refuseStartForPendingMigration("/srv/city", &stderr, false) {
		t.Fatal("a proxied store a newer bd opened must refuse the start under bd 1.3")
	}
	text := stderr.String()
	for _, want := range []string{
		"city  /srv/city   a newer bd has opened this store; bd 1.3.4 cannot open it",
		storeAheadRemedy,
		"gc start: refusing to start",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("stderr missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "v0") {
		t.Fatalf("guidance invents a schema version:\n%s", text)
	}
}

func TestBeadsSchemaMigrationDoctorReportOpenedByNewerBD(t *testing.T) {
	rep := beadsSchemaMigrationReport("/srv/city", openedByNewerBDProbe("/srv/city"))
	res := doctor.NewBeadsSchemaMigrationCheck(func() (doctor.BeadsSchemaMigrationReport, error) { return rep, nil }).Run(&doctor.CheckContext{})
	if res.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error: %+v", res.Status, res)
	}
	if !strings.Contains(res.Message, "needs bd >= 1.4") || strings.Contains(res.Message, "v0") {
		t.Fatalf("message = %q", res.Message)
	}
	if !strings.Contains(res.FixHint, storeAheadRemedy) {
		t.Fatalf("fix hint = %q, want the ahead remedy", res.FixHint)
	}
}

// The supervisor classifies the login refusal as store-ahead (the 60s class)
// only for a proxied scope with bd 1.3.x on PATH.
func TestReconcileCitiesStoreOpenedByNewerBDRetriesEveryMinute(t *testing.T) {
	tests := []struct {
		name      string
		series    string
		proxied   bool
		wantAhead bool
	}{
		{"proxied, bd 1.3", "1.3", true, true},
		{"not proxied, bd 1.3", "1.3", false, false},
		{"proxied, bd 1.4", "1.4", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg, cityPath := newWedgedInitCity(t)
			cr := newCityRegistry()
			key := canonicalTestPath(cityPath)
			fp := bdBinaryFingerprint{Path: "/usr/bin/bd", Size: 1, ModTime: time.Unix(1700000000, 0)}
			stubSupervisorBDFingerprint(t, &fp)
			stubInitFailureStoreContext(t, tt.series, tt.proxied)
			stubSupervisorPrepare(t, func(int) error {
				return errors.New("beads lifecycle: " + bd13ProxiedNewerBDOpenedInit)
			})
			var stdout, stderr bytes.Buffer
			before := time.Now()
			reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
			rec := initFailureRecordFor(cr, key)
			if rec == nil {
				t.Fatalf("no init failure record (stderr: %s)", stderr.String())
			}
			wait := rec.backoff.Sub(before)
			gotAhead := wait > migrationPendingRetryInterval-5*time.Second && wait < migrationPendingRetryInterval+5*time.Second
			if gotAhead != tt.wantAhead {
				t.Fatalf("backoff = %s, want store-ahead class %v (stderr: %s)", wait, tt.wantAhead, stderr.String())
			}
			if tt.wantAhead && !strings.Contains(stderr.String(), storeAheadRemedy) {
				t.Fatalf("store-ahead log missing the remedy:\n%s", stderr.String())
			}
			if tt.wantAhead && classifyInitFailureMessage(rec.lastError) != initFailureStoreAhead {
				t.Fatalf("recorded message %q does not re-classify as store-ahead", rec.lastError)
			}
		})
	}
}

// The supervisor reads the scope an init failure names from the lifecycle's
// own wraps, with the parser the migration_pending event uses: the named
// scope's topology decides, and a failure that names no listed scope falls
// back to whether any scope of the city is proxied.
func TestInitFailureScopeProxiedReadsTheNamedScope(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`[workspace]
name = "demo"

[[rigs]]
name = "frontend"
path = "frontend"
prefix = "fe"

[[rigs]]
name = "my rig"
path = "my-rig"
prefix = "mr"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	oldEligible, oldGC := schemaMigrationScopeEligible, schemaScopeOnGCManagedServer
	schemaMigrationScopeEligible = func(string, string) bool { return true }
	schemaScopeOnGCManagedServer = func(string, *config.City, string) bool { return false }
	t.Cleanup(func() { schemaMigrationScopeEligible, schemaScopeOnGCManagedServer = oldEligible, oldGC })
	stubSchemaScopeProxied(t, map[string]bool{filepath.Join(cityPath, "my-rig"): true})

	cause := errors.New(bd13ProxiedNewerBDOpened)
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"the city", initCityBeadsError(cause), false},
		{"a rig on another transport", initRigBeadsError("frontend", cause), false},
		{"a proxied rig", initRigBeadsError("my rig", cause), true},
		{"a rig gc no longer lists: any proxied scope", initRigBeadsError("gone", cause), true},
		{"no scope named: any proxied scope", cause, true},
	} {
		msg := fmt.Sprintf("init: %v", fmt.Errorf("beads lifecycle: %w", tt.err))
		if got := initFailureScopeProxied(cityPath, msg); got != tt.want {
			t.Errorf("%s: initFailureScopeProxied = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func stubSchemaScopeProxied(t *testing.T, proxied map[string]bool) {
	t.Helper()
	old := schemaScopeProxied
	schemaScopeProxied = func(_, root string) bool { return proxied[root] }
	t.Cleanup(func() { schemaScopeProxied = old })
}

func stubInitFailureStoreContext(t *testing.T, series string, proxied bool) {
	t.Helper()
	oldSeries, oldProxied := initFailureBDSeries, initFailureScopeProxied
	initFailureBDSeries = func(string) string { return series }
	initFailureScopeProxied = func(string, string) bool { return proxied }
	t.Cleanup(func() { initFailureBDSeries, initFailureScopeProxied = oldSeries, oldProxied })
}
