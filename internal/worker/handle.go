package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/pricing"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/usage"
)

var (
	// ErrHandleConfig reports that a worker handle was constructed with an
	// incomplete or invalid configuration.
	ErrHandleConfig = errors.New("worker handle configuration is invalid")
	// ErrHistoryUnavailable reports that the worker has no discoverable
	// transcript yet.
	ErrHistoryUnavailable = errors.New("worker history is unavailable")
)

// StateHandle exposes worker lifecycle state queries.
type StateHandle interface {
	State(context.Context) (State, error)
}

// LifecycleHandle exposes worker lifecycle control operations.
type LifecycleHandle interface {
	Start(context.Context, sessionpkg.Actor) error
	StartResolved(context.Context, sessionpkg.Actor, sessionpkg.Incarnation, string, runtime.Config) error
	Attach(context.Context, sessionpkg.Actor) error
	Create(context.Context, CreateMode) (sessionpkg.Info, error)
	Reset(context.Context) error
	Stop(context.Context, sessionpkg.Actor) error
	// StopForShutdown is Stop with CITY-SHUTDOWN intent (an ActorSweep), for
	// the `gc stop` / `gc restart` sweep only. It carries latitude on lifecycle
	// states that have no live turn to suspend (a draining row, and a creating
	// row whose start has not committed), which a targeted operator Stop must
	// keep rejecting: it tears their runtime down and writes nothing to the row.
	StopForShutdown(context.Context) error
	// StopIdle is Stop for the chat idle auto-suspend: the operator's
	// transition rules, no operator hold.
	StopIdle(context.Context, sessionpkg.Actor) error
	Kill(context.Context, sessionpkg.Actor) error
	Close(context.Context, sessionpkg.Actor) error
	CloseDetailed(context.Context, sessionpkg.Actor) (sessionpkg.CloseResult, error)
	Rename(context.Context, string) error
	StateHandle
}

// StartResolvedWitnessHandle is the lifecycle start bridge with a
// session-layer witness. Reused means the session layer's IsRunning check
// found the runtime; ProviderStart means it attempted Provider.Start.
type StartResolvedWitnessHandle interface {
	StartResolvedWithWitness(context.Context, sessionpkg.Actor, sessionpkg.Incarnation, string, runtime.Config) (sessionpkg.StartRuntimeWitness, error)
}

// FencedKillHandle exposes the operator kill under the session kill fence. A
// handle bound to a session bead implements it; a bare runtime handle has no
// row to fence.
type FencedKillHandle interface {
	KillFenced(context.Context, sessionpkg.Actor, func(string)) (sessionpkg.KillReport, error)
	// KillRuntimeGone is KillFenced's "runtime already gone" verdict taken
	// without the lease (session.Manager.KillRuntimeGone).
	KillRuntimeGone(context.Context) (bool, error)
}

// FencedResetHandle exposes a fresh-restart request made from inside the
// session, recorded only while the session row still records the caller's
// incarnation (SG-3). A handle bound to a session bead implements it; a bare
// runtime handle has no row to record the request on.
type FencedResetHandle interface {
	// ResetFenced records the restart request when the row's instance token
	// is instanceToken (session.Manager.RequestFreshRestartFenced). casOnly
	// reports whether the city records only by compare-and-swap (a v2 city);
	// nil allows the checked write.
	ResetFenced(ctx context.Context, instanceToken string, casOnly func() bool) error
	// CheckResetFenced is ResetFenced's decision taken now, with nothing
	// written (session.Manager.CheckFreshRestartFenced).
	CheckResetFenced(ctx context.Context, instanceToken string, casOnly func() bool) error
}

// MessagingHandle exposes live input delivery operations.
type MessagingHandle interface {
	// Message and Nudge may start or resume the session as the Actor may
	// (CONTRACT v5.9 D8).
	Message(context.Context, sessionpkg.Actor, MessageRequest) (MessageResult, error)
	Interrupt(context.Context, InterruptRequest) error
	// InterruptAs is Interrupt for by, reporting what the interrupt did
	// beyond its error; by may restart the runtime (InterruptRequest's
	// OnFailure restart). Interrupt is InterruptAs with no actor.
	InterruptAs(context.Context, sessionpkg.Actor, InterruptRequest) (InterruptResult, error)
	Nudge(context.Context, sessionpkg.Actor, NudgeRequest) (NudgeResult, error)
}

// HistoryHandle exposes normalized transcript history reads.
type HistoryHandle interface {
	History(context.Context, HistoryRequest) (*HistorySnapshot, error)
}

// TranscriptHandle exposes provider transcript reads and agent transcript access.
type TranscriptHandle interface {
	HistoryHandle
	Transcript(context.Context, TranscriptRequest) (*TranscriptResult, error)
	TranscriptPath(context.Context) (string, error)
	TranscriptRecords(context.Context) ([]json.RawMessage, error)
	AgentMappings(context.Context) ([]AgentMapping, error)
	AgentTranscript(context.Context, string) (*AgentTranscriptResult, error)
}

// InteractionHandle exposes worker blocking-interaction queries and responses.
type InteractionHandle interface {
	Pending(context.Context) (*PendingInteraction, error)
	PendingStatus(context.Context) (*PendingInteraction, bool, error)
	Respond(context.Context, InteractionResponse) error
}

// PeekHandle exposes best-effort live output peeking.
type PeekHandle interface {
	Peek(context.Context, int) (string, error)
}

// LiveObservationHandle exposes runtime presence observations for a worker target.
type LiveObservationHandle interface {
	LiveObservation(context.Context) (LiveObservation, error)
}

// Handle is the canonical in-memory worker API.
type Handle interface {
	LifecycleHandle
	MessagingHandle
	TranscriptHandle
	InteractionHandle
	PeekHandle
	LiveObservationHandle
	TurnHandle
}

// Phase captures the worker-level lifecycle state surfaced by [Handle.State].
type Phase string

const (
	// PhaseUnknown reports that the worker lifecycle phase is not yet known.
	PhaseUnknown Phase = "unknown"
	// PhaseStarting reports that the worker is starting up.
	PhaseStarting Phase = "starting"
	// PhaseReady reports that the worker is idle and ready for input.
	PhaseReady Phase = "ready"
	// PhaseBusy reports that the worker is actively processing work.
	PhaseBusy Phase = "busy"
	// PhaseBlocked reports that the worker is waiting on an interaction.
	PhaseBlocked Phase = "blocked"
	// PhaseStopping reports that shutdown is in progress.
	PhaseStopping Phase = "stopping"
	// PhaseStopped reports that the worker is not running.
	PhaseStopped Phase = "stopped"
	// PhaseFailed reports that the worker reached a terminal failure.
	PhaseFailed Phase = "failed"
)

// State is the worker-level lifecycle view.
type State struct {
	Phase       Phase               `json:"phase"`
	SessionID   string              `json:"session_id,omitempty"`
	SessionName string              `json:"session_name,omitempty"`
	Provider    string              `json:"provider,omitempty"`
	Detail      string              `json:"detail,omitempty"`
	Pending     *PendingInteraction `json:"pending,omitempty"`
	// Program is the session program's own judged OSC 7501 status, read
	// while the runtime is live. The zero (Unread) reading means unknown,
	// never idle. It decides Phase only when Program.Decides()
	// (ProgramPhase); its counters, nonce and annotations stay internal.
	Program runtime.ProgramStatus `json:"-"`
}

// DeliveryIntent controls how a message should be delivered.
type DeliveryIntent string

const (
	// DeliveryIntentDefault submits a normal follow-up turn.
	DeliveryIntentDefault DeliveryIntent = "default"
	// DeliveryIntentFollowUp explicitly marks the turn as a follow-up.
	DeliveryIntentFollowUp DeliveryIntent = "follow_up"
	// DeliveryIntentInterruptNow replaces current work immediately if possible.
	DeliveryIntentInterruptNow DeliveryIntent = "interrupt_now"
)

// MessageRequest submits a user turn to the worker.
type MessageRequest struct {
	Text     string         `json:"text"`
	Delivery DeliveryIntent `json:"delivery,omitempty"`
	// DeliveryKey is the caller's stable identity for this one delivery, as
	// NudgeRequest.DeliveryKey. It reaches a runtime that deduplicates keyed
	// deliveries on every intent that sends now, deliver-now and immediate
	// defaults included. A message the session queues (a follow-up, a
	// dormant row, a deliver-now that waits for the turn boundary) is later
	// delivered by the queue under the queue's own key.
	DeliveryKey string `json:"delivery_key,omitempty"`
	// Redelivery says DeliveryKey's delivery may already have reached the
	// session, as NudgeRequest.Redelivery. The lookup runs before anything
	// else the submit does: when the runtime holds the delivery there is no
	// turn sighting, interrupt, start or send, and the result is Replayed.
	// Ignored without a DeliveryKey.
	Redelivery bool `json:"redelivery,omitempty"`
	// QueueBehindPending is set by a caller that has already accepted the
	// message, such as a session create's initial message: a session waiting
	// on a pending interaction gets the message queued as a user turn for
	// after the interaction is answered (Queued), where a plain request is
	// refused with session.ErrPendingInteraction. A runtime-only handle has
	// no queue and refuses either way. A deliver-now whose interrupt went
	// out but whose replacement the interaction kept from being prepared
	// (session.ErrReplacementNotPrepared) is refused all the same: the queue
	// would deliver it as a plain message.
	QueueBehindPending bool `json:"queue_behind_pending,omitempty"`
}

// MessageResult reports whether a worker turn was queued or delivered now.
type MessageResult struct {
	Queued bool `json:"queued"`
	// Deferred: the actor queued it (session.SubmitOutcome.Deferred).
	Deferred bool `json:"-"`
	// Interrupt is what an interrupt_now did about the running turn
	// (session.SubmitOutcome.Interrupt); nil when no turn fence ran.
	Interrupt *sessionpkg.TurnInterruptReport `json:"-"`
	// Replayed: a redelivery the runtime already held. Nothing was done;
	// Queued is false and Interrupt nil.
	Replayed bool `json:"-"`
}

// CreateMode controls how a worker session should be materialized.
type CreateMode string

const (
	// CreateModeDeferred creates the session without starting live runtime work.
	CreateModeDeferred CreateMode = "deferred"
	// CreateModeStarted creates the session and starts the live runtime.
	CreateModeStarted CreateMode = "started"
)

// InterruptRequest controls one interrupt of the worker's current turn.
type InterruptRequest struct {
	// Fence, when set, confines every key and interrupt to the incarnation
	// it names (see runtime.InputFence). A runtime that cannot fence the
	// session refuses with runtime.ErrInputFenceUnsupported before sending
	// anything; a miss is a *runtime.FenceMismatchError, and a session that
	// is not running, or has no session row, is one finding it absent (both
	// handles; a turn-scoped interrupt on a SessionHandle with no session
	// created yet is refused first, as Turn documents). Past that the
	// handles differ. A SessionHandle maps the liveness it reads before the
	// stop as session.Manager.StopTurnFenced documents: an exited agent is a
	// miss finding it dead, and a read that cannot answer is
	// runtime.ErrRuntimeUnavailable. A RuntimeHandle takes no liveness read
	// and leaves the verdict to the runtime's guard; tmux's checks the agent
	// pane, not the agent process, so an interrupt into an exited agent
	// whose pane lives on can return nil. It is a capability and never
	// serialized. A turn-scoped interrupt takes it too, as a separate axis
	// from the turn (X11 §3.1): a turn names what to interrupt, not which
	// incarnation hosts it, since a resumed incarnation can carry on its
	// predecessor's transcript. On a transcript source every key goes under
	// the fence, after the turn check; a protocol source's runtime takes no
	// input fence on its turn interrupt, so a fenced one is refused with
	// runtime.ErrInputFenceUnsupported, nothing sent, unless AllowUnfenced.
	Fence runtime.InputFence `json:"-"`
	// Turn, when set, scopes the interrupt to the turn it names, a TurnID an
	// earlier CurrentTurn read reported (X11 §5.2, SESSION-RUNTIME-023).
	// Empty interrupts whatever runs (session scope): on a SessionHandle a
	// row the stop finds closed, gone or not a session when it loads it
	// under the session mutation lock is then an error wrapping
	// runtime.ErrSessionNotFound, and one that will not load an error
	// wrapping ErrInterruptNotSent, nothing sent either way. A turn-scoped
	// interrupt is refused, with nothing sent, unless the session's turn
	// capabilities record starts, fence at least checked and see ends at
	// least inferred: runtime.ErrTurnIdentityUnsupported, or
	// session.ErrTurnInterruptUnsupported when the runtime cannot interrupt
	// at all, and runtime.ErrTurnIdentityUnsupported too when a
	// SessionHandle has no session created yet, fenced or not. A closed
	// session row, or one closed by the time the stop or the interrupt holds
	// the session mutation lock, is an error wrapping
	// runtime.ErrSessionNotFound, nothing sent; a row that will not load is
	// runtime.ErrRuntimeUnavailable, nothing sent; either, when the stop or
	// the interrupt loaded the row under the lock, also wraps
	// session.ErrStopNotSent. It returns nil only once
	// a read of the session's turns shows the turn no longer current (or
	// the session gone) within 15 s of the check; a
	// *runtime.TurnNotCurrentError when the turn was not current, or the
	// runtime not running by a fresh liveness read, nothing sent; an error
	// wrapping runtime.ErrTurnNotEnded when it was interrupted but not seen
	// to end, which wraps no other sentinel (the last failure is in its text
	// only), so "sent" is never misread as unknown, unless a restart on
	// failure was withheld behind a pending interaction (OnFailure); and an
	// error wrapping runtime.ErrRuntimeUnavailable when it is unknown
	// whether anything was sent, which then wraps
	// session.ErrInterruptOutcomeUnknown too, or when the turn could not be
	// checked before ctx ended or its idle state could not be read (nothing
	// sent then). ctx bounds the wait for the session mutation lock and the
	// check before the keys.
	Turn string `json:"turn,omitempty"`
	// OnFailure is what the interrupt does when it was sent and its turn was
	// not seen to end. Empty and InterruptOnFailureFail return that error
	// (one wrapping runtime.ErrTurnNotEnded). InterruptOnFailureRestart
	// stops the runtime and starts it again in its place, inline, under the
	// runtime lease taken before anything is sent (DES-O1 §10.1, O1), and
	// then returns nil with InterruptResult.Restarted; only InterruptAs
	// takes it, with an actor that may start the runtime, else it is
	// refused, nothing sent, with an error wrapping session.ErrNoActor. A
	// restart whose start fails once the runtime stopped is an error
	// wrapping session.ErrRestartNotStarted, and one withheld (the caller's
	// ctx ended, a check refused the follow-up interrupt, or nothing showed
	// the interrupted turn still running: no read of it answered) an error
	// wrapping session.ErrInterruptOutcomeUnknown, as
	// session.StopTurnOptions.Restart documents. A restart is withheld too,
	// on either scope, when the idle wait after the keys ended on a pending
	// interaction (under program_status "on", a dialog the interrupted
	// program raised since the interrupt), which it would discard: that
	// error wraps session.ErrPendingInteraction beside
	// runtime.ErrTurnNotEnded, since the dialog holds the turn. A restart
	// applies to a keystroke runtime on a SessionHandle, whatever its turn
	// source: a turn-scoped interrupt on a protocol turn source whose
	// runtime interrupts by keystroke (ACP) interrupts the turn by protocol
	// first and restarts only once it is not seen to end
	// (session.Manager.InterruptTurn). A protocol runtime's stop may leave
	// it running, so its not-ended error is returned as with fail, and a
	// RuntimeHandle, which has no session row to restart from, refuses it,
	// nothing sent, with ErrInterruptRestartUnsupported.
	OnFailure InterruptOnFailure `json:"on_failure,omitempty"`
	// ForReplacement says a message replaces the interrupted turn
	// (deliver-now's interrupt step, X11 D11): once the turn settled, the
	// session is prepared for it as interrupt_now prepares it (Gemini's
	// reset of the interrupted turn, and on a keystroke runtime the input
	// box cleared for the message). It is refused, nothing sent, with an
	// error wrapping session.ErrTurnInterruptUnsupported, where the
	// session's turn is replaced otherwise or not at all
	// (TurnCapabilities.Replace restart or none), which is always so on a
	// RuntimeHandle. A preparation that fails is an error wrapping
	// session.ErrReplacementNotPrepared: the interrupt was sent and its
	// turn settled. So is one a pending interaction holds off, which sends
	// none of its keys and also wraps session.ErrPendingInteraction.
	ForReplacement bool `json:"for_replacement,omitempty"`
	// AllowUnfenced lets a fenced request (Fence) go out without its fence
	// where it cannot carry it, instead of being refused with
	// runtime.ErrInputFenceUnsupported: a protocol source's turn interrupt,
	// whose runtime reads no input fence, and a runtime that cannot fence
	// the session. The result then reports Unfenced.
	AllowUnfenced bool `json:"allow_unfenced,omitempty"`
}

// InterruptOnFailure is what an interrupt does when its turn is not seen to
// end (InterruptRequest.OnFailure).
type InterruptOnFailure string

// The interrupt failure policies, an interrupt op's on_failure.
const (
	// InterruptOnFailureFail returns the not-ended error.
	InterruptOnFailureFail InterruptOnFailure = "fail"
	// InterruptOnFailureRestart restarts the runtime inline.
	InterruptOnFailureRestart InterruptOnFailure = "restart"
)

// ErrInterruptRestartUnsupported refuses an interrupt whose OnFailure is
// restart on a handle that cannot restart the runtime: nothing is sent.
var ErrInterruptRestartUnsupported = errors.New("worker: the handle cannot restart the runtime after a failed interrupt")

// ErrInterruptNotSent reports an interrupt that failed before anything was
// sent: its policy's preparation (the restart's start command, the
// replacement's or the turn's plan, the session's input fencing) could not
// be read, or a session-scoped stop's load of the session row under the
// session mutation lock failed (session.ErrStopNotSent), and the caller may
// retry it as it is; or the request was refused (an unknown OnFailure, a
// restart with no actor that may start the runtime, an invalid fence).
var ErrInterruptNotSent = errors.New("worker: the interrupt failed before anything was sent")

// InterruptResult reports what one interrupt did beyond its error.
type InterruptResult struct {
	// Restarted says the interrupt was sent, its turn was not seen to end,
	// and OnFailure restart replaced the runtime.
	Restarted bool
	// Unfenced says a fenced request (InterruptRequest.Fence) went without
	// its fence, as AllowUnfenced permits where the fence cannot be carried.
	Unfenced bool
}

// validate checks req's policy for by (nil for none) before anything is sent: a known
// OnFailure, an actor for a restart, and a valid fence when one is set. A
// refusal wraps ErrInterruptNotSent.
func (req InterruptRequest) validate(by *sessionpkg.Actor) error {
	switch req.OnFailure {
	case "", InterruptOnFailureFail:
	case InterruptOnFailureRestart:
		if by == nil || by.Kind == 0 {
			return fmt.Errorf("interrupt on_failure restart: %w: %w", ErrInterruptNotSent, sessionpkg.ErrNoActor)
		}
	default:
		return fmt.Errorf("interrupt on_failure %q is not fail or restart: %w", req.OnFailure, ErrInterruptNotSent)
	}
	if !req.Fence.IsZero() {
		if err := req.Fence.Validate(); err != nil {
			return fmt.Errorf("interrupt fence: %w: %w", ErrInterruptNotSent, err)
		}
	}
	return nil
}

// NudgeDelivery controls how a nudge should be delivered.
type NudgeDelivery string

const (
	// NudgeDeliveryDefault uses the provider's default nudge path.
	NudgeDeliveryDefault NudgeDelivery = "default"
	// NudgeDeliveryImmediate delivers the nudge as soon as possible.
	NudgeDeliveryImmediate NudgeDelivery = "immediate"
	// NudgeDeliveryWaitIdle waits for an idle boundary before nudging.
	NudgeDeliveryWaitIdle NudgeDelivery = "wait_idle"
)

// NudgeRequest delivers a best-effort wake or redirect message.
type NudgeRequest struct {
	Text     string          `json:"text"`
	Delivery NudgeDelivery   `json:"delivery,omitempty"`
	Source   string          `json:"source,omitempty"`
	Wake     NudgeWakePolicy `json:"wake,omitempty"`
	// DeliveryKey is the caller's stable identity for this one delivery. A
	// caller that redelivers the same content after an unknown outcome
	// passes the same key, so a runtime that deduplicates keyed deliveries
	// ([runtime.KeyedNudgeProvider]) replays the first delivery instead of
	// delivering twice. Distinct content needs a distinct key. Empty
	// delivers unkeyed. Default and immediate delivery carry the key to a
	// runtime that deduplicates keyed deliveries; wait-idle delivery goes
	// out unkeyed.
	DeliveryKey string `json:"delivery_key,omitempty"`
	// Redelivery says DeliveryKey's delivery may already have reached the
	// session: an earlier attempt under the key timed out, lost its answer
	// or crashed. A runtime that keeps keyed deliveries is asked first; one
	// it holds is not sent again, and the result is Delivered and Replayed
	// with its receipt. A failed lookup is the nudge's error, wrapping
	// runtime.ErrNudgeNotSent; nothing is sent. Ignored without a
	// DeliveryKey.
	Redelivery bool `json:"redelivery,omitempty"`
	// Retype says Text was typed into the session before and was not
	// recorded: the runtime sends it no key unless it sees its input box.
	// Only a fenced nudge can say so; without a fence the nudge is refused
	// with runtime.ErrNudgeNotSent.
	Retype bool `json:"retype,omitempty"`
	// Fence, when set, delivers only to the incarnation it names (see
	// runtime.InputFence): a miss is a *runtime.FenceMismatchError, and a
	// runtime that cannot fence the session refuses with
	// runtime.ErrInputFenceUnsupported unless AllowUnfenced. A session with
	// no session row, or not running, is a miss finding it absent and one
	// whose agent exited a miss finding it dead, where an unfenced nudge
	// reports it undelivered; a liveness read that fails is
	// runtime.ErrRuntimeUnavailable (both handles). A fenced nudge must be
	// live-only with default or immediate delivery (ErrFencedNudgeShape). It
	// is a capability and never serialized.
	Fence runtime.InputFence `json:"-"`
	// AllowUnfenced lets a fenced nudge to a runtime that cannot fence the
	// session go out unfenced; the result then reports Unfenced.
	AllowUnfenced bool `json:"allow_unfenced,omitempty"`
}

// ErrFencedNudgeShape reports a fenced nudge that is not live-only, or that
// waits for idle: a fenced nudge never starts a runtime, and the wait-idle
// path cannot report a refused send.
var ErrFencedNudgeShape = errors.New("a fenced nudge must be live-only with default or immediate delivery")

// validateFencedNudge refuses a fenced request that names no incarnation
// or lacks the fenced shape. A request with no fence passes.
func validateFencedNudge(req NudgeRequest) error {
	if req.Fence.IsZero() {
		return nil
	}
	if err := req.Fence.Validate(); err != nil {
		return err
	}
	if normalizeNudgeWakePolicy(req.Wake) != NudgeWakeLiveOnly || req.Delivery == NudgeDeliveryWaitIdle {
		return ErrFencedNudgeShape
	}
	switch req.Delivery {
	case "", NudgeDeliveryDefault, NudgeDeliveryImmediate:
		return nil
	}
	return ErrFencedNudgeShape
}

// fencedNudgeContext applies req's fence to ctx (fencedContext) and marks a
// retype (NudgeRequest.Retype), which only a fenced runtime call carries.
func fencedNudgeContext(ctx context.Context, req NudgeRequest, fencing func() (runtime.InputFencing, error)) (context.Context, bool, error) {
	fenced, unfenced, err := fencedContext(ctx, req, fencing)
	if err != nil || !req.Retype {
		return fenced, unfenced, err
	}
	if unfenced || req.Fence.IsZero() {
		return ctx, false, fmt.Errorf("%w: a retype needs an input fence", runtime.ErrNudgeNotSent)
	}
	return runtime.WithNudgeRetype(fenced), false, nil
}

// fencedContext applies req's fence to ctx. The request's field is the
// worker's only fence: a request with no fence returns ctx with any input
// fence it carried cleared, so a caller's ctx fence never reaches a path
// (wait-idle, a wake that starts the runtime) the fenced shape refuses.
// Otherwise the request must pass validateFencedNudge; then fencing (the
// runtime's fencing of the session) decides: a runtime that cannot fence is
// refused with runtime.ErrInputFenceUnsupported, or, when req.AllowUnfenced,
// delivered without the fence and reported unfenced.
func fencedContext(ctx context.Context, req NudgeRequest, fencing func() (runtime.InputFencing, error)) (context.Context, bool, error) {
	if req.Fence.IsZero() {
		if _, ok := runtime.InputFenceFrom(ctx); ok {
			ctx = runtime.WithInputFence(ctx, runtime.InputFence{})
		}
		return ctx, false, nil
	}
	if err := validateFencedNudge(req); err != nil {
		return ctx, false, err
	}
	f, err := fencing()
	if err != nil {
		return ctx, false, err
	}
	if f == runtime.InputFencingNone {
		if req.AllowUnfenced {
			return runtime.WithInputFence(ctx, runtime.InputFence{}), true, nil
		}
		return ctx, false, runtime.ErrInputFenceUnsupported
	}
	return runtime.WithInputFence(ctx, req.Fence), false, nil
}

// nudgeDeliveryContext scopes req's delivery key to ctx for this one
// delivery (see [runtime.WithNudgeDeliveryKey]).
func nudgeDeliveryContext(ctx context.Context, req NudgeRequest) context.Context {
	if req.DeliveryKey == "" {
		return ctx
	}
	return runtime.WithNudgeDeliveryKey(ctx, req.DeliveryKey)
}

// NudgeResult reports whether the requested live delivery actually happened.
type NudgeResult struct {
	Delivered bool `json:"delivered"`
	// Undelivered names WHY a live delivery did not happen, for the callers
	// that downgrade to the queue and have to tell a human what they did.
	// Empty when Delivered is true, and empty for a downgrade this type does
	// not (yet) distinguish — a caller must treat it as a hint, never as a
	// second copy of Delivered.
	Undelivered NudgeUndeliveredReason `json:"undelivered,omitempty"`
	// Unfenced reports a fenced request (NudgeRequest.Fence) delivered
	// without its fence, as AllowUnfenced permits for a runtime that cannot
	// fence the session. Set only when Delivered, and never when Replayed.
	Unfenced bool `json:"unfenced,omitempty"`
	// Replayed reports a redelivery (NudgeRequest.Redelivery) the runtime
	// already held: nothing was sent; Delivered is true.
	Replayed bool `json:"replayed,omitempty"`
	// Receipt is the runtime's receipt of the delivery, from a runtime that
	// deduplicates keyed deliveries: for a delivery a RuntimeHandle made
	// now, or one a redelivery's lookup found (either handle). A
	// SessionHandle's live delivery goes through the session manager and
	// reports none. Zero otherwise; never text.
	Receipt runtime.DeliveryReceipt `json:"-"`
}

// NudgeUndeliveredReason is the closed set of reasons a live nudge did not
// reach the session. It is a typed enum rather than free text because it is
// interpolated into operator-facing output.
type NudgeUndeliveredReason string

const (
	// NudgeUndeliveredProviderUnsupported means this provider/transport cannot
	// take a live wait-idle delivery at all, so the nudge can only be queued. It
	// is a property of the runtime, not of the session's current state.
	NudgeUndeliveredProviderUnsupported NudgeUndeliveredReason = "live_delivery_unsupported"
	// NudgeUndeliveredNoIdleBoundary means the provider CAN take live delivery
	// but the session never reached the idle boundary within the wait window.
	NudgeUndeliveredNoIdleBoundary NudgeUndeliveredReason = "no_idle_boundary"
	// NudgeUndeliveredPendingInteraction means the session is waiting on a
	// pending interaction such as a tool permission prompt. Typing into it
	// would answer the prompt, so the nudge waits until it is resolved.
	NudgeUndeliveredPendingInteraction NudgeUndeliveredReason = "pending_interaction"
	// NudgeUndeliveredHeld means the session is held, which a nudge does not
	// resume (CONTRACT v5.9 D8), and nothing queued the nudge: the caller
	// must queue it (a wait-idle nudge).
	NudgeUndeliveredHeld NudgeUndeliveredReason = "session_held"
	// NudgeQueuedHeld means the session is held and the nudge was queued for
	// it; the caller must not queue it again.
	NudgeQueuedHeld NudgeUndeliveredReason = "session_held_queued"
	// NudgeQueued means the session could not take the nudge now (it is held,
	// (ActorBackground) not running, its agent is dead in a pane still up, it
	// runs a turn the nudge's submit keys would interrupt, or it waits on a
	// pending interaction) and queued it itself; the caller must not queue
	// it again.
	NudgeQueued NudgeUndeliveredReason = "queued"
	// NudgeUndeliveredAgentDead means the pane is up but its agent is dead (a
	// crash the controller has not healed), or a fresh read could not vouch
	// for it: text typed now would be lost with the pane, and nothing queued
	// the nudge, so the caller queues it (mc-48az4).
	NudgeUndeliveredAgentDead NudgeUndeliveredReason = "agent_dead"
)

// NudgeWakePolicy controls whether a nudge may wake a stopped session.
type NudgeWakePolicy string

const (
	// NudgeWakeIfNeeded allows the nudge to wake a stopped session first.
	NudgeWakeIfNeeded NudgeWakePolicy = "wake_if_needed"
	// NudgeWakeLiveOnly only delivers the nudge to already-live sessions.
	NudgeWakeLiveOnly NudgeWakePolicy = "live_only"
)

func normalizeNudgeWakePolicy(policy NudgeWakePolicy) NudgeWakePolicy {
	if policy == NudgeWakeLiveOnly {
		return policy
	}
	return NudgeWakeIfNeeded
}

// HistoryRequest scopes transcript loading for a worker.
type HistoryRequest struct {
	TailCompactions int `json:"tail_compactions,omitempty"`
	// LogicalID, when set, replaces the session's own logical conversation ID
	// (session.Info.LogicalConversationID). The handle stitches snapshots that
	// share it, so a caller-supplied value must change whenever the session
	// starts a new conversation.
	LogicalID     string `json:"logical_conversation_id,omitempty"`
	BeforeEntryID string `json:"before_entry_id,omitempty"`
	AfterEntryID  string `json:"after_entry_id,omitempty"`
}

// PendingInteraction is the worker-level view of a blocking interaction.
type PendingInteraction struct {
	RequestID string            `json:"request_id,omitempty"`
	Kind      string            `json:"kind,omitempty"`
	Prompt    string            `json:"prompt,omitempty"`
	Options   []string          `json:"options,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

// InteractionResponse resolves a pending interaction.
type InteractionResponse struct {
	RequestID string            `json:"request_id,omitempty"`
	Action    string            `json:"action"`
	Text      string            `json:"text,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	// Fence, when set, confines the answer to the incarnation it names
	// (see runtime.InputFence): a runtime that cannot fence answers to the
	// session (runtime.ResponseFencingFor reports none) refuses with
	// runtime.ErrInputFenceUnsupported before sending anything, and a miss
	// is a *runtime.FenceMismatchError. A caller that may answer unfenced
	// checks the runtime's response fencing first and sends no fence.
	Fence runtime.InputFence `json:"-"`
}

// SessionSpec describes the concrete session materialized by a session-backed
// worker handle.
type SessionSpec struct {
	ID           string
	Profile      Profile
	Template     string
	Title        string
	Alias        string
	ExplicitName string
	Command      string
	WorkDir      string
	Provider     string
	Transport    string
	Env          map[string]string
	Resume       sessionpkg.ProviderResume
	Hints        runtime.Config
	Metadata     map[string]string
	StartRefusal error // see ResolvedRuntime.StartRefusal
}

// SessionHandleConfig configures a [SessionHandle].
type SessionHandleConfig struct {
	Manager     *sessionpkg.Manager
	SearchPaths []string
	Adapter     SessionLogAdapter
	Recorder    events.Recorder
	UsageSink   usage.Sink
	Session     SessionSpec
	// Pricing estimates per-invocation cost for telemetry. Nil falls back
	// to the registry built from shipped defaults.
	Pricing *pricing.Registry
	// ResolveBead reads one work bead by id, wherever it lives. Usage
	// attribution uses it to find the formula the session's acting bead was
	// compiled from. Nil leaves facts unattributed.
	ResolveBead func(id string) (beads.Bead, error)
	// FormulaMemo remembers the formula an acting bead belongs to. Nil is
	// valid and resolves on every batch.
	FormulaMemo *FormulaNameMemo
}

// SessionHandle is the production worker handle backed by session.Manager.
type SessionHandle struct {
	mu             sync.Mutex
	manager        *sessionpkg.Manager
	resolveBead    func(id string) (beads.Bead, error)
	formulaMemo    *FormulaNameMemo
	adapter        SessionLogAdapter
	recorder       events.Recorder
	usageSink      usage.Sink
	searchPaths    []string
	session        SessionSpec
	sessionID      string
	history        *HistorySnapshot
	historyRaw     historyGeneration
	pricing        *pricing.Registry
	invTelemetryMu sync.Mutex
	// sidecarDoneID is the session id whose transcript-session sidecar has been
	// confirmed written, guarded by sidecarMu. The keyed transcript path is stable
	// once the session key exists, so a matching id lets repeated turn/poll calls
	// skip both the keyed-path resolve and the write once the sidecar is current.
	sidecarMu     sync.Mutex
	sidecarDoneID string
	// sidecarRetrySchedule is nil in production, where the sidecar retry uses
	// time.AfterFunc. Tests supply a channel-backed scheduler to drive retries
	// deterministically.
	sidecarRetrySchedule  func(time.Duration, func())
	sidecarRetryID        string
	sidecarRetryAttempts  int
	sidecarRetryScheduled bool
	// turns is the turn-observation state (turn.go).
	turns turnObservation
}

var (
	_ Handle                     = (*SessionHandle)(nil)
	_ LifecycleHandle            = (*SessionHandle)(nil)
	_ StartResolvedWitnessHandle = (*SessionHandle)(nil)
	_ MessagingHandle            = (*SessionHandle)(nil)
	_ TranscriptHandle           = (*SessionHandle)(nil)
	_ HistoryHandle              = (*SessionHandle)(nil)
	_ InteractionHandle          = (*SessionHandle)(nil)
	_ PeekHandle                 = (*SessionHandle)(nil)
	_ LiveObservationHandle      = (*SessionHandle)(nil)
	_ TurnHandle                 = (*SessionHandle)(nil)
	_ TurnHandle                 = (*RuntimeHandle)(nil)
)

type historyGeneration struct {
	TranscriptStreamID string
	GenerationID       string
}

func cloneHistoryRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
}
