package molecule

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// InstantiationAbandonedReason is the gc.failure_reason stamped on a workflow
// root retired because its instantiation never completed: the creator died (or
// lost the store) between fencing the chain and activating it, leaving beads
// that carry gc.instantiating with no molecule_failed mark (#6179).
const InstantiationAbandonedReason = "instantiation_abandoned"

// idempotencyKeyMetadataKey is the unprefixed literal Instantiate stamps on an
// attached sub-DAG's root (molecule.go, opts.IdempotencyKey). It marks a bead
// as owned by the attach machinery rather than by the chain it sits under.
const idempotencyKeyMetadataKey = "idempotency_key"

// UnfinishedInstantiation names a graph-workflow chain whose instantiation
// never completed (#6179): the root and/or its own step beads still carry the
// gc.instantiating fence with no molecule_failed mark, so no reader classifies
// the chain as either live or failed.
type UnfinishedInstantiation struct {
	RootID string
	// RootFenced reports whether the root itself still carries the fence.
	// A fenced root means activation never began, so beads, wiring or the
	// parked assignees may never have been persisted: the chain is abandoned.
	// An unfenced root means every create, wire and assignee write completed
	// before the activation loop started, so each fenced step still carries
	// its own gc.deferred_* values and activation can be replayed: resumable.
	RootFenced bool
	// FencedBeadIDs lists the chain's own fenced step beads, sorted. It
	// excludes the root and beads owned by an attached sub-DAG.
	FencedBeadIDs []string
}

// isInstantiationFence reports whether b carries the instantiation fence: open,
// gc.instantiating present (the same presence test the dispatch readers use),
// and not marked molecule_failed — markFailed clears the fence, so a marked
// bead is a failed chain's member, not an unfinished one.
func isInstantiationFence(b beads.Bead) bool {
	return b.Status != "closed" &&
		strings.TrimSpace(b.Metadata[beadmeta.InstantiatingMetadataKey]) != "" &&
		b.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true"
}

// isAttachOwnedBead reports whether b belongs to an attached sub-DAG rather
// than to the chain it sits under: the non-root beads of a sub-DAG carry
// gc.attach_root_id, and its root the unprefixed idempotency_key. Attach
// sub-DAGs have their own recovery (findExistingAttach,
// activateAttachCandidate), so a killed attach under a healthy root is not
// that root's unfinished instantiation.
func isAttachOwnedBead(b beads.Bead) bool {
	return b.Metadata[beadmeta.AttachRootIDMetadataKey] != "" ||
		b.Metadata[idempotencyKeyMetadataKey] != ""
}

// ownFencedMembers lists the open beads under root (gc.root_bead_id=<root>,
// both tiers, attach-owned beads excluded) that still carry the fence.
func ownFencedMembers(store beads.MoleculeTarget, root beads.Bead) ([]beads.Bead, error) {
	members, err := store.ListByMetadata(
		map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID},
		0,
		beads.WithBothTiers,
	)
	if err != nil {
		return nil, fmt.Errorf("listing members of formulas v2 root %s: %w", root.ID, err)
	}
	fenced := make([]beads.Bead, 0, len(members))
	for _, b := range members {
		if b.ID == root.ID || isAttachOwnedBead(b) || !isInstantiationFence(b) {
			continue
		}
		fenced = append(fenced, b)
	}
	return fenced, nil
}

// FindUnfinishedInstantiation classifies the graph-workflow chain rooted at
// root. It returns nil for a chain with no unfinished bead: a closed root, a
// molecule_failed root, or a chain whose members are all activated (or owned
// by an attached sub-DAG). A non-nil result with RootFenced set names an
// abandoned chain — activation never began, so the chain can only be retired;
// without RootFenced it names a resumable one — the root activated, so every
// bead, edge and assignee was persisted and activation can be replayed. No
// age or ownership signal is read: the fence alone classifies.
func FindUnfinishedInstantiation(store beads.MoleculeTarget, root beads.Bead) (*UnfinishedInstantiation, error) {
	if store.Absent() || root.ID == "" || root.Status == "closed" ||
		root.Metadata[beadmeta.MoleculeFailedMetadataKey] == "true" {
		return nil, nil
	}
	unfinished := &UnfinishedInstantiation{RootID: root.ID, RootFenced: isInstantiationFence(root)}
	members, err := ownFencedMembers(store, root)
	if err != nil {
		return nil, err
	}
	for _, b := range members {
		unfinished.FencedBeadIDs = append(unfinished.FencedBeadIDs, b.ID)
	}
	if !unfinished.RootFenced && len(unfinished.FencedBeadIDs) == 0 {
		return nil, nil
	}
	slices.Sort(unfinished.FencedBeadIDs)
	return unfinished, nil
}

// RecoverKeyedRoots is the fence-aware recovery pass every same-key workflow
// lookup runs under the per-key lock it already holds (sling's root-key flock,
// the cook's attach flock, the drain control's item-root mutex): a fenced
// root observed under the lock has no live creator from the same lock domain,
// so retiring or resuming it there cannot race the creator.
//
// It lists every root — closed ones included — carrying metadata key=value and
// brings each under the key to a state the adoption lookups can reason about:
//
//   - an open molecule_failed root is closed exactly as the callers did
//     before (CloseWorkflowSubtree, gc.outcome=skipped);
//   - an abandoned chain (root still fenced) is stamped molecule_failed with
//     gc.failure_reason=instantiation_abandoned, then its subtree is closed;
//   - a resumable chain (root activated over fenced steps) has each fenced
//     bead activated, restoring exactly the values a healthy activation
//     writes (activation is idempotent, so this is safe even against a
//     creator still inside its activation loop);
//   - an open fenced member under an already-closed root can never be
//     activated, so it is closed with the abandonment reason (this converges
//     a retirement interrupted after the subtree close, and catches wisp-tier
//     members the subtree close's untiered listing misses).
//
// A healthy root is left byte-for-byte untouched. Every store error stops the
// pass and is returned with the root it belongs to; the writes are idempotent,
// so a retry re-runs the same classification.
func RecoverKeyedRoots(store beads.MoleculeTarget, key, value string, opts ...beads.QueryOpt) error {
	if store.Absent() {
		return nil
	}
	roots, err := sourceworkflow.KeyedRoots(store, key, value, append(slices.Clone(opts), beads.IncludeClosed)...)
	if err != nil {
		return fmt.Errorf("looking up formulas v2 roots for %s=%s: %w", key, value, err)
	}
	for _, root := range roots {
		if root.Status == "closed" {
			if err := closeFencedMembersUnderClosedRoot(store, root); err != nil {
				return err
			}
			continue
		}
		if err := recoverOpenKeyedRoot(store, root); err != nil {
			return err
		}
	}
	return nil
}

// recoverOpenKeyedRoot recovers one open root listed by RecoverKeyedRoots.
func recoverOpenKeyedRoot(store beads.MoleculeTarget, root beads.Bead) error {
	if root.Metadata[beadmeta.MoleculeFailedMetadataKey] == "true" {
		if _, err := sourceworkflow.CloseWorkflowSubtree(store, root.ID); err != nil {
			return fmt.Errorf("closing failed formulas v2 root %s: %w", root.ID, err)
		}
		return nil
	}
	unfinished, err := FindUnfinishedInstantiation(store, root)
	if err != nil {
		return err
	}
	if unfinished == nil {
		return nil
	}
	if !unfinished.RootFenced {
		// Resumable: the root activated, so every create, wire and parked
		// assignee write completed before the creator died inside the
		// activation loop. Replaying activation restores each fenced bead's
		// own deferred values; activation is idempotent, so this is safe even
		// against a creator still inside its activation loop.
		for _, id := range unfinished.FencedBeadIDs {
			if err := activateFencedGraphWorkflowBead(store, id); err != nil {
				return fmt.Errorf("resuming formulas v2 root %s at bead %s: %w", root.ID, id, err)
			}
		}
		return nil
	}
	// Abandoned: activation never began, so persisted shape is unknowable and
	// the chain can only be retired. Stamp the root first — from this write on
	// every existing reader classifies the chain as failed, so a pass killed
	// before the close converges through the failed-root branch above.
	if err := store.SetMetadataBatch(root.ID, map[string]string{
		beadmeta.MoleculeFailedMetadataKey: "true",
		beadmeta.FailureReasonMetadataKey:  InstantiationAbandonedReason,
	}); err != nil {
		return fmt.Errorf("retiring abandoned formulas v2 root %s: %w", root.ID, err)
	}
	if _, err := sourceworkflow.CloseWorkflowSubtreeAs(store, root.ID, beadmeta.OutcomeSkipped, InstantiationAbandonedReason, nil); err != nil {
		return fmt.Errorf("closing abandoned formulas v2 root %s: %w", root.ID, err)
	}
	return closeFencedMembers(store, root.ID, unfinished.FencedBeadIDs)
}

// closeFencedMembersUnderClosedRoot closes every open own member of an
// already-closed root that still carries the fence, whether or not it carries
// molecule_failed: a fence under a closed root can never be activated. The
// root itself gets no write. This converges a retirement killed between the
// root's stamp and the member close, and catches wisp-tier members the
// subtree close's untiered listing misses.
func closeFencedMembersUnderClosedRoot(store beads.MoleculeTarget, root beads.Bead) error {
	members, err := ownFencedMembers(store, root)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(members))
	for _, b := range members {
		ids = append(ids, b.ID)
	}
	return closeFencedMembers(store, root.ID, ids)
}

// closeFencedMembers closes the named fenced members of rootID by id — the
// subtree close lists members without a tier mode, so wisp-tier steps stay
// open past it — and leaves already-closed ids alone (CloseAll skips them).
// Each member carries the abandonment reason under both keys readers use:
// close_reason, like every subtree close, and gc.failure_reason, mirroring
// the stamp the retired root itself gets.
func closeFencedMembers(store beads.MoleculeTarget, rootID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := store.CloseAll(ids, map[string]string{
		beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeSkipped,
		"close_reason":                    InstantiationAbandonedReason,
		beadmeta.FailureReasonMetadataKey: InstantiationAbandonedReason,
	}); err != nil {
		return fmt.Errorf("closing fenced members of abandoned formulas v2 root %s: %w", rootID, err)
	}
	return nil
}
