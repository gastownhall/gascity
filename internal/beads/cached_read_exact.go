package beads

import "time"

// CachedReadExact is an optional declaration on a backing store: when
// CachedReadExact reports true, a CachingStore over it holds rows exactly as
// the store's own live reads return them. Cached statuses are raw (no fold of
// richer statuses into "open"), labels and metadata are complete, and the
// cached ready projection answers every row the way the store's live Ready
// does. The store's Live "open" leaves out the open rows LiveOpenLeavesOut
// names, so a reader that answers a Live "open" from the cache leaves them
// out too.
//
// The controller's v2 demand reads serve a leg from its cache only when the
// leg's backing declares this; every other leg is read live by the demand
// backstop lane. The declaration lives on the backing because only the store
// knows what it hands the cache: a caller inferring it from a concrete type
// would go stale the first time a store's read path changes.
//
// BdStore does not declare it (bd folds blocked, deferred, review and testing
// into "open" on decode, and bd-1.0.5 cache rows drop labels); neither does
// NativeDoltStore, whose cached ready projection still differs from its live
// Ready. MemStore and FileStore do not declare it either, so demand reads read
// them live. A wrapper reports false, even over a store
// that declares it: a CachingStore stamps its ready projection only through
// the concrete engine it wraps (SQLite's is unexported), so a cache over a
// wrapper misses blockers the engine's live Ready honors.
//
// The one exception is a wrapper in this package that forwards the engine's
// ready-projection enrichment (enrichReadyProjectionForCache): it hands the
// cache the same stamped projection the engine would, so it forwards the
// declaration with it, and the route-clearing decorator does. A wrapper that
// drops the enrichment forward reports false in the same change.
type CachedReadExact interface {
	CachedReadExact() bool
}

// CachedReadExact reports that a CachingStore over SQLite reads exactly:
// SQLite stores raw statuses and full rows, and enrichReadyProjectionForCache
// stamps every row with the verdict sqliteReadySQL computes.
func (s *SQLiteStore) CachedReadExact() bool { return true }

// LiveOpenLeavesOut reports whether a Live "open" leaves out b, a row its
// store holds open, at now: b is deferred into the future. A store that
// records a deferral by its defer_until alone answers its raw open without
// such a row (sqliteListLeavesOutDeferred), as bd leaves its deferred status
// out of its raw open.
func LiveOpenLeavesOut(b Bead, now time.Time) bool {
	return IsDeferred(b, now)
}
