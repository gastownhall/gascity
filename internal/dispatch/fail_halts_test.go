package dispatch

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// failHaltsPred describes one direct needs predecessor of the step under test.
type failHaltsPred struct {
	// root selects the predecessor's workflow: "" is the step's own workflow,
	// "other" another workflow, "self" the root bead itself, and "missing" a
	// dependency on an id the store cannot resolve.
	root   string
	status string
	meta   map[string]string
}

func closedPred(meta map[string]string) failHaltsPred {
	return failHaltsPred{status: "closed", meta: meta}
}

// failHaltsFixture builds a workflow root holding one step that needs preds,
// in order, and returns the store, the step and the predecessor ids.
func failHaltsFixture(t *testing.T, preds []failHaltsPred) (*beads.MemStore, beads.Bead, []string) {
	t.Helper()
	store := beads.NewMemStore()
	root := mustCreateWorkflowBead(t, store, beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
		"gc.kind": "workflow", "gc.formula_contract": "graph.v2",
	}})
	other := mustCreateWorkflowBead(t, store, beads.Bead{Title: "other workflow", Type: "task", Metadata: map[string]string{
		"gc.kind": "workflow", "gc.formula_contract": "graph.v2",
	}})
	step := mustCreateWorkflowBead(t, store, beads.Bead{Title: "step", Type: "task", Metadata: map[string]string{
		"gc.root_bead_id": root.ID,
	}})
	ids := make([]string, 0, len(preds))
	for _, pred := range preds {
		var id string
		switch pred.root {
		case "self":
			id = root.ID
		case "missing":
			id = "gc-missing"
		default:
			meta := map[string]string{"gc.root_bead_id": root.ID}
			if pred.root == "other" {
				meta["gc.root_bead_id"] = other.ID
			}
			for k, v := range pred.meta {
				meta[k] = v
			}
			id = mustCreateWorkflowBead(t, store, beads.Bead{Title: "predecessor", Type: "task", Status: pred.status, Metadata: meta}).ID
		}
		mustDepAdd(t, store, step.ID, id, "blocks")
		ids = append(ids, id)
	}
	return store, mustGetBead(t, store, step.ID), ids
}

// TestFailedPredecessor pins which direct needs predecessors halt a step under
// [workflows] fail_halts: a closed same-workflow predecessor with a failed
// outcome, of any failure class, other than the attempt, iteration and check
// closes a convergence control grades, and nothing else.
func TestFailedPredecessor(t *testing.T) {
	for _, tc := range []struct {
		name  string
		preds []failHaltsPred
		want  int // index into preds of the predecessor returned, -1 for none
	}{
		{name: "fail", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail", "gc.failure_class": "hard"})}, want: 0},
		{name: "fail transient", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail", "gc.failure_class": "transient"})}, want: 0},
		{name: "fail without class", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail"})}, want: 0},
		{name: "pass", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "pass"})}, want: -1},
		{name: "skipped", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "skipped"})}, want: -1},
		{name: "canceled", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "canceled"})}, want: -1},
		{name: "missing outcome", preds: []failHaltsPred{closedPred(nil)}, want: -1},
		{name: "missing outcome under abort_scope", preds: []failHaltsPred{closedPred(map[string]string{"gc.on_fail": "abort_scope"})}, want: 0},
		{name: "fail still open", preds: []failHaltsPred{{status: "open", meta: map[string]string{"gc.outcome": "fail"}}}, want: -1},
		{name: "fail in another workflow", preds: []failHaltsPred{{root: "other", status: "closed", meta: map[string]string{"gc.outcome": "fail"}}}, want: -1},
		{name: "root itself", preds: []failHaltsPred{{root: "self"}}, want: -1},
		{name: "not found", preds: []failHaltsPred{{root: "missing"}}, want: -1},
		// A logical retry or ralph control grades these closes; a failed
		// earlier attempt or iteration never halts what follows the loop.
		{name: "retry attempt", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail", "gc.failure_class": "transient", "gc.logical_bead_id": "gc-logical", "gc.attempt": "1"})}, want: -1},
		{name: "retry-run attempt", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail", "gc.kind": "retry-run", "gc.logical_bead_id": "gc-logical"})}, want: -1},
		{name: "retry-eval", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail", "gc.kind": "retry-eval"})}, want: -1},
		{name: "check", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail", "gc.kind": "check"})}, want: -1},
		{name: "ralph body member", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail", "gc.ralph_step_id": "review-loop", "gc.attempt": "1"})}, want: -1},
		{name: "logical retry control", preds: []failHaltsPred{closedPred(map[string]string{"gc.outcome": "fail", "gc.kind": "retry", "gc.final_disposition": "hard_fail"})}, want: 0},
		{
			name: "first failed in dependency order",
			preds: []failHaltsPred{
				closedPred(map[string]string{"gc.outcome": "pass"}),
				closedPred(map[string]string{"gc.outcome": "fail"}),
				closedPred(map[string]string{"gc.outcome": "fail"}),
			},
			want: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, step, ids := failHaltsFixture(t, tc.preds)

			got, found, err := FailedPredecessor(beadstest.Graph(store), step)
			if err != nil {
				t.Fatalf("FailedPredecessor: %v", err)
			}
			if tc.want < 0 {
				if found {
					t.Fatalf("FailedPredecessor = %s, want none", got.ID)
				}
				return
			}
			if !found || got.ID != ids[tc.want] {
				t.Fatalf("FailedPredecessor = %q (found %v), want %s", got.ID, found, ids[tc.want])
			}
		})
	}
}

// TestFailedPredecessorOutsideWorkflow: a bead with no workflow root, or a
// root bead itself, is never halted.
func TestFailedPredecessorOutsideWorkflow(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	failed := mustCreateWorkflowBead(t, store, beads.Bead{Title: "failed", Type: "task", Status: "closed", Metadata: map[string]string{"gc.outcome": "fail"}})
	plain := mustCreateWorkflowBead(t, store, beads.Bead{Title: "plain", Type: "task"})
	mustDepAdd(t, store, plain.ID, failed.ID, "blocks")

	if got, found, err := FailedPredecessor(beadstest.Graph(store), plain); err != nil || found {
		t.Fatalf("FailedPredecessor(plain) = %q, %v, %v; want none", got.ID, found, err)
	}
}

// TestHaltCloseMetadata pins the halt verdict: the drain's predecessor_failed
// stamp naming the failed step, with a close_reason bd accepts.
func TestHaltCloseMetadata(t *testing.T) {
	t.Parallel()
	got := HaltCloseMetadata(beads.Bead{ID: "gc-7"})
	want := map[string]string{
		"gc.outcome":         "fail",
		"gc.failure_class":   "hard",
		"gc.failure_reason":  "predecessor_failed",
		"gc.failure_subject": "gc-7",
		"close_reason":       "halted: needed step gc-7 closed with a failed outcome",
	}
	if len(got) != len(want) {
		t.Fatalf("HaltCloseMetadata = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("HaltCloseMetadata[%s] = %q, want %q", k, got[k], v)
		}
	}
}

// fanoutBehindFailedPredecessorFixture builds a fanout whose source passed
// with two items while another of its direct needs predecessors closed fail.
// It returns the store, the fanout, the failed predecessor and the formula
// search path holding the fanout's expansion.
func fanoutBehindFailedPredecessorFixture(t *testing.T) (*beads.MemStore, beads.Bead, beads.Bead, string) {
	t.Helper()
	dir := t.TempDir()
	expansion := `
formula = "expansion-review"
type = "expansion"
version = 2
contract = "graph.v2"

[vars.scope_ref]
default = ""

[[template]]
id = "{target}.review"
title = "Review {reviewer}"
metadata = { "gc.scope_ref" = "{scope_ref}" }
`
	if err := os.WriteFile(filepath.Join(dir, "expansion-review.toml"), []byte(expansion), 0o644); err != nil {
		t.Fatalf("write expansion formula: %v", err)
	}
	store := beads.NewMemStore()
	workflow := mustCreateWorkflowBead(t, store, beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
		"gc.kind": "workflow", "gc.formula_contract": "graph.v2",
	}})
	source := mustCreateWorkflowBead(t, store, beads.Bead{Title: "survey", Type: "task", Status: "closed", Metadata: map[string]string{
		"gc.root_bead_id": workflow.ID,
		"gc.step_ref":     "demo.survey",
		"gc.outcome":      "pass",
		"gc.output_json":  `{"items":[{"name":"claude"},{"name":"codex"}]}`,
	}})
	gate := mustCreateWorkflowBead(t, store, beads.Bead{Title: "approve", Type: "task", Status: "closed", Metadata: map[string]string{
		"gc.root_bead_id":   workflow.ID,
		"gc.step_ref":       "demo.approve",
		"gc.outcome":        "fail",
		"gc.failure_reason": "rejected",
		"gc.failure_class":  "hard",
	}})
	fanout := mustCreateWorkflowBead(t, store, beads.Bead{Title: "Expand fanout for survey", Type: "task", Metadata: map[string]string{
		"gc.kind":         "fanout",
		"gc.root_bead_id": workflow.ID,
		"gc.control_for":  "demo.survey",
		"gc.for_each":     "output.items",
		"gc.bond":         "expansion-review",
		"gc.bond_vars":    `{"reviewer":"{item.name}"}`,
		"gc.fanout_mode":  "parallel",
	}})
	mustDepAdd(t, store, fanout.ID, source.ID, "blocks")
	mustDepAdd(t, store, fanout.ID, gate.ID, "blocks")
	return store, mustGetBead(t, store, fanout.ID), mustGetBead(t, store, gate.ID), dir
}

func countBeads(t *testing.T, store *beads.MemStore) int {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	return len(all)
}

// TestProcessFanoutHaltsBehindFailedNonSourcePredecessor: under fail_halts a
// fanout whose source passed but another direct needs predecessor failed
// spawns nothing and closes with the predecessor_failed verdict naming it.
func TestProcessFanoutHaltsBehindFailedNonSourcePredecessor(t *testing.T) {
	store, fanout, gate, dir := fanoutBehindFailedPredecessorFixture(t)
	before := countBeads(t, store)

	result, err := ProcessControl(beadstest.Graph(store), fanout, ProcessOptions{
		Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}, FailHalts: true,
	})
	if err != nil {
		t.Fatalf("ProcessControl(fanout): %v", err)
	}
	if !result.Processed || result.Action != "fanout-predecessor-failed" || result.Created != 0 {
		t.Fatalf("result = %+v, want processed fanout-predecessor-failed creating nothing", result)
	}
	if after := countBeads(t, store); after != before {
		t.Fatalf("bead count %d -> %d, want no fragments behind a failed predecessor", before, after)
	}
	got := mustGetBead(t, store, fanout.ID)
	want := HaltCloseMetadata(gate)
	if got.Status != "closed" {
		t.Fatalf("fanout status = %q, want closed", got.Status)
	}
	for k, v := range want {
		if got.Metadata[k] != v {
			t.Fatalf("fanout %s = %q, want %q (metadata %v)", k, got.Metadata[k], v, got.Metadata)
		}
	}
}

// TestProcessFanoutTeardownExpandsBehindFailedPredecessor: the teardown tail is
// exempt from fail_halts at the fanout, as it is at the claim. A teardown
// fanout, linked to its teardown step only by gc.step_id, runs once finalize
// has settled the root fail; a failed predecessor other than its source must
// not halt it, or the cleanup it spawns never runs. It expands with the switch
// on as it does with it off.
func TestProcessFanoutTeardownExpandsBehindFailedPredecessor(t *testing.T) {
	for _, tc := range []struct {
		name      string
		failHalts bool
	}{
		{name: "fail_halts off", failHalts: false},
		{name: "fail_halts on", failHalts: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, fanout, _, dir := fanoutBehindFailedPredecessorFixture(t)
			rootID := fanout.Metadata["gc.root_bead_id"]
			mustCreateWorkflowBead(t, store, beads.Bead{Title: "cleanup", Type: "task", Metadata: map[string]string{
				"gc.root_bead_id": rootID, "gc.step_id": "cleanup", "gc.scope_role": "teardown",
			}})
			if err := store.SetMetadataBatch(fanout.ID, map[string]string{
				"gc.step_id": "cleanup", "gc.scope_role": "control", "gc.root_store_ref": "rig:test",
			}); err != nil {
				t.Fatalf("link fanout to the teardown step: %v", err)
			}
			if err := updateMetadataAndClose(beadstest.Graph(store), rootID, map[string]string{"gc.outcome": "fail"}); err != nil {
				t.Fatalf("settle root: %v", err)
			}

			result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, fanout.ID), ProcessOptions{
				Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}, FailHalts: tc.failHalts,
			})
			if err != nil {
				t.Fatalf("ProcessControl(fanout): %v", err)
			}
			if !result.Processed || result.Action != "fanout-spawn" || result.Created != 2 {
				t.Fatalf("result = %+v, want processed fanout-spawn creating 2: the teardown tail is never halted", result)
			}
		})
	}
}

// controlWrites is what a control run left in its store: each bead's status,
// close reason, metadata and dependencies, keyed by bead ID.
type controlWrites map[string]struct {
	Status      string
	CloseReason string
	Metadata    map[string]string
	Deps        []beads.Dep
}

func snapshotControlWrites(t *testing.T, store *beads.MemStore) controlWrites {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("list beads: %v", err)
	}
	writes := make(controlWrites, len(all))
	for _, b := range all {
		deps, err := store.DepList(b.ID, "down")
		if err != nil {
			t.Fatalf("deps of %s: %v", b.ID, err)
		}
		writes[b.ID] = struct {
			Status      string
			CloseReason string
			Metadata    map[string]string
			Deps        []beads.Dep
		}{b.Status, b.CloseReason, b.Metadata, deps}
	}
	return writes
}

// TestFailHaltsLeavesConvergenceControlsUnchanged: fanout is the only control
// kind fail_halts changes. Every other kind already grades a failed blocker
// (retry, ralph, check, retry-eval), aborts over it (scope-check), has its own
// always-on rule (drain) or grades the run (workflow-finalize), so each
// returns the same result and writes the same store with the switch on as
// with it off.
func TestFailHaltsLeavesConvergenceControlsUnchanged(t *testing.T) {
	cases := []struct {
		name  string
		build func(t *testing.T, cityPath string) (*beads.MemStore, beads.Bead, ProcessOptions)
	}{
		{name: "retry", build: func(t *testing.T, _ string) (*beads.MemStore, beads.Bead, ProcessOptions) {
			store := beads.NewMemStore()
			root := mustCreate(t, store, beads.Bead{Title: "workflow", Metadata: map[string]string{"gc.kind": "workflow"}})
			control := mustCreate(t, store, beads.Bead{Title: "review", Metadata: map[string]string{
				"gc.kind":             "retry",
				"gc.root_bead_id":     root.ID,
				"gc.step_ref":         "mol-test.review",
				"gc.step_id":          "review",
				"gc.max_attempts":     "3",
				"gc.on_exhausted":     "hard_fail",
				"gc.source_step_spec": `{"id":"review","title":"Review","type":"task","retry":{"max_attempts":3}}`,
				"gc.control_epoch":    "1",
			}})
			attempt := mustCreate(t, store, beads.Bead{Title: "review attempt 1", Metadata: map[string]string{
				"gc.root_bead_id":  root.ID,
				"gc.step_ref":      "mol-test.review.attempt.1",
				"gc.attempt":       "1",
				"gc.outcome":       "fail",
				"gc.failure_class": "hard",
			}})
			mustClose(t, store, attempt.ID)
			mustDep(t, store, control.ID, attempt.ID, "blocks")
			return store, control, ProcessOptions{Work: beadstest.Work(store)}
		}},
		{name: "retry-eval", build: func(t *testing.T, _ string) (*beads.MemStore, beads.Bead, ProcessOptions) {
			store := beads.NewMemStore()
			root := mustCreateWorkflowBead(t, store, beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{"gc.kind": "workflow", "gc.formula_contract": "graph.v2"}})
			logical := mustCreateWorkflowBead(t, store, beads.Bead{Title: "review", Type: "task", Metadata: map[string]string{
				"gc.kind": "retry", "gc.root_bead_id": root.ID, "gc.step_ref": "demo.review", "gc.max_attempts": "3", "gc.on_exhausted": "hard_fail",
			}})
			run := mustCreateWorkflowBead(t, store, beads.Bead{Title: "review attempt 1", Type: "task", Status: "closed", Metadata: map[string]string{
				"gc.kind": "retry-run", "gc.root_bead_id": root.ID, "gc.step_ref": "demo.review.run.1", "gc.logical_bead_id": logical.ID,
				"gc.attempt": "1", "gc.max_attempts": "3", "gc.on_exhausted": "hard_fail", "gc.outcome": "fail", "gc.failure_class": "hard",
			}})
			eval := mustCreateWorkflowBead(t, store, beads.Bead{Title: "review eval 1", Type: "task", Metadata: map[string]string{
				"gc.kind": "retry-eval", "gc.root_bead_id": root.ID, "gc.step_ref": "demo.review.eval.1", "gc.logical_bead_id": logical.ID,
				"gc.attempt": "1", "gc.max_attempts": "3", "gc.on_exhausted": "hard_fail",
			}})
			mustDepAdd(t, store, logical.ID, eval.ID, "blocks")
			mustDepAdd(t, store, eval.ID, run.ID, "blocks")
			return store, eval, ProcessOptions{Work: beadstest.Work(store)}
		}},
		{name: "ralph", build: func(t *testing.T, _ string) (*beads.MemStore, beads.Bead, ProcessOptions) {
			store := beads.NewMemStore()
			root := mustCreate(t, store, beads.Bead{Title: "workflow", Metadata: map[string]string{"gc.kind": "workflow"}})
			control := mustCreate(t, store, beads.Bead{Title: "review loop", Metadata: map[string]string{
				"gc.kind": "ralph", "gc.root_bead_id": root.ID, "gc.step_ref": "mol-test.review-loop", "gc.step_id": "review-loop", "gc.max_attempts": "1",
			}})
			iteration := mustCreate(t, store, beads.Bead{Title: "review loop iteration 1", Metadata: map[string]string{
				"gc.kind": "scope", "gc.root_bead_id": root.ID, "gc.step_ref": "mol-test.review-loop.iteration.1", "gc.scope_role": "body",
				"gc.attempt": "1", "gc.outcome": "fail",
			}})
			mustClose(t, store, iteration.ID)
			mustDep(t, store, control.ID, iteration.ID, "blocks")
			return store, control, ProcessOptions{Work: beadstest.Work(store)}
		}},
		{name: "check", build: func(t *testing.T, cityPath string) (*beads.MemStore, beads.Bead, ProcessOptions) {
			checkPath := writeCheckScript(t, cityPath, "fail-halts-check.sh", "#!/bin/bash\nexit 0\n")
			store := beads.NewMemStore()
			root := mustCreateWorkflowBead(t, store, beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{"gc.kind": "workflow", "gc.formula_contract": "graph.v2"}})
			logical := mustCreateWorkflowBead(t, store, beads.Bead{Title: "review-loop", Type: "task", Metadata: map[string]string{
				"gc.kind": "ralph", "gc.step_id": "review-loop", "gc.max_attempts": "1", "gc.root_bead_id": root.ID,
			}})
			run := mustCreateWorkflowBead(t, store, beads.Bead{Title: "review-loop.run.1", Type: "task", Status: "closed", Metadata: map[string]string{
				"gc.kind": "scope", "gc.scope_role": "body", "gc.step_ref": "review-loop.run.1", "gc.step_id": "review-loop",
				"gc.ralph_step_id": "review-loop", "gc.attempt": "1", "gc.root_bead_id": root.ID, "gc.logical_bead_id": logical.ID,
				"gc.outcome": "fail", "gc.failure_class": "hard",
			}})
			check := mustCreateWorkflowBead(t, store, beads.Bead{Title: "check 1", Type: "task", Metadata: map[string]string{
				"gc.kind": "check", "gc.step_id": "review-loop", "gc.ralph_step_id": "review-loop", "gc.attempt": "1",
				"gc.step_ref": "review-loop.check.1", "gc.check_mode": "exec", "gc.check_path": checkPath, "gc.check_timeout": "30s",
				"gc.max_attempts": "1", "gc.root_bead_id": root.ID, "gc.logical_bead_id": logical.ID,
			}})
			mustDepAdd(t, store, check.ID, run.ID, "blocks")
			mustDepAdd(t, store, logical.ID, check.ID, "blocks")
			return store, check, ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}
		}},
		{name: "scope-check", build: func(t *testing.T, _ string) (*beads.MemStore, beads.Bead, ProcessOptions) {
			store := beads.NewMemStore()
			control, _, _, _ := scopeCheckAbortScopeFixture(t, store, map[string]string{"gc.outcome": "fail", "gc.failure_class": "hard"})
			return store, control, ProcessOptions{Work: beadstest.Work(store)}
		}},
		{name: "drain", build: func(t *testing.T, cityPath string) (*beads.MemStore, beads.Bead, ProcessOptions) {
			writeDrainItemFormula(t, cityPath)
			fx := seedDrainBehindPredecessor(t, map[string]string{"gc.outcome": "fail", "gc.failure_class": "hard"})
			return fx.store, fx.drain, ProcessOptions{Work: beadstest.Work(fx.store), FormulaSearchPaths: []string{cityPath}}
		}},
		{name: "workflow-finalize", build: func(t *testing.T, _ string) (*beads.MemStore, beads.Bead, ProcessOptions) {
			store := beads.NewMemStore()
			root := mustCreateWorkflowBead(t, store, beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{"gc.kind": "workflow", "gc.formula_contract": "graph.v2"}})
			step := mustCreateWorkflowBead(t, store, beads.Bead{Title: "work", Type: "task", Metadata: map[string]string{"gc.root_bead_id": root.ID, "gc.step_ref": "demo.work"}})
			finalizer := mustCreateWorkflowBead(t, store, beads.Bead{Title: "Finalize workflow", Type: "task", Metadata: map[string]string{
				"gc.kind": "workflow-finalize", "gc.root_bead_id": root.ID,
			}})
			mustDepAdd(t, store, finalizer.ID, step.ID, "blocks")
			if err := updateMetadataAndClose(beadstest.Graph(store), step.ID, map[string]string{"gc.outcome": "fail", "gc.failure_class": "hard", "gc.failure_reason": "review_rejected"}); err != nil {
				t.Fatalf("close step: %v", err)
			}
			return store, finalizer, ProcessOptions{Work: beadstest.Work(store)}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			run := func(failHalts bool) (ControlResult, controlWrites) {
				store, control, opts := tc.build(t, cityPath)
				opts.FailHalts = failHalts
				result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), opts)
				if err != nil {
					t.Fatalf("ProcessControl(%s, fail_halts=%t): %v", tc.name, failHalts, err)
				}
				return result, snapshotControlWrites(t, store)
			}
			offResult, offWrites := run(false)
			onResult, onWrites := run(true)

			if !offResult.Processed {
				t.Fatalf("fixture did not exercise %s: result %+v", tc.name, offResult)
			}
			if onResult != offResult {
				t.Fatalf("result with fail_halts = %+v, want %+v as with it off", onResult, offResult)
			}
			if !reflect.DeepEqual(onWrites, offWrites) {
				t.Fatalf("store with fail_halts = %+v\nwant as with it off: %+v", onWrites, offWrites)
			}
		})
	}
}

// finalizeChainFixture is a workflow root whose source is a work item, a chain
// of steps each needing the one before, and a finalizer needing the last.
type finalizeChainFixture struct {
	store     *beads.MemStore
	root      beads.Bead
	source    beads.Bead
	steps     []beads.Bead
	finalizer beads.Bead
}

func newFinalizeChainFixture(t *testing.T, stepNames ...string) finalizeChainFixture {
	t.Helper()
	store := beads.NewMemStore()
	source := mustCreateWorkflowBead(t, store, beads.Bead{Title: "work item", Type: "task"})
	root := mustCreateWorkflowBead(t, store, beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
		"gc.kind":             "workflow",
		"gc.formula_contract": "graph.v2",
		"gc.source_bead_id":   source.ID,
	}})
	var steps []beads.Bead
	for _, name := range stepNames {
		step := mustCreateWorkflowBead(t, store, beads.Bead{Title: name, Type: "task", Metadata: map[string]string{
			"gc.root_bead_id": root.ID,
			"gc.step_ref":     "demo." + name,
		}})
		if len(steps) > 0 {
			mustDepAdd(t, store, step.ID, steps[len(steps)-1].ID, "blocks")
		}
		steps = append(steps, step)
	}
	finalizer := mustCreateWorkflowBead(t, store, beads.Bead{Title: "Finalize workflow", Type: "task", Metadata: map[string]string{
		"gc.kind":         "workflow-finalize",
		"gc.root_bead_id": root.ID,
	}})
	mustDepAdd(t, store, finalizer.ID, steps[len(steps)-1].ID, "blocks")
	mustDepAdd(t, store, root.ID, finalizer.ID, "blocks")
	return finalizeChainFixture{store: store, root: root, source: source, steps: steps, finalizer: finalizer}
}

func (f finalizeChainFixture) close(t *testing.T, id string, metadata map[string]string) {
	t.Helper()
	if err := updateMetadataAndClose(beadstest.Graph(f.store), id, metadata); err != nil {
		t.Fatalf("close %s: %v", id, err)
	}
}

func (f finalizeChainFixture) finalize(t *testing.T, failHalts bool) (beads.Bead, beads.Bead) {
	t.Helper()
	opts := ProcessOptions{Work: beadstest.Work(f.store), FailHalts: failHalts}
	if _, err := ProcessControl(beadstest.Graph(f.store), mustGet(t, f.store, f.finalizer.ID), opts); err != nil {
		t.Fatalf("ProcessControl(workflow-finalize, fail_halts=%t): %v", failHalts, err)
	}
	return mustGet(t, f.store, f.root.ID), mustGet(t, f.store, f.source.ID)
}

func wantFailureStamp(t *testing.T, label string, got beads.Bead, reason, class, subject string) {
	t.Helper()
	for key, want := range map[string]string{
		"gc.failure_reason":  reason,
		"gc.failure_class":   class,
		"gc.failure_subject": subject,
	} {
		if got.Metadata[key] != want {
			t.Errorf("%s %s = %q, want %q", label, key, got.Metadata[key], want)
		}
	}
}

// TestFinalizeFailsRootOverFailedNonSinkStepWhenFailHalts is the finalize half
// of #6246: a step that failed outside every finalize blocker must fail the
// run. A closed fail, and B, which needs A, closed pass (served before the halt
// took effect); workflow-finalize needs B only. Under fail_halts the root
// closes fail and the work item's failure stamp names A.
func TestFinalizeFailsRootOverFailedNonSinkStepWhenFailHalts(t *testing.T) {
	f := newFinalizeChainFixture(t, "self-review", "commit-and-push")
	review, push := f.steps[0], f.steps[1]
	f.close(t, review.ID, map[string]string{"gc.outcome": "fail", "gc.failure_class": "hard", "gc.failure_reason": "review_rejected"})
	f.close(t, push.ID, map[string]string{"gc.outcome": "pass"})

	root, source := f.finalize(t, true)

	if root.Status != "closed" || root.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("root = status %q outcome %q, want closed/fail: step %s failed", root.Status, root.Metadata["gc.outcome"], review.ID)
	}
	wantFailureStamp(t, "work item", source, "review_rejected", "hard", review.ID)
}

// TestFinalizeFailHaltsStampNamesOriginNotHaltedSink: when the failed sink was
// only halted, the work item's failure stamp names the step that originally
// failed, with its own reason and class, not the halted sink's
// predecessor_failed.
func TestFinalizeFailHaltsStampNamesOriginNotHaltedSink(t *testing.T) {
	f := newFinalizeChainFixture(t, "build", "test", "ship")
	settleHaltedChain(t, f)

	root, source := f.finalize(t, true)

	if root.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("root gc.outcome = %q, want fail", root.Metadata["gc.outcome"])
	}
	wantFailureStamp(t, "work item", source, "rate_limited", "transient", f.steps[0].ID)
}

// settleHaltedChain closes a build -> test -> ship chain the way fail_halts
// leaves it: build failed transiently on its own, and test and ship were each
// halted behind the step before.
func settleHaltedChain(t *testing.T, f finalizeChainFixture) {
	t.Helper()
	build, test, ship := f.steps[0], f.steps[1], f.steps[2]
	f.close(t, build.ID, map[string]string{"gc.outcome": "fail", "gc.failure_class": "transient", "gc.failure_reason": "rate_limited"})
	f.close(t, test.ID, HaltCloseMetadata(mustGet(t, f.store, build.ID)))
	f.close(t, ship.ID, HaltCloseMetadata(mustGet(t, f.store, test.ID)))
}

// failOnceCloseAllStore fails the first CloseAll and then delegates. A
// finalize pass issues CloseAll only for its member sweep, after it has stamped
// the source and closed the root, so the first pass stops there with the root
// already closed fail and the finalizer still open to retry.
type failOnceCloseAllStore struct {
	beads.Store
	failed bool
}

func (s *failOnceCloseAllStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	if !s.failed {
		s.failed = true
		return 0, errors.New("injected member sweep failure")
	}
	return s.Store.CloseAll(ids, metadata)
}

// TestFinalizeRetryKeepsFailureStamp: a finalize pass that closes the root fail
// and then loses its member sweep to a store error leaves the finalizer open,
// and the retry stamps the work item exactly as the first pass did. The closed
// root is the workflow its members make up, not one of them, so the retry
// never names it the culprit with workflow_failed.
func TestFinalizeRetryKeepsFailureStamp(t *testing.T) {
	for _, tc := range []struct {
		name      string
		failHalts bool
		steps     []string
		settle    func(t *testing.T, f finalizeChainFixture)
		culprit   int // index into the steps of the step the stamp names
		reason    string
		class     string
	}{
		{
			name:      "failed non-sink step",
			failHalts: true,
			steps:     []string{"self-review", "commit-and-push"},
			settle: func(t *testing.T, f finalizeChainFixture) {
				f.close(t, f.steps[0].ID, map[string]string{"gc.outcome": "fail", "gc.failure_class": "hard", "gc.failure_reason": "review_rejected"})
				f.close(t, f.steps[1].ID, map[string]string{"gc.outcome": "pass"})
			},
			culprit: 0, reason: "review_rejected", class: "hard",
		},
		{
			name:      "halted sink",
			failHalts: true,
			steps:     []string{"build", "test", "ship"},
			settle:    settleHaltedChain,
			culprit:   0, reason: "rate_limited", class: "transient",
		},
		{
			name:      "halted sink with fail_halts off",
			failHalts: false,
			steps:     []string{"build", "test", "ship"},
			settle:    settleHaltedChain,
			culprit:   2, reason: "predecessor_failed", class: "hard",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFinalizeChainFixture(t, tc.steps...)
			tc.settle(t, f)
			// A member the run never reached, so the sweep has a bead to close.
			mustCreateWorkflowBead(t, f.store, beads.Bead{Title: "unreached", Type: "task", Metadata: map[string]string{
				"gc.root_bead_id": f.root.ID, "gc.step_ref": "demo.unreached",
			}})
			store := &failOnceCloseAllStore{Store: f.store}
			opts := ProcessOptions{Work: beadstest.Work(store), FailHalts: tc.failHalts}
			culprit := f.steps[tc.culprit].ID

			if _, err := ProcessControl(beadstest.Graph(store), mustGet(t, f.store, f.finalizer.ID), opts); err == nil {
				t.Fatal("first finalize pass succeeded, want the injected member sweep failure")
			}
			if root := mustGet(t, f.store, f.root.ID); root.Status != "closed" || root.Metadata["gc.outcome"] != "fail" {
				t.Fatalf("root after the first pass = status %q outcome %q, want closed/fail", root.Status, root.Metadata["gc.outcome"])
			}
			if finalizer := mustGet(t, f.store, f.finalizer.ID); finalizer.Status != "open" {
				t.Fatalf("finalizer after the first pass = status %q, want open for the retry", finalizer.Status)
			}
			wantFailureStamp(t, "work item after the first pass", mustGet(t, f.store, f.source.ID), tc.reason, tc.class, culprit)

			result, err := ProcessControl(beadstest.Graph(store), mustGet(t, f.store, f.finalizer.ID), opts)
			if err != nil {
				t.Fatalf("finalize retry: %v", err)
			}
			if !result.Processed {
				t.Fatalf("finalize retry result = %+v, want processed", result)
			}
			if finalizer := mustGet(t, f.store, f.finalizer.ID); finalizer.Status != "closed" {
				t.Fatalf("finalizer after the retry = status %q, want closed", finalizer.Status)
			}
			wantFailureStamp(t, "work item after the retry", mustGet(t, f.store, f.source.ID), tc.reason, tc.class, culprit)
		})
	}
}

// TestFinalizeFailHaltsIgnoresSupersededAttemptsAndIterations: a retry-managed
// step whose attempt 1 failed transiently (and whose eval 1 finalizeRetryEval
// closed fail) before attempt 2 passed, and a ralph loop whose iteration 1
// failed before iteration 2 passed, both settled pass. Under fail_halts the
// step needing both is served, and the root closes pass.
func TestFinalizeFailHaltsIgnoresSupersededAttemptsAndIterations(t *testing.T) {
	store := beads.NewMemStore()
	root := mustCreateWorkflowBead(t, store, beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
		"gc.kind": "workflow", "gc.formula_contract": "graph.v2",
	}})
	member := func(title string, closed bool, meta map[string]string) beads.Bead {
		m := map[string]string{"gc.root_bead_id": root.ID}
		for k, v := range meta {
			m[k] = v
		}
		b := beads.Bead{Title: title, Type: "task", Metadata: m}
		if closed {
			b.Status = "closed"
		}
		return mustCreateWorkflowBead(t, store, b)
	}
	logical := member("review", true, map[string]string{"gc.kind": "retry", "gc.step_ref": "demo.review", "gc.outcome": "pass", "gc.final_disposition": "pass"})
	member("review attempt 1", true, map[string]string{"gc.step_ref": "demo.review.attempt.1", "gc.logical_bead_id": logical.ID, "gc.attempt": "1", "gc.outcome": "fail", "gc.failure_class": "transient", "gc.failure_reason": "rate_limited"})
	member("review eval 1", true, map[string]string{"gc.kind": "retry-eval", "gc.step_ref": "demo.review.eval.1", "gc.logical_bead_id": logical.ID, "gc.attempt": "1", "gc.outcome": "fail"})
	member("review attempt 2", true, map[string]string{"gc.step_ref": "demo.review.attempt.2", "gc.logical_bead_id": logical.ID, "gc.attempt": "2", "gc.outcome": "pass"})
	loop := member("loop", true, map[string]string{"gc.kind": "ralph", "gc.step_ref": "demo.loop", "gc.step_id": "loop", "gc.outcome": "pass"})
	member("loop iteration 1 work", true, map[string]string{"gc.step_ref": "demo.loop.iteration.1.work", "gc.ralph_step_id": "loop", "gc.attempt": "1", "gc.outcome": "fail", "gc.failure_class": "hard"})
	member("loop check 1", true, map[string]string{"gc.kind": "check", "gc.step_ref": "demo.loop.check.1", "gc.ralph_step_id": "loop", "gc.attempt": "1", "gc.outcome": "fail"})
	member("loop iteration 2 work", true, map[string]string{"gc.step_ref": "demo.loop.iteration.2.work", "gc.ralph_step_id": "loop", "gc.attempt": "2", "gc.outcome": "pass"})
	after := member("ship", false, map[string]string{"gc.step_ref": "demo.ship"})
	mustDepAdd(t, store, after.ID, logical.ID, "blocks")
	mustDepAdd(t, store, after.ID, loop.ID, "blocks")
	finalizer := member("Finalize workflow", false, map[string]string{"gc.kind": "workflow-finalize"})
	mustDepAdd(t, store, finalizer.ID, after.ID, "blocks")
	mustDepAdd(t, store, root.ID, finalizer.ID, "blocks")

	if failed, found, err := FailedPredecessor(beadstest.Graph(store), mustGet(t, store, after.ID)); err != nil || found {
		t.Fatalf("FailedPredecessor(ship) = %q, %v, %v; want none: the retry and the loop both passed", failed.ID, found, err)
	}
	if err := updateMetadataAndClose(beadstest.Graph(store), after.ID, map[string]string{"gc.outcome": "pass"}); err != nil {
		t.Fatalf("close ship: %v", err)
	}
	if _, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, finalizer.ID), ProcessOptions{Work: beadstest.Work(store), FailHalts: true}); err != nil {
		t.Fatalf("ProcessControl(workflow-finalize): %v", err)
	}
	if got := mustGet(t, store, root.ID); got.Status != "closed" || got.Metadata["gc.outcome"] != "pass" {
		t.Fatalf("root = status %q outcome %q, want closed/pass: every superseded failure was graded by a control that passed", got.Status, got.Metadata["gc.outcome"])
	}
}

// TestRetryHaltedAttemptHardFailsSoftFailLoop: a halted attempt carries the
// hard class, so the retry stops instead of burning attempts, and
// on_exhausted=soft_fail, which only releases transient exhaustion, does not
// pass the logical step and release its dependents.
func TestRetryHaltedAttemptHardFailsSoftFailLoop(t *testing.T) {
	store := beads.NewMemStore()
	root := mustCreate(t, store, beads.Bead{Title: "workflow", Metadata: map[string]string{"gc.kind": "workflow"}})
	control := mustCreate(t, store, beads.Bead{Title: "review", Metadata: map[string]string{
		"gc.kind":             "retry",
		"gc.root_bead_id":     root.ID,
		"gc.step_ref":         "mol-test.review",
		"gc.step_id":          "review",
		"gc.max_attempts":     "3",
		"gc.on_exhausted":     "soft_fail",
		"gc.source_step_spec": `{"id":"review","title":"Review","type":"task","retry":{"max_attempts":3,"on_exhausted":"soft_fail"}}`,
		"gc.control_epoch":    "1",
	}})
	attempt := mustCreate(t, store, beads.Bead{Title: "review attempt 1", Metadata: map[string]string{
		"gc.root_bead_id": root.ID,
		"gc.step_ref":     "mol-test.review.attempt.1",
		"gc.attempt":      "1",
	}})
	mustDep(t, store, control.ID, attempt.ID, "blocks")
	if err := updateMetadataAndClose(beadstest.Graph(store), attempt.ID, HaltCloseMetadata(beads.Bead{ID: "gc-upstream"})); err != nil {
		t.Fatalf("halt attempt: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store), FailHalts: true})
	if err != nil {
		t.Fatalf("ProcessControl(retry): %v", err)
	}
	if result.Action != "hard-fail" {
		t.Fatalf("action = %q, want hard-fail", result.Action)
	}
	got := mustGet(t, store, control.ID)
	if got.Status != "closed" || got.Metadata["gc.outcome"] != "fail" || got.Metadata["gc.final_disposition"] != "hard_fail" {
		t.Fatalf("logical = status %q outcome %q disposition %q, want closed/fail/hard_fail", got.Status, got.Metadata["gc.outcome"], got.Metadata["gc.final_disposition"])
	}
}

// TestScopeAbortsOverHaltedMember: under fail_halts a scoped member halted
// behind a failed predecessor carries the fail/hard verdict, so its
// scope-check aborts the scope: the body closes fail and the members still
// open are skipped.
func TestScopeAbortsOverHaltedMember(t *testing.T) {
	store := beads.NewMemStore()
	halt := HaltCloseMetadata(beads.Bead{ID: "gc-upstream"})
	delete(halt, "close_reason")
	control, futureMember, _, body := scopeCheckAbortScopeFixture(t, store, halt)

	result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store), FailHalts: true})
	if err != nil {
		t.Fatalf("ProcessControl(scope-check): %v", err)
	}
	if !result.Processed || result.Action != "scope-fail" {
		t.Fatalf("result = %+v, want processed scope-fail", result)
	}
	if got := mustGet(t, store, body.ID); got.Status != "closed" || got.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("body = status %q outcome %q, want closed/fail", got.Status, got.Metadata["gc.outcome"])
	}
	if got := mustGet(t, store, futureMember.ID); got.Status != "closed" || got.Metadata["gc.outcome"] != "skipped" {
		t.Fatalf("open member = status %q outcome %q, want closed/skipped", got.Status, got.Metadata["gc.outcome"])
	}
}

// TestProcessFanoutExpandsBehindFailedNonSourcePredecessorWhenFailHaltsOff:
// with fail_halts off a fanout reads only its source, as at base, so the AC-3
// fixture expands.
func TestProcessFanoutExpandsBehindFailedNonSourcePredecessorWhenFailHaltsOff(t *testing.T) {
	store, fanout, _, dir := fanoutBehindFailedPredecessorFixture(t)

	result, err := ProcessControl(beadstest.Graph(store), fanout, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}})
	if err != nil {
		t.Fatalf("ProcessControl(fanout): %v", err)
	}
	if !result.Processed || result.Action != "fanout-spawn" || result.Created != 2 {
		t.Fatalf("result = %+v, want processed fanout-spawn creating 2 as at base", result)
	}
}

// TestFinalizeWhenFailHaltsOffIsUnchanged: with fail_halts off finalize grades
// only its blockers and abort-scope members, as at base. The AC-5 run whose
// failed step is outside every blocker closes pass, and a run whose halted
// sink failed names that sink.
func TestFinalizeWhenFailHaltsOffIsUnchanged(t *testing.T) {
	t.Run("failed non-sink step", func(t *testing.T) {
		f := newFinalizeChainFixture(t, "self-review", "commit-and-push")
		f.close(t, f.steps[0].ID, map[string]string{"gc.outcome": "fail", "gc.failure_class": "hard", "gc.failure_reason": "review_rejected"})
		f.close(t, f.steps[1].ID, map[string]string{"gc.outcome": "pass"})

		root, _ := f.finalize(t, false)

		if root.Status != "closed" || root.Metadata["gc.outcome"] != "pass" {
			t.Fatalf("root = status %q outcome %q, want closed/pass as at base", root.Status, root.Metadata["gc.outcome"])
		}
	})
	t.Run("halted sink", func(t *testing.T) {
		f := newFinalizeChainFixture(t, "build", "test", "ship")
		settleHaltedChain(t, f)

		root, source := f.finalize(t, false)

		if root.Metadata["gc.outcome"] != "fail" {
			t.Fatalf("root gc.outcome = %q, want fail", root.Metadata["gc.outcome"])
		}
		wantFailureStamp(t, "work item", source, "predecessor_failed", "hard", f.steps[2].ID)
	})
}
