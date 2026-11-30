package main

import (
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// traceTickBDReads records a store-scoped interval, including background calls
// to the same stores, rather than attributing process-wide deltas to one city.
// The caller on each count identifies where those read attempts originated.
// It observes the runner boundary, so native/cache hits cost zero bd reads.
func (cr *CityRuntime) traceTickBDReads(trace *sessionReconcilerTraceCycle) func() {
	if trace == nil {
		return func() {}
	}
	stores := []beads.Store{cr.cityBeadStore()}
	// These are the opened physical stores, before class handles. Looking up
	// runner directories here performs no class read and creates no scoped clone.
	if cr.storageRoutes != nil {
		for _, store := range cr.storageRoutes.stores {
			stores = append(stores, store)
		}
	}
	for _, store := range cr.rigBeadStores() {
		stores = append(stores, store)
	}
	var dirs []string
	for _, store := range stores {
		if backing, ok := bdStoreBacking(store); ok {
			dirs = append(dirs, backing.Dir())
		}
	}
	counts := beads.BeginBDReadCounts(dirs)
	start := time.Now()
	return func() {
		rows := counts.Stop()
		total := 0
		for _, row := range rows {
			total += row.Count
		}
		trace.RecordControllerOperation(TraceSiteControllerTickPhase, TraceReasonRetained, TraceOutcomeComplete,
			"bd_read_counts", time.Since(start), map[string]any{
				"scope": "store_interval", "read_count": total, "reads": rows,
			})
	}
}
