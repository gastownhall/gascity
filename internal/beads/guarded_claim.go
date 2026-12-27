package beads

import (
	"errors"
	"fmt"
	"strings"
)

// D38: a claim on an HTTP-served scope (`bd connect`, backend "http") is a
// guarded assignment, not the server's claim operation.
//
// The hosted Beads Cloud gateway overwrites the top-level `actor` of every
// issue write with the caller's verified subject. Every agent of a local city
// shares the developer's credential, so a claim bd sends as the server's claim
// (`bd update <id> --claim`: `PATCH ... {claim: true, actor: <session>}`) is
// stored with the developer's `usr_` subject as the holder. Two agents then
// both "win" one bead (the server sees an idempotent re-claim by one holder),
// no agent's `assignee == session` work query finds the bead it claimed, and
// the agent a bead was slung to cannot claim it.
//
// An assignment rides in the nested `patch.assignee`, which the gateway does
// not stamp. So on an http scope gc claims by writing status=in_progress and
// assignee=<session> under two compare-and-set guards bd serve checks inside
// its writing transaction (`--if-status open --if-assignee ''`, or
// `--if-assignee <session>` for a bead slung to the session). The actor,
// created_by and event provenance still carry the verified human, exactly as
// before.
//
// gc cannot tell a stamping gateway from a direct `bd serve` on the wire, and
// the guarded assignment is correct on both, so every http scope takes it.
// Every other scope keeps bd's own claim, byte for byte.
//
// WHAT THE SERVER'S CLAIM DID THAT THIS DOES NOT, recorded so a later reader
// does not assume parity:
//
//   - Eligibility is the BUILT-IN open status only. A server's claim also
//     accepts a configured active status (status.custom) and an assignee
//     configured as a claim.pools alias. gc's own work is open/unassigned or
//     open/slung, so neither is reached by gc's claim paths today.
//   - No serve-side lease is minted, so serve heartbeats (holder-fenced on the
//     stamped actor) are not part of a hosted claim. gc releases with
//     ReleaseIfCurrent/TransferIfCurrent, which fence on the nested assignee.
//
// The hosted gateway treats a write that sets status=in_progress and a
// non-empty assignee in one request as a claim, so the scope gate is at parity
// with `PATCH ... {claim: true}`: the token needs beads:issues.claim on top of
// beads:issues.update.
//
// ON THE HOSTED GATEWAY THE HOLDER IS THE SESSION AND THE ACTOR IS THE HUMAN,
// as it already was for a slung bead. The serve's actor-fenced verbs (a close
// without force, a heartbeat, an unclaim without an expected assignee) compare
// the stamped actor with the holder, so they refuse a session's own bead
// there. gc's own closes force and its releases and transfers carry
// --if-assignee, so gc's paths are unaffected. An agent's `gc bd update
// --claim`, `gc bd heartbeat` and `gc bd close` are served from the recorded
// holder on an http scope (cmd/gc/bd_hosted_session_verbs.go); a bare `bd`
// run outside gc is not.

// claimAssignFunc writes status=in_progress, assignee=<claimant> only while the
// bead is open and its assignee equals expectedAssignee ("" = unassigned). It
// reports landed=false, with nothing written, when either guard missed. When
// it landed it may return the post-write bead; a zero Bead asks the caller to
// read it back.
type claimAssignFunc func(expectedAssignee string) (bead Bead, landed bool, err error)

// claimByGuardedAssignment runs the guarded-assignment claim for assignee and
// classifies the result in the Claim idiom: (bead, true, nil) won,
// (Bead{}, false, nil) lost to another holder or an ineligible status, and an
// error for anything else, a missing bead included (ErrNotFound).
//
// The common case is one write: an unassigned open bead. A guard miss reads
// the row once to tell apart the three facts the miss can mean:
//
//   - the bead is in_progress for assignee already: an idempotent re-claim,
//     or an earlier attempt of this claim that committed before its answer
//     was lost; won, nothing more is written;
//   - the bead is open and assigned to assignee (slung to it): the claim is
//     retried once with expected_assignee=assignee;
//   - anything else: another holder, or a status that is not claimable; lost.
func claimByGuardedAssignment(id, assignee string, assign claimAssignFunc, get func(string) (Bead, error)) (Bead, bool, error) {
	assignee = strings.TrimSpace(assignee)
	if assignee == "" {
		return Bead{}, false, fmt.Errorf("claiming bead %q: empty assignee", id)
	}
	won := func(bead Bead) (Bead, bool, error) {
		if bead.ID != "" {
			return bead, true, nil
		}
		current, err := get(id)
		if err != nil {
			return Bead{}, false, fmt.Errorf("claiming bead %q: reading the claimed bead: %w", id, err)
		}
		return current, true, nil
	}
	bead, landed, err := assign("")
	if err != nil {
		return Bead{}, false, err
	}
	if landed {
		return won(bead)
	}
	for attempt := 0; ; attempt++ {
		current, err := get(id)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return Bead{}, false, fmt.Errorf("claiming bead %q: %w", id, err)
			}
			return Bead{}, false, fmt.Errorf("claiming bead %q: reading the refused claim's bead: %w", id, err)
		}
		if strings.TrimSpace(current.Assignee) != assignee {
			return Bead{}, false, nil
		}
		switch current.Status {
		case claimInProgress:
			return current, true, nil
		case "open":
			if attempt > 0 {
				// The slung retry missed and the row still reads open for
				// assignee: something moved under both writes. Report the
				// loss rather than loop; the caller's next pass decides again.
				return Bead{}, false, nil
			}
			bead, landed, err = assign(assignee)
			if err != nil {
				return Bead{}, false, err
			}
			if landed {
				return won(bead)
			}
		default:
			return Bead{}, false, nil
		}
	}
}

// claimInProgress is the status a guarded-assignment claim writes.
const claimInProgress = "in_progress"

// claimAssignmentOpts is the write of a guarded-assignment claim.
func claimAssignmentOpts(assignee string) UpdateOpts {
	status, holder := claimInProgress, assignee
	return UpdateOpts{Status: &status, Assignee: &holder}
}
