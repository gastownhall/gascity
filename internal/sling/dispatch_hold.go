package sling

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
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
	storeRef = strings.TrimSpace(storeRef)
	if storeRef == "" {
		storeRef = "local"
	}
	if absentQuerier(q) {
		return beads.Bead{}, "", &BeadLookupError{BeadID: beadID, StoreRef: storeRef, Err: errors.New("store not configured")}
	}
	b, err := q.Get(beadID)
	if err != nil {
		return beads.Bead{}, "", &BeadLookupError{BeadID: beadID, StoreRef: storeRef, Err: fmt.Errorf("reading dispatch hold state: %w", err)}
	}
	return b, beadmeta.DispatchHold(b.Labels), nil
}

// guardDispatchHold refuses a non-forced formula launch over an existing held
// bead before anything is written (reassign, input-convoy normalization,
// mint, attachment or routing). It runs after the idempotency check, so a
// settled idempotent sling stays a no-op, and only for a launch that attaches
// a formula: a route-only re-route stays a plain route.
func guardDispatchHold(opts SlingOpts, deps SlingDeps, result *SlingResult) error {
	if !usesFormulaBackedRoute(opts) || result.routeOnly || opts.DryRun {
		return nil
	}
	_, hold, err := readBeadHold(holdQuerier(deps), deps.StoreRef, opts.BeadOrFormula)
	if err != nil {
		return err
	}
	if hold != "" {
		return newDispatchHoldError("", []HeldInput{{BeadID: opts.BeadOrFormula, Label: hold}})
	}
	return nil
}
