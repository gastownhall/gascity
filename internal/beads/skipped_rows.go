package beads

import (
	"context"
	"errors"
)

// SkippedRowReporter is an optional, read-only Store capability: it names the
// rows a provider's List silently leaves out because it cannot read them, so a
// diagnostic can show an operator what List hides (#8571). Callers discover it
// through As, never a bare type assertion, and it is deliberately not part of
// Store.
//
// SkippedRows returns the exact whole set of non-closed unreadable rows as a
// map from bead ID to one of the closed SkippedRow* reason tokens. The map
// carries no metadata and no error text, so it is safe to print. The set is
// read from the provider's backing storage (never a cache's snapshot), is not
// capped, and a closed row is never reported. A failed or canceled read
// returns an error, never an empty map, so a diagnostic cannot print a false
// zero.
//
// The skip decision is the one List makes: each provider's List and its
// SkippedRows call the same helper, so the two cannot drift. A store with no
// such report either lacks the capability (As answers false) or sits in a
// chain that cannot reach one, which answers ErrSkippedRowsUnsupported;
// neither is a supported-empty answer.
type SkippedRowReporter interface {
	SkippedRows(ctx context.Context) (map[string]string, error)
}

// The closed set of reasons a SkippedRowReporter reports.
const (
	// SkippedRowExcludeClaimantsNotString marks an exec-provider row whose
	// gc.exclude_claimants metadata value is not a JSON string.
	SkippedRowExcludeClaimantsNotString = "exclude-claimants-not-string"
	// SkippedRowMetadataNotObject marks a native-provider row whose stored
	// metadata is not a JSON object.
	SkippedRowMetadataNotObject = "metadata-not-object"
)

// ErrSkippedRowsUnsupported reports a SkippedRows call that reached a layer
// with no store below it that can answer. It keeps "cannot say" apart from
// "none skipped".
var ErrSkippedRowsUnsupported = errors.New("skipped-row report unsupported by this store")

// SkippedRowsOf asks store's backing for its skipped-row report, or answers
// ErrSkippedRowsUnsupported when the chain below a forwarding layer has no
// SkippedRowReporter. A forwarding layer (a cache, a policy wrapper) returns
// it from its own SkippedRows method.
func SkippedRowsOf(ctx context.Context, store Store) (map[string]string, error) {
	reporter, ok := As[SkippedRowReporter](store)
	if !ok {
		return nil, ErrSkippedRowsUnsupported
	}
	return reporter.SkippedRows(ctx)
}

var _ SkippedRowReporter = (*CachingStore)(nil)

// SkippedRows forwards the report to the cache's backing store. The cache holds
// only the rows its backing could read, so answering from its snapshot would
// hide exactly the rows this report exists to name; every call reads the
// backing, and the caller's context and the backing's failure pass through
// unchanged. A backing with no report answers ErrSkippedRowsUnsupported.
func (c *CachingStore) SkippedRows(ctx context.Context) (map[string]string, error) {
	return SkippedRowsOf(ctx, c.backing)
}
