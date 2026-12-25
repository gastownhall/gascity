package main

import (
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// orderWispCap is one orders pass's view of daemon.max_concurrent_wisps.
//
// The live count is read once per pass, lazily, by the first formula order that
// reaches its launch point, so a pass that fires no formula order reads nothing.
// Every formula order the pass launches afterwards is added to that count: the
// wisp it pours is created on the dispatch goroutine, after the pass has moved
// on, so a recount within the pass would not see it and a burst of due orders
// would overshoot the cap by the size of the burst. The count itself includes
// the unfinished pours of earlier passes, whose wisps may not be in a store yet.
//
// A nil *orderWispCap is the unlimited cap and admits every order.
type orderWispCap struct {
	daemon *config.DaemonConfig
	count  func(limit int) (int, error)

	live     int
	counted  bool
	countErr error
	deferred []string
}

// newOrderWispCap returns the pass's cap, or nil when the city sets none.
// count reports how many wisps are live, and may stop counting at limit.
func newOrderWispCap(cfg *config.City, count func(limit int) (int, error)) *orderWispCap {
	if cfg == nil || !cfg.Daemon.WispBackpressureEnabled() {
		return nil
	}
	return &orderWispCap{daemon: &cfg.Daemon, count: count}
}

// admit reports whether the order may launch now. Exec orders pour no wisp and
// are always admitted. A formula order is deferred while the live count is at
// the cap, or when the count could not be read: an operator-set ceiling that
// cannot be checked is not exceeded. A deferred order stays due and is
// considered again on the next pass.
func (c *orderWispCap) admit(cand *orderDispatchCandidate) bool {
	if c == nil || cand.order.IsExec() {
		return true
	}
	if !c.counted {
		c.counted = true
		c.live, c.countErr = c.count(*c.daemon.MaxConcurrentWisps)
	}
	if c.countErr != nil || c.daemon.ShouldThrottleWisps(c.live) {
		c.deferred = append(c.deferred, cand.scoped)
		return false
	}
	return true
}

// launched records a formula order the pass launched, so the orders after it
// see the wisp it is about to pour.
func (c *orderWispCap) launched(cand *orderDispatchCandidate) {
	if c == nil || cand.order.IsExec() {
		return
	}
	c.live++
}

// report emits the one line a pass that deferred orders owes an operator, in
// the shape of logUnreachedCandidates: the count plus a bounded sample.
func (c *orderWispCap) report(m *memoryOrderDispatcher) {
	if c == nil || len(c.deferred) == 0 {
		return
	}
	names := c.deferred
	more := ""
	if len(names) > maxUnreachedOrderNames {
		more = fmt.Sprintf(", (+%d more)", len(names)-maxUnreachedOrderNames)
		names = names[:maxUnreachedOrderNames]
	}
	if c.countErr != nil {
		logDispatchError(m.stderr, "gc: order dispatch: daemon.max_concurrent_wisps %d: counting live wisps: %v; deferred %d formula order(s) this tick: %s%s",
			*c.daemon.MaxConcurrentWisps, c.countErr, len(c.deferred), strings.Join(names, ", "), more)
		return
	}
	logDispatchError(m.stderr, "gc: order dispatch: daemon.max_concurrent_wisps %d reached (%d live); deferred %d formula order(s) this tick: %s%s",
		*c.daemon.MaxConcurrentWisps, c.live, len(c.deferred), strings.Join(names, ", "), more)
}

// countLiveOrderWisps counts the live wisps in one graph store, stopping once
// it reaches limit. It enumerates the open and in-progress roots of every shape
// the wisp GC owns (wispGCRootSelectors) and counts a root as live by the same
// rule the open-work gate uses (wispRootHasOpenWork): a root-only wisp while it
// is open, a molecule or workflow root while its subtree has open work. A
// molecule root whose steps have all closed is orphan state the wisp GC closes,
// not a running wisp, so it does not hold a slot.
func (m *memoryOrderDispatcher) countLiveOrderWisps(graph beads.GraphStore, limit int) (int, error) {
	seen := make(map[string]struct{})
	live := 0
	for _, status := range []string{"open", "in_progress"} {
		for _, sel := range wispGCRootSelectors() {
			q := sel.query
			q.Status = status
			roots, err := graph.List(q)
			if err != nil {
				return live, fmt.Errorf("listing %s %s roots: %w", status, sel.label, err)
			}
			for _, root := range roots {
				if root.ID == "" {
					continue
				}
				if _, ok := seen[root.ID]; ok {
					continue
				}
				seen[root.ID] = struct{}{}
				open, err := m.wispRootHasOpenWork(graph, root)
				if err != nil {
					return live, err
				}
				if !open {
					continue
				}
				live++
				if live >= limit {
					return live, nil
				}
			}
		}
	}
	return live, nil
}
