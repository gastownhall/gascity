package main

import (
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
)

// HTTP-backed scopes (`bd connect`, backend "http") on the 1.5.x line.
//
// The linked beads library on this line has no http client, so gc never opens
// an http scope in process: every store operation is a bd subprocess (BdStore),
// and bd resolves the remote target from the scope's own
// .beads/http_target.json sidecar. gc therefore projects no Dolt endpoint for
// the scope, forces no backend (bd reads metadata.json itself) and manages no
// runtime (there is no local server).

// scopeSelectsHTTPBackend reports whether scopeRoot's own metadata names the
// http backend.
func scopeSelectsHTTPBackend(scopeRoot string) bool {
	return contract.ScopeSelectsHTTPBackend(fsys.OSFS{}, scopeRoot)
}

// applyHTTPBackendEnv projects the environment a bd child (or an agent
// session) needs for an http scope. Explicit empty Dolt keys stay in the map so
// a tmux session drops stale values inherited from the server environment.
func applyHTTPBackendEnv(env map[string]string) {
	if env == nil {
		return
	}
	clearProjectedDoltEnv(env)
	clearManagedDoltLifecycleEnv(env)
	clearProjectedBeadsBackendEnv(env)
	mirrorBeadsDoltEnv(env)
	ensureProjectedDoltEnvExplicit(env)
}
