package main

import (
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
)

// HTTP-backed scopes (`bd connect`, backend "http") served through the bd CLI.
//
// OSS gc does not register the linked beads library's http client, so it never
// opens an http scope in process: every store operation is a bd subprocess
// (BdStore), and bd resolves the remote target from the scope's own
// .beads/http_target.json sidecar. gc therefore projects no Dolt endpoint for
// the scope, forces no backend (bd reads metadata.json itself) and manages no
// runtime (there is no local server). This is the 1.5.3 hotfix lane (#10065,
// #10067), forward-ported for #10095. A build that registers the library's
// client (contract.IsLibraryExtensionBackend) serves http in process instead,
// through the opaque storage-binding paths, and none of this applies.

// scopeSelectsHTTPBackend reports whether scopeRoot's own metadata names the
// http backend and gc serves it through the bd CLI.
func scopeSelectsHTTPBackend(scopeRoot string) bool {
	return contract.ScopeSelectsHTTPBackend(fsys.OSFS{}, scopeRoot) &&
		!contract.IsLibraryExtensionBackend(string(contract.HTTPBackend))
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
