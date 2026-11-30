package dispatch

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// compiledScopedSimpleRalphFormula is the gastownhall/gascity#4862 shape: a
// childless ralph step that is an abort_scope member of a scope body.
const compiledScopedSimpleRalphFormula = `formula = "scoped-simple-ralph-bare-close"
version = 2
contract = "graph.v2"

[[steps]]
id = "body"
title = "Workflow body"
needs = ["ensure-ci-green"]
metadata = { "gc.kind" = "scope", "gc.scope_role" = "body", "gc.scope_name" = "worktree" }

[[steps]]
id = "ensure-ci-green"
title = "Ensure CI green"
metadata = { "gc.scope_ref" = "body", "gc.scope_role" = "member", "gc.on_fail" = "abort_scope" }

[steps.ralph]
max_attempts = 3

[steps.ralph.check]
mode = "exec"
path = "` + ralphHardFailCheckScript + `"
timeout = "30s"
`

// TestCompiledScopedSimpleRalphBareCloseAfterRedThenGreenPasses pins
// gastownhall/gascity#4862: the check fails the first iterations and then
// passes, and the worker closes each iteration bare (no gc.outcome). Every
// stage succeeded, so the ralph control, the scope body and the workflow root
// must all close pass. When the check never passes, the control fails and the
// body must not pass: the attempt exemption does not swallow a real failure. A
// childless ralph has no compile-time retry attempt to link, so only the
// unlinked fixture shape applies.
func TestCompiledScopedSimpleRalphBareCloseAfterRedThenGreenPasses(t *testing.T) {
	t.Parallel()
	bareClose := func(string, int) map[string]string { return map[string]string{} }
	cases := []struct {
		name          string
		checkPassFrom int
		greenAt       int // 0: the check never passes within max_attempts
	}{
		{name: "red-green", checkPassFrom: 2, greenAt: 2},
		{name: "red-red-green", checkPassFrom: 3, greenAt: 3},
		{name: "never-green", checkPassFrom: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			city := newCompiledRalphCity(t, "scoped-simple-ralph-bare-close", compiledScopedSimpleRalphFormula, tc.checkPassFrom)
			fx := buildCompiledRalphFixture(t, identityStore, city, shapeUnlinked, bareClose)
			serveCompiledRalph(t, fx)
			ledger := snapshotLedger(t, fx.ledger)
			t.Cleanup(func() {
				if t.Failed() {
					for _, b := range ledger {
						t.Logf("ledger: %s", b)
					}
				}
			})

			if !ledgerHasRefContaining(ledger, "ensure-ci-green.iteration.2") {
				t.Fatalf("loop never spawned iteration 2; the red-first path was not exercised")
			}
			ralph := ledgerBeadByRefSuffix(t, ledger, ".ensure-ci-green")
			body := ledgerBeadByRefSuffix(t, ledger, ".body")
			if tc.greenAt == 0 {
				if ralph.Status != "closed" || ralph.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
					t.Fatalf("ralph control status=%s outcome=%q, want closed/fail when the check never passes",
						ralph.Status, ralph.Metadata[beadmeta.OutcomeMetadataKey])
				}
				if got := body.Metadata[beadmeta.OutcomeMetadataKey]; got == beadmeta.OutcomePass {
					t.Fatalf("scope body gc.outcome = pass after the ralph member exhausted its attempts")
				}
				requireClosedWithOutcome(t, ledger, 0, fx.rootID, beadmeta.OutcomeFail)
				return
			}
			if ralph.Status != "closed" || ralph.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
				t.Fatalf("ralph control status=%s outcome=%q, want closed/pass", ralph.Status, ralph.Metadata[beadmeta.OutcomeMetadataKey])
			}
			if body.Status != "closed" || body.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
				t.Errorf("scope body status=%s outcome=%q, want closed/pass after a passing red-first run",
					body.Status, body.Metadata[beadmeta.OutcomeMetadataKey])
			}
			requireClosedWithOutcome(t, ledger, 0, fx.rootID, beadmeta.OutcomePass)
		})
	}
}
