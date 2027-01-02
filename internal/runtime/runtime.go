// Package runtime defines the interface for agent runtime management.
//
// Callers depend on [Provider] for lifecycle and attach operations.
// The tmux subpackage provides the production implementation;
// [Fake] provides a test double with spy capabilities.
package runtime //nolint:revive // shadows stdlib runtime; isolated to internal

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErrSessionExists reports that the runtime already has a live session with the
// requested name.
var ErrSessionExists = errors.New("session already exists")

// ErrSessionInitializing reports that a session's infrastructure exists but is
// still starting up (e.g., K8s pod is running but tmux hasn't started yet).
// Callers should back off and retry rather than treating it as a failure.
var ErrSessionInitializing = errors.New("session is initializing")

// ErrExistingSessionInitializing is the narrower form of ErrSessionInitializing
// returned when Start found infrastructure that already existed before the
// attempt (for example, a young Kubernetes pod). Callers that minted identity
// before Start can use it to restore the identity still carried by that pod.
var ErrExistingSessionInitializing = errors.New("existing session is initializing")

// ErrInteractionUnsupported reports that a provider does not implement the
// structured pending/respond interaction capability for the requested session.
var ErrInteractionUnsupported = errors.New("session interaction is unsupported")

// ErrPendingInteraction reports that a session is showing a blocking
// interaction (a tool permission prompt or an AskUserQuestion question
// dialog) that must be answered before any text is delivered to it. Typing
// into such a prompt can select one of its options, so providers refuse the
// delivery instead.
var ErrPendingInteraction = errors.New("session has a pending interaction")

// ErrInputClearSkipped reports that a runtime left a session's input box
// alone, or stopped clearing it partway: a client is attached (or the runtime
// cannot tell whether one is), so a human may be typing there, and wiping
// their draft is worse than leaving a stale one (#5192). The runtime checks
// before every key it sends, so no key follows the check that failed; keys
// sent before it may already have deleted part of the draft.
var ErrInputClearSkipped = errors.New("input box left alone: a client may be attached")

// ErrInteractionActionUnavailable reports that the pending interaction offers
// no single option matching the requested response action, so the provider
// sent nothing rather than guess which option to pick.
var ErrInteractionActionUnavailable = errors.New("pending interaction has no option for the requested action")

// ErrInteractionResponseInvalid reports that a response to a pending
// interaction cannot be applied: its action is unknown or not offered by the
// interaction. The interaction stays pending so the caller can answer again.
// A response naming no outstanding request is ErrInteractionGone instead.
var ErrInteractionResponseInvalid = errors.New("interaction response is invalid")

// ErrNudgeRefusedPendingInteraction reports that a nudge was refused because
// the session is blocked on a pending interaction, such as a tool-call
// approval a client has not answered yet. Delivery layers translate it into
// their own refusal (session.ErrPendingInteraction).
var ErrNudgeRefusedPendingInteraction = errors.New("nudge refused: session has a pending interaction")

// ErrInterruptNotSettled reports that Interrupt asked the session to stop its
// current turn but the turn had not ended when the provider's settle bound
// ran out. The session is left running; ending it is an explicit Stop.
var ErrInterruptNotSettled = errors.New("interrupt did not settle the session's turn")

// ErrSessionDiedDuringStartup reports that a provider created a session
// process, but it exited before startup completed successfully.
var ErrSessionDiedDuringStartup = errors.New("session died during startup")

// ExitCodeTempFail is sysexits.h EX_TEMPFAIL. A launched agent command that
// exits with it before startup completes declares a retryable, endpoint-wide
// refusal rather than a session-specific crash. It is the same convention gate
// commands use to report an infrastructure outcome (convergence.GateInfraExitCode).
const ExitCodeTempFail = 75

// ExitCodeNoScreen is sysexits.h EX_NOINPUT: an observe.v1 exec script's
// `peek` of a name whose box has no screen to read (no box, or a dead box
// whose screen is gone). It is an answer, not a failure: an empty screen.
const ExitCodeNoScreen = 66

// ExitCodeInputOutcome is the exit code of a typed non-success input
// outcome: under [ProtocolCapabilityInputOutcome], a driving op (nudge,
// send-keys, interrupt, clear-scrollback) that did not deliver its input
// exits with it and prints exactly one outcome line naming why. It sits
// above the sysexits block and below the shell's and the signals' codes, so
// no killed or unrunnable op produces it; to a gc that does not read the
// token it is an ordinary failure.
const ExitCodeInputOutcome = 80

// ExitCodeFreshCollision is sysexits.h EX_CANTCREAT: a fresh_only `start`,
// `provision` or `launch` refusing a name a box or an agent already holds,
// live or dead, rather than recycling, killing or reusing it.
const ExitCodeFreshCollision = 73

// CapacitySourceExitStatus is the [CapacityError.Source] of a refusal observed
// as the launched command's exit status.
const CapacitySourceExitStatus = "exit_status"

// ErrProviderCapacity reports that a start was refused because a shared
// serving endpoint is at capacity or temporarily unavailable. It is retryable
// and not specific to the session that attempted the start.
var ErrProviderCapacity = errors.New("provider endpoint at capacity")

// CapacityError is returned by providers that observed a capacity refusal at a
// process boundary. It matches both [ErrProviderCapacity] and its cause under
// errors.Is, and its message is exactly the cause's, so logs, pane excerpts,
// and existing string consumers are unchanged.
type CapacityError struct {
	ExitCode int    // the observed exit status
	Source   string // how the refusal was observed, e.g. CapacitySourceExitStatus
	Err      error  // the provider's own error, e.g. one wrapping ErrSessionDiedDuringStartup
}

// Error returns the cause's message unchanged.
func (e *CapacityError) Error() string { return e.Err.Error() }

// Unwrap exposes both the capacity sentinel and the provider's cause.
func (e *CapacityError) Unwrap() []error { return []error{ErrProviderCapacity, e.Err} }

// IsProviderCapacity reports whether err carries a typed capacity refusal.
func IsProviderCapacity(err error) bool { return errors.Is(err, ErrProviderCapacity) }

// ErrSessionNotFound reports that an operation targeted a session the
// runtime does not know about. Benign for Stop() — the session was
// already gone — but fatal for Attach/Send. Providers wrap their own
// internal "not found" conditions with this sentinel so callers can
// dispatch with errors.Is.
var ErrSessionNotFound = errors.New("session not found")

// ErrAgentBlocked reports that the runtime refused to deliver input because
// the agent is waiting on interactive input of its own: a question to the
// user, a permission or trust dialog. Typing into the session then would
// answer that prompt, so the refusal is correct, and it lasts until someone
// answers. Callers holding the input should keep it and retry later instead of
// treating the refusal as a delivery failure. Providers wrap their own
// "blocked" condition with this sentinel so callers can dispatch with
// errors.Is.
var ErrAgentBlocked = errors.New("agent is blocked on interactive input")

// ErrProcessNotConfirmedDead reports that a provider-managed process was sent
// SIGKILL but had not left the run/ready set when the bounded reap wait ran
// out (a process in uninterruptible sleep can outlive its own SIGKILL). The
// process may still be alive, so the error is retryable and is never "gone":
// [IsSessionGone] is false for it, and a teardown caller must keep the
// session's bookkeeping instead of treating Stop as having succeeded.
var ErrProcessNotConfirmedDead = errors.New("process not confirmed dead after SIGKILL")

// ErrNudgeDeliveredUnobserved reports that a nudge reached the session and
// was consumed, but the provider never observed the session start the turn.
// Delivery is proven, so callers must treat the nudge as delivered and must
// not retry it: a retry delivers the message twice. Providers wrap their own
// unobserved-delivery conditions with this sentinel so callers can dispatch
// with errors.Is.
var ErrNudgeDeliveredUnobserved = errors.New("nudge delivered but unobserved")

// NudgeDelivered reports whether a nudge's err means the nudge reached the
// session: nil, or [ErrNudgeDeliveredUnobserved] from any runtime. A caller
// that retries undelivered nudges acks both and never redelivers them.
func NudgeDelivered(err error) bool {
	return err == nil || errors.Is(err, ErrNudgeDeliveredUnobserved)
}

// ErrNudgeDeliveryUnconfirmed reports that a nudge's submit was sent to the
// session but the provider could not confirm it took: the message may have
// been delivered, or may still sit unsubmitted in the session's input.
// Callers that retry may count it as a failed attempt; callers that must not
// deliver twice treat the nudge as possibly delivered. Providers wrap their
// own unconfirmed submits with this sentinel so callers can dispatch with
// errors.Is.
var ErrNudgeDeliveryUnconfirmed = errors.New("nudge delivery unconfirmed")

// ErrNudgeUnsupported reports that a runtime provider does not support
// delivering nudges to a running session (for example, the no-terminal
// subprocess provider). Nothing was delivered, and retrying Nudge on the
// same provider cannot succeed.
var ErrNudgeUnsupported = errors.New("nudge is unsupported by runtime provider")

// ErrNudgeNotSent reports that a nudge failed before any of its input
// reached the session: nothing was delivered, so a retry cannot deliver the
// message twice. Providers wrap their own pre-send failures with this
// sentinel so callers can dispatch with errors.Is.
var ErrNudgeNotSent = errors.New("nudge not sent")

// ErrSessionBusy reports that a nudge was deferred, not delivered: the session
// was running a turn that the provider's submit keys would have interrupted,
// either when the provider's wait for idle ran out (nothing was typed) or
// for the whole submit window after the message was typed (the submit was
// never sent, and the provider cleared the typed message). No submit reached
// the session and nothing the nudge typed is left in its input. Callers must
// treat it as "try later": keep a queued nudge queued and do not count the
// attempt against a delivery cap.
var ErrSessionBusy = errors.New("nudge deferred: session is busy")

// ErrExecUnsupported reports that a provider implements [ExecProvider] but the
// underlying runtime does not implement the RPP `exec` wire op (it answered
// exit 2). Carriers treat this as "fall back to the legacy driving op".
var ErrExecUnsupported = errors.New("runtime does not implement the exec op")

// ErrRuntimeUnavailable reports that a runtime-liveness query could not observe
// the underlying runtime at all — the tmux server was unreachable, the process
// table could not be scanned, etc. It is the runtime-side analog of a partial
// bead-store read: an observation FAILURE, not the fact "no sessions exist". A
// destructive reconciler arm (close-as-orphaned, heal-to-asleep, sweep) must
// treat it as "I could not tell" and defer, exactly as it defers on a partial
// store read (storeQueryPartial) — never as ground truth that every session is
// gone. Providers wrap it (with errors.Is-visible provider-specific causes) so
// callers can dispatch on it with errors.Is.
//
// This is distinct from [PartialListError]. ErrRuntimeUnavailable is the
// single-observation-total-failure signal: zero usable data, used to preserve
// StateCache last-known-good. PartialListError is the multi-backend-merge
// signal: partial-but-usable results from [MergeBackendListResults], which does
// not even emit PartialListError for a total failure. The two are intentionally
// separate signals for separate call paths.
var ErrRuntimeUnavailable = errors.New("runtime unavailable: liveness observation failed")

// ErrRelaunchUnsupported reports that the underlying runtime cannot relaunch the
// agent in a warm box (it is not a [RelaunchProvider], or is conjoined like
// subprocess/acp/t3bridge). Composite/wrapping providers return it from their
// own [RelaunchProvider.Relaunch] when the routed/wrapped backend does not
// support relaunch; the reconciler treats it as "fall back to full Stop+Start".
var ErrRelaunchUnsupported = errors.New("runtime does not support warm-box relaunch")

// ErrStopRefused reports that the provider deliberately left the session
// running (policy, not failure). The runtime is still live; callers must not
// record a stop. Its message, and the message of every error wrapping it, must
// not match [IsSessionGone], or a refusal would read as an idempotent stop.
var ErrStopRefused = errors.New("runtime refused to stop the session")

// ErrStopUnsupported reports that the runtime has no stop operation (exec
// `stop` answered exit 2). It wraps [ErrStopRefused].
var ErrStopUnsupported = fmt.Errorf("%w: stop not implemented", ErrStopRefused)

// ErrMetaUnsupported reports that the runtime has no session metadata store
// (exec get-meta/set-meta answered exit 2). A token read that returns it is
// "absent by construction", never "unverifiable".
var ErrMetaUnsupported = errors.New("runtime does not implement session metadata")

// ErrMetadataNotMirrored reports that SetMeta or RemoveMeta changed the stored
// value, which is in force, but the runtime could not reflect the change onto
// its own view of the session (a UI projection). A caller that needs only the
// value in force may treat the change as done and report the error as a
// warning.
var ErrMetadataNotMirrored = errors.New("session metadata changed but not mirrored by the runtime")

// MetadataNotMirroredError is the error a runtime returns when SetMeta or
// RemoveMeta changed the stored value but could not reflect the change onto its
// own view of the session. It matches [ErrMetadataNotMirrored] and unwraps to
// Cause, so errors.Is still finds the reason (for example
// [ErrRuntimeUnavailable]).
type MetadataNotMirroredError struct {
	Session string
	Key     string
	Cause   error
}

// Error implements error.
func (e *MetadataNotMirroredError) Error() string {
	msg := fmt.Sprintf("%s: %s for %q", ErrMetadataNotMirrored, e.Key, e.Session)
	if e.Cause != nil {
		msg += ": " + e.Cause.Error()
	}
	return msg
}

// Is reports whether target is [ErrMetadataNotMirrored].
func (e *MetadataNotMirroredError) Is(target error) bool {
	return target == ErrMetadataNotMirrored
}

// Unwrap returns the reason the change could not be mirrored.
func (e *MetadataNotMirroredError) Unwrap() error {
	return e.Cause
}

// OnlyMetadataNotMirrored reports whether err consists solely of mirror
// failures: every value landed, and only the runtime's own view of it lags.
// It descends errors.Join and single-error wraps. A [MetadataNotMirroredError]
// anywhere on that path settles its branch regardless of its cause, and so
// does [ErrMetadataNotMirrored] itself. Any other multi-error wrap must consist
// solely of mirror failures in every member.
func OnlyMetadataNotMirrored(err error) bool {
	switch e := err.(type) { //nolint:errorlint // walks the error tree by hand: every member of a join must be a mirror failure, which errors.Is cannot express
	case nil:
		return false
	case *MetadataNotMirroredError:
		return true
	case interface{ Unwrap() []error }:
		members := e.Unwrap()
		if len(members) == 0 {
			return false
		}
		for _, member := range members {
			if !OnlyMetadataNotMirrored(member) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return OnlyMetadataNotMirrored(e.Unwrap())
	}
	return err == ErrMetadataNotMirrored //nolint:errorlint // a leaf of the hand walk above; errors.Is would re-descend what the walk already split
}

// ErrListUnsupported reports that the runtime cannot enumerate sessions (exec
// list-running answered exit 2). It is never a complete empty list.
var ErrListUnsupported = errors.New("runtime does not implement session listing")

// MetaValue folds [ErrMetaUnsupported] into "unset", for readers whose legacy
// behavior treated an unimplemented meta op as an empty value. Every other
// error is returned unchanged.
func MetaValue(v string, err error) (string, error) {
	if errors.Is(err, ErrMetaUnsupported) {
		return "", nil
	}
	return v, err
}

// IsSessionGone reports whether err represents a "the session is not
// there" condition — either ErrSessionNotFound or the legacy provider
// phrasings that predate the sentinel (tmux/subprocess providers may
// still return raw strings). Callers that treat a missing session as
// benign (e.g. bulk Stop) use this helper so the semantics live in one
// place.
//
// A joined error is gone only when every leaf is: a composite's Stop joins a
// failed backend's error with another backend's "not found", and errors.Is
// (or a substring of the joined message) would read that failed kill as gone.
// A wrap over a join is judged by the join, not by the wrap's text. An error
// tree with no join keeps the single-error rule below.
func IsSessionGone(err error) bool {
	// A process that may still be alive is never gone, whatever else the error
	// says: a join with a "not found" leaf or a wrapped ErrSessionNotFound must
	// not certify it dead.
	if errors.Is(err, ErrProcessNotConfirmedDead) {
		return false
	}
	switch wrapped := err.(type) { //nolint:errorlint // walks the error tree by hand: every leaf of a join must be gone, which errors.Is cannot express
	case nil:
		return false
	case interface{ Unwrap() []error }:
		children := wrapped.Unwrap()
		if len(children) == 0 {
			return isSessionGoneLeaf(err)
		}
		for _, child := range children {
			if !IsSessionGone(child) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		if wrapsJoin(wrapped.Unwrap()) {
			return IsSessionGone(wrapped.Unwrap())
		}
	}
	return isSessionGoneLeaf(err)
}

// wrapsJoin reports whether err's single-wrap chain reaches a non-empty join.
func wrapsJoin(err error) bool {
	for err != nil {
		switch wrapped := err.(type) { //nolint:errorlint // walks the wrap chain by hand to find a join
		case interface{ Unwrap() []error }:
			return len(wrapped.Unwrap()) > 0
		case interface{ Unwrap() error }:
			err = wrapped.Unwrap()
		default:
			return false
		}
	}
	return false
}

// isSessionGoneLeaf is IsSessionGone's rule for an error tree with no join.
func isSessionGoneLeaf(err error) bool {
	if errors.Is(err, ErrSessionNotFound) {
		return true
	}
	if errors.Is(err, ErrFenceMismatch) {
		// A miss names a session, whose name may hold the phrases below.
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "session not found") ||
		strings.Contains(msg, "not running") ||
		strings.Contains(msg, "not found") ||
		strings.Contains(msg, tmuxNoServerMessage)
}

// tmuxNoServerMessage is the exact message of tmux.ErrNoServer, the tmux
// provider's missing-server sentinel. This package cannot import tmux, so it
// recognizes that sentinel by its text.
const tmuxNoServerMessage = "no tmux server running"

// StopForCleanup stops the named session on behalf of a teardown caller and
// absorbs a "the session is not there" answer as success.
//
// Teardown paths — close, kill, suspend, restart replacement — care whether
// the session is gone, not whether this call is the one that removed it.
// Providers draw a finer distinction than that on purpose: a missing session
// on a responsive server is idempotent success, while a missing server is an
// uncertain inventory observation the provider is required to surface. A
// missing session is always absorbed. A missing server is absorbed only when
// it is proven: a provider that implements [ServerDeathConfirmer] must confirm
// the server dead, because a live tmux server whose socket file was deleted
// also answers "no server running" while its sessions keep running. A provider
// without that capability keeps the unconfirmed rule. Every other error
// propagates, because a failure must still leave the durable state open
// rather than report a "closed but still running" session. Keeping the rule in
// one place is what stops a new cleanup path from re-deriving it and getting
// it wrong; callers that need the distinction call [Provider.Stop] directly
// and classify with [IsSessionGone] themselves.
//
// Unlike [IsSessionGone], the rule matches structure, not free text: an error
// is absorbed only when every leaf of its wrap/join tree is [ErrSessionNotFound]
// or a leaf whose whole message is the tmux missing-server sentinel's. A
// terminate failure joined with a missing-server answer therefore propagates,
// as do a stop refusal ([ErrStopRefused]) and a message that merely mentions a
// missing session, such as an exec script's "sh: kubectl: not found".
func StopForCleanup(p Provider, name string) error {
	err := p.Stop(name)
	if gone, _ := stopFailureIsOnlySessionGone(err); !gone || MissingServerUnconfirmed(p, err) {
		return err
	}
	return nil
}

// MissingServerUnconfirmed reports whether err, a Stop answer from p, says the
// session is gone only on the strength of a missing server that p cannot prove
// dead: every leaf of its tree is a gone answer, at least one is the tmux
// missing-server sentinel, and p implements [ServerDeathConfirmer] without
// confirming its server dead. [StopForCleanup] refuses to absorb such an
// answer, and a composite's Stop must not merge one into success, because a
// live tmux server whose socket file was deleted answers the same way.
func MissingServerUnconfirmed(p Provider, err error) bool {
	gone, serverMissing := stopFailureIsOnlySessionGone(err)
	if !gone || !serverMissing {
		return false
	}
	confirmer, ok := p.(ServerDeathConfirmer)
	return ok && !confirmer.ServerConfirmedDead()
}

// stopFailureIsOnlySessionGone reports whether every leaf of a Stop error's
// tree says the session is gone, and whether any leaf says so only because
// its server is missing. errors.Is cannot express this: it accepts a joined
// error as soon as one branch matches, which would absorb a terminate failure
// reported alongside a missing-server answer.
func stopFailureIsOnlySessionGone(err error) (gone, serverMissing bool) {
	switch wrapped := err.(type) { //nolint:errorlint // walks the error tree by hand: every leaf must be a gone answer, which errors.Is cannot express
	case nil:
		return false, false
	case interface{ Unwrap() []error }:
		children := wrapped.Unwrap()
		if len(children) == 0 {
			return false, false
		}
		for _, child := range children {
			childGone, childServerMissing := stopFailureIsOnlySessionGone(child)
			if !childGone {
				return false, false
			}
			serverMissing = serverMissing || childServerMissing
		}
		return true, serverMissing
	case interface{ Unwrap() error }:
		return stopFailureIsOnlySessionGone(wrapped.Unwrap())
	default:
		if errors.Is(err, ErrSessionNotFound) {
			return true, false
		}
		if err.Error() == tmuxNoServerMessage {
			return true, true
		}
		return false, false
	}
}

// ContentBlock represents a content element in a message.
// Type is "text" or "file_path".
type ContentBlock struct {
	Type string `json:"type"`           // "text" or "file_path"
	Text string `json:"text,omitempty"` // for type=text
	Path string `json:"path,omitempty"` // for type=file_path (server-side path)
}

// TextContent is a convenience constructor for a single text block.
func TextContent(text string) []ContentBlock {
	return []ContentBlock{{Type: "text", Text: text}}
}

// FlattenText concatenates the Text fields of all content blocks,
// separated by newlines. For file_path blocks, a placeholder reference
// is included so downstream consumers know a file was referenced.
func FlattenText(content []ContentBlock) string {
	var parts []string
	for _, b := range content {
		switch b.Type {
		case "file_path":
			if b.Path != "" {
				parts = append(parts, "[File: "+filepath.Base(b.Path)+"]")
			}
		default: // "text"
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

// Provider manages agent sessions. Implementations handle the details
// of creating, destroying, and connecting to running agent processes.
//
// Implementations must be safe for concurrent use. Callers may invoke
// Start, Stop, Interrupt, IsRunning, ProcessAlive, and ListRunning from
// multiple goroutines at once for distinct session names. Same-name
// races must still preserve the documented semantics (for example,
// duplicate Start calls must reject consistently).
type Provider interface {
	// Start creates a new session with the given name and configuration.
	// The context controls the overall startup deadline — providers should
	// check ctx.Err() between steps and abort early on cancellation.
	// Returns an error if a session with that name already exists.
	Start(ctx context.Context, name string, cfg Config) error

	// Stop destroys the named session and cleans up its resources.
	// Returns nil if a responsive provider has no such session (idempotent).
	// A provider that cannot observe its inventory at all — tmux with no
	// server running — reports that as an error rather than certifying
	// absence; teardown callers that only need the session gone absorb it
	// through [StopForCleanup].
	Stop(name string) error

	// Interrupt sends a soft interrupt signal (e.g., Ctrl-C / SIGINT) to
	// the named session. Best-effort: returns nil if the session doesn't
	// exist and the provider can safely treat that as a no-op. Providers
	// that interrupt through a runtime they observe rather than own return
	// [ErrSessionNotFound] when it shows no live session and
	// [ErrRuntimeUnavailable] when they cannot read it, so callers do not
	// mistake a no-op for an interrupt. Used for graceful shutdown before
	// Stop. A provider with a protocol-level cancel may instead wait a
	// bounded time for the interrupted turn to end and return
	// [ErrInterruptNotSettled] if it does not. That wait blocks the caller
	// for up to the provider's whole bound (ACP: cancel_timeout plus two 1s
	// SIGINT waits, 12s by default), and any lock the caller holds across
	// the call is held that long too.
	Interrupt(name string) error

	// IsRunning reports whether the named provider runtime exists. It does not
	// prove that the configured agent process is alive; callers that need that
	// distinction should use ObserveLiveness or ProcessAlive.
	IsRunning(name string) bool

	// IsAttached reports whether a user terminal is currently connected
	// to the named session. Returns false if the session doesn't exist
	// or the provider doesn't support attach detection.
	IsAttached(name string) bool

	// Attach connects the user's terminal to the named session for
	// interactive use. Blocks until the user detaches.
	Attach(name string) error

	// ProcessAlive reports whether the named session has a live agent
	// process matching one of the given names in its process tree.
	// Returns true if processNames is empty (no check possible).
	ProcessAlive(name string, processNames []string) bool

	// Nudge sends structured content to the named session to wake or
	// redirect the agent. Returns nil if the session does not exist
	// and the provider can safely treat that as a best-effort no-op.
	// Providers that can observe a live session without owning the
	// delivery channel return [ErrSessionNotFound] so callers do not
	// mistake a no-op for delivery. Use [TextContent] to wrap a plain
	// string.
	Nudge(name string, content []ContentBlock) error

	// SetMeta stores a key-value pair associated with the named session.
	// Used for drain signaling and config fingerprint storage.
	SetMeta(name, key, value string) error

	// GetMeta retrieves a previously stored metadata value.
	// Returns ("", nil) if the key is not set.
	GetMeta(name, key string) (string, error)

	// RemoveMeta removes a metadata key from the named session.
	RemoveMeta(name, key string) error

	// Peek captures the last N lines of output from the named session.
	// If lines <= 0, captures all available scrollback.
	Peek(name string, lines int) (string, error)

	// ListRunning returns the names of all running sessions whose names
	// have the given prefix. Used for orphan detection.
	ListRunning(prefix string) ([]string, error)

	// GetLastActivity returns the time of the last I/O activity in the
	// named session. Returns zero time if unknown or unsupported.
	GetLastActivity(name string) (time.Time, error)

	// ClearScrollback clears the scrollback history of the named session.
	// Used after agent restart to give a clean slate. Best-effort.
	ClearScrollback(name string) error

	// CopyTo copies src (local file/directory) into the named session's
	// filesystem at relDst (relative to session workDir). Used for ad-hoc
	// post-Start copies (e.g., controller city-dir deployment).
	// Best-effort: returns nil if session unknown or src missing.
	CopyTo(name, src, relDst string) error

	// SendKeys sends bare keystrokes (e.g., "Enter", "Down", "C-c") to
	// the named session. Unlike Nudge (which sends text + Enter), SendKeys
	// sends raw key events without appending Enter. Used for dialog
	// dismissal and other non-text input.
	// Best-effort: returns nil if the session doesn't exist or the
	// provider doesn't support interactive input.
	SendKeys(name string, keys ...string) error

	// RunLive re-applies session_live commands to a running session.
	// Called by the reconciler when only session_live config has changed
	// (no restart needed). Best-effort: warnings on failure.
	RunLive(name string, cfg Config) error

	// Capabilities reports what this provider can reliably detect.
	// Used by the reconciler to skip inapplicable wake reasons.
	Capabilities() ProviderCapabilities
}

// UnattendedSessionStopper is an optional extension for providers that can
// prove a destructive effect still targets the expected session incarnation,
// has no interactive owner, and then stop that exact runtime incarnation.
type UnattendedSessionStopper interface {
	StopUnattendedSession(name, expectedToken string) error
}

// AttachmentObserverWithError is the optional capability for an attachment
// probe that separates "no client is attached" from "could not tell".
type AttachmentObserverWithError interface {
	IsAttachedWithError(name string) (bool, error)
}

// IsAttachedWithError reports whether a human terminal is attached to name.
// A provider without the capability answers through IsAttached with a nil
// error, so existing providers are unchanged. With the capability:
//
//	(true, nil)  one or more clients attached
//	(false, nil) confirmed: no client
//	(false, err) err wraps ErrSessionNotFound: the session does not exist
//	(false, err) err wraps ErrRuntimeUnavailable: the probe could not answer
//
// Callers gating a destructive action MUST treat any error other than
// ErrSessionNotFound as attached; [AttachProbeHolds] states that rule.
// A nil provider or blank name answers (false, nil) without a probe.
func IsAttachedWithError(sp Provider, name string) (bool, error) {
	if sp == nil || strings.TrimSpace(name) == "" {
		return false, nil
	}
	if observer, ok := sp.(AttachmentObserverWithError); ok {
		return observer.IsAttachedWithError(name)
	}
	return sp.IsAttached(name), nil
}

// AttachProbeHolds reports whether an [IsAttachedWithError] answer must hold a
// destructive action: a client is attached, or the probe failed with any error
// other than ErrSessionNotFound. Only a vanished session counts as not
// attached. It classifies with errors.Is, never IsSessionGone: that message
// matching reads text such as "not found" in an unavailable probe as gone.
func AttachProbeHolds(attached bool, err error) bool {
	if err != nil {
		return !errors.Is(err, ErrSessionNotFound)
	}
	return attached
}

// PendingInteraction describes a blocking interaction raised by a session.
// This is an optional capability exposed by providers that support
// structured approvals, questions, or other turn-blocking prompts.
type PendingInteraction struct {
	RequestID string            `json:"request_id"`
	Kind      string            `json:"kind"`
	Prompt    string            `json:"prompt,omitempty"`
	Options   []string          `json:"options,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

// InteractionResponse is the client's answer to a pending interaction.
type InteractionResponse struct {
	// RequestID names the request the answer is for. A provider answers only
	// that request and refuses the response when another one is pending, so
	// a caller answering one raising sets it (the conversation lane always
	// does: request ids may repeat, and an answer must not reach a prompt it
	// was not meant for). Empty answers whatever is pending.
	RequestID string            `json:"request_id,omitempty"`
	Action    string            `json:"action"`
	Text      string            `json:"text,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

// InteractionProvider is an optional extension for providers that can
// surface and resolve pending session interactions.
type InteractionProvider interface {
	Pending(name string) (*PendingInteraction, error)
	Respond(name string, response InteractionResponse) error
}

// IdleWaitProvider is an optional extension for runtimes that can wait for a
// safe interactive boundary before input is injected.
//
// Implementations must treat timeout as a hard upper bound and return
// promptly once it expires. Callers may launch WaitForIdle asynchronously and
// rely on timeout-bounded completion for cleanup.
//
// A wait that times out without one reading that showed the session busy
// (every read failed, or none was definitive) returns an error wrapping
// [ErrWaitUnobserved] beside its own timeout error; a wait that saw the
// session busy at least once returns the timeout alone.
type IdleWaitProvider interface {
	WaitForIdle(ctx context.Context, name string, timeout time.Duration) error
}

// IdleProbeBudgetProvider is an optional extension for runtimes whose pane
// observations are remote round trips. IdleProbeBudget reports the timeout
// one idle proof (a [IdleWaitProvider.WaitForIdle] that needs two pane
// observations) requires on this runtime; zero means the caller's default.
// Callers clamp the answer to their own bounds.
type IdleProbeBudgetProvider interface {
	IdleProbeBudget() time.Duration
}

// IdleSnapshotProvider is an optional extension for runtimes that can report,
// in a single non-blocking observation, whether a session is at an idle
// interactive boundary right now (a ready prompt with no active-processing
// indicator).
//
// It is the point-in-time sibling of [IdleWaitProvider]: WaitForIdle blocks
// until idle (or timeout), whereas SnapshotIdle takes one look and returns.
// The idle-timeout reconciler uses it to measure the duration of true
// idleness for interactive TUIs whose coarse activity clock (last pane
// output) cannot distinguish an idle-but-repainting TUI from a working one —
// a TUI that continuously repaints its status line keeps the activity clock
// perpetually fresh even while genuinely idle. The pool execution backstop
// uses its busy reading the other way, to keep a stale activity clock from
// counting a session that is still working as quiet.
//
// idle reports whether the session currently looks idle; idle=false with a nil
// err is the provider's busy reading. What that proves is provider-specific:
// for ACP a prompt response is outstanding, while a pane scan found an
// active-processing indicator string in its capture, usually the live
// indicator but possibly a stale frame or transcript text.
// Which provider families' busy readings count is the runtime's policy, not
// its callers': a runtime that cannot vouch for a family's busy reading
// reports it as [ErrIdleIndeterminate], never as (false, nil), so a caller
// may act on every busy reading it gets.
// [ErrIdleIndeterminate] means the observation was made but matched neither a
// ready prompt nor a busy indicator it trusts, so it says neither idle nor
// busy. Any
// other non-nil err means the observation could not be made (the caller must
// not treat the session as idle on error); a session that has gone away is
// reported as an error, not as idle.
type IdleSnapshotProvider interface {
	SnapshotIdle(name string) (idle bool, err error)
}

// ErrIdleIndeterminate reports that an [IdleSnapshotProvider] observation saw
// neither a ready prompt nor an active-processing indicator: the prompt may be
// scrolled away, covered by an alternate screen, or overwritten by a broadcast
// message. It is not evidence of a running turn; callers fall back to the
// signal they would use without a snapshot.
var ErrIdleIndeterminate = errors.New("session idle state is indeterminate")

// ErrIdlePendingChoice reports an [IdleSnapshotProvider] observation that saw
// a menu waiting for a choice: its highlighted option is drawn where the
// ready prompt would be, so text sent now would pick an option instead of
// reaching the composer. It wraps [ErrIdleIndeterminate], which is what every
// caller that does not ask for it by name reads; the wait-idle pre-read
// ([IdleBoundaryNow]) reads it as pending, since a menu does not close by
// itself within a short wait.
var ErrIdlePendingChoice = fmt.Errorf("%w: a menu awaits a choice", ErrIdleIndeterminate)

// ErrWaitUnobserved reports that an idle or interrupt-boundary wait
// ([IdleWaitProvider], [InterruptBoundaryWaitProvider]) reached its timeout
// without one reading that showed the session busy: every read failed, or
// none was definitive (a pane showing neither its prompt nor a busy
// indicator, a rollout whose turn activity cannot be told). It is wrapped
// beside the wait's own timeout error, never returned alone. Such a timeout is
// no evidence that a turn still runs, so a caller deciding whether to restart
// a session must not read it as one.
var ErrWaitUnobserved = errors.New("wait observed no busy session")

// TurnRunningProvider is an optional extension for runtimes that can tell, in
// one look, whether a session's agent is running a turn now, read the way the
// runtime's own nudge reads it before it types into the session. It is
// narrower than [IdleSnapshotProvider]'s busy reading, which counts an
// active-processing indicator anywhere in what it captured: where the runtime
// can place a provider family's turn status on the live screen it reads it
// there alone (tmux, for Codex: the rows right above the live composer), so
// a busy row an earlier turn left in the scrollback is not a running turn.
//
// running=false with a nil err says no turn is running now. An error
// wrapping [ErrIdleIndeterminate] means the runtime cannot read this
// session's provider family's turn: it says neither running nor not. Any
// other non-nil err means the look could not be made; the caller must not
// take the session as idle. Composites do not implement it: it is read on
// the session's routed leaf ([TurnRunningFor]).
type TurnRunningProvider interface {
	TurnRunning(name string) (running bool, err error)
}

// TurnRunningFor returns the [TurnRunningProvider] of the backend serving
// session name, the leaf [ResolveBackend] names, and false when that backend
// takes no such reading.
func TurnRunningFor(p Provider, name string) (TurnRunningProvider, bool) {
	leaf, _, _ := ResolveBackend(p, name)
	tr, ok := leaf.(TurnRunningProvider)
	return tr, ok
}

// FreshActivityProvider is an optional extension for runtimes whose
// [Provider.GetLastActivity] may answer from a cached snapshot (tmux: the
// fleet snapshot, kept for its TTL): FreshActivity reads session name's last
// activity from the session itself, so a read taken after another
// observation, such as a [TurnRunningProvider] look at its screen, reflects
// the session no earlier than that observation. The snapshot's activity can
// predate it: a turn that started after the snapshot was taken is not in it.
//
// It discounts gc's own input as [Provider.GetLastActivity] does. A non-nil
// err means the read could not be made. Composites do not implement it: it
// is read on the session's routed leaf ([FreshActivityFor]).
type FreshActivityProvider interface {
	FreshActivity(name string) (time.Time, error)
}

// FreshActivityFor returns the [FreshActivityProvider] of the backend serving
// session name, the leaf [ResolveBackend] names, and false when that backend
// takes no such read.
func FreshActivityFor(p Provider, name string) (FreshActivityProvider, bool) {
	leaf, _, _ := ResolveBackend(p, name)
	fa, ok := leaf.(FreshActivityProvider)
	return fa, ok
}

// ExecProvider is an optional extension for runtimes that expose the RPP
// connection primitive: run a command inside the box and return its standard
// output and exit code. It is the op a [Carrier] drives the session-interaction
// verbs (Nudge / Peek / SendKeys / Interrupt / ClearScrollback) through. The
// exec Provider drives over it via the tmux carrier and falls back to the
// dedicated wire ops when Exec returns [ErrExecUnsupported]. A caller using an
// ExecProvider directly must likewise handle a provider that does not implement
// ExecProvider, or an Exec that returns [ErrExecUnsupported] (the provider type
// supports Exec but the underlying runtime does not implement the wire op).
//
// argv is the command and its arguments (no shell interpretation by the
// caller). output is the command's standard output, verbatim. code is the
// command's exit code: 0 on success, non-zero is the command's own result and
// is NOT an error; providers whose transport cannot observe the numeric code
// report 1 for any non-zero exit. A non-nil err signals the op could not run
// at all (transport/spawn failure, including context cancellation/timeout) or
// [ErrExecUnsupported] — distinct from a non-zero exit code.
type ExecProvider interface {
	Exec(ctx context.Context, name string, argv []string) (output []byte, code int, err error)
}

// DialogProvider is an optional extension for runtimes that can detect and
// dismiss known startup-style dialogs (workspace trust, bypass permissions,
// rate-limit prompts) on an already-running session.
type DialogProvider interface {
	DismissKnownDialogs(ctx context.Context, name string, timeout time.Duration) error
}

// MidSessionDialogDismisser is an optional extension for runtimes that can
// clear, on a running session and outside any nudge, a blocking dialog
// [DismissMidSessionDialogs] knows: the provider session-limit chooser, the
// token-ceiling resume selector and the feedback prompt. It is not
// [DialogProvider], which runs the startup dialog chain; that chain's
// rate-limit step answers a different menu and would pick the wrong option
// on these.
//
// It looks at the session's visible screen first and sends nothing unless
// one of those dialogs is its active bottom block ([MidSessionDialogShowing]).
// Then it takes the lock the runtime's nudges take for that session, looks
// again under it, and sends that dialog's keys, so a nudge clearing the same
// dialog never types its keys a second time into the prompt. dismissed
// reports whether it sent them. A non-nil err means the look, the lock or
// the send failed. Under a runtime input fence in ctx every key it sends is
// fenced.
//
// Composites do not implement it: it is read on the session's routed leaf
// ([MidSessionDialogDismisserFor]).
type MidSessionDialogDismisser interface {
	DismissMidSessionDialog(ctx context.Context, name string) (dismissed bool, err error)
}

// MidSessionDialogDismisserFor returns the [MidSessionDialogDismisser] of the
// backend serving session name, the leaf [ResolveBackend] names, and false
// when that backend has none.
func MidSessionDialogDismisserFor(p Provider, name string) (MidSessionDialogDismisser, bool) {
	leaf, _, _ := ResolveBackend(p, name)
	d, ok := leaf.(MidSessionDialogDismisser)
	return d, ok
}

// SessionRosterProvider is an optional extension for providers whose
// per-session attribute reads are otherwise expensive (e.g. one subprocess
// fork per call). Callers iterating a full session roster should prefer
// this over per-name IsAttached/GetLastActivity reads when available.
//
// The roster is an ATTRIBUTES source, not a liveness source. Callers must
// keep using [Provider.IsRunning] to decide whether a session is live and
// read the roster only for the attributes of a session already known to be
// running. Roster membership is derived from the runtime's session listing,
// which still reports a session whose pane has exited (tmux keeps such a
// corpse listed under remain-on-exit); IsRunning excludes it. Treating
// presence in the roster as "running" therefore reports crashed agents as
// idle.
type SessionRosterProvider interface {
	// SessionRoster returns attributes for sessions known to the runtime,
	// keyed by session name. A leaf runtime (tmux) reports every session it
	// knows, so a name absent from its result is not running there; a
	// composite merges only the backends that report a roster
	// ([MergeSessionRosters]), so a name absent from its result proves
	// nothing. In neither case is a name present in the result necessarily
	// running. Callers must fall back to per-session reads for an absent
	// name. See the interface doc.
	SessionRoster() (map[string]SessionRosterEntry, error)
}

// SessionRosterEntry holds the batch-readable attributes of a single
// session, as returned by [SessionRosterProvider.SessionRoster].
type SessionRosterEntry struct {
	Attached     bool
	LastActivity time.Time
}

// InventoryProvider is an optional extension that reads per-session
// runtime attributes for the whole fleet in one call, for callers that would
// otherwise probe every listed session separately.
//
// Like [SessionRosterProvider], it is an attributes source, not a listing:
// the entry names are a subset of the same instant's ListRunning("") result,
// and a name absent from the inventory is not thereby proven absent.
type InventoryProvider interface {
	RuntimeInventory(ctx context.Context) (map[string]InventoryEntry, error)
}

// InventoryEntry holds the batch-readable attributes of one session,
// as returned by [InventoryProvider.RuntimeInventory]. A false Known
// flag means the attribute could not be read; its value is then meaningless.
type InventoryEntry struct {
	// Incarnation identifies this runtime instance of the session. A new
	// runtime under the same name, or a respawn of the session's first pane,
	// gets a different value. Empty when the provider cannot report one.
	// A provider whose fresh reads name the session's object
	// (Liveness.ObjectID and ObjectCreated) leads it with
	// "<ObjectID>:<ObjectCreated>", as tmux's
	// "#{session_id}:#{session_created}:#{pane_pid}" does, so a probe's
	// answer can be matched to this incarnation.
	//
	// On tmux it can also change without a restart: swap-pane,
	// split-window -b, rotate-window, or killing pane 0.0 moves a different
	// process into the first slot. That is harmless; a changed id only costs
	// one attribution re-read.
	Incarnation string
	// DeadKnown and AllPanesDead report whether every process slot of the
	// session has exited (a corpse kept visible, for example by tmux
	// remain-on-exit).
	DeadKnown, AllPanesDead bool
	// AttachedKnown and Attached report whether any client is attached. On
	// tmux the count includes gc's own hidden attach client, so a session gc
	// is briefly attached to reads attached.
	AttachedKnown, Attached bool
	// ActivityKnown and LastActivity report the session's last I/O activity
	// as [Provider.GetLastActivity] reads it (on tmux the latest
	// #{window_activity} over its panes, less a gc poke), read in the same
	// batch. LastActivity is meaningless unless ActivityKnown.
	ActivityKnown bool
	LastActivity  time.Time
	// RestartRequested reports the session's restart marker
	// (GC_RESTART_REQUESTED, which `gc runtime request-restart` and
	// `gc handoff` set) as the batched read sees it. On tmux it is the
	// marker's user-option mirror (#{@GC_RESTART_REQUESTED}).
	RestartRequested bool
	// Program is the session's agent-pane program-status reading
	// ([ProgramStatusProvider]) taken in the same batch: Unread unless the
	// runtime reads program status for this session.
	Program ProgramStatus
	// ProcessKnown and ProcessAlive report whether the agent process (the
	// GT_PROCESS_NAMES the session was started with) runs in the session's
	// live box, as the batched read sees it (an exec pack's `inventory`),
	// so no per-name process probe is needed. ProcessAlive is meaningless
	// unless ProcessKnown.
	ProcessKnown, ProcessAlive bool
	// IdentityKnown and Identity report the session's identity env
	// (GC_SESSION_ID, GC_RUNTIME_EPOCH, GC_INSTANCE_TOKEN, GT_PROCESS_NAMES;
	// a missing key is unset) for this Incarnation, read in the same batch.
	// An empty Identity is a box with no gc identity. Identity is
	// meaningless unless IdentityKnown.
	IdentityKnown bool
	Identity      map[string]string
}

// InventoryGate is implemented by providers whose [InventoryProvider] is
// static on the type but served only when their backend says so (an exec
// pack that is not v2-ready has none). Read it through [InventoryFor].
type InventoryGate interface {
	InventoryAvailable() bool
}

// InventoryLister is implemented by providers whose listing is their
// batched inventory (an exec pack's `inventory`): ListInventory answers
// ListRunning(prefix), and the inventory of the names it lists, from one
// read, so a caller wanting both makes one call, under one bound. Read it
// through [ListInventoryWithAttestation], which serves it only where
// [InventoryFor] does.
type InventoryLister interface {
	ListInventory(prefix string) ([]string, map[string]InventoryEntry, error)
}

// ListInventoryWithAttestation is [ListRunningWithAttestation], plus the
// inventory of the listed names when sp serves both from one read
// ([InventoryLister], gated as [InventoryFor]); otherwise the inventory is
// nil and the caller reads it separately, if at all.
func ListInventoryWithAttestation(sp Provider, prefix string) (names []string, inventory map[string]InventoryEntry, attested bool, err error) {
	lister, ok := sp.(InventoryLister)
	if _, served := InventoryFor(sp); !ok || !served {
		names, attested, err = ListRunningWithAttestation(sp, prefix)
		return names, nil, attested, err
	}
	before := ListRunningAttested(sp)
	names, inventory, err = lister.ListInventory(prefix)
	return names, inventory, before && ListRunningAttested(sp), err
}

// InventoryFor returns p's batched inventory when p has one it serves now:
// an [InventoryProvider] that is not an [InventoryGate] reporting it
// unavailable. Every caller deciding whether to take a batched inventory
// asks it, so a gated-off provider takes the no-inventory path exactly.
func InventoryFor(p Provider) (InventoryProvider, bool) {
	inv, ok := p.(InventoryProvider)
	if !ok {
		return nil, false
	}
	if gate, gated := p.(InventoryGate); gated && !gate.InventoryAvailable() {
		return nil, false
	}
	return inv, true
}

// EnvironmentBatchProvider is an optional extension exposing a single-exec
// full-environment read for a session, letting callers that need multiple
// keys avoid one subprocess fork per key.
type EnvironmentBatchProvider interface {
	GetAllEnvironment(name string) (map[string]string, error)
}

// IdentitySidecarProvider is an optional extension for providers whose
// GetMeta reads a local sidecar file the provider seeds from the runtime's
// environment at start (acp, subprocess), so a per-key identity read is a
// cheap local read. Providers whose GetMeta reaches a remote host, a pod or
// a script do not implement it, and the v2 inventory never reads their
// identity.
type IdentitySidecarProvider interface {
	LocalIdentitySidecar() bool
}

// IdentityObserver is an optional extension for providers that read a
// session's identity env (GC_SESSION_ID, GC_RUNTIME_EPOCH,
// GC_INSTANCE_TOKEN, GT_PROCESS_NAMES) in one fresh answer, without
// [EnvironmentBatchProvider]'s adoption and API side effects. A provider
// whose identity is not readable now reports IdentityObservable false.
// ObserveIdentity returns [ErrSessionNotFound] for an absent name and an
// error wrapping [ErrRuntimeUnavailable] while the identity cannot be read;
// an empty map is a box with no gc identity.
type IdentityObserver interface {
	IdentityObservable() bool
	ObserveIdentity(name string) (map[string]string, error)
}

// V2ReadinessReporter is an optional extension for providers whose fitness
// for reconciler v2 depends on what their backend declares (an exec
// script's handshake). V2Readiness returns the capabilities v2 needs that
// the backend lacks, nil when it has them all, or the error that kept it
// from asking.
type V2ReadinessReporter interface {
	V2Readiness() (missing []string, err error)
}

// TransportCapabilityProvider is an optional extension for providers that can
// report whether they support starting sessions with a specific transport.
//
// Callers use this to fail fast when a requested transport cannot be routed by
// the active session provider before session creation starts mutating state.
type TransportCapabilityProvider interface {
	SupportsTransport(transport string) bool
}

// ImmediateNudgeProvider is an optional extension for runtimes that can inject
// input immediately without performing their own wait-idle heuristic first.
type ImmediateNudgeProvider interface {
	NudgeNow(name string, content []ContentBlock) error
}

// InterruptedTurnResetProvider is an optional extension for runtimes that can
// discard the just-interrupted user turn from the provider's active
// conversation state without restarting the session.
//
// Gemini CLI needs this after Ctrl-C: canceling generation alone does not
// remove the interrupted user turn, so the next reply can otherwise answer both
// the canceled request and the replacement request in one combined turn.
type InterruptedTurnResetProvider interface {
	ResetInterruptedTurn(ctx context.Context, name string) error
}

// InputClearProvider is an optional extension for runtimes that can empty a
// session's input box and confirm it is empty.
//
// Claude Code puts a prompt that was interrupted before its first response
// back into the input box, sometimes after the interrupt has settled. Left
// there, the next submitted message is appended to it and both go out as one.
// ClearInput waits up to restoreWindow for such a draft to appear, clears it,
// and confirms the input box reads empty. It sends no keys when the input box
// stays empty, and returns an error when a draft is visible but cannot be
// cleared. When a client is attached (or the runtime cannot tell) it sends no
// further keys and returns an error wrapping [ErrInputClearSkipped].
type InputClearProvider interface {
	ClearInput(ctx context.Context, name string, restoreWindow time.Duration) error
}

// InterruptBoundaryWaitProvider is an optional extension for runtimes that can
// confirm a provider-native interrupt boundary before the next user turn is
// injected.
//
// Codex CLI emits a durable "<turn_aborted>" marker when an in-flight turn has
// actually been canceled. Waiting for that marker avoids racing a replacement
// prompt into a session that still intends to finish the interrupted turn. A
// session that was running no turn records nothing, and its boundary is
// already reached.
//
// A wait that times out without one reading that showed a turn running
// returns an error wrapping [ErrWaitUnobserved] beside its timeout error, as
// [IdleWaitProvider] does.
type InterruptBoundaryWaitProvider interface {
	WaitForInterruptBoundary(ctx context.Context, name string, since time.Time, timeout time.Duration) error
}

// TurnInterruptMode describes how a runtime cancels a session's in-flight
// agent turn.
type TurnInterruptMode string

const (
	// TurnInterruptKeystroke means the caller treats the runtime as driving
	// the agent's terminal: it picks the keys the agent provider understands,
	// sends them through [Provider.SendKeys], and uses [Provider.Interrupt] as
	// Ctrl-C. It is the mode assumed for a runtime that does not implement
	// [TurnInterruptCapabilityProvider]; such a runtime may still drop keys
	// (subprocess and ACP do), which this mode cannot express.
	TurnInterruptKeystroke TurnInterruptMode = "keystroke"
	// TurnInterruptProtocol means the runtime drives turns through a protocol:
	// [Provider.Interrupt] cancels the in-flight turn for every agent provider,
	// and [Provider.SendKeys] delivers nothing.
	TurnInterruptProtocol TurnInterruptMode = "protocol"
	// TurnInterruptUnsupported means neither keys nor a protocol interrupt
	// reach the session's turn: the runtime cannot interrupt it.
	TurnInterruptUnsupported TurnInterruptMode = "unsupported"
)

// TurnInterruptCapabilityProvider is an optional extension for runtimes that
// report how they cancel the in-flight turn of the routed backend of a
// specific session. Without it a runtime is taken to be
// [TurnInterruptKeystroke].
type TurnInterruptCapabilityProvider interface {
	TurnInterruptMode(name string) TurnInterruptMode
}

// TurnInterruptModeFor reports how p cancels the in-flight turn of session
// name: the mode p reports, or [TurnInterruptKeystroke] when p does not
// implement [TurnInterruptCapabilityProvider] or reports no mode or a mode
// this build does not know.
func TurnInterruptModeFor(p Provider, name string) TurnInterruptMode {
	tp, ok := p.(TurnInterruptCapabilityProvider)
	if !ok {
		return TurnInterruptKeystroke
	}
	switch mode := tp.TurnInterruptMode(name); mode {
	case TurnInterruptProtocol, TurnInterruptUnsupported:
		return mode
	default:
		return TurnInterruptKeystroke
	}
}

// BackgroundWorkStopper is an optional extension for runtimes that can stop
// work a provider keeps running after its turn was interrupted. A session's
// explicit stop (session.Manager.StopTurn) calls it once the interrupt
// boundary is reached; an interrupt that delivers a replacement message does
// not, so a replacement turn leaves earlier work alone.
//
// Codex CLI runs a turn's commands in background terminals that outlive the
// interrupted turn. tmux stops them with Codex's /stop, which closes ALL of
// the session's background terminals, including ones earlier turns started:
// stopping a session stops its work. Claude Code keeps a command the model
// ran in the background running the same way; tmux stops ALL of its
// background shells from Claude's background-task view. StopBackgroundWork returns
// [ErrInteractionUnsupported] for sessions it has no such work to stop for.
// Work it could not stop is logged rather than returned, because the turn is
// already stopped; only the caller's context ending is an error.
type BackgroundWorkStopper interface {
	StopBackgroundWork(ctx context.Context, name string) error
}

// BackgroundWorkObserver is an optional extension for runtimes that can report
// whether a session's agent has work running outside its turn: the shells a
// Claude Code turn left running in the background, or a Codex turn's background
// terminals. Such an agent is idle for input, so WaitForIdle succeeds, but
// stopping its session kills that work. The idle sleep asks it after a
// successful idle proof and does not drain while it reports work.
// HasBackgroundWork returns [ErrInteractionUnsupported] for sessions whose
// provider it cannot read this from.
type BackgroundWorkObserver interface {
	HasBackgroundWork(name string) (bool, error)
}

// RelaunchProvider is an optional extension for runtimes that can re-launch the
// agent inside an already-provisioned (warm) box WITHOUT re-provisioning it — the
// runtime/transport un-weld payoff. The reconciler calls Relaunch on a launch-only
// config change (LaunchFingerprint moved, ProvisionFingerprint unchanged) instead
// of a full Stop+Start. A missing box yields ErrSessionNotFound; the box, its env,
// and any staged files are reused. Runtimes whose agent IS the box (subprocess /
// acp / t3bridge) do NOT implement this — the reconciler falls back to Stop+Start
// for them.
//
// tmux / ssh / k8s implement it directly (respawn-pane in the warm box); the exec
// provider relaunches the agent over the exec op for a separable pack and falls
// back to Stop+Start for a welded pack. See worker-runtime-transport-unweld-v0.md.
type RelaunchProvider interface {
	Relaunch(ctx context.Context, name string, cfg Config) error
}

// LiveRuntime identifies a single agent runtime process discovered via
// process-table scan, independent of provider-visible artifacts.
type LiveRuntime struct {
	// SessionID is the GC_SESSION_ID value from the process environment.
	SessionID string
	// City is the GC_CITY_PATH value from the process environment (falling
	// back to GC_CITY). Empty when neither is readable. The process-table scan
	// is supervisor-wide (it walks all of /proc), but session beads and tmux
	// runtime tracking are per-city. A consumer that owns only one city's
	// store MUST filter scan results to City == its own city before reaping,
	// or it will mistake another city's live session for an orphan and kill
	// it.
	City string
	// Epoch is the GC_RUNTIME_EPOCH from the process environment, if readable.
	// Zero if the variable is absent or unparseable.
	Epoch int
	// PID is the OS process ID for local providers, or a provider-specific
	// process identifier for remote infrastructure.
	PID int
	// PPID is the parent process ID, or 0 when the provider cannot report one.
	//
	// A value <= 1 means the process has been REPARENTED to init. That is the
	// difference between a runtime a provider still owns and a detached process
	// that merely inherited GC_SESSION_ID from the agent's environment: a live
	// pane's root process still has the provider's server as its parent, while a
	// backgrounded daemon (the managed-Dolt scope watchdog, a detached
	// supervisor) leads its own process group and reparents to init. Both carry
	// the same GC_SESSION_ID and City, so a consumer that terminates on those two
	// fields alone will signal the daemon's whole process group. Callers that
	// KILL must discriminate on this.
	PPID int
	// ParentIsProviderInfrastructure is true when the scan POSITIVELY identified
	// PPID as tmux infrastructure — a process whose command name is tmux's (the
	// bare executable, or a "tmux: server" / "tmux: client" proctitle) — rather
	// than merely failing to recognize it as a subreaper.
	//
	// Read that scope literally, because the name promises more than the test
	// delivers: it is a command-name match on the parent, so it accepts ANY
	// tmux process on this host. It is not socket-scoped to one provider
	// instance, and it does not separate a server from a client. A caller that
	// needs true provider-scoped attribution — this provider's own server, on
	// this provider's socket — must add that check itself, or read the
	// provider's LiveUnlisted.
	//
	// It is the positive form of the PPID test above, and it exists because the
	// negative form cannot be made reliable: recognizing a reparent destination
	// means knowing which pid is the child subreaper, and under a
	// user@UID.service that is the `systemd --user` manager, which a caller can
	// only DETECT (see pidutil.DetectSubreapers) for its OWN orphans, by
	// orphaning a probe. When the caller's ancestry and the target's diverge — a
	// controller (re)started from an ssh shell or a system unit while the tmux
	// server descends from the user manager — detection returns nothing and an
	// orphan's large live ppid reads as a live owning parent.
	//
	// This field does not have that failure mode: it is false unless the scan
	// read the parent and matched it, so an unreadable parent, an unreported
	// PPID, and an unrecognized parent all refuse. A caller that KILLS should
	// require it; a caller that only reports should not, because a runtime whose
	// parent is not recognizable to the scan is still a live runtime.
	ParentIsProviderInfrastructure bool
	// StartIdentity is the root's start-time token as proctable.ProcessIdentity
	// reads it (Linux /proc/<pid>/stat start ticks, darwin's kernel start
	// time), or "" when unreadable. A caller that kills re-checks it at kill
	// time, so a recycled PID is never signaled.
	StartIdentity string
	// StartedAt is the root's wall-clock start time, or zero when unreadable.
	// On Linux it is derived from whole-second btime and USER_HZ ticks, so it
	// can be off by about a second.
	StartedAt time.Time
	// Name is the process's command basename ("" when unreadable). Advisory: the
	// agent process is often a DESCENDANT of the runtime root rather than the
	// root itself (a pane's foreground can be a wrapper), so an empty or
	// non-matching Name is not evidence that a root is unrelated.
	Name string
	// ProviderName is the session name as known to the provider. Empty means
	// the runtime is not visible in the provider's artifact registry.
	ProviderName string
	// IsTracked is true when this runtime also appears in the provider's
	// registry. False marks a live process that is invisible to the provider.
	IsTracked bool
	// LiveUnlisted is true when the provider claims an untracked root as a
	// live runtime of its own that its listing does not show, or cannot rule
	// that out. Only the provider sets it, from its own provider-scoped
	// evidence, which ParentIsProviderInfrastructure alone is not: the tmux
	// provider sets it on a tmux-parented root unless the root's TMUX
	// variable proves its parent is a server bound to another socket, so a
	// pane of this provider's socket name in a socket directory this process
	// does not resolve, or one a failed or racing listing missed, is set,
	// while a server an agent started on its own socket is not. Such a root
	// is not an orphan, and a replacement would race it for the session's
	// work, so a caller that terminates orphans before a start must refuse
	// the start instead.
	LiveUnlisted bool
}

// ProcessTableScanner is an optional extension for runtimes that can discover
// live agent root processes by GC_SESSION_ID independently of provider-visible
// artifacts.
//
// Providers that cannot inspect process tables do not implement this
// interface, or report false through [ConditionalProcessTableScanner].
// Callers must use [AsProcessTableScanner] and continue safely when the
// provider lacks the capability.
type ProcessTableScanner interface {
	// FindRuntimesBySessionID returns live agent root processes carrying
	// GC_SESSION_ID equal to id. If id is empty, it returns the orphan sweep's
	// candidates: live agent roots with any GC_SESSION_ID set that were
	// reparented to init or the user subreaper (proctable.OrphanCandidate).
	//
	// Best-effort implementations may return both partial results and a non-nil
	// error; callers should proceed with any returned results.
	FindRuntimesBySessionID(id string) ([]LiveRuntime, error)

	// TerminateRuntime stops the process or infrastructure unit identified by r.
	// It returns nil when the runtime is already gone.
	TerminateRuntime(r LiveRuntime) error
}

// ServerLifecycleProvider is an optional extension for providers that own
// server-level lifecycle alongside individual session management.
//
// This interface must not be added to [Provider]: providers backed by
// subprocesses, Kubernetes, fakes, or other non-server runtimes do not have a
// shared server to configure or tear down.
type ServerLifecycleProvider interface {
	// ConfigureServer applies server-level configuration. Implementations must
	// be idempotent, and callers should treat errors as best-effort warnings.
	ConfigureServer() error

	// TeardownServer terminates the shared server after all sessions have been
	// drained. Implementations should return nil when the server is already gone.
	TeardownServer() error
}

// CopyEntry describes a file or directory to stage in the session's
// working directory before the agent command starts.
type CopyEntry struct {
	// Src is the host-side source path (file or directory).
	Src string
	// RelDst is the destination relative to session workDir.
	// Empty means the workDir root.
	RelDst string
	// Probed indicates this entry was discovered via filesystem probing
	// (os.Stat) rather than derived from config. Probed entries use
	// content-based fingerprinting to avoid spurious config-drift when
	// files are recreated with identical content.
	Probed bool
	// ContentHash is a hex-encoded hash of the entry's content at discovery
	// time. Set for filesystem-probed entries (hook files, skills dirs) so
	// the config fingerprint is stable when content hasn't changed, even if
	// the file is recreated on every tick.
	// Empty for config-derived entries — those use Src/RelDst paths in the
	// fingerprint instead. When Probed is true but ContentHash is empty
	// (transient I/O error), the fingerprint uses a stable sentinel rather
	// than falling back to path-based hashing.
	ContentHash string
}

// HashPathContent returns a hex-encoded SHA-256 of the content at path.
// For a regular file, hashes the file content. For a directory, hashes
// a sorted manifest of relative paths and their contents while ignoring
// runtime-generated Python cache and editor backup artifacts. Returns empty
// string on any error (caller should treat as "unknown").
func HashPathContent(path string) string {
	return HashPathContentExcluding(path, nil)
}

// HashPathContentExcluding is HashPathContent with an extra per-file filter:
// when path is a directory, any file whose slash-separated path relative to
// path satisfies skip is left out of the hashed manifest. The file stays on
// disk and is still staged — it just does not contribute to the fingerprint. A
// nil skip hashes everything, byte-identical to HashPathContent. skip is only
// consulted for regular files (never directories, never the single-file case).
//
// This lets a caller keep a probed directory entry content-fingerprinted while
// excluding files whose changes must NOT cascade a config-drift restart — e.g.
// operational/host-tooling scripts under .gc/scripts (issue #3840), mirroring
// the path-only treatment .gc/settings.json already receives.
func HashPathContentExcluding(path string, skip func(rel string) bool) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	h := sha256.New()
	if !info.IsDir() {
		data, err := os.ReadFile(path)
		if err != nil {
			return ""
		}
		h.Write(data) //nolint:errcheck // hash.Write never errors
		return fmt.Sprintf("%x", h.Sum(nil))
	}
	// Directory: hash sorted manifest of relative paths + contents.
	// Fail closed: any walk or read error returns "" so the caller
	// gets the stable HASH_UNAVAILABLE sentinel instead of a partial hash.
	var entries []string
	var walkErr bool
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			walkErr = true
			return nil
		}
		rel, _ := filepath.Rel(path, p)
		if rel == "." {
			return nil
		}
		if hashPathContentSkipEntry(d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if skip != nil && skip(filepath.ToSlash(rel)) {
			return nil
		}
		entries = append(entries, rel)
		return nil
	})
	if walkErr {
		return ""
	}
	sort.Strings(entries)
	for _, rel := range entries {
		h.Write([]byte(rel)) //nolint:errcheck // hash.Write never errors
		h.Write([]byte{0})   //nolint:errcheck // hash.Write never errors
		data, err := os.ReadFile(filepath.Join(path, rel))
		if err != nil {
			return ""
		}
		h.Write(data)      //nolint:errcheck // hash.Write never errors
		h.Write([]byte{0}) //nolint:errcheck // hash.Write never errors
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func hashPathContentSkipEntry(d fs.DirEntry) bool {
	base := d.Name()
	if d.IsDir() {
		switch base {
		case "__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache":
			return true
		default:
			return false
		}
	}
	switch filepath.Ext(base) {
	case ".pyc", ".pyo":
		return true
	case ".swp", ".swx":
		return strings.HasPrefix(base, ".")
	}
	return strings.HasSuffix(base, "~")
}

// Lifecycle describes the expected lifetime of a runtime command.
type Lifecycle string

const (
	// LifecycleOneShot marks commands that are expected to do bounded work and exit.
	LifecycleOneShot Lifecycle = "one_shot"
)

// Config holds the parameters for starting a new session.
type Config struct {
	// WorkDir is the working directory for the session process.
	WorkDir string

	// Command is the shell command to run in the session.
	// If empty, a default shell is started.
	Command string

	// Lifecycle describes whether the command is long-lived or expected to
	// exit after one turn. Empty means the default long-lived session lifecycle.
	Lifecycle Lifecycle

	// Upstream is the model-serving selection identity ("anthropic", "bedrock",
	// "proxy:<name>") — WHO serves+resolves the model. It is hashed into the
	// LAUNCH half of the fingerprint (Phase C), so switching upstream relaunches
	// the agent in the warm box (B2.3) rather than reprovisioning; the resolved
	// serving env (ANTHROPIC_BASE_URL/_API_KEY, injected into Env) is deliberately
	// NOT hashed, so a credential rotation never moves a fingerprint. Empty = no
	// upstream selected (behavior-identical; contributes nothing to the hash).
	Upstream string

	// Env is additional environment variables set in the session.
	Env map[string]string

	// OperatorEnv carries the effective operator-authored environment values
	// captured from config — [workspace].env, [providers.*].env, [[agent]].env,
	// and [[rigs.patches]].env — before passthrough, generated, or
	// resolved-credential values are merged into Env. It is the dedicated
	// Launch-tier identity surface decided by Option A' (ga-3a42sp): distinct
	// from Env (the fully merged process environment, allow-list-filtered in
	// the fingerprint) and from FingerprintExtra (opaque non-behavioral extra
	// data) — widening either would misclassify config-authored env as
	// Provision-tier. Hashed into the LAUNCH half of the fingerprint, so a
	// change relaunches the agent in the existing warm box rather than
	// triggering a reprovision. Nil and empty are equivalent (no keys set
	// contributes nothing to the hash).
	OperatorEnv map[string]string

	// MCPServers is the effective ACP session/new MCP server list for this
	// session. Non-ACP providers ignore it.
	MCPServers []MCPServerConfig

	// StartupEnvelope carries provider-specific startup metadata used by
	// the T3 bridge path. It is excluded from the core fingerprint.
	StartupEnvelope json.RawMessage

	// Startup reliability hints (all optional — zero values skip).

	// ReadyPromptPrefix is the prompt prefix for readiness detection (e.g. "> ").
	ReadyPromptPrefix string

	// ReadyDelayMs is a fallback fixed delay when no prompt prefix is available.
	ReadyDelayMs int

	// NotReadyMarkers are text the agent prints when it discards a submitted
	// prompt because it is not ready for input yet, even though its input
	// prompt is showing (e.g. Copilot's "policy is still loading"). A marker
	// that appears after a startup turn is submitted means the turn was
	// dropped, so the runtime may submit it again.
	NotReadyMarkers []string

	// ProcessNames lists expected process names for liveness checks.
	ProcessNames []string

	// EmitsPermissionWarning is true if the agent shows a bypass-permissions dialog.
	EmitsPermissionWarning bool

	// AcceptStartupDialogs overrides automatic startup dialog handling.
	// Nil keeps the runtime default derived from other startup hints.
	AcceptStartupDialogs *bool

	// MouseOn reports whether tmux mouse mode should be preserved for this session.
	// When false, tmux startup disables mouse mode and monitor-activity to keep
	// terminal mouse escape sequences out of headless agent stdin.
	MouseOn bool

	// Nudge is text typed into the session after the agent is ready.
	// Used for CLI agents that don't accept command-line prompts.
	Nudge string

	// PreStart is a list of shell commands run before session creation,
	// on the target filesystem. Used for directory/worktree preparation.
	// Failures abort startup so agents never launch into an unprepared workDir.
	PreStart []string

	// SessionSetup is a list of shell commands run after session creation,
	// between verify-alive and nudge. Commands run in gc's process through the
	// platform's command interpreter (see [ShellCommandContext]).
	SessionSetup []string

	// SessionSetupScript is a script path run after session_setup commands.
	// Receives context via env vars (GC_SESSION plus existing GC_* vars).
	SessionSetupScript string

	// SessionLive is a list of idempotent shell commands run at startup
	// (after session_setup) and re-applied on config change without restart.
	// Typical use: tmux theming, keybindings, status bars.
	SessionLive []string

	// ProviderName is the resolved provider name (e.g., "claude", "codex").
	// Used for launch/runtime behavior that follows a built-in family.
	ProviderName string

	// ProviderOverlayName is the concrete provider name used for per-provider
	// overlay filtering. When empty, ProviderName is used for compatibility.
	ProviderOverlayName string

	// InstallAgentHooks lists additional provider hook slots whose
	// overlay/per-provider/<name>/ content should be staged alongside
	// ProviderOverlayName's. Populated from the agent's install_agent_hooks
	// config, so an agent running Claude can still get a materialized
	// .gemini/settings.json for parallel tooling.
	InstallAgentHooks []string

	// PackOverlayDirs lists overlay directories from packs. Contents are
	// copied to the session workdir before the agent's own OverlayDir,
	// providing additive pack-level file staging with lower priority.
	PackOverlayDirs []string

	// OverlayDir is the host-side overlay directory whose contents should
	// be copied into the session's working directory. Used by the exec
	// provider (e.g., K8s) to kubectl cp overlay files into the pod.
	// Empty means no overlay. Highest priority — overwrites pack overlays.
	OverlayDir string

	// CopyFiles lists files/directories to stage before the command runs.
	// Provider.Start handles the copy atomically: for local providers,
	// files are copied to workDir; for remote providers, files are
	// transported into the session environment.
	CopyFiles []CopyEntry

	// FingerprintExtra carries additional config data that isn't part of
	// the session startup command (pool sizing, skill and MCP hashes, ...).
	// Each key has a ChangePolicy (FingerprintExtraChangePolicy); only
	// Restart keys participate in fingerprint comparison.
	FingerprintExtra map[string]string

	// PromptSuffix is the shell-quoted prompt text appended to Command
	// when starting the session. Excluded from CoreFingerprint because
	// it contains beacon text with timestamps or other volatile data
	// that should not trigger restarts. On Windows the ACP provider
	// refuses it: no prompt text may reach a command line there (see
	// [ShellQuote]), so an ACP agent's prompts ride Nudge instead.
	PromptSuffix string

	// PromptFlag is the CLI flag (e.g., "--prompt") prepended to
	// PromptSuffix when constructing the startup command. When empty,
	// PromptSuffix is appended as a bare positional argument. Stored
	// separately so the tmux adapter's file-expansion path can
	// reconstruct the command correctly for long prompts.
	PromptFlag string

	// FreshOnly makes Start create a fresh runtime or fail: a name the
	// provider already holds, live or dead, returns ErrSessionExists, and
	// Start never recycles, kills or reuses the runtime holding it. The v2
	// start effect sets it (CONTRACT v5 S1, I24); legacy never does.
	// Excluded from every fingerprint.
	FreshOnly bool

	// FreshCommand is Command without its conversation: the launch command with
	// every option of this start. The session manager relaunches it when the
	// start dies and it would otherwise go back to the command stored on the
	// session, which lacks the options of the session and of its work. Providers
	// ignore it. Excluded from every fingerprint.
	FreshCommand string

	// PermissionRestriction names the written permission setting that restricts
	// the session, "" when none does. It is for a runtime that composes its own
	// launch: such a setting may pass no flag, and then Command does not show it.
	// Excluded from every fingerprint.
	PermissionRestriction string

	// ProgramStatus is the session's OSC 7501 capture declaration, derived
	// from the provider's program_status binding, the city switch and the
	// transport. The zero value declares nothing. Excluded from every
	// fingerprint: capture is applied at the leaf, and arming or healing it
	// never restarts the agent.
	ProgramStatus ProgramStatusArm
}

// K8sSecretEnv projects a Kubernetes Secret key into a pod environment variable.
type K8sSecretEnv struct {
	Name   string
	Secret string
	Key    string
}

// K8sSecretMount projects a Kubernetes Secret into a pod filesystem path.
type K8sSecretMount struct {
	Secret    string
	MountPath string
}

// OverlayProviderNames returns the effective provider overlay slots to stage for
// cfg, preserving first-use order while skipping empty and duplicate names.
func OverlayProviderNames(cfg Config) []string {
	return OverlayProviderNamesFromParts(cfg.ProviderName, cfg.ProviderOverlayName, cfg.InstallAgentHooks)
}

// OverlayProviderNamesFromParts returns the effective provider overlay slots
// for a launch provider, concrete overlay provider, and installed hooks.
//
// The concrete providerOverlayName is the primary slot, falling back to the
// launch family providerName only when the concrete name is empty. Callers that
// stage onto a real overlay source should instead use
// EffectiveOverlayProviderNames, which downgrades a concrete name with no
// per-provider/<concrete>/ directory to the family so a custom provider (e.g.
// base="builtin:pi" "pi-vllm", which has no per-provider/pi-vllm/ overlay)
// still stages the family overlay where its hooks live (gc-6bw8o), while a
// provider that ships its own overlay (e.g. Kiro) keeps it.
func OverlayProviderNamesFromParts(providerName, providerOverlayName string, installAgentHooks []string) []string {
	primary := strings.TrimSpace(providerOverlayName)
	if primary == "" {
		primary = strings.TrimSpace(providerName)
	}
	providers := make([]string, 0, 1+len(installAgentHooks))
	providers = appendOverlayProviderName(providers, primary)
	for _, hook := range installAgentHooks {
		providers = appendOverlayProviderName(providers, hook)
	}
	return providers
}

func appendOverlayProviderName(providers []string, name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return providers
	}
	for _, existing := range providers {
		if existing == name {
			return providers
		}
	}
	return append(providers, name)
}

// SyncWorkDirEnv returns cfg with GC_DIR synchronized to WorkDir.
// It copies the Env map before mutation so callers can safely derive
// per-session configs from shared template state.
func SyncWorkDirEnv(cfg Config) Config {
	if cfg.WorkDir == "" {
		return cfg
	}
	if cfg.Env != nil && cfg.Env["GC_DIR"] == cfg.WorkDir {
		return cfg
	}
	env := make(map[string]string)
	for k, v := range cfg.Env {
		env[k] = v
	}
	env["GC_DIR"] = cfg.WorkDir
	cfg.Env = env
	return cfg
}
