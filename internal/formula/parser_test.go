package formula

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/testutil"
)

func TestParse_BasicFormula(t *testing.T) {
	jsonData := `{
  "formula": "mol-test",
  "description": "Test workflow",
  "version": 1,
  "type": "workflow",
  "vars": {
    "component": {
      "description": "Component name",
      "required": true
    },
    "framework": {
      "description": "Target framework",
      "default": "react",
      "enum": ["react", "vue", "angular"]
    }
  },
  "steps": [
    {"id": "design", "title": "Design {{component}}", "type": "task", "priority": 1},
    {"id": "implement", "title": "Implement {{component}}", "type": "task", "depends_on": ["design"]},
    {"id": "test", "title": "Test {{component}} with {{framework}}", "type": "task", "depends_on": ["implement"]}
  ]
}`
	p := NewParser()
	formula, err := p.Parse([]byte(jsonData))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	// Check basic fields
	if formula.Formula != "mol-test" {
		t.Errorf("Formula = %q, want mol-test", formula.Formula)
	}
	if formula.Description != "Test workflow" {
		t.Errorf("Description = %q, want 'Test workflow'", formula.Description)
	}
	if formula.Type != TypeWorkflow {
		t.Errorf("Type = %q, want workflow", formula.Type)
	}

	// Check vars
	if len(formula.Vars) != 2 {
		t.Fatalf("len(Vars) = %d, want 2", len(formula.Vars))
	}
	if v := formula.Vars["component"]; v == nil || !v.Required {
		t.Error("component var should be required")
	}
	if v := formula.Vars["framework"]; v == nil || v.Default == nil || *v.Default != "react" {
		t.Error("framework var should have default 'react'")
	}
	if v := formula.Vars["framework"]; v == nil || len(v.Enum) != 3 {
		t.Error("framework var should have 3 enum values")
	}

	// Check steps
	if len(formula.Steps) != 3 {
		t.Fatalf("len(Steps) = %d, want 3", len(formula.Steps))
	}
	if formula.Steps[0].ID != "design" {
		t.Errorf("Steps[0].ID = %q, want 'design'", formula.Steps[0].ID)
	}
	if formula.Steps[1].DependsOn[0] != "design" {
		t.Errorf("Steps[1].DependsOn = %v, want [design]", formula.Steps[1].DependsOn)
	}
}

func TestLoadByNameDescriptionFileUsesHighestPriorityAssetLayer(t *testing.T) {
	tmp := t.TempDir()
	coreFormulas := filepath.Join(tmp, "core", "formulas")
	coreAssets := filepath.Join(tmp, "core", "assets", "workflows", "review")
	cityFormulas := filepath.Join(tmp, "city", "formulas")
	cityAssets := filepath.Join(tmp, "city", "assets", "workflows", "review")
	for _, dir := range []string{coreFormulas, coreAssets, cityFormulas, cityAssets} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	formulaText := `
formula = "review"

[[steps]]
id = "local-review"
title = "Review locally"
description_file = "../assets/workflows/review/local-review.md"
`
	if err := os.WriteFile(filepath.Join(coreFormulas, "review.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	if err := os.WriteFile(filepath.Join(coreAssets, "local-review.md"), []byte("core review instructions"), 0o644); err != nil {
		t.Fatalf("write core asset: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityAssets, "local-review.md"), []byte("city review instructions"), 0o644); err != nil {
		t.Fatalf("write city asset: %v", err)
	}

	p := NewParser(coreFormulas, cityFormulas)
	formula, err := p.LoadByName("review")
	if err != nil {
		t.Fatalf("LoadByName(review): %v", err)
	}
	if got := formula.Steps[0].Description; got != "city review instructions" {
		t.Fatalf("description = %q, want city asset shadow", got)
	}
}

func TestLoadByNameDescriptionFileFallsBackToFormulaPackAsset(t *testing.T) {
	tmp := t.TempDir()
	coreFormulas := filepath.Join(tmp, "core", "formulas")
	coreAssets := filepath.Join(tmp, "core", "assets", "workflows", "triage")
	cityFormulas := filepath.Join(tmp, "city", "formulas")
	for _, dir := range []string{coreFormulas, coreAssets, cityFormulas} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	formulaText := `
formula = "triage"

[[steps]]
id = "classify"
title = "Classify work"
description_file = "../assets/workflows/triage/classify.md"
`
	if err := os.WriteFile(filepath.Join(coreFormulas, "triage.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	if err := os.WriteFile(filepath.Join(coreAssets, "classify.md"), []byte("core triage instructions"), 0o644); err != nil {
		t.Fatalf("write core asset: %v", err)
	}

	p := NewParser(coreFormulas, cityFormulas)
	formula, err := p.LoadByName("triage")
	if err != nil {
		t.Fatalf("LoadByName(triage): %v", err)
	}
	if got := formula.Steps[0].Description; got != "core triage instructions" {
		t.Fatalf("description = %q, want core asset fallback", got)
	}
}

func TestLoadByNameDescriptionFileKeepsRelativeNonAssetBehavior(t *testing.T) {
	tmp := t.TempDir()
	formulas := filepath.Join(tmp, "pack", "formulas")
	if err := os.MkdirAll(filepath.Join(formulas, "descriptions"), 0o755); err != nil {
		t.Fatalf("mkdir descriptions: %v", err)
	}

	formulaText := `
formula = "relative"

[[steps]]
id = "work"
title = "Do work"
description_file = "descriptions/work.md"
`
	if err := os.WriteFile(filepath.Join(formulas, "relative.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	if err := os.WriteFile(filepath.Join(formulas, "descriptions", "work.md"), []byte("relative instructions"), 0o644); err != nil {
		t.Fatalf("write relative description: %v", err)
	}

	p := NewParser(formulas)
	formula, err := p.LoadByName("relative")
	if err != nil {
		t.Fatalf("LoadByName(relative): %v", err)
	}
	if got := formula.Steps[0].Description; got != "relative instructions" {
		t.Fatalf("description = %q, want relative description file", got)
	}
}

func TestParseFileDescriptionFileResolvesRelativeToSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	packFormulaDir := filepath.Join(dir, "pack", "formulas")
	packPromptDir := filepath.Join(dir, "pack", "prompts")
	cityFormulaDir := filepath.Join(dir, "city", "formulas")
	for _, path := range []string{packFormulaDir, packPromptDir, cityFormulaDir} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
	}

	promptPath := filepath.Join(packPromptDir, "operator.md")
	if err := os.WriteFile(promptPath, []byte("embedded pack prompt\n"), 0o644); err != nil {
		t.Fatalf("write prompt: %v", err)
	}

	formulaPath := filepath.Join(packFormulaDir, "symlink-description.toml")
	formulaText := `formula = "symlink-description"
version = 1

[[steps]]
id = "work"
title = "Work"
description_file = "../prompts/operator.md"
`
	if err := os.WriteFile(formulaPath, []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	linkPath := filepath.Join(cityFormulaDir, "symlink-description.formula.toml")
	if err := os.Symlink(formulaPath, linkPath); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	p := NewParser(cityFormulaDir)
	parsed, err := p.ParseFile(linkPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if len(parsed.Steps) != 1 {
		t.Fatalf("len(Steps) = %d, want 1", len(parsed.Steps))
	}
	if got := parsed.Steps[0].Description; got != "embedded pack prompt\n" {
		t.Fatalf("step description = %q, want embedded pack prompt", got)
	}
}

// TestParseTOMLAtResolvesDescriptionFileRelativeToSourcePath pins that
// ParseTOMLAt anchors a relative description_file to the supplied source path's
// directory even though the draft bytes were never written there — so authoring
// and validation paths can preflight a draft against its eventual on-disk
// location. The strict graph.v2 contract still fails fast when the target is
// missing at that anchor.
func TestParseTOMLAtResolvesDescriptionFileRelativeToSourcePath(t *testing.T) {
	dir := t.TempDir()
	cityFormulas := filepath.Join(dir, "formulas")
	cityPrompts := filepath.Join(dir, "prompts")
	for _, d := range []string{cityFormulas, cityPrompts} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	if err := os.WriteFile(filepath.Join(cityPrompts, "work.md"), []byte("anchored prompt body\n"), 0o644); err != nil {
		t.Fatalf("write prompt: %v", err)
	}

	const draftTemplate = `formula = "anchored"
version = 1
contract = "graph.v2"
type = "workflow"

[[steps]]
id = "work"
title = "Work"
description_file = %q
`
	// srcPath sits in the city formulas dir, but no file is written there; the
	// relative "../prompts/work.md" must still resolve against that directory.
	srcPath := filepath.Join(cityFormulas, "anchored.toml")

	parsed, err := NewParser(cityFormulas).ParseTOMLAt([]byte(fmt.Sprintf(draftTemplate, "../prompts/work.md")), srcPath)
	if err != nil {
		t.Fatalf("ParseTOMLAt: %v", err)
	}
	if got := parsed.Steps[0].Description; got != "anchored prompt body\n" {
		t.Fatalf("step description = %q, want anchored prompt body", got)
	}

	if _, err := NewParser(cityFormulas).ParseTOMLAt([]byte(fmt.Sprintf(draftTemplate, "../prompts/missing.md")), srcPath); err == nil {
		t.Fatal("ParseTOMLAt should fail for a missing strict graph.v2 description_file")
	}
}

func TestLoadByNameDescriptionFileKeepsFormulaLocalAssetsPath(t *testing.T) {
	tmp := t.TempDir()
	coreFormulas := filepath.Join(tmp, "core", "formulas")
	coreAssets := filepath.Join(tmp, "core", "assets")
	cityFormulas := filepath.Join(tmp, "city", "formulas")
	cityAssets := filepath.Join(tmp, "city", "assets")
	formulaLocalAssets := filepath.Join(coreFormulas, "assets")
	for _, dir := range []string{coreFormulas, coreAssets, cityFormulas, cityAssets, formulaLocalAssets} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	formulaText := `
formula = "local-assets"

[[steps]]
id = "work"
title = "Do work"
description_file = "assets/work.md"
`
	if err := os.WriteFile(filepath.Join(coreFormulas, "local-assets.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	if err := os.WriteFile(filepath.Join(formulaLocalAssets, "work.md"), []byte("formula-local assets instructions"), 0o644); err != nil {
		t.Fatalf("write formula-local asset: %v", err)
	}
	if err := os.WriteFile(filepath.Join(coreAssets, "work.md"), []byte("core pack asset instructions"), 0o644); err != nil {
		t.Fatalf("write core asset: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityAssets, "work.md"), []byte("city pack asset instructions"), 0o644); err != nil {
		t.Fatalf("write city asset: %v", err)
	}

	p := NewParser(coreFormulas, cityFormulas)
	formula, err := p.LoadByName("local-assets")
	if err != nil {
		t.Fatalf("LoadByName(local-assets): %v", err)
	}
	if got := formula.Steps[0].Description; got != "formula-local assets instructions" {
		t.Fatalf("description = %q, want formula-local assets path", got)
	}
}

func TestLoadByNameDescriptionFileKeepsAbsoluteAssetsPath(t *testing.T) {
	tmp := t.TempDir()
	formulas := filepath.Join(tmp, "pack", "formulas")
	packAssets := filepath.Join(tmp, "pack", "assets")
	explicitAssets := filepath.Join(tmp, "explicit", "assets")
	for _, dir := range []string{formulas, packAssets, explicitAssets} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	absoluteDescription := filepath.Join(explicitAssets, "work.md")
	formulaText := fmt.Sprintf(`
formula = "absolute-assets"

[[steps]]
id = "work"
title = "Do work"
description_file = %q
`, absoluteDescription)
	if err := os.WriteFile(filepath.Join(formulas, "absolute-assets.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	if err := os.WriteFile(absoluteDescription, []byte("explicit absolute instructions"), 0o644); err != nil {
		t.Fatalf("write absolute description: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packAssets, "work.md"), []byte("pack asset instructions"), 0o644); err != nil {
		t.Fatalf("write pack asset: %v", err)
	}

	p := NewParser(formulas)
	formula, err := p.LoadByName("absolute-assets")
	if err != nil {
		t.Fatalf("LoadByName(absolute-assets): %v", err)
	}
	if got := formula.Steps[0].Description; got != "explicit absolute instructions" {
		t.Fatalf("description = %q, want explicit absolute path", got)
	}
}

func TestLoadByNameDescriptionFileResolvesLoopBody(t *testing.T) {
	tmp := t.TempDir()
	formulas := filepath.Join(tmp, "pack", "formulas")
	descriptions := filepath.Join(formulas, "descriptions")
	if err := os.MkdirAll(descriptions, 0o755); err != nil {
		t.Fatalf("mkdir descriptions: %v", err)
	}

	formulaText := `
formula = "loop-description"

[[steps]]
id = "loop"
title = "Loop"

[steps.loop]
count = 1

[[steps.loop.body]]
id = "work"
title = "Do work"
description_file = "descriptions/work.md"
`
	if err := os.WriteFile(filepath.Join(formulas, "loop-description.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}
	if err := os.WriteFile(filepath.Join(descriptions, "work.md"), []byte("loop body instructions"), 0o644); err != nil {
		t.Fatalf("write loop description: %v", err)
	}

	p := NewParser(formulas)
	formula, err := p.LoadByName("loop-description")
	if err != nil {
		t.Fatalf("LoadByName(loop-description): %v", err)
	}
	if got := formula.Steps[0].Loop.Body[0].Description; got != "loop body instructions" {
		t.Fatalf("loop body description = %q, want resolved description file", got)
	}
}

func TestDescriptionAssetRelPath(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		want   string
		wantOK bool
	}{
		{
			name:   "documented pack asset",
			raw:    "../assets/workflows/review/local-review.md",
			want:   "workflows/review/local-review.md",
			wantOK: true,
		},
		{
			name:   "cleans path inside asset tree",
			raw:    "../assets/workflows/../review/local-review.md",
			want:   "review/local-review.md",
			wantOK: true,
		},
		{
			name: "formula local assets directory",
			raw:  "assets/work.md",
		},
		{
			name: "nested relative assets directory",
			raw:  "nested/assets/work.md",
		},
		{
			name: "absolute assets directory",
			raw:  filepath.Join(string(os.PathSeparator), "tmp", "assets", "work.md"),
		},
		{
			name: "asset root only",
			raw:  "../assets",
		},
		{
			name: "traversal escapes asset tree",
			raw:  "../assets/../work.md",
		},
		{
			name: "empty path",
			raw:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := descriptionAssetRelPath(tt.raw)
			if ok != tt.wantOK || got != tt.want {
				t.Fatalf("descriptionAssetRelPath(%q) = %q, %v; want %q, %v", tt.raw, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestParseFileOversizedDescriptionFileWritesPromptReference(t *testing.T) {
	dir := t.TempDir()
	promptPath := filepath.Join(dir, "operator.md")
	largePrompt := strings.Repeat("large prompt body\n", descriptionFileInlineMaxBytes/16+128)
	if len([]byte(largePrompt)) <= descriptionFileInlineMaxBytes {
		t.Fatalf("test prompt length = %d, want > %d", len([]byte(largePrompt)), descriptionFileInlineMaxBytes)
	}
	if err := os.WriteFile(promptPath, []byte(largePrompt), 0o644); err != nil {
		t.Fatalf("write prompt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "oversized-desc.toml"), []byte(`
formula = "oversized-desc"
version = 1
contract = "graph.v2"
type = "workflow"

[vars]
pack_root = "/tmp/workflows"
pr_url = "https://github.com/example/repo/pull/1"

[[steps]]
id = "work"
title = "Work"
description_file = "operator.md"
`), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	loaded, err := NewParser(dir).LoadByName("oversized-desc")
	if err != nil {
		t.Fatalf("LoadByName: %v", err)
	}
	step := loaded.Steps[0]
	if step.DescriptionFile != "" {
		t.Fatalf("DescriptionFile = %q, want consumed oversized reference", step.DescriptionFile)
	}
	if len(step.Description) >= len(largePrompt) {
		t.Fatalf("Description length = %d, want compact reference shorter than prompt %d", len(step.Description), len(largePrompt))
	}
	for _, want := range []string{
		"External Prompt Required",
		"you MUST read the file",
		"normal runtime and lifecycle protocol",
		"does not replace the startup prompt",
		promptPath,
		"Original formula description_file: `operator.md`",
		"pack_root=\"{{pack_root}}\"",
		"pr_url=\"{{pr_url}}\"",
		"Treat the file contents as the authoritative task prompt",
	} {
		if !strings.Contains(step.Description, want) {
			t.Fatalf("Description missing %q:\n%s", want, step.Description)
		}
	}
	if strings.Contains(step.Description, "large prompt body\nlarge prompt body\n") {
		t.Fatalf("Description unexpectedly inlined oversized prompt:\n%s", step.Description)
	}
}

// TestParseFileOversizedDescriptionFileIncludesUndeclaredReferencedVars
// covers gastownhall/gascity#8311: an oversized description_file's stub
// must list a placeholder for every {{name}} the prompt text references,
// not only the formula's declared [vars] — otherwise a value supplied at
// runtime (--var, rig formula_vars, or routing vars) for an undeclared name
// has no {{pack_root}}-shaped token left in the stub for the later
// substitution pass to fill in, and stays permanently literal.
func TestParseFileOversizedDescriptionFileIncludesUndeclaredReferencedVars(t *testing.T) {
	dir := t.TempDir()
	promptPath := filepath.Join(dir, "operator.md")
	filler := strings.Repeat("large prompt body\n", descriptionFileInlineMaxBytes/16+128)
	largePrompt := "Run `{{pack_root}}/assets/scripts/tool.py --repo {{repo}}`.\n" + filler
	if len([]byte(largePrompt)) <= descriptionFileInlineMaxBytes {
		t.Fatalf("test prompt length = %d, want > %d", len([]byte(largePrompt)), descriptionFileInlineMaxBytes)
	}
	if err := os.WriteFile(promptPath, []byte(largePrompt), 0o644); err != nil {
		t.Fatalf("write prompt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "oversized-undeclared.toml"), []byte(`
formula = "oversized-undeclared"
version = 1
contract = "graph.v2"
type = "workflow"

[vars]
repo = "acme/widgets"

[[steps]]
id = "work"
title = "Work"
description_file = "operator.md"
`), 0o644); err != nil {
		t.Fatalf("write formula: %v", err)
	}

	loaded, err := NewParser(dir).LoadByName("oversized-undeclared")
	if err != nil {
		t.Fatalf("LoadByName: %v", err)
	}
	step := loaded.Steps[0]

	// pack_root is not declared in [vars], but the prompt text references
	// it, so the stub must carry a {{pack_root}} placeholder for the later
	// substitution pass to fill in -- same as the declared var repo does.
	for _, want := range []string{
		`repo="{{repo}}"`,
		`pack_root="{{pack_root}}"`,
	} {
		if !strings.Contains(step.Description, want) {
			t.Fatalf("Description missing %q:\n%s", want, step.Description)
		}
	}

	// End-to-end: the runtime substitution pass (molecule.substituteStepDescription,
	// via formula.Substitute) must actually render the undeclared name once a
	// real value for it is supplied, exactly as it already does for a declared
	// one -- confirming the stub's placeholder, not just its text, is live.
	rendered := Substitute(step.Description, map[string]string{
		"repo":      "acme/widgets",
		"pack_root": "/opt/packs/repro",
	})
	if strings.Contains(rendered, "{{pack_root}}") {
		t.Fatalf("pack_root placeholder was not substituted:\n%s", rendered)
	}
	if !strings.Contains(rendered, `pack_root="/opt/packs/repro"`) {
		t.Fatalf("rendered stub missing substituted pack_root value:\n%s", rendered)
	}
}

func TestValidate_ValidFormula(t *testing.T) {
	formula := &Formula{
		Formula: "mol-valid",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1"},
			{ID: "step2", Title: "Step 2", DependsOn: []string{"step1"}},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed for valid formula: %v", err)
	}
}

// TestValidateInputLifecycleValue pins the closed value set of the
// input_lifecycle declaration: external and graph (in any letter case) are
// valid, anything else is a contextual declaration error (#8870).
func TestValidateInputLifecycleValue(t *testing.T) {
	for _, tc := range []struct {
		name    string
		declared string
		wantErr string
	}{
		{name: "graph", declared: "graph"},
		{name: "external", declared: "external"},
		{name: "uppercase", declared: "Graph"},
		{name: "padded", declared: " graph "},
		{name: "rejected synonym", declared: "self-settled", wantErr: `input_lifecycle: invalid value "self-settled"`},
		{name: "empty-ish value", declared: "external ", wantErr: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &Formula{
				Formula:        "mol-lifecycle",
				Type:           TypeWorkflow,
				InputLifecycle: tc.declared,
				Steps:          []*Step{{ID: "work", Title: "Work"}},
			}
			err := f.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate(%q): %v", tc.declared, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate(%q) error = %v, want %q", tc.declared, err, tc.wantErr)
			}
		})
	}
}

// TestValidateInputLifecycleOnlyOnWorkflowFormulas rejects the declaration on
// expansion and aspect formulas: they materialize no workflow root, so there
// is no root to stamp and no input whose ownership could be declared.
func TestValidateInputLifecycleOnlyOnWorkflowFormulas(t *testing.T) {
	for _, typ := range []Type{TypeExpansion, TypeAspect} {
		t.Run(string(typ), func(t *testing.T) {
			f := &Formula{
				Formula:        "mol-lifecycle-" + string(typ),
				Type:           typ,
				InputLifecycle: "graph",
				Steps:          []*Step{{ID: "work", Title: "Work"}},
			}
			err := f.Validate()
			if err == nil || !strings.Contains(err.Error(), "input_lifecycle") || !strings.Contains(err.Error(), string(typ)) {
				t.Fatalf("Validate(type=%s) error = %v, want an input_lifecycle error naming the %s type", typ, err, typ)
			}
		})
	}
}

func TestValidate_MissingName(t *testing.T) {
	formula := &Formula{
		Type:  TypeWorkflow,
		Steps: []*Step{{ID: "step1", Title: "Step 1"}},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("Validate should fail for formula without name")
	}
}

func TestValidate_DuplicateStepID(t *testing.T) {
	formula := &Formula{
		Formula: "mol-dup",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1"},
			{ID: "step1", Title: "Step 1 again"}, // duplicate
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("Validate should fail for duplicate step IDs")
	}
}

func TestValidate_InvalidDependency(t *testing.T) {
	formula := &Formula{
		Formula: "mol-bad-dep",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1", DependsOn: []string{"nonexistent"}},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("Validate should fail for dependency on nonexistent step")
	}
}

func TestValidate_RequiredWithDefault(t *testing.T) {
	formula := &Formula{
		Formula: "mol-bad-var",
		Type:    TypeWorkflow,
		Vars: map[string]*VarDef{
			"bad": {Required: true, Default: StringPtr("value")}, // can't have both
		},
		Steps: []*Step{{ID: "step1", Title: "Step 1"}},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("Validate should fail for required var with default")
	}
}

func TestValidate_InvalidPriority(t *testing.T) {
	p := 10 // invalid: must be 0-4
	formula := &Formula{
		Formula: "mol-bad-priority",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1", Priority: &p},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("Validate should fail for priority > 4")
	}
}

func TestValidateRetryWorkflowWithoutRequirementUsesLegacySyntax(t *testing.T) {
	formula := &Formula{
		Formula: "mol-legacy-retry",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "work",
				Title: "Do the work",
				Retry: &RetrySpec{MaxAttempts: 2},
			},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Fatalf("Validate failed for legacy retry syntax without compiler requirement: %v", err)
	}
}

func TestValidateOnCompleteWithoutRequirementUsesLegacySyntax(t *testing.T) {
	formula := &Formula{
		Formula: "mol-legacy-fanout",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "survey",
				Title: "Survey",
				OnComplete: &OnCompleteSpec{
					ForEach: "output.items",
					Bond:    "mol-item",
				},
			},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Fatalf("Validate failed for legacy on_complete syntax without compiler requirement: %v", err)
	}
}

func TestValidate_DetachedGraphMetadataRequiresContract(t *testing.T) {
	formula := &Formula{
		Formula: "mol-detached-v1",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:       "work",
				Title:    "Do the work",
				Metadata: map[string]string{"gc.kind": "retry"},
			},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Fatal("Validate should reject detached graph metadata without contract")
	}
	if !strings.Contains(err.Error(), `contract = "graph.v2"`) {
		t.Fatalf("Validate error = %v, want explicit graph.v2 contract guidance", err)
	}
}

func TestValidate_ValidTimeout(t *testing.T) {
	formula := &Formula{
		Formula: "mol-timeout",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "build", Title: "Build", Timeout: "5m", Ralph: validTestRalphSpec()},
			{ID: "test", Title: "Test", Timeout: "10m30s", Ralph: validTestRalphSpec()},
			{ID: "lint", Title: "Lint", Timeout: "300s", Ralph: validTestRalphSpec()},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate should pass for valid timeouts: %v", err)
	}
}

func TestValidate_AllowsUnresolvedTimeoutPlaceholders(t *testing.T) {
	check := validTestRalphSpec()
	check.Check.Timeout = "{{check_timeout}}"
	formula := &Formula{
		Formula: "mol-placeholder-timeout",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1", Timeout: "{step_timeout}", Ralph: check},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Fatalf("Validate should allow unresolved timeout placeholders, got: %v", err)
	}
}

func validTestRalphSpec() *RalphSpec {
	return &RalphSpec{
		MaxAttempts: 1,
		Check: &RalphCheckSpec{
			Mode: "exec",
			Path: "checks/pass.sh",
		},
	}
}

func TestValidate_TimeoutRequiresRalph(t *testing.T) {
	formula := &Formula{
		Formula: "mol-timeout-without-ralph",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1", Timeout: "5m"},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Fatal("Validate should fail for timeout on a non-Ralph step")
	}
	if !strings.Contains(err.Error(), "timeout requires check") {
		t.Fatalf("Validate error = %v, want timeout requires check", err)
	}
}

func TestValidate_InvalidTimeout(t *testing.T) {
	tests := []struct {
		name    string
		timeout string
	}{
		{name: "invalid format", timeout: "not-a-duration"},
		{name: "zero duration", timeout: "0s"},
		{name: "negative duration", timeout: "-5s"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			formula := &Formula{
				Formula: "mol-bad-timeout",
				Type:    TypeWorkflow,
				Steps: []*Step{
					{ID: "step1", Title: "Step 1", Timeout: tt.timeout, Ralph: validTestRalphSpec()},
				},
			}

			err := formula.Validate()
			if err == nil {
				t.Fatalf("Validate should fail for timeout %q", tt.timeout)
			}
		})
	}
}

func TestValidate_InvalidRalphCheckTimeout(t *testing.T) {
	tests := []struct {
		name    string
		timeout string
	}{
		{name: "invalid format", timeout: "bogus"},
		{name: "zero duration", timeout: "0s"},
		{name: "negative duration", timeout: "-5s"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check := validTestRalphSpec()
			check.Check.Timeout = tt.timeout
			formula := &Formula{
				Formula: "mol-bad-check-timeout",
				Type:    TypeWorkflow,
				Steps: []*Step{
					{ID: "step1", Title: "Step 1", Ralph: check},
				},
			}

			err := formula.Validate()
			if err == nil {
				t.Fatalf("Validate should fail for ralph check timeout %q", tt.timeout)
			}
			if !strings.Contains(err.Error(), "timeout") {
				t.Fatalf("Validate error = %v, want timeout error", err)
			}
		})
	}
}

func TestValidate_InvalidTimeoutInChild(t *testing.T) {
	tests := []struct {
		name    string
		timeout string
	}{
		{name: "invalid format", timeout: "bogus"},
		{name: "zero duration", timeout: "0s"},
		{name: "negative duration", timeout: "-5s"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			formula := &Formula{
				Formula: "mol-bad-child-timeout",
				Type:    TypeWorkflow,
				Steps: []*Step{
					{
						ID:    "epic",
						Title: "Epic",
						Children: []*Step{
							{ID: "child1", Title: "Child 1", Timeout: tt.timeout},
						},
					},
				},
			}

			err := formula.Validate()
			if err == nil {
				t.Fatalf("Validate should fail for child timeout %q", tt.timeout)
			}
		})
	}
}

func TestValidate_InvalidTimeoutInLoopBody(t *testing.T) {
	formula := &Formula{
		Formula: "mol-bad-loop-timeout",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "loop",
				Title: "Loop",
				Loop: &LoopSpec{
					Count: 1,
					Body: []*Step{
						{
							ID:      "check",
							Title:   "Check",
							Timeout: "bogus",
							Ralph:   validTestRalphSpec(),
						},
					},
				},
			},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Fatal("Validate should fail for invalid timeout in loop body")
	}
	if !strings.Contains(err.Error(), "invalid timeout") {
		t.Fatalf("Validate error = %v, want invalid timeout", err)
	}
}

func TestValidate_LoopBodyTimeoutAllowsLoopVariable(t *testing.T) {
	formula := &Formula{
		Formula: "mol-loop-timeout-var",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "loop",
				Title: "Loop",
				Loop: &LoopSpec{
					Range: "1..2",
					Var:   "seconds",
					Body: []*Step{
						{
							ID:      "check",
							Title:   "Check",
							Timeout: "{seconds}s",
							Ralph:   validTestRalphSpec(),
						},
					},
				},
			},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Fatalf("Validate failed for loop-variable timeout: %v", err)
	}
}

func TestValidate_ChildSteps(t *testing.T) {
	formula := &Formula{
		Formula: "mol-children",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "epic1",
				Title: "Epic 1",
				Children: []*Step{
					{ID: "child1", Title: "Child 1"},
					{ID: "child2", Title: "Child 2", DependsOn: []string{"child1"}},
				},
			},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed for valid nested formula: %v", err)
	}
}

func TestValidate_ChildStepsInvalidDependsOn(t *testing.T) {
	formula := &Formula{
		Formula: "mol-bad-child-dep",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "epic1",
				Title: "Epic 1",
				Children: []*Step{
					{ID: "child1", Title: "Child 1"},
					{ID: "child2", Title: "Child 2", DependsOn: []string{"nonexistent"}},
				},
			},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("Validate should fail for child depends_on referencing unknown step")
	}
}

func TestValidate_ChildStepsInvalidPriority(t *testing.T) {
	p := 10 // invalid
	formula := &Formula{
		Formula: "mol-bad-child-priority",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "epic1",
				Title: "Epic 1",
				Children: []*Step{
					{ID: "child1", Title: "Child 1", Priority: &p},
				},
			},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("Validate should fail for child with invalid priority")
	}
}

func TestValidate_BondPoints(t *testing.T) {
	formula := &Formula{
		Formula: "mol-compose",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1"},
			{ID: "step2", Title: "Step 2"},
		},
		Compose: &ComposeRules{
			BondPoints: []*BondPoint{
				{ID: "after-step1", AfterStep: "step1"},
				{ID: "before-step2", BeforeStep: "step2"},
			},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed for valid bond points: %v", err)
	}
}

func TestValidate_BondPointBothAnchors(t *testing.T) {
	formula := &Formula{
		Formula: "mol-bad-bond",
		Type:    TypeWorkflow,
		Steps:   []*Step{{ID: "step1", Title: "Step 1"}},
		Compose: &ComposeRules{
			BondPoints: []*BondPoint{
				{ID: "bad", AfterStep: "step1", BeforeStep: "step1"}, // can't have both
			},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("Validate should fail for bond point with both after_step and before_step")
	}
}

func TestExtractVariables(t *testing.T) {
	formula := &Formula{
		Formula:     "mol-vars",
		Description: "Build {{project}} for {{env}}",
		Steps: []*Step{
			{ID: "s1", Title: "Deploy {{project}} to {{env}}"},
			{ID: "s2", Title: "Notify {{owner}}"},
		},
	}

	vars := ExtractVariables(formula)
	want := map[string]bool{"project": true, "env": true, "owner": true}

	if len(vars) != len(want) {
		t.Errorf("ExtractVariables found %d vars, want %d", len(vars), len(want))
	}
	for _, v := range vars {
		if !want[v] {
			t.Errorf("Unexpected variable: %q", v)
		}
	}
}

func TestSubstitute(t *testing.T) {
	tests := []struct {
		input string
		vars  map[string]string
		want  string
	}{
		{
			input: "Deploy {{project}} to {{env}}",
			vars:  map[string]string{"project": "myapp", "env": "prod"},
			want:  "Deploy myapp to prod",
		},
		{
			input: "{{name}} version {{version}}",
			vars:  map[string]string{"name": "beads"},
			want:  "beads version {{version}}", // unresolved kept
		},
		{
			input: "No variables here",
			vars:  map[string]string{"unused": "value"},
			want:  "No variables here",
		},
	}

	for _, tt := range tests {
		got := Substitute(tt.input, tt.vars)
		if got != tt.want {
			t.Errorf("Substitute(%q, %v) = %q, want %q", tt.input, tt.vars, got, tt.want)
		}
	}
}

func TestValidateVars(t *testing.T) {
	formula := &Formula{
		Formula: "mol-vars",
		Vars: map[string]*VarDef{
			"required_var": {Required: true},
			"enum_var":     {Enum: []string{"a", "b", "c"}},
			"pattern_var":  {Pattern: `^[a-z]+$`},
			"optional_var": {Default: StringPtr("default")},
		},
	}

	tests := []struct {
		name    string
		values  map[string]string
		wantErr bool
	}{
		{
			name:    "missing required",
			values:  map[string]string{},
			wantErr: true,
		},
		{
			name:    "all provided",
			values:  map[string]string{"required_var": "value"},
			wantErr: false,
		},
		{
			name:    "valid enum",
			values:  map[string]string{"required_var": "x", "enum_var": "a"},
			wantErr: false,
		},
		{
			name:    "invalid enum",
			values:  map[string]string{"required_var": "x", "enum_var": "invalid"},
			wantErr: true,
		},
		{
			name:    "valid pattern",
			values:  map[string]string{"required_var": "x", "pattern_var": "abc"},
			wantErr: false,
		},
		{
			name:    "invalid pattern",
			values:  map[string]string{"required_var": "x", "pattern_var": "123"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateVars(formula, tt.values)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateVars() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, ErrVarValidation) {
				t.Errorf("ValidateVars() error = %v, want ErrVarValidation", err)
			}
		})
	}
}

func TestCheckResidualVars(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{name: "no placeholders", input: "Step A: implement auth", want: nil},
		{name: "all resolved", input: "Implement auth for CLOUD-123", want: nil},
		{name: "one unresolved", input: "[CLOUD-123] Implement: {{feature}}", want: []string{"feature"}},
		{name: "multiple unresolved", input: "[{{epic}}] Review: {{feature}}", want: []string{"epic", "feature"}},
		{name: "empty string", input: "", want: nil},
		{name: "only placeholder", input: "{{title}}", want: []string{"title"}},
		{name: "deduplicates repeated", input: "[{{epic}}] {{epic}} review", want: []string{"epic"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CheckResidualVars(tt.input)
			if len(got) != len(tt.want) {
				t.Errorf("CheckResidualVars(%q) = %v, want %v", tt.input, got, tt.want)
				return
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("CheckResidualVars(%q)[%d] = %q, want %q", tt.input, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestCheckResidualTimeoutVars(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{name: "no placeholders", input: "5m", want: nil},
		{name: "double brace", input: "{{timeout}}", want: []string{"timeout"}},
		{name: "single brace", input: "{step_timeout}", want: []string{"step_timeout"}},
		{name: "mixed", input: "{{timeout}}-{fallback}", want: []string{"timeout", "fallback"}},
		{name: "dedupes across syntaxes", input: "{{timeout}}/{timeout}", want: []string{"timeout"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CheckResidualTimeoutVars(tt.input)
			if len(got) != len(tt.want) {
				t.Fatalf("CheckResidualTimeoutVars(%q) = %v, want %v", tt.input, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("CheckResidualTimeoutVars(%q)[%d] = %q, want %q", tt.input, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestApplyDefaults(t *testing.T) {
	formula := &Formula{
		Formula: "mol-defaults",
		Vars: map[string]*VarDef{
			"with_default":    {Default: StringPtr("default_value")},
			"without_default": {},
		},
	}

	values := map[string]string{"without_default": "provided"}
	result := ApplyDefaults(formula, values)

	if result["with_default"] != "default_value" {
		t.Errorf("with_default = %q, want 'default_value'", result["with_default"])
	}
	if result["without_default"] != "provided" {
		t.Errorf("without_default = %q, want 'provided'", result["without_default"])
	}
}

func TestParseFile_AndResolve(t *testing.T) {
	// Create temp directory with test formulas
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, ".beads", "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Write parent formula
	parent := `{
  "formula": "base-workflow",
  "version": 1,
  "type": "workflow",
  "vars": {
    "project": {
      "description": "Project name",
      "required": true
    }
  },
  "steps": [
    {"id": "init", "title": "Initialize {{project}}"}
  ]
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "base-workflow.formula.json"), []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	// Write child formula that extends parent
	child := `{
  "formula": "extended-workflow",
  "version": 1,
  "type": "workflow",
  "extends": ["base-workflow"],
  "vars": {
    "env": {
      "default": "dev"
    }
  },
  "steps": [
    {"id": "deploy", "title": "Deploy {{project}} to {{env}}", "depends_on": ["init"]}
  ]
}`
	childPath := filepath.Join(formulaDir, "extended-workflow.formula.json")
	if err := os.WriteFile(childPath, []byte(child), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	// Parse and resolve
	p := NewParser(formulaDir)
	formula, err := p.ParseFile(childPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	resolved, err := p.Resolve(formula)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	// Check inheritance
	if len(resolved.Vars) != 2 {
		t.Errorf("len(Vars) = %d, want 2 (inherited + child)", len(resolved.Vars))
	}
	if resolved.Vars["project"] == nil {
		t.Error("inherited var 'project' not found")
	}
	if resolved.Vars["env"] == nil {
		t.Error("child var 'env' not found")
	}

	// Check steps (parent + child)
	if len(resolved.Steps) != 2 {
		t.Errorf("len(Steps) = %d, want 2", len(resolved.Steps))
	}
	if resolved.Steps[0].ID != "init" {
		t.Errorf("Steps[0].ID = %q, want 'init' (inherited)", resolved.Steps[0].ID)
	}
	if resolved.Steps[1].ID != "deploy" {
		t.Errorf("Steps[1].ID = %q, want 'deploy' (child)", resolved.Steps[1].ID)
	}
}

func TestResolve_InheritsGraphContractFromParent(t *testing.T) {
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, ".beads", "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	parent := `{
  "formula": "graph-parent",
  "version": 2,
  "type": "workflow",
  "contract": "graph.v2",
  "steps": [
    {"id": "init", "title": "Initialize"}
  ]
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "graph-parent.formula.json"), []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	child := `{
  "formula": "graph-child",
  "version": 2,
  "type": "workflow",
  "extends": ["graph-parent"],
  "steps": [
    {"id": "follow-up", "title": "Follow up", "depends_on": ["init"]}
  ]
}`
	childPath := filepath.Join(formulaDir, "graph-child.formula.json")
	if err := os.WriteFile(childPath, []byte(child), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	p := NewParser(formulaDir)
	formula, err := p.ParseFile(childPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	resolved, err := p.Resolve(formula)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := resolved.Contract; got != "graph.v2" {
		t.Fatalf("resolved.Contract = %q, want graph.v2", got)
	}
}

// TestResolveInputLifecycleInheritance pins the extends semantics of the
// input_lifecycle declaration (#8870): the child's explicit declaration wins,
// otherwise the first declaring parent wins — including an explicit child
// external overriding a parent graph.
func TestResolveInputLifecycleInheritance(t *testing.T) {
	for _, tc := range []struct {
		name        string
		child       string
		parentA     string
		parentB     string
		wantResolve string
	}{
		{
			name:        "child declares graph",
			child:       "graph",
			wantResolve: "graph",
		},
		{
			name:        "child external overrides parent graph",
			child:       "external",
			parentA:     "graph",
			wantResolve: "external",
		},
		{
			name:        "first declaring parent wins",
			parentA:     "graph",
			parentB:     "external",
			wantResolve: "graph",
		},
		{
			name:        "undeclared stays undeclared",
			wantResolve: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			formulaDir := filepath.Join(dir, ".beads", "formulas")
			if err := os.MkdirAll(formulaDir, 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			writeLifecycleExtendsFormula := func(name, lifecycle string, extends ...string) string {
				content := `{
  "formula": "` + name + `",
  "version": 2,
  "type": "workflow",
  "requires": {"formula_compiler": ">=2.1.0"},`
				if lifecycle != "" {
					content += ` "input_lifecycle": "` + lifecycle + `",`
				}
				if len(extends) > 0 {
					quoted := make([]string, 0, len(extends))
					for _, parent := range extends {
						quoted = append(quoted, `"`+parent+`"`)
					}
					content += ` "extends": [` + strings.Join(quoted, ", ") + `],`
				}
				content += `
  "steps": [
    {"id": "` + name + `-work", "title": "Work"}
  ]
}`
				path := filepath.Join(formulaDir, name+".formula.json")
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", name, err)
				}
				return path
			}

			parents := make([]string, 0, 2)
			if tc.parentA != "" {
				parents = append(parents, "lifecycle-parent-a")
				writeLifecycleExtendsFormula("lifecycle-parent-a", tc.parentA)
			}
			if tc.parentB != "" {
				parents = append(parents, "lifecycle-parent-b")
				writeLifecycleExtendsFormula("lifecycle-parent-b", tc.parentB)
			}
			childPath := writeLifecycleExtendsFormula("lifecycle-child", tc.child, parents...)

			p := NewParser(formulaDir)
			f, err := p.ParseFile(childPath)
			if err != nil {
				t.Fatalf("ParseFile: %v", err)
			}
			resolved, err := p.Resolve(f)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if got := resolved.InputLifecycle; got != tc.wantResolve {
				t.Fatalf("resolved.InputLifecycle = %q, want %q", got, tc.wantResolve)
			}
		})
	}
}

func TestResolve_PreservesChildCatalogWithoutInheritingParentCatalog(t *testing.T) {
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, ".beads", "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	parent := `{
  "formula": "catalog-parent",
  "version": 1,
  "type": "workflow",
  "catalog": {
    "name": "catalog-parent",
    "description": "Parent workflow"
  },
  "steps": [
    {"id": "parent", "title": "Parent"}
  ]
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "catalog-parent.formula.json"), []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	childWithCatalog := `{
  "formula": "catalog-child",
  "version": 1,
  "type": "workflow",
  "extends": ["catalog-parent"],
  "catalog": {
    "name": "catalog-child",
    "description": "Child workflow"
  },
  "steps": [
    {"id": "child", "title": "Child"}
  ]
}`
	childWithCatalogPath := filepath.Join(formulaDir, "catalog-child.formula.json")
	if err := os.WriteFile(childWithCatalogPath, []byte(childWithCatalog), 0o644); err != nil {
		t.Fatalf("write child with catalog: %v", err)
	}

	childWithoutCatalog := `{
  "formula": "internal-child",
  "version": 1,
  "type": "workflow",
  "extends": ["catalog-parent"],
  "steps": [
    {"id": "child", "title": "Child"}
  ]
}`
	childWithoutCatalogPath := filepath.Join(formulaDir, "internal-child.formula.json")
	if err := os.WriteFile(childWithoutCatalogPath, []byte(childWithoutCatalog), 0o644); err != nil {
		t.Fatalf("write child without catalog: %v", err)
	}

	p := NewParser(formulaDir)
	parsedWithCatalog, err := p.ParseFile(childWithCatalogPath)
	if err != nil {
		t.Fatalf("ParseFile child with catalog: %v", err)
	}
	resolvedWithCatalog, err := p.Resolve(parsedWithCatalog)
	if err != nil {
		t.Fatalf("Resolve child with catalog: %v", err)
	}
	if resolvedWithCatalog.Catalog == nil {
		t.Fatalf("resolved child catalog is nil")
	}
	if got := resolvedWithCatalog.Catalog.Name; got != "catalog-child" {
		t.Fatalf("resolved child catalog name = %q, want catalog-child", got)
	}
	if got := resolvedWithCatalog.Catalog.Description; got != "Child workflow" {
		t.Fatalf("resolved child catalog description = %q, want Child workflow", got)
	}

	parsedWithoutCatalog, err := p.ParseFile(childWithoutCatalogPath)
	if err != nil {
		t.Fatalf("ParseFile child without catalog: %v", err)
	}
	resolvedWithoutCatalog, err := p.Resolve(parsedWithoutCatalog)
	if err != nil {
		t.Fatalf("Resolve child without catalog: %v", err)
	}
	if resolvedWithoutCatalog.Catalog != nil {
		t.Fatalf("resolved child without catalog inherited %+v, want nil", resolvedWithoutCatalog.Catalog)
	}
}

func TestResolve_ExpansionExtendsPreservesTemplateAndInheritedContract(t *testing.T) {
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, ".beads", "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	parent := `{
  "formula": "graph-expansion-parent",
  "version": 2,
  "type": "expansion",
  "contract": "graph.v2"
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "graph-expansion-parent.formula.json"), []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	child := `{
  "formula": "graph-expansion-child",
  "version": 2,
  "type": "expansion",
  "extends": ["graph-expansion-parent"],
  "template": [
    {
      "id": "{target}.attempt",
      "title": "Attempt",
      "retry": {"max_attempts": 2}
    }
  ]
}`
	childPath := filepath.Join(formulaDir, "graph-expansion-child.formula.json")
	if err := os.WriteFile(childPath, []byte(child), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	p := NewParser(formulaDir)
	formula, err := p.ParseFile(childPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	resolved, err := p.Resolve(formula)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := resolved.Contract; got != "graph.v2" {
		t.Fatalf("resolved.Contract = %q, want graph.v2", got)
	}
	if len(resolved.Template) != 1 {
		t.Fatalf("len(resolved.Template) = %d, want 1", len(resolved.Template))
	}
	if got := resolved.Template[0].ID; got != "{target}.attempt" {
		t.Fatalf("resolved.Template[0].ID = %q, want {target}.attempt", got)
	}
	if resolved.Template[0].Retry == nil {
		t.Fatal("resolved.Template[0].Retry = nil, want retry spec preserved")
	}
}

func TestResolve_ExpansionExtendsInheritsParentTemplateAndChildOverrides(t *testing.T) {
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, ".beads", "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	parent := `{
  "formula": "template-parent",
  "version": 2,
  "type": "expansion",
  "contract": "graph.v2",
  "template": [
    {"id": "{target}.prepare", "title": "Prepare"},
    {"id": "{target}.shared", "title": "Parent shared"}
  ]
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "template-parent.formula.json"), []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	child := `{
  "formula": "template-child",
  "version": 2,
  "type": "expansion",
  "extends": ["template-parent"],
  "template": [
    {"id": "{target}.shared", "title": "Child shared"}
  ]
}`
	childPath := filepath.Join(formulaDir, "template-child.formula.json")
	if err := os.WriteFile(childPath, []byte(child), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	p := NewParser(formulaDir)
	formula, err := p.ParseFile(childPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	resolved, err := p.Resolve(formula)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(resolved.Template) != 2 {
		t.Fatalf("len(resolved.Template) = %d, want 2", len(resolved.Template))
	}
	if got := resolved.Template[0].ID; got != "{target}.prepare" {
		t.Fatalf("resolved.Template[0].ID = %q, want {target}.prepare", got)
	}
	if got := resolved.Template[1].Title; got != "Child shared" {
		t.Fatalf("resolved.Template[1].Title = %q, want Child shared", got)
	}
}

func TestResolve_CircularExtends(t *testing.T) {
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, ".beads", "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Write formulas that extend each other (cycle)
	formulaA := `{
  "formula": "cycle-a",
  "version": 1,
  "type": "workflow",
  "extends": ["cycle-b"],
  "steps": [{"id": "a", "title": "A"}]
}`
	formulaB := `{
  "formula": "cycle-b",
  "version": 1,
  "type": "workflow",
  "extends": ["cycle-a"],
  "steps": [{"id": "b", "title": "B"}]
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "cycle-a.formula.json"), []byte(formulaA), 0o644); err != nil {
		t.Fatalf("write a: %v", err)
	}
	if err := os.WriteFile(filepath.Join(formulaDir, "cycle-b.formula.json"), []byte(formulaB), 0o644); err != nil {
		t.Fatalf("write b: %v", err)
	}

	p := NewParser(formulaDir)
	formula, err := p.ParseFile(filepath.Join(formulaDir, "cycle-a.formula.json"))
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	_, err = p.Resolve(formula)
	if err == nil {
		t.Error("Resolve should fail for circular extends")
	}

	// Verify the error message shows the full cycle chain
	errStr := err.Error()
	if !strings.Contains(errStr, "cycle-a") {
		t.Errorf("error should mention cycle-a: %v", err)
	}
	if !strings.Contains(errStr, "cycle-b") {
		t.Errorf("error should mention cycle-b: %v", err)
	}
	if !strings.Contains(errStr, "->") {
		t.Errorf("error should show cycle chain with '->': %v", err)
	}
}

func TestGetStepByID(t *testing.T) {
	formula := &Formula{
		Formula: "mol-nested",
		Steps: []*Step{
			{
				ID:    "epic1",
				Title: "Epic 1",
				Children: []*Step{
					{ID: "child1", Title: "Child 1"},
					{
						ID:    "child2",
						Title: "Child 2",
						Children: []*Step{
							{ID: "grandchild", Title: "Grandchild"},
						},
					},
				},
			},
			{ID: "step2", Title: "Step 2"},
		},
	}

	tests := []struct {
		id   string
		want string
	}{
		{"epic1", "Epic 1"},
		{"child1", "Child 1"},
		{"grandchild", "Grandchild"},
		{"step2", "Step 2"},
		{"nonexistent", ""},
	}

	for _, tt := range tests {
		step := formula.GetStepByID(tt.id)
		if tt.want == "" {
			if step != nil {
				t.Errorf("GetStepByID(%q) = %v, want nil", tt.id, step)
			}
		} else {
			if step == nil || step.Title != tt.want {
				t.Errorf("GetStepByID(%q).Title = %v, want %q", tt.id, step, tt.want)
			}
		}
	}
}

func TestType_IsValid(t *testing.T) {
	tests := []struct {
		t    Type
		want bool
	}{
		{TypeWorkflow, true},
		{TypeExpansion, true},
		{TypeAspect, true},
		{"invalid", false},
		{"", false},
	}

	for _, tt := range tests {
		if got := tt.t.IsValid(); got != tt.want {
			t.Errorf("%q.IsValid() = %v, want %v", tt.t, got, tt.want)
		}
	}
}

// TestValidate_NeedsField tests validation of the needs field (bd-hr39)
func TestValidate_NeedsField(t *testing.T) {
	// Valid needs reference
	formula := &Formula{
		Formula: "mol-needs",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1"},
			{ID: "step2", Title: "Step 2", Needs: []string{"step1"}},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed for valid needs reference: %v", err)
	}

	// Invalid needs reference
	formulaBad := &Formula{
		Formula: "mol-bad-needs",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1"},
			{ID: "step2", Title: "Step 2", Needs: []string{"nonexistent"}},
		},
	}

	err := formulaBad.Validate()
	if err == nil {
		t.Error("Validate should fail for needs referencing unknown step")
	}
}

// TestValidate_WaitsForField tests validation of the waits_for field (bd-j4cr)
func TestValidate_WaitsForField(t *testing.T) {
	// Valid waits_for value
	formula := &Formula{
		Formula: "mol-waits-for",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "fanout", Title: "Fanout"},
			{ID: "aggregate", Title: "Aggregate", Needs: []string{"fanout"}, WaitsFor: "all-children"},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed for valid waits_for: %v", err)
	}

	// Invalid waits_for value
	formulaBad := &Formula{
		Formula: "mol-bad-waits-for",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1", WaitsFor: "invalid-gate"},
		},
	}

	err := formulaBad.Validate()
	if err == nil {
		t.Error("Validate should fail for invalid waits_for value")
	}
}

// TestValidate_WaitsForChildrenOf tests the children-of(step) syntax (gt-8tmz.38)
func TestValidate_WaitsForChildrenOf(t *testing.T) {
	// Valid children-of() syntax
	formula := &Formula{
		Formula: "mol-children-of",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "survey-workers", Title: "Survey Workers"},
			{ID: "aggregate", Title: "Aggregate", Needs: []string{"survey-workers"}, WaitsFor: "children-of(survey-workers)"},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed for valid children-of(): %v", err)
	}

	// Invalid: reference to unknown step
	formulaBad := &Formula{
		Formula: "mol-bad-children-of",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1", WaitsFor: "children-of(unknown-step)"},
		},
	}

	if err := formulaBad.Validate(); err == nil {
		t.Error("Validate should fail for children-of() with unknown step")
	}

	// Invalid: empty step ID
	formulaEmpty := &Formula{
		Formula: "mol-empty-children-of",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{ID: "step1", Title: "Step 1", WaitsFor: "children-of()"},
		},
	}

	if err := formulaEmpty.Validate(); err == nil {
		t.Error("Validate should fail for children-of() with empty step ID")
	}
}

// TestParseWaitsFor tests the ParseWaitsFor helper function (gt-8tmz.38)
func TestParseWaitsFor(t *testing.T) {
	tests := []struct {
		input     string
		wantGate  string
		wantSpawn string
		wantNil   bool
	}{
		{"", "", "", true},
		{"all-children", "all-children", "", false},
		{"any-children", "any-children", "", false},
		{"children-of(survey)", "all-children", "survey", false},
		{"children-of(my-step)", "all-children", "my-step", false},
		{"invalid", "", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			spec := ParseWaitsFor(tt.input)
			if tt.wantNil {
				if spec != nil {
					t.Errorf("ParseWaitsFor(%q) = %+v, want nil", tt.input, spec)
				}
				return
			}
			if spec == nil {
				t.Fatalf("ParseWaitsFor(%q) = nil, want non-nil", tt.input)
			}
			if spec.Gate != tt.wantGate {
				t.Errorf("ParseWaitsFor(%q).Gate = %q, want %q", tt.input, spec.Gate, tt.wantGate)
			}
			if spec.SpawnerID != tt.wantSpawn {
				t.Errorf("ParseWaitsFor(%q).SpawnerID = %q, want %q", tt.input, spec.SpawnerID, tt.wantSpawn)
			}
		})
	}
}

// TestValidate_ChildNeedsAndWaitsFor tests needs and waits_for in child steps
func TestValidate_ChildNeedsAndWaitsFor(t *testing.T) {
	formula := &Formula{
		Formula: "mol-child-fields",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "epic1",
				Title: "Epic 1",
				Children: []*Step{
					{ID: "child1", Title: "Child 1"},
					{ID: "child2", Title: "Child 2", Needs: []string{"child1"}, WaitsFor: "any-children"},
				},
			},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed for valid child needs/waits_for: %v", err)
	}

	// Invalid child needs
	formulaBadNeeds := &Formula{
		Formula: "mol-bad-child-needs",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "epic1",
				Title: "Epic 1",
				Children: []*Step{
					{ID: "child1", Title: "Child 1", Needs: []string{"nonexistent"}},
				},
			},
		},
	}

	if err := formulaBadNeeds.Validate(); err == nil {
		t.Error("Validate should fail for child with invalid needs reference")
	}

	// Invalid child waits_for
	formulaBadWaitsFor := &Formula{
		Formula: "mol-bad-child-waits-for",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "epic1",
				Title: "Epic 1",
				Children: []*Step{
					{ID: "child1", Title: "Child 1", WaitsFor: "bad-value"},
				},
			},
		},
	}

	if err := formulaBadWaitsFor.Validate(); err == nil {
		t.Error("Validate should fail for child with invalid waits_for")
	}
}

// TestParse_NeedsAndWaitsFor tests JSON parsing of needs and waits_for fields
func TestParse_NeedsAndWaitsFor(t *testing.T) {
	jsonData := `{
  "formula": "mol-deacon",
  "version": 1,
  "type": "workflow",
  "steps": [
    {"id": "inbox-check", "title": "Check inbox"},
    {"id": "health-scan", "title": "Check health", "needs": ["inbox-check"]},
    {"id": "aggregate", "title": "Aggregate results", "needs": ["health-scan"], "waits_for": "all-children"}
  ]
}`
	p := NewParser()
	formula, err := p.Parse([]byte(jsonData))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	// Validate parsed formula
	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed: %v", err)
	}

	// Check needs field
	if len(formula.Steps[1].Needs) != 1 || formula.Steps[1].Needs[0] != "inbox-check" {
		t.Errorf("Steps[1].Needs = %v, want [inbox-check]", formula.Steps[1].Needs)
	}

	// Check waits_for field
	if formula.Steps[2].WaitsFor != "all-children" {
		t.Errorf("Steps[2].WaitsFor = %q, want 'all-children'", formula.Steps[2].WaitsFor)
	}
}

// gt-8tmz.8: Tests for on_complete/for-each runtime expansion

func TestParse_OnComplete(t *testing.T) {
	jsonData := `{
  "formula": "mol-patrol",
  "version": 1,
  "type": "workflow",
  "steps": [
    {
      "id": "survey-workers",
      "title": "Survey workers",
      "on_complete": {
        "for_each": "output.polecats",
        "bond": "mol-polecat-arm",
        "vars": {
          "polecat_name": "{item.name}",
          "rig": "{item.rig}"
        },
        "parallel": true
      }
    },
    {
      "id": "aggregate",
      "title": "Aggregate results",
      "needs": ["survey-workers"],
      "waits_for": "all-children"
    }
  ]
}`
	p := NewParser()
	formula, err := p.Parse([]byte(jsonData))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	// Validate parsed formula
	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed: %v", err)
	}

	// Check on_complete field
	oc := formula.Steps[0].OnComplete
	if oc == nil {
		t.Fatal("Steps[0].OnComplete is nil")
	}
	if oc.ForEach != "output.polecats" {
		t.Errorf("ForEach = %q, want 'output.polecats'", oc.ForEach)
	}
	if oc.Bond != "mol-polecat-arm" {
		t.Errorf("Bond = %q, want 'mol-polecat-arm'", oc.Bond)
	}
	if len(oc.Vars) != 2 {
		t.Errorf("len(Vars) = %d, want 2", len(oc.Vars))
	}
	if oc.Vars["polecat_name"] != "{item.name}" {
		t.Errorf("Vars[polecat_name] = %q, want '{item.name}'", oc.Vars["polecat_name"])
	}
	if !oc.Parallel {
		t.Error("Parallel should be true")
	}
}

func TestValidate_OnComplete_Valid(t *testing.T) {
	formula := &Formula{
		Formula: "mol-valid",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "survey",
				Title: "Survey",
				OnComplete: &OnCompleteSpec{
					ForEach: "output.items",
					Bond:    "mol-item",
				},
			},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed for valid on_complete: %v", err)
	}
}

func TestValidate_OnComplete_MissingBond(t *testing.T) {
	formula := &Formula{
		Formula: "mol-invalid",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "survey",
				Title: "Survey",
				OnComplete: &OnCompleteSpec{
					ForEach: "output.items",
					// Bond is missing
				},
			},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("expected validation error for missing bond")
	}
	if !strings.Contains(err.Error(), "bond is required") {
		t.Errorf("expected 'bond is required' error, got: %v", err)
	}
}

func TestValidate_OnComplete_MissingForEach(t *testing.T) {
	formula := &Formula{
		Formula: "mol-invalid",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "survey",
				Title: "Survey",
				OnComplete: &OnCompleteSpec{
					Bond: "mol-item",
					// ForEach is missing
				},
			},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("expected validation error for missing for_each")
	}
	if !strings.Contains(err.Error(), "for_each is required") {
		t.Errorf("expected 'for_each is required' error, got: %v", err)
	}
}

func TestValidate_OnComplete_InvalidForEachPath(t *testing.T) {
	formula := &Formula{
		Formula: "mol-invalid",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "survey",
				Title: "Survey",
				OnComplete: &OnCompleteSpec{
					ForEach: "items", // Should start with "output."
					Bond:    "mol-item",
				},
			},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("expected validation error for invalid for_each path")
	}
	if !strings.Contains(err.Error(), "must start with 'output.'") {
		t.Errorf("expected 'must start with output.' error, got: %v", err)
	}
}

func TestValidate_OnComplete_ParallelAndSequential(t *testing.T) {
	formula := &Formula{
		Formula: "mol-invalid",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "survey",
				Title: "Survey",
				OnComplete: &OnCompleteSpec{
					ForEach:    "output.items",
					Bond:       "mol-item",
					Parallel:   true,
					Sequential: true, // Can't have both
				},
			},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Error("expected validation error for parallel + sequential")
	}
	if !strings.Contains(err.Error(), "cannot set both parallel and sequential") {
		t.Errorf("expected 'cannot set both' error, got: %v", err)
	}
}

func TestValidate_OnComplete_Sequential(t *testing.T) {
	formula := &Formula{
		Formula: "mol-valid",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "process-queue",
				Title: "Process queue",
				OnComplete: &OnCompleteSpec{
					ForEach:    "output.branches",
					Bond:       "mol-merge",
					Sequential: true,
				},
			},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed for sequential on_complete: %v", err)
	}
}

func TestValidate_OnComplete_InChildren(t *testing.T) {
	formula := &Formula{
		Formula: "mol-valid",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "parent",
				Title: "Parent",
				Children: []*Step{
					{
						ID:    "child",
						Title: "Child",
						OnComplete: &OnCompleteSpec{
							ForEach: "output.items",
							Bond:    "mol-item",
						},
					},
				},
			},
		},
	}

	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed for on_complete in child: %v", err)
	}
}

// bd-4bt1: Tests for gate field parsing

func TestParse_GateField(t *testing.T) {
	jsonData := `{
  "formula": "mol-release",
  "version": 1,
  "type": "workflow",
  "steps": [
    {
      "id": "run-tests",
      "title": "Run CI tests",
      "gate": {
        "type": "gh:run",
        "id": "ci-tests",
        "timeout": "1h"
      }
    },
    {"id": "deploy", "title": "Deploy to prod", "depends_on": ["run-tests"]}
  ]
}`
	p := NewParser()
	formula, err := p.Parse([]byte(jsonData))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	// Validate parsed formula
	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed: %v", err)
	}

	// Check gate field
	gate := formula.Steps[0].Gate
	if gate == nil {
		t.Fatal("Steps[0].Gate is nil")
	}
	if gate.Type != "gh:run" {
		t.Errorf("Gate.Type = %q, want 'gh:run'", gate.Type)
	}
	if gate.ID != "ci-tests" {
		t.Errorf("Gate.ID = %q, want 'ci-tests'", gate.ID)
	}
	if gate.Timeout != "1h" {
		t.Errorf("Gate.Timeout = %q, want '1h'", gate.Timeout)
	}
}

func TestParse_GateFieldTOML(t *testing.T) {
	tomlData := `
formula = "mol-release"
version = 1
type = "workflow"

[[steps]]
id = "wait-for-approval"
title = "Wait for human approval"
[steps.gate]
type = "human"
timeout = "24h"

[[steps]]
id = "proceed"
title = "Proceed after approval"
depends_on = ["wait-for-approval"]
`
	p := NewParser()
	formula, err := p.ParseTOML([]byte(tomlData))
	if err != nil {
		t.Fatalf("ParseTOML failed: %v", err)
	}

	// Validate parsed formula
	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed: %v", err)
	}

	// Check gate field
	gate := formula.Steps[0].Gate
	if gate == nil {
		t.Fatal("Steps[0].Gate is nil")
	}
	if gate.Type != "human" {
		t.Errorf("Gate.Type = %q, want 'human'", gate.Type)
	}
	if gate.Timeout != "24h" {
		t.Errorf("Gate.Timeout = %q, want '24h'", gate.Timeout)
	}
}

func TestParse_GateFieldMinimal(t *testing.T) {
	// Test gate with only type (minimal valid gate)
	jsonData := `{
  "formula": "mol-timer",
  "version": 1,
  "type": "workflow",
  "steps": [
    {
      "id": "wait",
      "title": "Wait for timer",
      "gate": {"type": "timer"}
    }
  ]
}`
	p := NewParser()
	formula, err := p.Parse([]byte(jsonData))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	gate := formula.Steps[0].Gate
	if gate == nil {
		t.Fatal("Steps[0].Gate is nil")
	}
	if gate.Type != "timer" {
		t.Errorf("Gate.Type = %q, want 'timer'", gate.Type)
	}
	if gate.ID != "" {
		t.Errorf("Gate.ID = %q, want empty", gate.ID)
	}
	if gate.Timeout != "" {
		t.Errorf("Gate.Timeout = %q, want empty", gate.Timeout)
	}
}

func TestParse_GateFieldWithAllTypes(t *testing.T) {
	// Test various gate types mentioned in the spec
	tests := []struct {
		name     string
		gateType string
		id       string
	}{
		{"github_run", "gh:run", "test-workflow"},
		{"github_pr", "gh:pr", "123"},
		{"timer", "timer", ""},
		{"human", "human", ""},
		{"bead", "bead", "bd-xyz"},
		{"mail", "mail", "from:witness"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			jsonData := fmt.Sprintf(`{
  "formula": "mol-test",
  "version": 1,
  "type": "workflow",
  "steps": [
    {"id": "step1", "title": "Test step", "gate": {"type": "%s", "id": "%s"}}
  ]
}`, tt.gateType, tt.id)

			p := NewParser()
			formula, err := p.Parse([]byte(jsonData))
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}

			gate := formula.Steps[0].Gate
			if gate == nil {
				t.Fatal("Gate is nil")
			}
			if gate.Type != tt.gateType {
				t.Errorf("Gate.Type = %q, want %q", gate.Type, tt.gateType)
			}
			if gate.ID != tt.id {
				t.Errorf("Gate.ID = %q, want %q", gate.ID, tt.id)
			}
		})
	}
}

func TestParse_GateInChildStep(t *testing.T) {
	jsonData := `{
  "formula": "mol-nested",
  "version": 1,
  "type": "workflow",
  "steps": [
    {
      "id": "epic",
      "title": "Release Epic",
      "children": [
        {
          "id": "child-gate",
          "title": "Wait for CI",
          "gate": {"type": "gh:run", "id": "ci", "timeout": "30m"}
        }
      ]
    }
  ]
}`
	p := NewParser()
	formula, err := p.Parse([]byte(jsonData))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	child := formula.Steps[0].Children[0]
	if child.Gate == nil {
		t.Fatal("Child gate is nil")
	}
	if child.Gate.Type != "gh:run" {
		t.Errorf("Child Gate.Type = %q, want 'gh:run'", child.Gate.Type)
	}
}

func TestParseTOML_CheckCanonicalAlias(t *testing.T) {
	tomlData := `
formula = "mol-check"
version = 1
type = "workflow"

[[steps]]
id = "implement"
title = "Implement"
timeout = "10m"

[steps.check]
max_attempts = 2

[steps.check.check]
mode = "exec"
path = "scripts/verify.sh"
timeout = "30s"
`

	p := NewParser()
	formula, err := p.ParseTOML([]byte(tomlData))
	if err != nil {
		t.Fatalf("ParseTOML failed: %v", err)
	}
	if err := formula.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	step := formula.Steps[0]
	if step.Ralph == nil {
		t.Fatal("Steps[0].Ralph is nil")
	}
	if step.Timeout != "10m" {
		t.Fatalf("Steps[0].Timeout = %q, want 10m", step.Timeout)
	}
	if step.Ralph.MaxAttempts != 2 {
		t.Fatalf("Steps[0].Ralph.MaxAttempts = %d, want 2", step.Ralph.MaxAttempts)
	}
	if step.Ralph.Check == nil {
		t.Fatal("Steps[0].Ralph.Check is nil")
	}
	if step.Ralph.Check.Mode != "exec" {
		t.Fatalf("Steps[0].Ralph.Check.Mode = %q, want exec", step.Ralph.Check.Mode)
	}
	if step.Ralph.Check.Path != "scripts/verify.sh" {
		t.Fatalf("Steps[0].Ralph.Check.Path = %q, want scripts/verify.sh", step.Ralph.Check.Path)
	}
	if step.Ralph.Check.Timeout != "30s" {
		t.Fatalf("Steps[0].Ralph.Check.Timeout = %q, want 30s", step.Ralph.Check.Timeout)
	}
}

func TestParseJSON_CheckCanonicalAlias(t *testing.T) {
	jsonData := `{
  "formula": "mol-check",
  "version": 1,
  "type": "workflow",
  "steps": [
    {
      "id": "implement",
      "title": "Implement",
      "check": {
        "max_attempts": 2,
        "check": {
          "mode": "exec",
          "path": "scripts/verify.sh",
          "timeout": "30s"
        }
      }
    }
  ]
}`

	p := NewParser()
	formula, err := p.Parse([]byte(jsonData))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if err := formula.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	step := formula.Steps[0]
	if step.Ralph == nil || step.Ralph.Check == nil {
		t.Fatalf("parsed check alias = %+v, want populated Ralph spec", step.Ralph)
	}
	if step.Ralph.MaxAttempts != 2 {
		t.Fatalf("Steps[0].Ralph.MaxAttempts = %d, want 2", step.Ralph.MaxAttempts)
	}
	if step.Ralph.Check.Path != "scripts/verify.sh" {
		t.Fatalf("Steps[0].Ralph.Check.Path = %q, want scripts/verify.sh", step.Ralph.Check.Path)
	}
}

func TestParseJSON_CheckNullBehavesLikeOmittedAlias(t *testing.T) {
	jsonData := `{
  "formula": "mol-check-null",
  "version": 1,
  "type": "workflow",
  "steps": [
    {
      "id": "implement",
      "title": "Implement",
      "check": null
    }
  ]
}`

	p := NewParser()
	formula, err := p.Parse([]byte(jsonData))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if err := formula.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if formula.Steps[0].Ralph != nil {
		t.Fatalf("Steps[0].Ralph = %+v, want nil for check:null", formula.Steps[0].Ralph)
	}
}

func TestParseTOML_RalphLegacyAliasStillWorks(t *testing.T) {
	tomlData := `
formula = "mol-legacy-ralph"
version = 1
type = "workflow"

[[steps]]
id = "implement"
title = "Implement"

[steps.ralph]
max_attempts = 2
comment = "ignored by legacy alias"

[steps.ralph.check]
mode = "exec"
path = "scripts/verify.sh"
`

	p := NewParser()
	formula, err := p.ParseTOML([]byte(tomlData))
	if err != nil {
		t.Fatalf("ParseTOML failed: %v", err)
	}
	if err := formula.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	step := formula.Steps[0]
	if step.Ralph == nil || step.Ralph.Check == nil {
		t.Fatalf("parsed legacy alias = %+v, want populated Ralph spec", step.Ralph)
	}
	if step.Ralph.MaxAttempts != 2 {
		t.Fatalf("Steps[0].Ralph.MaxAttempts = %d, want 2", step.Ralph.MaxAttempts)
	}
	if step.Ralph.Check.Mode != "exec" {
		t.Fatalf("Steps[0].Ralph.Check.Mode = %q, want exec", step.Ralph.Check.Mode)
	}
}

func TestParseTOML_ChildTagsSurviveCustomStepDecoding(t *testing.T) {
	tomlData := `
formula = "mol-child-tags"
version = 1
type = "workflow"

[[steps]]
id = "parent"
title = "Parent"
tags = ["root-tag"]

[[steps.children]]
id = "child"
title = "Child"
tags = ["child-tag"]
`

	p := NewParser()
	formula, err := p.ParseTOML([]byte(tomlData))
	if err != nil {
		t.Fatalf("ParseTOML failed: %v", err)
	}

	parent := formula.Steps[0]
	if len(parent.Labels) != 1 || parent.Labels[0] != "root-tag" {
		t.Fatalf("parent labels = %v, want [root-tag]", parent.Labels)
	}
	if len(parent.Children) != 1 {
		t.Fatalf("len(parent.Children) = %d, want 1", len(parent.Children))
	}
	child := parent.Children[0]
	if len(child.Labels) != 1 || child.Labels[0] != "child-tag" {
		t.Fatalf("child labels = %v, want [child-tag]", child.Labels)
	}
}

func TestParseTOML_ChildCheckAliasParses(t *testing.T) {
	tomlData := `
formula = "mol-child-check"
version = 1
type = "workflow"

[[steps]]
id = "parent"
title = "Parent"

[[steps.children]]
id = "child"
title = "Child"

[steps.children.check]
max_attempts = 2

[steps.children.check.check]
mode = "exec"
path = "scripts/verify.sh"
`

	p := NewParser()
	formula, err := p.ParseTOML([]byte(tomlData))
	if err != nil {
		t.Fatalf("ParseTOML failed: %v", err)
	}
	if err := formula.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	child := formula.Steps[0].Children[0]
	if child.Ralph == nil || child.Ralph.Check == nil {
		t.Fatalf("child check alias = %+v, want populated Ralph spec", child.Ralph)
	}
	if child.Ralph.MaxAttempts != 2 {
		t.Fatalf("child max_attempts = %d, want 2", child.Ralph.MaxAttempts)
	}
	if child.Ralph.Check.Path != "scripts/verify.sh" {
		t.Fatalf("child check path = %q, want scripts/verify.sh", child.Ralph.Check.Path)
	}
}

func TestParseJSON_RalphLegacyAliasStillWorks(t *testing.T) {
	jsonData := `{
  "formula": "mol-legacy-ralph",
  "version": 1,
  "type": "workflow",
  "steps": [
    {
      "id": "implement",
      "title": "Implement",
      "ralph": {
        "max_attempts": 2,
        "check": {
          "mode": "exec",
          "path": "scripts/verify.sh"
        }
      }
    }
  ]
}`

	p := NewParser()
	formula, err := p.Parse([]byte(jsonData))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if err := formula.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	step := formula.Steps[0]
	if step.Ralph == nil || step.Ralph.Check == nil {
		t.Fatalf("parsed legacy alias = %+v, want populated Ralph spec", step.Ralph)
	}
	if step.Ralph.Check.Path != "scripts/verify.sh" {
		t.Fatalf("Steps[0].Ralph.Check.Path = %q, want scripts/verify.sh", step.Ralph.Check.Path)
	}
}

func TestParseTOML_RemovedTallyRejected(t *testing.T) {
	tomlData := `
formula = "mol-tally-removed"
version = 1
type = "workflow"

[[steps]]
id = "ask"
title = "Ask voters"

[steps.on_complete]
for_each = "output.voters"
bond = "mol-voter"

[steps.tally]
vote_field = "answer"
mode = "majority"
`

	p := NewParser()
	_, err := p.ParseTOML([]byte(tomlData))
	if err == nil {
		t.Fatal("ParseTOML succeeded, want loud rejection of removed [steps.tally]")
	}
	if !strings.Contains(err.Error(), "steps.tally was removed from the SDK; aggregate votes in your pack instead") {
		t.Fatalf("ParseTOML error = %v, want removed-tally rejection", err)
	}
}

func TestParseTOML_RemovedTallyRejectedInChildren(t *testing.T) {
	tomlData := `
formula = "mol-tally-removed-child"
version = 1
type = "workflow"

[[steps]]
id = "parent"
title = "Parent"

[[steps.children]]
id = "ask"
title = "Ask voters"

[steps.children.tally]
mode = "unanimous"
`

	p := NewParser()
	_, err := p.ParseTOML([]byte(tomlData))
	if err == nil {
		t.Fatal("ParseTOML succeeded, want loud rejection of removed [steps.children.tally]")
	}
	if !strings.Contains(err.Error(), "steps.tally was removed from the SDK; aggregate votes in your pack instead") {
		t.Fatalf("ParseTOML error = %v, want removed-tally rejection", err)
	}
}

func TestParseTOML_RemovedTallyRejectedInLoopBody(t *testing.T) {
	tomlData := `
formula = "mol-tally-removed-loop"
version = 1
type = "workflow"

[[steps]]
id = "vote-loop"
title = "Vote loop"

[steps.loop]
count = 2

[[steps.loop.body]]
id = "ask"
title = "Ask voters"

[steps.loop.body.tally]
mode = "majority"
`

	p := NewParser()
	_, err := p.ParseTOML([]byte(tomlData))
	if err == nil {
		t.Fatal("ParseTOML succeeded, want loud rejection of removed [steps.loop.body.tally]")
	}
	if !strings.Contains(err.Error(), "steps.tally was removed from the SDK; aggregate votes in your pack instead") {
		t.Fatalf("ParseTOML error = %v, want removed-tally rejection", err)
	}
}

func TestParseJSON_RemovedTallyRejected(t *testing.T) {
	jsonData := `{
  "formula": "mol-tally-removed",
  "version": 1,
  "type": "workflow",
  "steps": [
    {
      "id": "ask",
      "title": "Ask voters",
      "on_complete": {
        "for_each": "output.voters",
        "bond": "mol-voter"
      },
      "tally": {
        "vote_field": "answer",
        "mode": "majority"
      }
    }
  ]
}`

	p := NewParser()
	_, err := p.Parse([]byte(jsonData))
	if err == nil {
		t.Fatal("Parse succeeded, want loud rejection of removed \"tally\" step field")
	}
	if !strings.Contains(err.Error(), "steps.tally was removed from the SDK; aggregate votes in your pack instead") {
		t.Fatalf("Parse error = %v, want removed-tally rejection", err)
	}
}

func TestParseJSON_RemovedTallyRejectedInChildren(t *testing.T) {
	jsonData := `{
  "formula": "mol-tally-removed-child",
  "version": 1,
  "type": "workflow",
  "steps": [
    {
      "id": "parent",
      "title": "Parent",
      "children": [
        {
          "id": "ask",
          "title": "Ask voters",
          "tally": {
            "vote_field": "answer",
            "mode": "majority"
          }
        }
      ]
    }
  ]
}`

	p := NewParser()
	_, err := p.Parse([]byte(jsonData))
	if err == nil {
		t.Fatal("Parse succeeded, want loud rejection of removed nested \"tally\" step field")
	}
	if !strings.Contains(err.Error(), "steps.tally was removed from the SDK; aggregate votes in your pack instead") {
		t.Fatalf("Parse error = %v, want removed-tally rejection", err)
	}
}

func TestParseTOML_CheckAndRalphMixedRejected(t *testing.T) {
	tomlData := `
formula = "mol-check-mixed"
version = 1
type = "workflow"

[[steps]]
id = "implement"
title = "Implement"

[steps.check]
max_attempts = 2

[steps.ralph.check]
mode = "exec"
path = "scripts/verify.sh"
`

	p := NewParser()
	_, err := p.ParseTOML([]byte(tomlData))
	if err == nil {
		t.Fatal("ParseTOML succeeded, want mixed check/ralph rejection")
	}
	if !strings.Contains(err.Error(), "step.check: cannot be specified more than once") {
		t.Fatalf("ParseTOML error = %v, want duplicate check spelling rejection", err)
	}
}

func TestParseJSON_CheckAndRalphMixedRejected(t *testing.T) {
	jsonData := `{
  "formula": "mol-check-mixed",
  "version": 1,
  "type": "workflow",
  "steps": [
    {
      "id": "implement",
      "title": "Implement",
      "check": {
        "max_attempts": 2,
        "check": {
          "mode": "exec",
          "path": "scripts/verify.sh"
        }
      },
      "ralph": {
        "max_attempts": 2,
        "check": {
          "mode": "exec",
          "path": "scripts/verify.sh"
        }
      }
    }
  ]
}`

	p := NewParser()
	_, err := p.Parse([]byte(jsonData))
	if err == nil {
		t.Fatal("Parse succeeded, want mixed check/ralph rejection")
	}
	if !strings.Contains(err.Error(), "step.check: cannot be specified more than once") {
		t.Fatalf("Parse error = %v, want duplicate check spelling rejection", err)
	}
}

func TestParseTOML_CheckHybridExecTableRejected(t *testing.T) {
	tomlData := `
formula = "mol-check-hybrid"
version = 1
type = "workflow"

[[steps]]
id = "implement"
title = "Implement"

[steps.check]
max_attempts = 2

[steps.check.exec]
path = "scripts/verify.sh"
`

	p := NewParser()
	_, err := p.ParseTOML([]byte(tomlData))
	if err == nil {
		t.Fatal("ParseTOML succeeded, want hybrid exec table rejection")
	}
	if !strings.Contains(err.Error(), `step.check: unsupported key "exec"`) {
		t.Fatalf("ParseTOML error = %v, want unsupported exec table rejection", err)
	}
}

func TestParseTOML_ChildCheckHybridExecTableRejected(t *testing.T) {
	tomlData := `
formula = "mol-child-check-hybrid"
version = 1
type = "workflow"

[[steps]]
id = "parent"
title = "Parent"

[[steps.children]]
id = "child"
title = "Child"

[steps.children.check]
max_attempts = 2

[steps.children.check.exec]
path = "scripts/verify.sh"
`

	p := NewParser()
	_, err := p.ParseTOML([]byte(tomlData))
	if err == nil {
		t.Fatal("ParseTOML succeeded, want nested hybrid exec table rejection")
	}
	if !strings.Contains(err.Error(), `step.check: unsupported key "exec"`) {
		t.Fatalf("ParseTOML error = %v, want unsupported exec table rejection", err)
	}
}

func TestParseTOML_LoopBodyCheckHybridExecTableRejected(t *testing.T) {
	tomlData := `
formula = "mol-loop-check-hybrid"
version = 1
type = "workflow"

[[steps]]
id = "loop"
title = "Loop"

[steps.loop]
count = 2

[[steps.loop.body]]
id = "attempt"
title = "Attempt"

[steps.loop.body.check]
max_attempts = 2

[steps.loop.body.check.exec]
path = "scripts/verify.sh"
`

	p := NewParser()
	_, err := p.ParseTOML([]byte(tomlData))
	if err == nil {
		t.Fatal("ParseTOML succeeded, want loop body hybrid exec table rejection")
	}
	if !strings.Contains(err.Error(), `step.check: unsupported key "exec"`) {
		t.Fatalf("ParseTOML error = %v, want unsupported exec table rejection", err)
	}
}

func TestParseTOML_CheckUnsupportedOuterKeyRejected(t *testing.T) {
	tomlData := `
formula = "mol-check-unsupported-outer"
version = 2

[[steps]]
id = "verify"
title = "Verify output"

[steps.check]
max_attempts = 1
command = "/bin/true"

[steps.check.check]
mode = "exec"
path = "/bin/true"
timeout = "1m"
`

	p := NewParser()
	_, err := p.ParseTOML([]byte(tomlData))
	if err == nil {
		t.Fatal("ParseTOML succeeded, want unsupported outer check key rejection")
	}
	if !strings.Contains(err.Error(), `step.check: unsupported key "command" (expected max_attempts or check)`) {
		t.Fatalf("ParseTOML error = %v, want unsupported outer check key rejection", err)
	}
}

func TestParseTOML_CheckUnsupportedNestedKeyRejected(t *testing.T) {
	tomlData := `
formula = "mol-check-unsupported-nested"
version = 2

[[steps]]
id = "verify"
title = "Verify output"

[steps.check]
max_attempts = 1

[steps.check.check]
mode = "exec"
path = "/bin/true"
args = ["--must-not-be-silently-dropped"]
timeout = "1m"
`

	p := NewParser()
	_, err := p.ParseTOML([]byte(tomlData))
	if err == nil {
		t.Fatal("ParseTOML succeeded, want unsupported nested check key rejection")
	}
	if !strings.Contains(err.Error(), `step.check.check: unsupported key "args" (expected mode, path, or timeout)`) {
		t.Fatalf("ParseTOML error = %v, want unsupported nested check key rejection", err)
	}
}

func TestValidateRalphUsesCheckTerminology(t *testing.T) {
	formula := &Formula{
		Formula: "mol-bad-check",
		Type:    TypeWorkflow,
		Steps: []*Step{
			{
				ID:    "implement",
				Title: "Implement",
				Ralph: &RalphSpec{
					MaxAttempts: 0,
					Check: &RalphCheckSpec{
						Mode: "invalid",
					},
				},
				Retry: &RetrySpec{MaxAttempts: 2},
			},
		},
	}

	err := formula.Validate()
	if err == nil {
		t.Fatal("Validate succeeded, want check validation errors")
	}
	if !strings.Contains(err.Error(), "steps[0] (implement).check: max_attempts must be >= 1") {
		t.Fatalf("Validate error = %v, want check max_attempts wording", err)
	}
	if !strings.Contains(err.Error(), `steps[0] (implement).check.check: unsupported mode "invalid" (only exec is supported)`) {
		t.Fatalf("Validate error = %v, want check.check mode wording", err)
	}
	if !strings.Contains(err.Error(), "steps[0] (implement).check.check: path is required") {
		t.Fatalf("Validate error = %v, want check.check path wording", err)
	}
	if !strings.Contains(err.Error(), "steps[0] (implement): check cannot be combined with retry") {
		t.Fatalf("Validate error = %v, want check incompatibility wording", err)
	}
	if strings.Contains(err.Error(), ".ralph") || strings.Contains(err.Error(), " ralph ") {
		t.Fatalf("Validate error = %v, want user-facing check terminology only", err)
	}
}

// TestParseTOML_SnakeCaseFields verifies that snake_case fields like depends_on
// are correctly parsed from TOML. This tests the fix for GitHub issue #1449.
func TestParseTOML_SnakeCaseFields(t *testing.T) {
	tomlData := `
formula = "mol-snake-test"
version = 1
type = "workflow"

[[steps]]
id = "step1"
title = "First Step"

[[steps]]
id = "step2"
title = "Second Step"
depends_on = ["step1"]

[[steps]]
id = "step3"
title = "Third Step"
needs = ["step2"]
waits_for = "all-children"
`
	p := NewParser()
	formula, err := p.ParseTOML([]byte(tomlData))
	if err != nil {
		t.Fatalf("ParseTOML failed: %v", err)
	}

	if len(formula.Steps) != 3 {
		t.Fatalf("len(Steps) = %d, want 3", len(formula.Steps))
	}

	// Test depends_on (the field that was broken before the fix)
	step2 := formula.Steps[1]
	if len(step2.DependsOn) != 1 || step2.DependsOn[0] != "step1" {
		t.Errorf("Steps[1].DependsOn = %v, want [step1]", step2.DependsOn)
	}

	// Test needs (worked before, should still work)
	step3 := formula.Steps[2]
	if len(step3.Needs) != 1 || step3.Needs[0] != "step2" {
		t.Errorf("Steps[2].Needs = %v, want [step2]", step3.Needs)
	}

	// Test waits_for (another snake_case field)
	if step3.WaitsFor != "all-children" {
		t.Errorf("Steps[2].WaitsFor = %q, want 'all-children'", step3.WaitsFor)
	}
}

func TestParseTOML_StepTags(t *testing.T) {
	tomlData := `
formula = "mol-tags-test"
version = 1
type = "workflow"

[[steps]]
id = "alpha"
title = "Alpha step"
tags = ["my-tag", "{{epic}}"]

[[steps]]
id = "beta"
title = "Beta step"
needs = ["alpha"]
tags = ["my-tag", "review"]
`
	p := NewParser()
	f, err := p.ParseTOML([]byte(tomlData))
	if err != nil {
		t.Fatalf("ParseTOML failed: %v", err)
	}

	if len(f.Steps) != 2 {
		t.Fatalf("len(Steps) = %d, want 2", len(f.Steps))
	}

	alpha := f.Steps[0]
	if len(alpha.Labels) != 2 {
		t.Fatalf("Steps[0].Labels = %v, want [my-tag {{epic}}]", alpha.Labels)
	}
	if alpha.Labels[0] != "my-tag" || alpha.Labels[1] != "{{epic}}" {
		t.Errorf("Steps[0].Labels = %v, want [my-tag {{epic}}]", alpha.Labels)
	}

	beta := f.Steps[1]
	if len(beta.Labels) != 2 {
		t.Fatalf("Steps[1].Labels = %v, want [my-tag review]", beta.Labels)
	}
	if beta.Labels[0] != "my-tag" || beta.Labels[1] != "review" {
		t.Errorf("Steps[1].Labels = %v, want [my-tag review]", beta.Labels)
	}
}

func TestExtractVariables_IncludesLabels(t *testing.T) {
	f := &Formula{
		Formula:     "mol-label-vars",
		Description: "Test {{project}}",
		Steps: []*Step{
			{ID: "s1", Title: "Step", Labels: []string{"{{epic}}", "fixed"}},
		},
	}

	vars := ExtractVariables(f)
	found := make(map[string]bool)
	for _, v := range vars {
		found[v] = true
	}

	if !found["project"] {
		t.Error("ExtractVariables missed 'project' from description")
	}
	if !found["epic"] {
		t.Error("ExtractVariables missed 'epic' from step labels")
	}
	if found["fixed"] {
		t.Error("ExtractVariables should not extract non-variable 'fixed'")
	}
}

// Tests for simple string vars in TOML [vars] section

func TestParseTOML_SimpleStringVars(t *testing.T) {
	// Test that simple string assignments work in [vars] section
	tomlData := `
formula = "mol-patrol"
version = 1
type = "workflow"

[vars]
wisp_type = "patrol"
rig_name = "mayor"

[[steps]]
id = "start"
title = "Start {{wisp_type}} on {{rig_name}}"
`
	p := NewParser()
	formula, err := p.ParseTOML([]byte(tomlData))
	if err != nil {
		t.Fatalf("ParseTOML failed: %v", err)
	}

	// Validate parsed formula
	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed: %v", err)
	}

	// Check vars were parsed correctly
	if len(formula.Vars) != 2 {
		t.Fatalf("len(Vars) = %d, want 2", len(formula.Vars))
	}

	// Simple string should become Default
	if v := formula.Vars["wisp_type"]; v == nil {
		t.Error("wisp_type var not found")
	} else if v.Default == nil || *v.Default != "patrol" {
		t.Errorf("wisp_type.Default = %v, want 'patrol'", v.Default)
	}

	if v := formula.Vars["rig_name"]; v == nil {
		t.Error("rig_name var not found")
	} else if v.Default == nil || *v.Default != "mayor" {
		t.Errorf("rig_name.Default = %v, want 'mayor'", v.Default)
	}
}

// be-58b: Tests for step override in extends

func TestResolve_ChildStepOverridesParentByID(t *testing.T) {
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Parent formula with workspace-setup step
	parent := `{
  "formula": "mol-base",
  "version": 1,
  "type": "workflow",
  "steps": [
    {"id": "workspace-setup", "title": "Parent workspace setup"},
    {"id": "build", "title": "Build", "depends_on": ["workspace-setup"]}
  ]
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "mol-base.formula.json"), []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	// Child overrides workspace-setup with different title
	child := `{
  "formula": "mol-child",
  "version": 1,
  "type": "workflow",
  "extends": ["mol-base"],
  "steps": [
    {"id": "workspace-setup", "title": "Child workspace setup"}
  ]
}`
	childPath := filepath.Join(formulaDir, "mol-child.formula.json")
	if err := os.WriteFile(childPath, []byte(child), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	p := NewParser(formulaDir)
	formula, err := p.ParseFile(childPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	resolved, err := p.Resolve(formula)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	// Should have 2 steps (override, not 3 from concatenation)
	if len(resolved.Steps) != 2 {
		t.Fatalf("len(Steps) = %d, want 2", len(resolved.Steps))
	}

	// workspace-setup should have child's title
	if resolved.Steps[0].Title != "Child workspace setup" {
		t.Errorf("Steps[0].Title = %q, want 'Child workspace setup'", resolved.Steps[0].Title)
	}

	// build should still be present
	if resolved.Steps[1].ID != "build" {
		t.Errorf("Steps[1].ID = %q, want 'build'", resolved.Steps[1].ID)
	}
}

func TestResolve_OverridePreservesParentPosition(t *testing.T) {
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	parent := `{
  "formula": "mol-base",
  "version": 1,
  "type": "workflow",
  "steps": [
    {"id": "step-a", "title": "A"},
    {"id": "step-b", "title": "B"},
    {"id": "step-c", "title": "C"}
  ]
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "mol-base.formula.json"), []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	// Child overrides step-b (middle step) — should keep position [1]
	child := `{
  "formula": "mol-child",
  "version": 1,
  "type": "workflow",
  "extends": ["mol-base"],
  "steps": [
    {"id": "step-b", "title": "B-override"}
  ]
}`
	childPath := filepath.Join(formulaDir, "mol-child.formula.json")
	if err := os.WriteFile(childPath, []byte(child), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	p := NewParser(formulaDir)
	formula, err := p.ParseFile(childPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	resolved, err := p.Resolve(formula)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	// Should have 3 steps, not 4
	if len(resolved.Steps) != 3 {
		t.Fatalf("len(Steps) = %d, want 3", len(resolved.Steps))
	}

	// Order should be preserved: A, B-override, C
	wantIDs := []string{"step-a", "step-b", "step-c"}
	for i, wantID := range wantIDs {
		if resolved.Steps[i].ID != wantID {
			t.Errorf("Steps[%d].ID = %q, want %q", i, resolved.Steps[i].ID, wantID)
		}
	}

	// The overridden step should have child's title
	if resolved.Steps[1].Title != "B-override" {
		t.Errorf("Steps[1].Title = %q, want 'B-override'", resolved.Steps[1].Title)
	}
}

func TestResolve_ChildNewStepsAppendedAfterParent(t *testing.T) {
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	parent := `{
  "formula": "mol-base",
  "version": 1,
  "type": "workflow",
  "steps": [
    {"id": "init", "title": "Init"}
  ]
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "mol-base.formula.json"), []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	// Child adds new steps and overrides init
	child := `{
  "formula": "mol-child",
  "version": 1,
  "type": "workflow",
  "extends": ["mol-base"],
  "steps": [
    {"id": "init", "title": "Custom Init"},
    {"id": "deploy", "title": "Deploy", "depends_on": ["init"]}
  ]
}`
	childPath := filepath.Join(formulaDir, "mol-child.formula.json")
	if err := os.WriteFile(childPath, []byte(child), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	p := NewParser(formulaDir)
	formula, err := p.ParseFile(childPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	resolved, err := p.Resolve(formula)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	// 2 steps: init (overridden) + deploy (new)
	if len(resolved.Steps) != 2 {
		t.Fatalf("len(Steps) = %d, want 2", len(resolved.Steps))
	}

	if resolved.Steps[0].ID != "init" || resolved.Steps[0].Title != "Custom Init" {
		t.Errorf("Steps[0] = {%s, %s}, want {init, Custom Init}", resolved.Steps[0].ID, resolved.Steps[0].Title)
	}
	if resolved.Steps[1].ID != "deploy" {
		t.Errorf("Steps[1].ID = %q, want 'deploy'", resolved.Steps[1].ID)
	}
}

func TestResolve_MultipleOverrides(t *testing.T) {
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	parent := `{
  "formula": "mol-base",
  "version": 1,
  "type": "workflow",
  "steps": [
    {"id": "step-a", "title": "A"},
    {"id": "step-b", "title": "B"},
    {"id": "step-c", "title": "C"},
    {"id": "step-d", "title": "D"}
  ]
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "mol-base.formula.json"), []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	// Child overrides step-a and step-c
	child := `{
  "formula": "mol-child",
  "version": 1,
  "type": "workflow",
  "extends": ["mol-base"],
  "steps": [
    {"id": "step-a", "title": "A-new"},
    {"id": "step-c", "title": "C-new"}
  ]
}`
	childPath := filepath.Join(formulaDir, "mol-child.formula.json")
	if err := os.WriteFile(childPath, []byte(child), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	p := NewParser(formulaDir)
	formula, err := p.ParseFile(childPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	resolved, err := p.Resolve(formula)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if len(resolved.Steps) != 4 {
		t.Fatalf("len(Steps) = %d, want 4", len(resolved.Steps))
	}

	wantTitles := []string{"A-new", "B", "C-new", "D"}
	for i, want := range wantTitles {
		if resolved.Steps[i].Title != want {
			t.Errorf("Steps[%d].Title = %q, want %q", i, resolved.Steps[i].Title, want)
		}
	}
}

func TestResolve_NeedsReferencesToOverriddenStepStillResolve(t *testing.T) {
	dir := t.TempDir()
	formulaDir := filepath.Join(dir, "formulas")
	if err := os.MkdirAll(formulaDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	parent := `{
  "formula": "mol-base",
  "version": 1,
  "type": "workflow",
  "steps": [
    {"id": "workspace-setup", "title": "Parent setup"},
    {"id": "build", "title": "Build", "needs": ["workspace-setup"]},
    {"id": "test", "title": "Test", "depends_on": ["build"]}
  ]
}`
	if err := os.WriteFile(filepath.Join(formulaDir, "mol-base.formula.json"), []byte(parent), 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}

	// Child overrides workspace-setup; build's needs reference should still resolve
	child := `{
  "formula": "mol-child",
  "version": 1,
  "type": "workflow",
  "extends": ["mol-base"],
  "steps": [
    {"id": "workspace-setup", "title": "Custom setup"}
  ]
}`
	childPath := filepath.Join(formulaDir, "mol-child.formula.json")
	if err := os.WriteFile(childPath, []byte(child), 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	p := NewParser(formulaDir)
	formula, err := p.ParseFile(childPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	resolved, err := p.Resolve(formula)
	if err != nil {
		t.Fatalf("Resolve should succeed (needs refs still valid): %v", err)
	}

	// 3 steps: workspace-setup (overridden), build, test
	if len(resolved.Steps) != 3 {
		t.Fatalf("len(Steps) = %d, want 3", len(resolved.Steps))
	}

	// build should still reference workspace-setup
	if resolved.Steps[1].Needs[0] != "workspace-setup" {
		t.Errorf("Steps[1].Needs = %v, want [workspace-setup]", resolved.Steps[1].Needs)
	}
}

func TestParseTOML_MixedVarFormats(t *testing.T) {
	// Test mixing simple strings and full table definitions
	tomlData := `
formula = "mol-mixed"
version = 1
type = "workflow"

[vars]
simple_var = "simple_value"

[vars.complex_var]
description = "A complex variable"
default = "complex_default"
required = false
enum = ["a", "b", "c"]

[vars.required_var]
description = "A required variable"
required = true

[[steps]]
id = "step1"
title = "Test"
`
	p := NewParser()
	formula, err := p.ParseTOML([]byte(tomlData))
	if err != nil {
		t.Fatalf("ParseTOML failed: %v", err)
	}

	// Validate parsed formula
	if err := formula.Validate(); err != nil {
		t.Errorf("Validate failed: %v", err)
	}

	// Check vars count
	if len(formula.Vars) != 3 {
		t.Fatalf("len(Vars) = %d, want 3", len(formula.Vars))
	}

	// Check simple var
	if v := formula.Vars["simple_var"]; v == nil {
		t.Error("simple_var not found")
	} else if v.Default == nil || *v.Default != "simple_value" {
		t.Errorf("simple_var.Default = %v, want 'simple_value'", v.Default)
	}

	// Check complex var
	if v := formula.Vars["complex_var"]; v == nil {
		t.Error("complex_var not found")
	} else {
		if v.Description != "A complex variable" {
			t.Errorf("complex_var.Description = %q, want 'A complex variable'", v.Description)
		}
		if v.Default == nil || *v.Default != "complex_default" {
			t.Errorf("complex_var.Default = %v, want 'complex_default'", v.Default)
		}
		if len(v.Enum) != 3 {
			t.Errorf("len(complex_var.Enum) = %d, want 3", len(v.Enum))
		}
	}

	// Check required var
	if v := formula.Vars["required_var"]; v == nil {
		t.Error("required_var not found")
	} else {
		if !v.Required {
			t.Error("required_var.Required should be true")
		}
		if v.Description != "A required variable" {
			t.Errorf("required_var.Description = %q, want 'A required variable'", v.Description)
		}
	}
}

func TestParseFile_ContentHash(t *testing.T) {
	dir := t.TempDir()
	content := []byte(`formula = "mol-hash-test"
version = 3

[[steps]]
id = "do-thing"
title = "Do the thing"
`)
	path := filepath.Join(dir, "mol-hash-test.toml")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}

	p := NewParser(dir)
	f, err := p.ParseFile(path)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}

	if f.ContentHash == "" {
		t.Fatal("ContentHash should be set after ParseFile")
	}

	// Hash should be deterministic
	want := ContentHash(content)
	if f.ContentHash != want {
		t.Errorf("ContentHash = %q, want %q", f.ContentHash, want)
	}

	// Hash should be 64 hex chars (SHA-256)
	if len(f.ContentHash) != 64 {
		t.Errorf("ContentHash length = %d, want 64", len(f.ContentHash))
	}
}

func TestParseFile_ContentHashChangesWithContent(t *testing.T) {
	dir := t.TempDir()
	v1 := []byte(`formula = "mol-evolve"
version = 1

[[steps]]
id = "step-a"
title = "Step A"
`)
	v2 := []byte(`formula = "mol-evolve"
version = 2

[[steps]]
id = "step-a"
title = "Step A (updated)"
`)
	path := filepath.Join(dir, "mol-evolve.toml")
	if err := os.WriteFile(path, v1, 0o644); err != nil {
		t.Fatal(err)
	}

	p1 := NewParser(dir)
	f1, err := p1.ParseFile(path)
	if err != nil {
		t.Fatalf("ParseFile v1: %v", err)
	}

	if err := os.WriteFile(path, v2, 0o644); err != nil {
		t.Fatal(err)
	}

	p2 := NewParser(dir)
	f2, err := p2.ParseFile(path)
	if err != nil {
		t.Fatalf("ParseFile v2: %v", err)
	}

	if f1.ContentHash == f2.ContentHash {
		t.Error("content hash should differ between v1 and v2")
	}
}

// An extends-based formula resolves to a new merged Formula. It must keep the
// child file's ContentHash alongside the child's Source: gc.formula_source and
// gc.formula_hash are stamped from that pair, and the historical check-trust
// lookup re-hashes the gc.formula_source file to verify gc.formula_hash.
func TestResolve_ExtendsPreservesChildContentHash(t *testing.T) {
	dir := t.TempDir()
	parentContent := []byte(`formula = "hash-base"

[[steps]]
id = "build"
title = "Build"
`)
	childContent := []byte(`formula = "hash-child"
extends = ["hash-base"]

[[steps]]
id = "ship"
title = "Ship"
needs = ["build"]
`)
	if err := os.WriteFile(filepath.Join(dir, "hash-base.toml"), parentContent, 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}
	childPath := filepath.Join(dir, "hash-child.toml")
	if err := os.WriteFile(childPath, childContent, 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	p := NewParser(dir)
	child, err := p.ParseFile(childPath)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	resolved, err := p.Resolve(child)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if resolved.Source != childPath {
		t.Fatalf("resolved.Source = %q, want child path %q", resolved.Source, childPath)
	}
	if want := ContentHash(childContent); resolved.ContentHash != want {
		t.Fatalf("resolved.ContentHash = %q, want child file hash %q", resolved.ContentHash, want)
	}
}

func TestParse_InMemory_NoContentHash(t *testing.T) {
	p := NewParser()
	f, err := p.Parse([]byte(`{"formula":"mol-inmem","steps":[]}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	if f.ContentHash != "" {
		t.Errorf("ContentHash should be empty for in-memory parse, got %q", f.ContentHash)
	}
}

func TestParseTOML_LoopCountStringRejectsTemplateVar(t *testing.T) {
	formulaTOML := `
formula = "loop-count-string"

[[steps]]
id = "loop"
title = "Loop"

[steps.loop]
count = "{{cups}}"

[[steps.loop.body]]
id = "work"
title = "Do work"
`
	p := NewParser()
	_, err := p.ParseTOML([]byte(formulaTOML))
	if err == nil {
		t.Fatal("expected error for string loop.count, got nil")
	}
	if !strings.Contains(err.Error(), "integer literal") {
		t.Errorf("error missing 'integer literal': %v", err)
	}
	if !strings.Contains(err.Error(), "range") {
		t.Errorf("error missing 'range': %v", err)
	}
	if !strings.Contains(err.Error(), "1..{n}") {
		t.Errorf("error missing '1..{n}' (single-brace form, guards against double-brace regression): %v", err)
	}
}

// TestDescriptionFileBaseDirResolvesSymlinkedParentWithMissingLeaf pins the
// ga-iawy13.6 canonical-path-at-ingest fix: descriptionFileBaseDir must
// resolve through a symlinked parent directory even when the path itself
// (e.g. a ParseTOMLAt source path whose bytes were never written to disk)
// does not exist. Today it only attempts to resolve the full path and
// falls back to the unresolved parent on failure, with no walk-up at all.
func TestDescriptionFileBaseDirResolvesSymlinkedParentWithMissingLeaf(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	aliasDir := filepath.Join(root, "alias")
	if err := os.Symlink(realDir, aliasDir); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	missing := filepath.Join(aliasDir, "not-yet-created.toml")
	got := descriptionFileBaseDir(missing)

	// Canonicalize the expectation the same way the code under test does.
	// Bare EvalSymlinks is a different canonical form than the production
	// normalizer on macOS, where it reports /private/var/... while
	// pathutil collapses the equivalent /var alias — see pathutil's
	// TestNormalizePathForCompareCollapsesDarwinPrivateVarAlias. The
	// assertion stays exact, so failing to resolve the alias still fails.
	want := testutil.CanonicalPath(aliasDir)
	if got != want {
		t.Errorf("descriptionFileBaseDir(%q) = %q, want %q (resolved through symlinked parent)", missing, got, want)
	}
}

func TestApplyVarDefaults(t *testing.T) {
	tests := []struct {
		name   string
		defs   map[string]*VarDef
		values map[string]string
		want   map[string]string
	}{
		{
			name:   "default references a provided var",
			defs:   map[string]*VarDef{"review_target": {Default: StringPtr("{{binding_prefix}}reviewer")}},
			values: map[string]string{"binding_prefix": "ops."},
			want:   map[string]string{"binding_prefix": "ops.", "review_target": "ops.reviewer"},
		},
		{
			name: "default references another default",
			defs: map[string]*VarDef{
				"review_target": {Default: StringPtr("{{prefix}}reviewer")},
				"prefix":        {Default: StringPtr("{{binding_prefix}}")},
			},
			values: map[string]string{"binding_prefix": "ops."},
			want:   map[string]string{"binding_prefix": "ops.", "prefix": "ops.", "review_target": "ops.reviewer"},
		},
		{
			name:   "caller value wins over default",
			defs:   map[string]*VarDef{"review_target": {Default: StringPtr("{{binding_prefix}}reviewer")}},
			values: map[string]string{"binding_prefix": "ops.", "review_target": "{{binding_prefix}}custom"},
			want:   map[string]string{"binding_prefix": "ops.", "review_target": "{{binding_prefix}}custom"},
		},
		{
			name:   "caller text spliced into a default is not re-expanded",
			defs:   map[string]*VarDef{"review_target": {Default: StringPtr("{{binding_prefix}}reviewer")}},
			values: map[string]string{"binding_prefix": "{{secret}}", "secret": "leak"},
			want:   map[string]string{"binding_prefix": "{{secret}}", "secret": "leak", "review_target": "{{secret}}reviewer"},
		},
		{
			name:   "unknown reference stays literal",
			defs:   map[string]*VarDef{"review_target": {Default: StringPtr("{{missing}}reviewer")}},
			values: map[string]string{},
			want:   map[string]string{"review_target": "{{missing}}reviewer"},
		},
		{
			name:   "self reference stays literal",
			defs:   map[string]*VarDef{"loop": {Default: StringPtr("x{{loop}}")}},
			values: nil,
			want:   map[string]string{"loop": "x{{loop}}"},
		},
		{
			name: "mutual cycle stays literal at the closing placeholder",
			defs: map[string]*VarDef{
				"a": {Default: StringPtr("a{{b}}")},
				"b": {Default: StringPtr("b{{a}}")},
			},
			values: nil,
			want:   map[string]string{"a": "ab{{a}}", "b": "b{{a}}"},
		},
		{
			name:   "nil def and nil default are skipped",
			defs:   map[string]*VarDef{"nil_def": nil, "no_default": {}},
			values: map[string]string{"x": "1"},
			want:   map[string]string{"x": "1"},
		},
		{
			name:   "explicit empty default is kept",
			defs:   map[string]*VarDef{"empty": {Default: StringPtr("")}},
			values: nil,
			want:   map[string]string{"empty": ""},
		},
		{
			name:   "nil defs copies values",
			defs:   nil,
			values: map[string]string{"x": "1"},
			want:   map[string]string{"x": "1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := make(map[string]string, len(tt.values))
			for k, v := range tt.values {
				before[k] = v
			}
			got := ApplyVarDefaults(tt.defs, tt.values)
			if !maps.Equal(got, tt.want) {
				t.Fatalf("ApplyVarDefaults = %v, want %v", got, tt.want)
			}
			if again := ApplyVarDefaults(tt.defs, tt.values); !maps.Equal(again, got) {
				t.Fatalf("ApplyVarDefaults not deterministic: %v then %v", got, again)
			}
			if !maps.Equal(tt.values, before) {
				t.Fatalf("ApplyVarDefaults mutated values: %v, want %v", tt.values, before)
			}
			if got == nil {
				t.Fatal("ApplyVarDefaults returned nil map")
			}
		})
	}
}

func TestApplyDefaultsResolvesDefaultReferencingProvidedVar(t *testing.T) {
	f := &Formula{Vars: map[string]*VarDef{"review_target": {Default: StringPtr("{{binding_prefix}}reviewer")}}}
	got := ApplyDefaults(f, map[string]string{"binding_prefix": "ops."})
	if got["review_target"] != "ops.reviewer" {
		t.Fatalf("review_target = %q, want ops.reviewer", got["review_target"])
	}
	if got := ApplyDefaults(nil, map[string]string{"x": "1"}); got["x"] != "1" {
		t.Fatalf("ApplyDefaults(nil) = %v, want copy of values", got)
	}
}

func TestValidateVarsChecksResolvedDefault(t *testing.T) {
	f := &Formula{Vars: map[string]*VarDef{
		"review_target": {Default: StringPtr("{{binding_prefix}}reviewer"), Pattern: `^ops\.`},
	}}
	if err := ValidateVars(f, map[string]string{"binding_prefix": "ops."}); err != nil {
		t.Fatalf("ValidateVars: %v", err)
	}
}

func TestDefaultsReferencing(t *testing.T) {
	tests := []struct {
		name   string
		defs   map[string]*VarDef
		values map[string]string
		want   []string
	}{
		{
			name: "default references a named var",
			defs: map[string]*VarDef{
				"subject": {Default: StringPtr("unit {{convoy_id}}")},
				"member":  {Default: StringPtr("{{issue}}")},
			},
			values: map[string]string{"convoy_id": "gc-1", "issue": "gc-2"},
			want:   []string{"member", "subject"},
		},
		{
			name:   "named var need not be supplied",
			defs:   map[string]*VarDef{"subject": {Default: StringPtr("{{convoy_id}}")}},
			values: nil,
			want:   []string{"subject"},
		},
		{
			name: "default reaches a named var through other defaults",
			defs: map[string]*VarDef{
				"subject": {Default: StringPtr("{{convoy_id}}")},
				"title":   {Default: StringPtr("Review {{subject}}")},
				"label":   {Default: StringPtr("{{title}} by {{reviewer}}")},
			},
			values: map[string]string{"reviewer": "ops"},
			want:   []string{"label", "subject", "title"},
		},
		{
			name: "supplied var is never included and passes no reference on",
			defs: map[string]*VarDef{
				"subject": {Default: StringPtr("{{convoy_id}}")},
				"title":   {Default: StringPtr("Review {{subject}}")},
			},
			values: map[string]string{"subject": "manual", "convoy_id": "gc-1"},
			want:   nil,
		},
		{
			name: "defaults referencing no named var are not included",
			defs: map[string]*VarDef{
				"review_target": {Default: StringPtr("{{binding_prefix}}reviewer")},
				"mode":          {Default: StringPtr("fast")},
			},
			values: map[string]string{"binding_prefix": "ops."},
			want:   nil,
		},
		{
			name: "cycle reaching a named var is included",
			defs: map[string]*VarDef{
				"a": {Default: StringPtr("{{b}}{{convoy_id}}")},
				"b": {Default: StringPtr("{{a}}")},
			},
			want: []string{"a", "b"},
		},
		{
			name: "cycle reaching no named var is not included",
			defs: map[string]*VarDef{
				"a": {Default: StringPtr("{{b}}")},
				"b": {Default: StringPtr("{{a}}")},
			},
			want: nil,
		},
		{
			name: "nil def and nil default are skipped",
			defs: map[string]*VarDef{"nil_def": nil, "no_default": {}},
			want: nil,
		},
		{
			name:   "nil defs",
			defs:   nil,
			values: map[string]string{"convoy_id": "gc-1"},
			want:   nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DefaultsReferencing(tt.defs, tt.values, "convoy_id", "issue")
			if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, tt.want) {
				t.Fatalf("DefaultsReferencing = %v, want %v", names, tt.want)
			}
		})
	}
}
