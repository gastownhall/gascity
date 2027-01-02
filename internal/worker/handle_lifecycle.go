package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/sessionlog"
	workertranscript "github.com/gastownhall/gascity/internal/worker/transcript"
)

// Start ensures the worker exists and its runtime is live.
func (h *SessionHandle) Start(ctx context.Context, by sessionpkg.Actor) (err error) {
	event := h.beginOperationEvent(ctx, workerOperationStart)
	defer func() { event.finish(err) }()

	id, err := h.ensureSessionID()
	if err != nil {
		return err
	}
	startCommand, err := h.startCommand(id)
	if err != nil {
		return err
	}
	hints, err := h.startHints()
	if err != nil {
		return err
	}
	err = h.manager.Start(ctx, by, id, startCommand, hints)
	return err
}

// StartResolved starts or resumes the worker using a caller-supplied runtime
// command and hints, under inc, the incarnation the caller minted under
// by.Lease. This is a migration bridge for higher layers that already
// materialize provider-specific runtime config but should still delegate the
// provider-specific runtime bring-up through the worker boundary.
func (h *SessionHandle) StartResolved(ctx context.Context, by sessionpkg.Actor, inc sessionpkg.Incarnation, startCommand string, hints runtime.Config) (err error) {
	_, err = h.StartResolvedWithWitness(ctx, by, inc, startCommand, hints)
	return err
}

// StartResolvedWithWitness is StartResolved and reports the session layer's
// evidence for whether it reused an existing runtime or attempted
// Provider.Start.
func (h *SessionHandle) StartResolvedWithWitness(ctx context.Context, by sessionpkg.Actor, inc sessionpkg.Incarnation, startCommand string, hints runtime.Config) (witness sessionpkg.StartRuntimeWitness, err error) {
	event := h.beginOperationEvent(ctx, workerOperationStartResolved)
	defer func() { event.finish(err) }()

	id, err := h.ensureSessionID()
	if err != nil {
		return witness, err
	}
	command := strings.TrimSpace(startCommand)
	if command == "" {
		command, err = h.startCommand(id)
		if err != nil {
			return witness, err
		}
	}
	startHints := hints
	if strings.TrimSpace(startHints.Command) == "" {
		if startHints, err = h.startHints(); err != nil {
			return witness, err
		}
	}
	witness, err = h.manager.StartRuntimeOnlyWithWitness(ctx, by, id, inc, command, startHints)
	return witness, err
}

// Attach ensures the worker runtime is live and then attaches the caller's
// terminal using the underlying session transport.
func (h *SessionHandle) Attach(ctx context.Context, by sessionpkg.Actor) (err error) {
	event := h.beginOperationEvent(ctx, workerOperationAttach)
	defer func() { event.finish(err) }()

	id, err := h.ensureSessionID()
	if err != nil {
		return err
	}
	resumeCommand, err := h.startCommand(id)
	if err != nil {
		return err
	}
	hints, err := h.startHints()
	if err != nil {
		return err
	}
	err = h.manager.Attach(ctx, by, id, resumeCommand, hints)
	return err
}

// Create materializes the worker session without requiring API callers to
// invoke session.Manager lifecycle methods directly.
func (h *SessionHandle) Create(ctx context.Context, mode CreateMode) (info sessionpkg.Info, err error) {
	event := h.beginOperationEvent(ctx, workerOperationCreate)
	defer func() { event.finish(err) }()

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.sessionID != "" {
		info, err = h.manager.Get(h.sessionID)
		return info, err
	}

	switch mode {
	case CreateModeDeferred:
		info, err = h.createDeferredLocked()
		return info, err
	case CreateModeStarted:
		info, err = h.createStartedLocked(ctx)
		return info, err
	default:
		err = fmt.Errorf("%w: unknown create mode %q", ErrHandleConfig, mode)
		return sessionpkg.Info{}, err
	}
}

// Reset requests a fresh restart for the worker while preserving the bead.
func (h *SessionHandle) Reset(ctx context.Context) (err error) {
	event := h.beginOperationEvent(ctx, workerOperationReset)
	defer func() { event.finish(err) }()

	id := h.currentSessionID()
	if id == "" {
		err = fmt.Errorf("%w: reset requires an existing bead-backed session", ErrOperationUnsupported)
		return err
	}
	err = h.manager.RequestFreshRestart(id)
	return err
}

// ResetFenced is Reset for a request made from inside the session: it records
// the restart only while the session row still records the caller's
// incarnation, instanceToken being the caller's GC_INSTANCE_TOKEN
// (session.Manager.RequestFreshRestartFenced). casOnly reports whether the
// city records only by compare-and-swap (a v2 city); nil allows the checked
// write. instanceToken is never logged.
func (h *SessionHandle) ResetFenced(ctx context.Context, instanceToken string, casOnly func() bool) (err error) {
	event := h.beginOperationEvent(ctx, workerOperationReset)
	defer func() { event.finish(err) }()

	id := h.currentSessionID()
	if id == "" {
		err = fmt.Errorf("%w: reset requires an existing bead-backed session", ErrOperationUnsupported)
		return err
	}
	err = h.manager.RequestFreshRestartFenced(id, instanceToken, casOnly)
	return err
}

// CheckResetFenced reports ResetFenced's decision on a fresh read of the
// session row, writing nothing (session.Manager.CheckFreshRestartFenced).
// instanceToken is never logged.
func (h *SessionHandle) CheckResetFenced(_ context.Context, instanceToken string, casOnly func() bool) error {
	id := h.currentSessionID()
	if id == "" {
		return fmt.Errorf("%w: reset requires an existing bead-backed session", ErrOperationUnsupported)
	}
	return h.manager.CheckFreshRestartFenced(id, instanceToken, casOnly)
}

// Stop suspends the worker runtime while preserving conversation state.
//
// This carries OPERATOR intent: it has targeted, single-session callers (the
// `gc session suspend` controller-down fallback, idle auto-suspend, the legacy
// API mux), so a state the machine cannot suspend still returns the illegal
// transition rather than tearing a runtime down anyway. The city stop/restart
// sweep uses StopForShutdown instead.
func (h *SessionHandle) Stop(ctx context.Context, by sessionpkg.Actor) (err error) {
	event := h.beginOperationEvent(ctx, workerOperationStop)
	defer func() { event.finish(err) }()

	id := h.currentSessionID()
	if id == "" {
		return nil
	}
	err = h.manager.Suspend(ctx, by, id, false)
	return err
}

// StopForShutdown is Stop for the city stop/restart sweep, which issues a stop
// across every session bead with no state pre-filter. Only that sweep may use
// it: it additionally tears down a DRAINING seat instead of rejecting it with an
// illegal transition, because rejecting those made every restart skip them and
// leave them alive holding their pool slot names (ga-rxhu2), and a CREATING
// seat whose start brought the runtime up but has not committed it active,
// because rejecting that made the stop error out and leave the live runtime
// running past the shutdown (ga-fqdzdy). Neither writes the row: a creating
// row keeps its in-flight marker for the next start to read. `gc rig restart`
// sweeps a rig through this stop while the controller runs, so there the
// teardown can land under a start still in flight (SESSION-START-026).
//
// Kept as a separate method rather than a flag on Stop so the latitude cannot
// reach a targeted operator path by accident — that is exactly how it leaked
// before: keying the intent on the METHOD Stop handed the same ungated mid-drain
// teardown to `gc session suspend` whenever the controller was down.
func (h *SessionHandle) StopForShutdown(ctx context.Context) (err error) {
	event := h.beginOperationEvent(ctx, workerOperationStop)
	defer func() { event.finish(err) }()

	id := h.currentSessionID()
	if id == "" {
		return nil
	}
	err = h.manager.Suspend(ctx, sessionpkg.Actor{Kind: sessionpkg.ActorSweep}, id, false)
	return err
}

// StopIdle is Stop for the chat idle auto-suspend ([chat_sessions]
// idle_timeout): it suspends without the operator's hold, so the session
// resumes on its next wake reason.
func (h *SessionHandle) StopIdle(ctx context.Context, by sessionpkg.Actor) (err error) {
	event := h.beginOperationEvent(ctx, workerOperationStop)
	defer func() { event.finish(err) }()

	id := h.currentSessionID()
	if id == "" {
		return nil
	}
	err = h.manager.Suspend(ctx, by, id, true)
	return err
}

// Kill terminates the live runtime without mutating the persisted lifecycle.
func (h *SessionHandle) Kill(ctx context.Context, by sessionpkg.Actor) (err error) {
	event := h.beginOperationEvent(ctx, workerOperationKill)
	defer func() { event.finish(err) }()

	id := h.currentSessionID()
	if id == "" {
		return nil
	}
	err = h.manager.Kill(ctx, by, id)
	return err
}

// KillFenced is Kill under the session kill fence
// (session.Manager.KillFencedReport), the operator kill `gc session kill`
// runs: the caller's lease (by.Lease) covers the fence write, the stop and the
// asleep sync, and the report says whether a fresh read under the lease found
// the runtime already gone. warn receives the best-effort warnings.
func (h *SessionHandle) KillFenced(ctx context.Context, by sessionpkg.Actor, warn func(string)) (report sessionpkg.KillReport, err error) {
	event := h.beginOperationEvent(ctx, workerOperationKill)
	defer func() { event.finish(err) }()

	id := h.currentSessionID()
	if id == "" {
		return report, nil
	}
	kill := func(ctx context.Context, by sessionpkg.Actor) error { return h.manager.Kill(ctx, by, id) }
	report, err = h.manager.KillFencedReport(ctx, by, id, kill, warn)
	return report, err
}

// KillRuntimeGone reports KillFenced's "runtime already gone" verdict taken
// now, without the lease (session.Manager.KillRuntimeGone).
func (h *SessionHandle) KillRuntimeGone(ctx context.Context) (bool, error) {
	id := h.currentSessionID()
	if id == "" {
		return false, nil
	}
	return h.manager.KillRuntimeGone(ctx, id)
}

// Close permanently ends the worker session.
func (h *SessionHandle) Close(ctx context.Context, by sessionpkg.Actor) (err error) {
	_, err = h.CloseDetailed(ctx, by)
	return err
}

// CloseDetailed permanently ends the worker session and reports cleanup artifacts.
func (h *SessionHandle) CloseDetailed(ctx context.Context, by sessionpkg.Actor) (result sessionpkg.CloseResult, err error) {
	event := h.beginOperationEvent(ctx, workerOperationClose)
	defer func() { event.finish(err) }()

	id := h.currentSessionID()
	if id == "" {
		return result, nil
	}
	result, err = h.manager.CloseDetailed(ctx, by, id)
	return result, err
}

// Rename updates the user-facing session title.
func (h *SessionHandle) Rename(ctx context.Context, title string) (err error) {
	event := h.beginOperationEvent(ctx, workerOperationRename)
	defer func() { event.finish(err) }()

	id := h.currentSessionID()
	if id == "" {
		return nil
	}
	err = h.manager.Rename(id, strings.TrimSpace(title))
	return err
}

// Peek captures recent provider output without attaching.
func (h *SessionHandle) Peek(_ context.Context, lines int) (string, error) {
	id := h.currentSessionID()
	if id == "" {
		return "", sessionpkg.ErrSessionInactive
	}
	return h.manager.Peek(id, lines)
}

// State returns the worker-level lifecycle view.
func (h *SessionHandle) State(ctx context.Context) (State, error) {
	id := h.currentSessionID()
	if id == "" {
		return State{Phase: PhaseStopped, Provider: h.providerLabel()}, nil
	}

	info, err := h.manager.Get(id)
	if err != nil {
		return State{}, err
	}
	state := State{
		SessionID:   info.ID,
		SessionName: info.SessionName,
		Provider:    h.providerLabel(),
		Detail:      string(info.State),
	}

	switch info.State {
	case sessionpkg.StateStartPending, sessionpkg.StateCreating:
		state.Phase = PhaseStarting
		return state, nil
	case sessionpkg.StateDraining:
		state.Phase = PhaseStopping
		return state, nil
	case sessionpkg.StateAsleep, sessionpkg.StateSuspended, sessionpkg.StateDrained, sessionpkg.StateArchived:
		state.Phase = PhaseStopped
		return state, nil
	case sessionpkg.StateQuarantined:
		pending, err := h.Pending(ctx)
		if err != nil {
			return State{}, err
		}
		state.Phase = PhaseBlocked
		state.Pending = pending
		return state, nil
	case sessionpkg.StateActive, sessionpkg.StateAwake:
		state.Program = h.programStatus(info.SessionName)
		pending, err := h.Pending(ctx)
		if err != nil {
			return State{}, err
		}
		// Under the program-status shadow switch, the phase this view
		// settles on is recorded beside the record this view read
		// (observation), the reading its phase decides with under on; the
		// phase returned is this view's alone.
		defer func() { h.manager.RecordObservationShadow(info, state.Program, observationVerdict(state.Phase)) }()
		if pending != nil {
			state.Phase = PhaseBlocked
			state.Pending = pending
			return state, nil
		}
		if phase, decided := ProgramPhase(state.Program); decided {
			state.Phase = phase
			return state, nil
		}
		state.Phase = PhaseReady
		provider := h.historyProvider(info)
		// A family that derives activity from history (zcode) has no tail
		// chunk: its verdict needs the whole mirror parsed. Keyless, it used to
		// take the history load below on every poll; the probe memoizes that
		// derivation per mirror generation instead. Keyless tail-chunk
		// families keep the history-backed probe, whose tail read is not fenced
		// to the adapter's search roots.
		if strings.TrimSpace(info.SessionKey) == "" && !sessionlog.DerivesActivityFromHistory(provider) {
			// A gc ACP capture records turn state at its tail, so a bounded
			// backward scan decides activity without parsing the whole
			// capture, which grows with every streamed chunk.
			if info.Transport == "acp" {
				if path, pathErr := h.manager.TranscriptPath(id, h.adapter.SearchPaths); pathErr == nil && sessionlog.IsACPCapturePath(path) {
					if activity, actErr := h.adapter.TailActivityForProvider(provider, path); actErr == nil && activity == TailActivityInTurn {
						state.Phase = PhaseBusy
					}
					return state, nil
				}
			}
			if history, histErr := h.historyWithRequest(HistoryRequest{TailCompactions: 1}); histErr == nil && history != nil {
				if history.TailState.Activity == TailActivityInTurn {
					state.Phase = PhaseBusy
				}
			}
			return state, nil
		}
		if path, pathErr := h.manager.TranscriptPath(id, h.adapter.SearchPaths); pathErr == nil && strings.TrimSpace(path) != "" {
			if activity, actErr := h.adapter.TailActivityForProvider(provider, path); actErr == nil && activity == TailActivityInTurn {
				state.Phase = PhaseBusy
			}
		}
		return state, nil
	default:
		if info.Closed {
			state.Phase = PhaseStopped
			return state, nil
		}
		state.Phase = PhaseUnknown
	}

	return state, nil
}

// programStatus reads runtime session sessionName's judged program status
// through the session manager; a reading the runtime cannot take is Unread
// (ProgramStatusOf).
func (h *SessionHandle) programStatus(sessionName string) runtime.ProgramStatus {
	ps, err := h.manager.ProgramStatusByName(sessionName)
	if err != nil {
		return runtime.ProgramStatus{}
	}
	return ps
}

// Message sends a user turn to the worker.
func (h *SessionHandle) Message(ctx context.Context, by sessionpkg.Actor, req MessageRequest) (result MessageResult, err error) {
	event := h.beginOperationEvent(ctx, workerOperationMessage)
	defer func() {
		event.payload.Queued = boolPointer(result.Queued)
		event.finish(err)
		if err == nil {
			h.recordInvocationTelemetry(ctx)
		}
	}()

	if strings.TrimSpace(req.Text) == "" {
		err = fmt.Errorf("message text is required")
		return MessageResult{}, err
	}
	id, err := h.ensureSessionID()
	if err != nil {
		return MessageResult{}, err
	}
	if _, held, lookErr := heldDelivery(ctx, req.Redelivery, req.DeliveryKey, h.lookupDelivery(id)); lookErr != nil || held {
		err = lookErr
		result = MessageResult{Replayed: held}
		return result, err
	}
	startCommand := h.startCommand
	if req.Delivery == DeliveryIntentInterruptNow {
		startCommand = h.restartCommand
	}
	resumeCommand, err := startCommand(id)
	if err != nil {
		return MessageResult{}, err
	}
	hints, err := h.startHints()
	if err != nil {
		return MessageResult{}, err
	}
	if req.DeliveryKey != "" {
		ctx = runtime.WithNudgeDeliveryKey(ctx, req.DeliveryKey)
	}
	outcome, err := h.manager.Submit(ctx, by, id, req.Text, resumeCommand, hints, submitIntent(req.Delivery))
	if err != nil && req.QueueBehindPending && errors.Is(err, sessionpkg.ErrPendingInteraction) &&
		!errors.Is(err, sessionpkg.ErrReplacementNotPrepared) {
		if err = h.manager.QueueSubmit(id, req.Text); err != nil {
			return MessageResult{}, err
		}
		result = MessageResult{Queued: true}
		return result, nil
	}
	if err != nil {
		return MessageResult{}, err
	}
	result = MessageResult{Queued: outcome.Queued, Deferred: outcome.Deferred, Interrupt: outcome.Interrupt}
	return result, nil
}

// Interrupt soft-stops the in-flight worker turn: the one req.Turn names, or
// with no Turn whatever runs. It is InterruptAs with no actor.
func (h *SessionHandle) Interrupt(ctx context.Context, req InterruptRequest) error {
	_, err := h.interrupt(ctx, nil, req)
	return err
}

// InterruptAs soft-stops the in-flight worker turn for by, as
// InterruptRequest documents, and reports whether its OnFailure restart
// replaced the runtime.
func (h *SessionHandle) InterruptAs(ctx context.Context, by sessionpkg.Actor, req InterruptRequest) (InterruptResult, error) {
	return h.interrupt(ctx, &by, req)
}

// interrupt is InterruptAs for by, nil for no actor.
func (h *SessionHandle) interrupt(ctx context.Context, by *sessionpkg.Actor, req InterruptRequest) (result InterruptResult, err error) {
	event := h.beginOperationEvent(ctx, workerOperationInterrupt)
	defer func() { event.finish(err) }()

	if err = req.validate(by); err != nil {
		return InterruptResult{}, err
	}
	if req.Turn != "" {
		return h.interruptTurn(ctx, by, req)
	}
	id := h.currentSessionID()
	if id == "" {
		if !req.Fence.IsZero() {
			err = h.noRowFenceMiss()
		}
		return InterruptResult{}, err
	}
	var unfenced bool
	if req, unfenced, err = h.unfenceable(id, req); err != nil {
		return InterruptResult{}, err
	}
	if unfenced {
		ctx = runtime.WithInputFence(ctx, runtime.InputFence{})
	}
	opts, err := h.stopTurnOptions(ctx, by, id, req)
	if err != nil {
		return InterruptResult{}, err
	}
	result.Unfenced = unfenced
	switch {
	case opts.ForReplacement || opts.Restart != nil:
		stopCtx := ctx
		if !req.Fence.IsZero() {
			stopCtx = runtime.WithInputFence(ctx, req.Fence)
		}
		var report sessionpkg.StopTurnReport
		report, err = h.manager.StopTurnWith(stopCtx, id, opts)
		result.Restarted = report.Restarted
	case !req.Fence.IsZero():
		err = h.manager.StopTurnFenced(ctx, id, req.Fence)
	default:
		if _, bounded := ctx.Deadline(); bounded {
			// A caller with a deadline (the lane's effect budget) waits for
			// the session mutation lock only until it.
			err = h.manager.StopTurnIf(ctx, id, nil)
		} else {
			err = h.manager.StopTurn(id)
		}
	}
	err = sessionStopResult(id, err)
	return result, err
}

// sessionStopResult is err, from session id's session-scoped stop, in the
// classes InterruptRequest.Turn documents for session scope. A stop that
// failed before it sent anything for a cause it names no other sentinel for
// (session.ErrStopNotSent) is runtime.ErrSessionNotFound when its row,
// loaded under the session mutation lock, was gone, closed or not a session,
// as a turn read has it (turnRowError), and ErrInterruptNotSent otherwise: a
// row that would not load, or an actor refused a restart.
func sessionStopResult(id string, err error) error {
	switch {
	case !errors.Is(err, sessionpkg.ErrStopNotSent):
		return err
	case TurnSessionGone(err):
		return fmt.Errorf("interrupting session %s: %w: %w", id, runtime.ErrSessionNotFound, err)
	}
	return fmt.Errorf("interrupting session %s: %w: %w", id, ErrInterruptNotSent, err)
}

// unfenceable is req with its fence dropped, and true, when req allows it
// (AllowUnfenced) and session id's runtime cannot fence the session; else
// req as it is. A fencing that cannot be read is an error wrapping
// ErrInterruptNotSent.
func (h *SessionHandle) unfenceable(id string, req InterruptRequest) (InterruptRequest, bool, error) {
	if req.Fence.IsZero() || !req.AllowUnfenced {
		return req, false, nil
	}
	fencing, err := h.manager.InputFencing(id)
	if err != nil {
		return req, false, fmt.Errorf("interrupting session %s: reading its input fencing: %w: %w", id, ErrInterruptNotSent, err)
	}
	if fencing != runtime.InputFencingNone {
		return req, false, nil
	}
	req.Fence = runtime.InputFence{}
	return req, true, nil
}

// stopTurnOptions are the session stop's options for req's policy: a
// replacement, refused where the session's turn is not replaced by an
// interrupt (replacementRefusal), and a restart on failure
// (restartOnFailure). A plain interrupt has none. What it cannot read is an
// error wrapping ErrInterruptNotSent.
func (h *SessionHandle) stopTurnOptions(ctx context.Context, by *sessionpkg.Actor, id string, req InterruptRequest) (sessionpkg.StopTurnOptions, error) {
	var opts sessionpkg.StopTurnOptions
	if req.ForReplacement {
		plan, err := h.planTurnsWithin(ctx)
		if err != nil {
			return opts, fmt.Errorf("interrupting session %s for a replacement: %w: %w", id, ErrInterruptNotSent, err)
		}
		if err := replacementRefusal(plan.caps.Replace, plan.info.SessionName); err != nil {
			return opts, err
		}
		opts.ForReplacement = true
	}
	restart, err := h.restartOnFailure(by, id, req.OnFailure)
	if err != nil {
		return opts, err
	}
	opts.Restart = restart
	return opts, nil
}

// restartOnFailure is the session stop's or turn interrupt's restart for an
// interrupt whose policy is onFailure: for InterruptOnFailureRestart, one by
// by with session id's start command and hints; for any other policy, none
// (nil). A start command it cannot read is an error wrapping
// ErrInterruptNotSent.
func (h *SessionHandle) restartOnFailure(by *sessionpkg.Actor, id string, onFailure InterruptOnFailure) (*sessionpkg.StopTurnRestart, error) {
	if onFailure != InterruptOnFailureRestart {
		return nil, nil
	}
	resume, err := h.restartCommand(id)
	if err != nil {
		return nil, fmt.Errorf("interrupting session %s, restarting it on failure: %w: %w", id, ErrInterruptNotSent, err)
	}
	hints, err := h.startHints()
	if err != nil {
		return nil, fmt.Errorf("interrupting session %s, restarting it on failure: %w: %w", id, ErrInterruptNotSent, err)
	}
	return &sessionpkg.StopTurnRestart{By: *by, ResumeCommand: resume, Hints: hints}, nil
}

// replacementRefusal is why an interrupt for a replacement
// (InterruptRequest.ForReplacement) cannot run on a session whose turn is
// replaced as replace says, or nil: only an interrupt replaces it there
// (interrupt or interrupt_reset). A restart replaces it otherwise, and none
// cannot be replaced at all.
func replacementRefusal(replace TurnReplace, session string) error {
	switch replace {
	case TurnReplaceInterrupt, TurnReplaceInterruptReset:
		return nil
	}
	return fmt.Errorf("interrupting %s for a replacement, which it takes as %q: %w", session, replace, sessionpkg.ErrTurnInterruptUnsupported)
}

// Nudge sends a best-effort redirect message to the worker.
func (h *SessionHandle) Nudge(ctx context.Context, by sessionpkg.Actor, req NudgeRequest) (result NudgeResult, err error) {
	ctx = nudgeDeliveryContext(ctx, req)
	event := h.beginOperationEvent(ctx, workerOperationNudge)
	defer func() {
		event.payload.Delivered = boolPointer(result.Delivered)
		event.finish(err)
		if err == nil {
			h.recordInvocationTelemetry(ctx)
		}
	}()

	if strings.TrimSpace(req.Text) == "" {
		err = fmt.Errorf("nudge text is required")
		return NudgeResult{}, err
	}
	// Refuse a malformed fenced request, or one with no session row to
	// deliver into, before ensureSessionID, which may create a session row.
	if err = h.fencedNudgeRefusal(req); err != nil {
		return NudgeResult{}, err
	}
	id, err := h.ensureSessionID()
	if err != nil {
		return NudgeResult{}, err
	}
	ctx, unfenced, err := fencedNudgeContext(ctx, req, func() (runtime.InputFencing, error) { return h.manager.InputFencing(id) })
	if err != nil {
		return NudgeResult{}, err
	}
	defer func() { result.Unfenced = unfenced && result.Delivered && !result.Replayed }()
	receipt, held, err := heldDelivery(ctx, req.Redelivery, req.DeliveryKey, h.lookupDelivery(id))
	if err != nil {
		return NudgeResult{}, err
	}
	if held {
		result = NudgeResult{Delivered: true, Replayed: true, Receipt: receipt}
		return result, nil
	}
	resumeCommand, err := h.startCommand(id)
	if err != nil {
		return NudgeResult{}, err
	}
	switch req.Delivery {
	case "", NudgeDeliveryDefault:
		if normalizeNudgeWakePolicy(req.Wake) == NudgeWakeLiveOnly {
			delivered, err := h.manager.SendLiveOnly(ctx, id, req.Text, h.runtimeHints().ProcessNames)
			if err != nil {
				return NudgeResult{}, err
			}
			result = NudgeResult{Delivered: delivered}
			return result, nil
		}
		hints, err := h.startHints()
		if err != nil {
			return NudgeResult{}, err
		}
		outcome, err := h.manager.Send(ctx, by, id, req.Text, resumeCommand, hints)
		if err != nil {
			return NudgeResult{}, err
		}
		result = sentNudgeResult(outcome)
		return result, nil
	case NudgeDeliveryImmediate:
		if normalizeNudgeWakePolicy(req.Wake) == NudgeWakeLiveOnly {
			delivered, err := h.manager.SendImmediateLiveOnly(ctx, id, req.Text, h.runtimeHints().ProcessNames)
			if err != nil {
				return NudgeResult{}, err
			}
			result = NudgeResult{Delivered: delivered}
			return result, nil
		}
		hints, err := h.startHints()
		if err != nil {
			return NudgeResult{}, err
		}
		outcome, err := h.manager.SendImmediate(ctx, by, id, req.Text, resumeCommand, hints)
		if err != nil {
			return NudgeResult{}, err
		}
		result = sentNudgeResult(outcome)
		return result, nil
	case NudgeDeliveryWaitIdle:
		if normalizeNudgeWakePolicy(req.Wake) == NudgeWakeLiveOnly {
			delivered, err := h.manager.TryWaitIdleNudgeLiveOnly(ctx, id, req.Source, req.Text, h.runtimeHints().ProcessNames)
			if err != nil {
				return NudgeResult{}, err
			}
			result = NudgeResult{Delivered: delivered}
			return result, nil
		}
		hints, err := h.startHints()
		if err != nil {
			return NudgeResult{}, err
		}
		delivered, err := h.manager.TryWaitIdleNudge(ctx, by, id, req.Source, req.Text, resumeCommand, hints)
		if errors.Is(err, sessionpkg.ErrResumeHeld) {
			// Not queued: the caller queues it and prints the held note.
			return NudgeResult{Undelivered: NudgeUndeliveredHeld}, nil
		}
		if err != nil {
			return NudgeResult{}, err
		}
		result = NudgeResult{Delivered: delivered}
		return result, nil
	default:
		err = fmt.Errorf("unknown nudge delivery %q", req.Delivery)
		return NudgeResult{}, err
	}
}

// lookupDelivery is session id's delivery lookup for heldDelivery.
func (h *SessionHandle) lookupDelivery(id string) func(context.Context, string) (runtime.DeliveryReceipt, bool, error) {
	return func(ctx context.Context, key string) (runtime.DeliveryReceipt, bool, error) {
		return h.manager.LookupDelivery(ctx, id, key)
	}
}

// fencedNudgeRefusal is validateFencedNudge's refusal of req, or, for a
// fenced req to a handle with no session row, a miss finding it absent: no
// incarnation exists for the fence to name.
func (h *SessionHandle) fencedNudgeRefusal(req NudgeRequest) error {
	if err := validateFencedNudge(req); err != nil || req.Fence.IsZero() {
		return err
	}
	if h.currentSessionID() == "" {
		return h.noRowFenceMiss()
	}
	return nil
}

// noRowFenceMiss is a fenced input's miss on a handle with no session row,
// named as the caller names the session: by explicit name, alias or template.
func (h *SessionHandle) noRowFenceMiss() error {
	return &runtime.FenceMismatchError{Session: firstNonEmpty(h.session.ExplicitName, h.session.Alias, h.session.Template), Found: runtime.FenceFoundAbsent}
}

// sentNudgeResult: a session that could not take the nudge now queued it.
func sentNudgeResult(outcome sessionpkg.SubmitOutcome) NudgeResult {
	if outcome.Queued {
		return NudgeResult{Undelivered: NudgeQueued}
	}
	return NudgeResult{Delivered: true}
}

func (h *SessionHandle) ensureSessionID() (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessionID != "" {
		return h.sessionID, nil
	}
	info, err := h.createDeferredLocked()
	if err != nil {
		return "", err
	}
	return info.ID, nil
}

func (h *SessionHandle) createDeferredLocked() (sessionpkg.Info, error) {
	info, err := h.manager.CreateSession(context.Background(), sessionpkg.CreateOptions{
		BeadOnly:     true,
		Alias:        h.session.Alias,
		ExplicitName: h.session.ExplicitName,
		Template:     h.session.Template,
		Title:        h.session.Title,
		Command:      h.session.Command,
		WorkDir:      h.session.WorkDir,
		Provider:     h.session.Provider,
		Transport:    h.session.Transport,
		Resume:       h.session.Resume,
		ExtraMeta:    cloneStringMap(h.session.Metadata),
	})
	if err != nil {
		return sessionpkg.Info{}, err
	}
	h.sessionID = info.ID
	return info, nil
}

func (h *SessionHandle) createStartedLocked(ctx context.Context) (sessionpkg.Info, error) {
	info, err := h.manager.CreateSession(ctx, sessionpkg.CreateOptions{
		Alias:        h.session.Alias,
		ExplicitName: h.session.ExplicitName,
		Template:     h.session.Template,
		Title:        h.session.Title,
		Command:      h.session.Command,
		WorkDir:      h.session.WorkDir,
		Provider:     h.session.Provider,
		Transport:    h.session.Transport,
		Env:          cloneStringMap(h.session.Env),
		Resume:       h.session.Resume,
		Hints:        cloneRuntimeConfig(h.session.Hints),
		ExtraMeta:    cloneStringMap(h.session.Metadata),
	})
	if err != nil {
		return sessionpkg.Info{}, err
	}
	h.sessionID = info.ID
	return info, nil
}

func (h *SessionHandle) currentSessionID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessionID
}

func (h *SessionHandle) startCommand(id string) (string, error) {
	info, pr, err := sessionRecordViaManager(h.manager, id)
	if err != nil {
		return "", err
	}
	if h.session.StartRefusal != nil {
		// Without a command the manager starts nothing, and reaches a live runtime.
		if obs, err := h.manager.ObserveRuntimeForInfo(info, h.session.Hints.ProcessNames); err == nil && obs.Running {
			return "", nil
		}
		return "", h.startRefused(id)
	}
	resumeInfo := info
	if command := strings.TrimSpace(h.session.Command); command != "" {
		resumeInfo.Command = command
	}
	if firstProviderSessionStart(info.State, pr.Metadata) &&
		h.session.Resume.SessionIDFlag != "" &&
		strings.TrimSpace(info.SessionKey) != "" {
		return startCommandWithSessionID(resumeInfo, h.session)
	}
	if provider := strings.TrimSpace(h.session.Provider); provider != "" {
		resumeInfo.Provider = provider
	}
	if resumeFlag := strings.TrimSpace(h.session.Resume.ResumeFlag); resumeFlag != "" {
		resumeInfo.ResumeFlag = resumeFlag
	}
	if resumeStyle := strings.TrimSpace(h.session.Resume.ResumeStyle); resumeStyle != "" {
		resumeInfo.ResumeStyle = resumeStyle
	}
	if resumeCommand := strings.TrimSpace(h.session.Resume.ResumeCommand); resumeCommand != "" {
		resumeInfo.ResumeCommand = resumeCommand
	}
	if h.unlaunchedSessionKey(info, pr) {
		return startCommandWithSessionID(resumeInfo, h.session)
	}
	return sessionpkg.BuildResumeCommand(resumeInfo), nil
}

// restartCommand is startCommand for what may stop the live runtime and start it
// again. A session that may not be started is refused before anything is sent.
func (h *SessionHandle) restartCommand(id string) (string, error) {
	if h.session.StartRefusal != nil {
		return "", h.startRefused(id)
	}
	return h.startCommand(id)
}

func (h *SessionHandle) startRefused(id string) error {
	return fmt.Errorf("starting session %s: %w", id, h.session.StartRefusal)
}

// unlaunchedSessionKey reports whether the row's stored session key never
// launched a conversation a resume could reattach to, so the start should open
// a fresh conversation under the stored key with the provider's session-id
// flag instead. The key must have a session-id flag to open one with, no
// committed start may vouch for it, and the keyed transcript the resume would
// reattach to must be probeable and absent under the roots this launch reads.
// A committed start (started_config_hash) with no conversation reset pending
// (continuation_reset_pending) vouches for the key, which then resumes
// whatever the probe reads: a conversation under a root the probe cannot see,
// such as a wrapper's own config dir, is not started over, and one whose
// transcript is gone fails its resume into the session manager's
// committed-conversation rule. A pending reset means the hash no longer speaks
// for the key: a churn reset keeps the hash while it clears the key, which the
// session sync then mints anew. The probe is the same probe and root rule the
// reconciler's own start applies (workertranscript.KeyedProbeRoots): the
// handle's search paths, plus the projects root of an absolute
// CLAUDE_CONFIG_DIR the launch's env names. A relative or ~ value adds no
// root; a provider whose transcript layout cannot be probed, a missing key or
// work dir, and a transcript that is present all keep the resume.
func (h *SessionHandle) unlaunchedSessionKey(info sessionpkg.Info, pr sessionpkg.PersistedResponse) bool {
	if h.session.Resume.SessionIDFlag == "" || strings.TrimSpace(info.SessionKey) == "" {
		return false
	}
	if strings.TrimSpace(pr.Metadata["started_config_hash"]) != "" &&
		strings.TrimSpace(pr.Metadata["continuation_reset_pending"]) == "" {
		return false
	}
	hints := h.runtimeHints()
	workDir := strings.TrimSpace(hints.WorkDir)
	if workDir == "" {
		workDir = info.WorkDir
	}
	provider := h.historyProvider(info)
	roots := h.adapter.SearchPaths
	if dir, ok := workertranscript.ClaudeConfigProjectsRoot(hints.Env); ok {
		roots = MergeSearchPaths(append(append([]string(nil), roots...), dir))
	}
	present, probeable := workertranscript.HasKeyedTranscript(
		workertranscript.KeyedProbeRoots(roots, provider), provider, workDir, info.SessionKey)
	return probeable && !present
}

func startCommandWithSessionID(info sessionpkg.Info, spec SessionSpec) (string, error) {
	command := strings.TrimSpace(info.Command)
	if command == "" {
		command = strings.TrimSpace(spec.Command)
	}
	if command == "" {
		command = strings.TrimSpace(info.Provider)
	}
	if command == "" {
		command = strings.TrimSpace(spec.Provider)
	}
	if command == "" {
		return "", fmt.Errorf("%w: command is required to start session", ErrHandleConfig)
	}
	return command + " " + spec.Resume.SessionIDFlag + " " + info.SessionKey, nil
}

func firstProviderSessionStart(state sessionpkg.State, metadata map[string]string) bool {
	switch state {
	case sessionpkg.StateStartPending, sessionpkg.StateCreating:
	default:
		return false
	}
	if strings.TrimSpace(metadata["creation_complete_at"]) != "" {
		return false
	}
	return strings.TrimSpace(metadata["started_config_hash"]) == ""
}

func (h *SessionHandle) providerLabel() string {
	if h.session.Profile != "" {
		return string(h.session.Profile)
	}
	return h.session.Provider
}

// historyProvider resolves the provider string sessionlog dispatches transcript
// reads and tail-activity derivation on. The worker_profile override wins; after
// that the raw provider_kind takes precedence over the provider name because a
// custom alias's name carries no family signal ("glm53" is a zcode seat) or a
// misleading one ("kimi-k3-manifold" is a claude seat). Sessions without a
// stamped kind keep resolving by name. Mirrors the kind-over-name precedence
// used by transcript discovery (session.Manager.TranscriptPathClassified),
// which is the rung that keeps the file found and the reader used on the same
// family; the Profile override above and the spec.Provider fallback below have
// no discovery counterpart. Like discovery, this skips the builtin_ancestor
// rung that session.ProviderFamilyFromInfo walks first — every current stamping
// site writes provider_kind from that same ancestor, so skipping it cannot
// change the answer.
func (h *SessionHandle) historyProvider(info sessionpkg.Info) string {
	if h.session.Profile != "" {
		return string(h.session.Profile)
	}
	if kind := strings.TrimSpace(info.ProviderKind); kind != "" {
		return kind
	}
	if strings.TrimSpace(info.Provider) != "" {
		return info.Provider
	}
	return h.session.Provider
}

func (h *SessionHandle) runtimeHints() runtime.Config {
	cfg := cloneRuntimeConfig(h.session.Hints)
	cfg.Env = mergeStringMaps(cfg.Env, h.session.Env)
	cfg.FreshCommand = strings.TrimSpace(h.session.Command)
	return cfg
}

// startHints is runtimeHints for a manager call that can start or resume the
// runtime: the session's FinalizeStartEnv, if any, completes its environment.
// Calls that only read or reach a live runtime use runtimeHints and never pay
// for, or fail on, the finalizer.
func (h *SessionHandle) startHints() (runtime.Config, error) {
	cfg := h.runtimeHints()
	if h.session.FinalizeStartEnv == nil {
		return cfg, nil
	}
	env, err := h.session.FinalizeStartEnv(cloneStringMap(cfg.Env))
	if err != nil {
		return runtime.Config{}, fmt.Errorf("preparing start environment for session %q: %w", h.session.Template, err)
	}
	cfg.Env = env
	return cfg, nil
}

func submitIntent(intent DeliveryIntent) sessionpkg.SubmitIntent {
	switch intent {
	case DeliveryIntentFollowUp:
		return sessionpkg.SubmitIntentFollowUp
	case DeliveryIntentInterruptNow:
		return sessionpkg.SubmitIntentInterruptNow
	default:
		return sessionpkg.SubmitIntentDefault
	}
}

// observationVerdict is the shadow observation token for a phase this view
// settled on for a live session: Busy is busy, Blocked pending, and Ready
// idle; any other phase reads indeterminate.
func observationVerdict(phase Phase) runtime.ProgramVerdict {
	switch phase {
	case PhaseBusy:
		return runtime.ProgramVerdictBusy
	case PhaseBlocked:
		return runtime.ProgramVerdictPending
	case PhaseReady:
		return runtime.ProgramVerdictIdle
	default:
		return runtime.ProgramVerdictIndeterminate
	}
}
