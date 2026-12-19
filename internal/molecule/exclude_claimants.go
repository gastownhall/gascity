package molecule

import (
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/formula"
)

// rootExclusions is the gc.exclude_claimants set of the root Instantiate
// creates: the formula root's authored members united with the caller's
// RootMetadata members, so neither source can drop the other's.
func rootExclusions(recipe *formula.Recipe, rootMeta map[string]string) string {
	authored := ""
	for _, step := range recipe.Steps {
		if step.IsRoot {
			authored = step.Metadata[beadmeta.ExcludeClaimantsMetadataKey]
			break
		}
	}
	return beadmeta.UnionExcludedClaimants(authored, rootMeta[beadmeta.ExcludeClaimantsMetadataKey])
}

// inheritExclusions unites inherited into every step's gc.exclude_claimants
// in place, keeping each step's own authored members, so every bead
// materialized under a workflow carries at least its parent's exclusions
// atomically with its creation. An empty inherited set leaves the steps
// untouched. Callers pass steps they own (a cloned recipe, or Attach's
// documented in-place recipe).
func inheritExclusions(steps []formula.RecipeStep, inherited string) {
	inherited = beadmeta.UnionExcludedClaimants(inherited)
	if inherited == "" {
		return
	}
	for i := range steps {
		if steps[i].Metadata == nil {
			steps[i].Metadata = make(map[string]string, 1)
		}
		steps[i].Metadata[beadmeta.ExcludeClaimantsMetadataKey] = beadmeta.UnionExcludedClaimants(inherited, steps[i].Metadata[beadmeta.ExcludeClaimantsMetadataKey])
	}
}
