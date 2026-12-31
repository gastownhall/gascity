// session_reconciler.go implements the bead-driven reconciliation loop.
// It uses a wake/sleep model: for each session
// bead, compute whether the session should be awake, and manage lifecycle
// transitions using the Phase 2 building blocks.
//
// This reconciler uses desiredState (map[string]TemplateParams) for config
// queries and runtime.Provider directly for lifecycle operations. There
// is no dependency on agent types.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/storeref"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/gastownhall/gascity/internal/telemetry"
)

const maxIdleSleepProbesPerTick = 3

type wakeTarget struct {
	// info is the typed session.Info the wake evaluation + start-candidate stage
	// carries, captured from the coherent post-fold infoByID snapshot at the append
	// site below. It is the sole read surface (WI-6 R4 deleted the raw session bead
	// pointer).
	info  sessionpkg.Info
	tp    TemplateParams
	alive bool
}

// lifecycleTimerBlockerInfo reports the active lifecycle timer blocker (user hold /
// quarantine / pinned) from the typed Info.HeldUntil / Info.QuarantinedUntil /
// Info.PinAwake mirrors, using the metadataTimeInFuture rule for the timed
// blockers and a TrimSpace'd "true" compare for the pin, matching
// pinnedConfiguredNamedSessionKillProtected below and the projection's
// projectWakeCauses. Note the wake-pass suppression check
// (`info.PinAwake != "true"`) compares raw and is the one pin read that does
// not trim; it is not the precedent for this compare.
//
// This is the full ladder, reported as-is to the idle-timeout timer. The
// max-session-age timer narrows it — see maxSessionAgeBlockerInfo.
func lifecycleTimerBlockerInfo(info sessionpkg.Info, now time.Time) string {
	switch {
	case metadataTimeInFuture(info.HeldUntil, now):
		return "user_hold"
	case metadataTimeInFuture(info.QuarantinedUntil, now):
		return "quarantine"
	case strings.TrimSpace(info.PinAwake) == "true":
		return "pinned"
	default:
		return ""
	}
}

// maxSessionAgeBlockerInfo reports the active blocker for the max-session-age
// timer: lifecycleTimerBlockerInfo minus the pin. A pin exempts a session from
// the idle ladder, but it must not exempt it from the age-based restart.
//
// Deferring here would not keep the pinned session alive. max_session_age does
// not kill: SleepPatch records state=asleep with sleep_reason=max_session_age,
// and ComputeAwakeSet's durable pin override re-wakes an asleep pinned session
// on the next tick — "asleep" is absent from that override's pinBlockedByState
// set, and unlike the on-demand override directly above it, the pin override
// carries no sleep_reason guard. So the stop is the credential refresh the
// timer exists to perform, and deferring it would skip the refresh without
// saving the session.
//
// The defer would also be unbounded. user_hold and quarantine are
// timestamp-gated and self-clear once their deadline passes; a pin clears only
// when an operator unpins it, and the blocker rung has no consecutive-defer
// escape valve of the kind assigned_work_defer_limit gives the assigned-work
// rung. A pinned session would therefore never reach its age restart at all.
//
// Because lifecycleTimerBlockerInfo checks the timed blockers first, a
// "pinned" result means neither of them is active, so dropping it here loses
// no blocker.
func maxSessionAgeBlockerInfo(info sessionpkg.Info, now time.Time) string {
	if blocker := lifecycleTimerBlockerInfo(info, now); blocker != "pinned" {
		return blocker
	}
	return ""
}

// timerTraceCodes maps a lifecycle-timer decision's trace reason/outcome onto
// the typed Trace*Code vocabulary. TimerDecision.TraceReason/TraceOutcome are
// plain strings owned by internal/session (Layer 0-1), which cannot import the
// cmd/gc trace types — so the conversion lives here at the projection boundary.
// The switches are exhaustive over the closed value sets that
// DecideMaxSessionAge and DecideIdleTimeout emit today; each default arm is an
// identity passthrough, so recorded bytes stay truthful even if a ladder grows
// a value before this map does. TestTimerTraceCodesTotal converts that drift
// into a red test rather than a silent un-typing.
func timerTraceCodes(dec sessionpkg.TimerDecision) (TraceReasonCode, TraceOutcomeCode) {
	var reason TraceReasonCode
	switch dec.TraceReason {
	case string(TraceReasonMaxSessionAge):
		reason = TraceReasonMaxSessionAge
	case string(TraceReasonIdleTimeout):
		reason = TraceReasonIdleTimeout
	case string(TraceReasonUserHold):
		reason = TraceReasonUserHold
	case string(TraceReasonQuarantine):
		reason = TraceReasonQuarantine
	case string(TraceReasonPinned):
		reason = TraceReasonPinned
	case string(TraceReasonPending):
		reason = TraceReasonPending
	case string(TraceReasonPendingUnknown):
		reason = TraceReasonPendingUnknown
	case string(TraceReasonAssignedWork):
		reason = TraceReasonAssignedWork
	case string(TraceReasonAssignedWorkExhausted):
		reason = TraceReasonAssignedWorkExhausted
	case string(TraceReasonMinFloorIdleWorker):
		reason = TraceReasonMinFloorIdleWorker
	default:
		reason = TraceReasonCode(dec.TraceReason)
	}

	var outcome TraceOutcomeCode
	switch dec.TraceOutcome {
	case string(TraceOutcomeStop):
		outcome = TraceOutcomeStop
	case string(TraceOutcomeDeferredUserHold):
		outcome = TraceOutcomeDeferredUserHold
	case string(TraceOutcomeDeferredQuarantine):
		outcome = TraceOutcomeDeferredQuarantine
	case string(TraceOutcomeDeferredPinned):
		outcome = TraceOutcomeDeferredPinned
	case string(TraceOutcomeDeferredPending):
		outcome = TraceOutcomeDeferredPending
	case string(TraceOutcomeDeferredBusy):
		outcome = TraceOutcomeDeferredBusy
	case string(TraceOutcomeStopDeferExhausted):
		outcome = TraceOutcomeStopDeferExhausted
	case string(TraceOutcomeDeferredMinFloor):
		outcome = TraceOutcomeDeferredMinFloor
	default:
		outcome = TraceOutcomeCode(dec.TraceOutcome)
	}
	return reason, outcome
}

// pendingHoldTraceReason is the trace reason of a pending-interaction
// deferral: pending for a real prompt, pending_unknown for a probe that could
// not answer.
func pendingHoldTraceReason(hold pendingInteractionAnswer) TraceReasonCode {
	if hold == pendingInteractionUnknown {
		return TraceReasonPendingUnknown
	}
	return TraceReasonPending
}

// pendingHoldTimerDecision relabels a lifecycle timer's pending deferral as
// pending_unknown when the probe could not answer. The ladders take only a
// yes/no pending fact, so the unknown answer reaches them as yes; the action
// is unchanged.
func pendingHoldTimerDecision(dec sessionpkg.TimerDecision, hold pendingInteractionAnswer) sessionpkg.TimerDecision {
	if hold == pendingInteractionUnknown && dec.Action == sessionpkg.TimerActionDefer && dec.TraceReason == string(TraceReasonPending) {
		dec.TraceReason = string(TraceReasonPendingUnknown)
	}
	return dec
}

// isDrainAckStopPendingInfo reports whether a session is parked in the drain-ack
// stop-pending state from the typed Info.MetadataState (raw "state") /
// Info.StateReason mirrors, with TrimSpace compares.
func isDrainAckStopPendingInfo(info sessionpkg.Info) bool {
	return strings.TrimSpace(info.MetadataState) == string(sessionpkg.StateDraining) &&
		strings.TrimSpace(info.StateReason) == sessionpkg.DrainAckStopPendingReason
}

// markDrainAckStopPending persists the drain-ack stop-pending transition
// (legacyAct.MarkStopPending) and returns the refreshed Info as a LOCAL fold
// (write-returns-Info, Step 6d), so the two callers assign it directly, and
// the decision the async stop executes against.
//
// The mark is decided on the drain's basis when the ack is the controller's
// own and the controller still tracks its drain (drainState.basis), and on
// info otherwise (an agent's own ack, or a drain the tracker lost). A tick decides on its snapshot, but the mark lands
// only while the row still carries the deciding facts, so a stale snapshot's
// decision never executes: an operator's resume that consumed the hold the
// drain began under refuses it (SR3-1), on this tick or a later one (SR2-1).
// A controller drain whose basis moved is void: its reconciler-owned ack
// and tracker entry are cleared and the runtime left up. An agent's ack is
// never cleared here. On a deferral or a
// refusal the input Info is returned unchanged with a false ok, so the caller
// skips the fold and the stop.
func markDrainAckStopPending(act legacyAct, info sessionpkg.Info, dops drainOps, dt *drainTracker, clk clock.Clock) (sessionpkg.Info, sessionpkg.Decided, bool) {
	if info.ID == "" || act.store == nil {
		return info, sessionpkg.Decided{}, false
	}
	if act.stderr == nil {
		act.stderr = io.Discard
	}
	name := strings.TrimSpace(info.SessionNameMetadata)
	if name == "" {
		name = info.ID
	}
	// The controller's drain basis decides only the controller's own ack. An
	// agent's ack is the agent's decision, made on the row as it is now. An
	// ack whose source cannot be read defers: no mark, no void, no clear.
	d, tracked := sessionpkg.Decide(info, sessionpkg.FactsLegacyStopPending), false
	switch drainAckOwnerOf(act.sp, name) {
	case drainAckOwnerUnknown:
		fmt.Fprintf(act.stderr, "session reconciler: marking drain-ack stop-pending %s deferred: its ack's source is unreadable\n", name) //nolint:errcheck
		return info, sessionpkg.Decided{}, false
	case drainAckOwnerController:
		if dt != nil {
			if ds := dt.get(info.ID); ds != nil {
				d, tracked = ds.basis, true
			}
		}
	}
	now := clk.Now().UTC()
	res, stop, err := act.MarkStopPending(d, now)
	switch {
	case errors.Is(err, errActDeferred):
		fmt.Fprintf(act.stderr, "session reconciler: marking drain-ack stop-pending %s %v\n", name, err) //nolint:errcheck
	case err != nil:
		fmt.Fprintf(act.stderr, "session reconciler: marking drain-ack stop-pending %s: %v\n", name, err) //nolint:errcheck
	case res == sessionpkg.CommitLanded:
		return info.ApplyPatch(sessionpkg.DrainAckStopPendingPatch(now)), stop, true
	case res == sessionpkg.CommitMoved && tracked:
		fmt.Fprintf(act.stderr, "session reconciler: drain of %s void: the row moved off the basis the drain began on\n", name) //nolint:errcheck
		_ = clearReconcilerDrainAckMetadata(act.sp, name)
		if dops != nil {
			_ = dops.clearDrain(name)
		}
		clearDrainTrackerForStopPending(info.ID, dt)
	default:
		fmt.Fprintf(act.stderr, "session reconciler: marking drain-ack stop-pending %s refused (%v); deciding again next tick\n", name, res) //nolint:errcheck
	}
	return info, sessionpkg.Decided{}, false
}

// configDriftSeatHasLiveWork reports whether info's seat holds open or
// in_progress work, read live from the store rather than from the tick's seat
// work snapshot: the config-drift drain's claim fence asks it at the stop's
// commit point, where a claim that landed after the snapshot was read is
// exactly the one it exists to see.
func configDriftSeatHasLiveWork(sw *SeatWork, info sessionpkg.Info) (bool, error) {
	return sessionHasOpenAssignedWorkForReachableStore(sw.fresh(releaseScope(info, sw.Legs().cfg)), info)
}

// abandonConfigDriftStopPendingOnClaim is the post-write half of the
// config-drift drain's claim fence. The drain-ack arm checks for live work,
// then marks the row draining, and `gc hook --claim` refuses a seat whose row
// reads draining. A claim whose fence read the row before the mark landed can
// still commit after the arm's pre-check, so the arm re-reads the seat's work
// AFTER the mark. If work is there, it reverts the mark, cancels the
// config-drift drain and its ack, and reports true: the caller queues no stop.
//
// The revert is committed on the stop-pending decision (Store.Commit at
// FactsLegacyDrainStop): it writes only if a fresh read of the row still
// carries the state, state_reason, generation and instance_token the mark
// left. How far that protects another writer's state (a different drain's
// included) depends on the store:
//   - With conditional writes, the write is fenced at the revision of that
//     read, so the revert never overwrites another writer's state.
//   - Without them (conditional_writes off, or auto over a store that cannot
//     write conditionally), the read and the write are separate operations.
//     A competing write the read sees makes the revert back off, but one that
//     lands after the read and before the revert's write is overwritten with
//     prior's lifecycle fields, and the drain is abandoned as if the row were
//     still this arm's
//     (TestConfigDriftDrainAck_RevertWithoutConditionalWritesCanOverwriteInWindow).
//
// With the claim's own post-claim re-read of the row
// (writeHookClaimWorkResultForBead) this is a write-then-read on both sides.
// On a store where a committed write is visible to every later read from any
// process (read-after-write, which the bd/dolt store and MemStore provide), at
// least one side sees the other, so a claim never stays on a session this
// drain stops. When both see each other, both back off: the claim is released
// and the drain abandoned; the drift is re-detected next tick and the released
// work is claimable again.
//
// A failed probe fails closed (revert, keep the session running). A revert
// that does not land leaves the stop to proceed exactly as before.
func abandonConfigDriftStopPendingOnClaim(store beads.Store, sp runtime.Provider, dt *drainTracker, sw *SeatWork, prior, marked sessionpkg.Info, stop sessionpkg.Decided, name string, stderr io.Writer) (sessionpkg.Info, bool) {
	hasWork, err := configDriftSeatHasLiveWork(sw, prior)
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: re-checking assigned work after config-drift stop-pending mark for %s: %v\n", name, err) //nolint:errcheck
		hasWork = true
	}
	if !hasWork {
		return marked, false
	}
	patch := sessionpkg.RevertDrainAckStopPendingPatch(prior)
	res, err := sessionFrontDoor(store).Commit(stop, patch)
	if err != nil || res != sessionpkg.CommitLanded {
		fmt.Fprintf(stderr, "session reconciler: config-drift stop of %s found claimed work after its mark but could not revert the mark (%v, %v); stopping as decided\n", name, res, err) //nolint:errcheck
		return marked, false
	}
	if !cancelSessionConfigDriftDrainInfo(prior, sp, dt) {
		_ = clearReconcilerDrainAckMetadata(sp, name)
	}
	return marked.ApplyPatch(patch), true
}

func clearDrainTrackerForStopPending(id string, dt *drainTracker) {
	if id == "" || dt == nil {
		return
	}
	dt.clearIdleProbe(id)
	dt.remove(id)
}

// cancelSelfInitiatedDrainAckAtMinFloor cancels a SELF-INITIATED drain-ack when
// honoring it would strand the template's min_active_sessions floor empty, and
// reports whether it did. It is the floor-aware twin of the assigned-work cancel
// (cancelSessionDrainForAssignedWorkInfo) at the same two drain-ack sites.
//
// THE LOOP IT CURES (sc-j27j0d, measured live on dip/refinery.refinery
// 2026-08-21 17:44-18:06Z, 8 sessions in 29 minutes at a 75-170s period):
// min_active_sessions=1 guarantees a session unconditionally; the seat boots,
// its selector correctly finds zero ready work, and the pool-worker protocol
// makes it run `gc runtime drain-ack`. The reconciler honored the ack, stopped
// the process and closed the session; the pool was then below its floor, so
// min_fill booted a fresh session that repeated the cycle for as long as the
// ready queue stayed empty. Two contracts, neither yielding. Deleting the floor
// is NOT the cure — the floor is what cured the orphan-flap (dip-ep6me2).
//
// The cure keeps the floor session WARM: cancel the ack, let it idle under
// idle_timeout (where isMinFloorExemptIdleSession already exempts exactly this
// session), and let the next wake deliver work to the live seat instead of
// destroying and cold-recreating one every couple of minutes.
//
// SELF-INITIATED IS THE WHOLE GATE, and it is what keeps this from swallowing
// drains that must be honored. Every precondition fails CLOSED — on any doubt
// the function returns false and the caller stops the session exactly as before:
//
//   - only an ack whose GC_DRAIN_ACK_SOURCE is exactly "agent" qualifies. A
//     RECONCILER-OWNED ack (orphaned, no-wake-reason, config-drift) was minted
//     from the desired-state view rather than chosen by the agent, and its own
//     cancel/stop rules live at the call sites. Reading the SOURCE rather than
//     reconcilerDrainAckMatchesSessionInfo is deliberate: that helper also
//     matches the generation, so a reconciler ack gone STALE would come back
//     "not reconciler-owned" and slip through this gate. An unreadable or
//     absent source is refused for the same reason.
//   - an OUTSTANDING DRAIN REQUEST is refused, whether it is visible as GC_DRAIN
//     on the runtime (an operator `gc agents drain`, a config-drift drain) or as
//     a live drainTracker entry. Somebody asked this session to stop; the floor
//     is not a veto over that order. An UNREADABLE GC_DRAIN is refused too.
//   - a session that is not a deterministic floor member is refused, so elastic
//     sessions above the floor retire on their own ack as they always have.
//
// The clear is the last act and its failure is refused as well: leaving the ack
// set while returning true would park the session and re-enter this branch every
// tick, so a failed clear falls through to the ordinary stop.
func cancelSelfInitiatedDrainAckAtMinFloor(
	infoByID map[string]sessionpkg.Info,
	cfg *config.City,
	dops drainOps,
	sp runtime.Provider,
	dt *drainTracker,
	template, name, id string,
	stderr io.Writer,
) bool {
	if dops == nil || cfg == nil || sp == nil || name == "" || id == "" {
		return false
	}
	if _, ok := infoByID[id]; !ok {
		return false
	}
	// Agent-sourced acks only; anything else keeps its existing semantics.
	source, sourceErr := sp.GetMeta(name, reconcilerDrainAckSourceKey)
	if sourceErr != nil || strings.TrimSpace(source) != drainAckSourceAgentValue {
		return false
	}
	// An outstanding drain request outranks the floor — and an unreadable one
	// is treated as outstanding.
	draining, drainErr := dops.isDraining(name)
	if drainErr != nil || draining {
		return false
	}
	if dt != nil && dt.get(id) != nil {
		return false
	}
	if !isMinFloorProtectedDrainAckSession(infoByID, cfg, template, id) {
		return false
	}
	if err := dops.clearDrain(name); err != nil {
		if !runtime.OnlyMetadataNotMirrored(err) {
			fmt.Fprintf(stderr, "session reconciler: clearing min-floor drain-ack for '%s': %v\n", name, err) //nolint:errcheck
			return false
		}
		// The ack is cleared; only the runtime's view of it lags.
		fmt.Fprintf(stderr, "session reconciler: clearing min-floor drain-ack for '%s': warning: %v\n", name, err) //nolint:errcheck
	}
	telemetry.RecordDrainTransition(context.Background(), name, "min-floor", "cancel")
	return true
}

func assignedWorkDrainCancelReason(session beads.Bead, sp runtime.Provider, dt *drainTracker, name string) string {
	if dt != nil {
		if ds := dt.get(session.ID); ds != nil && assignedWorkDrainReasonCancelable(ds.reason) {
			return ds.reason
		}
	}
	if reason, ok := reconcilerDrainAckMatchesSession(session, sp, name); ok && assignedWorkDrainReasonCancelable(reason) {
		return reason
	}
	return "orphaned"
}

// assignedWorkDrainCancelReasonInfo is the session.Info sibling of
// assignedWorkDrainCancelReason for the reconciler forward pass. It reads the
// session id off Info (dt keying) and the generation via
// reconcilerDrainAckMatchesSessionInfo; the drain tracker and provider are shared
// verbatim, so it is byte-identical to the raw form.
func assignedWorkDrainCancelReasonInfo(info sessionpkg.Info, sp runtime.Provider, dt *drainTracker, name string) string {
	if dt != nil {
		if ds := dt.get(info.ID); ds != nil && assignedWorkDrainReasonCancelable(ds.reason) {
			return ds.reason
		}
	}
	if reason, ok := reconcilerDrainAckMatchesSessionInfo(info, sp, name); ok && assignedWorkDrainReasonCancelable(reason) {
		return reason
	}
	return "orphaned"
}

// resetPendingCommittedAtInfo reads the raw continuation_reset_pending and
// reset_committed_at markers (Info.ContinuationResetPending / Info.ResetCommittedAt)
// with trim + RFC3339 parse rules.
func resetPendingCommittedAtInfo(info sessionpkg.Info) (string, time.Time, bool) {
	if strings.TrimSpace(info.ContinuationResetPending) != "true" {
		return "", time.Time{}, false
	}
	raw := strings.TrimSpace(info.ResetCommittedAt)
	if raw == "" {
		return "", time.Time{}, false
	}
	committedAt, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return "", time.Time{}, false
	}
	return raw, committedAt, true
}

func recordResetStallIfDue(
	cityPath string,
	store beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	info sessionpkg.Info,
	template string,
	name string,
	running bool,
	alive bool,
	startupTimeout time.Duration,
	now time.Time,
	dt *drainTracker,
	rec events.Recorder,
	stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
) {
	resetCommittedAt, committedAt, pending := resetPendingCommittedAtInfo(info)
	if !pending {
		if dt != nil {
			dt.clearResetStall(info.ID)
		}
		return
	}
	if alive || startupTimeout <= 0 {
		return
	}
	elapsed := now.Sub(committedAt)
	if elapsed <= startupTimeout {
		return
	}
	// The dedup mark gates the DIAGNOSTIC and the event, not the eviction:
	// a transient kill failure must not disarm the fix for the rest of the
	// episode (the mark only clears when continuation_reset_pending clears,
	// which a wedged session never does).
	first := dt == nil || dt.markResetStall(info.ID)

	if stderr == nil {
		stderr = io.Discard
	}

	// The occupying tmux runtime is stale: continuation reset has been
	// pending longer than the startup timeout, and the runtime the
	// reconciler is waiting on for the reset never came back alive. When the
	// tmux session is still running underneath (the classic wedge in #5355:
	// the old runtime exited cleanly but its tmux session survived), waiting
	// forever leaves the session parked in reset-pending under the OLD
	// config indefinitely. Evict it so the normal spawn path on a later tick
	// recreates the session under the current config. Attempted on every
	// overdue tick while a stale runtime is still running — once the kill
	// lands, `running` goes false and this stops attempting. Gated on
	// running: if the tmux session is already gone too, there is nothing to
	// evict, and the reconciler's other paths handle a fully-dead bead.
	// Best-effort: a session that disappears between the observation above
	// and this kill (IsSessionGone) is the expected steady state, not a
	// failure.
	if running && sp != nil {
		// Decided again under the lease: the same reset is still pending.
		// A row that moved on is no longer stalled; nothing to evict.
		evict := sessionpkg.Decide(info, sessionpkg.FactsLegacyResetEvict)
		if err := (legacyAct{cityPath: cityPath, store: store, sp: sp, cfg: cfg}).Stop(evict); err != nil && !runtime.IsSessionGone(err) && !errors.Is(err, sessionpkg.ErrKillPremiseMoved) {
			fmt.Fprintf(stderr, "session reconciler: evicting stale reset-pending runtime %s: %v\n", name, err) //nolint:errcheck
		}
	}

	if !first {
		return
	}

	elapsedSeconds := int(elapsed / time.Second)
	msg := fmt.Sprintf(
		"session reconciler: reset stalled for %s: elapsed_s=%d reset_committed_at=%s bead_id=%s",
		name, elapsedSeconds, resetCommittedAt, info.ID,
	)
	fmt.Fprintln(stderr, msg) //nolint:errcheck

	if rec != nil {
		rec.Record(events.Event{
			Type:      events.SessionResetStalled,
			Actor:     "gc",
			Subject:   name,
			Message:   msg,
			SessionID: info.ID,
			Payload:   events.SessionResetStalledPayloadJSON(name, template, resetCommittedAt, elapsedSeconds),
		})
	}
	if trace != nil {
		trace.RecordDecision(
			TraceSiteReconcilerResetStalled,
			TraceReasonResetStalled,
			TraceOutcomeFailed,
			template,
			name,
			map[string]any{
				"bead_id":            info.ID,
				"elapsed_s":          elapsedSeconds,
				"reset_committed_at": resetCommittedAt,
				"startup_timeout_s":  int(startupTimeout / time.Second),
			},
		)
	}
}

func drainAckAsyncStopKey(sessionID, name string) string {
	if id := strings.TrimSpace(sessionID); id != "" {
		return "id:" + id
	}
	return "name:" + strings.TrimSpace(name)
}

// drainAckAsyncStopPokeController is a mutable test seam over enqueueController
// for the async drain-ack stop path (see queueDrainAckAsyncStop).
var drainAckAsyncStopPokeController = enqueueController

// drainAckStopConfirmDeadTimeout/Poll bound the post-kill confirm-dead loop in
// queueDrainAckAsyncStop. Package vars so tests can shrink them.
var (
	drainAckStopConfirmDeadTimeout = 6 * time.Second
	drainAckStopConfirmDeadPoll    = 250 * time.Millisecond
)

// queueDrainAckAsyncStop stops d's stop-pending runtime off-tick. d is the
// decision the stop executes against (sessionpkg.FactsLegacyDrainStop): the
// row with its stop-pending mark, on the basis the mark landed on.
func queueDrainAckAsyncStop(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, d sessionpkg.Decided, name string, processNames []string, tracker *asyncStartTracker, dt *drainTracker, stderr io.Writer) {
	sessionID, expectedToken := d.Info().ID, d.Info().InstanceToken
	name = strings.TrimSpace(name)
	if name == "" || sp == nil {
		return
	}
	if stderr == nil {
		stderr = io.Discard
	}
	key := drainAckAsyncStopKey(sessionID, name)
	done, tracking := tracker.startDrainAckStop(key)
	if !tracking {
		return
	}
	// Bind the poke seam on the caller's goroutine, at queue time. The async
	// goroutine below may outlive its reconcile invocation (see the poke
	// comment), and re-reading the mutable package-global seam from a detached
	// goroutine races with tests that swap it — and lets a goroutine queued by
	// one test poke a later test's swapped-in counter. Capturing the value here
	// confines each goroutine to the seam that was live when its stop was queued.
	poke := drainAckAsyncStopPokeController
	// Same treatment, same reason, for the confirm-dead bounds: they are mutable
	// package-global test seams read inside the detached goroutine, so a test that
	// restores them while a queued stop is still looping is a data race, and a
	// goroutine outliving its test would otherwise adopt the next test's bounds.
	confirmTimeout, confirmPoll := drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll
	go func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(stderr, "session reconciler: async drain-ack stop %s panicked: %v\n%s", name, r, debug.Stack()) //nolint:errcheck
			}
			done()
		}()
		// Token fence (mirrors verifiedStop): this kill targets the session by
		// NAME and may fire long after it was queued. If the name was reused by
		// a re-woken replacement in the meantime, its GC_INSTANCE_TOKEN differs
		// from the one we intended to stop; killing it would take out a live,
		// working session. Skip on a definite mismatch, and skip this attempt
		// when the token cannot be read; the next tick re-queues. An empty
		// expected token, or a live token confirmed unset, falls through to the
		// kill, matching verifiedStop's conservative posture.
		if expectedToken != "" {
			switch verdict, err := readRuntimeInstanceToken(sp, name, expectedToken); verdict {
			case runtimeTokenMismatch:
				fmt.Fprintf(stderr, "session reconciler: async drain-ack stop %s skipped: instance token mismatch (session was replaced)\n", name) //nolint:errcheck
				return
			case runtimeTokenUnverifiable:
				// Re-queued every tick while it lasts: log the transition only.
				logStandingCondition(dt, stderr, sessionID, "token_unverifiable.async_stop", fmt.Sprintf(
					"session reconciler: async drain-ack stop %s skipped: instance token unverifiable (token_unverifiable): %v", name, err), time.Now())
				return
			}
		}
		// The kill and its confirm-dead re-kills run under one runtime lease,
		// released before the poke. A busy lease defers: the stop-pending row
		// re-queues its stop next tick.
		by, release, err := controllerStopLease(store, cityPath, name, sessionID, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "session reconciler: async drain-ack stop %s deferred: %v\n", name, err) //nolint:errcheck
			return
		}
		defer release()
		// Decide again under the lease, on a fresh read: the row may have left
		// d since this stop was queued (a new incarnation, a close, an
		// operator's intent or request). A live restart in place writes
		// nothing this read sees; only the kill's exact-object fence tells
		// that one apart. Every kill below re-checks.
		ctx := sessionpkg.WithKillDecided(context.Background(), d)
		if holds, _ := sessionFrontDoor(store).Holds(d); !holds {
			fmt.Fprintf(stderr, "session reconciler: async drain-ack stop %s skipped: the row moved since its stop was decided\n", name) //nolint:errcheck
			return
		}
		if err := controllerKillRowCtx(ctx, by, cityPath, store, sp, cfg, sessionID); err != nil && !runtime.IsSessionGone(err) {
			fmt.Fprintf(stderr, "session reconciler: async drain-ack stop %s: %v\n", name, err) //nolint:errcheck
			return
		}
		// The kill above is best-effort and does not verify the agent actually
		// exited: a claude that ignores SIGHUP, reparents, or races the kill
		// grace period can survive it. Re-observe liveness and re-issue the kill
		// until the runtime is confirmed dead or a bounded deadline passes — a
		// survivor here would otherwise keep occupying the pool slot forever
		// (the reassigned next step stays runtime-missing). The expected token is
		// threaded through so each re-kill stays fenced against a re-woken
		// same-name replacement. Mirrors #4089's confirm-dead contract.
		confirmDrainAckRuntimeDead(ctx, by, cityPath, store, sp, cfg, sessionID, name, expectedToken, processNames, stderr, confirmTimeout, confirmPoll)
		release()
		// The runtime session is now confirmed dead (or the confirm-dead
		// deadline passed and we proceed best-effort), but its pool session
		// bead stays open (occupying the pool slot) until
		// finalizeDrainAckStopPendingSessions closes it on a subsequent tick.
		// Poke the controller so finalize + pool respawn runs on the next
		// event-driven tick instead of waiting up to a full patrol interval
		// (ga-ryhnhd). Mirrors the drain-ack CLI poke.
		// Poke is best-effort: a failure is not logged because the goroutine may
		// outlive its reconcile invocation and write to stderr concurrently with
		// the caller's subsequent writes on the same writer (data race on
		// non-goroutine-safe buffers). The controller reconciles on the next
		// patrol tick regardless.
		_ = poke(cityPath, reconcilekey.SessionRef(sessionID, name))
	}()
}

// confirmDrainAckRuntimeDead re-observes a killed runtime and re-issues the
// kill until liveness is false or the deadline passes. The async drain-ack
// stop's kill is best-effort and does not verify the agent exited; a survivor
// keeps the pool slot occupied so the reassigned next step stays
// runtime-missing. Each re-kill is token-fenced against expectedToken (mirrors
// verifiedStop and the first-kill fence): session names are reused across
// incarnations, so once the original target dies a re-woken same-name
// replacement must not be killed. Returns true if confirmed dead — including
// when a definite token mismatch shows the name now belongs to a replacement —
// and false if it outlived the deadline, or if its token could not be read
// (caller proceeds best-effort). Mirrors #4089's confirm-dead contract.
//
// timeout/poll are passed in rather than read from the package globals so a
// detached caller can bind them on its own goroutine at queue time; see
// queueDrainAckAsyncStop. Synchronous callers pass the globals directly.
func confirmDrainAckRuntimeDead(ctx context.Context, by sessionpkg.Actor, cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, sessionID, name, expectedToken string, processNames []string, stderr io.Writer, timeout, poll time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		running, alive, livenessErr := observeRuntimeProviderLiveness(sp, name, processNames)
		if livenessErr != nil {
			fmt.Fprintf(stderr, "session reconciler: async drain-ack stop %s: deferring confirm-dead because liveness observation failed: %v\n", name, livenessErr) //nolint:errcheck
			return false
		}
		if !running && !alive {
			return true
		}
		if !time.Now().Before(deadline) {
			fmt.Fprintf(stderr, "session reconciler: async drain-ack stop %s: runtime still alive after confirm-dead deadline; slot may stay occupied\n", name) //nolint:errcheck
			return false
		}
		// Token fence before every re-kill (mirrors the first-kill fence above
		// and verifiedStop): the re-kill targets the session by NAME, and a
		// survivor that finally exits can be replaced by a freshly re-woken
		// same-name session carrying a different GC_INSTANCE_TOKEN before this
		// loop next observes it. A definite live-token mismatch means our
		// intended target is already gone and the name now belongs to a live
		// replacement — treat the original as confirmed dead and stop rather than
		// killing the replacement. A token that cannot be read is not
		// confirmation of anything: report not-confirmed and do not re-kill. It
		// returns at once rather than polling out the confirm window, like the
		// liveness-error return above: the window bounds re-kills of a
		// survivor, and with the token unreadable no re-kill is allowed, so
		// waiting would only hold the async-stop slot while re-reading a failing
		// store. Not-confirmed is the answer the deadline gives too, and the
		// stop-pending row re-queues its stop next tick. An empty expected
		// token, or a live token confirmed unset, falls through to the re-kill,
		// matching verifiedStop.
		if expectedToken != "" {
			switch verdict, err := readRuntimeInstanceToken(sp, name, expectedToken); verdict {
			case runtimeTokenMismatch:
				fmt.Fprintf(stderr, "session reconciler: async drain-ack stop %s confirm-dead skipped re-kill: instance token mismatch (session was replaced)\n", name) //nolint:errcheck
				return true
			case runtimeTokenUnverifiable:
				fmt.Fprintf(stderr, "session reconciler: async drain-ack stop %s confirm-dead skipped re-kill: instance token unverifiable (token_unverifiable): %v\n", name, err) //nolint:errcheck
				return false
			}
		}
		if err := controllerKillRowCtx(ctx, by, cityPath, store, sp, cfg, sessionID); err != nil && !runtime.IsSessionGone(err) {
			fmt.Fprintf(stderr, "session reconciler: async drain-ack stop %s re-kill: %v\n", name, err) //nolint:errcheck
		}
		time.Sleep(poll)
	}
}

func recordDrainAckAssignedWorkEvent(
	sw *SeatWork,
	info sessionpkg.Info,
	subject string,
	template string,
	name string,
	now time.Time,
	rec events.Recorder,
	stderr io.Writer,
) {
	if rec == nil {
		return
	}
	strandedBead, found, beadLookupErr := drainAckClaimableAnomalyBead(sw, info, now)
	if beadLookupErr != nil {
		fmt.Fprintf(stderr, "session reconciler: classifying drain-acked work for %s: %v\n", name, beadLookupErr) //nolint:errcheck
	}
	if !found {
		return
	}
	rec.Record(events.Event{
		Type:      events.SessionDrainAckedWithAssignedWork,
		Actor:     "gc",
		Subject:   subject,
		Message:   "session drain-acked while still assigned to work bead",
		SessionID: info.ID,
		Payload: api.SessionDrainAckedWithAssignedWorkPayloadJSON(
			info.ID,
			strandedBead.ID,
			template,
			strandedBead.Status,
			"drain_acked_with_assigned_work",
		),
	})
}

// drainAckClaimableAnomalyBead returns the work bead that makes a drain-acked
// session a drain-with-assigned-work anomaly worth alarming on, plus whether one
// was found.
//
// SessionDrainAckedWithAssignedWork must never be silenced for a genuine strand:
// a false negative (a stranded row nobody is working, kept quiet) is strictly
// worse than the residual false-positive noise. So this classifier suppresses
// ONLY provably-non-claimable work — cases where no worker for this seat could
// have claimed the row, so draining past it was correct pull:
//
//   - An OPEN bead that is deferred or blocked on a genuinely unmet dependency.
//     No worker can claim a deferred/blocked row, so a seat that drained past it
//     drained correctly. The open/claimable arm
//     (firstOpenClaimableAssignedWorkBeadForReachableStore) walks the seat's
//     OpenAssignedTo rows (status=open) and suppresses a row ONLY when it is
//     provably non-claimable: deferred (a fresh bead-local defer_until, or bd's
//     deferred status), or blocked confirmed against LIVE deps — never on bd's
//     denormalized is_blocked projection, which can read stale-true and would
//     otherwise silence a strand whose deps are actually met, and which
//     production reads do not carry at all.
//     It does NOT borrow the beads.Ready projection, whose
//     type/label exclusions (step, molecule, gate, gc:order-tracking, …) encode
//     "not pull-claimable", not "not stranded" — so an OPEN step or other
//     excluded-type row assigned straight to a seat at dispatch still FIRES,
//     which is the exact strand #2293 is about.
//   - A bead assigned to no identifier this seat carries (assignee-empty relative
//     to the seat): the finders query by the seat's own identifiers, so an
//     unassigned or foreign row is never returned.
//   - The seat's own mol-do-work "drain" step (isSessionOwnDrainStepBead),
//     excluded for parity with the close gate.
//
// An IN_PROGRESS bead assigned to one of the seat's identifiers fires
// unconditionally on sibling liveness — the arm applies the same two structural
// exclusions listed above (session beads, the seat's own drain step) and then
// probes NOTHING else, so no liveness or dependency signal can suppress it. It is
// probed FIRST so a graph/deps read error in the open arm can never silence it,
// and so the payload names the most-urgent candidate. That second preference is
// deliberately STRONGER than origin/main's: base ran one combined probe per
// reachable leg that tried in_progress before open WITHIN that leg, so leg order
// won across legs and an open row in an earlier leg outranked an in_progress row
// in a later one. These two walks each sweep EVERY leg, so in_progress now wins
// ACROSS legs too. The alarm decision is identical either way; only which bead id
// the payload names can differ, and only in multi-store cities.
//
// Distinguishing a genuine cap-hit strand (gastownhall/gascity#2293) from a benign
// live-sibling claim cannot be done safely at finalize: every liveness signal
// available here (tmux Running without Alive on a zombie pane, a stale 30s liveness
// cache with no error channel, name-only keying that borrows a duplicate-named
// seat's liveness, cross-tick memoization) has a hole that would silence a real
// strand. Rather than risk that false negative, the in_progress arm accepts the
// residual benign-live-sibling noise and fires unconditionally. It fails CLOSED:
// when neither arm finds a bead any arm's read error is surfaced (to be logged,
// never counted), so a flaky store never manufactures the alarm this classifier
// exists to keep honest.
func drainAckClaimableAnomalyBead(
	sw *SeatWork,
	info sessionpkg.Info,
	now time.Time,
) (beads.Bead, bool, error) {
	inProgressBead, inProgressFound, inProgressErr := firstInProgressAssignedWorkBeadForReachableStore(sw, info)
	if inProgressFound {
		return inProgressBead, true, inProgressErr
	}
	openBead, openFound, openErr := firstOpenClaimableAssignedWorkBeadForReachableStore(sw, info, now)
	if openFound {
		// Carry the in_progress arm's error out with the found bead rather than
		// dropping it: a partial scan of the MOST-URGENT arm must still reach the
		// log. recordDrainAckAssignedWorkEvent logs any non-nil error and then
		// independently checks found, so error-plus-found needs no special casing
		// and the event still fires.
		return openBead, true, errors.Join(inProgressErr, openErr)
	}
	// Neither arm found a bead. Surface any arm's read error (errors.Join elides
	// nils, so a clean pass returns nil) so the caller logs it — swallowing a
	// single-arm error with the other arm cleanly empty is a diagnostics blind
	// spot vs origin/main, which logged every finder error. This cannot manufacture
	// the alarm: recordDrainAckAssignedWorkEvent only logs the error and fires
	// solely on found=true, so a flaky store still fails closed.
	return beads.Bead{}, false, errors.Join(inProgressErr, openErr)
}

// drainAckFinalizeResult captures the Info-snapshot effect of a
// finalizeDrainAckStoppedSession call so the reconciler can refresh its typed
// infoByID snapshot from the write it just performed (front-door migration Step
// 6d write-returns-Info) instead of re-projecting the raw working bead. The zero
// value is a no-op — the call mutated nothing (async/early-return/persist-error)
// so applyTo returns the snapshot Info unchanged.
type drainAckFinalizeResult struct {
	// batch is the metadata patch for the Path-A close (ClosePatch), whose persist
	// happens inside closeSeat (a helper); the
	// caller folds it onto the snapshot via ApplyPatch. nil when the call took no
	// close/metadata path.
	batch sessionpkg.MetadataPatch
	// closed reports that the call closed the bead in memory
	// (session.Status = "closed"); the snapshot must fold that status close via
	// MarkClosed, which no metadata patch can carry (Info.Closed derives from
	// Status, not metadata).
	closed bool
	// folded carries the coherent post-write Info for the non-close drain-ack path:
	// finalizeDrainAckStoppedSession persists the drain-ack batch through
	// ApplyPatchInfo and folds it onto the pre-call snapshot in one step
	// (write-returns-Info, Step 6d), so the caller assigns this Info directly
	// instead of re-folding a returned batch. nil on the close/witness/no-op paths.
	folded *sessionpkg.Info
	// witnessInfo carries a full reprojection for the NDI witness close, where the
	// call adopts the store's authoritative metadata wholesale
	// (session.Metadata = latest.Metadata) rather than applying a known patch, so
	// the post-Info cannot be folded from batch and is reprojected instead.
	witnessInfo *sessionpkg.Info
}

// applyTo folds the finalize result onto the coherent pre-call snapshot Info,
// byte-identically to re-projecting the mutated bead (the raw refreshSessionInfo
// path): the witness reprojection wins outright; the non-close folded Info
// (already ApplyPatchInfo-folded inside the call) wins next; otherwise the Path-A
// ClosePatch folds via ApplyPatch and its in-memory close folds via MarkClosed.
// The caller must pass the session's coherent snapshot entry — infoByID[id] equal
// to the pre-call Info projection of *session — which holds at every finalize
// call site (top-of-loop / post-heal / post-zombie refresh, no un-refreshed
// *session mutation reaches the call).
func (r drainAckFinalizeResult) applyTo(info sessionpkg.Info) sessionpkg.Info {
	if r.witnessInfo != nil {
		return *r.witnessInfo
	}
	if r.folded != nil {
		return *r.folded
	}
	if r.batch != nil {
		info = info.ApplyPatch(r.batch)
	}
	if r.closed {
		info = info.MarkClosed()
	}
	return info
}

func finalizeDrainAckStoppedSession(
	cityPath string,
	cfg *config.City,
	store beads.Store,
	sw *SeatWork,
	info sessionpkg.Info,
	template string,
	closeIfUnassigned bool,
	dops drainOps,
	dt *drainTracker,
	clk clock.Clock,
	rec events.Recorder,
	stderr io.Writer,
) drainAckFinalizeResult {
	if store == nil || info.ID == "" {
		return drainAckFinalizeResult{}
	}
	// Every decision read comes off the typed Info; the whole-bead raw-by-design
	// helpers (sessionHasOpenAssignedWorkForReachableStore,
	// closeSeat, recordDrainAckAssignedWorkEvent)
	// take Info too, and the one genuine post-mutation re-read is the front-door
	// Get NDI witness below. Callers pass the coherent infoByID[id].
	name := strings.TrimSpace(info.SessionNameMetadata)
	if template == "" {
		template = normalizedSessionTemplateInfo(info, cfg)
	}
	if template == "" {
		template = info.Template
	}
	recordStopped := func(performedStop bool) {
		// gc.agent.stops.total counts the stop action, so only the observer
		// that actually performs the stop transition records it. Under NDI
		// multiple observers process the same drain-ack; the witness branch
		// (the bead was already closed by another observer) still re-emits the
		// SessionStopped event for parity with existing event semantics (events
		// dedupe downstream by session id) but must not inflate the monotonic
		// action counter.
		if performedStop {
			telemetry.RecordAgentStop(context.Background(), name, sessionAgentMetricIdentityInfo(info, cfg), "drain-ack", nil)
		}
		if rec == nil {
			return
		}
		rec.Record(events.Event{
			Type:      events.SessionStopped,
			Actor:     "gc",
			Subject:   template,
			Message:   "drain acknowledged by agent",
			SessionID: info.ID,
			Payload:   api.SessionLifecyclePayloadJSON(info.ID, template, "drain acknowledged"),
		})
	}
	hasAssignedWork, assignedErr := sessionHasOpenAssignedWorkForReachableStoreForCloseGate(sw, info)
	if assignedErr != nil {
		fmt.Fprintf(stderr, "session reconciler: checking assigned work for drain-acked %s: %v\n", name, assignedErr) //nolint:errcheck
		hasAssignedWork = true
	}
	evidence := sw // the read the assigned-work event names its bead from
	// A row an operator holds keeps its seat: never closed as drained.
	facts := finalizeFacts{
		Now: clk.Now().UTC(), CloseIfUnassigned: closeIfUnassigned, HasWork: hasAssignedWork,
		OperatorHeld: sessionpkg.DispositionOfInfo(info).KeepsSlot(),
		FreshWake:    info.WakeMode == "fresh", RestartRequested: info.RestartRequested == "true",
	}
	choice := finalizePatch(facts)
	if choice.CloseSeat {
		if closeSeat(store, sw, info, closeWhy{reason: "drained", gate: closeGated, keep: notOwnDrainStep}, clk.Now().UTC(), stderr) {
			closePatch := sessionpkg.ClosePatch(clk.Now().UTC(), "drained")
			if dops != nil {
				_ = dops.clearDrain(name)
			}
			if dt != nil {
				dt.clearIdleProbe(info.ID)
				dt.remove(info.ID)
			}
			recordStopped(true)
			// Pool worktrees are transient by design — reclaim disk when the
			// session bead is retired, same as the stranded-repair and
			// pool-freeable close paths below. Only unnamed pool seats: a named
			// or non-pool session's worker_dir is a persistent agent home the
			// git safety gates alone would not keep. Skipped under safety gates
			// (uncommitted, unpushed) and overridable via
			// cfg.Daemon.AutoPruneWorkerDir (gascity#8093).
			if isPoolManagedSessionInfo(info) && !isNamedSessionInfo(info) {
				pruneAgentHomeWorktreeIfSafeInfo(info, cityPath, cfg, stderr)
			}
			// write-returns-Info (Step 6d): the caller's snapshot fold is ApplyPatch(the
			// ClosePatch) + MarkClosed (closed:true). The raw session.Status="closed"
			// mirror is deleted — the caller's MarkClosed fold is the sole same-tick
			// close reader now, and the telemetry close-path test re-pins on it.
			return drainAckFinalizeResult{batch: closePatch, closed: true}
		}
		if witnessInfo, err := sessionFrontDoor(store).Get(info.ID); err == nil && witnessInfo.Closed {
			// NDI witness close: another observer already closed the bead. The
			// session-front-door Get returns the authoritative closed Info directly —
			// the one documented status-close Store.Get refresh (a metadata patch
			// cannot express a status close, so no local fold reproduces it). It is a
			// rare non-fast-path branch, so it does not affect the tick Get budget.
			// The witness Info (already Closed) is the caller's snapshot fold; the raw
			// session.Status="closed" mirror is deleted. Behaviorally equivalent to the
			// old raw store.Get + reproject on well-formed session beads, with two
			// intentional front-door deltas: Get applies the IsSessionBeadOrRepairable
			// class gate (a corrupt non-session bead admitted only by a stale session
			// label now errs → falls through to the assigned-work close gate instead of
			// witnessing) and projects the fully-latest bead fields — both confined to
			// corrupt-class / concurrent-mutation edges.
			if dops != nil {
				_ = dops.clearDrain(name)
			}
			if dt != nil {
				dt.clearIdleProbe(info.ID)
				dt.remove(info.ID)
			}
			recordStopped(false)
			return drainAckFinalizeResult{witnessInfo: &witnessInfo}
		}
		// The close refused, maybe over work assigned since sw's read: ask the
		// seat's legs now, not the snapshot that let the close try.
		evidence = sw.fresh(releaseScope(info, sw.Legs().cfg))
		assignedAfterCloseGate, closeGateAssignedErr := sessionHasOpenAssignedWorkForReachableStoreForCloseGate(evidence, info)
		if closeGateAssignedErr != nil {
			fmt.Fprintf(stderr, "session reconciler: checking assigned work after failed drain-ack close gate for %s: %v\n", name, closeGateAssignedErr) //nolint:errcheck
			assignedAfterCloseGate = true
		}
		if assignedAfterCloseGate {
			hasAssignedWork = true
			facts.HasWork = true
			choice = finalizePatch(facts)
		}
	}
	// finalizePatch clears restart_requested: a drain-ack that completes a
	// restart-request cycle (gc session reset → agent drain-ack) must
	// consume it, or a later cache-reconcile re-emission resurrects it as a
	// phantom second restart that rotates session_key (#2574).
	batch := choice.Patch
	// Decided from the tick's snapshot, so written on a fresh read. A drain
	// that keeps assigned work completes as a sleep: the disposition's Sleep
	// cell (ApplySleep). A bare drain-ack is no disposition move, so an idle
	// stop's intent stays for the next pass's idle sleep
	// (recoverPendingIdleSleepInfo): ApplyLifecycle.
	write := sessionFrontDoor(store).ApplyLifecycle
	if choice.AsSleep {
		write = sessionFrontDoor(store).ApplySleep
	}
	written, err := write(info.ID, batch)
	if err == nil && written == nil {
		err = errors.New("row closed")
	}
	foldedInfo := info.ApplyPatch(written)
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: finalizing drain-ack stopped %s: %v\n", name, err) //nolint:errcheck
		// Store write failed, so nothing changed — the snapshot must stay unchanged
		// (zero result → applyTo no-op).
		return drainAckFinalizeResult{}
	}
	// The raw metadata mirror loop is dropped (Step 5b): ApplyPatchInfo persisted
	// the drain-ack batch and folded it onto the caller's coherent Info in one step
	// (write-returns-Info, Step 6d), and no later this-tick reader consumes the raw
	// bead metadata for these keys (a drain-acked session `continue`s before the
	// wakeTargets/startCandidates append; recordStopped/recordDrainAckAssignedWorkEvent
	// below read identity + store-query results, not the drain-ack batch keys).
	if dops != nil {
		_ = dops.clearDrain(name)
	}
	if dt != nil {
		dt.clearIdleProbe(info.ID)
		dt.remove(info.ID)
	}
	recordStopped(true)
	if hasAssignedWork {
		recordDrainAckAssignedWorkEvent(evidence, info, template, template, name, clk.Now().UTC(), rec, stderr)
	}
	// Non-close drain-ack: the snapshot fold is the ApplyPatchInfo result above.
	return drainAckFinalizeResult{folded: &foldedInfo}
}

func reconcileDrainAckStopPending(
	cityPath string,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	sw *SeatWork,
	info sessionpkg.Info,
	tp TemplateParams,
	desired bool,
	dops drainOps,
	dt *drainTracker,
	asyncStopTracker *asyncStartTracker,
	clk clock.Clock,
	rec events.Recorder,
	stderr io.Writer,
) (bool, drainAckFinalizeResult) {
	if info.ID == "" || !isDrainAckStopPendingInfo(info) {
		return false, drainAckFinalizeResult{}
	}
	name := strings.TrimSpace(info.SessionNameMetadata)
	if v2SignaledStopHeldForAttach(store, sp, info, name, stderr) {
		return true, drainAckFinalizeResult{}
	}
	obs, err := workerObserveSessionTargetWithRuntimeHintsWithConfig(cityPath, store, sp, cfg, info.ID, tp.Hints.ProcessNames)
	if err != nil || obs.Running || obs.Alive {
		// Async-stop: queueDrainAckAsyncStop takes the session ID and mutates only
		// the async tracker, so the snapshot stays coherent — a zero result (applyTo
		// no-op) matches the unmutated session. The token fence reads the typed
		// instance_token off the Info snapshot (mirrors verifiedStop).
		queueDrainAckAsyncStop(cityPath, store, sp, cfg, sessionpkg.Decide(info, sessionpkg.FactsLegacyDrainStop), name, tp.Hints.ProcessNames, asyncStopTracker, dt, stderr)
		return true, drainAckFinalizeResult{}
	}
	return true, finalizeDrainAckStoppedSession(
		cityPath, cfg, store, sw, info, tp.TemplateName,
		!desired || isPoolManagedSessionInfo(info),
		dops, dt, clk, rec, stderr,
	)
}

// v2SignaledStopHeldForAttach reports, and logs, a stop-pending row that v2
// signaled whose runtime a client is attached to (CONTRACT v5.10v). v2's
// signal writes legacy's stop-pending projection, which legacy reads as an
// agent's ack and stops on a token check alone; v2's stop verb holds while
// a client is attached (L3). After a rollback to legacy (C9 rung 1) such a
// row must not be stopped under the client. The row is v2's when it carries
// the controller half of a stop request at its generation and no ack half
// (v2SignaledUnacked): an agent's or an operator's ack keeps legacy's
// behavior. Presence and attachment both come from the fresh, error-aware
// attach probe, never IsRunning (tmux's can read a stale cache and report a
// present, attached session absent; #7858 review): a session not found is
// gone, and so is one whose probe is unavailable with its server confirmed
// dead (no tmux server left; mc-7i9i7), so a dead runtime still finalizes;
// an attached client holds, and any other probe error holds, as v2's L3
// does. A row the store cannot read keeps legacy's behavior.
func v2SignaledStopHeldForAttach(store beads.Store, sp runtime.Provider, info sessionpkg.Info, name string, stderr io.Writer) bool {
	if store == nil || sp == nil || name == "" {
		return false
	}
	b, err := store.Get(info.ID)
	if err != nil || !v2SignaledUnacked(b.Metadata) {
		return false
	}
	attached, err := runtime.IsAttachedWithError(sp, name)
	switch {
	case errors.Is(err, runtime.ErrSessionNotFound):
		return false // gone
	case errors.Is(err, runtime.ErrRuntimeUnavailable) && serverConfirmedDead(sp, name):
		return false // no server left to run it: gone
	case err == nil && !attached:
		return false
	}
	fmt.Fprintf(stderr, "session reconciler: holding the v2-signaled stop of %s: a client is attached\n", name) //nolint:errcheck // best-effort stderr
	return true
}

// serverConfirmedDead reports that sp, or the leaf it routes name to,
// confirms its runtime server dead (runtime.ServerDeathConfirmer): no
// session of it can exist. A provider without the capability confirms
// nothing.
func serverConfirmedDead(sp runtime.Provider, name string) bool {
	for _, p := range []runtime.Provider{sp, resolvedLeaf(sp, name)} {
		if c, ok := p.(runtime.ServerDeathConfirmer); ok && c.ServerConfirmedDead() {
			return true
		}
	}
	return false
}

// resolvedLeaf is the leaf sp routes name to, or nil.
func resolvedLeaf(sp runtime.Provider, name string) runtime.Provider {
	leaf, _, known := runtime.ResolveBackend(sp, name)
	if !known {
		return nil
	}
	return leaf
}

// drainAckStopPendingProcessNames resolves the configured agent process-name
// hints for a persisted stop-pending session so the finalizer path observes and
// confirm-dead-kills it with the same process liveness the reset-driven path
// gets from tp.Hints.ProcessNames. The finalizer only has the session Info (no
// resolved TemplateParams), so it recovers the hints from config via the
// normalized template/agent. Returns nil when the agent cannot be resolved,
// leaving the prior nil-hint behavior for unmanaged sessions.
func drainAckStopPendingProcessNames(cfg *config.City, info sessionpkg.Info) []string {
	if cfg == nil {
		return nil
	}
	agent := findAgentByTemplate(cfg, normalizedSessionTemplateInfo(info, cfg))
	if agent == nil {
		return nil
	}
	return processHints(cfg, agent)
}

func finalizeDrainAckStopPendingSessions(
	cityPath string,
	cfg *config.City,
	sp runtime.Provider,
	sessStore beads.SessionStore,
	sw *SeatWork,
	infos []sessionpkg.Info,
	dops drainOps,
	dt *drainTracker,
	asyncStopTracker *asyncStartTracker,
	clk clock.Clock,
	rec events.Recorder,
	stderr io.Writer,
) int {
	// Session class typed at the boundary; the drain-ack helpers below take the
	// unwrapped beads.Store. Same underlying store value, behavior unchanged. This
	// caller-fed pass takes the snapshot's OpenInfos() directly — no per-bead codec
	// projection (§2.6).
	store := sessStore.Store
	if store == nil || sp == nil || len(infos) == 0 {
		return 0
	}
	finalized := 0
	for _, info := range infos {
		if !isDrainAckStopPendingInfo(info) {
			continue
		}
		name := strings.TrimSpace(info.SessionNameMetadata)
		if v2SignaledStopHeldForAttach(store, sp, info, name, stderr) {
			continue
		}
		// Resolve the configured agent process-name hints for this persisted
		// stop-pending session, exactly as the reset-driven path threads
		// tp.Hints.ProcessNames (see reconcileDrainAckStopPending). Without them
		// the queued confirm-dead loop observes with nil hints, so once the
		// runtime pane disappears ObserveLiveness collapses to IsRunning alone and
		// a reparented/surviving agent process is misread as dead — freeing the
		// pool slot while the agent still runs.
		processNames := drainAckStopPendingProcessNames(cfg, info)
		obs, err := workerObserveSessionTargetWithRuntimeHintsWithConfig(cityPath, store, sp, cfg, info.ID, processNames)
		if err != nil {
			// Observation unavailable, not "still alive". Re-queue the stop and
			// say nothing to the agent: a reminder is a claim about the row's
			// state, and this tick has none.
			queueDrainAckAsyncStop(cityPath, store, sp, cfg, sessionpkg.Decide(info, sessionpkg.FactsLegacyDrainStop), name, processNames, asyncStopTracker, dt, stderr)
			continue
		}
		if obs.Running || obs.Alive {
			// The stop was already queued and the runtime is still here. This is
			// the one drain state with no exit of its own: the loop re-queues the
			// same stop every tick, nothing in it ever tells the AGENT anything,
			// and the only thing that has ever cleared such a row is an operator
			// killing the pane. Ask the agent to acknowledge and leave.
			// See drain_reminder.go.
			remindStopPendingDrain(sp, store, info, clk, stderr)
			// The reminder is informational and cannot end the loop by itself.
			// Once the row's bound has elapsed, escalate: record the attempt, raise
			// a counted event, and queue a FORCEFUL termination off-tick — the
			// ordinary stop is what has already failed on this row every tick.
			// Nothing is closed here; a later tick's own liveness observation owns
			// that. Every gate fails closed, so a false return leaves the historical
			// behavior untouched. See drain_ack_escalation.go.
			if !escalateWedgedDrainAckStopPending(cityPath, cfg, sp, store, sw, info, name, processNames, asyncStopTracker, clk, rec, dt, stderr) {
				queueDrainAckAsyncStop(cityPath, store, sp, cfg, sessionpkg.Decide(info, sessionpkg.FactsLegacyDrainStop), name, processNames, asyncStopTracker, dt, stderr)
			}
			continue
		}
		// Pool-managed stop-pending beads close here instead of staying open as
		// state=drained: open pool session beads occupy slots in the next demand
		// calculation, while closed beads remain only as lifecycle history.
		finalizeDrainAckStoppedSession(
			cityPath, cfg, store, sw, info,
			normalizedSessionTemplateInfo(info, cfg),
			isPoolManagedSessionInfo(info),
			dops, dt, clk, rec, stderr,
		)
		finalized++
	}
	return finalized
}

// buildDepsMap extracts template dependency edges from config for topo ordering.
// Maps template QualifiedName -> list of dependency template QualifiedNames.
func buildDepsMap(cfg *config.City) map[string][]string {
	if cfg == nil {
		return nil
	}
	deps := make(map[string][]string)
	for _, a := range cfg.Agents {
		if len(a.DependsOn) > 0 {
			deps[a.QualifiedName()] = append([]string(nil), a.DependsOn...)
		}
	}
	return deps
}

func freshRestartSessionKey(tp TemplateParams, meta map[string]string) (string, bool) {
	if tp.ResolvedProvider != nil {
		if strings.TrimSpace(tp.ResolvedProvider.SessionIDFlag) != "" {
			newKey, err := sessionpkg.GenerateSessionKey()
			if err != nil {
				return "", false
			}
			return newKey, true
		}
		if strings.TrimSpace(tp.ResolvedProvider.ResumeFlag) != "" ||
			strings.TrimSpace(tp.ResolvedProvider.ResumeCommand) != "" ||
			strings.TrimSpace(tp.ResolvedProvider.ResumeStyle) != "" {
			return "", true
		}
	}
	if strings.TrimSpace(meta["session_id_flag"]) != "" {
		newKey, err := sessionpkg.GenerateSessionKey()
		if err != nil {
			return "", false
		}
		return newKey, true
	}
	if strings.TrimSpace(meta["resume_flag"]) != "" ||
		strings.TrimSpace(meta["resume_command"]) != "" ||
		strings.TrimSpace(meta["resume_style"]) != "" {
		return "", true
	}
	// No resume capability detected in provider config or bead metadata.
	// Return hasCapability=true so the caller clears any stored session_key;
	// leaving a stale key would trigger stale-key detection on the next start.
	return "", true
}

// freshRestartSessionKeyInfo is the session.Info form of freshRestartSessionKey:
// the provider-capability arm is unchanged, and the bead-metadata fallback reads
// Info.SessionIDFlag / Info.ResumeFlag / Info.ResumeCommand / Info.ResumeStyle
// (verbatim raw mirrors), so it is byte-identical to the raw form. Pinned by the
// classifier equivalence oracle.
func freshRestartSessionKeyInfo(tp TemplateParams, info sessionpkg.Info) (string, bool) {
	if tp.ResolvedProvider != nil {
		if strings.TrimSpace(tp.ResolvedProvider.SessionIDFlag) != "" {
			newKey, err := sessionpkg.GenerateSessionKey()
			if err != nil {
				return "", false
			}
			return newKey, true
		}
		if strings.TrimSpace(tp.ResolvedProvider.ResumeFlag) != "" ||
			strings.TrimSpace(tp.ResolvedProvider.ResumeCommand) != "" ||
			strings.TrimSpace(tp.ResolvedProvider.ResumeStyle) != "" {
			return "", true
		}
	}
	if strings.TrimSpace(info.SessionIDFlag) != "" {
		newKey, err := sessionpkg.GenerateSessionKey()
		if err != nil {
			return "", false
		}
		return newKey, true
	}
	if strings.TrimSpace(info.ResumeFlag) != "" ||
		strings.TrimSpace(info.ResumeCommand) != "" ||
		strings.TrimSpace(info.ResumeStyle) != "" {
		return "", true
	}
	return "", true
}

// allDependenciesAliveForTemplate checks that all template dependencies of a
// resolved logical template have at least one alive instance. Uses the
// runtime.Provider directly instead of agent types for liveness checks.
func allDependenciesAliveForTemplate(
	template string,
	cfg *config.City,
	desiredState map[string]TemplateParams,
	sp runtime.Provider,
	cityName string,
	store beads.Store,
) bool {
	return allDependenciesAliveForTemplateWithClock(template, cfg, desiredState, sp, cityName, store, clock.Real{}, newDependencyProbePass(context.Background(), "", io.Discard))
}

func allDependenciesAliveForTemplateWithClock(
	template string,
	cfg *config.City,
	desiredState map[string]TemplateParams,
	sp runtime.Provider,
	cityName string,
	store beads.Store,
	clk clock.Clock,
	pass *dependencyProbePass,
) bool {
	cfgAgent := findAgentByTemplate(cfg, template)
	if cfgAgent == nil || len(cfgAgent.DependsOn) == 0 {
		return true
	}
	for _, dep := range cfgAgent.DependsOn {
		depCfg := findAgentByTemplate(cfg, dep)
		if depCfg == nil {
			continue // dependency not in config — skip
		}
		if !dependencyTemplateAlive(dep, cfg, desiredState, sp, cityName, store, clk, pass) {
			return false
		}
	}
	return true
}

// allDependenciesAlive checks that all template dependencies of a session
// have at least one alive instance. Uses the runtime.Provider directly
// instead of agent types for liveness checks.
func allDependenciesAlive(
	session beads.Bead,
	cfg *config.City,
	desiredState map[string]TemplateParams,
	sp runtime.Provider,
	cityName string,
	store beads.Store,
) bool {
	return allDependenciesAliveForTemplateWithClock(normalizedSessionTemplate(session, cfg), cfg, desiredState, sp, cityName, store, clock.Real{}, newDependencyProbePass(context.Background(), "", io.Discard))
}

// pendingCreateSessionStillLeasedInfo reports whether a session bead's pending
// create is still holding its lease (the raw sibling was retired in WI-6 R1).
// The claim branch and the sessionStartRequestedInfo fallback both compose
// already-proven Info siblings.
func pendingCreateSessionStillLeasedInfo(i sessionpkg.Info, cfg *config.City, clk clock.Clock) bool {
	var startupTimeout time.Duration
	if cfg != nil {
		startupTimeout = cfg.Session.StartupTimeoutDuration()
	}
	now := time.Now()
	if clk != nil {
		now = clk.Now()
	}
	return pendingCreateSessionStillLeased(i, cfg, pendingCreateLeaseActiveInfo(i, clk, startupTimeout), sessionStartRequestedInfo(i, clk), manualCreateStartInFlightAt(i, now, startupTimeout))
}

// pendingCreateSessionStillLeasedAt is pendingCreateSessionStillLeasedInfo at
// now, which the decide passes so it reads no clock.
func pendingCreateSessionStillLeasedAt(i sessionpkg.Info, cfg *config.City, now time.Time) bool {
	var startupTimeout time.Duration
	if cfg != nil {
		startupTimeout = cfg.Session.StartupTimeoutDuration()
	}
	return pendingCreateSessionStillLeased(i, cfg, pendingCreateLeaseActiveAt(i, now, startupTimeout), sessionStartRequestedAt(i, now), manualCreateStartInFlightAt(i, now, startupTimeout))
}

// manualCreateStartInFlightAt reports whether i is a client-created session
// whose create may still be starting its runtime. Manager.CreateSession writes
// the bead (state=active, session_origin=manual, no pending-create claim)
// before it starts the runtime, and stamps creation_complete_at only once the
// start succeeds. Until then the bead has no live runtime and may be missing
// from a desired-state snapshot taken before it existed, so the orphan close
// would reap it mid-start. The window matches the pending-create in-flight
// lease; a create that is still unconfirmed after it is treated as dead.
func manualCreateStartInFlightAt(i sessionpkg.Info, now time.Time, startupTimeout time.Duration) bool {
	if i.PendingCreateClaim || i.CreatedAt.IsZero() ||
		strings.TrimSpace(i.SessionOrigin) != "manual" ||
		strings.TrimSpace(i.CreationCompleteAt) != "" {
		return false
	}
	if startupTimeout <= 0 {
		startupTimeout = time.Minute
	}
	return now.Before(i.CreatedAt.Add(startupTimeout + staleKeyDetectDelay + 5*time.Second))
}

// pendingCreateSessionStillLeased composes the lease answers. Template
// resolution uses normalizedSessionTemplateInfo with an Info.Template fallback
// (Info.Template is the raw metadata["template"] mirror), and
// findAgentByTemplate keys off the resolved template. A manual create still
// starting (manualCreateStartInFlight) holds the same lease as a requested
// start, under the same rule: its template's agent must still be configured.
func pendingCreateSessionStillLeased(i sessionpkg.Info, cfg *config.City, leaseActive, startRequested, manualCreateStartInFlight bool) bool {
	if i.PendingCreateClaim {
		if !leaseActive {
			return false
		}
		template := normalizedSessionTemplateInfo(i, cfg)
		if template == "" {
			template = i.Template
		}
		agent := findAgentByTemplate(cfg, template)
		if agent != nil {
			return !agent.Suspended
		}
		return true
	}
	if !startRequested && !manualCreateStartInFlight {
		return false
	}
	template := normalizedSessionTemplateInfo(i, cfg)
	if template == "" {
		template = i.Template
	}
	agent := findAgentByTemplate(cfg, template)
	if agent != nil {
		return !agent.Suspended
	}
	return false
}

// pendingCreateStartInFlightInfo reports whether a pending-create start is still
// within its in-flight lease window.
func pendingCreateStartInFlightInfo(i sessionpkg.Info, clk clock.Clock, startupTimeout time.Duration) bool {
	now := time.Now()
	if clk != nil {
		now = clk.Now()
	}
	return pendingCreateStartInFlightAt(i, now, startupTimeout)
}

// pendingCreateStartInFlightAt is pendingCreateStartInFlightInfo at now.
func pendingCreateStartInFlightAt(i sessionpkg.Info, now time.Time, startupTimeout time.Duration) bool {
	if !i.PendingCreateClaim &&
		sessionpkg.State(strings.TrimSpace(i.MetadataState)) != sessionpkg.StateCreating {
		return false
	}
	lastWoke := strings.TrimSpace(i.LastWokeAt)
	if lastWoke == "" {
		return false
	}
	started, err := time.Parse(time.RFC3339, lastWoke)
	if err != nil {
		return false
	}
	if startupTimeout <= 0 {
		startupTimeout = time.Minute
	}
	return now.Before(started.Add(startupTimeout + staleKeyDetectDelay + 5*time.Second))
}

// pendingCreateLeaseActiveInfo reports whether a pending-create claim still
// holds a live lease.
func pendingCreateLeaseActiveInfo(i sessionpkg.Info, clk clock.Clock, startupTimeout time.Duration) bool {
	return pendingCreateLeaseActive(i, pendingCreateStartInFlightInfo(i, clk, startupTimeout),
		pendingCreateNeverStartedLeaseExpiredInfo(i, clk), pendingCreateAttemptStaleInfo(i, clk))
}

// pendingCreateLeaseActiveAt is pendingCreateLeaseActiveInfo at now.
func pendingCreateLeaseActiveAt(i sessionpkg.Info, now time.Time, startupTimeout time.Duration) bool {
	return pendingCreateLeaseActive(i, pendingCreateStartInFlightAt(i, now, startupTimeout),
		pendingCreateNeverStartedLeaseExpiredAt(i, now), pendingCreateAttemptStaleAt(i, now))
}

// pendingCreateLeaseActive composes the lease leaves' answers.
func pendingCreateLeaseActive(i sessionpkg.Info, inFlight, neverStartedExpired, attemptStale bool) bool {
	if !i.PendingCreateClaim {
		return false
	}
	if inFlight {
		return true
	}
	if strings.TrimSpace(i.LastWokeAt) == "" {
		return !neverStartedExpired
	}
	return !attemptStale
}

// pendingCreateNeverStartedTimeout is the rollback floor for pending creates
// with no last_woke_at start lease. Production-created pending beads record
// pending_create_started_at when they enter state=creating; use that timestamp
// as the lease anchor when present, with CreatedAt as the legacy fallback.
//
// It is intentionally longer than staleCreatingStateTimeout: that one-minute
// window still handles corrupt/unparseable last_woke_at metadata and generic
// creating-state cleanup, while never-started creates need enough time to sit
// behind a busy pool start queue.
//
// A never-started create waiting only on a start gate (a site that declines a
// ready candidate independent of its own state, refuses it nothing and writes
// no bead; see startDeferralMemo) is kept past this lease by startDeferralMemo, up
// to startDeferralHoldCeiling. The memo is in-memory and read by the
// reconciler and the reaper; a reader that sees only the bead (gc session wake)
// still judges the row by this lease alone, and a restart forgets the memo.
const pendingCreateNeverStartedTimeout = 10 * time.Minute

// wakeUndesiredGrace is how long a live session woken recently is spared the
// undesired (orphaned/suspended) drain begin (INC-003, ga-qgtb3). Undesiredness
// is read off a desired-state view that lags a wake, so a seat woken seconds ago
// can read as wanted by nobody; draining it opened a ~34 kills/minute storm.
// The check is level-triggered, so a genuinely undesired seat drains on the
// first tick after the grace. A row an operator suspended (city, rig, agent or
// session) gets no grace: an operator suspend is explicit intent, not a lagging
// view, and suspension is quiescence (#7115).
const wakeUndesiredGrace = 5 * time.Minute

// operatorSuspendCause returns the scope of the explicit operator suspend that
// covers info ("city", "rig", "agent" or "session" for `gc session suspend`'s
// user-hold), or "" when none does. A non-empty cause skips the INC-003 grace.
func operatorSuspendCause(cfg *config.City, cityPath string, info sessionpkg.Info, st suspensionstate.State) string {
	if scope, _, suspended := agentSuspensionCauseWith(cfg, cityPath, sessionAgentConfigInfo(cfg, info), st); suspended {
		return scope
	}
	if strings.TrimSpace(info.SleepIntent) == "user-hold" {
		return "session"
	}
	return ""
}

// ownStartLive is why pendingCreateOwnStartLive holds a pending create's
// rollback, as its trace records it in the lease field.
type ownStartLive string

const (
	ownStartNotLive           ownStartLive = ""
	ownStartInWindow          ownStartLive = "not_read"     // inside the in-flight window; the lease is not read
	ownStartLeaseHeld         ownStartLive = "held"         // a live holder has the row's runtime lease
	ownStartLeaseUnverifiable ownStartLive = "unverifiable" // the lease could not be read: held, fail closed
)

// pendingCreateOwnStartLive reports whether, and why, a pending create's own
// start may still be creating its runtime, so a live runtime with no identity
// is not rolled back from under it: the start is inside its in-flight window,
// or a live holder has the row's runtime lease (startHolderLiveErr), which
// covers a start that outlives the window. A last_woke_at pendingCreateFutureSkew
// or more in the future holds no window, so only the lease can hold the row
// then. A lease that cannot be verified holds it (fail closed), and its error
// is returned for the caller to report.
func pendingCreateOwnStartLive(store beads.Store, cityPath string, info sessionpkg.Info, now time.Time, startupTimeout time.Duration) (ownStartLive, error) {
	if pendingCreateStartInFlightAt(info, now, startupTimeout) {
		if wokeAt, ok := parseRFC3339Metadata(info.LastWokeAt); ok && wokeAt.Sub(now) < pendingCreateFutureSkew {
			return ownStartInWindow, nil
		}
	}
	held, err := startHolderLiveErr(store, cityPath, info)
	switch {
	case err != nil:
		return ownStartLeaseUnverifiable, err
	case held:
		return ownStartLeaseHeld, nil
	}
	return ownStartNotLive, nil
}

// wakeGracePreservesUndesiredRow reports whether an undesired live row was woken
// within wakeUndesiredGrace of now, so its drain begin is deferred (CONTRACT v4
// §3.3 arm 18 / C4.9). An empty or unparseable last_woke_at is no evidence of a
// recent wake and gets no grace. Neither does one wakeUndesiredGrace or more in
// the future: modest skew is tolerated, but skew must never pin a row.
func wakeGracePreservesUndesiredRow(info sessionpkg.Info, now time.Time) bool {
	wokeAt, ok := parseRFC3339Metadata(info.LastWokeAt)
	if !ok {
		return false
	}
	age := now.Sub(wokeAt)
	return age < wakeUndesiredGrace && -age < wakeUndesiredGrace
}

// pendingCreateNeverStartedExpiredInfo reports whether a never-started
// pending-create lease in a rollback state has expired. Info.MetadataState is the
// RAW state metadata handed to pendingCreateRollbackState (which trims internally).
func pendingCreateNeverStartedExpiredInfo(i sessionpkg.Info, clk clock.Clock) bool {
	now := time.Now()
	if clk != nil {
		now = clk.Now()
	}
	return pendingCreateNeverStartedExpiredAt(i, now)
}

// pendingCreateNeverStartedExpiredAt is pendingCreateNeverStartedExpiredInfo at
// now.
func pendingCreateNeverStartedExpiredAt(i sessionpkg.Info, now time.Time) bool {
	if !i.PendingCreateClaim {
		return false
	}
	if !pendingCreateRollbackState(i.MetadataState) {
		return false
	}
	return pendingCreateNeverStartedLeaseExpiredAt(i, now)
}

// pendingCreateNeverStartedLeaseExpiredInfo reports whether a pending-create
// claim that never recorded a start (no last_woke_at) has aged past the
// never-started timeout.
func pendingCreateNeverStartedLeaseExpiredInfo(i sessionpkg.Info, clk clock.Clock) bool {
	now := time.Now()
	if clk != nil {
		now = clk.Now()
	}
	return pendingCreateNeverStartedLeaseExpiredAt(i, now)
}

// pendingCreateNeverStartedLeaseExpiredAt is
// pendingCreateNeverStartedLeaseExpiredInfo at now.
func pendingCreateNeverStartedLeaseExpiredAt(i sessionpkg.Info, now time.Time) bool {
	if !i.PendingCreateClaim {
		return false
	}
	if strings.TrimSpace(i.LastWokeAt) != "" {
		return false
	}
	anchor := pendingCreateLeaseAnchor(i)
	if anchor.IsZero() {
		return true
	}
	return now.After(anchor.Add(pendingCreateNeverStartedTimeout))
}

// pendingCreateLeaseExpiredForRollbackInfo reports whether a pending-create
// lease has expired such that the reconciler should roll it back. Each sub-leaf
// it composes (pendingCreateStartInFlightInfo, pendingCreateNeverStartedExpiredInfo,
// pendingCreateAttemptStaleInfo) is equivalence-proven.
func pendingCreateLeaseExpiredForRollbackInfo(i sessionpkg.Info, clk clock.Clock, startupTimeout time.Duration) bool {
	return pendingCreateLeaseExpiredForRollback(i, pendingCreateStartInFlightInfo(i, clk, startupTimeout),
		pendingCreateNeverStartedExpiredInfo(i, clk), pendingCreateAttemptStaleInfo(i, clk))
}

// pendingCreateLeaseExpiredForRollbackAt is
// pendingCreateLeaseExpiredForRollbackInfo at now, which the decide passes so
// it reads no clock.
func pendingCreateLeaseExpiredForRollbackAt(i sessionpkg.Info, now time.Time, startupTimeout time.Duration) bool {
	return pendingCreateLeaseExpiredForRollback(i, pendingCreateStartInFlightAt(i, now, startupTimeout),
		pendingCreateNeverStartedExpiredAt(i, now), pendingCreateAttemptStaleAt(i, now))
}

// pendingCreateLeaseExpiredForRollback composes the lease leaves' answers; the
// state read uses the RAW Info.MetadataState.
func pendingCreateLeaseExpiredForRollback(i sessionpkg.Info, inFlight, neverStartedExpired, attemptStale bool) bool {
	if !i.PendingCreateClaim {
		return false
	}
	if !pendingCreateRollbackState(i.MetadataState) {
		return false
	}
	// The lifecycle projection can mark a dead-looking creating runtime asleep
	// after the generic one-minute stale window. That advisory state must not
	// bypass the longer configured provider Start lease: use the same in-flight
	// decision before every state-specific rollback path.
	if inFlight {
		return false
	}
	if strings.TrimSpace(i.LastWokeAt) == "" {
		return neverStartedExpired
	}
	return attemptStale
}

func pendingCreateQueuedOrCreatingState(state string) bool {
	switch sessionpkg.State(strings.TrimSpace(state)) {
	case sessionpkg.StateStartPending, sessionpkg.StateCreating:
		return true
	default:
		return false
	}
}

func pendingCreateRollbackState(state string) bool {
	if pendingCreateQueuedOrCreatingState(state) {
		return true
	}
	return sessionpkg.State(strings.TrimSpace(state)) == sessionpkg.StateAsleep
}

// pendingResumePreservingNamedRestartInfo routes the asleep-named-session
// drift-repair skip decision through the typed projection: the start-pending/
// creating state gate, the pending-create claim, session_key, started_config_hash
// (the Info.StartedConfigHash mirror), and pending_create_started_at all read from
// Info, with the lease-active tail delegated to pendingCreateLeaseActiveInfo.
// (The raw sibling was retired in WI-6 R1.)
func pendingResumePreservingNamedRestartInfo(i sessionpkg.Info, clk clock.Clock, startupTimeout time.Duration) bool {
	switch sessionpkg.State(strings.TrimSpace(i.MetadataState)) {
	case sessionpkg.StateStartPending, sessionpkg.StateCreating:
	default:
		return false
	}
	if !i.PendingCreateClaim {
		return false
	}
	if strings.TrimSpace(i.SessionKey) == "" {
		return false
	}
	if strings.TrimSpace(i.StartedConfigHash) == "" {
		return false
	}
	if _, ok := parseRFC3339Metadata(i.PendingCreateStartedAt); !ok {
		return false
	}
	if !pendingCreateLeaseActiveInfo(i, clk, startupTimeout) {
		return false
	}
	return true
}

// explicitWakePendingInfo reports whether the session carries a durable
// wake_request=explicit that has NOT yet been served, and so may override the
// idle latch. PreWakePatch clears the request only when it prepares a start, so
// a `gc session wake` recorded while the session was ALREADY running is never
// consumed; honoring it unconditionally would exempt that session from idle
// sleep forever. The request counts as served when:
//   - the session is up now (state active/awake): the wake it asked for is in
//     effect; or
//   - the session has slept since the request (wake_requested_at before
//     slept_at): the awake interval that followed the request served it, so it
//     must not bounce the session back out of its latest sleep.
//
// A request whose timestamps are missing or unparseable is honored (fail
// toward the operator's wake; the next start clears it).
func explicitWakePendingInfo(info sessionpkg.Info) bool {
	if strings.TrimSpace(info.WakeRequest) != string(sessionpkg.WakeCauseExplicit) {
		return false
	}
	switch sessionpkg.State(strings.TrimSpace(info.MetadataState)) {
	case sessionpkg.StateActive, sessionpkg.StateAwake:
		return false
	}
	requestedAt, reqErr := time.Parse(time.RFC3339, strings.TrimSpace(info.WakeRequestedAt))
	sleptAt, sleptErr := time.Parse(time.RFC3339, strings.TrimSpace(info.SleptAt))
	if reqErr == nil && sleptErr == nil && requestedAt.Before(sleptAt) {
		return false
	}
	return true
}

// explicitSleepIntentInfo returns the trimmed sleep intent the idle latch's
// demand override must honor, or "" when there is none: any but a wait's own
// wait-hold. A wait hold already suppresses every demand wake but
// pending-create, an explicit wake and its wait turning ready
// (computeAwakeSet), and a sleeping waiter keeps its intent (D-J 3), so
// counting it here would refuse the wait-ready wake of a waiter holding work
// under an idle policy and strand its claim.
func explicitSleepIntentInfo(info sessionpkg.Info) string {
	intent := strings.TrimSpace(info.SleepIntent)
	if intent == string(sessionpkg.SleepReasonWaitHold) {
		return ""
	}
	return intent
}

// wakeDemandOverridesSleepSuppression reports whether a wake the awake set
// wants survives the session's config sleep suppression (the idle latch:
// asleep with sleep_reason=idle under an unchanged sleep-policy fingerprint).
//
// sleepIntent is the session's trimmed explicit sleep intent
// (explicitSleepIntentInfo), "" when it has none.
//
// explicitWake is the session's durable, still-pending wake_request=explicit
// (`gc session wake`, the wake API, a peer's wake; see explicitWakePendingInfo):
// an operator or agent asked for THIS session, so the idle latch must not
// silently swallow the request. It is read off the session rather than
// decision.Reason because the awake set may re-label an explicitly woken named
// holder (e.g. to "named-demand").
func wakeDemandOverridesSleepSuppression(
	decision AwakeDecision,
	eval wakeEvaluation,
	policy resolvedSessionSleepPolicy,
	poolDesired map[string]int,
	template string,
	sleepIntent string,
	explicitWake bool,
) bool {
	// A terminal attached to the session holds it awake for every sleep
	// class: the pane's last activity says nothing about a human reading it.
	// An attach probe that could not tell never reaches here as attached:
	// legacy defers the row, and v2 clears it (configSleepSuppressed).
	// Without this, the config suppression computed from that activity
	// overrode the attached wake and drained the session under its user.
	// ComputeAwakeSet already keeps attached sessions out of its own
	// idle-sleep; this is the same rule for the sleep-policy suppression
	// layered on top of it. It reads decision.Attached, not the reason
	// label: a ready wait relabels an attached wake to "wait-ready".
	attached := decision.Attached
	// The reconciler's own idle-stop-pending marker is not a sleep request
	// from anyone: it records an idle verdict that an attach since (or a
	// single false "not attached" read at the window's edge) has overtaken.
	// Let the attachment win over it, so the awake path cancels the idle
	// drain and clears the marker. Any other sleep intent (user-hold, a
	// session's own request) still wins over the attachment.
	if sleepIntent != "" && (!attached || sleepIntent != sleepIntentIdle) {
		return false
	}
	if attached {
		return true
	}
	if eval.HasAssignedWork || explicitWake {
		return true
	}
	// Routed demand wakes the canonical alias holder, for EVERY sleep class.
	// Alias suppression (canonicalSingletonAliasHeldTemplates) deliberately
	// drops the standby's poolDesired to zero while the holder exists, so the
	// holder is the only session that can serve the routed work. The
	// "interactive sessions honor their idle window against pool demand"
	// rationale below assumes a pool sibling can take the work; for the alias
	// holder none can, so leaving it idle-latched wedges the template: the
	// asleep record satisfies the singleton's capacity and never starts
	// (maintainer-city olivia, 2026-09-22).
	if decision.Reason == "routed-demand" {
		return true
	}
	if poolDesired[template] > 0 && policy.Class == config.SessionSleepNonInteractive {
		return true
	}
	return decision.Reason == "min-active" && containsWakeReason(eval.Reasons, WakeConfig)
}

func reconcileSessionBeadsAtPathWithNamedDemand(
	ctx context.Context,
	cityPath string,
	rows []sessionpkg.ReconcileSession,
	snapshot *sessionBeadSnapshot,
	desiredState map[string]TemplateParams,
	configuredNames map[string]bool,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	sw *SeatWork,
	dops drainOps,
	assignedWorkBeads []beads.Bead,
	rigStores map[string]beads.Store,
	readyWaitSet map[string]bool,
	dt *drainTracker,
	gate *providerHealthGate,
	poolDesired map[string]int,
	namedSessionDemand map[string]bool,
	namedRoutedDemand map[string]bool,
	storeQueryPartial bool,
	workSet map[string]bool,
	cityName string,
	it idleTracker,
	clk clock.Clock,
	rec events.Recorder,
	startupTimeout time.Duration,
	driftDrainTimeout time.Duration,
	stdout, stderr io.Writer,
	startOptions ...startExecutionOption,
) int {
	// The named-demand entry takes the typed row feed + its carrier snapshot
	// directly (the config-change tick and cmd_start pass OpenForReconcile rows;
	// reconcileSessionBeadsAtPath builds them from raw beads for tests).
	return reconcileSessionBeadsTracedWithNamedDemand(
		ctx, cityPath, rows, snapshot, desiredState, configuredNames, cfg, sp, beads.SessionStore{Store: store}, sw, dops, assignedWorkBeads, rigStores, readyWaitSet, dt, gate,
		poolDesired, namedSessionDemand, namedRoutedDemand, storeQueryPartial, workSet, cityName, it, clk, rec, startupTimeout, driftDrainTimeout, stdout, stderr, nil,
		startOptions...,
	)
}

// reconcileSessionBeadsTracedWithNamedDemand performs bead-driven reconciliation using wake/sleep
// semantics. For each session bead, it determines if the session should be
// awake (has a matching entry in the desired state) and manages lifecycle
// transitions using the Phase 2 building blocks.
//
// The function assumes session beads are already synced (syncSessionBeads
// called before this function). When the bead reconciler is active,
// syncSessionBeads does NOT close orphan/suspended beads (skipClose=true),
// so the sessions slice may include beads with no matching desired entry.
// These are handled by the orphan/suspended drain phase.
//
// desiredState maps sessionName → TemplateParams for all agents that should
// be running. Built by buildDesiredState from config + scale_check results.
//
// configuredNames is the set of ALL configured agent session names (including
// suspended agents). Used to distinguish "orphaned" (removed from config)
// from "suspended" (still in config, not runnable) when closing beads.
//
// sw is the pass's read of the city's work legs (seat_work.go), from which
// every "does this seat still hold work?" question is answered.
//
// Returns the number of start attempts issued or enqueued this tick.
func reconcileSessionBeadsTracedWithNamedDemand(
	ctx context.Context,
	cityPath string,
	rows []sessionpkg.ReconcileSession,
	snapshot *sessionBeadSnapshot,
	desiredState map[string]TemplateParams,
	configuredNames map[string]bool,
	cfg *config.City,
	sp runtime.Provider,
	sessStore beads.SessionStore,
	sw *SeatWork,
	dops drainOps,
	assignedWorkBeads []beads.Bead,
	rigStores map[string]beads.Store,
	readyWaitSet map[string]bool,
	dt *drainTracker,
	gate *providerHealthGate,
	poolDesired map[string]int,
	namedSessionDemand map[string]bool,
	namedRoutedDemand map[string]bool,
	storeQueryPartial bool,
	workSet map[string]bool,
	cityName string,
	it idleTracker,
	clk clock.Clock,
	rec events.Recorder,
	startupTimeout time.Duration,
	driftDrainTimeout time.Duration,
	stdout, stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
	startOptions ...startExecutionOption,
) int {
	// The session class enters typed at the boundary; the generic beads.Store
	// helpers this function fans out to (heal, persist, drain-ack, worker probes)
	// take the unwrapped store. It is the same underlying store value, so
	// behavior is unchanged.
	store := sessStore.Store
	// The typed session front door is constructed once at this reconciler root
	// and threaded to the session-only leaves it calls (heal, drift deferral,
	// circuit metadata, rate-limit/wake-failure/churn accounting, lease clears,
	// drain-ack stop-pending). The raw store stays for the work/by-id/worker
	// residual. Same underlying store, so every session bead write is
	// byte-identical.
	sessFront := sessionpkg.NewStore(sessStore)
	// Every tick counts as a cycle, including ticks aborted by context
	// cancellation after real work (e.g. starts) already executed — the
	// counter means "cycles", not "cycles that ran to completion". started
	// counts the planned wakes the tick actually executed. Stops are applied
	// asynchronously (drain advance, drain-ack goroutines) and skips are
	// per-session trace decisions, so honest tick-boundary counts cannot
	// exist for them and the metric deliberately omits them (settled in
	// ga-ebb62d). The ctx param may legitimately be nil here, so the metric
	// uses context.Background().
	startedThisTick := 0
	defer func() {
		telemetry.RecordReconcileCycle(context.Background(), startedThisTick)
	}()
	if ctx != nil && ctx.Err() != nil {
		return 0
	}
	// Load provider-health snapshot once per tick (ADR-0013 A1 M3a).
	// All per-session gate checks in Phase 2 use this snapshot — no I/O per session.
	phSnap := loadProviderHealthSnapshot(cityPath)
	// Load runtime suspension state once per tick, mirroring phSnap above:
	// the wake-arm's no-wake-reason fallback (Phase 2) checks city suspension
	// per session and must not re-read .gc/runtime/suspension-state.json
	// from disk on every one of them.
	suspState := loadSuspensionStateBestEffort(cityPath)
	reconcileOpts := startExecutionOptions{}
	for _, apply := range startOptions {
		if apply != nil {
			apply(&reconcileOpts)
		}
	}
	capacityGuard := reconcileOpts.capacityGuard
	deferralMemo := reconcileOpts.deferralMemo
	effectiveStartOptions := startOptions
	if !storeQueryPartial && reconcileOpts.workDirResolver == nil && len(assignedWorkBeads) > 0 {
		effectiveStartOptions = append(append([]startExecutionOption(nil), startOptions...), withTaskWorkDirResolver(newAssignedTaskWorkDirResolver(cityPath, assignedWorkBeads)))
	}
	// Starts and launch-drift relaunches read the same dispatch option sources, so
	// a relaunch applies the trigger-bead pins its fresh start would.
	dispatchSources := reconcileDispatchOptionSources(reconcileOpts, sw)
	effectiveStartOptions = append(append([]startExecutionOption(nil), effectiveStartOptions...),
		withClaimedWorkProbe(dispatchSources.claimedWork), withTriggerBeadResolver(dispatchSources.trigger), withNamedStampResolver(dispatchSources.namedStamp), withRefusedWorkParker(sw.Legs().parkRefusedWork))
	if startupTimeout <= 0 && cfg != nil {
		startupTimeout = cfg.Session.StartupTimeoutDuration()
	}
	// The orphan-close tie-break releases a held claim through the leg the census
	// read it through. Alignment is the whole contract: a slice that does not
	// describe this tick's snapshot is a different truth, not a smaller one, so a
	// mismatch drops to the routed fallback rather than indexing it (ga-b0o6a).
	orphanReleaseStores := reconcileOpts.assignedWorkStores
	assignedWorkStoresMisaligned := len(orphanReleaseStores) > 0 && len(orphanReleaseStores) != len(assignedWorkBeads)
	if assignedWorkStoresMisaligned {
		log.Printf("reconcileSessionBeads: assigned work/store length mismatch: work=%d stores=%d", len(assignedWorkBeads), len(orphanReleaseStores))
		orphanReleaseStores = nil
	}
	maxAgeTr := reconcileOpts.maxSessionAgeTr
	assignedWorkDeferTr := reconcileOpts.assignedWorkDeferTr
	asyncStopTracker := reconcileOpts.asyncStopTracker
	recordPhase := func(site TraceSiteCode, name string, start time.Time, fields map[string]any) {
		if trace != nil {
			trace.RecordControllerOperation(site, TraceReasonRetained, TraceOutcomeComplete, name, time.Since(start), fields)
		}
	}
	phaseStart := time.Now()
	deps := buildDepsMap(cfg)
	if cityName == "" {
		cityName = config.EffectiveCityName(cfg, "")
	}
	recordPhase(TraceSiteSessionReconcileBuildDeps, "session_reconcile.build_deps", phaseStart, map[string]any{
		"dependency_template_count": len(deps),
	})

	// Phase 0: fold expired-timer heals and duplicate-retires onto the typed row
	// feed BEFORE the infoByID snapshot is built (§2.3 fold-then-build). The row
	// feed (ReconcileSession{Info, Circuit}) carries the session's domain
	// projection paired with its persisted circuit-breaker cluster, read once per
	// tick from the same bead — no per-iteration codec call, no store Get.
	phaseStart = time.Now()
	// Phase 0a: heal expired held/quarantine timers — fold, no raw mirror. The
	// fold advances rows[i].Info so the snapshot build below projects the healed
	// values without re-reading the bead (the coherence the old raw mirror
	// provided for the later re-projection).
	for i := range rows {
		rows[i].Info = healExpiredTimersInfo(rows[i].Info, sessFront, clk)
	}
	// Phase 0b: retire duplicate configured-named sessions — Info twin over the
	// rows, returning the folded row set (retired losers carry their retire batch).
	if cfg != nil {
		rows = retireDuplicateConfiguredNamedSessionRows(
			cityPath, store, sw, sp, cfg, cityName, rows, clk.Now().UTC(), rec, stderr,
		)
	}
	recordPhase(TraceSiteSessionReconcileHealRetire, "session_reconcile.heal_and_retire_duplicates", phaseStart, map[string]any{
		"session_count": len(rows),
	})

	// Topo-order rows by template dependencies (reads Info.Template, the verbatim
	// raw mirror — byte-identical to the old topoOrder over beads). orderedRows is
	// the tick's typed working set; there is no raw-bead working set any more.
	phaseStart = time.Now()
	orderedRows := topoOrderRows(rows, deps)
	recordPhase(TraceSiteSessionReconcileTopoOrder, "session_reconcile.topo_order", phaseStart, map[string]any{
		"ordered_session_count": len(orderedRows),
	})

	// orderedInfos is the tick's initial typed projection in slice order, feeding
	// Phase 0.5 (each row's Circuit is read directly off orderedRows[i] there) and
	// seeding the tick snapshot below — NO codec call (§2.3), the rows already
	// carry their Info.
	orderedInfos := make([]sessionpkg.Info, len(orderedRows))
	for i := range orderedRows {
		orderedInfos[i] = orderedRows[i].Info
	}
	// The start executor's memo record is this snapshot's never-started creates:
	// a create the snapshot lacks was never offered a start (see
	// startDeferralMemo).
	effectiveStartOptions = append(append([]startExecutionOption(nil), effectiveStartOptions...), deferralMemo.startOptions(storeQueryPartial, orderedInfos)...)
	// tick owns the coherent typed snapshot for this tick and is the single front
	// door for folding a mutation onto it (see reconcileTick). Every forward-pass
	// write below routes its infoByID fold through tick.apply / tick.applyResult /
	// tick.markClosed / tick.set; a bare `infoByID[...] =` here is forbidden by
	// TestReconcileTickFoldFrontDoor. Reads still go through the plain `infoByID`
	// alias (same map instance) and scan helpers still take it by value. Entries
	// are refreshed via those local folds after a mutation, never a re-Get (WI-5
	// tick budget).
	//
	// orderedIDs carries the tick's topo order as plain session IDs. The
	// order-sensitive decision-domain rebuilds (the awake-scan sessionInfos feed and
	// the preserve-template feed) walk it, never `range infoByID` — ComputeAwakeSet
	// resolves the non-unique SessionName last-write-wins, so topo order is load-
	// bearing.
	tick := newReconcileTick(orderedInfos)
	healAlive := &healAliveConfirmer{sp: sp}
	infoByID := tick.infoByID
	// The tick's park verdicts (ga-ylpbsy.16, withParkedSeats): pool seats
	// asleep on their own stop holding only blocked pre-assigned work, which
	// the pool-free branch holds instead of stranding.
	parked := reconcileOpts.parkedSeats
	orderedIDs := tick.orderedIDs

	phaseStart = time.Now()
	cbNow := clk.Now().UTC()
	cbCfg, cbEnabled := sessionCircuitBreakerConfigFromCity(cfg)
	var cb *sessionCircuitBreaker
	var circuitIDByIdentity map[string]string
	if cbEnabled {
		// Phase 0.5: Feed the respawn circuit breaker persisted state and the
		// current progress signature for every named-session identity. A change
		// in the aggregate status of an identity's assigned work beads is treated
		// as an observable progress signal and keeps the breaker CLOSED even if
		// restarts accumulate. See session_circuit_breaker.go.
		cb = defaultSessionCircuitBreaker()
		cb.configure(cbCfg)
		circuitIDByIdentity = make(map[string]string, len(orderedInfos))
		for i := range orderedInfos {
			identity := namedSessionIdentityInfo(orderedInfos[i])
			if identity == "" {
				continue
			}
			circuitIDByIdentity[identity] = orderedInfos[i].ID
			// The persisted breaker cluster rides the row feed: orderedRows[i].Circuit
			// is CircuitStateFromMetadata(bead) captured once at snapshot construction
			// (the circuit cluster is a distinct typed projection off Info). Reading it
			// off the row is byte-identical to the old per-tick raw metadata read, with
			// no store Get. The session identity reads come off the coherent orderedInfos
			// snapshot, lockstep with orderedRows.
			if err := cb.observeResetGenerationFromMetadata(identity, orderedRows[i].Circuit); err != nil {
				fmt.Fprintf(stderr, "session reconciler: loading session circuit breaker reset generation for %s: %v\n", identity, err) //nolint:errcheck // best-effort stderr
			}
		}
		for i := range orderedInfos {
			identity := namedSessionIdentityInfo(orderedInfos[i])
			if identity == "" {
				continue
			}
			if reset, err := cb.restoreFromMetadata(identity, orderedRows[i].Circuit, cbNow); err != nil {
				fmt.Fprintf(stderr, "session reconciler: loading session circuit breaker state for %s: %v\n", identity, err) //nolint:errcheck // best-effort stderr
			} else if reset {
				if err := persistSessionCircuitBreakerMetadata(sessFront, orderedInfos[i].ID, cb, identity, cbNow); err != nil {
					fmt.Fprintf(stderr, "session reconciler: %v\n", err) //nolint:errcheck // best-effort stderr
				}
			}
		}
		// computeNamedSessionProgressSignatures takes the SESSION side as typed
		// []session.Info (WI-5 W3 per-parameter split); W4 feeds it the coherent
		// orderedInfos snapshot directly, retiring the transitional boundary
		// re-projection.
		for identity, sig := range computeNamedSessionProgressSignatures(orderedInfos, assignedWorkBeads) {
			if cb.ObserveProgressSignature(identity, sig, cbNow) {
				if id := circuitIDByIdentity[identity]; id != "" {
					if err := persistSessionCircuitBreakerMetadata(sessFront, id, cb, identity, cbNow); err != nil {
						fmt.Fprintf(stderr, "session reconciler: %v\n", err) //nolint:errcheck // best-effort stderr
					}
				}
			}
		}
		cb.pruneIdle(cbNow)
	}
	recordPhase(TraceSiteSessionReconcileCircuitBreaker, "session_reconcile.circuit_breaker_restore", phaseStart, map[string]any{
		"enabled":       cbEnabled,
		"session_count": len(orderedRows),
	})

	// Phase 1: Forward pass (topo order) — wake sessions, handle alive state.
	var startCandidates []startCandidate
	var wakeTargets []wakeTarget
	rollbacksThisTick := 0
	// attemptRollbackPendingCreate returns the metadata batch the rollback mirrored
	// onto the raw bead, so each forward-pass caller can fold it onto the typed
	// snapshot (Step 6d write-returns-Info). The batch carries NO Closed change:
	// the close is store-only, so a raw re-projection of *session still sees it
	// open — the fold must match that.
	attemptRollbackPendingCreate := func(info sessionpkg.Info, templateName, name, action, detail string, clearClaim bool) map[string]string {
		if !releaseRowOwnedRuntimeLeased(cityPath, store, info, sp, stderr, standingRowRuntimeHold(dt, stderr, info.ID, clk.Now())) {
			return nil
		}
		rollbacksThisTick++
		// The tick waits only a bounded time for the session's mutation lock; a
		// busy lock leaves the store untouched and the rollback to the next tick.
		lockCtx, cancelLock := tickSessionLockContext(ctx)
		defer cancelLock()
		batch, busy := rollbackPendingCreateReportingBusy(lockCtx, info, sessFront, clk.Now().UTC(), clearClaim, stderr)
		if busy {
			fmt.Fprintf(stderr, "session reconciler: pending-create rollback of %s skipped: session mutation lock busy\n", name) //nolint:errcheck
			trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonPendingCreateRollbackLockBusy, TraceOutcomeSkipped, templateName, name, nil)
			return nil
		}
		if batch == nil {
			fmt.Fprintf(stderr, "session reconciler: pending-create rollback not applied for %s: snapshot superseded, already closed, or store failure\n", name) //nolint:errcheck
			if trace != nil {
				trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonCode(action), TraceOutcomeSkipped, templateName, name, nil)
			}
			return nil
		}
		fmt.Fprintf(stderr, "session reconciler: rolling back pending create %s: %s\n", name, detail) //nolint:errcheck
		if trace != nil {
			trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonCode(action), TraceOutcomeRollback, templateName, name, nil)
		}
		return batch
	}
	phaseStart = time.Now()
	for i := range orderedRows {
		if ctx != nil && ctx.Err() != nil {
			return 0
		}
		// The tick iterates the typed row feed by ID (§2.3): there is no raw *session
		// pointer any more. infoByID is the coherent snapshot, refreshed by
		// write-returns-Info folds after every mutation; every decision read and
		// every helper below takes the session id or the folded Info.
		id := orderedRows[i].Info.ID
		info := infoByID[id]
		name := strings.TrimSpace(info.SessionNameMetadata)
		tp, desired := desiredState[name]
		_, _, committedReset := resetPendingCommittedAtInfo(info)
		if !committedReset && dt != nil {
			dt.clearResetStall(id)
		}
		// #3630: the session is in the desired set this tick, so its spec is
		// present — reset any suspend-drain confirmation window accrued during a
		// transient spec-enumeration collapse.
		if desired {
			dt.clearSuspendDeferral(id)
		}

		// A `gc session kill` is mid-teardown: it recorded the asleep intent
		// before stopping the runtime and owns the row until it lifts the fence.
		// Healing the still-dying runtime back to awake, restarting it, or
		// closing it here would re-open the race the fence exists to close. The
		// fence clears as soon as the Stop returns (or ages out if the CLI died
		// mid-kill), and the next tick applies the ordinary lifecycle rules.
		if sessionpkg.IsKillPendingInfo(info, clk.Now()) {
			if committedReset || info.RestartRequested == "true" {
				trace.RecordDecision(TraceSiteReconcilerRestart, "kill_pending", TraceOutcomeDeferred, info.Template, name, nil)
			}
			continue
		}

		if handled, result := reconcileDrainAckStopPending(cityPath, cfg, sp, store, sw, info, tp, desired, dops, dt, asyncStopTracker, clk, rec, stderr); handled {
			if committedReset || info.RestartRequested == "true" {
				trace.RecordDecision(TraceSiteReconcilerRestart, "drain_stop_pending", TraceOutcomeDeferred, info.Template, name, nil)
			}
			// finalizeDrainAckStoppedSession (inside reconcileDrainAckStopPending)
			// may close the bead in memory (Status=closed) on this true/continue
			// path; fold that close onto the snapshot so the cross-session min-floor
			// scan (openPoolSessionCountForTemplate, !Info.Closed) excludes a pool
			// session closed this tick. write-returns-Info (Step 6d) replaces the raw
			// refreshSessionInfo re-projection; the async-stop branch returns a zero
			// result so applyTo is a no-op there, matching the old refresh of the
			// unmutated bead. infoByID[id] is coherent here (top-of-loop
			// snapshot, no *session mutation before the finalize call). Guarded by
			// TestReconcileSessionBeads_MinFloorCountReflectsMidTickCloseDrainAck.
			tick.applyResult(id, result)
			continue
		}

		// Bound a pool slot stuck in drain (ga-rxhu2). Runs AFTER the drain-ack
		// stop-pending handler above, which owns the state=draining population
		// outright and continues before this point. What reaches here is the
		// population that handler leaves behind: a seat that drain-acked into
		// state=drained and then never closed, plus the asleep/awake shapes the
		// state heal decays it into. Such a drain has no exit of its own — the
		// bead stays open, an open bead owns its session_name, and a pool slot
		// cannot route around its own name, so the template falls to zero seats
		// until someone kills the pane by hand. See
		// retirePoolSlotAtDrainDeadline for the gates.
		if fold, retired := retirePoolSlotAtDrainDeadline(cityPath, cfg, sp, store, sw, info, tp.TemplateName, tp.Hints.ProcessNames, storeQueryPartial, reconcileOpts.deferSessionClosesOnBoot, clk, rec, dt, stderr); retired {
			tick.apply(id, fold)
			tick.markClosed(id)
			continue
		}

		// Skip beads with unrecognized states. This enables forward-compatible
		// rollback: a newer gc version's states, and this binary's own parked
		// rows it does not manage (archived, closing, a draining without its
		// drain-ack reason), are ignored rather than crashing the reconciler. An
		// interrupted close of this binary's own (a close code left on an open
		// row when the status Close was lost) is finished first instead, or
		// rolled back to asleep when its gate now refuses it, and the next tick
		// takes the asleep row (finishInterruptedClose). The skip is a throttled,
		// durable session.unknown_state signal (folded onto the tick snapshot).
		if !isKnownStateInfo(info) {
			if gate, ok := interruptedCloseGate(info); ok {
				fold, closed := finishInterruptedClose(cityPath, store, sw, sp, cfg, dt, info, gate, storeQueryPartial, reconcileOpts.deferSessionClosesOnBoot, trace, clk, stderr)
				if closed {
					tick.markClosed(id)
					continue
				}
				if fold != nil {
					tick.apply(id, fold)
					continue
				}
			}
			if fold := emitSessionUnknownStateDiagnostic(store, info, snapshot, rec, clk, stderr); fold != nil {
				tick.apply(id, fold)
			}
			if trace != nil {
				trace.RecordDecision(TraceSiteReconcilerUnknownState, TraceReasonUnknownStateSkipped, TraceOutcomeSkipped, info.Template, info.SessionNameMetadata, traceRecordPayload{
					"state": info.MetadataState,
				})
			}
			continue
		}
		// Back in a known state: drop any stale unknown-state throttle markers so a
		// later recurrence of the same unrecognized value is signaled afresh rather
		// than suppressed as "same state as last tick" (no-op when unmarked).
		if fold := clearSessionUnknownStateMarkers(store, info, snapshot, stderr); fold != nil {
			tick.apply(id, fold)
		}

		// Orphan/suspended: bead exists but not in desired state.
		// Handle BEFORE heal/stability to avoid false crash detection —
		// a running session that leaves the desired set is not a crash.
		if !desired {
			providerAlive, livenessErr := workerSessionTargetRunningWithConfig(cityPath, store, sp, cfg, id)
			if livenessErr != nil {
				// A configured named spec is positive control-plane evidence even
				// while runtime state is unknown. Reset its consecutive-absence
				// window, but leave persisted lifecycle state untouched.
				if preserveConfiguredNamedSessionBeadInfo(info, cfg, cityName) {
					dt.clearSuspendDeferral(id)
				}
				fmt.Fprintf(stderr, "session reconciler: skipping close of '%s': liveness observation failed: %v\n", name, livenessErr) //nolint:errcheck
				if committedReset || info.RestartRequested == "true" {
					trace.RecordDecision(TraceSiteReconcilerRestart, "liveness_error", TraceOutcomeDeferred, info.Template, name, nil)
				}
				continue
			}
			// Run this before configured named-session preservation. A stale
			// state=creating bead with an expired pending-create lease would
			// otherwise stay open and keep holding its alias forever.
			//
			// The pure decision reads in this block route through the top-of-loop
			// `info`: this is the pre-heal region, and the only mutations reachable
			// here (checkRateLimitStability on its hit/err path, and
			// attemptRollbackPendingCreate) each `continue`, so control only falls
			// through to the next read on the unmutated bead — `info` stays
			// byte-identical. workerSessionTargetRunningWithConfig above reads by ID,
			// not the bead pointer, so it does not mutate either. The two mutations
			// keep the raw *session pointer they write through.
			if !storeQueryPartial && !providerAlive && shouldRollbackPendingCreateInfo(info) {
				var startupTimeout time.Duration
				if cfg != nil {
					startupTimeout = cfg.Session.StartupTimeoutDuration()
				}
				if pendingCreateLeaseExpiredForRollbackInfo(info, clk, startupTimeout) {
					template := normalizedSessionTemplateInfo(info, cfg)
					if template == "" {
						template = info.Template
					}
					if livenessErr != nil {
						// Fail CLOSED: providerAlive=false here is "observation
						// unavailable", not "confirmed dead". Rolling back this
						// pending-create bead when its session may still be alive on a
						// transient tmux/store blip would orphan it (#3872-family). The
						// level-triggered loop re-observes next tick; skip the
						// destructive rollback for now.
						fmt.Fprintf(stderr, "session reconciler: skipping pending-create rollback of '%s': liveness observation failed: %v\n", name, livenessErr) //nolint:errcheck
						if trace != nil {
							trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonCode("pending_create_lease_expired"), TraceOutcomeSkippedLivenessError, template, name, traceRecordPayload{
								"liveness_error": livenessErr.Error(),
							})
						}
						continue
					}
					peek := cachedSessionPeek(cityPath, store, sp, cfg, id, nil)
					// info == infoByID[id] here (pre-heal region; every reachable
					// mutation continues), so the write-returns-Info result advances the
					// snapshot identically (Step 6d write-returns-Info, group 1).
					rlNext, rateLimitHit, rateLimitErr := checkRateLimitStability(info, cfg, providerAlive, dt, sessFront, clk, peek)
					if rateLimitHit || rateLimitErr != nil {
						tick.set(id, rlNext)
						continue
					}
					clearClaim := configuredNamedSessionBeadHasSpecInfo(info, cfg, cityName)
					// Fold the rollback's mirrored metadata onto the snapshot (Step 6d
					// write-returns-Info; no Closed change — store-only close).
					// Pre-pass-masked (STEP6-PREPASS-AUDIT group 2).
					tick.apply(id, attemptRollbackPendingCreate(infoByID[id], template, name, "pending_create_lease_expired", "lease expired and no live runtime", clearClaim))
					continue
				}
			}
			// Still pre-heal: the preserve-named + failed-create-close decision
			// reads below reuse the top-of-loop `info` with no re-derive. This read
			// runs on an unmutated bead (the rollback block above only mutates on
			// its `continue` paths). The one mutation reachable further down —
			// checkRateLimitStability (~1433) — writes only state/sleep/health/
			// quarantine keys, never template/agent_name/alias, so the template
			// trace read on its hit/err path stays byte-identical against `info`;
			// and the failed-create-close reads are reached only when it took its
			// non-mutating (false,nil) return (any mutation sets hit/err → continue).
			// The two trace-payload reads (pending_create_claim, state) read the typed
			// snapshot: Info.PendingCreateClaimMetadata (the verbatim raw-string mirror,
			// Step 6a) and Info.MetadataState (Step 5a).
			preserveNamed := preserveConfiguredNamedSessionBeadInfo(info, cfg, cityName)
			// #3630: the configured spec is present this tick — reset any
			// suspend-drain confirmation window so a later genuine removal still
			// gets the full confirmation buffer.
			if preserveNamed {
				dt.clearSuspendDeferral(id)
			}
			var (
				preservedTP  TemplateParams
				preserveErr  error
				rateLimitHit bool
				rateLimitErr error
				rlNextNamed  sessionpkg.Info
			)
			if preserveNamed {
				// Feed the preserve template resolver from the live mid-tick
				// infoByID snapshot in topo (orderedIDs) order (front-door
				// Step 4/5e), not the raw `orderedBeads` working set. Byte-identical
				// today (every pre-call close still writes raw Status in lockstep,
				// so membership matches) and forward-correct once that lockstep
				// drops. The only reachable snapshot read is OpenInfos().
				preservedInfos := make([]sessionpkg.Info, len(orderedIDs))
				for k := range orderedIDs {
					preservedInfos[k] = infoByID[orderedIDs[k]]
				}
				var preservedInfo sessionpkg.Info
				preservedTP, preservedInfo, preserveErr = resolvePreservedConfiguredNamedSessionTemplate(cityPath, cityName, cfg, sp, store, dispatchSources.namedStamp, preservedInfos, info, clk, stderr)
				// The resolver may have durably cleared a stale trigger stamp
				// (bindNamedSessionTriggerBead, gascity#4373). Advance the snapshot
				// with the post-write Info (Step 6d, group 1) so the rest of this
				// tick — including checkRateLimitStability's fold just below —
				// reads the cleared cluster instead of re-persisting the stamp.
				// info == infoByID[id] here (pre-heal), so both advance together.
				info = tick.set(id, preservedInfo)
				if preserveErr == nil {
					obs, obsErr := workerObserveSessionTargetWithRuntimeHintsWithConfig(cityPath, store, sp, cfg, id, preservedTP.Hints.ProcessNames)
					if obsErr != nil {
						fmt.Fprintf(stderr, "session reconciler: skipping preserved named lifecycle reconciliation of '%s': liveness observation failed: %v\n", name, obsErr) //nolint:errcheck
						continue
					}
					peek := cachedSessionPeek(cityPath, store, sp, cfg, id, preservedTP.Hints.ProcessNames)
					rlNextNamed, rateLimitHit, rateLimitErr = checkRateLimitStability(info, cfg, obs.Alive, dt, sessFront, clk, peek)
				}
			}
			if rateLimitHit || rateLimitErr != nil {
				if trace != nil {
					template := normalizedSessionTemplateInfo(info, cfg)
					if template == "" {
						template = info.Template
					}
					result := TraceOutcomeHeld
					if rateLimitErr != nil {
						result = TraceOutcomeHoldDeferred
					}
					trace.RecordDecision(TraceSiteReconcilerPreserveConfiguredNamed, TraceReasonRateLimit, result, template, name, traceRecordPayload{
						"provider_alive": providerAlive,
					})
				}
				// Advance the snapshot with the write-returns-Info result (Step 6d,
				// group 1). info == infoByID[id] here (pre-heal), so this is the
				// same advance the former fold produced.
				tick.set(id, rlNextNamed)
				continue
			}
			if isFailedCreateSessionInfo(info) {
				template := normalizedSessionTemplateInfo(info, cfg)
				if template == "" {
					template = info.Template
				}
				if pendingCreateSessionStillLeasedInfo(info, cfg, clk) {
					if trace != nil {
						trace.RecordDecision(TraceSiteReconcilerPendingCreatePreserved, TraceReasonPendingCreate, TraceOutcomeKeptOpen, template, name, traceRecordPayload{
							"pending_create_claim": strings.TrimSpace(infoByID[id].PendingCreateClaimMetadata),
							"provider_alive":       providerAlive,
							"state":                infoByID[id].MetadataState,
						})
					}
					continue
				}
				if !providerAlive {
					if livenessErr != nil {
						// Fail CLOSED: providerAlive=false here is "observation
						// unavailable", not "confirmed dead". Closing this
						// failed-create bead when its session may still be alive on a
						// transient tmux/store blip would orphan it (#3872-family). The
						// level-triggered loop re-observes next tick; skip the
						// destructive close for now.
						fmt.Fprintf(stderr, "session reconciler: skipping failed-create close of '%s': liveness observation failed: %v\n", name, livenessErr) //nolint:errcheck
						if trace != nil {
							trace.RecordDecision(TraceSiteReconcilerCloseFailedCreate, TraceReasonCode(sessionpkg.StateFailedCreate), TraceOutcomeSkippedLivenessError, template, name, traceRecordPayload{
								"liveness_error": livenessErr.Error(),
							})
						}
						continue
					}
					if storeQueryPartial || reconcileOpts.deferSessionClosesOnBoot {
						if trace != nil {
							trace.RecordDecision(TraceSiteReconcilerCloseFailedCreate, TraceReasonCode(sessionpkg.StateFailedCreate), TraceOutcomeSkipped, template, name, traceRecordPayload{
								"store_query_partial":          storeQueryPartial,
								"defer_session_closes_on_boot": reconcileOpts.deferSessionClosesOnBoot,
							})
						}
						continue
					}
					closedFailedCreate := releaseRowOwnedRuntimeLeased(cityPath, store, infoByID[id], sp, stderr, standingRowRuntimeHold(dt, stderr, id, clk.Now())) &&
						closeSeat(store, sw, infoByID[id], closeWhy{reason: string(sessionpkg.StateFailedCreate), gate: closeGated}, clk.Now().UTC(), stderr)
					if closedFailedCreate {
						// Reflect the in-memory close on the snapshot: the cross-session
						// min-floor scan (below) reads Info.Closed off infoByID, so a
						// session closed this tick must not still count as open in its
						// pool. This is a store-only close — closeFailedCreateBead stamps
						// its ClosePatch on the store — and the snapshot refresh is MarkClosed
						// (Closed=true, State=""), the write-returns-Info status-close half of
						// the Step-6d front-door cutover. Guarded by
						// TestReconcileSessionBeads_MinFloorCountReflectsMidTickClose.
						tick.markClosed(id)
					}
					if trace != nil {
						outcome := TraceOutcomeClosed
						if !closedFailedCreate {
							// Same refusal as the orphan close below: the guard keeps a
							// bead that still holds open assigned work, so "closed" would
							// be a lie for as long as the seat stays wedged (ga-jrnou).
							outcome = TraceOutcomeNoChange
						}
						trace.RecordDecision(TraceSiteReconcilerCloseFailedCreate, TraceReasonCode(sessionpkg.StateFailedCreate), outcome, template, name, nil)
					}
					continue
				}
			}
			// A client's create still starting its runtime keeps the row as the
			// create wrote it. The heal below would read the not-yet-started runtime
			// as missing and reset the continuation (session_key,
			// started_config_hash, continuation_reset_pending), which the create's
			// start confirmation does not restore. A preserved named session keeps
			// its own precedence below.
			if !preserveNamed && manualCreateStartInFlightAt(infoByID[id], clk.Now(), startupTimeout) && pendingCreateSessionStillLeasedInfo(infoByID[id], cfg, clk) {
				template := normalizedSessionTemplateInfo(infoByID[id], cfg)
				if template == "" {
					template = infoByID[id].Template
				}
				if trace != nil {
					trace.RecordDecision(TraceSiteReconcilerPendingCreatePreserved, TraceReasonPendingCreate, TraceOutcomeKeptOpen, template, name, traceRecordPayload{
						"pending_create_claim":    strings.TrimSpace(infoByID[id].PendingCreateClaimMetadata),
						"manual_create_in_flight": true,
						"provider_alive":          providerAlive,
						"state":                   infoByID[id].MetadataState,
					})
				}
				continue
			}
			// Heal state using provider liveness, not agent membership.
			// rollbackAvailable mirrors the rollback gate at line ~639: when
			// storeQueryPartial=true the formal rollback is deferred, so the
			// heal path must also preserve pending_create_claim to avoid a
			// half-applied rollback that races the next complete tick.
			stateBeforeHeal := strings.TrimSpace(infoByID[id].MetadataState)
			pendingCreateStartedAtBeforeHeal := strings.TrimSpace(infoByID[id].PendingCreateStartedAt)
			lastWokeAtBeforeHeal := strings.TrimSpace(infoByID[id].LastWokeAt)
			healBatch, healErr := healStateWithRollbackInfo(infoByID[id], healAlive.alive(infoByID[id], name, nil, providerAlive), livenessErr == nil, sessFront, clk, startupTimeout, !storeQueryPartial)
			if healErr != nil {
				fmt.Fprintf(stderr, "healState: SetMetadataBatch %s: %v\n", id, healErr) //nolint:errcheck
				continue
			}
			traceHealClearedPendingCreateLeaseInfo(
				trace,
				infoByID[id],
				cfg,
				"",
				name,
				stateBeforeHeal,
				pendingCreateStartedAtBeforeHeal,
				lastWokeAtBeforeHeal,
				providerAlive,
				healBatch,
			)
			// Post-heal refresh: healStateWithRollbackInfo (above) persists healBatch
			// via sessFront.ApplyPatch and returns it, but does NOT mirror onto the raw
			// *session bead (WI-6 R3 dropped the raw-bead mirror). The top-of-loop
			// `info` (from the snapshot at loop entry) is now stale for this switch, and
			// nothing updates the raw bead post-heal — so this write-returns-Info fold
			// (Step 6d) is the ONLY same-tick source of the healed state.
			// healStateWithRollbackInfo returns exactly the batch it persisted, and nil
			// when it healed nothing (ApplyPatch(nil) is a no-op). infoByID[id]
			// is coherent here: the top-of-loop snapshot entry, unmutated on the path
			// that reaches the heal (the pre-heal checkRateLimitStability/rollback/
			// failed-create-close sites all `continue`). The trace call above takes
			// the bead by value (cannot mutate), and Go switch cases do not fall
			// through, so both the preserveNamed body and the
			// pendingCreateSessionStillLeasedInfo guard/body below read the same
			// post-heal snapshot. This fold is LOAD-BEARING: the
			// pendingCreateSessionStillLeasedInfo guard below reads the healed
			// MetadataState off infoPostHeal, and the downstream zombie refresh is
			// ApplyPatch(terminalErrBatch) — a no-op when there is no terminal error —
			// so the healed state must reach that guard (and the post-zombie rollback
			// read on the preserveNamed fall-through) through this fold alone. Guarded
			// by TestReconcileSessionBeads_HealStateReflectedOnSnapshot.
			tick.apply(id, healBatch)
			infoPostHeal := infoByID[id]
			switch {
			case preserveNamed:
				template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
				if template == "" {
					template = infoPostHeal.Template
				}
				switch {
				case preserveErr != nil:
					fmt.Fprintf(stderr, "session reconciler: resolve preserved named session %s: %v\n", name, preserveErr) //nolint:errcheck
				default:
					tp = preservedTP
					desired = true
				}
				if trace != nil {
					outcome := TraceOutcomeResolutionFailed
					if desired {
						outcome = TraceOutcomeKeptOpen
					}
					trace.RecordDecision(TraceSiteReconcilerPreserveConfiguredNamed, TraceReasonPreserve, outcome, template, name, traceRecordPayload{
						"provider_alive": providerAlive,
						"degraded":       preserveErr != nil,
					})
				}
			case pendingCreateSessionStillLeasedInfo(infoPostHeal, cfg, clk):
				template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
				if template == "" {
					template = infoPostHeal.Template
				}
				if trace != nil {
					trace.RecordDecision(TraceSiteReconcilerPendingCreatePreserved, TraceReasonPendingCreate, TraceOutcomeKeptOpen, template, name, traceRecordPayload{
						"pending_create_claim": strings.TrimSpace(infoByID[id].PendingCreateClaimMetadata),
						"provider_alive":       providerAlive,
						"state":                infoByID[id].MetadataState,
					})
				}
				continue
			default:
				if dops != nil {
					if acked, _ := dops.isDrainAcked(name); acked {
						// gc-hz0nu: every drain-acked decision below depends on the
						// store-derived desired-state / assigned-work view. During a
						// partial store query (transient Dolt failure) that view is
						// incomplete, so an ack minted from it cannot be trusted to
						// mean "orphaned". Defer the whole decision until the store is
						// healthy — the same protection the plain drain path applies
						// just below. Stopping a live session here on degraded data is
						// what killed coordinator sessions on 2026-06-09.
						if storeQueryPartial {
							logDrainSkip(dt, stdout, id, fmt.Sprintf("Skipping drain-ack stop for '%s': store query partial (transient failure)", name), clk.Now())
							if trace != nil {
								template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
								if template == "" {
									template = infoPostHeal.Template
								}
								trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonStoreQueryPartial, TraceOutcomeDeferred, template, name, traceRecordPayload{
									"store_query_partial": true,
									"provider_alive":      providerAlive,
								})
							}
							continue
						}
						ackReason := assignedWorkDrainCancelReasonInfo(infoPostHeal, sp, dt, name)
						hasAssignedWork, assignedErr := sessionHasAwakeAssignedWorkForReachableStore(sw, infoByID[id])
						if assignedErr != nil {
							fmt.Fprintf(stderr, "session reconciler: checking assigned work for drain-acked %s: %v\n", name, assignedErr) //nolint:errcheck
							hasAssignedWork = true
						}
						// Live-claim cancel lens: the assigned-work guard above matches
						// assignee spellings against a cached view, so an out-of-process
						// `gc hook --claim` can be invisible to it. A reconciler-owned
						// "orphaned" drain of a pool worker that holds a live claim is a
						// false verdict — cancel it rather than stopping the worker.
						if providerAlive && !hasAssignedWork && orphanedDrainInFlightInfo(infoPostHeal, sp, dt, name) &&
							liveClaimVetoApplies(cityPath, cfg, infoPostHeal, suspState) {
							if vetoed, claimID := liveClaimVeto(cityPath, cfg, store, sw, infoPostHeal, dt, name, "orphaned", stdout, stderr); vetoed &&
								cancelOrphanedDrainForLiveClaimInfo(infoPostHeal, sp, dt, name) {
								_ = dops.clearDrain(name)
								template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
								if template == "" {
									template = infoPostHeal.Template
								}
								fmt.Fprintf(stdout, "Canceled drain-acked session '%s' (live claim %s)\n", name, claimID) //nolint:errcheck
								if trace != nil {
									trace.RecordDecision(TraceSiteDrainCancel, TraceReasonOrphaned, TraceOutcomeCancel, template, name, traceRecordPayload{
										"live_claim": claimID,
									})
								}
								continue
							}
						}
						if providerAlive && hasAssignedWork {
							if cancelSessionDrainForAssignedWorkInfo(infoPostHeal, sp, dt) ||
								cancelRecoveredDrainForAssignedWorkInfo(infoPostHeal, sp, name) {
								_ = dops.clearDrain(name)
								template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
								if template == "" {
									template = infoPostHeal.Template
								}
								fmt.Fprintf(stdout, "Canceled drain-acked session '%s' (assigned work)\n", name) //nolint:errcheck
								if trace != nil {
									trace.RecordDecision(TraceSiteDrainCancel, TraceReasonCode(ackReason), TraceOutcomeCancelAssignedWork, template, name, nil)
								}
								continue
							}
						}
						if providerAlive {
							template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
							if template == "" {
								template = infoPostHeal.Template
							}
							// Min-floor twin of the assigned-work cancel above (sc-j27j0d):
							// honoring a self-initiated ack here would drop the template
							// below min_active_sessions, and min_fill would immediately boot
							// a replacement that acks again. Keep the floor seat warm instead.
							if cancelSelfInitiatedDrainAckAtMinFloor(infoByID, cfg, dops, sp, dt, template, name, id, stderr) {
								fmt.Fprintf(stdout, "Canceled drain-acked session '%s' (min_active_sessions floor)\n", name) //nolint:errcheck
								if trace != nil {
									trace.RecordDecision(TraceSiteDrainCancel, TraceReasonMinFloorIdleWorker, TraceOutcomeCancelMinFloor, template, name, nil)
								}
								continue
							}
							if updated, stop, ok := markDrainAckStopPending(legacyAct{cityPath: cityPath, store: store, sp: sp, cfg: cfg, stderr: stderr}, infoByID[id], dops, dt, clk); ok {
								// markDrainAckStopPending persisted the stop-pending transition and
								// returned the folded snapshot Info (write-returns-Info, Step 6d) —
								// assign it directly. Cross-session isDrainAckStopPendingInfo reader.
								// Pre-pass-masked (STEP6-PREPASS-AUDIT group 3).
								tick.set(id, updated)
								clearDrainTrackerForStopPending(id, dt)
								// The stop executes against the decision the mark landed on.
								queueDrainAckAsyncStop(cityPath, store, sp, cfg, stop, name, tp.Hints.ProcessNames, asyncStopTracker, dt, stderr)
								if trace != nil {
									trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonOrphaned, TraceOutcomeStopPending, template, name, nil)
								}
							}
							continue
						}
						template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
						if template == "" {
							template = infoPostHeal.Template
						}
						if livenessErr != nil {
							// Fail CLOSED: providerAlive=false here is "observation
							// unavailable", not "confirmed dead". Finalizing (closing)
							// this drain-acked session when its runtime may still be
							// alive on a transient tmux/store blip would orphan it
							// (#3872-family). The level-triggered loop re-observes next
							// tick; skip the destructive finalize for now.
							fmt.Fprintf(stderr, "session reconciler: skipping drain-ack finalize of '%s': liveness observation failed: %v\n", name, livenessErr) //nolint:errcheck
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonOrphaned, TraceOutcomeSkippedLivenessError, template, name, traceRecordPayload{
									"liveness_error": livenessErr.Error(),
								})
							}
							continue
						}
						result := finalizeDrainAckStoppedSession(
							cityPath, cfg, store, sw, infoByID[id], template,
							!configuredNames[name], dops, dt, clk, rec, stderr,
						)
						// finalizeDrainAckStoppedSession may close the bead in memory; fold
						// that close onto the snapshot so the cross-session min-floor scan
						// stays coherent (write-returns-Info, Step 6d, replacing the raw
						// refreshSessionInfo re-projection). infoByID[id] holds the
						// coherent post-heal Info (refreshed at the heal above; no *session
						// mutation reaches here on this !providerAlive path).
						tick.applyResult(id, result)
						continue
					}
				}
				if providerAlive {
					// When a store query failed (partial results),
					// skip drain — the session may have work that we
					// couldn't see due to the transient failure.
					// Draining would send Ctrl-C and interrupt the
					// running agent mid-tool-call.
					if storeQueryPartial {
						logDrainSkip(dt, stdout, id, fmt.Sprintf("Skipping drain for '%s': store query partial (transient failure)", name), clk.Now())
						continue
					}
					reason := "orphaned"
					if configuredNames[name] {
						reason = "suspended"
					}
					// The drain ends a live runtime: the wide set, read live (O4).
					hasAssignedWork, assignedErr := sessionHasOpenAssignedWorkInStores(sw, refuseScope(infoByID[id], cfg))
					if assignedErr != nil {
						fmt.Fprintf(stderr, "session reconciler: checking assigned work before %s drain for %s: %v\n", reason, name, assignedErr) //nolint:errcheck
						continue
					}
					if hasAssignedWork {
						if trace != nil {
							template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
							if template == "" {
								template = infoPostHeal.Template
							}
							trace.RecordDecision(TraceSiteReconcilerOrphaned, TraceReasonCode(reason), TraceOutcomeKeptOpen, template, name, traceRecordPayload{
								"store_query_partial": storeQueryPartial,
								"provider_alive":      providerAlive,
								"live_assigned_work":  true,
							})
						}
						logDrainSkip(dt, stdout, id, fmt.Sprintf("Skipping drain for '%s': live assigned work found", name), clk.Now())
						continue
					}
					// Live-claim veto (sessionOwnsLiveClaim): a pool worker that
					// claimed its step out of process is invisible to the cached
					// demand and to the assignee-spelling guard above for up to a
					// cache-reconcile interval. Never start an orphaned drain of a
					// session that still holds its claim, and cancel one already in
					// flight (the claim may have become visible only after the drain
					// began). Config removal and suspension are not vetoed
					// (liveClaimVetoApplies).
					if reason == "orphaned" && liveClaimVetoApplies(cityPath, cfg, infoPostHeal, suspState) {
						if vetoed, claimID := liveClaimVeto(cityPath, cfg, store, sw, infoPostHeal, dt, name, reason, stdout, stderr); vetoed {
							drainCanceled := cancelOrphanedDrainForLiveClaimInfo(infoPostHeal, sp, dt, name)
							if trace != nil {
								template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
								if template == "" {
									template = infoPostHeal.Template
								}
								trace.RecordDecision(TraceSiteReconcilerOrphaned, TraceReasonCode(reason), TraceOutcomeKeptOpen, template, name, traceRecordPayload{
									"provider_alive": providerAlive,
									"live_claim":     claimID,
									"drain_canceled": drainCanceled,
								})
							}
							continue
						}
					}
					// #3630: a LIVE named session reaches this drain only because
					// its configured spec is absent this tick (preserve did not fire
					// above) and it has no live assigned work. A namedSessionSpecs
					// enumeration collapse during boot can drop a spec for a single
					// tick and restore it on the next; draining the live runtime
					// respawns it fresh and loses in-session context. Suspend-class
					// drains are revertible, so require namedSuspendConfirmTicks
					// consecutive confirming ticks before draining. The counter is
					// cleared above once the spec reappears. Scoped to live sessions:
					// a dead bead with no spec still releases its alias immediately
					// (ga-ue1r).
					if isNamedSessionInfo(infoPostHeal) {
						if n := dt.bumpSuspendDeferral(id); n < namedSuspendConfirmTicks {
							if trace != nil {
								template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
								if template == "" {
									template = infoPostHeal.Template
								}
								trace.RecordDecision(TraceSiteReconcilerOrphaned, TraceReasonCode(reason), TraceOutcomeDeferredConfirm, template, name, traceRecordPayload{
									"confirm_ticks":    n,
									"confirm_required": namedSuspendConfirmTicks,
									"provider_alive":   providerAlive,
								})
							}
							fmt.Fprintf(stdout, "Deferring drain for named session '%s': awaiting spec-absence confirmation (%d/%d) — transient enumeration-collapse guard (#3630)\n", name, n, namedSuspendConfirmTicks) //nolint:errcheck
							continue
						}
					}
					// INC-003: defer the drain begin while the row was woken within
					// wakeUndesiredGrace, unless an operator suspended it (city,
					// rig, agent or session); the drain trace then names the cause.
					// A drain already tracked is left to run (beginSessionDrainInfo
					// would no-op), so no grace is logged or traced for it.
					inGrace := dt.get(id) == nil && wakeGracePreservesUndesiredRow(infoPostHeal, clk.Now())
					suspendCause := ""
					if inGrace {
						suspendCause = operatorSuspendCause(cfg, cityPath, infoPostHeal, suspState)
					}
					if inGrace && suspendCause == "" {
						if trace != nil {
							template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
							if template == "" {
								template = infoPostHeal.Template
							}
							trace.RecordDecision(TraceSiteReconcilerOrphaned, TraceReasonUndesiredWakeGrace, TraceOutcomeDeferred, template, name, traceRecordPayload{
								"drain_reason":   reason,
								"last_woke_at":   strings.TrimSpace(infoPostHeal.LastWokeAt),
								"grace_s":        int(wakeUndesiredGrace / time.Second),
								"provider_alive": providerAlive,
							})
						}
						logDrainSkip(dt, stdout, id, fmt.Sprintf("Skipping %s drain for '%s': woken within the %s undesired-wake grace", reason, name, wakeUndesiredGrace), clk.Now())
						continue
					}
					if beginSessionDrainInfo(infoPostHeal, sp, dt, reason, clk, defaultDrainTimeout) {
						if trace != nil {
							template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
							if template == "" {
								template = infoPostHeal.Template
							}
							payload := traceRecordPayload{
								"store_query_partial": storeQueryPartial,
								"provider_alive":      providerAlive,
							}
							if suspendCause != "" {
								payload["suspend_cause"] = suspendCause
							}
							trace.RecordDecision(TraceSiteReconcilerOrphaned, TraceReasonCode(reason), TraceOutcomeDrain, template, name, payload)
						}
						fmt.Fprintf(stdout, "Draining session '%s': %s\n", name, reason) //nolint:errcheck
					}
				} else {
					// Not running and not desired — close the bead.
					reason := "orphaned"
					if configuredNames[name] {
						reason = "suspended"
					}
					template := normalizedSessionTemplateInfo(infoPostHeal, cfg)
					if template == "" {
						template = infoPostHeal.Template
					}
					if livenessErr != nil {
						// Fail CLOSED: the runtime liveness probe errored, so
						// providerAlive=false is "observation unavailable", not
						// "confirmed dead". Closing here would orphan a bead whose
						// session may still be alive on a transient tmux/store blip
						// (#3872-family). The level-triggered loop re-observes next
						// tick; skip the destructive close for now. (The plain Ctrl-C
						// drain path above is unaffected — it only runs when
						// providerAlive. The other !providerAlive destructive paths in
						// this block — pending-create rollback, failed-create close, and
						// drain-ack finalize — carry the same fail-closed guard.)
						fmt.Fprintf(stderr, "session reconciler: skipping close of '%s': liveness observation failed: %v\n", name, livenessErr) //nolint:errcheck
						if trace != nil {
							trace.RecordDecision(TraceSiteReconcilerCloseOrphan, TraceReasonCode(reason), TraceOutcomeSkippedLivenessError, template, name, traceRecordPayload{
								"liveness_error": livenessErr.Error(),
							})
						}
						continue
					}
					if storeQueryPartial || reconcileOpts.deferSessionClosesOnBoot {
						if trace != nil {
							trace.RecordDecision(TraceSiteReconcilerCloseOrphan, TraceReasonCode(reason), TraceOutcomeSkipped, template, name, traceRecordPayload{
								"store_query_partial":          storeQueryPartial,
								"defer_session_closes_on_boot": reconcileOpts.deferSessionClosesOnBoot,
							})
						}
						continue
					}
					// ga-n2d Gap B: a process-dead bead squatting a configured
					// named-session runtime name without being that identity's
					// canonical owner is a phantom. The guarded close below
					// refuses it because work is assigned to the squatted
					// identity — but that work belongs to the configured
					// identity, not this dead bead, so closing frees the runtime
					// name and a fresh canonical bead re-adopts the work and
					// respawns (restart-free). Healthy asleep canonical sessions
					// are preserved upstream and excluded by the predicate.
					if identity, ok := recyclableDeadConfiguredNamePhantomInfo(infoByID[id], cfg, cityName); ok {
						// The work belongs to the configured identity, not this
						// dead bead. Preserve both forms a claim can carry
						// (namedSessionAssigneeMatchesSpec): the qualified
						// identity and its runtime session name — exactly the
						// forms namedWorkReady needs intact to re-materialize
						// the canonical bead. Under the default (empty)
						// session_template the two coincide; a template that
						// prefixes the city makes them diverge.
						preserve := []string{identity}
						if rn := config.NamedSessionRuntimeName(cityName, cfg.Workspace, identity); rn != "" && rn != identity {
							preserve = append(preserve, rn)
						}
						if closeSeat(store, sw, infoByID[id], closeWhy{reason: reason, gate: closeReleasing, preserve: preserve}, clk.Now().UTC(), stderr) {
							tick.markClosed(id)
							fmt.Fprintf(stdout, "Recycled dead named-session phantom '%s' (squats configured identity %q; process gone)\n", name, identity) //nolint:errcheck
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerRecycleNamedPhantom, TraceReasonCode(reason), TraceOutcomeRecycled, template, name, traceRecordPayload{
									"identity": identity,
								})
							}
						}
						continue
					}
					// An undesired pool row's close keeps an operator's suspend
					// (closeFreeSlot, §12.2 #27); any other row's closes as legacy's.
					gate := closeGated
					if isPoolManagedSessionInfo(infoByID[id]) {
						gate = closeFreeSlot
					}
					closed, cause := closeSeatFor(store, sw, infoByID[id], closeWhy{reason: reason, gate: gate}, clk.Now().UTC(), stderr)
					// An operator's suspend keeps the seat whole: its claims are
					// not released, nor is it closed through the releasing gate.
					if !closed && reason == "orphaned" && cause != causeKeepsSlot {
						// The guard refused because the seat still holds work. Nothing
						// else can resolve that: the wake path is blocked on the orphaned
						// base state and releaseOrphanedPoolAssignments skips work whose
						// seat's session bead is still open. This site has already
						// confirmed the runtime is observably dead (livenessErr == nil
						// above, and this is the not-running branch), so it owns the
						// tie-break — release, then close (ga-jrnou).
						//
						// Restricted to "orphaned": a "suspended" seat is configured and
						// merely scaled down, so its work stays put for its return.
						if released := releaseConfirmedOrphanSessionWork(cfg, sw.Legs().workStore(), sw.Legs().rigs, assignedWorkBeads, orphanReleaseStores, infoByID[id]); len(released) > 0 {
							emitDeadAssigneeReopenedEvents(rec, assignedWorkBeads, released, clk.Now().UTC())
						}
						closed = closeSeat(store, sw, infoByID[id], closeWhy{reason: reason, gate: gate}, clk.Now().UTC(), stderr)
						// What the release kept for want of a lane does not keep the
						// seat (O5, revised): its agent is gone, the claims stay on the
						// closed row, and the cascade alerts. A claim a lane serves (one
						// moved, or detached and alive) still blocks.
						if !closed && onlyStrandedWork(sw, infoByID[id]) {
							closed = closeSeat(store, sw, infoByID[id], closeWhy{reason: reason, gate: closeReleasing}, clk.Now().UTC(), stderr)
						}
					}
					if closed {
						// Keep the snapshot's Info.Closed in step with the in-memory
						// close so the cross-session min-floor scan does not count this
						// orphan. Store-only close (closeBead/closeFailedCreateBead stamp
						// the ClosePatch on the store), so the snapshot refresh is
						// MarkClosed (Closed=true, State="") — the write-returns-Info
						// status-close half of the Step-6d cutover. The heal refresh above
						// already synced this entry, so MarkClosed folds onto a coherent
						// pre-close Info. Guarded by
						// TestReconcileSessionBeads_MinFloorCountReflectsMidTickCloseOrphan.
						tick.markClosed(id)
					}
					if trace != nil {
						outcome := TraceOutcomeClosed
						if !closed {
							// The reachable-store guard refused — the seat still holds
							// open assigned work. Reporting "closed" for a bead that is
							// still open sends `gc trace` investigations the wrong way
							// for as long as the seat stays wedged (ga-jrnou).
							outcome = TraceOutcomeNoChange
						}
						var payload traceRecordPayload
						if assignedWorkStoresMisaligned {
							payload = traceRecordPayload{
								"assigned_work_stores_misaligned": true,
								"assigned_work_bead_cnt":          len(assignedWorkBeads),
								"assigned_work_store_cnt":         len(reconcileOpts.assignedWorkStores),
							}
						}
						trace.RecordDecision(TraceSiteReconcilerCloseOrphan, TraceReasonCode(reason), outcome, template, name, payload)
					}
				}
				continue
			}
		}

		// Liveness includes zombie detection: tmux session exists AND
		// the expected child process is alive (when ProcessNames configured).
		// The desired-session fast path only needs running/alive; attachment
		// and activity are probed by the narrower branches that use them.
		running, alive, livenessErr := observeRuntimeProviderLiveness(sp, name, tp.Hints.ProcessNames)
		if livenessErr != nil {
			fmt.Fprintf(stderr, "session reconciler: skipping lifecycle reconciliation of '%s': liveness observation failed: %v\n", name, livenessErr) //nolint:errcheck
			if committedReset || info.RestartRequested == "true" {
				trace.RecordDecision(TraceSiteReconcilerRestart, "liveness_error", TraceOutcomeDeferred, info.Template, name, nil)
			}
			continue
		}
		peek := cachedSessionPeek(cityPath, store, sp, cfg, id, tp.Hints.ProcessNames)
		if running && !alive {
			// Warm the peek before recordResetStallIfDue may evict the stale
			// runtime below: cachedSessionPeek is lazy, and a capture-pane
			// against a killed tmux session errors, which would silently skip
			// the zombie forensics, the crash event, and both
			// checkRateLimitStability call sites on the eviction tick.
			// Successful peeks are cached, so every consumer below (all of
			// which use rateLimitPeekLines) is served from this one read —
			// no extra capture in a branch that already peeks.
			_, _ = peek(rateLimitPeekLines)
		}
		recordResetStallIfDue(cityPath, store, sp, cfg, infoByID[id], tp.TemplateName, name, running, alive, startupTimeout, clk.Now().UTC(), dt, rec, stderr, trace)

		// Zombie capture: session exists but process dead — grab scrollback for forensics.
		// markProviderTerminalError persists + folds its write onto the snapshot in one
		// step (write-returns-Info); on a persist error or empty reason it returns the
		// snapshot Info unchanged, so this assignment is a no-op exactly when the raw
		// bead was left untouched.
		if running && !alive {
			if output, err := peek(rateLimitPeekLines); err == nil && output != "" {
				if reason := runtime.ProviderTerminalErrorReason(output); reason != "" {
					markInfo, markErr := markProviderTerminalError(infoByID[id], sessFront, clk, reason)
					if markErr != nil {
						fmt.Fprintf(stderr, "session reconciler: marking terminal provider error for %s: %v\n", name, markErr) //nolint:errcheck
					}
					tick.set(id, markInfo)
					// WI-6 R3: the two transitional W6 lockstep mirrors are gone. Every
					// same-tick reader of the zombie mark's state/sleep_reason/lease keys
					// (heal, the awake-scan sleep resolvers, recoverRunningPendingCreate)
					// now reads the coherent infoByID snapshot this fold advanced, so no
					// raw-bead mirror is needed.
					if trace != nil {
						trace.RecordDecision(TraceSiteReconcilerTerminalProviderError, TraceReasonCode(reason), TraceOutcomeUnhealthy, tp.TemplateName, name, traceRecordPayload{
							"session_bead_id": id,
						})
					}
				}
				// Dedup: mark once per zombie episode (markZombieCrash returns
				// false on every tick after the first, until clearZombieCrash
				// below observes the session alive again). Without this, a
				// wedged zombie fires session.crashed on every ~30s reconciler
				// tick indefinitely — 299 events over 5.3h in #5355, each
				// carrying the raw pane dump.
				if !runtime.ContainsProviderRateLimitScreen(output) && dt.markZombieCrash(id) {
					rec.Record(events.Event{
						Type:    events.SessionCrashed,
						Actor:   "gc",
						Subject: tp.DisplayName(),
						Message: truncateCrashPaneOutput(output, crashEventPaneOutputMaxLines),
						Payload: api.SessionLifecyclePayloadJSON(id, tp.TemplateName, "zombie process"),
					})
					telemetry.RecordAgentCrash(context.Background(), tp.DisplayName(), output)
				}
			}
		} else {
			dt.clearZombieCrash(id)
		}
		// The snapshot is already current after the zombie-capture block:
		// markProviderTerminalError advanced infoByID[id] in place via
		// write-returns-Info (its only same-tick session write on the paths that reach
		// here — a no-op when it wrote nothing). infoByID[id] is coherent here:
		// only two path shapes arrive — the desired fast path (mutates nothing but the
		// drain tracker via recordResetStallIfDue, which takes the coherent Info
		// snapshot), and the ONE non-continue arm of the `if !desired` block (the
		// post-heal `case preserveNamed:`, which sets local tp/desired + a trace only
		// and was heal-folded just above). The alive-gated read just below never sees a
		// markProviderTerminalError write (it runs only under `running && !alive`,
		// mutually exclusive with `alive`); the !alive rollback reads run on the current
		// snapshot, and the further mutations between them sit on `continue` paths
		// (attemptRollbackPendingCreate; checkRateLimitStability on hit), so
		// infoPostZombie stays byte-identical throughout. Guarded by
		// TestReconcileSessionBeads_ZombieTerminalErrorReflectedOnSnapshot.
		infoPostZombie := infoByID[id]
		// A row its start committed active is no pending create, whatever its
		// claim says: the rollback's fence refuses it (rollbackable), so a
		// rollback decided here never lands, and deferring or holding one
		// would skip the row's drain-ack, idle and drift handling on every
		// tick. Its claim is the residue of a commit that stopped part way,
		// which the pass clears below: recoverRunningPendingCreate does, or a
		// drain-ack's stop-pending mark. Until then heal leaves the row
		// active, so a clear that waits for the runtime lease keeps the row
		// out of this rollback on the next tick too.
		if alive && shouldRollbackPendingCreateInfo(infoPostZombie) && rollbackable(infoPostZombie) {
			identity := readPendingCreateIdentity(infoPostZombie, name, sp)
			switch identity.attribution() {
			case pendingCreateRuntimeForeign:
				detail := "live runtime belongs to another session"
				if identity.otherEpochOfThisSession() {
					// The live runtime is this session's own earlier or later
					// incarnation: held while its work is in flight, re-decided
					// every tick, and rolled back like any other incarnation's
					// once none is left or it exits.
					if holdsOverLiveIncarnation(sw, infoPostZombie, identity, name, tp.TemplateName, dt, stderr, trace, clk.Now()) {
						continue
					}
					detail = "a live incarnation of this session holds no in-progress work"
				}
				live, leaseErr := ownStartNotLive, error(nil)
				if identity.unstamped() {
					live, leaseErr = pendingCreateOwnStartLive(store, cityPath, infoPostZombie, clk.Now(), startupTimeout)
				}
				if leaseErr != nil {
					// Fail closed: a lease that cannot be verified may be a
					// live start's, so the row is held, and the hold is said
					// once per row per episode.
					logStandingCondition(dt, stderr, id, "lease_unverifiable.pending_create_rollback", fmt.Sprintf(
						"session reconciler: WARNING: holding pending create %s open: its runtime lease cannot be verified (%v); the rollback waits until the lease reads free", name, leaseErr), clk.Now())
				}
				if live != ownStartNotLive {
					// A runtime with no identity at all reads foreign, but
					// while this row's own start is live it is most likely
					// that start's box: a remote runtime lists the name before
					// Start returns, and one without a metadata store never
					// carries identity. Rolling back here frees the name
					// while the start may still be creating the box: for most
					// rows without a stop, and the late start then finds its
					// row closed and cannot attribute the box either; for a
					// row that owns its name (releaseRowOwnedRuntime) the
					// teardown can land before the create does. Either way the
					// box runs with no row. The start's commit settles the row;
					// once the window and the lease are over, the rollback
					// below tears a row-owned box down before it closes.
					// The deferral is recorded under the wake pair, not the
					// rollback reason, so a normal start arms no auto-trace.
					// The line names why, one standing condition per reason,
					// so a hold that moves from the window to the lease says so.
					// An unverifiable lease has said it already, in the WARNING.
					kind, why := "start_in_flight.pending_create_rollback", "its start is in flight"
					if live == ownStartLeaseHeld {
						kind, why = "start_lease_held.pending_create_rollback", "its start holds the runtime lease"
					}
					if live != ownStartLeaseUnverifiable {
						logStandingCondition(dt, stderr, id, kind, fmt.Sprintf(
							"session reconciler: pending-create rollback of %s deferred: %s and the live runtime carries no identity yet", name, why), clk.Now())
					}
					if trace != nil {
						trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonWake, TraceOutcomeStartInFlight, tp.TemplateName, name, traceRecordPayload{
							"session_bead_id": id,
							"attribution":     "start_in_flight",
							"lease":           string(live),
						})
					}
					continue
				}
				// Fold the rollback's mirrored metadata onto the snapshot (Step 6d;
				// no Closed change — store-only close). STEP6-PREPASS-AUDIT group 2.
				tick.apply(id, attemptRollbackPendingCreate(infoByID[id], tp.TemplateName, name, "pending_create_rollback", detail, false))
				continue
			case pendingCreateRuntimeUnknown:
				// The live runtime may be this create's own, and the rollback
				// stops a row-owned runtime by name, so neither roll back
				// nor adopt it. Once it dies the lease-expired rollback below
				// applies; while it lives this re-attributes every tick.
				logStandingCondition(dt, stderr, id, "attribution_unknown.pending_create_rollback", fmt.Sprintf(
					"session reconciler: pending-create rollback of %s deferred: live runtime identity could not be read (attribution_unknown)", name), clk.Now())
				if trace != nil {
					trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonPendingCreateRollback, TraceOutcomeDeferred, tp.TemplateName, name, traceRecordPayload{
						"session_bead_id": id,
						"attribution":     "unknown",
					})
				}
				continue
			}
		}
		// Desired-branch counterpart to pendingCreateSessionStillLeasedInfo: a
		// session bead in the desired set with pending_create_claim=true but
		// no live runtime AND no active lease is stuck. Without this rollback,
		// the bead lives forever holding its alias, blocking new spawn
		// attempts ("alias already belongs to gm-XXXX") for any session whose
		// template still has demand. Rolling back closes the dead bead so the
		// next reconciler tick can allocate a fresh slot under the same alias.
		// capacityHeld keeps the same tick's heal from undoing the hold: a
		// held row must stay a claimed pending create.
		capacityHeld := false
		if !alive && shouldRollbackPendingCreateInfo(infoPostZombie) {
			var startupTimeout time.Duration
			if cfg != nil {
				startupTimeout = cfg.Session.StartupTimeoutDuration()
			}
			expired := pendingCreateLeaseExpiredForRollbackInfo(infoPostZombie, clk, startupTimeout)
			// A never-started (or capacity-refused) row waits in the queue
			// while its endpoint refuses starts, and for a fresh window after
			// it recovers, instead of rolling back and being recreated.
			if expired && strings.TrimSpace(infoPostZombie.LastWokeAt) == "" {
				if endpoint := resolvedEndpointKey(tp, infoPostZombie); capacityGuard.HoldsPendingCreate(endpoint) {
					expired = false
					capacityHeld = true
					if trace != nil {
						_, st := capacityGuard.Eligible(endpoint)
						trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonEndpointCapacityOpen, TraceOutcomeDeferred, tp.TemplateName, name, traceRecordPayload{
							"endpoint": string(endpoint),
							"state":    st.State.String(),
						})
					}
				} else {
					expired, capacityHeld = deferralMemo.holdPendingCreate(infoPostZombie, expired, capacityHeld, clk, stderr, trace, tp.TemplateName, name)
				}
			}
			if expired {
				// infoPostZombie == infoByID[id] here, so the write-returns-Info
				// result advances the snapshot identically (Step 6d, group 1).
				rlNext, rateLimitHit, rateLimitErr := checkRateLimitStability(infoPostZombie, cfg, alive, dt, sessFront, clk, peek)
				if rateLimitHit || rateLimitErr != nil {
					tick.set(id, rlNext)
					continue
				}
				// Fold the rollback's mirrored metadata onto the snapshot (Step 6d;
				// no Closed change — store-only close). STEP6-PREPASS-AUDIT group 2.
				tick.apply(id, attemptRollbackPendingCreate(infoByID[id], tp.TemplateName, name, "pending_create_lease_expired", "lease expired and no live runtime", false))
				continue
			}
		}

		runtimeRunning := running || alive

		// A reset handoff remains pending until the replacement starts. Only
		// a live old runtime needs stopping. Passive resets have no stamp.
		resetLive := alive && committedReset && !infoByID[id].PendingCreateClaim
		tmuxRequested := false
		if runtimeRunning && dops != nil {
			var err error
			tmuxRequested, err = dops.isRestartRequested(name)
			if err != nil && !runtime.IsSessionGone(err) {
				trace.RecordDecision(TraceSiteReconcilerRestart, "restart_read_failed", TraceOutcomeDeferred, tp.TemplateName, name, nil)
			}
		}
		clearedStaleAck := false
		restartPending := tmuxRequested || infoByID[id].RestartRequested == "true" || resetLive

		// A stale controller ack cannot consume an independent restart.
		// A current ack still owns the stop, even after the agent exits.
		if dops != nil {
			if acked, _ := dops.isDrainAcked(name); acked {
				ackReason, reconcilerOwnedAck := reconcilerDrainAckMatchesSessionInfo(infoByID[id], sp, name)
				switch {
				case !alive && staleOrLegacyDrainAckBeforeStartInfo(infoByID[id], sp, name):
					_ = clearReconcilerDrainAckMetadata(sp, name)
				case staleReconcilerDrainAckInfo(infoByID[id], sp, name),
					reconcilerOwnedAck && userHoldDrainReleased(ackReason, infoByID[id]):
					_ = clearReconcilerDrainAckMetadata(sp, name)
					reason := TraceReasonStaleGeneration
					if reconcilerOwnedAck {
						reason = TraceReasonCode(ackReason)
						telemetry.RecordDrainTransition(context.Background(), name, ackReason, "cancel")
					}
					if reconcilerOwnedAck || restartPending {
						_ = dops.clearDrain(name)
						if dt != nil {
							clearDrainTrackerForStopPending(id, dt)
						}
					}
					trace.RecordDecision(TraceSiteReconcilerDrainAck, reason, TraceOutcomeClear, tp.TemplateName, name, nil)
					clearedStaleAck = true
					if !restartPending {
						continue
					}
				default:
					if restartPending {
						trace.RecordDecision(TraceSiteReconcilerRestart, "drain_ack_pending", TraceOutcomeDeferred, tp.TemplateName, name, nil)
					}
					// gc-kkgak: a reconciler-owned drain ack is minted from the
					// desired-state / assigned-work view. During a partial store
					// query that view is unreliable, so defer the reconciler-owned
					// cancel/stop decision until the store is healthy — same
					// rationale as gc-hz0nu's orphan branch. Agent-sourced handoff
					// acks are not reconciler-owned and fall through to stop
					// promptly: their intent is explicit, not derived from the store.
					if reconcilerOwnedAck && storeQueryPartial {
						logDrainSkip(dt, stdout, id, fmt.Sprintf("Skipping reconciler drain-ack stop for '%s': store query partial (transient failure)", name), clk.Now())
						if trace != nil {
							trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonStoreQueryPartial, TraceOutcomeDeferred, tp.TemplateName, name, traceRecordPayload{
								"store_query_partial":  true,
								"reconciler_owned_ack": true,
							})
						}
						continue
					}
					if alive && reconcilerOwnedAck && ackReason == idleRespawnDrainReason {
						unsafe, unsafeReason, unsafeErr := idleRespawnAckUnsafeToStop(
							cityPath, cfg, store, sw, infoByID[id], sp, dt, name,
						)
						if unsafe {
							if unsafeErr != nil {
								fmt.Fprintf(stderr, "session reconciler: canceling idle-respawn stop for %s after revalidation failure: %v\n", name, unsafeErr) //nolint:errcheck
							}
							_ = clearReconcilerDrainAckMetadata(sp, name)
							_ = dops.clearDrain(name)
							if dt != nil {
								dt.clearIdleProbe(id)
								dt.remove(id)
							}
							telemetry.RecordDrainTransition(context.Background(), name, ackReason, "cancel")
							if trace != nil {
								fields := traceRecordPayload{"revalidation_reason": unsafeReason}
								if unsafeErr != nil {
									fields["error"] = unsafeErr.Error()
								}
								trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonCode(ackReason), TraceOutcomeCancelReconcilerAck, tp.TemplateName, name, fields)
							}
							continue
						}
					}
					if reconcilerOwnedAck && assignedWorkDrainReasonCancelable(ackReason) {
						hasAssignedWork, assignedErr := sessionHasAwakeAssignedWorkForReachableStore(sw, infoByID[id])
						if assignedErr != nil {
							fmt.Fprintf(stderr, "session reconciler: checking assigned work for drain-acked %s: %v\n", name, assignedErr) //nolint:errcheck
							hasAssignedWork = true
						}
						// Live-claim cancel lens for a reconciler-owned orphaned ack
						// (see the not-desired arm): a live claim the cached guard
						// cannot see still cancels the drain.
						if alive && !hasAssignedWork && liveClaimDrainReasonCancelable(ackReason) &&
							liveClaimVetoApplies(cityPath, cfg, infoByID[id], suspState) {
							hasAssignedWork, _ = liveClaimVeto(cityPath, cfg, store, sw, infoByID[id], dt, name, ackReason, stdout, stderr)
						}
						if alive && hasAssignedWork &&
							(cancelSessionDrainForAssignedWorkInfo(infoByID[id], sp, dt) || cancelRecoveredDrainForAssignedWorkInfo(infoByID[id], sp, name)) {
							_ = dops.clearDrain(name)
							if trace != nil {
								trace.RecordDecision(TraceSiteDrainCancel, TraceReasonCode(ackReason), TraceOutcomeCancelAssignedWork, tp.TemplateName, name, nil)
							}
							continue
						}
					}
					configDriftAck := reconcilerOwnedAck && ackReason == "config-drift"
					if !configDriftAck && dt != nil {
						if ds := dt.get(id); ds != nil && ds.ackSet && ds.reason == "config-drift" {
							configDriftAck = true
						}
					}
					if configDriftAck {
						driftKey := sessionConfigDriftKey(infoByID[id], cfg, tp)
						attached, attachErr := sessionAttachedForConfigDrift(id, sp, cityPath, store, cfg, name)
						if attachErr != nil {
							fmt.Fprintf(stderr, "session reconciler: observing config-drift attachment for %s: %v\n", name, attachErr) //nolint:errcheck
							if errors.Is(attachErr, runtime.ErrRuntimeUnavailable) {
								if trace != nil {
									trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonConfigDriftAttachmentError, TraceOutcomeSkippedLivenessError, tp.TemplateName, name, traceRecordPayload{
										"error": attachErr.Error(),
									})
								}
								continue
							}
							drainCancelled := cancelSessionConfigDriftDrainInfo(infoByID[id], sp, dt)
							if !drainCancelled {
								_ = clearReconcilerDrainAckMetadata(sp, name)
							}
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonConfigDriftAttachmentError, TraceOutcomeCancelReconcilerAck, tp.TemplateName, name, traceRecordPayload{
									"drain_canceled": drainCancelled,
									"error":          attachErr.Error(),
								})
							}
							continue
						}
						if attached {
							if driftKey != "" {
								if err := recordSessionAttachedConfigDriftDeferral(infoByID[id], sessFront, clk, driftKey); err != nil {
									fmt.Fprintf(stderr, "session reconciler: recording attached config-drift deferral for %s: %v\n", name, err) //nolint:errcheck
								}
							}
							drainCancelled := cancelSessionConfigDriftDrainInfo(infoByID[id], sp, dt)
							if !drainCancelled {
								_ = clearReconcilerDrainAckMetadata(sp, name)
							}
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonConfigDriftAttached, TraceOutcomeCancelReconcilerAck, tp.TemplateName, name, traceRecordPayload{
									"drain_canceled": drainCancelled,
								})
							}
							continue
						}
						if driftKey != "" && recentlyDeferredSessionAttachedConfigDrift(infoByID[id], clk, driftKey) {
							drainCancelled := cancelSessionConfigDriftDrainInfo(infoByID[id], sp, dt)
							if !drainCancelled {
								_ = clearReconcilerDrainAckMetadata(sp, name)
							}
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonConfigDriftRecentlyAttached, TraceOutcomeCancelReconcilerAck, tp.TemplateName, name, traceRecordPayload{
									"drain_canceled": drainCancelled,
								})
							}
							continue
						}
						// Re-check the live-assigned-work guard that gated the drift
						// drain's begin, here at the commit point. The begin read an idle
						// session, but the drain then spends ticks (begin, deferred ack,
						// this stop) with the session row still awake, and the claim fence
						// in `gc hook --claim` refuses only a row already marked draining.
						// A claim that landed in that window would otherwise be stopped
						// mid-work and re-served only after a restart. Abandon the drain
						// instead: the drift check re-detects the drift each tick and
						// defers it until the work completes. A failed probe fails closed
						// (keep the session running), the verdict the drift check's own
						// guard reaches.
						if alive {
							hasAssignedWork, assignedErr := configDriftSeatHasLiveWork(sw, infoByID[id])
							if assignedErr != nil {
								fmt.Fprintf(stderr, "session reconciler: checking assigned work before config-drift drain-ack stop for %s: %v\n", name, assignedErr) //nolint:errcheck
								hasAssignedWork = true
							}
							if hasAssignedWork {
								drainCancelled := cancelSessionConfigDriftDrainInfo(infoByID[id], sp, dt)
								if !drainCancelled {
									_ = clearReconcilerDrainAckMetadata(sp, name)
								}
								logDrainSkip(dt, stdout, id, fmt.Sprintf("Abandoning config-drift drain for '%s': live assigned work found", name), clk.Now())
								if trace != nil {
									trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonConfigDrift, TraceOutcomeCancelReconcilerAck, tp.TemplateName, name, traceRecordPayload{
										"active_reason":  "live_assigned_work",
										"drain_canceled": drainCancelled,
									})
								}
								continue
							}
						}
					}
					// Only a live runtime can raise an interaction: a dead or zombie
					// target's failed probe must not cancel the drain it acked.
					if alive {
						if hold := pendingInteractionHoldInfo(infoByID[id], sp, name, clk); hold != pendingInteractionNo &&
							(cancelReconcilerAckedDrainInfo(infoByID[id], sp, dt) || cancelRecoveredReconcilerAckedDrainInfo(infoByID[id], sp, name)) {
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerDrainAck, pendingHoldTraceReason(hold), TraceOutcomeCancelReconcilerAck, tp.TemplateName, name, nil)
							}
							continue
						}
					}
					// Min-floor twin of the assigned-work cancel above (sc-j27j0d). This
					// is the arm the measured refinery loop ran through: reason
					// "acknowledged", outcome stop_pending, once per boot. It sits after
					// the config-drift and pending-interaction arms so a drain that must
					// be honored has already been handled and returned.
					if alive && cancelSelfInitiatedDrainAckAtMinFloor(infoByID, cfg, dops, sp, dt, tp.TemplateName, name, id, stderr) {
						fmt.Fprintf(stdout, "Canceled drain-acked session '%s' (min_active_sessions floor)\n", name) //nolint:errcheck
						if trace != nil {
							trace.RecordDecision(TraceSiteDrainCancel, TraceReasonMinFloorIdleWorker, TraceOutcomeCancelMinFloor, tp.TemplateName, name, nil)
						}
						continue
					}
					if alive {
						if updated, stop, ok := markDrainAckStopPending(legacyAct{cityPath: cityPath, store: store, sp: sp, cfg: cfg, stderr: stderr}, infoByID[id], dops, dt, clk); ok {
							if configDriftAck {
								if reverted, abandoned := abandonConfigDriftStopPendingOnClaim(store, sp, dt, sw, infoByID[id], updated, stop, name, stderr); abandoned {
									tick.set(id, reverted)
									logDrainSkip(dt, stdout, id, fmt.Sprintf("Abandoning config-drift drain for '%s': work claimed before the drain was visible", name), clk.Now())
									if trace != nil {
										trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonConfigDrift, TraceOutcomeCancelReconcilerAck, tp.TemplateName, name, traceRecordPayload{
											"active_reason": "live_assigned_work_after_mark",
										})
									}
									continue
								}
							}
							// markDrainAckStopPending persisted + folded the stop-pending
							// transition (write-returns-Info, Step 6d) — assign the returned Info,
							// same as the orphan-arm site above (STEP6-PREPASS-AUDIT group 3).
							tick.set(id, updated)
							clearDrainTrackerForStopPending(id, dt)
							// The stop executes against the decision the mark landed on.
							queueDrainAckAsyncStop(cityPath, store, sp, cfg, stop, name, tp.Hints.ProcessNames, asyncStopTracker, dt, stderr)
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerDrainAck, TraceReasonAcknowledged, TraceOutcomeStopPending, tp.TemplateName, name, nil)
							}
						}
						continue
					}
					finalizeDT := dt
					if reconcilerOwnedAck {
						finalizeDT = nil
					}
					result := finalizeDrainAckStoppedSession(
						cityPath, cfg, store, sw, infoByID[id], tp.TemplateName,
						isPoolManagedSessionInfo(infoByID[id]),
						dops, finalizeDT,
						clk, rec, stderr,
					)
					// finalizeDrainAckStoppedSession may close the bead in memory; fold
					// that close onto the snapshot so the cross-session min-floor scan
					// stays coherent (write-returns-Info, Step 6d, replacing the raw
					// refreshSessionInfo re-projection). infoByID[id] holds the
					// coherent post-zombie Info (refreshed above; no *session mutation
					// reaches here on this !alive fall-through path).
					tick.applyResult(id, result)
					continue
				}
			}
		}

		// Progress-aware recycle (ADR-0013 Amendment A1, move 3b): a desired,
		// alive session that has stopped progressing has likely parked (e.g. its
		// turn ended on a provider auth error) and will not self-recover. Opt-in
		// via [session] progress_stall_timeout; disabled (zero) by default, so
		// this is a no-op unless a city sets a threshold above its agents'
		// longest legitimate alive-idle period. The cheap time check gates the
		// store/health queries so they run only for the rare already-stalled
		// session. Set the restart_requested marker and let the block below
		// perform the fresh-restart handoff.
		claimlessThreshold := cfg.Session.ProgressStallTimeoutDuration()
		claimHolderThreshold := cfg.Session.ClaimHolderStallTimeoutDuration()
		if gateThreshold := minPositiveDuration(claimlessThreshold, claimHolderThreshold); gateThreshold > 0 && alive && sessionActivityReportable(sp, name) {
			lastActivity, lastActivityErr := sp.GetLastActivity(name)
			if lastActivityErr != nil {
				fmt.Fprintf(stderr, "session reconciler: reading last activity before progress-stall recycle for %s: %v\n", name, lastActivityErr) //nolint:errcheck
			}
			lastActivity = contentAwareLastActivity(it, name, infoByID[id].Provider, infoByID[id].Transport, sp, lastActivity, clk.Now())
			if lastActivityErr == nil && !lastActivity.IsZero() && clk.Now().Sub(lastActivity) > gateThreshold {
				exempt := pendingInteractionKeepsAwakeInfo(infoByID[id], sp, name, clk) ||
					pendingCreateStartInFlightInfo(infoByID[id], clk, startupTimeout)
				// A pinned configured named session is never stopped on a
				// recycler restart request: the restart-request guard below
				// clears the marker and ends the tick for it. Requesting one
				// anyway repeats that on every tick the session stays idle, and
				// each of those ticks ends before the config-drift gate, so a
				// pending drift is neither logged nor recorded as deferred.
				pinned := !exempt && pinnedConfiguredNamedSessionKillProtected(infoByID[id])
				if pinned && trace != nil {
					trace.RecordDecision(TraceSiteReconcilerProgressStallExempt, TraceReasonPinned, TraceOutcomeExempt, tp.TemplateName, name, nil)
				}
				// Attachment is read for a pinned session too: the dialog
				// dismissal types into it. Dismissing a dialog is lossless where
				// the recycle below is not, and it recovers claim-holders and
				// pinned sessions the recycle never touches, so it runs ahead of
				// the claim and health gates.
				if !exempt {
					attached, attachErr := sessionAttachedForConfigDrift(id, sp, cityPath, store, cfg, name)
					exempt = tick.attachedOrDialogDismissed(ctx, id, attached, attachErr, sp, sessFront, name, tp, rec, stderr)
				}
				exempt = exempt || pinned
				// Min-floor idle workers are legitimately unclaimed: they hold no
				// bead because they are waiting for routed work to arrive, not
				// because they parked on an error. That exemption applies only to
				// the claim-less recycler: a city that opts into claim-holder
				// recovery must still look up a floor worker's claim before it can
				// decide whether it is really idle.
				floorExempt := false
				if !exempt && cfg != nil {
					if cfgAgent := findAgentByTemplate(cfg, tp.TemplateName); cfgAgent != nil {
						minFloor := cfgAgent.EffectiveMinActiveSessions()
						if minFloor > 0 {
							openInPool := openPoolSessionCountForTemplate(infoByID, cfg, tp.TemplateName)
							if isMinFloorIdleWorker(minFloor, openInPool) {
								floorExempt = true
								if trace != nil {
									trace.RecordDecision(TraceSiteReconcilerProgressStallExempt, TraceReasonMinFloorIdleWorker, TraceOutcomeExempt, tp.TemplateName, name, traceRecordPayload{
										"pool_min":  minFloor,
										"pool_open": openInPool,
									})
								}
							}
						}
					}
				}
				holdsClaim := false
				claimKnown := true
				if !exempt && (!floorExempt || claimHolderThreshold > 0) {
					has, err := sessionHasInProgressAssignedWorkForConfig(sw, infoByID[id])
					if err != nil {
						// Fail safe: an unreadable claim check must not recycle a
						// session that may hold in-progress work. Mirrors the drain
						// guards elsewhere (they skip the destructive action on a
						// claim-check error rather than assume the session is idle).
						fmt.Fprintf(stderr, "session reconciler: checking assigned work before progress-stall recycle for %s: %v\n", name, err) //nolint:errcheck
						holdsClaim = true
						claimKnown = false
					} else {
						holdsClaim = has
					}
				}
				providerHealthy := true
				if !exempt && (!floorExempt || holdsClaim) && tp.ResolvedProvider != nil {
					// Reuse the per-tick provider-health snapshot (#2962). Gate 1
					// (provider RED) takes precedence: never recycle a session whose
					// provider is red. Evaluate this for claim-holders too so they are
					// never restarted into a known-dead provider. Fail-open — an
					// absent/stale registry is treated as healthy.
					if h, present := phSnap.check(tp.ResolvedProvider.Name); present {
						providerHealthy = h
					}
				}
				// Idle on_demand seats with no demand are legitimately unclaimed:
				// the on-demand:running override (compute_awake_set.go) keeps them
				// alive by design until their own idle_timeout drains them.
				// Recycling one here commits a reset whose reset-pending arm
				// re-wakes it with no demand on the very next tick — an indefinite
				// fresh-wake loop (ga-lqcr3x). Scoped to the claim-less recycler
				// only, same as the min-floor exemption above: a seat with any
				// demand is still recycled and re-woken exactly as today.
				onDemandIdleExempt := false
				exemptReason := TraceReasonOnDemandIdleNoDemand
				if !exempt && !floorExempt && !holdsClaim && namedSessionModeInfo(infoByID[id]) == "on_demand" {
					identity := namedSessionIdentityInfo(infoByID[id])
					demand := namedSessionDemand[identity] || namedRoutedDemand[identity] ||
						workSet[tp.TemplateName] || poolDesired[tp.TemplateName] > 0 || readyWaitSet[id]
					if !demand {
						hasOpen, openErr := sessionHasOpenAssignedWorkForConfigInfo(sw, infoByID[id])
						if openErr != nil {
							// Fail safe: an unreadable open-work check must not recycle
							// a session that may hold assigned work. Mirrors the
							// attachment and claim-check guards above — skip the
							// destructive action on error rather than assume the seat
							// is idle.
							fmt.Fprintf(stderr, "session reconciler: checking open assigned work before progress-stall recycle for %s: %v\n", name, openErr) //nolint:errcheck
							onDemandIdleExempt = true
							exemptReason = TraceReasonOpenWorkCheckError
						} else {
							onDemandIdleExempt = !hasOpen
						}
					}
					if onDemandIdleExempt && trace != nil {
						trace.RecordDecision(TraceSiteReconcilerProgressStallExempt, exemptReason, TraceOutcomeExempt, tp.TemplateName, name, nil)
					}
				}
				if sessionProgressStalled(claimlessThreshold, holdsClaim, providerHealthy, exempt || floorExempt || onDemandIdleExempt, lastActivity, clk.Now()) {
					// Record the restart request on the typed snapshot only. This
					// marker is decision-state consumed by the restart-request block
					// below (which reads Info.RestartRequested off infoByID) and never
					// read off the raw session bead — not by the start-execution path —
					// so Step 5c dropped its raw session.Metadata mirror. The consume
					// clears it on the snapshot (else #2574 re-fires a phantom second
					// restart). The base is coherent here (the zombie fold synced
					// infoByID and every intervening mutating block `continue`s).
					tick.apply(id, sessionpkg.MetadataPatch{"restart_requested": "true"})
					fmt.Fprintf(stderr, "session reconciler: %s progress-stalled (no progress for >%s, no open claim, provider healthy); requesting fresh restart\n", name, claimlessThreshold) //nolint:errcheck
				}
				if claimKnown && sessionClaimHolderStalled(claimHolderThreshold, holdsClaim, providerHealthy, exempt, lastActivity, clk.Now()) {
					// A confirmed holder can wedge mid-work on a provider condition it
					// will not self-clear. This remains opt-in and uses a separate,
					// more conservative timeout because it interrupts in-progress work.
					tick.apply(id, sessionpkg.MetadataPatch{"restart_requested": "true"})
					fmt.Fprintf(stderr, "session reconciler: %s claim-holder-stalled (holds a claim but no progress for >%s, provider healthy, last activity %s); requesting fresh restart\n", name, claimHolderThreshold, lastActivity.UTC().Format(time.RFC3339)) //nolint:errcheck
				}
			} else {
				tick.set(id, resetDialogDismissAttemptsOnProgress(sessFront, infoByID[id], lastActivity, lastActivityErr, stderr))
			}
		}

		// Restart-requested: agent asked for a fresh session
		// (gc runtime request-restart / gc handoff). This runs after
		// drain-ack handling, but before autonomous rate-limit,
		// stability, and churn gates so an explicit operator/model reset
		// is not swallowed by crash heuristics. Use provider-session
		// liveness (running), not process liveness (alive), so a zombie
		// tmux/container session is still stopped before the next wake.
		{
			beadRequested := infoByID[id].RestartRequested == "true"
			if restartPending || beadRequested {
				// A pinned configured named session is an operator-declared
				// critical conversation (for example, the mayor). Do not let
				// collateral reconciler restart flags (progress-stall, stale
				// runtime metadata, or other non-explicit requests) abruptly
				// kill it. Explicit controller resets set
				// continuation_reset_pending through SessionHandle.Reset and
				// still proceed so planned graceful recycle remains possible.
				explicitControllerReset := strings.TrimSpace(infoByID[id].ContinuationResetPending) == "true"
				if runtimeRunning && pinnedConfiguredNamedSessionKillProtected(infoByID[id]) && !explicitControllerReset {
					if tmuxRequested && dops != nil {
						if err := dops.clearRestartRequested(name); err != nil && !runtime.IsSessionGone(err) {
							fmt.Fprintf(stderr, "session reconciler: clearing deferred restart-requested marker for pinned named session %s (bead %s): %v\n", name, id, err) //nolint:errcheck
						}
					}
					if beadRequested {
						// applyStore: the clear is persisted and folded in one call, and
						// the fold correctly does not advance past a rejected write —
						// this entry is not read again this tick (we continue below).
						tick.applyStore(id, sessFront, sessionpkg.MetadataPatch{"restart_requested": ""})
					}
					fmt.Fprintf(stderr, "session reconciler: skipping abrupt restart-requested kill for pinned named session %s (bead %s)\n", name, id) //nolint:errcheck
					trace.RecordDecision(TraceSiteReconcilerRestart, "pinned", TraceOutcomeDeferred, tp.TemplateName, name, nil)
					continue
				}
				if runtimeRunning {
					if err := controllerKillSessionRow(cityPath, store, sp, cfg, infoByID[id]); err != nil {
						fmt.Fprintf(stderr, "session reconciler: stopping restart-requested %s: %v\n", name, err) //nolint:errcheck
						trace.RecordDecision(TraceSiteReconcilerRestart, "restart_stop_failed", TraceOutcomeDeferred, tp.TemplateName, name, nil)
						continue
					}
					// The kill is a fact whether or not the handoff below lands:
					// record it here, before any later step can continue past it.
					rec.Record(events.Event{
						Type:      events.SessionStopped,
						Actor:     "gc",
						Subject:   tp.DisplayName(),
						Message:   "restart requested: stopped live session",
						SessionID: id,
					})
				}
				if identity := namedSessionIdentityInfo(infoByID[id]); identity != "" {
					if err := resetSessionCircuitBreakerState(store, id, identity, cb); err != nil {
						fmt.Fprintf(stderr, "session reconciler: clearing session circuit breaker for restart-requested %s: %v\n", name, err) //nolint:errcheck
						trace.RecordDecision(TraceSiteReconcilerRestart, "restart_breaker_failed", TraceOutcomeDeferred, tp.TemplateName, name, nil)
						continue
					}
				}
				// Providers that can inject a fresh session ID get a
				// rotated key here so the next wake starts a brand-new
				// conversation. Providers without SessionIDFlag must
				// clear any stored key and wake fresh without resume.
				// Clearing started_config_hash forces firstStart=true in
				// resolveSessionCommand. Clearing last_woke_at masks the
				// intentional death from crash and churn trackers (both
				// check last_woke_at first).
				newSessionKey, hasCapability := freshRestartSessionKeyInfo(tp, infoByID[id])
				batch := sessionpkg.RestartRequestPatch(newSessionKey, clk.Now())
				if hasCapability && newSessionKey == "" {
					batch["session_key"] = ""
				}
				if runtimeRunning {
					// Only when this branch actually killed something: the
					// already-dead fall-through below (the "Runtime was
					// already dead — no kill happened" block) deliberately
					// leaves state untouched so the wake decision below can
					// fire on this same tick (#2345) — forcing "asleep" here
					// would fight that same-tick start. When we did kill a
					// live runtime, record the same fact fix site #1 does:
					// gc must not keep believing a session it just stopped
					// is still awake. See ga-2fpf9z.
					batch["state"] = string(sessionpkg.StateAsleep)
				}
				if err := sessionFrontDoor(store).ApplyPatch(id, batch); err != nil {
					fmt.Fprintf(stderr, "session reconciler: recording restart handoff for %s: %v\n", name, err) //nolint:errcheck
					trace.RecordDecision(TraceSiteReconcilerRestart, "restart_handoff_failed", TraceOutcomeDeferred, tp.TemplateName, name, nil)
					continue
				}
				// Fold the batch onto the snapshot (Step 6d write-returns-Info), so the
				// restart handoff — which CONSUMES the restart_requested marker
				// (RestartRequestPatch sets it to "") and clears started_config_hash /
				// last_woke_at / pending_create_* — clears the marker (and its siblings)
				// on the snapshot the awake scan and the start-execution feed read.
				// Without this a consumed restart_requested would survive on the snapshot
				// and re-fire as a phantom second restart (#2574). Excludes
				// ResetCommittedAtKey: the durable reset marker is for the next tick, and
				// admitting it here would force-wake on-demand sessions without demand
				// (#2345). The former raw session.Metadata coupling mirror is gone (WI-6
				// R4): its only consumer was the start-execution cluster's raw bead
				// pointer, now deleted — the executor reads the captured Info twin, which
				// this fold keeps coherent.
				restartFold := make(sessionpkg.MetadataPatch, len(batch))
				for key, value := range batch {
					if key == sessionpkg.ResetCommittedAtKey {
						continue
					}
					restartFold[key] = value
				}
				tick.apply(id, restartFold)
				if runtimeRunning {
					if tmuxRequested && dops != nil {
						if err := dops.clearRestartRequested(name); err != nil {
							if !runtime.IsSessionGone(err) {
								fmt.Fprintf(stderr, "session reconciler: clearing restart-requested marker for %s (bead %s): %v\n", name, id, err) //nolint:errcheck
							}
						}
					}
					fmt.Fprintf(stdout, "Stopped restart-requested session '%s'\n", name) //nolint:errcheck
					// Offer a same-pass wake only after the provider releases
					// the name. Let the normal wake policy decide demand.
					if isNamedSessionInfo(infoByID[id]) && (clearedStaleAck || committedReset || explicitWakePendingInfo(infoByID[id])) {
						up, live, err := observeRuntimeProviderLiveness(sp, name, tp.Hints.ProcessNames)
						if err != nil || up || live {
							trace.RecordDecision(TraceSiteReconcilerRestart, "runtime_not_released", TraceOutcomeDeferred, tp.TemplateName, name, nil)
						} else {
							tick.apply(id, sessionpkg.MetadataPatch{sessionpkg.ResetCommittedAtKey: batch[sessionpkg.ResetCommittedAtKey]})
							wakeTargets = append(wakeTargets, wakeTarget{info: infoByID[id], tp: tp})
							trace.RecordDecision(TraceSiteReconcilerRestart, TraceReasonWake, TraceOutcomeRestart, tp.TemplateName, name, nil)
						}
					}
					continue
				}
				// Runtime was already dead — no kill happened, no alias
				// release to wait on. Fall through so the wake decision
				// can pick up the freshly cleared metadata and emit a
				// start_candidate on this same tick. See #2345.
			}
		}

		policy := resolveSessionSleepPolicyInfo(infoByID[id], cfg, sp)

		rlNextFwd, rateLimitHit, rateLimitErr := checkRateLimitStability(infoByID[id], cfg, alive, dt, sessFront, clk, peek)
		if rateLimitHit || rateLimitErr != nil {
			// Advance the snapshot with the write-returns-Info result (Step 6d, group 1).
			tick.set(id, rlNextFwd)
			continue // rate-limit hold recorded before state healing resets continuity metadata
		}

		// Heal advisory state metadata.
		stateBeforeHeal := sessionpkg.State(strings.TrimSpace(infoByID[id].MetadataState))
		pendingCreateStartedAtBeforeHeal := strings.TrimSpace(infoByID[id].PendingCreateStartedAt)
		lastWokeAtBeforeHeal := strings.TrimSpace(infoByID[id].LastWokeAt)
		healBatch, healErr := healStateWithRollbackInfo(infoByID[id], healAlive.alive(infoByID[id], name, tp.Hints.ProcessNames, alive), true, sessFront, clk, startupTimeout, !capacityHeld)
		if healErr != nil {
			fmt.Fprintf(stderr, "healState: SetMetadataBatch %s: %v\n", id, healErr) //nolint:errcheck
			continue
		}
		traceHealClearedPendingCreateLeaseInfo(
			trace,
			infoByID[id],
			cfg,
			tp.TemplateName,
			name,
			string(stateBeforeHeal),
			pendingCreateStartedAtBeforeHeal,
			lastWokeAtBeforeHeal,
			alive,
			healBatch,
		)
		// Fold heal#2's batch onto the snapshot (Step 6d write-returns-Info),
		// identical to the heal#1 fold above (~1713): healStateWithRollback returns
		// exactly the batch it mirrored (nil ⇒ ApplyPatch no-op). The base is
		// coherent here — the pre-heal rate-limit gate `continue`s on hit and the
		// restart/drain-ack blocks above either `continue` or self-refresh. This is
		// one of the forward-pass writers the blanket pre-pass still masks; folding it
		// is a prerequisite for that pre-pass's deletion (STEP6-PREPASS-AUDIT group 4).
		tick.apply(id, healBatch)
		if recovered := recoverPendingIdleSleepInfo(infoByID[id], sessFront, running, clk); recovered != nil {
			alive = false
			// Fold the idle-stop-pending recovery sleep onto the snapshot (Step 6d).
			// recoverPendingIdleSleep mirrors SleepPatch(now,"idle") only on this true
			// return; its Info-projected keys are time-independent, so reconstructing
			// the same SleepPatch reproduces the mirror exactly (slept_at /
			// sleep_policy_fingerprint are non-Info). Pre-pass-masked (STEP6-PREPASS-AUDIT
			// group 6).
			tick.apply(id, recovered)
		}
		// Fold detached_at change onto the snapshot (Step 6d write-returns-Info).
		// reconcileDetachedAt returns the {"detached_at": <value>} batch it mirrored,
		// or nil on no-op. Pre-pass-masked (STEP6-PREPASS-AUDIT group 6).
		detachedPatch, detachedErr := reconcileDetachedAtInfo(infoByID[id], store, policy, alive, sp, clk)
		if detachedErr != nil {
			fmt.Fprintf(stderr, "session reconciler: deferring lifecycle for %s after attachment observation failure: %v\n", name, detachedErr) //nolint:errcheck
			continue
		}
		tick.apply(id, detachedPatch)

		// Stability check: detect rapid crash after state healing. Rate-limit
		// detection intentionally ran above before healState.
		// checkStability returns the write-returns-Info result (Step 6d); the input
		// Info unchanged when no stability event was recorded, so the assignment on the
		// true branch is the only snapshot advance. Pre-pass-masked (STEP6-PREPASS-AUDIT group 2).
		if stabInfo, stab := checkStability(infoByID[id], cfg, alive, dt, sessFront, cityPath, clk, nil, launchTranscriptRoots(cfg, tp), rec); stab {
			tick.set(id, stabInfo)
			continue // rapid exit recorded, skip further processing
		}

		// Churn check: detect context exhaustion death spiral.
		// Fires for sessions that survived past stabilityThreshold but
		// died before churnProductivityThreshold — alive long enough to
		// not be a rapid crash, but too short to be productive.
		// Assign checkChurn's write-returns-Info result regardless of the bool —
		// ExitProductiveDeath may clear churn_count (the default rapid-crash path
		// returns the input Info unchanged). Pre-pass-masked (STEP6-PREPASS-AUDIT group 5).
		churnInfo, churn := checkChurn(infoByID[id], cfg, alive, dt, sessFront, cityPath, clk)
		tick.set(id, churnInfo)
		if churn {
			continue // churn recorded, skip further processing
		}

		// Clear wake failures for sessions that have been stable long enough.
		// clearWakeFailures returns the write-returns-Info result (Step 6d); the input
		// Info unchanged when nothing was cleared. Pre-pass-masked (STEP6-PREPASS-AUDIT group 5).
		if alive && stableLongEnoughInfo(infoByID[id], clk) {
			tick.set(id, clearWakeFailures(infoByID[id], sessFront))
			// WI-6 R3: clearWakeFailures folds the quarantined_until clear onto the
			// snapshot, and the same-tick pending-interaction deferrals
			// (pendingInteractionKeepsAwakeInfo at the config-drift drain, max-age kill,
			// and idle kill) read that same snapshot — so a just-cleared quarantine no
			// longer splits from a stale raw bead (the W6 fail-safe drift). No mirror.
		}
		// Clear churn counter for sessions that have been productive.
		// clearChurn returns the write-returns-Info result (Step 6d); the input Info
		// unchanged when churn_count was already absent/zero. Pre-pass-masked (STEP6-PREPASS-AUDIT group 5).
		if alive && productiveLongEnoughInfo(infoByID[id], clk) {
			tick.set(id, clearChurn(infoByID[id], sessFront))
		}
		if alive && shouldRollbackPendingCreateInfo(infoByID[id]) {
			// The heal projects a claimed live row to awake, so awake is a
			// start's post-heal face and is deferred like creating. Active is
			// not: the heal keeps an active row with a claim active, so
			// recovery repairs that partial commit now.
			switch stateBeforeHeal {
			case sessionpkg.StateStartPending, sessionpkg.StateCreating, sessionpkg.StateAwake:
				if pendingCreateStartInFlightInfo(infoByID[id], clk, startupTimeout) {
					if trace != nil {
						trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonPendingCreateRecoveryInFlight, TraceOutcomeDeferred, tp.TemplateName, name, nil)
					}
					continue
				}
			}
			// Fold recoverRunningPendingCreate's batch onto the snapshot (Step 6d
			// write-returns-Info). The batch carries CommitStartedPatch PLUS
			// buildPreparedStart's persisted residue. On BOTH abort paths that residue
			// is folded via pendingCreateResidueFold from the store-coherent
			// post-mutation Info — buildPreparedStart's success return on the
			// commit-failure path, and its error-return partial Info on the
			// build-failure path (WI-6 R4 threads it out so the snapshot matches the
			// store even on a partway abort). It carries the instance_token mint, read
			// by the Phase-2 drain scan (info.InstanceToken via verifiedStop, Step 2b),
			// and the stale-resume started_config_hash clear, read by the forward-pass
			// config-drift gate below (info.StartedConfigHash, Step 5a, #127).
			// STEP6-PREPASS-AUDIT group 7. The other two clearStaleResumeKeyMetadata keys
			// (session_key/continuation_reset_pending) stay unthreaded — neither has a
			// same-tick Info reader whose verdict the residue changes — and self-heal on
			// the next tick's store reload.
			ok, commitBatch := recoverRunningPendingCreate(cityPath, infoByID[id], tp, cfg, store, sp, clk, stderr, trace)
			if !ok {
				fmt.Fprintf(stderr, "session reconciler: recovering pending create %s: metadata repair incomplete\n", name) //nolint:errcheck
			}
			tick.apply(id, commitBatch)
		}

		// driftRestartedInPlace tracks whether the alive-restart branch ran
		// the named-session in-place restart on this tick. Hoisted out of
		// the inner block so the downstream asleep-named-session drift
		// repair block can skip when we just restarted, preventing the
		// preserved resume metadata from being undone before the new
		// process commits.
		driftRestartedInPlace := false
		// Config drift: if alive and config changed, drain for restart.
		// Live-only drift: re-apply session_live without restart.
		// Both drift checks hash tp, so they run only on a desired session.
		// The one undesired row that reaches here is a preserved named
		// session whose template did not resolve this tick (preserveErr
		// above): its tp is zero, and hashing that would read as drift and
		// restart or reset a session whose config never changed.
		if alive && desired {
			template := tp.TemplateName
			if template == "" {
				template = normalizedSessionTemplateInfo(infoByID[id], cfg)
			}
			// Use started_config_hash for drift detection — it records
			// what config the session actually started with. Before it's
			// written (during the startup window), skip the drift check
			// to avoid false-positive drains. Fixes #127.
			storedHash := infoByID[id].StartedConfigHash
			if template != "" && storedHash != "" {
				cfgAgent := findSessionAgentByTemplate(cfg, template)
				if cfgAgent != nil {
					agentCfg := sessionCoreConfigForHashInfo(tp, infoByID[id])
					currentHash := runtime.CoreFingerprint(agentCfg)
					if storedHash != currentHash {
						// Stored hash has no version prefix or carries a
						// different version than the current binary — silently
						// rebaseline the fingerprint fields rather than
						// draining the session. The mismatch is a versioning
						// artifact, not real config drift. See ga-s760 FRs 1-3.
						// A v6 hash is one only for config unchanged since,
						// and leaves the live pair to the next tick's live
						// check.
						if runtime.IsCoreHashArtifact(storedHash, agentCfg) {
							outcome := rebaselineLegacyHashOutcome(storedHash, runtime.PrePolicyCoreFingerprint(agentCfg))
							// Fold the rebaseline patch onto the snapshot (Step 6d write-returns-Info).
							// This site `continue`s, so the fold must run before the continue.
							// Pre-pass-masked (STEP6-PREPASS-AUDIT group 8).
							rebaseBatch, rebaseErr := silentRebaselineSessionHashes(id, sessFront, agentCfg, runtime.IsPrePolicyHash(storedHash))
							if rebaseErr != nil {
								fmt.Fprintf(stderr, "session reconciler: rebaselining legacy hash for %s: %v\n", name, rebaseErr) //nolint:errcheck
							} else {
								fmt.Fprintf(stderr, "rebaselined legacy hash for %s (stored=%s current=%s)\n", name, truncateHashForLog(storedHash), truncateHashForLog(currentHash)) //nolint:errcheck
							}
							tick.apply(id, rebaseBatch)
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerConfigDrift, TraceReasonConfigDrift, outcome, tp.TemplateName, name, traceRecordPayload{
									"stored_hash":  storedHash,
									"current_hash": currentHash,
								})
							}
							continue
						}
						fmt.Fprintf(stderr, "config-drift %s: stored=%s current=%s cmd=%q\n", name, truncateHashForLog(storedHash), truncateHashForLog(currentHash), agentCfg.Command) //nolint:errcheck
						// Diagnostic: log per-field breakdown to identify the drifting field.
						driftedFields := runtime.CoreFingerprintDriftFieldsFromJSON(infoByID[id].CoreHashBreakdown, agentCfg)
						runtime.LogCoreFingerprintDrift(stderr, name, infoByID[id].CoreHashBreakdown, agentCfg)
						// Launch-only drift (B2.3): the box (provision half) is
						// unchanged but the agent (launch half) moved. When the
						// provider can relaunch the agent in the existing warm box,
						// the named/ordinary branches below relaunch instead of a
						// full re-provision restart — but only AFTER the same
						// attached/active/pending/open-work deferral guards, because
						// a respawn is just as disruptive mid-turn. Empty sub-hashes
						// (a session started before B2.2) are treated as "not
						// launch-only" → full restart, which re-stamps the sub-hashes
						// and self-heals.
						storedProvision := infoByID[id].StartedProvisionHash
						storedLaunch := infoByID[id].StartedLaunchHash
						launchOnlyDrift := storedProvision != "" && storedLaunch != "" &&
							runtime.ProvisionHashMatches(storedProvision, agentCfg) &&
							!runtime.LaunchHashMatches(storedLaunch, agentCfg)
						restartedInPlace := false
						// Attached sessions never get config-drift restarts.
						// The human will restart when ready; drift applies
						// after detach. Checked before named/non-named paths
						// because named session config drift is an immediate
						// kill; a single transient IsAttached false negative
						// would destroy conversation context irreversibly.
						driftKey := storedHash + ":" + currentHash
						attached, attachErr := sessionAttachedForConfigDrift(id, sp, cityPath, store, cfg, name)
						if attachErr != nil {
							fmt.Fprintf(stderr, "session reconciler: observing config-drift attachment for %s: %v\n", name, attachErr) //nolint:errcheck
							if attached {
								// Attached or attach unknown: keep the false-negative guard
								// stamp fresh, so a recovered probe that misreads
								// "detached" once still defers.
								if err := recordSessionAttachedConfigDriftDeferral(infoByID[id], sessFront, clk, driftKey); err != nil {
									fmt.Fprintf(stderr, "session reconciler: recording attached config-drift deferral for %s: %v\n", name, err) //nolint:errcheck
								}
							}
							continue
						}
						if attached {
							if err := recordSessionAttachedConfigDriftDeferral(infoByID[id], sessFront, clk, driftKey); err != nil {
								fmt.Fprintf(stderr, "session reconciler: recording attached config-drift deferral for %s: %v\n", name, err) //nolint:errcheck
							}
							drainCancelled := cancelSessionConfigDriftDrainInfo(infoByID[id], sp, dt)
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerConfigDrift, TraceReasonConfigDrift, TraceOutcomeDeferredAttached, tp.TemplateName, name, configDriftTracePayload(storedHash, currentHash, driftedFields, traceRecordPayload{
									"active_reason":  "attached",
									"drain_canceled": drainCancelled,
								}))
							}
							continue
						}
						if recentlyDeferredSessionAttachedConfigDrift(infoByID[id], clk, driftKey) {
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerConfigDrift, TraceReasonConfigDrift, TraceOutcomeDeferredAttached, tp.TemplateName, name, configDriftTracePayload(storedHash, currentHash, driftedFields, traceRecordPayload{
									"active_reason": "attached_recently",
								}))
							}
							continue
						}
						if isNamedSessionInfo(infoByID[id]) {
							// Defer config-drift restart for named sessions
							// that are actively in use (pending interaction,
							// tmux-attached, or recent activity). This prevents
							// draining a working agent mid-task without graceful
							// handoff. See gastownhall/gascity#119.
							activeReason, active, deferErr := shouldDeferNamedSessionConfigDrift(infoByID[id], sessFront, sp, name, clk, driftKey)
							if deferErr != nil {
								fmt.Fprintf(stderr, "session reconciler: recording config-drift deferral for %s: %v\n", name, deferErr) //nolint:errcheck
								if errors.Is(deferErr, runtime.ErrRuntimeUnavailable) {
									continue
								}
							}
							if active {
								if trace != nil {
									trace.RecordDecision(TraceSiteReconcilerConfigDrift, TraceReasonConfigDrift, TraceOutcomeDeferredActive, tp.TemplateName, name, configDriftTracePayload(storedHash, currentHash, driftedFields, traceRecordPayload{
										"active_reason": activeReason,
									}))
								}
								continue
							}
							if launchOnlyDrift {
								relaunched, launchBatch := relaunchAgentForLaunchDrift(ctx, sp, sessFront, infoByID[id], name,
									tp, cityPath, cfg, store, dispatchSources, storedHash, currentHash, storedProvision, storedLaunch,
									driftedFields, rec, trace, stdout, stderr)
								// Fold the returned batch unconditionally (Step 6d write-returns-Info).
								// On success it is the rebaseline patch; on the prepare/skew/relaunch
								// failure paths it is the buildPreparedStart prepare residue — only
								// started_config_hash and instance_token are folded. session_key and
								// continuation_reset_pending stay intentionally unthreaded: the one
								// same-tick snapshot reader of session_key after this fold
								// (resetConfiguredNamedSessionForConfigDriftInfo's preserve-resume
								// gate) is CONJUNCTIVE on started_config_hash, which IS folded as ""
								// on every abort path, so a stale snapshot key cannot change its
								// rotate-vs-preserve verdict; both self-heal on the next store
								// reload. ApplyPatch(nil) is a no-op.
								tick.apply(id, launchBatch)
								if relaunched {
									continue
								}
							}
							// Fold the config-drift reset onto the snapshot (Step 6d
							// write-returns-Info). The alive lane falls through to the
							// aggregating refresh @~2710 today, but folding here future-proofs
							// that refresh's retirement (STEP6-PREPASS-AUDIT group 10).
							tick.apply(id, resetConfiguredNamedSessionForConfigDriftInfo(cityPath, infoByID[id], tp, store, sp, name, alive, string(sessionpkg.StateStartPending), clk.Now().UTC(), stderr))
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerConfigDrift, TraceReasonConfigDrift, TraceOutcomeRestartInPlace, tp.TemplateName, name, configDriftTracePayload(storedHash, currentHash, driftedFields, nil))
							}
							rec.Record(events.Event{
								Type:      events.SessionDraining,
								Actor:     "gc",
								Subject:   tp.DisplayName(),
								Message:   "config drift detected",
								SessionID: id,
							})
							alive = false
							restartedInPlace = true
							driftRestartedInPlace = true
						}
						if !restartedInPlace {
							// Defer ordinary-session config-drift drain while a
							// user is attached. Named-session config drift is
							// deferred when actively in use (see above).
							if hold := pendingInteractionHoldInfo(infoByID[id], sp, name, clk); hold != pendingInteractionNo {
								drainCancelled := false
								if dt != nil {
									drainCancelled = cancelSessionDrainForPendingInfo(infoByID[id], sp, dt)
								}
								if trace != nil {
									trace.RecordDecision(TraceSiteReconcilerConfigDrift, pendingHoldTraceReason(hold), TraceOutcomeDeferredPending, tp.TemplateName, name, configDriftTracePayload(storedHash, currentHash, driftedFields, traceRecordPayload{
										"drain_canceled": drainCancelled,
									}))
								}
								continue
							}
							// Pool-routed sessions reach this branch when their
							// config_hash drifts but they're not configured as
							// named sessions (so restart-in-place at line 1173
							// did not fire). If such a session is actively
							// processing assigned work, draining mid-task would
							// orphan the work bead (assignee still pointing at
							// the dead session, status stuck at in_progress) and
							// kill the agent before it can complete. Defer drain
							// until the work completes; the next tick will see no
							// assigned work and drain naturally. The same shape
							// of protection is already applied to the
							// orphan/suspended drain at line 754.
							heldBy, hasAssignedWork, assignedErr := firstOpenAssignedWorkBeadForReachableStore(sw, infoByID[id])
							if assignedErr != nil {
								fmt.Fprintf(stderr, "session reconciler: checking assigned work before config-drift drain for %s: %v\n", name, assignedErr) //nolint:errcheck
								continue
							}
							if hasAssignedWork {
								// Abandon a config-drift drain begun on an earlier tick,
								// before this work was claimed: skipping only the begin
								// would let the drain scan publish its ack and the
								// drain-ack arm stop the session mid-claim.
								drainCancelled := cancelSessionConfigDriftDrainInfo(infoByID[id], sp, dt)
								if trace != nil {
									trace.RecordDecision(TraceSiteReconcilerConfigDrift, TraceReasonConfigDrift, TraceOutcomeDeferredActive, tp.TemplateName, name, configDriftTracePayload(storedHash, currentHash, driftedFields, traceRecordPayload{
										"active_reason":  "live_assigned_work",
										"drain_canceled": drainCancelled,
									}))
								}
								logDrainSkip(dt, stdout, id, fmt.Sprintf("Skipping config-drift drain for '%s': live assigned work found", name), clk.Now())
								recordConfigDriftHeldWorkEpisode(infoByID[id], sessFront, tick, rec, driftDeferralHorizon(cfg), driftKey, driftedFields, heldBy.ID, clk.Now(), stderr)
								continue
							}
							if launchOnlyDrift {
								relaunched, launchBatch := relaunchAgentForLaunchDrift(ctx, sp, sessFront, infoByID[id], name,
									tp, cityPath, cfg, store, dispatchSources, storedHash, currentHash, storedProvision, storedLaunch,
									driftedFields, rec, trace, stdout, stderr)
								// Fold the returned batch unconditionally (Step 6d write-returns-Info).
								// On success it is the rebaseline patch; on the prepare/skew/relaunch
								// failure paths it is the buildPreparedStart prepare residue — only
								// started_config_hash and instance_token are folded. session_key and
								// continuation_reset_pending stay intentionally unthreaded: the one
								// same-tick snapshot reader of session_key after this fold
								// (resetConfiguredNamedSessionForConfigDriftInfo's preserve-resume
								// gate) is CONJUNCTIVE on started_config_hash, which IS folded as ""
								// on every abort path, so a stale snapshot key cannot change its
								// rotate-vs-preserve verdict; both self-heal on the next store
								// reload. ApplyPatch(nil) is a no-op.
								tick.apply(id, launchBatch)
								if relaunched {
									continue
								}
							}
							ddt := driftDrainTimeout
							if ddt <= 0 {
								ddt = defaultDrainTimeout
							}
							if beginSessionDrainInfo(infoByID[id], sp, dt, "config-drift", clk, ddt) {
								fmt.Fprintf(stdout, "Draining session '%s': config-drift\n", name) //nolint:errcheck
								if trace != nil {
									trace.RecordDecision(TraceSiteReconcilerConfigDrift, TraceReasonConfigDrift, TraceOutcomeDrain, tp.TemplateName, name, configDriftTracePayload(storedHash, currentHash, driftedFields, nil))
								}
								rec.Record(events.Event{
									Type:      events.SessionDraining,
									Actor:     "gc",
									Subject:   tp.DisplayName(),
									Message:   "config drift detected",
									SessionID: id,
								})
							}
							continue
						}
					}

					if err := clearSessionConfigDriftDeferral(infoByID[id], sessFront); err != nil {
						fmt.Fprintf(stderr, "session reconciler: clearing config-drift deferral for %s: %v\n", name, err) //nolint:errcheck
					}

					// Core config matches — check live-only drift.
					// Use started_live_hash exclusively, matching
					// the started_config_hash pattern above. A named
					// session restarted in place falls through with its
					// core drifted: its start stamps the live pair, or a
					// refused stop leaves the drift to the next tick, so
					// nothing here may run or rebaseline over it.
					storedLive := infoByID[id].StartedLiveHash
					currentLive := runtime.LiveFingerprint(agentCfg)
					if !driftRestartedInPlace && storedLive != currentLive {
						switch {
						case storedLive == "" && len(agentCfg.SessionLive) == 0:
							// No stored hash and no live config — silently
							// backfill the hash without running anything. Persist + fold in one
							// step (Step 6d write-returns-Info): started_live_hash is
							// Info-projected, so the backfill folds onto the snapshot too — a fold
							// this site lacked while the blanket pre-pass masked it.
							tick.applyStore(id, sessionFrontDoor(store), sessionpkg.MetadataPatch{
								"live_hash":         currentLive,
								"started_live_hash": currentLive,
							})
						case runtime.IsLiveHashArtifact(storedLive, agentCfg):
							// Stored live hash from a pre-versioning or
							// version-mismatched binary (a v6 one only of the
							// same session_live) — silently rebaseline
							// the fingerprint fields rather than running
							// SessionLive again. ga-s760 FRs 1-3.
							outcome := rebaselineLegacyHashOutcome(storedLive, runtime.PrePolicyLiveFingerprint(agentCfg))
							// Fold the rebaseline patch onto the snapshot (Step 6d write-returns-Info).
							// Pre-pass-masked (STEP6-PREPASS-AUDIT group 8).
							rebaseBatch, rebaseErr := silentRebaselineSessionHashes(id, sessFront, agentCfg, false)
							if rebaseErr != nil {
								fmt.Fprintf(stderr, "session reconciler: rebaselining legacy live hash for %s: %v\n", name, rebaseErr) //nolint:errcheck
							} else {
								fmt.Fprintf(stderr, "rebaselined legacy live hash for %s (stored=%s current=%s)\n", name, truncateHashForLog(storedLive), truncateHashForLog(currentLive)) //nolint:errcheck
							}
							tick.apply(id, rebaseBatch)
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerLiveDrift, TraceReasonLiveDrift, outcome, tp.TemplateName, name, traceRecordPayload{
									"stored_hash":  storedLive,
									"current_hash": currentLive,
								})
							}
						default:
							fmt.Fprintf(stdout, "Live config changed for '%s', re-applying...\n", tp.DisplayName()) //nolint:errcheck
							if err := sp.RunLive(name, agentCfg); err != nil {
								fmt.Fprintf(stderr, "session reconciler: RunLive %s: %v\n", name, err) //nolint:errcheck
							} else {
								// Persist + fold in one step (Step 6d write-returns-Info):
								// started_live_hash is Info-projected, so the re-apply folds onto the
								// snapshot too — a fold this site lacked while the pre-pass masked it.
								tick.applyStore(id, sessionFrontDoor(store), sessionpkg.MetadataPatch{
									"live_hash":         currentLive,
									"started_live_hash": currentLive,
								})
								rec.Record(events.Event{
									Type:    events.SessionUpdated,
									Actor:   "gc",
									Subject: tp.DisplayName(),
									Message: "session_live re-applied",
								})
							}
						}
					}
				}
			}
		}

		// Asleep-named-session drift repair. Skipped while an in-place
		// restart is still leased in creating: the preserved
		// started_config_hash intentionally points at the previous runtime
		// hash until the new process commits. Without the durable guard,
		// a deferred start's next reconcile tick would clear the preserved
		// hash and rotate session_key before --resume can be prepared.
		// Read the drift-repair skip decision off the coherent snapshot. The
		// desired-path blocks above (drain-ack, restart-request, alive config-drift)
		// all fold their mutations onto infoByID now (Step 6d write-returns-Info), so
		// the snapshot entry is already byte-identical to the lockstep-updated bead —
		// no re-projection needed. (The restart-handoff consume above folds a batch
		// that excludes reset_committed_at, so that durable next-tick marker stays off
		// this tick's snapshot exactly as the old raw refresh kept it off; #2345.)
		infoAsleepDrift := infoByID[id]
		skipAsleepDriftRepair := driftRestartedInPlace ||
			pendingResumePreservingNamedRestartInfo(infoAsleepDrift, clk, startupTimeout)
		if !alive && desired && isNamedSessionInfo(infoByID[id]) && !skipAsleepDriftRepair {
			template := tp.TemplateName
			if template == "" {
				template = normalizedSessionTemplateInfo(infoByID[id], cfg)
			}
			storedHash := infoByID[id].StartedConfigHash
			if template != "" && storedHash != "" {
				if cfgAgent := findSessionAgentByTemplate(cfg, template); cfgAgent != nil {
					agentCfg := sessionCoreConfigForHashInfo(tp, infoByID[id])
					currentHash := runtime.CoreFingerprint(agentCfg)
					if storedHash != currentHash {
						// Stored hash carries no version prefix or a different
						// version — silently rebaseline rather than treating
						// the asleep named session as drifted. ga-s760 FRs 1-3.
						// A v6 hash is one only for config unchanged since.
						if runtime.IsCoreHashArtifact(storedHash, agentCfg) {
							outcome := rebaselineLegacyHashOutcome(storedHash, runtime.PrePolicyCoreFingerprint(agentCfg))
							// Fold the rebaseline patch onto the snapshot (Step 6d write-returns-Info).
							// This site `continue`s, so the fold must run before the continue.
							// Pre-pass-masked (STEP6-PREPASS-AUDIT group 8).
							rebaseBatch, rebaseErr := silentRebaselineSessionHashes(id, sessFront, agentCfg, runtime.IsPrePolicyHash(storedHash))
							if rebaseErr != nil {
								fmt.Fprintf(stderr, "session reconciler: rebaselining legacy hash for %s: %v\n", name, rebaseErr) //nolint:errcheck
							} else {
								fmt.Fprintf(stderr, "rebaselined legacy hash for %s (stored=%s current=%s)\n", name, truncateHashForLog(storedHash), truncateHashForLog(currentHash)) //nolint:errcheck
							}
							tick.apply(id, rebaseBatch)
							if trace != nil {
								trace.RecordDecision(TraceSiteReconcilerConfigDrift, TraceReasonConfigDrift, outcome, tp.TemplateName, name, traceRecordPayload{
									"stored_hash":  storedHash,
									"current_hash": currentHash,
								})
							}
							continue
						}
						driftedFields := runtime.CoreFingerprintDriftFieldsFromJSON(infoByID[id].CoreHashBreakdown, agentCfg)
						// Fold the config-drift reset onto the snapshot (Step 6d
						// write-returns-Info); this asleep lane `continue`s, so the fold must
						// run before the continue. Clears restart_requested on the snapshot
						// (#2574). Pre-pass-masked (STEP6-PREPASS-AUDIT group 10).
						tick.apply(id, resetConfiguredNamedSessionForConfigDriftInfo(cityPath, infoByID[id], tp, store, sp, name, false, "asleep", clk.Now().UTC(), stderr))
						if trace != nil {
							trace.RecordDecision(TraceSiteReconcilerConfigDrift, TraceReasonConfigDrift, TraceOutcomeRepairInPlace, tp.TemplateName, name, configDriftTracePayload(storedHash, currentHash, driftedFields, nil))
						}
						continue
					}
				}
			}
		}

		// The lifecycle trackers below key a session's settings by the runtime
		// name they were registered under: for a configured named session that
		// a requalification renamed in place, its named session's runtime name,
		// not the bare form's it keeps running under (lifecycleSessionNameInfo).
		lifecycleName := lifecycleSessionNameInfo(infoByID[id], cfg, cityName, name)

		// Preemptive max session age: restart sessions whose wall-clock age
		// exceeds the agent's max_session_age threshold. Motivation: provider
		// SDKs that cache credentials at session start (e.g., Claude Code via
		// Bedrock) can wedge silently when the underlying token expires. This
		// is session age, not idle time — a busy session is still subject to
		// the threshold — but the restart is skipped while the agent is
		// mid-turn (pending interaction) or holds an open assigned work bead,
		// so no work is lost mid-flight. The next tick retries.
		// sessionpkg.DecideMaxSessionAge owns the decision ladder (blocker,
		// then pending interaction, then assigned work, then stop); this
		// block gathers the facts it asks for and executes the outcome. The
		// blocker fact deliberately omits the durable pin — a pinned session
		// still gets its age-based credential restart. See
		// maxSessionAgeBlockerInfo.
		if maxAgeTr != nil && alive {
			creationCompleteAt, hasAnchor := parseRFC3339Metadata(infoByID[id].CreationCompleteAt)
			facts := sessionpkg.TimerFacts{
				Triggered: hasAnchor && maxAgeTr.shouldRestart(lifecycleName, tp.TemplateName, creationCompleteAt, clk.Now()),
			}
			if facts.Triggered {
				facts.Blocker = maxSessionAgeBlockerInfo(infoByID[id], clk.Now())
			}
			dec := sessionpkg.DecideMaxSessionAge(facts)
			pendingHold := pendingInteractionNo
			for dec.Action == sessionpkg.TimerActionGatherPending || dec.Action == sessionpkg.TimerActionGatherAssignedWork {
				if dec.Action == sessionpkg.TimerActionGatherPending {
					facts.Pending = sessionpkg.PendingNo
					pendingHold = pendingInteractionHoldInfo(infoByID[id], sp, name, clk)
					if pendingHold != pendingInteractionNo {
						facts.Pending = sessionpkg.PendingYes
					}
				} else {
					hasWork, assignedErr := sessionHasOpenAssignedWorkForReachableStore(sw, infoByID[id])
					if assignedErr != nil {
						// Fail closed: treat error as "has work" so a transient
						// store blip doesn't kill a session that may still hold
						// in-flight work. Mirrors the drain-ack path above.
						fmt.Fprintf(stderr, "session reconciler: checking assigned work for max-age %s: %v\n", name, assignedErr) //nolint:errcheck // best-effort stderr
						hasWork = true
					}
					facts.AssignedWork = sessionpkg.AssignedWorkNone
					if hasWork {
						facts.AssignedWork = sessionpkg.AssignedWorkHas
					}
				}
				dec = sessionpkg.DecideMaxSessionAge(facts)
			}
			dec = pendingHoldTimerDecision(dec, pendingHold)
			switch dec.Action {
			case sessionpkg.TimerActionDefer:
				// Deferrals include lifecycle timer blockers already enforced
				// by wake evaluation: bypass the max-age restart so SleepPatch
				// does not rewrite the intended sleep state.
				if trace != nil {
					reason, outcome := timerTraceCodes(dec)
					trace.RecordDecision(TraceSiteReconcilerMaxSessionAge, reason, outcome, tp.TemplateName, name, nil)
				}
			case sessionpkg.TimerActionStop:
				fmt.Fprintf(stderr, "session reconciler: preemptive max-age restart for %s (age=%s)\n", tp.DisplayName(), clk.Now().Sub(creationCompleteAt).Round(time.Second)) //nolint:errcheck // best-effort stderr
				if trace != nil {
					reason, outcome := timerTraceCodes(dec)
					trace.RecordDecision(TraceSiteReconcilerMaxSessionAge, reason, outcome, tp.TemplateName, name, nil)
				}
				if err := controllerKillSessionRow(cityPath, store, sp, cfg, infoByID[id]); err != nil {
					fmt.Fprintf(stderr, "session reconciler: stopping aged %s: %v\n", name, err) //nolint:errcheck // best-effort stderr
				} else {
					_ = sp.ClearScrollback(name)
					rec.Record(events.Event{
						Type:    events.SessionMaxAgeKilled,
						Actor:   "gc",
						Subject: tp.DisplayName(),
					})
					telemetry.RecordAgentMaxAgeKill(context.Background(), tp.DisplayName())
					batch := sessionpkg.SleepPatch(clk.Now(), dec.SleepReason)
					// OPTIMISTIC fold (origin/main parity): the kill already happened, so
					// the sleep MUST land on the snapshot even if its persistence fails —
					// the same-tick re-wake's awake-scan read of state=asleep needs it, and
					// a dropped fold would leave the killed session looking awake and
					// respawn it this same tick (council finding 2). applySleepOptimistic writes
					// through the front door (error discarded, matching the former
					// `_ = ApplyPatch`) and always folds locally. Base is coherent (the
					// aggregating refresh @~2692 synced it and the intervening drift blocks
					// `continue`). Wake fairness reads the captured Info twin
					// (wakeFairnessTime → Info.LastWokeAt), which this fold keeps coherent
					// with SleepPatch's cleared last_woke_at. The former raw session.Metadata
					// coupling mirror is gone (WI-6 R4): its only consumer was the
					// start-execution cluster's raw bead pointer, now deleted.
					tick.applySleepOptimistic(id, sessionFrontDoor(store), batch)
					alive = false
				}
			}
		}

		// Idle timeout: restart sessions idle longer than configured threshold.
		// Pass the agent template so the tracker can fall back to a per-template
		// timeout for pool sessions whose bead-derived runtime names are not
		// registered directly. sessionpkg.DecideIdleTimeout owns the decision
		// ladder (blocker, then pending interaction, then assigned work, then
		// stop); this block gathers the facts it asks for and executes the
		// outcome. The assigned-work gather uses the Awake (not Open) variant
		// so this ladder's notion of assigned work matches ComputeAwakeSet's
		// assigned-work wake exemption exactly — using Open here would defer
		// idle-kills ComputeAwakeSet does not itself hold the session awake
		// for, trading the kill/wake treadmill (ga-3ox7rk) for the opposite
		// mismatch.
		//
		// A dead session's content-idle accumulation must not outlive it: the
		// max-age kill just above sets alive=false, and a crashed or drained
		// pool session lands here too. Without this, a restarted named session
		// (same runtime name, fresh process) inherits its predecessor's anchor
		// and can be idle-killed on its first post-restart idle observation,
		// and anchors for bead-derived pool names accumulate forever.
		if it != nil && !alive {
			it.clearIdleAnchor(name)
		}
		if it != nil && alive {
			facts := sessionpkg.TimerFacts{
				Triggered: it.checkIdleUnder(name, lifecycleName, tp.TemplateName, infoByID[id].Provider, infoByID[id].Transport, sp, clk.Now()),
			}
			if facts.Triggered {
				facts.Blocker = lifecycleTimerBlockerInfo(infoByID[id], clk.Now())
			}
			dec := sessionpkg.DecideIdleTimeout(facts)
			pendingHold := pendingInteractionNo
			for dec.Action == sessionpkg.TimerActionGatherPending ||
				dec.Action == sessionpkg.TimerActionGatherAssignedWork ||
				dec.Action == sessionpkg.TimerActionGatherMinFloor {
				switch dec.Action {
				case sessionpkg.TimerActionGatherPending:
					facts.Pending = sessionpkg.PendingNo
					pendingHold = pendingInteractionHoldInfo(infoByID[id], sp, name, clk)
					if pendingHold != pendingInteractionNo {
						facts.Pending = sessionpkg.PendingYes
					}
				case sessionpkg.TimerActionGatherAssignedWork:
					hasWork, assignedErr := sessionHasAwakeAssignedWorkForReachableStore(sw, infoByID[id])
					if assignedErr != nil {
						// Fail closed: treat error as "has work" so a transient
						// store blip doesn't idle-kill a session that may still
						// hold in-flight work. Mirrors the max-age gather above.
						fmt.Fprintf(stderr, "session reconciler: checking assigned work for idle-timeout %s: %v\n", name, assignedErr) //nolint:errcheck // best-effort stderr
						hasWork = true
					}
					facts.AssignedWork = sessionpkg.AssignedWorkNone
					if hasWork {
						facts.AssignedWork = sessionpkg.AssignedWorkHas
					}
				case sessionpkg.TimerActionGatherMinFloor:
					// Keep-warm floor exemption (sc-5mtyhy): an idle floor member
					// with no assigned work is deferred, not idle-killed, so the
					// pool holds min_active_sessions warm sessions with no
					// 0↔1 kill/cold-recreate oscillation. Deterministic selection
					// of the lowest-bead-id floor members off the coherent
					// infoByID snapshot; no I/O.
					facts.MinFloor = sessionpkg.MinFloorNo
					if isMinFloorExemptIdleSession(infoByID, cfg, tp.TemplateName, id) {
						facts.MinFloor = sessionpkg.MinFloorYes
					}
				}
				dec = sessionpkg.DecideIdleTimeout(facts)
			}
			dec = pendingHoldTimerDecision(dec, pendingHold)
			// Consecutive same-bead assigned-work defer backstop (ga-nllza6):
			// DecideIdleTimeout stays a pure decider, so the reconciler tracks
			// the streak itself, keyed by session name + the session's current
			// anchor bead. A streak longer than the configured limit overrides
			// the ordinary AssignedWorkHas defer with a forced stop under its
			// own distinct trace/sleep reason (assigned_work_exhausted), so a
			// session wedged re-deferring on the same bead every tick
			// eventually gets killed instead of running forever. Any other
			// outcome (blocker/pending defer, ordinary idle stop, or no
			// trigger) resets the streak so it never bleeds into an unrelated
			// later defer run.
			if assignedWorkDeferTr != nil {
				if dec.Action == sessionpkg.TimerActionDefer && dec.TraceReason == string(TraceReasonAssignedWork) {
					anchorBeadID := strings.TrimSpace(infoByID[id].CurrentlyProcessingBeadID)
					if assignedWorkDeferTr.recordDefer(lifecycleName, tp.TemplateName, anchorBeadID) {
						dec = sessionpkg.DecideAssignedWorkExhausted()
					}
				} else {
					assignedWorkDeferTr.reset(lifecycleName)
				}
			}
			switch dec.Action {
			case sessionpkg.TimerActionDefer:
				// Blocker deferrals respect lifecycle timer blockers without
				// skipping the post-loop wake/drain pass. A metadata-only
				// suspend uses sleep_intent=user-hold and still needs that
				// pass to drain the live runtime. Pending-interaction
				// deferrals cancel any pending drain and skip this tick's
				// wake pass for the session.
				var payload traceRecordPayload
				if dec.CancelDrain {
					drainCancelled := false
					if dt != nil {
						drainCancelled = cancelSessionDrainInfo(infoByID[id], sp, dt)
					}
					payload = traceRecordPayload{"drain_canceled": drainCancelled}
				}
				if trace != nil {
					reason, outcome := timerTraceCodes(dec)
					trace.RecordDecision(TraceSiteReconcilerIdleTimeout, reason, outcome, tp.TemplateName, name, payload)
				}
				if dec.SkipWakePass {
					continue
				}
			case sessionpkg.TimerActionStop:
				fmt.Fprintf(stderr, "session reconciler: idle timeout for %s\n", tp.DisplayName()) //nolint:errcheck // best-effort stderr
				if trace != nil {
					reason, outcome := timerTraceCodes(dec)
					trace.RecordDecision(TraceSiteReconcilerIdleTimeout, reason, outcome, tp.TemplateName, name, nil)
				}
				if dec.TraceReason != string(TraceReasonAssignedWorkExhausted) {
					// A claim made since the tick's read (the gather above read the
					// index) defers the kill, as a claim the gather saw would have.
					late, err := lateSeatWork(sw.Legs(), releaseScope(infoByID[id], cfg), []string{"in_progress"}, nil)
					if err != nil || len(late) > 0 {
						fmt.Fprintf(stderr, "session reconciler: idle timeout for %s deferred: work claimed since this tick's read (%v)\n", name, err) //nolint:errcheck // best-effort stderr
						continue
					}
				}
				if err := controllerKillSessionRow(cityPath, store, sp, cfg, infoByID[id]); err != nil {
					fmt.Fprintf(stderr, "session reconciler: stopping idle %s: %v\n", name, err) //nolint:errcheck // best-effort stderr
				} else {
					_ = sp.ClearScrollback(name)
					rec.Record(events.Event{
						Type:    events.SessionIdleKilled,
						Actor:   "gc",
						Subject: tp.DisplayName(),
					})
					telemetry.RecordAgentIdleKill(context.Background(), tp.DisplayName())
					// Mark for immediate re-wake on this same tick by clearing
					// last_woke_at and setting state to asleep. The wake logic
					// below will pick it up.
					batch := sessionpkg.SleepPatch(clk.Now(), dec.SleepReason)
					// OPTIMISTIC fold (origin/main parity): the idle kill already happened,
					// so the sleep MUST land on the snapshot even if its persistence fails.
					// The idle kill falls through to the wakeTargets append below, whose
					// awake-scan read of state=asleep drives the same-tick re-wake decision;
					// a dropped fold on write failure would leave the killed session looking
					// awake and respawn it this same tick (council finding 2).
					// applySleepOptimistic writes through the front door (error discarded,
					// matching the former `_ = ApplyPatch`) and always folds locally. Base
					// coherent (aggregating refresh @~2692 + intervening `continue`s). Wake
					// fairness reads the captured Info twin (wakeFairnessTime →
					// Info.LastWokeAt), which this fold keeps coherent with SleepPatch's
					// cleared last_woke_at. The former raw session.Metadata coupling mirror
					// is gone (WI-6 R4): its only consumer was the start-execution cluster's
					// raw bead pointer, now deleted.
					tick.applySleepOptimistic(id, sessionFrontDoor(store), batch)
					alive = false
				}
			}
			// Fall through to wakeReasons — it will re-wake immediately if config present
		}

		// Capture-at-append: infoByID[id] is the coherent typed twin of
		// this tick's session — the only session state the wakeTarget carries now
		// that the raw bead pointer is gone (WI-6 R4). Every this-tick coupling write
		// already folded onto it via ApplyPatchInfo BEFORE this append (the
		// restart-handoff, max-age, idle-kill, and config-drift-reset writers all
		// `continue` or fall THROUGH to here), so the frozen twin carries the same-tick
		// state — notably the cleared last_woke_at that drives same-tick re-wake
		// fairness (#2574-class). A NEW writer added between one of those writers and
		// this append would NOT be reflected in this value-typed snapshot; keep any
		// such writer's fold ahead of the append (or refresh the twin) if one is added.
		wakeTargets = append(wakeTargets, wakeTarget{info: infoByID[id], tp: tp, alive: alive})
	}
	recordPhase(TraceSiteSessionReconcileForwardPass, "session_reconcile.forward_pass", phaseStart, map[string]any{
		"ordered_session_count":  len(orderedRows),
		"wake_target_count":      len(wakeTargets),
		"rollback_count":         rollbacksThisTick,
		"start_candidate_count":  len(startCandidates),
		"assigned_work_bead_cnt": len(assignedWorkBeads),
	})

	if ctx != nil && ctx.Err() != nil {
		return 0
	}

	// Use ComputeAwakeSet for the wake/sleep decision. The awake scan reads every
	// session's typed Info from the coherent infoByID snapshot. The former blanket
	// pre-pass (a full re-project of every session right before this scan) is GONE
	// (Step 6d): every forward-pass writer now folds its own mutation onto the
	// snapshot via write-returns-Info (STEP6-PREPASS-AUDIT groups 1-12), so the
	// snapshot is already coherent here without re-projecting the raw beads.
	phaseStart = time.Now()
	// Build the awake-scan domain from the coherent typed snapshot in orderedIDs
	// (topo) order — load-bearing: ComputeAwakeSet resolves SessionName
	// last-write-wins over a non-unique key, so map iteration order must not leak
	// in. Every orderedIDs entry keys infoByID (built at tick entry, only updated
	// thereafter, never deleted).
	sessionInfos := make([]sessionpkg.Info, len(orderedIDs))
	for i := range orderedIDs {
		sessionInfos[i] = infoByID[orderedIDs[i]]
	}
	awakeInput, runtimeObservationErrors := buildAwakeInputFromReconcilerWithObservationErrors(
		cfg, cityPath, sessionInfos, poolDesired, namedSessionDemand, namedRoutedDemand, workSet, readyWaitSet,
		assignedWorkBeads, reconcileOpts.readyAssignedFlags, wakeTargets, sp, clk.Now(),
	)
	awakeDecisions := ComputeAwakeSet(awakeInput)
	wakeEvals := awakeSetToWakeEvals(awakeDecisions, awakeInput.SessionBeads)

	// Resolve full sleep policies before idle probe selection. ComputeAwakeSet
	// handles agent-level SleepAfterIdle but the workspace-level session_sleep
	// policies (InteractiveResume, NonInteractive, etc.) require cfg + provider.
	// This pass updates wakeEvals so selectIdleProbeTargets sees the correct
	// ConfigSuppressed and Policy fields.
	for _, target := range wakeTargets {
		eval := wakeEvals[target.info.ID]
		// Typed projection for this iteration's decision reads (session_name,
		// pin_awake, template, sleep_intent). Refreshed from the snapshot: this is
		// a post-Phase-1 loop, and every Phase-1 mutation folds onto infoByID now
		// (Step 6d write-returns-Info), so the snapshot entry is already coherent —
		// no re-projection needed. The loop itself writes only wakeEvals/eval, never
		// the bead. The sleep policy resolvers (resolveSessionSleepPolicyInfo,
		// configWakeSuppressedInfo) read the coherent Info snapshot; their internal
		// runtime probes stay raw (§7).
		info := infoByID[target.info.ID]
		policy := resolveSessionSleepPolicyInfo(info, cfg, sp)
		eval.Policy = policy
		name := info.SessionNameMetadata
		if _, deferred := runtimeObservationErrors[name]; deferred {
			wakeEvals[target.info.ID] = eval
			continue
		}
		decision := awakeDecisions[name]
		// Only a live runtime can raise an interaction, so a dead target never
		// skips config suppression on a probe that could not answer.
		if decision.ShouldWake && (!target.alive || !pendingInteractionReady(sp, name)) && info.PinAwake != "true" {
			configSuppressed, observationErr := configWakeSuppressedInfoWithError(info, policy, sp, clk)
			if observationErr != nil {
				runtimeObservationErrors[name] = observationErr
				wakeEvals[target.info.ID] = eval
				continue
			}
			if !configSuppressed {
				wakeEvals[target.info.ID] = eval
				continue
			}
			// Direct assigned work overrides sleep suppression for every
			// sleep class — the assignment is session-specific, so a pool
			// sibling cannot serve it. Pool-scale demand (poolDesired > 0)
			// overrides suppression only for non-interactive sessions
			// (matching the old evaluateWakeReasons behavior). Min-active
			// city-stop revival is also config demand: stale detach metadata
			// from before gc stop must not cancel the post-start guarantee.
			// Interactive sessions honor their idle window against
			// pool-scale demand — an idle chat session should still sleep
			// to release resources. Three wakes override for every class:
			// an attached terminal, a durable explicit wake request, and
			// routed demand on the canonical alias holder (the only session
			// that can serve it). An explicit sleep_intent (a user hold, the
			// session's own request) wins over all demand, the attachment
			// included. The reconciler's own idle-stop-pending marker is the
			// exception: it yields to an attachment.
			template := normalizedSessionTemplateInfo(info, cfg)
			explicitWake := explicitWakePendingInfo(info)
			demandOverrides := wakeDemandOverridesSleepSuppression(decision, eval, policy, poolDesired, template, explicitSleepIntentInfo(info), explicitWake)
			if !demandOverrides {
				eval.ConfigSuppressed = true
				eval.Reasons = nil // Clear reasons so Phase 2 does not cancel the drain.
				eval.Reason = ""
			}
		}
		wakeEvals[target.info.ID] = eval
	}

	idleProbeTargets := selectIdleProbeTargets(wakeTargets, wakeEvals, dt, infoByID, clk.Now())
	for _, target := range wakeTargets {
		if _, deferred := runtimeObservationErrors[infoByID[target.info.ID].SessionNameMetadata]; deferred {
			delete(idleProbeTargets, target.info.ID)
		}
	}
	launchIdleProbes(ctx, idleProbeTargets, wakeTargets, dt, sp, clk, infoByID)
	recordPhase(TraceSiteSessionReconcileAwakeSet, "session_reconcile.compute_awake_set_and_idle_probes", phaseStart, map[string]any{
		"wake_target_count":      len(wakeTargets),
		"idle_probe_target_cnt":  len(idleProbeTargets),
		"awake_decision_count":   len(awakeDecisions),
		"awake_eval_count":       len(wakeEvals),
		"assigned_work_bead_cnt": len(assignedWorkBeads),
	})

	phaseStart = time.Now()
	for _, target := range wakeTargets {
		if ctx != nil && ctx.Err() != nil {
			return 0
		}
		// Typed projection for this iteration's decision reads. infoByID is
		// coherent here: every forward-pass mutation folds onto it, and this
		// loop's own mutations fold back before any later read observes them.
		// persistSleepPolicyMetadataInfo folds its policy write onto the snapshot
		// (write-returns-Info); the remaining whole-bead helpers below
		// (sessionHasOpenAssignedWorkForReachableStore, pruneAgentHomeWorktreeIfSafe,
		// collectSessionAssignedWork inside emitSessionStrandedDiagnostic) stay raw
		// by design.
		info := infoByID[target.info.ID]
		name := info.SessionNameMetadata
		if observationErr, deferred := runtimeObservationErrors[name]; deferred {
			// A pending probe that cannot answer is a standing condition: say so
			// once per episode, not once per tick.
			var pendingErr *pendingInteractionUnknownError
			if errors.As(observationErr, &pendingErr) {
				logStandingCondition(dt, stderr, info.ID, string(TraceReasonPendingUnknown), fmt.Sprintf(
					"session reconciler: deferring lifecycle for %s after runtime observation failure: %v: %v", name, observationErr, pendingErr.cause), clk.Now())
				continue
			}
			fmt.Fprintf(stderr, "session reconciler: deferring lifecycle for %s after runtime observation failure: %v\n", name, observationErr) //nolint:errcheck
			continue
		}
		decision, hasDec := awakeDecisions[name]
		shouldWake := hasDec && decision.ShouldWake

		eval := wakeEvals[target.info.ID]
		if shouldWake && eval.ConfigSuppressed {
			shouldWake = false
		}
		tick.set(target.info.ID, persistSleepPolicyMetadataInfo(info, sessFront, eval.Policy, eval.ConfigSuppressed))
		info = infoByID[target.info.ID]

		// Heartbeat crash recovery (#3994): a heartbeat-only hold (future
		// held_until with no sleep_intent) defers idle/max-age/no-wake-reason
		// timers for a LIVE session via the keep-alive guard below, but must not
		// blind crash recovery. When such a held session's runtime has died while
		// it still has assigned work, ComputeAwakeSet's hold suppression has
		// already forced ShouldWake=false, so the respawn arm (shouldWake &&
		// !alive) is skipped and the session stays down for the remainder of the
		// agent-chosen, unbounded hold — exactly the long unattended operation the
		// heartbeat exists to protect. Restore respawn eligibility for this case so
		// held_until defers timers, not crash recovery. The hold itself is left in
		// place: the recovered session stays protected until held_until expires,
		// and once it is alive again the live keep-alive guard below holds it up,
		// so this arm cannot re-fire (its !alive precondition). Suspend holds
		// (sleep_intent="user-hold") and config-suppressed sessions are excluded,
		// and the respawn arm's own quarantine/circuit-breaker/provider-health
		// gates still apply. See TestReconcileSessionBeads_HeartbeatHeldDeadSessionRespawns.
		if !shouldWake && !target.alive && !eval.ConfigSuppressed &&
			decision.HasAssignedWork && info.SleepIntent == "" &&
			lifecycleTimerBlockerInfo(info, clk.Now()) == "user_hold" {
			shouldWake = true
		}

		// Clear-on-recovery: a live tick ends any stranding episode. Drop the
		// stranded confirmation marker so stranded_event_emitted_at tracks
		// CONTINUOUS non-liveness, not a one-shot flag — a worker that stranded,
		// was respawned on this same session bead, and recovered must age a FRESH
		// marker before repairStrandedPoolWorkerBead may act, rather than
		// inheriting the first episode's stale timestamp. See clearStrandedEventMarker.
		if target.alive {
			if fold := clearStrandedEventMarker(store, infoByID[target.info.ID], snapshot, stderr); fold != nil {
				tick.apply(target.info.ID, fold)
			}
		}

		// A durable explicit wake request refused before the session reached a
		// live runtime -- held, quarantined, or asleep past its idle-sleep
		// window -- is a distinct, visible outcome from a post-start wake
		// failure. Gated on the RAW decision.ShouldWake/decision.Reason (not
		// the loop-local shouldWake, which the ConfigSuppressed and
		// heartbeat-crash-recovery overrides above can diverge from) so a
		// policy override never masks or fabricates a refusal. See
		// emitSessionWakeRefused, gastownhall/gascity#5739, ga-fxvdit.
		if info.WakeRequest == string(sessionpkg.WakeCauseExplicit) && hasDec && !decision.ShouldWake && !target.alive {
			switch decision.Reason {
			case "held", "quarantined", "idle-sleep":
				if fold := emitSessionWakeRefused(store, infoByID[target.info.ID], snapshot, target.tp.TemplateName, decision.Reason, rec, clk, stderr); fold != nil {
					tick.apply(target.info.ID, fold)
				}
			}
		}

		if shouldWake && !target.alive {
			// Session should be awake but isn't — wake it.
			if isFailedCreateSessionInfo(info) {
				if trace != nil {
					trace.RecordDecision(TraceSiteReconcilerWakeDecision, TraceReasonWake, TraceOutcomeFailedCreate, target.tp.TemplateName, name, traceRecordPayload{
						"pending_create_claim": strings.TrimSpace(info.PendingCreateClaimMetadata),
					})
				}
				continue
			}
			if sessionIsQuarantinedInfo(info, clk) {
				continue // crash-loop protection
			}
			// LoadStartupHealthEpisode returns the zero episode alongside an
			// error, so the hold check below is a no-op on the fail-open path.
			startupEpisode, startupEpisodeErr := sessFront.LoadStartupHealthEpisode(startupHealthEpisodeKey(info, name))
			if startupEpisodeErr != nil {
				// Fail open: proceed as if no quarantine episode exists rather
				// than block every session start on a transient store-read
				// error. Logged (matching the two LoadStartupHealthEpisode
				// call sites in session_lifecycle_parallel.go) so the miss is
				// observable instead of silent.
				fmt.Fprintf(stderr, "session reconciler: loading startup-health episode for %s: %v\n", name, startupEpisodeErr) //nolint:errcheck
			} else if !startupEpisode.QuarantinedUntil.IsZero() {
				// Mirror the active episode onto the visible session row
				// (ga-em8g4o) so a caller can see why a start is being held
				// back through the typed front door alone, without a separate
				// startup-health-episode bead lookup. Written whenever the
				// episode has reached quarantine threshold, independent of
				// whether "now" is still before QuarantinedUntil, so the
				// mirrored state stays visible through the tick that lets the
				// quarantine expire.
				if mirrorErr := mirrorStartupHealthEpisodeMetadata(sessFront, target.info.ID, startupEpisode); mirrorErr != nil {
					fmt.Fprintf(stderr, "session reconciler: mirroring startup-health episode for %s: %v\n", name, mirrorErr) //nolint:errcheck
				}
			}
			// StartHoldUntil is the later of the threshold quarantine and the
			// per-failure retry backoff. The mirror above stays gated on
			// QuarantinedUntil alone: a sub-threshold backoff is the normal
			// self-healing cadence and must not surface on the session row (or,
			// through it, in gc doctor) as a crash-loop quarantine.
			if hold := startupEpisode.StartHoldUntil(); !hold.IsZero() && clk.Now().Before(hold) {
				continue // startup-health crash-loop protection (pending-create failures)
			}
			// A start is in flight only while its holder lives: one a crashed
			// controller left between PreWake and its commit is relaunched
			// now, under this pass's own lease, once the row read under the
			// lease still carries the marker this pass read (mc-5a1ma).
			if pendingCreateStartInFlightInfo(info, clk, startupTimeout) && !startAbandoned(store, cityPath, info) {
				if trace != nil {
					trace.RecordDecision(TraceSiteReconcilerWakeDecision, TraceReasonWake, TraceOutcomeStartInFlight, target.tp.TemplateName, name, traceRecordPayload{
						"pending_create_claim": strings.TrimSpace(info.PendingCreateClaimMetadata),
						"last_woke_at":         info.LastWokeAt,
					})
				}
				continue
			}
			// Respawn circuit breaker: for named sessions the supervisor
			// will otherwise retry indefinitely. This phase only blocks
			// already-OPEN breakers; restart accounting happens at the
			// prepared-start boundary after dependency and wake-budget gates.
			if cbEnabled {
				identity := namedSessionIdentityInfo(info)
				if identity != "" {
					if cb.IsOpen(identity, cbNow) {
						if err := persistSessionCircuitBreakerMetadata(sessFront, target.info.ID, cb, identity, cbNow); err != nil {
							fmt.Fprintf(stderr, "session reconciler: %v\n", err) //nolint:errcheck // best-effort stderr
						}
						cb.LogOpenOnce(identity, stderr)
						if trace != nil {
							trace.RecordDecision(TraceSiteReconcilerCircuitOpen, TraceReasonCircuitOpen, TraceOutcomeSkipped, target.tp.TemplateName, name, traceRecordPayload{
								"identity": identity,
							})
						}
						continue
					}
				}
			}
			// Provider-health gate (ADR-0013 A1 M3a): skip respawn when the
			// provider is red. Does NOT consume the wake budget (no append to
			// startCandidates). Episode tracking fires exactly one alert per
			// red episode via emitProviderHealthGateAlert.
			if gate != nil && target.tp.ResolvedProvider != nil {
				phProvider := target.tp.ResolvedProvider.Name
				phHealthy, phPresent := phSnap.check(phProvider)
				if !phPresent {
					// Registry absent or no fresh entry — fail-open, log once per provider per tick.
					fmt.Fprintf(stderr, "session reconciler: provider-health registry unavailable for %q; treating as green\n", phProvider) //nolint:errcheck
				} else if !phHealthy {
					gate.recordRedSkip(phProvider, clk.Now().UTC(), func(p, epID string, since time.Time, count int) {
						emitProviderHealthGateAlert(rec, stdout, p, epID, since, count)
					})
					if trace != nil {
						trace.RecordDecision(TraceSiteReconcilerProviderHealthGate, TraceReasonProviderRed, TraceOutcomeRespawnSkipped, target.tp.TemplateName, name, traceRecordPayload{
							"provider": phProvider,
						})
					}
					continue // skip startCandidates; wake budget is NOT consumed
				}
			}
			// Endpoint capacity gate: while the serving endpoint refuses
			// starts and no probe is due, skip without writing or spending
			// wake budget. Aggregated into the per-tick endpoint record.
			endpoint := resolvedEndpointKey(target.tp, target.info)
			if eligible, _ := capacityGuard.Eligible(endpoint); !eligible {
				capacityGuard.noteDeferredWake(endpoint)
				continue
			}

			if trace != nil {
				trace.RecordDecision(TraceSiteReconcilerWakeDecision, TraceReasonWake, TraceOutcomeStartCandidate, target.tp.TemplateName, name, traceRecordPayload{
					"should_wake": shouldWake,
				})
			}
			if fold := recordCurrentBeadIDOnWake(target.info, sessFront, decision.AssignedWorkBeadID, decision.AssignedWorkflowRoot, stderr); fold != nil {
				tick.apply(target.info.ID, fold)
			}
			// Capture-at-append: the recordCurrentBeadIDOnWake fold above lands on
			// infoByID BEFORE this append, so the captured twin carries this tick's
			// currently_processing_bead_id. It is the start-execution feed's only
			// session state (the raw bead pointer was deleted in WI-6 R4); the
			// sanctioned re-reads at prepareStartCandidateForCity / refreshAsyncStartResult
			// refresh it before the commit decision.
			startCandidates = append(startCandidates, startCandidate{
				info:       infoByID[target.info.ID],
				tp:         target.tp,
				order:      len(startCandidates),
				configured: configuredNames[name],
			})
		}

		if shouldWake && target.alive {
			// Bead-reassignment cycle: when an alive named session is
			// reassigned to a different bead than the one it's currently
			// processing, wake_mode=fresh requires a brand-new conversation
			// on the new bead. ComputeAwakeSet signals this via
			// RequiresFreshCycle; honor it by routing through the same
			// restart-handoff machinery as `gc runtime request-restart`.
			// See #1893 (controller: alive on_demand session ignores
			// bd update --assignee).
			if decision.RequiresFreshCycle && info.WakeMode == "fresh" {
				// A cycle writes a restart handoff, which would erase a drain ack.
				// Skip here so neither the cycle nor the wake-stamp below changes it.
				if isDrainedSessionInfo(infoByID[target.info.ID]) {
					continue
				}
				claimed, claimErr := sessionFrontDoor(store).CurrentClaimBeadID(target.info.ID)
				selfClaimed := claimErr == nil && claimed != "" && claimed == decision.AssignedWorkBeadID
				if !selfClaimed {
					// A stale currently_processing_bead_id pointer must not force
					// a cycle when the previous bead is still open AND still
					// assigned to this session (defer to a later tick) or when
					// this incarnation's awake_started_at is already after the
					// previous bead's closed_at (already fresh — the stamp below
					// just hasn't caught up yet). Fail toward the pre-existing
					// cycle behavior on any lookup or parse error. ga-pvjbx3 Q3
					// narrows only the open-previous-bead deferral: once that bead
					// has been handed to another agent (or unassigned), its
					// eventual close has no relationship to this session's current
					// work, so it no longer gates the decision and the claim and
					// anchor checks below decide. The closed-previous-bead
					// deferral keys on closed_at alone, whoever the bead was
					// assigned to.
					topo := residencyTopologyForCity(cityPath, cfg, store, rigStores)
					if prev := strings.TrimSpace(info.CurrentlyProcessingBeadID); prev != "" {
						prevOpen, prevAssignee, prevClosedAt, err := prevAssignedBeadStatus(topo, prev)
						if err == nil && prevOpen && slices.Contains(sessionAssignmentIdentifiersForConfigInfo(info, cfg), prevAssignee) {
							continue
						}
						if err == nil && !prevOpen {
							if awakeStart, perr := time.Parse(time.RFC3339Nano, info.AwakeStartedAt); perr == nil &&
								!prevClosedAt.IsZero() && awakeStart.After(prevClosedAt) {
								continue
							}
						}
					}
					// ga-pvjbx3 Q1: anchor-agnostic existence check. assignedAnchor's
					// own fallback can discard every candidate but one, so comparing
					// the anchor against current_claim_bead_id checks the wrong bead
					// when this session's real self-claim is a different, legitimate
					// candidate. A fresh, uncached read for ANY in_progress work still
					// assigned to this session — independent of which bead the anchor
					// resolved to — is the correct discriminator. A scan that cannot
					// read a store cannot rule a claim out, so it retains the session
					// (the progress-stall recycle above does the same) instead of
					// reading the failure as "no claim" and killing in-flight work.
					hasClaim, err := sessionHasFreshInProgressClaim(sw, info)
					if err != nil {
						fmt.Fprintf(stderr, "session reconciler: deferring fresh cycle for %s after claim-scan failure: %v\n", name, err) //nolint:errcheck
						continue
					}
					if hasClaim {
						continue
					}
					// ga-pvjbx3 Q2: the anchor itself may have closed since the
					// stale tick-start snapshot was taken. Cycling onto an anchor
					// that is already closed or gone on a live read is pure loss, so
					// re-check it before killing. Other read failures fall through
					// to the cycle: Q1 just established a complete scan with no
					// claim, so the cycle costs no in-flight work. The same live
					// row also decides ownership: an anchor that is now unassigned
					// (blank assignee included) or owned outside this session's
					// own identifiers was released or handed off since the stale
					// snapshot, so there is nothing to cycle this session onto.
					terminal, anchorAssignee, anchorErr := freshAnchorBeadTerminal(topo, decision.AssignedWorkBeadID)
					if freshAnchorCycleSkippable(terminal, anchorAssignee, anchorErr, sessionAssignmentIdentifiersForConfigInfo(info, cfg)) {
						continue
					}
					if ran, fold := cycleAliveSessionForFreshReassign(cityPath, rec, infoByID[target.info.ID], target.tp, sp, store, cfg, cb, name, decision.AssignedWorkBeadID, decision.AssignedWorkflowRoot, clk.Now(), stdout, stderr, trace); ran && fold != nil {
						tick.apply(target.info.ID, fold)
					}
					// A refused or failed cycle must not reach the wake-stamp below: it would
					// record the new bead as current and hide the divergence from the next tick.
					continue
				}
				// selfClaimed: the session already claimed this bead itself
				// (gc hook --claim) before this tick caught up. No cycle and no
				// separate stamp here — fall through to the
				// recordCurrentBeadIDOnWake backstop below, which re-stamps
				// currently_processing_bead_id to match.
			}
			// Stamp currently_processing_bead_id so the next divergence check has
			// a baseline. Backfills legacy sessions that were already alive before
			// this metadata existed and refreshes the record after the agent
			// picks up its next bead in resume mode. Unconditional on
			// idleAssignedWorkOnly: a resume-mode session reassigned while alive
			// and idle-assigned-work-only would otherwise never refresh this
			// record, so a later crash-recovery restart could re-anchor on a
			// stale sibling bead instead of the session's actual current
			// assignment (Finding 4/#3835 review). Idempotent —
			// recordCurrentBeadIDOnWake no-ops when the bead ID is unchanged.
			if fold := recordCurrentBeadIDOnWake(target.info, sessFront, decision.AssignedWorkBeadID, decision.AssignedWorkflowRoot, stderr); fold != nil {
				tick.apply(target.info.ID, fold)
			}
			beganIdleRespawn, idleRespawnFold, observationErr := beginIdleRespawnDrainIfIdle(info, eval, dt, sp, sessFront, clk)
			tick.apply(target.info.ID, idleRespawnFold)
			if observationErr != nil {
				fmt.Fprintf(stderr, "session reconciler: deferring idle-respawn drain for %s after activity observation failure: %v\n", name, observationErr) //nolint:errcheck
			}
			if beganIdleRespawn {
				// Idle session awake only for assigned work: drained to asleep
				// (open bead) so resume-on-ready re-spawns it fresh to run its
				// own ready bead. No nudge, no cancel.
				fmt.Fprintf(stdout, "Draining session '%s': %s\n", name, idleRespawnDrainReason) //nolint:errcheck
				if trace != nil {
					trace.RecordDecision(TraceSiteReconcilerDrainDecision, TraceReasonCode(idleRespawnDrainReason), TraceOutcomeDrain, target.tp.TemplateName, name, nil)
				}
			} else if !idleAssignedWorkOnly(eval) {
				// Session is correctly awake. Cancel any non-drift drain
				// (handles scale-back-up: agent returns to desired set while draining).
				// Assigned-work-only sessions are intentionally skipped here so
				// their idle probe can run to completion (sleep-and-respawn).
				cancelSessionDrainInfo(info, sp, dt)
				clearCompletedIdleProbe(target.info.ID, dt)
			}
			if info.SleepIntent == "idle-stop-pending" {
				// Clear unconditionally on any re-wake, including
				// assigned-work-only sessions that skip the cancel/clear above so
				// their idle-respawn drain/probe can run to completion: the
				// session did new work between the mark and now, so a future
				// idle decision must re-prove idleness via
				// shouldBeginIdleDrainInfo rather than bypass it on this stale
				// authorization (Finding 2/#3835 review — an unhoisted clear let
				// reason=="idle" fall through to beginSessionDrainInfo on
				// authorization set before the work ran).
				// OPTIMISTIC fold (origin/main parity): main cleared sleep_intent with an
				// error-ignored write and folded the clear UNCONDITIONALLY (tick.apply),
				// so the local fold must survive a failed write here too. This runs on an
				// ALIVE session (the shouldWake && alive arm), which never enters
				// startCandidates, and sleep_intent is not read off the raw session bead
				// anywhere downstream this tick — so Step 5c dropped the raw
				// session.Metadata mirror. The single-key clear rides the front door's
				// SetMetadataBatch (empty-string clear), byte-equivalent to the raw
				// SetMetadata it replaced.
				tick.clearIdleStopPending(target.info.ID, sessionFrontDoor(store))
			}
		}

		if !shouldWake && target.alive {
			// No reason to be awake — begin drain.
			intent := info.SleepIntent
			// Keep-alive hold: a live session held only by `held_until` in the
			// future with no sleep_intent is running `gc runtime heartbeat` to
			// suppress its idle-timeout / max-session-age timers during a long,
			// silent operation. Unlike `gc session suspend` (which pairs the
			// hold with sleep_intent="user-hold" + state="suspended" precisely
			// so the reconciler drains it), a heartbeat hold must keep the
			// session running: entering the no-wake-reason drain below would
			// force-stop the very session the heartbeat is meant to protect once
			// defaultDrainTimeout elapses. The idle/max-age ladders already
			// defer on this same "user_hold" blocker, so leave the session alone
			// and cancel any idle/no-wake-reason drain that began before the
			// hold landed — making held_until a genuine keep-alive without
			// touching suspend, config-drift, or orphan drains. See #3994 and
			// TestReconcileSessionBeads_HeartbeatHoldSurvivesDrainTimeout.
			if intent == "" && lifecycleTimerBlockerInfo(info, clk.Now()) == "user_hold" {
				cancelSessionDrainInfo(info, sp, dt)
				continue
			}
			var reason string
			switch {
			case intent == "idle-stop-pending":
				reason = "idle"
			case intent != "":
				reason = intent
			case hasDec && decision.Reason == "idle-sleep":
				reason = "idle"
			case eval.ConfigSuppressed:
				reason = "idle"
			case configuredNames[name] && citySuspendedWithState(cfg, suspState):
				// A configured named session with no other wake reason during
				// a city-wide `gc suspend` is not orphaned or idle — its spec
				// is just scaled down. Label it like the orphan arm already
				// labels the equivalent !desired case (line ~2283/2350) so
				// downstream identity-preservation and drainReasonCancelable
				// treat this drain as suspend-class/revertible instead of a
				// generic non-wake close.
				reason = "suspended"
			default:
				reason = "no-wake-reason"
			}
			// Live-claim veto (sessionOwnsLiveClaim) for the demand-class
			// reasons: the wake verdict comes from the tick snapshot, which can
			// miss a claim the worker just made out of process. Checked before
			// the idle probe so a vetoed session is never marked
			// idle-stop-pending. Explicit sleep intents (other than the idle
			// probe's own idle-stop-pending) and suspend-class drains are not
			// vetoed, and an already-tracked drain is left to the existing
			// cancel lenses.
			if (reason == "idle" || reason == "no-wake-reason") &&
				(intent == "" || intent == "idle-stop-pending") &&
				dt.get(target.info.ID) == nil &&
				liveClaimVetoApplies(cityPath, cfg, info, suspState) {
				if vetoed, claimID := liveClaimVeto(cityPath, cfg, store, sw, info, dt, name, reason, stdout, stderr); vetoed {
					if trace != nil {
						trace.RecordDecision(TraceSiteReconcilerDrainDecision, TraceReasonCode(reason), TraceOutcomeKeptOpen, target.tp.TemplateName, name, traceRecordPayload{
							"sleep_intent": intent,
							"live_claim":   claimID,
						})
					}
					continue
				}
			}
			if reason != "idle" {
				clearCompletedIdleProbe(target.info.ID, dt)
			}
			if reason == "idle" && dt.get(target.info.ID) == nil {
				if intent != "idle-stop-pending" {
					shouldBegin, observationErr := shouldBeginIdleDrainInfo(info, eval, dt, sp)
					if observationErr != nil {
						fmt.Fprintf(stderr, "session reconciler: deferring idle drain for %s after activity observation failure: %v\n", name, observationErr) //nolint:errcheck
						continue
					}
					if !shouldBegin {
						continue
					}
				}
				if intent != "idle-stop-pending" {
					if fold := markIdleSleepPendingInfo(info, sessFront); fold != nil {
						tick.apply(target.info.ID, fold)
						info = infoByID[target.info.ID] // the drain's basis is the row as stored
					}
				}
			}
			if reason == string(sessionpkg.SleepReasonUserHold) && dt.get(info.ID) == nil {
				// A resume may have consumed this hold since the tick snapshot.
				current, err := sessFront.Get(info.ID)
				if err != nil {
					fmt.Fprintf(stderr, "session reconciler: checking hold for %s: %v\n", name, err) //nolint:errcheck
					trace.RecordDecision(TraceSiteReconcilerDrainDecision, "hold_read_failed", TraceOutcomeDeferred, target.tp.TemplateName, name, nil)
					continue
				}
				if current.Closed || current.Generation != info.Generation || current.InstanceToken != info.InstanceToken || userHoldDrainReleased(reason, current) {
					trace.RecordDecision(TraceSiteReconcilerDrainDecision, "hold_changed", TraceOutcomeSkipped, target.tp.TemplateName, name, nil)
					continue
				}
			}
			if beginSessionDrainInfo(info, sp, dt, reason, clk, defaultDrainTimeout) {
				fmt.Fprintf(stdout, "Draining session '%s': %s\n", name, reason) //nolint:errcheck
				if trace != nil {
					trace.RecordDecision(TraceSiteReconcilerDrainDecision, TraceReasonCode(reason), TraceOutcomeDrain, target.tp.TemplateName, name, traceRecordPayload{
						"sleep_intent": intent,
					})
				}
			}
		}

		// Pool-managed sessions whose runtime has exited and whose bead is in
		// a terminal sleep state (drained, or asleep from a normal idle drain)
		// must free their slot so a fresh worker can spawn for new queue work.
		// Anything else (wait-hold, pending interaction, named/singleton) is
		// preserved.
		//
		// A pre-tick ownership snapshot predates the agent's own `bd close`
		// of its last unit of work, so this gate (and the drain-ack handler
		// above) queries the live store — across the primary store AND any
		// attached rig stores — via sessionHasOpenAssignedWork to avoid
		// closing a session that still owns work. Only pool-managed sessions
		// are disposable; singleton/named controller-managed identities must
		// keep the same bead so later wake/restart happens in place instead
		// of minting a fresh canonical owner.
		//
		// A seat `gc session kill` stopped is freeable too (owner ruling B1,
		// CONTRACT C3 "Killed pool seats"), with its own work rules: a seat
		// holding no started work gives back its open claims before the work
		// read; a seat holding started work releases nothing (the read finds
		// the work, the close refuses, and the assigned-work wake restarts the
		// seat in place on its bead); and it never takes the stranded branch
		// below.
		hasAssignedWork := false
		poolFreeable := !shouldWake && !target.alive && isPoolSessionSlotFreeableInfo(info, clk.Now()) && isPoolManagedSessionInfo(info) && !isNamedSessionInfo(info)
		killedSeat := poolFreeable && strings.TrimSpace(info.SleepReason) == string(sessionpkg.SleepReasonKilled)
		if killedSeat && killedSeatSnapshotHasRoutedClaim(cfg, assignedWorkBeads, info) {
			releaseUnexecutedClaimsOnKill(sw, store, clk.Now(), info, stderr)
		}
		if poolFreeable {
			var assignedErr error
			hasAssignedWork, assignedErr = sessionHasOpenAssignedWorkForReachableStore(sw, info)
			if assignedErr != nil {
				fmt.Fprintf(stderr, "session reconciler: checking assigned work for drained %s: %v\n", name, assignedErr) //nolint:errcheck
				hasAssignedWork = true
			}
		}
		// A seat parked on pre-assigned blocked work (ga-ylpbsy.16) is not
		// stranded: no diagnostic, no repair. The assigned-work wake restarts
		// it once its work is ready; past its bound it strands as below. The
		// park ends any stranding episode an earlier tick began (a full
		// pool's fallback): its marker clears, as an alive tick's does, so a
		// later fallback ages a fresh one.
		parkedSeat, parkAccepted := false, false
		if poolFreeable && hasAssignedWork && !killedSeat {
			parkedSeat, parkAccepted = holdsParkedSeat(sw, infoByID[target.info.ID], parked[target.info.ID], clk.Now().UTC(), stderr)
		}
		if parkAccepted {
			if fold := clearStrandedEventMarker(store, infoByID[target.info.ID], snapshot, stderr); fold != nil {
				tick.apply(target.info.ID, fold)
			}
		}
		if poolFreeable && hasAssignedWork && !killedSeat && !parkedSeat {
			// The runtime is gone but the session bead still owns
			// in_progress work — almost always a CLI process that
			// exited or hung without going through the clean drain
			// path. The close gate below correctly preserves the
			// pool slot, but without an event there is no signal
			// for operators or downstream recovery agents that this
			// happened. Emit a single diagnostic per session bead
			// generation; the throttle marker on the bead itself
			// keeps subsequent reconciler ticks quiet.
			if fold := emitSessionStrandedDiagnostic(store, sw, infoByID[target.info.ID], snapshot, target.tp.TemplateName, rec, clk, stderr); fold != nil {
				tick.apply(target.info.ID, fold)
			}
			// Beyond diagnosis: once THIS stranding episode has been confirmed
			// across the confirmation window (stranded_event_emitted_at aged past
			// strandedRepairConfirmGrace) and the store read is non-degraded,
			// REPAIR the leak — unassign/reopen the stranded work so the pool can
			// reclaim it, then close the session bead to free the slot. The
			// storeQueryPartial gate ensures a transient store miss can never clear
			// a live claim. The confirmation window tracks CONTINUOUS non-liveness:
			// clearStrandedEventMarker (invoked on every alive tick and every
			// accepted park, above) drops the marker the instant the session is
			// seen alive again or parks, so a worker
			// that stranded, was respawned on this same bead, and recovered must
			// re-age a FRESH marker here — a recovered-then-drained worker cannot
			// fire the repair on the first episode's stale timestamp. Reuses
			// unclaimWorkAssignedToRetiredSessionInfo, the Info form of the same detach primitive
			// named-session retirement uses.
			if !storeQueryPartial &&
				repairStrandedPoolWorkerBead(sw, store, infoByID[target.info.ID], clk, stderr) {
				tick.markClosed(target.info.ID)
				pruneAgentHomeWorktreeIfSafeInfo(infoByID[target.info.ID], cityPath, cfg, stderr)
			}
		}
		if poolFreeable && !hasAssignedWork {
			// Close through closeSeat, work-gated: its gate reads the tick's
			// SeatWork (no I/O) and the close-time re-read, and the preserved
			// sleep_reason passes through as the close_reason below.
			//
			// Preserve the original sleep_reason (idle / idle-timeout / drained)
			// on the closed bead for forensic fidelity; fall back to "drained"
			// when the metadata is missing. Ops can then distinguish a natural
			// idle-timeout recycle from an explicit drain in the closed record.
			closeReason := strings.TrimSpace(info.SleepReason)
			if closeReason == "" {
				closeReason = "drained"
			}
			if closeSeat(store, sw, infoByID[target.info.ID], closeWhy{reason: closeReason, gate: closeGated}, clk.Now().UTC(), stderr) {
				// Store-only close family: mirror the close onto the snapshot
				// (write-returns-Info) so a later reader sees Closed=true.
				tick.markClosed(target.info.ID)
				// Pool worktrees are transient by design — reclaim disk
				// when the session bead is retired. Skipped under safety
				// gates (uncommitted, unpushed) and overridable
				// via cfg.Daemon.AutoPruneWorkerDir.
				pruneAgentHomeWorktreeIfSafeInfo(infoByID[target.info.ID], cityPath, cfg, stderr)
			}
		}
	}
	recordPhase(TraceSiteSessionReconcileWakeSleep, "session_reconcile.apply_wake_sleep_decisions", phaseStart, map[string]any{
		"wake_target_count":     len(wakeTargets),
		"start_candidate_count": len(startCandidates),
	})

	// Flush green ticks so episode state clears even when all sessions for a
	// provider are already alive (and never enter the shouldWake && !alive path).
	if gate != nil {
		for _, p := range phSnap.healthyProviders() {
			gate.recordGreenTick(p)
		}
	}

	if ctx != nil && ctx.Err() != nil {
		return 0
	}

	phaseStart = time.Now()
	plannedWakes := executePlannedStartsTraced(
		ctx, startCandidates, cfg, desiredState, sp, store, cityName,
		cityPath,
		clk, rec, startupTimeout, stdout, stderr, trace,
		effectiveStartOptions...,
	)
	startedThisTick = plannedWakes
	capacityGuard.recordTick(trace, rec, stderr)
	recordPhase(TraceSiteSessionReconcileStartExecution, "session_reconcile.execute_planned_starts", phaseStart, map[string]any{
		"start_candidate_count": len(startCandidates),
		"planned_wake_count":    plannedWakes,
	})

	if ctx != nil && ctx.Err() != nil {
		return plannedWakes
	}

	// Phase 2: Advance all in-flight drains. The drain scan reads the coherent
	// typed snapshot (write-returns-Info keeps it current through Phase 1), not
	// the raw working beads — so it observes the same post-forward-pass state the
	// old &orderedBeads[i] aliases carried, without holding a raw pointer map.
	phaseStart = time.Now()
	infoLookup := func(id string) (sessionpkg.Info, bool) {
		info, ok := infoByID[id]
		return info, ok
	}
	// Planned starts already ran. Drop suspend drains that the resume made
	// stale before the scan can arm GC_DRAIN_ACK on the replacement process.
	cancelResumedSuspendDrains(dt, sp, infoLookup, wakeEvals, cfg, citySuspendedWithState(cfg, suspState), trace)
	advanceSessionDrainsWithSessionsTraced(cityPath, dt, sp, store, infoLookup, wakeEvals, cfg, clk, trace)
	clearMissingIdleProbes(dt, infoByID)
	// Drain-skip lines print on transition (session_drain_skip_log.go); a
	// session this pass saw without a skip is re-armed here.
	dt.sweepDrainSkips(infoByID, clk.Now())
	recordPhase(TraceSiteSessionReconcileDrainAdvance, "session_reconcile.advance_drains", phaseStart, map[string]any{
		"ordered_session_count": len(orderedRows),
		"wake_eval_count":       len(wakeEvals),
	})

	// Fold the post-tick Info snapshot back onto the carrier so the RESULTS trace
	// recorder observes the tick's in-memory heals/dedup-retires/closes (restoring
	// the post-tick observation the old in-place raw-bead mutation provided). No
	// store/wake/event effect — the openInfos carrier is a trace read surface.
	snapshot.WriteBackReconcileInfos(infoByID)

	return plannedWakes
}

func cachedSessionPeek(cityPath string, store beads.Store, sp runtime.Provider, cfg *config.City, target string, processNames []string) func(lines int) (string, error) {
	var (
		cached      bool
		cachedLines int
		content     string
	)
	return func(lines int) (string, error) {
		if cached && cachedLines >= lines {
			return content, nil
		}
		nextContent, nextErr := workerSessionTargetPeekWithConfig(cityPath, store, sp, cfg, target, lines, processNames)
		if nextErr != nil {
			return nextContent, nextErr
		}
		// Cache only successful peeks; transient capture errors must not
		// suppress a later rate-limit classifier in the same reconcile tick.
		content = nextContent
		cachedLines = lines
		cached = true
		return content, nil
	}
}

// attachedOrDialogDismissed reports whether progress-stalled session id is to
// be left alone this tick: a human is attached to it, its attachment could not
// be read (attachErr), or it was parked on a blocking dialog the runtime knows
// and that dialog was dismissed. The provider session-limit chooser, for one,
// never closes by itself and freezes the session while every liveness surface
// reads green. It folds the dismissal's attempt count onto the tick.
func (t *reconcileTick) attachedOrDialogDismissed(
	ctx context.Context,
	id string,
	attached bool,
	attachErr error,
	sp runtime.Provider,
	front *sessionpkg.Store,
	name string,
	tp TemplateParams,
	rec events.Recorder,
	stderr io.Writer,
) bool {
	if attachErr != nil {
		// Fail safe: an unreadable attachment check must not recycle a
		// session a human may be attached to. Mirrors the claim-check
		// guard in the caller — skip the destructive action on error rather
		// than assume the session is unattended.
		fmt.Fprintf(stderr, "session reconciler: checking attachment before progress-stall recycle for %s: %v\n", name, attachErr) //nolint:errcheck
		return true
	}
	if attached {
		return true
	}
	dismissed, next := dismissStalledSessionDialog(ctx, sp, front, t.infoByID[id], name, tp.TemplateName, tp.DisplayName(), rec, stderr)
	t.set(id, next)
	return dismissed
}

// resetDialogDismissAttemptsOnProgress returns the Info to fold for a session
// that is not stalled. One seen progressing has its dialog-dismiss attempts
// reset, so a later, unrelated dialog stall gets the whole dismissal budget,
// not what this one left. Unknown activity is not progress and changes
// nothing.
func resetDialogDismissAttemptsOnProgress(front *sessionpkg.Store, info sessionpkg.Info, lastActivity time.Time, lastActivityErr error, stderr io.Writer) sessionpkg.Info {
	if lastActivityErr != nil || lastActivity.IsZero() || info.DialogDismissAttempts == 0 {
		return info
	}
	return recordDialogDismissAttempts(front, info, 0, stderr)
}

// dismissStalledSessionDialog has the runtime dismiss a blocking dialog a
// progress-stalled session is parked on (runtime.MidSessionDialogDismisser),
// fenced to the incarnation info's row names. The runtime looks at the
// session's screen and sends keys only when a dialog it knows is the active
// bottom block (runtime.MidSessionDialogShowing), and sends them under the
// session's nudge lock, so the dismissal cannot race a nudge clearing the
// same dialog. The caller has ruled out an attached human and a pending
// interaction.
//
// It reports whether a dialog was dismissed, in which case the caller skips
// this tick's recycle, and returns the Info to fold onto the tick. It sends
// nothing when the session's backend has no dismisser or the stall's
// dismissal budget is spent; a failed dismissal is logged. Either way the
// stall gates then decide as they would have. A dismissal records
// session.dialog_dismissed and spends one attempt of the budget, which
// resets once the session progresses.
func dismissStalledSessionDialog(
	ctx context.Context,
	sp runtime.Provider,
	front *sessionpkg.Store,
	info sessionpkg.Info,
	name, template, subject string,
	rec events.Recorder,
	stderr io.Writer,
) (bool, sessionpkg.Info) {
	if info.DialogDismissAttempts >= stalledSessionDialogDismissMaxAttempts {
		return false, info
	}
	dismisser, ok := runtime.MidSessionDialogDismisserFor(sp, name)
	if !ok {
		return false, info
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if fence, ok := sessionpkg.InputFenceFor(info); ok {
		ctx = runtime.WithInputFence(ctx, fence)
	}
	dismissed, err := dismisser.DismissMidSessionDialog(ctx, name)
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: dismissing blocking dialog on progress-stalled session %s: %v\n", name, err) //nolint:errcheck
		return false, info
	}
	if !dismissed {
		return false, info
	}
	next := recordDialogDismissAttempts(front, info, info.DialogDismissAttempts+1, stderr)
	rec.Record(events.Event{
		Type:    events.SessionDialogDismissed,
		Actor:   "gc",
		Subject: subject,
		Message: "dismissed a blocking dialog on a progress-stalled session",
		Payload: api.SessionLifecyclePayloadJSON(info.ID, template, "dialog dismissed"),
	})
	fmt.Fprintf(stderr, "session reconciler: %s progress-stalled at a blocking dialog; dismissed it instead of recycling (attempt %d of %d)\n", name, next.DialogDismissAttempts, stalledSessionDialogDismissMaxAttempts) //nolint:errcheck
	return true, next
}

// recordDialogDismissAttempts persists n, clamped to the budget, as the
// session's dialog-dismiss attempts and returns the Info to fold onto the
// tick. It writes nothing when the row already holds n. A failed write is
// logged, and the returned Info then reflects the store (ApplyPatchInfo
// returns its input on a failed write), so the budget never advances past a
// write the store refused.
func recordDialogDismissAttempts(front *sessionpkg.Store, info sessionpkg.Info, n int, stderr io.Writer) sessionpkg.Info {
	n = min(n, stalledSessionDialogDismissMaxAttempts)
	if info.DialogDismissAttempts == n {
		return info
	}
	next, err := front.ApplyPatchInfo(info, sessionpkg.MetadataPatch{dialogDismissAttemptsMetadataKey: strconv.Itoa(n)})
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: recording dialog-dismiss attempts for %s: %v\n", info.ID, err) //nolint:errcheck
	}
	return next
}

func rateLimitAliveFromObservation(alive bool, err error) bool {
	if err != nil {
		return false
	}
	return alive
}

// resolvePreservedConfiguredNamedSessionTemplate resolves the template for a
// preserved configured named session. It returns the resolved params plus the
// session Info the params were resolved from as the SECOND value on EVERY path
// — success and error alike — because bindNamedSessionTriggerBead may have
// cleared a stale trigger stamp durably before the resolve. Callers must fold
// that Info back onto their snapshot (write-returns-Info, Step 6d): a caller
// that keeps its pre-call Info re-injects the cleared stamp downstream (env at
// buildPreparedStartWithWorkDirResolver, gascity#4373). On the bind-error and
// every early-error path the returned Info is the unchanged input.
func resolvePreservedConfiguredNamedSessionTemplate(
	cityPath, cityName string,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	trigger warmClaimTriggerResolver,
	openInfos []sessionpkg.Info,
	info sessionpkg.Info,
	clk clock.Clock,
	stderr io.Writer,
) (TemplateParams, sessionpkg.Info, error) {
	if cityPath == "" {
		cityPath = "."
	}
	if cityName == "" && cfg != nil {
		cityName = cfg.EffectiveCityName()
	}
	identity := namedSessionIdentityInfo(info)
	spec, ok := findNamedSessionSpec(cfg, cityName, identity)
	if !ok || spec.Agent == nil {
		return TemplateParams{}, info, fmt.Errorf("configured named session %q not found", identity)
	}
	bp := newAgentBuildParams(cityName, cityPath, cfg, sp, clk.Now().UTC(), store, stderr)
	bp.sessionBeads = newSessionBeadSnapshotFromInfos(openInfos)
	if bound, bindErr := bindNamedSessionTriggerBead(store, trigger, info, cityName); bindErr != nil {
		if stderr != nil {
			fmt.Fprintf(stderr, "session reconciler: named session %s trigger bead %s: %v (continuing with existing stamp)\n", identity, info.TriggerBeadID, bindErr) //nolint:errcheck
		}
	} else {
		info = bound
	}
	tp, err := resolveConfiguredNamedSessionTemplate(bp, spec, identity, info)
	if err != nil {
		return TemplateParams{}, info, err
	}
	installAgentSideEffects(bp, spec.Agent, tp, stderr)
	return tp, info, nil
}

// resolveConfiguredNamedSessionTemplate is the resolution half of
// resolvePreservedConfiguredNamedSessionTemplate: info's template under bp
// for spec, with the named adjustments. It never rebinds the trigger bead
// (no store write) and installs no agent side effects; the v2 start's
// resolver calls it directly.
func resolveConfiguredNamedSessionTemplate(bp *agentBuildParams, spec namedSessionSpec, identity string, info sessionpkg.Info) (TemplateParams, error) {
	fpExtra := buildFingerprintExtra(spec.Agent)
	tp, err := resolveTemplateForSessionBeadInfo(bp, spec.Agent, identity, fpExtra, info)
	if err != nil {
		return TemplateParams{}, err
	}
	tp.Alias = identity
	tp.TemplateName = namedSessionBackingTemplate(spec)
	tp.InstanceName = identity
	tp.ConfiguredNamedIdentity = identity
	tp.ConfiguredNamedMode = spec.Mode
	if tp.Env == nil {
		tp.Env = make(map[string]string)
	}
	tp.Env["GC_TEMPLATE"] = namedSessionBackingTemplate(spec)
	tp.Env["GC_ALIAS"] = identity
	tp.Env["GC_AGENT"] = identity
	tp.Env["GC_SESSION_ORIGIN"] = "named"
	return tp, nil
}

// sessionHasOpenAssignedWorkForConfigInfo uses the same configured-named-session
// fallback identity strategy as sessionAssigneeMatches, but queries every store
// the city serves instead of a single configured reachable store. Use this
// cross-store query for cleanup-of-record paths that must not orphan work in any
// attached store; callers preserve fail-closed behavior by refusing close
// decisions on query errors.
//
// "Every store" is the residency resolver's answer, not a range over the rig
// map. This gate sits on the CLOSE-then-release lane — it decides whether a
// session bead may be retired, and the retired-session sweep releases whatever
// that session still holds — so a leg it cannot see is a claim released under a
// live worker. On a work-led plane the relocated binding was exactly such a leg
// (ga-j4ob9), and this gate was invisible to the boundary census too, because it
// ranged a map rather than calling a named enumerator.
func sessionHasOpenAssignedWorkForConfigInfo(sw *SeatWork, info sessionpkg.Info) (bool, error) {
	return sessionHasOpenAssignedWorkInStores(sw, releaseScope(info, sw.Legs().cfg))
}

// sessionHasInProgressAssignedWorkForConfig reports only claimed work for
// progress-stall recycle. Open assigned work has not been claimed yet and must
// not suppress claim-less parked-session recovery.
func sessionHasInProgressAssignedWorkForConfig(sw *SeatWork, info sessionpkg.Info) (bool, error) {
	return sessionHasAssignedWorkInStoresForStatuses(sw, releaseScope(info, sw.Legs().cfg), []string{"in_progress"})
}

// idleRespawnAckUnsafeToStop revalidates the two facts that can change after
// an idle-respawn acknowledgement was published: the worker may have claimed
// its assigned bead, or it may have resumed runtime activity. A missing
// in-memory drain record means the controller cannot establish the activity
// boundary that licensed the acknowledgement, so recovery fails closed.
func idleRespawnAckUnsafeToStop(
	cityPath string,
	cfg *config.City,
	store beads.Store,
	sw *SeatWork,
	info sessionpkg.Info,
	sp runtime.Provider,
	dt *drainTracker,
	name string,
) (bool, string, error) {
	holdsClaim, err := sessionHasInProgressAssignedWorkForConfig(sw, info)
	if err != nil {
		return true, "claim-observation-error", err
	}
	if holdsClaim {
		return true, "claimed-work", nil
	}
	if dt == nil {
		return true, "missing-drain-state", nil
	}
	ds := dt.get(info.ID)
	if ds == nil || ds.reason != idleRespawnDrainReason {
		return true, "missing-drain-state", nil
	}
	lastActivity, err := workerSessionTargetLastActivityWithConfig(cityPath, store, sp, cfg, name)
	if err != nil {
		return true, "activity-observation-error", err
	}
	if lastActivity.After(ds.startedAt) {
		return true, "activity-resumed", nil
	}
	return false, "", nil
}

// healAliveConfirmer is the liveness the state heal reads for a row, one per
// reconcile pass. A runtime read alive that would wake an asleep row is
// confirmed on a fresh read first (mc-pvonx): the tick's read can be served
// from a listing taken before another process stopped the runtime (the tmux
// state cache after a `gc session kill`), and a heal on it wrote state=awake
// over the killed row, which the next pass restarted in place on its claim
// instead of freeing the slot. A fresh read that fails wakes nothing. The
// pass's first confirmation fixes since, so a later one reuses a refreshed
// snapshot an earlier one published rather than each paying for a refresh. A
// provider may prove an absent name without publishing (tmux's presence-only
// listing), so each absent confirmation pays its own cheap listing.
type healAliveConfirmer struct {
	sp    runtime.Provider
	since time.Time
}

// alive is the liveness the heal reads for info's row, read alive.
func (c *healAliveConfirmer) alive(info sessionpkg.Info, name string, processNames []string, alive bool) bool {
	if !alive || strings.TrimSpace(info.MetadataState) != string(sessionpkg.StateAsleep) {
		return alive
	}
	if c.since.IsZero() {
		c.since = time.Now()
	}
	fresh, err := runtime.ObserveLivenessSince(c.sp, name, processNames, c.since)
	return err == nil && fresh.Alive
}

// sessionHasOpenAssignedWorkForReachableStore reports whether any open or
// in-progress work bead is assigned to the given session on sw's legs. It
// fails CLOSED on a leg that could not be read: a smaller answer presented as
// authoritative is "the session holds nothing", and the drain arm acts on it
// (gc-ft31x: retain rather than reap).
func sessionHasOpenAssignedWorkForReachableStore(sw *SeatWork, info sessionpkg.Info) (bool, error) {
	return sw.has(seatWorkQuery{scope: releaseScope(info, sw.Legs().cfg), statuses: seatWorkStatuses})
}

// firstOpenAssignedWorkBeadForReachableStore is
// sessionHasOpenAssignedWorkForReachableStore's query answering with the
// first open or in-progress bead it finds.
func firstOpenAssignedWorkBeadForReachableStore(sw *SeatWork, info sessionpkg.Info) (beads.Bead, bool, error) {
	return sw.first(seatWorkQuery{scope: releaseScope(info, sw.Legs().cfg), statuses: seatWorkStatuses})
}

// sessionHasOpenAssignedWorkForReachableStoreForCloseGate is the drain-ack
// close-gate form of sessionHasOpenAssignedWorkForReachableStore: the same
// SeatWork and ReleaseScope, but the query additionally excludes the
// session's own mol-do-work "drain" step. That
// step's title is literally "Close drain step and signal completion" — counting
// it as assigned work means a session that has already signaled completion is
// judged to still have work, so the session bead never closes and the pool
// controller respawns a fresh session onto the same still-open step forever.
//
// The exclusion is this query's alone: the other seat-work questions gate
// unrelated decisions (config-drift drain deferral, the max-session-age timer,
// the pool-slot-freeable check, wake-on-assigned-work), and none of those
// should start ignoring a session's own drain step. Use this function
// (and closeSeat's notOwnDrainStep keep)
// ONLY from the drain-ack finalize path.
// The identifier set here stays NARROW deliberately: {ID, session_name,
// configured_named_identity} plus the session's stable alias
// (stableAssignmentAliasForConfigInfo), which a namepool member or canonical
// singleton claims under. Widening it to every alias looks attractive — an
// alias-form claim landing between a drain-ack kill and this close would be
// stranded in_progress under a dead owner — but it collides with a stronger
// invariant: a transient pool SLOT alias ("gascity/gc.run-operator-1") is a
// REBINDING name, not an owner, and TestAssignmentGuardsIgnoreTransientPoolSlotAliases
// pins that no guard may honor one. Honoring slot-form ownership would let a
// rebind shield or inherit a dead session's claim (#4981/#5241), which is the
// worse ambiguity. The upstream fix unaliases transient slots so real claims
// arrive in session-name form, which this set already sees.
//
// The escalation's KILL gate uses the wide set instead
// (drainAckAssigneeIdentities): over-refusing a kill merely leaves a row wedged,
// which is the safe direction, whereas under-refusing one ends a live agent's
// turn.
func sessionHasOpenAssignedWorkForReachableStoreForCloseGate(sw *SeatWork, info sessionpkg.Info) (bool, error) {
	return seatHasWorkForCloseGate(sw, releaseScope(info, sw.Legs().cfg))
}

// seatHasWorkForCloseGate is the close-gate existence probe over scope:
// open or in_progress work, the seat's own drain step excluded.
func seatHasWorkForCloseGate(sw *SeatWork, scope workScope) (bool, error) {
	return sw.has(seatWorkQuery{scope: scope, statuses: seatWorkStatuses, keep: notOwnDrainStep})
}

func notOwnDrainStep(store beads.Store, b beads.Bead) (bool, error) {
	return !isSessionOwnDrainStepBead(store, b), nil
}

// isSessionOwnDrainStepBead reports whether item is a mol-do-work "drain" step
// bead: gc.step_ref's final dot-separated segment is "drain" AND its molecule
// root (gc.root_bead_id) was compiled from the mol-do-work formula. The store
// writes gc.step_ref formula-qualified (e.g. "mol-do-work.drain"), never the
// bare step id, so the match is on the LAST segment, not the whole string.
// The formula pin below already narrows to mol-do-work, so this
// segment check only has to identify "this is the drain step", not re-pin the
// formula itself. The match is deliberately narrow — it must not match
// any other step, including one that happens to reuse the literal step id
// "drain" in an unrelated formula. The identifiers-scoped assignee filter
// upstream already guarantees any matching item is assigned to THIS session,
// so no separate "is this session's own molecule" check is needed beyond
// confirming the step/formula shape itself.
func isSessionOwnDrainStepBead(store beads.Store, item beads.Bead) bool {
	stepRef := strings.TrimSpace(item.Metadata[beadmeta.StepRefMetadataKey])
	if idx := strings.LastIndex(stepRef, "."); idx >= 0 {
		stepRef = stepRef[idx+1:]
	}
	if stepRef != "drain" {
		return false
	}
	rootID := strings.TrimSpace(item.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" || store == nil {
		return false
	}
	root, err := store.Get(rootID)
	if err != nil {
		return false
	}
	return drainStepRootFormulaName(root) == "mol-do-work"
}

// drainStepRootFormulaName mirrors internal/api's workflowFormulaName (root.Ref,
// falling back to gc.formula_name, falling back to the root bead's own ID) — the
// canonical way this codebase names the formula a molecule root was compiled
// from (see internal/formula/compile.go's rootStep stamping).
func drainStepRootFormulaName(root beads.Bead) string {
	if name := strings.TrimSpace(root.Ref); name != "" {
		return name
	}
	if name := strings.TrimSpace(root.Metadata[beadmeta.FormulaNameMetadataKey]); name != "" {
		return name
	}
	return root.ID
}

// sessionHasAwakeAssignedWorkForReachableStore reports whether assigned work
// should keep a session awake: in-progress work always counts, held or not,
// while open work counts only when it is ready (unblocked, not deferred, and not
// ready-excluded) and not parked on a dispatch hold (assignedOpenWorkHeld).
func sessionHasAwakeAssignedWorkForReachableStore(sw *SeatWork, info sessionpkg.Info) (bool, error) {
	scope := releaseScope(info, sw.Legs().cfg)
	if sw == nil || sw.ids == nil {
		// The legacy tick's read: it only picks the legs (readiness is not
		// sw's to answer; a leg with no open or in_progress row for the seat
		// holds no awake work), and each identity and tier is probed live.
		legs, unknown := sw.stores(seatWorkQuery{scope: scope, statuses: seatWorkStatuses})
		for _, s := range legs {
			if has, err := sessionHasAwakeAssignedWorkInStoreByIdentifiers(s, scope.scopeIDs()); err != nil || has {
				return has, err
			}
		}
		return false, unknown
	}
	// One seat's live read (a v2 effect's L5, a one-shot command): it lists
	// every leg, identity and status at once, so it answers the in-progress
	// half itself; the ready query, which a SeatWork cannot answer, runs
	// only where the seat holds open rows, concurrently. On a slow store the
	// answer costs two round trips, not one per identity, status and tier in
	// series, which outran v2's 5s fence bound for a seat holding only
	// non-ready work (mc-m4fgc).
	if hits, err := sw.snapshot(seatWorkQuery{scope: scope, statuses: []string{"in_progress"}}, true); len(hits) > 0 || err != nil {
		return len(hits) > 0, err
	}
	open, unknown := sw.snapshot(seatWorkQuery{scope: scope, statuses: []string{"open"}}, false)
	return readyAssignedWorkIn(open, unknown)
}

// readyAssignedWorkIn reports whether the ready query, run once per (leg,
// assignee) that holds an open row in open, concurrently and on both tiers,
// finds unheld non-session work; unknown is the seat read's incomplete
// legs, which fail the answer closed when nothing is found.
func readyAssignedWorkIn(open []seatWorkHit, unknown error) (bool, error) {
	type probe struct {
		store    beads.Store
		assignee string
	}
	var probes []probe
	seen := make(map[probe]bool)
	for _, hit := range open {
		p := probe{store: hit.store, assignee: strings.TrimSpace(hit.bead.Assignee)}
		if !seen[p] {
			seen[p] = true
			probes = append(probes, p)
		}
	}
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		found bool
		errs  = unknown
	)
	for _, p := range probes {
		for _, tier := range []beads.TierMode{beads.TierIssues, beads.TierWisps} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				has, err := func() (has bool, err error) {
					defer recoverLeg(&err, "ready assigned work", log.Writer()) // a panic counts as work
					return sessionHasReadyAssignedWorkForTier(p.store, p.assignee, tier)
				}()
				mu.Lock()
				defer mu.Unlock()
				found = found || has
				errs = errors.Join(errs, err)
			}()
		}
	}
	wg.Wait()
	if found {
		return true, nil
	}
	return false, errs
}

// firstOpenClaimableAssignedWorkBeadForReachableStore returns the first OPEN,
// claimable-now work bead still assigned to the given session in the store the
// session's configured agent can query, plus whether one was found. "Claimable"
// here means open and not blocked, deferred or held — the open arm of the
// drain-ack anomaly classifier (drainAckClaimableAnomalyBead), which suppresses
// only provably-non-claimable rows. Returns (zero-bead, false, nil) when nothing
// matches.
//
// now is the tick instant the deferral half of the claimability predicate is
// evaluated at, threaded from the reconciler's clock so a frozen-clock harness
// drives it the same way the divergence half's ops.Now seam does. One instant is
// read for the whole walk, so every leg answers as of the same moment.
func firstOpenClaimableAssignedWorkBeadForReachableStore(sw *SeatWork, info sessionpkg.Info, now time.Time) (beads.Bead, bool, error) {
	if now.IsZero() {
		now = time.Now()
	}
	q := seatWorkQuery{scope: releaseScope(info, sw.Legs().cfg), statuses: []string{"open"}, keep: func(s beads.Store, b beads.Bead) (bool, error) {
		if isSessionOwnDrainStepBead(s, b) {
			return false, nil
		}
		suppress, err := openAssignedRowProvablyNonClaimable(s, b, now)
		return !suppress, err
	}}
	return sw.first(q)
}

// openAssignedRowProvablyNonClaimable reports whether an OPEN assigned row is
// provably non-claimable, and so may be suppressed instead of reported as a
// strand. It carries the open arm's entire suppression policy, lifted out of the
// walk above so that walk stays a scan and this stays a decision.
//
// classifyDemandRowClaimability (the predicate the demand/claim-divergence half
// also answers with) names WHY a row is not claimable, and each cause gets the
// treatment its evidence deserves:
//
//   - deferred — a future defer_until and bd's deferred status (dated or not)
//     are fresh bead-local fields, never stale, so this is PROOF: no worker
//     could have claimed the row and draining past it was correct pull.
//   - held — a canonical dispatch hold label (beadmeta.HasDispatchHold) is a
//     fresh bead-local field too, and the hook refuses to serve a held row on
//     every path, so this is PROOF as well: draining past it was correct pull.
//   - status_blocked — bd itself parked the row (status "blocked", read back from
//     Bead.SourceStatus because the read folds it to "open"). A fresh bead-local
//     field, and the seat's ready query excludes the row whatever its
//     dependencies, so this is PROOF with no dependency read: draining past it
//     was correct pull.
//   - blockedness_unproven — bd's is_blocked projection reads STALE-CAPABLE true,
//     or (the production reading) is absent entirely. Neither is proof, so the
//     row's real blockedness is settled against live deps first
//     (beadHasUnmetPlainBlocksDep), exactly as the divergence half settles it —
//     one shared derivation, so suppression reaches every store class rather than
//     only the cache-enriched reads that carry the column.
//   - claimable — bd's projection says explicitly unblocked and nothing else
//     bead-local excludes the row; it fires.
//
// Fails CLOSED on a dep-read error: the error is returned rather than read as "no
// blocker", so the caller surfaces it instead of manufacturing the alarm from an
// unreadable store. Know how far that reaches: it is wide precisely because the
// production reading is ABSENT, so every non-deferred row settles against live
// deps. The error returns straight out of the seat's SeatWork query
// (firstOpenClaimableAssignedWorkBeadForReachableStore), abandoning every
// remaining row, identifier and leg. So ONE unreadable row suppresses the seat's entire open-arm scan
// for that finalize — which is one-shot (finalizeDrainAckStoppedSession), so the
// alarm is dropped rather than retried, and a suppression that broad is not the
// "provably non-claimable" proof this helper otherwise insists on. That polarity
// and granularity are nonetheless the house treatment of this read shape, not a
// local choice: cmd_ready.go's readyBlockedByForRows returns the error when a
// blocking edge's target will not resolve rather than counting it as "no
// blocker" — failing the whole ready query — because such an edge is a real
// fault and not an absence. The most-urgent class never pays for it (the
// in_progress arm is probed first and consults no dependencies), and the
// polarity is pinned by
// TestReconcileSessionBeads_DrainAckDepConfirmReadErrorNoFireAndLogsError.
func openAssignedRowProvablyNonClaimable(store beads.Store, item beads.Bead, now time.Time) (bool, error) {
	switch classifyDemandRowClaimability(item, now) {
	case demandRowDeferred, demandRowHeld, demandRowStatusBlocked:
		return true, nil
	case demandRowBlockednessUnproven:
		return beadHasUnmetPlainBlocksDep(store, item.ID)
	default:
		// Claimable, and any cause added to the predicate later. Suppressing
		// nothing is the safe polarity for this arm: an unrecognized cause FIRES,
		// so a strand is never silenced by a case this switch has not learned yet.
		return false, nil
	}
}

// firstInProgressAssignedWorkBeadForReachableStore walks EVERY reachable leg for
// an in_progress work bead assigned to one of the draining session's identifiers
// and returns the first one — the in_progress arm of the drain-ack anomaly
// classifier. It does NOT attempt to distinguish a genuine strand from a benign
// live-sibling claim: an in_progress row assigned to the seat always fires (see
// drainAckClaimableAnomalyBead — a false negative is worse than the residual
// false-positive). Returns (zero-bead, false, nil) when the seat holds no
// in_progress row (only its own drain step and session beads are skipped).
func firstInProgressAssignedWorkBeadForReachableStore(sw *SeatWork, info sessionpkg.Info) (beads.Bead, bool, error) {
	return sw.first(seatWorkQuery{scope: releaseScope(info, sw.Legs().cfg), statuses: []string{"in_progress"}, keep: notOwnDrainStep})
}

// Unknown-state throttle markers. unknownStateFirstSeenKey records when the
// reconciler first observed the current unrecognized state and
// unknownStateValueKey records the raw value it was seen with; together they
// gate the diagnostic to first sight and state transitions (not every tick,
// #2389) and survive reconciler restarts (#2085) so the first-seen clock and
// its escalation are queryable off the bead (#1497). unknownStateEscalatedKey
// guards the single past-threshold escalation emit.
const (
	unknownStateFirstSeenKey = "unknown_state_first_seen"
	unknownStateValueKey     = "unknown_state_value"
	unknownStateEscalatedKey = "unknown_state_escalated_at"
)

// unknownStateEscalationAge is how long a session bead may sit in an
// unrecognized state before the reconciler re-emits session.unknown_state with
// escalated=true. The forward-compat skip still defers all action; escalation
// is a signal for operators and pack-level subscribers, never an auto-mutation.
const unknownStateEscalationAge = 30 * time.Minute

// emitSessionUnknownStateDiagnostic surfaces a session bead whose metadata
// state the reconciler does not recognize. The caller preserves the
// forward-compatible skip (an older reconciler ignores a newer writer's state
// rather than crashing) and finishes this binary's own interrupted closes
// before it (finishInterruptedClose), so a half-closed row the finisher closes
// never reaches it. This turns the per-tick stderr line into a throttled
// signal. It logs and records events.SessionUnknownState only on
// first sight or when the raw state changes to a different unrecognized value,
// then re-records once with escalated=true after the bead has sat unrecognized
// past unknownStateEscalationAge. Throttle state is read off the projected typed
// Info mirrors (info.UnknownStateFirstSeen / _Value / _EscalatedAt) and stamped
// durably via the session front door so the throttle and the escalation clock
// survive reconciler restarts. It never mutates session state — escalation is a
// notification, not a recovery action (keep judgment out of Go).
//
// It returns the metadata patch it stamped so the caller folds it onto the tick
// snapshot (write-returns-Info; the stranded-diagnostic sibling shape), or nil
// when it neither transitioned nor escalated this tick. Like
// emitSessionStrandedDiagnostic it folds the same patch onto the (possibly
// reused) OpenForReconcile snapshot row before returning, so a reused snapshot
// carries the marker even when the durable write fails.
func emitSessionUnknownStateDiagnostic(
	store beads.Store,
	info sessionpkg.Info,
	snapshot *sessionBeadSnapshot,
	rec events.Recorder,
	clk clock.Clock,
	stderr io.Writer,
) sessionpkg.MetadataPatch {
	// Report the raw, untrimmed state: classification (isKnownStateInfo) keys off
	// the raw value, so a known value wrapped in whitespace like " active " is
	// skipped as unrecognized and must surface verbatim, not trimmed to "active".
	// This matches SessionUnknownStatePayload.State's documented "raw ... value"
	// contract and the raw comparison the transition/value markers below use.
	state := info.MetadataState
	name := strings.TrimSpace(info.SessionNameMetadata)
	now := clk.Now().UTC()

	fold := sessionpkg.MetadataPatch{}
	setMarker := func(key, value string) {
		fold[key] = value
		if err := sessionFrontDoor(store).SetMarker(info.ID, key, value); err != nil {
			fmt.Fprintf(stderr, "session reconciler: stamping unknown-state marker %s on %s: %v\n", key, info.ID, err) //nolint:errcheck // best-effort stderr
		}
	}
	emit := func(escalated bool, firstSeen time.Time) {
		if rec == nil {
			return
		}
		rec.Record(sessionUnknownStateEvent(info, now, firstSeen, escalated))
	}

	firstSeenRaw := strings.TrimSpace(info.UnknownStateFirstSeen)
	transition := firstSeenRaw == "" || info.UnknownStateValue != info.MetadataState
	if transition {
		// First sight, or the unrecognized state changed to a different value:
		// (re)stamp the first-seen clock, log once, emit, and clear any prior
		// escalation guard so the new state gets its own escalation window.
		fmt.Fprintf(stderr, "session reconciler: skipping %s with unknown state %q\n", name, state) //nolint:errcheck // best-effort stderr
		emit(false, now)
		setMarker(unknownStateFirstSeenKey, now.Format(time.RFC3339))
		setMarker(unknownStateValueKey, info.MetadataState)
		if strings.TrimSpace(info.UnknownStateEscalatedAt) != "" {
			setMarker(unknownStateEscalatedKey, "")
		}
		snapshot.ApplyOpenInfoPatch(info.ID, fold)
		return fold
	}

	// Same unrecognized state as a previous tick: stay silent unless it has now
	// aged past the escalation threshold and has not escalated yet.
	if strings.TrimSpace(info.UnknownStateEscalatedAt) != "" {
		return nil
	}
	firstSeen, err := time.Parse(time.RFC3339, firstSeenRaw)
	if err != nil || now.Sub(firstSeen) < unknownStateEscalationAge {
		return nil
	}
	emit(true, firstSeen)
	setMarker(unknownStateEscalatedKey, now.Format(time.RFC3339))
	snapshot.ApplyOpenInfoPatch(info.ID, fold)
	return fold
}

// sessionUnknownStateEvent is the session.unknown_state event for info, seen
// at now with the raw state first seen at firstSeen. The legacy diagnostic
// and the v2 session key both record it.
func sessionUnknownStateEvent(info sessionpkg.Info, now, firstSeen time.Time, escalated bool) events.Event {
	name := strings.TrimSpace(info.SessionNameMetadata)
	state := info.MetadataState
	msg := fmt.Sprintf("session %q has unrecognized state %q; reconciler is skipping it (forward-compatible rollback)", name, state)
	if escalated {
		age := now.Sub(firstSeen).Round(time.Second)
		msg = fmt.Sprintf("session %q still has unrecognized state %q after %s; reconciler continues to skip it — operator or pack recovery required", name, state, age)
	}
	return events.Event{
		Type:      events.SessionUnknownState,
		Ts:        now,
		Actor:     "gc",
		Subject:   info.ID,
		Message:   msg,
		SessionID: info.ID,
		Payload:   api.SessionUnknownStatePayloadJSON(info.ID, name, state, firstSeen, escalated),
	}
}

// clearSessionUnknownStateMarkers removes the unknown-state throttle markers
// once a session is observed back in a known state. The markers are durable
// (they survive reconciler restarts by design), so without clearing them on
// recovery a later recurrence of the *same* unrecognized value would look like
// "same state as the last tick" to emitSessionUnknownStateDiagnostic and be
// silently suppressed — the recurrence would never re-signal. Clearing on the
// known-state path means a recurrence is treated as a fresh first-sight. It is
// a no-op (no store write, nil fold) when the session carries no unknown-state
// markers, so the common known-state tick pays nothing.
//
// It mirrors clearStrandedEventMarker's typed shape: the durable SetMarker
// clears the persisted row, snapshot.ApplyOpenInfoPatch folds the empty-value
// patch onto a reused snapshot's OpenForReconcile row, and the returned fold
// advances the reconciler's infoByID snapshot (write-returns-Info) — the raw
// bead pointer is gone, so the typed Info + snapshot carrier replaces the old
// in-memory session.Metadata delete.
func clearSessionUnknownStateMarkers(store beads.Store, info sessionpkg.Info, snapshot *sessionBeadSnapshot, stderr io.Writer) sessionpkg.MetadataPatch {
	if store == nil {
		return nil
	}
	markers := [...]struct{ key, value string }{
		{unknownStateFirstSeenKey, info.UnknownStateFirstSeen},
		{unknownStateValueKey, info.UnknownStateValue},
		{unknownStateEscalatedKey, info.UnknownStateEscalatedAt},
	}
	hasMarker := false
	for _, m := range markers {
		if strings.TrimSpace(m.value) != "" {
			hasMarker = true
			break
		}
	}
	if !hasMarker {
		return nil
	}
	front := sessionFrontDoor(store)
	fold := sessionpkg.MetadataPatch{}
	for _, m := range markers {
		if strings.TrimSpace(m.value) == "" {
			continue
		}
		fold[m.key] = ""
		if err := front.SetMarker(info.ID, m.key, ""); err != nil {
			fmt.Fprintf(stderr, "session reconciler: clearing unknown-state marker %s on %s: %v\n", m.key, info.ID, err) //nolint:errcheck // best-effort stderr
		}
	}
	snapshot.ApplyOpenInfoPatch(info.ID, fold)
	return fold
}

// strandedEventEmittedKey is the per-session-bead throttle marker for
// session.stranded diagnostics. Set after the first emission so the
// reconciler doesn't re-fire the event on every subsequent tick while
// the same orphaned condition holds. Cleared implicitly when the bead
// is closed (and a fresh session bead, with its own generation, gets
// its own opportunity to emit).
const strandedEventEmittedKey = "stranded_event_emitted_at"

// strandedWorkIDListLimit caps how many work bead IDs land in the
// session.stranded message body. Anything beyond that is summarized as
// "+N more" so a runaway count doesn't produce an unbounded message.
const strandedWorkIDListLimit = 10

// emitSessionStrandedDiagnostic records a session.stranded event when
// the reconciler observes a pool-managed session bead that is no
// longer alive but still has open in_progress work assigned. Throttled
// per session bead via metadata so repeated reconciler ticks of the
// same condition only emit once.
//
// The in-memory throttle marker on session.Metadata is set BEFORE the
// durable store write, so a SetMetadata failure (disk pressure,
// partition, slow remote) cannot cause the next tick to re-read the
// unmarked bead and emit a duplicate event. SetMetadata is best-effort
// for cross-restart durability; the in-memory marker is the
// load-bearing single-emission guarantee within a controller lifetime.
func emitSessionStrandedDiagnostic(
	store beads.Store,
	sw *SeatWork,
	info sessionpkg.Info,
	snapshot *sessionBeadSnapshot,
	template string,
	rec events.Recorder,
	clk clock.Clock,
	stderr io.Writer,
) sessionpkg.MetadataPatch {
	if rec == nil {
		return nil
	}
	if strings.TrimSpace(info.StrandedEventEmittedAt) != "" {
		return nil
	}
	assignedWork, err := collectSessionAssignedWorkInfo(sw, info)
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: collecting stranded work ids for %s: %v\n", info.SessionNameMetadata, err) //nolint:errcheck
	}
	diagnosticWork := filterDetachedStrandedDiagnosticWork(assignedWork)
	if err == nil && len(assignedWork) > 0 && len(diagnosticWork) == 0 {
		return nil
	}
	ids := strandedAssignedWorkIDs(diagnosticWork)
	now := clk.Now().UTC()
	rec.Record(events.Event{
		Type:      events.SessionStranded,
		Ts:        now,
		Actor:     "gc",
		Subject:   info.ID,
		Message:   formatStrandedMessage(template, info.SessionNameMetadata, ids),
		SessionID: info.ID,
		Payload:   api.SessionStrandedPayloadJSON(info.ID, info.SessionNameMetadata, template, ids),
	})
	// CROSS-TICK EMIT-ONCE COUPLING (§2.5n): fold the throttle marker into the
	// snapshot BEFORE the durable SetMarker write, so a reused snapshot's
	// OpenForReconcile row carries the marker even when the store write fails.
	// snapshot.ApplyOpenInfoPatch is the explicit carrier that replaces the old
	// shared-metadata-map aliasing; the returned fold advances the reconciler's
	// infoByID snapshot in the same emit-once-first order. Regression-guarded by
	// TestReconcileSessionBeads_PoolSlotStrandedThrottleSurvivesSetMetadataFailure.
	fold := sessionpkg.MetadataPatch{strandedEventEmittedKey: now.Format(time.RFC3339)}
	snapshot.ApplyOpenInfoPatch(info.ID, fold)
	if err := sessionFrontDoor(store).SetMarker(info.ID, strandedEventEmittedKey, now.Format(time.RFC3339)); err != nil {
		fmt.Fprintf(stderr, "session reconciler: stamping stranded throttle marker on %s: %v\n", info.ID, err) //nolint:errcheck
	}
	return fold
}

// clearStrandedEventMarker drops the stranded_event_emitted_at marker whenever
// the session is observed ALIVE again, or parks on pre-assigned blocked work
// (ga-ylpbsy.16). This is the clear-on-recovery half of the
// confirmation-window contract: strandedEventEmittedKey tracks CONTINUOUS
// non-liveness, NOT a one-shot "ever stranded this generation" flag.
//
// Without it the marker is stamped once (emitSessionStrandedDiagnostic
// early-returns while it is set) and only cleared by a full session-bead close,
// so a pool worker that strands, is respawned on the SAME session bead
// (shouldWake && !alive → normal pool re-wake), recovers, and runs clean past
// strandedRepairConfirmGrace would inherit the stale first-episode timestamp. A
// later brief poolFreeable && hasAssignedWork window (the documented pre-close
// ownership race, session_reconciler.go ~3371-3374) would then let
// repairStrandedPoolWorkerBead read that long-aged marker and fire IMMEDIATELY,
// clearing a live claim on work the recovered worker finished cleanly.
//
// Clearing on any alive observation makes each distinct stranding episode age a
// FRESH marker: emitSessionStrandedDiagnostic re-emits per episode (restoring
// per-episode observability) and the repair must re-confirm non-liveness across
// a new window before it acts. alive ⟹ runtime is up ⟹ not stranded, so the
// clear is always safe here. A parked seat is not stranded either: its runtime
// stopped by its own choice and its work cannot run yet, so a seat a full
// pool's fallback stranded, then parked again, must not carry that episode's
// aged marker into the next fallback, where the repair would release its pin
// at once.
//
// Returns the metadata patch it applied so the reconciler folds it onto the
// infoByID snapshot (write-returns-Info), or nil when there was nothing to clear
// (or the durable clear failed). Mirrors emitSessionStrandedDiagnostic's
// snapshot-fold discipline: the durable SetMarker clears the persisted row and
// snapshot.ApplyOpenInfoPatch folds the empty-value patch onto a REUSED
// snapshot's OpenForReconcile row, so a later reader sees the marker gone even
// across a snapshot reuse. The raw bead pointer is gone (WI-6 R4), so the typed
// Info + snapshot carrier replaces the old in-memory session.Metadata delete.
func clearStrandedEventMarker(store beads.Store, info sessionpkg.Info, snapshot *sessionBeadSnapshot, stderr io.Writer) sessionpkg.MetadataPatch {
	if store == nil {
		return nil
	}
	if strings.TrimSpace(info.StrandedEventEmittedAt) == "" {
		return nil // no marker this generation — nothing to clear
	}
	// Empty value clears the key (SetMarker empty-string-clear contract). Durable
	// clear first: if it fails, leave the marker set everywhere (return nil)
	// rather than clearing only the in-memory snapshot, so the repair window is
	// never opened on a half-applied clear.
	if err := sessionFrontDoor(store).SetMarker(info.ID, strandedEventEmittedKey, ""); err != nil {
		fmt.Fprintf(stderr, "session reconciler: clearing %s for %s: %v\n", strandedEventEmittedKey, info.SessionNameMetadata, err) //nolint:errcheck
		return nil
	}
	fold := sessionpkg.MetadataPatch{strandedEventEmittedKey: ""}
	snapshot.ApplyOpenInfoPatch(info.ID, fold)
	return fold
}

// wakeRefusedEventAtKey is the once-per-wake-request emission-guard marker
// for session.wake_refused, mirroring strandedEventEmittedKey. Set on first
// emission; cleared by ClearWakeBlockersPatch alongside wake_attempts=0 so a
// fresh explicit wake request gets its own emission.
const wakeRefusedEventAtKey = "wake_refused_event_at"

// formatWakeRefusedMessage builds the human-readable session.wake_refused
// message body. Mirrors formatStrandedMessage's empty-template placeholder.
func formatWakeRefusedMessage(template, sessionName, reason string) string {
	if template == "" {
		template = "<unknown-template>"
	}
	name := sessionName
	if name == "" {
		name = "(unnamed)"
	}
	return fmt.Sprintf("wake refused for %s (template %s): %s", name, template, reason)
}

// emitSessionWakeRefused records a session.wake_refused event when a durable
// explicit wake request (wake_request=explicit) is refused before the
// session ever reaches a live runtime -- held, quarantined, or asleep past
// its idle-sleep window. wake_attempts is bumped via a direct marker write
// (never WakeFailureAccrualPatch) so a persistent refusal remains visible
// without risking self-quarantine at defaultMaxWakeAttempts -- see
// TestEmitSessionWakeRefused_HeldSessionNotQuarantinedAtThreshold. Throttled
// per session bead via wakeRefusedEventAtKey so repeated reconciler ticks on
// the same unserved wake request emit only once, mirroring
// emitSessionStrandedDiagnostic's StrandedEventEmittedAt guard.
func emitSessionWakeRefused(
	store beads.Store,
	info sessionpkg.Info,
	snapshot *sessionBeadSnapshot,
	template string,
	reason string,
	rec events.Recorder,
	clk clock.Clock,
	stderr io.Writer,
) sessionpkg.MetadataPatch {
	if rec == nil {
		return nil
	}
	if strings.TrimSpace(info.WakeRefusedEventAt) != "" {
		return nil
	}
	now := clk.Now().UTC()
	newAttempts := info.WakeAttempts + 1
	rec.Record(events.Event{
		Type:      events.SessionWakeRefused,
		Ts:        now,
		Actor:     "gc",
		Subject:   info.ID,
		Message:   formatWakeRefusedMessage(template, info.SessionNameMetadata, reason),
		SessionID: info.ID,
		Payload:   api.SessionWakeRefusedPayloadJSON(info.ID, info.SessionNameMetadata, template, reason, info.WakeRequest, newAttempts),
	})
	fold := sessionpkg.MetadataPatch{
		"wake_attempts":       strconv.Itoa(newAttempts),
		wakeRefusedEventAtKey: now.Format(time.RFC3339),
	}
	snapshot.ApplyOpenInfoPatch(info.ID, fold)
	if _, err := sessionFrontDoor(store).ApplyPatchInfo(info, fold); err != nil {
		fmt.Fprintf(stderr, "session reconciler: recording wake refusal for %s: %v\n", info.ID, err) //nolint:errcheck
	}
	return fold
}

// startupHealthActiveCountMetadataKey and startupHealthActiveKindMetadataKey
// mirror a startup-health episode's ConsecutiveCount and Kind onto the
// visible session row (ga-em8g4o) once the episode reaches quarantine
// threshold, so a caller can see why a start is being held back through the
// typed session front door alone. Cleared back to their zero-value
// representations ("0" and "") alongside the episode itself on a successful,
// durably-committed start (session_lifecycle_parallel.go).
const (
	startupHealthActiveCountMetadataKey = "startup_health_active_count"
	startupHealthActiveKindMetadataKey  = "startup_health_active_kind"
)

// mirrorStartupHealthEpisodeMetadata writes episode's ConsecutiveCount and
// Kind onto the session bead id through the typed front door. Callers decide
// WHEN to mirror (the quarantine gate above only calls this once the episode
// has reached threshold; the success-path clear in
// session_lifecycle_parallel.go calls it with the zero-value cleared
// episode); this helper only knows how to encode one episode as a patch.
func mirrorStartupHealthEpisodeMetadata(sessFront *sessionpkg.Store, id string, episode sessionpkg.StartupHealthEpisode) error {
	if sessFront == nil || strings.TrimSpace(id) == "" {
		return nil
	}
	return sessFront.ApplyPatch(id, sessionpkg.MetadataPatch{
		startupHealthActiveCountMetadataKey: strconv.Itoa(episode.ConsecutiveCount),
		startupHealthActiveKindMetadataKey:  string(episode.Kind),
	})
}

type strandedAssignedWork struct {
	bead  beads.Bead
	store beads.Store
}

// filterDetachedStrandedDiagnosticWork keeps the work the stranded diagnostic
// lists: work without gc.detached, and work whose probe attests its runtime
// dead, whose gc.detached it clears. Work whose probe reports it alive, or
// observed nothing (error or timeout), may still run, so it is held out
// (detachedProbeAllowsOrphanRelease): a diagnostic over held work alone
// records no event and stamps no stranded marker, which the stranded repair
// would release that work on once the marker aged.
func filterDetachedStrandedDiagnosticWork(work []strandedAssignedWork) []strandedAssignedWork {
	if len(work) == 0 {
		return work
	}
	out := make([]strandedAssignedWork, 0, len(work))
	for _, item := range work {
		allowed, dead := detachedProbeAllowsOrphanRelease(item.bead)
		if !allowed {
			continue
		}
		if dead {
			clearDetachedProbeMetadata(item.store, item.bead.ID)
		}
		out = append(out, item)
	}
	return out
}

// formatStrandedMessage builds the diagnostic message body for a
// session.stranded event. Names the agent template and lists the
// stranded work bead IDs (truncated past strandedWorkIDListLimit).
func formatStrandedMessage(template, sessionName string, ids []string) string {
	if template == "" {
		template = "<unknown-template>"
	}
	prefix := fmt.Sprintf("pool session %q (template %q) terminated without clean drain", strings.TrimSpace(sessionName), template)
	if len(ids) == 0 {
		return prefix + "; close gate retains slot — work assignee count unavailable"
	}
	shown := ids
	suffix := ""
	if len(ids) > strandedWorkIDListLimit {
		shown = ids[:strandedWorkIDListLimit]
		suffix = fmt.Sprintf(" (+%d more)", len(ids)-strandedWorkIDListLimit)
	}
	return fmt.Sprintf("%s; %d in-progress work bead(s) stranded: %s%s",
		prefix, len(ids), strings.Join(shown, ","), suffix)
}

// collectSessionAssignedWorkInfo returns the open/in_progress work beads
// assigned to the session, excluding session beads themselves, along with the
// store that owns each work bead. It reads the same SeatWork and scope the gate
// read, so the diagnostic lists and mutates exactly the beads the gate
// considered when deciding to emit.
//
// Without that alignment the gate could see assigned work — via the
// config-derived named-session identity, via a rig-store-routed query, or in a
// relocated class binding — while the collector queried somewhere else,
// producing a "0 stranded beads" message in the exact failure mode the
// diagnostic exists to surface.
func collectSessionAssignedWorkInfo(sw *SeatWork, info sessionpkg.Info) ([]strandedAssignedWork, error) {
	hits, err := sw.match(seatWorkQuery{scope: releaseScope(info, sw.Legs().cfg), statuses: seatWorkStatuses}, false)
	seen := make(map[string]struct{})
	out := make([]strandedAssignedWork, 0, 4)
	for _, hit := range hits {
		// FIRST LEG WINS, across legs — this key is the bare id, not (leg, id)
		// like the release sweeps'. For a DUAL-RESIDENT id (the same id claimed
		// in both the work ledger and the binding, which `gc storage migrate`
		// preserving ids makes real) only the first leg's copy is collected, so
		// a caller that mutates what this returns leaves the binding copy
		// in_progress. That is the ga-dk345 dual-resident carry-forward,
		// deliberately unresolved: this collector's consumers report ONE
		// stranded bead per id, and a doubled list reads as double the strand.
		if _, dup := seen[hit.bead.ID]; !dup {
			seen[hit.bead.ID] = struct{}{}
			out = append(out, strandedAssignedWork{bead: hit.bead, store: hit.store})
		}
	}
	// A leg that went dark cannot be reported as "nothing stranded there": the
	// diagnostic's whole job is to name what a session left behind.
	return out, err
}

func strandedAssignedWorkIDs(work []strandedAssignedWork) []string {
	ids := make([]string, 0, len(work))
	for _, item := range work {
		ids = append(ids, item.bead.ID)
	}
	return ids
}

func sessionHasOpenAssignedWorkInStores(sw *SeatWork, scope workScope) (bool, error) {
	return sessionHasAssignedWorkInStoresForStatuses(sw, scope, seatWorkStatuses)
}

// sessionHasAssignedWorkInStoresForStatuses is the cross-store existence probe
// over sw's legs. It fails CLOSED on a leg that went dark: the callers are
// close decisions.
func sessionHasAssignedWorkInStoresForStatuses(sw *SeatWork, scope workScope, statuses []string) (bool, error) {
	return sw.has(seatWorkQuery{scope: scope, statuses: statuses})
}

func sessionHasAwakeAssignedWorkInStoreByIdentifiers(store beads.Store, identifiers []string) (bool, error) {
	if store == nil {
		return false, nil
	}
	seen := make(map[string]struct{}, len(identifiers))
	for _, assignee := range identifiers {
		if assignee == "" {
			continue
		}
		if _, ok := seen[assignee]; ok {
			continue
		}
		seen[assignee] = struct{}{}
		for _, tierMode := range []beads.TierMode{beads.TierIssues, beads.TierWisps} {
			if has, err := sessionHasInProgressAssignedWorkForTier(store, assignee, tierMode); err != nil || has {
				return has, err
			}
			if has, err := sessionHasReadyAssignedWorkForTier(store, assignee, tierMode); err != nil || has {
				return has, err
			}
		}
	}
	return false, nil
}

func sessionHasInProgressAssignedWorkForTier(store beads.Store, assignee string, tierMode beads.TierMode) (bool, error) {
	if tierMode == beads.TierWisps {
		return sessionHasOpenAssignedWispWork(store, assignee, "in_progress")
	}
	return sessionHasOpenAssignedWorkForTier(store, assignee, "in_progress", tierMode, true)
}

func sessionHasOpenAssignedWispWork(store beads.Store, assignee, status string) (bool, error) {
	wa := workAssignmentForStore(beads.WorkStore{Store: store})
	// This positive-only probe intentionally keeps the tier-scoped cache
	// helper: HandlesFor(...).Cached.List reads both tiers by contract. The
	// CachedList assertion lives inside the façade on the unwrapped .Store.
	if items, ok := wa.CachedOpenAssignedWisps(assignee, status); ok {
		if wa.HasNonSessionWork(items) {
			return true, nil
		}
	}
	return sessionHasOpenAssignedWorkForTier(store, assignee, status, beads.TierWisps, true)
}

func sessionHasReadyAssignedWorkForTier(store beads.Store, assignee string, tierMode beads.TierMode) (bool, error) {
	wa := workAssignmentForStore(beads.WorkStore{Store: store})
	items, err := wa.ReadyAssignedTo(assignee, tierMode)
	if err != nil {
		return false, err
	}
	// Ready is hold-transparent; the hook is not. Held open work cannot be
	// served to this session, so it does not keep it awake (assignedOpenWorkHeld,
	// the same gate desired-state wake demand applies in markReadyAssigned).
	unheld := items[:0:0]
	for _, item := range items {
		if !assignedOpenWorkHeld(item) {
			unheld = append(unheld, item)
		}
	}
	return wa.HasNonSessionWork(unheld), nil
}

func sessionHasOpenAssignedWorkForTier(store beads.Store, assignee, status string, tierMode beads.TierMode, live bool) (bool, error) {
	wa := workAssignmentForStore(beads.WorkStore{Store: store})
	items, err := wa.OpenAssignedTo(assignee, status, tierMode, live)
	if err != nil {
		return false, err
	}
	return wa.HasNonSessionWork(items), nil
}

// namedSessionActivityThreshold is the maximum age of the last reliable
// activity reference for a named session to be considered "actively in use".
//
// namedSessionRecentActivityConfigDriftDeferralLimit bounds recent-activity
// deferrals for one fixed drift episode. Recent output is only a heuristic,
// unlike an attachment or pending interaction, so it should not hide config
// drift indefinitely.
const (
	namedSessionActivityThreshold                      = 2 * time.Minute
	namedSessionRecentActivityConfigDriftDeferralLimit = 30 * time.Second
	// sessionAttachedConfigDriftFalseNegativeLimit is how long a recorded
	// attached-drift deferral keeps suppressing a config-drift drain, measured
	// from the deferral's stored timestamp (NOT from the last positive
	// attachment observation — see the refresh-interval note below). It bridges
	// transient attachment-detection flicker (a probe momentarily reporting
	// "not attached" between ticks) so a still-attached session is not drained.
	//
	// Because the stamp is refreshed at most once per
	// sessionAttachedConfigDriftRefreshInterval, the GUARANTEED bridge after a
	// positive observation is the worst case (limit - refreshInterval): a
	// positive observation can be skipped just after a refresh, then attachment
	// flickers false, and the deferral lapses limit after the last stored stamp.
	// With the values below that worst case is 5m - 2m = 3m of flicker
	// tolerance, which is ample; attachment detection flickers on the order of a
	// tick, not minutes. Attachment is a reliable signal, so the window is kept
	// generous and is intentionally decoupled from the re-stamp cadence.
	//
	// Tradeoff: raising this from 30s to 5m also raises the worst-case latency
	// from a GENUINE detach to config-drift handling, since after a real detach
	// the not-attached branch is gated solely by this window (drift waits it
	// out, up to ~5m). That is acceptable — config-drift handling is a
	// reconvergence restart, not a safety kill, and the existing activity
	// heuristic already tolerates a 2m staleness window — but it is a conscious
	// cost of removing the per-tick commit churn. The composed safety invariant
	// (refresh interval + patrol < this limit) is asserted by
	// TestRecordSessionAttachedConfigDriftDeferral_SurvivesSkippedRefreshThenFlicker.
	sessionAttachedConfigDriftFalseNegativeLimit = 5 * time.Minute
	// sessionAttachedConfigDriftRefreshInterval is the minimum age the existing
	// stamp must reach before record() rewrites it. It is deliberately SEPARATE
	// from (and smaller than) the false-negative limit: while attached, record()
	// runs every reconciler tick, so the stamp only needs refreshing rarely —
	// just often enough that it never ages out of the false-negative window
	// during a real flicker. Coupling the refresh to the validity limit (the old
	// "rewrite after limit/2" rule) caused a durable metadata write — and a Dolt
	// commit — on essentially every tick whenever the patrol interval was >=
	// limit/2 (e.g. the default 30s patrol with the old 30s limit), flooding the
	// store with no-op churn for every persistently-attached drifted session.
	sessionAttachedConfigDriftRefreshInterval     = 2 * time.Minute
	namedSessionConfigDriftDeferredAtMetadata     = "config_drift_deferred_at"
	namedSessionConfigDriftDeferredKeyMetadata    = "config_drift_deferred_key"
	sessionAttachedConfigDriftDeferredAtMetadata  = "attached_config_drift_deferred_at"
	sessionAttachedConfigDriftDeferredKeyMetadata = "attached_config_drift_deferred_key"
)

// namedSessionActivelyInUse returns true if a named session is currently
// in active use and should not be immediately drained for config-drift.
// It checks three positive-use signals:
//  1. A pending interaction (user waiting for response)
//  2. Tmux session attachment
//  3. A recent reliable activity timestamp within the activity threshold
//
// If the provider cannot report activity, the function is conservative and
// treats the live named session as active because config-drift cannot prove the
// session is idle.
func namedSessionActivelyInUseInfo(info sessionpkg.Info, sp runtime.Provider, name string, clk clock.Clock) bool {
	_, active, err := namedSessionActiveUseReasonInfo(info, sp, name, clk)
	if err != nil {
		return true
	}
	return active
}

// pinnedConfiguredNamedSessionKillProtected reports whether info is a configured
// named session the operator has pinned awake (gc session pin). It reads the
// typed session.Info projection, matching the Info-threaded reconciler paths
// that call it.
func pinnedConfiguredNamedSessionKillProtected(info sessionpkg.Info) bool {
	return isNamedSessionInfo(info) && strings.TrimSpace(info.PinAwake) == "true"
}

// shouldDeferNamedSessionConfigDrift threads typed session.Info end to end
// (WI-6 R3): the active-use reason reads its pending-interaction deferral off
// Info via namedSessionActiveUseReasonInfo (the runtime activity probes inside it
// stay raw, §7), and the persisted deferral-timer read/write side is likewise
// typed.
func shouldDeferNamedSessionConfigDrift(info sessionpkg.Info, sessFront *sessionpkg.Store, sp runtime.Provider, name string, clk clock.Clock, driftKey string) (string, bool, error) {
	// A pinned configured named session is an operator-declared critical
	// conversation (for example, the mayor). Config drift must never collaterally
	// recycle it. The deferral timer is still recorded so the drift stays
	// observable rather than silently ignored.
	if pinnedConfiguredNamedSessionKillProtected(info) {
		if clk != nil && (info.ConfigDriftDeferredKey != driftKey || info.ConfigDriftDeferredAt == "") {
			if err := recordNamedSessionConfigDriftDeferredAt(info, sessFront, clk.Now().UTC(), driftKey); err != nil {
				return "", false, err
			}
		}
		return "pinned", true, nil
	}
	reason, active, observationErr := namedSessionActiveUseReasonInfo(info, sp, name, clk)
	if observationErr != nil {
		return "", false, observationErr
	}
	if !active {
		return "", false, nil
	}
	switch reason {
	case "activity_unknown":
		return boundedNamedSessionConfigDriftDeferral(info, sessFront, clk, driftKey, reason, namedSessionActivityThreshold)
	case "recent_activity":
		return boundedNamedSessionConfigDriftDeferral(info, sessFront, clk, driftKey, reason, namedSessionRecentActivityConfigDriftDeferralLimit)
	}
	return reason, true, nil
}

func boundedNamedSessionConfigDriftDeferral(
	info sessionpkg.Info,
	sessFront *sessionpkg.Store,
	clk clock.Clock,
	driftKey string,
	reason string,
	limit time.Duration,
) (string, bool, error) {
	if clk == nil {
		return reason, true, nil
	}
	now := clk.Now().UTC()
	if info.ConfigDriftDeferredKey != driftKey {
		if err := recordNamedSessionConfigDriftDeferredAt(info, sessFront, now, driftKey); err != nil {
			return "", false, err
		}
		return reason, true, nil
	}
	raw := info.ConfigDriftDeferredAt
	if raw == "" {
		if err := recordNamedSessionConfigDriftDeferredAt(info, sessFront, now, driftKey); err != nil {
			return "", false, err
		}
		return reason, true, nil
	}
	deferredAt, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		if err := recordNamedSessionConfigDriftDeferredAt(info, sessFront, now, driftKey); err != nil {
			return "", false, err
		}
		return reason, true, nil
	}
	if now.Sub(deferredAt) < limit {
		return reason, true, nil
	}
	return "", false, nil
}

func recordNamedSessionConfigDriftDeferredAt(info sessionpkg.Info, sessFront *sessionpkg.Store, t time.Time, driftKey string) error {
	if sessFront == nil || info.ID == "" {
		return nil
	}
	return sessFront.ApplyPatch(info.ID, map[string]string{
		namedSessionConfigDriftDeferredAtMetadata:  t.UTC().Format(time.RFC3339),
		namedSessionConfigDriftDeferredKeyMetadata: driftKey,
	})
}

// recordConfigDriftHeldWorkEpisode is legacy's held-work drift episode
// (#8345): an observation that writes (its first, or its one escalation
// past horizon) folds the write into the tick and records
// session.config_drift_deferred; a failed write is logged and records
// nothing, for a later pass to retry. The write is driftEpisodePatch's, the
// registered builder step.Patch comes from, so its keys resolve as advisory.
func recordConfigDriftHeldWorkEpisode(info sessionpkg.Info, sessFront *sessionpkg.Store, tick *reconcileTick, rec events.Recorder, horizon time.Duration, driftKey string, fields []string, workBeadID string, now time.Time, stderr io.Writer) {
	step := driftEpisode(info, driftKey, now, horizon)
	if step.Patch == nil || sessFront == nil || info.ID == "" {
		return
	}
	if err := sessFront.ApplyPatch(info.ID, driftEpisodePatch(driftKey, now, step.Escalated)); err != nil {
		fmt.Fprintf(stderr, "session reconciler: recording config-drift deferral for %s: %v\n", info.ID, err) //nolint:errcheck
		return
	}
	rec.Record(configDriftDeferredEvent(tick.apply(info.ID, step.Patch), fields, workBeadID, step.Since, now, step.Escalated))
}

func clearSessionConfigDriftDeferral(info sessionpkg.Info, sessFront *sessionpkg.Store) error {
	if sessFront == nil || info.ID == "" {
		return nil
	}
	if info.ConfigDriftDeferredAt == "" &&
		info.ConfigDriftDeferredKey == "" &&
		info.AttachedConfigDriftDeferredAt == "" &&
		info.AttachedConfigDriftDeferredKey == "" &&
		info.ConfigDriftEscalatedAt == "" {
		return nil
	}
	return sessFront.ApplyPatch(info.ID, map[string]string{
		namedSessionConfigDriftDeferredAtMetadata:     "",
		namedSessionConfigDriftDeferredKeyMetadata:    "",
		sessionAttachedConfigDriftDeferredAtMetadata:  "",
		sessionAttachedConfigDriftDeferredKeyMetadata: "",
		configDriftEscalatedAtMetadata:                "",
	})
}

func recordSessionAttachedConfigDriftDeferral(info sessionpkg.Info, sessFront *sessionpkg.Store, clk clock.Clock, driftKey string) error {
	if sessFront == nil || info.ID == "" {
		return nil
	}
	now := time.Now().UTC()
	if clk != nil {
		now = clk.Now().UTC()
	}
	// Skip the write when the same drift key is already deferred and the
	// existing stamp is still fresh. While attached, the reconciler calls this
	// on every tick, so without a throttle it would emit a bead.updated event —
	// and a durable Dolt commit — every tick for every attached session with
	// persistent drift. The refresh interval is decoupled from (and well below)
	// the false-negative limit, so the stamp is rewritten only occasionally yet
	// can never age out of the validity window between two refreshes.
	if driftKey != "" && info.AttachedConfigDriftDeferredKey == driftKey {
		if raw := info.AttachedConfigDriftDeferredAt; raw != "" {
			if existing, err := time.Parse(time.RFC3339, raw); err == nil &&
				!existing.After(now) &&
				now.Sub(existing) < sessionAttachedConfigDriftRefreshInterval {
				return nil
			}
		}
	}
	return sessFront.ApplyPatch(info.ID, map[string]string{
		sessionAttachedConfigDriftDeferredAtMetadata:  now.Format(time.RFC3339),
		sessionAttachedConfigDriftDeferredKeyMetadata: driftKey,
	})
}

func recentlyDeferredSessionAttachedConfigDrift(info sessionpkg.Info, clk clock.Clock, driftKey string) bool {
	now := time.Now()
	if clk != nil {
		now = clk.Now()
	}
	return attachedConfigDriftDeferredAt(info, now, driftKey)
}

// attachedConfigDriftDeferredAt is recentlyDeferredSessionAttachedConfigDrift
// at now, which reads no clock: v2's arm A19 passes its pass's time.
func attachedConfigDriftDeferredAt(info sessionpkg.Info, now time.Time, driftKey string) bool {
	if driftKey == "" || info.AttachedConfigDriftDeferredKey != driftKey {
		return false
	}
	raw := info.AttachedConfigDriftDeferredAt
	if raw == "" {
		return false
	}
	deferredAt, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return false
	}
	now = now.UTC()
	if now.Before(deferredAt) {
		return true
	}
	return now.Sub(deferredAt) < sessionAttachedConfigDriftFalseNegativeLimit
}

// sessionAttachedForConfigDrift reports whether a session is currently
// attached (a user terminal is connected) and should skip config-drift
// handling. It checks worker-handle observation first and falls back to the
// provider's direct attachment probe. A probe that cannot tell answers
// attached, with an error wrapping runtime.ErrRuntimeUnavailable.
func sessionAttachedForConfigDrift(id string, sp runtime.Provider, cityPath string, store beads.Store, cfg *config.City, name string) (bool, error) {
	if sp == nil {
		return false, nil
	}
	if store != nil && strings.TrimSpace(id) != "" {
		// Existence probe: discard the record, surface only a hard read error
		// (ErrSessionNotFound is tolerated). ResolveSessionRecordByExactID is the
		// front-door typed twin of the raw ResolveSessionBeadByExactID — identical
		// error contract, no bead escapes.
		if _, _, err := sessionpkg.ResolveSessionRecordByExactID(beads.SessionStore{Store: store}, id); err != nil && !errors.Is(err, sessionpkg.ErrSessionNotFound) {
			return false, err
		}
	}
	var observeErr error
	if attached, err := workerSessionTargetAttachedWithConfig(cityPath, store, sp, cfg, id); err != nil {
		observeErr = err
	} else if attached {
		return true, nil
	}
	attached, err := attachmentHolds(sp, name)
	if err != nil && observeErr != nil {
		return true, fmt.Errorf("%w; %w", observeErr, err)
	}
	if err != nil {
		return true, err
	}
	return attached, observeErr
}

func sessionConfigDriftKey(info sessionpkg.Info, cfg *config.City, tp TemplateParams) string {
	template := tp.TemplateName
	if template == "" {
		template = normalizedSessionTemplateInfo(info, cfg)
	}
	storedHash := info.StartedConfigHash
	if template == "" || storedHash == "" {
		return ""
	}
	if findSessionAgentByTemplate(cfg, template) == nil {
		return ""
	}
	agentCfg := sessionCoreConfigForHashInfo(tp, info)
	currentHash := runtime.CoreFingerprint(agentCfg)
	if storedHash == currentHash {
		return ""
	}
	return storedHash + ":" + currentHash
}

func configDriftTracePayload(storedHash, currentHash string, driftedFields []string, extra traceRecordPayload) traceRecordPayload {
	fields := append([]string(nil), driftedFields...)
	if fields == nil {
		fields = []string{}
	}
	payload := traceRecordPayload{}
	for k, v := range extra {
		payload[k] = v
	}
	payload["stored_hash"] = storedHash
	payload["current_hash"] = currentHash
	payload["drifted_fields"] = fields
	return payload
}

func traceHealClearedPendingCreateLease(
	trace *sessionReconcilerTraceCycle,
	session beads.Bead,
	cfg *config.City,
	template string,
	name string,
	stateBeforeHeal string,
	pendingCreateStartedAtBeforeHeal string,
	lastWokeAtBeforeHeal string,
	providerAlive bool,
	batch map[string]string,
) {
	if trace == nil || !pendingCreateQueuedOrCreatingState(stateBeforeHeal) {
		return
	}
	if cleared, ok := batch["pending_create_claim"]; !ok || cleared != "" {
		return
	}
	template = strings.TrimSpace(template)
	if template == "" {
		template = normalizedSessionTemplate(session, cfg)
	}
	if template == "" {
		template = session.Metadata["template"]
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = session.Metadata["session_name"]
	}
	// state_after is the healed state. Heal no longer mirrors onto the raw bead
	// (WI-6 R3), so read it off the batch it returned (batch["state"] when the
	// heal changed state, else the pre-heal state).
	stateAfter := stateBeforeHeal
	if s, ok := batch["state"]; ok {
		stateAfter = s
	}
	trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonHealClearedStaleLease, TraceOutcomeApplied, template, name, traceRecordPayload{
		"last_woke_at":              lastWokeAtBeforeHeal,
		"pending_create_started_at": pendingCreateStartedAtBeforeHeal,
		"provider_alive":            providerAlive,
		"state_after":               stateAfter,
		"state_before":              stateBeforeHeal,
	})
}

// traceHealClearedPendingCreateLeaseInfo is the session.Info form of
// traceHealClearedPendingCreateLease: the template/name fallbacks read Info
// (normalizedSessionTemplateInfo, Info.Template, Info.SessionNameMetadata) instead
// of cracking the raw bead; every other read is a plain argument, so it is
// byte-identical to the raw form.
func traceHealClearedPendingCreateLeaseInfo(
	trace *sessionReconcilerTraceCycle,
	info sessionpkg.Info,
	cfg *config.City,
	template string,
	name string,
	stateBeforeHeal string,
	pendingCreateStartedAtBeforeHeal string,
	lastWokeAtBeforeHeal string,
	providerAlive bool,
	batch map[string]string,
) {
	if trace == nil || !pendingCreateQueuedOrCreatingState(stateBeforeHeal) {
		return
	}
	if cleared, ok := batch["pending_create_claim"]; !ok || cleared != "" {
		return
	}
	template = strings.TrimSpace(template)
	if template == "" {
		template = normalizedSessionTemplateInfo(info, cfg)
	}
	if template == "" {
		template = info.Template
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = info.SessionNameMetadata
	}
	stateAfter := stateBeforeHeal
	if s, ok := batch["state"]; ok {
		stateAfter = s
	}
	trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonHealClearedStaleLease, TraceOutcomeApplied, template, name, traceRecordPayload{
		"last_woke_at":              lastWokeAtBeforeHeal,
		"pending_create_started_at": pendingCreateStartedAtBeforeHeal,
		"provider_alive":            providerAlive,
		"state_after":               stateAfter,
		"state_before":              stateBeforeHeal,
	})
}

// applyTemplateOverridesToConfigInfo applies a session's parsed template
// overrides onto the launch runtime.Config, reading them directly off Info.
func applyTemplateOverridesToConfigInfo(agentCfg *runtime.Config, info sessionpkg.Info, tp TemplateParams) {
	if agentCfg == nil {
		return
	}
	if tp.ResolvedProvider == nil || len(tp.ResolvedProvider.OptionsSchema) == 0 {
		return
	}
	ovr, err := sessionpkg.ParseTemplateOverridesFromInfo(info)
	if err != nil || len(ovr) == 0 {
		return
	}
	command, err := tp.ResolvedProvider.ApplyOptions(agentCfg.Command, tp.IsACP, ovr)
	if err != nil {
		log.Printf("WARNING: session %s: unhonored template option pin (%v); schema flags not applied", info.ID, err)
		return
	}
	agentCfg.Command = command
}

// namedSessionActiveUseReasonInfo is the session.Info sibling of
// namedSessionActiveUseReason. The only bead read is the pending-interaction
// deferral, which threads through pendingInteractionKeepsAwakeInfo (wait_hold +
// held/quarantine timers off Info); every other check is a live runtime probe
// (attachmentHolds, sessionActivityReportable, sp.GetLastActivity) and stays raw.
func namedSessionActiveUseReasonInfo(info sessionpkg.Info, sp runtime.Provider, name string, clk clock.Clock) (string, bool, error) {
	if sp == nil || name == "" {
		return "", false, nil
	}
	// Pending interaction means a user is actively waiting.
	switch pendingInteractionHoldInfo(info, sp, name, clk) {
	case pendingInteractionYes:
		return "pending_interaction", true, nil
	case pendingInteractionUnknown:
		return string(TraceReasonPendingUnknown), true, nil
	}
	// Tmux attachment means a user is watching; a probe that cannot tell may
	// be hiding one.
	if attached, err := attachmentHolds(sp, name); err != nil {
		return "attach_unknown", true, nil
	} else if attached {
		return "attached", true, nil
	}
	// Providers that cannot report activity for this routed session cannot
	// prove a live named session is idle. Defer config-drift rather than
	// stopping a potentially working headless agent mid-task.
	if !sessionActivityReportable(sp, name) {
		return "activity_unknown", true, nil
	}
	// Recent activity means the agent may still be in active use.
	if clk != nil {
		lastActivity, err := sp.GetLastActivity(name)
		if errors.Is(err, runtime.ErrRuntimeUnavailable) {
			return "", false, fmt.Errorf("observe last activity for %q: %w", name, err)
		}
		if err == nil && !lastActivity.IsZero() && clk.Now().Sub(lastActivity) < namedSessionActivityThreshold {
			return "recent_activity", true, nil
		}
	}
	return "", false, nil
}

// resetConfiguredNamedSessionForConfigDriftInfo repairs a configured-named
// session whose config drifted, reading the session off the typed Info snapshot.
//
// It preserves resume-eligible prior conversation metadata (session_key +
// started_config_hash, via Info.SessionKey / Info.StartedConfigHash) when
// transitioning straight back into creating, so the next wake builds
// `--resume <prior-key>` instead of rotating the key. When the key cannot be
// preserved, the rotation follows the provider's capability rather than
// minting unconditionally: see the rotation block below. Preservation is
// gated on StateStartPending/StateCreating because the asleep repair path must
// still clear started_config_hash — an asleep-bound reset that preserved the stale
// hash would re-trigger drift every tick. It reads the current per-session
// snapshot and does not provide CAS protection; if preservation is extended to
// additional reset sites, reload or add conditional-write support first.
//
// The returned batch is folded onto infoByID by the caller (write-returns-Info):
// the start-pending caller falls through without a `continue`, so wake fairness
// reads the folded ConfigDriftResetPatch (cleared last_woke_at) and the consumed
// restart_requested stays off the snapshot (#2574).
func resetConfiguredNamedSessionForConfigDriftInfo(
	cityPath string,
	info sessionpkg.Info,
	tp TemplateParams,
	store beads.Store,
	sp runtime.Provider,
	sessionName string,
	alive bool,
	nextState string,
	now time.Time,
	stderr io.Writer,
) map[string]string {
	if store == nil {
		return nil
	}
	if nextState == "" {
		nextState = "asleep"
	}
	if alive && sp != nil && sessionName != "" {
		if err := controllerKillSessionRow(cityPath, store, sp, nil, info); err != nil {
			fmt.Fprintf(stderr, "session reconciler: stopping config-drift named session %s: %v\n", sessionName, err) //nolint:errcheck
			if errors.Is(err, sessionpkg.ErrRuntimeLeaseBusy) || errors.Is(err, sessionpkg.ErrKillPremiseMoved) {
				return nil // another holder moved or holds it: decide again next tick
			}
		}
	}
	nextSessionState := sessionpkg.State(nextState)
	priorSessionKey := strings.TrimSpace(info.SessionKey)
	priorStartedConfigHash := strings.TrimSpace(info.StartedConfigHash)
	preserveResume := (nextSessionState == sessionpkg.StateStartPending || nextSessionState == sessionpkg.StateCreating) &&
		priorSessionKey != "" && priorStartedConfigHash != ""

	// Rotation is a provider capability, not an unconditional mint. Only a
	// provider with session_id_flag can be told "create a conversation with
	// this ID"; for a resume-only provider (opencode/codex/gemini)
	// resolveSessionCommand routes any non-empty session_key onto the resume
	// path unless the wake is forced fresh, so a minted key becomes a resume of
	// a conversation that was never created and the next start dies on an
	// invalid session ID. Clearing instead lets the start launch bare and the
	// provider mint its own key.
	rotatedSessionKey := ""
	clearSessionKey := false
	if preserveResume {
		rotatedSessionKey = priorSessionKey
	} else {
		newKey, hasCapability := freshRestartSessionKeyInfo(tp, info)
		rotatedSessionKey = newKey
		clearSessionKey = hasCapability && newKey == ""
	}
	batch := sessionpkg.ConfigDriftResetPatch(nextSessionState, rotatedSessionKey, now)
	if clearSessionKey {
		// ConfigDriftResetPatch only writes session_key when non-empty, so an
		// intentional clear must be stated explicitly — the same contract the
		// restart-request and fresh-cycle handoffs use.
		batch["session_key"] = ""
	}
	if preserveResume {
		batch["started_config_hash"] = priorStartedConfigHash
	}
	batch[namedSessionConfigDriftDeferredAtMetadata] = ""
	batch[namedSessionConfigDriftDeferredKeyMetadata] = ""
	batch[sessionAttachedConfigDriftDeferredAtMetadata] = ""
	batch[sessionAttachedConfigDriftDeferredKeyMetadata] = ""
	batch[configDriftEscalatedAtMetadata] = ""
	if err := sessionFrontDoor(store).ApplyPatch(info.ID, batch); err != nil {
		fmt.Fprintf(stderr, "session reconciler: recording config-drift repair for %s: %v\n", sessionName, err) //nolint:errcheck
		return nil
	}
	return batch
}

// shouldBeginIdleDrainInfo reads the session id and session_name off the Info
// snapshot (both verbatim raw mirrors), so it is byte-identical to the raw form
// it replaced. The former nil-bead guard is gone: the sole caller passes
// infoByID[target.info.ID] for a wakeTarget whose bead is always non-nil.
func shouldBeginIdleDrainInfo(
	info sessionpkg.Info,
	eval wakeEvaluation,
	dt *drainTracker,
	sp runtime.Provider,
) (bool, error) {
	if eval.Policy.Class == config.SessionSleepNonInteractive {
		return true, nil
	}
	if eval.Policy.Capability != runtime.SessionSleepCapabilityFull || sp == nil {
		return false, nil
	}
	probe, ok := dt.idleProbe(info.ID)
	if !ok || !probe.ready {
		return false, nil
	}
	if !probe.success {
		dt.clearIdleProbe(info.ID)
		return false, nil
	}
	lastActivity, err := workerSessionTargetLastActivityWithConfig("", nil, sp, nil, info.SessionNameMetadata)
	if errors.Is(err, runtime.ErrRuntimeUnavailable) {
		return false, fmt.Errorf("observe last activity for %q: %w", info.SessionNameMetadata, err)
	}
	dt.clearIdleProbe(info.ID)
	if err != nil {
		return false, nil
	}
	return lastActivity.IsZero() || !lastActivity.After(probe.completedAt), nil
}

// idleRespawnDrainReason marks a drain begun on an idle session that is awake
// only because it owns ready assigned work. The session sleeps (its bead stays
// open, never closed) so resume-on-ready re-spawns it fresh to run that work.
// The reason is non-cancelable (drainReasonCancelable) so the persistent
// assigned-work demand cannot undo the drain before the session sleeps.
const (
	idleRespawnDrainReason         = "idle-respawn"
	maxIdleRespawnAttemptsPerBead  = 1
	idleRespawnAttemptsMetadataKey = "idle_respawn_attempts"
	idleRespawnBeadIDMetadataKey   = "idle_respawn_bead_id"
)

// idleAssignedWorkOnly reports whether a session's sole reason to be awake is
// owning assigned work — the case eligible to sleep-and-respawn rather than
// stay pinned awake-but-idle.
func idleAssignedWorkOnly(eval wakeEvaluation) bool {
	return eval.Reason == "assigned-work" && len(eval.Reasons) == 1 && containsWakeReason(eval.Reasons, WakeWork)
}

// idleRespawnEligible applies the non-negotiable safety gates before an idle
// probe can recycle a session. Only ready open work qualifies: a live claim
// holder may be waiting on a background tool or subagent even when its prompt
// looks idle. The same configured duration used by ordinary idle sleep must
// also have elapsed.
func idleRespawnEligible(info sessionpkg.Info, eval wakeEvaluation, now time.Time) bool {
	if !idleAssignedWorkOnly(eval) || eval.AssignedWorkClaimed || strings.TrimSpace(eval.AssignedWorkBeadID) == "" || eval.Policy.Duration <= 0 {
		return false
	}
	idleSince, err := time.Parse(time.RFC3339, strings.TrimSpace(info.DetachedAt))
	return err == nil && !idleSince.IsZero() && now.Sub(idleSince) >= eval.Policy.Duration
}

func idleRespawnAttemptAvailable(info sessionpkg.Info, assignedBeadID string) bool {
	if strings.TrimSpace(info.IdleRespawnBeadID) != strings.TrimSpace(assignedBeadID) {
		return true
	}
	attempts, err := strconv.Atoi(info.IdleRespawnAttempts)
	return err != nil || attempts < maxIdleRespawnAttemptsPerBead
}

// beginIdleRespawnDrainIfIdle drains an alive session that is awake only for
// assigned work to asleep when a completed idle probe proves its agent idle, so
// resume-on-ready can re-spawn it fresh. It returns true when a drain was begun.
// The gate consumes the completed idle probe (shouldBeginIdleDrainInfo clears it
// after reading it), but once the drain is begun it is deliberately never
// canceled on the wake path for these sessions — that cancel is what previously
// pinned them awake-but-idle.
func beginIdleRespawnDrainIfIdle(
	info sessionpkg.Info,
	eval wakeEvaluation,
	dt *drainTracker,
	sp runtime.Provider,
	sessFront *sessionpkg.Store,
	clk clock.Clock,
) (bool, sessionpkg.MetadataPatch, error) {
	if !idleRespawnEligible(info, eval, clk.Now()) {
		return false, nil, nil
	}
	// Restrict to pool sessions on the interactive-resume sleep path. Named
	// sessions are materialized by the named-session loop, not pool respawn, and
	// non-interactive sessions do not re-spawn from a fresh prompt (and
	// shouldBeginIdleDrainInfo short-circuits true for them without a probe). Both
	// keep their existing "stay awake with assigned work" behavior.
	if isNamedSessionInfo(info) || eval.Policy.Class == config.SessionSleepNonInteractive {
		return false, nil, nil
	}
	if !idleRespawnAttemptAvailable(info, eval.AssignedWorkBeadID) {
		dt.clearIdleProbe(info.ID)
		return false, nil, nil
	}
	shouldBegin, err := shouldBeginIdleDrainInfo(info, eval, dt, sp)
	if err != nil {
		return false, nil, err
	}
	if !shouldBegin {
		return false, nil, nil
	}
	patch := sessionpkg.MetadataPatch{
		idleRespawnAttemptsMetadataKey: "1",
		idleRespawnBeadIDMetadataKey:   strings.TrimSpace(eval.AssignedWorkBeadID),
	}
	if info.SleepIntent == "idle-stop-pending" {
		// The tick clears the idle intent after this (clearIdleStopPending):
		// clear it here (the IdleStopEnd cell), so the drain's basis is the
		// row the tick leaves.
		if ended, err := sessionpkg.DispositionOfInfo(info).Apply(sessionpkg.ActorController, sessionpkg.DispEvent{Kind: sessionpkg.EvIdleStopEnd}, sessionpkg.State(info.MetadataState), time.Time{}); err == nil {
			ended.Changed().Into(info.ID, patch)
		}
	}
	if sessFront == nil {
		return false, nil, errors.New("session store is unavailable")
	}
	// Record the attempt on the row the drain decides on, fenced on it, and
	// fold it in: the drain's basis is then the row as stored.
	res, err := sessFront.Commit(sessionpkg.Decide(info, sessionpkg.FactsLegacyStopPending), patch)
	if err != nil || res != sessionpkg.CommitLanded {
		sessionpkg.UnmintDisposition(info.ID, patch)
	}
	if err != nil {
		return false, nil, fmt.Errorf("record idle-respawn attempt: %w", err)
	}
	if res != sessionpkg.CommitLanded {
		return false, nil, nil // the row moved: decided again next tick
	}
	return beginSessionDrainInfo(info.ApplyPatch(patch), sp, dt, idleRespawnDrainReason, clk, defaultDrainTimeout), patch, nil
}

func selectIdleProbeTargets(
	wakeTargets []wakeTarget,
	wakeEvals map[string]wakeEvaluation,
	dt *drainTracker,
	infoByID map[string]sessionpkg.Info,
	now time.Time,
) map[string]bool {
	targets := make(map[string]bool)
	if dt == nil {
		return targets
	}
	var candidates []string
	// Snapshot drain/probe state under one lock. Do not call other
	// drainTracker helpers while holding dt.mu.
	dt.mu.Lock()
	defer dt.mu.Unlock()
	activeProbes := 0
	for _, probe := range dt.idleProbes {
		if probe != nil && !probe.ready {
			activeProbes++
		}
	}
	limit := maxIdleSleepProbesPerTick - activeProbes
	if limit <= 0 {
		return targets
	}
	for _, target := range wakeTargets {
		if strings.TrimSpace(target.info.ID) == "" || !target.alive {
			continue
		}
		if infoByID[target.info.ID].SleepIntent != "" {
			continue
		}
		if dt.drains[target.info.ID] != nil {
			continue
		}
		if dt.idleProbes[target.info.ID] != nil {
			continue
		}
		eval, ok := wakeEvals[target.info.ID]
		if !ok || !eval.Policy.enabled() {
			continue
		}
		// Probe a session that is either idle with no wake demand (the original
		// case) OR awake solely for assigned work. The latter must be probed so
		// an idle assigned-work session can sleep-and-respawn (resume-on-ready)
		// instead of staying pinned awake-but-idle.
		if (len(eval.Reasons) != 0 || !eval.ConfigSuppressed) && !idleAssignedWorkOnly(eval) {
			continue
		}
		// Named sessions awake solely for assigned work are materialized by the
		// named-session loop, not pool respawn: beginIdleRespawnDrainIfIdle
		// refuses to drain them (mirrors this guard exactly). A probe started
		// for that case is never consumed by any clear site, so the
		// dt.idleProbes[id] != nil guard above would then block every future
		// probe for this session ID permanently. Named sessions idle with no
		// wake demand at all (eval.Reasons empty) are unaffected — they still
		// need probing for their own ordinary "idle"-reason drain path.
		if idleAssignedWorkOnly(eval) && isNamedSessionInfo(infoByID[target.info.ID]) {
			continue
		}
		if eval.Policy.Class == config.SessionSleepNonInteractive {
			continue
		}
		if idleAssignedWorkOnly(eval) && (!idleRespawnEligible(infoByID[target.info.ID], eval, now) ||
			!idleRespawnAttemptAvailable(infoByID[target.info.ID], eval.AssignedWorkBeadID)) {
			continue
		}
		candidates = append(candidates, target.info.ID)
	}
	if len(candidates) == 0 {
		if activeProbes == 0 {
			dt.idleProbeCursor = 0
		}
		return targets
	}
	start := dt.idleProbeCursor % len(candidates)
	if limit > len(candidates) {
		limit = len(candidates)
	}
	for i := 0; i < limit; i++ {
		targets[candidates[(start+i)%len(candidates)]] = true
	}
	dt.idleProbeCursor = (start + limit) % len(candidates)
	return targets
}

func launchIdleProbes(
	ctx context.Context,
	idleProbeTargets map[string]bool,
	wakeTargets []wakeTarget,
	dt *drainTracker,
	sp runtime.Provider,
	clk clock.Clock,
	infoByID map[string]sessionpkg.Info,
) {
	if len(idleProbeTargets) == 0 || dt == nil || sp == nil {
		return
	}
	wp, ok := sp.(runtime.IdleWaitProvider)
	if !ok {
		return
	}
	for _, target := range wakeTargets {
		if strings.TrimSpace(target.info.ID) == "" || !idleProbeTargets[target.info.ID] {
			continue
		}
		name := infoByID[target.info.ID].SessionNameMetadata
		probe := dt.startIdleProbe(target.info.ID)
		if name == "" || probe == nil {
			continue
		}
		go func(beadID, sessionName string, probe *idleProbeState) {
			idle := runtime.ShadowIdleProof(ctx, sp, sessionName, func(ctx context.Context) bool {
				return wp.WaitForIdle(ctx, sessionName, idleSleepProbeTimeoutFor(sp, sessionName)) == nil &&
					!idleProofHeldByBackgroundWork(sp, sessionName)
			})
			dt.finishIdleProbe(beadID, probe, idle, clk.Now().UTC())
		}(target.info.ID, name, probe)
	}
}

func clearCompletedIdleProbe(beadID string, dt *drainTracker) {
	if dt == nil {
		return
	}
	probe, ok := dt.idleProbe(beadID)
	if ok && probe.ready {
		dt.clearIdleProbe(beadID)
	}
}

// clearMissingIdleProbes drops idle-probe state for any session that has left
// the tick's working set. It uses infoByID purely as a presence oracle: an id
// absent from the snapshot is a session no longer under reconciliation, so its
// stale probe must be cleared. infoByID carries exactly the ids of the tick's
// row feed (built 1:1 from orderedRows, never keyed beyond it, and refresh only
// updates existing entries), so it is the authoritative presence set.
func clearMissingIdleProbes(dt *drainTracker, infoByID map[string]sessionpkg.Info) {
	if dt == nil {
		return
	}
	dt.mu.Lock()
	var stale []string
	for id := range dt.idleProbes {
		if _, ok := infoByID[id]; !ok {
			stale = append(stale, id)
		}
	}
	// The live-claim veto log-once markers follow the same lifetime: a session
	// that left the snapshot no longer needs its dedupe entry.
	for id := range dt.liveClaimVetoes {
		if _, ok := infoByID[id]; !ok {
			delete(dt.liveClaimVetoes, id)
		}
	}
	dt.mu.Unlock()
	for _, id := range stale {
		dt.clearIdleProbe(id)
	}
}

// resolveWorkDirAgainstCity anchors a bead-stored work_dir value to the city
// root. Worktree-per-bead dispatch stores this metadata city-relative (e.g.
// ".gc/worktrees/gascity/builder/<slug>") so the value stays valid across
// machines with different absolute city paths; resolving it with os.Stat
// directly would instead resolve against the calling process's cwd, which is
// how scaffold staging leaked into shared long-lived worktrees (ga-ajw1no).
// Already-absolute values (the legacy convention) pass through unchanged.
func resolveWorkDirAgainstCity(cityPath, workDir string) string {
	if workDir == "" || cityPath == "" || filepath.IsAbs(workDir) {
		return workDir
	}
	return filepath.Join(cityPath, workDir)
}

// resolveTaskWorkDir checks the agent's assigned task beads for a work_dir
// metadata field. If a task bead has work_dir set and the directory exists
// on disk, that path is returned. This lets the reconciler start the agent
// in the worktree that the previous session (or this session's prior run)
// created, without any prompt-side logic.
func resolveTaskWorkDir(cityPath string, store beads.Store, assignees ...string) string {
	if store == nil {
		return ""
	}
	seen := make(map[string]bool, len(assignees))
	for _, assignee := range assignees {
		assignee = strings.TrimSpace(assignee)
		if assignee == "" || seen[assignee] {
			continue
		}
		seen[assignee] = true
		assigned, err := store.List(beads.ListQuery{
			Assignee: assignee,
			Status:   "in_progress",
			Live:     true,
			TierMode: beads.TierBoth,
			Sort:     beads.SortCreatedDesc,
		})
		if err != nil {
			continue
		}
		for _, b := range assigned {
			if workDir := resolveTaskBeadWorkDir(cityPath, store, b); workDir != "" {
				return workDir
			}
		}
	}
	return ""
}

func resolveTaskBeadWorkDir(cityPath string, store beads.Store, bead beads.Bead) string {
	if sourceWorkDir := resolveDrainSourceWorkDir(cityPath, store, bead); sourceWorkDir != "" {
		return sourceWorkDir
	}
	// Only the legacy `work_dir` key is launch authority: it is the worktree
	// CREATOR's record. `gc.work_dir` is deliberately NOT read here — it is an
	// observability stamp reconciliation mirrors (see
	// workDirStampHasOwnershipEvidence) from the observed cwd, and for
	// non-pool sessions writes unconditionally. Feeding an observed-cwd mirror
	// back in as the next launch's authority is a feedback loop: any one-time
	// divergence (including one caused by this very code, via the
	// role-name/logical-template scope-widener in taskWorkDirAssignees)
	// becomes self-perpetuating and survives the config changes meant to
	// correct it.
	workDir := strings.TrimSpace(bead.Metadata[beadmeta.LegacyWorkDirMetadataKey])
	if workDir == "" {
		return ""
	}
	resolved := resolveWorkDirAgainstCity(cityPath, workDir)
	if info, err := os.Stat(resolved); err == nil && info.IsDir() {
		return resolved
	}
	return ""
}

// resolveDrainSourceWorkDir returns the prepared source anchor's worktree for
// a drain item step. The drain recipe is materialized before prepare-worktree
// creates that directory, so copied step metadata can still name the launcher
// checkout. The source anchor is the durable post-prepare authority.
func resolveDrainSourceWorkDir(cityPath string, store beads.Store, bead beads.Bead) string {
	return resolveDrainSourceWorkDirWith(cityPath, store.Get, bead)
}

// resolveDrainSourceWorkDirWith is resolveDrainSourceWorkDir reading the root
// and the drain member through get, which may span stores: the root is a graph
// row and the member a work bead.
func resolveDrainSourceWorkDirWith(cityPath string, get func(string) (beads.Bead, error), bead beads.Bead) string {
	root := bead
	if rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey]); rootID != "" && rootID != bead.ID {
		resolvedRoot, err := get(rootID)
		if err != nil {
			return ""
		}
		root = resolvedRoot
	}
	memberID := strings.TrimSpace(root.Metadata[beadmeta.DrainMemberIDMetadataKey])
	if memberID == "" {
		return ""
	}
	source, err := get(memberID)
	if err != nil {
		return ""
	}
	for _, key := range []string{beadmeta.LegacyWorkDirMetadataKey, beadmeta.WorkDirMetadataKey} {
		workDir := strings.TrimSpace(source.Metadata[key])
		if workDir == "" {
			continue
		}
		resolved := resolveWorkDirAgainstCity(cityPath, workDir)
		if info, err := os.Stat(resolved); err == nil && info.IsDir() {
			return resolved
		}
	}
	return ""
}

// dispatchOptionMetadataKey returns the bead-metadata key carrying a
// per-dispatch provider option choice for the given OptionsSchema key.
func dispatchOptionMetadataKey(key string) string {
	return beadmeta.OptionMetadataPrefix + key
}

// errWorkUnread is a launch that could not read the work of its session, so that
// nobody knows which permission that work asks for. No bead is at fault, and a
// later try may read it.
var errWorkUnread = errors.New("reading the work of the session")

// errRigStoreNotOpen: a rig that serves has no open store to read.
var errRigStoreNotOpen = errors.New("its store is not open")

// assignedTasks returns the in-progress beads in store that are assigned to one of
// assignees, in the order of assignees and the newest first for each.
func assignedTasks(store beads.SessionStore, assignees ...string) ([]beads.Bead, error) {
	var tasks []beads.Bead
	seen := make(map[string]bool, len(assignees))
	for _, assignee := range assignees {
		assignee = strings.TrimSpace(assignee)
		if beads.IsNilStore(store) || assignee == "" || seen[assignee] {
			continue
		}
		seen[assignee] = true
		assigned, err := store.List(beads.ListQuery{
			Assignee: assignee,
			Status:   "in_progress",
			Live:     true,
			TierMode: beads.TierBoth,
			Sort:     beads.SortCreatedDesc,
		})
		if err != nil {
			return nil, fmt.Errorf("listing in-progress work assigned to %q: %w", assignee, err)
		}
		tasks = append(tasks, assigned...)
	}
	return tasks, nil
}

// seatClaims is the claimed (in-progress) work a session holds, as far as it could
// be read.
type seatClaims struct {
	beads  []beads.Bead
	unread []unreadLeg // where it could not
}

// claimedWorkProbe finds the claimed work of a session.
type claimedWorkProbe func(info sessionpkg.Info) (seatClaims, error)

// workOptions are the option choices a launch takes from the work of its session.
type workOptions struct {
	values      map[string]string // by option key
	permissions map[string]string // those of values that set a permission
}

// dispatchOptionSources are the reads a launch's work-bead options need beyond the
// session store. claimedWork finds the work the session has claimed on any serving
// leg it can claim from; trigger resolves the trigger bead by id through the city's
// residency contract. A nil trigger reads the session store only for a same-store
// stamp; a nil claimedWork leaves the claims in the session store as the only ones.
// namedStamp reads the trigger for the check of a named session's stamp, which
// asks more of it than a launch does (legsNamedStampResolver); nil reads the
// session store.
type dispatchOptionSources struct {
	trigger     warmClaimTriggerResolver
	namedStamp  warmClaimTriggerResolver
	claimedWork claimedWorkProbe
	// adopts prepares the commit of a runtime that already runs: nothing is
	// launched, so no bead's options are read and none can refuse.
	adopts bool
	// read answers with the options the caller read before (the v2 start, which
	// records them in its PreWake); nil reads them now.
	read func() (workOptions, error)
}

// reconcileDispatchOptionSources returns the dispatch option sources a reconcile
// pass's starts and launch-drift relaunches read: the caller's, with those it did
// not supply filled in over sw's legs. These hold only the serving rigs: a
// suspended rig gets no bd call at all (suspension is quiescence), so a claim held
// there counts for nothing.
func reconcileDispatchOptionSources(opts startExecutionOptions, sw *SeatWork) dispatchOptionSources {
	sources := opts.dispatchOptionSources
	if sources.claimedWork == nil {
		sources.claimedWork = reachableClaimedWorkProbe(sw)
	}
	if sources.trigger == nil {
		sources.trigger = legsTriggerResolver(sw.Legs())
	}
	if sources.namedStamp == nil {
		sources.namedStamp = legsNamedStampResolver(sw.Legs())
	}
	return sources
}

// reachableClaimedWorkProbe returns the claimedWorkProbe a reconcile pass hands
// its launches: the in-progress work assigned to the session on all of sw's legs,
// the ones the drain gates read, each bead from its own store and the newest first.
// A leg that does not answer, and a serving rig without a leg because its store is
// not open, is unread, not "holds nothing".
func reachableClaimedWorkProbe(sw *SeatWork) claimedWorkProbe {
	return func(info sessionpkg.Info) (seatClaims, error) {
		hits, unread, err := sw.matchLegs(seatWorkQuery{scope: releaseScope(info, sw.Legs().cfg), statuses: []string{"in_progress"}})
		claimed := seatClaims{unread: unread}
		for _, hit := range hits {
			claimed.beads = append(claimed.beads, hit.bead)
		}
		slices.SortStableFunc(claimed.beads, func(a, b beads.Bead) int { return b.CreatedAt.Compare(a.CreatedAt) })
		for _, rig := range sw.Legs().unopened {
			claimed.unread = append(claimed.unread, unreadLeg{LegError: storeref.LegError{Ref: storeref.RigRef(rig), Err: errRigStoreNotOpen}, onError: storeref.PolicyPartialDegrade})
		}
		return claimed, err
	}
}

// stopsStartOf reports whether a session of rig ("" for the city's) must not start
// while leg cannot be read: the city's work store, a class store or its own rig's.
// Another rig's store seldom holds a claim of it, and one that is down must not
// stop the whole city.
func (l unreadLeg) stopsStartOf(rig string) bool {
	return l.onError != storeref.PolicyPartialDegrade || rig != "" && l.Ref == storeref.RigRef(rig)
}

// resolveDispatchOptionOverrides returns the one-shot provider option choices a
// launch applies from the opt_<OptionsSchema key> metadata of its session's work
// (launchWork), less those sessionOverrides set. Work beads use the same metadata
// convention as session beads, so a provider can consume opt_model, opt_effort, or
// future schema options without a new gc.* field.
//
// The first bead that has any supplies the options, except that the permission
// options of every bead count: the session works on all of them. While another
// rig's store cannot be read, a claim there goes unseen, and the permission options
// its last launch recorded count like those of one more bead: this launch takes no
// fewer. The error is a startRefusal: over a bead whose permission options no launch
// can honor, over two that name different values for one, and over work that cannot
// be read.
func resolveDispatchOptionOverrides(candidate startCandidate, cityPath string, cfg *config.City, store beads.Store, rp *config.ResolvedProvider, sessionOverrides map[string]string, sources dispatchOptionSources) (workOptions, error) {
	if sources.read != nil {
		return sources.read()
	}
	if rp == nil {
		return workOptions{}, nil
	}
	work, partial, err := launchWork(candidate, cityPath, cfg, sessionFrontDoor(store).Store(), sources)
	if err != nil {
		return workOptions{}, &startRefusal{seat: candidate.info, err: fmt.Errorf("%w: %w", errWorkUnread, err)}
	}
	if len(work) == 0 && !partial {
		return workOptions{}, nil
	}
	options := workOptions{values: make(map[string]string), permissions: make(map[string]string)}
	namedBy := make(map[string]string) // who asks for a permission option
	if partial {
		recorded, err := sessionpkg.DecodeWorkPermissions(candidate.info.WorkPermissions)
		if err == nil {
			err = checkWorkOptions(rp, withoutOverridden(recorded, sessionOverrides), sessionOverrides)
		}
		if err != nil {
			return workOptions{}, &startRefusal{seat: candidate.info, err: fmt.Errorf("the permission options its last launch took from its work, which cannot all be read now: %w", err)}
		}
		for key, value := range recorded {
			options.permissions[key], namedBy[key] = value, "the work of its last launch, which cannot all be read now,"
		}
		options.values = withoutOverridden(recorded, sessionOverrides)
	}
	sawOptions := false
	for _, b := range work {
		asked, saw := workBeadOptionOverrides(b, rp)
		asked = withoutOverridden(asked, sessionOverrides)
		if err := checkWorkOptions(rp, asked, sessionOverrides); err != nil {
			return workOptions{}, &startRefusal{seat: candidate.info, workBeadID: b.ID, assignee: strings.TrimSpace(b.Assignee), err: err}
		}
		for _, key := range slices.Sorted(maps.Keys(asked)) {
			value := asked[key]
			switch by, named := namedBy[key]; {
			case !rp.IsPermissionOption(key):
				if !sawOptions {
					options.values[key] = value
				}
			case named && options.permissions[key] != value:
				return workOptions{}, &startRefusal{seat: candidate.info, err: fmt.Errorf("%w: %s asks for %s = %q and work bead %s for %q, and the session has to hold to both",
					config.ErrContradictoryPermissions, by, key, options.permissions[key], b.ID, value)}
			default:
				options.values[key], options.permissions[key], namedBy[key] = value, value, "work bead "+b.ID
			}
		}
		sawOptions = sawOptions || saw
	}
	return options, nil
}

// withoutOverridden returns a copy of options without those that overrides set.
func withoutOverridden(options, overrides map[string]string) map[string]string {
	left := make(map[string]string, len(options))
	for key, value := range options {
		if _, overridden := overrides[key]; !overridden {
			left[key] = value
		}
	}
	return left
}

// checkWorkOptions is why no launch can honor the permission options among those
// a work bead asks rp for, beside the session's own.
func checkWorkOptions(rp *config.ResolvedProvider, asked, sessionOverrides map[string]string) error {
	if len(asked) == 0 {
		return nil
	}
	if err := rp.CheckWorkOptions(asked); err != nil {
		return err
	}
	launch := maps.Clone(asked)
	maps.Copy(launch, sessionOverrides)
	return rp.CheckPermissions(launch)
}

// launchWork returns the work beads a launch takes options from: every bead the
// session has claimed (in progress) or, when it has claimed none, its trigger bead
// (the routed demand it was spawned for), so a pool session spawned on unassigned
// demand launches with that step's pins. A read that fails is not "holds nothing":
// it is an error, or, for the store of a rig that is not the session's own
// (unreadLeg.stopsStartOf), logged and makes the answer partial. It never
// influences what the session claims. The two reads of claims match different
// identity sets on purpose: the session-store read uses taskWorkDirAssignees
// (including a transient pool-slot alias and the bare template, which a concrete
// pool session of a named session's template leaves out), the cross-leg probe the
// drain gates' sessionAssignmentIdentifiersForConfigInfo (excluding both). Keep the
// session-store read first: the probe alone misses a claim held under those.
func launchWork(candidate startCandidate, cityPath string, cfg *config.City, store beads.SessionStore, sources dispatchOptionSources) (work []beads.Bead, partial bool, err error) {
	assignees := taskWorkDirAssignees(candidate, cfg)
	work, err = assignedTasks(store, assignees...)
	if err != nil {
		return nil, false, err
	}
	var claimed seatClaims
	if sources.claimedWork != nil {
		if claimed, err = sources.claimedWork(candidate.info); err != nil {
			return nil, false, fmt.Errorf("listing its claimed work: %w", err)
		}
	}
	for _, leg := range claimed.unread {
		if leg.stopsStartOf(candidate.tp.RigName) {
			return nil, false, fmt.Errorf("listing its claimed work: %w", leg.LegError)
		}
	}
	for _, leg := range claimed.unread {
		log.Printf("ERROR: session %s starts although %s cannot be read: a claim it holds there was not checked for the permission it asks for: %v", candidate.info.ID, leg.Ref, leg.Err)
	}
	partial = len(claimed.unread) > 0
	if work = append(work, claimed.beads...); len(work) > 0 {
		return work, partial, nil
	}
	work, err = triggerWork(candidate, cityPath, cfg, store, sources, assignees, claimed.unread)
	return work, partial, err
}

// triggerWork returns the candidate's trigger bead while it is the session's step.
// The bead is read through sources.trigger (the city's residency contract) when
// one is supplied; a miss there does not fall back to store. Without a resolver
// the session store is read only when the gc.trigger_bead_store_ref stamp names
// that same store, so a foreign rig stamp fails closed rather than reading a
// same-id bead from the wrong store. One that is not found because its rig is among
// unread is an error, like one whose read fails.
func triggerWork(candidate startCandidate, cityPath string, cfg *config.City, store beads.SessionStore, sources dispatchOptionSources, assignees []string, unread []unreadLeg) ([]beads.Bead, error) {
	triggerID := strings.TrimSpace(candidate.info.TriggerBeadID)
	if triggerID == "" {
		return nil, nil
	}
	var (
		trigger beads.Bead
		err     error
	)
	switch {
	case sources.trigger != nil:
		trigger, err = sources.trigger(triggerID)
	case !beads.IsNilStore(store) && namedTriggerRefIsSameStore(candidate.info.TriggerBeadStoreRef, loadedCityName(cfg, cityPath)):
		trigger, err = store.Get(triggerID)
	default:
		return nil, nil
	}
	switch {
	case errors.Is(err, beads.ErrNotFound):
		for _, leg := range unread {
			if string(leg.Ref) == strings.TrimSpace(candidate.info.TriggerBeadStoreRef) {
				return nil, fmt.Errorf("looking for its trigger bead %s: %w", triggerID, leg.LegError)
			}
		}
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("reading its trigger bead %s: %w", triggerID, err)
	case !triggerBeadIsLaunchStep(trigger, assignees):
		return nil, nil
	}
	return []beads.Bead{trigger}, nil
}

// triggerBeadIsLaunchStep reports whether a trigger bead is still this session's
// step: not closed, and assigned to one of the candidate's identifiers or, when
// unassigned, served to workers. A named session keeps its trigger stamp while the
// bead is held or waits for a person, and starts for other work.
func triggerBeadIsLaunchStep(b beads.Bead, assignees []string) bool {
	if strings.EqualFold(strings.TrimSpace(b.Status), "closed") {
		return false
	}
	assignee := strings.TrimSpace(b.Assignee)
	if assignee == "" {
		return demandRowServable(b)
	}
	for _, candidate := range assignees {
		if candidate = strings.TrimSpace(candidate); candidate != "" && candidate == assignee {
			return true
		}
	}
	return false
}

// workBeadOptionOverrides reads the options b asks rp for, and reports whether it
// names any. A value its option does not take is skipped, except in a permission
// option: that one stays, as does a permission option rp does not have, for the
// launch to refuse (config.CheckWorkOptions). A control bead has its options from
// the step it controls. They are for the step's worker, not for the dispatcher
// that runs the control, which has no such options.
func workBeadOptionOverrides(b beads.Bead, rp *config.ResolvedProvider) (map[string]string, bool) {
	if rp == nil {
		return nil, false
	}
	control := beadmeta.IsControlKind(strings.TrimSpace(b.Metadata[beadmeta.KindMetadataKey]))
	overrides := make(map[string]string)
	sawOptions := false
	for _, metadataKey := range slices.Sorted(maps.Keys(b.Metadata)) {
		key, ok := strings.CutPrefix(metadataKey, beadmeta.OptionMetadataPrefix)
		if !ok {
			continue
		}
		permission := !control && rp.IsPermissionOption(key)
		if !permission && !slices.ContainsFunc(rp.OptionsSchema, func(opt config.ProviderOption) bool { return opt.Key == key }) {
			continue
		}
		sawOptions = true
		value := strings.TrimSpace(b.Metadata[metadataKey])
		if value == "" {
			continue
		}
		if _, err := config.ResolveExplicitOptions(rp.OptionsSchema, map[string]string{key: value}); err != nil && !permission {
			log.Printf("work %s: ignoring %s=%q: %v", b.ID, metadataKey, value, err)
			continue
		}
		overrides[key] = value
	}
	return overrides, sawOptions
}

type assignedTaskWorkDir struct {
	path      string
	createdAt time.Time
}

// newAssignedTaskWorkDirResolver resolves work_dir values from the
// reconciler's snapshot; misses intentionally fall back to the live lookup.
func newAssignedTaskWorkDirResolver(cityPath string, assignedWorkBeads []beads.Bead) taskWorkDirResolver {
	index := make(map[string]assignedTaskWorkDir)
	for _, bead := range assignedWorkBeads {
		if bead.Status != "in_progress" {
			continue
		}
		assignee := strings.TrimSpace(bead.Assignee)
		if assignee == "" {
			continue
		}
		workDir := strings.TrimSpace(bead.Metadata["work_dir"])
		if workDir == "" {
			continue
		}
		workDir = resolveWorkDirAgainstCity(cityPath, workDir)
		info, err := os.Stat(workDir)
		if err != nil || !info.IsDir() {
			continue
		}
		current, ok := index[assignee]
		if ok && !bead.CreatedAt.After(current.createdAt) {
			continue
		}
		index[assignee] = assignedTaskWorkDir{path: workDir, createdAt: bead.CreatedAt}
	}
	return func(candidate startCandidate, cfg *config.City) string {
		for _, assignee := range taskWorkDirAssignees(candidate, cfg) {
			if workDir := index[strings.TrimSpace(assignee)].path; workDir != "" {
				return workDir
			}
		}
		return ""
	}
}

// truncateHashForLog returns a short representation of a fingerprint hash
// for log output. Preserves any v<digits>: prefix so the version stays
// visible alongside the hex tail.
func truncateHashForLog(h string) string {
	if i := strings.IndexByte(h, ':'); i >= 0 {
		end := i + 1 + 10
		if end > len(h) {
			end = len(h)
		}
		return h[:end]
	}
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// truncateCrashPaneOutput caps a pane capture to at most maxLines lines,
// keeping the first and last halves and eliding the middle. Output at or
// under the cap is returned unchanged. Used to bound session.crashed event
// payloads independent of the larger peek used for classifier heuristics
// (rateLimitPeekLines) — see crashEventPaneOutputMaxLines (#5355).
func truncateCrashPaneOutput(output string, maxLines int) string {
	if maxLines <= 0 {
		return output
	}
	lines := strings.Split(output, "\n")
	if len(lines) <= maxLines {
		return output
	}
	head := maxLines / 2
	tail := maxLines - head
	omitted := len(lines) - head - tail
	var b strings.Builder
	b.WriteString(strings.Join(lines[:head], "\n"))
	fmt.Fprintf(&b, "\n… %d lines omitted …\n", omitted)
	b.WriteString(strings.Join(lines[len(lines)-tail:], "\n"))
	return b.String()
}

// rebaselineLegacyHashOutcome picks the trace outcome that matches a
// stored hash about to be silently rebaselined; prePolicy is the config's
// hash as the v6 binary computed it.
func rebaselineLegacyHashOutcome(stored, prePolicy string) TraceOutcomeCode {
	if stored == prePolicy {
		return TraceOutcomeRebaselinedPrePolicy
	}
	if runtime.IsVersionMismatchedHash(stored) {
		return TraceOutcomeRebaselinedVersionMismatch
	}
	return TraceOutcomeRebaselinedUnversioned
}

// sessionHashRebaselineMetadata builds the fingerprint metadata fields
// — started_config_hash, started_live_hash, live_hash, started_provision_hash,
// started_launch_hash, core_hash_breakdown — from a resolved agent config.
// Callers merge the result into a session bead's metadata batch to move its
// config-drift baseline to agentCfg. This is the full-rebaseline form (legacy/
// version-artifact rebaseline): the config did not actually change, so every
// baseline — including the live half — moves to the current binary's hashes.
func sessionHashRebaselineMetadata(agentCfg runtime.Config) (map[string]string, error) {
	breakdownJSON, err := json.Marshal(runtime.CoreFingerprintBreakdown(agentCfg))
	if err != nil {
		return nil, fmt.Errorf("marshaling core_hash_breakdown: %w", err)
	}
	liveHash := runtime.LiveFingerprint(agentCfg)
	return map[string]string{
		"started_config_hash":    runtime.CoreFingerprint(agentCfg),
		"started_live_hash":      liveHash,
		"live_hash":              liveHash,
		"started_provision_hash": runtime.ProvisionFingerprint(agentCfg),
		"started_launch_hash":    runtime.LaunchFingerprint(agentCfg),
		"core_hash_breakdown":    string(breakdownJSON),
	}, nil
}

// silentRebaselineSessionHashes overwrites the six fingerprint metadata
// fields (started_config_hash, started_provision_hash, started_launch_hash,
// started_live_hash, live_hash, core_hash_breakdown) with values produced by
// the current binary. Used when a stored hash carries no version prefix or a
// version prefix that does not match runtime.FingerprintVersion. The
// reconciler invokes this instead of draining the session — the hash
// mismatch is purely a versioning artifact, not real config drift. keepLive
// moves the core baseline alone, for a v6 core hash (one only for config
// unchanged since, runtime.IsCoreHashArtifact): the live check compares the
// live pair on its own, so a changed session_live is still applied.
//
// Returns (patch, nil) on success, (nil, err) on persist error, (nil, nil)
// when nothing was written (nil session or nil front-door). The caller folds
// the returned patch onto the typed snapshot via ApplyPatch (nil is a no-op).
func silentRebaselineSessionHashes(id string, sessFront *sessionpkg.Store, agentCfg runtime.Config, keepLive bool) (map[string]string, error) {
	if id == "" || sessFront == nil {
		return nil, nil
	}
	patch, err := sessionHashRebaselineMetadata(agentCfg)
	if err != nil {
		return nil, err
	}
	if keepLive {
		delete(patch, "started_live_hash")
		delete(patch, "live_hash")
	}
	if err := sessFront.ApplyPatch(id, patch); err != nil {
		return nil, fmt.Errorf("rebaselining hashes: %w", err)
	}
	// The caller folds the returned patch onto the typed snapshot (write-returns-
	// Info). The rebaselined hash fields are never read off the raw session bead
	// this tick — the drift decision reads Info.StartedConfigHash and the start
	// path re-reads started_config_hash off a fresh store.Get — so Step 5c dropped
	// the raw session.Metadata mirror.
	return patch, nil
}

// relaunchAgentForLaunchDrift handles a launch-only config-drift (B2.3): the
// LaunchFingerprint moved while the ProvisionFingerprint held, so the agent can
// be re-launched in the existing warm box instead of a full re-provision
// restart. It mirrors the live-drift→RunLive clause: act, and on success
// rebaseline the Core/provision/launch baselines so the next tick sees no drift.
//
// The config handed to Relaunch is derived by buildPreparedStart — the SAME
// derivation the fresh-start and pending-create-recovery paths use — so the
// relaunched agent resumes its tracked conversation (resolveSessionCommand adds
// --resume/--session-id), carries the runtime env (GC_SESSION_ID, instance
// token, GC_PROVIDER, trigger-bead env), and does NOT re-send the full startup
// prompt (the !firstStart prompt-strip + restart-nudge block). The drift
// COMPARISON still uses the hash-form sessionCoreConfigForHashInfo; only the
// EXECUTED config and the rebaselined baselines come from buildPreparedStart.
//
// Returns (true, launchBatch) iff the agent was relaunched and hashes were
// rebaselined (the caller folds launchBatch onto the typed snapshot and
// `continue`s), and (true, nil) when another holder has the runtime lease or the
// session's work cannot be read now (a later tick decides again); any other lease
// failure is (false, nil), the full-restart fallback. Returns (false, fold) when
// the provider cannot relaunch,
// buildPreparedStart minted a speculative resume key (a warm relaunch would
// --resume a key naming a conversation that was never created), the
// prepare/precondition/relaunch step failed, or the rebaseline failed — the
// caller folds the prepare residue (buildPreparedStart mints/clears session-key
// and instance_token metadata) and falls through to the full restart. The fold
// is nil only when no buildPreparedStart side effect ran (the RelaunchProvider
// gate rejected the runtime before any preparation).
//
// The deferral guards (attached / named-active / pending-interaction / open
// assigned work) are honored by the CALLER: this is invoked only after those
// guards have passed at each restart site, exactly where the full restart would
// otherwise fire — a respawn is as disruptive as a restart, so it earns the same
// protection.
func relaunchAgentForLaunchDrift(
	ctx context.Context,
	sp runtime.Provider,
	sessFront *sessionpkg.Store,
	info sessionpkg.Info,
	name string,
	tp TemplateParams,
	cityPath string,
	cfg *config.City,
	store beads.Store,
	dispatchSources dispatchOptionSources,
	storedHash, currentHash string,
	storedProvisionHash, storedLaunchHash string,
	driftedFields []string,
	rec events.Recorder,
	trace *sessionReconcilerTraceCycle,
	stdout, stderr io.Writer,
) (bool, map[string]string) {
	r, ok := sp.(runtime.RelaunchProvider)
	if !ok {
		// Conjoined runtimes (subprocess/acp/t3bridge) do not implement
		// RelaunchProvider; fall through to the full restart. No side effects yet —
		// no buildPreparedStart residue to fold.
		return false, nil
	}
	// The relaunch starts the row's agent again: it runs under the runtime
	// lease (I-LEASE), taken without waiting before the preparation's writes,
	// and its provider call runs on the lease's Watch. A name another holder
	// has defers it, writing nothing and skipping the full restart too: the
	// next tick decides again. Any other lease failure falls back to the full
	// restart (whose stop takes the lease itself), so drift is never stuck.
	if leaseName := strings.TrimSpace(name); leaseName != "" {
		lease, release, err := tryRuntimeLease(store, cityPath, leaseName, info.ID, sessionpkg.RuntimeLeaseTTLFor(cfg))
		if err != nil {
			if errors.Is(err, sessionpkg.ErrRuntimeLeaseBusy) {
				fmt.Fprintf(stderr, "session reconciler: relaunch %s deferred: %v\n", name, err) //nolint:errcheck
				return true, nil
			}
			fmt.Fprintf(stderr, "session reconciler: relaunch %s: %v; falling back to full restart\n", name, err) //nolint:errcheck
			return false, nil
		}
		defer release()
		if lease != nil && lease.Epoch() != 0 {
			if watched, cancel, err := lease.Watch(ctx, startLeaseWatchEvery); err == nil {
				defer cancel()
				ctx = watched
			}
		}
	}
	// Capture whether the bead already tracked a resumable conversation BEFORE
	// buildPreparedStart runs. An empty session_key means any key the preparation
	// mints below (for a SessionIDFlag provider) is speculative: it names a
	// conversation the relaunch has not created yet. Such a speculative key must
	// never be executed as `--resume` and must never survive into the full-restart
	// fallback, or a future start would --resume a phantom conversation. Both halves
	// are enforced below: the minted-speculative-key guard before Relaunch prevents
	// execution, and relaunchAbortResidueFold clears the key on every abort path.
	hadResumeKeyBeforePrepare := strings.TrimSpace(info.SessionKey) != ""
	// Derive the executable config exactly as the fresh-start / pending-create
	// recovery paths do. cityPath resolves the session's work_dir against the city;
	// the nil work-dir resolver is correct because both call sites sit behind the
	// no-open-assigned-work / not-active deferral guards. dispatchSources are the
	// tick's trigger resolver and claimed-work probe, so an unclaimed pool seat is
	// relaunched with the opt_* pins of a trigger bead in any store, as its fresh
	// start would be; the pins are applied after the hashes, so the anti-skew gate
	// and the rebaseline are unaffected. Deliberately buildPreparedStart*, NOT
	// prepareStartCandidateForCity — the session is alive, not waking, so no
	// preWakeCommit / named-template refresh. The SECOND return value is the
	// fold-coherent Info: every start-prep mutation (stale-resume clear,
	// session_key / instance_token mint) is folded onto it the moment it persists,
	// so it is the post-prepare state on the success AND the error return.
	prepared, preparedInfo, err := buildPreparedStartWithWorkDirResolver(startCandidate{info: info, tp: tp}, cityPath, cfg, store, nil, dispatchSources)
	if errors.Is(err, errWorkUnread) {
		// A full restart could not start again either: it reads the same work.
		fmt.Fprintf(stderr, "session reconciler: relaunch %s deferred: %v\n", name, err) //nolint:errcheck
		return true, nil
	}
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: preparing relaunch config for %s: %v; falling back to full restart\n", name, err) //nolint:errcheck
		return false, relaunchAbortResidueFold(preparedInfo, sessFront, hadResumeKeyBeforePrepare)
	}
	// Anti-skew gate: the launch-only-drift verdict was computed from the hash-form
	// config; relaunch only if it still holds for the prepared config. A mismatch
	// means a concurrent bead mutation or a derivation divergence between the
	// hash-form and prepared configs — take the full restart rather than
	// relaunch-then-rebaseline against an unverified baseline.
	if prepared.coreHash != currentHash || !prepared.provisionMatches(storedProvisionHash) || prepared.launchMatches(storedLaunchHash) {
		fmt.Fprintf(stderr, "session reconciler: relaunch precondition skew for %s (core=%v provision=%v launch-unchanged=%v); falling back to full restart\n", //nolint:errcheck
			name, prepared.coreHash != currentHash, !prepared.provisionMatches(storedProvisionHash), prepared.launchMatches(storedLaunchHash))
		return false, relaunchAbortResidueFold(preparedInfo, sessFront, hadResumeKeyBeforePrepare)
	}
	// A warm-box relaunch resumes a TRACKED conversation. When the bead carried no
	// session_key before preparation but buildPreparedStart minted one — a
	// SessionIDFlag provider with no prior key — that key is speculative:
	// started_config_hash is set, so firstStart is false and resolveSessionCommand
	// built `--resume <minted-key>` for a conversation that was never created.
	// Executing that relaunch resumes a phantom, and a provider that reports success
	// would then rebaseline and persist the minted key, tying every future start to
	// a conversation that does not exist. Fall back to the full restart, which
	// starts fresh; relaunchAbortResidueFold clears the speculative key so
	// resetConfiguredNamedSessionForConfigDrift's preserve-resume gate cannot carry
	// it forward.
	//
	// Scope this to an ACTUAL mint (session_key populated only during preparation),
	// not merely "no prior key": a provider that mints no key (no SessionIDFlag)
	// built no `--resume`, so its bare warm relaunch carries no phantom and must
	// still proceed. A merely-stale prior key is also unaffected — buildPreparedStart
	// cleared it and zeroed started_config_hash before re-minting, so firstStart is
	// true, the command is a fresh `--session-id`, and hadResumeKeyBeforePrepare is
	// true, so this guard does not fire.
	if mintedSpeculativeResumeKey := !hadResumeKeyBeforePrepare && strings.TrimSpace(preparedInfo.SessionKey) != ""; mintedSpeculativeResumeKey {
		fmt.Fprintf(stderr, "session reconciler: launch-drift relaunch for %s minted a speculative resume key (no prior conversation); falling back to full restart\n", name) //nolint:errcheck
		return false, relaunchAbortResidueFold(preparedInfo, sessFront, hadResumeKeyBeforePrepare)
	}
	relaunchErr := r.Relaunch(ctx, name, prepared.cfg)
	// A startup nudge the runtime handed back (one held behind a dialog
	// under program_status = "on", row A20, or an un-welded exec launch's
	// first turn) is queued, never typed or failed.
	// A warm relaunch keeps the box's token, never the config's, so the turn
	// binds to the live token alone (else it is queued untagged).
	if err := queueStartupNudgeHandback(cityPath, cfg, sp, preparedInfo, name, "", relaunchErr == nil, time.Now()); err != nil {
		fmt.Fprintf(stderr, "session reconciler: relaunch %s: %v\n", name, err) //nolint:errcheck
	}
	if err := relaunchErr; err != nil {
		// ErrRelaunchUnsupported (a wrapper whose backend cannot relaunch) or a
		// genuine failure (e.g. the warm box vanished → ErrSessionNotFound). Fall
		// back to the full restart so the launch change is still applied.
		if !errors.Is(err, runtime.ErrRelaunchUnsupported) {
			fmt.Fprintf(stderr, "session reconciler: relaunch %s: %v; falling back to full restart\n", name, err) //nolint:errcheck
		}
		return false, relaunchAbortResidueFold(preparedInfo, sessFront, hadResumeKeyBeforePrepare)
	}
	fmt.Fprintf(stdout, "Launch-only config change for '%s', relaunched agent in warm box\n", tp.DisplayName()) //nolint:errcheck
	// The relaunch started a committed manual conversation fresh.
	if prepared.conversationReset {
		rec.Record(staleKeyConversationResetEvent(info, tp))
	}
	// Rebaseline the Core baseline (started_config_hash) and the partition
	// sub-hashes so the next tick sees no Core drift. The hashes come from
	// buildPreparedStart's PRE-rewrite fingerprints (prepared.coreHash etc.), NOT
	// the executed prepared.cfg (which carries the --resume rewrite + runtime env,
	// neither a fingerprint input), so the baseline matches what the next tick's
	// sessionCoreConfigForHashInfo comparison reproduces. started_live_hash is
	// DELIBERATELY left untouched: a relaunch MAY re-run SessionLive via the shared
	// orchestration tail (tmux and ssh do; k8s does not), so the live half is not
	// reliably re-applied here. Leaving the live hash alone keeps this
	// provider-independent — any concurrent live drift is re-applied idempotently by
	// the live-drift clause on the next tick (a redundant SessionLive re-apply is
	// harmless; a missed one self-heals).
	launchBatch, rebaseErr := rebaselineLaunchDriftHashesWithBatch(info.ID, sessFront, prepared.coreHash, prepared.provisionHash, prepared.launchHash, prepared.coreBreakdown)
	if rebaseErr != nil {
		// The agent is already relaunched; do not trigger a second restart. The
		// stale Core baseline self-corrects on a later rebaseline tick. Fold the
		// prepare residue so the snapshot still matches the persisted state.
		fmt.Fprintf(stderr, "session reconciler: rebaselining launch-drift hashes for %s: %v\n", name, rebaseErr) //nolint:errcheck
		launchBatch = pendingCreateResidueFold(preparedInfo)
	} else if tok := preparedInfo.InstanceToken; tok != "" && launchBatch != nil {
		// buildPreparedStart may mint instance_token onto the twin + store
		// (SetMarker) — a residue outside the rebaseline patch. Carry it in the fold
		// so the snapshot reflects it (mirrors pendingCreateResidueFold). Guard the
		// write on launchBatch != nil: rebaselineLaunchDriftHashesWithBatch documents
		// a (nil, nil) return when the id/front-door is empty, and a write to a nil
		// map panics.
		launchBatch["instance_token"] = tok
	}
	if trace != nil {
		trace.RecordDecision(TraceSiteReconcilerConfigDrift, TraceReasonConfigDrift, TraceOutcomeRelaunch, tp.TemplateName, name, configDriftTracePayload(storedHash, currentHash, driftedFields, nil))
	}
	rec.Record(events.Event{
		Type:    events.SessionUpdated,
		Actor:   "gc",
		Subject: tp.DisplayName(),
		Message: "agent relaunched (launch-only config change)",
	})
	return true, launchBatch
}

// relaunchAbortResidueFold is the buildPreparedStart residue fold for the paths
// that abort the launch-only-drift relaunch (prepare error, anti-skew skew, or
// relaunch failure) and fall back to the full restart. It exists to keep a
// speculatively-minted resume key from surviving the fallback.
//
// When the bead carried no session_key before preparation,
// buildPreparedStartWithWorkDirResolver minted one (persisting it to the store
// via SetMarker) so it could build the relaunch command. That key names a
// conversation the aborted relaunch never created. Left in place,
// resetConfiguredNamedSessionForConfigDrift would see a non-empty session_key
// plus the stale started_config_hash and PRESERVE both, so the next start would
// --resume a phantom conversation instead of doing the fresh restart the fallback
// is meant to provide. Clear the speculative key exactly as buildPreparedStart's
// own stale-resume guard does (session_key + started_config_hash +
// continuation_reset_pending, persisted to the store and folded onto the local
// Info), whose pendingCreateResidueFold below then carries the cleared
// started_config_hash onto the caller's snapshot.
//
// When a real resume key predated preparation, leave it untouched so the fallback
// resumes the prior conversation (the intended preserve-resume path).
func relaunchAbortResidueFold(info sessionpkg.Info, sessFront *sessionpkg.Store, hadResumeKeyBeforePrepare bool) map[string]string {
	if !hadResumeKeyBeforePrepare && strings.TrimSpace(info.SessionKey) != "" {
		info = info.ApplyPatch(clearStaleResumeKeyMetadata(info.ID, sessFront))
	}
	return pendingCreateResidueFold(info)
}

// rebaselineLaunchDriftHashesWithBatch moves a session's Core drift baseline to
// the relaunched config after a successful warm-box relaunch — started_config_hash
// + the provision/launch sub-hashes + core_hash_breakdown — WITHOUT touching
// started_live_hash/live_hash. The relaunch re-applied the launch half (the agent
// now runs the prepared config); the provision half was unchanged by definition.
// The live hash is left untouched because relaunch does not reliably re-apply the
// live half (tmux/ssh re-run SessionLive via the shared orchestration tail; k8s
// does not), so a concurrent SessionLive change is re-applied idempotently by the
// live-drift clause on the next tick. Contrast sessionHashRebaselineMetadata,
// which rebaselines every field (used when the config did not actually change).
//
// The hashes are passed in explicitly (from buildPreparedStart's pre-rewrite
// fingerprints) rather than recomputed here: the executed config carries the
// resolveSessionCommand --resume/--session-id rewrite and runtime env, which are
// NOT fingerprint inputs, so the baseline must be the durable-config hashes the
// next tick's sessionCoreConfigForHashInfo comparison will reproduce.
//
// Returns the mirrored patch on success so the caller can fold it onto the typed
// snapshot via ApplyPatch. Returns (nil, nil) when there is nothing to do (empty
// id / nil front-door), (nil, err) on any failure.
func rebaselineLaunchDriftHashesWithBatch(id string, sessFront *sessionpkg.Store, coreHash, provisionHash, launchHash string, breakdown runtime.BreakdownV1) (map[string]string, error) {
	if id == "" || sessFront == nil {
		return nil, nil
	}
	breakdownJSON, err := json.Marshal(breakdown)
	if err != nil {
		return nil, fmt.Errorf("marshaling core_hash_breakdown: %w", err)
	}
	patch := map[string]string{
		"started_config_hash":    coreHash,
		"started_provision_hash": provisionHash,
		"started_launch_hash":    launchHash,
		"core_hash_breakdown":    string(breakdownJSON),
	}
	if err := sessFront.ApplyPatch(id, patch); err != nil {
		return nil, fmt.Errorf("rebaselining launch-drift hashes: %w", err)
	}
	// The caller folds the returned patch onto the typed snapshot (write-returns-
	// Info). These rebaselined hash fields are never read off the raw session bead
	// this tick — the drift decision reads Info and the start path re-reads the
	// hash off a fresh store.Get — so Step 5c dropped the raw session.Metadata
	// mirror.
	return patch, nil
}

// resolveSessionCommand returns the command to use when starting a session.
// Precedence on a first start: fork (parentSID present + provider supports it)
// > fresh (SessionIDFlag) > resume. The fork form resumes a parent brain
// session, forks it into a new conversation, and binds gc's own session key so
// all downstream tracking treats the child as a normal session. On any
// subsequent wake (firstStart=false) the fork branch is skipped and the forked
// child resumes via its own key. wake_mode=fresh still mints a new conversation
// via SessionIDFlag when supported. Without SessionIDFlag, the launch command is
// unchanged on a forced-fresh wake or a first start with no session key, and a
// first start with a saved key resumes it. Fork preconditions (provider
// support, parent staleness, wake_mode) are validated upstream in
// buildPreparedStartWithWorkDirResolver, which fails loud rather than ever
// silently degrading a fork to a fresh start.
func resolveSessionCommand(command, sessionKey, parentSID string, rp *config.ResolvedProvider, firstStart, forceFresh bool) string {
	// forceFresh is part of the fork guard so this branch is self-contained: a
	// fork resumes the parent brain, which contradicts the "discard context, start
	// new" intent of wake_mode=fresh. validateForkLaunch already fails loud on a
	// forceFresh fork upstream, but keeping the guard here means the function
	// honors its own docstring in isolation and is not a trap for future callers.
	if firstStart && !forceFresh && parentSID != "" && rp.ForkFlag != "" && rp.SessionIDFlag != "" {
		return command + " " + rp.ResumeFlag + " " + parentSID +
			" " + rp.ForkFlag + " " + rp.SessionIDFlag + " " + sessionKey
	}
	if (firstStart || forceFresh) && rp.SessionIDFlag != "" {
		return command + " " + rp.SessionIDFlag + " " + sessionKey
	}
	// The provider cannot bind a caller-chosen session ID. A forced-fresh wake
	// launches bare. So does a first start with no saved key; a first start that
	// does have one resumes the conversation it names.
	if forceFresh || (firstStart && sessionKey == "") {
		return command
	}
	return resolveResumeCommand(command, sessionKey, rp)
}

// sessionCommandResumes reports whether resolveSessionCommand, given the same
// inputs, launches a resume of the session's own conversation: not a fresh
// start with its own id, and not a fork, which resumes its parent (mc-bm1af).
// It assumes a non-empty session key, which its only caller guarantees.
func sessionCommandResumes(parentSID string, rp *config.ResolvedProvider, firstStart, forceFresh bool) bool {
	switch {
	case firstStart && !forceFresh && parentSID != "" && rp.ForkFlag != "" && rp.SessionIDFlag != "":
		return false
	case forceFresh:
		return false
	case firstStart && rp.SessionIDFlag != "":
		return false
	}
	return rp.ResumeCommand != "" || rp.ResumeFlag != ""
}

// resolveResumeCommand returns the command to use when resuming a session.
// Priority: explicit resume_command (with {{.SessionKey}} expansion) >
// ResumeFlag/ResumeStyle auto-construction > original command unchanged.
func resolveResumeCommand(command, sessionKey string, rp *config.ResolvedProvider) string {
	// Explicit resume_command takes precedence.
	if rp.ResumeCommand != "" {
		return strings.ReplaceAll(rp.ResumeCommand, "{{.SessionKey}}", sessionKey)
	}
	// Fall back to ResumeFlag/ResumeStyle auto-construction.
	if rp.ResumeFlag == "" {
		return command
	}
	switch rp.ResumeStyle {
	case "subcommand":
		parts := strings.SplitN(command, " ", 2)
		if len(parts) == 2 {
			return parts[0] + " " + rp.ResumeFlag + " " + sessionKey + " " + parts[1]
		}
		return command + " " + rp.ResumeFlag + " " + sessionKey
	default: // "flag"
		return command + " " + rp.ResumeFlag + " " + sessionKey
	}
}
