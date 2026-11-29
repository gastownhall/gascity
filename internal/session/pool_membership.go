package session

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"strings"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/config"
)

// The helpers below mirror cmd/gc's PoolSessionName, poolIdentitySessionName,
// boundSessionNameLength, poolRuntimeSessionName and
// configuredNamedSessionReservesRuntimeName. cmd/gc's allocator decide is
// //gc:pure and cannot call into this package without widening v2purity's
// reviewed baseline, so the allocator keeps its own copies and
// TestPoolMemberInfoMatchesCollapsedSingletonPredicate pins the two sets together.

// poolRuntimeNameSuffix is the step-aside suffix of a pool runtime name that
// would otherwise land on a name config reserves for a named session.
const poolRuntimeNameSuffix = "-pool"

// poolSessionName is the bead-ID-scoped runtime name of an unaliased pool
// session: {basename(template)}-{beadID}.
func poolSessionName(template, beadID string) string {
	base := path.Base(template)
	return agent.SanitizeQualifiedNameForSession(base) + "-" + beadID
}

// poolIdentitySessionName is the tmux-safe encoding of a pool instance's
// resolved identity, a pure function of it.
func poolIdentitySessionName(identity, template string) string {
	base := strings.TrimSpace(identity)
	if base == "" {
		base = TargetBasename(template)
	}
	if base == "" {
		base = "pool"
	}
	return boundSessionNameLength(agent.SanitizeQualifiedNameForSession(base))
}

// boundSessionNameLength keeps a derived name inside the explicit-name length
// limit; the shortened form carries a digest of the full name.
func boundSessionNameLength(name string) string {
	if len(name) <= MaxExplicitSessionNameLen {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	suffix := "-" + hex.EncodeToString(sum[:])[:10]
	return name[:MaxExplicitSessionNameLen-len(suffix)] + suffix
}

// poolRuntimeSessionName is the identity-derived runtime name of a pool
// instance, free of the bead ID, stepping aside onto "<name>-pool" when the
// bare name is reserved for a configured named session or the slot is
// transient.
func poolRuntimeSessionName(cfg *config.City, identityName, template string, transientSlot bool) string {
	name := poolIdentitySessionName(identityName, template)
	if transientSlot || configuredNamedSessionReservesRuntimeName(cfg, name) {
		name = boundSessionNameLength(name + poolRuntimeNameSuffix)
	}
	return name
}

// configuredNamedSessionReservesRuntimeName reports whether name is the
// runtime session name config reserves for some configured named session.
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

// OriginInfo is the session origin of i: the stored session_origin, else the
// origin its markers imply ("named", "manual" or "ephemeral"), else "".
func OriginInfo(i Info) string {
	if origin := strings.TrimSpace(i.SessionOrigin); origin != "" {
		return origin
	}
	switch {
	case i.ConfiguredNamedSession:
		return "named"
	case i.ManualSessionMetadata == "true":
		return "manual"
	case i.PoolManaged, strings.TrimSpace(i.PoolSlot) != "", i.DependencyOnly:
		return "ephemeral"
	}
	template := strings.TrimSpace(i.Template)
	if template == "" {
		return ""
	}
	if PoolSlotFromName(strings.TrimSpace(AgentNameInfo(i)), template) > 0 ||
		PoolSlotFromName(strings.TrimSpace(i.SessionNameMetadata), template) > 0 {
		return "ephemeral"
	}
	return ""
}

// PoolMemberInfo reports whether i is a member of its template's pool: it
// carries a pool marker (pool_managed, pool_slot or an ephemeral origin), or
// it is a canonical-singleton pool seat that a configured named session of
// the same template took over (collapsedCanonicalSingletonPoolInfo). A named
// or manual session that merely shares the template is not a member.
//
// cfg may be nil, when the city config cannot be loaded: the markers and the
// bead-ID-scoped runtime name then decide. Every surface that reports pool
// membership (the API session responses and `gc session list --json`) goes
// through this one function so they cannot disagree.
func PoolMemberInfo(i Info, cfg *config.City) bool {
	if OriginInfo(i) == "ephemeral" || i.PoolManaged || strings.TrimSpace(i.PoolSlot) != "" {
		return true
	}
	return collapsedCanonicalSingletonPoolInfo(i, cfg)
}

// collapsedCanonicalSingletonPoolInfo reports whether i is a
// canonical-singleton pool seat that a configured named session of the same
// template took over. The takeover leaves the row origin=named with no pool
// flag, but it keeps the pool-born runtime name, which never embeds a bead ID
// for an ordinary named session. Two names count: poolSessionName(template,
// i.ID), what every unaliased pool row gets today, and the "<name>-pool"
// step-aside rows minted before v1.5.0 still carry. With a config, an agent
// that is not a canonical singleton pool never matches (this mirrors cmd/gc's
// isCollapsedCanonicalSingletonPoolBead). Without one, only the bead-ID-scoped
// name can be recognized, and it decides alone.
func collapsedCanonicalSingletonPoolInfo(i Info, cfg *config.City) bool {
	name := strings.TrimSpace(i.SessionNameMetadata)
	if name == "" {
		return false
	}
	id := strings.TrimSpace(i.ID)
	if cfg == nil {
		return id != "" && name == poolSessionName(strings.TrimSpace(i.Template), id)
	}
	template := strings.TrimSpace(i.Template)
	var cfgAgent *config.Agent
	for n := range cfg.Agents {
		if config.AgentMatchesIdentity(&cfg.Agents[n], template) {
			cfgAgent = &cfg.Agents[n]
			break
		}
	}
	if cfgAgent == nil || !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return false
	}
	identity := cfgAgent.QualifiedName()
	if id != "" && name == poolSessionName(identity, id) {
		return true
	}
	steppedAside := poolRuntimeSessionName(cfg, identity, identity, false)
	return steppedAside != poolIdentitySessionName(identity, identity) && name == steppedAside
}
