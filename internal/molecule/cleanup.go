package molecule

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/closeorder"
	"github.com/gastownhall/gascity/internal/coordclass"
)

// SubtreeClosedReason is the canonical close_reason stamped on every
// bead in a molecule subtree when CloseSubtree force-closes it. Without
// an explicit reason of >=20 chars, bd's validation.on-close=error
// rejects the close, the subtree stays open, and downstream cleanup
// (sling.CloseAttachedSubtree, formula teardown, etc.) is silently
// incomplete.
const SubtreeClosedReason = "molecule cleanup: subtree force-closed by CloseSubtree"

// ListSubtree returns the beads.MembershipRootIDAndParentClosure member set of
// the molecule rooted at rootID: the root, every bead carrying
// gc.root_bead_id == rootID, and the transitive parent-child closure of all of
// them. Closed beads are included so a nested open descendant is still
// reachable through a closed intermediate node.
//
// The root-id arm is load-bearing, not decorative. Teardown callers
// (CloseSubtree, sling.CloseAttachedSubtree, formula teardown) must reach the
// dependency-isolated members — gc.kind=spec sidecars carry no dep edges and,
// when materialization set no parent, no parent edge either — or the subtree
// stays half-open and cleanup reports success on an incomplete close.
func ListSubtree(store beads.MoleculeTarget, rootID string) ([]beads.Bead, error) {
	rootID = strings.TrimSpace(rootID)
	if store.Absent() || rootID == "" {
		return nil, nil
	}
	root, err := store.Get(rootID)
	if err != nil {
		return nil, err
	}

	seen := map[string]struct{}{root.ID: {}}
	out := []beads.Bead{root}
	queue := []string{root.ID}

	logicalMembers, err := store.ListByMetadata(map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID}, 0, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		return nil, err
	}
	for _, bead := range logicalMembers {
		if bead.ID == "" {
			continue
		}
		if _, ok := seen[bead.ID]; ok {
			continue
		}
		seen[bead.ID] = struct{}{}
		out = append(out, bead)
		queue = append(queue, bead.ID)
	}

	// Breadth-first, one level at a time, so a store that can read many
	// parents' children in one round trip does (beads.ChildrenOfAny).
	frontier := queue
	for len(frontier) > 0 {
		children, err := beads.ChildrenOfAny(store, frontier, beads.WithBothTiers)
		if err != nil {
			return nil, err
		}
		orderChildrenByFrontier(children, frontier)
		var next []string
		for _, child := range children {
			if child.ID == "" {
				continue
			}
			if _, ok := seen[child.ID]; ok {
				continue
			}
			seen[child.ID] = struct{}{}
			out = append(out, child)
			next = append(next, child.ID)
		}
		frontier = next
	}
	return out, nil
}

// orderChildrenByFrontier puts one level's children in the order a
// parent-at-a-time walk visits them: grouped by their parent's position in the
// frontier, in Children's oldest-first order within a parent, and children
// whose parent is not in the frontier last.
func orderChildrenByFrontier(children []beads.Bead, frontier []string) {
	position := make(map[string]int, len(frontier))
	for i, id := range frontier {
		if _, ok := position[id]; !ok {
			position[id] = i
		}
	}
	rank := func(b beads.Bead) int {
		if i, ok := position[b.ParentID]; ok {
			return i
		}
		return len(frontier)
	}
	slices.SortStableFunc(children, func(a, b beads.Bead) int {
		return cmp.Compare(rank(a), rank(b))
	})
	for start := 0; start < len(children); {
		end := start + 1
		for end < len(children) && rank(children[end]) == rank(children[start]) {
			end++
		}
		beads.SortBeads(children[start:end], beads.SortCreatedAsc)
		start = end
	}
}

// CloseSubtree closes the root bead and every open descendant.
// Descendants are closed before the root so stores with stricter
// parent/child close rules can still accept the operation. Within the
// open set, closes are emitted in topological order honoring "blocks"
// dependency edges between subtree members (blockers first), so strict
// stores do not reject a bead while its in-batch blocker is still open.
// Parent/child depth (deepest first) is used as the tie-breaker when no
// blocks edge constrains the order.
func CloseSubtree(store beads.MoleculeTarget, rootID string) (int, error) {
	return CloseSubtreeWithMetadata(store, rootID, map[string]string{
		"close_reason": SubtreeClosedReason,
	})
}

// CloseSubtreeWithMetadata closes the root bead and every open descendant,
// stamping metadata on each newly closed bead. It preserves CloseSubtree's
// descendant-first, blocker-first ordering and is idempotent for an already
// closed subtree.
func CloseSubtreeWithMetadata(store beads.MoleculeTarget, rootID string, metadata map[string]string) (int, error) {
	return CloseSubtreeWithMetadataExcept(store, rootID, metadata, nil)
}

// TeardownTailExclusion builds the predicate that keeps a workflow's teardown
// tail out of a terminal sweep over its subtree. Teardown work runs after the
// root settles by contract (its pass condition may branch on the run
// outcome), so force-closing it at settlement, or at cancellation, would skip
// the very step that releases the workflow's resources.
//
// The tail is the teardown-scoped members plus every attempt of the same step:
// retry expansion strips gc.scope_role from the first attempt, leaving
// gc.step_id as the only durable link back to the teardown step.
func TeardownTailExclusion(store beads.MoleculeTarget, rootID string) (func(beads.Bead) bool, error) {
	members, err := ListSubtree(store, rootID)
	if err != nil {
		return nil, err
	}
	return TeardownTailExclusionFromMembers(members), nil
}

// TeardownTailExclusionFromMembers is TeardownTailExclusion over a member set
// the caller already read with ListSubtree.
func TeardownTailExclusionFromMembers(members []beads.Bead) func(beads.Bead) bool {
	teardownStepIDs := make(map[string]struct{})
	for _, member := range members {
		if member.Metadata[beadmeta.ScopeRoleMetadataKey] != beadmeta.ScopeRoleTeardown {
			continue
		}
		if stepID := strings.TrimSpace(member.Metadata[beadmeta.StepIDMetadataKey]); stepID != "" {
			teardownStepIDs[stepID] = struct{}{}
		}
	}
	return func(member beads.Bead) bool {
		if member.Metadata[beadmeta.ScopeRoleMetadataKey] == beadmeta.ScopeRoleTeardown {
			return true
		}
		stepID := strings.TrimSpace(member.Metadata[beadmeta.StepIDMetadataKey])
		if stepID == "" {
			return false
		}
		_, ok := teardownStepIDs[stepID]
		return ok
	}
}

// CloseSubtreeWithMetadataExcept is CloseSubtreeWithMetadata with an exclusion
// predicate: any member for which exclude reports true is left untouched. A nil
// predicate closes the whole subtree.
//
// The exclusion exists for members that stay executable after their molecule
// reaches a terminal state — teardown work, which by contract runs after the
// root settles. Callers own the policy; this function only skips.
//
// When it spares members (a non-nil exclude) and metadata carries a
// gc.outcome, the sweep also records that outcome as the verdict of any scope
// body that was already closed without one (SettleScopeBodiesAwaitingVerdict),
// after the open members close, so the members it spares are not withheld
// behind that body. A sweep that spares nothing leaves no dependent for the
// body to release and writes nothing to it.
func CloseSubtreeWithMetadataExcept(store beads.MoleculeTarget, rootID string, metadata map[string]string, exclude func(beads.Bead) bool) (int, error) {
	matched, err := ListSubtree(store, rootID)
	if err != nil {
		return 0, err
	}
	return CloseMembersWithMetadataExcept(store, matched, metadata, exclude)
}

// CloseMembersWithMetadataExcept is CloseSubtreeWithMetadataExcept over a
// member set the caller already read with ListSubtree, so a caller that also
// needs the members for its exclusion policy reads the subtree once.
func CloseMembersWithMetadataExcept(store beads.MoleculeTarget, members []beads.Bead, metadata map[string]string, exclude func(beads.Bead) bool) (int, error) {
	matched := slices.Clone(members)
	byID := make(map[string]beads.Bead, len(matched))
	for _, bead := range matched {
		byID[bead.ID] = bead
	}
	depthMemo := make(map[string]int, len(matched))
	const visitingDepth = -1
	var depth func(string) int
	depth = func(id string) int {
		if d, ok := depthMemo[id]; ok {
			if d == visitingDepth {
				return 0
			}
			return d
		}
		bead, ok := byID[id]
		if !ok {
			return 0
		}
		parentID := strings.TrimSpace(bead.ParentID)
		if parentID == "" || parentID == id {
			depthMemo[id] = 0
			return 0
		}
		parent, ok := byID[parentID]
		if !ok || parent.ID == "" {
			depthMemo[id] = 0
			return 0
		}
		depthMemo[id] = visitingDepth
		d := depth(parentID) + 1
		depthMemo[id] = d
		return d
	}
	slices.SortFunc(matched, func(a, b beads.Bead) int {
		if da, db := depth(a.ID), depth(b.ID); da != db {
			return cmp.Compare(db, da)
		}
		return cmp.Compare(a.ID, b.ID)
	})

	ids := make([]string, 0, len(matched))
	for _, bead := range matched {
		// A controller-owned row (a session row, a startup-health episode, a
		// convergence root) is never a molecule member to close, whatever
		// links it to the subtree: its owner closes it (mc-dkblm,
		// architecture B).
		if bead.ID == "" || bead.Status == "closed" || coordclass.ControllerOwned(bead) {
			continue
		}
		if exclude != nil && exclude(bead) {
			continue
		}
		ids = append(ids, bead.ID)
	}
	closed := 0
	if len(ids) > 0 {
		ordered, err := closeorder.Order(store, ids)
		if err != nil {
			return 0, err
		}
		closed, err = store.CloseAll(ordered, metadata)
		if err != nil {
			return closed, err
		}
	}
	if exclude == nil {
		return closed, nil
	}
	return closed, SettleScopeBodiesAwaitingVerdict(store, matched, metadata[beadmeta.OutcomeMetadataKey], exclude)
}

// SettleScopeBodiesAwaitingVerdict records outcome as the gc.outcome verdict
// of every member that is a scope body closed without one
// (beadmeta.ScopeBodyAwaitingVerdict), unless exclude reports true for it.
//
// Such a body was closed out of band, and readiness withholds its dependents
// until its scope records a verdict. A terminal sweep that stops the workflow
// also ends that scope, so the sweep's outcome becomes the body's verdict.
// Without it the body would withhold its dependents forever, including the
// teardown tail the sweep spares so it can release the workflow's resources.
// Only gc.outcome is written: the body keeps the close it already has. An
// empty outcome settles nothing and writes nothing.
func SettleScopeBodiesAwaitingVerdict(store beads.MoleculeTarget, members []beads.Bead, outcome string, exclude func(beads.Bead) bool) error {
	outcome = strings.TrimSpace(outcome)
	if outcome == "" {
		return nil
	}
	for _, member := range members {
		if member.ID == "" || member.Status != "closed" || !beadmeta.ScopeBodyAwaitingVerdict(member.Metadata) {
			continue
		}
		if exclude != nil && exclude(member) {
			continue
		}
		if err := store.SetMetadataBatch(member.ID, map[string]string{beadmeta.OutcomeMetadataKey: outcome}); err != nil {
			return fmt.Errorf("recording verdict %s on scope body %s: %w", outcome, member.ID, err)
		}
	}
	return nil
}
