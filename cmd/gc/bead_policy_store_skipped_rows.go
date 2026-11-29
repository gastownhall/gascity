package main

import (
	"context"

	"github.com/gastownhall/gascity/internal/beads"
)

var (
	_ beads.SkippedRowReporter = (*beadPolicyStore)(nil)
	_ beads.SkippedRowReporter = (*beadPolicyGraphStore)(nil)
)

// SkippedRows forwards the skipped-row report to the store under this layer.
// The forward is explicit for the reason Stats is: the embedded Store
// interface does not promote optional capabilities, so the report would be
// hidden from As behind the policy layer. Unlike Stats, a store with no report
// answers beads.ErrSkippedRowsUnsupported rather than an empty value, so the
// policy layer never turns "cannot say" into "none skipped".
// beadPolicyGraphStore inherits this through its embedded *beadPolicyStore.
func (s *beadPolicyStore) SkippedRows(ctx context.Context) (map[string]string, error) {
	return beads.SkippedRowsOf(ctx, s.Store)
}
