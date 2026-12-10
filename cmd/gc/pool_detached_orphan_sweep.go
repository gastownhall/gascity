package main

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/session"
)

// sweepDetachedHandoffOrphans restores gc.routed_to on work beads that were
// fully detached by a failed done sequence. When a worker clears both the
// assignee and gc.routed_to in a single atomic update (e.g. because
// $REFINERY_TARGET resolved empty), the bead is left open+unassigned+unrouted
// with a branch already on origin — invisible to both the pool demand probe
// (which keys on gc.routed_to) and releaseOrphanedPoolAssignments (which only
// processes assigned work). This sweep finds such beads via gc.session_name →
// session bead → template and re-stamps gc.routed_to, returning each bead to
// pool demand. Returns the count of restored beads.
//
// The signature it matches is claim residue — gc.work_branch, gc.session_id and
// gc.session_name — which is provenance, not evidence: the claim path
// (hookClaimIdentityPatch) stamps gc.work_branch, gc.session_id and, when its
// env is present, gc.session_name, and the controller (stampRunSessionIdentity)
// additionally stamps gc.session_name on in-progress assigned work, so it shows
// where a claimer was and never that the work was done or pushed. The
// sweep honors a park only as a bd status other than open, or a dispatch hold
// label (hold:mayor, hold:external); a note-only park is not honored. Each
// restore is logged with the bead, route, stamped session and lane.
//
// A back-reference that names a configured named session is restored only when
// the template route its session bead carries is that seat's own lane: a seat
// declared without a name of its own takes the template's qualified name as its
// identity and claims that route itself. Any other named seat's template route
// is its template pool's, so the sweep leaves the seat's work unrouted (vetoed)
// rather than hand it to a pool instance. That veto is not a parking mechanism:
// parking work by hand takes a canonical hold or a blocked/deferred status, which
// every route-restore lane honors (engdocs/contributors/hold-label-conventions.md).
//
// Recovery is judgment-free (ZFC): it reads the original pool route from the
// session bead's own template metadata and re-stamps gc.routed_to. The bead
// re-enters pool demand; the formula re-evaluates it from there. No role names
// appear in this function.
func sweepDetachedHandoffOrphans(store beads.Store) (int, error) {
	result, err := sweepDetachedHandoffOrphansWithRouteStore(store, nil)
	return result.restored, err
}

// detachedOrphanSweepResult is one leg's convergence outcome, in the terms the
// pass's operator line reports: what it found, what it repaired, what it left
// unrouted on purpose (a named-seat veto), and what the answer cost in store
// round trips.
type detachedOrphanSweepResult struct {
	candidates int
	restored   int
	vetoed     int
	reads      int
}

// sweepDetachedHandoffOrphansWithRouteStore is sweepDetachedHandoffOrphans that
// additionally resolves pool routes from routeStore. Session beads (which carry
// the template/route) are class-stored, while a detached orphan can live in a rig
// store — so when sweeping a rig store, routeStore is the session-class store,
// and a rig-stored orphan whose closing session bead lives there is recovered.
// routeStore may be nil to resolve routes from store alone. Beads are only
// re-stamped in store; routeStore is read-only.
//
// This is the CONVERGENCE form: it finds its own candidates with a full live
// open-corpus scan. It is one leg of the off-tick backstop pass
// (detachedOrphanLane.backstopPass), never the tick — that scan was 180.8s of a
// 373s tick (ga-l7jdg). It reports what it found and what the answer cost, so a
// pass that repaired nothing can be told from one that looked at nothing.
func sweepDetachedHandoffOrphansWithRouteStore(store, routeStore beads.Store) (detachedOrphanSweepResult, error) {
	return sweepDetachedHandoffOrphansOnLeg(store, routeStore, true)
}

// sweepDetachedHandoffOrphansOnLeg is sweepDetachedHandoffOrphansWithRouteStore
// for one plan leg. ownSessions is false for a rig store proven relic-free
// (S4b): it holds no session bead, so routes resolve from routeStore alone.
func sweepDetachedHandoffOrphansOnLeg(store, routeStore beads.Store, ownSessions bool) (detachedOrphanSweepResult, error) {
	var result detachedOrphanSweepResult
	if store == nil {
		return result, nil
	}
	// Scan open beads for detached handoff orphans. Live is what makes
	// Status:"open" mean open: mapBdStatus folds bd's blocked/deferred/review/
	// testing into Gas City's three statuses, so such a bead decodes with Status
	// "open", and a cached List (which filters the collapsed status via
	// ListQuery.Matches) hands it back as if it were ready. Only the backing store
	// filters on the raw status, so without Live a bead parked in bd review/
	// testing with a pushed branch and a consumed gc.routed_to — an ordinary
	// post-work state — is re-stamped every tick and respawns a worker that drains
	// no-op (the sibling restoreCarriedWorkRoutes gates the same gc-4zb hazard with
	// Live). In steady state there are no candidates, so the expensive session-
	// index lookup is skipped entirely.
	items, err := store.List(beads.ListQuery{Status: "open", AllowScan: true, Live: true})
	result.reads++
	if err != nil {
		return result, fmt.Errorf("listing open beads: %w", err)
	}

	type candidate struct {
		id, sessionID, sessionName string
	}
	var candidates []candidate
	for _, b := range items {
		if !isDetachedHandoffOrphanCandidate(b) {
			continue
		}
		candidates = append(candidates, candidate{
			id:          b.ID,
			sessionID:   strings.TrimSpace(b.Metadata[beadmeta.SessionIDMetadataKey]),
			sessionName: strings.TrimSpace(b.Metadata[beadmeta.SessionNameMetadataKey]),
		})
	}
	result.candidates = len(candidates)
	if len(candidates) == 0 {
		return result, nil
	}

	routeIndex, indexReads, indexErr := detachedOrphanRoutesForLeg(store, routeStore, ownSessions)
	result.reads += indexReads
	if indexErr != nil {
		return result, indexErr
	}

	// Resolve the authoritative, cache-bypassing read handle once. Production
	// stores are CachingStore-wrapped, so a plain store.Get can return a bead that
	// predates a cross-process claim/close; handles.Live reads the backing store
	// directly. For a plain store this degrades to store.Get.
	handles := beads.HandlesFor(store)
	var errs []error
	for _, c := range candidates {
		route, vetoed := routeIndex.route(c.sessionID, c.sessionName)
		if vetoed {
			log.Printf("sweepDetachedHandoffOrphans: left bead %s unrouted: gc.session_id=%q / gc.session_name=%q names a configured named session whose template route is not shown to be its own lane", c.id, c.sessionID, c.sessionName)
			result.vetoed++
			continue
		}
		if route == "" {
			log.Printf("sweepDetachedHandoffOrphans: no recoverable route for bead %s (gc.session_id=%q / gc.session_name=%q not found in any session bead, the session carries no template, or the session name is ambiguous)", c.id, c.sessionID, c.sessionName)
			continue
		}
		// Re-read the live bead immediately before writing, through the cache-
		// bypassing handle. The open-bead List is a snapshot; a worker — often in
		// another process — may have claimed, closed, or re-routed this bead in the
		// window since. A claim atomically flips it open->in_progress and consumes
		// gc.routed_to (ga-sa0), so a blind SetMetadata keyed on the stale snapshot
		// would resurrect gc.routed_to on the now-claimed bead and hand the
		// dispatcher a phantom pool-demand bead that flaps open<->in_progress
		// (ga-bgu). Skip unless the live bead is still a detached-orphan candidate
		// resolving to the same recovered route. (A block collapses to "open" on
		// this Get too, so the Live candidate List above — not this re-read — is
		// what excludes blocked/review/testing work; gc-4zb.)
		live, getErr := handles.Live.Get(c.id)
		result.reads++
		if getErr != nil {
			errs = append(errs, fmt.Errorf("bead %s: re-reading before route restore: %w", c.id, getErr))
			continue
		}
		liveSessionID := strings.TrimSpace(live.Metadata[beadmeta.SessionIDMetadataKey])
		liveSessionName := strings.TrimSpace(live.Metadata[beadmeta.SessionNameMetadataKey])
		liveRoute, _ := routeIndex.route(liveSessionID, liveSessionName)
		if !isDetachedHandoffOrphanCandidate(live) || liveRoute != route {
			continue // claimed, closed, or re-routed since the snapshot — don't clobber
		}
		result.reads++
		if setErr := store.SetMetadata(c.id, beadmeta.RoutedToMetadataKey, route); setErr != nil {
			errs = append(errs, fmt.Errorf("bead %s: restoring gc.routed_to=%q: %w", c.id, route, setErr))
			continue
		}
		log.Printf("sweepDetachedHandoffOrphans: restored gc.routed_to=%q on detached handoff orphan %s session_id=%q session_name=%q lane=backstop", route, c.id, liveSessionID, liveSessionName)
		result.restored++
	}
	return result, errors.Join(errs...)
}

// detachedOrphanRoutesForLeg builds the session route index one pass over one leg
// uses, from that leg's own session beads unioned with routeStore's.
//
// Both lanes resolve routes through here, so the tick's delta pass and the
// off-tick scan can never disagree about which session bead answers for an
// orphan — the reader-agreement rule that makes the delta pass a cheaper form of
// the same question rather than a second, quieter one.
//
// It returns the store round trips it made. ListAllSessionBeads is a two-leg
// union (by type, by label), so each store consulted costs two.
//
// ownSessions false skips store's own session listing, for a rig store proven
// relic-free (S4b): routes then resolve from routeStore alone.
func detachedOrphanRoutesForLeg(store, routeStore beads.Store, ownSessions bool) (detachedOrphanRouteIndex, int, error) {
	if !ownSessions {
		if routeStore == nil {
			return newDetachedOrphanRouteIndex(), 0, nil
		}
		index, err := buildDetachedOrphanRouteIndex(routeStore)
		if err != nil {
			return detachedOrphanRouteIndex{}, 2, fmt.Errorf("building cross-store session route index: %w", err)
		}
		return index, 2, nil
	}
	reads := 2
	routeIndex, indexErr := buildDetachedOrphanRouteIndex(store)
	if indexErr != nil {
		return detachedOrphanRouteIndex{}, reads, fmt.Errorf("building session route index: %w", indexErr)
	}
	// Only union a DISTINCT cross-store index. The city leg passes the city store
	// as both store and routeStore; its routes are already in routeIndex, so
	// rebuilding the same full ListAllSessionBeads scan and unioning it into
	// itself is pure waste. Interface identity is the right test here — production
	// stores are pointer-backed CachingStores.
	if routeStore != nil && routeStore != store {
		reads += 2
		crossIndex, crossErr := buildDetachedOrphanRouteIndex(routeStore)
		if crossErr != nil {
			return detachedOrphanRouteIndex{}, reads, fmt.Errorf("building cross-store session route index: %w", crossErr)
		}
		routeIndex.backfill(crossIndex)
	}
	return routeIndex, reads, nil
}

// isDetachedHandoffOrphanCandidate reports whether b has the signature of a
// fully-detached handoff orphan: open, unassigned, not on a dispatch hold, no
// pool route (neither gc.routed_to nor a legacy gc.run_target), no gc.kind, not
// taken over by a graph workflow, gc.work_branch set, and a session
// back-reference — gc.session_id or gc.session_name — from which the pool route
// can be recovered.
//
// The branch and the session stamps are claim residue: provenance, not evidence.
// The claim path (hookClaimIdentityPatch) stamps gc.work_branch, gc.session_id
// and, when its env is present, gc.session_name; the controller
// (stampRunSessionIdentity) additionally stamps gc.session_name on in-progress
// assigned work. gc.work_branch is where the claimer was, not proof that
// anything was pushed. The predicate cannot tell finished work from a
// claim that went nowhere, so it must not treat the residue as a reason to
// re-route. What it does honor is a park: a bd status other than open (as far as
// the caller's read can see one: Live.Get folds it into open), and a dispatch
// hold label (hold:mayor, hold:external; beadmeta.HasDispatchHold). A park
// recorded only in a note is not honored. The predicate is a pure function
// of one bead's fields.
//
// This sweep's novel domain is exactly work that carries *no* self-declared
// route: a bead that still has gc.run_target is recovered earlier in the same
// tick by restoreCarriedWorkRoutes from its own declared route, and any
// non-empty gc.kind is a workflow-root/control/topology bead that
// carriedPoolRoute deliberately keeps out of pool demand.
func isDetachedHandoffOrphanCandidate(b beads.Bead) bool {
	if b.Status != "open" {
		return false
	}
	if strings.TrimSpace(b.Assignee) != "" {
		return false // still assigned — releaseOrphanedPoolAssignments covers this path
	}
	if beadmeta.HasDispatchHold(b.Labels) {
		// Parked, not detached: whoever parked it cleared the route because the
		// next actor is not the pool that worked it. Restoring a route decides
		// what to DO with the bead, which a hold answers (DispatchHoldLabels);
		// once the hold lifts the bead is a candidate again.
		return false
	}
	if strings.TrimSpace(b.Metadata[beadmeta.RoutedToMetadataKey]) != "" {
		return false // already has a pool route
	}
	if strings.TrimSpace(b.Metadata[beadmeta.RunTargetMetadataKey]) != "" {
		return false // carries its own legacy route — restoreCarriedWorkRoutes recovers it from gc.run_target
	}
	if strings.TrimSpace(b.Metadata[beadmeta.KindMetadataKey]) != "" {
		return false // any non-empty kind is workflow-root/control/topology work, not fully-detached pool work
	}
	if strings.TrimSpace(b.Metadata[beadmeta.ExecutionRoutedToMetadataKey]) != "" &&
		strings.TrimSpace(b.Metadata[beadmeta.RootBeadIDMetadataKey]) == "" {
		// A graph workflow took this bead over: the sling restamp moved its
		// route to gc.execution_routed_to and cleared the pool route, so the
		// workflow's step is its only demand unit and its empty route is
		// deliberate. The session back-reference is an earlier claim's. The
		// takeover ends when a plain sling or gc workflow reopen-source hands
		// the bead back to the pool: both drop the key. A workflow member is
		// not exempt: a retry or ralph attempt step carries
		// gc.execution_routed_to beside its own gc.routed_to, and an empty
		// route there is still a lost one.
		return false
	}
	if strings.TrimSpace(b.Metadata[beadmeta.WorkBranchMetadataKey]) == "" {
		return false // no work branch → not a completed-work handoff bead
	}
	// Accept either session back-reference. The claim path stamps gc.session_id
	// whenever GC_SESSION_ID is set and adds gc.session_name only when
	// GC_SESSION_NAME is also present (hookClaimIdentityPatch), so a valid
	// session-ID-only orphan exists. route() resolves either, preferring the
	// unique gc.session_id, so requiring gc.session_name here would strand a
	// session-ID-only orphan the exact-ID resolver could recover.
	if strings.TrimSpace(b.Metadata[beadmeta.SessionIDMetadataKey]) != "" {
		return true
	}
	return strings.TrimSpace(b.Metadata[beadmeta.SessionNameMetadataKey]) != ""
}

// detachedOrphanRouteIndex resolves a detached orphan's pool route from its
// session back-reference. It prefers an exact session-bead ID match — gc.session_id
// is the unique bead ID of the claiming session, stamped next to gc.session_name at
// claim time — and only falls back to gc.session_name when that name resolves
// unambiguously: every session bead carrying it that has a route agrees on one
// route. This mirrors internal/session/resolve.go's refusal to act on an ambiguous
// session_name match, so a duplicated session name never restores work to the wrong
// pool.
//
// A configured named session bead whose template route is not shown to be its
// own lane (detachedOrphanVetoesNamedSeat) never answers with a route. Its ID and
// session name are recorded as vetoes instead, so a back-reference that names
// such a seat cannot fall back by session_name to a plain session bead that
// shares the name, in either store of the leg's union.
type detachedOrphanRouteIndex struct {
	byID       map[string]string   // session-bead ID → pool route
	byName     map[string]string   // session_name → pool route, only when unambiguous
	namedIDs   map[string]struct{} // vetoed named session-bead IDs: never restored
	namedNames map[string]struct{} // vetoed named session_names: never restored by name
}

// newDetachedOrphanRouteIndex returns an empty index whose maps are all non-nil,
// so backfill can write into any of them.
func newDetachedOrphanRouteIndex() detachedOrphanRouteIndex {
	return detachedOrphanRouteIndex{
		byID:       map[string]string{},
		byName:     map[string]string{},
		namedIDs:   map[string]struct{}{},
		namedNames: map[string]struct{}{},
	}
}

// route resolves the pool route for a detached orphan, preferring the exact
// session-bead ID over the session_name fallback. It returns "" when neither
// resolves, including when the session_name was dropped as ambiguous. It returns
// "" with vetoed true when the back-reference names a vetoed named seat: an ID
// naming one refuses outright, with no name fallback, and a name naming one
// refuses unless the ID matched a plain session bead exactly.
func (idx detachedOrphanRouteIndex) route(sessionID, sessionName string) (route string, vetoed bool) {
	if sessionID != "" {
		if _, named := idx.namedIDs[sessionID]; named {
			return "", true
		}
		if r := idx.byID[sessionID]; r != "" {
			return r, false
		}
	}
	if sessionName != "" {
		if _, named := idx.namedNames[sessionName]; named {
			return "", true
		}
		if r := idx.byName[sessionName]; r != "" {
			return r, false
		}
	}
	return "", false
}

// backfill copies entries from other for keys idx does not already own, so the
// primary store wins on conflict and the cross store only fills gaps. Both the ID
// and the (already ambiguity-pruned) name maps are unioned this way. The named-
// session vetoes are unioned outright: a veto from either store wins.
func (idx detachedOrphanRouteIndex) backfill(other detachedOrphanRouteIndex) {
	for id, route := range other.byID {
		if _, exists := idx.byID[id]; !exists {
			idx.byID[id] = route
		}
	}
	for sn, route := range other.byName {
		if _, exists := idx.byName[sn]; !exists {
			idx.byName[sn] = route
		}
	}
	for id := range other.namedIDs {
		idx.namedIDs[id] = struct{}{}
	}
	for sn := range other.namedNames {
		idx.namedNames[sn] = struct{}{}
	}
}

// veto records a vetoed named seat's session-bead ID and session_name, so a
// back-reference naming either is refused rather than resolved.
func (idx detachedOrphanRouteIndex) veto(sb beads.Bead) {
	if id := strings.TrimSpace(sb.ID); id != "" {
		idx.namedIDs[id] = struct{}{}
	}
	if sn := strings.TrimSpace(sb.Metadata["session_name"]); sn != "" {
		idx.namedNames[sn] = struct{}{}
	}
}

// detachedOrphanVetoesNamedSeat reports whether sb is a configured named session,
// recognized by its flag or its recorded identity, whose recoverable route is not
// shown to be its own lane. A seat claims the work routed to its identity, so the
// route is its own lane exactly when it equals that identity: a seat declared
// without a name of its own takes its template's qualified name as its identity
// (config.NamedSession.IdentityName), and the template route its session bead
// carries is then the seat's. A seat named apart from its template would hand the
// restored work to the template's pool instead, and a seat that records no
// identity cannot be shown to own the route.
func detachedOrphanVetoesNamedSeat(sb beads.Bead, route string) bool {
	if !session.WasConfiguredNamedSession(sb) {
		return false
	}
	identity := session.NamedSessionIdentity(sb)
	return identity == "" || identity != route
}

// buildDetachedOrphanRouteIndex indexes every session bead (open or closed) that
// carries a template, keyed both by the session bead's ID (matched against a work
// bead's gc.session_id) and by session_name. Closed session beads are included
// because the worker session is typically gone by the time this sweep runs. A
// session_name shared by session beads with conflicting routes is dropped from the
// name index so an ambiguous name never resolves to an arbitrary route; the unique
// per-ID entry still resolves such an orphan exactly.
//
// A configured named session bead that detachedOrphanVetoesNamedSeat vetoes is
// never indexed for a route: its ID and session_name are recorded as vetoes
// (even on a partial list, and even without a template — a veto can only refuse
// a restore, never invent a route), and it takes no part in name-ambiguity
// accounting. A named seat whose template route is its own lane is indexed like
// any session bead.
func buildDetachedOrphanRouteIndex(store beads.Store) (detachedOrphanRouteIndex, error) {
	idx := newDetachedOrphanRouteIndex()
	// Relic leg (S4 debt) when store is a work leg rather than the sessions
	// store: a scope store holds session beads only as pre-split rows.
	var all []beads.Bead
	listErr := beads.RelicRead(func() error {
		var err error
		// store is a work leg read under RelicRead, not the sessions class: the relabel keeps its reads (typed-store T7 RoleRelic).
		all, err = session.ListAllSessionBeads(beads.SessionStore{Store: store}, beads.ListQuery{IncludeClosed: true})
		return err
	})
	// Hard errors return nil rows; surface them to the caller.
	partial := beads.IsPartialResult(listErr)
	if listErr != nil && !partial {
		return detachedOrphanRouteIndex{}, fmt.Errorf("listing session beads: %w", listErr)
	}
	// A partial list still yields usable rows, but it may be MISSING rows — so it
	// cannot prove a session_name is unambiguous: a conflicting same-name session
	// bead could sit in the unlisted partition and make byName silently resolve to
	// an arbitrary pool route. Session-bead IDs are unique, so a partial list can
	// only omit a byID entry (the orphan is simply not recovered this tick and
	// retries next tick), never make an existing one ambiguous. So byID stays safe
	// on a partial list while byName does not: populate byID always and skip byName
	// entirely when the list is partial, degrading to exact-gc.session_id recovery.
	ambiguousNames := map[string]bool{}
	for _, sb := range all {
		route := retiredSessionFallbackRoute(sb)
		if detachedOrphanVetoesNamedSeat(sb, route) {
			idx.veto(sb)
			continue
		}
		if route == "" {
			continue // no template/agent_name → carries no recoverable route
		}
		if id := strings.TrimSpace(sb.ID); id != "" {
			idx.byID[id] = route // session-bead IDs are unique; exact gc.session_id match
		}
		if partial {
			continue // partial list can't prove name uniqueness — exact-ID recovery only
		}
		sn := strings.TrimSpace(sb.Metadata["session_name"])
		if sn == "" {
			continue
		}
		if existing, seen := idx.byName[sn]; seen {
			if existing != route {
				ambiguousNames[sn] = true // duplicate name resolving to conflicting routes
			}
			continue // keep first route; a matching duplicate is not a conflict
		}
		idx.byName[sn] = route
	}
	for sn := range ambiguousNames {
		delete(idx.byName, sn) // refuse to guess a route for an ambiguous name
	}
	return idx, nil
}
