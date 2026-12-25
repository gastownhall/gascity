package session

import (
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// TestParseTemplateOverrides pins the shared template_overrides parse contract
// every read site relies on (manager resume replay, API runtime projections,
// cmd/gc launch and config-drift paths): absent, blank, JSON-null, and empty
// objects normalize to nil with no error; malformed payloads surface an error
// naming the metadata key; valid objects round-trip unchanged.
func TestParseTemplateOverrides(t *testing.T) {
	tests := []struct {
		name     string
		metadata map[string]string
		want     map[string]string
		wantErr  bool
	}{
		{name: "nil metadata", metadata: nil},
		{name: "missing key", metadata: map[string]string{"state": "asleep"}},
		{name: "empty value", metadata: map[string]string{"template_overrides": ""}},
		{name: "whitespace only", metadata: map[string]string{"template_overrides": " \n\t "}},
		{name: "json null", metadata: map[string]string{"template_overrides": "null"}},
		{name: "empty object", metadata: map[string]string{"template_overrides": "{}"}},
		{name: "invalid json", metadata: map[string]string{"template_overrides": "{not json"}, wantErr: true},
		{name: "non-string value", metadata: map[string]string{"template_overrides": `{"model":1}`}, wantErr: true},
		{
			name:     "valid object",
			metadata: map[string]string{"template_overrides": `{"model":"sonnet","initial_message":"hi"}`},
			want:     map[string]string{"model": "sonnet", "initial_message": "hi"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseTemplateOverrides(tt.metadata)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseTemplateOverrides() = %v, want error", got)
				}
				if !strings.Contains(err.Error(), "template_overrides") {
					t.Fatalf("error %q does not name the metadata key", err)
				}
				if got != nil {
					t.Fatalf("ParseTemplateOverrides() = %v on error, want nil", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseTemplateOverrides(): %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("ParseTemplateOverrides() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestParseTemplateOverridesFromInfoMatchesRaw proves the Info front-door decode
// (ParseTemplateOverridesFromInfo, used by the reconciler config-drift hash path
// and the launch path) is byte-identical to the raw ParseTemplateOverrides for
// the same bead across the full absent/blank/null/empty/malformed/valid contract.
func TestParseTemplateOverridesFromInfoMatchesRaw(t *testing.T) {
	metas := []map[string]string{
		nil,
		{"state": "asleep"},
		{"template_overrides": ""},
		{"template_overrides": " \n\t "},
		{"template_overrides": "null"},
		{"template_overrides": "{}"},
		{"template_overrides": "{not json"},
		{"template_overrides": `{"model":1}`},
		{"template_overrides": `{"model":"sonnet","initial_message":"hi"}`},
	}
	for _, meta := range metas {
		info := infoFromPersistedBead(beads.Bead{Metadata: meta})
		rawOut, rawErr := ParseTemplateOverrides(meta)
		infoOut, infoErr := ParseTemplateOverridesFromInfo(info)
		if (rawErr == nil) != (infoErr == nil) {
			t.Fatalf("meta=%v: raw err=%v info err=%v", meta, rawErr, infoErr)
		}
		if !reflect.DeepEqual(rawOut, infoOut) {
			t.Fatalf("meta=%v: raw=%v info=%v", meta, rawOut, infoOut)
		}
	}
}

// A start that reads no work passes the permission options the last launch took
// from it, under the overrides of the session itself, or does not go ahead.
func TestWithWorkPermissions(t *testing.T) {
	sandboxed := config.ProviderSpec{OptionDefaults: map[string]string{"sandbox": "network-off"}}
	readOnly := EncodeWorkPermissions(map[string]string{"sandbox": "read-only"})
	for _, tt := range []struct {
		name            string
		provider        string // codex, claude, or "" when none resolves
		spec            config.ProviderSpec
		work, overrides string
		want            string // the overrides of the start
		refused         string // in the error
	}{
		{name: "no launch took any", provider: "codex", overrides: `{"model":"o3"}`, want: `{"model":"o3"}`},
		{name: "none, and no provider either", overrides: `{"model":"o3"}`, want: `{"model":"o3"}`},
		{name: "alone", provider: "codex", work: readOnly, want: `{"sandbox":"read-only"}`},
		{name: "beside an override", provider: "codex", work: readOnly, overrides: `{"model":"o3"}`, want: `{"model":"o3","sandbox":"read-only"}`},
		{name: "under an override", provider: "codex", work: readOnly, overrides: `{"sandbox":"network-off"}`, want: `{"sandbox":"network-off"}`},
		{name: "that cannot be read", provider: "codex", work: `{"sandbox"`, refused: "work_permissions"},
		{name: "beside overrides that cannot be read", provider: "codex", work: readOnly, overrides: `{"model"`, refused: "template_overrides"},
		{name: "against what the config writes now", provider: "codex", spec: sandboxed, work: readOnly, refused: `sandbox = "network-off"`},
		{name: "on a provider without the option", provider: "claude", work: readOnly, refused: "has no such option"},
		{name: "on no provider", work: readOnly, refused: "does not resolve"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var resolved *config.ResolvedProvider
			if tt.provider != "" {
				var err error
				resolved, err = config.ResolveProvider(&config.Agent{Provider: tt.provider}, nil, map[string]config.ProviderSpec{tt.provider: tt.spec},
					func(name string) (string, error) { return name, nil })
				if err != nil {
					t.Fatal(err)
				}
			}
			metadata := map[string]string{"template_overrides": tt.overrides, WorkPermissionsMetadataKey: tt.work}
			got, err := WithWorkPermissions(resolved, metadata)
			if tt.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tt.refused) {
					t.Fatalf("error = %v, want it to say %q", err, tt.refused)
				}
				return
			}
			if err != nil || got["template_overrides"] != tt.want {
				t.Errorf("template_overrides = %q, %v, want %q", got["template_overrides"], err, tt.want)
			}
			if metadata["template_overrides"] != tt.overrides {
				t.Errorf("the session's metadata was changed: %v", metadata)
			}
		})
	}
	if got := EncodeWorkPermissions(nil); got != "" {
		t.Errorf("no options encode as %q, want the key cleared", got)
	}
}

// Without a resume_command, which no built-in provider has, a session resumes with its
// launch command. So the restriction that an opaque command spells is in that line too,
// and gc adds the default to neither.
func TestResumeWithTheLaunchCommandKeepsPermissions(t *testing.T) {
	const plan, skip = " --permission-mode plan", " --dangerously-skip-permissions"
	for _, tt := range []struct {
		command string
		option  bool   // permission_mode = "plan" is written too
		want    string // the resume line, "" when the config is refused
	}{
		{command: "claude", want: "claude" + skip + " --effort max --resume k1"},
		{command: "claude", option: true, want: "claude" + plan + " --effort max --resume k1"},
		{command: "claude" + plan, want: "claude" + plan + " --effort max --resume k1"},
		{command: "claude" + plan, option: true, want: "claude" + plan + " --effort max --resume k1"},
		{command: "claude" + plan + " 2>log", want: "claude" + plan + " 2>log --effort max --resume k1"},
		{command: "claude" + plan + " 2>log", option: true},
		{command: "claude" + skip + " 2>log", want: "claude" + skip + " 2>log --effort max --resume k1"},
		{command: "claude" + skip + " 2>log", option: true},
		{command: "claude 2>log", want: "claude 2>log" + skip + " --effort max --resume k1"},
		{command: "claude 2>log", option: true},
	} {
		for _, acpArgs := range [][]string{nil, {"acp"}} { // args of its own are no acp_command
			base := "builtin:claude"
			spec := config.ProviderSpec{Base: &base, Command: tt.command, PathCheck: "claude", ACPArgs: acpArgs}
			if tt.option {
				spec.OptionDefaults = map[string]string{"permission_mode": "plan"}
			}
			resolved, err := config.ResolveProvider(&config.Agent{Provider: "p"}, nil, map[string]config.ProviderSpec{"p": spec}, func(name string) (string, error) { return name, nil })
			if (err != nil) != (tt.want == "") {
				t.Errorf("command %q, with the option %v: ResolveProvider error = %v, want one: %v", tt.command, tt.option, err, tt.want == "")
			}
			if err != nil {
				continue
			}
			for _, transport := range []string{"", config.SessionTransportACP} {
				launch, err := config.ProviderTemplateCommand(resolved, transport, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				got := BuildResumeCommand(Info{Command: launch, SessionKey: "k1", ResumeCommand: resolved.ResumeCommand, ResumeFlag: resolved.ResumeFlag, ResumeStyle: resolved.ResumeStyle})
				if got = strings.Replace(got, " acp", "", 1); got != tt.want {
					t.Errorf("command %q, with the option %v, over %q resumes with %q, want %q", tt.command, tt.option, transport, got, tt.want)
				}
			}
		}
	}
}
