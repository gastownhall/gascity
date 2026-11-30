package sling

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// DispatchHoldError refuses a formula attachment to a bead under a canonical
// dispatch hold: its next actor is, by construction, not the target, so
// nothing is poured or routed for it. --force attaches anyway.
type DispatchHoldError struct {
	BeadID  string
	Holds   []string
	Formula string
}

func (e *DispatchHoldError) Error() string {
	return fmt.Sprintf("bead %s is on dispatch hold (%s); release the hold before attaching formula %q, or re-run with --force to attach it anyway",
		e.BeadID, strings.Join(e.Holds, ", "), e.Formula)
}

// dispatchHold returns a *DispatchHoldError when b carries a canonical
// dispatch hold label, else nil.
func dispatchHold(b beads.Bead, formulaName string) error {
	if !beadmeta.HasDispatchHold(b.Labels) {
		return nil
	}
	var holds []string
	for _, label := range b.Labels {
		for _, hold := range beadmeta.DispatchHoldLabels {
			if strings.EqualFold(strings.TrimSpace(label), hold) {
				holds = append(holds, hold)
			}
		}
	}
	return &DispatchHoldError{BeadID: b.ID, Holds: holds, Formula: formulaName}
}

// refuseHeldFormulaAttach refuses a single sling that would attach a formula
// (--on or the target's default) to an existing bead under a dispatch hold,
// unless --force overrides it. A route-only re-route attaches nothing.
func refuseHeldFormulaAttach(opts SlingOpts, deps SlingDeps, querier BeadQuerier, result SlingResult) error {
	if opts.Force || result.routeOnly {
		return nil
	}
	formulaName, beadID := slingLaunchFormula(opts, opts.Target)
	if formulaName == "" || beadID == "" {
		return nil
	}
	b, ok := BeadFromGetters(beadID, querier, deps.Store)
	if !ok {
		return nil
	}
	return dispatchHold(b, formulaName)
}

// splitHeldChildren separates the children a batch formula attachment
// refuses for a dispatch hold from the rest, with each refusal. --force, or a
// batch attaching no formula, refuses none.
func splitHeldChildren(children []beads.Bead, formulaName string, force bool) (rest []beads.Bead, refusals []error) {
	if formulaName == "" || force {
		return children, nil
	}
	for _, c := range children {
		if err := dispatchHold(c, formulaName); err != nil {
			refusals = append(refusals, err)
			continue
		}
		rest = append(rest, c)
	}
	return rest, refusals
}

// heldChildResults reports each dispatch-hold refusal as a failed child.
func heldChildResults(refusals []error) []SlingChildResult {
	results := make([]SlingChildResult, 0, len(refusals))
	for _, err := range refusals {
		var holdErr *DispatchHoldError
		if !errors.As(err, &holdErr) {
			continue
		}
		child := SlingChildResult{BeadID: holdErr.BeadID}
		child.fail(err)
		results = append(results, child)
	}
	return results
}
