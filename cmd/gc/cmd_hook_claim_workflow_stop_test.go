package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// hookWorkflowStopFixture drives `gc hook --claim` against a MemStore that
// holds the candidates AND their workflow ancestry, so the claim tiers, the
// claim CAS and the stop gate all see one ledger. served lists the ids the work
// query returns, in order; closed rows drop out of it like they would from bd
// ready.
type hookWorkflowStopFixture struct {
	t      *testing.T
	store  *beads.MemStore
	served []string
	claims []string
	// afterClaim runs inside the claim CAS, after it commits: the window in
	// which a workflow root can settle under a claim already in flight.
	afterClaim func(id string)
}

func newHookWorkflowStopFixture(t *testing.T) *hookWorkflowStopFixture {
	t.Helper()
	return &hookWorkflowStopFixture{t: t, store: beads.NewMemStore()}
}

func (f *hookWorkflowStopFixture) create(b beads.Bead) beads.Bead {
	f.t.Helper()
	created, err := f.store.Create(b)
	if err != nil {
		f.t.Fatalf("create %q: %v", b.Title, err)
	}
	return created
}

// root creates a graph.v2 workflow root, linked to a drain control when
// drainControlID is set (the shape a drain item workflow root carries).
func (f *hookWorkflowStopFixture) root(title, drainControlID string) beads.Bead {
	meta := map[string]string{"gc.kind": "workflow", "gc.formula_contract": "graph.v2"}
	if drainControlID != "" {
		meta["gc.drain_control_id"] = drainControlID
	}
	return f.create(beads.Bead{Title: title, Type: "molecule", Metadata: meta})
}

// step creates a routed workflow member of rootID.
func (f *hookWorkflowStopFixture) step(title, rootID string, extra map[string]string) beads.Bead {
	meta := map[string]string{"gc.root_bead_id": rootID, "gc.routed_to": "worker"}
	for k, v := range extra {
		meta[k] = v
	}
	return f.create(beads.Bead{Title: title, Type: "task", Metadata: meta})
}

func (f *hookWorkflowStopFixture) closeAs(id, outcome string, extra map[string]string) {
	f.t.Helper()
	meta := map[string]string{"gc.outcome": outcome}
	for k, v := range extra {
		meta[k] = v
	}
	if _, err := f.store.CloseAll([]string{id}, meta); err != nil {
		f.t.Fatalf("close %s: %v", id, err)
	}
}

func (f *hookWorkflowStopFixture) get(id string) beads.Bead {
	f.t.Helper()
	b, err := f.store.Get(id)
	if err != nil {
		f.t.Fatalf("get %s: %v", id, err)
	}
	return b
}

func (f *hookWorkflowStopFixture) ops() hookClaimOps {
	return hookClaimOps{
		Runner: func(string, string) (string, error) {
			rows := []beads.Bead{}
			for _, id := range f.served {
				b, err := f.store.Get(id)
				if err != nil {
					return "", err
				}
				if b.Status == "closed" {
					continue
				}
				rows = append(rows, b)
			}
			out, err := json.Marshal(rows)
			return string(out), err
		},
		Claim: func(_ context.Context, _ string, _ []string, id, assignee string) (beads.Bead, bool, error) {
			f.claims = append(f.claims, id)
			current, err := f.store.Get(id)
			if err != nil {
				return beads.Bead{}, false, err
			}
			if current.Status == "closed" || (current.Assignee != "" && current.Assignee != assignee) {
				return current, false, nil
			}
			status := "in_progress"
			if err := f.store.Update(id, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
				return beads.Bead{}, false, err
			}
			if f.afterClaim != nil {
				f.afterClaim(id)
			}
			claimed, err := f.store.Get(id)
			return claimed, true, err
		},
		Release: func(_ context.Context, _ string, _ []string, id, assignee string) (bool, error) {
			current, err := f.store.Get(id)
			if err != nil || current.Status != "in_progress" || current.Assignee != assignee {
				return false, err
			}
			status, none := "open", ""
			return true, f.store.Update(id, beads.UpdateOpts{Status: &status, Assignee: &none})
		},
		ReadWorkMeta: func(_ context.Context, _ string, _ []string, id, _ string) (beads.Bead, error) {
			return f.store.Get(id)
		},
		ListContinuation: func(_ context.Context, _ string, _ []string, rootID, group string) ([]beads.Bead, error) {
			return f.store.List(beads.ListQuery{
				Status:   "open",
				Metadata: map[string]string{"gc.root_bead_id": rootID, "gc.continuation_group": group},
			})
		},
		AssignContinuation: func(_ context.Context, _ string, _ []string, id, assignee string) error {
			return f.store.Update(id, beads.UpdateOpts{Assignee: &assignee})
		},
		WorkflowStore: func(context.Context, string, []string, string, string) beads.Store {
			return f.store
		},
		StampWorkMeta:            func(context.Context, string, []string, string, string, map[string]string) error { return nil },
		StampSessionClaim:        func(string, string) error { return nil },
		PublishRunMap:            func(string, string, ...string) error { return nil },
		EmitExecutionStepStarted: func(beads.Bead, string, []string, string) {},
		EmitClaimRejected:        func(string, string, string) {},
		EnqueueContinuationNudge: func(string, string, io.Writer) {},
		ResolveWorkBranch:        func(hookClaimWorkTree) string { return "" },
		ResolveSessionWorkDir:    func(string) string { return "" },
		DrainAck:                 func(io.Writer) error { return nil },
	}
}

// run invokes one `gc hook --claim` and returns the bead it handed out (empty
// when it handed out nothing).
func (f *hookWorkflowStopFixture) run() (string, string) {
	f.t.Helper()
	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", f.t.TempDir(), hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		DrainAck:           true,
		JSON:               true,
	}, f.ops(), &stdout, &stderr)
	if code != 0 {
		f.t.Fatalf("doHookClaim = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		var result hookClaimJSONResult
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			f.t.Fatalf("decode claim result %q: %v", line, err)
		}
		if result.Action == "work" {
			return result.BeadID, stderr.String()
		}
	}
	return "", stderr.String()
}

func (f *hookWorkflowStopFixture) wantClosed(id, outcome string) {
	f.t.Helper()
	got := f.get(id)
	if got.Status != "closed" || got.Metadata["gc.outcome"] != outcome {
		f.t.Fatalf("%s = status %q outcome %q, want closed %s so no later poll offers it again", id, got.Status, got.Metadata["gc.outcome"], outcome)
	}
}

func (f *hookWorkflowStopFixture) wantNeverClaimed(id string) {
	f.t.Helper()
	for _, claimed := range f.claims {
		if claimed == id {
			f.t.Fatalf("claim CAS ran on %s (claims=%v); a step under a stopped workflow must not be claimed", id, f.claims)
		}
	}
}

// TestHookClaimSkipsStepUnderFailedRoot is the first half of the live failure:
// a do-work root closed gc.outcome=fail and a worker still claimed one of its
// open steps minutes later, because nothing on the claim path read the root.
// The step must not be claimed through any tier, must be closed skipped (the
// finalizer sweep's own residue outcome) so it stops being offered, and the
// hook must move on to live work behind it.
func TestHookClaimSkipsStepUnderFailedRoot(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   string
		assignee string
	}{
		{name: "routed", status: "open"},
		{name: "ready assignment", status: "open", assignee: "worker-1"},
		{name: "existing assignment", status: "in_progress", assignee: "worker-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			failed := f.root("do-work", "")
			stranded := f.step("implement", failed.ID, nil)
			if tc.status != "open" || tc.assignee != "" {
				status, assignee := tc.status, tc.assignee
				if err := f.store.Update(stranded.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
					t.Fatal(err)
				}
			}
			f.closeAs(failed.ID, "fail", nil)
			live := f.root("other run", "")
			next := f.step("next", live.ID, nil)
			f.served = []string{stranded.ID, next.ID}

			got, stderr := f.run()

			if got != next.ID {
				t.Fatalf("handed out %q, want the live step %s; stderr=%s", got, next.ID, stderr)
			}
			f.wantNeverClaimed(stranded.ID)
			f.wantClosed(stranded.ID, "skipped")
		})
	}
}

// TestHookClaimSkipsStepUnderCanceledParentRun is the second half: the parent
// implement run was canceled, but the nested do-work item root it drained into
// stayed open, so its steps carried a live gc.root_bead_id and were claimed six
// minutes after the cancel. The gate must follow the item root's
// gc.drain_control_id up to the run and close the step as canceled.
func TestHookClaimSkipsStepUnderCanceledParentRun(t *testing.T) {
	f := newHookWorkflowStopFixture(t)
	run := f.root("implement", "")
	drain := f.create(beads.Bead{Title: "drain", Type: "task", Metadata: map[string]string{
		"gc.root_bead_id": run.ID,
		"gc.kind":         "drain",
	}})
	item := f.root("do-work", drain.ID)
	stranded := f.step("implement", item.ID, nil)
	f.closeAs(run.ID, "canceled", map[string]string{"gc.cancel_requested": "true"})
	f.served = []string{stranded.ID}

	got, stderr := f.run()

	if got != "" {
		t.Fatalf("handed out %q, want nothing; stderr=%s", got, stderr)
	}
	f.wantNeverClaimed(stranded.ID)
	f.wantClosed(stranded.ID, "canceled")
}

// TestHookClaimSkipsStepsUnderRunMarkedCanceling covers the window a run
// cancel opens with its first write: the run root is still open and carries
// only gc.cancel_requested, while the cancel interrupts the run's sessions and
// closes its beads. A worker polling in that window, an interrupted one
// included, must not claim the run's open steps or those of a drain item
// workflow whose own root is still open.
func TestHookClaimSkipsStepsUnderRunMarkedCanceling(t *testing.T) {
	f := newHookWorkflowStopFixture(t)
	run := f.root("implement", "")
	runStep := f.step("review", run.ID, nil)
	drain := f.create(beads.Bead{Title: "drain", Type: "task", Metadata: map[string]string{
		"gc.root_bead_id": run.ID,
		"gc.kind":         "drain",
	}})
	item := f.root("do-work", drain.ID)
	itemStep := f.step("implement", item.ID, nil)
	if err := f.store.SetMetadata(run.ID, "gc.cancel_requested", "true"); err != nil {
		t.Fatal(err)
	}
	f.served = []string{runStep.ID, itemStep.ID}

	got, stderr := f.run()

	if got != "" {
		t.Fatalf("handed out %q, want nothing; stderr=%s", got, stderr)
	}
	for _, id := range []string{runStep.ID, itemStep.ID} {
		f.wantNeverClaimed(id)
		f.wantClosed(id, "canceled")
	}
	if root := f.get(run.ID); root.Status == "closed" {
		t.Fatalf("run root closed by the claim gate; closing it is the cancel's job")
	}
}

// TestHookClaimStillServesTeardownTailUnderFailedRoot pins the exemption: the
// teardown tail runs after its root settles by contract (it may branch on
// ROOT_OUTCOME and releases the workflow's resources), so a settled root must
// not stop it. Retry expansion strips gc.scope_role from the first attempt, so
// an attempt linked to a teardown step only by gc.step_id is exempt too.
func TestHookClaimStillServesTeardownTailUnderFailedRoot(t *testing.T) {
	for _, tc := range []struct {
		name string
		meta map[string]string
	}{
		{name: "teardown step", meta: map[string]string{"gc.scope_role": "teardown", "gc.step_id": "cleanup"}},
		{name: "teardown attempt", meta: map[string]string{"gc.step_id": "cleanup", "gc.attempt": "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			failed := f.root("do-work", "")
			f.step("cleanup", failed.ID, map[string]string{"gc.scope_role": "teardown", "gc.step_id": "cleanup", "gc.routed_to": "nobody"})
			teardown := f.step("cleanup run", failed.ID, tc.meta)
			f.closeAs(failed.ID, "fail", nil)
			f.served = []string{teardown.ID}

			got, stderr := f.run()

			if got != teardown.ID {
				t.Fatalf("handed out %q, want teardown %s; stderr=%s", got, teardown.ID, stderr)
			}
		})
	}
}

// TestHookClaimUnderLiveWorkflowIsUnchanged: a live chain (open step, open item
// root, open run) claims exactly as before and closes nothing.
func TestHookClaimUnderLiveWorkflowIsUnchanged(t *testing.T) {
	f := newHookWorkflowStopFixture(t)
	run := f.root("implement", "")
	drain := f.create(beads.Bead{Title: "drain", Type: "task", Metadata: map[string]string{
		"gc.root_bead_id": run.ID,
		"gc.kind":         "drain",
	}})
	item := f.root("do-work", drain.ID)
	step := f.step("implement", item.ID, nil)
	f.served = []string{step.ID}

	got, stderr := f.run()

	if got != step.ID {
		t.Fatalf("handed out %q, want %s; stderr=%s", got, step.ID, stderr)
	}
	if claimed := f.get(step.ID); claimed.Status != "in_progress" || claimed.Assignee != "worker-1" {
		t.Fatalf("step = status %q assignee %q, want in_progress worker-1", claimed.Status, claimed.Assignee)
	}
	for _, id := range []string{run.ID, drain.ID, item.ID} {
		if b := f.get(id); b.Status == "closed" {
			t.Fatalf("%s closed by a live claim", id)
		}
	}
}

// TestHookClaimRechecksWorkflowAfterClaim covers the race window: the root
// settles while the claim CAS is in flight. The claim this invocation just won
// must not be handed to the worker; it is closed as the stop requires.
func TestHookClaimRechecksWorkflowAfterClaim(t *testing.T) {
	f := newHookWorkflowStopFixture(t)
	root := f.root("do-work", "")
	step := f.step("implement", root.ID, nil)
	f.served = []string{step.ID}
	f.afterClaim = func(string) { f.closeAs(root.ID, "fail", nil) }

	got, stderr := f.run()

	if got != "" {
		t.Fatalf("handed out %q, want nothing once the root settled under the claim; stderr=%s", got, stderr)
	}
	f.wantClosed(step.ID, "skipped")
}

// TestHookClaimDoesNotPreassignSiblingsUnderStoppedWorkflow: a teardown step
// is still served under a failed root, but the continuation siblings it shares
// a group with are ordinary work under that same stopped root and must not be
// pinned to the session.
func TestHookClaimDoesNotPreassignSiblingsUnderStoppedWorkflow(t *testing.T) {
	f := newHookWorkflowStopFixture(t)
	failed := f.root("do-work", "")
	teardown := f.step("cleanup", failed.ID, map[string]string{
		"gc.scope_role":         "teardown",
		"gc.step_id":            "cleanup",
		"gc.continuation_group": "lane",
	})
	sibling := f.step("implement", failed.ID, map[string]string{"gc.continuation_group": "lane"})
	f.closeAs(failed.ID, "fail", nil)
	f.served = []string{teardown.ID}

	got, stderr := f.run()

	if got != teardown.ID {
		t.Fatalf("handed out %q, want teardown %s; stderr=%s", got, teardown.ID, stderr)
	}
	if pinned := f.get(sibling.ID); pinned.Assignee != "" {
		t.Fatalf("sibling %s pinned to %q under a failed root", sibling.ID, pinned.Assignee)
	}
}

// slowWorkflowStore charges every ancestry read the stop gate makes against the
// invocation clock, the way a bd store at ~1s per call does.
type slowWorkflowStore struct {
	beads.Store
	charge func()
}

func (s slowWorkflowStore) Get(id string) (beads.Bead, error) {
	s.charge()
	return s.Store.Get(id)
}

// TestHookClaimWorkflowRecheckDoesNotSpendTheLandingWindow pins what the
// straddle fence measures: when the claim CAS returned, not how long the reads
// after it took. A CAS that lands inside the claim window plus its reserved
// mutation budget is a kept claim even when the post-CAS workflow re-check, on a
// slow store, carries the invocation past that line; one that lands past it is
// still unwound.
func TestHookClaimWorkflowRecheckDoesNotSpendTheLandingWindow(t *testing.T) {
	const window = time.Minute
	for _, tier := range []struct {
		name     string
		assignee string
	}{
		{name: "routed"},
		{name: "ready assignment", assignee: "worker-1"},
	} {
		for _, tc := range []struct {
			name    string
			landing time.Duration // invocation age at which the claim CAS returns
			kept    bool
		}{
			{name: "landed inside reserve", landing: window + hookClaimMutationTimeout - time.Second, kept: true},
			{name: "landed past reserve", landing: window + hookClaimMutationTimeout + time.Second},
		} {
			t.Run(tier.name+"/"+tc.name, func(t *testing.T) {
				f := newHookWorkflowStopFixture(t)
				// A live nested chain, so the re-check walks several ancestry reads.
				run := f.root("implement", "")
				drain := f.create(beads.Bead{Title: "drain", Type: "task", Metadata: map[string]string{
					"gc.root_bead_id": run.ID,
					"gc.kind":         "drain",
				}})
				item := f.root("do-work", drain.ID)
				step := f.step("implement", item.ID, nil)
				if tier.assignee != "" {
					assignee := tier.assignee
					if err := f.store.Update(step.ID, beads.UpdateOpts{Assignee: &assignee}); err != nil {
						t.Fatal(err)
					}
				}
				f.served = []string{step.ID}

				invokedAt := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
				clock := invokedAt
				landed := false
				ops := f.ops()
				ops.Now = func() time.Time { return clock }
				ops.InvokedAt = invokedAt
				ops.ClaimWindow = window
				baseClaim := ops.Claim
				ops.Claim = func(ctx context.Context, dir string, env []string, id, assignee string) (beads.Bead, bool, error) {
					claimed, ok, err := baseClaim(ctx, dir, env, id, assignee)
					clock = invokedAt.Add(tc.landing)
					landed = true
					return claimed, ok, err
				}
				ops.WorkflowStore = func(context.Context, string, []string, string, string) beads.Store {
					return slowWorkflowStore{Store: f.store, charge: func() {
						if landed {
							clock = clock.Add(5 * time.Second)
						}
					}}
				}

				var stdout, stderr bytes.Buffer
				code := doHookClaim("query", t.TempDir(), hookClaimOptions{
					Assignee:           "worker-1",
					IdentityCandidates: []string{"worker-1"},
					RouteTargets:       []string{"worker"},
					JSON:               true,
				}, ops, &stdout, &stderr)

				got := f.get(step.ID)
				if tc.kept {
					if age := clock.Sub(invokedAt); age <= window+hookClaimMutationTimeout {
						t.Fatalf("invocation age after the re-check = %s, want it carried past window + reserve", age)
					}
					if code != 0 || !strings.Contains(stdout.String(), step.ID) || strings.Contains(stderr.String(), "claim window") {
						t.Fatalf("claim = %d, stdout=%q, want the claim that landed inside window + reserve delivered; stderr=%s", code, stdout.String(), stderr.String())
					}
					if got.Status != "in_progress" || got.Assignee != "worker-1" {
						t.Fatalf("step = status %q assignee %q, want the kept claim in_progress worker-1", got.Status, got.Assignee)
					}
					return
				}
				if code != 1 || !strings.Contains(stderr.String(), "claim window") {
					t.Fatalf("claim = %d, stderr=%s, want the straddle unwind", code, stderr.String())
				}
				if got.Status != "open" || got.Assignee != "" {
					t.Fatalf("step = status %q assignee %q, want the straddling claim released", got.Status, got.Assignee)
				}
			})
		}
	}
}

// ctxBoundWorkflowStore stands in for a bd store whose child processes are
// bound to the context the store was built with, on a host so loaded that the
// first read runs out that whole context before it answers. Every read it
// finishes is reported through onRead.
type ctxBoundWorkflowStore struct {
	beads.Store
	ctx     context.Context
	blocked *bool
	onRead  func()
}

func (s ctxBoundWorkflowStore) Get(id string) (beads.Bead, error) {
	if !*s.blocked {
		*s.blocked = true
		<-s.ctx.Done()
	}
	s.onRead()
	return s.Store.Get(id)
}

// hookClaimBudgetEntry is what a claim write saw of its context on entry.
type hookClaimBudgetEntry struct {
	id           string
	err          error
	hasDeadline  bool
	budgetOpened time.Time // deadline - hookClaimMutationTimeout
	lastGateRead time.Time // the latest stop-gate read finished before entry
}

func recordHookClaimBudget(ctx context.Context, id string, lastGateRead time.Time) hookClaimBudgetEntry {
	entry := hookClaimBudgetEntry{id: id, err: ctx.Err(), lastGateRead: lastGateRead}
	if deadline, ok := ctx.Deadline(); ok {
		entry.hasDeadline = true
		entry.budgetOpened = deadline.Add(-hookClaimMutationTimeout)
	}
	return entry
}

// wantFullBudget fails unless the write entered with a live context whose whole
// hookClaimMutationTimeout budget opened after the last stop-gate read.
func (e hookClaimBudgetEntry) wantFullBudget(t *testing.T, what string) {
	t.Helper()
	if e.err != nil || !e.hasDeadline {
		t.Fatalf("%s for %s entered with ctx err=%v deadline=%t; want a live, bounded budget", what, e.id, e.err, e.hasDeadline)
	}
	if e.budgetOpened.Before(e.lastGateRead) {
		t.Fatalf("%s for %s: its budget opened %s before the last stop-gate read finished; the gate reads spent it",
			what, e.id, e.lastGateRead.Sub(e.budgetOpened))
	}
}

func decodeHookClaimLines(t *testing.T, stdout string) []hookClaimJSONResult {
	t.Helper()
	var results []hookClaimJSONResult
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var result hookClaimJSONResult
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode claim result %q: %v", line, err)
		}
		results = append(results, result)
	}
	return results
}

// TestHookClaimStopGateReadsLeaveTheCASItsFullBudget pins that a candidate which
// passes the start fence gets the full mutation budget for its claim CAS,
// whatever the workflow stop gate spent on ancestry reads, for it or for the
// candidates ahead of it. On a slow store the gate's reads used to run on the
// claim tier's one shared budget, so the CAS failed with `timed out after 0s
// (caller deadline)`, the routed tier stopped with live work untried, or the
// ready tier exited "claim deadline exhausted" (gastownhall/gascity#9178).
func TestHookClaimStopGateReadsLeaveTheCASItsFullBudget(t *testing.T) {
	oldTimeout := hookClaimMutationTimeout
	hookClaimMutationTimeout = 200 * time.Millisecond
	t.Cleanup(func() { hookClaimMutationTimeout = oldTimeout })

	for _, tier := range []struct {
		name     string
		assignee string
	}{
		{name: "routed"},
		{name: "ready assignment", assignee: "worker-1"},
	} {
		for _, tc := range []struct {
			name     string
			stranded bool // a step under a failed root is served ahead of the live one
			reclaim  bool // the live step holds a stale lease the opt-in reclaim frees
		}{
			{name: "single candidate"},
			{name: "behind a stranded step", stranded: true},
			{name: "stale lease behind a stranded step", stranded: true, reclaim: true},
		} {
			if tc.reclaim && tier.assignee != "" {
				continue // the stale-lease reclaim is a routed-tier lane
			}
			t.Run(tier.name+"/"+tc.name, func(t *testing.T) {
				f := newHookWorkflowStopFixture(t)
				var stranded beads.Bead
				if tc.stranded {
					failed := f.root("do-work", "")
					stranded = f.step("implement", failed.ID, nil)
					f.closeAs(failed.ID, "fail", nil)
				}
				live := f.root("other run", "")
				next := f.step("next", live.ID, nil)
				assign := func(id, assignee string) {
					if err := f.store.Update(id, beads.UpdateOpts{Assignee: &assignee}); err != nil {
						t.Fatal(err)
					}
				}
				if tier.assignee != "" {
					assign(next.ID, tier.assignee)
					if tc.stranded {
						assign(stranded.ID, tier.assignee)
					}
				}
				if tc.reclaim {
					assign(next.ID, "dead-seat")
				}
				f.served = []string{next.ID}
				if tc.stranded {
					f.served = []string{stranded.ID, next.ID}
				}

				var lastGateRead time.Time
				var casEntries, reclaimEntries []hookClaimBudgetEntry
				ops := f.ops()
				ops.WorkflowStore = func(ctx context.Context, _ string, _ []string, _ string, _ string) beads.Store {
					if _, ok := ctx.Deadline(); !ok {
						t.Errorf("stop gate store built on an unbounded context")
						return f.store
					}
					blocked := false
					return ctxBoundWorkflowStore{Store: f.store, ctx: ctx, blocked: &blocked, onRead: func() { lastGateRead = time.Now() }}
				}
				baseClaim := ops.Claim
				ops.Claim = func(ctx context.Context, dir string, env []string, id, assignee string) (beads.Bead, bool, error) {
					entry := recordHookClaimBudget(ctx, id, lastGateRead)
					casEntries = append(casEntries, entry)
					if entry.err != nil {
						return beads.Bead{}, false, entry.err // bd fails a CAS on a spent deadline
					}
					return baseClaim(ctx, dir, env, id, assignee)
				}
				ops.ReclaimStale = func(ctx context.Context, _ string, _ []string, id string) (bool, string, error) {
					entry := recordHookClaimBudget(ctx, id, lastGateRead)
					reclaimEntries = append(reclaimEntries, entry)
					if entry.err != nil {
						return false, "", entry.err
					}
					previous := f.get(id).Assignee
					assign(id, "")
					return true, previous, nil
				}
				var reclaimedFrom []string
				ops.EmitHookClaimReclaimedStale = func(_, previousOwner, _ string) { reclaimedFrom = append(reclaimedFrom, previousOwner) }
				ops.EmitClaimFailed = func(string, hookClaimOptions, error) {}

				var stdout, stderr bytes.Buffer
				code := doHookClaim("query", t.TempDir(), hookClaimOptions{
					Assignee:               "worker-1",
					IdentityCandidates:     []string{"worker-1"},
					RouteTargets:           []string{"worker"},
					AutoReclaimStaleClaims: tc.reclaim,
					DrainAck:               true,
					JSON:                   true,
				}, ops, &stdout, &stderr)

				if lastGateRead.IsZero() {
					t.Fatalf("the stop gate made no read; the test means nothing")
				}
				var handed string
				for _, result := range decodeHookClaimLines(t, stdout.String()) {
					if result.Action == "work" {
						handed = result.BeadID
					}
				}
				if code != 0 || handed != next.ID {
					t.Fatalf("doHookClaim = %d handing out %q, want 0 handing out the live step %s; stdout=%s stderr=%s",
						code, handed, next.ID, stdout.String(), stderr.String())
				}
				if tc.stranded {
					f.wantNeverClaimed(stranded.ID)
					f.wantClosed(stranded.ID, "skipped")
				}
				if len(casEntries) != 1 || casEntries[0].id != next.ID {
					t.Fatalf("claim CAS entries = %+v, want exactly one, for %s", casEntries, next.ID)
				}
				casEntries[0].wantFullBudget(t, "claim CAS")
				if tc.reclaim {
					if len(reclaimEntries) != 1 {
						t.Fatalf("reclaim entries = %+v, want exactly one, for %s", reclaimEntries, next.ID)
					}
					reclaimEntries[0].wantFullBudget(t, "stale reclaim")
					if len(reclaimedFrom) != 1 || reclaimedFrom[0] != "dead-seat" {
						t.Fatalf("reclaimed_stale events = %v, want one from dead-seat", reclaimedFrom)
					}
				}
			})
		}
	}
}

// TestHookClaimFencesTheCASStartAfterTheStopGate pins F-B across the stop
// gate: the window fences when a claim may START, and the CAS no longer starts
// on a budget the gate's reads already shrank, so a gate that runs past the
// window must not let the CAS start after it. Without the fence the claim
// would land inside window + reserve and be kept.
func TestHookClaimFencesTheCASStartAfterTheStopGate(t *testing.T) {
	const window = time.Minute
	for _, tier := range []struct {
		name     string
		assignee string
	}{
		{name: "routed"},
		{name: "ready assignment", assignee: "worker-1"},
	} {
		t.Run(tier.name, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			live := f.root("other run", "")
			next := f.step("next", live.ID, nil)
			if tier.assignee != "" {
				assignee := tier.assignee
				if err := f.store.Update(next.ID, beads.UpdateOpts{Assignee: &assignee}); err != nil {
					t.Fatal(err)
				}
			}
			f.served = []string{next.ID}

			invokedAt := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
			clock := invokedAt
			ops := f.ops()
			ops.Now = func() time.Time { return clock }
			ops.InvokedAt = invokedAt
			ops.ClaimWindow = window
			ops.WorkflowStore = func(context.Context, string, []string, string, string) beads.Store {
				// The gate's read is what carries the invocation past the window.
				return slowWorkflowStore{Store: f.store, charge: func() { clock = invokedAt.Add(window + time.Second) }}
			}
			var expired []hookClaimWindowExpiry
			ops.EmitClaimWindowExpired = func(e hookClaimWindowExpiry) { expired = append(expired, e) }

			var stdout, stderr bytes.Buffer
			code := doHookClaim("query", t.TempDir(), hookClaimOptions{
				Assignee:           "worker-1",
				IdentityCandidates: []string{"worker-1"},
				RouteTargets:       []string{"worker"},
				DrainAck:           true,
				JSON:               true,
			}, ops, &stdout, &stderr)

			if code != 1 || !strings.Contains(stderr.String(), "claim window is spent") {
				t.Fatalf("doHookClaim = %d, want 1 with the spent-window refusal; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			f.wantNeverClaimed(next.ID)
			if len(expired) != 1 || expired[0].BeadID != next.ID {
				t.Fatalf("claim_window_expired = %+v, want exactly one for %s", expired, next.ID)
			}
			for _, result := range decodeHookClaimLines(t, stdout.String()) {
				if result.Action == "drain" || result.Action == "work" {
					t.Fatalf("stdout carries a %s line %+v; a spent window writes no drain and hands nothing out", result.Action, result)
				}
			}
			if got := f.get(next.ID); got.Status != "open" || got.Assignee != tier.assignee {
				t.Fatalf("%s = status %q assignee %q, want it left open as it was (assignee %q)", next.ID, got.Status, got.Assignee, tier.assignee)
			}
		})
	}
}

// TestHookClaimStopsAfterACASSpendsItsWholeBudget pins the hung-store bound
// the per-write budget must keep: a routed CAS that runs out its own whole
// budget means the store is hung, so the hook stops there rather than burn a
// fresh full budget on every remaining candidate, and drains claims_errored.
// A CAS that fails fast still moves on to the next candidate.
func TestHookClaimStopsAfterACASSpendsItsWholeBudget(t *testing.T) {
	oldTimeout := hookClaimMutationTimeout
	hookClaimMutationTimeout = 100 * time.Millisecond
	t.Cleanup(func() { hookClaimMutationTimeout = oldTimeout })

	for _, tc := range []struct {
		name     string
		hung     bool
		wantWork bool
	}{
		{name: "hung store", hung: true},
		{name: "fast failure", wantWork: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			first := f.create(beads.Bead{Title: "first", Type: "task", Metadata: map[string]string{"gc.routed_to": "worker"}})
			second := f.create(beads.Bead{Title: "second", Type: "task", Metadata: map[string]string{"gc.routed_to": "worker"}})
			f.served = []string{first.ID, second.ID}

			var attempts []string
			ops := f.ops()
			baseClaim := ops.Claim
			ops.Claim = func(ctx context.Context, dir string, env []string, id, assignee string) (beads.Bead, bool, error) {
				attempts = append(attempts, id)
				if id != first.ID {
					return baseClaim(ctx, dir, env, id, assignee)
				}
				if tc.hung {
					if _, ok := ctx.Deadline(); !ok {
						t.Fatalf("claim CAS for %s ran on an unbounded context", id)
					}
					<-ctx.Done()
					return beads.Bead{}, false, ctx.Err()
				}
				return beads.Bead{}, false, errors.New("bd: transient write failure")
			}
			var failed []string
			ops.EmitClaimFailed = func(id string, _ hookClaimOptions, _ error) { failed = append(failed, id) }

			var stdout, stderr bytes.Buffer
			code := doHookClaim("query", t.TempDir(), hookClaimOptions{
				Assignee:           "worker-1",
				IdentityCandidates: []string{"worker-1"},
				RouteTargets:       []string{"worker"},
				DrainAck:           true,
				JSON:               true,
			}, ops, &stdout, &stderr)

			if code != 0 {
				t.Fatalf("doHookClaim = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			if len(failed) != 1 || failed[0] != first.ID {
				t.Fatalf("bead.claim_failed = %v, want exactly one for %s", failed, first.ID)
			}
			results := decodeHookClaimLines(t, stdout.String())
			if len(results) != 1 {
				t.Fatalf("stdout = %s, want one result line", stdout.String())
			}
			if tc.wantWork {
				if len(attempts) != 2 || results[0].Action != "work" || results[0].BeadID != second.ID {
					t.Fatalf("attempts = %v, result = %+v; want the fast failure to move on and claim %s", attempts, results[0], second.ID)
				}
				return
			}
			if len(attempts) != 1 {
				t.Fatalf("claim CAS attempts = %v, want only %s once its CAS ran out its whole budget", attempts, first.ID)
			}
			if results[0].Action != "drain" || results[0].Reason != hookClaimReasonClaimsErrored {
				t.Fatalf("result = %+v, want a claims_errored drain", results[0])
			}
		})
	}
}
