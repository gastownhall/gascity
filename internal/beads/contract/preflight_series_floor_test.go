package contract

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

// TestCheckSchemaCompatOptInNeverCrossesASeries pins PHASE3 P3-03's rule
// (OD-P3-1 (b)): beads.allow_schema_behind_migrate consents only to a
// migration WITHIN the linked beads series. A database whose main cursor is
// below the linked series' floor (SchemaSeriesFloor) would be migrated across
// a series, one-way, by the linked library; and a pinned bd of an older series
// than the library's would then refuse the store the library migrated. Either
// way the opt-in is inert and a behind schema FAILs, leaving the series
// migration to the operator's own `bd migrate schema`. A city that has not
// opted in is offered the opt-in only where it could apply (wantOptInOffer):
// never for a database the series rules refuse.
func TestCheckSchemaCompatOptInNeverCrossesASeries(t *testing.T) {
	tests := []struct {
		name           string
		main           int
		floor          int
		series         string
		bdVersion      string
		allowBehind    bool
		want           PreflightCheckState
		wantSummary    string
		wantOptInOffer bool
	}{
		{name: "behind within series + opt-in -> PASS", main: 65, floor: 64, series: "1.3", bdVersion: "1.3.4", allowBehind: true, want: PreflightCheckPass},
		{name: "behind within series, bd version unknown + opt-in -> PASS", main: 65, floor: 64, series: "1.3", bdVersion: "", allowBehind: true, want: PreflightCheckPass},
		{name: "behind within series, newer bd series + opt-in -> PASS", main: 65, floor: 64, series: "1.3", bdVersion: "1.4.0", allowBehind: true, want: PreflightCheckPass},
		{name: "behind across series + opt-in -> FAIL", main: 63, floor: 64, series: "1.3", bdVersion: "1.3.4", allowBehind: true, want: PreflightCheckFail, wantSummary: "below the linked beads series' floor 64"},
		{name: "behind across series, floor at ceiling + opt-in -> FAIL", main: 65, floor: 66, series: "1.3", bdVersion: "1.3.4", allowBehind: true, want: PreflightCheckFail, wantSummary: "below the linked beads series' floor 66"},
		{name: "older bd series + opt-in -> FAIL", main: 65, floor: 64, series: "1.3", bdVersion: "1.2.2", allowBehind: true, want: PreflightCheckFail, wantSummary: "bd 1.2.2 is of an older beads series than the linked library's 1.3"},
		{name: "older bd series (v-prefixed) + opt-in -> FAIL", main: 65, floor: 64, series: "1.3", bdVersion: "v1.2.2", allowBehind: true, want: PreflightCheckFail, wantSummary: "older beads series"},
		{name: "unset floor fails closed + opt-in -> FAIL", main: 65, floor: 0, series: "1.3", bdVersion: "1.3.4", allowBehind: true, want: PreflightCheckFail, wantSummary: "below the linked beads series' floor 66"},
		{name: "at ceiling, older bd series -> PASS (nothing to migrate)", main: 66, floor: 64, series: "1.3", bdVersion: "1.2.2", allowBehind: true, want: PreflightCheckPass},
		{name: "behind within series without opt-in -> FAIL offering the opt-in", main: 65, floor: 64, series: "1.3", bdVersion: "1.3.4", allowBehind: false, want: PreflightCheckFail, wantSummary: "needs an explicit opt-in", wantOptInOffer: true},
		{name: "behind within series, bd version unknown, without opt-in -> FAIL offering the opt-in", main: 65, floor: 64, series: "1.3", bdVersion: "", allowBehind: false, want: PreflightCheckFail, wantSummary: "needs an explicit opt-in", wantOptInOffer: true},
		{name: "behind across series without opt-in -> FAIL, never offering the opt-in", main: 63, floor: 64, series: "1.3", bdVersion: "1.3.4", allowBehind: false, want: PreflightCheckFail, wantSummary: "below the linked beads series' floor 64"},
		{name: "older bd series without opt-in -> FAIL, never offering the opt-in", main: 65, floor: 64, series: "1.3", bdVersion: "1.2.2", allowBehind: false, want: PreflightCheckFail, wantSummary: "bd 1.2.2 is of an older beads series than the linked library's 1.3"},
		{name: "unset floor fails closed without opt-in -> FAIL, never offering the opt-in", main: 65, floor: 0, series: "1.3", bdVersion: "1.3.4", allowBehind: false, want: PreflightCheckFail, wantSummary: "below the linked beads series' floor 66"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := PreflightChecker{
				SchemaLatestVersion:      66,
				SchemaSeriesFloor:        tt.floor,
				SchemaSeries:             tt.series,
				AllowSchemaBehindMigrate: func(string) bool { return tt.allowBehind },
				DatabaseSchemaCursors: func(string) (PreflightSchemaCursors, bool, error) {
					return PreflightSchemaCursors{Main: tt.main}, true, nil
				},
			}
			got := c.checkSchemaCompat("/city", tt.bdVersion)
			if got.State != tt.want {
				t.Fatalf("state = %q, want %q (summary: %q)", got.State, tt.want, got.Summary)
			}
			if tt.wantSummary != "" && !strings.Contains(got.Summary, tt.wantSummary) {
				t.Fatalf("summary = %q, want it to contain %q", got.Summary, tt.wantSummary)
			}
			if got.State != PreflightCheckFail {
				return
			}
			for _, remedy := range []string{"`bd migrate schema`", "`gc doctor --check bd-schema`"} {
				if !strings.Contains(got.Summary, remedy) {
					t.Errorf("summary = %q, want a behind verdict to name %s", got.Summary, remedy)
				}
			}
			if offered := strings.Contains(got.Summary, "allow_schema_behind_migrate = true"); offered != tt.wantOptInOffer {
				t.Errorf("summary offers the opt-in = %v, want %v: %q", offered, tt.wantOptInOffer, got.Summary)
			}
		})
	}
}

// TestPreflightNeverOffersTheOptInToABdOneFourCityAfterTheOneFiveLink is the
// shape every city still on bd 1.4 meets once gc links beads 1.5: its
// databases are at the 1.4 schema (v74/31), below the 1.5 series' floor
// (v75), and its pinned bd is of the 1.4 series. The native store stays off
// (BdStore serves the scope), and the reason gc records must not tell the
// operator to set beads.allow_schema_behind_migrate, which never migrates
// across a series: it says why the opt-in does not apply and names bd's
// consent step.
func TestPreflightNeverOffersTheOptInToABdOneFourCityAfterTheOneFiveLink(t *testing.T) {
	scope := "/city/rigs/legacy"
	fs := fsys.NewFake()
	fs.Dirs[filepath.Join(scope, ".beads")] = true
	fs.Files[filepath.Join(scope, ".beads", "metadata.json")] = []byte(`{
		"backend": "dolt",
		"dolt_mode": "server",
		"dolt_database": "legacy",
		"project_id": "gc-local"
	}`)
	checker := PreflightChecker{
		FS:                         fs,
		Provider:                   "bd",
		BeadsLibraryVersion:        "1.5.0-rc.1",
		SchemaLatestVersion:        75,
		SchemaLatestIgnoredVersion: 32,
		SchemaSeriesFloor:          75,
		SchemaSeries:               "1.5",
		BDContext: func(string) (PreflightBDContext, error) {
			return PreflightBDContext{Backend: "dolt", DoltMode: "server", BDVersion: "1.4.2"}, nil
		},
		DatabaseProjectID: func(string) (string, bool, error) {
			return "gc-local", true, nil
		},
		DatabaseSchemaCursors: func(string) (PreflightSchemaCursors, bool, error) {
			return PreflightSchemaCursors{Main: 74, Ignored: 31, IgnoredChecked: true}, true, nil
		},
	}

	result, err := checker.Check(scope)
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertPreflightVerdict(t, result, PreflightVerdictBlocked, false)
	assertCheckState(t, result, PreflightCheckVersionCompat, PreflightCheckFail)
	for _, want := range []string{"below the linked beads series' floor 75", "never migrates a database across a beads series", "`bd migrate schema`", "`gc doctor --check bd-schema`"} {
		if !strings.Contains(result.FallbackReason, want) {
			t.Errorf("FallbackReason = %q, want it to contain %q", result.FallbackReason, want)
		}
	}
	for _, offer := range []string{"allow_schema_behind_migrate = true", "GC_BEADS_ALLOW_SCHEMA_BEHIND_MIGRATE=1", "needs an explicit opt-in"} {
		if strings.Contains(result.FallbackReason, offer) {
			t.Errorf("FallbackReason = %q offers the opt-in (%q), which never migrates across a series", result.FallbackReason, offer)
		}
	}
}

// TestCheckSchemaCompatSeriesFallsBackToTheLinkedLibrary: with no stated
// series the bd-series rule reads the linked library's own release, and an
// unconfirmable library (a source build) leaves only the cursor rule.
func TestCheckSchemaCompatSeriesFallsBackToTheLinkedLibrary(t *testing.T) {
	for _, tt := range []struct {
		name       string
		libVersion string
		want       PreflightCheckState
	}{
		{name: "released library 1.3.4, bd 1.2.2 -> FAIL", libVersion: "1.3.4", want: PreflightCheckFail},
		{name: "source build, bd 1.2.2 -> cursor rule alone -> PASS", libVersion: "(devel)", want: PreflightCheckPass},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := PreflightChecker{
				BeadsLibraryVersion:      tt.libVersion,
				SchemaLatestVersion:      66,
				SchemaSeriesFloor:        64,
				AllowSchemaBehindMigrate: func(string) bool { return true },
				DatabaseSchemaCursors: func(string) (PreflightSchemaCursors, bool, error) {
					return PreflightSchemaCursors{Main: 65}, true, nil
				},
			}
			if got := c.checkSchemaCompat("/city", "1.2.2"); got.State != tt.want {
				t.Fatalf("state = %q, want %q (summary: %q)", got.State, tt.want, got.Summary)
			}
		})
	}
}

// TestPreflightBlocksOnOptInWithAnOlderBDSeries is the Check()-level shape of
// the bd-series rule: the bd version Check reads from `bd context` reaches
// checkSchemaCompat, so an opted-in city whose pinned bd is of an older series
// than the linked library stays on BdStore rather than letting the library
// migrate the store out from under that bd.
func TestPreflightBlocksOnOptInWithAnOlderBDSeries(t *testing.T) {
	scope := "/city/rigs/legacy"
	fs := fsys.NewFake()
	fs.Dirs[filepath.Join(scope, ".beads")] = true
	fs.Files[filepath.Join(scope, ".beads", "metadata.json")] = []byte(`{
		"backend": "dolt",
		"dolt_mode": "server",
		"dolt_database": "legacy",
		"project_id": "gc-local"
	}`)
	checker := PreflightChecker{
		FS:                  fs,
		Provider:            "bd",
		BeadsLibraryVersion: "1.3.1",
		SchemaLatestVersion: 66,
		SchemaSeriesFloor:   64,
		SchemaSeries:        "1.3",
		BDContext: func(string) (PreflightBDContext, error) {
			return PreflightBDContext{Backend: "dolt", DoltMode: "server", BDVersion: "1.2.2"}, nil
		},
		DatabaseProjectID: func(string) (string, bool, error) {
			return "gc-local", true, nil
		},
		DatabaseSchemaCursors: func(string) (PreflightSchemaCursors, bool, error) {
			return PreflightSchemaCursors{Main: 65}, true, nil
		},
		AllowSchemaBehindMigrate: func(string) bool { return true },
	}

	result, err := checker.Check(scope)
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertPreflightVerdict(t, result, PreflightVerdictBlocked, false)
	assertCheckState(t, result, PreflightCheckVersionCompat, PreflightCheckFail)
	if !strings.Contains(result.FallbackReason, "older beads series") {
		t.Errorf("FallbackReason = %q, want it to say the pinned bd is of an older beads series", result.FallbackReason)
	}
}

// TestCheckSchemaCompatDeferredEndpointNeverCarriesAnUncheckedOptIn pins that
// the opt-in's consent rests on a series check that actually ran (PHASE3
// P3-03). An external endpoint whose cursor probe cannot read the database
// defers the schema to native open, where beads' own shared/remote migrate
// gate refuses a behind database, but only while gc withholds that gate's
// consent. An opted-in city's open carries it (BD_ALLOW_REMOTE_MIGRATE), so a
// deferral PASS would hand the linked library consent that neither series rule
// had checked: the opted-in deferral WARNs instead, and the scope stays on bd.
// Without the opt-in the deferral still PASSes, and a local endpoint's failed
// probe still WARNs as before.
func TestCheckSchemaCompatDeferredEndpointNeverCarriesAnUncheckedOptIn(t *testing.T) {
	accessDenied := func(string) (PreflightSchemaCursors, bool, error) {
		return PreflightSchemaCursors{}, false, errors.New("Error 1045 (28000): Access denied for user 'root'")
	}
	noEndpoint := func(string) (PreflightSchemaCursors, bool, error) {
		return PreflightSchemaCursors{}, false, nil
	}
	for _, tt := range []struct {
		name        string
		cursors     func(string) (PreflightSchemaCursors, bool, error)
		deferred    bool
		allowBehind bool
		want        PreflightCheckState
		wantSummary string
	}{
		{name: "deferred external endpoint, probe refused + opt-in -> WARN", cursors: accessDenied, deferred: true, allowBehind: true, want: PreflightCheckWarn, wantSummary: "beads.allow_schema_behind_migrate cannot be checked against the linked beads series"},
		{name: "deferred external endpoint, nothing read + opt-in -> WARN", cursors: noEndpoint, deferred: true, allowBehind: true, want: PreflightCheckWarn, wantSummary: "beads.allow_schema_behind_migrate cannot be checked against the linked beads series"},
		{name: "deferred external endpoint without opt-in -> PASS (deferred)", cursors: accessDenied, deferred: true, allowBehind: false, want: PreflightCheckPass, wantSummary: "deferred to native-open verification"},
		{name: "local endpoint, probe refused + opt-in -> WARN as before", cursors: accessDenied, deferred: false, allowBehind: true, want: PreflightCheckWarn, wantSummary: "database schema could not be confirmed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := PreflightChecker{
				SchemaLatestVersion:       66,
				SchemaSeriesFloor:         66,
				SchemaSeries:              "1.3",
				AllowSchemaBehindMigrate:  func(string) bool { return tt.allowBehind },
				DeferIdentityToNativeOpen: func(string) bool { return tt.deferred },
				DatabaseSchemaCursors:     tt.cursors,
			}
			got := c.checkSchemaCompat("/city", "1.2.2")
			if got.State != tt.want {
				t.Fatalf("state = %q, want %q (summary: %q)", got.State, tt.want, got.Summary)
			}
			if !strings.Contains(got.Summary, tt.wantSummary) {
				t.Fatalf("summary = %q, want it to contain %q", got.Summary, tt.wantSummary)
			}
			if tt.deferred && tt.allowBehind && !strings.Contains(got.Summary, "`bd migrate schema`") {
				t.Errorf("summary = %q, want the unchecked opt-in to name the operator's `bd migrate schema`", got.Summary)
			}
		})
	}
}

// TestPreflightKeepsAnOptedInExternalEndpointWithAnUnreadableSchemaOnBd is the
// Check()-level shape of the same rule: an opted-in city whose external
// endpoint defers both identity and schema to native open is not
// native-eligible, because the open would carry migrate consent that no series
// check stood behind. The same scope without the opt-in stays eligible
// (TestPreflightDefersIdentityToNativeOpenForExternalEndpoint).
func TestPreflightKeepsAnOptedInExternalEndpointWithAnUnreadableSchemaOnBd(t *testing.T) {
	scope := "/city"
	checker := testPreflightChecker(preflightMetadataJSON(`{
		"backend": "dolt",
		"dolt_mode": "server",
		"dolt_database": "bd_prj_c069247fbac36e2b",
		"project_id": "prj_c069247fbac36e2b"
	}`), PreflightBDContext{Backend: "dolt", DoltMode: "server"}, "")
	checker.DatabaseProjectID = func(string) (string, bool, error) {
		return "", false, errors.New("dial hosted gateway: access denied")
	}
	checker.DatabaseSchemaCursors = func(string) (PreflightSchemaCursors, bool, error) {
		return PreflightSchemaCursors{}, false, errors.New("dial hosted gateway: access denied")
	}
	checker.DeferIdentityToNativeOpen = func(string) bool { return true }
	checker.AllowSchemaBehindMigrate = func(string) bool { return true }

	result, err := checker.Check(scope)
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertPreflightVerdict(t, result, PreflightVerdictDegraded, false)
	assertCheckState(t, result, PreflightCheckIdentityMatch, PreflightCheckPass)
	assertCheckState(t, result, PreflightCheckVersionCompat, PreflightCheckWarn)
	if result.Fallback != PreflightFallbackBdStore {
		t.Errorf("Fallback = %q, want %q", result.Fallback, PreflightFallbackBdStore)
	}
	if !strings.Contains(result.FallbackReason, "beads.allow_schema_behind_migrate cannot be checked") {
		t.Errorf("FallbackReason = %q, want it to say the opt-in cannot be checked on this endpoint", result.FallbackReason)
	}
}
