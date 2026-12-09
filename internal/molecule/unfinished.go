package molecule

import (
	"errors"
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

// The gc.instantiating values a chain's root moves through. Instantiate
// fences every bead it creates with instantiationFenced, and clears the
// root's fence from instantiationFenced as the last write of the root's
// activation, before it activates any other bead. A recovery pass that
// retires the chain first moves the root's fence from instantiationFenced to
// instantiationAbandoned. Whichever of the two moves the fence first owns the
// chain. Every reader treats any non-empty value as fenced.
const (
	instantiationFenced    = "true"
	instantiationAbandoned = "abandoned"
)

// ErrInstantiationRetired reports that Instantiate stopped before activating
// any bead of a chain because its root no longer held the instantiation
// fence: a recovery pass in another lock domain retired the root as
// abandoned, or the root was closed or failed, while the chain was still being
// created. Like a lost compare-and-set it is contention, not a broken recipe:
// a retry finds the root settled and adopts or mints the chain the same-key
// lookup then selects.
var ErrInstantiationRetired = errors.New("instantiation retired before activation")

// UnfinishedInstantiation describes a workflow chain that Instantiate fenced
// but never finished activating, and that no abort marked molecule_failed:
// the state a client killed mid-instantiation leaves behind.
type UnfinishedInstantiation struct {
	// RootID is the chain's root bead.
	RootID string
	// RootFenced reports whether the root itself still carries the fence.
	// Instantiate activates the root first, only after every create, wire
	// and parked-assignee write has completed, and clears the root's fence
	// only after restoring the root's own type, assignee and routing, so an
	// unfenced root means the rest of the chain can be resumed by replaying
	// activation.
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
// A fenced root can still belong to a live creator, because the caller's lock
// does not exclude every same-key creator: the sling and cook key locks are
// files on the local host, drain's key lock is local to the process, and the
// sling --force snapshot recovers under the source bead's lock before it takes
// the key lock. So the root's fence, not the lock, decides who owns the chain.
// The retire claims the fence from "true" to "abandoned" before it writes
// anything else, and Instantiate clears it from "true" before it activates
// any other bead; both moves are compare-and-sets where the store offers one,
// so exactly one side wins. A creator that loses activates nothing, closes
// what it created and returns ErrInstantiationRetired. A retire that loses
// settles the root again from a fresh read: its creator has since activated
// it, so the chain is resumed, or failed it, so its subtree is closed. On a
// store without a compare-and-set each move is a read, a check and a write,
// which narrows the race to that read and write.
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

// retireAbandonedInstantiation claims the root's fence for the retire before
// it writes anything else, so a creator still writing the chain from another
// lock domain either finds the root retired before activating anything, or
// has already activated the root and the claim is lost.
func retireAbandonedInstantiation(store beads.MoleculeTarget, unfinished *UnfinishedInstantiation) error {
	outcome, err := moveInstantiationFence(store, unfinished.RootID, instantiationFenced, instantiationAbandoned)
	if err != nil {
		return fmt.Errorf("claiming the abandoned root: %w", err)
	}
	if outcome == beads.MetadataCASConflict {
		return resettleContestedRoot(store, unfinished.RootID)
	}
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

// resettleContestedRoot settles a root whose retirement claim was lost
// because its creator moved the fence after the root was listed: it activated
// the root, so the chain is resumed, or failed it, so its subtree is closed.
// The root is read again and settled from that read. A root still fenced
// there is refused rather than retired.
func resettleContestedRoot(store beads.MoleculeTarget, rootID string) error {
	root, err := store.Get(rootID)
	if err != nil {
		return fmt.Errorf("re-reading the root after losing its retirement claim: %w", err)
	}
	if isInstantiationFenced(root) {
		return fmt.Errorf("root is still fenced with %s=%q after losing its retirement claim", InstantiatingMetadataKey, root.Metadata[InstantiatingMetadataKey])
	}
	return recoverKeyedRoot(store, root)
}

// activateFencedRoot activates the root of a chain Instantiate created and
// fenced, and claims the chain as it does. It reads the root again, restores
// the root's deferred type, assignee and routing, and then clears the root's
// fence by moving it from instantiationFenced. Instantiate activates no other
// bead before this returns, so a recovery pass that retires the root first
// leaves the whole chain unactivated. A root that is closed, molecule_failed
// or fenced with any other value at that read, or whose fence another writer
// moved before the clear, was retired before activation: the result wraps
// ErrInstantiationRetired.
//
// A store with no metadata compare-and-set gets the activation it always
// had, one update that also clears the fence, behind the re-read: the read is
// its only guard.
func activateFencedRoot(store beads.MoleculeTarget, rootID string) error {
	root, err := store.Get(rootID)
	if err != nil {
		return err
	}
	if root.Status == "closed" ||
		root.Metadata[beadmeta.MoleculeFailedMetadataKey] == "true" ||
		root.Metadata[InstantiatingMetadataKey] != instantiationFenced {
		return fmt.Errorf("root %s is %s with %s=%q and %s=%q: %w", rootID, root.Status,
			InstantiatingMetadataKey, root.Metadata[InstantiatingMetadataKey],
			beadmeta.MoleculeFailedMetadataKey, root.Metadata[beadmeta.MoleculeFailedMetadataKey],
			ErrInstantiationRetired)
	}
	update := deferredRoutingActivationUpdate(root)
	if _, ok := beads.As[beads.MetadataCASWriter](store); !ok {
		return store.Update(rootID, update)
	}
	delete(update.Metadata, InstantiatingMetadataKey)
	if update.Assignee != nil || update.Type != nil || len(update.Metadata) > 0 {
		if err := store.Update(rootID, update); err != nil {
			return err
		}
	}
	outcome, err := moveInstantiationFence(store, rootID, instantiationFenced, "")
	if err != nil {
		return fmt.Errorf("clearing the instantiation fence of root %s: %w", rootID, err)
	}
	if outcome != beads.MetadataCASSwapped {
		return fmt.Errorf("root %s: another writer moved its instantiation fence off %q before activation: %w", rootID, instantiationFenced, ErrInstantiationRetired)
	}
	return nil
}

// closeRetiredInstantiation closes the beads other than the root that a
// creator made before it found its root retired. They are still fenced, so
// they are hidden, and closing them now spares them a wait for a later
// same-key pass; the root is left to the retire that claimed it. It returns
// cause, joined with the close failure when there is one: a bead the close
// leaves open stays fenced, and a later same-key pass closes it.
func closeRetiredInstantiation(store beads.MoleculeTarget, ids []string, cause error) error {
	if err := closeFencedStragglers(store, ids); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

// moveInstantiationFence moves the gc.instantiating fence of id from one value
// to another. It uses the store's metadata compare-and-set when the store
// has one, so of two writers moving the same fence exactly one swaps it; on a
// store without one, or one whose conditional writes are off, it reads,
// checks and writes, which narrows the race to that read and write. The
// outcome is beads.MetadataCASSwapped when this call moved the fence,
// beads.MetadataCASAlreadyNext when the fence already held to, and
// beads.MetadataCASConflict when it held any other value.
func moveInstantiationFence(store beads.MoleculeTarget, id, from, to string) (beads.MetadataCASOutcome, error) {
	if writer, ok := beads.As[beads.MetadataCASWriter](store); ok {
		swapped, err := writer.CompareAndSetMetadataKey(id, InstantiatingMetadataKey, from, to)
		switch {
		case err == nil && swapped:
			return beads.MetadataCASSwapped, nil
		case err == nil:
			b, err := store.Get(id)
			if err != nil {
				return "", fmt.Errorf("re-reading %s after its fence compare-and-set lost: %w", id, err)
			}
			if b.Metadata[InstantiatingMetadataKey] == to {
				return beads.MetadataCASAlreadyNext, nil
			}
			return beads.MetadataCASConflict, nil
		case !beads.IsConditionalWriteUnsupported(err):
			return "", err
		default:
			// Conditional writes are off on this store instance: read, check
			// and write below.
		}
	}
	b, err := store.Get(id)
	if err != nil {
		return "", err
	}
	switch b.Metadata[InstantiatingMetadataKey] {
	case to:
		return beads.MetadataCASAlreadyNext, nil
	case from:
		if err := store.SetMetadata(id, InstantiatingMetadataKey, to); err != nil {
			return "", err
		}
		return beads.MetadataCASSwapped, nil
	default:
		return beads.MetadataCASConflict, nil
	}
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
