// Package workertest provides shared worker conformance catalogs, fixtures, and helpers.
package workertest

// RequirementCode is the stable identifier for a conformance requirement.
type RequirementCode string

// revive:disable:exported
const ( //nolint:revive // exported requirement IDs are documented by the catalog helpers.
	// Requirement* are stable worker-conformance requirement identifiers.
	RequirementTranscriptDiscovery                 RequirementCode = "WC-TX-001"
	RequirementTranscriptNormalization             RequirementCode = "WC-TX-002"
	RequirementTranscriptDiagnostics               RequirementCode = "WC-TX-003"
	RequirementTranscriptUsage                     RequirementCode = "WC-TX-USAGE-001"
	RequirementInvocationUsageCost                 RequirementCode = "WC-USAGE-COST-001"
	RequirementInvocationUsageRecording            RequirementCode = "WC-USAGE-RECORD-001"
	RequirementDeliveryQueuesBehindPending         RequirementCode = "WC-DELIVERY-001"
	RequirementAcceptedMessageQueuesBehindPending  RequirementCode = "WC-DELIVERY-002"
	RequirementWaitIdleOutOfReachQueuesAtOnce      RequirementCode = "WC-NUDGE-001"
	RequirementRPPVanishedNudgeNotDelivered        RequirementCode = "WC-RPP-001"
	RequirementRPPTypedOutcomeReachesHandle        RequirementCode = "WC-RPP-002"
	RequirementRPPUnobservedIsDelivered            RequirementCode = "WC-RPP-003"
	RequirementRPPFirstTurnQueued                  RequirementCode = "WC-RPP-004"
	RequirementRPPHostFSTranscriptTurns            RequirementCode = "WC-RPP-005"
	RequirementRPPHostFSLeftoverReaped             RequirementCode = "WC-RPP-006"
	RequirementRPPHeldNudgeTypedOnce               RequirementCode = "WC-RPP-012"
	RequirementContinuationContinuity              RequirementCode = "WC-CONT-001"
	RequirementFreshSessionIsolation               RequirementCode = "WC-CONT-002"
	RequirementStartupOutcomeBound                 RequirementCode = "WC-BRINGUP-001"
	RequirementInteractionSignal                   RequirementCode = "WC-INT-000"
	RequirementInteractionPending                  RequirementCode = "WC-INT-001"
	RequirementInteractionRespond                  RequirementCode = "WC-INT-002"
	RequirementInteractionReject                   RequirementCode = "WC-INT-003"
	RequirementInteractionInstanceLocalDedup       RequirementCode = "WC-INT-004"
	RequirementInteractionDurableHistory           RequirementCode = "WC-INT-005"
	RequirementInteractionLifecycleHistory         RequirementCode = "WC-INT-006"
	RequirementToolEventNormalization              RequirementCode = "WC-TOOL-001"
	RequirementToolEventOpenTail                   RequirementCode = "WC-TOOL-002"
	RequirementStructuredToolResult                RequirementCode = "WC-STRUCT-001"
	RequirementStructuredNoNativeLeak              RequirementCode = "WC-STRUCT-002"
	RequirementStructuredEditEvidence              RequirementCode = "WC-STRUCT-003"
	RequirementRealTransportProof                  RequirementCode = "WC-TRANSPORT-001"
	RequirementStartupCommandMaterialization       RequirementCode = "WC-START-001"
	RequirementStartupRuntimeConfigMaterialization RequirementCode = "WC-START-002"
	RequirementInputInitialMessageFirstStart       RequirementCode = "WC-INPUT-001"
	RequirementInputInitialMessageResume           RequirementCode = "WC-INPUT-002"
	RequirementInputOverrideDefaults               RequirementCode = "WC-INPUT-003"
	RequirementInputInProgressResumeRestart        RequirementCode = "WC-INPUT-004"
	RequirementInputPreClaimResumeRestart          RequirementCode = "WC-INPUT-005"
	RequirementInputHookPrimedResumeRoleOmitted    RequirementCode = "WC-INPUT-006"
	RequirementProgramStatusSurfaces               RequirementCode = "WC-PSTAT-001"
	RequirementProgramStatusPhase                  RequirementCode = "WC-PSTAT-002"
	RequirementProgramStatusPendingKindOnly        RequirementCode = "WC-PSTAT-003"
	RequirementProgramStatusQueueBehindBlocked     RequirementCode = "WC-PSTAT-004"
	RequirementProgramStatusImmediateRefused       RequirementCode = "WC-PSTAT-005"
	RequirementProgramStatusReadiness              RequirementCode = "WC-PSTAT-006"
	RequirementProgramStatusShadowIdentical        RequirementCode = "WC-PSTAT-007"
	RequirementProgramStatusTranscriptTurn         RequirementCode = "WC-PSTAT-008"
	RequirementProgramStatusHoldMidTurn            RequirementCode = "WC-PSTAT-009"
	RequirementInferenceFreshSpawn                 RequirementCode = "WI-START-001"
	RequirementInferenceTemplateStartup            RequirementCode = "WI-START-002"
	RequirementInferenceFreshTask                  RequirementCode = "WI-TASK-001"
	RequirementInferenceWorkspaceTask              RequirementCode = "WI-TOOL-001"
	RequirementInferenceMultiTurnWorkflow          RequirementCode = "WI-MTURN-001"
	RequirementInferenceTranscript                 RequirementCode = "WI-TX-001"
	RequirementInferenceContinuation               RequirementCode = "WI-CONT-001"
	RequirementInferenceFreshReset                 RequirementCode = "WI-RESET-001"
	RequirementInferenceInterruptRecoverContinue   RequirementCode = "WI-INT-001"
)

// revive:enable:exported

// Requirement describes one worker conformance rule.
type Requirement struct {
	Code        RequirementCode
	Group       string
	Description string
}

// Phase1Catalog returns the first worker-core transcript/continuation catalog.
func Phase1Catalog() []Requirement {
	return []Requirement{
		{
			Code:        RequirementTranscriptDiscovery,
			Group:       "transcript",
			Description: "The profile resolves its provider-native transcript fixture path.",
		},
		{
			Code:        RequirementTranscriptNormalization,
			Group:       "transcript",
			Description: "The profile transcript normalizes into the canonical message shape.",
		},
		{
			Code:        RequirementTranscriptUsage,
			Group:       "transcript",
			Description: "The profile transcript yields the expected per-invocation token usage for families with invocation-telemetry support; families without an extractor are explicitly out of scope.",
		},
		{
			Code:        RequirementInvocationUsageCost,
			Group:       "transcript",
			Description: "Extracted per-invocation usage is priceable: it carries the model pricing key, default pricing applies only where the family has shipped default rates, and an operator-configured rate yields a positive cost estimate.",
		},
		{
			Code:        RequirementContinuationContinuity,
			Group:       "continuation",
			Description: "The continued transcript preserves prior normalized history and logical conversation identity.",
		},
		{
			Code:        RequirementFreshSessionIsolation,
			Group:       "continuation",
			Description: "A fresh session fixture does not alias the prior logical conversation.",
		},
	}
}

// TelemetryHandleCatalog returns worker-handle invocation-telemetry
// requirements. Unlike the transcript catalog, these are handle-behavior
// rules (which handle records gc.agent.tokens.* on a prompt op), so they are
// enforced by worker-package handle tests rather than the fixture-driven
// profile runner; the catalog registers them as the conformance contract of
// record.
func TelemetryHandleCatalog() []Requirement {
	return []Requirement{
		{
			Code:        RequirementInvocationUsageRecording,
			Group:       "telemetry",
			Description: "A prompt operation on a transcript-backed SessionHandle records gc.agent.tokens.*; a runtime-only RuntimeHandle is permanently excluded (ga-tkvb31).",
		},
	}
}

// DeliveryHandleCatalog returns worker-handle delivery requirements. Like
// the telemetry handle catalog, these are handle-behavior rules enforced by
// driving the exported worker API, not by the fixture-driven profile runner.
func DeliveryHandleCatalog() []Requirement {
	return []Requirement{
		{
			Code:        RequirementDeliveryQueuesBehindPending,
			Group:       "delivery",
			Description: "A default-delivery nudge (NudgeDeliveryDefault), sent to a session waiting on a pending interaction, is queued for delivery after the interaction is answered: nothing is typed and nothing is dropped. An immediate nudge is refused with the pending-interaction error. A wait-idle nudge is not queued by the handle: it comes back undelivered, or refused with the pending-interaction error, for its caller to queue.",
		},
		{
			Code:        RequirementAcceptedMessageQueuesBehindPending,
			Group:       "delivery",
			Description: "A message its caller already accepted (MessageRequest.QueueBehindPending), sent to a session waiting on a pending interaction, is queued as a user turn for after the interaction is answered. A plain message is refused with the pending-interaction error.",
		},
	}
}

// ProgramStatusCatalog returns the OSC 7501 program-status requirements: a
// profile's own status reports, read through the runtime program-status
// seam, and the worker decisions they may change. Only profiles that
// declare program status are held to them (see ProgramStatusGate); the
// phase-2 catalog cannot express a capability some profiles lack, so these
// rows live here.
func ProgramStatusCatalog() []Requirement {
	return []Requirement{
		{
			Code:        RequirementProgramStatusSurfaces,
			Group:       "program_status",
			Description: "A declared profile's own status reports surface through the runtime program-status seam: first report, turn start, turn end.",
		},
		{
			Code:        RequirementProgramStatusPhase,
			Group:       "program_status",
			Description: "Worker phase follows a valid record under on: working is Busy, blocked is Blocked, idle, done and error are Ready. Under shadow, phase is unchanged.",
		},
		{
			Code:        RequirementProgramStatusPendingKindOnly,
			Group:       "program_status",
			Description: "A program-reported dialog yields a kind-only pending interaction that cannot be answered by key.",
		},
		{
			Code:        RequirementProgramStatusQueueBehindBlocked,
			Group:       "program_status",
			Description: "Under a live blocked record, wait-idle and queue delivery queue the message and spend no attempt.",
		},
		{
			Code:        RequirementProgramStatusImmediateRefused,
			Group:       "program_status",
			Description: "Under a live blocked record, explicit immediate delivery is refused with the pending-interaction error.",
		},
		{
			Code:        RequirementProgramStatusReadiness,
			Group:       "program_status",
			Description: "A prefixless declared profile is ready at its first valid report plus settle. A prefixed profile's readiness ignores reports.",
		},
		{
			Code:        RequirementProgramStatusShadowIdentical,
			Group:       "program_status",
			Description: "With the switch at shadow, every worker decision is identical to off.",
		},
		{
			Code:        RequirementProgramStatusTranscriptTurn,
			Group:       "program_status",
			Description: "A record never ends a transcript turn whose start is newer than the record's edge.",
		},
		{
			Code:        RequirementProgramStatusHoldMidTurn,
			Group:       "program_status",
			Description: "A profile declaring the mid-turn hold takes every wait-idle, default and immediate nudge exactly as the switch off does, whatever its record says, under shadow and on alike; under on, a fresh read of its record reports a live working record as a typing hold (the one a starved queue's bypass and the conversation lane's quiescence boundary are vetoed on), and a blocked or boundary record as none.",
		},
	}
}

// NudgeHandleCatalog returns worker-handle nudge-delivery requirements. Like
// TelemetryHandleCatalog, these are handle-behavior rules enforced through
// the exported worker API rather than the fixture-driven profile runner.
func NudgeHandleCatalog() []Requirement {
	return []Requirement{
		{
			Code:        RequirementWaitIdleOutOfReachQueuesAtOnce,
			Group:       "nudge",
			Description: "A wait-idle nudge to a non-ACP session whose non-blocking idle pre-read (runtime.IdleBoundaryNow) reads busy, reads a pending choice (runtime.ErrIdlePendingChoice), or reads indeterminate while the runtime reports a pending interaction, is reported undelivered at once, without entering the idle wait and without typing, on a SessionHandle and a RuntimeHandle alike; a pre-read at the boundary, or indeterminate with nothing pending, waits for idle and delivers.",
		},
	}
}

// RPPHandleCatalog returns the worker-handle requirements of a pack runtime
// (RPP), driven through the real exec provider over the conformance golden
// reference rather than runtime.Fake. Like NudgeHandleCatalog, these are
// handle-behavior rules enforced through the exported worker API.
func RPPHandleCatalog() []Requirement {
	return []Requirement{
		{
			Code:        RequirementRPPVanishedNudgeNotDelivered,
			Group:       "rpp",
			Description: "A nudge to a pack-runtime session that vanished after the handle's liveness read is never reported delivered: it fails with runtime.ErrSessionNotFound, the refusal the nudge queue releases without spending an attempt.",
		},
		{
			Code:        RequirementRPPTypedOutcomeReachesHandle,
			Group:       "rpp",
			Description: "Each non-success input outcome a pack declaring input-outcome answers a nudge with reaches the handle as its runtime sentinel and is never reported delivered: busy as runtime.ErrSessionBusy and unavailable as runtime.ErrRuntimeUnavailable (deferred without an attempt), pending_interaction as runtime.ErrNudgeRefusedPendingInteraction under session.ErrPendingInteraction (an immediate nudge refused), not_sent as runtime.ErrNudgeNotSent and rejected as runtime.ErrNudgeRejected (charged), gone as runtime.ErrSessionNotFound.",
		},
		{
			Code:        RequirementRPPUnobservedIsDelivered,
			Group:       "rpp",
			Description: "A nudge a pack declaring input-outcome answers delivered_unobserved reaches the handle as runtime.ErrNudgeDeliveredUnobserved, which runtime.NudgeDelivered counts as delivered (never retried); one it answers unconfirmed reaches it as runtime.ErrNudgeDeliveryUnconfirmed, possibly delivered and not counted as delivered.",
		},
		{
			Code:        RequirementRPPFirstTurnQueued,
			Group:       "rpp",
			Description: "On the un-welded launch path (a pack declaring proc.provision and proc.launch), Start never types the first turn: the start succeeds and the turn waits in the session's queue once as the user's submit (nudgequeue.SourceSubmit), not due before ready_delay_ms past the start for a pack without an idle boundary, and bound to the launch runtime.ReadLaunchID reads (nudgequeue.StartupTurnReference), so a claim whose LiveLaunch reads the runtime takes it alone. Sent as the queue sends it, under the delivery key of the batch the claim pinned it to and fenced by runtime.ReadInputFence, it is typed once; a pack refusing it (busy, pending_interaction, rejected or not_sent) types nothing and answers the typed refusal, so the queue retries it.",
		},
		{
			Code:        RequirementRPPHostFSTranscriptTurns,
			Group:       "rpp",
			Description: "A session on a pack runtime whose handshake shares the controller's host filesystem (locality local with fs.host) reads its turns from its transcript (TurnSourceTranscript) and keeps the TurnHandle contract; the same pack without fs.host has no turn source.",
		},
		{
			Code:        RequirementRPPHostFSLeftoverReaped,
			Group:       "rpp",
			Description: "A session on a v2-ready pack runtime whose handshake shares the controller's host (locality local with fs.host) that is started again after a stop first reaps the process its stopped incarnation left behind (a child that outlived the agent, carrying the session's GC_SESSION_ID and city), as a tmux or subprocess session does; the same pack without fs.host claims no process-table scanner.",
		},
		{
			Code:        RequirementRPPHeldNudgeTypedOnce,
			Group:       "rpp",
			Description: "A nudge redelivered through the handle while the pack still holds the first, unresolved, answers unconfirmed both times and is typed once: the pack dedupes the redelivery (input-outcome, the golden reference's hold_send).",
		},
	}
}

// StructuredCatalog returns the structured-transcript conformance requirements.
// These prove that a profile's provider-native tool calls normalize into the
// provider-neutral typed structured carriers (StructuredToolInput /
// StructuredToolResult) without leaking provider-native shapes and without
// fabricating edit evidence the provider did not report.
func StructuredCatalog() []Requirement {
	return []Requirement{
		{
			Code:        RequirementStructuredToolResult,
			Group:       "structured",
			Description: "Provider-native tool results normalize into typed StructuredToolResult carriers in worker history.",
		},
		{
			Code:        RequirementStructuredNoNativeLeak,
			Group:       "structured",
			Description: "The typed structured carriers expose no provider-native keys; provider-native shape stays in the preserved raw frame, not the neutral structured data.",
		},
		{
			Code:        RequirementStructuredEditEvidence,
			Group:       "structured",
			Description: "An edit result carries a patch only when the provider result supplied patch evidence; it is never fabricated from tool input.",
		},
	}
}

// Phase2Catalog returns the startup materialization, input delivery,
// interaction, and tool-substrate additions for the next deterministic
// worker-core slice. The authoritative data lives in embedded JSON/YAML
// catalog files so the requirement list stays stable and data-first.
func Phase2Catalog() []Requirement {
	return phase2CatalogRequirements()
}

// Phase3Catalog returns the initial live worker-inference smoke catalog.
func Phase3Catalog() []Requirement {
	return InferenceCatalog()
}

// InferenceCatalog returns the initial live worker-inference smoke catalog.
func InferenceCatalog() []Requirement {
	return []Requirement{
		{
			Code:        RequirementInferenceFreshSpawn,
			Group:       "live_startup",
			Description: "A fresh city sling spawns a live worker session for the canonical profile.",
		},
		{
			Code:        RequirementInferenceTemplateStartup,
			Group:       "live_startup",
			Description: "A manual template session starts with the provider-native interactive runtime still alive after startup prompt delivery.",
		},
		{
			Code:        RequirementInferenceFreshTask,
			Group:       "live_task",
			Description: "The live worker completes a simple file-writing task with machine-checkable output.",
		},
		{
			Code:        RequirementInferenceWorkspaceTask,
			Group:       "live_tool_task",
			Description: "The live worker reads workspace state and completes a machine-checkable file-writing task that cannot be solved from the prompt alone.",
		},
		{
			Code:        RequirementInferenceMultiTurnWorkflow,
			Group:       "live_multi_turn",
			Description: "The live worker completes a multi-turn workflow in one conversation, using prior turn context to produce machine-checkable output.",
		},
		{
			Code:        RequirementInferenceTranscript,
			Group:       "live_transcript",
			Description: "The live worker transcript is discoverable and normalizable after the completed task.",
		},
		{
			Code:        RequirementInferenceContinuation,
			Group:       "live_continuation",
			Description: "A restarted live worker continues the same logical conversation and recalls prior turn context.",
		},
		{
			Code:        RequirementInferenceFreshReset,
			Group:       "live_fresh_reset",
			Description: "A fresh-reset live worker preserves the session bead but starts a new logical conversation that does not recall prior turn context.",
		},
		{
			Code:        RequirementInferenceInterruptRecoverContinue,
			Group:       "live_interrupt_recover",
			Description: "The live worker can interrupt an in-flight turn, recover with a replacement task, and continue the same conversation afterward.",
		},
	}
}
