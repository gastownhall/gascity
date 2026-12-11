package api

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionauto "github.com/gastownhall/gascity/internal/runtime/auto"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/shellquote"
)

func TestShellJoinArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"empty slice", nil, ""},
		{"single arg no metachar", []string{"--model"}, "--model"},
		{"two clean args", []string{"--model", "opus"}, "--model opus"},
		{"arg with space", []string{"hello world"}, "'hello world'"},
		{"arg with single quote", []string{"it's"}, "'it'\\''s'"},
		{"empty string arg", []string{""}, "''"},
		{"mixed clean and dirty", []string{"--flag", "value with space", "--other"}, "--flag 'value with space' --other"},
		{"arg with special chars", []string{"$(whoami)"}, "'$(whoami)'"},
		{"arg with semicolon", []string{"foo;bar"}, "'foo;bar'"},
		{"multiple special", []string{"a b", "c'd", "e|f"}, "'a b' 'c'\\''d' 'e|f'"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shellquote.Join(tt.args)
			if got != tt.want {
				t.Errorf("shellquote.Join(%q) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}

func TestBuildSessionResumeUsesResolvedProviderCommand(t *testing.T) {
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "mayor", Provider: "wrapped"},
		},
		Providers: map[string]config.ProviderSpec{
			"wrapped": {
				DisplayName:       "Wrapped Gemini",
				Command:           "aimux",
				Args:              []string{"run", "gemini", "--", "--approval-mode", "yolo"},
				PathCheck:         "true", // use /usr/bin/true so LookPath succeeds in CI
				ReadyPromptPrefix: "> ",
				Env: map[string]string{
					"GC_HOME": "/tmp/gc-accept-home",
				},
			},
		},
	}

	srv := New(fs)
	info := session.Info{
		ID:       "gc-1",
		Template: "mayor",
		Command:  "gemini --approval-mode yolo",
		Provider: "wrapped",
		WorkDir:  "/tmp/workdir",
	}

	cmd, hints, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "aimux run gemini -- --approval-mode yolo"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
	if got, want := hints.WorkDir, "/tmp/workdir"; got != want {
		t.Fatalf("hints.WorkDir = %q, want %q", got, want)
	}
	if got, want := hints.ReadyPromptPrefix, "> "; got != want {
		t.Fatalf("hints.ReadyPromptPrefix = %q, want %q", got, want)
	}
	if got, want := hints.Env["GC_HOME"], "/tmp/gc-accept-home"; got != want {
		t.Fatalf("hints.Env[GC_HOME] = %q, want %q", got, want)
	}
}

func TestBuildSessionResumeAppliesTemplateOverridesToExplicitResumeCommand(t *testing.T) {
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Providers: map[string]config.ProviderSpec{
			"codex-provider": {
				Command:       "codex",
				ResumeCommand: "codex resume {{.SessionKey}} --ask-for-approval on-request",
				ResumeFlag:    "resume",
				ResumeStyle:   "subcommand",
				SessionIDFlag: "--session-id",
				PathCheck:     "true",
				OptionsSchema: []config.ProviderOption{{
					Key: "permission_mode",
					Choices: []config.OptionChoice{
						{Value: "default", FlagArgs: []string{"--ask-for-approval", "on-request"}},
						{Value: "plan", FlagArgs: []string{"--ask-for-approval", "never"}},
					},
				}},
			},
		},
	}
	mgr := session.NewManagerWithOptions(beadstest.Sessions(fs.cityBeadStore), fs.sp, session.WithCityPath(fs.cityPath))
	info, err := mgr.CreateSession(context.Background(), session.CreateOptions{Template: "codex-provider", Title: "chat", Command: "codex --ask-for-approval on-request", WorkDir: "/tmp/workdir", Provider: "codex-provider", Env: nil, Resume: session.ProviderResume{
		ResumeFlag:    "resume",
		ResumeStyle:   "subcommand",
		ResumeCommand: "codex resume {{.SessionKey}} --ask-for-approval on-request",
		SessionIDFlag: "--session-id",
	}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := fs.cityBeadStore.SetMetadata(info.ID, "template_overrides", `{"permission_mode":"plan"}`); err != nil {
		t.Fatalf("SetMetadata(template_overrides): %v", err)
	}

	srv := New(fs)
	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	want := "codex resume --ask-for-approval never " + info.SessionKey
	if cmd != want {
		t.Fatalf("resume command = %q, want %q", cmd, want)
	}
}

func TestBuildSessionResumePreservesStoredResolvedCommand(t *testing.T) {
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "mayor", Provider: "wrapped"},
		},
		Providers: map[string]config.ProviderSpec{
			"wrapped": {
				DisplayName: "Wrapped Claude",
				Command:     "claude",
				PathCheck:   "true",
			},
		},
	}

	srv := New(fs)
	info := session.Info{
		ID:       "gc-1",
		Template: "mayor",
		Command:  "claude --dangerously-skip-permissions --settings /tmp/settings.json",
		Provider: "wrapped",
		WorkDir:  "/tmp/workdir",
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "claude --dangerously-skip-permissions --settings /tmp/settings.json"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
}

// TestBuildSessionResumeRebuildsBareStoredCommandForPoolClaudeAgent is a
// regression test for gastownhall/gascity#799: when a pool-agent session
// resumed through the control-dispatcher path has only the bare
// provider binary ("claude") as its stored command, the API must
// re-inject schema defaults (--dangerously-skip-permissions) and the
// provider-owned --settings path from the current resolved config.
// Before the fix, the bare stored command was preserved as-is and pool
// workers wedged on interactive permission prompts on resume.
func TestBuildSessionResumeRebuildsBareStoredCommandForPoolClaudeAgent(t *testing.T) {
	fs := newSessionFakeState(t)
	claude := config.BuiltinProviders()["claude"]
	claude.PathCheck = "true" // use /usr/bin/true so LookPath succeeds in CI
	maxActive := 3
	gcDir := filepath.Join(fs.cityPath, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gcDir, "settings.json"), []byte(`{"hooks":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{
				Name:              "perspective_planner",
				Provider:          "claude",
				MaxActiveSessions: &maxActive,
			},
		},
		Providers: map[string]config.ProviderSpec{
			"claude": claude,
		},
	}

	srv := New(fs)
	info := session.Info{
		ID:         "gc-1",
		Template:   "perspective_planner",
		Command:    "claude",
		Provider:   "claude",
		WorkDir:    fs.cityPath,
		SessionKey: "abc-123",
		ResumeFlag: "--resume",
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if !strings.Contains(cmd, "--dangerously-skip-permissions") {
		t.Fatalf("resume command missing default args:\n  got: %s", cmd)
	}
	if !strings.Contains(cmd, "--resume abc-123") {
		t.Fatalf("resume command missing resume flag:\n  got: %s", cmd)
	}
	if !strings.Contains(cmd, "--settings") {
		t.Fatalf("resume command missing settings arg:\n  got: %s", cmd)
	}
}

func TestBuildSessionResumeUsesStoredACPCommandForProviderSession(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Providers: map[string]config.ProviderSpec{
			"opencode": {
				DisplayName: "OpenCode",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
				ACPArgs:     []string{"acp"},
			},
		},
	}

	state := &stateWithSessionProvider{
		fakeState: fs,
		provider:  sessionauto.New(runtime.NewFake(), runtime.NewFake()),
	}
	srv := New(state)
	info := session.Info{
		ID:        "gc-1",
		Template:  "opencode",
		Command:   "/bin/echo",
		Provider:  "opencode",
		Transport: "acp",
		WorkDir:   "/tmp/workdir",
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo acp"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
}

func TestBuildSessionResumeFallsBackToStoredCommandWhenTemplateOverridesInvalid(t *testing.T) {
	fs := newSessionFakeState(t)
	fs.cfg.Providers["test-agent"] = config.ProviderSpec{
		Command:   "/bin/echo",
		PathCheck: "true",
	}

	info := createTestSession(t, fs.cityBeadStore, fs.sp, "Chat")
	info.Template = "myrig/worker"
	info.Provider = "test-agent"
	info.Command = "/bin/echo --stored"
	if err := fs.cityBeadStore.SetMetadata(info.ID, "template_overrides", "{"); err != nil {
		t.Fatalf("SetMetadata(template_overrides): %v", err)
	}

	srv := New(fs)
	var logBuf bytes.Buffer
	t.Cleanup(captureLog(t, &logBuf))
	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo --stored"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
	assertOneUnhonoredPinWarning(t, logBuf.String(), info.ID, "parsing template overrides")
}

func TestBuildSessionResumeHonorsDeclaredTemplateOptionPinWithoutWarning(t *testing.T) {
	fs := newSessionFakeState(t)
	fs.cfg.Providers["probe"] = unhonoredPinProbeProvider()
	mgr := session.NewManagerWithOptions(beadstest.Sessions(fs.cityBeadStore), fs.sp, session.WithCityPath(fs.cityPath))
	info, err := mgr.CreateSession(context.Background(), session.CreateOptions{
		Template: "probe", Title: "chat", Command: "probe-cli --mode default",
		WorkDir: t.TempDir(), Provider: "probe", Hints: runtime.Config{},
		ExtraMeta: map[string]string{"session_origin": "manual"},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := fs.cityBeadStore.SetMetadata(info.ID, "template_overrides", `{"permission_mode":"plan"}`); err != nil {
		t.Fatalf("SetMetadata(template_overrides): %v", err)
	}

	srv := New(fs)
	var logBuf bytes.Buffer
	t.Cleanup(captureLog(t, &logBuf))
	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if !strings.Contains(cmd, "--mode plan") {
		t.Fatalf("resume command = %q, want it to contain %q", cmd, "--mode plan")
	}
	assertNoUnhonoredPinWarning(t, logBuf.String(), info.ID)
}

func TestBuildSessionResumeLogsUnhonoredTemplateOptionPin(t *testing.T) {
	for _, tc := range []struct {
		name          string
		storedCommand string
		resumeCommand string
		sessionKey    string
		overrides     string
		wantCommand   string
		wantCause     string
	}{
		{
			name:          "undeclared closed-option value falls back to stored command",
			storedCommand: "probe-cli --mode default",
			overrides:     `{"permission_mode":"bogus"}`,
			wantCommand:   "probe-cli --mode default",
			wantCause:     "invalid value for permission_mode: bogus",
		},
		{
			name:          "configured resume command survives an invalid pin",
			storedCommand: "probe-cli --mode default",
			resumeCommand: "probe-cli resume {{.SessionKey}}",
			sessionKey:    "key-7",
			overrides:     `{"permission_mode":"bogus"}`,
			wantCommand:   "probe-cli resume key-7",
			wantCause:     "invalid value for permission_mode: bogus",
		},
		{
			name:          "unknown option key falls back to stored command",
			storedCommand: "probe-cli --mode default",
			overrides:     `{"no_such_option":"x"}`,
			wantCommand:   "probe-cli --mode default",
			wantCause:     "unknown option",
		},
		{
			name:          "empty stored command falls back to configured command",
			storedCommand: "",
			overrides:     `{"permission_mode":"bogus"}`,
			wantCommand:   "probe-cli",
			wantCause:     "invalid value for permission_mode: bogus",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := newSessionFakeState(t)
			probe := unhonoredPinProbeProvider()
			probe.ResumeCommand = tc.resumeCommand
			fs.cfg.Providers["probe"] = probe
			mgr := session.NewManagerWithOptions(beadstest.Sessions(fs.cityBeadStore), fs.sp, session.WithCityPath(fs.cityPath))
			info, err := mgr.CreateSession(context.Background(), session.CreateOptions{
				Template: "probe", Title: "chat", Command: "probe-cli --mode default",
				WorkDir: t.TempDir(), Provider: "probe", Hints: runtime.Config{},
				ExtraMeta: map[string]string{"session_origin": "manual"},
			})
			if err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			info.Command = tc.storedCommand
			if tc.sessionKey != "" {
				info.SessionKey = tc.sessionKey
			}
			if err := fs.cityBeadStore.SetMetadata(info.ID, "template_overrides", tc.overrides); err != nil {
				t.Fatalf("SetMetadata(template_overrides): %v", err)
			}

			srv := New(fs)
			metadata := srv.sessionMetadata(info.ID)
			resolved, _, transport, _ := srv.resolveSessionRuntimeWithMetadata(info, metadata)
			if resolved == nil {
				t.Fatal("provider did not resolve")
			}
			overrides, err := session.ParseTemplateOverrides(metadata)
			if err != nil {
				t.Fatalf("ParseTemplateOverrides: %v", err)
			}
			if _, err := config.BuildProviderLaunchCommand(fs.cityPath, resolved, overrides, transport); err == nil {
				t.Fatal("precondition: BuildProviderLaunchCommand accepted the pin, want a rejection")
			}

			var logBuf bytes.Buffer
			t.Cleanup(captureLog(t, &logBuf))
			cmd, _, err := srv.buildSessionResume(info)
			if err != nil {
				t.Fatalf("buildSessionResume: %v", err)
			}
			if cmd != tc.wantCommand {
				t.Fatalf("resume command = %q, want %q", cmd, tc.wantCommand)
			}
			assertOneUnhonoredPinWarning(t, logBuf.String(), info.ID, tc.wantCause)
		})
	}
}

func TestBuildSessionResumeUsesStoredACPCommandForLegacyProviderSessionWithoutTransportMetadataWithoutSessionAutoProvider(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Providers: map[string]config.ProviderSpec{
			"opencode": {
				DisplayName: "OpenCode",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
				ACPArgs:     []string{"acp"},
			},
		},
	}

	srv := New(fs)
	info := session.Info{
		ID:       "gc-1",
		Template: "opencode",
		Command:  "/bin/echo acp",
		Provider: "opencode",
		WorkDir:  "/tmp/workdir",
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo acp"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
}

func TestBuildSessionResumeUsesStoredACPCommandForLegacyProviderSessionWithoutTransportMetadata(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Providers: map[string]config.ProviderSpec{
			"opencode": {
				DisplayName: "OpenCode",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
				ACPArgs:     []string{"acp"},
			},
		},
	}

	state := &stateWithSessionProvider{
		fakeState: fs,
		provider:  sessionauto.New(runtime.NewFake(), runtime.NewFake()),
	}
	srv := New(state)
	info := session.Info{
		ID:       "gc-1",
		Template: "opencode",
		Command:  "/bin/echo acp",
		Provider: "opencode",
		WorkDir:  "/tmp/workdir",
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo acp"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
}

func TestBuildSessionResumeUsesStoredACPCommandForLegacyProviderSessionOnACPEnabledCustomProvider(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Providers: map[string]config.ProviderSpec{
			"custom-acp": {
				DisplayName: "Custom ACP",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
				ACPArgs:     []string{"acp"},
			},
		},
	}

	srv := New(fs)
	info := session.Info{
		ID:       "gc-1",
		Template: "custom-acp",
		Command:  "/bin/echo acp",
		Provider: "custom-acp",
		WorkDir:  "/tmp/workdir",
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo acp"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
}

func TestBuildSessionResumeUsesStoredACPTransportForTemplateSession(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "opencode", Session: "acp"},
		},
		Providers: map[string]config.ProviderSpec{
			"opencode": {
				DisplayName: "OpenCode",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
				ACPArgs:     []string{"acp"},
			},
		},
	}

	srv := New(fs)
	info := session.Info{
		ID:        "gc-1",
		Template:  "worker",
		Command:   "/bin/echo",
		Provider:  "opencode",
		Transport: "acp",
		WorkDir:   "/tmp/workdir",
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo acp"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
}

func TestBuildSessionResumeDoesNotInferConfiguredACPTransportForTemplateSessionWithoutStoredMetadata(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "opencode", Session: "acp"},
		},
		Providers: map[string]config.ProviderSpec{
			"opencode": {
				DisplayName: "OpenCode",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
				ACPArgs:     []string{"acp"},
			},
		},
	}

	srv := New(fs)
	info := session.Info{
		ID:       "gc-1",
		Template: "worker",
		Command:  "/bin/echo",
		Provider: "opencode",
		WorkDir:  "/tmp/workdir",
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
}

func TestResolvedSessionTransportUsesResumeMetadataForLegacyACPWithSameCommand(t *testing.T) {
	resolved := &config.ResolvedProvider{
		Command:    "/bin/echo",
		ACPCommand: "/bin/echo",
	}

	got := resolvedSessionTransport(session.Info{
		Command: "/bin/echo",
	}, resolved, "acp", map[string]string{
		"resume_flag": "--resume",
	}, false)
	if got != "acp" {
		t.Fatalf("resolvedSessionTransport() = %q, want acp", got)
	}
}

func TestLegacyACPTransportAmbiguousWithSameCommand(t *testing.T) {
	resolved := &config.ResolvedProvider{
		Command:    "/bin/echo",
		ACPCommand: "/bin/echo",
	}

	if !legacyACPTransportAmbiguous(resolved, "acp", "/bin/echo", nil) {
		t.Fatal("legacyACPTransportAmbiguous() = false, want true")
	}
}

func TestBuildSessionResumeUsesStartedConfigHashForLegacyProviderACPWithSameCommand(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Providers: map[string]config.ProviderSpec{
			"custom-acp": {
				DisplayName: "Custom ACP",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
			},
		},
	}
	fs.cfg.PackMCPDir = filepath.Join(fs.cityPath, "mcp")
	if err := os.MkdirAll(fs.cfg.PackMCPDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(mcp): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fs.cfg.PackMCPDir, "identity.template.toml"), []byte(`
name = "identity"
command = "/bin/mcp"
args = ["{{.AgentName}}"]
`), 0o644); err != nil {
		t.Fatalf("WriteFile(mcp): %v", err)
	}

	srv := New(fs)
	resolved, err := srv.resolveBareProvider("custom-acp")
	if err != nil {
		t.Fatalf("resolveBareProvider: %v", err)
	}
	mcpServers, err := srv.sessionMCPServers("custom-acp", "custom-acp", "custom-acp", fs.cityPath, "acp", "provider", nil)
	if err != nil {
		t.Fatalf("sessionMCPServers: %v", err)
	}
	startedHash := runtime.CoreFingerprint(runtime.Config{
		Command:    resolved.ACPCommandString(),
		Env:        resolved.Env,
		MCPServers: mcpServers,
	})
	bead, err := fs.cityBeadStore.Create(beads.Bead{
		Type: "session",
		Metadata: map[string]string{
			"mc_session_kind":     "provider",
			"started_config_hash": startedHash,
		},
	})
	if err != nil {
		t.Fatalf("Create(session bead): %v", err)
	}

	_, hints, err := srv.buildSessionResume(session.Info{
		ID:       bead.ID,
		Template: "custom-acp",
		Command:  "/bin/echo",
		Provider: "custom-acp",
		WorkDir:  fs.cityPath,
	})
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if len(hints.MCPServers) != 1 {
		t.Fatalf("len(hints.MCPServers) = %d, want 1", len(hints.MCPServers))
	}
}

func TestBuildSessionResumeUsesStoredACPCommandForLegacyTemplateSessionWithoutTransportMetadata(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "opencode", Session: "acp"},
		},
		Providers: map[string]config.ProviderSpec{
			"opencode": {
				DisplayName: "OpenCode",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
				ACPArgs:     []string{"acp"},
			},
		},
	}

	srv := New(fs)
	info := session.Info{
		ID:       "gc-1",
		Template: "worker",
		Command:  "/bin/echo acp",
		Provider: "opencode",
		WorkDir:  "/tmp/workdir",
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo acp"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
}

func TestBuildSessionResumeKeepsDefaultCommandForLegacyTemplateWithoutExplicitTransport(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "opencode"},
		},
		Providers: map[string]config.ProviderSpec{
			"opencode": {
				DisplayName: "OpenCode",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
				ACPArgs:     []string{"acp"},
			},
		},
	}

	srv := New(fs)
	info := session.Info{
		ID:       "gc-1",
		Template: "worker",
		Command:  "/bin/echo",
		Provider: "opencode",
		WorkDir:  "/tmp/workdir",
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
}

func TestBuildSessionResumeIgnoresMCPResolutionErrorForACPResume(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "opencode", Session: "acp"},
		},
		Providers: map[string]config.ProviderSpec{
			"opencode": {
				DisplayName: "OpenCode",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
				ACPArgs:     []string{"acp"},
			},
		},
	}
	fs.cfg.PackMCPDir = filepath.Join(fs.cityPath, "mcp")
	if err := os.MkdirAll(fs.cfg.PackMCPDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(mcp): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fs.cfg.PackMCPDir, "filesystem.toml"), []byte(`
name = "filesystem"
command = [broken
`), 0o644); err != nil {
		t.Fatalf("WriteFile(mcp): %v", err)
	}

	srv := New(fs)
	info := session.Info{
		ID:        "gc-1",
		Template:  "worker",
		Provider:  "opencode",
		Transport: "acp",
		WorkDir:   fs.cityPath,
	}

	cmd, hints, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo acp"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
	if len(hints.MCPServers) != 0 {
		t.Fatalf("Hints.MCPServers len = %d, want 0", len(hints.MCPServers))
	}
}

func TestBuildSessionResumeIgnoresMCPResolutionErrorWithoutACPTransport(t *testing.T) {
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "stub"},
		},
		Providers: map[string]config.ProviderSpec{
			"stub": {
				DisplayName: "Stub",
				Command:     "/bin/echo",
			},
		},
	}
	fs.cfg.PackMCPDir = filepath.Join(fs.cityPath, "mcp")
	if err := os.MkdirAll(fs.cfg.PackMCPDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(mcp): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fs.cfg.PackMCPDir, "filesystem.toml"), []byte(`
name = "filesystem"
command = [broken
`), 0o644); err != nil {
		t.Fatalf("WriteFile(mcp): %v", err)
	}

	srv := New(fs)
	info := session.Info{
		ID:       "gc-1",
		Template: "worker",
		Provider: "stub",
		WorkDir:  fs.cityPath,
	}

	cmd, _, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
}

func TestBuildSessionResumeUsesStoredAgentNameForResumeMCPMaterialization(t *testing.T) {
	supportsACP := true
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "ant",
			Dir:               "myrig",
			Provider:          "opencode",
			Session:           "acp",
			WorkDir:           ".gc/worktrees/{{.Rig}}/ants/{{.AgentBase}}",
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(4),
		}},
		Providers: map[string]config.ProviderSpec{
			"opencode": {
				DisplayName: "OpenCode",
				Command:     "/bin/echo",
				PathCheck:   "true",
				SupportsACP: &supportsACP,
				ACPCommand:  "/bin/echo",
				ACPArgs:     []string{"acp"},
			},
		},
	}
	fs.cfg.PackMCPDir = filepath.Join(fs.cityPath, "mcp")
	if err := os.MkdirAll(fs.cfg.PackMCPDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(mcp): %v", err)
	}
	if err := os.WriteFile(filepath.Join(fs.cfg.PackMCPDir, "identity.template.toml"), []byte(`
name = "identity"
command = "/bin/mcp"
args = ["{{.AgentName}}", "{{.WorkDir}}", "{{.TemplateName}}"]
`), 0o644); err != nil {
		t.Fatalf("WriteFile(mcp): %v", err)
	}

	workDir := filepath.Join(fs.cityPath, ".gc", "worktrees", "myrig", "ants", "ant")
	srv := New(fs)
	info := session.Info{
		ID:        "gc-1",
		Template:  "myrig/ant",
		Alias:     "ant",
		AgentName: "myrig/ant-adhoc-123",
		Provider:  "opencode",
		Transport: "acp",
		WorkDir:   workDir,
	}

	cmd, hints, err := srv.buildSessionResume(info)
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	if got, want := cmd, "/bin/echo acp"; got != want {
		t.Fatalf("resume command = %q, want %q", got, want)
	}
	if len(hints.MCPServers) != 1 {
		t.Fatalf("Hints.MCPServers len = %d, want 1", len(hints.MCPServers))
	}
	if got, want := hints.MCPServers[0].Args[0], info.AgentName; got != want {
		t.Fatalf("Args[0] = %q, want %q", got, want)
	}
	if got, want := hints.MCPServers[0].Args[1], workDir; got != want {
		t.Fatalf("Args[1] = %q, want %q", got, want)
	}
	if got, want := hints.MCPServers[0].Args[2], "myrig/ant"; got != want {
		t.Fatalf("Args[2] = %q, want %q", got, want)
	}
}
