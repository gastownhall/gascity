package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// bdShapedReadyRows makes the fixture's work query answer the way `bd ready
// --json` does on a single-store city: every served row that is still open,
// carrying its dependency edges inline, and no readiness judgment beyond bd's
// own, so a closed blocker satisfies its edge whatever its metadata says.
func (f *hookWorkflowStopFixture) bdShapedReadyRows() hookClaimOps {
	ops := f.ops()
	ops.Runner = func(string, string) (string, error) {
		rows := []beads.Bead{}
		for _, id := range f.served {
			b, err := f.store.Get(id)
			if err != nil {
				return "", err
			}
			if b.Status == "closed" {
				continue
			}
			deps, err := f.store.DepList(id, "down")
			if err != nil {
				return "", err
			}
			b.Dependencies = deps
			rows = append(rows, b)
		}
		out, err := json.Marshal(rows)
		return string(out), err
	}
	return ops
}

// scopeBodyFixture is a running scoped workflow whose body bead carries
// bodyMeta, with a teardown attempt that needs the body and is offered as bd
// offers it, ahead of a live step of another run.
type scopeBodyFixture struct {
	*hookWorkflowStopFixture
	body     beads.Bead
	teardown beads.Bead
	live     beads.Bead
}

func newScopeBodyFixture(t *testing.T, bodyMeta map[string]string, teardownAssignee string) scopeBodyFixture {
	t.Helper()
	f := newHookWorkflowStopFixture(t)
	run := f.root("scoped work", "")
	meta := map[string]string{"gc.root_bead_id": run.ID, "gc.kind": "scope", "gc.scope_role": "body"}
	for k, v := range bodyMeta {
		meta[k] = v
	}
	body := f.create(beads.Bead{Title: "body", Type: "task", Metadata: meta})
	teardown := f.step("cleanup-worktree attempt", run.ID, map[string]string{"gc.step_id": "cleanup-worktree", "gc.attempt": "1"})
	if err := f.store.DepAdd(teardown.ID, body.ID, "blocks"); err != nil {
		t.Fatalf("teardown needs body: %v", err)
	}
	if teardownAssignee != "" {
		if err := f.store.Update(teardown.ID, beads.UpdateOpts{Assignee: &teardownAssignee}); err != nil {
			t.Fatalf("assigning teardown: %v", err)
		}
	}
	if _, err := f.store.CloseAll([]string{body.ID}, nil); err != nil {
		t.Fatalf("closing body: %v", err)
	}
	other := f.root("other run", "")
	live := f.step("next", other.ID, nil)
	f.served = []string{teardown.ID, live.ID}
	return scopeBodyFixture{hookWorkflowStopFixture: f, body: body, teardown: teardown, live: live}
}

func (f scopeBodyFixture) claim() (string, string) {
	f.t.Helper()
	return f.runWith(f.bdShapedReadyRows())
}

// TestHookClaimWithholdsTheDependentOfAScopeBodyAwaitingItsVerdict is #6223 on
// the default single-store city: `gc bd close <body> --force` closed the scope
// body with no gc.outcome while its members were still running, and bd ready
// offered the teardown attempt because its only blocker was closed. gc's
// readiness withholds a dependent of a body without its verdict, so the claim
// must not take it, from the routed tier or as a ready assignment. It must stay
// open, unclaimed and unclosed, for the scope's verdict to release.
func TestHookClaimWithholdsTheDependentOfAScopeBodyAwaitingItsVerdict(t *testing.T) {
	for _, tc := range []struct {
		name     string
		assignee string
	}{
		{name: "routed"},
		{name: "ready assignment", assignee: "worker-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newScopeBodyFixture(t, nil, tc.assignee)

			got, stderr := f.claim()

			if got != f.live.ID {
				t.Fatalf("handed out %q, want the live step %s; stderr=%s", got, f.live.ID, stderr)
			}
			f.wantNeverClaimed(f.teardown.ID)
			if teardown := f.get(f.teardown.ID); teardown.Status != "open" {
				t.Fatalf("teardown %s = %s outcome=%q, want it left open for the scope's verdict to release", f.teardown.ID, teardown.Status, teardown.Metadata["gc.outcome"])
			}
			if !strings.Contains(stderr, f.body.ID) || !strings.Contains(stderr, "without a gc.outcome verdict") {
				t.Fatalf("stderr = %q, want it to name body %s as closed without a verdict", stderr, f.body.ID)
			}
		})
	}
}

// TestHookClaimServesTheDependentOfASettledScopeBody is the gate's positive
// control: once the body carries its verdict, pass or fail, the scope settled
// and its teardown is claimed as before.
func TestHookClaimServesTheDependentOfASettledScopeBody(t *testing.T) {
	for _, outcome := range []string{"pass", "fail", "canceled"} {
		t.Run(outcome, func(t *testing.T) {
			f := newScopeBodyFixture(t, map[string]string{"gc.outcome": outcome}, "")

			got, stderr := f.claim()

			if got != f.teardown.ID {
				t.Fatalf("handed out %q, want teardown %s once the body settled %s; stderr=%s", got, f.teardown.ID, outcome, stderr)
			}
		})
	}
}

// TestHookClaimAppliesGcReadinessToEveryClosedBlocker pins that the gate is
// gc's readiness rule, not a scope-body special case: a closed blocker that
// recorded gc.work_outcome=blocked withholds its dependent unless it is a
// formula step whose dispatch passed (beads.ReadinessWorkOutcome).
func TestHookClaimAppliesGcReadinessToEveryClosedBlocker(t *testing.T) {
	for _, tc := range []struct {
		name     string
		meta     map[string]string
		withheld bool
	}{
		{name: "work bead closed blocked", meta: map[string]string{"gc.work_outcome": "blocked"}, withheld: true},
		{name: "formula step closed blocked that passed", meta: map[string]string{"gc.work_outcome": "blocked", "gc.step_ref": "mol.step", "gc.outcome": "pass"}},
		{name: "plain close", meta: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			run := f.root("run", "")
			blocker := f.step("blocker", run.ID, tc.meta)
			dependent := f.step("dependent", run.ID, nil)
			if err := f.store.DepAdd(dependent.ID, blocker.ID, "blocks"); err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.CloseAll([]string{blocker.ID}, nil); err != nil {
				t.Fatal(err)
			}
			f.served = []string{dependent.ID}

			got, stderr := f.runWith(f.bdShapedReadyRows())

			if tc.withheld {
				if got != "" {
					t.Fatalf("handed out %q, want nothing while closed blocker %s withholds it; stderr=%s", got, blocker.ID, stderr)
				}
				f.wantNeverClaimed(dependent.ID)
				return
			}
			if got != dependent.ID {
				t.Fatalf("handed out %q, want %s; stderr=%s", got, dependent.ID, stderr)
			}
		})
	}
}

// TestHookClaimSkipsABlockerItsStoreDoesNotHold pins the not-found half of the
// gate's read contract. A blocker the candidate's store reports absent
// (beads.ErrNotFound) lives in another store, whose reader already applied the
// veto before offering the row, or was deleted since. On a split city that is
// nearly every blocker of a graph step read through the work leg, so it
// withholds nothing and says nothing: the claim proceeds as it did before the
// gate, with no stderr line for the absent blocker.
func TestHookClaimSkipsABlockerItsStoreDoesNotHold(t *testing.T) {
	f := newHookWorkflowStopFixture(t)
	run := f.root("run", "")
	dependent := f.step("dependent", run.ID, nil)
	f.served = []string{dependent.ID}
	ops := f.bdShapedReadyRows()
	runner := ops.Runner
	ops.Runner = func(query, dir string) (string, error) {
		out, err := runner(query, dir)
		if err != nil {
			return out, err
		}
		var rows []beads.Bead
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			return "", err
		}
		for i := range rows {
			rows[i].Dependencies = append(rows[i].Dependencies, beads.Dep{IssueID: rows[i].ID, DependsOnID: "gc-elsewhere", Type: "blocks"})
		}
		encoded, err := json.Marshal(rows)
		return string(encoded), err
	}

	got, stderr := f.runWith(ops)

	if got != dependent.ID {
		t.Fatalf("handed out %q, want %s; stderr=%s", got, dependent.ID, stderr)
	}
	if strings.Contains(stderr, "gc-elsewhere") {
		t.Fatalf("stderr = %q, want no line for gc-elsewhere: a blocker its store does not hold is skipped silently", stderr)
	}
}

// errBlockerReadFailed is an operational read failure: the store command
// failed or timed out, which says nothing about whether the bead exists.
var errBlockerReadFailed = errors.New("bd show: signal: killed")

// blockerReadFailingStore is the candidate's store with the read of one
// blocker failing operationally (errBlockerReadFailed) rather than reporting
// the bead absent.
type blockerReadFailingStore struct {
	*beads.MemStore
	failID string
}

func (s blockerReadFailingStore) Get(id string) (beads.Bead, error) {
	if id == s.failID {
		return beads.Bead{}, fmt.Errorf("getting bead %q: %w", id, errBlockerReadFailed)
	}
	return s.MemStore.Get(id)
}

// TestHookClaimWithholdsTheDependentWhenItsBlockerCannotBeRead pins the other
// half: an operational read failure is not evidence the blocker settled. bd
// offered the teardown because its body is closed, but reading the body failed,
// so whether it carries its verdict is unknown. Neither tier may claim the
// teardown, which would start it while the scope's members run (#6223). It
// stays open for a later poll to judge, stderr names the failed read, and a
// hook left with nothing to claim drains claims_errored, not as idle.
func TestHookClaimWithholdsTheDependentWhenItsBlockerCannotBeRead(t *testing.T) {
	for _, tc := range []struct {
		name     string
		assignee string
	}{
		{name: "routed"},
		{name: "ready assignment", assignee: "worker-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newScopeBodyFixture(t, nil, tc.assignee)
			ops := f.bdShapedReadyRows()
			ops.WorkflowStore = func(context.Context, string, []string, string, string) beads.Store {
				return blockerReadFailingStore{MemStore: f.store, failID: f.body.ID}
			}

			got, stderr := f.runWith(ops)

			if got != f.live.ID {
				t.Fatalf("handed out %q, want the live step %s while body %s cannot be read; stderr=%s", got, f.live.ID, f.body.ID, stderr)
			}
			if !strings.Contains(stderr, f.body.ID) || !strings.Contains(stderr, errBlockerReadFailed.Error()) {
				t.Fatalf("stderr = %q, want it to name body %s and the failed read %q", stderr, f.body.ID, errBlockerReadFailed)
			}

			f.served = []string{f.teardown.ID}
			result, stderr := f.resultWith(ops)

			if result.Action != "drain" || result.Reason != hookClaimReasonClaimsErrored {
				t.Fatalf("result = %s %s (bead %q), want a %s drain: a failed blocker read is not idle; stderr=%s", result.Action, result.Reason, result.BeadID, hookClaimReasonClaimsErrored, stderr)
			}
			f.wantNeverClaimed(f.teardown.ID)
			if teardown := f.get(f.teardown.ID); teardown.Status != "open" || teardown.Assignee != tc.assignee {
				t.Fatalf("teardown %s = %s assignee %q, want it left open as it was (assignee %q) for a later poll to judge", f.teardown.ID, teardown.Status, teardown.Assignee, tc.assignee)
			}
		})
	}
}
