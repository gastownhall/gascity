package main

import (
	"strings"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// hookSessionIdentity is the identity a hook invocation's work query reads as:
// in a session's template context, the runtime's own environment; otherwise,
// the resolved agent. Each value is taken from its source. cmdHook writes them
// into the work query's environment overrides (writeQueryEnv) and derives who
// the claim is recorded and matched as from them (claimant), never from
// overrides: that map also carries the store's credentials (the projected
// Dolt password), so nothing a claim records, matches on, or keys a memo by
// may be read back out of it.
type hookSessionIdentity struct {
	// alias is the runtime's own alias, the identity a claim is recorded
	// under.
	alias string
	// collapsed is the canonical identity a single-slot pool session the
	// supervisor collapsed serves, or "" (hookClaimCollapsedIdentity).
	collapsed string
	// sessionID, origin and template are the session's GC_SESSION_ID,
	// GC_SESSION_ORIGIN and GC_TEMPLATE, all empty outside a session.
	sessionID, origin, template string
}

// hookSessionIdentityFor reads the identity of a hook invocation for agent a:
// from getenv in a session's template context, else the resolved agent's
// name. fencedSession is the session row the claim fence read, nil on the
// discovery door, which collapses nothing.
func hookSessionIdentityFor(a *config.Agent, sessionTemplateContext bool, fencedSession *session.Info, resolvedAgentName string, getenv func(string) string) hookSessionIdentity {
	if !sessionTemplateContext {
		return hookSessionIdentity{alias: resolvedAgentName}
	}
	alias := getenv("GC_ALIAS")
	return hookSessionIdentity{
		alias: alias,
		// The work query's assigned tiers walk $GC_SESSION_ID $GC_SESSION_NAME
		// $GC_ALIAS; a session serving a collapsed identity must look up that
		// identity's assignments too. The recorded claim assignee still comes
		// from the runtime's own env (alias).
		collapsed: hookClaimCollapsedIdentity(a, fencedSession, alias),
		sessionID: getenv("GC_SESSION_ID"),
		origin:    getenv("GC_SESSION_ORIGIN"),
		template:  getenv("GC_TEMPLATE"),
	}
}

// writeQueryEnv writes the identity entries of the work query's environment
// into overrides: $GC_ALIAS is the collapsed identity a session serves, else
// its own alias.
func (id hookSessionIdentity) writeQueryEnv(overrides map[string]string) {
	queryAlias := id.alias
	if id.collapsed != "" {
		queryAlias = id.collapsed
	}
	overrides["GC_ALIAS"] = queryAlias
	overrides["GC_SESSION_ID"] = id.sessionID
	overrides["GC_SESSION_ORIGIN"] = id.origin
	overrides["GC_TEMPLATE"] = id.template
}

// hookClaimant is who a hook invocation claims as: the session id, the
// assignee a claim is recorded under, the identities whose work it adopts,
// and the route targets whose unassigned work it claims.
type hookClaimant struct {
	sessionID  string
	assignee   string
	identities []string
	routes     []string
}

// claimant derives who the invocation claims as from its identity, for agent
// a resolved as resolvedAgentName and queried as agentForQuery, in the session
// named sessionForQuery.
func (id hookSessionIdentity) claimant(a *config.Agent, agentForQuery, resolvedAgentName, sessionForQuery string) hookClaimant {
	// The stale-session fence already ran before agent resolution; this
	// sessionID feeds only the claim/visibility assignee identity.
	sessionID := strings.TrimSpace(id.sessionID)
	sessionName := strings.TrimSpace(sessionForQuery)
	// The claim is RECORDED under the runtime's own identity (alias, not a
	// collapsed identity the query env may carry), so liveness readers keep
	// resolving the assignee to this exact session.
	alias := strings.TrimSpace(id.alias)
	assignee := hookClaimAssigneeIdentity(alias, sessionID, agentForQuery, resolvedAgentName, sessionName, id.origin)
	// IdentityCandidates governs ADOPTION of already-owned in_progress/open
	// work (hookClaimExistingAssignment, claimFirstReadyHookAssignment, and
	// the display path's hookCandidateVisible own-work check); it must be
	// scoped to this session's OWN runtime identity, never the bare pool
	// template. A suffixed pool worker resolves config via the GC_TEMPLATE
	// fallback, so resolvedAgentName == a.QualifiedName() is the bare
	// template, which is ALSO the [[named_session]] holder's identity —
	// including it let a suffixed worker adopt the holder's in_progress bead
	// (ga-80pen8). The bare template stays in RouteTargets, which governs
	// FRESH claims of UNASSIGNED routed work. The canonical slot / named
	// holder keep it via `alias` (GC_ALIAS == qualified bare name); only
	// suffixed workers drop it. A single-slot pool session the supervisor
	// collapsed onto the canonical identity serves that identity, so it adopts
	// its assignments too (hookClaimCollapsedIdentity) — on the --claim door
	// only: fencedSession is loaded inside opts.Claim, so on the discovery door
	// the collapsed identity is "" and neither the query env nor these
	// candidates carry it.
	return hookClaimant{
		sessionID: sessionID,
		assignee:  assignee,
		identities: hookClaimIdentityCandidates(
			assignee,
			sessionID,
			sessionName,
			alias,
			agentForQuery,
			id.collapsed,
		),
		routes: hookClaimRouteTargets(hookClaimPrimaryRouteTarget(a), resolvedAgentName, strings.TrimSpace(id.template)),
	}
}
