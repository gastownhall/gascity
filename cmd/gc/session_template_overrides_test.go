package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// Characterization tests for the template_overrides parse seams folded onto
// session.ParseTemplateOverrides (ga-9s1a4a). Each case pins the observable
// result for the same raw metadata value, including error inputs, so the fold
// is provably behavior-preserving.

func TestApplyTemplateOverridesToConfig_ParseSeam(t *testing.T) {
	const baseCommand = "claude"
	tests := []struct {
		name        string
		metadata    map[string]string
		provider    *config.ResolvedProvider
		wantCommand string
	}{
		{name: "nil metadata", metadata: nil, provider: optionSchemaProvider(), wantCommand: baseCommand},
		{name: "empty value", metadata: map[string]string{"template_overrides": ""}, provider: optionSchemaProvider(), wantCommand: baseCommand},
		{name: "whitespace only", metadata: map[string]string{"template_overrides": "   "}, provider: optionSchemaProvider(), wantCommand: baseCommand},
		{name: "invalid json", metadata: map[string]string{"template_overrides": "{not json"}, provider: optionSchemaProvider(), wantCommand: baseCommand},
		{name: "empty object", metadata: map[string]string{"template_overrides": "{}"}, provider: optionSchemaProvider(), wantCommand: baseCommand},
		{name: "json null", metadata: map[string]string{"template_overrides": "null"}, provider: optionSchemaProvider(), wantCommand: baseCommand},
		{name: "nil provider", metadata: map[string]string{"template_overrides": `{"model":"sonnet"}`}, provider: nil, wantCommand: baseCommand},
		{
			name:     "initial_message only resolves no schema flags",
			metadata: map[string]string{"template_overrides": `{"initial_message":"hi"}`},
			provider: optionSchemaProvider(),
			// initial_message is excluded from option resolution and there are
			// no effective defaults, so the command stays untouched.
			wantCommand: baseCommand,
		},
		{
			name:        "unknown option key is rejected whole",
			metadata:    map[string]string{"template_overrides": `{"bogus":"x"}`},
			provider:    optionSchemaProvider(),
			wantCommand: baseCommand,
		},
		{
			name:        "valid override replaces schema flags",
			metadata:    map[string]string{"template_overrides": `{"model":"sonnet"}`},
			provider:    optionSchemaProvider(),
			wantCommand: "claude --model claude-sonnet-4-6",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agentCfg := runtime.Config{Command: baseCommand}
			tp := TemplateParams{Command: baseCommand, ResolvedProvider: tt.provider}
			applyTemplateOverridesToConfigInfo(&agentCfg, sessionpkg.Info{TemplateOverrides: tt.metadata["template_overrides"]}, tp)
			if agentCfg.Command != tt.wantCommand {
				t.Fatalf("Command = %q, want %q", agentCfg.Command, tt.wantCommand)
			}
		})
	}
}

func TestApplyTemplateOverridesToConfig_DefaultsPreservedAlongsideOverride(t *testing.T) {
	provider := optionSchemaProvider()
	provider.EffectiveDefaults = map[string]string{"effort": "low"}
	agentCfg := runtime.Config{Command: "claude"}
	tp := TemplateParams{Command: "claude", ResolvedProvider: provider}
	applyTemplateOverridesToConfigInfo(&agentCfg, sessionpkg.Info{TemplateOverrides: `{"model":"sonnet"}`}, tp)
	want := "claude --model claude-sonnet-4-6 --effort low"
	if agentCfg.Command != want {
		t.Fatalf("Command = %q, want %q", agentCfg.Command, want)
	}
}

func TestParseSessionTemplateOverridesForLaunch_ParseSeam(t *testing.T) {
	tests := []struct {
		name     string
		session  *beads.Bead
		want     map[string]string
		wantNone bool
		wantErr  bool
	}{
		{name: "nil session", session: nil, wantNone: true},
		{name: "nil metadata", session: &beads.Bead{ID: "gc-1"}, wantNone: true},
		{name: "empty value", session: &beads.Bead{ID: "gc-1", Metadata: map[string]string{"template_overrides": ""}}, wantNone: true},
		{name: "whitespace only", session: &beads.Bead{ID: "gc-1", Metadata: map[string]string{"template_overrides": " \t"}}, wantNone: true},
		{name: "json null", session: &beads.Bead{ID: "gc-1", Metadata: map[string]string{"template_overrides": "null"}}, wantNone: true},
		// Empty objects are equivalent to "no overrides" for every caller (len
		// checks, range loops, key lookups), so the pin is len==0, not nil-ness.
		// A parse failure is not: what was asked for is unknown.
		{name: "empty object", session: &beads.Bead{ID: "gc-1", Metadata: map[string]string{"template_overrides": "{}"}}, wantNone: true},
		{name: "invalid json", session: &beads.Bead{ID: "gc-1", Metadata: map[string]string{"template_overrides": "{not json"}}, wantErr: true},
		{name: "non-string value", session: &beads.Bead{ID: "gc-1", Metadata: map[string]string{"template_overrides": `{"model":1}`}}, wantErr: true},
		{
			name:    "valid object retains initial_message",
			session: &beads.Bead{ID: "gc-1", Metadata: map[string]string{"template_overrides": `{"model":"sonnet","initial_message":"hi"}`}},
			want:    map[string]string{"model": "sonnet", "initial_message": "hi"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var info sessionpkg.Info
			if tt.session != nil {
				info = seedSessionInfo(*tt.session)
			}
			got, err := parseSessionTemplateOverridesForLaunch(info)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseSessionTemplateOverridesForLaunch() error = %v, want an error: %v", err, tt.wantErr)
			}
			if tt.wantNone || tt.wantErr {
				if len(got) != 0 {
					t.Fatalf("parseSessionTemplateOverridesForLaunch() = %v, want no overrides", got)
				}
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("parseSessionTemplateOverridesForLaunch() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestDispatchOptionMetadataKeyPinned locks the per-dispatch option metadata
// key shape to the declared beadmeta prefix: work and session beads carry
// provider option choices as opt_<OptionsSchema key>.
func TestDispatchOptionMetadataKeyPinned(t *testing.T) {
	if got := dispatchOptionMetadataKey("model"); got != "opt_model" {
		t.Fatalf("dispatchOptionMetadataKey(model) = %q, want %q", got, "opt_model")
	}
	if got := dispatchOptionMetadataKey("effort"); got != "opt_effort" {
		t.Fatalf("dispatchOptionMetadataKey(effort) = %q, want %q", got, "opt_effort")
	}
}

// TestBuildPreparedStart_InitialMessageParseSeam pins the launch-path
// initial_message behavior across the parse fold: a malformed payload refuses
// the start, and a valid payload applies both the schema override and the
// first-start prompt-suffix message from one parse.
func TestBuildPreparedStart_InitialMessageParseSeam(t *testing.T) {
	newCandidate := func(t *testing.T, store beads.Store, rawOverrides string) startCandidate {
		t.Helper()
		session, err := store.Create(beads.Bead{
			Title:  "worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"session_name":       "worker",
				"template":           "worker",
				"state":              "creating",
				"generation":         "1",
				"instance_token":     "tok-worker",
				"template_overrides": rawOverrides,
			},
		})
		if err != nil {
			t.Fatalf("Create(session): %v", err)
		}
		return startCandidate{
			info: sessiontest.SeedBead(t, session),
			tp: TemplateParams{
				TemplateName:     "worker",
				SessionName:      "worker",
				Command:          "claude",
				Prompt:           "startup prompt",
				ResolvedProvider: optionSchemaProvider(),
			},
		}
	}

	t.Run("invalid json refuses the start", func(t *testing.T) {
		store := beads.NewMemStore()
		var refusal *startRefusal
		if prepared, _, err := buildPreparedStart(newCandidate(t, store, "{not json"), &config.City{}, store); !errors.As(err, &refusal) || refusal.workBeadID != "" {
			t.Fatalf("buildPreparedStart = %+v, %v, want the start refused", prepared, err)
		}
	})

	t.Run("valid overrides apply schema flag and initial message", func(t *testing.T) {
		store := beads.NewMemStore()
		prepared, _, err := buildPreparedStart(newCandidate(t, store, `{"model":"sonnet","initial_message":"hello from the user"}`), &config.City{}, store)
		if err != nil {
			t.Fatalf("buildPreparedStart: %v", err)
		}
		if !strings.Contains(prepared.cfg.Command, "--model claude-sonnet-4-6") {
			t.Fatalf("Command = %q, want --model claude-sonnet-4-6", prepared.cfg.Command)
		}
		want := shellquote.Quote("startup prompt\n\n---\n\nUser message:\nhello from the user")
		if prepared.cfg.PromptSuffix != want {
			t.Fatalf("PromptSuffix = %q, want %q", prepared.cfg.PromptSuffix, want)
		}
	})
}

// permissionTemplate returns the template of an agent on provider, which inherits
// from codex unless it names a base: the resolved provider and the command the
// controller composes from it.
func permissionTemplate(t *testing.T, provider config.ProviderSpec) TemplateParams {
	t.Helper()
	if provider.Base == nil {
		codex := "builtin:codex"
		provider.Base = &codex
	}
	resolved, err := config.ResolveProvider(&config.Agent{Name: "worker", Provider: "p"}, nil, map[string]config.ProviderSpec{"p": provider}, presentOnPath)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	command, err := config.ProviderTemplateCommand(resolved, "", nil, nil)
	if err != nil {
		t.Fatalf("ProviderTemplateCommand: %v", err)
	}
	return TemplateParams{TemplateName: "worker", SessionName: "worker", Command: command, ResolvedProvider: resolved}
}

// Overrides reach the launch through the composed template command. They follow
// the permission rules of the config: a restriction replaces the default
// bypass, an unrelated option does not bring it back, and a contradiction
// refuses the start. The drift key has to see the same command.
func TestTemplateOverridesKeepPermissionSettingsAtLaunch(t *testing.T) {
	const bypass = "--dangerously-bypass-approvals-and-sandbox"
	plain := config.ProviderSpec{}
	sandboxed := config.ProviderSpec{OptionDefaults: map[string]string{"sandbox": "read-only"}}
	flagged := config.ProviderSpec{Args: []string{"-s", "workspace-write"}}
	unrestricted := config.ProviderSpec{OptionDefaults: map[string]string{"permission_mode": "unrestricted"}}
	gemini := "builtin:gemini"
	noSandbox := config.ProviderSpec{Base: &gemini, OptionDefaults: map[string]string{"permission_mode": "plan"}}
	noOptions := config.ProviderSpec{OptionsSchema: []config.ProviderOption{}}
	tests := []struct {
		name      string
		provider  config.ProviderSpec
		overrides string
		dispatch  map[string]string // opt_* on the claimed work bead
		want      string            // "" when the start is refused
	}{
		{name: "sandbox override on the default", provider: plain, overrides: `{"sandbox":"read-only"}`, want: "codex --ask-for-approval never --sandbox read-only"},
		{name: "unrelated override beside a sandbox option", provider: sandboxed, overrides: `{"model":"o3"}`, want: "codex --ask-for-approval never --model o3 --sandbox read-only"},
		{name: "unrelated override beside a sandbox flag", provider: flagged, overrides: `{"model":"o3","initial_message":"hi"}`, want: "codex --ask-for-approval never --model o3 -s workspace-write"},
		{name: "initial message alone", provider: flagged, overrides: `{"initial_message":"hi"}`, want: "codex --ask-for-approval never -s workspace-write"},
		{name: "sandbox lifted and unrestricted", provider: sandboxed, overrides: `{"sandbox":"","permission_mode":"unrestricted"}`, want: "codex " + bypass},
		{name: "unrestricted over a written sandbox", provider: sandboxed, overrides: `{"permission_mode":"unrestricted"}`},
		{name: "sandbox under a written bypass", provider: unrestricted, overrides: `{"sandbox":"read-only"}`},
		{name: "sandbox beside a value no launch can apply", provider: plain, overrides: `{"sandbox":"read-only","permission_mode":"gone"}`},
		{name: "permission value no launch can apply", provider: plain, overrides: `{"permission_mode":"gone"}`},
		{name: "overrides that are not all text", provider: plain, overrides: `{"permission_mode":"suggest","verbose":true}`},
		{name: "overrides cut short", provider: plain, overrides: `{"sandbox":"read-only"`},
		{name: "work bead asks for a sandbox", provider: plain, dispatch: map[string]string{"sandbox": "read-only"}, want: "codex --ask-for-approval never --sandbox read-only"},
		{name: "work bead asks for unrestricted over a written sandbox", provider: sandboxed, dispatch: map[string]string{"permission_mode": "unrestricted"}},
		{name: "work bead asks for another mode than the written one", provider: noSandbox, dispatch: map[string]string{"permission_mode": "unrestricted"}},
		{name: "work bead repeats the written mode", provider: noSandbox, dispatch: map[string]string{"permission_mode": "plan"}, want: "gemini --approval-mode plan"},
		{name: "work bead with an unknown sandbox", provider: plain, dispatch: map[string]string{"sandbox": "readonly"}},
		{name: "work bead with an option the provider does not have", provider: noSandbox, dispatch: map[string]string{"sandbox": "read-only"}},
		{name: "work bead with another unknown option", provider: sandboxed, dispatch: map[string]string{"model": "", "gone": "x"}, want: "codex --ask-for-approval never --sandbox read-only"},
		{name: "work bead against the session's own override", provider: plain, overrides: `{"sandbox":"read-only"}`, dispatch: map[string]string{"permission_mode": "unrestricted"}},
		{name: "session override in place of the work bead's value", provider: plain, overrides: `{"sandbox":"read-only"}`, dispatch: map[string]string{"sandbox": "readonly"}, want: "codex --ask-for-approval never --sandbox read-only"},
		{name: "override of an option the provider does not have", provider: noSandbox, overrides: `{"sandbox":"read-only"}`},
		{name: "work bead on a provider without options", provider: noOptions, dispatch: map[string]string{"sandbox": "read-only"}},
		{name: "override on a provider without options", provider: noOptions, overrides: `{"sandbox":"read-only"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tp := permissionTemplate(t, tt.provider)
			candidate, cfg, store := newOptionSessionWithWork(t, tp.ResolvedProvider, tp.Command, tt.dispatch)
			candidate.info.TemplateOverrides = tt.overrides

			prepared, _, err := buildPreparedStart(candidate, cfg, store)
			if tt.want == "" {
				if err == nil {
					t.Fatalf("buildPreparedStart launches %q, want the start refused", prepared.cfg.Command)
				}
				return
			}
			if err != nil {
				t.Fatalf("buildPreparedStart: %v", err)
			}
			if prepared.cfg.Command != tt.want {
				t.Errorf("launch command = %q, want %q", prepared.cfg.Command, tt.want)
			}
			// A start that resumes says how to go on when the conversation is gone.
			candidate.info.SessionKey, candidate.info.StartedConfigHash = "key-1", "hash"
			resumed, _, err := buildPreparedStart(candidate, cfg, store)
			if err != nil {
				t.Fatalf("buildPreparedStart of a resume: %v", err)
			}
			if !strings.Contains(resumed.cfg.Command, "key-1") || resumed.cfg.FreshCommand != tt.want {
				t.Errorf("resume command = %q, without its conversation %q, want %q", resumed.cfg.Command, resumed.cfg.FreshCommand, tt.want)
			}
			if tt.dispatch != nil {
				return // one launch's options, not part of the drift key
			}
			hashed := runtime.Config{Command: tp.Command}
			applyTemplateOverridesToConfigInfo(&hashed, candidate.info, tp)
			if hashed.Command != prepared.cfg.Command {
				t.Errorf("drift key command = %q, launch command = %q", hashed.Command, prepared.cfg.Command)
			}
		})
	}
}

// The start names a restriction whose mode passes no flag, for a runtime that composes
// its own launch and cannot see it in the command.
func TestPreparedStartCarriesAWrittenRestriction(t *testing.T) {
	antigravity := "builtin:antigravity"
	plain := config.ProviderSpec{Base: &antigravity}
	standard := map[string]string{"permission_mode": "standard"}
	for _, tt := range []struct {
		name      string
		provider  config.ProviderSpec
		overrides string
		dispatch  map[string]string // opt_* on the claimed work bead
		start     string            // the agent's start_command
		inWS      bool              // start is the workspace's instead
		want      string
	}{
		{name: "config", provider: config.ProviderSpec{Base: &antigravity, OptionDefaults: standard}, want: `permission_mode = "standard" (providers.p)`},
		{name: "start_command", provider: config.ProviderSpec{Base: &antigravity, OptionDefaults: standard}, start: "agy", want: `permission_mode = "standard" (providers.p)`},
		{name: "workspace start_command", provider: config.ProviderSpec{Base: &antigravity, OptionDefaults: standard}, start: "agy", inWS: true, want: `permission_mode = "standard" (providers.p)`},
		{name: "session override", provider: plain, overrides: `{"permission_mode":"standard"}`, want: `permission_mode = "standard" (session override)`},
		{name: "work bead", provider: plain, dispatch: standard, want: `permission_mode = "standard" (session override)`},
		{name: "none", provider: plain},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tp := permissionTemplate(t, tt.provider)
			if tt.start != "" {
				agent, ws := config.Agent{Name: "worker", Provider: "p", StartCommand: tt.start}, config.Workspace{}
				if tt.inWS {
					agent.StartCommand, ws.StartCommand = "", tt.start
				}
				resolved, err := config.ResolveProvider(&agent, &ws, map[string]config.ProviderSpec{"p": tt.provider}, presentOnPath)
				if err != nil {
					t.Fatalf("ResolveProvider: %v", err)
				}
				tp.ResolvedProvider, tp.Command = resolved, resolved.Command
			}
			candidate, cfg, store := newOptionSessionWithWork(t, tp.ResolvedProvider, tp.Command, tt.dispatch)
			candidate.info.TemplateOverrides = tt.overrides
			prepared, _, err := buildPreparedStart(candidate, cfg, store)
			if err != nil {
				t.Fatalf("buildPreparedStart: %v", err)
			}
			if tt.start != "" && prepared.cfg.Command != tt.start {
				t.Errorf("Command = %q, want the start_command as written, %q", prepared.cfg.Command, tt.start)
			}
			if got := prepared.cfg.PermissionRestriction; got != tt.want {
				t.Errorf("PermissionRestriction = %q for %q, want %q", got, prepared.cfg.Command, tt.want)
			}
		})
	}
}
