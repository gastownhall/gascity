package beadmeta

import "strings"

// ScopeBodyAwaitingVerdict reports whether metadata describes a scope body
// (gc.kind=scope, gc.scope_role=body) that carries no gc.outcome verdict.
//
// Only the control dispatcher settles a scope body, and it always records the
// verdict in gc.outcome as it closes the body. A closed body without one was
// closed out of band (for example "gc bd close <body> --force"), so its scope
// has not settled: readiness withholds the body's dependents and convergence
// records the verdict once the scope's members finish.
func ScopeBodyAwaitingVerdict(metadata map[string]string) bool {
	if metadata[KindMetadataKey] != KindScope || metadata[ScopeRoleMetadataKey] != ScopeRoleBody {
		return false
	}
	return strings.TrimSpace(metadata[OutcomeMetadataKey]) == ""
}
