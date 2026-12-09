package doctor

import (
	"errors"
	"strings"
	"testing"
)

func runSchemaMigrationCheck(rep BeadsSchemaMigrationReport, err error) *CheckResult {
	return NewBeadsSchemaMigrationCheck(func() (BeadsSchemaMigrationReport, error) { return rep, err }).Run(&CheckContext{})
}

func TestBeadsSchemaMigrationCheckRows(t *testing.T) {
	guidance := "gc: bd 1.4.0 is installed, and these beads stores still use the bd 1.3 schema.\n\n" +
		"  city  /c   schema v66 -> v74   cd /c && bd migrate schema\n" +
		"  rig frontend  /r/fe   schema v66 -> v74   cd /r/fe && bd migrate schema\n"
	tests := []struct {
		name        string
		rep         BeadsSchemaMigrationReport
		err         error
		wantStatus  CheckStatus
		wantMessage []string
		wantDetail  string
	}{
		{
			name:        "bd out of range: nothing to check",
			rep:         BeadsSchemaMigrationReport{BDVersion: "1.5.0"},
			wantStatus:  StatusOK,
			wantMessage: []string{"bd 1.5.0: no bd 1.4 schema migration applies"},
		},
		{
			name: "pending on city and rig",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.4.0", Probed: true, Guidance: guidance, Scopes: []BeadsSchemaScope{
				{Label: "city", State: "pending", DBVersion: 66, BinaryVersion: 74},
				{Label: "frontend", State: "pending", DBVersion: 66, BinaryVersion: 74},
			}},
			wantStatus:  StatusError,
			wantMessage: []string{"migration pending", "city, rig frontend", "v66 -> v74", "one-way"},
			wantDetail:  "rig frontend  /r/fe   schema v66 -> v74   cd /r/fe && bd migrate schema",
		},
		{
			name: "ahead",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.3.4", Probed: true, Scopes: []BeadsSchemaScope{
				{Label: "city", State: "ahead", DBVersion: 74, BinaryVersion: 66},
			}},
			wantStatus:  StatusError,
			wantMessage: []string{"city is at schema v74", "needs bd >= 1.4"},
		},
		{
			name: "bd 1.3 ahead on city and rig",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.3.4", Probed: true, AheadOnly: true, Guidance: "  city  /c   schema v74, bd 1.3.4 knows up to v66\nstore needs bd >= 1.4; install bd 1.4.x\n", Scopes: []BeadsSchemaScope{
				{Label: "city", State: "ahead", DBVersion: 74, BinaryVersion: 66},
				{Label: "frontend", State: "ahead", DBVersion: 74, BinaryVersion: 66},
			}},
			wantStatus:  StatusError,
			wantMessage: []string{"city, rig frontend", "needs bd >= 1.4"},
			wantDetail:  "store needs bd >= 1.4; install bd 1.4.x",
		},
		{
			name: "bd 1.3 stores readable",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.3.4", Probed: true, AheadOnly: true, Scopes: []BeadsSchemaScope{
				{Label: "city", State: "current"}, {Label: "frontend", State: "current"},
			}},
			wantStatus:  StatusOK,
			wantMessage: []string{"bd 1.3.4: no checked beads store is ahead of it"},
		},
		{
			// A stopped bd 1.3 city is not a warning: gc start reads every
			// store bd 1.3.x checks before it starts.
			name: "bd 1.3 stopped store not checked",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.3.4", Probed: true, AheadOnly: true, Scopes: []BeadsSchemaScope{
				{Label: "city", State: "not_checked", Detail: StoreNotRunningMessage},
				{Label: "frontend", State: "current"},
			}},
			wantStatus:  StatusOK,
			wantMessage: []string{"bd 1.3.4: no checked beads store is ahead of it", "(city: " + StoreNotRunningMessage + ")"},
		},
		{
			// The OK speaks for the checked stores only, and names every
			// scope it skipped next to its own reason.
			name: "bd 1.3 stores not checked for different reasons",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.3.4", Probed: true, AheadOnly: true, Scopes: []BeadsSchemaScope{
				{Label: "city", State: "not_checked", Detail: StoreNotRunningMessage + " (gc-managed Dolt server; the city is stopped)"},
				{Label: "frontend", State: "not_checked", Detail: StoreNotRunningMessage},
				{Label: "backend", State: "not_checked", Detail: StoreNotRunningMessage + " (gc-managed Dolt server; the city is stopped)"},
				{Label: "docs", State: "current"},
			}},
			wantStatus: StatusOK,
			wantMessage: []string{
				"bd 1.3.4: no checked beads store is ahead of it",
				"(city, rig backend: " + StoreNotRunningMessage + " (gc-managed Dolt server; the city is stopped); rig frontend: " + StoreNotRunningMessage + ")",
			},
		},
		{
			name: "bd 1.3 unreadable",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.3.4", Probed: true, AheadOnly: true, Scopes: []BeadsSchemaScope{
				{Label: "city", State: "unknown", Detail: "timed out"},
			}},
			wantStatus:  StatusWarning,
			wantMessage: []string{"could not read the schema of city"},
			wantDetail:  "city: timed out",
		},
		{
			// bd 1.3.x opens a proxied store a newer bd migrated, so an
			// unread schema cursor is an error: gc start refuses it.
			name: "bd 1.3 proxied schema cursor unread",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.3.4", Probed: true, AheadOnly: true, Scopes: []BeadsSchemaScope{
				{Label: "city", State: "current"},
				{Label: "frontend", State: "unverified", Detail: "unreadable schema cursor: (0 rows)"},
			}},
			wantStatus:  StatusError,
			wantMessage: []string{"could not read the schema of rig frontend", "gc start refuses"},
			wantDetail:  "frontend: unreadable schema cursor: (0 rows)",
		},
		{
			name: "stopped store not checked",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.4.0", Probed: true, Scopes: []BeadsSchemaScope{
				{Label: "city", State: "not_checked", Detail: StoreNotRunningMessage},
				{Label: "frontend", State: "not_checked", Detail: StoreNotRunningMessage},
			}},
			wantStatus:  StatusWarning,
			wantMessage: []string{"not checked for city, rig frontend", StoreNotRunningMessage, "gc start"},
		},
		{
			name: "unreadable",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.4.0", Probed: true, Scopes: []BeadsSchemaScope{
				{Label: "city", State: "current"},
				{Label: "frontend", State: "unknown", Detail: "Dolt server unreachable"},
			}},
			wantStatus:  StatusWarning,
			wantMessage: []string{"could not read the schema of rig frontend"},
			wantDetail:  "frontend: Dolt server unreachable",
		},
		{
			name: "all current",
			rep: BeadsSchemaMigrationReport{BDVersion: "1.4.0", Probed: true, Scopes: []BeadsSchemaScope{
				{Label: "city", State: "current"}, {Label: "frontend", State: "current"},
			}},
			wantStatus:  StatusOK,
			wantMessage: []string{"all 2 beads stores use the bd 1.4 schema"},
		},
		{
			name:        "probe error",
			err:         errors.New("boom"),
			wantStatus:  StatusWarning,
			wantMessage: []string{"could not check beads store schemas: boom"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := runSchemaMigrationCheck(tt.rep, tt.err)
			if res.Name != "beads-schema-migration" {
				t.Fatalf("Name = %q", res.Name)
			}
			if res.Status != tt.wantStatus {
				t.Fatalf("status = %v, want %v: %+v", res.Status, tt.wantStatus, res)
			}
			for _, want := range tt.wantMessage {
				if !strings.Contains(res.Message, want) {
					t.Fatalf("message %q missing %q", res.Message, want)
				}
			}
			if tt.wantDetail != "" {
				found := false
				for _, d := range res.Details {
					if strings.Contains(d, tt.wantDetail) {
						found = true
					}
				}
				if !found {
					t.Fatalf("details %q missing %q", res.Details, tt.wantDetail)
				}
			}
		})
	}
}

func TestBeadsSchemaMigrationCheckNeverFixes(t *testing.T) {
	c := NewBeadsSchemaMigrationCheck(nil)
	if c.CanFix() || c.WarmupEligible() {
		t.Fatal("gc never migrates a store, and the probe runs bd: not fixable, not warmup")
	}
}
