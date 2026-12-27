package beads

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// serverFilterGuard is a store's defense against a backend that ignores the
// metadata-equality and unassigned predicates a read pushes down and answers
// with unfiltered rows. The Beads Cloud server behind `bd connect` did exactly
// that on ready, list and count, failing open, and every gc path that trusted a
// pushed routing predicate then saw work routed to another agent.
//
// The guard does not change what a read asks for. The read path re-applies the
// predicates it pushed to the rows that come back, which is idempotent on a
// correct server, and reports a drop here. The first drop on a store instance
// logs one warning, and later drops on that store say nothing: the defect is a
// property of the server, so one line names it without flooding a log that a
// polling reader writes to on every tick.
type serverFilterGuard struct {
	warned atomic.Bool
}

// serverFilterScopeGuards memoizes one serverFilterGuard per bd scope
// directory. cmd/gc builds a throwaway BdStore for each context-bound read
// (unread_store_notice.go), so a latch on the instance would warn on every
// read; the scope is what the defect belongs to. Same shape as scopeGuards.
var serverFilterScopeGuards sync.Map // map[string]*serverFilterGuard

// serverFilterGuardForScope returns the shared guard for the bd scope dir.
func serverFilterGuardForScope(dir string) *serverFilterGuard {
	key := scopeGuardKey(dir)
	if g, ok := serverFilterScopeGuards.Load(key); ok {
		return g.(*serverFilterGuard)
	}
	g, _ := serverFilterScopeGuards.LoadOrStore(key, &serverFilterGuard{})
	return g.(*serverFilterGuard)
}

// claim reports whether this call is the first drop on the store, which is the
// one that writes the warning.
func (g *serverFilterGuard) claim() bool {
	return g.warned.CompareAndSwap(false, true)
}

// serverFilterWarning is the one warning line. It names the store's scope, the
// number of rows dropped, and the predicate keys. It never names a value: a
// routing value is an agent identity, and the key is enough to say which
// filter the server ignored.
func serverFilterWarning(scope string, dropped int, metadata map[string]string, unassigned bool) string {
	keys := make([]string, 0, len(metadata)+1)
	for k := range metadata {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if unassigned {
		keys = append(keys, "unassigned")
	}
	if strings.TrimSpace(scope) == "" {
		scope = "this store"
	}
	return fmt.Sprintf("beads: the server for %s returned %d rows outside the requested metadata filter (%s); gc filtered them client-side",
		scope, dropped, strings.Join(keys, ", "))
}

// readyPushedPredicatesMatch reports whether b satisfies the narrowing
// predicates a ready read pushes: an empty assignee for Unassigned, and every
// metadata pair with exactly that value. These are the comparisons
// `bd ready --unassigned --metadata-field` makes, and the ones
// readywork.compiled applies.
func readyPushedPredicatesMatch(b Bead, unassigned bool, metadata map[string]string) bool {
	if unassigned && b.Assignee != "" {
		return false
	}
	return matchesMetadata(b, metadata)
}

// countOutsideMetadata counts the rows that fail a metadata filter a list read
// pushed. It counts and does not filter: the list paths already cut their
// answer exactly through ApplyListQuery, so the count only feeds the warning.
func countOutsideMetadata(rows []Bead, metadata map[string]string) int {
	if len(metadata) == 0 {
		return 0
	}
	n := 0
	for _, b := range rows {
		if !matchesMetadata(b, metadata) {
			n++
		}
	}
	return n
}

// metadataKeys returns the union of the keys of maps, for a warning that
// names the predicates a read pushed.
func metadataKeys(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k := range m {
			out[k] = ""
		}
	}
	return out
}
