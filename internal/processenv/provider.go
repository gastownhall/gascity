// Package processenv centralizes process environment filters shared by CLI and
// API session launch paths.
package processenv

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/telemetry"
)

// providerCredentialEnvPrefixes lists provider-specific env-var name prefixes
// whose values are treated as agent-provider credentials and forwarded into
// the supervisor's persistent env and spawned agent processes.
//
// The list is curated, not auto-discovered: persistent supervisor env has a
// bounded size, so broad ecosystems such as AWS use exact names in
// providerCredentialEnvKeys to avoid persisting unrelated tooling state.
//
// Keep alphabetised. Documented providers:
//
//	ANTHROPIC_   Anthropic / Claude
//	AZURE_       Azure OpenAI
//	CEREBRAS_    Cerebras
//	COHERE_      Cohere
//	DEEPSEEK_    DeepSeek
//	FIREWORKS_   Fireworks AI
//	GEMINI_      Google Gemini direct API
//	GOOGLE_      Google Cloud / Vertex
//	GROQ_        Groq
//	MISTRAL_     Mistral
//	OLLAMA_      Ollama local and Ollama Cloud
//	OPENAI_      OpenAI-compatible providers
//	OPENROUTER_  OpenRouter
//	TOGETHER_    Together AI
//	VERTEX_      Vertex AI direct
//	XAI_         xAI / Grok
//	XIAOMI_      Xiaomi MiMo
//	ZCODE_       Z.ai ZCode (GLM harness)
var providerCredentialEnvPrefixes = []string{
	"ANTHROPIC_",
	"AZURE_",
	"CEREBRAS_",
	"COHERE_",
	"DEEPSEEK_",
	"FIREWORKS_",
	"GEMINI_",
	"GOOGLE_",
	"GROQ_",
	"MISTRAL_",
	"OLLAMA_",
	"OPENAI_",
	"OPENROUTER_",
	"TOGETHER_",
	"VERTEX_",
	"XAI_",
	"XIAOMI_",
	"ZCODE_",
}

// providerCredentialEnvKeys lists exact provider credential/config env vars for
// providers whose common env namespace is broader than provider auth.
var providerCredentialEnvKeys = map[string]bool{
	"AWS_ACCESS_KEY_ID":                      true,
	"AWS_BEARER_TOKEN_BEDROCK":               true,
	"AWS_CA_BUNDLE":                          true,
	"AWS_CONFIG_FILE":                        true,
	"AWS_CONTAINER_AUTHORIZATION_TOKEN":      true,
	"AWS_CONTAINER_CREDENTIALS_FULL_URI":     true,
	"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI": true,
	"AWS_DEFAULT_REGION":                     true,
	"AWS_EC2_METADATA_DISABLED":              true,
	"AWS_ENDPOINT_URL":                       true,
	"AWS_ENDPOINT_URL_BEDROCK":               true,
	"AWS_PROFILE":                            true,
	"AWS_REGION":                             true,
	"AWS_ROLE_ARN":                           true,
	"AWS_SDK_LOAD_CONFIG":                    true,
	"AWS_SECRET_ACCESS_KEY":                  true,
	"AWS_SESSION_TOKEN":                      true,
	"AWS_SHARED_CREDENTIALS_FILE":            true,
	"AWS_USE_DUALSTACK_ENDPOINT":             true,
	"AWS_USE_FIPS_ENDPOINT":                  true,
	"AWS_WEB_IDENTITY_TOKEN_FILE":            true,
}

// ControllerOnlyEnvKeys are controller-scope variables that must never reach a
// session. Today that is the controller token (convergence.TokenEnvVar), which
// authorizes writes to the protected convergence.*/var.* metadata an agent is
// deliberately not allowed to set for itself; an agent holding it can drive its
// own convergence loop.
//
// These are SEEDED EMPTY rather than omitted, because the map this package
// returns is an overlay on an environment the child already inherits, not the
// whole environment. A tmux pane starts from the tmux server's global env, which
// holds whatever the controller exported when the server started; the
// subprocess and ACP runtimes exec with os.Environ() plus the overlay appended.
// On every one of those paths, declining to re-export a key leaves the
// controller's value visible to the child. Only an explicit KEY="" overrides it
// — and on tmux an empty value is stronger than it looks, because the adapter
// turns it into an `env -u KEY` prefix on the pane command
// (tmux.NewSessionWithCommandAndEnv).
//
// Exact names, never a prefix: a GC_ prefix match would swallow the identity
// anchors and the Dolt vars that agents legitimately need.
var ControllerOnlyEnvKeys = []string{
	"GC_CONTROLLER_TOKEN",
}

// DemandSpawnEnvKeys are the variables that describe one session's spawn: the
// presence-only GC_SPAWN_ORIGIN=demand marker, and the GC_TRIGGER_* ids no
// session shell carries (gastownhall/gascity#5738). A copy in the controller's
// own environment describes some other session's spawn (a supervisor started
// from an agent's pane carries that pane's), so ProviderProcessPassthroughEnv
// pins every one of them empty, the same overlay withholding
// ControllerOnlyEnvKeys get. Only a launch whose own session row is stamped
// sets the marker back, on top.
var DemandSpawnEnvKeys = []string{
	"GC_SPAWN_ORIGIN",
	"GC_TRIGGER_BEAD_ID",
	"GC_TRIGGER_WORK_BEAD_ID",
	"GC_TRIGGER_BEAD_STORE_REF",
	"GC_TRIGGER_WORK_STORE_REF",
}

// IsDemandSpawnEnv reports whether key is one of DemandSpawnEnvKeys, by exact
// name.
func IsDemandSpawnEnv(key string) bool {
	return slices.Contains(DemandSpawnEnvKeys, key)
}

// ControllerOnlyEnvOverlay returns ControllerOnlyEnvKeys pinned to the empty
// string, for use as the last layer of a session-env merge — after every
// config-authored layer, so a city.toml entry naming one of these keys cannot
// overwrite the pin ProviderProcessPassthroughEnv established.
func ControllerOnlyEnvOverlay() map[string]string {
	m := make(map[string]string, len(ControllerOnlyEnvKeys))
	for _, key := range ControllerOnlyEnvKeys {
		m[key] = ""
	}
	return m
}

// IsControllerOnlyEnv reports whether key is controller scope, i.e. a value that
// must not survive into any process an agent runtime starts. Runtime adapters
// use it to tell a WITHHELD CREDENTIAL apart from the other empty-valued keys a
// session env carries (the Claude/Codex nesting flags), which are withheld for
// tidiness rather than containment and need no durable enforcement.
func IsControllerOnlyEnv(key string) bool {
	for _, controllerOnly := range ControllerOnlyEnvKeys {
		if key == controllerOnly {
			return true
		}
	}
	return false
}

// ExpandSessionEnvValue expands $VAR references in a config-authored env value
// against the controller process, with ControllerOnlyEnvKeys masked to empty.
// Pinning the keys themselves is not enough: a value such as
// `FOO = "$GC_CONTROLLER_TOKEN"` copies the controller's value into a
// differently-named session variable, which no key-level guard can catch.
func ExpandSessionEnvValue(value string) string {
	return os.Expand(value, func(key string) string {
		for _, controllerOnly := range ControllerOnlyEnvKeys {
			if key == controllerOnly {
				return ""
			}
		}
		return os.Getenv(key)
	})
}

// IsProviderCredentialEnv reports whether key belongs to the curated provider
// credential/config allowlist.
func IsProviderCredentialEnv(key string) bool {
	if providerCredentialEnvKeys[key] {
		return true
	}
	for _, prefix := range providerCredentialEnvPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// ProviderProcessPassthroughEnv returns non-GC process context that provider
// sessions need to start reliably: user/home, provider auth/config, locale,
// time zone, XDG, telemetry, and Claude nesting resets. It also pins
// ControllerOnlyEnvKeys and DemandSpawnEnvKeys empty, so every session-env
// builder that starts here withholds them without having to know they exist.
func ProviderProcessPassthroughEnv() map[string]string {
	m := make(map[string]string)
	if v := os.Getenv("PATH"); v != "" {
		m["PATH"] = v
	}
	if v := os.Getenv("HOME"); v != "" {
		m["HOME"] = v
	}
	for _, key := range []string{
		"USER",
		"LOGNAME",
		// TZ keeps spawned sessions on the host wall clock so any in-session
		// time reasoning (e.g. `gc order check`, date math in scripts) agrees
		// with the supervisor instead of defaulting to UTC.
		"TZ",
		"CLAUDE_CONFIG_DIR",
		"CLAUDE_CODE_OAUTH_TOKEN",
		"CLAUDE_CODE_SUBAGENT_MODEL",
		"CLAUDE_CODE_EFFORT_LEVEL",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC",
	} {
		if v := os.Getenv(key); v != "" {
			m[key] = v
		}
	}
	for _, key := range []string{"LANG", "LC_ALL", "LC_CTYPE"} {
		if v := os.Getenv(key); v != "" {
			m[key] = v
		}
	}
	if _, ok := m["LC_ALL"]; !ok {
		m["LC_ALL"] = ""
	}
	if _, ok := m["LC_CTYPE"]; !ok {
		m["LC_CTYPE"] = ""
	}
	if m["LANG"] == "" && m["LC_ALL"] == "" && m["LC_CTYPE"] == "" {
		m["LANG"] = "en_US.UTF-8"
	}
	if v := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); v != "" {
		m["XDG_CONFIG_HOME"] = v
	} else if home := os.Getenv("HOME"); home != "" {
		m["XDG_CONFIG_HOME"] = filepath.Join(home, ".config")
	}
	if v := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); v != "" {
		m["XDG_STATE_HOME"] = v
	} else if home := os.Getenv("HOME"); home != "" {
		m["XDG_STATE_HOME"] = filepath.Join(home, ".local", "state")
	}
	for _, entry := range os.Environ() {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || val == "" {
			continue
		}
		if IsProviderCredentialEnv(key) {
			m[key] = val
		}
	}
	for k, v := range telemetry.OTELEnvMap() {
		m[k] = v
	}
	m["CLAUDECODE"] = ""
	m["CLAUDE_CODE_ENTRYPOINT"] = ""
	m["CODEX_THREAD_ID"] = ""
	m["CODEX_CI"] = ""
	for key, val := range ControllerOnlyEnvOverlay() {
		m[key] = val
	}
	for _, key := range DemandSpawnEnvKeys {
		m[key] = ""
	}
	for _, key := range BeadsRemoteSelectorEnvKeys {
		m[key] = ""
	}
	m[BeadsPersonalRemotesOptOutEnv] = "1"
	return m
}

// BeadsRemoteSelectorEnvKeys are bd's ambient remote selectors (BD_REMOTE,
// beads 1.5): bd follows a saved remote named there for a call whose
// environment names no workspace (BEADS_DIR, BEADS_DB or BD_DB), ahead of
// workspace discovery. A city-scoped session starts with BEADS_DIR unset, so a
// copy the controller inherited from an operator's shell would point that
// agent's bd at another service. They are pinned empty for every session, as
// ProviderProcessPassthroughEnv pins DemandSpawnEnvKeys; a config-authored
// layer merged later can still set one deliberately.
// internal/beads.BDRemoteSelectorEnvKeys is this list, for gc's own bd
// children.
var BeadsRemoteSelectorEnvKeys = []string{"BD_REMOTE"}

// BeadsPersonalRemotesOptOutEnv is bd's orchestrator opt-out from personal
// remotes (beads 1.5, gastownhall/beads#8971). Set truthy, bd neither selects a
// remote ambiently (BD_REMOTE, a `bd connect NAME` directory binding, the
// user's default remote) nor reads the user's saved logins. Without it, bd
// sends the user's saved login for a URL-connected workspace (`bd remote login
// <url>`) INSTEAD of the credential ladder gc projects (BEADS_HTTP_TOKEN, the
// token command, the credentials file), so an agent's bd could authenticate as
// a different identity than gc's in-process store, which never reads saved
// logins. It is pinned to "1" for every session, as BeadsRemoteSelectorEnvKeys
// are pinned empty; a config-authored layer merged later can still set it
// deliberately, and so can naming it in GC_SUPERVISOR_ENV, which sweeps the
// controller's own value over the pin. bd treats only 1, true and yes as on, so the pin overrides an
// inherited "0". internal/beads pins it for gc's own bd children.
const BeadsPersonalRemotesOptOutEnv = "BD_NO_PERSONAL_REMOTES"

// IsBeadsPersonalRemotesOptOutEnv reports whether key names
// BeadsPersonalRemotesOptOutEnv, ignoring case on Windows as
// IsBeadsRemoteSelectorEnv does.
func IsBeadsPersonalRemotesOptOutEnv(key string) bool {
	return isBeadsPersonalRemotesOptOutEnvOn(goruntime.GOOS, key)
}

// isBeadsPersonalRemotesOptOutEnvOn is IsBeadsPersonalRemotesOptOutEnv under
// goos's rule for environment names.
func isBeadsPersonalRemotesOptOutEnvOn(goos, key string) bool {
	return key == BeadsPersonalRemotesOptOutEnv || (goos == "windows" && strings.EqualFold(key, BeadsPersonalRemotesOptOutEnv))
}

// IsBeadsRemoteSelectorEnv reports whether key is one of
// BeadsRemoteSelectorEnvKeys. Windows environment names are case-insensitive,
// and bd there reads bd_remote as BD_REMOTE, so the match ignores case on
// Windows and is exact elsewhere.
func IsBeadsRemoteSelectorEnv(key string) bool {
	return isBeadsRemoteSelectorEnvOn(goruntime.GOOS, key)
}

// isBeadsRemoteSelectorEnvOn is IsBeadsRemoteSelectorEnv under goos's rule
// for environment names, so both rules are testable on any host.
func isBeadsRemoteSelectorEnvOn(goos, key string) bool {
	for _, selector := range BeadsRemoteSelectorEnvKeys {
		if key == selector || (goos == "windows" && strings.EqualFold(key, selector)) {
			return true
		}
	}
	return false
}
