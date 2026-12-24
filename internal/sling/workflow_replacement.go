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

// retireConvoyFirstWorkflows retires, for a forced relaunch of formulaName on
// beadID, the live same-formula convoy-first roots it supersedes, refusing
// while a worker holds a step of any of them (convoyFirstReplacementRoots,
// retireSupersededWorkflows). Without force it retires nothing.
func retireConvoyFirstWorkflows(deps SlingDeps, beadID, formulaName string, force bool) ([]supersededWorkflow, error) {
	if !force {
		return nil, nil
	}
	roots, err := convoyFirstReplacementRoots(deps, beadID, formulaName)
	if err != nil {
		return nil, err
	}
	return retireSupersededWorkflows(deps.GraphStore, beadID, roots)
}

// retireSupersededWorkflows closes the subtree of each root a forced relaunch
// on beadID supersedes through the fenced close closeReplacedGraphV2Root runs:
// a worker that holds or claims one of its steps meanwhile refuses the
// relaunch. It runs before the replacement is minted, as the root-key
// replacement does (materializeCompiledSlingFormula): a minted replacement's
// steps are routed and claimable at once, so a refusal after the mint could
// only abandon a replacement a worker may already be running. Any refusal or
// failure restores what was retired, so the originals stay live.
func retireSupersededWorkflows(store beads.GraphStore, beadID string, roots []beads.Bead) ([]supersededWorkflow, error) {
	var retired []supersededWorkflow
	for _, root := range roots {
		snapshots, err := closeReplacedGraphV2Root(store, beadID, root.ID)
		if err != nil {
			return nil, errors.Join(err, restoreSupersededWorkflows(store, retired))
		}
		retired = append(retired, supersededWorkflow{root: root, snapshots: snapshots})
	}
	return retired, nil
}

// restoreSupersededWorkflows restores each workflow a forced relaunch retired
// to the state its retirement found it in.
func restoreSupersededWorkflows(store beads.GraphStore, retired []supersededWorkflow) error {
	var errs []error
	for _, s := range retired {
		if err := restoreInCloseOrder(beads.GraphMolecule(store), s.snapshots); err != nil {
			errs = append(errs, fmt.Errorf("restore superseded workflow %s: %w", s.root.ID, err))
		}
	}
	return errors.Join(errs...)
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
// so no worker claims a fenced member. Nor does the controller's dead-assignee
// sweep release one as a dead pool assignee's claim
// (IsWorkflowReplacementFence).
func workflowReplacementFence(rootID string) string {
	return workflowReplacementFencePrefix + rootID
}

// IsWorkflowReplacementFence reports whether assignee is a forced
// replacement's fence (workflowReplacementFence) rather than a session. A
// fenced member stays assigned so until the replacement closes it or its
// rollback releases the fence; a rollback that cannot restore every member it
// closed leaves the fences on purpose, so no step is claimed while a blocker
// of it may still be closed. A release that reads an assignee no session
// answers to as dead must leave such a member alone.
func IsWorkflowReplacementFence(assignee string) bool {
	return strings.HasPrefix(strings.TrimSpace(assignee), workflowReplacementFencePrefix)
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
// (rollbackFencedClose), a close that failed without a verdict included: it
// may have committed, so the rollback reads that member again. It returns
// the snapshots of the members it closed, as they were before the fence,
// which a later rollback restores. A member it closed keeps the fence as its
// assignee.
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
	done := fencedClose{rootID: rootID, fence: workflowReplacementFence(rootID), ids: ids, fenced: make(map[string]sourceworkflow.WorkflowBeadSnapshot, len(ids))}
	for _, id := range ids {
		if id == rootID {
			continue
		}
		snapshot, attempted, err := fenceMember(store, writer, id, done.fence)
		if attempted {
			done.fenced[id] = snapshot
		}
		if err != nil {
			return nil, errors.Join(attributeReplacementRefusal(err, inputID, rootID), rollbackFencedClose(store, writer, done))
		}
	}
	for _, id := range ids {
		snapshot, outcome, err := closeMemberFenced(store, writer, id, id == rootID)
		if before, ok := done.fenced[id]; ok && snapshot.Assignee == done.fence {
			snapshot.Assignee = before.Assignee
		}
		switch outcome {
		case memberClosed:
			delete(done.fenced, id)
			done.closed = append(done.closed, snapshot)
		case memberCloseUnsure:
			done.unsure = &snapshot
		}
		if err != nil {
			return nil, errors.Join(attributeReplacementRefusal(err, inputID, rootID), rollbackFencedClose(store, writer, done))
		}
	}
	return done.closed, nil
}

// fencedClose is what a closeWorkflowSubtreeFenced of rootID did before it
// was refused or failed, which rollbackFencedClose undoes. Each snapshot is
// the member as it was before its fence.
type fencedClose struct {
	rootID, fence string
	// ids is every member, in close order, the root last.
	ids []string
	// fenced holds, by ID, each member the fence may have landed on and no
	// close has yet.
	fenced map[string]sourceworkflow.WorkflowBeadSnapshot
	// closed holds the members it closed, in close order.
	closed []sourceworkflow.WorkflowBeadSnapshot
	// unsure is the member whose close was written and failed without a
	// verdict, if any: the close may have committed.
	unsure *sourceworkflow.WorkflowBeadSnapshot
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
// then releases the fence on every member it fenced and did not close. A
// member whose close failed without a verdict is read again first: closed
// by this replacement (closedByReplacement), it is restored after the others;
// still open, its fence is released with theirs.
//
// The order keeps a fenced step unclaimable until its blockers are open
// again: a blocker restored after the release would leave the step ready, so
// a worker could claim it before its blocker reopened. For the same reason the
// fences stay, and the error names them, while a member the replacement
// closed is still closed, or may be: a restore that fails stops there, and a
// close the read cannot settle restores nothing past it. It restores only what
// the close did: a member it never closed or fenced may be a worker's claim.
func rollbackFencedClose(store beads.MoleculeTarget, writer beads.ConditionalWriter, done fencedClose) error {
	if done.unsure != nil {
		landed, err := closedByReplacement(store, done.rootID, done.fence, done.unsure.ID)
		switch {
		case err != nil:
			return errors.Join(err, restoreInCloseOrder(store, done.closed), fencesLeft(done))
		case landed:
			delete(done.fenced, done.unsure.ID)
			done.closed = append(done.closed, *done.unsure)
		}
	}
	if err := restoreInCloseOrder(store, done.closed); err != nil {
		return errors.Join(err, fencesLeft(done))
	}
	var errs []error
	for _, id := range done.ids {
		if snapshot, ok := done.fenced[id]; ok {
			errs = append(errs, releaseFence(store, writer, done.fence, snapshot))
		}
	}
	return errors.Join(errs...)
}

// closedByReplacement reads member id again after its close failed without a
// verdict, and reports whether that close committed: the member is closed
// and still carries the fence, or it is the workflow root, which no fence
// guards and nothing else closes while its members are fenced. A member gone or
// still open was not closed. An error is a read that could not settle it.
func closedByReplacement(store beads.MoleculeTarget, rootID, fence, id string) (bool, error) {
	b, err := beads.LiveFor(store).Get(id)
	switch {
	case errors.Is(err, beads.ErrNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("re-reading %s after its close failed: %w", id, err)
	}
	return b.Status == "closed" && (id == rootID || b.Assignee == fence), nil
}

// restoreInCloseOrder reopens closed, the members a refused replacement
// closed, from their snapshots in close order. It stops at the first restore
// that fails: a member after it may be a step it blocks, which reopened would
// be ready to claim while its blocker stays closed.
func restoreInCloseOrder(store beads.MoleculeTarget, closed []sourceworkflow.WorkflowBeadSnapshot) error {
	for i := range closed {
		if err := sourceworkflow.RestoreWorkflowBeads(store, closed[i:i+1]); err != nil {
			return fmt.Errorf("restoring the members the replacement closed stopped at %s: %w", closed[i].ID, err)
		}
	}
	return nil
}

// fencesLeft reports the members a rollback leaves fenced, or nil when it
// leaves none: each keeps the replacement fence as its assignee, which no
// worker claims, until the same forced relaunch runs again or an operator
// reopens it.
func fencesLeft(done fencedClose) error {
	var left []string
	for _, id := range done.ids {
		if _, ok := done.fenced[id]; ok {
			left = append(left, id)
		}
	}
	if len(left) == 0 {
		return nil
	}
	return fmt.Errorf("left %s assigned to %s, so none is claimed while a member the replacement closed may still be closed: run the same sling --force again, or reopen each closed member and release each of these with `gc bd update <step> --assignee \"\"`",
		strings.Join(left, ", "), done.fence)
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

// memberClose is how closeMemberFenced left one member.
type memberClose int

const (
	// memberOpen: no close committed. The member was gone or closed
	// already, a worker held it, or its close was refused or never written.
	memberOpen memberClose = iota
	// memberClosed: the close committed.
	memberClosed
	// memberCloseUnsure: the close was written and failed without a
	// verdict. A transport failure reads the same whether the store
	// committed the close before it or not, so the rollback reads the member
	// again (closedByReplacement).
	memberCloseUnsure
)

// closeMemberFenced closes one member closeWorkflowSubtreeFenced reached, at
// the revision of a live read that found it open and unheld; root is the
// workflow root, which no worker claims. A member gone or already closed is
// left alone. Unless outcome is memberOpen, snapshot is the member as that
// read found it. A close that landed but whose outcome stamp failed is
// memberClosed with the error.
func closeMemberFenced(store beads.MoleculeTarget, writer beads.ConditionalWriter, id string, root bool) (snapshot sourceworkflow.WorkflowBeadSnapshot, outcome memberClose, err error) {
	landed := false
	read, wrote, err := writeAtLiveRevision(store, id, "closing", unheldMember(root), func(b beads.Bead) error {
		var closeErr error
		landed, closeErr = closeAtRevision(store, writer, b)
		return closeErr
	})
	switch {
	case landed:
		return workflowBeadSnapshot(read), memberClosed, err
	case beads.IsConditionalWriteUnsupported(err):
		return snapshot, memberOpen, &WorkflowReplacementUnfencedError{Err: err}
	case wrote && err != nil:
		return workflowBeadSnapshot(read), memberCloseUnsure, err
	}
	return snapshot, memberOpen, err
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
// that the close itself committed; a close error with landed false may still
// have committed (memberCloseUnsure).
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

// abandonReplacement closes replacementID, a forced relaunch's replacement on
// inputID that failed after it was minted, and once it is closed runs
// restore, which brings back what the replacement superseded. The
// replacement's steps were routed and claimable from the moment it was
// minted, so it closes through the fenced close: a step a worker took is
// never closed under it while a restored original runs the same input again.
// A replacement the fenced close refuses, or fails to close, is left live
// with nothing restored, so either the replacement alone stays live or the
// originals do.
//
// The launch's own failure is the caller's error. Why the replacement stayed
// is reported in words, without the close's error types, so the launch never
// reads as one refused for a held or unfenceable workflow (a 409).
func abandonReplacement(store beads.GraphStore, inputID, replacementID string, restore func() error) error {
	_, err := closeWorkflowSubtreeFenced(beads.GraphMolecule(store), inputID, replacementID)
	var held *WorkflowReplacementHeldError
	switch {
	case errors.As(err, &held):
		return fmt.Errorf("left replacement workflow %s on %s live, and what it superseded retired: a worker holds its step(s) %s", replacementID, inputID, strings.Join(held.HeldSteps, ", "))
	case err != nil:
		return fmt.Errorf("left replacement workflow %s on %s live, and what it superseded retired: closing it failed: %v", replacementID, inputID, err) //nolint:errorlint // reported, not wrapped: the launch's failure is the error's type
	}
	return restore()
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
