package molecule

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// InstantiationAbandonedReason is the gc.failure_reason and close_reason
// stamped on a chain whose instantiation was abandoned before activation.
const InstantiationAbandonedReason = "instantiation_abandoned"

// UnfinishedInstantiation describes a workflow chain that Instantiate fenced
// but never finished activating, and that no abort marked molecule_failed:
// the state a client killed mid-instantiation leaves behind.
type UnfinishedInstantiation struct {
	// RootID is the chain's root bead.
	RootID string
	// RootFenced reports whether the root itself still carries the fence.
	// Instantiate activates the root first, and only after every create,
	// wire and parked-assignee write has completed, so an unfenced root means
	// the rest of the chain can be resumed by replaying activation.
	RootFenced bool
	// FencedBeadIDs lists the root's own fenced members, sorted. It excludes
	// the root.
	FencedBeadIDs []string
}

// FindUnfinishedInstantiation reports whether root heads a chain left fenced
// by an instantiation that neither finished nor failed. A bead is fenced when
// it is open, carries gc.instantiating and is not molecule_failed. It returns
// nil for a closed root, a molecule_failed root, or a chain with no fenced
// bead. Members are the beads whose gc.root_bead_id names root, read across
// both tiers, so a chain killed before its edges were wired is still found;
// beads an attached sub-DAG owns are not members.
func FindUnfinishedInstantiation(store beads.MoleculeTarget, root beads.Bead) (*UnfinishedInstantiation, error) {
	if root.Status == "closed" || root.Metadata[beadmeta.MoleculeFailedMetadataKey] == "true" {
		return nil, nil
	}
	members, err := listOwnChainMembers(store, root.ID)
	if err != nil {
		return nil, err
	}
	found := &UnfinishedInstantiation{RootID: root.ID, RootFenced: isInstantiationFenced(root)}
	for _, member := range members {
		if isInstantiationFenced(member) {
			found.FencedBeadIDs = append(found.FencedBeadIDs, member.ID)
		}
	}
	if !found.RootFenced && len(found.FencedBeadIDs) == 0 {
		return nil, nil
	}
	slices.Sort(found.FencedBeadIDs)
	return found, nil
}

// RecoverKeyedRoots settles every workflow root stored under key=value before
// a same-key lookup decides whether to adopt one. For each open root:
//
//   - molecule_failed: the subtree is closed, as a failed instantiation's
//     cleanup always has been.
//   - unfinished with a fenced root: activation never started, so the chain
//     may be missing beads, edges or assignees. The root is stamped
//     molecule_failed with gc.failure_reason=instantiation_abandoned and its
//     subtree, fenced members included, is closed.
//   - unfinished with an activated root: every bead, edge and assignee was
//     persisted before the root was activated, so activation is replayed on
//     each fenced member and the chain is kept.
//
// A closed root is not written, but any of its members still open and
// carrying gc.instantiating is closed as abandoned.
//
// The caller's opts select the tier the roots are listed from;
// beads.IncludeClosed is always added.
//
// Retiring a fenced root is safe only when no live creator can still be
// writing it. Every caller holds the per-key lock that also serializes
// Instantiate for that key (a host-wide file lock for sling and cook, a
// process-local key lock for the single controller that mints drain item
// roots), so a fenced root observed under that lock belongs to a creator that
// has exited.
func RecoverKeyedRoots(store beads.MoleculeTarget, key, value string, opts ...beads.QueryOpt) error {
	listOpts := append(slices.Clone(opts), beads.IncludeClosed)
	roots, err := sourceworkflow.KeyedRoots(store, key, value, listOpts...)
	if err != nil {
		return fmt.Errorf("looking up formulas v2 roots under %s=%s: %w", key, value, err)
	}
	for _, root := range roots {
		if err := recoverKeyedRoot(store, root); err != nil {
			return fmt.Errorf("recovering unfinished formulas v2 root %s under %s=%s: %w", root.ID, key, value, err)
		}
	}
	return nil
}

func recoverKeyedRoot(store beads.MoleculeTarget, root beads.Bead) error {
	if root.Status == "closed" {
		return closeStragglersUnderClosedRoot(store, root.ID)
	}
	if root.Metadata[beadmeta.MoleculeFailedMetadataKey] == "true" {
		if _, err := sourceworkflow.CloseWorkflowSubtree(store, root.ID); err != nil {
			return fmt.Errorf("closing failed subtree: %w", err)
		}
		return nil
	}
	unfinished, err := FindUnfinishedInstantiation(store, root)
	if err != nil {
		return fmt.Errorf("classifying instantiation: %w", err)
	}
	if unfinished == nil {
		return nil
	}
	if unfinished.RootFenced {
		return retireAbandonedInstantiation(store, unfinished)
	}
	return resumeInstantiation(store, unfinished)
}

// resumeInstantiation replays activation on each fenced member of a chain
// whose root is already activated. The replay writes exactly the values a
// healthy activation writes and is idempotent, so it is safe even beside a
// creator still inside its own activation loop.
func resumeInstantiation(store beads.MoleculeTarget, unfinished *UnfinishedInstantiation) error {
	for _, id := range unfinished.FencedBeadIDs {
		if err := activateFencedGraphWorkflowBead(store, id); err != nil {
			return fmt.Errorf("resuming activation of %s: %w", id, err)
		}
	}
	return nil
}

func retireAbandonedInstantiation(store beads.MoleculeTarget, unfinished *UnfinishedInstantiation) error {
	if err := store.SetMetadataBatch(unfinished.RootID, map[string]string{
		beadmeta.MoleculeFailedMetadataKey: "true",
		beadmeta.FailureReasonMetadataKey:  InstantiationAbandonedReason,
	}); err != nil {
		return fmt.Errorf("marking abandoned instantiation molecule_failed: %w", err)
	}
	if _, err := sourceworkflow.CloseWorkflowSubtreeAs(store, unfinished.RootID, beadmeta.OutcomeSkipped, InstantiationAbandonedReason, nil); err != nil {
		return fmt.Errorf("closing abandoned instantiation subtree: %w", err)
	}
	return closeFencedStragglers(store, unfinished.FencedBeadIDs)
}

// closeStragglersUnderClosedRoot closes the open members of a closed root that
// still carry gc.instantiating, such as a wisp-tier member an earlier subtree
// close missed. The root itself is not written.
func closeStragglersUnderClosedRoot(store beads.MoleculeTarget, rootID string) error {
	members, err := listOwnChainMembers(store, rootID)
	if err != nil {
		return err
	}
	var fenced []string
	for _, member := range members {
		if member.Status != "closed" && strings.TrimSpace(member.Metadata[InstantiatingMetadataKey]) != "" {
			fenced = append(fenced, member.ID)
		}
	}
	slices.Sort(fenced)
	return closeFencedStragglers(store, fenced)
}

// closeFencedStragglers closes by id every listed bead that is still open.
// The subtree close lists members from the default tier only, so a wisp-tier
// fenced member can survive it.
func closeFencedStragglers(store beads.MoleculeTarget, ids []string) error {
	var open []string
	for _, id := range ids {
		b, err := store.Get(id)
		if err != nil {
			return fmt.Errorf("loading fenced member %s: %w", id, err)
		}
		if b.Status != "closed" {
			open = append(open, id)
		}
	}
	if len(open) == 0 {
		return nil
	}
	if _, err := store.CloseAll(open, map[string]string{
		beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeSkipped,
		"close_reason":                    InstantiationAbandonedReason,
		beadmeta.FailureReasonMetadataKey: InstantiationAbandonedReason,
	}); err != nil {
		return fmt.Errorf("closing fenced members %s: %w", strings.Join(open, ", "), err)
	}
	return nil
}

func isInstantiationFenced(b beads.Bead) bool {
	return b.Status != "closed" &&
		strings.TrimSpace(b.Metadata[InstantiatingMetadataKey]) != "" &&
		b.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true"
}

// attachOwnerMetadataKeys mark a bead as part of a sub-DAG grafted onto the
// root by Attach. Such beads share the root's gc.root_bead_id but are
// activated and recovered by the attach path, not by the keyed pass.
// "idempotency_key" is the literal Instantiate writes for Options.IdempotencyKey.
var attachOwnerMetadataKeys = []string{
	beadmeta.AttachRootIDMetadataKey,
	beadmeta.IdempotencyKeyMetadataKey,
	"idempotency_key",
}

func isAttachOwned(b beads.Bead) bool {
	for _, key := range attachOwnerMetadataKeys {
		if strings.TrimSpace(b.Metadata[key]) != "" {
			return true
		}
	}
	return false
}

// listOwnChainMembers returns the beads whose gc.root_bead_id names rootID,
// read across both tiers, excluding the root itself and attach-owned beads.
func listOwnChainMembers(store beads.MoleculeTarget, rootID string) ([]beads.Bead, error) {
	members, err := store.ListByMetadata(map[string]string{beadmeta.RootBeadIDMetadataKey: rootID}, 0, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		return nil, fmt.Errorf("listing members of %s: %w", rootID, err)
	}
	return slices.DeleteFunc(members, func(b beads.Bead) bool { return b.ID == rootID || isAttachOwned(b) }), nil
}
