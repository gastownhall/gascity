package formula

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// writeInputLifecycleFormula writes name.toml into dir.
func writeInputLifecycleFormula(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name+".toml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

const graphOwnedInputFormula = `
formula = "graph-owned"
input_lifecycle = "graph"

[requires]
formula_compiler = ">=2.1.0"

[[steps]]
id = "settle"
title = "Settle the input"

[[steps]]
id = "finalize-local"
title = "Finalize locally"
needs = ["settle"]
`

// TestCompileStampsInputLifecycleOnGraphRootOnly pins the compiled contract
// of an input_lifecycle declaration: the workflow root carries
// gc.input_lifecycle, and no other compiled bead does.
func TestCompileStampsInputLifecycleOnGraphRootOnly(t *testing.T) {
	enableV2ForTest(t)
	dir := t.TempDir()
	writeInputLifecycleFormula(t, dir, "graph-owned", graphOwnedInputFormula)

	recipe, err := Compile(context.Background(), "graph-owned", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	roots := 0
	for _, step := range recipe.Steps {
		got, stamped := step.Metadata[beadmeta.InputLifecycleMetadataKey]
		if step.IsRoot {
			roots++
			if got != beadmeta.InputLifecycleGraph {
				t.Fatalf("root %s %s = %q, want %q", step.ID, beadmeta.InputLifecycleMetadataKey, got, beadmeta.InputLifecycleGraph)
			}
			if step.Metadata[beadmeta.FormulaContractMetadataKey] != beadmeta.FormulaContractGraphV2 {
				t.Fatalf("root %s is not a graph.v2 workflow root: %v", step.ID, step.Metadata)
			}
			continue
		}
		if stamped {
			t.Fatalf("non-root step %s carries %s=%q; the policy lives on the root only", step.ID, beadmeta.InputLifecycleMetadataKey, got)
		}
	}
	if roots != 1 {
		t.Fatalf("recipe has %d roots, want 1", roots)
	}
}

// TestCompileLeavesUndeclaredInputLifecycleUnstamped: a workflow that does not
// declare input_lifecycle keeps the default (external) by carrying no stamp.
func TestCompileLeavesUndeclaredInputLifecycleUnstamped(t *testing.T) {
	enableV2ForTest(t)
	dir := t.TempDir()
	writeInputLifecycleFormula(t, dir, "undeclared", `
formula = "undeclared"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "work"
title = "Work"
`)
	recipe, err := Compile(context.Background(), "undeclared", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	for _, step := range recipe.Steps {
		if got, ok := step.Metadata[beadmeta.InputLifecycleMetadataKey]; ok {
			t.Fatalf("step %s carries %s=%q without a declaration", step.ID, beadmeta.InputLifecycleMetadataKey, got)
		}
	}
}

// TestCompileRejectsInvalidInputLifecycleDeclarations: a declaration the
// claim path could misread, or one an older compiler would silently drop, is
// a compile error naming the declaration, so nothing is materialized.
func TestCompileRejectsInvalidInputLifecycleDeclarations(t *testing.T) {
	enableV2ForTest(t)
	for _, tc := range []struct {
		name    string
		content string
		want    []string
	}{
		{
			name: "unknown value",
			content: `
formula = "bad-lifecycle"
input_lifecycle = "self-settled"

[requires]
formula_compiler = ">=2.1.0"

[[steps]]
id = "work"
title = "Work"
`,
			want: []string{`input_lifecycle: invalid value "self-settled"`, "external", "graph"},
		},
		{
			name: "expansion formula",
			content: `
formula = "bad-lifecycle"
type = "expansion"
input_lifecycle = "graph"

[requires]
formula_compiler = ">=2.1.0"

[[template]]
id = "{target}.work"
title = "Work"
`,
			want: []string{"input_lifecycle", "expansion"},
		},
		{
			name: "aspect formula",
			content: `
formula = "bad-lifecycle"
type = "aspect"
input_lifecycle = "graph"

[requires]
formula_compiler = ">=2.1.0"
`,
			want: []string{"input_lifecycle", "aspect"},
		},
		{
			name: "graph without a compiler requirement",
			content: `
formula = "bad-lifecycle"
input_lifecycle = "graph"

[[steps]]
id = "work"
title = "Work"
`,
			want: []string{`"bad-lifecycle"`, `input_lifecycle = "graph"`, `formula_compiler = ">=2.1.0"`},
		},
		{
			name: "graph admitting the 2.0.0 compiler",
			content: `
formula = "bad-lifecycle"
input_lifecycle = "graph"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "work"
title = "Work"
`,
			want: []string{`"bad-lifecycle"`, `input_lifecycle = "graph"`, `formula_compiler = ">=2.1.0"`},
		},
		{
			name: "graph with only the deprecated contract",
			content: `
formula = "bad-lifecycle"
contract = "graph.v2"
input_lifecycle = "graph"

[[steps]]
id = "work"
title = "Work"
`,
			want: []string{`"bad-lifecycle"`, `input_lifecycle = "graph"`, `formula_compiler = ">=2.1.0"`},
		},
		{
			name: "external admitting the 2.0.0 compiler",
			content: `
formula = "bad-lifecycle"
input_lifecycle = "external"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "work"
title = "Work"
`,
			want: []string{`"bad-lifecycle"`, `input_lifecycle = "external"`, `formula_compiler = ">=2.1.0"`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeInputLifecycleFormula(t, dir, "bad-lifecycle", tc.content)
			recipe, err := Compile(context.Background(), "bad-lifecycle", []string{dir}, nil)
			if err == nil {
				t.Fatalf("Compile succeeded (recipe %v), want an input_lifecycle declaration error", recipe != nil)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("Compile error = %v, want it to contain %q", err, want)
				}
			}
		})
	}
}

// TestCompileAcceptsExternalInputLifecycleWithCapability: an explicit
// external declaration with the 2.1.0 requirement compiles and is stamped.
func TestCompileAcceptsExternalInputLifecycleWithCapability(t *testing.T) {
	enableV2ForTest(t)
	dir := t.TempDir()
	writeInputLifecycleFormula(t, dir, "external-owned", `
formula = "external-owned"
input_lifecycle = "external"

[requires]
formula_compiler = ">=2.1.0"

[[steps]]
id = "work"
title = "Work"
`)
	recipe, err := Compile(context.Background(), "external-owned", []string{dir}, nil)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if got := recipe.Steps[0].Metadata[beadmeta.InputLifecycleMetadataKey]; !recipe.Steps[0].IsRoot || got != beadmeta.InputLifecycleExternal {
		t.Fatalf("root %s = %q (IsRoot=%v), want %q", beadmeta.InputLifecycleMetadataKey, got, recipe.Steps[0].IsRoot, beadmeta.InputLifecycleExternal)
	}
}

// TestInputLifecycleInheritsThroughExtends: an explicit child declaration
// wins, an undeclared child takes the first declaring parent in extends
// order, and an explicit child "external" overrides a parent's "graph".
func TestInputLifecycleInheritsThroughExtends(t *testing.T) {
	enableV2ForTest(t)
	dir := t.TempDir()
	parent := func(name, lifecycle string) string {
		decl := ""
		if lifecycle != "" {
			decl = "input_lifecycle = \"" + lifecycle + "\"\n"
		}
		return "formula = \"" + name + "\"\n" + decl + `
[requires]
formula_compiler = ">=2.1.0"

[[steps]]
id = "` + name + `-work"
title = "Work"
`
	}
	writeInputLifecycleFormula(t, dir, "undeclared-parent", parent("undeclared-parent", ""))
	writeInputLifecycleFormula(t, dir, "graph-parent", parent("graph-parent", beadmeta.InputLifecycleGraph))
	writeInputLifecycleFormula(t, dir, "external-parent", parent("external-parent", beadmeta.InputLifecycleExternal))
	child := func(name, lifecycle string, extends ...string) string {
		decl := ""
		if lifecycle != "" {
			decl = "input_lifecycle = \"" + lifecycle + "\"\n"
		}
		quoted := make([]string, 0, len(extends))
		for _, e := range extends {
			quoted = append(quoted, "\""+e+"\"")
		}
		return "formula = \"" + name + "\"\n" + decl + "extends = [" + strings.Join(quoted, ", ") + "]\n"
	}

	for _, tc := range []struct {
		name      string
		lifecycle string
		extends   []string
		want      string
	}{
		{name: "inherits-graph", extends: []string{"graph-parent"}, want: beadmeta.InputLifecycleGraph},
		{name: "first-declaring-parent", extends: []string{"undeclared-parent", "graph-parent", "external-parent"}, want: beadmeta.InputLifecycleGraph},
		{name: "first-declaring-parent-external", extends: []string{"external-parent", "graph-parent"}, want: beadmeta.InputLifecycleExternal},
		{name: "child-external-overrides-graph", lifecycle: beadmeta.InputLifecycleExternal, extends: []string{"graph-parent"}, want: beadmeta.InputLifecycleExternal},
		{name: "child-graph-overrides-external", lifecycle: beadmeta.InputLifecycleGraph, extends: []string{"external-parent"}, want: beadmeta.InputLifecycleGraph},
		{name: "undeclared-everywhere", extends: []string{"undeclared-parent"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeInputLifecycleFormula(t, dir, tc.name, child(tc.name, tc.lifecycle, tc.extends...))
			parser := NewParser(dir)
			f, err := parser.LoadByName(tc.name)
			if err != nil {
				t.Fatalf("LoadByName: %v", err)
			}
			resolved, err := parser.Resolve(f)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if resolved.InputLifecycle != tc.want {
				t.Fatalf("resolved InputLifecycle = %q, want %q", resolved.InputLifecycle, tc.want)
			}
			recipe, err := Compile(context.Background(), tc.name, []string{dir}, nil)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			if got := recipe.Steps[0].Metadata[beadmeta.InputLifecycleMetadataKey]; got != tc.want {
				t.Fatalf("compiled root %s = %q, want %q", beadmeta.InputLifecycleMetadataKey, got, tc.want)
			}
		})
	}
}
