package main

import bdhttp "github.com/steveyegge/beads/backend/http"

// Distribution wiring: register the beads "http" backend with the linked
// beads library at process start, so a city or rig whose .beads/metadata.json
// names backend "http" (a workspace `bd connect` converted to a `bd serve`
// endpoint) is recognized as a self-sufficient library extension instead of
// failing every env projection with UnknownBackendError.
//
// This mirrors bd's own cmd/bd/http_backend.go. gc still runs every store
// operation for such a scope through the bd CLI when [beads] native_transport
// is "off"; bd reads its own metadata and credentials (BEADS_HTTP_TOKEN,
// BEADS_HTTP_TOKEN_COMMAND, the credentials file).
func init() {
	bdhttp.Register(bdhttp.Options{
		UserAgent: "gc/" + version + " " + bdhttp.UserAgentSuffix,
	})
}
