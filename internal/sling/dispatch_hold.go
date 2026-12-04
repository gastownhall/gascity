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
)

// HeldInput is one sling input carrying a canonical dispatch hold
// (beadmeta.DispatchHoldLabels): the bead and the canonical hold it carries.
type HeldInput struct {
	BeadID string
	Label  string
}

// DispatchHoldError refuses a non-forced formula launch whose input carries a
// canonical dispatch hold: a held bead's required next actor or condition is
// not the target, so pouring a workflow over it hands parked work to an agent
// that cannot advance it. ContainerID is set when the held inputs are members
// of (or are) the container the launch was asked to run over. Held is sorted
// by bead ID. Releasing the hold or rerunning with --force (API: "force")
// launches; force leaves the hold labels in place.
type DispatchHoldError struct {
	ContainerID string
	Held        []HeldInput
}

func newDispatchHoldError(containerID string, held []HeldInput) *DispatchHoldError {
	sorted := append([]HeldInput(nil), held...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].BeadID < sorted[j].BeadID })
	return &DispatchHoldError{ContainerID: containerID, Held: sorted}
}

// Error names every held input and how to proceed.
func (e *DispatchHoldError) Error() string {
	parts := make([]string, 0, len(e.Held))
	for _, h := range e.Held {
		parts = append(parts, fmt.Sprintf("%s (%s)", h.BeadID, h.Label))
	}
	subject := "bead " + strings.Join(parts, ", ")
	if len(e.Held) > 1 {
		subject = "beads " + strings.Join(parts, ", ")
	}
	if e.ContainerID != "" {
		subject = fmt.Sprintf("%s %s for %s", "input", subject, e.ContainerID)
	}
	return fmt.Sprintf("%s carries a dispatch hold; formula launch refused: release the hold (bd label remove <id> <hold>) or rerun with --force", subject)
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

// readBeadHold reads beadID fresh through q and returns the canonical hold it
// carries, "" for none. A failed read is a *BeadLookupError: an unreadable
// bead cannot prove it carries no hold.
func readBeadHold(q BeadQuerier, storeRef, beadID string) (beads.Bead, string, error) {
	storeRef = holdStoreRef(storeRef)
	if absentQuerier(q) {
		return beads.Bead{}, "", &BeadLookupError{BeadID: beadID, StoreRef: storeRef, Err: errors.New("store not configured")}
	}
	b, err := q.Get(beadID)
	if err != nil {
		return beads.Bead{}, "", &BeadLookupError{BeadID: beadID, StoreRef: storeRef, Err: fmt.Errorf("reading dispatch hold state: %w", err)}
	}
	return b, beadmeta.DispatchHold(b.Labels), nil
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
	return fmt.Sprintf("%s carries dispatch hold %s; a formula launch over it is refused without --force", beadID, hold)
}

// guardDispatchHold applies the dispatch-hold guard to an existing bead. A
// formula launch that attaches (not a route-only re-route or a settled
// idempotent no-op) is refused over a held bead before anything is written
// (reassign, input-convoy normalization, mint, attachment or routing), and a
// failed hold read refuses it too. A graph launch over a convoy is refused as
// a unit when any nonterminal member is held as well. Every other sling,
// including a dry-run preview of the launch, proceeds with a hold warning per
// held input; a plain route warns rather than fails when the hold read fails.
func guardDispatchHold(opts SlingOpts, deps SlingDeps, result *SlingResult) error {
	launch := usesFormulaBackedRoute(opts) && !result.routeOnly && !result.Idempotent
	q := holdQuerier(deps)
	b, hold, err := readBeadHold(q, deps.StoreRef, opts.BeadOrFormula)
	if err != nil {
		if launch {
			return err
		}
		result.BeadWarnings = append(result.BeadWarnings, fmt.Sprintf("could not check %s for a dispatch hold: %v", opts.BeadOrFormula, err))
		return nil
	}
	var held []HeldInput
	if hold != "" {
		held = append(held, HeldInput{BeadID: opts.BeadOrFormula, Label: hold})
	}
	containerID := ""
	if launch && beads.IsContainerType(b.Type) {
		members, err := graphConvoyHeldMembers(opts, deps, q, opts.BeadOrFormula)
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
	if launch && !opts.DryRun {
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
func graphConvoyHeldMembers(opts SlingOpts, deps SlingDeps, q BeadQuerier, convoyID string) ([]HeldInput, error) {
	a := opts.Target
	formulaName, _ := slingLaunchFormula(opts, a)
	_, isGraph, err := prepareGraphV2FormulaInvocation(context.Background(), formulaName, convoyID, opts, deps, a)
	if err != nil {
		return nil, fmt.Errorf("instantiating formula %q on %s: %w", formulaName, convoyID, err)
	}
	if !isGraph {
		return nil, nil
	}
	members, err := listHoldMembers(q, deps.StoreRef, convoyID)
	if err != nil {
		return nil, err
	}
	var held []HeldInput
	for _, m := range members {
		if convoycore.IsUnresolvedTrackedItem(m) {
			return nil, &BeadLookupError{BeadID: m.ID, StoreRef: holdStoreRef(deps.StoreRef), Err: fmt.Errorf("convoy %s tracks a member that cannot be read for dispatch hold state", convoyID)}
		}
		hold, err := batchChildHold(q, deps.StoreRef, beadmeta.DispatchHold(m.Labels), m.ID)
		if err != nil {
			return nil, err
		}
		if hold != "" {
			held = append(held, HeldInput{BeadID: m.ID, Label: hold})
		}
	}
	return held, nil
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

// partitionListedHolds splits a formula batch's open children into those
// eligible for its pre-launch checks and those the listing shows held (bead
// ID -> canonical hold), which the batch skips, so a held child's attachment,
// base branch or runtime vars cannot block its siblings.
func partitionListedHolds(open []beads.Bead) ([]beads.Bead, map[string]string) {
	eligible := make([]beads.Bead, 0, len(open))
	held := map[string]string{}
	for _, child := range open {
		if hold := beadmeta.DispatchHold(child.Labels); hold != "" {
			held[child.ID] = hold
			continue
		}
		eligible = append(eligible, child)
	}
	return eligible, held
}

// batchChildHold reports the canonical hold that keeps a formula launch from
// running over childID: the listing's (listed), else the child's fresh
// pre-dispatch read through q. Either is evidence enough to hold it back. A
// failed fresh read is a *BeadLookupError (readBeadHold).
func batchChildHold(q BeadQuerier, storeRef, listed, childID string) (string, error) {
	if listed != "" {
		return listed, nil
	}
	_, hold, err := readBeadHold(q, storeRef, childID)
	return hold, err
}
