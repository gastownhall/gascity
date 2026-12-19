package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gastownhall/gascity/internal/beads"
)

// hookCurrentBackChannel is the seam `gc hook current` opens its city's claim
// back-channel through, overridable in tests.
var hookCurrentBackChannel = openClaimBackChannel

func newHookCurrentCmd(stdout, stderr io.Writer) *cobra.Command {
	var idOnly bool
	cmd := &cobra.Command{
		Use:   "current",
		Short: "Print the work bead this session most recently claimed",
		Long: `Prints the work bead this session most recently claimed with gc hook --claim,
while that bead is still the session's own.

The claim protocol stamps the claimed bead id onto the calling session's own
bead, because the environment cannot name it: $GC_BEAD_ID exists only in the
controller's dispatch condition environment, never in a session shell, and no
session shell carries the id of the bead that triggered its spawn. A
demand-spawned session sees only $GC_SPAWN_ORIGIN=demand, a presence marker
that names no bead; the pool is pull. A formula step that must close the bead
it is running reads the stamp back here:

    BEAD_ID="${GC_BEAD_ID:-$(gc hook current --id-only)}"

The stamp is checked against the bead it names before it is printed. Handing
the bead on (gc bd update <bead> --status=open --assignee=<other>) does not
clear the stamp, so a bead that is no longer the session's own is refused: one
assigned to an identity that is none of the session's, one released to the
queue (open, with no assignee), and one another session has claimed since. A
closed claim is finished, not taken, and is still printed, unless another
session claimed it before it closed. A bead handed to a name the session
shares with other sessions (its pool's template, say) still reads as its own
until another session claims it.

The calling session is taken from $GC_SESSION_ID. Exits 1 when there is no
session identity, when the session has claimed nothing, when the claimed bead
cannot be read, when it is no longer the session's own, and when the city
config, which names some of the session's identities, does not load and the
bead is not closed and is assigned to none of the others, so a caller that
cannot name its bead fails loudly instead of skipping its own work or closing
someone else's.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return exitForCode(cmdHookCurrent(idOnly, stdout, stderr))
		},
	}
	cmd.Flags().BoolVar(&idOnly, "id-only", false, "print only the bead id, with no surrounding context")
	return cmd
}

// cmdHookCurrent resolves the calling session from the environment and prints
// its current claim. It is the thin env+city root over doHookCurrent, which
// holds the whole decision so it can be exercised without a city on disk.
func cmdHookCurrent(idOnly bool, stdout, stderr io.Writer) int {
	sessionID := strings.TrimSpace(os.Getenv("GC_SESSION_ID"))
	if sessionID == "" {
		fmt.Fprintln(stderr, "gc hook current: no session identity (set $GC_SESSION_ID); only a session that claimed work has a current bead") //nolint:errcheck
		return 1
	}
	// One composed city config for the whole invocation: the store open, the
	// back-channel's own load and the claim's read (loadWaitDependencyBead)
	// each load it, and without the scope each load walks city.toml and every
	// pack include again (see beginInvocationConfigMemo).
	defer beginInvocationConfigMemo()()
	back, err := hookCurrentBackChannel()
	if err != nil {
		fmt.Fprintf(stderr, "gc hook current: %v\n", err) //nolint:errcheck
		return 1
	}
	return doHookCurrent(back, sessionID, idOnly, stdout, stderr)
}

// doHookCurrent prints the bead id stamped on sessionID's bead by the claim
// protocol, while that bead is still the session's own. It exits 1 — never 0
// with empty output — when nothing is stamped, when the stamped bead cannot be
// read, and when it has left the session: the whole point of the back-channel
// is that a step which cannot name its own bead must fail loudly rather than
// let a caller substitute an empty string and skip the close it owes, or close
// a bead that is someone else's now.
//
// The stamp is judged against the bead as sessionOwnsLiveClaim judges it
// (claimLeftReason, against claimOwnAssignees): a hand-off passes through to bd
// and clears neither the stamp nor the bead's gc.session_id, so the bead's own
// record decides. A closed claim is still printed: it is finished, not taken,
// and a step that runs after the close may still read it. It is refused only
// when another session claimed it before it closed (claimTakenReason): the
// session handed it on and its new holder finished it, and a step writing to
// "its" bead would write to the other agent's.
//
// When the city config did not load (back.cfgErr), the forms it names are
// missing from the session's identities, and a claim assigned to none of the
// forms left may still be the session's: it exits 1 naming the config error,
// instead of calling the claim someone else's. A claim its status or
// gc.session_id ended is judged as it is with the config, which changes
// neither.
//
// A bead handed to a name other sessions share with this one (its pool's
// template) still reads as this session's until another session claims it:
// claimOwnAssignees takes the session's forms wide, as the live-claim veto
// needs them.
func doHookCurrent(back claimBackChannel, sessionID string, idOnly bool, stdout, stderr io.Writer) int {
	info, err := back.sessions.Get(sessionID)
	if err != nil {
		fmt.Fprintf(stderr, "gc hook current: %v\n", err) //nolint:errcheck
		return 1
	}
	beadID := strings.TrimSpace(info.CurrentClaimBeadID)
	if beadID == "" {
		fmt.Fprintf(stderr, "gc hook current: session %s has no current claim (nothing claimed through gc hook --claim)\n", sessionID) //nolint:errcheck
		return 1
	}
	work, err := back.claimed(beadID)
	if errors.Is(err, beads.ErrNotFound) {
		fmt.Fprintf(stderr, "gc hook current: session %s's current claim %s is in no store of this city\n", sessionID, beadID) //nolint:errcheck
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "gc hook current: reading session %s's current claim %s: %v\n", sessionID, beadID, err) //nolint:errcheck
		return 1
	}
	var why string
	if work.Status == "closed" {
		why = claimTakenReason(work, info.ID)
	} else {
		why = claimLeftReason(work, info.ID, claimOwnAssignees(info, back.cfg))
	}
	if why != "" {
		if back.cfgErr != nil && claimEndedReason(work, info.ID) == "" {
			// Only the assignee says the claim left, and it was compared
			// without the forms config names.
			fmt.Fprintf(stderr, "gc hook current: cannot tell whether %s is still session %s's claim: it is assigned to %s, and the city config, which names some of the session's identities, did not load: %v\n", beadID, sessionID, strings.TrimSpace(work.Assignee), back.cfgErr) //nolint:errcheck
			return 1
		}
		fmt.Fprintf(stderr, "gc hook current: %s is no longer session %s's claim: %s\n", beadID, sessionID, why) //nolint:errcheck
		return 1
	}
	if idOnly {
		fmt.Fprintln(stdout, beadID) //nolint:errcheck
		return 0
	}
	fmt.Fprintf(stdout, "%s (claimed by session %s)\n", beadID, sessionID) //nolint:errcheck
	return 0
}
