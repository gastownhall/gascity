package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

const (
	codexBypassFlag = "--dangerously-bypass-approvals-and-sandbox"
	claudeSkipFlag  = "--dangerously-skip-permissions"
)

// newPermissionSettingsState returns a city whose agent myrig/worker runs codex
// in a read-only sandbox, beside a codex provider that writes no permission
// setting. PathCheck keeps the providers resolvable without codex on this host.
func newPermissionSettingsState(t *testing.T) *fakeState {
	t.Helper()
	fs := newSessionFakeState(t)
	fs.cfg.Agents[0].Provider = "readonly"
	fs.cfg.Providers = map[string]config.ProviderSpec{
		"codex": {PathCheck: "true"},
		"readonly": {
			Command: "codex", PathCheck: "true",
			OptionDefaults: map[string]string{"sandbox": "read-only"},
		},
	}
	return fs
}

func TestSessionCreateRefusesContradictoryPermissionOptions(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string // in the refusal, "" when the create is accepted
	}{
		{
			name: "agent with a sandbox and the unrestricted mode",
			body: `{"kind":"agent","name":"myrig/worker","options":{"permission_mode":"unrestricted"}}`,
			want: `permission_mode = \"unrestricted\" (session override`,
		},
		{
			name: "provider with a sandbox and another sandbox through a mode",
			body: `{"kind":"provider","name":"readonly","options":{"permission_mode":"auto-edit"}}`,
			want: `sandbox = \"read-only\" (providers.readonly`,
		},
		{
			name: "two options that contradict each other",
			body: `{"kind":"provider","name":"codex","options":{"permission_mode":"unrestricted","sandbox":"read-only"}}`,
			want: `sandbox = \"read-only\" (session override`,
		},
		{
			name: "an unrelated option",
			body: `{"kind":"agent","name":"myrig/worker","options":{"model":"o3"}}`,
		},
		{
			name: "a sandbox over the default mode",
			body: `{"kind":"provider","name":"codex","options":{"sandbox":"read-only"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := newPermissionSettingsState(t)
			srv := New(fs)
			// Both create routes hold session options to the same rule.
			for route, h := range map[string]http.Handler{cityURL(fs, "/sessions"): newTestCityHandlerWith(t, fs, srv), "/v0/sessions": srv} {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, newPostRequest(route, strings.NewReader(tt.body)))
				if tt.want == "" {
					if w.Code >= http.StatusBadRequest {
						t.Errorf("%s status = %d, want accepted; body: %s", route, w.Code, w.Body.String())
					} else if route != "/v0/sessions" { // the create goes on after the answer
						waitForSessionCreateResult(t, fs.eventProv, decodeAsyncAccepted(t, w.Body).RequestID)
					}
					continue
				}
				if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tt.want) {
					t.Errorf("%s status = %d, body %s, want %d naming %s", route, w.Code, w.Body.String(), http.StatusBadRequest, tt.want)
				}
			}
		})
	}
}

func TestSessionPermissionModeRefusesModeAgainstWrittenSandbox(t *testing.T) {
	fs := newPermissionSettingsState(t)
	h := newTestCityHandler(t, fs)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, newPostRequest(cityURL(fs, "/sessions"), strings.NewReader(`{"kind":"agent","name":"myrig/worker"}`)))
	if w.Code != http.StatusAccepted {
		t.Fatalf("create status = %d; body: %s", w.Code, w.Body.String())
	}
	success, failure := waitForSessionCreateResult(t, fs.eventProv, decodeAsyncAccepted(t, w.Body).RequestID)
	if success == nil {
		t.Fatalf("session create failed: %s: %s", failure.ErrorCode, failure.ErrorMessage)
	}
	id := success.Session.ID
	suspendSessionForPermissionModeTest(t, fs, id)

	for mode, want := range map[string]int{
		"unrestricted": http.StatusBadRequest,
		"suggest":      http.StatusOK, // carries the same sandbox
	} {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, newPostRequest(cityURL(fs, "/session/"+id+"/permission-mode"), strings.NewReader(`{"permission_mode":"`+mode+`"}`)))
		if w.Code != want {
			t.Errorf("permission_mode %s: status = %d, want %d; body: %s", mode, w.Code, want, w.Body.String())
		}
	}
	b, err := fs.cityBeadStore.Get(id)
	if err != nil {
		t.Fatalf("get bead: %v", err)
	}
	if got := b.Metadata["template_overrides"]; got != `{"permission_mode":"suggest"}` {
		t.Errorf("template_overrides = %s, want the refused mode left out", got)
	}
}

// Clients read the options to show and to pre-select. A default that a written
// setting replaced is neither.
func TestEffectiveOptionsLeaveOutReplacedDefault(t *testing.T) {
	fs := newPermissionSettingsState(t)
	w := httptest.NewRecorder()
	newTestCityHandler(t, fs).ServeHTTP(w, httptest.NewRequest(http.MethodGet, cityURL(fs, "/providers/public"), nil))
	var list ProviderPublicListBody
	if err := json.NewDecoder(w.Body).Decode(&list); err != nil {
		t.Fatalf("decode providers: %v", err)
	}
	want := map[string]string{"codex": "unrestricted", "readonly": "", "claude": "unrestricted"}
	seen := 0
	for _, p := range list.Items {
		mode, ok := want[p.Name]
		if !ok {
			continue
		}
		seen++
		if got := p.EffectiveDefaults["permission_mode"]; got != mode {
			t.Errorf("provider %s: effective_defaults.permission_mode = %q, want %q", p.Name, got, mode)
		}
	}
	if seen != len(want) {
		t.Errorf("saw %d of %d providers", seen, len(want))
	}

	info := session.Info{ID: "gc-1", Template: "codex", Provider: "codex", State: session.StateAsleep}
	resp := sessionResponseWithReason(info, session.PersistedResponse{Status: "open", Metadata: map[string]string{
		"session_origin": "manual", "template_overrides": `{"sandbox":"read-only","initial_message":"hi"}`,
	}}, fs.cfg, fs.sp, false)
	if len(resp.Options) != 1 || resp.Options["sandbox"] != "read-only" {
		t.Errorf("session options = %v, want only the sandbox override", resp.Options)
	}
}

func TestResumeHoldsStoredCommandToPermissionSettings(t *testing.T) {
	fs := newSessionFakeState(t)
	claude := "builtin:claude"
	fs.cfg.Providers = map[string]config.ProviderSpec{
		"claude":   {PathCheck: "true"},
		"shell":    {Base: &claude, Command: "CLAUDE_CONFIG_DIR=$HOME/work claude", PathCheck: "true"},
		"plan":     {Command: "claude", PathCheck: "true", ArgsAppend: []string{"--permission-mode=plan"}},
		"readonly": {Command: "codex", PathCheck: "true", OptionDefaults: map[string]string{"sandbox": "read-only"}},
	}
	srv := New(fs)
	stale := "claude --permission-mode=plan " + claudeSkipFlag + " --effort max --settings /tmp/settings.json"
	for _, tt := range []struct {
		provider, stored, overrides string
		work                        string // the permission options of its last launch's work
		want                        string // "" when the start is refused
		storedResume, wantResume    string
	}{
		// Stored before the provider wrote a mode, or where both bypass.
		{provider: "plan", stored: stale, want: "claude --permission-mode=plan --effort max"},
		{provider: "claude", stored: stale, want: stale},
		// The stored template has the shell text of the provider's command.
		{
			provider: "shell", stored: "CLAUDE_CONFIG_DIR=$HOME/work claude " + claudeSkipFlag + " --effort max",
			want: "CLAUDE_CONFIG_DIR=$HOME/work claude " + claudeSkipFlag + " --effort max",
		},
		{
			provider: "readonly", stored: "codex", want: "codex --ask-for-approval never --sandbox read-only",
			storedResume: "codex resume " + codexBypassFlag + " {{.SessionKey}}",
			wantResume:   "codex resume {{.SessionKey}} --ask-for-approval never --sandbox read-only",
		},
		// Options no launch can apply do not take the sandbox with them.
		{provider: "readonly", stored: "codex", overrides: `{"gone":"x"}`, want: "codex --ask-for-approval never --sandbox read-only"},
		// An override accepted before the config wrote a sandbox does not win.
		{provider: "readonly", stored: "codex", overrides: `{"permission_mode":"unrestricted"}`},
		// Nor does an option of the work. One the config leaves open holds.
		{provider: "readonly", stored: "codex", work: `{"permission_mode":"unrestricted"}`},
		{provider: "claude", stored: stale, work: `{"permission_mode":"plan"}`, want: "claude --permission-mode plan --effort max"},
	} {
		info := session.Info{ID: "gc-1", Template: tt.provider, Provider: tt.provider, WorkDir: t.TempDir(), Command: tt.stored, ResumeCommand: tt.storedResume}
		got, err := srv.resolveWorkerSessionRuntimeWithMetadata(info, "", map[string]string{"template_overrides": tt.overrides, session.WorkPermissionsMetadataKey: tt.work})
		if err != nil {
			t.Fatalf("%s with overrides %q: %v", tt.provider, tt.overrides, err)
		}
		if tt.want == "" {
			if !errors.Is(got.StartRefusal, config.ErrContradictoryPermissions) {
				t.Errorf("%s with overrides %q and work %q: StartRefusal = %v, want ErrContradictoryPermissions", tt.provider, tt.overrides, tt.work, got.StartRefusal)
			}
		} else if got.StartRefusal != nil || got.Command != tt.want || got.Resume.ResumeCommand != tt.wantResume {
			t.Errorf("%s with overrides %q resumes %q (resume command %q), %v, want %q (%q)", tt.provider, tt.overrides, got.Command, got.Resume.ResumeCommand, got.StartRefusal, tt.want, tt.wantResume)
		}
	}
}

// Whoever restricts a provider can stop the sessions that contradict it now.
func TestKillStopsSessionThatContradictsPermissionSettings(t *testing.T) {
	fs := newPermissionSettingsState(t)
	mgr := session.NewManagerWithOptions(beadstest.Sessions(fs.cityBeadStore), fs.sp, session.WithCityPath(fs.cityPath))
	info, err := mgr.CreateSession(context.Background(), session.CreateOptions{
		Template: "readonly", Title: "Probe", Command: "codex", WorkDir: t.TempDir(), Provider: "readonly",
		ExtraMeta: map[string]string{"template_overrides": `{"permission_mode":"unrestricted"}`},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	w := httptest.NewRecorder()
	newTestCityHandler(t, fs).ServeHTTP(w, newPostRequest(cityURL(fs, "/session/"+info.ID+"/kill"), nil))
	if w.Code >= http.StatusBadRequest || fs.sp.IsRunning(info.SessionName) {
		t.Errorf("kill status = %d, still running: %v; body: %s", w.Code, fs.sp.IsRunning(info.SessionName), w.Body.String())
	}
}

// A session is started with its agent's settings or not at all. The provider
// alone knows nothing of what the agent restricts.
func TestResumeWithoutTheAgentsSettingsIsRefused(t *testing.T) {
	const readOnly = "codex --ask-for-approval never --sandbox read-only"
	for _, tt := range []struct {
		name     string
		change   func(cfg *config.City)
		provider string // stored for the session, "" for codex
		stored   string
		refused  string // in the refusal, "" when the session may start
	}{
		{name: "the agent resolves", change: func(*config.City) {}, stored: readOnly},
		{name: "its work_dir does not resolve", change: func(cfg *config.City) { cfg.Agents[0].WorkDir = "{{.Nope}}/x" }, stored: readOnly, refused: "Nope"},
		{name: "its provider is not on this host", change: func(cfg *config.City) { cfg.Agents[0].Provider = "absent" }, stored: readOnly, refused: "no-such-binary-xyz"},
		{name: "its provider is not in the catalog", change: func(cfg *config.City) { cfg.Agents[0].Provider = "gone" }, stored: readOnly, refused: `"gone"`},
		{name: "nor is the provider stored for its session", change: func(cfg *config.City) { cfg.Agents[0].Provider = "gone" }, provider: "absent", stored: "codex " + codexBypassFlag, refused: `"gone"`},
		{name: "the agent is gone, and its session was restricted", change: func(cfg *config.City) { cfg.Agents = nil }, stored: readOnly, refused: "--sandbox read-only"},
		{name: "the agent is gone, and its session was not restricted", change: func(cfg *config.City) { cfg.Agents = nil }, stored: "codex " + codexBypassFlag},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fs := newSessionFakeState(t)
			fs.cfg.Providers = map[string]config.ProviderSpec{"codex": {PathCheck: "true"}, "absent": {Command: "codex", PathCheck: "no-such-binary-xyz"}}
			fs.cfg.Agents[0].Provider = "codex"
			fs.cfg.Agents[0].OptionDefaults = map[string]string{"sandbox": "read-only"}
			template := fs.cfg.Agents[0].QualifiedName()
			tt.change(fs.cfg)
			info := session.Info{ID: "gc-1", Template: template, Provider: cmp.Or(tt.provider, "codex"), WorkDir: t.TempDir(), Command: tt.stored}
			got, err := New(fs).resolveWorkerSessionRuntimeWithMetadata(info, "", map[string]string{"agent_name": template})
			if err != nil || got == nil {
				t.Fatalf("resolveWorkerSessionRuntimeWithMetadata = %+v, %v, want a runtime a live session can be reached through", got, err)
			}
			if tt.refused == "" && got.StartRefusal != nil || tt.refused != "" && (got.StartRefusal == nil || !strings.Contains(got.StartRefusal.Error(), tt.refused)) {
				t.Errorf("StartRefusal = %v for %q, want it to say %q", got.StartRefusal, got.Command, tt.refused)
			}
		})
	}
}

// A create and a resume name a restriction whose mode passes no flag, for a runtime
// that composes its own launch.
func TestSessionHintsCarryAWrittenRestriction(t *testing.T) {
	antigravity := "builtin:antigravity"
	fs := newSessionFakeState(t)
	fs.cfg.Providers = map[string]config.ProviderSpec{
		"plain":    {Base: &antigravity, PathCheck: "true"},
		"standard": {Base: &antigravity, PathCheck: "true", OptionDefaults: map[string]string{"permission_mode": "standard"}},
	}
	srv := New(fs)
	for _, tt := range []struct{ provider, overrides, want string }{
		{provider: "standard", want: `permission_mode = "standard" (providers.standard)`},
		{provider: "plain", overrides: `{"permission_mode":"standard"}`, want: `permission_mode = "standard" (session override)`},
		{provider: "plain"},
	} {
		metadata := map[string]string{"session_origin": "manual", "template_overrides": tt.overrides}
		resolved, err := srv.resolveBareProvider(tt.provider)
		if err != nil {
			t.Fatalf("resolveBareProvider(%s): %v", tt.provider, err)
		}
		created, err := resolvedSessionConfigForProvider(fs.cityPath, nil, runtime.ProgramStatusOff, "", "", tt.provider, "Probe", "", metadata, resolved, "", t.TempDir(), nil)
		if err != nil {
			t.Fatalf("resolvedSessionConfigForProvider: %v", err)
		}
		if got := created.Runtime.Hints.PermissionRestriction; got != tt.want {
			t.Errorf("create on %s with overrides %q: PermissionRestriction = %q, want %q", tt.provider, tt.overrides, got, tt.want)
		}
		info := session.Info{ID: "gc-1", Template: tt.provider, Provider: tt.provider, WorkDir: t.TempDir(), Command: "agy"}
		resumed, err := srv.resolveWorkerSessionRuntimeWithMetadata(info, "", metadata)
		if err != nil {
			t.Fatalf("resolveWorkerSessionRuntimeWithMetadata: %v", err)
		}
		if got := resumed.Hints.PermissionRestriction; got != tt.want {
			t.Errorf("resume on %s with overrides %q: PermissionRestriction = %q, want %q", tt.provider, tt.overrides, got, tt.want)
		}
	}
}
