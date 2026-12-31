package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	sessionReconcilerTraceSchemaVersion = 1

	sessionReconcilerTraceRootDir    = "session-reconciler-trace"
	sessionReconcilerTraceArmsFile   = "arms.json"
	sessionReconcilerTraceHeadFile   = "head.json"
	sessionReconcilerTraceLockFile   = "trace.lock"
	sessionReconcilerTraceQuarantine = "quarantine"
	sessionReconcilerTraceSegments   = "segments"
)

type TraceRecordType string

const (
	TraceRecordCycleStart          TraceRecordType = "cycle_start"
	TraceRecordCycleInputSnapshot  TraceRecordType = "cycle_input_snapshot"
	TraceRecordBatchCommit         TraceRecordType = "batch_commit"
	TraceRecordConfigReload        TraceRecordType = "config_reload"
	TraceRecordTemplateTickSummary TraceRecordType = "template_tick_summary"
	TraceRecordTemplateConfig      TraceRecordType = "template_config_snapshot"
	TraceRecordSessionBaseline     TraceRecordType = "session_baseline"
	TraceRecordSessionResult       TraceRecordType = "session_result"
	TraceRecordDecision            TraceRecordType = "decision"
	TraceRecordOperation           TraceRecordType = "operation"
	TraceRecordMutation            TraceRecordType = "mutation"
	TraceRecordTraceControl        TraceRecordType = "trace_control"
	TraceRecordCycleResult         TraceRecordType = "cycle_result"
)

type TraceMode string

const (
	TraceModeBaseline TraceMode = "baseline"
	TraceModeDetail   TraceMode = "detail"
)

type TraceSource string

const (
	TraceSourceAlwaysOn          TraceSource = "always_on"
	TraceSourceManual            TraceSource = "manual"
	TraceSourceAuto              TraceSource = "auto"
	TraceSourceDerivedDependency TraceSource = "derived_dependency"
)

type TraceSiteCode string

const (
	TraceSiteUnknown                        TraceSiteCode = "unknown"
	TraceSiteScaleCheckExec                 TraceSiteCode = "trace.scale_check_exec"
	TraceSiteCycleStart                     TraceSiteCode = "cycle.start"
	TraceSiteCycleFinish                    TraceSiteCode = "cycle.finish"
	TraceSiteConfigReload                   TraceSiteCode = "config.reload"
	TraceSiteControllerTickPhase            TraceSiteCode = "controller.tick.phase"
	TraceSiteDesiredStateBuild              TraceSiteCode = "desired_state.build"
	TraceSiteDemandSnapshot                 TraceSiteCode = "demand_snapshot.load"
	TraceSiteOrderDispatch                  TraceSiteCode = "orders.dispatch"
	TraceSiteRuntimeInventoryPass           TraceSiteCode = "runtime_inventory.pass"
	TraceSiteRuntimeInventoryOnDeath        TraceSiteCode = "runtime_inventory.on_death"
	TraceSiteReconcilePass                  TraceSiteCode = "reconcile.pass"
	TraceSiteV2SessionDecision              TraceSiteCode = "reconcile.session.decision"
	TraceSitePoolDemandCompute              TraceSiteCode = "pool_desired.compute"
	TraceSiteSessionSnapshot                TraceSiteCode = "session_snapshot.load"
	TraceSiteSessionSync                    TraceSiteCode = "session_sync.update_index"
	TraceSiteSessionReconcileBuildDeps      TraceSiteCode = "session_reconcile.build_deps"
	TraceSiteSessionReconcileHealRetire     TraceSiteCode = "session_reconcile.heal_retire"
	TraceSiteSessionReconcileTopoOrder      TraceSiteCode = "session_reconcile.topo_order"
	TraceSiteSessionReconcileCircuitBreaker TraceSiteCode = "session_reconcile.circuit_breaker"
	TraceSiteSessionReconcileForwardPass    TraceSiteCode = "session_reconcile.forward_pass"
	TraceSiteSessionReconcileAwakeSet       TraceSiteCode = "session_reconcile.awake_set"
	TraceSiteSessionReconcileWakeSleep      TraceSiteCode = "session_reconcile.wake_sleep"
	TraceSiteSessionReconcileStartExecution TraceSiteCode = "session_reconcile.start_execution"
	TraceSiteSessionReconcileDrainAdvance   TraceSiteCode = "session_reconcile.drain_advance"
	TraceSitePoolAgentCap                   TraceSiteCode = "reconciler.pool.agent_cap"
	TraceSitePoolRigCap                     TraceSiteCode = "reconciler.pool.rig_cap"
	TraceSitePoolWorkspaceCap               TraceSiteCode = "reconciler.pool.workspace_cap"
	TraceSitePoolAccept                     TraceSiteCode = "reconciler.pool.accept"
	TraceSitePoolMinFill                    TraceSiteCode = "reconciler.pool.min_fill"
	TraceSitePoolInFlightReuse              TraceSiteCode = "reconciler.pool.inflight_reuse"
	TraceSitePoolWakeKnownIdentity          TraceSiteCode = "reconciler.pool.wake_known_identity"
	TraceSitePoolNewDemandCap               TraceSiteCode = "reconciler.pool.new_demand_cap"
	TraceSiteReconcilerUnknownState         TraceSiteCode = "reconciler.session.skip_unknown_state"
	TraceSiteReconcilerOrphaned             TraceSiteCode = "reconciler.session.orphan_or_suspended"
	TraceSiteReconcilerCloseOrphan          TraceSiteCode = "reconciler.session.close_orphan"
	TraceSiteReconcilerRecycleNamedPhantom  TraceSiteCode = "reconciler.session.recycle_named_phantom"
	TraceSiteReconcilerPendingCreate        TraceSiteCode = "reconciler.session.rollback_pending_create"
	TraceSiteReconcilerConfigDrift          TraceSiteCode = "reconciler.session.config_drift"
	TraceSiteReconcilerIdleDrain            TraceSiteCode = "reconciler.session.idle_drain"
	TraceSiteReconcilerIdleTimeout          TraceSiteCode = "reconciler.session.idle_timeout"
	TraceSiteReconcilerResetStalled         TraceSiteCode = "reconciler.session.reset_stalled"
	TraceSiteReconcilerProgressStallExempt  TraceSiteCode = "reconciler.session.progress_stall_exempt"
	TraceSiteReconcilerWakeDecision         TraceSiteCode = "reconciler.session.wake_decision"
	TraceSiteReconcilerDrainDecision        TraceSiteCode = "reconciler.session.drain"
	TraceSiteDrainStale                     TraceSiteCode = "reconciler.drain.stale"
	TraceSiteDrainComplete                  TraceSiteCode = "reconciler.drain.complete"
	TraceSiteDrainCancel                    TraceSiteCode = "reconciler.drain.cancel"
	TraceSiteDrainTimeout                   TraceSiteCode = "reconciler.drain.timeout"
	TraceSiteMutationBeadMetadata           TraceSiteCode = "bead_metadata"
	TraceSiteMutationRuntimeMeta            TraceSiteCode = "runtime_meta"
	TraceSiteLifecycleStartRollback         TraceSiteCode = "reconciler.start.rollback_pending"
	TraceSiteLifecycleStartFailed           TraceSiteCode = "reconciler.start.failed"
	TraceSiteLifecycleStartRun              TraceSiteCode = "reconciler.start.execute"
	TraceSiteLifecycleStartPrepare          TraceSiteCode = "lifecycle.start.prepare"
	TraceSiteLifecycleStartExecute          TraceSiteCode = "lifecycle.start.execute"
	TraceSiteLifecycleStartCommit           TraceSiteCode = "lifecycle.start.commit"
	TraceSiteLifecycleDrainBegin            TraceSiteCode = "lifecycle.drain.begin"
	TraceSiteLifecycleDrainAdvance          TraceSiteCode = "lifecycle.drain.advance"
	TraceSiteSupervisorFSPressure           TraceSiteCode = "supervisor.fs_pressure"
	TraceSiteTraceControl                   TraceSiteCode = "trace.control"

	TraceSiteReconcilerPreserveConfiguredNamed   TraceSiteCode = "reconciler.session.preserve_configured_named"
	TraceSiteReconcilerPendingCreatePreserved    TraceSiteCode = "reconciler.session.pending_create_preserved"
	TraceSiteReconcilerCloseFailedCreate         TraceSiteCode = "reconciler.session.close_failed_create"
	TraceSiteReconcilerDrainAck                  TraceSiteCode = "reconciler.session.drain_ack"
	TraceSiteReconcilerTerminalProviderError     TraceSiteCode = "reconciler.session.terminal_provider_error"
	TraceSiteReconcilerMaxSessionAge             TraceSiteCode = "reconciler.session.max_session_age"
	TraceSiteReconcilerLiveDrift                 TraceSiteCode = "reconciler.session.live_drift"
	TraceSiteReconcilerCircuitOpen               TraceSiteCode = "reconciler.session.circuit_open"
	TraceSiteReconcilerCircuitTrip               TraceSiteCode = "reconciler.session.circuit_trip"
	TraceSiteReconcilerProviderHealthGate        TraceSiteCode = "reconciler.session.provider_health_gate"
	TraceSiteReconcilerBeadReassignCycle         TraceSiteCode = "reconciler.session.bead_reassign_cycle"
	TraceSiteReconcilerFinishInterruptedClose    TraceSiteCode = "reconciler.session.finish_interrupted_close"
	TraceSiteLifecycleStartTerminalProviderError TraceSiteCode = "reconciler.start.terminal_provider_error"
	TraceSiteLifecycleStartRateLimitHold         TraceSiteCode = "reconciler.start.rate_limit_hold"
	TraceSiteLifecycleStartCapacityRefused       TraceSiteCode = "reconciler.start.capacity_refused"
	TraceSiteEndpointCapacityBreaker             TraceSiteCode = "reconciler.endpoint.capacity_breaker"
	TraceSiteLifecycleShutdownPreserveSessions   TraceSiteCode = "lifecycle.shutdown.preserve_sessions"
)

type TraceReasonCode string

const (
	TraceReasonUnknown                TraceReasonCode = "unknown"
	TraceReasonNoDemand               TraceReasonCode = "no_demand"
	TraceReasonNoMatchingSession      TraceReasonCode = "no_matching_session"
	TraceReasonDependencyBlocked      TraceReasonCode = "blocked_on_dependencies"
	TraceReasonStorePartial           TraceReasonCode = "store_partial"
	TraceReasonConfigDrift            TraceReasonCode = "config_drift"
	TraceReasonIdle                   TraceReasonCode = "idle"
	TraceReasonPendingCreateRollback  TraceReasonCode = "pending_create_rollback"
	TraceReasonWakeFailureIncremented TraceReasonCode = "wake_failure_incremented"
	TraceReasonQuarantineEntered      TraceReasonCode = "quarantine_entered"
	TraceReasonUnknownStateSkipped    TraceReasonCode = "unknown_state_skipped"
	TraceReasonTemplateMissing        TraceReasonCode = "template_missing"
	TraceReasonNoEffectTemplateMatch  TraceReasonCode = "no_effective_template_match"
	TraceReasonAutoArmSuppressed      TraceReasonCode = "auto_arm_suppressed"
	TraceReasonRetained               TraceReasonCode = "retained"
	TraceReasonExpired                TraceReasonCode = "expired"
	TraceReasonAgentCap               TraceReasonCode = "agent_cap"
	TraceReasonRigCap                 TraceReasonCode = "rig_cap"
	TraceReasonWorkspaceCap           TraceReasonCode = "workspace_cap"
	TraceReasonCap                    TraceReasonCode = "cap"
	TraceReasonMinFill                TraceReasonCode = "min_fill"
	TraceReasonInFlightReuse          TraceReasonCode = "inflight_reuse"
	TraceReasonWake                   TraceReasonCode = "wake"
	TraceReasonIdleTimeout            TraceReasonCode = "idle_timeout"
	TraceReasonStaleGeneration        TraceReasonCode = "stale_generation"
	TraceReasonSuspended              TraceReasonCode = "suspended"
	TraceReasonOrphaned               TraceReasonCode = "orphaned"
	TraceReasonDrainTimeout           TraceReasonCode = "drain_timeout"
	TraceReasonStoreQueryPartial      TraceReasonCode = "store_query_partial"
	TraceReasonNoWakeReason           TraceReasonCode = "no_wake_reason"
	TraceReasonUndesiredWakeGrace     TraceReasonCode = "undesired_wake_grace"
	TraceReasonFSPressure             TraceReasonCode = "fs_pressure"
	TraceReasonResetStalled           TraceReasonCode = "reset_stalled"

	TraceReasonRateLimit                     TraceReasonCode = "rate_limit"
	TraceReasonPendingCreate                 TraceReasonCode = "pending_create"
	TraceReasonPreserve                      TraceReasonCode = "preserve"
	TraceReasonConfigDriftAttachmentError    TraceReasonCode = "config_drift_attachment_error"
	TraceReasonConfigDriftAttached           TraceReasonCode = "config_drift_attached"
	TraceReasonConfigDriftRecentlyAttached   TraceReasonCode = "config_drift_recently_attached"
	TraceReasonPending                       TraceReasonCode = "pending"
	TraceReasonPendingUnknown                TraceReasonCode = "pending_unknown"
	TraceReasonAcknowledged                  TraceReasonCode = "acknowledged"
	TraceReasonMinFloorIdleWorker            TraceReasonCode = "min_floor_idle_worker"
	TraceReasonOnDemandIdleNoDemand          TraceReasonCode = "on_demand_idle_no_demand"
	TraceReasonOpenWorkCheckError            TraceReasonCode = "open_work_check_error"
	TraceReasonLiveDrift                     TraceReasonCode = "live_drift"
	TraceReasonCircuitOpen                   TraceReasonCode = "circuit_open"
	TraceReasonCircuitTrip                   TraceReasonCode = "circuit_trip"
	TraceReasonProviderRed                   TraceReasonCode = "provider_red"
	TraceReasonHealClearedStaleLease         TraceReasonCode = "heal_cleared_stale_lease"
	TraceReasonPendingCreateRecoveryInFlight TraceReasonCode = "pending_create_recovery_in_flight"
	TraceReasonPendingCreateRebuildFailed    TraceReasonCode = "pending_create_rebuild_failed"
	TraceReasonPendingCreateCommitFailed     TraceReasonCode = "pending_create_commit_failed"
	TraceReasonPendingCreateHealed           TraceReasonCode = "pending_create_healed"
	TraceReasonPendingCreateSuperseded       TraceReasonCode = "pending_create_superseded"
	TraceReasonPendingCreateLiveIncarnation  TraceReasonCode = "pending_create_live_incarnation"
	TraceReasonAssignedWork                  TraceReasonCode = "assigned_work"
	TraceReasonFreshCycle                    TraceReasonCode = "fresh_cycle"
	TraceReasonScaleCheck                    TraceReasonCode = "scale_check"
	TraceReasonStart                         TraceReasonCode = "start"

	TraceReasonMaxSessionAge         TraceReasonCode = "max_session_age"
	TraceReasonUserHold              TraceReasonCode = "user_hold"
	TraceReasonQuarantine            TraceReasonCode = "quarantine"
	TraceReasonPinned                TraceReasonCode = "pinned"
	TraceReasonAssignedWorkExhausted TraceReasonCode = "assigned_work_exhausted"
	TraceReasonEndpointCapacityOpen  TraceReasonCode = "endpoint_capacity_open"
	TraceReasonStartGateDeferred     TraceReasonCode = "start_gate_deferred"
	TraceReasonOnDeathHookPending    TraceReasonCode = "on_death_hook_pending"
	TraceReasonPrepareBudgetSpent    TraceReasonCode = "prepare_budget_spent"
	TraceReasonPrepareFailureHold    TraceReasonCode = "prepare_failure_hold"
	TraceReasonInterruptedClose      TraceReasonCode = "interrupted_close"
	// TraceReasonSessionLockBusy is a start skipped because the session's
	// mutation lock stayed held for the tick's bounded wait.
	TraceReasonSessionLockBusy TraceReasonCode = "session_lock_busy"
	// TraceReasonPendingCreateRollbackLockBusy is a pending-create rollback
	// skipped for the same reason; the next tick retries it.
	TraceReasonPendingCreateRollbackLockBusy TraceReasonCode = "pending_create_rollback_lock_busy"
	// TraceReasonPendingCreateRecoveryLockBusy is a running pending-create
	// recovery whose commit was skipped for the same reason.
	TraceReasonPendingCreateRecoveryLockBusy TraceReasonCode = "pending_create_recovery_lock_busy"
)

type TraceOutcomeCode string

const (
	TraceOutcomeUnknown                TraceOutcomeCode = "unknown"
	TraceOutcomeComplete               TraceOutcomeCode = "complete"
	TraceOutcomePartial                TraceOutcomeCode = "partial"
	TraceOutcomeApplied                TraceOutcomeCode = "applied"
	TraceOutcomeNoChange               TraceOutcomeCode = "no_change"
	TraceOutcomeFailed                 TraceOutcomeCode = "failed"
	TraceOutcomeSuccess                TraceOutcomeCode = "success"
	TraceOutcomeDeferredByWakeBudget   TraceOutcomeCode = "deferred_by_wake_budget"
	TraceOutcomeSessionExists          TraceOutcomeCode = "session_exists"
	TraceOutcomeSessionExistsConverged TraceOutcomeCode = "session_exists_converged"
	TraceOutcomeBlockedOnDependencies  TraceOutcomeCode = "blocked_on_dependencies"
	TraceOutcomeProviderError          TraceOutcomeCode = "provider_error"
	TraceOutcomePanicRecovered         TraceOutcomeCode = "panic_recovered"
	TraceOutcomeDeadlineExceeded       TraceOutcomeCode = "deadline_exceeded"
	TraceOutcomeCanceled               TraceOutcomeCode = "canceled"
	// TraceOutcomeContextCanceled marks a start dropped because its context
	// ended before it could run or launch; it matches the lifecycle log's
	// context_canceled outcome.
	TraceOutcomeContextCanceled         TraceOutcomeCode = "context_canceled"
	TraceOutcomeSlowStorageDegraded     TraceOutcomeCode = "slow_storage_degraded"
	TraceOutcomeLowSpaceDegraded        TraceOutcomeCode = "low_space_degraded"
	TraceOutcomePromotionPartialContext TraceOutcomeCode = "promotion_partial_context"
	TraceOutcomeAccepted                TraceOutcomeCode = "accepted"
	TraceOutcomeRejected                TraceOutcomeCode = "rejected"
	TraceOutcomeSkipped                 TraceOutcomeCode = "skipped"
	TraceOutcomeDrain                   TraceOutcomeCode = "drain"
	TraceOutcomeClosed                  TraceOutcomeCode = "closed"
	TraceOutcomeRecycled                TraceOutcomeCode = "recycled"
	TraceOutcomeRollback                TraceOutcomeCode = "rollback"
	TraceOutcomeDeferredAttached        TraceOutcomeCode = "deferred_attached"
	TraceOutcomeDeferredActive          TraceOutcomeCode = "deferred_active"
	TraceOutcomeStop                    TraceOutcomeCode = "stop"
	TraceOutcomeStartCandidate          TraceOutcomeCode = "start_candidate"
	TraceOutcomeRetry                   TraceOutcomeCode = "retry"
	TraceOutcomeCancel                  TraceOutcomeCode = "cancel"
	// TraceOutcomeRebaselinedUnversioned marks a silent rebaseline of a
	// stored fingerprint hash that carried no version prefix (legacy
	// pre-versioning binary or otherwise malformed). No drain, no event.
	TraceOutcomeRebaselinedUnversioned TraceOutcomeCode = "rebaselined_unversioned"
	// TraceOutcomeRebaselinedVersionMismatch marks a silent rebaseline of
	// a stored fingerprint hash whose v<digits>: prefix did not match the
	// current FingerprintVersion (older or future binary). No drain, no
	// event.
	TraceOutcomeRebaselinedVersionMismatch TraceOutcomeCode = "rebaselined_version_mismatch"
	// TraceOutcomeRebaselinedPrePolicy marks a silent rebaseline of the
	// config's hash as the v6 binary computed it, before the FingerprintExtra
	// change policy (runtime.PrePolicy*): the config did not change. No
	// drain, no event.
	TraceOutcomeRebaselinedPrePolicy TraceOutcomeCode = "rebaselined_pre_policy"

	TraceOutcomeKeptOpen            TraceOutcomeCode = "kept_open"
	TraceOutcomeDeferred            TraceOutcomeCode = "deferred"
	TraceOutcomeCancelPending       TraceOutcomeCode = "cancel_pending"
	TraceOutcomeCancelAssignedWork  TraceOutcomeCode = "cancel_assigned_work"
	TraceOutcomeCancelReconcilerAck TraceOutcomeCode = "cancel_reconciler_ack"
	// TraceOutcomeCancelMinFloor: a self-initiated drain-ack was canceled
	// because honoring it would have stranded the template's
	// min_active_sessions floor empty (sc-j27j0d). The seat stays warm and
	// idles under idle_timeout instead of being destroyed and recreated.
	TraceOutcomeCancelMinFloor   TraceOutcomeCode = "cancel_min_floor"
	TraceOutcomeStopPending      TraceOutcomeCode = "stop_pending"
	TraceOutcomeDeferredConfirm  TraceOutcomeCode = "deferred_confirm"
	TraceOutcomeExempt           TraceOutcomeCode = "exempt"
	TraceOutcomeDeferredMinFloor TraceOutcomeCode = "deferred_min_floor"
	TraceOutcomeRestartInPlace   TraceOutcomeCode = "restart_in_place"
	TraceOutcomeDeferredPending  TraceOutcomeCode = "deferred_pending"
	TraceOutcomeRepairInPlace    TraceOutcomeCode = "repair_in_place"
	TraceOutcomeFailedCreate     TraceOutcomeCode = "failed_create"
	TraceOutcomeStartInFlight    TraceOutcomeCode = "start_in_flight"
	TraceOutcomeRespawnSkipped   TraceOutcomeCode = "respawn_skipped"
	TraceOutcomeRelaunch         TraceOutcomeCode = "relaunch"
	TraceOutcomeClear            TraceOutcomeCode = "clear"
	TraceOutcomeUnhealthy        TraceOutcomeCode = "unhealthy"
	TraceOutcomeRestart          TraceOutcomeCode = "restart"
	TraceOutcomeScheduled        TraceOutcomeCode = "scheduled"
	TraceOutcomeHoldDeferred     TraceOutcomeCode = "hold_deferred"
	TraceOutcomeHeld             TraceOutcomeCode = "held"
	TraceOutcomeHealed           TraceOutcomeCode = "healed"

	TraceOutcomeResolutionFailed    TraceOutcomeCode = "resolution_failed"
	TraceOutcomeStartErrorConverged TraceOutcomeCode = "start_error_converged"
	TraceOutcomeSessionInitializing TraceOutcomeCode = "session_initializing"
	TraceOutcomeStartEnqueued       TraceOutcomeCode = "start_enqueued"
	TraceOutcomeDeferredUserHold    TraceOutcomeCode = "deferred_user_hold"
	TraceOutcomeDeferredQuarantine  TraceOutcomeCode = "deferred_quarantine"
	TraceOutcomeDeferredPinned      TraceOutcomeCode = "deferred_pinned"
	TraceOutcomeDeferredBusy        TraceOutcomeCode = "deferred_busy"
	TraceOutcomeStopDeferExhausted  TraceOutcomeCode = "stop_defer_exhausted"

	// TraceOutcomeCapacityRefused marks a start the serving endpoint refused
	// (runtime.ErrProviderCapacity). It is not a session failure.
	TraceOutcomeCapacityRefused TraceOutcomeCode = "capacity_refused"
	// TraceOutcomeDeferredByEndpointCapacity marks a start the endpoint
	// capacity breaker deferred before any write.
	TraceOutcomeDeferredByEndpointCapacity TraceOutcomeCode = "deferred_by_endpoint_capacity"
	// TraceOutcomeDeferredByOnDeathHook marks a start deferred before any
	// write because the name's on_death hook is queued or running.
	TraceOutcomeDeferredByOnDeathHook TraceOutcomeCode = "deferred_by_on_death_hook"
	// TraceOutcomeDeferredByPrepareBudget marks a start deferred before any
	// write because the planner call's cumulative prepare time spent its budget.
	TraceOutcomeDeferredByPrepareBudget TraceOutcomeCode = "deferred_by_prepare_budget"
	// TraceOutcomeDeferredByPrepareFailure marks an async start deferred
	// before any write because its session's last async preparation failed
	// less than a hold ago (asyncPrepareFailureHold).
	TraceOutcomeDeferredByPrepareFailure TraceOutcomeCode = "deferred_by_prepare_failure"
	// TraceOutcomeSkippedPresent marks an on_death hook skipped because its
	// name was listed again when the hook was due.
	TraceOutcomeSkippedPresent TraceOutcomeCode = "skipped_present"
	// TraceOutcomeOpen and TraceOutcomeHalfOpen report an endpoint capacity
	// breaker's state (TraceOutcomeClosed is the third).
	TraceOutcomeOpen     TraceOutcomeCode = "open"
	TraceOutcomeHalfOpen TraceOutcomeCode = "half-open"

	// TraceOutcomeSkippedLivenessError marks absence-derived reconciliation
	// skipped this tick because the runtime liveness probe returned an
	// observation error. providerAlive=false then means "observation
	// unavailable", not "confirmed dead", so the level-triggered loop preserves
	// lifecycle metadata and re-observes next tick rather than healing, rolling
	// back, or closing a possibly-live session (#3872-family).
	TraceOutcomeSkippedLivenessError TraceOutcomeCode = "skipped_liveness_error"
)

type TraceCompletionStatus string

const (
	TraceCompletionCompleted      TraceCompletionStatus = "completed"
	TraceCompletionTraceError     TraceCompletionStatus = "trace_error"
	TraceCompletionPanicRecovered TraceCompletionStatus = "panic_recovered"
	TraceCompletionAborted        TraceCompletionStatus = "aborted"
)

type TraceCompletenessStatus string

const (
	TraceCompletenessComplete                TraceCompletenessStatus = "complete"
	TraceCompletenessPartialLoss             TraceCompletenessStatus = "partial_loss"
	TraceCompletenessNotTraced               TraceCompletenessStatus = "not_traced"
	TraceCompletenessPromotionPartialContext TraceCompletenessStatus = "promotion_partial_context"
)

type TraceEvaluationStatus string

const (
	TraceEvaluationEligible          TraceEvaluationStatus = "eligible"
	TraceEvaluationDependencyBlocked TraceEvaluationStatus = "dependency_blocked"
	TraceEvaluationStorePartial      TraceEvaluationStatus = "store_partial"
	TraceEvaluationSkipped           TraceEvaluationStatus = "skipped"
)

type TraceDurabilityTier string

const (
	TraceDurabilityMetadata TraceDurabilityTier = "metadata"
	TraceDurabilityDurable  TraceDurabilityTier = "durable"
)

type TraceTickTrigger string

const (
	TraceTickTriggerPatrol         TraceTickTrigger = "patrol"
	TraceTickTriggerPoke           TraceTickTrigger = "poke"
	TraceTickTriggerStartup        TraceTickTrigger = "startup"
	TraceTickTriggerReloadFollowup TraceTickTrigger = "reload_followup"
	TraceTickTriggerControl        TraceTickTrigger = "control"
	TraceTickTriggerUnknown        TraceTickTrigger = "unknown"
)

type TraceArmScopeType string

const (
	TraceArmScopeTemplate TraceArmScopeType = "template"
)

type TraceArmSource string

const (
	TraceArmSourceManual TraceArmSource = "manual"
	TraceArmSourceAuto   TraceArmSource = "auto"
)

type SessionReconcilerTraceRecord struct {
	TraceSchemaVersion    int                     `json:"trace_schema_version"`
	Seq                   uint64                  `json:"seq"`
	TraceID               string                  `json:"trace_id"`
	TickID                string                  `json:"tick_id"`
	RecordID              string                  `json:"record_id"`
	ParentRecordID        string                  `json:"parent_record_id,omitempty"`
	CausedByRecordIDs     []string                `json:"caused_by_record_ids,omitempty"`
	RecordType            TraceRecordType         `json:"record_type"`
	TraceMode             TraceMode               `json:"trace_mode,omitempty"`
	TraceSource           TraceSource             `json:"trace_source,omitempty"`
	SiteCode              TraceSiteCode           `json:"site_code,omitempty"`
	Ts                    time.Time               `json:"ts"`
	CycleOffsetMS         int64                   `json:"cycle_offset_ms,omitempty"`
	CityPath              string                  `json:"city_path,omitempty"`
	ConfigRevision        string                  `json:"config_revision,omitempty"`
	Template              string                  `json:"template,omitempty"`
	SessionBeadID         string                  `json:"session_bead_id,omitempty"`
	SessionName           string                  `json:"session_name,omitempty"`
	Alias                 string                  `json:"alias,omitempty"`
	Provider              string                  `json:"provider,omitempty"`
	WorkDir               string                  `json:"work_dir,omitempty"`
	SessionKey            string                  `json:"session_key,omitempty"`
	OperationID           string                  `json:"operation_id,omitempty"`
	ControllerInstanceID  string                  `json:"controller_instance_id,omitempty"`
	ControllerPID         int                     `json:"controller_pid,omitempty"`
	ControllerStartedAt   *time.Time              `json:"controller_started_at,omitempty"`
	Host                  string                  `json:"host,omitempty"`
	TickTrigger           TraceTickTrigger        `json:"tick_trigger,omitempty"`
	TriggerDetail         string                  `json:"trigger_detail,omitempty"`
	GCVersion             string                  `json:"gc_version,omitempty"`
	GCCommit              string                  `json:"gc_commit,omitempty"`
	BuildDate             string                  `json:"build_date,omitempty"`
	VcsDirty              bool                    `json:"vcs_dirty,omitempty"`
	CodeFingerprint       string                  `json:"code_fingerprint,omitempty"`
	ReasonCode            TraceReasonCode         `json:"reason_code,omitempty"`
	OutcomeCode           TraceOutcomeCode        `json:"outcome_code,omitempty"`
	CompletionStatus      TraceCompletionStatus   `json:"completion_status,omitempty"`
	CompletenessStatus    TraceCompletenessStatus `json:"completeness_status,omitempty"`
	EvaluationStatus      TraceEvaluationStatus   `json:"evaluation_status,omitempty"`
	DurabilityTier        TraceDurabilityTier     `json:"durability_tier,omitempty"`
	DurationMS            int64                   `json:"duration_ms,omitempty"`
	RecordCount           int                     `json:"record_count,omitempty"`
	SeqStart              uint64                  `json:"seq_start,omitempty"`
	SeqEnd                uint64                  `json:"seq_end,omitempty"`
	FirstSeq              uint64                  `json:"first_seq,omitempty"`
	LastSeq               uint64                  `json:"last_seq,omitempty"`
	BatchCRC32            uint32                  `json:"batch_crc32,omitempty"`
	DroppedRecordCount    int                     `json:"dropped_record_count,omitempty"`
	DroppedBatchCount     int                     `json:"dropped_batch_count,omitempty"`
	DropReasonCounts      map[string]int          `json:"drop_reason_counts,omitempty"`
	ActiveTemplateCount   int                     `json:"active_template_count,omitempty"`
	DetailedTemplateCount int                     `json:"detailed_template_count,omitempty"`
	TemplatesTouched      []string                `json:"templates_touched,omitempty"`
	DecisionCounts        map[string]int          `json:"decision_counts,omitempty"`
	OperationCounts       map[string]int          `json:"operation_counts,omitempty"`
	MutationCounts        map[string]int          `json:"mutation_counts,omitempty"`
	ReasonCounts          map[string]int          `json:"reason_counts,omitempty"`
	OutcomeCounts         map[string]int          `json:"outcome_counts,omitempty"`
	AutoArmsTriggered     []string                `json:"auto_arms_triggered,omitempty"`
	DemandSummary         map[string]any          `json:"demand_summary,omitempty"`
	DependencyBlocked     bool                    `json:"dependency_blocked,omitempty"`
	MissingTemplate       bool                    `json:"missing_template,omitempty"`
	Fields                map[string]any          `json:"fields,omitempty"`
}

func newTraceRecord(kind TraceRecordType) SessionReconcilerTraceRecord {
	return SessionReconcilerTraceRecord{
		TraceSchemaVersion: sessionReconcilerTraceSchemaVersion,
		RecordType:         kind,
		Fields:             make(map[string]any),
	}
}

func (r *SessionReconcilerTraceRecord) ensureFields() {
	if r.Fields == nil {
		r.Fields = make(map[string]any)
	}
}

func (r SessionReconcilerTraceRecord) clone() SessionReconcilerTraceRecord {
	if len(r.CausedByRecordIDs) > 0 {
		r.CausedByRecordIDs = slices.Clone(r.CausedByRecordIDs)
	}
	if len(r.TemplatesTouched) > 0 {
		r.TemplatesTouched = slices.Clone(r.TemplatesTouched)
	}
	if len(r.AutoArmsTriggered) > 0 {
		r.AutoArmsTriggered = slices.Clone(r.AutoArmsTriggered)
	}
	if len(r.DropReasonCounts) > 0 {
		r.DropReasonCounts = maps.Clone(r.DropReasonCounts)
	}
	if len(r.DecisionCounts) > 0 {
		r.DecisionCounts = maps.Clone(r.DecisionCounts)
	}
	if len(r.OperationCounts) > 0 {
		r.OperationCounts = maps.Clone(r.OperationCounts)
	}
	if len(r.MutationCounts) > 0 {
		r.MutationCounts = maps.Clone(r.MutationCounts)
	}
	if len(r.ReasonCounts) > 0 {
		r.ReasonCounts = maps.Clone(r.ReasonCounts)
	}
	if len(r.OutcomeCounts) > 0 {
		r.OutcomeCounts = maps.Clone(r.OutcomeCounts)
	}
	if len(r.DemandSummary) > 0 {
		r.DemandSummary = maps.Clone(r.DemandSummary)
	}
	if len(r.Fields) > 0 {
		r.Fields = maps.Clone(r.Fields)
	}
	return r
}

type TraceArm struct {
	ScopeType      TraceArmScopeType `json:"scope_type"`
	ScopeValue     string            `json:"scope_value"`
	Source         TraceArmSource    `json:"source"`
	Level          TraceMode         `json:"level"`
	ArmedAt        time.Time         `json:"armed_at"`
	ExpiresAt      time.Time         `json:"expires_at"`
	LastExtendedAt time.Time         `json:"last_extended_at"`
	TriggerReason  string            `json:"trigger_reason,omitempty"`
	ActorKind      string            `json:"actor_kind,omitempty"`
	ActorUser      string            `json:"actor_user,omitempty"`
	ActorHost      string            `json:"actor_host,omitempty"`
	ActorPID       int               `json:"actor_pid,omitempty"`
	CommandSummary string            `json:"command_summary,omitempty"`
	RequestedAt    *time.Time        `json:"requested_at,omitempty"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

type TraceArmState struct {
	SchemaVersion int        `json:"schema_version"`
	UpdatedAt     time.Time  `json:"updated_at"`
	Arms          []TraceArm `json:"arms"`
}

func (s TraceArmState) normalized() TraceArmState {
	s.Arms = append([]TraceArm(nil), s.Arms...)
	sortTraceArms(s.Arms)
	return s
}

type TraceFilter struct {
	TraceID     string
	TickID      string
	Template    string
	SessionName string
	RecordType  TraceRecordType
	ReasonCode  TraceReasonCode
	OutcomeCode TraceOutcomeCode
	SiteCode    TraceSiteCode
	TraceMode   TraceMode
	TraceSource TraceSource
	Since       time.Time
	Until       time.Time
	SeqAfter    uint64
	SeqBefore   uint64
}

func matchesTraceFilter(r SessionReconcilerTraceRecord, f TraceFilter) bool {
	if f.TraceID != "" && r.TraceID != f.TraceID {
		return false
	}
	if f.TickID != "" && r.TickID != f.TickID {
		return false
	}
	if f.Template != "" && !traceTemplateMatches(r.Template, f.Template) {
		return false
	}
	if f.SessionName != "" && r.SessionName != f.SessionName {
		return false
	}
	if f.RecordType != "" && r.RecordType != f.RecordType {
		return false
	}
	if f.ReasonCode != "" && r.ReasonCode != f.ReasonCode {
		return false
	}
	if f.OutcomeCode != "" && r.OutcomeCode != f.OutcomeCode {
		return false
	}
	if f.SiteCode != "" && r.SiteCode != f.SiteCode {
		return false
	}
	if f.TraceMode != "" && r.TraceMode != f.TraceMode {
		return false
	}
	if f.TraceSource != "" && r.TraceSource != f.TraceSource {
		return false
	}
	if !f.Since.IsZero() && r.Ts.Before(f.Since) {
		return false
	}
	if !f.Until.IsZero() && r.Ts.After(f.Until) {
		return false
	}
	if f.SeqAfter > 0 && r.Seq <= f.SeqAfter {
		return false
	}
	if f.SeqBefore > 0 && r.Seq >= f.SeqBefore {
		return false
	}
	return true
}

func traceTemplateMatches(candidate, selector string) bool {
	candidate = strings.TrimSpace(candidate)
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return true
	}
	if candidate == selector {
		return true
	}
	return normalizedTraceTemplate(candidate) == normalizedTraceTemplate(selector)
}

func normalizedTraceTemplate(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	return strings.TrimSpace(filepath.Clean(v))
}

func newTraceID(prefix string) string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UTC().UnixNano())
	}
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(buf[:]))
}

func stableTraceRecordID(traceID string, seq uint64, local int) string {
	return fmt.Sprintf("%s:%d:%d", traceID, seq, local)
}

func traceSegmentFileName(index int) string {
	return fmt.Sprintf("segment-%06d.jsonl", index)
}

func traceDayDir(base string, t time.Time) string {
	return filepath.Join(base, fmt.Sprintf("%04d", t.UTC().Year()), fmt.Sprintf("%02d", int(t.UTC().Month())), fmt.Sprintf("%02d", t.UTC().Day()))
}

func traceScopeKey(scopeType TraceArmScopeType, scopeValue string, source TraceArmSource) string {
	return string(scopeType) + "|" + scopeValue + "|" + string(source)
}

func traceCommandSummary(command string, selector string, forDuration string, all bool) string {
	parts := []string{command}
	if selector != "" {
		parts = append(parts, "template="+selector)
	}
	if forDuration != "" {
		parts = append(parts, "for="+forDuration)
	}
	if all {
		parts = append(parts, "all=true")
	}
	return strings.Join(parts, " ")
}

func traceRecordSummary(rec SessionReconcilerTraceRecord) string {
	parts := []string{
		string(rec.RecordType),
		string(rec.SiteCode),
		string(rec.ReasonCode),
		string(rec.OutcomeCode),
	}
	if rec.Template != "" {
		parts = append(parts, "template="+rec.Template)
	}
	if rec.SessionName != "" {
		parts = append(parts, "session="+rec.SessionName)
	}
	return strings.Join(parts, " ")
}

func traceRecentRecords(records []SessionReconcilerTraceRecord, limit int) []SessionReconcilerTraceRecord {
	if limit <= 0 || len(records) <= limit {
		return records
	}
	out := make([]SessionReconcilerTraceRecord, limit)
	copy(out, records[len(records)-limit:])
	return out
}

// Fields of a start record that report preparation time: the prepare
// budget's cumulative charge and budget on a deferral, and a final-outcome
// record's preparation phases with their total.
const (
	traceFieldSpentMS         = "spent_ms"
	traceFieldBudgetMS        = "budget_ms"
	traceFieldLockGetMS       = "lock_get_ms"
	traceFieldPreWakeMS       = "prewake_ms"
	traceFieldNamedSnapshotMS = "named_snapshot_ms"
	traceFieldBuildMS         = "build_ms"
	traceFieldPrepareMS       = "prepare_ms"
)

type traceRecordPayload map[string]any

type sessionReconcilerTraceCycleInfo struct {
	TickID               uint64
	TraceID              string
	TraceMode            string
	TraceSource          string
	CityPath             string
	ConfigRevision       string
	ControllerInstanceID string
	ControllerPID        int
	ControllerStartedAt  time.Time
	Host                 string
	GCVersion            string
	GCCommit             string
	BuildDate            string
	CodeFingerprint      string
	TickTrigger          string
	TriggerDetail        string
}
