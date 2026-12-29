package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/events"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// startRefusal is a launch that did not go ahead over permission options it
// cannot honor (config.CheckWorkOptions, config.CheckPermissions): those of a
// work bead, or the session's own template overrides. Work whose options are not
// known, because it cannot be read, refuses one too (errWorkUnread). Launching
// without them would leave a default in force that may be more open than what
// somebody asked for.
type startRefusal struct {
	seat       sessionpkg.Info // the session, as its preparation left it
	workBeadID string          // the bead at fault, "" when it is none
	assignee   string          // of the bead at fault when its options were read, "" when it had none
	err        error
}

func (r *startRefusal) Error() string {
	if r.workBeadID == "" {
		return r.err.Error()
	}
	return fmt.Sprintf("options of work bead %s: %v", r.workBeadID, r.err)
}

func (r *startRefusal) Unwrap() error { return r.err }

// claimedByAnother reports whether somebody claimed b since the options of the
// refusal were read.
func (r *startRefusal) claimedByAnother(b beads.Bead) bool {
	assignee := strings.TrimSpace(b.Assignee)
	return assignee != "" && assignee != r.assignee
}

// parkRefusedWork takes the work bead of a refusal out of dispatch, once. The
// reason goes on the bead with the label for a person's decision, which pool
// demand and the workers' query both leave out: the bead draws no further seat
// and holds up no other work. A claim the refused session has on it goes back,
// since it would keep waking the session. Whoever corrects the options takes the
// label off.
//
// A claim made since the options were read is not the refused start's: the bead
// is left alone. The label write is not conditional on the assignee, since the
// store's guarded update (beads.AssignmentGuardedUpdater) carries no labels, so
// the assignee is checked before and after it. A claim that lands between the
// first check and the write stays, on a bead that has the label.
func (l WorkLegs) parkRefusedWork(r *startRefusal) error {
	owner, err := byIDOwnerRowForTopology(l.topo, r.workBeadID)
	if err != nil {
		return err
	}
	live := beads.LiveFor(owner.Resident)
	b, err := live.Get(r.workBeadID)
	if err != nil {
		return err
	}
	if b.Status == "closed" || r.claimedByAnother(b) {
		return nil
	}
	reason := r.err.Error()
	if !beadmeta.HasHumanLabel(b.Labels) || b.Metadata[beadmeta.LaunchRefusedMetadataKey] != reason {
		if err := owner.Store.Update(b.ID, beads.UpdateOpts{
			Labels:   []string{beadmeta.HumanLabel},
			Metadata: map[string]string{beadmeta.LaunchRefusedMetadataKey: reason},
		}); err != nil {
			return fmt.Errorf("labeling it for a person: %w", err)
		}
		if b, err = live.Get(b.ID); err != nil {
			return err
		}
	}
	if strings.TrimSpace(b.Assignee) == "" || r.claimedByAnother(b) {
		return nil
	}
	out := releaseListed([]seatWorkHit{{store: owner.Store, bead: b}}, releaseRefusedStart, releaseSeatOfInfo(r.seat), l.cfg, ReleaseOpts{})
	if len(out.Released) == 0 {
		return fmt.Errorf("giving back the claim of %s: %s", b.Assignee, out.Why[b.ID])
	}
	return nil
}

// settleStartRefusal ends a refused start. Once the work bead is parked, a
// pending seat that was minted for it is rolled back: the next pass mints one
// for the work that is left. Every other refused session stays and is tried
// again at the pace of repeated startup failures.
func settleStartRefusal(r *startRefusal, candidate startCandidate, park func(*startRefusal) error, sessFront *sessionpkg.Store, clk clock.Clock, rec events.Recorder, stderr io.Writer) {
	parked := false
	if r.workBeadID != "" && park != nil {
		err := park(r)
		if parked = err == nil; !parked {
			fmt.Fprintf(stderr, "session reconciler: parking work bead %s: %v\n", r.workBeadID, err) //nolint:errcheck
		}
	}
	if parked && shouldRollbackPendingCreateInfo(r.seat) && !candidate.configured {
		// The tick runs this, so a held session lock is waited on only so long.
		// A busy seat is left as it is, still a pending create, for a later pass.
		lockCtx, cancelLock := tickSessionLockContext(context.Background())
		defer cancelLock()
		if _, busy := rollbackPendingCreateReportingBusy(lockCtx, r.seat, sessFront, clk.Now().UTC(), false, stderr); busy {
			fmt.Fprintf(stderr, "session reconciler: pending-create rollback of %s skipped: session mutation lock busy\n", candidate.name()) //nolint:errcheck
		}
		return
	}
	if !parked {
		recordStartupHealthFailure(r.seat, candidate.name(), candidate.tp.TemplateName, r, sessFront, clk, rec, stderr)
	}
	clearPendingStartInFlightLease(r.seat.ID, sessFront, stderr)
}
