package main

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// This file holds the session.Info siblings of the raw pool selection/creation/
// reuse predicates in build_desired_state.go. W-pool types the pool create/reuse
// path so the two `InfoFromPersistedBead` projections at the raw pool-loop
// boundary disappear: selection returns session.Info and the normalize lane folds
// its store write onto Info instead of re-merging a raw bead. Each twin below is
// byte-identical to its raw form (which it replaces in the flip commit), reading
// projected Info fields where the raw form read bead metadata. The equivalence is
// pinned by the oracles in session_wpool_twins_test.go.

// sortSessionInfosByCreatedAtThenID is the Info sibling of
// sortSessionBeadsByCreatedAtThenID: it orders reuse candidates by CreatedAt then
// ID (stable), the deterministic general-reuse precedence.
func sortSessionInfosByCreatedAtThenID(candidates []session.Info) {
	sort.SliceStable(candidates, func(i, j int) bool {
		if !candidates[i].CreatedAt.Equal(candidates[j].CreatedAt) {
			return candidates[i].CreatedAt.Before(candidates[j].CreatedAt)
		}
		return candidates[i].ID < candidates[j].ID
	})
}

// poolRuntimeAliasIsDeferredInfo is the session.Info sibling of
// poolRuntimeAliasIsDeferred.
func poolRuntimeAliasIsDeferredInfo(info session.Info) bool {
	if strings.TrimSpace(info.Alias) != "" {
		return false
	}
	if strings.TrimSpace(info.PoolAliasConflict) != "" {
		return true
	}
	if strings.TrimSpace(info.PendingCreateClaimMetadata) == boolMetadata(true) {
		return true
	}
	state := strings.TrimSpace(info.MetadataState)
	return state == "creating" || state == string(session.StateStartPending)
}

// setPoolTemplateRuntimeIdentityInfo is the session.Info sibling of
// setPoolTemplateRuntimeIdentity.
func setPoolTemplateRuntimeIdentityInfo(tp *TemplateParams, desiredAlias string, info session.Info) {
	if tp == nil {
		return
	}
	if strings.TrimSpace(info.Alias) != strings.TrimSpace(desiredAlias) && poolRuntimeAliasIsDeferredInfo(info) {
		clearPoolTemplateRuntimeIdentity(tp)
		return
	}
	tp.Alias = desiredAlias
	setTemplateEnvIdentity(tp, desiredAlias)
}

// clearPoolTemplateRuntimeIdentity leaves a pool spawn with no public identity:
// no alias, an explicitly BLANK GC_ALIAS, and a provisional GC_AGENT on the
// session name. That GC_AGENT is not what the worker runs with: the session
// runtime projection (session.RuntimeEnvWithSessionContext, merged last at
// spawn) overrides GC_AGENT and BEADS_ACTOR with the session bead ID for an
// unaliased pool session, matching the identity gc hook --claim records.
//
// Blanking GC_ALIAS rather than skipping the stamp is load-bearing.
// resolveTemplate seeds GC_ALIAS with the agent's bare qualified name for every
// session (template_resolve.go), so a skipped stamp would leave every member of
// a pool advertising the SAME identity — worse than per-slot names, because
// then two live workers claim under one string. The empty value is also what
// tmux session creation reads as "unset this key" (`env -u`).
//
// This was already the deferred-alias behavior for a slot whose name was
// unavailable; unaliased pools make it the ordinary case.
func clearPoolTemplateRuntimeIdentity(tp *TemplateParams) {
	if tp == nil {
		return
	}
	tp.Alias = ""
	if tp.Env == nil {
		tp.Env = make(map[string]string)
	}
	tp.Env["GC_ALIAS"] = ""
	// Provisional only; see above. The runtime projection replaces it with
	// the session bead ID before the worker starts.
	if tp.SessionName != "" {
		tp.Env["GC_AGENT"] = tp.SessionName
	}
	tp.EnvIdentityStamped = false
}

// claimPoolSlotWithConfigInfo is the session.Info sibling of
// claimPoolSlotWithConfig.
func claimPoolSlotWithConfigInfo(cfg *config.City, cfgAgent *config.Agent, info session.Info, used map[int]bool) int {
	if slot := existingPoolSlotWithConfigInfo(cfg, cfgAgent, info); slot > 0 {
		if used[slot] {
			return 0
		}
		used[slot] = true
		return slot
	}
	for slot := 1; ; slot++ {
		if used[slot] {
			continue
		}
		used[slot] = true
		return slot
	}
}

// preferredPoolSlotAboveCapacityInfo recovers a preferred session's concrete
// identity when the only configured bound it exceeds is max_active_sessions.
//
// Capacity shrink blocks new slots; it must not rename an already-assigned
// session. Requiring a matching stored template plus a concrete persisted
// agent/alias/session identity keeps stale, identity-less out-of-bounds
// pool_slot metadata on the existing bounded fallback path. Namepool length
// remains an identity bound even when max_active_sessions is temporarily lower.
func preferredPoolSlotAboveCapacityInfo(cfg *config.City, cfgAgent *config.Agent, info session.Info) int {
	if cfgAgent == nil || cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return 0
	}
	if cfg != nil && !storedTemplateMatchesPoolTemplate(
		sessionBeadStoredTemplateInfo(info),
		cfgAgent.QualifiedName(),
		cfg,
	) {
		return 0
	}
	maxSessions := cfgAgent.EffectiveMaxActiveSessions()
	if maxSessions == nil || *maxSessions <= 0 {
		return 0
	}

	slot := resolvePersistedPoolIdentitySlot(cfgAgent, true, sessionBeadAgentNameInfo(info))
	if slot == 0 {
		slot = resolvePersistedPoolIdentitySlot(cfgAgent, true, info.Alias)
	}
	if slot == 0 && strings.TrimSpace(info.Alias) == "" && !infoOwnsPoolSessionName(info) {
		slot = resolvePersistedPoolIdentitySlot(cfgAgent, true, info.SessionNameMetadata)
	}
	if slot <= *maxSessions {
		return 0
	}
	if len(cfgAgent.NamepoolNames) > 0 && slot > len(cfgAgent.NamepoolNames) {
		return 0
	}
	return slot
}

// claimPreferredPoolSlotWithConfigInfo preserves the concrete slot of a
// session carrying assigned work across a capacity reduction when
// preserveAboveCapacity is true. General reuse, in-flight-new, and
// fresh-create paths stay bounded by claimPoolSlotWithConfigInfo.
func claimPreferredPoolSlotWithConfigInfo(
	cfg *config.City,
	cfgAgent *config.Agent,
	info session.Info,
	preserveAboveCapacity bool,
	used map[int]bool,
) int {
	if cfgAgent == nil || cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return 0
	}
	if preserveAboveCapacity {
		if slot := preferredPoolSlotAboveCapacityInfo(cfg, cfgAgent, info); slot > 0 {
			if used[slot] {
				return 0
			}
			used[slot] = true
			return slot
		}
	}
	return claimPoolSlotWithConfigInfo(cfg, cfgAgent, info, used)
}

// claimDesiredPoolSlotInfo is the session.Info sibling of claimDesiredPoolSlot.
func claimDesiredPoolSlotInfo(cfg *config.City, cfgAgent *config.Agent, info session.Info, used map[int]bool) int {
	if cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return 0
	}
	return claimPoolSlotWithConfigInfo(cfg, cfgAgent, info, used)
}

// reusablePoolSessionInfo is the session.Info sibling of reusablePoolSessionBead.
// The SESSION side reads projected Info fields; the assigned-work slice stays raw
// (ClassWork — beads.Bead is its domain object) via sessionBeadHasAssignedWorkInfo.
func reusablePoolSessionInfo(bp *agentBuildParams, cfgAgent *config.Agent, template string, info session.Info, used map[string]bool) bool {
	if bp == nil {
		return false
	}
	if info.Closed {
		return false
	}
	if isDrainedSessionInfo(info) {
		return false
	}
	if isFailedCreateSessionInfo(info) {
		return false
	}
	// A draining session is being shut down (e.g. drain-ack-stop-pending) and
	// must not occupy the desired slot. Without this exclusion the min-floor
	// fires (draining doesn't consume demand) but the slot is filled by the
	// existing draining bead, so no replacement is started until the bead is
	// closed — one to several ticks later than necessary.
	if strings.TrimSpace(info.MetadataState) == string(session.StateDraining) {
		return false
	}
	if info.MetadataState == "asleep" {
		// An asleep row is skipped, with three carve-outs. Skipping leaves
		// the row open holding the identity's runtime session_name until a
		// reconciler close retires it, which a partial pass (and legacy's
		// boot pass) defers, so a fresh create fails closed on that same
		// name (derivePoolSessionName -> errPoolSessionNameUnavailable) while
		// the row stays open.
		//
		// A one_shot pool's own exit is expected completion, not a crash to
		// avoid resuming. A freeable-asleep (idle/idle-timeout/city-stop/
		// failed-create/runtime-missing/provider-terminal-error/
		// max-session-age/killed without an honored kill fence — see
		// isPoolSessionSlotFreeableInfo) one_shot exit carries no deliberate
		// hold, so it is reused: the ordinary wake path retires the exit and
		// remints the identity in place.
		//
		// A persistent canonical singleton has no other identity to mint, so
		// its cleanly parked (city-stop/idle/idle-timeout/ordinary sleep) row
		// is selected rather than failed closed on. With no wake cause the
		// reconciler retires it in the same pass, and only the min_active
		// city-stop revival wakes it in place — see
		// canonicalSingletonCleanParkInfo. Its killed, crash-like, capped and
		// config-drift rows, and every asleep row of other persistent pools,
		// are skipped: a genuine crash gets a fresh identity rather than
		// resuming a possibly-corrupt conversation, a killed seat is retired
		// by the orphan close, and the reconciler's close retires the row.
		//
		// A restart handoff (restartHandedOffInfo) is neither a crash nor a
		// sleep: its reset-pending wake starts a fresh conversation, so
		// reusing the row keeps the identity without resuming anything, and
		// nothing else frees the runtime name it holds until the session
		// sweep.
		if !restartHandedOffInfo(info) && !canonicalSingletonCleanParkInfo(bp, cfgAgent, info) &&
			(cfgAgent.Lifecycle != config.AgentLifecycleOneShot || !isPoolSessionSlotFreeableInfo(info, bp.now())) {
			return false
		}
		// A one_shot exit that still holds an open/in-progress assigned work
		// bead under any of its identities is not a clean exit: the bounded
		// unit of work never finished, so waking/reusing it here hands the
		// step no real execution turn — the reused session drains and lands
		// orphaned ~45-55s later, and the step stays pinned in_progress on
		// the dead name with retry control never re-attempting it. Fall
		// through to fresh-identity creation instead (the pre-6f1ee854b
		// behavior for this case), which claims the step properly. Uses the
		// wider by-any-identity match (including actor alias) because
		// claimed work is commonly assigned under GC_ALIAS/BEADS_ACTOR, not
		// necessarily the raw SessionNameMetadata the narrower
		// sessionBeadHasAssignedWorkInfo check below matches.
		if sessionBeadHasAssignedWorkByAnyIdentityInfo(bp.assignedWorkBeads, info) {
			return false
		}
	}
	if isManualSessionInfoForAgent(info, cfgAgent) {
		return false
	}
	if isNamedSessionInfo(info) {
		return false
	}
	if sessionBeadHasAssignedWorkInfo(bp.assignedWorkBeads, info, reuseTemplateConfig(bp)) {
		return false
	}
	if used != nil && used[info.ID] {
		return false
	}
	return resolvedSessionTemplateInfo(info, reuseTemplateConfig(bp)) == template
}

// canonicalSingletonCleanParkInfo reports whether info is the cleanly parked
// row of a persistent canonical singleton pool (max_active_sessions=1, no
// namepool) that a request may select. A singleton has exactly one identity,
// and claimFreshPoolSlotInfo counts any open row holding it as the canonical
// holder, so a request that skips the parked row fails closed on it, and the
// pool starts no worker for as long as the row stays open, which lasts
// through every pass that defers its close (gastownhall/gascity#8364).
//
// Selecting the park does not wake it. Nothing wakes an asleep row for scaled
// demand, so a selected park with no wake cause is retired in the same pass:
// in legacy by the desired-row pool-slot close, which also runs on partial
// and boot passes; in v2 it is a desireSleep row that A21's close-pool-slot
// closes on a full pass (a partial pass keeps it). The next pass mints a
// fresh row. Only the min_active city-stop revival (#2739) wakes the park in
// place, resuming its conversation.
//
// Only a clean park (isCleanParkSleepInfo) with no deliberate hold and no
// claim of any kind qualifies. A killed seat stays on the orphan close, which
// retires it and keeps its stranded claims; crash-like, capped and
// config-drift sleeps keep the persistent close-and-remint policy. Claims are
// read from the unfiltered bp.rawAssignedWorkBeads: a claim pool demand drops
// (deferred, or routed to a lane no agent serves) is still held by the row,
// and only the orphan close keeps such a claim and stamps it stranded.
func canonicalSingletonCleanParkInfo(bp *agentBuildParams, cfgAgent *config.Agent, info session.Info) bool {
	return cfgAgent.Lifecycle != config.AgentLifecycleOneShot &&
		cfgAgent.UsesCanonicalSingletonPoolIdentity() &&
		isPoolSessionSlotFreeableInfo(info, bp.now()) &&
		isCleanParkSleepInfo(info) &&
		!sessionBeadHasAssignedWorkByAnyIdentityInfo(bp.rawAssignedWorkBeads, info)
}

// restartHandedOffInfo reports whether info is a restart handoff still
// waiting for its fresh start: a restart handoff committed the reset and no
// sleep reason has been stamped since. reset_committed_at is written only by
// handoffs (RestartRequestPatch, Manager.RequestFreshRestart, and the
// creating/start-pending config-drift resets ConfigDriftResetPatch and
// ConfigDriftRestartPatch); passive continuation-reset re-arms clear it, as
// does the start's mint.
func restartHandedOffInfo(info session.Info) bool {
	if _, _, ok := resetPendingCommittedAtInfo(info); !ok {
		return false
	}
	return strings.TrimSpace(info.SleepReason) == ""
}

// reusablePoolSessionInfos is the session.Info sibling of reusablePoolSessionBeads.
func reusablePoolSessionInfos(bp *agentBuildParams, cfgAgent *config.Agent, template string, used map[string]bool) []session.Info {
	if bp == nil || bp.sessionBeads == nil {
		return nil
	}
	if bp.realizeMemo != nil {
		return bp.realizeMemo.reusablePoolSessionInfos(bp, cfgAgent, template, used)
	}
	candidates := []session.Info{}
	for _, info := range bp.sessionBeads.OpenInfos() {
		if reusablePoolSessionInfo(bp, cfgAgent, template, info, used) {
			candidates = append(candidates, info)
		}
	}
	sortSessionInfosByCreatedAtThenID(candidates)
	return candidates
}

// reusablePoolSessionInfosForRequest narrows ordinary reuse for anonymous
// generic demand. A currently held/quarantined session cannot satisfy that
// demand because the awake evaluator will suppress it. Dependency-only slots
// remain reusable: real demand promotes them and session sync clears the marker
// before awake evaluation. Concrete requests and pending creates retain their
// existing reuse semantics: the former preserve resume identity, while the
// latter must finish the create already counted as in-flight demand even if a
// hold lands mid-create.
func reusablePoolSessionInfosForRequest(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
	request SessionRequest,
	decisionTime time.Time,
	used map[string]bool,
) []session.Info {
	candidates := reusablePoolSessionInfos(bp, cfgAgent, template, used)
	if request.SessionBeadID != "" {
		return candidates
	}
	// Filtered into a copy from the first dropped row only: the v2
	// realization memo hands out a shared list (A3).
	var filtered []session.Info
	for i, info := range candidates {
		keep := poolSessionConsumesNewDemandInfo(info) ||
			(strings.TrimSpace(info.WaitHold) == "" &&
				!metadataTimeInFuture(info.HeldUntil, decisionTime) &&
				!metadataTimeInFuture(info.QuarantinedUntil, decisionTime))
		switch {
		case filtered != nil && keep:
			filtered = append(filtered, info)
		case filtered == nil && !keep:
			filtered = append(make([]session.Info, 0, len(candidates)), candidates[:i]...)
		}
	}
	if filtered == nil {
		return candidates
	}
	return filtered
}

// findReusableCanonicalNonExpandingPoolSessionInfo is the session.Info sibling of
// findReusableCanonicalNonExpandingPoolSessionBead.
func findReusableCanonicalNonExpandingPoolSessionInfo(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
	used map[string]bool,
) (session.Info, bool) {
	if bp == nil || bp.sessionBeads == nil || !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return session.Info{}, false
	}
	canonical := cfgAgent.QualifiedName()
	for _, info := range reusablePoolSessionInfos(bp, cfgAgent, template, used) {
		if strings.TrimSpace(info.SessionNameMetadata) == "" {
			continue
		}
		if staleNonExpandingPoolSessionBeadInfo(cfgAgent, info) {
			continue
		}
		if infoIdentifiesAsCanonical(info, canonical) {
			return info, true
		}
	}
	return session.Info{}, false
}

func findReusableCanonicalNonExpandingPoolSessionInfoForRequest(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
	request SessionRequest,
	decisionTime time.Time,
	used map[string]bool,
) (session.Info, bool) {
	if bp == nil || bp.sessionBeads == nil || !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return session.Info{}, false
	}
	canonical := cfgAgent.QualifiedName()
	for _, info := range reusablePoolSessionInfosForRequest(bp, cfgAgent, template, request, decisionTime, used) {
		if strings.TrimSpace(info.SessionNameMetadata) == "" {
			continue
		}
		if staleNonExpandingPoolSessionBeadInfo(cfgAgent, info) {
			continue
		}
		if infoIdentifiesAsCanonical(info, canonical) {
			return info, true
		}
	}
	return session.Info{}, false
}

// reusableDependencyPoolSessionInfo is the session.Info sibling of
// reusableDependencyPoolSessionBead.
func reusableDependencyPoolSessionInfo(bp *agentBuildParams, template string, info session.Info) bool {
	if bp == nil {
		return false
	}
	if info.Closed || isManualSessionInfo(info) {
		return false
	}
	if isDrainedSessionInfo(info) {
		return false
	}
	if isFailedCreateSessionInfo(info) {
		return false
	}
	if isNamedSessionInfo(info) {
		return false
	}
	if info.DependencyOnlyMetadata != boolMetadata(true) {
		return false
	}
	if resolvedSessionTemplateInfo(info, reuseTemplateConfig(bp)) != template {
		return false
	}
	return strings.TrimSpace(info.SessionNameMetadata) != ""
}

// reusableDependencyPoolSessionInfos is the session.Info sibling of
// reusableDependencyPoolSessionBeads.
func reusableDependencyPoolSessionInfos(bp *agentBuildParams, template string) []session.Info {
	if bp == nil || bp.sessionBeads == nil {
		return nil
	}
	candidates := []session.Info{}
	for _, info := range bp.sessionBeads.OpenInfos() {
		if reusableDependencyPoolSessionInfo(bp, template, info) {
			candidates = append(candidates, info)
		}
	}
	sortSessionInfosByCreatedAtThenID(candidates)
	return candidates
}

// reusableDependencyPoolSessionInfosAt excludes dependency rows that cannot
// run at decisionTime. A held/quarantined dependency-only row still owns its
// concrete slot, but it cannot satisfy the floor; the holder-aware fresh-slot
// allocator therefore chooses another in-cap slot for the prerequisite.
func reusableDependencyPoolSessionInfosAt(bp *agentBuildParams, template string, decisionTime time.Time) []session.Info {
	candidates := reusableDependencyPoolSessionInfos(bp, template)
	filtered := candidates[:0]
	for _, info := range candidates {
		if strings.TrimSpace(info.WaitHold) != "" ||
			metadataTimeInFuture(info.HeldUntil, decisionTime) ||
			metadataTimeInFuture(info.QuarantinedUntil, decisionTime) {
			continue
		}
		filtered = append(filtered, info)
	}
	return filtered
}

func findReusableCanonicalNonExpandingDependencyPoolSessionInfoAt(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
	decisionTime time.Time,
) (session.Info, bool) {
	if bp == nil || bp.sessionBeads == nil || !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return session.Info{}, false
	}
	canonical := cfgAgent.QualifiedName()
	for _, info := range reusableDependencyPoolSessionInfosAt(bp, template, decisionTime) {
		if staleNonExpandingPoolSessionBeadInfo(cfgAgent, info) {
			continue
		}
		if infoIdentifiesAsCanonical(info, canonical) {
			return info, true
		}
	}
	return session.Info{}, false
}

// queueClearPoolAliasConflictMetadataInfo is the session.Info sibling of
// queueClearPoolAliasConflictMetadata: it queues an empty-string clear for each
// pool-alias-conflict key the session currently carries (reading the Info mirrors),
// so the collapse write drops the deferred-conflict bookkeeping.
func queueClearPoolAliasConflictMetadataInfo(metadata map[string]string, info session.Info) {
	if info.PoolAliasConflict != "" {
		metadata[poolAliasConflictMetadataKey] = ""
	}
	if info.PoolAliasConflictCount != "" {
		metadata[poolAliasConflictCountMetadataKey] = ""
	}
	if info.PoolAliasConflictAt != "" {
		metadata[poolAliasConflictAtMetadataKey] = ""
	}
}

// nonExpandingPoolIdentityPatch is the write that collapses a canonical
// singleton row's phantom pool identity (a slot-shaped agent_name, alias,
// title or agent label, or a pool_slot) onto the canonical one.
type nonExpandingPoolIdentityPatch struct {
	metadata         map[string]string
	title            *string
	addLabels        []string
	removeLabels     []string
	aliasNeedsUpdate bool
}

// empty reports a row whose identity is already canonical.
func (p nonExpandingPoolIdentityPatch) empty() bool {
	return len(p.metadata) == 0 && p.title == nil && len(p.removeLabels) == 0 && len(p.addLabels) == 0
}

// nonExpandingPoolIdentityPatchInfo computes the singleton identity collapse
// for info without writing it. normalizeNonExpandingPoolSessionInfo applies
// it; the v2 allocator reads it to mark a row for normalization before start
// (POOL-046).
func nonExpandingPoolIdentityPatchInfo(cfgAgent *config.Agent, info session.Info) nonExpandingPoolIdentityPatch {
	canonical := cfgAgent.QualifiedName()
	metadata := map[string]string{}
	aliasNeedsUpdate := false
	clearAliasConflictMetadata := func() {
		queueClearPoolAliasConflictMetadataInfo(metadata, info)
	}
	alias := strings.TrimSpace(info.Alias)
	deferredAlias := strings.TrimSpace(info.PoolAliasConflict)
	if nonExpandingPoolIdentitySlot(cfgAgent, sessionBeadAgentNameInfo(info)) > 0 && strings.TrimSpace(info.AgentName) != canonical {
		metadata["agent_name"] = canonical
	}
	if (nonExpandingPoolIdentitySlot(cfgAgent, alias) > 0 && alias != canonical) || (alias == "" && deferredAlias == canonical) {
		for key, value := range session.UpdatedAliasMetadataFromInfo(info, canonical) {
			metadata[key] = value
		}
		clearAliasConflictMetadata()
		aliasNeedsUpdate = true
	}
	if alias == canonical {
		clearAliasConflictMetadata()
	}
	if strings.TrimSpace(info.PoolSlot) != "" {
		metadata["pool_slot"] = ""
	}

	var title *string
	if nonExpandingPoolIdentitySlot(cfgAgent, info.Title) > 0 && strings.TrimSpace(info.Title) != canonical {
		normalizedTitle := canonical
		title = &normalizedTitle
	}

	removeLabels := make([]string, 0, len(info.Labels))
	hasCanonicalAgentLabel := containsString(info.Labels, "agent:"+canonical)
	for _, label := range info.Labels {
		label = strings.TrimSpace(label)
		if strings.HasPrefix(label, "agent:") && nonExpandingPoolIdentitySlot(cfgAgent, strings.TrimPrefix(label, "agent:")) > 0 {
			removeLabels = append(removeLabels, label)
		}
	}
	var addLabels []string
	if (len(metadata) > 0 || title != nil || len(removeLabels) > 0) && !hasCanonicalAgentLabel {
		addLabels = []string{"agent:" + canonical}
	}
	return nonExpandingPoolIdentityPatch{metadata: metadata, title: title, addLabels: addLabels, removeLabels: removeLabels, aliasNeedsUpdate: aliasNeedsUpdate}
}

// normalizeNonExpandingPoolSessionInfo is the session.Info sibling of
// normalizeNonExpandingPoolSessionBead. It computes the byte-identical singleton
// pool-identity collapse (agent_name/alias/pool_slot metadata, title, and
// agent:<slot> label pruning), persists the SAME bp.beadStore.Update the raw form
// issued, and — instead of re-merging the change set into a raw bead — folds it
// onto the returned Info: ApplyPatch of the metadata batch plus the same title and
// label mutations. The returned Info is the authoritative post-write value; callers
// must use it rather than re-reading the snapshot for this id this tick.
func normalizeNonExpandingPoolSessionInfo(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	info session.Info,
) (session.Info, error) {
	if bp == nil || bp.beadStore == nil || !cfgAgent.UsesCanonicalSingletonPoolIdentity() || isManualSessionInfoForAgent(info, cfgAgent) || isNamedSessionInfo(info) || info.ID == "" {
		return info, nil
	}
	canonical := cfgAgent.QualifiedName()
	patch := nonExpandingPoolIdentityPatchInfo(cfgAgent, info)
	if patch.empty() {
		return info, nil
	}
	metadata, title, addLabels, removeLabels := patch.metadata, patch.title, patch.addLabels, patch.removeLabels

	apply := func() error {
		return bp.beadStore.Update(info.ID, beads.UpdateOpts{
			Title:        title,
			Metadata:     metadata,
			Labels:       addLabels,
			RemoveLabels: removeLabels,
		})
	}
	if patch.aliasNeedsUpdate {
		if err := session.WithCitySessionAliasLock(bp.cityPath, canonical, func() error {
			if err := session.EnsureAliasAvailableWithConfigForOwner(beads.SessionStore{Store: bp.beadStore}, bp.city, canonical, info.ID, canonical); err != nil {
				return err
			}
			return apply()
		}); err != nil {
			return info, fmt.Errorf("normalizing singleton pool identity for bead %s to %q: %w", info.ID, canonical, err)
		}
	} else if err := apply(); err != nil {
		return info, fmt.Errorf("normalizing singleton pool identity for bead %s to %q: %w", info.ID, canonical, err)
	}

	if bp.stderr != nil {
		fmt.Fprintf(bp.stderr, "buildDesiredState: pool %q: collapsing phantom pool identity for bead %s to %q\n", canonical, info.ID, canonical) //nolint:errcheck
	}
	folded := info.ApplyPatch(session.MetadataPatch(metadata))
	if title != nil {
		folded.Title = *title
	}
	if len(removeLabels) > 0 || len(addLabels) > 0 {
		remove := make(map[string]bool, len(removeLabels))
		for _, label := range removeLabels {
			remove[label] = true
		}
		filtered := make([]string, 0, len(folded.Labels)+len(addLabels))
		for _, label := range folded.Labels {
			if !remove[label] {
				filtered = append(filtered, label)
			}
		}
		folded.Labels = filtered
	}
	for _, label := range addLabels {
		if !containsString(folded.Labels, label) {
			folded.Labels = append(folded.Labels, label)
		}
	}
	return folded, nil
}

// recordDeferredNonExpandingPoolAliasConflictInfo is the session.Info sibling of
// recordDeferredNonExpandingPoolAliasConflict. It records the deferred-alias
// bookkeeping via the SAME bp.beadStore.Update and folds the batch onto the
// returned Info (ApplyPatch), the authoritative post-write value. Writes are
// throttled by the shared deferredSingletonAliasRetryDue backoff gate (see
// session_beads.go) keyed off the same pool_alias_conflict_at field the
// sync-time path reads, so this call site cannot reset that path's clock
// without also being subject to it.
func recordDeferredNonExpandingPoolAliasConflictInfo(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	info session.Info,
) (session.Info, error) {
	canonical := cfgAgent.QualifiedName()
	count := 0
	if existing, err := strconv.Atoi(strings.TrimSpace(info.PoolAliasConflictCount)); err == nil && existing > 0 {
		count = existing
	}
	// Canonical singleton pool identity retries share the same unresolvable-
	// conflict shape as the sync-time path in session_beads.go (a
	// max_active_sessions=1 agent with two live sessions never releases the
	// alias), so it must go through the SAME deferredSingletonAliasRetryDue
	// gate rather than writing on every buildDesiredState call. Do not
	// duplicate the backoff predicate here -- that duplication is exactly how
	// this call site went unguarded the first time.
	now := bp.now().UTC()
	if !deferredSingletonAliasRetryDue(info.PoolAliasConflictAt, count, now) {
		return info, nil
	}
	metadata := session.UpdatedAliasMetadataFromInfo(info, "")
	metadata[poolAliasConflictMetadataKey] = canonical
	metadata[poolAliasConflictCountMetadataKey] = strconv.Itoa(count + 1)
	metadata[poolAliasConflictAtMetadataKey] = now.Format(time.RFC3339)
	if bp != nil && bp.beadStore != nil && info.ID != "" {
		if err := bp.beadStore.Update(info.ID, beads.UpdateOpts{Metadata: metadata}); err != nil {
			return info, fmt.Errorf("recording deferred singleton pool alias conflict for bead %s: %w", info.ID, err)
		}
	}
	return info.ApplyPatch(session.MetadataPatch(metadata)), nil
}

// normalizeNonExpandingPoolSessionInfoForSelection is the session.Info sibling of
// normalizeNonExpandingPoolSessionBeadForSelection: it normalizes the singleton
// pool identity and, on a canonical alias collision, records the deferred-conflict
// bookkeeping instead of failing selection.
func normalizeNonExpandingPoolSessionInfoForSelection(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	info session.Info,
) (session.Info, error) {
	if bp != nil && bp.planOnly {
		// The collapse is a write to an existing row, so plan-only selection
		// skips it and returns the row unchanged. Normalizing before start is
		// left to the caller (POOL-046).
		return info, nil
	}
	folded, err := normalizeNonExpandingPoolSessionInfo(bp, cfgAgent, info)
	if err == nil {
		return folded, nil
	}
	if !cfgAgent.UsesCanonicalSingletonPoolIdentity() || !errors.Is(err, session.ErrSessionAliasExists) {
		return folded, err
	}
	if bp != nil && bp.stderr != nil {
		fmt.Fprintf(bp.stderr, "buildDesiredState: pool %q: deferring singleton pool identity normalization for bead %s: %v\n", cfgAgent.QualifiedName(), info.ID, err) //nolint:errcheck
	}
	return recordDeferredNonExpandingPoolAliasConflictInfo(bp, cfgAgent, info)
}
