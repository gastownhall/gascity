package sling

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// WorkflowReplacementHeldError reports a forced relaunch refused because a
// worker holds a step of the live root it would supersede: closing that root
// would close held work, and launching beside it would start a second
// executor for the same input. A claim that lands before the replacement
// fences the step refuses it the same way (closeWorkflowSubtreeFenced).
type WorkflowReplacementHeldError struct {
	BeadID     string
	WorkflowID string
	HeldSteps  []string
}

func (e *WorkflowReplacementHeldError) Error() string {
	return fmt.Sprintf("cannot replace workflow %s on %s: step(s) %s held by a worker; let them finish before --force. If a step is stale (its worker is gone), release it with `gc bd update <step> --status open --assignee \"\"`, then sling again",
		e.WorkflowID, e.BeadID, strings.Join(e.HeldSteps, ", "))
}

// WorkflowReplacementUnfencedError reports a forced relaunch refused because
// the store holding the live root it would supersede cannot close that root's
// steps conditionally: a step a worker claims between the replacement's last
// read and its close would be closed under the worker, so the root is not
// replaced at all (#8707). Close the old workflow yourself (gc convoy
// delete) once nothing runs it, then sling again.
type WorkflowReplacementUnfencedError struct {
	BeadID     string
	WorkflowID string
	Err        error
}

func (e *WorkflowReplacementUnfencedError) Error() string {
	return fmt.Sprintf("cannot replace workflow %s on %s: its store cannot close the workflow's steps conditionally, so a step claimed meanwhile could be closed under its worker (%v); once nothing runs it, close it with `gc convoy delete %s --force`, then sling again",
		e.WorkflowID, e.BeadID, e.Err, e.WorkflowID)
}

func (e *WorkflowReplacementUnfencedError) Unwrap() error { return e.Err }

// supersededWorkflow is a live convoy-first root a forced relaunch replaces,
// with the open members closed when it was retired (for rollback).
type supersededWorkflow struct {
	root      beads.Bead
	snapshots []sourceworkflow.WorkflowBeadSnapshot
}

// heldWorkflowSteps returns the members of rootID's subtree, the root aside,
// that a worker holds (in_progress or hooked).
func heldWorkflowSteps(store beads.MoleculeTarget, rootID string) ([]string, error) {
	subtree, err := molecule.ListSubtree(store, rootID)
	if err != nil {
		return nil, err
	}
	var held []string
	for _, b := range subtree {
		if b.ID != rootID && workerHolds(b) {
			held = append(held, b.ID)
		}
	}
	return held, nil
}

// workerHolds reports whether a worker holds b: it is in_progress or hooked.
func workerHolds(b beads.Bead) bool {
	return b.Status == "in_progress" || b.Status == "hooked"
}

// refuseHeldReplacement returns a *WorkflowReplacementHeldError when a worker
// holds a step of rootID, and an *AttachmentProbeError when its subtree cannot
// be read: neither leaves the root safe to supersede, and an unreadable
// subtree is a store fault a retry can clear.
func refuseHeldReplacement(store beads.MoleculeTarget, beadID, rootID string) error {
	held, err := heldWorkflowSteps(store, rootID)
	if err != nil {
		return &AttachmentProbeError{BeadID: beadID, Err: fmt.Errorf("reading the subtree of workflow %s before replacing it: %w", rootID, err)}
	}
	if len(held) > 0 {
		return &WorkflowReplacementHeldError{BeadID: beadID, WorkflowID: rootID, HeldSteps: held}
	}
	return nil
}

// convoyFirstReplacementRoots returns the live same-formula convoy-first
// roots a forced relaunch of formulaName on beadID replaces, refusing when
// any of them holds a step or cannot be read. A convoy-first root is keyed on
// the synthetic input convoy its own launch minted, so the root-key
// replacement never finds it; this is its replacement edge.
func convoyFirstReplacementRoots(deps SlingDeps, beadID, formulaName string) ([]beads.Bead, error) {
	roots, err := liveConvoyTrackedWorkflowRoots(deps.Store, deps.GraphStore, beadID, formulaName)
	if err != nil {
		return nil, fmt.Errorf("list convoy-tracked live workflows for %s: %w", beadID, err)
	}
	for _, root := range roots {
		if err := refuseHeldReplacement(beads.GraphMolecule(deps.GraphStore), beadID, root.ID); err != nil {
			return nil, err
		}
	}
	return roots, nil
}

// retireSupersededWorkflows closes the subtree of each root replacementID
// supersedes, after the replacement was minted, through the fenced close
// closeReplacedGraphV2Root runs: a worker that holds or claims one of its
// steps meanwhile refuses the replacement. Any refusal or failure closes the
// unstarted replacement and restores what was retired, so either the
// replacement alone stays live or the originals do.
func retireSupersededWorkflows(store beads.GraphStore, beadID, replacementID string, roots []beads.Bead) ([]supersededWorkflow, error) {
	var retired []supersededWorkflow
	for _, root := range roots {
		snapshots, err := closeReplacedGraphV2Root(store, beadID, root.ID)
		if err != nil {
			return nil, errors.Join(err, abandonReplacement(store, replacementID, retired))
		}
		retired = append(retired, supersededWorkflow{root: root, snapshots: snapshots})
	}
	return retired, nil
}

// fencedWriteAttempts bounds how often a fenced write of one member (its
// replacement fence, its close, or the fence's release) reads the member again
// after the write was refused because its revision moved.
const fencedWriteAttempts = 3

// workflowReplacementFencePrefix starts the assignee a forced replacement
// fences a superseded workflow's members with (workflowReplacementFence).
const workflowReplacementFencePrefix = "gc-replacing:"

// workflowReplacementFence is the assignee closeWorkflowSubtreeFenced gives
// each member of rootID it is about to close. It names no session, and a
// claim takes a bead only while it is unassigned or already the claimant's,
// so no worker claims a fenced member.
func workflowReplacementFence(rootID string) string {
	return workflowReplacementFencePrefix + rootID
}

// closeWorkflowSubtreeFenced closes rootID's open workflow members for a
// forced replacement: CloseWorkflowSubtree's members, in its order (deepest
// first, blockers before what they block), with its outcome and close reason,
// and the root last, so a refusal on the way leaves the root open.
//
// Before it closes anything it fences every member but the root, which no
// worker claims: each is assigned to workflowReplacementFence at the revision
// of a live read that found it open and unheld. That fence is the exclusion
// with a worker's claim. A claim that lands first moves the revision, so the
// fence is refused and the member is read again, held this time; once the
// fence lands, no claim can take the member. The fence has to be on every
// member before the first close, because closing a blocker makes the steps it
// blocks ready: without it a worker could claim one of those, and a refusal
// would then reopen its blocker under the running step. Each member is then
// closed at the revision of a live read that found it unheld, so a write that
// bypassed the fence still refuses the close instead of being closed under.
//
// It refuses, closing nothing, when a worker holds any member of rootID's
// subtree, and returns a *WorkflowReplacementUnfencedError when the store
// cannot fence. A refusal or failure undoes what it did
// (rollbackFencedClose). It returns the snapshots of the members it closed, as
// they were before the fence, which a later rollback restores. A member it
// closed keeps the fence as its assignee.
func closeWorkflowSubtreeFenced(store beads.MoleculeTarget, inputID, rootID string) ([]sourceworkflow.WorkflowBeadSnapshot, error) {
	if err := refuseHeldReplacement(store, inputID, rootID); err != nil {
		return nil, err
	}
	ids, err := sourceworkflow.OrderedOpenWorkflowSubtree(store, rootID)
	if err != nil {
		return nil, &AttachmentProbeError{BeadID: inputID, Err: fmt.Errorf("reading the members of workflow %s before replacing it: %w", rootID, err)}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	// The policy store every production store sits behind embeds the store,
	// so its conditional writer is reached through the resolve target it
	// declares.
	writer, ok := beads.ConditionalWriterForTarget(store)
	if !ok {
		return nil, &WorkflowReplacementUnfencedError{BeadID: inputID, WorkflowID: rootID, Err: beads.ErrConditionalWriteUnsupported}
	}
	ids = rootLast(ids, rootID)
	fence := workflowReplacementFence(rootID)
	fenced := make(map[string]sourceworkflow.WorkflowBeadSnapshot, len(ids))
	for _, id := range ids {
		if id == rootID {
			continue
		}
		snapshot, attempted, err := fenceMember(store, writer, id, fence)
		if attempted {
			fenced[id] = snapshot
		}
		if err != nil {
			return nil, errors.Join(attributeReplacementRefusal(err, inputID, rootID), rollbackFencedClose(store, writer, fence, ids, fenced, nil))
		}
	}
	var closed []sourceworkflow.WorkflowBeadSnapshot
	for _, id := range ids {
		snapshot, landed, err := closeMemberFenced(store, writer, id, id == rootID)
		if landed {
			if before, ok := fenced[id]; ok && snapshot.Assignee == fence {
				snapshot.Assignee = before.Assignee
			}
			delete(fenced, id)
			closed = append(closed, snapshot)
		}
		if err != nil {
			return nil, errors.Join(attributeReplacementRefusal(err, inputID, rootID), rollbackFencedClose(store, writer, fence, ids, fenced, closed))
		}
	}
	return closed, nil
}

// rootLast returns ids with rootID moved to the end. OrderedOpenWorkflowSubtree
// sorts the root after the members parented under it, but a member linked to
// the root by gc.root_bead_id alone, as a graph.v2 recipe's steps are unless
// it declares parent-child deps, sorts by ID beside the root, often after it.
func rootLast(ids []string, rootID string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != rootID {
			out = append(out, id)
		}
	}
	if len(out) < len(ids) {
		out = append(out, rootID)
	}
	return out
}

// attributeReplacementRefusal names inputID and rootID on the held or
// unfenced refusal err carries, and returns err.
func attributeReplacementRefusal(err error, inputID, rootID string) error {
	var held *WorkflowReplacementHeldError
	var unfenced *WorkflowReplacementUnfencedError
	switch {
	case errors.As(err, &held):
		held.BeadID, held.WorkflowID = inputID, rootID
	case errors.As(err, &unfenced):
		unfenced.BeadID, unfenced.WorkflowID = inputID, rootID
	}
	return err
}

// rollbackFencedClose undoes a refused or failed closeWorkflowSubtreeFenced:
// it restores the members it closed, from their snapshots in close order,
// then releases the fence on every member of ids it fenced and did not close.
// The order keeps a fenced step unclaimable until its blockers are open again:
// a blocker restored after the release would leave the step ready, so a
// worker could claim it before its blocker reopened. It restores only what
// the close did: a member it never closed or fenced may be a worker's claim.
func rollbackFencedClose(store beads.MoleculeTarget, writer beads.ConditionalWriter, fence string, ids []string, fenced map[string]sourceworkflow.WorkflowBeadSnapshot, closed []sourceworkflow.WorkflowBeadSnapshot) error {
	errs := []error{sourceworkflow.RestoreWorkflowBeads(store, closed)}
	for _, id := range ids {
		if snapshot, ok := fenced[id]; ok {
			errs = append(errs, releaseFence(store, writer, fence, snapshot))
		}
	}
	return errors.Join(errs...)
}

// fenceMember assigns member id to fence at the revision of a live read that
// found it open and unheld. A member gone or already closed is left alone, and
// a held one refuses the replacement. snapshot is the member as that read
// found it, before the fence. attempted reports that the fence may have
// landed: it did, or its write failed without a verdict, so a rollback has to
// look.
func fenceMember(store beads.MoleculeTarget, writer beads.ConditionalWriter, id, fence string) (snapshot sourceworkflow.WorkflowBeadSnapshot, attempted bool, err error) {
	read, wrote, err := writeAtLiveRevision(store, id, "fencing", unheldMember(false), func(b beads.Bead) error {
		return writer.UpdateIfMatch(b.ID, b.Revision, beads.UpdateOpts{Assignee: &fence})
	})
	switch {
	case beads.IsConditionalWriteUnsupported(err):
		return snapshot, false, &WorkflowReplacementUnfencedError{Err: err}
	case !wrote:
		return snapshot, false, err
	}
	return workflowBeadSnapshot(read), true, err
}

// releaseFence gives a member closeWorkflowSubtreeFenced fenced, and did not
// close, back the assignee snapshot recorded before the fence, while the fence
// is still its assignee: a member whose assignee moved since is no longer the
// replacement's to release.
func releaseFence(store beads.MoleculeTarget, writer beads.ConditionalWriter, fence string, snapshot sourceworkflow.WorkflowBeadSnapshot) error {
	assignee := snapshot.Assignee
	_, _, err := writeAtLiveRevision(store, snapshot.ID, "unfencing", func(b beads.Bead) (bool, error) {
		return b.Assignee == fence, nil
	}, func(b beads.Bead) error {
		return writer.UpdateIfMatch(b.ID, b.Revision, beads.UpdateOpts{Assignee: &assignee})
	})
	return err
}

// closeMemberFenced closes one member closeWorkflowSubtreeFenced reached, at
// the revision of a live read that found it open and unheld; root is the
// workflow root, which no worker claims. A member gone or already closed is
// left alone. landed reports that it closed the member, whose state as that
// read found it snapshot holds; a close that landed but whose outcome stamp
// failed is landed with the error.
func closeMemberFenced(store beads.MoleculeTarget, writer beads.ConditionalWriter, id string, root bool) (snapshot sourceworkflow.WorkflowBeadSnapshot, landed bool, err error) {
	read, _, err := writeAtLiveRevision(store, id, "closing", unheldMember(root), func(b beads.Bead) error {
		var closeErr error
		landed, closeErr = closeAtRevision(store, writer, b)
		return closeErr
	})
	switch {
	case landed:
		return workflowBeadSnapshot(read), true, err
	case beads.IsConditionalWriteUnsupported(err):
		return snapshot, false, &WorkflowReplacementUnfencedError{Err: err}
	}
	return snapshot, false, err
}

// unheldMember is the check a fenced write applies to each read of a member:
// a closed member is left alone, and one a worker holds refuses the
// replacement, unless it is the workflow root, which no worker claims.
func unheldMember(root bool) func(beads.Bead) (bool, error) {
	return func(b beads.Bead) (bool, error) {
		switch {
		case b.Status == "closed":
			return false, nil
		case !root && workerHolds(b):
			return false, &WorkflowReplacementHeldError{HeldSteps: []string{b.ID}}
		}
		return true, nil
	}
}

// writeAtLiveRevision applies write to member id at the revision of a live
// read of it that check accepts: check sees each read, and returns false to
// leave the member alone or an error to refuse it. A member gone is left
// alone. A write refused because the revision moved reads the member again,
// up to fencedWriteAttempts reads. read is the last read, and wrote reports
// that write ran on it with a final result, nil or not.
func writeAtLiveRevision(store beads.MoleculeTarget, id, verb string, check func(beads.Bead) (bool, error), write func(beads.Bead) error) (read beads.Bead, wrote bool, err error) {
	for attempt := 1; ; attempt++ {
		read, err = beads.LiveFor(store).Get(id)
		switch {
		case errors.Is(err, beads.ErrNotFound):
			return beads.Bead{}, false, nil
		case err != nil:
			return beads.Bead{}, false, fmt.Errorf("re-reading %s before %s it: %w", id, verb, err)
		}
		if ok, checkErr := check(read); !ok || checkErr != nil {
			return read, false, checkErr
		}
		err = write(read)
		switch {
		case err == nil:
			return read, true, nil
		case !beads.IsPreconditionFailed(err):
			return read, true, fmt.Errorf("%s %s: %w", verb, id, err)
		case attempt == fencedWriteAttempts:
			return read, false, fmt.Errorf("%s %s: it changed under %d attempts: %w", verb, id, attempt, err)
		}
	}
}

// closeAtRevision closes b at b.Revision with the outcome and close reason
// CloseWorkflowSubtree stamps: together with the close where the store can
// commit them in one write, otherwise stamped once the close landed (a closed
// bead is no longer claimable, so the stamp needs no fence). landed reports
// whether the close itself landed.
func closeAtRevision(store beads.MoleculeTarget, writer beads.ConditionalWriter, b beads.Bead) (landed bool, err error) {
	stamp := map[string]string{
		beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped,
		"close_reason":              sourceworkflow.WorkflowSubtreeClosedReason,
	}
	if closer, ok := beads.As[beads.AtomicConditionalCloser](store); ok {
		if _, err := closer.CloseWithMetadataIfMatch(b.ID, b.Revision, stamp); err != nil {
			return false, err
		}
		return true, nil
	}
	if err := writer.CloseIfMatch(b.ID, b.Revision); err != nil {
		return false, err
	}
	if err := store.SetMetadataBatch(b.ID, stamp); err != nil {
		return true, fmt.Errorf("stamping the outcome of closed %s: %w", b.ID, err)
	}
	return true, nil
}

// workflowBeadSnapshot is b's restorable state, as SnapshotOpenWorkflowBeads
// records it.
func workflowBeadSnapshot(b beads.Bead) sourceworkflow.WorkflowBeadSnapshot {
	return sourceworkflow.WorkflowBeadSnapshot{
		ID:            b.ID,
		Status:        b.Status,
		Assignee:      b.Assignee,
		Outcome:       b.Metadata[beadmeta.OutcomeMetadataKey],
		FailureReason: b.Metadata[beadmeta.FailureReasonMetadataKey],
		CloseReason:   b.Metadata["close_reason"],
	}
}

// abandonReplacement closes the replacement root and restores the roots it
// had superseded.
func abandonReplacement(store beads.GraphStore, replacementID string, retired []supersededWorkflow) error {
	var errs []error
	if _, err := sourceworkflow.CloseWorkflowSubtree(beads.GraphMolecule(store), replacementID); err != nil {
		errs = append(errs, fmt.Errorf("close replacement workflow %s: %w", replacementID, err))
	}
	for _, s := range retired {
		if err := sourceworkflow.RestoreWorkflowBeads(beads.GraphMolecule(store), s.snapshots); err != nil {
			errs = append(errs, fmt.Errorf("restore superseded workflow %s: %w", s.root.ID, err))
		}
	}
	return errors.Join(errs...)
}

// retireSupersededInputConvoys closes the synthetic input convoy each retired
// root's launch minted for targetID (gc.input_convoy_id), once its
// replacement has started: the replacement owns the input now, and an open
// synthetic convoy keeps attracting claims for work nothing will drive. It
// runs only after a successful start because a closed convoy is the one piece
// of old state the graph-only rollback cannot restore. A convoy target is
// never closed: its id is the input itself, not launch bookkeeping, so both
// the gc.synthetic stamp and the target identity are checked. Every load or
// close failure is returned, joined.
func retireSupersededInputConvoys(work beads.WorkStore, targetID string, retired []supersededWorkflow) error {
	if work == (beads.WorkStore{}) {
		return nil
	}
	var errs []error
	for _, s := range retired {
		convoyID := strings.TrimSpace(s.root.Metadata[beadmeta.InputConvoyIDMetadataKey])
		if convoyID == "" || convoyID == targetID {
			continue
		}
		convoy, err := work.Get(convoyID)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			errs = append(errs, fmt.Errorf("loading superseded input convoy %s of %s: %w", convoyID, s.root.ID, err))
			continue
		}
		if convoycore.IsTerminalStatus(convoy.Status) ||
			strings.TrimSpace(convoy.Metadata[beadmeta.SyntheticMetadataKey]) != "true" {
			continue
		}
		if err := work.Close(convoyID); err != nil {
			errs = append(errs, fmt.Errorf("closing superseded input convoy %s of %s: %w", convoyID, s.root.ID, err))
		}
	}
	return errors.Join(errs...)
}
