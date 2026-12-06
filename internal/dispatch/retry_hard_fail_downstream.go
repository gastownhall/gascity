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

// logicalRetryHardFail reports whether b is an unscoped graph.v2 retry control
// that failed terminally: gc.kind=retry, outside any scope and not a teardown
// step, not an attempt, and carrying gc.outcome=fail with
// gc.final_disposition=hard_fail. Such a control fails its workflow. A scoped
// retry fails through its scope's abort instead, and soft_fail closes pass.
func logicalRetryHardFail(b beads.Bead) bool {
	return b.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindRetry &&
		strings.TrimSpace(b.Metadata[beadmeta.ScopeRefMetadataKey]) == "" &&
		b.Metadata[beadmeta.ScopeRoleMetadataKey] != beadmeta.ScopeRoleTeardown &&
		!isRetryAttemptSubject(b) &&
		strings.TrimSpace(b.Metadata[beadmeta.FinalDispositionMetadataKey]) == beadmeta.DispositionHardFail &&
		strings.TrimSpace(b.Metadata[beadmeta.OutcomeMetadataKey]) == beadmeta.OutcomeFail
}

// skipRetryHardFailDownstream runs before an unscoped retry control closes as
// a terminal hard failure. It records the control's final metadata while the
// control is still open, then closes every not-yet-closed member downstream of
// it as skipped and settles the scopes those members belong to. The caller
// closes the control afterwards with the same closeMetadata.
//
// The control stays open until its own close, so its dependents never become
// ready on a failed step, and every write here is safe to repeat: a re-run
// after an interruption walks the cone through every status and skips what is
// left. The workflow-finalize and the root are never expanded, and the
// teardown tail, spec sidecars, scope bodies and controller-owned rows are
// never skipped. It returns the number of members it closed.
func skipRetryHardFailDownstream(store beads.GraphStore, control beads.Bead, closeMetadata map[string]string, opts ProcessOptions) (int, error) {
	decided := control
	decided.Metadata = maps.Clone(control.Metadata)
	if decided.Metadata == nil {
		decided.Metadata = map[string]string{}
	}
	maps.Copy(decided.Metadata, closeMetadata)
	if !logicalRetryHardFail(decided) {
		return 0, nil
	}
	rootID := strings.TrimSpace(control.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" {
		return 0, nil
	}
	dependents, err := store.DepList(control.ID, "up")
	if err != nil {
		return 0, fmt.Errorf("%s: listing dependents of hard-failed retry: %w", control.ID, err)
	}
	hasDownstream, err := hasRetryHardFailDownstream(store, rootID, dependents, opts)
	if err != nil {
		return 0, fmt.Errorf("%s: classifying dependents of hard-failed retry: %w", control.ID, err)
	}
	if !hasDownstream {
		return 0, nil
	}
	return tracePhase(opts, control.ID, "skip-downstream", func() (int, error) {
		return skipRetryHardFailCone(store, control, decided, rootID, closeMetadata, opts)
	})
}

// hasRetryHardFailDownstream reports whether dependents holds a blocks edge
// from a member other than the root or the workflow-finalize, judged from the
// invocation's root view; a dependent the view does not hold counts.
func hasRetryHardFailDownstream(store beads.GraphStore, rootID string, dependents []beads.Dep, opts ProcessOptions) (bool, error) {
	var ids []string
	for _, dep := range dependents {
		if dep.Type == "blocks" {
			ids = append(ids, dep.IssueID)
		}
	}
	if len(ids) == 0 {
		return false, nil
	}
	members, err := rootViewMembers(store, rootID, opts)
	if err != nil {
		return false, err
	}
	kinds := make(map[string]string, len(members))
	for _, member := range members {
		kinds[member.ID] = member.Metadata[beadmeta.KindMetadataKey]
	}
	for _, id := range ids {
		kind, inView := kinds[id]
		if !inView || (id != rootID && kind != beadmeta.KindWorkflowFinalize) {
			return true, nil
		}
	}
	return false, nil
}

// skipRetryHardFailCone collects the downstream cone of control, records the
// control's final metadata, skips the cone's open members dependents first,
// and settles the scopes the cone touches.
func skipRetryHardFailCone(store beads.GraphStore, control, decided beads.Bead, rootID string, closeMetadata map[string]string, opts ProcessOptions) (int, error) {
	members, err := beads.DirectMembers(store, rootID)
	if err != nil {
		return 0, fmt.Errorf("%s: listing workflow members: %w", control.ID, err)
	}
	byID := make(map[string]beads.Bead, len(members))
	ids := make([]string, 0, len(members))
	for _, member := range members {
		byID[member.ID] = member
		ids = append(ids, member.ID)
	}
	depsByID, err := loadDownDepsForScopeSkip(store, ids)
	if err != nil {
		return 0, fmt.Errorf("%s: loading workflow edges: %w", control.ID, err)
	}
	dependentsOf := make(map[string][]string)
	for _, id := range ids {
		for _, dep := range depsByID[id] {
			if dep.Type != "blocks" {
				continue
			}
			if _, sameRoot := byID[dep.DependsOnID]; !sameRoot {
				continue
			}
			dependentsOf[dep.DependsOnID] = append(dependentsOf[dep.DependsOnID], id)
		}
	}
	for id := range dependentsOf {
		slices.Sort(dependentsOf[id])
	}

	cone := retryHardFailCone(control.ID, rootID, byID, dependentsOf)
	isTeardownTail := molecule.TeardownTailExclusionFromMembers(members)
	skip := make(map[string]bool)
	for _, id := range cone {
		member := byID[id]
		if member.Status == "closed" || isTeardownTail(member) || coordclass.ControllerOwned(member) {
			continue
		}
		switch member.Metadata[beadmeta.KindMetadataKey] {
		case beadmeta.KindSpec, beadmeta.KindScope:
			continue
		}
		skip[id] = true
	}

	skipped := 0
	if len(skip) > 0 {
		if err := store.SetMetadataBatch(control.ID, closeMetadata); err != nil {
			return 0, fmt.Errorf("%s: recording hard-fail disposition: %w", control.ID, err)
		}
		noteWrite(opts, control.ID, beads.UpdatedRow{Status: control.Status, Metadata: decided.Metadata})
		order := dependentsFirst(skip, dependentsOf)
		skipMetadata := retryHardFailSkipMetadata()
		closed, err := store.CloseAll(order, skipMetadata)
		if err != nil {
			return closed, fmt.Errorf("%s: skipping downstream of hard-failed retry %v: %w", control.ID, order, err)
		}
		skipped = closed
		for _, id := range order {
			row := maps.Clone(byID[id].Metadata)
			if row == nil {
				row = map[string]string{}
			}
			maps.Copy(row, skipMetadata)
			noteWrite(opts, id, beads.UpdatedRow{Status: "closed", Metadata: row})
		}
	}

	scopeSkipped, err := settleRetryHardFailScopes(store, rootID, members, cone, byID, skip, opts)
	if err != nil {
		return skipped, fmt.Errorf("%s: settling scopes downstream of hard-failed retry: %w", control.ID, err)
	}
	return skipped + scopeSkipped, nil
}

// retryHardFailCone returns the members reachable from controlID along
// dependent edges, in breadth-first order, never entering the root or the
// workflow-finalize.
func retryHardFailCone(controlID, rootID string, byID map[string]beads.Bead, dependentsOf map[string][]string) []string {
	visited := map[string]bool{controlID: true}
	queue := []string{controlID}
	var cone []string
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, dependent := range dependentsOf[id] {
			if visited[dependent] {
				continue
			}
			visited[dependent] = true
			if dependent == rootID || byID[dependent].Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflowFinalize {
				continue
			}
			cone = append(cone, dependent)
			queue = append(queue, dependent)
		}
	}
	return cone
}

// dependentsFirst orders ids so every member comes before the members it
// depends on, so an interrupted close never leaves a skipped member's
// dependent open with no open blocker.
func dependentsFirst(ids map[string]bool, dependentsOf map[string][]string) []string {
	starts := make([]string, 0, len(ids))
	for id := range ids {
		starts = append(starts, id)
	}
	slices.Sort(starts)
	visited := make(map[string]bool, len(ids))
	order := make([]string, 0, len(ids))
	var visit func(id string)
	visit = func(id string) {
		if visited[id] {
			return
		}
		visited[id] = true
		for _, dependent := range dependentsOf[id] {
			if ids[dependent] {
				visit(dependent)
			}
		}
		order = append(order, id)
	}
	for _, id := range starts {
		visit(id)
	}
	return order
}

// retryHardFailSkipMetadata is the metadata the downstream skip closes each
// cone member with.
func retryHardFailSkipMetadata() map[string]string {
	return map[string]string{
		beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped,
		"close_reason":              retryHardFailSkippedCloseReason,
	}
}

// settleRetryHardFailScopes reconciles every scope a closed cone member
// belongs to, then every enclosing scope of a body that closed, until a pass
// settles nothing new. A scope whose members all closed settles its body (pass
// when none failed), so its teardown still runs; a scope with an independent
// member still running stays open until that member settles.
//
// Each scope settles from its terminal representative in the closing-member
// state: a cone member just skipped (or closed before this run), or a closed
// inner body. The body close is therefore forced, because a body can still be
// blocked by the open control, which closes last and bd refuses an unforced
// close of a blocked bead; and a body an interrupted earlier run already
// closed short-circuits instead of being settled again.
func settleRetryHardFailScopes(store beads.GraphStore, rootID string, members []beads.Bead, cone []string, byID map[string]beads.Bead, skipped map[string]bool, opts ProcessOptions) (int, error) {
	pending := make(map[string]beads.Bead)
	for _, id := range cone {
		member := byID[id]
		scopeRef := strings.TrimSpace(member.Metadata[beadmeta.ScopeRefMetadataKey])
		if scopeRef == "" || member.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindScope {
			continue
		}
		if _, seen := pending[scopeRef]; seen {
			continue
		}
		terminal, ok := retryHardFailTerminalMember(member, skipped[id])
		if !ok {
			continue
		}
		pending[scopeRef] = terminal
	}
	settled := make(map[string]bool)
	skippedCount := 0
	for len(pending) > 0 {
		refs := slices.Sorted(maps.Keys(pending))
		next := make(map[string]beads.Bead)
		for _, scopeRef := range refs {
			settled[scopeRef] = true
			result, err := reconcileScopeForTerminalMember(store, pending[scopeRef], opts, scopeMemberClosing)
			if err != nil {
				return skippedCount, fmt.Errorf("scope %q: %w", scopeRef, err)
			}
			skippedCount += result.Skipped
			body, ok, err := closedScopeBody(store, members, rootID, scopeRef)
			if err != nil {
				return skippedCount, err
			}
			if !ok {
				continue
			}
			enclosing := strings.TrimSpace(body.Metadata[beadmeta.ScopeRefMetadataKey])
			if enclosing != "" && !settled[enclosing] {
				if _, queued := next[enclosing]; !queued {
					next[enclosing] = body
				}
			}
		}
		pending = next
	}
	return skippedCount, nil
}

// retryHardFailTerminalMember returns member as it stands after the downstream
// skip: closed with the skip metadata when this run skipped it, or as read
// when it was already closed. A member still open (one the skip spares) is no
// terminal representative.
func retryHardFailTerminalMember(member beads.Bead, justSkipped bool) (beads.Bead, bool) {
	if !justSkipped {
		return member, member.Status == "closed"
	}
	terminal := member
	terminal.Status = "closed"
	terminal.Metadata = maps.Clone(member.Metadata)
	if terminal.Metadata == nil {
		terminal.Metadata = map[string]string{}
	}
	maps.Copy(terminal.Metadata, retryHardFailSkipMetadata())
	return terminal, true
}

// closedScopeBody returns the live body of scopeRef, resolved among the
// workflow members as scope reconciliation resolves it, when it is closed.
func closedScopeBody(store beads.GraphStore, members []beads.Bead, rootID, scopeRef string) (beads.Bead, bool, error) {
	member, ok := viewScopeBody(members, rootID, scopeRef)
	if !ok {
		return beads.Bead{}, false, nil
	}
	body, err := store.Get(member.ID)
	if err != nil {
		return beads.Bead{}, false, fmt.Errorf("reading scope body %s: %w", member.ID, err)
	}
	return body, body.Status == "closed", nil
}
