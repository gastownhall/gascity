package formula

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/session"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/testfixtures/reviewworkflows"
)

func TestCompileSimpleFormula(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "pancakes"
description = "Make pancakes"
version = 1

[[steps]]
id = "dry"
title = "Mix dry ingredients"
type = "task"

[[steps]]
id = "wet"
title = "Mix wet ingredients"
type = "task"

[[steps]]
id = "cook"
title = "Cook pancakes"
needs = ["dry", "wet"]
`
	if err := os.WriteFile(filepath.Join(dir, "pancakes.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "pancakes", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	if recipe.Name != "pancakes" {
		t.Errorf("Name = %q, want %q", recipe.Name, "pancakes")
	}

	// Root + 3 steps = 4 total
	if len(recipe.Steps) != 4 {
		t.Errorf("len(Steps) = %d, want 4", len(recipe.Steps))
	}

	// Root should be first and marked
	if !recipe.Steps[0].IsRoot {
		t.Error("Steps[0] should be root")
	}
	if recipe.Steps[0].ID != "pancakes" {
		t.Errorf("root ID = %q, want %q", recipe.Steps[0].ID, "pancakes")
	}
	if recipe.RootStep().Type != "molecule" {
		t.Errorf("root Type = %q, want %q", recipe.RootStep().Type, "molecule")
	}

	// Check step IDs are namespaced
	if recipe.Steps[1].ID != "pancakes.dry" {
		t.Errorf("step 1 ID = %q, want %q", recipe.Steps[1].ID, "pancakes.dry")
	}

	// Check deps include the needs -> blocks edge
	foundNeedsDep := false
	for _, dep := range recipe.Deps {
		if dep.StepID == "pancakes.cook" && dep.DependsOnID == "pancakes.dry" && dep.Type == "blocks" {
			foundNeedsDep = true
		}
	}
	if !foundNeedsDep {
		t.Error("missing blocks dependency from cook -> dry")
	}
}

func TestCompileWithVarsAndConditions(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "conditional"
version = 1

[vars.mode]
description = "Execution mode"
default = "fast"

[[steps]]
id = "always"
title = "Always runs"

[[steps]]
id = "slow-only"
title = "Only in slow mode"
condition = "{{mode}} == slow"
`
	if err := os.WriteFile(filepath.Join(dir, "conditional.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// With default vars (mode=fast), slow-only should be filtered out
	recipe, err := Compile(context.Background(), "conditional", []string{dir}, map[string]string{})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	// Root + always = 2 (slow-only filtered out by condition)
	if len(recipe.Steps) != 2 {
		t.Errorf("len(Steps) = %d, want 2 (slow-only filtered)", len(recipe.Steps))
	}

	// With mode=slow, both should be present
	recipe2, err := Compile(context.Background(), "conditional", []string{dir}, map[string]string{"mode": "slow"})
	if err != nil {
		t.Fatalf("Compile with mode=slow: %v", err)
	}

	if len(recipe2.Steps) != 3 {
		t.Errorf("len(Steps) = %d, want 3 (all included)", len(recipe2.Steps))
	}
}

func TestCompileWithoutRuntimeVarValidationReportsMissingCompileTimeRangeVar(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "range-demo"
version = 1

[vars.n]
description = "Loop count"
required = true

[[steps]]
id = "loop"
title = "Loop"

[steps.loop]
range = "1..{n}"

[[steps.loop.body]]
id = "work"
title = "Work {i}"
`
	if err := os.WriteFile(filepath.Join(dir, "range-demo.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := CompileWithoutRuntimeVarValidation(context.Background(), "range-demo", []string{dir}, nil)
	if err == nil {
		t.Fatal("CompileWithoutRuntimeVarValidation should reject missing compile-time range var")
	}
	if !strings.Contains(err.Error(), `variable "n" is required`) {
		t.Fatalf("error = %v, want required n", err)
	}

	recipe, err := CompileWithoutRuntimeVarValidation(context.Background(), "range-demo", []string{dir}, map[string]string{"n": "2"})
	if err != nil {
		t.Fatalf("CompileWithoutRuntimeVarValidation with n: %v", err)
	}
	if len(recipe.Steps) != 3 {
		t.Fatalf("len(recipe.Steps) = %d, want root plus two loop iterations", len(recipe.Steps))
	}
}

func TestCompileWithoutRuntimeVarValidationValidatesCompileTimeRangeVarDefs(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "range-demo"
version = 1

[vars.n]
description = "Loop count"
default = "2"
enum = ["1", "2", "3"]

[[steps]]
id = "loop"
title = "Loop"

[steps.loop]
range = "1..{n}"

[[steps.loop.body]]
id = "work"
title = "Work {i}"
`
	if err := os.WriteFile(filepath.Join(dir, "range-demo.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := CompileWithoutRuntimeVarValidation(context.Background(), "range-demo", []string{dir}, nil)
	if err != nil {
		t.Fatalf("CompileWithoutRuntimeVarValidation with default n: %v", err)
	}
	if len(recipe.Steps) != 3 {
		t.Fatalf("len(recipe.Steps) = %d, want root plus two loop iterations", len(recipe.Steps))
	}

	_, err = CompileWithoutRuntimeVarValidation(context.Background(), "range-demo", []string{dir}, map[string]string{"n": "4"})
	if err == nil {
		t.Fatal("CompileWithoutRuntimeVarValidation should reject invalid compile-time range var")
	}
	if !strings.Contains(err.Error(), `variable "n": value "4" not in allowed values`) {
		t.Fatalf("error = %v, want enum validation for n", err)
	}
}

func TestCompileWithoutRuntimeVarValidationReportsMissingCompileTimeConditionVar(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "condition-demo"
version = 1

[vars.mode]
description = "Build mode"
required = true

[[steps]]
id = "always"
title = "Always"

[[steps]]
id = "slow"
title = "Slow path"
condition = "{{mode}} == slow"
`
	if err := os.WriteFile(filepath.Join(dir, "condition-demo.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := CompileWithoutRuntimeVarValidation(context.Background(), "condition-demo", []string{dir}, nil)
	if err == nil {
		t.Fatal("CompileWithoutRuntimeVarValidation should reject missing compile-time condition var")
	}
	if !strings.Contains(err.Error(), `variable "mode" is required`) {
		t.Fatalf("error = %v, want required mode", err)
	}

	recipe, err := CompileWithoutRuntimeVarValidation(context.Background(), "condition-demo", []string{dir}, map[string]string{"mode": "slow"})
	if err != nil {
		t.Fatalf("CompileWithoutRuntimeVarValidation with mode: %v", err)
	}
	if len(recipe.Steps) != 3 {
		t.Fatalf("len(recipe.Steps) = %d, want root plus two included steps", len(recipe.Steps))
	}
}

func TestCompileNilVarsAppliesDefaults(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "nil-vars"
version = 1

[vars.env]
description = "Target environment"
default = "dev"

[[steps]]
id = "always"
title = "Always runs"

[[steps]]
id = "staging-only"
title = "Only in staging"
condition = "{{env}} == staging"

[[steps]]
id = "dev-only"
title = "Only in dev"
condition = "{{env}} == dev"
`
	if err := os.WriteFile(filepath.Join(dir, "nil-vars.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// With nil vars, formula defaults (env=dev) should still drive condition filtering
	recipe, err := Compile(context.Background(), "nil-vars", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile with nil vars: %v", err)
	}

	// Root + always + dev-only = 3 (staging-only filtered out by default env=dev)
	if len(recipe.Steps) != 3 {
		t.Errorf("len(Steps) = %d, want 3 (staging-only filtered by default vars)", len(recipe.Steps))
	}

	// Verify the right steps survived
	foundAlways := false
	foundDevOnly := false
	for _, step := range recipe.Steps {
		switch step.ID {
		case "nil-vars.always":
			foundAlways = true
		case "nil-vars.dev-only":
			foundDevOnly = true
		case "nil-vars.staging-only":
			t.Error("staging-only step should be filtered when env defaults to dev")
		}
	}
	if !foundAlways {
		t.Error("always step missing from result")
	}
	if !foundDevOnly {
		t.Error("dev-only step missing from result")
	}
}

func TestCompileWithChildren(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "nested"
version = 1

[[steps]]
id = "parent"
title = "Parent step"

[[steps.children]]
id = "child-a"
title = "Child A"

[[steps.children]]
id = "child-b"
title = "Child B"
needs = ["child-a"]
`
	if err := os.WriteFile(filepath.Join(dir, "nested.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "nested", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	// Root + parent (promoted to epic) + child-a + child-b = 4
	if len(recipe.Steps) != 4 {
		t.Errorf("len(Steps) = %d, want 4", len(recipe.Steps))
	}

	// Parent should be promoted to epic
	parentStep := recipe.StepByID("nested.parent")
	if parentStep == nil {
		t.Fatal("parent step not found")
	}
	if parentStep.Type != "epic" {
		t.Errorf("parent.Type = %q, want %q", parentStep.Type, "epic")
	}

	// Child IDs should be nested
	childA := recipe.StepByID("nested.parent.child-a")
	if childA == nil {
		t.Fatal("child-a not found at nested.parent.child-a")
	}
}

func TestCompileNotFound(t *testing.T) {
	_, err := Compile(context.Background(), "nonexistent", nil, nil)
	if err == nil {
		t.Fatal("expected error for nonexistent formula")
	}
}

func TestCompileVaporPhase(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "patrol"
version = 1
phase = "vapor"

[[steps]]
id = "scan"
title = "Scan"
`
	if err := os.WriteFile(filepath.Join(dir, "patrol.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "patrol", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	if recipe.Phase != "vapor" {
		t.Errorf("Phase = %q, want %q", recipe.Phase, "vapor")
	}
	if !recipe.RootOnly {
		t.Error("vapor formula should be RootOnly by default")
	}
	if recipe.RootStep().Type != "task" {
		t.Errorf("root Type = %q, want %q", recipe.RootStep().Type, "task")
	}
	if got := recipe.RootStep().Metadata["gc.kind"]; got != "wisp" {
		t.Errorf("root gc.kind = %q, want wisp", got)
	}
}

func TestCompileStepLessFormulaUsesRunnableWispRoot(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "router"
description = "Route pending work"
version = 1
`
	if err := os.WriteFile(filepath.Join(dir, "router.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "router", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	if len(recipe.Steps) != 1 {
		t.Fatalf("len(Steps) = %d, want root only", len(recipe.Steps))
	}
	if !recipe.RootOnly {
		t.Fatal("step-less formula should be RootOnly")
	}
	if recipe.RootStep().Type != "task" {
		t.Fatalf("root Type = %q, want task", recipe.RootStep().Type)
	}
	if got := recipe.RootStep().Metadata["gc.kind"]; got != "wisp" {
		t.Fatalf("root gc.kind = %q, want wisp", got)
	}
}

// TestCompileExtendsPhasePour regresses the merge bug where the 'extends'
// resolver dropped Phase and Pour from the merged formula, silently coercing
// vapor formulas to persistent and pour formulas back to root-only.
func TestCompileExtendsPhasePour(t *testing.T) {
	cases := []struct {
		name         string
		parent       string
		child        string
		wantPhase    string
		wantPour     bool
		wantRootOnly bool
	}{
		{
			name: "parent_sets_phase_child_inherits",
			parent: `
formula = "base"
version = 1
phase = "vapor"

[[steps]]
id = "scan"
title = "Scan"
`,
			child: `
formula = "derived"
version = 1
extends = ["base"]
`,
			wantPhase:    "vapor",
			wantPour:     false,
			wantRootOnly: true,
		},
		{
			name: "child_sets_phase_overrides_parent",
			parent: `
formula = "base"
version = 1
phase = "liquid"

[[steps]]
id = "scan"
title = "Scan"
`,
			child: `
formula = "derived"
version = 1
extends = ["base"]
phase = "vapor"
`,
			wantPhase:    "vapor",
			wantPour:     false,
			wantRootOnly: true,
		},
		{
			name: "parent_sets_pour_child_inherits",
			parent: `
formula = "base"
version = 1
pour = true

[[steps]]
id = "scan"
title = "Scan"
`,
			child: `
formula = "derived"
version = 1
extends = ["base"]
`,
			wantPhase:    "",
			wantPour:     true,
			wantRootOnly: false,
		},
		{
			name: "parent_sets_both_child_inherits",
			parent: `
formula = "base"
version = 1
phase = "vapor"
pour = true

[[steps]]
id = "scan"
title = "Scan"
`,
			child: `
formula = "derived"
version = 1
extends = ["base"]
`,
			wantPhase: "vapor",
			wantPour:  true,
			// RootOnly is gated on !Pour && Phase=="vapor"; Pour=true overrides.
			wantRootOnly: false,
		},
		{
			// Guards against a future refactor that stops seeding merged
			// from the child: without seeding, a child-only Pour=true would
			// be dropped because the parent loop only propagates true values.
			name: "child_sets_pour_parent_unset",
			parent: `
formula = "base"
version = 1

[[steps]]
id = "scan"
title = "Scan"
`,
			child: `
formula = "derived"
version = 1
extends = ["base"]
pour = true
`,
			wantPhase:    "",
			wantPour:     true,
			wantRootOnly: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "base.toml"), []byte(tc.parent), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "derived.toml"), []byte(tc.child), 0o644); err != nil {
				t.Fatal(err)
			}

			recipe, err := Compile(context.Background(), "derived", []string{dir}, nil)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}

			if recipe.Phase != tc.wantPhase {
				t.Errorf("Phase = %q, want %q", recipe.Phase, tc.wantPhase)
			}
			if recipe.Pour != tc.wantPour {
				t.Errorf("Pour = %v, want %v", recipe.Pour, tc.wantPour)
			}
			if recipe.RootOnly != tc.wantRootOnly {
				t.Errorf("RootOnly = %v, want %v", recipe.RootOnly, tc.wantRootOnly)
			}
		})
	}
}

// TestCompileExtendsMultiParentPhaseFirstWins verifies that when multiple
// parents declare Phase, the first non-empty parent wins — matching the
// inheritance semantics already used for Vars and Contract.
func TestCompileExtendsMultiParentPhaseFirstWins(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"parentA.toml": `
formula = "parentA"
version = 1
phase = "vapor"

[[steps]]
id = "a"
title = "A"
`,
		"parentB.toml": `
formula = "parentB"
version = 1
phase = "liquid"

[[steps]]
id = "b"
title = "B"
`,
		"child.toml": `
formula = "child"
version = 1
extends = ["parentA", "parentB"]
`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	recipe, err := Compile(context.Background(), "child", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	if recipe.Phase != "vapor" {
		t.Errorf("Phase = %q, want %q (first non-empty parent wins)", recipe.Phase, "vapor")
	}
}

// TestCompileExtendsMultiParentPourAnyParentWins verifies OR semantics for
// Pour across multiple parents — unlike Phase (first-non-empty-wins), any
// parent declaring pour=true promotes the merged formula regardless of
// parent order. Pins the Phase-vs-Pour semantic asymmetry so future
// refactors don't silently align them.
func TestCompileExtendsMultiParentPourAnyParentWins(t *testing.T) {
	cases := []struct {
		name    string
		extends string
	}{
		{name: "pour_first", extends: `["pourParent", "plainParent"]`},
		{name: "pour_second", extends: `["plainParent", "pourParent"]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{
				"pourParent.toml": `
formula = "pourParent"
version = 1
pour = true

[[steps]]
id = "a"
title = "A"
`,
				"plainParent.toml": `
formula = "plainParent"
version = 1

[[steps]]
id = "b"
title = "B"
`,
				"child.toml": `
formula = "child"
version = 1
extends = ` + tc.extends + `
`,
			}
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			recipe, err := Compile(context.Background(), "child", []string{dir}, nil)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			if !recipe.Pour {
				t.Errorf("Pour = false, want true (any parent with pour=true promotes)")
			}
		})
	}
}

func TestCompileCheckSyntaxWithoutRequirementFailsClosed(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	formulaContent := `
formula = "ralph-demo"
version = 1

[[steps]]
id = "design"
title = "Design"

[[steps]]
id = "implement"
title = "Implement"
needs = ["design"]

[steps.check]
max_attempts = 2

[steps.check.check]
mode = "exec"
path = ".gascity/checks/widget.sh"
timeout = "30s"
`
	if err := os.WriteFile(filepath.Join(dir, "ralph-demo.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Compile(context.Background(), "ralph-demo", []string{dir}, nil)
	if err == nil {
		t.Fatal("Compile succeeded, want explicit compiler requirement error")
	}
	requireErrorContains(t, err, "graph-only constructs")
	requireErrorContains(t, err, `[requires] formula_compiler = ">=2.0.0"`)
}

// TestCompileInputLifecycleStampsWorkflowRoot pins the compiled shape of an
// input_lifecycle declaration (#8870): the workflow root carries
// gc.input_lifecycle (graph or external) beside its contract stamp, non-root
// steps receive no compiler-generated lifecycle stamp, and the ">=2.1.0"
// requirement the declaration needs is satisfiable by this host.
func TestCompileInputLifecycleStampsWorkflowRoot(t *testing.T) {
	enableV2ForTest(t)
	for _, tc := range []struct {
		name      string
		declared  string
		wantStamp string
	}{
		{name: "graph", declared: "graph", wantStamp: beadmeta.InputLifecycleGraph},
		{name: "external", declared: "external", wantStamp: beadmeta.InputLifecycleExternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			formulaContent := fmt.Sprintf(`
formula = "settle-notice"
input_lifecycle = %q

[requires]
formula_compiler = ">=2.1.0"

[[steps]]
id = "settle"
title = "Settle the source work"

[[steps]]
id = "notice"
title = "Send the completion notice"
needs = ["settle"]
`, tc.declared)
			if err := os.WriteFile(filepath.Join(dir, "settle-notice.toml"), []byte(formulaContent), 0o644); err != nil {
				t.Fatal(err)
			}
			recipe, err := Compile(context.Background(), "settle-notice", []string{dir}, nil)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			root := recipe.RootStep()
			if root == nil {
				t.Fatal("root step missing")
			}
			if got := root.Metadata[beadmeta.InputLifecycleMetadataKey]; got != tc.wantStamp {
				t.Fatalf("root %s = %q, want %q", beadmeta.InputLifecycleMetadataKey, got, tc.wantStamp)
			}
			if got := root.Metadata["gc.kind"]; got != "workflow" {
				t.Fatalf("root gc.kind = %q, want workflow", got)
			}
			for _, step := range recipe.Steps {
				if step.IsRoot {
					continue
				}
				if got, ok := step.Metadata[beadmeta.InputLifecycleMetadataKey]; ok {
					t.Fatalf("non-root step %s carries compiler-stamped %s = %q; lifecycle is root-only",
						step.ID, beadmeta.InputLifecycleMetadataKey, got)
				}
			}
		})
	}
}

// TestCompileInputLifecycleRequiresLifecycleCapableCompiler pins the
// declaration's capability floor: an input_lifecycle formula must declare
// graph-capable requirements that exclude compiler capability 2.0.0 — no
// requirement, ">=2.0.0", or the deprecated contract alone all fail with a
// named declaration error, because a 2.0.0 compiler silently ignores the
// top-level key and reproduces the tail-loss bug (#8870).
func TestCompileInputLifecycleRequiresLifecycleCapableCompiler(t *testing.T) {
	enableV2ForTest(t)
	for _, tc := range []struct {
		name     string
		requires string
		contract string
	}{
		{name: "no requirement"},
		{name: "graph floor only", requires: ">=2.0.0"},
		{name: "deprecated contract only", contract: "graph.v2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			formulaContent := `
formula = "settle-notice"
input_lifecycle = "graph"
`
			if tc.requires != "" {
				formulaContent += "\n[requires]\nformula_compiler = \"" + tc.requires + "\"\n"
			}
			if tc.contract != "" {
				formulaContent += "\ncontract = \"" + tc.contract + "\"\n"
			}
			formulaContent += `
[[steps]]
id = "settle"
title = "Settle the source work"
`
			if err := os.WriteFile(filepath.Join(dir, "settle-notice.toml"), []byte(formulaContent), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Compile(context.Background(), "settle-notice", []string{dir}, nil)
			if err == nil {
				t.Fatal("Compile succeeded, want input_lifecycle declaration error")
			}
			requireErrorContains(t, err, "input_lifecycle")
			requireErrorContains(t, err, ">=2.1.0")
		})
	}
}

// TestCompileInputLifecycleRejectedWithV2Disabled keeps the host switch in
// the declaration's blast radius: with [daemon] formula_v2 disabled the host
// capability is 1.0.0 and the declaration's requirement fails before
// materialization.
func TestCompileInputLifecycleRejectedWithV2Disabled(t *testing.T) {
	enableV2ForTest(t)
	dir := t.TempDir()
	formulaContent := `
formula = "settle-notice"
input_lifecycle = "graph"

[requires]
formula_compiler = ">=2.1.0"

[[steps]]
id = "settle"
title = "Settle the source work"
`
	if err := os.WriteFile(filepath.Join(dir, "settle-notice.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	prev := IsFormulaV2Enabled()
	SetFormulaV2Enabled(false)
	defer SetFormulaV2Enabled(prev)

	_, err := Compile(context.Background(), "settle-notice", []string{dir}, nil)
	if err == nil {
		t.Fatal("Compile succeeded, want unsatisfied compiler requirement")
	}
	requireErrorContains(t, err, "formula.compiler_requirement_unsatisfied")
	requireErrorContains(t, err, "[daemon] formula_v2 is disabled")
}

func TestCompileCheckSyntaxWithGraphContractMarksWorkflowRoot(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	formulaContent := `
formula = "ralph-demo"
version = 1
contract = "graph.v2"

[[steps]]
id = "design"
title = "Design"

[[steps]]
id = "implement"
title = "Implement"
needs = ["design"]

[steps.check]
max_attempts = 2

[steps.check.check]
mode = "exec"
path = ".gascity/checks/widget.sh"
timeout = "30s"
`
	if err := os.WriteFile(filepath.Join(dir, "ralph-demo.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "ralph-demo", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	root := recipe.RootStep()
	if root == nil {
		t.Fatal("root step missing")
	}
	if got := root.Metadata["gc.kind"]; got != "workflow" {
		t.Fatalf("root gc.kind = %q, want workflow", got)
	}
	if got := root.Metadata["gc.formula_contract"]; got != "graph.v2" {
		t.Fatalf("root gc.formula_contract = %q, want graph.v2", got)
	}
	if got := root.Metadata["gc.formula_name"]; got != "ralph-demo" {
		t.Fatalf("root gc.formula_name = %q, want ralph-demo (canonical run-recipe identity for city_events.formula / \"Run of <formula>\")", got)
	}
	if root.Type != "task" {
		t.Fatalf("root type = %q, want task", root.Type)
	}

	assertHasDep := func(stepID, dependsOnID, depType string) {
		t.Helper()
		for _, dep := range recipe.Deps {
			if dep.StepID == stepID && dep.DependsOnID == dependsOnID && dep.Type == depType {
				return
			}
		}
		t.Fatalf("missing dep %s --%s--> %s", stepID, depType, dependsOnID)
	}
	assertLacksDep := func(stepID, dependsOnID, depType string) {
		t.Helper()
		for _, dep := range recipe.Deps {
			if dep.StepID == stepID && dep.DependsOnID == dependsOnID && dep.Type == depType {
				t.Fatalf("unexpected dep %s --%s--> %s", stepID, depType, dependsOnID)
			}
		}
	}

	if finalizer := recipe.StepByID("ralph-demo.workflow-finalize"); finalizer == nil {
		t.Fatal("missing workflow finalizer")
	}

	// The root reaches its finalizer through an informational edge, never a
	// blocking one: the finalizer is what closes the root (ga-a6zy9).
	assertHasDep("ralph-demo", "ralph-demo.workflow-finalize", "tracks")
	assertLacksDep("ralph-demo", "ralph-demo.workflow-finalize", "blocks")
	assertLacksDep("ralph-demo", "ralph-demo.design", "blocks")
	assertLacksDep("ralph-demo", "ralph-demo.implement", "blocks")
	assertLacksDep("ralph-demo", "ralph-demo.implement.run.1", "blocks")
	assertLacksDep("ralph-demo", "ralph-demo.implement.check.1", "blocks")
}

func TestCompileExpansionFormulaSubstitutesTimeoutsFromFile(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	formulaContent := `
formula = "exp-timeout"
version = 1
type = "expansion"

[requires]
formula_compiler = ">=2.0.0"

[vars.step_timeout]
default = "10m"

[vars.check_timeout]
default = "30s"

[[template]]
id = "{target}.check"
title = "Check"
timeout = "{step_timeout}"

[template.check]
max_attempts = 1

[template.check.check]
mode = "exec"
path = "checks/pass.sh"
timeout = "{check_timeout}"
`
	if err := os.WriteFile(filepath.Join(dir, "exp-timeout.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "exp-timeout", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	for _, step := range recipe.Steps {
		if step.Metadata["gc.kind"] != "ralph" {
			continue
		}
		if got := step.Metadata["gc.step_timeout"]; got != "10m" {
			t.Fatalf("gc.step_timeout = %q, want 10m", got)
		}
		if got := step.Metadata["gc.check_timeout"]; got != "30s" {
			t.Fatalf("gc.check_timeout = %q, want 30s", got)
		}
		return
	}
	t.Fatal("ralph control step not found")
}

func TestCompileExpansionFormulaAllowsUnresolvedTimeoutVars(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	formulaContent := `
formula = "exp-timeout"
version = 1
type = "expansion"

[requires]
formula_compiler = ">=2.0.0"

[[template]]
id = "{target}.check"
title = "Check"
timeout = "{step_timeout}"

[template.check]
max_attempts = 1

[template.check.check]
mode = "exec"
path = "checks/pass.sh"
timeout = "{check_timeout}"
`
	if err := os.WriteFile(filepath.Join(dir, "exp-timeout.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, vars := range []map[string]string{nil, {}} {
		recipe, err := Compile(context.Background(), "exp-timeout", []string{dir}, vars)
		if err != nil {
			t.Fatalf("Compile with vars %#v: %v", vars, err)
		}
		found := false
		for _, step := range recipe.Steps {
			if step.Metadata["gc.kind"] != "ralph" {
				continue
			}
			found = true
			if got := step.Metadata["gc.step_timeout"]; got != "{step_timeout}" {
				t.Fatalf("gc.step_timeout = %q, want unresolved placeholder", got)
			}
			if got := step.Metadata["gc.check_timeout"]; got != "{check_timeout}" {
				t.Fatalf("gc.check_timeout = %q, want unresolved placeholder", got)
			}
		}
		if !found {
			t.Fatal("ralph control step not found")
		}
	}
}

func TestCompileVersion2UsesGraphWorkflowRootAndNoParentChild(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	formulaContent := `
formula = "graph-demo"
version = 2
contract = "graph.v2"

[[steps]]
id = "setup"
title = "Setup"

[[steps]]
id = "work"
title = "Work"
needs = ["setup"]
`
	if err := os.WriteFile(filepath.Join(dir, "graph-demo.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "graph-demo", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	root := recipe.RootStep()
	if root == nil {
		t.Fatal("root step missing")
	}
	if root.Type != "task" {
		t.Fatalf("root type = %q, want task", root.Type)
	}
	if got := root.Metadata["gc.kind"]; got != "workflow" {
		t.Fatalf("root gc.kind = %q, want workflow", got)
	}
	if got := root.Metadata["gc.formula_contract"]; got != "graph.v2" {
		t.Fatalf("root gc.formula_contract = %q, want graph.v2", got)
	}
	finalizer := recipe.StepByID("graph-demo.workflow-finalize")
	if finalizer == nil {
		t.Fatal("workflow-finalize step missing")
	}
	if got := finalizer.Metadata["gc.kind"]; got != "workflow-finalize" {
		t.Fatalf("workflow-finalize gc.kind = %q, want workflow-finalize", got)
	}

	for _, dep := range recipe.Deps {
		if dep.Type == "parent-child" {
			t.Fatalf("unexpected parent-child dep in v2 recipe: %+v", dep)
		}
	}

	foundBlocks := false
	foundRootFinalize := false
	for _, dep := range recipe.Deps {
		if dep.StepID == "graph-demo.work" && dep.DependsOnID == "graph-demo.setup" && dep.Type == "blocks" {
			foundBlocks = true
		}
		if dep.StepID == "graph-demo" && dep.DependsOnID == "graph-demo.workflow-finalize" {
			if dep.Type != "tracks" {
				t.Fatalf("root -> workflow-finalize dep type = %q, want tracks (the finalizer closes the root)", dep.Type)
			}
			foundRootFinalize = true
		}
	}
	if !foundBlocks {
		t.Fatal("missing work -> setup blocks dep")
	}
	if !foundRootFinalize {
		t.Fatal("missing root -> workflow-finalize tracks dep")
	}
}

func TestCompileLegacyFormulaRevisionDoesNotUseGraphWorkflow(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	formulaContent := `
formula = "legacy-revision"
version = 8

[[steps]]
id = "work"
title = "Work"
`
	if err := os.WriteFile(filepath.Join(dir, "legacy-revision.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "legacy-revision", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	root := recipe.RootStep()
	if root == nil {
		t.Fatal("root step missing")
	}
	if root.Type != "molecule" {
		t.Fatalf("root type = %q, want molecule", root.Type)
	}
	if got := root.Metadata["gc.formula_contract"]; got != "" {
		t.Fatalf("root gc.formula_contract = %q, want empty", got)
	}
}

func TestCompileScopedWorkCarriesScopeAndCleanupMetadata(t *testing.T) {
	enableV2ForTest(t)

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Clean(filepath.Join(cwd, "..", ".."))
	searchDir := filepath.Join(repoRoot, "internal", "bootstrap", "packs", "core", "formulas")

	recipe, err := Compile(context.Background(), "mol-scoped-work", []string{searchDir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	root := recipe.RootStep()
	if root == nil {
		t.Fatal("root step missing")
	}
	if got := root.Metadata["gc.formula_contract"]; got != "graph.v2" {
		t.Fatalf("root gc.formula_contract = %q, want graph.v2", got)
	}

	body := recipe.StepByID("mol-scoped-work.body")
	if body == nil {
		t.Fatal("body step missing")
	}
	if got := body.Metadata["gc.kind"]; got != "scope" {
		t.Fatalf("body gc.kind = %q, want scope", got)
	}
	if got := body.Metadata["gc.scope_name"]; got != "worktree" {
		t.Fatalf("body gc.scope_name = %q, want worktree", got)
	}

	cleanup := recipe.StepByID("mol-scoped-work.cleanup-worktree")
	if cleanup == nil {
		t.Fatal("cleanup step missing")
	}
	if got := cleanup.Metadata["gc.scope_role"]; got != "teardown" {
		t.Fatalf("cleanup gc.scope_role = %q, want teardown", got)
	}
	if got := cleanup.Metadata["gc.kind"]; got != "retry" {
		t.Fatalf("cleanup gc.kind = %q, want retry", got)
	}
	if got := cleanup.Metadata["gc.original_kind"]; got != "cleanup" {
		t.Fatalf("cleanup gc.original_kind = %q, want cleanup", got)
	}
	scopeCheck := recipe.StepByID("mol-scoped-work.implement-scope-check")
	if scopeCheck == nil {
		t.Fatal("implement scope-check step missing")
	}
	if got := scopeCheck.Metadata["gc.kind"]; got != "scope-check" {
		t.Fatalf("scope-check gc.kind = %q, want scope-check", got)
	}
	finalizer := recipe.StepByID("mol-scoped-work.workflow-finalize")
	if finalizer == nil {
		t.Fatal("workflow-finalize step missing")
	}
	if got := finalizer.Metadata["gc.kind"]; got != "workflow-finalize" {
		t.Fatalf("workflow-finalize gc.kind = %q, want workflow-finalize", got)
	}

	foundCleanupDep := false
	foundRootFinalize := false
	foundFinalizeBody := false
	for _, dep := range recipe.Deps {
		if dep.StepID == cleanup.ID && dep.DependsOnID == body.ID && dep.Type == "blocks" {
			foundCleanupDep = true
		}
		if dep.StepID == root.ID && dep.DependsOnID == finalizer.ID && dep.Type == "tracks" {
			foundRootFinalize = true
		}
		if dep.StepID == finalizer.ID && dep.DependsOnID == body.ID && dep.Type == "blocks" {
			foundFinalizeBody = true
		}
	}
	if !foundCleanupDep {
		t.Fatalf("missing cleanup -> body blocks dep")
	}
	if !foundRootFinalize {
		t.Fatalf("missing workflow root -> workflow-finalize tracks dep")
	}
	if !foundFinalizeBody {
		t.Fatalf("missing workflow-finalize -> body blocks dep")
	}

	indexByID := make(map[string]int, len(recipe.Steps))
	for i, step := range recipe.Steps {
		indexByID[step.ID] = i
	}
	assertBefore := func(first, second string) {
		t.Helper()
		if indexByID[first] >= indexByID[second] {
			t.Fatalf("step order %s (%d) should come before %s (%d)", first, indexByID[first], second, indexByID[second])
		}
	}

	assertBefore("mol-scoped-work.load-context", "mol-scoped-work.workspace-setup")
	assertBefore("mol-scoped-work.workspace-setup", "mol-scoped-work.workspace-setup-scope-check")
	assertBefore("mol-scoped-work.preflight-tests", "mol-scoped-work.preflight-tests-scope-check")
	assertBefore("mol-scoped-work.submit", "mol-scoped-work.submit-scope-check")
	// The body latches its members directly, not their scope-checks: a
	// scope-check closes the body, so a body blocked on one never converges
	// (ga-a6zy9). The body therefore sorts after its last member, and the
	// now-unreferenced trailing scope-check sorts before the finalizer that
	// waits on it.
	assertBefore("mol-scoped-work.submit", "mol-scoped-work.body")
	assertBefore("mol-scoped-work.body", "mol-scoped-work.cleanup-worktree")
	assertBefore("mol-scoped-work.cleanup-worktree", "mol-scoped-work.workflow-finalize")
	assertBefore("mol-scoped-work.submit-scope-check", "mol-scoped-work.workflow-finalize")

	// The teardown retry control must block on its own attempt.1, matching
	// the invariant in processRetryControl: a retry-manager is only ever
	// processed after its latest attempt has closed. Without this edge,
	// the control bead becomes ready as soon as the body scope closes,
	// and the dispatcher crash-loops with "latest attempt ... is open,
	// not closed (invariant violation)".
	cleanupAttempt := recipe.StepByID("mol-scoped-work.cleanup-worktree.attempt.1")
	if cleanupAttempt == nil {
		t.Fatal("cleanup-worktree.attempt.1 step missing")
	}
	foundAttemptDep := false
	for _, dep := range recipe.Deps {
		if dep.StepID == cleanup.ID && dep.DependsOnID == cleanupAttempt.ID && dep.Type == "blocks" {
			foundAttemptDep = true
			break
		}
	}
	if !foundAttemptDep {
		t.Fatalf("teardown retry %s missing blocks dep on its attempt %s", cleanup.ID, cleanupAttempt.ID)
	}
}

func TestCompileReviewQuorumCoreFormula(t *testing.T) {
	enableV2ForTest(t)

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Clean(filepath.Join(cwd, "..", ".."))
	searchDir := filepath.Join(repoRoot, "internal", "bootstrap", "packs", "core", "formulas")

	parser := NewParser(searchDir)
	parsed, err := parser.ParseFile(filepath.Join(searchDir, "mol-review-quorum.toml"))
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	var reviewerLanes []string
	for _, step := range parsed.Steps {
		if lane := step.Metadata["gc.review_quorum_lane"]; lane != "" {
			reviewerLanes = append(reviewerLanes, lane)
			if step.Retry == nil {
				t.Fatalf("%s missing retry spec", step.ID)
			}
			if step.Retry.MaxAttempts != 3 {
				t.Fatalf("%s retry max_attempts = %d, want 3", step.ID, step.Retry.MaxAttempts)
			}
			if step.Retry.OnExhausted != "soft_fail" {
				t.Fatalf("%s retry on_exhausted = %q, want soft_fail", step.ID, step.Retry.OnExhausted)
			}
			for _, required := range []string{
				"lane_id",
				"provider",
				"model",
				"verdict",
				"findings_count",
				"evidence",
				"usage",
				"read_only_enforcement",
				"mutations_delta",
				"failure_class",
				"failure_reason",
			} {
				if !strings.Contains(step.Description, required) {
					t.Fatalf("%s description missing structured output key %q", step.ID, required)
				}
			}
			for _, required := range []string{
				"Do not set `gc.failure_class`",
				"retry-control metadata",
			} {
				if !strings.Contains(step.Description, required) {
					t.Fatalf("%s description missing success metadata-boundary instruction %q", step.ID, required)
				}
			}
			if !strings.Contains(step.Description, "{{base_ref}}") {
				t.Fatalf("%s description missing base_ref prompt placeholder", step.ID)
			}
		}
	}
	if got, want := strings.Join(reviewerLanes, ","), "{{lane_one_id}},{{lane_two_id}}"; got != want {
		t.Fatalf("reviewer lanes = %q, want %q", got, want)
	}
	var synthesisPrompts int
	for _, step := range parsed.Steps {
		if step.Metadata["gc.review_quorum_role"] != "synthesis" {
			continue
		}
		synthesisPrompts++
		for _, required := range []string{
			"subject",
			"base_ref",
			"lanes",
			"verdict",
			"summary",
			"findings_count",
			"findings",
			"evidence",
			"usage",
			"read_only_enforcement",
			"mutations_delta",
			"failure_class",
			"failure_reason",
			"lane=<lane_id> reason=<stable_reason>",
		} {
			if !strings.Contains(step.Description, required) {
				t.Fatalf("%s description missing synthesis contract key %q", step.ID, required)
			}
		}
		for _, required := range []string{
			"Do not set `gc.failure_class`",
			"retry-control metadata",
		} {
			if !strings.Contains(step.Description, required) {
				t.Fatalf("%s description missing success metadata-boundary instruction %q", step.ID, required)
			}
		}
	}
	if synthesisPrompts != 1 {
		t.Fatalf("synthesis prompt count = %d, want 1", synthesisPrompts)
	}
	for _, name := range []string{
		"lane_one_id",
		"lane_one_provider",
		"lane_one_model",
		"lane_one_target",
		"lane_two_id",
		"lane_two_provider",
		"lane_two_model",
		"lane_two_target",
		"synthesis_target",
	} {
		if !parsed.Vars[name].Required {
			t.Fatalf("%s required = false, want true", name)
		}
	}

	recipe, err := Compile(context.Background(), "mol-review-quorum", []string{searchDir}, map[string]string{
		"subject":           "PR-123",
		"lane_one_id":       "primary",
		"lane_one_provider": "provider-a",
		"lane_one_model":    "model-a",
		"lane_one_target":   "target-a",
		"lane_two_id":       "secondary",
		"lane_two_provider": "provider-b",
		"lane_two_model":    "model-b",
		"lane_two_target":   "target-b",
		"synthesis_target":  "custom-review-synthesis",
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	for _, stepID := range []string{"mol-review-quorum.review-lane-one", "mol-review-quorum.review-lane-two"} {
		control := recipe.StepByID(stepID)
		if control == nil {
			t.Fatalf("%s control step missing", stepID)
		}
		if got := control.Metadata["gc.kind"]; got != "retry" {
			t.Fatalf("%s gc.kind = %q, want retry", stepID, got)
		}
		if got := control.Metadata["gc.on_exhausted"]; got != "soft_fail" {
			t.Fatalf("%s gc.on_exhausted = %q, want soft_fail", stepID, got)
		}
		if got := control.Metadata["gc.max_attempts"]; got != "3" {
			t.Fatalf("%s gc.max_attempts = %q, want 3", stepID, got)
		}
		attempt := recipe.StepByID(stepID + ".attempt.1")
		if attempt == nil {
			t.Fatalf("%s attempt.1 missing", stepID)
		}
		if got := attempt.Metadata["gc.output_json"]; got != "" {
			t.Fatalf("%s attempt gc.output_json = %q, want empty until worker writes JSON", stepID, got)
		}
		if got := attempt.Metadata["gc.output_json_schema"]; got != "review-quorum.lane.v1" {
			t.Fatalf("%s attempt gc.output_json_schema = %q, want review-quorum.lane.v1", stepID, got)
		}
		if got := attempt.Metadata["gc.provider"]; !strings.HasPrefix(got, "{{lane_") {
			t.Fatalf("%s attempt gc.provider = %q, want lane provider placeholder", stepID, got)
		}
		if got := attempt.Metadata["opt_model"]; !strings.HasPrefix(got, "{{lane_") {
			t.Fatalf("%s attempt opt_model = %q, want lane model placeholder", stepID, got)
		}
		if !strings.Contains(attempt.Description, "{{base_ref}}") {
			t.Fatalf("%s attempt description missing base_ref prompt placeholder", stepID)
		}
	}

	synthesis := recipe.StepByID("mol-review-quorum.synthesize-review-quorum")
	if synthesis == nil {
		t.Fatal("synthesis step missing")
	}
	if got := synthesis.Metadata["gc.output_json"]; got != "" {
		t.Fatalf("synthesis gc.output_json = %q, want empty until worker writes JSON", got)
	}
	if got := synthesis.Metadata["gc.output_json_schema"]; got != "review-quorum.summary.v1" {
		t.Fatalf("synthesis gc.output_json_schema = %q, want review-quorum.summary.v1", got)
	}
	if got := synthesis.Metadata["gc.run_target"]; got != "{{synthesis_target}}" {
		t.Fatalf("synthesis gc.run_target = %q, want {{synthesis_target}}", got)
	}
	for _, dep := range []string{"mol-review-quorum.review-lane-one", "mol-review-quorum.review-lane-two"} {
		if !hasRecipeDep(recipe.Deps, synthesis.ID, dep, "blocks") {
			t.Fatalf("synthesis missing blocks dep on %s", dep)
		}
	}
}

// TestCompileBugReportFlowV2 is an integration-style check that loads
// the real tooling formula used by the bugflow workflow and asserts
// the teardown retry control carries a blocks dep on its attempt.
func TestCompileBugReportFlowV2(t *testing.T) {
	prev := IsFormulaV2Enabled()
	SetFormulaV2Enabled(true)
	t.Cleanup(func() { SetFormulaV2Enabled(prev) })

	const toolingPath = "/home/ubuntu/tooling/formulas"
	if _, err := os.Stat(filepath.Join(toolingPath, "mol-bug-report-flow-v2.toml")); err != nil {
		t.Skipf("tooling formula not present: %v", err)
	}

	recipe, err := Compile(context.Background(), "mol-bug-report-flow-v2", []string{toolingPath}, map[string]string{
		"report_ref": "https://example.com/issues/1",
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	cleanup := recipe.StepByID("mol-bug-report-flow-v2.cleanup-run-state")
	cleanupAttempt := recipe.StepByID("mol-bug-report-flow-v2.cleanup-run-state.attempt.1")
	if cleanup == nil {
		t.Fatal("cleanup-run-state step missing")
	}
	if cleanupAttempt == nil {
		t.Fatal("cleanup-run-state.attempt.1 step missing")
	}

	foundAttemptDep := false
	var relevant []string
	for _, dep := range recipe.Deps {
		if dep.StepID == cleanup.ID {
			relevant = append(relevant, fmt.Sprintf("  %s -> %s (%s)", dep.StepID, dep.DependsOnID, dep.Type))
		}
		if dep.StepID == cleanup.ID && dep.DependsOnID == cleanupAttempt.ID && dep.Type == "blocks" {
			foundAttemptDep = true
		}
	}
	if !foundAttemptDep {
		t.Fatalf("teardown retry %s missing blocks dep on attempt %s\ncleanup's deps:\n%s",
			cleanup.ID, cleanupAttempt.ID, strings.Join(relevant, "\n"))
	}

	// Also verify a peer body-step retry has its attempt dep, to confirm
	// the check is real and not just passing because no retries work.
	peer := recipe.StepByID("mol-bug-report-flow-v2.verify-run-state")
	peerAttempt := recipe.StepByID("mol-bug-report-flow-v2.verify-run-state.attempt.1")
	if peer == nil || peerAttempt == nil {
		t.Fatalf("verify-run-state or its attempt missing")
	}
	foundPeer := false
	for _, dep := range recipe.Deps {
		if dep.StepID == peer.ID && dep.DependsOnID == peerAttempt.ID && dep.Type == "blocks" {
			foundPeer = true
		}
	}
	if !foundPeer {
		t.Fatalf("peer retry %s missing blocks dep on attempt %s", peer.ID, peerAttempt.ID)
	}
}

// TestCompileTeardownRetryWithDownstreamSibling reproduces the
// mol-bug-report-flow-v2 shape: a teardown-scoped retry step that
// another (later) step `needs = [...]`. A later rewrite step should
// not strip the retry→attempt.1 edge on the teardown control.
func TestCompileTeardownRetryWithDownstreamSibling(t *testing.T) {
	prev := IsFormulaV2Enabled()
	SetFormulaV2Enabled(true)
	t.Cleanup(func() { SetFormulaV2Enabled(prev) })

	dir := t.TempDir()
	formulaText := `
formula = "mol-teardown-sibling"
phase = "liquid"
version = 2
contract = "graph.v2"

[[steps]]
id = "body"
title = "Body scope"
needs = ["work"]
metadata = { "gc.kind" = "scope", "gc.scope_name" = "bugflow", "gc.scope_role" = "body" }

[[steps]]
id = "work"
title = "Do the work"
metadata = { "gc.scope_ref" = "body", "gc.scope_role" = "member", "gc.on_fail" = "abort_scope" }

[steps.retry]
max_attempts = 3

[[steps]]
id = "verify-run-state"
title = "Verify terminal run state"
needs = ["cleanup-run-state"]
metadata = { "gc.continuation_group" = "main" }

[steps.retry]
max_attempts = 3

[[steps]]
id = "cleanup-run-state"
title = "Cleanup run state"
needs = ["body"]
metadata = { "gc.kind" = "cleanup", "gc.scope_ref" = "body", "gc.scope_role" = "teardown" }

[steps.retry]
max_attempts = 3
`
	if err := os.WriteFile(filepath.Join(dir, "mol-teardown-sibling.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	recipe, err := Compile(context.Background(), "mol-teardown-sibling", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	cleanup := recipe.StepByID("mol-teardown-sibling.cleanup-run-state")
	cleanupAttempt := recipe.StepByID("mol-teardown-sibling.cleanup-run-state.attempt.1")
	if cleanup == nil {
		t.Fatal("cleanup-run-state step missing")
	}
	if cleanupAttempt == nil {
		t.Fatal("cleanup-run-state.attempt.1 step missing")
	}
	if got := cleanup.Metadata["gc.scope_role"]; got != "teardown" {
		t.Fatalf("cleanup gc.scope_role = %q, want teardown", got)
	}
	if got := cleanup.Metadata["gc.kind"]; got != "retry" {
		t.Fatalf("cleanup gc.kind = %q, want retry", got)
	}

	foundAttemptDep := false
	for _, dep := range recipe.Deps {
		if dep.StepID == cleanup.ID && dep.DependsOnID == cleanupAttempt.ID && dep.Type == "blocks" {
			foundAttemptDep = true
			break
		}
	}
	if !foundAttemptDep {
		t.Fatalf("teardown retry %s missing blocks dep on its attempt %s\nall deps referencing %s:\n%s",
			cleanup.ID, cleanupAttempt.ID, cleanup.ID, formatDepsForCleanup(recipe.Deps, cleanup.ID))
	}
}

func TestCompileRetryWorkflowWithoutRequirementFailsClosed(t *testing.T) {
	prev := IsFormulaV2Enabled()
	SetFormulaV2Enabled(true)
	t.Cleanup(func() { SetFormulaV2Enabled(prev) })

	dir := t.TempDir()
	formulaText := `
formula = "legacy-retry"
phase = "liquid"

[[steps]]
id = "work"
title = "Do the work"

[steps.retry]
max_attempts = 2
`
	if err := os.WriteFile(filepath.Join(dir, "legacy-retry.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	_, err := Compile(context.Background(), "legacy-retry", []string{dir}, nil)
	if err == nil {
		t.Fatal("Compile succeeded, want explicit compiler requirement error")
	}
	requireErrorContains(t, err, "graph-only constructs")
	requireErrorContains(t, err, `[requires] formula_compiler = ">=2.0.0"`)
}

func TestCompileDetachedGraphMetadataRequiresExplicitGraphContract(t *testing.T) {
	prev := IsFormulaV2Enabled()
	SetFormulaV2Enabled(true)
	t.Cleanup(func() { SetFormulaV2Enabled(prev) })

	dir := t.TempDir()
	formulaText := `
formula = "implicit-v1-detached"
phase = "liquid"

[[steps]]
id = "work"
title = "Do the work"
metadata = { "gc.kind" = "retry" }
`
	if err := os.WriteFile(filepath.Join(dir, "implicit-v1-detached.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	_, err := Compile(context.Background(), "implicit-v1-detached", []string{dir}, nil)
	if err == nil {
		t.Fatal("Compile succeeded, want explicit contract error")
	}
	if !strings.Contains(err.Error(), `contract = "graph.v2"`) {
		t.Fatalf("Compile error = %v, want graph.v2 contract guidance", err)
	}
}

func TestValidateRejectsHandWrittenEngineMintedKindMetadata(t *testing.T) {
	cases := []struct {
		name    string
		formula *Formula
		want    []string
	}{
		{
			name: "fanout top-level step",
			formula: &Formula{
				Formula: "hand-fanout",
				Steps: []*Step{{
					ID:       "work",
					Title:    "Do the work",
					Metadata: map[string]string{"gc.kind": "fanout"},
				}},
			},
			want: []string{`steps[0] (work)`, `gc.kind="fanout" is engine-minted`, "[steps.on_complete]"},
		},
		{
			name: "fanout in child step",
			formula: &Formula{
				Formula: "hand-fanout-child",
				Steps: []*Step{{
					ID:    "parent",
					Title: "Parent",
					Children: []*Step{{
						ID:       "child",
						Title:    "Child",
						Metadata: map[string]string{"gc.kind": "fanout"},
					}},
				}},
			},
			want: []string{`steps[0] (parent).children[0] (child)`, `gc.kind="fanout" is engine-minted`},
		},
		{
			name: "fanout in loop body",
			formula: &Formula{
				Formula: "hand-fanout-loop",
				Steps: []*Step{{
					ID:    "looper",
					Title: "Looper",
					Loop: &LoopSpec{
						Count: 2,
						Body: []*Step{{
							ID:       "body",
							Title:    "Body",
							Metadata: map[string]string{"gc.kind": "fanout"},
						}},
					},
				}},
			},
			want: []string{`steps[0] (looper).loop.body[0] (body)`, `gc.kind="fanout" is engine-minted`},
		},
		{
			name: "fanout in template step",
			formula: &Formula{
				Formula: "hand-fanout-template",
				Type:    TypeExpansion,
				Template: []*Step{{
					ID:       "{target}.work",
					Title:    "Work",
					Metadata: map[string]string{"gc.kind": "fanout"},
				}},
			},
			want: []string{`template[0] ({target}.work)`, `gc.kind="fanout" is engine-minted`},
		},
		{
			name: "fanout with declared graph contract still errors",
			formula: &Formula{
				Formula:  "hand-fanout-graph",
				Contract: "graph.v2",
				Type:     TypeWorkflow,
				Steps: []*Step{{
					ID:       "work",
					Title:    "Do the work",
					Metadata: map[string]string{"gc.kind": "fanout"},
				}},
			},
			want: []string{`gc.kind="fanout" is engine-minted`, "[steps.on_complete]"},
		},
		{
			name: "untrimmed key and value still caught",
			formula: &Formula{
				Formula: "hand-fanout-spaces",
				Steps: []*Step{{
					ID:       "work",
					Title:    "Do the work",
					Metadata: map[string]string{" gc.kind ": " fanout "},
				}},
			},
			want: []string{`gc.kind="fanout" is engine-minted`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.formula.Validate()
			if err == nil {
				t.Fatal("Validate succeeded, want engine-minted kind error")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Validate error = %q, want it to contain %q", err, want)
				}
			}
		})
	}
}

func TestValidateAcceptsHandAuthorableKindMetadata(t *testing.T) {
	// Hand-authoring structural kinds (scope, cleanup) in a declared graph.v2
	// formula is a supported surface (see core pack mol-scoped-work) and must
	// stay valid.
	f := &Formula{
		Formula:  "hand-scope",
		Contract: "graph.v2",
		Type:     TypeWorkflow,
		Steps: []*Step{
			{
				ID:       "body",
				Title:    "Body",
				Metadata: map[string]string{"gc.kind": "scope", "gc.scope_name": "worktree", "gc.scope_role": "body"},
			},
			{
				ID:        "teardown",
				Title:     "Teardown",
				DependsOn: []string{"body"},
				Metadata:  map[string]string{"gc.kind": "cleanup", "gc.scope_ref": "body", "gc.scope_role": "teardown"},
			},
		},
	}
	if err := f.Validate(); err != nil {
		t.Fatalf("Validate(hand-authored scope/cleanup) = %v, want nil", err)
	}
}

func TestEngineMintedAuthoringSurfacesCoverEngineMintedOnlyKinds(t *testing.T) {
	for _, kind := range beadmeta.EngineMintedOnlyKinds {
		if _, ok := engineMintedAuthoringSurfaces[kind]; !ok {
			t.Errorf("engineMintedAuthoringSurfaces missing guidance for engine-minted-only kind %q", kind)
		}
	}
	for kind := range engineMintedAuthoringSurfaces {
		if !slices.Contains(beadmeta.EngineMintedOnlyKinds, kind) {
			t.Errorf("engineMintedAuthoringSurfaces has guidance for %q, which is not in beadmeta.EngineMintedOnlyKinds", kind)
		}
	}
}

func TestCompileRejectsHandWrittenFanoutKindMetadata(t *testing.T) {
	prev := IsFormulaV2Enabled()
	SetFormulaV2Enabled(true)
	t.Cleanup(func() { SetFormulaV2Enabled(prev) })

	dir := t.TempDir()
	formulaText := `
formula = "hand-fanout"
phase = "liquid"

[[steps]]
id = "work"
title = "Do the work"
metadata = { "gc.kind" = "fanout" }
`
	if err := os.WriteFile(filepath.Join(dir, "hand-fanout.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	_, err := Compile(context.Background(), "hand-fanout", []string{dir}, nil)
	if err == nil {
		t.Fatal("Compile succeeded, want engine-minted kind error")
	}
	requireErrorContains(t, err, "engine-minted")
	requireErrorContains(t, err, "[steps.on_complete]")
}

func TestCompileOnCompleteWithoutRequirementFailsClosed(t *testing.T) {
	prev := IsFormulaV2Enabled()
	SetFormulaV2Enabled(true)
	t.Cleanup(func() { SetFormulaV2Enabled(prev) })

	dir := t.TempDir()
	formulaText := `
formula = "legacy-fanout"
phase = "liquid"

[[steps]]
id = "survey"
title = "Survey"

[steps.on_complete]
for_each = "output.items"
bond = "mol-item"
`
	if err := os.WriteFile(filepath.Join(dir, "legacy-fanout.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	_, err := Compile(context.Background(), "legacy-fanout", []string{dir}, nil)
	if err == nil {
		t.Fatal("Compile succeeded, want explicit compiler requirement error")
	}
	requireErrorContains(t, err, "graph-only constructs")
	requireErrorContains(t, err, `[requires] formula_compiler = ">=2.0.0"`)
}

func TestCompileStandaloneExpansionRejectsDuplicateParentTemplateIDs(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	parentA := `
formula = "standalone-parent-a"
type = "expansion"
version = 2
contract = "graph.v2"

[[template]]
id = "{target}.attempt"
title = "Attempt A"
`
	if err := os.WriteFile(filepath.Join(dir, "standalone-parent-a.toml"), []byte(parentA), 0o644); err != nil {
		t.Fatalf("write parentA: %v", err)
	}

	parentB := `
formula = "standalone-parent-b"
type = "expansion"
version = 2
contract = "graph.v2"

[[template]]
id = "{target}.attempt"
title = "Attempt B"
`
	if err := os.WriteFile(filepath.Join(dir, "standalone-parent-b.toml"), []byte(parentB), 0o644); err != nil {
		t.Fatalf("write parentB: %v", err)
	}

	child := `
formula = "standalone-expansion-conflict"
type = "expansion"
version = 2
extends = ["standalone-parent-a", "standalone-parent-b"]
`
	if err := os.WriteFile(filepath.Join(dir, "standalone-expansion-conflict.toml"), []byte(child), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	_, err := Compile(context.Background(), "standalone-expansion-conflict", []string{dir}, nil)
	if err == nil {
		t.Fatal("Compile succeeded, want duplicate step ID error")
	}
	if !strings.Contains(err.Error(), "duplicate step IDs after expansion") {
		t.Fatalf("Compile error = %v, want duplicate step ID error", err)
	}
}

func TestCompileStandaloneExpansionAllowsConditionallyExclusiveDuplicateTemplateIDs(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	formulaText := `
formula = "standalone-expansion-conditional"
type = "expansion"
version = 2

[[template]]
id = "{target}.attempt"
title = "Fast attempt"
condition = "{{mode}} == fast"

[[template]]
id = "{target}.attempt"
title = "Slow attempt"
condition = "{{mode}} == slow"
`
	if err := os.WriteFile(filepath.Join(dir, "standalone-expansion-conditional.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	recipe, err := Compile(context.Background(), "standalone-expansion-conditional", []string{dir}, map[string]string{"mode": "fast"})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(recipe.Steps) != 2 {
		t.Fatalf("len(recipe.Steps) = %d, want 2", len(recipe.Steps))
	}
	if got := recipe.Steps[1].ID; got != "standalone-expansion-conditional.main.attempt" {
		t.Fatalf("recipe.Steps[1].ID = %q, want standalone-expansion-conditional.main.attempt", got)
	}
}

func TestCompileAllowsConditionallyExclusiveDuplicateComposeExpansionTemplateIDs(t *testing.T) {
	dir := t.TempDir()

	expansion := `{
		"formula": "compose-conditional-duplicate",
		"type": "expansion",
		"version": 1,
		"template": [
			{"id": "{target}.attempt", "title": "Fast attempt", "condition": "{{mode}} == fast"},
			{"id": "{target}.attempt", "title": "Slow attempt", "condition": "{{mode}} == slow"}
		]
	}`
	if err := os.WriteFile(filepath.Join(dir, "compose-conditional-duplicate.formula.json"), []byte(expansion), 0o644); err != nil {
		t.Fatalf("write expansion: %v", err)
	}

	formulaText := `{
		"formula": "compose-conditional-parent",
		"version": 1,
		"steps": [
			{"id": "release", "title": "Release"}
		],
		"compose": {
			"expand": [
				{"target": "release", "with": "compose-conditional-duplicate"}
			]
		}
	}`
	if err := os.WriteFile(filepath.Join(dir, "compose-conditional-parent.formula.json"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	recipe, err := Compile(context.Background(), "compose-conditional-parent", []string{dir}, map[string]string{"mode": "fast"})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(recipe.Steps) != 2 {
		t.Fatalf("len(recipe.Steps) = %d, want 2", len(recipe.Steps))
	}
	if got := recipe.Steps[1].ID; got != "compose-conditional-parent.release.attempt" {
		t.Fatalf("recipe.Steps[1].ID = %q, want compose-conditional-parent.release.attempt", got)
	}
}

func TestCompileComposeExpansionUsesRuleVarsForConditionalTemplateSelection(t *testing.T) {
	dir := t.TempDir()

	expansion := `{
		"formula": "compose-override-conditional",
		"type": "expansion",
		"version": 1,
		"vars": {
			"mode": {"default": "slow"}
		},
		"template": [
			{"id": "{target}.attempt", "title": "Fast attempt", "condition": "{{mode}} == fast"},
			{"id": "{target}.attempt", "title": "Slow attempt", "condition": "{{mode}} == slow"}
		]
	}`
	if err := os.WriteFile(filepath.Join(dir, "compose-override-conditional.formula.json"), []byte(expansion), 0o644); err != nil {
		t.Fatalf("write expansion: %v", err)
	}

	formulaText := `{
		"formula": "compose-override-parent",
		"version": 1,
		"steps": [
			{"id": "release", "title": "Release"}
		],
		"compose": {
			"expand": [
				{"target": "release", "with": "compose-override-conditional", "vars": {"mode": "fast"}}
			]
		}
	}`
	if err := os.WriteFile(filepath.Join(dir, "compose-override-parent.formula.json"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	recipe, err := Compile(context.Background(), "compose-override-parent", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(recipe.Steps) != 2 {
		t.Fatalf("len(recipe.Steps) = %d, want 2", len(recipe.Steps))
	}
	if got := recipe.Steps[1].ID; got != "compose-override-parent.release.attempt" {
		t.Fatalf("recipe.Steps[1].ID = %q, want compose-override-parent.release.attempt", got)
	}
}

func TestCompileAllowsConditionallyExclusiveDuplicateInlineExpansionTemplateIDs(t *testing.T) {
	dir := t.TempDir()

	expansion := `{
		"formula": "inline-conditional-duplicate",
		"type": "expansion",
		"version": 1,
		"template": [
			{"id": "{target}.attempt", "title": "Fast attempt", "condition": "{{mode}} == fast"},
			{"id": "{target}.attempt", "title": "Slow attempt", "condition": "{{mode}} == slow"}
		]
	}`
	if err := os.WriteFile(filepath.Join(dir, "inline-conditional-duplicate.formula.json"), []byte(expansion), 0o644); err != nil {
		t.Fatalf("write expansion: %v", err)
	}

	formulaText := `{
		"formula": "inline-conditional-parent",
		"version": 1,
		"steps": [
			{"id": "work", "title": "Work", "expand": "inline-conditional-duplicate"}
		]
	}`
	if err := os.WriteFile(filepath.Join(dir, "inline-conditional-parent.formula.json"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	recipe, err := Compile(context.Background(), "inline-conditional-parent", []string{dir}, map[string]string{"mode": "fast"})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(recipe.Steps) != 2 {
		t.Fatalf("len(recipe.Steps) = %d, want 2", len(recipe.Steps))
	}
	if got := recipe.Steps[1].ID; got != "inline-conditional-parent.work.attempt" {
		t.Fatalf("recipe.Steps[1].ID = %q, want inline-conditional-parent.work.attempt", got)
	}
}

func TestCompileInlineExpansionUsesExpandVarsForConditionalTemplateSelection(t *testing.T) {
	dir := t.TempDir()

	expansion := `{
		"formula": "inline-override-conditional",
		"type": "expansion",
		"version": 1,
		"vars": {
			"mode": {"default": "slow"}
		},
		"template": [
			{"id": "{target}.attempt", "title": "Fast attempt", "condition": "{{mode}} == fast"},
			{"id": "{target}.attempt", "title": "Slow attempt", "condition": "{{mode}} == slow"}
		]
	}`
	if err := os.WriteFile(filepath.Join(dir, "inline-override-conditional.formula.json"), []byte(expansion), 0o644); err != nil {
		t.Fatalf("write expansion: %v", err)
	}

	formulaText := `{
		"formula": "inline-override-parent",
		"version": 1,
		"steps": [
			{"id": "work", "title": "Work", "expand": "inline-override-conditional", "expand_vars": {"mode": "fast"}}
		]
	}`
	if err := os.WriteFile(filepath.Join(dir, "inline-override-parent.formula.json"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	recipe, err := Compile(context.Background(), "inline-override-parent", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(recipe.Steps) != 2 {
		t.Fatalf("len(recipe.Steps) = %d, want 2", len(recipe.Steps))
	}
	if got := recipe.Steps[1].ID; got != "inline-override-parent.work.attempt" {
		t.Fatalf("recipe.Steps[1].ID = %q, want inline-override-parent.work.attempt", got)
	}
}

func TestCompileInlineExpansionResolvesExpandVarsFromParentVarsForConditions(t *testing.T) {
	dir := t.TempDir()

	expansion := `{
		"formula": "report-mode-expansion",
		"type": "expansion",
		"version": 1,
		"vars": {
			"review_mode": {"default": "agent"}
		},
		"template": [
			{"id": "{target}.report", "title": "Write report"},
			{"id": "{target}.apply", "title": "Apply findings", "condition": "{{review_mode}} != report"}
		]
	}`
	if err := os.WriteFile(filepath.Join(dir, "report-mode-expansion.formula.json"), []byte(expansion), 0o644); err != nil {
		t.Fatalf("write expansion: %v", err)
	}

	formulaText := `{
		"formula": "report-mode-parent",
		"version": 1,
		"vars": {
			"review_mode": {"default": "report"}
		},
		"steps": [
			{"id": "work", "title": "Work", "expand": "report-mode-expansion", "expand_vars": {"review_mode": "{{review_mode}}"}}
		]
	}`
	if err := os.WriteFile(filepath.Join(dir, "report-mode-parent.formula.json"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	recipe, err := Compile(context.Background(), "report-mode-parent", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	for _, step := range recipe.Steps {
		if step.ID == "report-mode-parent.work.apply" {
			t.Fatalf("report-only inline expansion included apply step: %#v", step)
		}
	}
	if len(recipe.Steps) != 2 {
		t.Fatalf("len(recipe.Steps) = %d, want 2", len(recipe.Steps))
	}
	if got := recipe.Steps[1].ID; got != "report-mode-parent.work.report" {
		t.Fatalf("recipe.Steps[1].ID = %q, want report-mode-parent.work.report", got)
	}
}

func formatDepsForCleanup(deps []RecipeDep, stepID string) string {
	var lines []string
	for _, d := range deps {
		if d.StepID == stepID {
			lines = append(lines, fmt.Sprintf("  %s -> %s (%s)", d.StepID, d.DependsOnID, d.Type))
		}
	}
	if len(lines) == 0 {
		return "  (none)"
	}
	return strings.Join(lines, "\n")
}

func TestCompileGraphWorkflowRejectsCycles(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	formulaText := `
formula = "graph-cycle"
phase = "liquid"
version = 2
contract = "graph.v2"

[[steps]]
id = "a"
title = "A"
needs = ["b"]

[[steps]]
id = "b"
title = "B"
needs = ["a"]
`
	if err := os.WriteFile(filepath.Join(dir, "graph-cycle.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write graph-cycle formula: %v", err)
	}

	_, err := Compile(context.Background(), "graph-cycle", []string{dir}, nil)
	if err == nil || !strings.Contains(err.Error(), "dependency cycle") {
		t.Fatalf("Compile(graph-cycle) error = %v, want dependency cycle", err)
	}
}

func TestCompileReviewWorkflowSkipGeminiFiltersExpansionLane(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	writeReviewWorkflowFixtures(t, dir)

	recipe, err := Compile(context.Background(), "mol-adopt-pr-v2", []string{dir}, map[string]string{
		"convoy_id":   "convoy-1",
		"pr_ref":      "refs/heads/test",
		"skip_gemini": "true",
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	for _, step := range recipe.Steps {
		if strings.Contains(step.ID, "review-gemini") {
			t.Fatalf("compiled recipe unexpectedly retained Gemini lane with skip_gemini=true: %s", step.ID)
		}
	}
	for _, dep := range recipe.Deps {
		if strings.Contains(dep.StepID, "review-gemini") || strings.Contains(dep.DependsOnID, "review-gemini") {
			t.Fatalf("compiled recipe unexpectedly retained Gemini dependency with skip_gemini=true: %+v", dep)
		}
	}

	for _, want := range []string{
		"mol-adopt-pr-v2.review-loop.iteration.1.review-pipeline.review-claude",
		"mol-adopt-pr-v2.review-loop.iteration.1.review-pipeline.review-codex",
		"mol-adopt-pr-v2.review-loop.iteration.1.review-pipeline.synthesize",
		"mol-adopt-pr-v2.review-loop.iteration.1.apply-fixes",
	} {
		if recipe.StepByID(want) == nil {
			t.Fatalf("compiled recipe missing expected step %q", want)
		}
	}
}

func TestCompilePersonalWorkSkipGeminiFiltersExpansionLanes(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	writeReviewWorkflowFixtures(t, dir)

	recipe, err := Compile(context.Background(), "mol-personal-work-v2", []string{dir}, map[string]string{
		"convoy_id":     "convoy-1",
		"base_branch":   "main",
		"skip_gemini":   "true",
		"setup_command": "true",
		"test_command":  "true",
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	for _, step := range recipe.Steps {
		if strings.Contains(step.ID, "gemini") {
			t.Fatalf("compiled recipe unexpectedly retained Gemini lane with skip_gemini=true: %s", step.ID)
		}
	}
	for _, dep := range recipe.Deps {
		if strings.Contains(dep.StepID, "gemini") || strings.Contains(dep.DependsOnID, "gemini") {
			t.Fatalf("compiled recipe unexpectedly retained Gemini dependency with skip_gemini=true: %+v", dep)
		}
	}

	for _, want := range []string{
		"mol-personal-work-v2.design-review-loop.iteration.1.design-review-pipeline.persona-gen-claude",
		"mol-personal-work-v2.design-review-loop.iteration.1.design-review-pipeline.persona-gen-codex",
		"mol-personal-work-v2.design-review-loop.iteration.1.design-review-pipeline.persona-synthesis",
		"mol-personal-work-v2.code-review-loop.iteration.1.review-pipeline.review-claude",
		"mol-personal-work-v2.code-review-loop.iteration.1.review-pipeline.review-codex",
		"mol-personal-work-v2.code-review-loop.iteration.1.review-pipeline.synthesize",
	} {
		if recipe.StepByID(want) == nil {
			t.Fatalf("compiled recipe missing expected step %q", want)
		}
	}
}

func TestCompilePersonalWorkHappyPathDoesNotAddRetryWrappers(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	writeReviewWorkflowFixtures(t, dir)

	recipe, err := Compile(context.Background(), "mol-personal-work-v2", []string{dir}, map[string]string{
		"convoy_id":     "convoy-1",
		"base_branch":   "main",
		"skip_gemini":   "true",
		"setup_command": "true",
		"test_command":  "true",
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	for _, step := range recipe.Steps {
		if got := step.Metadata["gc.kind"]; got == "retry" {
			t.Fatalf("personal-work happy path should not add retry control step %q", step.ID)
		}
		if strings.Contains(step.ID, ".attempt.") {
			t.Fatalf("personal-work happy path should not add retry attempt step %q", step.ID)
		}
	}
}

func TestCompileReviewWorkflowAnnotatesNestedReviewerRetries(t *testing.T) {
	enableV2ForTest(t)

	dir := t.TempDir()
	writeReviewWorkflowFixtures(t, dir)

	recipe, err := Compile(context.Background(), "mol-adopt-pr-v2", []string{dir}, map[string]string{
		"convoy_id":   "convoy-1",
		"pr_ref":      "refs/heads/test",
		"skip_gemini": "false",
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	assertRetryStep := func(stepID, onExhausted string) {
		t.Helper()
		step := recipe.StepByID(stepID)
		if step == nil {
			t.Fatalf("missing retry control step %q", stepID)
		}
		if got := step.Metadata["gc.kind"]; got != "retry" {
			t.Fatalf("%s gc.kind = %q, want retry", stepID, got)
		}
		if got := step.Metadata["gc.on_exhausted"]; got != onExhausted {
			t.Fatalf("%s gc.on_exhausted = %q, want %q", stepID, got, onExhausted)
		}
		if got := step.Metadata["gc.max_attempts"]; got != "3" {
			t.Fatalf("%s gc.max_attempts = %q, want 3", stepID, got)
		}

		attempt := recipe.StepByID(stepID + ".attempt.1")
		if attempt == nil {
			t.Fatalf("missing first retry attempt for %q", stepID)
		}
		if got := attempt.Metadata["gc.attempt"]; got != "1" {
			t.Fatalf("%s gc.attempt = %q, want 1", attempt.ID, got)
		}
		if got := attempt.Metadata["gc.step_id"]; got == "" {
			t.Fatalf("%s gc.step_id should be populated for retry attempts", attempt.ID)
		}
	}

	assertRetryStep("mol-adopt-pr-v2.review-loop.iteration.1.review-pipeline.review-codex", "hard_fail")
	assertRetryStep("mol-adopt-pr-v2.review-loop.iteration.1.review-pipeline.review-gemini", "soft_fail")
}

func writeReviewWorkflowFixtures(t *testing.T, dir string) {
	t.Helper()
	for name, content := range map[string]string{
		"expansion-design-review.toml":      reviewworkflows.ExpansionDesignReview,
		"expansion-review-pr.toml":          reviewworkflows.ExpansionReviewPR,
		"expansion-design-review-lite.toml": reviewworkflows.ExpansionDesignReviewLite,
		"expansion-review-pr-lite.toml":     reviewworkflows.ExpansionReviewPRLite,
		"mol-adopt-pr-v2.toml":              reviewworkflows.AdoptPR,
		"mol-personal-work-v2.toml":         reviewworkflows.PersonalWork,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

func TestCompileV2FormulaFailsWhenFormulaV2Disabled(t *testing.T) {
	prev := IsFormulaV2Enabled()
	SetFormulaV2Enabled(false)
	t.Cleanup(func() { SetFormulaV2Enabled(prev) })

	dir := t.TempDir()

	t.Run("version 2 formula errors", func(t *testing.T) {
		formulaContent := `
formula = "needs-v2"
version = 2
contract = "graph.v2"

[[steps]]
id = "work"
title = "Do work"
`
		if err := os.WriteFile(filepath.Join(dir, "needs-v2.toml"), []byte(formulaContent), 0o644); err != nil {
			t.Fatal(err)
		}

		_, err := Compile(context.Background(), "needs-v2", []string{dir}, nil)
		if err == nil {
			t.Fatal("Compile(needs-v2) succeeded, want error for v2 formula with FormulaV2Enabled=false")
		}
		if !strings.Contains(err.Error(), "formula_v2") {
			t.Fatalf("error = %v, want message mentioning formula_v2", err)
		}
	})

	t.Run("legacy revision formula stays on molecule contract", func(t *testing.T) {
		formulaContent := `
formula = "legacy-v8"
version = 8

[[steps]]
id = "work"
title = "Do work"
`
		if err := os.WriteFile(filepath.Join(dir, "legacy-v8.toml"), []byte(formulaContent), 0o644); err != nil {
			t.Fatal(err)
		}

		recipe, err := Compile(context.Background(), "legacy-v8", []string{dir}, nil)
		if err != nil {
			t.Fatalf("Compile(legacy-v8): %v", err)
		}
		if recipe.RootStep().Type != "molecule" {
			t.Fatalf("root type = %q, want molecule", recipe.RootStep().Type)
		}
	})

	t.Run("version 1 formula still compiles", func(t *testing.T) {
		formulaContent := `
formula = "still-v1"
version = 1

[[steps]]
id = "work"
title = "Do work"
`
		if err := os.WriteFile(filepath.Join(dir, "still-v1.toml"), []byte(formulaContent), 0o644); err != nil {
			t.Fatal(err)
		}

		_, err := Compile(context.Background(), "still-v1", []string{dir}, nil)
		if err != nil {
			t.Fatalf("Compile(still-v1) = %v, want nil for v1 formula", err)
		}
	})

	t.Run("check syntax without compiler requirement fails closed", func(t *testing.T) {
		formulaContent := `
formula = "legacy-check"
version = 1

[[steps]]
id = "work"
title = "Do work"

[steps.check]
max_attempts = 1

[steps.check.check]
mode = "exec"
path = "check.sh"
`
		if err := os.WriteFile(filepath.Join(dir, "legacy-check.toml"), []byte(formulaContent), 0o644); err != nil {
			t.Fatal(err)
		}

		_, err := Compile(context.Background(), "legacy-check", []string{dir}, nil)
		if err == nil {
			t.Fatal("Compile(legacy-check) succeeded, want explicit compiler requirement error")
		}
		requireErrorContains(t, err, "graph-only constructs")
	})
}

func TestCompileAcceptsLegacyFormulaFilename(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "legacy-name"
version = 1

[[steps]]
id = "work"
title = "Do work"
`
	if err := os.WriteFile(filepath.Join(dir, "legacy-name.formula.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Compile(context.Background(), "legacy-name", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if got.Name != "legacy-name" {
		t.Fatalf("Name = %q, want legacy-name", got.Name)
	}
}

func TestCompileValidatesRequiredVars(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "repro-unresolved"
description = "Repro: unresolved template variables survive into bead titles."
version = 1

[vars.epic]
description = "Epic ticket ID"
required = true

[vars.feature]
description = "Feature slug"
required = true

[[steps]]
id = "implement"
title = "[{{epic}}] Implement: {{feature}}"
tags = ["implement", "{{epic}}"]
description = "Implement the {{feature}} feature for {{epic}}."

[[steps]]
id = "review"
title = "[{{epic}}] Review: {{feature}}"
needs = ["implement"]
tags = ["review", "{{epic}}"]
description = "Review the {{feature}} implementation."
`
	if err := os.WriteFile(filepath.Join(dir, "repro-unresolved.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("empty vars skips validation", func(t *testing.T) {
		// Empty map = read-only display (formula show). Validation is
		// deferred to instantiation-time residual checks.
		recipe, err := Compile(context.Background(), "repro-unresolved", []string{dir}, map[string]string{})
		if err != nil {
			t.Fatalf("Compile with empty vars should skip validation: %v", err)
		}
		if recipe.Name != "repro-unresolved" {
			t.Errorf("Name = %q, want %q", recipe.Name, "repro-unresolved")
		}
	})

	t.Run("missing one required var", func(t *testing.T) {
		_, err := Compile(context.Background(), "repro-unresolved", []string{dir}, map[string]string{"epic": "CLOUD-99999"})
		if err == nil {
			t.Fatal("Compile should reject missing feature var")
		}
		if !strings.Contains(err.Error(), `"feature" is required`) {
			t.Errorf("error should mention feature: %v", err)
		}
	})

	t.Run("all required vars provided", func(t *testing.T) {
		recipe, err := Compile(context.Background(), "repro-unresolved", []string{dir}, map[string]string{
			"epic":    "CLOUD-99999",
			"feature": "auth",
		})
		if err != nil {
			t.Fatalf("Compile should succeed with all vars: %v", err)
		}
		if recipe.Name != "repro-unresolved" {
			t.Errorf("Name = %q, want %q", recipe.Name, "repro-unresolved")
		}
	})

	t.Run("nil vars skips validation", func(t *testing.T) {
		recipe, err := Compile(context.Background(), "repro-unresolved", []string{dir}, nil)
		if err != nil {
			t.Fatalf("Compile with nil vars should skip validation: %v", err)
		}
		if recipe.Name != "repro-unresolved" {
			t.Errorf("Name = %q, want %q", recipe.Name, "repro-unresolved")
		}
	})
}

func TestCompile_PropagatesContentHash(t *testing.T) {
	dir := t.TempDir()
	content := `
formula = "mol-hash-prop"
description = "Hash propagation test"

[[steps]]
id = "work"
title = "Do work"
type = "task"
`
	path := filepath.Join(dir, "mol-hash-prop.toml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "mol-hash-prop", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	if recipe.ContentHash == "" {
		t.Fatal("ContentHash should propagate from Formula to Recipe")
	}
	if recipe.FormulaSource == "" {
		t.Fatal("FormulaSource should propagate from Formula to Recipe")
	}

	// Verify hash matches direct computation
	want := ContentHash([]byte(content))
	if recipe.ContentHash != want {
		t.Errorf("ContentHash = %q, want %q", recipe.ContentHash, want)
	}
}

func TestCompile_ExtendsPropagatesChildContentHash(t *testing.T) {
	dir := t.TempDir()
	parentContent := `
formula = "mol-hash-base"

[[steps]]
id = "build"
title = "Build"
type = "task"
`
	childContent := `
formula = "mol-hash-child"
extends = ["mol-hash-base"]

[[steps]]
id = "ship"
title = "Ship"
type = "task"
needs = ["build"]
`
	if err := os.WriteFile(filepath.Join(dir, "mol-hash-base.toml"), []byte(parentContent), 0o644); err != nil {
		t.Fatal(err)
	}
	childPath := filepath.Join(dir, "mol-hash-child.toml")
	if err := os.WriteFile(childPath, []byte(childContent), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "mol-hash-child", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	if recipe.FormulaSource != childPath {
		t.Fatalf("FormulaSource = %q, want child path %q", recipe.FormulaSource, childPath)
	}
	if want := ContentHash([]byte(childContent)); recipe.ContentHash != want {
		t.Fatalf("ContentHash = %q, want child file hash %q", recipe.ContentHash, want)
	}
}

func TestCompile_PropagatesRootMetadata(t *testing.T) {
	dir := t.TempDir()
	content := `
formula = "mol-metadata"
description = "Metadata propagation test"

[metadata.gc.methodology]
interaction_modes = ["headless", "autonomous"]
review_modes = ["report"]

[[steps]]
id = "work"
title = "Do work"
type = "task"
`
	if err := os.WriteFile(filepath.Join(dir, "mol-metadata.toml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	recipe, err := Compile(context.Background(), "mol-metadata", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	var got struct {
		GC struct {
			Methodology struct {
				InteractionModes []string `json:"interaction_modes"`
				ReviewModes      []string `json:"review_modes"`
			} `json:"methodology"`
		} `json:"gc"`
	}
	data, err := json.Marshal(recipe.Metadata)
	if err != nil {
		t.Fatalf("marshal recipe metadata: %v", err)
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("metadata has unexpected shape: %v\n%s", err, string(data))
	}
	if want := []string{"headless", "autonomous"}; !reflect.DeepEqual(got.GC.Methodology.InteractionModes, want) {
		t.Fatalf("metadata.gc.methodology.interaction_modes = %+v, want %+v", got.GC.Methodology.InteractionModes, want)
	}
	if want := []string{"report"}; !reflect.DeepEqual(got.GC.Methodology.ReviewModes, want) {
		t.Fatalf("metadata.gc.methodology.review_modes = %+v, want %+v", got.GC.Methodology.ReviewModes, want)
	}
}

func TestCompile_LoopCountStringParseError(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "loop-count-string"
version = 1

[vars.cups]
description = "Cup count"
required = true

[[steps]]
id = "brew"
title = "Brew"

[steps.loop]
count = "{{cups}}"

[[steps.loop.body]]
id = "pour"
title = "Pour"
`
	if err := os.WriteFile(filepath.Join(dir, "loop-count-string.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Compile(context.Background(), "loop-count-string", []string{dir}, nil)
	if err == nil {
		t.Fatal("Compile should reject string-valued loop.count")
	}
	if !strings.Contains(err.Error(), "integer") {
		t.Errorf("error = %q, want to mention 'integer'", err.Error())
	}
	if !strings.Contains(err.Error(), "range") {
		t.Errorf("error = %q, want to mention 'range'", err.Error())
	}
}

func TestApplyDrainControlMetadata(t *testing.T) {
	t.Parallel()

	t.Run("separate context defaults", func(t *testing.T) {
		t.Parallel()
		maxUnits := 7
		metadata := map[string]string{"existing": "kept"}
		ApplyDrainControlMetadata(metadata, &DrainSpec{
			Context:  "separate",
			Formula:  "item-formula",
			MaxUnits: &maxUnits,
		})
		want := map[string]string{
			"existing":                 "kept",
			"gc.kind":                  "drain",
			"gc.drain_context":         "separate",
			"gc.drain_formula":         "item-formula",
			"gc.drain_member_access":   "read",
			"gc.drain_max_units":       "7",
			"gc.drain_on_item_failure": "continue",
		}
		for k, v := range want {
			if metadata[k] != v {
				t.Errorf("metadata[%q] = %q, want %q", k, metadata[k], v)
			}
		}
		if len(metadata) != len(want) {
			t.Errorf("metadata = %v, want exactly %v", metadata, want)
		}
	})

	t.Run("shared context defaults", func(t *testing.T) {
		t.Parallel()
		metadata := map[string]string{}
		ApplyDrainControlMetadata(metadata, &DrainSpec{
			Context:           "shared",
			Formula:           "item-formula",
			MemberAccess:      "exclusive",
			OnItemFailure:     "",
			ContinuationGroup: "lane-a",
			Item:              &DrainItemSpec{SingleLane: true},
		})
		want := map[string]string{
			"gc.kind":                     "drain",
			"gc.drain_context":            "shared",
			"gc.drain_formula":            "item-formula",
			"gc.drain_member_access":      "exclusive",
			"gc.drain_on_item_failure":    "skip_remaining",
			"gc.drain_continuation_group": "lane-a",
			"gc.drain_item_single_lane":   "true",
		}
		for k, v := range want {
			if metadata[k] != v {
				t.Errorf("metadata[%q] = %q, want %q", k, metadata[k], v)
			}
		}
	})

	t.Run("nil spec is a no-op", func(t *testing.T) {
		t.Parallel()
		metadata := map[string]string{"existing": "kept"}
		ApplyDrainControlMetadata(metadata, nil)
		if len(metadata) != 1 || metadata["existing"] != "kept" {
			t.Errorf("metadata = %v, want unchanged", metadata)
		}
	})
}

// TestValidateRejectsSessionSteps (mc-okw9n): a step typed session or
// tagged gc:session, at the top level, in a child, in a loop body or in a
// template, is refused at compile, since compile copies the type and tags
// onto its bead and would mint a session row; an ordinary step passes.
func TestValidateRejectsSessionSteps(t *testing.T) {
	session := func(s *Step) *Step { s.Type = " Session "; return s }
	tagged := func(s *Step) *Step { s.Labels = []string{"note", "gc:session"}; return s }
	aspect := func(r *AdviceRule) *Formula {
		return &Formula{Formula: "f", Type: TypeAspect, Advice: []*AdviceRule{r}}
	}
	for _, c := range []struct {
		name    string
		formula *Formula
		want    string
	}{
		{"a session step", &Formula{Formula: "f", Steps: []*Step{session(&Step{ID: "s", Title: "S"})}}, `steps[0] (s): type " Session " makes a session row`},
		{"a gc:session tag", &Formula{Formula: "f", Steps: []*Step{tagged(&Step{ID: "s", Title: "S"})}}, `steps[0] (s): tag "gc:session" marks a session row`},
		{"in a child", &Formula{Formula: "f", Steps: []*Step{{ID: "p", Title: "P", Children: []*Step{session(&Step{ID: "c", Title: "C"})}}}}, `steps[0] (p).children[0] (c): type`},
		{"in a loop body", &Formula{Formula: "f", Steps: []*Step{{ID: "l", Title: "L", Loop: &LoopSpec{Count: 2, Body: []*Step{tagged(&Step{ID: "b", Title: "B"})}}}}}, `steps[0] (l).loop.body[0] (b): tag`},
		{"in a template", &Formula{Formula: "f", Type: TypeExpansion, Template: []*Step{session(&Step{ID: "t", Title: "T"})}}, `template[0] (t): type`},
		{"the session verbs' route", &Formula{Formula: "f", Steps: []*Step{session(&Step{ID: "s", Title: "S"})}}, `(gc session new, POST /v0/city/{cityName}/sessions)`},
		{"a startup-health episode step (mc-lp7zb)", &Formula{Formula: "f", Steps: []*Step{{ID: "e", Title: "E", Type: " Startup-Health-Episode "}}}, `steps[0] (e): type " Startup-Health-Episode " makes a startup-health episode`},
		{"an advice step before", aspect(&AdviceRule{Target: "*", Before: &AdviceStep{ID: "b", Type: "session"}}), `advice[0] (*).before (b): type "session" makes a session row`},
		{"an advice step after", aspect(&AdviceRule{Target: "*", After: &AdviceStep{ID: "a", Type: "startup-health-episode"}}), `advice[0] (*).after (a): type "startup-health-episode" makes a startup-health episode`},
		{"an advice step around, before", aspect(&AdviceRule{Target: "*", Around: &AroundAdvice{Before: []*AdviceStep{{ID: "ok"}, {ID: "rb", Type: "session"}}}}), `advice[0] (*).around.before[1] (rb): type`},
		{"an advice step around, after", aspect(&AdviceRule{Target: "*", Around: &AroundAdvice{After: []*AdviceStep{{ID: "ra", Type: "session"}}}}), `advice[0] (*).around.after[0] (ra): type`},
	} {
		err := c.formula.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: Validate = %v, want %q", c.name, err, c.want)
		}
	}
	ok := &Formula{Formula: "f", Steps: []*Step{{ID: "s", Title: "S", Type: "task", Labels: []string{"note"}}}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("an ordinary step: Validate = %v", err)
	}
	if err := aspect(&AdviceRule{Target: "*", Before: &AdviceStep{ID: "b", Type: "task"}, Around: &AroundAdvice{After: []*AdviceStep{{ID: "a"}}}}).Validate(); err != nil {
		t.Fatalf("ordinary advice: Validate = %v", err)
	}
}

// TestValidateRefusesWhatControllerOwnedNames pins formula.Validate's
// literal check against coordclass.ControllerOwned and CoordinationOwned
// (architecture B, the #7742 and #7766 reviews): a step is refused exactly
// when the bead it compiles to would be owned, for every owned type, the
// session label and the coordination labels and wait shape in any case and
// spacing, and for none of the work types or wisps.
func TestValidateRefusesWhatControllerOwnedNames(t *testing.T) {
	for _, typ := range []string{"session", " Session ", "startup-health-episode", "STARTUP-HEALTH-EPISODE", "convergence", " Convergence ", "op", " OP ", "message", " Message ", "task", "bug", "convoy", "molecule", "gate", "Wait", ""} {
		for _, labels := range [][]string{nil, {"gc:session"}, {"note", " GC:Session "}, {"gc:wait"}, {"GC:Nudge"}, {"gc:nudge-queue"}, {"order-tracking"}, {"note", "Order-Run:digest"}, {"gc:extmsg-binding"}, {"session:s-1"}, {"session:s-2"}, {"gc:wisp"}, {"gc:session-x"}, {"extmsg:binding:conv:v1:x"}} {
			for _, meta := range []map[string]string{nil, {"session_id": "s-1"}} {
				f := &Formula{Formula: "f", Steps: []*Step{{ID: "s", Title: "S", Type: typ, Labels: labels, Metadata: meta}}}
				refused := f.Validate() != nil
				b := beads.Bead{Type: typ, Labels: labels, Metadata: meta}
				if owned := coordclass.ControllerOwned(b) || coordclass.CoordinationOwned(b); refused != owned {
					t.Errorf("type %q labels %q meta %v: Validate refused %t, owned %t", typ, labels, meta, refused, owned)
				}
			}
		}
	}
}

// TestSessionStepMarksAreTheSessionPackages pins sessionStepType,
// sessionStepLabel and startupHealthStepType to the session package's.
func TestSessionStepMarksAreTheSessionPackages(t *testing.T) {
	if opStepType != opjournal.BeadType {
		t.Fatalf("opStepType %q, want opjournal's %q", opStepType, opjournal.BeadType)
	}
	if sessionStepType != session.BeadType || sessionStepLabel != session.LabelSession || startupHealthStepType != session.StartupHealthEpisodeType || convergenceStepType != "convergence" {
		t.Fatalf("marks %q %q %q, want session's %q %q %q", sessionStepType, sessionStepLabel, startupHealthStepType, session.BeadType, session.LabelSession, session.StartupHealthEpisodeType)
	}
}

func TestCompileConditionSeesDefaultBuiltFromProvidedVar(t *testing.T) {
	dir := t.TempDir()
	formulaContent := `
formula = "conditional-ref"
version = 1

[vars.review_target]
default = "{{binding_prefix}}reviewer"

[[steps]]
id = "always"
title = "Always runs"

[[steps]]
id = "bound-only"
title = "Only for the ops binding"
condition = "{{review_target}} == ops.reviewer"
`
	if err := os.WriteFile(filepath.Join(dir, "conditional-ref.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}
	recipe, err := Compile(context.Background(), "conditional-ref", []string{dir}, map[string]string{"binding_prefix": "ops."})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(recipe.Steps) != 3 {
		t.Fatalf("len(Steps) = %d, want 3 (root, always, bound-only)", len(recipe.Steps))
	}
}

func TestCompileComposeExpansionResolvesDefaultFromRuleVar(t *testing.T) {
	dir := t.TempDir()
	expansion := `
formula = "review-expansion"
type = "expansion"
version = 1

[vars.reviewer]
default = "{{prefix}}reviewer"

[[template]]
id = "{target}.review"
title = "Review by {reviewer}"
`
	if err := os.WriteFile(filepath.Join(dir, "review-expansion.toml"), []byte(expansion), 0o644); err != nil {
		t.Fatal(err)
	}
	parent := `
formula = "review-parent"
version = 1

[[steps]]
id = "release"
title = "Release"

[[compose.expand]]
target = "release"
with = "review-expansion"
vars = { prefix = "ops." }
`
	if err := os.WriteFile(filepath.Join(dir, "review-parent.toml"), []byte(parent), 0o644); err != nil {
		t.Fatal(err)
	}
	recipe, err := Compile(context.Background(), "review-parent", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	step := recipe.StepByID("review-parent.release.review")
	if step == nil {
		t.Fatalf("expanded review step missing; steps = %+v", recipe.Steps)
	}
	if step.Title != "Review by ops.reviewer" {
		t.Fatalf("title = %q, want the expansion default resolved against the rule var", step.Title)
	}
}

func TestCompileStandaloneExpansionResolvesDefaultFromProvidedVar(t *testing.T) {
	dir := t.TempDir()
	expansion := `
formula = "standalone-review"
type = "expansion"
version = 1

[vars.reviewer]
default = "{{prefix}}reviewer"

[[template]]
id = "{target}.review"
title = "Review by {reviewer}"
`
	if err := os.WriteFile(filepath.Join(dir, "standalone-review.toml"), []byte(expansion), 0o644); err != nil {
		t.Fatal(err)
	}
	recipe, err := Compile(context.Background(), "standalone-review", []string{dir}, map[string]string{"prefix": "ops."})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	step := recipe.StepByID("standalone-review.main.review")
	if step == nil {
		t.Fatalf("expanded review step missing; steps = %+v", recipe.Steps)
	}
	if step.Title != "Review by ops.reviewer" {
		t.Fatalf("title = %q, want the expansion default resolved against the provided var", step.Title)
	}
}

func writeCheckMaxAttemptsVarFormula(t *testing.T, varsBlock string) string {
	t.Helper()
	dir := t.TempDir()
	formulaContent := `
formula = "check-var-demo"
version = 1

[requires]
formula_compiler = ">=2.0.0"
` + varsBlock + `
[[steps]]
id = "implement"
title = "Implement"

[steps.check]
max_attempts = "{{attempts}}"

[steps.check.check]
mode = "exec"
path = ".gascity/checks/widget.sh"
`
	if err := os.WriteFile(filepath.Join(dir, "check-var-demo.toml"), []byte(formulaContent), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func checkControlMaxAttempts(t *testing.T, recipe *Recipe) (string, int) {
	t.Helper()
	control := recipe.StepByID("check-var-demo.implement")
	if control == nil {
		t.Fatal("check control step missing")
	}
	spec := recipe.StepByID("check-var-demo.implement.spec")
	if spec == nil {
		t.Fatal("check spec step missing")
	}
	var frozen Step
	if err := json.Unmarshal([]byte(spec.Description), &frozen); err != nil {
		t.Fatalf("decode frozen spec: %v", err)
	}
	if frozen.Ralph == nil {
		t.Fatal("frozen spec lost its check")
	}
	return control.Metadata[beadmeta.MaxAttemptsMetadataKey], frozen.Ralph.MaxAttempts
}

func TestCompileCheckMaxAttemptsFromVar(t *testing.T) {
	enableV2ForTest(t)
	dir := writeCheckMaxAttemptsVarFormula(t, `
[vars.attempts]
default = "3"
`)

	for _, tc := range []struct {
		vars map[string]string
		want string
	}{
		{vars: nil, want: "3"},
		{vars: map[string]string{"attempts": "5"}, want: "5"},
	} {
		recipe, err := Compile(context.Background(), "check-var-demo", []string{dir}, tc.vars)
		if err != nil {
			t.Fatalf("Compile(%v): %v", tc.vars, err)
		}
		meta, frozen := checkControlMaxAttempts(t, recipe)
		if meta != tc.want {
			t.Errorf("Compile(%v): gc.max_attempts = %q, want %q", tc.vars, meta, tc.want)
		}
		if fmt.Sprint(frozen) != tc.want {
			t.Errorf("Compile(%v): frozen spec max_attempts = %d, want %s", tc.vars, frozen, tc.want)
		}
	}
}

func TestCompileCheckMaxAttemptsVarRejectsBadValues(t *testing.T) {
	enableV2ForTest(t)
	dir := writeCheckMaxAttemptsVarFormula(t, `
[vars.attempts]
default = "3"
`)

	for _, value := range []string{"0", "-1", "two", "", "2.5"} {
		_, err := Compile(context.Background(), "check-var-demo", []string{dir}, map[string]string{"attempts": value})
		if err == nil {
			t.Fatalf("Compile(attempts=%q) succeeded, want error", value)
		}
		requireErrorContains(t, err, "max_attempts")
		requireErrorContains(t, err, "attempts")
	}
}

func TestCompileCheckMaxAttemptsVarRequiresValue(t *testing.T) {
	enableV2ForTest(t)
	dir := writeCheckMaxAttemptsVarFormula(t, `
[vars.attempts]
required = true
`)

	if _, err := Compile(context.Background(), "check-var-demo", []string{dir}, nil); err == nil {
		t.Fatal("Compile without a value for a required max_attempts var succeeded, want error")
	}
	recipe, err := Compile(context.Background(), "check-var-demo", []string{dir}, map[string]string{"attempts": "4"})
	if err != nil {
		t.Fatalf("Compile(attempts=4): %v", err)
	}
	if meta, _ := checkControlMaxAttempts(t, recipe); meta != "4" {
		t.Fatalf("gc.max_attempts = %q, want 4", meta)
	}
}

func TestCompileCheckMaxAttemptsVarUndeclaredFails(t *testing.T) {
	enableV2ForTest(t)
	dir := writeCheckMaxAttemptsVarFormula(t, "")

	_, err := Compile(context.Background(), "check-var-demo", []string{dir}, nil)
	if err == nil {
		t.Fatal("Compile with an undeclared max_attempts var succeeded, want error")
	}
	requireErrorContains(t, err, "attempts")
}

func TestParseCheckMaxAttemptsRejectsNonPlaceholderStrings(t *testing.T) {
	for _, raw := range []string{`"3"`, `"{{attempts}}x"`, `"{attempts}"`, `"{{ }}"`} {
		var step Step
		data := map[string]interface{}{}
		if err := json.Unmarshal([]byte(`{"id":"s","title":"S","check":{"max_attempts":`+raw+`,"check":{"mode":"exec","path":"c.sh"}}}`), &data); err != nil {
			t.Fatal(err)
		}
		err := step.UnmarshalTOML(data)
		if err == nil {
			t.Fatalf("max_attempts = %s parsed, want error", raw)
		}
		requireErrorContains(t, err, "max_attempts")
	}
}

func TestCheckMaxAttemptsVarRoundTripsThroughJSON(t *testing.T) {
	spec := RalphSpec{MaxAttemptsVar: "attempts", Check: &RalphCheckSpec{Mode: "exec", Path: "c.sh"}}
	encoded, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"max_attempts":"{{attempts}}"`) {
		t.Fatalf("encoded spec = %s, want the max_attempts placeholder", encoded)
	}
	var decoded RalphSpec
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.MaxAttemptsVar != "attempts" || decoded.MaxAttempts != 0 {
		t.Fatalf("decoded = %+v, want MaxAttemptsVar=attempts", decoded)
	}
}

func TestCompileCheckMaxAttemptsVarResolvesInExpansionScope(t *testing.T) {
	enableV2ForTest(t)
	const expansion = `
formula = "check-var-expansion"
type = "expansion"
version = 1

[requires]
formula_compiler = ">=2.0.0"

[vars.attempts]
default = "2"

[[template]]
id = "{target}.verify"
title = "Verify {target}"

[template.check]
max_attempts = "{{attempts}}"

[template.check.check]
mode = "exec"
path = ".gascity/checks/widget.sh"
`
	const header = `
formula = "check-var-parent"
version = 1

[requires]
formula_compiler = ">=2.0.0"
`
	const target = `
[[steps]]
id = "release"
title = "Release"
`
	for _, tc := range []struct {
		name   string
		parent string
		want   string
	}{
		{name: "expansion default", parent: header + target + `
[[compose.expand]]
target = "release"
with = "check-var-expansion"
`, want: "2"},
		{name: "compose rule var", parent: header + target + `
[[compose.expand]]
target = "release"
with = "check-var-expansion"
vars = { attempts = "4" }
`, want: "4"},
		{name: "compose map rule var", parent: header + target + `
[[compose.map]]
select = "release"
with = "check-var-expansion"
vars = { attempts = "6" }
`, want: "6"},
		{name: "inline expand_vars", parent: header + `
[[steps]]
id = "release"
title = "Release"
expand = "check-var-expansion"
expand_vars = { attempts = "5" }
`, want: "5"},
		{name: "expansion default shadows a parent var of the same name", parent: header + `
[vars.attempts]
default = "9"
` + target + `
[[compose.expand]]
target = "release"
with = "check-var-expansion"
`, want: "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range map[string]string{"check-var-expansion.toml": expansion, "check-var-parent.toml": tc.parent} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			recipe, err := Compile(context.Background(), "check-var-parent", []string{dir}, nil)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			control := recipe.StepByID("check-var-parent.release.verify")
			if control == nil {
				t.Fatalf("expanded check control missing; steps = %+v", recipe.Steps)
			}
			if got := control.Metadata[beadmeta.MaxAttemptsMetadataKey]; got != tc.want {
				t.Fatalf("gc.max_attempts = %q, want %q (the expansion's var scope)", got, tc.want)
			}
		})
	}
}

func TestCompileCheckMaxAttemptsVarResolvesInInvokingExpansionScope(t *testing.T) {
	enableV2ForTest(t)
	const requires = `
version = 1

[requires]
formula_compiler = ">=2.0.0"
`
	const rootVar = `
[vars.attempts]
default = "9"
`
	for _, tc := range []struct {
		name            string
		rootVars        string
		rootExpandVars  string
		innerExpandVars string
		innerVars       string
		want            string
	}{
		{name: "invoking expansion's default before the root's var", rootVars: rootVar, want: "2"},
		{name: "invoking expansion's default without a root var", want: "2"},
		{name: "root step's override of the invoking expansion's var", rootVars: rootVar, rootExpandVars: `expand_vars = { attempts = "7" }`, want: "7"},
		{name: "invoking step's override of the inner expansion's var", rootVars: rootVar, innerExpandVars: `expand_vars = { attempts = "5" }`, want: "5"},
		{name: "inner expansion's own default first", rootVars: rootVar, innerVars: `
[vars.attempts]
default = "3"
`, want: "3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeNamedFormula(t, dir, "check-var-root", `
formula = "check-var-root"
`+requires+tc.rootVars+`
[[steps]]
id = "release"
title = "Release"
expand = "check-var-outer"
`+tc.rootExpandVars+`
`)
			writeNamedFormula(t, dir, "check-var-outer", `
formula = "check-var-outer"
type = "expansion"
`+requires+`
[vars.attempts]
default = "2"

[[template]]
id = "{target}.inner"
title = "Inner {target}"
expand = "check-var-inner"
`+tc.innerExpandVars+`
`)
			writeNamedFormula(t, dir, "check-var-inner", `
formula = "check-var-inner"
type = "expansion"
`+requires+tc.innerVars+`
[[template]]
id = "{target}.verify"
title = "Verify {target}"

[template.check]
max_attempts = "{{attempts}}"

[template.check.check]
mode = "exec"
path = ".gascity/checks/widget.sh"
`)
			recipe, err := Compile(context.Background(), "check-var-root", []string{dir}, nil)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			control := recipe.StepByID("check-var-root.release.inner.verify")
			if control == nil {
				t.Fatalf("nested check control missing; steps = %+v", recipe.Steps)
			}
			if got := control.Metadata[beadmeta.MaxAttemptsMetadataKey]; got != tc.want {
				t.Fatalf("gc.max_attempts = %q, want %q (the invoking expansion's var scope)", got, tc.want)
			}
		})
	}
}

func TestCompileCheckMaxAttemptsVarValidatesOnlyChecksAConditionKeeps(t *testing.T) {
	enableV2ForTest(t)
	// One var both gates the check and sizes it: "0" excludes the check, so its
	// value must never be validated; "two" keeps it, so it must be.
	const expansion = `
formula = "check-var-optional"
type = "expansion"
version = 1

[requires]
formula_compiler = ">=2.0.0"

[vars.attempts]
default = %q

[[template]]
id = "{target}.build"
title = "Build {target}"

[[template]]
id = "{target}.verify"
title = "Verify {target}"
condition = "{{attempts}}"

[template.check]
max_attempts = "{{attempts}}"

[template.check.check]
mode = "exec"
path = ".gascity/checks/widget.sh"
`
	const parent = `
formula = "check-var-parent"
version = 1

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "release"
title = "Release"
`
	compileRecipe := func(name string) func(string) ([]string, error) {
		return func(dir string) ([]string, error) {
			recipe, err := Compile(context.Background(), name, []string{dir}, nil)
			if err != nil {
				return nil, err
			}
			ids := make([]string, 0, len(recipe.Steps))
			for _, step := range recipe.Steps {
				ids = append(ids, step.ID)
			}
			return ids, nil
		}
	}
	compileFragment := func(dir string) ([]string, error) {
		fragment, err := CompileExpansionFragment(context.Background(), "check-var-optional", []string{dir}, &Step{ID: "demo.item", Title: "Item"}, nil)
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(fragment.Steps))
		for _, step := range fragment.Steps {
			ids = append(ids, step.ID)
		}
		return ids, nil
	}
	for _, tc := range []struct {
		name    string
		parent  string
		compile func(dir string) ([]string, error)
	}{
		{name: "compose.expand", parent: parent + `
[[compose.expand]]
target = "release"
with = "check-var-optional"
`, compile: compileRecipe("check-var-parent")},
		{name: "inline expand", parent: strings.Replace(parent, `title = "Release"`, `title = "Release"
expand = "check-var-optional"`, 1), compile: compileRecipe("check-var-parent")},
		{name: "standalone expansion", compile: compileRecipe("check-var-optional")},
		{name: "runtime fragment", compile: compileFragment},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write := func(attempts string) string {
				dir := t.TempDir()
				writeNamedFormula(t, dir, "check-var-optional", fmt.Sprintf(expansion, attempts))
				if tc.parent != "" {
					writeNamedFormula(t, dir, "check-var-parent", tc.parent)
				}
				return dir
			}

			ids, err := tc.compile(write("0"))
			if err != nil {
				t.Fatalf("compile with the check excluded: %v", err)
			}
			var built bool
			for _, id := range ids {
				if strings.Contains(id, ".verify") {
					t.Fatalf("condition-excluded check %q compiled; steps = %v", id, ids)
				}
				built = built || strings.HasSuffix(id, ".build")
			}
			if !built {
				t.Fatalf("steps = %v, want the unconditioned build step", ids)
			}

			_, err = tc.compile(write("two"))
			requireErrorContains(t, err, `check max_attempts var "attempts" = "two", want an integer >= 1`)
		})
	}
}

func TestCompileCheckMaxAttemptsVarReportsForwardedVarWithoutValue(t *testing.T) {
	enableV2ForTest(t)
	const expansion = `
formula = "check-var-expansion"
type = "expansion"
version = 1

[requires]
formula_compiler = ">=2.0.0"

[vars.attempts]
default = "2"

[[template]]
id = "{target}.verify"
title = "Verify {target}"

[template.check]
max_attempts = "{{attempts}}"

[template.check.check]
mode = "exec"
path = ".gascity/checks/widget.sh"
`
	const header = `
formula = "check-var-parent"
version = 1

[requires]
formula_compiler = ">=2.0.0"

[vars.review_attempts]
required = true

[[steps]]
id = "release"
title = "Release"
`
	for _, tc := range []struct {
		name   string
		parent string
	}{
		{name: "compose rule var", parent: header + `
[[compose.expand]]
target = "release"
with = "check-var-expansion"
vars = { attempts = "{{review_attempts}}" }
`},
		{name: "inline expand_vars", parent: header + `expand = "check-var-expansion"
expand_vars = { attempts = "{{review_attempts}}" }
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeNamedFormula(t, dir, "check-var-expansion", expansion)
			writeNamedFormula(t, dir, "check-var-parent", tc.parent)

			_, err := CompileWithoutRuntimeVarValidation(context.Background(), "check-var-parent", []string{dir}, nil)
			requireErrorContains(t, err, `check max_attempts var "attempts" = "{{review_attempts}}" contains unresolved variable(s) review_attempts`)

			recipe, err := Compile(context.Background(), "check-var-parent", []string{dir}, map[string]string{"review_attempts": "4"})
			if err != nil {
				t.Fatalf("Compile(review_attempts=4): %v", err)
			}
			control := recipe.StepByID("check-var-parent.release.verify")
			if control == nil {
				t.Fatalf("expanded check control missing; steps = %+v", recipe.Steps)
			}
			if got := control.Metadata[beadmeta.MaxAttemptsMetadataKey]; got != "4" {
				t.Fatalf("gc.max_attempts = %q, want the forwarded value 4", got)
			}
		})
	}
}

func TestCompileCheckMaxAttemptsVarResolvesChildCheck(t *testing.T) {
	enableV2ForTest(t)
	dir := t.TempDir()
	writeNamedFormula(t, dir, "check-var-child", `
formula = "check-var-child"
version = 1

[requires]
formula_compiler = ">=2.0.0"

[vars.attempts]
default = "3"

[[steps]]
id = "phase"
title = "Phase"

[[steps.children]]
id = "implement"
title = "Implement"

[steps.children.check]
max_attempts = "{{attempts}}"

[steps.children.check.check]
mode = "exec"
path = ".gascity/checks/widget.sh"
`)

	recipe, err := Compile(context.Background(), "check-var-child", []string{dir}, map[string]string{"attempts": "4"})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	var got []string
	for _, step := range recipe.Steps {
		if step.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindRalph {
			got = append(got, step.Metadata[beadmeta.MaxAttemptsMetadataKey])
		}
	}
	if len(got) != 1 || got[0] != "4" {
		t.Fatalf("check controls' gc.max_attempts = %v, want [4]", got)
	}
}
