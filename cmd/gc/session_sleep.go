package main

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

type resolvedSessionSleepPolicy struct {
	Class            config.SessionSleepClass
	Requested        string
	Effective        string
	Source           string
	Capability       runtime.SessionSleepCapability
	AdjustmentReason string
	Fingerprint      string
	Duration         time.Duration
}

// idleSleepProbeTimeout is the default WaitForIdle timeout of one idle proof,
// and the floor of idleSleepProbeTimeoutFor.
const idleSleepProbeTimeout = time.Second

// idleSleepProbeTimeoutFor returns the WaitForIdle timeout for one idle proof
// of name on sp. It reads the routed leaf's runtime.IdleProbeBudgetProvider
// budget, because a runtime whose pane observations are remote round trips
// cannot fit two of them into the 1s default, and a probe that times out fails
// closed on every tick, so the session never drains. The budget is clamped to
// [idleSleepProbeTimeout, fenceProbeTimeout]: the cap is the bound every other
// effect-fence probe already has, so no single idle wait exceeds the existing
// per-probe fence bound. It is not a per-pass bound: a v2 pass that needs the
// idle proof runs it after its other legs, so such a pass can take up to
// fenceProbeTimeout - idleSleepProbeTimeout longer than before. A leaf without
// a budget gets idleSleepProbeTimeout.
func idleSleepProbeTimeoutFor(sp runtime.Provider, name string) time.Duration {
	if sp == nil {
		return idleSleepProbeTimeout
	}
	leaf, _, _ := runtime.ResolveBackend(sp, name)
	bp, ok := leaf.(runtime.IdleProbeBudgetProvider)
	if !ok {
		return idleSleepProbeTimeout
	}
	return min(max(bp.IdleProbeBudget(), idleSleepProbeTimeout), fenceProbeTimeout)
}

// idleProofHeldByBackgroundWork reports whether the routed leaf of sp says
// name's agent has work running outside its turn (a background shell a Claude
// Code turn started, a Codex background terminal), read through
// runtime.BackgroundWorkObserver. Such an agent passes WaitForIdle: its pane
// shows the ready prompt and no spinner. Both idle-proof call sites ask this
// after a successful wait, and a held proof is not idle, so the idle sleep
// does not stop a session whose work is still running; the next tick probes
// again. A leaf without the observer, a provider it cannot read, or a read
// error holds nothing: the proof stands as it did before.
func idleProofHeldByBackgroundWork(sp runtime.Provider, name string) bool {
	if sp == nil {
		return false
	}
	leaf, _, _ := runtime.ResolveBackend(sp, name)
	observer, ok := leaf.(runtime.BackgroundWorkObserver)
	if !ok {
		return false
	}
	has, err := observer.HasBackgroundWork(name)
	return err == nil && has
}

func (p resolvedSessionSleepPolicy) enabled() bool {
	return p.Effective != "" && p.Effective != config.SessionSleepOff
}

// resolveSessionSleepPolicyInfo reads the session template and session name off
// Info (normalizedSessionTemplateInfo, Info.SessionNameMetadata — the RAW
// session_name, matching the raw form's session.Metadata["session_name"] read)
// and keeps the runtime capability probe (resolveSleepCapability) exactly as-is
// (§7 live edge). Everything else — the config policy resolution, the
// capability-downgrade switch, and the fingerprint — is computed from
// cfg/agent/sp and is byte-identical to the bead form.
func resolveSessionSleepPolicyInfo(info sessionpkg.Info, cfg *config.City, sp runtime.Provider) resolvedSessionSleepPolicy {
	agent := findAgentByTemplate(cfg, normalizedSessionTemplateInfo(info, cfg))
	resolved := config.ResolveSessionSleepPolicy(cfg, agent)
	policy := resolvedSessionSleepPolicy{
		Class:      resolved.Class,
		Requested:  resolved.Value,
		Effective:  resolved.Value,
		Source:     resolved.Source,
		Capability: resolveSleepCapability(sp, info.SessionNameMetadata),
	}
	switch {
	case policy.Capability == runtime.SessionSleepCapabilityDisabled:
		policy.Effective = config.SessionSleepOff
		if resolved.Value != config.SessionSleepOff {
			policy.AdjustmentReason = "capability_disabled"
		}
	case policy.Class != config.SessionSleepNonInteractive && policy.Capability != runtime.SessionSleepCapabilityFull:
		policy.Effective = config.SessionSleepOff
		if resolved.Value != config.SessionSleepOff {
			policy.AdjustmentReason = "interactive_capability_insufficient"
		}
	}
	if duration, off, err := config.ParseSleepAfterIdle(policy.Effective); err == nil && !off {
		policy.Duration = duration
	}
	policy.Fingerprint = sessionSleepFingerprint(agent, policy)
	return policy
}

func resolveSleepCapability(sp runtime.Provider, name string) runtime.SessionSleepCapability {
	if sp == nil || name == "" {
		return runtime.SessionSleepCapabilityDisabled
	}
	if scp, ok := sp.(runtime.SleepCapabilityProvider); ok {
		if capability := scp.SleepCapability(name); capability != "" {
			return capability
		}
	}
	return runtime.SleepCapabilityFromCapabilities(sp.Capabilities())
}

// sessionActivityReportable reads the capabilities of the backend that serves
// name, not a composite's intersection: under auto the route table is also
// what GetLastActivity dispatches on, so the answer describes the backend the
// activity read reaches even before the table is seeded.
func sessionActivityReportable(sp runtime.Provider, name string) bool {
	if sp == nil || name == "" {
		return false
	}
	sleepCapability := resolveSleepCapability(sp, name)
	caps, _ := runtime.CapabilitiesFor(sp, name)
	return sleepCapability != runtime.SessionSleepCapabilityDisabled &&
		(sleepCapability != runtime.SessionSleepCapabilityTimedOnly || caps.CanReportActivity)
}

func sessionSleepFingerprint(agent *config.Agent, policy resolvedSessionSleepPolicy) string {
	if agent == nil {
		return ""
	}
	return strings.Join([]string{
		"value=" + policy.Effective,
		"class=" + string(policy.Class),
		"source=" + policy.Source,
		"wake=" + agent.EffectiveWakeMode(),
		"cap=" + string(policy.Capability),
		"deps=" + strings.Join(agent.DependsOn, ","),
		"template=" + agent.QualifiedName(),
	}, "|")
}

// pendingInteractionAnswer is the three-outcome answer of a pending-interaction
// probe.
type pendingInteractionAnswer int

const (
	// pendingInteractionNo: nothing is pending, or the runtime has no
	// interactions (no InteractionProvider, ErrInteractionUnsupported), or the
	// session is gone (a stopped runtime has no prompt).
	pendingInteractionNo pendingInteractionAnswer = iota
	// pendingInteractionYes: the runtime reports a pending interaction.
	pendingInteractionYes
	// pendingInteractionUnknown: the probe failed and could not tell.
	pendingInteractionUnknown
)

// classifyPendingInteraction folds a pending probe result into its answer. It
// classifies with errors.Is, never IsSessionGone: that message matching reads
// text such as "not found" in a failed probe as gone.
func classifyPendingInteraction(pending bool, err error) pendingInteractionAnswer {
	switch {
	case err == nil && pending:
		return pendingInteractionYes
	case err == nil,
		errors.Is(err, runtime.ErrInteractionUnsupported),
		errors.Is(err, runtime.ErrSessionNotFound):
		return pendingInteractionNo
	default:
		return pendingInteractionUnknown
	}
}

// pendingInteractionUnknownError is the error of a pending probe that could not
// answer. Its message omits the cause's text, which may match
// runtime.IsSessionGone (tmux's "no tmux server running") and so read
// "unknown" as "gone". runtime.ErrRuntimeUnavailable and the cause stay
// reachable through errors.Is.
type pendingInteractionUnknownError struct {
	name  string
	cause error
}

func (e *pendingInteractionUnknownError) Error() string {
	return fmt.Sprintf("observe pending interaction for %q: probe could not answer (pending_unknown)", e.name)
}

func (e *pendingInteractionUnknownError) Unwrap() []error {
	return []error{runtime.ErrRuntimeUnavailable, e.cause}
}

// pendingInteractionProbe asks the runtime whether name is blocked on a pending
// interaction. On pendingInteractionUnknown the error is a
// *pendingInteractionUnknownError, which wraps runtime.ErrRuntimeUnavailable.
func pendingInteractionProbe(sp runtime.Provider, name string) (pendingInteractionAnswer, error) {
	if sp == nil || name == "" {
		return pendingInteractionNo, nil
	}
	if cached, ok := sp.(*attachmentCachingProvider); ok && cached.Provider != nil {
		sp = cached.Provider
	}
	pending, err := workerSessionTargetPendingWithConfig("", nil, sp, nil, name)
	answer := classifyPendingInteraction(pending != nil, err)
	if answer != pendingInteractionUnknown {
		return answer, nil
	}
	return answer, &pendingInteractionUnknownError{name: name, cause: err}
}

// pendingInteractionReady is the fail-closed pending read for gates that defer
// a kill, drain or sleep: an unknown answer counts as pending.
func pendingInteractionReady(sp runtime.Provider, name string) bool {
	answer, _ := pendingInteractionProbe(sp, name)
	return answer != pendingInteractionNo
}

// pendingInteractionKeepsAwakeInfo reports whether a pending interaction, or a
// probe that could not answer, holds the session awake. See
// pendingInteractionHoldInfo.
func pendingInteractionKeepsAwakeInfo(info sessionpkg.Info, sp runtime.Provider, name string, clk clock.Clock) bool {
	return pendingInteractionHoldInfo(info, sp, name, clk) != pendingInteractionNo
}

// pendingInteractionHoldInfo keeps the runtime probe (pendingInteractionProbe)
// raw (§7 live edge), reads wait_hold off Info.WaitHold (trimmed), and feeds the
// lifecycle projection from LifecycleInputFromInfo — the projection consults
// only the held/quarantine timers here. It is the reconciler's
// pending-interaction deferral read (config drift drain, max-age kill, idle
// kill); no raw-bead form remains. It answers pendingInteractionNo when nothing
// holds the session, else the probe's answer, so a deferral can say
// pending_unknown instead of passing a failed probe off as a real prompt.
func pendingInteractionHoldInfo(info sessionpkg.Info, sp runtime.Provider, name string, clk clock.Clock) pendingInteractionAnswer {
	answer, _ := pendingInteractionProbe(sp, name)
	if answer == pendingInteractionNo {
		return pendingInteractionNo
	}
	if strings.TrimSpace(info.WaitHold) != "" {
		return pendingInteractionNo
	}
	var now time.Time
	if clk != nil {
		now = clk.Now()
	}
	lcInput := sessionpkg.LifecycleInputFromInfo(info)
	lcInput.Runtime = sessionpkg.RuntimeFacts{
		Observed: true,
		Alive:    true,
		Pending:  true,
	}
	lcInput.Now = now
	view := sessionpkg.ProjectLifecycle(lcInput)
	if view.HasBlocker(sessionpkg.BlockerHeld) || view.HasBlocker(sessionpkg.BlockerQuarantined) {
		return pendingInteractionNo
	}
	return answer
}

// reconcileDetachedAtInfo tracks when a session last became detached for
// idle-sleep accounting. It reads detached_at off Info.DetachedAt and the
// session name off
// Info.SessionNameMetadata, keeps the runtime attach probe
// (workerSessionTargetAttachedWithConfig) and the detached_at write
// (sessFront.SetMarker keyed by Info.ID) exactly as the raw form does (§7 live
// edge), and returns the {"detached_at": <value>} batch for the reconciler to
// fold onto infoByID (nil on no-op). No raw-bead mirror.
func reconcileDetachedAtInfo(
	info sessionpkg.Info,
	store beads.Store,
	policy resolvedSessionSleepPolicy,
	alive bool,
	sp runtime.Provider,
	clk clock.Clock,
) (map[string]string, error) {
	if store == nil {
		return nil, nil
	}
	if policy.Class == config.SessionSleepNonInteractive || !policy.enabled() || sp == nil || !alive || policy.Capability != runtime.SessionSleepCapabilityFull {
		if info.DetachedAt != "" {
			if err := sessionFrontDoor(store).SetMarker(info.ID, "detached_at", ""); err != nil {
				log.Printf("session sleep: clearing detached_at for %s: %v", info.ID, err)
			} else {
				return map[string]string{"detached_at": ""}, nil
			}
		}
		return nil, nil
	}
	name := info.SessionNameMetadata
	if name == "" {
		return nil, nil
	}
	attached, err := workerSessionTargetAttachedWithConfig("", store, sp, nil, info.ID)
	if errors.Is(err, runtime.ErrRuntimeUnavailable) {
		return nil, err
	}
	attached = attached && err == nil
	if attached {
		if info.DetachedAt != "" {
			if err := sessionFrontDoor(store).SetMarker(info.ID, "detached_at", ""); err != nil {
				log.Printf("session sleep: clearing detached_at for %s: %v", info.ID, err)
			} else {
				return map[string]string{"detached_at": ""}, nil
			}
		}
		return nil, nil
	}
	if info.DetachedAt == "" {
		ts := clk.Now().UTC().Format(time.RFC3339)
		if err := sessionFrontDoor(store).SetMarker(info.ID, "detached_at", ts); err != nil {
			log.Printf("session sleep: setting detached_at for %s: %v", info.ID, err)
		} else {
			return map[string]string{"detached_at": ts}, nil
		}
	}
	return nil, nil
}

// sessionIdleReferenceInfo reads detached_at off Info.DetachedAt (raw RFC3339)
// and the session name off Info.SessionNameMetadata (raw), and keeps the runtime
// last-activity probe (workerSessionTargetLastActivityWithConfig) as-is (§7 live edge).
func sessionIdleReferenceInfoWithError(info sessionpkg.Info, sp runtime.Provider) (time.Time, error) {
	var detachedAt time.Time
	if raw := info.DetachedAt; raw != "" {
		detachedAt, _ = time.Parse(time.RFC3339, raw)
	}
	lastActivity := time.Time{}
	if sp != nil {
		activity, err := workerSessionTargetLastActivityWithConfig("", nil, sp, nil, info.SessionNameMetadata)
		if errors.Is(err, runtime.ErrRuntimeUnavailable) {
			return time.Time{}, fmt.Errorf("observe last activity for %q: %w", info.SessionNameMetadata, err)
		}
		if err == nil {
			lastActivity = activity
		}
	}
	switch {
	case detachedAt.IsZero():
		return lastActivity, nil
	case lastActivity.IsZero():
		return detachedAt, nil
	case lastActivity.After(detachedAt):
		return lastActivity, nil
	default:
		return detachedAt, nil
	}
}

func sessionIdleReferenceInfo(info sessionpkg.Info, sp runtime.Provider) time.Time {
	idleReference, _ := sessionIdleReferenceInfoWithError(info, sp)
	return idleReference
}

// configWakeSuppressedInfo is the session.Info sibling of configWakeSuppressed.
// It reads sleep_reason and sleep_policy_fingerprint off Info (the raw mirrors
// Info.SleepReason / Info.SleepPolicyFingerprint) and routes the idle reference
// through sessionIdleReferenceInfo. The fingerprint compare is exact against the
// freshly-resolved policy.Fingerprint, identical to the bead form.
func configWakeSuppressedInfo(
	info sessionpkg.Info,
	policy resolvedSessionSleepPolicy,
	sp runtime.Provider,
	clk clock.Clock,
) bool {
	suppressed, _ := configWakeSuppressedInfoWithError(info, policy, sp, clk)
	return suppressed
}

func configWakeSuppressedInfoWithError(
	info sessionpkg.Info,
	policy resolvedSessionSleepPolicy,
	sp runtime.Provider,
	clk clock.Clock,
) (bool, error) {
	var now time.Time
	if clk != nil {
		now = clk.Now()
	}
	return configWakeSuppressedAt(info, policy, sp, now)
}

// configWakeSuppressedAt is configWakeSuppressedInfoWithError at now, which
// the decide passes so it reads no clock.
func configWakeSuppressedAt(
	info sessionpkg.Info,
	policy resolvedSessionSleepPolicy,
	sp runtime.Provider,
	now time.Time,
) (bool, error) {
	if !policy.enabled() {
		return false, nil
	}
	if info.SleepReason == string(sessionpkg.SleepReasonIdleTimeout) {
		return false, nil
	}
	if info.SleepReason == string(sessionpkg.SleepReasonIdle) &&
		info.SleepPolicyFingerprint != "" &&
		info.SleepPolicyFingerprint == policy.Fingerprint {
		return true, nil
	}
	if policy.Duration == 0 {
		return true, nil
	}
	idleReference, err := sessionIdleReferenceInfoWithError(info, sp)
	if err != nil {
		return false, err
	}
	if idleReference.IsZero() {
		return false, nil
	}
	return !now.Before(idleReference.Add(policy.Duration)), nil
}

// sessionKeepWarmEligibleInfo routes the idle-reference read through
// sessionIdleReferenceInfo and the suppression check through
// configWakeSuppressedInfo.
func sessionKeepWarmEligibleInfo(
	info sessionpkg.Info,
	policy resolvedSessionSleepPolicy,
	sp runtime.Provider,
	clk clock.Clock,
) bool {
	if !policy.enabled() || policy.Class == config.SessionSleepNonInteractive {
		return false
	}
	if policy.Duration == 0 {
		return false
	}
	if sessionIdleReferenceInfo(info, sp).IsZero() {
		return false
	}
	return !configWakeSuppressedInfo(info, policy, sp, clk)
}

// persistSleepPolicyMetadataInfo reads the fingerprint-preservation state off
// Info (MetadataState == "asleep", SleepReason == "idle", SleepIntent ==
// "idle-stop-pending", SleepPolicyFingerprint) and diffs the seven policy keys
// against their raw Info mirrors, then folds any change through ApplyPatchInfo,
// returning the refreshed snapshot Info. The no-op-on-error swallow contract:
// ApplyPatchInfo returns the INPUT Info unchanged on a persist error (and on an
// empty diff), so a rejected write never advances the snapshot.
func persistSleepPolicyMetadataInfo(
	info sessionpkg.Info,
	sessFront *sessionpkg.Store,
	policy resolvedSessionSleepPolicy,
	configSuppressed bool,
) sessionpkg.Info {
	if sessFront == nil {
		return info
	}
	fingerprint := policy.Fingerprint
	if ((info.MetadataState == "asleep" &&
		info.SleepReason == string(sessionpkg.SleepReasonIdle)) ||
		info.SleepIntent == "idle-stop-pending") &&
		info.SleepPolicyFingerprint != "" {
		// Preserve the fingerprint that initiated an in-flight idle drain (same
		// reasoning as the raw form: config changes while running are handled by
		// wake evaluation before the drain completes).
		fingerprint = info.SleepPolicyFingerprint
	}
	batch := map[string]string{
		"requested_sleep_after_idle":     policy.Requested,
		"effective_sleep_after_idle":     policy.Effective,
		"sleep_policy_source":            policy.Source,
		"sleep_capability":               string(policy.Capability),
		"sleep_policy_adjustment_reason": policy.AdjustmentReason,
		"sleep_policy_fingerprint":       fingerprint,
		"config_wake_suppressed":         boolMetadata(configSuppressed),
	}
	current := map[string]string{
		"requested_sleep_after_idle":     info.RequestedSleepAfterIdle,
		"effective_sleep_after_idle":     info.EffectiveSleepAfterIdle,
		"sleep_policy_source":            info.SleepPolicySource,
		"sleep_capability":               info.SleepCapability,
		"sleep_policy_adjustment_reason": info.SleepPolicyAdjustmentReason,
		"sleep_policy_fingerprint":       info.SleepPolicyFingerprint,
		"config_wake_suppressed":         info.ConfigWakeSuppressedMetadata,
	}
	changed := make(sessionpkg.MetadataPatch)
	for key, value := range batch {
		if current[key] != value {
			changed[key] = value
		}
	}
	if len(changed) == 0 {
		return info
	}
	next, _ := sessFront.ApplyPatchInfo(info, changed)
	return next
}

// markIdleSleepPendingInfo reads sleep_intent off Info.SleepIntent and the handle off Info.ID, writes
// the intent marker via sessFront.SetMarker, and returns the patch for the
// reconciler to fold onto infoByID (nil on no-op). No raw-bead mirror: the awake
// scan's drain arm never appends to startCandidates, so the freshly-marked bead
// is not re-read this tick.
func markIdleSleepPendingInfo(info sessionpkg.Info, sessFront *sessionpkg.Store) sessionpkg.MetadataPatch {
	if sessFront == nil || info.SleepIntent == "idle-stop-pending" {
		return nil
	}
	// The disposition's IdleStopBegin cell, on a fresh read: never over an
	// operator's hold or a wait's intent (D8B-3: idle-stop-pending is no hold).
	w, err := sessFront.ApplyDispositionFresh(info.ID, sessionpkg.ActorController, sessionpkg.DispEvent{Kind: sessionpkg.EvIdleStopBegin}, nil, time.Time{})
	if err != nil || w.Result != sessionpkg.CommitLanded {
		return nil
	}
	return w.Wrote
}

// recoverPendingIdleSleepInfo reads the idle-stop-pending intent and the
// preserved fingerprint off Info (SleepIntent, SleepPolicyFingerprint), the
// handle off Info.ID, and persists SleepPatch(now, "idle") via
// sessFront.ApplySleep (the disposition's Sleep cell, on a fresh read), so an
// operator's suspend that landed since the snapshot keeps its intent. It returns the patch it wrote, the caller's
// fold onto infoByID, or nil when it wrote nothing. No raw-bead mirror.
func recoverPendingIdleSleepInfo(
	info sessionpkg.Info,
	sessFront *sessionpkg.Store,
	running bool,
	clk clock.Clock,
) sessionpkg.MetadataPatch {
	if sessFront == nil || running || info.SleepIntent != "idle-stop-pending" {
		return nil
	}
	batch := sessionpkg.SleepPatch(clk.Now(), string(sessionpkg.SleepReasonIdle))
	if fingerprint := info.SleepPolicyFingerprint; fingerprint != "" {
		batch["sleep_policy_fingerprint"] = fingerprint
	}
	written, err := sessFront.ApplySleep(info.ID, batch)
	if err != nil {
		return nil
	}
	return written
}

func boolMetadata(v bool) string {
	if v {
		return "true"
	}
	return ""
}

// isManualSessionBead reports a user-owned session: a manual origin, the
// legacy manual_session marker, or an API-created agent row, whose lifecycle is
// its creator's even though its origin stays ephemeral.
func isManualSessionBead(bead beads.Bead) bool {
	return strings.TrimSpace(bead.Metadata["session_origin"]) == "manual" || bead.Metadata["manual_session"] == boolMetadata(true) || isAPICreatedSessionBead(bead)
}

// isManualSessionInfo is the session.Info mirror of isManualSessionBead. The
// manual_session clause compares the RAW metadata (Info.ManualSessionMetadata)
// without trimming, exactly as the bead form does.
func isManualSessionInfo(i sessionpkg.Info) bool {
	return strings.TrimSpace(i.SessionOrigin) == "manual" || i.ManualSessionMetadata == boolMetadata(true) || isAPICreatedSessionInfo(i)
}
