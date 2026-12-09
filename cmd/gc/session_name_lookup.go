package main

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

const poolManagedMetadataKey = "pool_managed"

// errPoolSessionNameUnavailable reports that the pool identity (its lease name,
// or for tmux_alias pools its runtime name) is currently held by something
// else — a live holder, or an open unconfirmed create whose runtime teardown has
// not been confirmed. The create fails closed and the slot is retried next
// tick, so a slot never has more than one unconfirmed generation and therefore
// never more than one live box (ga-vcjr9).
var errPoolSessionNameUnavailable = errors.New("pool session name unavailable")

// poolRuntimeNameSuffix separates a pool instance's runtime name from the
// runtime name config reserves for a configured named session built on the same
// agent. Both identities are the agent's; only one of them may own the bare
// name, and config's claim wins.
const poolRuntimeNameSuffix = "-pool"

type explicitBeadIDStore interface {
	IDPrefix() string
}

type poolSessionCreateIdentity struct {
	AgentName string
	Alias     string
	Slot      int
	Metadata  map[string]string
	// TransientSlot marks a pool slot that is a rebinding chair, not an
	// occupant identity (an expanding pool with no namepool and no canonical
	// singleton — usesTransientPoolSlotIdentity). The identity-derived name for
	// such a slot steps aside from the bare slot string (#5241: the slot must
	// never reach the identity channel via GC_AGENT). Unaliased pools now run
	// under a bead-scoped runtime name, so the step-aside only shapes the
	// identity lease name. It threads through the create path without a
	// signature change so the many zero-value create-path callers are
	// unaffected.
	TransientSlot bool
	// InstanceToken is the token the new row carries; empty mints one. The v2
	// allocator mints it at plan time: it is the create's ledger marker.
	InstanceToken string
	// BeforeWrite, when set, runs just before the row write with the row ID
	// the store pre-mints (empty when it mints none); an error refuses the
	// write, which then never happens.
	BeforeWrite func(rowID string) error
	// Segments, when set, times the availability checks and the write.
	Segments *poolCreateSegments
}

// poolCreateWriteError marks a create error from the row write itself, or
// from after it: the row may exist (rowID, when known, names it). The v2
// create effect settles such an error as ambiguous, with its token as the
// marker, so a read started after the settle decides (C5.4(3)). landed marks
// an error from a write after the row landed, which no refusal class can
// unwrite. The message is the cause's, so legacy output is unchanged.
type poolCreateWriteError struct {
	err    error
	rowID  string
	landed bool
}

func (e poolCreateWriteError) Error() string { return e.err.Error() }
func (e poolCreateWriteError) Unwrap() error { return e.err }

// poolSessionIdentifiers is the pure identity derivation needed before a pool
// create can enter its reservation fence. sessionName is the runtime handle
// persisted on the bead for tmux_alias pools, and the identity lease name for
// unaliased (beadScoped) pools. availabilityNames is the complete set of runtime
// identifiers whose availability must be proved while that fence is held: the
// runtime handle itself, plus the bare transient identity when it is not an
// intentional configured-named-session coexistence exemption.
type poolSessionIdentifiers struct {
	sessionName       string
	availabilityNames []string
	// beadScoped marks the unaliased lane: the persisted runtime name is
	// PoolSessionName(template, beadID), minted from the new bead's ID, and
	// sessionName above is only the identity lease the create must prove free
	// (and lock) — it is never handed to the runtime. See
	// createPoolSessionBeadWithIdentifiers.
	beadScoped bool
}

func isPoolManagedSessionBead(bead beads.Bead) bool {
	if isEphemeralSessionBead(bead) {
		return true
	}
	if strings.TrimSpace(bead.Metadata[poolManagedMetadataKey]) == boolMetadata(true) {
		return true
	}
	return strings.TrimSpace(bead.Metadata["pool_slot"]) != ""
}

// isPoolManagedSessionInfo is the session.Info mirror of isPoolManagedSessionBead.
func isPoolManagedSessionInfo(i sessionpkg.Info) bool {
	if isEphemeralSessionInfo(i) {
		return true
	}
	if i.PoolManaged {
		return true
	}
	return strings.TrimSpace(i.PoolSlot) != ""
}

// isCollapsedCanonicalSingletonPoolBead reports whether bead is a
// canonical-singleton pool seat that a configured named session of the same
// template took over. buildDesiredState collapses the seat's phantom pool
// identity onto the named identity, and the metadata sync then clears
// pool_managed and stamps session_origin "named", but the row keeps the
// runtime name the pool path minted for it. Every pace-keeper that gates on
// the raw pool_managed value (the work ladder, the idle-claim backstop, the
// warm-bind nudge) then drops the seat, leaving it with no claim retry: it
// can sit awake while routed work goes unclaimed in front of it.
//
// It matches on that pool-minted name, not on session_origin, so it cannot
// widen to ordinary named sessions: those are created under the name config
// reserves for them, which never embeds the row's bead ID. Two names count:
// PoolSessionName(template, bead.ID), what every unaliased pool row gets
// today, and poolRuntimeSessionName's "<name>-pool" step-aside, which rows
// minted before v1.5.0 still carry. An agent that is not a canonical
// singleton pool is never matched.
func isCollapsedCanonicalSingletonPoolBead(cfg *config.City, bead beads.Bead) bool {
	if cfg == nil {
		return false
	}
	sessionName := strings.TrimSpace(bead.Metadata["session_name"])
	if sessionName == "" {
		return false
	}
	template := normalizedSessionTemplate(bead, cfg)
	if template == "" {
		return false
	}
	cfgAgent := findAgentByTemplate(cfg, template)
	if cfgAgent == nil || !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return false
	}
	if id := strings.TrimSpace(bead.ID); id != "" && sessionName == PoolSessionName(template, id) {
		return true
	}
	identity := cfgAgent.QualifiedName()
	steppedAside := poolRuntimeSessionName(cfg, identity, template, false)
	return steppedAside != poolIdentitySessionName(identity, template) && sessionName == steppedAside
}

// isCanonicalPoolManagedSessionBeadForTemplate is the bead-shape companion to
// config.Agent.UsesCanonicalSingletonPoolIdentity: pool-managed, no pool slot,
// and canonical identity according to beadIdentifiesAsCanonical.
func isCanonicalPoolManagedSessionBeadForTemplate(bead beads.Bead, template string) bool {
	template = strings.TrimSpace(template)
	if template == "" || !isPoolManagedSessionBead(bead) {
		return false
	}
	if strings.TrimSpace(bead.Metadata["pool_slot"]) != "" {
		return false
	}
	return beadIdentifiesAsCanonical(bead, template)
}

// isCanonicalPoolManagedSessionInfoForTemplate is the session.Info mirror of
// isCanonicalPoolManagedSessionBeadForTemplate.
func isCanonicalPoolManagedSessionInfoForTemplate(i sessionpkg.Info, template string) bool {
	template = strings.TrimSpace(template)
	if template == "" || !isPoolManagedSessionInfo(i) {
		return false
	}
	if strings.TrimSpace(i.PoolSlot) != "" {
		return false
	}
	return infoIdentifiesAsCanonical(i, template)
}

func resolveLegacyPoolTemplate(cfg *config.City, storedTemplate string) string {
	storedTemplate = strings.TrimSpace(storedTemplate)
	if cfg == nil || storedTemplate == "" {
		return ""
	}
	if agent := findAgentByTemplate(cfg, storedTemplate); agent != nil {
		return agent.QualifiedName()
	}
	match := ""
	for i := range cfg.Agents {
		agentCfg := &cfg.Agents[i]
		if !agentCfg.SupportsInstanceExpansion() {
			continue
		}
		_, localTemplate := config.ParseQualifiedName(agentCfg.QualifiedName())
		if localTemplate != storedTemplate {
			continue
		}
		if match != "" && match != agentCfg.QualifiedName() {
			return ""
		}
		match = agentCfg.QualifiedName()
	}
	return match
}

func sessionBeadStoredTemplate(bead beads.Bead) string {
	storedTemplate := strings.TrimSpace(bead.Metadata["template"])
	if storedTemplate != "" {
		return storedTemplate
	}
	return strings.TrimSpace(bead.Metadata["common_name"])
}

// sessionBeadStoredTemplateInfo is the session.Info mirror of sessionBeadStoredTemplate.
func sessionBeadStoredTemplateInfo(i sessionpkg.Info) string {
	return storedTemplateRef(&i)
}

// storedTemplateRef is sessionBeadStoredTemplateInfo through a pointer, for
// the v2 fresh-slot occupancy's every-row scan (A3).
func storedTemplateRef(i *sessionpkg.Info) string {
	storedTemplate := strings.TrimSpace(i.Template)
	if storedTemplate != "" {
		return storedTemplate
	}
	return strings.TrimSpace(i.CommonName)
}

func resolvedTemplateForIdentity(identity string, cfg *config.City) string {
	identity = strings.TrimSpace(identity)
	if cfg == nil || identity == "" {
		return ""
	}
	if agent := findAgentByTemplate(cfg, identity); agent != nil {
		return agent.QualifiedName()
	}
	if resolved := resolveLegacyPoolTemplate(cfg, identity); resolved != "" {
		return resolved
	}
	match := ""
	for i := range cfg.Agents {
		agentCfg := &cfg.Agents[i]
		if !agentCfg.SupportsInstanceExpansion() {
			continue
		}
		slot := resolvePersistedPoolIdentitySlot(agentCfg, true, identity)
		if slot <= 0 {
			continue
		}
		if poolSlotHasConfiguredBound(agentCfg) && !inBoundsPoolSlot(agentCfg, slot) {
			continue
		}
		if match != "" && match != agentCfg.QualifiedName() {
			return ""
		}
		match = agentCfg.QualifiedName()
	}
	return match
}

func resolvedSessionTemplate(bead beads.Bead, cfg *config.City) string {
	template := normalizedSessionTemplate(bead, cfg)
	if template != "" && (cfg == nil || findAgentByTemplate(cfg, template) != nil) {
		// normalizedSessionTemplate already returns the canonical qualified name
		// when an agent resolves, so this re-normalization is a defensive no-op
		// on that value (and still canonicalizes a non-canonical input).
		return normalizeAgentTemplateIdentity(cfg, template)
	}
	storedTemplate := sessionBeadStoredTemplate(bead)
	if storedTemplate == "" {
		return ""
	}
	if resolved := resolveLegacyPoolTemplate(cfg, storedTemplate); resolved != "" {
		return resolved
	}
	return storedTemplate
}

// resolvedSessionTemplateInfo is the session.Info mirror of resolvedSessionTemplate.
func resolvedSessionTemplateInfo(i sessionpkg.Info, cfg *config.City) string {
	template := normalizedSessionTemplateInfo(i, cfg)
	if template != "" && (cfg == nil || findAgentByTemplate(cfg, template) != nil) {
		return normalizeAgentTemplateIdentity(cfg, template)
	}
	storedTemplate := sessionBeadStoredTemplateInfo(i)
	if storedTemplate == "" {
		return ""
	}
	if resolved := resolveLegacyPoolTemplate(cfg, storedTemplate); resolved != "" {
		return resolved
	}
	return storedTemplate
}

func storedTemplateMatchesPoolTemplate(storedTemplate, template string, cfg *config.City) bool {
	storedTemplate = strings.TrimSpace(storedTemplate)
	template = strings.TrimSpace(template)
	if storedTemplate == "" || template == "" {
		return false
	}
	if agentTemplateIdentitiesEquivalent(cfg, storedTemplate, template) {
		return true
	}
	return resolveLegacyPoolTemplate(cfg, storedTemplate) == template
}

func createPoolSessionBead(
	sessFront *sessionpkg.Store,
	template string,
	now time.Time,
	identity poolSessionCreateIdentity,
) (sessionpkg.Info, error) {
	var raw beads.Store
	if sessFront != nil {
		raw = sessFront.Store().Store
	}
	return createPoolSessionBeadWithAlias(raw, template, nil, nil, now, identity, "")
}

// createPoolSessionBeadWithAlias creates a pool session bead and persists its
// session_name. For tmux_alias pools the runtime name is the resolved alias
// (a pure function of the identity); for unaliased pools it is
// PoolSessionName(template, beadID), and the identity-derived name is only the
// slot's lease. Either way a held identity fails the create outright — see
// errPoolSessionNameUnavailable.
func createPoolSessionBeadWithAlias(
	store beads.Store,
	template string,
	cfg *config.City,
	sessionBeads *sessionBeadSnapshot,
	now time.Time,
	identity poolSessionCreateIdentity,
	resolvedTmuxAlias string,
) (sessionpkg.Info, error) {
	if store == nil {
		return sessionpkg.Info{}, fmt.Errorf("session store unavailable for pool template %q", template)
	}
	deriveIdentity := identity
	deriveIdentity.AgentName = strings.TrimSpace(deriveIdentity.AgentName)
	if deriveIdentity.AgentName == "" {
		deriveIdentity.AgentName = template
	}
	identifiers, err := derivePoolSessionIdentifiers(cfg, template, deriveIdentity, resolvedTmuxAlias)
	if err != nil {
		return sessionpkg.Info{}, err
	}
	return createPoolSessionBeadWithIdentifiers(store, template, cfg, sessionBeads, sessionBeads, now, identity, identifiers)
}

// createPoolSessionBeadWithIdentifiers proves every derived runtime identifier
// available and creates the bead before returning. Guarded callers invoke this
// while holding the complete city-scoped identifier lock set; direct callers
// retain the same fail-closed availability contract without a city lock.
// availabilitySnapshot may be a wider frozen cross-store union, while
// writebackSnapshot remains the mutable primary snapshot that receives the new
// row. Keeping those roles distinct prevents a foreign holder from disappearing
// without losing same-build addInfo updates.
func createPoolSessionBeadWithIdentifiers(
	store beads.Store,
	template string,
	cfg *config.City,
	availabilitySnapshot *sessionBeadSnapshot,
	writebackSnapshot *sessionBeadSnapshot,
	now time.Time,
	identity poolSessionCreateIdentity,
	identifiers poolSessionIdentifiers,
) (sessionpkg.Info, error) {
	if store == nil {
		return sessionpkg.Info{}, fmt.Errorf("session store unavailable for pool template %q", template)
	}
	providedAgentName := strings.TrimSpace(identity.AgentName)
	agentName := providedAgentName
	if agentName == "" {
		agentName = template
	}
	identity.AgentName = agentName
	seg := identity.Segments
	segStart := seg.mark()
	availabilityErr := func() error {
		if identifiers.beadScoped {
			// Snapshot leg first: a holder the tick already sees must fail the
			// create closed even when the store scan below cannot answer.
			if err := ensurePoolIdentityNotHeldByOpenRow(nil, cfg, availabilitySnapshot, template, agentName); err != nil {
				return err
			}
		}
		if err := ensurePoolSessionIdentifiersAvailable(store, cfg, availabilitySnapshot, template, identity, identifiers); err != nil {
			return err
		}
		if identifiers.beadScoped {
			return ensurePoolIdentityNotHeldByOpenRow(store, cfg, nil, template, agentName)
		}
		return nil
	}()
	segStart = seg.since(poolCreateSegmentAvailability, segStart)
	if availabilityErr != nil {
		return sessionpkg.Info{}, availabilityErr
	}
	defer seg.since(poolCreateSegmentWrite, segStart)
	instanceToken := identity.InstanceToken
	if instanceToken == "" {
		instanceToken = sessionpkg.NewInstanceToken()
	}
	title := targetBasename(template)
	if providedAgentName != "" {
		title = agentName
	}
	explicitID := poolSessionExplicitBeadID(store, instanceToken)
	runtimeName := identifiers.sessionName
	if identifiers.beadScoped {
		// The runtime name carries the session bead ID so an operator (or a
		// reaper) can go from a live runtime straight to its bead. When the
		// store cannot pre-mint the ID, a placeholder is persisted and replaced
		// right after create (the pre-#5372 two-step).
		runtimeName = pendingPoolSessionName(template, instanceToken)
		if explicitID != "" {
			runtimeName = PoolSessionName(template, explicitID)
		}
	}
	meta := map[string]string{
		"template":                  template,
		"agent_name":                agentName,
		"state":                     string(sessionpkg.StateStartPending),
		"pending_create_claim":      "true",
		"pending_create_started_at": pendingCreateStartedAtNow(now),
		"session_origin":            "ephemeral",
		"generation":                "1",
		"continuation_epoch":        "1",
		"instance_token":            instanceToken,
		"session_name":              runtimeName,
		poolManagedMetadataKey:      boolMetadata(true),
	}
	if alias := strings.TrimSpace(identity.Alias); alias != "" {
		meta["alias"] = alias
	}
	if identity.Slot > 0 {
		meta["pool_slot"] = strconv.Itoa(identity.Slot)
	}
	for key, value := range identity.Metadata {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		meta[key] = strings.TrimSpace(value)
	}
	// Durable canonical-identity record (S19 Stage 2, WRITE-ONLY). Stamped AFTER
	// the identity.Metadata copy so a caller-supplied metadata entry can never
	// overwrite the config-resolved record — the canonical record is the one
	// authoritative identity (S2-3 honesty). The identity here is pool-resolved
	// config identity, so it is safe to stamp; agentName is non-empty. Slot is
	// coupled to the name.
	meta[sessionpkg.CanonicalInstanceNameMetadata] = agentName
	if identity.Slot > 0 {
		meta[sessionpkg.CanonicalPoolSlotMetadata] = strconv.Itoa(identity.Slot)
	}
	if identity.BeforeWrite != nil {
		if err := identity.BeforeWrite(explicitID); err != nil {
			return sessionpkg.Info{}, err
		}
	}
	// CreateSessionInfo projects the just-created bead (no post-create store.Get).
	// The session_name is already final in meta, so there is no second write.
	info, err := sessionFrontDoor(store).CreateSessionInfo(sessionpkg.CreateSpec{
		ID:        explicitID,
		Title:     title,
		AgentName: agentName,
		Metadata:  meta,
	})
	if err != nil {
		return sessionpkg.Info{}, poolCreateWriteError{err: err, rowID: explicitID}
	}
	if identifiers.beadScoped {
		if want := PoolSessionName(template, info.ID); info.SessionNameMetadata != want {
			if err := sessionFrontDoor(store).SetMarker(info.ID, "session_name", want); err != nil {
				// Nothing was started under the placeholder; closing as
				// failed_create releases the identity lease for the next tick.
				closeSeat(store, nil, info, closeWhy{reason: string(sessionpkg.StateFailedCreate), gate: closeRollback}, now, io.Discard)
				return sessionpkg.Info{}, poolCreateWriteError{err: err, rowID: info.ID, landed: true}
			}
			info = info.ApplyPatch(sessionpkg.MetadataPatch{"session_name": want})
		}
	}
	if writebackSnapshot != nil {
		writebackSnapshot.addInfo(info)
	}
	return info, nil
}

// ensurePoolIdentityNotHeldByOpenRow is the identity lease for the bead-scoped
// lane. With bead-ID runtime names the name itself no longer collides across
// generations, so what keeps a slot at ONE unconfirmed generation is that a
// fresh row may not be minted while an OPEN pool row of the same template and
// identity is still an unconfirmed create — pending-create, or failed-create
// whose runtime teardown has not been confirmed (releaseRowOwnedRuntime
// holds such a row open). This is the guarantee #5372 got from the
// identity-derived name collision (ga-vcjr9), keyed on the identity instead of
// the runtime name. Identities compare in their tmux-safe encoding, the same
// encoding the lock identifiers use, so two spellings of one slot collide.
//
// Settled rows (asleep, active) are deliberately not leases: the planner's slot
// occupancy already governs them, and a legacy asleep holder with no box must
// not stall its slot (TestPoolSessionCreate_LegacyBeadIDHolderDoesNotStallTheSlot).
func ensurePoolIdentityNotHeldByOpenRow(store beads.Store, cfg *config.City, snapshot *sessionBeadSnapshot, template, agentName string) error {
	agentName = strings.TrimSpace(agentName)
	if agentName == "" {
		return nil
	}
	want := poolIdentitySessionName(agentName, template)
	holds := func(info sessionpkg.Info) bool {
		lease, ok := poolIdentityLeaseOf(info)
		return ok && lease == want && poolIdentityLeaseTemplateMatches(info, cfg, template)
	}
	if snapshot != nil {
		for _, info := range snapshot.OpenInfos() {
			if holds(info) {
				return fmt.Errorf("%w: template %q identity %q held by open session %s", errPoolSessionNameUnavailable, template, agentName, info.ID)
			}
		}
	}
	if store == nil {
		return nil
	}
	infos, err := sessionpkg.ExactMetadataSessionCandidatesInfo(beads.SessionStore{Store: store}, false,
		map[string]string{"agent_name": agentName},
		map[string]string{"agent_name": want})
	if err != nil {
		return fmt.Errorf("checking pool identity %q for template %q: %w", agentName, template, err)
	}
	for _, info := range infos {
		if holds(info) {
			return fmt.Errorf("%w: template %q identity %q held by open session %s", errPoolSessionNameUnavailable, template, agentName, info.ID)
		}
	}
	return nil
}

// poolIdentityLeaseOf reports whether info holds a pool identity lease, and
// on which identity in its tmux-safe encoding: an open pool row that is still
// an unconfirmed create (start-pending, creating, or failed-create whose
// teardown is unconfirmed) with a concrete identity. Whether the lease covers a
// given template is poolIdentityLeaseTemplateMatches.
func poolIdentityLeaseOf(info sessionpkg.Info) (string, bool) {
	if info.Closed || !isPoolManagedSessionInfo(info) {
		return "", false
	}
	switch sessionpkg.State(strings.TrimSpace(info.MetadataState)) {
	case sessionpkg.StateStartPending, sessionpkg.StateCreating, sessionpkg.StateFailedCreate:
	default:
		return "", false
	}
	if strings.TrimSpace(info.AgentName) == "" {
		return "", false
	}
	// A non-empty identity encodes without its template.
	return poolIdentitySessionName(info.AgentName, ""), true
}

// poolIdentityLeaseTemplateMatches reports whether a lease-holding row counts
// against template: its stored template is empty or names template.
func poolIdentityLeaseTemplateMatches(info sessionpkg.Info, cfg *config.City, template string) bool {
	stored := strings.TrimSpace(info.Template)
	return stored == "" || storedTemplateMatchesPoolTemplate(stored, template, cfg)
}

// derivePoolSessionIdentifiers picks every identifier relevant to a fresh pool
// bead without consulting mutable store or snapshot state. The identifiers are a
// pure function of the pool's configured identity: the resolved tmux_alias
// (disambiguated by pool slot when the agent expands past the first one, since
// one alias cannot name two boxes), else the qualified instance name the
// planner derived from config and slot. For tmux_alias pools sessionName is the
// runtime name. For unaliased pools (beadScoped) it is only the identity lease
// and lock identifier; the runtime name is minted from the new bead's ID in
// createPoolSessionBeadWithIdentifiers.
func derivePoolSessionIdentifiers(cfg *config.City, template string, identity poolSessionCreateIdentity, resolvedTmuxAlias string) (poolSessionIdentifiers, error) {
	resolvedTmuxAlias, err := validateResolvedPoolTmuxAlias(template, resolvedTmuxAlias)
	if err != nil {
		return poolSessionIdentifiers{}, err
	}
	sessionName := resolvedTmuxAlias
	// identityName is the bare identity-derived name before any transient
	// step-aside. A transient slot's runtime name steps aside from it (…-pool),
	// so the runtime-name availability check below no longer covers the identity
	// itself; the guard after it re-asserts the identity on this unaliased lane.
	identityName := ""
	switch {
	case sessionName == "":
		identityName = poolIdentitySessionName(identity.AgentName, template)
		sessionName = poolRuntimeSessionName(cfg, identity.AgentName, template, identity.TransientSlot)
	case identity.Slot > 1:
		// Slot 1 keeps the bare alias; higher slots carry their slot number so
		// a multi-instance pool sharing one configured alias still maps each
		// slot onto its own stable box. Assemble the full logical name including
		// the "-<slot>" suffix, then shorten the whole thing: a tmux_alias valid
		// exactly at MaxExplicitSessionNameLen would otherwise overflow once the
		// suffix is appended and fail ValidateExplicitName below, locking that
		// slot out of creation forever. boundSessionNameLength is a no-op for the
		// common short alias, so ordinary names keep their exact form.
		sessionName = boundSessionNameLength(sessionName + "-" + strconv.Itoa(identity.Slot))
	}
	if _, err := sessionpkg.ValidateExplicitName(sessionName); err != nil {
		return poolSessionIdentifiers{}, fmt.Errorf("derived pool session_name for template %q: %w", template, err)
	}
	identifiers := poolSessionIdentifiers{
		sessionName:       sessionName,
		availabilityNames: []string{sessionName},
		beadScoped:        identityName != "",
	}
	// A transient slot's runtime name stepped aside from its bare identity, so
	// availability must also be proved for the identity itself. Another live
	// session already holding this concrete
	// identity must fail the slot closed, not mint a sibling box next to it
	// (ga-vcjr9 — the loser of a race for one identity is refused, guarded by
	// TestSelectOrCreateDependencyPoolSessionBead_BlocksWhenConcreteAliasTaken).
	// The config-reserved step-aside is deliberately exempt: there the pool is
	// meant to coexist with its configured named-session peer, which owns the
	// bare name by design.
	if identity.TransientSlot && identityName != "" && identityName != sessionName &&
		!configuredNamedSessionReservesRuntimeName(cfg, identityName) {
		identifiers.availabilityNames = append(identifiers.availabilityNames, identityName)
	}
	return identifiers, nil
}

// derivePoolSessionName is the availability-checking compatibility wrapper
// used by focused name tests for the storeless/configless path. Guarded
// production creates derive with their real config, acquire every corresponding
// lock, then call the same availability checker again inside that fence.
func derivePoolSessionName(template string, identity poolSessionCreateIdentity, resolvedTmuxAlias string, snapshot *sessionBeadSnapshot) (string, error) {
	identifiers, err := derivePoolSessionIdentifiers(nil, template, identity, resolvedTmuxAlias)
	if err != nil {
		return "", err
	}
	if err := ensurePoolSessionIdentifiersAvailable(nil, nil, snapshot, template, identity, identifiers); err != nil {
		return "", err
	}
	return identifiers.sessionName, nil
}

func ensurePoolSessionIdentifiersAvailable(
	store beads.Store,
	cfg *config.City,
	snapshot *sessionBeadSnapshot,
	template string,
	identity poolSessionCreateIdentity,
	identifiers poolSessionIdentifiers,
) error {
	for index, name := range identifiers.availabilityNames {
		claim := poolRuntimeNameClaim
		if identifiers.beadScoped && index == 0 {
			// A bead-scoped pool's first name is only its identity lease: the
			// runtime name comes from the new bead's ID.
			claim = poolIdentityLeaseClaim
		}
		if err := ensurePoolSessionNameAvailable(store, cfg, snapshot, name, identity.AgentName, claim); err != nil {
			if errors.Is(err, sessionpkg.ErrSessionNameExists) {
				if index == 0 {
					return fmt.Errorf("%w: template %q identity %q wants %q: %w", errPoolSessionNameUnavailable, template, identity.AgentName, name, err)
				}
				return fmt.Errorf("%w: template %q identity %q already held as %q: %w", errPoolSessionNameUnavailable, template, identity.AgentName, name, err)
			}
			return fmt.Errorf("checking pool runtime identifier %q for template %q: %w", name, template, err)
		}
	}
	return nil
}

// ensurePoolSessionNameAvailable answers whether a fresh pool bead may claim
// name. selfOwner is the pool's own configured identity: without it the
// reservation checks in internal/session cannot tell "this identity reclaiming
// its own runtime name" from "a stranger squatting it", and they reject the
// pool's own name forever (the config-reservation and identifier-collision
// lanes both key off it).
func ensurePoolSessionNameAvailable(store beads.Store, cfg *config.City, snapshot *sessionBeadSnapshot, name, selfOwner string, claim poolNameClaim) error {
	if openSessionNameTaken(snapshot, name) {
		return fmt.Errorf("%w: %q conflicts with live pool snapshot", sessionpkg.ErrSessionNameExists, name)
	}
	sessions := beads.SessionStore{Store: store}
	if claim == poolIdentityLeaseClaim {
		return sessionpkg.EnsurePoolIdentityLeaseAvailableWithConfig(sessions, cfg, name, selfOwner)
	}
	return sessionpkg.EnsureSessionNameAvailableWithConfigForOwner(sessions, cfg, name, "", selfOwner)
}

// poolNameClaim is what a fresh pool bead claims with a name it must prove
// available.
type poolNameClaim int

const (
	// poolRuntimeNameClaim is a runtime session name, held by every open
	// session identifier that matches it.
	poolRuntimeNameClaim poolNameClaim = iota
	// poolIdentityLeaseClaim is a bead-scoped pool's identity lease, which is
	// not a runtime name. An open manual session holds it only through a name
	// it explicitly claimed (session_name or alias), not through the
	// identifiers derived from the template it was started from.
	poolIdentityLeaseClaim
)

// poolRuntimeSessionName is the identity-derived name for a pool instance with
// no configured tmux_alias. Since v1.5.0 it is the slot's identity lease and
// lock identifier, not the persisted runtime name (that is PoolSessionName,
// bead-ID scoped); rows minted by pre-release builds may still carry it as
// their session_name. It is poolIdentitySessionName, except that it steps
// aside onto a distinct "<name>-pool" name — still identity-derived, still free
// of the bead ID — in two cases:
//
//   - the pool instance shares an agent that is ALSO a configured named
//     session's template, so poolIdentitySessionName would land on the name
//     config reserves for the named session; or
//   - transientSlot is true, meaning identityName is a transient pool slot
//     ("pooled-1") rather than an occupant identity. clearPoolTemplateRuntimeIdentity
//     puts GC_AGENT on the session name, so the name must not BE the slot or the
//     slot leaks into the identity channel (#5241; the transient sibling of the
//     ga-vcjr9 pod leak). Namepool and canonical-singleton pools are not
//     transient, so they keep the bare identity-derived name.
func poolRuntimeSessionName(cfg *config.City, identityName, template string, transientSlot bool) string {
	name := poolIdentitySessionName(identityName, template)
	if transientSlot || configuredNamedSessionReservesRuntimeName(cfg, name) {
		// Fold the suffix into the length bound: poolIdentitySessionName already
		// clamped name to MaxExplicitSessionNameLen, so appending the suffix to a
		// boundary-length identity would overflow and fail ValidateExplicitName on
		// the create path. boundSessionNameLength is a no-op for the common short
		// name, so ordinary pools keep the exact "<name>-pool" step-aside form; a
		// boundary-length identity shortens deterministically to a distinct, valid
		// name that still steps aside from the reserved runtime name.
		name = boundSessionNameLength(name + poolRuntimeNameSuffix)
	}
	return name
}

// configuredNamedSessionReservesRuntimeName reports whether name is the runtime
// session name config reserves for some configured named session. It mirrors
// the reservation loop in session.ensureConfiguredSessionNameAvailable so the
// pool can step aside before that check rejects it.
func configuredNamedSessionReservesRuntimeName(cfg *config.City, name string) bool {
	if cfg == nil || strings.TrimSpace(name) == "" {
		return false
	}
	for _, named := range cfg.NamedSessions {
		reserved := strings.TrimSpace(named.QualifiedName())
		if reserved == "" {
			continue
		}
		if config.NamedSessionRuntimeName(cfg.EffectiveCityName(), cfg.Workspace, reserved) == name {
			return true
		}
	}
	return false
}

func validateResolvedPoolTmuxAlias(template, resolvedTmuxAlias string) (string, error) {
	resolvedTmuxAlias = strings.TrimSpace(resolvedTmuxAlias)
	if resolvedTmuxAlias == "" {
		return "", nil
	}
	validated, err := sessionpkg.ValidateExplicitName(resolvedTmuxAlias)
	if err != nil {
		return "", fmt.Errorf("tmux_alias for pool template %q resolved to invalid session name: %w", template, err)
	}
	return validated, nil
}

// openSessionNameTaken reports whether any open session bead in the snapshot
// already advertises name as its session_name.
//
// An OPEN bead holds its name even when its state is failed_create: the
// pending-create lease has not expired, the desired-state map is keyed by
// session name, and handing the name out twice collapses the two beads onto one
// entry. The rollback closes the bead, and a closed one is not in this snapshot,
// so the retry the rollback exists to enable gets the name back on the next
// tick.
func openSessionNameTaken(snapshot *sessionBeadSnapshot, name string) bool {
	if snapshot == nil || strings.TrimSpace(name) == "" {
		return false
	}
	for _, b := range snapshot.OpenInfos() {
		if strings.TrimSpace(b.SessionNameMetadata) == name {
			return true
		}
	}
	return false
}

func poolSessionExplicitBeadID(store beads.Store, instanceToken string) string {
	prefixStore, ok := store.(explicitBeadIDStore)
	if !ok {
		return ""
	}
	prefix := strings.Trim(strings.TrimSpace(prefixStore.IDPrefix()), "-")
	instanceToken = strings.TrimSpace(instanceToken)
	if prefix == "" || instanceToken == "" {
		return ""
	}
	return prefix + "-session-" + instanceToken
}

// resolveSessionName returns the session name for a qualified agent name.
// When a bead store is available, it looks up an existing session bead and
// returns its session_name metadata. When no bead is found (or no store is
// available), it falls back to the legacy SessionNameFor function.
//
// templateName is the base config template name (e.g., "worker" for pool
// instance "worker-1"). For non-pool agents, templateName == qualifiedName.
//
// Results are cached in p.beadNames for the duration of the build cycle.
func (p *agentBuildParams) resolveSessionName(qualifiedName, _ string) string {
	// Check cache first.
	if sn, ok := p.beadNames[qualifiedName]; ok {
		return sn
	}

	// Try bead store lookup if available.
	if p.sessionBeads != nil {
		sn := p.sessionBeads.FindSessionNameByTemplate(qualifiedName)
		if sn != "" {
			p.beadNames[qualifiedName] = sn
			return sn
		}
	}
	if p.beadStore != nil {
		sn := findSessionNameByTemplate(p.beadStore, qualifiedName)
		if sn != "" {
			p.beadNames[qualifiedName] = sn
			return sn
		}
	}

	// No bead found (or no store) → legacy path.
	sn := agent.SessionNameFor(p.cityName, qualifiedName, p.sessionTemplate)
	p.beadNames[qualifiedName] = sn
	return sn
}

// sessionNameFromBeadID derives the tmux session name from a bead ID.
// This is the universal naming convention: "s-" + beadID with "/" replaced.
func sessionNameFromBeadID(beadID string) string {
	return "s-" + strings.ReplaceAll(beadID, "/", "--")
}

func sessionBeadAgentName(bead beads.Bead) string {
	if bead.Metadata["agent_name"] != "" {
		return bead.Metadata["agent_name"]
	}
	for _, label := range bead.Labels {
		if strings.HasPrefix(label, "agent:") {
			return strings.TrimPrefix(label, "agent:")
		}
	}
	return ""
}

// sessionBeadAgentNameInfo is the session.Info mirror of sessionBeadAgentName:
// agent_name metadata (untrimmed), then the agent:<name> label fallback.
func sessionBeadAgentNameInfo(i sessionpkg.Info) string {
	return sessionpkg.AgentNameInfo(i)
}

// sessionAgentMetricIdentity resolves the stable agent-identity label for the
// gc.agent.* lifecycle counters from a session bead. It mirrors the start
// path's tp.DisplayName() value space so stop and quarantine metrics join the
// start, crash, idle-kill, and max-age-kill counters:
//
//  1. agent_name metadata (the pool instance or qualified agent identity),
//  2. the agent: label (legacy aliased beads),
//  3. the configured pool-instance identity for legacy aliasless pooled beads
//     (namepool-aware via pooledFallbackIdentity when cfg resolves the agent),
//  4. the bare template as a last resort.
//
// cfg may be nil on call paths that only ever see beads carrying agent_name
// (manual kill, handoff); step 3 then degrades to the "<template>-<pool_slot>"
// synthesis, which already joins the start path for non-themed pools.
//
// The runtime session_name is intentionally excluded: it lives in a sanitized
// value space (/ -> --, . -> __) that cannot be joined against the agent
// identity used by starts, crashes, idle kills, and max-age kills.
func sessionAgentMetricIdentity(bead beads.Bead, cfg *config.City) string {
	if identity := sessionBeadAgentName(bead); identity != "" {
		return identity
	}
	if pooled := pooledFallbackIdentity(bead, cfg); pooled != "" {
		return pooled
	}
	return bead.Metadata["template"]
}

// pooledFallbackIdentity reconstructs the start-path instance identity for a
// legacy aliasless pooled session bead (template + pool_slot, no agent_name and
// no agent: label). When cfg resolves the bead's configured agent it reuses
// poolInstanceIdentity — the same derivation buildDesiredState uses for the
// start counter — so a namepool-themed pool instance records its themed
// identity (e.g. "rig/fenrir") instead of a non-joinable "rig/dog-3", and a
// canonical-singleton pool records its base identity instead of a phantom
// "rig/dog-1". Without cfg it falls back to the "<template>-<pool_slot>"
// synthesis, which already joins the start path for non-themed pools. Returns
// "" when the bead carries no pool_slot (it is not a pooled bead).
func pooledFallbackIdentity(bead beads.Bead, cfg *config.City) string {
	template := bead.Metadata["template"]
	slot := bead.Metadata["pool_slot"]
	if template == "" || slot == "" {
		return ""
	}
	if cfg != nil {
		if agent := findAgentByTemplate(cfg, template); agent != nil {
			if n, err := strconv.Atoi(strings.TrimSpace(slot)); err == nil {
				if _, qualifiedInstance := poolInstanceIdentity(agent, n, nil); qualifiedInstance != "" {
					return qualifiedInstance
				}
			}
		}
	}
	return template + "-" + slot
}

// sessionAgentMetricIdentityInfo is the session.Info sibling of
// sessionAgentMetricIdentity, reading typed Info fields instead of raw bead
// metadata. Equivalence-proven.
func sessionAgentMetricIdentityInfo(info sessionpkg.Info, cfg *config.City) string {
	if identity := sessionBeadAgentNameInfo(info); identity != "" {
		return identity
	}
	if pooled := pooledFallbackIdentityInfo(info, cfg); pooled != "" {
		return pooled
	}
	return info.Template
}

// pooledFallbackIdentityInfo is the session.Info sibling of
// pooledFallbackIdentity. Equivalence-proven.
func pooledFallbackIdentityInfo(info sessionpkg.Info, cfg *config.City) string {
	template := info.Template
	slot := info.PoolSlot
	if template == "" || slot == "" {
		return ""
	}
	if cfg != nil {
		if agent := findAgentByTemplate(cfg, template); agent != nil {
			if n, err := strconv.Atoi(strings.TrimSpace(slot)); err == nil {
				if _, qualifiedInstance := poolInstanceIdentity(agent, n, nil); qualifiedInstance != "" {
					return qualifiedInstance
				}
			}
		}
	}
	return template + "-" + slot
}

// sessionAgentMetricIdentityByName resolves the gc.agent.* identity label for a
// session referenced by its runtime session name, loading the session bead to
// read its identity metadata. Returns "" when the store is unavailable or the
// bead cannot be resolved. The handoff caller operates on a named session whose
// bead carries agent_name, so the namepool-aware pooled fallback is unreachable
// and cfg is intentionally nil here.
func sessionAgentMetricIdentityByName(store beads.Store, sessionName string) string {
	if store == nil {
		return ""
	}
	id, err := resolveSessionID(store, sessionName)
	if err != nil {
		return ""
	}
	bead, err := store.Get(id)
	if err != nil {
		return ""
	}
	return sessionAgentMetricIdentity(bead, nil)
}

func normalizedSessionTemplate(bead beads.Bead, cfg *config.City) string {
	template := bead.Metadata["template"]
	if cfg == nil {
		return template
	}
	if template != "" {
		if agent := findAgentByTemplate(cfg, template); agent != nil {
			return agent.QualifiedName()
		}
	}
	agentName := sessionBeadAgentName(bead)
	if agentName != "" {
		if resolved := resolvedTemplateForIdentity(agentName, cfg); resolved != "" {
			return resolved
		}
	}
	if resolved := resolvedTemplateForIdentity(strings.TrimSpace(bead.Metadata["alias"]), cfg); resolved != "" {
		return resolved
	}
	return template
}

// normalizedSessionTemplateInfo is the session.Info mirror of normalizedSessionTemplate.
func normalizedSessionTemplateInfo(i sessionpkg.Info, cfg *config.City) string {
	template := i.Template
	if cfg == nil {
		return template
	}
	if template != "" {
		if agent := findAgentByTemplate(cfg, template); agent != nil {
			return agent.QualifiedName()
		}
	}
	agentName := sessionBeadAgentNameInfo(i)
	if agentName != "" {
		if resolved := resolvedTemplateForIdentity(agentName, cfg); resolved != "" {
			return resolved
		}
	}
	if resolved := resolvedTemplateForIdentity(strings.TrimSpace(i.Alias), cfg); resolved != "" {
		return resolved
	}
	return template
}

// findSessionNameByTemplate searches for an open session bead with the given
// template and returns its session_name metadata. Returns "" if not found.
// Pool instance beads (those with pool_slot metadata) are skipped to prevent
// a template query like "worker" from matching pool instance "worker-1".
//
// To avoid ambiguity between managed agent beads (created by syncSessionBeads)
// and ad-hoc session beads (created by gc session new), the function prefers
// beads with an agent_name field matching the query. If no agent_name match
// is found, falls back to template/common_name matching.
func findSessionNameByTemplate(store beads.Store, template string) string {
	template = strings.TrimSpace(template)
	if store == nil || template == "" {
		return ""
	}
	if sn := findSessionNameByMetadata(store, "agent_name", template, true); sn != "" {
		return sn
	}
	if sn := findSessionNameByAgentLabel(store, template); sn != "" {
		return sn
	}
	if sn := findSessionNameByMetadata(store, "template", template, false); sn != "" {
		return sn
	}
	return findSessionNameByMetadata(store, "common_name", template, false)
}

func findSessionNameByAgentLabel(store beads.Store, template string) string {
	items, err := store.List(beads.ListQuery{Label: "agent:" + template})
	if err != nil {
		return ""
	}
	return chooseSessionNameForTemplate(store, items, true, "", "", template)
}

func findSessionNameByMetadata(store beads.Store, key, value string, agentNameMatch bool) string {
	items, err := sessionpkg.ExactMetadataSessionCandidates(beads.SessionStore{Store: store}, false, map[string]string{key: value})
	if err != nil {
		return ""
	}
	return chooseSessionNameForTemplate(store, items, agentNameMatch, key, value, value)
}

func chooseSessionNameForTemplate(store beads.Store, items []beads.Bead, agentNameMatch bool, key, value, queryTemplate string) string {
	var fallback string
	var canonicalPoolFallback string
	for _, b := range items {
		if !sessionpkg.IsSessionBeadOrRepairable(b) || b.Status == "closed" {
			continue
		}
		sessionpkg.RepairEmptyType(beads.SessionStore{Store: store}, &b)
		if key != "" && strings.TrimSpace(b.Metadata[key]) != value {
			continue
		}
		canonicalPoolManaged := isCanonicalPoolManagedSessionBeadForTemplate(b, queryTemplate)
		if agentNameMatch && isPoolManagedSessionBead(b) && sessionBeadAgentName(b) == b.Metadata["template"] && !canonicalPoolManaged {
			continue
		}
		if !agentNameMatch && isPoolManagedSessionBead(b) {
			continue
		}
		sessionName := strings.TrimSpace(b.Metadata["session_name"])
		if sessionName == "" {
			continue
		}
		if strings.TrimSpace(b.Metadata["configured_named_identity"]) != "" {
			return sessionName
		}
		if canonicalPoolManaged {
			if canonicalPoolFallback == "" {
				canonicalPoolFallback = sessionName
			}
			continue
		}
		if fallback == "" {
			fallback = sessionName
		}
	}
	if fallback == "" {
		return canonicalPoolFallback
	}
	return fallback
}

// lookupSessionName resolves a qualified agent name to its bead-derived
// session name by querying the bead store. Returns the session name and
// true if found, or ("", false) if no matching session bead exists.
//
// This is the CLI-facing equivalent of agentBuildParams.resolveSessionName,
// for use by commands that don't go through buildDesiredState.
func lookupSessionName(store beads.Store, qualifiedName string) (string, bool) {
	if store == nil {
		return "", false
	}
	sn := findSessionNameByTemplate(store, qualifiedName)
	if sn != "" {
		return sn, true
	}
	return "", false
}

// lookupSessionNameOrLegacy resolves a qualified agent name to its session
// name. Tries the bead store first; falls back to the legacy SessionNameFor
// function if no bead is found.
func lookupSessionNameOrLegacy(store beads.Store, cityName, qualifiedName, sessionTemplate string) string {
	if sn, ok := lookupSessionName(store, qualifiedName); ok {
		return sn
	}
	return agent.SessionNameFor(cityName, qualifiedName, sessionTemplate)
}

// lookupPoolSessionNames returns bead-backed session names for pool instances
// under the given template-qualified agent. The result maps the logical
// instance qualified name (for example "frontend/worker-1") to the actual
// runtime session name.
type poolLookupCandidate struct {
	sessionName         string
	score               int
	stateRank           int
	ownsPoolSessionName bool
}

// poolLookupCandidateStateRankInfo ranks a pool-lookup candidate by its raw
// MetadataState (via sessionMetadataStateInfo): active outranks creating/
// start-pending, which outrank everything else.
func poolLookupCandidateStateRankInfo(i sessionpkg.Info) int {
	switch sessionMetadataStateInfo(i) {
	case "active":
		return 2
	case "creating", string(sessionpkg.StateStartPending):
		return 1
	default:
		return 0
	}
}

func poolLookupCandidatesEquivalent(a, b poolLookupCandidate) bool {
	return a.score == b.score &&
		a.stateRank == b.stateRank &&
		a.ownsPoolSessionName == b.ownsPoolSessionName
}

func lookupPoolSessionNameCandidates(store beads.Store, template string, cfg *config.City, cfgAgent *config.Agent) (map[string][]poolLookupCandidate, error) {
	result := make(map[string][]poolLookupCandidate)
	if store == nil {
		return result, nil
	}
	all, err := sessionFrontDoor(store).ListAll(sessionpkg.ListAllOptions{})
	if err != nil {
		return result, err
	}
	for _, info := range all {
		// ListAll already filters via IsSessionBeadOrRepairable and excludes closed.
		if info.Closed {
			continue
		}
		if isFailedCreateSessionInfo(info) {
			continue
		}
		if isNamedSessionInfo(info) || isManualSessionInfoForAgent(info, cfgAgent) {
			continue
		}
		storedTemplateMatches := storedTemplateMatchesPoolTemplate(sessionBeadStoredTemplateInfo(info), template, cfg)
		resolveSlot := func(identity string) int {
			if cfgAgent != nil {
				return resolvePersistedPoolIdentitySlot(cfgAgent, storedTemplateMatches, identity)
			}
			return 0
		}
		qualifiedInstanceName := func(slot int) string {
			if cfgAgent != nil {
				return cfgAgent.QualifiedInstanceName(poolInstanceName(cfgAgent.Name, slot, cfgAgent))
			}
			return template + "-" + strconv.Itoa(slot)
		}
		agentSlot := resolveSlot(sessionBeadAgentNameInfo(info))
		aliasSlot := resolveSlot(strings.TrimSpace(info.Alias))
		sessionName := strings.TrimSpace(info.SessionNameMetadata)
		sessionNameSlot := 0
		if storedTemplateMatches && strings.TrimSpace(info.Alias) == "" && !infoOwnsPoolSessionName(info) {
			sessionNameSlot = resolveSlot(sessionName)
		}
		if cfgAgent != nil && poolSlotHasConfiguredBound(cfgAgent) && !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
			if agentSlot > 0 && !inBoundsPoolSlot(cfgAgent, agentSlot) {
				agentSlot = 0
			}
			if aliasSlot > 0 && !inBoundsPoolSlot(cfgAgent, aliasSlot) {
				aliasSlot = 0
			}
			if sessionNameSlot > 0 && !inBoundsPoolSlot(cfgAgent, sessionNameSlot) {
				sessionNameSlot = 0
			}
		}
		if !storedTemplateMatches && agentSlot == 0 && aliasSlot == 0 {
			continue
		}
		if sessionName == "" {
			continue
		}
		agentName := sessionBeadAgentNameInfo(info)
		canonicalPoolManaged := cfgAgent.UsesCanonicalSingletonPoolIdentity() && isCanonicalPoolManagedSessionInfoForTemplate(info, template)
		staleCanonicalSingletonSlot := 0
		if cfgAgent.UsesCanonicalSingletonPoolIdentity() && isPoolManagedSessionInfo(info) && !canonicalPoolManaged {
			switch {
			case agentSlot > 0:
				staleCanonicalSingletonSlot = agentSlot
			case aliasSlot > 0:
				staleCanonicalSingletonSlot = aliasSlot
			case sessionNameSlot > 0:
				staleCanonicalSingletonSlot = sessionNameSlot
			default:
				if slot, err := strconv.Atoi(strings.TrimSpace(info.PoolSlot)); err == nil && slot > 0 {
					staleCanonicalSingletonSlot = slot
				}
			}
			if staleCanonicalSingletonSlot == 0 {
				continue
			}
		}
		switch {
		case canonicalPoolManaged:
			agentName = template
		case staleCanonicalSingletonSlot > 0:
			agentName = qualifiedInstanceName(staleCanonicalSingletonSlot)
		case storedTemplateMatches && (agentName == template || agentName == targetBasename(template)):
			agentName = ""
		}
		switch {
		case agentSlot > 0:
			agentName = qualifiedInstanceName(agentSlot)
		case aliasSlot > 0:
			agentName = qualifiedInstanceName(aliasSlot)
		case sessionNameSlot > 0:
			agentName = qualifiedInstanceName(sessionNameSlot)
		case agentName == "" && storedTemplateMatches && strings.TrimSpace(info.PoolSlot) != "":
			if slot, err := strconv.Atoi(strings.TrimSpace(info.PoolSlot)); err == nil && slot > 0 {
				if cfgAgent == nil || !poolSlotHasConfiguredBound(cfgAgent) || inBoundsPoolSlot(cfgAgent, slot) {
					agentName = qualifiedInstanceName(slot)
				}
			}
		}
		if agentName == "" {
			continue
		}
		score := 0
		if strings.TrimSpace(info.PoolSlot) != "" {
			score += 2
		}
		if strings.TrimSpace(info.Template) == template {
			score++
		}
		if agentSlot > 0 {
			score += 2
		}
		if aliasSlot > 0 {
			score++
		}
		candidate := poolLookupCandidate{
			sessionName:         sessionName,
			score:               score,
			stateRank:           poolLookupCandidateStateRankInfo(info),
			ownsPoolSessionName: infoOwnsPoolSessionName(info),
		}
		existing := result[agentName]
		replaced := false
		for idx := range existing {
			if existing[idx].sessionName != sessionName {
				continue
			}
			if candidate.score > existing[idx].score ||
				(candidate.score == existing[idx].score && candidate.stateRank > existing[idx].stateRank) ||
				(candidate.score == existing[idx].score && candidate.stateRank == existing[idx].stateRank && candidate.ownsPoolSessionName && !existing[idx].ownsPoolSessionName) {
				existing[idx] = candidate
			}
			replaced = true
			break
		}
		if !replaced {
			existing = append(existing, candidate)
		}
		result[agentName] = existing
	}
	for agentName, candidates := range result {
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].score != candidates[j].score {
				return candidates[i].score > candidates[j].score
			}
			if candidates[i].stateRank != candidates[j].stateRank {
				return candidates[i].stateRank > candidates[j].stateRank
			}
			if candidates[i].ownsPoolSessionName != candidates[j].ownsPoolSessionName {
				return candidates[i].ownsPoolSessionName
			}
			return candidates[i].sessionName < candidates[j].sessionName
		})
		result[agentName] = candidates
	}
	return result, nil
}

func lookupPoolSessionNames(store beads.Store, cfg *config.City, cfgAgent *config.Agent) (map[string]string, error) {
	template := ""
	if cfgAgent != nil {
		template = cfgAgent.QualifiedName()
	}
	candidates, err := lookupPoolSessionNameCandidates(store, template, cfg, cfgAgent)
	if err != nil {
		return nil, err
	}
	result := make(map[string]string, len(candidates))
	for agentName, ranked := range candidates {
		if len(ranked) == 0 {
			continue
		}
		if len(ranked) > 1 && poolLookupCandidatesEquivalent(ranked[0], ranked[1]) && ranked[0].sessionName != ranked[1].sessionName {
			continue
		}
		result[agentName] = ranked[0].sessionName
	}
	return result, nil
}
