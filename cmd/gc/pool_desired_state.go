package main

import (
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/agentutil"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worktree"
)

// SessionRequest represents a single session the reconciler should start.
type SessionRequest struct {
	Template     string // agent template qualified name (e.g., "gascity/claude")
	BeadPriority int    // priority of the driving work bead
	// Tier is "resume" for in-progress work with a live session,
	// "wake-known-identity" for in-progress work whose session exited but
	// template is configured, or "new" for ready unassigned work.
	Tier          string
	SessionBeadID string // concrete session to preserve for resume or in-flight new demand
	WorkBeadID    string // the work bead driving this request
	WorkBeadTitle string // title of the work bead driving this request, when known
	WorkPack      string // pack route key from the work bead, when known
	WorkWorkspace string // explicit pack workspace route key from the work bead, when known
	WorkStoreRef  string // city or rig:<name> store reference for WorkBeadID when known
	// WorkBindingResident reports that WorkBeadID was read from a relocated
	// class binding: WorkStoreRef is then the city key the binding is grouped
	// under, and the row's owner is its gc.root_store_ref.
	WorkBindingResident bool
	// WorktreeSpec is the single-owner evidence published by the provisioner.
	// When present, the pool path verifies it before publishing work_dir on a
	// session bead; a mismatch fails the whole atomic metadata update.
	WorktreeSpec *worktree.Spec
	// WorktreeError carries incomplete/conflicting worktree evidence discovered
	// while building demand. The realization path fails closed before creating
	// or updating a session bead.
	WorktreeError string
	// BrainParentSID is gc.brain_parent_sid from the driving work bead, when
	// set: the parent session to fork this launch off of (warm-arm fork-launch).
	BrainParentSID string
	// FloorGuarantee marks a "new" request that satisfies an agent's
	// min_active_sessions floor, whether reserveNestedCapFloors minted it for
	// the floor or it was an elastic scale-check request the floor absorbed.
	// The per-tick create-budget allocator reserves a token for each
	// floor-bearing template before round-robining the remainder, so a cold
	// pool's floor spawn cannot be starved by a warm pool's large elastic
	// demand (follow-up to #2893).
	FloorGuarantee bool
	// Parked marks a resume request for a seat parked on pre-assigned
	// blocked work (parkedSeats): it keeps the seat selected, so it sleeps
	// rather than draining as an orphan, but takes no cap headroom and is
	// not pool demand (PoolDesiredCounts) until its pin is ready.
	Parked bool
	// ParkedContinuation marks a resume request of a parked seat, or of one
	// waking from its park, for its pre-assigned work (parkVerdict.Continues):
	// the wake resumes the seat's conversation, so its binding keeps the
	// seat's recorded work dir, as a live continuation's does
	// (computePoolTriggerBindingPatch), while that dir can host the resume
	// (parkedWorkDirUsable).
	ParkedContinuation bool
	// NameOnly marks a request whose work bead only names a seat that a
	// custom scale_check count places (scaleCheckDemand.NameOnly). When
	// realization refuses that work's worktree evidence, the seat starts
	// unnamed in the pool's own directory (unnamedPoolRequest) rather than
	// leaving the pool a seat short of its count (nameOnlyFallback).
	NameOnly bool
	// NameRefused marks that unnamed request (unnamedPoolRequest). Its work
	// dir is the pool's own directory (poolTriggerWorkDir), so a reused seat
	// that is not alive moves there rather than start in the directory its
	// last binding recorded (poolSeatBindingPatch).
	NameRefused bool
}

func beadPriority(b beads.Bead) int {
	if b.Priority != nil {
		return *b.Priority
	}
	// nil Priority round-trips through native_dolt_store as bd's documented
	// mid default (P2), not "highest" — match that semantics here so an
	// unset-priority bead cannot out-schedule an explicitly-labeled P1 bead.
	return 2
}

// beadPriorityRankOffset is the base of the scheduler's descending rank scale.
// It sits above every bd priority (0-4) so a rank-bearing request always sorts
// ahead of the "new"/floor-guarantee requests that leave SessionRequest.
// BeadPriority at its zero value.
const beadPriorityRankOffset = 10

// beadPriorityRank converts a bd priority — ascending-urgent, where P0 is the
// most urgent — into the descending rank SessionRequest.BeadPriority is sorted
// by, where a larger value is scheduled first. Without this inversion a P4 bead
// would out-schedule a P0 one.
func beadPriorityRank(p int) int {
	return beadPriorityRankOffset - p
}

// legacyWorkDirNoticeSeen deduplicates the unmanaged-workspace notice keyed by
// work bead ID. worktreeSpecForBead runs for every ready bead on every
// scale-check tick and nothing backfills ownership metadata onto beads that
// never published it, so an unguarded log line would repeat for the life of
// the process.
var legacyWorkDirNoticeSeen sync.Map // work bead ID -> struct{}

// worktreeSpecForBead reconstructs the exact single-owner verification input
// from metadata published after gc worktree ensure succeeds. When the bead
// carries ownership evidence, a work_dir with incomplete evidence or with
// disagreeing gc.work_dir and work_dir spellings is an error, never permission
// to launch a session into an unverified directory. A bead with no ownership
// evidence, or only gc.work_branch, is treated as unmanaged (nil, nil) even
// when its two work_dir spellings disagree.
func worktreeSpecForBead(bead beads.Bead, storeRef string) (*worktree.Spec, error) {
	canonicalPath := strings.TrimSpace(bead.Metadata[beadmeta.WorkDirMetadataKey])
	legacyPath := strings.TrimSpace(bead.Metadata[beadmeta.LegacyWorkDirMetadataKey])
	path := canonicalPath
	pathKey := beadmeta.WorkDirMetadataKey
	if path == "" {
		path = legacyPath
		pathKey = beadmeta.LegacyWorkDirMetadataKey
	}
	if path == "" {
		return nil, nil
	}
	values := []struct {
		key   string
		value string
	}{
		{beadmeta.WorktreeRepoMetadataKey, bead.Metadata[beadmeta.WorktreeRepoMetadataKey]},
		{beadmeta.WorktreeRootMetadataKey, bead.Metadata[beadmeta.WorktreeRootMetadataKey]},
		{beadmeta.WorkBranchMetadataKey, bead.Metadata[beadmeta.WorkBranchMetadataKey]},
		{beadmeta.WorktreeBaseRefMetadataKey, bead.Metadata[beadmeta.WorktreeBaseRefMetadataKey]},
		{beadmeta.WorktreeBaseSHAMetadataKey, bead.Metadata[beadmeta.WorktreeBaseSHAMetadataKey]},
		{beadmeta.WorktreeCreatorMetadataKey, bead.Metadata[beadmeta.WorktreeCreatorMetadataKey]},
		{beadmeta.WorktreeOwnerMetadataKey, bead.Metadata[beadmeta.WorktreeOwnerMetadataKey]},
		{beadmeta.WorktreeGenerationMetadataKey, bead.Metadata[beadmeta.WorktreeGenerationMetadataKey]},
		{beadmeta.WorktreeLifecycleMetadataKey, bead.Metadata[beadmeta.WorktreeLifecycleMetadataKey]},
	}
	missing := make([]string, 0, len(values))
	present := make([]string, 0, len(values))
	for _, item := range values {
		if strings.TrimSpace(item.value) == "" {
			missing = append(missing, item.key)
		} else {
			present = append(present, item.key)
		}
	}
	if canonicalPath != "" && legacyPath != "" && canonicalPath != legacyPath {
		unpublished := len(missing) == len(values) ||
			(len(present) == 1 && present[0] == beadmeta.WorkBranchMetadataKey)
		if !unpublished {
			return nil, fmt.Errorf("work bead %s has conflicting %s=%q and %s=%q",
				bead.ID, beadmeta.WorkDirMetadataKey, canonicalPath, beadmeta.LegacyWorkDirMetadataKey, legacyPath)
		}
		// Two disagreeing paths are only two competing ownership claims when
		// the bead published ownership evidence. Without it (none of the nine
		// keys, or only the hook claim's gc.work_branch stamp) both are
		// observability stamps: a non-pool session's stampRunSessionIdentity
		// rewrites gc.work_dir to its own cwd and leaves the creator's
		// work_dir in place. Treat the bead as unmanaged, as the shapes below
		// are, instead of failing closed on every tick when it routes back to
		// a pool.
		if _, dup := legacyWorkDirNoticeSeen.LoadOrStore(bead.ID, struct{}{}); !dup {
			log.Printf("worktreeSpecForBead: work bead %s has conflicting %s=%q and %s=%q with no worktree ownership metadata; treating as unmanaged",
				bead.ID, beadmeta.WorkDirMetadataKey, canonicalPath, beadmeta.LegacyWorkDirMetadataKey, legacyPath)
		}
		return nil, nil
	}
	if len(missing) == len(values) {
		// A bead carrying work_dir without any ownership evidence is not
		// incomplete evidence -- it never claimed to publish any. Recipe steps
		// are still minted this way (stampDrainItemRecipe in
		// internal/dispatch/drain.go copies both work_dir spellings and none
		// of the nine ownership keys), so treat it as an unmanaged workspace
		// and let the seat spawn as it always did, instead of erroring it into
		// permanent starvation.
		if _, dup := legacyWorkDirNoticeSeen.LoadOrStore(bead.ID, struct{}{}); !dup {
			log.Printf("worktreeSpecForBead: work bead %s has %s=%q with no worktree ownership metadata; treating as unmanaged",
				bead.ID, pathKey, path)
		}
		return nil, nil
	}
	if len(present) == 1 && present[0] == beadmeta.WorkBranchMetadataKey {
		// gc.work_branch alone is not incomplete evidence either -- it is the
		// shape a hook claim's ambient branch stamp produces on an otherwise
		// unmanaged bead (hookClaimIdentityPatch stamps gc.work_branch onto
		// any bead with a resolvable branch, independent of whether the bead
		// ever published worktree ownership evidence). Treat it the same as
		// the zero-key case above instead of hard-erroring the seat into
		// permanent starvation the first time a hook claim touches it.
		if _, dup := legacyWorkDirNoticeSeen.LoadOrStore(bead.ID, struct{}{}); !dup {
			log.Printf("worktreeSpecForBead: work bead %s has %s=%q with only %s published; treating as unmanaged",
				bead.ID, pathKey, path, beadmeta.WorkBranchMetadataKey)
		}
		return nil, nil
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("work bead %s has %s=%q but is missing %s",
			bead.ID, pathKey, path, missing[0])
	}
	// The bead's own gc.root_store_ref is the canonical spelling
	// ("city:<name>", "rig:<name>") and is what the creating side recorded in
	// the workspace provenance. The caller's storeRef is a probe shorthand
	// ("city"), so verification against durable provenance compares unequal
	// strings and refuses a workspace that is in fact ours. Prefer the bead's
	// value and keep the shorthand only as a fallback for beads that carry no
	// canonical ref.
	resolvedStoreRef := strings.TrimSpace(bead.Metadata[beadmeta.RootStoreRefMetadataKey])
	if resolvedStoreRef == "" {
		resolvedStoreRef = strings.TrimSpace(storeRef)
	}
	if resolvedStoreRef == "" {
		return nil, fmt.Errorf("work bead %s has %s=%q but no store reference", bead.ID, pathKey, path)
	}
	return &worktree.Spec{
		RepoDir:    strings.TrimSpace(bead.Metadata[beadmeta.WorktreeRepoMetadataKey]),
		Root:       strings.TrimSpace(bead.Metadata[beadmeta.WorktreeRootMetadataKey]),
		Path:       path,
		Branch:     strings.TrimSpace(bead.Metadata[beadmeta.WorkBranchMetadataKey]),
		Base:       strings.TrimSpace(bead.Metadata[beadmeta.WorktreeBaseRefMetadataKey]),
		BaseSHA:    strings.TrimSpace(bead.Metadata[beadmeta.WorktreeBaseSHAMetadataKey]),
		BeadID:     strings.TrimSpace(bead.ID),
		StoreRef:   resolvedStoreRef,
		Creator:    strings.TrimSpace(bead.Metadata[beadmeta.WorktreeCreatorMetadataKey]),
		Owner:      strings.TrimSpace(bead.Metadata[beadmeta.WorktreeOwnerMetadataKey]),
		Generation: strings.TrimSpace(bead.Metadata[beadmeta.WorktreeGenerationMetadataKey]),
		Lifecycle:  strings.TrimSpace(bead.Metadata[beadmeta.WorktreeLifecycleMetadataKey]),
	}, nil
}

// PoolDesiredState holds the desired state for a single agent template.
type PoolDesiredState struct {
	Template string
	Requests []SessionRequest // accepted requests (within all caps)
	// LeftDemandCreates are the session bead IDs of the template's pending
	// creates whose stamped trigger is no longer in the template's demand,
	// with no free demand row to take instead
	// (splitPendingCreatesLeftDemand). No request carries them, and the
	// caller keeps them out of the desired set so the controller rolls the
	// create back or drains it rather than launching a session with nothing
	// to claim.
	LeftDemandCreates []string
}

// ReconcileDecision is the output of the nested cap enforcement.
type ReconcileDecision struct {
	Start []SessionRequest // sessions to start
	// Stop is computed by the reconciler by comparing Start against running sessions.
}

func PoolDesiredCounts(states []PoolDesiredState) map[string]int {
	if len(states) == 0 {
		return nil
	}
	counts := make(map[string]int, len(states))
	for _, state := range states {
		n := 0
		for _, request := range state.Requests {
			if !request.Parked {
				n++
			}
		}
		if n > 0 {
			counts[state.Template] = n
		}
	}
	return counts
}

// ComputePoolDesiredStates computes the desired state for all pool agents.
// assignedWorkBeads contains actionable assigned work beads only: in-progress
// work and open work that was already proven ready upstream. Routed but
// unassigned pool queue work must not be passed here; new-session demand comes
// from scale_check, while this function only preserves sessions that already
// own actionable work.
// Each bead's gc.routed_to determines which agent template it belongs to.
// scaleCheckCounts maps agent template → new session demand from scale_check.
// Pass nil for either when unavailable.
func ComputePoolDesiredStates(
	cfg *config.City,
	assignedWorkBeads []beads.Bead,
	sessionInfos []sessionpkg.Info,
	scaleCheckCounts map[string]int,
) []PoolDesiredState {
	return computePoolDesiredStates(cfg, assignedWorkBeads, sessionInfos, scaleCheckCounts, nil, nil)
}

// ComputePoolDesiredStatesAt computes pool demand at a caller-supplied
// decision time so post-create retention is consistent with its session
// snapshot.
func ComputePoolDesiredStatesAt(
	cfg *config.City,
	assignedWorkBeads []beads.Bead,
	sessionInfos []sessionpkg.Info,
	scaleCheckCounts map[string]int,
	decisionTime time.Time,
) []PoolDesiredState {
	return computePoolDesiredStatesAt(cfg, assignedWorkBeads, sessionInfos, scaleCheckCounts, nil, decisionTime, nil)
}

func ComputePoolDesiredStatesTraced(
	cfg *config.City,
	assignedWorkBeads []beads.Bead,
	sessionInfos []sessionpkg.Info,
	scaleCheckCounts map[string]int,
	trace *sessionReconcilerTraceCycle,
) []PoolDesiredState {
	return computePoolDesiredStates(cfg, assignedWorkBeads, sessionInfos, scaleCheckCounts, nil, trace)
}

// ComputePoolDesiredStatesTracedAt is ComputePoolDesiredStatesAt with
// reconciler decision tracing.
func ComputePoolDesiredStatesTracedAt(
	cfg *config.City,
	assignedWorkBeads []beads.Bead,
	sessionInfos []sessionpkg.Info,
	scaleCheckCounts map[string]int,
	decisionTime time.Time,
	trace *sessionReconcilerTraceCycle,
) []PoolDesiredState {
	return computePoolDesiredStatesAt(cfg, assignedWorkBeads, sessionInfos, scaleCheckCounts, nil, decisionTime, trace)
}

func ComputePoolDesiredStatesWithDemandTraced(
	cfg *config.City,
	assignedWorkBeads []beads.Bead,
	sessionInfos []sessionpkg.Info,
	scaleCheckCounts map[string]int,
	scaleCheckDemand map[string]scaleCheckDemand,
	trace *sessionReconcilerTraceCycle,
) []PoolDesiredState {
	return computePoolDesiredStates(cfg, assignedWorkBeads, sessionInfos, scaleCheckCounts, scaleCheckDemand, trace)
}

func computePoolDesiredStates(
	cfg *config.City,
	assignedWorkBeads []beads.Bead,
	sessionInfos []sessionpkg.Info,
	scaleCheckCounts map[string]int,
	scaleCheckDemand map[string]scaleCheckDemand,
	trace *sessionReconcilerTraceCycle,
) []PoolDesiredState {
	return computePoolDesiredStatesAt(cfg, assignedWorkBeads, sessionInfos, scaleCheckCounts, scaleCheckDemand, time.Time{}, trace)
}

func computePoolDesiredStatesAt(
	cfg *config.City,
	assignedWorkBeads []beads.Bead,
	sessionInfos []sessionpkg.Info,
	scaleCheckCounts map[string]int,
	scaleCheckDemand map[string]scaleCheckDemand,
	decisionTime time.Time,
	trace *sessionReconcilerTraceCycle,
) []PoolDesiredState {
	return computePoolDesiredStatesParkedAt(cfg, assignedWorkBeads, nil, sessionInfos, scaleCheckCounts, scaleCheckDemand, decisionTime, nil, trace)
}

// computePoolDesiredStatesParkedAt is computePoolDesiredStatesAt with the
// pass's parked seats (parkSeats): a parked seat's resume request is marked
// Parked, accepted outside the nested caps (it takes no headroom from
// anything, floors included) and left out of the pool's demand count. A seat
// is parked here only when every request it makes is an open pin.
//
// ready is the store-scoped wake-demand readiness of assignedWorkBeads,
// index-aligned (readyAssignedFlagsForBeads). A nil slice means the caller
// already supplied actionable work. A non-nil slice is authoritative: an open
// bead whose flag is false or missing is not proven ready, so it cannot plan a
// clean session for a wake_mode="fresh" agent's asleep assignee.
func computePoolDesiredStatesParkedAt(
	cfg *config.City,
	assignedWorkBeads []beads.Bead,
	ready []bool,
	sessionInfos []sessionpkg.Info,
	scaleCheckCounts map[string]int,
	scaleCheckDemand map[string]scaleCheckDemand,
	decisionTime time.Time,
	parked parkedSeats,
	trace *sessionReconcilerTraceCycle,
) []PoolDesiredState {
	// Build reverse lookup: any identifier → session bead ID.
	// Assignee on work beads may be a bead ID, session name, alias, or
	// a prior alias preserved in alias_history. Resume-tier dispatch
	// drops in-progress work whose owning session can't be resolved
	// from this map, so missing identities cause live sessions to look
	// orphaned and let a duplicate spawn for the same bead.
	assigneeToSessionBeadID := make(map[string]string)
	sessionBeadTemplate := make(map[string]string)
	namedSessionBeadIDs := make(map[string]bool)
	// asleepSessionBeadIDs marks non-closed sessions whose runtime state is
	// asleep (normalizeInfoState also folds "drained" into StateAsleep). A
	// wake_mode="fresh" agent resumes one of these rows only when the awake
	// set wakes it for its assigned work — see the resume-tier guard below.
	// sessionInfoByID holds every row by session bead ID, for that check and
	// the in-flight lease below.
	asleepSessionBeadIDs := make(map[string]bool)
	sessionInfoByID := make(map[string]sessionpkg.Info, len(sessionInfos))
	for _, info := range sessionInfos {
		if info.ID != "" {
			sessionInfoByID[info.ID] = info
		}
	}
	for _, sb := range sessionInfos {
		if sb.Closed {
			continue
		}
		if sessionHasProviderTerminalErrorInfo(sb) {
			continue
		}
		template := strings.TrimSpace(normalizedSessionTemplateInfo(sb, cfg))
		if template != "" {
			sessionBeadTemplate[sb.ID] = template
		}
		for _, id := range sessionBeadAssigneeIdentitiesInfo(sb) {
			assigneeToSessionBeadID[id] = sb.ID
		}
		if isNamedSessionInfo(sb) {
			namedSessionBeadIDs[sb.ID] = true
		}
		if sb.State == sessionpkg.StateAsleep {
			asleepSessionBeadIDs[sb.ID] = true
		}
	}

	aliasHeldTemplates := canonicalSingletonAliasHeldTemplates(cfg, sessionInfos)

	var resumeRequests []SessionRequest
	wakeRequestedTemplates := make(map[string]struct{})

	// Resume tier: actionable assigned work beads whose assignee resolves
	// to a non-closed session bead. These sessions must stay alive. A bead's
	// routing does not depend on the agent, so it is resolved once and the
	// beads bucketed by the template they route to, in order (A3).
	routedWork := make(map[string][]int)
	// unparkable are the seats holding work that is not an open pin: never
	// parked, whatever the verdict says.
	unparkable := make(map[string]bool)
	for i, wb := range assignedWorkBeads {
		routedTo := routedToOrLegacyWorkflowTarget(wb)
		if wb.Status != "in_progress" && wb.Status != "open" {
			continue
		}
		assignee := strings.TrimSpace(wb.Assignee)
		if assignee == "" {
			continue
		}
		sessionBeadID := assigneeToSessionBeadID[assignee]
		if routedTo == "" && sessionBeadID != "" {
			routedTo = sessionBeadTemplate[sessionBeadID]
			if routedTo == "" && len(cfg.Agents) == 1 {
				routedTo = cfg.Agents[0].QualifiedName()
			}
		}
		routedTo = normalizeAgentTemplateIdentity(cfg, agentutil.NormalizePoolRouteTarget(cfg, routedTo))
		if sessionBeadID != "" {
			sessionTemplate := strings.TrimSpace(sessionBeadTemplate[sessionBeadID])
			if sessionTemplate != "" && routedTo != "" && !agentTemplateIdentitiesEquivalent(cfg, routedTo, sessionTemplate) {
				continue
			}
		}
		routedWork[routedTo] = append(routedWork[routedTo], i)
		if wb.Status != "open" && sessionBeadID != "" {
			unparkable[sessionBeadID] = true
		}
	}

	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		if agent.Suspended {
			continue
		}
		if !agent.SupportsGenericEphemeralSessions() {
			continue
		}
		template := agent.QualifiedName()

		for _, w := range routedWork[template] {
			wb := assignedWorkBeads[w]
			assignee := strings.TrimSpace(wb.Assignee)
			sessionBeadID := assigneeToSessionBeadID[assignee]
			if sessionBeadID != "" {
				// Named-session beads are materialized by the named-session
				// loop in buildDesiredState, not by the pool path. Skipping
				// here prevents realizePoolDesiredSessions from renaming the
				// canonical named identity to a phantom "{name}-1" pool
				// instance — which would create two desired sessions for the
				// same agent even when max_active_sessions=1.
				if namedSessionBeadIDs[sessionBeadID] {
					continue
				}
				// A wake_mode="fresh" pool agent must not inherit a stale
				// *asleep* session bead: by configuration it never wants the
				// old session's state back, so resuming that row leaves the
				// pool bound to a session it will not reuse and the assigned
				// work stranded. Plan a clean session bound to the same work
				// instead — the wake-known-identity tier with an empty
				// SessionBeadID, the same shape the closed-session case
				// already uses. A live (non-asleep) session still resumes;
				// agents with unset or wake_mode="resume" are unaffected.
				// (gastownhall/gascity#4849)
				//
				// The clean session is only for an owner nothing else will
				// wake. An asleep owner the awake set wakes for this same work
				// this tick (freshOwnerWokenForAssignedWork) comes back by
				// itself, and the clean session cannot claim the bead (it is
				// assigned to the owner's identity), so it would boot, find
				// no work and drain. Such an owner resumes below instead,
				// which also keeps it in the desired set the awake set acts
				// on.
				if agent.EffectiveWakeMode() == "fresh" && asleepSessionBeadIDs[sessionBeadID] &&
					!freshOwnerWokenForAssignedWork(sessionInfoByID[sessionBeadID], wb, w, ready, decisionTime) {
					// Open work without a store-scoped readiness proof (a
					// blocked continuation step, say) is not demand: a clean
					// session could not claim it and would drain and respawn
					// every tick. Skip before reserving the template's wake
					// slot so a later ready bead can still take it.
					// (gastownhall/gascity#8172)
					if wb.Status == "open" && ready != nil && (w >= len(ready) || !ready[w]) {
						continue
					}
					if _, ok := wakeRequestedTemplates[template]; ok {
						continue
					}
					wakeRequestedTemplates[template] = struct{}{}
					resumeRequests = append(resumeRequests, SessionRequest{
						Template:     template,
						BeadPriority: beadPriorityRank(beadPriority(wb)),
						Tier:         "wake-known-identity",
						// SessionBeadID intentionally empty: the stale asleep
						// bead must not be reused, so realizePoolDesiredSessions
						// plans a clean create.
						WorkBeadID:     wb.ID,
						WorkBeadTitle:  strings.TrimSpace(wb.Title),
						WorkPack:       strings.TrimSpace(wb.Metadata[beadmeta.PackMetadataKey]),
						WorkWorkspace:  strings.TrimSpace(wb.Metadata[beadmeta.PackWorkspaceMetadataKey]),
						BrainParentSID: strings.TrimSpace(wb.Metadata[beadmeta.BrainParentSIDMetadataKey]),
					})
					if trace != nil {
						trace.RecordDecision(TraceSitePoolWakeKnownIdentity, TraceReasonAssignedWork, TraceOutcomeScheduled, template, "", traceRecordPayload{
							"tier":                   "wake-known-identity",
							"work_bead":              wb.ID,
							"skipped_asleep_session": sessionBeadID,
						})
					}
					continue
				}
				resumeRequests = append(resumeRequests, SessionRequest{
					Template:           template,
					BeadPriority:       beadPriorityRank(beadPriority(wb)),
					Tier:               "resume",
					SessionBeadID:      sessionBeadID,
					WorkBeadID:         wb.ID,
					WorkBeadTitle:      strings.TrimSpace(wb.Title),
					WorkPack:           strings.TrimSpace(wb.Metadata[beadmeta.PackMetadataKey]),
					WorkWorkspace:      strings.TrimSpace(wb.Metadata[beadmeta.PackWorkspaceMetadataKey]),
					BrainParentSID:     strings.TrimSpace(wb.Metadata[beadmeta.BrainParentSIDMetadataKey]),
					Parked:             parked.parked(sessionBeadID) && !unparkable[sessionBeadID],
					ParkedContinuation: parked.continues(sessionBeadID) && !unparkable[sessionBeadID],
				})
				continue
			}
			if isConfiguredNamedSessionIdentity(cfg, assignee) {
				// A configured named session's own bare identity never
				// generates pool demand — namedWorkReady recovers it
				// instead (ga-i1d0tr Candidate B). Mirrors the resume
				// tier's namedSessionBeadIDs skip above, extended to the
				// case where no live session bead resolves the assignee
				// at all.
				continue
			}
			if !agentTemplateIdentitiesEquivalent(cfg, assignee, template) || !isKnownPoolTemplate(assignee, cfg) {
				// Assignee set but session closed/unknown and not a configured
				// pool template — orphaned work, not our job to respawn. The
				// identity-equivalence compare keeps work assigned under a
				// legacy bound form of this template eligible for the
				// wake-known-identity tier; the emitted request carries the
				// canonical template.
				continue
			}
			if _, ok := wakeRequestedTemplates[template]; ok {
				continue
			}
			wakeRequestedTemplates[template] = struct{}{}
			resumeRequests = append(resumeRequests, SessionRequest{
				Template:       template,
				BeadPriority:   beadPriorityRank(beadPriority(wb)),
				Tier:           "wake-known-identity",
				WorkBeadID:     wb.ID,
				WorkBeadTitle:  strings.TrimSpace(wb.Title),
				WorkPack:       strings.TrimSpace(wb.Metadata[beadmeta.PackMetadataKey]),
				WorkWorkspace:  strings.TrimSpace(wb.Metadata[beadmeta.PackWorkspaceMetadataKey]),
				BrainParentSID: strings.TrimSpace(wb.Metadata[beadmeta.BrainParentSIDMetadataKey]),
			})
			if trace != nil {
				trace.RecordDecision(TraceSitePoolWakeKnownIdentity, TraceReasonAssignedWork, TraceOutcomeScheduled, template, "", traceRecordPayload{
					"tier":      "wake-known-identity",
					"work_bead": wb.ID,
				})
			}
		}
	}

	limits := newNestedCapLimits(cfg)
	resumeSessionBeadIDs := make(map[string]struct{}, len(resumeRequests))
	for _, req := range resumeRequests {
		if req.SessionBeadID != "" {
			resumeSessionBeadIDs[req.SessionBeadID] = struct{}{}
		}
	}
	// A parked seat's requests stand outside the caps: they are accepted
	// after them, and count toward no limit or floor.
	resumeRequests, parkedRequests := splitParkedRequests(resumeRequests)
	protectedNewRequests, inFlightNewRequests := poolNewDemandRequests(cfg, sessionInfos, resumeSessionBeadIDs, decisionTime)
	var leftDemandCreates map[string][]string
	// A wake-known request has assigned work but no surviving concrete session
	// identity. Freshly completed unassigned pool sessions are valid concrete
	// capacity for that request. Bind them before calculating residual protected
	// demand so wake-known + protection cannot materialize the same capacity
	// twice.
	for i := range resumeRequests {
		req := &resumeRequests[i]
		if req.Tier != "wake-known-identity" || req.SessionBeadID != "" {
			continue
		}
		candidates := protectedNewRequests[req.Template]
		if len(candidates) == 0 {
			continue
		}
		req.SessionBeadID = candidates[0].SessionBeadID
		protectedNewRequests[req.Template] = candidates[1:]
	}
	usage := acceptedNestedCapUsage(limits, resumeRequests)
	floorUsage := acceptedNestedCapUsage(limits, concreteNestedCapRequests(cfg, resumeRequests, protectedNewRequests, inFlightNewRequests))
	floorReservations := newNestedCapFloorReservations(cfg, aliasHeldTemplates, limits, floorUsage)
	allRequests := append([]SessionRequest(nil), resumeRequests...)

	// Merge scale_check demand. In bead-backed reconciliation, scale_check is
	// the authoritative signal for new unassigned demand only; resume requests
	// are calculated independently from assigned work and must not be deducted
	// from that count. Pool-created sessions that have not claimed work yet
	// represent already-spent new demand, so they occupy the first new-demand
	// slots explicitly before anonymous creates are materialized. Freshly
	// completed sessions also establish a short-lived demand floor so a sibling
	// startup is not drained merely because another worker claimed first.
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		if agent.Suspended {
			continue
		}
		template := agent.QualifiedName()
		scaleCount, hasScaleCount := scaleCheckCounts[template]
		protected := protectedNewRequests[template]
		// A pending create whose trigger left demand, with no free demand
		// row to take instead, is not spent demand: drop it before it is
		// counted or carried, and report it so the caller keeps it out of
		// the desired set.
		keptInFlight, leftDemand := splitPendingCreatesLeftDemand(
			inFlightNewRequests[template], protected, scaleCheckDemand[template], scaleCount, scaleCheckDemand != nil,
			func(sessionBeadID string) bool { return pendingCreateStartLaunched(sessionInfoByID[sessionBeadID]) })
		for _, req := range leftDemand {
			if leftDemandCreates == nil {
				leftDemandCreates = make(map[string][]string)
			}
			leftDemandCreates[template] = append(leftDemandCreates[template], req.SessionBeadID)
		}
		if !hasScaleCount && len(protected) == 0 {
			// A template with no demand never becomes a key in
			// scaleCheckCounts, so without this record the skip is silent and
			// a pool that correctly wants zero sessions reads exactly like a
			// pool the controller never evaluated. That ambiguity has already
			// cost days of misdiagnosis; the decision below is the evidence
			// that the template was reached and found idle on purpose.
			if trace != nil {
				trace.RecordDecision(TraceSitePoolDemandCompute, TraceReasonNoDemand, TraceOutcomeSkipped, template, "", traceRecordPayload{
					"scale_check": scaleCount,
					"protected":   len(protected),
					"in_flight":   len(inFlightNewRequests[template]),
				})
			}
			continue
		}
		if _, ok := aliasHeldTemplates[template]; ok {
			continue
		}
		inFlight := keptInFlight
		inFlightFloor := 0
		for _, req := range inFlight {
			if info, ok := sessionInfoByID[req.SessionBeadID]; ok && poolSessionWithinPendingCreateLease(info, cfg, decisionTime) {
				inFlightFloor++
			}
		}
		effectiveDemand := max(scaleCount, len(protected), inFlightFloor)
		newCount := capNewDemandCount(limits, usage, floorReservations, agent, effectiveDemand)
		recordNewDemandCapTrace(trace, template, agent, limits, usage, effectiveDemand, newCount)
		concreteLimit := concreteNestedCapLimit(limits, usage, template, newCount, effectiveDemand, len(protected)+len(inFlight))
		protectedCount := minInt(len(protected), concreteLimit)
		inFlightCount := minInt(len(inFlight), concreteLimit-protectedCount)
		reusedCount := protectedCount + inFlightCount
		selectedConcrete := make([]SessionRequest, 0, reusedCount)
		selectedConcrete = append(selectedConcrete, protected[:protectedCount]...)
		selectedConcrete = append(selectedConcrete, inFlight[:inFlightCount]...)
		demand := scaleCheckDemand[template]
		selectedConcrete, residualWorkBeadIDs := allocateScaleDemandToConcrete(demand, selectedConcrete)
		if scaleCount > 0 && len(protected)+len(inFlight) > 0 && trace != nil {
			trace.RecordDecision(TraceSitePoolInFlightReuse, TraceReasonInFlightReuse, TraceOutcomeAccepted, template, "", traceRecordPayload{
				"scale_check":   scaleCount,
				"in_flight":     len(inFlight),
				"protected":     len(protected),
				"reused":        reusedCount,
				"anonymous_new": max(0, newCount-reusedCount),
			})
		}
		for _, req := range selectedConcrete {
			allRequests = append(allRequests, req)
			usage.accept(req, limits)
		}
		for j := 0; j < newCount-reusedCount; j++ {
			req := SessionRequest{Template: template, Tier: "new"}
			if len(residualWorkBeadIDs) > j {
				req = requestWithScaleDemandProvenance(req, demand, residualWorkBeadIDs[j])
			}
			allRequests = append(allRequests, req)
			usage.accept(req, limits)
		}
	}

	states := withParkedRequests(applyNestedCaps(cfg, allRequests, aliasHeldTemplates, trace), parkedRequests)
	return withLeftDemandCreates(states, leftDemandCreates)
}

// splitPendingCreatesLeftDemand separates a template's in-flight pending
// creates (poolNewDemandRequests) whose stamped trigger bead left the
// template's demand from those still worth starting.
//
// A pending create is rebuilt every tick from the trigger stamped on it at
// session creation. When that bead has since been claimed, closed or
// rerouted, the create can only boot, find nothing to claim and drain. It
// stays worth starting while a free demand row is left for it: the
// allocator then rebinds it to that row (allocateScaleDemandToConcrete),
// which this split mirrors. Concrete requests are matched to demand in
// order, protected first, and each unmatched one takes the next free row;
// an in-flight create whose trigger is outside the demand and that finds no
// free row is returned in left. A create with no stamped trigger is always
// kept, and so is a create already launched: the v2 allocator's stand-in for
// a submitted create (standInPrefix), whose reservation keeps the demand
// floor until its own row shows, and a create whose start has launched
// (launched, by session bead ID: pendingCreateStartLaunched). Nothing here
// can stop that start, and once it runs its agent may claim the trigger
// itself while the row still says creating; dropping it then would orphan
// a live session holding its work.
//
// The split judges only demand it can read whole: demandProbed (the
// default scale probe ran this pass), not NameOnly, and naming exactly
// scaleCount rows. A custom count the probe does not enumerate keeps every
// create, as before.
func splitPendingCreatesLeftDemand(inFlight, protected []SessionRequest, demand scaleCheckDemand, scaleCount int, demandProbed bool, launched func(sessionBeadID string) bool) (kept, left []SessionRequest) {
	if !demandProbed || demand.NameOnly || len(inFlight) == 0 {
		return inFlight, nil
	}
	// Every trigger still demanded (or blank, or an already-launched create)
	// keeps every create whatever the free rows: answer without allocating.
	if !slices.ContainsFunc(inFlight, func(req SessionRequest) bool {
		return !pendingCreateAlwaysKept(req, demand.WorkBeadIDs, launched)
	}) {
		return inFlight, nil
	}
	ids, demanded := uniqueScaleDemandIDs(demand)
	if len(ids) != scaleCount {
		return inFlight, nil
	}
	matched := make(map[string]struct{}, len(ids))
	match := func(req SessionRequest) bool {
		id := strings.TrimSpace(req.WorkBeadID)
		if _, ok := demanded[id]; !ok {
			return false
		}
		if _, taken := matched[id]; taken {
			return false
		}
		matched[id] = struct{}{}
		return true
	}
	protectedUnmatched := 0
	for _, req := range protected {
		if !match(req) {
			protectedUnmatched++
		}
	}
	inFlightMatched := make([]bool, len(inFlight))
	for i, req := range inFlight {
		inFlightMatched[i] = match(req)
	}
	free := max(len(ids)-len(matched)-protectedUnmatched, 0)
	for i, req := range inFlight {
		if inFlightMatched[i] {
			kept = append(kept, req)
			continue
		}
		switch {
		case free > 0:
			free--
			kept = append(kept, req)
		case pendingCreateAlwaysKept(req, ids, launched):
			kept = append(kept, req)
		default:
			left = append(left, req)
		}
	}
	return kept, left
}

// pendingCreateAlwaysKept reports whether splitPendingCreatesLeftDemand keeps
// req whatever the free rows: its trigger is blank or still among workBeadIDs,
// or the create is already launched (a submitted create's stand-in, or a
// session whose start launched).
func pendingCreateAlwaysKept(req SessionRequest, workBeadIDs []string, launched func(sessionBeadID string) bool) bool {
	trigger := strings.TrimSpace(req.WorkBeadID)
	if trigger == "" || strings.HasPrefix(req.SessionBeadID, standInPrefix) {
		return true
	}
	if launched != nil && launched(req.SessionBeadID) {
		return true
	}
	return slices.ContainsFunc(workBeadIDs, func(id string) bool { return strings.TrimSpace(id) == trigger })
}

// pendingCreateStartLaunched reports whether a pending create's start has
// already launched: the start stamps last_woke_at (the same mark
// pendingCreateStartInFlightAt times its lease from).
func pendingCreateStartLaunched(info sessionpkg.Info) bool {
	return strings.TrimSpace(info.LastWokeAt) != ""
}

// withLeftDemandCreates records each template's left-demand pending creates
// on its state, adding a request-less state for a template that has none.
func withLeftDemandCreates(states []PoolDesiredState, left map[string][]string) []PoolDesiredState {
	added := false
	for template, ids := range left {
		if len(ids) == 0 {
			continue
		}
		i := slices.IndexFunc(states, func(s PoolDesiredState) bool { return s.Template == template })
		if i < 0 {
			states = append(states, PoolDesiredState{Template: template})
			i = len(states) - 1
			added = true
		}
		states[i].LeftDemandCreates = append(states[i].LeftDemandCreates, ids...)
	}
	if added {
		sort.Slice(states, func(i, j int) bool { return states[i].Template < states[j].Template })
	}
	return states
}

// pendingCreatesLeftDemand is the set, by session bead ID, of the
// LeftDemandCreates of states whose template's demand read was whole. A
// template in partial (pool scale_check partial retention) keeps its pending
// creates: a failed read is not proof the trigger left demand, and the
// session overlay retains them through the partial tick.
func pendingCreatesLeftDemand(states []PoolDesiredState, partial map[string]bool) map[string]bool {
	var out map[string]bool
	for _, state := range states {
		if partial[state.Template] {
			continue
		}
		for _, id := range state.LeftDemandCreates {
			if out == nil {
				out = make(map[string]bool)
			}
			out[id] = true
		}
	}
	return out
}

// freshOwnerWokenForAssignedWork reports whether the awake set
// (computeAwakeSetKeyed's assigned-work pass) wakes owner, an asleep session
// of a wake_mode="fresh" pool agent, for wb, the work bead at index w that is
// assigned to it, once the owner is in the desired set. That pass wakes a
// non-closed session holding in_progress work that is not blocked, or open
// work that is ready; a suspend, a hold, a quarantine or a wait hold
// suppresses the wake.
//
// A drained owner is excluded: the session overlay never revives a drained
// pool seat (classifyOverlaySession), so it is the stranded owner the clean
// wake-known-identity session exists for (gastownhall/gascity#4849). A
// drain-ack that still holds work finalizes as asleep, not drained
// (finalizePatch), and is woken.
//
// ready follows computePoolDesiredStatesParkedAt: nil means the caller
// already supplied actionable work. Anything the pass cannot prove (an
// unparseable or unjudgeable hold, a dependency-only row) answers false,
// which keeps the clean session.
func freshOwnerWokenForAssignedWork(owner sessionpkg.Info, wb beads.Bead, w int, ready []bool, decisionTime time.Time) bool {
	if owner.ID == "" || owner.Closed || owner.DependencyOnly || isDrainedSessionInfo(owner) {
		return false
	}
	// BlocksConsume is the awake set's suppression (a suspend, a wait, a
	// live hold or quarantine) plus an unreadable timer, which the pass
	// cannot judge. With no decision time every set timer counts as live.
	if sessionpkg.DispositionOfInfo(owner).BlocksConsume(decisionTime) {
		return false
	}
	switch wb.Status {
	case "in_progress":
		return wb.IsBlocked == nil || !*wb.IsBlocked
	case "open":
		return ready == nil || (w < len(ready) && ready[w])
	default:
		return false
	}
}

// splitParkedRequests separates a parked seat's requests from the counted
// ones, keeping each side's order.
func splitParkedRequests(requests []SessionRequest) (counted, parked []SessionRequest) {
	for _, req := range requests {
		if req.Parked {
			parked = append(parked, req)
		} else {
			counted = append(counted, req)
		}
	}
	return counted, parked
}

// withParkedRequests adds each parked seat's first request to its template's
// accepted state, one per seat, after the caps: it selects the seat (the
// realize binds it like a resume) without being counted by them.
func withParkedRequests(states []PoolDesiredState, parked []SessionRequest) []PoolDesiredState {
	if len(parked) == 0 {
		return states
	}
	seen := make(map[string]bool, len(parked))
	for _, req := range parked {
		if seen[req.SessionBeadID] {
			continue
		}
		seen[req.SessionBeadID] = true
		i := slices.IndexFunc(states, func(s PoolDesiredState) bool { return s.Template == req.Template })
		if i < 0 {
			states = append(states, PoolDesiredState{Template: req.Template})
			i = len(states) - 1
		}
		states[i].Requests = append(states[i].Requests, req)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].Template < states[j].Template })
	return states
}

func concreteNestedCapRequests(
	cfg *config.City,
	resumeRequests []SessionRequest,
	protectedRequests map[string][]SessionRequest,
	inFlightRequests map[string][]SessionRequest,
) []SessionRequest {
	requests := append([]SessionRequest(nil), resumeRequests...)
	for i := range cfg.Agents {
		template := cfg.Agents[i].QualifiedName()
		requests = append(requests, protectedRequests[template]...)
		requests = append(requests, inFlightRequests[template]...)
	}
	return requests
}

// allocateScaleDemandToConcrete matches concrete reused capacity against scale
// demand by identity, then rebinds unmatched concrete capacity to the earliest
// unclaimed demand. A concrete request carrying B covers B even when demand is
// ordered [A, B]; a stale X (or blank trigger) is rebound to A rather than
// silently consuming A while remaining pointed at X. Surplus concrete capacity
// with no residual demand keeps its prior trigger because its protection floor
// is independent of scale demand.
func allocateScaleDemandToConcrete(demand scaleCheckDemand, concrete []SessionRequest) ([]SessionRequest, []string) {
	allocated := append([]SessionRequest(nil), concrete...)
	uniqueDemand, demandSet := uniqueScaleDemandIDs(demand)

	matched := make(map[string]struct{}, len(allocated))
	unmatchedConcrete := make([]int, 0, len(allocated))
	for i, request := range allocated {
		id := strings.TrimSpace(request.WorkBeadID)
		if _, demanded := demandSet[id]; demanded {
			if _, alreadyMatched := matched[id]; !alreadyMatched {
				matched[id] = struct{}{}
				allocated[i] = requestWithScaleDemandProvenance(request, demand, id)
				continue
			}
		}
		unmatchedConcrete = append(unmatchedConcrete, i)
	}

	remaining := make([]string, 0, len(uniqueDemand)-len(matched))
	for _, id := range uniqueDemand {
		if _, covered := matched[id]; !covered {
			remaining = append(remaining, id)
		}
	}
	rebound := minInt(len(unmatchedConcrete), len(remaining))
	for i := 0; i < rebound; i++ {
		idx := unmatchedConcrete[i]
		allocated[idx] = requestWithScaleDemandProvenance(allocated[idx], demand, remaining[i])
	}
	return allocated, remaining[rebound:]
}

// uniqueScaleDemandIDs returns demand's work bead IDs trimmed, without blanks
// or repeats, in order, with the same IDs as a set.
func uniqueScaleDemandIDs(demand scaleCheckDemand) ([]string, map[string]struct{}) {
	unique := make([]string, 0, len(demand.WorkBeadIDs))
	set := make(map[string]struct{}, len(demand.WorkBeadIDs))
	for _, rawID := range demand.WorkBeadIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if _, seen := set[id]; seen {
			continue
		}
		set[id] = struct{}{}
		unique = append(unique, id)
	}
	return unique, set
}

func requestWithScaleDemandProvenance(request SessionRequest, demand scaleCheckDemand, workBeadID string) SessionRequest {
	workBeadID = strings.TrimSpace(workBeadID)
	request.WorkBeadID = workBeadID
	request.WorkBeadTitle = strings.TrimSpace(demand.Titles[workBeadID])
	request.WorkPack = strings.TrimSpace(demand.Packs[workBeadID])
	request.WorkWorkspace = strings.TrimSpace(demand.Workspaces[workBeadID])
	request.WorkStoreRef = strings.TrimSpace(demand.StoreRefs[workBeadID])
	request.WorkBindingResident = demand.BindingResident[workBeadID]
	request.BrainParentSID = strings.TrimSpace(demand.ParentSIDs[workBeadID])
	// Worktree evidence is per-bead like every field above it. Carrying the
	// previous bead's spec into a rebound request would hand the session a
	// workspace verified for other work.
	request.WorktreeSpec = nil
	request.WorktreeError = ""
	if demand.WorktreeSpecs != nil {
		request.WorktreeSpec = demand.WorktreeSpecs[workBeadID]
	}
	if demand.WorktreeErrors != nil {
		request.WorktreeError = strings.TrimSpace(demand.WorktreeErrors[workBeadID])
	}
	request.NameOnly = demand.NameOnly
	return request
}

// unnamedPoolRequest is request without the work it names, the fields
// requestWithScaleDemandProvenance sets, marked NameRefused: the request a
// warm custom scale_check pool's seat made before its work was named, which
// starts the seat in the pool's own directory and moves a reused seat that is
// not alive there.
func unnamedPoolRequest(request SessionRequest) SessionRequest {
	request.WorkBeadID, request.WorkBeadTitle, request.WorkPack, request.WorkWorkspace = "", "", "", ""
	request.WorkStoreRef, request.WorkBindingResident, request.BrainParentSID = "", false, ""
	request.WorktreeSpec, request.WorktreeError, request.NameOnly = nil, "", false
	request.NameRefused = true
	return request
}

func canonicalSingletonAliasHeldTemplates(cfg *config.City, sessionInfos []sessionpkg.Info) map[string]struct{} {
	held := make(map[string]struct{})
	if cfg == nil {
		return held
	}
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		if agent.Suspended || !agent.UsesCanonicalSingletonPoolIdentity() {
			continue
		}
		template := agent.QualifiedName()
		for _, sb := range sessionInfos {
			// None of these own the canonical alias: a closed or drained named
			// session released it at close via the retire path, a pool-managed bead
			// never held it, and a failed-create bead released it via
			// failedCreateIdentityReleased (names.go). Counting any as a live holder
			// would suppress demand while the alias is actually free, hanging routed
			// work.
			if sb.Closed || isPoolManagedSessionInfo(sb) || isDrainedSessionInfo(sb) || isFailedCreateSessionInfo(sb) {
				continue
			}
			if strings.TrimSpace(sb.Alias) == template {
				held[template] = struct{}{}
				break
			}
			// A named session's Alias holds its own configured identity, not
			// the backing template (build_desired_state.go sets tp.Alias =
			// identity for every named session, e.g. "primary" bound to
			// template "worker"). When identity != template, the Alias check
			// above never matches even though this bead is the singleton
			// slot's sole occupant. Its Template field is always the backing
			// template's qualified name, so use that as the named-session
			// match instead of Alias.
			if isNamedSessionInfo(sb) && strings.TrimSpace(sb.Template) == template {
				held[template] = struct{}{}
				break
			}
		}
	}
	return held
}

func poolNewDemandRequests(
	cfg *config.City,
	sessionInfos []sessionpkg.Info,
	resumeSessionBeadIDs map[string]struct{},
	decisionTime time.Time,
) (map[string][]SessionRequest, map[string][]SessionRequest) {
	protected := make(map[string][]SessionRequest)
	inFlight := make(map[string][]SessionRequest)
	// The rows' indexes in creation order, bucketed by template once: every
	// test but the agent's own is the same for every agent (A3).
	sorted := make([]int, len(sessionInfos))
	for i := range sorted {
		sorted[i] = i
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := &sessionInfos[sorted[i]], &sessionInfos[sorted[j]]
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.ID < b.ID
	})
	byTemplate := make(map[string][]int)
	for _, i := range sorted {
		sb := &sessionInfos[i]
		if sb.ID == "" || sb.Closed {
			continue
		}
		if sessionHasProviderTerminalErrorInfo(*sb) {
			continue
		}
		if _, ok := resumeSessionBeadIDs[sb.ID]; ok {
			continue
		}
		if !isPoolManagedSessionInfo(*sb) {
			continue
		}
		template := normalizedSessionTemplateInfo(*sb, cfg)
		byTemplate[template] = append(byTemplate[template], i)
	}
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		if agent.Suspended || !agent.SupportsGenericEphemeralSessions() {
			continue
		}
		template := agent.QualifiedName()
		for _, row := range byTemplate[template] {
			sb := sessionInfos[row]
			if !isEphemeralSessionInfoForAgent(sb, agent) {
				continue
			}
			req := SessionRequest{
				Template:       template,
				Tier:           "new",
				SessionBeadID:  sb.ID,
				WorkBeadID:     strings.TrimSpace(sb.TriggerBeadID),
				WorkPack:       strings.TrimSpace(sb.Pack),
				WorkWorkspace:  strings.TrimSpace(sb.PackWorkspace),
				WorkStoreRef:   strings.TrimSpace(sb.TriggerBeadStoreRef),
				BrainParentSID: strings.TrimSpace(sb.BrainParentSID),
			}
			if poolSessionEligibleForProtectedDemand(sb, decisionTime) {
				protected[template] = append(protected[template], req)
				continue
			}
			if poolSessionConsumesNewDemandInfo(sb) {
				inFlight[template] = append(inFlight[template], req)
			}
		}
	}
	return protected, inFlight
}

// poolSessionWithinPostCreateProtection reports whether a successfully-created,
// reusable pool session is still in the same grace window used by the
// steady-state sweep. decisionTime is injected by the desired-state build so all
// decisions in a tick share one clock observation. A future marker fails
// closed: the writer and reader share a host clock, so negative age indicates
// corrupt metadata rather than a legitimate grace window.
func poolSessionWithinPostCreateProtection(info sessionpkg.Info, decisionTime time.Time) bool {
	if decisionTime.IsZero() {
		return false
	}
	if info.Closed || isDrainedSessionInfo(info) || isFailedCreateSessionInfo(info) ||
		sessionHasProviderTerminalErrorInfo(info) {
		return false
	}
	state := strings.TrimSpace(info.MetadataState)
	if state != "active" && state != "awake" {
		return false
	}
	if strings.TrimSpace(info.StateReason) != "creation_complete" {
		return false
	}
	creationCompleteAt, ok := parseRFC3339Metadata(info.CreationCompleteAt)
	if !ok {
		return false
	}
	age := decisionTime.Sub(creationCompleteAt)
	return age >= 0 && age < postCreateProtectionTimeout
}

// poolSessionEligibleForProtectedDemand is intentionally narrower than the
// sweep-retention predicate above. A fresh dependency-only or lifecycle-blocked
// session should survive the post-create sweep window, but it is not runnable
// generic capacity and therefore must neither establish a demand floor nor bind
// a wake-known request.
func poolSessionEligibleForProtectedDemand(info sessionpkg.Info, decisionTime time.Time) bool {
	return poolSessionWithinPostCreateProtection(info, decisionTime) &&
		!info.DependencyOnly &&
		strings.TrimSpace(info.WaitHold) == "" &&
		!metadataTimeInFuture(info.HeldUntil, decisionTime) &&
		!metadataTimeInFuture(info.QuarantinedUntil, decisionTime)
}

// poolSessionWithinPendingCreateLease reports whether an in-flight
// pending-create pool session is still within its own lease window and should
// therefore establish a demand floor of its own, mirroring the protected-
// session floor above. decisionTime is injected the same way as
// poolSessionWithinPostCreateProtection so every decision in a tick shares one
// clock observation; a zero decisionTime fails closed for the same reason.
//
// The lease arithmetic itself is not reimplemented here: it delegates to
// pendingCreateLeaseExpiredForRollbackInfo (session_reconciler.go), the exact
// predicate the reconciler's own rollback path uses, so a bead genuinely stuck
// past its lease is never propped up by this floor — it still rolls back on
// schedule. That function only reasons about beads in a rollback-eligible
// state (start-pending/creating/asleep, via pendingCreateRollbackState) and
// returns false (not expired) for any other state as a no-op default, so the
// state gate is re-checked here first: a pending_create_claim left set on an
// already-stopped or failed-create session is not a live in-flight attempt
// and must not establish a floor, regardless of how recently it was created.
func poolSessionWithinPendingCreateLease(info sessionpkg.Info, cfg *config.City, decisionTime time.Time) bool {
	if decisionTime.IsZero() {
		return false
	}
	if !info.PendingCreateClaim {
		return false
	}
	if !pendingCreateRollbackState(info.MetadataState) {
		return false
	}
	var startupTimeout time.Duration
	if cfg != nil {
		startupTimeout = cfg.Session.StartupTimeoutDuration()
	}
	return !pendingCreateLeaseExpiredForRollbackAt(info, decisionTime, startupTimeout)
}

// poolSessionConsumesNewDemandInfo reports whether a pool session already
// represents spent "new" demand: it holds an active pending_create_claim, or
// its raw state is creating/start-pending. It reads PendingCreateClaim and the
// raw MetadataState. This pure desired-state pass has no reconciler clock:
// creating sessions still represent already-spent new demand; lifecycle code
// owns stale-creating recovery with its clock-aware predicate.
func poolSessionConsumesNewDemandInfo(info sessionpkg.Info) bool {
	if info.PendingCreateClaim {
		return true
	}
	state := strings.TrimSpace(info.MetadataState)
	return state == "creating" || state == string(sessionpkg.StateStartPending)
}

// applyNestedCaps enforces workspace, rig, and agent max_active_sessions caps.
//
// Admission runs in three phases, and the phase order — not BeadPriority — is
// the outer precedence:
//
//  1. Concrete requests (resume-like tier, or any request carrying a
//     SessionBeadID) are admitted first, so among the requests this function
//     is given they outrank *all* new demand regardless of BeadPriority: at a
//     saturated cap a low-priority live session keeps the last slot and a
//     higher-priority new request is rejected. That is deliberate.
//     Reconciliation already owns those sessions, so preempting one to start a
//     new request would trade work in progress for work not yet begun, and no
//     cap this pass enforces is violated by keeping it. The guarantee stops at
//     this function's inputs: computePoolDesiredStatesAt's demand pre-pass
//     selects each template's concrete candidates under newCount (see
//     concreteNestedCapLimit), so a template declared later in cfg.Agents can
//     lose a live session before phase 1 ever sees the request (ga-2c8ll).
//  2. Agent floors reserve capacity out of what phase 1 left. When floors
//     exceed a cap, qualified template name order decides which floor receives
//     the scarce capacity; rejected floor traces identify the loser.
//  3. Demand not consumed by phase 1 or 2 competes by BeadPriority. Priority is
//     therefore the precedence *within* new demand, not across phases.
//
// TestApplyNestedCaps_NoFloorsPreservesDemandPriority pins both regimes.
func applyNestedCaps(cfg *config.City, requests []SessionRequest, aliasHeldTemplates map[string]struct{}, trace *sessionReconcilerTraceCycle) []PoolDesiredState {
	// Order the phase-3 priority walk: priority DESC, resume tier first within
	// same priority. Phase 1 walks this same slice but does not honor the order
	// as an admission ranking against new demand — it admits every concrete
	// request that fits — so this sort does not decide concrete-versus-new
	// precedence. Among concrete requests competing for a binding cap the order
	// is still the tiebreaker: the earlier one in this order wins.
	sort.SliceStable(requests, func(i, j int) bool {
		if requests[i].BeadPriority != requests[j].BeadPriority {
			return requests[i].BeadPriority > requests[j].BeadPriority
		}
		// Resume-like tiers before new tier at same priority.
		if requests[i].Tier != requests[j].Tier {
			return isResumeLikeTier(requests[i].Tier) && !isResumeLikeTier(requests[j].Tier)
		}
		return false
	})

	limits := newNestedCapLimits(cfg)
	usage := newNestedCapUsage()
	accepted := make(map[string][]SessionRequest) // template → accepted requests
	consumed := acceptConcreteNestedCapRequests(requests, limits, &usage, accepted, trace)
	reserveNestedCapFloors(cfg, requests, aliasHeldTemplates, limits, &usage, accepted, consumed, trace)

	// Walk demand not already used by a floor, accepting by priority.
	for i, req := range requests {
		if consumed[i] {
			continue
		}
		template := req.Template
		if usage.isDuplicateSessionRequest(req) {
			continue
		}
		if site, reason, payload, rejected := usage.rejection(req, limits); rejected {
			if trace != nil {
				trace.RecordDecision(site, reason, TraceOutcomeRejected, template, "", payload)
			}
			continue
		}

		// Accept.
		accepted[template] = append(accepted[template], req)
		if trace != nil {
			trace.RecordDecision(TraceSitePoolAccept, TraceReasonCap, TraceOutcomeAccepted, template, "", traceRecordPayload{
				"tier": req.Tier,
			})
		}
		usage.accept(req, limits)
	}

	// Build output.
	var result []PoolDesiredState
	for template, reqs := range accepted {
		result = append(result, PoolDesiredState{
			Template: template,
			Requests: reqs,
		})
	}
	// Stable output order.
	sort.Slice(result, func(i, j int) bool {
		return result[i].Template < result[j].Template
	})
	return result
}

// acceptConcreteNestedCapRequests reserves capacity for sessions that already
// exist, are being resumed, or are in flight. Floors may preempt anonymous new
// demand, but must not displace concrete capacity that reconciliation is
// already responsible for preserving.
func acceptConcreteNestedCapRequests(
	requests []SessionRequest,
	limits nestedCapLimits,
	usage *nestedCapUsage,
	accepted map[string][]SessionRequest,
	trace *sessionReconcilerTraceCycle,
) []bool {
	consumed := make([]bool, len(requests))
	for i, request := range requests {
		if !isResumeLikeTier(request.Tier) && request.SessionBeadID == "" {
			continue
		}
		if usage.isDuplicateSessionRequest(request) {
			consumed[i] = true
			continue
		}
		if site, reason, payload, rejected := usage.rejection(request, limits); rejected {
			if trace != nil {
				trace.RecordDecision(site, reason, TraceOutcomeRejected, request.Template, "", payload)
			}
			consumed[i] = true
			continue
		}
		accepted[request.Template] = append(accepted[request.Template], request)
		usage.accept(request, limits)
		consumed[i] = true
	}
	return consumed
}

type nestedCapFloor struct {
	template string
	minimum  int
}

func reserveNestedCapFloors(
	cfg *config.City,
	requests []SessionRequest,
	aliasHeldTemplates map[string]struct{},
	limits nestedCapLimits,
	usage *nestedCapUsage,
	accepted map[string][]SessionRequest,
	consumed []bool,
	trace *sessionReconcilerTraceCycle,
) {
	floors := make([]nestedCapFloor, 0, len(cfg.Agents))
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		template := agent.QualifiedName()
		if agent.Suspended || agent.EffectiveMinActiveSessions() == 0 {
			continue
		}
		if _, held := aliasHeldTemplates[template]; held {
			continue
		}
		floors = append(floors, nestedCapFloor{template: template, minimum: agent.EffectiveMinActiveSessions()})
	}
	sort.Slice(floors, func(i, j int) bool { return floors[i].template < floors[j].template })

	for _, floor := range floors {
		if limits.agentRigUnresolved[floor.template] {
			log.Printf("pool desired state: template %q rig_resolution_error: refusing min_active_sessions floor %d for non-city agent",
				floor.template, floor.minimum)
			if trace != nil {
				trace.RecordDecision(TraceSitePoolRigCap, TraceReasonRigCap, TraceOutcomeRejected, floor.template, "", traceRecordPayload{
					"floor_template":       floor.template,
					"floor_min":            floor.minimum,
					"rig_resolution_error": true,
				})
			}
			continue
		}
		for i, request := range requests {
			if usage.agentCount[floor.template] >= floor.minimum {
				break
			}
			if request.Template != floor.template || consumed[i] {
				continue
			}
			consumed[i] = true
			request.FloorGuarantee = request.Tier == "new"
			if !acceptNestedCapFloor(request, floor, limits, usage, accepted, trace) {
				break
			}
		}
		for usage.agentCount[floor.template] < floor.minimum {
			request := SessionRequest{Template: floor.template, Tier: "new", FloorGuarantee: true}
			if !acceptNestedCapFloor(request, floor, limits, usage, accepted, trace) {
				break
			}
		}
	}
}

func acceptNestedCapFloor(
	request SessionRequest,
	floor nestedCapFloor,
	limits nestedCapLimits,
	usage *nestedCapUsage,
	accepted map[string][]SessionRequest,
	trace *sessionReconcilerTraceCycle,
) bool {
	if usage.isDuplicateSessionRequest(request) {
		return true
	}
	if site, reason, payload, rejected := usage.rejection(request, limits); rejected {
		if trace != nil {
			payload["floor_template"] = floor.template
			payload["floor_min"] = floor.minimum
			trace.RecordDecision(site, reason, TraceOutcomeRejected, floor.template, "", payload)
		}
		return false
	}
	accepted[floor.template] = append(accepted[floor.template], request)
	if trace != nil {
		trace.RecordDecision(TraceSitePoolMinFill, TraceReasonMinFill, TraceOutcomeAccepted, floor.template, "", traceRecordPayload{
			"min":     floor.minimum,
			"current": usage.agentCount[floor.template],
			"tier":    request.Tier,
		})
	}
	usage.accept(request, limits)
	return true
}

type nestedCapLimits struct {
	workspaceMax       int
	rigMax             map[string]int
	agentMax           map[string]int
	agentRig           map[string]string
	agentRigUnresolved map[string]bool
}

type nestedCapUsage struct {
	agentCount      map[string]int
	rigCount        map[string]int
	workspaceCount  int
	seenSessionBead map[string]bool
	requests        []SessionRequest
}

type nestedCapFloorReservations map[string]int

func newNestedCapLimits(cfg *config.City) nestedCapLimits {
	limits := nestedCapLimits{
		workspaceMax:       -1,
		rigMax:             make(map[string]int),
		agentMax:           make(map[string]int),
		agentRig:           make(map[string]string),
		agentRigUnresolved: make(map[string]bool),
	}
	if cfg.Workspace.MaxActiveSessions != nil {
		limits.workspaceMax = *cfg.Workspace.MaxActiveSessions
	}
	for _, rig := range cfg.Rigs {
		if rig.MaxActiveSessions != nil {
			limits.rigMax[rig.Name] = *rig.MaxActiveSessions
		} else {
			limits.rigMax[rig.Name] = -1
		}
	}
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		template := agent.QualifiedName()
		limits.agentRig[template], limits.agentRigUnresolved[template] = nestedCapAgentRigName(agent, cfg.Rigs)
		resolved := agent.ResolvedMaxActiveSessions(cfg)
		if resolved != nil {
			limits.agentMax[template] = *resolved
		} else {
			limits.agentMax[template] = -1
		}
	}
	return limits
}

// nestedCapAgentRigName distinguishes no rig cap ("", false), a resolved rig
// (name, false), and an explicitly rig-scoped agent with no matching rig ("", true).
func nestedCapAgentRigName(agent *config.Agent, rigs []config.Rig) (string, bool) {
	if rigName := agentRigScopeName(agent, rigs); rigName != "" {
		return rigName, false
	}
	if agent == nil {
		return "", false
	}
	scope := strings.TrimSpace(agent.Scope)
	if scope == "city" {
		return "", false
	}
	agentDir := filepath.Clean(strings.TrimSpace(agent.Dir))
	if agentDir == "." {
		return "", scope == "rig"
	}
	for _, rig := range rigs {
		if rig.Path != "" && filepath.Clean(rig.Path) == agentDir {
			return rig.Name, false
		}
	}
	return "", scope == "rig"
}

func newNestedCapUsage() nestedCapUsage {
	return nestedCapUsage{
		agentCount:      make(map[string]int),
		rigCount:        make(map[string]int),
		seenSessionBead: make(map[string]bool),
	}
}

func acceptedNestedCapUsage(limits nestedCapLimits, requests []SessionRequest) nestedCapUsage {
	usage := newNestedCapUsage()
	sorted := append([]SessionRequest(nil), requests...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].BeadPriority != sorted[j].BeadPriority {
			return sorted[i].BeadPriority > sorted[j].BeadPriority
		}
		if sorted[i].Tier != sorted[j].Tier {
			return isResumeLikeTier(sorted[i].Tier) && !isResumeLikeTier(sorted[j].Tier)
		}
		return false
	})
	for _, req := range sorted {
		if usage.canAccept(req, limits) {
			usage.accept(req, limits)
		}
	}
	return usage
}

func newNestedCapFloorReservations(
	cfg *config.City,
	aliasHeldTemplates map[string]struct{},
	limits nestedCapLimits,
	usage nestedCapUsage,
) nestedCapFloorReservations {
	reservations := make(nestedCapFloorReservations)
	floors := make([]nestedCapFloor, 0, len(cfg.Agents))
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		template := agent.QualifiedName()
		if agent.Suspended {
			continue
		}
		if _, held := aliasHeldTemplates[template]; held {
			continue
		}
		minimum := agent.EffectiveMinActiveSessions()
		if agentMax := limits.agentMax[template]; agentMax >= 0 {
			minimum = minInt(minimum, agentMax)
		}
		if minimum > usage.agentCount[template] {
			floors = append(floors, nestedCapFloor{template: template, minimum: minimum})
		}
	}
	sort.Slice(floors, func(i, j int) bool { return floors[i].template < floors[j].template })
	rigReserved := make(map[string]int)
	workspaceReserved := 0
	for _, floor := range floors {
		if limits.agentRigUnresolved[floor.template] {
			continue
		}
		grant := floor.minimum - usage.agentCount[floor.template]
		if rig := limits.agentRig[floor.template]; rig != "" {
			if rigMax := limits.rigMax[rig]; rigMax >= 0 {
				grant = minInt(grant, rigMax-usage.rigCount[rig]-rigReserved[rig])
			}
		}
		if limits.workspaceMax >= 0 {
			grant = minInt(grant, limits.workspaceMax-usage.workspaceCount-workspaceReserved)
		}
		if grant <= 0 {
			continue
		}
		reservations[floor.template] = usage.agentCount[floor.template] + grant
		workspaceReserved += grant
		if rig := limits.agentRig[floor.template]; rig != "" {
			rigReserved[rig] += grant
		}
	}
	return reservations
}

// concreteNestedCapLimit bounds how many already-concrete requests (protected
// plus in-flight) the demand pre-pass selects for a template and charges to the
// shared cap usage. For a normally-capped template newCount already carries
// every applicable bound. capNewDemandCount instead fails closed at 0 for an
// explicitly rig-scoped agent whose rig does not resolve, which must not also
// drop the concrete sessions reconciliation already owns, so the bound is
// rebuilt here from the template's own agent max. Of the three caps, that is
// the one applyNestedCaps still enforces per-template on such a request: the
// rig cap drops out because an unresolved rig contributes no rig counter
// (nestedCapAgentRigName leaves agentRig empty), and the workspace cap is
// shared rather than per-template (see below). Floor reservations are
// deliberately not subtracted — a floor must never displace concrete capacity.
//
// Without the agent-max bound the pre-pass charged usage for concrete requests
// the authoritative applyNestedCaps pass rejects anyway, and because that pass
// can only reject candidates and never mint them, the over-charge permanently
// cost every later template in the cfg.Agents loop that much new-demand
// headroom. The shared workspace max is deliberately still not applied here: it
// would make a live session's survival depend on cfg.Agents order, dropping a
// late template's protected session before applyNestedCaps — whose
// concrete-first phase is the authority on that contest — ever sees it. Leaving
// it out only over-generates concrete candidates for that pass to reject, and
// the workspace over-charge that can remain is inert: once usage reaches the
// workspace cap, later templates have no new-demand headroom either way.
func concreteNestedCapLimit(limits nestedCapLimits, usage nestedCapUsage, template string, newCount, effectiveDemand, concreteCount int) int {
	// The normal path leaves the whole bound to newCount, which is already net
	// of the capacity earlier cfg.Agents templates consumed, so the call site
	// can drop a later-declared template's live session before applyNestedCaps'
	// concrete-first phase — the authority on that contest — ever sees the
	// request. That is base behavior, not a bound introduced here, but it is
	// the asymmetry with the unresolved-rig branch below, which ignores
	// newCount precisely so concrete survives. Making concrete-first hold end
	// to end means hoisting concrete selection out of the per-template loop the
	// way floorUsage already does for floors: a design change, not this bound.
	// Tracked in ga-2c8ll.
	if !limits.agentRigUnresolved[template] {
		return newCount
	}
	limit := minInt(effectiveDemand, concreteCount)
	if agentMax := limits.agentMax[template]; agentMax >= 0 {
		limit = minInt(limit, max(0, agentMax-usage.agentCount[template]))
	}
	return limit
}

func capNewDemandCount(limits nestedCapLimits, usage nestedCapUsage, floors nestedCapFloorReservations, agent *config.Agent, demand int) int {
	if demand <= 0 {
		return 0
	}
	template := agent.QualifiedName()
	if limits.agentRigUnresolved[template] {
		return 0
	}
	remaining := demand
	if agentMax := limits.agentMax[template]; agentMax >= 0 {
		remaining = minInt(remaining, agentMax-usage.agentCount[template])
	}
	if rig := limits.agentRig[template]; rig != "" {
		rigMax, ok := limits.rigMax[rig]
		if !ok {
			rigMax = -1
		}
		if rigMax >= 0 {
			headroom := rigMax - usage.rigCount[rig] - floors.reservedForOthers(usage, template, rig, limits)
			remaining = minInt(remaining, headroom)
		}
	}
	if limits.workspaceMax >= 0 {
		headroom := limits.workspaceMax - usage.workspaceCount - floors.reservedForOthers(usage, template, "", limits)
		remaining = minInt(remaining, headroom)
	}
	if remaining < 0 {
		return 0
	}
	return remaining
}

func (r nestedCapFloorReservations) reservedForOthers(usage nestedCapUsage, template, rig string, limits nestedCapLimits) int {
	reserved := 0
	for floorTemplate, minimum := range r {
		if floorTemplate == template || (rig != "" && limits.agentRig[floorTemplate] != rig) {
			continue
		}
		if unmet := minimum - usage.agentCount[floorTemplate]; unmet > 0 {
			reserved += unmet
		}
	}
	return reserved
}

func (u nestedCapUsage) canAccept(req SessionRequest, limits nestedCapLimits) bool {
	if u.isDuplicateSessionRequest(req) {
		return false
	}
	_, _, _, rejected := u.rejection(req, limits)
	return !rejected
}

func (u nestedCapUsage) isDuplicateSessionRequest(req SessionRequest) bool {
	return req.SessionBeadID != "" && u.seenSessionBead[req.SessionBeadID]
}

func (u nestedCapUsage) rejection(req SessionRequest, limits nestedCapLimits) (TraceSiteCode, TraceReasonCode, traceRecordPayload, bool) {
	template := req.Template
	if agentMax := limits.agentMax[template]; agentMax >= 0 && u.agentCount[template] >= agentMax {
		return TraceSitePoolAgentCap, TraceReasonAgentCap, traceRecordPayload{
			"agent_max": agentMax,
			"current":   u.agentCount[template],
			"tier":      req.Tier,
		}, true
	}
	rig := limits.agentRig[template]
	if rig != "" {
		rigMax, ok := limits.rigMax[rig]
		if !ok {
			rigMax = -1
		}
		if rigMax >= 0 && u.rigCount[rig] >= rigMax {
			return TraceSitePoolRigCap, TraceReasonRigCap, traceRecordPayload{
				"rig":     rig,
				"rig_max": rigMax,
				"current": u.rigCount[rig],
				"tier":    req.Tier,
			}, true
		}
	}
	if limits.workspaceMax >= 0 && u.workspaceCount >= limits.workspaceMax {
		return TraceSitePoolWorkspaceCap, TraceReasonWorkspaceCap, traceRecordPayload{
			"workspace_max": limits.workspaceMax,
			"current":       u.workspaceCount,
			"tier":          req.Tier,
		}, true
	}
	return "", "", nil, false
}

func (u *nestedCapUsage) accept(req SessionRequest, limits nestedCapLimits) {
	u.agentCount[req.Template]++
	if rig := limits.agentRig[req.Template]; rig != "" {
		u.rigCount[rig]++
	}
	u.workspaceCount++
	if req.SessionBeadID != "" {
		u.seenSessionBead[req.SessionBeadID] = true
	}
	u.requests = append(u.requests, req)
}

func recordNewDemandCapTrace(
	trace *sessionReconcilerTraceCycle,
	template string,
	agent *config.Agent,
	limits nestedCapLimits,
	usage nestedCapUsage,
	scaleCount int,
	newCount int,
) {
	if scaleCount <= 0 || newCount >= scaleCount {
		return
	}
	if limits.agentRigUnresolved[template] {
		log.Printf("pool desired state: template %q rig_resolution_error: refusing %d new session(s) for non-city agent scope=%q dir=%q",
			template, scaleCount-newCount, strings.TrimSpace(agent.Scope), strings.TrimSpace(agent.Dir))
		if trace != nil {
			trace.RecordDecision(TraceSitePoolNewDemandCap, TraceReasonRigCap, TraceOutcomeRejected, template, "", traceRecordPayload{
				"scale_check":          scaleCount,
				"accepted_new":         newCount,
				"blocked_new":          scaleCount - newCount,
				"current":              usage.agentCount[template],
				"max":                  0,
				"blocking_sessions":    []string{},
				"blocking_work_beads":  []string{},
				"active_capacity_kind": "rig_resolution_error",
				"rig_resolution_error": true,
			})
		}
		return
	}
	if trace == nil {
		return
	}
	site, reason, capMax, current, blockers := newDemandBlockingScope(template, agent, limits, usage, newCount)
	if site == "" {
		return
	}
	blockingSessions := make([]string, 0, len(blockers))
	blockingWork := make([]string, 0, len(blockers))
	for _, req := range blockers {
		if req.SessionBeadID != "" {
			blockingSessions = append(blockingSessions, req.SessionBeadID)
		}
		if req.WorkBeadID != "" {
			blockingWork = append(blockingWork, req.WorkBeadID)
		}
	}
	trace.RecordDecision(site, reason, TraceOutcomeRejected, template, "", traceRecordPayload{
		"scale_check":          scaleCount,
		"accepted_new":         newCount,
		"blocked_new":          scaleCount - newCount,
		"current":              current,
		"max":                  capMax,
		"blocking_sessions":    blockingSessions,
		"blocking_work_beads":  blockingWork,
		"active_capacity_kind": string(reason),
	})
}

func newDemandBlockingScope(
	template string,
	agent *config.Agent,
	limits nestedCapLimits,
	usage nestedCapUsage,
	newCount int,
) (TraceSiteCode, TraceReasonCode, int, int, []SessionRequest) {
	if agentMax := limits.agentMax[template]; agentMax >= 0 && agentMax-usage.agentCount[template] <= newCount {
		return TraceSitePoolNewDemandCap, TraceReasonAgentCap, agentMax, usage.agentCount[template], filterCapBlockers(usage.requests, func(req SessionRequest) bool {
			return req.Template == template
		})
	}
	if agent != nil {
		if rig := limits.agentRig[template]; rig != "" {
			rigMax, ok := limits.rigMax[rig]
			if !ok {
				rigMax = -1
			}
			if rigMax >= 0 && rigMax-usage.rigCount[rig] <= newCount {
				return TraceSitePoolNewDemandCap, TraceReasonRigCap, rigMax, usage.rigCount[rig], filterCapBlockers(usage.requests, func(req SessionRequest) bool {
					return limits.agentRig[req.Template] == rig
				})
			}
		}
	}
	if limits.workspaceMax >= 0 && limits.workspaceMax-usage.workspaceCount <= newCount {
		return TraceSitePoolNewDemandCap, TraceReasonWorkspaceCap, limits.workspaceMax, usage.workspaceCount, usage.requests
	}
	return "", "", 0, 0, nil
}

func filterCapBlockers(requests []SessionRequest, keep func(SessionRequest) bool) []SessionRequest {
	out := make([]SessionRequest, 0, len(requests))
	for _, req := range requests {
		if keep(req) {
			out = append(out, req)
		}
	}
	return out
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func isKnownPoolTemplate(assignee string, cfg *config.City) bool {
	assignee = strings.TrimSpace(assignee)
	if assignee == "" || cfg == nil {
		return false
	}
	for i := range cfg.Agents {
		agent := &cfg.Agents[i]
		if agent.Suspended || !agent.SupportsGenericEphemeralSessions() {
			continue
		}
		if agentTemplateIdentitiesEquivalent(cfg, assignee, agent.QualifiedName()) {
			return true
		}
	}
	return false
}

func isResumeLikeTier(tier string) bool {
	return tier == "resume" || tier == "wake-known-identity"
}

// isConfiguredNamedSessionIdentity reports whether assignee names a
// configured [[named_session]]'s own identity — checked structurally via
// cfg.NamedSessions, with no live-session/store lookup, so it holds even
// when the named session has no live session bead at all. A named session
// whose backing agent is suspended is excluded: the named-session tier
// never claims work for a suspended agent (mirrors the namedSpecs filter in
// build_desired_state.go), so exempting it here too would orphan the bead
// with neither side picking it up.
func isConfiguredNamedSessionIdentity(cfg *config.City, assignee string) bool {
	assignee = strings.TrimSpace(assignee)
	if assignee == "" || cfg == nil {
		return false
	}
	spec, ok := findNamedSessionSpec(cfg, "", assignee)
	if !ok || spec.Agent == nil {
		return false
	}
	return !spec.Agent.Suspended
}
