package sling

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// requireRetryKeepsOneRoot asserts a non-forced retry left exactly the first
// root live and either refused with a conflict naming it or reported it as an
// idempotent result.
func requireRetryKeepsOneRoot(t *testing.T, store beads.Store, firstRoot string, result SlingResult, err error) {
	t.Helper()
	if live := liveGraphV2Roots(t, store); len(live) != 1 || live[0].ID != firstRoot {
		t.Fatalf("live graph roots after retry = %+v, want only %s", live, firstRoot)
	}
	if err == nil {
		if result.WorkflowID != firstRoot {
			t.Fatalf("retry result WorkflowID = %q, want the existing root %s", result.WorkflowID, firstRoot)
		}
		return
	}
	var conflict *sourceworkflow.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("retry error = %v, want a ConflictError naming %s", err, firstRoot)
	}
	if len(conflict.WorkflowIDs) != 1 || conflict.WorkflowIDs[0] != firstRoot {
		t.Fatalf("conflict WorkflowIDs = %v, want [%s]", conflict.WorkflowIDs, firstRoot)
	}
}

// TestWorkflowAttachmentBatchDedupe pins #8707's dedupe half: a non-forced
// retry of the same formula against an input whose convoy-first root is still
// live never mints a second root, whether the input is one bead or a convoy.
func TestWorkflowAttachmentBatchDedupe(t *testing.T) {
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	t.Run("single bead", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		opts := SlingOpts{Target: a, BeadOrFormula: source.ID, OnFormula: "graph-work"}
		first, err := DoSling(opts, deps, deps.Store)
		if err != nil || first.WorkflowID == "" {
			t.Fatalf("first DoSling = %+v, %v; want a launched root", first, err)
		}
		retry, err := DoSling(opts, deps, deps.Store)
		requireRetryKeepsOneRoot(t, deps.Store, first.WorkflowID, retry, err)
	})

	t.Run("convoy batch", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
		if err != nil {
			t.Fatal(err)
		}
		child, err := deps.Store.Create(beads.Bead{Title: "child", Type: "task"})
		if err != nil {
			t.Fatal(err)
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, convoy.ID, child.ID); err != nil {
			t.Fatal(err)
		}
		opts := SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}
		first, err := DoSlingBatch(opts, deps, deps.Store)
		if err != nil || first.WorkflowID == "" {
			t.Fatalf("first DoSlingBatch = %+v, %v; want a launched root", first, err)
		}
		retry, err := DoSlingBatch(opts, deps, deps.Store)
		requireRetryKeepsOneRoot(t, deps.Store, first.WorkflowID, retry, err)

		// An independent input of the same formula still launches.
		other, err := deps.Store.Create(beads.Bead{Title: "independent", Type: "task", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		launched, err := DoSling(SlingOpts{Target: a, BeadOrFormula: other.ID, OnFormula: "graph-work"}, deps, deps.Store)
		if err != nil || launched.WorkflowID == "" || launched.WorkflowID == first.WorkflowID {
			t.Fatalf("independent DoSling = %+v, %v; want its own root", launched, err)
		}
	})

	t.Run("batch child with a convoy-first root", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		child, err := deps.Store.Create(beads.Bead{Title: "child", Type: "task", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		synthetic, err := deps.Store.Create(beads.Bead{Title: "input", Type: "convoy", Metadata: map[string]string{"gc.synthetic": "true"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, synthetic.ID, child.ID); err != nil {
			t.Fatal(err)
		}
		opts := SlingOpts{Target: a, BeadOrFormula: child.ID, OnFormula: "graph-work"}
		existing := trackedGraphV2Root(t, deps.Store, synthetic.ID, opts.OnFormula, "open")
		retry, err := attachBatchFormula(context.Background(), opts, deps, child, a, "graph-work", "formula", "batch-on", true)
		requireRetryKeepsOneRoot(t, deps.Store, existing.ID, retry, err)
	})
}

// launchConvoyFirst launches graph-work on a fresh bead and returns the bead,
// the root and the root's synthetic input convoy.
func launchConvoyFirst(t *testing.T, deps SlingDeps) (beads.Bead, beads.Bead, string) {
	t.Helper()
	source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := DoSling(SlingOpts{Target: config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, BeadOrFormula: source.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil || first.WorkflowID == "" {
		t.Fatalf("first DoSling = %+v, %v; want a launched root", first, err)
	}
	root, err := deps.Store.Get(first.WorkflowID)
	if err != nil {
		t.Fatal(err)
	}
	convoyID := root.Metadata["gc.input_convoy_id"]
	if convoyID == "" {
		t.Fatalf("root %s has no input convoy; want a convoy-first launch", root.ID)
	}
	return source, root, convoyID
}

// forceRelaunch re-slings graph-work on source with --force.
func forceRelaunch(deps SlingDeps, source beads.Bead) (SlingResult, error) {
	return DoSling(SlingOpts{Target: config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, BeadOrFormula: source.ID, OnFormula: "graph-work", Force: true}, deps, deps.Store)
}

// firstStep returns a non-root member of root's subtree.
func firstStep(t *testing.T, store beads.Store, rootID string) beads.Bead {
	t.Helper()
	members, err := store.ListByMetadata(map[string]string{"gc.root_bead_id": rootID}, 0, beads.WithBothTiers)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.ID != rootID && m.Status == "open" {
			return m
		}
	}
	t.Fatalf("root %s has no open step; members=%+v", rootID, members)
	return beads.Bead{}
}

func requireStatus(t *testing.T, store beads.Store, id, want string) {
	t.Helper()
	got, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != want {
		t.Fatalf("%s status = %q, want %q", id, got.Status, want)
	}
}

// requireRetired asserts each id was closed as a superseded workflow member:
// skipped, with the subtree close reason.
func requireRetired(t *testing.T, store beads.Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		got, err := store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped || got.Metadata["close_reason"] != sourceworkflow.WorkflowSubtreeClosedReason {
			t.Fatalf("%s = %s outcome %q reason %q, want closed skipped with the subtree close reason", id, got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], got.Metadata["close_reason"])
		}
	}
}

// workflowMembers returns the members of rootID's workflow, the root aside, as
// store holds them now.
func workflowMembers(t *testing.T, store beads.Store, rootID string) []beads.Bead {
	t.Helper()
	members, err := store.ListByMetadata(map[string]string{"gc.root_bead_id": rootID}, 0, beads.WithBothTiers)
	if err != nil {
		t.Fatal(err)
	}
	var out []beads.Bead
	for _, m := range members {
		if m.ID != rootID {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		t.Fatalf("root %s has no members", rootID)
	}
	return out
}

// requireMembersAsBefore asserts each member in before, but skip, still has
// the status, assignee and outcome it had then: a refused replacement leaves
// no fence and no close behind.
func requireMembersAsBefore(t *testing.T, store beads.Store, before []beads.Bead, skip string) {
	t.Helper()
	for _, b := range before {
		if b.ID == skip {
			continue
		}
		got, err := store.Get(b.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != b.Status || got.Assignee != b.Assignee || got.Metadata[beadmeta.OutcomeMetadataKey] != b.Metadata[beadmeta.OutcomeMetadataKey] {
			t.Fatalf("%s = %s/%q outcome %q, want %s/%q outcome %q as before the replacement", b.ID, got.Status, got.Assignee, got.Metadata[beadmeta.OutcomeMetadataKey], b.Status, b.Assignee, b.Metadata[beadmeta.OutcomeMetadataKey])
		}
	}
}

// raceStore is a MemStore on which a worker races a forced replacement's
// fenced writes: race runs ahead of each conditional update (a member's fence
// and its release) as "update" and once one landed as "updated", ahead of each
// conditional close as "close", and once one landed as "closed". With atomic
// set it closes through the atomic CloseWithMetadataIfMatch, which
// closeAtRevision prefers, as the NativeDolt, SQLite and FileStore stores do;
// otherwise the replacement closes with CloseIfMatch and stamps the outcome
// after.
type raceStore struct {
	*beads.MemStore
	atomic bool
	race   func(op, id string) error
}

func (s *raceStore) runRace(op, id string) error {
	if s.race == nil {
		return nil
	}
	return s.race(op, id)
}

func (s *raceStore) UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error {
	if err := s.runRace("update", id); err != nil {
		return err
	}
	if err := s.MemStore.UpdateIfMatch(id, expectedRevision, opts); err != nil {
		return err
	}
	return s.runRace("updated", id)
}

func (s *raceStore) CloseIfMatch(id string, expectedRevision int64) error {
	if err := s.runRace("close", id); err != nil {
		return err
	}
	if err := s.MemStore.CloseIfMatch(id, expectedRevision); err != nil {
		return err
	}
	return s.runRace("closed", id)
}

// AtomicConditionalCloserHandle offers the atomic close when atomic is set.
func (s *raceStore) AtomicConditionalCloserHandle() (beads.AtomicConditionalCloser, bool) {
	if !s.atomic {
		return nil, false
	}
	return raceAtomicCloser{s}, true
}

// raceAtomicCloser is a raceStore's atomic close.
type raceAtomicCloser struct{ s *raceStore }

func (c raceAtomicCloser) CloseWithMetadataIfMatch(id string, expectedRevision int64, metadata map[string]string) (beads.Bead, error) {
	if err := c.s.runRace("close", id); err != nil {
		return beads.Bead{}, err
	}
	closed, err := beads.AtomicCloserOver(c.s.MemStore).CloseWithMetadataIfMatch(id, expectedRevision, metadata)
	if err != nil {
		return closed, err
	}
	return closed, c.s.runRace("closed", id)
}

// claim claims id for worker the way a worker's claim does, a compare-and-set
// on the assignee: it takes an open bead only while the bead is unassigned or
// already the worker's. It reports whether the claim landed.
func (s *raceStore) claim(id, worker string) (bool, error) {
	b, err := s.Get(id)
	if err != nil {
		return false, err
	}
	if b.Status != "open" || (b.Assignee != "" && b.Assignee != worker) {
		return false, nil
	}
	inProgress := "in_progress"
	return true, s.Update(id, beads.UpdateOpts{Status: &inProgress, Assignee: &worker})
}

// readyMembers returns the ready members of rootID's workflow, the root aside.
func (s *raceStore) readyMembers(rootID string) ([]string, error) {
	rows, err := s.Ready(beads.ReadyQuery{TierMode: beads.TierBoth})
	if err != nil {
		return nil, err
	}
	var ready []string
	for _, b := range rows {
		if b.ID != rootID && b.Metadata["gc.root_bead_id"] == rootID {
			ready = append(ready, b.ID)
		}
	}
	return ready, nil
}

// policyShapedStore mirrors, as far as capability discovery goes, cmd/gc's
// beadPolicyStore, which every production store sits behind: it embeds the
// beads.Store interface, so no optional capability of the store it wraps is
// promoted, and declares that store as its conditional-writes resolution
// target.
type policyShapedStore struct{ beads.Store }

func (s *policyShapedStore) ConditionalWritesResolveTarget() beads.Store { return s.Store }

// closeBranches names closeAtRevision's two branches, a raceStore's atomic
// setting.
var closeBranches = []struct {
	name   string
	atomic bool
}{
	{name: "close then stamp"},
	{name: "atomic close", atomic: true},
}

// TestWorkflowForceReplacement pins #8707's forced replacement: --force on a
// bead whose same-formula convoy-first root holds no step leaves exactly one
// live root, the replacement, and retires the superseded subtree and the
// synthetic input convoy its launch minted. It holds on each of the fenced
// close's branches, bare and behind the policy store every production store
// sits behind, whose embedded store hides the conditional writer the close
// needs from a plain capability lookup.
func TestWorkflowForceReplacement(t *testing.T) {
	for _, branch := range closeBranches {
		for _, policy := range []bool{false, true} {
			name := branch.name
			if policy {
				name += " behind the policy store"
			}
			t.Run(name, func(t *testing.T) {
				raw := &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}
				var store beads.Store = raw
				if policy {
					store = &policyShapedStore{Store: raw}
				}
				deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), store)
				source, old, oldConvoy := launchConvoyFirst(t, deps)
				members := workflowMembers(t, raw, old.ID)

				replaced, err := forceRelaunch(deps, source)
				if err != nil || replaced.WorkflowID == "" || replaced.WorkflowID == old.ID {
					t.Fatalf("forced DoSling = %+v, %v; want a new root", replaced, err)
				}
				if live := liveGraphV2Roots(t, raw); len(live) != 1 || live[0].ID != replaced.WorkflowID {
					t.Fatalf("live graph roots = %+v, want only the replacement %s", live, replaced.WorkflowID)
				}
				requireRetired(t, raw, old.ID)
				for _, m := range members {
					requireRetired(t, raw, m.ID)
					got, err := raw.Get(m.ID)
					if err != nil {
						t.Fatal(err)
					}
					if fence := workflowReplacementFence(old.ID); got.Assignee != fence {
						t.Fatalf("retired %s assignee = %q, want the replacement fence %q", m.ID, got.Assignee, fence)
					}
				}
				requireStatus(t, raw, oldConvoy, "closed")
			})
		}
	}
}

// graphV2Roots returns every graph.v2 workflow root store holds, closed ones
// included.
func graphV2Roots(t *testing.T, store beads.Store) []beads.Bead {
	t.Helper()
	roots, err := store.ListByMetadata(map[string]string{"gc.formula_contract": "graph.v2"}, 0, beads.WithBothTiers, beads.IncludeClosed)
	if err != nil {
		t.Fatalf("ListByMetadata: %v", err)
	}
	var out []beads.Bead
	for _, root := range roots {
		if sourceworkflow.IsWorkflowRoot(root) {
			out = append(out, root)
		}
	}
	return out
}

// subtreeReadFailStore fails every read of rootID's subtree.
type subtreeReadFailStore struct {
	beads.Store
	rootID string
}

func (s subtreeReadFailStore) ListByMetadata(filters map[string]string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	if filters["gc.root_bead_id"] == s.rootID {
		return nil, errors.New("subtree read refused")
	}
	return s.Store.ListByMetadata(filters, limit, opts...)
}

// closeRaceWrite returns a race that, at the first conditional close of step,
// writes step in_progress for worker with a plain update, the way only a
// write that bypasses the claim's compare-and-set can take a fenced step: it
// lands after the replacement's last read of the step, between that read and
// its close.
func closeRaceWrite(store *raceStore, step, worker string, raced *bool) func(op, id string) error {
	return func(op, id string) error {
		if op != "close" || id != step || *raced {
			return nil
		}
		*raced = true
		inProgress := "in_progress"
		return store.Update(step, beads.UpdateOpts{Status: &inProgress, Assignee: &worker})
	}
}

// TestWorkflowForceClaimInterleaving pins #8707's exclusion: --force never
// closes a held step nor leaves a second live root, whether the step was held
// before the relaunch, claimed as the replacement fences it, or written over
// its fence as the replacement closes it. The superseded root is retired
// before the replacement is minted, so a refusal mints nothing. A refusal reopens what it closed before it releases the fences
// it set, so no step is ready to claim while its blocker is still closed. A
// worker polling for the steps each close unblocks claims none of them, so the
// replacement goes through. An unreadable superseded subtree, or a store that
// cannot fence the close, refuses the replacement with an error.
func TestWorkflowForceClaimInterleaving(t *testing.T) {
	requireRefusedKeepingOld := func(t *testing.T, store beads.Store, oldID string, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("forced DoSling error = nil, want the replacement refused")
		}
		if live := liveGraphV2Roots(t, store); len(live) != 1 || live[0].ID != oldID {
			t.Fatalf("live graph roots = %+v, want only the original %s", live, oldID)
		}
	}
	requireHeldBy := func(t *testing.T, store beads.Store, err error, source, old beads.Bead, step, worker string) {
		t.Helper()
		var held *WorkflowReplacementHeldError
		if !errors.As(err, &held) || held.WorkflowID != old.ID || !slices.Equal(held.HeldSteps, []string{step}) || held.BeadID != source.ID {
			t.Fatalf("forced DoSling error = %v, want WorkflowReplacementHeldError naming %s/%s on %s", err, old.ID, step, source.ID)
		}
		got, err := store.Get(step)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "in_progress" || got.Assignee != worker {
			t.Fatalf("step %s = %s/%q, want %s's claim kept in_progress", step, got.Status, got.Assignee, worker)
		}
	}

	t.Run("held before force", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		source, old, _ := launchConvoyFirst(t, deps)
		step := firstStep(t, deps.Store, old.ID)
		inProgress := "in_progress"
		if err := deps.Store.Update(step.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
			t.Fatal(err)
		}
		_, err := forceRelaunch(deps, source)
		requireRefusedKeepingOld(t, deps.Store, old.ID, err)
		var held *WorkflowReplacementHeldError
		if !errors.As(err, &held) || held.WorkflowID != old.ID || len(held.HeldSteps) != 1 || held.HeldSteps[0] != step.ID {
			t.Fatalf("forced DoSling error = %v, want WorkflowReplacementHeldError naming %s/%s", err, old.ID, step.ID)
		}
		requireStatus(t, deps.Store, step.ID, "in_progress")
	})

	t.Run("the superseded root is retired before the replacement is minted", func(t *testing.T) {
		raw := &raceStore{MemStore: beads.NewMemStore()}
		deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
		source, old, _ := launchConvoyFirst(t, deps)
		// The superseded root's own close is its retire's last write. No other
		// root exists yet when it lands, so no replacement step was claimable
		// while a worker's claim could still refuse the retire.
		rootClosed := false
		var minted []string
		raw.race = func(op, id string) error {
			if op != "closed" || id != old.ID {
				return nil
			}
			rootClosed = true
			for _, root := range graphV2Roots(t, raw) {
				if root.ID != old.ID {
					minted = append(minted, root.ID)
				}
			}
			return nil
		}
		replaced, err := forceRelaunch(deps, source)
		if err != nil || replaced.WorkflowID == "" || replaced.WorkflowID == old.ID {
			t.Fatalf("forced DoSling = %+v, %v; want a new root", replaced, err)
		}
		if !rootClosed {
			t.Fatalf("the superseded root %s never closed", old.ID)
		}
		if len(minted) != 0 {
			t.Fatalf("root(s) %v existed as the superseded root %s closed: the replacement was minted before the retire", minted, old.ID)
		}
	})

	t.Run("claimed as it is fenced", func(t *testing.T) {
		raw := &raceStore{MemStore: beads.NewMemStore()}
		deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
		source, old, _ := launchConvoyFirst(t, deps)
		members := workflowMembers(t, raw, old.ID)
		if len(members) < 2 {
			t.Fatalf("root %s members = %+v, want two: the claim has to land after a sibling's fence", old.ID, members)
		}
		// The worker claims the second member the replacement fences, between
		// the replacement's read of it and its fence, so the first member's
		// fence has landed and the refusal has to release it.
		var fenced []string
		claimed := ""
		raw.race = func(op, id string) error {
			isMember := slices.ContainsFunc(members, func(m beads.Bead) bool { return m.ID == id })
			if op != "update" || claimed != "" || !isMember || slices.Contains(fenced, id) {
				return nil
			}
			if fenced = append(fenced, id); len(fenced) < 2 {
				return nil
			}
			claimed = id
			ok, err := raw.claim(id, "worker-1")
			if err == nil && !ok {
				err = fmt.Errorf("the worker's claim of %s was refused; want it to land", id)
			}
			return err
		}
		_, err := forceRelaunch(deps, source)
		if claimed == "" {
			t.Fatalf("the replacement fenced %v: the claim never raced a second member's fence", fenced)
		}
		requireRefusedKeepingOld(t, raw, old.ID, err)
		requireHeldBy(t, raw, err, source, old, claimed, "worker-1")
		requireMembersAsBefore(t, raw, members, claimed)
		// A refused retire mints nothing: no replacement step was ever
		// claimable beside the worker's.
		if roots := graphV2Roots(t, raw); len(roots) != 1 {
			t.Fatalf("graph roots = %+v, want only the original %s: a refused retire mints no replacement", roots, old.ID)
		}
	})

	for _, branch := range closeBranches {
		t.Run("written over its fence as it is closed/"+branch.name, func(t *testing.T) {
			raw := &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}
			deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
			source, old, _ := launchConvoyFirst(t, deps)
			members := workflowMembers(t, raw, old.ID)
			step := firstStep(t, raw, old.ID)
			raced := false
			raw.race = closeRaceWrite(raw, step.ID, "worker-late", &raced)
			_, err := forceRelaunch(deps, source)
			if !raced {
				t.Fatal("the replacement never closed the step: the write was not raced")
			}
			requireRefusedKeepingOld(t, raw, old.ID, err)
			requireHeldBy(t, raw, err, source, old, step.ID, "worker-late")
			requireMembersAsBefore(t, raw, members, step.ID)
		})

		t.Run("a worker claims what each close unblocks/"+branch.name, func(t *testing.T) {
			raw := &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}
			deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
			source, old, _ := launchConvoyFirst(t, deps)
			members := workflowMembers(t, raw, old.ID)
			readyBefore, err := raw.readyMembers(old.ID)
			if err != nil {
				t.Fatal(err)
			}
			// As each close lands, a worker polling for ready work tries to
			// claim every member the closes have made ready: its blocker is
			// closed, so a refusal would reopen the blocker under it.
			var unblocked, claimed []string
			raw.race = func(op, _ string) error {
				if op != "closed" {
					return nil
				}
				ready, err := raw.readyMembers(old.ID)
				if err != nil {
					return err
				}
				for _, id := range ready {
					if slices.Contains(readyBefore, id) || slices.Contains(unblocked, id) {
						continue
					}
					unblocked = append(unblocked, id)
					ok, err := raw.claim(id, "worker-1")
					if ok {
						claimed = append(claimed, id)
					}
					if err != nil {
						return err
					}
				}
				return nil
			}
			replaced, err := forceRelaunch(deps, source)
			if len(unblocked) == 0 {
				t.Fatalf("no member of %s became ready as the replacement closed its blocker (ready before: %v): the race never ran", old.ID, readyBefore)
			}
			if err != nil || replaced.WorkflowID == "" || replaced.WorkflowID == old.ID || len(claimed) != 0 {
				t.Fatalf("forced DoSling = %+v, %v with %v claimed of the unblocked %v; want a new root, every step a close unblocked left unclaimable", replaced, err, claimed, unblocked)
			}
			if live := liveGraphV2Roots(t, raw); len(live) != 1 || live[0].ID != replaced.WorkflowID {
				t.Fatalf("live graph roots = %+v, want only the replacement %s", live, replaced.WorkflowID)
			}
			requireRetired(t, raw, old.ID)
			for _, m := range members {
				requireRetired(t, raw, m.ID)
			}
		})

		t.Run("a close fails after its blocker closed/"+branch.name, func(t *testing.T) {
			raw := &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}
			deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
			source, old, _ := launchConvoyFirst(t, deps)
			members := workflowMembers(t, raw, old.ID)
			readyBefore, err := raw.readyMembers(old.ID)
			if err != nil {
				t.Fatal(err)
			}
			// The second member's close fails once the first, its blocker, has
			// closed; a worker polls for it as each fence lifts. The rollback
			// reopens the blocker before it lifts the dependent's fence, so the
			// dependent is never ready while the worker can claim it. The root
			// closes last, so it is still open when a member's close fails.
			var closing, landed []string
			failed := ""
			var claimed []string
			raw.race = func(op, id string) error {
				switch {
				case op == "closed":
					landed = append(landed, id)
				case op == "close" && failed == "" && slices.ContainsFunc(members, func(m beads.Bead) bool { return m.ID == id }):
					if closing = append(closing, id); len(closing) == 2 {
						failed = id
						return errors.New("injected close failure")
					}
				case op == "updated" && failed != "":
					ready, err := raw.readyMembers(old.ID)
					if err != nil || !slices.Contains(ready, failed) {
						return err
					}
					ok, err := raw.claim(failed, "worker-1")
					if ok {
						claimed = append(claimed, failed)
					}
					return err
				}
				return nil
			}
			_, err = forceRelaunch(deps, source)
			if failed == "" || slices.Contains(readyBefore, failed) {
				t.Fatalf("closes %v, ready before %v: want the second close to fail on a step the first close's member blocks", closing, readyBefore)
			}
			requireRefusedKeepingOld(t, raw, old.ID, err)
			if !strings.Contains(err.Error(), "injected close failure") {
				t.Fatalf("forced DoSling error = %v, want the close failure", err)
			}
			if len(claimed) != 0 {
				t.Fatalf("the worker claimed %v as the rollback lifted its fence: its blocker was still closed", claimed)
			}
			if slices.Contains(landed, old.ID) {
				t.Fatalf("closes landed %v: the root %s closed before its members", landed, old.ID)
			}
			requireMembersAsBefore(t, raw, members, "")
		})
	}

	t.Run("unreadable superseded subtree", func(t *testing.T) {
		raw := beads.NewMemStore()
		deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
		source, old, _ := launchConvoyFirst(t, deps)
		deps = withStore(deps, subtreeReadFailStore{Store: raw, rootID: old.ID})
		_, err := forceRelaunch(deps, source)
		requireRefusedKeepingOld(t, raw, old.ID, err)
		if !strings.Contains(err.Error(), "subtree read refused") {
			t.Fatalf("forced DoSling error = %v, want the read failure reported", err)
		}
		var probe *AttachmentProbeError
		if !errors.As(err, &probe) {
			t.Fatalf("forced DoSling error = %v, want an AttachmentProbeError (a store fault, not a conflict)", err)
		}
	})

	for _, policy := range []bool{false, true} {
		name := "store that cannot fence the close"
		if policy {
			name += " behind the policy store"
		}
		t.Run(name, func(t *testing.T) {
			raw := beads.NewMemStore()
			var store beads.Store = raw
			if policy {
				store = &policyShapedStore{Store: raw}
			}
			deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), store)
			source, old, _ := launchConvoyFirst(t, deps)
			members := workflowMembers(t, raw, old.ID)
			raw.DisableConditionalWrites = true
			_, err := forceRelaunch(deps, source)
			requireRefusedKeepingOld(t, raw, old.ID, err)
			var unfenced *WorkflowReplacementUnfencedError
			if !errors.As(err, &unfenced) || unfenced.WorkflowID != old.ID || unfenced.BeadID != source.ID {
				t.Fatalf("forced DoSling error = %v, want WorkflowReplacementUnfencedError naming %s on %s", err, old.ID, source.ID)
			}
			if !strings.Contains(err.Error(), "gc convoy delete "+old.ID+" --force") {
				t.Fatalf("forced DoSling error %q, want the remedy naming the old root", err)
			}
			requireMembersAsBefore(t, raw, members, "")
		})
	}
}

// TestWorkflowForceOnConvoyTargetRefusesAHeldStep pins #8707's exclusion on
// the root-key replacement: --force on a convoy target whose same-formula root
// a worker holds a step of refuses, leaving that root and its held step live.
func TestWorkflowForceOnConvoyTargetRefusesAHeldStep(t *testing.T) {
	deps := graphV2ConvoyFirstSlingTestConfig(t)
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}
	convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := deps.Store.Create(beads.Bead{Title: "child", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, convoy.ID, child.ID); err != nil {
		t.Fatal(err)
	}
	opts := SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}
	first, err := DoSlingBatch(opts, deps, deps.Store)
	if err != nil || first.WorkflowID == "" {
		t.Fatalf("first DoSlingBatch = %+v, %v; want a launched root", first, err)
	}
	step := firstStep(t, deps.Store, first.WorkflowID)
	inProgress, worker := "in_progress", "worker-1"
	if err := deps.Store.Update(step.ID, beads.UpdateOpts{Status: &inProgress, Assignee: &worker}); err != nil {
		t.Fatal(err)
	}

	opts.Force = true
	_, err = DoSlingBatch(opts, deps, deps.Store)
	var held *WorkflowReplacementHeldError
	if !errors.As(err, &held) || held.WorkflowID != first.WorkflowID || !slices.Equal(held.HeldSteps, []string{step.ID}) {
		t.Fatalf("forced DoSlingBatch error = %v, want WorkflowReplacementHeldError naming %s/%s", err, first.WorkflowID, step.ID)
	}
	if live := liveGraphV2Roots(t, deps.Store); len(live) != 1 || live[0].ID != first.WorkflowID {
		t.Fatalf("live graph roots = %+v, want only the original %s", live, first.WorkflowID)
	}
	requireStatus(t, deps.Store, step.ID, "in_progress")
}

// TestWorkflowForceOnConvoyTargetReplacesBehindThePolicyStore pins the
// root-key replacement (#8707) behind the policy store every production store
// sits behind: --force on a convoy target whose same-formula root holds no
// step retires that root, members included, and launches the replacement, on
// each of the fenced close's branches.
func TestWorkflowForceOnConvoyTargetReplacesBehindThePolicyStore(t *testing.T) {
	for _, branch := range closeBranches {
		t.Run(branch.name, func(t *testing.T) {
			raw := &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}
			deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), &policyShapedStore{Store: raw})
			convoy, err := raw.Create(beads.Bead{Title: "convoy", Type: "convoy"})
			if err != nil {
				t.Fatal(err)
			}
			child, err := raw.Create(beads.Bead{Title: "child", Type: "task"})
			if err != nil {
				t.Fatal(err)
			}
			if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(raw)}, convoy.ID, child.ID); err != nil {
				t.Fatal(err)
			}
			opts := SlingOpts{Target: config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}
			first, err := DoSlingBatch(opts, deps, deps.Store)
			if err != nil || first.WorkflowID == "" {
				t.Fatalf("first DoSlingBatch = %+v, %v; want a launched root", first, err)
			}
			members := workflowMembers(t, raw, first.WorkflowID)

			opts.Force = true
			replaced, err := DoSlingBatch(opts, deps, deps.Store)
			if err != nil || replaced.WorkflowID == "" || replaced.WorkflowID == first.WorkflowID {
				t.Fatalf("forced DoSlingBatch = %+v, %v; want a new root", replaced, err)
			}
			if live := liveGraphV2Roots(t, raw); len(live) != 1 || live[0].ID != replaced.WorkflowID {
				t.Fatalf("live graph roots = %+v, want only the replacement %s", live, replaced.WorkflowID)
			}
			requireRetired(t, raw, first.WorkflowID)
			for _, m := range members {
				requireRetired(t, raw, m.ID)
			}
		})
	}
}

// promoteRefusingStore is a raceStore that refuses to promote any workflow
// root but spare to in_progress: a replacement that fails to start. It keeps
// the store's conditional writes, and its atomic close when atomic is set.
type promoteRefusingStore struct {
	*raceStore
	spare string
	// refusing, when set, runs as the store refuses a root's promotion: a
	// worker acting on the replacement before its launch fails.
	refusing func(rootID string) error
}

func (s *promoteRefusingStore) Update(id string, opts beads.UpdateOpts) error {
	if s.spare != "" && id != s.spare && opts.Status != nil && *opts.Status == "in_progress" {
		if b, err := s.Get(id); err == nil && sourceworkflow.IsWorkflowRoot(b) {
			if s.refusing != nil {
				if err := s.refusing(id); err != nil {
					return err
				}
			}
			return errors.New("refusing the workflow promotion")
		}
	}
	return s.MemStore.Update(id, opts)
}

// mintRefusingStore is a raceStore that, while refuse is set, refuses to
// create a formulas v2 root (a bead carrying a root key): a replacement whose
// mint fails after the roots it supersedes were retired. refused counts the
// creates it refused.
type mintRefusingStore struct {
	*raceStore
	refuse  bool
	refused int
}

func (s *mintRefusingStore) Create(b beads.Bead) (beads.Bead, error) {
	if s.refuse && strings.TrimSpace(b.Metadata[beadmeta.Graphv2RootKeyMetadataKey]) != "" {
		s.refused++
		return beads.Bead{}, errors.New("refusing the replacement's mint")
	}
	return s.raceStore.Create(b)
}

// claimReadyStep returns a promoteRefusingStore.refusing that, the first time
// a root's promotion is refused, claims a ready step of that root for worker,
// and records the root and the step it claimed.
func claimReadyStep(raw *raceStore, worker string, root, step *string) func(string) error {
	return func(rootID string) error {
		if *step != "" {
			return nil
		}
		ready, err := raw.readyMembers(rootID)
		if err != nil {
			return err
		}
		for _, id := range ready {
			ok, err := raw.claim(id, worker)
			if err != nil {
				return err
			}
			if ok {
				*root, *step = rootID, id
				return nil
			}
		}
		return nil
	}
}

// requireReplacementKept asserts a forced relaunch whose replacement failed to
// start, after worker claimed step of it, left the replacement root live
// with the claim, and reported both the start failure and the held step
// without the held error's type: the launch failed, nothing refused it.
func requireReplacementKept(t *testing.T, store beads.Store, err error, root, step, worker string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "refusing the workflow promotion") || !strings.Contains(err.Error(), step) {
		t.Fatalf("forced relaunch error = %v, want the start failure naming the held replacement step %s", err, step)
	}
	var held *WorkflowReplacementHeldError
	if errors.As(err, &held) {
		t.Fatalf("forced relaunch error = %v carries a WorkflowReplacementHeldError, want the start failure alone typed", err)
	}
	got, gerr := store.Get(step)
	if gerr != nil {
		t.Fatal(gerr)
	}
	if got.Status != "in_progress" || got.Assignee != worker {
		t.Fatalf("replacement step %s = %s/%q, want %s's claim kept", step, got.Status, got.Assignee, worker)
	}
	if live := liveGraphV2Roots(t, store); len(live) != 1 || live[0].ID != root {
		t.Fatalf("live graph roots = %+v, want only the replacement %s its worker runs", live, root)
	}
}

// TestWorkflowForceReplacementRollsBack pins #8707's rollback: a replacement
// that fails after superseded roots were retired closes the replacement and
// restores every root it retired, members included, with the status,
// assignee and outcome they had, so the originals alone stay live; a
// replacement whose mint fails after the retire restores them too; and a
// refusal at the second of two roots restores the first. A replacement step a
// worker claimed before the start failed is never closed under it: the
// replacement stays live, and what it superseded stays retired.
func TestWorkflowForceReplacementRollsBack(t *testing.T) {
	for _, branch := range closeBranches {
		t.Run("the replacement fails to start/"+branch.name, func(t *testing.T) {
			raw := &promoteRefusingStore{raceStore: &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}}
			deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
			source, old, oldConvoy := launchConvoyFirst(t, deps)
			members := workflowMembers(t, raw, old.ID)
			raw.spare = old.ID
			if _, err := forceRelaunch(deps, source); err == nil || !strings.Contains(err.Error(), "refusing the workflow promotion") {
				t.Fatalf("forced DoSling error = %v, want the start failure", err)
			}
			if live := liveGraphV2Roots(t, raw); len(live) != 1 || live[0].ID != old.ID {
				t.Fatalf("live graph roots = %+v, want only the restored original %s", live, old.ID)
			}
			requireMembersAsBefore(t, raw, members, "")
			requireStatus(t, raw, oldConvoy, "open")
		})

		t.Run("the replacement's mint fails/"+branch.name, func(t *testing.T) {
			raw := &mintRefusingStore{raceStore: &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}}
			deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
			source, old, oldConvoy := launchConvoyFirst(t, deps)
			old, err := raw.Get(old.ID)
			if err != nil {
				t.Fatal(err)
			}
			members := workflowMembers(t, raw, old.ID)
			raw.refuse = true
			if _, err := forceRelaunch(deps, source); raw.refused == 0 || err == nil || !strings.Contains(err.Error(), "refusing the replacement's mint") {
				t.Fatalf("refused %d mint(s), forced DoSling error = %v; want the replacement's mint refused", raw.refused, err)
			}
			if live := liveGraphV2Roots(t, raw); len(live) != 1 || live[0].ID != old.ID {
				t.Fatalf("live graph roots = %+v, want only the restored original %s", live, old.ID)
			}
			requireMembersAsBefore(t, raw, append(members, old), "")
			requireStatus(t, raw, oldConvoy, "open")
		})

		t.Run("a worker claims a replacement step before its start fails/"+branch.name, func(t *testing.T) {
			raw := &promoteRefusingStore{raceStore: &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}}
			deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
			source, old, _ := launchConvoyFirst(t, deps)
			members := workflowMembers(t, raw, old.ID)
			raw.spare = old.ID
			var replacement, step string
			raw.refusing = claimReadyStep(raw.raceStore, "worker-new", &replacement, &step)
			_, err := forceRelaunch(deps, source)
			if step == "" {
				t.Fatalf("no step of the replacement was ready to claim as its start failed (err %v)", err)
			}
			requireReplacementKept(t, raw, err, replacement, step, "worker-new")
			requireRetired(t, raw, old.ID)
			for _, m := range members {
				requireRetired(t, raw, m.ID)
			}
		})
	}

	t.Run("the second of two roots refuses", func(t *testing.T) {
		store := beads.NewMemStore()
		graph := beadstest.Graph(store)
		newRoot := func(stepStatus string) (beads.Bead, beads.Bead) {
			t.Helper()
			root, err := store.Create(beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{"gc.kind": "workflow", "gc.formula_contract": "graph.v2"}})
			if err != nil {
				t.Fatal(err)
			}
			step, err := store.Create(beads.Bead{Title: "step", Type: "task", ParentID: root.ID, Metadata: map[string]string{"gc.root_bead_id": root.ID}})
			if err != nil {
				t.Fatal(err)
			}
			if stepStatus != "open" {
				if err := store.Update(step.ID, beads.UpdateOpts{Status: &stepStatus}); err != nil {
					t.Fatal(err)
				}
			}
			return root, step
		}
		first, firstStep := newRoot("open")
		second, heldStep := newRoot("in_progress")

		_, err := retireSupersededWorkflows(graph, "BL-1", []beads.Bead{first, second})
		var held *WorkflowReplacementHeldError
		if !errors.As(err, &held) || held.WorkflowID != second.ID || !slices.Equal(held.HeldSteps, []string{heldStep.ID}) {
			t.Fatalf("retire error = %v, want WorkflowReplacementHeldError naming %s/%s", err, second.ID, heldStep.ID)
		}
		requireMembersAsBefore(t, store, []beads.Bead{first, firstStep}, "")
		requireStatus(t, store, second.ID, "open")
		requireStatus(t, store, heldStep.ID, "in_progress")
	})
}

// loseCloseResponse sets raw's race to fail the first conditional close of id
// after it committed, as a transport failure that loses the store's answer
// does, and returns a flag that reports it did.
func loseCloseResponse(raw *raceStore, id string) *bool {
	lost := false
	raw.race = func(op, got string) error {
		if op == "closed" && got == id && !lost {
			lost = true
			return errors.New("close committed but response lost")
		}
		return nil
	}
	return &lost
}

// rereadFailStore is a raceStore whose reads of id fail while fail is set.
type rereadFailStore struct {
	*raceStore
	id   string
	fail bool
}

func (s *rereadFailStore) Get(id string) (beads.Bead, error) {
	if s.fail && id == s.id {
		return beads.Bead{}, errors.New("re-read refused")
	}
	return s.raceStore.Get(id)
}

// TestWorkflowForceReplacementLostCloseResponse pins #8707's rollback of a
// close the store committed but whose answer was lost, so the replacement saw
// only an error: the rollback reads that member again and, closed by the
// replacement, restores it with the others, so the original alone stays live
// with every member as before. That holds on each of the fenced close's
// branches, for a step and for the root. A read that cannot settle the close
// leaves the fences in place, so no step becomes claimable while a member
// that blocks it may still be closed, and the same --force run again retires
// the workflow.
func TestWorkflowForceReplacementLostCloseResponse(t *testing.T) {
	for _, branch := range closeBranches {
		for _, lostStep := range []bool{true, false} {
			name := "the root's close/" + branch.name
			if lostStep {
				name = "a step's close/" + branch.name
			}
			t.Run(name, func(t *testing.T) {
				raw := &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}
				deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
				source, old, _ := launchConvoyFirst(t, deps)
				members := workflowMembers(t, raw, old.ID)
				target := old.ID
				if lostStep {
					target = firstStep(t, raw, old.ID).ID
				}
				lost := loseCloseResponse(raw, target)
				_, err := forceRelaunch(deps, source)
				if !*lost || err == nil || !strings.Contains(err.Error(), "close committed but response lost") {
					t.Fatalf("lost=%v err=%v; want the relaunch to fail on the lost close of %s", *lost, err, target)
				}
				if live := liveGraphV2Roots(t, raw); len(live) != 1 || live[0].ID != old.ID {
					t.Fatalf("live graph roots = %+v, want only the restored original %s", live, old.ID)
				}
				requireMembersAsBefore(t, raw, append(members, old), "")
			})
		}
	}

	t.Run("a read that cannot settle the close leaves the fences", func(t *testing.T) {
		raw := &raceStore{MemStore: beads.NewMemStore()}
		store := &rereadFailStore{raceStore: raw}
		deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), store)
		source, old, _ := launchConvoyFirst(t, deps)
		members := workflowMembers(t, raw, old.ID)
		// The first close the replacement writes loses its answer, and the
		// member cannot be read again.
		var lostID string
		raw.race = func(op, id string) error {
			if op != "closed" || lostID != "" {
				return nil
			}
			lostID, store.id, store.fail = id, id, true
			return errors.New("close committed but response lost")
		}
		_, err := forceRelaunch(deps, source)
		if lostID == "" || err == nil || !strings.Contains(err.Error(), "re-read refused") {
			t.Fatalf("lost close of %q, err %v; want the relaunch to fail reporting the read that could not settle it", lostID, err)
		}
		fence := workflowReplacementFence(old.ID)
		if !strings.Contains(err.Error(), fence) {
			t.Fatalf("forced DoSling error = %v, want the members left fenced named with %s", err, fence)
		}
		for _, m := range members {
			got, gerr := raw.Get(m.ID)
			if gerr != nil {
				t.Fatal(gerr)
			}
			if got.Assignee != fence {
				t.Fatalf("%s = %s/%q, want it still fenced (%s)", m.ID, got.Status, got.Assignee, fence)
			}
			if ok, cerr := raw.claim(m.ID, "worker-1"); ok || cerr != nil {
				t.Fatalf("worker-1 claimed fenced %s (ok=%v err=%v)", m.ID, ok, cerr)
			}
		}
		requireStatus(t, raw, lostID, "closed")
		requireStatus(t, raw, old.ID, old.Status)

		// The remedy the error names: the same --force again retires the
		// workflow its fences still hold.
		store.fail, raw.race = false, nil
		replaced, err := forceRelaunch(deps, source)
		if err != nil || replaced.WorkflowID == "" || replaced.WorkflowID == old.ID {
			t.Fatalf("forced DoSling again = %+v, %v; want the replacement launched", replaced, err)
		}
		if live := liveGraphV2Roots(t, raw); len(live) != 1 || live[0].ID != replaced.WorkflowID {
			t.Fatalf("live graph roots = %+v, want only the replacement %s", live, replaced.WorkflowID)
		}
	})
}

// restoreRefusingStore is a raceStore whose plain updates of id fail: the
// write a rollback restores a closed member with (RestoreWorkflowBeads).
type restoreRefusingStore struct {
	*raceStore
	id string
}

func (s *restoreRefusingStore) Update(id string, opts beads.UpdateOpts) error {
	if id == s.id {
		return errors.New("restore refused")
	}
	return s.raceStore.Update(id, opts)
}

// TestRollbackFencedCloseStopsAtAFailedRestore pins the rollback of a fenced
// close whose first restore fails: it restores the members the replacement
// closed in close order and stops at that restore, so no member after it,
// which may be a step it blocks, reopens while it stays closed; and every
// member the replacement fenced and did not close keeps the fence, which the
// error names, so no worker claims one while a blocker of it is closed.
func TestRollbackFencedCloseStopsAtAFailedRestore(t *testing.T) {
	raw := &raceStore{MemStore: beads.NewMemStore()}
	store := &restoreRefusingStore{raceStore: raw}
	create := func(b beads.Bead) beads.Bead {
		t.Helper()
		created, err := raw.Create(b)
		if err != nil {
			t.Fatal(err)
		}
		return created
	}
	root := create(beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
	}})
	step := func(title string) beads.Bead {
		return create(beads.Bead{Title: title, Type: "task", ParentID: root.ID, Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID}})
	}
	first, second, third := step("first step"), step("second step"), step("third step")
	fence := workflowReplacementFence(root.ID)
	// As closeWorkflowSubtreeFenced leaves them when a close is refused after
	// two landed: every step fenced, the first two closed, each snapshot taken
	// before its fence.
	done := fencedClose{rootID: root.ID, fence: fence, ids: []string{first.ID, second.ID, third.ID, root.ID}, fenced: map[string]sourceworkflow.WorkflowBeadSnapshot{}}
	for _, b := range []beads.Bead{first, second, third} {
		if err := raw.Update(b.ID, beads.UpdateOpts{Assignee: &fence}); err != nil {
			t.Fatal(err)
		}
		done.fenced[b.ID] = workflowBeadSnapshot(b)
	}
	for _, b := range []beads.Bead{first, second} {
		if err := raw.Close(b.ID); err != nil {
			t.Fatal(err)
		}
		delete(done.fenced, b.ID)
		done.closed = append(done.closed, workflowBeadSnapshot(b))
	}
	store.id = first.ID
	target := beads.GraphMolecule(beadstest.Graph(store))
	writer, ok := beads.ConditionalWriterForTarget(target)
	if !ok {
		t.Fatal("the store offers no conditional writer")
	}

	err := rollbackFencedClose(target, writer, done)
	if err == nil || !strings.Contains(err.Error(), "restore refused") || !strings.Contains(err.Error(), "stopped at "+first.ID) {
		t.Fatalf("rollback error = %v, want the refused restore of %s", err, first.ID)
	}
	if left := fmt.Sprintf("left %s assigned to %s", third.ID, fence); !strings.Contains(err.Error(), left) {
		t.Fatalf("rollback error = %v, want %q", err, left)
	}
	requireStatus(t, raw, first.ID, "closed")
	requireStatus(t, raw, second.ID, "closed")
	got, err := raw.Get(third.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "open" || got.Assignee != fence {
		t.Fatalf("%s = %s/%q, want it still fenced (%s)", third.ID, got.Status, got.Assignee, fence)
	}
	if claimed, err := raw.claim(third.ID, "worker-1"); claimed || err != nil {
		t.Fatalf("worker-1 claimed fenced %s (claimed=%v err=%v)", third.ID, claimed, err)
	}
}

// TestDefaultFormulaPreservesHeldAttachment pins #8707's fallback limit: an
// implicit default formula falls back to a plain route only past an ordinary
// attached molecule. One whose step a worker holds, or whose subtree cannot
// be read, fails the sling without routing the bead or clearing its takeover
// marker, on the legacy and the graph.v2 branch alike, and whether or not the
// bead is assigned: only an unassigned bead's attachment may be burned, but
// every bead's refusal names what a worker holds.
func TestDefaultFormulaPreservesHeldAttachment(t *testing.T) {
	inputs := []struct {
		name, status, assignee string
	}{
		{name: "unassigned", status: "open"},
		{name: "assigned open", status: "open", assignee: "worker-1"},
		{name: "assigned in_progress", status: "in_progress", assignee: "worker-1"},
	}
	for _, tc := range []struct {
		name       string
		formula    string
		unreadable bool
	}{
		{name: "legacy held step", formula: "code-review"},
		{name: "legacy unreadable subtree", formula: "code-review", unreadable: true},
		{name: "graph.v2 held step", formula: "graph-work"},
		{name: "graph.v2 unreadable subtree", formula: "graph-work", unreadable: true},
	} {
		for _, in := range inputs {
			t.Run(tc.name+"/"+in.name, func(t *testing.T) {
				raw := beads.NewMemStoreFrom(0, []beads.Bead{
					{ID: "BL-1", Type: "task", Status: in.status, Assignee: in.assignee, Metadata: map[string]string{"gc.execution_routed_to": "takeover"}},
					{ID: "MOL-1", Type: "molecule", Status: "open", ParentID: "BL-1"},
					{ID: "STEP-1", Type: "task", Status: "in_progress", ParentID: "MOL-1", Assignee: "worker-1", Metadata: map[string]string{"gc.root_bead_id": "MOL-1"}},
				}, nil)
				var store beads.Store = raw
				if tc.unreadable {
					store = subtreeReadFailStore{Store: raw, rootID: "MOL-1"}
				}
				runner := newFakeRunner()
				var deps SlingDeps
				if tc.formula == "graph-work" {
					deps = graphV2ConvoyFirstSlingTestConfig(t)
					deps.Runner = runner.run
				} else {
					deps = testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
				}
				deps = withStore(deps, store)
				a := config.Agent{Name: "builder", MaxActiveSessions: intPtr(1), DefaultSlingFormula: stringPtr(tc.formula)}

				_, err := DoSling(SlingOpts{Target: a, BeadOrFormula: "BL-1", NoConvoy: true}, deps, deps.Store)
				var molErr *MoleculeAttachedError
				if !errors.As(err, &molErr) || molErr.AttachmentID != "MOL-1" {
					t.Fatalf("DoSling error = %v, want a MoleculeAttachedError naming MOL-1", err)
				}
				if tc.unreadable {
					if molErr.Unreadable == nil {
						t.Fatalf("Unreadable = nil, want the subtree read failure on the refusal")
					}
				} else if !slices.Equal(molErr.ActiveSteps, []string{"STEP-1"}) {
					t.Fatalf("ActiveSteps = %v, want [STEP-1]", molErr.ActiveSteps)
				}
				if len(runner.calls) != 0 {
					t.Fatalf("runner calls = %v, want none: the bead must not be plain-routed", runner.calls)
				}
				bead, err := raw.Get("BL-1")
				if err != nil {
					t.Fatal(err)
				}
				if got := bead.Metadata["gc.routed_to"]; got != "" {
					t.Fatalf("gc.routed_to = %q, want unset", got)
				}
				if got := bead.Metadata["gc.execution_routed_to"]; got != "takeover" {
					t.Fatalf("gc.execution_routed_to = %q, want the takeover marker kept", got)
				}
				if bead.Status != in.status || bead.Assignee != in.assignee {
					t.Fatalf("BL-1 = %s/%q, want %s/%q untouched", bead.Status, bead.Assignee, in.status, in.assignee)
				}
				requireStatus(t, raw, "MOL-1", "open")
				requireStatus(t, raw, "STEP-1", "in_progress")
			})
		}
	}
}

// TestFormulaAttachmentForeignOwner pins #8707's ownership gate: attaching a
// fresh formula, --on or the target's default, to a bead claimed outside the
// target and its pool, without --reassign or --force, is a typed conflict
// naming the owner and the reassignment remedy, in a single sling and per
// batch child, while an unowned batch sibling still launches. A batch's dry
// run previews the same refusal and the same eligible sibling.
func TestFormulaAttachmentForeignOwner(t *testing.T) {
	a := config.Agent{Name: "builder", MaxActiveSessions: intPtr(1)}
	requireForeignOwner := func(t *testing.T, err error, beadID string) {
		t.Helper()
		var owned *ForeignOwnerError
		if !errors.As(err, &owned) || owned.BeadID != beadID || owned.Owner != "someone-else" {
			t.Fatalf("error = %v, want ForeignOwnerError naming %s owned by someone-else", err, beadID)
		}
		if !strings.Contains(err.Error(), "someone-else") || !strings.Contains(err.Error(), "--reassign") {
			t.Fatalf("error %q, want it to name the owner and the --reassign remedy", err)
		}
	}

	t.Run("single", func(t *testing.T) {
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		bead, err := deps.Store.Create(beads.Bead{Title: "claimed", Type: "task", Status: "open", Assignee: "someone-else"})
		if err != nil {
			t.Fatal(err)
		}
		result, err := DoSling(SlingOpts{Target: a, BeadOrFormula: bead.ID, OnFormula: "code-review"}, deps, deps.Store)
		requireForeignOwner(t, err, bead.ID)
		if result.WispRootID != "" || result.WorkflowID != "" || len(runner.calls) != 0 {
			t.Fatalf("result = %+v, runner calls = %v; want no attachment and no route", result, runner.calls)
		}
		got, err := deps.Store.Get(bead.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Assignee != "someone-else" || got.Status != "open" || got.Metadata["molecule_id"] != "" {
			t.Fatalf("bead = %+v, want it untouched", got)
		}

		reassigned, err := DoSling(SlingOpts{Target: a, BeadOrFormula: bead.ID, OnFormula: "code-review", Reassign: true}, deps, deps.Store)
		if err != nil || reassigned.WispRootID == "" {
			t.Fatalf("--reassign DoSling = %+v, %v; want the formula attached", reassigned, err)
		}
	})

	t.Run("force attaches beside the owner", func(t *testing.T) {
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		bead, err := deps.Store.Create(beads.Bead{Title: "claimed", Type: "task", Status: "open", Assignee: "someone-else"})
		if err != nil {
			t.Fatal(err)
		}
		result, err := DoSling(SlingOpts{Target: a, BeadOrFormula: bead.ID, OnFormula: "code-review", Force: true}, deps, deps.Store)
		var owned *ForeignOwnerError
		if errors.As(err, &owned) {
			t.Fatalf("--force DoSling error = %v, want no ForeignOwnerError: --force is the explicit attach-anyway decision", err)
		}
		if err != nil || result.WispRootID == "" {
			t.Fatalf("--force DoSling = %+v, %v; want the formula attached", result, err)
		}
	})

	t.Run("target's own claim is not foreign", func(t *testing.T) {
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		bead, err := deps.Store.Create(beads.Bead{Title: "own", Type: "task", Status: "open", Assignee: a.QualifiedName()})
		if err != nil {
			t.Fatal(err)
		}
		_, err = DoSling(SlingOpts{Target: a, BeadOrFormula: bead.ID, OnFormula: "code-review"}, deps, deps.Store)
		var owned *ForeignOwnerError
		if errors.As(err, &owned) {
			t.Fatalf("DoSling on the target's own claim = %v, want no ForeignOwnerError", err)
		}
	})

	// The target's default formula is a fresh attachment too, the shape most
	// pool work is slung in (#8707's duplicate root beside a live claim).
	withDefault := func(formula string) config.Agent {
		b := a
		b.DefaultSlingFormula = stringPtr(formula)
		return b
	}
	for _, tc := range []struct {
		name, formula string
		deps          func(t *testing.T) SlingDeps
	}{
		{name: "single, the target's default formula", formula: "code-review", deps: func(*testing.T) SlingDeps {
			return testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), newFakeRunner().run)
		}},
		{name: "single, the target's graph.v2 default formula", formula: "graph-work", deps: graphV2ConvoyFirstSlingTestConfig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := tc.deps(t)
			target := withDefault(tc.formula)
			bead, err := deps.Store.Create(beads.Bead{Title: "claimed", Type: "task", Status: "open", Assignee: "someone-else"})
			if err != nil {
				t.Fatal(err)
			}
			result, err := DoSling(SlingOpts{Target: target, BeadOrFormula: bead.ID}, deps, deps.Store)
			requireForeignOwner(t, err, bead.ID)
			if result.WispRootID != "" || result.WorkflowID != "" {
				t.Fatalf("result = %+v, want nothing attached", result)
			}
			if live := liveGraphV2Roots(t, deps.Store); len(live) != 0 {
				t.Fatalf("live graph roots = %+v, want none poured beside the owner", live)
			}
			got, err := deps.Store.Get(bead.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{beadmeta.MoleculeIDMetadataKey, beadmeta.RoutedToMetadataKey, beadmeta.ExecutionRoutedToMetadataKey} {
				if got.Metadata[key] != "" {
					t.Fatalf("bead %s = %q, want the refused sling to leave it unset", key, got.Metadata[key])
				}
			}
			if got.Assignee != "someone-else" {
				t.Fatalf("bead assignee = %q, want the owner's claim untouched", got.Assignee)
			}

			reassigned, err := DoSling(SlingOpts{Target: target, BeadOrFormula: bead.ID, Reassign: true}, deps, deps.Store)
			if err != nil || (reassigned.WispRootID == "" && reassigned.WorkflowID == "") {
				t.Fatalf("--reassign DoSling = %+v, %v; want the default formula attached", reassigned, err)
			}
		})
	}

	for _, tc := range []struct {
		name      string
		target    config.Agent
		onFormula string
	}{
		{name: "batch child", target: a, onFormula: "code-review"},
		{name: "batch child, the target's default formula", target: withDefault("code-review")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := newFakeRunner()
			deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
			convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
			if err != nil {
				t.Fatal(err)
			}
			owned, err := deps.Store.Create(beads.Bead{Title: "claimed", Type: "task", ParentID: convoy.ID, Status: "open", Assignee: "someone-else"})
			if err != nil {
				t.Fatal(err)
			}
			free, err := deps.Store.Create(beads.Bead{Title: "free", Type: "task", ParentID: convoy.ID, Status: "open"})
			if err != nil {
				t.Fatal(err)
			}
			preview, err := DoSlingBatch(SlingOpts{Target: tc.target, BeadOrFormula: convoy.ID, OnFormula: tc.onFormula, DryRun: true}, deps, deps.Store)
			requireForeignOwner(t, err, owned.ID)
			if preview.Routed != 1 || preview.Failed != 1 || len(preview.Children) != 1 || preview.Children[0].BeadID != owned.ID || !preview.Children[0].Failed {
				t.Fatalf("dry run = routed %d failed %d children %+v, want %s refused and %s alone eligible", preview.Routed, preview.Failed, preview.Children, owned.ID, free.ID)
			}
			if len(runner.calls) != 0 {
				t.Fatalf("dry run ran %v, want nothing run", runner.calls)
			}
			for _, id := range []string{owned.ID, free.ID} {
				if got, err := deps.Store.Get(id); err != nil || got.Metadata[beadmeta.MoleculeIDMetadataKey] != "" {
					t.Fatalf("after the dry run %s = %+v, %v; want nothing attached", id, got, err)
				}
			}

			result, err := DoSlingBatch(SlingOpts{Target: tc.target, BeadOrFormula: convoy.ID, OnFormula: tc.onFormula}, deps, deps.Store)
			requireForeignOwner(t, err, owned.ID)
			var ownedFailed, freeRouted bool
			for _, c := range result.Children {
				switch c.BeadID {
				case owned.ID:
					ownedFailed = c.Failed && c.WispRootID == ""
				case free.ID:
					freeRouted = c.Routed && c.WispRootID != ""
				}
			}
			if !ownedFailed || !freeRouted {
				t.Fatalf("children = %+v, want %s refused and %s attached", result.Children, owned.ID, free.ID)
			}
		})
	}
}

// TestFormulaAttachmentDispatchHold covers AC-8 (#8707): a bead under a
// canonical dispatch hold gets a typed refusal from a formula attachment
// without --force, single or batch, live or dry-run, and nothing is poured
// or routed for it.
func TestFormulaAttachmentDispatchHold(t *testing.T) {
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1), DefaultSlingFormula: stringPtr("code-review")}
	requireHoldRefusal := func(t *testing.T, err error, beadID string) {
		t.Helper()
		var holdErr *DispatchHoldError
		if !errors.As(err, &holdErr) || holdErr.BeadID != beadID {
			t.Fatalf("error = %v, want DispatchHoldError for %s", err, beadID)
		}
		if !strings.Contains(err.Error(), beadmeta.HoldExternalLabel) || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("error %q, want it to name the hold and the --force override", err)
		}
	}
	requireUntouched := func(t *testing.T, store beads.WorkStore, beadID string) {
		t.Helper()
		got, err := store.Get(beadID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Metadata["molecule_id"] != "" || got.Metadata["workflow_id"] != "" || got.Metadata[beadmeta.RoutedToMetadataKey] != "" {
			t.Fatalf("held bead %s = %+v, want no attachment and no route", beadID, got)
		}
	}
	held := func(t *testing.T, deps SlingDeps, parentID string) beads.Bead {
		t.Helper()
		b, err := deps.Store.Create(beads.Bead{Title: "held", Type: "task", ParentID: parentID, Labels: []string{beadmeta.HoldExternalLabel}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	for _, tc := range []struct {
		name string
		opts func(beadID string) SlingOpts
	}{
		{"--on", func(id string) SlingOpts { return SlingOpts{Target: a, BeadOrFormula: id, OnFormula: "code-review"} }},
		{"default formula", func(id string) SlingOpts { return SlingOpts{Target: a, BeadOrFormula: id} }},
		{"--on dry run", func(id string) SlingOpts {
			return SlingOpts{Target: a, BeadOrFormula: id, OnFormula: "code-review", DryRun: true}
		}},
	} {
		t.Run("single/"+tc.name, func(t *testing.T) {
			runner := newFakeRunner()
			deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
			bead := held(t, deps, "")
			result, err := DoSling(tc.opts(bead.ID), deps, deps.Store)
			requireHoldRefusal(t, err, bead.ID)
			if result.WispRootID != "" || result.WorkflowID != "" || len(runner.calls) != 0 {
				t.Fatalf("result = %+v, runner calls = %v; want nothing poured or routed", result, runner.calls)
			}
			requireUntouched(t, deps.Store, bead.ID)
		})
	}

	t.Run("single/--force overrides the hold", func(t *testing.T) {
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		bead := held(t, deps, "")
		result, err := DoSling(SlingOpts{Target: a, BeadOrFormula: bead.ID, OnFormula: "code-review", Force: true}, deps, deps.Store)
		if err != nil || result.WispRootID == "" {
			t.Fatalf("--force DoSling = %+v, %v; want the formula attached", result, err)
		}
	})

	for _, dryRun := range []bool{false, true} {
		name := "batch"
		if dryRun {
			name = "batch dry run"
		}
		t.Run(name, func(t *testing.T) {
			runner := newFakeRunner()
			deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
			convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
			if err != nil {
				t.Fatal(err)
			}
			heldChild := held(t, deps, convoy.ID)
			free, err := deps.Store.Create(beads.Bead{Title: "free", Type: "task", ParentID: convoy.ID})
			if err != nil {
				t.Fatal(err)
			}
			result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "code-review", DryRun: dryRun}, deps, deps.Store)
			requireHoldRefusal(t, err, heldChild.ID)
			var heldRefused bool
			for _, c := range result.Children {
				if c.BeadID == heldChild.ID {
					heldRefused = c.Failed && c.WispRootID == "" && strings.Contains(c.FailReason, beadmeta.HoldExternalLabel)
				}
			}
			if !heldRefused {
				t.Fatalf("children = %+v, want %s refused for its hold", result.Children, heldChild.ID)
			}
			requireUntouched(t, deps.Store, heldChild.ID)
			if dryRun {
				return
			}
			got, err := deps.Store.Get(free.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Metadata["molecule_id"] == "" {
				t.Fatalf("free child %s = %+v, want the formula attached beside the refused held child", free.ID, got)
			}
		})
	}
}

// TestSourceWorkflowForceRelaunchFencesTheSupersededRoot pins #8707's
// exclusion on the source-bead force loop (withSourceWorkflowLaunchLock):
// --force over a live source workflow closes its steps fenced, bare or behind
// the policy store every production store sits behind, before the
// replacement is minted. A step a worker holds, or writes over its fence as
// the replacement closes it, refuses the relaunch with nothing minted, and the
// rollback restores only the steps the replacement closed, never the
// worker's write. A launch whose mint fails, or that returns no workflow,
// restores the old root it retired. A replacement that fails to start is
// closed and the old root restored, unless a worker already claimed one of
// its steps: then the replacement stays live and the old root retired.
func TestSourceWorkflowForceRelaunchFencesTheSupersededRoot(t *testing.T) {
	a := config.Agent{Name: "polecat", MaxActiveSessions: intPtr(5)}
	type fixture struct {
		deps                        SlingDeps
		source, old, s1, s2, r2, rs beads.Bead
		// minted reports the launch ran: the replacement was minted.
		minted bool
	}
	setup := func(t *testing.T, store beads.Store) *fixture {
		t.Helper()
		f := &fixture{}
		f.deps = withStore(testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), newFakeRunner().run), store)
		create := func(b beads.Bead) beads.Bead {
			t.Helper()
			created, err := store.Create(b)
			if err != nil {
				t.Fatal(err)
			}
			return created
		}
		workflow := func(extra map[string]string) map[string]string {
			m := map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow, beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2}
			for k, v := range extra {
				m[k] = v
			}
			return m
		}
		f.source = create(beads.Bead{Title: "work", Type: "task"})
		f.old = create(beads.Bead{Title: "old workflow", Type: "task", Metadata: workflow(map[string]string{
			beadmeta.SourceBeadIDMetadataKey:         f.source.ID,
			sourceworkflow.SourceStoreRefMetadataKey: f.deps.StoreRef,
		})})
		f.s1 = create(beads.Bead{Title: "first step", Type: "task", ParentID: f.old.ID, Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: f.old.ID}})
		f.s2 = create(beads.Bead{Title: "second step", Type: "task", ParentID: f.old.ID, Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: f.old.ID}})
		f.r2 = create(beads.Bead{Title: "replacement", Type: "task", Metadata: workflow(nil)})
		f.rs = create(beads.Bead{Title: "replacement step", Type: "task", ParentID: f.r2.ID, Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: f.r2.ID}})
		return f
	}
	// relaunch force-launches on f.source; the launch it runs stands for the
	// mint of f.r2.
	relaunch := func(f *fixture) error {
		_, err := withSourceWorkflowLaunchLock(context.Background(), f.deps, f.source.ID, "graph-work", true, func() (pendingSourceWorkflowLaunch, error) {
			f.minted = true
			return pendingGraphWorkflowLaunch(f.r2.ID, f.source.ID, f.source.ID, "", a, "batch", "graph-work", f.deps), nil
		})
		return err
	}
	requireHeld := func(t *testing.T, err error, f *fixture, step string) {
		t.Helper()
		var held *WorkflowReplacementHeldError
		if !errors.As(err, &held) || held.BeadID != f.source.ID || held.WorkflowID != f.old.ID || !slices.Equal(held.HeldSteps, []string{step}) {
			t.Fatalf("forced relaunch error = %v, want WorkflowReplacementHeldError naming %s/%s on %s", err, f.old.ID, step, f.source.ID)
		}
		if f.minted {
			t.Fatal("the refused relaunch minted its replacement")
		}
	}

	for _, branch := range closeBranches {
		for _, policy := range []bool{false, true} {
			name := "no step held: the old root is retired/" + branch.name
			if policy {
				name += " behind the policy store"
			}
			t.Run(name, func(t *testing.T) {
				raw := &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}
				var store beads.Store = raw
				if policy {
					store = &policyShapedStore{Store: raw}
				}
				f := setup(t, store)
				if err := relaunch(f); err != nil {
					t.Fatalf("forced relaunch: %v", err)
				}
				requireRetired(t, raw, f.old.ID, f.s1.ID, f.s2.ID)
				requireStatus(t, raw, f.r2.ID, "in_progress")
			})
		}
	}

	t.Run("a step held before the relaunch", func(t *testing.T) {
		store := beads.NewMemStore()
		f := setup(t, store)
		inProgress, worker := "in_progress", "worker-1"
		if err := store.Update(f.s1.ID, beads.UpdateOpts{Status: &inProgress, Assignee: &worker}); err != nil {
			t.Fatal(err)
		}
		requireHeld(t, relaunch(f), f, f.s1.ID)
		requireStatus(t, store, f.old.ID, "open")
		requireStatus(t, store, f.s1.ID, "in_progress")
		requireStatus(t, store, f.s2.ID, "open")
	})

	for _, branch := range closeBranches {
		t.Run("a step written over its fence as it is closed/"+branch.name, func(t *testing.T) {
			store := &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}
			f := setup(t, store)
			raced := false
			store.race = closeRaceWrite(store, f.s2.ID, "worker-late", &raced)
			requireHeld(t, relaunch(f), f, f.s2.ID)
			if !raced {
				t.Fatal("the replacement never closed the second step: the write was not raced")
			}
			requireStatus(t, store, f.old.ID, "open")
			// The replacement closed the first step before the race, so the
			// rollback reopens it as it was, unassigned and without the
			// outcome; the second is the late worker's write, which the
			// rollback must not touch.
			requireMembersAsBefore(t, store, []beads.Bead{f.s1}, "")
			got, err := store.Get(f.s2.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != "in_progress" || got.Assignee != "worker-late" {
				t.Fatalf("second step = %s/%q, want the late worker's write kept", got.Status, got.Assignee)
			}
		})

		for _, mint := range []struct {
			name string
			err  error
		}{
			{name: "the replacement's mint fails", err: errors.New("refusing the replacement's mint")},
			{name: "the launch returns no workflow"},
		} {
			t.Run(mint.name+"/"+branch.name, func(t *testing.T) {
				raw := &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}
				f := setup(t, raw)
				_, err := withSourceWorkflowLaunchLock(context.Background(), f.deps, f.source.ID, "graph-work", true, func() (pendingSourceWorkflowLaunch, error) {
					f.minted = true
					return pendingSourceWorkflowLaunch{}, mint.err
				})
				if !f.minted || err == nil {
					t.Fatalf("launch ran=%v, forced relaunch error = %v; want the launch run and the relaunch failed", f.minted, err)
				}
				requireMembersAsBefore(t, raw, []beads.Bead{f.old, f.s1, f.s2}, "")
			})
		}

		t.Run("the replacement fails to start/"+branch.name, func(t *testing.T) {
			raw := &promoteRefusingStore{raceStore: &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}}
			f := setup(t, raw)
			raw.spare = f.old.ID
			if err := relaunch(f); err == nil || !strings.Contains(err.Error(), "refusing the workflow promotion") {
				t.Fatalf("forced relaunch error = %v, want the start failure", err)
			}
			requireMembersAsBefore(t, raw, []beads.Bead{f.old, f.s1, f.s2}, "")
			requireRetired(t, raw, f.rs.ID)
			requireStatus(t, raw, f.r2.ID, "closed")
		})

		t.Run("a worker claims a replacement step before its start fails/"+branch.name, func(t *testing.T) {
			raw := &promoteRefusingStore{raceStore: &raceStore{MemStore: beads.NewMemStore(), atomic: branch.atomic}}
			f := setup(t, raw)
			raw.spare = f.old.ID
			var replacement, step string
			raw.refusing = claimReadyStep(raw.raceStore, "worker-new", &replacement, &step)
			err := relaunch(f)
			if step != f.rs.ID {
				t.Fatalf("claimed %q as the start failed, want the replacement step %s (err %v)", step, f.rs.ID, err)
			}
			requireReplacementKept(t, raw, err, f.r2.ID, f.rs.ID, "worker-new")
			requireRetired(t, raw, f.old.ID, f.s1.ID, f.s2.ID)
		})
	}
}
