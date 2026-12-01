package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// scopedWorkFixture is a cooked callBudgetFormula molecule (the
// mol-scoped-work shape: two scope members, a scope body, a step after the
// body, a teardown step and workflow-finalize) whose scope body was closed out
// of band, as "gc bd close <body> --force" does: no gc.outcome, no
// gc.work_outcome, members and scope-checks still open (#6223).
type scopedWorkFixture struct {
	store      bdClosePolicyStore
	rootID     string
	bodyID     string
	finalizeID string
	teardown   []string
}

func cookScopedWorkWithBareClosedBody(t *testing.T) scopedWorkFixture {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "call-budget.toml"), []byte(callBudgetFormula), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}
	store := newBdClosePolicyStore()
	cooked, err := molecule.Cook(context.Background(), beadstest.GraphMolecule(store), "call-budget", []string{dir}, molecule.Options{})
	if err != nil {
		t.Fatalf("Cook: %v", err)
	}
	fx := scopedWorkFixture{store: store, rootID: cooked.RootID}
	members, err := molecule.ListSubtree(beadstest.GraphMolecule(store), fx.rootID)
	if err != nil {
		t.Fatalf("listing cooked members: %v", err)
	}
	teardownSteps := teardownStepIDs(members)
	for _, member := range members {
		switch {
		case member.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindScope && member.Metadata[beadmeta.ScopeRoleMetadataKey] == beadmeta.ScopeRoleBody:
			fx.bodyID = member.ID
		case member.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflowFinalize:
			fx.finalizeID = member.ID
		case isTeardownAttempt(member, teardownSteps):
			fx.teardown = append(fx.teardown, member.ID)
		}
	}
	if fx.bodyID == "" || fx.finalizeID == "" || len(fx.teardown) == 0 {
		t.Fatalf("premise: want a scope body, workflow-finalize and a teardown attempt:\n%s", memberReport(t, store, fx.rootID))
	}
	if err := store.Close(fx.bodyID); err != nil {
		t.Fatalf("force-closing body %s: %v", fx.bodyID, err)
	}
	return fx
}

// stampRootStoreRef stamps gc.root_store_ref on every member of the workflow,
// as sling does on every workflow it launches. The dispatcher's stopped-root
// gate reads it.
func (fx scopedWorkFixture) stampRootStoreRef(t *testing.T) {
	t.Helper()
	members, err := molecule.ListSubtree(beadstest.GraphMolecule(fx.store), fx.rootID)
	if err != nil {
		t.Fatalf("listing cooked members: %v", err)
	}
	for _, member := range members {
		if err := fx.store.SetMetadata(member.ID, beadmeta.RootStoreRefMetadataKey, "rig:test"); err != nil {
			t.Fatalf("stamping %s gc.root_store_ref: %v", member.ID, err)
		}
	}
}

// readyIDs is the set of bead IDs store.Ready() offers.
func readyIDs(t *testing.T, store beads.Store) map[string]bool {
	t.Helper()
	ready, err := store.Ready()
	if err != nil {
		t.Fatalf("store.Ready: %v", err)
	}
	out := make(map[string]bool, len(ready))
	for _, b := range ready {
		out[b.ID] = true
	}
	return out
}

// workerCloseFunc returns the metadata a fake worker closes a ready work bead
// with.
type workerCloseFunc func(bead beads.Bead) map[string]string

// runMoleculeByReadiness drives rootID to quiescence the way a city does,
// offering only what store.Ready() returns: every ready control is served by
// ProcessControl, then every ready work bead is closed by the worker. It
// returns the IDs of every work bead the worker was handed. tracef, when
// non-nil, receives the dispatcher's trace lines.
func runMoleculeByReadiness(t *testing.T, store beads.Store, rootID string, closeWork workerCloseFunc, tracef func(string, ...any)) map[string]bool {
	t.Helper()
	handed := make(map[string]bool)
	const maxRounds = 60
	for round := 0; round < maxRounds; round++ {
		members, err := molecule.ListSubtree(beadstest.GraphMolecule(store), rootID)
		if err != nil {
			t.Fatalf("listing molecule members: %v", err)
		}
		slices.SortFunc(members, func(a, b beads.Bead) int { return strings.Compare(a.ID, b.ID) })
		progressed := false
		for _, servingControls := range []bool{true, false} {
			ready := readyIDs(t, store)
			for _, member := range members {
				current := mustGetBead(t, store, member.ID)
				if current.Status != "open" || current.ID == rootID || !ready[current.ID] {
					continue
				}
				kind := current.Metadata[beadmeta.KindMetadataKey]
				if kind == beadmeta.KindSpec || kind == beadmeta.KindScope {
					continue
				}
				if beadmeta.IsControlKind(kind) != servingControls {
					continue
				}
				if servingControls {
					_, err := ProcessControl(beadstest.Graph(store), current, ProcessOptions{Work: beadstest.Work(store), Tracef: tracef})
					if errors.Is(err, ErrControlPending) {
						continue
					}
					if err != nil {
						t.Fatalf("ProcessControl(%s kind=%s): %v", current.ID, kind, err)
					}
					progressed = true
					continue
				}
				handed[current.ID] = true
				if err := updateMetadataAndClose(beadstest.Graph(store), current.ID, closeWork(current)); err != nil {
					t.Fatalf("worker close %s: %v", current.ID, err)
				}
				progressed = true
			}
			if progressed && servingControls {
				break
			}
		}
		if !progressed {
			return handed
		}
	}
	t.Fatalf("molecule %s never reached quiescence:\n%s", rootID, memberReport(t, store, rootID))
	return handed
}

// passingWorker closes every work bead gc.outcome=pass.
func passingWorker(beads.Bead) map[string]string {
	return map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}
}

func assertNotReady(t *testing.T, store beads.Store, rootID string, ids ...string) {
	t.Helper()
	ready := readyIDs(t, store)
	for _, id := range ids {
		if ready[id] {
			t.Fatalf("%s is Ready while the scope body is closed without a verdict:\n%s", id, memberReport(t, store, rootID))
		}
	}
}

func TestScopeBodyBareCloseConvergesToPassWhenMembersPass(t *testing.T) {
	fx := cookScopedWorkWithBareClosedBody(t)

	assertNotReady(t, fx.store, fx.rootID, append([]string{fx.finalizeID}, fx.teardown...)...)

	handed := runMoleculeByReadiness(t, fx.store, fx.rootID, passingWorker, nil)

	body := mustGetBead(t, fx.store, fx.bodyID)
	if got := body.Metadata[beadmeta.OutcomeMetadataKey]; got != beadmeta.OutcomePass {
		t.Fatalf("body %s gc.outcome = %q, want %q once every member passed:\n%s", fx.bodyID, got, beadmeta.OutcomePass, memberReport(t, fx.store, fx.rootID))
	}
	if !handed[fx.teardown[0]] {
		t.Fatalf("teardown attempt %s never became Ready after the scope settled:\n%s", fx.teardown[0], memberReport(t, fx.store, fx.rootID))
	}
	root := mustGetBead(t, fx.store, fx.rootID)
	if root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("root %s = %s outcome=%q, want closed pass:\n%s", fx.rootID, root.Status, root.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, fx.store, fx.rootID))
	}
}

func TestScopeBodyBareCloseConvergesToFailWhenAMemberFails(t *testing.T) {
	fx := cookScopedWorkWithBareClosedBody(t)
	source, err := fx.store.Create(beads.Bead{Title: "work item", Type: "task"})
	if err != nil {
		t.Fatalf("creating source bead: %v", err)
	}
	if err := fx.store.SetMetadata(fx.rootID, beadmeta.SourceBeadIDMetadataKey, source.ID); err != nil {
		t.Fatalf("linking root to source bead: %v", err)
	}

	assertNotReady(t, fx.store, fx.rootID, append([]string{fx.finalizeID}, fx.teardown...)...)

	failImplement := func(bead beads.Bead) map[string]string {
		if strings.HasSuffix(bead.Metadata[beadmeta.StepRefMetadataKey], ".implement") || strings.Contains(bead.Metadata[beadmeta.StepRefMetadataKey], ".implement.") {
			return map[string]string{
				beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
				beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
				beadmeta.FailureReasonMetadataKey: "work_failed",
			}
		}
		return passingWorker(bead)
	}
	var traces []string
	handed := runMoleculeByReadiness(t, fx.store, fx.rootID, failImplement, func(format string, args ...any) {
		traces = append(traces, fmt.Sprintf(format, args...))
	})

	body := mustGetBead(t, fx.store, fx.bodyID)
	if got := body.Metadata[beadmeta.OutcomeMetadataKey]; got != beadmeta.OutcomeFail {
		t.Fatalf("body %s gc.outcome = %q, want %q after a member failed:\n%s", fx.bodyID, got, beadmeta.OutcomeFail, memberReport(t, fx.store, fx.rootID))
	}
	announced := false
	for _, line := range traces {
		if strings.Contains(line, "body="+fx.bodyID) && strings.Contains(line, "closed without a verdict") {
			announced = true
		}
	}
	if !announced {
		t.Fatalf("the dispatcher never announced that body %s was closed without a verdict; traces:\n%s", fx.bodyID, strings.Join(traces, "\n"))
	}
	if !handed[fx.teardown[0]] {
		t.Fatalf("teardown attempt %s never became Ready after the scope aborted:\n%s", fx.teardown[0], memberReport(t, fx.store, fx.rootID))
	}
	root := mustGetBead(t, fx.store, fx.rootID)
	if root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("root %s = %s outcome=%q, want closed fail:\n%s", fx.rootID, root.Status, root.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, fx.store, fx.rootID))
	}
	source = mustGetBead(t, fx.store, source.ID)
	if source.Status == "closed" {
		t.Fatalf("source bead %s closed after a failed workflow, want it left open", source.ID)
	}
	if strings.TrimSpace(source.Metadata[beadmeta.FailureReasonMetadataKey]) == "" || strings.TrimSpace(source.Metadata[beadmeta.FailureSubjectMetadataKey]) == "" {
		t.Fatalf("source bead %s failure stamp = reason %q subject %q, want both set", source.ID, source.Metadata[beadmeta.FailureReasonMetadataKey], source.Metadata[beadmeta.FailureSubjectMetadataKey])
	}
}

func TestProcessWorkflowFinalizeWaitsForAScopeBodyVerdict(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	workflow := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey: beadmeta.KindWorkflow,
			"gc.formula_contract":    "graph.v2",
		},
	})
	step := mustCreateWorkflowBead(t, store, beads.Bead{
		Title:    "report",
		Type:     "task",
		Status:   "closed",
		Metadata: map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass},
	})
	body := mustCreateWorkflowBead(t, store, beads.Bead{
		Title:  "body",
		Type:   "task",
		Status: "closed",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindScope,
			beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleBody,
			beadmeta.RootBeadIDMetadataKey: workflow.ID,
		},
	})
	finalizer := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "Finalize workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindWorkflowFinalize,
			beadmeta.RootBeadIDMetadataKey: workflow.ID,
		},
	})
	mustDepAdd(t, store, finalizer.ID, step.ID, "blocks")
	mustDepAdd(t, store, finalizer.ID, body.ID, "blocks")
	mustDepAdd(t, store, workflow.ID, finalizer.ID, "blocks")

	_, err := ProcessControl(beadstest.Graph(store), finalizer, ProcessOptions{Work: beadstest.Work(store)})
	if !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(workflow-finalize over a verdict-less scope body) = %v, want ErrControlPending", err)
	}
	if got := mustGetBead(t, store, workflow.ID); got.Status != "open" {
		t.Fatalf("workflow root %s = %s outcome=%q, want it left open", workflow.ID, got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
	if got := mustGetBead(t, store, finalizer.ID); got.Status != "open" {
		t.Fatalf("finalizer %s = %s, want it left open", finalizer.ID, got.Status)
	}
}

func TestProcessScopeCheckWaitsForANestedScopeBodyVerdict(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	workflow := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey: beadmeta.KindWorkflow,
			"gc.formula_contract":    "graph.v2",
		},
	})
	outer := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "outer body",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindScope,
			beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleBody,
			beadmeta.RootBeadIDMetadataKey: workflow.ID,
			beadmeta.StepRefMetadataKey:    "demo.outer",
		},
	})
	inner := mustCreateWorkflowBead(t, store, beads.Bead{
		Title:  "inner body",
		Type:   "task",
		Status: "closed",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindScope,
			beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleBody,
			beadmeta.RootBeadIDMetadataKey: workflow.ID,
			beadmeta.ScopeRefMetadataKey:   "outer",
			beadmeta.StepRefMetadataKey:    "demo.inner",
		},
	})
	control := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "Finalize scope for inner",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindScopeCheck,
			beadmeta.RootBeadIDMetadataKey: workflow.ID,
			beadmeta.ScopeRefMetadataKey:   "outer",
			beadmeta.ScopeRoleMetadataKey:  "control",
		},
	})
	mustDepAdd(t, store, control.ID, inner.ID, "blocks")
	mustDepAdd(t, store, outer.ID, control.ID, "blocks")

	_, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(scope-check over a verdict-less inner body) = %v, want ErrControlPending", err)
	}
	if got := mustGetBead(t, store, outer.ID); got.Status != "open" {
		t.Fatalf("outer body %s = %s outcome=%q, want it left open", outer.ID, got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
	if got := mustGetBead(t, store, control.ID); got.Status != "open" {
		t.Fatalf("scope-check %s = %s, want it left open", control.ID, got.Status)
	}
}

func TestProcessWorkflowFinalizeFailsOnAnUnrecognizedScopeBodyVerdict(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	source := mustCreateWorkflowBead(t, store, beads.Bead{Title: "work item", Type: "task"})
	workflow := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:         beadmeta.KindWorkflow,
			beadmeta.SourceBeadIDMetadataKey: source.ID,
			"gc.formula_contract":            "graph.v2",
		},
	})
	body := mustCreateWorkflowBead(t, store, beads.Bead{
		Title:  "body",
		Type:   "task",
		Status: "closed",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindScope,
			beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleBody,
			beadmeta.RootBeadIDMetadataKey: workflow.ID,
			beadmeta.OutcomeMetadataKey:    "passed",
		},
	})
	finalizer := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "Finalize workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindWorkflowFinalize,
			beadmeta.RootBeadIDMetadataKey: workflow.ID,
		},
	})
	mustDepAdd(t, store, finalizer.ID, body.ID, "blocks")
	mustDepAdd(t, store, workflow.ID, finalizer.ID, "blocks")

	if _, err := ProcessControl(beadstest.Graph(store), finalizer, ProcessOptions{Work: beadstest.Work(store)}); err != nil {
		t.Fatalf("ProcessControl(workflow-finalize): %v", err)
	}
	root := mustGetBead(t, store, workflow.ID)
	if root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("workflow root %s = %s outcome=%q, want closed fail for body outcome %q", workflow.ID, root.Status, root.Metadata[beadmeta.OutcomeMetadataKey], "passed")
	}
	if got := mustGetBead(t, store, source.ID).Metadata[beadmeta.FailureSubjectMetadataKey]; got != body.ID {
		t.Fatalf("source bead gc.failure_subject = %q, want the scope body %s", got, body.ID)
	}
}

func TestBeadOutcomeFailedFailsClosedForScopeBodies(t *testing.T) {
	t.Parallel()

	body := func(outcome string) beads.Bead {
		return beads.Bead{ID: "body", Status: "closed", Metadata: map[string]string{
			beadmeta.KindMetadataKey:      beadmeta.KindScope,
			beadmeta.ScopeRoleMetadataKey: beadmeta.ScopeRoleBody,
			beadmeta.OutcomeMetadataKey:   outcome,
		}}
	}
	for _, tc := range []struct {
		name    string
		outcome string
		want    bool
	}{
		{name: "pass", outcome: beadmeta.OutcomePass, want: false},
		{name: "padded pass", outcome: " pass\n", want: false},
		{name: "skipped", outcome: beadmeta.OutcomeSkipped, want: false},
		{name: "canceled", outcome: beadmeta.OutcomeCanceled, want: false},
		{name: "fail", outcome: beadmeta.OutcomeFail, want: true},
		{name: "unrecognized passed", outcome: "passed", want: true},
		{name: "unrecognized success", outcome: "success", want: true},
		{name: "no verdict", outcome: "", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := beadOutcomeFailed(body(tc.outcome)); got != tc.want {
				t.Fatalf("beadOutcomeFailed(scope body outcome=%q) = %v, want %v", tc.outcome, got, tc.want)
			}
		})
	}
}

// TestFanoutRecordsTheVerdictOnABareClosedScopeBody covers a scope whose last
// open member is a fanout (no scope-check) while its body was closed out of
// band: the fanout's close must record the body's verdict rather than adopt
// the bare close as an earlier settle of its own.
func TestFanoutRecordsTheVerdictOnABareClosedScopeBody(t *testing.T) {
	f := newScopedFanoutFixture(t, emptyFanoutSource)
	rootID := f.fanout.Metadata[beadmeta.RootBeadIDMetadataKey]
	teardown := mustCreateWorkflowBead(t, f.store, beads.Bead{Title: "cleanup-worktree", Type: "task", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey: rootID,
		beadmeta.StepRefMetadataKey:    "demo.cleanup-worktree",
	}})
	mustDepAdd(t, f.store, teardown.ID, f.body.ID, "blocks")
	if err := f.store.Close(f.body.ID); err != nil {
		t.Fatalf("force-closing body %s: %v", f.body.ID, err)
	}
	assertNotReady(t, f.store, rootID, teardown.ID)

	result, err := ProcessControl(beadstest.Graph(f.store), mustGetBead(t, f.store, f.fanout.ID), ProcessOptions{Work: beadstest.Work(f.store)})
	if err != nil {
		t.Fatalf("ProcessControl(fanout): %v", err)
	}
	if result.Action == scopeSettledAction {
		t.Fatalf("Action = %q: the fanout adopted the bare close as its own settle", result.Action)
	}
	if got := mustGetBead(t, f.store, f.body.ID).Metadata[beadmeta.OutcomeMetadataKey]; got != beadmeta.OutcomePass {
		t.Fatalf("body %s gc.outcome = %q, want %q", f.body.ID, got, beadmeta.OutcomePass)
	}
	if fanout := mustGetBead(t, f.store, f.fanout.ID); fanout.Status != "closed" {
		t.Fatalf("fanout status = %s, want closed", fanout.Status)
	}
	if !readyIDs(t, f.store)[teardown.ID] {
		t.Fatalf("teardown %s is not Ready after the scope body got its verdict", teardown.ID)
	}
}

// outcomelessNonScopeBodies are beads other than a scope body closed with
// neither gc.outcome nor gc.work_outcome. The fail-open these keep (ga-a7v0ex)
// is untouched by the scope body verdict rule.
func outcomelessNonScopeBodies(rootID string) []beads.Bead {
	return []beads.Bead{
		{Title: "plain step", Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: rootID,
			beadmeta.StepRefMetadataKey:    "demo.report",
		}},
		{Title: "retry attempt", Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey:    rootID,
			beadmeta.StepRefMetadataKey:       "demo.implement.attempt.1",
			beadmeta.AttemptMetadataKey:       "1",
			beadmeta.LogicalBeadIDMetadataKey: "gc-99",
		}},
		{Title: "logical retry bead", Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: rootID,
			beadmeta.KindMetadataKey:       beadmeta.KindRetry,
			beadmeta.StepRefMetadataKey:    "demo.implement",
		}},
		{Title: "scope-check control", Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: rootID,
			beadmeta.KindMetadataKey:       beadmeta.KindScopeCheck,
			beadmeta.ScopeRefMetadataKey:   "body",
			beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleControl,
		}},
	}
}

func TestBeadOutcomeFailedKeepsOutcomelessNonScopeBodiesPassing(t *testing.T) {
	t.Parallel()

	for _, bead := range outcomelessNonScopeBodies("gc-1") {
		bead.Status = "closed"
		t.Run(bead.Title, func(t *testing.T) {
			if beadOutcomeFailed(bead) {
				t.Fatalf("beadOutcomeFailed(%s closed with no outcome) = true, want false", bead.Title)
			}
		})
	}
}

func TestOutcomelessNonScopeBodiesReleaseDependentsAndFinalizePass(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	workflow := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey: beadmeta.KindWorkflow,
			"gc.formula_contract":    "graph.v2",
		},
	})
	finalizer := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "Finalize workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindWorkflowFinalize,
			beadmeta.RootBeadIDMetadataKey: workflow.ID,
		},
	})
	mustDepAdd(t, store, workflow.ID, finalizer.ID, "blocks")
	var dependents []string
	for _, blocker := range outcomelessNonScopeBodies(workflow.ID) {
		blocker.Type = "task"
		blocker.Status = "closed"
		created := mustCreateWorkflowBead(t, store, blocker)
		dependent := mustCreateWorkflowBead(t, store, beads.Bead{Title: "after " + blocker.Title, Type: "task"})
		mustDepAdd(t, store, dependent.ID, created.ID, "blocks")
		mustDepAdd(t, store, finalizer.ID, created.ID, "blocks")
		dependents = append(dependents, dependent.ID)
	}

	ready := readyIDs(t, store)
	for _, id := range dependents {
		if !ready[id] {
			t.Fatalf("%s is not Ready behind a non-scope bead closed with no outcome", id)
		}
	}
	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, finalizer.ID), ProcessOptions{Work: beadstest.Work(store)}); err != nil {
		t.Fatalf("ProcessControl(workflow-finalize): %v", err)
	}
	root := mustGetBead(t, store, workflow.ID)
	if root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("workflow root %s = %s outcome=%q, want closed pass", workflow.ID, root.Status, root.Metadata[beadmeta.OutcomeMetadataKey])
	}
}

// TestScopedControlCloseRecordsVerdictOnBareClosedBody covers both
// scope-check-exempt controls that settle their own scope: when a fanout or
// drain is the last open member of a scope whose body was closed out of band
// with no gc.outcome, closing that control pass must record gc.outcome=pass on
// the body, not report scope-settled, and release the teardown step.
func TestScopedControlCloseRecordsVerdictOnBareClosedBody(t *testing.T) {
	for _, kind := range []string{beadmeta.KindFanout, beadmeta.KindDrain} {
		t.Run(kind, func(t *testing.T) {
			store := beads.NewMemStore()
			workflow := mustCreateWorkflowBead(t, store, beads.Bead{
				Title: "mol", Type: "task",
				Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow, "gc.formula_contract": "graph.v2"},
			})
			body := mustCreateWorkflowBead(t, store, beads.Bead{
				Title:  "body",
				Type:   "task",
				Status: "closed",
				Metadata: map[string]string{
					beadmeta.KindMetadataKey:       beadmeta.KindScope,
					beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleBody,
					beadmeta.StepRefMetadataKey:    "mol-x.body",
					beadmeta.RootBeadIDMetadataKey: workflow.ID,
				},
			})
			control := mustCreateWorkflowBead(t, store, beads.Bead{
				Title: kind + " control", Type: "task",
				Metadata: map[string]string{
					beadmeta.KindMetadataKey:       kind,
					beadmeta.ScopeRefMetadataKey:   "body",
					beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleControl,
					beadmeta.StepRefMetadataKey:    "mol-x." + kind,
					beadmeta.RootBeadIDMetadataKey: workflow.ID,
				},
			})
			teardown := mustCreateWorkflowBead(t, store, beads.Bead{
				Title: "cleanup", Type: "task",
				Metadata: map[string]string{
					beadmeta.ScopeRefMetadataKey:   "body",
					beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleTeardown,
					beadmeta.StepRefMetadataKey:    "mol-x.cleanup",
					beadmeta.RootBeadIDMetadataKey: workflow.ID,
				},
			})
			mustDepAdd(t, store, teardown.ID, body.ID, "blocks")
			if readyIDs(t, store)[teardown.ID] {
				t.Fatalf("premise: teardown %s is Ready while the body has no verdict", teardown.ID)
			}

			result, err := closeScopedControl(beadstest.Graph(store), control.ID,
				map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}, kind+"-pass",
				ProcessOptions{Work: beadstest.Work(store)})
			if err != nil {
				t.Fatalf("closeScopedControl(%s): %v", kind, err)
			}
			if result.Action == scopeSettledAction {
				t.Fatalf("closeScopedControl(%s) action = %q; the scope was never settled by an earlier close, so this close must do the settling", kind, result.Action)
			}
			if result.Action != kind+"-pass" {
				t.Fatalf("closeScopedControl(%s) action = %q, want %q", kind, result.Action, kind+"-pass")
			}
			if got := mustGetBead(t, store, body.ID).Metadata[beadmeta.OutcomeMetadataKey]; got != beadmeta.OutcomePass {
				t.Fatalf("body %s carries gc.outcome=%q after the %s control closed pass, want pass", body.ID, got, kind)
			}
			if !readyIDs(t, store)[teardown.ID] {
				t.Fatalf("teardown %s is not Ready after the body's verdict was recorded", teardown.ID)
			}
		})
	}
}

// TestScopeBodyBareCloseThenRunCancelReleasesTheTeardown cancels the run after
// its scope body was closed out of band. The cancel spares the teardown tail
// so it can release the run's resources, and it closes everything else, so the
// scope never converges. The cancel must therefore record its own outcome as
// the body's verdict, or the teardown waits for one forever.
func TestScopeBodyBareCloseThenRunCancelReleasesTheTeardown(t *testing.T) {
	fx := cookScopedWorkWithBareClosedBody(t)
	assertNotReady(t, fx.store, fx.rootID, fx.teardown...)

	// What POST /runs/{id}/cancel runs for each workflow root (cancelWorkflowRoot).
	storeMolecule := beadstest.GraphMolecule(fx.store)
	exclude, err := molecule.TeardownTailExclusion(storeMolecule, fx.rootID)
	if err != nil {
		t.Fatalf("TeardownTailExclusion: %v", err)
	}
	if _, err := sourceworkflow.CloseWorkflowSubtreeAsExcept(storeMolecule, fx.rootID, beadmeta.OutcomeCanceled, "run canceled", map[string]string{beadmeta.CancelRequestedMetadataKey: "true"}, exclude); err != nil {
		t.Fatalf("canceling the run: %v", err)
	}

	body := mustGetBead(t, fx.store, fx.bodyID)
	if got := body.Metadata[beadmeta.OutcomeMetadataKey]; got != beadmeta.OutcomeCanceled {
		t.Fatalf("body %s gc.outcome = %q after the cancel, want %q:\n%s", fx.bodyID, got, beadmeta.OutcomeCanceled, memberReport(t, fx.store, fx.rootID))
	}
	handed := runMoleculeByReadiness(t, fx.store, fx.rootID, passingWorker, nil)
	if !handed[fx.teardown[0]] {
		t.Fatalf("teardown attempt %s never became Ready after the run was canceled:\n%s", fx.teardown[0], memberReport(t, fx.store, fx.rootID))
	}
}

// TestScopeBodyBareCloseThenRootClosedByHandReleasesTheTeardown closes the root
// by hand after the scope body was closed out of band. No sweep follows a hand
// close: the dispatcher closes each control under the settled root as it
// becomes ready, so the scope never converges either. Closing a scope-check
// that way must record skipped as its body's verdict, so the teardown runs.
func TestScopeBodyBareCloseThenRootClosedByHandReleasesTheTeardown(t *testing.T) {
	fx := cookScopedWorkWithBareClosedBody(t)
	fx.stampRootStoreRef(t)
	if err := fx.store.Close(fx.rootID); err != nil {
		t.Fatalf("closing root %s by hand: %v", fx.rootID, err)
	}

	var traces []string
	handed := runMoleculeByReadiness(t, fx.store, fx.rootID, passingWorker, func(format string, args ...any) {
		traces = append(traces, fmt.Sprintf(format, args...))
	})

	body := mustGetBead(t, fx.store, fx.bodyID)
	if got := body.Metadata[beadmeta.OutcomeMetadataKey]; got != beadmeta.OutcomeSkipped {
		t.Fatalf("body %s gc.outcome = %q under the hand-closed root, want %q:\n%s", fx.bodyID, got, beadmeta.OutcomeSkipped, memberReport(t, fx.store, fx.rootID))
	}
	if !handed[fx.teardown[0]] {
		t.Fatalf("teardown attempt %s never became Ready under the hand-closed root:\n%s", fx.teardown[0], memberReport(t, fx.store, fx.rootID))
	}
	announced := false
	for _, line := range traces {
		if strings.Contains(line, "body="+fx.bodyID) && strings.Contains(line, "under stopped root") {
			announced = true
		}
	}
	if !announced {
		t.Fatalf("the dispatcher never announced recording the verdict of body %s; traces:\n%s", fx.bodyID, strings.Join(traces, "\n"))
	}
}

// TestScopeBodyBareCloseThenCancelMarkerReleasesTheTeardown stamps the run's
// cancel marker on the open root after the scope body was closed out of band.
// Run cancel writes that marker first and sweeps after it, so a dispatcher that
// reaches the marker before the sweep closes each control under the canceled
// root as it becomes ready, and the scope never converges. Closing a
// scope-check that way must record canceled as its body's verdict, so the
// teardown runs.
func TestScopeBodyBareCloseThenCancelMarkerReleasesTheTeardown(t *testing.T) {
	fx := cookScopedWorkWithBareClosedBody(t)
	fx.stampRootStoreRef(t)
	if err := fx.store.SetMetadata(fx.rootID, beadmeta.CancelRequestedMetadataKey, "true"); err != nil {
		t.Fatalf("stamping the cancel marker on root %s: %v", fx.rootID, err)
	}

	handed := runMoleculeByReadiness(t, fx.store, fx.rootID, passingWorker, nil)

	body := mustGetBead(t, fx.store, fx.bodyID)
	if got := body.Metadata[beadmeta.OutcomeMetadataKey]; got != beadmeta.OutcomeCanceled {
		t.Fatalf("body %s gc.outcome = %q under the cancel marker, want %q:\n%s", fx.bodyID, got, beadmeta.OutcomeCanceled, memberReport(t, fx.store, fx.rootID))
	}
	if !handed[fx.teardown[0]] {
		t.Fatalf("teardown attempt %s never became Ready under the cancel marker:\n%s", fx.teardown[0], memberReport(t, fx.store, fx.rootID))
	}
}

// TestProcessDrainWaitsForAScopeBodyVerdict offers a drain whose predecessor is
// a scope body closed without a verdict, as a reader that skips the readiness
// veto (bd's own ready) can. The body has no outcome to judge yet, so the drain
// must stay pending rather than close predecessor_failed and fail a run whose
// scope may still pass; once the verdict is recorded it expands as usual.
func TestProcessDrainWaitsForAScopeBodyVerdict(t *testing.T) {
	dir := t.TempDir()
	writeDrainItemFormula(t, dir)
	fx := seedDrainBehindPredecessor(t, map[string]string{
		beadmeta.KindMetadataKey:      beadmeta.KindScope,
		beadmeta.ScopeRoleMetadataKey: beadmeta.ScopeRoleBody,
	})
	opts := ProcessOptions{Work: beadstest.Work(fx.store), FormulaSearchPaths: []string{dir}}

	_, err := ProcessControl(beadstest.Graph(fx.store), mustGetBead(t, fx.store, fx.drain.ID), opts)
	if !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(drain behind a body awaiting its verdict) = %v, want ErrControlPending", err)
	}
	if drain := mustGetBead(t, fx.store, fx.drain.ID); drain.Status != "open" {
		t.Fatalf("drain %s = %s outcome=%q, want it left open until the body's verdict is recorded", drain.ID, drain.Status, drain.Metadata[beadmeta.OutcomeMetadataKey])
	}

	if err := fx.store.SetMetadata(fx.predecessor.ID, beadmeta.OutcomeMetadataKey, beadmeta.OutcomePass); err != nil {
		t.Fatalf("recording the body's verdict: %v", err)
	}
	result, err := ProcessControl(beadstest.Graph(fx.store), mustGetBead(t, fx.store, fx.drain.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl(drain behind a passed body): %v", err)
	}
	if result.Action != "drain-expanded" {
		t.Fatalf("result = %+v, want drain-expanded once the body passed", result)
	}
}

// TestProcessFanoutWaitsForAScopeBodyVerdict is the fanout half of the drain
// test above: a fanout whose source is a scope body closed without a verdict,
// as a reader that skips the readiness veto (bd's own ready) can offer it. The
// body has no outcome to judge yet, so the fanout must stay pending, neither
// closing fail nor expanding early; once the verdict is recorded it expands as
// usual.
func TestProcessFanoutWaitsForAScopeBodyVerdict(t *testing.T) {
	dir := t.TempDir()
	expansion := `
formula = "expansion-review"
type = "expansion"
version = 2
contract = "graph.v2"

[[template]]
id = "{target}.review"
title = "Review {reviewer}"
`
	if err := os.WriteFile(filepath.Join(dir, "expansion-review.toml"), []byte(expansion), 0o644); err != nil {
		t.Fatalf("writing expansion formula: %v", err)
	}
	store := beads.NewMemStore()
	workflow := mustCreateWorkflowBead(t, store, beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey: beadmeta.KindWorkflow,
		"gc.formula_contract":    "graph.v2",
	}})
	body := mustCreateWorkflowBead(t, store, beads.Bead{Title: "body", Type: "task", Status: "closed", Metadata: map[string]string{
		beadmeta.KindMetadataKey:       beadmeta.KindScope,
		beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleBody,
		beadmeta.StepRefMetadataKey:    "demo.body",
		beadmeta.RootBeadIDMetadataKey: workflow.ID,
		beadmeta.OutputJSONMetadataKey: `{"items":[{"name":"claude"}]}`,
	}})
	fanout := mustCreateWorkflowBead(t, store, beads.Bead{Title: "fanout", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:       beadmeta.KindFanout,
		beadmeta.RootBeadIDMetadataKey: workflow.ID,
		beadmeta.ControlForMetadataKey: "demo.body",
		beadmeta.ForEachMetadataKey:    "output.items",
		beadmeta.BondMetadataKey:       "expansion-review",
		beadmeta.BondVarsMetadataKey:   `{"reviewer":"{item.name}"}`,
		beadmeta.FanoutModeMetadataKey: "parallel",
	}})
	mustDepAdd(t, store, fanout.ID, body.ID, "blocks")
	opts := ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{dir}}

	_, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, fanout.ID), opts)
	if !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(fanout over a body awaiting its verdict) = %v, want ErrControlPending", err)
	}
	if got := mustGetBead(t, store, fanout.ID); got.Status != "open" || got.Metadata[beadmeta.FanoutStateMetadataKey] != "" {
		t.Fatalf("fanout %s = %s outcome=%q fanout_state=%q, want it left open and unspawned until the body's verdict is recorded", got.ID, got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], got.Metadata[beadmeta.FanoutStateMetadataKey])
	}

	if err := store.SetMetadata(body.ID, beadmeta.OutcomeMetadataKey, beadmeta.OutcomePass); err != nil {
		t.Fatalf("recording the body's verdict: %v", err)
	}
	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, fanout.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl(fanout over a passed body): %v", err)
	}
	if result.Action != "fanout-spawn" || result.Created == 0 {
		t.Fatalf("result = %+v, want fanout-spawn with its fragment created once the body passed", result)
	}
}
