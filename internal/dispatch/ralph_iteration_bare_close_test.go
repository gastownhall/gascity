package dispatch

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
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
			for n := 2; n <= tc.greenAt; n++ {
				requireExemptRalphIterationRoot(t, fx, ledger, ralph, n)
			}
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

// requireExemptRalphIterationRoot asserts that the runtime-spawned iteration n
// of a childless ralph is the attach-path attempt root (spawnNextAttempt ->
// buildAttemptRecipe -> molecule.Attach): a bare-closed task carrying the
// inherited gc.on_fail=abort_scope, stamped with gc.logical_bead_id and
// gc.control_for naming its control, recognized by isRetryAttemptSubject, and
// accompanied by its own iteration scope-check.
func requireExemptRalphIterationRoot(t *testing.T, fx compiledRalphFixture, ledger []ledgerBead, control ledgerBead, n int) {
	t.Helper()
	ref := fmt.Sprintf(".ensure-ci-green.iteration.%d", n)
	it := ledgerBeadByRefSuffix(t, ledger, ref)
	want := map[string]string{
		beadmeta.KindMetadataKey:          beadmeta.KindTask,
		beadmeta.AttemptMetadataKey:       strconv.Itoa(n),
		beadmeta.OnFailMetadataKey:        "abort_scope",
		beadmeta.OutcomeMetadataKey:       "",
		beadmeta.ControlForMetadataKey:    control.ID,
		beadmeta.LogicalBeadIDMetadataKey: control.ID,
	}
	for key, value := range want {
		if got := it.Metadata[key]; got != value {
			t.Errorf("iteration %d %s = %q, want %q", n, key, got, value)
		}
	}
	if it.Status != "closed" {
		t.Errorf("iteration %d status = %s, want closed", n, it.Status)
	}
	raw, err := fx.store.Get(it.rawID)
	if err != nil {
		t.Fatalf("getting iteration %d bead %s: %v", n, it.rawID, err)
	}
	if !isRetryAttemptSubject(raw) {
		t.Errorf("isRetryAttemptSubject(iteration %d) = false, want true", n)
	}
	if beadOutcomeFailed(raw) {
		t.Errorf("beadOutcomeFailed(bare-closed iteration %d) = true, want false", n)
	}
	ledgerBeadByRefSuffix(t, ledger, ref+"-scope-check")
}

// TestRalphBodyMemberWithoutLogicalIDStaysFailClosed pins the edge of the
// #4862 exemption: a ralph body member carries gc.attempt and
// gc.on_fail=abort_scope but no gc.logical_bead_id, so a bare close or an
// explicit gc.outcome=fail is still a scope-aborting failure.
func TestRalphBodyMemberWithoutLogicalIDStaysFailClosed(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"", beadmeta.OutcomeFail} {
		t.Run(fmt.Sprintf("outcome=%q", outcome), func(t *testing.T) {
			t.Parallel()
			meta := ralphBodyMemberMeta()
			delete(meta, beadmeta.OutcomeMetadataKey)
			if outcome != "" {
				meta[beadmeta.OutcomeMetadataKey] = outcome
			}
			member := beads.Bead{ID: "ga-member-1", Status: "closed", Metadata: meta}
			if isRetryAttemptSubject(member) {
				t.Errorf("isRetryAttemptSubject(member without logical id) = true, want false")
			}
			if !beadOutcomeFailed(member) {
				t.Errorf("beadOutcomeFailed(member without logical id) = false, want true")
			}
		})
	}
}
