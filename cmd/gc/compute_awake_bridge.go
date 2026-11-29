package main

import (
	"errors"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// buildAwakeInputFromReconciler constructs AwakeInput from the reconciler's
// existing data. Runtime liveness is populated from the already-computed
// wakeTargets; attachment and pending interactions come from provider
// capability probes.
func buildAwakeInputFromReconciler(
	cfg *config.City,
	cityPath string,
	sessionInfos []session.Info,
	poolDesired map[string]int,
	namedSessionDemand map[string]bool,
	namedRoutedDemand map[string]bool,
	workSet map[string]bool,
	readyWaitSet map[string]bool,
	assignedWorkBeads []beads.Bead,
	readyAssignedFlags []bool,
	wakeTargets []wakeTarget,
	sp runtime.Provider,
	clk time.Time,
) AwakeInput {
	input, _ := buildAwakeInputFromReconcilerWithObservationErrors(
		cfg, cityPath, sessionInfos, poolDesired, namedSessionDemand, namedRoutedDemand,
		workSet, readyWaitSet, assignedWorkBeads, readyAssignedFlags, nil, wakeTargets, sp, clk,
	)
	return input
}

// buildAwakeInputFromReconcilerWithObservationErrors is the lifecycle form of
// buildAwakeInputFromReconciler. It returns attachment uncertainty per session
// so the reconciler can retain the target without mutating drain state.
func buildAwakeInputFromReconcilerWithObservationErrors(
	cfg *config.City,
	cityPath string,
	sessionInfos []session.Info,
	poolDesired map[string]int,
	namedSessionDemand map[string]bool,
	namedRoutedDemand map[string]bool,
	workSet map[string]bool,
	readyWaitSet map[string]bool,
	assignedWorkBeads []beads.Bead,
	readyAssignedFlags []bool,
	blockedAssignedFlags []bool,
	wakeTargets []wakeTarget,
	sp runtime.Provider,
	clk time.Time,
) (AwakeInput, map[string]error) {
	// Load runtime suspension state once against the in-scope city path so
	// suspension resolves against the controlled city rather than the
	// process cwd.
	suspState, _ := loadSuspensionState(fsys.OSFS{}, cityPath)
	input := newAwakeInputFromSnapshot(
		cfg,
		func(a *config.Agent) bool { return isAgentEffectivelySuspendedWith(cfg, cityPath, a, suspState) },
		sessionInfos, poolDesired, namedSessionDemand, namedRoutedDemand, workSet, readyWaitSet,
		assignedWorkBeads, readyAssignedFlags, blockedAssignedFlags, clk,
	)
	observationErrors := make(map[string]error)

	// Runtime liveness comes from wakeTargets. Attachment is probed only when
	// it can affect the awake decision; the common active desired-session path
	// is already awake and has no idle reference to suppress. Index the typed
	// snapshot by (unique) session ID for the per-target reads — keying by ID is
	// order-independent, so it does not disturb the SessionName last-write-wins
	// ordering the session scan above depends on. Every wakeTarget's bead is one
	// of the sessionInfos (both derive from the reconciler's `ordered` set), so a
	// miss yields a zero Info whose empty SessionNameMetadata skips the target —
	// the same skip the former empty-session_name read produced.
	infoBy := make(map[string]session.Info, len(sessionInfos))
	for _, in := range sessionInfos {
		infoBy[in.ID] = in
	}
	for _, target := range wakeTargets {
		info := infoBy[target.info.ID]
		name := strings.TrimSpace(info.SessionNameMetadata)
		if name == "" {
			continue
		}
		if target.alive {
			input.RunningSessions[name] = true
		}
		if shouldProbeAttachmentForAwakeInput(info, target.alive, cfg, sp, poolDesired) {
			attached, err := workerSessionTargetAttachedWithConfig("", nil, sp, nil, name)
			if errors.Is(err, runtime.ErrRuntimeUnavailable) {
				input.AttachedSessions[name] = true
				observationErrors[name] = err
			} else if err == nil && attached {
				input.AttachedSessions[name] = true
			}
		}
		// Only a live runtime can raise an interaction. Probing dead targets
		// would let an outage turn asleep sessions into wake candidates.
		if !target.alive {
			continue
		}
		switch answer, err := pendingInteractionProbe(sp, name); answer {
		case pendingInteractionYes:
			input.PendingSessions[name] = true
		case pendingInteractionUnknown:
			input.PendingSessions[name] = true
			observationErrors[name] = err
		}
	}

	return input, observationErrors
}

// newAwakeInputFromSnapshot builds every part of AwakeInput that comes from
// config, demand and the session rows: everything but the runtime maps, which
// the caller fills. agentSuspended reports an agent's effective suspension,
// its rig's included; it also judges a row's explicit wake, on the agent
// findSessionAgentByTemplate resolves for the row (ExplicitWakeStartable,
// sessionAgentCanStart). It does no I/O, so the v2 allocator builds its awake
// input with it inside its pure pass.
func newAwakeInputFromSnapshot(
	cfg *config.City,
	agentSuspended func(*config.Agent) bool,
	sessionInfos []session.Info,
	poolDesired map[string]int,
	namedSessionDemand map[string]bool,
	namedRoutedDemand map[string]bool,
	workSet map[string]bool,
	readyWaitSet map[string]bool,
	assignedWorkBeads []beads.Bead,
	readyAssignedFlags []bool,
	blockedAssignedFlags []bool,
	clk time.Time,
) AwakeInput {
	input := AwakeInput{
		ScaleCheckCounts:         poolDesired,
		NamedSessionDemand:       cloneBoolMap(namedSessionDemand),
		NamedSessionRoutedDemand: cloneBoolMap(namedRoutedDemand),
		WorkSet:                  workSet,
		ReadyWaitSet:             readyWaitSet,
		RunningSessions:          make(map[string]bool),
		AttachedSessions:         make(map[string]bool),
		PendingSessions:          make(map[string]bool),
		ChatIdleTimeout:          cfg.ChatSessions.IdleTimeoutDuration(),
		ManualGracePeriod:        cfg.ChatSessions.GracePeriodDuration(),
		Now:                      clk,
	}

	// Agents.
	for i := range cfg.Agents {
		a := &cfg.Agents[i]
		agent := AwakeAgent{
			QualifiedName:     a.QualifiedName(),
			Suspended:         agentSuspended(a),
			SleepAfterIdle:    parseSleepDuration(a.SleepAfterIdle),
			MinActiveSessions: a.EffectiveMinActiveSessions(),
		}
		if len(a.DependsOn) > 0 {
			agent.DependsOn = a.DependsOn
		}
		input.Agents = append(input.Agents, agent)
	}

	// Named sessions
	cityName := config.EffectiveCityName(cfg, "")
	for i := range cfg.NamedSessions {
		ns := &cfg.NamedSessions[i]
		identity := ns.QualifiedName()
		input.NamedSessions = append(input.NamedSessions, AwakeNamedSession{
			Identity:     identity,
			Template:     ns.TemplateQualifiedName(),
			Mode:         ns.Mode,
			RuntimeName:  config.NamedSessionRuntimeName(cityName, cfg.Workspace, identity),
			BareIdentity: config.NamedSessionBareIdentity(cfg, ns),
		})
	}

	// Work beads. Readiness is the store's verdict (readyAssignedFlags), not a
	// status-only guess: assignedWorkBeads mixes the open-routed orphan-release
	// pass (which admits any open assigned+routed bead with no deps check) into
	// the same slice as the genuinely-ready passes. Fabricating Ready from
	// status alone held a blocked open bead's session awake forever (it never
	// slept, so the resume-on-ShouldWake path never fired). readyAssignedFlags is
	// index-aligned with assignedWorkBeads and resolved from the store-scoped
	// readiness verdict, so a blocked open rig bead is not marked ready by a
	// same-ID ready bead in another store. A missing flag defaults to not-ready.
	for i := range assignedWorkBeads {
		wb := assignedWorkBeads[i]
		a := strings.TrimSpace(wb.Assignee)
		if a != "" && (wb.Status == "open" || wb.Status == "in_progress") {
			ready := i < len(readyAssignedFlags) && readyAssignedFlags[i]
			blocked := assignedWorkBeadBlocked(wb, i < len(blockedAssignedFlags) && blockedAssignedFlags[i])
			input.WorkBeads = append(input.WorkBeads, AwakeWorkBead{
				ID: wb.ID, Assignee: a, Status: wb.Status, Ready: ready, Blocked: blocked,
			})
		}
	}

	// Session infos. The reconciler passes its coherent typed snapshot — one
	// session.Info per session bead, in the reconciler's `ordered` slice order.
	// Slice order is load-bearing: ComputeAwakeSet resolves SessionName by
	// last-write-wins and first-match, and SessionName is non-unique (a retired
	// duplicate and its winner share it), so the iteration domain must stay
	// order-preserving. Each Info already carries the typed persisted facts, so no
	// raw session bead is cracked here.
	for i := range sessionInfos {
		info := sessionInfos[i]
		if info.Closed {
			continue
		}
		name := strings.TrimSpace(info.SessionNameMetadata)
		if name == "" {
			continue
		}
		lcInput := session.LifecycleInputFromInfo(info)
		lcInput.Now = clk
		lifecycle := session.ProjectLifecycle(lcInput)
		bead := AwakeSessionBead{
			ID:          info.ID,
			SessionName: name,
			// Canonicalize so adopted beads persisted under a legacy identity
			// (e.g. a removed binding) key the awake engine by the current
			// agent template. Unresolvable templates pass through unchanged.
			Template:               normalizeAgentTemplateIdentity(cfg, info.Template),
			State:                  string(lifecycle.CompatState),
			SleepReason:            info.SleepReason,
			ManualSession:          isManualSessionInfo(info),
			PendingCreate:          lifecycle.HasWakeCause(session.WakeCausePendingCreate),
			ExplicitWake:           lifecycle.HasWakeCause(session.WakeCauseExplicit),
			DependencyOnly:         info.DependencyOnly,
			NamedIdentity:          lifecycle.NamedIdentity,
			Alias:                  stableAssignmentAliasForConfigInfo(info, cfg),
			RequalifiedFrom:        requalifiedPriorIdentityInfo(info, cfg),
			RequalifiedRuntimeName: requalifiedSpecRuntimeNameInfo(info, cfg, cityName),
			ConfiguredNamedSession: isNamedSessionInfo(info),
			Pinned:                 lifecycle.HasWakeCause(session.WakeCausePinned),
			Drained:                lifecycle.BaseState == session.BaseStateDrained,
			WaitHold:               info.WaitHold == "true",
			RestartRequested:       strings.TrimSpace(info.RestartRequested) == "true",
			ContinuationResetPending: strings.TrimSpace(info.ContinuationResetPending) == "true" &&
				strings.TrimSpace(info.ResetCommittedAt) != "",
			CurrentlyProcessingBeadID: strings.TrimSpace(info.CurrentlyProcessingBeadID),
			PostCreateProtected:       poolSessionWithinPostCreateProtection(info, clk),
		}
		bead.ExplicitWakeStartable = bead.ExplicitWake &&
			sessionAgentCanStart(findSessionAgentByTemplate(cfg, bead.Template), agentSuspended)
		bead.HeldUntil = lifecycle.HeldUntil
		bead.QuarantinedUntil = lifecycle.QuarantinedUntil
		bead.CreatedAt = info.CreatedAt
		if t, err := time.Parse(time.RFC3339, info.DetachedAt); err == nil && !t.IsZero() {
			bead.IdleSince = t
		}
		input.SessionBeads = append(input.SessionBeads, bead)
	}

	// Preserve the reconciler's existing wake continuity for already-materialized
	// on-demand named sessions: when work_query matched the backing template and
	// the canonical bead still exists, carry an explicit named-session work-query
	// signal rather than waking ordinary siblings from the generic WorkSet path.
	for _, ns := range input.NamedSessions {
		if ns.Mode != "on_demand" || !input.WorkSet[ns.Template] {
			continue
		}
		if resolveNamedSessionBeadName(input.SessionBeads, ns) == "" {
			continue
		}
		if input.NamedSessionWorkQ == nil {
			input.NamedSessionWorkQ = make(map[string]bool)
		}
		input.NamedSessionWorkQ[ns.Identity] = true
	}

	return input
}

// assignedWorkBeadBlocked reports whether an assigned work bead is blocked on
// an unsatisfied gate — the shared verdict for the wake side and the park pass
// (#5713). It is meaningful only for in_progress work: open work's blocker
// state is already folded into the store's readiness verdict. Three sources,
// in rank order: the core pack's human-await marker
// (beadmeta.AwaitsHumanGate: a bead that is itself the gate waits on a
// person, whatever a stale projection says), the IsBlocked projection (bd's
// denormalized ready-work verdict, which folds in open blocking dependencies
// and gates — the same source #4726's hook-side fix trusts), and — when the
// projection is absent — blockedFlag, the caller's own park predicate over
// the bead's plain blocks deps, index-aligned with the work slice like
// readyAssignedFlags.
func assignedWorkBeadBlocked(b beads.Bead, blockedFlag bool) bool {
	if b.Status != "in_progress" {
		return false
	}
	return beadmeta.AwaitsHumanGate(b.Metadata) ||
		(b.IsBlocked != nil && *b.IsBlocked) ||
		(b.IsBlocked == nil && blockedFlag)
}

// sessionAgentCanStart reports whether agent, the agent
// findSessionAgentByTemplate resolves for a session, can start it: it is
// configured, and suspended, the caller's effective suspension with the
// rig's, does not hold it. A rig's session of a scope="rig" agent with no
// dir resolves to the agent's rig-stamped copy, which carries the rig, so
// the rig's suspension holds it as it holds a rig-bound agent. The awake
// set's explicit wake (ExplicitWakeStartable) and v2's honored wake
// (honorsExplicitWake) both judge a wake with it.
func sessionAgentCanStart(agent *config.Agent, suspended func(*config.Agent) bool) bool {
	return agent != nil && !suspended(agent)
}

func shouldProbeAttachmentForAwakeInput(info session.Info, alive bool, cfg *config.City, sp runtime.Provider, poolDesired map[string]int) bool {
	if !alive {
		return false
	}
	// MetadataState is the RAW state metadata (verbatim), matching the former
	// raw state field read off the session bead — NOT the normalized,
	// closed-blanked Info.State, which would flip the probe verdict for a closed
	// bead whose raw state is still "active".
	state := info.MetadataState
	if state != string(session.StateActive) && state != string(session.StateAwake) {
		return true
	}
	if info.DetachedAt != "" {
		return true
	}
	template := normalizedSessionTemplateInfo(info, cfg)
	if template == "" {
		template = info.Template
	}
	// A row carrying the reconciler's idle-stop-pending marker is probed
	// whatever its class: the marker outranks pool demand, and only an
	// attachment cancels the idle drain it records
	// (wakeDemandOverridesSleepSuppression).
	if template != "" && poolDesired[template] > 0 && !session.DispositionOfInfo(info).IdleStop {
		// Otherwise pool demand keeps a non-interactive session awake over
		// its idle latch, and a session whose effective sleep policy is off
		// has no idle window, so the attachment of either does not change
		// the decision. The effective policy is the one the suppression
		// reads: it is also off for an interactive template on a runtime
		// without full sleep capability (interactive_capability_insufficient).
		// An interactive session that can idle-sleep honors its idle window
		// against pool demand, and only an attachment holds it then: probe
		// it.
		policy := resolveSessionSleepPolicyInfo(info, cfg, sp)
		if policy.Class == config.SessionSleepNonInteractive || !policy.enabled() {
			return false
		}
	}
	return true
}

// awakeSetToWakeEvals converts ComputeAwakeSet output to wakeEvaluation map
// for compatibility with advanceSessionDrainsWithSessionsTraced.
func awakeSetToWakeEvals(decisions map[string]AwakeDecision, sessionBeads []AwakeSessionBead) map[string]wakeEvaluation {
	evals := make(map[string]wakeEvaluation, len(decisions))
	for _, bead := range sessionBeads {
		d, ok := decisions[bead.SessionName]
		if !ok {
			continue
		}
		var reasons []WakeReason
		if d.ShouldWake {
			switch d.Reason {
			case "pending-create":
				reasons = []WakeReason{WakeCreate}
			case "explicit-wake":
				reasons = []WakeReason{WakeConfig}
			case "attached":
				reasons = []WakeReason{WakeAttached}
			case "pending":
				reasons = []WakeReason{WakePending}
			case "pin":
				reasons = []WakeReason{WakePin}
			case "wait-ready":
				reasons = []WakeReason{WakeWait}
			case "assigned-work", "named-demand", "routed-demand", "work-query":
				reasons = []WakeReason{WakeWork}
			case "min-active":
				reasons = []WakeReason{WakeConfig}
			default:
				reasons = []WakeReason{WakeConfig}
			}
		}
		evals[bead.ID] = wakeEvaluation{
			Reasons:             reasons,
			Reason:              d.Reason,
			ConfigSuppressed:    d.Reason == "idle-sleep",
			HasAssignedWork:     d.HasAssignedWork,
			AssignedWorkBeadID:  d.AssignedWorkBeadID,
			AssignedWorkClaimed: d.AssignedWorkClaimed,
		}
	}
	return evals
}

func cloneBoolMap(source map[string]bool) map[string]bool {
	if source == nil {
		return nil
	}
	out := make(map[string]bool, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}

func parseSleepDuration(s string) time.Duration {
	if s == "" || s == "off" {
		return 0
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0
	}
	return d
}
