// Package events provides tier-0 observability for Gas City.
//
// Events are infrastructure records of what happened (agent lifecycle,
// bead operations, controller state). The recorder writes JSON lines to
// .gc/events.jsonl; the reader scans them back. Recording is best-effort:
// errors are logged to stderr but never returned to callers.
//
// Agent observation data (messages, tool calls, thinking) is read directly
// from provider session logs via the sessionlog package, not the event bus.
package events

import (
	"context"
	"encoding/json"
	"time"
)

// Event type constants. Only types we actually emit today.
const (
	SessionWoke             = "session.woke"
	SessionStopped          = "session.stopped"
	SessionCrashed          = "session.crashed"
	BeadCreated             = "bead.created"
	BeadClosed              = "bead.closed"
	BeadDeleted             = "bead.deleted"
	BeadUpdated             = "bead.updated"
	BeadWorktreeReaped      = "bead.worktree.reaped"
	BeadWorktreeReapSkipped = "bead.worktree.reap_skipped"
	// BeadClaimRejected fires when a worker attempts to claim a work bead that
	// is already live-claimed by a different worker — the claim is rejected as
	// an idempotent no-op rather than fanning out a second concurrent claim.
	// Turns the otherwise-silent lost-claim race (RCA gc-typpc: one bead, four
	// concurrent polecat claims) into an observable signal. ADR-0009.
	BeadClaimRejected = "bead.claim_rejected"
	// BeadClaimReleased fires when a claim this process WON is given back
	// because it could not be delivered to a live consumer: the worker's result
	// write failed (the provider closed the tool pipe), or the CAS landed after
	// the invoking turn's claim window was already spent. Both shapes produce an
	// in_progress bead nobody will ever execute, so the claim is released
	// compare-and-swap and this event records that it happened. It is the
	// release dual of BeadClaimRejected: that one reports a claim we did not
	// get, this one a claim we could not keep.
	//
	// COMPENSATION PAIR — read this before treating step lifecycle as monotonic.
	// A bead.claim_released whose subject already has an execution.step_started
	// is the second half of a compensating pair, not a step that ran and
	// finished: the claim path emits step_started at claim time and only then
	// discovers it cannot deliver the result (or that the CAS landed past its
	// window), so the release UNDOES a step that never executed. An
	// event-sourcing consumer — the runs view especially — must treat that pair
	// as "no attempt happened" rather than leaving the step in-flight forever
	// waiting for an execution.step_completed that is never coming. The pair is
	// always same-subject and same-process, and the payload's reason names which
	// unwind ran.
	BeadClaimReleased = "bead.claim_released"
	// BeadClaimFailed fires when gc hook --claim skips a routed candidate
	// because the claim write itself failed: not a lost race (that is
	// BeadClaimRejected) but an error. The seat goes on to its other
	// candidates and, if none claims, drains claims_errored. The payload names
	// the seat (template, session, runtime epoch) and the error text. It is
	// the input of the controller's claim-loop guard
	// (cmd/gc/claim_loop_guard.go): the same bead failing the same way for
	// every seat a template spawns is a spawn loop, not a slow claim.
	BeadClaimFailed = "bead.claim_failed"
	// BeadClaimLoopHeld fires when the controller's claim-loop guard stops
	// counting a bead in a template's default routed-work demand, because the
	// template's seats failed to claim it with the same error enough times in a
	// row, and again, with the hold's new end, each time a probe seat fails to
	// claim it. A custom scale_check count is not withheld. It is an operator
	// alert: the payload names the template, the bead (Subject), the error, the
	// failure count and when the next probe seat may spawn. The bead counts as
	// demand again when it changes, when the city config changes, or for one
	// probe seat each time the hold's backoff runs out.
	BeadClaimLoopHeld = "bead.claim_loop_held"
	// AgentClaimsStalled fires when the controller's claims-stall guard
	// (cmd/gc/claim_stall_guard.go) finds an agent template's seats no longer
	// claiming the work routed to them on the provider they run: several seats
	// in a row failed to start, were escalated by the work ladder for an
	// unanswered trigger, or stayed unclaimed past the claim deadline while
	// their trigger waited. It is an operator alert (the core pack's
	// notify-on-claims-stalled order mails it); the payload says what the
	// guard did about it and until when, and it is raised again, in the same
	// episode, each time a probe seat fails.
	AgentClaimsStalled = "agent.claims_stalled"
	// AgentClaimsResumed fires when a stall the guard found ends: a seat on
	// the stalled provider claimed its work, or a config change moved the
	// template off it. Any hold on the template's demand is lifted.
	AgentClaimsResumed = "agent.claims_resumed"
	// HookClaimReclaimedStale fires when gc hook --claim (ga-7rj87d), opted in
	// via config.Agent.AutoReclaimStaleClaims, recovers a route-matched
	// candidate whose only claim blocker was another worker's stale (lease-
	// expired) assignee, and then wins the retried claim in the same hook
	// cycle. Scoped to exactly the one candidate bd reclaim --id targeted —
	// this is not a sweep. Lets mayor/watchers see the recovery happen instead
	// of only ever observing the fresh claim with no story for how the prior
	// assignee's abandoned work moved.
	HookClaimReclaimedStale = "hook.claim.reclaimed_stale"
	// ExecutionClaimWindowExpired fires when gc hook --claim reaches a claim
	// mutation after its invocation window has elapsed — the signature of a
	// claim command that outlived the agent turn that invoked it (an abandoned
	// or killed provider tool call). No claim is minted. The payload's
	// invocation_age_ms and parent_alive let the fleet distinguish honest slow
	// stores from orphaned claimers reparented to init.
	ExecutionClaimWindowExpired = "execution.claim_window_expired"
	// ExecutionWorkAssociated records an authoritative association between a
	// graph.v2 workflow run and one physical input work bead. Subject carries
	// the work bead and RunID carries the workflow root.
	ExecutionWorkAssociated = "execution.work_associated"
	// ExecutionRunAnchored records an authoritative relation between a graph.v2
	// workflow run and a source work bead. Subject carries the source bead
	// and RunID carries the workflow root; it does not replace the physical
	// launch carried by ExecutionWorkAssociated.
	ExecutionRunAnchored = "execution.run_anchored"
	// ExecutionStepDefined records one physical native execution-step
	// occurrence. Subject carries the physical step bead, RunID the workflow
	// root, and StepID/DependsOnStepIDs the semantic topology.
	ExecutionStepDefined = "execution.step_defined"
	// ExecutionStepStarted and ExecutionStepCompleted record the lifecycle of one
	// physical graph.v2 native step attempt. Subject is the physical step bead;
	// RunID, SessionID, StepID, and DependsOnStepIDs carry its durable identity.
	ExecutionStepStarted   = "execution.step_started"
	ExecutionStepCompleted = "execution.step_completed"
	// ExecutionStepStalled records that a session claimed a step and then never
	// executed it: the claim-without-execution shape the controller's execution
	// backstop gave up re-delivering a claim nudge for. Subject carries the work
	// bead, RunID the workflow root, SessionID the holder. It is a controller
	// LIVENESS fact, not a graph execution fact — nothing about the step's
	// topology is asserted, and no projector consumes it.
	ExecutionStepStalled = "execution.step_stalled"
	// The work-progress ladder's facts (PHASE1-2 §6, the v2 lane step
	// work-ladder): one seat's pacing of one piece of outstanding work.
	// Subject carries the work bead, SessionID the seat; the payload is
	// WorkLadderPayload. WorkNudged and WorkNudgeFailed are a delivered and a
	// refused nudge (a degraded provider's are marked paused);
	// WorkRecycleRequested is a recycle posted to the planner (arm A16);
	// WorkReleased is an unstarted claim given back; WorkReleaseUnfinished
	// a release that kept the claim (no lane serves its route, no single live
	// hit) or failed, retried at Cap; WorkEscalated is an alert: a started
	// claim or a continuation still unanswered, a started claim recycled, a
	// release that did not finish, or a release that raced a start (an
	// invariant alarm). They are controller liveness facts, as
	// execution.step_stalled is.
	WorkNudged            = "work.nudged"
	WorkNudgeFailed       = "work.nudge_failed"
	WorkRecycleRequested  = "work.recycle_requested"
	WorkReleased          = "work.released"
	WorkReleaseUnfinished = "work.release_unfinished"
	WorkEscalated         = "work.escalated"
	// WorkRateLimited is one move of a seat's rate-limit episode
	// (internal/workladder): its provider refusing its turns with a rate
	// limit, as the agent's own transcript classifies them. Subject carries
	// the session ID, SessionID the seat; the payload is
	// WorkRateLimitedPayload. It reports facts for a pack's provider policy
	// and for people; the SDK draws no conclusion about the provider from it.
	WorkRateLimited = "work.rate_limited"
	// BeadDeadAssigneeReopened fires when the reconciler reopens a routed work
	// bead whose assignee resolves to no open session bead — the owning session
	// closed/retired while the bead stayed assigned, leaving it open+routed but
	// invisible to every claim probe (pool tier and demand require --unassigned;
	// the hook requires an empty assignee). releaseOrphanedPoolAssignments clears
	// the dead assignee so the pool can reclaim it; this event turns that
	// otherwise-silent repair into an observable signal (mirrors the
	// bead.claim_rejected shape).
	BeadDeadAssigneeReopened = "bead.dead_assignee_reopened"
	MailSent                 = "mail.sent"
	MailRead                 = "mail.read"
	MailArchived             = "mail.archived"
	MailMarkedRead           = "mail.marked_read"
	MailMarkedUnread         = "mail.marked_unread"
	MailReplied              = "mail.replied"
	MailDeleted              = "mail.deleted"
	SessionDraining          = "session.draining"
	SessionUndrained         = "session.undrained"
	SessionQuarantined       = "session.quarantined"
	SessionIdleKilled        = "session.idle_killed"
	// SessionMaxAgeKilled fires when the controller preemptively restarts a
	// long-running session because its wall-clock age exceeded the agent's
	// max_session_age threshold. Motivating case: provider SDKs that cache
	// credentials at session start and wedge when the cached token expires.
	SessionMaxAgeKilled = "session.max_age_killed"
	SessionSuspended    = "session.suspended"
	SessionUpdated      = "session.updated"
	// SessionDrainAckedWithAssignedWork fires when a session acknowledges
	// drain (via `gc runtime drain-ack`) while still holding the assignee
	// on an open or in-progress work bead. Distinguishes a worker that
	// exited mid-task (e.g., per-turn cap, crash) from a worker that
	// performed a clean phase handoff (the latter null the bead's
	// assignee before drain-acking). The reconciler emits this as a
	// mechanism-only signal; pack-level subscribers own the recovery
	// policy (commit-and-push, clear-assignee-and-respawn, or escalate).
	// See gastownhall/gascity#2293.
	SessionDrainAckedWithAssignedWork = "session.drain_acked_with_assigned_work"
	// SessionDrainStopEscalated fires when the reconciler gives up waiting for a
	// drain-ack stop-pending session to exit on its own and escalates to a
	// forceful termination. Two arms authorize it, because the two populations
	// are bounded by different evidence: an AGENT-ACKED session, whose reminder
	// budget is structurally unspendable, is bounded by time since it entered
	// stop-pending; every other session is bounded by a spent reminder budget
	// plus its answer window. Either way, ON THE TICK THAT AUTHORIZED IT the
	// session held no assigned work, nobody was attached, the pane had been
	// quiet, and the instance-token fence did not disagree that the runtime was
	// still the one we meant to stop.
	//
	// A fired event means the escalation RAN — not that force landed. It is
	// emitted once per escalation on EVERY outcome, and the payload reason
	// carries "<arm>/<outcome>": only the force_terminated outcome means a kill
	// landed, termination_failed means force was attempted and every
	// termination call failed, and every other outcome means no force was
	// applied at all. That includes the outcomes where one of the preconditions
	// above stopped holding in the meantime — the token fence and the quiet
	// hold are re-evaluated immediately before the destructive act, so the
	// tick's answer is not the event's. Alert on the outcome, never on the
	// event's presence.
	//
	// The BEAD IS NOT CLOSED HERE and the pool slot name is therefore not
	// released by this pass, even when force did land: the close belongs to a
	// later reconcile tick's own liveness observation, deliberately, because
	// closing from inside the kill path frees the bead while a live pane may
	// still hold the runtime name.
	//
	// This is the loud half of a deliberately destructive backstop. Its whole
	// purpose is that a terminal escalation can never silently mask a genuine
	// drain-ack tail: every kill this pass performs is counted and queryable, so
	// a rising rate reads as "agents are not exiting on drain-ack" rather than
	// as quiet success. See ga-rxhu2.
	SessionDrainStopEscalated = "session.drain_stop_escalated"
	// SessionStranded fires when a pool slot retains an in-progress work
	// bead after its runtime has exited — i.e., the worker process is
	// gone but the bead's assignee/state still references it. Surfaces
	// the reconciler-detected leak so pack-level subscribers can decide
	// whether to clear-assignee-and-respawn or escalate. A pool seat parked
	// on pre-assigned blocked work (cmd/gc/seat_parked.go) does not fire it;
	// one that stops parking (past its bound, or crowded out of a full
	// slot-bounded pool) fires it though its work is an open, unstarted pin.
	SessionStranded = "session.stranded"
	// SessionPoolSlotRetiredAtDrainDeadline fires when the reconciler force-
	// retires a pool-managed session bead that entered drain and never
	// finalized its drain-ack, once the drain has outlived the retire
	// deadline, the seat holds no assigned work, and its runtime is
	// confirmed stopped. The bead close frees the runtime name the pool slot
	// is pinned to, so the pool can mint the seat again.
	//
	// It is a symptom bound, not a cure: every emission is a drain-ack that
	// never resolved. Count it — a rising rate means the underlying
	// drain-ack defect is spreading while this bound quietly absorbs it.
	// See ga-rxhu2.
	SessionPoolSlotRetiredAtDrainDeadline = "session.pool_slot_retired_at_drain_deadline"
	// SessionStrandedClaims fires when claims no lane serves (an unserved
	// route, or an expanded workflow root with no route of its own) stay
	// assigned to a closed or retired session: stranded work, which no sweep
	// releases (owner ruling O5, revised). The close completed; the claims were
	// kept rather than released into no lane. It fires when the operation
	// completes and again every 15 minutes (D6's cadence) while they stay, at
	// once when the set of claims changes.
	SessionStrandedClaims = "session.stranded_claims"
	// SessionUnknownState fires when the reconciler observes a session bead
	// whose metadata state it does not recognize. The reconciler skips such
	// beads (forward-compatible rollback: an older reconciler ignores a newer
	// writer's state rather than crashing), so this is the only durable signal
	// that a bead is stuck outside the state machine. Emitted on first sight
	// (and again with escalated=true once the bead has sat unrecognized past a
	// threshold), never as a recovery action — pack-level subscribers or
	// operators own recovery. See gastownhall/gascity#1497, #2085, #2389.
	SessionUnknownState = "session.unknown_state"
	// SessionConfigDriftDeferred fires when the reconciler defers a
	// config-drift restart because an ordinary seat holds assigned work. It
	// fires once when the deferral episode is first recorded and once more,
	// with escalated=true, when the episode outlives [daemon]
	// drift_deferral_escalate_after. It is a signal only: the held work stays
	// protected and the controller never drains, restarts or kills the session
	// for it. Delivery is best-effort; a write the reconciler loses emits
	// nothing and a later pass retries. See gastownhall/gascity#8345.
	SessionConfigDriftDeferred = "session.config_drift_deferred"
	// SessionWakeRefused fires when a durable explicit wake request
	// (wake_request=explicit) is refused before the session ever reaches a
	// live runtime — held, quarantined, or asleep past its idle-sleep
	// window. Distinguishes a policy-suppressed wake from
	// recordWakeFailure's post-start failure accrual; wake_attempts still
	// increments (via a direct marker write, not the accrual path) so a
	// persistent refusal remains visible without risking self-quarantine.
	// See gastownhall/gascity#5739, ga-fxvdit.
	SessionWakeRefused = "session.wake_refused"
	// SessionResetStalled fires when a session reset was committed but
	// the follow-up wake remains pending past the configured startup
	// timeout. Operators use the typed payload to correlate the stuck
	// session, template, reset timestamp, and elapsed wait.
	SessionResetStalled = "session.reset_stalled"
	// SessionDialogDismissed fires when the session reconciler dismisses a
	// known blocking mid-session dialog (such as the provider session-limit
	// chooser) on a progress-stalled session instead of recycling it. The
	// dismissal types into a live session, possibly one holding a claim, so
	// operators can see why a stalled session started moving again.
	SessionDialogDismissed = "session.dialog_dismissed"
	// SessionWorkQueryFailed fires when the current managed session's
	// work-discovery query FAILED — killed by an external signal, aborted by the
	// runner-imposed timeout, or exited non-zero — before producing output.
	// Emission requires the current session ID so the lifecycle payload
	// remains correlated; the companion reconciler handler is tracked in
	// #1497.
	SessionWorkQueryFailed = "session.work_query_failed"
	// SessionDrainFenceUnavailable fires when a seat's drain-pending probe could
	// not read its own session row, so the claim fence that stops a draining
	// seat taking new work failed OPEN for that poll.
	//
	// It exists because failing open is silent by design. The same agent-side
	// store fault also fails open the runtime-identity fence, so a persistent
	// one — an agent/controller credential-env asymmetry, a permission split in
	// a hosted pod, a sessions-class binding only the controller can reach —
	// switches BOTH drain fences off fleet-wide while the reconciler keeps
	// marking rows draining. Without this event the only trace is stderr inside
	// agent panes, and nothing off-pane distinguishes "fence acting" from
	// "fence inert".
	SessionDrainFenceUnavailable = "session.drain_fence_unavailable"
	// WorkStartedUnrecorded fires when a claim `gc hook --claim` handed to a
	// turn is not recorded in the session row's work_started cell: the write
	// failed (a store error, a CAS lost every attempt, a seat with no instance
	// token to fence it by) and the claim was delivered anyway, the hook
	// failing open; or the cell was unreadable and was reset to this claim, so
	// the claims it held are no longer recorded. The message says which. The
	// record is the off-pane sign that the work ladder sees those claims as
	// unstarted, protected from release only by its quiet gate.
	WorkStartedUnrecorded = "work.started_unrecorded"
	// SessionDemandClaimDivergence fires when a seat the controller spawned on
	// DEMAND evidence drains with no work. It is a diagnostics counter for the
	// agreement invariant between the two readers — the controller's demand read
	// and the worker's claim read — and it never influences the drain it reports
	// on. Two classifications: benign (a sibling legitimately claimed the row
	// first, which is correct pull, not a defect) and divergence (the row is
	// still open, unassigned and route-matching, so the readers disagreed).
	SessionDemandClaimDivergence = "session.demand_claim_divergence"
	// SessionProgramStatusShadow fires, only while the city's [session]
	// program_status switch is shadow, at a decision point that reads the
	// screen today: it records today's reading beside what the program's own
	// OSC 7501 record would decide. It is a diagnostics comparison and never
	// influences the decision it reports on. Continuously evaluated points
	// record only when their reading changes. Closed tokens only.
	SessionProgramStatusShadow = "session.program_status_shadow"
	// SessionColdStartTimeout fires when a pool session's first runtime spawn
	// (a pending create) exceeds the start deadline and is rolled back. It is
	// per-session: it fires whenever a fresh spawn times out, including a warm
	// pool scale-up adding capacity — not only when the whole pool was at zero.
	// Emitted by the session reconciler's start-result commit path; the
	// envelope's Subject carries the session name.
	SessionColdStartTimeout = "session.cold_start_timeout"
	// SessionConversationReset fires when the reconciler resets a committed
	// manual conversation, so that its next start is a fresh conversation
	// rather than a resume. The payload's reason names the cause: stale-key,
	// the keyed transcript a resume needs is gone. Emitted once per reset by
	// the start path (legacy prepare, v2 PreWake); the envelope's Subject is
	// the agent and SessionID the session bead.
	SessionConversationReset = "session.conversation_reset"
	// SessionPending fires when a session gains a pending interaction (an
	// approval prompt or question the session is blocked on) and
	// SessionPendingCleared fires when that interaction goes away — answered,
	// withdrawn, replaced by a different interaction, or the session left the
	// set GET /v0/city/{cityName}/pending probes. Both carry the same
	// session_id and request_id, and each fires once per transition, never once
	// per detection pass. The city's controller emits them whether or not any
	// client watches the stream; see internal/pendingwatch for the detection
	// cadence and cmd/gc/pending_interaction_lane.go for the restart
	// contract (the announced set is rebuilt from this event log). That
	// contract can miss the clear of an interaction outstanding when a clean
	// stop parked its session; pendingwatch.RebuildSince says when.
	SessionPending        = "session.pending"
	SessionPendingCleared = "session.pending_cleared"
	// SessionCreated fires when a session joins the city's set of open
	// sessions (a session bead created open, or a closed one reopened) and
	// SessionClosed when one leaves it (its session bead closed), so a client
	// tracks the session list from the stream instead of polling. The
	// controller derives each from the ledger's session-bead notifications,
	// once per transition (session.ListTransitions); the envelope's Subject
	// and SessionID are the session bead.
	SessionCreated = "session.created"
	SessionClosed  = "session.closed"

	ConvoyCreated     = "convoy.created"
	ConvoyClosed      = "convoy.closed"
	ControllerStarted = "controller.started"
	ControllerStopped = "controller.stopped"
	// ControlStalled fires once per disposition whose bounded retry budget
	// expires: a semantic refusal the control dispatcher then QUARANTINES
	// (error_class "semantic"), or a drift-pending wait whose loudness horizon
	// elapsed (error_class "pending"). The two are not interchangeable — a
	// quarantined bead is CLOSED and its order is dead, while a pending one
	// stays OPEN and keeps retrying, and completes the moment a human heals the
	// drift. Only the quarantine emits the paired order.failed; treating a
	// pending stall as terminal misreads a healable wait as a dead workflow.
	// Before this event the control plane had no control.* vocabulary at all,
	// so a city whose dispatcher spent 95% of its throughput re-asking a
	// question the store had already refused was, by construction, invisible on
	// the event bus: no event, no metric, every health surface green. It is
	// edge-triggered on the expiry, not level-triggered on the retry — one
	// emission per stalled bead under the intended single-control-dispatcher-
	// per-city topology, never one per attempt. Control beads carry no
	// claim/lease, so a misconfigured second dispatcher over the same store
	// could also observe expiry and emit; consumers should tolerate a duplicate
	// rather than assume a globally exactly-once signal.
	ControlStalled = "control.stalled"
	// ControlCheckUnlaunchable fires when the control dispatcher first holds a
	// check step open because its gc.check_path names a script it cannot
	// launch (missing, not a regular file, or not executable), and again
	// whenever that refusal's reason changes. The hold itself is right — the
	// repair is out of band, and closing the step would release its
	// dependents — but until control.stalled fires at the stall horizon (15
	// minutes by default) the hold was otherwise silent: the dispatcher
	// re-swept every few seconds and an operator watching events saw nothing.
	// It is edge-triggered per bead and reason, deduplicated through the
	// bead-persisted gc.control_pending_reason, so a verbatim repeat is never
	// re-announced, across dispatcher restarts included. It is not a stall: the
	// step stays open and completes the moment the script can launch, and
	// control.stalled (error_class "pending") still fires once at the horizon.
	// A duplicate is possible under a misconfigured second dispatcher, same as
	// ControlStalled.
	ControlCheckUnlaunchable = "control.check_unlaunchable"
	// ControlRootSettleFailed fires when a workflow-finalize control bead is
	// quarantined but the store then refuses the follow-up close of the
	// workflow root the finalizer was gating (e.g. a "blocked by" edge the
	// store has not yet reconciled against the finalizer's own quarantine).
	// quarantineControlFailureBead always returns nil in this case -- the
	// finalizer's quarantine is the load-bearing action and must stand -- but
	// an unclosed root left with no signal reintroduces the dead-root/
	// hook-claim-leak bug (#2763) the finalizer-quarantine path exists to
	// close. This event, together with the gc.root_settle_failed* metadata
	// stamped on the root and a created follow-up bead, is the durable
	// visibility that replaces the silently-assumed "retried by a later
	// pass" that never actually existed. Edge-triggered, once per failed
	// settle attempt; a duplicate is possible under a misconfigured second
	// dispatcher, same as ControlStalled.
	ControlRootSettleFailed = "control.root_settle_failed"
	// ControlDispatcherScopeGap fires once per scope per desired-state build
	// when open control work is owned by a scope — the city, or one rig — that
	// configures no control-dispatcher. The reconciler suppresses those rows
	// from the tick's demand snapshot (routing them to another scope's
	// dispatcher would park them on a store it cannot read), which is silent by
	// construction: the work simply never runs. Before this event the gap was
	// reported only as one stderr line per scope per tick, so a city could
	// accumulate 600+ identical lines over a day with every health surface
	// green. The payload carries the count of rows suppressed for that scope in
	// the build, so the signal is a level-triggered gauge of stuck work rather
	// than a per-row alert.
	ControlDispatcherScopeGap = "control.dispatcher_scope_gap"
	// SupervisorStarted fires once per supervisor startup, after the
	// instance lock is acquired. Its payload classifies how the previous
	// supervisor instance exited (clean, crash, or unknown), derived from
	// the clean-shutdown handoff token the STOPPING path leaves behind,
	// so flap alerts can distinguish a crash loop from deploy restarts.
	SupervisorStarted = "supervisor.started"
	// SupervisorShutdownRequested fires when the supervisor's main loop
	// observes a shutdown trigger (signal or socket stop) and is about to
	// cancel the supervisor context. Carries attribution so operators can
	// answer "why did the supervisor exit" without scraping macOS/launchd
	// logs.
	SupervisorShutdownRequested = "supervisor.shutdown_requested"
	// SupervisorRequest records one bounded audit entry for a request handled
	// by the machine-wide supervisor API. Payloads omit request bodies and
	// query strings.
	SupervisorRequest = "supervisor.request"
	CitySuspended     = "city.suspended"
	CityResumed       = "city.resumed"
	// Typed async request result events. 5 success types (one per
	// operation, fully typed payload) + 1 shared failure type.
	RequestResultCityCreate     = "request.result.city.create"
	RequestResultCityUnregister = "request.result.city.unregister"
	RequestResultSessionCreate  = "request.result.session.create"
	RequestResultSessionMessage = "request.result.session.message"
	RequestResultSessionSubmit  = "request.result.session.submit"
	RequestResultRigCreate      = "request.result.rig.create"
	RequestFailed               = "request.failed"
	// RequestAccepted records that the API accepted an async session request
	// (session create, message or submit) and returned its 202. It is the
	// durable marker the request-outcome lookup reads to tell an accepted
	// request from an unknown id; it is not an outcome. The terminal outcome
	// is a request.result.* or request.failed event with the same request_id.
	RequestAccepted = "request.accepted"

	// RigProvisionProgress reports one provisioning step of a server-side
	// rig add (clone, beads-init, packs, config, routes). Non-terminal;
	// the terminal outcome is RequestResultRigCreate or RequestFailed.
	RigProvisionProgress = "rig.provision.progress"

	// Non-terminal city lifecycle events recorded in the per-city
	// event log during init/unregister for diagnostics.
	CityCreated             = "city.created"
	CityUnregisterRequested = "city.unregister_requested"
	OrderFired              = "order.fired"
	OrderCompleted          = "order.completed"
	OrderFailed             = "order.failed"
	// OrderSuppressed reports that an order's open-work gate has held it shut
	// for a long unbroken run of dispatch checks. The gate is single-flight
	// machinery, not a failure, so a short streak is normal; a streak that keeps
	// growing is an order that has stopped running with nothing else to say so.
	// Rate-bounded at the emit site (see cmd/gc/order_dispatch.go) — a
	// permanently wedged order cannot turn this into a per-tick stream.
	OrderSuppressed = "order.suppressed"
	// OrderSkipped reports that an exec order finished (exit 0) but declared
	// that some or all of its work did not run: a bead scope it could not
	// reach, or a safety gate that held a step back. It accompanies the run's
	// order.completed so a skip is never read as a clean completion.
	OrderSkipped = "order.skipped"
	// OrderInapplicable reports that an order declares requires_backend and
	// its bead scope uses a backend it does not name, so the dispatcher will
	// not run it there. It is not a failure: the order is reported, not
	// dispatched. Emitted once per order, scope and backend per controller
	// boot (see cmd/gc/order_dispatch.go).
	OrderInapplicable               = "order.inapplicable"
	ProviderSwapped                 = "provider.swapped"
	WorkerOperation                 = "worker.operation"
	ProjectIdentityStamped          = "project.identity.stamped"
	SupervisorFSPressureSkippedTick = "supervisor.fs_pressure.skipped_tick"

	// MoleculeResolved fires once at the molecule-autoclose Go close site
	// when a molecule root transitions to closed. It carries the
	// state-transition record (issue, from/to status, close reason) joined
	// to the resolving session, resolved from the root's stamped metadata
	// (gc.session_name / gc.session_id / gc.work_dir). It is additive: the
	// existing bead.closed emission is unchanged. A manual non-molecule
	// `bd close` produces bead.closed but NOT molecule.resolved, so this
	// event attributes molecule-resolution closes only — a root hand-closed
	// directly has no resolving session and degrades to empty session fields.
	MoleculeResolved = "molecule.resolved"

	// External messaging events.
	ExtMsgBound          = "extmsg.bound"
	ExtMsgUnbound        = "extmsg.unbound"
	ExtMsgGroupCreated   = "extmsg.group_created"
	ExtMsgAdapterAdded   = "extmsg.adapter_added"
	ExtMsgAdapterRemoved = "extmsg.adapter_removed"
	ExtMsgInbound        = "extmsg.inbound"
	ExtMsgOutbound       = "extmsg.outbound"

	// ExtMsgOutboundChannelMismatch fires when a session attempts to publish
	// to a conversation that is bound to a different session. The publish is
	// rejected; this event turns that otherwise-silent cross-wire into an
	// observable signal (RCA gc-5aie6: per-PL Slack channel cross-wiring).
	ExtMsgOutboundChannelMismatch = "extmsg.outbound_channel_mismatch"

	// Supervisor webhook receiver events (E8). WebhookReceived fires on every
	// accepted, cryptographically authentic delivery — whether it dispatched an
	// order, was suppressed as a duplicate, or matched no rule. WebhookRejected
	// fires on every refused delivery, carrying a reason enum. Their payloads
	// (internal/api WebhookReceivedPayload / WebhookRejectedPayload) MUST NOT carry
	// the secret, signature, or raw body — a body byte-count and the provider's
	// own delivery id are the most that appear.
	WebhookReceived = "webhook.received"
	WebhookRejected = "webhook.rejected"

	// EventsRotated is the forensic anchor written as the first event in
	// a freshly-rotated active log. Its payload carries the prior
	// archive's filename and seq range so log readers can stitch back
	// across rotations.
	EventsRotated = "events.rotated"

	// Dolt store maintenance events. Emitted by the supervisor's
	// StoreMaintenanceLoop (internal/supervisor/maintenance.go) after
	// each scheduled maintenance cycle completes or fails.
	StoreMaintenanceDone   = "gc.store.maintenance.done"
	StoreMaintenanceFailed = "gc.store.maintenance.failed"

	// Dolt disk pre-flight events. Emitted by the supervisor's
	// StoreMaintenanceLoop before CALL DOLT_GC when the container free
	// space is below a configured threshold.
	// StoreDiskWarn fires when free space is below GC_DOLT_WARN_FREE_BYTES
	// but still above GC_DOLT_MIN_FREE_BYTES; the GC proceeds.
	// StoreDiskCritical fires when free space is below GC_DOLT_MIN_FREE_BYTES;
	// the GC is skipped to avoid growing the store further.
	StoreDiskWarn     = "gc.store.disk_warn"
	StoreDiskCritical = "gc.store.disk_critical"

	// Store-health events. Payloads and the degradation classes live in
	// storehealth_payloads.go.
	//
	// StoreDegraded fires when the store health patrol trips a scope after
	// a confirmed two-probe divergence (or a persistent write-path
	// rejection). Its payload carries the degradation class, so subscribers
	// can tell a wedged transport from a backend fault.
	StoreDegraded = "store.degraded"
	// StoreRecovered fires when a previously degraded scope's routed probe
	// passes again.
	StoreRecovered = "store.recovered"
	// StoreProbeFailed fires for a single failed patrol probe before the
	// consecutive-failure threshold is reached. It is the per-cycle
	// forensic breadcrumb, not the degradation decision.
	StoreProbeFailed = "store.probe_failed"
	// BreakerStateChanged fires on every resilience breaker state
	// transition (closed, open, half-open).
	BreakerStateChanged = "breaker.state_changed"
	// ControllerTickCompleted is the controller heartbeat, emitted once per
	// completed reconcile tick. The stream is unsampled, so it is both a
	// tick-age and slow-tick signal and a sound basis for tick-period
	// arithmetic. One event per tick is patrol-cadence volume, not a hot
	// path.
	ControllerTickCompleted = "controller.tick_completed"
	// DoctorAlert fires when a supervisor-cadence doctor check evaluates
	// to red.
	DoctorAlert = "doctor.alert"

	// BackendCredentialResolved records that a credential for a storage
	// backend was resolved for one scope. The payload names the backend,
	// the scope and the resolution tier that supplied the value; it MUST
	// NOT carry the value itself (asserted by
	// TestBackendCredentialResolvedPayloadOmitsTheCredential).
	BackendCredentialResolved = "backend.credential_resolved"

	// ProviderHealthGateAlert fires once per red episode when the provider-health
	// gate parks respawns for a provider. Carries episode ID, onset time, and
	// session count. One alert per episode; AlertSent is cleared on green so
	// the next episode fires independently. (ADR-0013 A1 M3a)
	ProviderHealthGateAlert = "provider.health_gate_alert"

	// ProviderUnresolved fires once per episode when the session reconciler
	// cannot start one or more templates because a referenced provider's
	// command is not on PATH. Carries the provider reference, the command
	// that failed, the affected template count and sample, and, from the
	// legacy reconciler, the desired_session_count the drop produced.
	//
	// Latched by the emitter (CityRuntime.alertUnresolvedProviders) because
	// the underlying failure re-derives on every pass.
	ProviderUnresolved = "provider.unresolved"

	// ReconcilerAlert is the v2 session reconciler's operator alert: a
	// condition that should never happen, or that needs an operator. The
	// payload's "alert" names it (cmd/gc reconcile_observe_v2.go).
	ReconcilerAlert = "reconciler.alert"

	// SessionStartupHealthAlert fires once per startup-health episode, when a
	// session's consecutive cold-start failures cross the quarantine
	// threshold. session.cold_start_timeout is emitted per attempt and is a
	// raw datapoint; this is the escalation, carrying the consecutive count,
	// the failure kind and how long starts are held back. AlertDisposition on
	// the episode latches it to one alert per episode; a successful start
	// clears the episode so the next one alerts independently (sr-xf2xj).
	SessionStartupHealthAlert = "session.startup_health_alert"

	// Emergency events are dolt-independent escalation records written to
	// .gc/emergency and mirrored into the city event log.
	EmergencySignaled = "emergency.signaled"
	EmergencyAcked    = "emergency.acked"

	// BeadsConditionalWritesDegraded fires when a store resolved under the
	// beads.conditional_writes rollout gate at mode=auto is vetoed by runtime
	// capability (bd lacks --if-revision, a runtime unsupported latch, or a
	// revision-less read path) and loud-degrades to the legacy write path.
	// Latched once per store instance by the emitter so log/event storms are
	// structurally impossible (DESIGN §12.2). The name mirrors the FLAG key
	// beads.conditional_writes (hence plural beads., unlike the per-bead
	// lifecycle events under bead.*). Registered in stage 2 (S2-T11);
	// emission is wired in stage 3 — nothing emits it yet.
	BeadsConditionalWritesDegraded = "beads.conditional_writes.degraded"

	// OpsRecordingDegraded fires when the API or the controller's op
	// sweeper cannot record or close operation-journal ops under an ops gate
	// (ops.content, ops.control, ops.lifecycle) that is auto or require: in
	// auto the request ran unrecorded or its op stayed open, in require it
	// was refused. Latched by the emitter to at most one event per (gate,
	// surface, stage, reason) per ten minutes per reporter: one per city per
	// process for the API, one for the controller's op sweeper (DES-O0API
	// D13).
	OpsRecordingDegraded = "ops.recording_degraded"

	// OpChanged fires when an operation-journal op row changes: proposed,
	// accepted, taken, released, settled, canceled or closed. The payload is
	// the op as its row reads after the change (DES-O1 D18), without the
	// message text. The controller derives it once from the row's post-image
	// in its cache-notification bridge, and journal rows record no bead.*
	// event: a one-shot CLI's write to one journals nothing and rings the
	// controller, which refreshes the row through its cache. A write no
	// controller answers is announced only partly: a running controller's
	// next reconcile announces a row it finds open and changed, but not the
	// close of a row it did not hold, and a controller started later
	// announces nothing for it. No writer may record one itself
	// (IsJournalDerived). The row is
	// authoritative: a consumer that reconnects reads a non-terminal op
	// again with GET .../session/{id}/ops/{op}.
	OpChanged = "op.changed"
	// FactRecorded fires when an occurrence fact row is recorded: a session
	// or turn started or ended, an interaction raised or resolved. It is
	// derived like OpChanged, once per fact.
	FactRecorded = "fact.recorded"

	// BeadsBlockedRecomputed fires when gc start runs bd's full is_blocked
	// recompute over one bd-backed scope as a one-shot upgrade step: the
	// first start under a bd version the scope has not been repaired with.
	// beads migration 0059 over-sets is_blocked on stores upgraded from
	// bd <= 1.3.0 (gastownhall/beads#7037), hiding ready work from `bd ready`
	// and from gc's ready projection; the payload counts the rows corrected.
	BeadsBlockedRecomputed = "beads.blocked.recomputed"

	// Storage-class binding outcomes. Emitted once per controller boot by the
	// storage gate, and once per run by `gc storage migrate`, for a city whose
	// [storage.classes] relocate the infrastructure classes to a binding.
	//
	// Converged and Genesis are the two serving outcomes: the first opened a
	// binding a proven copy already populated, the second created one for a
	// city that had nothing to move. Unconverged and Uncheckable are the two
	// refusals: config and data disagree, or the check that would decide could
	// not run.
	//
	// NotConfigured is the fifth, and it is a verdict rather than the absence of
	// one. A city that relocates nothing used to leave the gate having published
	// nothing at all, and nothing reads the same as a gate that crashed before
	// deciding or a build too old to have one. A subscriber gating a deploy on
	// these events has to be able to see "this city has no split" as an answer.
	//
	// The multi-word segment is spelled with an underscore because every other
	// multi-word type in this package is. The internal outcome renders itself as
	// "not-configured" and that spelling is what travels in the payload's outcome
	// field, but a payload value is not a type name, and matching it here would
	// have made this the one hyphen among the whole taxonomy.
	StorageBindingConverged     = "storage.binding.converged"
	StorageBindingGenesis       = "storage.binding.genesis"
	StorageBindingUnconverged   = "storage.binding.unconverged"
	StorageBindingUncheckable   = "storage.binding.uncheckable"
	StorageBindingNotConfigured = "storage.binding.not_configured"
	// StorageBindingStranded reports a converged city whose work store holds
	// infrastructure-class rows the binding does not serve — a write gc could
	// not fence, such as an agent's plain `bd create` carrying
	// gc.root_bead_id. The payload's serving field says whether the city
	// serves degraded around them (the stranded rows invisible to their class
	// readers) or refuses, because a stranded id is held in the binding by a
	// different bead. The controller publishes it at boot and from its periodic
	// read-only recheck whenever the stranded set changes, and a converged
	// event once it is empty again. Alerting subscribes to this type: a
	// stranded city no longer announces itself by refusing to start.
	StorageBindingStranded = "storage.binding.stranded"

	// StorageRigImport is published once per rig by `gc storage migrate
	// --from-rigs`: what the import did for that rig (imported, clean,
	// nothing to import, refused, failed).
	StorageRigImport = "storage.rig_import"
	// StorageRigResidue is published by the controller's asynchronous rig
	// census (at boot, or when a rig suspended at boot resumes) for each rig
	// that holds infrastructure rows the city binding should hold: a rig
	// awaiting import, a clear left pending, or rows written to the rig after
	// its import.
	StorageRigResidue = "storage.rig_residue"
)

// IsJournalDerived reports whether eventType is one the controller derives
// from an operation-journal row's post-image (op.changed, fact.recorded). No
// writer may author one, whatever its payload: a consumer renders it as the
// row's state, and only the row can say what that is.
func IsJournalDerived(eventType string) bool {
	return eventType == OpChanged || eventType == FactRecorded
}

// IsSessionListDerived reports whether eventType is one the controller
// derives from session beads' bead.* notifications (session.created,
// session.closed). No writer may author one: a client applies it to the
// session list it read, and only the session bead can say whether the session
// is open.
func IsSessionListDerived(eventType string) bool {
	return eventType == SessionCreated || eventType == SessionClosed
}

// KnownEventTypes lists every event-type constant this package defines.
// The SSE projection uses this set (via a test) to verify that every
// event type has a registered payload — a missing registration is a
// programming error that fails CI, not a runtime condition.
var KnownEventTypes = []string{
	SessionWoke, SessionStopped, SessionCrashed,
	SessionDraining, SessionUndrained, SessionQuarantined,
	SessionIdleKilled, SessionMaxAgeKilled, SessionSuspended, SessionUpdated,
	SessionDrainAckedWithAssignedWork,
	SessionDrainStopEscalated,
	SessionStranded,
	SessionPoolSlotRetiredAtDrainDeadline,
	SessionStrandedClaims,
	SessionUnknownState,
	SessionConfigDriftDeferred,
	SessionWakeRefused,
	SessionResetStalled,
	SessionDialogDismissed,
	SessionWorkQueryFailed,
	SessionDrainFenceUnavailable,
	WorkStartedUnrecorded,
	SessionDemandClaimDivergence,
	SessionProgramStatusShadow,
	SessionColdStartTimeout,
	SessionConversationReset,
	SessionPending, SessionPendingCleared,
	SessionCreated, SessionClosed,
	BeadCreated, BeadClosed, BeadDeleted, BeadUpdated,
	BeadWorktreeReaped, BeadWorktreeReapSkipped,
	BeadClaimRejected, BeadClaimReleased,
	BeadClaimFailed, BeadClaimLoopHeld,
	AgentClaimsStalled, AgentClaimsResumed,
	HookClaimReclaimedStale,
	BeadDeadAssigneeReopened,
	ExecutionWorkAssociated, ExecutionRunAnchored, ExecutionStepDefined, ExecutionStepStarted, ExecutionStepCompleted,
	ExecutionClaimWindowExpired,
	ExecutionStepStalled,
	WorkNudged, WorkNudgeFailed, WorkRecycleRequested, WorkReleased, WorkReleaseUnfinished, WorkEscalated, WorkRateLimited,
	MailSent, MailRead, MailArchived, MailMarkedRead, MailMarkedUnread,
	MailReplied, MailDeleted,
	ConvoyCreated, ConvoyClosed,
	ControllerStarted, ControllerStopped,
	ControlStalled,
	ControlCheckUnlaunchable,
	ControlRootSettleFailed,
	ControlDispatcherScopeGap,
	CitySuspended, CityResumed,
	RequestResultCityCreate, RequestResultCityUnregister,
	RequestResultSessionCreate, RequestResultSessionMessage,
	RequestResultSessionSubmit, RequestResultRigCreate, RequestFailed,
	RequestAccepted, RigProvisionProgress,
	CityCreated, CityUnregisterRequested,
	OrderFired, OrderCompleted, OrderFailed, OrderSuppressed, OrderSkipped, OrderInapplicable,
	ProviderSwapped, WorkerOperation, ProjectIdentityStamped, SupervisorFSPressureSkippedTick,
	MoleculeResolved,
	SupervisorStarted, SupervisorShutdownRequested, SupervisorRequest,
	ExtMsgBound, ExtMsgUnbound, ExtMsgGroupCreated,
	ExtMsgAdapterAdded, ExtMsgAdapterRemoved,
	ExtMsgInbound, ExtMsgOutbound,
	ExtMsgOutboundChannelMismatch,
	WebhookReceived, WebhookRejected,
	EventsRotated,
	StoreMaintenanceDone, StoreMaintenanceFailed,
	StoreDiskWarn, StoreDiskCritical,
	StoreDegraded, StoreRecovered, StoreProbeFailed,
	BreakerStateChanged,
	ControllerTickCompleted, DoctorAlert,
	BackendCredentialResolved,
	EmergencySignaled, EmergencyAcked,
	BeadsConditionalWritesDegraded, BeadsBlockedRecomputed,
	OpsRecordingDegraded,
	OpChanged, FactRecorded,
	StorageBindingConverged, StorageBindingGenesis,
	StorageBindingUnconverged, StorageBindingUncheckable,
	StorageBindingNotConfigured, StorageBindingStranded,
	StorageRigImport, StorageRigResidue,
	// ProviderHealthGateAlert, ProviderUnresolved, ReconcilerAlert and
	// SessionStartupHealthAlert are intentionally omitted from KnownEventTypes. Each is emitted by the
	// reconciler but its typed SSE payload is not yet registered in
	// internal/api (the payload registration lives in a
	// follow-up that adds the full SSE projection). Until then, subscribers
	// receive it via the custom-event envelope.
}

// Event is a single recorded occurrence in the system.
//
// RunID/SessionID are opaque correlation ids stamped at the record site (run
// root via the bead metadata run-chain; session bead id), used by downstream
// consumers to join an event to its run/session. They are additive and
// omitempty: old records lack them and unmarshal as "". They are NOT derived
// from Payload — the redacted export forwards them as typed primitives, never by
// decoding the free-form payload.
type Event struct {
	Seq       uint64          `json:"seq"`
	Type      string          `json:"type"`
	Ts        time.Time       `json:"ts"`
	Actor     string          `json:"actor"`
	Subject   string          `json:"subject,omitempty"`
	Message   string          `json:"message,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	RunID     string          `json:"run_id,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	StepID    string          `json:"step_id,omitempty"`
	// DependsOnStepIDs is nil for unknown native topology; a present empty
	// slice represents a known root.
	DependsOnStepIDs *[]string `json:"depends_on_step_ids,omitempty"`
}

// Recorder records events. Safe for concurrent use. Best-effort.
// This sub-interface is used by callers that only need to write events.
type Recorder interface {
	Record(e Event)
}

// AckRecorder is an optional Recorder extension whose RecordAck reports whether
// the event was durably appended. Record is best-effort and void — a
// FileRecorder silently drops the event on a cross-process lock timeout or a
// write failure (e.g. ENOSPC), and Discard drops every event — so a caller that
// must not take a durable action on the strength of an emit that may have been
// lost type-asserts to this and treats a recorder that does not implement it
// (Discard, exec scripts) as "never acknowledged". A nil error means the event
// reached the log and is therefore readable back by any List/Watch consumer; a
// non-nil error means it was dropped.
//
// The append is not fsynced, so the acknowledgement covers reachability, not
// stable storage: an OS crash can still lose an acknowledged event.
type AckRecorder interface {
	Recorder
	RecordAck(e Event) error
}

// Provider is the full interface for event backends. It embeds Recorder
// for writing and adds reading, querying, and watching. Implementations
// include FileRecorder (built-in JSONL file) and exec (user-supplied
// script via fork/exec).
type Provider interface {
	Recorder

	// List returns events matching the filter.
	List(filter Filter) ([]Event, error)

	// LatestSeq returns the highest sequence number, or 0 if empty.
	LatestSeq() (uint64, error)

	// Watch returns a Watcher that yields every RETAINED event with
	// Seq > afterSeq, in sequence order, exactly once per watcher —
	// including events recorded before Watch was called and events that
	// have since rotated into an archive. (Across separate watcher
	// instances delivery is at-least-once; callers de-dupe by seq.) The
	// watcher blocks on Next() until an event arrives or ctx is
	// canceled. afterSeq=0 therefore requests the entire retained
	// history; pass LatestSeq() to stream only from now. Callers must
	// call Close() when done.
	Watch(ctx context.Context, afterSeq uint64) (Watcher, error)

	// Close releases any resources held by the provider.
	Close() error
}

// TailProvider is an optional extension for providers that can return the
// trailing matching events without scanning or materializing the whole history.
type TailProvider interface {
	ListTail(filter Filter, limit int) ([]Event, error)
}

// InFlightProvider is an optional extension for providers whose plain List can
// momentarily miss events stranded in an in-flight rotation file. When a
// file-backed provider rotates, the just-rotated segment lives only in the
// events.jsonl.rotating-* file until a background goroutine gzips it into the
// canonical .gz archive; List reads archives + the active file, so during that
// window it cannot see the segment. ListInFlight folds those events back in,
// preserving seq order and de-duplicating by seq, so a keyset walk cannot skip
// a whole seq range mid-rotation. Providers with no such window (in-memory
// fakes, exec scripts) need not implement it.
type InFlightProvider interface {
	ListInFlight(filter Filter) ([]Event, error)
}

// InFlightContextProvider is an optional extension for providers whose
// in-flight-aware read ([InFlightProvider]) can stop when ctx is done, so a
// read whose caller has gone does not run to the end of a long history.
type InFlightContextProvider interface {
	ListInFlightContext(ctx context.Context, filter Filter) ([]Event, error)
}

// Watcher yields events one at a time. Created by [Provider.Watch].
// Callers must call Close() when done watching.
type Watcher interface {
	// Next blocks until the next event is available, the context is
	// canceled, or the watcher is closed. Returns the event or an error.
	// Implementations must unblock any in-flight Next call when Close
	// is called or the parent context is canceled.
	Next() (Event, error)

	// Close stops the watcher, unblocks any pending Next call, and
	// releases resources. Safe to call concurrently with Next.
	Close() error
}

// Discard silently drops all events.
var Discard Recorder = discardRecorder{}

type discardRecorder struct{}

func (discardRecorder) Record(Event) {}
