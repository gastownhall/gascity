package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doltauth"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/fsys"
)

// HTTP-backed scopes (`bd connect`, backend "http") on the 1.5.x line.
//
// The linked beads library on this line has no http client, so gc never opens
// an http scope in process and never speaks HTTP to the server itself: every
// store operation is a bd subprocess (BdStore), and bd resolves the remote
// target from the scope's own .beads/http_target.json sidecar and its bearer
// from its own credential ladder, once per bd process. gc therefore projects
// no Dolt endpoint for the scope, forces no backend (bd reads metadata.json
// itself), manages no runtime (there is no local server), and passes the
// operator's inputs to that ladder through to every bd it spawns, unchanged.

// httpBackendCredentialEnvKeys are the operator's inputs to bd's http
// credential ladder (beads v1.4.0 internal/httpclient/credential.go), in
// ladder order. gc carries them from its own environment into bd children,
// agent sessions, exec orders, gates and the supervisor unit:
//
//   - BEADS_HTTP_TOKEN: a static, host-scoped bearer ("host[:port]=token").
//     Passed through only when the operator set it; gc never synthesizes,
//     resolves or caches one.
//   - BEADS_HTTP_TOKEN_COMMAND: a host-scoped helper ("host[:port]=command").
//     bd runs it once per process, so a rotated token reaches the next bd
//     process with no gc restart.
//   - BEADS_CREDENTIALS_FILE: bd's [host:port]-keyed credentials file. When
//     the operator names none, gc projects bd's default file resolved against
//     its own HOME (see httpBackendCredentialsFile), so a child whose HOME
//     differs (a gate runs with HOME=<city>) still finds it.
//   - BEADS_HTTP_CA_FILE: the CA bundle bd trusts for the server.
//
// bd matches each env rung's host pattern against the workspace's target and
// refuses an unscoped value, so a sidecar from a cloned repo cannot send the
// operator's credential to another server.
//
// The first three keys contain execenv.IsSensitiveKey markers, so without this
// explicit projection FilterInherited strips them from every child and the
// server answers 401. They stay sensitive, so execenv.RedactText still masks
// their values in captured output.
var httpBackendCredentialEnvKeys = []string{
	"BEADS_HTTP_TOKEN",
	"BEADS_HTTP_TOKEN_COMMAND",
	"BEADS_CREDENTIALS_FILE",
	"BEADS_HTTP_CA_FILE",
}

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
	// BEADS_CREDENTIALS_FILE is also a projected Dolt key, which the clear
	// below removes; an explicit value already in the map must survive it.
	explicit := explicitHTTPBackendCredentialEnv(env)
	clearProjectedDoltEnv(env)
	clearManagedDoltLifecycleEnv(env)
	clearProjectedBeadsBackendEnv(env)
	mirrorBeadsDoltEnv(env)
	ensureProjectedDoltEnvExplicit(env)
	for key, value := range explicit {
		env[key] = value
	}
	projectHTTPBackendCredentialEnv(env)
}

// explicitHTTPBackendCredentialEnv returns the non-empty http credential
// inputs already present in env.
func explicitHTTPBackendCredentialEnv(env map[string]string) map[string]string {
	explicit := make(map[string]string, len(httpBackendCredentialEnvKeys))
	for _, key := range httpBackendCredentialEnvKeys {
		if value := strings.TrimSpace(env[key]); value != "" {
			explicit[key] = value
		}
	}
	return explicit
}

// projectHTTPBackendCredentialEnv carries the operator's http credential
// inputs from gc's own (ambient) environment into env. A non-empty value
// already in env wins. The ambient read goes through the native-open guard
// because BEADS_CREDENTIALS_FILE is one of the keys a concurrent native Dolt
// open sets transiently in the process environment.
func projectHTTPBackendCredentialEnv(env map[string]string) {
	if env == nil {
		return
	}
	for _, key := range httpBackendCredentialEnvKeys {
		if strings.TrimSpace(env[key]) != "" {
			continue
		}
		if key == "BEADS_CREDENTIALS_FILE" {
			if path := httpBackendCredentialsFile(); path != "" {
				env[key] = path
			}
			continue
		}
		if ambient := strings.TrimSpace(ambientNativeDoltOpenEnv(key)); ambient != "" {
			env[key] = ambient
		}
	}
	projectHTTPTokenCommandVarsEnv(env)
}

// projectHTTPTokenCommandVarsEnv carries the variables the projected
// BEADS_HTTP_TOKEN_COMMAND references (the Beads Cloud recipe's
// $BEADS_CLOUD_SCOPES) from gc's own environment into env, so every whitelist
// copy of env (exec orders, provider processes, the session env) hands bd's
// `sh -c` of the command what it reads (#10101 item 7). A non-empty value
// already in env wins; loader and shell controls, gc/bd-owned keys and
// secret-named variables are never forwarded (execenv.TokenCommandForwardable).
// HOME is not forwarded: these children run with gc's own HOME, and a gate,
// whose HOME differs, pins it on the command (convergence.ConditionEnv).
func projectHTTPTokenCommandVarsEnv(env map[string]string) {
	command := env["BEADS_HTTP_TOKEN_COMMAND"]
	if strings.TrimSpace(command) == "" {
		return
	}
	for key, value := range execenv.TokenCommandForwardedEnv(command, ambientNativeDoltOpenEnv) {
		if strings.TrimSpace(env[key]) == "" {
			env[key] = value
		}
	}
}

// httpTokenCommandVarKeys returns the forwardable variables src's
// BEADS_HTTP_TOKEN_COMMAND references that src carries, for the whitelist
// copies of a projected env.
func httpTokenCommandVarKeys(src map[string]string) []string {
	command := src["BEADS_HTTP_TOKEN_COMMAND"]
	if strings.TrimSpace(command) == "" {
		return nil
	}
	var keys []string
	for _, key := range execenv.TokenCommandReferencedVars(command) {
		if !execenv.TokenCommandForwardable(key) {
			continue
		}
		if _, ok := src[key]; ok {
			keys = append(keys, key)
		}
	}
	return keys
}

// httpBackendCredentialsFile returns the absolute credentials file a bd child
// should read: the operator's BEADS_CREDENTIALS_FILE, else bd's default path
// (~/.config/beads/credentials, the same resolution as beads v1.4.0
// configfile.DefaultCredentialsPath) resolved against gc's own HOME when that
// file exists. Exporting a default that does not exist would only mask bd's own
// fallback, so it returns "" then.
func httpBackendCredentialsFile() string {
	if path := strings.TrimSpace(ambientNativeDoltOpenEnv("BEADS_CREDENTIALS_FILE")); path != "" {
		if !filepath.IsAbs(path) {
			if abs, err := filepath.Abs(path); err == nil {
				path = abs
			}
		}
		return path
	}
	path := doltauth.DefaultCredentialsPath()
	if path == "" || !filepath.IsAbs(path) {
		return ""
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return ""
	}
	return path
}

// cityHasHTTPScope reports whether the city or any of its rigs is an http
// scope by its own metadata.
func cityHasHTTPScope(cityPath string, rigs []config.Rig) bool {
	if scopeSelectsHTTPBackend(cityPath) {
		return true
	}
	for _, rig := range rigs {
		if strings.TrimSpace(rig.Path) == "" {
			continue
		}
		if scopeSelectsHTTPBackend(resolveStoreScopeRoot(cityPath, rig.Path)) {
			return true
		}
	}
	return false
}
