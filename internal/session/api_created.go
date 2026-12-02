package session

import "github.com/gastownhall/gascity/internal/config"

// APICreatedMetadataKey marks a session row an API agent create minted for a
// multi-session template. The row keeps session_origin=ephemeral, so its
// GC_SESSION_ORIGIN admits routed work, while the reconcilers treat it as
// user-owned capacity: never migrated to a manual origin, never stamped pool
// ownership (SESSION-RECON-015). Only APIAgentCreateMetadata writes it, and
// nothing clears it.
const APICreatedMetadataKey = "api_created"

// APIAgentCreateMetadata adds an API agent create's identity metadata to meta
// and returns it (a new map when meta is nil): agent_name is identity and
// session_origin is ephemeral. When agent supports multiple sessions, the API
// minted the row's concrete identity, so the row is also marked api_created.
// A single-session create takes the template's canonical identity and stays
// unmarked.
func APIAgentCreateMetadata(meta map[string]string, agent config.Agent, identity string) map[string]string {
	if meta == nil {
		meta = make(map[string]string)
	}
	meta["agent_name"] = identity
	meta["session_origin"] = "ephemeral"
	if agent.SupportsMultipleSessions() {
		meta[APICreatedMetadataKey] = "true"
	}
	return meta
}
