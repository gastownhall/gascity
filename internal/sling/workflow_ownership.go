package sling

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/agentutil"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// ForeignOwnerError refuses a fresh formula attachment to a bead claimed by
// an owner outside the target and its pool: the formula would run beside the
// owner's work. --reassign takes the bead over; --force attaches anyway.
type ForeignOwnerError struct {
	BeadID string
	Owner  string
	Target string
}

func (e *ForeignOwnerError) Error() string {
	return fmt.Sprintf("bead %s is assigned to %q, outside %s; re-run with --reassign to take it over for %s (or --force to attach beside its owner)",
		e.BeadID, e.Owner, e.Target, e.Target)
}

// foreignOwner returns a *ForeignOwnerError when b is claimed by an owner
// other than a's routing identity and its own pool sessions, else nil.
func foreignOwner(b beads.Bead, a config.Agent, deps SlingDeps) error {
	owner := strings.TrimSpace(b.Assignee)
	if owner == "" {
		return nil
	}
	target := agentutil.RoutedToIdentity(&a)
	if owner == target || (agentutil.IsMultiSessionAgent(&a) && assigneeIsOwnPoolSession(owner, target, deps.Sessions)) {
		return nil
	}
	return &ForeignOwnerError{BeadID: b.ID, Owner: owner, Target: target}
}

// previewForeignOwners is a batch dry run's preview of the foreign-owner
// refusal the batch gives a child it would attach formulaName to
// (foreignOwner): eligible is children less the refused ones, failed each
// refused child as a failed result, and refusals their errors. A child is
// decided as the batch decides it: none is refused under --force or
// --reassign, and neither is a child the batch would skip (no longer open, or
// already routed to the target) or only re-route (BeadCheckResult.RouteOnly).
func previewForeignOwners(children []beads.Bead, formulaName string, opts SlingOpts, deps SlingDeps, querier BeadQuerier) (eligible []beads.Bead, failed []SlingChildResult, refusals []error) {
	if formulaName == "" || opts.Force || opts.Reassign {
		return children, nil, nil
	}
	for _, c := range children {
		check := CheckBeadStateWithOptions(querier, c.ID, opts.Target, deps, BeadCheckOptions{NoConvoy: opts.NoConvoy})
		var skipped SlingChildResult
		if !(&batchSkips{}).skip(check, &skipped) && !check.RouteOnly {
			if err := foreignOwner(c, opts.Target, deps); err != nil {
				child := SlingChildResult{BeadID: c.ID}
				child.fail(err)
				failed, refusals = append(failed, child), append(refusals, err)
				continue
			}
		}
		eligible = append(eligible, c)
	}
	return eligible, failed, refusals
}

// refuseForeignOwnerAttach refuses a single sling that would attach a fresh
// formula (--on or the target's default) to an existing bead claimed outside
// the target and its pool, unless --reassign or --force overrides it: the
// formula would run beside the owner's work (#8707). A route-only re-route
// attaches nothing. A bead that already carries an attachment is left to the
// attachment conflict check, which names that attachment, and under an
// implicit default formula may route the bead plain instead.
func refuseForeignOwnerAttach(opts SlingOpts, deps SlingDeps, querier BeadQuerier, result SlingResult) error {
	if opts.Force || opts.Reassign || result.routeOnly {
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
	ownerErr := foreignOwner(b, opts.Target, deps)
	if ownerErr == nil {
		return nil
	}
	scope := deps.attachmentScope()
	attachments, err := CollectAttachments(b, attachmentChildQuerier(querier, scope), scope.stores()...)
	if err != nil && !errors.Is(err, beads.ErrNotFound) {
		return nil
	}
	for _, a := range attachments {
		if a.Bead.Status != "closed" {
			return nil
		}
	}
	return ownerErr
}
