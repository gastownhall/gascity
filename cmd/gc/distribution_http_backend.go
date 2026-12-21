package main

import (
	beadsbackend "github.com/steveyegge/beads/backend"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// registerHTTPBackend is distribution wiring: it registers the beads "http"
// backend with the linked beads library, so a city or rig whose
// .beads/metadata.json names backend "http" (a workspace `bd connect`
// converted to a `bd serve` endpoint) is recognized as a self-sufficient
// library extension instead of failing every env projection with
// UnknownBackendError. It mirrors bd's own cmd/bd/http_backend.go.
//
// Registration also opens such a scope in process. With [beads]
// native_transport at its default ("auto"), gc opens the http backend through
// the library (openLibraryExtensionStore), and a failed open is an error —
// there is no fallback to the bd CLI. The bd CLI carries the store only under
// native_transport "off" or when the scope has executable bd hooks; bd then
// reads its own metadata and credentials (BEADS_HTTP_TOKEN,
// BEADS_HTTP_TOKEN_COMMAND, the credentials file).
//
// mainExitCode calls it before dispatch rather than an init() doing so,
// because the User-Agent carries the build version, and version is only final
// after cmd_version.go's init() resolves it from the build info. Package init
// order across files is a property of how the files are handed to the
// compiler, not something this file can state; a call from the startup path
// runs after every init() by construction.
//
// It is idempotent: the library panics on a second registration of a name, and
// mainExitCode can run more than once in one process (tests drive it in
// process), so a name already registered is left as it is.
func registerHTTPBackend() {
	if beadsbackend.Registered("http") {
		return
	}
	bdhttp.Register(bdhttp.Options{
		UserAgent: "gc/" + version + " " + bdhttp.UserAgentSuffix,
	})
}
