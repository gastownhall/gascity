package graphroute

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/session"
)

func TestIsCompiledGraphWorkflow(t *testing.T) {
	t.Run("nil recipe", func(t *testing.T) {
		if IsCompiledGraphWorkflow(nil) {
			t.Error("expected false for nil recipe")
		}
	})
	t.Run("empty steps", func(t *testing.T) {
		if IsCompiledGraphWorkflow(&formula.Recipe{}) {
			t.Error("expected false for empty steps")
		}
	})
	t.Run("graph workflow", func(t *testing.T) {
		r := &formula.Recipe{
			Steps: []formula.RecipeStep{{
				Metadata: map[string]string{
					"gc.kind":             "workflow",
					"gc.formula_contract": "graph.v2",
				},
			}},
		}
		if !IsCompiledGraphWorkflow(r) {
			t.Error("expected true for graph.v2 workflow")
		}
	})
}

func TestFormulaRoleAliasUsesBareRigRole(t *testing.T) {
	if got := formulaRoleTarget("gc.run-operator"); got != "run-operator" {
		t.Fatalf("formulaRoleTarget(gc.run-operator) = %q, want run-operator", got)
	}
	if got := formulaRoleTarget("mayor"); got != "mayor" {
		t.Fatalf("formulaRoleTarget(mayor) = %q, want mayor", got)
	}
}

func TestIsControlDispatcherKind(t *testing.T) {
	for _, kind := range []string{"check", "fanout", "retry-eval", "scope-check", "workflow-finalize", "retry", "ralph"} {
		if !IsControlDispatcherKind(kind) {
			t.Errorf("expected true for %q", kind)
		}
	}
	if IsControlDispatcherKind("task") {
		t.Error("expected false for task")
	}
}

func TestIsWorkflowTopologyKind(t *testing.T) {
	for _, kind := range []string{"workflow", "scope", "spec"} {
		if !IsWorkflowTopologyKind(kind) {
			t.Errorf("expected true for %q", kind)
		}
	}
	for _, kind := range []string{"", "task", "check", "fanout", "ralph"} {
		if IsWorkflowTopologyKind(kind) {
			t.Errorf("expected false for %q", kind)
		}
	}
}

func TestGraphRouteRigContext(t *testing.T) {
	if got := GraphRouteRigContext("myrig/worker"); got != "myrig" {
		t.Errorf("got %q, want myrig", got)
	}
	if got := GraphRouteRigContext("mayor"); got != "" {
		t.Errorf("got %q, want empty", got)
	}
}

func TestGraphWorkflowRouteVars(t *testing.T) {
	dflt := "default-val"
	r := &formula.Recipe{
		Vars: map[string]*formula.VarDef{
			"base": {Default: &dflt},
		},
	}
	got := GraphWorkflowRouteVars(r, map[string]string{"override": "yes"})
	if got["base"] != "default-val" {
		t.Errorf("base = %q, want default-val", got["base"])
	}
	if got["override"] != "yes" {
		t.Errorf("override = %q, want yes", got["override"])
	}
}

func intPtr(v int) *int { return &v }

func TestApplyGraphRouting_LegacyStampsRoutedTo(t *testing.T) {
	// Legacy [[steps]] recipes (no graph.v2 root) must still stamp
	// gc.routed_to on every non-root step so Agent.EffectiveWorkQuery
	// tier-3 and pool scale_check can see the work. Regression for #796.
	r := &formula.Recipe{
		Name: "mol-legacy",
		Steps: []formula.RecipeStep{
			{ID: "mol-legacy", IsRoot: true, Metadata: map[string]string{}},
			{ID: "mol-legacy.step1", Metadata: map[string]string{}},
			{ID: "mol-legacy.step2", Metadata: map[string]string{}},
		},
	}
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1)}
	err := ApplyGraphRouting(r, &a, "worker", nil, "", "", "", "", beads.SessionStore{}, "city", &config.City{}, Deps{})
	if err != nil {
		t.Fatalf("unexpected error for legacy recipe: %v", err)
	}
	if got := r.Steps[0].Metadata["gc.routed_to"]; got != "" {
		t.Errorf("root gc.routed_to = %q, want empty (root carries routing via InstantiateSlingFormula, not graphroute)", got)
	}
	for i := 1; i < len(r.Steps); i++ {
		if got := r.Steps[i].Metadata["gc.routed_to"]; got != "worker" {
			t.Errorf("step %d (%s) gc.routed_to = %q, want worker", i, r.Steps[i].ID, got)
		}
	}
}

func TestApplyGraphRouting_LegacyNilAgent(t *testing.T) {
	// Legacy path stamps gc.routed_to from the routedTo argument without
	// needing agent resolution — the order-dispatch caller passes a=nil.
	r := &formula.Recipe{
		Name: "mol-legacy",
		Steps: []formula.RecipeStep{
			{ID: "mol-legacy", IsRoot: true, Metadata: map[string]string{}},
			{ID: "mol-legacy.step1", Metadata: map[string]string{}},
		},
	}
	err := ApplyGraphRouting(r, nil, "worker", nil, "", "", "", "", beads.SessionStore{}, "city", &config.City{}, Deps{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := r.Steps[1].Metadata["gc.routed_to"]; got != "worker" {
		t.Errorf("step gc.routed_to = %q, want worker", got)
	}
}

func TestApplyGraphRouting_LegacyAttachmentKeepsRoutingOnSourceBeadOnly(t *testing.T) {
	r := &formula.Recipe{
		Name: "mol-legacy",
		Steps: []formula.RecipeStep{
			{ID: "mol-legacy", IsRoot: true, Metadata: map[string]string{}},
			{ID: "mol-legacy.step1", Metadata: map[string]string{}},
		},
	}
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1)}
	err := ApplyGraphRouting(r, &a, "worker", nil, "source-1", "", "", "", beads.SessionStore{}, "city", &config.City{}, Deps{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := r.Steps[1].Metadata["gc.routed_to"]; ok {
		t.Errorf("attached legacy step gc.routed_to was stamped; attached demand should stay on the routed source bead")
	}
}

func TestApplyGraphRouting_LegacyNilCfg(t *testing.T) {
	// ApplyGraphRouting is a no-op whenever cfg is nil.
	r := &formula.Recipe{
		Steps: []formula.RecipeStep{
			{IsRoot: true, Metadata: map[string]string{}},
			{ID: "step1", Metadata: map[string]string{}},
		},
	}
	err := ApplyGraphRouting(r, nil, "worker", nil, "", "", "", "", beads.SessionStore{}, "city", nil, Deps{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := r.Steps[1].Metadata["gc.routed_to"]; ok {
		t.Error("expected no routing when cfg is nil")
	}
}

func TestApplyGraphRouting_LegacyOverwritesExistingRouting(t *testing.T) {
	// Legacy stamping mirrors graph.v2 AssignGraphStepRoute: unconditional
	// overwrite on every non-topology step.
	r := &formula.Recipe{
		Name: "mol-legacy",
		Steps: []formula.RecipeStep{
			{IsRoot: true, Metadata: map[string]string{}},
			{ID: "step1", Metadata: map[string]string{"gc.routed_to": "stale-agent"}},
		},
	}
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1)}
	err := ApplyGraphRouting(r, &a, "worker", nil, "", "", "", "", beads.SessionStore{}, "city", &config.City{}, Deps{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := r.Steps[1].Metadata["gc.routed_to"]; got != "worker" {
		t.Errorf("expected overwrite to worker, got %q", got)
	}
}

func TestApplyGraphRouting_LegacySkipsWorkflowKinds(t *testing.T) {
	// Defensive: if a legacy recipe somehow contains a step with
	// gc.kind=workflow/scope/spec, skip routing on it — those are
	// workflow-topology kinds and legacy formulas don't activate the
	// workflow machinery.
	r := &formula.Recipe{
		Name: "mol-legacy",
		Steps: []formula.RecipeStep{
			{IsRoot: true, Metadata: map[string]string{}},
			{ID: "scope", Metadata: map[string]string{"gc.kind": "scope"}},
			{ID: "work", Metadata: map[string]string{}},
		},
	}
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1)}
	err := ApplyGraphRouting(r, &a, "worker", nil, "", "", "", "", beads.SessionStore{}, "city", &config.City{}, Deps{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := r.Steps[1].Metadata["gc.routed_to"]; ok {
		t.Error("expected scope-kind step to be skipped")
	}
	if got := r.Steps[2].Metadata["gc.routed_to"]; got != "worker" {
		t.Errorf("work step gc.routed_to = %q, want worker", got)
	}
}

type testAgentResolver struct{}

func (testAgentResolver) ResolveAgent(cfg *config.City, name, _ string) (config.Agent, bool) {
	for _, a := range cfg.Agents {
		if a.QualifiedName() == name || a.Name == name {
			return a, true
		}
	}
	return config.Agent{}, false
}

type noMatchAgentResolver struct{}

func (noMatchAgentResolver) ResolveAgent(*config.City, string, string) (config.Agent, bool) {
	return config.Agent{}, false
}

func TestDecorateGraphWorkflowRecipe_SetsRootMetadata(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{
		{Name: "mayor", MaxActiveSessions: intPtr(1)},
		{Name: "control-dispatcher", MaxActiveSessions: intPtr(1)},
	}}
	r := &formula.Recipe{
		Name: "wf-test",
		Steps: []formula.RecipeStep{
			{ID: "wf-test.root", IsRoot: true, Metadata: map[string]string{
				"gc.kind": "workflow", "gc.formula_contract": "graph.v2",
				"gc.run_target": "stale-target",
			}},
			{ID: "wf-test.work", Metadata: map[string]string{}},
		},
	}
	deps := Deps{Resolver: testAgentResolver{}}
	err := DecorateGraphWorkflowRecipe(r, nil, "src-1", "city", "test-city", "city:test", "mayor", "test--mayor", beads.SessionStore{}, "test-city", cfg, deps)
	if err != nil {
		t.Fatalf("DecorateGraphWorkflowRecipe: %v", err)
	}
	root := r.Steps[0]
	if root.Metadata["gc.routed_to"] != "mayor" {
		t.Errorf("root gc.routed_to = %q, want mayor", root.Metadata["gc.routed_to"])
	}
	if _, ok := root.Metadata["gc.run_target"]; ok {
		t.Errorf("root still carries retired gc.run_target = %q", root.Metadata["gc.run_target"])
	}
	// #2843: the run root carries a durable session back-reference (the
	// dashboard root-only snapshot reads this) for single-session agents.
	if root.Metadata["gc.session_name"] != "test--mayor" {
		t.Errorf("root gc.session_name = %q, want test--mayor", root.Metadata["gc.session_name"])
	}
	if root.Metadata["gc.source_bead_id"] != "src-1" {
		t.Errorf("root gc.source_bead_id = %q, want src-1", root.Metadata["gc.source_bead_id"])
	}
	if root.Metadata["gc.scope_kind"] != "city" {
		t.Errorf("root gc.scope_kind = %q, want city", root.Metadata["gc.scope_kind"])
	}
	// Work step should have gc.routed_to set.
	work := r.Steps[1]
	if work.Metadata["gc.routed_to"] != "mayor" {
		t.Errorf("work gc.routed_to = %q, want mayor", work.Metadata["gc.routed_to"])
	}
}

func TestDecorateGraphWorkflowRecipe_ControlRouteUsesOwningStoreScope(t *testing.T) {
	maxActive := 1
	cfg := &config.City{Agents: []config.Agent{
		{Name: "city-worker", Scope: "city"},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxActive,
		},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			Dir:               "fixture",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxActive,
		},
	}}
	recipe := &formula.Recipe{
		Name: "wf-cross-scope",
		Steps: []formula.RecipeStep{
			{ID: "wf-cross-scope", IsRoot: true, Metadata: map[string]string{
				"gc.kind": "workflow", "gc.formula_contract": "graph.v2",
			}},
			{ID: "wf-cross-scope.work", Metadata: map[string]string{}},
			{ID: "wf-cross-scope.finalize", Metadata: map[string]string{"gc.kind": "workflow-finalize"}},
		},
	}

	err := DecorateGraphWorkflowRecipe(
		recipe,
		nil,
		"",
		"rig",
		"fixture",
		"rig:fixture",
		"city-worker",
		"test-city--city-worker",
		beads.SessionStore{},
		"test-city",
		cfg,
		Deps{Resolver: testAgentResolver{}},
	)
	if err != nil {
		t.Fatalf("DecorateGraphWorkflowRecipe: %v", err)
	}

	finalize := recipe.Steps[2]
	if got := finalize.Metadata["gc.routed_to"]; got != "fixture/core.control-dispatcher" {
		t.Fatalf("finalize gc.routed_to = %q, want owning-store route fixture/core.control-dispatcher", got)
	}
	if got := finalize.Metadata[GraphExecutionRouteMetaKey]; got != "city-worker" {
		t.Fatalf("finalize gc.execution_routed_to = %q, want city-worker", got)
	}
}

func TestDecorateGraphWorkflowRecipe_RigScopeDoesNotRetargetUnscopedControlRoute(t *testing.T) {
	maxActive := 1
	cfg := &config.City{Agents: []config.Agent{
		{Name: "city-worker", Scope: "city"},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxActive,
		},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			Dir:               "fixture",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxActive,
		},
	}}
	recipe := &formula.Recipe{
		Name: "wf-unscoped-rig",
		Steps: []formula.RecipeStep{
			{ID: "wf-unscoped-rig", IsRoot: true, Metadata: map[string]string{
				beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
				beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
			}},
			{ID: "wf-unscoped-rig.finalize", Metadata: map[string]string{
				beadmeta.KindMetadataKey: beadmeta.KindWorkflowFinalize,
			}},
		},
	}

	err := DecorateGraphWorkflowRecipe(
		recipe,
		nil,
		"",
		"rig",
		"fixture",
		"", // An unscoped root store must keep the city control dispatcher.
		"city-worker",
		"test-city--city-worker",
		beads.SessionStore{},
		"test-city",
		cfg,
		Deps{Resolver: testAgentResolver{}},
	)
	if err != nil {
		t.Fatalf("DecorateGraphWorkflowRecipe: %v", err)
	}

	finalize := recipe.Steps[1]
	if got := finalize.Metadata[beadmeta.RoutedToMetadataKey]; got != "core.control-dispatcher" {
		t.Fatalf("finalize gc.routed_to = %q, want city control dispatcher", got)
	}
	if _, ok := finalize.Metadata[GraphExecutionRigContextMetaKey]; ok {
		t.Fatalf("finalize must not acquire execution rig context from scope alone: %q", finalize.Metadata[GraphExecutionRigContextMetaKey])
	}
}

func TestDecorateGraphWorkflowRecipe_OwningStoreDoesNotRetargetExplicitWorkerStep(t *testing.T) {
	maxOne, maxTwo := 1, 2
	cfg := &config.City{Agents: []config.Agent{
		{Name: "city-worker", MaxActiveSessions: &maxTwo},
		{Name: "reviewer", MaxActiveSessions: &maxTwo},
		{Name: "reviewer", Dir: "fixture", MaxActiveSessions: &maxTwo},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxOne,
		},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			Dir:               "fixture",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxOne,
		},
	}}
	recipe := &formula.Recipe{
		Name: "wf-cross-scope-target",
		Steps: []formula.RecipeStep{
			{ID: "wf-cross-scope-target", IsRoot: true, Metadata: map[string]string{
				beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
				beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
			}},
			{ID: "wf-cross-scope-target.work", Metadata: map[string]string{
				beadmeta.RunTargetMetadataKey: "reviewer",
			}},
			{ID: "wf-cross-scope-target.finalize", Metadata: map[string]string{
				beadmeta.KindMetadataKey: beadmeta.KindWorkflowFinalize,
			}},
		},
	}

	err := DecorateGraphWorkflowRecipe(
		recipe,
		nil,
		"",
		"rig",
		"fixture",
		"rig:fixture",
		"city-worker",
		"",
		beads.SessionStore{},
		"test-city",
		cfg,
		Deps{Resolver: rigAwareDispatcherResolver{}},
	)
	if err != nil {
		t.Fatalf("DecorateGraphWorkflowRecipe: %v", err)
	}

	work := recipe.Steps[1]
	if got := work.Metadata[beadmeta.RoutedToMetadataKey]; got != "reviewer" {
		t.Fatalf("worker gc.routed_to = %q, want city reviewer from execution context", got)
	}
	finalize := recipe.Steps[2]
	if got := finalize.Metadata[beadmeta.RoutedToMetadataKey]; got != "fixture/core.control-dispatcher" {
		t.Fatalf("finalize gc.routed_to = %q, want owning rig dispatcher", got)
	}
}

// TestDecorateGraphWorkflowRecipe_RootStampsRoutedToForClaim locks in the
// #2763 writer-side fix: a graph.v2 workflow root must persist gc.routed_to —
// the canonical delivery key every runtime demand/claim/scale reader consults —
// not gc.run_target alone. Before this, the root stamped only gc.run_target, so
// a root routed to a pool was spawned-for by scale_check (which reads
// gc.run_target) but never claimed by the worker (whose query reads
// gc.routed_to); the work sat unclaimed and was idle-reaped silently. As part of
// deprecating gc.run_target as a persisted routing field (ga-eld2x), the root is
// brought onto the same key as every other bead — including its own children.
func TestDecorateGraphWorkflowRecipe_RootStampsRoutedToForClaim(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{
		{Name: "mayor", MaxActiveSessions: intPtr(1)},
		{Name: "control-dispatcher", MaxActiveSessions: intPtr(1)},
	}}
	r := &formula.Recipe{
		Name: "wf-test",
		Steps: []formula.RecipeStep{
			{ID: "wf-test.root", IsRoot: true, Metadata: map[string]string{
				"gc.kind": "workflow", "gc.formula_contract": "graph.v2",
			}},
			{ID: "wf-test.work", Metadata: map[string]string{}},
		},
	}
	deps := Deps{Resolver: testAgentResolver{}}
	if err := DecorateGraphWorkflowRecipe(r, nil, "src-1", "city", "test-city", "city:test", "mayor", "test--mayor", beads.SessionStore{}, "test-city", cfg, deps); err != nil {
		t.Fatalf("DecorateGraphWorkflowRecipe: %v", err)
	}
	root := r.Steps[0]
	if got := root.Metadata["gc.routed_to"]; got != "mayor" {
		t.Errorf("root gc.routed_to = %q, want mayor (root must be claimable via the canonical routing key; #2763 / ga-eld2x)", got)
	}
}

func TestDecorateGraphWorkflowRecipe_NilRecipe(t *testing.T) {
	err := DecorateGraphWorkflowRecipe(nil, nil, "", "", "", "", "", "", beads.SessionStore{}, "", nil, Deps{})
	if err == nil {
		t.Error("expected error for nil recipe")
	}
}

// TestApplyGraphRouting_RetryWithInlineMetadataRoutesAttemptBeads guards the
// sling path for formulas whose steps carry inline continuation/session
// metadata AND a [steps.retry] block (shape used by
// gastownhall-upstream-followup). The ApplyRetries pass expands each such
// step into a control + spec + attempt triple; routing must land on both the
// control bead and the attempt bead so pool workers can claim the work.
// Regression for fo-followup-formula-routing-bug.
func TestApplyGraphRouting_RetryWithInlineMetadataRoutesAttemptBeads(t *testing.T) {
	prev := formula.IsFormulaV2Enabled()
	formula.SetFormulaV2Enabled(true)
	t.Cleanup(func() { formula.SetFormulaV2Enabled(prev) })

	dir := t.TempDir()
	formulaContent := `
formula = "followup-shape"
version = 1
contract = "graph.v2"

[[steps]]
id = "load-context"
title = "Load context"
description = "do a thing"
metadata = { "gc.continuation_group" = "followup-shape", "gc.session_affinity" = "require" }

[steps.retry]
max_attempts = 3
on_exhausted = "hard_fail"

[[steps]]
id = "apply-fix"
title = "Apply fix"
needs = ["load-context"]
description = "do another thing"
metadata = { "gc.continuation_group" = "followup-shape", "gc.session_affinity" = "require" }

[steps.retry]
max_attempts = 1
on_exhausted = "hard_fail"
`
	if err := os.WriteFile(filepath.Join(dir, "followup-shape.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := formula.Compile(context.Background(), "followup-shape", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	cfg := &config.City{Agents: []config.Agent{
		{Name: "worker", MaxActiveSessions: intPtr(4)},
		{Name: "control-dispatcher", MaxActiveSessions: intPtr(1)},
	}}
	deps := Deps{Resolver: testAgentResolver{}}
	a := cfg.Agents[0]
	err = ApplyGraphRouting(recipe, &a, a.QualifiedName(), nil, "", "", "", "", beads.SessionStore{}, "test-city", cfg, deps)
	if err != nil {
		t.Fatalf("ApplyGraphRouting: %v", err)
	}

	stepByID := make(map[string]formula.RecipeStep, len(recipe.Steps))
	for _, s := range recipe.Steps {
		stepByID[s.ID] = s
	}

	// Attempt beads (the actual work) must be routed to the pool so workers
	// can claim them. These are the beads that had gc.routed_to=null in the
	// bug report.
	attemptIDs := []string{
		"followup-shape.load-context.attempt.1",
		"followup-shape.apply-fix.attempt.1",
	}
	for _, id := range attemptIDs {
		s, ok := stepByID[id]
		if !ok {
			t.Fatalf("missing attempt step %q; have steps %v", id, stepIDs(recipe.Steps))
		}
		if got := s.Metadata["gc.routed_to"]; got != "worker" {
			t.Errorf("attempt %q gc.routed_to = %q, want worker", id, got)
		}
	}

	// Retry control beads (gc.kind=retry) route to the scope-local
	// control-dispatcher queue. They must not assign a future on-demand
	// runtime session name before that session exists.
	controlIDs := []string{
		"followup-shape.load-context",
		"followup-shape.apply-fix",
	}
	for _, id := range controlIDs {
		s, ok := stepByID[id]
		if !ok {
			t.Fatalf("missing control step %q", id)
		}
		if got := s.Metadata["gc.kind"]; got != "retry" {
			t.Errorf("control %q gc.kind = %q, want retry", id, got)
		}
		if got := s.Metadata["gc.routed_to"]; got != "control-dispatcher" {
			t.Errorf("control %q gc.routed_to = %q, want control-dispatcher", id, got)
		}
		if s.Assignee != "" {
			t.Errorf("control %q assignee = %q, want empty routed control-dispatcher queue", id, s.Assignee)
		}
	}

	// Spec beads (gc.kind=spec) are workflow topology and intentionally
	// carry no gc.routed_to.
	specIDs := []string{
		"followup-shape.load-context.spec",
		"followup-shape.apply-fix.spec",
	}
	for _, id := range specIDs {
		s, ok := stepByID[id]
		if !ok {
			t.Fatalf("missing spec step %q", id)
		}
		if got := s.Metadata["gc.kind"]; got != "spec" {
			t.Errorf("spec %q gc.kind = %q, want spec", id, got)
		}
		if got := s.Metadata["gc.routed_to"]; got != "" {
			t.Errorf("spec %q gc.routed_to = %q, want empty (topology step)", id, got)
		}
	}
}

// TestCompileRetryWithInlineMetadataRequiresGraphContract documents the
// validation that catches the root cause of fo-followup-formula-routing-bug:
// a formula whose steps carry graph-only metadata (continuation_group) plus a
// [steps.retry] block must declare contract = "graph.v2" or compile will
// reject it. Without the contract the formula silently compiled into a
// legacy recipe whose step beads never received routing metadata.
func TestCompileRetryWithInlineMetadataRequiresGraphContract(t *testing.T) {
	prev := formula.IsFormulaV2Enabled()
	formula.SetFormulaV2Enabled(true)
	t.Cleanup(func() { formula.SetFormulaV2Enabled(prev) })

	dir := t.TempDir()
	formulaContent := `
formula = "missing-contract"
version = 1

[[steps]]
id = "work"
title = "Work"
metadata = { "gc.continuation_group" = "group-a" }

[steps.retry]
max_attempts = 2
`
	if err := os.WriteFile(filepath.Join(dir, "missing-contract.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := formula.Compile(context.Background(), "missing-contract", []string{dir}, nil)
	if err == nil {
		t.Fatal("Compile succeeded; want contract validation error")
	}
	if !strings.Contains(err.Error(), `contract = "graph.v2"`) {
		t.Fatalf("Compile error = %v, want graph.v2 contract guidance", err)
	}
}

func stepIDs(steps []formula.RecipeStep) []string {
	ids := make([]string, 0, len(steps))
	for _, s := range steps {
		ids = append(ids, s.ID)
	}
	return ids
}

func TestResolveGraphStepBinding_CycleDetection(t *testing.T) {
	// Step A has kind "check" with dep on B, B has kind "check" with dep on A.
	// This creates a routing cycle.
	stepA := &formula.RecipeStep{ID: "A", Metadata: map[string]string{"gc.kind": "check"}}
	stepB := &formula.RecipeStep{ID: "B", Metadata: map[string]string{"gc.kind": "check"}}
	stepByID := map[string]*formula.RecipeStep{"A": stepA, "B": stepB}
	depsByStep := map[string][]string{"A": {"B"}, "B": {"A"}}
	cache := make(map[string]GraphRouteBinding)
	resolving := make(map[string]bool)
	fallback := GraphRouteBinding{QualifiedName: "default"}

	_, err := ResolveGraphStepBinding("A", stepByID, nil, depsByStep, cache, resolving, fallback, "", beads.SessionStore{}, "", nil, Deps{})
	if err == nil {
		t.Error("expected cycle detection error")
	}
	if !strings.Contains(err.Error(), "cycle") {
		t.Errorf("error = %q, want cycle mention", err.Error())
	}
}

func TestResolveGraphStepBinding_AssigneeTemplateTargetRejected(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(1)},
		},
	}
	stepByID := map[string]*formula.RecipeStep{
		"demo.work": {
			ID:       "demo.work",
			Title:    "Work",
			Assignee: "worker",
		},
	}
	cache := make(map[string]GraphRouteBinding)
	resolving := make(map[string]bool)

	_, err := ResolveGraphStepBinding("demo.work", stepByID, nil, nil, cache, resolving, GraphRouteBinding{}, "frontend", beadstest.Sessions(beads.NewMemStore()), cfg.Workspace.Name, cfg, Deps{Resolver: testAgentResolver{}})
	if err == nil {
		t.Fatal("ResolveGraphStepBinding unexpectedly succeeded for template assignee")
	}
	if !strings.Contains(err.Error(), "use gc.run_target for config routing") {
		t.Fatalf("ResolveGraphStepBinding error = %q, want gc.run_target guidance", err)
	}
}

func TestResolveGraphStepBinding_AssigneeDirectResolverBeatsTemplateTarget(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(1)},
		},
	}
	store := beads.NewMemStoreFrom(1, []beads.Bead{{
		ID:     "materialized-worker",
		Type:   session.BeadType,
		Status: "open",
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name": "s-frontend-worker",
			"template":     "frontend/worker",
			"state":        "active",
		},
	}}, nil)
	stepByID := map[string]*formula.RecipeStep{
		"demo.work": {
			ID:       "demo.work",
			Title:    "Work",
			Assignee: "worker",
		},
	}
	cache := make(map[string]GraphRouteBinding)
	resolving := make(map[string]bool)
	called := false
	direct := func(beads.SessionStore, string, string, *config.City, string, string) (string, bool, error) {
		called = true
		return "materialized-worker", true, nil
	}

	binding, err := ResolveGraphStepBinding("demo.work", stepByID, nil, nil, cache, resolving, GraphRouteBinding{}, "frontend", beadstest.Sessions(store), cfg.Workspace.Name, cfg, Deps{
		Resolver:              testAgentResolver{},
		DirectSessionResolver: direct,
	})
	if err != nil {
		t.Fatalf("ResolveGraphStepBinding: %v", err)
	}
	if !called {
		t.Fatal("DirectSessionResolver was not called for assignee target")
	}
	if binding.DirectSessionID != "materialized-worker" {
		t.Fatalf("DirectSessionID = %q, want materialized-worker", binding.DirectSessionID)
	}
}

func TestResolveGraphStepBinding_AssigneeConcreteSessionBeatsTemplateCollision(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(1)},
		},
	}
	store := beads.NewMemStoreFrom(1, []beads.Bead{{
		ID:     "worker",
		Type:   session.BeadType,
		Status: "open",
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name": "s-frontend-worker",
			"alias":        "frontend/worker-live",
			"template":     "frontend/worker",
			"state":        "active",
		},
	}}, nil)
	stepByID := map[string]*formula.RecipeStep{
		"demo.work": {
			ID:       "demo.work",
			Title:    "Work",
			Assignee: "worker",
		},
	}
	cache := make(map[string]GraphRouteBinding)
	resolving := make(map[string]bool)

	binding, err := ResolveGraphStepBinding("demo.work", stepByID, nil, nil, cache, resolving, GraphRouteBinding{}, "frontend", beadstest.Sessions(store), cfg.Workspace.Name, cfg, Deps{Resolver: testAgentResolver{}})
	if err != nil {
		t.Fatalf("ResolveGraphStepBinding: %v", err)
	}
	if binding.DirectSessionID != "worker" {
		t.Fatalf("DirectSessionID = %q, want worker", binding.DirectSessionID)
	}
	if binding.RigContext != "frontend" {
		t.Fatalf("RigContext = %q, want frontend", binding.RigContext)
	}
}

func TestResolveGraphStepBinding_CanonicalSingletonPoolUsesMetadataOnlyRoute(t *testing.T) {
	zero := 0
	one := 1
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MinActiveSessions: &zero, MaxActiveSessions: &one},
		},
	}
	stepByID := map[string]*formula.RecipeStep{
		"demo.work": {
			ID:       "demo.work",
			Title:    "Work",
			Metadata: map[string]string{"gc.run_target": "worker"},
		},
	}
	cache := make(map[string]GraphRouteBinding)
	resolving := make(map[string]bool)

	binding, err := ResolveGraphStepBinding("demo.work", stepByID, nil, nil, cache, resolving, GraphRouteBinding{}, "frontend", beadstest.Sessions(beads.NewMemStore()), cfg.Workspace.Name, cfg, Deps{Resolver: testAgentResolver{}})
	if err != nil {
		t.Fatalf("ResolveGraphStepBinding: %v", err)
	}
	if binding.QualifiedName != "frontend/worker" {
		t.Fatalf("QualifiedName = %q, want frontend/worker", binding.QualifiedName)
	}
	if binding.SessionName != "" {
		t.Fatalf("SessionName = %q, want empty for pool-routed canonical singleton", binding.SessionName)
	}
	if !binding.MetadataOnly {
		t.Fatal("MetadataOnly = false, want true for canonical singleton pool")
	}
}

func TestResolveGraphStepBinding_CanonicalSingletonPoolIgnoresMissingSessionName(t *testing.T) {
	zero := 0
	one := 1
	cfg := &config.City{
		Workspace: config.Workspace{
			Name:            "test-city",
			SessionTemplate: `{{""}}`,
		},
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MinActiveSessions: &zero, MaxActiveSessions: &one},
		},
	}
	stepByID := map[string]*formula.RecipeStep{
		"demo.work": {
			ID:       "demo.work",
			Title:    "Work",
			Metadata: map[string]string{"gc.run_target": "worker"},
		},
	}
	cache := make(map[string]GraphRouteBinding)
	resolving := make(map[string]bool)

	binding, err := ResolveGraphStepBinding("demo.work", stepByID, nil, nil, cache, resolving, GraphRouteBinding{}, "frontend", beadstest.Sessions(beads.NewMemStore()), cfg.Workspace.Name, cfg, Deps{Resolver: testAgentResolver{}})
	if err != nil {
		t.Fatalf("ResolveGraphStepBinding: %v", err)
	}
	if binding.SessionName != "" {
		t.Fatalf("SessionName = %q, want empty for pool-routed canonical singleton", binding.SessionName)
	}
	if !binding.MetadataOnly {
		t.Fatal("MetadataOnly = false, want true for canonical singleton pool")
	}
}

func TestControlDispatcherBinding_NilConfig(t *testing.T) {
	_, err := ControlDispatcherBinding(beads.SessionStore{}, "city", nil, "", Deps{})
	if err == nil {
		t.Error("expected error for nil config")
	}
}

func TestControlDispatcherBinding_NilResolver(t *testing.T) {
	cfg := &config.City{}
	_, err := ControlDispatcherBinding(beads.SessionStore{}, "city", cfg, "", Deps{})
	if err == nil {
		t.Error("expected error for nil resolver")
	}
}

func TestControlDispatcherBinding_ConfiguredDispatcherUsesCanonicalQueue(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{{
		Name: "control-dispatcher",
		Dir:  "gascity",
	}}}

	binding, err := ControlDispatcherBinding(beads.SessionStore{}, "test-city", cfg, "gascity", Deps{Resolver: testAgentResolver{}})
	if err != nil {
		t.Fatalf("ControlDispatcherBinding: %v", err)
	}
	if binding.QualifiedName != "gascity/control-dispatcher" {
		t.Fatalf("QualifiedName = %q, want gascity/control-dispatcher", binding.QualifiedName)
	}
	if binding.SessionName != "" {
		t.Fatalf("SessionName = %q, want empty for routed control-dispatcher queue", binding.SessionName)
	}
	if !binding.MetadataOnly {
		t.Fatalf("MetadataOnly = false, want true")
	}
}

// TestControlDispatcherBinding_UsesDispatcherForGraphScope covers the
// production shape after 9fa6b7fec: a bound city-level dispatcher
// (core.control-dispatcher, Dir="", max_active_sessions=1) plus a per-rig
// materialized copy (fixture/core.control-dispatcher). Each graph must bind to
// the dispatcher whose store scope owns its control beads.
// The resolver returns no match, exercising the binding-agnostic deterministic
// lookup directly.
func TestControlDispatcherBinding_UsesDispatcherForGraphScope(t *testing.T) {
	maxActive := 1
	cfg := &config.City{Agents: []config.Agent{
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxActive,
		},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			Dir:               "fixture",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxActive,
		},
	}}

	for _, tt := range []struct {
		name       string
		rigContext string
		want       string
	}{
		{name: "city", want: "core.control-dispatcher"},
		{name: "rig", rigContext: "fixture", want: "fixture/core.control-dispatcher"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			binding, err := ControlDispatcherBinding(beads.SessionStore{}, "test-city", cfg, tt.rigContext, Deps{Resolver: noMatchAgentResolver{}})
			if err != nil {
				t.Fatalf("ControlDispatcherBinding: %v", err)
			}
			if binding.QualifiedName != tt.want {
				t.Fatalf("QualifiedName = %q, want %q", binding.QualifiedName, tt.want)
			}
			if binding.SessionName != "" {
				t.Fatalf("SessionName = %q, want empty for routed control-dispatcher queue", binding.SessionName)
			}
			if !binding.MetadataOnly {
				t.Fatalf("MetadataOnly = false, want true")
			}
		})
	}
}

// TestControlDispatcherBinding_CityOnlyBoundDispatcher covers a config with
// only the bound city dispatcher. It resolves city graphs but fails loudly for
// rig graphs instead of routing rig-store control work to the city store.
func TestControlDispatcherBinding_CityOnlyBoundDispatcher(t *testing.T) {
	maxActive := 1
	dispatcher := config.Agent{
		Name:              config.ControlDispatcherAgentName,
		BindingName:       "core",
		StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
		MaxActiveSessions: &maxActive,
	}
	cfg := &config.City{Agents: []config.Agent{dispatcher}}

	// Regression guard: the bound agent is NOT addressable by the bare name the
	// old Resolver path used, so resolution must not rely on it.
	if config.AgentMatchesIdentity(&dispatcher, config.ControlDispatcherAgentName) {
		t.Fatalf("precondition: bound core.control-dispatcher should NOT match bare %q", config.ControlDispatcherAgentName)
	}

	binding, err := ControlDispatcherBinding(beads.SessionStore{}, "test-city", cfg, "", Deps{Resolver: noMatchAgentResolver{}})
	if err != nil {
		t.Fatalf("ControlDispatcherBinding(city): %v", err)
	}
	if binding.QualifiedName != "core.control-dispatcher" {
		t.Fatalf("QualifiedName = %q, want core.control-dispatcher", binding.QualifiedName)
	}
	if !binding.MetadataOnly {
		t.Fatalf("MetadataOnly = false, want true")
	}

	if _, err := ControlDispatcherBinding(beads.SessionStore{}, "test-city", cfg, "fixture", Deps{Resolver: noMatchAgentResolver{}}); err == nil {
		t.Fatal("ControlDispatcherBinding(rig) error = nil, want missing rig dispatcher error")
	}
}

// TestControlDispatcherBinding_RigScopedDeterministicDispatcher covers a config
// with only a rig-scoped deterministic dispatcher. It resolves when its Dir
// matches the graph scope.
func TestControlDispatcherBinding_RigScopedDeterministicDispatcher(t *testing.T) {
	maxActive := 1
	cfg := &config.City{Agents: []config.Agent{{
		Name:              config.ControlDispatcherAgentName,
		BindingName:       "core",
		Dir:               "fixture",
		StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
		MaxActiveSessions: &maxActive,
	}}}

	binding, err := ControlDispatcherBinding(beads.SessionStore{}, "test-city", cfg, "fixture", Deps{Resolver: noMatchAgentResolver{}})
	if err != nil {
		t.Fatalf("ControlDispatcherBinding: %v", err)
	}
	if binding.QualifiedName != "fixture/core.control-dispatcher" {
		t.Fatalf("QualifiedName = %q, want fixture/core.control-dispatcher", binding.QualifiedName)
	}
	if !binding.MetadataOnly {
		t.Fatalf("MetadataOnly = false, want true")
	}
}

func TestAssignGraphStepRoute_ControlBindingUsesRoutedQueueWithoutAssignee(t *testing.T) {
	step := &formula.RecipeStep{
		Metadata: map[string]string{
			"gc.routed_to": "stale-control-route",
		},
	}
	execution := GraphRouteBinding{
		QualifiedName: "gascity/claude",
		MetadataOnly:  true,
	}
	control := GraphRouteBinding{
		QualifiedName: "gascity/control-dispatcher",
		SessionName:   "gascity--control-dispatcher",
	}

	if err := AssignGraphStepRoute(step, execution, &control); err != nil {
		t.Fatalf("AssignGraphStepRoute: unexpected error: %v", err)
	}

	if step.Assignee != "" {
		t.Fatalf("control assignee = %q, want empty routed control-dispatcher queue", step.Assignee)
	}
	if got := step.Metadata["gc.routed_to"]; got != "gascity/control-dispatcher" {
		t.Fatalf("control gc.routed_to = %q, want gascity/control-dispatcher", got)
	}
	if got := step.Metadata[GraphExecutionRouteMetaKey]; got != "gascity/claude" {
		t.Fatalf("control execution route = %q, want gascity/claude", got)
	}
}

func TestAssignGraphStepRoute_ControlBindingPreservesDirectExecutionRoute(t *testing.T) {
	step := &formula.RecipeStep{
		Metadata: map[string]string{
			"gc.routed_to": "stale-control-route",
		},
	}
	execution := GraphRouteBinding{
		DirectSessionID: "session-123",
		RigContext:      "frontend",
	}
	control := GraphRouteBinding{
		QualifiedName: "gascity/control-dispatcher",
		SessionName:   "gascity--control-dispatcher",
	}

	if err := AssignGraphStepRoute(step, execution, &control); err != nil {
		t.Fatalf("AssignGraphStepRoute: unexpected error: %v", err)
	}

	if step.Assignee != "" {
		t.Fatalf("control assignee = %q, want empty routed control-dispatcher queue", step.Assignee)
	}
	if got := step.Metadata["gc.routed_to"]; got != "gascity/control-dispatcher" {
		t.Fatalf("control gc.routed_to = %q, want gascity/control-dispatcher", got)
	}
	if got := step.Metadata[GraphExecutionRouteMetaKey]; got != "session-123" {
		t.Fatalf("control execution route = %q, want direct session id", got)
	}
	if got := step.Metadata[GraphExecutionRigContextMetaKey]; got != "frontend" {
		t.Fatalf("control execution rig context = %q, want frontend", got)
	}
}

func TestWorkflowExecutionRoute(t *testing.T) {
	b := beads.Bead{Metadata: map[string]string{"gc.routed_to": "myrig/worker"}}
	if got := WorkflowExecutionRoute(b); got != "myrig/worker" {
		t.Errorf("got %q, want myrig/worker", got)
	}
}

func TestWorkflowExecutionRouteFromMeta_PrefersExecutionKey(t *testing.T) {
	meta := map[string]string{
		GraphExecutionRouteMetaKey: "executor",
		"gc.routed_to":             "control",
	}
	if got := WorkflowExecutionRouteFromMeta(meta); got != "executor" {
		t.Errorf("got %q, want executor (execution key takes precedence)", got)
	}
}

// TestStampLegacyRecipeRouting_RespectsPerStepRunTarget locks in the writer-side
// invariant: a step that already declares a per-step gc.run_target must have
// its gc.routed_to stamped to match that target, not the blanket convoy entry
// agent. Without this, work_query-keyed readers (which still index gc.routed_to)
// would resolve every child to the convoy entry, even after the reader-side
// fallback honors gc.run_target. See PR #2386 + adaf6ec.
func TestStampLegacyRecipeRouting_RespectsPerStepRunTarget(t *testing.T) {
	recipe := &formula.Recipe{
		Steps: []formula.RecipeStep{
			{IsRoot: true, Metadata: map[string]string{"gc.run_target": "root-only"}},
			{Metadata: map[string]string{"gc.run_target": "architect"}},
			{Metadata: map[string]string{"gc.run_target": "tech-lead"}},
			{Metadata: nil}, // no per-step target — gets blanket
			{Metadata: map[string]string{"gc.kind": "scope"}},                   // topology — skipped
			{Metadata: map[string]string{"gc.run_target": "  reviewer-code  "}}, // whitespace-tolerant
		},
	}
	stampLegacyRecipeRouting(recipe, "product-owner")

	// Root is excluded — InstantiateSlingFormula stamps the root via SlingResult.
	if got := recipe.Steps[0].Metadata["gc.routed_to"]; got != "" {
		t.Errorf("root step: gc.routed_to = %q, want empty (root excluded)", got)
	}
	if got := recipe.Steps[1].Metadata["gc.routed_to"]; got != "architect" {
		t.Errorf("step 1 (architect): gc.routed_to = %q, want architect (per-step target wins)", got)
	}
	if got := recipe.Steps[2].Metadata["gc.routed_to"]; got != "tech-lead" {
		t.Errorf("step 2 (tech-lead): gc.routed_to = %q, want tech-lead (per-step target wins)", got)
	}
	if got := recipe.Steps[3].Metadata["gc.routed_to"]; got != "product-owner" {
		t.Errorf("step 3 (no per-step): gc.routed_to = %q, want product-owner (blanket fallback)", got)
	}
	if got := recipe.Steps[4].Metadata["gc.routed_to"]; got != "" {
		t.Errorf("step 4 (topology): gc.routed_to = %q, want empty (topology excluded)", got)
	}
	if got := recipe.Steps[5].Metadata["gc.routed_to"]; got != "reviewer-code" {
		t.Errorf("step 5 (whitespace target): gc.routed_to = %q, want reviewer-code (trimmed)", got)
	}
}

// rigAwareDispatcherResolver mirrors resolveAgentIdentity's rig-context-first
// resolution for plain, non-deterministic control-dispatcher configs.
type rigAwareDispatcherResolver struct{}

func (rigAwareDispatcherResolver) ResolveAgent(cfg *config.City, name, rigContext string) (config.Agent, bool) {
	if rigContext != "" {
		for _, a := range cfg.Agents {
			if a.QualifiedName() == rigContext+"/"+name {
				return a, true
			}
		}
	}
	for _, a := range cfg.Agents {
		if a.QualifiedName() == name {
			return a, true
		}
	}
	return config.Agent{}, false
}

func TestControlDispatcherBinding_PlainCityDispatcherDoesNotSatisfyRigScope(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{{Name: "control-dispatcher"}}}
	_, err := ControlDispatcherBinding(beads.SessionStore{}, "test-city", cfg, "gc-contrib", Deps{Resolver: rigAwareDispatcherResolver{}})
	if err == nil {
		t.Fatal("ControlDispatcherBinding error = nil, want missing rig dispatcher error")
	}
}

func TestApplyGraphControlRouteBinding_ClearsStaleFallbackMetadata(t *testing.T) {
	step := &formula.RecipeStep{Metadata: map[string]string{
		"gc.control_dispatcher_fallback": "stale->value",
	}}
	binding := GraphRouteBinding{
		QualifiedName: "gc-contrib/control-dispatcher",
		SessionName:   "gc-contrib--control-dispatcher",
	}
	ApplyGraphControlRouteBinding(step, binding)
	if got := step.Metadata["gc.control_dispatcher_fallback"]; got != "" {
		t.Fatalf("gc.control_dispatcher_fallback = %q, want cleared on re-decoration", got)
	}
}

// Pinning a molecule's steps to one pool slot is the formula's decision, so
// routing only honors a continuation group the formula already declared,
// threaded through the binding as the immutable source of truth. It must never
// manufacture one: a blanket group made every pool-routed molecule single-slot,
// and on multi-agent formulas it pinned steps to a slot whose template could
// not run them. The opt-in is read from binding.ContinuationGroup, never from
// the step's own (mutable, possibly re-decorated) metadata.
func TestApplyGraphRouteBinding_PoolRouted_ContinuationGroupIsFormulaOptIn(t *testing.T) {
	tests := []struct {
		name         string
		stepMetadata map[string]string
		bindingGroup string
		wantGroup    string
		wantAffini   string
	}{
		{
			name:         "no declared group leaves the step unpinned",
			stepMetadata: map[string]string{},
		},
		{
			name:         "declared group requires slot affinity",
			bindingGroup: "review-chain",
			wantGroup:    "review-chain",
			wantAffini:   "require",
		},
		{
			name: "re-decoration drops affinity when the group is gone",
			stepMetadata: map[string]string{
				"gc.session_affinity": "require",
			},
		},
		{
			// Reachability proof for the finding [1] concern: the opt-in reads
			// the immutable binding, never the mutable step metadata. A step that
			// arrives carrying a stale group its current binding did not declare
			// is cleared (group + affinity together), so
			// preassignHookContinuationGroup cannot vacuum later pool claims onto
			// the stale group.
			name: "stale group from a prior decoration is cleared, not preserved",
			stepMetadata: map[string]string{
				"gc.continuation_group": "pool-workflow",
				"gc.session_affinity":   "require",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			metadata := tt.stepMetadata
			if metadata == nil {
				metadata = map[string]string{}
			}
			step := &formula.RecipeStep{Metadata: metadata}
			if err := ApplyGraphRouteBinding(step, GraphRouteBinding{
				QualifiedName:     "gascity/polecat",
				MetadataOnly:      true,
				ContinuationGroup: tt.bindingGroup,
			}); err != nil {
				t.Fatalf("ApplyGraphRouteBinding: unexpected error: %v", err)
			}

			if got := step.Metadata["gc.continuation_group"]; got != tt.wantGroup {
				t.Errorf("gc.continuation_group = %q, want %q", got, tt.wantGroup)
			}
			if got := step.Metadata["gc.session_affinity"]; got != tt.wantAffini {
				t.Errorf("gc.session_affinity = %q, want %q", got, tt.wantAffini)
			}
			if got := step.Metadata["gc.routed_to"]; got != "gascity/polecat" {
				t.Errorf("gc.routed_to = %q, want gascity/polecat", got)
			}
			if step.Assignee != "" {
				t.Errorf("Assignee = %q, want empty (pool slots claim at runtime)", step.Assignee)
			}
		})
	}
}

// TestApplyGraphRouteBinding_IndependentSteps locks the one-shot guard
// (ga-sj2h8f.1): IndependentSteps means the pool step gets a fresh session per
// claim, so a continuation group ("same session") can never be honored there
// and silently clearing it would drop a formula's contract. Any non-empty
// effective group is refused, whatever its spelling: the drain-stamped
// "drain:" value is a declared shared-lane contract too. The effective group is
// binding.ContinuationGroup (what production decorators copy from the step);
// a stale group on the step alone (a direct caller) is refused as well.
func TestApplyGraphRouteBinding_IndependentSteps(t *testing.T) {
	tests := []struct {
		name         string
		stepGroup    string
		bindingGroup string
		wantGroup    string // group the error must name; empty means no error
	}{
		{name: "no group anywhere: no error, nothing to lose"},
		{name: "stale step group only: refused", stepGroup: "review-chain", wantGroup: "review-chain"},
		{name: "stale drain-stamped step group only: refused, no drain exemption", stepGroup: "drain:ga-control1", wantGroup: "drain:ga-control1"},
		{name: "stale drain-stamped step group with suffix: refused", stepGroup: "drain:ga-control1:fanout", wantGroup: "drain:ga-control1:fanout"},
		{name: "binding group, bare step: refused", bindingGroup: "review-chain", wantGroup: "review-chain"},
		{name: "binding group, same group on step: refused (the production shape)", stepGroup: "review-chain", bindingGroup: "review-chain", wantGroup: "review-chain"},
		{name: "drain-stamped binding group on step: refused (the production drain shape)", stepGroup: "drain:ga-control1", bindingGroup: "drain:ga-control1", wantGroup: "drain:ga-control1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			metadata := map[string]string{}
			if tt.stepGroup != "" {
				metadata["gc.continuation_group"] = tt.stepGroup
				metadata["gc.session_affinity"] = "require"
			}
			step := &formula.RecipeStep{ID: "wf.pooled-step", Metadata: metadata}
			err := ApplyGraphRouteBinding(step, GraphRouteBinding{
				QualifiedName:     "gascity/polecat",
				MetadataOnly:      true,
				ContinuationGroup: tt.bindingGroup,
				IndependentSteps:  true,
			})

			if tt.wantGroup != "" {
				if err == nil {
					t.Fatalf("ApplyGraphRouteBinding: want error, got nil")
				}
				if !errors.Is(err, ErrIndependentStepsContinuationGroup) {
					t.Errorf("error %v does not wrap ErrIndependentStepsContinuationGroup", err)
				}
				var groupErr *IndependentStepsGroupError
				if !errors.As(err, &groupErr) || groupErr.StepID != step.ID || groupErr.Group != tt.wantGroup {
					t.Errorf("errors.As = %+v, want step %q group %q", groupErr, step.ID, tt.wantGroup)
				}
				for _, want := range []string{step.ID, tt.wantGroup, "one-shot"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not mention %q", err.Error(), want)
					}
				}
				// Left untouched on error, not partially cleared or stamped.
				wantStep := tt.stepGroup
				if got := step.Metadata["gc.continuation_group"]; got != wantStep {
					t.Errorf("gc.continuation_group = %q, want untouched %q", got, wantStep)
				}
				wantAffinity := ""
				if tt.stepGroup != "" {
					wantAffinity = "require"
				}
				if got := step.Metadata["gc.session_affinity"]; got != wantAffinity {
					t.Errorf("gc.session_affinity = %q, want untouched %q", got, wantAffinity)
				}
				return
			}
			if err != nil {
				t.Fatalf("ApplyGraphRouteBinding: unexpected error: %v", err)
			}
			if got := step.Metadata["gc.continuation_group"]; got != "" {
				t.Errorf("gc.continuation_group = %q, want empty", got)
			}
			if got := step.Metadata["gc.session_affinity"]; got != "" {
				t.Errorf("gc.session_affinity = %q, want empty", got)
			}
		})
	}
}

// TestApplyGraphRouteBinding_LongLivedPoolKeepsGroup is the other side of the
// one-shot guard: on a long-lived pool (IndependentSteps false) a declared
// group, drain-stamped or authored, is kept with require affinity.
func TestApplyGraphRouteBinding_LongLivedPoolKeepsGroup(t *testing.T) {
	for _, group := range []string{"review-chain", "drain:ga-control1"} {
		t.Run(group, func(t *testing.T) {
			step := &formula.RecipeStep{ID: "wf.pooled-step", Metadata: map[string]string{"gc.continuation_group": group}}
			err := ApplyGraphRouteBinding(step, GraphRouteBinding{
				QualifiedName:     "gascity/polecat",
				MetadataOnly:      true,
				ContinuationGroup: group,
			})
			if err != nil {
				t.Fatalf("ApplyGraphRouteBinding: %v", err)
			}
			if got := step.Metadata["gc.continuation_group"]; got != group {
				t.Errorf("gc.continuation_group = %q, want %q", got, group)
			}
			if got := step.Metadata["gc.session_affinity"]; got != "require" {
				t.Errorf("gc.session_affinity = %q, want require", got)
			}
		})
	}
}

// TestAssignGraphStepRoute_PropagatesIndependentStepsError confirms the
// execution-binding path surfaces ApplyGraphRouteBinding's error instead of
// swallowing it. The binding carries the group, the shape production
// decorators build, so the reachable arm is the one exercised.
func TestAssignGraphStepRoute_PropagatesIndependentStepsError(t *testing.T) {
	step := &formula.RecipeStep{
		ID: "wf.pooled-step",
		Metadata: map[string]string{
			"gc.continuation_group": "review-chain",
			"gc.session_affinity":   "require",
		},
	}
	execution := GraphRouteBinding{
		QualifiedName:     "gascity/polecat",
		MetadataOnly:      true,
		ContinuationGroup: "review-chain",
		IndependentSteps:  true,
	}

	err := AssignGraphStepRoute(step, execution, nil)
	if !errors.Is(err, ErrIndependentStepsContinuationGroup) {
		t.Fatalf("AssignGraphStepRoute error = %v, want ErrIndependentStepsContinuationGroup", err)
	}
	if !strings.Contains(err.Error(), "review-chain") {
		t.Errorf("error %q does not name the group", err.Error())
	}
}

// TestDecorateGraphWorkflowRecipe_PoolContinuationGroupOptIn locks the opt-in
// contract end-to-end through DecorateGraphWorkflowRecipe (the clone → resolve →
// stamp path a real molecule takes), not just at the leaf. A formula-declared
// group must survive decoration onto the stamped pool step with slot affinity;
// a pool step the formula did not opt in must end unpinned. Together with the
// leaf-level "stale group is cleared" case, this closes the finding [1]
// re-decoration concern: the group that reaches a step is exactly the one its
// formula declared, sourced immutably through the binding.
func TestDecorateGraphWorkflowRecipe_PoolContinuationGroupOptIn(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{
		{Name: "polecat", MaxActiveSessions: intPtr(2)}, // pool → MetadataOnly binding
		{Name: "control-dispatcher", MaxActiveSessions: intPtr(1)},
	}}
	recipe := &formula.Recipe{
		Name: "wf-optin",
		Steps: []formula.RecipeStep{
			{ID: "wf-optin", IsRoot: true, Metadata: map[string]string{
				beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
				beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
			}},
			{ID: "wf-optin.pinned", Metadata: map[string]string{
				beadmeta.RunTargetMetadataKey:         "polecat",
				beadmeta.ContinuationGroupMetadataKey: "review-chain",
			}},
			{ID: "wf-optin.free", Metadata: map[string]string{
				beadmeta.RunTargetMetadataKey: "polecat",
			}},
		},
	}

	err := DecorateGraphWorkflowRecipe(
		recipe, nil, "", "city", "test-city", "city:test",
		"polecat", "", beads.SessionStore{}, "test-city", cfg, Deps{Resolver: testAgentResolver{}},
	)
	if err != nil {
		t.Fatalf("DecorateGraphWorkflowRecipe: %v", err)
	}

	pinned := recipe.Steps[1]
	if got := pinned.Metadata[beadmeta.ContinuationGroupMetadataKey]; got != "review-chain" {
		t.Errorf("pinned gc.continuation_group = %q, want review-chain (formula opt-in survives decoration)", got)
	}
	if got := pinned.Metadata[beadmeta.SessionAffinityMetadataKey]; got != "require" {
		t.Errorf("pinned gc.session_affinity = %q, want require", got)
	}

	free := recipe.Steps[2]
	if got := free.Metadata[beadmeta.ContinuationGroupMetadataKey]; got != "" {
		t.Errorf("free gc.continuation_group = %q, want empty (formula did not opt in)", got)
	}
	if got := free.Metadata[beadmeta.SessionAffinityMetadataKey]; got != "" {
		t.Errorf("free gc.session_affinity = %q, want empty", got)
	}
}

// TestGraphRouteBindingForAgent_LifecycleMarksIndependentSteps pins the wiring
// this change exists to add: the agent lifecycle, not each caller, decides
// whether a pool route is an independent-step route, and every pool-flavored
// routing entrypoint derives its binding from here.
func TestGraphRouteBindingForAgent_LifecycleMarksIndependentSteps(t *testing.T) {
	zero := 0
	one := 1
	two := 2
	tests := []struct {
		name             string
		agent            config.Agent
		wantMetadataOnly bool
		wantIndependent  bool
	}{
		{
			name:             "one-shot pool marks independent steps",
			agent:            config.Agent{Name: "worker", Lifecycle: config.AgentLifecycleOneShot, MinActiveSessions: &zero, MaxActiveSessions: &two},
			wantMetadataOnly: true,
			wantIndependent:  true,
		},
		{
			name:             "persistent pool keeps continuation available",
			agent:            config.Agent{Name: "worker", MinActiveSessions: &zero, MaxActiveSessions: &two},
			wantMetadataOnly: true,
			wantIndependent:  false,
		},
		{
			// max_active_sessions = 1 with no min_active_sessions or
			// scale_check is a named session, not a pool: the lifecycle
			// mark never applies to it.
			name:  "named-session agent is neither pool-routed nor independent",
			agent: config.Agent{Name: "architect", MaxActiveSessions: &one},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			binding := GraphRouteBindingForAgent(tt.agent)
			if got := binding.MetadataOnly; got != tt.wantMetadataOnly {
				t.Errorf("MetadataOnly = %v, want %v", got, tt.wantMetadataOnly)
			}
			if got := binding.IndependentSteps; got != tt.wantIndependent {
				t.Errorf("IndependentSteps = %v, want %v", got, tt.wantIndependent)
			}
			if binding.QualifiedName == "" {
				t.Errorf("QualifiedName = %q, want the routed-to identity", binding.QualifiedName)
			}
		})
	}
}

func TestApplyGraphRouting_OneShotPoolLeavesExecutableStepsIndependent(t *testing.T) {
	zero := 0
	two := 2
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{
				Name:              "worker",
				Lifecycle:         config.AgentLifecycleOneShot,
				MinActiveSessions: &zero,
				MaxActiveSessions: &two,
			},
			{Name: "control-dispatcher"},
		},
	}
	recipe := &formula.Recipe{
		Name: "demo",
		Steps: []formula.RecipeStep{
			{
				ID:     "demo.root",
				IsRoot: true,
				Metadata: map[string]string{
					beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
					beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
				},
			},
			// No continuation group is seeded here on purpose. Under #6360 a
			// formula-declared group is propagated (or refused loudly at the leaf),
			// never silently dropped, so independence for a one-shot step means
			// "the step declared nothing and nothing was manufactured".
			{
				ID:       "demo.work",
				Title:    "Work independently",
				Metadata: map[string]string{},
			},
		},
	}

	if err := ApplyGraphRouting(recipe, &cfg.Agents[0], "worker", nil, "", "", "", "", beadstest.Sessions(beads.NewMemStore()), cfg.Workspace.Name, cfg, Deps{Resolver: testAgentResolver{}}); err != nil {
		t.Fatalf("ApplyGraphRouting: %v", err)
	}

	work := recipe.Steps[1]
	if got := work.Metadata[beadmeta.RoutedToMetadataKey]; got != "worker" {
		t.Fatalf("gc.routed_to = %q, want worker", got)
	}
	if got := work.Metadata[beadmeta.ContinuationGroupMetadataKey]; got != "" {
		t.Errorf("gc.continuation_group = %q, want unset for independent one-shot step", got)
	}
	if got := work.Metadata[beadmeta.SessionAffinityMetadataKey]; got != "" {
		t.Errorf("gc.session_affinity = %q, want unset for independent one-shot step", got)
	}
	if work.Assignee != "" {
		t.Errorf("Assignee = %q, want empty so any fresh pool slot can claim the step", work.Assignee)
	}
}

func TestApplyGraphRouting_PersistentPoolPreservesDeclaredContinuationGroup(t *testing.T) {
	zero := 0
	two := 2
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{
				Name:              "worker",
				MinActiveSessions: &zero,
				MaxActiveSessions: &two,
			},
			{Name: "control-dispatcher"},
		},
	}
	recipe := &formula.Recipe{
		Name: "demo",
		Steps: []formula.RecipeStep{
			{
				ID:     "demo.root",
				IsRoot: true,
				Metadata: map[string]string{
					beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
					beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
				},
			},
			{
				ID:    "demo.work",
				Title: "Work in one session",
				Metadata: map[string]string{
					beadmeta.ContinuationGroupMetadataKey: "declared-group",
				},
			},
		},
	}

	if err := ApplyGraphRouting(recipe, &cfg.Agents[0], "worker", nil, "", "", "", "", beadstest.Sessions(beads.NewMemStore()), cfg.Workspace.Name, cfg, Deps{Resolver: testAgentResolver{}}); err != nil {
		t.Fatalf("ApplyGraphRouting: %v", err)
	}

	work := recipe.Steps[1]
	if got := work.Metadata[beadmeta.RoutedToMetadataKey]; got != "worker" {
		t.Fatalf("gc.routed_to = %q, want worker", got)
	}
	if got := work.Metadata[beadmeta.ContinuationGroupMetadataKey]; got != "declared-group" {
		t.Errorf("gc.continuation_group = %q, want the formula-declared declared-group preserved for a persistent pool", got)
	}
	if got := work.Metadata[beadmeta.SessionAffinityMetadataKey]; got != "require" {
		t.Errorf("gc.session_affinity = %q, want require alongside the declared continuation group", got)
	}
	if work.Assignee != "" {
		t.Errorf("Assignee = %q, want empty so the pool route stays metadata-only until a session claims it", work.Assignee)
	}
}

func TestDecorateGraphWorkflowRecipe_PerStepOneShotPoolTargetLeavesStepIndependent(t *testing.T) {
	zero := 0
	two := 2
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{
			{
				Name:              "worker",
				Lifecycle:         config.AgentLifecycleOneShot,
				MinActiveSessions: &zero,
				MaxActiveSessions: &two,
			},
			{Name: "control-dispatcher"},
		},
	}
	recipe := &formula.Recipe{
		Name: "demo",
		Steps: []formula.RecipeStep{
			{
				ID:     "demo.root",
				IsRoot: true,
				Metadata: map[string]string{
					beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
					beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
				},
			},
			// No continuation group is seeded here on purpose. Under #6360 a
			// formula-declared group is propagated (or refused loudly at the leaf),
			// never silently dropped, so independence for a one-shot step means
			// "the step declared nothing and nothing was manufactured".
			{
				ID:    "demo.work",
				Title: "Work independently",
				Metadata: map[string]string{
					beadmeta.RunTargetMetadataKey: "worker",
				},
			},
		},
	}

	if err := DecorateGraphWorkflowRecipeWithDefaultBinding(recipe, nil, "", "", "", "", GraphRouteBinding{}, beadstest.Sessions(beads.NewMemStore()), cfg.Workspace.Name, cfg, Deps{Resolver: testAgentResolver{}}); err != nil {
		t.Fatalf("DecorateGraphWorkflowRecipeWithDefaultBinding: %v", err)
	}

	work := recipe.Steps[1]
	if got := work.Metadata[beadmeta.RoutedToMetadataKey]; got != "worker" {
		t.Fatalf("gc.routed_to = %q, want worker", got)
	}
	if got := work.Metadata[beadmeta.ContinuationGroupMetadataKey]; got != "" {
		t.Errorf("gc.continuation_group = %q, want unset for per-step one-shot route", got)
	}
	if got := work.Metadata[beadmeta.SessionAffinityMetadataKey]; got != "" {
		t.Errorf("gc.session_affinity = %q, want unset for per-step one-shot route", got)
	}
}

// qualifiedOnlyAgentResolver models a resolver that only matches an agent
// by its full qualified identity (dir/name), never by bare Name alone. It
// ignores the rigContext argument entirely, unlike testAgentResolver which
// matches on bare Name regardless of rig. This isolates the order-dispatch
// a == nil branch's bare-name stripping in ApplyGraphRouting: that branch
// calls deps.Resolver.ResolveAgent(cfg, baseName, rigContext) with baseName
// already stripped of its rig prefix, so a resolver that requires the
// qualified string to appear in the name argument itself (rather than being
// reconstructed from name+rigContext) cannot find the agent.
type qualifiedOnlyAgentResolver struct{}

func (qualifiedOnlyAgentResolver) ResolveAgent(cfg *config.City, name, _ string) (config.Agent, bool) {
	for _, a := range cfg.Agents {
		if a.QualifiedName() == name {
			return a, true
		}
	}
	return config.Agent{}, false
}

func TestApplyGraphRouting_OrderDispatchNilAgent_RigScopedOneShot_IndependentSteps(t *testing.T) {
	zero := 0
	two := 2
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "rig1"}},
		Agents: []config.Agent{
			{
				Name:              "oneshot",
				Dir:               "rig1",
				Lifecycle:         config.AgentLifecycleOneShot,
				MinActiveSessions: &zero,
				MaxActiveSessions: &two,
			},
			{Name: "control-dispatcher"},
			{Name: "control-dispatcher", Dir: "rig1"},
		},
	}
	newRecipe := func() *formula.Recipe {
		return &formula.Recipe{
			Name: "demo",
			Steps: []formula.RecipeStep{
				{
					ID:     "demo.root",
					IsRoot: true,
					Metadata: map[string]string{
						beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
						beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
					},
				},
				// No continuation group is seeded here on purpose, matching
				// TestApplyGraphRouting_OneShotPoolLeavesExecutableStepsIndependent:
				// under #6360 a formula-declared group is propagated (or refused
				// loudly at the leaf), never silently dropped, so independence
				// for a one-shot step means "the step declared nothing and
				// nothing was manufactured".
				{
					ID:       "demo.work",
					Title:    "Work independently",
					Metadata: map[string]string{},
				},
			},
		}
	}
	assertIndependent := func(t *testing.T, recipe *formula.Recipe) {
		t.Helper()
		work := recipe.Steps[1]
		// gc.routed_to is the proof that resolution succeeded: pre-fix the
		// qualified-only resolver misses and ApplyGraphRouting returns before
		// stamping anything.
		if got := work.Metadata[beadmeta.RoutedToMetadataKey]; got != "rig1/oneshot" {
			t.Fatalf("gc.routed_to = %q, want rig1/oneshot", got)
		}
		if got := work.Metadata[beadmeta.ContinuationGroupMetadataKey]; got != "" {
			t.Errorf("gc.continuation_group = %q, want unset for independent rig-scoped one-shot step", got)
		}
		if got := work.Metadata[beadmeta.SessionAffinityMetadataKey]; got != "" {
			t.Errorf("gc.session_affinity = %q, want unset for independent rig-scoped one-shot step", got)
		}
	}

	t.Run("testAgentResolver (matches bare name too)", func(t *testing.T) {
		recipe := newRecipe()
		if err := ApplyGraphRouting(recipe, nil, "rig1/oneshot", nil, "", "", "", "", beadstest.Sessions(beads.NewMemStore()), cfg.Workspace.Name, cfg, Deps{Resolver: testAgentResolver{}}); err != nil {
			t.Fatalf("ApplyGraphRouting: %v", err)
		}
		assertIndependent(t, recipe)
	})

	t.Run("qualifiedOnlyAgentResolver (rig-scoped only)", func(t *testing.T) {
		recipe := newRecipe()
		if err := ApplyGraphRouting(recipe, nil, "rig1/oneshot", nil, "", "", "", "", beadstest.Sessions(beads.NewMemStore()), cfg.Workspace.Name, cfg, Deps{Resolver: qualifiedOnlyAgentResolver{}}); err != nil {
			t.Fatalf("ApplyGraphRouting: %v", err)
		}
		assertIndependent(t, recipe)
	})
}

func TestApplyGraphRouteBinding_SingleSession_NoAffinityKeys(t *testing.T) {
	step := &formula.RecipeStep{
		Metadata: map[string]string{},
	}
	binding := GraphRouteBinding{
		QualifiedName: "gascity/architect",
		SessionName:   "gascity--architect",
		MetadataOnly:  false,
	}
	if err := ApplyGraphRouteBinding(step, binding); err != nil {
		t.Fatalf("ApplyGraphRouteBinding: unexpected error: %v", err)
	}

	if got := step.Metadata["gc.continuation_group"]; got != "" {
		t.Errorf("gc.continuation_group = %q, want empty for single-session step", got)
	}
	if got := step.Metadata["gc.session_affinity"]; got != "" {
		t.Errorf("gc.session_affinity = %q, want empty for single-session step", got)
	}
}

func TestApplyGraphRouteBinding_PoolRouted_DoesNotSetSessionName(t *testing.T) {
	step := &formula.RecipeStep{
		Metadata: map[string]string{
			"gc.session_name": "stale-session",
			"gc.session_id":   "stale-id",
		},
	}
	binding := GraphRouteBinding{
		QualifiedName: "gascity/polecat",
		MetadataOnly:  true,
	}
	if err := ApplyGraphRouteBinding(step, binding); err != nil {
		t.Fatalf("ApplyGraphRouteBinding: unexpected error: %v", err)
	}

	if got := step.Metadata["gc.session_name"]; got != "" {
		t.Errorf("gc.session_name = %q, want cleared for pool step", got)
	}
	if got := step.Metadata["gc.session_id"]; got != "" {
		t.Errorf("gc.session_id = %q, want cleared for pool step", got)
	}
}

func TestGraphWorkflowRouteVarsResolvesDefaultReferencingProvidedVar(t *testing.T) {
	dflt := "{{binding_prefix}}reviewer"
	r := &formula.Recipe{Vars: map[string]*formula.VarDef{"review_target": {Default: &dflt}}}
	got := GraphWorkflowRouteVars(r, map[string]string{"binding_prefix": "ops."})
	if got["review_target"] != "ops.reviewer" {
		t.Fatalf("review_target = %q, want ops.reviewer", got["review_target"])
	}
	if got := GraphWorkflowRouteVars(nil, map[string]string{"x": "1"}); got["x"] != "1" {
		t.Fatalf("GraphWorkflowRouteVars(nil) = %v, want copy of provided", got)
	}
}

// TestApplyGraphRouteBinding_IndependentStepsErrorPointsAtBothWaysOut pins the
// operator-facing half of the one-shot refusal (ga-sj2h8f.1, architect ruling,
// exit contract (b)): besides the step, the group and the lifecycle, which
// TestApplyGraphRouteBinding_IndependentSteps pins, the message points at both
// ways out -- a long-lived agent, and for a shared drain the separate context,
// spelled the way a formula writes it (context="separate"). Added by the reviewer
// of ga-8tc9px8a; the production text is unchanged.
func TestApplyGraphRouteBinding_IndependentStepsErrorPointsAtBothWaysOut(t *testing.T) {
	step := &formula.RecipeStep{ID: "wf.pooled-step", Metadata: map[string]string{}}
	err := ApplyGraphRouteBinding(step, GraphRouteBinding{
		QualifiedName:     "gascity/polecat",
		MetadataOnly:      true,
		ContinuationGroup: "drain:ga-control1",
		IndependentSteps:  true,
	})
	if err == nil {
		t.Fatalf("ApplyGraphRouteBinding: want error, got nil")
	}
	for _, want := range []string{
		"long-lived agent",
		`context="` + beadmeta.DrainContextSeparate + `"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not point at the way out %q", err.Error(), want)
		}
	}
}
