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

// refuseForeignOwnerAttach refuses a single --on sling that would attach a
// fresh formula to an existing bead claimed outside the target and its pool,
// unless --reassign or --force overrides it. A route-only re-route attaches
// nothing, and an implicit default formula keeps its plain-route fallback. A
// bead that already carries an attachment is left to the attachment conflict
// check, which names that attachment.
func refuseForeignOwnerAttach(opts SlingOpts, deps SlingDeps, querier BeadQuerier, result SlingResult) error {
	if opts.OnFormula == "" || opts.Force || opts.Reassign || result.routeOnly {
		return nil
	}
	b, ok := BeadFromGetters(opts.BeadOrFormula, querier, deps.Store)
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
