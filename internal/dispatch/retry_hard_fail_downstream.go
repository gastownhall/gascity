package dispatch

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/molecule"
)

// retryHardFailSkippedCloseReason is stamped on every member closed by an
// unscoped retry step's terminal hard failure. Like
// scopeAbortSkippedCloseReason it is a full sentence: bd's
// validation.on-close=error rejects close reasons shorter than 20 chars.
const retryHardFailSkippedCloseReason = "skipped: an upstream retry step failed terminally (hard_fail)"

// logicalRetryHardFail reports whether b is a graph.v2 retry control that
// failed terminally outside any scope: gc.kind=retry, no gc.scope_ref, not a
// teardown-scoped member, not itself an attempt subject, and carrying
// gc.outcome=fail with gc.final_disposition=hard_fail. It is the shared
// predicate of the control-time downstream skip, the finalize-time failure
// rule, and the finalize-time pending rule (issue #5869).
func logicalRetryHardFail(b beads.Bead) bool {
	if b.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindRetry {
		return false
	}
	if strings.TrimSpace(b.Metadata[beadmeta.ScopeRefMetadataKey]) != "" {
		return false
	}
	if b.Metadata[beadmeta.ScopeRoleMetadataKey] == beadmeta.ScopeRoleTeardown {
		return false
	}
	if isRetryAttemptSubject(b) {
		return false
	}
	return b.Metadata[beadmeta.OutcomeMetadataKey] == beadmeta.OutcomeFail &&
		b.Metadata[beadmeta.FinalDispositionMetadataKey] == beadmeta.DispositionHardFail
}

// retryHardFailTerminalCopy returns control as it will stand once closed with
// closeMetadata, so the shared logicalRetryHardFail predicate can decide the
// downstream skip before any write is made.
func retryHardFailTerminalCopy(control beads.Bead, closeMetadata map[string]string) beads.Bead {
	terminal := control
	terminal.Status = "closed"
	terminal.Metadata = maps.Clone(control.Metadata)
	if terminal.Metadata == nil {
		terminal.Metadata = make(map[string]string, len(closeMetadata))
	}
	maps.Copy(terminal.Metadata, closeMetadata)
	return terminal
}

// skipRetryHardFailDownstream closes the not-yet-closed downstream cone of a
// terminally hard-failing unscoped retry control as skipped, before the
// control's own close is written. Readiness is status-based, so without this
// the control's dependents become ready and run after the retry budget is
// spent, while the workflow-finalize stays blocked behind them and the root
// strands (issue #5869).
//
// The control stays open until the very last write, and every step is safe to
// repeat: after an interruption the control is re-dispatched and re-derives
// the whole sequence against the current store.
//
//  1. nothing to skip (no blocks dependent, or the terminal decision does
//     not match logicalRetryHardFail) → zero reads beyond the dependent
//     probe and zero writes;
//  2. the decision metadata the close will write lands on the still-open
//     control first, so a finalizer dispatched in the fault window sees a
//     decided-but-open control and stays pending instead of closing the
//     root pass;
//  3. the skip set closes in one forced CloseAll, dependents before their
//     blockers, so an interrupted write never leaves a cone member with no
//     open blocker;
//  4. scopes the cone touches settle, so a fully skipped scope's body closes
//     pass and its teardown still runs.
//
// It returns how many members it closed as skipped.
func skipRetryHardFailDownstream(store beads.GraphStore, control beads.Bead, closeMetadata map[string]string, opts ProcessOptions) (int, error) {
	if !logicalRetryHardFail(retryHardFailTerminalCopy(control, closeMetadata)) {
		return 0, nil
	}
	dependents, err := store.DepList(control.ID, "up")
	if err != nil {
		return 0, fmt.Errorf("%s: listing dependents for downstream skip: %w", control.ID, err)
	}
	if len(dependents) == 0 {
		return 0, nil
	}
	rootID := strings.TrimSpace(control.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" {
		// Without a root there is no member view to walk; close exactly as
		// today rather than guessing at edges that leave the root's tier.
		return 0, nil
	}
	members, err := beads.DirectMembers(store, rootID)
	if err != nil {
		return 0, fmt.Errorf("%s: listing root members for downstream skip: %w", control.ID, err)
	}
	memberByID := make(map[string]beads.Bead, len(members))
	memberIDs := make([]string, 0, len(members))
	for _, member := range members {
		memberByID[member.ID] = member
		memberIDs = append(memberIDs, member.ID)
	}
	depsByID, err := loadDownDepsForScopeSkip(store, memberIDs)
	if err != nil {
		return 0, fmt.Errorf("%s: loading member deps for downstream skip: %w", control.ID, err)
	}

	// dependentsOf[id] holds the same-root members that block on id, the
	// inverted blocks edges the cone walk follows.
	dependentsOf := make(map[string][]string, len(members))
	for _, id := range memberIDs {
		for _, dep := range depsByID[id] {
			if dep.Type != "blocks" {
				continue
			}
			if _, ok := memberByID[dep.DependsOnID]; !ok {
				continue
			}
			dependentsOf[dep.DependsOnID] = append(dependentsOf[dep.DependsOnID], id)
		}
	}
	for _, ids := range dependentsOf {
		slices.Sort(ids)
	}

	// Breadth-first from the control through every status, so a re-run after
	// a partial skip still reaches the rest of the cone through closed
	// intermediates. The walk never expands through the workflow-finalize or
	// the root: the finalizer owns the root's settle, and the root is not
	// workflow work.
	cone := make([]beads.Bead, 0, len(members))
	visited := map[string]struct{}{control.ID: {}}
	queue := []string{control.ID}
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		for _, dependent := range dependentsOf[node] {
			if _, ok := visited[dependent]; ok {
				continue
			}
			visited[dependent] = struct{}{}
			member := memberByID[dependent]
			if dependent == rootID || member.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflowFinalize {
				continue
			}
			cone = append(cone, member)
			queue = append(queue, dependent)
		}
	}

	// The skip set: cone members that are not closed. Teardown work is
	// excluded — it runs after the root settles by contract — along with
	// spec sidecars, scope bodies (scope settlement closes those), and
	// controller-owned rows. Downstream controls and their attempts are
	// included: an unspawned fanout or check left open would only be
	// dispatched later and quarantined.
	teardownExcluded := molecule.TeardownTailExclusionFromMembers(members)
	var skipIDs []string
	for _, member := range cone {
		if member.Status == "closed" {
			continue
		}
		switch member.Metadata[beadmeta.KindMetadataKey] {
		case beadmeta.KindSpec:
			continue
		case beadmeta.KindScope:
			if member.Metadata[beadmeta.ScopeRoleMetadataKey] == beadmeta.ScopeRoleBody {
				continue
			}
		}
		if teardownExcluded(member) || coordclass.ControllerOwned(member) {
			continue
		}
		skipIDs = append(skipIDs, member.ID)
	}
	// A scope settles through a terminal representative: a member this run
	// is about to close, or one an earlier interrupted run already closed
	// with this skip's outcome (the re-entry after a crash between the
	// CloseAll and the settle finds every cone member closed and must still
	// settle). Open members that are not being skipped — a scope's teardown
	// tail — cannot represent the scope here: settling through an open
	// member would be a lie about its terminal state.
	skipIDSet := make(map[string]struct{}, len(skipIDs))
	for _, id := range skipIDs {
		skipIDSet[id] = struct{}{}
	}
	scopeRep := make(map[string]beads.Bead)
	for _, member := range cone {
		ref := strings.TrimSpace(member.Metadata[beadmeta.ScopeRefMetadataKey])
		if ref == "" {
			continue
		}
		if _, ok := scopeRep[ref]; ok {
			continue
		}
		_, justClosed := skipIDSet[member.ID]
		alreadySkipped := member.Status == "closed" &&
			member.Metadata[beadmeta.OutcomeMetadataKey] == beadmeta.OutcomeSkipped &&
			member.Metadata["close_reason"] == retryHardFailSkippedCloseReason
		if justClosed || alreadySkipped {
			scopeRep[ref] = member
		}
	}
	if len(skipIDs) == 0 && len(scopeRep) == 0 {
		return 0, nil
	}

	skipMetadata := map[string]string{
		beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped,
		"close_reason":              retryHardFailSkippedCloseReason,
	}

	var ordered []string
	closed := 0
	if len(skipIDs) > 0 {
		// The decision first, on the still-open control: nothing becomes
		// ready (the control was already dispatching), and a finalizer
		// reading the root view in the fault window sees a decided-but-open
		// control. Writing the exact map the close writes keeps a re-entry
		// idempotent — the attempt log's append replaces an identical last
		// entry rather than duplicating it.
		if err := store.SetMetadataBatch(control.ID, closeMetadata); err != nil {
			return 0, fmt.Errorf("%s: recording hard-fail decision before downstream skip: %w", control.ID, err)
		}

		// Dependents first, the reverse of closeorder.Order's
		// blocker-first, so an interrupted batch never closes a blocker
		// while its cone dependent is still open and ready.
		ordered = dependentsFirstOrder(skipIDs, depsByID)
		closed, err = store.CloseAll(ordered, skipMetadata)
		if err != nil {
			return closed, fmt.Errorf("%s: closing downstream cone as skipped: %w", control.ID, err)
		}
		for _, id := range ordered {
			member := memberByID[id]
			row := beads.UpdatedRow{Status: "closed", Metadata: maps.Clone(member.Metadata)}
			if row.Metadata == nil {
				row.Metadata = make(map[string]string, len(skipMetadata))
			}
			maps.Copy(row.Metadata, skipMetadata)
			noteWrite(opts, id, row)
		}
	}

	// Settle every scope the cone touched. A fully skipped scope closes its
	// body pass, so its teardown still runs; a partly downstream scope keeps
	// its body open until its other members settle. The representative is
	// its terminal row — the one the CloseAll just wrote, or the one the
	// earlier run wrote — and the settle takes the closing-member state so
	// the body close is forced: the body can still be blocked by this
	// control, which closes last. A re-run after an interrupted settle
	// short-circuits on the already-closed body.
	skipped := closed
	for _, scopeRef := range slices.Sorted(maps.Keys(scopeRep)) {
		terminal := scopeRep[scopeRef]
		if _, justClosed := skipIDSet[terminal.ID]; justClosed && terminal.Status != "closed" {
			terminal.Status = "closed"
			terminal.Metadata = maps.Clone(memberByID[terminal.ID].Metadata)
			if terminal.Metadata == nil {
				terminal.Metadata = make(map[string]string, len(skipMetadata))
			}
			maps.Copy(terminal.Metadata, skipMetadata)
		}
		scopeResult, err := reconcileScopeForTerminalMember(store, terminal, opts, scopeMemberClosing)
		if err != nil {
			return skipped, fmt.Errorf("%s: settling scope %s after downstream skip: %w", control.ID, scopeRef, err)
		}
		skipped += scopeResult.Skipped
	}

	opts.tracef("skip-downstream control=%s root=%s cone=%d skipped=%d scopes=%d",
		control.ID, rootID, len(cone), closed, len(scopeRep))
	return skipped, nil
}

// dependentsFirstOrder orders ids so every member appears before the members
// it blocks, the inverse of closeorder.Order's blocker-first order. The
// caller passes the down-deps it already loaded: a member is placeable once
// every in-set member that blocks on it is placed, ties go in id order, and a
// blocks cycle falls back to the remaining ids sorted rather than looping
// forever.
func dependentsFirstOrder(ids []string, depsByID map[string][]beads.Dep) []string {
	inSet := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		inSet[id] = struct{}{}
	}
	// remaining[id] = how many of id's in-set dependents are not placed yet.
	remaining := make(map[string]int, len(ids))
	for _, id := range ids {
		for _, dep := range depsByID[id] {
			if dep.Type != "blocks" {
				continue
			}
			if _, ok := inSet[dep.DependsOnID]; ok {
				remaining[dep.DependsOnID]++
			}
		}
	}
	ordered := make([]string, 0, len(ids))
	placed := make(map[string]struct{}, len(ids))
	sortedIDs := slices.Sorted(maps.Keys(inSet))
	for len(ordered) < len(ids) {
		progressed := false
		for _, id := range sortedIDs {
			if _, ok := placed[id]; ok || remaining[id] > 0 {
				continue
			}
			placed[id] = struct{}{}
			ordered = append(ordered, id)
			progressed = true
			// Placing id releases every in-set blocker it depends on: id was
			// one of their dependents.
			for _, dep := range depsByID[id] {
				if dep.Type != "blocks" {
					continue
				}
				if _, ok := inSet[dep.DependsOnID]; ok {
					remaining[dep.DependsOnID]--
				}
			}
		}
		if !progressed {
			for _, id := range sortedIDs {
				if _, ok := placed[id]; !ok {
					placed[id] = struct{}{}
					ordered = append(ordered, id)
				}
			}
		}
	}
	return ordered
}
