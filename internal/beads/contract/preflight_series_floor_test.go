package contract

import (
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
// migration to the operator's own `bd migrate schema`.
func TestCheckSchemaCompatOptInNeverCrossesASeries(t *testing.T) {
	tests := []struct {
		name        string
		main        int
		floor       int
		series      string
		bdVersion   string
		allowBehind bool
		want        PreflightCheckState
		wantSummary string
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
		{name: "behind across series without opt-in -> FAIL as before", main: 63, floor: 64, series: "1.3", bdVersion: "1.3.4", allowBehind: false, want: PreflightCheckFail, wantSummary: "needs an explicit opt-in"},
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
			if tt.allowBehind && got.State == PreflightCheckFail && !strings.Contains(got.Summary, "`bd migrate schema`") {
				t.Errorf("summary = %q, want a refused opt-in to name the operator's `bd migrate schema`", got.Summary)
			}
		})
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
