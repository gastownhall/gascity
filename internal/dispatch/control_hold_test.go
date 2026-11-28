package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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

// releaseClearFailingStore fails the post-spawn write that clears a carried-out
// release, standing in for a crash between the spawn and the clear.
type releaseClearFailingStore struct {
	beads.Store
}

func (s releaseClearFailingStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if value, ok := kvs[beadmeta.HoldReleaseMetadataKey]; ok && value == "" {
		return errors.New("injected store failure clearing the release")
	}
	return s.Store.SetMetadataBatch(id, kvs)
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

// heldControlKeys are the keys a carried-out retry release clears.
var heldControlKeys = []string{
	beadmeta.HeldAttemptMetadataKey,
	beadmeta.HoldReleaseMetadataKey,
	beadmeta.HoldReleaseAttemptMetadataKey,
	beadmeta.ControlPendingReasonMetadataKey,
	beadmeta.ControlPendingCountMetadataKey,
	beadmeta.ControlPendingFirstSeenMetadataKey,
	beadmeta.ControlPendingStalledMetadataKey,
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

	if err := ReleaseHeldControl(beadstest.Graph(run.store), control.ID, beadmeta.HoldReleaseRetry); err != nil {
		t.Fatalf("ReleaseHeldControl: %v", err)
	}
	released := mustGetBead(t, run.store, control.ID)
	if got := released.Metadata[beadmeta.HoldReleaseMetadataKey]; got != beadmeta.HoldReleaseRetry {
		t.Fatalf("gc.hold_release = %q, want retry", got)
	}
	if got := released.Metadata[beadmeta.HoldReleaseAttemptMetadataKey]; got != "1" {
		t.Fatalf("gc.hold_release_attempt = %q, want 1", got)
	}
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
	for _, key := range heldControlKeys {
		if got := after.Metadata[key]; got != "" {
			t.Fatalf("control %s = %q after the release, want cleared", key, got)
		}
	}
	attempt2 := heldRunBead(t, run, ".approve.attempt.2")
	if attempt2.Status != "open" {
		t.Fatalf("attempt 2 status = %q, want open", attempt2.Status)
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

func TestReleaseHeldRetryControlSpawnIsCrashSafe(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	fx := newHeldRetryFixture(t, store, "1", hardFailMeta("approval_stale"))
	_, err := ProcessControl(beadstest.Graph(store), fx.control, ProcessOptions{Work: beadstest.Work(store)})
	requireHeldRefusal(t, err, fx.control.ID, "approval_stale")
	if err := ReleaseHeldControl(beadstest.Graph(store), fx.control.ID, beadmeta.HoldReleaseRetry); err != nil {
		t.Fatalf("ReleaseHeldControl: %v", err)
	}

	failing := releaseClearFailingStore{Store: store}
	_, err = ProcessControl(beadstest.Graph(failing), mustGet(t, store, fx.control.ID), ProcessOptions{Work: beadstest.Work(failing)})
	if !errors.Is(err, ErrControlPending) || !strings.Contains(err.Error(), "injected store failure") {
		t.Fatalf("ProcessControl with the release clear failing: err = %v, want a pending error naming the store failure", err)
	}
	if got := mustGet(t, store, fx.control.ID); got.Status != "open" || got.Metadata[beadmeta.OutcomeMetadataKey] != "" {
		t.Fatalf("control = %s outcome=%q after the failed clear, want open with no outcome", got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
	}
	const attempt2 = "mol-test.approve.attempt.2"
	if got := countAttemptRefs(t, store, attempt2); got != 1 {
		t.Fatalf("attempts carrying %s = %d, want 1", attempt2, got)
	}

	_, err = ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if !errors.Is(err, ErrControlPending) || errors.Is(err, ErrControlDriftPending) {
		t.Fatalf("next sweep err = %v, want plain ErrControlPending on the open attempt 2", err)
	}
	if got := countAttemptRefs(t, store, attempt2); got != 1 {
		t.Fatalf("attempts carrying %s after the next sweep = %d, want 1", attempt2, got)
	}
	requireNoAttemptRef(t, store, "mol-test.approve.attempt.3")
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
		beadmeta.HeldAttemptMetadataKey:        "1",
		beadmeta.HoldReleaseMetadataKey:        beadmeta.HoldReleaseRetry,
		beadmeta.HoldReleaseAttemptMetadataKey: "1",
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
			err := ReleaseHeldControl(beadstest.Graph(counting), fx.control.ID, tt.decision)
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
	err := ReleaseHeldControl(beadstest.Graph(counting), fx.control.ID, "pause")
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
	if err := ReleaseHeldControl(beadstest.Graph(heldStore), held.control.ID, beadmeta.HoldReleaseFail); err != nil {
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
	if err := ReleaseHeldControl(beadstest.Graph(run.store), control.ID, beadmeta.HoldReleaseFail); err != nil {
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
					if err := ReleaseHeldControl(beadstest.Graph(store), fx.control.ID, release); err != nil {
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
