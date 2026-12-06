package dispatch

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/molecule"
)

// heldRetryFixture is a workflow root, a retry control opted into
// on_hard_fail=hold, and its closed attempt 1.
type heldRetryFixture struct {
	root     beads.Bead
	control  beads.Bead
	attempt1 beads.Bead
}

// newHeldRetryFixture builds a root, an on_hard_fail=hold retry control with
// maxAttempts and a closed attempt 1 whose outcome metadata is attemptMeta.
// The control carries gc.root_store_ref, so ProcessControl's root gate is
// armed exactly as it is in production.
func newHeldRetryFixture(t *testing.T, store beads.Store, maxAttempts string, attemptMeta map[string]string) heldRetryFixture {
	t.Helper()
	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Type:     "molecule",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "approve",
		Metadata: map[string]string{
			"gc.kind":             "retry",
			"gc.root_bead_id":     root.ID,
			"gc.root_store_ref":   "rig:gascity",
			"gc.step_ref":         "mol-test.approve",
			"gc.step_id":          "approve",
			"gc.max_attempts":     maxAttempts,
			"gc.on_exhausted":     "hard_fail",
			"gc.on_hard_fail":     "hold",
			"gc.source_step_spec": `{"id":"approve","title":"Approve","type":"task","retry":{"max_attempts":` + maxAttempts + `,"on_hard_fail":"hold"}}`,
			"gc.control_epoch":    "1",
		},
	})
	meta := map[string]string{
		"gc.root_bead_id":  root.ID,
		"gc.step_ref":      "mol-test.approve.attempt.1",
		"gc.attempt":       "1",
		"gc.retry_attempt": "1",
	}
	for k, v := range attemptMeta {
		meta[k] = v
	}
	attempt1 := mustCreate(t, store, beads.Bead{Title: "approve attempt 1", Metadata: meta})
	mustClose(t, store, attempt1.ID)
	mustDep(t, store, control.ID, attempt1.ID, "blocks")
	return heldRetryFixture{root: root, control: mustGet(t, store, control.ID), attempt1: attempt1}
}

// hardFailMeta is the worker close of an attempt the pack's gate rejected.
func hardFailMeta(reason string) map[string]string {
	return map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "hard",
		"gc.failure_reason": reason,
	}
}

// requireNoAttemptRef fails when any bead carries stepRef.
func requireNoAttemptRef(t *testing.T, store beads.Store, stepRef string) {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("listing beads: %v", err)
	}
	for _, b := range all {
		if b.Metadata["gc.step_ref"] == stepRef {
			t.Fatalf("bead %s carries %s, want no such attempt", b.ID, stepRef)
		}
	}
}

// requireHeldRefusal asserts err is the drift-pending hold refusal naming the
// attempt's failure reason and the release command for controlID.
func requireHeldRefusal(t *testing.T, err error, controlID, reason string) {
	t.Helper()
	if !errors.Is(err, ErrControlDriftPending) {
		t.Fatalf("err = %v, want ErrControlDriftPending", err)
	}
	for _, want := range []string{
		reason,
		"gc convoy release " + controlID + " --retry",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want it to contain %q", err.Error(), want)
		}
	}
}

func TestRetryControlHoldsOnHardFailWhenOptedIn(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	fx := newHeldRetryFixture(t, store, "2", hardFailMeta("approval_stale"))

	_, err := ProcessControl(beadstest.Graph(store), fx.control, ProcessOptions{Work: beadstest.Work(store)})
	requireHeldRefusal(t, err, fx.control.ID, "approval_stale")

	after := mustGet(t, store, fx.control.ID)
	if after.Status != "open" {
		t.Fatalf("control status = %q, want open", after.Status)
	}
	if got := after.Metadata["gc.outcome"]; got != "" {
		t.Fatalf("control gc.outcome = %q, want unset", got)
	}
	if got := after.Metadata["gc.held_attempt"]; got != "1" {
		t.Fatalf("control gc.held_attempt = %q, want 1", got)
	}
	if !strings.Contains(after.Metadata["gc.attempt_log"], "approval_stale") {
		t.Fatalf("control gc.attempt_log = %q, want the held attempt recorded", after.Metadata["gc.attempt_log"])
	}
	requireNoAttemptRef(t, store, "mol-test.approve.attempt.2")
}

func TestHeldRetryControlRepeatSweepIsQuiet(t *testing.T) {
	t.Parallel()
	inner := beads.NewMemStore()
	fx := newHeldRetryFixture(t, inner, "2", hardFailMeta("approval_stale"))

	_, first := ProcessControl(beadstest.Graph(inner), fx.control, ProcessOptions{Work: beadstest.Work(inner)})
	requireHeldRefusal(t, first, fx.control.ID, "approval_stale")

	counting := &callCountingStore{Store: inner}
	_, second := ProcessControl(beadstest.Graph(counting), mustGet(t, inner, fx.control.ID), ProcessOptions{Work: beadstest.Work(counting)})
	requireHeldRefusal(t, second, fx.control.ID, "approval_stale")
	if second.Error() != first.Error() {
		t.Fatalf("repeat refusal = %q, want verbatim %q", second.Error(), first.Error())
	}
	if counting.writes != 0 {
		t.Fatalf("repeat sweep made %d store writes, want 0:\n%s", counting.writes, strings.Join(counting.ops, "\n"))
	}
}

// TestBuildAttemptRecipeStampsNestedRetryOnHardFail verifies that a retry
// child of a ralph body carries its on_hard_fail opt-in onto the nested retry
// control exactly as the top-level compiler does, and that a child without the
// opt-in carries no key.
func TestBuildAttemptRecipeStampsNestedRetryOnHardFail(t *testing.T) {
	t.Parallel()

	step := &formula.Step{
		ID:    "self-review",
		Title: "Self Review",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 5},
		Children: []*formula.Step{
			{
				ID:    "approve",
				Title: "Approve",
				Type:  "task",
				Retry: &formula.RetrySpec{MaxAttempts: 1, OnHardFail: "hold"},
			},
			{
				ID:    "apply",
				Title: "Apply",
				Type:  "task",
				Needs: []string{"approve"},
				Retry: &formula.RetrySpec{MaxAttempts: 2},
			},
		},
	}
	control := beads.Bead{
		ID: "gc-1",
		Metadata: map[string]string{
			"gc.step_id":  "self-review",
			"gc.step_ref": "mol-demo.self-review",
		},
	}

	recipe := buildAttemptRecipe(step, control, 1)

	approve := recipe.StepByID("mol-demo.self-review.iteration.1.approve")
	if approve == nil {
		t.Fatal("approve child step not found in recipe")
	}
	if got := approve.Metadata["gc.on_hard_fail"]; got != "hold" {
		t.Fatalf("approve gc.on_hard_fail = %q, want hold", got)
	}
	apply := recipe.StepByID("mol-demo.self-review.iteration.1.apply")
	if apply == nil {
		t.Fatal("apply child step not found in recipe")
	}
	if got, ok := apply.Metadata["gc.on_hard_fail"]; ok {
		t.Fatalf("apply gc.on_hard_fail = %q, want absent", got)
	}
}

func TestRetryControlHardFailWithoutHoldUnchanged(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		meta map[string]string // applied to the control; "" deletes the key
	}{
		{name: "no on_hard_fail", meta: map[string]string{"gc.on_hard_fail": ""}},
		{name: "on_hard_fail=fail", meta: map[string]string{"gc.on_hard_fail": "fail"}},
		{name: "teardown tail with hold", meta: map[string]string{"gc.scope_role": "teardown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := beads.NewMemStore()
			fx := newHeldRetryFixture(t, store, "2", hardFailMeta("auth_error"))
			if err := store.SetMetadataBatch(fx.control.ID, tc.meta); err != nil {
				t.Fatalf("setting control metadata: %v", err)
			}

			result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), ProcessOptions{Work: beadstest.Work(store)})
			if err != nil {
				t.Fatalf("ProcessControl: %v", err)
			}
			if result.Action != "hard-fail" {
				t.Fatalf("action = %q, want hard-fail", result.Action)
			}
			after := mustGet(t, store, fx.control.ID)
			if after.Status != "closed" ||
				after.Metadata["gc.outcome"] != "fail" ||
				after.Metadata["gc.final_disposition"] != "hard_fail" ||
				after.Metadata["gc.failed_attempt"] != "1" ||
				after.Metadata["gc.failure_reason"] != "auth_error" {
				t.Fatalf("control = %s %v, want closed hard_fail", after.Status, after.Metadata)
			}
			if got := after.Metadata["gc.held_attempt"]; got != "" {
				t.Fatalf("gc.held_attempt = %q, want unset", got)
			}
		})
	}
}

// heldRunFormula is a graph.v2 run whose first step holds a hard-failed
// attempt for an operator and whose second step depends on it.
const heldRunFormula = `
formula = "held-run"
version = 2
contract = "graph.v2"

[[steps]]
id = "approve"
title = "Approve"

[steps.retry]
max_attempts = 1
on_hard_fail = "hold"

[[steps]]
id = "next"
title = "Next"
needs = ["approve"]
`

// heldRun is a cooked heldRunFormula and the options the dispatcher serves it
// with.
type heldRun struct {
	store  *beads.MemStore
	rootID string
	opts   ProcessOptions
}

func cookHeldRun(t *testing.T) heldRun {
	t.Helper()
	return cookHeldRunFormula(t, heldRunFormula)
}

// heldSinkRunFormula is a held-run whose held step is its only sink, so the
// workflow finalizer blocks on the retry control itself.
const heldSinkRunFormula = `
formula = "held-run"
version = 2
contract = "graph.v2"

[[steps]]
id = "approve"
title = "Approve"

[steps.retry]
max_attempts = 1
on_hard_fail = "hold"
`

// cookHeldRunFormula cooks formulaText, a graph.v2 formula named held-run.
func cookHeldRunFormula(t *testing.T, formulaText string) heldRun {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "held-run.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}
	store := beads.NewMemStore()
	cooked, err := molecule.Cook(context.Background(), beadstest.GraphMolecule(store), "held-run", []string{dir}, molecule.Options{})
	if err != nil {
		t.Fatalf("Cook: %v", err)
	}
	// Production decorates every graph bead with its root's store ref, which
	// arms ProcessControl's root gate; the cooked fixture has none.
	members, err := molecule.ListSubtree(beadstest.GraphMolecule(store), cooked.RootID)
	if err != nil {
		t.Fatalf("listing cooked members: %v", err)
	}
	for _, member := range members {
		if member.ID == cooked.RootID {
			continue
		}
		if err := store.SetMetadata(member.ID, beadmeta.RootStoreRefMetadataKey, "city:test-city"); err != nil {
			t.Fatalf("stamping root store ref: %v", err)
		}
	}
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "test-city"

[daemon]
formula_v2 = true

[[agent]]
name = "control-dispatcher"
max_active_sessions = 1
`), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	return heldRun{store: store, rootID: cooked.RootID, opts: ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}}
}

// heldRunWorker closes a ready work bead: attempt 1 of approve fails hard on
// the stale approval, every other work bead passes.
func heldRunWorker(t *testing.T, store beads.Store, bead beads.Bead) {
	t.Helper()
	metadata := map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}
	if bead.Metadata[beadmeta.StepIDMetadataKey] == "approve" && beadmeta.RetryAttemptValue(bead.Metadata) == "1" {
		metadata = hardFailMeta("plan_sha_mismatch")
	}
	if err := updateMetadataAndClose(beadstest.Graph(store), bead.ID, metadata); err != nil {
		t.Fatalf("worker close %s: %v", bead.ID, err)
	}
}

// serveHeldRun drives the run the way the dispatcher and its workers do until
// nothing more progresses: it processes every ready control (a pending
// refusal is not progress) and closes every ready work bead with
// heldRunWorker. It returns the pending refusals of the last round.
func serveHeldRun(t *testing.T, run heldRun) map[string]error {
	t.Helper()
	const maxRounds = 40
	for round := 0; round < maxRounds; round++ {
		members, err := molecule.ListSubtree(beadstest.GraphMolecule(run.store), run.rootID)
		if err != nil {
			t.Fatalf("listing members: %v", err)
		}
		slices.SortFunc(members, func(a, b beads.Bead) int { return strings.Compare(a.ID, b.ID) })
		pending := map[string]error{}
		progressed := false
		for _, member := range members {
			current := mustGetBead(t, run.store, member.ID)
			if current.Status != "open" || current.ID == run.rootID {
				continue
			}
			kind := current.Metadata[beadmeta.KindMetadataKey]
			if kind == beadmeta.KindSpec || kind == beadmeta.KindScope {
				continue
			}
			if !allBlockersClosed(t, run.store, current.ID) {
				continue
			}
			if beadmeta.IsControlKind(kind) {
				_, err := ProcessControl(beadstest.Graph(run.store), current, run.opts)
				if errors.Is(err, ErrControlPending) {
					pending[current.ID] = err
					continue
				}
				if err != nil {
					t.Fatalf("ProcessControl(%s kind=%s): %v", current.ID, kind, err)
				}
				progressed = true
				continue
			}
			heldRunWorker(t, run.store, current)
			progressed = true
		}
		if !progressed {
			return pending
		}
	}
	t.Fatalf("run %s never quiesced:\n%s", run.rootID, memberReport(t, run.store, run.rootID))
	return nil
}

// heldRunBead returns the run member whose gc.step_ref ends with suffix.
func heldRunBead(t *testing.T, run heldRun, suffix string) beads.Bead {
	t.Helper()
	members, err := molecule.ListSubtree(beadstest.GraphMolecule(run.store), run.rootID)
	if err != nil {
		t.Fatalf("listing members: %v", err)
	}
	for _, member := range members {
		if strings.HasSuffix(member.Metadata[beadmeta.StepRefMetadataKey], suffix) {
			return member
		}
	}
	t.Fatalf("no member with step ref suffix %q:\n%s", suffix, memberReport(t, run.store, run.rootID))
	return beads.Bead{}
}

// heldRunFinalizer returns the run's workflow-finalize control.
func heldRunFinalizer(t *testing.T, run heldRun) beads.Bead {
	t.Helper()
	members, err := molecule.ListSubtree(beadstest.GraphMolecule(run.store), run.rootID)
	if err != nil {
		t.Fatalf("listing members: %v", err)
	}
	for _, member := range members {
		if member.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflowFinalize {
			return member
		}
	}
	t.Fatalf("no workflow-finalize member:\n%s", memberReport(t, run.store, run.rootID))
	return beads.Bead{}
}

func TestHeldRetryControlKeepsRunLive(t *testing.T) {
	t.Parallel()
	run := cookHeldRun(t)

	// Several sweeps: the first holds the control, the rest must not move it.
	var pending map[string]error
	for sweep := 0; sweep < 3; sweep++ {
		pending = serveHeldRun(t, run)
	}

	control := heldRunBead(t, run, ".approve")
	requireHeldRefusal(t, pending[control.ID], control.ID, "plan_sha_mismatch")
	if got := mustGetBead(t, run.store, control.ID).Status; got != "open" {
		t.Fatalf("held control status = %q, want open", got)
	}
	if root := mustGetBead(t, run.store, run.rootID); root.Status != "open" {
		t.Fatalf("root = %s outcome=%q, want open:\n%s", root.Status, root.Metadata["gc.outcome"], memberReport(t, run.store, run.rootID))
	}
	next := heldRunBead(t, run, ".next")
	if next.Status != "open" || allBlockersClosed(t, run.store, next.ID) {
		t.Fatalf("next = %s, ready=%t; want open and blocked by the held step", next.Status, allBlockersClosed(t, run.store, next.ID))
	}
	finalizer := heldRunFinalizer(t, run)
	if finalizer.Status != "open" {
		t.Fatalf("workflow-finalize status = %q, want open", finalizer.Status)
	}
	if _, err := ProcessControl(beadstest.Graph(run.store), finalizer, run.opts); !errors.Is(err, ErrControlPending) {
		t.Fatalf("workflow-finalize err = %v, want ErrControlPending", err)
	}
	members, err := molecule.ListSubtree(beadstest.GraphMolecule(run.store), run.rootID)
	if err != nil {
		t.Fatalf("listing members: %v", err)
	}
	for _, member := range members {
		if member.Metadata[beadmeta.OutcomeMetadataKey] == beadmeta.OutcomeSkipped {
			t.Fatalf("member %s closed skipped while the run is held:\n%s", member.ID, memberReport(t, run.store, run.rootID))
		}
	}
}

// countAttemptRefs counts the beads carrying stepRef.
func countAttemptRefs(t *testing.T, store beads.Store, stepRef string) int {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("listing beads: %v", err)
	}
	n := 0
	for _, b := range all {
		if b.Metadata[beadmeta.StepRefMetadataKey] == stepRef {
			n++
		}
	}
	return n
}

// pendingBookkeepingKeys are the cmd layer's pending-budget keys, which a
// carried-out retry release clears.
var pendingBookkeepingKeys = []string{
	beadmeta.ControlPendingReasonMetadataKey,
	beadmeta.ControlPendingCountMetadataKey,
	beadmeta.ControlPendingFirstSeenMetadataKey,
	beadmeta.ControlPendingStalledMetadataKey,
}

// requireHoldState asserts the control's gc.held_attempt and its release
// decisions by attempt number: the control carries a gc.hold_release.<N> key
// for exactly the attempts in releases, with those values.
func requireHoldState(t *testing.T, store beads.Store, controlID, held string, releases map[int]string) {
	t.Helper()
	got := mustGet(t, store, controlID)
	recorded := map[int]string{}
	for key, value := range got.Metadata {
		suffix, ok := strings.CutPrefix(key, beadmeta.HoldReleasePrefix)
		if !ok {
			continue
		}
		attempt, err := strconv.Atoi(suffix)
		if err != nil {
			t.Fatalf("control carries release key %q, which names no attempt number", key)
		}
		recorded[attempt] = value
	}
	if got.Metadata[beadmeta.HeldAttemptMetadataKey] != held || !maps.Equal(recorded, releases) {
		t.Fatalf("control held=%q releases=%v, want held=%q releases=%v",
			got.Metadata[beadmeta.HeldAttemptMetadataKey], recorded, held, releases)
	}
}

func TestReleaseHeldRetryControlSpawnsNextAttempt(t *testing.T) {
	t.Parallel()
	run := cookHeldRun(t)
	pending := serveHeldRun(t, run)
	control := heldRunBead(t, run, ".approve")
	requireHeldRefusal(t, pending[control.ID], control.ID, "plan_sha_mismatch")
	// The cmd layer's pending bookkeeping, as it stands once the hold stalled.
	if err := run.store.SetMetadataBatch(control.ID, map[string]string{
		beadmeta.ControlPendingReasonMetadataKey:    pending[control.ID].Error(),
		beadmeta.ControlPendingCountMetadataKey:     "3",
		beadmeta.ControlPendingFirstSeenMetadataKey: "2026-11-28T00:00:00Z",
		beadmeta.ControlPendingStalledMetadataKey:   "true",
	}); err != nil {
		t.Fatalf("stamping pending bookkeeping: %v", err)
	}

	if attempt, err := ReleaseHeldControl(beadstest.Graph(run.store), control.ID, beadmeta.HoldReleaseRetry); err != nil || attempt != 1 {
		t.Fatalf("ReleaseHeldControl = attempt %d, %v; want held attempt 1 released", attempt, err)
	}
	requireHoldState(t, run.store, control.ID, "1", map[int]string{1: beadmeta.HoldReleaseRetry})
	released := mustGetBead(t, run.store, control.ID)
	requireNoAttemptRef(t, run.store, control.Metadata[beadmeta.StepRefMetadataKey]+".attempt.2")

	// The release at attempt 1 == max_attempts still grants one attempt.
	result, err := ProcessControl(beadstest.Graph(run.store), released, run.opts)
	if err != nil {
		t.Fatalf("ProcessControl after release: %v", err)
	}
	if result.Action != "retry" || result.Created != 1 {
		t.Fatalf("result = %+v, want a retry that created one attempt", result)
	}
	after := mustGetBead(t, run.store, control.ID)
	if after.Status != "open" {
		t.Fatalf("control status = %q, want open", after.Status)
	}
	for _, key := range pendingBookkeepingKeys {
		if got := after.Metadata[key]; got != "" {
			t.Fatalf("control %s = %q after the release, want cleared", key, got)
		}
	}
	// The carried-out decision stays recorded for attempt 1, which attempt 2
	// supersedes.
	requireHoldState(t, run.store, control.ID, "1", map[int]string{1: beadmeta.HoldReleaseRetry})
	attempt2 := heldRunBead(t, run, ".approve.attempt.2")
	if attempt2.Status != "open" {
		t.Fatalf("attempt 2 status = %q, want open", attempt2.Status)
	}
	// A pass that stopped right after the spawn leaves the next sweep waiting
	// on attempt 2: the release bound to attempt 1 spawns nothing more.
	_, err = ProcessControl(beadstest.Graph(run.store), mustGetBead(t, run.store, control.ID), run.opts)
	if !errors.Is(err, ErrControlPending) || errors.Is(err, ErrControlDriftPending) {
		t.Fatalf("re-sweep err = %v, want plain ErrControlPending on the open attempt 2", err)
	}
	if got := countAttemptRefs(t, run.store, control.Metadata[beadmeta.StepRefMetadataKey]+".attempt.2"); got != 1 {
		t.Fatalf("attempts 2 after the re-sweep = %d, want 1", got)
	}

	if pending := serveHeldRun(t, run); len(pending) != 0 {
		t.Fatalf("run still pending after the released attempt passed: %v", pending)
	}
	if got := mustGetBead(t, run.store, control.ID); got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("control = %s outcome=%q, want closed pass", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
	if root := mustGetBead(t, run.store, run.rootID); root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("root = %s outcome=%q, want closed pass:\n%s", root.Status, root.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, run.store, run.rootID))
	}
}

// heldReleaseCrashScenario serves a retry control whose hard-failed attempt 1
// an operator released with --retry, through the released attempt passing.
//
// The fault sweep stops at the attach's first activation write. From there on
// the writes are spawnNextAttempt's own, shared by every retry spawn, and the
// same fixture closed by a transient attempt 1 without the hold diverges at
// them too, so they are no part of what this scenario pins.
func heldReleaseCrashScenario() crashScenario {
	var controlID string
	return crashScenario{
		name:                   "released attempt",
		stopWritesBeforePrefix: "Update ",
		build: func(t *testing.T, wrap func(beads.Store) beads.Store) crashFixture {
			store := beads.NewMemStore()
			controlID = heldReleasedFixture(t, store, "1").control.ID
			dispatch := wrap(store)
			return crashFixture{
				ledger:   []*beads.MemStore{store},
				dispatch: dispatch,
				opts:     ProcessOptions{Work: beadstest.Work(dispatch)},
				work: func(t *testing.T) bool {
					open, err := store.ListOpen("open")
					if err != nil {
						t.Fatalf("listing open beads: %v", err)
					}
					for _, b := range open {
						if b.Metadata[beadmeta.StepRefMetadataKey] != "mol-test.approve.attempt.2" {
							continue
						}
						if err := updateMetadataAndClose(beadstest.Graph(store), b.ID, map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}); err != nil {
							t.Fatalf("worker close %s: %v", b.ID, err)
						}
						return true
					}
					return false
				},
			}
		},
		check: func(t *testing.T, ledger []ledgerBead) {
			requireClosedWithOutcome(t, ledger, 0, controlID, beadmeta.OutcomePass)
			released := 0
			for _, b := range ledger {
				switch b.Metadata[beadmeta.StepRefMetadataKey] {
				case "mol-test.approve.attempt.2":
					released++
				case "mol-test.approve.attempt.3":
					t.Fatalf("uninterrupted run spawned %s", b)
				}
			}
			if released != 1 {
				t.Fatalf("uninterrupted run spawned %d released attempts, want 1", released)
			}
			if got := ledgerBeadByID(t, ledger, 0, controlID).Metadata[beadmeta.HoldReleaseMetadataKey(1)]; got != beadmeta.HoldReleaseRetry {
				t.Fatalf("control %s = %q, want attempt 1's --retry still recorded", beadmeta.HoldReleaseMetadataKey(1), got)
			}
		},
	}
}

// TestCrashInjectionHeldRetryRelease pins that a crash or a transient fault at
// any write of a pass carrying out a recorded release, before the released
// attempt exists, leaves the release to the next pass: exactly one released
// attempt, and the control settles on it.
func TestCrashInjectionHeldRetryRelease(t *testing.T) {
	t.Parallel()
	runCrashScenario(t, heldReleaseCrashScenario())
}

func TestReleaseHeldControlIgnoresStaleRelease(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	fx := newHeldRetryFixture(t, store, "1", hardFailMeta("approval_stale"))
	attempt2Meta := hardFailMeta("approval_stale_again")
	attempt2Meta["gc.root_bead_id"] = fx.root.ID
	attempt2Meta["gc.step_ref"] = "mol-test.approve.attempt.2"
	attempt2Meta["gc.attempt"] = "2"
	attempt2Meta["gc.retry_attempt"] = "2"
	attempt2 := mustCreate(t, store, beads.Bead{Title: "approve attempt 2", Metadata: attempt2Meta})
	mustClose(t, store, attempt2.ID)
	mustDep(t, store, fx.control.ID, attempt2.ID, "blocks")
	// A release recorded for attempt 1 that attempt 2 already superseded.
	if err := store.SetMetadataBatch(fx.control.ID, map[string]string{
		beadmeta.HeldAttemptMetadataKey:    "1",
		beadmeta.HoldReleaseMetadataKey(1): beadmeta.HoldReleaseRetry,
	}); err != nil {
		t.Fatalf("stamping stale release: %v", err)
	}

	_, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), ProcessOptions{Work: beadstest.Work(store)})
	requireHeldRefusal(t, err, fx.control.ID, "approval_stale_again")
	if got := mustGet(t, store, fx.control.ID).Metadata[beadmeta.HeldAttemptMetadataKey]; got != "2" {
		t.Fatalf("gc.held_attempt = %q, want 2", got)
	}
	requireNoAttemptRef(t, store, "mol-test.approve.attempt.3")
}

func TestReleaseHeldControlRefusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		decision string
		mutate   func(t *testing.T, store beads.Store, fx heldRetryFixture)
		want     error
	}{
		{
			name:     "not held yet",
			decision: beadmeta.HoldReleaseRetry,
			mutate: func(t *testing.T, store beads.Store, fx heldRetryFixture) {
				t.Helper()
				if err := store.SetMetadata(fx.control.ID, beadmeta.HeldAttemptMetadataKey, ""); err != nil {
					t.Fatal(err)
				}
			},
			want: ErrControlNotHeld,
		},
		{
			name:     "no hold opt-in",
			decision: beadmeta.HoldReleaseRetry,
			mutate: func(t *testing.T, store beads.Store, fx heldRetryFixture) {
				t.Helper()
				if err := store.SetMetadata(fx.control.ID, beadmeta.OnHardFailMetadataKey, ""); err != nil {
					t.Fatal(err)
				}
			},
			want: ErrControlNotHeld,
		},
		{
			name:     "non-retry control",
			decision: beadmeta.HoldReleaseFail,
			mutate: func(t *testing.T, store beads.Store, fx heldRetryFixture) {
				t.Helper()
				if err := store.SetMetadata(fx.control.ID, beadmeta.KindMetadataKey, beadmeta.KindRalph); err != nil {
					t.Fatal(err)
				}
			},
			want: ErrControlNotHeld,
		},
		{
			name:     "closed control",
			decision: beadmeta.HoldReleaseRetry,
			mutate: func(t *testing.T, store beads.Store, fx heldRetryFixture) {
				t.Helper()
				mustClose(t, store, fx.control.ID)
			},
			want: ErrControlNotHeld,
		},
		{
			name:     "held attempt superseded",
			decision: beadmeta.HoldReleaseRetry,
			mutate: func(t *testing.T, store beads.Store, fx heldRetryFixture) {
				t.Helper()
				attempt2 := mustCreate(t, store, beads.Bead{Title: "approve attempt 2", Metadata: map[string]string{
					"gc.root_bead_id":  fx.root.ID,
					"gc.step_ref":      "mol-test.approve.attempt.2",
					"gc.attempt":       "2",
					"gc.retry_attempt": "2",
				}})
				mustDep(t, store, fx.control.ID, attempt2.ID, "blocks")
			},
			want: ErrControlNotHeld,
		},
		{
			name:     "held attempt already released",
			decision: beadmeta.HoldReleaseFail,
			mutate: func(t *testing.T, store beads.Store, fx heldRetryFixture) {
				t.Helper()
				if err := store.SetMetadata(fx.control.ID, beadmeta.HoldReleaseMetadataKey(1), beadmeta.HoldReleaseRetry); err != nil {
					t.Fatal(err)
				}
			},
			want: ErrControlNotHeld,
		},
		{
			name:     "cancel requested on root",
			decision: beadmeta.HoldReleaseRetry,
			mutate: func(t *testing.T, store beads.Store, fx heldRetryFixture) {
				t.Helper()
				if err := store.SetMetadata(fx.root.ID, beadmeta.CancelRequestedMetadataKey, "true"); err != nil {
					t.Fatal(err)
				}
			},
			want: ErrControlRootTerminal,
		},
		{
			name:     "root settled",
			decision: beadmeta.HoldReleaseFail,
			mutate: func(t *testing.T, store beads.Store, fx heldRetryFixture) {
				t.Helper()
				mustClose(t, store, fx.root.ID)
			},
			want: ErrControlRootTerminal,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inner := beads.NewMemStore()
			fx := newHeldRetryFixture(t, inner, "2", hardFailMeta("approval_stale"))
			if err := inner.SetMetadata(fx.control.ID, beadmeta.HeldAttemptMetadataKey, "1"); err != nil {
				t.Fatal(err)
			}
			tt.mutate(t, inner, fx)

			counting := &callCountingStore{Store: inner}
			_, err := ReleaseHeldControl(beadstest.Graph(counting), fx.control.ID, tt.decision)
			if !errors.Is(err, tt.want) {
				t.Fatalf("ReleaseHeldControl err = %v, want %v", err, tt.want)
			}
			if counting.writes != 0 {
				t.Fatalf("refused release made %d store writes, want 0:\n%s", counting.writes, strings.Join(counting.ops, "\n"))
			}
		})
	}
}

func TestReleaseHeldControlRejectsUnknownDecision(t *testing.T) {
	t.Parallel()
	inner := beads.NewMemStore()
	fx := newHeldRetryFixture(t, inner, "2", hardFailMeta("approval_stale"))
	if err := inner.SetMetadata(fx.control.ID, beadmeta.HeldAttemptMetadataKey, "1"); err != nil {
		t.Fatal(err)
	}
	counting := &callCountingStore{Store: inner}
	_, err := ReleaseHeldControl(beadstest.Graph(counting), fx.control.ID, "pause")
	if err == nil || !strings.Contains(err.Error(), `"pause"`) {
		t.Fatalf("ReleaseHeldControl(pause) err = %v, want an unsupported-decision error", err)
	}
	if counting.writes != 0 {
		t.Fatalf("refused release made %d store writes, want 0", counting.writes)
	}
}

// hardFailCloseKeys are the keys today's hard-fail close writes on a retry
// control.
var hardFailCloseKeys = []string{
	beadmeta.OutcomeMetadataKey,
	beadmeta.FinalDispositionMetadataKey,
	beadmeta.FailedAttemptMetadataKey,
	beadmeta.FailureClassMetadataKey,
	beadmeta.FailureReasonMetadataKey,
	beadmeta.AttemptLogMetadataKey,
}

func TestReleaseHeldRetryControlFailSettlesAsToday(t *testing.T) {
	t.Parallel()

	// The close a control without the opt-in writes for the same attempt.
	todayStore := beads.NewMemStore()
	today := newHeldRetryFixture(t, todayStore, "1", hardFailMeta("approval_stale"))
	if err := todayStore.SetMetadata(today.control.ID, beadmeta.OnHardFailMetadataKey, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ProcessControl(beadstest.Graph(todayStore), mustGet(t, todayStore, today.control.ID), ProcessOptions{Work: beadstest.Work(todayStore)}); err != nil {
		t.Fatalf("ProcessControl without hold: %v", err)
	}
	want := mustGet(t, todayStore, today.control.ID)

	heldStore := beads.NewMemStore()
	held := newHeldRetryFixture(t, heldStore, "1", hardFailMeta("approval_stale"))
	_, err := ProcessControl(beadstest.Graph(heldStore), held.control, ProcessOptions{Work: beadstest.Work(heldStore)})
	requireHeldRefusal(t, err, held.control.ID, "approval_stale")
	if _, err := ReleaseHeldControl(beadstest.Graph(heldStore), held.control.ID, beadmeta.HoldReleaseFail); err != nil {
		t.Fatalf("ReleaseHeldControl(fail): %v", err)
	}
	result, err := ProcessControl(beadstest.Graph(heldStore), mustGet(t, heldStore, held.control.ID), ProcessOptions{Work: beadstest.Work(heldStore)})
	if err != nil {
		t.Fatalf("ProcessControl after a fail release: %v", err)
	}
	if result.Action != "hard-fail" {
		t.Fatalf("result = %+v, want today's hard-fail", result)
	}
	got := mustGet(t, heldStore, held.control.ID)
	if got.Status != "closed" {
		t.Fatalf("control status = %q, want closed", got.Status)
	}
	for _, key := range hardFailCloseKeys {
		if got.Metadata[key] != want.Metadata[key] {
			t.Fatalf("control %s = %q, want today's %q", key, got.Metadata[key], want.Metadata[key])
		}
	}
	requireNoAttemptRef(t, heldStore, "mol-test.approve.attempt.2")

	// Through a whole run whose finalizer blocks on the held step, the
	// finalizer settles the root fail as today.
	run := cookHeldRunFormula(t, heldSinkRunFormula)
	serveHeldRun(t, run)
	control := heldRunBead(t, run, ".approve")
	if _, err := ReleaseHeldControl(beadstest.Graph(run.store), control.ID, beadmeta.HoldReleaseFail); err != nil {
		t.Fatalf("ReleaseHeldControl(fail) on the run: %v", err)
	}
	if pending := serveHeldRun(t, run); len(pending) != 0 {
		t.Fatalf("run still pending after the fail release: %v", pending)
	}
	if root := mustGetBead(t, run.store, run.rootID); root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("root = %s outcome=%q, want closed fail:\n%s", root.Status, root.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, run.store, run.rootID))
	}
}

func TestHeldRetryControlYieldsToCanceledOrSettledRoot(t *testing.T) {
	t.Parallel()
	roots := []struct {
		name        string
		terminate   func(t *testing.T, store beads.Store, rootID string)
		wantOutcome string
	}{
		{
			name: "cancel requested",
			terminate: func(t *testing.T, store beads.Store, rootID string) {
				t.Helper()
				if err := store.SetMetadata(rootID, beadmeta.CancelRequestedMetadataKey, "true"); err != nil {
					t.Fatal(err)
				}
			},
			wantOutcome: beadmeta.OutcomeCanceled,
		},
		{
			name: "outcome canceled",
			terminate: func(t *testing.T, store beads.Store, rootID string) {
				t.Helper()
				if err := store.SetMetadata(rootID, beadmeta.OutcomeMetadataKey, beadmeta.OutcomeCanceled); err != nil {
					t.Fatal(err)
				}
				mustClose(t, store, rootID)
			},
			wantOutcome: beadmeta.OutcomeCanceled,
		},
		{
			name: "closed by an operator",
			terminate: func(t *testing.T, store beads.Store, rootID string) {
				t.Helper()
				mustClose(t, store, rootID)
			},
			wantOutcome: beadmeta.OutcomeSkipped,
		},
	}
	for _, root := range roots {
		for _, release := range []string{"", beadmeta.HoldReleaseRetry, beadmeta.HoldReleaseFail} {
			name := root.name + "/no release"
			if release != "" {
				name = root.name + "/release " + release
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				store := beads.NewMemStore()
				fx := newHeldRetryFixture(t, store, "1", hardFailMeta("approval_stale"))
				_, err := ProcessControl(beadstest.Graph(store), fx.control, ProcessOptions{Work: beadstest.Work(store)})
				requireHeldRefusal(t, err, fx.control.ID, "approval_stale")
				if release != "" {
					if _, err := ReleaseHeldControl(beadstest.Graph(store), fx.control.ID, release); err != nil {
						t.Fatalf("ReleaseHeldControl(%s): %v", release, err)
					}
				}
				root.terminate(t, store, fx.root.ID)

				if _, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), ProcessOptions{Work: beadstest.Work(store)}); err != nil {
					t.Fatalf("ProcessControl under a terminal root: %v", err)
				}
				got := mustGet(t, store, fx.control.ID)
				if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != root.wantOutcome {
					t.Fatalf("control = %s outcome=%q, want closed %s", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], root.wantOutcome)
				}
				if got := got.Metadata[beadmeta.FinalDispositionMetadataKey]; got == beadmeta.DispositionHardFail {
					t.Fatalf("control final disposition = %q, want the root gate's close, not a hard fail", got)
				}
				requireNoAttemptRef(t, store, "mol-test.approve.attempt.2")
			})
		}
	}
}

// isHoldKey reports whether key is a control key that holds an attempt or
// records a release of one.
func isHoldKey(key string) bool {
	return key == beadmeta.HeldAttemptMetadataKey || strings.HasPrefix(key, beadmeta.HoldReleasePrefix)
}

// controlWriteHookStore runs hook once, just before the first metadata write
// to the control for which fire reports true: another dispatcher pass, or an
// operator, acting at that point of a pass still in flight.
type controlWriteHookStore struct {
	beads.Store
	controlID string
	fire      func(keys []string) bool
	hook      func()
}

func (s *controlWriteHookStore) beforeControlWrite(id string, keys []string) {
	if s.hook == nil || id != s.controlID || !s.fire(keys) {
		return
	}
	hook := s.hook
	s.hook = nil
	hook()
}

func (s *controlWriteHookStore) SetMetadata(id, key, value string) error {
	s.beforeControlWrite(id, []string{key})
	return s.Store.SetMetadata(id, key, value)
}

func (s *controlWriteHookStore) SetMetadataBatch(id string, kvs map[string]string) error {
	s.beforeControlWrite(id, slices.Collect(maps.Keys(kvs)))
	return s.Store.SetMetadataBatch(id, kvs)
}

func (s *controlWriteHookStore) Update(id string, opts beads.UpdateOpts) error {
	s.beforeControlWrite(id, slices.Collect(maps.Keys(opts.Metadata)))
	return s.Store.Update(id, opts)
}

// latestAttemptNumber is the number of the control's latest attempt.
func latestAttemptNumber(t *testing.T, store beads.Store, controlID string) int {
	t.Helper()
	latest, err := findLatestAttempt(beadstest.Graph(store), mustGet(t, store, controlID))
	if err != nil {
		t.Fatalf("finding the latest attempt of %s: %v", controlID, err)
	}
	return beadmeta.RetryAttemptNumber(latest.Metadata)
}

// heldReleasedFixture is a held retry control whose attempt 1 an operator
// released with --retry, before any dispatcher pass carried the release out.
func heldReleasedFixture(t *testing.T, store beads.Store, maxAttempts string) heldRetryFixture {
	t.Helper()
	fx := newHeldRetryFixture(t, store, maxAttempts, hardFailMeta("approval_stale"))
	_, err := ProcessControl(beadstest.Graph(store), fx.control, ProcessOptions{Work: beadstest.Work(store)})
	requireHeldRefusal(t, err, fx.control.ID, "approval_stale")
	if _, err := ReleaseHeldControl(beadstest.Graph(store), fx.control.ID, beadmeta.HoldReleaseRetry); err != nil {
		t.Fatalf("ReleaseHeldControl(retry): %v", err)
	}
	return fx
}

// TestHeldRetryControlOlderPassKeepsNewerDecision races a pass still carrying
// out attempt 1's release against a newer pass that holds attempt 2 and an
// operator who releases that hold. Any hold or release key the older pass
// writes once attempt 2 exists lands after them; the operator's decision for
// attempt 2 must survive it and be carried out.
func TestHeldRetryControlOlderPassKeepsNewerDecision(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	fx := heldReleasedFixture(t, store, "1")
	opts := ProcessOptions{Work: beadstest.Work(store)}

	newerPassAndOperator := func() {
		latest, err := findLatestAttempt(beadstest.Graph(store), mustGet(t, store, fx.control.ID))
		if err != nil {
			t.Fatalf("finding attempt 2: %v", err)
		}
		if beadmeta.RetryAttemptNumber(latest.Metadata) != 2 {
			t.Fatalf("latest attempt = %s, want attempt 2", latest.ID)
		}
		if err := updateMetadataAndClose(beadstest.Graph(store), latest.ID, hardFailMeta("approval_stale_again")); err != nil {
			t.Fatalf("worker close of attempt 2: %v", err)
		}
		_, err = ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), opts)
		requireHeldRefusal(t, err, fx.control.ID, "approval_stale_again")
		if attempt, err := ReleaseHeldControl(beadstest.Graph(store), fx.control.ID, beadmeta.HoldReleaseFail); err != nil || attempt != 2 {
			t.Fatalf("ReleaseHeldControl(fail) over attempt 1's release = attempt %d, %v; want held attempt 2 released", attempt, err)
		}
	}
	older := &controlWriteHookStore{
		Store:     store,
		controlID: fx.control.ID,
		fire: func(keys []string) bool {
			return slices.ContainsFunc(keys, isHoldKey) &&
				latestAttemptNumber(t, store, fx.control.ID) >= 2
		},
		hook: newerPassAndOperator,
	}
	result, err := ProcessControl(beadstest.Graph(older), mustGet(t, store, fx.control.ID), ProcessOptions{Work: beadstest.Work(older)})
	if err != nil {
		t.Fatalf("older pass: %v", err)
	}
	if result.Action != "retry" || result.Created != 1 {
		t.Fatalf("older pass result = %+v, want the retry that spawned attempt 2", result)
	}
	if older.hook != nil {
		// The older pass wrote no hold or release key after the spawn, so the
		// newer pass and the operator act once it has returned.
		newerPassAndOperator()
	}
	requireHoldState(t, store, fx.control.ID, "2", map[int]string{1: beadmeta.HoldReleaseRetry, 2: beadmeta.HoldReleaseFail})

	result, err = ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl after the release of attempt 2: %v", err)
	}
	if result.Action != "hard-fail" {
		t.Fatalf("result = %+v, want the hard-fail the operator chose for attempt 2", result)
	}
	got := mustGet(t, store, fx.control.ID)
	if got.Status != "closed" || got.Metadata[beadmeta.FailedAttemptMetadataKey] != "2" {
		t.Fatalf("control = %s failed_attempt=%q, want closed on attempt 2", got.Status, got.Metadata[beadmeta.FailedAttemptMetadataKey])
	}
	requireNoAttemptRef(t, store, "mol-test.approve.attempt.3")
}

// TestReleaseHeldControlRefusesSecondDecisionInSpawnWindow has an operator
// change their mind while a dispatcher pass carries out their first release:
// the pass has read the release, and attempt 2 does not exist yet. The second
// release is refused and writes nothing, and the pass carries out exactly the
// decision the first release reported.
func TestReleaseHeldControlRefusesSecondDecisionInSpawnWindow(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	fx := heldReleasedFixture(t, store, "1")

	var second error
	secondWrites := -1
	window := &controlWriteHookStore{
		Store:     store,
		controlID: fx.control.ID,
		fire:      func([]string) bool { return latestAttemptNumber(t, store, fx.control.ID) < 2 },
		hook: func() {
			counting := &callCountingStore{Store: store}
			_, second = ReleaseHeldControl(beadstest.Graph(counting), fx.control.ID, beadmeta.HoldReleaseFail)
			secondWrites = counting.writes
		},
	}
	result, err := ProcessControl(beadstest.Graph(window), mustGet(t, store, fx.control.ID), ProcessOptions{Work: beadstest.Work(window)})
	if err != nil {
		t.Fatalf("ProcessControl carrying out the release: %v", err)
	}
	if window.hook != nil {
		t.Fatal("premise: the pass wrote nothing to the control before attempt 2 existed")
	}
	if !errors.Is(second, ErrControlNotHeld) || !strings.Contains(second.Error(), "already released with --retry") {
		t.Fatalf("second release err = %v, want ErrControlNotHeld naming the recorded --retry", second)
	}
	if secondWrites != 0 {
		t.Fatalf("refused second release made %d store writes, want 0", secondWrites)
	}
	if result.Action != "retry" || result.Created != 1 {
		t.Fatalf("result = %+v, want the retry the first release recorded", result)
	}
	requireHoldState(t, store, fx.control.ID, "1", map[int]string{1: beadmeta.HoldReleaseRetry})
	if got := countAttemptRefs(t, store, "mol-test.approve.attempt.2"); got != 1 {
		t.Fatalf("released attempts = %d, want 1", got)
	}
}

// TestReleasedAttemptTransientFailureSpendsMaxAttempts pins how a released
// attempt that fails transiently is classified: as usual. max_attempts still
// counts it, so the control spawns the next attempt only below max_attempts;
// at or past it, on_exhausted applies and nothing holds the control.
func TestReleasedAttemptTransientFailureSpendsMaxAttempts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		maxAttempts string
		wantAction  string
	}{
		{name: "past max_attempts exhausts", maxAttempts: "1", wantAction: "fail"},
		{name: "below max_attempts retries", maxAttempts: "3", wantAction: "retry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := beads.NewMemStore()
			fx := heldReleasedFixture(t, store, tc.maxAttempts)
			opts := ProcessOptions{Work: beadstest.Work(store)}
			if _, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), opts); err != nil {
				t.Fatalf("ProcessControl carrying out the release: %v", err)
			}
			attempt2, err := findLatestAttempt(beadstest.Graph(store), mustGet(t, store, fx.control.ID))
			if err != nil {
				t.Fatalf("finding attempt 2: %v", err)
			}
			if err := updateMetadataAndClose(beadstest.Graph(store), attempt2.ID, map[string]string{
				beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
				beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassTransient,
				beadmeta.FailureReasonMetadataKey: "session_crashed",
			}); err != nil {
				t.Fatalf("worker close of attempt 2: %v", err)
			}

			result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), opts)
			if err != nil {
				t.Fatalf("ProcessControl after the transient failure: %v", err)
			}
			if result.Action != tc.wantAction {
				t.Fatalf("result = %+v, want action %q", result, tc.wantAction)
			}
			got := mustGet(t, store, fx.control.ID)
			if got.Metadata[beadmeta.HeldAttemptMetadataKey] != "1" {
				t.Fatalf("gc.held_attempt = %q, want attempt 2 never held", got.Metadata[beadmeta.HeldAttemptMetadataKey])
			}
			if tc.wantAction == "retry" {
				if got.Status != "open" {
					t.Fatalf("control status = %q, want open on attempt 3", got.Status)
				}
				if n := countAttemptRefs(t, store, "mol-test.approve.attempt.3"); n != 1 {
					t.Fatalf("attempt 3 count = %d, want 1", n)
				}
				return
			}
			if got.Status != "closed" ||
				got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail ||
				got.Metadata[beadmeta.FinalDispositionMetadataKey] != beadmeta.DispositionHardFail ||
				got.Metadata[beadmeta.FailureClassMetadataKey] != beadmeta.FailureClassTransient ||
				got.Metadata[beadmeta.FailedAttemptMetadataKey] != "2" {
				t.Fatalf("control = %s %v, want closed by on_exhausted on attempt 2", got.Status, got.Metadata)
			}
			requireNoAttemptRef(t, store, "mol-test.approve.attempt.3")
		})
	}
}

// TestHeldControlRefusalKeepsReleaseCommandWithinPendingCap records the
// refusal of an attempt with a failure reason longer than the 512-byte
// pending cap and requires the persisted reason to still name the command.
func TestHeldControlRefusalKeepsReleaseCommandWithinPendingCap(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	reason := "plan_sha_mismatch: " + strings.Repeat("approved plan 0123456789abcdef no longer matches the work; ", 10) + "see the review"
	fx := newHeldRetryFixture(t, store, "1", hardFailMeta(reason))
	_, refusal := ProcessControl(beadstest.Graph(store), fx.control, ProcessOptions{Work: beadstest.Work(store)})
	requireHeldRefusal(t, refusal, fx.control.ID, reason)
	if len(refusal.Error()) <= maxControllerRetryErrorMetadata {
		t.Fatalf("premise: refusal is %d bytes, want more than the %d-byte cap", len(refusal.Error()), maxControllerRetryErrorMetadata)
	}

	if _, err := RecordPendingControlRetry(beadstest.Graph(store), fx.control.ID, refusal, time.Now(), DefaultSemanticRetryBudget); err != nil {
		t.Fatalf("RecordPendingControlRetry: %v", err)
	}
	stored := mustGet(t, store, fx.control.ID).Metadata[beadmeta.ControlPendingReasonMetadataKey]
	if len(stored) > maxControllerRetryErrorMetadata {
		t.Fatalf("stored reason is %d bytes, want at most %d", len(stored), maxControllerRetryErrorMetadata)
	}
	for _, want := range []string{
		`"gc convoy release ` + fx.control.ID + ` --retry" (or "--fail" to settle the run)`,
		"gc.failure_reason: plan_sha_mismatch",
	} {
		if !strings.Contains(stored, want) {
			t.Fatalf("stored reason %q, want it to contain %q", stored, want)
		}
	}
}

// delayedReleaseStore runs a release on a store without conditional writes:
// it embeds the beads.Store interface, so no conditional writer resolves
// through it. Before the release's first write to the control it runs stall,
// if set: what other operators and dispatcher passes do while the release sits
// between its checks and its write. With fail set the write then fails;
// otherwise it lands, and pass, a dispatcher pass that reads the control right
// then, runs after it. keys counts the keys the release's writes carry.
type delayedReleaseStore struct {
	beads.Store
	controlID string
	stall     func()
	pass      func()
	fail      bool
	keys      int
}

// write applies one of the release's writes to id, carrying keys keys,
// between stall and pass.
func (s *delayedReleaseStore) write(id string, keys int, apply func() error) error {
	if id != s.controlID {
		return apply()
	}
	s.keys += keys
	if s.stall != nil {
		stall := s.stall
		s.stall = nil
		stall()
	}
	if s.fail {
		return errors.New("injected failure writing the release")
	}
	if err := apply(); err != nil {
		return err
	}
	s.pass()
	return nil
}

func (s *delayedReleaseStore) SetMetadata(id, key, value string) error {
	return s.write(id, 1, func() error { return s.Store.SetMetadata(id, key, value) })
}

func (s *delayedReleaseStore) SetMetadataBatch(id string, kvs map[string]string) error {
	return s.write(id, len(kvs), func() error { return s.Store.SetMetadataBatch(id, kvs) })
}

// controlPass returns a dispatcher pass over the control: it processes the
// control unless it has closed, and accepts a pending result.
func controlPass(t *testing.T, store beads.Store, controlID string, opts ProcessOptions) func() {
	t.Helper()
	return func() {
		t.Helper()
		control := mustGet(t, store, controlID)
		if control.Status == "closed" {
			return
		}
		if _, err := ProcessControl(beadstest.Graph(store), control, opts); err != nil && !errors.Is(err, ErrControlPending) {
			t.Fatalf("dispatcher pass over %s: %v", controlID, err)
		}
	}
}

// secondHoldOfReleasedControl drives a hold-opted control through a hold of
// attempt 1, a --retry release, attempt 2 failing hard, and a hold of attempt
// 2, which leaves attempt 1's carried-out --retry on the control.
func secondHoldOfReleasedControl(t *testing.T) (*beads.MemStore, heldRetryFixture, ProcessOptions) {
	t.Helper()
	store := beads.NewMemStore()
	fx := newHeldRetryFixture(t, store, "1", hardFailMeta("approval_stale"))
	opts := ProcessOptions{Work: beadstest.Work(store)}
	_, err := ProcessControl(beadstest.Graph(store), fx.control, opts)
	requireHeldRefusal(t, err, fx.control.ID, "approval_stale")
	if _, err := ReleaseHeldControl(beadstest.Graph(store), fx.control.ID, beadmeta.HoldReleaseRetry); err != nil {
		t.Fatalf("release --retry of attempt 1: %v", err)
	}
	if _, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), opts); err != nil {
		t.Fatalf("carrying out --retry: %v", err)
	}
	latest, err := findLatestAttempt(beadstest.Graph(store), mustGet(t, store, fx.control.ID))
	if err != nil || beadmeta.RetryAttemptNumber(latest.Metadata) != 2 {
		t.Fatalf("latest attempt = %+v err=%v, want attempt 2", latest, err)
	}
	if err := updateMetadataAndClose(beadstest.Graph(store), latest.ID, hardFailMeta("approval_stale_again")); err != nil {
		t.Fatal(err)
	}
	_, err = ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), opts)
	requireHeldRefusal(t, err, fx.control.ID, "approval_stale_again")
	requireHoldState(t, store, fx.control.ID, "2", map[int]string{1: beadmeta.HoldReleaseRetry})
	return store, fx, opts
}

// TestReleaseOfLaterHoldNeverRunsEarlierDecision pins that, on a store
// without conditional writes, attempt 1's carried-out --retry never decides
// held attempt 2 while an operator releases attempt 2 with --fail. The
// release is one write of one key: a dispatcher pass right after it carries
// out the --fail, and a write that fails leaves attempt 2 held. Neither spawns
// attempt 3.
func TestReleaseOfLaterHoldNeverRunsEarlierDecision(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		fail bool
	}{
		{name: "pass after the write"},
		{name: "the write fails", fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, fx, opts := secondHoldOfReleasedControl(t)
			pass := controlPass(t, store, fx.control.ID, opts)
			release := &delayedReleaseStore{Store: store, controlID: fx.control.ID, pass: pass, fail: tc.fail}
			_, err := ReleaseHeldControl(beadstest.Graph(release), fx.control.ID, beadmeta.HoldReleaseFail)
			if release.keys != 1 {
				t.Fatalf("the release wrote %d keys to the control, want the 1 key of attempt 2", release.keys)
			}
			if tc.fail != (err != nil) {
				t.Fatalf("release --fail of attempt 2 err = %v, want failure only when the write fails", err)
			}
			pass()
			requireNoAttemptRef(t, store, "mol-test.approve.attempt.3")
			got := mustGet(t, store, fx.control.ID)
			if tc.fail {
				if got.Status != "open" {
					t.Fatalf("control status = %q, want open: the failed release recorded nothing", got.Status)
				}
				requireHoldState(t, store, fx.control.ID, "2", map[int]string{1: beadmeta.HoldReleaseRetry})
				return
			}
			if got.Status != "closed" || got.Metadata[beadmeta.FailedAttemptMetadataKey] != "2" {
				t.Fatalf("control = %s failed_attempt=%q, want closed on attempt 2 by its --fail", got.Status, got.Metadata[beadmeta.FailedAttemptMetadataKey])
			}
		})
	}
}

// TestDelayedReleaseNeverDecidesALaterHold stalls a release of held attempt 1
// between its checks and its write. Meanwhile another release of attempt 1 is
// carried out, attempt 2 fails hard and is held, and in some rows an operator
// decides attempt 2. On a store without conditional writes the stalled release
// then writes attempt 1's key, with a dispatcher pass after its write. On a
// store with them its fenced write loses, and its re-check refuses it with
// nothing written: attempt 2 is held now, and the release was not issued for
// attempt 2's failure. A dispatcher pass follows. Either way the stalled
// release never decides attempt 2: attempt 2's own decision is the one carried
// out, and an undecided attempt 2 stays held.
func TestDelayedReleaseNeverDecidesALaterHold(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		fenced  bool
		stalled string
		later   string // attempt 2's recorded decision; empty leaves attempt 2 undecided
	}{
		{name: "stalled fail over a later retry", stalled: beadmeta.HoldReleaseFail, later: beadmeta.HoldReleaseRetry},
		{name: "stalled retry over a later fail", stalled: beadmeta.HoldReleaseRetry, later: beadmeta.HoldReleaseFail},
		{name: "stalled retry over an undecided hold", stalled: beadmeta.HoldReleaseRetry},
		{name: "stalled fail over an undecided hold", stalled: beadmeta.HoldReleaseFail},
		{name: "fenced stalled fail over a later retry", fenced: true, stalled: beadmeta.HoldReleaseFail, later: beadmeta.HoldReleaseRetry},
		{name: "fenced stalled retry over a later fail", fenced: true, stalled: beadmeta.HoldReleaseRetry, later: beadmeta.HoldReleaseFail},
		{name: "fenced stalled retry over an undecided hold", fenced: true, stalled: beadmeta.HoldReleaseRetry},
		{name: "fenced stalled fail over an undecided hold", fenced: true, stalled: beadmeta.HoldReleaseFail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := beads.NewMemStore()
			if tc.fenced {
				requireConditionalWrites(t, store)
			}
			fx := newHeldRetryFixture(t, store, "1", hardFailMeta("approval_stale"))
			opts := ProcessOptions{Work: beadstest.Work(store)}
			_, err := ProcessControl(beadstest.Graph(store), fx.control, opts)
			requireHeldRefusal(t, err, fx.control.ID, "approval_stale")
			pass := controlPass(t, store, fx.control.ID, opts)
			stalled := false
			stall := func() {
				stalled = true
				if _, err := ReleaseHeldControl(beadstest.Graph(store), fx.control.ID, beadmeta.HoldReleaseRetry); err != nil {
					t.Fatalf("release --retry of attempt 1: %v", err)
				}
				pass()
				attempt2, err := findLatestAttempt(beadstest.Graph(store), mustGet(t, store, fx.control.ID))
				if err != nil || beadmeta.RetryAttemptNumber(attempt2.Metadata) != 2 {
					t.Fatalf("latest attempt = %+v err=%v, want attempt 2", attempt2, err)
				}
				if err := updateMetadataAndClose(beadstest.Graph(store), attempt2.ID, hardFailMeta("approval_stale_again")); err != nil {
					t.Fatalf("worker close of attempt 2: %v", err)
				}
				_, err = ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), opts)
				requireHeldRefusal(t, err, fx.control.ID, "approval_stale_again")
				if tc.later == "" {
					return
				}
				if _, err := ReleaseHeldControl(beadstest.Graph(store), fx.control.ID, tc.later); err != nil {
					t.Fatalf("release --%s of attempt 2: %v", tc.later, err)
				}
			}

			var release beads.Store = &delayedReleaseStore{Store: store, controlID: fx.control.ID, stall: stall, pass: pass}
			if tc.fenced {
				release = &releaseWriteHookStore{MemStore: store, controlID: fx.control.ID, hook: stall}
			}
			attempt, err := ReleaseHeldControl(beadstest.Graph(release), fx.control.ID, tc.stalled)
			if !stalled {
				t.Fatal("premise: the stalled release never reached its write")
			}
			if tc.fenced {
				refusal := "the held attempt moved from 1 to 2"
				releases := map[int]string{1: beadmeta.HoldReleaseRetry}
				if tc.later != "" {
					refusal = "held attempt 2 was already released with --" + tc.later
					releases[2] = tc.later
				}
				if !errors.Is(err, ErrControlNotHeld) || !strings.Contains(err.Error(), refusal) {
					t.Fatalf("stalled release --%s of attempt 1 = attempt %d, %v; want ErrControlNotHeld (%s)", tc.stalled, attempt, err, refusal)
				}
				requireHoldState(t, store, fx.control.ID, "2", releases)
				pass()
			} else if err != nil || attempt != 1 {
				t.Fatalf("stalled release --%s = attempt %d, %v; want it recorded for attempt 1, the attempt its checks found held", tc.stalled, attempt, err)
			}

			got := mustGet(t, store, fx.control.ID)
			if recorded := got.Metadata[beadmeta.HoldReleaseMetadataKey(2)]; recorded != tc.later {
				t.Fatalf("attempt 2's release = %q, want %q, the decision its operator recorded", recorded, tc.later)
			}
			switch tc.later {
			case beadmeta.HoldReleaseRetry:
				if got.Status != "open" {
					t.Fatalf("control = %s outcome=%q failed_attempt=%q, want open on the attempt 3 that attempt 2's --retry granted",
						got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], got.Metadata[beadmeta.FailedAttemptMetadataKey])
				}
				if n := countAttemptRefs(t, store, "mol-test.approve.attempt.3"); n != 1 {
					t.Fatalf("attempt 3 count = %d, want the 1 that attempt 2's --retry granted", n)
				}
			case beadmeta.HoldReleaseFail:
				if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail || got.Metadata[beadmeta.FailedAttemptMetadataKey] != "2" {
					t.Fatalf("control = %s outcome=%q failed_attempt=%q, want closed fail on attempt 2, which was released with --fail",
						got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], got.Metadata[beadmeta.FailedAttemptMetadataKey])
				}
				requireNoAttemptRef(t, store, "mol-test.approve.attempt.3")
			default:
				if got.Status != "open" || got.Metadata[beadmeta.HeldAttemptMetadataKey] != "2" {
					t.Fatalf("control = %s held=%q, want open and still holding undecided attempt 2", got.Status, got.Metadata[beadmeta.HeldAttemptMetadataKey])
				}
				requireNoAttemptRef(t, store, "mol-test.approve.attempt.3")
				_, err := ProcessControl(beadstest.Graph(store), got, opts)
				requireHeldRefusal(t, err, fx.control.ID, "approval_stale_again")
			}
		})
	}
}

// releaseWriteHookStore runs hook once, just before the first write that
// carries a release key to the control, fenced or not: what other actors do
// between a release's checks and its write. It embeds the MemStore, so it
// carries the store's conditional-writes stamp and a stamped store resolves
// the hook store itself as the conditional writer.
type releaseWriteHookStore struct {
	*beads.MemStore
	controlID string
	hook      func()
}

func (s *releaseWriteHookStore) beforeReleaseWrite(id string, metadata map[string]string) {
	decides := slices.ContainsFunc(slices.Collect(maps.Keys(metadata)), func(key string) bool {
		return strings.HasPrefix(key, beadmeta.HoldReleasePrefix)
	})
	if !decides || id != s.controlID || s.hook == nil {
		return
	}
	hook := s.hook
	s.hook = nil
	hook()
}

func (s *releaseWriteHookStore) SetMetadata(id, key, value string) error {
	s.beforeReleaseWrite(id, map[string]string{key: value})
	return s.MemStore.SetMetadata(id, key, value)
}

func (s *releaseWriteHookStore) SetMetadataBatch(id string, kvs map[string]string) error {
	s.beforeReleaseWrite(id, kvs)
	return s.MemStore.SetMetadataBatch(id, kvs)
}

func (s *releaseWriteHookStore) UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error {
	s.beforeReleaseWrite(id, opts.Metadata)
	return s.MemStore.UpdateIfMatch(id, expectedRevision, opts)
}

// TestOverlappingReleasesRefuseTheSecond overlaps two releases of held
// attempt 1 on a store with conditional writes: a --fail release passes its
// checks, and before it writes, another operator's --retry release is
// recorded and, in one case, carried out. The --fail release is refused and
// writes nothing, and the --retry stays the decision the dispatcher carries
// out.
func TestOverlappingReleasesRefuseTheSecond(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		carriedOut bool
		refusal    string
	}{
		{name: "retry recorded", refusal: "already released with --retry"},
		{name: "retry carried out", carriedOut: true, refusal: "a later attempt has superseded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := beads.NewMemStore()
			requireConditionalWrites(t, store)
			fx := newHeldRetryFixture(t, store, "1", hardFailMeta("approval_stale"))
			opts := ProcessOptions{Work: beadstest.Work(store)}
			_, err := ProcessControl(beadstest.Graph(store), fx.control, opts)
			requireHeldRefusal(t, err, fx.control.ID, "approval_stale")

			overlapped := &releaseWriteHookStore{MemStore: store, controlID: fx.control.ID}
			overlapped.hook = func() {
				if _, err := ReleaseHeldControl(beadstest.Graph(store), fx.control.ID, beadmeta.HoldReleaseRetry); err != nil {
					t.Fatalf("overlapping --retry release: %v", err)
				}
				if !tc.carriedOut {
					return
				}
				if result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), opts); err != nil || result.Action != "retry" {
					t.Fatalf("pass carrying out the --retry = %+v, %v, want the retry", result, err)
				}
			}
			_, err = ReleaseHeldControl(beadstest.Graph(overlapped), fx.control.ID, beadmeta.HoldReleaseFail)
			if overlapped.hook != nil {
				t.Fatal("premise: the --fail release wrote no decision")
			}
			if !errors.Is(err, ErrControlNotHeld) || !strings.Contains(err.Error(), tc.refusal) {
				t.Fatalf("overlapping --fail release err = %v, want ErrControlNotHeld (%s)", err, tc.refusal)
			}
			requireHoldState(t, store, fx.control.ID, "1", map[int]string{1: beadmeta.HoldReleaseRetry})

			if !tc.carriedOut {
				result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), opts)
				if err != nil || result.Action != "retry" {
					t.Fatalf("pass after the refused --fail = %+v, %v, want the recorded retry", result, err)
				}
			}
			if got := countAttemptRefs(t, store, "mol-test.approve.attempt.2"); got != 1 {
				t.Fatalf("released attempts = %d, want the one --retry granted", got)
			}
		})
	}
}

// pendingSweepStore records the held control's pending refusal, as every
// dispatcher sweep of a held control does, right after a read of the control,
// so a fenced write based on that read meets a moved revision. It does so
// after each read until it has recorded sweeps of them.
type pendingSweepStore struct {
	*beads.MemStore
	controlID string
	refusal   error
	sweeps    int
}

func (s *pendingSweepStore) Get(id string) (beads.Bead, error) {
	b, err := s.MemStore.Get(id)
	if err == nil && id == s.controlID && s.sweeps > 0 {
		s.sweeps--
		if _, recordErr := RecordPendingControlRetry(beadstest.Graph(s.MemStore), id, s.refusal, time.Now(), DefaultSemanticRetryBudget); recordErr != nil {
			return beads.Bead{}, recordErr
		}
	}
	return b, err
}

// TestReleaseHeldControlRechecksAfterALostFence pins the bound on a release
// whose fenced write keeps losing to dispatcher sweeps of the held control:
// one sweep in the window costs a re-read and the release lands; a sweep in
// every window refuses the release with nothing written and the lost fence in
// the error.
func TestReleaseHeldControlRechecksAfterALostFence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		sweeps   int
		recorded bool
	}{
		{name: "one sweep in the window", sweeps: 1, recorded: true},
		{name: "a sweep in every window", sweeps: releaseRecordAttempts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := beads.NewMemStore()
			requireConditionalWrites(t, store)
			fx := newHeldRetryFixture(t, store, "1", hardFailMeta("approval_stale"))
			_, refusal := ProcessControl(beadstest.Graph(store), fx.control, ProcessOptions{Work: beadstest.Work(store)})
			requireHeldRefusal(t, refusal, fx.control.ID, "approval_stale")

			swept := &pendingSweepStore{MemStore: store, controlID: fx.control.ID, refusal: refusal, sweeps: tc.sweeps}
			attempt, err := ReleaseHeldControl(beadstest.Graph(swept), fx.control.ID, beadmeta.HoldReleaseRetry)
			if swept.sweeps != 0 {
				t.Fatalf("premise: %d sweeps never ran", swept.sweeps)
			}
			if got := mustGet(t, store, fx.control.ID).Metadata[beadmeta.ControlPendingCountMetadataKey]; got != strconv.Itoa(tc.sweeps) {
				t.Fatalf("pending count = %q, want %d sweeps recorded", got, tc.sweeps)
			}
			if tc.recorded {
				if err != nil || attempt != 1 {
					t.Fatalf("release after one lost fence = attempt %d, %v; want held attempt 1 released", attempt, err)
				}
				requireHoldState(t, store, fx.control.ID, "1", map[int]string{1: beadmeta.HoldReleaseRetry})
				return
			}
			if err == nil || !beads.IsPreconditionFailed(err) || !strings.Contains(err.Error(), "nothing was recorded") {
				t.Fatalf("release err = %v, want the lost fence and nothing recorded", err)
			}
			requireHoldState(t, store, fx.control.ID, "1", nil)
		})
	}
}

// TestReleaseHeldControlRequiredConditionalWritesUnavailable pins that a
// store whose conditional writes are required but unavailable refuses a
// release and writes nothing, rather than recording it unfenced.
func TestReleaseHeldControlRequiredConditionalWritesUnavailable(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	requireConditionalWrites(t, store)
	fx := newHeldRetryFixture(t, store, "1", hardFailMeta("approval_stale"))
	_, err := ProcessControl(beadstest.Graph(store), fx.control, ProcessOptions{Work: beadstest.Work(store)})
	requireHeldRefusal(t, err, fx.control.ID, "approval_stale")
	store.DisableConditionalWrites = true
	before := mustGet(t, store, fx.control.ID).Revision

	_, err = ReleaseHeldControl(beadstest.Graph(store), fx.control.ID, beadmeta.HoldReleaseRetry)
	if !beads.IsConditionalWritesRequired(err) {
		t.Fatalf("release err = %v, want the require-mode refusal", err)
	}
	if after := mustGet(t, store, fx.control.ID).Revision; after != before {
		t.Fatalf("control revision moved %d -> %d: the refused release wrote", before, after)
	}
	requireHoldState(t, store, fx.control.ID, "1", nil)
}
