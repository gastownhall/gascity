package main

// The terminal exit for a drain-ack stop-pending seat whose agent left its TURN
// but not its RUNTIME.
//
// A drain-acked session is parked at `state=draining,
// state_reason=drain-ack-stop-pending` and its stop is queued asynchronously.
// When the agent acks correctly and then keeps sitting at its prompt, the
// runtime never dies, so `finalizeDrainAckStopPendingSessions` observes
// `obs.Running || obs.Alive` on every tick and re-queues the same stop forever.
// Seven live seats sat that way for two days, each holding a pool slot name, so
// buildDesiredState answered "pool session name unavailable" and the pool could
// not mint replacements.
//
// # Why re-issuing the ordinary stop cannot be the answer
//
// The pre-existing loop ALREADY kills every tick, and for a pane that answers
// the kill it already works: the runtime dies, the next tick observes it dead,
// and the existing terminus closes the bead and frees the name. So the rows that
// sit for days are, by construction, exactly the ones the ordinary kill does not
// terminate — and `worker.Handle.Kill` is not a stronger kill than `Stop`, it is
// `Stop` minus the bead write (both land on `runtime.Provider.Stop`). An
// escalation that re-sends the same signal is the same signal sent more times.
//
// The tmux Stop does walk the pane's process tree with SIGTERM then SIGKILL, but
// it discovers targets by topology (descendants of the pane, plus process-group
// members reparented to init) and it never re-checks liveness after its final
// KILL wave, so it returns success unconditionally. A process that has escaped
// that topology outlives it silently.
//
// So the escalation's added force is `runtime.ProcessTableScanner`: it finds
// live agent roots by their GC_SESSION_ID environment variable — independent of
// provider artifacts and immune to setsid/reparenting/PGID changes — and
// terminates by PID with process-group signaling, 5s/3s windows, start-time
// identity, and an error when death is NOT confirmed. That capability already
// exists in-tree; what did not exist is a route to it for a live, tracked,
// open-bead session. Both existing callers skip `IsTracked` runtimes by design,
// which is every session we are trying to rescue.
//
// # Bypassing the IsTracked guard safely
//
// That guard is load-bearing, and it was doing TWO jobs. Replacing it needs both.
//
// Session-level authorization: the bead must be in the drain-ack stop-pending
// wedge state, its drain bound must have elapsed, it must hold no assigned work
// (a claim its own drain-ack gave up, held on it only until this stop, is not
// work it holds: sessionHasOpenAssignedWorkForEscalation), nobody may be
// attached and the pane must have been quiet, the runtime's GC_INSTANCE_TOKEN
// must still match the incarnation we parked, and the attempt must be durably
// paced.
//
// PER-PROCESS attribution, which is the half that is easy to miss: none of the
// above says WHICH process to signal. GC_SESSION_ID and GC_CITY_PATH are
// ordinary environment variables inherited by every child the agent ever
// spawned, and the scan promotes any of them to an "agent root" once it
// reparents to a subreaper — so matching on those two fields proves lineage, not
// ownership, and sweeps in every daemon an agent ever backgrounded. See
// drainAckForceTerminationTargets, which is where that fence lives.
//
// # What this pass does NOT do
//
// It does not close the bead. Closing is left to the finalizer's own
// `!obs.Running && !obs.Alive` arm on a later tick, which re-observes from
// scratch. Authorizing a close from inside the kill path was a real hazard:
// confirmDrainAckRuntimeDead reports true on a definite instance-token MISMATCH
// (meaning "someone else owns this name now", which is correct for "stop
// re-killing" and catastrophic for "close the bead"), and closing while a live
// pane holds the runtime name frees the bead without freeing the name, so the
// pool's next create fails the same way.
//
// It does not release a claim either. A claim the seat's drain-ack gave up
// stays assigned to the seat until that same fresh observation finds the
// runtime gone (releaseHeldForStop, in the finalize): a stop this pass could
// not land moves no work to another session.
//
// # A row it cannot force is still reported
//
// The force here is local: a process-table scan and signals by pid. A runtime
// on another host has no process here to find, so for it the pass adds nothing
// to the stop it re-issues, and says so in its outcome (no_process_table, or
// nothing_attributable for a pack whose boxes share the host). The same holds
// for a seat that still owns assigned work, which the pass refuses to force:
// that refusal is an outcome too (holds_assigned_work), raised at the
// escalation's pace instead of written to the journal alone. Every outcome is
// one session.drain_stop_escalated event, which is how a stop that will not
// land reaches someone: an order can mail on it. Nothing in this pass asks a
// provider to end a box by other means than its own stop; the runtime
// protocol has no such operation for a box whose agent still runs.
//
// # The identity set is the whole ballgame
//
// The assigned-work gate probes the seat's RefuseScope (refuseScope, O4):
// session.AssigneeIdentities, NOT the narrower config-aware set
// (sessionAssignmentIdentifiersForConfigInfo). That set honors a session's
// current stable alias ("nux") but drops every prior alias in alias_history;
// an agent that claimed work under one holds it under an identifier the narrow
// set cannot see, so a narrow probe would report "no assigned work" for a busy
// agent and authorize killing it.
//
// Neither gate honors a transient pool SLOT alias
// ("gascity/gc.run-operator-1"): it is a rebinding chair rather than an owner,
// and a rebind would let a fresh session shield or inherit a dead session's
// claim (#4981/#5241, pinned by
// TestAssignmentGuardsIgnoreTransientPoolSlotAliases). The drain-ack CLOSE
// gate does NOT adopt the wide set either. The two gates can differ
// because their errors are not symmetric: over-refusing a KILL leaves a row
// wedged exactly as it is today, while over-honoring ownership at the CLOSE
// keeps dead rows open forever. Erring wide belongs in front of the kill only.

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/pidutil"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/telemetry"

	"github.com/gastownhall/gascity/internal/api"
)

// drainAckDetectSubreapers resolves the subreaper that adopts this
// controller's orphans besides init — the one the kernel is observed to
// reparent them to (pidutil.DetectSubreapers) — or the empty set on a
// plain-init host. It is a package var so tests can model a subreaper
// topology without a real one.
//
// It must be read on the RECONCILE goroutine and the value threaded down, never
// re-read from the detached termination goroutine: that goroutine outlives its
// tick, so reading a mutable package global from it races a test swapping it
// (the same hazard the confirm-dead bounds and the poke seam already bind at
// queue time). Detection orphans a probe process (cached per ancestry), so
// once per escalation is the right cost, not once per scan hit.
var drainAckDetectSubreapers = pidutil.DetectSubreapers

// drainAckEscalationLabel prefixes this pass's journal lines so a terminal kill
// is greppable next to the reminder lines that preceded it.
const drainAckEscalationLabel = "drain-escalation"

// drainAckEscalationHeldWork is the outcome of an escalation that was due and
// applied no force because the seat still owns assigned work: the stop is
// outstanding and this pass will not end it. It rides the event beside the
// kill path's outcomes (recordDrainAckEscalation), so a wedged row is counted
// whether or not this pass may force it.
const drainAckEscalationHeldWork = "holds_assigned_work"

// Pacing and bounds.
const (
	// drainAckEscalationGrace is how long an AGENT-ACKNOWLEDGED seat is left to
	// exit on its own before the escalation applies force. It is measured from
	// drain_at, which DrainAckStopPendingPatch rewrites at the moment the row
	// enters stop-pending, so it times the wedge and not the original drain.
	//
	// The agent-acked class needs its own bound because the reminder budget can
	// never be spent on it: reminders are refused outright once the pane reports
	// an agent-authored ack (drainReminderAckPin), and correctly so — there is
	// nothing to remind an agent of when it has already acknowledged. That
	// acknowledgement is also what makes this the LESS ambiguous class: the agent
	// said it was finished, so what remains is a runtime that will not exit.
	drainAckEscalationGrace = 30 * time.Minute
	// drainAckEscalationRetryInterval paces repeat attempts. Without it the
	// escalation is re-paid on every tick for every wedged row forever.
	drainAckEscalationRetryInterval = 15 * time.Minute
	// drainAckEscalationQuietGrace is how quiet the pane must have been before
	// force is applied. Deliberately longer than drainReminderGrace: that one
	// gates an informational nudge, this one gates SIGKILL of a process group.
	drainAckEscalationQuietGrace = 10 * time.Minute
)

// Session-bead metadata keys recording escalation attempts. Persisted for the
// same reason the reminder markers are: a controller restart must RESUME the
// pacing, never replay it.
const (
	drainAckEscalationAtKey = "drain_escalation_at"
	// drainAckEscalationDrainKey scopes the attempt record to ONE drain of one
	// incarnation, mirroring drainReminderDrainKey. A canceled drain's marker
	// must not pace (or authorize) the next drain of the same seat.
	drainAckEscalationDrainKey = "drain_escalation_drain"
	drainAckEscalationCountKey = "drain_escalation_count"
)

// drainAckAssigneeIdentities is the WIDE identity set every drain-ack
// destructive decision probes: every identifier under which a work bead could be
// assigned to this session (session.AssigneeIdentities — bead ID, session_name,
// configured_named_identity, current alias, and every prior alias in
// alias_history), unioned with the configured-named-session fallback the other
// reconciler gates resolve from config.
//
// Deliberately wider than sessionAssignmentIdentifiersForConfigInfo, which
// honors only the current stable alias and therefore cannot see work claimed
// under a prior alias. Being a superset it can only ever find MORE work, so it
// can only refuse more kills and more closes — never authorize either.
// refuseScope drops a transient slot seat's aliases from it (O4).
func drainAckAssigneeIdentities(info sessionpkg.Info, cfg *config.City) []string {
	configured := sessionAssignmentIdentifiersForConfigInfo(info, cfg)
	wide := sessionpkg.AssigneeIdentities(info)
	all := make([]string, 0, len(configured)+len(wide))
	all = append(all, configured...)
	all = append(all, wide...)
	return compactSessionAssignmentIdentifiers(all)
}

// sessionHasOpenAssignedWorkForEscalation is the escalation's assigned-work
// gate. It reuses the drain-ack close-gate per-store query (which excludes the
// session's own mol-do-work "drain" step — a session that has already signaled
// completion is not still working) but feeds it the WIDE identity set.
//
// The close gate stays narrow for the transient-slot-alias reason documented on
// sessionHasOpenAssignedWorkForReachableStoreForCloseGate. This gate does not,
// because the two errors are not symmetric: over-refusing here leaves a row
// wedged exactly as it is today, while under-refusing ends a live agent's turn.
// Erring toward "this session still holds work" is the only safe direction in
// front of a kill.
//
// One more exclusion is this gate's own: a claim the seat's own drain-ack gave
// up, which stays assigned to it only until its runtime stops
// (gc.release_on_stop names the seat; holdDrainAckClaimsForStop). The seat
// said it holds nothing and that the claim never started, so the claim is
// not work in flight, and it is exactly what the stop this pass forces would
// free. Counting it would refuse every agent-acked seat that acked while
// holding a claim: the rows this pass exists for, which it reached before the
// ack held its claims, because the ack then released them on the spot. A
// held claim the seat's started records name since the ack is its work again
// and refuses like any other (releaseSeat.gaveUp: the rule the release at the
// stop applies, and the one the execution backstop reads for the same seat).
func sessionHasOpenAssignedWorkForEscalation(sw *SeatWork, info sessionpkg.Info) (bool, error) {
	seat := releaseSeatOfInfo(info)
	return sw.has(seatWorkQuery{
		scope:    refuseScope(info, sw.Legs().cfg),
		statuses: seatWorkStatuses,
		keep:     notOwnDrainStep,
		only:     func(b beads.Bead) bool { return !seat.gaveUp(b) },
	})
}

// drainAckEscalationDue reports whether a wedged row has exceeded its bound, and
// names which arm authorized it (for the journal and the event payload).
//
// Two arms, because the two populations are paced by different evidence:
//
//   - AGENT-acked: the pane carries an agent-authored acknowledgement, so the
//     reminder budget is structurally unspendable. Bounded by time since the
//     stop-pending transition.
//   - Everything else: bounded by the reminder budget and its answer window,
//     which is what drainRemindersSpent reports.
func drainAckEscalationDue(sp runtime.Provider, bead beads.Bead, name string, now time.Time) (string, bool) {
	if drainReminderIdentity(bead) == "" {
		return "", false // no drain to scope an escalation to
	}
	source, err := sp.GetMeta(name, reconcilerDrainAckSourceKey)
	if err != nil {
		// Fail closed: an unreadable pane is not evidence of anything, and this
		// gate stands in front of a kill.
		return "", false
	}
	if strings.TrimSpace(source) == drainAckSourceAgentValue {
		drainAt := parseRFC3339OrZero(bead.Metadata["drain_at"])
		if drainAt.IsZero() || now.Sub(drainAt) < drainAckEscalationGrace {
			return "", false
		}
		return "agent_acked_runtime_survived", true
	}
	if drainRemindersSpent(bead, now) {
		return "reminders_unanswered", true
	}
	return "", false
}

// drainAckEscalationPaced reports whether an attempt was already made recently
// for THIS drain. The record is written before the attempt, so a crash costs one
// interval rather than replaying an unbounded stream of kills.
func drainAckEscalationPaced(bead beads.Bead, now time.Time) bool {
	if strings.TrimSpace(bead.Metadata[drainAckEscalationDrainKey]) != drainReminderIdentity(bead) {
		return false // markers belong to a different drain
	}
	last := parseRFC3339OrZero(bead.Metadata[drainAckEscalationAtKey])
	if last.IsZero() {
		return false
	}
	return now.Sub(last) < drainAckEscalationRetryInterval
}

// recordDrainAckEscalationAttempt persists the attempt marker ahead of the kill
// and returns the new attempt count and whether the write LANDED.
//
// The caller must refuse to escalate when it did not. The pacing that makes this
// kill path defensible lives entirely in that metadata: drainAckEscalationPaced
// reads it back out of the bead, so a discarded write turns the 15-minute pace
// into a fresh SIGTERM/SIGKILL wave plus a counted event on every tick, forever,
// each one reporting "attempt 1" because the count is re-derived from metadata
// that never landed. A store that goes read-only while still serving reads
// (sqlite query_only) is a documented failure mode on this fleet and is not
// otherwise fatal to the tick, so this is reachable without anything else
// breaking. No durable pacing, no escalation.
func recordDrainAckEscalationAttempt(store beads.Store, bead beads.Bead, now time.Time) (int, bool) {
	drainID := drainReminderIdentity(bead)
	count := 0
	if strings.TrimSpace(bead.Metadata[drainAckEscalationDrainKey]) == drainID {
		count = atoiOr0(bead.Metadata[drainAckEscalationCountKey])
	}
	count++
	if err := store.SetMetadataBatch(bead.ID, map[string]string{
		drainAckEscalationAtKey:    now.UTC().Format(time.RFC3339),
		drainAckEscalationDrainKey: drainID,
		drainAckEscalationCountKey: strconv.Itoa(count),
	}); err != nil {
		return 0, false
	}
	return count, true
}

// drainAckEscalationQuietHold refuses a kill under the same conditions the
// reminder pass refuses to send a MESSAGE: someone is attached, the pane has
// been active recently, or the activity signal cannot be read at all.
//
// Without this the pass will SIGKILL a pane it would not even nudge. Two shapes
// make that concrete. An operator attaches to a wedged seat to investigate why
// it will not exit — the documented response to this incident — and is killed out
// from under the cursor. And "no assigned work" is not "not working": a worker
// that follows the session-completion protocol acks the drain AFTER closing its
// last bead, then runs quality gates and pushes, so it holds zero beads while
// genuinely busy; if that wrap-up outruns the grace, the kill lands mid-push and
// leaves a lock file and a half-written handoff with no bead evidence anything
// was in flight.
//
// Unreadable activity HOLDS, matching drainReminderQuietHold's #312 rule that
// "we cannot tell" is never "idle" — the more so here, where the action is
// destructive rather than informational. An attachment probe that cannot tell
// holds for the same reason.
func drainAckEscalationQuietHold(sp runtime.Provider, name string, now time.Time) (string, bool) {
	if attached, err := attachmentHolds(sp, name); err != nil {
		return "attach_unknown", true
	} else if attached {
		return "attached", true
	}
	activity, err := sp.GetLastActivity(name)
	if err != nil || activity.IsZero() {
		return "activity_unreadable", true
	}
	if now.Sub(activity) < drainAckEscalationQuietGrace {
		return "recently_active", true
	}
	return "", false
}

// escalateWedgedDrainAckStopPending decides whether a stop-pending row whose
// runtime is still alive has earned a terminal escalation, records it, and
// queues the forceful termination OFF the reconcile tick.
//
// A true return means THIS TICK'S STOP IS OWNED by the escalation goroutine:
// the caller must not also queue the ordinary stop, because the escalation
// re-issues that stop itself as its first step. The return value is control
// flow, not a report. A false return means nothing was started, so the row
// still needs the caller's ordinary stop or it gets no stop at all this tick.
// Neither answer closes the bead: the close belongs to the finalizer's own
// fresh-observation arm on a later tick.
//
// Every gate fails CLOSED, and they are ordered cheapest-first: one store read
// and a few single-session provider probes stand in front of the cross-store
// assigned-work fan-out, which is the only expensive probe and therefore last.
// That order is load-bearing, not cosmetic. A row can be held indefinitely — an
// operator attached to investigate is the documented incident response, and an
// unreadable activity signal holds by design — and a row those holds refuse is
// never paced, because pacing is only written once a row is about to be forced
// or reported. Refusing it before the fan-out is what keeps that permanent hold
// from re-paying the expensive probe on every reconcile tick forever.
//
// The assigned-work gate is the one refusal that is reported: a row that is
// due, quiet and unattended, and still owns work, gets no force and one event
// an interval (drainAckEscalationHeldWork). Its pacing is the escalation's
// own, so the gates in front of it answer the ticks in between.
//
// That shared pace has a price, taken on purpose. A seat whose last work goes
// away just after a report is not forced on the next tick: the force waits
// until the report's interval has passed, up to
// drainAckEscalationRetryInterval, with the ordinary stop still re-issued on
// every tick in between. A marker of the report's own would end that wait
// and bring back what the shared one removes: the cross-store probe on every
// tick for as long as a row that holds work stays wedged, which on a runtime
// whose stop cannot land is for good.
func escalateWedgedDrainAckStopPending(
	cityPath string,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	sw *SeatWork,
	info sessionpkg.Info,
	name string,
	processNames []string,
	tracker *asyncStartTracker,
	clk clock.Clock,
	rec events.Recorder,
	dt *drainTracker,
	stderr io.Writer,
) bool {
	if sp == nil || store == nil || clk == nil {
		return false
	}
	if stderr == nil {
		stderr = io.Discard
	}
	name = strings.TrimSpace(name)
	if name == "" || strings.TrimSpace(info.ID) == "" {
		return false
	}
	// Scoped to pool seats: closing a non-pool row releases no pool name, so it
	// buys nothing and is not this pass's business.
	if !isPoolManagedSessionInfo(info) {
		return false
	}

	bead, err := store.Get(info.ID)
	if err != nil {
		return false
	}
	now := clk.Now()

	// Gate 1 — the bound, per population. Cheap: one already-read bead plus one
	// provider GetMeta.
	reason, due := drainAckEscalationDue(sp, bead, name, now)
	if !due {
		return false
	}

	// Gate 2 — pacing. The overwhelmingly common answer for a row that will never
	// die is "we already tried recently", and it must cost nothing further.
	if drainAckEscalationPaced(bead, now) {
		return false
	}

	// Gate 3 — the token fence (mirrors verifiedStop and the async stop path).
	// Cheap, and ahead of the work fan-out on purpose. A DEFINITE mismatch
	// refuses, and so does a token that cannot be read. An empty expected
	// token, or a live token confirmed unset, falls through, matching the
	// conservative posture of the sibling fences.
	if expected := strings.TrimSpace(info.InstanceToken); expected != "" {
		switch verdict, err := readRuntimeInstanceToken(sp, name, expected); verdict {
		case runtimeTokenMismatch:
			fmt.Fprintf(stderr, "%s: %s skipped: instance token mismatch (session was replaced)\n", drainAckEscalationLabel, name) //nolint:errcheck
			return false
		case runtimeTokenUnverifiable:
			logStandingCondition(dt, stderr, info.ID, "token_unverifiable.escalation", fmt.Sprintf(
				"%s: %s skipped: instance token unverifiable (token_unverifiable): %v", drainAckEscalationLabel, name, err), clk.Now())
			return false
		}
	}

	// Gate 4 — the quiet hold. Two cheap single-session provider reads, and they
	// run ahead of the fan-out below because a hold can last indefinitely: an
	// attached operator or an unreadable activity signal refuses this row on
	// every tick for as long as it persists, and a refused row is never paced.
	// Paying the cross-store probe first would re-pay it forever for exactly the
	// rows that will never pass.
	if hold, held := drainAckEscalationQuietHold(sp, name, now); held {
		fmt.Fprintf(stderr, "%s: %s held (%s); not escalating\n", drainAckEscalationLabel, name, hold) //nolint:errcheck
		return false
	}

	// Gate 5 — never terminate an agent that still owns work (7g §3.5). The only
	// expensive probe, so it runs last, and it fails closed on an unreadable
	// store: a smaller answer presented as authoritative reads as "holds
	// nothing", which is exactly the error that authorizes a wrongful kill.
	hasAssignedWork, err := sessionHasOpenAssignedWorkForEscalation(sw, info)
	if err != nil {
		fmt.Fprintf(stderr, "%s: checking assigned work for %s: %v; not escalating\n", drainAckEscalationLabel, name, err) //nolint:errcheck
		return false
	}
	if hasAssignedWork {
		// No force over work the seat still owns. The stop is past its bound
		// all the same, and before this report a row refused here was silent
		// for as long as it lasted: the journal line below each tick, no event,
		// nobody told. On a runtime whose stop cannot land that is for good.
		// So the refusal is reported as an outcome like any other, at the
		// escalation's own pace, which also keeps the cross-store probe above
		// to one read an interval for a row that holds work (and makes a force
		// wait out that interval too: the function comment says why). The
		// caller still queues the ordinary stop: nothing was started here.
		attempt, paced := recordDrainAckEscalationAttempt(store, bead, now)
		if !paced {
			fmt.Fprintf(stderr, "%s: %s still holds assigned work; not escalating (and the report could not be paced, so none was raised)\n", drainAckEscalationLabel, name) //nolint:errcheck
			return false
		}
		fmt.Fprintf(stderr, "%s: %s still holds assigned work; not escalating (reported, attempt %d, %s)\n", drainAckEscalationLabel, name, attempt, reason) //nolint:errcheck
		recordDrainAckEscalation(cfg, info, name, reason, drainAckEscalationHeldWork, attempt, rec)
		return false
	}

	// Claim the termination slot BEFORE the pacing write. The claim can lose to
	// a termination still in flight from an earlier tick, and that outcome
	// starts nothing at all — so pacing it would spend a full retry interval,
	// and a drain_escalation_count, on an attempt that never ran. Claiming first
	// keeps the marker exactly as durable as it was (nothing is forced before it
	// lands) while binding it to an attempt that will actually run.
	//
	// The "escalate:" prefix is a distinct key space from queueDrainAckAsyncStop
	// so an in-flight ordinary stop does not dedup the escalation away (and vice
	// versa).
	done, queued := tracker.startDrainAckStop("escalate:" + drainAckAsyncStopKey(info.ID, name))
	if !queued {
		fmt.Fprintf(stderr, "%s: %s: a termination is already in flight; leaving this tick to the ordinary stop\n", drainAckEscalationLabel, name) //nolint:errcheck
		return false
	}

	// Pacing is written BEFORE any force is applied, and a write that does not
	// land refuses the escalation outright. Releasing the claim on that path
	// matters: an unpaced refusal must not leave the key held against the next
	// tick's ordinary stop.
	attempt, paced := recordDrainAckEscalationAttempt(store, bead, now)
	if !paced {
		done()
		fmt.Fprintf(stderr, "%s: %s: could not persist the escalation attempt; refusing to escalate unpaced\n", drainAckEscalationLabel, name) //nolint:errcheck
		return false
	}
	fmt.Fprintf(stderr, //nolint:errcheck
		"%s: escalating %s (attempt %d, %s)\n",
		drainAckEscalationLabel, name, attempt, reason)

	// The event is emitted from the goroutine, at the point an outcome is known
	// — see recordDrainAckEscalation.
	subreapers, err := drainAckDetectSubreapers()
	if err != nil {
		fmt.Fprintf(stderr, "%s: %s: counting only init as an orphan adopter: %v\n", drainAckEscalationLabel, name, err) //nolint:errcheck
	}
	queueDrainAckForcedTermination(cityPath, store, sp, cfg, info, name, reason, attempt, now, processNames, subreapers, done, rec, stderr)
	return true
}

// queueDrainAckForcedTermination runs the forceful termination on a DETACHED
// goroutine. It must never run on the reconcile tick: the ordinary stop's
// confirm-dead loop alone is bounded at drainAckStopConfirmDeadTimeout, and the
// process-table walk adds its own 5s/3s windows, so N wedged rows would stall
// every controller tick by N times that — starving the pool respawn, order
// dispatch and health patrol that the wedge is already starving. The pre-existing
// handler for these same rows is detached for exactly this reason.
//
// done is the caller's already-claimed termination slot (see the claim in
// escalateWedgedDrainAckStopPending, which must happen before the pacing
// write); this function owns releasing it.
func queueDrainAckForcedTermination(
	cityPath string,
	store beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	info sessionpkg.Info,
	name, reason string,
	attempt int,
	now time.Time,
	processNames []string,
	subreapers pidutil.Subreapers,
	done func(),
	rec events.Recorder,
	stderr io.Writer,
) {
	sessionID := strings.TrimSpace(info.ID)
	expectedToken := info.InstanceToken
	// The escalation is decided on info, a row stop-pending on this tick's
	// read; every kill below acts only while the row still carries it.
	d := sessionpkg.Decide(info, sessionpkg.FactsLegacyDrainStop)
	front := sessionFrontDoor(store)
	// Bind the mutable package-global seams on the CALLER's goroutine, at queue
	// time, for the reason documented on queueDrainAckAsyncStop: this goroutine
	// outlives its reconcile invocation, so re-reading them from inside it races
	// a test swapping them and lets one test's goroutine poke another test's
	// counter. drainAckDetectSubreapers is bound the same way, by the caller.
	poke := drainAckAsyncStopPokeController
	confirmTimeout, confirmPoll := drainAckStopConfirmDeadTimeout, drainAckStopConfirmDeadPoll
	go func() {
		// An unrecovered panic in a detached goroutine takes down the whole
		// controller process, and this body is strictly larger and more fragile
		// than the ordinary stop's: a provider stop, a bounded confirm-dead loop,
		// a supervisor-wide /proc walk, and raw PID signaling. Mirrors
		// queueDrainAckAsyncStop, including the ordering — done() stays in the
		// same deferred closure, AFTER the recover, so the termination slot is
		// released on the panic path too.
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(stderr, "%s: forced termination for %s panicked: %v\n%s", drainAckEscalationLabel, name, r, debug.Stack()) //nolint:errcheck
			}
			done()
		}()
		// The whole escalation, its process-table kill included, runs under one
		// runtime lease, released before the poke. A busy lease means another
		// holder is starting or stopping this runtime: escalate nothing, and let
		// a later tick decide again.
		by, release, err := controllerStopLease(store, cityPath, name, sessionID, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %s deferred: %v\n", drainAckEscalationLabel, name, err) //nolint:errcheck
			return
		}
		defer release()
		// Decide again under the lease, on a fresh read, before any kill (the
		// process-table kill included): see queueDrainAckAsyncStop.
		ctx := sessionpkg.WithKillDecided(context.Background(), d)
		if holds, _ := front.Holds(d); !holds {
			fmt.Fprintf(stderr, "%s: %s skipped: the row moved since the escalation was decided\n", drainAckEscalationLabel, name) //nolint:errcheck
			return
		}
		// Try the ordinary provider stop once more first: it is the cheap path and
		// it is what a merely-slow pane needs.
		if err := controllerKillRowCtx(ctx, by, cityPath, store, sp, cfg, sessionID); err != nil && !runtime.IsSessionGone(err) {
			fmt.Fprintf(stderr, "%s: stopping %s: %v\n", drainAckEscalationLabel, name, err) //nolint:errcheck
		}
		if confirmDrainAckRuntimeDead(ctx, by, cityPath, store, sp, cfg, sessionID, name, expectedToken, processNames, stderr, confirmTimeout, confirmPoll) {
			release()
			recordDrainAckEscalation(cfg, info, name, reason, "stopped_without_force", attempt, rec)
			// The caller suppresses its ordinary stop on a true return, so this
			// goroutine also owns that stop's poke: the runtime is gone but the
			// pool session bead stays open (holding the slot NAME) until a later
			// finalize tick closes it. Without the poke that close waits up to a
			// full patrol interval — reintroducing exactly the latency ga-ryhnhd
			// removed, on the rows this pass exists to rescue. Best-effort and
			// deliberately unlogged, for the stderr-race reason documented on
			// queueDrainAckAsyncStop's poke.
			_ = poke(cityPath, reconcilekey.SessionRef(sessionID, name))
			return
		}
		// The pane outlived the ordinary stop. This is the population the whole
		// pass exists for, so apply the force the ordinary path does not have.
		if holds, _ := front.Holds(d); !holds {
			fmt.Fprintf(stderr, "%s: %s skipped its process kill: the row moved since the escalation was decided\n", drainAckEscalationLabel, name) //nolint:errcheck
			return
		}
		outcome := terminateDrainAckRuntimeByProcessTable(cityPath, sp, sessionID, name, expectedToken, subreapers, now, stderr)
		release()
		recordDrainAckEscalation(cfg, info, name, reason, outcome, attempt, rec)
		_ = poke(cityPath, reconcilekey.SessionRef(sessionID, name))
	}()
}

// terminateDrainAckRuntimeByProcessTable is the escalation's actual added force:
// find this session's live agent roots by their GC_SESSION_ID environment
// variable and terminate them by PID. Unlike the provider stop, discovery does
// not depend on tmux topology, so a process that has reparented or left its
// process group is still found, and termination reports an error when death is
// not confirmed instead of returning success unconditionally.
//
// The existing ProcessTableScanner callers refuse to touch IsTracked runtimes,
// which is every live session; this route replaces that guard with the caller's
// gates plus two fences applied here: the runtime must still carry the instance
// token we parked, and the process must be positively attributed to THIS city.
// The /proc scan is supervisor-wide, so without the city fence this would
// SIGKILL a sibling city's healthy session.
func terminateDrainAckRuntimeByProcessTable(
	cityPath string,
	sp runtime.Provider,
	sessionID, name, expectedToken string,
	subreapers pidutil.Subreapers,
	now time.Time,
	stderr io.Writer,
) string {
	scanner, ok := runtime.AsProcessTableScanner(sp)
	if !ok {
		fmt.Fprintf(stderr, "%s: %s survived its stop and the provider cannot scan the process table; slot stays occupied\n", //nolint:errcheck
			drainAckEscalationLabel, name)
		return "no_process_table"
	}
	// Re-check the fence immediately before the destructive act: the ordinary
	// stop and its confirm loop have just spent seconds, and a replacement may
	// have taken the name in the meantime.
	if expected := strings.TrimSpace(expectedToken); expected != "" {
		switch verdict, err := readRuntimeInstanceToken(sp, name, expected); verdict {
		case runtimeTokenMismatch:
			fmt.Fprintf(stderr, "%s: %s force-terminate skipped: instance token mismatch (session was replaced)\n", drainAckEscalationLabel, name) //nolint:errcheck
			return "token_mismatch"
		case runtimeTokenUnverifiable:
			fmt.Fprintf(stderr, "%s: %s force-terminate skipped: instance token unverifiable: %v\n", drainAckEscalationLabel, name, err) //nolint:errcheck
			return "token_unverifiable"
		}
	}
	// Re-check the quiet hold too, for the same reason and against the same
	// window: the hold was last evaluated on the reconcile tick, an ordinary
	// stop plus a confirm-dead loop ago. An operator who attaches to investigate
	// inside that window is the documented incident response, and the hold
	// exists precisely so they are not killed out from under the cursor. now is
	// the tick's time rather than a fresh read, which only ever makes this MORE
	// conservative: activity recorded during the window is compared against an
	// older now, so it reads as even more recent. held_late is a distinct
	// outcome so the event stream still explains the non-kill.
	if hold, held := drainAckEscalationQuietHold(sp, name, now); held {
		fmt.Fprintf(stderr, "%s: %s force-terminate skipped: held (%s) after the ordinary stop\n", drainAckEscalationLabel, name, hold) //nolint:errcheck
		return "held_late"
	}
	found, err := scanner.FindRuntimesBySessionID(sessionID)
	if err != nil {
		fmt.Fprintf(stderr, "%s: scanning process table for %s: %v\n", drainAckEscalationLabel, name, err) //nolint:errcheck
	}
	targets, skipped := drainAckForceTerminationTargets(found, sessionID, cityPath, name, subreapers, stderr)
	if len(targets) == 0 {
		fmt.Fprintf(stderr, //nolint:errcheck
			"%s: %s survived its stop but no process was attributable to this seat (%d scan hit(s) refused); slot stays occupied\n",
			drainAckEscalationLabel, name, skipped)
		return "nothing_attributable"
	}
	killed := 0
	for _, live := range targets {
		if err := scanner.TerminateRuntime(live); err != nil {
			fmt.Fprintf(stderr, "%s: force-terminating pid=%d session=%s: %v\n", drainAckEscalationLabel, live.PID, sessionID, err) //nolint:errcheck
			continue
		}
		killed++
		fmt.Fprintf(stderr, "%s: force-terminated pid=%d session=%s (survived the provider stop)\n", drainAckEscalationLabel, live.PID, sessionID) //nolint:errcheck
	}
	if killed == 0 {
		return "termination_failed"
	}
	return "force_terminated"
}

// drainAckForceTerminationTargets selects, from the scan hits for a session, the
// processes that are actually THAT SEAT'S RUNTIME — and reports how many hits it
// refused.
//
// This is the load-bearing fence, and it exists because matching on
// GC_SESSION_ID + GC_CITY_PATH proves ENV INHERITANCE, not runtime ownership.
// Both are ordinary environment variables inherited by every child of the
// agent's shell, and proctable promotes any such process to an "agent root" as
// soon as its parent is gone (ppid <= 1), excluding only tmux. So the naive
// match sweeps in every long-lived process an agent ever backgrounded:
//
//   - the managed-Dolt SCOPE WATCHDOG, which is re-exec'd with Setpgid and the
//     agent's environment verbatim; its SIGTERM handler kills the city's SHARED
//     dolt sql-server, i.e. the beads store for the controller and every other
//     agent in that city;
//   - a detached supervisor from `gc start` / `gc supervisor start`, likewise
//     Setpgid and env-inheriting, whose process group spans every city on the box.
//
// And TerminateRuntime signals the process GROUP (kill(-pid, ...)), so hitting
// one of those does not cost one process, it costs the group.
//
// The removed IsTracked guard was doing this job by accident: the tmux scanner
// keys tracked-ness by SESSION ID, so it marks every root carrying a live
// session's ID as tracked, and the pre-existing callers skip all of them. The
// five session-level fences re-authorize the SESSION; only this one re-supplies
// the PER-PROCESS attribution.
//
// The discriminator is PARENTAGE. A pane the provider still owns has the
// provider's server as its parent; a backgrounded daemon leads its own group
// and, once its spawner exits, is adopted by a subreaper.
//
// It is stated POSITIVELY — the parent must be provider infrastructure — rather
// than as "the parent is not a subreaper", because the negative form cannot be
// made to fail closed. Recognizing a reparent destination means knowing which
// pid is the child subreaper, and that is NOT always pid 1: under a
// user@UID.service, `systemd --user` sets PR_SET_CHILD_SUBREAPER, so orphans
// reparent to the USER MANAGER and carry a large LIVE ppid. The subreaper can
// only be DETECTED, by orphaning a probe and seeing where it goes — and the
// probe available here is the CONTROLLER's, used as a proxy for the target's. When the two
// diverge (a controller restarted from an ssh shell or a system unit while the
// tmux server descends from the user manager) detection returns nothing, every
// `ppid <= 1` style test reads the orphaned watchdog as a live owned child, and
// its process group — whose SIGTERM handler stops the city's shared dolt
// sql-server — becomes a kill target. runtime.LiveRuntime.ParentIsProviderInfrastructure
// has no such dependency: the scan sets it only where it positively read the
// parent's command name and matched tmux infrastructure, so an unreadable
// parent, an unreported ppid, and an unrecognized parent all REFUSE. Read that
// for exactly what it is — a command-name match, which accepts any tmux process
// on this host, not a socket-scoped test against this provider's own server.
// It is still the discrimination this fence needs, because the orphan
// topologies above reparent to pid 1 or to the user manager, and neither of
// those names tmux.
//
// pidutil.IsReparentedOrphan is kept alongside it, both because it names the two
// known orphan topologies precisely in the journal and because a fence this
// consequential should not rest on a single predicate. Process-NAME matching is
// deliberately not used as a test: the agent process is frequently a DESCENDANT
// of the runtime root rather than the root itself (a pane's foreground can be a
// wrapper), so requiring the root's name to match the agent's process hints
// would refuse the legitimate target.
//
// For an exec pack whose boxes share the host, the outcome turns on where its
// agent runs. A pack whose agent runs in its box's tmux session main
// (proc.exec without carrier.ops) is scanned as the tmux runtime is: its
// agent is a pane of that session-carrying tmux server, tracked under the
// seat's name while the pack lists the box, and this rule targets it as it
// targets the tmux runtime's pane. For any other pack the rule selects
// nothing, by construction. Its agent runs outside tmux, so a tmux server in
// its box that carries the session's GC_SESSION_ID is one an agent or a user
// founded there, and the shared scan would read each of its panes as a
// tracked, tmux-parented root of the seat, the exact shape this fence
// accepts. The exec scanner leaves out every process such a tmux hosts
// (proctable.ScanBySessionIDOutsideTmux), and an auto composite over the
// pack reports only what that scan reports, so no in-box pane reaches the
// rule; the seat's own box program, under the pack's holder or init, is never
// tmux-parented either. Such a wedged seat's escalation therefore reports
// "nothing_attributable" and its slot stays occupied, the outcome below.
//
// The cost of the positive form is that a provider whose runtimes are not
// children of infrastructure the scan recognizes gets no force at all — its rows
// stay exactly as wedged as they are today. That is the right direction for this
// file's whole error budget: over-refusing a kill costs a wedged row, while
// under-refusing one costs a shared dolt server.
func drainAckForceTerminationTargets(
	found []runtime.LiveRuntime,
	sessionID, cityPath, name string,
	subreapers pidutil.Subreapers,
	stderr io.Writer,
) ([]runtime.LiveRuntime, int) {
	normalizedCity := normalizePathForCompare(strings.TrimSpace(cityPath))
	self := os.Getpid()
	var targets []runtime.LiveRuntime
	skipped := 0
	for _, live := range found {
		switch {
		case strings.TrimSpace(live.SessionID) != strings.TrimSpace(sessionID):
			skipped++
			fmt.Fprintf(stderr, "%s: %s skipping pid=%d: session id %q is not this seat\n", //nolint:errcheck
				drainAckEscalationLabel, name, live.PID, strings.TrimSpace(live.SessionID))
		case normalizedCity == "" || normalizePathForCompare(strings.TrimSpace(live.City)) != normalizedCity:
			// The /proc scan is supervisor-wide. When our own city path is unknown
			// we cannot attribute safely, so we refuse rather than guess.
			skipped++
			fmt.Fprintf(stderr, "%s: %s skipping pid=%d: city %q is not this city\n", //nolint:errcheck
				drainAckEscalationLabel, name, live.PID, strings.TrimSpace(live.City))
		case live.PID <= 0 || live.PID == self:
			// proctable merges the caller's own environment into its scan record
			// for pid == os.Getpid(), so a controller that was itself daemonized
			// from an agent pane is otherwise a legal target of its own escalation.
			skipped++
			fmt.Fprintf(stderr, "%s: %s skipping pid=%d: that is this process\n", //nolint:errcheck
				drainAckEscalationLabel, name, live.PID)
		case !live.IsTracked || strings.TrimSpace(live.ProviderName) != strings.TrimSpace(name):
			// Positive binding to the runtime this pool name actually names. Not
			// sufficient on its own — the tmux scanner keys tracked-ness by SESSION
			// ID, so it stamps this same ProviderName onto every root carrying the
			// id, the watchdog included — which is exactly why the reparenting test
			// below exists. It is still required: a hit the provider does not bind
			// at all is not a runtime we own.
			skipped++
			fmt.Fprintf(stderr, "%s: %s skipping pid=%d: not bound to this runtime name (provider=%q tracked=%v)\n", //nolint:errcheck
				drainAckEscalationLabel, name, live.PID, strings.TrimSpace(live.ProviderName), live.IsTracked)
		case pidutil.IsReparentedOrphan(live.PPID, subreapers):
			skipped++
			fmt.Fprintf(stderr, //nolint:errcheck
				"%s: %s skipping pid=%d (%s): reparented to a subreaper (ppid=%d), so it only INHERITED this "+
					"session's environment — it is not the seat's runtime, and killing it would signal its whole "+
					"process group\n",
				drainAckEscalationLabel, name, live.PID, live.Name, live.PPID)
		case !live.ParentIsProviderInfrastructure:
			// The positive half, and the one that does not depend on detecting
			// the subreaper: an orphan adopted by an UNDETECTED user manager
			// clears the arm above (its ppid is a large live pid that matches no
			// known subreaper) and is refused here instead.
			skipped++
			fmt.Fprintf(stderr, //nolint:errcheck
				"%s: %s skipping pid=%d (%s): its parent (ppid=%d) is not this provider's infrastructure, so the "+
					"scan could not attribute it to the seat's runtime — it may only have INHERITED this session's "+
					"environment, and killing it would signal its whole process group\n",
				drainAckEscalationLabel, name, live.PID, live.Name, live.PPID)
		default:
			targets = append(targets, live)
		}
	}
	return targets, skipped
}

// recordDrainAckEscalation emits the counted typed event for a terminal
// escalation. This pass applies force to a session nobody asked it to kill, so
// it must never be silent: a rising rate of these is the signal that agents are
// not exiting on drain-ack, and a silent backstop would mask exactly the
// drain-ack tail it exists to survive.
// It is recorded at the point an OUTCOME is known, never when an escalation is
// merely decided: from the termination goroutine for a row the pass forces,
// and on the tick for a row it refuses to force over assigned work, whose
// refusal is its outcome (drainAckEscalationHeldWork). A counter that
// increments on decisions cannot answer the question this event exists for: an
// escalation that found nothing attributable to kill is indistinguishable from
// one that freed the slot, and "nothing was reachable to kill" is precisely the
// state the fleet needs to see. outcome therefore rides in both the payload
// reason and the message.
func recordDrainAckEscalation(cfg *config.City, info sessionpkg.Info, name, reason, outcome string, attempt int, rec events.Recorder) {
	template := normalizedSessionTemplateInfo(info, cfg)
	if template == "" {
		template = info.Template
	}
	telemetry.RecordDrainTransition(context.Background(), name, reason+"/"+outcome, "escalate")
	if rec == nil {
		return
	}
	rec.Record(events.Event{
		Type:      events.SessionDrainStopEscalated,
		Actor:     "gc",
		Subject:   template,
		Message:   fmt.Sprintf("drain-ack stop-pending escalation (%s), attempt %d: %s", reason, attempt, outcome),
		SessionID: info.ID,
		Payload:   api.SessionLifecyclePayloadJSON(info.ID, template, reason+"/"+outcome),
	})
}
