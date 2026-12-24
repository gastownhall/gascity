package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/sling"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// sessionBeadAssigneeIdentities returns every identifier under which a work
// bead could be assigned to this session: the session bead ID, session_name,
// configured_named_identity, current alias, and any prior aliases preserved
// in alias_history. Pool polecat aliases (e.g. "nux") are first-class
// assignment identities, so leaving them out of orphan-detection causes
// in-progress work to be reset under a live owner — see the
// SkipsLiveSessionAssignedByAlias regression tests.
func sessionBeadAssigneeIdentities(sb beads.Bead) []string {
	identities := make([]string, 0, 5)
	if id := strings.TrimSpace(sb.ID); id != "" {
		identities = append(identities, id)
	}
	if sn := strings.TrimSpace(sb.Metadata["session_name"]); sn != "" {
		identities = append(identities, sn)
	}
	if ni := strings.TrimSpace(sb.Metadata["configured_named_identity"]); ni != "" {
		identities = append(identities, ni)
	}
	if al := strings.TrimSpace(sb.Metadata["alias"]); al != "" {
		identities = append(identities, al)
	}
	for _, prior := range session.AliasHistory(sb.Metadata) {
		if prior = strings.TrimSpace(prior); prior != "" {
			identities = append(identities, prior)
		}
	}
	return identities
}

// sessionBeadAssigneeIdentitiesInfo is the session.Info mirror of
// sessionBeadAssigneeIdentities. It reads the RAW session_name
// (Info.SessionNameMetadata) and the pre-normalized Info.AliasHistory. The body
// is the confined session.AssigneeIdentities codec; the bead-form peer above
// stays inline to avoid a per-iteration Info projection in the hot reconciler
// loops (the classifier-equivalence oracle guards their agreement).
func sessionBeadAssigneeIdentitiesInfo(i session.Info) []string {
	return session.AssigneeIdentities(i)
}

// sessionBeadAssigneeIdentitiesForConfigInfo is sessionBeadAssigneeIdentitiesInfo
// plus the one form a session row's own metadata cannot carry: its named
// session's runtime name when a requalification renamed the row in place and
// it kept the bare form's runtime name (requalifiedSpecRuntimeNameInfo). A
// claim under that name is the renamed row's, as it is a born-qualified row's
// by its session_name.
func sessionBeadAssigneeIdentitiesForConfigInfo(i session.Info, cfg *config.City) []string {
	identities := sessionBeadAssigneeIdentitiesInfo(i)
	if name := requalifiedSpecRuntimeNameInfo(i, cfg, config.EffectiveCityName(cfg, "")); name != "" {
		identities = append(identities, name)
	}
	return identities
}

type releasedPoolAssignment struct {
	ID    string
	Index int
}

// PoolSessionName derives the bead-ID-scoped runtime session name for a pool
// worker session. Format: {basename(template)}-{beadID} (e.g., "claude-mc-xyz").
//
// It is the runtime name for every unaliased pool session bead (the planner's
// createPoolSessionBeadWithIdentifiers and the sync lane in session_beads.go),
// so a live runtime resolves straight back to its bead. Because a failed create
// is retried under a NEW bead and therefore a new name, the ga-vcjr9 box leak
// is closed by ordering rather than by name reuse: releaseRowOwnedRuntime
// tears the failed attempt's runtime down before its row may close, and
// ensurePoolIdentityNotHeldByOpenRow refuses a successor while that row is open.
func PoolSessionName(template, beadID string) string {
	base := path.Base(template)
	return agent.SanitizeQualifiedNameForSession(base) + "-" + beadID
}

// poolIdentitySessionName returns the tmux-safe encoding of a pool instance's
// resolved identity — the qualified instance name the planner derives from
// config and slot. It is a pure function of the identity, so every create
// attempt for the same slot yields the same value.
//
// For unaliased pools it is NOT the runtime name (that is PoolSessionName,
// bead-ID scoped); it is the slot's identity lease and lock identifier
// (derivePoolSessionIdentifiers, ensurePoolIdentityNotHeldByOpenRow) and the
// base of the startup-health episode key (startupHealthEpisodeKey). tmux_alias
// pools and named sessions still use identity-derived runtime names.
func poolIdentitySessionName(identity, template string) string {
	base := strings.TrimSpace(identity)
	if base == "" {
		base = targetBasename(template)
	}
	if base == "" {
		base = "pool"
	}
	return boundSessionNameLength(agent.SanitizeQualifiedNameForSession(base))
}

// boundSessionNameLength keeps a derived name inside the explicit-name length
// limit without giving up identity stability: the shortened form carries a
// digest of the full name, so identities sharing a long prefix stay distinct
// and each identity always shortens to the same result.
func boundSessionNameLength(name string) string {
	if len(name) <= session.MaxExplicitSessionNameLen {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	suffix := "-" + hex.EncodeToString(sum[:])[:10]
	return name[:session.MaxExplicitSessionNameLen-len(suffix)] + suffix
}

// gcSweepSessionBeadsAt closes open session beads that have no remaining
// open/in-progress work beads on sw's legs, stamping its closes at now. The
// guard (closeSeat's closeAllowed) reads sw, never a pre-close tick
// snapshot of the caller's. Candidates arrive as the typed session.Info
// projection; the close is a session-class op routed through the session
// front door. Returns the IDs of session beads that were closed.
func gcSweepSessionBeadsAt(store beads.Store, sw *SeatWork, sessionInfos []session.Info, now time.Time) []string {
	var closed []string
	for _, info := range sessionInfos {
		if info.Closed {
			continue
		}
		if !closeSeat(store, sw, info, closeWhy{reason: "gc_swept", gate: closeFreeSlot}, now.UTC(), nil) {
			continue
		}
		closed = append(closed, info.ID)
	}
	return closed
}

// releaseOrphanedPoolAssignmentsWhenSnapshotsComplete skips orphan release
// unless both the assigned-work and open-session snapshots are complete.
func releaseOrphanedPoolAssignmentsWhenSnapshotsComplete(
	store beads.Store,
	sessionStore beads.SessionStore,
	cfg *config.City,
	cityPath string,
	openSessionInfos []session.Info,
	result DesiredStateResult,
	rigStores map[string]beads.Store,
	protectedWakeWork map[storeScopedBeadKey]struct{},
	recordPhase func(TraceSiteCode, string, time.Time, map[string]any),
	keeps *deadAssigneeKeepLog,
) []releasedPoolAssignment {
	// Partial input snapshots can make active work look orphaned for this
	// tick only: missing work affects drain decisions, and missing sessions
	// affects assigned-work orphan release.
	if result.snapshotQueryPartial() {
		return nil
	}
	return releaseOrphanedPoolAssignments(store, sessionStore, cfg, cityPath, openSessionInfos, result.AssignedWorkBeads, result.AssignedWorkStores, result.AssignedWorkStoreRefs, rigStores, protectedWakeWork, recordPhase, keeps)
}

// protectedWakeWorkKeys indexes the wake-candidate slice by store ref + bead ID
// for the release arm's retain check. The release pass runs BEFORE the wake arm
// inside one reconcile tick, over the same pre-tick session snapshot; work the
// wake arm is about to act on must not be judged orphaned by the arm that ran
// first (retain rather than reap). Without this, a release in the
// snapshot-staleness window also removes the work from the tick's wake demand,
// the session reconciler then retires the now-workless slot it just created,
// and the reopened work re-creates demand next tick — a wake/release/retire
// treadmill (observed live 12x on one identity).
//
// AssignedWorkBeads can carry the same bead ID from independent city and rig
// stores (storeScopedBeadKey), so a plain-ID key would let a wake candidate in
// one store shield a genuinely orphaned same-ID bead in another.
// wakeCandidateStoreRefs is the second return of
// filterAssignedWorkBeadsForSessionWake and is index-aligned with
// wakeCandidates; an empty refs slice means the caller had no refs either, and
// both sides then key under "".
func protectedWakeWorkKeys(wakeCandidates []beads.Bead, wakeCandidateStoreRefs []string) map[storeScopedBeadKey]struct{} {
	if len(wakeCandidates) == 0 {
		return nil
	}
	scoped := len(wakeCandidateStoreRefs) == len(wakeCandidates)
	keys := make(map[storeScopedBeadKey]struct{}, len(wakeCandidates))
	for i, wb := range wakeCandidates {
		id := strings.TrimSpace(wb.ID)
		if id == "" {
			continue
		}
		ref := ""
		if scoped {
			ref = wakeCandidateStoreRefs[i]
		}
		keys[storeScopedBeadKey{StoreRef: ref, ID: id}] = struct{}{}
	}
	return keys
}

// releaseOrphanedPoolAssignments reopens active pool-routed work whose
// assignee no longer maps to any open session bead. This also recovers
// pool-routed work left in_progress with no assignee, which cannot be claimed
// again until it is moved back to open.
//
// store and sessionStore are deliberately separate parameters because the two
// reads here are different storage classes: sessionStore backs the
// liveOpenSessionAssignmentExists liveness check (session class), while store
// is only the work-class fallback owner for storeForPoolAssignment. On a city
// whose [storage.classes] relocates sessions away from the work store, passing
// the work store for both makes the liveness query run against a store that
// serves zero session beads — an empty-success List that reads as "assignee is
// dead" and releases live work every tick (ga-g3pf0). They are the same store
// value on a single-store city.
func releaseOrphanedPoolAssignments(
	store beads.Store,
	sessionStore beads.SessionStore,
	cfg *config.City,
	cityPath string,
	openSessionInfos []session.Info,
	assignedWorkBeads []beads.Bead,
	assignedWorkStores []beads.Store,
	assignedWorkStoreRefs []string,
	rigStores map[string]beads.Store,
	protectedWakeWork map[storeScopedBeadKey]struct{},
	recordPhase func(TraceSiteCode, string, time.Time, map[string]any),
	keepLog *deadAssigneeKeepLog, // nil: log every keep
) []releasedPoolAssignment {
	if store == nil || cfg == nil || len(assignedWorkBeads) == 0 {
		return nil
	}
	// A missing session store must not read as "every assignee is dead":
	// liveOpenSessionAssignmentExists returns false for a nil store, and false
	// means release. Fall back to the work store, which is what the session
	// class resolves to on a single-store city anyway.
	//
	// sessionsRaw is the same store as a raw handle, read once here for the
	// route-away owner-store identity check below (sr-wz8.3).
	sessionsRaw := sessionStore.Store
	if sessionsRaw == nil {
		sessionsRaw = store
		sessionStore = beads.SessionStore{Store: store}
	}
	storeAware := len(assignedWorkStores) > 0
	if storeAware && len(assignedWorkStores) != len(assignedWorkBeads) {
		log.Printf("releaseOrphanedPoolAssignments: assigned work/store length mismatch: work=%d stores=%d", len(assignedWorkBeads), len(assignedWorkStores))
	}
	storeRefAware := len(assignedWorkStoreRefs) == len(assignedWorkBeads)
	if len(assignedWorkStoreRefs) > 0 && !storeRefAware {
		log.Printf("releaseOrphanedPoolAssignments: assigned work/store-ref length mismatch: work=%d storeRefs=%d", len(assignedWorkBeads), len(assignedWorkStoreRefs))
	}

	// The live gc:session listing inside liveOpenSessionAssignmentExists carries
	// no assignee filter — it lists every session bead in the store and compares
	// identities in Go — so its answer depends only on (store, assignee), and it
	// cannot change while this sweep runs: the sweep writes WORK beads, never
	// session beads. Memoize it per store so the cost is O(distinct assignees)
	// live round-trips instead of O(assigned work beads).
	//
	// MEASURED on gc-management 2026-09-05 (ga-451jnv): 68-69 assigned work beads
	// across 18 distinct assignees re-issued this listing once per bead per store,
	// costing 645-725s per reconcile tick against a 30s patrol interval — and
	// releasing 0 beads on every one of those ticks. buildDesiredState runs once
	// per tick, so that phase alone bounded on-demand named-session wake latency
	// at ~14 minutes.
	sessionStoreLiveAssignee := make(map[string]bool, len(assignedWorkBeads))
	ownerStoreLiveAssignee := make(map[string]bool, len(assignedWorkBeads))
	sweepStart := time.Now()
	var probeElapsed time.Duration
	memoizedProbeCount := 0
	fallbackProbeCount := 0

	openIdentifiers := makeOpenSessionStoreRefIndex(cityPath, cfg, store, openSessionInfos, storeRefAware)
	legacyOpenIdentifiers := make(map[string]struct{}, len(openSessionInfos)*5)
	for _, info := range openSessionInfos {
		if info.Closed {
			continue
		}
		for _, id := range sessionBeadAssigneeIdentitiesForConfigInfo(info, cfg) {
			legacyOpenIdentifiers[id] = struct{}{}
		}
	}

	var currentBeadClaimRefs []string
	if storeRefAware {
		currentBeadClaimRefs = assignedWorkClaimRefs(cityPath, cfg, store)
	}
	currentBeads := makeCurrentBeadReporters(cityPath, cfg, currentBeadClaimRefs, openSessionInfos, storeRefAware)
	currentBeadKeepCount := 0

	var released []releasedPoolAssignment
	// The binding a root attached to a claim may be poured into, for the
	// workflow-held keep: resolved once per sweep, and only for a claim the
	// keep probes.
	graph := onceGraph(func() beads.GraphStore { return cliGraphStore(store, cfg, cityPath) })
	claimGate := newForeignClaimGate(cfg, sessionStore)
	defer claimGate.log()
	for i, wb := range assignedWorkBeads {
		if wb.Status != "open" && wb.Status != "in_progress" {
			continue
		}
		// Deferred open work is parked, not abandoned. The live verification
		// below lists only rows bd serves as open, so it would drop this bead
		// anyway; skipping it here spends no read on the way to that answer,
		// where verifying it costs a live list per candidate per tick. Only this
		// sweep skips: releaseConfirmedOrphanSessionWork still puts a deferred
		// claim through the live check (see its comment).
		if isDeferredOpenWork(wb, sweepStart) {
			continue
		}
		// A bead carrying bd's human label waits on a person. Route-scoped
		// dispatch serves it to no worker (config.PoolDemandServeRulesForQuery),
		// so no pool lane takes it back, and its holder may be a person, whom
		// no session answers to: a missing session is no evidence that the
		// claim is dead. Releasing it would only wipe the claim.
		if beadmeta.HasHumanLabel(wb.Labels) {
			continue
		}
		workStoreRef := ""
		if storeRefAware {
			workStoreRef = assignedWorkStoreRefs[i]
		}
		// Retain work the same tick's wake arm is about to act on: the release
		// pass runs first over a pre-tick snapshot in which a replacement
		// session bead may not exist yet, and releasing here both drops a live
		// claim and starves the wake demand that would have protected the slot.
		// Uncertainty about session materialization is not permission to reopen
		// work (retain rather than reap, gc-ft31x).
		if _, ok := protectedWakeWork[storeScopedBeadKey{StoreRef: workStoreRef, ID: wb.ID}]; ok {
			continue
		}
		assignee := strings.TrimSpace(wb.Assignee)
		if assignee == "" && wb.Status == "in_progress" && isCanonicalWorkflowRoot(wb) {
			continue
		}
		// A forced replacement's fence names no session, so no session answers
		// to it, but it is no dead pool assignee either: it holds a superseded
		// workflow's step until the replacement closes it or its rollback
		// releases it, and a rollback that could not restore what it closed
		// leaves it on purpose (sling.IsWorkflowReplacementFence).
		if sling.IsWorkflowReplacementFence(assignee) {
			keepLog.log(wb.ID, assignee, keptReplacementFence)
			continue
		}
		// A graph-launched input carries no gc.routed_to; the route a
		// workflow-held keep stamped on it is the one this sweep serves it by
		// once its seat has closed (takenOverRunTarget).
		template := firstNonEmpty(routedToOrLegacyWorkflowTarget(wb), takenOverRunTarget(wb))
		if template == "" {
			continue
		}
		agentCfg := findAgentByTemplate(cfg, template)
		if agentCfg == nil || !agentCfg.SupportsGenericEphemeralSessions() {
			continue
		}
		// Resolved before the liveness gates because the graph-resident-session
		// probe below reads the same store; the missing-store report stays where
		// it was, so a bead skipped by a liveness gate never reaches it.
		ownerStore := assignedWorkOwnerStore(cfg, store, rigStores, assignedWorkStores, i, wb)
		if assignee == "" {
			// OUTSIDE the foreign-claim gate by construction: an empty assignee
			// carries no identity to test, so this arm shares the stated
			// residual with bare session names (see the package comment in
			// pool_orphan_foreign_identity.go). The damage class the gate
			// exists for — writing away another city's CLAIM — cannot occur
			// here, since there is no claim identity to strip; what this arm
			// touches is unassigned in_progress routing state only.
			if wb.Status != "in_progress" {
				continue
			}
		} else {
			// A named session's legitimate rig-routed / cross-store claim is
			// preserved unconditionally: releasing it would mint a duplicate backup
			// worker on the same bead (#3453). This guard is deliberately NOT
			// bypassed by the escalation-handoff release below — a genuine
			// route-away to a different agent already fails this guard's template
			// check, so the two are consistent; keeping it first states that
			// decision explicitly.
			if assigneePreservesNamedSessionRoute(cfg, cityPath, template, assignee, workStoreRef, storeRefAware) {
				continue
			}
			// sr-wz8.3: the live-owner gates below PRESERVE a bead a live session
			// legitimately owns (dead-session orphans fall through them naturally
			// and get released). When the bead has been routed AWAY to a different
			// agent than the owning session's own agent (an L1->L2 escalation
			// handoff) AND the gc.routed_at settle window has elapsed, the owning
			// session is the stale source, not the legitimate owner —
			// assigneeRoutedAwayFromOwnAgent detects that (store-ref-aware,
			// settle-gated, over all owners, biased to preserve) and lets the
			// release proceed past them. The live-releasable + detached-probe
			// checks below still gate the actual write. Without this, an escalated
			// bead stays pinned to the live source, starving the target pool of
			// demand until the source session is closed.
			routedAway := assigneeRoutedAwayFromOwnAgent(cfg, cityPath, openSessionInfos, assignee, agentCfg.QualifiedName(), workStoreRef, wb.Metadata[beadmeta.RoutedAtMetadataKey], currentBeadClaimRefs, storeRefAware)
			if assigneeIdentityOwnedByOpenSession(cfg, cityPath, openSessionInfos, legacyOpenIdentifiers, openIdentifiers, agentCfg, routedAway, assignee, template, workStoreRef, storeRefAware) {
				continue
			}
			// A replacement pool session can run work whose claim still names
			// its drained predecessor: it continued the work without
			// re-claiming, so no assignee spelling maps to it (#6362). Its own
			// currently_processing_bead_id is then the only evidence that the
			// work is alive, and holders accepts that evidence only from rows
			// that can be running the work (see currentBeadReporters). The
			// gate only retains: it rewrites neither the claim nor the session
			// row. It runs whether or not the bead is routed away: holders
			// counts only reporters on the routed-to agent, so it never vouches
			// for a stale source session on a different agent, while a
			// target-agent replacement reporting the bead is a real holder the
			// route-away owner scan never sees (it does not answer to the
			// assignee).
			if holders := currentBeads.holders(wb, agentCfg, workStoreRef, storeRefAware); len(holders) > 0 {
				currentBeadKeepCount++
				keepLog.log(wb.ID, assignee, currentBeadKeepReason(holders))
				continue
			}
			if foreignClaimGateKeeps(claimGate, routedAway, assignee, wb.ID, sessionStoreLiveAssignee) {
				continue
			}
			// The sessions binding is not the only ledger that can hold a session
			// bead. Graph-resident run sessions (gcg-session-*) are written into
			// the same store as the work they drive, so on a city whose graph
			// binding is separate from the sessions binding the probe above is
			// structurally blind to every graph-run assignee and releases live
			// claims. A session bead of that shape lives in the work bead's own
			// owner store, so probing that one store after the sessions store
			// misses closes the gap without enumerating every attached store.
			// ownerStore varies per bead, so the memo key must name the store.
			// assignedWorkStoreRefs is the index-aligned ref the caller already
			// uses to scope readiness (storeScopedBeadKey), but it only IDENTIFIES
			// the store when assignedWorkStores is what ownerStore came from: both
			// slices are index-aligned to the same leg, so equal refs mean the same
			// leg. Without that slice assignedWorkOwnerStore falls back to routing
			// each bead through storeForPoolAssignment(wb), and two beads sharing a
			// ref can then resolve to DIFFERENT stores — collapsing them onto one
			// cached answer could release a live holder's claim. Require both, and
			// leave the fallback unmemoized rather than risk that.
			//
			// sr-wz8.3: on a routed-away bead whose owner store IS the sessions
			// store (a plain single-store city), this probe would ask the same
			// store the same live-session question the bypass above skips, and
			// re-find the stale source session — the escalation would deadlock
			// exactly as before. Every session bead it could find there is in the
			// openSessionInfos snapshot assigneeRoutedAwayFromOwnAgent already
			// judged, so skipping it adds no owner the bypass did not evaluate.
			// When the owner store is a DIFFERENT store (a separate graph
			// binding), the probe still runs: a graph-resident session there is
			// absent from that snapshot and may be a different live owner, so it
			// keeps the claim. Foreign-claim protection (claimIsUnobservable) is
			// unaffected either way.
			if ownerStore != nil && (!routedAway || !sameBeadStore(ownerStore, sessionsRaw)) {
				live := false
				probeCallStart := time.Now()
				if storeAware && storeRefAware {
					memoizedProbeCount++
					live = memoizedLiveOpenSessionAssignmentExists(ownerStoreLiveAssignee, workStoreRef+"\x00"+assignee, ownerStore, assignee)
				} else {
					fallbackProbeCount++
					live = liveOpenSessionAssignmentExists(ownerStore, assignee)
				}
				probeElapsed += time.Since(probeCallStart)
				if live {
					continue
				}
			}
		}

		if ownerStore == nil {
			if storeAware {
				log.Printf("releaseOrphanedPoolAssignments: missing owner store for assigned work %q at index %d", wb.ID, i)
			}
			continue
		}
		// The verb's route guard is the one this sweep's pre-filter lacks:
		// an expanded workflow root's run_target is no lane (NEW-5).
		if out := releaseListed([]seatWorkHit{{store: ownerStore, bead: wb}}, releaseOrphan, releaseSeat{}, cfg, ReleaseOpts{Graph: graph}); len(out.Released) == 0 {
			keepLog.log(wb.ID, assignee, out.Why[wb.ID])
			continue
		}
		released = append(released, releasedPoolAssignment{ID: wb.ID, Index: i})
	}
	if recordPhase != nil {
		recordPhase(TraceSiteControllerTickPhase, "bead_reconcile.release_orphaned_pool_assignments.release_sweep", sweepStart, map[string]any{
			"memoized_count":          memoizedProbeCount,
			"fallback_count":          fallbackProbeCount,
			"probe_ms":                probeElapsed.Milliseconds(),
			"current_bead_keep_count": currentBeadKeepCount,
		})
	}
	return released
}

// isDeferredOpenWork reports whether wb is open work the store hides as
// deferred at now: a status-based deferral with no date, or a defer_until still
// in the future. Callers pass a real instant: beads.IsDeferred treats every
// non-nil DeferUntil as future against the zero time. In_progress work is never
// deferred work, whatever stale defer_until it still carries.
func isDeferredOpenWork(wb beads.Bead, now time.Time) bool {
	return wb.Status == "open" && beads.IsDeferred(wb, now)
}

// deadAssigneeKeepLog is the last logged keep reason by bead, so a claim the
// sweep keeps every tick (one its detached probe holds, an unserved route)
// logs once per reason, not per tick. Its owner (the controller, the v2 lane)
// keeps it across ticks; a nil log logs every keep.
type deadAssigneeKeepLog struct {
	mu   sync.Mutex
	last map[string]string
}

// log logs why the dead-assignee sweep kept id, when the reason changed
// since the last log, and reports whether it logged.
func (l *deadAssigneeKeepLog) log(id, assignee, why string) bool {
	if why == "" {
		return false
	}
	if l != nil {
		l.mu.Lock()
		repeat := l.last[id] == why
		if l.last == nil {
			l.last = make(map[string]string)
		}
		l.last[id] = why
		l.mu.Unlock()
		if repeat {
			return false
		}
	}
	log.Printf("releaseOrphanedPoolAssignments: kept %q of dead assignee %q: %s", id, assignee, why)
	return true
}

// releaseConfirmedOrphanSessionWork releases the pool-routed work still held by
// a session the reconciler has confirmed orphaned, so the close guard that
// refuses to close a seat holding work stops being a permanent block.
//
// This is the tie-break for the deadlock in ga-jrnou. An orphaned seat holding
// work is unreachable by every other lane: the close guard refuses while the
// work is assigned, the wake path is blocked because an orphaned base state
// raises BlockerMissingConfig, and releaseOrphanedPoolAssignments skips the work
// because the seat's session bead is still open — liveOpenSessionAssignmentExists
// tests bead status, not runtime liveness. Each lane defers to the others and
// the seat wedges indefinitely.
//
// The caller MUST have confirmed the runtime is observably dead. This function
// deliberately takes no liveness argument and performs no liveness probe: the
// orphan-close site is the only caller precisely because it has already failed
// closed on an unreadable liveness observation. Releasing work from a seat that
// is actually alive is data loss, not recovery (ga-g3pf0).
//
// Every per-bead gate from releaseOrphanedPoolAssignments applies unchanged,
// including the live re-read in liveWorkAssignmentStillReleasable — the tick
// snapshot names candidates but never by itself justifies a release — with two
// exceptions. The first is the deferred-open skip (isDeferredOpenWork), which
// this site does not share: it is a per-tick read saving for the sweep, and
// this tie-break runs once per confirmed orphan, so it keeps the base behavior
// and lets the scoped live verification decide. Where a store's Live "open" is
// raw open (BdStore, and NativeDoltStore since #7809), that verification drops
// a parked claim anyway, and the seat-work gates count it as parked, not work.
// The second is the foreign-claim gate, which this site does not consult: every
// identifier it releases under is read off this city's own orphaned session
// bead or derived from its roster for that bead, so it already carries the
// provenance that gate looks for (see the package comment in
// pool_orphan_foreign_identity.go).
//
// assignedWorkStores is the index-aligned snapshot of the legs the census read
// assignedWorkBeads through, and it is how a binding-resident row is released at
// all: gc.routed_to names a WORK ledger, and on a split city a graph-class step
// no longer lives there, so the routed fallback asks a store that answers "no
// such bead" and the release is silently skipped (ga-b0o6a). An absent slice
// (nil or empty) keeps the routed fallback, so callers that supply nothing are
// unchanged. A non-empty slice of any other length is a DIFFERENT snapshot, not
// a smaller one: in-range beads are still resolved through it, and out-of-range
// beads are skipped entirely rather than routed-fallback resolved. Callers must
// reject a misaligned slice before calling — see reconcileSessionBeads, which
// nils it and logs the mismatch.
//
// graph resolves the binding a root attached to a claim may be poured into,
// for the workflow-held keep (ReleaseOpts.Graph): the reconciler passes its
// legs' (WorkLegs.graphBinding), so a claim a live root in a relocated graph
// store holds is kept here as on the dead-assignee sweep.
func releaseConfirmedOrphanSessionWork(
	cfg *config.City,
	store beads.Store,
	rigStores map[string]beads.Store,
	assignedWorkBeads []beads.Bead,
	assignedWorkStores []beads.Store,
	info session.Info,
	graph func() beads.GraphStore,
) []releasedPoolAssignment {
	if cfg == nil || store == nil || len(assignedWorkBeads) == 0 {
		return nil
	}
	identifiers := make(map[string]struct{}, 5)
	for _, id := range sessionAssignmentIdentifiersForConfigInfo(info, cfg) {
		if id = strings.TrimSpace(id); id != "" {
			identifiers[id] = struct{}{}
		}
	}
	if len(identifiers) == 0 {
		return nil
	}

	var released []releasedPoolAssignment
	seat := releaseSeatOfInfo(info)
	graph = onceGraph(graph)
	for i, wb := range assignedWorkBeads {
		if _, ok := identifiers[strings.TrimSpace(wb.Assignee)]; !ok {
			continue
		}
		ownerStore := assignedWorkOwnerStore(cfg, store, rigStores, assignedWorkStores, i, wb)
		if ownerStore == nil {
			if len(assignedWorkStores) > 0 {
				log.Printf("releaseConfirmedOrphanSessionWork: missing owner store for assigned work %q at index %d", wb.ID, i)
			}
			continue
		}
		if out := releaseListed([]seatWorkHit{{store: ownerStore, bead: wb}}, releaseOrphan, seat, cfg, ReleaseOpts{Graph: graph}); len(out.Released) > 0 {
			released = append(released, releasedPoolAssignment{ID: wb.ID, Index: i})
		}
	}
	return released
}

// assignedWorkOwnerStore resolves the store that owns the assigned work bead at
// index i: the index-aligned snapshot store when the caller supplied one (the
// store-aware form), otherwise the routed/prefix fallback. A nil result means
// the snapshot is misaligned or no store resolves, and the caller must skip the
// bead rather than guess at a store.
func assignedWorkOwnerStore(cfg *config.City, cityStore beads.Store, rigStores map[string]beads.Store, assignedWorkStores []beads.Store, i int, wb beads.Bead) beads.Store {
	if len(assignedWorkStores) > 0 {
		if i >= len(assignedWorkStores) {
			return nil
		}
		return assignedWorkStores[i]
	}
	return storeForPoolAssignment(cfg, cityStore, rigStores, wb)
}

// detachedProbeAllowsOrphanRelease reports whether the orphaned work bead may
// be released and whether its gc.detached probe must then be cleared. Work
// with a probe is released only when the probe attests its runtime dead; a
// probe that observed nothing (error or timeout) holds the work, tick after
// tick, until an observation decides it. The orphan releases, the stranded
// repair and the stranded diagnostic all decide by it, so work held here is
// neither released nor listed stranded. The hold log is rate-throttled per
// bead so a namespace that stays unobservable cannot flood the controller log.
func detachedProbeAllowsOrphanRelease(wb beads.Bead) (bool, bool) {
	spec := strings.TrimSpace(wb.Metadata[detachedProbeMetadataKey])
	if spec == "" {
		// An operator clearing gc.detached ends any hold, so a later hold
		// on this bead logs at once.
		forgetDetachedProbeHold(wb.ID)
		return true, false
	}

	result := probeDetachedWork(context.Background(), spec)
	switch result.Status {
	case detachedProbeAlive:
		forgetDetachedProbeHold(wb.ID)
		log.Printf("detached work %s: holding its claim: detached probe alive: %s", wb.ID, spec)
		return false, false
	case detachedProbeDead:
		forgetDetachedProbeHold(wb.ID)
		log.Printf("detached work %s: detached probe dead: %s", wb.ID, spec)
		return true, true
	default:
		logDetachedProbeHold(wb.ID, "detached work %s: holding its claim: detached probe %s: %s: %v", wb.ID, result.Status, spec, result.Err)
		return false, false
	}
}

func clearDetachedProbeMetadata(store beads.Store, id string) {
	if store == nil || id == "" {
		return
	}
	// The detached-probe metadata contract lives on a WORK bead, so route the
	// clear through the work-assignment front door rather than reaching the WORK
	// store directly. The façade emits the same SetMetadata(id, gc.detached, "")
	// empty-string clear (proven byte-identical by the recording-fake write test).
	wa := workAssignmentForStore(beads.WorkStore{Store: store})
	if err := wa.ClearDetachedProbe(id); err != nil {
		log.Printf("clearing detached probe metadata for %s: %v", id, err)
	}
}

const unresolvedOpenSessionStoreRef = "\x00unresolved"

// crossStoreOpenSessionStoreRef marks an open session whose backing agent is
// cross-store eligible (city-scoped). Such a session federates across every
// store (vp-kvp), so openSessionOwnsWork matches it against any work store-ref.
// The \x00 prefix cannot collide with a real rig name.
const crossStoreOpenSessionStoreRef = "\x00crossstore"

func makeOpenSessionStoreRefIndex(cityPath string, cfg *config.City, leading beads.Store, openSessionInfos []session.Info, storeRefAware bool) map[string]map[string]struct{} {
	index := make(map[string]map[string]struct{}, len(openSessionInfos)*5)
	if !storeRefAware {
		return index
	}
	// A property of the CITY, so it is resolved once rather than per session.
	claimRefs := assignedWorkClaimRefs(cityPath, cfg, leading)
	for _, info := range openSessionInfos {
		if info.Closed {
			continue
		}
		// The caller feeds the typed snapshot (OpenInfos()); read the session
		// through Info for both the store-ref resolution and the assignee
		// identities (WI-5 W4 — the boundary projection this loop used to carry
		// moved to the snapshot's load edge).
		storeRefs := openSessionReachableStoreRefInfo(cityPath, cfg, claimRefs, info)
		for _, id := range sessionBeadAssigneeIdentitiesForConfigInfo(info, cfg) {
			for _, storeRef := range storeRefs {
				addOpenSessionStoreRef(index, id, storeRef)
			}
		}
	}
	return index
}

// currentBeadReporters indexes the open rows whose
// currently_processing_bead_id can be evidence that the bead is running:
// awake ephemeral pool sessions of an agent that resolves, keyed by the bead
// each one reports. The dead-assignee sweep consults it (holders) only after
// every assignee-identity gate has missed.
//
// The pointer is weak evidence. Every writer stamps work whose assignee
// matched the row on that tick, and nothing clears it: it changes only when
// the row is anchored to other assigned work. So a row whose bead was handed
// to another session keeps naming it, and once that session dies the claim
// looks exactly like #6362: an awake row names a bead claimed by a closed row.
// The filters admit the pointer only where #6362 can happen:
//
//   - awake rows only: a row in any other state (asleep, drained, draining,
//     creating, suspended, quarantined) keeps its last pointer without
//     running it;
//   - ephemeral pool sessions only: a named session claims under its alias
//     or configured named identity, which its replacement answers to, so the
//     identity gates already keep the work a replacement continues, and a
//     manual session has no replacement. Both are long-lived, so their stale
//     pointers would hold a handed-off claim indefinitely.
//     isEphemeralSessionInfoForAgent alone does not exclude a legacy manual
//     row (session_origin=ephemeral with no pool marker), so the manual test
//     is isManualSessionInfoForAgent, the pairing poolSlotRetireOwnsSeat uses;
//   - a row whose agent does not resolve counts for nothing, although the
//     identity index lets such a row match every store;
//   - holders adds the per-claim filters: in_progress work, the work's own
//     routed agent, and a store the row reaches.
//
// One case remains, because it cannot be told apart from #6362: an awake pool
// session hands its bead to another session of the same agent, which dies
// holding it. The first session still reports the bead, so while it has no
// assigned work of its own the sweep keeps the dead claim. The keep lasts
// until that session leaves the awake state or is anchored to other work,
// which restamps its pointer
// (TestReleaseOrphanedPoolAssignments_HandedOffPointerKeepsUntilTheRowMovesOn).
// Every keep is logged, once per reason when the caller passes a keep log.
// Only a caller that passes a phase recorder, the legacy controller tick,
// also counts keeps (current_bead_keep_count); under the v2 reconciler and
// gc start the log is the only record.
type currentBeadReporters map[string][]currentBeadReporter

// currentBeadReporter is one row of currentBeadReporters.
type currentBeadReporter struct {
	rowID string
	// agent is the qualified name of the agent the row resolves to.
	agent string
	// storeRefs are the store refs the row reaches
	// (openSessionReachableStoreRefInfo), nil when the sweep is not store-ref
	// aware.
	storeRefs []string
}

// makeCurrentBeadReporters builds currentBeadReporters from the sweep's open
// session snapshot. claimRefs is the city-level assignedWorkClaimRefs answer,
// read only when storeRefAware.
func makeCurrentBeadReporters(cityPath string, cfg *config.City, claimRefs []string, openSessionInfos []session.Info, storeRefAware bool) currentBeadReporters {
	reporters := make(currentBeadReporters)
	for _, info := range openSessionInfos {
		bead := strings.TrimSpace(info.CurrentlyProcessingBeadID)
		if bead == "" || !openSessionInfoIsAwake(info) {
			continue
		}
		agentCfg := sessionAgentConfigInfo(cfg, info)
		if agentCfg == nil || !isEphemeralSessionInfoForAgent(info, agentCfg) || isManualSessionInfoForAgent(info, agentCfg) {
			continue
		}
		reporter := currentBeadReporter{rowID: info.ID, agent: agentCfg.QualifiedName()}
		if storeRefAware {
			reporter.storeRefs = openSessionReachableStoreRefInfo(cityPath, cfg, claimRefs, info)
		}
		reporters[bead] = append(reporters[bead], reporter)
	}
	return reporters
}

// holders returns, sorted, the rows that can be running wb: the rows
// reporting it that belong to agentCfg, the agent wb is routed to, and reach
// workStoreRef, the store the sweep read wb from. A pointer is a bare bead
// ID, so the store test keeps it from vouching for a same-ID bead in a store
// the row cannot reach, and a cross-store row reaches every store, as its
// assignee identities do. Only in_progress work has a holder: a session runs
// work it claimed, and an open bead left on a dead assignee (the #2793
// graph.v2 step shape) is no session's current work.
func (r currentBeadReporters) holders(wb beads.Bead, agentCfg *config.Agent, workStoreRef string, storeRefAware bool) []string {
	if agentCfg == nil || wb.Status != "in_progress" {
		return nil
	}
	agent := agentCfg.QualifiedName()
	var rows []string
	for _, reporter := range r[wb.ID] {
		if reporter.agent != agent {
			continue
		}
		if storeRefAware && !slices.Contains(reporter.storeRefs, crossStoreOpenSessionStoreRef) && !slices.Contains(reporter.storeRefs, workStoreRef) {
			continue
		}
		rows = append(rows, reporter.rowID)
	}
	slices.Sort(rows)
	return rows
}

// keptReplacementFence is the keep-log reason for a claim a forced
// replacement's fence holds (sling.IsWorkflowReplacementFence).
const keptReplacementFence = "a forced workflow replacement's fence, not a session"

// currentBeadKeepReason is the keep-log reason for a claim holders kept. The
// rows arrive sorted, so the reason stays stable across ticks and the
// deduplicating keep log records a long keep once.
func currentBeadKeepReason(holders []string) string {
	return fmt.Sprintf("awake pool session %s reports it as %s", strings.Join(holders, ", "), session.CurrentBeadIDKey)
}

// openSessionInfoIsAwake reports whether a row's lifecycle projects to awake:
// a stored "active" or "awake" state on a row that is not closed.
func openSessionInfoIsAwake(info session.Info) bool {
	return session.ProjectLifecycle(session.LifecycleInputFromInfo(info)).BaseState == session.BaseStateActive
}

func addOpenSessionStoreRef(index map[string]map[string]struct{}, identifier, storeRef string) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return
	}
	refs := index[identifier]
	if refs == nil {
		refs = make(map[string]struct{}, 1)
		index[identifier] = refs
	}
	refs[storeRef] = struct{}{}
}

func openSessionOwnsWork(legacyIdentifiers map[string]struct{}, scopedIdentifiers map[string]map[string]struct{}, assignee, workStoreRef string, storeRefAware bool) bool {
	if !storeRefAware {
		_, ok := legacyIdentifiers[assignee]
		return ok
	}
	refs := scopedIdentifiers[assignee]
	if refs == nil {
		return false
	}
	if _, ok := refs[unresolvedOpenSessionStoreRef]; ok {
		return true
	}
	if _, ok := refs[crossStoreOpenSessionStoreRef]; ok {
		return true
	}
	_, ok := refs[workStoreRef]
	return ok
}

func storeForPoolAssignment(cfg *config.City, cityStore beads.Store, rigStores map[string]beads.Store, wb beads.Bead) beads.Store {
	if cfg == nil || len(rigStores) == 0 {
		return cityStore
	}
	routed := routedToOrLegacyWorkflowTarget(wb)
	if routed != "" {
		if slash := strings.IndexByte(routed, '/'); slash > 0 {
			if store := rigStores[routed[:slash]]; store != nil {
				return store
			}
		}
	}
	idPrefix := sling.BeadPrefixForCity(cfg, wb.ID)
	for _, rig := range cfg.Rigs {
		if strings.EqualFold(idPrefix, rig.EffectivePrefix()) {
			if store := rigStores[rig.Name]; store != nil {
				return store
			}
		}
	}
	return cityStore
}

func isRecoverableUnassignedInProgressPoolWork(cfg *config.City, wb beads.Bead) bool {
	if wb.Status != "in_progress" || strings.TrimSpace(wb.Assignee) != "" {
		return false
	}
	template := routedToOrLegacyWorkflowTarget(wb)
	if template == "" {
		return false
	}
	if isCanonicalWorkflowRoot(wb) {
		return false
	}
	agentCfg := findAgentByTemplate(cfg, template)
	return agentCfg != nil && agentCfg.SupportsGenericEphemeralSessions()
}

func isCanonicalWorkflowRoot(wb beads.Bead) bool {
	return sourceworkflow.IsWorkflowRoot(wb) && legacyWorkflowRunTarget(wb) == ""
}

// releaseOrphanedPoolAssignment clears wb's assignment (assignee -> "",
// status -> open) plus the session-affinity metadata, preferring the store's
// atomic conditional release so a legitimate re-claim landing between the
// orphan staleness check and the release write is never clobbered.
//
// Release order:
//
// First, when conditional_writes resolves a writer and wb carries a revision,
// release assignment and metadata in one UpdateIfMatch guarded by that
// revision. Conflicts are left for a later tick's fresh snapshot.
// Required-but-unavailable capability refuses the release. Otherwise,
// including for snapshots at revision 0 whose live row is not (a store whose
// lists carry no revision, such as BdStore), the legacy paths below apply:
//
//  1. beads.ConditionalAssignmentReleaser.ReleaseIfCurrent when the store
//     offers it for this snapshot shape (in_progress with a non-empty assignee
//     — the verb's contract), the bead carries no active continuation-group
//     routing vector (see beadHasActiveContinuationGroup), AND the release
//     clears no dead gc.detached probe. On BdStore this runs bd's
//     conditional-release verb (`bd update --if-assignee --if-status`); a bd
//     without it answers ErrConditionalReleaseUnsupported and the release
//     falls through to 2.
//  2. Otherwise releasePoolAssignmentWithRecheck: status, assignee and the
//     metadata as one write fenced on the snapshot's (status, assignee), so a
//     claim landing after the snapshot is never clobbered. Because the one
//     write also clears the metadata, it is the correct path for
//     continuation-group beads, whose group is never exposed on an open,
//     unassigned bead, and for a dead gc.detached, which a failed second
//     write would leave on the reopened bead: its next claim would inherit
//     the dead probe, and once that probe's socket is gone, hold for good. A
//     store that cannot fence the write is refused and logged rather than
//     written blind.
func releaseOrphanedPoolAssignment(store beads.Store, wb beads.Bead, clearDetached bool) bool {
	if store == nil || strings.TrimSpace(wb.ID) == "" {
		return false
	}
	update := beads.UpdateOpts{
		Assignee: stringPtr(""),
		Status:   stringPtr("open"),
		Metadata: clearedSessionAffinityMetadata(),
	}
	if clearDetached {
		update.Metadata[detachedProbeMetadataKey] = ""
	}
	if released, handled, err := releaseWorkAssignmentIfRevisionMatches(store, wb, update); handled {
		if err != nil {
			log.Printf("releaseOrphanedPoolAssignments: %v", err)
		}
		return released
	}
	// On the legacy path, ReleaseIfCurrent swaps only status/assignee, so the
	// metadata clear rides a second write. A continuation-group bead and a
	// dead gc.detached bypass it: a group left in that gap is exposed on a
	// claimable bead, and a probe left by a failed second write rides into the
	// next claim. The fenced fallback clears status, assignee, and metadata in
	// one write.
	if !beadHasActiveContinuationGroup(wb) && !clearDetached {
		if released, handled := releasePoolAssignmentIfCurrent(store, wb); handled {
			if !released {
				return false
			}
			clearReleasedPoolAssignmentMetadata(store, wb.ID)
			return true
		}
	}
	return releasePoolAssignmentWithRecheck(store, wb, clearDetached)
}

// beadHasActiveContinuationGroup reports whether wb still advertises the active
// continuation-group routing vector (gc.continuation_group). Such beads must
// skip the two-write CAS release path: ReleaseIfCurrent swaps only
// status/assignee, so the follow-up metadata clear rides a separate write, and
// in that gap the bead is open and unassigned while gc.continuation_group is
// still set. A concurrent `gc hook --claim` can then vacuum the bead (or its
// {root, group} siblings) onto a new session via the stale group —
// preassignHookContinuationGroup / hookListContinuationWithBdStore route on
// gc.continuation_group + gc.root_bead_id. Routing these beads through
// releasePoolAssignmentWithRecheck clears status, assignee, and the affinity
// metadata in a single write, so the group is never visible on a claimable
// bead. gc.session_affinity is an advisory marker no routing path reads (see the
// beadmeta.SessionAffinityMetadataKeys doc), so it needs no such guard and the
// CAS path still clears it. Lift this once bd's native conditional-release verb
// can clear the metadata in the same guarded write (BdStore.ReleaseIfCurrent
// SEAM).
func beadHasActiveContinuationGroup(wb beads.Bead) bool {
	return strings.TrimSpace(wb.Metadata[beadmeta.ContinuationGroupMetadataKey]) != ""
}

// releasePoolAssignmentIfCurrent attempts the store's atomic conditional
// release. handled=false means the store cannot conditionally release this
// snapshot (no ConditionalAssignmentReleaser, ErrConditionalReleaseUnsupported,
// or a snapshot shape outside the verb's contract) and the caller must take
// the fenced fallback. handled=true with released=false means the store
// answered authoritatively and the release must NOT be retried unconditionally.
func releasePoolAssignmentIfCurrent(store beads.Store, wb beads.Bead) (released, handled bool) {
	expectedAssignee := strings.TrimSpace(wb.Assignee)
	// ReleaseIfCurrent's contract covers in_progress assignments only, and bd
	// backends may persist an unassigned bead as SQL NULL rather than '', so
	// open-status strands (issue #2793) and assignee-less in_progress recovery
	// take the fenced fallback.
	if wb.Status != "in_progress" || expectedAssignee == "" {
		return false, false
	}
	releaser, ok := store.(beads.ConditionalAssignmentReleaser)
	if !ok {
		return false, false
	}
	released, err := releaser.ReleaseIfCurrent(wb.ID, expectedAssignee)
	if err != nil {
		if errors.Is(err, beads.ErrConditionalReleaseUnsupported) {
			return false, false
		}
		// The store supports conditional release but this attempt failed
		// (transient backend error). Skip the tick rather than downgrade to an
		// unconditional write that could clobber a concurrent re-claim; the
		// reconciler retries next tick.
		log.Printf("releaseOrphanedPoolAssignments: conditional release failed for %s: %v", wb.ID, err)
		return false, true
	}
	if !released {
		log.Printf("releaseOrphanedPoolAssignments: skipping release for %s: assignment changed since snapshot (re-claimed or transitioned)", wb.ID)
	}
	return released, true
}

// clearReleasedPoolAssignmentMetadata clears session-affinity metadata after a
// successful conditional release. The clear rides a separate metadata-only
// write because ReleaseIfCurrent only swaps status/assignee. A failure here
// does not undo the release: stale affinity keys are overwritten on the next
// assignment. Metadata a failed clear must not leave behind (a continuation
// group, a dead gc.detached) never reaches this write: such releases take
// releasePoolAssignmentWithRecheck.
func clearReleasedPoolAssignmentMetadata(store beads.Store, id string) {
	metadata := clearedSessionAffinityMetadata()
	if err := store.Update(id, beads.UpdateOpts{Metadata: metadata}); err != nil {
		log.Printf("releaseOrphanedPoolAssignments: clearing metadata after releasing %s: %v", id, err)
	}
}

// releasePoolAssignmentWithRecheck is the release for snapshots
// ReleaseIfCurrent cannot take: open-status strands (#2793), assignee-less
// in_progress recovery, continuation-group beads (beadHasActiveContinuationGroup),
// releases that clear a dead gc.detached, and stores without the verb. It
// writes status, assignee and the metadata as ONE write fenced on the
// snapshot's (status, assignee) (releaseAssignmentFenced): bd's guarded update
// on BdStore, otherwise an UpdateIfMatch on a live re-read's revision. A claim
// that lands after the snapshot fails the fence and is kept; the next sweep
// decides again.
//
// A store that can fence neither way (a bd without --if-status/--if-assignee,
// a legacy SQLite layout, the exec store) is refused and logged, never released
// by an unconditional write: a clobbered claim reads back empty and leaves no
// trace. Such a bead stays assigned until the store can fence or, for a release
// that need not be one write, its snapshot fits ReleaseIfCurrent.
func releasePoolAssignmentWithRecheck(store beads.Store, wb beads.Bead, clearDetached bool) bool {
	opts := beads.UpdateOpts{
		Assignee: stringPtr(""),
		Status:   stringPtr("open"),
		Metadata: clearedSessionAffinityMetadata(),
	}
	if clearDetached {
		opts.Metadata[detachedProbeMetadataKey] = ""
	}
	outcome, err := releaseAssignmentFenced(store, wb, opts)
	switch {
	case err != nil:
		log.Printf("releaseOrphanedPoolAssignments: releasing orphaned pool assignment %s: %v", wb.ID, err)
	case outcome == fencedReleaseApplied:
		return true
	case outcome == fencedReleaseChanged:
		log.Printf("releaseOrphanedPoolAssignments: skipping release for %s: assignment changed between staleness check and release write", wb.ID)
	case outcome == fencedReleaseLost:
		log.Printf("releaseOrphanedPoolAssignments: skipping release for %s: the bead changed after the re-read", wb.ID)
	default:
		log.Printf("releaseOrphanedPoolAssignments: refusing to release %s: the store cannot release it conditionally", wb.ID)
	}
	return false
}

func liveOpenSessionAssignmentExists(store beads.Store, assignee string) bool {
	assignee = strings.TrimSpace(assignee)
	if store == nil || assignee == "" {
		return false
	}
	if liveSessionBeadExistsByIdentity(store, assignee) {
		return true
	}
	// NOTE: this call site intentionally keeps a label-only query — not
	// the Type+Label union from session.ListAllSessionBeads. The
	// orphan-release tests (TestReleaseOrphanedPoolAssignments_*) set up
	// city session beads with Type=session but no gc:session label and
	// assert that rig work pointing at a session_name only reachable via
	// the typed bead IS released. Switching this query to the union
	// would surface those typed beads as "live" and cause the work to
	// be skipped instead of released, regressing
	// ReopensRigStoreMissingPoolAssignee and
	// ReleasesRigWorkAssignedToUnreachableOpenSession. The label-loss
	// bug this PR is fixing manifests in the snapshot/list/reconciler
	// paths; orphan release continues to treat the label as the
	// authoritative liveness signal.
	sessions, err := store.List(beads.ListQuery{
		Label: sessionBeadLabel,
		Live:  true,
	})
	if err != nil {
		log.Printf("releaseOrphanedPoolAssignments: live session validation failed for assignee %q: %v", assignee, err)
		return true
	}
	for _, sb := range sessions {
		if sb.Status == "closed" || !isSessionBead(sb) {
			continue
		}
		for _, id := range sessionBeadAssigneeIdentities(sb) {
			if assignee == id {
				return true
			}
		}
	}
	return false
}

// memoizedLiveOpenSessionAssignmentExists caches liveOpenSessionAssignmentExists
// under a caller-supplied key for the duration of one orphan-release sweep.
//
// The underlying probe's expensive arm is an assignee-independent live listing of
// every session bead in the store, so repeating it for each work bead is pure
// redundant I/O against the store the reconciler is already blocked on. The key
// must identify the store as well as the assignee wherever more than one store is
// probed; a caller with no stable store identifier must call the unmemoized form.
func memoizedLiveOpenSessionAssignmentExists(memo map[string]bool, key string, store beads.Store, assignee string) bool {
	if memo == nil {
		return liveOpenSessionAssignmentExists(store, assignee)
	}
	if cached, ok := memo[key]; ok {
		return cached
	}
	live := liveOpenSessionAssignmentExists(store, assignee)
	memo[key] = live
	return live
}

func liveSessionBeadExistsByIdentity(store beads.Store, assignee string) bool {
	for _, id := range directSessionBeadIDCandidates(assignee) {
		sb, err := store.Get(id)
		if err != nil {
			continue
		}
		if sb.Status == "closed" || !isSessionBead(sb) {
			continue
		}
		for _, candidate := range sessionBeadAssigneeIdentities(sb) {
			if assignee == candidate {
				return true
			}
		}
	}
	return false
}

// directSessionBeadIDCandidates returns the bead IDs a work-bead assignee could
// name, so liveSessionBeadExistsByIdentity can resolve the owning session bead
// with a direct Get instead of depending on the open-session snapshot or the
// live gc:session label list.
//
// A pool assignee is PoolSessionName(template, beadID) —
// "<sanitized-template-base>-<beadID>" — and bead IDs contain a "-" themselves
// ("th-vb20q"), so the ID is not simply the final "-"-delimited segment.
// Enumerating every suffix that begins just after a "-" covers both the modern
// form and the legacy "-mc-" form without special-casing either.
//
// Extra candidates cannot produce a false "session is live" answer: the caller
// still requires the resolved bead to be a non-closed session bead whose own
// assignee identities contain this exact assignee.
func directSessionBeadIDCandidates(assignee string) []string {
	assignee = strings.TrimSpace(assignee)
	if assignee == "" {
		return nil
	}
	candidates := []string{assignee}
	for i := 0; i < len(assignee); i++ {
		if assignee[i] != '-' {
			continue
		}
		// A qualified agent name encodes "/" as "--" (agent.SessionNameFor),
		// so the byte after a "-" can be another "-". Such a suffix is never a
		// bead ID, and stores that shell out would read it as a flag.
		suffix := assignee[i+1:]
		if suffix == "" || suffix[0] == '-' {
			continue
		}
		candidates = append(candidates, suffix)
	}
	return candidates
}

// liveWorkAssignmentStillReleasable confirms the snapshot is not stale before
// clearing assignee, collapsing a read failure to "not releasable" for callers
// that have no error channel. Open status is required for the issue #2793 path —
// graph.v2 step beads stuck on a dead session's long-form assignee are
// status=open, not in_progress.
//
// The check itself lives in liveWorkAssignmentAssigneeMatches (work_assignment.go).
func liveWorkAssignmentStillReleasable(store beads.Store, id, expectedStatus, assignee string) bool {
	matches, err := liveWorkAssignmentAssigneeMatches(store, id, expectedStatus, assignee)
	if err != nil {
		log.Printf("releaseOrphanedPoolAssignments: live work validation failed for %q: %v", id, err)
		return false
	}
	return matches
}

func assigneePreservesNamedSessionRoute(cfg *config.City, cityPath, template, assignee, workStoreRef string, storeRefAware bool) bool {
	if cfg == nil {
		return false
	}
	// Resolve through the assignee-aware lookup: a named session claims work
	// under its runtime name ("seth.seth" claims as "seth__seth"), and the
	// identity-only lookup left this guard inert for exactly that form
	// (ga-e70d2). With the session bead closed, openSessionOwnsWork and
	// liveOpenSessionAssignmentExists both answer false, so this is the only
	// thing keeping a configured named session's claim from being released to a
	// backup worker.
	spec, ok := findNamedSessionSpecForAssignee(cfg, cfg.EffectiveCityName(), assignee)
	if !ok {
		return false
	}
	if namedSessionBackingTemplate(spec) != template {
		return false
	}
	if !storeRefAware {
		return true
	}
	// City-scoped named sessions federate across every store (vp-kvp), exactly
	// as filterAssignedWorkBeadsForSessionWake already treats them. Without this
	// a live city-scoped named holder's rig-routed claim is released and a backup
	// worker is minted on the same bead — the named-route analog of the
	// pool-worker openSessionOwnsWork cross-store fix (#3453).
	if agentIsCrossStoreEligible(spec.Agent) {
		return true
	}
	return assignedWorkStoreRefForAgent(cityPath, cfg, spec.Agent) == workStoreRef
}

// liveEphemeralSessionForTemplate reports whether the bead's own assignee IS
// the bare template name — some routing paths write the template, not a
// concrete session identity, into Assignee (e.g. an initial claim before a
// session materializes) — AND a live ephemeral session for that template
// exists to back it.
//
// Scoping on assignee == template is load-bearing, not incidental: a
// genuinely dead NAMED-session assignee (e.g. "sess-dead-999") can share a
// template with an unrelated LIVE sibling session, and that sibling must
// never shield the dead assignee's claim from reclamation. An earlier version
// of this check asked only "does any live session for this template exist",
// which let a live sibling mask an unrelated dead assignee indefinitely
// (ga-r22k2y round-1 defect). Requiring the assignee itself to equal the
// template confines this gate to the one shape it exists for.
func liveEphemeralSessionForTemplate(openSessionInfos []session.Info, cfg *config.City, cityPath string, agentCfg *config.Agent, assignee, template, workStoreRef string, storeRefAware bool) bool {
	template = strings.TrimSpace(template)
	if template == "" || strings.TrimSpace(assignee) != template {
		return false
	}
	for _, info := range openSessionInfos {
		if info.Closed {
			continue
		}
		if strings.TrimSpace(info.Template) != template {
			continue
		}
		// The gate is named for ephemeral pool sessions and must hold to that:
		// a configured named or manual session sharing this template does not
		// serve the bare-template claim, and being long-lived it would shield
		// the bead from reclamation indefinitely.
		if !isEphemeralSessionInfoForAgent(info, agentCfg) {
			continue
		}
		if !storeRefAware {
			return true
		}
		if agentIsCrossStoreEligible(agentCfg) {
			return true
		}
		if assignedWorkStoreRefForAgent(cityPath, cfg, agentCfg) == workStoreRef {
			return true
		}
	}
	return false
}

func stringPtr(s string) *string { return &s }

// assigneeIdentityOwnedByOpenSession reports whether an open session in the
// snapshot answers to assignee for this work bead, so
// releaseOrphanedPoolAssignments must keep the claim. It runs the
// identity-based live-owner gates the sr-wz8.3 route-away release bypasses:
// openSessionOwnsWork, then liveEphemeralSessionForTemplate. A routed-away
// bead reports false without consulting them: the session answering to the
// assignee there is the stale source, not the owner.
func assigneeIdentityOwnedByOpenSession(
	cfg *config.City,
	cityPath string,
	openSessionInfos []session.Info,
	legacyOpenIdentifiers map[string]struct{},
	openIdentifiers map[string]map[string]struct{},
	agentCfg *config.Agent,
	routedAway bool,
	assignee, template, workStoreRef string,
	storeRefAware bool,
) bool {
	if routedAway {
		return false
	}
	if openSessionOwnsWork(legacyOpenIdentifiers, openIdentifiers, assignee, workStoreRef, storeRefAware) {
		return true
	}
	// Ordered ahead of the store-listing probes in the caller deliberately:
	// both are pure skip-gates with no mutation, so the released set is
	// identical either way, but this one answers from the in-memory
	// openSessionInfos snapshot while those probes issue a live per-assignee
	// store listing.
	return liveEphemeralSessionForTemplate(openSessionInfos, cfg, cityPath, agentCfg, assignee, template, workStoreRef, storeRefAware)
}

// foreignClaimGateKeeps reports whether the foreign-claim gate keeps the claim
// assignee holds on workID. The liveness question sits behind that gate:
// liveOpenSessionAssignmentExists answers from THIS city's stores only, so for
// an identity this city neither configures nor has a session record of, a
// missing session bead is unobservable rather than absent and the claim is
// protected instead of probed. The positive-evidence checks the caller runs
// first can only ever SKIP a release, so running them first costs nothing and
// keeps the protected count reporting exactly the claims the gate saved.
//
// A routed-away release (sr-wz8.3) skips only the live-session probe — the
// source session IS live, that is the point — never the foreign-claim
// protection: an identity this city cannot observe stays protected exactly as
// on the non-route-away path.
func foreignClaimGateKeeps(g *foreignClaimGate, routedAway bool, assignee, workID string, liveAssignee map[string]bool) bool {
	if routedAway {
		return g.claimIsUnobservable(assignee, workID)
	}
	return g.claimMayStillBeHeld(assignee, workID, liveAssignee)
}

// assigneeRoutedAwayFromOwnAgent reports whether an assigned work bead has been
// routed to a DIFFERENT agent than every live session that legitimately owns the
// assignee — i.e. an escalation/handoff (sr-wz8.3: L1 slings the bead to
// l2-<family> but it stays assigned to the live L1 session). Such an assignment
// must be releasable even while the source session is open so the routed-to
// target pool gains demand; otherwise the escalation deadlocks until the source
// session is closed.
//
// Ownership resolution mirrors openSessionOwnsWork and is deliberately biased to
// PRESERVE (return false) — an over-release steals work a session is actively
// doing, which is worse than a missed wake:
//   - It scans ALL matching sessions, not just the first: one identity string can
//     be held by two live sessions (via alias_history, or the same identity across
//     rig stores), so a first-match resolver could pick the wrong one.
//   - It is store-ref-aware: a matching session in a different concrete store is
//     not an owner of this bead (gastownhall/gascity#3621 / #1544). An unresolved
//     store-ref is treated conservatively as reachable.
//   - A cross-store-eligible (city-scoped) owner legitimately federates work in
//     any store regardless of routed_to (vp-kvp) and is never a handoff.
//   - It concludes route-away only when there is at least one store-scoped owner
//     AND every such owner resolves to a DIFFERENT, non-cross-store agent than
//     routedTarget. Any owner that IS the routed target, is cross-store eligible,
//     or whose agent cannot be resolved, preserves the bead.
//   - Settle window: the handoff must have had time to land. gc sling stamps
//     gc.routed_to (and gc.routed_at) without clearing the assignee, so for a
//     short period after a mid-turn escalation the source may still be producing
//     output on the bead; releasing instantly would let the target pool claim it
//     under that live turn, racing the source's non-CAS completion write. Until
//     routeAwaySettleWindow has elapsed since routedAt, the bead is preserved.
//     An absent or unparseable routedAt counts as elapsed — see
//     routeAwaySettleElapsed for why that fallback direction is mandatory.
//
// The settle window is deliberately NOT the owning session's
// currently_processing_bead_id. That marker cannot serve as a liveness signal:
// nothing ever clears it (recordCurrentBeadIDOnWake and
// cycleAliveSessionForFreshReassign both no-op on an empty bead ID) and
// ComputeAwakeSet keeps re-anchoring the session on the escalated bead while it
// stays assigned and in_progress. So marker == bead is exactly the PRIMARY
// escalation shape — L1 slinging the ticket it is working — and gating on it
// preserves forever: the same deadlock with a gate in front of it
// (gastownhall/gascity#4073 review).
func assigneeRoutedAwayFromOwnAgent(cfg *config.City, cityPath string, openSessionInfos []session.Info, assignee, routedTarget, workStoreRef, routedAt string, claimRefs []string, storeRefAware bool) bool {
	assignee = strings.TrimSpace(assignee)
	routedTarget = strings.TrimSpace(routedTarget)
	if cfg == nil || assignee == "" || routedTarget == "" {
		return false
	}
	// Checked before any owner scan: inside the window nothing is releasable, and
	// this is pure metadata arithmetic.
	if !routeAwaySettleElapsed(routedAt) {
		return false
	}
	ownerFound := false
	for _, info := range openSessionInfos {
		if info.Closed {
			continue
		}
		matched := false
		for _, id := range sessionBeadAssigneeIdentitiesForConfigInfo(info, cfg) {
			if strings.TrimSpace(id) == assignee {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		// Resolve the owning session's own agent. If it cannot be resolved, do not
		// risk a wrong release — treat the bead as legitimately owned.
		ownerAgent := sessionAgentConfigInfo(cfg, info)
		if ownerAgent == nil {
			return false
		}
		// Store-ref scoping mirrors openSessionOwnsWork: a matching session owns
		// THIS bead when its reachable store-ref is unresolved, cross-store
		// eligible, or equal to the bead's store. A different concrete store means
		// a different-store session — not an owner of this bead.
		if storeRefAware {
			// openSessionReachableStoreRefInfo returns the SET of refs a session
			// can reach (its agent's own ref plus the city's claim refs). The
			// caller passes the same claimRefs makeOpenSessionStoreRefIndex uses,
			// so this scan judges reach exactly as the ownership index the bypass
			// skips: an owner that reaches the work store only through the claim
			// refs is still in scope and can preserve the bead.
			reachable := openSessionReachableStoreRefInfo(cityPath, cfg, claimRefs, info)
			owns := false
			for _, ref := range reachable {
				if ref == unresolvedOpenSessionStoreRef || ref == crossStoreOpenSessionStoreRef || ref == workStoreRef {
					owns = true
					break
				}
			}
			if !owns {
				continue
			}
		}
		// A cross-store-eligible (city-scoped) owner legitimately federates work in
		// any store regardless of routed_to (vp-kvp) — not an escalation handoff.
		// An owner whose own agent IS the routed target is likewise legitimate.
		// Either way, never release.
		if agentIsCrossStoreEligible(ownerAgent) || ownerAgent.QualifiedName() == routedTarget {
			return false
		}
		ownerFound = true
	}
	return ownerFound
}

// routeAwaySettleWindow is how long a route-away assignment is preserved after
// gc.routed_at before releaseOrphanedPoolAssignments will reopen it. It mirrors
// idleClaimNudgeGrace's "let the normal thing land" role: long enough that a
// source finishing its turn normally wins the race, short enough that a genuine
// escalation is not held hostage to it.
//
// This BOUNDS the race sjarmak flagged; it does not eliminate it. A source whose
// turn outruns the window can still have a release land under it. Retiring the
// race for real means making the source's completion write conditional (CAS) so
// it loses to a release instead of racing it — deliberately left as a separate
// change (gastownhall/gascity#4073).
const routeAwaySettleWindow = 90 * time.Second

// routeAwaySettleNow is overridable in tests.
var routeAwaySettleNow = time.Now

// routeAwaySettleElapsed reports whether routeAwaySettleWindow has passed since
// routedAt (RFC3339, as stamped alongside gc.routed_to).
//
// Absent or unparseable timestamps report TRUE (elapsed). That direction is not
// leniency, it is a safety requirement: the failure this whole change exists to
// fix is a PERMANENT PRESERVE, so no input state may be able to hold a bead
// forever. Reporting false on missing metadata would recreate exactly that for
// every bead routed before this key existed, and would need a doctor backfill to
// unstick. Pre-existing routed beads are old by definition, so treating them as
// settled is also the semantically right answer.
func routeAwaySettleElapsed(routedAt string) bool {
	stamped, ok := beadmeta.ParseRoutedAt(routedAt)
	if !ok {
		return true
	}
	now := routeAwaySettleNow().UTC()
	// A route cannot have happened in the future. Rig stores are written from more
	// than one host (#3621 / #1544), so a stamp ahead of this host's clock means
	// skew, and honoring it would hold the assignment for the whole skew — for a
	// badly-set clock, indistinguishable from the permanent preserve this window
	// replaced. An unusable clock reading falls back the same way an unusable
	// stamp does: settled.
	if stamped.After(now) {
		return true
	}
	return !now.Before(stamped.Add(routeAwaySettleWindow))
}
