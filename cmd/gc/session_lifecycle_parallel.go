package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/shellquote"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/gastownhall/gascity/internal/telemetry"
	workdirutil "github.com/gastownhall/gascity/internal/workdir"
	"github.com/gastownhall/gascity/internal/worker"
	workertranscript "github.com/gastownhall/gascity/internal/worker/transcript"
)

const (
	// Starts spend the configurable MaxWakesPerTick budget across ticks, but
	// preparation stays chunked so flapping dependencies are observed between batches.
	defaultStartDependencyRecheckBatchSize = 3

	// defaultStartPrepareBudget bounds the time the control dispatcher's
	// synchronous planner call spends in prepareStartCandidateForCity, summed
	// over its candidates. The main tick's async pass prepares on its start
	// goroutines and opts out with withPrepareBudget unset.
	defaultStartPrepareBudget = 60 * time.Second

	// Stops and interrupts are teardown paths, so their parallelism is not
	// derived from the wake budget used for starts.
	defaultMaxParallelStopsPerWave = 3
	defaultMaxParallelInterrupts   = 16
)

// staleKeyDetectDelay is how long production waits after starting a session
// before checking if it died immediately (stale resume key detection). It
// matches the same value in internal/session/chat.go. Tests inject a waiter
// instead of mutating this policy.
const staleKeyDetectDelay = 2 * time.Second

type startStabilityWaiter func(context.Context, string) bool

func waitForStartStability(ctx context.Context, _ string) bool {
	timer := time.NewTimer(staleKeyDetectDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

type asyncStartLimiter struct {
	mu       sync.Mutex
	limit    int
	inFlight int
}

func newAsyncStartLimiter(capacity int) *asyncStartLimiter {
	if capacity <= 0 {
		capacity = 1
	}
	return &asyncStartLimiter{limit: capacity}
}

func (l *asyncStartLimiter) resize(capacity int) {
	if l == nil {
		return
	}
	if capacity <= 0 {
		capacity = 1
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limit = capacity
}

func (l *asyncStartLimiter) capacity() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limit
}

func (l *asyncStartLimiter) reserve(ctx context.Context) (func(), bool, string) {
	if l == nil {
		return func() {}, true, ""
	}
	if ctx != nil {
		select {
		case <-ctx.Done():
			return nil, false, "context_canceled"
		default:
		}
	}
	l.mu.Lock()
	if l.inFlight >= l.limit {
		l.mu.Unlock()
		return nil, false, "deferred_by_async_start_limit"
	}
	l.inFlight++
	l.mu.Unlock()
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.inFlight > 0 {
			l.inFlight--
		}
	}, true, ""
}

func maxParallelStartsPerTick(cfg *config.City) int {
	if cfg == nil {
		return config.DefaultMaxWakesPerTick
	}
	return cfg.Daemon.MaxWakesPerTickOrDefault()
}

func startCandidateHasTemplateDependencies(candidate startCandidate, cfg *config.City) bool {
	cfgAgent := findAgentByTemplate(cfg, candidate.logicalTemplate(cfg))
	return cfgAgent != nil && len(cfgAgent.DependsOn) > 0
}

func asyncStartBatchNeedsFollowUp(candidates []startCandidate, cfg *config.City) bool {
	for _, candidate := range candidates {
		if startCandidateHasTemplateDependencies(candidate, cfg) {
			return true
		}
	}
	return false
}

// stopPerTargetTimeoutDefault caps the wall-clock time stopTargetsBounded
// will wait for any single target's lifecycle op (worker Stop/Interrupt
// boundary). The cap is intentionally wider than KillSessionWithProcesses'
// 4s SIGTERM-then-SIGKILL grace. Test-overridable; production value is 30s.
var stopPerTargetTimeoutDefault = 30 * time.Second

// interruptPerTargetTimeoutMargin is the headroom added on top of
// cfg.Daemon.ShutdownTimeoutDuration() when computing the interrupt wave's
// per-target dispatch timeout. defaultStopWallClockTimeout budgets this
// dispatch cap separately from the post-interrupt grace wait because a blocked
// provider Interrupt call and a graceful process exit are sequential phases.
var interruptPerTargetTimeoutMargin = 2 * time.Second

type startCandidate struct {
	// info is the typed session.Info the start-execution feed carries: captured from
	// the coherent post-fold infoByID snapshot at the append site
	// (session_reconciler.go), it is the executor's sole session read surface (WI-6
	// R4 deleted the raw session bead pointer). It is refreshed by the sanctioned
	// re-reads at prepareStartCandidateForCity / refreshAsyncStartResult and folded
	// forward by the start-prep write helpers.
	info  sessionpkg.Info
	tp    TemplateParams
	order int

	// configured mirrors configuredNames[name()] at the pipeline's true
	// construction site (reconcileSessionBeadsTracedWithNamedDemand). It
	// propagates by value through preparedStart.candidate to
	// startResult.prepared.candidate, letting commitStartFailure tell a
	// controller-owned named session apart from an orphaned one without
	// threading configuredNames through the intervening call chain. Left
	// at its zero value (false) on the two non-pipeline construction sites
	// (relaunchAgentForLaunchDrift, recoverRunningPendingCreate), which
	// never produce a startResult and so never read it.
	configured bool

	// lease is the runtime lease the start holds from before PreWake through
	// its commit (I-LEASE): the name's flock, and the row's record from just
	// before PreWake; nil without a city runtime dir.
	lease *sessionpkg.RuntimeLease

	// inc is the incarnation the PreWake minted under lease
	// (preWakeCommitUnder); the runtime-only start runs under it. Zero for a
	// start with no session row, which has none.
	inc sessionpkg.Incarnation
	// reuseExistingRuntime means preparation found an already-live, attributed
	// runtime. Its successful warm-reuse commit still records the resolved
	// configuration and awake state without minting.
	reuseExistingRuntime bool
}

// name reads the RAW session_name metadata off the typed twin
// (Info.SessionNameMetadata), NOT Info.SessionName — the latter applies the
// sessionNameFor(ID) fallback, whereas name() must stay ""-when-unset (its callers
// use it as a display/log identity that is empty for an unnamed session).
func (c startCandidate) name() string {
	return c.info.SessionNameMetadata
}

// startLeaseName is the runtime name a candidate's start runs under, which
// its lease must name: its own name, or the row's resolved one (the name a
// bead-backed start's Manager resolves). A borrow on another name is refused
// at the start (session's checkBorrowed).
func startLeaseName(c startCandidate) string {
	if name := strings.TrimSpace(c.name()); name != "" {
		return name
	}
	return strings.TrimSpace(c.info.SessionName)
}

// wakeFairnessTime is the ordering key for the per-tick wake budget: the time the
// session was last woken (last_woke_at), falling back to when it last slept
// (slept_at), and finally to its creation time so a brand-new session does not
// jump ahead of one that has been waiting for a slot. Oldest sorts first so the
// longest-waiting candidates spend the budget first. It reads the typed twin
// (Info.LastWokeAt / Info.SleptAt / Info.CreatedAt); the #2574-class same-tick
// sleep->re-wake fairness (a SleepPatch clears last_woke_at before the append,
// so the fallback kicks in) is pinned by TestWakeFairnessInfoTwinCharacterization
// — the slept_at middle tier keeps a session that slept recently from jumping
// the queue ahead of one that has been waiting since creation. A reset-pending
// session (a fresh cycle or restart handoff: RestartRequestPatch clears
// last_woke_at) ranks by reset_committed_at, when its last incarnation stopped,
// ahead of the slept_at and creation fallbacks. A long-lived named session that
// cycles on every patrol then cannot outrank pool sessions created since that
// reset by a stale slept_at or its CreatedAt.
func wakeFairnessTime(c startCandidate) time.Time {
	if t, err := time.Parse(time.RFC3339, c.info.LastWokeAt); err == nil {
		return t
	}
	if strings.TrimSpace(c.info.ContinuationResetPending) == "true" {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(c.info.ResetCommittedAt)); err == nil {
			return t
		}
	}
	if t, err := time.Parse(time.RFC3339, c.info.SleptAt); err == nil {
		return t
	}
	if !c.info.CreatedAt.IsZero() {
		return c.info.CreatedAt
	}
	return time.Time{}
}

// sortCandidatesByWakeFairness orders candidates least-recently-woken first so a
// budget-limited tick rotates wakes across sessions instead of always deferring
// the same back-of-order sessions. Stable on the original order for ties. Callers
// must only sort within a dependency wave (every candidate's deps are satisfied).
func sortCandidatesByWakeFairness(candidates []startCandidate) {
	sort.SliceStable(candidates, func(i, j int) bool {
		return wakeFairnessTime(candidates[i]).Before(wakeFairnessTime(candidates[j]))
	})
}

func (c startCandidate) logicalTemplate(cfg *config.City) string {
	if c.tp.TemplateName != "" {
		return c.tp.TemplateName
	}
	return normalizedSessionTemplateInfo(c.info, cfg)
}

type preparedStart struct {
	candidate     startCandidate
	cfg           runtime.Config
	coreHash      string
	coreBreakdown runtime.BreakdownV1
	liveHash      string
	provisionHash string
	launchHash    string
	// prePolicyProvisionHash and prePolicyLaunchHash are provisionHash and
	// launchHash as the v6 binary computed them (runtime.PrePolicy*), which a
	// session it started matches.
	prePolicyProvisionHash string
	prePolicyLaunchHash    string
	// promptDelivered reports whether a delivery mechanism was selected for
	// THIS incarnation's rendered startup prompt (S19 confirmation signal 1)
	// — a pure routing decision, not I/O: it means delivery was
	// selected/attempted, not that the runtime received or the agent
	// consumed the prompt (gastownhall/gascity#5236). It is the pure
	// promptDelivery decision AND-ed with the fresh-launch condition, i.e. the
	// exact complement of the resume override below — so a resume that swaps in
	// resumeStartupPromptPlan and re-sets GC_STARTUP_PROMPT_DELIVERED for hooks stamps
	// no priming marker. promptHash is the sha256 of the rendered startup template
	// prompt (tp.Prompt) only — it excludes the one-shot initial_message override
	// appended to the delivered payload, so the stored hash still matches a later
	// re-derivation from the template (S19 re-eligibility).
	promptDelivered bool
	promptHash      string
	// capacityTicket is the endpoint capacity admission for this attempt,
	// nil when the endpoint is unguarded. Every path that holds one resolves
	// it exactly once (resolveStartCapacity / abandonCapacityTicket).
	capacityTicket *capacityTicket
	// circuitBreakerBefore is the identity's breaker entry before this attempt
	// was recorded. It travels with the prepared start so a completed store-only
	// result can undo restart accounting when Provider.Start was not reached.
	circuitBreaker           *sessionCircuitBreaker
	circuitBreakerIdentity   string
	circuitBreakerBefore     sessionCircuitBreakerEntrySnapshot
	circuitBreakerRecordedAt time.Time
	// preWakeUndo is what a capacity refusal needs to undo this attempt's
	// PreWake (restorePreWakeState). Zero when the start had no persisted row.
	preWakeUndo preWakeUndo
	// preWakeLivenessUnanswered records that bounded liveness before PreWake
	// timed out or joined an outstanding observation. If no Provider.Start is
	// witnessed, the whole attempt is store-only even if a later probe answers.
	preWakeLivenessUnanswered    bool
	preWakeLivenessUnansweredErr error
	// transcriptRoots is launchTranscriptRoots of the launch the start was
	// prepared for, for commitStartFailure's conversation probe.
	transcriptRoots []string
	// resumed reports that the launch resumes the session's own conversation
	// (sessionCommandResumes), for the resume backstop: its commit records it
	// (resume_launch) and a failed start reads it.
	resumed bool
	// conversationReset reports that the stale-resume clear reset a committed
	// manual conversation, which the caller records as
	// session.conversation_reset (staleKeyConversationResetEvent).
	conversationReset bool
	// workPermissions are the permission options the launch takes from the
	// session's work, encoded for the row (session.WorkPermissionsMetadataKey);
	// what the row holds already when the launch reads no work.
	workPermissions string
	// runtimeBinding is the patch recording the thread the runtime hosts
	// the session in, read once the start succeeded (startedRuntimeBinding);
	// the start commit applies it.
	runtimeBinding sessionpkg.MetadataPatch
	// prepare times the preparation that built this start, phase by phase.
	prepare prepareTimings
}

// prepareTimings breaks a start's preparation (prepareStartCandidateForCity)
// into its phases, on the reconciler clock, through a failure as well as a
// success. ran records which phases ran (record), so a phase that ran in
// under a millisecond is still reported, and one that did not run is absent.
// Total is the whole preparation up to its result or error.
type prepareTimings struct {
	LockGet       time.Duration // mutation lock and session row re-read
	PreWake       time.Duration // PreWake commit on the re-read row
	NamedSnapshot time.Duration // configured named session's template refresh
	Build         time.Duration // launch environment and config hash build
	Total         time.Duration
	ran           preparePhase
}

// preparePhase is one measured phase of prepareStartCandidateForCity, as a
// bit of prepareTimings.ran.
type preparePhase uint8

const (
	preparePhaseLockGet preparePhase = 1 << iota
	preparePhasePreWake
	preparePhaseNamedSnapshot
	preparePhaseBuild
)

// record sets phase's duration and marks it as run.
func (t *prepareTimings) record(phase preparePhase, d time.Duration) {
	switch phase {
	case preparePhaseLockGet:
		t.LockGet = d
	case preparePhasePreWake:
		t.PreWake = d
	case preparePhaseNamedSnapshot:
		t.NamedSnapshot = d
	case preparePhaseBuild:
		t.Build = d
	}
	t.ran |= phase
}

// addPrepareTimingFields puts a preparation's timings on fields, the payload
// of a record of the start's final outcome. A phase that ran is on the
// record, as 0 when it took under half a millisecond; a phase that did not
// run stays off it. prepare_ms is the whole preparation. spent, when a
// prepare budget is configured, is the pass's cumulative charge, as on the
// budget's deferral record.
func addPrepareTimingFields(fields traceRecordPayload, timings prepareTimings, spent *time.Duration) {
	for _, phase := range []struct {
		field    string
		phase    preparePhase
		duration time.Duration
	}{
		{traceFieldLockGetMS, preparePhaseLockGet, timings.LockGet},
		{traceFieldPreWakeMS, preparePhasePreWake, timings.PreWake},
		{traceFieldNamedSnapshotMS, preparePhaseNamedSnapshot, timings.NamedSnapshot},
		{traceFieldBuildMS, preparePhaseBuild, timings.Build},
	} {
		if timings.ran&phase.phase != 0 {
			fields[phase.field] = phase.duration.Round(time.Millisecond).Milliseconds()
		}
	}
	fields[traceFieldPrepareMS] = timings.Total.Round(time.Millisecond).Milliseconds()
	if spent != nil {
		fields[traceFieldSpentMS] = spent.Milliseconds()
	}
}

// withPrepareTimings returns fields carrying the start's preparation timings.
func (r startResult) withPrepareTimings(fields traceRecordPayload) traceRecordPayload {
	addPrepareTimingFields(fields, r.phases.Prepare, nil)
	return fields
}

// recordStartOutcome traces a start's final outcome at
// reconciler.start.execute with its preparation's timings and, when a prepare
// budget is configured, the pass's cumulative charge.
func recordStartOutcome(trace *sessionReconcilerTraceCycle, result startResult, spent *time.Duration) {
	if trace == nil {
		return
	}
	elapsed := result.finished.Sub(result.started)
	fields := traceRecordPayload{
		"rollback_pending": result.rollbackPending,
		"duration_ms":      elapsed.Milliseconds(),
	}
	addPrepareTimingFields(fields, result.phases.Prepare, spent)
	trace.RecordOperation(TraceSiteLifecycleStartRun, TraceReasonStart, result.outcome, "", result.prepared.candidate.tp.TemplateName, result.prepared.candidate.name(), elapsed, fields)
}

// recordStartPrepareFailure traces a start whose preparation failed at
// reconciler.start.execute: its outcome and error, the preparation's timings
// and, when a prepare budget is configured, the pass's cumulative charge.
func recordStartPrepareFailure(trace *sessionReconcilerTraceCycle, outcome TraceOutcomeCode, err error, template, session string, duration time.Duration, timings prepareTimings, spent *time.Duration) {
	if trace == nil {
		return
	}
	fields := traceRecordPayload{"error": formatLifecycleError(err)}
	addPrepareTimingFields(fields, timings, spent)
	trace.RecordOperation(TraceSiteLifecycleStartRun, TraceReasonStart, outcome, "", template, session, duration, fields)
}

type startResult struct {
	prepared        preparedStart
	err             error
	outcome         TraceOutcomeCode
	started         time.Time
	finished        time.Time
	rollbackPending bool
	rateLimitScreen bool
	// providerStartCalled reports that the attempt reached provider Start (a
	// warm reuse does not). Only such a start can prove endpoint capacity.
	providerStartCalled bool
	// providerStartMayHaveBeenCalled is true when the wave abandoned a launched
	// start before it could report whether the session layer reached Provider.Start.
	// Its commit must not wait on the session mutation lock the abandoned call may
	// still hold.
	providerStartMayHaveBeenCalled bool
	// abandoned reports that the wave stopped waiting for this start (its
	// deadline lapsed or its ctx ended), or never launched it. A synthetic
	// unfinished launched call also sets providerStartMayHaveBeenCalled; a
	// completed result keeps that false. Abandoned results defer through
	// store-only commit. Set only by the wave.
	abandoned bool
	// startBoundaryLivenessUnanswered records a completed start that could not
	// answer its start-boundary liveness observation and whose session-layer
	// start witness is Unknown. The planner treats it as store-only: the same
	// key may still have a wedged observation in flight, so no provider call by
	// session name is safe yet.
	startBoundaryLivenessUnanswered bool
	// storeOnly records an unanswered bounded observation or unverifiable
	// runtime identity before Provider.Start. The planner must not make another
	// provider call by session name while the same observation may be wedged.
	storeOnly bool
	// capacityRefused selects the capacity commit arm: the endpoint refused
	// the start (runtime.ErrProviderCapacity), a guard admitted it, and the
	// poison valve did not trip. Set only by resolveStartCapacity.
	capacityRefused bool
	// capacityValve reports that the poison valve returned this refused
	// session to normal failure accounting.
	capacityValve bool
	// unattributedErr is the start error a deferral on unknown pending-create
	// attribution set aside (err is nil then). The commit logs it and still
	// accrues startup health for it.
	unattributedErr error
	// diedDuringStartup is true when the session started and then died
	// before it was confirmed alive, detected either of two ways: (1) the
	// provider/resume layer returns runtime.ErrSessionDiedDuringStartup
	// directly from Start() — the only path reachable when the session has
	// no session_key to recover through (e.g. a plain bash-script agent
	// with no SessionIDFlag configured; see retryFreshStartAfterStaleKey's
	// decline branch in internal/session/chat.go), or (2) Start() itself
	// succeeded (startedFresh) and the *post-start* stability/liveness check
	// below then found the session not running/alive (the "session %q died
	// during startup" synthetic error; requires a non-empty SessionKey to
	// run at all). Either way this is distinct from Start() returning some
	// other, generic error (e.g. a transient provider error mid a gc
	// suspend/resume cycle), which leaves diedDuringStartup false.
	// commitStartFailure uses this to distinguish "this session actually came
	// up and immediately exited, so its pending-create should roll back and
	// retry fresh" from "Start() never got the process up at all, so a
	// configured named session's pending-create should be preserved for a
	// retry instead of destructively closed" (ga-pmafyc rounds 4 and 5).
	diedDuringStartup bool
	// diedPane is the last pane output of a resume launch the post-start
	// liveness check found dead, redacted (postStartDeathPane). That check's
	// error carries no pane, so this is where the resume backstop
	// (startResumeFailure) reads a provider's refusal of the resume.
	diedPane string
	// provider is the runtime provider the start ran against. commitStartFailure
	// uses it to tear down a runtime whose row owns its name before rolling
	// the row back (releaseRowOwnedRuntime). Nil on test-built results, which
	// keeps their rollback behavior unchanged.
	provider runtime.Provider
	// restorePreWakeIdentity marks a completed path that positively attributes
	// the runtime to the prior incarnation (including an explicit initializing
	// response with a matching prior token), or an unavailable pre-start return
	// after unanswered pre-PreWake liveness. The full prior identity can then be
	// restored under the PreWake fence and held runtime-name lease.
	restorePreWakeIdentity bool
	// restorePreWakeIdentityRequiresFence marks the unanswered pre-PreWake
	// liveness case, whose T1 restore is permitted only with a conditional-write
	// backed runtime-name lease. Positive attribution keeps its legacy held-lease
	// behavior on stores without conditional writes.
	restorePreWakeIdentityRequiresFence bool
	// phases captures sub-phase wall-clock so the lifecycle log can pinpoint
	// where a slow start spent its time. See gc-67o for context.
	phases startPhaseTimings
}

// startPhaseTimings breaks down a start operation into the discrete
// sub-phases visible from runPreparedStartCandidate +
// commitAsyncStartResultWithContext. Each duration is wall-clock; zero
// means the phase did not execute (e.g. PostStartObserve only runs when
// session_key is set, CommitRefresh only on the async path). Prepare holds
// the preparation that ran before the start, on the reconciler clock.
type startPhaseTimings struct {
	Prepare           prepareTimings
	StartCall         time.Duration // startPreparedStartCandidate total (provider Start + any ErrStateSync recovery)
	ZombieRecycle     time.Duration // provider Stop of a running session whose agent process died (subset of StartCall; ga-yms)
	StateSyncRecovery time.Duration // workerSessionTargetRunningWithConfig branch when provider Start returned ErrStateSync (subset of StartCall; gc-9ha)
	PostStartObserve  time.Duration // stability wait + workerObserveSessionTarget when session_key present
	CommitRefresh     time.Duration // refreshAsyncStartResult bead reload (async path only)
}

// formatLog returns the trailing segment to append to a lifecycle log
// line — a single " phases=[...]" field — or "" when no phase ran or
// every phase rounds to sub-millisecond. The lifecycle log's primary
// duration field stays the top-level "duration=" already emitted by
// logLifecycleOutcome; this helper only adds the per-phase breakdown
// when there is something nonzero to report.
//
// Rounding happens BEFORE the include decision so a phase shorter than
// 0.5ms doesn't print as "...=0s" (which would be misleading and
// defeat the elision intent). Sub-ms durations are dropped entirely.
func (p startPhaseTimings) formatLog() string {
	phases := []struct {
		name     string
		duration time.Duration
	}{
		{"lock_get", p.Prepare.LockGet},
		{"prewake", p.Prepare.PreWake},
		{"named_snapshot", p.Prepare.NamedSnapshot},
		{"build", p.Prepare.Build},
		{"start_call", p.StartCall},
		{"zombie_recycle", p.ZombieRecycle},
		{"state_sync_recovery", p.StateSyncRecovery},
		{"post_start_observe", p.PostStartObserve},
		{"commit_refresh", p.CommitRefresh},
	}
	var parts []string
	for _, phase := range phases {
		if r := phase.duration.Round(time.Millisecond); r > 0 {
			parts = append(parts, fmt.Sprintf("%s=%s", phase.name, r))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " phases=[" + strings.Join(parts, " ") + "]"
}

type startExecutionOptions struct {
	async                          bool
	asyncFollowUp                  func()
	asyncLimiter                   *asyncStartLimiter
	asyncTracker                   *asyncStartTracker
	asyncStopTracker               *asyncStartTracker
	maxSessionAgeTr                maxSessionAgeTracker
	assignedWorkDeferTr            assignedWorkDeferTracker
	workDirResolver                taskWorkDirResolver
	stabilityWaiter                startStabilityWaiter
	sessionStaleKeyDetectionWaiter sessionpkg.StaleKeyDetectionWaiter
	// deferSessionClosesOnBoot suppresses the per-session orphan/failed-create
	// session-bead closes during the synchronous boot reconcile. Those closes
	// gate on a per-session open-work probe that reads the wisp tier
	// (sessionHasOpenAssignedWispWork); serialized over every candidate on the
	// readiness path that fan-out can exceed the startup watchdog on a
	// heavy-session city (gastownhall/gascity#3288). The first steady-state tick
	// performs the closes. Safe to defer: the closes already fail closed and are
	// deferred under storeQueryPartial today.
	deferSessionClosesOnBoot bool
	// prepareBudget caps the cumulative time one planner call spends preparing
	// candidates; once spent, the remaining candidates defer to the next tick.
	// Zero or negative leaves prepare unbounded.
	prepareBudget      time.Duration
	readyAssignedFlags []bool
	// parkedSeats are the pass's park verdicts (withParkedSeats).
	parkedSeats parkedSeats
	// assignedWorkStores is index-aligned with the assignedWorkBeads passed to
	// the same reconcile pass: the store each row was read through. The
	// orphan-close tie-break releases through it instead of re-deriving an owner
	// from gc.routed_to, which names a work ledger a binding-resident row does
	// not live in. Nil or misaligned leaves that fallback in place.
	assignedWorkStores []beads.Store
	// warmClaimProbe, when set, enables the warm-bind claim nudge: it reports
	// whether a pool slot's newly-bound trigger bead is still unclaimed, resolved
	// through the city's residency contract (newWarmClaimTriggerResolver). Built by
	// the reconciler where the cached rig stores are in scope and consumed in
	// startPreparedStartCandidate's warm-reuse branch. Nil disables the nudge.
	warmClaimProbe warmClaimTriggerProbe
	// dispatchOptionSources are the reads a pool session launched before it
	// claims needs to apply its trigger bead's opt_* pins: the trigger read live
	// from the work leg that owns it (legsTriggerResolver), and a claimed-work
	// probe across every leg the session can claim from. The zero value reads the
	// session store only.
	dispatchOptionSources dispatchOptionSources
	// parkRefusedWork takes a work bead out of dispatch whose options refused a
	// start; nil parks nothing.
	parkRefusedWork func(*startRefusal) error
	// capacityGuard gates starts per serving endpoint. Nil leaves every
	// endpoint unguarded (legacy failure accounting).
	capacityGuard *endpointCapacityGuard
	// deferralMemo records the never-started creates this run deferred at a
	// start gate. Nil records nothing.
	deferralMemo *startDeferralMemo
	// deferralSeen is the never-started pending creates the run's planning
	// snapshot contained. Nil publishes nothing to the memo.
	deferralSeen map[string]struct{}
	// onDeathGate holds names whose on_death hook is queued or running;
	// their starts wait. Nil holds nothing.
	onDeathGate *onDeathGate
	// admittedStartLookup reads the in-process admitted-start registry for
	// dependency liveness (a synchronous caller passes it read-only). Nil on
	// an async pass derives it from asyncTracker.
	admittedStartLookup admittedStartLookup
}

type startExecutionOption func(*startExecutionOptions)

type taskWorkDirResolver func(startCandidate, *config.City) string

func withAsyncStartExecution() startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.async = true
	}
}

func withAsyncStartFollowUp(fn func()) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.asyncFollowUp = fn
	}
}

func withAsyncStartLimiter(limiter *asyncStartLimiter) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.asyncLimiter = limiter
	}
}

func withAsyncStartTracker(tracker *asyncStartTracker) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.asyncTracker = tracker
	}
}

// withAdmittedStartLookup passes the in-process admitted-start registry to a
// synchronous pass, whose own prepares run on its tick: its dependency checks
// still see the async starts the controller's tracker admitted. An async pass
// derives the lookup from its tracker when this is not given.
func withAdmittedStartLookup(lookup admittedStartLookup) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.admittedStartLookup = lookup
	}
}

func withAsyncDrainAckStopTracker(tracker *asyncStartTracker) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.asyncStopTracker = tracker
	}
}

// withMaxSessionAgeTracker installs the preemptive-restart tracker for
// this reconcile pass. Nil leaves preemptive restarts disabled.
func withMaxSessionAgeTracker(tr maxSessionAgeTracker) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.maxSessionAgeTr = tr
	}
}

// withAssignedWorkDeferTracker installs the consecutive same-bead
// assigned-work defer backstop for this reconcile pass. Nil leaves the
// backstop disabled (DecideIdleTimeout's AssignedWorkHas defer applies with
// no consecutive-defer limit).
func withAssignedWorkDeferTracker(tr assignedWorkDeferTracker) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.assignedWorkDeferTr = tr
	}
}

func withTaskWorkDirResolver(resolver taskWorkDirResolver) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.workDirResolver = resolver
	}
}

func withStartStabilityWaiter(waiter startStabilityWaiter) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.stabilityWaiter = waiter
	}
}

func withSessionStaleKeyDetectionWaiter(waiter sessionpkg.StaleKeyDetectionWaiter) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.sessionStaleKeyDetectionWaiter = waiter
	}
}

func resolveStartStabilityWaiter(waiter startStabilityWaiter) startStabilityWaiter {
	if waiter == nil {
		return waitForStartStability
	}
	return waiter
}

// withWarmClaimProbe installs the warm-bind claim-nudge probe for this reconcile
// pass. Nil (or the option omitted) leaves the warm-bind claim nudge disabled.
func withWarmClaimProbe(probe warmClaimTriggerProbe) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.warmClaimProbe = probe
	}
}

// withTriggerBeadResolver installs the residency-correct trigger-bead reader the
// start path uses to apply a pool session's trigger-bead opt_* pins at launch.
// Nil (or the option omitted) reads only a same-store trigger from the session store.
func withTriggerBeadResolver(resolve warmClaimTriggerResolver) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.dispatchOptionSources.trigger = resolve
	}
}

// withNamedStampResolver installs the reader of a named session's trigger stamp
// check (legsNamedStampResolver). Nil (or the option omitted) reads the session
// store.
func withNamedStampResolver(resolve warmClaimTriggerResolver) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.dispatchOptionSources.namedStamp = resolve
	}
}

// withClaimedWorkProbe installs the claimed-work probe: a session launches with
// the opt_* pins of the work it has claimed on any leg, not with its trigger
// bead's. Nil (or the option omitted) consults the session store only.
func withClaimedWorkProbe(probe claimedWorkProbe) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.dispatchOptionSources.claimedWork = probe
	}
}

// withRefusedWorkParker installs what takes a work bead out of dispatch whose
// options refused a start (WorkLegs.parkRefusedWork). Nil (or the option omitted)
// parks nothing: the start is refused again, at the pace of repeated failures.
func withRefusedWorkParker(park func(*startRefusal) error) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.parkRefusedWork = park
	}
}

// withEndpointCapacityGuard installs the per-endpoint capacity breaker for
// this reconcile pass. Nil (or the option omitted) leaves endpoints unguarded.
func withEndpointCapacityGuard(guard *endpointCapacityGuard) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.capacityGuard = guard
	}
}

// withOnDeathGate installs the on_death start interlock for this reconcile
// pass. Nil (or the option omitted) defers nothing.
func withOnDeathGate(gate *onDeathGate) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.onDeathGate = gate
	}
}

// withPrepareBudget caps the cumulative time one planner call spends in
// prepareStartCandidateForCity on the planner goroutine itself: its
// synchronous preparation. An async pass prepares on its start goroutines and
// neither charges nor consults the budget. Zero or negative (or the option
// omitted) leaves prepare unbounded.
func withPrepareBudget(d time.Duration) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.prepareBudget = d
	}
}

// withDeferSessionClosesOnBoot defers the per-session orphan/failed-create
// session-bead closes for this reconcile pass (gastownhall/gascity#3288). Used
// only on the synchronous boot reconcile so readiness does not wait on the
// per-session wisp-tier work probe; the first steady-state tick performs them.
func withDeferSessionClosesOnBoot() startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.deferSessionClosesOnBoot = true
	}
}

// withReadyAssignedFlags installs the per-bead wake-demand readiness slice,
// index-aligned with the assignedWorkBeads passed to the same reconcile pass
// and resolved from DesiredStateResult.ReadyAssigned. The awake bridge uses it
// to set AwakeWorkBead.Ready from the store's deps gate rather than guessing
// from status, so a blocked open bead does not hold its session awake. Nil
// leaves every open assigned bead non-ready.
func withReadyAssignedFlags(readyAssignedFlags []bool) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.readyAssignedFlags = readyAssignedFlags
	}
}

// withParkedSeats hands the reconciler the pass's park verdicts (parkSeats),
// decided by the caller over its whole assigned-work read and readiness: the
// pool-free branch holds a parked seat instead of stranding it. Without it
// the reconciler parks nothing.
func withParkedSeats(parked parkedSeats) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.parkedSeats = parked
	}
}

// withAssignedWorkStores installs the index-aligned snapshot stores for this
// reconcile pass: the legs the census read each assignedWorkBeads row through.
// The orphan-close tie-break releases a held claim through the leg that read it,
// because gc.routed_to names a work ledger that on a split city no longer holds
// the row (ga-b0o6a). The slice must be exactly as long as the assignedWorkBeads
// passed to the same pass; anything else is ignored in favor of the routed
// fallback. Nil (or the option omitted) leaves the fallback in place.
func withAssignedWorkStores(assignedWorkStores []beads.Store) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.assignedWorkStores = assignedWorkStores
	}
}

type asyncStartTracker struct {
	mu       sync.Mutex
	wg       sync.WaitGroup
	stopping bool
	// launched counts the async start goroutines running now (goStart), for
	// a provider swap's wait (waitLaunchedStarts).
	launched         int
	drainAckStopKeys sync.Map
	// startNames maps the runtime name of each admitted start that has not
	// finished to its admission's token (markStartInFlight): an admitted
	// async start may not have PreWoken yet, so dependency liveness reads
	// this registry until its in-flight marker exists (startInFlight).
	startNames sync.Map
	// admitted counts the starts handed out by start and not yet finished, for
	// busy. It is read without mu, from the controller's tick.
	admitted atomic.Int64
	// holdMu guards preparationHolds, which maps the bead ID of each session
	// whose async preparation failed to the time its hold ends
	// (holdFailedPreparation): until then an async pass does not admit it
	// (preparationHeldUntil).
	holdMu           sync.Mutex
	preparationHolds map[string]time.Time
}

func (t *asyncStartTracker) start() (func(), bool) {
	if t == nil {
		return func() {}, true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopping {
		return nil, false
	}
	t.wg.Add(1)
	t.admitted.Add(1)
	var once sync.Once
	return func() {
		once.Do(func() {
			t.admitted.Add(-1)
			t.wg.Done()
		})
	}, true
}

// busy reports whether any start handed out by start (an async session start
// or drain-ack stop) has not finished. It is a non-blocking read, unlike wait.
func (t *asyncStartTracker) busy() bool {
	return t != nil && t.admitted.Load() > 0
}

// markStartInFlight records that an admitted start is preparing or running
// under name, so dependency liveness (startInFlight) can see a start that has
// not PreWoken yet — its in-flight marker does not exist until PreWake. The
// returned func removes this admission's record and nothing else: a start
// unmarks late (a start that ran once its commit returns or its bound gives
// up on it, before its follow-up pass; any other when it counts done), so a
// later admission of the same name may already have replaced the record, and
// that admission's record must survive the earlier start's unmark. The
// returned func is idempotent.
func (t *asyncStartTracker) markStartInFlight(name string) func() {
	if t == nil {
		return func() {}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return func() {}
	}
	token := new(admittedStartToken)
	t.startNames.Store(name, token)
	return func() { t.startNames.CompareAndDelete(name, token) }
}

// admittedStartToken identifies one admission's record in
// asyncStartTracker.startNames. Each admission allocates its own, so pointer
// identity tells the admissions of one name apart.
type admittedStartToken struct{ _ byte }

// startInFlight reports whether an admitted start is preparing or running
// under name. A nil tracker holds nothing.
func (t *asyncStartTracker) startInFlight(name string) bool {
	if t == nil {
		return false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	_, ok := t.startNames.Load(name)
	return ok
}

// asyncPrepareFailureHold is how long a session whose async preparation
// failed is held out of async admission: one patrol interval, the cadence the
// patrol retries a start at. The failure requests a follow-up pass, which the
// controller runs at once; the hold keeps that pass from admitting the failed
// start again, so it runs the candidates behind it instead.
func asyncPrepareFailureHold(cfg *config.City) time.Duration {
	if cfg == nil {
		var daemon config.DaemonConfig
		return daemon.PatrolIntervalDuration()
	}
	return cfg.Daemon.PatrolIntervalDuration()
}

// holdFailedPreparation holds the session with bead ID id out of async
// admission until until, because its async preparation failed, and forgets
// the holds that ended by now. It reports whether it recorded the hold: a nil
// tracker or an empty id records none.
func (t *asyncStartTracker) holdFailedPreparation(id string, now, until time.Time) bool {
	id = strings.TrimSpace(id)
	if t == nil || id == "" {
		return false
	}
	t.holdMu.Lock()
	defer t.holdMu.Unlock()
	for heldID, end := range t.preparationHolds {
		if !now.Before(end) {
			delete(t.preparationHolds, heldID)
		}
	}
	if t.preparationHolds == nil {
		t.preparationHolds = make(map[string]time.Time)
	}
	t.preparationHolds[id] = until
	return true
}

// preparationHeldUntil reports whether the session with bead ID id is held out
// of async admission at now (holdFailedPreparation), and when the hold ends. A
// hold that has ended is forgotten. A nil tracker holds nothing.
func (t *asyncStartTracker) preparationHeldUntil(id string, now time.Time) (time.Time, bool) {
	if t == nil {
		return time.Time{}, false
	}
	id = strings.TrimSpace(id)
	t.holdMu.Lock()
	defer t.holdMu.Unlock()
	until, ok := t.preparationHolds[id]
	if !ok {
		return time.Time{}, false
	}
	if !now.Before(until) {
		delete(t.preparationHolds, id)
		return time.Time{}, false
	}
	return until, true
}

// deferHeldAsyncStart defers candidate when its session is held out of async
// admission because its last async preparation failed less than a hold ago
// (asyncPrepareFailureHold): it logs and traces the deferral and reports
// true. The deferral happens before any slot, lease, ticket, wake, breaker
// accounting or write, and records no start-gate deferral: the hold is the
// candidate's own state.
func deferHeldAsyncStart(tracker *asyncStartTracker, candidate startCandidate, now time.Time, wave int, cfg *config.City, stderr io.Writer, trace *sessionReconcilerTraceCycle) bool {
	until, held := tracker.preparationHeldUntil(candidate.info.ID, now)
	if !held {
		return false
	}
	logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), string(TraceOutcomeDeferredByPrepareFailure), time.Time{}, time.Time{}, nil)
	if trace != nil {
		trace.RecordDecision(TraceSiteLifecycleStartRun, TraceReasonPrepareFailureHold, TraceOutcomeDeferredByPrepareFailure, candidate.tp.TemplateName, candidate.name(), traceRecordPayload{
			"held_until": until.UTC().Format(time.RFC3339Nano),
		})
	}
	return true
}

func (t *asyncStartTracker) startDrainAckStop(key string) (func(), bool) {
	if t == nil {
		return func() {}, true
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return t.start()
	}
	if _, loaded := t.drainAckStopKeys.LoadOrStore(key, struct{}{}); loaded {
		return nil, false
	}
	done, ok := t.start()
	if !ok {
		t.drainAckStopKeys.Delete(key)
		return nil, false
	}
	return func() {
		t.drainAckStopKeys.Delete(key)
		done()
	}, true
}

func (t *asyncStartTracker) wait(timeout time.Duration) bool {
	return t.waitUntil(timeout, nil)
}

func (t *asyncStartTracker) waitUntil(timeout time.Duration, shouldStop func() bool) bool {
	if t == nil {
		return true
	}
	t.mu.Lock()
	t.stopping = true
	t.mu.Unlock()
	if shouldStop == nil && timeout < 0 {
		t.wg.Wait()
		return true
	}
	if shouldStop != nil && shouldStop() {
		return false
	}
	done := make(chan struct{})
	go func() {
		t.wg.Wait()
		close(done)
	}()
	if timeout == 0 {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
	if shouldStop == nil {
		select {
		case <-done:
			return true
		case <-time.After(timeout):
			return false
		}
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	if timeout < 0 {
		for {
			select {
			case <-done:
				return true
			case <-ticker.C:
				if shouldStop() {
					return false
				}
			}
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-done:
			return true
		case <-timer.C:
			return false
		case <-ticker.C:
			if shouldStop() {
				return false
			}
		}
	}
}

// admittedStartLookup reports whether an admitted async start is preparing or
// running under the session name. Dependency liveness consults it before the
// runtime liveness probe, so a dependent waits for a dependency whose start
// was admitted but has not PreWoken yet (its in-flight marker does not exist
// until PreWake). The registry is in-process: a start another host admitted
// stays visible only through its marker.
type admittedStartLookup func(sessionName string) bool

// inFlight is admittedStartLookup's nil-safe read.
func (l admittedStartLookup) inFlight(name string) bool {
	return l != nil && l(name)
}

// asyncAdmittedStart is one async start the pass has admitted — slot
// reserved, runtime lease taken, capacity ticket held, restart recorded — and
// handed to its own goroutine before preparation: the goroutine prepares it
// off the reconciler tick and runs it to its commit.
type asyncAdmittedStart struct {
	// candidate carries the admission's runtime lease (candidate.lease) and
	// the row identity preparation re-reads.
	candidate startCandidate
	// ticket is the endpoint capacity admission; preparation hands it to the
	// prepared start, and undoPrepared returns it when preparation fails.
	ticket *capacityTicket
	// finishPreparation transfers the breaker record to the prepared start.
	finishPreparation func(*preparedStart)
	undoRestart       func()
	// undoPrepared settles a skipped, deferred or failed preparation and
	// releases this admission. Call it at most once.
	undoPrepared func(err error, phases ...startPhaseTimings)
	// drop releases the admission — ticket, lease, slot, done count — logging
	// outcome ("" logs nothing) with the phases it is given, and writing
	// nothing else. undoPrepared ends by calling it; the pass calls it for
	// starts whose goroutine never launched. The slot release is shared with
	// the goroutine's own release through a once, so no path can double-free
	// the slot.
	drop func(outcome string, err error, phases ...startPhaseTimings)
	// release gives back the start's async slot. It does no store I/O, so the
	// start goroutine can run it whatever state the store is in.
	release func()
	// unmark removes the admission from the tracker's admitted-start registry
	// (markStartInFlight); nil when the admission took no runtime lease. done
	// removes it as well, for a start that ends before provider Start; a start
	// that ran calls unmark before it requests its follow-up pass, so that
	// pass reads the committed start, not an admitted one.
	unmark  func()
	done    func()
	tracker *asyncStartTracker // counts the start's goroutine; nil counts nothing
}

type stopTarget struct {
	sessionID string
	name      string
	template  string
	// agentName is the stable agent identity (pool instance name or qualified
	// agent name) used for the gc.agent.stops.total metric label. It is kept
	// separate from subject (the event subject) because the metric must never
	// fall back to the sanitized runtime session name, whereas subject may.
	agentName   string
	subject     string
	order       int
	resolved    bool
	poolManaged bool
}

// lifecycleCorrelationID returns the identifier subscribers use to
// correlate a SessionLifecyclePayload back to a session bead. Targets
// constructed without a store (or whose session bead was already
// retired before stop) can have an empty sessionID; the session_name
// (stored in name) is always populated by the caller and is itself a
// stable identifier that ResolveSessionID can resolve to a bead via
// metadata.session_name. Returning the empty string here would violate
// the SessionLifecyclePayload.SessionID "always present" contract — see
// internal/api/event_payloads.go's docstring.
// NOTE: when used as an event's SessionID (session.stopped), the t.name
// fallback can be a non-opaque session NAME (uppercase allowed). That is
// intentional and safe: the export's safeRef gate DROPS a non-opaque value
// rather than emit it — do not "fix" the gate assuming this is always an
// opaque id.
func (t stopTarget) lifecycleCorrelationID() string {
	if t.sessionID != "" {
		return t.sessionID
	}
	return t.name
}

type stopResult struct {
	target   stopTarget
	err      error
	outcome  string
	started  time.Time
	finished time.Time
}

// logLifecycleOutcome writes one structured "session lifecycle" line.
// The trailing variadic phases parameter is honored when exactly one
// startPhaseTimings is passed (more than one is a programmer error and
// is silently ignored). Existing callers that don't care about phases
// pass none.
func logLifecycleOutcome(
	w io.Writer,
	op string,
	wave int,
	name, template, outcome string,
	started, finished time.Time,
	err error,
	phases ...startPhaseTimings,
) {
	if w == nil {
		return
	}
	msg := fmt.Sprintf("session lifecycle: op=%s wave=%d session=%s template=%s outcome=%s", op, wave, name, template, outcome)
	if !started.IsZero() && !finished.IsZero() {
		msg += fmt.Sprintf(" duration=%s", finished.Sub(started).Round(time.Millisecond))
	}
	if len(phases) == 1 {
		msg += phases[0].formatLog()
	}
	if err != nil {
		msg += fmt.Sprintf(" err=%s", formatLifecycleError(err))
	}
	fmt.Fprintln(w, msg) //nolint:errcheck // best-effort diagnostics
}

func formatLifecycleError(err error) string {
	if err == nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), "\n", "\\n")
}

func logLifecycleWave(w io.Writer, op string, wave int, started time.Time, count int) {
	if w == nil || count <= 1 {
		return
	}
	duration := time.Since(started).Round(time.Millisecond)
	fmt.Fprintf(w, "session lifecycle: op=%s wave=%d candidates=%d duration=%s\n", //nolint:errcheck // best-effort diagnostics
		op, wave, count, duration)
}

func dependencyTemplateWaveOrder(templatesInOrder []string, deps map[string][]string) (map[string]int, bool) {
	if len(templatesInOrder) == 0 {
		return map[string]int{}, true
	}
	present := make(map[string]bool, len(templatesInOrder))
	indegree := make(map[string]int, len(templatesInOrder))
	dependents := make(map[string][]string, len(templatesInOrder))
	emitted := make(map[string]bool, len(templatesInOrder))
	for _, template := range templatesInOrder {
		present[template] = true
	}
	for _, template := range templatesInOrder {
		for _, dep := range deps[template] {
			if !present[dep] {
				continue
			}
			indegree[template]++
			dependents[dep] = append(dependents[dep], template)
		}
	}
	waveByTemplate := make(map[string]int, len(templatesInOrder))
	emittedCount := 0
	wave := 0
	for emittedCount < len(templatesInOrder) {
		var ready []string
		for _, template := range templatesInOrder {
			if emitted[template] {
				continue
			}
			if indegree[template] == 0 {
				ready = append(ready, template)
			}
		}
		if len(ready) == 0 {
			return nil, false
		}
		for _, template := range ready {
			emitted[template] = true
			waveByTemplate[template] = wave
			emittedCount++
			for _, dependent := range dependents[template] {
				indegree[dependent]--
			}
		}
		wave++
	}
	return waveByTemplate, true
}

func strictSerialWaveOrder[T any](items []T) map[int]int {
	result := make(map[int]int, len(items))
	for i := range items {
		result[i] = i
	}
	return result
}

func dependencyTemplateAlive(
	template string,
	cfg *config.City,
	desiredState map[string]TemplateParams,
	sp runtime.Provider,
	cityName string,
	store beads.Store,
	clk clock.Clock,
	pass *dependencyProbePass,
) bool {
	if cfg == nil || template == "" {
		return false
	}
	cfgAgent := findAgentByTemplate(cfg, template)
	if cfgAgent == nil {
		return false
	}
	// probeAlive asks, at most once per pass, whether a dependency session is
	// alive: by the id of its one open bead, bounded, under the session's key.
	var list listOpenSessions
	if store != nil {
		list = func() ([]sessionpkg.Info, error) { return loadOpenSessionInfos(store) }
	}
	probeAlive := func(name string, processNames []string) bool {
		return pass.sessionAlive(list, name, func(target string) (bool, error) {
			obs, err := workerObserveSessionTargetWithRuntimeHintsWithConfig(pass.cityPath, store, sp, cfg, target, processNames)
			return obs.Alive, err
		})
	}
	if isMultiSessionCfgAgent(cfgAgent) {
		for name, tp := range desiredState {
			if tp.TemplateName != template {
				continue
			}
			if pass.admitted.inFlight(name) || dependencySessionStartInFlight(store, name, cfg, clk, pass) {
				continue
			}
			if probeAlive(name, tp.Hints.ProcessNames) {
				return true
			}
		}
	}
	sessionName := lookupSessionNameOrLegacy(store, cityName, template, cfg.Workspace.SessionTemplate)
	if pass.admitted.inFlight(sessionName) || dependencySessionStartInFlight(store, sessionName, cfg, clk, pass) {
		return false
	}
	depTP := desiredState[sessionName]
	return probeAlive(sessionName, depTP.Hints.ProcessNames)
}

// dependencySessionStartInFlight reports whether a create of sessionName is
// still in flight. The open sessions are listed once per pass (the first check
// of the pass pays for it); a list error stays fail-safe and answers true
// (still starting).
func dependencySessionStartInFlight(store beads.Store, sessionName string, cfg *config.City, clk clock.Clock, pass *dependencyProbePass) bool {
	var startupTimeout time.Duration
	if cfg != nil {
		startupTimeout = cfg.Session.StartupTimeoutDuration()
	}
	var list listOpenSessions
	if store != nil {
		list = func() ([]sessionpkg.Info, error) { return loadOpenSessionInfos(store) }
	}
	return pass.startInFlight(list, sessionName, startupTimeout, clk)
}

func isSessionBead(session beads.Bead) bool {
	if session.Type == sessionBeadType {
		return true
	}
	for _, label := range session.Labels {
		if label == sessionBeadLabel {
			return true
		}
	}
	return false
}

func candidateWaveOrder(
	candidates []startCandidate,
	cfg *config.City,
	desiredState map[string]TemplateParams,
	sp runtime.Provider,
	cityName string,
	store beads.Store,
	clk clock.Clock,
	pass *dependencyProbePass,
) (map[int]int, bool) {
	if len(candidates) == 0 {
		return map[int]int{}, true
	}
	var templatesInOrder []string
	templateSeen := make(map[string]bool)
	candidateTemplates := make(map[string]bool)
	resolvedTemplates := make([]string, len(candidates))
	for idx, candidate := range candidates {
		template := candidate.logicalTemplate(cfg)
		resolvedTemplates[idx] = template
		candidateTemplates[template] = true
		if !templateSeen[template] {
			templateSeen[template] = true
			templatesInOrder = append(templatesInOrder, template)
		}
	}
	filteredDeps := make(map[string][]string)
	for _, template := range templatesInOrder {
		cfgAgent := findAgentByTemplate(cfg, template)
		if cfgAgent == nil {
			continue
		}
		for _, dep := range cfgAgent.DependsOn {
			if dependencyTemplateAlive(dep, cfg, desiredState, sp, cityName, store, clk, pass) {
				continue
			}
			if candidateTemplates[dep] {
				filteredDeps[template] = append(filteredDeps[template], dep)
			}
		}
	}
	templateWave, ok := dependencyTemplateWaveOrder(templatesInOrder, filteredDeps)
	if !ok {
		return strictSerialWaveOrder(candidates), false
	}
	candidateWave := make(map[int]int, len(candidates))
	for idx := range candidates {
		wave, ok := templateWave[resolvedTemplates[idx]]
		if !ok {
			continue
		}
		candidateWave[idx] = wave
	}
	return candidateWave, true
}

func prepareStartCandidate(
	candidate startCandidate,
	cfg *config.City,
	store beads.Store,
	clk clock.Clock,
) (*preparedStart, error) {
	prepared, _, err := prepareStartCandidateForCity(candidate, "", "", cfg, nil, store, clk, io.Discard, nil, dispatchOptionSources{})
	return prepared, err
}

// tickSessionLockWait bounds how long the tick goroutine waits for one
// session's mutation lock at the start gate, the pending-create rollback and
// pending-create recovery. A session whose lock is still held after it is
// skipped for this tick and retried on the next, so one slow holder cannot
// stall the loop for every other session.
const tickSessionLockWait = 250 * time.Millisecond

// tickSessionLockContext returns the context that bounds one tick-side wait
// for a session mutation lock: ctx cut off after tickSessionLockWait. A nil ctx
// is treated as context.Background().
func tickSessionLockContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, tickSessionLockWait)
}

// startSessionLockBusy reports whether candidate's session mutation lock is
// still held by another goroutine after tickSessionLockWait. It decides only
// that: a free lock is released again at once, so the answer is a hint, and
// prepare's own bounded acquire stays the authority. Candidates without a
// session bead or front door are never busy, and an acquire failing for any
// other reason is left for prepare to report.
func startSessionLockBusy(ctx context.Context, candidate startCandidate, sessFront *sessionpkg.Store) bool {
	id := strings.TrimSpace(candidate.info.ID)
	if id == "" || sessFront == nil {
		return false
	}
	lockCtx, cancel := tickSessionLockContext(ctx)
	defer cancel()
	err := sessionpkg.WithSessionMutationLockContext(lockCtx, id, func() error { return nil })
	return errors.Is(err, sessionpkg.ErrSessionMutationBusy)
}

// errStartUserHeld refuses a legacy start whose locked re-read shows an
// operator's user hold (sleep_intent=user-hold).
var errStartUserHeld = errors.New("an operator holds the session (user-hold); start skipped")

// errStartCandidateDeferred means preparation could not safely establish
// whether the runtime belongs to this row. Like a start-time unavailable
// observation, it is a retryable deferral rather than a failed restart.
var errStartCandidateDeferred = errors.New("session start preparation deferred")

// errStartCandidateReusePriorIdentity signals that a live runtime still has
// the incarnation this attempt replaced during PreWake. The caller commits
// successful reuse while restoring the complete prior input fence.
var errStartCandidateReusePriorIdentity = errors.New("live runtime retains prior session identity")

var errStartRuntimeIdentityUnavailable = errors.New("start runtime identity unavailable")

// plannerStartProbeBound caps pre-wake liveness and identity reads so a slow
// runtime cannot hold the mutation lock for the full observation window.
var plannerStartProbeBound = 3 * time.Second

// unansweredBoundedObservation reports that a bounded observation produced no
// answer, either because its context ended or the same key was already
// outstanding.
func unansweredBoundedObservation(err error) bool {
	return errors.Is(err, worker.ErrObservationUnanswered) || errors.Is(err, worker.ErrObservationOutstanding)
}

func startResultRequiresStoreOnlyCommit(result startResult) bool {
	// Every planner check after a result must use this predicate before making
	// any provider call by session name. Deferred commits remain store-only too.
	return result.abandoned || result.startBoundaryLivenessUnanswered || result.storeOnly
}

func startRuntimeIdentityUnavailable(reason string, identity pendingCreateIdentity) error {
	err := fmt.Errorf("%w: %s: %w", errStartRuntimeIdentityUnavailable, reason, runtime.ErrRuntimeUnavailable)
	if identity.unansweredErr != nil {
		err = fmt.Errorf("%w: %w", err, identity.unansweredErr)
	}
	return err
}

// prepareStartCandidateForCity prepares a start for candidate within the city at
// cityPath, timing its phases on clk for the start's trace record and lifecycle
// line. workDirResolver resolves the task work dir; dispatchSources read the
// session's trigger bead for opt_* pins when it holds no claimed work, and the
// zero value reads the session store only, for a same-store trigger stamp.
func prepareStartCandidateForCity(
	candidate startCandidate,
	cityPath string,
	cityName string,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	clk clock.Clock,
	stderr io.Writer,
	workDirResolver taskWorkDirResolver,
	dispatchSources dispatchOptionSources,
) (prepared *preparedStart, timings prepareTimings, err error) {
	entered := prepareClockNow(clk)
	defer func() {
		timings.Total = prepareElapsed(clk, entered)
		if prepared != nil {
			prepared.prepare = timings
		}
	}()
	var undo preWakeUndo
	runtimeAlreadyAlive := false
	preWakeLivenessUnanswered := false
	var preWakeLivenessUnansweredErr error
	if candidate.lease != nil && sp != nil {
		ctx, cancel := context.WithTimeout(context.Background(), plannerStartProbeBound)
		running, alive, err := observeRuntimeProviderLivenessBounded(ctx, cityPath, sp, candidate.name(), startCandidateProcessNames(candidate, cfg))
		cancel()
		if err != nil && !unansweredBoundedObservation(err) {
			return nil, timings, fmt.Errorf("%w: observing runtime %q before pre-wake: %w", errStartCandidateDeferred, candidate.name(), err)
		}
		preWakeLivenessUnanswered = unansweredBoundedObservation(err)
		if preWakeLivenessUnanswered {
			preWakeLivenessUnansweredErr = err
		}
		runtimeAlreadyAlive = err == nil && running && alive
	}
	if id := strings.TrimSpace(candidate.info.ID); id != "" && store != nil {
		// Bound the mutation lock wait on both paths. A busy lock
		// returns an error wrapping ErrSessionMutationBusy with nothing written.
		lockCtx, cancelLock := tickSessionLockContext(context.Background())
		defer cancelLock()
		if err := sessionpkg.WithSessionMutationLockContext(lockCtx, id, func() error {
			sessFront := sessionFrontDoor(store)
			// GENUINE store re-Get (WI-6 R4): the whole bead is reloaded through the
			// session front door AS Info (template_overrides can change out of band,
			// e.g. bd update; TestPrepareStartCandidateReloadsOverridesBeforeWake), so
			// the append-captured twin cannot be folded forward — it must be re-read.
			// GetPersistedResponse returns the Info directly (no raw-bead codec call in
			// this file): it wraps a load failure with "loading session %q" and rejects
			// a bead that is no longer a session (IsSessionBeadOrRepairable), the
			// documented front-door-Get delta from the former raw store.Get. This is
			// the SANCTIONED cross-goroutine freshness re-read, not a per-patch re-Get.
			current, persisted, err := sessFront.GetPersistedResponse(id)
			// The lock's wait is part of the re-read's cost.
			timings.record(preparePhaseLockGet, prepareElapsed(clk, entered))
			if err != nil {
				return err
			}
			// An operator's suspend that landed since the snapshot wins: the
			// controller never starts a row the operator holds.
			if sessionpkg.DispositionOfInfo(current).KeepsSlot() {
				return errStartUserHeld
			}
			if persisted.Status == "closed" {
				return fmt.Errorf("%w: %w", errPreWakeSuperseded, sessionpkg.ErrMintClosed)
			}
			if runtimeAlreadyAlive {
				identityCtx, identityCancel := context.WithTimeout(context.Background(), plannerStartProbeBound)
				identity := readPendingCreateIdentityBounded(identityCtx, cityPath, current, candidate.name(), sp)
				identityCancel()
				if identity.unansweredErr != nil {
					return fmt.Errorf("%w: %w", errStartCandidateDeferred,
						startRuntimeIdentityUnavailable(fmt.Sprintf("live runtime %q identity is unverifiable", candidate.name()), identity))
				}
				if identity.matchesExpectedInstanceToken() {
					// An already-live runtime must be attributed by its exact
					// instance token before it can be nudged or committed. Reuse it
					// without PreWake; the success commit below still converges its
					// lifecycle and configuration metadata.
					candidate.info = current
					candidate.reuseExistingRuntime = true
					return nil
				}
				if identity.attribution() == pendingCreateRuntimeUnknown {
					return fmt.Errorf("%w: live runtime %q identity is unverifiable: %s", errStartCandidateDeferred, candidate.name(), strings.Join(identity.failed, "; "))
				}
				if !current.PendingCreateClaim {
					return fmt.Errorf("%w: live runtime %q does not carry this session incarnation", errStartCandidateDeferred, candidate.name())
				}
				// Let a pending create reach the start boundary. Its explicit
				// ErrSessionExists guard records the collision and rolls the create
				// back without nudging or stopping a foreign live runtime.
			}
			// preWakeCommit persists its PreWakePatch through the front door and returns
			// the batch; folding it onto the freshly re-read Info keeps the twin
			// byte-coherent with the persisted state without a second Get. It shares
			// preWakeCommit's error contract: a failed re-read already returned above,
			// so the twin is never folded from a stale/rejected bead.
			preWakeBegin := prepareClockNow(clk)
			inc, fold, err := preWakeCommitUnder(current, sessFront, clk, candidate.lease)
			timings.record(preparePhasePreWake, prepareElapsed(clk, preWakeBegin))
			if err != nil {
				return err
			}
			candidate.inc = inc
			undo = newPreWakeUndo(current, persisted.Metadata, fold)
			candidate.info = current.ApplyPatch(fold)
			return nil
		}); err != nil {
			return nil, timings, err
		}
	} else {
		preWakeBegin := prepareClockNow(clk)
		_, _, fold, err := preWakeCommit(candidate.info, sessionFrontDoor(store), clk)
		timings.record(preparePhasePreWake, prepareElapsed(clk, preWakeBegin))
		if err != nil {
			return nil, timings, err
		}
		candidate.info = candidate.info.ApplyPatch(fold)
	}
	if store != nil && refreshesNamedStartCandidate(candidate, cfg) {
		namedSnapshotBegin := prepareClockNow(clk)
		candidate = refreshConfiguredNamedStartCandidate(candidate, cityPath, cityName, cfg, sp, store, dispatchSources.namedStamp, clk, stderr)
		timings.record(preparePhaseNamedSnapshot, prepareElapsed(clk, namedSnapshotBegin))
	}
	// buildPreparedStart folds its own post-append mutations (stale-resume clears,
	// session_key / instance_token mints) onto candidate.info at their write sites, so
	// the returned prepared.candidate.info stays coherent with the store WITHOUT a
	// second re-Get. The post-prep reads (session_key at runPreparedStartCandidate;
	// recordWakeFailure's session_key/started_config_hash) read that folded twin. The
	// partial-Info second return is only load-bearing for recoverRunningPendingCreate's
	// abort residue; here the prepared already carries it, so it is discarded.
	buildBegin := prepareClockNow(clk)
	prepared, _, err = buildPreparedStartWithWorkDirResolver(candidate, cityPath, cfg, store, workDirResolver, dispatchSources)
	timings.record(preparePhaseBuild, prepareElapsed(clk, buildBegin))
	if prepared != nil {
		prepared.preWakeLivenessUnanswered = preWakeLivenessUnanswered
		prepared.preWakeLivenessUnansweredErr = preWakeLivenessUnansweredErr
		if undo.written != nil {
			undo.token = prepared.candidate.info.InstanceToken
			prepared.preWakeUndo = undo
		}
	}
	return prepared, timings, err
}

// prepareElapsed is the time since from on the preparation clock. A clock
// that moved backwards reads as no time.
func prepareElapsed(clk clock.Clock, from time.Time) time.Duration {
	return max(0, prepareClockNow(clk).Sub(from))
}

// prepareClockNow reads the clock a preparation is timed and charged on: the
// reconciler clock, or the wall clock when none is configured.
func prepareClockNow(clk clock.Clock) time.Time {
	if clk == nil {
		return time.Now()
	}
	return clk.Now()
}

// refreshesNamedStartCandidate reports whether
// refreshConfiguredNamedStartCandidate, given a store, re-resolves candidate
// from a session snapshot: a persisted configured named session with a config.
func refreshesNamedStartCandidate(candidate startCandidate, cfg *config.City) bool {
	return strings.TrimSpace(candidate.info.ID) != "" && cfg != nil && isNamedSessionInfo(candidate.info)
}

func refreshConfiguredNamedStartCandidate(
	candidate startCandidate,
	cityPath string,
	cityName string,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	trigger warmClaimTriggerResolver,
	clk clock.Clock,
	stderr io.Writer,
) startCandidate {
	if store == nil || !refreshesNamedStartCandidate(candidate, cfg) {
		return candidate
	}
	if cityName == "" {
		cityName = config.EffectiveCityName(cfg, "")
	}
	snapshot, err := loadSessionBeadSnapshot(store)
	if err != nil {
		if stderr != nil {
			fmt.Fprintf(stderr, "session reconciler: refreshing named session start %s: listing sessions: %v\n", candidate.name(), err) //nolint:errcheck
		}
		return candidate
	}
	refreshed, refreshedInfo, err := resolvePreservedConfiguredNamedSessionTemplate(cityPath, cityName, cfg, sp, store, trigger, snapshot.OpenInfos(), candidate.info, clk, stderr)
	if err != nil {
		if stderr != nil {
			fmt.Fprintf(stderr, "session reconciler: refreshing named session start %s: %v\n", candidate.name(), err) //nolint:errcheck
		}
		candidate.info = refreshedInfo // the bind may have cleared the stamp durably before the resolve failed
		return candidate
	}
	candidate.tp = refreshed
	// Fold the resolver's Info too, not just the params: the resolve may have
	// durably cleared a stale trigger stamp (bindNamedSessionTriggerBead,
	// gascity#4373), and buildPreparedStartWithWorkDirResolver re-derives the
	// launch env from candidate.info via sessionDemandSpawnEnv. Keeping the
	// pre-call Info here would mark the seat starting on the clearing tick
	// demand-spawned for the stamp the clear just removed.
	candidate.info = refreshedInfo
	return candidate
}

// startCandidateProcessNames returns the best available configured process
// hints before the full named-session refresh runs. The first liveness check
// happens before that refresh, so fall back to the configured template's hints
// when the planner snapshot has not carried them yet.
func startCandidateProcessNames(candidate startCandidate, cfg *config.City) []string {
	if len(candidate.tp.Hints.ProcessNames) != 0 || cfg == nil {
		return candidate.tp.Hints.ProcessNames
	}
	if agent := findAgentByTemplate(cfg, candidate.logicalTemplate(cfg)); agent != nil {
		return agent.ProcessNames
	}
	return nil
}

func buildPreparedStart(
	candidate startCandidate,
	cfg *config.City,
	store beads.Store,
) (*preparedStart, sessionpkg.Info, error) {
	return buildPreparedStartWithWorkDirResolver(candidate, "", cfg, store, nil, dispatchOptionSources{})
}

// buildPreparedStartWithWorkDirResolver builds the prepared start for a candidate,
// persisting a few start-prep mutations (stale-resume clear, session_key /
// instance_token mints) through the session front door and folding each onto the
// local candidate.info the moment it lands. It returns that (possibly partially
// folded) Info as the SECOND value on EVERY path — success and error alike — because
// each persisted mutation is folded immediately after the persist succeeds (an error
// returns before its fold), so the returned Info is byte-coherent with the store even
// on an abort partway through. recoverRunningPendingCreate's abort path folds
// pendingCreateResidueFold from this store-coherent Info so its infoByID snapshot
// matches the persisted state (WI-6 R4: the former raw-bead mirror carried this
// coherence). dispatchSources read the session's trigger bead for opt_* pins when
// no claimed in-progress work exists; the zero value reads the session store
// only, for a same-store trigger stamp.
func buildPreparedStartWithWorkDirResolver(
	candidate startCandidate,
	cityPath string,
	cfg *config.City,
	store beads.Store,
	workDirResolver taskWorkDirResolver,
	dispatchSources dispatchOptionSources,
) (*preparedStart, sessionpkg.Info, error) {
	return buildPreparedStartWithTranscript(candidate, cityPath, cfg, store, workDirResolver, dispatchSources, nil)
}

// buildPreparedStartWithTranscript is buildPreparedStartWithWorkDirResolver
// with the v2 start effect's transcript option (S-1): nil for legacy. When
// set, it is the transcript state of the candidate's session_key, which the
// effect probed, cleared and filled in its PreWake CAS (CONTRACT v5 S1), so
// the helper neither probes, clears nor mints the key, and folds the
// concrete-pool work_dir repair in memory only: it writes nothing.
func buildPreparedStartWithTranscript(
	candidate startCandidate,
	cityPath string,
	cfg *config.City,
	store beads.Store,
	workDirResolver taskWorkDirResolver,
	dispatchSources dispatchOptionSources,
	transcript *sessTranscriptState,
) (*preparedStart, sessionpkg.Info, error) {
	if tp, swapped := templateParamsForSession(candidate.tp, candidate.info); swapped {
		log.Printf("session %q keeps its recorded ACP transport; template %q now resolves the CLI transport; run \"gc session close %s\" to recreate it",
			candidate.name(), tp.TemplateName, candidate.name())
		candidate.tp = tp
	}
	tp := candidate.tp
	agentCfg, delivery, err := templateParamsToConfigWithDelivery(tp)
	if err != nil {
		return nil, candidate.info, err
	}

	// Apply template_overrides from bead metadata. These are per-session
	// schema option overrides (e.g., {"model":"opus","effort":"high"}) that
	// override the agent's default CLI flags for specific options.
	// The defaults they leave alone stay on the command line; one that an
	// override replaces does not.
	sessionOverrides, err := parseSessionTemplateOverridesForLaunch(candidate.info)
	if err != nil {
		return nil, candidate.info, &startRefusal{seat: candidate.info, err: err}
	}
	if err := applySchemaOptionOverridesForLaunch(&agentCfg, &tp, candidate.info.ID, sessionOverrides); err != nil {
		return nil, candidate.info, &startRefusal{seat: candidate.info, err: err}
	}
	agentCfg.PermissionRestriction = tp.ResolvedProvider.WrittenRestriction(sessionOverrides)

	coreHash := runtime.CoreFingerprint(agentCfg)
	coreBreakdown := runtime.CoreFingerprintBreakdown(agentCfg)
	liveHash := runtime.LiveFingerprint(agentCfg)
	// Partition sub-hashes (B2): a launch-only change relaunches the agent in
	// the warm box instead of re-provisioning. Computed over the same durable
	// agentCfg as coreHash — BEFORE the one-shot dispatch overrides below — so
	// they stay consistent with the started_config_hash the reconciler compares.
	provisionHash := runtime.ProvisionFingerprint(agentCfg)
	prePolicyProvisionHash := runtime.PrePolicyProvisionFingerprint(agentCfg)
	launchHash := runtime.LaunchFingerprint(agentCfg)
	prePolicyLaunchHash := runtime.PrePolicyLaunchFingerprint(agentCfg)

	// Work beads may carry one-shot provider option overrides as opt_<key>
	// metadata, where <key> is an OptionsSchema key such as "model" or
	// "effort". The source is the session's claimed in-progress work, or —
	// when it holds none, as a pool slot spawned on unassigned demand does —
	// its trigger bead. Apply them after core/live hash calculation because
	// they are dispatch inputs from the current work bead, not durable session
	// config. Explicit session template_overrides still win per key. A runtime
	// that already runs keeps the options it was launched with.
	workPermissions := candidate.info.WorkPermissions
	if !candidate.reuseExistingRuntime && !dispatchSources.adopts {
		work, err := resolveDispatchOptionOverrides(candidate, cityPath, cfg, store, tp.ResolvedProvider, sessionOverrides, dispatchSources)
		if err != nil {
			return nil, candidate.info, err
		}
		if len(work.values) > 0 {
			launchOverrides := maps.Clone(work.values)
			maps.Copy(launchOverrides, sessionOverrides)
			agentCfg.Command = tp.Command
			if err := applySchemaOptionOverridesForLaunch(&agentCfg, &tp, candidate.info.ID, launchOverrides); err != nil {
				// Each of its beads could be launched alone, so none is at fault.
				return nil, candidate.info, &startRefusal{seat: candidate.info, err: fmt.Errorf("options of the work it has claimed: %w", err)}
			}
			agentCfg.PermissionRestriction = tp.ResolvedProvider.WrittenRestriction(launchOverrides)
		}
		// Recorded before the launch, for the starts that read no work
		// (session.WithWorkPermissions). A v2 effect writes them itself.
		workPermissions = sessionpkg.EncodeWorkPermissions(work.permissions)
		if transcript == nil && workPermissions != candidate.info.WorkPermissions {
			if store != nil && candidate.info.ID != "" {
				if err := sessionFrontDoor(store).SetMarker(candidate.info.ID, sessionpkg.WorkPermissionsMetadataKey, workPermissions); err != nil {
					return nil, candidate.info, fmt.Errorf("storing the permission options of its work: %w", err)
				}
			}
			candidate.info = candidate.info.ApplyPatch(sessionpkg.MetadataPatch{sessionpkg.WorkPermissionsMetadataKey: workPermissions})
		}
	}

	preOverrideWorkDir := agentCfg.WorkDir
	repairStore := store
	if transcript != nil {
		repairStore = nil
	}
	if _, err := repairConcretePoolTemplateWorkDirOverride(&candidate, cityPath, cfg, repairStore); err != nil {
		return nil, candidate.info, err
	}
	if wd := resolvePreparedTaskWorkDir(candidate, cityPath, cfg, store, workDirResolver, dispatchSources.trigger); wd != "" {
		agentCfg.WorkDir = wd
	} else if wd := preparedStartSessionWorkDir(candidate.info); wd != "" {
		agentCfg.WorkDir = resolveWorkDirAgainstCity(cityPath, wd)
	}
	if err := validateConcretePoolPreparedWorkDir(candidate, cityPath, cfg, agentCfg.WorkDir); err != nil {
		return nil, candidate.info, err
	}
	// The task work_dir override above can replace agentCfg.WorkDir after
	// template resolution already rendered PreStart commands (materialize-
	// skills, MCP projection) against the pre-override directory. Retarget
	// those already-rendered strings so scaffold staging lands next to the
	// session it actually launches into, not the directory templating assumed.
	agentCfg.PreStart = retargetPreStartWorkDir(agentCfg.PreStart, preOverrideWorkDir, agentCfg.WorkDir)
	// Pre-flight stale-resume guard: if the bead carries a session_key whose
	// keyed transcript is no longer on disk (provider session retention
	// disabled, manual cleanup, worktree rebuild), a resume would hard-fail
	// (e.g. claude's "No conversation found") and the pane would die ~2s after
	// spawn. Post-start observation can miss the death (tmux state cache TTL
	// race), so the bead stays asleep and every subsequent wake re-fires the
	// same broken command. Clear the stale key here so the regen block below
	// mints a fresh one and resolveSessionCommand uses --session-id (which
	// creates a new conversation) instead of --resume (which can't).
	//
	// The "is the keyed transcript present" decision is delegated to the
	// transcript layer so each provider keeps its own resumability rules; for
	// providers whose resume state we cannot probe on disk (codex/gemini/...)
	// the probe reports !probeable and we leave their metadata untouched.
	// transcriptState carries the same probe result forward to the firstStart
	// classification below, so the disk is read once per launch.
	transcriptState := sessTranscriptUnknown
	transcriptRoots := launchTranscriptRoots(cfg, tp)
	conversationReset, resumed := false, false
	if transcript != nil {
		transcriptState = *transcript
	} else if sk := strings.TrimSpace(candidate.info.SessionKey); sk != "" && agentCfg.WorkDir != "" {
		provider := sessionTranscriptProvider(tp.ResolvedProvider, candidate.info)
		present, probeable := staleResumeKeyProbe(transcriptRoots, provider, agentCfg.WorkDir, sk)
		if probeable {
			if present {
				transcriptState = sessTranscriptPresent
			} else {
				transcriptState = sessTranscriptAbsent
			}
		}
		// Only a committed key is stale: a key with no started_config_hash
		// was allocated for a start that has not committed yet (CreateSession,
		// or a first start that failed) and has no transcript until that start
		// writes one, so it is kept and launched with --session-id. The probe
		// still runs for it, since firstStart reads its result. A provider with
		// no session_id_flag would resume any key it is handed, so its key is
		// still cleared (staleResumeKeyClears).
		if probeable && !present && staleResumeKeyClears(candidate.info, tp.ResolvedProvider) {
			var sessFront *sessionpkg.Store
			if store != nil {
				sessFront = sessionFrontDoor(store)
			}
			// Fold the stale-resume clear onto the typed twin (WI-6 W5): the batch
			// folds byte-coherently onto candidate.info (session_key /
			// started_config_hash / continuation_reset_pending are all in
			// Info.ApplyPatch's switch), so no re-Get is needed for the post-prep
			// reads (session_key at runPreparedStartCandidate; recordWakeFailure).
			conversationReset = sessionpkg.HasStartedManualConversation(candidate.info) // read before the clear empties the key
			candidate.info = candidate.info.ApplyPatch(clearStaleResumeKeyMetadata(candidate.info.ID, sessFront))
		}
	}
	if transcript == nil && candidate.info.SessionKey == "" && tp.ResolvedProvider != nil && tp.ResolvedProvider.SessionIDFlag != "" {
		sessionKey, err := sessionpkg.GenerateSessionKey()
		if err != nil {
			return nil, candidate.info, fmt.Errorf("generating session key: %w", err)
		}
		if store != nil && candidate.info.ID != "" {
			if err := sessionFrontDoor(store).SetMarker(candidate.info.ID, "session_key", sessionKey); err != nil {
				return nil, candidate.info, fmt.Errorf("storing session key: %w", err)
			}
		}
		// Fold the mint onto the typed twin so the stale-key death detection at
		// runPreparedStartCandidate (info.SessionKey != "") sees the minted key.
		candidate.info = candidate.info.ApplyPatch(sessionpkg.MetadataPatch{"session_key": sessionKey})
		// A key minted right here has no conversation behind it yet, whichever
		// way the probe above went for the key it replaced.
		transcriptState = sessTranscriptAbsent
	}
	// firstStart classification routes through the level-triggered converge core
	// (deriveFirstStart), fed the transcript probe taken above. Passing a real
	// state (rather than sessTranscriptUnknown) activates both crash-loop
	// branches: hash-present + transcript-absent starts fresh (#3849), and
	// hash-absent + transcript-present resumes instead of replaying a
	// --session-id the provider will reject as already in use.
	firstStart := deriveFirstStart(candidate.info.StartedConfigHash, transcriptState)
	forceFresh := candidate.info.WakeMode == "fresh"
	// Fork-launch validation (fail loud, never silent fresh). A session carrying
	// gc.brain_parent_sid is a warm arm that must fork off a pre-built brain;
	// degrading it to a fresh start would mislabel it cold and invert the
	// experiment's headline metric.
	//
	// This deliberately runs AFTER the stale-resume guard and key-mint above, so
	// it validates against the same firstStart that resolveSessionCommand will see
	// below. The guard's clearStaleResumeKeyMetadata wipes started_config_hash when
	// a forked child's own keyed transcript has gone stale on a later wake, which
	// flips firstStart back to true. Validating earlier (against the pre-recovery
	// firstStart) would let that recovered launch reach the fork branch unchecked:
	// it would re-fork off the brain — or, on an unsupported provider, silently
	// fall through to a fresh (cold-equivalent) session — without re-running the
	// provider, parent-staleness, and wake_mode gates. A later-wake + own-key-stale
	// recovery therefore re-forks off the brain when the parent is present, and
	// fails loud (parent gone / unsupported provider / wake_mode=fresh) rather than
	// ever mislabeling a cold run as warm.
	parentSID := strings.TrimSpace(candidate.info.BrainParentSID)
	if parentSID != "" {
		parentStale := false
		if firstStart && !forceFresh && tp.ResolvedProvider != nil && agentCfg.WorkDir != "" {
			provider := sessionTranscriptProvider(tp.ResolvedProvider, candidate.info)
			if present, probeable := staleResumeKeyProbe(transcriptRoots, provider, agentCfg.WorkDir, parentSID); probeable && !present {
				parentStale = true
			}
		}
		if err := validateForkLaunch(parentSID, tp.ResolvedProvider, firstStart, forceFresh, parentStale); err != nil {
			return nil, candidate.info, err
		}
	}
	agentCfg.FreshCommand = agentCfg.Command
	if sk := candidate.info.SessionKey; sk != "" && tp.ResolvedProvider != nil && !tp.IsACP {
		agentCfg.Command = resolveSessionCommand(agentCfg.Command, sk, parentSID, tp.ResolvedProvider, firstStart, forceFresh)
		resumed = sessionCommandResumes(parentSID, tp.ResolvedProvider, firstStart, forceFresh)
	}
	hasResumeKey := strings.TrimSpace(candidate.info.SessionKey) != ""
	// S19 priming confirmation (write-only in Stage 2): a marker is stamped only
	// when the pure delivery decision holds AND this incarnation is a fresh
	// launch — the exact complement of the resume override below, which swaps in
	// resumeStartupPromptPlan and delivers nothing. Reading the env marker instead
	// would mis-stamp every resume (it is re-set to "1" for hook consumption).
	promptDelivered := delivery.Delivered && (firstStart || forceFresh || !hasResumeKey)
	// prompt_hash is the sha256 of the rendered startup TEMPLATE prompt (tp.Prompt)
	// only, computed here BEFORE the one-shot initial_message is appended to the
	// delivered payload below. The hash exists so a template/config change re-primes
	// the session (S19 Stage 4); a fresh re-launch re-renders tp.Prompt but never
	// replays the transient initial_message, so hashing the delivered bytes would
	// make the stored hash never match the re-derivation and re-prime forever.
	promptHash := sessionpkg.PromptHash(tp.Prompt)
	if !firstStart && !forceFresh && hasResumeKey {
		resumeStartupPromptPlan(tp.startupPromptSource()).applyTo(&agentCfg)
	}
	// Initial message: append to prompt on first start only, reusing the
	// overrides parsed once by parseSessionTemplateOverridesForLaunch above.
	// Schema overrides were already applied in the block above (before coreHash).
	// resolveSessionCommand only adds --resume/--session-id which are not schema
	// flags, so the overrides don't need to be re-applied.
	if msg, ok := sessionOverrides["initial_message"]; ok && msg != "" && (firstStart || forceFresh) {
		if (tp.ResolvedProvider != nil && tp.ResolvedProvider.PromptMode == "none") || initialMessageRidesStartupPrompt(tp.IsACP) {
			agentCfg.Nudge = appendInitialMessageToStartupNudge(agentCfg.Nudge, msg)
		} else {
			existing := ""
			if agentCfg.PromptSuffix != "" {
				parts := shellquote.Split(agentCfg.PromptSuffix)
				if len(parts) > 0 {
					existing = parts[0]
				}
			}
			if existing != "" {
				agentCfg.PromptSuffix = shellquote.Quote(existing + "\n\n---\n\nUser message:\n" + msg)
			} else {
				agentCfg.PromptSuffix = shellquote.Quote(msg)
			}
		}
	}
	generation, _ := strconv.Atoi(candidate.info.Generation)
	if generation <= 0 {
		generation = sessionpkg.DefaultGeneration
	}
	continuationEpoch, _ := strconv.Atoi(candidate.info.ContinuationEpoch)
	if continuationEpoch <= 0 {
		continuationEpoch = sessionpkg.DefaultContinuationEpoch
	}
	instanceToken := candidate.info.InstanceToken
	if instanceToken == "" {
		instanceToken = sessionpkg.NewInstanceToken()
		if err := sessionFrontDoor(store).SetMarker(candidate.info.ID, "instance_token", instanceToken); err != nil {
			return nil, candidate.info, err
		}
		// Fold the mint onto the typed twin so attributePendingCreateRuntime
		// (info.InstanceToken) matches persisted state. On the reconciler start-prep path
		// preWakeCommit already minted the token, so this only fires for the
		// recoverRunningPendingCreate / direct-call paths where it was empty.
		candidate.info = candidate.info.ApplyPatch(sessionpkg.MetadataPatch{"instance_token": instanceToken})
	}
	runtimeInfo := candidate.info
	runtimeInfo.SessionName = candidate.name()
	runtimeEnv := sessionpkg.RuntimeEnvWithSessionContext(
		runtimeInfo,
		generation,
		continuationEpoch,
		instanceToken,
	)
	agentCfg.Env = mergeEnv(agentCfg.Env, runtimeEnv)
	if gcProvider := sessionpkg.ProviderFamilyFromInfo(candidate.info, ""); gcProvider != "" {
		agentCfg.Env = mergeEnv(agentCfg.Env, map[string]string{"GC_PROVIDER": gcProvider})
	}
	if demandEnv := sessionDemandSpawnEnv(candidate.info); len(demandEnv) > 0 {
		agentCfg.Env = mergeEnv(agentCfg.Env, demandEnv)
	}
	agentCfg.Env = git.ApplySSHKeepaliveEnv(agentCfg.Env)
	agentCfg = runtime.SyncWorkDirEnv(agentCfg)
	return &preparedStart{
		candidate:              candidate,
		cfg:                    agentCfg,
		coreHash:               coreHash,
		coreBreakdown:          coreBreakdown,
		liveHash:               liveHash,
		provisionHash:          provisionHash,
		prePolicyProvisionHash: prePolicyProvisionHash,
		launchHash:             launchHash,
		prePolicyLaunchHash:    prePolicyLaunchHash,
		promptDelivered:        promptDelivered,
		promptHash:             promptHash,
		transcriptRoots:        transcriptRoots,
		conversationReset:      conversationReset,
		resumed:                resumed,
		workPermissions:        workPermissions,
	}, candidate.info, nil
}

// provisionMatches reports whether a stored provision hash is the prepared
// config's, as this binary or the v6 one computed it
// (runtime.ProvisionHashMatches): the box needs no rebuild.
func (p *preparedStart) provisionMatches(stored string) bool {
	return stored == p.provisionHash || stored == p.prePolicyProvisionHash
}

// launchMatches is provisionMatches for the launch half
// (runtime.LaunchHashMatches): the agent needs no relaunch.
func (p *preparedStart) launchMatches(stored string) bool {
	return stored == p.launchHash || stored == p.prePolicyLaunchHash
}

func preparedStartSessionWorkDir(info sessionpkg.Info) string {
	if wd := strings.TrimSpace(info.WorkDirCanonical); wd != "" {
		return wd
	}
	return strings.TrimSpace(info.WorkDir)
}

func repairConcretePoolTemplateWorkDirOverride(candidate *startCandidate, cityPath string, cfg *config.City, store beads.Store) (bool, error) {
	patch := concretePoolWorkDirRepairPatch(*candidate, cityPath, cfg)
	if len(patch) == 0 {
		return false, nil
	}
	if store == nil || strings.TrimSpace(candidate.info.ID) == "" {
		candidate.info = candidate.info.ApplyPatch(patch)
		return true, nil
	}
	info, err := sessionFrontDoor(store).UpdateMetadataInfo(candidate.info, patch)
	if err != nil {
		return false, fmt.Errorf("repairing concrete pool work_dir for %s: %w", candidate.name(), err)
	}
	candidate.info = info
	return true, nil
}

// concretePoolWorkDirRepairPatch is the work_dir repair of a concrete pool
// session still pointing at its template's directory: empty when nothing
// needs repair. The v2 start effect folds it into its PreWake CAS.
func concretePoolWorkDirRepairPatch(candidate startCandidate, cityPath string, cfg *config.City) sessionpkg.MetadataPatch {
	templateDir, concreteDir, ok := concretePoolTemplateWorkDirs(candidate, cityPath, cfg)
	if !ok {
		return nil
	}
	patch := sessionpkg.MetadataPatch{}
	canonical := resolveWorkDirAgainstCity(cityPath, candidate.info.WorkDirCanonical)
	legacy := resolveWorkDirAgainstCity(cityPath, candidate.info.WorkDir)
	if samePreparedWorkDirPath(canonical, templateDir) || (strings.TrimSpace(canonical) == "" && samePreparedWorkDirPath(legacy, templateDir)) {
		patch[beadmeta.WorkDirMetadataKey] = concreteDir
	}
	if samePreparedWorkDirPath(legacy, templateDir) {
		patch[beadmeta.LegacyWorkDirMetadataKey] = concreteDir
	}
	return patch
}

func validateConcretePoolPreparedWorkDir(candidate startCandidate, cityPath string, cfg *config.City, workDir string) error {
	templateDir, concreteDir, ok := concretePoolTemplateWorkDirs(candidate, cityPath, cfg)
	if !ok || strings.TrimSpace(workDir) == "" {
		return nil
	}
	resolved := resolveWorkDirAgainstCity(cityPath, workDir)
	if !samePreparedWorkDirPath(resolved, templateDir) {
		return nil
	}
	return fmt.Errorf("pool session %s for concrete alias %s resolved template work_dir %q; want concrete work_dir %q",
		candidate.name(), concretePoolPreparedIdentity(candidate, cfg), templateDir, concreteDir)
}

func concretePoolTemplateWorkDirs(candidate startCandidate, cityPath string, cfg *config.City) (templateDir, concreteDir string, ok bool) {
	if cfg == nil || candidate.info.ManualSession || candidate.tp.ManualSession || !isPoolManagedSessionInfo(candidate.info) {
		return "", "", false
	}
	template := strings.TrimSpace(candidate.logicalTemplate(cfg))
	if template == "" {
		return "", "", false
	}
	cfgAgent := findAgentByTemplate(cfg, template)
	if cfgAgent == nil || !cfgAgent.SupportsMultipleSessions() || cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return "", "", false
	}
	concreteIdentity := concretePoolPreparedIdentity(candidate, cfg)
	if concreteIdentity == "" || concreteIdentity == template {
		return "", "", false
	}
	concreteDir = resolveWorkDirAgainstCity(cityPath, candidate.tp.WorkDir)
	if concreteDir == "" {
		if resolved, err := workdirutil.ResolveWorkDirPathStrict(cityPath, preparedStartCityName(cityPath, cfg), concreteIdentity, *cfgAgent, cfg.Rigs); err == nil {
			concreteDir = resolved
		}
	}
	if concreteDir == "" {
		return "", "", false
	}
	templateDir, err := workdirutil.ResolveWorkDirPathStrict(cityPath, preparedStartCityName(cityPath, cfg), template, *cfgAgent, cfg.Rigs)
	if err != nil || templateDir == "" || samePreparedWorkDirPath(templateDir, concreteDir) {
		return "", "", false
	}
	return templateDir, concreteDir, true
}

func concretePoolPreparedIdentity(candidate startCandidate, cfg *config.City) string {
	if identity := strings.TrimSpace(candidate.tp.InstanceName); identity != "" {
		return identity
	}
	if identity := strings.TrimSpace(candidate.info.CanonicalInstanceNameMetadata); identity != "" {
		return identity
	}
	template := strings.TrimSpace(candidate.logicalTemplate(cfg))
	cfgAgent := findAgentByTemplate(cfg, template)
	if cfgAgent == nil {
		return ""
	}
	_, identity := canonicalSessionIdentityWithConfigInfo(cfg, cfgAgent, candidate.info)
	if identity != "" && identity != template {
		return identity
	}
	return normalizeSessionBeadQualifiedName(cfgAgent, sessionBeadAgentNameInfo(candidate.info))
}

func preparedStartCityName(cityPath string, cfg *config.City) string {
	fallback := ""
	if strings.TrimSpace(cityPath) != "" {
		fallback = filepath.Base(filepath.Clean(cityPath))
	}
	return config.EffectiveCityName(cfg, fallback)
}

func samePreparedWorkDirPath(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	return samePath(a, b)
}

// sessionDemandSpawnEnv is the launch env a row's trigger stamp contributes:
// the presence-only marker GC_SPAWN_ORIGIN=demand when info carries a stamp,
// otherwise nil. It never exports the trigger id or its store ref. The stamp
// names the row the controller counted, not the bead the seat claims (the pool
// is pull), and a shell's copy is frozen at exec while the stamp keeps moving,
// so an id-shaped variable would be one ${…:-} away from closing a foreign
// bead (gastownhall/gascity#5738). A seat names its own bead through
// `gc hook current --id-only`.
func sessionDemandSpawnEnv(info sessionpkg.Info) map[string]string {
	if strings.TrimSpace(info.TriggerBeadID) == "" {
		return nil
	}
	return map[string]string{"GC_SPAWN_ORIGIN": demandSpawnOriginValue}
}

// parseSessionTemplateOverridesForLaunch decodes the per-session template_overrides
// off the typed twin (Info.TemplateOverrides, verbatim) instead of re-projecting the
// raw bead. template_overrides is not mutated on the start-prep path, so the
// append-captured Info is coherent here. Overrides that cannot be read are an
// error: a launch without them could leave out a restriction.
func parseSessionTemplateOverridesForLaunch(info sessionpkg.Info) (map[string]string, error) {
	overrides, err := sessionpkg.ParseTemplateOverridesFromInfo(info)
	if err != nil {
		return nil, fmt.Errorf("session %s: reading template_overrides: %w", info.ID, err)
	}
	return overrides, nil
}

// applySchemaOptionOverridesForLaunch applies option overrides to the launch and
// resume commands. Overrides that cannot be applied are logged and left out,
// except that a launch may not go ahead without a permission setting somebody
// asked for: those are an error.
func applySchemaOptionOverridesForLaunch(agentCfg *runtime.Config, tp *TemplateParams, sessionID string, overrides map[string]string) error {
	if agentCfg == nil || tp == nil || len(overrides) == 0 {
		return nil
	}
	resolved := tp.ResolvedProvider
	if resolved == nil {
		return nil
	}
	if err := resolved.CheckPermissions(overrides); err != nil {
		return fmt.Errorf("session %s: applying option overrides: %w", sessionID, err)
	}
	if len(resolved.OptionsSchema) == 0 {
		return nil
	}
	launch, resolveErr := resolved.ApplyOptions(agentCfg.Command, tp.IsACP, overrides)
	if resolveErr != nil {
		log.Printf("WARNING: session %s: unhonored template option pin (%v); schema flags not applied", sessionID, resolveErr)
		return nil
	}
	agentCfg.Command = launch
	if command, err := config.BuildProviderResumeCommand(resolved, overrides); err == nil && strings.TrimSpace(command) != "" {
		dup := *resolved
		dup.ResumeCommand = command
		tp.ResolvedProvider = &dup
	}
	return nil
}

// trigger, when non-nil, is the residency-correct by-id reader the start path
// reads trigger beads through (withTriggerBeadResolver). store is the SESSIONS
// store: on a split city the trigger's drain source is a work bead on the work
// ledger, and the item step and its root are graph rows, so only the resolver
// reaches all three. Without one, store answers, as it always has on a
// single-store city.
func resolvePreparedTaskWorkDir(
	candidate startCandidate,
	cityPath string,
	cfg *config.City,
	store beads.Store,
	workDirResolver taskWorkDirResolver,
	trigger warmClaimTriggerResolver,
) string {
	// Prepared drain items only: the item step's copied metadata can still name
	// the launcher checkout before prepare-worktree runs. Deliberately NOT the
	// full resolveTaskBeadWorkDir chain — that would put the trigger bead ahead
	// of the snapshot resolver for every pool session.
	get := trigger
	if get == nil && store != nil {
		get = store.Get
	}
	if triggerID := strings.TrimSpace(candidate.info.TriggerBeadID); triggerID != "" && get != nil {
		if bead, err := get(triggerID); err == nil {
			if workDir := resolveDrainSourceWorkDirWith(cityPath, get, bead); workDir != "" {
				return workDir
			}
		}
	}
	if workDirResolver != nil {
		if workDir := workDirResolver(candidate, cfg); workDir != "" {
			return workDir
		}
	}
	return resolveTaskWorkDir(cityPath, store, taskWorkDirAssignees(candidate, cfg)...)
}

// generatedPreStartPrefixes are the exact command prefixes
// appendMaterializeSkillsPreStart and appendProjectMCPPreStart emit. Only a
// PreStart entry starting with one of these is eligible for retargeting —
// see retargetPreStartWorkDir.
var generatedPreStartPrefixes = []string{
	`"${GC_BIN:-gc}" internal materialize-skills `,
	`"${GC_BIN:-gc}" internal project-mcp `,
}

func isGeneratedPreStartCommand(cmd string) bool {
	for _, prefix := range generatedPreStartPrefixes {
		if strings.HasPrefix(cmd, prefix) {
			return true
		}
	}
	return false
}

// retargetPreStartWorkDir rewrites the engine-generated PreStart command
// strings rendered against oldWorkDir so they instead reference newWorkDir.
// A no-op when the task work_dir override left WorkDir unchanged, which is
// the common case.
//
// The generated materialize-skills and project-mcp PreStart commands embed the
// workdir as a shell-quoted token (see appendMaterializeSkillsPreStart and
// appendProjectMCPPreStart). Swap the shell-quoted old token for the
// shell-quoted new token so the rewritten `sh -c` command keeps valid POSIX
// quoting even when the resolved workdir contains spaces or shell
// metacharacters. Splicing the raw path in would break argument boundaries or
// open a command-substitution surface.
//
// Only entries matching generatedPreStartPrefixes are touched. A
// user-authored PreStart command that happens to contain the old workdir as
// a literal path (e.g. a rig root a worktree-setup script deliberately
// hardcodes, distinct from the per-session dir it's given via $GC_DIR) must
// never be rewritten — a literal path in config is an explicit user choice,
// and {{.WorkDir}} already exists for users who want the session dir.
func retargetPreStartWorkDir(preStart []string, oldWorkDir, newWorkDir string) []string {
	if oldWorkDir == "" || newWorkDir == "" || oldWorkDir == newWorkDir || len(preStart) == 0 {
		return preStart
	}
	oldToken := shellquote.Join([]string{oldWorkDir})
	newToken := shellquote.Join([]string{newWorkDir})
	retargeted := make([]string, len(preStart))
	for i, cmd := range preStart {
		if isGeneratedPreStartCommand(cmd) {
			retargeted[i] = strings.ReplaceAll(cmd, oldToken, newToken)
		} else {
			retargeted[i] = cmd
		}
	}
	return retargeted
}

// taskWorkDirAssignees lists the assignee identities whose in-progress work
// names the candidate's launch directory. The bare logical template is one of
// them, except for a concrete pool session of a template that also backs a
// configured named session: that bare name is the named session's identity, so
// its claim would hand the named session's directory to every pool instance.
func taskWorkDirAssignees(candidate startCandidate, cfg *config.City) []string {
	if strings.TrimSpace(candidate.info.ID) == "" {
		return nil
	}
	assignees := []string{
		candidate.info.ID,
		candidate.name(),
		strings.TrimSpace(candidate.info.Alias),
	}
	template := candidate.logicalTemplate(cfg)
	if isPoolManagedSessionInfo(candidate.info) && !isNamedSessionInfo(candidate.info) && config.FindNamedSession(cfg, template) != nil {
		return assignees
	}
	return append(assignees, template)
}

// The longest serial observation chain after the provider's startup budget is
// spent is pre-Start liveness, ErrStateSync recovery, post-start liveness,
// postStartDeathPane, the shared failure-probe budget and runtime binding on
// an attributed convergence. Keep one additional observation bound of slack
// above that maximum; retry/reuse paths are shorter once duplicate
// runtime-binding reads are removed.
const maxStartPathObservationBounds = 6

// waveDeadlineSlack is what a start wave may run past its startup timeout
// before the caller stops waiting for it. It strictly exceeds the longest
// serial chain (TestWaveDeadlineSlackOutgrowsEveryStartPathBound); it is a
// variable so tests can shrink it.
var waveDeadlineSlack = (maxStartPathObservationBounds + 1) * postStartObservationBound

// startRuntimeLeaseTTL covers the planner's preparation allowance and the
// complete start-wave deadline. Preparation is charged cumulatively across the
// planner call and starts are admitted in batches of at most
// defaultStartDependencyRecheckBatchSize; each admitted batch is prepared
// before its sync wave runs or async starts are enqueued. Reserve the default
// 60-second allowance even for direct callers that do not enable the planner's
// prepare-budget gate; a larger explicit budget takes precedence. This only
// lengthens the lease and does not change which starts the gate defers.
// RuntimeLeaseTTL supplies its ordinary margin; include the skew allowance it
// subtracts from SafeUntil so the full margin remains after the bounded
// preparation and wave window.
func startRuntimeLeaseTTL(startupTimeout, prepareBudget time.Duration) time.Duration {
	prepareWindow := max(defaultStartPrepareBudget, prepareBudget)
	workWindow := max(startupTimeout, 0) + prepareWindow + waveDeadlineSlack
	return sessionpkg.RuntimeLeaseTTL(workWindow + sessionpkg.RuntimeLeaseSkewAllowance)
}

// waveCtxGrace is how long a wave keeps waiting for in-flight starts after its
// ctx ends. A start that honors ctx reports its own canceled result inside it;
// one stuck in a call that takes no ctx is abandoned when it lapses. It is a
// variable so tests can shrink it.
var waveCtxGrace = time.Second

// executePreparedStartWaveForCity runs the prepared starts, at most
// maxParallel at a time, and returns one result per input, in input order.
//
// The wait is bounded. With startupTimeout > 0 the wave has a deadline of
// startupTimeout + waveDeadlineSlack from its start, and an ended ctx gives it
// waveCtxGrace more. When either lapses the wave stops waiting: every start
// that has not reported is returned as an abandoned deferral (abandoned set,
// TraceOutcomeDeferred, no error) and every start the wave had not yet
// launched is returned the same way and never launched. Abandoned goroutines
// keep running and write only to the wave's own slice, never to the returned
// one. A result that finished after the wave deadline is discarded; during
// caller-context grace, completed results keep their real outcomes and
// unanswered-observation markers even if caller cancellation races their done
// notification. Only starts the wave still waits for when its bound lapses are
// abandoned.
// startupTimeout <= 0 sets no deadline; ctx still ends the wait.
func executePreparedStartWaveForCity(
	ctx context.Context,
	prepared []preparedStart,
	cityPath string,
	sp runtime.Provider,
	store beads.Store,
	cfg *config.City,
	startupTimeout time.Duration,
	maxParallel int,
	options ...startExecutionOption,
) []startResult {
	if len(prepared) == 0 {
		return nil
	}
	if maxParallel <= 0 {
		maxParallel = 1
	}
	startOpts := startExecutionOptions{}
	for _, apply := range options {
		if apply != nil {
			apply(&startOpts)
		}
	}
	stabilityWaiter := resolveStartStabilityWaiter(startOpts.stabilityWaiter)
	waveStarted := time.Now()
	waveCtx := ctx
	if waveCtx == nil {
		waveCtx = context.Background()
	}
	var cancelWave context.CancelFunc
	var deadline <-chan time.Time
	var waveDeadlineAt time.Time
	if startupTimeout > 0 {
		waveDeadlineAt = waveStarted.Add(startupTimeout + waveDeadlineSlack)
		waveCtx, cancelWave = context.WithDeadline(waveCtx, waveDeadlineAt)
		timer := time.NewTimer(time.Until(waveDeadlineAt))
		defer timer.Stop()
		deadline = timer.C
	} else {
		waveCtx, cancelWave = context.WithCancel(waveCtx)
	}
	defer cancelWave()
	var ctxDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}
	var grace <-chan time.Time
	// armGrace turns the ctx ending into the grace window that bounds the
	// wait; the ctx case is disarmed so it fires once.
	armGrace := func() {
		ctxDone = nil
		grace = time.After(waveCtxGrace)
	}

	// started goroutines write results; the caller reads only out.
	results := make([]startResult, len(prepared))
	out := make([]startResult, len(prepared))
	finished := make([]bool, len(prepared))
	sem := make(chan struct{}, maxParallel)
	done := make(chan int, len(prepared))
	launched := 0
	gaveUp := false
launch:
	for i, item := range prepared {
		i, item := i, item
		select {
		case sem <- struct{}{}:
		default:
			for acquired := false; !acquired; {
				select {
				case sem <- struct{}{}:
					acquired = true
				case <-deadline:
					gaveUp = true
					break launch
				case <-ctxDone:
					armGrace()
				case <-grace:
					gaveUp = true
					break launch
				}
			}
		}
		launched++
		go func() {
			defer func() {
				<-sem
				done <- i
			}()
			watched, unwatch := watchStartLease(waveCtx, item)
			defer unwatch()
			results[i] = runPreparedStartCandidate(watched, item, cityPath, sp, store, cfg, startupTimeout, stabilityWaiter, startOpts.sessionStaleKeyDetectionWaiter, startOpts.warmClaimProbe)
		}()
	}
	received := 0
collect:
	for received < launched && !gaveUp {
		select {
		case i := <-done:
			if !waveDeadlineAt.IsZero() && results[i].finished.After(waveDeadlineAt) {
				break collect
			}
			out[i], finished[i] = results[i], true
			received++
		case <-deadline:
			break collect
		case <-ctxDone:
			armGrace()
		case <-grace:
			break collect
		}
	}
	// Reports already delivered are real results; take them before giving up.
	for drained := false; !drained && received < launched; {
		select {
		case i := <-done:
			if !waveDeadlineAt.IsZero() && results[i].finished.After(waveDeadlineAt) {
				continue
			}
			out[i], finished[i] = results[i], true
			received++
		default:
			drained = true
		}
	}
	abandonedAt := time.Now()
	for i := range out {
		if finished[i] {
			continue
		}
		restoreUnlaunchedIdentity := i >= launched && prepared[i].preWakeLivenessUnanswered && prepared[i].preWakeUndo.written != nil
		out[i] = startResult{
			prepared:                            prepared[i],
			outcome:                             TraceOutcomeDeferred,
			started:                             waveStarted,
			finished:                            abandonedAt,
			abandoned:                           true,
			providerStartMayHaveBeenCalled:      i < launched,
			restorePreWakeIdentity:              restoreUnlaunchedIdentity,
			restorePreWakeIdentityRequiresFence: restoreUnlaunchedIdentity,
			phases:                              startPhaseTimings{Prepare: prepared[i].prepare},
		}
	}
	return out
}

// startLeaseWatchEvery is how often a start reads that its runtime lease is
// still its own while its provider calls run; tests shorten it.
var startLeaseWatchEvery = 5 * time.Second

// watchStartLease runs a start's provider calls on its lease's Watch, so they
// stop once the record lapses or moves. A start without a record, or without
// a ctx, runs on ctx.
func watchStartLease(ctx context.Context, item preparedStart) (context.Context, func()) {
	if l := item.candidate.lease; ctx != nil && l != nil && l.Epoch() != 0 {
		if watched, cancel, err := l.Watch(ctx, startLeaseWatchEvery); err == nil {
			return watched, cancel
		}
	}
	return ctx, func() {}
}

func runPreparedStartCandidate(
	ctx context.Context,
	item preparedStart,
	cityPath string,
	sp runtime.Provider,
	store beads.Store,
	cfg *config.City,
	startupTimeout time.Duration,
	stabilityWaiter startStabilityWaiter,
	sessionStaleKeyDetectionWaiter sessionpkg.StaleKeyDetectionWaiter,
	warmClaim warmClaimTriggerProbe,
) (result startResult) {
	started := time.Now()
	result = startResult{
		prepared: item,
		started:  started,
		finished: started,
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			stack := debug.Stack()
			// The preparation's phases are known before the start runs, so
			// they survive a panic that loses the start's own.
			result = startResult{
				prepared: item,
				err:      fmt.Errorf("panic during start: %v\n%s", recovered, stack),
				outcome:  TraceOutcomePanicRecovered,
				started:  started,
				finished: time.Now(),
				phases:   startPhaseTimings{Prepare: item.prepare},
			}
		}
		result.finished = time.Now()
	}()
	var sessFront *sessionpkg.Store
	if store != nil {
		sessFront = sessionFrontDoor(store)
	}

	startCtx := ctx
	cancel := func() {}
	if startupTimeout > 0 {
		startCtx, cancel = context.WithTimeout(ctx, startupTimeout)
	}
	defer cancel()
	phases := startPhaseTimings{Prepare: item.prepare}
	startCallBegin := time.Now()
	startWitness, err := startPreparedStartCandidate(ctx, startCtx, item, cityPath, store, sp, cfg, &phases, sessionStaleKeyDetectionWaiter, warmClaim)
	startedFresh := startWitness == sessionpkg.StartRuntimeWitnessProviderStart
	startBoundaryErr := err
	startBoundaryUnavailable := errors.Is(startBoundaryErr, runtime.ErrRuntimeUnavailable)
	startBoundaryLivenessUnanswered := startWitness == sessionpkg.StartRuntimeWitnessUnknown &&
		unansweredBoundedObservation(startBoundaryErr) &&
		!errors.Is(startBoundaryErr, errStartRuntimeIdentityUnavailable)
	preStartUnanswered := item.preWakeLivenessUnanswered
	preStartUnansweredErr := item.preWakeLivenessUnansweredErr
	markPreStartUnanswered := func(err error) {
		if startWitness != sessionpkg.StartRuntimeWitnessProviderStart && unansweredBoundedObservation(err) {
			preStartUnanswered = true
			preStartUnansweredErr = errors.Join(preStartUnansweredErr, err)
		}
	}
	markPreStartUnanswered(startBoundaryErr)
	markPreStartIdentity := func(identity pendingCreateIdentity) {
		markPreStartUnanswered(identity.unansweredErr)
	}
	storeOnly := startWitness != sessionpkg.StartRuntimeWitnessProviderStart &&
		(preStartUnanswered || errors.Is(startBoundaryErr, errStartRuntimeIdentityUnavailable))
	startCtxErr := startCtx.Err()
	currentIdentityPositiveMatch := false
	// A startup nudge the runtime handed back (one held behind a dialog
	// under program_status = "on", row A20, or an un-welded exec launch's
	// first turn) is queued, never typed or failed.
	if qerr := queueStartupNudgeHandback(cityPath, cfg, sp, item.candidate.info, item.candidate.name(), item.cfg.Env[runtime.InstanceTokenEnv], err == nil, time.Now()); qerr != nil {
		log.Printf("gc start: %v", qerr)
	}
	// diedDuringStartup starts true when the provider/resume layer already
	// reported the death directly (runtime.ErrSessionDiedDuringStartup,
	// e.g. from the tmux adapter or from retryFreshStartAfterStaleKey's
	// decline in internal/session/chat.go when there is no session_key to
	// recover through) — see the startResult.diedDuringStartup doc comment.
	// The local post-start liveness check below can still independently set
	// it true for the other detection path; neither path ever resets it back
	// to false.
	diedDuringStartup := errors.Is(err, runtime.ErrSessionDiedDuringStartup)
	restorePreWakeIdentity := false
	restorePreWakeIdentityRequiresFence := false
	if errors.Is(err, runtime.ErrExistingSessionInitializing) && item.preWakeUndo.written != nil {
		// The provider's explicit existing-initializing response says it found
		// an already-created Pod and did not create this attempt's runtime. Its
		// configured environment can still identify the prior incarnation, so
		// keep that fence only when the token exactly matches the pre-PreWake
		// identity; otherwise leave the attempted identity in place.
		prior := item.candidate.info.ApplyPatch(sessionpkg.MetadataPatch{
			"generation":         item.preWakeUndo.before["generation"],
			"instance_token":     item.preWakeUndo.before["instance_token"],
			"continuation_epoch": item.preWakeUndo.before["continuation_epoch"],
		})
		identityCtx, cancelIdentity := startAttributionProbeContext(ctx)
		defer cancelIdentity()
		priorIdentity := readPendingCreateIdentityBounded(identityCtx, cityPath, prior, item.candidate.name(), sp)
		restorePreWakeIdentity = priorIdentity.unansweredErr == nil && priorIdentity.matchesExpectedInstanceToken()
	}
	if errors.Is(err, errStartCandidateReusePriorIdentity) {
		err = nil
		restorePreWakeIdentity = true
	}
	// A failed identity attribution is already the reason this result must be
	// store-only. Do not make another by-name provider call that could turn the
	// same unverifiable runtime into a commit decision.
	if !startedFresh && err != nil && !errors.Is(err, errStartRuntimeIdentityUnavailable) &&
		item.preWakeUndo.written != nil && errors.Is(err, runtime.ErrRuntimeUnavailable) {
		// The start boundary refused before calling the provider. Re-probe once
		// through the error-bearing seam; only a proven prior runtime (or a
		// confirmed absence) permits withdrawing PreWake. Unknown or foreign
		// state keeps the minted identity so a process that appeared meanwhile
		// cannot be fenced out.
		retryProbeCtx, cancelRetryProbe := startAttributionProbeContext(ctx)
		defer cancelRetryProbe()
		running, alive, observeErr := observeRuntimeProviderLivenessBounded(retryProbeCtx, cityPath, sp, item.candidate.name(), item.cfg.ProcessNames)
		markPreStartUnanswered(observeErr)
		storeOnly = storeOnly || startWitness != sessionpkg.StartRuntimeWitnessProviderStart && unansweredBoundedObservation(observeErr)
		if observeErr == nil {
			prior := item.candidate.info.ApplyPatch(sessionpkg.MetadataPatch{
				"generation":         item.preWakeUndo.before["generation"],
				"instance_token":     item.preWakeUndo.before["instance_token"],
				"continuation_epoch": item.preWakeUndo.before["continuation_epoch"],
			})
			priorIdentity := readPendingCreateIdentityBounded(retryProbeCtx, cityPath, prior, item.candidate.name(), sp)
			currentIdentity := readPendingCreateIdentityBounded(retryProbeCtx, cityPath, item.candidate.info, item.candidate.name(), sp)
			markPreStartIdentity(priorIdentity)
			markPreStartIdentity(currentIdentity)
			storeOnly = storeOnly || startWitness != sessionpkg.StartRuntimeWitnessProviderStart &&
				(unansweredBoundedObservation(priorIdentity.unansweredErr) || unansweredBoundedObservation(currentIdentity.unansweredErr))
			priorIdentityMatches := priorIdentity.unansweredErr == nil && priorIdentity.matchesExpectedInstanceToken()
			currentIdentityMatches := currentIdentity.unansweredErr == nil && currentIdentity.matchesExpectedInstanceToken()
			currentIdentityPositiveMatch = currentIdentityMatches
			switch {
			case running && alive && currentIdentityMatches:
				// A positive match for the minted identity takes precedence over a
				// prior-identity match from an earlier read. The still-held runtime
				// lease excludes another supported starter from creating that fence
				// before cleanup, but it cannot make a current positive observation
				// safe to roll back.
				err = nil
			case priorIdentityMatches:
				if running && alive {
					err = nil
					if !preStartUnanswered {
						deliverWarmReuseClaimNudge(ctx, sessFront, sp, cfg, prior, warmClaim)
					}
				}
				restorePreWakeIdentity = true
			}
		}
	}
	// Split start_call into provider.Start and the ErrStateSync recovery
	// branch (gc-9ha). The recovery branch hits the worker observation
	// API which can dominate start_call when the runtime is wedged.
	// state_sync_recovery only fires when err==ErrStateSync, so it stays
	// zero on the happy path.
	//
	// Every wait on the runtime from here on is held to a fixed
	// postStartObservationBound derived from ctx, not startCtx: startCtx is
	// often spent by now and the bound must not depend on what is left of it.
	// A runtime that does not answer in time reads as
	// runtime.ErrRuntimeUnavailable, so the start defers and gives up its slot
	// instead of holding it behind a call nothing can cancel.
	if err != nil && errors.Is(err, sessionpkg.ErrStateSync) {
		recoveryBegin := time.Now()
		obs, runningErr := workerObserveSessionTargetBounded(ctx, cityPath, store, sp, cfg, item.candidate.name(), item.cfg.ProcessNames)
		phases.StateSyncRecovery = time.Since(recoveryBegin)
		switch {
		case errors.Is(runningErr, runtime.ErrRuntimeUnavailable):
			err = fmt.Errorf("observing session %q after state-sync failure: %w", item.candidate.name(), runningErr)
		case runningErr == nil && runtimeObservationLive(obs):
			err = nil
		}
	}
	phases.StartCall = time.Since(startCallBegin)
	var sessionExistsObservation worker.LiveObservation
	var sessionExistsObservationErr error
	if err != nil && errors.Is(err, runtime.ErrSessionExists) && startCtxErr == nil && !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		collisionProbeCtx, cancelCollisionProbe := startAttributionProbeContext(ctx)
		defer cancelCollisionProbe()
		sessionExistsObservation, sessionExistsObservationErr = workerObserveSessionTargetBounded(collisionProbeCtx, cityPath, store, sp, cfg, item.candidate.name(), item.cfg.ProcessNames)
		markPreStartUnanswered(sessionExistsObservationErr)
		storeOnly = storeOnly || startWitness != sessionpkg.StartRuntimeWitnessProviderStart &&
			unansweredBoundedObservation(sessionExistsObservationErr)
		if sessionExistsObservationErr != nil {
			err = fmt.Errorf("observing session %q after start collision: %w: %w", item.candidate.name(), runtime.ErrRuntimeUnavailable, sessionExistsObservationErr)
		}
		if err != nil && sessionExistsObservationErr == nil && runtimeObservationLive(sessionExistsObservation) && item.preWakeUndo.written != nil {
			prior := item.candidate.info.ApplyPatch(sessionpkg.MetadataPatch{
				"generation":         item.preWakeUndo.before["generation"],
				"instance_token":     item.preWakeUndo.before["instance_token"],
				"continuation_epoch": item.preWakeUndo.before["continuation_epoch"],
			})
			priorIdentity := readPendingCreateIdentityBounded(collisionProbeCtx, cityPath, prior, item.candidate.name(), sp)
			markPreStartIdentity(priorIdentity)
			storeOnly = storeOnly || startWitness != sessionpkg.StartRuntimeWitnessProviderStart &&
				unansweredBoundedObservation(priorIdentity.unansweredErr)
			if priorIdentity.unansweredErr == nil && priorIdentity.matchesExpectedInstanceToken() {
				// Start found the same live incarnation that existed before
				// PreWake. Withdraw the complete mint in the successful commit.
				restorePreWakeIdentity = true
				err = nil
				if !preStartUnanswered {
					deliverWarmReuseClaimNudge(ctx, sessFront, sp, cfg, prior, warmClaim)
				}
			}
		}
		if err != nil && sessionExistsObservationErr == nil && runtimeObservationLive(sessionExistsObservation) && !restorePreWakeIdentity {
			currentIdentity := readPendingCreateIdentityBounded(collisionProbeCtx, cityPath, item.candidate.info, item.candidate.name(), sp)
			markPreStartIdentity(currentIdentity)
			storeOnly = storeOnly || startWitness != sessionpkg.StartRuntimeWitnessProviderStart &&
				unansweredBoundedObservation(currentIdentity.unansweredErr)
			switch {
			case currentIdentity.unansweredErr == nil && currentIdentity.matchesExpectedInstanceToken():
				err = nil
			case currentIdentity.attribution() == pendingCreateRuntimeUnknown:
				err = startRuntimeIdentityUnavailable(fmt.Sprintf("observing existing session %q identity", item.candidate.name()), currentIdentity)
			}
		}
	}
	// Stale session key detection: if the session was started
	// with a resume flag but dies immediately, the session key
	// likely references a conversation that no longer exists
	// (e.g., "No conversation found"). Report as a failure, with
	// the dead resume's pane for the resume backstop to read that
	// refusal from, so recordWakeFailure clears the key for the
	// next attempt.
	//
	// A start whose startup prompt rides the agent's first ACP
	// session/prompt (an ACP session on Windows; see
	// initialMessageRidesStartupPrompt) is gated the same way: an agent that
	// exits after session/new leaves the command wrapper that launched it
	// alive past Start, so the prompt write succeeds into the pipe and the
	// prompt would be lost behind a successful start. A Start that overran
	// startupTimeout skips that check: it is a startup timeout whether or not
	// the session lived.
	var diedPane string
	if startedFresh && err == nil && strings.TrimSpace(item.candidate.info.ID) != "" &&
		(item.candidate.info.SessionKey != "" ||
			(startCtxErr == nil && item.cfg.Nudge != "" && initialMessageRidesStartupPrompt(item.candidate.tp.IsACP))) {
		postStartBegin := time.Now()
		if stabilityWaiter(ctx, item.candidate.name()) {
			running := false
			alive := false
			if store == nil || strings.TrimSpace(item.candidate.info.ID) == "" {
				running, alive, err = observeRuntimeProviderLivenessBounded(ctx, cityPath, sp, item.candidate.name(), item.cfg.ProcessNames)
			} else {
				var obs worker.LiveObservation
				obs, err = workerObserveSessionTargetBounded(ctx, cityPath, store, sp, cfg, item.candidate.name(), item.cfg.ProcessNames)
				running = obs.Running
				alive = obs.Alive
			}
			if err != nil {
				err = fmt.Errorf("observing session %q after startup: %w", item.candidate.name(), err)
			} else if !running || !alive {
				err = fmt.Errorf("session %q died during startup", item.candidate.name())
				diedDuringStartup = true
				diedPane = postStartDeathPane(ctx, item, cityPath, sp, store, cfg)
			}
		}
		phases.PostStartObserve = time.Since(postStartBegin)
	}
	livenessUnavailable := errors.Is(err, runtime.ErrRuntimeUnavailable)
	if item.preWakeLivenessUnanswered && item.preWakeUndo.written != nil &&
		startWitness == sessionpkg.StartRuntimeWitnessUnknown && startBoundaryUnavailable &&
		!currentIdentityPositiveMatch {
		// The pre-PreWake probe could not answer, and the start-boundary probe
		// returned unavailable before the session layer decided whether to reuse
		// or call the provider. A later positive match for the minted identity
		// blocks T1 restoration even if an earlier read matched T1; the held
		// runtime-name lease excludes another supported starter from creating
		// that minted identity before the fenced cleanup. Later unanswered probes
		// do not establish this restoration case.
		restorePreWakeIdentity = true
		restorePreWakeIdentityRequiresFence = true
	}
	finished := time.Now()
	capacityRefused := !livenessUnavailable && runtime.IsProviderCapacity(err)
	rollbackPending := err != nil && !livenessUnavailable && shouldRollbackPendingCreateInfo(item.candidate.info)
	// The two probes that classify a failed start, the rate-limit screen peek
	// and the pending-create identity reads, share one startFailureProbeBudget.
	// A peek that does not answer reads as no screen. An identity read that does
	// not answer is unverifiable, so the attribution is unknown and the start
	// defers without a rollback.
	probeCtx, cancelProbes := ctx, func() {}
	if err != nil {
		probeCtx, cancelProbes = startAttributionProbeContext(ctx)
	}
	defer cancelProbes()
	// A capacity refusal never peeks for a rate-limit screen: the launcher
	// exited before the provider drew one, and the peek is a provider call.
	rateLimitScreen := err != nil && !livenessUnavailable && !capacityRefused && startupRateLimitScreenDetected(probeCtx, item, cityPath, sp, store, cfg)
	attribution := pendingCreateRuntimeForeign
	var identity pendingCreateIdentity
	if err != nil && rollbackPending && !rateLimitScreen {
		identity = readPendingCreateIdentityBounded(probeCtx, cityPath, item.candidate.info, item.candidate.name(), sp)
		markPreStartIdentity(identity)
		storeOnly = storeOnly || startWitness != sessionpkg.StartRuntimeWitnessProviderStart &&
			unansweredBoundedObservation(identity.unansweredErr)
		attribution = identity.attribution()
		if errors.Is(err, runtime.ErrSessionExists) {
			// Shared attribution intentionally keeps its historical ID/generation
			// compatibility rules. A pending create has a narrower convergence
			// gate: an occupied live runtime is ours only when its exact token
			// matches. A failed token read remains unknown and is left alone; a
			// stale identity stamp on a runtime that is no longer live cannot
			// converge the create either.
			if runtimeObservationLive(sessionExistsObservation) {
				attribution = pendingCreateCollisionAttribution(identity)
			} else if sessionExistsObservationErr == nil && attribution != pendingCreateRuntimeUnknown {
				attribution = pendingCreateRuntimeForeign
			}
		}
	}
	storeOnly = storeOnly || startWitness != sessionpkg.StartRuntimeWitnessProviderStart && preStartUnanswered
	if attribution == pendingCreateRuntimeOurs && !restorePreWakeIdentity && !storeOnly {
		item.runtimeBinding = startedRuntimeBinding(ctx, cityPath, sp, item.candidate.name())
		return startResult{
			prepared:            item,
			err:                 nil,
			outcome:             TraceOutcomeStartErrorConverged,
			started:             started,
			finished:            finished,
			rollbackPending:     false,
			providerStartCalled: startedFresh,
			diedDuringStartup:   diedDuringStartup,
			phases:              phases,
		}
	}
	var outcome TraceOutcomeCode
	var unattributedErr error
	switch {
	case errors.Is(err, runtime.ErrSessionInitializing):
		outcome = TraceOutcomeSessionInitializing
		err = nil
	case livenessUnavailable:
		outcome = TraceOutcomeDeferred
		err = nil
	case capacityRefused:
		outcome = TraceOutcomeCapacityRefused
	case attribution == pendingCreateRuntimeUnknown:
		// A runtime may be up under the name and its identity cannot be read,
		// so neither converge on it nor roll back the create (which stops a
		// row-owned runtime by name, releaseRowOwnedRuntime). The reconciler
		// re-attributes it next tick, or rolls back once it is gone. This case
		// stays ahead of the context arms: a timed-out start rolls back too.
		outcome = TraceOutcomeDeferred
		unattributedErr = unattributedStartError(err, identity)
		err = nil
		rollbackPending = false
	case attribution == pendingCreateRuntimeForeign && identity.otherEpochOfThisSession():
		// The name holds another incarnation of this session (#2081): the
		// rollback would stop it by name, killing in-flight work. Defer, as
		// for an unknown attribution; the reconciler holds the row while it
		// runs and rolls back once it is gone.
		outcome = TraceOutcomeDeferred
		unattributedErr = liveIncarnationStartError(err, item.candidate.info, identity)
		err = nil
		rollbackPending = false
	case startCtxErr == context.DeadlineExceeded && !restorePreWakeIdentity:
		outcome = TraceOutcomeDeadlineExceeded
		if err == nil {
			err = fmt.Errorf("session %q startup: %w", item.candidate.name(), context.DeadlineExceeded)
		}
	case startCtxErr == context.Canceled && !restorePreWakeIdentity:
		outcome = TraceOutcomeCanceled
		if err == nil {
			err = fmt.Errorf("session %q startup: %w", item.candidate.name(), context.Canceled)
		}
	case err == nil:
		outcome = TraceOutcomeSuccess
	case errors.Is(err, runtime.ErrSessionExists):
		switch {
		case sessionExistsObservationErr != nil || !runtimeObservationLive(sessionExistsObservation):
			outcome = TraceOutcomeProviderError
		case rollbackPending:
			outcome = TraceOutcomeSessionExists
		case item.preWakeUndo.written != nil:
			// Do not commit an occupied runtime whose identity does not match
			// either the attempt or the pre-PreWake incarnation. Keep this as a
			// retryable deferral until the owner can attribute it or it exits.
			outcome = TraceOutcomeDeferred
			unattributedErr = err
			err = nil
		default:
			// Legacy and runtime-only rows have no minted fence to protect. Keep
			// their established live-collision convergence behavior.
			outcome = TraceOutcomeSessionExists
			err = nil
		}
	default:
		outcome = TraceOutcomeProviderError
	}
	if storeOnly {
		if err != nil && unattributedErr == nil {
			unattributedErr = err
		}
		if preStartUnansweredErr != nil {
			unattributedErr = errors.Join(unattributedErr, fmt.Errorf("pre-start observation unanswered: %w", preStartUnansweredErr))
		}
		outcome = TraceOutcomeDeferred
		err = nil
		rollbackPending = false
		rateLimitScreen = false
	}
	if err == nil {
		rateLimitScreen = false
	}
	if outcome == TraceOutcomeSuccess || (err == nil && outcome == TraceOutcomeSessionExists) {
		item.runtimeBinding = startedRuntimeBinding(ctx, cityPath, sp, item.candidate.name())
	}
	return startResult{
		prepared:                            item,
		err:                                 err,
		outcome:                             outcome,
		started:                             started,
		finished:                            finished,
		rollbackPending:                     rollbackPending,
		rateLimitScreen:                     rateLimitScreen,
		providerStartCalled:                 startedFresh,
		diedDuringStartup:                   diedDuringStartup,
		diedPane:                            diedPane,
		unattributedErr:                     unattributedErr,
		provider:                            sp,
		restorePreWakeIdentity:              restorePreWakeIdentity,
		restorePreWakeIdentityRequiresFence: restorePreWakeIdentityRequiresFence,
		startBoundaryLivenessUnanswered:     startBoundaryLivenessUnanswered && outcome == TraceOutcomeDeferred,
		storeOnly:                           storeOnly,
		phases:                              phases,
	}
}

func startOutcomeDefersCommit(outcome TraceOutcomeCode) bool {
	return outcome == TraceOutcomeSessionInitializing || outcome == TraceOutcomeDeferred
}

func startResultRestoresPreWakeIdentity(result startResult) bool {
	// The restore flag carries positive evidence that the prior runtime still
	// owns the name. A wave-abandoned launched call may still have reached
	// Provider.Start before reporting, so that uncertainty blocks restoration.
	return result.restorePreWakeIdentity && !result.providerStartMayHaveBeenCalled
}

func startResultRequiresFencedIdentityRestore(result startResult) bool {
	return result.restorePreWakeIdentityRequiresFence && startResultRestoresPreWakeIdentity(result)
}

// restoreUnattemptedStartCircuitBreaker removes this attempt's restart record
// when its result is store-only, or it safely restores the prior incarnation,
// and the session layer never reached Provider.Start. A launched call
// abandoned by the wave may still have started the runtime, so it keeps its
// breaker record.
func restoreUnattemptedStartCircuitBreaker(result startResult, sessFront *sessionpkg.Store, stderr io.Writer) {
	if result.providerStartCalled || result.providerStartMayHaveBeenCalled ||
		(!startResultRequiresStoreOnlyCommit(result) && !startResultRestoresPreWakeIdentity(result)) {
		return
	}
	prepared := result.prepared
	if prepared.circuitBreaker == nil || prepared.circuitBreakerIdentity == "" {
		return
	}
	prepared.circuitBreaker.restoreEntrySnapshot(
		sessFront,
		prepared.candidate.lease,
		prepared.candidate.info.ID,
		prepared.circuitBreakerIdentity,
		prepared.circuitBreakerBefore,
		prepared.circuitBreakerRecordedAt,
		stderr,
	)
}

// appendInitialMessageToStartupNudge composes the startup nudge that carries
// msg (session.AppendInitialMessage): the session layer owns the composition,
// so a handed-back nudge is split by the same rule (session.SplitInitialMessage).
func appendInitialMessageToStartupNudge(nudge, msg string) string {
	return sessionpkg.AppendInitialMessage(nudge, msg)
}

func restartPromptNudge(prompt, nudge string) string {
	if strings.TrimSpace(prompt) == "" {
		return nudge
	}
	return prependStartupPromptToNudge(prompt, nudge)
}

// startupRateLimitScreenDetected reports whether the session's pane shows a
// provider rate-limit screen. The peek is held to ctx: a peek that does not
// answer in time is read as no screen.
func startupRateLimitScreenDetected(
	ctx context.Context,
	item preparedStart,
	cityPath string,
	sp runtime.Provider,
	store beads.Store,
	cfg *config.City,
) bool {
	if strings.TrimSpace(item.candidate.info.ID) == "" {
		return false
	}
	if cfg != nil && cfg.Session.Provider == "subprocess" {
		return false
	}
	lastWoke := item.candidate.info.LastWokeAt
	if lastWoke == "" {
		return false
	}
	if _, err := time.Parse(time.RFC3339, lastWoke); err != nil {
		return false
	}
	content, err := observeSessionBounded(ctx, cityPath, item.candidate.name(), func() (string, error) {
		return workerSessionTargetPeekWithConfig(
			cityPath,
			store,
			sp,
			cfg,
			item.candidate.name(),
			rateLimitPeekLines,
			item.cfg.ProcessNames,
		)
	})
	return err == nil && runtime.ContainsProviderRateLimitScreen(content)
}

// postStartDeathPane is the last pane output of a resume launch the post-start
// liveness check found dead, redacted against the launch's secrets as the
// runtime's own startup-failure capture is. A provider that refused the resume
// says so there. The peek is held to postStartObservationBound; one that fails
// or does not answer reads empty, so the death counts instead of resetting.
func postStartDeathPane(
	ctx context.Context,
	item preparedStart,
	cityPath string,
	sp runtime.Provider,
	store beads.Store,
	cfg *config.City,
) string {
	if !item.resumed {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, postStartObservationBound)
	defer cancel()
	pane, err := observeSessionBounded(ctx, cityPath, item.candidate.name(), func() (string, error) {
		return workerSessionTargetPeekWithConfig(cityPath, store, sp, cfg, item.candidate.name(), rateLimitPeekLines, item.cfg.ProcessNames)
	})
	if err != nil {
		return ""
	}
	return runtime.RedactSecrets(pane, runtime.SetupCommandSecrets(item.cfg.Env))
}

// errPreparePanicked wraps a panic recovered from an admitted async start's
// preparation.
var errPreparePanicked = errors.New("panic during async start preparation")

// prepareAsyncStart runs an admitted async start's preparation and turns a
// panic inside it into an error wrapping errPreparePanicked. The start
// goroutine has no tick-level recover, so an unrecovered panic there would
// take the controller down instead of failing one start. A panicking
// preparation reports no phase: it stopped between its own writes.
func prepareAsyncStart(prepare func(startCandidate) (*preparedStart, prepareTimings, error), candidate startCandidate) (item *preparedStart, timings prepareTimings, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			item = nil
			timings = prepareTimings{}
			err = fmt.Errorf("%w: %v\n%s", errPreparePanicked, recovered, debug.Stack())
		}
	}()
	return prepare(candidate)
}

func enqueuePreparedStartWaveForCity(
	ctx context.Context,
	admitted []asyncAdmittedStart,
	cityPath string,
	sp runtime.Provider,
	store beads.Store,
	cfg *config.City,
	clk clock.Clock,
	rec events.Recorder,
	// prepare builds the admitted candidate's prepared start. It runs on the
	// start goroutine, off the reconciler tick, so one slow prepare holds
	// only this start's slot and lease, never the tick.
	prepare func(startCandidate) (*preparedStart, prepareTimings, error),
	startupTimeout time.Duration,
	wave int,
	stdout, stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
	asyncFollowUp func(),
	stabilityWaiter startStabilityWaiter,
	sessionStaleKeyDetectionWaiter sessionpkg.StaleKeyDetectionWaiter,
	warmClaim warmClaimTriggerProbe,
) []startResult {
	if len(admitted) == 0 {
		return nil
	}
	stabilityWaiter = resolveStartStabilityWaiter(stabilityWaiter)
	results := make([]startResult, len(admitted))
	for i, reserved := range admitted {
		now := time.Now()
		results[i] = startResult{
			prepared: preparedStart{candidate: reserved.candidate},
			outcome:  TraceOutcomeStartEnqueued,
			started:  now,
			finished: now,
		}
		done := reserved.done
		reserved.tracker.goStart(func() {
			if done != nil {
				defer done()
			}
			var releaseOnce sync.Once
			releaseStart := func() {
				if reserved.release != nil {
					releaseOnce.Do(reserved.release)
				}
			}
			defer releaseStart()
			// The start holds the candidate's runtime lease (nil when it holds
			// none) until the commit phase takes it over; a panic before then
			// abandons it, a flock-only drop that makes no store call.
			lease := reserved.candidate.lease
			leaseHandedOff := false
			defer func() {
				if !leaseHandedOff {
					lease.Abandon()
				}
			}()
			// Preparation runs here, off the tick. Its failures run the same
			// undo the pass once ran inline: restore or clear, then release.
			// Every failure exit also leaves one reconciler.start.execute
			// record — the planner already reported start_enqueued, so the
			// final outcome must be traced here — flushed durably like the
			// commit does.
			begin := time.Now()
			recordFailure := func(outcome TraceOutcomeCode, err error, phases startPhaseTimings) {
				recordStartPrepareFailure(trace, outcome, err, reserved.candidate.tp.TemplateName, reserved.candidate.name(), time.Since(begin), phases.Prepare, nil)
				if trace != nil {
					_ = trace.flushCurrentBatch(TraceDurabilityDurable)
				}
			}
			var sessFront *sessionpkg.Store
			if store != nil {
				sessFront = sessionFrontDoor(store)
			}
			var item *preparedStart
			held := false
			if ctx != nil && ctx.Err() != nil {
				// The record and its durable flush precede the undo: the
				// undo's done count is what waits on this start, so every
				// failure exit leaves the record observable before it
				// releases.
				recordFailure(TraceOutcomeContextCanceled, ctx.Err(), startPhaseTimings{})
				if reserved.undoRestart != nil {
					reserved.undoRestart()
				}
				reserved.drop("context_canceled", ctx.Err())
			} else if prepared, timings, err := prepareAsyncStart(prepare, reserved.candidate); err != nil {
				// The hold lands before the undo gives back the lease, slot
				// and registry entry, so a pass that can admit the session
				// again finds it held.
				// Refusals park the offending work or use startup health backoff.
				// A session-wide hold would also block corrected or unrelated work.
				var refusal *startRefusal
				if !errors.As(err, &refusal) && !errors.Is(err, sessionpkg.ErrSessionMutationBusy) && !errors.Is(err, errStartCandidateDeferred) {
					failedAt := prepareClockNow(clk)
					held = reserved.tracker.holdFailedPreparation(reserved.candidate.info.ID, failedAt, failedAt.Add(asyncPrepareFailureHold(cfg)))
				}
				if errors.Is(err, errPreparePanicked) {
					// Preparation stopped between its own writes, so its
					// row gets the marker clear a failed prepare gets (a
					// no-op when PreWake never ran) and the start counts as
					// panic_recovered, as a panicking commit does.
					recordFailure(TraceOutcomePanicRecovered, err, startPhaseTimings{})
					clearPendingStartInFlightLease(reserved.candidate.info.ID, sessFront, stderr)
					reserved.drop("panic_recovered", err)
				} else {
					phases := startPhaseTimings{Prepare: timings}
					recordFailure(TraceOutcomeFailed, err, phases)
					reserved.undoPrepared(err, phases)
				}
			} else if ctx != nil && ctx.Err() != nil {
				// Canceled between a successful prepare and provider Start:
				// nothing launched, so undo PreWake while the lease is still
				// held (the restore also clears the in-flight marker), then
				// release with context_canceled.
				phases := startPhaseTimings{Prepare: timings}
				recordFailure(TraceOutcomeContextCanceled, ctx.Err(), phases)
				if reserved.finishPreparation != nil {
					reserved.finishPreparation(prepared)
				}
				cleanupNeverLaunchedPreparedStarts([]preparedStart{*prepared}, sessFront, clk, rec, wave, stdout, stderr, trace)
				reserved.drop("context_canceled", ctx.Err(), phases)
			} else {
				item = prepared
				if reserved.finishPreparation != nil {
					reserved.finishPreparation(item)
				}
			}
			if item == nil {
				// Nothing launched: the undo restored or cleared the row and
				// released the admission. A failed preparation then requests
				// the follow-up pass that runs what its admission held back:
				// the rest of a dependency-sensitive batch's wave, which
				// yielded on it, and the starts its wake or slot deferred.
				// The hold keeps that pass from admitting this session again,
				// so a preparation that fails every time is retried once a
				// patrol interval, never by a pass it asked for. A canceled
				// start requests none.
				if held && asyncFollowUp != nil {
					asyncFollowUp()
				}
				return
			}
			if item.conversationReset && rec != nil {
				rec.Record(staleKeyConversationResetEvent(item.candidate.info, item.candidate.tp))
			}
			item.capacityTicket = reserved.ticket
			watched, unwatch := watchStartLease(ctx, *item)
			result := runPreparedStartCandidate(watched, *item, cityPath, sp, store, cfg, startupTimeout, stabilityWaiter, sessionStaleKeyDetectionWaiter, warmClaim)
			// Resolve before the commit so a stale, refused, or panicking
			// commit cannot lose the endpoint verdict.
			result = resolveStartCapacity(result, rec, stderr)
			// The start's outcome as it ran: the same record the synchronous
			// pass writes for its starts, so an async start that reached
			// provider Start leaves one whatever its commit then decides. An
			// async preparation charges no prepare budget.
			recordStartOutcome(trace, result, nil)
			// Bounded: a commit that wedges on the store or the runtime must not
			// hold the slot (SESSION-RUNTIME-035). Resolving the endpoint
			// verdict above stays outside the bound. The lease and the watch
			// move to the commit: it releases the lease when it returns, and
			// the wait abandons it only if the commit never claimed it.
			leaseHandedOff = true
			commitAsyncStartBounded(ctx, cityPath, result, wave, stderr, lease, unwatch,
				func() bool {
					return commitAsyncStartResultWithContext(ctx, result, sp, store, clk, rec, wave, stdout, stderr, trace)
				})
			// The commit is done or abandoned: the lease is released, or its
			// flock abandoned, or held by the commit that is still running, so
			// give the slot back before the follow-up. The registry entry goes
			// too: the pass the follow-up runs reads the committed start, and
			// an entry left until done would keep this session's dependents
			// blocked in it.
			releaseStart()
			if reserved.unmark != nil {
				reserved.unmark()
			}
			if asyncFollowUp != nil {
				asyncFollowUp()
			}
		})
	}
	return results
}

func reserveAsyncStartSlot(ctx context.Context, limiter *asyncStartLimiter) (func(), bool, string) {
	return limiter.reserve(ctx)
}

func commitAsyncStartResultWithContext(
	ctx context.Context,
	result startResult,
	sp runtime.Provider,
	store beads.Store,
	clk clock.Clock,
	rec events.Recorder,
	wave int,
	stdout, stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
) (committed bool) {
	name := result.prepared.candidate.name()
	template := result.prepared.candidate.tp.TemplateName
	// Session front door constructed once from the same store; nil when store
	// is nil so the session-only leaves keep their store==nil short-circuit.
	var sessFront *sessionpkg.Store
	if store != nil {
		sessFront = sessionFrontDoor(store)
	}
	defer func() {
		if trace != nil {
			_ = trace.flushCurrentBatch(TraceDurabilityDurable)
		}
	}()
	defer func() {
		if recovered := recover(); recovered != nil {
			err := fmt.Errorf("panic during async start commit: %v\n%s", recovered, debug.Stack())
			clearPendingStartInFlightLease(result.prepared.candidate.info.ID, sessFront, stderr)
			fmt.Fprintf(stderr, "session reconciler: committing async start %s: %s\n", name, formatLifecycleError(err)) //nolint:errcheck
			// Pass the pre-refresh phases so commit-time panic diagnostics
			// still show start_call / post_start_observe timings; commit_refresh
			// may be unset if the panic fired before refreshAsyncStartResult.
			logLifecycleOutcome(stderr, "start", wave, name, template, "panic_recovered", result.started, time.Now(), err, result.phases)
			committed = false
		}
	}()

	refreshBegin := time.Now()
	refreshed, refresh := refreshAsyncStartResult(result, store, stderr)
	commitRefreshElapsed := time.Since(refreshBegin)
	// Carry the per-phase timings forward: refresh's elapsed time is
	// commit-side, distinct from the start phases captured in
	// runPreparedStartCandidate. Both flow into the lifecycle log.
	refreshed.phases.CommitRefresh = commitRefreshElapsed
	if !refresh.commit {
		// refreshAsyncStartResult returns result unchanged on every
		// non-commit branch (store.Get error, stale prepared command, stale
		// runtime session), so refreshed.phases already carries the original
		// start_call / post_start_observe; only commit_refresh was
		// stamped above. No restore needed.
		outcome := settleUncommittedAsyncStart(result, refresh, sp, sessFront, clk, stderr)
		logLifecycleOutcome(stderr, "start", wave, name, template, outcome, result.started, time.Now(), nil, refreshed.phases)
		return false
	}
	if refreshed.err != nil && refreshed.rollbackPending {
		identity := readPendingCreateIdentityBounded(context.Background(), refreshed.prepared.cfg.Env["GC_CITY_PATH"], refreshed.prepared.candidate.info, refreshed.prepared.candidate.name(), sp)
		switch identity.attribution() {
		case pendingCreateRuntimeOurs:
			refreshed.err = nil
			refreshed.outcome = TraceOutcomeSessionExistsConverged
			refreshed.rollbackPending = false
		case pendingCreateRuntimeUnknown:
			// Same deferral as runPreparedStartCandidate's: no rollback of a
			// create whose runtime cannot be attributed. A rate-limit screen
			// or a capacity refusal keeps its own commit arm, as there.
			if !refreshed.rateLimitScreen && !refreshed.capacityRefused {
				refreshed.unattributedErr = unattributedStartError(refreshed.err, identity)
				refreshed.err = nil
				refreshed.outcome = TraceOutcomeDeferred
				refreshed.rollbackPending = false
			}
		case pendingCreateRuntimeForeign:
			// Same live-incarnation deferral as runPreparedStartCandidate's.
			if identity.otherEpochOfThisSession() && !refreshed.rateLimitScreen && !refreshed.capacityRefused {
				refreshed.unattributedErr = liveIncarnationStartError(refreshed.err, refreshed.prepared.candidate.info, identity)
				refreshed.err = nil
				refreshed.outcome = TraceOutcomeDeferred
				refreshed.rollbackPending = false
			}
		}
	}
	if ctx != nil && ctx.Err() != nil {
		if startOutcomeDefersCommit(refreshed.outcome) || startResultRequiresStoreOnlyCommit(refreshed) {
			return commitStartResultTraced(refreshed, sessFront, clk, rec, wave, stdout, stderr, trace) == startCommitSucceeded
		}
		if refreshed.err != nil && refreshed.rollbackPending {
			return commitStartResultTraced(refreshed, sessFront, clk, rec, wave, stdout, stderr, trace) == startCommitSucceeded
		}
		// A row that owns its runtime name (a bead-scoped pool row, or a
		// manual session on a runtime that cannot vouch for identity) may
		// only close once its runtime is confirmed gone
		// (releaseRowOwnedRuntime, ga-vcjr9): nothing addresses a box that
		// outlives the close again. A held row keeps its pending claim and
		// falls through to the lease-expired rollback, which retries the
		// teardown.
		if refreshed.err == nil && shouldRollbackPendingCreateInfo(refreshed.prepared.candidate.info) &&
			releaseRowOwnedRuntime(refreshed.prepared.candidate.info, sp, stderr, nil, nil) {
			stopStaleAsyncStartRuntime(refreshed, sp, stderr)
			rollbackPendingCreate(context.Background(), refreshed.prepared.candidate.info, sessFront, clk.Now().UTC(), stderr)
		}
		logLifecycleOutcome(stderr, "start", wave, name, template, "context_canceled", refreshed.started, time.Now(), ctx.Err(), refreshed.phases)
		return false
	}
	if sp != nil && refreshed.err == nil && !startOutcomeDefersCommit(refreshed.outcome) && !startResultRequiresStoreOnlyCommit(refreshed) {
		_ = clearReconcilerDrainAckMetadata(sp, refreshed.prepared.candidate.name())
	}
	verdict := commitStartResultTraced(refreshed, sessFront, clk, rec, wave, stdout, stderr, trace)
	if verdict == startCommitStale {
		// The atomic commit can lose to rollback after the earlier refresh.
		// Cleanup is outside the lock and checks the attempted runtime identity,
		// never the identity of a replacement read from the store.
		stopStaleAsyncStartRuntime(result, sp, stderr)
	}
	return verdict == startCommitSucceeded
}

// settleUncommittedAsyncStart carries out a non-commit refresh verdict and
// returns the lifecycle outcome to log.
//
// A deferred or still-initializing outcome means the runtime is there but this
// tick could not decide about it, which is no state to stop it from, or to
// close a bead and free an alias from. It keeps the lease handling below and
// retries next tick.
func settleUncommittedAsyncStart(result startResult, refresh asyncStartRefreshVerdict, sp runtime.Provider, sessFront *sessionpkg.Store, clk clock.Clock, stderr io.Writer) string {
	restoreUnattemptedStartCircuitBreaker(result, sessFront, stderr)
	if startResultRestoresPreWakeIdentity(result) {
		restorePreWakeStateWithIdentity(result.prepared, sessFront, stderr, true, startResultRequiresFencedIdentityRestore(result))
	}
	// A capacity refusal holds its row like a deferral: the endpoint, not
	// this session, failed.
	deferred := startOutcomeDefersCommit(result.outcome) || startResultRequiresStoreOnlyCommit(result) || result.capacityRefused
	switch {
	case refresh.rollbackPendingCreate && !deferred:
		// The rollback frees the alias, so it waits until the runtime this
		// start spawned is confirmed gone. When it survives or cannot be
		// observed, the row keeps the discard below and retries.
		if pendingCreateRuntimeClearedForRollback(result, sp, stderr) {
			switch rollbackPendingCreateConfirmed(result.prepared.candidate.info, refresh.current, sessFront, clk.Now().UTC(), stderr) {
			case pendingCreateRolledBack:
				// The rollback cleared last_woke_at in its own terminal write.
				return "async_start_drift_rolled_back"
			case pendingCreateRollbackSuperseded:
				// The row moved on; the in-flight lease is no longer ours.
				return "stale_async_start"
			}
		}
	case refresh.cleanupRuntime && !deferred:
		stopStaleAsyncStartRuntime(result, sp, stderr)
	}
	if refresh.releaseInFlight {
		if result.capacityRefused {
			// The launch never happened; undo its PreWake rather than only
			// dropping the lease.
			restorePreWakeState(result.prepared, sessFront, stderr)
			return string(TraceOutcomeCapacityRefused)
		}
		if !startResultRestoresPreWakeIdentity(result) {
			clearPendingStartInFlightLease(result.prepared.candidate.info.ID, sessFront, stderr)
		}
		return "async_start_refresh_failed"
	}
	return "stale_async_start"
}

// refreshAsyncStartResult re-reads the session bead just before commit so the async
// commit protocol decides against the CURRENT persisted state, not the tick
// snapshot the start goroutine was enqueued with (which can be stale by the time
// the spawn completes). This is the SANCTIONED cross-goroutine freshness re-read —
// NOT a forbidden per-patch re-Get: it fires once per async start commit, on the
// budget-limited start path, never once per reconciler metadata write.
//
// The read goes through the session front door via GetPersistedResponse, which
// returns the current Info directly (no raw-bead codec call in this file). The
// staleness gates (asyncStartPreparedCommandStaleInfo, asyncStartSessionStillCurrentInfo)
// and the commit-time decision reads (which project off candidate.info downstream)
// all read the SAME re-read Info, so a cross-process writer (bd CLI, API sleep/close)
// cannot split the gate view from the commit view. GetPersistedResponse applies the
// front-door session gate: a mid-start bead that lost BOTH its type AND its
// gc:session label (IsSessionBeadOrRepairable == false) takes the refresh-failed
// path (lease released, retry next tick) instead of committing — a documented,
// vanishingly-rare delta from the raw store.Get, pinned by
// TestRefreshAsyncStartRejectsNonSessionBead. candidate.info is refreshed to the
// re-read Info; the prepared side (result.prepared.candidate.info) is the enqueue-time
// twin the gates compare against.
func refreshAsyncStartResult(result startResult, store beads.Store, stderr io.Writer) (startResult, asyncStartRefreshVerdict) {
	preparedInfo := result.prepared.candidate.info
	if store == nil || strings.TrimSpace(preparedInfo.ID) == "" {
		return result, asyncStartRefreshVerdict{commit: true}
	}
	currentInfo, _, err := sessionFrontDoor(store).GetPersistedResponse(preparedInfo.ID)
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: refreshing async start %s: %v\n", result.prepared.candidate.name(), err) //nolint:errcheck
		return result, asyncStartRefreshVerdict{releaseInFlight: true}
	}
	if asyncStartPreparedCommandStaleInfo(result.prepared, currentInfo) {
		// last_woke_at is the in-flight lease of whichever incarnation owns
		// the row now, so only the attempt that owns it may release it: the
		// same rule the still-current gate below applies. A late attempt must
		// not clear the lease of a newer incarnation that is mid-spawn.
		identityMatches := asyncStartIdentityMatchesInfo(preparedInfo, currentInfo)
		verdict := asyncStartRefreshVerdict{
			cleanupRuntime:  true,
			releaseInFlight: identityMatches,
			current:         currentInfo,
		}
		if asyncStartDriftRollbackEligibleInfo(preparedInfo, currentInfo) {
			fmt.Fprintf(stderr, "session reconciler: rolling back pending create for %s: its command drifted before the create committed and a retry cannot converge\n", result.prepared.candidate.name()) //nolint:errcheck
			verdict.rollbackPendingCreate = true
			return result, verdict
		}
		fmt.Fprintf(stderr, "session reconciler: ignoring stale async start result for %s: desired command changed during startup\n", result.prepared.candidate.name()) //nolint:errcheck
		return result, verdict
	}
	if !asyncStartSessionStillCurrentInfo(preparedInfo, currentInfo) {
		fmt.Fprintf(stderr, "session reconciler: ignoring stale async start result for %s\n", result.prepared.candidate.name()) //nolint:errcheck
		return result, asyncStartRefreshVerdict{
			cleanupRuntime: asyncStartStaleRuntimeCleanupAllowedInfo(preparedInfo, currentInfo),
			current:        currentInfo,
		}
	}
	result.prepared.candidate.info = currentInfo
	return result, asyncStartRefreshVerdict{commit: true, current: currentInfo}
}

// asyncStartPreparedCommandStaleInfo is the async-start command-drift gate: it
// compares the commit-time persisted command (current.Command) against the
// prepared template command (tp.Command) and, for one row class, against the
// enqueue-time persisted command (prepared.candidate.info.Command, the in-lock
// re-read from prepareStartCandidateForCity). It is the sole form (the raw
// sibling was deleted in WI-6 R4).
//
// Two rules keep a start from being discarded:
//   - R1, every row: a persisted command equal to the prepared command, or a
//     prefix-extension of it (the worker boundary's augmented form,
//     shouldPreserveStoredRuntimeCommand), is the same command (ga-2ygo4s).
//   - R2, a wake of an already-committed row (no pending_create_claim, state
//     queued or creating): a persisted command unchanged since enqueue is not
//     a change DURING startup. Nothing on the commit path repairs it, so
//     discarding would repeat every wave forever (ga-k88yuh).
//
// Any other difference is stale. A pending create then reaches
// asyncStartDriftRollbackEligibleInfo, which rolls it back so it releases its
// alias; every other row is discarded and retried.
func asyncStartPreparedCommandStaleInfo(prepared preparedStart, current sessionpkg.Info) bool {
	preparedCommand := strings.TrimSpace(prepared.candidate.tp.Command)
	currentCommand := strings.TrimSpace(current.Command)
	if preparedCommand == "" || currentCommand == "" {
		return false
	}
	if currentCommand == preparedCommand || shouldPreserveStoredRuntimeCommand(currentCommand, preparedCommand) {
		return false
	}
	if !current.PendingCreateClaim &&
		pendingCreateQueuedOrCreatingState(current.MetadataState) &&
		currentCommand == strings.TrimSpace(prepared.candidate.info.Command) {
		return false
	}
	return true
}

// clearPendingStartInFlightLease clears last_woke_at for the session handle so a
// stale in-flight start lease does not survive a rollback or abandoned start.
// Fire-and-forget: setMeta logs on failure and the next reconciler tick
// re-attempts. The rollback siblings now clear last_woke_at in their own
// terminal write (rollbackPendingCreateClears), so this helper no longer
// returns a fold batch.
func clearPendingStartInFlightLease(handle string, sessFront *sessionpkg.Store, stderr io.Writer) {
	if strings.TrimSpace(handle) == "" || sessFront == nil {
		return
	}
	setMeta(sessFront, handle, "last_woke_at", "", stderr) //nolint:errcheck
}

// stopStaleAsyncStartRuntime stops the runtime a discarded async start may have
// left behind. It normally requires positive attribution (GC_SESSION_ID or the
// instance token) so it never stops a box it cannot prove is this attempt's.
//
// A pool row with a bead-ID-scoped name is different: the name embeds this
// row's bead ID, so once the row is closed (for example by the lease-expired
// rollback while this Start was still running) its successor runs under a new
// name and nothing would ever address this box again (ga-vcjr9). For those
// rows an UNSET attribution (a runtime without a metadata store, or keys not
// yet stamped) still stops by name. A runtime that positively reports a newer
// instance token of the same bead is left alone, and so is one whose identity
// cannot be read: it may be that newer incarnation. The deferral is bounded by
// the box's own GC_SESSION_ID: once it reads again and names the closed row,
// reapRuntimesBoundToClosedBeads stops it.
//
// A manual session on a runtime that cannot vouch for identity
// (manualRowTearsDownUnattributedRuntime) is the same while this start still
// holds its runtime lease: its name was reserved to the row, nothing
// re-creates a closed manual row, and a box with no identity under it is the
// one this start created.
func stopStaleAsyncStartRuntime(result startResult, sp runtime.Provider, stderr io.Writer) {
	if sp == nil || strings.TrimSpace(result.prepared.candidate.info.ID) == "" {
		return
	}
	name := result.prepared.candidate.name()
	info := result.prepared.candidate.info
	switch staleAsyncStartRuntimeAttribution(info, name, sp, startLeaseStillHeld(result.prepared.candidate.lease, time.Now())) {
	case pendingCreateRuntimeForeign:
		return
	case pendingCreateRuntimeUnknown:
		fmt.Fprintf(stderr, "session reconciler: leaving stale async start runtime %s running: its identity could not be read (attribution_unknown)\n", name) //nolint:errcheck
		return
	}
	agentName := result.prepared.candidate.tp.DisplayName()
	if err := sp.Stop(name); err != nil && !runtime.IsSessionGone(err) {
		fmt.Fprintf(stderr, "session reconciler: stopping stale async start runtime %s: %v\n", name, err) //nolint:errcheck
		telemetry.RecordAgentStop(context.Background(), name, agentName, "stale-async-start", err)
		return
	}
	telemetry.RecordAgentStop(context.Background(), name, agentName, "stale-async-start", nil)
}

// asyncStartSessionStillCurrentInfo decides whether an async start result should
// commit against the current session state. It is a thin delegation to the typed
// sessionpkg.PendingCreateLease commit gate: instance_token is authoritative for
// identity (generation drift with a matching token still commits, the #1542 fix),
// a session already in a live state commits regardless of the claim, and a claim
// cleared from under us discards (#2073). See PendingCreateLease.CommitVerdict.
func asyncStartSessionStillCurrentInfo(prepared, current sessionpkg.Info) bool {
	return sessionpkg.LeaseFromInfo(prepared).CommitVerdict(sessionpkg.LeaseFromInfo(current)) == sessionpkg.LeaseCommit
}

// asyncStartStaleRuntimeCleanupAllowedInfo reports whether the stale-runtime
// cleanup may stop the spawned process. It is the exact complement of
// asyncStartSessionStillCurrentInfo, expressed as the other outcome of the fused
// PendingCreateLease commit gate.
func asyncStartStaleRuntimeCleanupAllowedInfo(prepared, current sessionpkg.Info) bool {
	return sessionpkg.LeaseFromInfo(prepared).CommitVerdict(sessionpkg.LeaseFromInfo(current)) == sessionpkg.LeaseDiscardStopRuntime
}

// asyncStartIdentityMatchesInfo reports whether prepared and current describe the
// same session. It delegates to the typed lease identity fence: instance_token is
// authoritative when the prepared side has one; generation is only the legacy
// fallback.
func asyncStartIdentityMatchesInfo(prepared, current sessionpkg.Info) bool {
	return sessionpkg.LeaseFromInfo(prepared).SameIdentity(sessionpkg.LeaseFromInfo(current))
}

func startPreparedStartCandidate(
	observationCtx context.Context,
	startCtx context.Context,
	item preparedStart,
	cityPath string,
	store beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	phases *startPhaseTimings,
	staleKeyDetectionWaiter sessionpkg.StaleKeyDetectionWaiter,
	warmClaim warmClaimTriggerProbe,
) (sessionpkg.StartRuntimeWitness, error) {
	if observationCtx == nil {
		observationCtx = context.Background()
	}
	if startCtx == nil {
		startCtx = observationCtx
	}
	name := item.candidate.name()
	var sessFront *sessionpkg.Store
	if store != nil {
		sessFront = sessionFrontDoor(store)
	}
	probeCtx, cancelProbe := context.WithTimeout(observationCtx, postStartObservationBound)
	defer cancelProbe()
	if sp != nil {
		running, alive, err := observeRuntimeProviderLivenessBounded(probeCtx, cityPath, sp, name, item.cfg.ProcessNames)
		if probeCtx.Err() != nil {
			return sessionpkg.StartRuntimeWitnessUnknown, fmt.Errorf(
				"start boundary for runtime %q ended before it could be used: %w: %w: %w",
				name, worker.ErrObservationUnanswered, runtime.ErrRuntimeUnavailable, probeCtx.Err(),
			)
		}
		if err != nil {
			return sessionpkg.StartRuntimeWitnessUnknown, err
		}
		if item.candidate.reuseExistingRuntime {
			if !running || !alive {
				// Preparation deliberately skipped PreWake. If the runtime stopped
				// meanwhile, retry from the planner so the next attempt can mint
				// before Start.
				return sessionpkg.StartRuntimeWitnessUnknown, fmt.Errorf("runtime %q changed during warm reuse: %w", name, runtime.ErrRuntimeUnavailable)
			}
			identity := readPendingCreateIdentityBounded(probeCtx, cityPath, item.candidate.info, name, sp)
			if identity.unansweredErr != nil {
				return sessionpkg.StartRuntimeWitnessUnknown, startRuntimeIdentityUnavailable(
					fmt.Sprintf("runtime %q identity changed during warm reuse", name), identity)
			}
			if !identity.matchesExpectedInstanceToken() {
				return sessionpkg.StartRuntimeWitnessUnknown, startRuntimeIdentityUnavailable(
					fmt.Sprintf("runtime %q identity changed during warm reuse", name), identity)
			}
			if !item.preWakeLivenessUnanswered {
				deliverWarmReuseClaimNudge(observationCtx, sessFront, sp, cfg, item.candidate.info, warmClaim)
			}
			return sessionpkg.StartRuntimeWitnessUnknown, nil
		}
		if running {
			if alive {
				if item.preWakeUndo.written != nil {
					prior := item.candidate.info.ApplyPatch(sessionpkg.MetadataPatch{
						"generation":         item.preWakeUndo.before["generation"],
						"instance_token":     item.preWakeUndo.before["instance_token"],
						"continuation_epoch": item.preWakeUndo.before["continuation_epoch"],
					})
					priorIdentity := readPendingCreateIdentityBounded(probeCtx, cityPath, prior, name, sp)
					if priorIdentity.unansweredErr != nil {
						return sessionpkg.StartRuntimeWitnessUnknown, startRuntimeIdentityUnavailable(
							fmt.Sprintf("runtime %q prior identity is unverifiable after pre-wake", name), priorIdentity)
					}
					if priorIdentity.matchesExpectedInstanceToken() {
						if !item.preWakeLivenessUnanswered {
							deliverWarmReuseClaimNudge(observationCtx, sessFront, sp, cfg, prior, warmClaim)
						}
						return sessionpkg.StartRuntimeWitnessUnknown, errStartCandidateReusePriorIdentity
					}
					if priorIdentity.attribution() == pendingCreateRuntimeUnknown {
						return sessionpkg.StartRuntimeWitnessUnknown, startRuntimeIdentityUnavailable(
							fmt.Sprintf("runtime %q prior identity is unverifiable after pre-wake", name), priorIdentity)
					}
				}
				// Identity is required when this start minted an incarnation or
				// when a pending create owns the runtime name. A legacy/runtime-only
				// target has no persisted fence to compare, so preserve its historic
				// already-running behavior.
				if item.preWakeUndo.written != nil || shouldRollbackPendingCreateInfo(item.candidate.info) {
					currentIdentity := readPendingCreateIdentityBounded(probeCtx, cityPath, item.candidate.info, name, sp)
					if currentIdentity.unansweredErr != nil {
						return sessionpkg.StartRuntimeWitnessUnknown, startRuntimeIdentityUnavailable(
							fmt.Sprintf("runtime %q identity is unverifiable at start boundary", name), currentIdentity)
					}
					if !currentIdentity.matchesExpectedInstanceToken() {
						if currentIdentity.attribution() == pendingCreateRuntimeUnknown {
							return sessionpkg.StartRuntimeWitnessUnknown, startRuntimeIdentityUnavailable(
								fmt.Sprintf("runtime %q identity is unverifiable at start boundary", name), currentIdentity)
						}
						return sessionpkg.StartRuntimeWitnessUnknown, fmt.Errorf("%w: session %q has a live runtime with a different identity", runtime.ErrSessionExists, name)
					}
				}
				// Warm reuse: the slot is already up, so cold Start's startup nudge
				// never fires. If on-demand work was bound to it since it last Started
				// (bindPoolSessionTriggerBead) and is still unclaimed, deliver the
				// claim nudge once — the event-based symmetric counterpart to that
				// cold-Start nudge. Best-effort; never fails the (successful) warm start.
				// The text is the claim instruction (warmBindClaimText), never
				// item.cfg.Nudge: that can carry the startup prompt ahead of it, to
				// re-prime a resumed or prompt-less launch, which a running slot
				// already has.
				if !item.preWakeLivenessUnanswered {
					deliverWarmReuseClaimNudge(observationCtx, sessFront, sp, cfg, item.candidate.info, warmClaim)
				}
				return sessionpkg.StartRuntimeWitnessUnknown, nil
			}
			// Zombie: the runtime container (e.g. tmux pane) is up but the
			// agent process is gone — typically a session that survived a
			// supervisor restart and whose CLI exited back to the wrapping
			// shell. Failing here wedges the reconciler in a collide-loop:
			// the stale session keeps the name occupied, every retry hits
			// the same state, and templates depending on this session never
			// start (ga-yms). A dead agent process has nothing left to
			// preserve — identity mismatch included, since rolling a pending
			// create back just recreates the bead next tick against the same
			// zombie — so recycle it: stop the stale session and fall
			// through to a fresh start.
			//
			// This is the same "pane up, process dead" condition the
			// steady-state reconciler classifies as a crash (session_reconciler.go's
			// zombie-capture block), just detected here at start-retry time instead
			// of on a normal reconcile tick — so it is recorded the same way
			// (gc.agent.crashes.total), not as a stop: nothing here was
			// deliberately shut down, gc is discovering and clearing wreckage
			// left by the agent process's own exit. Like that detector, a
			// provider rate-limit screen in the pane is not counted as a crash.
			crashOutput, peekErr := sp.Peek(name, rateLimitPeekLines)
			recycleBegin := time.Now()
			stopErr := sp.Stop(name)
			if phases != nil {
				phases.ZombieRecycle = time.Since(recycleBegin)
			}
			if stopErr != nil && !runtime.IsSessionGone(stopErr) {
				return sessionpkg.StartRuntimeWitnessUnknown, fmt.Errorf("recycling session %q with dead agent process: %w", name, stopErr)
			}
			// Recording after a successful Stop bounds this to one datapoint
			// per recycle even when a failed Stop sends the start back for retry.
			if peekErr == nil && !runtime.ContainsProviderRateLimitScreen(crashOutput) {
				telemetry.RecordAgentCrash(context.Background(), item.candidate.tp.DisplayName(), crashOutput)
			}
		}
	}
	if rigName := strings.TrimSpace(item.candidate.tp.RigName); rigName != "" {
		st, err := loadSuspensionState(fsys.OSFS{}, cityPath)
		if err != nil {
			return sessionpkg.StartRuntimeWitnessUnknown, fmt.Errorf("loading suspension state before starting session %q: %w", name, err)
		}
		suspendedOnStart := false
		if cfg != nil {
			for i := range cfg.Rigs {
				rig := &cfg.Rigs[i]
				if rig.Name == rigName {
					suspendedOnStart = rig.EffectiveSuspendedOnStart()
					break
				}
			}
		}
		if suspensionstate.EffectiveRigSuspended(st, rigName, suspendedOnStart) {
			return sessionpkg.StartRuntimeWitnessUnknown, fmt.Errorf("rig %q is suspended", rigName)
		}
	}
	// The start runs under the candidate's lease (the controller's), which
	// the runtime-only handle borrows instead of taking the name's flock.
	by := sessionActor(sessionpkg.ActorController, cityPath)
	by.Lease = item.candidate.lease
	if err := observationCtx.Err(); err != nil {
		return sessionpkg.StartRuntimeWitnessUnknown, fmt.Errorf(
			"start boundary for runtime %q ended before Provider.Start: %w: %w: %w",
			name, worker.ErrObservationUnanswered, runtime.ErrRuntimeUnavailable, err,
		)
	}
	if err := startCtx.Err(); err != nil {
		return sessionpkg.StartRuntimeWitnessUnknown, fmt.Errorf(
			"start context for runtime %q ended before Provider.Start: %w: %w: %w",
			name, worker.ErrObservationUnanswered, runtime.ErrRuntimeUnavailable, err,
		)
	}
	if store == nil || strings.TrimSpace(item.candidate.info.ID) == "" {
		handle, err := runtimeWorkerHandleWithConfig(
			cityPath,
			store,
			sp,
			cfg,
			name,
			name,
			"",
			nil,
		)
		if err != nil {
			return sessionpkg.StartRuntimeWitnessUnknown, err
		}
		witnessed, ok := handle.(worker.StartResolvedWitnessHandle)
		if !ok {
			return sessionpkg.StartRuntimeWitnessUnknown, fmt.Errorf("worker handle %T does not expose a start witness", handle)
		}
		return witnessed.StartResolvedWithWitness(startCtx, by, sessionpkg.Incarnation{}, item.cfg.Command, item.cfg)
	}
	handle, err := workerHandleForSessionWithStaleKeyDetectionWaiter(cityPath, store, sp, cfg, item.candidate.info.ID, staleKeyDetectionWaiter)
	if err != nil {
		return sessionpkg.StartRuntimeWitnessUnknown, err
	}
	witnessed, ok := handle.(worker.StartResolvedWitnessHandle)
	if !ok {
		return sessionpkg.StartRuntimeWitnessUnknown, fmt.Errorf("worker handle %T does not expose a start witness", handle)
	}
	witness, err := witnessed.StartResolvedWithWitness(startCtx, by, item.candidate.inc, item.cfg.Command, item.cfg)
	if err == nil && item.preWakeUndo.written != nil && witness == sessionpkg.StartRuntimeWitnessReused {
		// The session layer's locked IsRunning check says no Provider.Start was
		// attempted. Runtime identity then distinguishes reuse of the prior
		// incarnation from an unrelated runtime that appeared after preflight.
		identityCtx, cancelIdentity := startAttributionProbeContext(observationCtx)
		defer cancelIdentity()
		prior := item.candidate.info.ApplyPatch(sessionpkg.MetadataPatch{
			"generation":         item.preWakeUndo.before["generation"],
			"instance_token":     item.preWakeUndo.before["instance_token"],
			"continuation_epoch": item.preWakeUndo.before["continuation_epoch"],
		})
		priorIdentity := readPendingCreateIdentityBounded(identityCtx, cityPath, prior, name, sp)
		if priorIdentity.unansweredErr != nil {
			return witness, startRuntimeIdentityUnavailable(
				fmt.Sprintf("runtime %q prior identity is unverifiable after session-layer reuse", name), priorIdentity)
		}
		if priorIdentity.runtimeMetadataGone() {
			return witness, startRuntimeIdentityUnavailable(
				fmt.Sprintf("runtime %q disappeared during session-layer reuse attribution", name), priorIdentity)
		}
		if priorIdentity.matchesExpectedInstanceToken() {
			if !item.preWakeLivenessUnanswered {
				deliverWarmReuseClaimNudge(observationCtx, sessFront, sp, cfg, prior, warmClaim)
			}
			return witness, errStartCandidateReusePriorIdentity
		}
		currentIdentity := readPendingCreateIdentityBounded(identityCtx, cityPath, item.candidate.info, name, sp)
		if currentIdentity.unansweredErr != nil {
			return witness, startRuntimeIdentityUnavailable(
				fmt.Sprintf("runtime %q identity is unverifiable after session-layer reuse", name), currentIdentity)
		}
		if currentIdentity.runtimeMetadataGone() {
			return witness, startRuntimeIdentityUnavailable(
				fmt.Sprintf("runtime %q disappeared during session-layer reuse attribution", name), currentIdentity)
		}
		if currentIdentity.matchesExpectedInstanceToken() {
			return witness, nil
		}
		if currentIdentity.hasConflictingInstanceIdentity() {
			return witness, fmt.Errorf("%w: session %q has a runtime with a different identity", runtime.ErrSessionExists, name)
		}
		if currentIdentity.attribution() == pendingCreateRuntimeUnknown {
			return witness, startRuntimeIdentityUnavailable(
				fmt.Sprintf("runtime %q identity is unverifiable after session-layer reuse", name), currentIdentity)
		}
		// Providers without identity metadata keep their legacy already-running
		// behavior; only a positive conflict or an unreadable required key refuses.
	}
	return witness, err
}

// deliverWarmReuseClaimNudge preserves the warm-start behavior when a
// candidate's initially absent runtime is found healthy under its start lease.
func deliverWarmReuseClaimNudge(
	ctx context.Context,
	sessFront *sessionpkg.Store,
	sp runtime.Provider,
	cfg *config.City,
	info sessionpkg.Info,
	warmClaim warmClaimTriggerProbe,
) {
	if sessFront == nil || strings.TrimSpace(info.ID) == "" {
		return
	}
	store := sessFront.Store()
	if raw, err := store.Get(info.ID); err == nil {
		deliverWarmBindClaimNudge(ctx, sp, store, cfg, &raw, warmBindClaimText(cfg, raw), warmClaim)
	}
}

func runtimeObservationLive(obs worker.LiveObservation) bool {
	return obs.Running && obs.Alive
}

func observeRuntimeProviderLiveness(sp runtime.Provider, name string, processNames []string) (running bool, alive bool, err error) {
	if sp == nil || strings.TrimSpace(name) == "" {
		return false, false, nil
	}
	obs, err := runtime.ObserveLivenessWithError(sp, name, processNames)
	return obs.Running, obs.Alive, err
}

// staleResumeKeyClears reports whether the stale-resume clear resets info's
// key once its keyed transcript reads absent: a committed key (a
// started_config_hash beside it), or any key of a provider with no
// session_id_flag, which resolveSessionCommand would hand to a resume even
// on a first start. An allocated key of a provider that can name a new
// conversation is kept and launched with that flag.
func staleResumeKeyClears(info sessionpkg.Info, rp *config.ResolvedProvider) bool {
	return strings.TrimSpace(info.StartedConfigHash) != "" || rp == nil || rp.SessionIDFlag == ""
}

// staleResumeKeyProbe reports whether the keyed transcript a resume would
// reattach to is present (present), and whether the provider exposes a keyed
// transcript that can be probed on disk at all (probeable). It is a package var
// so tests can model a present or absent transcript without materializing
// provider-specific transcript trees. Production delegates to the transcript
// discovery layer, which knows each provider's on-disk layout, over
// keyedProbeRoots(searchPaths, provider).
var staleResumeKeyProbe = func(searchPaths []string, provider, workDir, sessionKey string) (present, probeable bool) {
	return workertranscript.HasKeyedTranscript(keyedProbeRoots(searchPaths, provider), provider, workDir, sessionKey)
}

// keyedProbeRoots is the roots a keyed probe of provider searches
// (workertranscript.KeyedProbeRoots): searchPaths for a claude-family probe,
// the defaults otherwise.
func keyedProbeRoots(searchPaths []string, provider string) []string {
	return workertranscript.KeyedProbeRoots(searchPaths, provider)
}

// launchTranscriptRoots is the roots a keyed probe searches for a launch of
// tp (mc-bm1af). When the operator's env for it (tp.OperatorEnv: workspace,
// provider and agent env) names an absolute CLAUDE_CONFIG_DIR, only that
// dir's projects, the one root the launch reads: a conversation an agent
// left under another observed root when it moved reads gone rather than
// resumable. Otherwise sessionTranscriptSearchPaths(cfg):
//   - an absolute CLAUDE_CONFIG_DIR the launch is otherwise handed (tp.Env:
//     passed through from gc's own environment, or an upstream's env) adds
//     its projects after those roots, never instead of them, because a
//     wrapper may set its own;
//   - a relative or ~ value is resolved by the provider against its own
//     working dir and home, which the probe cannot reproduce, so it adds no
//     root and does not pin the probe.
//
// A wrapper that sets its own CLAUDE_CONFIG_DIR wins at runtime: an
// operator value beside such a wrapper pins the probe to a root the launch
// does not read, and every start reads its conversation gone.
func launchTranscriptRoots(cfg *config.City, tp TemplateParams) []string {
	if root, ok := workertranscript.ClaudeConfigProjectsRoot(tp.OperatorEnv); ok {
		return []string{root}
	}
	roots := sessionTranscriptSearchPaths(cfg)
	if root, ok := workertranscript.ClaudeConfigProjectsRoot(tp.Env); ok {
		roots = worker.MergeSearchPaths(append(roots, root))
	}
	return roots
}

// staleKeyConversationResetEvent is session.conversation_reset for info, a
// committed manual conversation (session.HasStartedManualConversation, the
// rule that keeps it across runtime loss) whose session key the stale-resume
// clear reset because its keyed transcript is gone: the next start is fresh.
// Legacy records it when the clear lands in prepare (the planned start, and
// a launch-drift relaunch once it succeeds), v2 when its PreWake lands.
func staleKeyConversationResetEvent(info sessionpkg.Info, tp TemplateParams) events.Event {
	return conversationResetEvent(info, tp.DisplayName(), tp.TemplateName, "stale-key", "the transcript of its conversation is gone")
}

// resumeFailedConversationResetEvent is session.conversation_reset for info,
// a committed manual conversation whose resume the provider refused, or lost
// maxResumeFailuresBeforeReset times in a row (resumeBackstop), so a wake
// failure reset it although its transcript reads present. subject is the
// agent.
func resumeFailedConversationResetEvent(info sessionpkg.Info, subject string) events.Event {
	return conversationResetEvent(info, subject, info.Template, "resume-failed", "its resume failed")
}

// conversationResetEvent is session.conversation_reset for info with reason
// and why, a short account of it.
func conversationResetEvent(info sessionpkg.Info, subject, template, reason, why string) events.Event {
	return events.Event{
		Type:      events.SessionConversationReset,
		Actor:     "gc",
		Subject:   subject,
		SessionID: info.ID,
		Message:   fmt.Sprintf("session %s: %s; its next start is fresh", info.ID, why),
		Payload:   api.SessionLifecyclePayloadJSON(info.ID, template, reason),
	}
}

// sessionTranscriptSearchPaths is the transcript roots the stale-resume probe
// searches for a claude-family provider (keyedProbeRoots): the defaults plus
// [daemon] observe_paths, the same roots history discovery reads
// (newWorkerFactory). Probing the defaults alone reads a conversation kept
// under a configured root as gone and resets it.
func sessionTranscriptSearchPaths(cfg *config.City) []string {
	if cfg == nil {
		return worker.DefaultSearchPaths()
	}
	return worker.MergeSearchPaths(cfg.Daemon.ObservePaths)
}

// validateForkLaunch enforces fork-launch invariants before command resolution.
// It fails loud rather than ever silently degrading a brain-forked (warm) arm to
// a fresh (cold-equivalent) session — the single worst outcome for the warm/cold
// experiment, since it mislabels a cold run as warm. parentSID is
// gc.brain_parent_sid on the session bead; an empty parentSID is not a fork
// launch and is a no-op. parentStale reports that the parent brain's transcript
// is provably absent on disk (probeable && !present).
func validateForkLaunch(parentSID string, rp *config.ResolvedProvider, firstStart, forceFresh, parentStale bool) error {
	if parentSID == "" {
		return nil
	}
	providerName := ""
	if rp != nil {
		providerName = rp.Name
	}
	// Q2 hard guard: a brain_parent_sid-carrying session must never wake fresh. A
	// fresh bounce mints a new key and uses SessionIDFlag, discarding the fork and
	// turning a warm arm cold while it is still labeled warm. Fail at the earliest
	// launch rather than waiting for a mid-task bounce to downgrade it silently.
	if forceFresh {
		return fmt.Errorf("fork-launch: session carries %s=%q but wake_mode=fresh would discard the fork (warm->cold mislabel); set wake_mode=resume", beadmeta.BrainParentSIDMetadataKey, parentSID)
	}
	// The fork form is only emitted on the initial launch; later wakes resume the
	// forked child via its own key, so provider/staleness gating is firstStart-only.
	if !firstStart {
		return nil
	}
	if rp == nil || rp.ForkFlag == "" || rp.SessionIDFlag == "" {
		forkFlag, sessionIDFlag := "", ""
		if rp != nil {
			forkFlag, sessionIDFlag = rp.ForkFlag, rp.SessionIDFlag
		}
		return fmt.Errorf("fork-launch requested (parent_sid=%q) but provider %q lacks fork support (fork_flag=%q session_id_flag=%q)", parentSID, providerName, forkFlag, sessionIDFlag)
	}
	// The fork form (resolveSessionCommand) builds "<cmd> --resume <parent_sid>
	// --fork-session --session-id <gc_sid>" — flag-style --resume hardcoded. It
	// does NOT route through resolveResumeCommand, so a provider that resumes via a
	// custom resume_command (bypassed entirely by the fork form) or a non-flag
	// resume_style (wrong token placement) would build a malformed fork CLI. Reject
	// such a provider here rather than emit a broken command; claude — the only
	// fork-capable provider today — is flag-style, so this never trips in practice
	// and exists to keep a future ForkFlag provider from silently misfiring.
	if rp.ResumeFlag == "" || rp.ResumeCommand != "" || (rp.ResumeStyle != "" && rp.ResumeStyle != "flag") {
		return fmt.Errorf("fork-launch requested (parent_sid=%q) but provider %q has no fork-safe resume form: the fork command requires flag-style --resume (resume_flag=%q resume_style=%q resume_command=%q)", parentSID, providerName, rp.ResumeFlag, rp.ResumeStyle, rp.ResumeCommand)
	}
	if parentStale {
		return fmt.Errorf("fork-launch: parent brain session %q (provider %q) is missing on disk; gc-core does not regenerate brains - regen is owned by brains/mem", parentSID, providerName)
	}
	return nil
}

// sessionTranscriptProvider resolves the provider-family identifier consumed by
// the transcript discovery layer, preferring the resolved provider's builtin
// ancestor and falling back to its start command and then the session's
// recorded provider metadata.
// sessionTranscriptProvider resolves the transcript provider for a session off
// the resolved template provider and the session's typed Info (Info.ProviderKind
// / Info.Provider, both verbatim raw mirrors of provider_kind / provider), so it
// reads no raw bead. Byte-identical to the former metadata-map form.
func sessionTranscriptProvider(rp *config.ResolvedProvider, info sessionpkg.Info) string {
	if rp != nil {
		if v := strings.TrimSpace(rp.BuiltinAncestor); v != "" {
			return v
		}
		if base := providerCommandBaseName(rp); base != "" {
			return base
		}
	}
	if v := strings.TrimSpace(info.ProviderKind); v != "" {
		return v
	}
	return strings.TrimSpace(info.Provider)
}

// providerCommandBaseName returns the first token of the provider's start
// command (e.g. "claude" from "claude --dangerously-skip-permissions ..."),
// stripped of quoting and path prefix.
func providerCommandBaseName(rp *config.ResolvedProvider) string {
	if rp == nil {
		return ""
	}
	cmd := strings.TrimSpace(rp.Command)
	if cmd == "" {
		return ""
	}
	parts := shellquote.Split(cmd)
	if len(parts) == 0 {
		return ""
	}
	return filepath.Base(parts[0])
}

// clearStaleResumeKeyMetadata wipes the resume-tracking metadata for a bead
// whose stored session_key references a transcript that no longer exists. Mirrors
// the clears performed by recordWakeFailure (cmd/gc/session_reconcile.go) and
// Manager.clearStaleResumeMetadata (internal/session/chat.go), so downstream
// breaker / churn logic treats this as the same kind of recovery cycle. Returns the
// patch it applied so the caller can fold the same batch onto the typed twin —
// every key is in Info.ApplyPatch's switch.
func clearStaleResumeKeyMetadata(handle string, sessFront *sessionpkg.Store) map[string]string {
	patch := map[string]string{
		"session_key":                "",
		"started_config_hash":        "",
		"continuation_reset_pending": "true",
		// Priming markers share started_config_hash's lifetime (S19 Stage 2):
		// this stale-resume clear forces a first start, so they reset with it.
		sessionpkg.PrimedAtMetadataKey:           "",
		sessionpkg.PrimingAttemptedAtMetadataKey: "",
		sessionpkg.PromptHashMetadataKey:         "",
	}
	sessionpkg.ClearResumeRun(patch) // the fresh conversation's run starts anew (mc-bm1af)
	if sessFront != nil && strings.TrimSpace(handle) != "" {
		_ = sessFront.ApplyPatch(handle, patch)
	}
	return patch
}

func commitStartResult(
	result startResult,
	sessFront *sessionpkg.Store,
	clk clock.Clock,
	rec events.Recorder,
	wave int, //nolint:unparam // always 0 here but passed through to commitStartResultTraced which uses it
	stdout, stderr io.Writer,
) bool {
	return commitStartResultTraced(result, sessFront, clk, rec, wave, stdout, stderr, nil) == startCommitSucceeded
}

type startCommitVerdict int

const (
	startCommitFailed startCommitVerdict = iota
	startCommitSucceeded
	startCommitStale
)

// confirmPendingStart reports whether a session in the given metadata state
// should be transitioned to "active" after a successful runtime spawn. It is a
// thin string adapter over the single home for that frozen pending-start state
// set, sessionpkg.StateConfirmsPendingStart: it trims and types the raw metadata
// value, then delegates. Empty, "start-pending", "creating", "asleep", and
// "drained" all indicate the session was pending a spawn; "awake" is treated by
// the reconciler as equivalent to "active" and is intentionally NOT restamped (a
// no-op metadata write on every spawn). Any other state ("draining", "archived",
// "quarantined", ...) is left alone.
func confirmPendingStart(currentState string) bool {
	return sessionpkg.StateConfirmsPendingStart(sessionpkg.State(strings.TrimSpace(currentState)))
}

// confirmStartCommitState reports whether a start commit (the async/sync commit
// in commitStartResultTraced and the recovery commit in
// recoverRunningPendingCreate) should stamp state=active +
// state_reason=creation_complete. It is confirmPendingStart plus "awake": the
// reconciler's heal pass projects "awake" for any live runtime, so it can land
// on a bead between the runtime spawn and this commit. Treating that healed
// "awake" as already-confirmed left state_reason unset, which silently dropped
// the post-create demand floor (poolSessionWithinPostCreateProtection) for a
// fresh pool worker — the first-run "orphaned" drain of a worker that had just
// claimed its step. Both commit paths share this one predicate so they cannot
// drift apart again. The recovery commit also confirms an active row: there
// it is the claimed residue of a commit that stopped part way, which heal
// leaves active.
//
// It deliberately does NOT drive StartsAwakeInterval: re-confirming an
// already-awake runtime must not reset its in-flight awake interval, so that
// epoch is keyed on startOpensAwakeInterval instead.
func confirmStartCommitState(currentState string) bool {
	return confirmPendingStart(currentState) ||
		sessionpkg.State(strings.TrimSpace(currentState)) == sessionpkg.StateAwake
}

// startOpensAwakeInterval reports whether committing a confirmed start must
// stamp a fresh awake_started_at epoch. A start out of a pending state always
// does. So does a start committed onto a live bead that has no interval still
// being accounted (no epoch, or one the compute lane has already recorded):
// heal projects awake as soon as the runtime is observed, while the claimed
// Start is still in flight, so a live state at commit does not prove an
// interval is open. An open interval's epoch is never replaced. Residual: the
// compute lane records the epoch only once its model sweep settles, so a
// heal-raced re-wake before then keeps the previous interval's epoch and the
// sink's first-wins dedupe drops the new interval's wall time (ga-d8ikk3).
func startOpensAwakeInterval(info sessionpkg.Info) bool {
	if confirmPendingStart(info.MetadataState) {
		return true
	}
	epoch := strings.TrimSpace(info.AwakeStartedAt)
	return epoch == "" || strings.TrimSpace(info.UsageComputeEmittedAt) == epoch
}

func commitStartResultTraced(
	result startResult,
	sessFront *sessionpkg.Store,
	clk clock.Clock,
	rec events.Recorder,
	wave int,
	stdout, stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
) startCommitVerdict {
	// info is the refreshed typed twin (async: refreshAsyncStartResult's currentInfo;
	// sync: prepareStartCandidateForCity's coherence refresh) — the sole commit-time
	// read surface now that the raw candidate.session pointer is gone (WI-6 R4). Its
	// handle (info.ID) drives the write helpers and store writes.
	info := result.prepared.candidate.info
	name := result.prepared.candidate.name()
	tp := result.prepared.candidate.tp
	restoreUnattemptedStartCircuitBreaker(result, sessFront, stderr)
	// A capacity refusal is checked first, ahead of every failure arm
	// including the terminal-error classifier: the endpoint refused, so
	// nothing about this session is terminal or crash-looping.
	// Gated on err: an async commit can still convert a refused start into
	// a converged success once a matching runtime is found.
	if result.err != nil && (result.capacityRefused || result.capacityValve) {
		recordCapacityRefusedTrace(result, trace)
	}
	if result.err != nil && result.capacityRefused {
		commitCapacityRefusal(result, sessFront, wave, stderr)
		return startCommitFailed
	}
	// Session startup is not yet safe to decide — back off silently without
	// recording failure. The reconciler will retry on the next patrol tick.
	if startOutcomeDefersCommit(result.outcome) || startResultRequiresStoreOnlyCommit(result) {
		switch {
		case startResultRestoresPreWakeIdentity(result):
			// The runtime was not created by this attempt. Restore lifecycle
			// facts and its full prior incarnation in one fenced write.
			restorePreWakeStateWithIdentity(result.prepared, sessFront, stderr, true, startResultRequiresFencedIdentityRestore(result))
		case result.prepared.preWakeUndo.written != nil && !result.providerStartCalled && !result.providerStartMayHaveBeenCalled:
			// The attempted identity stays minted, but lifecycle fields and the
			// in-flight marker return to their pre-wake state only when this
			// attempt did not call the provider. If an abandoned call may still
			// hold the session mutation lock or may have created a runtime, preserve
			// PreWake lifecycle state and release only its lease.
			restorePreWakeState(result.prepared, sessFront, stderr)
			clearPendingStartInFlightLease(info.ID, sessFront, stderr)
		case result.prepared.preWakeUndo.written != nil:
			clearPendingStartInFlightLease(info.ID, sessFront, stderr)
		}
		if result.prepared.preWakeUndo.written == nil && !startResultRestoresPreWakeIdentity(result) {
			// This path did not run PreWake, so the failed start does not own an
			// in-flight marker to restore. Release the lease and keep the retry
			// from being blocked behind this completed attempt.
			clearPendingStartInFlightLease(info.ID, sessFront, stderr)
		}
		// A deferral on unknown attribution spares the runtime, not the
		// crash-loop accounting: a provider Start that failed still delays the
		// next one. A collision with an existing session is not a start failure.
		if result.unattributedErr != nil && result.providerStartCalled && !errors.Is(result.unattributedErr, runtime.ErrSessionExists) {
			recordStartupHealthFailure(info, name, tp.TemplateName, result.unattributedErr, sessFront, clk, rec, stderr)
		}
		logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, string(result.outcome), result.started, result.finished, result.unattributedErr, result.phases)
		return startCommitFailed
	}
	if result.err != nil {
		commitStartFailure(result, sessFront, clk, rec, wave, stderr, trace)
		return startCommitFailed
	}
	metadata := startCommitPatch(&result.prepared, info, clk.Now())
	if startResultRestoresPreWakeIdentity(result) {
		// The start result either attributed reuse to the pre-PreWake
		// incarnation or deferred before any provider-start decision after
		// unanswered pre-PreWake liveness. Unmint its full input fence and wake
		// marker in the same fenced success commit, while applying the normal
		// awake/configuration convergence patch.
		for _, key := range []string{"generation", "instance_token", "continuation_epoch", "continuation_reset_pending", "last_woke_at"} {
			metadata[key] = result.prepared.preWakeUndo.before[key]
		}
		maps.Copy(metadata, sessionpkg.ClearWakeRequestPatch())
	}
	mcp, err := startCommitMCPPatch(&result.prepared, info)
	if err != nil {
		clearPendingStartInFlightLease(info.ID, sessFront, stderr)
		fmt.Fprintf(stderr, "session reconciler: encoding MCP snapshot for %s: %v\n", name, err) //nolint:errcheck
		logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, "metadata_encode_failed", result.started, result.finished, err, result.phases)
		return startCommitFailed
	}
	for k, v := range mcp {
		metadata[k] = v
	}
	if err := sessionpkg.PersistRuntimeMCPServersSnapshot(result.prepared.cfg.Env["GC_CITY_PATH"], info.ID, result.prepared.cfg.MCPServers); err != nil {
		clearPendingStartInFlightLease(info.ID, sessFront, stderr)
		fmt.Fprintf(stderr, "session reconciler: storing runtime MCP snapshot for %s: %v\n", name, err) //nolint:errcheck
		logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, "runtime_mcp_snapshot_failed", result.started, result.finished, err, result.phases)
		return startCommitFailed
	}
	applied, err := sessFront.CommitStartedIfCurrentUnder(context.Background(), info, metadata, result.prepared.candidate.lease, sessionpkg.StartCommitRefusingHolds())
	if errors.Is(err, sessionpkg.ErrStartCommitHeld) {
		// An operator's suspend landed while the start ran (CONTRACT S1
		// v5.6, §12.2 row 65): nothing commits, the in-flight lease is still
		// this start's to release, and the caller stops the runtime it
		// spawned as a stale start's.
		clearPendingStartInFlightLease(info.ID, sessFront, stderr)
		fmt.Fprintf(stderr, "session reconciler: discarding the start of %s: %v\n", name, err) //nolint:errcheck
		logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, "user_held", result.started, result.finished, nil, result.phases)
		return startCommitStale
	}
	if err != nil {
		clearPendingStartInFlightLease(info.ID, sessFront, stderr)
		fmt.Fprintf(stderr, "session reconciler: storing hashes for %s: %v\n", name, err) //nolint:errcheck
		if trace != nil {
			trace.RecordMutation(TraceSiteMutationBeadMetadata, TraceReasonUnknown, TraceOutcomeFailed, "metadata_batch", info.ID, "started_config_hash", traceRecordPayload{
				"wave":     wave,
				"error":    err.Error(),
				"template": tp.TemplateName,
				"before":   "",
				"after":    result.prepared.coreHash,
				"field":    "started_config_hash",
			})
		}
		// The runtime started, but we failed to persist metadata
		// (including the state transition to active). Report failure so
		// the reconciler retries on the next tick rather than leaving
		// the session stuck in "creating" where it gets orphan-drained.
		logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, "metadata_batch_failed", result.started, result.finished, err, result.phases)
		return startCommitFailed
	}
	if !applied {
		// Unlike every other non-success return here, this one deliberately does
		// NOT clearPendingStartInFlightLease: the lease is no longer ours. A
		// rollback that won the race already cleared last_woke_at itself via
		// preCloseClears, and where a newer incarnation won instead the lease is
		// now that incarnation's — clearing here would clobber a successor's.
		logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, "stale_async_start", result.started, result.finished, nil, result.phases)
		return startCommitStale
	}
	// A successful, durably-committed start clears any accrued startup-health
	// episode for this session name (ga-o04bfr.1.1). Skipped when there is
	// nothing to clear so a healthy session's first-ever start does not mint
	// a startup-health-episode bead it will never need.
	if prior, loadErr := sessFront.LoadStartupHealthEpisode(startupHealthEpisodeKey(info, name)); loadErr != nil {
		fmt.Fprintf(stderr, "session reconciler: loading startup-health episode for %s: %v\n", name, loadErr) //nolint:errcheck
	} else if prior.ConsecutiveCount != 0 || !prior.QuarantinedUntil.IsZero() {
		cleared := sessionpkg.ClearStartupHealthEpisode(startupHealthEpisodeKey(info, name))
		if saveErr := sessFront.SaveStartupHealthEpisode(cleared); saveErr != nil {
			fmt.Fprintf(stderr, "session reconciler: clearing startup-health episode for %s: %v\n", name, saveErr) //nolint:errcheck
		}
		// Clear the mirrored count/kind alongside the episode itself so a
		// recovered session does not keep showing stale "quarantined"
		// metadata on its visible row (ga-em8g4o).
		if mirrorErr := mirrorStartupHealthEpisodeMetadata(sessFront, info.ID, cleared); mirrorErr != nil {
			fmt.Fprintf(stderr, "session reconciler: clearing mirrored startup-health metadata for %s: %v\n", name, mirrorErr) //nolint:errcheck
		}
	}
	clearLegacyPoolStartupHealthEpisode(info, name, sessFront, stderr)
	// Announce the wake only after the metadata batch has durably landed.
	// Emitting earlier lets a subscriber observe a session.woke for a start
	// whose commit then fails — a fact the store never recorded, since the
	// failure paths above report the start as failed and retry (ga-kmoj9c).
	fmt.Fprintf(stdout, "Woke session '%s'\n", tp.DisplayName()) //nolint:errcheck
	rec.Record(events.Event{
		Type:      events.SessionWoke,
		Actor:     "gc",
		Subject:   tp.DisplayName(),
		SessionID: info.ID,
	})
	telemetry.RecordAgentStart(context.Background(), name, tp.DisplayName(), nil)
	if trace != nil {
		trace.RecordMutation(TraceSiteMutationBeadMetadata, TraceReasonUnknown, TraceOutcomeSuccess, "metadata_batch", info.ID, "started_config_hash", traceRecordPayload{
			"wave":     wave,
			"template": tp.TemplateName,
			"before":   "",
			"after":    result.prepared.coreHash,
			"field":    "started_config_hash",
		})
	}
	logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, string(result.outcome), result.started, result.finished, nil, result.phases)
	return startCommitSucceeded
}

// startCommitPatch is a successful start's commit patch for prepared on
// info at now: the hashes, and the transition of creating/asleep/drained
// beads to active, folded into one batch so the state write is atomic with
// the hash writes, the pending_create_claim clear and the
// creation_complete_at marker (the sweep never sees the claim gone before
// the marker lands; confirmPendingStart gates the state). The v2 start
// effect's commit writes the same patch (CONTRACT v5 S2).
func startCommitPatch(prepared *preparedStart, info sessionpkg.Info, now time.Time) sessionpkg.MetadataPatch {
	coreBreakdown := ""
	if bdj, err := json.Marshal(prepared.coreBreakdown); err == nil {
		coreBreakdown = string(bdj)
	}
	// S19 priming confirmation pair (write-only in Stage 2): stamped only
	// when this incarnation delivered the rendered startup prompt, on a start
	// that succeeded. Zero values ⇒ CommitStartedPatch emits no priming keys.
	primedAt := time.Time{}
	promptHash := ""
	if prepared.promptDelivered {
		primedAt = now
		promptHash = prepared.promptHash
	}
	patch := sessionpkg.CommitStartedPatch(sessionpkg.CommitStartedPatchInput{
		CoreHash:      prepared.coreHash,
		LiveHash:      prepared.liveHash,
		ProvisionHash: prepared.provisionHash,
		LaunchHash:    prepared.launchHash,
		CoreBreakdown: coreBreakdown,
		// The heal pass may already have projected "awake" onto this bead
		// before the commit landed; confirm from there too so the commit still
		// stamps state_reason=creation_complete (confirmStartCommitState).
		ConfirmState:            confirmStartCommitState(info.MetadataState),
		ClearSleepReason:        info.SleepReason != "",
		ClearPendingCreateClaim: shouldRollbackPendingCreateInfo(info),
		// A confirmed start opens a new awake interval, including one whose
		// bead heal already marked awake mid-start. Keyed on
		// startOpensAwakeInterval, not confirmStartCommitState: an already-awake
		// bead with an interval still open keeps its epoch (mirrors
		// recoverRunningPendingCreate).
		StartsAwakeInterval: startOpensAwakeInterval(info),
		Now:                 now,
		PrimedAt:            primedAt,
		PromptHash:          promptHash,
		RuntimeBinding:      prepared.runtimeBinding,
	})
	if prepared.candidate.reuseExistingRuntime {
		// This warm reuse skipped PreWake, so the success commit consumes the
		// request that admitted it in the same atomic write as awake state and
		// configuration hashes.
		maps.Copy(patch, sessionpkg.ClearWakeRequestPatch())
	}
	// The resume backstop (mc-bm1af): whether this incarnation was launched
	// as a resume, for a later rapid crash; a fresh launch starts a new
	// conversation, which ends the old one's run of resume failures. Written
	// only when they change.
	launch := ""
	if prepared.resumed {
		launch = "true"
	} else {
		maps.Copy(patch, resumeFailuresPatch(info, 0))
	}
	if launch != info.ResumeLaunch {
		patch["resume_launch"] = launch
	}
	return patch
}

// startCommitMCPPatch is a start commit's MCP keys for prepared on info: the
// encoded servers snapshot, when there is one or info stored one, and the
// MCP identity of an ACP session or one that recorded MCP state. The
// caller persists the runtime snapshot before it commits. The v2 start
// effect's launch commit writes the same keys.
func startCommitMCPPatch(prepared *preparedStart, info sessionpkg.Info) (sessionpkg.MetadataPatch, error) {
	snapshot, err := sessionpkg.EncodeMCPServersSnapshot(prepared.cfg.MCPServers)
	if err != nil {
		return nil, err
	}
	patch := sessionpkg.MetadataPatch{}
	if snapshot != "" || info.MCPServersSnapshot != "" {
		patch[sessionpkg.MCPServersSnapshotMetadataKey] = snapshot
	}
	if prepared.candidate.tp.IsACP || info.MCPIdentity != "" || info.MCPServersSnapshot != "" {
		identity := firstNonEmptyGCString(info.MCPIdentity, info.ConfiguredNamedIdentity, info.AgentName)
		if identity != "" || info.MCPIdentity != "" {
			patch[sessionpkg.MCPIdentityMetadataKey] = identity
		}
	}
	return patch, nil
}

// commitCapacityRefusal commits a start the serving endpoint refused. The
// launch never happened, so it undoes PreWake (restorePreWakeState): no
// rollback, no startup-health episode, no wake-failure accrual, and no
// conversation reset. A pending-create row stays open and keeps its place in
// the wake order.
func commitCapacityRefusal(result startResult, sessFront *sessionpkg.Store, wave int, stderr io.Writer) {
	name := result.prepared.candidate.name()
	tp := result.prepared.candidate.tp
	fmt.Fprintf(stderr, "session reconciler: starting %s: endpoint refused (capacity): %s\n", name, formatLifecycleError(result.err)) //nolint:errcheck
	telemetry.RecordAgentStart(context.Background(), name, tp.DisplayName(), result.err)
	restorePreWakeState(result.prepared, sessFront, stderr)
	logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, string(TraceOutcomeCapacityRefused), result.started, result.finished, result.err, result.phases)
}

// preWakeRestoredKeys are the lifecycle keys PreWake overwrites that a
// capacity refusal or a start that never reached the provider restores. The
// generation and token stay minted unless the caller positively attributes the
// live runtime to the exact prior incarnation.
var preWakeRestoredKeys = []string{
	"state", "sleep_reason", "detached_at", "continuation_reset_pending",
	"continuation_epoch", "wake_request", "wake_requested_at",
}

// preWakeRestoreAttempts bounds the restore's re-read when another writer
// lands between its read and its fenced write.
const preWakeRestoreAttempts = 3

// preWakeUndo records what one attempt's PreWake wrote and what each key held
// before, so a capacity refusal can put the row back.
type preWakeUndo struct {
	// token is the attempt's instance_token; the restore applies only to the
	// incarnation that made it.
	token string
	// written is PreWake's value for each restorable key, restore the value
	// before it.
	written, restore sessionpkg.MetadataPatch
	// before is the row PreWake read and class the disposition keys it
	// wrote: their undo is the cell's (UndoDisposition).
	before, class map[string]string
}

// newPreWakeUndo captures, from the row PreWake read and the batch it wrote,
// how to undo it. The in-flight lease (last_woke_at) goes back to empty. A
// claimless row's pending_create_started_at is restored too: PreWake stamps it
// fresh, while a claimed row keeps its episode marker.
func newPreWakeUndo(current sessionpkg.Info, persisted map[string]string, written sessionpkg.MetadataPatch) preWakeUndo {
	keys := append([]string{"last_woke_at"}, preWakeRestoredKeys...)
	if !current.PendingCreateClaim {
		keys = append(keys, "pending_create_started_at")
	}
	undo := preWakeUndo{
		written: make(sessionpkg.MetadataPatch, len(keys)),
		restore: make(sessionpkg.MetadataPatch, len(keys)),
		before:  persisted,
		class:   written,
	}
	for _, key := range keys {
		value, ok := written[key]
		if !ok {
			continue
		}
		undo.written[key] = value
		undo.restore[key] = persisted[key]
	}
	undo.restore["last_woke_at"] = ""
	return undo
}

// restorePreWakeState undoes a refused or failed start's PreWake, so the
// reconciler does not later heal a never-launched "creating" row into a
// conversation reset, reap it as stale, or lose an explicit wake. Under the session mutation lock
// it re-reads the row and restores each key only while it still holds the
// value PreWake wrote: anything written since (a suspend, a wait hold, a new
// wake request, a newer attempt's lease) wins. Nothing is written to a closed
// row or to another incarnation's row. The restore is one Update fenced on the
// re-read revision (Store.UpdateMetadataFenced), so an out-of-process writer
// landing after the re-read is not overwritten; on stores without conditional
// writes only that read-to-write window stays unfenced.
func restorePreWakeState(prepared preparedStart, sessFront *sessionpkg.Store, stderr io.Writer) {
	restorePreWakeStateWithIdentity(prepared, sessFront, stderr, false, false)
}

// restorePreWakeStateWithIdentity restores lifecycle fields and, when
// requested, the complete prior incarnation in one write. A full unmint is
// required because runtime input fences include generation, token and
// continuation epoch together. Positive attribution keeps the historical
// held-lease behavior on no-CAS stores; the stricter T1 restore requires the
// same held runtime-name lease to be fenced by a conditional write. If that
// conditional writer is unavailable, the T1 path restores lifecycle fields
// and clears the in-flight marker while retaining the attempted identity.
func restorePreWakeStateWithIdentity(prepared preparedStart, sessFront *sessionpkg.Store, stderr io.Writer, restoreIdentity, requireFencedIdentity bool) {
	id := strings.TrimSpace(prepared.candidate.info.ID)
	undo := prepared.preWakeUndo
	if id == "" || sessFront == nil || undo.written == nil {
		return
	}
	identityLeaseRefused := false
	identityFenceUnavailable := false
	err := sessionpkg.WithSessionMutationLock(id, func() error {
		_, err := sessFront.UpdateMetadataFenced(id, preWakeRestoreAttempts, func(current sessionpkg.Info, persisted sessionpkg.PersistedResponse) sessionpkg.MetadataPatch {
			if persisted.Status == "closed" || current.InstanceToken != undo.token {
				return nil
			}
			identityWriteAllowed := restoreIdentity
			if restoreIdentity {
				// A later supported starter of the minted identity cannot race this
				// rollback while the runtime-name lease is held. Every full restore
				// requires the record on this deciding row revision; only the strict
				// T1 mode additionally requires conditional-write fencing.
				lease := prepared.candidate.lease
				if lease == nil || !lease.HeldAt(time.Now()) || !lease.HoldsMeta(persisted.Metadata) {
					identityLeaseRefused = true
					return nil
				}
				if requireFencedIdentity && !lease.Fenced() {
					identityFenceUnavailable = true
					identityWriteAllowed = false
				}
				attemptedFence, attemptedOK := sessionpkg.InputFenceFor(prepared.candidate.info)
				currentFence, currentOK := sessionpkg.InputFenceFor(current)
				if !attemptedOK || !currentOK || currentFence != attemptedFence {
					return nil
				}
				for _, key := range []string{"continuation_reset_pending", "last_woke_at"} {
					if written, ok := undo.written[key]; ok && persisted.Metadata[key] != written {
						return nil
					}
				}
			}
			patch := make(sessionpkg.MetadataPatch, len(undo.restore))
			for key, value := range undo.restore {
				if requireFencedIdentity && !identityWriteAllowed && key == "continuation_epoch" {
					continue
				}
				if written := undo.written[key]; persisted.Metadata[key] == written && value != written {
					patch[key] = value
				}
			}
			patch = sessionpkg.UndoDisposition(undo.before, undo.class, persisted.Metadata).Into(id, patch)
			if identityWriteAllowed {
				for _, key := range []string{"generation", "instance_token", "continuation_epoch", "continuation_reset_pending", "last_woke_at"} {
					patch[key] = undo.before[key]
				}
			}
			return patch
		})
		return err
	})
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "session reconciler: restoring pre-wake state for %s: %v\n", prepared.candidate.name(), err) //nolint:errcheck
	case identityLeaseRefused:
		fmt.Fprintf(stderr, "session reconciler: restoring prior identity for %s: runtime lease is not held on the row\n", prepared.candidate.name()) //nolint:errcheck
	case identityFenceUnavailable:
		fmt.Fprintf(stderr, "session reconciler: restoring prior identity for %s: conditional-write fence unavailable; restored lifecycle state only\n", prepared.candidate.name()) //nolint:errcheck
	}
}

// recordCapacityRefusedTrace records one refused start with the endpoint's
// breaker state after the refusal. It is a baseline record so refusals stay
// visible without a template trace arm.
func recordCapacityRefusedTrace(result startResult, trace *sessionReconcilerTraceCycle) {
	ticket := result.prepared.capacityTicket
	if trace == nil || ticket == nil {
		return
	}
	fields := traceRecordPayload{
		"template":            result.prepared.candidate.tp.TemplateName,
		"session_name":        result.prepared.candidate.name(),
		"endpoint":            string(ticket.key),
		"probe":               ticket.probe,
		"breaker_state_after": ticket.stateAfter.String(),
		"capacity_valve":      result.capacityValve,
		"error":               formatLifecycleError(result.err),
	}
	var capErr *runtime.CapacityError
	if errors.As(result.err, &capErr) {
		fields["exit_code"] = capErr.ExitCode
		fields["source"] = capErr.Source
	}
	trace.RecordControllerOperation(TraceSiteLifecycleStartCapacityRefused, TraceReasonStart, TraceOutcomeCapacityRefused, "capacity_refused", result.finished.Sub(result.started), fields)
}

// commitStartFailure performs the failure-path side effects for a start that
// returned an error: startup rate-limit quarantine, pending-create rollback, or
// wake-failure accounting, plus the matching trace and log records. It is split
// out of commitStartResultTraced to keep the success path legible; the caller
// returns startCommitFailed after invoking it.
func commitStartFailure(result startResult, sessFront *sessionpkg.Store, clk clock.Clock, rec events.Recorder, wave int, stderr io.Writer, trace *sessionReconcilerTraceCycle) {
	info := result.prepared.candidate.info
	name := result.prepared.candidate.name()
	tp := result.prepared.candidate.tp
	fmt.Fprintf(stderr, "session reconciler: starting %s: %s\n", name, formatLifecycleError(result.err)) //nolint:errcheck
	// Every exit from this function is a failed start attempt, so record it
	// here once rather than at each arm below — mirrors the single call site
	// on the success path (commitStartResultTraced) and closes the gap where
	// a start failure (e.g. a folder-trust-dialog abort on the rollback-pending
	// arm below) never reached gc.agent.starts.total at all.
	telemetry.RecordAgentStart(context.Background(), name, tp.DisplayName(), result.err)
	if reason := runtime.ProviderTerminalErrorReason(result.err.Error()); reason != "" {
		if result.rollbackPending && !releaseRowOwnedRuntime(info, result.provider, stderr, nil, nil) {
			// The runtime teardown could not be confirmed, so the row must stay
			// OPEN in its pending-create state: marking the terminal error would
			// park it asleep with its claim cleared, where neither reconciler
			// rollback path retries the teardown and the box is unaddressable
			// once the row later closes. The lease-expired pending-create
			// rollback retries the teardown and closes it (ga-vcjr9).
			logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, string(result.outcome), result.started, result.finished, result.err, result.phases)
			return
		}
		// This runs on the async start goroutine, and this failure arm is terminal
		// (logs + returns), so any write-returns-Info fold is discarded — never assign
		// it back into infoByID (the tick's map, out of scope here).
		if result.rollbackPending {
			// The runtime was already torn down (or is not bead-scoped) above. The
			// terminal mark rides the fenced rollback transaction instead of
			// preceding it: the mark clears pending_create_claim, which the rollback
			// fence (PendingCreateLease.CanRollback) requires, so a mark written
			// first turns the rollback into a silent no-op (ga-z8yi2j).
			rollbackPendingCreateMarkingTerminal(context.Background(), info, sessFront, clk.Now().UTC(), reason, stderr)
		} else if _, markErr := markProviderTerminalError(result.prepared.candidate.info, sessFront, clk, reason); markErr != nil {
			fmt.Fprintf(stderr, "session reconciler: marking terminal provider error for %s: %v\n", name, markErr) //nolint:errcheck
		}
		if trace != nil {
			trace.RecordOperation(TraceSiteLifecycleStartTerminalProviderError, TraceReasonStart, result.outcome, "", tp.TemplateName, name, 0, result.withPrepareTimings(traceRecordPayload{
				"error":  formatLifecycleError(result.err),
				"reason": reason,
			}))
		}
		logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, string(result.outcome), result.started, result.finished, result.err, result.phases)
		return
	}
	if result.rateLimitScreen {
		// Terminal failure arm; discard the fold (see the terminal-provider-error note
		// above). The persist lands via recordRateLimitQuarantine's ApplyPatchInfo.
		if _, rlErr := recordRateLimitQuarantine(result.prepared.candidate.info, sessFront, clk); rlErr != nil {
			fmt.Fprintf(stderr, "session reconciler: recording startup rate-limit hold for %s: %v\n", name, rlErr) //nolint:errcheck
			if trace != nil {
				trace.RecordOperation(TraceSiteLifecycleStartRateLimitHold, TraceReasonStart, TraceOutcomeHoldDeferred, "", tp.TemplateName, name, 0, result.withPrepareTimings(traceRecordPayload{
					"error": formatLifecycleError(result.err),
					"cause": rlErr.Error(),
				}))
			}
			logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, string(result.outcome), result.started, result.finished, result.err, result.phases)
			return
		}
		if trace != nil {
			trace.RecordOperation(TraceSiteLifecycleStartRateLimitHold, TraceReasonStart, TraceOutcomeHeld, "", tp.TemplateName, name, 0, result.withPrepareTimings(traceRecordPayload{
				"error": formatLifecycleError(result.err),
			}))
		}
		logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, string(result.outcome), result.started, result.finished, result.err, result.phases)
		return
	}
	if result.rollbackPending {
		if errors.Is(result.err, context.DeadlineExceeded) {
			rec.Record(events.Event{
				Type:    events.SessionColdStartTimeout,
				Actor:   "controller",
				Subject: name,
				Message: fmt.Sprintf("session %q cold start timed out", name),
			})
		}
		// A rolled-back pending create is closed and recreated fresh on the
		// next tick, so it deliberately does not record a wake failure (see
		// TestReconcileSessionBeads_RollsBackPendingCreateOnProviderError).
		// Genuine wake-failure accounting happens on the non-rollback path
		// below via recordWakeFailure. It does, however, accrue a
		// session-name-keyed startup-health episode: unlike wake-failure
		// accounting (keyed to this bead's own metadata, reset when the
		// bead closes and is recreated), the episode survives the
		// pending-create bead's replacement so a session name that never
		// gets past pending-create still quarantines (ga-o04bfr.1.1).
		if trace != nil {
			trace.RecordOperation(TraceSiteLifecycleStartRollback, TraceReasonStart, result.outcome, "", tp.TemplateName, name, 0, result.withPrepareTimings(traceRecordPayload{
				"error": formatLifecycleError(result.err),
			}))
		}
		recordStartupHealthFailure(info, name, tp.TemplateName, result.err, sessFront, clk, rec, stderr)
		if !result.prepared.candidate.configured || result.diedDuringStartup {
			// A configured named session (declared via [[named_session]]) must
			// survive a single transient start failure mid pending-create (e.g.
			// a gc suspend/resume cycle) so the reconciler can retry it, instead
			// of being destructively closed with its session_name cleared — see
			// TestReconcileSessionBeads_RollsBackPendingCreatePreservesConfiguredNamedSession.
			// An orphaned (unconfigured) pending-create still rolls back here,
			// per TestReconcileSessionBeads_RollsBackPendingCreateOnProviderError.
			// A configured session that DID start but then died during its
			// post-start liveness check (diedDuringStartup) still rolls back
			// here: it actually launched and exited, so the stale pending-create
			// must clear for a fresh attempt next tick, matching base's fast
			// recovery — see TestGastown_Reconciler_SessionRestartsAfterExit.
			if releaseRowOwnedRuntime(info, result.provider, stderr, nil, nil) {
				rollbackPendingCreate(context.Background(), info, sessFront, clk.Now().UTC(), stderr)
			}
		} else {
			// The preserved row keeps its claim and identity, not this
			// attempt's in-flight lease: the attempt is over, and a lease left
			// behind holds the retry as start_in_flight until
			// startup_timeout+7s has passed (ga-vohht8). The startup-health
			// episode recorded above still bounds a crash loop.
			clearPendingStartInFlightLease(info.ID, sessFront, stderr)
		}
		logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, string(result.outcome), result.started, result.finished, result.err, result.phases)
		return
	}
	// The failed attempt is over: restore the lifecycle fields PreWake changed,
	// but retain its newly minted token/generation unless attribution proved the
	// prior runtime is still alive. A relaunch of an abandoned creating row must
	// keep its marker so the stale-creating reaper cannot close it before retry.
	undo := result.prepared.preWakeUndo
	relaunched := sessionpkg.State(strings.TrimSpace(undo.restore["state"])) == sessionpkg.StateCreating
	switch {
	case startResultRestoresPreWakeIdentity(result):
		restorePreWakeStateWithIdentity(result.prepared, sessFront, stderr, true, startResultRequiresFencedIdentityRestore(result))
	case undo.written != nil && !relaunched:
		restorePreWakeState(result.prepared, sessFront, stderr)
	case undo.written == nil:
		if err := sessFront.SetMarker(info.ID, "last_woke_at", ""); err != nil {
			fmt.Fprintf(stderr, "session reconciler: clearing last_woke_at for %s: %v\n", name, err) //nolint:errcheck
		}
	}
	// tp.DisplayName() is the exact identity the start counter records, so a
	// quarantine triggered by repeated start failures joins the start series
	// even for a namepool-themed pool instance whose bead predates agent_name.
	// The candidate.info twin is coherent for the reads recordWakeFailure makes
	// (WakeAttemptsMetadata / SessionKey / StartedConfigHash — the last two reflecting
	// buildPreparedStart's stale-resume clears / session_key mint via the
	// prepareStartCandidateForCity + refreshAsyncStartResult coherence refresh).
	// The start lease is released by the async caller after this commit. Terminal
	// failure arm; discard the fold (never assign back into
	// infoByID — this is the async start goroutine). The persist lands via
	// recordWakeFailure's ApplyPatchInfo/SetMarker writes.
	rf := startResumeFailure(result.prepared.resumed, result.diedDuringStartup, result.prepared.candidate.info.SessionKey, result.err, result.diedPane)
	_ = recordWakeFailure(result.prepared.candidate.info, result.prepared.transcriptRoots, sessFront, clk, tp.DisplayName(), rf, rec)
	if trace != nil {
		trace.RecordOperation(TraceSiteLifecycleStartFailed, TraceReasonStart, result.outcome, "", tp.TemplateName, name, 0, result.withPrepareTimings(traceRecordPayload{
			"error": formatLifecycleError(result.err),
		}))
	}
	logLifecycleOutcome(stderr, "start", wave, name, tp.TemplateName, string(result.outcome), result.started, result.finished, result.err, result.phases)
}

// recordStartupHealthFailure accrues one failed start on the session's
// startup-health episode, which quarantines the name once it reaches
// defaultMaxWakeAttempts, stamps the per-failure retry backoff, and emits the
// once-per-episode startup-health alert on crossing the threshold.
func recordStartupHealthFailure(info sessionpkg.Info, name, template string, err error, sessFront *sessionpkg.Store, clk clock.Clock, rec events.Recorder, stderr io.Writer) {
	episodeKey := startupHealthEpisodeKey(info, name)
	prior, loadErr := sessFront.LoadStartupHealthEpisode(episodeKey)
	if loadErr != nil {
		fmt.Fprintf(stderr, "session reconciler: loading startup-health episode for %s: %v\n", name, loadErr) //nolint:errcheck
		return
	}
	prior.SessionName = episodeKey
	kind := sessionpkg.FailureKindOther
	if errors.Is(err, context.DeadlineExceeded) {
		kind = sessionpkg.FailureKindTimeout
	}
	episode := sessionpkg.RecordStartupFailure(prior, kind, err.Error(), clk.Now(), defaultMaxWakeAttempts, defaultQuarantineDuration)
	// Stamp the retry backoff (caller-owned policy, see
	// RecordStartupFailure's contract). Below the quarantine threshold
	// this is the ONLY thing bounding the retry cadence, and it is
	// what turns an indefinite ~65s respawn loop into a capped one.
	episode.BackoffUntil = startupBackoffUntil(episode.ConsecutiveCount, clk.Now())
	// Escalate exactly once per episode. RecordStartupFailure raises
	// the disposition to pending on crossing the threshold and never
	// regresses it from sent, so this fires on the threshold failure
	// only. The event is recorded BEFORE the disposition is persisted:
	// if the save below fails, the next failure re-alerts rather than
	// losing the escalation entirely. At-least-once is the right
	// failure mode for an alert whose whole purpose is that 42 silent
	// hours never happen again.
	episode = emitStartupHealthAlert(rec, stderr, episode, template)
	if saveErr := sessFront.SaveStartupHealthEpisode(episode); saveErr != nil {
		fmt.Fprintf(stderr, "session reconciler: saving startup-health episode for %s: %v\n", name, saveErr) //nolint:errcheck
	}
}

// recoverRunningPendingCreate heals an already-active bead whose
// pending_create_claim flag was left set after a partial write on a prior tick.
// Returns (true, metadata) when the heal was persisted, (true, nil) when it
// is deferred because another holder has the runtime lease, and (false, nil)
// on any other early-out or failure. The caller folds the returned metadata
// onto the typed snapshot via ApplyPatch (nil is a no-op).
//
// The heal is a start's commit, so it runs under the runtime lease like one
// (I-LEASE): taken without waiting before the rebuild's writes, and the
// commit is refused once the lease was taken over. Like the async commit, it
// refuses a row an operator suspended (StartCommitRefusingHolds) and stops
// the start's runtime through sp, as a stale start's (CONTRACT S1 v5.6,
// §12.2 row 65).
func recoverRunningPendingCreate(
	cityPath string,
	info sessionpkg.Info,
	tp TemplateParams,
	cfg *config.City,
	store beads.Store,
	sp runtime.Provider,
	clk clock.Clock,
	stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
) (bool, map[string]string) {
	if strings.TrimSpace(info.ID) == "" || store == nil {
		return false, nil
	}
	var lease *sessionpkg.RuntimeLease
	if name := strings.TrimSpace(info.SessionName); name != "" {
		held, release, err := tryRuntimeLease(store, cityPath, name, info.ID, sessionpkg.RuntimeLeaseTTLFor(cfg))
		if err != nil {
			if trace != nil {
				trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonPendingCreateRecoveryInFlight, TraceOutcomeDeferred, tp.TemplateName, tp.SessionName, traceRecordPayload{
					"error": err.Error(),
				})
			}
			return errors.Is(err, sessionpkg.ErrRuntimeLeaseBusy), nil
		}
		defer release()
		lease = held
	}
	// The rebuild reads template_overrides / trigger-bead env + the
	// start-prep metadata off the candidate's typed twin, so thread the caller's
	// coherent infoByID snapshot in. It returns the post-mutation Info even on error:
	// any persisted start-prep mutation (a stale-resume started_config_hash clear
	// before a session-key/instance-token mint error) is folded onto it the moment it
	// lands, so the abort residue below matches the store.
	prepared, partialInfo, err := buildPreparedStartWithWorkDirResolver(startCandidate{info: info, tp: tp}, "", cfg, store, nil, dispatchOptionSources{adopts: true})
	if err != nil {
		if trace != nil {
			trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonPendingCreateRebuildFailed, TraceOutcomeFailed, tp.TemplateName, tp.SessionName, traceRecordPayload{
				"error": err.Error(),
			})
		}
		// Fold the residue from the store-coherent post-mutation Info (not the pre-prep
		// input): buildPreparedStart may have persisted the stale-resume started_config_hash
		// clear before erroring, and the same-tick config-drift gate + config-drift repair
		// read infoByID.StartedConfigHash — they must see the "" the store already holds,
		// not the stale pre-prep hash. Pre-R4 the raw-bead mirror carried this; now the
		// threaded partialInfo does.
		return false, pendingCreateResidueFold(partialInfo)
	}
	coreBreakdown := ""
	if bdj, err := json.Marshal(prepared.coreBreakdown); err == nil {
		coreBreakdown = string(bdj)
	}
	// Fall back to wall clock if the caller didn't inject one — the marker
	// is load-bearing for the post-create sweep guard, so leaving it unset
	// would re-open the crash/recovery spin-loop window.
	var now time.Time
	if clk != nil {
		now = clk.Now()
	} else {
		now = time.Now()
	}
	// S19 priming pair (write-only in Stage 2). The rebuild re-derives prepared
	// from current durable state; a pre-commit crash left started_config_hash="",
	// so firstStart is true and prepared.promptDelivered mirrors the original
	// launch's delivery. If config changed since, promptHash describes the
	// current rendered prompt — consistent with this site stamping current
	// hashes. Zero values ⇒ no priming keys emitted.
	primedAt := time.Time{}
	promptHash := ""
	if prepared.promptDelivered {
		primedAt = now
		promptHash = prepared.promptHash
	}
	metadata := sessionpkg.CommitStartedPatch(sessionpkg.CommitStartedPatchInput{
		CoreHash:      prepared.coreHash,
		LiveHash:      prepared.liveHash,
		ProvisionHash: prepared.provisionHash,
		LaunchHash:    prepared.launchHash,
		CoreBreakdown: coreBreakdown,
		// WI-6 R3: state/sleep_reason read off the caller's coherent infoByID
		// snapshot (Info.MetadataState is the raw state metadata verbatim, so the
		// confirmPendingStart / StateAwake / sleep_reason checks are byte-identical
		// to the former raw session.Metadata reads) — the two transitional W6
		// lockstep mirrors that kept this raw read coherent are gone. An active
		// row is confirmed too: heal leaves the claimed residue of a commit that
		// stopped part way active (healStatePatchWithRollbackInfo), and that
		// commit may not have landed the state_reason the post-create demand
		// floor reads.
		ConfirmState:     confirmStartCommitState(info.MetadataState) || sessionpkg.State(strings.TrimSpace(info.MetadataState)) == sessionpkg.StateActive,
		ClearSleepReason: info.SleepReason != "",
		// recoverRunningPendingCreate's caller (session_reconciler.go)
		// already gates entry on shouldRollbackPendingCreateInfo(info), so
		// at this point the claim is guaranteed to be set — hard-code the
		// clear rather than re-evaluating the same predicate.
		ClearPendingCreateClaim: true,
		// Recovering an already-awake runtime must not reset an in-flight
		// awake interval, but a start whose commit never landed has none to
		// keep, so stamp one unless an open interval is already on the bead.
		StartsAwakeInterval: startOpensAwakeInterval(info),
		Now:                 now,
		PrimedAt:            primedAt,
		PromptHash:          promptHash,
		// The runtime is already live: record the thread it hosts the
		// session in, as every confirmed start does.
		RuntimeBinding: startedRuntimeBinding(context.Background(), cityPath, sp, prepared.candidate.name()),
	})
	lockCtx, cancelLock := tickSessionLockContext(context.Background())
	defer cancelLock()
	applied, err := sessionFrontDoor(store).CommitStartedIfCurrentUnder(lockCtx, prepared.candidate.info, metadata, lease, sessionpkg.StartCommitRefusingHolds())
	if errors.Is(err, sessionpkg.ErrSessionMutationBusy) {
		// Another goroutine holds the session's mutation lock past the tick's
		// bounded wait, and the commit did not run. As on the commit-error path,
		// the start-prep residue buildPreparedStart already persisted (an
		// instance_token mint, a stale-resume clear) is folded so the snapshot
		// matches the store; only the commit is deferred to the next tick.
		fmt.Fprintf(stderr, "session reconciler: pending-create recovery of %s skipped: session mutation lock busy\n", tp.SessionName) //nolint:errcheck
		trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonPendingCreateRecoveryLockBusy, TraceOutcomeSkipped, tp.TemplateName, tp.SessionName, nil)
		return false, pendingCreateResidueFold(prepared.candidate.info)
	}
	if errors.Is(err, sessionpkg.ErrStartCommitHeld) {
		// An operator suspended the row before its start committed (CONTRACT
		// S1 v5.6, §12.2 row 65): the heal never stamps the start over the
		// hold, and the runtime the suspend did not stop is stopped as the
		// start's own, under the lease still held.
		stopStaleAsyncStartRuntime(startResult{prepared: *prepared}, sp, stderr)
		if trace != nil {
			trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonPendingCreateSuperseded, TraceOutcomeSkipped, tp.TemplateName, tp.SessionName, traceRecordPayload{
				"user_held": true,
			})
		}
		return true, pendingCreateResidueFold(prepared.candidate.info)
	}
	if err != nil {
		if trace != nil {
			trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonPendingCreateCommitFailed, TraceOutcomeFailed, tp.TemplateName, tp.SessionName, traceRecordPayload{
				"error": err.Error(),
			})
		}
		// buildPreparedStart succeeded, so its folds (stale-resume clear + instance_token
		// mint) are on prepared.candidate.info — fold the residue from there.
		return false, pendingCreateResidueFold(prepared.candidate.info)
	}
	if !applied {
		// CommitStartedIfCurrentUnder refused: a newer incarnation, a rollback
		// or a lease takeover won the race. Record it like every sibling early-out here and like
		// the reconciler's own not-applied rollback site — a silently fenced
		// heal that leaves no decision row is indistinguishable in a trace
		// from one that was never attempted.
		if trace != nil {
			trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonPendingCreateSuperseded, TraceOutcomeSkipped, tp.TemplateName, tp.SessionName, nil)
		}
		return false, nil
	}
	// buildPreparedStart mints instance_token onto the twin + store (SetMarker) when
	// it was empty — a residue outside CommitStartedPatch. Carry it in the returned
	// fold batch so the caller's snapshot reflects it: the Phase-2 drain scan reads
	// info.InstanceToken (verifiedStop). Already persisted, so this augments only the
	// returned fold, not the store write.
	if tok := prepared.candidate.info.InstanceToken; tok != "" {
		metadata["instance_token"] = tok
	}
	trace.RecordDecision(TraceSiteReconcilerPendingCreate, TraceReasonPendingCreateHealed, TraceOutcomeHealed, tp.TemplateName, tp.SessionName, nil)
	return true, metadata
}

// pendingCreateResidueFold returns the buildPreparedStart residue that
// recoverRunningPendingCreate must carry on the paths that abort before
// CommitStartedPatch persists, so the caller's snapshot matches the raw bead
// buildPreparedStart already mutated:
//   - the stale-resume started_config_hash clear (clearStaleResumeKeyMetadata
//     writes it to the raw bead + store outside any folded batch) — the
//     forward-pass config-drift gate reads info.StartedConfigHash (Step 5a),
//     and a "" hash must skip that block (startup-window, #127), so the snapshot
//     must not keep the stale pre-tick hash. Its current value is folded: the
//     clear ("") when the guard fired, or the unchanged original (a no-op fold)
//     otherwise. Always present, so the returned batch is never nil.
//   - the instance_token mint (only when set) — the Phase-2 drain scan reads
//     info.InstanceToken (verifiedStop, Step 2b) and must not see a stale "".
//
// The other two clearStaleResumeKeyMetadata keys are not folded here on purpose:
//   - session_key: no same-tick Info reader.
//   - continuation_reset_pending: the awake scan reads info.ContinuationResetPending
//     (a Step-3 read, NOT introduced by 5a). Its residue can defer the
//     continuation-reset classification by one self-healing tick when the session
//     carries a durable reset_committed_at (RestartRequestPatch stamps it; no path
//     clears it) — a pre-existing Step-3/6d coherence gap, #2345-class, that 5a
//     neither introduces nor changes. Threading it would alter awake-scan behavior
//     versus the current snapshot and belongs to that separate cleanup, not this
//     commit. It self-heals on the next tick's store reload.
func pendingCreateResidueFold(info sessionpkg.Info) map[string]string {
	fold := map[string]string{"started_config_hash": info.StartedConfigHash}
	if tok := info.InstanceToken; tok != "" {
		fold["instance_token"] = tok
	}
	return fold
}

// shouldRollbackPendingCreateInfo reports whether a session still holds its
// pending_create_claim. Info.PendingCreateClaim projects the trimmed
// pending_create_claim == "true" flag. It is the sole form (the raw sibling was
// deleted in WI-6 R4).
func shouldRollbackPendingCreateInfo(i sessionpkg.Info) bool {
	return i.PendingCreateClaim
}

// pendingCreateAttribution is whether a runtime found under a pending create's
// session name is that create's own. A destructive caller acts only on a
// definite answer: a stop or kill needs ours, a rollback that frees the name
// needs foreign, and both defer on unknown.
type pendingCreateAttribution int

const (
	// pendingCreateRuntimeOurs: the runtime is this pending create's
	// incarnation.
	pendingCreateRuntimeOurs pendingCreateAttribution = iota
	// pendingCreateRuntimeForeign: the runtime is not this create's. It
	// positively carries another session's ID or another incarnation's token,
	// carries no attribution at all, or is gone (runtime.ErrSessionNotFound).
	// No attribution is evidence of another owner only on a runtime whose
	// GetMeta reads identity stamped before the name is visible
	// (metaIdentityReadable); a close that frees the name of a row owning it
	// tears such a runtime down first (releaseRowOwnedRuntime).
	pendingCreateRuntimeForeign
	// pendingCreateRuntimeUnknown: an identity read failed, and the keys that
	// could be read do not decide the answer without it.
	pendingCreateRuntimeUnknown
)

// pendingCreateIdentity is one read pass over a runtime's per-incarnation
// identity keys (GC_SESSION_ID, GC_INSTANCE_TOKEN, GC_RUNTIME_EPOCH), each
// classified against a pending create by classifyRuntimeInstanceToken:
// runtime.ErrMetaUnsupported reads as unset, runtime.ErrSessionNotFound as gone
// and any other error as unverifiable. A key the decision does not need is not
// read and stays runtimeTokenAbsent.
type pendingCreateIdentity struct {
	id, token, generation runtimeTokenVerdict
	// expectsToken reports that the pending create carries an instance token.
	expectsToken bool
	// epoch is the GC_RUNTIME_EPOCH the runtime reported, when it was read.
	epoch string
	// failed names each unverifiable key with its read error.
	failed []string
	// unansweredErr retains the bounded-observation marker from an unreadable
	// identity key. The formatted failed entries above are diagnostic only and
	// cannot preserve errors.Is for ErrObservationUnanswered or Outstanding.
	unansweredErr error
}

// readPendingCreateIdentity reads the identity keys of the runtime under
// sessionName that attribution needs. The session reads are the id (Info.ID),
// instance_token (Info.InstanceToken) and, when needed, generation
// (Info.Generation). Generation settles a token that differs or cannot be read.
func readPendingCreateIdentity(info sessionpkg.Info, sessionName string, sp runtime.Provider) pendingCreateIdentity {
	return readPendingCreateIdentityVia(info, sp, func(key string) (string, error) {
		return sp.GetMeta(sessionName, key)
	})
}

// readPendingCreateIdentityVia is readPendingCreateIdentity with the metadata
// read supplied by the caller, so a caller can hold each read to a deadline.
// A nil sp reads nothing: every key stays runtimeTokenAbsent.
func readPendingCreateIdentityVia(info sessionpkg.Info, sp runtime.Provider, getMeta func(key string) (string, error)) pendingCreateIdentity {
	r := pendingCreateIdentity{
		id:           runtimeTokenAbsent,
		token:        runtimeTokenAbsent,
		generation:   runtimeTokenAbsent,
		expectsToken: strings.TrimSpace(info.InstanceToken) != "",
	}
	if sp == nil {
		return r
	}
	read := func(key, expected string) (runtimeTokenVerdict, string) {
		actual, err := getMeta(key)
		verdict := classifyRuntimeInstanceToken(actual, err, expected)
		if verdict == runtimeTokenUnverifiable {
			r.failed = append(r.failed, fmt.Sprintf("%s: %v", key, err))
			if unansweredBoundedObservation(err) {
				r.unansweredErr = errors.Join(r.unansweredErr, err)
			}
		}
		return verdict, strings.TrimSpace(actual)
	}
	r.id, _ = read("GC_SESSION_ID", info.ID)
	if r.id == runtimeTokenMismatch || r.id == runtimeTokenGone {
		return r
	}
	r.token, _ = read("GC_INSTANCE_TOKEN", info.InstanceToken)
	expectedGeneration := strings.TrimSpace(info.Generation)
	if expectedGeneration != "" &&
		(r.token == runtimeTokenMismatch && r.id != runtimeTokenAbsent ||
			r.token == runtimeTokenUnverifiable && r.id == runtimeTokenMatch) {
		r.generation, r.epoch = read("GC_RUNTIME_EPOCH", expectedGeneration)
	}
	return r
}

// attribution decides ours / foreign / unknown from the reads. An unverifiable
// key yields unknown unless the readable keys already decide: another
// session's ID, a token mismatch with a conflicting generation, a matching
// token, or a matching ID and generation.
func (r pendingCreateIdentity) attribution() pendingCreateAttribution {
	if r.id == runtimeTokenMismatch || r.id == runtimeTokenGone {
		return pendingCreateRuntimeForeign
	}
	switch r.token {
	case runtimeTokenGone:
		return pendingCreateRuntimeForeign
	case runtimeTokenMismatch:
		// Another token is another incarnation, unless the runtime carries
		// this session's ID and no conflicting generation. With this
		// session's ID and another epoch it is this session's own earlier or
		// later incarnation (otherEpochOfThisSession): foreign to this
		// create, but a rollback defers on it while it lives.
		switch {
		case r.id == runtimeTokenAbsent, r.generation == runtimeTokenMismatch, r.generation == runtimeTokenGone:
			return pendingCreateRuntimeForeign
		case r.id == runtimeTokenUnverifiable || r.generation == runtimeTokenUnverifiable:
			return pendingCreateRuntimeUnknown
		}
		return pendingCreateRuntimeOurs
	case runtimeTokenUnverifiable:
		switch {
		case r.id == runtimeTokenMatch && r.generation == runtimeTokenMatch:
			// preWakeCommit bumps the generation together with the token, so a
			// re-woken incarnation of this bead carries another generation.
			return pendingCreateRuntimeOurs
		case r.id == runtimeTokenAbsent && !r.expectsToken:
			// Without an ID or an expected token nothing can attribute it.
			return pendingCreateRuntimeForeign
		}
		return pendingCreateRuntimeUnknown
	}
	switch {
	case r.id == runtimeTokenMatch || r.token == runtimeTokenMatch:
		return pendingCreateRuntimeOurs
	case r.id == runtimeTokenUnverifiable:
		return pendingCreateRuntimeUnknown
	}
	return pendingCreateRuntimeForeign
}

// matchesExpectedInstanceToken is deliberately stricter than shared runtime
// attribution. Warm reuse must prove the exact incarnation before it nudges or
// commits lifecycle state; other classifier clients retain their established
// ID/generation compatibility semantics.
func (r pendingCreateIdentity) matchesExpectedInstanceToken() bool {
	return r.token == runtimeTokenMatch && r.id != runtimeTokenMismatch && r.id != runtimeTokenGone
}

// runtimeMetadataGone reports an explicit ErrSessionNotFound while reading
// the runtime's identity. A Reused witness cannot turn that vanished runtime
// into a successful start.
func (r pendingCreateIdentity) runtimeMetadataGone() bool {
	return r.id == runtimeTokenGone || r.token == runtimeTokenGone
}

// hasConflictingInstanceIdentity reports only positive evidence that the
// runtime belongs to another session or incarnation. Missing and temporarily
// unreadable metadata do not prove a conflict; fresh-start success retains its
// prior behavior for providers that do not expose identity metadata.
func (r pendingCreateIdentity) hasConflictingInstanceIdentity() bool {
	return r.id == runtimeTokenMismatch || r.token == runtimeTokenMismatch
}

// pendingCreateCollisionAttribution is deliberately local to a live
// ErrSessionExists collision. The shared classifier preserves its established
// compatibility behavior for teardown, adoption and other attribution users;
// a create may converge on a live runtime only with the exact minted token.
func pendingCreateCollisionAttribution(identity pendingCreateIdentity) pendingCreateAttribution {
	if identity.id == runtimeTokenMismatch || identity.id == runtimeTokenGone ||
		identity.token == runtimeTokenMismatch || identity.token == runtimeTokenGone || identity.token == runtimeTokenAbsent {
		return pendingCreateRuntimeForeign
	}
	if identity.matchesExpectedInstanceToken() {
		return pendingCreateRuntimeOurs
	}
	return pendingCreateRuntimeUnknown
}

// unstamped reports that the runtime carries neither a session ID nor an
// instance token (unset or unsupported), which attribution reads as foreign
// for want of any attribution rather than on positive evidence. A row that
// owns its runtime name treats it as its own before it closes
// (releaseRowOwnedRuntime, staleAsyncStartRuntimeAttribution).
func (r pendingCreateIdentity) unstamped() bool {
	return r.id == runtimeTokenAbsent && r.token == runtimeTokenAbsent
}

// otherEpochOfThisSession reports a runtime stamped with this row's own
// session ID under another token and another epoch: an earlier or a later
// incarnation of the same session, never another session's runtime.
// attribution reads it as foreign; a start that finds it defers its
// rollback, and the tick's rollback holds the row while the session has work
// in flight (holdsOverLiveIncarnation) instead of stopping it or freeing its
// name.
func (r pendingCreateIdentity) otherEpochOfThisSession() bool {
	return r.id == runtimeTokenMatch && r.token == runtimeTokenMismatch && r.generation == runtimeTokenMismatch
}

// liveIncarnationDetail names the runtime's epoch and the row's generation for
// a live-incarnation hold.
func liveIncarnationDetail(info sessionpkg.Info, identity pendingCreateIdentity) string {
	return fmt.Sprintf("runtime epoch %s, row generation %s", identity.epoch, strings.TrimSpace(info.Generation))
}

// attributePendingCreateRuntime is startPreparedStartCandidate's attribution
// of a runtime found under a pending create's name. The other deciders read
// the identity itself (readPendingCreateIdentity) to act on its parts; the
// provider probes and session name are the runtime edge.
func attributePendingCreateRuntime(info sessionpkg.Info, sessionName string, sp runtime.Provider) pendingCreateAttribution {
	return readPendingCreateIdentity(info, sessionName, sp).attribution()
}

// unattributedStartError is the start error a deferral on unknown attribution
// sets aside, annotated with the identity reads that failed.
func unattributedStartError(err error, identity pendingCreateIdentity) error {
	result := fmt.Errorf("%w (attribution_unknown: %s)", err, strings.Join(identity.failed, "; "))
	if identity.unansweredErr != nil {
		result = fmt.Errorf("%w: %w", result, identity.unansweredErr)
	}
	return result
}

// liveIncarnationStartError is the start error a deferral over a live
// incarnation of the row's own session carries for the lifecycle log.
func liveIncarnationStartError(err error, info sessionpkg.Info, identity pendingCreateIdentity) error {
	return fmt.Errorf("%w (live_incarnation: %s)", err, liveIncarnationDetail(info, identity))
}

// rollbackPendingCreateClears is the pending-create rollback: the failed-create
// terminal close plus the pre/post-close metadata clears (last_woke_at, plus
// session_name when the session name was explicit), as one logical rollback
// transition, not N independent writes (ga-igcny0.1.1). It is the shared body
// for every pending-create rollback sibling so they can never diverge on the
// write boundary; each wraps it and decides which mirrored batch to fold onto
// the typed snapshot. Both arms below run under the per-session mutation lock
// and only while PendingCreateLease.CanRollback approves the fresh read.
//
// On a store with the atomic terminal close (native Dolt, SQLite, FileStore,
// or a cache over one), session.Store.RollbackPendingCreateAtomically commits
// the pre-close clears, the failed-create patch and the closed status as ONE
// write fenced on the revision the rollback fence approved. A writer that lands
// after that read wins the fence, and the rollback re-reads and closes only if
// the row still passes CanRollback. So the row can never come to rest closed
// with live-looking metadata (a wake's state=awake landing between a split
// Tx's metadata write and its Close), and a new incarnation, a completed start
// or a `gc session kill` fence (#6749) that lands in the window is never closed
// over. The session_name clear is a separate write after the close, made only
// while the row still reads closed.
//
// Every other store (BdStore, exec, plain MemStore, a legacy sqlite layout, or
// a store that refuses the atomic close at call time) keeps one store.Tx. On
// an atomic Tx every write commits or rolls back together, so write order is
// invisible. The order below is what keeps each invariant correct on a store
// whose Tx executes callbacks sequentially WITHOUT rollback:
//
//   - last_woke_at (the in-flight-lease marker) clears BEFORE the close, so it
//     lands even if the close then fails and the next reconciler tick can retry
//     (TestCommitStartResult_RollbackPendingErrorClearsInFlightLeaseWhenCloseFails).
//   - pending_create_claim clears inside closeFailedCreateBeadInTx, before its
//     close, for the same retry/ping-pong reason
//     (TestCloseBeadClearsPendingCreateClaimEvenWhenCloseFails).
//   - session_name (the runtime identity) clears only AFTER the close has
//     succeeded, so a failed close never strands an OPEN bead with its runtime
//     name cleared; a closed bead's stale name is inert (closed beads are
//     skipped for name reuse). The atomic arm keeps the same ordering.
//
// When the close lands but the post-close write fails (either arm), the txErr
// branch re-reads the bead and runs retired-session cleanup if it is already
// closed, so a partial close cannot strand the session's waits/extmsg
// bindings — the next reconciler tick would otherwise short-circuit on the
// already-closed guard above and return before that cleanup ran.
//
// preClose is folded into the pre-close batch and written in the same pre-close
// step, under the same fence (nil for none). A batch that clears
// pending_create_claim must ride here rather than being written beforehand: a
// claim cleared before the fenced read makes PendingCreateLease.CanRollback
// refuse the rollback (ga-z8yi2j).
//
// ctx bounds the wait for the session's mutation lock. It returns the applied
// clears and ok=true on success, or (nil, false, false) when the snapshot was
// superseded, the bead was already closed, or a store operation failed. When
// the lock stayed held past ctx it returns (nil, false, true) with nothing read
// or written, so the caller can retry the whole rollback. The session_name clear
// is left out of the returned clears when the row was reopened before it could
// land.
func rollbackPendingCreateClears(ctx context.Context, info sessionpkg.Info, sessFront *sessionpkg.Store, now time.Time, commitMsg string, preClose map[string]string, stderr io.Writer) (clears map[string]string, ok, busy bool) {
	store := sessFront.Store()
	preCloseClears := map[string]string{"last_woke_at": ""}
	for k, v := range preClose {
		preCloseClears[k] = v
	}
	var postCloseClears map[string]string
	if strings.TrimSpace(info.SessionNameExplicit) == "true" {
		postCloseClears = map[string]string{"session_name": ""}
	}
	// On a store with the atomic terminal close (native Dolt, SQLite,
	// FileStore, or a cache over one) the pre-close clears and the
	// failed-create patch commit with the closed status as ONE write, fenced on
	// the revision of the row the rollback fence approved. A writer that lands
	// after that read, such as a wake stamping state=awake, can then never leave
	// the row closed with live-looking metadata, which FileStore's split Tx
	// allowed. The failed-create keys overlay the pre-close ones, the same
	// result as the Tx's write order. The session_name clear stays a separate
	// write strictly after the close, and lands only while the row still reads
	// closed.
	closePatch := sessionpkg.MetadataPatch{}
	for k, v := range preCloseClears {
		closePatch[k] = v
	}
	for k, v := range failedCreateClosePatch(info, now) {
		closePatch[k] = v
	}
	applied, postClosed, txErr := sessFront.RollbackPendingCreateAtomically(ctx, info, closePatch, postCloseClears)
	if errors.Is(txErr, sessionpkg.ErrSessionMutationBusy) {
		return nil, false, true
	}
	if !applied && beads.IsConditionalWriteUnsupported(txErr) {
		// No atomic close on this store (BdStore, exec, plain MemStore, a legacy
		// sqlite layout), or it refused at call time and wrote nothing: keep the
		// historical Tx. Tx has no read operation, so hold the same per-session
		// lock used by start completion and preWakeCommit across the fresh read
		// AND the transaction.
		applied, txErr = sessFront.WithPendingCreateRollback(ctx, info, func() error {
			return store.Tx(commitMsg, func(tx beads.Tx) error {
				if err := tx.SetMetadataBatch(info.ID, preCloseClears); err != nil {
					return err
				}
				if err := closeFailedCreateBeadInTx(tx, info, now); err != nil {
					return err
				}
				if len(postCloseClears) == 0 {
					return nil
				}
				return tx.SetMetadataBatch(info.ID, postCloseClears)
			})
		})
		postClosed = applied && txErr == nil
		if errors.Is(txErr, sessionpkg.ErrSessionMutationBusy) {
			return nil, false, true
		}
	}
	if txErr != nil {
		fmt.Fprintf(stderr, "session beads: %s: %v\n", commitMsg, txErr) //nolint:errcheck
		// On a non-atomic Store.Tx backend (FileStore, or BdStore whose apply()
		// splits the callback into separate bd writes) the pre-close clear and
		// the failed-create Close can persist before the post-close session_name
		// clear fails, leaving the bead genuinely closed. The next reconciler
		// rollback tick would then short-circuit on the already-closed guard
		// above and return before retired-session cleanup, stranding the closed
		// session's waits and extmsg bindings. Run that cleanup here when the
		// close did land. On the atomic production store a failed Tx rolls the
		// close back, so the bead reads not-closed and this is skipped — the
		// existing whole-rollback retry path stays unchanged.
		if snapshot, err := store.Get(info.ID); err == nil && snapshot.Status == "closed" {
			cancelStateAssignedToRetiredSessionBead(store.Store, info.ID, now, stderr)
		}
		return nil, false, false
	}
	if !applied {
		return nil, false, false
	}
	cancelStateAssignedToRetiredSessionBead(store.Store, info.ID, now, stderr)
	// Mirror the union of both clears onto the typed snapshot. The post-close
	// clear is left out when it did not land (the row was reopened before it).
	batch := map[string]string{"last_woke_at": ""}
	if postClosed {
		for k, v := range postCloseClears {
			batch[k] = v
		}
	}
	return batch, true, false
}

// startupHealthEpisodeKey is the key a session's startup-health episode
// (ga-o04bfr.1.1) accrues under. It is the runtime session name, except for a
// pool row with a bead-ID-scoped name: every failed create of such a slot is a
// new bead and so a new name, which would reset the episode on each attempt and
// disarm the retry-storm quarantine. Those rows key on their stable pool
// identity instead (the identity-derived name plus the "-pool" suffix, so it
// cannot collide with a configured named session's own runtime name).
func startupHealthEpisodeKey(info sessionpkg.Info, name string) string {
	if !isPoolManagedSessionInfo(info) || !infoOwnsPoolSessionName(info) {
		return name
	}
	agentName := strings.TrimSpace(info.AgentName)
	if agentName == "" {
		return name
	}
	return boundSessionNameLength(poolIdentitySessionName(agentName, info.Template) + poolRuntimeNameSuffix)
}

// legacyPoolStartupHealthEpisodeKey is the key a bead-scoped pool row's
// startup-health episode accrued under on pre-v1.5.0 builds that ran unaliased
// pools under identity-derived names: the bare identity (e.g. "claude" for a
// canonical singleton). Transient slots and named-session step-asides already
// used "<identity>-pool", which is today's key. Returns "" when there is no
// distinct legacy key.
func legacyPoolStartupHealthEpisodeKey(info sessionpkg.Info, name string) string {
	key := startupHealthEpisodeKey(info, name)
	if key == name {
		return ""
	}
	legacy := poolIdentitySessionName(strings.TrimSpace(info.AgentName), info.Template)
	if legacy == "" || legacy == key || legacy == name {
		return ""
	}
	return legacy
}

// clearLegacyPoolStartupHealthEpisode clears, on a successful start, an episode
// left under legacyPoolStartupHealthEpisodeKey. After the re-key nothing else
// ever clears it, so an rc-era tripped episode (e.g. "claude") would stay in
// gc doctor's startup-health report forever although the pool now starts
// fine. It is left alone unless every session bead that ever carried that exact
// name (open or closed) is a pool row of the same template and none is still
// open: an rc-era row that has not closed yet owns its own episode, and a
// configured named session whose runtime name happens to equal the bare
// identity keeps its quarantine.
func clearLegacyPoolStartupHealthEpisode(info sessionpkg.Info, name string, sessFront *sessionpkg.Store, stderr io.Writer) {
	legacy := legacyPoolStartupHealthEpisodeKey(info, name)
	if legacy == "" || sessFront == nil {
		return
	}
	prior, err := sessFront.LoadStartupHealthEpisode(legacy)
	if err != nil || (prior.ConsecutiveCount == 0 && prior.QuarantinedUntil.IsZero()) {
		return
	}
	holders, err := sessionpkg.ExactMetadataSessionCandidatesInfo(sessFront.Store(), true,
		map[string]string{"session_name": legacy})
	if err != nil {
		return
	}
	for _, h := range holders {
		if !h.Closed || !isPoolManagedSessionInfo(h) ||
			!storedTemplateMatchesPoolTemplate(strings.TrimSpace(h.Template), info.Template, nil) {
			return
		}
	}
	if err := sessFront.SaveStartupHealthEpisode(sessionpkg.ClearStartupHealthEpisode(legacy)); err != nil {
		fmt.Fprintf(stderr, "session reconciler: clearing legacy startup-health episode %s for %s: %v\n", legacy, name, err) //nolint:errcheck
	}
}

// rowRuntimeHoldLog says why a row whose runtime must be torn down before it
// closes stays open: kind names the standing condition, line is the message.
// A tick caller logs a condition once per row per episode
// (standingRowRuntimeHold); a commit caller logs each attempt
// (printRowRuntimeHold).
type rowRuntimeHoldLog func(kind, line string)

// printRowRuntimeHold logs every hold to stderr.
func printRowRuntimeHold(stderr io.Writer) rowRuntimeHoldLog {
	return func(_, line string) {
		fmt.Fprintln(stderr, line) //nolint:errcheck // best-effort diagnostics
	}
}

// standingRowRuntimeHold logs a hold of row id once per episode
// (logStandingCondition).
func standingRowRuntimeHold(dt *drainTracker, stderr io.Writer, id string, now time.Time) rowRuntimeHoldLog {
	return func(kind, line string) {
		logStandingCondition(dt, stderr, id, kind, line, now)
	}
}

// releaseRowOwnedRuntime tears down the runtime a row that owns its runtime
// name may have left behind, and reports whether the row may now be closed.
// Every pending-create close calls it first. Two kinds of row own their name:
//
// A pool row with a bead-ID-scoped name (PoolSessionName(template, beadID)).
// This is the ga-vcjr9 leak guard for bead-scoped names. A failed pool create is
// closed and the slot is re-minted as a NEW bead, so a NEW runtime name; any box
// the failed attempt left behind (a provider whose own start-failure cleanup
// did not run or did not succeed, or a start that gc judged failed after the
// provider returned) would otherwise never be addressed again. Tearing it down
// by name before the close, and holding the row OPEN when that teardown cannot
// be confirmed, keeps every slot at <=1 live runtime: the open row keeps the
// slot's identity lease (ensurePoolIdentityNotHeldByOpenRow) and occupies its
// slot, so no successor can be minted, and the level-triggered pending-create
// rollback retries the teardown next tick. Stopping by name is unconditionally
// safe here: the name embeds this row's bead ID, so no other session can own it.
//
// A manual session on a runtime that cannot vouch for identity
// (manualRowTearsDownUnattributedRuntime). Its name is reserved to it while it
// is open, and nothing re-creates it once it closes, so a box its create left
// behind would run with no row (tearDownManualRowRuntime).
//
// Other rows are left to the existing provider-level cleanup: rows with any
// other name shape (named sessions, singleton and tmux_alias pools, legacy
// identity-derived names) re-target the same name on retry, and a manual
// session on tmux, acp or subprocess has its box attributed by identity. A nil provider (test-built
// results) keeps the previous close-only behavior. A nil hold prints each hold
// to stderr.
//
// probes bounds the manual arm's identity reads and post-stop confirmation; a
// nil probes leaves them unbounded. A commit caller (the shutdown arm, and
// commitStartFailure's terminal-error and rollback arms) passes nil: its
// reads are unbounded like the commit's other provider calls, so a read that
// hangs holds the commit, and with it the name's flock and an async start's
// slot, until it returns or the controller exits. Meanwhile the tick's
// rollback (releaseRowOwnedRuntimeLeased) holds the row without waiting for
// the flock, and settles it with bounded reads once the flock is free.
//
// A commit caller passes no lease gate either, unlike the stale-start stop,
// which runs once the row has moved on (staleAsyncStartRuntimeAttribution's
// leaseHeld). A commit decides under the name's flock, which its start holds
// from before PreWake through the commit (I-LEASE), so no other starter on
// this host can have put a box under the name since. A starter on another
// host is excluded by the start's record until it lapses, and it wakes the
// row (a new instance token) before it starts; the async commit refreshes the
// row first and reads that as stale, leaving the box to the lease-gated stop.
// Only a start that outlives its record leaves a window, from that refresh
// (a synchronous commit has none) to the stop here, in which another host's
// box under the name can be stopped.
func releaseRowOwnedRuntime(info sessionpkg.Info, sp runtime.Provider, stderr io.Writer, hold rowRuntimeHoldLog, probes *rowRuntimeProbes) bool {
	if sp == nil {
		return true
	}
	if !isPoolManagedSessionInfo(info) || !infoOwnsPoolSessionName(info) {
		if hold == nil {
			hold = printRowRuntimeHold(stderr)
		}
		return tearDownManualRowRuntime(info, sp, hold, probes)
	}
	name := strings.TrimSpace(info.SessionNameMetadata)
	if err := sp.Stop(name); err != nil && !runtime.IsSessionGone(err) {
		fmt.Fprintf(stderr, "session reconciler: holding pool session %s open: tearing down runtime %q before rollback: %v\n", info.ID, name, err) //nolint:errcheck
		return false
	}
	return true
}

// releaseRowOwnedRuntimeLeased is releaseRowOwnedRuntime for a tick caller,
// which holds no start's lease: it stops under the name's flock, and a busy
// name holds the row open for a later tick. A manual row whose name a
// composite cannot route yet is held without taking the flock.
//
// It decides again under the flock: info is the tick's snapshot, and a start
// that committed the row (or a writer that closed or re-woke it) after the
// snapshot and before the flock was free would have its box stopped by a
// decision made from the older read (#7751). So it re-reads the row from store
// and tears down only while the fresh row still matches the snapshot
// (teardownSnapshotCurrent); otherwise it holds without a stop, logs the hold
// as row_moved_on, and the next tick decides from a fresh snapshot. A
// bead-scoped pool row that has closed is still torn down: its name embeds
// its bead ID, so no successor starts under it and nothing else addresses a
// box left there (ga-vcjr9). A read does not bump the row's revision. The
// identity reads and the post-stop confirmation are held to
// postStartObservationBound each, so a wedged backend costs a tick at most
// one unbounded Stop per held row; a read that does not answer in time holds.
func releaseRowOwnedRuntimeLeased(cityPath string, store beads.Store, info sessionpkg.Info, sp runtime.Provider, stderr io.Writer, hold rowRuntimeHoldLog) bool {
	if sp == nil {
		return true
	}
	name := strings.TrimSpace(info.SessionNameMetadata)
	pool := isPoolManagedSessionInfo(info) && infoOwnsPoolSessionName(info)
	if hold == nil {
		hold = printRowRuntimeHold(stderr)
	}
	if !pool {
		applies, routeKnown := manualRowTearsDownUnattributedRuntime(info, sp)
		if !applies {
			return true
		}
		if !routeKnown {
			holdManualRowRouteUnknown(info, name, hold)
			return false
		}
	}
	_, release, err := tryRuntimeLease(nil, cityPath, name, "", 0)
	if err != nil {
		if pool {
			fmt.Fprintf(stderr, "session reconciler: holding pool session %s open: %v\n", info.ID, err) //nolint:errcheck
		} else {
			hold("runtime_lease_busy.pending_create_teardown", fmt.Sprintf(
				"session reconciler: holding pending create %s open: its runtime %q cannot be torn down yet: %v", info.ID, name, err))
		}
		return false
	}
	defer release()
	if store != nil {
		b, err := store.Get(info.ID)
		if err != nil {
			hold("row_reread_failed.pending_create_teardown", fmt.Sprintf(
				"session reconciler: holding pending create %s open: re-reading it before tearing down its runtime %q: %v", info.ID, name, err))
			return false
		}
		fresh := sessionInfoFromBead(b)
		closedPoolRow := pool && fresh.Closed
		if !closedPoolRow && !teardownSnapshotCurrent(info, fresh) {
			hold("row_moved_on.pending_create_teardown", fmt.Sprintf(
				"session reconciler: not tearing down runtime %q: pending create %s changed since this tick read it", name, info.ID))
			return false
		}
	}
	return releaseRowOwnedRuntime(info, sp, stderr, hold, boundedRowRuntimeProbes(cityPath))
}

// teardownSnapshotCurrent reports whether fresh, the row re-read under its
// name's flock, is still the incarnation snapshot was decided from: open,
// not active, with the same instance token, generation, last_woke_at and
// claim. A commit (state active, claim cleared), a close or a re-wake changes
// one of them. Other state changes are not compared: heal can project an
// advisory awake onto a pending create (PendingCreateLease.CanRollback).
func teardownSnapshotCurrent(snapshot, fresh sessionpkg.Info) bool {
	return !fresh.Closed &&
		sessionpkg.State(strings.TrimSpace(fresh.MetadataState)) != sessionpkg.StateActive &&
		strings.TrimSpace(fresh.InstanceToken) == strings.TrimSpace(snapshot.InstanceToken) &&
		strings.TrimSpace(fresh.Generation) == strings.TrimSpace(snapshot.Generation) &&
		strings.TrimSpace(fresh.LastWokeAt) == strings.TrimSpace(snapshot.LastWokeAt) &&
		fresh.PendingCreateClaim == snapshot.PendingCreateClaim
}

// rowRuntimeProbes are the reads tearDownManualRowRuntime makes around its
// stop. A nil *rowRuntimeProbes reads unbounded.
type rowRuntimeProbes struct {
	identity func(info sessionpkg.Info, name string, sp runtime.Provider) pendingCreateIdentity
	stopped  func(name string, sp runtime.Provider) error
}

// boundedRowRuntimeProbes holds the identity reads, together, and the post-stop
// confirmation, separately, to postStartObservationBound each. A read that
// does not answer in time is unverifiable (identity unknown, or a stop that
// cannot be confirmed), so the row is held.
func boundedRowRuntimeProbes(cityPath string) *rowRuntimeProbes {
	return &rowRuntimeProbes{
		identity: func(info sessionpkg.Info, name string, sp runtime.Provider) pendingCreateIdentity {
			ctx, cancel := context.WithTimeout(context.Background(), postStartObservationBound)
			defer cancel()
			return readPendingCreateIdentityBounded(ctx, cityPath, info, name, sp)
		},
		stopped: func(name string, sp runtime.Provider) error {
			ctx, cancel := context.WithTimeout(context.Background(), postStartObservationBound)
			defer cancel()
			_, err := observeSessionBounded(ctx, cityPath, name, func() (struct{}, error) {
				return struct{}{}, confirmRuntimeStopped(name, sp)
			})
			return err
		},
	}
}

func (p *rowRuntimeProbes) readIdentity(info sessionpkg.Info, name string, sp runtime.Provider) pendingCreateIdentity {
	if p == nil || p.identity == nil {
		return readPendingCreateIdentity(info, name, sp)
	}
	return p.identity(info, name, sp)
}

func (p *rowRuntimeProbes) confirmStopped(name string, sp runtime.Provider) error {
	if p == nil || p.stopped == nil {
		return confirmRuntimeStopped(name, sp)
	}
	return p.stopped(name, sp)
}

// manualRowTearsDownUnattributedRuntime reports whether a pending create's
// close must first tear down the runtime under its name (applies), and
// whether the runtime serving that name is known (routeKnown; false only when
// a composite cannot route the name yet, which holds the row).
//
// It applies to a manual session (session_origin=manual or the legacy manual
// marker) that is not a configured named session and has a session name,
// served by a runtime that cannot vouch for identity through GetMeta, which
// is how the rollback reads it (metaIdentityReadable). Only tmux, acp and
// subprocess stamp GC_SESSION_ID and GC_INSTANCE_TOKEN where GetMeta reads
// them before the name is visible, so there a runtime carrying neither is
// another owner's. Elsewhere (an exec pack, k8s, t3bridge, ssh, herdr) the
// row's own start can list a box before its identity reads, or never stamp
// one, so a box with no identity under a name reserved to this row is most
// likely the row's own. That holds for a v2-ready exec pack too: its
// `observe` reports the identity its box was started with, but its
// `get-meta` need not.
// The pending-create rollback reads such a box as foreign
// (pendingCreateIdentity.attribution) and frees the name without a stop; a
// configured or pool row re-targets the same name and finds the box again,
// but nothing re-creates a closed manual row, and every reaper needs identity
// or a listing to find the box.
//
// A composite that cannot route the name yet (an unseeded auto provider)
// holds the row, unless every leaf it composes can vouch for identity.
func manualRowTearsDownUnattributedRuntime(info sessionpkg.Info, sp runtime.Provider) (applies, routeKnown bool) {
	if sp == nil || !isManualSessionInfo(info) || isNamedSessionInfo(info) {
		return false, true
	}
	name := strings.TrimSpace(info.SessionNameMetadata)
	if name == "" {
		return false, true
	}
	leaf, _, known := runtime.ResolveBackend(sp, name)
	if known {
		return leaf != nil && !metaIdentityReadable(leaf), true
	}
	// A composite that cannot route the name yet may serve it from any of
	// its leaves; only a leaf that cannot vouch for identity needs the route.
	for _, l := range inventoryLeaves(sp, "") {
		if !metaIdentityReadable(l.provider) {
			return true, false
		}
	}
	return false, true
}

// holdManualRowRouteUnknown says a manual row is held because the runtime
// serving its name is not known yet.
func holdManualRowRouteUnknown(info sessionpkg.Info, name string, hold rowRuntimeHoldLog) {
	hold("route_unknown.pending_create_teardown", fmt.Sprintf(
		"session reconciler: holding pending create %s open: the runtime serving %q is not known yet, so its box cannot be torn down", info.ID, name))
}

// tearDownManualRowRuntime is releaseRowOwnedRuntime's manual-session arm
// (manualRowTearsDownUnattributedRuntime): before the row closes it stops the
// runtime under the row's name and confirms it gone. It reports whether the
// row may close.
//
// It reads the runtime's identity first. A runtime that is gone, or that
// carries another session's GC_SESSION_ID or a gone token, is not this row's
// and is left alone, as before. One whose identity cannot be read holds the
// row: it may be a live start's. Any other runtime (no identity, this row's,
// or another incarnation of this row) is stopped by name. That includes a
// runtime that carries an instance token other than this row's and no
// GC_SESSION_ID: the name is reserved to the row, so such a stamp is read as
// an earlier incarnation of it. A stop that fails, or a runtime that still
// reads running or cannot be observed after it, holds the row; its claim
// stays, so the level-triggered rollback retries.
func tearDownManualRowRuntime(info sessionpkg.Info, sp runtime.Provider, hold rowRuntimeHoldLog, probes *rowRuntimeProbes) bool {
	applies, routeKnown := manualRowTearsDownUnattributedRuntime(info, sp)
	if !applies {
		return true
	}
	name := strings.TrimSpace(info.SessionNameMetadata)
	if !routeKnown {
		holdManualRowRouteUnknown(info, name, hold)
		return false
	}
	identity := probes.readIdentity(info, name, sp)
	switch {
	case identity.id == runtimeTokenMismatch, identity.id == runtimeTokenGone, identity.token == runtimeTokenGone:
		return true
	case identity.attribution() == pendingCreateRuntimeUnknown:
		hold("attribution_unknown.pending_create_teardown", fmt.Sprintf(
			"session reconciler: holding pending create %s open: the identity of its runtime %q could not be read (%s)", info.ID, name, strings.Join(identity.failed, "; ")))
		return false
	}
	agentName := firstNonEmptyGCString(info.AgentName, info.Template)
	if err := sp.Stop(name); err != nil && !runtime.IsSessionGone(err) {
		telemetry.RecordAgentStop(context.Background(), name, agentName, "pending-create-rollback", err)
		hold("stop_failed.pending_create_teardown", fmt.Sprintf(
			"session reconciler: holding pending create %s open: tearing down its runtime %q before rollback: %v", info.ID, name, err))
		return false
	}
	telemetry.RecordAgentStop(context.Background(), name, agentName, "pending-create-rollback", nil)
	if err := probes.confirmStopped(name, sp); err != nil {
		hold("stop_unconfirmed.pending_create_teardown", fmt.Sprintf(
			"session reconciler: holding pending create %s open: its runtime %q %v", info.ID, name, describeUnconfirmedStop(err)))
		return false
	}
	return true
}

// errRuntimeSurvivedStop is confirmRuntimeStopped's answer for a runtime that
// still reads running after a clean stop.
var errRuntimeSurvivedStop = errors.New("survived its stop")

// confirmRuntimeStopped checks that the runtime under name, just stopped
// without error, is gone. nil confirms it; errRuntimeSurvivedStop says it
// still reads running; any other error says an observation failed.
func confirmRuntimeStopped(name string, sp runtime.Provider) error {
	obs, err := runtime.ObserveLivenessWithError(sp, name, nil)
	if err != nil && !errors.Is(err, runtime.ErrSessionNotFound) {
		return err
	}
	if err == nil && obs.Running {
		return errRuntimeSurvivedStop
	}
	// A provider without the error-bearing liveness capability answers the
	// probe above with a bare IsRunning, which cannot tell "gone" from "could
	// not look". ListRunning reports an observation failure as an error, so
	// consult its error too. Only the error: a stopped runtime may stay listed
	// for a while (a terminating k8s pod keeps phase Running), and the caller
	// already holds a clean Stop.
	//
	// A server-absent error is the one error accepted here. Stopping the only
	// session on a tmux server takes the server down with it, so this stop
	// produces that answer itself, and a session cannot outlive its server.
	if _, err := sp.ListRunning(name); err != nil && !runtime.IsRuntimeServerAbsent(err) {
		return err
	}
	return nil
}

// describeUnconfirmedStop words a confirmRuntimeStopped error for a log line.
func describeUnconfirmedStop(err error) string {
	if errors.Is(err, errRuntimeSurvivedStop) {
		return "survived its stop"
	}
	return fmt.Sprintf("cannot be confirmed stopped: %v", err)
}

// startLeaseStillHeld reports whether a start's runtime lease still excludes
// other starters of its name at now: it is held (not released), and a record
// it took has not reached SafeUntil. A nil lease (no city runtime dir)
// excludes nothing.
func startLeaseStillHeld(l *sessionpkg.RuntimeLease, now time.Time) bool {
	return l != nil && l.HeldAt(now)
}

// staleAsyncStartRuntimeAttribution decides whether a stale async start may
// stop the runtime under name. It takes attributePendingCreateRuntime's answer
// from the same read pass with one override: a runtime that carries neither an
// ID nor an instance token (unset keys, or a runtime without a metadata store)
// counts as ours for a row that owns its name.
//   - A bead-scoped pool row owns a <template>-<beadID> name, and nothing
//     would address the box again (ga-vcjr9).
//   - A manual row on a runtime that cannot vouch for identity
//     (manualRowTearsDownUnattributedRuntime) owns its name while it is open,
//     and the start that just returned created the box under it. That holds
//     only while the start still holds its runtime lease (leaseHeld): once
//     the lease lapsed another starter may hold the name.
//
// An unreadable key stays unknown: the same bead rotates its token on every
// wake, so a runtime whose identity cannot be read may be a newer incarnation
// under the same name.
func staleAsyncStartRuntimeAttribution(info sessionpkg.Info, name string, sp runtime.Provider, leaseHeld bool) pendingCreateAttribution {
	if sp == nil {
		return pendingCreateRuntimeForeign
	}
	identity := readPendingCreateIdentity(info, name, sp)
	if identity.unstamped() && strings.TrimSpace(info.SessionNameMetadata) == strings.TrimSpace(name) {
		if isPoolManagedSessionInfo(info) && infoOwnsPoolSessionName(info) {
			return pendingCreateRuntimeOurs
		}
		if applies, routeKnown := manualRowTearsDownUnattributedRuntime(info, sp); applies && routeKnown && leaseHeld {
			return pendingCreateRuntimeOurs
		}
	}
	return identity.attribution()
}

// rollbackPendingCreate returns the metadata batch it mirrored onto the raw bead
// (last_woke_at="" + conditional session_name="") so the reconciler can fold it
// onto the typed snapshot (Step 6d write-returns-Info). NOTE: closeBead is
// STORE-ONLY (it never sets *session.Status), so the raw bead stays open and the
// returned batch deliberately carries NO Closed change — matching what a raw
// re-projection of *session sees. The Closed reconstruction is the separate
// Get-cutover concern, not a pre-pass fold. ctx bounds the wait for the
// session's mutation lock; a nil batch means the rollback did not apply.
func rollbackPendingCreate(ctx context.Context, info sessionpkg.Info, sessFront *sessionpkg.Store, now time.Time, stderr io.Writer) map[string]string {
	batch, _ := rollbackPendingCreateReportingBusy(ctx, info, sessFront, now, false, stderr)
	return batch
}

// rollbackPendingCreateReportingBusy is rollbackPendingCreate, or
// rollbackPendingCreateClearingClaim when clearClaim is set, and also reports
// busy=true when ctx ended while another goroutine still held the session's
// mutation lock. A busy rollback read and wrote nothing, so the caller can
// retry it on a later tick.
func rollbackPendingCreateReportingBusy(ctx context.Context, info sessionpkg.Info, sessFront *sessionpkg.Store, now time.Time, clearClaim bool, stderr io.Writer) (batch map[string]string, busy bool) {
	if strings.TrimSpace(info.ID) == "" || sessFront == nil {
		return nil, false
	}
	commitMsg := "gc: rollback pending-create session "
	if clearClaim {
		commitMsg = "gc: rollback pending-create session clearing claim "
	}
	batch, ok, busy := rollbackPendingCreateClears(ctx, info, sessFront, now, commitMsg+info.ID, nil, stderr)
	if !ok {
		return nil, busy
	}
	if clearClaim {
		// The store received the failed-create ClosePatch and claim clears via
		// closeFailedCreateBeadInTx; mirror them onto the snapshot too (still NO
		// Closed change — the close is store-only).
		batch = mergeMetadataPatch(batch, sessionpkg.ClosePatch(now.UTC(), string(sessionpkg.StateFailedCreate)))
		batch = mergeMetadataPatch(batch, map[string]string{"pending_create_claim": "", "pending_create_started_at": ""})
	}
	return batch, false
}

// rollbackPendingCreateMarkingTerminal is rollbackPendingCreate for a start that
// failed with a terminal provider error. The terminal health/sleep record lands
// in the same fenced transaction as the failed-create close, so the closed bead
// still records why it failed. When the fence refuses, neither the mark nor the
// close is written (ga-z8yi2j: a mark written before the rollback clears
// pending_create_claim, which the fence requires, turning the rollback into a
// silent no-op).
func rollbackPendingCreateMarkingTerminal(ctx context.Context, info sessionpkg.Info, sessFront *sessionpkg.Store, now time.Time, reason string, stderr io.Writer) {
	if strings.TrimSpace(info.ID) == "" || sessFront == nil {
		return
	}
	rollbackPendingCreateClears(ctx, info, sessFront, now, "gc: rollback pending-create session on terminal provider error "+info.ID, providerTerminalErrorPatch(strings.TrimSpace(reason), now), stderr)
}

// rollbackPendingCreateClearingClaim is rollbackPendingCreate plus the
// failed-create ClosePatch metadata + claim clears mirrored onto the raw bead
// when the store-only close succeeds. Returns the full mirrored batch (again with
// NO Closed change — closeFailedCreateBead is store-only, so *session.Status stays
// open) for the snapshot fold. It shares rollbackPendingCreateClears' write
// boundary (one fenced atomic close, or one Tx), so the pre-close clears and
// the failed-create close land or fail together (ga-igcny0.1.1) instead of
// leaving an open creating bead with its runtime name already cleared.
func rollbackPendingCreateClearingClaim(ctx context.Context, info sessionpkg.Info, sessFront *sessionpkg.Store, now time.Time, stderr io.Writer) map[string]string {
	batch, _ := rollbackPendingCreateReportingBusy(ctx, info, sessFront, now, true, stderr)
	return batch
}

// prepareMeter charges the time one planner call spends in
// prepareStartCandidateForCity on its own goroutine, its synchronous
// preparation, against the call's prepare budget. Starts prepared on their
// own goroutines are not charged. A limit of zero or less never defers.
type prepareMeter struct {
	limit   time.Duration
	clk     clock.Clock
	spent   time.Duration
	began   time.Time
	summary bool
}

// now reads the meter's clock, falling back to the wall clock when it has none.
func (m *prepareMeter) now() time.Time {
	return prepareClockNow(m.clk)
}

// charge reports the pass's cumulative prepare time when a budget is
// configured, and nil otherwise: without a budget nothing is charged.
func (m *prepareMeter) charge() *time.Duration {
	if m == nil || m.limit <= 0 {
		return nil
	}
	spent := m.spent
	return &spent
}

// begin starts timing one prepare.
func (m *prepareMeter) begin() {
	if m.limit > 0 {
		m.began = m.now()
	}
}

// end charges the prepare begin started, a failed one included. A clock that
// moved backwards charges nothing.
func (m *prepareMeter) end() {
	if m.limit > 0 {
		m.spent += max(0, m.now().Sub(m.began))
	}
}

// deferIfSpent reports whether the budget is spent and, if so, defers the
// candidate: it logs and traces the deferral, and logs one summary line the
// first time in a planner call. The deferral happens before any slot, lease,
// ticket, breaker accounting or write.
func (m *prepareMeter) deferIfSpent(stderr io.Writer, trace *sessionReconcilerTraceCycle, wave int, candidate startCandidate, cfg *config.City) bool {
	if m.limit <= 0 || m.spent < m.limit {
		return false
	}
	if !m.summary {
		m.summary = true
		fmt.Fprintf(stderr, "session reconciler: prepare budget exhausted (spent=%s, budget=%s); deferring the remaining starts to the next tick\n", m.spent.Round(time.Millisecond), m.limit) //nolint:errcheck // best-effort stderr
	}
	logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), string(TraceOutcomeDeferredByPrepareBudget), time.Time{}, time.Time{}, nil)
	if trace != nil {
		trace.RecordDecision(TraceSiteLifecycleStartRun, TraceReasonPrepareBudgetSpent, TraceOutcomeDeferredByPrepareBudget, candidate.tp.TemplateName, candidate.name(), traceRecordPayload{
			traceFieldSpentMS:  m.spent.Milliseconds(),
			traceFieldBudgetMS: m.limit.Milliseconds(),
		})
	}
	return true
}

// cleanupNeverLaunchedPreparedStarts unwinds candidates that reached PreWake
// but were canceled before their sync wave started or their async start was
// enqueued. The ordinary store-only commit removes each candidate's breaker
// delta and restores its PreWake state without making provider calls. An
// unanswered pre-PreWake liveness probe also asks for a fenced T1 restore;
// stores without conditional writes keep the attempted identity.
func cleanupNeverLaunchedPreparedStarts(
	prepared []preparedStart,
	sessFront *sessionpkg.Store,
	clk clock.Clock,
	rec events.Recorder,
	wave int,
	stdout, stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
) {
	cleanup := func(item preparedStart) {
		now := time.Now()
		restorePreWakeIdentity := item.preWakeLivenessUnanswered && item.preWakeUndo.written != nil
		commitStartResultTraced(startResult{
			prepared:                            item,
			outcome:                             TraceOutcomeDeferred,
			started:                             now,
			finished:                            now,
			abandoned:                           true,
			storeOnly:                           true,
			restorePreWakeIdentity:              restorePreWakeIdentity,
			restorePreWakeIdentityRequiresFence: restorePreWakeIdentity,
		}, sessFront, clk, rec, wave, stdout, stderr, trace)
	}
	for _, item := range prepared {
		cleanup(item)
	}
}

// settlePrepareFailure undoes what a failed prepare left in flight. A PreWake
// refused because the row moved (or the lease was taken over) is no restart and
// leaves the row's in-flight marker to whoever moved it, so only a recorded
// breaker restart is restored: the marker may belong to the holder that
// superseded this attempt, including when breaker accounting was disabled. A
// refused start is settled by settleStartRefusal; any other failure clears the
// marker.
func settlePrepareFailure(
	err error,
	candidate startCandidate,
	cbRecorded bool,
	cb *sessionCircuitBreaker,
	identity string,
	cbBefore sessionCircuitBreakerEntrySnapshot,
	cbNow time.Time,
	park func(*startRefusal) error,
	sessFront *sessionpkg.Store,
	clk clock.Clock,
	rec events.Recorder,
	stderr io.Writer,
) {
	var refusal *startRefusal
	switch {
	case errors.Is(err, errPreWakeSuperseded):
		if cbRecorded {
			cb.restoreEntrySnapshot(sessFront, candidate.lease, candidate.info.ID, identity, cbBefore, cbNow, stderr)
		}
	case errors.As(err, &refusal):
		settleStartRefusal(refusal, candidate, park, sessFront, clk, rec, stderr)
	default:
		clearPendingStartInFlightLease(candidate.info.ID, sessFront, stderr)
	}
}

func executePlannedStartsTraced(
	ctx context.Context,
	candidates []startCandidate,
	cfg *config.City,
	desiredState map[string]TemplateParams,
	sp runtime.Provider,
	store beads.Store,
	cityName string,
	cityPath string,
	clk clock.Clock,
	rec events.Recorder,
	startupTimeout time.Duration,
	stdout, stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
	options ...startExecutionOption,
) int {
	if ctx != nil && ctx.Err() != nil {
		return 0
	}
	startOpts := startExecutionOptions{}
	for _, apply := range options {
		if apply != nil {
			apply(&startOpts)
		}
	}
	// The run's start-gate deferrals publish when it ends, unless its context
	// was canceled: a canceled run did not offer every candidate a start. A run
	// with no candidates still publishes, so the memo drops a drained backlog.
	deferrals := startOpts.deferralMemo.beginPass(startOpts.deferralSeen)
	defer deferrals.finish(ctx)
	if len(candidates) == 0 {
		return 0
	}
	// Session front door constructed once from the same store and threaded to
	// the session-only leaves (circuit metadata, lease clears, commit writes);
	// nil when store is nil so those leaves keep their store==nil short-circuit.
	// The raw store stays for the dependency/worker reads this driver also does.
	var sessFront *sessionpkg.Store
	if store != nil {
		sessFront = sessionFrontDoor(store)
	}
	stabilityWaiter := resolveStartStabilityWaiter(startOpts.stabilityWaiter)
	sessionStaleKeyDetectionWaiter := startOpts.sessionStaleKeyDetectionWaiter
	cbCfg, cbEnabled := sessionCircuitBreakerConfigFromCity(cfg)
	var cb *sessionCircuitBreaker
	if cbEnabled {
		cb = defaultSessionCircuitBreaker()
		cb.configure(cbCfg)
	}
	asyncLimiter := startOpts.asyncLimiter
	maxWakes := maxParallelStartsPerTick(cfg)
	if startOpts.async && asyncLimiter == nil {
		asyncLimiter = newAsyncStartLimiter(maxWakes)
	}
	// Dependency liveness consults the async tracker's admitted-start
	// registry: an admitted start may not have PreWoken yet, so its marker is
	// the only other witness, and it does not exist until PreWake. A
	// caller's explicit lookup (a synchronous pass holding the registry
	// read-only) wins; a synchronous caller without one sees none.
	admittedLookup := startOpts.admittedStartLookup
	if admittedLookup == nil && startOpts.async {
		admittedLookup = startOpts.asyncTracker.startInFlight
	}
	newPass := func() *dependencyProbePass {
		pass := newDependencyProbePass(ctx, cityPath, stderr)
		pass.admitted = admittedLookup
		return pass
	}
	waveByCandidate, ok := candidateWaveOrder(candidates, cfg, desiredState, sp, cityName, store, clk, newPass())
	if !ok {
		fmt.Fprintln(stderr, "session reconciler: dependency graph fallback to serial start order") //nolint:errcheck
	}
	maxWave := -1
	for _, wave := range waveByCandidate {
		if wave > maxWave {
			maxWave = wave
		}
	}
	capacityGuard := startOpts.capacityGuard
	// admitted holds capacity tickets not yet handed to a start. Every
	// early return (context cancellation, panic) resolves them so an
	// abandoned admission cannot wedge its endpoint's probe.
	var admitted []*capacityTicket
	// probed holds the endpoints whose probe this pass handed to a start. The
	// rest of the pass defers them: an async probe can resolve while the pass
	// is still admitting, and a herd let in then is cut short by its first
	// refusal, which can leave one healthy session refused alone after the
	// probe's success, the poison valve's signature. The herd waits for the
	// next pass.
	probed := make(map[endpointKey]bool)
	defer func() {
		for _, ticket := range admitted {
			abandonCapacityTicket(ticket, rec, stderr)
		}
	}()
	// leases holds the release of every runtime lease this pass took and has
	// not handed to an async start; every return releases them.
	var leases []func()
	defer func() {
		for _, release := range leases {
			release()
		}
	}()
	// asyncAdmitted holds this batch's async admissions whose start
	// goroutines have not launched yet (cleared once the enqueue launched
	// them). Their slot and tracker count are owned by the entry, so every
	// early return between admission and enqueue drops them: the ticket and
	// lease defers above release those two, but not the slot or the count.
	var asyncAdmitted []asyncAdmittedStart
	defer func() {
		for i := range asyncAdmitted {
			asyncAdmitted[i].undoRestart()
			asyncAdmitted[i].drop("", nil)
		}
	}()
	wakeCount := 0
	prepareSpend := &prepareMeter{limit: startOpts.prepareBudget, clk: clk}
	for wave := 0; wave <= maxWave; wave++ {
		if ctx != nil && ctx.Err() != nil {
			return wakeCount
		}
		waveStarted := time.Now()
		asyncFollowUpRequired := false
		var waveCandidates []startCandidate
		for idx, candidate := range candidates {
			if waveByCandidate[idx] == wave {
				waveCandidates = append(waveCandidates, candidate)
			}
		}
		if len(waveCandidates) == 0 {
			continue
		}
		if wakeCount >= maxWakes {
			for _, candidate := range waveCandidates {
				logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), "deferred_by_wake_budget", time.Time{}, time.Time{}, nil)
				deferrals.noteGateDeferred(candidate.info.ID)
			}
			continue
		}
		var ready []startCandidate
		firstFilter := newPass()
		for _, candidate := range waveCandidates {
			if ctx != nil && ctx.Err() != nil {
				return wakeCount
			}
			// A session whose async preparation failed sits out its hold, so
			// the follow-up pass its failure requested runs the rest instead.
			if startOpts.async && deferHeldAsyncStart(startOpts.asyncTracker, candidate, clk.Now(), wave, cfg, stderr, trace) {
				continue
			}
			if !allDependenciesAliveForTemplateWithClock(candidate.logicalTemplate(cfg), cfg, desiredState, sp, cityName, store, clk, firstFilter) {
				logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), "blocked_on_dependencies", time.Time{}, time.Time{}, nil)
				continue
			}
			ready = append(ready, candidate)
		}
		// Fairness: spend a budget-limited tick on the least-recently-woken
		// candidates first. The wave order is a stable dependency topo-sort, so
		// without this the same back-of-order sessions are deferred_by_wake_budget
		// every tick. Sorting within the dependency wave is safe: every
		// candidate here already has its dependencies satisfied.
		sortCandidatesByWakeFairness(ready)
		// Probe rotation: among sessions on a refusing endpoint, the ones
		// refused least this episode go first, so a poisoned oldest session
		// cannot monopolize the half-open probe.
		sortCandidatesByProbeRotation(ready, capacityGuard)
		for offset := 0; offset < len(ready); {
			if wakeCount >= maxWakes {
				for _, candidate := range ready[offset:] {
					logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), "deferred_by_wake_budget", time.Time{}, time.Time{}, nil)
					deferrals.noteGateDeferred(candidate.info.ID)
				}
				break
			}
			batchSize := min(defaultStartDependencyRecheckBatchSize, maxWakes-wakeCount)
			end := min(offset+batchSize, len(ready))
			batchCandidates := ready[offset:end]
			var prepared []preparedStart
			recheck := newPass()
			for _, candidate := range batchCandidates {
				if ctx != nil && ctx.Err() != nil {
					cleanupNeverLaunchedPreparedStarts(prepared, sessFront, clk, rec, wave, stdout, stderr, trace)
					return wakeCount
				}
				if !allDependenciesAliveForTemplateWithClock(candidate.logicalTemplate(cfg), cfg, desiredState, sp, cityName, store, clk, recheck) {
					logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), "blocked_on_dependencies", time.Time{}, time.Time{}, nil)
					continue
				}
				// The name's on_death hook runs before its restart, as it did
				// when hooks ran at tick start: deferred before any slot,
				// ticket, budget or write.
				if startOpts.onDeathGate.Pending(candidate.name()) {
					logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), string(TraceOutcomeDeferredByOnDeathHook), time.Time{}, time.Time{}, nil)
					trace.RecordDecision(TraceSiteLifecycleStartRun, TraceReasonOnDeathHookPending, TraceOutcomeDeferredByOnDeathHook, candidate.tp.TemplateName, candidate.name(), nil)
					continue
				}
				// A planner call that has spent its prepare budget defers the
				// rest before any slot, lease, ticket, breaker accounting or write.
				if prepareSpend.deferIfSpent(stderr, trace, wave, candidate, cfg) {
					deferrals.noteGateDeferred(candidate.info.ID)
					continue
				}
				// A session another goroutine holds the mutation lock of is
				// skipped here, ahead of every slot, ticket, lease and breaker
				// restart, so the skip writes nothing and the next pass retries.
				if startSessionLockBusy(ctx, candidate, sessFront) {
					logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), "skipped_session_busy", time.Time{}, time.Time{}, nil)
					trace.RecordDecision(TraceSiteLifecycleStartRun, TraceReasonSessionLockBusy, TraceOutcomeSkipped, candidate.tp.TemplateName, candidate.name(), nil)
					continue
				}
				var release func()
				var slotRelease func()
				var done func()
				if startOpts.async {
					var tracking bool
					done, tracking = startOpts.asyncTracker.start()
					if !tracking {
						logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), "context_canceled", time.Time{}, time.Time{}, nil)
						continue
					}
					var reserved bool
					var outcome string
					slot, reserved, outcome := reserveAsyncStartSlot(ctx, asyncLimiter)
					if !reserved {
						done()
						logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), outcome, time.Time{}, time.Time{}, nil)
						deferrals.noteStartOutcome(outcome, candidate.info.ID)
						continue
					}
					// The slot release is not idempotent — a second call frees
					// a slot another start reserved — and the admission's drop
					// shares it with the start goroutine's own release, so
					// guard it with a once.
					var slotOnce sync.Once
					slotRelease = func() { slotOnce.Do(slot) }
					release = slotRelease
				}
				// The start holds the runtime name's flock from here through its
				// commit (I-LEASE), and takes the row's record just before PreWake,
				// after capacity admission and the circuit's open check. A name
				// another holder has (an operator's attach or kill, another host)
				// defers, writing nothing; the next pass reconsiders it, as does a
				// city path that is not absolute (ErrRuntimeLeaseNoCity).
				leased := false
				if name := startLeaseName(candidate); name != "" {
					lease, dropLease, err := tryRuntimeLease(store, cityPath, name, "", 0)
					if err != nil {
						if release != nil {
							release()
						}
						if done != nil {
							done()
						}
						logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), "deferred_by_runtime_lease", time.Time{}, time.Time{}, err)
						continue
					}
					var leaseReleaseOnce sync.Once
					releaseLease := func() { leaseReleaseOnce.Do(dropLease) }
					candidate.lease, leased = lease, true
					leases = append(leases, releaseLease)
					if slot := release; slot != nil {
						release = func() { releaseLease(); slot() }
					} else {
						release = releaseLease
					}
				}
				var unmark func()
				if startOpts.async && leased {
					// The admission is visible to dependency liveness from
					// here until the start ends: a dependent must wait for a
					// dependency whose start was admitted but has not PreWoken
					// (its marker does not exist until PreWake). done removes
					// the entry for a start that ends before provider Start; a
					// start that ran removes it before its follow-up pass.
					unmark = startOpts.asyncTracker.markStartInFlight(startLeaseName(candidate))
					countDone := done
					done = func() {
						unmark()
						if countDone != nil {
							countDone()
						}
					}
				}
				// Endpoint capacity admission comes before the identity
				// breaker's restart accounting and before PreWake, so a
				// deferred start writes nothing and spends no wake budget.
				endpoint := resolvedEndpointKey(candidate.tp, candidate.info)
				var ticket *capacityTicket
				admit := false
				if probed[endpoint] {
					capacityGuard.noteDeferredAdmit(endpoint)
				} else {
					ticket, admit = capacityGuard.Admit(endpoint, candidate.info.ID, candidate.logicalTemplate(cfg))
				}
				if !admit {
					if release != nil {
						release()
					}
					if done != nil {
						done()
					}
					logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), string(TraceOutcomeDeferredByEndpointCapacity), time.Time{}, time.Time{}, nil)
					if trace != nil {
						_, st := capacityGuard.Eligible(endpoint)
						trace.RecordDecision(TraceSiteLifecycleStartRun, TraceReasonEndpointCapacityOpen, TraceOutcomeDeferredByEndpointCapacity, candidate.tp.TemplateName, candidate.name(), traceRecordPayload{
							"endpoint": string(endpoint),
							"state":    st.State.String(),
						})
					}
					continue
				}
				if ticket != nil {
					admitted = append(admitted, ticket)
				}
				drop := func(outcome string, err error, phases ...startPhaseTimings) {
					abandonCapacityTicket(ticket, rec, stderr)
					if release != nil {
						release()
					}
					if outcome != "" {
						logLifecycleOutcome(stderr, "start", wave, candidate.name(), candidate.logicalTemplate(cfg), outcome, time.Time{}, time.Time{}, err, phases...)
					}
					// Last, so the tracker's done count (which the tick's
					// async-drain wait gates on) means the whole drop — the
					// releases and the lifecycle log line — has finished.
					if done != nil {
						done()
					}
				}
				identity, cbNow := "", clk.Now().UTC()
				if cbEnabled {
					identity = namedSessionIdentityInfo(candidate.info)
				}
				if identity != "" && cb.IsOpen(identity, cbNow) {
					drop("", nil)
					if err := persistSessionCircuitBreakerMetadata(sessFront, candidate.info.ID, cb, identity, cbNow); err != nil {
						fmt.Fprintf(stderr, "session reconciler: %v\n", err) //nolint:errcheck // best-effort stderr
					}
					cb.LogOpenOnce(identity, stderr)
					if trace != nil {
						trace.RecordDecision(TraceSiteReconcilerCircuitOpen, TraceReasonCircuitOpen, TraceOutcomeSkipped, candidate.tp.TemplateName, candidate.name(), traceRecordPayload{
							"identity": identity,
						})
					}
					continue
				}
				if leased && candidate.lease != nil && store != nil && strings.TrimSpace(candidate.info.ID) != "" {
					if err := candidate.lease.TakeRecord(sessFront, sessionpkg.RuntimeLeaseRequest{
						City: cityPath, Name: candidate.info.SessionName, ID: candidate.info.ID, TTL: startRuntimeLeaseTTL(startupTimeout, startOpts.prepareBudget),
					}); err != nil {
						outcome := "failed"
						if errors.Is(err, sessionpkg.ErrRuntimeLeaseBusy) {
							outcome = "deferred_by_runtime_lease"
						}
						drop(outcome, err)
						continue
					}
				}
				var cbBefore sessionCircuitBreakerEntrySnapshot
				cbRecorded := false
				if identity != "" {
					state, before, recorded, err := recordSessionCircuitBreakerRestart(sessFront, candidate.info.ID, cb, identity, cbNow)
					cbBefore = before
					cbRecorded = recorded
					if err != nil {
						fmt.Fprintf(stderr, "session reconciler: %v\n", err) //nolint:errcheck // best-effort stderr
						drop("circuit_metadata_failed", err)
						continue
					}
					if state == circuitOpen {
						drop("", nil)
						cb.LogOpenOnce(identity, stderr)
						if trace != nil {
							trace.RecordDecision(TraceSiteReconcilerCircuitTrip, TraceReasonCircuitTrip, TraceOutcomeSkipped, candidate.tp.TemplateName, candidate.name(), traceRecordPayload{
								"identity": identity,
							})
						}
						continue
					}
				}
				undoRestart := func() {
					if cbRecorded {
						cb.restoreEntrySnapshot(sessFront, candidate.lease, candidate.info.ID, identity, cbBefore, cbNow, stderr)
					}
				}
				finishPreparation := func(item *preparedStart) {
					if item.candidate.reuseExistingRuntime {
						undoRestart()
					} else if cbRecorded {
						item.circuitBreaker = cb
						item.circuitBreakerIdentity = identity
						item.circuitBreakerBefore = cbBefore
						item.circuitBreakerRecordedAt = cbNow
					}
				}
				undoPrepared := func(err error, phases ...startPhaseTimings) {
					if errors.Is(err, sessionpkg.ErrSessionMutationBusy) {
						fmt.Fprintf(stderr, "session reconciler: pre-wake %s: skipped: session mutation lock busy\n", candidate.name()) //nolint:errcheck
						drop("skipped_session_busy", nil, phases...)
						trace.RecordDecision(TraceSiteLifecycleStartRun, TraceReasonSessionLockBusy, TraceOutcomeSkipped, candidate.tp.TemplateName, candidate.name(), nil)
						return
					}
					if errors.Is(err, errStartCandidateDeferred) {
						undoRestart()
						if trace != nil {
							trace.RecordDecision(TraceSiteLifecycleStartRun, TraceReasonWake, TraceOutcomeDeferred, candidate.tp.TemplateName, candidate.name(), traceRecordPayload{
								"preparation_error": err.Error(),
							})
						}
						if unansweredBoundedObservation(err) {
							drop("", err)
							if stderr != nil {
								fmt.Fprintf(stderr, "session lifecycle: op=start wave=%d session=%s bead=%s outcome=start_store_only err=%s\n", //nolint:errcheck // best-effort diagnostics
									wave, candidate.name(), candidate.info.ID, formatLifecycleError(err))
							}
						} else {
							drop(string(TraceOutcomeDeferred), err, phases...)
						}
						return
					}
					fmt.Fprintf(stderr, "session reconciler: pre-wake %s: %s\n", candidate.name(), formatLifecycleError(err)) //nolint:errcheck
					settlePrepareFailure(err, candidate, cbRecorded, cb, identity, cbBefore, cbNow, startOpts.parkRefusedWork, sessFront, clk, rec, stderr)
					drop("failed", err, phases...)
				}
				if startOpts.async {
					// The probe is handed to the start goroutine here, at
					// admission: it owns the ticket from now on.
					if ticket != nil && ticket.probe {
						probed[endpoint] = true
					}
					asyncAdmitted = append(asyncAdmitted, asyncAdmittedStart{
						candidate:         candidate,
						ticket:            ticket,
						undoPrepared:      undoPrepared,
						finishPreparation: finishPreparation,
						undoRestart:       undoRestart,
						drop:              drop,
						release:           slotRelease,
						unmark:            unmark,
						done:              done,
						tracker:           startOpts.asyncTracker,
					})
					continue
				}
				prepareSpend.begin()
				item, timings, err := prepareStartCandidateForCity(candidate, cityPath, cityName, cfg, sp, store, clk, stderr, startOpts.workDirResolver, startOpts.dispatchOptionSources)
				prepareSpend.end()
				if err != nil {
					phases := startPhaseTimings{Prepare: timings}
					recordStartPrepareFailure(trace, TraceOutcomeFailed, err, candidate.tp.TemplateName, candidate.name(), timings.Total, timings, prepareSpend.charge())
					undoPrepared(err, phases)
					continue
				}
				finishPreparation(item)
				if item.conversationReset && rec != nil {
					rec.Record(staleKeyConversationResetEvent(item.candidate.info, item.candidate.tp))
				}
				item.capacityTicket = ticket
				if ticket != nil && ticket.probe {
					probed[endpoint] = true
				}
				prepared = append(prepared, *item)
			}
			offset = end
			var results []startResult
			if ctx != nil && ctx.Err() != nil {
				cleanupNeverLaunchedPreparedStarts(prepared, sessFront, clk, rec, wave, stdout, stderr, trace)
				return wakeCount
			}
			if startOpts.async {
				results = enqueuePreparedStartWaveForCity(ctx, asyncAdmitted, cityPath, sp, store, cfg, clk, rec,
					func(candidate startCandidate) (*preparedStart, prepareTimings, error) {
						return prepareStartCandidateForCity(candidate, cityPath, cityName, cfg, sp, store, clk, stderr, startOpts.workDirResolver, startOpts.dispatchOptionSources)
					},
					startupTimeout, wave, stdout, stderr, trace, startOpts.asyncFollowUp, stabilityWaiter, sessionStaleKeyDetectionWaiter, startOpts.warmClaimProbe)
				// The start goroutines own these tickets, leases and drops now.
				admitted = admitted[:0]
				leases = leases[:0]
				asyncAdmitted = nil
				if len(results) > 0 && asyncStartBatchNeedsFollowUp(batchCandidates, cfg) {
					asyncFollowUpRequired = true
				}
			} else {
				results = executePreparedStartWaveForCity(
					ctx,
					prepared,
					cityPath,
					sp,
					store,
					cfg,
					startupTimeout,
					batchSize,
					withStartStabilityWaiter(stabilityWaiter),
					withSessionStaleKeyDetectionWaiter(sessionStaleKeyDetectionWaiter),
					withWarmClaimProbe(startOpts.warmClaimProbe),
				)
			}
			for _, result := range results {
				if !startOpts.async {
					result = resolveStartCapacity(result, rec, stderr)
				}
				if trace != nil && result.outcome != TraceOutcomeStartEnqueued {
					recordStartOutcome(trace, result, prepareSpend.charge())
				} else if trace != nil {
					// An enqueued start has not prepared: its goroutine traces
					// the final outcome, with the preparation's timings.
					trace.RecordOperation(TraceSiteLifecycleStartRun, TraceReasonStart, result.outcome, "", result.prepared.candidate.tp.TemplateName, result.prepared.candidate.name(), result.finished.Sub(result.started), traceRecordPayload{
						"rollback_pending": result.rollbackPending,
						"duration_ms":      result.finished.Sub(result.started).Milliseconds(),
					})
				}
				if result.outcome == TraceOutcomeStartEnqueued {
					logLifecycleOutcome(stderr, "start", wave, result.prepared.candidate.name(), result.prepared.candidate.logicalTemplate(cfg), string(result.outcome), result.started, result.finished, nil)
					wakeCount++
					continue
				}
				if startResultRequiresStoreOnlyCommit(result) {
					// The wave abandoned this start or a bounded pre-start
					// observation could not attribute its runtime. Commit only the
					// store-side deferral; leave the runtime alone (no drain-ack
					// clear, stale stop or other provider call by name).
					outcome := "abandoned_at_wave"
					switch {
					case result.startBoundaryLivenessUnanswered:
						outcome = "start_boundary_liveness_unanswered"
					case result.storeOnly && !result.abandoned:
						outcome = "start_store_only"
					}
					if stderr != nil {
						fmt.Fprintf(stderr, "session lifecycle: op=start wave=%d session=%s bead=%s outcome=%s waited=%s\n", //nolint:errcheck // best-effort diagnostics
							wave, result.prepared.candidate.name(), result.prepared.candidate.info.ID, outcome, result.finished.Sub(result.started).Round(time.Millisecond))
					}
					commitStartResultTraced(result, sessFront, clk, rec, wave, stdout, stderr, trace)
					continue
				}
				if result.err == nil && !startOutcomeDefersCommit(result.outcome) && !startResultRequiresStoreOnlyCommit(result) {
					_ = clearReconcilerDrainAckMetadata(sp, result.prepared.candidate.name())
				}
				switch commitStartResultTraced(result, sessFront, clk, rec, wave, stdout, stderr, trace) {
				case startCommitSucceeded:
					wakeCount++
				case startCommitStale:
					stopStaleAsyncStartRuntime(result, sp, stderr)
				}
			}
			// The synchronous starts are committed: their leases end here.
			for _, release := range leases {
				release()
			}
			leases = leases[:0]
			if startOpts.async && asyncFollowUpRequired {
				break
			}
		}
		logLifecycleWave(stderr, "start", wave, waveStarted, len(waveCandidates))
		if startOpts.async && asyncFollowUpRequired {
			// Dependency-sensitive async batches yield after enqueueing so the
			// next batch observes committed dependency and pending-create
			// state. Each start of the batch requests the follow-up pass that
			// runs the rest: a start that reached provider Start once its
			// commit returns, a failed preparation once its session is held
			// (SESSION-RUNTIME-042); a canceled start requests none.
			return wakeCount
		}
	}
	return wakeCount
}

func stopWaveOrder(targets []stopTarget, cfg *config.City) (map[int]int, bool) {
	if len(targets) == 0 {
		return map[int]int{}, true
	}
	var templatesInOrder []string
	templateSeen := make(map[string]bool)
	for _, target := range targets {
		if templateSeen[target.template] {
			continue
		}
		templateSeen[target.template] = true
		templatesInOrder = append(templatesInOrder, target.template)
	}
	allDeps := buildDepsMap(cfg)
	selected := make(map[string]bool, len(templatesInOrder))
	for _, template := range templatesInOrder {
		selected[template] = true
	}
	deps := make(map[string][]string, len(templatesInOrder))
	for _, template := range templatesInOrder {
		deps[template] = reachableSelectedDependencies(template, allDeps, selected)
	}
	templateWave, ok := dependencyTemplateWaveOrder(templatesInOrder, deps)
	if !ok {
		return strictSerialWaveOrder(targets), false
	}
	maxWave := 0
	for _, wave := range templateWave {
		if wave > maxWave {
			maxWave = wave
		}
	}
	targetWave := make(map[int]int, len(targets))
	for idx, target := range targets {
		targetWave[idx] = maxWave - templateWave[target.template]
	}
	return targetWave, true
}

func reachableSelectedDependencies(
	template string,
	deps map[string][]string,
	selected map[string]bool,
) []string {
	var reachable []string
	seen := make(map[string]bool)
	added := make(map[string]bool)
	var visit func(string)
	visit = func(current string) {
		for _, dep := range deps[current] {
			if seen[dep] {
				continue
			}
			seen[dep] = true
			if selected[dep] && !added[dep] {
				reachable = append(reachable, dep)
				added[dep] = true
			}
			visit(dep)
		}
	}
	visit(template)
	return reachable
}

// executeTargetWave runs each target's run() under a bounded-parallelism
// semaphore and returns a stopResult per target. perTargetTimeout caps the
// wall-clock each goroutine waits for run() to return; on expiry, that
// target's outcome is "timed_out" and the inner goroutine is intentionally
// leaked. Callers must only pass run functions that are wall-clock bounded by
// their provider implementation; tmux satisfies this with its subprocess
// timeout. Non-tmux providers must enforce an equivalent bound before using
// this helper on long-lived controller paths. perTargetTimeout <= 0 means no
// timeout (legacy behavior; useful only for tests that bypass the timeout).
func executeTargetWave(
	targets []stopTarget,
	maxParallel int,
	perTargetTimeout time.Duration,
	run func(stopTarget) error,
) []stopResult {
	return executeTargetWaveUntil(targets, maxParallel, perTargetTimeout, nil, run)
}

func executeTargetWaveUntil(
	targets []stopTarget,
	maxParallel int,
	perTargetTimeout time.Duration,
	shouldStop func() bool,
	run func(stopTarget) error,
) []stopResult {
	if len(targets) == 0 {
		return nil
	}
	if maxParallel <= 0 {
		maxParallel = 1
	}
	results := make([]stopResult, len(targets))
	sem := make(chan struct{}, maxParallel)
	done := make(chan int, len(targets))
	stopCh, stopWatchDone := lifecycleStopSignal(shouldStop)
	defer stopWatchDone()
	launched := 0
	forceResult := func(target stopTarget) stopResult {
		now := time.Now()
		return stopResult{
			target:   target,
			err:      errors.New("target lifecycle op abandoned after force request"),
			outcome:  "force_requested",
			started:  now,
			finished: now,
		}
	}
	fillRemaining := func(from int) {
		for j := from; j < len(targets); j++ {
			results[j] = forceResult(targets[j])
		}
	}
launchLoop:
	for i, target := range targets {
		i, target := i, target
		if lifecycleStopRequested(stopCh) {
			fillRemaining(i)
			break launchLoop
		}
		select {
		case sem <- struct{}{}:
		case <-stopCh:
			fillRemaining(i)
			break launchLoop
		}
		if lifecycleStopRequested(stopCh) {
			<-sem
			fillRemaining(i)
			break launchLoop
		}
		launched++
		go func() {
			started := time.Now()
			defer func() {
				<-sem
				done <- i
			}()

			type runResult struct {
				err      error
				finished time.Time
				outcome  string
			}
			inner := make(chan runResult, 1)
			go func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						stack := debug.Stack()
						inner <- runResult{
							err:      fmt.Errorf("panic during lifecycle op: %v\n%s", recovered, stack),
							finished: time.Now(),
							outcome:  "panic_recovered",
						}
					}
				}()
				err := run(target)
				finished := time.Now()
				outcome := "success"
				if err != nil {
					outcome = "provider_error"
				}
				inner <- runResult{err: err, finished: finished, outcome: outcome}
			}()

			var rr runResult
			if perTargetTimeout > 0 {
				select {
				case rr = <-inner:
				case <-time.After(perTargetTimeout):
					rr = runResult{
						err:      fmt.Errorf("target lifecycle op did not return within %s", perTargetTimeout),
						finished: time.Now(),
						outcome:  "timed_out",
					}
				case <-stopCh:
					rr = runResult{
						err:      errors.New("target lifecycle op abandoned after force request"),
						finished: time.Now(),
						outcome:  "force_requested",
					}
				}
			} else {
				select {
				case rr = <-inner:
				case <-stopCh:
					rr = runResult{
						err:      errors.New("target lifecycle op abandoned after force request"),
						finished: time.Now(),
						outcome:  "force_requested",
					}
				}
			}
			results[i] = stopResult{
				target:   target,
				err:      rr.err,
				outcome:  rr.outcome,
				started:  started,
				finished: rr.finished,
			}
		}()
	}
	for completed := 0; completed < launched; completed++ {
		<-done
	}
	return results
}

func lifecycleStopSignal(shouldStop func() bool) (<-chan struct{}, func()) {
	if shouldStop == nil {
		return nil, func() {}
	}
	stopCh := make(chan struct{})
	done := make(chan struct{})
	var stopOnce sync.Once
	closeStop := func() {
		stopOnce.Do(func() {
			close(stopCh)
		})
	}
	if shouldStop() {
		closeStop()
		return stopCh, func() {}
	}
	go func() {
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if shouldStop() {
					closeStop()
					return
				}
			}
		}
	}()
	return stopCh, func() {
		close(done)
	}
}

func lifecycleStopRequested(stopCh <-chan struct{}) bool {
	if stopCh == nil {
		return false
	}
	select {
	case <-stopCh:
		return true
	default:
		return false
	}
}

func stopTargetsForNames(names []string, cfg *config.City, store beads.Store, stderr io.Writer) []stopTarget {
	sessionTemplates := make(map[string]string)
	sessionAgentNames := make(map[string]string)
	sessionSubjects := make(map[string]string)
	sessionPoolManaged := make(map[string]bool)
	sessionIDs := make(map[string]string)
	if store != nil {
		if sessionBeads, err := loadSessionBeads(store); err == nil {
			for _, bead := range sessionBeads {
				name := bead.Metadata["session_name"]
				template := normalizedSessionTemplate(bead, cfg)
				if name != "" && template != "" {
					sessionTemplates[name] = template
				}
				if name != "" {
					sessionIDs[name] = bead.ID
					if agentName := sessionAgentMetricIdentity(bead, cfg); agentName != "" {
						sessionAgentNames[name] = agentName
					}
					subject := sessionBeadAgentName(bead)
					if subject == "" {
						subject = pooledFallbackIdentity(bead, cfg)
					}
					if subject == "" {
						subject = template
					}
					if subject == "" {
						subject = name
					}
					sessionSubjects[name] = subject
					if isPoolManagedSessionBead(bead) {
						sessionPoolManaged[name] = true
					}
				}
			}
		} else if stderr != nil {
			fmt.Fprintf(stderr, "gc lifecycle: session bead lookup degraded to legacy session-name resolution: %v\n", err) //nolint:errcheck
		}
	}
	targets := make([]stopTarget, 0, len(names))
	for idx, name := range names {
		template := sessionTemplates[name]
		resolved := false
		if template == "" {
			candidate := resolveAgentTemplate(name, cfg)
			if candidate != "" && findAgentByTemplate(cfg, candidate) != nil {
				template = candidate
				resolved = true
			}
		} else if findAgentByTemplate(cfg, template) != nil {
			resolved = true
		}
		subject := sessionSubjects[name]
		if subject == "" {
			if template != "" {
				subject = template
			} else {
				subject = name
			}
		}
		targets = append(targets, stopTarget{
			sessionID:   sessionIDs[name],
			name:        name,
			template:    template,
			agentName:   firstNonEmptyGCString(sessionAgentNames[name], template),
			subject:     subject,
			order:       idx,
			resolved:    resolved,
			poolManaged: sessionPoolManaged[name],
		})
	}
	return targets
}

func shouldLogStopOutcome(target stopTarget, cfg *config.City) bool {
	if cfg != nil {
		return true
	}
	return target.template != "" || target.resolved
}

func filterStopTargets(targets []stopTarget, names []string) []stopTarget {
	if len(names) == 0 {
		return nil
	}
	keep := make(map[string]bool, len(names))
	for _, name := range names {
		keep[name] = true
	}
	filtered := make([]stopTarget, 0, len(names))
	for _, target := range targets {
		if keep[target.name] {
			filtered = append(filtered, target)
		}
	}
	return filtered
}

func hydrateStopTargets(targets []stopTarget, cfg *config.City, store beads.Store, stderr io.Writer) []stopTarget {
	if store == nil || len(targets) == 0 {
		return targets
	}
	names := make([]string, 0, len(targets))
	for _, target := range targets {
		if strings.TrimSpace(target.name) == "" {
			continue
		}
		names = append(names, target.name)
	}
	if len(names) == 0 {
		return targets
	}
	hydrated := stopTargetsForNames(names, cfg, store, stderr)
	byName := make(map[string]stopTarget, len(hydrated))
	for _, target := range hydrated {
		byName[target.name] = target
	}
	merged := make([]stopTarget, 0, len(targets))
	for _, target := range targets {
		if hydratedTarget, ok := byName[target.name]; ok {
			if strings.TrimSpace(target.sessionID) == "" {
				target.sessionID = hydratedTarget.sessionID
			}
			if strings.TrimSpace(target.template) == "" {
				target.template = hydratedTarget.template
			}
			if strings.TrimSpace(target.agentName) == "" {
				target.agentName = hydratedTarget.agentName
			}
			if strings.TrimSpace(target.subject) == "" {
				target.subject = hydratedTarget.subject
			}
			if !target.resolved {
				target.resolved = hydratedTarget.resolved
			}
			if !target.poolManaged {
				target.poolManaged = hydratedTarget.poolManaged
			}
		}
		merged = append(merged, target)
	}
	return merged
}

func stopTargetThroughWorkerBoundary(target stopTarget, store beads.Store, sp runtime.Provider, cfg *config.City) error {
	targetID := strings.TrimSpace(target.sessionID)
	if targetID == "" {
		targetID = strings.TrimSpace(target.name)
	}
	// A stop sweep (`gc stop`, a rig restart) stops every session, and takes
	// no runtime lease by design (the allowlist).
	if cityStopSessionMarked(store, target.sessionID) {
		if err := workerKillSessionTargetCtx(context.Background(), sessionpkg.Actor{Kind: sessionpkg.ActorSweep}, "", store, sp, cfg, targetID); err != nil {
			return err
		}
		markCityStopSessionAsAsleep(sessionFrontDoor(store), target.sessionID, nil)
		return nil
	}
	return workerStopSessionTargetForShutdownWithConfig("", store, sp, cfg, targetID)
}

func cityStopSessionMarked(store beads.Store, sessionID string) bool {
	if store == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	b, err := store.Get(sessionID)
	if err != nil {
		return false
	}
	return strings.TrimSpace(b.Metadata["sleep_reason"]) == string(sessionpkg.SleepReasonCityStop)
}

func markCityStopSessionAsAsleep(sessFront *sessionpkg.Store, sessionID string, stderr io.Writer) {
	if sessFront == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if err := sessFront.Sleep(sessionID, string(sessionpkg.SleepReasonCityStop), time.Now().UTC()); err != nil && stderr != nil {
		fmt.Fprintf(stderr, "gc stop: marking session %s asleep: %v\n", sessionID, err) //nolint:errcheck
	}
}

// interruptPerTargetTimeout returns the wall-clock cap an interrupt-wave
// goroutine waits before declaring its target timed out. It deliberately tracks
// the configured shutdown grace plus a small margin: if the provider's
// Interrupt call itself wedges, that dispatch attempt can consume up to one
// grace-sized budget before the post-dispatch graceful-exit wait begins.
func interruptPerTargetTimeout(cfg *config.City) time.Duration {
	base := 5 * time.Second
	if cfg != nil {
		if d := cfg.Daemon.ShutdownTimeoutDuration(); d > 0 {
			base = d
		}
	}
	return base + interruptPerTargetTimeoutMargin
}

func interruptTargetsBounded(targets []stopTarget, cfg *config.City, store beads.Store, sp runtime.Provider, stderr io.Writer) int {
	return interruptTargetsBoundedWithForceSignal(targets, cfg, store, sp, stderr, nil)
}

func interruptTargetsBoundedWithForceSignal(targets []stopTarget, cfg *config.City, store beads.Store, sp runtime.Provider, stderr io.Writer, shouldStop func() bool) int {
	targets = hydrateStopTargets(targets, cfg, store, stderr)
	// Pool-managed sessions have no human user, so Claude Code's
	// interactive "What should Claude do instead?" prompt would hang
	// them forever. Stop them immediately instead of interrupting —
	// no metadata to go stale if shutdown is aborted.
	poolManaged := make([]stopTarget, 0, len(targets))
	interruptable := make([]stopTarget, 0, len(targets))
	for _, t := range targets {
		if t.poolManaged {
			poolManaged = append(poolManaged, t)
			continue
		}
		interruptable = append(interruptable, t)
	}

	if len(poolManaged) > 0 {
		waveStarted := time.Now()
		results := executeTargetWave(poolManaged, defaultMaxParallelStopsPerWave, stopPerTargetTimeoutDefault, func(target stopTarget) error {
			return stopTargetThroughWorkerBoundary(target, store, sp, cfg)
		})
		for _, result := range results {
			outcome := result.outcome
			if result.err == nil && outcome == "success" {
				outcome = "stopped_pool_managed"
			}
			logLifecycleOutcome(stderr, "interrupt", 0, result.target.name, result.target.template, outcome, result.started, result.finished, result.err)
		}
		logLifecycleWave(stderr, "interrupt", 0, waveStarted, len(poolManaged))
	}

	sent := 0
	if len(interruptable) == 0 {
		return sent
	}
	waveStarted := time.Now()
	results := executeTargetWaveUntil(interruptable, min(len(interruptable), defaultMaxParallelInterrupts), interruptPerTargetTimeout(cfg), shouldStop, func(target stopTarget) error {
		targetID := strings.TrimSpace(target.sessionID)
		if targetID == "" {
			targetID = strings.TrimSpace(target.name)
		}
		return workerInterruptSessionTargetWithConfig("", store, sp, cfg, targetID)
	})
	for _, result := range results {
		logLifecycleOutcome(stderr, "interrupt", 0, result.target.name, result.target.template, result.outcome, result.started, result.finished, result.err)
		if result.err == nil {
			sent++
		}
	}
	logLifecycleWave(stderr, "interrupt", 0, waveStarted, len(interruptable))
	return sent
}

func interruptSessionsBounded(names []string, cfg *config.City, store beads.Store, sp runtime.Provider, stderr io.Writer) int {
	return interruptTargetsBounded(stopTargetsForNames(names, cfg, store, stderr), cfg, store, sp, stderr)
}

func stopTargetsBounded(
	targets []stopTarget,
	cfg *config.City,
	store beads.Store,
	sp runtime.Provider,
	rec events.Recorder,
	actor string,
	stdout, stderr io.Writer,
) int {
	targets = hydrateStopTargets(targets, cfg, store, stderr)
	for _, target := range targets {
		if !target.resolved {
			if cfg != nil {
				fmt.Fprintln(stderr, "session lifecycle: unresolved stop target template; falling back to serial stop order") //nolint:errcheck
			}
			stopped := 0
			for wave, target := range targets {
				waveStarted := time.Now()
				results := executeTargetWave([]stopTarget{target}, 1, stopPerTargetTimeoutDefault, func(target stopTarget) error {
					return stopTargetThroughWorkerBoundary(target, store, sp, cfg)
				})
				for _, result := range results {
					if shouldLogStopOutcome(result.target, cfg) {
						logLifecycleOutcome(stderr, "stop", wave, result.target.name, result.target.template, result.outcome, result.started, result.finished, result.err)
					}
					if result.err != nil {
						fmt.Fprintf(stderr, "gc stop: stopping %s: %s\n", result.target.name, formatLifecycleError(result.err)) //nolint:errcheck
						continue
					}
					fmt.Fprintf(stdout, "Stopped agent '%s'\n", result.target.name) //nolint:errcheck
					stopped++
					rec.Record(events.Event{
						Type: events.SessionStopped, Actor: actor, Subject: result.target.subject,
						SessionID: result.target.lifecycleCorrelationID(),
						Payload:   api.SessionLifecyclePayloadJSON(result.target.lifecycleCorrelationID(), result.target.template, "stopped"),
					})
					telemetry.RecordAgentStop(context.Background(), result.target.name, firstNonEmptyGCString(result.target.agentName, result.target.template), "stopped", nil)
				}
				logLifecycleWave(stderr, "stop", wave, waveStarted, 1)
			}
			return stopped
		}
	}

	waveByTarget, ok := stopWaveOrder(targets, cfg)
	if !ok {
		fmt.Fprintln(stderr, "session lifecycle: dependency graph fallback to serial stop order") //nolint:errcheck
	}
	maxWave := -1
	for _, wave := range waveByTarget {
		if wave > maxWave {
			maxWave = wave
		}
	}
	stopped := 0
	for wave := 0; wave <= maxWave; wave++ {
		waveStarted := time.Now()
		var waveTargets []stopTarget
		for idx, target := range targets {
			if waveByTarget[idx] == wave {
				waveTargets = append(waveTargets, target)
			}
		}
		results := executeTargetWave(waveTargets, defaultMaxParallelStopsPerWave, stopPerTargetTimeoutDefault, func(target stopTarget) error {
			return stopTargetThroughWorkerBoundary(target, store, sp, cfg)
		})
		for _, result := range results {
			if shouldLogStopOutcome(result.target, cfg) {
				logLifecycleOutcome(stderr, "stop", wave, result.target.name, result.target.template, result.outcome, result.started, result.finished, result.err)
			}
			if result.err != nil {
				fmt.Fprintf(stderr, "gc stop: stopping %s: %s\n", result.target.name, formatLifecycleError(result.err)) //nolint:errcheck
				continue
			}
			fmt.Fprintf(stdout, "Stopped agent '%s'\n", result.target.name) //nolint:errcheck
			stopped++
			rec.Record(events.Event{
				Type: events.SessionStopped, Actor: actor, Subject: result.target.subject,
				SessionID: result.target.lifecycleCorrelationID(),
				Payload:   api.SessionLifecyclePayloadJSON(result.target.lifecycleCorrelationID(), result.target.template, "stopped"),
			})
			telemetry.RecordAgentStop(context.Background(), result.target.name, firstNonEmptyGCString(result.target.agentName, result.target.template), "stopped", nil)
		}
		logLifecycleWave(stderr, "stop", wave, waveStarted, len(waveTargets))
	}
	return stopped
}

func stopSessionsBounded(
	names []string,
	cfg *config.City,
	store beads.Store,
	sp runtime.Provider,
	rec events.Recorder,
	actor string,
	stdout, stderr io.Writer,
) int {
	return stopTargetsBounded(stopTargetsForNames(names, cfg, store, stderr), cfg, store, sp, rec, actor, stdout, stderr)
}
