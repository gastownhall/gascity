package main

// The execution backstop: a claim that never becomes execution.
//
// Every backstop that came before this one ends at the CLAIM. nudgeStalledPoolClaims
// clears the instant its trigger bead flips to in_progress ("the slot is doing
// its job"), and nudgeStalledPoolContinuations only ever looks at the OPEN
// successor of a step that already completed. So the one state neither covers is
// the one the incident produced: a pool slot holding an in-progress bead, idle at
// its prompt, having claimed and then ended its turn without starting the work.
// From there nothing in the fleet converges — the bead is not open, so no claim
// probe wants it; the session is alive, so no crash lane touches it — until the
// session is recycled 15-85 minutes later and the dead-assignee reopen releases
// the claim.
//
// This predicate closes that with the same bounded shape as its two siblings:
// observe, nudge, back off, give up. It re-delivers the agent's OWN configured
// claim nudge (a seat whose step started gets the pool default when none is
// configured; see below), which is idempotent by construction — re-running
// `gc hook --claim` on a bead this session already owns returns action=work
// reason=existing_assignment (the ga-i44k invariant), so a slot that was merely
// slow re-reads its assignment instead of being handed a second one.
//
// # The churn guard is provider idleness, and it is the predicate's job
//
// The shared engine does not consult the runtime; it keys purely on bead state.
// That is enough for the sibling predicates, because their outstanding condition
// (a bead still OPEN) is structurally invisible to a working agent — the moment
// it claims, the predicate stops matching. This one's condition is the exact
// opposite: an in-progress bead is what a working agent looks like. So the
// predicate holds unless the runtime itself reports no activity for at least the
// grace window, and an UNKNOWN activity signal (an error, or a runtime that
// reports none) holds too. That is the #312 lesson stated in the one place it
// applies: never nudge on "we cannot tell".
//
// Stale activity is not always an ended turn: tmux measures pane output, so a
// long model turn or a quiet tool call can age past the grace while the TUI
// still shows its busy indicator. On a non-ACP transport the predicate
// therefore also holds while a point-in-time snapshot reads busy, or when the
// snapshot fails. Which families' busy readings count is the runtime leaf's
// policy: tmux reports a busy indicator it cannot vouch for (any family but
// claude and codex) as indeterminate. Only a busy reading vetoes: a pane
// showing neither the indicator nor a ready prompt (scrolled away, overwritten
// by a broadcast, or never repainted by an idle TUI) proves nothing, and
// holding on it would keep an abandoned claim forever. That pane, an
// indeterminate reading, and a runtime that cannot take a snapshot keep the
// activity clock alone.
//
// # Execution evidence vetoes the drain, not the nudge
//
// A seat whose claimed step started this incarnation (an execution.step_started,
// or its own hook's work_started entry at the row's generation, stamped on the
// row as executionClaimStartedKey) is never escalated: draining
// it throws its work away and wakes it onto the same claim again (v5.10x,
// mc-muv2x). The evidence proves the step started, not that a turn is still
// running it, so it does not hold the nudge (ga-ba7k1f). A turn that dies on a
// provider error leaves the seat at its prompt with its stamp and its claim,
// and only a nudge brings it back. Once its pane has read quiet past the window
// it gets the same bounded nudges as any seat, the pool default when its
// template configures none, and when they are spent it is held as executing.
// The nudge is idempotent (the hook hands the seat back its own claim), so a
// seat that ended its turn on purpose, waiting on a human approval, re-checks
// and waits again.
//
// The activity clock is pane output, so output that is not a turn (a wall(1)
// broadcast into every tty, a repaint) can hold a pass as not_quiet. The hold
// itself never touches the pacing: it delays the next action by at most one
// grace window and spends no attempt. The output is activity all the same:
// landing executionProgressReset or more past the last nudge, it restarts the
// count like any other (Progress restarts the count).
//
// # Progress restarts the count
//
// A seat whose activity lands at least executionProgressReset (the work
// ladder's ProgressReset) after its last nudge made progress: on the next
// pass that can act, its count and grace restart from that activity and it
// gets a fresh budget of nudges. A short reply, the nudge echo, or a burst
// inside that span restarts nothing, so a seat that only answers is still
// drained after its attempts. Progress is read off the activity clock alone,
// whatever produced it: unlike the ladder, which judges a seat whose newest
// turn failed by its newest completed turn, this backstop reads no turn
// outcome, so output from a turn the provider failed counts as progress. An
// escalation is never unwound: once the claim was escalated for this
// incarnation, progress restarts nothing however old the latch, so a drain
// that was lost is requested again rather than deferred by a fresh budget.
//
// # Exhaustion hands the session to a lane that already converges
//
// At the attempt cap the stall becomes a typed event and the session is handed
// to the ordinary drain path, whose recycle -> dead-assignee-reopen chain is the
// one that converges today — only now in a bounded ~11 minutes rather than on
// recycle roulette. Restart-with-backoff is established framework liveness (the
// same shape as health patrol); the decision about the WORK is still the agent's.
// The escalation is latched on the session bead so it fires once per stalled
// claim and incarnation, not once per tick. The latch is honored only for the
// incarnation it escalated and only for executionStalledLatchRetryAfter: the
// drain it requests lives in the controller's memory, so a supervisor restart
// can lose it, and a latch that outlives its drain would otherwise silence the
// backstop for the rest of the seat's life.
//
// # Holds are named
//
// Every hold leaves a breadcrumb on the session bead (executionClaimHoldKey), so
// a backstop that is holding can be told apart from one that is broken.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/workladder"
)

// Session-bead metadata keys for the execution backstop. Persisted for the same
// reason the sibling backstops persist theirs: a controller restart must resume
// the state machine, never replay it (test-5il).
const (
	executionClaimNudgeWorkKey     = "execution_claim_nudge_work"
	executionClaimNudgeRootKey     = "execution_claim_nudge_root"
	executionClaimNudgeStoreRefKey = "execution_claim_nudge_store_ref"
	executionClaimNudgeCountKey    = "execution_claim_nudge_count"
	executionClaimNudgeAtKey       = "execution_claim_nudge_at"
	// executionClaimNudgeTokenKey records the instance_token of the
	// incarnation the marker observed (v5.10x): a later incarnation holding
	// the same claim starts its own grace window and attempt count, rather
	// than inheriting an expired window and escalating the moment its pane
	// goes quiet.
	executionClaimNudgeTokenKey = "execution_claim_nudge_token"
	// executionClaimStartedKey persists execution evidence (mc-muv2x):
	// "<instance_token>|<bead id>" once the backstop has seen an
	// execution.step_started of that claimed bead from this incarnation, or
	// the row's work_started entry for it (workStartedAtGen). The
	// veto reads it, so the evidence outlives the event log's tail: a long
	// turn's step_started can scroll out of any bounded window before its
	// pane next goes quiet. A value for another token or bead is no evidence,
	// so the claim marker's clear leaves it (mc-muv2x review): the cache folds
	// blocked, deferred, review and testing into open, so a stamped claim can
	// drop out of the in_progress snapshot for a pass and come back.
	executionClaimStartedKey = "execution_claim_started"
	// executionClaimNudgeStalledKey latches the one-shot escalation so the
	// typed event and the drain request fire once per stalled claim rather than
	// once per tick for as long as the claim is held.
	executionClaimNudgeStalledKey = "execution_claim_nudge_stalled"
	// executionClaimNudgeStalledTokenKey records the instance_token of the
	// incarnation the latch escalated. A later incarnation holding the same
	// claim (the drain stopped the runtime, the supervisor restarted before the
	// claim was released, and boot woke the row again) is not covered by it.
	executionClaimNudgeStalledTokenKey = "execution_claim_nudge_stalled_token"
	// executionClaimHoldKey is the breadcrumb naming the gate that held this
	// session on the most recent evaluation, as "<reason> <RFC3339 time>". It
	// is written only when the reason changes and cleared once the backstop can
	// act again or the claim is gone.
	executionClaimHoldKey = "execution_claim_hold"
)

// Execution-backstop hold reasons recorded in executionClaimHoldKey, alongside
// the engine-level backstopHold* reasons.
const (
	executionHoldMultiClaim = "multi_claim"
	executionHoldNotQuiet   = "not_quiet"
	// executionHoldSnapshotNotIdle and executionHoldSnapshotError name the
	// idle-snapshot gate apart from the activity clock: activity is already
	// stale, but the snapshot still showed the busy indicator, or could not be
	// taken.
	executionHoldSnapshotNotIdle = "snapshot_not_idle"
	// executionHoldExecuting names execution evidence vetoing the escalation
	// (v5.10x, ga-ba7k1f): the claimed bead's step started this incarnation,
	// so once its nudges are spent, or it has none to send, the seat is held
	// rather than drained.
	executionHoldExecuting     = "executing"
	executionHoldSnapshotError = "snapshot_error"
	// executionHoldHeartbeat names a seat that called `gc runtime heartbeat`:
	// its held_until is still in the future, so a silent pane is a declared
	// long operation rather than a stalled claim.
	executionHoldHeartbeat = "heartbeat"
)

// executionClaimNudgeLabel names the execution backstop in its log lines and
// its planner notices.
const executionClaimNudgeLabel = "execution-claim-nudge"

// executionStalledLatchRetryAfter bounds how long a latch silences
// re-escalation of the SAME incarnation. The drain it requested normally
// finishes within defaultDrainTimeout; a latch this old whose session is still
// running and still holding the claim means the drain was lost (the drain
// tracker is in-memory and a supervisor restart discards it). Re-requesting is
// safe: beginSessionDrainInfo is a no-op for a session already draining.
const executionStalledLatchRetryAfter = 30 * time.Minute

// executionProgressReset is the work ladder's ProgressReset span: activity at
// least this long after a seat's last nudge restarts its count and grace
// (progressReset). The rollback backstop measures it on the activity clock
// alone and reads no turn outcome, so unlike the ladder it counts output from
// a turn the provider failed as progress. It outlasts idleClaimNudgeBackoff +
// idleClaimNudgeGrace, so a quiet seat is always re-nudged, which moves its
// last nudge, before a short reply or one burst of output could span it.
const executionProgressReset = workladder.DefaultProgressReset

// nudgeStalledPoolExecution re-delivers the configured claim nudge to a pool slot
// that HOLDS an in-progress claim it never started executing, and escalates once
// the bounded attempts are spent.
//
// work/workStores/workStoreRefs are the reconciler's index-aligned assigned-work
// snapshot; requestDrain is the existing drain request (drainOps.setDrain), taken
// as a function so this file needs no reconciler wiring of its own. A partial
// snapshot is not evidence of a stall, so it disables the predicate for that tick.
func nudgeStalledPoolExecution(
	sp runtime.Provider,
	cfg *config.City,
	store beads.Store,
	sessionBeads []beads.Bead,
	work []beads.Bead,
	workStores []beads.Store,
	workStoreRefs []string,
	snapshotPartial bool,
	now time.Time,
	rec events.Recorder,
	requestDrain func(sessionBead beads.Bead) error,
	stdout io.Writer,
) {
	if sp == nil || cfg == nil || store == nil || snapshotPartial {
		return // hot reconcile path: never panic on a half-built dependency
	}
	if beads.IsNilStore(store) {
		return
	}
	runNudgeBackstop(sp, store, sessionBeads, nil, now, stdout, executionClaimNudgeLabel, poolExecutionBackstop{
		cfg:          cfg,
		sp:           sp,
		now:          now,
		rec:          rec,
		requestDrain: requestDrain,
		claims:       newExecutionClaimSnapshot(work, workStores, workStoreRefs),
		store:        store,
		stdout:       stdout,
	})
}

// executionClaim is one in-progress claim from the assigned-work snapshot, kept
// with the store handle its live re-read must use.
type executionClaim struct {
	BeadID   string
	RootID   string
	StoreRef string
	Assignee string
	Store    beads.Store
	// The claimed bead's lifecycle identity, as the hook stamps it: its
	// graph step, the session that holds it, and its kind
	// (executionLifecycleCandidate).
	StepID, SessionID, SessionName, Kind string
	// AwaitingHuman is the claimed bead's gc.awaiting_human, read off this
	// claim's own bead and never another store's with its ID: the session
	// that asked a person about it and waits on their decision
	// (beadmeta.AwaitsHuman).
	AwaitingHuman string
}

// executionLifecycleCandidate reports whether claim can carry a step_started
// from session s: the hook's own gate (hookClaimLifecycleCandidate), read off
// the snapshot's metadata. A rooted graph step, stamped with this seat's
// session, not a control bead. Only such a claim reads the event tail
// (mc-muv2x review): a v1 molecule step, a control kind, or a claim made
// outside the hook would re-read it every pass, forever. Any claim can still
// be stamped from the row's work_started cell (workStartedAtGen).
func executionLifecycleCandidate(claim executionClaim, s beads.Bead) bool {
	if claim.RootID == "" || claim.StepID == "" || beadmeta.IsControlKind(claim.Kind) ||
		claim.SessionID == "" || claim.SessionID != strings.TrimSpace(s.ID) {
		return false
	}
	name := strings.TrimSpace(s.Metadata["session_name"])
	return name == "" || claim.SessionName == name
}

// executionClaimSnapshot indexes in-progress claims by their exact assignee
// string. Resolution is by identity rather than by bead id because the question
// this predicate asks is "what does THIS session hold", and the same bead id can
// exist in independent stores.
type executionClaimSnapshot struct {
	byAssignee map[string][]executionClaim
}

func newExecutionClaimSnapshot(work []beads.Bead, stores []beads.Store, storeRefs []string) executionClaimSnapshot {
	snapshot := executionClaimSnapshot{byAssignee: make(map[string][]executionClaim)}
	for i, wb := range work {
		assignee := strings.TrimSpace(wb.Assignee)
		if assignee == "" || !strings.EqualFold(strings.TrimSpace(wb.Status), "in_progress") {
			continue
		}
		if strings.TrimSpace(wb.ID) == "" {
			continue
		}
		claim := executionClaim{
			BeadID:        wb.ID,
			RootID:        strings.TrimSpace(wb.Metadata[beadmeta.RootBeadIDMetadataKey]),
			Assignee:      assignee,
			StepID:        strings.TrimSpace(wb.Metadata[beadmeta.StepIDMetadataKey]),
			SessionID:     strings.TrimSpace(wb.Metadata[beadmeta.SessionIDMetadataKey]),
			SessionName:   strings.TrimSpace(wb.Metadata[beadmeta.SessionNameMetadataKey]),
			Kind:          strings.TrimSpace(wb.Metadata[beadmeta.KindMetadataKey]),
			AwaitingHuman: strings.TrimSpace(wb.Metadata[beadmeta.AwaitingHumanMetadataKey]),
		}
		if i < len(storeRefs) {
			claim.StoreRef = claimStoreRef(storeRefs[i])
		}
		if i < len(stores) {
			claim.Store = stores[i]
		}
		snapshot.byAssignee[assignee] = append(snapshot.byAssignee[assignee], claim)
	}
	return snapshot
}

// forIdentities returns the deduped claims held by any of the session's current
// identities, in a stable order so a session with several claims resolves the
// same way on every tick.
func (s executionClaimSnapshot) forIdentities(identities []string) []executionClaim {
	seen := make(map[string]struct{})
	var out []executionClaim
	for _, identity := range identities {
		for _, claim := range s.byAssignee[identity] {
			key := claim.StoreRef + "\x00" + claim.BeadID
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, claim)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StoreRef != out[j].StoreRef {
			return out[i].StoreRef < out[j].StoreRef
		}
		return out[i].BeadID < out[j].BeadID
	})
	return out
}

// poolExecutionBackstop is the backstopPredicate for a pool slot that claimed a
// bead and never executed it.
type poolExecutionBackstop struct {
	cfg          *config.City
	sp           runtime.Provider
	now          time.Time
	rec          events.Recorder
	requestDrain func(sessionBead beads.Bead) error
	claims       executionClaimSnapshot
	// store and stdout let resolve record which gate held; the engine sees
	// only the hold itself.
	store  beads.Store
	stdout io.Writer
}

func (p poolExecutionBackstop) governs(s beads.Bead) bool {
	return strings.TrimSpace(s.Metadata["pool_managed"]) == "true"
}

// resolve reports an outstanding stall only when all of it holds: the session
// holds exactly ONE in-progress claim under a current identity, and the runtime
// says the session has been quiet for at least the grace window (quietHold)
// with no heartbeat hold in force (held_until). A seat with execution evidence
// is held as executing instead whenever the engine's next action would
// escalate it (escalatesNext); its nudges go out.
//
// Exactly one, because the pacing state names a single bead: a session juggling
// several claims is demonstrably doing something, and picking one of them to
// nudge about would make the persisted marker a lie. Ambiguity holds rather than
// clears, so a transient multi-claim tick cannot reset a window already running.
func (p poolExecutionBackstop) resolve(s beads.Bead, _ map[string]beads.Bead, sessName string) (backstopTarget, backstopResolution) {
	claims := p.claims.forIdentities(currentSessionAssigneeIdentities(s))
	switch len(claims) {
	case 0:
		return backstopTarget{}, backstopResolutionClear
	case 1:
		// Continue below.
	default:
		// s is resolve's copy, but it shares the engine's Metadata map, so
		// the breadcrumb written here is visible to the rest of the tick.
		p.observeHold(p.store, &s, executionHoldMultiClaim, p.stdout)
		return backstopTarget{}, backstopResolutionHold
	}
	claim := claims[0]
	// Persist execution evidence, busy or quiet (mc-muv2x): until this
	// incarnation's claim is stamped, each pass looks for it, and the first
	// sighting stamps the row. The seat's own work_started entry
	// (workStartedAtGen) is read off the row for any claim, so it is
	// consulted first. Only a claim that can carry a step_started
	// (executionLifecycleCandidate) then reads the event tail, so any other
	// never pays for a read that cannot answer; with no cell entry either, it
	// keeps the activity clock alone, as before the veto.
	started := p.markedStarted(s, claim.BeadID)
	if !started && (workStartedAtGen(s, claim) ||
		executionLifecycleCandidate(claim, s) && p.executedSinceWake(s, claim.BeadID)) {
		started = p.markStarted(&s, claim.BeadID)
	}
	// A seat that called `gc runtime heartbeat` declared a long silent
	// operation, the same declaration that defers the reconciler's idle and
	// max-age timers. Like every hold here it skips the tick and leaves the
	// pacing state alone, so a hold that lapses with the seat still quiet
	// resumes the escalation where it stood. Activity the seat showed
	// meanwhile is judged as any other once the hold lapses: at least
	// executionProgressReset past its last nudge, it restarts the count
	// (progressReset).
	if sessionpkg.DecodeDisposition(s.Metadata).HeartbeatHeld(p.now) {
		p.observeHold(p.store, &s, executionHoldHeartbeat, p.stdout)
		return backstopTarget{}, backstopResolutionHold
	}
	hold, activity := p.quietAt(s, sessName)
	if hold != "" {
		p.observeHold(p.store, &s, hold, p.stdout)
		return backstopTarget{}, backstopResolutionHold
	}
	target := backstopTarget{
		ID:       claim.BeadID,
		RootID:   claim.RootID,
		StoreRef: claim.StoreRef,
		Assignee: claim.Assignee,
		Store:    claim.Store,
	}
	// Every hold has returned, so this pass can act: only now is progress
	// judged (the ladder's acts). A reset is mirrored into the Metadata map
	// the engine shares, so its own state read sees the restarted pacing. A
	// reset whose write failed holds, as a failed stamp does: acting on the
	// old pacing would escalate a seat that progressed, and the next pass
	// judges the same evidence again.
	same, attempts, last := p.state(s, target)
	if same {
		var ok bool
		if attempts, last, ok = p.progressReset(&s, target, attempts, last, activity); !ok {
			return backstopTarget{}, backstopResolutionHold
		}
	}
	// Execution evidence vetoes the escalation, never the nudge (ga-ba7k1f):
	// a seat that started its step is not drained, but a seat whose turn
	// ended while it still holds the claim is nudged like any other.
	if same && started && p.escalatesNext(s, attempts, last) {
		p.holdExecuting(&s, sessName, claim.BeadID, attempts)
		return backstopTarget{}, backstopResolutionHold
	}
	return target, backstopResolutionOutstanding
}

// progressReset restarts s's pacing for target when its seat made progress:
// activity at least executionProgressReset after its last nudge (the work
// ladder's ProgressReset). It writes count 0 with its window at the activity,
// clamped to now, logs the restart, and returns the restarted pacing. It
// returns the pacing unchanged when no nudge was spent, the activity is
// inside the span, or the claim was already escalated for this incarnation
// (escalated), however long ago: progress never unwinds an escalation, and
// the latch's age bounds only exhausted's retry of a lost drain. ok is false
// only when the restart's marker write failed.
func (p poolExecutionBackstop) progressReset(s *beads.Bead, target backstopTarget, attempts int, last, activity time.Time) (int, time.Time, bool) {
	if attempts == 0 || last.IsZero() || activity.Before(last.Add(executionProgressReset)) || p.escalated(s) {
		return attempts, last, true
	}
	at := activity
	if p.now.Before(at) {
		at = p.now
	}
	if !writeExecutionClaimMarker(p.store, s, target, 0, at, p.stdout) {
		return attempts, last, false
	}
	fmt.Fprintf(p.stdout, //nolint:errcheck // best-effort
		"execution-claim-nudge: %s progressed on %s at %s, %s after nudge %d/%d; restarting the nudge count\n",
		strings.TrimSpace(s.Metadata["session_name"]), target.ID, at.UTC().Format(time.RFC3339),
		activity.Sub(last).Round(time.Second), attempts, idleClaimNudgeMaxAttempts)
	return 0, at, true
}

// holdExecuting records the executing hold on s, the escalation of its
// started claim beadID vetoed, and logs the hold once as it is entered: the
// breadcrumb is written only when the reason changes, so a standing hold
// logs nothing more. A seat that reads busy in between (not_quiet) logs
// again when it re-enters the hold.
func (p poolExecutionBackstop) holdExecuting(s *beads.Bead, sessName, beadID string, attempts int) {
	entering := !holdIs(*s, executionHoldExecuting)
	p.observeHold(p.store, s, executionHoldExecuting, p.stdout)
	if entering && holdIs(*s, executionHoldExecuting) {
		fmt.Fprintf(p.stdout, //nolint:errcheck // best-effort
			"execution-claim-nudge: %s holds started %s after %d/%d nudge attempts since the nudge count last started; holding as executing (no drain while work_ladder is off)\n",
			sessName, beadID, attempts, idleClaimNudgeMaxAttempts)
	}
}

// holdIs reports whether s's hold breadcrumb names reason.
func holdIs(s beads.Bead, reason string) bool {
	cur := strings.TrimSpace(s.Metadata[executionClaimHoldKey])
	return cur == reason || strings.HasPrefix(cur, reason+" ")
}

// escalatesNext reports whether the engine's next action on s, given its
// pacing, is the terminal escalation (exhausted): the attempts are spent and
// the last one's backoff has passed, or a nudge is due with no content to
// deliver, which the engine escalates at once.
// The second mirrors runNudgeBackstop's empty-content shortcut; change the two
// in lockstep.
func (p poolExecutionBackstop) escalatesNext(s beads.Bead, attempts int, last time.Time) bool {
	switch decideBackstopAction(attempts, last, p.now) {
	case backstopActionExhausted:
		return true
	case backstopActionNudge:
		return p.content(s) == ""
	default:
		return false
	}
}

// quietHold names the gate that keeps session s from counting as quiet, or
// returns "" when it is quiet: the runtime has observed no activity for at
// least the grace window and, on a non-ACP transport
// (executionSnapshotVetoApplies), a point-in-time snapshot does not read
// busy. An unreadable or unset activity signal is
// NOT quiet: a backstop that treats "unknown" as "idle" nudges working agents,
// which is exactly how the reverted idle-session nudger produced restart
// storms. The snapshot is taken only once activity is stale, so a session still
// producing output costs no pane capture.
func (p poolExecutionBackstop) quietHold(s beads.Bead, sessName string) string {
	hold, _ := p.quietAt(s, sessName)
	return hold
}

// quietAt is quietHold with the runtime's last activity its verdict read, so
// resolve judges progress from the same read that proved the seat quiet.
func (p poolExecutionBackstop) quietAt(s beads.Bead, sessName string) (string, time.Time) {
	hold, activity := sessionQuietAt(p.sp, s, sessName, p.now, snapshotHoldFor)
	shadowHold(p.sp, sessName, s.ID, sessionpkg.ProviderFamilyFromMetadata(s.Metadata, ""),
		runtime.ProgramPointExecutionBackstop, hold != "", p.now, runtime.ProgramHoldVerdict)
	return hold, activity
}

// sessionQuietHold is quietHold for any backstop: the hold that keeps sp's
// session sessName (its row s) from being treated as quiet at now, "" when it
// is quiet, its screen read by screen. The pool-claim backstop reads it before
// its terminal drain, with the screen read as its nudges read it
// (turnHoldFor).
func sessionQuietHold(sp runtime.Provider, s beads.Bead, sessName string, now time.Time, screen func(runtime.Provider, string) string) string {
	hold, _ := sessionQuietAt(sp, s, sessName, now, screen)
	return hold
}

// sessionQuietAt is sessionQuietHold with the runtime's last activity its
// verdict read (zero when the read failed).
func sessionQuietAt(sp runtime.Provider, s beads.Bead, sessName string, now time.Time, screen func(runtime.Provider, string) string) (string, time.Time) {
	last, err := sp.GetLastActivity(sessName)
	if err != nil {
		return executionHoldNotQuiet, time.Time{}
	}
	if last.IsZero() || now.Sub(last) < idleClaimNudgeGrace {
		return executionHoldNotQuiet, last
	}
	if !executionSnapshotVetoApplies(s.Metadata) {
		return "", last
	}
	return screen(sp, sessName), last
}

// snapshotHoldFor asks the runtime sp whether a session whose activity clock is
// already stale still shows its provider's busy indicator. Tmux activity
// measures pane output, not whether an agent turn is still running, so a long
// model turn or a quiet tool call can age past the grace while the indicator
// stays on screen. That busy reading holds, and so does a failed snapshot:
// neither is proof that the turn ended. The reading is a string match on the
// capture, so a frozen frame or transcript text that still shows an indicator
// string holds too, for as long as it stays in the captured lines. Every other
// answer leaves the activity clock's verdict standing: an idle pane, an
// indeterminate one (ErrIdleIndeterminate, which an abandoned pane whose prompt
// was displaced reports indefinitely), and a runtime that cannot take the
// observation, whether it lacks IdleSnapshotProvider or is a composite (auto,
// hybrid) whose routed backend reports ErrInteractionUnsupported.
func snapshotHoldFor(sp runtime.Provider, sessName string) string {
	snap, ok := sp.(runtime.IdleSnapshotProvider)
	if !ok {
		return ""
	}
	idle, err := snap.SnapshotIdle(sessName)
	switch {
	case errors.Is(err, runtime.ErrInteractionUnsupported),
		errors.Is(err, runtime.ErrIdleIndeterminate):
		return ""
	case err != nil:
		return executionHoldSnapshotError
	case !idle:
		return executionHoldSnapshotNotIdle
	default:
		return ""
	}
}

// executionSnapshotVetoApplies reports whether a snapshot may veto the activity
// clock for the session whose metadata is meta: its transport is not ACP. ACP
// delivers in-process, with no pane to read. Which provider families' busy
// readings count is the runtime leaf's policy, not this gate's: the tmux leaf
// reports a busy indicator it cannot vouch for, on every family but claude
// and codex, as runtime.ErrIdleIndeterminate, which holds nothing
// (snapshotHoldFor, turnHoldFor), so such a session keeps the activity clock
// alone.
func executionSnapshotVetoApplies(meta map[string]string) bool {
	return strings.TrimSpace(meta["transport"]) != "acp"
}

func (p poolExecutionBackstop) state(s beads.Bead, target backstopTarget) (same bool, attempts int, last time.Time) {
	same = strings.TrimSpace(s.Metadata[executionClaimNudgeWorkKey]) == target.ID &&
		strings.TrimSpace(s.Metadata[executionClaimNudgeStoreRefKey]) == target.StoreRef &&
		strings.TrimSpace(s.Metadata[executionClaimNudgeTokenKey]) == strings.TrimSpace(s.Metadata["instance_token"])
	return same, atoiOr0(s.Metadata[executionClaimNudgeCountKey]), parseRFC3339OrZero(s.Metadata[executionClaimNudgeAtKey])
}

// content is built-in claim text, never the agent's configured nudge. A seat
// whose stamp shows the marker's claim started this incarnation gets the
// held-claim text whatever its template configures (heldClaimNudgeFor: the
// started-rung text, which names the claim and carries no --drain-ack,
// mc-ilr3b): its escalation is vetoed, so with nothing to send it would wait at
// its prompt forever. Any other seat gets the claim line, but only when its
// template configures a nudge (claimNudgeFor): with none there is nothing to
// send, and it escalates after the grace. A seat seen started on a pass whose
// stamp write failed gets the unstarted case; escalatesNext holds it until the
// stamp lands. A started seat whose template names no configured agent gets
// no text, and is held as executing, as in the stamp-failure case.
func (p poolExecutionBackstop) content(s beads.Bead) string {
	if p.markedStarted(s, s.Metadata[executionClaimNudgeWorkKey]) {
		return heldClaimNudgeFor(p.cfg, s, s.Metadata[executionClaimNudgeWorkKey])
	}
	return claimNudgeFor(p.cfg, s)
}

// revalidate re-reads the claim through the owning store's authoritative live
// handle immediately before delivery. Assigned-work snapshots are normally
// CachingStore-backed, so a plain read can still show a claim the agent finished
// seconds ago. A failed read HOLDS: it is not proof the claim went away. The
// session itself needs no second look here: resolve already proved it quiet
// (quietHold) on this tick.
func (p poolExecutionBackstop) revalidate(_ beads.Bead, _ string, target backstopTarget) (backstopResolution, string) {
	res, _ := revalidateExecutionClaim(target)
	return res, ""
}

// revalidateExecutionClaim is revalidate's verdict on target, with the
// claim as the live read found it (the zero bead when it held).
func revalidateExecutionClaim(target backstopTarget) (backstopResolution, beads.Bead) {
	if target.Store == nil {
		return backstopResolutionHold, beads.Bead{}
	}
	live := beads.HandlesFor(target.Store).Live
	if live == nil {
		return backstopResolutionHold, beads.Bead{}
	}
	current, err := live.Get(target.ID)
	if err != nil || current.ID != target.ID {
		return backstopResolutionHold, beads.Bead{}
	}
	if !strings.EqualFold(strings.TrimSpace(current.Status), "in_progress") ||
		strings.TrimSpace(current.Assignee) != target.Assignee {
		return backstopResolutionClear, current
	}
	return backstopResolutionOutstanding, current
}

// executionEvidenceTailBytes bounds how far back the execution-evidence read
// walks the event log from its end: the evidence it looks for is from the
// seat's current incarnation, so a recent window answers it.
const executionEvidenceTailBytes = 8 << 20

// executionEvidenceTailEvents caps the matching events that read returns.
const executionEvidenceTailEvents = 20

// executedSinceWake reports execution evidence for the claim (v5.10x): an
// execution.step_started of beadID, from this session, at or after the row's
// last_woke_at. `gc hook --claim` records it when the seat takes up its
// claimed step, the existing assignment after a restart included, so a seat
// that started its step this incarnation is executing it, however quiet its
// pane (a long model turn, a human-approval wait). It answers only from a
// recorder that can be read, and with a wake time to read from; otherwise it
// reports no evidence and the activity clock decides, as before.
func (p poolExecutionBackstop) executedSinceWake(s beads.Bead, beadID string) bool {
	tail, ok := p.rec.(events.TailProvider)
	if !ok || strings.TrimSpace(beadID) == "" {
		return false
	}
	woke := parseRFC3339OrZero(s.Metadata["last_woke_at"])
	if woke.IsZero() {
		return false
	}
	evts, err := tail.ListTail(events.Filter{
		Type: events.ExecutionStepStarted, Subject: beadID, Since: woke, MaxScanBytes: executionEvidenceTailBytes,
	}, executionEvidenceTailEvents)
	if err != nil {
		return false
	}
	for _, e := range evts {
		if e.SessionID == s.ID || e.Actor == s.ID {
			return true
		}
	}
	return false
}

// workStartedAtGen reports execution evidence for claim from the row's
// work_started cell (PHASE1-2 W1): the seat's own `gc hook --claim` records
// each claim it hands to a turn, fenced by the incarnation's token and
// generation, so an entry naming claim (NamesAt: its residence, the
// claimStoreRef the snapshot keyed the claim by, or an older hook's leg
// spelling of it, which only an entry at this generation may use) at the
// row's current generation proves the claim started this incarnation, as a
// stamp does. A long silent turn emits no step_started and no pane output, so
// without it such a seat reads as never started and is drained (ga-jfzcmp).
// It fails closed, unlike the cell's release readers: an unreadable cell, an
// unreadable row generation, or an entry from another generation is no
// evidence, and the activity clock decides, as before W1.
func workStartedAtGen(s beads.Bead, claim executionClaim) bool {
	gen := rowGeneration(s.Metadata)
	if gen < 1 {
		return false
	}
	cell, err := sessionpkg.DecodeWorkStarted(s.Metadata[sessionpkg.WorkStartedKey])
	if err != nil {
		return false
	}
	for _, e := range cell.Claims {
		if e.Gen == gen && e.NamesAt(claim.StoreRef, claim.BeadID, gen) {
			return true
		}
	}
	return false
}

// startedValue is executionClaimStartedKey's value for s's incarnation and
// beadID.
func startedValue(s beads.Bead, beadID string) string {
	return strings.TrimSpace(s.Metadata["instance_token"]) + "|" + strings.TrimSpace(beadID)
}

// markedStarted reports the row's persisted execution evidence for its
// current incarnation and beadID (mc-muv2x).
func (p poolExecutionBackstop) markedStarted(s beads.Bead, beadID string) bool {
	return strings.TrimSpace(beadID) != "" && strings.TrimSpace(s.Metadata[executionClaimStartedKey]) == startedValue(s, beadID)
}

// markStarted stamps the row's execution evidence for its incarnation and
// beadID, and reports whether the evidence holds (it does even when the write
// fails: the sighting is this pass's evidence, and the next pass reads again).
// Once the stamp lands, the backstop's open notices are withdrawn, and so is
// the slot's warm-bind claim notice (withdrawWarmBindNotice): they carry the
// unstarted claim text, whose --drain-ack a started seat must not run
// (mc-ilr3b), and the next attempt carries the held-claim text.
func (p poolExecutionBackstop) markStarted(s *beads.Bead, beadID string) bool {
	if writeSessionMetadata(p.store, s, map[string]string{executionClaimStartedKey: startedValue(*s, beadID)}, "execution-claim-started", p.stdout) {
		withdrawBackstopNotices(p.store, s, executionClaimNudgeLabel, "the claimed step started", p.stdout)
		withdrawWarmBindNotice(p.store, s, "the claimed step started", p.stdout)
	}
	return true
}

func (p poolExecutionBackstop) observe(store beads.Store, s *beads.Bead, target backstopTarget, now time.Time, stdout io.Writer) {
	// A new claim, or a new incarnation, starts without the old latch. A
	// failed clear leaves the window unopened, so the next pass observes
	// again rather than opening the new window under the old latch.
	if s.Metadata[executionClaimNudgeStalledKey] != "" || s.Metadata[executionClaimNudgeStalledTokenKey] != "" {
		if !writeSessionMetadata(store, s, map[string]string{
			executionClaimNudgeStalledKey:      "",
			executionClaimNudgeStalledTokenKey: "",
		}, executionClaimNudgeLabel, stdout) {
			return
		}
	}
	writeExecutionClaimMarker(store, s, target, 0, now, stdout)
}

func (p poolExecutionBackstop) reserve(store beads.Store, s *beads.Bead, target backstopTarget, attempts int, now time.Time, stdout io.Writer) bool {
	return writeExecutionClaimMarker(store, s, target, attempts, now, stdout)
}

// observeHold records which gate held s. It writes only when the reason
// changes, so a standing hold costs one write rather than one per tick. A
// session whose runtime is not running is a hold only while it holds a claim:
// an asleep slot with nothing claimed is not something the backstop would act
// on, and naming it would cost a write per sleep for every pool slot.
func (p poolExecutionBackstop) observeHold(store beads.Store, s *beads.Bead, reason string, stdout io.Writer) {
	if store == nil || s == nil || reason == "" {
		return
	}
	if reason == backstopHoldRuntimeNotRunning && len(p.claims.forIdentities(currentSessionAssigneeIdentities(*s))) == 0 {
		p.clearHold(store, s, stdout)
		return
	}
	if holdIs(*s, reason) {
		return
	}
	writeSessionMetadata(store, s, map[string]string{
		executionClaimHoldKey: reason + " " + p.now.UTC().Format(time.RFC3339),
	}, "execution-claim-hold", stdout)
}

// clearHold removes the breadcrumb once the backstop can act again or the
// claim is gone, so a reason never outlives the condition it named. No-op when
// there is nothing to clear.
func (p poolExecutionBackstop) clearHold(store beads.Store, s *beads.Bead, stdout io.Writer) {
	if store == nil || s == nil || strings.TrimSpace(s.Metadata[executionClaimHoldKey]) == "" {
		return
	}
	writeSessionMetadata(store, s, map[string]string{executionClaimHoldKey: ""}, "execution-claim-hold", stdout)
}

// stalledLatchHolds reports whether an existing escalation latch still covers
// s: it was written for the session's current incarnation and is younger than
// executionStalledLatchRetryAfter. An unparseable latch time holds, so a
// corrupt value can never turn the latch into a per-tick drain.
func (p poolExecutionBackstop) stalledLatchHolds(s *beads.Bead) bool {
	return stalledLatchHolds(s, executionClaimNudgeStalledKey, executionClaimNudgeStalledTokenKey, p.now)
}

// escalated reports whether s's claim was already escalated for its current
// incarnation: a latch written for it, however old (stalledLatchWritten). A
// latch names no claim of its own, but observe clears it whenever it opens a
// window for another claim or incarnation, so a latch present while the
// marker names the claim (state's same) escalated that claim.
func (p poolExecutionBackstop) escalated(s *beads.Bead) bool {
	return stalledLatchWritten(s, executionClaimNudgeStalledKey, executionClaimNudgeStalledTokenKey)
}

// stalledLatchWritten reports whether a backstop's terminal-drain latch on s
// (atKey when, tokenKey for which incarnation) was written for its current
// incarnation, however old it is.
func stalledLatchWritten(s *beads.Bead, atKey, tokenKey string) bool {
	return strings.TrimSpace(s.Metadata[atKey]) != "" &&
		strings.TrimSpace(s.Metadata[tokenKey]) == strings.TrimSpace(s.Metadata["instance_token"])
}

// stalledLatchHolds reports whether a backstop's terminal-drain latch on s
// (atKey when, tokenKey for which incarnation) still holds at now: written for
// the current incarnation (stalledLatchWritten) within
// executionStalledLatchRetryAfter. An unreadable time holds, so a corrupt
// latch never re-arms the drain.
func stalledLatchHolds(s *beads.Bead, atKey, tokenKey string, now time.Time) bool {
	if !stalledLatchWritten(s, atKey, tokenKey) {
		return false
	}
	ts, err := time.Parse(time.RFC3339, strings.TrimSpace(s.Metadata[atKey]))
	if err != nil {
		return true
	}
	return now.Sub(ts) < executionStalledLatchRetryAfter
}

// exhausted turns a spent attempt budget into one observable fact and one drain
// request, latched so both happen exactly once per claim and incarnation
// however many ticks the session survives. A latch from an earlier incarnation,
// or one old enough that its drain must have been lost, escalates again; the
// re-written latch restarts both bounds.
func (p poolExecutionBackstop) exhausted(store beads.Store, s *beads.Bead, stdout io.Writer) {
	if p.stalledLatchHolds(s) {
		return
	}
	beadID := strings.TrimSpace(s.Metadata[executionClaimNudgeWorkKey])
	if beadID == "" {
		return
	}
	sessName := strings.TrimSpace(s.Metadata["session_name"])
	// Latch FIRST. A failed event write or a failed drain must not leave the
	// escalation armed to repeat on every subsequent tick; the marker itself is
	// the durable record that this claim was escalated, and the operator sees the
	// failure on stdout.
	if !writeSessionMetadata(store, s, map[string]string{
		executionClaimNudgeStalledKey:      p.now.UTC().Format(time.RFC3339),
		executionClaimNudgeStalledTokenKey: strings.TrimSpace(s.Metadata["instance_token"]),
	}, executionClaimNudgeLabel, stdout) {
		return
	}
	// Report the attempts actually DELIVERED since the nudge count last
	// started, not the cap. An agent with no configured nudge escalates at
	// 0/3 having never been contacted, and an operator reading "after 3
	// attempts" there would go looking for three nudges that were never sent.
	// A seat whose count restarted after progress (progressReset) was sent
	// the nudges before the restart too; the restart's own line counts them.
	attempts := atoiOr0(s.Metadata[executionClaimNudgeCountKey])
	p.emitStepStalled(s, beadID, attempts)
	fmt.Fprintf(stdout, //nolint:errcheck // best-effort
		"execution-claim-nudge: %s still holds %s unexecuted after %d/%d nudge attempts since the nudge count last started; draining (%s)\n",
		sessName, beadID, attempts, idleClaimNudgeMaxAttempts, executionStalledDrainReason)
	if p.requestDrain == nil || sessName == "" {
		return
	}
	// The drain is the CONVERGENCE step, not a notification. Nothing else will
	// release this claim: the session is alive and awake, so no crash lane
	// touches it, and it holds in_progress work, so the wake machinery keeps it
	// alive by design. The tracked drain is what turns "we gave up nudging" into
	// stop -> close -> dead-assignee reopen -> the row is claimable again.
	if err := p.requestDrain(*s); err != nil {
		fmt.Fprintf(stdout, "execution-claim-nudge: draining %s failed: %v\n", sessName, err) //nolint:errcheck // best-effort
	}
}

func (p poolExecutionBackstop) emitStepStalled(s *beads.Bead, beadID string, attempts int) {
	if p.rec == nil {
		return
	}
	rootID := strings.TrimSpace(s.Metadata[executionClaimNudgeRootKey])
	payload, err := json.Marshal(events.ExecutionStepStalledPayload{
		BeadID:     beadID,
		RootBeadID: rootID,
		SessionID:  s.ID,
		Attempts:   attempts,
	})
	if err != nil {
		return
	}
	p.rec.Record(events.Event{
		Type:      events.ExecutionStepStalled,
		Actor:     eventActor(),
		Subject:   beadID,
		RunID:     rootID,
		SessionID: s.ID,
		Payload:   payload,
	})
}

func (p poolExecutionBackstop) clear(store beads.Store, s *beads.Bead, stdout io.Writer) bool {
	return clearExecutionClaimMarker(store, s, stdout)
}

func writeExecutionClaimMarker(store beads.Store, s *beads.Bead, target backstopTarget, attempts int, now time.Time, stdout io.Writer) bool {
	return writeSessionMetadata(store, s, map[string]string{
		executionClaimNudgeWorkKey:     target.ID,
		executionClaimNudgeRootKey:     target.RootID,
		executionClaimNudgeStoreRefKey: target.StoreRef,
		executionClaimNudgeCountKey:    strconv.Itoa(attempts),
		executionClaimNudgeAtKey:       now.UTC().Format(time.RFC3339),
		executionClaimNudgeTokenKey:    strings.TrimSpace(s.Metadata["instance_token"]),
	}, executionClaimNudgeLabel, stdout)
}

// clearExecutionClaimMarker wipes the state machine — including the escalation
// latch and the hold breadcrumb — so the next claim this slot takes starts a
// fresh window, and reports whether it wiped any. No-op when there is nothing
// to clear, so steady-state ticks stay write-free.
func clearExecutionClaimMarker(store beads.Store, s *beads.Bead, stdout io.Writer) bool {
	keys := []string{
		executionClaimNudgeWorkKey,
		executionClaimNudgeRootKey,
		executionClaimNudgeStoreRefKey,
		executionClaimNudgeCountKey,
		executionClaimNudgeAtKey,
		executionClaimNudgeTokenKey,
		executionClaimNudgeStalledKey,
		executionClaimNudgeStalledTokenKey,
		executionClaimHoldKey,
	}
	dirty := false
	for _, key := range keys {
		if s.Metadata[key] != "" {
			dirty = true
			break
		}
	}
	if !dirty {
		return false
	}
	kvs := make(map[string]string, len(keys))
	for _, key := range keys {
		kvs[key] = ""
	}
	if !writeSessionMetadata(store, s, kvs, executionClaimNudgeLabel, stdout) {
		return false
	}
	for _, key := range keys {
		delete(s.Metadata, key)
	}
	return true
}

// writeSessionMetadata persists a marker patch and mirrors it into the in-memory
// session bead so the rest of this tick reads the just-written values.
func writeSessionMetadata(store beads.Store, s *beads.Bead, kvs map[string]string, label string, stdout io.Writer) bool {
	if err := store.SetMetadataBatch(s.ID, kvs); err != nil {
		fmt.Fprintf(stdout, "%s: marking %s failed: %v\n", label, s.ID, err) //nolint:errcheck // best-effort
		return false
	}
	if s.Metadata == nil {
		s.Metadata = make(map[string]string, len(kvs))
	}
	for k, v := range kvs {
		s.Metadata[k] = v
	}
	return true
}

// requestExecutionStalledDrain begins a TRACKED drain of a seat that claimed
// work and never executed it.
//
// Tracked, not a bare runtime flag: the drainTracker is the machinery that
// actually converges a session — it defers the interrupt one tick so a
// false positive can still be canceled, then advances through stop, close, and
// the dead-assignee reopen that puts the claim back in the demand set. Setting
// the runtime's GC_DRAIN meta alone announces an intention that nothing drives.
//
// The reason is executionStalledDrainReason precisely because this session looks
// exactly like one every keep-alive guard exists to protect (awake, running,
// holding an in_progress claim); a cancelable reason would be canceled by the
// very claim that justified the drain.
//
// It re-reads the session through the front door rather than trusting the
// backstop's snapshot: the drain carries the session's generation, and acting on
// a stale generation is how a drain lands on the wrong incarnation.
func (cr *CityRuntime) requestExecutionStalledDrain(sessionBead beads.Bead) error {
	if cr == nil || cr.sessionDrains == nil {
		return fmt.Errorf("no drain tracker configured for %q", sessionBead.ID)
	}
	info, err := sessionFrontDoor(cr.sessionsBeadStore()).Get(sessionBead.ID)
	if err != nil {
		return fmt.Errorf("reading session %q before draining: %w", sessionBead.ID, err)
	}
	beginSessionDrainInfo(info, cr.sp, cr.sessionDrains, executionStalledDrainReason, clock.Real{}, defaultDrainTimeout)
	return nil
}
