package main

import (
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

// emitDeadAssigneeReopenedEvents records one bead.dead_assignee_reopened event
// for each work bead releaseOrphanedPoolAssignments just reopened because its
// assignee resolved to no open session bead. The destructive reopen (clear
// assignee, reset in_progress→open) already ran and is gated on confirmed
// non-liveness (snapshot-complete deferral + liveWorkAssignmentStillReleasable
// re-validation + liveOpenSessionAssignmentExists); this only makes the
// otherwise-silent repair observable, so it never mutates a bead.
//
// released carries the ID and the index into assignedWorkBeads (the pre-reopen
// snapshot) so the dead assignee and routed_to can be read off the bead as it
// looked when it was reopened. A stale/out-of-range index is skipped rather
// than fabricating a payload. A store-blocked claim (released.Blocked) was not
// reopened, only cleared of its dead assignee, and its message says so.
func emitDeadAssigneeReopenedEvents(rec events.Recorder, assignedWorkBeads []beads.Bead, released []releasedPoolAssignment, now time.Time) {
	if rec == nil || len(released) == 0 {
		return
	}
	for _, r := range released {
		deadAssignee := ""
		routedTo := ""
		if r.Index >= 0 && r.Index < len(assignedWorkBeads) && assignedWorkBeads[r.Index].ID == r.ID {
			wb := assignedWorkBeads[r.Index]
			deadAssignee = strings.TrimSpace(wb.Assignee)
			routedTo = strings.TrimSpace(wb.Metadata[beadmeta.RoutedToMetadataKey])
		}
		rec.Record(events.Event{
			Type:    events.BeadDeadAssigneeReopened,
			Ts:      now.UTC(),
			Actor:   "gc",
			Subject: r.ID,
			Message: formatDeadAssigneeReopenedMessage(r.ID, deadAssignee, routedTo, r.Blocked),
			Payload: api.BeadDeadAssigneeReopenedPayloadJSON(r.ID, deadAssignee, routedTo),
		})
	}
}

// formatDeadAssigneeReopenedMessage renders the operator-facing text for a
// bead.dead_assignee_reopened event.
//
// deadAssignee == routedTo (both non-empty) is the bare-template-as-assignee
// shape: some routing paths write the template name itself into Assignee
// rather than a concrete session identity, so no session named after the
// template ever existed to die. The generic "assigned to dead session
// <template>" wording is misleading there, so that shape gets its own
// sentence (ga-r22k2y).
//
// A store-blocked claim (blocked) is not reopened: the release cleared only
// its dead assignee, and no pool can claim it until its hold is lifted, so
// its text says that instead (#7685).
func formatDeadAssigneeReopenedMessage(beadID, deadAssignee, routedTo string, blocked bool) string {
	head, tail := "reopened routed work ", "; assignee cleared so the pool can reclaim it"
	if blocked {
		head, tail = "released blocked work ", "; assignee cleared, and it stays blocked until its hold is lifted"
	}
	route := routedTo
	if route == "" {
		route = "<unrouted>"
	}
	if deadAssignee != "" && deadAssignee == routedTo {
		return head + beadID + " routed to " + route + " with no live session claiming it" + tail
	}
	assignee := deadAssignee
	if assignee == "" {
		assignee = "<unknown>"
	}
	return head + beadID + " assigned to dead session " + assignee + " (route " + route + ")" + tail
}

// releasedOrphanedPoolWorkLine is the stderr line naming r, a claim an orphan
// release gave back: a store-blocked one was not reopened, so its line says
// it stays blocked.
func releasedOrphanedPoolWorkLine(r releasedPoolAssignment) string {
	if r.Blocked {
		return "released orphaned pool work: " + r.ID + " (assignee cleared; it stays blocked until its hold is lifted)"
	}
	return "released orphaned pool work: " + r.ID
}
