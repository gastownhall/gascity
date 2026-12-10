package sling

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// dispatchHoldForce names the override of the dispatch-hold guard on both
// doors.
const dispatchHoldForce = `force (gc sling --force; API "force": true)`

// HeldInput is one sling input carrying a canonical dispatch hold
// (beadmeta.DispatchHoldLabels): the bead, the canonical hold it carries,
// and the held label as the bead spells it.
type HeldInput struct {
	BeadID string
	// Label is the canonical hold the input carries.
	Label string
	// RawLabel is the held label as the bead carries it ("Hold:External"
	// for a HoldExternalLabel match), which releasing the hold must name.
	RawLabel string
}

// heldInput returns the HeldInput labels make beadID, false when they carry
// no canonical dispatch hold.
func heldInput(beadID string, labels []string) (HeldInput, bool) {
	raw, hold := beadmeta.DispatchHoldLabel(labels)
	return HeldInput{BeadID: beadID, Label: hold, RawLabel: raw}, hold != ""
}

// releaseCommand is the command that removes h's hold: bd matches the label
// to remove exactly, so it names the label as the bead spells it.
func (h HeldInput) releaseCommand() string {
	label := h.RawLabel
	if label == "" {
		label = h.Label
	}
	return shellquote.Join([]string{"bd", "label", "remove", h.BeadID, label})
}

// DispatchHoldError refuses a non-forced formula launch whose input carries a
// canonical dispatch hold: a held bead's required next actor or condition is
// not the target, so pouring a workflow over it hands parked work to an agent
// that cannot advance it. ContainerID is set when the held inputs are members
// of (or are) the container the launch was asked to run over. Held is sorted
// by bead ID. Releasing the hold or rerunning with force (CLI --force, API
// "force") launches; force leaves the hold labels in place.
type DispatchHoldError struct {
	ContainerID string
	Held        []HeldInput
}

func newDispatchHoldError(containerID string, held []HeldInput) *DispatchHoldError {
	sorted := append([]HeldInput(nil), held...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].BeadID < sorted[j].BeadID })
	return &DispatchHoldError{ContainerID: containerID, Held: sorted}
}

// Error names every held input, the command that releases each hold, and
// the override.
func (e *DispatchHoldError) Error() string {
	parts := make([]string, 0, len(e.Held))
	releases := make([]string, 0, len(e.Held))
	for _, h := range e.Held {
		parts = append(parts, fmt.Sprintf("%s (%s)", h.BeadID, h.Label))
		releases = append(releases, h.releaseCommand())
	}
	subject, verb := "bead "+strings.Join(parts, ", "), "carries a dispatch hold"
	if len(e.Held) > 1 {
		subject, verb = "beads "+strings.Join(parts, ", "), "carry dispatch holds"
	}
	if e.ContainerID != "" {
		subject = "input " + subject + " for " + e.ContainerID
	}
	return fmt.Sprintf("%s %s; formula launch refused: release the hold (%s) or rerun with %s", subject, verb, strings.Join(releases, "; "), dispatchHoldForce)
}

// UnresolvedMemberError refuses a non-forced graph formula launch over a
// convoy that tracks members no store resolves (unresolved or cross-store
// members: a tracks edge whose bead is missing or cannot be read). Their
// dispatch holds cannot be read, so the launch cannot show that it pours over
// no parked work. The convoy's data is what needs fixing: remove the dangling
// tracks edges, or rerun with force. MemberIDs is sorted.
type UnresolvedMemberError struct {
	ConvoyID  string
	MemberIDs []string
}

// Error names the convoy, every unresolved member, and how to proceed.
func (e *UnresolvedMemberError) Error() string {
	return fmt.Sprintf("convoy %s has %s; their dispatch holds cannot be read, so the formula launch is refused: remove the dangling tracks edges or rerun with %s",
		e.ConvoyID, unresolvedMembersPhrase(e.MemberIDs), dispatchHoldForce)
}

// unresolvedMembersPhrase names memberIDs the way the control dispatcher's
// drain names a dangling convoy member.
func unresolvedMembersPhrase(memberIDs []string) string {
	if len(memberIDs) == 1 {
		return "unresolved or cross-store member " + memberIDs[0]
	}
	return "unresolved or cross-store members " + strings.Join(memberIDs, ", ")
}

// holdQuerier is the handle sling validates an existing bead through
// (validateExistingBead): the caller-selected validation handle, else the
// work store.
func holdQuerier(deps SlingDeps) BeadQuerier {
	if deps.ValidationQuerier != nil {
		return deps.ValidationQuerier
	}
	if deps.Store != (beads.WorkStore{}) {
		return deps.Store
	}
	return nil
}

// shouldGuardDispatchHold reports whether a sling's existing-bead input is
// subject to the dispatch-hold guard: not a standalone formula or a newly
// created inline-text bead (neither has a pre-existing held input), and not
// forced (--force launches held inputs, labels intact).
func shouldGuardDispatchHold(opts SlingOpts) bool {
	return !opts.Force && !opts.IsFormula && !opts.InlineText
}

// readBeadHold reads beadID fresh through q for its dispatch hold state. A
// failed read is a *BeadLookupError: an unreadable bead cannot prove it
// carries no hold.
func readBeadHold(q BeadQuerier, storeRef, beadID string) (beads.Bead, error) {
	storeRef = holdStoreRef(storeRef)
	if absentQuerier(q) {
		return beads.Bead{}, &BeadLookupError{BeadID: beadID, StoreRef: storeRef, Err: errors.New("store not configured")}
	}
	b, err := q.Get(beadID)
	if err != nil {
		return beads.Bead{}, &BeadLookupError{BeadID: beadID, StoreRef: storeRef, Err: fmt.Errorf("reading dispatch hold state: %w", err)}
	}
	return b, nil
}

// holdStoreRef names the store a hold-state lookup error reports.
func holdStoreRef(storeRef string) string {
	if storeRef = strings.TrimSpace(storeRef); storeRef == "" {
		return "local"
	}
	return storeRef
}

// dispatchHoldWarning reports a held input a sling left in place: routed
// without a formula, previewed, or settled as an idempotent no-op.
func dispatchHoldWarning(beadID, hold string) string {
	return fmt.Sprintf("%s carries dispatch hold %s; a formula launch over it is refused unless forced", beadID, hold)
}

// holdCheckWarning reports an input whose hold state an observing sling
// could not read.
func holdCheckWarning(beadID string, err error) string {
	return fmt.Sprintf("could not check %s for a dispatch hold: %v", beadID, err)
}

// guardDispatchHold applies the dispatch-hold guard to an existing bead. A
// formula launch that attaches (not a route-only re-route or a settled
// idempotent no-op) is refused over a held bead before anything is written
// (reassign, input-convoy normalization, mint, attachment or routing), and a
// failed hold read refuses it too. A graph launch over a convoy is refused as
// a unit when any nonterminal member is held, or is tracked but resolves in
// no store, as well. Every other sling, a dry-run preview of the launch
// included, proceeds with a warning per held input, per unresolved member and
// per hold read that failed.
func guardDispatchHold(opts SlingOpts, deps SlingDeps, result *SlingResult) error {
	launch := usesFormulaBackedRoute(opts) && !result.routeOnly && !result.Idempotent
	refuse := launch && !opts.DryRun
	q := holdQuerier(deps)
	b, err := readBeadHold(q, deps.StoreRef, opts.BeadOrFormula)
	if err != nil {
		if refuse {
			return err
		}
		result.BeadWarnings = append(result.BeadWarnings, holdCheckWarning(opts.BeadOrFormula, err))
		return nil
	}
	var held []HeldInput
	if h, ok := heldInput(opts.BeadOrFormula, b.Labels); ok {
		held = append(held, h)
	}
	containerID := ""
	if launch && beads.IsContainerType(b.Type) {
		members, err := graphConvoyHeldMembers(opts, deps, q, opts.BeadOrFormula, refuse, result)
		if err != nil {
			return err
		}
		if len(members) > 0 {
			containerID = opts.BeadOrFormula
			held = append(held, members...)
		}
	}
	if len(held) == 0 {
		return nil
	}
	if refuse {
		return newDispatchHoldError(containerID, held)
	}
	for _, h := range held {
		result.BeadWarnings = append(result.BeadWarnings, dispatchHoldWarning(h.BeadID, h.Label))
	}
	return nil
}

// graphConvoyHeldMembers returns the held nonterminal members of convoyID when
// opts launches a graph formula over it (the launch runs over every member at
// once), and nothing for a formula that attaches to the convoy bead alone.
// When refuse is set, a member that is tracked but resolves in no store is a
// *UnresolvedMemberError, and a failed member listing or read a
// *BeadLookupError; otherwise (a dry run) each is a warning on result.
func graphConvoyHeldMembers(opts SlingOpts, deps SlingDeps, q BeadQuerier, convoyID string, refuse bool, result *SlingResult) ([]HeldInput, error) {
	a := opts.Target
	formulaName, _ := slingLaunchFormula(opts, a)
	_, isGraph, err := prepareGraphV2FormulaInvocation(context.Background(), formulaName, convoyID, opts, deps, a)
	if err != nil {
		return nil, fmt.Errorf("instantiating formula %q on %s: %w", formulaName, convoyID, err)
	}
	if !isGraph {
		return nil, nil
	}
	held, unresolved, err := convoyMemberHolds(q, deps.StoreRef, convoyID)
	switch {
	case err != nil && refuse:
		return nil, err
	case err != nil:
		result.BeadWarnings = append(result.BeadWarnings, holdCheckWarning(convoyID, err))
		return nil, nil
	case len(unresolved) > 0 && refuse:
		return nil, &UnresolvedMemberError{ConvoyID: convoyID, MemberIDs: unresolved}
	case len(unresolved) > 0:
		result.BeadWarnings = append(result.BeadWarnings, fmt.Sprintf("convoy %s has %s; a formula launch over it is refused unless forced", convoyID, unresolvedMembersPhrase(unresolved)))
	}
	return held, nil
}

// convoyMemberHolds lists convoyID's nonterminal members through q and reads
// each resolved one fresh: the held members, and the sorted IDs of the
// members a tracks edge names but no store resolves. A failed listing or
// member read is a *BeadLookupError: an unread member cannot prove it carries
// no hold.
func convoyMemberHolds(q BeadQuerier, storeRef, convoyID string) ([]HeldInput, []string, error) {
	members, err := listHoldMembers(q, storeRef, convoyID)
	if err != nil {
		return nil, nil, err
	}
	var held []HeldInput
	var unresolved []string
	for _, m := range members {
		if convoycore.IsUnresolvedTrackedItem(m) {
			unresolved = append(unresolved, m.ID)
			continue
		}
		h, ok := heldInput(m.ID, m.Labels)
		if !ok {
			fresh, err := readBeadHold(q, storeRef, m.ID)
			if err != nil {
				return nil, nil, err
			}
			h, ok = heldInput(m.ID, fresh.Labels)
		}
		if ok {
			held = append(held, h)
		}
	}
	sort.Strings(unresolved)
	return held, unresolved, nil
}

// listHoldMembers lists convoyID's nonterminal members through q. A failed
// listing is a *BeadLookupError: an unlisted member cannot prove it carries
// no hold.
func listHoldMembers(q BeadQuerier, storeRef, convoyID string) ([]beads.Bead, error) {
	lookupErr := func(err error) error {
		return &BeadLookupError{BeadID: convoyID, StoreRef: holdStoreRef(storeRef), Err: fmt.Errorf("listing members for dispatch hold state: %w", err)}
	}
	cq, ok := q.(BeadChildQuerier)
	if !ok {
		return nil, lookupErr(errors.New("store cannot list members"))
	}
	members, err := listContainerChildren(cq, convoyID, false)
	if err != nil {
		return nil, lookupErr(err)
	}
	return members, nil
}

// batchHoldWarnings warns, from the listing read, for a held container and
// each held open child of a batch that routes without a formula or previews.
// A container's hold names the container only; it does not hold its members.
func batchHoldWarnings(container beads.Bead, open []beads.Bead) []string {
	var warnings []string
	if hold := beadmeta.DispatchHold(container.Labels); hold != "" {
		warnings = append(warnings, dispatchHoldWarning(container.ID, hold))
	}
	for _, child := range open {
		if hold := beadmeta.DispatchHold(child.Labels); hold != "" {
			warnings = append(warnings, dispatchHoldWarning(child.ID, hold))
		}
	}
	return warnings
}

// batchHolds is what a non-forced formula batch knows about its open
// children's dispatch holds ahead of their dispatch turns: the canonical hold
// of each child its listing or the fresh read before the attachment cleanup
// found held, and the error of each such read that failed. The zero value
// (a batch the guard does not cover) records nothing.
type batchHolds struct {
	held   map[string]string
	unread map[string]error
}

// partitionListedHolds splits a formula batch's open children into those
// eligible for its pre-launch checks and those the listing shows held, which
// the batch skips, so a held child's attachment, base branch or runtime vars
// cannot block its siblings.
func partitionListedHolds(open []beads.Bead) ([]beads.Bead, batchHolds) {
	eligible := make([]beads.Bead, 0, len(open))
	holds := batchHolds{held: map[string]string{}, unread: map[string]error{}}
	for _, child := range open {
		if hold := beadmeta.DispatchHold(child.Labels); hold != "" {
			holds.held[child.ID] = hold
			continue
		}
		eligible = append(eligible, child)
	}
	return eligible, holds
}

// refresh reads each eligible child fresh through q, right before the batch's
// attachment cleanup may close an idle molecule of it, and returns the
// children still eligible. A child the read shows held, or cannot read, is
// recorded and left out: a hold placed after the listing keeps the cleanup
// off the child's attachment, not only the launch off the child. The zero
// value reads nothing and returns eligible as it is.
func (h batchHolds) refresh(q BeadQuerier, storeRef string, eligible []beads.Bead) []beads.Bead {
	if h.held == nil {
		return eligible
	}
	still := make([]beads.Bead, 0, len(eligible))
	for _, child := range eligible {
		fresh, err := readBeadHold(q, storeRef, child.ID)
		if err != nil {
			h.unread[child.ID] = err
			continue
		}
		if hold := beadmeta.DispatchHold(fresh.Labels); hold != "" {
			h.held[child.ID] = hold
			continue
		}
		still = append(still, child)
	}
	return still
}

// atDispatch reports the canonical hold that keeps a formula launch off
// childID at its dispatch turn: the hold recorded for it ahead of the turn,
// else the child's fresh pre-dispatch read through q. Either is evidence
// enough to hold it back. A child whose earlier read failed, or whose fresh
// read fails now, is a *BeadLookupError (readBeadHold): it was left out of
// the attachment cleanup, or cannot prove it carries no hold.
func (h batchHolds) atDispatch(q BeadQuerier, storeRef, childID string) (string, error) {
	if err := h.unread[childID]; err != nil {
		return "", err
	}
	if hold := h.held[childID]; hold != "" {
		return hold, nil
	}
	fresh, err := readBeadHold(q, storeRef, childID)
	if err != nil {
		return "", err
	}
	return beadmeta.DispatchHold(fresh.Labels), nil
}

// observed returns the hold warning for a child the batch leaves in place
// without a launch (a settled idempotent skip, or a route-only re-route)
// when a hold was recorded for it, and nothing otherwise.
func (h batchHolds) observed(childID string) []string {
	if hold := h.held[childID]; hold != "" {
		return []string{dispatchHoldWarning(childID, hold)}
	}
	return nil
}
