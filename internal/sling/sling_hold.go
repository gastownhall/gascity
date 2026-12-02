package sling

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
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

// HoldProbeError reports that the dispatch-hold guard could not read the bead
// state it needed to decide whether a pour is safe. The launch fails closed:
// a read that cannot see the labels cannot prove the work unheld, and pouring
// over possibly-held work is exactly what the guard exists to prevent.
type HoldProbeError struct {
	BeadID string
	Err    error
}

// Error names the bead whose hold state could not be verified and why, with
// the same override a confirmed hold offers.
func (e *HoldProbeError) Error() string {
	return fmt.Sprintf("cannot verify dispatch holds on %s: %v (fix the read failure, or re-run with --force to pour anyway)", e.BeadID, e.Err)
}

// Unwrap exposes the underlying read failure.
func (e *HoldProbeError) Unwrap() error { return e.Err }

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
// Every read this check makes is required: a membership listing that fails,
// or a member the convoy tracks but cannot resolve, refuses the launch — a
// convoy the guard cannot see cannot be proven unheld.
func checkConvoyDispatchHolds(deps SlingDeps, convoyID string, opts SlingOpts) error {
	if opts.Force || opts.DryRun || convoyID == "" {
		return nil
	}
	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: deps.Store}, convoyID, false)
	if err != nil {
		return &HoldProbeError{BeadID: convoyID, Err: fmt.Errorf("listing nonterminal members of input convoy %s: %w", convoyID, err)}
	}
	held := make([]HeldInput, 0, len(members))
	for _, m := range members {
		if convoycore.IsUnresolvedTrackedItem(m) {
			return &HoldProbeError{BeadID: m.ID, Err: fmt.Errorf("member %s of input convoy %s cannot be resolved, so its hold state is unknown", m.ID, convoyID)}
		}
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
// skipped; a not-found continues to the next; a read error is remembered while
// the walk continues, so a flaky narrow view does not fail a read a later
// handle can still answer. If no querier can read the bead, the first read
// error is reported; a bead no querier has heard of reports (zero, false).
func dispatchHoldRead(id string, querier BeadQuerier, deps SlingDeps) (beads.Bead, bool, error) {
	var firstErr error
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
		if firstErr == nil {
			firstErr = fmt.Errorf("reading bead %s for hold check: %w", id, err)
		}
	}
	if firstErr != nil {
		return beads.Bead{}, false, firstErr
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
// all is left to the existing existence checks. A read that fails is not
// tolerated: it cannot prove the bead unheld, so the launch is refused
// fail-closed with a *HoldProbeError instead of pouring over state the guard
// could not see.
func guardFormulaSlingDispatchHold(opts SlingOpts, deps SlingDeps, querier BeadQuerier, result *SlingResult) error {
	if opts.Force || opts.DryRun || opts.IsFormula || opts.InlineText || result.routeOnly || !usesFormulaBackedRoute(opts) {
		return nil
	}
	bead, ok, err := dispatchHoldRead(opts.BeadOrFormula, querier, deps)
	if err != nil {
		// A read that fails cannot prove the work unheld: refuse closed
		// rather than pour over state the guard could not see.
		return &HoldProbeError{BeadID: opts.BeadOrFormula, Err: err}
	}
	if !ok {
		return nil
	}
	if hold := beadmeta.DispatchHold(bead.Labels); hold != "" {
		return &DispatchHoldError{Held: []HeldInput{{BeadID: bead.ID, Hold: hold}}}
	}
	return nil
}

// checkBeadStateForFormulaChild is CheckBeadStateWithOptions for the
// per-child fresh read of a live formula batch: the read proves the child is
// neither settled nor parked, so a bead that cannot be read fails the child
// instead of pouring over state the batch could not see. The verdict is the
// same; only the failed read differs.
func checkBeadStateForFormulaChild(q BeadQuerier, beadID string, a config.Agent, deps SlingDeps, opts BeadCheckOptions) (BeadCheckResult, error) {
	if q == nil {
		return BeadCheckResult{}, &HoldProbeError{BeadID: beadID, Err: fmt.Errorf("no querier to read bead %s for the batch dispatch check", beadID)}
	}
	b, err := q.Get(beadID)
	if err != nil {
		return BeadCheckResult{}, &HoldProbeError{BeadID: beadID, Err: fmt.Errorf("reading bead %s for the batch dispatch check: %w", beadID, err)}
	}
	result := checkReadBeadState(q, b, beadID, a, deps, opts)
	result.Status = b.Status
	result.Hold = beadmeta.DispatchHold(b.Labels)
	return result, nil
}
