package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// A claim whose write fails has not necessarily failed. A Beads Cloud gateway
// that loses the cell's answer replies 502 outcome_unknown ("it may have been
// applied"), and a timeout or a dropped connection says no more: the claim may
// have landed. Treating that as "not claimed" walks away from a bead this
// session now holds. A cell serves no reclaim or sweep, so nothing hands such
// a bead back. Retrying blindly is no answer either. So a failed claim is
// settled by reading the bead back:
//
//   - in_progress and assigned to the claim's actor: the claim landed, and it
//     is ours;
//   - in progress for someone else, or closed: the same answer a refused
//     claim gives (a lost race);
//   - anything else, or gone: the claim failed, as reported;
//   - unreadable: nobody can say, so the caller stops rather than claim other
//     work (errHookClaimUnresolved).
//
// "Assigned to the claim's actor" is an exact match in the hook and the by-id
// door, a deliberate choice narrower than bd. A claim that writes the row
// records its actor verbatim in every store (bd, SQLiteStore, the native
// store), so a claim of ours that landed reads back exactly so. bd also
// answers success, writing nothing, when the row is already in progress under
// a spelling that folds to the actor's (actorMatches), but the hook's success
// path checks identity exactly on top of bd's answer, and SQLiteStore's
// same-owner re-claim is exact too, so exact keeps failure and success in
// agreement there. The `gc bd update --claim` passthrough answers for bd
// instead, so it accepts bd's fold (bdClaimHeldBy), as the unleased
// heartbeat check does.

// errHookClaimUnresolved marks a claim whose write failed and whose bead could
// not be read back either, so whether this session now holds the bead is
// unknown. The claim tiers stop on it: claiming other work, or draining, would
// strand the bead if the claim did land.
var errHookClaimUnresolved = errors.New("claim outcome unknown")

// claimLandedFor reports whether b is in the state a claim by actor leaves:
// in progress and assigned to actor.
func claimLandedFor(b beads.Bead, actor string) bool {
	actor = strings.TrimSpace(actor)
	return actor != "" &&
		strings.EqualFold(strings.TrimSpace(b.Status), "in_progress") &&
		strings.TrimSpace(b.Assignee) == actor
}

// bdClaimHeldBy reports whether b shows the claim bd would answer as held by
// actor: in progress and assigned to actor, or to a spelling bd folds alike
// (config.CanonicalActor is bd's actorMatches fold). The passthrough answers
// for bd, and bd's re-claim of a row held under a folded spelling succeeds
// without writing it.
func bdClaimHeldBy(b beads.Bead, actor string) bool {
	actor = strings.TrimSpace(actor)
	holder := strings.TrimSpace(b.Assignee)
	return actor != "" && holder != "" &&
		strings.EqualFold(strings.TrimSpace(b.Status), "in_progress") &&
		(holder == actor || config.CanonicalActor(holder) == config.CanonicalActor(actor))
}

// claimLostTo reports whether b shows that a claim by actor could not have
// landed: another actor has the bead in progress, or it is closed. Either is
// what a claim refused by the bead's own state reports. An open bead assigned
// to another name is not counted: bd lets any actor claim one assigned to a
// claim-pool alias, so such a row proves only that this claim did not land.
func claimLostTo(b beads.Bead, actor string) bool {
	status := strings.TrimSpace(b.Status)
	holder := strings.TrimSpace(b.Assignee)
	return strings.EqualFold(status, "closed") ||
		(strings.EqualFold(status, "in_progress") && holder != "" && holder != strings.TrimSpace(actor))
}

// settleFailedHookClaim decides what a claim of beadID for assignee did, given
// the error its write returned, by reading the bead back through get. It
// returns what hookClaimThroughStore returns for the same state.
//
// Three errors are returned unchanged and nothing is read, because each already
// proves the write never ran: the bead is not in this store (the class route
// escalates on exactly that), the binding refused the claim outright, or the id
// is a wisp the binding cannot claim. A read that finds no such bead proves the
// same as the first, and its not-found is returned with the claim's error.
func settleFailedHookClaim(beadID, assignee string, claimErr error, get func(string) (beads.Bead, error)) (beads.Bead, bool, error) {
	if hookClaimBeadIsElsewhere(claimErr) || hookClaimBindingRefusedTheClaim(claimErr) || hookClaimBeadIsAWisp(claimErr) {
		return beads.Bead{}, false, claimErr
	}
	current, err := get(beadID)
	switch {
	case errors.Is(err, beads.ErrNotFound):
		// Nothing here for the claim to have landed on. The read's not-found
		// travels with the claim's error: it is the proof the class route
		// escalates on and the ready tier skips on (hookClaimBeadIsElsewhere),
		// so neither has to read the bead a second time to learn it.
		return beads.Bead{}, false, fmt.Errorf("%w; reading %s back: %w", claimErr, beadID, err)
	case err != nil:
		return beads.Bead{}, false, fmt.Errorf("%w: claiming %s failed (%w), and reading it back failed: %w", errHookClaimUnresolved, beadID, claimErr, err)
	case claimLandedFor(current, assignee):
		return current, true, nil
	case claimLostTo(current, assignee):
		return current, false, nil
	default:
		return beads.Bead{}, false, claimErr
	}
}

// bdClaimPassthrough reports whether args is a plain claim, `update <id>
// --claim` with at most --json beside it, and returns the id and whether bd
// was asked for JSON. It is the shape the by-id door serves as a claim
// (parseBdByIDUpdateArgs). Only that shape is settled after a failure: an
// update that also sets fields may have applied them too, which a read of the
// assignee cannot confirm.
func bdClaimPassthrough(args []string) (id string, jsonOut bool, ok bool) {
	if len(args) < 2 || args[0] != "update" {
		return "", false, false
	}
	op, _, served := parseBdByIDUpdateArgs(args[1:])
	if !served || op.Verb != bdByIDClaim || strings.TrimSpace(op.ID) == "" {
		return "", false, false
	}
	return op.ID, op.JSON, true
}

// answerBdClaimFailure is the bd CLI passthrough's edge for `gc bd update <id>
// --claim`. Given bd's buffered output and a failed exit, it reads the bead
// back: when the claim landed for the caller's actor (bdEnvActor, matched with
// bd's fold: bdClaimHeldBy), gc answers as a successful claim does (bd's own
// line, or the bead as JSON) and notes on stderr why. answered is false
// otherwise, and the caller replays bd's output and exit as they were,
// followed by note when it is not empty: a read that failed leaves the claim's
// outcome unknown, and the caller must not take bd's failure for "not
// claimed".
//
// bd's refusals by the bead's own state (held by another actor, not claimable)
// are never settled: bd already knows the answer, and the read could only
// agree with it.
func answerBdClaimFailure(exitCode int, bdStdout, bdStderr *bytes.Buffer, id string, jsonOut bool, env []string, get func(string) (beads.Bead, error), stdout, stderr io.Writer) (code int, answered bool, note string) {
	if exitCode <= 0 {
		return 0, false, ""
	}
	actor := bdEnvActor(env)
	if actor == "" {
		return 0, false, ""
	}
	failure := strings.TrimSpace(bdStderr.String() + "\n" + bdStdout.String())
	if beads.IsBdClaimConflictText(failure) {
		return 0, false, ""
	}
	current, err := get(id)
	switch {
	case errors.Is(err, beads.ErrNotFound):
		return 0, false, ""
	case err != nil:
		return 0, false, fmt.Sprintf("gc bd: the claim of %s may still have landed: reading it back failed: %v. Check `gc bd show %s` before you treat it as unclaimed.\n", id, err, id)
	case !bdClaimHeldBy(current, actor):
		return 0, false, ""
	}
	fmt.Fprintf(stderr, "gc bd: bd reported the claim of %s as failed (%s), but %s is in progress and assigned to %s: the claim landed\n", id, claimFailureLine(failure), id, strings.TrimSpace(current.Assignee)) //nolint:errcheck // best-effort stderr
	if jsonOut {
		return printBdByIDBead(current, true, "", stdout, stderr), true, ""
	}
	fmt.Fprintf(stdout, "✓ Updated issue: %s — %s\n", current.ID, current.Title) //nolint:errcheck // best-effort stdout
	return 0, true, ""
}

// claimFailureLine is text's first non-blank line, for quoting bd's multi-line
// claim failure on one line.
func claimFailureLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}
