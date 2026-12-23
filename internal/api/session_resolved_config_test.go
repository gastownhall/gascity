package api

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/convergence"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

func TestResolvedSessionConfigForProviderStampsProviderFamilyMetadata(t *testing.T) {
	alias := &config.ResolvedProvider{Name: "claude-max", BuiltinAncestor: "claude", Command: "/bin/echo"}
	cases := []struct {
		name           string
		resolved       *config.ResolvedProvider
		incoming, want map[string]string
	}{
		{"alias_over_nil", alias, nil, map[string]string{"provider_kind": "claude", "builtin_ancestor": "claude"}},
		{"alias_keeps_incoming", alias, map[string]string{"session_origin": "manual"}, map[string]string{"session_origin": "manual", "provider_kind": "claude", "builtin_ancestor": "claude"}},
		{"non_claude_alias", &config.ResolvedProvider{Name: "codex-fast", BuiltinAncestor: "codex", Command: "/bin/echo"}, nil, map[string]string{"provider_kind": "codex", "builtin_ancestor": "codex"}},
		{"conflicting_incoming_loses", alias, map[string]string{"provider_kind": "gemini", "builtin_ancestor": "gemini"}, map[string]string{"provider_kind": "claude", "builtin_ancestor": "claude"}},
		{"plain_nil_stays_nil", &config.ResolvedProvider{Name: "claude", Command: "/bin/echo"}, nil, nil},
		{"ancestor_equals_name", &config.ResolvedProvider{Name: "codex", BuiltinAncestor: "codex", Command: "/bin/echo"}, map[string]string{"session_origin": "manual"}, map[string]string{"session_origin": "manual"}},
		{"plain_never_clears_incoming", &config.ResolvedProvider{Name: "claude", Command: "/bin/echo"}, map[string]string{"provider_kind": "gemini"}, map[string]string{"provider_kind": "gemini"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := maps.Clone(tc.incoming)
			cfg, err := resolvedSessionConfigForProvider("/tmp/test-city", nil, runtime.ProgramStatusOff, "worker", "", "", "Worker", "", tc.incoming, tc.resolved, "", "/tmp/workdir", nil)
			if err != nil {
				t.Fatalf("resolvedSessionConfigForProvider: %v", err)
			}
			if !maps.Equal(cfg.Metadata, tc.want) {
				t.Errorf("Metadata = %v, want exactly %v", cfg.Metadata, tc.want)
			}
			if (cfg.Metadata == nil) != (tc.want == nil) {
				t.Errorf("Metadata nil = %v, want %v", cfg.Metadata == nil, tc.want == nil)
			}
			if !maps.Equal(tc.incoming, before) {
				t.Errorf("caller metadata mutated: got %v, before %v", tc.incoming, before)
			}
		})
	}
}

func TestResolvedSessionConfigForProviderStampsFamilyOnACPWithoutDroppingMCPMetadata(t *testing.T) {
	metadata := map[string]string{"session_origin": "named", "agent_name": "myrig/worker-adhoc-123"}
	cfg, err := resolvedSessionConfigForProvider("/tmp/test-city", nil, runtime.ProgramStatusOff, "worker", "", "myrig/worker", "Worker", "acp", metadata, &config.ResolvedProvider{Name: "claude-max", BuiltinAncestor: "claude", Command: "/bin/echo"}, "", "/tmp/workdir", []runtime.MCPServerConfig{{Name: "filesystem", Command: "/bin/mcp", Args: []string{"--stdio"}}})
	if err != nil {
		t.Fatalf("resolvedSessionConfigForProvider: %v", err)
	}
	for key, want := range map[string]string{"provider_kind": "claude", "builtin_ancestor": "claude", session.MCPIdentityMetadataKey: "myrig/worker-adhoc-123"} {
		if got := cfg.Metadata[key]; got != want {
			t.Errorf("Metadata[%s] = %q, want %q", key, got, want)
		}
	}
	for _, key := range []string{"provider_kind", "builtin_ancestor"} {
		if _, ok := metadata[key]; ok {
			t.Errorf("caller metadata gained stamp key %q", key)
		}
	}
}

func TestResolvedSessionConfigForProviderBuildsNormalizedConfig(t *testing.T) {
	t.Setenv("API_SESSION_WORKSPACE_VALUE", "expanded-workspace-value")
	metadata := map[string]string{
		"session_origin": "named",
		"agent_name":     "myrig/worker-adhoc-123",
	}
	workspaceEnv := map[string]string{
		"WORKSPACE_ONLY":         "$API_SESSION_WORKSPACE_VALUE",
		"SESSION_ENV_PRECEDENCE": "workspace",
		"GC_BIN":                 "/workspace/bin/gc",
	}
	env := map[string]string{
		"API_TOKEN":              "present",
		"SESSION_ENV_PRECEDENCE": "provider",
		"GC_BIN":                 "/provider/bin/gc",
	}
	mcpServers := []runtime.MCPServerConfig{{
		Name:    "filesystem",
		Command: "/bin/mcp",
		Args:    []string{"--stdio"},
	}}
	resolved := &config.ResolvedProvider{
		Name:                   "stub",
		Command:                "/bin/echo",
		ReadyPromptPrefix:      "stub-ready>",
		ReadyDelayMs:           250,
		NotReadyMarkers:        []string{"stub-not-ready"},
		ProcessNames:           []string{"echo"},
		EmitsPermissionWarning: true,
		Env:                    env,
		ResumeFlag:             "--resume",
		ResumeStyle:            "flag",
		ResumeCommand:          "resume-cmd",
		SessionIDFlag:          "--session-id",
	}

	cfg, err := resolvedSessionConfigForProvider(
		"/tmp/test-city",
		workspaceEnv,
		runtime.ProgramStatusOff,
		"worker",
		"worker-named",
		"myrig/worker",
		"Worker Named",
		"acp",
		metadata,
		resolved,
		"",
		"/tmp/workdir",
		mcpServers,
	)
	if err != nil {
		t.Fatalf("resolvedSessionConfigForProvider: %v", err)
	}

	if got, want := cfg.Runtime.Command, "/bin/echo"; got != want {
		t.Fatalf("Runtime.Command = %q, want %q", got, want)
	}
	if got, want := cfg.Runtime.Provider, "stub"; got != want {
		t.Fatalf("Runtime.Provider = %q, want %q", got, want)
	}
	if got, want := cfg.Runtime.WorkDir, "/tmp/workdir"; got != want {
		t.Fatalf("Runtime.WorkDir = %q, want %q", got, want)
	}
	if got, want := cfg.Runtime.Hints.WorkDir, "/tmp/workdir"; got != want {
		t.Fatalf("Runtime.Hints.WorkDir = %q, want %q", got, want)
	}
	if got, want := cfg.Runtime.Hints.ReadyPromptPrefix, "stub-ready>"; got != want {
		t.Fatalf("Runtime.Hints.ReadyPromptPrefix = %q, want %q", got, want)
	}
	if got, want := strings.Join(cfg.Runtime.Hints.NotReadyMarkers, ","), "stub-not-ready"; got != want {
		t.Fatalf("Runtime.Hints.NotReadyMarkers = %q, want %q", got, want)
	}
	if len(cfg.Runtime.Hints.MCPServers) != 1 {
		t.Fatalf("Runtime.Hints.MCPServers len = %d, want 1", len(cfg.Runtime.Hints.MCPServers))
	}
	if got, want := cfg.Runtime.Hints.MCPServers[0].Name, "filesystem"; got != want {
		t.Fatalf("Runtime.Hints.MCPServers[0].Name = %q, want %q", got, want)
	}
	if got, want := cfg.Runtime.Resume.SessionIDFlag, "--session-id"; got != want {
		t.Fatalf("Runtime.Resume.SessionIDFlag = %q, want %q", got, want)
	}
	if got, want := cfg.Metadata[session.MCPIdentityMetadataKey], "myrig/worker-adhoc-123"; got != want {
		t.Fatalf("Metadata[mcp_identity] = %q, want %q", got, want)
	}
	if got := cfg.Metadata[session.MCPServersSnapshotMetadataKey]; got == "" {
		t.Fatal("Metadata[mcp_servers_snapshot] = empty, want persisted snapshot")
	}

	metadata["session_origin"] = "mutated"
	env["API_TOKEN"] = "mutated"
	if got, want := cfg.Metadata["session_origin"], "named"; got != want {
		t.Fatalf("Metadata[session_origin] = %q, want %q", got, want)
	}
	if got, want := cfg.Runtime.SessionEnv["API_TOKEN"], "present"; got != want {
		t.Fatalf("Runtime.SessionEnv[API_TOKEN] = %q, want %q", got, want)
	}
	gcBin, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	for key, want := range map[string]string{
		"WORKSPACE_ONLY":         "expanded-workspace-value",
		"SESSION_ENV_PRECEDENCE": "provider",
		"GC_BIN":                 gcBin,
	} {
		if got := cfg.Runtime.SessionEnv[key]; got != want {
			t.Errorf("Runtime.SessionEnv[%s] = %q, want %q", key, got, want)
		}
		if got := cfg.Runtime.Hints.Env[key]; got != want {
			t.Errorf("Runtime.Hints.Env[%s] = %q, want %q", key, got, want)
		}
	}
	// PR #4577 review (behavioral-correctness major): the API create path must
	// pair authoritative GC_BIN with the same PATH prepend the CLI applies, so a
	// bare `gc` in the session resolves to this binary, not a colliding one.
	wantPATHPrefix := filepath.Dir(gcBin)
	for name, env := range map[string]map[string]string{
		"Runtime.SessionEnv": cfg.Runtime.SessionEnv,
		"Runtime.Hints.Env":  cfg.Runtime.Hints.Env,
	} {
		parts := strings.Split(env["PATH"], string(os.PathListSeparator))
		if len(parts) == 0 || parts[0] != wantPATHPrefix {
			t.Errorf("%s[PATH] = %q, want first entry %q (dir of GC_BIN)", name, env["PATH"], wantPATHPrefix)
		}
	}
}

// TestResolvedSessionConfigForProviderPinsControllerTokenEmpty is the
// regression for the PR #4577 review (security major): cityAnchoredSessionEnv
// expands workspace and provider env against the controller process, so a
// configured `GC_CONTROLLER_TOKEN = "$GC_CONTROLLER_TOKEN"` (or a literal)
// would otherwise leak the controller-only token into a managed session.
//
// Withheld means PRESENT AND EMPTY, not absent. This env is an overlay on an
// environment the managed session already inherits — the tmux server's global
// env, or os.Environ() on the subprocess/ACP paths — so an absent key is an
// inherited key, and asserting absence asserts the symptom of the bug. The
// copy-under-another-name shape is driven too: no key-level guard can catch
// `WORKSPACE_COPY = "$GC_CONTROLLER_TOKEN"`, only the masked expansion can.
func TestResolvedSessionConfigForProviderPinsControllerTokenEmpty(t *testing.T) {
	const token = "super-secret-controller-token"
	t.Setenv(convergence.TokenEnvVar, token)
	workspaceEnv := map[string]string{
		// Expands from the controller process env — the exact leak vector.
		convergence.TokenEnvVar: "$" + convergence.TokenEnvVar,
		"WORKSPACE_COPY":        "$" + convergence.TokenEnvVar,
	}
	cfg, err := resolvedSessionConfigForProvider(
		"/tmp/test-city",
		workspaceEnv,
		runtime.ProgramStatusOff,
		"worker",
		"",
		"myrig/worker",
		"Worker",
		"",
		nil,
		&config.ResolvedProvider{
			Name:    "stub",
			Command: "/bin/echo",
			Env: map[string]string{
				convergence.TokenEnvVar: "literal-token-value",
				"PROVIDER_COPY":         "${" + convergence.TokenEnvVar + "}",
			},
		},
		"",
		"/tmp/workdir",
		nil,
	)
	if err != nil {
		t.Fatalf("resolvedSessionConfigForProvider: %v", err)
	}
	for name, env := range map[string]map[string]string{
		"Runtime.SessionEnv": cfg.Runtime.SessionEnv,
		"Runtime.Hints.Env":  cfg.Runtime.Hints.Env,
	} {
		val, present := env[convergence.TokenEnvVar]
		if !present {
			t.Errorf("%s omits %s; want present and empty so the session cannot inherit the controller's value", name, convergence.TokenEnvVar)
		} else if val != "" {
			t.Errorf("%s[%s] = %q, want empty (a config-authored literal must not overwrite the pin)", name, convergence.TokenEnvVar, val)
		}
		for _, key := range []string{"WORKSPACE_COPY", "PROVIDER_COPY"} {
			if got := env[key]; got != "" {
				t.Errorf("%s[%s] = %q, want empty ($VAR expansion must not copy the controller token into another name)", name, key, got)
			}
		}
		for key, val := range env {
			if strings.Contains(val, token) {
				t.Errorf("%s[%s] = %q carries the controller token", name, key, val)
			}
		}
	}
}

// A controller started from an agent's pane carries that pane's demand-spawn
// keys. An API-created session is not demand-spawned and must not inherit
// them: each is withheld (present and empty), never omitted, because an
// omitted key is an inherited key (gastownhall/gascity#5738).
func TestResolvedSessionConfigForProviderWithholdsInheritedDemandSpawnEnv(t *testing.T) {
	keys := []string{"GC_SPAWN_ORIGIN", "GC_TRIGGER_BEAD_ID", "GC_TRIGGER_WORK_BEAD_ID", "GC_TRIGGER_BEAD_STORE_REF", "GC_TRIGGER_WORK_STORE_REF"}
	for _, key := range keys {
		t.Setenv(key, "ga-foreign")
	}
	cfg, err := resolvedSessionConfigForProvider(
		"/tmp/test-city",
		nil,
		runtime.ProgramStatusOff,
		"worker",
		"",
		"myrig/worker",
		"Worker",
		"",
		nil,
		&config.ResolvedProvider{Name: "stub", Command: "/bin/echo"},
		"",
		"/tmp/workdir",
		nil,
	)
	if err != nil {
		t.Fatalf("resolvedSessionConfigForProvider: %v", err)
	}
	for name, env := range map[string]map[string]string{
		"Runtime.SessionEnv": cfg.Runtime.SessionEnv,
		"Runtime.Hints.Env":  cfg.Runtime.Hints.Env,
	} {
		for _, key := range keys {
			if val, ok := env[key]; !ok || val != "" {
				t.Errorf("%s[%s] = (%q, present=%v), want (\"\", true) so the session cannot inherit the controller's copy", name, key, val, ok)
			}
		}
	}
}

func TestResolvedSessionConfigForProviderRejectsNilProvider(t *testing.T) {
	if _, err := resolvedSessionConfigForProvider(
		"/tmp/test-city",
		nil,
		runtime.ProgramStatusOff,
		"worker",
		"",
		"myrig/worker",
		"Worker",
		"",
		nil,
		nil,
		"",
		"/tmp/workdir",
		nil,
	); err == nil {
		t.Fatal("resolvedSessionConfigForProvider() error = nil, want error")
	}
}

func TestSessionCreateHintsSeedsRuntimeEnv(t *testing.T) {
	sessionEnv := map[string]string{
		"ANTHROPIC_AUTH_TOKEN": "api-create-anthropic-token",
		"ANTHROPIC_BASE_URL":   "https://resolved.example.test",
		"OLLAMA_API_KEY":       "api-create-ollama-token",
		"GC_CITY":              "/tmp/test-city",
	}

	hints := sessionCreateHints(&config.ResolvedProvider{Name: "stub"}, sessionEnv, nil, runtime.ProgramStatusArm{})

	for key, want := range sessionEnv {
		if got := hints.Env[key]; got != want {
			t.Errorf("Hints.Env[%s] = %q, want %q", key, got, want)
		}
	}
}

// TestSessionCreateHintsEnablesMouse locks the ga-c4w contract for the API
// session-create paths (provider-adhoc + named): they must resolve mouse-on so
// the tmux wheel drives copy-mode scrollback instead of leaking to the focused
// TUI. The runtime skips disableMouseAndActivity only when MouseOn is true (the
// guard in internal/runtime/tmux adapter), so this seam flips both API callers;
// the `gc session new` CLI resolves MouseOn separately in cmd/gc
// (workerSessionCreateHints + templateParamsToConfig). Headless agent sessions
// resolve MouseOn from cmd/gc/template_resolve.go and are unaffected (guarded
// separately in template_resolve_prompt_test.go).
func TestSessionCreateHintsEnablesMouse(t *testing.T) {
	hints := sessionCreateHints(&config.ResolvedProvider{Name: "stub"}, nil, nil, runtime.ProgramStatusArm{})
	if !hints.MouseOn {
		t.Error("sessionCreateHints().MouseOn = false, want true (interactive wheel→scrollback, ga-c4w)")
	}
}

// TestSessionResumeHintsEnablesMouse locks ga-c4w finding #2 and its ga-g7go
// follow-up: an interactive (session_origin=manual) session that is suspended/
// resumed or crash-restarted must keep mouse-on so the tmux wheel still drives
// copy-mode scrollback after resume — symmetric with sessionCreateHints. A
// controller-polled pool/headless resume must resolve mouse-OFF instead: the
// resume seam may not re-enable mouse on a polled agent. The earlier form proved
// only the interactive case and let the unconditional MouseOn=true default leak
// mouse-on onto resumed pool agents (ga-g7go).
func TestSessionResumeHintsEnablesMouse(t *testing.T) {
	if hints := sessionResumeHints(&config.ResolvedProvider{Name: "stub"}, "", nil, nil, true, runtime.ProgramStatusArm{}); !hints.MouseOn {
		t.Error("sessionResumeHints(interactive=true).MouseOn = false, want true (interactive wheel survives resume, ga-c4w)")
	}
	if hints := sessionResumeHints(&config.ResolvedProvider{Name: "stub"}, "", nil, nil, false, runtime.ProgramStatusArm{}); hints.MouseOn {
		t.Error("sessionResumeHints(interactive=false).MouseOn = true, want false (polled pool agent stays mouse-off, ga-g7go)")
	}
}

// TestResolvedSessionConfigForProviderSeedsCityRuntimeEnv is a
// regression test for upstream gastownhall/gascity#101 (re-opened):
// session-create paths through the API resolver dropped the
// city-anchored env vars (GC_CITY, GC_CITY_PATH, GC_CITY_RUNTIME_DIR)
// because they only forwarded resolved.Env (provider-only). The
// spawned shell then could not locate the city, so bd, mailboxes, and
// related tooling failed. Non-conflicting provider env vars are
// preserved; this test documents the merge contract.
func TestResolvedSessionConfigForProviderSeedsCityRuntimeEnv(t *testing.T) {
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "api-anthropic-token")
	t.Setenv("ANTHROPIC_BASE_URL", "https://process.example.test")
	t.Setenv("OLLAMA_API_KEY", "api-ollama-token")
	t.Setenv("GC_RIG", "caller-rig")
	t.Setenv("GC_SESSION_NAME", "caller-session")

	cityPath := t.TempDir()
	cfg, err := resolvedSessionConfigForProvider(
		cityPath,
		nil,
		runtime.ProgramStatusOff,
		"worker",
		"",
		"myrig/worker",
		"Worker",
		"",
		nil,
		&config.ResolvedProvider{
			Name:    "stub",
			Command: "/bin/echo",
			Env: map[string]string{
				"ANTHROPIC_BASE_URL": "https://resolved.example.test",
				"PROVIDER_TOKEN":     "ok",
			},
		},
		"",
		cityPath,
		nil,
	)
	if err != nil {
		t.Fatalf("resolvedSessionConfigForProvider: %v", err)
	}
	if got := cfg.Runtime.SessionEnv["GC_CITY"]; got != cityPath {
		t.Errorf("SessionEnv[GC_CITY] = %q, want %q", got, cityPath)
	}
	if got := cfg.Runtime.SessionEnv["GC_CITY_PATH"]; got != cityPath {
		t.Errorf("SessionEnv[GC_CITY_PATH] = %q, want %q", got, cityPath)
	}
	wantRuntimeDir := filepath.Join(cityPath, ".gc", "runtime")
	if got := cfg.Runtime.SessionEnv["GC_CITY_RUNTIME_DIR"]; got != wantRuntimeDir {
		t.Errorf("SessionEnv[GC_CITY_RUNTIME_DIR] = %q, want %q", got, wantRuntimeDir)
	}
	if got := cfg.Runtime.SessionEnv["PROVIDER_TOKEN"]; got != "ok" {
		t.Errorf("SessionEnv[PROVIDER_TOKEN] = %q, want %q (provider env preserved)", got, "ok")
	}
	for key, want := range map[string]string{
		"ANTHROPIC_AUTH_TOKEN": "api-anthropic-token",
		"ANTHROPIC_BASE_URL":   "https://resolved.example.test",
		"OLLAMA_API_KEY":       "api-ollama-token",
	} {
		if got := cfg.Runtime.SessionEnv[key]; got != want {
			t.Errorf("SessionEnv[%s] = %q, want %q", key, got, want)
		}
		if got := cfg.Runtime.Hints.Env[key]; got != want {
			t.Errorf("Hints.Env[%s] = %q, want %q", key, got, want)
		}
	}
	for _, key := range []string{"GC_RIG", "GC_SESSION_NAME"} {
		if got, present := cfg.Runtime.SessionEnv[key]; present {
			t.Errorf("SessionEnv[%s] = %q present, want absent caller context", key, got)
		}
		if got, present := cfg.Runtime.Hints.Env[key]; present {
			t.Errorf("Hints.Env[%s] = %q present, want absent caller context", key, got)
		}
	}
	// Identity-only contract (per Copilot review): GC_CONTROL_DISPATCHER_TRACE_DEFAULT
	// must NOT be seeded by the city-anchor reseed because it has to stay
	// per-dispatcher-qualified. template_resolve.go owns the qualified
	// override on the CLI create path; the API resume/create path must
	// not clobber it with the city-uniform default.
	if got, present := cfg.Runtime.SessionEnv["GC_CONTROL_DISPATCHER_TRACE_DEFAULT"]; present {
		t.Errorf("SessionEnv[GC_CONTROL_DISPATCHER_TRACE_DEFAULT] = %q present, want absent (identity-only)", got)
	}
	if got, present := cfg.Runtime.Hints.Env["GC_CONTROL_DISPATCHER_TRACE_DEFAULT"]; present {
		t.Errorf("Hints.Env[GC_CONTROL_DISPATCHER_TRACE_DEFAULT] = %q present, want absent (identity-only)", got)
	}
	if got := cfg.Runtime.Hints.Env["GC_CITY"]; got != cityPath {
		t.Errorf("Hints.Env[GC_CITY] = %q, want %q", got, cityPath)
	}
	if got := cfg.Runtime.Hints.Env["GC_CITY_PATH"]; got != cityPath {
		t.Errorf("Hints.Env[GC_CITY_PATH] = %q, want %q", got, cityPath)
	}
	if got := cfg.Runtime.Hints.Env["GC_CITY_RUNTIME_DIR"]; got != wantRuntimeDir {
		t.Errorf("Hints.Env[GC_CITY_RUNTIME_DIR] = %q, want %q", got, wantRuntimeDir)
	}
	if got := cfg.Runtime.Hints.Env["PROVIDER_TOKEN"]; got != "ok" {
		t.Errorf("Hints.Env[PROVIDER_TOKEN] = %q, want %q (provider env preserved)", got, "ok")
	}
}

// TestResolvedSessionConfigForProviderCityAnchorsBeatConflictingProviderEnv
// locks in the precedence contract: when the resolved provider env
// carries its own GC_CITY (e.g. left over from a stale config), the
// city-anchored reseed must win. Future refactors that reverse the
// merge order would re-introduce upstream #101 from the other side;
// this test fails fast on that regression.
func TestResolvedSessionConfigForProviderCityAnchorsBeatConflictingProviderEnv(t *testing.T) {
	cityPath := t.TempDir()
	cfg, err := resolvedSessionConfigForProvider(
		cityPath,
		nil,
		runtime.ProgramStatusOff,
		"worker",
		"",
		"myrig/worker",
		"Worker",
		"",
		nil,
		&config.ResolvedProvider{
			Name:    "stub",
			Command: "/bin/echo",
			Env: map[string]string{
				"GC_CITY":      "/wrong/city",
				"GC_CITY_PATH": "/wrong/city",
			},
		},
		"",
		cityPath,
		nil,
	)
	if err != nil {
		t.Fatalf("resolvedSessionConfigForProvider: %v", err)
	}
	if got := cfg.Runtime.SessionEnv["GC_CITY"]; got != cityPath {
		t.Errorf("SessionEnv[GC_CITY] = %q, want %q (city anchor must win over provider env)", got, cityPath)
	}
	if got := cfg.Runtime.SessionEnv["GC_CITY_PATH"]; got != cityPath {
		t.Errorf("SessionEnv[GC_CITY_PATH] = %q, want %q (city anchor must win over provider env)", got, cityPath)
	}
}

func TestCityAnchoredSessionEnvSkipsCityAnchorsWhenCityPathEmpty(t *testing.T) {
	providerEnv := map[string]string{
		"GC_CITY":        "/provider/city",
		"PROVIDER_TOKEN": "ok",
	}

	got := cityAnchoredSessionEnv(" \t\n ", nil, providerEnv)
	if got["GC_CITY"] != "/provider/city" {
		t.Fatalf("GC_CITY = %q, want provider value", got["GC_CITY"])
	}
	if got["PROVIDER_TOKEN"] != "ok" {
		t.Fatalf("PROVIDER_TOKEN = %q, want ok", got["PROVIDER_TOKEN"])
	}
	if _, ok := got["GC_CITY_PATH"]; ok {
		t.Fatalf("GC_CITY_PATH = %q, want absent when city path is empty", got["GC_CITY_PATH"])
	}
	if _, ok := got["GC_CITY_RUNTIME_DIR"]; ok {
		t.Fatalf("GC_CITY_RUNTIME_DIR = %q, want absent when city path is empty", got["GC_CITY_RUNTIME_DIR"])
	}

	providerEnv["PROVIDER_TOKEN"] = "mutated"
	if got["PROVIDER_TOKEN"] != "ok" {
		t.Fatalf("result env aliases provider env: PROVIDER_TOKEN = %q, want ok", got["PROVIDER_TOKEN"])
	}
}

// TestCityAnchoredSessionEnvSkipsLocalAnchorsWhenRemoteTargeted is the
// RED/GREEN regression for cr-vddb9.1: a nomad-routed remote session whose
// provider env carries GC_CITY_URL or GC_CITY_CONTEXT must never also
// receive the local city identity anchors (GC_CITY, GC_CITY_PATH,
// GC_CITY_ROOT, GC_CITY_RUNTIME_DIR). Seeding both makes the nested gc binary
// in that session fail closed at cmd/gc/remote_target.go's local-vs-remote
// conflict guard with "conflicting targets" (matches the D2 failure in wisp
// gcg--9223372036854774627 / session gcg--9223372036854774630 gating
// cr-u4plc.1).
//
// Withheld means PRESENT AND EMPTY, not absent — the same encoding asserted by
// TestResolvedSessionConfigForProviderPinsControllerTokenEmpty above. This env
// is an overlay on an environment the managed session already inherits, so an
// omitted key is an inherited key: a GC_CITY exported by the controller or
// living in the tmux server's global env would still reach the nested gc and
// still trip the guard. Only an explicit empty value is honored as
// withholding (tmux `env -u`, subprocess entry drop). GC_CITY_ROOT is covered
// because the guard trips on it and citylayout.CityIdentityEnvMap never seeds
// it, so nothing else clears an inherited value.
func TestCityAnchoredSessionEnvSkipsLocalAnchorsWhenRemoteTargeted(t *testing.T) {
	cityPath := t.TempDir()

	t.Run("remote via GC_CITY_URL", func(t *testing.T) {
		providerEnv := map[string]string{
			"GC_CITY_URL":    "https://remote.example.test",
			"PROVIDER_TOKEN": "ok",
		}
		got := cityAnchoredSessionEnv(cityPath, nil, providerEnv)
		for _, key := range []string{"GC_CITY", "GC_CITY_PATH", "GC_CITY_ROOT", "GC_CITY_RUNTIME_DIR"} {
			v, ok := got[key]
			if !ok {
				t.Errorf("%s absent; want present and empty when GC_CITY_URL targets a remote city (an omitted key is an inherited key)", key)
			} else if v != "" {
				t.Errorf("%s = %q, want empty", key, v)
			}
		}
		if got["GC_CITY_URL"] != "https://remote.example.test" {
			t.Errorf("GC_CITY_URL = %q, want preserved", got["GC_CITY_URL"])
		}
		if got["PROVIDER_TOKEN"] != "ok" {
			t.Errorf("PROVIDER_TOKEN = %q, want ok", got["PROVIDER_TOKEN"])
		}
	})

	t.Run("remote via GC_CITY_CONTEXT", func(t *testing.T) {
		providerEnv := map[string]string{
			"GC_CITY_CONTEXT": "remote-context",
		}
		got := cityAnchoredSessionEnv(cityPath, nil, providerEnv)
		for _, key := range []string{"GC_CITY", "GC_CITY_PATH", "GC_CITY_ROOT", "GC_CITY_RUNTIME_DIR"} {
			v, ok := got[key]
			if !ok {
				t.Errorf("%s absent; want present and empty when GC_CITY_CONTEXT targets a remote city (an omitted key is an inherited key)", key)
			} else if v != "" {
				t.Errorf("%s = %q, want empty", key, v)
			}
		}
	})

	t.Run("local — no remote keys present", func(t *testing.T) {
		got := cityAnchoredSessionEnv(cityPath, nil, map[string]string{"PROVIDER_TOKEN": "ok"})
		if got["GC_CITY"] != cityPath {
			t.Errorf("GC_CITY = %q, want %q (anchors still seeded when no remote target present)", got["GC_CITY"], cityPath)
		}
		if got["GC_CITY_PATH"] != cityPath {
			t.Errorf("GC_CITY_PATH = %q, want %q", got["GC_CITY_PATH"], cityPath)
		}
		wantRuntimeDir := filepath.Join(cityPath, ".gc", "runtime")
		if got["GC_CITY_RUNTIME_DIR"] != wantRuntimeDir {
			t.Errorf("GC_CITY_RUNTIME_DIR = %q, want %q", got["GC_CITY_RUNTIME_DIR"], wantRuntimeDir)
		}
	})
}

func TestResolvedSessionConfigForProviderSkipsStoredMCPMetadataForTmuxTransport(t *testing.T) {
	cfg, err := resolvedSessionConfigForProvider(
		"/tmp/test-city",
		nil,
		runtime.ProgramStatusOff,
		"worker",
		"",
		"myrig/worker",
		"Worker",
		"",
		map[string]string{
			"session_origin": "manual",
			"agent_name":     "myrig/worker-adhoc-123",
		},
		&config.ResolvedProvider{
			Name:    "stub",
			Command: "/bin/echo",
		},
		"",
		"/tmp/workdir",
		nil,
	)
	if err != nil {
		t.Fatalf("resolvedSessionConfigForProvider: %v", err)
	}
	if got := cfg.Metadata[session.MCPIdentityMetadataKey]; got != "" {
		t.Fatalf("Metadata[mcp_identity] = %q, want empty for tmux transport", got)
	}
	if got := cfg.Metadata[session.MCPServersSnapshotMetadataKey]; got != "" {
		t.Fatalf("Metadata[mcp_servers_snapshot] = %q, want empty for tmux transport", got)
	}
}
