package dispatch

import (
	"errors"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// A worker that stops without finishing closes its step with
// gc.work_outcome=blocked (ga-cl5l4d). The readiness veto releases the
// workflow's control beads behind such a step, and the dispatcher reads the
// blocked close as a failure that settles the workflow: never as success, and
// never as a repairable failure to try again.

// blockedClose returns the close metadata of a step its worker closed blocked
// with gc.failure_reason=needs_operator, the given gc.outcome (none when
// empty) and gc.failure_class (none when empty).
func blockedClose(outcome, class string) map[string]string {
	meta := map[string]string{
		beadmeta.WorkOutcomeMetadataKey:   beadmeta.WorkOutcomeBlocked,
		beadmeta.FailureReasonMetadataKey: "needs_operator",
	}
	if outcome != "" {
		meta[beadmeta.OutcomeMetadataKey] = outcome
	}
	if class != "" {
		meta[beadmeta.FailureClassMetadataKey] = class
	}
	return meta
}

// withMetadata returns base with extra layered over it, as a fresh map.
func withMetadata(base, extra map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// withoutFailureReason returns meta without its gc.failure_reason, as a fresh
// map: a blocked close whose worker named no reason.
func withoutFailureReason(meta map[string]string) map[string]string {
	out := withMetadata(meta, nil)
	delete(out, beadmeta.FailureReasonMetadataKey)
	return out
}

// serveReadyControls processes, until none makes progress, only the control
// beads store.Ready offers: a control the readiness veto withholds never runs.
func serveReadyControls(t *testing.T, store *beads.MemStore, opts ProcessOptions) {
	t.Helper()
	for cycle := 0; cycle < 50; cycle++ {
		ready, err := store.Ready()
		if err != nil {
			t.Fatalf("store.Ready: %v", err)
		}
		progressed := false
		for _, b := range ready {
			if !beadmeta.IsControlKind(b.Metadata[beadmeta.KindMetadataKey]) {
				continue
			}
			result, err := ProcessControl(beadstest.Graph(store), b, opts)
			if errors.Is(err, ErrControlPending) {
				continue
			}
			if err != nil {
				t.Fatalf("ProcessControl(%s kind=%s): %v", b.ID, b.Metadata[beadmeta.KindMetadataKey], err)
			}
			if result.Processed {
				progressed = true
				break
			}
		}
		if !progressed {
			return
		}
	}
	t.Fatal("ready controls did not reach quiescence within 50 cycles")
}

// TestBlockedStepWorkflowSettlesFailed is the headline regression: a scoped
// step closed blocked, with gc.outcome=fail or with no gc.outcome at all,
// settles its workflow failed when only the controls Ready offers run. The
// scope-check aborts the scope, the scope body keeps the step's record as its
// failure subject (work_outcome_blocked when the step named no reason), and
// the finalizer closes the root failed.
func TestBlockedStepWorkflowSettlesFailed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		close      map[string]string
		wantReason string
	}{
		{"explicit fail, transient class", blockedClose(beadmeta.OutcomeFail, beadmeta.FailureClassTransient), "needs_operator"},
		{"no outcome", blockedClose("", ""), "needs_operator"},
		{"no outcome, no reason", withoutFailureReason(blockedClose("", "")), workOutcomeBlockedReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := beads.NewMemStore()
			workflow := mustCreateWorkflowBead(t, store, beads.Bead{
				Title: "workflow",
				Type:  "task",
				Metadata: map[string]string{
					beadmeta.KindMetadataKey: "workflow",
					"gc.formula_contract":    "graph.v2",
				},
			})
			body := mustCreateWorkflowBead(t, store, beads.Bead{
				Title: "body",
				Type:  "task",
				Metadata: map[string]string{
					beadmeta.KindMetadataKey:       beadmeta.KindScope,
					beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleBody,
					beadmeta.RootBeadIDMetadataKey: workflow.ID,
					beadmeta.StepRefMetadataKey:    "demo.body",
				},
			})
			step := mustCreateWorkflowBead(t, store, beads.Bead{
				Title:  "implement",
				Type:   "task",
				Status: "closed",
				Metadata: withMetadata(map[string]string{
					beadmeta.RootBeadIDMetadataKey: workflow.ID,
					beadmeta.StepRefMetadataKey:    "demo.implement",
					beadmeta.ScopeRefMetadataKey:   "body",
					beadmeta.ScopeRoleMetadataKey:  "member",
				}, tc.close),
			})
			check := mustCreateWorkflowBead(t, store, beads.Bead{
				Title: "Finalize scope for implement",
				Type:  "task",
				Metadata: map[string]string{
					beadmeta.KindMetadataKey:       beadmeta.KindScopeCheck,
					beadmeta.RootBeadIDMetadataKey: workflow.ID,
					beadmeta.ScopeRefMetadataKey:   "body",
					beadmeta.ScopeRoleMetadataKey:  "control",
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
			mustDepAdd(t, store, check.ID, step.ID, "blocks")
			mustDepAdd(t, store, body.ID, check.ID, "blocks")
			mustDepAdd(t, store, finalizer.ID, body.ID, "blocks")
			mustDepAdd(t, store, workflow.ID, finalizer.ID, "blocks")

			serveReadyControls(t, store, ProcessOptions{Work: beadstest.Work(store)})

			rootAfter := mustGetBead(t, store, workflow.ID)
			if rootAfter.Status != "closed" || rootAfter.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
				t.Fatalf("workflow root = status %q outcome %q, want closed/fail", rootAfter.Status, rootAfter.Metadata[beadmeta.OutcomeMetadataKey])
			}
			bodyAfter := mustGetBead(t, store, body.ID)
			for key, want := range map[string]string{
				beadmeta.OutcomeMetadataKey:        beadmeta.OutcomeFail,
				beadmeta.FailureClassMetadataKey:   beadmeta.FailureClassHard,
				beadmeta.FailureReasonMetadataKey:  tc.wantReason,
				beadmeta.FailureSubjectMetadataKey: step.ID,
			} {
				if got := bodyAfter.Metadata[key]; got != want {
					t.Errorf("scope body %s = %q, want %q", key, got, want)
				}
			}
			for _, id := range []string{check.ID, finalizer.ID} {
				if got := mustGetBead(t, store, id); got.Status != "closed" {
					t.Errorf("control %s (%s) status = %q, want closed", id, got.Metadata[beadmeta.KindMetadataKey], got.Status)
				}
			}
		})
	}
}

// TestFanoutBehindBlockedSourceFailsWithoutExpanding pins that a fanout whose
// same-workflow source closed blocked with no gc.outcome closes failed and
// creates no child work: the blocked close is no output to expand.
func TestFanoutBehindBlockedSourceFailsWithoutExpanding(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	workflow := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey: "workflow",
			"gc.formula_contract":    "graph.v2",
		},
	})
	source := mustCreateWorkflowBead(t, store, beads.Bead{
		Title:  "survey",
		Type:   "task",
		Status: "closed",
		Metadata: withMetadata(map[string]string{
			beadmeta.RootBeadIDMetadataKey: workflow.ID,
			beadmeta.StepRefMetadataKey:    "demo.survey",
		}, blockedClose("", "")),
	})
	fanout := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "Expand fanout for survey",
		Type:  "task",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindFanout,
			beadmeta.RootBeadIDMetadataKey: workflow.ID,
			beadmeta.ControlForMetadataKey: "demo.survey",
			beadmeta.ForEachMetadataKey:    "output.items",
			"gc.bond":                      "expansion-review",
		},
	})
	mustDepAdd(t, store, fanout.ID, source.ID, "blocks")
	before, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("listing beads: %v", err)
	}

	result, err := ProcessControl(beadstest.Graph(store), fanout, ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{t.TempDir()}})
	if err != nil {
		t.Fatalf("ProcessControl(fanout): %v", err)
	}
	if !result.Processed || result.Action != "fanout-fail" || result.Created != 0 {
		t.Fatalf("result = %+v, want processed fanout-fail with nothing created", result)
	}
	fanoutAfter := mustGetBead(t, store, fanout.ID)
	if fanoutAfter.Status != "closed" || fanoutAfter.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("fanout = status %q outcome %q, want closed/fail", fanoutAfter.Status, fanoutAfter.Metadata[beadmeta.OutcomeMetadataKey])
	}
	after, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("listing beads: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("fanout behind a blocked source created %d beads", len(after)-len(before))
	}
}

// TestRetryAttemptClosedBlockedHardFails covers AC-5: an attempt its worker
// closed blocked carries a transient class, yet no further attempt could finish
// the work, so both retry entry points settle the logical bead hard instead of
// minting the next attempt.
func TestRetryAttemptClosedBlockedHardFails(t *testing.T) {
	t.Parallel()

	t.Run("retry control", func(t *testing.T) {
		t.Parallel()
		store := beads.NewMemStore()
		root := mustCreate(t, store, beads.Bead{
			Title:    "workflow",
			Metadata: map[string]string{"gc.kind": "workflow"},
		})
		control := mustCreate(t, store, beads.Bead{
			Title: "review",
			Metadata: map[string]string{
				"gc.kind":             "retry",
				"gc.root_bead_id":     root.ID,
				"gc.step_ref":         "mol-test.review",
				"gc.step_id":          "review",
				"gc.max_attempts":     "3",
				"gc.on_exhausted":     "hard_fail",
				"gc.source_step_spec": `{"id":"review","title":"Review","type":"task","retry":{"max_attempts":3}}`,
				"gc.control_epoch":    "1",
			},
		})
		attempt1 := mustCreate(t, store, beads.Bead{
			Title: "review attempt 1",
			Metadata: withMetadata(blockedClose(beadmeta.OutcomeFail, beadmeta.FailureClassTransient), map[string]string{
				"gc.root_bead_id": root.ID,
				"gc.step_ref":     "mol-test.review.attempt.1",
				"gc.attempt":      "1",
			}),
		})
		mustClose(t, store, attempt1.ID)
		mustDep(t, store, control.ID, attempt1.ID, "blocks")

		result, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
		if err != nil {
			t.Fatalf("processRetryControl: %v", err)
		}
		if result.Action != "hard-fail" {
			t.Fatalf("action = %q, want hard-fail", result.Action)
		}
		requireSettledHard(t, mustGet(t, store, control.ID), "needs_operator")
		requireNoSecondAttempt(t, store)
	})

	t.Run("retry eval", func(t *testing.T) {
		t.Parallel()
		store, logical, eval1 := newRetryEvalOrderingFixture(t, blockedClose(beadmeta.OutcomeFail, beadmeta.FailureClassTransient))

		result, err := ProcessControl(beadstest.Graph(store), eval1, ProcessOptions{Work: beadstest.Work(store)})
		if err != nil {
			t.Fatalf("ProcessControl(retry-eval blocked): %v", err)
		}
		if !result.Processed || result.Action != "hard-fail" {
			t.Fatalf("result = %+v, want processed hard-fail", result)
		}
		requireSettledHard(t, mustGetBead(t, store, logical.ID), "needs_operator")
		requireNoSecondAttempt(t, store.MemStore)
	})

	t.Run("no reason names the blocked close", func(t *testing.T) {
		t.Parallel()
		subject := beads.Bead{Status: "closed", Metadata: map[string]string{
			beadmeta.WorkOutcomeMetadataKey:  beadmeta.WorkOutcomeBlocked,
			beadmeta.OutcomeMetadataKey:      beadmeta.OutcomeFail,
			beadmeta.FailureClassMetadataKey: beadmeta.FailureClassTransient,
		}}
		got := classifyRetryAttempt(subject)
		if got.Outcome != "hard" || got.Reason != workOutcomeBlockedReason {
			t.Fatalf("classifyRetryAttempt = %+v, want hard/%s", got, workOutcomeBlockedReason)
		}
	})
}

// requireSettledHard asserts a retry logical bead closed as a terminal hard
// failure carrying reason.
func requireSettledHard(t *testing.T, logical beads.Bead, reason string) {
	t.Helper()
	if logical.Status != "closed" {
		t.Fatalf("logical status = %q, want closed", logical.Status)
	}
	for key, want := range map[string]string{
		beadmeta.OutcomeMetadataKey:          beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:     beadmeta.FailureClassHard,
		beadmeta.FailureReasonMetadataKey:    reason,
		beadmeta.FinalDispositionMetadataKey: beadmeta.DispositionHardFail,
	} {
		if got := logical.Metadata[key]; got != want {
			t.Errorf("logical %s = %q, want %q", key, got, want)
		}
	}
}

// requireNoSecondAttempt asserts no attempt 2 was minted.
func requireNoSecondAttempt(t *testing.T, store *beads.MemStore) {
	t.Helper()
	second, err := store.ListByMetadata(map[string]string{"gc.attempt": "2"}, 0, beads.IncludeClosed)
	if err != nil {
		t.Fatalf("ListByMetadata(gc.attempt=2): %v", err)
	}
	if len(second) != 0 {
		t.Fatalf("minted %d second attempts behind a blocked close", len(second))
	}
}

// compiledScopedRalphFormula is a ralph whose iterations are scopes over one
// child step without a retry of its own, so a child failure aborts the
// iteration directly.
const compiledScopedRalphFormula = `formula = "scoped-ralph-blocked"
version = 2
contract = "graph.v2"

[[steps]]
id = "loop"
title = "Loop"

[steps.ralph]
max_attempts = 5

[steps.ralph.check]
mode = "exec"
path = "` + ralphHardFailCheckScript + `"
timeout = "30s"

[[steps.children]]
id = "work"
title = "Work"
`

// TestRalphIterationClosedBlockedHardFails covers AC-6: a ralph iteration whose
// worker closed it blocked, failed or with no gc.outcome, and without a hard
// class, settles the loop hard in that iteration instead of spawning the next
// one. The failure reason is the worker's, or work_outcome_blocked when it
// named none.
func TestRalphIterationClosedBlockedHardFails(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		formula string
		file    string
		ralph   string
		step    string
		close   map[string]string
		reason  string
	}{
		{name: "simple transient", formula: compiledSimpleRalphFormula, file: "simple-ralph-hard-fail", ralph: "implement", step: "implement", close: blockedClose(beadmeta.OutcomeFail, beadmeta.FailureClassTransient), reason: "needs_operator"},
		{name: "simple no class", formula: compiledSimpleRalphFormula, file: "simple-ralph-hard-fail", ralph: "implement", step: "implement", close: blockedClose(beadmeta.OutcomeFail, ""), reason: "needs_operator"},
		{name: "simple no outcome", formula: compiledSimpleRalphFormula, file: "simple-ralph-hard-fail", ralph: "implement", step: "implement", close: blockedClose("", ""), reason: "needs_operator"},
		{name: "simple no outcome, no reason", formula: compiledSimpleRalphFormula, file: "simple-ralph-hard-fail", ralph: "implement", step: "implement", close: withoutFailureReason(blockedClose("", "")), reason: workOutcomeBlockedReason},
		{name: "scoped transient", formula: compiledScopedRalphFormula, file: "scoped-ralph-blocked", ralph: "loop", step: "work", close: blockedClose(beadmeta.OutcomeFail, beadmeta.FailureClassTransient), reason: "needs_operator"},
		{name: "scoped no outcome, no reason", formula: compiledScopedRalphFormula, file: "scoped-ralph-blocked", ralph: "loop", step: "work", close: withoutFailureReason(blockedClose("", "")), reason: workOutcomeBlockedReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			city := newCompiledRalphCity(t, tc.file, tc.formula, 0)
			policy := func(step string, iteration int) map[string]string {
				if step == tc.step && iteration == 1 {
					return tc.close
				}
				return workerPass
			}
			fx := buildCompiledRalphFixture(t, identityStore, city, shapeUnlinked, policy)
			serveCompiledRalph(t, fx)
			ledger := snapshotLedger(t, fx.ledger)

			requireRalphHardFailed(t, ledger, tc.ralph, 1, tc.reason)
			requireClosedWithOutcome(t, ledger, 0, fx.rootID, beadmeta.OutcomeFail)
		})
	}

	// The check-driven loop settles a subject its worker closed blocked
	// without running the check script, so a gate that would pass cannot
	// settle an attempt that never finished, whether or not it failed.
	const gateRan = "check-script-ran"
	for _, tc := range []struct {
		name   string
		exit   string
		close  map[string]string
		reason string
	}{
		{name: "check driven with failing gate", exit: "1", close: blockedClose(beadmeta.OutcomeFail, beadmeta.FailureClassTransient), reason: "needs_operator"},
		{name: "check driven with passing gate", exit: "0", close: blockedClose("", beadmeta.FailureClassTransient), reason: "needs_operator"},
		{name: "check driven with passing gate, no reason", exit: "0", close: withoutFailureReason(blockedClose("", "")), reason: workOutcomeBlockedReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cityPath := t.TempDir()
			checkPath := writeCheckScript(t, cityPath, "check.sh", "#!/bin/bash\necho "+gateRan+"\nexit "+tc.exit+"\n")
			store, logical, run1, check1 := newSimpleRalphLoop(t, "implement", checkPath, 5)
			if err := store.SetMetadataBatch(run1.ID, tc.close); err != nil {
				t.Fatalf("stamp blocked close: %v", err)
			}
			if err := store.Close(run1.ID); err != nil {
				t.Fatalf("close run1: %v", err)
			}

			result, err := ProcessControl(beadstest.Graph(store), check1, ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath})
			if err != nil {
				t.Fatalf("ProcessControl(check1): %v", err)
			}
			if !result.Processed || result.Action != "hard-fail" {
				t.Fatalf("result = %+v, want processed hard-fail", result)
			}
			requireSettledHard(t, mustGetBead(t, store, logical.ID), tc.reason)
			if got := mustGetBead(t, store, logical.ID).Metadata[beadmeta.FailedAttemptMetadataKey]; got != "1" {
				t.Errorf("logical %s = %q, want 1", beadmeta.FailedAttemptMetadataKey, got)
			}
			check := mustGetBead(t, store, check1.ID)
			if check.Status != "closed" || check.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
				t.Fatalf("check = status %q outcome %q, want closed/fail", check.Status, check.Metadata[beadmeta.OutcomeMetadataKey])
			}
			if stdout := check.Metadata[beadmeta.StdoutMetadataKey]; strings.Contains(stdout, gateRan) {
				t.Errorf("check script ran for a subject closed blocked (stdout %q), want it skipped", stdout)
			}
			requireNoSecondAttempt(t, store)
		})
	}
}

// TestBlockedWorkOutcomeKeepsExplicitNonFailureOutcomes covers AC-7: an
// explicit pass, skipped or canceled outcome outranks gc.work_outcome=blocked,
// so dispatch reads none of them as a failure, and the mol-do-work work bead
// that carries the hold under a passed step keeps holding ordinary work.
func TestBlockedWorkOutcomeKeepsExplicitNonFailureOutcomes(t *testing.T) {
	t.Parallel()

	blockedWith := func(outcome string, extra map[string]string) beads.Bead {
		meta := map[string]string{
			beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked,
			beadmeta.OutcomeMetadataKey:     outcome,
		}
		return beads.Bead{Status: "closed", Metadata: withMetadata(meta, extra)}
	}
	step := map[string]string{beadmeta.StepRefMetadataKey: "demo.implement"}

	for _, tc := range []struct {
		name        string
		bead        beads.Bead
		wantClassed retryEvalResult
	}{
		{name: "passed step", bead: blockedWith(beadmeta.OutcomePass, step), wantClassed: retryEvalResult{Outcome: "pass"}},
		{name: "passed work bead", bead: blockedWith(beadmeta.OutcomePass, nil), wantClassed: retryEvalResult{Outcome: "pass"}},
		{name: "skipped step", bead: blockedWith(beadmeta.OutcomeSkipped, step), wantClassed: retryEvalResult{Outcome: "transient", Reason: "invalid_outcome_value"}},
		{name: "canceled step", bead: blockedWith(beadmeta.OutcomeCanceled, step), wantClassed: retryEvalResult{Outcome: "canceled"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if closedBlocked(tc.bead) {
				t.Error("closedBlocked = true, want false")
			}
			if beadOutcomeFailed(tc.bead) {
				t.Error("beadOutcomeFailed = true, want false")
			}
			if closedWithHardFailure(tc.bead) {
				t.Error("closedWithHardFailure = true, want false")
			}
			if got := classifyRetryAttempt(tc.bead); got != tc.wantClassed {
				t.Errorf("classifyRetryAttempt = %+v, want %+v", got, tc.wantClassed)
			}
		})
	}

	t.Run("mol-do-work hold", func(t *testing.T) {
		t.Parallel()
		store := beads.NewMemStore()
		stepBead := mustCreate(t, store, beads.Bead{Title: "implement", Metadata: map[string]string{
			beadmeta.StepRefMetadataKey: "demo.implement",
			beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass,
		}})
		mustClose(t, store, stepBead.ID)
		work := mustCreate(t, store, beads.Bead{Title: "work", Metadata: map[string]string{
			beadmeta.OutcomeMetadataKey:     beadmeta.OutcomePass,
			beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked,
		}})
		mustClose(t, store, work.ID)
		dependent := mustCreate(t, store, beads.Bead{Title: "follow-on", Type: "task"})
		mustDep(t, store, dependent.ID, work.ID, "blocks")

		for _, b := range []beads.Bead{mustGet(t, store, stepBead.ID), mustGet(t, store, work.ID)} {
			if beadOutcomeFailed(b) || closedBlocked(b) {
				t.Errorf("%s (%s) read as failed, want passed", b.ID, b.Title)
			}
		}
		if got := beads.ReadinessWorkOutcome(mustGet(t, store, work.ID).Metadata); got != beadmeta.WorkOutcomeBlocked {
			t.Fatalf("work bead readiness outcome = %q, want %q", got, beadmeta.WorkOutcomeBlocked)
		}
		ready, err := store.Ready()
		if err != nil {
			t.Fatalf("Ready: %v", err)
		}
		for _, b := range ready {
			if b.ID == dependent.ID {
				t.Fatalf("ordinary work %s offered behind the work bead's blocked hold", dependent.ID)
			}
		}
	})
}
