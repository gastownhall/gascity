package main

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// graphStep is step with the gc.step_id every compiled graph.v2 step carries
// (extra may override it), so the halt gate takes its production path: the
// teardown check of a step behind a failed predecessor reads the workflow's
// subtree instead of returning early for a bead with no step id.
func (f *hookWorkflowStopFixture) graphStep(title, rootID string, extra map[string]string) beads.Bead {
	meta := map[string]string{"gc.step_id": title}
	maps.Copy(meta, extra)
	return f.step(title, rootID, meta)
}

// needs records that step needs predecessor (a blocks edge).
func (f *hookWorkflowStopFixture) needs(step, predecessor string) {
	f.t.Helper()
	if err := f.store.DepAdd(step, predecessor, "blocks"); err != nil {
		f.t.Fatalf("dep %s -> %s: %v", step, predecessor, err)
	}
}

// assign puts id in the given status, held by assignee.
func (f *hookWorkflowStopFixture) assign(id, status, assignee string) {
	f.t.Helper()
	if err := f.store.Update(id, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		f.t.Fatalf("assign %s: %v", id, err)
	}
}

// wantHalted asserts id was closed with the predecessor_failed verdict naming
// predecessor.
func (f *hookWorkflowStopFixture) wantHalted(id, predecessor string) {
	f.t.Helper()
	got := f.get(id)
	want := map[string]string{
		"gc.outcome":         "fail",
		"gc.failure_class":   "hard",
		"gc.failure_reason":  "predecessor_failed",
		"gc.failure_subject": predecessor,
	}
	if got.Status != "closed" {
		f.t.Fatalf("%s status = %q, want closed: it needs %s, which failed", id, got.Status, predecessor)
	}
	for key, value := range want {
		if got.Metadata[key] != value {
			f.t.Fatalf("%s %s = %q, want %q (metadata %v)", id, key, got.Metadata[key], value, got.Metadata)
		}
	}
	if !strings.Contains(got.CloseReason, predecessor) {
		f.t.Fatalf("%s close_reason = %q, want it to name %s", id, got.CloseReason, predecessor)
	}
}

// claimTiers are the three ways a ready candidate reaches the stop gate: the
// fresh-claim tier, the ready-assignment tier, and adoption of work the
// session already holds.
var claimTiers = []struct {
	name     string
	status   string
	assignee string
}{
	{name: "routed", status: "open"},
	{name: "ready assignment", status: "open", assignee: "worker-1"},
	{name: "existing assignment", status: "in_progress", assignee: "worker-1"},
}

// TestHookClaimHaltsStepBehindFailedPredecessor is #6246 at the claim: under
// [workflows] fail_halts, a step whose direct needs predecessor closed
// gc.outcome=fail is closed with the drain's predecessor_failed verdict before
// any claim CAS, is not handed out, and the claim moves on to the next
// candidate.
func TestHookClaimHaltsStepBehindFailedPredecessor(t *testing.T) {
	for _, tier := range claimTiers {
		t.Run(tier.name, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			f.failHalts = true
			root := f.root("do-work", "")
			review := f.graphStep("self-review", root.ID, nil)
			push := f.graphStep("commit-and-push", root.ID, nil)
			f.needs(push.ID, review.ID)
			if tier.status != "open" || tier.assignee != "" {
				f.assign(push.ID, tier.status, tier.assignee)
			}
			f.closeAs(review.ID, "fail", map[string]string{"gc.failure_reason": "review_rejected", "gc.failure_class": "hard"})
			next := f.graphStep("next", root.ID, nil)
			f.served = []string{push.ID, next.ID}

			got, stderr := f.run()

			if got != next.ID {
				t.Fatalf("handed out %q, want the next candidate %s; stderr=%s", got, next.ID, stderr)
			}
			f.wantNeverClaimed(push.ID)
			f.wantHalted(push.ID, review.ID)
			if !strings.Contains(stderr, push.ID) || !strings.Contains(stderr, review.ID) {
				t.Fatalf("stderr = %q, want it to report %s halted behind %s", stderr, push.ID, review.ID)
			}
			if root := f.get(root.ID); root.Status == "closed" {
				t.Fatalf("workflow root closed by the claim gate; settling it is workflow-finalize's job")
			}
		})
	}
}

// TestHookClaimHaltsStepWhosePredecessorFailsUnderTheClaim covers the post-CAS
// re-check: the predecessor fails while the claim CAS is in flight. The claim
// just won is not handed out; the step is closed halted.
func TestHookClaimHaltsStepWhosePredecessorFailsUnderTheClaim(t *testing.T) {
	for _, tier := range claimTiers[:2] {
		t.Run(tier.name, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			f.failHalts = true
			root := f.root("do-work", "")
			review := f.graphStep("self-review", root.ID, nil)
			push := f.graphStep("commit-and-push", root.ID, nil)
			f.needs(push.ID, review.ID)
			if tier.assignee != "" {
				f.assign(push.ID, tier.status, tier.assignee)
			}
			f.served = []string{push.ID}
			f.afterClaim = func(id string) {
				if id == push.ID {
					f.closeAs(review.ID, "fail", nil)
				}
			}

			got, stderr := f.run()

			if got != "" {
				t.Fatalf("handed out %q, want nothing once the needed step failed under the claim; stderr=%s", got, stderr)
			}
			f.wantHalted(push.ID, review.ID)
		})
	}
}

// haltDepReadFailingStore fails every dependency read the halt check makes, while
// the root-stop check's Gets still succeed.
type haltDepReadFailingStore struct {
	beads.Store
}

func (haltDepReadFailingStore) DepList(string, string) ([]beads.Dep, error) {
	return nil, errors.New("dolt: connection refused")
}

// TestHookClaimFailHaltsReadErrorFailsOpen: when the predecessor read fails the
// gate warns on stderr and the claim stands, as the root-stop check does on a
// failed ancestry read.
func TestHookClaimFailHaltsReadErrorFailsOpen(t *testing.T) {
	f := newHookWorkflowStopFixture(t)
	f.failHalts = true
	f.workflowStore = func(s beads.Store) beads.Store { return haltDepReadFailingStore{Store: s} }
	root := f.root("do-work", "")
	review := f.graphStep("self-review", root.ID, nil)
	push := f.graphStep("commit-and-push", root.ID, nil)
	f.needs(push.ID, review.ID)
	f.closeAs(review.ID, "fail", nil)
	f.served = []string{push.ID}

	got, stderr := f.run()

	if got != push.ID {
		t.Fatalf("handed out %q, want %s: a failed predecessor read fails open; stderr=%s", got, push.ID, stderr)
	}
	if !strings.Contains(stderr, "failed-predecessor check unavailable for "+push.ID) {
		t.Fatalf("stderr = %q, want a warning that the check was unavailable", stderr)
	}
	if b := f.get(push.ID); b.Status != "in_progress" || b.Assignee != "worker-1" {
		t.Fatalf("step = status %q assignee %q, want the claim to stand", b.Status, b.Assignee)
	}
}

// subtreeListingCountingStore counts the root-wide member listings the halt
// gate makes: molecule.ListSubtree lists a workflow's members by metadata.
type subtreeListingCountingStore struct {
	beads.Store
	listings *int
}

func (s subtreeListingCountingStore) ListByMetadata(filters map[string]string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	*s.listings++
	return s.Store.ListByMetadata(filters, limit, opts...)
}

// TestHookClaimFailHaltsReadsSubtreeOnlyBehindFailedPredecessor: the halt gate
// runs on every graph.v2 claim, so it asks the cheap question first. A step
// whose predecessor passed costs the gate its dependency reads only; the
// teardown check's root-wide subtree read runs only for a step with a failed
// predecessor to halt behind.
func TestHookClaimFailHaltsReadsSubtreeOnlyBehindFailedPredecessor(t *testing.T) {
	for _, tc := range []struct {
		name         string
		outcome      string
		wantServed   bool
		wantListings bool
	}{
		{name: "passed predecessor", outcome: "pass", wantServed: true, wantListings: false},
		{name: "failed predecessor", outcome: "fail", wantServed: false, wantListings: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			f.failHalts = true
			listings := 0
			f.workflowStore = func(s beads.Store) beads.Store {
				return subtreeListingCountingStore{Store: s, listings: &listings}
			}
			root := f.root("do-work", "")
			a := f.graphStep("a", root.ID, nil)
			b := f.graphStep("b", root.ID, nil)
			f.needs(b.ID, a.ID)
			f.closeAs(a.ID, tc.outcome, nil)
			f.served = []string{b.ID}

			got, stderr := f.run()

			if served := got == b.ID; served != tc.wantServed {
				t.Fatalf("handed out %q, want served=%t behind a %s predecessor; stderr=%s", got, tc.wantServed, tc.outcome, stderr)
			}
			if !tc.wantServed {
				f.wantHalted(b.ID, a.ID)
			}
			if gotListings := listings > 0; gotListings != tc.wantListings {
				t.Fatalf("subtree member listings = %d behind a %s predecessor, want listings=%t", listings, tc.outcome, tc.wantListings)
			}
		})
	}
}

// TestHookClaimHaltCascades: a halted step is itself a failed predecessor, so
// in a chain A -> B -> C with A failed, B halts naming A and, at a later claim,
// C halts naming B.
func TestHookClaimHaltCascades(t *testing.T) {
	f := newHookWorkflowStopFixture(t)
	f.failHalts = true
	root := f.root("do-work", "")
	a := f.graphStep("a", root.ID, nil)
	b := f.graphStep("b", root.ID, nil)
	c := f.graphStep("c", root.ID, nil)
	f.needs(b.ID, a.ID)
	f.needs(c.ID, b.ID)
	f.closeAs(a.ID, "fail", nil)

	f.served = []string{b.ID}
	if got, stderr := f.run(); got != "" {
		t.Fatalf("first claim handed out %q, want nothing; stderr=%s", got, stderr)
	}
	f.wantHalted(b.ID, a.ID)
	if got := f.get(c.ID); got.Status != "open" {
		t.Fatalf("c status = %q after the first claim, want open: halting walks one ready bead at a time", got.Status)
	}

	f.served = []string{c.ID}
	if got, stderr := f.run(); got != "" {
		t.Fatalf("second claim handed out %q, want nothing; stderr=%s", got, stderr)
	}
	f.wantHalted(c.ID, b.ID)
	f.wantNeverClaimed(b.ID)
	f.wantNeverClaimed(c.ID)
}

// TestHookClaimServesStepBehindNonFailedPredecessor: a predecessor that closed
// pass, skipped or canceled releases its dependent as at base.
func TestHookClaimServesStepBehindNonFailedPredecessor(t *testing.T) {
	for _, outcome := range []string{"pass", "skipped", "canceled"} {
		t.Run(outcome, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			f.failHalts = true
			root := f.root("do-work", "")
			a := f.graphStep("a", root.ID, nil)
			b := f.graphStep("b", root.ID, nil)
			f.needs(b.ID, a.ID)
			f.closeAs(a.ID, outcome, nil)
			f.served = []string{b.ID}

			got, stderr := f.run()

			if got != b.ID {
				t.Fatalf("handed out %q, want %s behind a %s predecessor; stderr=%s", got, b.ID, outcome, stderr)
			}
			if claimed := f.get(b.ID); claimed.Status != "in_progress" || claimed.Assignee != "worker-1" {
				t.Fatalf("b = status %q assignee %q, want in_progress worker-1", claimed.Status, claimed.Assignee)
			}
		})
	}
}

// TestHookClaimServesTeardownBehindFailedPredecessor: the teardown tail is
// exempt from fail_halts as it is from the root-stop check. It releases the
// workflow's resources after a failure by contract, so a failed step it needs
// must not halt it. An attempt linked to the teardown step only by gc.step_id
// is exempt too.
func TestHookClaimServesTeardownBehindFailedPredecessor(t *testing.T) {
	for _, tc := range []struct {
		name string
		meta map[string]string
	}{
		{name: "teardown step", meta: map[string]string{"gc.scope_role": "teardown", "gc.step_id": "cleanup"}},
		{name: "teardown attempt", meta: map[string]string{"gc.step_id": "cleanup", "gc.attempt": "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHookWorkflowStopFixture(t)
			f.failHalts = true
			root := f.root("do-work", "")
			work := f.graphStep("work", root.ID, nil)
			f.graphStep("cleanup", root.ID, map[string]string{"gc.scope_role": "teardown", "gc.step_id": "cleanup", "gc.routed_to": "nobody"})
			teardown := f.graphStep("cleanup run", root.ID, tc.meta)
			f.needs(teardown.ID, work.ID)
			f.closeAs(work.ID, "fail", map[string]string{"gc.failure_class": "hard"})
			f.served = []string{teardown.ID}

			got, stderr := f.run()

			if got != teardown.ID {
				t.Fatalf("handed out %q, want teardown %s; stderr=%s", got, teardown.ID, stderr)
			}
			if outcome := f.get(teardown.ID).Metadata["gc.outcome"]; outcome != "" {
				t.Fatalf("teardown %s gc.outcome = %q, want it unset: teardown is exempt from fail_halts", teardown.ID, outcome)
			}
		})
	}
}

// TestHookClaimHaltsStepAfterAbortedScope: a scope aborted over a halted
// member closes its body fail, and a step that needs the body is halted
// naming it.
func TestHookClaimHaltsStepAfterAbortedScope(t *testing.T) {
	f := newHookWorkflowStopFixture(t)
	f.failHalts = true
	root := f.root("do-work", "")
	body := f.graphStep("body", root.ID, map[string]string{"gc.kind": "scope", "gc.scope_role": "body", "gc.step_ref": "demo.body"})
	after := f.graphStep("after", root.ID, nil)
	f.needs(after.ID, body.ID)
	f.closeAs(body.ID, "fail", map[string]string{"gc.failure_class": "hard", "gc.failure_reason": "predecessor_failed"})
	f.served = []string{after.ID}

	got, stderr := f.run()

	if got != "" {
		t.Fatalf("handed out %q, want nothing: the scope it needs aborted; stderr=%s", got, stderr)
	}
	f.wantHalted(after.ID, body.ID)
}

// TestHookClaimServesStepBehindFailedPredecessorWhenFailHaltsOff: with
// [workflows] fail_halts absent the claim is unchanged, so a step whose
// needed step failed, or whose needed scope aborted, is served as at base.
func TestHookClaimServesStepBehindFailedPredecessorWhenFailHaltsOff(t *testing.T) {
	for _, tier := range claimTiers {
		for _, kind := range []string{"step", "scope body"} {
			t.Run(tier.name+"/"+kind, func(t *testing.T) {
				f := newHookWorkflowStopFixture(t)
				root := f.root("do-work", "")
				var needed beads.Bead
				if kind == "step" {
					needed = f.graphStep("self-review", root.ID, nil)
				} else {
					needed = f.graphStep("body", root.ID, map[string]string{"gc.kind": "scope", "gc.scope_role": "body", "gc.step_ref": "demo.body"})
				}
				push := f.graphStep("commit-and-push", root.ID, nil)
				f.needs(push.ID, needed.ID)
				if tier.status != "open" || tier.assignee != "" {
					f.assign(push.ID, tier.status, tier.assignee)
				}
				f.closeAs(needed.ID, "fail", map[string]string{"gc.failure_class": "hard"})
				f.served = []string{push.ID}

				got, stderr := f.run()

				if got != push.ID {
					t.Fatalf("handed out %q, want %s served as at base with fail_halts off; stderr=%s", got, push.ID, stderr)
				}
				if outcome := f.get(push.ID).Metadata["gc.outcome"]; outcome != "" {
					t.Fatalf("%s gc.outcome = %q, want unset with fail_halts off", push.ID, outcome)
				}
			})
		}
	}
}
