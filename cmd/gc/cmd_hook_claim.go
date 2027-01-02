package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/executionevent"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worktree"
)

const hookClaimCommandName = "hook"

// The two doors the drain fence guards, as an operator sees them named on a
// pane. Both refuse through the same writeHookClaimDrain contract and emit the
// same JSON record (command "hook" either way), so the label is the only thing
// that says which one answered.
const (
	hookClaimLabel     = "gc hook --claim"
	hookDiscoveryLabel = "gc hook"
)

// Drain-action reasons for the gc hook --claim result contract
// (schemas/hook/result.schema.json). Every value here is a valid reason when
// action is "drain": an idle store, an operational claim-write failure, a
// refused stale session, a refused non-turn invocation, or a seat whose session
// row is already draining.
const (
	hookClaimReasonNoWork                     = "no_work"
	hookClaimReasonClaimsErrored              = "claims_errored"
	hookClaimReasonStaleSession               = "stale_session"
	hookClaimReasonNonTurnContext             = "non_turn_context"
	hookClaimReasonDrainPending               = "drain_pending"
	hookClaimReasonMissingSessionRegistration = "missing_session_registration"
	hookClaimReasonCitySuspended              = "city_suspended"
	hookClaimReasonAgentSuspended             = "agent_suspended"
	hookClaimReasonRigSuspended               = "rig_suspended"
)

// hookClaimWorkReasonStartedClaimHeld is the work-action reason the drain-ack
// fence answers with (OD9): no ready work, but this seat holds a claim it
// started, so it must continue that claim rather than acknowledge a drain.
// It is not a hookClaimReason* constant: those are the drain reasons.
const hookClaimWorkReasonStartedClaimHeld = "started_claim_held"

// Reasons carried on a bead.claim_released event: which unwind gave the claim
// back. Each describes a claim this process WON and could not hand to a live
// consumer.
const (
	hookClaimReleaseReasonUndelivered = "result_undelivered"
	hookClaimReleaseReasonStraddled   = "claim_window_straddled"
	// hookClaimReleaseReasonBeingReleased: the controller's work ladder was
	// releasing the claim when the hook went to record it as started.
	hookClaimReleaseReasonBeingReleased = "claim_being_released"
	// hookClaimReleaseReasonDraining: the session's row read draining when the
	// claim re-read it after its CAS landed.
	hookClaimReleaseReasonDraining = "session_draining"
)

var hookClaimMutationTimeout = 10 * time.Second

// hookClaimClock is the clock a `gc hook --claim` invocation reads its claim
// window from: the start it stamps (cmdHookWithOptions) and the default
// hookClaimOps.Now. A seam so tests can stall the invocation on a fake clock.
var hookClaimClock = time.Now

// hookClaimWindowDefault bounds how long after a `gc hook --claim` invocation
// began a claim mutation may still run. Past it, the turn that invoked the
// command is assumed gone and the claim would be born into nothing.
//
// It is DERIVED from the work-query budget rather than a flat constant. A fresh
// `gc hook --claim` first spends up to hookWorkQueryTimeout finding routed work —
// a loaded multi-rig city's federated probe legitimately runs tens of seconds —
// and only then reaches the claim CAS, which needs up to hookClaimMutationTimeout.
// A flat 45s window anchored at invocation start charged that read latency
// against the claim, so raising hookWorkQueryTimeout was inert on the --claim
// path: the query now succeeds at ~t=70s but the fence refused the claim at 45s,
// relocating the starvation from session.work_query_failed to
// execution.claim_window_expired. Summing the two budgets keeps the turn-binding
// intent — a claim reaching the CAS later than an honest full-budget
// query-plus-mutation could is treated as orphaned — while giving a genuinely
// slow-but-alive read the headroom to claim the work the raise now surfaces.
//
// Ceilings: a provider CALLBACK lane is refused earlier by hookClaimNonTurnMarker
// and never reaches this window, so the 15s callback budget is not the bound here;
// the bound is the DIRECT turn's patience, which the hookWorkQueryTimeout raise
// already assumes is at least this budget. The window can now exceed
// idleClaimNudgeGrace (90s); in the measured worst case (~70s) the claim still
// lands before the backstop's first nudge, and a pathological slow read only earns
// the idle-claim backstop's next idempotent (NDI) re-nudge, never a double claim.
// GC_HOOK_CLAIM_WINDOW (resolveHookClaimWindow) still overrides this default.
//
// The window fences when a claim may START. A claim that starts inside it gets
// its own reserved hookClaimMutationTimeout budget (hookClaimMutationBudget) rather
// than whatever sliver of the window the read left, so a found bead is always
// claimable; the straddle unwind fires only past window + that reserve.
var hookClaimWindowDefault = hookWorkQueryTimeout + hookClaimMutationTimeout

// hookClaimNonTurnEnvMarkers are the environment markers that prove a
// `gc hook --claim` process is a provider CALLBACK rather than an agent turn.
// gc sets all three itself: GC_HOOK_CALLBACK_LANE on every child of the managed
// `gc hook run` wrapper, and GC_MANAGED_SESSION_HOOK / GC_HOOK_EVENT_NAME on the
// rendered per-provider hook commands (internal/hooks, and the pack overlays'
// hooks.json). They are per-command prefixes on those callback lanes, never part
// of a session's own turn environment, so a turn carries none of them.
var hookClaimNonTurnEnvMarkers = []string{
	"GC_HOOK_CALLBACK_LANE",
	"GC_MANAGED_SESSION_HOOK",
	"GC_HOOK_EVENT_NAME",
}

var hookClaimCommandRunnerWithEnvContext = beads.ExecCommandRunnerWithExactEnvContext

// hookClaimNonTurnMarker returns the first non-turn marker present in env, or ""
// when this invocation looks like a real agent turn.
//
// An explicitly falsy value is not a marker: a shell that exports
// GC_HOOK_CALLBACK_LANE=0 must not fence its own turn.
func hookClaimNonTurnMarker(env []string) string {
	for _, key := range hookClaimNonTurnEnvMarkers {
		switch strings.ToLower(hookClaimEnvValue(env, key)) {
		case "", "0", "false":
			continue
		default:
			return key
		}
	}
	return ""
}

// resolveHookClaimWindow returns this invocation's claim window, honoring the
// GC_HOOK_CLAIM_WINDOW operator escape hatch (a Go duration). An unparseable or
// non-positive override falls back to the default rather than disabling the
// fence, which is the direction that stays safe.
func resolveHookClaimWindow() time.Duration {
	if v := strings.TrimSpace(os.Getenv("GC_HOOK_CLAIM_WINDOW")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return hookClaimWindowDefault
}

// hookClaimWindowExpiry is the observation an expired claim window reports: how
// old the invocation was, and whether its parent is still alive. A dead parent
// (reparented to init) is the process-table signature of the orphaned tool call
// this fence exists to stop.
type hookClaimWindowExpiry struct {
	BeadID        string
	InvocationAge time.Duration
	ParentAlive   bool
}

// hookClaimReleaseRecord is one claim given back because it could not be
// delivered to a live consumer.
type hookClaimReleaseRecord struct {
	BeadID   string
	Assignee string
	Reason   string
}

type hookClaimOptions struct {
	Assignee   string
	RootBeadID string
	// SessionID is this session's durable bead ID. Assignee is deliberately the
	// alias/agent form that read paths query through GC_AGENT, but a continuation
	// pin means "run this on THIS session", which only a session identity can
	// express. See continuationPinAssignee.
	SessionID          string
	IdentityCandidates []string
	RouteTargets       []string
	Env                []string
	StoreRef           string
	DrainAck           bool
	JSON               bool
	// StrictDrainAck reports that the city runs the v2 session reconciler
	// (cityRunsV2), under which a drain-ack is row-bound and can be refused.
	// It only picks the drain-pending hint, so it is asked only when that
	// hint prints: asking may probe the controller socket. Nil is legacy.
	StrictDrainAck func() bool
	// AutoReclaimStaleClaims opts into a scoped stale-lease reclaim attempt
	// (ga-7rj87d) when a route-matched candidate's only claim blocker is an
	// existing assignee. Off by default; wired from config.Agent.
	AutoReclaimStaleClaims bool
	// RuntimeActor is this process's BEADS_ACTOR: the identity every later bd
	// mutation from the worker's shell runs as. Adoption re-stamps a bead held
	// under a legacy spelling only when this equals Assignee, so the rewrite
	// always makes the stored assignee match the actor bd will check.
	RuntimeActor string
	// StartedFence is this incarnation's instance token and generation, which
	// fence the started write. It comes from the process env, never Env: Env is
	// built for subprocesses, and its inherited-secret filter drops
	// GC_INSTANCE_TOKEN.
	StartedFence hookStartedFence
	// PoolSeat is where the controller placed this pool seat, read off the
	// session row the claim fence verified (hookClaimPoolSeatFor). It is the
	// zero value for a named, manual or session-less claimant and whenever the
	// fence did not read the row, which turns the seat checks of the
	// fresh-claim tier off (hookClaimSeatLeaves).
	PoolSeat hookPoolSeat
	// WorkOutcomeVeto reports that the work query's rows carry no
	// gc.work_outcome=blocked veto: bd serves them, and bd treats every closed
	// blocker as satisfied (hookClaimWorkQueryNeedsWorkOutcomeVeto). Both claim
	// tiers then judge each candidate just before claiming it
	// (hookClaimWorkOutcomeVetoed). It is false where the rows are already
	// vetoed, and adoption never consults it.
	WorkOutcomeVeto bool
	// WorkQueryGenerated reports that the work query is the agent's generated
	// one, not a custom work_query, so its rows are bd's own and may vouch for
	// their edges (hookClaimWorkOutcomeRows).
	WorkQueryGenerated bool
	// WithheldContinuation is the generated query's withheld continuation
	// (config.QueryTopology.WithheldContinuation), which reads a store past the
	// rows the veto withheld there (hook_claim_withheld_continuation.go). Empty
	// for a custom work_query, which has none, and wherever the veto is off.
	WithheldContinuation string
	// workOutcomeRows is what the rows of the store being claimed from say
	// about their own edges, set by tryHookClaim for the veto's reads.
	workOutcomeRows beads.ListingRows
	// continuationRound is the round of a read past withheld rows these
	// options claim from, and 0 for a store's first read.
	continuationRound int
}

// continuationPinAssignee returns the identity a continuation sibling is pinned
// to. It prefers the session's durable bead ID because that is the only value
// the consumers of an assignee agree on: ComputeAwakeSet matches it via
// sessionAssigneeMatches (assignee == bead.ID), and the session's own re-poll
// queries $GC_SESSION_ID first.
//
// Assignee cannot serve here. With no alias or agent in the environment it falls
// through to the runtime session-name form — GC_SESSION_NAME, resolved via
// hookSessionAgentForQuery in the pool-worker path where this fix is load-bearing
// (gascity--gc__implementation-worker-5-pool) — which is not what a session bead
// records as session_name
// (gc__implementation-worker-gcs-session-<id>). Beads pinned to that form matched
// no session identity at all, so wake demand could never reach them and the
// molecule stalled permanently.
//
// The reconciler's continuation-claim CANDIDATE gate is NOT one of those
// consumers: evaluateReadyContinuationClaimCandidate (build_desired_state.go)
// admits a row only when the root's gc.session_name equals the sibling's
// assignee, and that key only ever holds a session name / alias
// (sessionBeadIdentifier), never a bead ID — so a bead-ID pin is absent
// before currentSessionAssigneeIdentities is ever consulted. That is
// follow-up, not a regression: the slot-label form failed the same gate.
func continuationPinAssignee(opts hookClaimOptions) string {
	if id := strings.TrimSpace(opts.SessionID); id != "" {
		return id
	}
	return opts.Assignee
}

type hookClaimOps struct {
	Runner             WorkQueryRunner
	Claim              hookClaimFunc
	ListContinuation   hookListContinuationFunc
	AssignContinuation hookAssignContinuationFunc
	DrainAck           hookDrainAckFunc
	// DrainPending reports whether the session bead named by sessionID is
	// already draining, i.e. whether this seat has been told to stop. It is the
	// F-D fence's only input and is read from the SESSION row rather than from
	// provider meta: reconciler-tracked drains never set GC_DRAIN, so provider
	// meta does not cover the population this fence exists for.
	DrainPending hookDrainPendingFunc
	// InputVerdict resolves a candidate to its workflow root and reports the
	// state of that root's input convoy: pending, complete (tracked work
	// terminal or handed off), or purged (proven absent by the prover it is
	// handed). RetireWorkflow retires a root it reports complete or purged.
	InputVerdict hookInputVerdictFunc
	// RetireWorkflow closes a workflow root and its open steps as the
	// verdict's state says: gc.outcome=skipped for complete input, a hard
	// failure with gc.failure_reason=input_purged for purged input.
	RetireWorkflow hookRetireWorkflowFunc
	// ProveInputAbsent proves workflow input ids absent from every store of
	// the city. Nil proves nothing, so no input is ever read as purged.
	ProveInputAbsent workflowInputAbsenceProver
	// EmitClaimRejected publishes a bead.claim_rejected event when a claim is
	// lost to a different live claimant (ADR-0009). Best-effort.
	EmitClaimRejected hookEmitClaimRejectedFunc
	// EmitClaimFailed publishes a bead.claim_failed event when a served
	// candidate is skipped because its claim write failed: the controller's
	// claim-loop guard counts these (claim_loop_guard.go). Best-effort.
	EmitClaimFailed func(beadID string, opts hookClaimOptions, err error)
	// ResolveWorkBranch returns the git branch of the worker's worktree, stamped
	// onto the bead as gc.work_branch at claim time. It is handed a tree that
	// already carries the repository it resolved to, so the branch comes from the
	// repository the store exclusion was decided against. Empty result (no repo /
	// detached HEAD) omits the branch key — the session back-reference is still
	// stamped.
	ResolveWorkBranch hookResolveWorkBranchFunc
	// ResolveSessionWorkDir returns the checkout the CLAIMING session is running
	// in, used only as the fallback when the bead records no checkout of its own
	// (gc-2n4c: a pool-routed bead cannot record one, because no slot is chosen
	// until this claim). Empty result means nothing is knowable and nothing is
	// stamped.
	ResolveSessionWorkDir hookResolveSessionWorkDirFunc
	// SeatInManagedWorktree reports whether a pool seat's directory is a
	// managed worktree: the controller started the seat inside a bead's
	// verified worktree (hookClaimSeatInManagedWorktree). An error means the
	// probe could not tell.
	SeatInManagedWorktree func(seatWorkDir string) (bool, error)
	// StampWorkMeta writes the claim-time execution-identity metadata patch
	// (gc.work_branch and/or the durable session back-reference gc.session_id /
	// gc.session_name) onto the claimed bead in ONE update. Best-effort.
	StampWorkMeta hookStampWorkMetaFunc
	// StampSessionClaim records the claimed bead id on the CLAIMING SESSION's own
	// bead — the reverse direction from StampWorkMeta, and the only route by
	// which the step's shell can later learn which bead it is running.
	// Best-effort.
	StampSessionClaim hookStampSessionClaimFunc
	// ReadWorkMeta is the post-stamp authoritative readback used only to
	// establish the durable lifecycle-start emission point.
	ReadWorkMeta func(context.Context, string, []string, string, string) (beads.Bead, error)
	// ConfirmBlocked re-derives whether a bead is really blocked, from its live
	// dependencies rather than bd's denormalized is_blocked projection (which
	// production reads do not carry). Diagnostics-only: the demand/claim
	// divergence classifier calls it to settle a row it cannot classify from the
	// bead alone. Nothing on the claim path reads it.
	ConfirmBlocked           func(context.Context, string, []string, string, string) (bool, error)
	EmitExecutionStepStarted func(beads.Bead, string, []string, string)
	// PublishRunMap writes best-effort session-to-run correlation without
	// mutating the session bead after a successful work claim.
	PublishRunMap hookPublishRunMapFunc
	// ProvisionWorktree creates/verifies a gc-owned workspace for the claimed
	// bead before the receipt is delivered. Nil keeps the historical claim path.
	ProvisionWorktree hookProvisionWorktreeFunc
	// EnqueueContinuationNudge enqueues a hook-claim-continuation nudge for the
	// claiming session when a pool graph.v2 workflow root was freshly claimed and
	// has at least one pre-assigned sibling step. This propels the root → step-1
	// transition without requiring an external gc session nudge. Best-effort.
	// ACP-transport sessions require daemon.nudge_dispatcher = "supervisor" for
	// delivery; the legacy per-session poller cannot deliver to ACP sessions.
	EnqueueContinuationNudge hookEnqueueContinuationNudgeFunc
	// Release gives back a claim this invocation won but could not deliver. It
	// is compare-and-swap on the assignee (release-if-current), so a claim that
	// legitimately changed hands in the meantime is left alone. It reports
	// whether the release actually landed.
	Release hookClaimReleaseFunc
	// EmitClaimWindowExpired and EmitClaimReleased publish the two turn-binding
	// facts. Best-effort, like EmitClaimRejected.
	EmitClaimWindowExpired func(hookClaimWindowExpiry)
	EmitClaimReleased      func(hookClaimReleaseRecord)
	Now                    func() time.Time
	// Sleep paces the claim-read retry loop (selectStoreWithWorkRetrying). It is
	// a seam so tests can drive the loop against a fake clock that Now reads.
	Sleep func(time.Duration)
	// InvokedAt is when this `gc hook --claim` invocation began, and ClaimWindow
	// is how long after it a claim mutation may still run. Together they are the
	// turn-binding fence: a claim reaching a CAS past InvokedAt+ClaimWindow has
	// outlived the turn that asked for it. `gc hook --claim` stamps InvokedAt when
	// the command starts (hookCity.claimOps); applyDefaults fills whichever is
	// still zero, once per invocation, so every federated leg shares ONE window
	// rather than getting a fresh one each time the loop copies the ops.
	InvokedAt   time.Time
	ClaimWindow time.Duration
	// ClassRoute is the relocated coordination-class binding these seams
	// escalate to, or nil on a city that relocates nothing. It is not a seam:
	// it is here so claimHookWorkWithRunner — the only caller that knows the
	// whole work fan-out — can hand the route its leg set, which is what lets a
	// not-found from ONE leg be checked against the others before it opens the
	// escalation. See claim_class_route.go.
	ClassRoute *hookClaimClassRoute
	// ClassesRelocated reports that the city relocates its coordination
	// classes even when ClassRoute is nil because the route degraded (a
	// binding with no claim CAS): a bead its leg serves may then reside in the
	// binding, so an adoption's leg is a proven residence only when its
	// readback found the bead there (hookStartedKeyFor).
	ClassesRelocated bool
	// ReclaimStale attempts a scoped stale-lease reclaim (ga-7rj87d FR1/FR2)
	// for exactly one candidate bead ID. Only consulted when
	// hookClaimOptions.AutoReclaimStaleClaims is set.
	ReclaimStale hookClaimReclaimFunc
	// EmitHookClaimReclaimedStale publishes hook.claim.reclaimed_stale
	// (ga-7rj87d FR5) after a successful reclaim-then-claim in the same
	// cycle. Best-effort, like the other Emit* seams.
	EmitHookClaimReclaimedStale func(beadID, previousOwner, newAssignee string)
	// RestampAdopted conditionally moves an adopted bead from a legacy
	// spelling of this session to the claim identity (see
	// restampHookAdoption). Only a CAS may back it: a lost CAS is how the
	// caller learns someone else took the bead.
	RestampAdopted hookClaimRestampFunc
	// RecordWorkStarted records a claim handed to a turn in the session row's
	// work_started cell, by a CAS on the row (PHASE1-2 §6.4). It refuses a
	// claim the controller is releasing and a stale incarnation's write.
	RecordWorkStarted hookRecordWorkStartedFunc
	// ForgetWorkStarted drops a claim from work_started before an unwind
	// gives it back. Best-effort.
	ForgetWorkStarted hookForgetWorkStartedFunc
	// ReadWorkStarted reads the session row's raw work_started cell: the
	// drain-ack fence's input.
	ReadWorkStarted hookReadWorkStartedFunc
	// ReadSessionTrigger reads the session row's gc.trigger_bead_id stamp: the
	// row the controller counted when it spawned the seat, read only by the
	// demand/claim divergence diagnostics after the drain result is written.
	ReadSessionTrigger hookReadSessionTriggerFunc
	// StoreRef names the work leg at dir as the work cells key a claim that
	// resides in it (claimStoreRef), or "" when it is not knowable. A claim
	// the class route took resides in the binding instead: the cells' key for
	// a claim is hookStartedKeyFor's, never this alone.
	StoreRef func(dir string) string
	// EmitWorkStartedUnrecorded publishes work.started_unrecorded when a
	// claim is delivered without its work_started record. Best-effort.
	EmitWorkStartedUnrecorded func(sessionID, template, beadID string, cause error)
	// WorkflowStore opens the store a candidate's workflow ancestry is read
	// from, and a candidate stranded under a stopped workflow is closed in,
	// writing as actor (see hookClaimWorkflowStop).
	WorkflowStore hookWorkflowStoreFunc
	// AnnounceBeadEvents records the work-store writes this invocation has
	// made so far in the city event log, so the supervisor's run views see
	// them (hook_claim_bead_events.go). Called once a claim is kept, before
	// its result is written. Nil — the default — announces nothing; only
	// claimHookWork installs it. Best-effort.
	AnnounceBeadEvents func()
	// ReadWorkOutcomeVerdicts judges, in one read, beadIDs the store at dir
	// served against the gc.work_outcome=blocked veto
	// (beads.BdStore.ReadyWorkOutcomeVerdicts): each withheld id with its
	// blocker, and each id it could not judge with why. Consulted only under
	// hookClaimOptions.WorkOutcomeVeto, once per candidate per invocation
	// unless its read failed (workOutcomeVerdicts).
	ReadWorkOutcomeVerdicts hookReadWorkOutcomeVerdictsFunc
	// workOutcomeVerdicts holds this invocation's ReadWorkOutcomeVerdicts
	// answers. It is a pointer so every copy of the ops, each tier's and each
	// fan-out leg's, shares one; applyDefaults creates it.
	workOutcomeVerdicts *hookWorkOutcomeVerdicts
	// CallerDeadline is when the work this claim does must be done for its
	// caller to keep its output, and false without one
	// (hookClaimCallerDeadline). It bounds the veto's reads, their retries,
	// and the claim budget they extend (claimCeiling).
	CallerDeadline func() (time.Time, bool)
	// WithheldMemo remembers, per store and session, a read past withheld rows
	// that found nothing to claim, so the next claim does not repeat it while
	// nothing changed (hookWithheldMemo). Nil remembers nothing; claimHookWork
	// installs the city's.
	WithheldMemo hookWithheldMemo
}

type (
	hookClaimFunc                 func(context.Context, string, []string, string, string) (beads.Bead, bool, error)
	hookListContinuationFunc      func(context.Context, string, []string, string, string) ([]beads.Bead, error)
	hookAssignContinuationFunc    func(context.Context, string, []string, string, string) error
	hookDrainAckFunc              func(io.Writer) error
	hookDrainPendingFunc          func(sessionID string) (bool, error)
	hookInputVerdictFunc          func(ctx context.Context, dir string, env []string, candidate beads.Bead, identityCandidates []string, prove workflowInputAbsenceProver) (workflowInputVerdict, error)
	hookRetireWorkflowFunc        func(ctx context.Context, dir string, env []string, verdict workflowInputVerdict) error
	hookEmitClaimRejectedFunc     func(beadID, existingClaimant, attemptedClaimant string)
	hookResolveWorkBranchFunc     func(tree hookClaimWorkTree) string
	hookResolveSessionWorkDirFunc func(sessionID string) string
	hookStampWorkMetaFunc         func(ctx context.Context, dir string, env []string, beadID, assignee string, patch map[string]string) error
	hookStampSessionClaimFunc     func(sessionID, beadID string) error
	hookPublishRunMapFunc         func(runID, beadID string, sessionKeys ...string) error
	hookProvisionWorktreeFunc     func(beads.Bead, hookClaimOptions, hookClaimOps, string, io.Writer) (hookProvisionedWorktree, beads.Bead, error)
	hookClaimReleaseFunc          func(ctx context.Context, dir string, env []string, beadID, assignee string) (bool, error)
	// hookClaimReclaimFunc attempts a scoped stale-lease reclaim for exactly
	// one bead ID (ctx, dir, env, beadID) and reports whether it reclaimed
	// the lease and, if so, the previous owner.
	hookClaimReclaimFunc func(context.Context, string, []string, string) (bool, string, error)
	// hookClaimRestampFunc (ctx, dir, env, beadID, fromAssignee, toAssignee)
	// moves an in_progress bead from one exact assignee to another only while
	// it still carries fromAssignee, reporting whether it now carries
	// toAssignee.
	hookClaimRestampFunc func(context.Context, string, []string, string, string, string) (bool, error)
	// hookEnqueueContinuationNudgeFunc enqueues the claiming session's
	// hook-claim-continuation nudge, keyed by the claim assignee, for the
	// workflow root it claimed; it warns on stderr of a nudge it refused.
	hookEnqueueContinuationNudgeFunc func(assignee, rootID string, stderr io.Writer)
	hookRecordWorkStartedFunc        func(sessionID string, fence hookStartedFence, key hookStartedKey, via string) (hookStartedResult, error)
	hookForgetWorkStartedFunc        func(sessionID string, key hookStartedKey) error
	hookReadWorkStartedFunc          func(sessionID string) (string, error)
	hookReadSessionTriggerFunc       func(sessionID string) (string, error)
	// hookWorkflowStoreFunc (ctx, dir, env, beadID, actor) opens the store
	// that holds beadID's workflow, writing as actor.
	hookWorkflowStoreFunc func(ctx context.Context, dir string, env []string, beadID, actor string) beads.Store
	// hookReadWorkOutcomeVerdictsFunc (ctx, dir, env, beadIDs, rows) judges
	// beadIDs against the gc.work_outcome=blocked veto. rows is what the
	// work query's rows say about their own edges; a row that vouches for its
	// edges costs no dependency read (beads.BdStore.ReadyWorkOutcomeVerdicts).
	hookReadWorkOutcomeVerdictsFunc func(ctx context.Context, dir string, env []string, beadIDs []string, rows beads.ListingRows) beads.WorkOutcomeVerdicts
)

type hookClaimJSONResult struct {
	SchemaVersion        string   `json:"schema_version"`
	OK                   bool     `json:"ok"`
	Command              string   `json:"command"`
	Action               string   `json:"action"`
	Reason               string   `json:"reason,omitempty"`
	BeadID               string   `json:"bead_id,omitempty"`
	Assignee             string   `json:"assignee,omitempty"`
	Route                string   `json:"route,omitempty"`
	RootBeadID           string   `json:"root_bead_id,omitempty"`
	ContinuationGroup    string   `json:"continuation_group,omitempty"`
	ContinuationAssigned []string `json:"continuation_assigned,omitempty"`
	WorkDir              string   `json:"work_dir,omitempty"`
	WorkBranch           string   `json:"work_branch,omitempty"`
	DrainAcknowledged    bool     `json:"drain_acknowledged,omitempty"`
}

type hookProvisionedWorktree struct {
	WorkDir    string
	WorkBranch string
}

// hookClaimResult is the outcome of attempting a claim against one store's
// captured work-query output. A terminal result has already written its final
// output — a claim, an existing assignment, or a hard error — and the caller
// must return code as-is. A non-terminal result means the store yielded no
// claimable work (it was empty/unready, every claimable candidate was lost to
// another claimant, or every claimable candidate's claim mutation errored and was
// skipped) and NO terminal output was written, so a federated caller may try a
// later store before writing the single no-work drain.
type hookClaimResult struct {
	terminal bool
	code     int
	// claimsErrored is set on a NON-terminal result when one or more eligible
	// candidates' claim mutations errored and nothing was ultimately claimed. It
	// lets the shared no-work drain report a distinct "claims_errored" reason
	// instead of a healthy "no_work", so an operational write failure (store
	// contention or a controller-socket flap in the read→write window) — or an
	// assigned candidate this store cannot resolve at all, the split-city
	// see-but-cannot-claim shape, or a candidate withheld because its
	// blocker could not be read (hookClaimWithheldByClosedBlocker) — is not
	// laundered into an idle signal. Meaningless on a terminal result.
	claimsErrored bool
	// left is the claimable work a NON-terminal result's fresh-claim tier left
	// to a session in another directory (hookClaimSeatLeaves). The caller names
	// it only when the whole invocation claims nothing
	// (reportHookClaimLeftToAnotherSession).
	left []beads.Bead
	// vetoUnread is set on a NON-terminal result when a candidate was passed
	// over because its gc.work_outcome=blocked veto could not be read
	// (hookClaimWorkOutcomeVetoed): the first such read's error. An invocation
	// that then claims nothing reports it as a failed store read, never as no
	// work (reportHookClaimVetoUnread).
	vetoUnread error
	// lostRace is set on a NON-terminal result when a claim was lost to
	// another claimant: a rejected CAS, or a re-stamp that found the bead had
	// changed hands. A store that lost a race is not read past its withheld
	// rows (claimPastWithheldRows): what it served was taken, not hidden.
	lostRace bool
}

// tryHookClaim runs the work query for one store (dir, via ops.Runner) and
// attempts to claim a ready candidate. It returns a terminal result once a
// claim, existing assignment, or hard error has been written, or a non-terminal
// result — with NO output written — when the store yielded no claimable work, so
// a federated caller can try a later store before draining. opts and ops are
// normalized in place so a non-terminal caller can reuse the normalized ops
// (defaults applied) for the shared drain.
func tryHookClaim(workQuery, dir string, opts *hookClaimOptions, ops *hookClaimOps, stdout, stderr io.Writer) hookClaimResult {
	opts.Assignee = strings.TrimSpace(opts.Assignee)
	opts.IdentityCandidates = hookClaimIdentityCandidates(append([]string{opts.Assignee}, opts.IdentityCandidates...)...)
	opts.RouteTargets = hookClaimRouteTargets(opts.RouteTargets...)
	if opts.Assignee == "" {
		fmt.Fprintln(stderr, "gc hook --claim: assignee not specified (set $GC_SESSION_NAME or $GC_SESSION_ID)") //nolint:errcheck
		return hookClaimResult{terminal: true, code: 1}
	}
	if ops.Runner == nil {
		fmt.Fprintln(stderr, "gc hook --claim: missing work query runner") //nolint:errcheck
		return hookClaimResult{terminal: true, code: 1}
	}
	ops.applyDefaults()
	now := ops.Now

	// F-A. A provider callback is not a turn: its stdout goes to the hook
	// runner, not to a model, so a claim minted here is parked the instant it is
	// won. Refuse before any mutation, and refuse WITHOUT consuming --drain-ack —
	// a callback must never acknowledge the session's drain on the session's
	// behalf. Exit 0 so the provider does not retry the refusal every prompt.
	//
	// Only --claim is fenced. A callback's read-only hook uses (--inject, plain
	// discovery, nudge drain, mail check) never reach here.
	if marker := hookClaimNonTurnMarker(opts.Env); marker != "" {
		return hookClaimResult{terminal: true, code: writeHookClaimNonTurnDrain(marker, *opts, stdout, stderr)}
	}

	// F-D. A seat whose session row already says `draining` must not take new
	// work. The hook's drain protocol was "drain only when idle" by
	// construction — --drain-ack is consumed ONLY on the no-work path — so on a
	// busy repo a draining seat kept finding claimable work and postponed its
	// own drain indefinitely. That is the working-while-draining wedge: the
	// specimen seat claimed and executed a preflight three hours into its drain
	// while the graph store recorded that step under a fresher seat.
	//
	// PRE-MUTATION, NOT PRE-QUERY. In this function the fence precedes
	// ops.Runner, but the production caller (claimHookWorkWithRunner) has
	// already run the federated work query to SELECT a store and passes a
	// pre-captured runner, so on that path the probe runs after the query. The
	// guarantee this fence actually makes is the one that matters: no claim CAS,
	// no adoption, no stamp. A draining seat still pays the query it no longer
	// needs — waste, bounded by its remaining polls, not a correctness gap.
	//
	// Refusing here also puts the fence ahead of hookClaimExistingAssignment.
	// Adoption is deliberately fenced too: letting a draining seat resume its
	// own in-progress bead re-parks the identical wedge. That work belongs to
	// the dead-assignee and reopen lanes once the drain completes.
	//
	// The refusal rides the existing "drain" action — the agent protocol already
	// treats it as "wind down" — and it CONSUMES --drain-ack. That is the entire
	// point: it converts a wedge into a prompt self-drain. F-A's stale-session
	// refusal honors --drain-ack too (writeHookClaimStaleSessionDrain), so that
	// is not the delta. On this door the delta is the population covered — a seat
	// carrying GC_SESSION_ID without GC_INSTANCE_TOKEN, where
	// fenceHookClaimSession returns handled=false and never classifies the row —
	// plus the distinct drain_pending reason reported for it. A seat carrying
	// both already reports stale_session from F-A, which classifies `draining`
	// through the default arm of hookClaimSessionEligibility; here F-D is
	// redundant defense in depth.
	// A continuation round (claimPastWithheldRows) re-reads a store this
	// invocation has already fenced, moments ago, so it does not probe again.
	if sessionID := hookClaimSessionID(opts.Env); sessionID != "" && opts.continuationRound == 0 {
		pending, err := ops.DrainPending(sessionID)
		switch {
		case hookDrainProbeFailsClosed(err):
			// A standing storage refusal fails CLOSED; see
			// hookDrainProbeFailsClosed for why it is not a transient.
			hookEmitDrainFenceUnavailable(stderr, sessionID, hookClaimEnvValue(opts.Env, "GC_TEMPLATE"), err)
			return hookClaimResult{terminal: true, code: reportHookDrainFenceClosed("gc hook --claim", sessionID, err, stderr)}
		case err != nil:
			if opts.RootBeadID != "" {
				return hookClaimResult{terminal: true, code: reportClaimWorkQueryFailure(err, stderr)}
			}
			// Fail open on a transient fault. This probe is one store read on every agent turn in the
			// city, so a store hiccup here must not idle every healthy seat; the
			// drain lanes remain the backstop exactly as they are today. Name the
			// fault without the alarming refusal wording, the same shape the
			// runtime-identity fence's store-unavailable arm uses.
			//
			// The event is what makes failing open survivable. A persistent probe
			// fault switches this fence AND the runtime-identity fence off
			// fleet-wide, and stderr inside an agent pane is not an operator
			// signal; this record is the only thing off-pane that distinguishes
			// "fence acting" from "fence inert".
			fmt.Fprintf(stderr, "gc hook --claim: drain-pending probe unavailable for %s: %v; proceeding to claim\n", sessionID, err) //nolint:errcheck
			hookEmitDrainFenceUnavailable(stderr, sessionID, hookClaimEnvValue(opts.Env, "GC_TEMPLATE"), err)
		case pending:
			return hookClaimResult{terminal: true, code: writeHookClaimDrainPending(hookClaimLabel, sessionID, *opts, *ops, dir, stdout, stderr)}
		}
	}

	output, err := ops.Runner(workQuery, dir)
	if err != nil {
		return hookClaimResult{terminal: true, code: reportClaimWorkQueryFailure(err, stderr)}
	}

	normalized := normalizeWorkQueryOutput(strings.TrimSpace(output))
	normalized = filterUnreadyHookCandidates(normalized, now())
	if !workQueryHasReadyWork(normalized) {
		return hookClaimResult{}
	}
	candidates, skipped, err := decodeHookClaimBeads(normalized)
	if err != nil {
		fmt.Fprintf(stderr, "gc hook --claim: requires JSON work_query output to identify claim candidates: %v\n", err) //nolint:errcheck
		return hookClaimResult{terminal: true, code: 1}
	}
	opts.workOutcomeRows = hookClaimWorkOutcomeRows(normalized, dir, *opts)
	for _, skip := range skipped {
		if opts.RootBeadID != "" {
			return hookClaimResult{terminal: true, code: reportClaimWorkQueryFailure(skip.Err, stderr)}
		}
		fmt.Fprintf(stderr, "gc hook --claim: skipping undecodable bead %s: %v\n", skip.ID, skip.Err) //nolint:errcheck
	}
	if opts.RootBeadID != "" {
		candidates = slices.DeleteFunc(candidates, func(b beads.Bead) bool { return !hookRootContains(opts.RootBeadID, b) })
	}
	if len(candidates) == 0 {
		return hookClaimResult{}
	}

	if opts.RootBeadID != "" {
		// The frontier is federated, while domain checks and claim writes use
		// this leg. Prove residence before consulting its workflow/input state.
		// Absence permits another leg; a failed lookup proves nothing.
		ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
		local := make([]beads.Bead, 0, len(candidates))
		for _, candidate := range candidates {
			canonical, err := ops.ReadWorkMeta(ctx, dir, opts.Env, candidate.ID, opts.Assignee)
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			if err != nil {
				cancel()
				return hookClaimResult{terminal: true, code: reportClaimWorkQueryFailure(err, stderr)}
			}
			if hookRootContains(opts.RootBeadID, canonical) &&
				(canonical.Status == "open" || canonical.Status == "in_progress") &&
				!beadmeta.HasDispatchHold(canonical.Labels) {
				local = append(local, canonical)
			}
		}
		cancel()
		candidates = local
	}

	// Retire, before any tier looks at them, the candidates whose workflow has
	// nothing left to do because its input convoy work is already terminal or
	// no longer exists anywhere.
	candidates, err = retireDoneWorkflowCandidates(candidates, *opts, *ops, dir, stderr)
	if err != nil {
		return hookClaimResult{terminal: true, code: reportClaimWorkQueryFailure(err, stderr)}
	}
	if len(candidates) == 0 {
		return hookClaimResult{}
	}
	if opts.continuationRound > 0 {
		hookClaimPrefetchWorkOutcomes(candidates, *opts, *ops, dir)
	}

	if result, bead, ok := hookClaimExistingAssignment(candidates, *opts); ok {
		var verdict hookAdoptionVerdict
		var canonicalAssignee string
		if opts.RootBeadID != "" {
			ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
			canonical, err := ops.ReadWorkMeta(ctx, dir, opts.Env, bead.ID, opts.Assignee)
			cancel()
			if errors.Is(err, beads.ErrNotFound) {
				return hookClaimResult{}
			}
			if err != nil {
				return hookClaimResult{terminal: true, code: reportClaimWorkQueryFailure(err, stderr)}
			}
			if !hookRootContains(opts.RootBeadID, canonical) || canonical.Status != "in_progress" || !hookClaimHasIdentity(canonical.Assignee, opts.IdentityCandidates) || hookClaimExcludesSession(canonical, *opts) {
				return hookClaimResult{}
			}
			bead = canonical
			verdict, canonicalAssignee = hookAdoptionOwned, canonical.Assignee
		} else {
			verdict, canonicalAssignee = certifyHookAdoption(bead, *opts, *ops, dir, stderr)
		}
		// Adoption mints no CAS, so until now it minted its receipt on the word
		// of the work query alone — and a stale caching-store row survives long
		// enough to re-serve a bead the dispatcher already gave to a fresher
		// seat. Certify against the canonical store before promising it.
		// Holding a bead is no reason to resume it once its workflow stopped:
		// the step a worker took before its root failed is exactly the one a
		// re-poll would otherwise hand straight back. A stopped bead is closed
		// and not adopted, and the claim tiers below look for live work.
		stopped := false
		if verdict != hookAdoptionRefused {
			var err error
			stopped, err = hookClaimStoppedAdoption(bead, canonicalAssignee, *opts, *ops, dir, stderr)
			if err != nil {
				return hookClaimResult{terminal: true, code: reportClaimWorkQueryFailure(err, stderr)}
			}
		}
		if verdict != hookAdoptionRefused && !stopped {
			if restamped, adopt := restampHookAdoption(bead, canonicalAssignee, verdict, *opts, *ops, dir, stderr); adopt {
				bead = restamped
				result.Assignee = restamped.Assignee
				// The readback's verdict, never hookClaimMinted: adoption
				// returns work this session already owned.
				return hookClaimResult{terminal: true, code: writeHookClaimWorkResultForBead(result, bead, *opts, *ops, dir, verdict, time.Time{}, stdout, stderr)}
			}
		}
		// Not adopted — the canonical store named another owner, or the bead is
		// held under a legacy spelling that could not be moved to this worker's
		// actor. Fall through to the claim tiers: neither tier can match this
		// row anyway (ready requires open, eligible requires an empty
		// assignee), so this ends in the shared drain unless there is other
		// work to do. Draining is the point — an unclosable bead in hand is the
		// #5716 loop, while a drain leaves the bead in place, adoptable by the
		// next attempt once the store recovers, and the operator with the
		// recovery command restampHookAdoption printed.
	}

	readyResult := claimFirstReadyHookAssignment(candidates, *opts, *ops, dir, stdout, stderr)
	if readyResult.terminal {
		return readyResult
	}
	eligibleResult := claimFirstEligibleHookCandidate(candidates, *opts, *ops, dir, stdout, stderr)
	// A skipped assigned-tier claim error must survive the handoff to the routed
	// tier: both tiers feed ONE shared drain, and dropping the flag here would
	// launder an assigned-tier write failure into a healthy no_work.
	if !eligibleResult.terminal && readyResult.claimsErrored {
		eligibleResult.claimsErrored = true
	}
	// So must an assigned candidate whose veto could not be read: the shared
	// drain is not written for a store that could not be judged.
	if !eligibleResult.terminal && eligibleResult.vetoUnread == nil {
		eligibleResult.vetoUnread = readyResult.vetoUnread
	}
	// And a race the assigned tier lost: the store's answer was taken, not
	// hidden by withheld rows.
	if !eligibleResult.terminal && readyResult.lostRace {
		eligibleResult.lostRace = true
	}
	return eligibleResult
}

// applyDefaults fills any unset op seam with its production implementation, so
// callers (and tests) only override the seams they care about. Runner has no
// default — a missing work-query runner is a caller error handled in doHookClaim.
func (ops *hookClaimOps) applyDefaults() {
	if ops.Claim == nil {
		ops.Claim = hookClaimWithBdStore
	}
	if ops.ListContinuation == nil {
		ops.ListContinuation = hookListContinuationWithBdStore
	}
	if ops.AssignContinuation == nil {
		ops.AssignContinuation = hookAssignContinuationWithBdStore
	}
	if ops.DrainAck == nil {
		ops.DrainAck = hookRuntimeDrainAck
	}
	if ops.DrainPending == nil {
		ops.DrainPending = hookSessionDrainPending
	}
	if ops.InputVerdict == nil {
		ops.InputVerdict = hookInputDoneWithBdStore
	}
	if ops.RetireWorkflow == nil {
		ops.RetireWorkflow = hookRetireWorkflowWithBdStore
	}
	if ops.EmitClaimRejected == nil {
		ops.EmitClaimRejected = hookEmitClaimRejected
	}
	if ops.EmitClaimFailed == nil {
		ops.EmitClaimFailed = hookEmitClaimFailed
	}
	if ops.ResolveWorkBranch == nil {
		ops.ResolveWorkBranch = hookResolveWorkBranch
	}
	if ops.ResolveSessionWorkDir == nil {
		ops.ResolveSessionWorkDir = hookResolveSessionWorkDir
	}
	if ops.SeatInManagedWorktree == nil {
		ops.SeatInManagedWorktree = hookClaimSeatInManagedWorktree
	}
	if ops.StampWorkMeta == nil {
		ops.StampWorkMeta = hookStampWorkMetaWithBdStore
	}
	if ops.StampSessionClaim == nil {
		ops.StampSessionClaim = hookStampSessionCurrentClaim
	}
	if ops.PublishRunMap == nil {
		ops.PublishRunMap = writeRunMap
	}
	if ops.EnqueueContinuationNudge == nil {
		ops.EnqueueContinuationNudge = hookContinuationNudgeEnqueue
	}
	if ops.ReadWorkMeta == nil {
		ops.ReadWorkMeta = hookReadClaimedBeadWithBdStore
	}
	if ops.ConfirmBlocked == nil {
		ops.ConfirmBlocked = hookConfirmBeadBlockedWithBdStore
	}
	if ops.EmitExecutionStepStarted == nil {
		ops.EmitExecutionStepStarted = hookEmitExecutionStepStarted
	}
	if ops.Release == nil {
		ops.Release = hookClaimReleaseWithBdStore
	}
	if ops.EmitClaimWindowExpired == nil {
		ops.EmitClaimWindowExpired = hookEmitClaimWindowExpired
	}
	if ops.EmitClaimReleased == nil {
		ops.EmitClaimReleased = hookEmitClaimReleased
	}
	if ops.ReclaimStale == nil {
		ops.ReclaimStale = hookClaimReclaimWithBdStore
	}
	if ops.RestampAdopted == nil {
		ops.RestampAdopted = hookClaimRestampWithBdStore
	}
	if ops.WorkflowStore == nil {
		ops.WorkflowStore = hookWorkflowStoreWithBdStore
	}
	if ops.EmitHookClaimReclaimedStale == nil {
		ops.EmitHookClaimReclaimedStale = hookEmitClaimReclaimedStale
	}
	if ops.RecordWorkStarted == nil {
		ops.RecordWorkStarted = hookRecordWorkStarted
	}
	if ops.ForgetWorkStarted == nil {
		ops.ForgetWorkStarted = hookForgetWorkStarted
	}
	if ops.ReadWorkStarted == nil {
		ops.ReadWorkStarted = hookSessionWorkStarted
	}
	if ops.ReadSessionTrigger == nil {
		ops.ReadSessionTrigger = hookSessionTriggerBead
	}
	if ops.StoreRef == nil {
		ops.StoreRef = hookClaimStoreRefForDir
	}
	if ops.EmitWorkStartedUnrecorded == nil {
		ops.EmitWorkStartedUnrecorded = emitWorkStartedUnrecorded
	}
	if ops.ReadWorkOutcomeVerdicts == nil {
		ops.ReadWorkOutcomeVerdicts = hookReadWorkOutcomeVerdictsWithBdStore
	}
	if ops.CallerDeadline == nil {
		ops.CallerDeadline = hookClaimCallerDeadline
	}
	if ops.workOutcomeVerdicts == nil {
		ops.workOutcomeVerdicts = &hookWorkOutcomeVerdicts{}
	}
	if ops.Now == nil {
		ops.Now = hookClaimClock
	}
	if ops.Sleep == nil {
		ops.Sleep = time.Sleep
	}
	// Stamped once per invocation and never refreshed: every federated leg the
	// claim loop tries shares the window the FIRST one opened, which is what
	// makes the fence bound the whole command rather than each attempt.
	if ops.InvokedAt.IsZero() {
		ops.InvokedAt = ops.Now()
	}
	if ops.ClaimWindow <= 0 {
		ops.ClaimWindow = resolveHookClaimWindow()
	}
}

// emitClaimFailed is ops.EmitClaimFailed for a caller that may drive a claim
// tier directly, without the production defaults applied.
func (ops *hookClaimOps) emitClaimFailed(beadID string, opts hookClaimOptions, err error) {
	if ops.EmitClaimFailed != nil {
		ops.EmitClaimFailed(beadID, opts, err)
	}
}

// claimWindowSpent reports whether this invocation's claim window has elapsed.
func (ops *hookClaimOps) claimWindowSpent() bool {
	return ops.invocationAge() > ops.claimWindowOrDefault()
}

// claimWindowSpentAfter reports whether the claim window will be spent, or
// closes exactly then, once a further wait of d has elapsed. A retry or backoff
// loop consults it BEFORE sleeping, so it stops at the window rather than
// discovering the window has passed only after sleeping through it. The boundary
// counts as spent: work started at the last instant of the window cannot finish
// inside it. Like claimWindowSpent, it never fires for a caller that opened no
// invocation window (zero InvokedAt).
func (ops *hookClaimOps) claimWindowSpentAfter(d time.Duration) bool {
	if ops.InvokedAt.IsZero() {
		return false
	}
	return ops.invocationAge()+d >= ops.claimWindowOrDefault()
}

// sleepOrWallClock is ops.Sleep with its production default applied inline, for
// the same reason nowOrWallClock exists.
func (ops *hookClaimOps) sleepOrWallClock(d time.Duration) {
	if ops.Sleep != nil {
		ops.Sleep(d)
		return
	}
	time.Sleep(d)
}

// invocationAge is how long this `gc hook --claim` invocation has been running.
//
// A zero InvokedAt means no invocation window was ever opened, which happens
// only for a caller driving a claim tier directly rather than through
// doHookClaim / claimHookWorkWithRunner (both of which stamp it in
// applyDefaults). Such a caller has no turn for the claim to outlive, so it
// reports age zero and the fence never fires — fail-open by construction, not
// by accident.
func (ops *hookClaimOps) invocationAge() time.Duration {
	if ops.InvokedAt.IsZero() {
		return 0
	}
	return ops.nowOrWallClock().Sub(ops.InvokedAt)
}

// nowOrWallClock is ops.Now with its production default applied inline, so a
// direct-seam caller that never ran applyDefaults cannot nil-panic the fence.
func (ops *hookClaimOps) nowOrWallClock() time.Time {
	if ops.Now != nil {
		return ops.Now()
	}
	return time.Now()
}

// claimWindowOrDefault is ops.ClaimWindow with its default applied inline, for
// the same reason nowOrWallClock exists.
func (ops *hookClaimOps) claimWindowOrDefault() time.Duration {
	if ops.ClaimWindow > 0 {
		return ops.ClaimWindow
	}
	return resolveHookClaimWindow()
}

// claimLandingWindowSpent reports whether a claim CAS landed too late to hand to
// the invoking turn: past the claim window PLUS the reserved claim budget. The
// window fences when a claim may START (claimWindowSpent); a claim started
// inside it owns a separate, full mutation budget (hookClaimMutationBudget), so
// only a CAS that overran that reserved budget is a straddle.
//
// landedAt is the instant the claim CAS returned, stamped by the tier that ran
// it, and the landing age is taken there rather than now. The question is
// whether the CAS landed after the invoking turn could have received it; the
// store reads a tier makes after the CAS (the post-CAS workflow stop gate, the
// adoption re-stamp) are not the claim landing, and on a slow store they would
// otherwise turn a claim that landed in time into a straddle unwind.
func (ops *hookClaimOps) claimLandingWindowSpent(landedAt time.Time) bool {
	return ops.claimLandingAge(landedAt) > ops.claimWindowOrDefault()+hookClaimMutationTimeout
}

// claimLandingAge is the invocation age at landedAt, the instant a claim CAS
// returned. Like invocationAge it is zero for a caller that opened no
// invocation window (zero InvokedAt), so the straddle fence fails open for a
// direct-seam caller. A zero landedAt falls back to now, the conservative
// reading for a minted claim whose tier did not record its landing.
func (ops *hookClaimOps) claimLandingAge(landedAt time.Time) time.Duration {
	if ops.InvokedAt.IsZero() {
		return 0
	}
	if landedAt.IsZero() {
		return ops.invocationAge()
	}
	return landedAt.Sub(ops.InvokedAt)
}

// hookClaimMutationBudget is a claim tier's shared mutation budget: the
// reserved hookClaimMutationTimeout, started when the tier first reaches a
// claim section rather than when the tier is entered, which bounds every
// claim-write child of the tier.
//
// The claim budget is deliberately SEPARATE from the read budget. It used to be
// min(mutation timeout, what remains of the claim window), which let a slow
// federated work query spend the claim's time: a read that returned a found
// bead a few milliseconds before the window closed passed the start fence and
// then ran the CAS on an already-expired context, so bd failed it with
// `claiming bead "<id>": timed out after 0s (caller deadline)` and the seat
// drained claims_errored with its routed work unclaimed. A claim that passes
// the start fence now always gets the full budget, and F-B still holds: the
// CAS runs in a bd child with its own 120s ceiling, so this bound is what keeps
// a claim from writing long past the fence, and the straddle unwind
// (claimLandingWindowSpent) releases one that lands after window + reserve.
//
// The work-outcome judgement (hookClaimWorkOutcomeVetoed) is a store read with
// its own bound, and it runs before a candidate's claim section. Had the budget
// started at the tier's entry, that read would spend the first claim's
// reserved budget, which is the read/claim mixing the separate budget rules
// out. Once started, the budget is shared by every later candidate of the
// tier, as before, and extended by the time the judgement took for those
// candidates (excuse): a candidate judged after an earlier one lost its claim race still
// gets the budget the loss left, however slow the store was to judge it. The
// excused time extends the budget no further than the claim's ceiling
// (claimCeiling): where the straddle fence would unwind a claim landing later,
// and the caller's deadline. The budget never ends before its own reserved
// span.
type hookClaimMutationBudget struct {
	started time.Time
	excused time.Duration
	cancels []context.CancelFunc
}

// context returns a mutation context for the candidate about to be claimed,
// starting the budget on the first call, and ending where the budget, with the
// time it has excused, does.
func (b *hookClaimMutationBudget) context(ops *hookClaimOps) context.Context {
	now := ops.nowOrWallClock()
	if b.started.IsZero() {
		b.started = now
	}
	end := b.started.Add(hookClaimMutationTimeout)
	if b.excused > 0 {
		extended := end.Add(b.excused)
		if ceiling, ok := ops.claimCeiling(); ok && extended.After(ceiling) {
			extended = ceiling
		}
		if extended.After(end) {
			end = extended
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), end.Sub(now))
	b.cancels = append(b.cancels, cancel)
	return ctx
}

// excuse takes d, time a veto read spent, off the budget once it has started.
// Nil-safe, and a no-op before the budget starts: until then nothing has been
// spent.
func (b *hookClaimMutationBudget) excuse(d time.Duration) {
	if b == nil || b.started.IsZero() || d <= 0 {
		return
	}
	b.excused += d
}

// extended reports whether the budget has excused any veto read's time.
func (b *hookClaimMutationBudget) extended() bool {
	return b != nil && b.excused > 0
}

// release cancels every context the budget handed out.
func (b *hookClaimMutationBudget) release() {
	for _, cancel := range b.cancels {
		cancel()
	}
}

// refuseExpiredHookClaimWindow reports the spent-window refusal and returns the
// terminal result for it: exit 1, no claim, and deliberately NO drain record.
//
// A spent window is not an idle store. Writing a no-work drain here would tell
// the caller the store was empty — the same laundering that makes a killed claim
// command indistinguishable from a clean drain, which is the confusion this whole
// fence exists to end. The read-error arm refuses for the same reason.
func refuseExpiredHookClaimWindow(candidateID string, ops hookClaimOps, stderr io.Writer) hookClaimResult {
	age := ops.invocationAge()
	parentAlive := os.Getppid() != 1
	// The typed event is the durable record and the stderr line is commentary on
	// it, so the event goes first — same rule as the unwind above, for the same
	// reason: this path can be reached with a closed stderr.
	ops.EmitClaimWindowExpired(hookClaimWindowExpiry{
		BeadID:        candidateID,
		InvocationAge: age,
		ParentAlive:   parentAlive,
	})
	_, _ = fmt.Fprintf(stderr,
		"gc hook --claim: refusing to claim %s: the %s claim window is spent (invocation age %s, parent alive %t); the turn that invoked this claim is gone\n",
		candidateID, ops.claimWindowOrDefault(), age.Round(time.Millisecond), parentAlive)
	return hookClaimResult{terminal: true, code: 1}
}

// refuseSpentHookClaimBudget ends a claim tier whose budget, extended by the
// time the veto's reads took, reached the claim's ceiling before candidateID,
// which the veto let through, could be claimed. Exit 1 and no drain, as the
// spent window refuses (refuseExpiredHookClaimWindow): the store served work
// this invocation ran out of time to claim, so it is not idle.
func refuseSpentHookClaimBudget(candidateID string, stderr io.Writer) hookClaimResult {
	fmt.Fprintf(stderr, "gc hook --claim: refusing to claim %s: the claim budget is spent at the claim window's end or the caller's deadline; it is left for the next claim\n", candidateID) //nolint:errcheck
	return hookClaimResult{terminal: true, code: 1}
}

// claimFirstReadyHookAssignment atomically promotes the first open candidate
// already assigned to this session. Continuation preassignment deliberately
// leaves later group members open, so a resumed session must still run the
// store's idempotent claim mutation before it reports the bead as workable.
//
// A candidate whose claim errors because THIS store cannot resolve the id is
// skipped rather than fatal (see hookClaimBeadIsElsewhere), so the federated
// caller can try the store that actually holds it; the returned result's
// claimsErrored flag carries the skip to the shared drain. A routed candidate
// that resolves to a wisp row (hookClaimBeadIsAWisp) and a binding that refuses
// the claim CAS outright (hookClaimBindingRefusedTheClaim) are skipped for the
// same reason: both are refused before any write, so nothing is outstanding.
// Every other claim error still fails closed: ownership is unresolved on a
// bead this session already owns, and claiming unrelated fresh work would
// strand it.
func claimFirstReadyHookAssignment(candidates []beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, stdout, stderr io.Writer) hookClaimResult {
	var budget hookClaimMutationBudget
	defer budget.release()
	claimsErrored := false
	lostRace := false
	var vetoUnread error
	now := ops.nowOrWallClock()
	for _, candidate := range candidates {
		if !hookRootContains(opts.RootBeadID, candidate) || strings.TrimSpace(candidate.ID) == "" ||
			hookClaimCandidateIsMessage(candidate) ||
			!strings.EqualFold(strings.TrimSpace(candidate.Status), "open") ||
			!hookClaimHasIdentity(candidate.Assignee, opts.IdentityCandidates) ||
			hookCandidateBudgetDeferred(candidate, now) ||
			hookClaimExcludesSession(candidate, opts) {
			continue
		}
		// An assigned row bd ready served is promoted only if the
		// gc.work_outcome=blocked veto does not withhold it. One that cannot be
		// judged is not promoted either; the error decides the drain.
		if skip, err := hookClaimWorkOutcomeVetoed(candidate, candidates, opts, ops, dir, &budget, stderr); skip {
			if vetoUnread == nil {
				vetoUnread = err
			}
			continue
		}
		// F-B. Promoting a ready assignment is a status CAS — a mutation — so it
		// is fenced like a fresh claim. Adoption of an ALREADY in_progress bead
		// runs earlier, in hookClaimExistingAssignment, and is deliberately
		// exempt: it mints no new obligation.
		if ops.claimWindowSpent() {
			return refuseExpiredHookClaimWindow(candidate.ID, ops, stderr)
		}
		ctx := budget.context(&ops)
		if ctx.Err() != nil {
			fmt.Fprintf(stderr, "gc hook --claim: ready assignment %s claim deadline exhausted: %v\n", candidate.ID, ctx.Err()) //nolint:errcheck
			return hookClaimResult{terminal: true, code: 1}
		}
		// Use the bead's current own-identity assignee as the claim actor.
		// BEADS_ACTOR may be represented by the runtime name, session bead id,
		// or alias; bd's idempotent --claim path requires the actor to match the
		// existing assignee exactly.
		claimActor := strings.TrimSpace(candidate.Assignee)
		stopped, err := hookClaimWorkflowStop(ctx, candidate, claimActor, opts, ops, dir, stderr)
		if err != nil {
			return hookClaimResult{terminal: true, code: reportClaimWorkQueryFailure(err, stderr)}
		}
		if stopped {
			continue
		}
		if withheld, readFailed := hookClaimWithheldByClosedBlocker(ctx, candidate, claimActor, opts, ops, dir, stderr); withheld {
			claimsErrored = claimsErrored || readFailed
			continue
		}
		claimed, ok, err := ops.Claim(ctx, dir, opts.Env, candidate.ID, claimActor)
		// The straddle fence asks when the CAS landed; stamp it before the
		// re-stamp and the workflow re-check below spend any more store time.
		landedAt := ops.nowOrWallClock()
		if err != nil {
			if !ok && (hookClaimBeadIsElsewhere(err) || hookClaimBindingRefusedTheClaim(err) || hookClaimBeadIsAWisp(err)) {
				// The read federated and the write did not: the assigned tier
				// reads city-wide, so a graph step in a relocated class store
				// arrives here while the claim runs against this store's bd
				// context, which cannot resolve it. That is not an unresolved
				// mutation on a bead we own here — this store holds no such bead —
				// so skip it and let the federated caller try the store that does.
				//
				// A binding that refuses the claim CAS outright carries the same
				// proof and is skipped for the same reason: the escalation only
				// ran because the work store was proved not to hold the bead
				// (claim_class_route.go legProvedAbsent), and the refusal
				// lands before any write (hookClaimBindingRefusedTheClaim). One
				// bead no store can claim must not stop this session claiming
				// the work that other stores can.
				//
				// A routed id that resolves to a wisp the binding could not claim
				// through its update operation either carries the same proof for
				// the same reason (hookClaimBeadIsAWisp): the refusal lands before
				// any write, so nothing is outstanding, and retrying against the
				// same binding cannot change the answer.
				fmt.Fprintf(stderr, "gc hook --claim: skipping ready assignment %s: %v\n", candidate.ID, err) //nolint:errcheck
				claimsErrored = true
				continue
			}
			if ok {
				fmt.Fprintf(stderr, "gc hook --claim: claimed %s but loading canonical bead failed: %v\n", candidate.ID, err) //nolint:errcheck
			} else {
				fmt.Fprintf(stderr, "gc hook --claim: promoting ready assignment %s: %v\n", candidate.ID, err) //nolint:errcheck
			}
			// This session already owns the bead. Do not skip it and claim
			// unrelated fresh work after an operational mutation failure.
			return hookClaimResult{terminal: true, code: 1}
		}
		// Deliberately unlike the err != nil branch above: a rejected claim is a
		// lost race, not an operational failure. Another claimant genuinely owns
		// the bead, so ownership is resolved and this session is free to fall
		// through to other routed work. A mutation failure leaves ownership
		// unresolved, so that branch fails closed instead.
		if !ok {
			reportHookClaimRejected(candidate, claimed, opts, ops)
			lostRace = true
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(claimed.Status), "in_progress") ||
			strings.TrimSpace(claimed.Assignee) != claimActor {
			_, _ = fmt.Fprintf(
				stderr,
				"gc hook --claim: ready assignment %s claim readback remained status=%q assignee=%q; want in_progress owned by this session\n",
				candidate.ID,
				claimed.Status,
				claimed.Assignee,
			)
			return hookClaimResult{terminal: true, code: 1}
		}
		if hookClaimExcludesSession(claimed, opts) {
			if !releaseExcludedHookClaim(claimed, opts, ops, dir, stderr) {
				return hookClaimResult{terminal: true, code: 1}
			}
			continue
		}
		// The claim ran as the bead's stored spelling (bd's idempotent --claim
		// requires it), so a ready bead assigned to a legacy spelling of this
		// session — e.g. an open bead pinned to the pool session_name before
		// #6324 — is now in_progress under that spelling, and bd would reject
		// this worker's close/update actored as BEADS_ACTOR (ga-uk5jj). Move it
		// to the claim identity exactly as adoption does. A lost CAS means the
		// bead changed hands after our claim: move on to the next candidate. A
		// failed one still hands the bead out (this invocation just minted the
		// claim, and refusing would strand it) with the manual recovery on stderr.
		restamped, keep := restampHookAdoption(claimed, claimed.Assignee, hookClaimMinted, opts, ops, dir, stderr)
		if !keep {
			lostRace = true
			continue
		}
		claimed = restamped
		claimed = mergeHookClaimCandidateMetadata(candidate, claimed)
		// The race window: the workflow can stop between the pre-claim check
		// and the CAS landing. Re-check the claim just won rather than hand the
		// worker a step under a root that settled in between.
		stopped, err = hookClaimWorkflowStop(ctx, claimed, claimed.Assignee, opts, ops, dir, stderr)
		if err != nil {
			return hookClaimResult{terminal: true, code: unwindPostClaimAncestryFailure(claimed, err, opts, ops, dir, stderr)}
		}
		if stopped {
			continue
		}
		result := hookClaimJSONResult{
			SchemaVersion: "1",
			OK:            true,
			Command:       hookClaimCommandName,
			Action:        "work",
			Reason:        "ready_assignment",
			BeadID:        claimed.ID,
			Assignee:      claimed.Assignee,
			Route:         hookClaimRoute(claimed),
		}
		if result.BeadID == "" {
			result.BeadID = candidate.ID
		}
		if result.Assignee == "" {
			result.Assignee = claimActor
		}
		return hookClaimResult{terminal: true, code: writeHookClaimWorkResultForBead(result, claimed, opts, ops, dir, hookClaimMinted, landedAt, stdout, stderr)}
	}
	return hookClaimResult{claimsErrored: claimsErrored, vetoUnread: vetoUnread, lostRace: lostRace}
}

// hookClaimBeadIsElsewhere reports whether a failed claim proves the bead is not
// in the store this claim ran against, rather than that the write itself failed.
//
// It exists because the assigned-ready work-query tier reads city-wide on a
// split city (`gc ready --assignee`) while the claim still runs against the
// agent's work-directory bd context, so a graph step in a relocated class store
// is visible-but-unclaimable until the claim is class-routed (ga-601v2).
// beads.ErrNotFound is the ONLY error that carries that proof: BdStore.Claim
// wraps it when bd reports no such issue, and settleFailedHookClaim wraps it
// when the read-back of a failed claim finds no such bead. Every other failure
// — a write timeout, store contention, a controller-socket flap — leaves
// ownership unresolved, and is settled from the bead's row or fails closed.
func hookClaimBeadIsElsewhere(err error) bool {
	return errors.Is(err, beads.ErrNotFound)
}

// claimFirstEligibleHookCandidate claims the first unassigned, route-matched
// candidate and returns a terminal result carrying the exit code of the
// work-result write. A claim lost to a different live claimant is surfaced as a
// bead.claim_rejected event before moving on. A candidate whose claim mutation
// errors is logged and skipped so one unclaimable id cannot wedge the hook,
// unless its row shows the claim landed after all (it is claimed) or cannot be
// read back (the hook stops: errHookClaimUnresolved). When
// no candidate can be claimed — none match this session, every claimable one was
// lost to another claimant, or every claimable one errored — it returns a
// non-terminal result (no output written) so a federated caller can try a later
// store before the shared no-work drain; the result's claimsErrored flag records
// whether any skip was an error so that drain stays distinguishable from idle.
func claimFirstEligibleHookCandidate(candidates []beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, stdout, stderr io.Writer) hookClaimResult {
	var budget hookClaimMutationBudget
	defer budget.release()
	claimsErrored := false
	lostRace := false
	var vetoUnread error
	now := ops.nowOrWallClock()
	seatManaged := sync.OnceValue(func() bool {
		return hookSeatManaged(hookClaimLabel, opts.PoolSeat.WorkDir, ops.SeatInManagedWorktree, stderr)
	})
	// The claimable candidates left to a session in another directory, named
	// on stderr only if the invocation then claims nothing.
	var leftToAnotherSession []beads.Bead
	for _, candidate := range candidates {
		if !hookRootContains(opts.RootBeadID, candidate) {
			continue
		}
		if hookClaimSeatLeaves(candidate, opts.PoolSeat, seatManaged) {
			// Work placed for another directory belongs to the seat the
			// controller starts there; this seat would run it in the wrong
			// checkout. Checked first so the opt-in stale reclaim below never
			// frees a bead this seat would then have to skip.
			if hookCandidateClaimable(candidate, opts.RouteTargets, now) {
				leftToAnotherSession = append(leftToAnotherSession, candidate)
			}
			continue
		}
		reclaimedFrom := ""
		// gc.exclude_claimants is checked before the reclaim lane too: an
		// excluded session must not even revert a stale lease it cannot take.
		if hookClaimExcludesSession(candidate, opts) {
			continue
		}
		claimable := hookCandidateClaimable(candidate, opts.RouteTargets, now)
		// ga-7rj87d FR1/FR2: a route-matched candidate whose ONLY claim
		// blocker is an existing (possibly stale) assignee gets a scoped,
		// opt-in reclaim attempt before being skipped. Off by default
		// (NFR4/NFR5): the flag check short-circuits before
		// hookCandidateReclaimEligible or ops.ReclaimStale ever run, so the
		// flag-off path is byte-for-byte unchanged.
		if !claimable && (!opts.AutoReclaimStaleClaims || !hookCandidateReclaimEligible(candidate, opts.RouteTargets, now)) {
			continue
		}
		// A row bd ready served is claimed only if the gc.work_outcome=blocked
		// veto does not withhold it, and judged before the reclaim lane for the
		// reason the seat check above is: a stale lease is never reverted on a
		// bead this seat would then skip. One that cannot be judged is skipped
		// too; the error decides the drain.
		if skip, err := hookClaimWorkOutcomeVetoed(candidate, candidates, opts, ops, dir, &budget, stderr); skip {
			if vetoUnread == nil {
				vetoUnread = err
			}
			continue
		}
		ctx := budget.context(&ops)
		if !claimable {
			if ops.claimWindowSpent() {
				return refuseExpiredHookClaimWindow(candidate.ID, ops, stderr)
			}
			if ctx.Err() != nil {
				if budget.extended() {
					return refuseSpentHookClaimBudget(candidate.ID, stderr)
				}
				break
			}
			reclaimed, previousOwner, err := ops.ReclaimStale(ctx, dir, opts.Env, candidate.ID)
			if err != nil || !reclaimed {
				// Best-effort optimization, not a claim path of its own: any
				// non-reclaim outcome leaves the candidate untouched (FR4) and
				// the hook moves on to the next candidate.
				continue
			}
			reclaimedFrom = previousOwner
		}
		// F-B. The fresh-claim CAS is the mutation that mints a new obligation,
		// so it is the one the turn-binding window most directly guards.
		if ops.claimWindowSpent() {
			return refuseExpiredHookClaimWindow(candidate.ID, ops, stderr)
		}
		if ctx.Err() != nil {
			// A budget the veto's reads extended is spent only at the claim's
			// ceiling: the window's straddle fence or the caller's deadline.
			// The candidate was judged claimable and is still unclaimed, so
			// this is no idle store; refuse as the spent window does.
			if budget.extended() {
				return refuseSpentHookClaimBudget(candidate.ID, stderr)
			}
			// The shared claim budget is spent (an earlier slow-failing claim
			// consumed it). Stop rather than attempting the remaining candidates
			// with an already-expired context, which would only manufacture
			// deadline-exceeded skips on ids never really tried; they are reclaimed
			// next tick (NDI).
			break
		}
		// Neither the work query nor bd ready knows a workflow stopped: a step's
		// only link to its root is a non-blocking tracks edge, so a step under a
		// failed or canceled root stays ready. This gate is what keeps it from
		// minting a new obligation.
		stopped, err := hookClaimWorkflowStop(ctx, candidate, opts.Assignee, opts, ops, dir, stderr)
		if err != nil {
			return hookClaimResult{terminal: true, code: reportClaimWorkQueryFailure(err, stderr)}
		}
		if stopped {
			continue
		}
		// Nor does bd ready know gc's readiness rule for a closed blocker: a
		// scope body closed without its verdict satisfies the edge for bd but
		// not for gc. This gate keeps such a dependent unclaimed until it does.
		if withheld, readFailed := hookClaimWithheldByClosedBlocker(ctx, candidate, opts.Assignee, opts, ops, dir, stderr); withheld {
			claimsErrored = claimsErrored || readFailed
			continue
		}
		claimed, ok, err := ops.Claim(ctx, dir, opts.Env, candidate.ID, opts.Assignee)
		// The straddle fence asks when the CAS landed; stamp it before the
		// workflow re-check below spends any more store time.
		landedAt := ops.nowOrWallClock()
		if err != nil {
			if ok {
				// The atomic mutation committed, but its canonical readback failed.
				// Stop immediately: trying another candidate or draining would strand
				// the assignment while falsely reporting idle work.
				fmt.Fprintf(stderr, "gc hook --claim: claimed %s but loading canonical bead failed: %v\n", candidate.ID, err) //nolint:errcheck
				return hookClaimResult{terminal: true, code: 1}
			}
			if errors.Is(err, errHookClaimUnresolved) {
				// The write failed and the bead could not be read back, so the
				// claim may have landed. Stop for the same reason as above:
				// claiming another candidate, or draining, would strand this
				// one if it did. The next tick adopts it if it is ours.
				fmt.Fprintf(stderr, "gc hook --claim: %v; stopping without claiming other work\n", err) //nolint:errcheck
				ops.emitClaimFailed(candidate.ID, opts, err)
				return hookClaimResult{terminal: true, code: 1}
			}
			// A single unclaimable candidate (a routed id whose bead was deleted,
			// one that no longer resolves in the store this context can reach, or a
			// transient write failure) must not wedge the whole hook. Record it and
			// try the next candidate. If none claim, claimsErrored makes the shared
			// drain report claims_errored instead of a healthy no_work so the write
			// failure stays visible; the work is reclaimed next tick (NDI) either way.
			fmt.Fprintf(stderr, "gc hook --claim: skipping %s: %v\n", candidate.ID, err) //nolint:errcheck
			// The claim-loop guard's input. Only this tier reports: its rows
			// are the routed demand a seat was spawned for, the one count the
			// guard can withhold a bead from (claim_loop_guard.go).
			ops.emitClaimFailed(candidate.ID, opts, err)
			claimsErrored = true
			continue
		}
		if !ok {
			reportHookClaimRejected(candidate, claimed, opts, ops)
			lostRace = true
			continue
		}
		// Ownership readback, the same invariant the ready tier asserts one
		// function up. The guarantee already exists inside every production op
		// (hookClaimThroughStore screens both the mutation projection and the
		// canonical re-read), so this costs a healthy claim nothing — but it is
		// the tier that MINTS the receipt, and a receipt is a promise that the
		// session reading it owns the bead. Leaving the only check in the op
		// meant a new op, or a regression in the shared one, would ship a
		// receipt naming another seat's work. Ownership disputes are this
		// program's recurring bug class; fail closed rather than drain, so a
		// store that disagrees about ownership is never laundered into no_work.
		//
		// Status is deliberately NOT asserted here. The fresh-claim CAS's status
		// transition is the store op's contract, and the hazard the specimen
		// exhibited was ownership: a seat executing a step recorded under a
		// different seat.
		if !hookClaimHasIdentity(claimed.Assignee, opts.IdentityCandidates) {
			_, _ = fmt.Fprintf(
				stderr,
				"gc hook --claim: %s claim readback returned assignee=%q; want this session (%s)\n",
				candidate.ID,
				claimed.Assignee,
				opts.Assignee,
			)
			return hookClaimResult{terminal: true, code: 1}
		}
		// The candidate row is the work query's projection; the claimed bead is
		// the canonical readback (hookClaimThroughStore), so an exclusion added
		// after the query ran, or one a custom work_query did not project, is
		// decided here before the receipt is minted.
		if hookClaimExcludesSession(claimed, opts) {
			if !releaseExcludedHookClaim(claimed, opts, ops, dir, stderr) {
				return hookClaimResult{terminal: true, code: 1}
			}
			continue
		}
		claimed = mergeHookClaimCandidateMetadata(candidate, claimed)
		// Re-check across the CAS, as the ready tier does.
		stopped, err = hookClaimWorkflowStop(ctx, claimed, claimed.Assignee, opts, ops, dir, stderr)
		if err != nil {
			return hookClaimResult{terminal: true, code: unwindPostClaimAncestryFailure(claimed, err, opts, ops, dir, stderr)}
		}
		if stopped {
			continue
		}
		result := hookClaimJSONResult{
			SchemaVersion: "1",
			OK:            true,
			Command:       hookClaimCommandName,
			Action:        "work",
			Reason:        "claimed",
			BeadID:        claimed.ID,
			Assignee:      claimed.Assignee,
			Route:         hookClaimRoute(claimed),
		}
		if result.BeadID == "" {
			result.BeadID = candidate.ID
		}
		if result.Assignee == "" {
			result.Assignee = opts.Assignee
		}
		if reclaimedFrom != "" {
			// ga-7rj87d FR5: only fires once the retried Claim above actually
			// succeeded -- a reclaim followed by a lost claim race reports nothing,
			// since the bead was never ours to begin with.
			ops.EmitHookClaimReclaimedStale(result.BeadID, reclaimedFrom, result.Assignee)
		}
		return hookClaimResult{terminal: true, code: writeHookClaimWorkResultForBead(result, claimed, opts, ops, dir, hookClaimMinted, landedAt, stdout, stderr)}
	}

	return hookClaimResult{claimsErrored: claimsErrored, left: leftToAnotherSession, vetoUnread: vetoUnread, lostRace: lostRace}
}

// mergeHookClaimCandidateMetadata retains work-query metadata when bd update
// --claim returns only a partial projection, while preferring canonical values
// returned by the mutation.
func mergeHookClaimCandidateMetadata(candidate, claimed beads.Bead) beads.Bead {
	if len(candidate.Metadata) == 0 {
		return claimed
	}
	metadata := maps.Clone(candidate.Metadata)
	maps.Copy(metadata, claimed.Metadata)
	claimed.Metadata = metadata
	return claimed
}

// hookCandidateClaimable reports whether a work-query candidate is eligible for a
// fresh claim: it has an id, is currently unassigned, matches one of this
// session's route targets, and is not still within a build-budget deferral
// window (see hookCandidateBudgetDeferred).
func hookCandidateClaimable(candidate beads.Bead, routeTargets []string, now time.Time) bool {
	return strings.TrimSpace(candidate.ID) != "" &&
		strings.TrimSpace(candidate.Assignee) == "" &&
		hookClaimMatchesRoute(candidate, routeTargets) &&
		!hookCandidateBudgetDeferred(candidate, now)
}

// hookCandidateBudgetDeferred reports whether a candidate is still within a
// build-budget deferral window stamped by the sling boundary (host/bin/gc, in
// the outer city repo) via gc.budget_deferred_until, an RFC3339 timestamp
// cleared by deacon-dispatch.sh on successful dispatch. Callers inject now
// (ops.nowOrWallClock) so behavior stays deterministic under test. Mirrors
// isFutureDeferredHookCandidate's fail-open shape: an absent or malformed
// timestamp is never treated as deferred, so a bad stamp cannot wedge a
// candidate forever.
func hookCandidateBudgetDeferred(candidate beads.Bead, now time.Time) bool {
	raw := strings.TrimSpace(candidate.Metadata[beadmeta.BudgetDeferredUntilMetadataKey])
	if raw == "" {
		return false
	}
	deferAt, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return false
	}
	return deferAt.After(now)
}

// hookCandidateReclaimEligible reports whether a route-matched candidate's ONLY
// claim-eligibility failure is a non-empty (possibly stale) assignee -- the exact
// shape ga-7rj87d FR1 scopes a stale-lease reclaim attempt to. A candidate still
// inside its gc.budget_deferred_until window is never reclaim-eligible: the
// budget gate must hold across both the fresh-claim and reclaim paths, or a
// stale assignee lets a deferred candidate bypass the daily build budget.
func hookCandidateReclaimEligible(candidate beads.Bead, routeTargets []string, now time.Time) bool {
	return strings.TrimSpace(candidate.ID) != "" &&
		strings.TrimSpace(candidate.Assignee) != "" &&
		hookClaimMatchesRoute(candidate, routeTargets) &&
		!hookCandidateBudgetDeferred(candidate, now)
}

// hookClaimWorkflowLinked reports whether a candidate has workflow ancestry for
// the stop gate to read: a root other than itself, or a drain-control link (a
// drain item root handed out whole). Plain work and standalone roots skip the
// gate without a store read.
func hookClaimWorkflowLinked(candidate beads.Bead) bool {
	rootID := strings.TrimSpace(candidate.Metadata[beadmeta.RootBeadIDMetadataKey])
	return (rootID != "" && rootID != candidate.ID) ||
		strings.TrimSpace(candidate.Metadata[beadmeta.DrainControlIDMetadataKey]) != ""
}

// hookClaimWorkflowStop is the claim-time stop gate. It reports whether
// candidate belongs to a workflow that already stopped — some root on its
// ancestor chain, nested drain levels included, has settled or been canceled
// (molecule.WorkflowStopReason, which exempts the teardown tail) — and so must
// not be handed to a worker.
//
// A stopped candidate is also closed, as gc.outcome=canceled under a
// cancellation and skipped otherwise, the same residue outcomes the
// dispatcher's control gate and the finalizer's sweep stamp. Closing it here
// rather than merely skipping it is what makes the stop durable: an open step
// under a dead root is otherwise offered to every poll of every worker until
// one of them takes it. actor is the identity the close writes as — the
// assignee the bead carries, so bd's assignee fence admits it.
//
// Scoped continuation propagates ancestry and close failures. Unscoped v1
// retains its historical fail-open read behavior; a failed close withholds the
// bead for the next invocation to retry.
func hookClaimWorkflowStop(ctx context.Context, candidate beads.Bead, actor string, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) (bool, error) {
	if !hookClaimWorkflowLinked(candidate) || ops.WorkflowStore == nil {
		return false, nil
	}
	store := ops.WorkflowStore(ctx, dir, opts.Env, candidate.ID, actor)
	stopReason := molecule.WorkflowStopReason
	if opts.RootBeadID != "" {
		stopReason = molecule.WorkflowStopReasonStrict
	}
	// store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
	stop, err := stopReason(beads.GraphMolecule(beads.GraphStore{Store: store}), candidate)
	if err != nil {
		if opts.RootBeadID != "" {
			return false, fmt.Errorf("checking workflow ancestry for %s: %w", candidate.ID, err)
		}
		fmt.Fprintf(stderr, "gc hook --claim: workflow stop check unavailable for %s: %v; proceeding\n", candidate.ID, err) //nolint:errcheck
		return false, nil
	}
	if !stop.Stopped() {
		return false, nil
	}
	reason := fmt.Sprintf("workflow root %s settled before this step started", stop.RootID)
	if stop.Canceled {
		reason = fmt.Sprintf("workflow root %s was canceled before this step started", stop.RootID)
	}
	if _, err := store.CloseAll([]string{candidate.ID}, map[string]string{
		beadmeta.OutcomeMetadataKey: stop.Outcome(),
		"close_reason":              reason,
	}); err != nil {
		if opts.RootBeadID != "" {
			return true, fmt.Errorf("closing stopped workflow step %s: %w", candidate.ID, err)
		}
		fmt.Fprintf(stderr, "gc hook --claim: not serving %s: %s; closing it failed: %v\n", candidate.ID, reason, err) //nolint:errcheck
		return true, nil
	}
	fmt.Fprintf(stderr, "gc hook --claim: closed %s as %s: %s\n", candidate.ID, stop.Outcome(), reason) //nolint:errcheck
	return true, nil
}

// hookClaimWithheldByClosedBlocker is the claim-time readiness gate. It reports
// whether a closed blocker of candidate still withholds it under gc's readiness
// rule (beads.DependencySatisfied over beads.ReadinessWorkOutcome), a rule a
// work query that reads `bd ready` cannot apply: bd counts every closed blocker
// as satisfied. gc does not count a scope body closed out of band without its
// gc.outcome verdict, whose scope is still running (#6223), nor a closed step
// that recorded gc.work_outcome=blocked. Claiming such a candidate would run a
// dependent ahead of the work it waits on: the teardown that removes the
// worktree its scope's members are still using.
//
// Like BdStore.Ready's own veto (filterReadyByWorkOutcome), it narrows the
// reader's answer rather than recomputing it: only a blocker that IS closed is
// judged, because the reader already offered the row past every blocker it
// counts open. The edges are the ready-blocking dependencies the work query's
// row carries inline (bd projects them onto every ready row), so a row without
// them costs no read. The blockers are read through the candidate's store
// (ops.WorkflowStore).
//
// A blocker that store reports absent (beads.ErrNotFound, which a store raises
// only for a confirmed absence) withholds nothing and is skipped silently: it
// lives in another store, whose reader applied the veto before offering the
// row (a split city's federated `gc ready`), or it was deleted since. Any other
// read error leaves the blocker unjudged, and an unjudged blocker may be a
// scope body still awaiting its verdict, so it withholds the candidate, the way
// filterReadyByWorkOutcome fails on a blocker it cannot fetch. The error is
// named on stderr and readFailed is set, so the caller's drain reports
// claims_errored rather than idle. A withheld candidate is skipped and left
// open, never closed: it becomes claimable once its blocker settles, or once a
// later poll can read it.
func hookClaimWithheldByClosedBlocker(ctx context.Context, candidate beads.Bead, actor string, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) (withheld, readFailed bool) {
	var blockerIDs []string
	for _, dep := range candidate.Dependencies {
		id := strings.TrimSpace(dep.DependsOnID)
		if !beads.IsReadyBlockingDependencyType(dep.Type) || id == "" || id == candidate.ID || slices.Contains(blockerIDs, id) {
			continue
		}
		blockerIDs = append(blockerIDs, id)
	}
	if len(blockerIDs) == 0 || ops.WorkflowStore == nil {
		return false, false
	}
	store := ops.WorkflowStore(ctx, dir, opts.Env, candidate.ID, actor)
	for _, id := range blockerIDs {
		blocker, err := store.Get(id)
		if errors.Is(err, beads.ErrNotFound) {
			continue
		}
		if err != nil {
			fmt.Fprintf(stderr, "gc hook --claim: not claiming %s yet: reading its blocker %s failed: %v\n", candidate.ID, id, err) //nolint:errcheck
			return true, true
		}
		if blocker.Status != "closed" || beads.DependencySatisfied(blocker.Status, beads.ReadinessWorkOutcome(blocker.Metadata)) {
			continue
		}
		why := "closed with " + beadmeta.WorkOutcomeMetadataKey + "=" + beadmeta.WorkOutcomeBlocked
		if beadmeta.ScopeBodyAwaitingVerdict(blocker.Metadata) {
			why = "a scope body closed without a " + beadmeta.OutcomeMetadataKey + " verdict"
		}
		fmt.Fprintf(stderr, "gc hook --claim: not claiming %s yet: its blocker %s is %s\n", candidate.ID, id, why) //nolint:errcheck
		return true, false
	}
	return false, false
}

// hookClaimStoppedAdoption runs the stop gate over a bead offered for
// adoption, writing as the canonical holder when the readback named one.
func hookClaimStoppedAdoption(bead beads.Bead, canonicalAssignee string, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) (bool, error) {
	actor := strings.TrimSpace(canonicalAssignee)
	if actor == "" {
		actor = strings.TrimSpace(bead.Assignee)
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
	defer cancel()
	return hookClaimWorkflowStop(ctx, bead, actor, opts, ops, dir, stderr)
}

// reportHookClaimRejected publishes a bead.claim_rejected event (ADR-0009) when a
// claim was lost to a *different* live claimant. An empty or own-identity assignee
// means the winner is unknown or is us, so there is no rejection to report.
func reportHookClaimRejected(candidate, claimed beads.Bead, opts hookClaimOptions, ops hookClaimOps) {
	existing := strings.TrimSpace(claimed.Assignee)
	if existing == "" || hookClaimHasIdentity(claimed.Assignee, opts.IdentityCandidates) {
		return
	}
	ops.EmitClaimRejected(candidate.ID, existing, opts.Assignee)
}

// hookAdoptionVerdict is what a canonical ownership readback said about a bead
// the work query offered up for adoption.
type hookAdoptionVerdict int

const (
	// hookAdoptionOwned: the canonical store agrees this session holds it.
	hookAdoptionOwned hookAdoptionVerdict = iota
	// hookAdoptionUnverified: the readback could not be MADE. Not evidence of
	// foreign ownership, so the bead is still served.
	hookAdoptionUnverified
	// hookAdoptionRefused: the canonical store names a different owner. The
	// receipt is withheld.
	hookAdoptionRefused
	// hookClaimMinted: not an adoption at all — a claim tier just won this
	// claim and read it back canonically. It tells restampHookAdoption that a
	// failed re-stamp must still hand the bead out (with the recovery
	// warning): refusing would strand a claim this invocation minted. It tells
	// writeHookClaimWorkResultForBead the claim was won, not adopted.
	hookClaimMinted
)

// certifyHookAdoption checks a bead the work query says this session already
// holds against the canonical store before an existing_assignment receipt
// promises it.
//
// The two failure arms are deliberately different, and the difference is the
// whole design. A MISMATCH is positive evidence that someone else owns the bead
// — the stale-cache shape that re-serves a re-slung step to the seat that lost
// it — and it is refused. An unreadable readback is evidence of nothing; the
// stamp path already treats that case as "proceed, but emit no durable
// lifecycle record", and failing closed here would idle every seat behind one
// store hiccup, the same trade the F-D probe makes for the same reason.
//
// On hookAdoptionOwned it also returns the canonical assignee spelling, which
// may differ from the work query's (cached) row.
func certifyHookAdoption(bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) (hookAdoptionVerdict, string) {
	beadID := strings.TrimSpace(bead.ID)
	if beadID == "" || ops.ReadWorkMeta == nil {
		return hookAdoptionUnverified, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
	defer cancel()
	canonical, err := ops.ReadWorkMeta(ctx, dir, opts.Env, beadID, opts.Assignee)
	if err != nil {
		if opts.RootBeadID != "" {
			return hookAdoptionRefused, ""
		}
		fmt.Fprintf(stderr, "gc hook --claim: adopting %s without a canonical ownership readback: %v\n", beadID, err) //nolint:errcheck
		return hookAdoptionUnverified, ""
	}
	if !hookClaimHasIdentity(canonical.Assignee, opts.IdentityCandidates) {
		_, _ = fmt.Fprintf(stderr,
			"gc hook --claim: refusing to re-serve %s: the canonical store records assignee=%q, not this session (%s)\n",
			beadID, strings.TrimSpace(canonical.Assignee), opts.Assignee)
		return hookAdoptionRefused, ""
	}
	if hookClaimExcludesSession(canonical, opts) {
		_, _ = fmt.Fprintf(stderr,
			"gc hook --claim: refusing to re-serve %s: its canonical %s excludes this session (%s)\n",
			beadID, beadmeta.ExcludeClaimantsMetadataKey, opts.Assignee)
		return hookAdoptionRefused, ""
	}
	return hookAdoptionOwned, strings.TrimSpace(canonical.Assignee)
}

// restampHookAdoption rewrites an adopted bead's assignee from a legacy
// spelling of this session to the claim identity before the worker is handed
// the bead, and reports whether the bead may be adopted.
//
// Adoption matches any spelling in the session's identity set, but bd checks
// the worker's later close/update against BEADS_ACTOR byte for byte. A bead
// held under an older spelling (a v1.4.2 hook claim under the pool
// session_name, a raw `bd update --claim`, an API assign) is adopted and then
// every mutation of it is rejected with "assignee mismatch": the #5716 loop,
// reached on upgrade by a same-bead respawn. So the stored spelling is moved to
// Assignee first, with a compare-and-set naming the spelling we saw.
//
// It only rewrites when RuntimeActor == Assignee, i.e. when the rewrite makes
// the stored assignee equal the actor bd will check. Otherwise (no actor in the
// environment) the bead is adopted untouched, exactly as before.
//
// A lost CAS means the bead changed hands between the readback and the write,
// so it is not adopted.
//
// A restamp that FAILED is decided by where the bead lives, not by the error
// value, because the same beads.ErrConditionalTransferUnsupported reaches here
// from two places with opposite correct answers:
//
//   - errRestampGraphResident, from the class route for a bead resident in the
//     relocated graph store. Nothing downstream fences that bead's close on the
//     stored assignee, so the legacy spelling costs the worker nothing and there
//     is no recovery to prescribe: adopt as-is.
//   - anything else, which is the work store, whose door bd fences byte for
//     byte. A failure there — a transient bd error, or a bd too old for
//     --if-assignee — is if anything STRONGER evidence that the stored spelling
//     is still wrong, so handing the bead over would hand over the #5716 loop:
//     refuse adoption and print the manual recovery.
//
// The one surviving fail-open on a work-store bead is hookAdoptionUnverified,
// where the readback could not be made at all: `current` is then the work
// query's (possibly stale) row rather than a canonical fact, so a failed CAS is
// evidence of nothing, which is the same trade certifyHookAdoption makes for an
// unreadable readback.
func restampHookAdoption(bead beads.Bead, canonicalAssignee string, verdict hookAdoptionVerdict, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) (beads.Bead, bool) {
	target := strings.TrimSpace(opts.Assignee)
	current := strings.TrimSpace(canonicalAssignee)
	if current == "" {
		current = strings.TrimSpace(bead.Assignee)
	}
	if target == "" || current == "" || current == target ||
		strings.TrimSpace(opts.RuntimeActor) != target || ops.RestampAdopted == nil {
		return bead, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
	defer cancel()
	moved, err := ops.RestampAdopted(ctx, dir, opts.Env, bead.ID, current, target)
	if err != nil {
		return bead, adoptAfterFailedRestamp(bead.ID, current, target, verdict, err, stderr)
	}
	if !moved {
		fmt.Fprintf(stderr, "gc hook --claim: not adopting %s: it no longer carries assignee %q (re-stamp to %q lost)\n", bead.ID, current, target) //nolint:errcheck
		return bead, false
	}
	bead.Assignee = target
	return bead, true
}

// adoptAfterFailedRestamp reports whether a bead whose re-stamp failed may
// still be adopted, and says why on stderr. See restampHookAdoption for the
// rule: the answer is where the bead lives, plus the unverified-readback
// exception.
func adoptAfterFailedRestamp(beadID, current, target string, verdict hookAdoptionVerdict, err error, stderr io.Writer) bool {
	switch {
	case errors.Is(err, errRestampGraphResident):
		fmt.Fprintf(stderr, "gc hook --claim: adopting %s under legacy assignee %q: it is graph-resident, which has no conditional-transfer primitive and no close-path actor fence, so the spelling does not need to move to %q\n", beadID, current, target) //nolint:errcheck
		return true
	case verdict == hookClaimMinted:
		fmt.Fprintf(stderr, "gc hook --claim: claimed %s under assignee %q; re-stamping it to %q failed: %v (bd will reject this worker's close/update until it moves; recover with: bd update %s --if-assignee %q --if-status in_progress --assignee %q)\n", beadID, current, target, err, beadID, current, target) //nolint:errcheck
		return true
	case verdict == hookAdoptionUnverified:
		fmt.Fprintf(stderr, "gc hook --claim: adopting %s under assignee %q without a canonical readback; re-stamping it to %q failed: %v (if the stored spelling really is %q, bd will reject this worker's close/update; recover with: bd update %s --if-assignee %q --if-status in_progress --assignee %q)\n", beadID, current, target, err, current, beadID, current, target) //nolint:errcheck
		return true
	default:
		fmt.Fprintf(stderr, "gc hook --claim: not adopting %s: it is held under legacy assignee %q and re-stamping it to %q failed: %v (bd would reject this worker's close/update; recover with: bd update %s --if-assignee %q --if-status in_progress --assignee %q)\n", beadID, current, target, err, beadID, current, target) //nolint:errcheck
		return false
	}
}

func hookClaimExistingAssignment(candidates []beads.Bead, opts hookClaimOptions) (hookClaimJSONResult, beads.Bead, bool) {
	for _, candidate := range candidates {
		if !hookRootContains(opts.RootBeadID, candidate) || hookClaimCandidateIsMessage(candidate) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(candidate.Status), "in_progress") &&
			hookClaimHasIdentity(candidate.Assignee, opts.IdentityCandidates) &&
			!hookClaimExcludesSession(candidate, opts) {
			result := hookClaimJSONResult{
				SchemaVersion: "1",
				OK:            true,
				Command:       hookClaimCommandName,
				Action:        "work",
				Reason:        "existing_assignment",
				BeadID:        candidate.ID,
				Assignee:      candidate.Assignee,
				Route:         hookClaimRoute(candidate),
			}
			return result, candidate, true
		}
	}
	return hookClaimJSONResult{}, beads.Bead{}, false
}

// hookClaimCandidateIsMessage reports whether candidate is a mail message
// bead (issue_type="message"). Mail is read, not claimed as work: a message
// bead addressed to this session's identity has the same
// assignee-matches-identity shape as a real existing/ready assignment, so
// without this check it was returned by the existing/ready-assignment paths as work
// ahead of any real routed work waiting in the same batch (#4419) -- not by
// race, by construction, since this function runs before
// claimFirstEligibleHookCandidate ever sees the routed candidates. The
// generated work query now withholds mail at the query layer (#5815), so this
// check is the backstop for a custom work_query, which is run verbatim.
func hookClaimCandidateIsMessage(candidate beads.Bead) bool {
	return strings.EqualFold(strings.TrimSpace(candidate.Type), "message")
}

// writeHookClaimWorkResultForBead stamps, correlates and reports one claimed or
// adopted bead.
//
// verdict is hookClaimMinted for a claim this invocation WON, else the
// verdict of the readback that certified an adoption. Only a minted claim is
// unwound: adoption returns work the session already owned, so releasing it on
// a delivery failure would give away a claim an earlier turn legitimately made.
// A held claim that goes undelivered is re-served to the next turn by the
// existing-assignment tier instead. The verdict also decides whether the
// claim's work_started key is a proven residence (hookStartedKeyFor).
//
// landedAt is the instant a minted claim's CAS returned (see
// claimLandingWindowSpent); adoption passes the zero time.
func writeHookClaimWorkResultForBead(result hookClaimJSONResult, bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, verdict hookAdoptionVerdict, landedAt time.Time, stdout, stderr io.Writer) int {
	minted := verdict == hookClaimMinted
	if opts.RootBeadID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
		canonical, err := ops.ReadWorkMeta(ctx, dir, opts.Env, bead.ID, opts.Assignee)
		cancel()
		if err != nil || !hookRootContains(opts.RootBeadID, canonical) || canonical.Status != "in_progress" || beadmeta.HasDispatchHold(canonical.Labels) || !hookClaimHasIdentity(canonical.Assignee, opts.IdentityCandidates) || hookClaimExcludesSession(canonical, opts) {
			cause := fmt.Sprintf("scoped claim %s cannot be verified in root %s: %v", bead.ID, opts.RootBeadID, err)
			if minted {
				return unwindUndeliveredHookClaim(hookClaimReleaseReasonUndelivered, cause, bead, opts, ops, dir, hookStartedKeyFor(ops, dir, bead.ID, verdict), stderr)
			}
			return reportClaimWorkQueryFailure(errors.New(cause), stderr)
		}
		bead = canonical
		result.SchemaVersion = "2"
	}
	// F-B straddle. The CAS was STARTED inside the window and LANDED outside the
	// window plus its reserved claim budget: the claim-write child carries its own
	// ceiling, so a claim can commit after the invoking turn is already gone. That
	// is the same parked claim by another route, so it takes the same unwind as an
	// undelivered one. The landing age is the one taken when the CAS returned, not
	// now: the reads the tier made after the CAS are not the claim landing.
	if minted && ops.claimLandingWindowSpent(landedAt) {
		cause := fmt.Sprintf("claim of %s landed after the %s claim window and its %s claim reserve closed (invocation age %s at landing); releasing it rather than parking it",
			bead.ID, ops.claimWindowOrDefault(), hookClaimMutationTimeout, ops.claimLandingAge(landedAt).Round(time.Millisecond))
		return unwindUndeliveredHookClaim(hookClaimReleaseReasonStraddled, cause, bead, opts, ops, dir, hookStartedKeyFor(ops, dir, bead.ID, verdict), stderr)
	}
	// F-D, post-claim. The pre-claim fence read the session row before the
	// CAS; a controller drain can mark the row draining between that read and
	// the CAS landing, and the controller's own post-mark re-read of the seat's
	// work can run before the CAS lands too. Re-reading the row AFTER the CAS
	// makes this side write-then-read, like the controller's: on a store where
	// a committed write is visible to every later read, at least one side sees
	// the other. A row that now reads draining gets its claim back and the
	// drain_pending result, before anything is stamped; a probe error fails
	// open, as the pre-claim fence does.
	if minted && ops.DrainPending != nil {
		if sessionID := hookClaimSessionID(opts.Env); sessionID != "" {
			pending, err := ops.DrainPending(sessionID)
			if opts.RootBeadID != "" && err != nil {
				return unwindUndeliveredHookClaim(hookClaimReleaseReasonUndelivered, fmt.Sprintf("reading scoped session drain state: %v", err), bead, opts, ops, dir, hookStartedKeyFor(ops, dir, bead.ID, verdict), stderr)
			}
			if err == nil && pending {
				cause := fmt.Sprintf("claim of %s landed on session %s after its drain began; releasing it rather than parking it", bead.ID, sessionID)
				unwindUndeliveredHookClaim(hookClaimReleaseReasonDraining, cause, bead, opts, ops, dir, hookStartedKeyFor(ops, dir, bead.ID, verdict), stderr)
				return writeHookClaimDrainPending(hookClaimLabel, sessionID, opts, ops, dir, stdout, stderr)
			}
		}
	}
	var assigned []string
	if opts.RootBeadID != "" {
		refuse := func(err error) int {
			if minted {
				return unwindUndeliveredHookClaim(hookClaimReleaseReasonUndelivered, err.Error(), bead, opts, ops, dir, hookStartedKeyFor(ops, dir, bead.ID, verdict), stderr)
			}
			return reportClaimWorkQueryFailure(err, stderr)
		}
		if ops.InputVerdict != nil && ops.RetireWorkflow != nil {
			done, err := hookSkipIfInputDone(bead, opts, ops, dir, stderr)
			if err != nil {
				return refuse(err)
			}
			if done {
				return refuse(fmt.Errorf("workflow input for %s became terminal before delivery", bead.ID))
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
		stopped, err := hookClaimWorkflowStop(ctx, bead, bead.Assignee, opts, ops, dir, stderr)
		cancel()
		if err != nil {
			return refuse(err)
		}
		if stopped {
			return refuse(fmt.Errorf("workflow for %s stopped before delivery", bead.ID))
		}
		assigned, err = preassignHookContinuationGroup(bead, opts, ops, dir)
		if err != nil {
			return refuse(fmt.Errorf("preassigning continuation group for %s: %w", bead.ID, err))
		}
	}
	result.RootBeadID = strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
	if opts.RootBeadID != "" {
		result.RootBeadID = opts.RootBeadID
	}
	result.ContinuationGroup = strings.TrimSpace(bead.Metadata[beadmeta.ContinuationGroupMetadataKey])
	if ops.ProvisionWorktree != nil {
		provisioned, updated, err := ops.ProvisionWorktree(bead, opts, ops, dir, stderr)
		if err != nil {
			cause := fmt.Sprintf("provisioning worktree for %s: %v", bead.ID, err)
			if minted {
				return unwindUndeliveredHookClaim(hookClaimReleaseReasonUndelivered, cause, bead, opts, ops, dir, hookStartedKeyFor(ops, dir, bead.ID, verdict), stderr)
			}
			fmt.Fprintf(stderr, "gc hook --claim: %s\n", cause) //nolint:errcheck
			return 1
		}
		bead = updated
		result.WorkDir = provisioned.WorkDir
		result.WorkBranch = provisioned.WorkBranch
	}
	durable, stamped := stampHookClaimIdentity(bead, opts, ops, dir, stderr)
	// The started write (PHASE1-2 §6.4): before the result line, so a claim
	// is never handed to a turn without the row saying so, and before the
	// step-started event, so a refused hand-over emits none. Its key is taken
	// once, here, and every unwind below forgets that same key: the residence
	// memo it reads can learn the bead later (a continuation listing).
	started := hookStartedKeyFor(ops, dir, bead.ID, verdict)
	switch recordHookWorkStarted(bead, opts, ops, started, minted, stderr) {
	case hookStartedReleasing:
		return refuseHookClaimBeingReleased(bead, opts, ops, dir, started, minted, stdout, stderr)
	case hookStartedClosed:
		// No turn of a closed row runs the claim: a minted one is given back
		// (an adopted one is the close cascade's), then the stale drain.
		if minted {
			unwindUndeliveredHookClaim(hookClaimReleaseReasonUndelivered, fmt.Sprintf("refusing to hand %s to a closed session; giving it back", bead.ID), bead, opts, ops, dir, started, stderr)
		}
		if opts.RootBeadID != "" {
			return reportClaimWorkQueryFailure(errors.New("scoped session closed during delivery"), stderr)
		}
		return writeHookClaimDrain(hookClaimLabel, hookClaimReasonStaleSession, opts.JSON, opts.DrainAck, tolerateDrainAckRefusal(ops.DrainAck), stdout, stderr)
	case hookStartedStale:
		// As for a closed row: no turn of another incarnation runs the claim.
		// A generation-only mismatch passes the pre-claim identity fence, so
		// a claim can be minted here and must be given back, not parked.
		cause := fmt.Sprintf("refusing to hand %s to a stale session: the session row names another incarnation", bead.ID)
		if minted {
			unwindUndeliveredHookClaim(hookClaimReleaseReasonUndelivered, cause+"; giving it back", bead, opts, ops, dir, started, stderr)
		} else {
			fmt.Fprintf(stderr, "gc hook --claim: %s\n", cause) //nolint:errcheck
		}
		if opts.RootBeadID != "" {
			return reportClaimWorkQueryFailure(errors.New("scoped session changed during delivery"), stderr)
		}
		return writeHookClaimDrain(hookClaimLabel, hookClaimReasonStaleSession, opts.JSON, opts.DrainAck, tolerateDrainAckRefusal(ops.DrainAck), stdout, stderr)
	}
	if stamped && hookClaimLifecycleCandidate(durable, opts) {
		ops.EmitExecutionStepStarted(durable, dir, opts.Env, opts.Assignee)
	}
	stampHookSessionCurrentClaim(bead, opts, ops, stderr)
	publishHookClaimRunMap(bead, opts, ops, stderr)
	if opts.RootBeadID == "" {
		var err error
		assigned, err = preassignHookContinuationGroup(bead, opts, ops, dir)
		if err != nil {
			fmt.Fprintf(stderr, "gc hook --claim: preassigning continuation group for %s: %v\n", bead.ID, err) //nolint:errcheck
			return 1
		}
	}
	result.ContinuationAssigned = assigned
	// The claim is kept (the landing check above is behind it) and stamped:
	// put it in the city event log now, before the worker can read the result
	// and close the step, so the run views never see the close first. Its
	// reads come after the landing decision, so they cannot spend it.
	ops.announceBeadEvents()
	if writeErr := writeHookClaimResultLine(result, opts.JSON, stdout); writeErr != nil {
		// F-C. The claim is won but its result never left the process — the
		// orphaned tool call's signature is EPIPE on a stdout whose reader the
		// provider already closed. A closed pipe cannot deliver, so nobody will
		// execute this claim; give it back instead of parking it.
		cause := fmt.Sprintf("writing result for %s: %v", bead.ID, writeErr)
		if !minted {
			fmt.Fprintf(stderr, "gc hook --claim: %s\n", cause) //nolint:errcheck
			return 1
		}
		// stampHookSessionCurrentClaim above advertised this bead as the session's
		// current claim before the result write; a minted claim is now being given
		// back, so clear the stamp as part of the same rollback surface as
		// ops.Release. Clear BEFORE the release (matching the session_beads.go
		// cascade order) so `gc hook current` can never hand a later formula step a
		// bead this session no longer owns — the "close somebody else's bead" hazard
		// this back-channel exists to prevent. The straddle path (F-B) needs no clear
		// because it returns before the stamp.
		clearHookSessionCurrentClaim(opts, ops, stderr)
		return unwindUndeliveredHookClaim(hookClaimReleaseReasonUndelivered, cause, bead, opts, ops, dir, started, stderr)
	}
	// Enqueue a per-session continuation nudge when the hook just claimed a
	// graph.v2 workflow root and pre-assigned at least one continuation sibling.
	// Only after the result was delivered: an undelivered claim is released
	// above, and a nudge for a claim this session no longer holds would wake it
	// for work it does not own.
	// The gate is "a workflow root was delivered AND this claim freshly pinned
	// at least one continuation sibling to this session". gc.kind=workflow has
	// several writers (formula compile, API convoy dispatch, orders feed), and
	// continuation groups are formula-declared (internal/graphroute), so the
	// len(assigned) conjunct is what scopes this: the nudge only ever reaches a
	// session that now owns pinned sibling work.
	if len(assigned) > 0 && bead.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflow {
		ops.EnqueueContinuationNudge(opts.Assignee, bead.ID, stderr)
	}
	return 0
}

// recordHookWorkStarted records bead in this session's work_started cell, as
// minted ("claim") or adopted ("adopt"), and reports what the write found. A
// run with no session row records nothing. Every failure, and a seat with no
// instance token to fence the write by, fails OPEN: the claim is delivered,
// one stderr line names the fault, and work.started_unrecorded records it off
// the pane. An unrecorded claim is outside the drain-ack fence: the next
// hand-over of the claim re-attempts the record (the adopt door), and with
// the work ladder rolled back ([daemon] work_ladder = "off") the drain-ack
// release (D5) also keeps a claim the execution backstop's
// execution_claim_started stamp names once the backstop writes it. A claim
// neither re-served nor stamped can be released by a drain-ack. key is the
// claim's (hookStartedKeyFor's), which the caller keeps for any unwind of it.
func recordHookWorkStarted(bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, key hookStartedKey, minted bool, stderr io.Writer) hookStartedResult {
	sessionID := hookClaimSessionID(opts.Env)
	beadID := strings.TrimSpace(bead.ID)
	if sessionID == "" || beadID == "" {
		return hookStartedUnrecorded
	}
	via := session.WorkStartedViaAdopt
	if minted {
		via = session.WorkStartedViaClaim
	}
	fence := opts.StartedFence
	var (
		res hookStartedResult
		err error
	)
	if fence.Token == "" {
		err = errors.New("no instance token to fence the write by")
	} else {
		res, err = ops.RecordWorkStarted(sessionID, fence, key, via)
	}
	switch {
	case errors.Is(err, errWorkStartedRespell):
		// Recorded; only the migration of its entry failed. Not unrecorded.
		fmt.Fprintf(stderr, "gc hook --claim: %s on session %s: %v\n", beadID, sessionID, err) //nolint:errcheck
		return res
	case errors.Is(err, errWorkStartedReset):
		// Recorded, over a cell no reader could use: report what was lost.
		fmt.Fprintf(stderr, "gc hook --claim: recorded %s as started on session %s: %v\n", beadID, sessionID, err) //nolint:errcheck
		ops.EmitWorkStartedUnrecorded(sessionID, hookClaimEnvValue(opts.Env, "GC_TEMPLATE"), beadID, err)
		return res
	case err != nil:
		fmt.Fprintf(stderr, "gc hook --claim: recording %s as started on session %s: %v; delivering it anyway\n", beadID, sessionID, err) //nolint:errcheck
		ops.EmitWorkStartedUnrecorded(sessionID, hookClaimEnvValue(opts.Env, "GC_TEMPLATE"), beadID, fmt.Errorf("delivered without a work_started record: %w", err))
		return hookStartedUnrecorded
	}
	return res
}

// refuseHookClaimBeingReleased answers a hand-over the controller's release
// won (§6.4): the claim is not delivered. A minted claim is given back
// through the F-C unwind, which forgets its work_started key, started; an
// adopted one is the controller's to release. The answer is the no-work
// drain, but --drain-ack is NOT consumed: the seat may hold other work, and
// the release is the controller's act, not the seat's.
func refuseHookClaimBeingReleased(bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, started hookStartedKey, minted bool, stdout, stderr io.Writer) int {
	cause := fmt.Sprintf("%s is being released by the controller's work ladder; not handing it out", bead.ID)
	if minted {
		unwindUndeliveredHookClaim(hookClaimReleaseReasonBeingReleased, cause, bead, opts, ops, dir, started, stderr)
	} else {
		fmt.Fprintf(stderr, "gc hook --claim: %s\n", cause) //nolint:errcheck
	}
	if opts.RootBeadID != "" {
		return reportClaimWorkQueryFailure(errors.New(cause), stderr)
	}
	if opts.JSON {
		if err := writeCLIJSONLine(stdout, hookClaimJSONResult{
			SchemaVersion: "1",
			OK:            true,
			Command:       hookClaimCommandName,
			Action:        "drain",
			Reason:        hookClaimReasonNoWork,
		}); err != nil {
			fmt.Fprintf(stderr, "gc hook --claim: writing JSON: %v\n", err) //nolint:errcheck
			return 1
		}
	}
	return 0
}

// writeHookClaimResultLine writes the one line that carries a claim result to
// its consumer, and — unlike the plain-text path it replaces — reports whether
// that write actually landed. The non-JSON form used to discard the error, which
// is precisely the shape a dead tool pipe takes.
func writeHookClaimResultLine(result hookClaimJSONResult, jsonOut bool, stdout io.Writer) error {
	if jsonOut {
		if result.SchemaVersion == "2" {
			return writeCLIJSONLine(stdout, hookRootJSONResult{
				SchemaVersion: "2", OK: result.OK, Command: result.Command,
				Action: result.Action, Reason: result.Reason, RootBeadID: result.RootBeadID, BeadID: result.BeadID,
				Assignee: result.Assignee, Route: result.Route, ContinuationGroup: result.ContinuationGroup,
				ContinuationAssigned: result.ContinuationAssigned,
			})
		}
		return writeCLIJSONLine(stdout, result)
	}
	if result.SchemaVersion == "2" {
		_, err := fmt.Fprintf(stdout, "work %s %s\n", result.RootBeadID, result.BeadID)
		return err
	}
	_, err := fmt.Fprintln(stdout, result.BeadID)
	return err
}

// unwindPostClaimAncestryFailure gives back a claim whose workflow ancestry
// could not be read after the CAS landed. Only scoped continuation reports
// that error; the bead is released rather than left in_progress undelivered.
func unwindPostClaimAncestryFailure(claimed beads.Bead, err error, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) int {
	cause := fmt.Sprintf("checking workflow ancestry after claiming %s: %v", claimed.ID, err)
	return unwindUndeliveredHookClaim(hookClaimReleaseReasonUndelivered, cause, claimed, opts, ops, dir, hookStartedKeyFor(ops, dir, claimed.ID, hookClaimMinted), stderr)
}

// unwindUndeliveredHookClaim gives back a claim this invocation won but could
// not hand to a live consumer, and returns the terminal exit code (always 1 —
// the caller asked for work and is getting none).
//
// The release is compare-and-swap on the assignee through the same ops seam the
// claim ran against, so it reaches the class binding on a split city exactly
// where the claim landed, and a bead that legitimately changed hands in the
// meantime is left alone. A release that fails or finds the bead already moved is
// surfaced, never swallowed: the claim is then still parked and the operator must
// be able to see the one residue this fence could not clear.
//
// Known residue: a claim carrying a continuation group has already preassigned
// its open siblings by the time the result write fails (the assigned ids are part
// of the result payload, so they cannot be computed after it). Those siblings
// stay open and assigned, which is the dead-assignee release lane's shape, and
// the next turn of the same session re-claims them.
//
// started is the claim's work_started key: the one its record wrote, or, for
// an unwind before the record (F-B, F-D), the one the record would write.
func unwindUndeliveredHookClaim(reason, cause string, bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, started hookStartedKey, stderr io.Writer) int {
	assignee := strings.TrimSpace(bead.Assignee)
	if assignee == "" {
		assignee = opts.Assignee
	}
	// The claim's work_started entry goes before the release, as the
	// current-claim stamp does (F-C clears it before calling here): a released
	// claim must never still read as started. Best-effort; it writes only the
	// session row, never the claim.
	forgetHookWorkStarted(opts, ops, started)
	// This emits bead.claim_released for a bead that may ALREADY have an
	// execution.step_started from this same invocation (the stamp runs before the
	// result write). That pair is the compensation record: the step never
	// executed, and a consumer reading the lifecycle as monotonic would otherwise
	// leave it in flight forever. See the BeadClaimReleased constant.
	//
	// RELEASE FIRST, DIAGNOSE SECOND, and the order is load-bearing.
	//
	// This path runs precisely when a descriptor turned out to be unwritable, and
	// stderr can be closed for the same reason stdout was. gc ignores SIGPIPE at
	// startup so such a write returns EPIPE instead of killing the process
	// (ignoreSIGPIPE) — but the release is the compensating action and the
	// diagnostic is only commentary on it, so the compensation must never sit
	// behind a write that can fail. If ignoreSIGPIPE ever regresses, this
	// ordering still gets the claim back.
	//
	// Deliberately NOT the window-bounded context: in the straddle case the
	// window is already spent, and the unwind must still be allowed to run.
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
	defer cancel()
	released, err := ops.Release(ctx, dir, opts.Env, bead.ID, assignee)
	if released && err == nil {
		ops.EmitClaimReleased(hookClaimReleaseRecord{BeadID: bead.ID, Assignee: assignee, Reason: reason})
	}
	fmt.Fprintf(stderr, "gc hook --claim: %s\n", cause) //nolint:errcheck
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "gc hook --claim: releasing undelivered claim %s: %v\n", bead.ID, err) //nolint:errcheck
	case !released:
		fmt.Fprintf(stderr, "gc hook --claim: undelivered claim %s was no longer ours to release\n", bead.ID) //nolint:errcheck
	}
	return 1
}

// forgetHookWorkStarted drops key, the work_started key of a claim this
// invocation is giving back, from this session's cell, best effort: an unwind
// that cannot drop it still gives the claim back. key is the one the record
// wrote, not one recomputed now: it follows the class route's residence memo,
// which can learn the bead after the record (a continuation listing). Every
// entry naming key at the row's generation goes (Without): its store's, a
// storeless one, and an unmarked one of this generation, so no reader keying
// the claim by its residence reads it started. A resident entry of another
// store stays, as the record kept it (decideWorkStarted): it names another
// copy of the id, which this unwind does not give back.
func forgetHookWorkStarted(opts hookClaimOptions, ops hookClaimOps, key hookStartedKey) {
	if sessionID := hookClaimSessionID(opts.Env); sessionID != "" && key.Bead != "" {
		_ = ops.ForgetWorkStarted(sessionID, key)
	}
}

// hookStartedKeyFor is the work cells' key for beadID, a claim this
// invocation minted, or adopted, in the work leg at dir: its residence,
// spelled by claimStoreRef as every controller reader spells it. verdict is
// how the invocation holds it (writeHookClaimWorkResultForBead).
//
// A bead this invocation's class route proved the binding holds resides in
// the binding, whatever leg the hook ran in: a graph step claimed or adopted
// by a rig seat lives in the city-scope binding, and the census, the ladder
// and the backstop key it "city". Anything else resides in the work leg when
// the invocation proved it there: a minted claim's compare-and-swap committed
// there, or an adoption's readback found it there held by this session
// (hookAdoptionOwned). The readback reads the leg, and reads the binding
// instead only for a bead the route proved the binding holds, which it
// memoizes (the case above). A city that relocates nothing has no other store
// a bead its leg serves could live in. All of these are proven residences
// (Resident). The claim and the readback are the leg's on the assumption that
// bd resolves the bead in the leg's own store: on a local miss bd falls back
// to the store a routes.jsonl prefix route names, a fallback the routes
// gascity writes never select (writeAllRoutes spells a bare prefix; bd matches
// an id's hyphenated one), and to its contributor auto-routing, which gc turns
// off for every bd it runs (applyBdContributorRoutingOptOut).
//
// An adoption on a city that relocates classes (a class route, or one that
// degraded) whose readback found it in no store (hookAdoptionUnverified: the
// read failed, or the leg did not hold the bead and no route found it in the
// binding) keeps the leg's spelling, unproven. Its entry is written unmarked,
// as the older hook wrote every entry, so the readers match it by bead at its
// generation (session.WorkStartedEntry.NamesAt) instead of trusting a store
// nobody proved.
func hookStartedKeyFor(ops hookClaimOps, dir, beadID string, verdict hookAdoptionVerdict) hookStartedKey {
	beadID = strings.TrimSpace(beadID)
	if route := ops.ClassRoute; route != nil && route.knownResident(beadID) {
		ref := route.storeRef()
		return hookStartedKey{Store: ref, Bead: beadID, Resident: ref != ""}
	}
	ref := ops.StoreRef(dir)
	proven := verdict == hookClaimMinted || verdict == hookAdoptionOwned
	relocates := ops.ClassRoute != nil || ops.ClassesRelocated
	return hookStartedKey{Store: ref, Bead: beadID, Resident: ref != "" && (proven || !relocates)}
}

// writeHookClaimNoWork writes the single drain result for a hook that claimed
// nothing. The reason is "no_work" for a genuinely idle store; it is
// "claims_errored" when claimsErrored is set — ready work existed but every
// eligible candidate's claim mutation errored or a failed blocker read
// withheld it — so an operational failure stays distinguishable from idle even
// though both still drain and reclaim next tick.
//
// dir is the store context the diagnostics classification reads through; it is
// used ONLY after the drain has been written. See recordDemandClaimDivergence:
// a demand-spawned seat draining empty is either correct pull or a broken
// agreement invariant, and the drain itself cannot tell an operator which.
func writeHookClaimNoWork(opts hookClaimOptions, ops hookClaimOps, claimsErrored bool, dir string, stdout, stderr io.Writer) int {
	reason := hookClaimReasonNoWork
	if claimsErrored {
		reason = hookClaimReasonClaimsErrored
	}
	if code, fenced := fenceHookDrainAck(hookClaimLabel, reason, opts, ops, dir, stdout, stderr); fenced {
		return code
	}
	code := writeHookClaimDrain(hookClaimLabel, reason, opts.JSON, opts.DrainAck, ops.DrainAck, stdout, stderr)
	// Strictly after the result: the drain is already written and its exit code
	// is already decided, so nothing below can influence either.
	if reason == hookClaimReasonNoWork {
		hookRecordDemandClaimDivergence(reason, dir, opts, ops, stderr)
	}
	return code
}

// writeHookClaimNonTurnDrain emits the terminal result for a claim refused
// because it was invoked from a provider callback lane rather than an agent turn
// (F-A). marker names the environment marker that proved it.
//
// It deliberately does NOT take the shared writeHookClaimDrain exit contract:
// --drain-ack is never consumed (a callback must not acknowledge the session's
// drain on its behalf) and the exit code is 0 regardless, so a provider does not
// retry the refusal on every prompt submit. Only a failed JSON write is an error.
func writeHookClaimNonTurnDrain(marker string, opts hookClaimOptions, stdout, stderr io.Writer) int {
	if opts.RootBeadID != "" {
		return reportClaimWorkQueryFailure(fmt.Errorf("scoped continuation refused: %s", hookClaimReasonNonTurnContext), stderr)
	}
	_, _ = fmt.Fprintf(stderr,
		"gc hook --claim: refusing to claim from a non-turn context (%s is set); a provider callback's result reaches no agent turn, so a claim minted here would be parked the instant it is won\n",
		marker)
	if !opts.JSON {
		return 0
	}
	if err := writeCLIJSONLine(stdout, hookClaimJSONResult{
		SchemaVersion: "1",
		OK:            true,
		Command:       hookClaimCommandName,
		Action:        "drain",
		Reason:        hookClaimReasonNonTurnContext,
	}); err != nil {
		fmt.Fprintf(stderr, "gc hook --claim: writing JSON: %v\n", err) //nolint:errcheck
		return 1
	}
	return 0
}

// writeHookClaimDrainPending emits the terminal result for a claim refused
// because this seat's session row is already draining (F-D).
//
// It takes the SHARED writeHookClaimDrain contract rather than F-A's: --drain-ack
// is consumed, and the exit code is 0 once it is. A callback must not
// acknowledge a drain on the session's behalf (F-A), but a TURN acknowledging
// its own session's drain is precisely the outcome this refusal exists to
// produce — the seat is being told to stop, and the drain-ack is how it says it
// heard.
//
// The stderr line names the EXPLICIT-argument ack command. `gc runtime drain-ack`
// with no argument binds through the caller's own GC_SESSION_ID/GC_INSTANCE_TOKEN,
// and an adopted pane whose environment did not survive a restart acks as nobody
// — which reads downstream as no acknowledgement at all. Naming the id lets the
// agent run the form that resolves the target from the store instead. Under
// the v2 session reconciler the line also names --operator for whoever acks
// from outside the session, since there a bare-id ack must prove its token.
// A refused v2 ack is tolerated, as on the stale-session drain.
//
// label names the door the refusal came through ("gc hook --claim" or
// "gc hook"), because both are fenced and an operator reading a pane needs to
// know which one answered. The JSON record is identical either way: the command
// is "hook" for both, and a consumer should not have to care.
func writeHookClaimDrainPending(label, sessionID string, opts hookClaimOptions, ops hookClaimOps, dir string, stdout, stderr io.Writer) int {
	if opts.RootBeadID != "" {
		return reportClaimWorkQueryFailure(fmt.Errorf("scoped continuation refused: %s", hookClaimReasonDrainPending), stderr)
	}
	if code, fenced := fenceHookDrainAck(label, hookClaimReasonDrainPending, opts, ops, dir, stdout, stderr); fenced {
		return code
	}
	operatorHint := ""
	if opts.StrictDrainAck != nil && opts.StrictDrainAck() {
		operatorHint = " (an operator acking it from outside the session adds --operator)"
	}
	_, _ = fmt.Fprintf(stderr,
		"%s: drain pending for this session; run: gc runtime drain-ack %s — then exit%s\n",
		label, sessionID, operatorHint)

	return writeHookClaimDrain(label, hookClaimReasonDrainPending, opts.JSON, opts.DrainAck, tolerateDrainAckRefusal(ops.DrainAck), stdout, stderr)
}

// fenceHookDrainAck is the hook's drain-ack fence (OD9, PHASE1-2 §6.5), run
// before a no-work or drain-pending answer consumes --drain-ack: a drain-ack
// releases every in_progress claim the seat holds that its row does not name
// as started, and an ack the seat makes while it holds started work it has
// not finished is how that work was lost (mc-ilr3b). For each claim this
// session's work_started cell names, the work bead is read live; one still
// in_progress under this seat's identity answers action=work,
// reason=started_claim_held, and the ack is not made. A read that fails, of
// the row, the cell or a bead, fails SAFE: the drain is answered without the
// ack. fenced reports that the answer was written here; without --drain-ack,
// or with no session row, the fence does nothing.
func fenceHookDrainAck(label, reason string, opts hookClaimOptions, ops hookClaimOps, dir string, stdout, stderr io.Writer) (int, bool) {
	sessionID := hookClaimSessionID(opts.Env)
	if !opts.DrainAck || sessionID == "" {
		return 0, false
	}
	ops.applyDefaults() // a caller's unset seam reads production, never skips the fence
	held, err := hookHeldStartedClaim(sessionID, opts, ops, dir)
	switch {
	case held.ID != "":
		fmt.Fprintf(stderr, "%s: this session holds %s, which it started and has not finished; continue it (drain not acknowledged)\n", label, held.ID) //nolint:errcheck
		result := hookClaimJSONResult{
			SchemaVersion: "1",
			OK:            true,
			Command:       hookClaimCommandName,
			Action:        "work",
			Reason:        hookClaimWorkReasonStartedClaimHeld,
			BeadID:        held.ID,
			Assignee:      held.Assignee,
			Route:         hookClaimRoute(held),
			// The same workflow position every other action=work answer
			// carries (writeHookClaimWorkResultForBead): a worker's
			// continuation-group protocol keys off these two fields.
			RootBeadID:        strings.TrimSpace(held.Metadata[beadmeta.RootBeadIDMetadataKey]),
			ContinuationGroup: strings.TrimSpace(held.Metadata[beadmeta.ContinuationGroupMetadataKey]),
		}
		if err := writeHookClaimResultLine(result, opts.JSON, stdout); err != nil {
			fmt.Fprintf(stderr, "%s: writing result for %s: %v\n", label, held.ID, err) //nolint:errcheck
			return 1, true
		}
		return 0, true
	case err != nil:
		fmt.Fprintf(stderr, "%s: drain not acknowledged: cannot prove this session holds no started claim: %v\n", label, err) //nolint:errcheck
		return writeHookClaimDrain(label, reason, opts.JSON, false, nil, stdout, stderr), true
	}
	return 0, false
}

// hookHeldStartedClaim returns the first claim the session's work_started
// cell names that is still in_progress under one of this seat's identities
// and on no dispatch hold, read live through the hook's own bd context. A
// held bead (hold:mayor, hold:external) is never work for the hook to serve
// (gas-kg6), so it does not hold the ack either. err reports a read that
// failed, when no held claim was found. Two reads are answers, not
// failures: a bead the store no longer has (beads.ErrNotFound) holds
// nothing, and an entry naming a store this context cannot read, which is
// neither its work leg nor the class binding its route reads through, is
// skipped when its read fails.
func hookHeldStartedClaim(sessionID string, opts hookClaimOptions, ops hookClaimOps, dir string) (beads.Bead, error) {
	raw, err := ops.ReadWorkStarted(sessionID)
	if err != nil {
		return beads.Bead{}, fmt.Errorf("reading session %s: %w", sessionID, err)
	}
	cell, err := session.DecodeWorkStarted(raw)
	if err != nil {
		return beads.Bead{}, err
	}
	identities := hookClaimIdentityCandidates(append([]string{opts.Assignee}, opts.IdentityCandidates...)...)
	// The stores this context reads an entry's bead in: its work leg, and the
	// class binding its route reads through to (ReadWorkMeta is class-routed),
	// where a graph step's resident entry points. A leg it cannot name skips
	// nothing, as before.
	here := map[string]bool{}
	if leg := ops.StoreRef(dir); leg != "" {
		here[leg] = true
		if binding := ops.ClassRoute.storeRef(); binding != "" {
			here[binding] = true
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
	defer cancel()
	var readErr error
	for _, e := range cell.Claims {
		b, err := ops.ReadWorkMeta(ctx, dir, opts.Env, e.Bead, opts.Assignee)
		switch {
		case errors.Is(err, beads.ErrNotFound):
			continue
		case err != nil && e.Store != "" && len(here) > 0 && !here[e.Store]:
			continue
		case err != nil:
			readErr = errors.Join(readErr, fmt.Errorf("reading %s: %w", e.Bead, err))
			continue
		}
		if strings.EqualFold(strings.TrimSpace(b.Status), "in_progress") && hookClaimHasIdentity(b.Assignee, identities) &&
			!beadmeta.HasDispatchHold(b.Labels) {
			return b, nil
		}
	}
	return beads.Bead{}, readErr
}

// writeHookClaimStaleSessionDrain emits the terminal result for a refused stale
// session (closed, superseded instance token, or a dormant/terminal state) that
// must stop instead of claiming. It preserves the gc hook --claim result
// contract: a --json caller gets a schema-backed drain record (action "drain",
// reason "stale_session"), and --drain-ack is honored, so a startup wrapper
// acknowledges drain and exits cleanly rather than seeing a bare exit 1 and
// retrying the refusal forever.
func writeHookClaimStaleSessionDrain(opts hookCommandOptions, stdout, stderr io.Writer) int {
	if opts.RootBeadID != "" {
		return reportClaimWorkQueryFailure(fmt.Errorf("scoped continuation refused: %s", hookClaimReasonStaleSession), stderr)
	}
	return writeHookClaimDrain(hookClaimLabel, hookClaimReasonStaleSession, opts.JSON, opts.DrainAck, tolerateDrainAckRefusal(opts.drainAckFn()), stdout, stderr)
}

// drainAckFn returns the injected drain-ack, or the runtime one.
func (opts hookCommandOptions) drainAckFn() hookDrainAckFunc {
	if opts.DrainAckFn != nil {
		return opts.DrainAckFn
	}
	return hookRuntimeDrainAck
}

func writeHookClaimSuspensionDrain(reason string, opts hookCommandOptions, stdout, stderr io.Writer) int {
	if opts.RootBeadID != "" {
		return reportClaimWorkQueryFailure(fmt.Errorf("scoped continuation refused: %s", reason), stderr)
	}
	return writeHookClaimDrain(hookClaimLabel, reason, opts.JSON, opts.DrainAck, opts.drainAckFn(), stdout, stderr)
}

// writeHookClaimMissingSessionRegistrationDrain emits the terminal result for a
// runtime that carries pool-membership identity (GC_TEMPLATE) but no durable
// session bead to verify (GC_SESSION_ID empty) — a managed pool session that
// never registered, or lost registration, before reaching the claim path. It
// preserves the same result contract as the stale-session drain but with a
// distinct reason so a wrapper or dashboard can tell "never registered" apart
// from "registered, then went stale."
func writeHookClaimMissingSessionRegistrationDrain(opts hookCommandOptions, stdout, stderr io.Writer) int {
	if opts.RootBeadID != "" {
		return reportClaimWorkQueryFailure(fmt.Errorf("scoped continuation refused: %s", hookClaimReasonMissingSessionRegistration), stderr)
	}
	return writeHookClaimDrain(hookClaimLabel, hookClaimReasonMissingSessionRegistration, opts.JSON, opts.DrainAck, tolerateDrainAckRefusal(opts.drainAckFn()), stdout, stderr)
}

// writeHookClaimDrain writes the single structured drain result shared by every
// terminal no-claim outcome: an idle no-work store, a claims-errored store, and a
// refused stale session. For a --json caller it emits the schema-backed drain
// line; when drainAck is set it first runs drainAckFn and marks the result
// acknowledged. The exit code mirrors the historical contract — 0 once drain is
// acknowledged, else 1 — so a non-drain-ack caller still reports action=drain
// (a completed drain) rather than a bare failure.
//
// label names the door that answered ("gc hook --claim" or "gc hook"). Every
// caller but the drain-pending fence is claim-only, but that fence is reachable
// through the DISCOVERY door too, and a hardcoded prefix would report the wrong
// command to the operator reading the pane.
func writeHookClaimDrain(label, reason string, jsonOut, drainAck bool, drainAckFn hookDrainAckFunc, stdout, stderr io.Writer) int {
	result := hookClaimJSONResult{
		SchemaVersion: "1",
		OK:            true,
		Command:       hookClaimCommandName,
		Action:        "drain",
		Reason:        reason,
	}
	// A FAILED ack no longer swallows the drain record.
	//
	// Returning here before the JSON write handed a --json caller no action at
	// all — the bare-exit-1 shape a startup wrapper retries forever, on exactly
	// the seat that is trying to leave. The exit code still reports that nothing
	// was acknowledged; the record still reports that the answer was "drain".
	// Those are different facts and the consumer needs both.
	//
	// A tolerated refusal (errHookDrainAckTolerated) reports the drain without
	// drain_acknowledged and still exits 0: the seat is leaving either way.
	ackFailed := false
	if drainAck {
		switch err := drainAckFn(stderr); {
		case errors.Is(err, errHookDrainAckTolerated):
			fmt.Fprintf(stderr, "%s: drain-ack refused for this seat; exiting anyway, the controller stops it through its own drain\n", label) //nolint:errcheck
		case err != nil:
			fmt.Fprintf(stderr, "%s: drain-ack failed: %v\n", label, err) //nolint:errcheck
			ackFailed = true
		default:
			result.DrainAcknowledged = true
		}
	}
	if jsonOut {
		if err := writeCLIJSONLine(stdout, result); err != nil {
			fmt.Fprintf(stderr, "%s: writing JSON: %v\n", label, err) //nolint:errcheck
			return 1
		}
	}
	if drainAck && !ackFailed {
		return 0
	}
	return 1
}

func preassignHookContinuationGroup(bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string) ([]string, error) {
	rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
	group := strings.TrimSpace(bead.Metadata[beadmeta.ContinuationGroupMetadataKey])
	if !hookRootContains(opts.RootBeadID, bead) {
		return nil, fmt.Errorf("continuation bead %s is outside root %s", bead.ID, opts.RootBeadID)
	}
	if rootID == "" || group == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
	defer cancel()
	siblings, err := ops.ListContinuation(ctx, dir, opts.Env, rootID, group)
	if err != nil {
		return nil, err
	}
	pinAssignee := continuationPinAssignee(opts)
	// A pin is a claim made on the sibling's behalf, so it answers to the same
	// stop gate. The served bead passed that gate, but a teardown step passes it
	// under a stopped root, and its group siblings are ordinary work under that
	// same root. Siblings share the bead's root, so one ancestry read, made only
	// once there is a sibling to pin, answers for all of them. Scoped reads
	// must succeed before any sibling is reserved.
	var workflowStore beads.MoleculeTarget
	var ancestorStop molecule.WorkflowStop
	ancestorRead := false
	stoppedSibling := func(sibling beads.Bead) (bool, error) {
		if ops.WorkflowStore == nil {
			return false, nil
		}
		if !ancestorRead {
			ancestorRead = true
			// ops.WorkflowStore(ctx, dir, opts.Env, bead.ID, "") may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
			workflowStore = beads.GraphMolecule(beads.GraphStore{Store: ops.WorkflowStore(ctx, dir, opts.Env, bead.ID, "")})
			readAncestor := molecule.StoppedWorkflowAncestor
			if opts.RootBeadID != "" {
				readAncestor = molecule.StoppedWorkflowAncestorStrict
			}
			stop, err := readAncestor(workflowStore, bead)
			if err != nil && opts.RootBeadID != "" {
				return false, fmt.Errorf("reading continuation ancestry for %s: %w", bead.ID, err)
			}
			ancestorStop = stop
		}
		if !ancestorStop.Stopped() {
			return false, nil
		}
		readTeardown := molecule.IsTeardownTailMember
		if opts.RootBeadID != "" {
			readTeardown = molecule.IsTeardownTailMemberStrict
		}
		teardown, err := readTeardown(workflowStore, sibling)
		if err != nil && opts.RootBeadID != "" {
			return false, fmt.Errorf("reading continuation teardown for %s: %w", sibling.ID, err)
		}
		return err != nil || !teardown, nil
	}
	assigned := make([]string, 0, len(siblings))
	for _, sibling := range siblings {
		sibling, eligible, err := currentHookContinuationSibling(ctx, sibling, bead, opts, ops, dir)
		if err != nil {
			return assigned, err
		}
		if !eligible {
			continue
		}
		stopped, err := stoppedSibling(sibling)
		if err != nil {
			return assigned, err
		}
		if stopped {
			continue
		}
		if opts.RootBeadID != "" {
			reserved, err := molecule.ReserveContinuation(workflowStore, sibling, pinAssignee)
			if err != nil {
				return assigned, err
			}
			if !reserved {
				continue
			}
		} else if err := ops.AssignContinuation(ctx, dir, opts.Env, sibling.ID, pinAssignee); err != nil {
			return assigned, fmt.Errorf("assigning %s: %w", sibling.ID, err)
		}
		assigned = append(assigned, sibling.ID)
	}
	return assigned, nil
}

// hookContinuationSiblingEligible reports whether sibling is an open, unowned
// member of the served bead's continuation group that this session may pin.
func hookContinuationSiblingEligible(sibling, bead beads.Bead, opts hookClaimOptions) bool {
	rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
	group := strings.TrimSpace(bead.Metadata[beadmeta.ContinuationGroupMetadataKey])
	if strings.TrimSpace(sibling.ID) == "" ||
		(opts.RootBeadID != "" && (strings.TrimSpace(sibling.Metadata[beadmeta.RootBeadIDMetadataKey]) != rootID ||
			strings.TrimSpace(sibling.Metadata[beadmeta.ContinuationGroupMetadataKey]) != group)) ||
		sibling.Metadata[beadmeta.KindMetadataKey] == "workflow-finalize" ||
		sibling.ID == bead.ID ||
		strings.TrimSpace(sibling.Assignee) != "" ||
		!strings.EqualFold(strings.TrimSpace(sibling.Status), "open") ||
		!hookClaimMatchesRoute(sibling, opts.RouteTargets) ||
		hookClaimExcludesSession(sibling, opts) ||
		// Pre-assignment is a decision about what to DO with a bead, and a
		// canonical dispatch hold (beadmeta.DispatchHoldLabels) means the
		// sibling's required next actor is, by construction, not this
		// claimant — the same beadmeta.HasDispatchHold answer the hook's
		// serve filter (isHeldHookCandidate) gives (gas-kg6, #6026).
		beadmeta.HasDispatchHold(sibling.Labels) ||
		// A pin runs the sibling in this seat's directory, so a sibling
		// whose evidence binds it to another managed worktree is left
		// routed for a seat in that worktree, as a fresh claim leaves it.
		hookClaimWorktreeHeldElsewhere(sibling, opts.PoolSeat.WorkDir) {
		return false
	}
	return true
}

// currentHookContinuationSibling returns the row a reservation of sibling is
// decided on, and whether that row is eligible. A scoped reservation is fenced
// on the row's revision, which list rows may omit and which may have moved
// since the listing, so it re-reads the sibling from the served bead's store
// and re-checks eligibility there. Unscoped claims pin from the listed row.
func currentHookContinuationSibling(ctx context.Context, sibling, bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string) (beads.Bead, bool, error) {
	if !hookContinuationSiblingEligible(sibling, bead, opts) {
		return beads.Bead{}, false, nil
	}
	if opts.RootBeadID == "" {
		return sibling, true, nil
	}
	fresh, err := ops.WorkflowStore(ctx, dir, opts.Env, bead.ID, "").Get(sibling.ID)
	if err != nil {
		return beads.Bead{}, false, fmt.Errorf("reading continuation sibling %s: %w", sibling.ID, err)
	}
	return fresh, hookContinuationSiblingEligible(fresh, bead, opts), nil
}

// retireDoneWorkflowCandidates drops every candidate this session would serve
// (an adoptable/ready assignment of its own, or a claimable routed row) whose
// workflow's input convoy work is already terminal, closing that workflow so
// the pool stops re-dispatching it. A workflow poured for a bead that is
// already closed — merged and closed by a refinery after the pour, or slung
// twice — otherwise loops forever: the worker finds nothing to do, drain-acks
// while still holding its step, the reconciler wakes the same seat (holding
// in_progress work is a wake anchor) and the hook hands the same molecule out
// again as existing_assignment; once the seat bead closes, dead-assignee
// release reopens the step for the next seat. Neither the worker (roots are
// never-closable by contract) nor the reconciler (drain-ack leaves work
// untouched, #2293) has a path to end it, so the claim path is where the
// done-check belongs.
func retireDoneWorkflowCandidates(candidates []beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) ([]beads.Bead, error) {
	if ops.InputVerdict == nil || ops.RetireWorkflow == nil {
		return candidates, nil
	}
	kept := candidates[:0:0]
	for _, candidate := range candidates {
		if hookClaimCandidateIsMessage(candidate) {
			kept = append(kept, candidate)
			continue
		}
		now := ops.nowOrWallClock()
		served := hookClaimHasIdentity(candidate.Assignee, opts.IdentityCandidates) ||
			hookCandidateClaimable(candidate, opts.RouteTargets, now)
		if served {
			done, err := hookSkipIfInputDone(candidate, opts, ops, dir, stderr)
			if err != nil {
				return nil, err
			}
			if done {
				continue
			}
		}
		kept = append(kept, candidate)
	}
	return kept, nil
}

// hookSkipIfInputDone retires workflows with complete or proven-purged input.
// Scoped continuation propagates read and retirement errors; unscoped claims
// log them and retain the candidate, preserving their acquisition behavior.
func hookSkipIfInputDone(candidate beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
	defer cancel()
	// Input held under one of this seat's route targets is this lane's too: a
	// pool that grew from one seat keeps its canonical seat's claims under the
	// bare name, which IdentityCandidates leaves out for adoption (#9761).
	lane := hookClaimIdentityCandidates(append(append([]string{}, opts.IdentityCandidates...), opts.RouteTargets...)...)
	verdict, err := ops.InputVerdict(ctx, dir, opts.Env, candidate, lane, ops.ProveInputAbsent)
	if err != nil {
		if opts.RootBeadID != "" {
			return false, fmt.Errorf("checking input convoy for %s: %w", candidate.ID, err)
		}
		fmt.Fprintf(stderr, "gc hook --claim: checking input convoy for %s: %v\n", candidate.ID, err) //nolint:errcheck
		return false, nil
	}
	if verdict.State != workflowInputComplete && verdict.State != workflowInputPurged {
		return false, nil
	}
	if err := ops.RetireWorkflow(ctx, dir, opts.Env, verdict); err != nil {
		if opts.RootBeadID != "" {
			return false, fmt.Errorf("retiring workflow %s: %w", verdict.RootID, err)
		}
		if verdict.State == workflowInputPurged {
			fmt.Fprintf(stderr, "gc hook --claim: retiring workflow %s whose input %s no longer exists in any store: %v\n", verdict.RootID, strings.Join(verdict.MissingIDs, ", "), err) //nolint:errcheck
		} else {
			fmt.Fprintf(stderr, "gc hook --claim: retiring workflow %s whose input work is already terminal: %v\n", verdict.RootID, err) //nolint:errcheck
		}
		return false, nil
	}
	if verdict.State == workflowInputPurged {
		fmt.Fprintf(stderr, "gc hook --claim: skipped %s: workflow %s input %s no longer exists in any store; root and open steps closed as failed (%s)\n", candidate.ID, verdict.RootID, strings.Join(verdict.MissingIDs, ", "), workflowInputPurgedFailureReason) //nolint:errcheck
	} else {
		fmt.Fprintf(stderr, "gc hook --claim: skipped %s: workflow %s input convoy work is already terminal or handed off to another lane; root and open steps closed as skipped\n", candidate.ID, verdict.RootID) //nolint:errcheck
	}
	return true, nil
}

// workflowInputDone resolves candidate to its workflow root (through
// gc.root_bead_id, or itself when it is a root that carries
// gc.input_convoy_id) and reports the state of the root's input convoy. The
// input is complete when every member the convoy tracks is terminal, or
// non-terminal but handed off to an assignee outside identityCandidates (no
// longer ours to wait on); a member that is still unassigned, or still
// assigned to one of identityCandidates, keeps it pending. A root with no
// input convoy, or a convoy with no resolvable members, is never complete. For
// a live graph.v2 root, input that prove proves absent — the convoy itself, or
// every member it tracks — is purged. A convoy the root's own drain took is
// neither complete nor purged, whatever its members' state
// (workflowInputDrainedByOwnDrain).
func workflowInputDone(ctx context.Context, store beads.WorkStore, candidate beads.Bead, identityCandidates []string, prove workflowInputAbsenceProver) (workflowInputVerdict, error) {
	return workflowInputDoneAcross(ctx, store, store, candidate, identityCandidates, prove)
}

// workflowRootIDForInputCheck is the workflow root workflowInputDone resolves
// candidate to: its gc.root_bead_id when that names another bead, else itself
// when it carries gc.input_convoy_id. A step's root decides even when the
// formula's step metadata also stamps the input convoy id on the step: the
// root holds the workflow's contract and is what retiring the workflow closes.
// It returns "" for a candidate that is not part of a workflow (no root, or its
// own root without an input convoy).
func workflowRootIDForInputCheck(candidate beads.Bead) string {
	if rootID := strings.TrimSpace(candidate.Metadata[beadmeta.RootBeadIDMetadataKey]); rootID != "" && rootID != candidate.ID {
		return rootID
	}
	if strings.TrimSpace(candidate.Metadata[beadmeta.InputConvoyIDMetadataKey]) != "" {
		return candidate.ID
	}
	return ""
}

// workflowInputDoneAcross is workflowInputDone with the workflow's two halves
// read from their own stores: the root and its steps from graph, the input
// convoy and its members from work. On a single-store city both are the same
// store; on a split city the root lives in the binding and the synthetic input
// convoy, which is work class, beside the work it tracks.
func workflowInputDoneAcross(ctx context.Context, graph beads.Store, work beads.WorkStore, candidate beads.Bead, identityCandidates []string, prove workflowInputAbsenceProver) (workflowInputVerdict, error) {
	rootID := workflowRootIDForInputCheck(candidate)
	if rootID == "" {
		return workflowInputVerdict{}, nil
	}
	root := candidate
	if rootID != candidate.ID {
		var err error
		if root, err = graph.Get(rootID); err != nil {
			return workflowInputVerdict{RootID: rootID}, fmt.Errorf("loading workflow root %s: %w", rootID, err)
		}
	}
	pending := workflowInputVerdict{RootID: rootID, State: workflowInputPending}
	convoyID := strings.TrimSpace(root.Metadata[beadmeta.InputConvoyIDMetadataKey])
	if convoyID == "" {
		return pending, nil
	}
	// A verdict that would retire the workflow does not stand for a convoy the
	// workflow's own drain took: the drain worked those members, so their being
	// terminal or gone says nothing about the stages after it.
	unlessOwnDrain := func(verdict workflowInputVerdict, err error) (workflowInputVerdict, error) {
		if err != nil || verdict.State == workflowInputPending {
			return verdict, err
		}
		drained, err := workflowInputDrainedByOwnDrain(graph, rootID, convoyID)
		if err != nil || drained {
			return pending, err
		}
		return verdict, nil
	}
	purgeable := prove != nil && workflowRootPurgeable(root)
	// An absence proof reads the claim's own stores before the city: work,
	// and graph when it is another store (an unrouted claim passes one store
	// as both, graph through work's handle).
	var graphLeg []workflowInputReader
	if !beads.SameStore(graph, work) {
		graphLeg = []workflowInputReader{graph}
	}
	if purgeable {
		// The convoy's existence is settled before its membership: a convoy
		// the work leg no longer holds is purged on a city-wide absence proof
		// and pending without one, whatever membership edges survive it. This
		// read is the work leg's answer for the convoy, so the proof starts at
		// the graph handle.
		if _, err := work.Get(convoyID); err != nil {
			if !errors.Is(err, beads.ErrNotFound) {
				return pending, fmt.Errorf("reading input convoy %s: %w", convoyID, err)
			}
			return unlessOwnDrain(purgedIfProven(ctx, pending, graphLeg, []string{convoyID}, prove))
		}
	}
	members, err := convoy.MembersIn(convoy.MemberClasses{Convoy: work}, convoyID, true)
	if err != nil {
		return pending, fmt.Errorf("listing input convoy %s members: %w", convoyID, err)
	}
	if len(members) == 0 {
		return pending, nil
	}
	if missing := unresolvedMemberIDs(members); purgeable && len(missing) == len(members) {
		return unlessOwnDrain(purgedIfProven(ctx, pending, append([]workflowInputReader{work}, graphLeg...), missing, prove))
	}
	settled, err := workflowInputMembersSettled(members, identityCandidates, func() ([]string, error) {
		return workflowStepAssignees(graph, rootID)
	})
	if err != nil || !settled {
		return pending, err
	}
	return unlessOwnDrain(workflowInputVerdict{RootID: rootID, State: workflowInputComplete}, nil)
}

// workflowInputMembersSettled reports whether every one of members is
// terminal, or non-terminal but handed off to an assignee outside
// identityCandidates that is not one of the workflow's own seats. seats lists
// those seats, and is read at most once, only for a member that needs it.
func workflowInputMembersSettled(members []beads.Bead, identityCandidates []string, seats func() ([]string, error)) (bool, error) {
	var workflowSeats []string
	seatsRead := false
	for _, m := range members {
		if convoy.IsTerminalStatus(m.Status) {
			continue
		}
		if strings.TrimSpace(m.Assignee) == "" || hookClaimHasIdentity(m.Assignee, identityCandidates) {
			return false, nil
		}
		// A seat that ran a step of this workflow is its own pool worker
		// (typically dead, its steps reopened), not another lane: the member
		// was never handed off (sys-pxryan.44).
		if !seatsRead {
			var err error
			if workflowSeats, err = seats(); err != nil {
				return false, err
			}
			seatsRead = true
		}
		if hookClaimHasIdentity(m.Assignee, workflowSeats) {
			return false, nil
		}
	}
	return true, nil
}

// workflowStepAssignees lists every seat recorded on any step (open or closed)
// of the workflow rooted at rootID: its assignee plus its gc.session_name and
// gc.session_id claim provenance, which survive a reopen that clears the
// assignee of a seat that died mid-step. Closed steps and session provenance
// are included on purpose so reopened steps of dead seats still count.
func workflowStepAssignees(store beads.Store, rootID string) ([]string, error) {
	steps, err := store.List(beads.ListQuery{
		Metadata:      map[string]string{beadmeta.RootBeadIDMetadataKey: rootID},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		return nil, fmt.Errorf("listing steps of %s: %w", rootID, err)
	}
	seats := []string{}
	for _, step := range steps {
		for _, a := range []string{
			step.Assignee,
			step.Metadata[beadmeta.SessionNameMetadataKey],
			step.Metadata[beadmeta.SessionIDMetadataKey],
		} {
			if a = strings.TrimSpace(a); a != "" {
				seats = append(seats, a)
			}
		}
	}
	return seats, nil
}

// workflowStepLister is the read workflowInputDrainedByOwnDrain makes of the
// store that holds a workflow's root and steps.
type workflowStepLister interface {
	List(query beads.ListQuery) ([]beads.Bead, error)
}

// workflowInputDrainedByOwnDrain reports whether convoyID is the convoy a
// drain control of the workflow rooted at rootID took as its input
// (dispatch.DrainParentConvoyID). A drain takes the convoy its root's
// gc.input_convoy_id names and works each member through an item workflow of
// its own, so that convoy's members end terminal because the workflow did its
// work, not because nothing is left for it to do. That holds for a formula
// that drains the convoy it was poured on, such as implement, and for one
// whose decompose step re-points the id at the implementation convoy it
// created, such as build-basic and the other builds that extend build-base.
// Only this root's drains count: input another workflow's drain worked is
// still finished input to this one.
func workflowInputDrainedByOwnDrain(steps workflowStepLister, rootID, convoyID string) (bool, error) {
	drains, err := steps.List(beads.ListQuery{
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: rootID,
			beadmeta.KindMetadataKey:       beadmeta.KindDrain,
		},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		return false, fmt.Errorf("listing drains of %s: %w", rootID, err)
	}
	for _, drain := range drains {
		if dispatch.DrainParentConvoyID(drain) == convoyID {
			return true, nil
		}
	}
	return false, nil
}

// skipDoneWorkflow closes rootID and every open/in_progress step under it
// with gc.outcome=skipped so pool demand and continuation claims drop.
func skipDoneWorkflow(store beads.Store, rootID string) error {
	return retireWorkflowSubtree(context.Background(), store, rootID, map[string]string{
		beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped,
		"close_reason":              hookSkipDoneWorkflowCloseReason,
	})
}

const hookSkipDoneWorkflowCloseReason = "hook --claim: input convoy work already terminal; nothing to do"

// hookInputDoneWithBdStore is the default InputVerdict seam: workflowInputDone
// over the bd store at dir.
func hookInputDoneWithBdStore(ctx context.Context, dir string, env []string, candidate beads.Bead, identityCandidates []string, prove workflowInputAbsenceProver) (workflowInputVerdict, error) {
	return workflowInputDone(ctx, beads.WorkStore{Store: hookClaimBdStoreContext(ctx, dir, env, "")}, candidate, identityCandidates, prove)
}

func hookClaimWithBdStore(ctx context.Context, dir string, env []string, beadID, assignee string) (beads.Bead, bool, error) {
	store := hookClaimBdStoreContext(ctx, dir, env, assignee)
	return hookClaimThroughStore(beadID, assignee,
		func() (beads.Bead, bool, error) { return store.Claim(beadID) },
		store.Get)
}

// hookClaimReclaimWithBdStore attempts a scoped stale-lease reclaim (ga-7rj87d
// FR1/FR2) via `bd reclaim --id beadID`, inheriting bd's own default staleness
// threshold (NFR3) rather than passing --older-than. No assignee: a reclaim only
// reverts a stale bead to ready, it never assigns -- the caller retries a normal
// Claim to actually take it.
func hookClaimReclaimWithBdStore(ctx context.Context, dir string, env []string, beadID string) (bool, string, error) {
	store := hookClaimBdStoreContext(ctx, dir, env, "")
	return store.ReclaimStale(beadID)
}

// hookClaimThroughStore is the post-mutation classification shared by every
// store a claim can run against: the work-directory bd context here, and the
// relocated class binding in claim_class_route.go.
//
// It is factored out rather than duplicated because the classification IS the
// contract the caller reads — a lost race must be reported as a rejection and
// not as an error, a stale projection must not be treated as ours, a failed
// canonical readback must be surfaced with ok=true so the caller stops instead
// of draining, and a failed write is settled from the bead's own row, because
// a write whose answer was lost may still have landed (settleFailedHookClaim).
// Two copies of that would be two chances to disagree, and the paths that
// disagree about ownership are this program's recurring bug class.
//
// claim and get are the store's own operations: the bd context's Claim takes the
// assignee implicitly (BEADS_ACTOR in the subprocess env) while the class
// binding's takes it explicitly, so the caller binds them and this function
// never has to know which shape it is holding.
func hookClaimThroughStore(beadID, assignee string, claim func() (beads.Bead, bool, error), get func(string) (beads.Bead, error)) (beads.Bead, bool, error) {
	claimed, ok, err := claim()
	if err != nil {
		// A failed write is not proof the claim failed: settle it from the
		// bead's own row (claim_unknown_outcome.go).
		return settleFailedHookClaim(beadID, assignee, err, get)
	}
	if !ok {
		// Claim conflict: re-read the bead so the caller can surface who won
		// the race in the bead.claim_rejected event (ADR-0009). Best-effort —
		// a read error degrades to a silent no-op (empty bead, no event).
		current, getErr := get(beadID)
		if getErr != nil {
			return beads.Bead{}, false, nil
		}
		return current, false, nil
	}
	if !hookClaimHasIdentity(claimed.Assignee, []string{assignee}) {
		// The store reported a successful mutation but the bead is owned by
		// another claimant (stale projection / lost race). Return it as a
		// non-claim so the caller can report the rejection rather than treat it
		// as ours.
		return claimed, false, nil
	}
	canonical, err := get(beadID)
	if err != nil {
		return claimed, true, fmt.Errorf("reloading claimed bead %q: %w", beadID, err)
	}
	if !hookClaimHasIdentity(canonical.Assignee, []string{assignee}) {
		return canonical, false, nil
	}
	return canonical, true, nil
}

// stampHookClaimIdentity records the claiming worker's execution identity on the
// claimed bead in ONE metadata write: gc.work_branch (the durable handle from the
// bead to its work that the close gate later reads, ADR-0009) plus the durable
// session back-reference gc.session_id / gc.session_name (#2843) so the dashboard
// run-detail can resolve which session executed a pool step after the transient
// Assignee is cleared on close, plus gc.claimed_at (OBS-001), the write-once claim
// timestamp that feeds the created→claimed and claimed→started latency-watch
// transitions. graphroute leaves pool steps unbound at route time, deferring the
// session binding to this claim (graphroute.go:200-203).
//
// The patch is compare-and-skipped against the bead's current metadata and the
// write is issued only when at least one key actually changes: this runs again on
// every hook tick via the existing_assignment / ready_assignment adoption paths, so
// an unconditional write would emit a bead.updated per tick per in-progress bead
// (the cache-reconcile flood class). gc.claimed_at is the one key in this patch
// that cannot use "differs from current → overwrite" — time.Now() differs from any
// stored value on every tick by construction, so it would defeat the compare-and-
// skip guard by itself. hookClaimIdentityPatch instead treats it as write-once:
// stamped only when absent, never touched again once set. Best-effort: a missing
// repo, detached HEAD, absent session, or write error never blocks the claim.
func stampHookClaimIdentity(bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) (beads.Bead, bool) {
	patch := hookClaimIdentityPatch(bead, opts, ops, dir)
	sessionID := hookClaimSessionID(opts.Env)
	needsLifecycleIdentity := sessionID != "" && !beadmeta.IsControlKind(strings.TrimSpace(bead.Metadata[beadmeta.KindMetadataKey]))
	if len(patch) == 0 {
		return bead, needsLifecycleIdentity && strings.EqualFold(strings.TrimSpace(bead.Status), "in_progress") &&
			strings.TrimSpace(bead.Metadata[beadmeta.SessionIDMetadataKey]) == sessionID
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
	defer cancel()
	if err := ops.StampWorkMeta(ctx, dir, opts.Env, bead.ID, opts.Assignee, patch); err != nil {
		fmt.Fprintf(stderr, "gc hook --claim: stamping execution identity on %s: %v\n", bead.ID, err) //nolint:errcheck
		return beads.Bead{}, false
	}
	if !needsLifecycleIdentity {
		return beads.Bead{}, false
	}
	readback, err := ops.ReadWorkMeta(ctx, dir, opts.Env, bead.ID, opts.Assignee)
	if err != nil {
		fmt.Fprintf(stderr, "gc hook --claim: reading stamped execution identity on %s: %v\n", bead.ID, err) //nolint:errcheck
		return beads.Bead{}, false
	}
	if !strings.EqualFold(strings.TrimSpace(readback.Status), "in_progress") ||
		strings.TrimSpace(readback.Metadata[beadmeta.SessionIDMetadataKey]) != sessionID {
		return beads.Bead{}, false
	}
	return readback, true
}

// hookClaimLifecycleCandidate reports whether a bead can be a session-owned
// graph step whose started fact is safe to reconcile. EmitLifecycle performs the
// authoritative graph-root validation; this cheaper gate avoids opening the
// graph-store path for ordinary hook work.
func hookClaimLifecycleCandidate(bead beads.Bead, opts hookClaimOptions) bool {
	sessionID := hookClaimSessionID(opts.Env)
	if sessionID == "" ||
		!strings.EqualFold(strings.TrimSpace(bead.Status), "in_progress") ||
		beadmeta.IsControlKind(strings.TrimSpace(bead.Metadata[beadmeta.KindMetadataKey])) ||
		strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey]) == "" ||
		strings.TrimSpace(bead.Metadata[beadmeta.StepIDMetadataKey]) == "" ||
		strings.TrimSpace(bead.Metadata[beadmeta.SessionIDMetadataKey]) != sessionID {
		return false
	}
	if sessionName := hookClaimSessionName(opts.Env); sessionName != "" &&
		strings.TrimSpace(bead.Metadata[beadmeta.SessionNameMetadataKey]) != sessionName {
		return false
	}
	return true
}

// hookClaimIdentityPatch builds the compare-and-skipped claim-time metadata patch.
// It carries gc.work_branch when the worktree resolves a branch that differs from
// the bead's, and the session back-reference gc.session_id / gc.session_name when
// this is a session-run claim (GC_SESSION_ID present) of a non-control bead and the
// values differ. Session identity is stamped even when the branch is empty — a
// session with no worktree still needs its back-reference — but never on control
// beads, which stay session-free by graphroute's design
// (ApplyGraphControlRouteBinding), even when a control-dispatcher session claims one
// through this same hook path.
//
// It also carries gc.work_dir, but only for a bead that records no checkout under
// either key and only from the claiming session's own checkout, which is the one
// case where the bead has named no workspace for the branch to come from. A bead
// that records a checkout keeps it, even an unusable one, because overwriting the
// canonical key while the legacy key disagrees is a state the patch must not
// create: worktreeSpecForBead refuses it outright whenever the bead carries
// ownership evidence.
//
// gc.claimed_at (OBS-001) is differently shaped from all of those: it is
// WRITE-ONCE, stamped only when absent from the bead's current metadata and never
// touched again. A naive claimed_at = now() would differ from
// the stored value on every tick by construction and defeat the compare-and-skip
// protection the rest of this function relies on (see stampHookClaimIdentity's doc
// comment on the flood-class risk). It is also unconditional across control and
// non-control beads alike: a claim timestamp answers "when was this claimed",
// which is meaningful regardless of session identity, so it is not gated on
// IsControlKind, GC_SESSION_ID, or a resolvable worktree branch the way the other
// keys are.
//
// An empty result means every key is already current, so the caller issues no
// write.
func hookClaimIdentityPatch(bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string) map[string]string {
	patch := map[string]string{}
	sessionID := hookClaimSessionID(opts.Env)
	isControl := beadmeta.IsControlKind(strings.TrimSpace(bead.Metadata[beadmeta.KindMetadataKey]))

	storeHead := hookClaimResolveStoreHead(dir)
	trees := hookClaimWorkerTrees(bead, storeHead)
	// A pool-routed bead records no checkout at all, so fall back to the checkout
	// of the claiming session (gc-2n4c). Only as a fallback: a recorded value is
	// the declared intent of the bead and the tree the close gate resolves from,
	// while the session dir is at best the same tree reached another way. The seam
	// is nil when a test constructs hookClaimOps directly instead of going through
	// applyDefaults; like every other identity source here, an unavailable one
	// stamps nothing rather than guessing a path. The store-dir refusal applies
	// here too: a rig-scoped session can legitimately be running IN the shared rig
	// checkout, and that tree is no more the workspace of this bead than it was
	// when the branch was read from it directly.
	//
	// The precondition is hookClaimRecordsNoWorkDir, NOT an empty dirs: those are
	// different states and only the first one is this fallback's case. A bead whose
	// recorded checkouts were all EXCLUDED as the store also yields an empty dirs,
	// and stamping the session dir there would write a canonical gc.work_dir while
	// the legacy key keeps the store path. worktreeSpecForBead
	// (pool_desired_state.go) treats a canonical/legacy disagreement as a hard
	// error when the bead carries ownership evidence, so that write would starve
	// such a bead of a session rather than help it, and it is still a state this
	// patch must not create for any bead;
	// workDirStampWouldClobberEvidence (pool_slot_workdir.go) refuses the same
	// manufactured conflict on the reconciler side for the same reason. A bead that
	// recorded the store under both keys is therefore left alone: it is stamped with
	// no branch, which is the honest outcome, not repointed at a tree it never named.
	//
	// The partial-evidence guard applies here for the same ga-ryeij1.1 Decision (b)
	// reason the branch stamp below carries it: worktreeSpecForBead returns early on
	// an empty path, so INTRODUCING a path is what first exposes a half-published
	// bead to its missing-key error. A bead carrying some but not all of the eight
	// ownership keys would go from spawning unmanaged to being starved outright.
	if hookClaimRecordsNoWorkDir(bead) && sessionID != "" && !isControl &&
		hookClaimWorktreeEvidenceIsWholeOrAbsent(bead) && ops.ResolveSessionWorkDir != nil {
		if sessionDir := strings.TrimSpace(ops.ResolveSessionWorkDir(sessionID)); sessionDir != "" {
			if tree, admitted := storeHead.Admit(sessionDir); admitted {
				patch[beadmeta.WorkDirMetadataKey] = sessionDir
				trees = []hookClaimWorkTree{tree}
			}
		}
	}
	if branch := hookClaimWorkerBranch(trees, ops.ResolveWorkBranch); branch != "" &&
		strings.TrimSpace(bead.Metadata[beadmeta.WorkBranchMetadataKey]) != branch &&
		hookClaimWorktreeEvidenceIsWholeOrAbsent(bead) {
		patch[beadmeta.WorkBranchMetadataKey] = branch
	}
	if sessionID != "" && !isControl {
		if strings.TrimSpace(bead.Metadata[beadmeta.SessionIDMetadataKey]) != sessionID {
			patch[beadmeta.SessionIDMetadataKey] = sessionID
		}
		if sessionName := hookClaimSessionName(opts.Env); sessionName != "" &&
			strings.TrimSpace(bead.Metadata[beadmeta.SessionNameMetadataKey]) != sessionName {
			patch[beadmeta.SessionNameMetadataKey] = sessionName
		}
	}
	if strings.TrimSpace(bead.Metadata[beadmeta.ClaimedAtMetadataKey]) == "" {
		patch[beadmeta.ClaimedAtMetadataKey] = time.Now().UTC().Format(time.RFC3339)
	}
	return patch
}

// hookClaimRecordsNoWorkDir reports whether bead names no work checkout at all,
// under either the canonical or the legacy key. This is deliberately the RAW
// question, asked before the store-dir exclusion: a bead that recorded the store
// HAS named a checkout, it just named an unusable one, and the session fallback
// must not treat the two cases alike. Stamping a canonical value over a legacy
// one that disagrees manufactures the conflict worktreeSpecForBead fails closed
// on.
func hookClaimRecordsNoWorkDir(bead beads.Bead) bool {
	for _, key := range []string{beadmeta.WorkDirMetadataKey, beadmeta.LegacyWorkDirMetadataKey} {
		if strings.TrimSpace(bead.Metadata[key]) != "" {
			return false
		}
	}
	return true
}

// hookClaimProbe is what came back from one git query on the claim path. The
// distinction that matters is not success versus failure but ANSWERED versus NOT
// ASKED: git reporting that a directory holds no repository is information the
// exclusion can act on, while a query that never completed is not, and reading the
// second as the first admits the shared checkout whenever a probe times out or git
// cannot be run.
type hookClaimProbe int

const (
	// hookClaimProbeAnswered means git ran and returned a value.
	hookClaimProbeAnswered hookClaimProbe = iota
	// hookClaimProbeAbsent means git ran and reported there is nothing here, which
	// for repository discovery means no repository covers the directory.
	hookClaimProbeAbsent
	// hookClaimProbeUnavailable means the query did not complete, so nothing was
	// learned either way.
	hookClaimProbeUnavailable
)

// hookClaimStoreHead identifies the repository whose HEAD the store checkout would
// answer a branch read with. It is resolved once per claim so a candidate list does
// not re-probe the store for every entry.
//
// The branch is read by running git inside a candidate, and git answers that read
// from the repository it discovers, not from the candidate's own path. So the
// question the exclusion has to ask is whether the candidate would be answered by
// the STORE's repository. Every earlier shape of this filter asked something about
// paths instead, and each one left a different way in: a symlinked, relative or
// bind-mounted spelling of the store; a ".." folded across a symlink, which Clean
// resolves wrongly; a plain subdirectory of the checkout, which is a different
// directory by device and inode and still answers with the checkout's branch; and
// the checkout's own .git directory, which is not under its worktree at all.
// hookClaimWorkTree is a checkout a branch can be stamped from, together with the
// repository that answered for it. The pair travels as one value because the two
// halves have to be the same observation: the exclusion is decided against RepoDir,
// and resolving the path a second time at the branch read would let the path be
// repointed in between and stamp a branch out of a repository the exclusion never
// saw. RepoDir is empty when nothing identified the tree's repository, and a tree
// with no repository yields no branch.
type hookClaimWorkTree struct {
	Dir     string
	RepoDir string
}

type hookClaimStoreHead struct {
	dir string
	// repoDir is the absolute git directory the store resolves to, and probe says
	// whether the query that produced it actually answered.
	repoDir string
	probe   hookClaimProbe
}

// hookClaimResolveStoreHead probes storeDir once and returns its identity.
func hookClaimResolveStoreHead(storeDir string) hookClaimStoreHead {
	store := strings.TrimSpace(storeDir)
	head := hookClaimStoreHead{dir: store, probe: hookClaimProbeAbsent}
	if store == "" {
		return head
	}
	head.repoDir, head.probe = hookClaimHeadRepoDir(store)
	return head
}

// Covers reports whether candidate's branch would be read out of the store's
// repository, which makes it useless as evidence of where this bead's work happened.
func (s hookClaimStoreHead) Covers(candidate string) bool {
	_, admitted := s.Admit(candidate)
	return !admitted
}

// Admit resolves candidate to the work tree a branch can be read from, and reports
// whether it is admissible as evidence of this bead's work. A candidate the store
// covers is refused; an admitted one carries the repository that answered for it, so
// the branch read later happens against the identity this decision was made
// against rather than against a path that is resolved a second time.
func (s hookClaimStoreHead) Admit(candidate string) (hookClaimWorkTree, bool) {
	cand := strings.TrimSpace(candidate)
	if cand == "" {
		return hookClaimWorkTree{}, false
	}
	if s.dir == "" {
		// No store was named, so there is nothing to exclude. The candidate still
		// has to be identified, because the branch is read from the repository that
		// answers for it rather than from the path a second time.
		repo, probe := hookClaimHeadRepoDir(cand)
		if probe != hookClaimProbeAnswered {
			return hookClaimWorkTree{Dir: cand}, true
		}
		return hookClaimWorkTree{Dir: cand, RepoDir: repo}, true
	}

	// Two names that clean alike are the same path, which settles the case without
	// running anything, and settles it for a recorded path that no longer exists
	// where git can answer nothing at all. It holds only when neither name folds a
	// "..": filepath.Clean removes a ".." by folding the element before it away,
	// which names the same directory only when that element is not a symlink, so
	// "<root>/link/../shared" cleans to "<root>/shared" while actually naming
	// whatever sits beside the link's target.
	foldsDotDot := hookClaimPathFoldsDotDot(cand) || hookClaimPathFoldsDotDot(s.dir)
	if !foldsDotDot && filepath.Clean(cand) == filepath.Clean(s.dir) {
		return hookClaimWorkTree{}, false
	}

	candRepo, candProbe := hookClaimHeadRepoDir(cand)
	switch candProbe {
	case hookClaimProbeAbsent:
		// git ran and reported that no repository covers this candidate. Usually
		// there is nothing to exclude, because the branch read is the same discovery
		// and will find none either.
		//
		// Usually, not always: git declines some questions with the same exit status
		// it uses for "no repository here". A shared checkout owned by another user
		// is refused for dubious ownership, an unreadable config is fatal, and in
		// both cases the store IS a repository that the claiming session simply
		// cannot ask about. Refusing a candidate that lies inside the store's own
		// directory covers that, and it is the one comparison that needs no
		// cooperation from git. It is a refusal only: a directory that answers for
		// itself never reaches here, so a nested independent checkout and a linked
		// worktree keep their own identity.
		//
		// Both halves of that refusal have to be positive, because this arm ADMITS on
		// its own judgement and a stamp it hands out is never checked again. A store
		// whose own repository was never identified clears nothing: there is no
		// identity to compare against, and a candidate reached from outside the store
		// directory can still name the store's repository through a .git file or an
		// administrative directory, which no comparison of paths can see. And
		// containment has to be SHOWN, not merely not-disproved, so every name this
		// cannot decide is refused rather than stamped.
		if s.probe != hookClaimProbeAnswered && hookClaimDirLooksLikeRepo(s.dir) {
			return hookClaimWorkTree{}, false
		}
		if !hookClaimPathOutside(cand, s.dir) {
			return hookClaimWorkTree{}, false
		}
		return hookClaimWorkTree{Dir: cand}, true
	case hookClaimProbeUnavailable:
		// The question could not be asked, so which repository answers for this
		// candidate is unknown while a later branch read may still succeed. Refuse
		// it. The premise of this change is that the store's branch is worse than no
		// branch, and that ordering has to hold when the answer is unknown, not only
		// when it is known.
		return hookClaimWorkTree{}, false
	}
	if s.probe != hookClaimProbeAnswered {
		// The store's own repository was never identified, so there is nothing to
		// compare the candidate against, and the same ordering applies. A store that
		// genuinely holds no repository hands out no branch, so this costs only the
		// claim-time convenience stamp; the closer still supplies the branch with its
		// own metadata.
		return hookClaimWorkTree{}, false
	}
	if hookClaimSameDir(candRepo, s.repoDir) {
		return hookClaimWorkTree{}, false
	}
	return hookClaimWorkTree{Dir: cand, RepoDir: candRepo}, true
}

// hookClaimDirLooksLikeRepo reports whether dir carries a repository on disk, asked
// without git. It separates the two readings that share one exit status: a directory
// that holds no repository at all, and a repository git declined to answer for.
//
// Only the second one is dangerous. When the store holds a repository that refused to
// identify itself -- another user owns it, or its config is unreadable -- then every
// candidate reaching that same repository refuses identically, whether it sits inside
// the store directory or outside it behind a .git file or an administrative path, and
// no comparison of paths separates them. Nothing can be cleared in that state. When
// the store holds no repository, there is no branch to leak and the path comparison
// is the whole question.
//
// A worktree carries .git as a directory or as a file; a bare repository carries HEAD
// beside objects/.
func hookClaimDirLooksLikeRepo(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, "objects"))
	return err == nil && info.IsDir()
}

// hookClaimPathOutside reports whether child can be SHOWN to name a directory that
// is neither parent nor inside it. Symlinks are resolved on both sides so an aliased
// spelling is compared as the directory it reaches; a name whose leaf no longer exists
// -- a recorded path that was removed -- resolves its nearest existing ancestor and
// re-appends the missing tail. Only a name that cannot be resolved at all (a symlink
// loop, a permission failure) is compared by its cleaned name instead.
//
// Every reading it cannot establish is false, because the caller admits on true. A
// relative name is refused because it means nothing without the process directory it
// was written against, and two names resolved against different directories compare
// as unrelated, which would read as "outside". A name that folds a ".." is refused
// because Clean's output does not name the same directory once a symlink precedes
// the "..", so its comparison would be about a path nobody can reach.
func hookClaimPathOutside(child, parent string) bool {
	if !filepath.IsAbs(child) || !filepath.IsAbs(parent) {
		return false
	}
	if hookClaimPathFoldsDotDot(child) || hookClaimPathFoldsDotDot(parent) {
		return false
	}
	childPath, parentPath := pathutil.NormalizePathForCompare(child), pathutil.NormalizePathForCompare(parent)
	if childPath == parentPath {
		return false
	}
	rel, err := filepath.Rel(parentPath, childPath)
	if err != nil {
		return false
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// hookClaimHeadRepoDir returns the absolute git directory whose HEAD a branch read
// inside dir would report, with the probe outcome that produced it.
//
// This is hookResolveWorkBranch's own repository discovery asked directly. git
// climbs to a repository from any depth, resolves symlinked and bind-mounted
// spellings on the way, gives a LINKED worktree its own directory under the main
// repository's worktrees/ (so a per-bead worktree cut from the rig checkout keeps
// its own identity, which this fork depends on), and resolves a .git directory, or
// anything inside one, to the repository it belongs to. A bare repository resolves
// to itself and does report a branch, which is why the question is about the
// repository rather than about the worktree: a worktree comparison misses both the
// bare case and the .git directory, neither of which is under any worktree.
func hookClaimHeadRepoDir(dir string) (string, hookClaimProbe) {
	return hookClaimRunGit(dir, "rev-parse", "--absolute-git-dir")
}

// hookClaimGitProbeTimeout bounds each git query the claim path runs. Repository
// discovery reads the filesystem and can block on an unresponsive mount, and no
// caller deadline covers it: the claim's delivery window is checked before the
// identity patch is built, and the metadata-write timeout is created after it. It
// does not bound the claim as a whole, only each query.
const hookClaimGitProbeTimeout = 5 * time.Second

// hookClaimRunGit runs one git query in dir and returns its single-line output.
//
// Both the branch read and the repository probe go through here so the two cannot
// drift in the environment they run under or the deadline they respect, and they
// have to agree: the exclusion compares what this answers for a candidate against
// what it answers for the store. git.SanitizedEnv is the reason the environment
// matters. git reads GIT_DIR and GIT_WORK_TREE ahead of its own -C argument, a
// pre-commit hook or nested worktree tooling exports both, and a leaked pair would
// otherwise point every query in this file at the leaking repository.
func hookClaimRunGit(dir string, args ...string) (string, hookClaimProbe) {
	return hookClaimRunGitArgs(append([]string{"-C", dir}, args...))
}

// hookClaimRunGitDirAt runs one git query against the repository at repoDir by name,
// from dir. This is how the branch read reaches the repository the exclusion already
// identified.
//
// Both arguments are load-bearing and they do different jobs. --git-dir pins WHICH
// repository answers, so the read cannot be redirected to a repository the exclusion
// never saw. -C supplies the directory git runs FROM, because a relative path in the
// environment -- GIT_CONFIG_GLOBAL is the one that survives the sanitizer -- is
// resolved against the process directory, and dropping -C silently moved that
// resolution from the checkout being read to whatever directory the claiming process
// happened to sit in. git applies -C first and --git-dir second, so the directory
// never overrides the pin.
func hookClaimRunGitDirAt(dir, repoDir string, args ...string) (string, hookClaimProbe) {
	return hookClaimRunGitArgs(append([]string{"-C", dir, "--git-dir=" + repoDir}, args...))
}

func hookClaimRunGitArgs(args []string) (string, hookClaimProbe) {
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimGitProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = git.SanitizedEnv()
	out, err := cmd.Output()
	return hookClaimClassifyGitOutput(ctx.Err(), err, string(out))
}

// hookClaimClassifyGitOutput decides what one git query actually established, from
// the deadline state, the run error, and the output.
//
// A nonzero EXIT from a git that ran IS an answer for the queries here: "not a git
// repository" and "cannot change to <dir>" both mean no repository covers the
// directory. Exiting is the part that makes it an answer, so the status has to be a
// real exit status: a process killed by a signal also surfaces as an ExitError while
// having established nothing, and so does one the context killed, which is why the
// deadline is checked first and on its own. Anything else, a git that could not be
// started or output that cannot be used, established nothing either.
func hookClaimClassifyGitOutput(ctxErr, runErr error, out string) (string, hookClaimProbe) {
	if ctxErr != nil {
		return "", hookClaimProbeUnavailable
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && exitErr.Exited() {
			return "", hookClaimProbeAbsent
		}
		return "", hookClaimProbeUnavailable
	}
	value := strings.TrimSpace(out)
	if value == "" {
		return "", hookClaimProbeUnavailable
	}
	return value, hookClaimProbeAnswered
}

// hookClaimSameDir reports whether a and b are one directory. Both are git
// directories here, so both normally exist and the kernel settles it through device
// and inode; the name comparison is the answer when one has gone away between
// resolving it and inspecting it.
func hookClaimSameDir(a, b string) bool {
	aInfo, aErr := os.Stat(a)
	bInfo, bErr := os.Stat(b)
	if aErr != nil || bErr != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return os.SameFile(aInfo, bInfo)
}

// hookClaimPathFoldsDotDot reports whether path contains a ".." element, which is
// what makes filepath.Clean's output unusable as evidence of identity: Clean
// removes the element by folding the preceding one away, and the result names the
// same directory only when that preceding element is not a symlink.
func hookClaimPathFoldsDotDot(path string) bool {
	for _, element := range strings.Split(filepath.ToSlash(path), "/") {
		if element == ".." {
			return true
		}
	}
	return false
}

// hookClaimWorkerBranch returns the branch of the first tree in trees that resolves
// to one, or "" when none does. An unusable tree (missing path, no repo, detached
// HEAD) is skipped like any other, so the order of trees is the authority order.
func hookClaimWorkerBranch(trees []hookClaimWorkTree, resolve hookResolveWorkBranchFunc) string {
	if resolve == nil {
		return ""
	}
	for _, tree := range trees {
		if branch := strings.TrimSpace(resolve(tree)); branch != "" {
			return branch
		}
	}
	return ""
}

// hookClaimWorkerTrees returns the checkouts bead records for its own work, most
// authoritative first: the canonical gc.work_dir, then the legacy work_dir.
//
// These are deliberately NOT storeDir, the directory the work query was answered
// from. Store and workspace are independent inputs a federated claim routinely
// disagrees on: for a rig-scoped worker the store is the shared rig checkout, a
// tree the worker never commits to and which sits on whatever branch someone last
// left it on.
//
// The canonical key comes first because it is the one the work-record close gate
// resolves its repo from (work_record_gate.go), so the branch stamped at claim
// time and the branch a commit is validated against at close time name the same
// tree. The legacy key follows because it is not reliably dead data here: this
// fork's provisioner writes gc.work_dir as the per-bead worktree path it INTENDS,
// which may never be created, while work_dir still records the tree the worker
// actually used.
//
// store is passed in only to be EXCLUDED, and that exclusion is the whole reason it
// stays a parameter. It arrives already resolved so the list costs one probe of the
// store rather than one per candidate. Resolving a branch proves a candidate is
// WELL-FORMED, not that it is the right tree: skipping candidates that fail to
// resolve (missing path, detached HEAD, a legacy value written under the old
// artifact-dir semantics) cannot reject a candidate that is a perfectly good repo
// which merely IS the store. That case is not hypothetical -- a bead whose
// gc.work_dir was itself stamped from the shared checkout carries the store path
// under the canonical key, and without this filter the chain resolves it happily
// and re-stamps the shared branch. The refusal compares the REPOSITORY a branch
// read would be answered by rather than the path, so an alias, a plain subdirectory
// and the checkout's own .git directory are all refused with it, while an
// independently nested checkout and a linked worktree cut from the same repository,
// both of which report a branch of their own, are not.
func hookClaimWorkerTrees(bead beads.Bead, store hookClaimStoreHead) []hookClaimWorkTree {
	var trees []hookClaimWorkTree
	for _, key := range []string{beadmeta.WorkDirMetadataKey, beadmeta.LegacyWorkDirMetadataKey} {
		candidate := strings.TrimSpace(bead.Metadata[key])
		if candidate == "" {
			continue
		}
		tree, admitted := store.Admit(candidate)
		if !admitted {
			continue
		}
		if slices.ContainsFunc(trees, func(have hookClaimWorkTree) bool { return have.Dir == tree.Dir }) {
			continue
		}
		trees = append(trees, tree)
	}
	return trees
}

// hookClaimWorktreeEvidenceIsWholeOrAbsent reports whether a bead's other
// eight worktree-ownership keys are either all present or all absent. A claim
// must not be the thing that first introduces a partial (1-7 of 8) ownership
// shape by ambiently stamping gc.work_branch onto a bead that already carries
// some-but-not-all of the other eight keys -- that half-published shape is
// exactly what worktreeSpecForBead hard-errors on (ga-ryeij1.1 Decision b).
// Stamping stays safe at both boundaries: zero of the eight (a legacy or
// not-yet-published bead) or all eight (evidence already complete; this is
// just keeping the branch in sync).
func hookClaimWorktreeEvidenceIsWholeOrAbsent(bead beads.Bead) bool {
	present := 0
	for _, key := range beadmeta.WorktreeOwnershipEvidenceKeys {
		if strings.TrimSpace(bead.Metadata[key]) != "" {
			present++
		}
	}
	return present == 0 || present == len(beadmeta.WorktreeOwnershipEvidenceKeys)
}

// hookClaimManagedWorktreeDir returns the checkout a bead's complete
// managed-worktree evidence names: one agreeing gc.work_dir / work_dir path,
// gc.work_branch, and all eight ownership keys. That is exactly the shape
// worktreeSpecForBead turns into the verified spec the controller starts a
// pool seat inside (verifiedPoolTriggerWorkDir), and the only shape the
// controller places a seat for, so any other shape (no path, a path with no or
// partial evidence, disagreeing spellings) reports false. It is a pure read:
// worktreeSpecForBead is not called because it logs on the legacy shapes,
// which a hook would repeat on every invocation.
func hookClaimManagedWorktreeDir(bead beads.Bead) (string, bool) {
	canonical := strings.TrimSpace(bead.Metadata[beadmeta.WorkDirMetadataKey])
	legacy := strings.TrimSpace(bead.Metadata[beadmeta.LegacyWorkDirMetadataKey])
	if canonical != "" && legacy != "" && canonical != legacy {
		return "", false
	}
	path := canonical
	if path == "" {
		path = legacy
	}
	if path == "" || strings.TrimSpace(bead.Metadata[beadmeta.WorkBranchMetadataKey]) == "" {
		return "", false
	}
	for _, key := range beadmeta.WorktreeOwnershipEvidenceKeys {
		if strings.TrimSpace(bead.Metadata[key]) == "" {
			return "", false
		}
	}
	return path, true
}

// hookPoolSeat is where the controller placed a pool session, read off the
// session row the claim fence verified (hookClaimPoolSeatFor). The zero value
// is no pool seat (a named, manual or session-less claimant, or a row the fence
// did not read) and turns the seat checks off (hookClaimSeatLeaves).
type hookPoolSeat struct {
	// WorkDir is the gc.work_dir the controller started the session in: a
	// bead's verified worktree (poolTriggerMetadata) or the pool's own
	// directory.
	WorkDir string
	// PoolDir is the pool's own configured directory for this session, which
	// the controller routes work bound to no managed worktree under
	// (poolTriggerWorkDir), or "" when it does not resolve.
	PoolDir string
}

// unboundWorkDir returns the directory the controller starts a session of
// this seat's pool in for candidate, work bound to no managed worktree:
// PoolDir, routed by the bead's pack and workspace as the controller routes
// its demand (poolWorkDirUnder). It is "" when PoolDir is.
func (s hookPoolSeat) unboundWorkDir(candidate beads.Bead) string {
	poolDir := strings.TrimSpace(s.PoolDir)
	if poolDir == "" {
		return ""
	}
	return poolWorkDirUnder(poolDir, SessionRequest{
		WorkPack:      strings.TrimSpace(candidate.Metadata[beadmeta.PackMetadataKey]),
		WorkWorkspace: strings.TrimSpace(candidate.Metadata[beadmeta.PackWorkspaceMetadataKey]),
	})
}

// hookClaimSeatLeaves reports whether seat leaves candidate to a session the
// controller starts in another directory: the candidate's own managed
// worktree when that is not the seat's (hookClaimWorktreeHeldElsewhere), or the
// pool's own directory when the candidate names no managed worktree and the
// seat runs inside one somewhere else (hookClaimUnboundWorkOutsideSeat). The
// fresh-claim tier, its stderr report and plain `gc hook`'s listing
// (hookVisibility.leavesToAnotherSession) all ask this one predicate, so the
// listing never shows work the claim would leave.
func hookClaimSeatLeaves(candidate beads.Bead, seat hookPoolSeat, seatManaged func() bool) bool {
	return hookClaimWorktreeHeldElsewhere(candidate, seat.WorkDir) || hookClaimUnboundWorkOutsideSeat(candidate, seat, seatManaged)
}

// reportHookClaimLeftToAnotherSession names on stderr each claimable bead the
// fresh-claim tier left to a session in another directory, once, for an
// invocation that then claims nothing from any store (claimHookWorkWithRunner,
// doHookClaim). That is when the skip decided the outcome: work no session is
// started for (its worktree was removed or moved, or the controller refused its
// evidence) otherwise stays ready while every pool session drains no_work
// without a word about it. An invocation that claims stays quiet, as a seat
// skipping its siblings' beads on the way to its own is the normal case. A bead
// two store legs both served is named once.
func reportHookClaimLeftToAnotherSession(left []beads.Bead, seat hookPoolSeat, stderr io.Writer) {
	seatWorkDir := strings.TrimSpace(seat.WorkDir)
	named := make(map[string]bool, len(left))
	for _, bead := range left {
		if named[bead.ID] {
			continue
		}
		named[bead.ID] = true
		if dir, managed := hookClaimManagedWorktreeDir(bead); managed {
			fmt.Fprintf(stderr, "%s: left %s to a session in its managed worktree %s; this session's work dir is %s\n", hookClaimLabel, bead.ID, dir, seatWorkDir) //nolint:errcheck
			continue
		}
		where := "the pool's own directory"
		if dir := seat.unboundWorkDir(bead); dir != "" {
			where += " " + dir
		}
		fmt.Fprintf(stderr, "%s: left %s, which names no managed worktree, to a session in %s; this session's work dir %s is a managed worktree\n", hookClaimLabel, bead.ID, where, seatWorkDir) //nolint:errcheck
	}
}

// hookClaimWorktreeHeldElsewhere reports whether a pool seat started in
// seatWorkDir must leave candidate to another seat because the candidate's
// complete managed-worktree evidence names a different checkout. For every
// such bead it counts as demand, the controller starts a seat inside the
// bead's own verified worktree, so that seat can claim it; a seat anywhere
// else would run the bead's work in the wrong tree and on the wrong branch.
// An empty seatWorkDir (not a pool seat, or a row the fence never read) turns
// the check off.
func hookClaimWorktreeHeldElsewhere(candidate beads.Bead, seatWorkDir string) bool {
	seatWorkDir = strings.TrimSpace(seatWorkDir)
	if seatWorkDir == "" {
		return false
	}
	dir, managed := hookClaimManagedWorktreeDir(candidate)
	return managed && !pathutil.SamePath(dir, seatWorkDir)
}

// hookClaimUnboundWorkOutsideSeat reports whether a pool seat must leave a
// candidate that names no managed worktree because the seat runs inside one
// the controller did not start that work's session in. The controller starts
// a session for such work in the pool's own directory
// (hookPoolSeat.unboundWorkDir), so a seat already there takes it even when
// that directory is, or sits inside, a managed worktree. Any other seat
// leaves it only when it runs in a managed worktree (seatManaged): the
// controller started it in a bead's verified worktree. seatManaged is asked
// only for a candidate whose session the controller starts elsewhere, and an
// empty WorkDir turns the check off.
func hookClaimUnboundWorkOutsideSeat(candidate beads.Bead, seat hookPoolSeat, seatManaged func() bool) bool {
	seatWorkDir := strings.TrimSpace(seat.WorkDir)
	if seatWorkDir == "" {
		return false
	}
	if _, managed := hookClaimManagedWorktreeDir(candidate); managed {
		return false
	}
	if dir := seat.unboundWorkDir(candidate); dir != "" && pathutil.SamePath(dir, seatWorkDir) {
		return false
	}
	return seatManaged()
}

// hookSeatManaged asks probe whether a pool seat's work dir is a managed
// worktree. A probe that could not tell is named on stderr under label and
// answers false, which leaves unbound work claimable, as it was before the
// check. Both doors ask it at most once per listing or claim tier, and only
// when a candidate needs the answer, so a tier whose candidates all name a
// managed worktree, or all route to this seat's own directory, spends no git
// probe on it.
func hookSeatManaged(label, seatWorkDir string, probe func(string) (bool, error), stderr io.Writer) bool {
	seatWorkDir = strings.TrimSpace(seatWorkDir)
	if probe == nil || seatWorkDir == "" {
		return false
	}
	managed, err := probe(seatWorkDir)
	if err != nil {
		fmt.Fprintf(stderr, "%s: could not tell whether work dir %s is a managed worktree: %v; treating it as not managed\n", label, seatWorkDir, err) //nolint:errcheck
		return false
	}
	return managed
}

// hookClaimSeatInManagedWorktree reports whether seatWorkDir is a managed
// worktree: its private git directory holds the provenance a completed
// `gc worktree ensure` published, which worktree.Verify checked before the
// controller started a pool seat there (verifiedPoolTriggerWorkDir), and the
// record names seatWorkDir itself as the worktree's root. The controller only
// starts a seat for bound work at that root, so a directory nested inside a
// managed worktree (a configured work_dir or pack workspace subdirectory)
// shares its git directory but is not one. git finding no repository there, a
// git directory without a record, and a record naming another path establish
// that it is not. A git that timed out or could not run, and a record that
// could not be read or decoded, establish nothing and return an error.
func hookClaimSeatInManagedWorktree(seatWorkDir string) (bool, error) {
	if strings.TrimSpace(seatWorkDir) == "" {
		return false, nil
	}
	gitDir, probe := hookClaimRunGit(seatWorkDir, "rev-parse", "--absolute-git-dir")
	switch probe {
	case hookClaimProbeAbsent:
		return false, nil
	case hookClaimProbeUnavailable:
		return false, fmt.Errorf("git rev-parse --absolute-git-dir gave no answer (timed out after %s, could not run, or printed nothing)", hookClaimGitProbeTimeout)
	}
	provenance, err := worktree.ReadProvenanceAt(gitDir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(provenance.BeadID) != "" && pathutil.SamePath(provenance.Path, seatWorkDir), nil
}

func hookStampWorkMetaWithBdStore(_ context.Context, dir string, env []string, beadID, assignee string, patch map[string]string) error {
	store := hookClaimBdStore(dir, env, assignee)
	return store.Update(beadID, beads.UpdateOpts{Metadata: patch})
}

func hookWorkflowStoreWithBdStore(ctx context.Context, dir string, env []string, _, actor string) beads.Store {
	return hookClaimBdStoreContext(ctx, dir, env, actor)
}

func hookReadClaimedBeadWithBdStore(_ context.Context, dir string, env []string, beadID, assignee string) (beads.Bead, error) {
	return hookClaimBdStore(dir, env, assignee).Get(beadID)
}

// hookConfirmBeadBlockedWithBdStore is the production ConfirmBlocked seam. It
// binds its bd children to ctx — the divergence classifier runs after the drain
// is already written, so its dependency walk must never outlive the deadline that
// caller set.
func hookConfirmBeadBlockedWithBdStore(ctx context.Context, dir string, env []string, beadID, assignee string) (bool, error) {
	return beadHasUnmetPlainBlocksDep(hookClaimBdStoreContext(ctx, dir, env, assignee), beadID)
}

func hookEmitExecutionStepStarted(step beads.Bead, dir string, env []string, assignee string) {
	emitExecutionStepStarted(openCityRecorder(io.Discard), step, dir, env, assignee)
}

// emitExecutionStepStarted is hookEmitExecutionStepStarted recording to rec,
// which it closes.
func emitExecutionStepStarted(rec events.Recorder, step beads.Bead, dir string, env []string, assignee string) {
	if closer, ok := rec.(io.Closer); ok {
		defer closer.Close() //nolint:errcheck // lifecycle events are best-effort
	}
	// The hook's bd context owns both the claimed graph step and its workflow
	// root; EmitLifecycle verifies the root is graph.v2 before recording.
	_ = executionevent.EmitLifecycle(rec, beads.GraphStore{Store: hookClaimBdStore(dir, env, assignee)}, events.ExecutionStepStarted, step, eventActor())
}

// stampHookSessionCurrentClaim records the claimed bead id on the CLAIMING
// SESSION's own bead (beadmeta.CurrentClaimBeadIDMetadataKey), the reverse
// direction from stampHookClaimIdentity's work-bead back-reference.
//
// It exists because a claimed step id is otherwise UNREACHABLE from the step's
// own shell: GC_BEAD_ID is set only in the dispatch condition-script
// environment (internal/convergence/condition.go), and no session shell
// carries a trigger bead id — a demand-spawned session sees only the
// GC_SPAWN_ORIGIN=demand presence marker (sessionDemandSpawnEnv) — so a formula
// step that must close the bead it is running had no way to name it and
// silently skipped its own close — work that did nothing reported green.
// `gc hook current` reads this stamp back and closes that gap.
//
// Unlike the work-bead session back-reference this is stamped for CONTROL beads
// too: that exclusion exists because a control step must stay session-free by
// graphroute's design, which is a statement about the WORK bead's metadata. A
// control-dispatcher session running a control step needs to name its own bead
// exactly as much as any other worker does.
//
// Best-effort: the write is guarded and compare-and-skipped inside
// session.Store.SetCurrentClaim, and a failure is reported on stderr but never
// fails the claim. The loud refusal for a step that cannot name its bead belongs
// at the point of use, not here.
func stampHookSessionCurrentClaim(bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, stderr io.Writer) {
	sessionID := hookClaimSessionID(opts.Env)
	beadID := strings.TrimSpace(bead.ID)
	if sessionID == "" || beadID == "" {
		return
	}
	if err := ops.StampSessionClaim(sessionID, beadID); err != nil {
		fmt.Fprintf(stderr, "gc hook --claim: recording current claim %s on session %s: %v\n", beadID, sessionID, err) //nolint:errcheck
	}
}

// clearHookSessionCurrentClaim removes the session-side current-claim stamp when
// a claim this invocation recorded is being given back, so a released bead is
// never left advertised as the session's current claim. It is the inverse of
// stampHookSessionCurrentClaim and deliberately routes the clear through the same
// ops.StampSessionClaim seam — an empty bead id, which session.Store.SetCurrentClaim
// treats as a clear — so it reaches the SAME relocation-aware session front door the
// stamp used. Clearing through the store-cascade helper instead
// (clearSessionCurrentClaim, sessionFrontDoor(store)) would risk missing a relocated
// session binding the stamp wrote to.
//
// Best-effort with the stamp's own error handling: a failure is reported on stderr
// but changes no exit code, because on this path the compensating action is
// ops.Release and the stamp clear is part of that same rollback surface — the caller
// clears BEFORE releasing so a freed bead is never simultaneously claimable by
// another seat and still named by this session (the ordering session_beads.go's
// cascade already relies on).
func clearHookSessionCurrentClaim(opts hookClaimOptions, ops hookClaimOps, stderr io.Writer) {
	sessionID := hookClaimSessionID(opts.Env)
	if sessionID == "" {
		return
	}
	if err := ops.StampSessionClaim(sessionID, ""); err != nil {
		fmt.Fprintf(stderr, "gc hook --claim: clearing current claim on session %s: %v\n", sessionID, err) //nolint:errcheck
	}
}

// publishHookClaimRunMap publishes the claimed bead's resolved run ID for the
// external proxy correlation path. It deliberately does not decorate the
// session bead: bd's fuzzy ID resolver can redirect a post-claim update to a
// prefix-colliding session if the intended session disappears concurrently.
// The run map is independent, best-effort telemetry and preserves useful
// correlation without issuing that unsafe second store mutation. (The one
// session-bead write the claim does make, stampHookSessionCurrentClaim, goes
// through the session front door's exact-id/session-bead-validated
// SetCurrentClaim, which refuses the fuzzy redirect this comment describes
// rather than risking it.)
func publishHookClaimRunMap(bead beads.Bead, opts hookClaimOptions, ops hookClaimOps, stderr io.Writer) {
	sessionBeadID := hookClaimSessionID(opts.Env)
	if sessionBeadID == "" {
		return
	}
	runID := beadmeta.ResolveRunID(bead.Metadata, bead.ID, sessionBeadID)
	if err := ops.PublishRunMap(runID, bead.ID,
		hookClaimEnvValue(opts.Env, "GC_SESSION_NAME"),
		sessionBeadID,
		hookClaimEnvValue(opts.Env, "BEADS_ACTOR")); err != nil {
		fmt.Fprintf(stderr, "gc hook --claim: publishing run-map for session %s: %v\n", sessionBeadID, err) //nolint:errcheck
	}
}

// hookClaimSessionID returns the session bead id (GC_SESSION_ID) from the claim
// env, the override-sanitized value the rest of the claim path uses; it is empty
// for a non-session run (cmd_hook.go blanks GC_SESSION_ID outside a session).
func hookClaimSessionID(env []string) string {
	return hookClaimEnvValue(env, "GC_SESSION_ID")
}

// hookClaimEnvValue returns the last value of key in the claim env (trimmed),
// the same KEY=VALUE scan the rest of the claim path uses.
func hookClaimEnvValue(env []string, key string) string {
	val := ""
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == key {
			val = v
		}
	}
	return strings.TrimSpace(val)
}

// sanitizeRunMapKey maps a session key to its run-map filename stem: keep
// [A-Za-z0-9._-], replace every other rune with '_'. It is byte-identical to
// the manifold proxy's sanitizeSession (gc-manifold-proxy.go) — the
// cross-process contract: runMapFileName appends ".json" to this stem and the
// proxy opens exactly that name. The stem is intentionally lossy (distinct keys
// such as "a/b" and "a_b" share it), which is safe because the proxy resolves a
// session by a single structured key — the x-manifold-affinity gc session name
// — whose realistic collision surface is nil, not by the wider key set the
// writer also publishes.
func sanitizeRunMapKey(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		default:
			return '_'
		}
	}, s)
}

// runMapFileName is the filename (no directory) a session key publishes under.
// It is the cross-process contract with the manifold proxy: the proxy reads
// sanitizeSession(affinity)+".json" (gc-manifold-proxy.go), so this MUST be
// sanitizeRunMapKey(key)+".json" byte-for-byte or the proxy's ReadFile misses
// and X-Gc-Run-Id is never stamped. The proxy resolves exactly one key per
// request — the x-manifold-affinity header, i.e. the gc session name — so the
// only collision that could clobber run attribution is two live sessions whose
// names sanitize identically, which does not happen for real structured session
// names. A consumer that looks a session up by key MUST apply this identical
// transform.
func runMapFileName(key string) string {
	return sanitizeRunMapKey(key) + ".json"
}

// runMapEntry is the session→run-id mapping payload published per session key.
// It is a cross-process contract: the external manifold proxy decodes the same
// JSON shape and consumes run_id to stamp X-Gc-Run-Id. Keep the field tags
// (run_id/bead_id/ts) in lock-step with that reader (GC_PROXY_RUNMAP_DIR in
// gc-manifold-proxy.go).
type runMapEntry struct {
	RunID  string `json:"run_id"`
	BeadID string `json:"bead_id"`
	TS     int64  `json:"ts"`
}

// runMapProxyDefaultDir is the zero-config run-map directory, kept
// byte-identical to the manifold proxy's own default (gc-manifold-proxy.go's
// runmapDir). The two sides MUST share a directory or the proxy never finds the
// mapping and X-Gc-Run-Id is never stamped. The proxy runs as root and
// provisions this path sticky 0o1777 before any agent cell starts, so a
// non-root worker's os.MkdirAll(0o755) no-ops on it and CreateTemp succeeds
// there; runMapDirSafeToPublish trusts that sticky root-owned handoff. Both
// sides override in lock-step via GC_RUNMAP_DIR / GC_PROXY_RUNMAP_DIR.
const runMapProxyDefaultDir = "/run/gc-manifold-runmap"

// defaultRunMapDir returns the zero-config run-map directory used when
// GC_RUNMAP_DIR is unset. It is the proxy-aligned default: with the proxy
// present the dir already exists sticky 0o1777 and is worker-writable; with no
// proxy present a non-root worker cannot create it, and writeRunMap treats that
// absent, uncreatable default as a silent no-proxy no-op — there is no proxy
// reading the map in that case, so nothing is lost and the hot claim path stays
// quiet. Only an explicit GC_RUNMAP_DIR that cannot be created is surfaced.
func defaultRunMapDir() string {
	return runMapProxyDefaultDir
}

// writeRunMap publishes a session→run-id map file,
// ${GC_RUNMAP_DIR:-<defaultRunMapDir>}/<runMapFileName(session)> =
// {"run_id":...,"bead_id":...,"ts":...}, so an external tool can correlate a
// session's activity to the run it is working. One file is written per distinct
// non-empty session key (the session may be addressed as GC_SESSION_NAME,
// GC_SESSION_ID, or BEADS_ACTOR). Best-effort and atomic (tmp + rename): a
// per-key write failure is skipped and never blocks the claim.
//
// SECURITY CONTRACT — the run-map, and the X-Gc-Run-Id header the manifold proxy
// stamps from it, are UNAUTHENTICATED best-effort telemetry: a spend-correlation
// hint, never an authoritative signal. Downstream systems MUST NOT feed
// X-Gc-Run-Id or the run-map into billing, authorization, audit, or any other
// trust decision. The handoff is a single-fleet-uid, /tmp-style trust domain, so
// a compromised same-uid cell can pre-plant a predictable <session>.json that the
// proxy reads unauthenticated; because every cell shares the uid, neither this
// writer nor reader-side owner authentication can distinguish a forgery from a
// genuine publish (see runMapDirSafeToPublish). It degrades safely — a forged or
// missing mapping only mis-stamps or omits the header and never affects code,
// data, privilege, or routing. Real per-session anti-forgery needs a proxy-side
// nonce or private channel this writer cannot supply alone, tracked in
// ga-zzvsuls. TestRunMapEntryIsUnauthenticatedBestEffortTelemetry pins this.
//
// It returns a non-nil error whenever run attribution is compromised or the
// whole map is dropped, so the caller can surface an otherwise silent symptom:
// an unsafe directory, every attempted per-key publish failing, or a squatted
// target (a symlink or foreign-owned <session>.json the proxy would trust). A
// per-key hiccup that still leaves at least one file published is not reported —
// except a squat, which is surfaced even when other keys published, because the
// squatted session's run attribution is forged.
//
// When GC_RUNMAP_DIR is unset (zero-config default) and the default proxy dir is
// absent and uncreatable by a non-root worker, no proxy is reading the map, so
// publication is a silent no-op rather than a per-claim stderr diagnostic on the
// hottest control-plane operation. Where the platform has no zero-config
// directory (runMapHasZeroConfigDir), an unset GC_RUNMAP_DIR publishes nothing.
func writeRunMap(runID, beadID string, sessionKeys ...string) error {
	dir := strings.TrimSpace(os.Getenv("GC_RUNMAP_DIR"))
	explicit := dir != ""
	if dir == "" {
		if !runMapHasZeroConfigDir() {
			return nil
		}
		dir = defaultRunMapDir()
	}
	return writeRunMapTo(dir, explicit, runID, beadID, sessionKeys...)
}

// writeRunMapTo is writeRunMap with the directory resolution lifted out so both
// the explicit-override and zero-config-default branches are testable. explicit
// is true when the operator set GC_RUNMAP_DIR: only then is an uncreatable dir
// surfaced as an error; a zero-config default that cannot be created means no
// proxy is present and the publish is a silent no-op.
func writeRunMapTo(dir string, explicit bool, runID, beadID string, sessionKeys ...string) error {
	if strings.TrimSpace(runID) == "" {
		return nil
	}
	// Self-provision the dir owned by this session user (0o755). This creates a
	// GC_RUNMAP_DIR override under a writable parent and no-ops on any
	// pre-existing dir — including the default /run/gc-manifold-runmap, which
	// the root proxy provisions sticky 0o1777 before workers run. A world-writable
	// dir is deliberately NOT self-provisioned here — it would let any local user
	// plant a forged <session>.json the proxy would trust — and 0o1777 could not
	// be produced anyway (os.FileMode drops the sticky bit and umask strips
	// other-write, so a self-provisioned dir is 0o755 regardless). The shared
	// multi-uid handoff is the proxy's / systemd-tmpfiles' job.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		// Zero-config default with no proxy present: the default dir does not
		// exist and a non-root worker cannot create it. Nothing reads the map in
		// that case, so stay silent instead of emitting an error-shaped
		// diagnostic on every claim. Surface the failure only when the operator
		// explicitly opted in via GC_RUNMAP_DIR.
		if !explicit {
			return nil
		}
		return fmt.Errorf("creating run-map dir %q: %w", dir, err)
	}
	// MkdirAll no-ops on a pre-existing dir, so gate publish on the resolved
	// dir's safety: a non-sticky group- or other-writable handoff would let any
	// local process forge or clobber run attribution.
	if !runMapDirSafeToPublish(dir) {
		return fmt.Errorf("run-map dir %q %s; refusing to publish (CWE-732)", dir, runMapDirUnsafeReason())
	}
	body, err := json.Marshal(runMapEntry{RunID: runID, BeadID: beadID, TS: time.Now().Unix()})
	if err != nil {
		return fmt.Errorf("marshaling run-map entry: %w", err)
	}
	seen := map[string]bool{}
	// Track publish outcomes so a dropped map or a squatted target is surfaced,
	// not silent: per-key hiccups are best-effort as long as one file lands, but
	// an all-keys-failed run returns its first failure, and a squat (symlink or
	// foreign-owned target) is surfaced even when other keys published.
	var firstErr error
	attempted, published, squats := 0, 0, 0
	for _, k := range sessionKeys {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		attempted++
		ok, squat, err := publishRunMapKey(dir, k, body)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		if squat {
			squats++
		}
		if ok {
			published++
		}
	}
	// Reap dead sessions' entries so a writer-owned dir doesn't leak one stale
	// file per ended session on a long-uptime box (tmpfs clears /run only on
	// reboot). pruneRunMap self-limits — it skips a shared proxy handoff and
	// bounds its scan — so this stays cheap on the claim hot path.
	pruneRunMap(dir, time.Now(), runMapTTL())
	// A squatted proxy-read target forges the session's run attribution, so it is
	// surfaced even when other keys published, never folded into best-effort nil.
	if squats > 0 {
		return firstErr
	}
	if published == 0 && attempted > 0 {
		return firstErr
	}
	return nil
}

// publishRunMapKey atomically publishes body at <dir>/<runMapFileName(key)> via a
// unique temp + rename. It returns published=true only when the file landed, and
// squat=true when the target is a pre-existing symlink or foreign-owned file — a
// run-attribution squat the proxy's ReadFile would trust — which the writer
// refuses rather than following or reporting as best-effort success. In the
// sticky handoff the writer cannot overwrite a foreign file anyway (sticky yields
// EPERM); refusing here turns a would-be silent forgery into a surfaced error.
func publishRunMapKey(dir, key string, body []byte) (published, squat bool, err error) {
	fileName := runMapFileName(key)
	finalPath := filepath.Join(dir, fileName)
	// Lstat (does NOT follow the link) before writing: a pre-planted symlink (the
	// proxy's os.ReadFile would follow it to an attacker-controlled file) or a
	// foreign-owned file at the predictable name is a squat. Refuse it — surfacing
	// a distinct error — rather than renaming over the name and reporting success.
	// This catches the documented pre-plant attack; a squat that races in after
	// this Lstat instead fails the sticky rename below and is reported per-key.
	if li, lerr := os.Lstat(finalPath); lerr == nil {
		if li.Mode()&os.ModeSymlink != 0 || !runMapExistingFileIsOurs(li) {
			return false, true, fmt.Errorf("run-map target for %q (%s) is a symlink or foreign-owned; refusing to publish (possible run-attribution squat)", key, finalPath)
		}
	}
	// Unique temp name (not a predictable "<file>.tmp"): os.CreateTemp opens
	// O_CREATE|O_EXCL on an unpredictable name, so a pre-planted symlink at the
	// temp path can't be followed on write. The "*" expands before the trailing
	// ".tmp", so any leftover still ends in ".tmp" and pruneRunMap reaps it by age.
	f, err := os.CreateTemp(dir, fileName+".*.tmp")
	if err != nil {
		return false, false, fmt.Errorf("creating run-map temp for %q: %w", key, err)
	}
	tmp := f.Name()
	_, werr := f.Write(body)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp)
		if werr != nil {
			return false, false, fmt.Errorf("writing run-map for %q: %w", key, werr)
		}
		return false, false, fmt.Errorf("closing run-map for %q: %w", key, cerr)
	}
	_ = os.Chmod(tmp, 0o644)
	if err := os.Rename(tmp, finalPath); err != nil {
		_ = os.Remove(tmp)
		return false, false, fmt.Errorf("publishing run-map for %q: %w", key, err)
	}
	return true, false, nil
}

// runMapTTL bounds how long a run-map file survives without a refreshing claim
// before pruneRunMap reaps it. The file's mtime is refreshed on every claim, so
// only sessions that have STOPPED claiming go stale; the default is generous
// enough to exceed the longest a live session goes between claims (one
// long-running work bead) so a working session is never pruned out from under
// the proxy. The in-process reap only bounds a writer-owned dir; a shared
// multi-uid proxy handoff is cleaned by its provisioner (systemd-tmpfiles / the
// root proxy / tmpfs reboot), not by pruneRunMap. Overridable via GC_RUNMAP_TTL
// (Go duration).
func runMapTTL() time.Duration {
	if v := strings.TrimSpace(os.Getenv("GC_RUNMAP_TTL")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 48 * time.Hour
}

// runMapPruneScanBudget caps how many directory entries a single claim-path
// prune scans and stats, so the reap cost is bounded regardless of how many
// files sit in the run-map dir. Removing reaped entries frees their slots, so a
// dir holding more than one budget of stale files drains opportunistically over
// consecutive claims rather than stalling any single claim. Sized well above the
// live-session count a single host realistically reaches.
const runMapPruneScanBudget = 256

// runMapFileIsOwnedEntry reports whether the .json file at path is one this
// writer published: it decodes as a runMapEntry carrying a non-empty run_id AND
// bead_id. pruneRunMap uses it so a reap only ever unlinks the writer's own
// <session>.json files. publishHookClaimRunMap always publishes both
// fields (the resolved run id and the claimed bead id are both non-empty), so a
// genuine entry is never mistaken for foreign; an unrelated config.json an
// operator's explicit GC_RUNMAP_DIR happens to share a directory with fails to
// decode or lacks the fields and is left untouched. Published files are written
// atomically (CreateTemp + rename), so the read here always sees a complete old
// or new entry, never a partial write.
func runMapFileIsOwnedEntry(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var entry runMapEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return false
	}
	return strings.TrimSpace(entry.RunID) != "" && strings.TrimSpace(entry.BeadID) != ""
}

// runMapTempOrphanName reports whether name has the shape publishRunMapKey's
// os.CreateTemp produces — "<stem>.json.<random>.tmp" — so a prune reaps only
// this writer's own crash-left temp orphans, never an unrelated cache.tmp an
// explicit GC_RUNMAP_DIR happens to share a directory with. CreateTemp expands
// the "*" in runMapFileName+".*.tmp", so a genuine orphan is the writer's
// "<stem>.json" filename followed by a ".<random>.tmp" suffix.
func runMapTempOrphanName(name string) bool {
	rest, ok := strings.CutSuffix(name, ".tmp")
	if !ok {
		return false
	}
	// Drop the ".<random>" CreateTemp inserted before ".tmp"; what precedes it
	// must be the "<stem>.json" run-map filename the writer built the pattern from.
	i := strings.LastIndex(rest, ".")
	if i < 0 {
		return false
	}
	return strings.HasSuffix(rest[:i], ".json")
}

// pruneRunMap best-effort removes run-map files not refreshed within ttl — the
// files of sessions that have stopped claiming — so a writer-owned dir stays
// bounded by the live session set rather than growing one file per session ever
// seen. It also reaps crash-left temp orphans older than ttl: a live writer's
// temp exists only between CreateTemp and rename, so one that old is a dead-write
// orphan (a process killed mid-publish) the .json-only match used to leak forever.
//
// It reaps ONLY files this writer provably owns, never an unrelated file an
// operator's explicit GC_RUNMAP_DIR happens to share a directory with: a stale
// .json must decode as a runMapEntry with a non-empty run_id and bead_id
// (runMapFileIsOwnedEntry) and a stale .tmp must have the writer's
// "<stem>.json.<rand>.tmp" temp shape (runMapTempOrphanName). Without this an
// owner-only GC_RUNMAP_DIR pointed at a directory that also holds a stale
// config.json or cache.tmp would silently delete it on the claim hot path.
//
// It runs on the claim hot path, so it is deliberately self-limiting: it skips
// the shared group/other-writable proxy handoff entirely (see runMapDirPrunable)
// and, in a writer-owned dir, scans at most runMapPruneScanBudget entries per
// call so a claim's cost never scales with the directory size. Never blocks or
// fails the claim.
func pruneRunMap(dir string, now time.Time, ttl time.Duration) {
	if !runMapDirPrunable(dir) {
		return
	}
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	defer f.Close() //nolint:errcheck // read-only dir handle; close error is irrelevant
	// ReadDir(n>0) returns at most n entries from the directory stream, so the
	// scan+stat cost is capped at the budget rather than the directory size; an
	// empty dir reports io.EOF, which is not a failure.
	entries, err := f.ReadDir(runMapPruneScanBudget)
	if err != nil && !errors.Is(err, io.EOF) {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		isJSON := strings.HasSuffix(name, ".json")
		isTmp := strings.HasSuffix(name, ".tmp")
		if !isJSON && !isTmp {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		// Only stale files are reap candidates: a live session's .json is
		// refreshed on every claim and a live writer's temp exists for
		// microseconds, so neither is ever this old.
		if now.Sub(info.ModTime()) <= ttl {
			continue
		}
		// Reap only the writer's own files. The ownership check is last so the
		// .json read is paid only for the few stale candidates, not every entry.
		path := filepath.Join(dir, name)
		switch {
		case isTmp:
			if !runMapTempOrphanName(name) {
				continue
			}
		case isJSON:
			if !runMapFileIsOwnedEntry(path) {
				continue
			}
		}
		_ = os.Remove(path)
	}
}

// hookClaimSessionName returns the session display name (GC_SESSION_NAME) from the
// claim env — the pool slot's session/tmux name (e.g. "gc__role-mc-xxxxx") — stamped
// onto the work bead as the durable gc.session_name back-reference so the dashboard's
// byName index can resolve the step's session even when the raw id fails the
// resolver's prefix gate. Empty when the env carries no session name.
func hookClaimSessionName(env []string) string {
	sessionName := ""
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == "GC_SESSION_NAME" {
			sessionName = v
		}
	}
	return strings.TrimSpace(sessionName)
}

// hookResolveWorkBranch returns the current git branch of the work tree, or "" when
// no repository was identified for it or HEAD is detached (no meaningful branch to
// stamp).
//
// It reads HEAD out of the repository the tree already resolved to, by name, rather
// than discovering a repository from the path again. The exclusion that admitted
// this tree was decided against that repository; rediscovering it here would be a
// second answer to the same question, and a path repointed between the two answers
// would stamp a branch out of a repository nothing checked.
//
// It shares one runner with the repository probe, which keeps both queries under one
// environment and one deadline.
func hookResolveWorkBranch(tree hookClaimWorkTree) string {
	repoDir := strings.TrimSpace(tree.RepoDir)
	if repoDir == "" {
		return ""
	}
	branch, probe := hookClaimRunGitDirAt(tree.Dir, repoDir, "rev-parse", "--abbrev-ref", "HEAD")
	if probe != hookClaimProbeAnswered || branch == "HEAD" { // unresolvable, or detached
		return ""
	}
	return branch
}

// hookClaimReleaseWithBdStore is the unrouted release: compare-and-swap on the
// assignee through the agent's own work-directory bd context. It is the release
// dual of hookClaimWithBdStore, and claim_class_route.go wraps it for a split
// city so the release reaches the ledger the claim actually landed in.
func hookClaimReleaseWithBdStore(ctx context.Context, dir string, env []string, beadID, assignee string) (bool, error) {
	return hookClaimBdStoreContext(ctx, dir, env, assignee).ReleaseIfCurrent(beadID, assignee)
}

// hookClaimRestampWithBdStore is the unrouted adoption re-stamp: an assignee
// compare-and-set through the agent's own work-directory bd context, actored
// as the new assignee.
func hookClaimRestampWithBdStore(ctx context.Context, dir string, env []string, beadID, fromAssignee, toAssignee string) (bool, error) {
	return hookClaimBdStoreContext(ctx, dir, env, toAssignee).TransferIfCurrent(beadID, fromAssignee, toAssignee)
}

// hookEmitClaimWindowExpired publishes a best-effort
// execution.claim_window_expired event so the fleet reports its own orphaned
// claimers rather than leaving the class invisible.
func hookEmitClaimWindowExpired(expiry hookClaimWindowExpiry) {
	emitClaimWindowExpired(openCityRecorder(io.Discard), expiry)
}

// emitClaimWindowExpired is hookEmitClaimWindowExpired recording to rec, which
// it closes.
func emitClaimWindowExpired(rec events.Recorder, expiry hookClaimWindowExpiry) {
	if closer, ok := rec.(io.Closer); ok {
		defer closer.Close() //nolint:errcheck // lifecycle events are best-effort
	}
	payload, err := json.Marshal(events.ExecutionClaimWindowExpiredPayload{
		BeadID:          expiry.BeadID,
		InvocationAgeMS: expiry.InvocationAge.Milliseconds(),
		ParentAlive:     expiry.ParentAlive,
	})
	if err != nil {
		return
	}
	rec.Record(events.Event{
		Type:    events.ExecutionClaimWindowExpired,
		Actor:   eventActor(),
		Subject: expiry.BeadID,
		Payload: payload,
	})
}

// hookEmitClaimReleased publishes a best-effort bead.claim_released event so an
// unwound claim is observable rather than looking like a claim that never
// happened.
func hookEmitClaimReleased(release hookClaimReleaseRecord) {
	emitClaimReleased(openCityRecorder(io.Discard), release)
}

// emitClaimReleased is hookEmitClaimReleased recording to rec, which it closes.
func emitClaimReleased(rec events.Recorder, release hookClaimReleaseRecord) {
	if closer, ok := rec.(io.Closer); ok {
		defer closer.Close() //nolint:errcheck // lifecycle events are best-effort
	}
	payload, err := json.Marshal(events.BeadClaimReleasedPayload{
		BeadID:   release.BeadID,
		Assignee: release.Assignee,
		Reason:   release.Reason,
	})
	if err != nil {
		return
	}
	rec.Record(events.Event{
		Type:    events.BeadClaimReleased,
		Actor:   release.Assignee,
		Subject: release.BeadID,
		Payload: payload,
	})
}

// hookEmitClaimRejected publishes a best-effort bead.claim_rejected event to the
// city event log so a lost-claim race is observable for eval/audit (ADR-0009).
func hookEmitClaimRejected(beadID, existingClaimant, attemptedClaimant string) {
	emitClaimRejected(openCityRecorder(io.Discard), beadID, existingClaimant, attemptedClaimant)
}

// hookEmitClaimFailed publishes a best-effort bead.claim_failed event for a
// routed candidate this seat skipped because its claim write failed. A `gc hook`
// invocation records to its own city instead (hookCity.claimOps).
func hookEmitClaimFailed(beadID string, opts hookClaimOptions, err error) {
	emitClaimFailedTo(func() events.Recorder { return openCityRecorder(io.Discard) }, beadID, opts, err)
}

// emitClaimFailedTo records claimFailedEvent's event, if there is one, to the
// log open opens, which it closes. The log is opened only when there is
// something to record.
func emitClaimFailedTo(open func() events.Recorder, beadID string, opts hookClaimOptions, err error) {
	evt, ok := claimFailedEvent(beadID, opts, err)
	if !ok {
		return
	}
	rec := open()
	if closer, ok := rec.(io.Closer); ok {
		defer closer.Close() //nolint:errcheck // claim-failure events are best-effort
	}
	rec.Record(evt)
}

// claimFailedEvent is the bead.claim_failed record for one skipped candidate,
// or false when there is nothing to record. Only a seat of a template has
// anything for the claim-loop guard to count, so a hook run outside one
// records nothing. The payload's error is the form the guard compares
// (claimLoopComparable), made here from the whole text; the message keeps the
// server request id for the operator.
func claimFailedEvent(beadID string, opts hookClaimOptions, err error) (events.Event, bool) {
	template := strings.TrimSpace(hookClaimEnvValue(opts.Env, "GC_TEMPLATE"))
	if err == nil || template == "" || strings.TrimSpace(beadID) == "" {
		return events.Event{}, false
	}
	sessionID := hookClaimSessionID(opts.Env)
	text := err.Error()
	var epoch int64
	if opts.StartedFence.HasGen {
		epoch = opts.StartedFence.Gen
	}
	payload, marshalErr := json.Marshal(events.BeadClaimFailedPayload{Template: template, SessionID: sessionID, RuntimeEpoch: epoch, Error: claimLoopComparable(text)})
	if marshalErr != nil {
		return events.Event{}, false
	}
	return events.Event{
		Type:      events.BeadClaimFailed,
		Actor:     opts.Assignee,
		Subject:   beadID,
		SessionID: sessionID,
		Message:   claimLoopErrorText(text),
		Payload:   payload,
	}, true
}

// emitClaimRejected is hookEmitClaimRejected recording to rec, which it closes.
func emitClaimRejected(rec events.Recorder, beadID, existingClaimant, attemptedClaimant string) {
	if closer, ok := rec.(io.Closer); ok {
		defer closer.Close() //nolint:errcheck // lifecycle events are best-effort
	}
	payload, err := json.Marshal(events.BeadClaimRejectedPayload{
		BeadID:            beadID,
		ExistingClaimant:  existingClaimant,
		AttemptedClaimant: attemptedClaimant,
	})
	if err != nil {
		return
	}
	rec.Record(events.Event{
		Type:    events.BeadClaimRejected,
		Actor:   attemptedClaimant,
		Subject: beadID,
		Payload: payload,
	})
}

// hookEmitClaimReclaimedStale publishes a best-effort hook.claim.reclaimed_stale
// event (ga-7rj87d FR5) so a scoped stale-lease recovery is observable to
// mayor/watchers instead of surfacing only as an ordinary fresh claim.
func hookEmitClaimReclaimedStale(beadID, previousOwner, newAssignee string) {
	emitClaimReclaimedStale(openCityRecorder(io.Discard), beadID, previousOwner, newAssignee)
}

// emitClaimReclaimedStale is hookEmitClaimReclaimedStale recording to rec,
// which it closes.
func emitClaimReclaimedStale(rec events.Recorder, beadID, previousOwner, newAssignee string) {
	if closer, ok := rec.(io.Closer); ok {
		defer closer.Close() //nolint:errcheck // lifecycle events are best-effort
	}
	payload, err := json.Marshal(events.HookClaimReclaimedStalePayload{
		BeadID:        beadID,
		PreviousOwner: previousOwner,
		NewAssignee:   newAssignee,
	})
	if err != nil {
		return
	}
	rec.Record(events.Event{
		Type:    events.HookClaimReclaimedStale,
		Actor:   newAssignee,
		Subject: beadID,
		Payload: payload,
	})
}

// hookContinuationNudgeEnqueue is the production EnqueueContinuationNudge
// implementation. It enqueues a queued nudge for the claiming session so the
// pool agent re-enters its hook after claiming the workflow root and propels
// the root → step-1 transition without an external gc session nudge. The city
// path is resolved from the environment so this call is self-contained — the
// same pattern as hookEmitClaimRejected / openCityRecorder. Best-effort: any
// error is swallowed so a nudge-queue failure never blocks the claim, and a
// lane notice the op journal refuses is only warned of on stderr
// (continuationNudgeEnqueueAt).
// ACP sessions: maybeStartNudgePoller is a no-op for acp transport; configure
// daemon.nudge_dispatcher = "supervisor" for reliable queued delivery.
// On a worker site it queues nothing and starts no poller: the box's nudge
// queue is a local file the remote controller never reads, and the claimed
// work is on the ledger either way.
// See writeHookClaimWorkResultForBead for the call site.
func hookContinuationNudgeEnqueue(assignee, rootID string, stderr io.Writer) {
	cityPath, err := resolveCity()
	if err != nil {
		return
	}
	continuationNudgeEnqueueAt(cityPath, assignee, rootID, stderr)
}

// hookClaimContinuationPrincipal is the principal of a hook-claim
// continuation notice on the conversation lane; its label is
// hook-claim-continuation.
const hookClaimContinuationPrincipal = "gc:hook-claim-continuation"

// hookClaimContinuationText is the continuation notice's text.
const hookClaimContinuationText = "Work slung. Check your hook."

// continuationNudgeEnqueueAt is hookContinuationNudgeEnqueue for an
// already-resolved city. When [ops] authoritative lists message, the nudge
// routes by the CLI's lane rules (routeCLILaneNotice): a session a lane
// serves gets one lane notice from gc:hook-claim-continuation per claim,
// under a minted key with the root as its causation, scoped to the session's
// generation and delivered only while it runs (live_only), as the queue item
// was. A notice the lane refuses, and a nudge store or session provider that
// does not open, are warned of on stderr, and nothing is queued; a session
// with no row, or one no lane serves, takes the queue path.
func continuationNudgeEnqueueAt(cityPath, assignee, rootID string, stderr io.Writer) {
	if onWorkerSite(cityPath) {
		return
	}
	// Load cfg so maybeStartNudgePoller can skip the sidecar when the city
	// uses daemon.nudge_dispatcher = "supervisor". A nil cfg (load error)
	// falls through to legacy mode with no behavior change.
	cfg, _ := loadCityConfig(cityPath, io.Discard)
	target := nudgeTarget{
		cityPath:    cityPath,
		sessionName: assignee,
		cfg:         cfg,
	}
	// The assignee is the claim identity (hookClaimAssigneeIdentity picks the
	// first of alias, session ID, agent, resolved agent name, and session
	// name), not necessarily the runtime session name. Resolve it to the
	// session bead without materializing named sessions so the poller gets the
	// real runtime session name and transport, and the fence ties the item to
	// this session's generation; delivery may re-fence it to a replacement
	// occupant of the same seat. Best-effort: if the store is unavailable or
	// the assignee does not resolve, fall back to a session-name fence lookup.
	// Close only the handle this call opened, never the nudges-class store
	// (see openOwnedNudgeBeadStore), and read session beads from the session
	// class, not the nudges class.
	store, opened := openOwnedNudgeBeadStore(cityPath)
	var sessStore beads.Store
	if opened != nil {
		defer closeBeadStoreHandle(opened) //nolint:errcheck
		sessStore = cliSessionStore(opened, cfg, cityPath)
		if id, err := resolveSessionIDWithConfig(cityPath, cfg, sessStore, assignee); err == nil {
			if info, err := sessionFrontDoor(sessStore).Get(id); err == nil {
				target = resolveNudgeTargetFromSessionInfo(cityPath, cfg, info)
			}
		}
		if target.sessionID == "" {
			target = withNudgeTargetFence(sessStore, target)
		}
	}
	if rootID != "" && (cliLaneMessageListed(cfg) || cliLaneExecutesMessage(cfg, sessStore)) {
		// A lane that may serve the session takes the notice or refuses it;
		// only a session no lane serves takes the queue path below.
		if continuationLaneNoticeIn(cityPath, cfg, target, opened, rootID, stderr) {
			return
		}
	}
	// The assignee is the right queue key: delivery
	// (queuedNudgeClaimableForTarget and the supervisor dispatcher) matches
	// item.Agent against nudgeTarget.queueKeys, which carries the alias,
	// session ID, agent identity, and session name for the session.
	item := newQueuedNudgeWithOptions(assignee, hookClaimContinuationText, "hook-claim-continuation", time.Now(), queuedNudgeOptionsFromTarget(target))
	if err := enqueueQueuedNudgeWithStore(cityPath, store, item); err != nil {
		return
	}
	maybeStartNudgePoller(target)
	_ = pokeController(cityPath)
}

// continuationLaneNoticeIn is continuationLaneNotice under the city's session
// provider, and reports whether the lane handled the notice: true once it
// proposed or refused it, the refusal warned of on stderr. city is the
// city's store the claim opened, nil when it did not open. A session
// provider that does not open is a refusal: without it the CLI cannot tell
// whether a lane serves the session (laneServesSession).
func continuationLaneNoticeIn(cityPath string, cfg *config.City, target nudgeTarget, city beads.Store, rootID string, stderr io.Writer) bool {
	sp, err := newSessionProviderForCity(cfg, cityPath)
	if err != nil {
		warnContinuationRefused(stderr, rootID, cliLaneRefusal(fmt.Errorf("opening the session provider: %w", err)))
		return true
	}
	handled, err := continuationLaneNotice(target, city, sp, rootID)
	if err != nil {
		warnContinuationRefused(stderr, rootID, err)
	}
	return handled
}

// warnContinuationRefused warns on stderr that the lane refused rootID's
// continuation nudge for err.
func warnContinuationRefused(stderr io.Writer, rootID string, err error) {
	fmt.Fprintf(stderr, "gc hook --claim: warning: the continuation nudge for %s was not sent: %v\n", rootID, err) //nolint:errcheck // best-effort stderr
}

// continuationLaneNotice proposes the hook-claim continuation for rootID as a
// lane notice to target's session (continuationNudgeEnqueueAt), routed by
// routeCLILaneNotice over city, the city's store: handled false leaves the
// legacy queue path, nothing written; an error is the lane's refusal,
// nothing written either.
func continuationLaneNotice(target nudgeTarget, city beads.Store, sp runtime.Provider, rootID string) (handled bool, err error) {
	prod, err := routeCLILaneNotice(cliLaneNoticeRoute{
		target: target, city: city, sp: sp,
		req:           cliLaneNotice(hookClaimContinuationPrincipal, rootID, hookClaimContinuationText, opjournal.WakeLiveOnly),
		sessionScoped: true,
	})
	return prod.handled, err
}

func hookListContinuationWithBdStore(_ context.Context, dir string, env []string, rootID, group string) ([]beads.Bead, error) {
	store := hookClaimBdStore(dir, env, "")
	return store.List(beads.ListQuery{
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey:        rootID,
			beadmeta.ContinuationGroupMetadataKey: group,
		},
		TierMode: beads.TierBoth,
	})
}

func hookAssignContinuationWithBdStore(_ context.Context, dir string, env []string, beadID, assignee string) error {
	store := hookClaimBdStore(dir, env, assignee)
	return store.Update(beadID, beads.UpdateOpts{Assignee: &assignee})
}

func hookRuntimeDrainAck(stderr io.Writer) error {
	switch cmdRuntimeDrainAck(nil, false, false, io.Discard, stderr) {
	case 0:
		return nil
	case drainAckRefused:
		return errDrainAckRefused
	default:
		return errors.New("runtime drain-ack returned non-zero")
	}
}

// errDrainAckRefused is hookRuntimeDrainAck's error for a v2 drain-ack that
// the session row refused: the incarnation check, which releases nothing, or
// the row CAS after the held-claim release. Neither writes the row ack or the
// env ack.
var errDrainAckRefused = errors.New("runtime drain-ack refused by the session row")

// errHookDrainAckTolerated marks a refused drain-ack the drain may complete
// without (see tolerateDrainAckRefusal).
var errHookDrainAckTolerated = errors.New("runtime drain-ack refused; tolerated")

// tolerateDrainAckRefusal wraps the drain-ack of the stale-session,
// missing-registration and drain-pending drains. Under v2 those are the seats
// whose self-ack the row cannot prove, the seat is exiting either way, and v2
// stops it through its own drain, so a refusal must not fail the hook. Any
// other failure still does.
func tolerateDrainAckRefusal(fn hookDrainAckFunc) hookDrainAckFunc {
	return func(stderr io.Writer) error {
		if err := fn(stderr); !errors.Is(err, errDrainAckRefused) {
			return err
		}
		return errHookDrainAckTolerated
	}
}

func hookClaimBdStore(dir string, env []string, actor string) *beads.BdStore {
	return hookClaimBdStoreContext(context.Background(), dir, env, actor)
}

// hookClaimBdStoreContext is hookClaimBdStore with its bd commands bound to ctx,
// so a best-effort claim-time write cannot outlast the caller's deadline even if
// the underlying bd update stalls.
func hookClaimBdStoreContext(ctx context.Context, dir string, env []string, actor string) *beads.BdStore {
	return beads.NewBdStore(dir, hookClaimCommandRunnerWithEnvContext(ctx, hookClaimEnvMap(env, dir, actor)))
}

// hookClaimEnvMap projects the query environment into the exact environment the
// claim mutation runs in. Because hookClaimCommandRunnerWithEnvContext REPLACES
// the child environment rather than layering onto the parent, whatever this
// returns is all the child bd sees: a nil env yields no BEADS_DIR, leaving the
// child to fall back to cwd discovery. Production never takes that path —
// claimHookWorkWithRunner always supplies the query env or the selected store's
// env — but a caller passing nil gets cwd discovery, not the ambient selector.
func hookClaimEnvMap(env []string, dir string, actor string) map[string]string {
	env = workQueryEnvForDir(env, dir)
	out := make(map[string]string, len(env)+1)
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		out[key] = value
	}
	if strings.TrimSpace(actor) != "" {
		out["BEADS_ACTOR"] = actor
	}
	return out
}

// hookClaimSkip records a work_query element that parsed as JSON but could not
// be unmarshaled into a claim candidate — e.g. a bead a buggy filer wrote with
// a value whose type does not match beads.Bead (a numeric "status", say). The
// scan reports these so the caller can log and skip them instead of failing
// wholesale: one malformed bead must not halt dispatch city-wide.
type hookClaimSkip struct {
	ID  string
	Err error
}

// decodeHookClaimBeads parses work_query output into claim candidates. It is
// resilient to individual malformed beads: the array is split into raw elements
// first, then each is typed-decoded independently, so a single undecodable bead
// is collected into skipped rather than failing the whole scan. A top-level
// value that is not a JSON array still returns an error, preserving the
// "requires JSON work_query output" contract for non-JSON command output.
//
// Non-string *metadata* values are already tolerated one layer down:
// beads.Bead.Metadata is a StringMap that coerces them to their JSON text form,
// so a nested-object or boolean metadata value decodes fine and is never
// skipped. The per-element split guards the batch against type errors OUTSIDE
// metadata (e.g. a numeric "status"), which that coercion does not repair and
// which would otherwise fail the whole-slice unmarshal and drop every bead.
func decodeHookClaimBeads(output string) ([]beads.Bead, []hookClaimSkip, error) {
	output = strings.TrimSpace(output)
	if output == "" {
		return nil, nil, nil
	}
	if !json.Valid([]byte(output)) {
		extracted, ok := firstHookJSONValue(output)
		if !ok {
			return nil, nil, errors.New("output is not JSON")
		}
		output = extracted
	}
	output = normalizeWorkQueryOutput(output)
	// Split into raw elements before typed decoding so one malformed bead
	// cannot fail the whole batch. json.RawMessage accepts any valid JSON
	// value, so the array split never trips on a bead that a direct
	// []beads.Bead unmarshal would reject.
	var raws []json.RawMessage
	if err := json.Unmarshal([]byte(output), &raws); err != nil {
		return nil, nil, err
	}
	candidates := make([]beads.Bead, 0, len(raws))
	var skipped []hookClaimSkip
	for _, raw := range raws {
		var bead beads.Bead
		if err := json.Unmarshal(raw, &bead); err != nil {
			skipped = append(skipped, hookClaimSkip{ID: hookClaimBeadIDForLog(raw), Err: err})
			continue
		}
		candidates = append(candidates, bead)
	}
	return candidates, skipped, nil
}

// hookClaimBeadIDForLog best-effort extracts a bead id from a raw work_query
// element for skip diagnostics. A malformed bead is typically malformed only in
// one field; its id remains a decodable string, so logging it keeps the skip
// actionable (the offending bead can be traced to fix the upstream filer).
// Returns "<unknown>" when even the id cannot be read.
func hookClaimBeadIDForLog(raw json.RawMessage) string {
	var probe struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &probe); err == nil {
		if id := strings.TrimSpace(probe.ID); id != "" {
			return id
		}
	}
	return "<unknown>"
}

func firstHookJSONValue(output string) (string, bool) {
	for idx, r := range output {
		if r != '[' && r != '{' {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(output[idx:]))
		var raw json.RawMessage
		if err := dec.Decode(&raw); err == nil {
			return string(raw), true
		}
	}
	return "", false
}

func hookClaimHasIdentity(assignee string, identities []string) bool {
	assignee = strings.TrimSpace(assignee)
	if assignee == "" {
		return false
	}
	for _, identity := range identities {
		if assignee == strings.TrimSpace(identity) {
			return true
		}
	}
	return false
}

// hookClaimExclusionIdentities returns every identity a bead's
// gc.exclude_claimants is matched against: the session's claim identities, the
// actor its bd mutations run as, and the stable GC_ALIAS and GC_AGENT from the
// query environment, which an exclusion list names.
func hookClaimExclusionIdentities(opts hookClaimOptions) []string {
	identities := append([]string{opts.Assignee, opts.SessionID, opts.RuntimeActor}, opts.IdentityCandidates...)
	return append(identities, hookClaimEnvValue(opts.Env, "GC_ALIAS"), hookClaimEnvValue(opts.Env, "GC_AGENT"))
}

// hookClaimExcludesSession reports whether bead's gc.exclude_claimants names
// this session (beadmeta.ExcludesClaimant).
func hookClaimExcludesSession(bead beads.Bead, opts hookClaimOptions) bool {
	return beadmeta.ExcludesClaimant(bead.Metadata, hookClaimExclusionIdentities(opts)...)
}

// releaseExcludedHookClaim gives back a claim this invocation just won whose
// canonical readback excludes this session, and reports whether the caller may
// go on to the next candidate. The release is the same compare-and-swap on the
// assignee the undelivered-claim unwind uses, so a bead that already changed
// hands is left alone. A failed release returns false: this session then holds
// a bead it must not work, and claiming more on top of it would bury that.
//
// The claim has not been recorded in work_started or reported by an
// execution.step_started yet (both happen when the receipt is written), so
// there is no lifecycle record to compensate. A work_started entry an earlier
// hand-over of the same bead left behind is dropped before the release, as
// the unwinds do: a released claim must never still read as started.
func releaseExcludedHookClaim(claimed beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) bool {
	assignee := strings.TrimSpace(claimed.Assignee)
	if assignee == "" {
		assignee = opts.Assignee
	}
	forgetHookWorkStarted(opts, ops, hookStartedKeyFor(ops, dir, claimed.ID, hookClaimMinted))
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
	defer cancel()
	released, err := ops.Release(ctx, dir, opts.Env, claimed.ID, assignee)
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "gc hook --claim: claimed %s but its canonical %s excludes this session (%s), and releasing it failed: %v (recover with: bd update %s --status open --assignee \"\")\n", //nolint:errcheck
			claimed.ID, beadmeta.ExcludeClaimantsMetadataKey, assignee, err, claimed.ID)
		return false
	case !released:
		fmt.Fprintf(stderr, "gc hook --claim: claimed %s but its canonical %s excludes this session (%s); it was no longer ours to release\n", //nolint:errcheck
			claimed.ID, beadmeta.ExcludeClaimantsMetadataKey, assignee)
	default:
		fmt.Fprintf(stderr, "gc hook --claim: released %s: its canonical %s excludes this session (%s)\n", //nolint:errcheck
			claimed.ID, beadmeta.ExcludeClaimantsMetadataKey, assignee)
	}
	return true
}

// hookRouteIdentitiesEqual reports whether two route/identity strings refer
// to the same qualified agent, tolerating the tmux-safe session-name
// encoding (/ -> --, . -> __) alongside the canonical slash-qualified form.
// gc.routed_to is always written in canonical form, but comparison
// candidates built from a runtime session name (sessionForQuery) are
// dash-encoded, so the two spellings must compare equal. This is the single
// route-spelling matcher shared by the claim path (hookClaimMatchesRoute)
// and the display path (hookCandidateVisible) per ga-1xaqgo.2 - do not fork
// a second one.
//
// This comparison is deliberately case-SENSITIVE: config accepts
// case-differing spellings (e.g. "builder" and "Builder") as two distinct
// agents (ValidateAgents keys on a case-sensitive {dir, binding, name}), so
// folding case here would let one agent match a different agent's route
// (ga-lmy6yj). If a real case-divergent writer is ever proven to exist, fix
// it by normalizing at the write seam where the route is minted, not by
// re-widening this comparator.
//
// This deliberately does NOT collapse the legacy bound-template spelling
// ("dir/binding.name") onto its unbound form ("dir/name"): that migration is
// owned by canonicalizeLegacyBoundUnassignedRoutedWork (build_desired_state.go),
// which rewrites the bead's persisted route as an explicit, auditable step.
// Treating the two spellings as always-already-equal here would let a claim
// bypass that migration instead of triggering it (see
// TestCanonicalizeLegacyBoundUnassignedRoutedWorkCanonicalWorkerClaims).
func hookRouteIdentitiesEqual(a, b string) bool {
	if a == b {
		return true
	}
	return agent.UnsanitizeQualifiedNameFromSession(a) == agent.UnsanitizeQualifiedNameFromSession(b)
}

// workflowRunTargetFallbackEligible reports whether candidate is a
// KindWorkflow root the gc.run_target fallback may apply to. The fallback
// exists so a genuinely root-only (#2763-shape) molecule - whose root IS the
// unit of work, with no compiled children - is claimable via its
// gc.run_target authoring hint. It must not also resurrect a fully-expanded
// root: once compile.go gives a graph.v2 root real child steps, it stamps
// gc.workflow_expanded=true, and that root's only remaining path to
// dependency-readiness is every real child closing while workflow-finalize
// has not yet run and closed it (#5900) - a state the fallback must not
// treat as claimable (WorkflowTopologyKinds document workflow roots as never
// claimable). A candidate without the stamp predates this fix or was never
// expanded, so it keeps the original permissive behavior.
func workflowRunTargetFallbackEligible(candidate beads.Bead) bool {
	kind := strings.TrimSpace(candidate.Metadata[beadmeta.KindMetadataKey])
	if kind != beadmeta.KindWorkflow {
		return false
	}
	return strings.TrimSpace(candidate.Metadata[beadmeta.WorkflowExpandedMetadataKey]) != "true"
}

func hookClaimMatchesRoute(candidate beads.Bead, routeTargets []string) bool {
	if workflowTopologyIsNonExecutable(candidate.Metadata[beadmeta.KindMetadataKey], candidate.Metadata[beadmeta.WorkflowExpandedMetadataKey]) {
		return false
	}
	if len(routeTargets) == 0 {
		return false
	}
	routedTo := strings.TrimSpace(candidate.Metadata[beadmeta.RoutedToMetadataKey])
	runTarget := strings.TrimSpace(candidate.Metadata[beadmeta.RunTargetMetadataKey])
	for _, target := range routeTargets {
		target = strings.TrimSpace(target)
		if target == "" {
			continue
		}
		if hookRouteIdentitiesEqual(routedTo, target) {
			return true
		}
		if routedTo == "" && workflowRunTargetFallbackEligible(candidate) && hookRouteIdentitiesEqual(runTarget, target) {
			return true
		}
	}
	return false
}

// workflowTopologyIsNonExecutable excludes structural latches while preserving
// the legacy root-only workflow whose root is itself the executable work.
// Apply the same gate to demand: refusing a claim alone would leave a permanent
// reason to spawn replacement workers, each of which immediately drains.
func workflowTopologyIsNonExecutable(kind, expanded string) bool {
	kind = strings.TrimSpace(kind)
	if kind == beadmeta.KindWorkflow {
		return strings.TrimSpace(expanded) == "true"
	}
	return slices.Contains(beadmeta.WorkflowTopologyKinds, kind)
}

// hookCandidateVisible reports whether a work_query candidate should be
// shown to this identity at all. An already-assigned candidate is visible
// only when the assignee is one of this session's own identities. An
// unassigned candidate is visible when it carries no route at all (legacy
// and unrouted work is always claimable - the fail-open default the legacy
// workflow-target path depends on) or when its route matches one of
// routeTargets. This is deliberately more permissive than the claim path's
// eligibility check, which additionally requires a positive route match
// even for unrouted work; that stricter rule is correct for claiming but
// would wrongly hide legitimately unrouted display candidates (ga-1xaqgo.2).
func hookCandidateVisible(candidate beads.Bead, identities, routeTargets []string) bool {
	if beadmeta.ExcludesClaimant(candidate.Metadata, identities...) {
		return false
	}
	if assignee := strings.TrimSpace(candidate.Assignee); assignee != "" {
		return hookClaimHasIdentity(assignee, identities)
	}
	if hookClaimRoute(candidate) == "" {
		return true
	}
	return hookClaimMatchesRoute(candidate, routeTargets)
}

func hookClaimRoute(candidate beads.Bead) string {
	if routedTo := strings.TrimSpace(candidate.Metadata[beadmeta.RoutedToMetadataKey]); routedTo != "" {
		return routedTo
	}
	if workflowRunTargetFallbackEligible(candidate) {
		return strings.TrimSpace(candidate.Metadata[beadmeta.RunTargetMetadataKey])
	}
	return ""
}

func hookClaimIdentityCandidates(values ...string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
		if legacy := hookLegacyWorkflowControlName(value); legacy != "" && !seen[legacy] {
			seen[legacy] = true
			out = append(out, legacy)
		}
	}
	return out
}

func hookClaimRouteTargets(values ...string) []string {
	return hookClaimIdentityCandidates(values...)
}

func hookLegacyWorkflowControlName(value string) string {
	value = strings.TrimSpace(value)
	const suffix = "control-dispatcher"
	if !strings.HasSuffix(value, suffix) {
		return ""
	}
	return strings.TrimSuffix(value, suffix) + "workflow-control"
}
