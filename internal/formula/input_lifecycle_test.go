package formula

import (
	"context"
	"os"
	"path/filepath"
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
