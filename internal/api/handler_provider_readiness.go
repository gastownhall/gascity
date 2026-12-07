package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/searchpath"
	zcodeadapter "github.com/gastownhall/gascity/internal/worker/adapters/zcode"
	"gopkg.in/yaml.v3"
)

// Provider readiness statuses reported by the built-in onboarding probes.
const (
	ProbeStatusConfigured           = "configured"
	ProbeStatusNeedsAuth            = "needs_auth"
	ProbeStatusNotInstalled         = "not_installed"
	ProbeStatusInvalidConfiguration = "invalid_configuration"
	ProbeStatusProbeError           = "probe_error"

	ProbeKindProvider = "provider"
	ProbeKindTool     = "tool"
)

const (
	probeStatusConfigured           = ProbeStatusConfigured
	probeStatusNeedsAuth            = ProbeStatusNeedsAuth
	probeStatusNotInstalled         = ProbeStatusNotInstalled
	probeStatusInvalidConfiguration = ProbeStatusInvalidConfiguration
	probeStatusProbeError           = ProbeStatusProbeError

	probeKindProvider = ProbeKindProvider
	probeKindTool     = ProbeKindTool
)

var (
	providerProbePathEnv        = "/usr/local/bin:/usr/local/sbin:/usr/bin:/usr/sbin:/bin:/sbin"
	providerProbeGOOS           = runtime.GOOS
	providerProbeCommandContext = exec.CommandContext
	providerProbeExpandDirs     = searchpath.Expand
	providerProbeCache          = newCachedProviderProbeStore()

	defaultProviderReadinessItems = []string{"claude", "codex", "gemini"}
	defaultReadinessItems         = []string{"claude", "codex", "gemini", "github_cli"}
	supportedProviderReadiness    = readinessItemSet{
		"antigravity": {},
		"claude":      {},
		"codex":       {},
		"gemini":      {},
		"mimocode":    {},
		"opencode":    {},
		"pi":          {},
		"zcode":       {},
	}
	supportedReadiness = readinessItemSet{
		"antigravity": {},
		"claude":      {},
		"codex":       {},
		"gemini":      {},
		"github_cli":  {},
		"mimocode":    {},
		"opencode":    {},
		"pi":          {},
		"zcode":       {},
	}
	readinessProbeSpecs = map[string]readinessProbeSpec{
		"claude": {
			displayName: "Claude Code",
			kind:        probeKindProvider,
			probe:       probeClaude,
		},
		"codex": {
			displayName: "Codex",
			kind:        probeKindProvider,
			probe: func(_ context.Context, homeDir string) providerProbeResult {
				return probeCodex(homeDir)
			},
		},
		"gemini": {
			displayName: "Gemini CLI",
			kind:        probeKindProvider,
			probe: func(_ context.Context, homeDir string) providerProbeResult {
				return probeGemini(homeDir)
			},
		},
		"antigravity": {
			displayName: "Antigravity",
			kind:        probeKindProvider,
			probe: func(_ context.Context, homeDir string) providerProbeResult {
				return probeAntigravity(homeDir)
			},
		},
		"opencode": {
			displayName: "OpenCode",
			kind:        probeKindProvider,
			probe: func(_ context.Context, homeDir string) providerProbeResult {
				return probeOpenCode(homeDir)
			},
		},
		"mimocode": {
			displayName: "MiMo Code",
			kind:        probeKindProvider,
			probe: func(_ context.Context, homeDir string) providerProbeResult {
				return probeMimoCode(homeDir)
			},
		},
		"pi": {
			displayName: "Pi Coding Agent",
			kind:        probeKindProvider,
			probe: func(_ context.Context, homeDir string) providerProbeResult {
				return probePi(homeDir)
			},
		},
		"zcode": {
			displayName: "ZCode (Z.ai GLM harness)",
			kind:        probeKindProvider,
			probe: func(_ context.Context, homeDir string) providerProbeResult {
				return probeZCode(homeDir)
			},
		},
		"github_cli": {
			displayName: "GitHub CLI",
			kind:        probeKindTool,
			probe:       probeGitHubCLI,
		},
	}
)

var providerProbeCacheTTL = 2 * time.Second

type providerReadinessResponse struct {
	Providers map[string]providerReadiness `json:"providers"`
}

type readinessResponse struct {
	Items map[string]ReadinessItem `json:"items"`
}

type providerReadiness struct {
	DisplayName string `json:"display_name"`
	Status      string `json:"status"`
	Detail      string `json:"detail,omitempty"`
}

// ReadinessItem is the normalized readiness result for one probed item.
type ReadinessItem struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
	Status      string `json:"status"`
	Detail      string `json:"detail,omitempty"`
}

type claudeAuthStatus struct {
	LoggedIn    bool   `json:"loggedIn"`
	AuthMethod  string `json:"authMethod"`
	APIProvider string `json:"apiProvider"`
}

type codexAuthFile struct {
	AuthMode string          `json:"auth_mode"`
	Tokens   json.RawMessage `json:"tokens"`
}

type geminiSettings struct {
	Security struct {
		Auth struct {
			SelectedType string `json:"selectedType"`
		} `json:"auth"`
	} `json:"security"`
}

type githubAuthHost struct {
	OAuthToken string `yaml:"oauth_token"`
	Token      string `yaml:"token"`
}

type providerProbeResult struct {
	status string
	detail string
}

type readinessItemSet map[string]struct{}

type readinessProbeSpec struct {
	displayName string
	kind        string
	probe       func(context.Context, string) providerProbeResult
}

type cachedProviderProbe struct {
	result  providerProbeResult
	expires time.Time
}

type cachedProviderProbeStore struct {
	mu      sync.Mutex
	entries map[string]cachedProviderProbe
}

// SupportsProviderReadiness reports whether the named provider has a built-in
// readiness probe.
func SupportsProviderReadiness(name string) bool {
	_, ok := supportedProviderReadiness[strings.TrimSpace(name)]
	return ok
}

// ProviderReadinessNames returns the readiness-aware provider names in
// canonical onboarding order.
func ProviderReadinessNames() []string {
	names := make([]string, 0, len(supportedProviderReadiness))
	for _, name := range config.BuiltinProviderOrder() {
		if _, ok := supportedProviderReadiness[name]; ok {
			names = append(names, name)
		}
	}
	return names
}

// ProbeProviders returns readiness results for the requested provider names.
// Provider names must be supported by the readiness registry.
func ProbeProviders(ctx context.Context, providers []string, fresh bool) (map[string]ReadinessItem, error) {
	items, err := validateRequestedReadinessItems(providers, supportedProviderReadiness, "provider")
	if err != nil {
		return nil, err
	}
	resp, err := buildReadinessResponse(ctx, items, fresh)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ReadinessItem, len(items))
	for _, provider := range items {
		out[provider] = resp.Items[provider]
	}
	return out, nil
}

func parseRequestedReadinessItems(
	raw string,
	paramName string,
	defaults []string,
	allowed readinessItemSet,
) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return append([]string(nil), defaults...), nil
	}

	var items []string
	seen := make(map[string]struct{})
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if _, ok := allowed[name]; !ok {
			return nil, fmt.Errorf("unsupported %s value %q", paramName, name)
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		items = append(items, name)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%s is required", paramName)
	}
	return items, nil
}

func validateRequestedReadinessItems(items []string, allowed readinessItemSet, label string) ([]string, error) {
	var out []string
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		name := strings.TrimSpace(item)
		if name == "" {
			continue
		}
		if _, ok := allowed[name]; !ok {
			return nil, fmt.Errorf("unsupported %s %q", label, name)
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s is required", label)
	}
	return out, nil
}

func workspaceHomeDir() (string, error) {
	if home := strings.TrimSpace(os.Getenv("HOME")); home != "" {
		return home, nil
	}
	return os.UserHomeDir()
}

func buildReadinessResponse(
	ctx context.Context,
	items []string,
	fresh bool,
) (readinessResponse, error) {
	homeDir, err := workspaceHomeDir()
	if err != nil {
		return readinessResponse{}, errors.New("workspace home unavailable")
	}

	resp := readinessResponse{
		Items: make(map[string]ReadinessItem, len(items)),
	}
	for _, itemName := range items {
		spec, ok := readinessProbeSpecs[itemName]
		if !ok {
			return readinessResponse{}, fmt.Errorf("unsupported readiness item %q", itemName)
		}
		result := probeReadinessItem(ctx, homeDir, itemName, fresh)
		resp.Items[itemName] = ReadinessItem{
			Name:        itemName,
			Kind:        spec.kind,
			DisplayName: spec.displayName,
			Status:      result.status,
			Detail:      result.detail,
		}
	}
	return resp, nil
}

func probeReadinessItem(ctx context.Context, homeDir, itemName string, fresh bool) providerProbeResult {
	cacheKey := homeDir + "\x00" + itemName
	if !fresh {
		if result, ok := providerProbeCache.load(cacheKey); ok {
			return result
		}
	}

	result := probeReadinessItemUncached(ctx, homeDir, itemName)
	providerProbeCache.store(cacheKey, result)
	return result
}

func probeReadinessItemUncached(ctx context.Context, homeDir, itemName string) providerProbeResult {
	spec, ok := readinessProbeSpecs[itemName]
	if !ok || spec.probe == nil {
		return providerProbeResult{status: probeStatusProbeError}
	}
	return spec.probe(ctx, homeDir)
}

func newCachedProviderProbeStore() *cachedProviderProbeStore {
	return &cachedProviderProbeStore{
		entries: make(map[string]cachedProviderProbe),
	}
}

func (s *cachedProviderProbeStore) load(key string) (providerProbeResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.entries[key]
	if !ok {
		return providerProbeResult{}, false
	}
	if time.Now().After(entry.expires) {
		delete(s.entries, key)
		return providerProbeResult{}, false
	}
	return entry.result, true
}

func (s *cachedProviderProbeStore) store(key string, result providerProbeResult) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.entries[key] = cachedProviderProbe{
		result:  result,
		expires: time.Now().Add(providerProbeCacheTTL),
	}
}

func probeClaude(ctx context.Context, homeDir string) providerProbeResult {
	path, ok := findProbeBinary("claude", homeDir)
	if !ok {
		return providerProbeResult{status: probeStatusNotInstalled, detail: "claude executable not found in probe PATH"}
	}

	stdout, _, err := runProbeCommandWithEnv(ctx, homeDir, 5*time.Second, claudeProbeCommandEnv(), path, "auth", "status", "--json")
	if err != nil && strings.TrimSpace(stdout) == "" {
		return providerProbeResult{status: probeStatusProbeError, detail: "claude auth status failed before returning JSON"}
	}

	var status claudeAuthStatus
	if decodeErr := json.Unmarshal([]byte(stdout), &status); decodeErr != nil {
		return providerProbeResult{status: probeStatusProbeError, detail: "invalid JSON from claude auth status"}
	}
	if !status.LoggedIn {
		return providerProbeResult{status: probeStatusNeedsAuth, detail: "claude is installed but not logged in"}
	}
	// Onboarding supports the first-party claude.ai OAuth flow. Both the
	// interactive `claude /login` flow ("claude.ai") and the long-lived
	// token from `claude setup-token` ("oauth_token") are accepted — the
	// latter is needed in headless / containerised environments where the
	// interactive browser flow is not available. API-key or alternate
	// providers are intentionally treated as unsupported.
	if claudeFirstPartyAuthMethod(status.AuthMethod) && status.APIProvider == "firstParty" {
		return providerProbeResult{status: probeStatusConfigured}
	}
	return providerProbeResult{status: probeStatusInvalidConfiguration, detail: "claude must use claude.ai or oauth_token first-party auth"}
}

func claudeFirstPartyAuthMethod(method string) bool {
	switch method {
	case "claude.ai", "oauth_token":
		return true
	}
	return false
}

func probeCodex(homeDir string) providerProbeResult {
	if _, ok := findProbeBinary("codex", homeDir); !ok {
		return providerProbeResult{status: probeStatusNotInstalled, detail: "codex executable not found in probe PATH"}
	}

	data, err := os.ReadFile(filepath.Join(homeDir, ".codex", "auth.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return providerProbeResult{status: probeStatusNeedsAuth, detail: "missing ~/.codex/auth.json"}
		}
		return providerProbeResult{status: probeStatusProbeError, detail: "failed to read ~/.codex/auth.json"}
	}

	var auth codexAuthFile
	if err := json.Unmarshal(data, &auth); err != nil {
		return providerProbeResult{status: probeStatusProbeError, detail: "invalid JSON in ~/.codex/auth.json"}
	}

	switch strings.ToLower(strings.TrimSpace(auth.AuthMode)) {
	case "chatgpt":
		if !codexTokensConfigured(auth.Tokens) {
			return providerProbeResult{status: probeStatusNeedsAuth, detail: "ChatGPT auth mode is selected but no Codex tokens are stored"}
		}
		return providerProbeResult{status: probeStatusConfigured}
	case "", "none":
		return providerProbeResult{status: probeStatusNeedsAuth, detail: "Codex auth mode is unset"}
	case "api_key", "api-key", "apikey":
		return providerProbeResult{status: probeStatusInvalidConfiguration, detail: "ChatGPT auth is required; API key auth is unsupported for onboarding"}
	default:
		return providerProbeResult{status: probeStatusInvalidConfiguration, detail: fmt.Sprintf("unsupported Codex auth mode %q", auth.AuthMode)}
	}
}

func probeGemini(homeDir string) providerProbeResult {
	if _, ok := findProbeBinary("gemini", homeDir); !ok {
		return providerProbeResult{status: probeStatusNotInstalled, detail: "gemini executable not found in probe PATH"}
	}

	settingsPath := filepath.Join(homeDir, ".gemini", "settings.json")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return providerProbeResult{status: probeStatusNeedsAuth, detail: "missing ~/.gemini/settings.json"}
		}
		return providerProbeResult{status: probeStatusProbeError, detail: "failed to read ~/.gemini/settings.json"}
	}

	var settings geminiSettings
	if err := json.Unmarshal(data, &settings); err != nil {
		return providerProbeResult{status: probeStatusProbeError, detail: "invalid JSON in ~/.gemini/settings.json"}
	}

	selectedType := strings.TrimSpace(settings.Security.Auth.SelectedType)
	switch selectedType {
	case "":
		return providerProbeResult{status: probeStatusNeedsAuth, detail: "Gemini selected auth type is unset"}
	case "oauth-personal":
		credData, err := os.ReadFile(filepath.Join(homeDir, ".gemini", "oauth_creds.json"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return providerProbeResult{status: probeStatusNeedsAuth, detail: "missing ~/.gemini/oauth_creds.json"}
			}
			return providerProbeResult{status: probeStatusProbeError, detail: "failed to read ~/.gemini/oauth_creds.json"}
		}
		var payload map[string]any
		if err := json.Unmarshal(credData, &payload); err != nil {
			return providerProbeResult{status: probeStatusProbeError, detail: "invalid JSON in ~/.gemini/oauth_creds.json"}
		}
		if !geminiOAuthCredsConfigured(payload) {
			return providerProbeResult{status: probeStatusNeedsAuth, detail: "Gemini OAuth credentials are missing a refresh token"}
		}
		return providerProbeResult{status: probeStatusConfigured}
	case "gemini-api-key", "vertex-ai", "compute-default-credentials":
		return providerProbeResult{status: probeStatusInvalidConfiguration, detail: fmt.Sprintf("unsupported Gemini auth type %q", selectedType)}
	default:
		return providerProbeResult{status: probeStatusInvalidConfiguration, detail: fmt.Sprintf("unknown Gemini auth type %q", selectedType)}
	}
}

func probeAntigravity(homeDir string) providerProbeResult {
	if _, ok := findProbeBinary("agy", homeDir); !ok {
		return providerProbeResult{status: probeStatusNotInstalled, detail: "agy executable not found in probe PATH"}
	}

	data, err := os.ReadFile(filepath.Join(homeDir, ".gemini", "antigravity-cli", "antigravity-oauth-token"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return providerProbeResult{status: probeStatusNeedsAuth, detail: "missing ~/.gemini/antigravity-cli/antigravity-oauth-token"}
		}
		return providerProbeResult{status: probeStatusProbeError, detail: "failed to read Antigravity OAuth token"}
	}
	if strings.TrimSpace(string(data)) == "" {
		return providerProbeResult{status: probeStatusNeedsAuth, detail: "Antigravity OAuth token is empty"}
	}
	return providerProbeResult{status: probeStatusConfigured}
}

func probeMimoCode(homeDir string) providerProbeResult {
	if _, ok := findProbeBinary("mimo", homeDir); !ok {
		return providerProbeResult{status: probeStatusNotInstalled, detail: "mimo executable not found in probe PATH"}
	}

	// XIAOMI_API_KEY is the headless auth path (mirrors the GitHub CLI
	// token-env precedent); the auth.json credential store is the
	// `mimo providers login` path.
	if strings.TrimSpace(os.Getenv("XIAOMI_API_KEY")) != "" {
		return providerProbeResult{status: probeStatusConfigured}
	}

	authPath := mimoCodeAuthPath(homeDir)
	data, err := os.ReadFile(authPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return providerProbeResult{status: probeStatusNeedsAuth, detail: fmt.Sprintf("set XIAOMI_API_KEY or run `mimo providers login` (missing %s)", authPath)}
		}
		return providerProbeResult{status: probeStatusProbeError, detail: fmt.Sprintf("failed to read %s", authPath)}
	}
	var credentials map[string]json.RawMessage
	if err := json.Unmarshal(data, &credentials); err != nil {
		return providerProbeResult{status: probeStatusProbeError, detail: fmt.Sprintf("invalid JSON in %s", authPath)}
	}
	if len(credentials) == 0 {
		return providerProbeResult{status: probeStatusNeedsAuth, detail: fmt.Sprintf("no credentials in %s; set XIAOMI_API_KEY or run `mimo providers login`", authPath)}
	}
	return providerProbeResult{status: probeStatusConfigured}
}

// probeOpenCode recognizes OpenCode by its executable and the credential
// store written by `opencode auth login`. OpenCode keeps that store under
// the XDG data root, the same layout its fork mimo uses.
func probeOpenCode(homeDir string) providerProbeResult {
	if _, ok := findProbeBinary("opencode", homeDir); !ok {
		return providerProbeResult{status: probeStatusNotInstalled, detail: "opencode executable not found in probe PATH"}
	}

	authPath := openCodeAuthPath(homeDir)
	data, err := os.ReadFile(authPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return providerProbeResult{status: probeStatusNeedsAuth, detail: fmt.Sprintf("run `opencode auth login` (missing %s)", authPath)}
		}
		return providerProbeResult{status: probeStatusProbeError, detail: fmt.Sprintf("failed to read %s", authPath)}
	}
	var credentials map[string]json.RawMessage
	if err := json.Unmarshal(data, &credentials); err != nil {
		return providerProbeResult{status: probeStatusProbeError, detail: fmt.Sprintf("invalid JSON in %s", authPath)}
	}
	if len(credentials) == 0 {
		return providerProbeResult{status: probeStatusNeedsAuth, detail: fmt.Sprintf("no credentials in %s; run `opencode auth login`", authPath)}
	}
	return providerProbeResult{status: probeStatusConfigured}
}

// probePi recognizes the pi coding agent by the presence of its auth
// credential store at ~/.pi/agent/auth.json. pi writes that file on a
// successful login, so its existence is the single configured/not-ready
// signal — the probe deliberately does not parse the contents, to avoid
// coupling to pi's evolving auth.json schema.
func probePi(homeDir string) providerProbeResult {
	if _, ok := findProbeBinary("pi", homeDir); !ok {
		return providerProbeResult{status: probeStatusNotInstalled, detail: "pi executable not found in probe PATH"}
	}

	authPath := filepath.Join(homeDir, ".pi", "agent", "auth.json")
	if _, err := os.Stat(authPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return providerProbeResult{status: probeStatusNeedsAuth, detail: "missing ~/.pi/agent/auth.json"}
		}
		return providerProbeResult{status: probeStatusProbeError, detail: fmt.Sprintf("failed to stat %s", authPath)}
	}
	return providerProbeResult{status: probeStatusConfigured}
}

// probeZCode reports readiness for the ZCode harness. ZCode ships no
// launchable CLI of its own, so "installed" means the engine's adapter is on
// the probe path (see internal/worker/adapters/zcode) and the adapter's two
// hard preconditions are satisfied: a readable CLI bundle at ZCODE_CJS, and a
// credential in ZCODE_API_KEY. There is no on-disk credential store to fall
// back to — ZCode reads its key from the environment.
func probeZCode(homeDir string) providerProbeResult {
	if _, ok := findProbeBinary(zcodeadapter.ExecutableName, homeDir); !ok {
		return providerProbeResult{
			status: probeStatusNotInstalled,
			detail: fmt.Sprintf("%s adapter not found in probe PATH", zcodeadapter.ExecutableName),
		}
	}

	bundle := strings.TrimSpace(os.Getenv("ZCODE_CJS"))
	if bundle == "" {
		return providerProbeResult{status: probeStatusInvalidConfiguration, detail: "set ZCODE_CJS to the ZCode CLI bundle"}
	}
	if _, err := os.Stat(bundle); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return providerProbeResult{status: probeStatusInvalidConfiguration, detail: fmt.Sprintf("ZCODE_CJS %s does not exist", bundle)}
		}
		return providerProbeResult{status: probeStatusProbeError, detail: fmt.Sprintf("failed to read ZCODE_CJS %s", bundle)}
	}
	// Same order the adapter checks in, so readiness and a real launch fail on
	// the same thing first.
	if strings.TrimSpace(os.Getenv("ZCODE_API_KEY")) == "" {
		return providerProbeResult{status: probeStatusNeedsAuth, detail: "set ZCODE_API_KEY"}
	}
	if detail := zcodeNodeFloorDetail(homeDir); detail != "" {
		return providerProbeResult{status: probeStatusInvalidConfiguration, detail: detail}
	}
	return providerProbeResult{status: probeStatusConfigured}
}

// zcodeNodeFloorDetail reports why node is unusable for the ZCode bundle, or ""
// when it is fine. The bundle imports node:sqlite, so the floor is 22.5 — a
// distro node 18 on PATH dies with a bare "No such built-in module:
// node:sqlite" at the first turn. The adapter enforces the same floor at
// launch; checking it here turns a mid-run pane death into a readiness answer.
func zcodeNodeFloorDetail(homeDir string) string {
	const guidance = "the ZCode bundle needs node >= 22.5 (it imports node:sqlite) — set ZCODE_NODE_BIN"
	node := strings.TrimSpace(os.Getenv("ZCODE_NODE_BIN"))
	if node == "" {
		found, ok := findProbeBinary("node", homeDir)
		if !ok {
			return "no node found in probe PATH; " + guidance
		}
		node = found
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := providerProbeCommandContext(ctx, node, "--version").Output()
	if err != nil {
		return fmt.Sprintf("%s could not report a version; %s", node, guidance)
	}
	major, minor, ok := parseNodeVersion(string(out))
	if !ok {
		return fmt.Sprintf("%s reported an unparsable version; %s", node, guidance)
	}
	if major > 22 || (major == 22 && minor >= 5) {
		return ""
	}
	return fmt.Sprintf("%s is v%d.%d; %s", node, major, minor, guidance)
}

func parseNodeVersion(raw string) (major, minor int, ok bool) {
	fields := strings.SplitN(strings.TrimPrefix(strings.TrimSpace(raw), "v"), ".", 3)
	if len(fields) < 2 {
		return 0, 0, false
	}
	major, err := strconv.Atoi(fields[0])
	if err != nil {
		return 0, 0, false
	}
	minor, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// mimoCodeAuthPath resolves the credential store written by
// `mimo providers login`. mimo (an OpenCode fork) places it under the XDG
// data root: $XDG_DATA_HOME when set to an absolute path, otherwise
// ~/.local/share.
func mimoCodeAuthPath(homeDir string) string {
	return filepath.Join(xdgDataRoot(homeDir), "mimocode", "auth.json")
}

// openCodeAuthPath resolves the credential store written by
// `opencode auth login`: $XDG_DATA_HOME/opencode/auth.json when
// XDG_DATA_HOME is an absolute path, otherwise ~/.local/share/opencode.
func openCodeAuthPath(homeDir string) string {
	return filepath.Join(xdgDataRoot(homeDir), "opencode", "auth.json")
}

// xdgDataRoot returns $XDG_DATA_HOME when it is set to an absolute path,
// otherwise ~/.local/share.
func xdgDataRoot(homeDir string) string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		return xdg
	}
	return filepath.Join(homeDir, ".local", "share")
}

func probeGitHubCLI(ctx context.Context, homeDir string) providerProbeResult {
	ghPath, ok := findProbeBinary("gh", homeDir)
	if !ok {
		return providerProbeResult{status: probeStatusNotInstalled, detail: "gh executable not found in probe PATH"}
	}
	if githubCLITokenConfigured() {
		return providerProbeResult{status: probeStatusConfigured}
	}

	data, err := os.ReadFile(githubCLIHostsPath(homeDir))
	if err == nil {
		var hosts map[string]githubAuthHost
		if err := yaml.Unmarshal(data, &hosts); err != nil {
			return providerProbeResult{status: probeStatusProbeError, detail: "invalid YAML in GitHub CLI hosts file"}
		}

		for _, host := range hosts {
			if nonEmptyString(host.OAuthToken) || nonEmptyString(host.Token) {
				return providerProbeResult{status: probeStatusConfigured}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return providerProbeResult{status: probeStatusProbeError, detail: "failed to read GitHub CLI hosts file"}
	}

	return probeGitHubCLIAuthStatus(ctx, homeDir, ghPath)
}

func githubCLIHostsPath(homeDir string) string {
	if configDir := strings.TrimSpace(os.Getenv("GH_CONFIG_DIR")); configDir != "" {
		return filepath.Join(configDir, "hosts.yml")
	}
	if xdgConfigHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdgConfigHome != "" {
		return filepath.Join(xdgConfigHome, "gh", "hosts.yml")
	}
	return filepath.Join(homeDir, ".config", "gh", "hosts.yml")
}

func githubCLITokenConfigured() bool {
	return nonEmptyString(os.Getenv("GH_TOKEN")) ||
		nonEmptyString(os.Getenv("GITHUB_TOKEN")) ||
		nonEmptyString(os.Getenv("GH_ENTERPRISE_TOKEN")) ||
		nonEmptyString(os.Getenv("GITHUB_ENTERPRISE_TOKEN"))
}

func probeGitHubCLIAuthStatus(ctx context.Context, homeDir, ghPath string) providerProbeResult {
	stdout, stderr, err := runProbeCommandWithEnv(
		ctx,
		homeDir,
		5*time.Second,
		gitHubCLIProbeCommandEnv(),
		ghPath,
		"auth",
		"status",
	)
	if err == nil {
		return providerProbeResult{status: probeStatusConfigured}
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if strings.TrimSpace(stdout) != "" || strings.TrimSpace(stderr) != "" {
			return providerProbeResult{status: probeStatusNeedsAuth, detail: "gh auth status reports no stored login"}
		}
	}
	return providerProbeResult{status: probeStatusProbeError, detail: "gh auth status failed without diagnostic output"}
}

func findProbeBinary(name, homeDir string) (string, bool) {
	// Readiness probes use a deterministic, user-aware path rather than the
	// ambient process PATH so API calls do not depend on shell-specific edits.
	for _, dir := range providerProbeSearchDirs(homeDir, providerProbeGOOS, providerProbePathEnv) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, name)
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		if info.Mode()&0o111 == 0 {
			continue
		}
		return candidate, true
	}
	return "", false
}

func providerProbeSearchDirs(homeDir, goos, basePath string) []string {
	return providerProbeExpandDirs(homeDir, goos, basePath)
}

func providerProbeSearchPath(homeDir string) string {
	return strings.Join(providerProbeSearchDirs(homeDir, providerProbeGOOS, providerProbePathEnv), string(os.PathListSeparator))
}

func runProbeCommandWithEnv(
	ctx context.Context,
	homeDir string,
	timeout time.Duration,
	extraEnv []string,
	path string,
	args ...string,
) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := providerProbeCommandContext(ctx, path, args...)
	cmd.Dir = homeDir
	cmd.Env = append(probeCommandEnv(homeDir), extraEnv...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	return strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()), err
}

func probeCommandEnv(homeDir string) []string {
	env := []string{
		"HOME=" + homeDir,
		"PATH=" + providerProbeSearchPath(homeDir),
		"TERM=dumb",
		"NO_COLOR=1",
		"LC_ALL=C.UTF-8",
	}
	// USER/LOGNAME are required on macOS for Keychain access — without them
	// Claude Code cannot read its stored OAuth credentials and reports
	// loggedIn: false even when the user is authenticated.
	for _, key := range []string{"USER", "LOGNAME"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	if xdgConfigHome := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdgConfigHome != "" {
		env = append(env, "XDG_CONFIG_HOME="+xdgConfigHome)
	} else {
		env = append(env, "XDG_CONFIG_HOME="+filepath.Join(homeDir, ".config"))
	}
	if xdgStateHome := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); xdgStateHome != "" {
		env = append(env, "XDG_STATE_HOME="+xdgStateHome)
	} else {
		env = append(env, "XDG_STATE_HOME="+filepath.Join(homeDir, ".local", "state"))
	}
	return env
}

// claudeProbeCommandEnv forwards the variables that decide how Claude Code
// authenticates. ANTHROPIC_BASE_URL with ANTHROPIC_AUTH_TOKEN is a gateway
// login: the city's sessions inherit both from the supervisor's environment,
// so the probe must see them too, or it reports "not logged in" for a city
// whose agents can reach Claude. Claude reports that route as
// oauth_token/firstParty, which the probe already accepts; API-key setups stay
// unsupported because ANTHROPIC_API_KEY is not forwarded.
func claudeProbeCommandEnv() []string {
	return probeEnvVars("CLAUDE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN")
}

func gitHubCLIProbeCommandEnv() []string {
	return probeEnvVars(
		"GH_CONFIG_DIR",
		"GH_HOST",
		"GH_TOKEN",
		"GITHUB_TOKEN",
		"GH_ENTERPRISE_TOKEN",
		"GITHUB_ENTERPRISE_TOKEN",
	)
}

func probeEnvVars(keys ...string) []string {
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func codexTokensConfigured(tokens json.RawMessage) bool {
	trimmed := bytes.TrimSpace(tokens)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return false
	}

	var payload map[string]any
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return false
	}
	return nonEmptyString(payload["access_token"]) ||
		nonEmptyString(payload["id_token"]) ||
		nonEmptyString(payload["refresh_token"])
}

func geminiOAuthCredsConfigured(payload map[string]any) bool {
	return nonEmptyString(payload["refresh_token"])
}

func nonEmptyString(value any) bool {
	text, ok := value.(string)
	return ok && strings.TrimSpace(text) != ""
}
