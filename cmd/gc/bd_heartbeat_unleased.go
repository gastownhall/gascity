package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/steveyegge/beads/issueops"
)

// heartbeatCapability is the capability a `bd connect` (http) server
// advertises when it keeps claim leases. A Beads Cloud cell does not serve
// it, so bd refuses every heartbeat there before it dials.
const heartbeatCapability = "issues.heartbeat"

// beadReader is the one store read an unleased heartbeat needs.
type beadReader interface {
	Get(id string) (beads.Bead, error)
}

// heartbeatClaim is gc's answer to a heartbeat the server cannot serve: what
// the bead's own row says about the caller's claim. held is false when the
// bead is gone, closed, released or held by someone else, and reason then
// says which; readErr is set when the row could not be read at all.
type heartbeatClaim struct {
	id      string
	held    bool
	bead    beads.Bead
	reason  string
	readErr error
}

// isHeartbeatCapabilityRefusal reports whether err is a server's refusal of a
// heartbeat because it does not advertise issues.heartbeat. In process, the
// beads library's http client refuses with a *wire.CapabilityError, which
// unwraps to an issueops.ErrUnsupported naming the token. Through the bd CLI
// the refusal arrives as bd's text (bdHeartbeatCapabilityRefused).
func isHeartbeatCapabilityRefusal(err error) bool {
	if err == nil {
		return false
	}
	var unsupported *issueops.ErrUnsupported
	if errors.As(err, &unsupported) && unsupported != nil && strings.EqualFold(unsupported.Capability, heartbeatCapability) {
		return true
	}
	return bdHeartbeatCapabilityRefused(err.Error())
}

// bdHeartbeatCapabilityRefused reports whether text is bd's refusal of a
// heartbeat for want of the issues.heartbeat capability. The shapes:
//
//   - OSS bd 1.3 through 1.4, at the handshake: `bd serve at <url>
//     (bd_version <v>) does not advertise capability "issues.heartbeat",
//     which heartbeatIssue requires`;
//   - OSS bd's http store: `... (capability "issues.heartbeat" not
//     advertised ...)`;
//   - the Enterprise bd build, which classifies the command before it dials:
//     `bd heartbeat requires server capability "issues.heartbeat"; bd serve
//     at <url> (bd_version <v>) does not advertise it ...`, the shape
//     isBdBlockedUnsupported matches for `bd blocked`.
//
// Any other heartbeat failure, such as a lost or foreign claim, is not this
// refusal.
func bdHeartbeatCapabilityRefused(text string) bool {
	msg := strings.ToLower(text)
	if !strings.Contains(msg, heartbeatCapability) {
		return false
	}
	return strings.Contains(msg, "does not advertise capability") ||
		strings.Contains(msg, "requires server capability") ||
		(strings.Contains(msg, "not supported by the") && strings.Contains(msg, "not advertised"))
}

// bdEnvActor is the actor a bd write names, as bd resolves it from the
// environment: BEADS_ACTOR, then the deprecated BD_ACTOR. It is the actor a
// heartbeat names for its claim and the one a claim records. bd falls back to
// git's user.name and $USER past those, which gc does not reproduce, so it
// returns "" there and no claim is checked or settled on the caller's behalf.
func bdEnvActor(env []string) string {
	if actor := hookClaimEnvValue(env, "BEADS_ACTOR"); actor != "" {
		return actor
	}
	return hookClaimEnvValue(env, "BD_ACTOR")
}

// checkUnleasedHeartbeat answers a heartbeat of id that refusal turned down.
// When refusal is a missing issues.heartbeat capability and actor is known,
// the server keeps no claim lease to refresh, so the heartbeat's one remaining
// job is to tell the caller whether the claim is still theirs: the bead must
// be in_progress and assigned to actor. It reads the row and never writes, so
// it cannot take a claim back from anyone. handled is false for every other
// refusal, or without an actor, and the caller reports refusal as it is.
//
// It is store-shaped on purpose: the bd CLI passthrough calls it with bd's
// failure, and an in-process heartbeat can call it with the library's typed
// refusal.
func checkUnleasedHeartbeat(reader beadReader, id, actor string, refusal error) (heartbeatClaim, bool) {
	if strings.TrimSpace(actor) == "" || !isHeartbeatCapabilityRefusal(refusal) {
		return heartbeatClaim{}, false
	}
	claim := heartbeatClaim{id: id}
	bead, err := reader.Get(id)
	switch {
	case errors.Is(err, beads.ErrNotFound):
		claim.reason = "it no longer exists"
		return claim, true
	case err != nil:
		claim.readErr = err
		return claim, true
	}
	claim.bead = bead
	switch {
	case bead.Status != "in_progress":
		claim.reason = fmt.Sprintf("its status is %q", bead.Status)
	case strings.TrimSpace(bead.Assignee) == "":
		claim.reason = "it is unassigned"
	case bead.Assignee != actor && config.CanonicalActor(bead.Assignee) != config.CanonicalActor(actor):
		// bd judges a holder by its canonical actor, so spellings that fold
		// alike (rig--worker, rig/worker) name the same holder.
		claim.reason = fmt.Sprintf("it is assigned to %q, and you are %q", bead.Assignee, actor)
	default:
		claim.held = true
	}
	return claim, true
}

// writeHeartbeatClaim reports claim the way a heartbeat reports itself, and
// returns the exit code: 0 while the claim is held, 1 otherwise, so a worker
// told to stop when its heartbeat fails stops exactly when its claim is gone.
func writeHeartbeatClaim(claim heartbeatClaim, stdout, stderr io.Writer) int {
	const why = "this server keeps no claim lease, so gc checked the claim instead"
	switch {
	case claim.readErr != nil:
		fmt.Fprintf(stderr, "gc bd heartbeat: %s; reading %s failed: %v\n", why, claim.id, claim.readErr) //nolint:errcheck // best-effort stderr
		return 1
	case !claim.held:
		fmt.Fprintf(stderr, "gc bd heartbeat: %s is no longer yours: %s (%s)\n", claim.id, claim.reason, why) //nolint:errcheck // best-effort stderr
		return 1
	}
	fmt.Fprintf(stdout, "✓ Heartbeat %s — %s (claim held; this server keeps no lease to refresh)\n", claim.id, claim.bead.Title) //nolint:errcheck // best-effort stdout
	return 0
}

// answerBdHeartbeatRefusal is the bd CLI passthrough's edge for a heartbeat:
// given bd's buffered output and exit, it answers a missing-capability refusal
// with the claim check. answered is false when bd succeeded or failed for any
// other reason; the caller then replays bd's output and exit as they were.
func answerBdHeartbeatRefusal(exitCode int, bdStdout, bdStderr *bytes.Buffer, id string, env []string, reader func() beadReader, stdout, stderr io.Writer) (code int, answered bool) {
	if exitCode <= 0 {
		return 0, false
	}
	refusal := errors.New(strings.TrimSpace(bdStderr.String() + "\n" + bdStdout.String()))
	actor := bdEnvActor(env)
	if actor == "" || !isHeartbeatCapabilityRefusal(refusal) {
		return 0, false
	}
	claim, handled := checkUnleasedHeartbeat(reader(), id, actor, refusal)
	if !handled {
		return 0, false
	}
	return writeHeartbeatClaim(claim, stdout, stderr), true
}
