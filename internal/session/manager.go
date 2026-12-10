// Package session manages persistent, resumable chat sessions.
//
// A chat session is a conversation between a human and an agent template
// that can be started, suspended (freeing runtime resources), and resumed
// later. Sessions are backed by beads (type "session") for persistence
// and use runtime.Provider for runtime management.
package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/proctable"
)

// rootIsCityInfrastructure classifies a scanned root before the pre-start
// orphan kill. It is a variable so tests can supply a classification the host
// does not produce under `go test`.
var rootIsCityInfrastructure = proctable.RootIsCityInfrastructure

// State represents the runtime state of a chat session.
type State string

const (
	// StateActive means the conversation has a live runtime session.
	StateActive State = "active"
	// StateAsleep means the session is dormant with no live runtime.
	StateAsleep State = "asleep"
	// StateSuspended means the conversation is paused with no runtime resources.
	StateSuspended State = "suspended"
	// StateStartPending means the controller has reserved a session identity
	// and should start it, but no provider Start call is currently in flight.
	StateStartPending State = "start-pending"
	// StateCreating means the provider Start call is in flight and the runtime
	// process has not yet been confirmed alive. Counts against pool occupancy.
	StateCreating State = "creating"
	// StateFailedCreate means create rollback wrote terminal metadata but the
	// bead status close did not complete. It is eligible for cleanup/replacement.
	StateFailedCreate State = "failed-create"
	// StateDraining means the session is being gracefully stopped (in-flight
	// work completing). The pool routing label has been removed so no new
	// work is routed to this session.
	StateDraining State = "draining"
	// StateDrained marks an acknowledged drain that should remain dormant
	// until an explicit compatible wake reason appears.
	StateDrained State = "drained"
	// StateAwake is equivalent to StateActive. Written by the reconciler's
	// healState when a session transitions from asleep to running.
	StateAwake State = "awake"
	// StateArchived means the session completed its drain and is retained
	// for history. Does NOT count against pool occupancy.
	StateArchived State = "archived"
	// StateQuarantined means the session hit the crash-loop threshold and
	// is temporarily blocked from waking. Counts against pool occupancy.
	StateQuarantined State = "quarantined"
)

// Liveness classifies what the runtime overlay established about an open
// session recorded active: running, not_running (an observed absence) or
// unobserved (the runtime could not tell). The zero value is empty: the
// session's runtime was not checked (it is not recorded active, it is
// closed, or no provider observed it), which is never not_running.
type Liveness string

const (
	// LivenessRunning means the provider vouches for a live runtime.
	LivenessRunning Liveness = "running"
	// LivenessNotRunning means the provider observed the runtime absent.
	LivenessNotRunning Liveness = "not_running"
	// LivenessUnobserved means the provider could not tell: an observation
	// failure, not an observed absence. The state downgrade that accompanies
	// it is a guess, and consumers must fail closed on it.
	LivenessUnobserved Liveness = "unobserved"
)

// BeadType is the bead type for chat sessions.
const BeadType = "session"

// LabelSession is the label applied to all session beads for filtering.
const LabelSession = "gc:session"

// MetadataLastNudgeDeliveredAt is the session-bead metadata key that records
// the wall-clock time of the most recent successful nudge delivery.
const MetadataLastNudgeDeliveredAt = "last_nudge_delivered_at"

// MetadataRuntimeThreadID and MetadataRuntimeProjectID record, for a runtime
// that hosts the session in a thread of its own ([runtime.SessionBinding]),
// the thread and the project that scopes it, as of the last confirmed start
// whose binding read succeeded. Empty values mean no thread was bound.
const (
	MetadataRuntimeThreadID  = "runtime_thread_id"
	MetadataRuntimeProjectID = "runtime_project_id"
)

// Info holds the user-facing details of a chat session.
type Info struct {
	ID string
	// Type is the raw bead type (BeadType for a proper session bead, or empty
	// for a crash/migration-damaged bead that still carries the gc:session
	// label). IsSessionBeadOrRepairableInfo reads it to classify repairable
	// beads without touching the raw bead. Additive, internal-only (absent from
	// the HTTP wire).
	Type     string
	Template string
	State    State
	// Liveness is the live overlay's classification of the runtime of an
	// open session recorded active (see the Liveness type). Empty on
	// persisted infos and on rows the overlay does not classify.
	Liveness      Liveness
	Closed        bool
	Title         string
	Alias         string
	AgentName     string // persisted concrete identity for MCP materialization
	Provider      string
	Transport     string
	Command       string // resolved command stored at creation
	WorkDir       string
	SessionName   string // tmux session name
	SessionKey    string // provider-specific resume handle (UUID)
	ResumeFlag    string // stored provider resume flag (e.g., "--resume")
	ResumeStyle   string // "flag" or "subcommand"
	ResumeCommand string // explicit resume command template ({{.SessionKey}})
	CreatedAt     time.Time
	LastActive    time.Time
	// LastNudgeDeliveredAt records the wall-clock time of the most recent
	// successful nudge delivery to this session. Zero when no nudge has
	// been delivered yet (or the metadata predates the stamping path).
	// Surfaced in `gc session list` so operators can spot warm sessions
	// whose delivery loop has stalled.
	LastNudgeDeliveredAt time.Time
	Attached             bool
	// ContinuationEpoch is the persisted continuation_epoch marker, used by the
	// wait registration/retry paths to stamp registered_epoch on wait beads and
	// to scope LogicalConversationID. Additive, internal-only: it is NOT emitted
	// on the HTTP session-response wire (the response builder maps a fixed field
	// set).
	ContinuationEpoch string
	// SleepReason is the persisted sleep_reason marker, read by the wait-hold
	// clear path to decide whether to clear sleep_reason. Additive,
	// internal-only: NOT emitted on the HTTP session-response wire.
	SleepReason string

	// --- identity / pool / named-session cluster (controller read surface) ---
	//
	// These complete the codec so the session reconciler, the bead snapshot,
	// and the classifier predicates read typed Info fields instead of raw bead
	// metadata/labels. Additive, internal-only (absent from the HTTP wire).
	// Each is the raw projected value; the *semantics* (is-pool-managed,
	// resolved origin, agent identity with the agent:<name> label fallback) are
	// predicate methods on Info, not these fields.
	ConfiguredNamedIdentity string // configured_named_identity
	ConfiguredNamedSession  bool   // configured_named_session == "true"
	ConfiguredNamedMode     string // configured_named_mode
	CommonName              string // common_name
	PoolSlot                string // pool_slot (raw; pool helpers parse it)
	PoolManaged             bool   // pool_managed == "true"
	SessionOrigin           string // session_origin (raw; resolved origin is a method)
	DependencyOnly          bool   // dependency_only == "true"
	// DependencyOnlyMetadata is the RAW dependency_only metadata, verbatim and
	// UNTRIMMED. The pin-awake wake-reason display path (cmd/gc) compares it
	// exactly (== "true") WITHOUT trimming, a distinction the trimmed
	// DependencyOnly bool cannot reproduce on whitespace-padded input; the mirror
	// keeps the raw value so that read stays byte-identical. Additive,
	// internal-only mirror; see ManualSessionMetadata for the precedent.
	DependencyOnlyMetadata string // dependency_only (raw)
	ManualSession          bool   // manual_session (trimmed) == "true"
	// ManualSessionMetadata is the RAW manual_session metadata, verbatim.
	// isManualSessionBead compares it WITHOUT trimming, so the Info mirror
	// keeps the raw value to stay byte-identical on whitespace-padded inputs.
	ManualSessionMetadata string
	// PoolAliasConflict / PoolAliasConflictCount / PoolAliasConflictAt are the RAW
	// pool_alias_conflict{,_count,_at} metadata mirrors. The singleton-pool
	// normalization lane (normalizeNonExpandingPoolSessionInfo in cmd/gc) reads
	// pool_alias_conflict as the deferred canonical alias, increments the count on
	// each deferral, and clears all three once the canonical alias is (re)acquired;
	// the Info form of that lane needs the raw values to stay byte-identical. These
	// keys are cmd/gc constants (session_beads.go poolAliasConflict*MetadataKey); the
	// literals here mirror them. Additive, internal-only (absent from the HTTP wire).
	PoolAliasConflict      string   // pool_alias_conflict (raw; deferred canonical alias)
	PoolAliasConflictCount string   // pool_alias_conflict_count (raw)
	PoolAliasConflictAt    string   // pool_alias_conflict_at (raw RFC3339)
	Labels                 []string // bead labels (agent:<name> identity fallback + canonical checks)

	// CanonicalInstanceNameMetadata / CanonicalPoolSlotMetadata are the RAW
	// canonical-identity record mirrors (canonical_instance_name /
	// canonical_pool_slot), verbatim. They follow the DependencyOnlyMetadata /
	// PendingCreateClaimMetadata house pattern: projected by InfoFromPersistedBead
	// and folded per-key (verbatim copy) by ApplyPatch, so the two keys round-trip
	// through the fold-vs-reproject oracle trivially. The typed record is derived
	// on demand by the Info.CanonicalIdentity() accessor over these mirrors, never
	// stored, so nothing can go stale after a heal. Additive, internal-only
	// (absent from the HTTP wire). S19 Stage 2 is WRITE-ONLY: stamped at
	// create/adoption but read by no decision path yet.
	CanonicalInstanceNameMetadata string // canonical_instance_name (raw)
	CanonicalPoolSlotMetadata     string // canonical_pool_slot (raw)

	// PrimedAtMetadata / PrimingAttemptedAtMetadata / PromptHashMetadata are the
	// RAW priming-marker mirrors (primed_at / priming_attempted_at / prompt_hash),
	// verbatim. They follow the same raw-mirror house pattern as the canonical
	// keys: projected by infoFromPersistedBead and folded per-key (verbatim copy)
	// by ApplyPatch. Additive, internal-only (absent from the HTTP wire). S19
	// Stage 2 is WRITE-ONLY: stamped/cleared at start/clear sites but read by no
	// decision path yet.
	PrimedAtMetadata           string // primed_at (raw RFC3339)
	PrimingAttemptedAtMetadata string // priming_attempted_at (raw RFC3339)
	PromptHashMetadata         string // prompt_hash (raw sha256 hex)

	// MCPIdentity / MCPServersSnapshot mirror the raw mcp_identity and
	// mcp_servers_snapshot metadata (verbatim). The ACP-transport classifier
	// treats a non-empty value on either key as evidence the session speaks ACP,
	// so the Info form must carry them to stay byte-identical. Additive,
	// internal-only (absent from the HTTP wire).
	MCPIdentity        string // mcp_identity (raw)
	MCPServersSnapshot string // mcp_servers_snapshot (raw)

	// --- health / provider-terminal-error cluster (controller read surface) ---
	//
	// The pool-demand and reconciler paths treat a session with a persisted
	// provider terminal error (or an unhealthy+drainable+reasoned health record)
	// as spent, excluding it from resume and in-flight demand. These mirror the
	// raw markers so the Info form of that classifier stays byte-identical.
	// Additive, internal-only (absent from the HTTP wire).
	ProviderTerminalError string // provider_terminal_error (raw)
	HealthState           string // session_health (raw)
	HealthReason          string // session_health_reason (raw)
	Drainable             bool   // session_drainable == "true"

	// --- trigger / brain-parent cluster (controller read surface) ---
	//
	// poolNewDemandRequests stamps these onto the new-tier SessionRequest it
	// emits for a pool-managed creating session. Raw mirrors of the gc.* keys.
	// Additive, internal-only (absent from the HTTP wire).
	TriggerBeadID       string // gc.trigger_bead_id (raw)
	TriggerBeadStoreRef string // gc.trigger_bead_store_ref (raw)
	BrainParentSID      string // gc.brain_parent_sid (raw)
	Pack                string // gc.pack (raw); resolveTemplateForSessionBead threads it into GC_PACKER_PACK
	// PackWorkspace is the RAW gc.pack_workspace metadata (beadmeta.PackWorkspaceMetadataKey),
	// the pack workspace slug bindPoolSessionTriggerBead stamps alongside gc.pack.
	// The pool-trigger binding diff compares it (trimmed) against the request's
	// workspace slug, so the mirror keeps the raw value. Additive, internal-only
	// (absent from the HTTP wire).
	PackWorkspace string // gc.pack_workspace (raw)
	// WorkDirCanonical is the RAW gc.work_dir metadata (beadmeta.WorkDirMetadataKey),
	// the canonical work-dir key distinct from the legacy "work_dir" key that
	// Info.WorkDir already mirrors. bindPoolSessionTriggerBead diffs BOTH keys
	// independently, so the Info form needs a mirror for each; this one carries the
	// canonical value verbatim. Additive, internal-only (absent from the HTTP wire).
	WorkDirCanonical string // gc.work_dir (raw)
	// WorkerDir is the RAW worker_dir metadata (beadmeta.WorkerDirMetadataKey),
	// the canonical agent-process-cwd key. It is DISTINCT from both Info.WorkDir
	// (the legacy "work_dir" key) and Info.WorkDirCanonical (the "gc.work_dir"
	// key). WorkerDirFromInfo reads this canonical value first and falls back to
	// the legacy Info.WorkDir, mirroring contract.WorkerDirFromMetadata's
	// canonical→legacy precedence. Additive, internal-only (absent from the HTTP
	// wire).
	WorkerDir string // worker_dir (raw)

	// --- state / bookkeeping cluster (controller read surface) ---
	//
	// These complete the codec for the classifier predicates that read raw
	// state and create/wake/quarantine bookkeeping keys. Additive,
	// internal-only (absent from the HTTP wire).
	//
	// MetadataState is the RAW persisted state metadata (untrimmed, not
	// normalized, and NOT blanked on closed beads), distinct from the
	// liveness-shaped Info.State. The reconciler's known-state, failed-create,
	// drained, and metadata-state classifiers key off the raw value, so it must
	// be carried verbatim.
	MetadataState string // raw state metadata (verbatim; see State for the normalized form)
	// SessionNameMetadata is the RAW session_name metadata, verbatim and
	// WITHOUT the sessionNameFor(ID) fallback that Info.SessionName applies.
	// Classifiers that branch on "no session_name was persisted" (pool-name
	// ownership, ephemeral pool-slot detection, assignee identities) must read
	// this raw value, not the always-populated Info.SessionName.
	SessionNameMetadata string
	PendingCreateClaim  bool // pending_create_claim == "true"
	// PendingCreateClaimMetadata is the RAW pending_create_claim metadata string,
	// kept verbatim (untrimmed) so trace payloads reproduce a non-canonical raw
	// value (e.g. "yes") that the PendingCreateClaim bool cannot. Additive,
	// internal-only mirror; see WakeAttemptsMetadata for the precedent.
	PendingCreateClaimMetadata string
	PendingCreateStartedAt     string   // pending_create_started_at (raw RFC3339; stale-create sweep parses it)
	WakeAttempts               int      // wake_attempts parsed as int (0 on missing/invalid)
	QuarantinedUntil           string   // quarantined_until (raw RFC3339; quarantine check parses it)
	AliasHistory               []string // prior aliases (alias_history, normalized via session.AliasHistory)
	// ContinuityEligible is the RAW continuity_eligible metadata, verbatim.
	// NamedSessionContinuityEligibleInfo compares it (trimmed) against "false"/
	// "true", so the Info mirror keeps the raw value. Additive, internal-only.
	ContinuityEligible string // continuity_eligible (raw)
	// TransportMetadata is the RAW transport metadata, verbatim and WITHOUT the
	// normalizeTransport(provider, …) derivation that Info.Transport applies.
	// The nudge-target resolver reads the raw value (it falls back to the agent's
	// configured transport when the metadata is empty), so a consumer replacing
	// that raw read must use this field, not the normalized Info.Transport (which
	// would be non-empty even when no transport was persisted). Additive,
	// internal-only (absent from the HTTP wire).
	TransportMetadata string // transport (raw)
	// LastWokeAt is the RAW last_woke_at metadata (RFC3339 or empty). The
	// pending-create lease helpers branch on its emptiness (never-started vs
	// start-in-flight) and parse it for the in-flight deadline, so the Info
	// mirror keeps the raw value.
	LastWokeAt string // last_woke_at (raw)
	// SleptAt is the RAW slept_at metadata (RFC3339 or empty): the fallback
	// wake-fairness key stamped by SleepPatch/AcknowledgeDrainPatch alongside
	// clearing last_woke_at, so a same-tick sleep/drain-ack falls back to this
	// instead of collapsing straight to CreatedAt (#2574).
	SleptAt string // slept_at (raw)
	// SuspendedAt is the RAW suspended_at metadata (RFC3339 or empty), stamped
	// by a suspend. The process-table orphan sweep reads it, after SleptAt, as
	// the row's last stop.
	SuspendedAt string // suspended_at (raw)
	// AwakeStartedAt is the RAW awake_started_at metadata (RFC3339 or empty):
	// the immutable start-of-awake-interval epoch that survives sleep/drain
	// teardowns (unlike last_woke_at / pending_create_started_at, which are
	// cleared). The Codex transcript windowing (ResolveCodexTranscriptBySessionOrder)
	// and the compute-usage lane anchor on it, so the Info mirror keeps the raw value.
	AwakeStartedAt string // awake_started_at (raw)
	// UsageComputeEmittedAt is the RAW usage_compute_emitted_at metadata: the
	// awake_started_at value of the interval whose compute Fact has already been
	// recorded. The compute-usage lane compares it to AwakeStartedAt to skip a
	// terminal session whose current interval is already accounted BEFORE issuing a
	// per-session store Get.
	UsageComputeEmittedAt string // usage_compute_emitted_at (raw)
	// UsageClosePending is the RAW usage_close_pending metadata: "true" while a
	// close's awake interval awaits the compute-usage lane. A reopened row keeps
	// it, so the lane settles that interval from the open snapshot too.
	UsageClosePending string // usage_close_pending (raw)
	// StateReason is the RAW state_reason metadata. The pool sweep's
	// post-create-protection window matches state_reason == "creation_complete".
	StateReason string // state_reason (raw)
	// CreationCompleteAt is the RAW creation_complete_at metadata (RFC3339 or
	// empty). The pool sweep parses it to age out the post-create protection
	// window; a missing/zero value is treated as stale (sweepable).
	CreationCompleteAt string // creation_complete_at (raw)
	// ContinuationResetPending is the RAW continuation_reset_pending metadata.
	// The reconciler's restart-handoff path branches on it (trimmed) == "true"
	// via resetPendingCommittedAtInfo; the Info mirror keeps the raw value.
	ContinuationResetPending string // continuation_reset_pending (raw)
	// SessionCircuitState is the RAW session_circuit_state metadata, verbatim —
	// the durable session circuit-breaker posture (SessionCircuitStateOpen /
	// SessionCircuitStateClosed). The lifecycle display-reason projection reads it
	// (== SessionCircuitStateOpen) to surface "circuit-open" ahead of other
	// reasons, so LifecycleDisplayReasonWithLivenessInfo can resolve the reason off
	// Info without the bead. Additive, internal-only (absent from the HTTP wire).
	SessionCircuitState string // session_circuit_state (raw)
	// ResetCommittedAt is the RAW reset_committed_at metadata (RFC3339 or empty),
	// the durable marker for when a restart handoff committed. resetPendingCommittedAtInfo
	// parses it; the Info mirror keeps the raw value.
	ResetCommittedAt string // reset_committed_at (raw)
	// Generation is the RAW generation metadata, verbatim. The drain/wake
	// staleness checks read it BOTH as strconv.Atoi (numeric compare against the
	// in-memory drain generation) AND strings.TrimSpace (string compare against
	// the persisted GC_DRAIN_GENERATION ack). A parsed int would lose the
	// whitespace fidelity the TrimSpace path relies on, so the mirror keeps the
	// raw string. Additive, internal-only (absent from the HTTP wire).
	Generation string // generation (raw)
	// StartedConfigHash is the RAW started_config_hash metadata, verbatim — the
	// Core fingerprint captured when the session last started. The reconciler's
	// config-drift detection reads it both as a direct string compare (stored
	// hash vs the recomputed Core fingerprint) and via strings.TrimSpace (the
	// emptiness gate that forces firstStart), so the mirror keeps the raw bytes
	// exactly as the drift path relies on. Additive, internal-only (absent from
	// the HTTP wire).
	StartedConfigHash string // started_config_hash (raw)
	// PinAwake is the RAW pin_awake metadata, verbatim. The reconciler's wake
	// pass suppresses config-driven wake only when it is != "true", an exact
	// string compare, so the mirror keeps the raw value. Additive, internal-only
	// (absent from the HTTP wire).
	PinAwake string // pin_awake (raw)

	// --- reconciler decision-read cluster (front-door migration, Phase 5) ---
	//
	// These complete the codec for the raw session-bead metadata the reconciler
	// decision paths still crack inline (held/wait/churn/wake/sleep/config-drift/
	// detach bookkeeping). Each is the RAW projected value, verbatim, so the
	// eventual Info-routed read stays byte-identical to the current
	// session.Metadata[...] read (several are compared both trimmed and untrimmed,
	// or parsed as RFC3339/int, so an int/bool mirror could not preserve fidelity).
	// Additive, internal-only (absent from the HTTP wire). The classifier-
	// equivalence oracle guards these against codec drift.

	// HeldUntil is the RAW held_until metadata. evaluateWakeReasons suppresses ALL
	// wake reasons while it is non-empty; healExpiredTimers clears it once elapsed.
	HeldUntil string // held_until (raw)
	// WaitHold is the RAW wait_hold metadata. The reconcile hold path branches on
	// its emptiness; compute_awake_bridge maps it to LifecycleInput.WaitHold via an
	// exact == "true" compare, so the mirror keeps the raw value.
	WaitHold string // wait_hold (raw)
	// ChurnCount is the RAW churn_count metadata. The death-spiral quarantine path
	// reads it BOTH via strconv.Atoi (numeric threshold) AND as == "" / == "0"
	// (clear/first-increment gates), so the mirror keeps the raw string.
	ChurnCount string // churn_count (raw)
	// IdleRespawnAttempts is the RAW idle_respawn_attempts metadata. The
	// reconciler bounds idle-respawn retries for one assigned bead with it.
	IdleRespawnAttempts string // idle_respawn_attempts (raw)
	// IdleRespawnBeadID identifies the assigned bead the retry count belongs to.
	IdleRespawnBeadID string // idle_respawn_bead_id (raw)
	// WakeMode is the RAW wake_mode metadata. The wake and drain-finalize paths
	// branch on an exact == "fresh" compare.
	WakeMode string // wake_mode (raw)
	// DrainAt is the RAW drain_at metadata (RFC3339 or empty): the durable
	// instant BeginDrainPatch stamped when the session entered drain. It
	// survives the draining → drained transition (AcknowledgeDrainPatch does
	// not clear it), so it is the only persistent clock for how long a seat has
	// been in drain — the in-memory drainTracker resets on every controller
	// restart. The pool-slot retire deadline parses it; an empty or
	// unparseable value fails closed (no forced retirement).
	DrainAt string // drain_at (raw RFC3339)
	// SleepIntent is the RAW sleep_intent metadata. The sleep-intent branch reads
	// it as != "" and == "idle-stop-pending".
	SleepIntent string // sleep_intent (raw)
	// InstanceToken is the RAW instance_token metadata. The wake path compares it
	// against the live instance token to detect a superseded session.
	InstanceToken string // instance_token (raw)
	// DetachedAt is the RAW detached_at metadata (RFC3339 or empty). The detach
	// gate reads it as != "" and parses it via time.Parse, so the mirror keeps the
	// raw bytes.
	DetachedAt string // detached_at (raw)
	// CurrentlyProcessingBeadID is the RAW currently_processing_bead_id metadata
	// (CurrentBeadIDKey). compute_awake_bridge maps it (trimmed) onto
	// LifecycleInput.CurrentlyProcessingBeadID.
	CurrentlyProcessingBeadID string // currently_processing_bead_id (raw)
	// CurrentClaimBeadID is the RAW current_claim_bead_id metadata
	// (beadmeta.CurrentClaimBeadIDMetadataKey): the work the session claimed
	// for itself (SetCurrentClaim), which CurrentClaimBeadID reads live.
	CurrentClaimBeadID string // current_claim_bead_id (raw)
	// WorkStartedRaw and WorkLadderRaw are the RAW work cells (WorkStartedKey,
	// WorkLadderKey; work_cells.go), so a fenced write's decide sees both:
	// the hook's started write refuses a claim the ladder is releasing, and
	// the ladder's release refuses one the hook recorded.
	WorkStartedRaw string // work_started (raw JSON)
	WorkLadderRaw  string // work_ladder (raw JSON)
	// ContentHoldRaw is the RAW content_hold cell (ContentHoldKey;
	// content_hold.go), read by ContentHeldInfo and ParseContentHold.
	ContentHoldRaw string // content_hold (raw)
	// ExecutionClaimStarted is the RAW execution_claim_started stamp
	// ("<instance_token>|<bead>") the execution backstop writes once a claim's
	// step started: with the work_started cell, the started records a release
	// keeps a seat's claims by, read off the Info as off the bead.
	ExecutionClaimStarted string // execution_claim_started (raw)
	// CurrentlyProcessingWorkflowRoot is the RAW currently_processing_workflow_root
	// metadata (CurrentWorkflowRootKey): the workflow root of the bead above.
	CurrentlyProcessingWorkflowRoot string // currently_processing_workflow_root (raw)
	// CoreHashBreakdown is the RAW core_hash_breakdown metadata (a JSON blob). The
	// config-drift path feeds it verbatim to runtime.CoreFingerprintDriftFieldsFromJSON
	// / LogCoreFingerprintDrift for the drift trace payload; the mirror keeps the
	// raw JSON exactly.
	CoreHashBreakdown string // core_hash_breakdown (raw)
	// StartedProvisionHash / StartedLaunchHash / StartedLiveHash are the RAW
	// provision/launch/live sub-fingerprints captured at start. The launch-only-
	// drift decision matches StartedProvisionHash against the recomputed provision
	// fingerprint via runtime.ProvisionHashMatches (this binary's hash or the
	// pre-policy v6 one) and StartedLaunchHash against the launch fingerprint
	// via runtime.LaunchHashMatches, both gated on != ""; the live-hash drift path compares
	// StartedLiveHash. Mirrors keep the raw values.
	StartedProvisionHash string // started_provision_hash (raw)
	StartedLaunchHash    string // started_launch_hash (raw)
	StartedLiveHash      string // started_live_hash (raw)
	// LiveHash / StartupDialogVerified are the RAW live_hash / startup_dialog_verified
	// metadata, verbatim. They are two of the fresh-wake conversation-reset keys
	// (FreshWakeConversationResetKeys) a fresh wake clears; preWakeCommit's fresh-wake
	// reset trace reads their pre-reset values to report which durable provider markers
	// it cleared. The mirrors let that trace read the pre-reset state off Info instead
	// of the raw bead. Additive, internal-only (absent from the HTTP wire).
	LiveHash              string // live_hash (raw)
	StartupDialogVerified string // startup_dialog_verified (raw)
	// ConfigDriftDeferredAt / ConfigDriftDeferredKey mirror the named-session
	// config-drift deferral timer (config_drift_deferred_at / _key). The deferral
	// path compares the stored key against the current drift key (exact compare)
	// and parses the timestamp (RFC3339). Mirrors keep the raw values.
	ConfigDriftDeferredAt  string // config_drift_deferred_at (raw)
	ConfigDriftDeferredKey string // config_drift_deferred_key (raw)
	// AttachedConfigDriftDeferredAt / AttachedConfigDriftDeferredKey mirror the
	// attached-session config-drift deferral timer (attached_config_drift_deferred_at
	// / _key), the same shape as the named pair above but for the attached path.
	AttachedConfigDriftDeferredAt  string // attached_config_drift_deferred_at (raw)
	AttachedConfigDriftDeferredKey string // attached_config_drift_deferred_key (raw)
	// ConfigDriftEscalatedAt is the RAW config_drift_escalated_at metadata, the
	// marker that the deferral episode named by ConfigDriftDeferredKey has
	// emitted its single past-horizon escalation. It is valid only while its
	// timestamp lies between ConfigDriftDeferredAt and now.
	ConfigDriftEscalatedAt string // config_drift_escalated_at (raw)
	// StrandedEventEmittedAt is the RAW stranded_event_emitted_at metadata, the
	// idempotency marker the stranded-diagnostic emitter checks (trimmed != "")
	// before firing once.
	StrandedEventEmittedAt string // stranded_event_emitted_at (raw)
	// UnknownStateFirstSeen / UnknownStateValue / UnknownStateEscalatedAt are the
	// RAW unknown_state_first_seen / _value / _escalated_at metadata, the durable
	// throttle markers the unknown-state diagnostic emitter reads to gate emission
	// to first sight and value transitions (UnknownStateValue is compared verbatim
	// against MetadataState), survive reconciler restarts (UnknownStateFirstSeen is
	// the escalation clock, parsed RFC3339), and guard the single past-threshold
	// escalation (UnknownStateEscalatedAt, trimmed != ""). Mirrors keep the raw
	// values so the emitter reads them off Info instead of the raw bead.
	UnknownStateFirstSeen   string // unknown_state_first_seen (raw)
	UnknownStateValue       string // unknown_state_value (raw)
	UnknownStateEscalatedAt string // unknown_state_escalated_at (raw)
	// SessionNameExplicit is the RAW session_name_explicit metadata. The lifecycle
	// projection's LifecycleIdentifiersReleased predicate reads it (trimmed == "")
	// alongside alias / session_name, and build_desired_state / the parallel
	// lifecycle path branch on it (trimmed == "true"). Mirror keeps the raw value.
	SessionNameExplicit string // session_name_explicit (raw)
	// WakeRequest is the RAW wake_request metadata. ProjectLifecycle's wake-cause
	// projection reads it (trimmed == string(WakeCauseExplicit)) to raise the
	// explicit-wake cause. Mirror keeps the raw value so a typed LifecycleInput can
	// be populated from Info without touching the bead.
	WakeRequest string // wake_request (raw)
	// WakeRequestedAt is the RAW wake_requested_at metadata (RFC3339 or empty),
	// stamped with wake_request. The reconciler compares it against SleptAt to
	// tell a still-pending explicit wake from one an earlier awake interval
	// already served (PreWakePatch clears the pair only at a start).
	WakeRequestedAt string // wake_requested_at (raw)
	// RestartRequested is the RAW restart_requested metadata, the §5.2 intra-tick
	// restart marker compute_awake_bridge reads (trimmed == "true") to surface a
	// pending restart on the awake scan. Under raw-refresh coexistence the mirror
	// reflects the in-memory value; Step 6 handles the Get-cutover intra-tick carrier.
	RestartRequested string // restart_requested (raw)
	// SessionIDFlag is the RAW session_id_flag metadata. freshRestartSessionKey
	// (cmd/gc) reads it (trimmed != "") to decide whether the provider can inject a
	// fresh session ID on a restart handoff. Additive mirror so that read can move off
	// the raw bead in Step 6b. (Distinct from the resume-time SessionIDFlag field
	// above, which is the CLI flag string resolved from config, not bead metadata.)
	SessionIDFlag string // session_id_flag (raw)
	// TemplateOverrides is the RAW template_overrides metadata (a JSON object string).
	// ParseTemplateOverrides decodes it on the config-drift hash path; the mirror keeps
	// the verbatim string so that decode can be fed from Info instead of the bead map
	// in Step 6b.
	TemplateOverrides string // template_overrides (raw JSON)
	// WakeAttemptsMetadata is the RAW wake_attempts metadata string, kept verbatim
	// alongside the int-parsed WakeAttempts above. clearWakeFailures (cmd/gc) gates on
	// the raw string (!= "" && != "0"), which the int form cannot reproduce (it collapses
	// missing/"0"/malformed all to 0); the mirror preserves that distinction for Step 6b.
	WakeAttemptsMetadata string // wake_attempts (raw)
	// ResumeFailures is the RAW resume_failures metadata: the resume-shaped
	// wake failures in a row of the current conversation (mc-bm1af).
	ResumeFailures string // resume_failures (raw)
	// ResumeLaunch is the RAW resume_launch metadata: "true" when the
	// incarnation that last committed was launched as a resume.
	ResumeLaunch string // resume_launch (raw)
	// WakeRefusedEventAt is the RAW wake_refused_event_at metadata — the
	// idempotency marker emitSessionWakeRefused checks (trimmed != "") before
	// firing session.wake_refused, so repeated reconciler ticks on the same
	// unserved explicit wake request emit only once. Mirrors
	// StrandedEventEmittedAt's guard pattern. Cleared by ClearWakeBlockersPatch
	// alongside wake_attempts so a fresh explicit wake gets its own emission.
	WakeRefusedEventAt string // wake_refused_event_at (raw)
	// ProviderKind is the RAW provider_kind metadata, verbatim — the provider
	// FAMILY marker (claude/codex/gemini) stamped from ResolvedProvider, distinct
	// from Provider (the concrete provider name). The session-logs / mcp-integration
	// CLI paths and the worker invocation-telemetry path read it as a family value
	// (TrimSpace, with a fall-back to provider when empty), so the mirror keeps the
	// raw value. Additive, internal-only (absent from the HTTP wire). Session-class
	// periphery front-door migration.
	ProviderKind string // provider_kind (raw)
	// BuiltinAncestor is the RAW builtin_ancestor metadata, verbatim — the highest-
	// precedence rung of the provider-FAMILY resolution ladder (builtin_ancestor →
	// provider_kind → provider) that ProviderFamilyFromMetadata walks. It is stamped
	// from ResolvedProvider.BuiltinAncestor at session-bead creation for custom
	// providers with an explicit `base = "builtin:..."`. The mirror completes the
	// family-resolution vocab already partly present on Info (Provider, ProviderKind)
	// so ProviderFamilyFromInfo can resolve the family without the bead. Additive,
	// internal-only (absent from the HTTP wire).
	BuiltinAncestor string // builtin_ancestor (raw)

	// --- sleep-policy cluster (controller decision-read surface) ---
	//
	// Raw mirrors of the seven sleep-policy metadata keys persistSleepPolicyMetadata
	// writes (session_sleep.go). They let that helper's change-detection diff and
	// the sleep decision readers (configWakeSuppressed, recoverPendingIdleSleep)
	// compute from Info without a re-Get. Each is the RAW projected value,
	// verbatim; ConfigWakeSuppressedMetadata stays a raw string mirror (a
	// "true"/"false" value written via boolMetadata) like ManualSessionMetadata.
	// Additive, internal-only (absent from the HTTP wire). The ApplyPatch
	// reprojection oracle pins the in-package InfoFromPersistedBead↔ApplyPatch
	// parallelism; the cmd/gc keys are inline literals, so a cmd/gc-side rename is
	// caught only when the sleep helpers migrate onto these fields (W6).

	// SleepPolicyFingerprint is the RAW sleep_policy_fingerprint metadata — the
	// decision-critical one: recoverPendingIdleSleep preserves it across an
	// in-flight idle drain, persistSleepPolicyMetadata's preserve branch keeps it,
	// and configWakeSuppressed compares it (exact) against the resolved policy
	// fingerprint.
	SleepPolicyFingerprint string // sleep_policy_fingerprint (raw)
	// RequestedSleepAfterIdle / EffectiveSleepAfterIdle / SleepPolicySource /
	// SleepCapability / SleepPolicyAdjustmentReason are the RAW policy-derived
	// markers persistSleepPolicyMetadata batches; the change-detection diff
	// compares each verbatim.
	RequestedSleepAfterIdle     string // requested_sleep_after_idle (raw)
	EffectiveSleepAfterIdle     string // effective_sleep_after_idle (raw)
	SleepPolicySource           string // sleep_policy_source (raw)
	SleepCapability             string // sleep_capability (raw)
	SleepPolicyAdjustmentReason string // sleep_policy_adjustment_reason (raw)
	// ConfigWakeSuppressedMetadata is the RAW config_wake_suppressed metadata,
	// verbatim (a "true"/"false" string). Kept as a raw string mirror like
	// ManualSessionMetadata so the persisted value round-trips exactly.
	ConfigWakeSuppressedMetadata string // config_wake_suppressed (raw)
}

// RuntimeObservation reports the provider-backed live runtime state for a
// persisted session.
type RuntimeObservation struct {
	Running     bool
	Alive       bool
	Attached    bool
	LastActive  time.Time
	SessionName string

	// AttachedErr is set when the attachment probe could not tell (any error
	// other than runtime.ErrSessionNotFound); Attached is false then. A caller
	// gating a destructive action treats it as attached.
	AttachedErr error
}

func normalizeInfoState(state State) State {
	switch state {
	case "awake":
		return StateActive
	case "drained":
		return StateAsleep
	}
	return state
}

// canonicalLifecycleState maps a bead's stored state metadata onto the State
// the transition table understands, before the state machine is consulted. A
// pre-metadata legacy bead carries an empty state (StateNone); treat it as
// StateActive so transitions work during upgrade. StateAwake is the
// reconciler's alias for StateActive; the table only knows StateActive, so
// normalize it too, keeping already-awake beads accepting Suspend/Drain/
// Archive/Quarantine/Close. Callers own their own closed-bead and terminal
// pre-checks; this handles only the none/awake canonicalization shared by
// Suspend, CloseDetailed, and checkTransition.
func canonicalLifecycleState(rawState State) State {
	switch rawState {
	case StateNone, StateAwake:
		return StateActive
	}
	return rawState
}

// ProviderResume describes a provider's session resume capabilities.
// Populated from config.ResolvedProvider's resume fields.
type ProviderResume struct {
	// ResumeFlag is the CLI flag for resuming (e.g., "--resume").
	// Empty means the provider doesn't support resume.
	ResumeFlag string
	// ResumeStyle is "flag" (--resume <key>) or "subcommand" (command resume <key>).
	ResumeStyle string
	// ResumeCommand is the full shell command template for resuming.
	// Supports {{.SessionKey}}. When set, takes precedence over ResumeFlag/ResumeStyle.
	ResumeCommand string
	// SessionIDFlag is the CLI flag for creating with a specific ID (e.g., "--session-id").
	// Enables Generate & Pass strategy.
	SessionIDFlag string
}

// Manager orchestrates chat session lifecycle using beads for persistence
// and runtime.Provider for runtime.
type Manager struct {
	store                   beads.SessionStore
	sp                      runtime.Provider
	cityPath                string
	cityConfig              *config.City
	transportResolver       func(template, provider string) transportResolution
	clk                     clock.Clock
	staleKeyDetectionWaiter StaleKeyDetectionWaiter
	leaseTTL                time.Duration       // the runtime lease records' TTL (WithRuntimeLeaseTTL)
	deferredSubmits         DeferredSubmitQueue // injected deferred-submit queue (WithDeferredSubmitQueue)
	orphanScanBudget        time.Duration       // longest the pre-start orphan scan may run before the start is deferred
}

// defaultOrphanScanBudget is how long a start waits for its pre-start orphan
// scan. A healthy /proc walk takes milliseconds; one that has not finished by
// then is wedged on a hung read.
const defaultOrphanScanBudget = 10 * time.Second

// PruneResult reports which sessions were pruned and which queued wait nudges
// should be eagerly withdrawn afterward.
type PruneResult struct {
	Count        int
	SessionIDs   []string
	WaitNudgeIDs []string
}

// CloseResult reports session-close cleanup artifacts needed by callers.
type CloseResult struct {
	WaitNudgeIDs []string
}

type acpRouteRegistrar interface {
	RouteACP(name string)
	Unroute(name string)
}

type transportDetector interface {
	DetectTransport(name string) string
}

type transportResolution struct {
	transport            string
	allowStoppedFallback bool
}

func normalizeTransport(provider, transport string) string {
	if transport != "" {
		return transport
	}
	if provider == "acp" {
		return "acp"
	}
	return ""
}

func transportFromMetadata(b beads.Bead) string {
	return normalizeTransport(b.Metadata["provider"], b.Metadata["transport"])
}

func (m *Manager) resolveConfiguredTransport(template, provider string) string {
	if m.transportResolver == nil {
		return ""
	}
	resolution := m.transportResolver(strings.TrimSpace(template), strings.TrimSpace(provider))
	return normalizeTransport(provider, resolution.transport)
}

func (m *Manager) transportForBead(b beads.Bead, sessName string) (string, bool) {
	transport := transportFromMetadata(b)
	if transport != "" {
		return transport, false
	}
	if strings.TrimSpace(b.Metadata[MCPIdentityMetadataKey]) != "" ||
		strings.TrimSpace(b.Metadata[MCPServersSnapshotMetadataKey]) != "" {
		return "acp", false
	}
	if strings.TrimSpace(b.Metadata["pending_create_claim"]) == "true" {
		transport = m.resolveConfiguredTransport(b.Metadata["template"], b.Metadata["provider"])
		if transport != "" {
			return transport, true
		}
		return "", false
	}
	if detector, ok := m.sp.(transportDetector); ok {
		transport = normalizeTransport(b.Metadata["provider"], detector.DetectTransport(sessName))
		if transport != "" {
			return transport, true
		}
	}
	if m.sp != nil && m.sp.IsRunning(sessName) {
		return "", false
	}
	return "", false
}

// transportForInfo is the Info-taking twin of transportForBead: it derives the
// session transport from the projected Info fields instead of the raw bead, so
// the runtime overlay can enrich an Info the caller already holds. Every branch
// reads an Info field that mirrors the exact bead metadata transportForBead
// cracked (Provider/TransportMetadata, MCPIdentity/MCPServersSnapshot,
// PendingCreateClaim, Template, SessionName), so the two are byte-identical.
func (m *Manager) transportForInfo(info Info) (string, bool) {
	transport := normalizeTransport(info.Provider, info.TransportMetadata)
	if transport != "" {
		return transport, false
	}
	if strings.TrimSpace(info.MCPIdentity) != "" ||
		strings.TrimSpace(info.MCPServersSnapshot) != "" {
		return "acp", false
	}
	if info.PendingCreateClaim {
		transport = m.resolveConfiguredTransport(info.Template, info.Provider)
		if transport != "" {
			return transport, true
		}
		return "", false
	}
	if detector, ok := m.sp.(transportDetector); ok {
		transport = normalizeTransport(info.Provider, detector.DetectTransport(info.SessionName))
		if transport != "" {
			return transport, true
		}
	}
	if m.sp != nil && m.sp.IsRunning(info.SessionName) {
		return "", false
	}
	return "", false
}

func (m *Manager) persistTransport(id, provider, transport string) {
	transport = normalizeTransport(provider, transport)
	if transport == "" {
		return
	}
	_ = m.store.SetMetadata(id, "transport", transport)
}

// killExistingOrphans terminates any untracked runtime whose session ID and
// city match the session about to start, then confirms each is dead. Roots
// owned elsewhere are left running: city infrastructure
// (proctable.IsCityInfrastructureRoot) and detached user services
// (proctable.DetachedUserServiceUnit). It returns
// a non-nil error when an orphan could not be confirmed dead, or, terminating
// nothing, when the provider claims one of them as a live runtime it does not
// list (LiveUnlisted, an error wrapping runtime.ErrRuntimeUnavailable), so
// callers gating a Start can refuse rather than race a survivor for the same
// work.
//
// The roots a failed scan did surface are still killed, unless one of them is
// LiveUnlisted, which terminates none: a partial result is worth acting on. Where orphanScanErrorsRefuseStart is set (Windows), the scan
// error is then fatal to the gate too, joined with any termination failures
// rather than logged, because an incomplete scan cannot establish the one fact
// this gate exists to establish. Elsewhere it is only logged, as
// ProcessTableScanner allows.
//
// On Windows the gate also refuses while a session a more elevated gc started
// in this city could still be running, since the scan here cannot read it, and
// records a start made from above medium integrity for the same reason. Both
// apply to every provider, whether or not it can scan the process table: the
// elevation fence is about the city, and nothing here tells where a provider
// runs its processes, so no provider is exempt from it.
//
// Where terminating a root can leave a descendant the termination could not
// reach (proctable.RescanAfterTermination), that descendant still carries the
// session's identity and is reported as a root by any scan made after it lost
// its parent. The gate scans again until a pass terminates nothing, and
// refuses if the orphans keep coming after maxOrphanPasses.
//
// Each scan is bounded by the shorter of ctx and the manager's orphan-scan
// budget. A scan that does not finish says nothing about what is running, so
// nothing is terminated and the error wraps runtime.ErrRuntimeUnavailable: the
// caller defers the start instead of failing it. Termination of an in-flight
// root cannot be interrupted, but ctx is checked between roots; roots left
// untouched when it is done are reported the same way.
func (m *Manager) killExistingOrphans(ctx context.Context, sessionID string) error {
	if err := checkElevatedSessions(m.cityPath); err != nil {
		return err
	}
	scanner, ok := runtime.AsProcessTableScanner(m.sp)
	if !ok || sessionID == "" {
		return recordElevatedSessionStart(m.cityPath)
	}
	cityPath := pathutil.NormalizePathForCompare(strings.TrimSpace(m.cityPath))
	for pass := 1; ; pass++ {
		terminated, err := m.killOrphanPass(ctx, scanner, scanner.TerminateRuntime, sessionID, cityPath)
		if err != nil {
			return err
		}
		if terminated == 0 || !proctable.RescanAfterTermination {
			break
		}
		if pass == maxOrphanPasses {
			return fmt.Errorf("orphaned runtimes for %s were still appearing after %d passes of termination", sessionID, maxOrphanPasses)
		}
	}
	return recordElevatedSessionStart(m.cityPath)
}

// maxOrphanPasses bounds how many scans the pre-start gate makes for orphans
// its own terminations surfaced.
const maxOrphanPasses = 3

// killOrphanPass scans once for sessionID's untracked roots in cityPath and
// terminates each with terminate, reporting how many it terminated.
// killExistingOrphans passes the scanner's TerminateRuntime, so the runtime
// verb is referenced, and lease-checked, in killExistingOrphans itself.
func (m *Manager) killOrphanPass(ctx context.Context, scanner runtime.ProcessTableScanner, terminate func(runtime.LiveRuntime) error, sessionID, cityPath string) (int, error) {
	// Its own key space: it must not collide with the latch keys other bounded
	// calls take for the same city and session.
	scanKey := "orphan-scan\x00" + cityPath + "\x00" + sessionID
	found, scanErr := runtime.FindRuntimesBySessionIDBounded(ctx, scanner, scanKey, sessionID, m.orphanScanBudget)
	if errors.Is(scanErr, runtime.ErrProcessTableScanUnavailable) {
		log.Printf("session: orphan scan for %s did not finish; deferring start: %v", sessionID, scanErr)
		return 0, fmt.Errorf("orphan scan for %s: %w", sessionID, scanErr)
	}
	if scanErr != nil && !orphanScanErrorsRefuseStart {
		log.Printf("session: scanning for orphaned runtimes for %s (failing closed): %s", sessionID, proctable.SummarizeScanError(scanErr))
	}
	var termErrs []error
	var orphans []runtime.LiveRuntime
	for _, live := range found {
		if live.IsTracked || live.SessionID != sessionID {
			continue
		}
		if cityPath != "" && pathutil.NormalizePathForCompare(strings.TrimSpace(live.City)) != cityPath {
			continue
		}
		// A root carrying this session's identity may be city infrastructure
		// that merely inherited it: a managed Dolt scope watchdog or bd's
		// db-proxy-child started from this session's shell. Terminating it
		// signals its process group and takes the city's Dolt server down
		// (#6316), so a same-session restart must never reach it. A root that
		// cannot be classified is left running rather than terminated on a
		// command line nobody read; where orphanScanErrorsRefuseStart is set
		// the start is then refused, since the survivor may be this session's
		// runtime.
		infrastructure, err := rootIsCityInfrastructure(live)
		if err != nil {
			log.Printf("session: leaving process-table root for %s pid=%d running: %v", sessionID, live.PID, err)
			if orphanScanErrorsRefuseStart {
				termErrs = append(termErrs, fmt.Errorf("orphan pid=%d provider_name=%q: %w", live.PID, live.ProviderName, err))
			}
			continue
		}
		if infrastructure {
			log.Printf("session: leaving process-table root for %s pid=%d alone: city infrastructure (managed Dolt watchdog or bd proxy)", sessionID, live.PID)
			continue
		}
		// The provider claims this root as a live runtime of its own that it
		// does not list: a pane of its socket that it cannot reach or that a
		// failed listing missed, or a root its failed listing cannot rule
		// out. It is not an orphan, and a replacement would race it for the
		// session's work, so the start refuses and terminates nothing.
		if live.LiveUnlisted {
			return 0, refuseLiveUnlisted(sessionID, live, scanErr)
		}
		// A root in a foreign systemd user service carries the session's
		// identity through the unit's environment (inherited from the user
		// manager's environment, or set with `systemd-run --user --setenv`),
		// and the unit owns it: it is neither the session's runtime nor an
		// orphan of it, so the restart leaves it running and proceeds,
		// logging its unit, ppid and command name. It is checked after the
		// provider's claim so a live runtime the provider claims still
		// refuses the start.
		if unit := proctable.DetachedUserServiceUnit(live.PID); unit != "" {
			log.Printf("session: leaving process-table root for %s pid=%d alone: detached user service %s (ppid=%d name=%q)", sessionID, live.PID, unit, live.PPID, live.Name)
			continue
		}
		orphans = append(orphans, live)
	}
	terminated, failed, deferred := terminateOrphans(ctx, terminate, sessionID, orphans)
	if deferred != nil {
		return terminated, deferred
	}
	termErrs = append(termErrs, failed...)
	if len(termErrs) > 0 {
		unconfirmed := fmt.Errorf("%d orphaned runtime(s) not confirmed dead: %w", len(termErrs), errors.Join(termErrs...))
		if scanErr != nil && orphanScanErrorsRefuseStart {
			return terminated, errors.Join(unconfirmed, fmt.Errorf("scanning for orphaned runtimes for %s: %w", sessionID, scanErr))
		}
		return terminated, unconfirmed
	}
	if scanErr != nil && orphanScanErrorsRefuseStart {
		return terminated, fmt.Errorf("scanning for orphaned runtimes for %s: %w", sessionID, scanErr)
	}
	return terminated, nil
}

// terminateOrphans terminates each root of orphans with terminate, checking ctx
// before each one, and reports how many it terminated and the error of each
// root it could not terminate. A termination already under way cannot be
// interrupted. When ctx ends first, deferred reports the roots left
// untouched, wrapping runtime.ErrRuntimeUnavailable so the caller defers the
// start instead of failing it.
func terminateOrphans(ctx context.Context, terminate func(runtime.LiveRuntime) error, sessionID string, orphans []runtime.LiveRuntime) (terminated int, failed []error, deferred error) {
	for i, live := range orphans {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return terminated, failed, fmt.Errorf("%d orphaned runtime(s) not terminated: %w: %w", len(orphans)-i, runtime.ErrRuntimeUnavailable, ctxErr)
		}
		if err := terminate(live); err != nil {
			log.Printf("session: terminating orphaned runtime for %s pid=%d provider_name=%q: %v", sessionID, live.PID, live.ProviderName, err)
			failed = append(failed, fmt.Errorf("orphan pid=%d provider_name=%q: %w", live.PID, live.ProviderName, err))
			continue
		}
		terminated++
	}
	return terminated, failed, nil
}

// refuseLiveUnlisted logs and returns killExistingOrphans' refusal to start
// sessionID over live, a root its provider claims as a live runtime it does
// not list. When the scan's tracking failed (scanErr holds a whole-scan
// failure), the claim rests on a listing that could not rule the root out,
// so the refusal names that failure rather than say the root is the
// provider's. The reconciler defers a refused start without recording a
// failure, so the refusal is logged here.
func refuseLiveUnlisted(sessionID string, live runtime.LiveRuntime, scanErr error) error {
	claim := "belongs to the provider but is not listed by it"
	if proctable.HasWholeScanFailure(scanErr) {
		claim = "may belong to the provider, whose listing could not rule it out (" + proctable.SummarizeScanError(scanErr) + ")"
	}
	log.Printf("session: refusing to start %s: live runtime pid=%d ppid=%d %s", sessionID, live.PID, live.PPID, claim)
	return fmt.Errorf("live runtime pid=%d ppid=%d for session %s %s: %w", live.PID, live.PPID, sessionID, claim, runtime.ErrRuntimeUnavailable)
}

func (m *Manager) now() time.Time {
	if m != nil && m.clk != nil {
		return m.clk.Now()
	}
	return time.Now()
}

func (m *Manager) routeACPIfNeeded(provider, transport, sessName string) func() {
	if normalizeTransport(provider, transport) != "acp" {
		return nil
	}
	router, ok := m.sp.(acpRouteRegistrar)
	if !ok {
		return nil
	}
	router.RouteACP(sessName)
	return func() { router.Unroute(sessName) }
}

// ManagerOption configures an optional Manager capability. It is the single
// knob form behind NewManagerWithOptions; the named NewManager* constructors
// are thin presets over it.
type ManagerOption func(*Manager)

// WithCityPath lets the Manager persist deferred submits into the city's
// nudge queue rooted at cityPath.
func WithCityPath(cityPath string) ManagerOption {
	return func(m *Manager) { m.cityPath = cityPath }
}

// WithCityConfig supplies the loaded city configuration so the Manager can
// derive canonical named-session ownership (configured_named_session,
// configured_named_identity) from the city's own named-session spec table at
// creation time, instead of trusting caller-supplied ExtraMeta. A nil cfg
// leaves the Manager without derivation capability: creation falls back to
// the legacy ExtraMeta-trusting behavior for callers that have not been
// wired with a city config (see resolveConfiguredNamedSessionIdentity).
func WithCityConfig(cfg *config.City) ManagerOption {
	return func(m *Manager) { m.cityConfig = cfg }
}

// WithTransportResolver lets the Manager infer session transport from template
// or provider config when older beads do not have transport metadata.
func WithTransportResolver(resolver func(template, provider string) string) ManagerOption {
	return func(m *Manager) {
		m.transportResolver = func(template, provider string) transportResolution {
			if resolver == nil {
				return transportResolution{}
			}
			return transportResolution{transport: resolver(template, provider)}
		}
	}
}

// WithTransportPolicyResolver lets the Manager infer transport from config and,
// when the resolver marks it safe, continue using that transport for stopped
// legacy sessions without persisted transport metadata.
func WithTransportPolicyResolver(resolver func(template, provider string) (string, bool)) ManagerOption {
	return func(m *Manager) {
		m.transportResolver = func(template, provider string) transportResolution {
			if resolver == nil {
				return transportResolution{}
			}
			transport, allowStoppedFallback := resolver(template, provider)
			return transportResolution{
				transport:            transport,
				allowStoppedFallback: allowStoppedFallback,
			}
		}
	}
}

// WithStaleKeyDetectionWaiter supplies the lifecycle signal used before a
// keyed start is probed for stale resume-key failure. A nil waiter retains the
// immutable production timer.
func WithStaleKeyDetectionWaiter(waiter StaleKeyDetectionWaiter) ManagerOption {
	return func(m *Manager) {
		if waiter != nil {
			m.staleKeyDetectionWaiter = waiter
		}
	}
}

// WithClock supplies the time source the Manager stamps lifecycle timestamps
// from (e.g. pending_create_started_at). A nil clock retains the immutable
// production wall clock.
func WithClock(clk clock.Clock) ManagerOption {
	return func(m *Manager) {
		if clk != nil {
			m.clk = clk
		}
	}
}

// NewManagerWithOptions creates a Manager backed by the given bead store and
// session provider, applying any capability options. It is the canonical
// constructor; the named NewManager* variants below are one-line presets.
func NewManagerWithOptions(store beads.SessionStore, sp runtime.Provider, opts ...ManagerOption) *Manager {
	m := &Manager{store: store, sp: sp, staleKeyDetectionWaiter: waitForStaleKeyDetection, orphanScanBudget: defaultOrphanScanBudget}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// CreateSession is the single entry point for creating a session. It reads a
// field-named CreateOptions and either starts the runtime immediately or, when
// spec.BeadOnly is set, creates a start-pending bead for the reconciler to
// start later.
func (m *Manager) CreateSession(ctx context.Context, spec CreateOptions) (Info, error) {
	if spec.BeadOnly {
		return m.createBeadOnly(spec)
	}
	return m.createStarted(ctx, spec)
}

// resolveConfiguredNamedSessionIdentity determines whether alias is the
// canonical identity of a configured named session, and if so returns that
// identity. Every stamping call site passes the session's alias, so a
// session created without one is never a configured named session here.
//
// When the Manager has been wired with the city config (WithCityConfig), the
// answer comes from the city's own named-session spec table
// (FindNamedSessionSpec, the lookup FindNamedSessionConflict uses) and
// ignores what extraMeta claims. Only the canonical form of the identity
// counts: in a V2-bound city whose configured identity is "gastown.mayor",
// FindNamedSessionSpec also resolves the bare alias "mayor", but that is an
// ordinary alias, not the named session, and gets no identity.
//
// When no city config has been wired, derivation is impossible, so this
// trusts extraMeta's own claim.
func (m *Manager) resolveConfiguredNamedSessionIdentity(alias string, extraMeta map[string]string) (identity string, ok bool) {
	if m.cityConfig != nil {
		spec, found := FindNamedSessionSpec(m.cityConfig, m.cityConfig.EffectiveCityName(), alias)
		if !found || alias != spec.Named.QualifiedName() {
			return "", false
		}
		return spec.Named.QualifiedName(), true
	}
	if extraMeta[NamedSessionMetadataKey] == "true" && extraMeta[NamedSessionIdentityMetadata] == alias {
		return alias, true
	}
	return "", false
}

// stampConfiguredNamedSession makes meta's configured_named_session and
// configured_named_identity agree with the city config. It runs after the
// caller's ExtraMeta has been merged into meta, so it overrides a claim in
// either direction: it stamps the canonical named session that omitted or
// denied the claim, and deletes a claim made for any other alias, including
// when ExtraMeta replaced the persisted alias with a different one. A Manager
// without a city config leaves meta as the caller wrote it.
func (m *Manager) stampConfiguredNamedSession(meta map[string]string, alias string) {
	if m.cityConfig == nil {
		return
	}
	claimed := meta[NamedSessionMetadataKey] != "" || meta[NamedSessionIdentityMetadata] != ""
	wasSession, wasIdentity := meta[NamedSessionMetadataKey], meta[NamedSessionIdentityMetadata]
	// ExtraMeta can replace the alias that is persisted; only the alias that
	// was reserved and will be stored can carry the named-session stamp.
	identity, ok := "", false
	if persisted := strings.TrimSpace(meta["alias"]); persisted == alias {
		identity, ok = m.resolveConfiguredNamedSessionIdentity(alias, meta)
	}
	if ok {
		meta[NamedSessionMetadataKey] = "true"
		meta[NamedSessionIdentityMetadata] = identity
	} else {
		delete(meta, NamedSessionMetadataKey)
		delete(meta, NamedSessionIdentityMetadata)
	}
	if claimed && (meta[NamedSessionMetadataKey] != wasSession || meta[NamedSessionIdentityMetadata] != wasIdentity) {
		log.Printf("session: alias %q: replaced caller's %s=%q %s=%q with %s=%q %s=%q from the city config",
			alias, NamedSessionMetadataKey, wasSession, NamedSessionIdentityMetadata, wasIdentity,
			NamedSessionMetadataKey, meta[NamedSessionMetadataKey], NamedSessionIdentityMetadata, meta[NamedSessionIdentityMetadata])
	}
}

func (m *Manager) createStarted(ctx context.Context, spec CreateOptions) (Info, error) {
	alias, explicitName := spec.Alias, spec.ExplicitName
	template, title := spec.Template, spec.Title
	command, workDir := spec.Command, spec.WorkDir
	provider, transport := spec.Provider, spec.Transport
	env := spec.Env
	resume := spec.Resume
	hints := spec.Hints
	extraMeta := spec.ExtraMeta

	alias, err := ValidateAlias(alias)
	if err != nil {
		return Info{}, err
	}
	explicitName, err = ValidateExplicitName(explicitName)
	if err != nil {
		return Info{}, err
	}
	if title == "" {
		title = template
	}
	aliasOwner, _ := m.resolveConfiguredNamedSessionIdentity(alias, extraMeta)
	var info Info
	err = withSessionIdentifierReservationLocks([]string{alias, explicitName}, func() error {
		if err := ensureSessionAliasAvailable(m.store, nil, alias, "", aliasOwner); err != nil {
			return err
		}
		if err := ensureSessionNameAvailableForSelfAndOwner(m.store, explicitName, "", aliasOwner); err != nil {
			return err
		}

		// Generate session key only when the provider supports Generate & Pass
		// (has SessionIDFlag). Otherwise the key would never be passed to the
		// provider and BuildResumeCommand would produce invalid resume commands.
		var sessionKey string
		if resume.SessionIDFlag != "" {
			generatedKey, genErr := GenerateSessionKey()
			if genErr != nil {
				return fmt.Errorf("generating session key: %w", genErr)
			}
			sessionKey = generatedKey
		}

		// Create the bead first to get the ID. The create is the mint of the
		// row's first incarnation (generation 1, a fresh token).
		token := NewInstanceToken()
		meta := map[string]string{
			"template":           template,
			"state":              string(StateActive),
			"provider":           provider,
			"work_dir":           workDir,
			"command":            command,
			"resume_flag":        resume.ResumeFlag,
			"resume_style":       resume.ResumeStyle,
			"resume_command":     resume.ResumeCommand,
			"session_id_flag":    resume.SessionIDFlag,
			"generation":         fmt.Sprintf("%d", DefaultGeneration),
			"continuation_epoch": fmt.Sprintf("%d", DefaultContinuationEpoch),
			"instance_token":     token,
		}
		// provider_kind may be injected via extraMeta when the caller has
		// resolved the canonical builtin kind for a custom provider alias.
		if alias != "" {
			meta["alias"] = alias
		}
		if normalizedTransport := normalizeTransport(provider, transport); normalizedTransport != "" {
			meta["transport"] = normalizedTransport
		}
		if sessionKey != "" {
			meta["session_key"] = sessionKey
		}
		if explicitName != "" {
			meta["session_name"] = explicitName
			meta["session_name_explicit"] = "true"
		}
		for k, v := range extraMeta {
			meta[k] = v
		}
		m.stampConfiguredNamedSession(meta, alias)
		if meta["session_origin"] == "" {
			meta["session_origin"] = spec.defaultSessionOrigin()
		}
		createdBead, createErr := m.store.Create(beads.Bead{
			Title: title,
			Type:  BeadType,
			Labels: []string{
				LabelSession,
				"template:" + template,
			},
			Metadata: meta,
		})
		if createErr != nil {
			return fmt.Errorf("creating session bead: %w", createErr)
		}
		b := createdBead
		inc := createdIncarnation(b.ID, token, ActorOperator, m.now())

		sessName := explicitName
		if sessName == "" {
			sessName = sessionNameFor(b.ID)
			if err := m.store.SetMetadata(b.ID, "session_name", sessName); err != nil {
				_ = m.store.Close(b.ID)
				return fmt.Errorf("storing session name: %w", err)
			}
		}
		if b.Metadata == nil {
			b.Metadata = make(map[string]string)
		}
		b.Metadata["session_name"] = sessName
		if explicitName != "" {
			b.Metadata["session_name_explicit"] = "true"
		}
		if err := m.syncStoredMCPServers(b.ID, &b, hints.MCPServers); err != nil {
			_ = m.store.Close(b.ID)
			return err
		}

		unroute := m.routeACPIfNeeded(provider, transport, sessName)
		rollbackFailedCreate := func() error {
			if unroute != nil {
				unroute()
			}
			if explicitName != "" {
				if err := m.store.SetMetadata(b.ID, "session_name", ""); err != nil {
					return fmt.Errorf("clearing session name during rollback: %w", err)
				}
				if err := m.store.SetMetadata(b.ID, "session_name_explicit", ""); err != nil {
					return fmt.Errorf("clearing explicit session name flag during rollback: %w", err)
				}
				b.Metadata["session_name"] = ""
				b.Metadata["session_name_explicit"] = ""
			}
			if err := m.store.Close(b.ID); err != nil {
				return fmt.Errorf("closing rolled-back session bead: %w", err)
			}
			return nil
		}

		// The first start runs under the runtime lease on the new row's name,
		// taken before any provider call: the name's flock excludes another
		// starter or stopper of the same runtime name on this host, and the
		// row's record those on other hosts. A held lease is busy
		// (ErrSessionStarting). Lock order: the process's identifier
		// reservation locks (held here), then the lease; the session mutation
		// lock is not taken, and the lease is tried, never waited for, so no
		// holder of the lease can be waiting on a reservation lock held here.
		lease, leaseErr := m.leaseCreatedRuntime(b.ID, sessName)
		if leaseErr != nil {
			if rbErr := rollbackFailedCreate(); rbErr != nil {
				return errors.Join(leaseErr, rbErr)
			}
			return leaseErr
		}
		defer lease.Release()
		ctx, cancel, watchErr := lease.Watch(ctx, runtimeLeaseWatchEvery)
		if watchErr != nil {
			if rbErr := rollbackFailedCreate(); rbErr != nil {
				return errors.Join(watchErr, rbErr)
			}
			return watchErr
		}
		defer cancel()
		// Under the lease the first start reads the runtime fresh, as a
		// Manager start does before its mint (leasedLiveness), and a read
		// that cannot answer refuses the create (fail closed). The create is
		// already the row's mint, so a runtime up under the new row's name is
		// left to the Start: it reports the name taken (ErrSessionNameExists
		// below), reuses it under the created incarnation as t3bridge's
		// reuses the name's thread, or replaces one whose agent died.
		if _, readErr := m.leasedLiveness(b.ID, sessName, hints.ProcessNames); readErr != nil {
			if rbErr := rollbackFailedCreate(); rbErr != nil {
				return errors.Join(readErr, rbErr)
			}
			return readErr
		}

		// If the provider supports Generate & Pass, inject --session-id into command.
		startCommand := command
		if resume.SessionIDFlag != "" && sessionKey != "" {
			startCommand = command + " " + resume.SessionIDFlag + " " + sessionKey
		}

		// Build the session config from the hints, overriding command/workdir/env.
		cfg := hints
		cfg.Command = startCommand
		cfg.WorkDir = workDir
		cfg.Env = mergeEnv(mergeEnv(cfg.Env, env), startEnv(m.infoFromBead(b), inc))
		if gcProvider := ProviderFamilyFromMetadata(meta, provider); gcProvider != "" {
			cfg.Env = mergeEnv(cfg.Env, map[string]string{"GC_PROVIDER": gcProvider})
		}
		cfg.Env = git.ApplySSHKeepaliveEnv(cfg.Env)
		cfg = runtime.SyncWorkDirEnv(cfg)

		// Start the runtime session. Refuse to start if a prior escaped process
		// for this session could not be confirmed dead: a survivor would race
		// the replacement for the same work bead (duplicate bd close).
		if orphanErr := m.killExistingOrphans(ctx, b.ID); orphanErr != nil {
			if rbErr := rollbackFailedCreate(); rbErr != nil {
				return errors.Join(fmt.Errorf("pre-start orphan cleanup: %w", orphanErr), rbErr)
			}
			return fmt.Errorf("pre-start orphan cleanup: %w", orphanErr)
		}
		if err := m.sp.Start(ctx, sessName, cfg); err != nil {
			if runtimeSessionMatchesBead(m.sp, sessName, b.ID, inc.token) {
				if metaErr := m.confirmStartedRuntimeMetadata(inc, sessName, &b); metaErr != nil {
					return metaErr
				}
				info = m.infoFromBead(b)
				return nil
			}
			if errors.Is(err, runtime.ErrSessionExists) && m.sp.IsRunning(sessName) {
				if rbErr := rollbackFailedCreate(); rbErr != nil {
					return errors.Join(fmt.Errorf("%w: %q already active in runtime", ErrSessionNameExists, sessName), rbErr)
				}
				return fmt.Errorf("%w: %q already active in runtime", ErrSessionNameExists, sessName)
			}
			if rbErr := rollbackFailedCreate(); rbErr != nil {
				return errors.Join(fmt.Errorf("starting session: %w", err), rbErr)
			}
			return fmt.Errorf("starting session: %w", err)
		}
		turn := m.takeStartupTurn(sessName, inc.Fence().Token)
		if metaErr := m.confirmStartedRuntimeMetadata(inc, sessName, &b); metaErr != nil {
			if errors.Is(metaErr, ErrMintSuperseded) {
				// The row records a newer incarnation: the runtime is its
				// owner's to keep or reap, never stopped by name here. Its
				// launch stands, so its first turn is queued: a claim drops
				// it once another launch runs.
				m.queueStartupTurnLocked(ctx, b, sessName, turn)
				return metaErr
			}
			if stopErr := m.sp.Stop(sessName); stopErr != nil {
				metaErr = errors.Join(metaErr, fmt.Errorf("stopping runtime after metadata failure: %w", stopErr))
			}
			if rbErr := rollbackFailedCreate(); rbErr != nil {
				return errors.Join(metaErr, rbErr)
			}
			return metaErr
		}
		m.queueStartupTurnLocked(ctx, b, sessName, turn)

		info = m.infoFromBead(b)
		return nil
	})
	if err != nil {
		return Info{}, err
	}
	return info, nil
}

// confirmStartedRuntimeMetadata confirms the first start of a created row,
// only while the row still records inc, the incarnation it was created with
// (ConfirmIncarnation).
func (m *Manager) confirmStartedRuntimeMetadata(inc Incarnation, sessName string, b *beads.Bead) error {
	metadata := ConfirmStartedPatch(time.Now().UTC())
	maps.Copy(metadata, m.startedRuntimeBindingPatch(sessName))
	landed, err := m.PersistedStore().ConfirmIncarnation(inc, metadata)
	switch {
	case err != nil:
		return fmt.Errorf("storing started runtime metadata: %w", err)
	case !landed:
		return fmt.Errorf("%w: storing started runtime metadata: session %s no longer records %s: %w", ErrStateSync, inc.ID, inc, ErrMintSuperseded)
	}
	if b != nil {
		if b.Metadata == nil {
			b.Metadata = make(map[string]string, len(metadata))
		}
		for k, v := range metadata {
			b.Metadata[k] = v
		}
	}
	return nil
}

// startedRuntimeBindingPatch is the patch recording the thread the runtime
// hosts session sessName in (RuntimeBindingPatch), read once a start, or a
// resume that converged on a runtime already up, has it live. The binding is
// advisory: a read that fails is logged and records nothing, and the start or
// resume it describes stands without it.
func (m *Manager) startedRuntimeBindingPatch(sessName string) MetadataPatch {
	patch, err := RuntimeBindingPatch(m.sp, sessName)
	if err != nil {
		log.Printf("session: %q started; not recording its runtime binding: %v", sessName, err)
	}
	return patch
}

// leaseCreatedRuntime takes the runtime lease on created row id's runtime
// sessName for its first start, without waiting: the flock and the row's
// record (TryRuntimeLease). A Manager with no city refuses
// (ErrRuntimeLeaseNoCity), and a busy lease is ErrSessionStarting.
func (m *Manager) leaseCreatedRuntime(id, sessName string) (*RuntimeLease, error) {
	city, err := m.CityDir()
	if err != nil {
		return nil, RefuseWithoutCity(m.cityPath, fmt.Sprintf("session %q", id))
	}
	ttl := m.leaseTTL
	if ttl <= 0 {
		ttl = RuntimeLeaseTTLFor(nil)
	}
	return operatorRuntimeLease(TryRuntimeLease(m.PersistedStore(), RuntimeLeaseRequest{City: city.Path(), Name: sessName, ID: id, TTL: ttl}))
}

func runtimeSessionMatchesBead(sp runtime.Provider, sessionName, beadID, instanceToken string) bool {
	if sp == nil {
		return false
	}
	if liveID, err := sp.GetMeta(sessionName, "GC_SESSION_ID"); err == nil {
		liveID = strings.TrimSpace(liveID)
		if liveID != "" {
			return liveID == beadID
		}
	}
	instanceToken = strings.TrimSpace(instanceToken)
	if instanceToken == "" {
		return false
	}
	liveToken, err := sp.GetMeta(sessionName, "GC_INSTANCE_TOKEN")
	if err != nil {
		return false
	}
	return strings.TrimSpace(liveToken) == instanceToken
}

func (m *Manager) createBeadOnly(spec CreateOptions) (Info, error) {
	alias, explicitName := spec.Alias, spec.ExplicitName
	template, title := spec.Template, spec.Title
	command, workDir := spec.Command, spec.WorkDir
	provider, transport := spec.Provider, spec.Transport
	resume := spec.Resume
	extraMeta := spec.ExtraMeta

	alias, err := ValidateAlias(alias)
	if err != nil {
		return Info{}, err
	}
	explicitName, err = ValidateExplicitName(explicitName)
	if err != nil {
		return Info{}, err
	}
	if title == "" {
		title = template
	}
	aliasOwner, _ := m.resolveConfiguredNamedSessionIdentity(alias, extraMeta)
	var info Info
	err = withSessionIdentifierReservationLocks([]string{alias, explicitName}, func() error {
		if err := ensureSessionAliasAvailable(m.store, nil, alias, "", aliasOwner); err != nil {
			return err
		}
		if err := ensureSessionNameAvailableForSelfAndOwner(m.store, explicitName, "", aliasOwner); err != nil {
			return err
		}

		var sessionKey string
		if resume.SessionIDFlag != "" {
			generatedKey, genErr := GenerateSessionKey()
			if genErr != nil {
				return fmt.Errorf("generating session key: %w", genErr)
			}
			sessionKey = generatedKey
		}

		meta := map[string]string{
			"template":           template,
			"state":              string(StateStartPending),
			"provider":           provider,
			"work_dir":           workDir,
			"command":            command,
			"resume_flag":        resume.ResumeFlag,
			"resume_style":       resume.ResumeStyle,
			"resume_command":     resume.ResumeCommand,
			"session_id_flag":    resume.SessionIDFlag,
			"generation":         fmt.Sprintf("%d", DefaultGeneration),
			"continuation_epoch": fmt.Sprintf("%d", DefaultContinuationEpoch),
			"instance_token":     NewInstanceToken(),
		}
		if alias != "" {
			meta["alias"] = alias
		}
		if normalizedTransport := normalizeTransport(provider, transport); normalizedTransport != "" {
			meta["transport"] = normalizedTransport
		}
		if sessionKey != "" {
			meta["session_key"] = sessionKey
		}
		meta["pending_create_claim"] = "true"
		meta["pending_create_started_at"] = pendingCreateStartedAt(m.now().UTC())
		if explicitName != "" {
			meta["session_name"] = explicitName
			meta["session_name_explicit"] = "true"
		}
		for k, v := range extraMeta {
			meta[k] = v
		}
		m.stampConfiguredNamedSession(meta, alias)
		if meta["session_origin"] == "" {
			meta["session_origin"] = spec.defaultSessionOrigin()
		}
		createdBead, createErr := m.store.Create(beads.Bead{
			Title: title,
			Type:  BeadType,
			Labels: []string{
				LabelSession,
				"template:" + template,
			},
			Metadata: meta,
		})
		if createErr != nil {
			return fmt.Errorf("creating session bead: %w", createErr)
		}
		b := createdBead

		sessName := explicitName
		if sessName == "" {
			sessName = sessionNameFor(b.ID)
			if err := m.store.SetMetadata(b.ID, "session_name", sessName); err != nil {
				_ = m.store.Close(b.ID)
				return fmt.Errorf("storing session name: %w", err)
			}
		}
		if b.Metadata == nil {
			b.Metadata = make(map[string]string)
		}
		b.Metadata["session_name"] = sessName

		info = m.infoFromBead(b)
		return nil
	})
	if err != nil {
		return Info{}, err
	}
	return info, nil
}

// Attach attaches the user's terminal to the session. If the session is
// dormant, it is resumed first using resumeCommand, consuming the operator's
// hold when by is an operator (CONTRACT v5.9 D8). If the tmux session died
// (active bead but no process), it is restarted.
func (m *Manager) Attach(ctx context.Context, by Actor, id string, resumeCommand string, hints runtime.Config) error {
	if err := m.checkStarter(by); err != nil {
		return err
	}
	return withSessionStartLock(ctx, id, func() error {
		b, sessName, err := m.sessionBead(id)
		if err != nil {
			return err
		}
		if err := m.ensureRunning(ctx, by, id, b, sessName, resumeCommand, hints, false); err != nil {
			return err
		}

		return m.sp.Attach(sessName)
	})
}

// suspendRollback is the restore of a failed stop's suspend w over the row
// meta reads now: nothing unless meta still carries the suspend's stamp, and
// then Was for each key w changed that meta still reads as w wrote it.
// rollbackSuspend writes suspendRollback on a fresh read, fenced.
func (m *Manager) rollbackSuspend(id string, suspended DispositionWrite) error {
	_, err := m.PersistedStore().UpdateMetadataFenced(id, operatorSuspendAttempts, func(_ Info, p PersistedResponse) MetadataPatch {
		return suspendRollback(id, suspended, p.Metadata)
	})
	return err
}

// stampSoftSuspend writes a suspend that holds nothing (the chat idle
// auto-suspend, the city stop sweep): patch's state and stamp.
func (m *Manager) stampSoftSuspend(id string, patch MetadataPatch) error {
	if err := m.store.Update(id, beads.UpdateOpts{Metadata: map[string]string(patch)}); err != nil {
		return fmt.Errorf("updating suspension state: %w", err)
	}
	return nil
}

func suspendRollback(id string, w DispositionWrite, meta map[string]string) MetadataPatch {
	if w.Wrote == nil || meta["suspended_at"] != w.Wrote["suspended_at"] {
		return nil
	}
	restore := MetadataPatch{}
	for k, v := range LifecycleOnly(w.Wrote) {
		if meta[k] == v && w.Was[k] != v {
			restore[k] = w.Was[k]
		}
	}
	// The class keys' undo is the Suspend cell's.
	return UndoDisposition(w.Was, w.Wrote, meta).Into(id, restore)
}

// suspendIntent distinguishes an operator's explicit, targeted suspend from the
// city-shutdown sweep (ActorSweep). `gc stop` / `gc restart` issue suspend
// across every session bead with no state pre-filter, so the sweep needs
// latitude on states that have no live turn to suspend. An operator naming ONE session does not:
// for them a state that cannot be suspended must still say so rather than
// quietly killing a runtime under a different name.
type suspendIntent int

const (
	// suspendIntentOperator is a targeted, operator-initiated suspend.
	suspendIntentOperator suspendIntent = iota
	// suspendIntentShutdown is the city stop/restart sweep.
	suspendIntentShutdown
	// suspendIntentIdle is the chat idle auto-suspend: the operator's
	// transition rules, but no hold, so any wake brings the session back.
	suspendIntentIdle
)

// Suspend saves session state and kills the runtime session, under by's
// runtime lease mode. This is the targeted form: a state the machine cannot
// suspend returns ErrIllegalTransition rather than tearing a runtime down
// anyway.
//
// soft is the chat idle auto-suspend ([chat_sessions] idle_timeout): it
// follows the same transition rules and clears a pending wake, but writes no
// hold, so the controller's next wake reason resumes the session; an
// already-suspended row is left as it is.
//
// An ActorSweep suspend is the city stop/restart sweep's, which issues
// suspend across every session bead with no state pre-filter and takes no
// runtime lease. It additionally tolerates a draining seat: rejecting those
// with an illegal transition made every restart SKIP them, so they survived
// as live panes still holding their pool slot names (ga-rxhu2). The runtime
// is torn down and the bead is left in draining for the drain machinery or
// the reconciler to finish. A creating seat gets the same sweep-only
// teardown, also writing nothing: the row is its start's, and the
// last_woke_at its PreWake stamped is what keeps the next start's
// stuck-creating reap from closing a start the stop cut short.
func (m *Manager) Suspend(ctx context.Context, by Actor, id string, soft bool) error {
	if err := m.checkActor(by); err != nil {
		return err
	}
	intent := suspendIntentOperator
	switch {
	case by.Kind == ActorSweep:
		intent = suspendIntentShutdown
	case soft:
		intent = suspendIntentIdle
	}
	return withSessionStartLock(ctx, id, func() error {
		b, sessName, err := m.sessionBead(id)
		if err != nil {
			return err
		}
		// Closed beads are terminal; mutating lifecycle metadata after
		// close produces impossible status=closed + live-state rows.
		if b.Status == "closed" {
			return &IllegalTransitionError{From: StateClosed, Command: CmdSuspend}
		}
		current := State(b.Metadata["state"])
		if current == StateSuspended {
			// An operator's suspend of a suspended row writes the hold (a
			// suspended state alone, as the shutdown sweep leaves it, does not
			// stop legacy's assigned-work wake), or stamps the one in force
			// again; the runtime is already down.
			if intent == suspendIntentOperator {
				_, err := m.PersistedStore().OperatorSuspend(id, m.now())
				return err
			}
			return nil
		}
		// An operator's suspend, and the idle auto-suspend, stop the runtime
		// under its lease, taken before any write; the city stop sweep takes
		// none (it stops every runtime).
		if intent != suspendIntentShutdown {
			release, err := m.leaseForStop(ctx, by, id, sessName, 0)
			if err != nil {
				return err
			}
			defer release()
		}
		// failed-create is a create-rollback terminal state: the create never
		// reached creation_complete, so there is no live turn to suspend — only
		// a possibly-leaked runtime process to tear down. `gc stop` issues
		// suspend on every session bead (no state pre-filter), and under a
		// backing-store outage the reconciler cannot reap failed-create beads
		// (its close path requires a reachable store), so suspend is the only
		// thing that can clear the leaked process. Tear the runtime down
		// best-effort and report success rather than rejecting with an
		// illegal-transition error that blocks `gc stop` city-wide (#2597). The
		// bead is left in failed-create for the reconciler to reap once the
		// store is reachable again.
		//
		// Limitation: explicit-named beads whose rollback already cleared
		// session_name (rollbackPendingCreate in
		// cmd/gc/session_lifecycle_parallel.go) fall back to the synthetic
		// sessionNameFor(id) here, so this Stop targets the synthetic name
		// rather than the original explicit name and the leak under the
		// original name persists. That is a strict improvement over the pre-fix
		// state (suspend rejected outright, runtime leaked, `gc stop` blocked
		// city-wide); preserving the original name across rollback for cleanup
		// is tracked as follow-up.
		if current == StateFailedCreate {
			if strings.TrimSpace(sessName) != "" {
				_ = m.sp.Stop(sessName) // best-effort: tear down any leaked runtime
			}
			return nil
		}
		// draining is the same shape of problem as failed-create above, but only
		// for the SHUTDOWN sweep: `gc stop` and `gc restart` issue suspend on every
		// session bead with no state pre-filter, so rejecting draining with an
		// illegal-transition error made every restart SKIP the draining seats. They
		// survived as live panes still holding their pool slot names, which is
		// precisely what starves the pool (ga-rxhu2).
		//
		// Scoped to the sweep on purpose. A targeted operator suspend of a draining
		// seat still returns the illegal transition: the arm below has none of the
		// gates the reconciler's terminal escalation insists on for the same class
		// of kill (no assigned-work probe, no token fence, no confirm-dead), so
		// letting an operator reach it would turn POST /suspend into an ungated
		// mid-drain kill that reports success while the row stays draining and
		// CmdWake cannot bring it back.
		//
		// The early return deliberately writes NO state. A drain is not a
		// suspension: `state` stays draining so the drain machinery can finish it
		// or the reconciler can reap it, and the drain reason survives the stop.
		// For the same reason this is NOT a StateDraining -> StateSuspended edge in
		// the transition table — suspended is still an OPEN row, so the edge would
		// release no pool name while silently losing the drain. Only a close frees
		// the name, and CmdClose is already legal from draining.
		if current == StateDraining && intent == suspendIntentShutdown {
			return m.tearDownRuntimeForSuspend(sessName)
		}
		// creating is the same shape of problem as draining above, and likewise
		// only for the SHUTDOWN sweep: only a start's commit moves its row from
		// creating to active, after the provider's Start returns, and the city
		// stop cancels its starts first, so the sweep can reach a live runtime
		// whose row still reads creating (a forced stop's late re-list can reach
		// one whose Start has not returned). Rejecting it here made the stop fail
		// and the runtime survive the shutdown.
		//
		// Scoped to the sweep on purpose: an operator naming ONE session in creating
		// still gets the illegal transition (TestConformance_SuspendStillRejectsOtherIllegalStates).
		// Idle auto-suspend of creating is refused the same way.
		//
		// The early return writes NOTHING, last_woke_at included. The row belongs
		// to its start: a start the stop canceled never commits it active, so
		// the next controller start settles the row the sweep leaves, and the
		// last_woke_at PreWake stamped is the marker it reads. With it, the
		// stuck-creating reap keeps a claimless row for the reconciler to
		// relaunch (mc-5a1ma), and a pending create keeps its started-create
		// lease rather than the 10-minute never-started one. A `gc rig restart`
		// sweep runs beside a live controller, so its stop can land under a
		// start still in flight, which settles the row as it does any runtime
		// that dies under it (SESSION-START-026).
		if current == StateCreating && intent == suspendIntentShutdown {
			return m.tearDownRuntimeForSuspend(sessName)
		}
		// Normalize legacy/aliased states (empty and awake both mean active)
		// after the failed-create pre-check above, preserving closed-guard-
		// first ordering.
		current = canonicalLifecycleState(current)
		// drained -> suspended is the operator's alone. The shutdown sweep
		// and the idle auto-suspend write no hold, so moving a drained row to
		// suspended would only lose its drain; they still refuse it.
		if current == StateDrained && intent != suspendIntentOperator {
			return &IllegalTransitionError{From: current, Command: CmdSuspend}
		}
		if _, err := Transition(current, CmdSuspend); err != nil {
			return err
		}

		// Every intent clears last_woke_at before the runtime goes: a tick
		// that sees the dead runtime would otherwise classify this deliberate
		// stop as a rapid crash or churn of that wake and discard the
		// conversation the next wake resumes.

		// An operator's suspend is the disposition's Suspend cell, fenced,
		// and written BEFORE the runtime goes: the user hold keeps legacy's
		// assigned-work wake and its heartbeat crash recovery from undoing it,
		// so a tick between the write and the stop drains the row instead of
		// restarting it. It supersedes any pending wake request (D7) and
		// clears the wake stamp in the same write. A failed stop restores the
		// row, the stamp with it.
		if intent == suspendIntentOperator {
			suspended, err := m.PersistedStore().operatorSuspend(id, m.now(), operatorSuspendStopLife)
			if err != nil {
				return fmt.Errorf("updating suspension state: %w", err)
			}
			if err := m.tearDownRuntimeForSuspend(sessName); err != nil {
				// The runtime is still live: restore what the suspend wrote, as
				// a failed kill's rollback does, so the row never reads
				// suspended over a live runtime. Decided on a fresh read and
				// fenced: only while the row still carries this suspend's
				// stamp, and only the keys the suspend changed that still read
				// as it wrote them, so a write since (a wait, a quarantine)
				// stands.
				if rbErr := m.rollbackSuspend(id, suspended); rbErr != nil {
					return fmt.Errorf("%w (restoring the row: %w)", err, rbErr)
				}
				return err
			}
			return nil
		}

		// The soft and sweep suspends write their state after the stop, so
		// the stamp is cleared first, whatever stamp the row carries by then.
		// A failed stop restores the stamp it cleared.
		cleared, err := m.clearWakeStamp(id)
		if err != nil {
			return fmt.Errorf("clearing wake stamp for suspend: %w", err)
		}
		if err := m.tearDownRuntimeForSuspend(sessName); err != nil {
			if rbErr := m.restoreWakeStamp(id, cleared); rbErr != nil {
				return fmt.Errorf("%w (restoring wake stamp: %w)", err, rbErr)
			}
			return err
		}

		// Update state and suspension timestamp together so stores with a
		// write-through cache preserve one coherent lifecycle transition. The
		// idle auto-suspend supersedes a pending wake (D7) but holds nothing;
		// the shutdown sweep leaves the wake for the next start.
		patch := MetadataPatch{
			"state":        string(StateSuspended),
			"slept_at":     "",
			"sleep_reason": "",
		}
		if intent == suspendIntentIdle {
			for k, v := range ClearWakeRequestPatch() {
				patch[k] = v
			}
		}
		// The stamp is the disposition's SuspendSoft cell (no hold).
		patch = CellInto(id, b.Metadata, by.Kind, DispEvent{Kind: EvSuspendSoft}, m.now(), patch)
		return m.stampSoftSuspend(id, patch)
	})
}

// clearWakeStamp clears last_woke_at, fenced on a fresh read, and returns
// the stamp it cleared ("" when the row carried none). A stamp written since
// the caller's read is the one cleared, so the stop that follows never runs
// with a wake stamp set. Every attempt lost to a concurrent writer returns an
// error and clears nothing: the caller must not stop the runtime.
func (m *Manager) clearWakeStamp(id string) (string, error) {
	cleared := ""
	err := m.updateWakeStamp(id, func(current string) (string, bool) {
		cleared = current
		return "", current != ""
	})
	return cleared, err
}

// restoreWakeStamp puts back the stamp clearWakeStamp cleared, fenced on a
// fresh read, only while the row still carries none: a stamp written since
// (a new wake) stands.
func (m *Manager) restoreWakeStamp(id, stamp string) error {
	err := m.updateWakeStamp(id, func(current string) (string, bool) {
		return stamp, stamp != "" && current == ""
	})
	return err
}

// updateWakeStamp writes the last_woke_at next decides from the row's current
// stamp, fenced on a fresh read. next returning false writes nothing. Every
// attempt lost to a concurrent writer is an error.
func (m *Manager) updateWakeStamp(id string, next func(current string) (string, bool)) error {
	decided := false
	wrote, err := m.PersistedStore().UpdateMetadataFenced(id, operatorSuspendAttempts, func(_ Info, p PersistedResponse) MetadataPatch {
		to, write := next(p.Metadata["last_woke_at"])
		decided = !write
		if !write {
			return nil
		}
		return MetadataPatch{"last_woke_at": to}
	})
	if err != nil {
		return err
	}
	if !wrote && !decided {
		return fmt.Errorf("session %q: wake stamp lost to concurrent writes; retry", id)
	}
	return nil
}

// tearDownRuntimeForSuspend kills the runtime session for a suspend. Stop is
// provider-idempotent, so it is called even when liveness already reports false;
// tmux remain-on-exit panes can be non-running but still need their session
// artifact removed. It stops through runtime.StopForCleanup: a suspend only
// needs the session gone, and a tmux server confirmed dead has nothing left
// running even while a cached IsRunning still lists the session. An
// unconfirmed missing-server answer, such as a live server whose socket file
// was deleted, still fails the stop.
//
// A Stop failure is suppressed ONLY when the runtime did not report a live
// process beforehand (historical Suspend semantics: cleanup of an already-dead
// session is best-effort). A failure to tear down a runtime that WAS live is
// reported: callers treat a nil return as "the seat stopped" — stopTargetsBounded
// prints "Stopped agent", counts it, and records SessionStopped — so swallowing
// it would make `gc stop` claim success over a pane that is still alive holding
// its pool slot name, which is the exact condition this whole change exists to
// surface.
func (m *Manager) tearDownRuntimeForSuspend(sessName string) error {
	if strings.TrimSpace(sessName) == "" {
		return nil
	}
	running := m.sp.IsRunning(sessName)
	err := runtime.StopForCleanup(m.sp, sessName)
	if err != nil && !running {
		err = nil
	}
	if err != nil {
		return fmt.Errorf("stopping runtime session: %w", err)
	}
	return nil
}

// RequestFreshRestart marks a session for a controller-owned fresh restart
// without closing its bead or clearing resume metadata immediately.
// RequestFreshRestart asks the controller to restart a session with fresh
// provider conversation state.
//
// It records the intent only. Rotation belongs to whichever start path picks
// the session up, because this is NOT the only way a reset is requested: the
// reconciler writes the same continuation_reset_pending marker directly when it
// processes restart_requested, never routing through here. Rotating at request
// time would therefore rotate on this path and not on that one. Every start
// path consumes the marker exactly once instead (preWakeCommit for the
// controller, commitPendingContinuationReset for Submit/Send/Attach/Start), so
// the epoch advances once per reset however the reset was asked for.
func (m *Manager) RequestFreshRestart(id string) error {
	return withSessionMutationLock(id, func() error {
		if _, _, err := m.sessionBead(id); err != nil {
			return err
		}
		return m.store.SetMetadataBatch(id, map[string]string{
			"restart_requested":          "true",
			"continuation_reset_pending": "true",
			ResetCommittedAtKey:          m.now().UTC().Format(time.RFC3339),
		})
	})
}

// Close ends a conversation permanently.
func (m *Manager) Close(ctx context.Context, by Actor, id string) error {
	_, err := m.CloseDetailed(ctx, by, id)
	return err
}

// CloseDetailed ends a conversation permanently and reports cleanup
// artifacts. It stops the runtime under by's runtime lease mode.
func (m *Manager) CloseDetailed(ctx context.Context, by Actor, id string) (CloseResult, error) {
	if err := m.checkActor(by); err != nil {
		return CloseResult{}, err
	}
	result := CloseResult{}
	err := withSessionStartLock(ctx, id, func() error {
		b, sessName, err := m.loadSessionBead(id, true)
		if err != nil {
			return err
		}
		if b.Status == "closed" {
			_ = clearRuntimeMCPServersSnapshot(m.cityPath, id)
			return nil // idempotent: already closed
		}
		// CmdClose is legal from any non-none state; this is effectively a
		// documentation check that will catch future table changes. The
		// canonicalizer treats empty metadata state as StateActive for
		// bootstrap beads and the reconciler's StateAwake alias as StateActive
		// so already-awake beads can close cleanly.
		current := canonicalLifecycleState(State(b.Metadata["state"]))
		if _, err := Transition(current, CmdClose); err != nil {
			return err
		}
		release, err := m.leaseForStop(ctx, by, id, sessName, 0)
		if err != nil {
			return err
		}
		defer release()

		// Stop the live runtime before marking the bead closed. Close is a
		// cleanup path, so it absorbs a missing-session or missing-server
		// answer via runtime.StopForCleanup — otherwise a session bead for an
		// intentionally stopped city could never be closed once the city's
		// tmux server is down. A genuine terminate failure still propagates,
		// even beside such an answer, and leaves the bead open rather than
		// reporting a "closed but still running" session; swallowing that
		// previously masked exactly that wedge.
		//
		// Route-table hygiene is the provider's own concern: whether a stop
		// clears a stale ACP route entry is not something this call site can
		// observe or rely on.
		if err := runtime.StopForCleanup(m.sp, sessName); err != nil {
			return fmt.Errorf("stopping runtime for session %s: %w", id, err)
		}
		nudgeIDs, capped, err := NewStore(m.store).CancelWaits(context.Background(), id, time.Now().UTC())
		if err != nil {
			log.Printf("session %s: closing after wait cancellation lookup failed: %v", id, err)
		}
		if capped {
			log.Printf("session %s: closing after capped wait cancellation lookup", id)
		}
		result.WaitNudgeIDs = append(result.WaitNudgeIDs, nudgeIDs...)
		// One terminal close (op.close): the holds go as a retired row's (the
		// disposition's Retire cell), with the wake pin and a configured
		// named session's identifiers, on the incarnation this close stopped.
		terminal := retiredIdentifiersPatch(b)
		terminal["pin_awake"] = ""
		maps.Copy(terminal, UsageClosePatch(m.now()))
		terminal = CellInto(id, b.Metadata, ActorController, DispEvent{Kind: EvRetire}, m.now(), terminal)
		// Past a kill fence: the operator's close ends the session a kill was
		// tearing down, as it did before CommitClose.
		res, err := NewStore(m.store).CommitClose(Decide(infoFromPersistedBead(b), FactsOpClose), terminal, m.now(), CommitPastKillFence(), CommitAsOperator())
		switch {
		case err != nil:
			return fmt.Errorf("closing session %s: %w", id, err)
		case res == CommitMoved:
			return fmt.Errorf("closing session %s: %w", id, ErrSessionCloseSuperseded)
		case res == CommitContended:
			return fmt.Errorf("closing session %s: lost the revision fence %d times", id, operatorSuspendAttempts)
		case res != CommitLanded && res != CommitClosed:
			return fmt.Errorf("closing session %s: refused (%s)", id, res)
		}
		_ = clearRuntimeMCPServersSnapshot(m.cityPath, id)
		return nil
	})
	return result, err
}

// retiredIdentifiersPatch frees a configured named session's identifiers on
// its close: its aliases, runtime name and canonical identity record, as
// RetireNamedSessionPatch does. Recognized by flag OR identity, so a
// partially-tagged bead (identity recorded, boolean flag absent) still
// releases its reserved runtime name instead of stranding it and blocking
// respawn (ga-841). Any other row's is empty.
func retiredIdentifiersPatch(b beads.Bead) MetadataPatch {
	if !wasConfiguredNamedSession(b) {
		return MetadataPatch{}
	}
	patch := MetadataPatch(UpdatedAliasMetadata(b.Metadata, ""))
	patch["session_name"] = ""
	patch["session_name_explicit"] = ""
	patch["pending_create_claim"] = ""
	patch["pending_create_started_at"] = ""
	freeCanonicalIdentityMetadata(patch)
	return patch
}

// Kill force-kills the runtime process for a session without changing bead
// state. This is intended for manual intervention; the reconciler will detect
// the dead process and restart it according to the session's lifecycle rules.
// Like Close, it is a cleanup path: a runtime that is already gone when Kill
// stops it is the outcome Kill was asked for, so it reports success rather
// than surfacing the provider's "nothing to stop" answer to the operator. A
// session whose state is not live and whose runtime is not running is
// refused before the stop with ErrSessionInactive, wrapped; each caller
// decides whether that already satisfies its request.
//
// It runs under the session's runtime lease: by.Lease, or one taken in by's
// mode, an operator's waited for up to RuntimeLeaseOperatorWait.
func (m *Manager) Kill(ctx context.Context, by Actor, id string) error {
	if err := m.checkActor(by); err != nil {
		return err
	}
	b, sessName, err := m.sessionBead(id)
	if err != nil {
		return err
	}
	// Accept any state where a runtime process could plausibly exist.
	// The reconciler uses "awake" as equivalent to "active", and metadata
	// state can lag behind reality, so also check provider liveness, on a
	// fresh read: a cached IsRunning (tmux's state cache) can read a runtime
	// that just came up gone, and a kill-fenced row (asleep) would then be
	// refused while its runtime runs.
	state := State(b.Metadata["state"])
	switch state {
	case StateActive, StateStartPending, StateCreating, StateDraining, StateAwake:
		// Known live states — proceed.
	default:
		if m.runtimeConfirmedGone(ctx, sessName) {
			return fmt.Errorf("session %s: %w", id, ErrSessionInactive)
		}
	}
	release, err := m.leaseForStop(ctx, by, id, sessName, operatorLeaseWait)
	if err != nil {
		return err
	}
	defer release()
	if err := m.killPremiseHolds(ctx, id); err != nil {
		return err
	}
	return runtime.StopForCleanup(m.sp, sessName)
}

// ConfirmCreation transitions a session from creating to active after the
// runtime process has been confirmed alive. Idempotent: returns nil if the
// session is already active.
func (m *Manager) ConfirmCreation(id string) error {
	return withSessionMutationLock(id, func() error {
		cmdLegal, err := m.checkTransition(id, CmdReady, StateActive)
		if err != nil {
			return err
		}
		if !cmdLegal {
			return nil // idempotent: already active
		}
		return m.store.SetMetadataBatch(id, ConfirmStartedPatch(time.Now()))
	})
}

// checkTransition reads the current state of session id and reports whether
// cmd is legal. Empty state metadata is treated as StateActive for legacy
// bootstrap beads (pre-metadata upgrades). Closed beads are terminal and
// reject any lifecycle mutation (callers should use the dedicated Close
// idempotency branch, not a lifecycle transition). Returns:
//   - cmdLegal: true if the command produces a real transition, false if
//     the session is already in targetState (idempotent no-op)
//   - err: *IllegalTransitionError wrapping ErrIllegalTransition when the
//     command is neither legal nor a no-op
//
// MUST be called while holding withSessionMutationLock(id).
func (m *Manager) checkTransition(id string, cmd TransitionCommand, targetState State) (bool, error) {
	b, _, err := m.sessionBead(id)
	if err != nil {
		return false, err
	}
	// Closed beads are terminal. Mutating lifecycle metadata after close
	// would produce impossible status=closed + live-state combinations
	// that the reconciler misreads. Surface a clear illegal-transition
	// error instead of silently mutating.
	if b.Status == "closed" {
		return false, &IllegalTransitionError{From: StateClosed, Command: cmd}
	}
	current := canonicalLifecycleState(State(b.Metadata["state"]))
	if current == targetState {
		return false, nil
	}
	if _, err := Transition(current, cmd); err != nil {
		return false, err
	}
	return true, nil
}

// Rename updates the title of a chat session.
func (m *Manager) Rename(id, title string) error {
	return m.UpdatePresentation(id, &title, nil)
}

// UpdatePresentation updates user-facing session attributes. A blank or
// whitespace-only title is refused with ErrInvalidSessionTitle before any
// lock or store work, so neither half of a combined title+alias update lands.
func (m *Manager) UpdatePresentation(id string, title *string, alias *string) error {
	if title != nil {
		if err := ValidateTitle(*title); err != nil {
			return err
		}
	}
	return withSessionMutationLock(id, func() error {
		b, sessName, err := m.loadSessionBead(id, true)
		if err != nil {
			return err
		}
		currentAlias := strings.TrimSpace(b.Metadata["alias"])
		var nextAlias string
		if alias != nil {
			validated, err := ValidateAlias(*alias)
			if err != nil {
				return err
			}
			nextAlias = validated
			if strings.TrimSpace(b.Metadata["configured_named_session"]) == "true" && nextAlias != currentAlias {
				return fmt.Errorf("configured named session alias is immutable while config-managed")
			}
		}
		update := beads.UpdateOpts{}
		if title != nil {
			update.Title = title
		}
		if alias != nil {
			return withSessionAliasReservationLock(nextAlias, func() error {
				if nextAlias != currentAlias {
					if err := ensureSessionAliasAvailable(m.store, nil, nextAlias, id, ""); err != nil {
						return err
					}
				}
				update.Metadata = UpdatedAliasMetadata(b.Metadata, nextAlias)
				runtimeInfo := m.infoFromBead(b)
				runtimeInfo.SessionName = sessName
				nextRuntimeInfo := runtimeInfo
				nextRuntimeInfo.Alias = nextAlias
				runtimeRunning := sessName != "" && m.sp != nil && m.sp.IsRunning(sessName)
				if runtimeRunning {
					if err := SyncRuntimeAlias(m.sp, nextRuntimeInfo); err != nil {
						return fmt.Errorf("updating runtime alias: %w", err)
					}
				}
				if err := m.store.Update(id, update); err != nil {
					if runtimeRunning {
						if rollbackErr := SyncRuntimeAlias(m.sp, runtimeInfo); rollbackErr != nil {
							log.Printf("session %s: restoring runtime alias %q on %s failed: %v", id, currentAlias, sessName, rollbackErr)
						}
					}
					return err
				}
				return nil
			})
		}
		return m.store.Update(id, update)
	})
}

// UpdateTemplateOverrides merges option overrides into the session metadata.
func (m *Manager) UpdateTemplateOverrides(id string, updates map[string]string) (map[string]string, error) {
	var merged map[string]string
	err := withSessionMutationLock(id, func() error {
		b, sessName, err := m.loadSessionBead(id, true)
		if err != nil {
			return err
		}
		state := State(b.Metadata["state"])
		if IsTemplateOverrideRuntimeActive(state) || templateOverrideWakeInFlight(b.Metadata, state, m.now()) || (strings.TrimSpace(sessName) != "" && m.sp != nil && m.sp.IsRunning(sessName)) {
			return fmt.Errorf("%w: template overrides apply only before the next launch", ErrSessionActive)
		}
		overrides, err := ParseTemplateOverrides(b.Metadata)
		if err != nil {
			log.Printf("session %s: repairing malformed template_overrides: %v", id, err)
			overrides = nil
		}
		if overrides == nil {
			overrides = make(map[string]string, len(updates))
		}
		for key, value := range updates {
			overrides[key] = value
		}
		raw, err := json.Marshal(overrides)
		if err != nil {
			return fmt.Errorf("marshal template_overrides: %w", err)
		}
		metadata := map[string]string{"template_overrides": string(raw)}
		for key, value := range updates {
			if key == "initial_message" {
				continue
			}
			metadata[beadmeta.OptionMetadataPrefix+key] = value
		}
		if err := m.store.SetMetadataBatch(id, metadata); err != nil {
			return err
		}
		merged = make(map[string]string, len(overrides))
		for key, value := range overrides {
			merged[key] = value
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return merged, nil
}

// IsTemplateOverrideRuntimeActive reports whether a session state is too live
// for template override changes that only apply on the next launch.
func IsTemplateOverrideRuntimeActive(state State) bool {
	switch state {
	case StateActive, StateAwake, StateStartPending, StateCreating, StateDraining, StateQuarantined:
		return true
	default:
		return false
	}
}

func templateOverrideWakeInFlightGrace() time.Duration {
	return time.Minute + staleKeyDetectDelay + 5*time.Second
}

func templateOverrideWakeInFlight(metadata map[string]string, state State, now time.Time) bool {
	if metadata == nil {
		return false
	}
	switch state {
	case StateFailedCreate, StateDrained, StateArchived:
		return false
	}
	if strings.TrimSpace(metadata["pending_create_claim"]) == "true" {
		return true
	}
	lastWoke := strings.TrimSpace(metadata["last_woke_at"])
	if lastWoke == "" {
		return false
	}
	started, err := time.Parse(time.RFC3339, lastWoke)
	if err != nil {
		return false
	}
	// PreWakePatch records last_woke_at before the reconciler can observe
	// runtime liveness; keep overrides locked out through that startup window.
	return now.UTC().Before(started.UTC().Add(templateOverrideWakeInFlightGrace()))
}

// pruneStateTimestamp returns the timestamp that PruneDetailed compares
// against its cutoff for a session in the given state. Suspended sessions keep
// the historical CreatedAt fallback for legacy beads. Asleep sessions normally
// require slept_at; legacy beads without slept_at fall back to a stale
// suspended_at, then to the bead update timestamp when sleep_reason=drained
// is terminal.
func pruneStateTimestamp(b beads.Bead, state State) (time.Time, bool) {
	switch state {
	case StateSuspended:
		if raw := b.Metadata["suspended_at"]; raw != "" {
			if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
				return parsed, true
			}
		}
		return b.CreatedAt, true
	case StateAsleep:
		if ts, ok := parsePruneMetadataTimestamp(b.Metadata, "slept_at"); ok {
			return ts, true
		}
		if strings.TrimSpace(b.Metadata["slept_at"]) != "" {
			return time.Time{}, false
		}
		// Legacy beads written before the suspended->asleep re-projection fix
		// (gastownhall/gascity#5739) carry a stale suspended_at with no slept_at;
		// use it so those already-stuck sessions become prunable too.
		if ts, ok := parsePruneMetadataTimestamp(b.Metadata, "suspended_at"); ok {
			return ts, true
		}
		if strings.TrimSpace(b.Metadata["sleep_reason"]) != "drained" {
			return time.Time{}, false
		}
		if !b.UpdatedAt.IsZero() {
			return b.UpdatedAt, true
		}
		if !b.CreatedAt.IsZero() {
			return b.CreatedAt, true
		}
		return time.Time{}, false
	case StateDrained:
		return parsePruneMetadataTimestamp(b.Metadata, "drain_at")
	default:
		return time.Time{}, false
	}
}

func parsePruneMetadataTimestamp(metadata map[string]string, key string) (time.Time, bool) {
	if metadata == nil {
		return time.Time{}, false
	}
	raw := metadata[key]
	if raw == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

// Prune closes suspended sessions whose suspension time is before the given
// cutoff. Active and already-closed sessions are never pruned.
// Returns the number of sessions pruned.
func (m *Manager) Prune(before time.Time) (int, error) {
	result, err := m.PruneDetailed(before)
	return result.Count, err
}

// PruneDetailed closes terminal-state sessions whose state timestamp is before
// the given cutoff and reports the affected session IDs and queued wait nudges.
// When no states are supplied it defaults to [StateSuspended] for backward
// compatibility. Callers may opt in to asleep or drained cleanup by passing
// StateAsleep or StateDrained. StateDrained also matches legacy
// state=asleep/sleep_reason=drained beads.
func (m *Manager) PruneDetailed(before time.Time, states ...State) (PruneResult, error) {
	if len(states) == 0 {
		states = []State{StateSuspended}
	}
	allowed := make(map[State]struct{}, len(states))
	for _, s := range states {
		allowed[s] = struct{}{}
	}
	all, err := m.store.List(beads.ListQuery{
		Label: LabelSession,
	})
	if err != nil {
		return PruneResult{}, fmt.Errorf("listing sessions: %w", err)
	}
	result := PruneResult{}
	for _, b := range all {
		if !IsSessionBeadOrRepairable(b) {
			continue
		}
		if b.Status == "closed" {
			continue // already closed
		}
		state := State(b.Metadata["state"])
		if !pruneStateAllowed(state, b.Metadata, allowed) {
			continue
		}
		ts, ok := pruneStateTimestamp(b, state)
		if !ok {
			continue
		}
		if !ts.Before(before) {
			continue
		}
		nudgeIDs, capped, err := NewStore(m.store).CancelWaits(context.Background(), b.ID, time.Now().UTC())
		if err != nil && !beads.IsLookupLimitError(err) {
			return result, fmt.Errorf("canceling waits for session %s: %w", b.ID, err)
		}
		if capped || beads.IsLookupLimitError(err) {
			log.Printf("session %s: pruning after capped wait nudge lookup: %v", b.ID, err)
		}
		result.WaitNudgeIDs = append(result.WaitNudgeIDs, nudgeIDs...)
		if err := m.store.Close(b.ID); err != nil {
			return result, fmt.Errorf("closing session %s: %w", b.ID, err)
		}
		result.Count++
		result.SessionIDs = append(result.SessionIDs, b.ID)
	}
	return result, nil
}

func pruneStateAllowed(state State, metadata map[string]string, allowed map[State]struct{}) bool {
	if _, ok := allowed[state]; ok {
		return true
	}
	if state != StateAsleep {
		return false
	}
	if strings.TrimSpace(metadata["sleep_reason"]) != "drained" {
		return false
	}
	_, ok := allowed[StateDrained]
	return ok
}

// Get returns info about a single session. It loads the session bead (allowing
// closed sessions), applies the read-path empty-type heal, and enriches the
// persisted projection with the live runtime overlay (infoFromBead).
func (m *Manager) Get(id string) (Info, error) {
	b, _, err := m.loadSessionBead(id, true)
	if err != nil {
		return Info{}, err
	}
	return m.infoFromBead(b), nil
}

// ObserveRuntimeForInfo reports live provider state for a session whose Info
// has already been loaded by the caller, avoiding a redundant store fetch.
func (m *Manager) ObserveRuntimeForInfo(info Info, processNames []string) (RuntimeObservation, error) {
	obs := RuntimeObservation{SessionName: info.SessionName}
	if strings.TrimSpace(info.SessionName) == "" || m.sp == nil {
		return obs, nil
	}
	liveness, err := runtime.ObserveLivenessWithError(m.sp, info.SessionName, processNames)
	if err != nil {
		return RuntimeObservation{}, err
	}
	obs.Running = liveness.Running
	obs.Alive = liveness.Alive
	if obs.Running {
		attached, err := runtime.IsAttachedWithError(m.sp, info.SessionName)
		if err != nil && runtime.AttachProbeHolds(attached, err) {
			obs.AttachedErr = err
		}
		obs.Attached = attached && err == nil
		lastActive, err := m.sp.GetLastActivity(info.SessionName)
		if errors.Is(err, runtime.ErrRuntimeUnavailable) {
			return RuntimeObservation{}, fmt.Errorf("observe last activity for %q: %w", info.SessionName, err)
		}
		if err == nil {
			obs.LastActive = lastActive
		}
	}
	return obs, nil
}

// List returns all chat sessions, optionally filtered by state and template,
// with the live runtime overlay applied. It is composed over the type+label
// union feed (Store.ListAll) plus the shared filter-then-enrich (ListFromInfos).
//
// This is a deliberate semantic UPGRADE over the retired ListFull, which queried
// by the gc:session label only and silently dropped session beads that had lost
// their label after a crash or schema migration; the union feed surfaces those
// repairable type-lost beads. Every former ListFull/ListFullFromBeads caller
// already pre-fed union rows (via ListAllSessionBeads / the session snapshot), so
// their behavior is unchanged — only a bare List now also sees the type-lost beads.
func (m *Manager) List(stateFilter string, templateFilter string) ([]Info, error) {
	infos, err := m.PersistedStore().ListAll(ListAllOptions{Sort: beads.SortCreatedDesc})
	if err != nil {
		return nil, fmt.Errorf("listing sessions: %w", err)
	}
	return m.ListFromInfos(infos, stateFilter, templateFilter), nil
}

// Peek captures the last N lines of output from the session.
func (m *Manager) Peek(id string, lines int) (string, error) {
	b, sessName, err := m.loadSessionBead(id, true)
	if err != nil {
		return "", err
	}
	if b.Status == "closed" || State(b.Metadata["state"]) == StateSuspended {
		return "", fmt.Errorf("%w: %s", ErrSessionInactive, id)
	}
	return m.sp.Peek(sessName, lines)
}

// infoFromBead converts a bead to an Info struct, enriching the persisted
// projection (InfoFromPersistedBead) with live runtime state. The persisted
// fields come from the shared codec so the manager and the Info-typed domain
// store agree on the storage projection; only the runtime overlay (transport
// detection, ACP routing, stale-state downgrade, attachment/last-active) lives
// here, where the runtime provider is available.
func (m *Manager) infoFromBead(b beads.Bead) Info {
	return m.EnrichInfo(infoFromPersistedBead(b))
}

// EnrichInfo applies the live runtime overlay to a persisted Info projection:
// transport detection, ACP routing, stale-active→asleep downgrade (now
// classified by Info.Liveness), and attachment/last-active. It is the runtime
// half of infoFromBead extracted onto an Info parameter, so a caller that
// already holds a persisted Info (e.g. from Store.ListAll) can enrich it
// without a second bead read. infoFromBead is now exactly
// EnrichInfo(infoFromPersistedBead(b)); that refactoring identity, plus the
// manager's existing Get/List tests, is the oracle.
//
// It reads only Info fields that mirror the exact bead metadata the raw overlay
// cracked (via transportForInfo), so it is byte-identical to the raw overlay.
func (m *Manager) EnrichInfo(info Info) Info {
	sessName := info.SessionName

	if !info.Closed {
		transport, _ := m.transportForInfo(info)
		info.Transport = transport
		_ = m.routeACPIfNeeded(info.Provider, transport, sessName)

		// Surface stale "awake" / "active" beads as dormant immediately.
		// The controller also heals metadata on the next tick. Liveness
		// classifies what the classification found: a runtime the provider
		// vouches for keeps its active state, and a runtime the provider
		// cannot observe takes the same downgrade as an observed absence —
		// Liveness records that that downgrade is a guess, not an observation.
		if m.sp != nil && info.State == StateActive {
			info.Liveness = classifyActiveRuntime(m.sp, sessName)
			if info.Liveness != LivenessRunning {
				info.State = StateAsleep
			}
		}
	}

	// Enrich with live runtime state if active.
	if info.State == StateActive && m.sp != nil {
		info.Attached = m.sp.IsAttached(sessName)
		if t, err := m.sp.GetLastActivity(sessName); err == nil && !t.IsZero() {
			info.LastActive = t
		}
	}

	return info
}

// classifyActiveRuntime classifies the runtime of an open session recorded
// active. LivenessRunning when the provider vouches for a live runtime — its
// IsRunning read, or the error-aware liveness read when the session started
// between the two — with no error-aware read taken on top of a vouch.
// LivenessNotRunning for an observed absence: an error wrapping
// ErrSessionNotFound and not ErrRuntimeUnavailable, a dead pane (Corpse, which
// only a read that saw the session listed reports), or a nil-error
// not-running read that runtimeAbsenceConfirmed accepts. LivenessUnobserved
// when the runtime could not tell: any other error (one wrapping
// ErrRuntimeUnavailable stays unknown, SESSION-RUNTIME-009), or a not-running
// read runtimeAbsenceConfirmed does not accept. Whether the routed leaf
// reports its read failures is read before the error-aware read it vouches
// for: an exec pack that declares observe.v1 answers that read with its
// legacy is-running while a failed handshake is cached, and a handshake retry
// that succeeds during or after the read turns the capability on. The
// capability never turns off, so the value read first can be stale only in
// the safe direction, as runtime.ListRunningWithAttestation's attestation
// read before its listing is.
func classifyActiveRuntime(sp runtime.Provider, sessName string) Liveness {
	if sp.IsRunning(sessName) {
		return LivenessRunning
	}
	leaf, _, known := runtime.ResolveBackend(sp, sessName)
	leafReportsFailures := known && runtime.ReportsLivenessFailures(leaf)
	obs, err := runtime.ObserveLivenessWithError(sp, sessName, nil)
	if err != nil {
		if errors.Is(err, runtime.ErrSessionNotFound) && !errors.Is(err, runtime.ErrRuntimeUnavailable) {
			return LivenessNotRunning
		}
		return LivenessUnobserved
	}
	if obs.Running {
		return LivenessRunning
	}
	if obs.Corpse || runtimeAbsenceConfirmed(sp, sessName, leafReportsFailures) {
		return LivenessNotRunning
	}
	return LivenessUnobserved
}

// runtimeAbsenceConfirmed reports whether a nil-error not-running answer of
// the error-aware liveness read of name is an observed absence.
// leafReportsFailures is whether the leaf a known route serves name from
// (runtime.ResolveBackend) reported its read failures
// (runtime.ReportsLivenessFailures: tmux, ACP, subprocess, an exec pack with
// observe.v1, k8s, ssh, t3bridge) before that read was taken; such a leaf
// stands behind its own answer. Any other read can be a bare IsRunning, which
// answers "not running" for a runtime it could not look at (herdr's agent
// query, an exec pack's is-running without observe.v1), so the absence counts
// only when the provider attests its ListRunning complete
// (runtime.ListRunningAttested) and that listing answers without error and
// without name. An unattested listing is not read: it can omit a live session
// without an error (herdr drops a bound session whose lookup failed, and an
// exec pack without observe.v1 lists nothing when its list-running is
// unimplemented). Every listing error refuses, a server-absent one included,
// since this read holds no independent proof of the runtime's death to weigh
// it against.
func runtimeAbsenceConfirmed(sp runtime.Provider, name string, leafReportsFailures bool) bool {
	if leafReportsFailures {
		return true
	}
	if !runtime.ListRunningAttested(sp) {
		return false
	}
	listed, attested, err := runtime.ListRunningWithAttestation(sp, name)
	if err != nil || !attested {
		return false
	}
	for _, n := range listed {
		if strings.TrimSpace(n) == name {
			return false
		}
	}
	return true
}

// EnrichInfos applies EnrichInfo to each element in place and returns the same
// slice, for the list read path (filter the persisted projection first, then
// enrich the survivors — matching ListFullFromBeads' order).
func (m *Manager) EnrichInfos(infos []Info) []Info {
	for i := range infos {
		infos[i] = m.EnrichInfo(infos[i])
	}
	return infos
}

// PersistedStore wraps the manager's underlying store as the session-domain
// front door for persisted reads (Store.ListAll / Store.GetPersistedResponse /
// Store.RepairType). The wrapper holds the exact store value the manager uses,
// so reads observe the same backing and caching as the manager's own store.List;
// per-call construction of the one-field wrapper is safe (spec §7). It is the
// persisted read half of the read model — pair it with EnrichInfo for the live
// overlay (the worker catalog's Get composes exactly that).
func (m *Manager) PersistedStore() *Store {
	return NewStore(m.store)
}

// ListFromInfos filters a pre-loaded persisted Info feed by state and template
// and applies the live runtime overlay to the survivors, returning the enriched
// list. It is the typed pre-fed listing — the Info analog of the retired
// ListFullFromBeads: callers that already hold the union Info feed (the CLI
// session snapshot) reuse it instead of re-scanning the store. Filter-then-enrich
// order matches ListFullFromBeads exactly (the persisted state filter runs on the
// persisted projection, before the runtime stale-active downgrade), and the
// IsSessionBeadOrRepairableInfo guard mirrors the old defensive filter.
func (m *Manager) ListFromInfos(infos []Info, stateFilter, templateFilter string) []Info {
	result := make([]Info, 0, len(infos))
	for _, info := range infos {
		if !IsSessionBeadOrRepairableInfo(info) {
			continue
		}
		if !sessionMatchesFiltersInfo(info, stateFilter, templateFilter) {
			continue
		}
		result = append(result, info)
	}
	return m.EnrichInfos(result)
}

// PersistSessionKey stores a provider resume key on an existing session when
// the key is learned after creation (for example from transcript evidence).
// Existing non-empty keys are preserved.
func (m *Manager) PersistSessionKey(id, sessionKey string) error {
	sessionKey = strings.TrimSpace(sessionKey)
	if id == "" || sessionKey == "" {
		return nil
	}
	return withSessionMutationLock(id, func() error {
		b, _, err := m.sessionBead(id)
		if err != nil {
			return err
		}
		if strings.TrimSpace(b.Metadata["session_key"]) != "" {
			return nil
		}
		if err := m.store.SetMetadata(id, "session_key", sessionKey); err != nil {
			return fmt.Errorf("storing session key: %w", err)
		}
		return nil
	})
}

// MetadataKeyInvocationUsageCursor stores the identity of the most recently
// telemetry-recorded invocation for a session: the provider message id
// (msg_*) when the transcript carries one, otherwise the transcript entry
// UUID. It prevents double-counting of the gc.agent.tokens.* counters
// across prompt operations: handles are rebuilt per gc process, so the
// dedup cursor must live on the session bead, not in memory.
const MetadataKeyInvocationUsageCursor = "invocation_usage_cursor"

// MetadataKeyUsageClosePending marks a session row closed while it may still
// hold an unaccounted awake interval ("true"); see UsageClosePatch.
const MetadataKeyUsageClosePending = "usage_close_pending"

// MetadataKeyUsageClosedAt is the close time (RFC3339Nano) that ends the
// interval a pending usage close accounts; see UsageClosePatch.
const MetadataKeyUsageClosedAt = "usage_closed_at"

// MetadataKeyUsageClosedAwakeStartedAt is the awake_started_at of the interval
// a pending usage close ended, kept by the row's reopen; see UsageReopenPatch.
const MetadataKeyUsageClosedAwakeStartedAt = "usage_closed_awake_started_at"

// MetadataKeyUsageClosedSessionKey is the session_key of the interval a pending
// usage close ended, kept by the row's reopen; see UsageReopenPatch.
const MetadataKeyUsageClosedSessionKey = "usage_closed_session_key"

// PersistInvocationUsageCursor stores the invocation-usage telemetry cursor
// on an existing session. Unlike PersistSessionKey it overwrites any
// existing value — the cursor advances with every recorded invocation.
// A closed session is accepted: the usage lane sweeps a closed row's last
// interval, and its cursor must advance past the turns it billed.
// Empty id or cursor is a no-op.
func (m *Manager) PersistInvocationUsageCursor(id, cursor string) error {
	cursor = strings.TrimSpace(cursor)
	if id == "" || cursor == "" {
		return nil
	}
	return withSessionMutationLock(id, func() error {
		if _, _, err := m.loadSessionBead(id, true); err != nil {
			return err
		}
		if err := m.store.SetMetadata(id, MetadataKeyInvocationUsageCursor, cursor); err != nil {
			return fmt.Errorf("storing invocation usage cursor: %w", err)
		}
		return nil
	})
}

// sessionNameFor derives the tmux session name from a bead ID.
// Uses the "s-" prefix to avoid collision with agent sessions.
func sessionNameFor(beadID string) string {
	return "s-" + strings.ReplaceAll(beadID, "/", "--")
}

// BuildResumeCommand constructs the resume command from stored session info.
// Priority: explicit ResumeCommand (with {{.SessionKey}} expansion) >
// ResumeFlag/ResumeStyle auto-construction > stored command as-is.
func BuildResumeCommand(info Info) string {
	// Explicit resume_command takes precedence.
	if info.ResumeCommand != "" && info.SessionKey != "" {
		return strings.ReplaceAll(info.ResumeCommand, "{{.SessionKey}}", info.SessionKey)
	}

	if info.ResumeFlag == "" || info.SessionKey == "" {
		// Provider doesn't support resume or no key — use stored command.
		if info.ResumeFlag != "" {
			// The provider CAN resume but we never captured a session key, so
			// this "resume" silently starts a fresh conversation. Usually means
			// the provider spec has no session_id_flag and nothing persisted a
			// key from the provider side.
			log.Printf("session %s: resume requested but no session key; starting fresh session (provider=%s resume_flag=%s)", info.ID, info.Provider, info.ResumeFlag)
		}
		cmd := info.Command
		if cmd == "" {
			cmd = info.Provider
		}
		return cmd
	}

	// Build resume command based on style.
	cmd := info.Command
	if cmd == "" {
		cmd = info.Provider
	}
	switch info.ResumeStyle {
	case "subcommand":
		// Insert subcommand after the binary name:
		//   "codex --model o3" → "codex resume <key> --model o3"
		parts := strings.SplitN(cmd, " ", 2)
		if len(parts) == 2 {
			return parts[0] + " " + info.ResumeFlag + " " + info.SessionKey + " " + parts[1]
		}
		return cmd + " " + info.ResumeFlag + " " + info.SessionKey
	default: // "flag"
		// command --resume <key> (e.g., claude --resume <uuid>)
		return cmd + " " + info.ResumeFlag + " " + info.SessionKey
	}
}

// mergeEnv merges two env maps, with override taking precedence.
func mergeEnv(base, override map[string]string) map[string]string {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	merged := make(map[string]string)
	for k, v := range base {
		merged[k] = v
	}
	for k, v := range override {
		merged[k] = v
	}
	return merged
}

// GenerateSessionKey creates a random UUID v4 for session identification.
func GenerateSessionKey() (string, error) {
	var uuid [16]byte
	if _, err := rand.Read(uuid[:]); err != nil {
		return "", fmt.Errorf("reading random bytes: %w", err)
	}
	uuid[6] = (uuid[6] & 0x0f) | 0x40 // version 4
	uuid[8] = (uuid[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		uuid[0:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:16]), nil
}
