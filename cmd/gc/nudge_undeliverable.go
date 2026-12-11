package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// nudgeOutcomeUndeliverable is the outcome of a session nudge whose target
// session can never take it: nothing is left pending for it.
const nudgeOutcomeUndeliverable = "undeliverable"

// nudgeDeadReasonSessionTerminated is the LastError (and gc:nudge shadow
// terminal reason) of a queued nudge dead-lettered because the session it is
// fenced to will never run again.
const nudgeDeadReasonSessionTerminated = "session-terminated"

// nudgeUndeliverableError is a session nudge refused because its target
// session cannot take it: retired before anything was queued, or refused a
// wake after its item was queued, which was then dead-lettered
// (deadLettered).
type nudgeUndeliverableError struct {
	SessionID    string
	State        string
	deadLettered bool
}

// Error names the session and the state that makes the nudge undeliverable.
func (e *nudgeUndeliverableError) Error() string {
	return fmt.Sprintf("session %s is %s; the nudge is undeliverable", e.SessionID, e.State)
}

// Unwrap reports the refusal as a closed session.
func (e *nudgeUndeliverableError) Unwrap() error { return session.ErrSessionClosed }

// nudgeSessionTerminatedError is a managed wake refused by a wake conflict
// whose queued nudge was rolled back to Dead as session-terminated. Its text
// is the conflict's, and it unwraps to the conflict.
type nudgeSessionTerminatedError struct {
	conflict *session.WakeConflictError
}

// Error is the wake conflict's text.
func (e *nudgeSessionTerminatedError) Error() string { return e.conflict.Error() }

// Unwrap returns the wake conflict.
func (e *nudgeSessionTerminatedError) Unwrap() error { return e.conflict }

// undeliverableWakeConflict turns a wake conflict whose queued nudge was
// dead-lettered (nudgeSessionTerminatedError) into the session nudge's
// undeliverable refusal, reasoned as gc session wake reasons the conflict.
// Any other error is returned unchanged.
func undeliverableWakeConflict(err error) error {
	var terminated *nudgeSessionTerminatedError
	if !errors.As(err, &terminated) {
		return err
	}
	conflict := terminated.conflict
	return &cliMessageRefusal{
		why: cliOpWakeConflictReason(conflict.State),
		err: &nudgeUndeliverableError{SessionID: conflict.SessionID, State: conflict.State, deadLettered: true},
	}
}

// nudgeFenceRetired reports whether the session row a nudge is fenced to (or
// targets) is retired for good: session.LifecycleRetired, or a closed named
// row whose identity cfg no longer declares, which the reconciler will not
// reopen. Retirement is absorbing, so the verdict cannot race a resume.
func nudgeFenceRetired(cfg *config.City, persisted session.PersistedResponse) bool {
	if session.LifecycleRetired(persisted.Status, persisted.Metadata) {
		return true
	}
	if !session.LifecycleClosed(persisted.Status, persisted.Metadata) {
		return false
	}
	identity := strings.TrimSpace(persisted.Metadata[session.NamedSessionIdentityMetadata])
	return identity != "" && config.FindNamedSession(cfg, identity) == nil
}

// refuseNudgeToRetiredSession refuses the nudge as undeliverable, before
// anything is queued or typed, when it would be an orphan: target's session
// row, read once through sessions, is retired (nudgeFenceRetired) and no seat
// serves its queue key, judged against the open-session census as the
// retired-fence sweep judges a queued item (findNudgeKeySeat). A retired row
// whose key a seat still serves (an open successor holding its alias, say)
// is not refused: its queued item reaches that seat. A target without a
// session row or a store is not judged. A failed read is returned as an
// error, never read as retired.
func refuseNudgeToRetiredSession(target nudgeTarget, sessions *session.Store) error {
	if sessions == nil || target.sessionID == "" {
		return nil
	}
	_, persisted, err := sessions.GetPersistedResponse(target.sessionID)
	if err != nil {
		return fmt.Errorf("checking session %q before nudge: %w", target.sessionID, err)
	}
	if !nudgeFenceRetired(target.cfg, persisted) {
		return nil
	}
	census, err := readNudgeSeatCensus(target.cityPath, target.cfg, sessions)
	if err != nil {
		return fmt.Errorf("checking session %q before nudge: %w", target.sessionID, err)
	}
	if findNudgeKeySeat(target.cfg, census.openTargets, target.agentKey()) {
		return nil
	}
	return &cliMessageRefusal{why: cliOpRefusedSessionClosed, err: &nudgeUndeliverableError{SessionID: target.sessionID, State: string(session.BaseStateClosed)}}
}

// sessionNudgeUndeliverableFailure is the --json answer of an undeliverable
// session nudge. It is the shared failure envelope
// (schemas/failure.schema.json), error.code "undeliverable", so ok:false
// always arrives with its error object, the shape a same-key rerun's
// op_already_failed refusal answers in too. What was refused and why rides
// along under the schema's additionalProperties: the target and delivery
// mode, queued:false and the undeliverable outcome, the op's refused reason,
// the session's lifecycle state, and the op and key that back the run.
type sessionNudgeUndeliverableFailure struct {
	jsonSchemaErrorPayload
	Target       string `json:"target"`
	SessionID    string `json:"session_id,omitempty"`
	SessionName  string `json:"session_name,omitempty"`
	Delivery     string `json:"delivery"`
	Queued       bool   `json:"queued"`
	Outcome      string `json:"outcome"`
	Reason       string `json:"reason"`
	SessionState string `json:"session_state"`
	OpID         string `json:"op_id,omitempty"`
	Key          string `json:"key,omitempty"`
}

// writeUndeliverableSessionNudge reports an undeliverable nudge and exits 1:
// one stderr line, and under --json the sessionNudgeUndeliverableFailure
// envelope, which the op's end does not repeat.
func writeUndeliverableSessionNudge(target nudgeTarget, mode nudgeDeliveryMode, jsonOutput bool, err error, op *cliOp, stdout, stderr io.Writer) (int, bool) {
	var undeliverable *nudgeUndeliverableError
	if !errors.As(err, &undeliverable) {
		return 0, false
	}
	reason := cliOpRefusedSessionClosed
	var refusal *cliMessageRefusal
	if errors.As(err, &refusal) {
		reason = refusal.why
	}
	disposition := "nothing was queued"
	if undeliverable.deadLettered {
		disposition = "the queued nudge was dead-lettered as " + nudgeDeadReasonSessionTerminated
	}
	message := fmt.Sprintf("gc session nudge: %s: session %s is %s (%s); %s", nudgeOutcomeUndeliverable, undeliverable.SessionID, undeliverable.State, target.agentKey(), disposition)
	fmt.Fprintln(stderr, message) //nolint:errcheck // best-effort stderr
	if !jsonOutput {
		return 1, true
	}
	op.markResultWritten()
	failure := sessionNudgeUndeliverableFailure{
		jsonSchemaErrorPayload: jsonSchemaErrorPayload{
			SchemaVersion: "1",
			Error:         jsonSchemaErrorDetail{Code: nudgeOutcomeUndeliverable, Message: message, ExitCode: 1},
		},
		Target:       target.agentKey(),
		SessionID:    target.sessionID,
		SessionName:  target.sessionName,
		Delivery:     string(mode),
		Outcome:      nudgeOutcomeUndeliverable,
		Reason:       reason,
		SessionState: undeliverable.State,
	}
	failure.OpID, failure.Key, _ = op.jsonFields()
	if writeErr := writeCLIJSONLine(stdout, failure); writeErr != nil {
		fmt.Fprintf(stderr, "gc session nudge: writing JSON result: %v\n", writeErr) //nolint:errcheck // best-effort stderr
	}
	return 1, true
}

// notDormantSessionNudgeNote is the queued-nudge note for a session that is
// not running and whose wake was not requested because its row is not
// dormant (draining, say): draining is not absorbing, so the nudge stays
// queued, and the note says what becomes of it. The row's state is read
// through sessions; a failed read is warned on stderr and leaves no note.
func notDormantSessionNudgeNote(target nudgeTarget, sessions *session.Store, stderr io.Writer) string {
	_, persisted, err := sessions.GetPersistedResponse(target.sessionID)
	if err != nil {
		fmt.Fprintf(stderr, "gc session nudge: warning: reading session %s state for the queued nudge's note: %v\n", target.sessionID, err) //nolint:errcheck // best-effort stderr
		return ""
	}
	state := strings.TrimSpace(persisted.Metadata["state"])
	if state == "" {
		state = string(session.ProjectLifecycle(session.LifecycleInputFromMetadata(persisted.Status, persisted.Metadata)).BaseState)
	}
	return fmt.Sprintf(" (session %s is %s; no wake was requested; it is delivered when the session next runs, or dead-lettered as %s if it closes for good)",
		target.sessionID, state, nudgeDeadReasonSessionTerminated)
}
