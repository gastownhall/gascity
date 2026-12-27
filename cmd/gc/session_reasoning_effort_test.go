package main

import (
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

// codexEffortResolvedProvider builds a ResolvedProvider backed by the real
// builtin codex schema so opt_effort uses production flag args.
func codexEffortResolvedProvider() *config.ResolvedProvider {
	codex := config.BuiltinProviders()["codex"]
	return &config.ResolvedProvider{
		Name:              "codex",
		BuiltinAncestor:   "codex",
		Command:           codex.Command,
		OptionsSchema:     codex.OptionsSchema,
		EffectiveDefaults: config.ComputeEffectiveDefaults(codex.OptionsSchema, codex.OptionDefaults, nil),
	}
}

func claudeEffortResolvedProvider() *config.ResolvedProvider {
	claude := config.BuiltinProviders()["claude"]
	return &config.ResolvedProvider{
		Name:              "claude",
		BuiltinAncestor:   "claude",
		Command:           claude.Command,
		OptionsSchema:     claude.OptionsSchema,
		EffectiveDefaults: config.ComputeEffectiveDefaults(claude.OptionsSchema, claude.OptionDefaults, nil),
	}
}

func antigravityEffortResolvedProvider() *config.ResolvedProvider {
	agy := config.BuiltinProviders()["antigravity"]
	return &config.ResolvedProvider{
		Name:              "antigravity",
		BuiltinAncestor:   "antigravity",
		Command:           agy.Command,
		OptionsSchema:     agy.OptionsSchema,
		EffectiveDefaults: config.ComputeEffectiveDefaults(agy.OptionsSchema, agy.OptionDefaults, nil),
		Provenance: config.ProviderProvenance{MapKeyLayer: map[string]map[string]string{
			"option_defaults": {"permission_mode": "builtin:antigravity"},
		}},
	}
}

// newOptionSessionWithWork creates a session bead plus an in-progress work bead
// assigned to that session carrying opt_<key> option metadata.
func newOptionSessionWithWork(t *testing.T, rp *config.ResolvedProvider, baseCommand string, options map[string]string) (startCandidate, *config.City, beads.Store) {
	t.Helper()
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name": "worker",
			"template":     "worker",
			"state":        "asleep",
		},
	})
	if err != nil {
		t.Fatalf("Create(session): %v", err)
	}
	workMeta := map[string]string{}
	for key, value := range options {
		workMeta[dispatchOptionMetadataKey(key)] = value
	}
	work, err := store.Create(beads.Bead{
		Title:    "do the work",
		Assignee: session.ID,
		Metadata: workMeta,
	})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	if err := store.Update(work.ID, beads.UpdateOpts{Status: ptrString("in_progress")}); err != nil {
		t.Fatalf("Update(work status): %v", err)
	}
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	tp := TemplateParams{
		Command:          baseCommand,
		SessionName:      "worker",
		TemplateName:     "worker",
		ResolvedProvider: rp,
	}
	return startCandidate{info: sessiontest.SeedBead(t, session), tp: tp, order: 0}, cfg, store
}

func TestBuildPreparedStart_CodexDispatchEffortOptionPresent(t *testing.T) {
	candidate, cfg, store := newOptionSessionWithWork(t, codexEffortResolvedProvider(), "codex", map[string]string{"effort": "high"})

	prepared, _, err := buildPreparedStart(candidate, cfg, store)
	if err != nil {
		t.Fatalf("buildPreparedStart: %v", err)
	}
	if !strings.Contains(prepared.cfg.Command, "-c model_reasoning_effort=high") {
		t.Fatalf("command %q should contain -c model_reasoning_effort=high", prepared.cfg.Command)
	}
	if strings.Contains(prepared.cfg.Command, "model_reasoning_effort=xhigh") {
		t.Fatalf("command %q dispatch effort=high should override the xhigh default", prepared.cfg.Command)
	}
}

func TestBuildPreparedStart_ProviderEffortOptionUsesProviderSchema(t *testing.T) {
	candidate, cfg, store := newOptionSessionWithWork(t, claudeEffortResolvedProvider(), "claude", map[string]string{"effort": "high"})

	prepared, _, err := buildPreparedStart(candidate, cfg, store)
	if err != nil {
		t.Fatalf("buildPreparedStart: %v", err)
	}
	if !strings.Contains(prepared.cfg.Command, "--effort high") {
		t.Fatalf("command %q should contain claude --effort high", prepared.cfg.Command)
	}
	if strings.Contains(prepared.cfg.Command, "model_reasoning_effort") {
		t.Fatalf("command %q should not contain codex reasoning flags for claude", prepared.cfg.Command)
	}
}

func TestBuildPreparedStart_AntigravityDispatchEffortOptionPresent(t *testing.T) {
	candidate, cfg, store := newOptionSessionWithWork(t, antigravityEffortResolvedProvider(), "agy", map[string]string{"effort": "high"})

	prepared, _, err := buildPreparedStart(candidate, cfg, store)
	if err != nil {
		t.Fatalf("buildPreparedStart: %v", err)
	}
	if !strings.Contains(prepared.cfg.Command, "--effort high") {
		t.Fatalf("command %q should contain agy --effort high", prepared.cfg.Command)
	}
	if strings.Contains(prepared.cfg.Command, "model_reasoning_effort") {
		t.Fatalf("command %q should not contain codex reasoning flags for antigravity", prepared.cfg.Command)
	}
}

func TestBuildPreparedStart_AntigravityPermissionModePlan(t *testing.T) {
	candidate, cfg, store := newOptionSessionWithWork(t, antigravityEffortResolvedProvider(), "agy", map[string]string{"permission_mode": "plan"})

	prepared, _, err := buildPreparedStart(candidate, cfg, store)
	if err != nil {
		t.Fatalf("buildPreparedStart: %v", err)
	}
	if !strings.Contains(prepared.cfg.Command, "--mode plan") {
		t.Fatalf("command %q should contain agy --mode plan", prepared.cfg.Command)
	}
	if strings.Contains(prepared.cfg.Command, "--dangerously-skip-permissions") {
		t.Fatalf("command %q should not also carry the unrestricted default", prepared.cfg.Command)
	}
}

func TestBuildPreparedStart_ExplicitEffortOverrideWinsOverDispatchOption(t *testing.T) {
	candidate, cfg, store := newOptionSessionWithWork(t, codexEffortResolvedProvider(), "codex", map[string]string{"effort": "high"})
	// Set an explicit effort override on the typed twin the executor reads
	// (buildPreparedStart now decodes template_overrides off candidate.info); in
	// production this coherence is maintained by the front-door refresh inside
	// prepareStartCandidateForCity.
	candidate.info.TemplateOverrides = `{"effort":"low"}`

	prepared, _, err := buildPreparedStart(candidate, cfg, store)
	if err != nil {
		t.Fatalf("buildPreparedStart: %v", err)
	}
	if !strings.Contains(prepared.cfg.Command, "-c model_reasoning_effort=low") {
		t.Fatalf("command %q should keep the explicit effort=low override", prepared.cfg.Command)
	}
	if strings.Contains(prepared.cfg.Command, "model_reasoning_effort=high") {
		t.Fatalf("command %q explicit override should beat the dispatch effort=high", prepared.cfg.Command)
	}
}

func ptrString(s string) *string { return &s }
