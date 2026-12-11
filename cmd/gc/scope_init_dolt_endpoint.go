package main

import (
	"fmt"
	"io"
	"strings"
)

// explicitDoltEndpointEnvKey carries the explicit-endpoint marker into a
// gc-beads-bd init op: "0" says the projected GC_DOLT_HOST/GC_DOLT_PORT name a
// server gc does not manage, so the script must use them verbatim instead of
// the managed server's port.
const explicitDoltEndpointEnvKey = "GC_DOLT_MANAGED_LOCAL"

// scopeInitDoltEndpointIsExplicit reports whether provider-init projects a
// non-managed TCP endpoint for scopeRoot: a legacy [[rigs]] entry that pins
// dolt_port, a city_canonical or explicit scope config with a dolt.port, or an
// inherited_city scope under a city_canonical city. It reads the same state
// the init env projection reads, and returns every error it meets rather than
// guessing "not explicit", which would send the scope's init back to the
// managed server.
func scopeInitDoltEndpointIsExplicit(cityPath, scopeRoot string) (bool, error) {
	state, projected, err := canonicalScopeInitDoltState(cityPath, scopeRoot)
	if err != nil {
		return false, fmt.Errorf("resolving Dolt endpoint origin for scope %q: %w", scopeRoot, err)
	}
	if projected && strings.TrimSpace(state.DoltPort) != "" {
		return true, nil
	}
	if samePath(cityPath, scopeRoot) {
		return false, nil
	}
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil {
		return false, fmt.Errorf("resolving Dolt endpoint origin for scope %q: %w", scopeRoot, err)
	}
	if cfg == nil {
		return false, nil
	}
	rig := rigConfigForScopeRoot(cityPath, scopeRoot, cfg.Rigs)
	return rig != nil && strings.TrimSpace(rig.DoltPort) != "", nil
}

// stampExplicitDoltEndpointMarker sets the explicit-endpoint marker in a
// provider-init env when scopeRoot's endpoint is explicit, and removes any
// inherited marker otherwise.
func stampExplicitDoltEndpointMarker(env []string, cityPath, scopeRoot string) ([]string, error) {
	explicit, err := scopeInitDoltEndpointIsExplicit(cityPath, scopeRoot)
	if err != nil {
		return nil, err
	}
	env = removeEnvKey(env, explicitDoltEndpointEnvKey)
	if explicit {
		env = append(env, explicitDoltEndpointEnvKey+"=0")
	}
	return env, nil
}

// explicitInitDoltHost is the host gc-beads-bd connects to for an explicit
// endpoint: GC_DOLT_HOST, or loopback when the endpoint names only a port.
func explicitInitDoltHost(host string) string {
	if host = strings.TrimSpace(host); host != "" {
		return host
	}
	return "127.0.0.1"
}
