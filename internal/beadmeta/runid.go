package beadmeta

import "strings"

// runIDChainKeys is the bead-metadata run-chain precedence: a graph workflow
// root (workflow_id), then a poured/wisp molecule root (molecule_id), then the
// nested-workflow root (gc.root_bead_id). workflow_id and molecule_id are the
// engine's bare (non-"gc."-namespaced) run-chain keys written by internal/sling;
// RootBeadIDMetadataKey is the gc.-namespaced nesting root. molecule_id is a
// forward pointer (a source bead naming its own attachment), which is right for
// grouping a bead's cost with that attachment but wrong for nesting new work
// under it; see ResolveNestingRootID.
var runIDChainKeys = []string{"workflow_id", MoleculeIDMetadataKey, RootBeadIDMetadataKey}

// nestingRootKeys is runIDChainKeys without the molecule_id forward pointer.
var nestingRootKeys = []string{"workflow_id", RootBeadIDMetadataKey}

// ResolveRunID derives the run-root identifier for a bead from its metadata run
// chain, falling back to the bead's own id and then a caller-supplied fallback.
// Precedence: workflow_id || molecule_id || gc.root_bead_id || selfID ||
// fallbackID, skipping blank values at each step.
//
// molecule_id is a forward pointer from a source bead to its own attachment, not
// a container of that bead. It belongs in this chain because cost and usage
// grouping should follow a bead to its attachment; callers that need a container
// to nest new work under must use ResolveNestingRootID instead.
//
// Usage facts are not keyed by this id: their RunID is the session bead id. The
// worker records the resolved run root of a session's acting bead beside it, as
// run_root_id, and operation and bead events resolve their run_id here.
func ResolveRunID(metadata map[string]string, selfID, fallbackID string) string {
	for _, k := range runIDChainKeys {
		if v := strings.TrimSpace(metadata[k]); v != "" {
			return v
		}
	}
	if v := strings.TrimSpace(selfID); v != "" {
		return v
	}
	return strings.TrimSpace(fallbackID)
}

// ResolveNestingRootID derives the workflow root to nest new work under for a
// bead: workflow_id || gc.root_bead_id || selfID, skipping blank values. It is
// ResolveRunID without the molecule_id hop. molecule_id is a forward pointer
// from a source bead to its own v1 attachment, so rooting a new sub-DAG there
// would adopt an unrelated molecule as the container; only workflow_id (the
// graph workflow of record) and gc.root_bead_id (explicit outer-run membership)
// name a container of the bead.
func ResolveNestingRootID(metadata map[string]string, selfID string) string {
	for _, k := range nestingRootKeys {
		if v := strings.TrimSpace(metadata[k]); v != "" {
			return v
		}
	}
	return strings.TrimSpace(selfID)
}
