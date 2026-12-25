package session

import (
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// SESSION-START-029: changes to recognized permission settings must also fence
// commands saved before the provider began enforcing those settings.
func TestPermissionFollowupStoredCommands(t *testing.T) {
	for _, tc := range []struct {
		name, family, stored string
		spec                 config.ProviderSpec
		want                 []string
	}{
		{name: "legacy_network_off", family: "codex", stored: "codex --sandbox network-off", spec: config.ProviderSpec{OptionDefaults: map[string]string{"sandbox": "network-off"}}, want: []string{"--sandbox workspace-write", "sandbox_workspace_write.network_access=false"}},
		{name: "workspace_write_may_have_network", family: "codex", stored: "codex --sandbox workspace-write", spec: config.ProviderSpec{OptionDefaults: map[string]string{"sandbox": "network-off"}}, want: []string{"--sandbox workspace-write", "sandbox_workspace_write.network_access=false"}},
		{name: "approve_for_me", family: "codex", stored: "codex --dangerously-bypass-approvals-and-sandbox", spec: config.ProviderSpec{ArgsAppend: []string{"--approve-for-me"}}, want: []string{"--approve-for-me"}},
		{name: "restricted", family: "claude", stored: "claude --dangerously-skip-permissions", spec: config.ProviderSpec{ArgsAppend: []string{"--restricted"}}, want: []string{"--restricted"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := "builtin:" + tc.family
			tc.spec.Base = &base
			rp, err := config.ResolveProvider(&config.Agent{Provider: "p"}, nil, map[string]config.ProviderSpec{"p": tc.spec}, func(name string) (string, error) { return name, nil })
			if err != nil {
				t.Fatal(err)
			}
			command, err := PermittedCommand("", rp, "", tc.stored, nil)
			if err != nil {
				t.Fatal(err)
			}
			storedResume := tc.stored + " --resume {{.SessionKey}}"
			if tc.family == "codex" {
				storedResume = strings.Replace(tc.stored, "codex ", "codex resume {{.SessionKey}} ", 1)
			}
			resume := PermittedResumeCommand(rp, command, Info{Command: tc.stored, ResumeCommand: storedResume, SessionKey: "k1"})
			for source, line := range map[string]string{"stored_launch": command, "stored_resume": resume} {
				for _, want := range tc.want {
					if !strings.Contains(line, want) {
						t.Errorf("%s = %q, missing %q", source, line, want)
					}
				}
				if strings.Contains(line, "--sandbox network-off") || strings.Contains(line, "--dangerously-") {
					t.Errorf("%s retained obsolete or unrestricted command: %q", source, line)
				}
			}
		})
	}
}

// SESSION-START-030: a restart replays the work's network restriction under the
// session's own picks; it must not revert to a stored unrestricted command.
func TestPermissionFollowupWorkPermissionReplay(t *testing.T) {
	base := "builtin:codex"
	rp, err := config.ResolveProvider(&config.Agent{Provider: "p"}, nil, map[string]config.ProviderSpec{"p": {Base: &base, ResumeCommand: "codex resume {{.SessionKey}}"}}, func(name string) (string, error) { return name, nil })
	if err != nil {
		t.Fatal(err)
	}
	metadata := map[string]string{WorkPermissionsMetadataKey: EncodeWorkPermissions(map[string]string{"sandbox": "network-off"}), "template_overrides": `{"model":"o3"}`}
	merged, err := WithWorkPermissions(rp, metadata)
	if err != nil {
		t.Fatal(err)
	}
	command, err := PermittedCommand("", rp, "", "codex --dangerously-bypass-approvals-and-sandbox", merged)
	if err != nil {
		t.Fatal(err)
	}
	overrides, err := ParseTemplateOverrides(merged)
	if err != nil {
		t.Fatal(err)
	}
	resume, err := config.BuildProviderResumeCommand(rp, overrides)
	if err != nil {
		t.Fatal(err)
	}
	for source, line := range map[string]string{"launch": command, "resume": resume} {
		for _, want := range []string{"--sandbox workspace-write", "sandbox_workspace_write.network_access=false", "--model o3"} {
			if strings.Count(line, want) != 1 {
				t.Errorf("%s = %q, want %q once", source, line, want)
			}
		}
		if strings.Contains(line, "--sandbox network-off") || strings.Contains(line, "--dangerously-") {
			t.Errorf("%s lost the work's restriction: %q", source, line)
		}
	}
	if metadata["template_overrides"] != `{"model":"o3"}` {
		t.Errorf("replay mutated the original metadata: %v", metadata)
	}
}
