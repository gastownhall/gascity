package doctor

import (
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// With bd 1.4 on PATH, or a store migrated past the linked beads library, the
// bridge release deliberately serves the scope through the bd CLI. doctor must
// show that as the healthy, expected state rather than a degraded fallback,
// while every other fallback keeps its warning.
func TestBeadsStoreCheck_ExpectedBdCLIFallbackIsOK(t *testing.T) {
	for _, tc := range []struct {
		gate   string
		reason string
	}{
		{gate: "bd_series", reason: "bd 1.4.x is a newer release series than this gc's linked beads library v1.3.2; gc uses the bd CLI for this scope"},
		{gate: "schema_compat", reason: "database main-lane schema is v74, ahead of the linked beads library's v66 (schema skew); gc uses the bd CLI"},
		{gate: beads.BeadsGateSchemaSkew, reason: "schema version mismatch: database is at v74, binary knows up to v66 (8 migrations ahead)"},
	} {
		t.Run(tc.gate, func(t *testing.T) {
			dir := setupCity(t, "[workspace]\nname = \"test\"\n\n[beads]\nprovider = \"file\"\n")
			spy := &spyPingStore{pingFunc: func() error { return nil }}
			c := NewBeadsStoreCheck(dir, func(_ string) (beads.StoreOpenResult, error) {
				return beads.StoreOpenResult{
					Store: spy,
					Diagnostic: beads.BeadsDiagnostic{
						Store:            beads.BeadsStoreNameBdStore,
						PreflightGate:    tc.gate,
						PreflightReason:  tc.reason,
						ExpectedFallback: true,
					},
				}, nil
			})
			r := c.Run(&CheckContext{})
			if r.Status != StatusOK {
				t.Fatalf("status = %d, want OK; msg = %s", r.Status, r.Message)
			}
			if want := "beads store on the bd CLI (expected: " + tc.reason + ")"; r.Message != want {
				t.Fatalf("message = %q, want %q", r.Message, want)
			}
			if r.FixHint != "" {
				t.Fatalf("FixHint = %q, want none for an expected state", r.FixHint)
			}
		})
	}
}

// The flag, not the gate name, decides: a bd_series WARN (bd version not
// readable) and the BD_IGNORE_SCHEMA_SKEW refusal are not the expected bridge
// state and keep the warning, as does the ordinary native_open catch-all.
func TestBeadsStoreCheck_UnexpectedFallbacksStillWarn(t *testing.T) {
	for _, gate := range []string{"bd_series", beads.BeadsGateIgnoreSchemaSkewEnv, "native_open"} {
		t.Run(gate, func(t *testing.T) {
			dir := setupCity(t, "[workspace]\nname = \"test\"\n\n[beads]\nprovider = \"file\"\n")
			spy := &spyPingStore{pingFunc: func() error { return nil }}
			c := NewBeadsStoreCheck(dir, func(_ string) (beads.StoreOpenResult, error) {
				return beads.StoreOpenResult{
					Store: spy,
					Diagnostic: beads.BeadsDiagnostic{
						Store:           beads.BeadsStoreNameBdStore,
						PreflightGate:   gate,
						PreflightReason: "some reason",
					},
				}, nil
			})
			r := c.Run(&CheckContext{})
			if r.Status != StatusWarning {
				t.Fatalf("status = %d, want Warning; msg = %s", r.Status, r.Message)
			}
			if !strings.Contains(r.Message, "gate="+gate) {
				t.Fatalf("message = %q, want it to name gate %s", r.Message, gate)
			}
		})
	}
}
