package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

func TestRenderProviderExplainText_ShowsChainAndProvenance(t *testing.T) {
	b := "builtin:codex"
	city := map[string]config.ProviderSpec{
		"codex-max": {
			Base:          &b,
			Command:       "aimux",
			Args:          []string{"run", "codex"},
			ReadyDelayMs:  5000,
			ResumeCommand: "aimux run codex -- resume {{.SessionKey}}",
		},
	}
	resolved, err := config.ResolveProviderChain("codex-max", city["codex-max"], city)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	var out bytes.Buffer
	renderProviderExplainText(&out, resolved, "codex-max")
	got := out.String()

	if !strings.Contains(got, "Provider: codex-max") {
		t.Errorf("missing header: %s", got)
	}
	if !strings.Contains(got, "chain:") {
		t.Errorf("missing chain: %s", got)
	}
	if !strings.Contains(got, "builtin:codex") {
		t.Errorf("missing builtin:codex hop: %s", got)
	}
	if !strings.Contains(got, "# providers.codex-max") {
		t.Errorf("missing provenance annotation for leaf: %s", got)
	}
}

func TestRenderProviderExplainJSON_PayloadShape(t *testing.T) {
	b := "builtin:codex"
	city := map[string]config.ProviderSpec{
		"codex-max": {
			Base:         &b,
			Command:      "aimux",
			ReadyDelayMs: 5000,
			OptionDefaults: map[string]string{
				"effort": "xhigh",
			},
			ResumeCommand: "aimux run codex -- resume {{.SessionKey}}",
		},
	}
	resolved, err := config.ResolveProviderChain("codex-max", city["codex-max"], city)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if rc := renderProviderExplainJSON(resolved, "codex-max", &stdout, &stderr); rc != 0 {
		t.Fatalf("rc = %d, stderr=%s", rc, stderr.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("json parse: %v — raw: %s", err, stdout.String())
	}

	if name, _ := payload["name"].(string); name != "codex-max" {
		t.Errorf("name = %v, want codex-max", payload["name"])
	}
	if payload["chain"] == nil {
		t.Errorf("chain missing: %v", payload)
	}
	prov, ok := payload["provenance"].(map[string]any)
	if !ok {
		t.Fatalf("provenance not a map: %T", payload["provenance"])
	}
	fieldLayer, ok := prov["field_layer"].(map[string]any)
	if !ok {
		t.Fatalf("field_layer not a map: %T", prov["field_layer"])
	}
	if got := fieldLayer["command"]; got != "providers.codex-max" {
		t.Errorf("field_layer.command = %v, want providers.codex-max", got)
	}
}

// A built-in default that a written setting replaced is shown as not applied,
// with the setting: the config must not read as if both held.
func TestRenderProviderExplainShowsDefaultNotApplied(t *testing.T) {
	codex, claude := "builtin:codex", "builtin:claude"
	providers := map[string]config.ProviderSpec{
		"codex-readonly": {Base: &codex, OptionDefaults: map[string]string{"sandbox": "read-only"}},
		"claude-plan":    {Base: &claude, ArgsAppend: []string{"--permission-mode=plan"}},
		"codex-flag":     {Base: &codex, ArgsAppend: []string{"-s", "read-only"}},
	}
	for name, want := range map[string]struct {
		text       []string
		layer      string
		replacedBy string
		flags      any
	}{
		"codex-readonly": {
			text: []string{
				"= unrestricted (not applied)      # builtin:codex, replaced by sandbox = \"read-only\" in providers.codex-readonly, with --ask-for-approval never\n",
				"option_defaults.sandbox      = read-only                       # providers.codex-readonly\n",
			},
			layer: "providers.codex-readonly", replacedBy: `sandbox = "read-only"`,
		},
		"claude-plan": {
			text: []string{
				"= unrestricted (not applied)      # builtin:claude, replaced by --permission-mode=plan in providers.claude-plan\n",
				"option_flags.permission_mode = --permission-mode=plan          # providers.claude-plan\n",
			},
			layer: "providers.claude-plan", replacedBy: "--permission-mode=plan",
			flags: map[string]any{"permission_mode": []any{"--permission-mode=plan"}},
		},
		"codex-flag": {
			text:  []string{"option_flags.sandbox         = -s read-only                    # providers.codex-flag\n"},
			layer: "providers.codex-flag", replacedBy: "-s read-only",
			flags: map[string]any{"sandbox": []any{"-s read-only"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			resolved, err := config.ResolveProviderChain(name, providers[name], providers)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			var text, stdout, stderr bytes.Buffer
			renderProviderExplainText(&text, resolved, name)
			for _, line := range want.text {
				if !strings.Contains(text.String(), line) {
					t.Errorf("explain lacks %q:\n%s", line, text.String())
				}
			}
			if strings.Count(text.String(), "option_defaults.permission_mode") != 1 {
				t.Errorf("explain shows permission_mode more than once:\n%s", text.String())
			}

			if rc := renderProviderExplainJSON(resolved, name, &stdout, &stderr); rc != 0 {
				t.Fatalf("rc = %d, stderr=%s", rc, stderr.String())
			}
			var payload struct {
				Resolved struct {
					OptionDefaults map[string]string `json:"option_defaults"`
					OptionFlags    any               `json:"option_flags"`
					NotApplied     []map[string]any  `json:"defaults_not_applied"`
				} `json:"resolved"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
				t.Fatalf("json parse: %v — raw: %s", err, stdout.String())
			}
			r := payload.Resolved
			if mode, ok := r.OptionDefaults["permission_mode"]; ok {
				t.Errorf("option_defaults.permission_mode = %q, want it left out", mode)
			}
			if len(r.NotApplied) != 1 || r.NotApplied[0]["option"] != "permission_mode" || r.NotApplied[0]["value"] != "unrestricted" ||
				r.NotApplied[0]["replaced_by"] != want.replacedBy || r.NotApplied[0]["replaced_layer"] != want.layer {
				t.Errorf("defaults_not_applied = %v, want permission_mode replaced by %s in %s", r.NotApplied, want.replacedBy, want.layer)
			}
			if !reflect.DeepEqual(r.OptionFlags, want.flags) {
				t.Errorf("option_flags = %v, want %v", r.OptionFlags, want.flags)
			}
		})
	}
}
