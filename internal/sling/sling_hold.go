package sling

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
)

// HeldInput names one bead a dispatch-hold guard refused to pour over, and
// the canonical hold value it is parked on.
type HeldInput struct {
	BeadID string
	Hold   string
}

// DispatchHoldError is the typed refusal a sling returns when it is asked to
// pour a formula over work that carries a canonical dispatch hold
// (beadmeta.DispatchHoldLabels): a bead whose required next actor or
// condition is, by construction, not the target being slung to. Pouring a
// formula over such a bead would move work its holder deliberately parked, so
// the launch is refused before anything is written. Held lists every held
// input the refusal names, sorted by ID in Error(); ContainerID is set when
// the refusal covers a container or convoy as a whole.
//
// A forced sling (SlingOpts.Force) is the operator's explicit override and
// bypasses this refusal, preserving the hold labels unchanged.
type DispatchHoldError struct {
	ContainerID string
	Held        []HeldInput
}

// Error names every held input deterministically (sorted by bead ID) with its
// canonical hold, and says how to proceed: release the hold, or re-run with
// --force.
func (e *DispatchHoldError) Error() string {
	held := slices.Clone(e.Held)
	slices.SortFunc(held, func(a, b HeldInput) int { return strings.Compare(a.BeadID, b.BeadID) })
	parts := make([]string, len(held))
	for i, h := range held {
		parts[i] = h.BeadID + " is parked on " + h.Hold
	}
	what := "held work"
	if e.ContainerID != "" {
		what = "held work for " + e.ContainerID
	}
	return fmt.Sprintf("refusing to sling %s: %s (release the hold, or re-run with --force to pour anyway)",
		what, strings.Join(parts, "; "))
}

// dispatchHoldWarning is the visible-not-blocking form of the hold guard: the
// sling continues (plain routing, preview, an already-settled no-op), and the
// warning names the bead, the hold, and both ways forward.
func dispatchHoldWarning(beadID, hold string) string {
	return fmt.Sprintf("%s is parked on %s; not pouring a formula over it (release the hold, or re-run with --force to pour anyway)",
		beadID, hold)
}

// checkConvoyDispatchHolds refuses a graph.v2 launch whose input convoy
// carries held nonterminal work: the members the launch would consume are read
// before the workflow is instantiated, and any member parked on a canonical
// dispatch hold rejects the whole launch as a unit, naming it — a workflow
// never pours steps over work somebody deliberately parked. Terminal members
// are excluded up front (MembersIn with includeClosed false), so already-done
// work cannot block a launch over the rest of the convoy. A forced launch is
// the operator's override and skips the check; a dry run never writes and
// previews instead.
//
// A membership listing that fails cannot name held members, so the check
// stands down there and the launch proceeds under the remaining guards.
func checkConvoyDispatchHolds(deps SlingDeps, convoyID string, opts SlingOpts) error {
	if opts.Force || opts.DryRun || convoyID == "" {
		return nil
	}
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: deps.Store}, convoyID, false)
	if err != nil {
		return nil
	}
	held := make([]HeldInput, 0, len(members))
	for _, m := range members {
		if hold := beadmeta.DispatchHold(m.Labels); hold != "" {
			held = append(held, HeldInput{BeadID: m.ID, Hold: hold})
		}
	}
	if len(held) > 0 {
		return &DispatchHoldError{ContainerID: convoyID, Held: held}
	}
	return nil
}

// dispatchHoldRead fetches the bead a hold check inspects, trying the sling's
// own querier first, then the validation querier, then the work store — the
// same precedence attachment reads use, so a bead the caller resolved through
// a narrower view is inspected through that view. An absent querier is
// skipped; a not-found continues to the next; any other read error is
// returned; no querier that can read the bead exists reports (zero, false).
func dispatchHoldRead(id string, querier BeadQuerier, deps SlingDeps) (beads.Bead, bool, error) {
	for _, q := range []BeadQuerier{querier, deps.ValidationQuerier, deps.Store} {
		if absentQuerier(q) {
			continue
		}
		b, err := q.Get(id)
		if err == nil {
			return b, true, nil
		}
		if errors.Is(err, beads.ErrNotFound) {
			continue
		}
		return beads.Bead{}, false, fmt.Errorf("reading bead %s for hold check: %w", id, err)
	}
	return beads.Bead{}, false, nil
}

// guardFormulaSlingDispatchHold refuses a formula-backed sling over an
// existing bead carrying a canonical dispatch hold, before any write: no
// workflow or convoy is minted, nothing is attached, and the source bead's
// status, assignee, route, and labels are left exactly as they were.
//
// It guards the two pour paths that move work to a formula — an explicit --on
// and a target's default_sling_formula — and deliberately not the paths that
// only observe or re-stamp: a standalone formula launch (IsFormula) creates
// its own work, inline text has no existing bead, a route-only re-route
// re-stamps a route without attaching, and a dry run never writes (its
// preview reports the hold as a warning instead).
//
// A forced sling (opts.Force) is the operator's explicit override: it pours
// with the hold labels left unchanged, so whoever releases the hold later
// still sees exactly what was parked. Force overrides the hold, not the
// rest of validation — every other guard still runs.
//
// A dry run never writes, so it never refuses: observing a hold is not a
// preview error. The preview reports the hold as a warning instead (stamped
// by the bead-state check before this guard runs).
//
// The bead is read through dispatchHoldRead; a bead that cannot be found at
// all is left to the existing existence checks. Read errors are tolerated
// here: the hold guard must never be the reason a pour fails on a flaky read
// when every other guard has already passed — though the read failure itself
// may still fail the launch through those guards.
func guardFormulaSlingDispatchHold(opts SlingOpts, deps SlingDeps, querier BeadQuerier, result *SlingResult) error {
	if opts.Force || opts.DryRun || opts.IsFormula || opts.InlineText || result.routeOnly || !usesFormulaBackedRoute(opts) {
		return nil
	}
	bead, ok, err := dispatchHoldRead(opts.BeadOrFormula, querier, deps)
	if err != nil || !ok {
		return nil
	}
	if hold := beadmeta.DispatchHold(bead.Labels); hold != "" {
		return &DispatchHoldError{Held: []HeldInput{{BeadID: bead.ID, Hold: hold}}}
	}
	return nil
}
