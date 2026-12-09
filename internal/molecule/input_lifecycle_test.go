package molecule

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formulatest"
)

// TestCookPersistsInputLifecycleOnRootOnly: the compiled input_lifecycle
// stamp is written with the root bead itself, so it is in the store before
// any step can be claimed, and no step bead receives it.
func TestCookPersistsInputLifecycleOnRootOnly(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	content := `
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
	if err := os.WriteFile(filepath.Join(dir, "graph-owned.toml"), []byte(content), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}

	store := beads.NewMemStore()
	result, err := Cook(context.Background(), beadstest.GraphMolecule(store), "graph-owned", []string{dir}, Options{})
	if err != nil {
		t.Fatalf("Cook: %v", err)
	}
	if !result.GraphWorkflow {
		t.Fatal("Cook did not produce a graph workflow")
	}
	for recipeID, beadID := range result.IDMapping {
		bead, err := store.Get(beadID)
		if err != nil {
			t.Fatalf("Get(%s): %v", beadID, err)
		}
		got, stamped := bead.Metadata[beadmeta.InputLifecycleMetadataKey]
		if beadID == result.RootID {
			if got != beadmeta.InputLifecycleGraph {
				t.Fatalf("root %s %s = %q, want %q", beadID, beadmeta.InputLifecycleMetadataKey, got, beadmeta.InputLifecycleGraph)
			}
			continue
		}
		if stamped {
			t.Fatalf("step %s (%s) carries %s=%q; only the root holds the policy", recipeID, beadID, beadmeta.InputLifecycleMetadataKey, got)
		}
	}
}
