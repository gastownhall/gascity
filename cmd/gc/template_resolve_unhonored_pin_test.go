package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

// TestResolveTemplateWarnsOnUnhonoredPin covers a CLOSED option: an
// unrecognized ask_user cannot be rendered, so launch must warn rather than
// drop the flag and leave the agent on the CLI default (ga-fyh). A permission
// option is refused instead: a default may be more open than what the config
// wrote.
func TestResolveTemplateWarnsOnUnhonoredPin(t *testing.T) {
	resolve := func(provider, key, value string) (TemplateParams, string, error) {
		var stderr bytes.Buffer
		params := &agentBuildParams{
			fs:              fsys.OSFS{},
			cityName:        "boomfartville",
			cityPath:        t.TempDir(),
			workspace:       &config.Workspace{Name: "boomfartville"},
			providers:       config.BuiltinProviders(),
			lookPath:        func(name string) (string, error) { return "/usr/bin/" + name, nil },
			beaconTime:      testBeaconTime,
			sessionTemplate: "",
			beadNames:       make(map[string]string),
			stderr:          &stderr,
		}
		agent := &config.Agent{Name: "gorkcats", Provider: provider, OptionDefaults: map[string]string{key: value}}
		tp, err := resolveTemplate(params, agent, "gascity/gasburger.gorkcats", nil)
		return tp, stderr.String(), err
	}

	tp, got, err := resolve("copilot", "ask_user", "not-a-choice")
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if strings.Contains(tp.Command, "not-a-choice") {
		t.Fatalf("command honored unknown ask_user: %q", tp.Command)
	}
	for _, want := range []string{
		"WARNING:",
		`agent "gascity/gasburger.gorkcats"`,
		`ask_user="not-a-choice"`,
		"flag omitted",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr %q missing %q", got, want)
		}
	}

	if tp, _, err := resolve("grok", "permission_mode", "not-a-permission-mode"); err == nil || !strings.Contains(err.Error(), `permission_mode = "not-a-permission-mode"`) {
		t.Errorf("an unknown permission_mode launches %q, %v, want it refused", tp.Command, err)
	}
}

// TestResolveTemplateHonorsUnheardOfModelPin is the systemic fix: the catalog
// will always trail the providers' model releases, so an id it has never seen
// must still reach the CLI. Dropping it is what left refinery and gorkcats
// running unpinned (ga-fyh).
func TestResolveTemplateHonorsUnheardOfModelPin(t *testing.T) {
	cityPath := t.TempDir()
	var stderr bytes.Buffer
	params := &agentBuildParams{
		fs:              fsys.OSFS{},
		cityName:        "boomfartville",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "boomfartville"},
		providers:       config.BuiltinProviders(),
		lookPath:        func(string) (string, error) { return "/usr/bin/grok", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          &stderr,
	}
	agent := &config.Agent{
		Name:     "gorkcats",
		Provider: "grok",
		OptionDefaults: map[string]string{
			"model":           "grok-4.9-unreleased",
			"permission_mode": "unrestricted",
		},
	}

	tp, err := resolveTemplate(params, agent, "gascity/gasburger.gorkcats", nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !strings.Contains(tp.Command, "--model grok-4.9-unreleased") {
		t.Fatalf("command dropped unheard-of model pin: %q", tp.Command)
	}
	if strings.Contains(stderr.String(), "WARNING:") {
		t.Fatalf("honored pin warned: %q", stderr.String())
	}
}

func TestResolveTemplateHonorsGrok46Pin(t *testing.T) {
	cityPath := t.TempDir()
	var stderr bytes.Buffer
	params := &agentBuildParams{
		fs:              fsys.OSFS{},
		cityName:        "boomfartville",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "boomfartville"},
		providers:       config.BuiltinProviders(),
		lookPath:        func(string) (string, error) { return "/usr/bin/grok", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          &stderr,
	}
	agent := &config.Agent{
		Name:     "gorkcats",
		Provider: "grok",
		OptionDefaults: map[string]string{
			"model":           "grok-4.6",
			"effort":          "high",
			"permission_mode": "unrestricted",
		},
	}

	tp, err := resolveTemplate(params, agent, "gascity/gasburger.gorkcats", nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !strings.Contains(tp.Command, "--model grok-4.6") {
		t.Fatalf("command missing grok-4.6 model flag: %q", tp.Command)
	}
	if !strings.Contains(tp.Command, "--effort high") {
		t.Fatalf("command missing effort flag: %q", tp.Command)
	}
	if strings.Contains(stderr.String(), "WARNING:") {
		t.Fatalf("valid grok-4.6 pin warned: %q", stderr.String())
	}
}
