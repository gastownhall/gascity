// Package beadmeta is the single named home for Gas City's engine-owned
// bead-metadata key vocabulary — the "gc." namespace written into and read
// from bead.Metadata across the workflow engine, role workers, CLI, and API.
//
// Before beadmeta, these keys were ~126 raw string literals scattered across
// ~70 files with no central declaration: the real interface between modules was
// folklore. This package makes the seam named and compiler-checked. It imports
// only the standard library, so every workflow package can import it without
// risk of an import cycle, mirroring internal/events.
//
// Scope: this package owns engine-touched bead-metadata KEY NAMES only. It
// deliberately excludes (each a separate owner): gc.* event-type names
// (internal/events.KnownEventTypes), telemetry metric names (internal/telemetry),
// JSON schema-version contract strings (e.g. gc.dolt.cleanup.v1), the
// t3bridge UI thread-metadata namespace (internal/runtime/t3bridge), and the
// conversation operation journal's gc.op.* / gc.fact.* row namespace
// (internal/opjournal, whose bead codec is the only reader and writer), and the
// event-fact gc.ev.* and projector-checkpoint gc.evproj.* row namespaces
// (internal/eventfact, likewise). Pack- and
// prompt-private keys that no Go file reads stay open-world by design and are
// intentionally NOT declared here (see KnownMetadataPrefixes for the dynamic
// gc.var.<name> case).
//
// A const block (not a runtime registry) is the right mechanism: bead.Metadata
// is map[string]string with no runtime decode/codegen consumer, so the
// events.RegisterPayload reflect-based machinery would add init-ordering cost for
// no benefit. Drift is enforced statically by the AST guard in guard_test.go.
//
// Cross-repo note: bd (the beads backend) stores these keys as opaque JSON in
// its generic issues.metadata column and never interprets them — the key
// names are 100% gascity-minted vocabulary, so changing bd's schema does not
// require touching this package and vice versa. See
// engdocs/design/beads-dolt-contract-redesign.md for the storage contract.
package beadmeta

import "strconv"

// Namespace is the reserved prefix for every engine-minted bead-metadata key.
// Runtime guards that reserve the namespace (e.g. rejecting caller-supplied
// "gc."-prefixed keys) compare against this single source of truth.
const Namespace = "gc."

// Engine-owned bead-metadata keys. Each constant is the exact string written to
// or read from bead.Metadata by at least one non-test Go file under internal/ or
// cmd/. Keep this block sorted by identifier; the Go compiler rejects duplicate
// identifiers, giving us a free compile-time uniqueness guarantee.
const (
	AttemptLogMetadataKey = "gc.attempt_log"
	AttemptMetadataKey    = "gc.attempt"
	// AwaitingHumanMetadataKey, on a claimed work bead, names the session
	// (its ID) whose claim asked a person and is waiting on their decision:
	// an approval asked by mail. While the key names the seat holding the
	// claim (AwaitsHuman), the work ladder never recycles or releases it, and
	// raises none of the escalations its pacing would (started_recycled,
	// started_unanswered, release_unfinished). While the seat's own turns
	// show the newest ended turn completed, it nudges the claim only a day
	// after the ask or after its last nudge, however long the person takes:
	// that takes up an answer that started no turn of the seat (a reply that
	// asks for none, a wake that failed). Any other reading (a turn open, the
	// newest turn failed, canceled or ended with no status, no turn) or none
	// keeps it nudged an hour after the ask or after its last nudge, at once
	// when that is already past, so a turn the answer started that died is
	// redriven. A nudge the seat cannot take still counts toward
	// nudge_refused, and a release already in flight that raced the claim's
	// start still raises release_raced_start. The asking agent writes it with
	// its request and clears it when it works the step again: the wait ends
	// in a turn of the seat (or when the claim closes), and those nudges are
	// what take up an answer whose turn died, or never started, before it
	// could clear the key. It names its seat, not the step: a claim released
	// and taken by another seat is that seat's work, whatever the key still
	// says, and no dispatch path reads it.
	AwaitingHumanMetadataKey = "gc.awaiting_human"
	// BackoffCountMetadataKey, BackoffLastSetMetadataKey and
	// BackoffUntilMetadataKey are the wake-backoff metadata an external actor
	// writes on a work bead it is blocked on, out of band (the controller never
	// writes them): the backoff's streak count, the RFC3339 instant it was last
	// set (the anchor the controller's external-update invalidation measures
	// from), and the RFC3339 deadline before which that one bead does not wake
	// its assignee. The controller only reads them
	// (applyWakeBackoffMetadata, cmd/gc/compute_awake_backoff.go).
	BackoffCountMetadataKey   = "gc.backoff_count"
	BackoffLastSetMetadataKey = "gc.backoff_last_set"
	BackoffUntilMetadataKey   = "gc.backoff_until"
	BondMetadataKey           = "gc.bond"
	BondVarsMetadataKey       = "gc.bond_vars"
	BoundStepIDMetadataKey    = "gc.bound_step_id"
	BrainParentSIDMetadataKey = "gc.brain_parent_sid"
	// BudgetDeferredUntilMetadataKey holds an RFC3339 timestamp stamped by the
	// sling boundary (host/bin/gc in the outer city repo) when a claim attempt
	// is refused for build-budget reasons; deacon-dispatch.sh clears it on
	// successful dispatch. `gc hook --claim` must not hand out a candidate
	// while this timestamp is still in the future. See gm-o45y5y.
	BudgetDeferredUntilMetadataKey = "gc.budget_deferred_until"
	CancelRequestedMetadataKey     = "gc.cancel_requested"
	CheckInfraRetryMetadataKey     = "gc.check_infra_retry"
	CheckModeMetadataKey           = "gc.check_mode"
	CheckPathMetadataKey           = "gc.check_path"
	CheckTimeoutMetadataKey        = "gc.check_timeout"
	CityPathMetadataKey            = "gc.city_path"
	// ClaimedAtMetadataKey records the RFC3339 UTC instant a bead was first
	// claimed through `gc hook --claim`. It is write-once: the claim hook
	// stamps it only when absent from the bead's current metadata and never
	// overwrites an already-present value, unlike the compare-and-overwrite
	// keys in this same claim-time patch (see hookClaimIdentityPatch in
	// cmd/gc/cmd_hook_claim.go). Feeds the created→claimed and
	// claimed→started latency-watch transitions (OBS-001).
	ClaimedAtMetadataKey = "gc.claimed_at"
	// ClaimGenerationMetadataKey is the scheduler-owned generation-fencing
	// token for molecule.ClaimExact. It is a counter fenced through
	// beads.ConditionalWriter.UpdateIfMatch on the bead's revision (distinct
	// from gc.claimed_at's write-once and gc.control_epoch's
	// compare-and-overwrite mechanisms): a caller reads the current value,
	// computes the next generation, and applies a single UpdateIfMatch call
	// that advances this key AND commits the claim's effects (assignee,
	// status, session identity) together in one atomic, revision-fenced
	// write. A stale or racing claimant loses that write outright
	// (*beads.PreconditionFailedError) with no fallback and no partial
	// effect ever lands. See molecule.ClaimExact's doc for the exact
	// guarantee this does and does not provide.
	ClaimGenerationMetadataKey           = "gc.claim_generation"
	ClosedByAttemptMetadataKey           = "gc.closed_by_attempt"
	ContinuationGroupMetadataKey         = "gc.continuation_group"
	ControlDispatcherFallbackMetadataKey = "gc.control_dispatcher_fallback"
	ControlEpochMetadataKey              = "gc.control_epoch"
	ControlForMetadataKey                = "gc.control_for"
	// ControlPendingReasonMetadataKey records the latest ErrControlPending
	// refusal text for a control bead. Pending keeps its own namespace rather
	// than reusing the gc.controller_* keys: the two dispositions have
	// independent budgets, and sharing one deadline anchor would let a long
	// pending wait expire a later semantic refusal's budget on its FIRST
	// refusal — quarantining the bead the pending disposition exists to keep
	// open.
	ControlPendingReasonMetadataKey = "gc.control_pending_reason"
	// ControlPendingCountMetadataKey counts pending sweeps recorded for a
	// control bead. Diagnostics only, like its Tier-B counterpart.
	ControlPendingCountMetadataKey = "gc.control_pending_count"
	// ControlPendingFirstSeenMetadataKey is the RFC3339 instant of the FIRST
	// pending refusal recorded for a control bead. Pending retry stays
	// unbounded; this anchor bounds only how long it stays SILENT.
	ControlPendingFirstSeenMetadataKey = "gc.control_pending_first_seen"
	// ControlPendingStalledMetadataKey marks that the one-shot control.stalled
	// escalation has already been emitted for this bead's pending wait, so a
	// never-healing pending is loud once rather than every sweep.
	ControlPendingStalledMetadataKey   = "gc.control_pending_stalled"
	ControlQuarantineReasonMetadataKey = "gc.control_quarantine_reason"
	ControlQuarantinedAtMetadataKey    = "gc.control_quarantined_at"
	ControlQuarantinedMetadataKey      = "gc.control_quarantined"
	ControllerErrorClassMetadataKey    = "gc.controller_error_class"
	ControllerErrorMetadataKey         = "gc.controller_error"
	ControllerRetryableMetadataKey     = "gc.controller_retryable"
	// ControllerRetryFirstSeenMetadataKey is the RFC3339 instant of the FIRST
	// semantic-refusal retry recorded for a control bead. It is the persisted
	// deadline anchor for the bounded Tier-B retry budget: it lives on the bead
	// rather than in dispatcher memory precisely so a control-dispatcher restart
	// cannot reset the clock. Written once and never re-stamped while the bead
	// keeps failing; cleared with the other controller-error keys on recovery.
	ControllerRetryFirstSeenMetadataKey = "gc.controller_retry_first_seen"
	// ControllerRetryCountMetadataKey counts the semantic-refusal retries
	// recorded for a control bead. Diagnostics only — the budget is a deadline,
	// not a count, because per-attempt cost varies by two orders of magnitude
	// between a healthy and a saturated store.
	ControllerRetryCountMetadataKey = "gc.controller_retry_count"
	// CoordinatorOutcomeProducerDispositionMetadataKey holds the typed-close JSON
	// envelope written by gc-outcome-close.
	CoordinatorOutcomeProducerDispositionMetadataKey = "gc.coordinator_outcome.producer_disposition"
	// CrossStoreBlockerMetadataKey names, on a cross-store gate, the blocker
	// it mirrors: a bead held in another store that the gate's dependents must
	// wait for (internal/dispatch cross_store_gate.go).
	CrossStoreBlockerMetadataKey = "gc.cross_store_blocker"
	// CrossStoreGateOwnerMetadataKey names, on a cross-store gate, the drain
	// control that minted it. One gate serves every item of that drain waiting
	// on the same blocker, and the gate is released once the control closes.
	CrossStoreGateOwnerMetadataKey = "gc.cross_store_gate_owner"
	// CrossStoreGateStateMetadataKey records a cross-store gate's state:
	// "unresolved" (open; no store holds its blocker), "released" (closed by
	// the controller; reopened if its blocker opens again), "retired" (closed
	// by the controller because its drain control finished) or "overridden"
	// (closed by an operator; final).
	CrossStoreGateStateMetadataKey = "gc.cross_store_gate_state"
	// CrossStoreGateRetiredFromMetadataKey records, on a retired cross-store
	// gate, the state it was retired from: "open" (the release pass never
	// released it) or "released". A drain control that is reopened hands the
	// gate back accordingly.
	CrossStoreGateRetiredFromMetadataKey = "gc.cross_store_gate_retired_from"
	// CrossStoreGateUnresolvedAtMetadataKey is when a cross-store gate was
	// first found unresolved (RFC3339): the persisted anchor its control.stalled
	// event reports as first_seen.
	CrossStoreGateUnresolvedAtMetadataKey = "gc.cross_store_gate_unresolved_at"
	CurrentRunIDMetadataKey               = "gc.current_run_id"
	CwdMetadataKey                        = "gc.cwd"
	// AttachFencePendingMetadataKey marks a fenced attach's sub-DAG root
	// between speculative (deferred, non-runnable) creation and the CAS-last
	// epoch fence committing. Cleared on activation; a root still carrying it
	// is a pre-fence candidate that idempotency recovery either activates
	// (deterministically, when it is the surviving candidate) or neutralizes.
	AttachFencePendingMetadataKey = "gc.attach_fence_pending"
	// AttachRootIDMetadataKey is stamped on every non-root bead of a sub-DAG
	// molecule.Attach creates, holding that sub-DAG's root ID. It is consumed
	// by existingAttachIDMapping, which scopes idempotency recovery's step-ref
	// match to one attachment so it never adopts a sibling attachment's bead
	// under the same workflow root. It is deliberately not MoleculeIDMetadataKey:
	// ResolveRunID ranks that key above RootBeadIDMetadataKey, so reusing it
	// would re-root these beads' run chain at the sub-DAG.
	AttachRootIDMetadataKey              = "gc.attach_root_id"
	DeferredAssigneeMetadataKey          = "gc.deferred_assignee"
	DeferredExecutionRoutedToMetadataKey = "gc.deferred_execution_routed_to"
	DeferredRoutedToMetadataKey          = "gc.deferred_routed_to"
	DeferredTypeMetadataKey              = "gc.deferred_type"
	DetachedMetadataKey                  = "gc.detached"
	DrainContextMetadataKey              = "gc.drain_context"
	DrainContinuationGroupMetadataKey    = "gc.drain_continuation_group"
	DrainControlIDMetadataKey            = "gc.drain_control_id"
	DrainCountMetadataKey                = "gc.drain_count"
	DrainFormulaMetadataKey              = "gc.drain_formula"
	DrainIndexMetadataKey                = "gc.drain_index"
	DrainItemSingleLaneMetadataKey       = "gc.drain_item_single_lane"
	DrainManifestMetadataKey             = "gc.drain_manifest.v1"
	DrainMaxUnitsMetadataKey             = "gc.drain_max_units"
	DrainMemberAccessMetadataKey         = "gc.drain_member_access"
	DrainMemberIDMetadataKey             = "gc.drain_member_id"
	DrainMemberUnresolvedMetadataKey     = "gc.drain_member_unresolved"
	DrainOnItemFailureMetadataKey        = "gc.drain_on_item_failure"
	DrainParentConvoyIDMetadataKey       = "gc.drain_parent_convoy_id"
	DrainStateMetadataKey                = "gc.drain_state"
	DrainUnitKeyMetadataKey              = "gc.drain_unit_key"
	// DrainUnprojectedBlockersMetadataKey is what drains written by older
	// builds left on an item root whose source member had an open out-of-convoy
	// blocker in another class store: the item workflow ran without that
	// constraint. Drains no longer write it — they hold the item behind a
	// cross-store gate instead (internal/dispatch cross_store_gate.go) — and it
	// is kept so the roots that carry it still read. Comma-separated bead ids.
	DrainUnprojectedBlockersMetadataKey  = "gc.drain_unprojected_blockers"
	DurationMsMetadataKey                = "gc.duration_ms"
	DynamicFragmentMetadataKey           = "gc.dynamic_fragment"
	ExcludeClaimantsMetadataKey          = "gc.exclude_claimants"
	ExclusiveDrainReservationMetadataKey = "gc.exclusive_drain_reservation"
	ExecutionRigContextMetadataKey       = "gc.execution_rig_context"
	ExecutionRoutedToMetadataKey         = "gc.execution_routed_to"
	ExitCodeMetadataKey                  = "gc.exit_code"
	FailedAttemptMetadataKey             = "gc.failed_attempt"
	FailureClassMetadataKey              = "gc.failure_class"
	FailureOwnerMetadataKey              = "gc.failure_owner"
	FailureReasonMetadataKey             = "gc.failure_reason"
	FailureSubjectMetadataKey            = "gc.failure_subject"
	FanoutModeMetadataKey                = "gc.fanout_mode"
	FanoutStateMetadataKey               = "gc.fanout_state"
	FinalDispositionMetadataKey          = "gc.final_disposition"
	FinalizerBeadIDMetadataKey           = "gc.finalizer_bead_id"
	ForEachMetadataKey                   = "gc.for_each"
	FormulaMetadataKey                   = "gc.formula"
	FormulaContractMetadataKey           = "gc.formula_contract"
	FormulaHashMetadataKey               = "gc.formula_hash"
	FormulaNameMetadataKey               = "gc.formula_name"
	FormulaSourceMetadataKey             = "gc.formula_source"
	GateTypeMetadataKey                  = "gc.gate_type" // declared [steps.gate] type, stamped verbatim: gc stores have no gate-condition column
	GCExemptMetadataKey                  = "gc.gc_exempt"
	Graphv2RootKeyMetadataKey            = "gc.graphv2_root_key"
	IdempotencyKeyMetadataKey            = "gc.idempotency_key"
	InputConvoyIDMetadataKey             = "gc.input_convoy_id"
	InstantiatingMetadataKey             = "gc.instantiating"
	IterationMetadataKey                 = "gc.iteration"
	ItemRootKeyMetadataKey               = "gc.item_root_key"
	KindMetadataKey                      = "gc.kind"
	// CompletionFactsConvergedMetadataKey stamps a graph.v2 workflow root whose
	// completion facts the completions backstop has fully reconciled: the root
	// is closed, every listed step is closed, and every emittable fact is in
	// the journal. A closed root's steps never change again, so the stamp is
	// terminal and the backstop sweep skips stamped roots instead of paying a
	// per-root step listing to rediscover a converged state every hour
	// (ga-wevcl). Live closes on stamped roots remain covered by the delta
	// lane, which reacts to the close events themselves.
	CompletionFactsConvergedMetadataKey = "gc.completion_facts_converged"
	LabelRevisionMetadataKey            = "gc.label_rev" // label CAS bookkeeping; see beads.NativeDoltStore.updateLabelsIfMatch
	LastFailureClassMetadataKey         = "gc.last_failure_class"
	LastFinalizeErrorMetadataKey        = "gc.last_finalize_error"
	LeaseOwnerMetadataKey               = "gc.lease_owner"
	LogicalBeadIDMetadataKey            = "gc.logical_bead_id"
	MaxAttemptsMetadataKey              = "gc.max_attempts"
	MissingRootBeadIDMetadataKey        = "gc.missing_root_bead_id"
	ModelMetadataKey                    = "gc.model"
	NativeStepDependenciesMetadataKey   = "gc.native_step_dependencies.v1"
	NextAttemptMetadataKey              = "gc.next_attempt"
	OnExhaustedMetadataKey              = "gc.on_exhausted"
	OnFailMetadataKey                   = "gc.on_fail"
	OriginalKindMetadataKey             = "gc.original_kind"
	OutcomeBeadIDMetadataKey            = "gc.outcome_bead_id"
	OutcomeMetadataKey                  = "gc.outcome"
	OutputJSONMetadataKey               = "gc.output_json"
	OutputJSONRequiredMetadataKey       = "gc.output_json_required"
	ParentBeadIDMetadataKey             = "gc.parent_bead_id"
	ParentConvoyIDMetadataKey           = "gc.parent_convoy_id"
	PartialFragmentMetadataKey          = "gc.partial_fragment"
	PartialRetryMetadataKey             = "gc.partial_retry"
	PackMetadataKey                     = "gc.pack"
	PackRootMetadataKey                 = "gc.pack_root"
	PackWorkspaceMetadataKey            = "gc.pack_workspace"
	PerDispatchModelMetadataKey         = "gc.per_dispatch_model"
	RalphStepIDMetadataKey              = "gc.ralph_step_id"
	ReasoningMetadataKey                = "gc.reasoning"
	RequiredArtifactMetadataKey         = "gc.required_artifact"
	RequiredArtifactsMetadataKey        = "gc.required_artifacts"
	ReviewGateMetadataKey               = "gc.review_gate"
	RetryAttemptMetadataKey             = "gc.retry_attempt" // see attempt.go
	RetryCountMetadataKey               = "gc.retry_count"
	RetryFromMetadataKey                = "gc.retry_from"
	RetrySessionRecycledMetadataKey     = "gc.retry_session_recycled"
	RetryStateMetadataKey               = "gc.retry_state"
	RigRootMetadataKey                  = "gc.rig_root"
	RootBeadIDMetadataKey               = "gc.root_bead_id"
	RootSettleFailedAtMetadataKey       = "gc.root_settle_failed_at"
	RootSettleFailedMetadataKey         = "gc.root_settle_failed"
	// RootStoreRefMetadataKey records the SCOPE a graph tree runs in:
	// city:<name> or rig:<name>. It is never a location. On a split city every
	// graph bead lives in the city binding whatever its scope (the S4
	// placement rule), so a reader that needs the bead finds it by residence
	// (the binding probe first), and only takes the scope from this key.
	RootStoreRefMetadataKey          = "gc.root_store_ref"
	RouteQuarantineMetadataKey       = "gc.route_recovery_quarantined"
	RouteQuarantineReasonMetadataKey = "gc.route_recovery_quarantine_reason"
	// RoutedAtMetadataKey records WHEN gc.routed_to was last stamped by a handoff,
	// so a route-away release can require the route to have settled before it
	// treats a live owning session as the stale source (sr-wz8.3).
	RoutedAtMetadataKey        = "gc.routed_at"
	RoutedToMetadataKey        = "gc.routed_to"
	RunTargetMetadataKey       = "gc.run_target"
	RuntimeVarsMetadataKey     = "gc.graphv2_vars.v1"
	ScopeKindMetadataKey       = "gc.scope_kind"
	ScopeNameMetadataKey       = "gc.scope_name"
	ScopeRefMetadataKey        = "gc.scope_ref"
	ScopeRoleMetadataKey       = "gc.scope_role"
	SessionAffinityMetadataKey = "gc.session_affinity"
	SessionIDMetadataKey       = "gc.session_id"
	// StrandedMetadataKey ("true"), StrandedSessionMetadataKey (the closed
	// session's bead ID) and StrandedAssigneeMetadataKey (the claim's assignee
	// when it was kept) mark a claim a close kept because no lane serves it
	// (owner ruling O5, revised): stranded work, which session.stranded_claims
	// reports while the claim is still assigned as it was kept. A release
	// clears all three (SessionAffinityMetadataKeys).
	StrandedMetadataKey         = "gc.stranded"
	StrandedSessionMetadataKey  = "gc.stranded_session"
	StrandedAssigneeMetadataKey = "gc.stranded_assignee"
	// SessionIDCamelMetadataKey is the camelCase variant some bead writers stamp
	// alongside the snake_case SessionIDMetadataKey; both are read when resolving a
	// bead's session link.
	SessionIDCamelMetadataKey = "gc.sessionId"
	SessionNameMetadataKey    = "gc.session_name"
	// SessionNameCamelMetadataKey is the camelCase variant of SessionNameMetadataKey,
	// mirroring SessionIDCamelMetadataKey.
	SessionNameCamelMetadataKey = "gc.sessionName"
	SourceBeadIDMetadataKey     = "gc.source_bead_id"
	SourceStepSpecMetadataKey   = "gc.source_step_spec"
	SourceStoreRefMetadataKey   = "gc.source_store_ref"
	SpawnedCountMetadataKey     = "gc.spawned_count"
	SpecForMetadataKey          = "gc.spec_for"
	SpecForRefMetadataKey       = "gc.spec_for_ref"
	StderrMetadataKey           = "gc.stderr"
	StdoutMetadataKey           = "gc.stdout"
	// StepDefinedEmittedMetadataKey records, on a graph.v2 physical step bead,
	// that its execution.step_defined fact has already been emitted AND
	// acknowledged durable. The level-triggered projector restates the full
	// graph every control tick; this per-step marker is what makes that
	// restatement idempotent, so a step_defined is emitted once and a steady
	// tick restates nothing (ga-rd8le). A step still lacking the marker —
	// freshly created, or one whose emit was not acknowledged durable (a dropped
	// append, or a recorder that cannot promise durability) — is emitted and
	// marked on the next healthy tick, so every creator and recovery path
	// self-heals. The mark is written only after the emit is acknowledged, so a
	// dropped emit never marks the step and is safely re-emitted; presence alone
	// is significant, and the stamped RFC3339 value is for observability only.
	//
	// The marker is durable on the step bead, while the emitted step_defined
	// lives in the event journal, which retention can trim: with opt-in archive
	// retention (events.rotation.archive_retain_age) a long-lived run's
	// once-emitted step_defined can age out of the retained journal while this
	// marker persists, so a consumer reading only retained events may no longer
	// see it. The offline full restate ('gc events reemit-execution') is the
	// reemit path — it drives Projection.Events, which ignores this marker and
	// re-states every step, so it re-materializes any aged-out definition.
	//
	// A host crash is the second way the two can diverge: the acknowledged
	// append is not fsynced, so an OS crash can lose the JSONL line while this
	// marker — written to a separate store with its own commit durability —
	// survives. The same reemit path ('gc events reemit-execution')
	// re-materializes the lost definition.
	StepDefinedEmittedMetadataKey = "gc.step_defined_emitted"
	StepIDMetadataKey             = "gc.step_id"
	StepRefMetadataKey            = "gc.step_ref"
	StepTimeoutMetadataKey        = "gc.step_timeout"
	SyntheticKindMetadataKey      = "gc.synthetic_kind"
	SyntheticMetadataKey          = "gc.synthetic"
	TemplateMetadataKey           = "gc.template"
	TerminalMetadataKey           = "gc.terminal"
	// TriggerBeadIDMetadataKey records, on a demand-spawned SESSION's bead, the
	// id of the bead whose demand spawned it. It is controller demand
	// bookkeeping only: it is never exported into the session's shell, which
	// sees just GC_SPAWN_ORIGIN=demand, and a session names its own bead with
	// `gc hook current --id-only` (CurrentClaimBeadIDMetadataKey).
	TriggerBeadIDMetadataKey = "gc.trigger_bead_id"
	// InfraMigratedFromMetadataKey stamps a bead the storage-class migration
	// copied into a binding with the name of the binding it came from, so a
	// resumed attempt can tell a row it wrote from content the destination
	// already owned.
	InfraMigratedFromMetadataKey = "gc.infra_migrated_from"
	// InfraReversedFromMetadataKey stamps a bead the reverse migration (`gc
	// storage migrate --to-work` or --to-rigs) copied out of a binding back
	// into a work or rig store, with the binding and the run, so a resumed
	// reverse can tell a row it wrote from one the store already held, and
	// --abort-reverse removes exactly those rows.
	InfraReversedFromMetadataKey = "gc.infra_reversed_from"
	// MigratedCrossEdgesMetadataKey records, on a bead, the cross-boundary
	// edges a writer dropped rather than write across stores: a JSON list of
	// {dir, type, other, other_status_at_import, payload, action}. No
	// cross-store edge is ever written, so this keeps the history readable.
	// The rig importer records it on a bead it moved into the city binding,
	// where the rig's retained-source backup is authoritative for a reverse.
	// `gc doctor --fix` records it on a work row whose malformed "<type>:<id>"
	// blocks literal it removed because only the binding holds <id>; there
	// the entry, payload included, is the only trace of that edge.
	MigratedCrossEdgesMetadataKey = "gc.migrated_cross_edges"
	// MigratedParkedHoldMetadataKey records, on a bead a storage migration
	// carried into a class binding, the hold bd parked it with in its
	// source store and the binding cannot record (an undated deferral, or a
	// status such as blocked, pinned or hooked): a JSON object
	// {status, defer_until}. The binding holds such a bead with a defer_until
	// far in the future instead, so it stays out of every ready view, and
	// the reverse migration (`gc storage migrate --to-work`) restores the
	// recorded status and defer_until from it.
	MigratedParkedHoldMetadataKey = "gc.migrated_parked_hold"
	// TriggerBeadStoreRefMetadataKey records the store ref of the bead named by
	// TriggerBeadIDMetadataKey. Like that key it is controller demand
	// bookkeeping and never reaches the session's shell.
	TriggerBeadStoreRefMetadataKey = "gc.trigger_bead_store_ref"
	TruncatedMetadataKey           = "gc.truncated"
	WorkBranchMetadataKey          = "gc.work_branch"
	WorkCommitMetadataKey          = "gc.work_commit"
	WorkDirMetadataKey             = "gc.work_dir"
	WorkDirReleasedAtMetadataKey   = "gc.work_dir_released_at"
	WorkOutcomeMetadataKey         = "gc.work_outcome"
	WorkVerificationMetadataKey    = "gc.work_verification"
	WorktreeBaseRefMetadataKey     = "gc.worktree_base_ref"
	WorktreeBaseSHAMetadataKey     = "gc.worktree_base_sha"
	WorktreeCreatorMetadataKey     = "gc.worktree_creator"
	WorktreeGenerationMetadataKey  = "gc.worktree_generation"
	WorktreeLifecycleMetadataKey   = "gc.worktree_lifecycle"
	WorktreeOwnerMetadataKey       = "gc.worktree_owner"
	WorktreeRepoMetadataKey        = "gc.worktree_repo"
	WorktreeRootMetadataKey        = "gc.worktree_root"
	WorkflowIDMetadataKey          = "gc.workflow_id"
	// WorkflowExpandedMetadataKey marks a graph.v2 workflow root that was
	// compiled with real child steps beyond the root itself. Its absence
	// distinguishes a genuinely root-only (#2763-shape) molecule, whose root
	// IS the unit of work and must remain claimable via its RoutedToMetadataKey
	// or the legacy RunTargetMetadataKey fallback, from an expanded root, which
	// is a latch closed by workflow-finalize and is never fresh worker demand
	// through any route, an explicit RoutedToMetadataKey included — see
	// workflowTopologyIsNonExecutable in cmd/gc (#5900).
	WorkflowExpandedMetadataKey = "gc.workflow_expanded"
	// HandoffBeadIDMetadataKey is the optional successor pointer a closer may
	// stamp alongside WorkOutcomeMetadataKey = "blocked": the bead that now
	// carries the blocked work. It is read-only information (`gc graph` shows
	// it next to the blocker); nothing rewires dependents from it.
	HandoffBeadIDMetadataKey = "gc.handoff_bead_id"
)

// InitiatorMetadataKey records who launched a piece of work: the key id (kid)
// of the verified write grant on the API request that created a run root, a
// routed bead or a generic bead. The kid names the key that signed the grant,
// so it identifies a person only when each principal signs with a key of
// their own, and the same launcher's work carries a new value after a key
// rotation. On the API it is server-owned: the generic bead API refuses a
// client-supplied value, and a request with no verified principal stamps
// nothing. Two writers copy a value instead of verifying a grant. The drain
// dispatcher copies its run root's value onto each item workflow root it
// instantiates, so that copy is as trustworthy as the run root's. A local
// `gc sling` run from inside a session stamps the initiator of the work that
// session has claimed (cmd/gc sling_inherit.go). Such a value is only as
// trustworthy as the stamp it was copied from and the session identity in the
// caller's environment, and nothing on the bead tells it apart from a
// grant-verified one.
const InitiatorMetadataKey = "gc.initiator"

// LaunchRefusedMetadataKey says, on a work bead, why the last launch for it was
// refused: an opt_* permission option no launch can honor, or one that changes
// what the config wrote. The controller writes it together with HumanLabel, which
// keeps the bead out of dispatch until somebody corrects the option and takes the
// label off. It is a note for that person: nothing reads it to decide.
const LaunchRefusedMetadataKey = "gc.launch_refused"

// CityPresenceMetadataKey holds, on a city presence record (a bead labeled
// gc:city-presence, internal/citypresence), the JSON record that says which
// city uses the bead store, from which host and directory, as which scope (its
// city store or a named rig's), and until when the record is live. A running
// controller rewrites it every refresh, so it is one key: a write replaces the
// whole record and can never leave half of an old one behind.
const CityPresenceMetadataKey = "gc.city_presence"

// OwnerNamespaceMetadataKey is the creation stamp a rig with federation =
// "rig" writes on every row created through its guarded store: the rig's
// identity namespace ("<rig>/" under the actor fold). It marks a gc-created row
// that carries no owner identity as the creating city's. Only that store
// writes it.
const OwnerNamespaceMetadataKey = "gc.owner_namespace"

// Work-record metadata keys (ADR-0009). These bind a work bead to its claim
// and its outcome so observability/eval can answer "what work was done, by
// whom, with what artifact, to what end":
//
//   - WorkBranchMetadataKey ("gc.work_branch") — the git branch the claiming
//     worker is on; the durable handle from the bead to its work. Stamped at
//     claim time alongside WorkDirMetadataKey and read by the close gate.
//   - WorkOutcomeMetadataKey ("gc.work_outcome") — the typed close disposition,
//     one of "shipped" | "no-op" | "blocked" | "abandoned". Deliberately NOT
//     OutcomeMetadataKey ("gc.outcome"): that key is the control-plane step
//     result ("pass"/"fail"/"skipped") read by internal/dispatch, a disjoint
//     vocabulary that must not be overloaded.
//   - WorkCommitMetadataKey ("gc.work_commit") — the commit SHA that satisfied
//     the bead; required when the outcome is "shipped" and validated reachable
//     on WorkBranchMetadataKey by the close gate. Named in the gc.work_* family
//     (not a bare "gc.commit") to avoid collision with future commit concepts.
//   - WorkVerificationMetadataKey ("gc.work_verification") — the verification
//     record (gate result, "manual", or a link) backing a shipped outcome.
//   - HandoffBeadIDMetadataKey ("gc.handoff_bead_id") — optional; on a
//     "blocked" close, the successor bead carrying the work. Never required by
//     the close gate and never acted on automatically: dependents stay wired to
//     the blocked bead until an agent re-points them.
//
// The set of valid WorkOutcomeMetadataKey values and the "shipped requires a
// commit on the branch" rule live with the close gate in cmd/gc.

// WorkDirReleasedAtMetadataKey ("gc.work_dir_released_at") is a best-effort
// RFC3339 timestamp stamped onto a workflow root by workflow-finalize when the
// workflow's outcome is Pass and the root carries WorkDirMetadataKey. It is a
// voluntary end-of-use hint for the borrow-veto reaper scan, never
// authoritative on its own — a write failure here must not abort finalize.

// FormulaVarPrefix is the dynamic key prefix under which formula-supplied
// variables are written as gc.var.<name>. The suffix is open-world (a
// user-authored variable name), so it is declared as a prefix, not enumerated.
const FormulaVarPrefix = Namespace + "var."

// IdemPrefix is the key prefix for the remote rig-create idempotency record's
// metadata (gc.idem.kind/city/request_id/digest/state/event_cursor/rig_name,
// the open-world gc.idem.result.* success fields, and gc.idem.created_dir/dolt_db
// rollback manifest). This is an internal-to-internal/api namespace whose keys
// are defined once as local constants next to their reader/writer (rigidem.go),
// so it is declared as a prefix here rather than re-enumerated in this file.
const IdemPrefix = Namespace + "idem."

// Directory keys: a deliberate non-"gc."-prefixed sibling family on bead
// metadata, declared here so the vocabulary has one home. Their read/write
// fallback semantics (canonical-then-legacy) live with their owner in
// internal/beads/contract/metadata.go, which aliases these constants. They are
// not in KnownMetadataKeys because the drift guard's key-shape rule only
// covers the gc. namespace. Note these are distinct from the gc.-prefixed
// WorkDirMetadataKey ("gc.work_dir") above.
const (
	// WorkerDirMetadataKey records the agent process working directory on
	// session beads.
	WorkerDirMetadataKey = "worker_dir"

	// ArtifactDirMetadataKey records the work artifact directory on task and
	// molecule beads.
	ArtifactDirMetadataKey = "artifact_dir"

	// LegacyWorkDirMetadataKey is the deprecated key that overloaded both
	// meanings; reads still fall back to it on session beads.
	LegacyWorkDirMetadataKey = "work_dir"
)

// Session-attribute keys: the non-"gc."-prefixed family written onto SESSION
// beads (the sibling of the directory keys above; session beads spell their
// attributes bare — "state", "session_name", "currently_processing_bead_id" —
// and those live with their owner in internal/session). Only the keys a second
// package must agree on are declared here, so the vocabulary has one home. Like
// the directory keys they are intentionally NOT in KnownMetadataKeys, whose
// drift guard only covers the gc. namespace.
const (
	// CurrentClaimBeadIDMetadataKey records, on the CLAIMING SESSION's bead, the
	// id of the work bead that session most recently claimed through
	// `gc hook --claim`. It is the durable back-channel that makes the claimed
	// step id readable from the step's own shell: GC_BEAD_ID exists only in the
	// dispatch condition-script environment (internal/convergence/condition.go),
	// and no session shell carries a trigger bead id (see
	// TriggerBeadIDMetadataKey), so without this stamp a formula step cannot
	// name the bead it is running and silently skips its own close.
	// `gc hook current` reads it back.
	//
	// It is deliberately distinct from internal/session.CurrentBeadIDKey
	// ("currently_processing_bead_id"), which the session RECONCILER stamps when
	// it wakes a session with an already-assigned work bead. That key describes
	// a controller-side assignment; this one describes a claim the session made
	// for itself, and the two lanes must not clobber each other's value.
	//
	// A stale stamp is dangerous for the same reason a stale session-affinity
	// key is (see SessionAffinityMetadataKeys): a session that has released its
	// work would otherwise keep naming a bead it no longer owns, and the next
	// step to ask `gc hook current` would close somebody else's bead. Every path
	// that takes work off a session clears it.
	CurrentClaimBeadIDMetadataKey = "current_claim_bead_id"
)

// Dispatch metadata keys: a non-"gc."-prefixed family that sling writes onto
// work and source beads to wire molecules together and record the merge
// strategy. They predate the gc. namespace convention and their on-store
// strings are load-bearing (the run-chain resolver in runid.go and the graph
// dispatch readers key on them), so they are declared here — like the
// directory keys above — to give the vocabulary one home without changing any
// wire value. They are intentionally NOT in KnownMetadataKeys, whose drift
// guard only covers the gc. namespace.
const (
	// MoleculeIDMetadataKey links a poured/wisp work bead to its molecule root.
	MoleculeIDMetadataKey = "molecule_id"

	// MoleculeFailedMetadataKey marks the beads of a partially-instantiated
	// molecule as failed (value "true"). Written by internal/molecule
	// markFailed on instantiation error paths; read by
	// dispatch/sling/cmd/gc to skip or close failed roots.
	MoleculeFailedMetadataKey = "molecule_failed"

	// MergeStrategyMetadataKey records the merge strategy chosen for a slung bead.
	MergeStrategyMetadataKey = "merge_strategy"
)

// Accepted MergeStrategyMetadataKey values. They are part of the bead-metadata
// contract shared by `gc sling`, the HTTP sling endpoint, rig config, and the
// pack formulas that read merge_strategy back off a work bead, so they must not
// change without a migration. An absent key is not one of these values —
// consumers read "unset" as their own implicit default.
const (
	// MergeStrategyDirect merges the work branch into its target branch.
	MergeStrategyDirect = "direct"
	// MergeStrategyMR delivers the work through a merge/pull request rather
	// than by pushing to the target branch.
	MergeStrategyMR = "mr"
	// MergeStrategyLocal leaves the work on its branch with no merge and no
	// request; the consumer decides what to do with it.
	MergeStrategyLocal = "local"
)

// KnownMergeStrategies lists every accepted MergeStrategyMetadataKey value, in
// the order validators render them into "valid values are ..." messages.
var KnownMergeStrategies = []string{MergeStrategyDirect, MergeStrategyMR, MergeStrategyLocal}

// IsKnownMergeStrategy reports whether s is an accepted merge strategy. The
// comparison is exact: the empty string is "unset" rather than a strategy, and
// callers are expected to trim before asking.
func IsKnownMergeStrategy(s string) bool {
	for _, known := range KnownMergeStrategies {
		if s == known {
			return true
		}
	}
	return false
}

// OptionMetadataPrefix is the dynamic non-"gc."-prefixed key prefix under
// which provider option choices are stored as opt_<OptionsSchema key> (e.g.
// opt_model, opt_effort) on session and work beads. The suffix is open-world
// (a pack-authored OptionsSchema key), so it is declared as a prefix, not
// enumerated — the non-gc sibling of FormulaVarPrefix. Like the directory
// keys above, it is not in KnownMetadataPrefixes because the drift guard's
// key-shape rule only covers the gc. namespace.
const OptionMetadataPrefix = "opt_"

// Operator-hold keys of a retry control (formula-spec-v2 §3.2 on_hard_fail).
const (
	// OnHardFailMetadataKey selects what a retry control does when an attempt
	// fails hard: OnHardFailFail closes it (the behavior when the key is
	// absent), OnHardFailHold keeps it open for an operator decision.
	OnHardFailMetadataKey = "gc.on_hard_fail"
	// HeldAttemptMetadataKey records the number of the latest attempt whose
	// hard failure held the retry control for an operator. A hold of a later
	// attempt rebinds it; nothing clears it, and once a later attempt exists
	// it decides nothing.
	HeldAttemptMetadataKey = "gc.held_attempt"
	// HoldReleasePrefix is the prefix of a held retry control's release keys,
	// gc.hold_release.<N>, one for each attempt N an operator released
	// (HoldReleaseMetadataKey).
	HoldReleasePrefix = Namespace + "hold_release."
)

// HoldReleaseMetadataKey returns gc.hold_release.<attempt>, the key that
// records an operator's decision on that held attempt of a retry control:
// HoldReleaseRetry or HoldReleaseFail. The control dispatcher carries it out
// when it evaluates that attempt. Each attempt has a key of its own, so a
// release decides only the attempt it names: once a later attempt exists the
// dispatcher never reads the key again, and a write that lands late changes
// nothing. A held attempt takes one decision, and its key stays on the control
// after the dispatcher carries it out.
func HoldReleaseMetadataKey(attempt int) string {
	return HoldReleasePrefix + strconv.Itoa(attempt)
}

// KnownMetadataKeys lists every engine-owned bead-metadata key this package
// declares. The guard test asserts every gc.* metadata literal used in non-test
// Go resolves to a member of this slice (or a KnownMetadataPrefixes entry).
var KnownMetadataKeys = []string{
	AttemptLogMetadataKey,
	AttemptMetadataKey,
	AwaitingHumanMetadataKey,
	BackoffCountMetadataKey,
	BackoffLastSetMetadataKey,
	BackoffUntilMetadataKey,
	BondMetadataKey,
	BondVarsMetadataKey,
	BoundStepIDMetadataKey,
	BrainParentSIDMetadataKey,
	BudgetDeferredUntilMetadataKey,
	CancelRequestedMetadataKey,
	CheckInfraRetryMetadataKey,
	CheckModeMetadataKey,
	CheckPathMetadataKey,
	CheckTimeoutMetadataKey,
	CityPathMetadataKey,
	CityPresenceMetadataKey,
	ClaimedAtMetadataKey,
	ClaimGenerationMetadataKey,
	ClosedByAttemptMetadataKey,
	ContinuationGroupMetadataKey,
	ControlEpochMetadataKey,
	ControlForMetadataKey,
	ControlPendingReasonMetadataKey,
	ControlPendingCountMetadataKey,
	ControlPendingFirstSeenMetadataKey,
	ControlPendingStalledMetadataKey,
	ControlQuarantineReasonMetadataKey,
	ControlQuarantinedAtMetadataKey,
	ControlQuarantinedMetadataKey,
	ControllerErrorClassMetadataKey,
	ControllerErrorMetadataKey,
	ControllerRetryableMetadataKey,
	ControllerRetryFirstSeenMetadataKey,
	ControllerRetryCountMetadataKey,
	CoordinatorOutcomeProducerDispositionMetadataKey,
	CrossStoreBlockerMetadataKey,
	CrossStoreGateOwnerMetadataKey,
	CrossStoreGateRetiredFromMetadataKey,
	CrossStoreGateStateMetadataKey,
	CrossStoreGateUnresolvedAtMetadataKey,
	CurrentRunIDMetadataKey,
	CwdMetadataKey,
	AttachFencePendingMetadataKey,
	AttachRootIDMetadataKey,
	DeferredAssigneeMetadataKey,
	DeferredExecutionRoutedToMetadataKey,
	DeferredRoutedToMetadataKey,
	DeferredTypeMetadataKey,
	DetachedMetadataKey,
	DrainContextMetadataKey,
	DrainContinuationGroupMetadataKey,
	DrainControlIDMetadataKey,
	DrainCountMetadataKey,
	DrainFormulaMetadataKey,
	DrainIndexMetadataKey,
	DrainItemSingleLaneMetadataKey,
	DrainManifestMetadataKey,
	DrainMaxUnitsMetadataKey,
	DrainMemberAccessMetadataKey,
	DrainMemberIDMetadataKey,
	DrainMemberUnresolvedMetadataKey,
	DrainOnItemFailureMetadataKey,
	DrainParentConvoyIDMetadataKey,
	DrainStateMetadataKey,
	DrainUnitKeyMetadataKey,
	DrainUnprojectedBlockersMetadataKey,
	DurationMsMetadataKey,
	DynamicFragmentMetadataKey,
	ExcludeClaimantsMetadataKey,
	ExclusiveDrainReservationMetadataKey,
	ExecutionRigContextMetadataKey,
	ExecutionRoutedToMetadataKey,
	ExitCodeMetadataKey,
	FailedAttemptMetadataKey,
	FailureClassMetadataKey,
	FailureOwnerMetadataKey,
	FailureReasonMetadataKey,
	FailureSubjectMetadataKey,
	FanoutModeMetadataKey,
	FanoutStateMetadataKey,
	FinalDispositionMetadataKey,
	FinalizerBeadIDMetadataKey,
	ForEachMetadataKey,
	FormulaMetadataKey,
	FormulaContractMetadataKey,
	FormulaHashMetadataKey,
	FormulaNameMetadataKey,
	FormulaSourceMetadataKey,
	GateTypeMetadataKey,
	GCExemptMetadataKey,
	HeldAttemptMetadataKey,
	Graphv2RootKeyMetadataKey,
	HandoffBeadIDMetadataKey,
	IdempotencyKeyMetadataKey,
	InitiatorMetadataKey,
	InputConvoyIDMetadataKey,
	InstantiatingMetadataKey,
	IterationMetadataKey,
	ItemRootKeyMetadataKey,
	KindMetadataKey,
	LabelRevisionMetadataKey,
	LastFailureClassMetadataKey,
	LaunchRefusedMetadataKey,
	LastFinalizeErrorMetadataKey,
	LeaseOwnerMetadataKey,
	LogicalBeadIDMetadataKey,
	MaxAttemptsMetadataKey,
	MissingRootBeadIDMetadataKey,
	ModelMetadataKey,
	NativeStepDependenciesMetadataKey,
	NextAttemptMetadataKey,
	OnExhaustedMetadataKey,
	OnFailMetadataKey,
	OnHardFailMetadataKey,
	OriginalKindMetadataKey,
	OutcomeBeadIDMetadataKey,
	OutcomeMetadataKey,
	OutputJSONMetadataKey,
	OutputJSONRequiredMetadataKey,
	OwnerNamespaceMetadataKey,
	ParentBeadIDMetadataKey,
	ParentConvoyIDMetadataKey,
	PartialFragmentMetadataKey,
	PartialRetryMetadataKey,
	PackMetadataKey,
	PackRootMetadataKey,
	PackWorkspaceMetadataKey,
	PerDispatchModelMetadataKey,
	RalphStepIDMetadataKey,
	ReasoningMetadataKey,
	RequiredArtifactMetadataKey,
	RequiredArtifactsMetadataKey,
	ReviewGateMetadataKey,
	RetryAttemptMetadataKey,
	RetryCountMetadataKey,
	RetryFromMetadataKey,
	RetrySessionRecycledMetadataKey,
	RetryStateMetadataKey,
	RigRootMetadataKey,
	RootBeadIDMetadataKey,
	RootSettleFailedAtMetadataKey,
	RootSettleFailedMetadataKey,
	RootStoreRefMetadataKey,
	RouteQuarantineMetadataKey,
	RouteQuarantineReasonMetadataKey,
	RoutedAtMetadataKey,
	RoutedToMetadataKey,
	RunTargetMetadataKey,
	RuntimeVarsMetadataKey,
	ScopeKindMetadataKey,
	ScopeNameMetadataKey,
	ScopeRefMetadataKey,
	ScopeRoleMetadataKey,
	SessionAffinityMetadataKey,
	SessionIDMetadataKey,
	StrandedMetadataKey,
	StrandedSessionMetadataKey,
	StrandedAssigneeMetadataKey,
	SessionIDCamelMetadataKey,
	SessionNameMetadataKey,
	SessionNameCamelMetadataKey,
	SourceBeadIDMetadataKey,
	SourceStepSpecMetadataKey,
	SourceStoreRefMetadataKey,
	SpawnedCountMetadataKey,
	SpecForMetadataKey,
	SpecForRefMetadataKey,
	StderrMetadataKey,
	StdoutMetadataKey,
	StepDefinedEmittedMetadataKey,
	StepIDMetadataKey,
	StepRefMetadataKey,
	StepTimeoutMetadataKey,
	SyntheticKindMetadataKey,
	SyntheticMetadataKey,
	TemplateMetadataKey,
	TerminalMetadataKey,
	TriggerBeadIDMetadataKey,
	InfraMigratedFromMetadataKey,
	InfraReversedFromMetadataKey,
	MigratedCrossEdgesMetadataKey,
	MigratedParkedHoldMetadataKey,
	TriggerBeadStoreRefMetadataKey,
	TruncatedMetadataKey,
	WorkBranchMetadataKey,
	WorkCommitMetadataKey,
	WorkDirMetadataKey,
	WorkDirReleasedAtMetadataKey,
	WorkOutcomeMetadataKey,
	WorkVerificationMetadataKey,
	WorktreeBaseRefMetadataKey,
	WorktreeBaseSHAMetadataKey,
	WorktreeCreatorMetadataKey,
	WorktreeGenerationMetadataKey,
	WorktreeLifecycleMetadataKey,
	WorktreeOwnerMetadataKey,
	WorktreeRepoMetadataKey,
	WorktreeRootMetadataKey,
	WorkflowIDMetadataKey,
	WorkflowExpandedMetadataKey,
}

// KnownMetadataPrefixes lists declared open-world key prefixes. A literal that
// begins with one of these is considered declared even though its full key is
// not enumerable.
var KnownMetadataPrefixes = []string{
	FormulaVarPrefix,
	HoldReleasePrefix,
	IdemPrefix,
}

// WorktreeOwnershipEvidenceKeys are the eight worktree-ownership keys a
// provisioner publishes onto a bead after `gc worktree ensure` succeeds. With
// a work dir (WorkDirMetadataKey or LegacyWorkDirMetadataKey) and
// WorkBranchMetadataKey they are the complete evidence the controller turns
// into the verified spec it starts that bead's session in. Their presence is
// what makes a bead's work dir a managed worktree rather than a plain
// directory.
var WorktreeOwnershipEvidenceKeys = []string{
	WorktreeRepoMetadataKey,
	WorktreeRootMetadataKey,
	WorktreeBaseRefMetadataKey,
	WorktreeBaseSHAMetadataKey,
	WorktreeCreatorMetadataKey,
	WorktreeOwnerMetadataKey,
	WorktreeGenerationMetadataKey,
	WorktreeLifecycleMetadataKey,
}

// ManagedWorktreeEvidenceKeys are every key of a bead's managed-worktree
// evidence: the work dir pair, the branch and the eight ownership keys. The
// evidence binds that one bead (the worktree's provenance names it), so a
// bead cloned from it must not inherit any of them.
var ManagedWorktreeEvidenceKeys = append([]string{
	WorkDirMetadataKey,
	LegacyWorkDirMetadataKey,
	WorkBranchMetadataKey,
}, WorktreeOwnershipEvidenceKeys...)

// SessionAffinityMetadataKeys are the metadata keys that pin a work bead to a
// particular live session through continuation-group routing. They must be
// cleared together whenever work is rerouted off its original session without a
// preserved assignee (retry-to-pool, reopen-source, orphan/closed/retired-session
// release); otherwise a later claim re-vacuums the bead onto an unrelated
// session via the stale group. Both cmd/gc and internal/dispatch consume this
// single list so a new affinity key cannot silently fix one clear path while
// leaving another stale.
//
// Of these keys, ContinuationGroupMetadataKey is the active routing vector: the
// hook claim path reads it to vacuum open, unassigned sibling work onto the
// claiming session. SessionAffinityMetadataKey is currently an advisory marker —
// it is written (e.g. internal/dispatch/drain.go) but no Go routing path reads
// it yet, so it is cleared alongside the group for hygiene and future-proofing
// rather than because it gates routing today.
var SessionAffinityMetadataKeys = []string{
	SessionAffinityMetadataKey,
	ContinuationGroupMetadataKey,
	StrandedMetadataKey,
	StrandedSessionMetadataKey,
	StrandedAssigneeMetadataKey,
}
