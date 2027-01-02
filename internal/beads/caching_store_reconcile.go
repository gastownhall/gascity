package beads

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/telemetry"
)

// cacheLatencyWindowSize is the size of the rolling window of bd-list
// durations the reconciler uses for adaptive cadence decisions. Doubles
// as the hysteresis count for demotion.
//
// Rationale (designer §3 hysteresis): the window is asymmetric — a single
// slow scan can promote (P95 over the high-water mark immediately when
// the window fills), but demotion requires N consecutive calm cycles.
// At MEDIUM cadence (60 s) ten cycles is roughly ten minutes of sustained
// low-latency before we trust the easing.
const cacheLatencyWindowSize = 10

// cacheLatencyHighWaterMark is the P95 threshold above which the
// reconciler asks for MEDIUM cadence. Set to cacheReconcileIntervalSmall/4
// (= 7.5 s) per architect §3.2 — a single bd list call taking more than
// a quarter of the small cadence is evidence of sustained backend
// pressure.
const cacheLatencyHighWaterMark = cacheReconcileIntervalSmall / 4

// cacheReconcileScanWarnThreshold is the active-bead count at which a
// reconcile full scan emits beads.cache.scan_large telemetry. Sits between
// the bead-count cadence thresholds (MEDIUM at 1000, LARGE at 5000): healthy
// large rigs above the MEDIUM floor stay quiet, while a store drifting toward
// LARGE warns before every cycle pays multi-second, multi-MB bd round-trips
// (ga-698fl2: a dev store silently reached 3,272 active beads / ~11MB of
// JSON / ~2s bd latency per cycle).
const cacheReconcileScanWarnThreshold = 2500

// recordCacheScanLarge emits the over-threshold scan-size telemetry; a var so
// internal tests can intercept emission. Swaps are unsynchronized: tests that
// replace it must stay sequential (no t.Parallel) and must not leave a
// reconcile loop running across the swap.
var recordCacheScanLarge = telemetry.RecordCacheScanLarge

// cacheFullScanQuery is the single query shape Prime and the reconciler use
// to load the cache's authoritative snapshot. The reconcile diff treats the
// result as the COMPLETE active universe: any cached bead absent from it is
// re-verified per ID (recoverMissingFromList) and then evicted with a
// synthetic bead.closed event. Two bounds follow from that authority:
//
//   - Limit must stay unset (0). A bounded list would route every active
//     bead beyond the limit through the per-bead Get recovery path on every
//     cycle — O(active−limit) bd round-trips — and synthesize false
//     bead.closed evictions whenever those Gets degrade.
//   - IncludeClosed is pinned false. The scan cost is O(active beads) by
//     design; closed history grows without bound and would multiply the
//     per-cycle bd payload without changing the diff result.
func cacheFullScanQuery() ListQuery {
	return ListQuery{AllowScan: true, SkipLabels: true, IncludeClosed: false, TierMode: TierBoth}
}

func (c *CachingStore) reconcileLoop(ctx context.Context, stagger time.Duration) {
	if stagger > 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(stagger):
		}
	}

	poll := clock.Backstop(cacheReconcilePollInterval)
	timer := time.NewTimer(poll)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-c.reconcileKick:
			// Reset below discards a fire the kick raced (Go 1.23 timers).
		}

		c.reconcileIfDue(c.clockNow())

		next := c.nextReconcileDelay(c.clockNow())
		if next <= 0 || next > poll {
			next = poll
		}
		timer.Reset(next)
	}
}

// reconcileIfDue runs one reconcile when one is due, none is in flight, no
// full prime is in flight (beginReconcile), and the reconcile gate
// (WithReconcileGate), if any, allows it.
func (c *CachingStore) reconcileIfDue(now time.Time) {
	// Counted before the gate is asked: the owner either sees this cycle in
	// flight or the cycle sees the gate closed (WithStoreWork).
	defer c.beginStoreWork()()
	if c.reconcileGate != nil && !c.reconcileGate() {
		return
	}
	if c.nextReconcileDelay(now) == 0 && c.beginReconcile() {
		c.runReconciliation()
		c.reconciling.Store(false)
	}
}

// beginReconcile claims the reconcile slot, unless a reconcile or a full
// prime is already in flight. A reconcile and a full prime read the same
// full scan (cacheFullScanQuery) and install the same snapshot, so two of
// them at once only double the backing's load for one answer, and on a
// remote store, whose full scan may run to RemoteLedgerScanDeadline, that is
// a second slot held for minutes. The claim is taken under primeMu, which
// beginLazyFullPrime holds to see it, so the two never both start; a reconcile
// skipped here runs at its next poll.
func (c *CachingStore) beginReconcile() bool {
	c.primeMu.Lock()
	defer c.primeMu.Unlock()
	if c.primeRunning {
		return false
	}
	return c.reconciling.CompareAndSwap(false, true)
}

func (c *CachingStore) adaptiveIntervalLocked() time.Duration {
	return effectiveCadence(len(c.beads), c.latencyDriverActive)
}

// effectiveCadence composes the bead-count cadence and the latency
// cadence. The result is the slower of the two — either input pushing
// to MEDIUM keeps the cadence at MEDIUM. LARGE is only reachable via
// bead count (>=5000) per architect scope.
func effectiveCadence(beadCount int, latencyDriverActive bool) time.Duration {
	bead := beadCountCadence(beadCount)
	latency := cacheReconcileIntervalSmall
	if latencyDriverActive {
		latency = cacheReconcileIntervalMedium
	}
	if latency > bead {
		return latency
	}
	return bead
}

// beadCountCadence returns the cadence demanded by the bead-count input
// alone. Preserved from the original adaptiveIntervalLocked so the
// classification stays in one place.
func beadCountCadence(total int) time.Duration {
	switch {
	case total >= 5000:
		return cacheReconcileIntervalLarge
	case total >= 1000:
		return cacheReconcileIntervalMedium
	default:
		return cacheReconcileIntervalSmall
	}
}

// recordReconcileLatencyLocked appends a reconcile read sample to the rolling
// latency window, dropping the oldest sample once the window is full. Success
// samples include backing.List plus ready-projection enrichment. Caller must
// hold c.mu (write lock).
func (c *CachingStore) recordReconcileLatencyLocked(d time.Duration) {
	if len(c.latencyWindow) < cacheLatencyWindowSize {
		c.latencyWindow = append(c.latencyWindow, d)
		return
	}
	c.latencyWindow = append(c.latencyWindow[1:], d)
}

// latencyP95Locked returns the nearest-rank P95 of the latency window
// and reports whether the window contains enough samples to be
// meaningful (full to cacheLatencyWindowSize). Caller must hold c.mu.
//
// Nearest-rank P95 index = ceil(0.95 * N) - 1. For N=10 this equals
// len(sorted)-1 (the max), which is why the prior implementation
// happened to be correct at the current window size — but the formula
// generalizes so the function stays P95 if cacheLatencyWindowSize is
// raised later.
func (c *CachingStore) latencyP95Locked() (time.Duration, bool) {
	if len(c.latencyWindow) < cacheLatencyWindowSize {
		return 0, false
	}
	sorted := make([]time.Duration, len(c.latencyWindow))
	copy(sorted, c.latencyWindow)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	idx := int(math.Ceil(0.95*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	return sorted[idx], true
}

// updateCadenceStatsLocked refreshes the diagnostic cadence fields
// without mutating hysteresis state or emitting transition logs. Caller
// must hold c.mu.
func (c *CachingStore) updateCadenceStatsLocked() {
	p95, samplesEnough := c.latencyP95Locked()
	var p95ms float64
	if samplesEnough {
		p95ms = float64(p95.Milliseconds())
	}
	c.stats.CurrentReconcileInterval = effectiveCadence(len(c.beads), c.latencyDriverActive)
	c.stats.LatencyP95Ms = p95ms
	c.stats.CadenceDriver = cadenceDriver(len(c.beads), c.latencyDriverActive)
}

// recomputeCadenceLocked updates the latency-driver hysteresis state
// based on the current P95, recomposes the effective cadence, refreshes
// the diagnostic CacheStats fields, and emits a single transition log
// line on small↔medium changes. Caller must hold c.mu.
//
// Hysteresis is provided by the rolling window itself: a single slow
// scan can promote (P95 jumps the moment the window fills), but
// demotion requires the window to drain — N=cacheLatencyWindowSize
// low-latency cycles before P95 drops below the high-water mark again.
// One spike anywhere in that drain pushes P95 back up and re-arms the
// driver, preventing thrash.
func (c *CachingStore) recomputeCadenceLocked() {
	prev := c.stats.CurrentReconcileInterval
	hadPrev := prev != 0
	prevDriver := c.stats.CadenceDriver
	if prevDriver == "" {
		prevDriver = cadenceDriver(len(c.beads), c.latencyDriverActive)
	}

	p95, samplesEnough := c.latencyP95Locked()
	if samplesEnough {
		if c.latencyDriverActive {
			if p95 <= cacheLatencyHighWaterMark {
				c.latencyDriverActive = false
			}
		} else if p95 > cacheLatencyHighWaterMark {
			c.latencyDriverActive = true
		}
	}

	c.updateCadenceStatsLocked()
	next := c.stats.CurrentReconcileInterval
	driver := cadenceTransitionDriver(prevDriver, c.stats.CadenceDriver)

	if hadPrev && prev != next {
		switch {
		case prev == cacheReconcileIntervalSmall && next == cacheReconcileIntervalMedium:
			c.logf("beads cache: cadence promoted small→medium driver=%s p95=%.0fms window=%d",
				driver, c.stats.LatencyP95Ms, cacheLatencyWindowSize)
		case prev == cacheReconcileIntervalMedium && next == cacheReconcileIntervalSmall:
			c.logf("beads cache: cadence demoted medium→small driver=%s p95=%.0fms window=%d",
				driver, c.stats.LatencyP95Ms, cacheLatencyWindowSize)
		}
	}
}

// cadenceDriver classifies which input(s) are driving the current
// cadence. "default" means cadence is at SMALL with no pressure.
func cadenceDriver(beadCount int, latencyDriverActive bool) string {
	beadDrives := beadCountCadence(beadCount) > cacheReconcileIntervalSmall
	switch {
	case beadDrives && latencyDriverActive:
		return "both"
	case beadDrives:
		return "bead-count"
	case latencyDriverActive:
		return "latency"
	default:
		return "default"
	}
}

func cadenceTransitionDriver(prevDriver, nextDriver string) string {
	switch {
	case prevDriver == "both" || nextDriver == "both":
		return "both"
	case nextDriver != "" && nextDriver != "default":
		return nextDriver
	case prevDriver != "" && prevDriver != "default":
		return prevDriver
	default:
		return "default"
	}
}

func (c *CachingStore) nextReconcileDelay(now time.Time) time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.syncFailures > 0 && !c.stats.LastProblemAt.IsZero() {
		backoff := cacheReconcileBaseBackoff << uint(c.syncFailures)
		if backoff > cacheReconcileMaxBackoff || backoff <= 0 {
			backoff = cacheReconcileMaxBackoff
		}
		dueAt := c.stats.LastProblemAt.Add(backoff)
		if !now.Before(dueAt) {
			return 0
		}
		return dueAt.Sub(now)
	}

	if c.state == cacheDegraded {
		return 0
	}

	// After the failure backoff: a request never hurries a failing backing.
	if c.reconcileRequested.Load() {
		return 0
	}

	if c.lastFreshAt.IsZero() {
		return 0
	}

	lastFullScanAt := c.stats.LastReconcileAt
	if lastFullScanAt.IsZero() {
		lastFullScanAt = c.lastScanAt
	}
	if lastFullScanAt.IsZero() {
		lastFullScanAt = c.lastFreshAt
	}
	dueAt := lastFullScanAt.Add(clock.Backstop(c.adaptiveIntervalLocked()))
	if !now.Before(dueAt) {
		return 0
	}
	return dueAt.Sub(now)
}

// RequestReconcile asks for a full re-scan as soon as the reconcile gate
// (WithReconcileGate) and the failure backoff allow, instead of at the next
// cadence tick. It returns at once, and requests coalesce: any number made
// before a run starts are honored by that run, unless that run discards its
// merge to a full Prime that merged first, which re-arms them. A request
// made while a run is in flight gets a run of its own, whose list read comes
// after the request, so a caller that asks after a write committed is
// covered by a scan that sees it. A closed gate keeps the request pending until it opens. The cache
// must be reconciling (StartReconciler) for the request to be acted on.
func (c *CachingStore) RequestReconcile() {
	c.reconcileRequested.Store(true)
	c.mu.Lock()
	c.stats.ReconcileRequests++
	c.mu.Unlock()
	select {
	case c.reconcileKick <- struct{}{}:
	default: // a kick is already pending
	}
}

// rearmReconcileRequest restores a request a run took but did not serve,
// without counting it again.
func (c *CachingStore) rearmReconcileRequest() {
	c.reconcileRequested.Store(true)
	select {
	case c.reconcileKick <- struct{}{}:
	default: // a kick is already pending
	}
}

func (c *CachingStore) runReconciliation() {
	// Cleared before the list read, so a request made from here on gets
	// another run (RequestReconcile).
	requested := c.reconcileRequested.Swap(false)
	start := time.Now()

	c.mu.RLock()
	startSeq, startScan := c.mutationSeq, c.scanGen
	c.mu.RUnlock()

	bdStart := time.Now()
	fresh, err := ListFullScan(c.backing, cacheFullScanQuery())
	if err != nil {
		bdLatency := time.Since(bdStart)
		c.mu.Lock()
		c.syncFailures++
		if (IsPartialResult(err) || c.syncFailures >= maxCacheSyncFailures) && (c.state == cacheLive || c.state == cachePartial) {
			c.state = cacheDegraded
			if !c.circuitTripped {
				c.circuitTripped = true
				c.problemf(fmt.Sprintf("circuit-breaker tripped rig=%s syncFailures=%d", c.idPrefix, c.syncFailures))
			}
			c.advanceObservationLocked()
		}
		c.recordProblemLocked("reconcile cache", err)
		c.recordReconcileLatencyLocked(bdLatency)
		c.recomputeCadenceLocked()
		c.updateStatsLocked()
		c.mu.Unlock()
		return
	}
	if len(fresh) >= cacheReconcileScanWarnThreshold {
		recordCacheScanLarge(context.Background(), c.idPrefix, len(fresh),
			cacheReconcileScanWarnThreshold, time.Since(bdStart))
	}
	listLatency := time.Since(bdStart)

	freshByID := make(map[string]Bead, len(fresh))
	for _, b := range fresh {
		freshByID[b.ID] = cloneBead(b)
	}

	confirmedClosed, deferred, resolvedBaselines := c.recoverMissingFromList(freshByID)

	depMap, depsComplete, depErr := c.fetchDepsForBeads(freshByID)
	if depErr != nil {
		c.recordProblem("refresh dep cache during reconcile", depErr)
	}
	useFreshDeps := depsComplete && depErr == nil

	// Project after the deps read (see applyReadyProjection). The reconcile
	// pass never marked the snapshot partial on an enrichment failure — the
	// rows it just listed are whole either way — so it discards the
	// completeness verdict and keeps only the problem-log entry.
	// Its backing read still counts toward the latency that sets the cadence.
	projectStart := time.Now()
	enriched, _ := c.applyReadyProjection("reconcile ready projection", fresh)
	bdLatency := listLatency + time.Since(projectStart)
	for _, b := range enriched {
		if _, kept := freshByID[b.ID]; kept {
			freshByID[b.ID] = cloneBead(b)
		}
	}

	c.mu.Lock()
	if startSeq < c.fenceFloor || c.fullScanGen > startScan {
		// A full Prime merged after this scan started: a replace dropped the
		// per-row fences its merge would need, and either branch may hold
		// rows newer than this scan's (reconciles do not overlap). The Prime
		// is at least as complete, so the pass merges nothing, including the
		// shared tail's store-wide flags; only its latency still counts.
		// The Prime may have listed before a request this run took, so the
		// request is re-armed: its run must list after it.
		c.recordReconcileLatencyLocked(bdLatency)
		c.recomputeCadenceLocked()
		c.mu.Unlock()
		if requested {
			c.rearmReconcileRequest()
		}
		return
	}
	now := c.clockNow()
	res := c.mergeSnapshotLocked(freshByID, confirmedClosed, deferred, resolvedBaselines, depMap, useFreshDeps, depErr != nil, startSeq, now)
	durMs := float64(time.Since(start).Microseconds()) / 1000.0
	c.stats.LastReconcileMs = durMs
	c.recordReconcileLatencyLocked(bdLatency)
	c.recomputeCadenceLocked()
	c.updateStatsLocked()
	logLine, emit := c.reconcileSuccessLogLocked(now, time.Since(start), res.adds, res.removes, res.updates)
	c.mu.Unlock()
	if emit {
		c.logf("%s", logLine)
	}
	c.notifyChanges(ChangeScan, res.notifications)
	// The pass may have evicted a row some read had already installed as
	// closed; its close is still queued, and a pass with no other change has
	// nothing else to drain it.
	c.announceUnannouncedCloses()
}

// mergeAction is what the reconcile merge does with one id.
type mergeAction int

const (
	// mergeAbsorb installs the fresh row via
	// absorbFreshLocked{depsExplicit freshDeps, seqClearGuarded, clearDirty:true}.
	mergeAbsorb mergeAction = iota
	// mergeEvict removes the cached row via evictLocked.
	mergeEvict
	// mergeSkipFenced leaves everything for id untouched: a tombstone, beadSeq
	// or writeSeq fence > startSeq proves local state is newer than the snapshot.
	mergeSkipFenced
	// mergeSkipRecentLocal leaves everything for id untouched: the recency
	// window (5 s) protects an in-flight local write bd may not reflect yet.
	mergeSkipRecentLocal
	// mergeGCFences drops id's orphan dirty, beadSeq, localBeadAt and deps
	// entries. Its write fences (writeSeq, writeAt, deletedSeq) stay, retained
	// until pruneRetainedFencesLocked collects them. Only reachable when id
	// has no row on either side.
	mergeGCFences
)

// mergeDecision is the pure per-id verdict of reconcileMergeDecision. Payload
// assembly (confirmedClosed override, cloneBead) and counter bookkeeping stay
// at the seam call site.
type mergeDecision struct {
	action mergeAction
	// notification is the event type to synthesize: "", "bead.created",
	// "bead.updated", or "bead.closed".
	notification string
	// degradeDepsComplete reports that this skip leaves the cached deps map an
	// unfaithful projection of the fresh full scan, so the pass must fold
	// nextDepsComplete = false and dep readers fall back to the backing. Two
	// shapes trip it: a coverage hole (cached row with no deps entry), and a
	// recency-keep that retains cached deps which diverge from the fresh
	// snapshot's deps (the row's body is kept as local truth, but its deps can
	// no longer be claimed complete). The first shape matches the two Branch-A
	// skip-arm degradations; the second closes the D4 contract gap where a
	// recency-keep could serve stale cached deps under depsComplete=true.
	degradeDepsComplete bool
}

// mergeRowInput is the complete per-id state the decision depends on.
// Everything is a value; zero values are the documented "absent" sentinels
// (mutationSeq starts at 1 — noteMutationLocked pre-increments — so seq 0
// means "no entry"; time.Time zero means "no recency stamp").
type mergeRowInput struct {
	freshExists   bool // id present in freshByID (post-recoverMissingFromList)
	fresh         Bead
	freshDeps     []Dep // depsForReconcileLocked output, computed by caller
	cachedExists  bool  // id present in c.beads
	cached        Bead
	cachedDeps    []Dep // c.deps[id] value (nil when absent)
	hasCachedDeps bool  // c.deps[id] presence — distinct from nil/empty value
	deletedAtSeq  uint64
	beadAtSeq     uint64
	writeAtSeq    uint64 // c.writeSeq[id]: a local write fences even after its beadSeq cleared
	startSeq      uint64
	localAt       time.Time
	now           time.Time // the single pass-level clock read
	skipLabels    bool
}

// fencedAfterSnapshot reports whether a tombstone, mutation or local write
// newer than the snapshot owns id, so the snapshot must not touch it.
func (in mergeRowInput) fencedAfterSnapshot() bool {
	return in.deletedAtSeq > in.startSeq || in.beadAtSeq > in.startSeq || in.writeAtSeq > in.startSeq
}

// reconcileMergeDecision decides the fate of one id's state transition in the
// collapsed reconcile: the absorb loop, the eviction loop, and the fence/deps
// GC sweep all route through it. It is pure — no receiver, no locks, no map
// mutation, no clock reads, no I/O — so it is exhaustively enumerable and
// trivially comparable in the differential gate. The fence ordering in each
// case is tombstone/seq fence beats recency beats mutate.
func reconcileMergeDecision(in mergeRowInput) mergeDecision {
	switch {
	case in.freshExists: // absorb-loop cell
		if in.fencedAfterSnapshot() {
			return mergeDecision{
				action:              mergeSkipFenced,
				degradeDepsComplete: in.cachedExists && !in.hasCachedDeps,
			}
		}
		if in.cachedExists &&
			recentLocalMutation(in.localAt, in.now) &&
			beadChanged(in.cached, in.fresh, in.skipLabels) {
			return mergeDecision{
				action:              mergeSkipRecentLocal,
				degradeDepsComplete: !in.hasCachedDeps || depsChanged(in.cachedDeps, in.freshDeps),
			}
		}
		n := ""
		switch {
		case !in.cachedExists:
			n = "bead.created"
		case beadChanged(in.cached, in.fresh, in.skipLabels):
			n = "bead.updated"
		case depsChanged(in.cachedDeps, in.freshDeps):
			n = "bead.updated"
		}
		return mergeDecision{action: mergeAbsorb, notification: n}

	case in.cachedExists: // eviction-loop cell (id absent from snapshot)
		if in.fencedAfterSnapshot() {
			return mergeDecision{action: mergeSkipFenced}
		}
		if in.cached.Status != "closed" && recentLocalMutation(in.localAt, in.now) {
			return mergeDecision{action: mergeSkipRecentLocal}
		}
		n := ""
		if in.cached.Status != "closed" {
			n = "bead.closed"
		}
		return mergeDecision{action: mergeEvict, notification: n}

	default: // fence-GC cell (no row on either side; orphan fence/deps only)
		if in.fencedAfterSnapshot() {
			return mergeDecision{action: mergeSkipFenced}
		}
		if recentLocalMutation(in.localAt, in.now) {
			return mergeDecision{action: mergeSkipRecentLocal}
		}
		return mergeDecision{action: mergeGCFences}
	}
}

// mergeSectionResult carries the deterministic outputs of mergeSnapshotLocked
// back to runReconciliation: the notifications to emit after unlock and the
// per-pass add/remove/update counts.
type mergeSectionResult struct {
	notifications []cacheNotification
	adds          int64
	removes       int64
	updates       int64
}

// mergeSnapshotLocked applies a full-scan snapshot to the cache under c.mu.
// It is the deterministic seam of runReconciliation: pure in-memory, no I/O,
// no clock reads (now injected), no notifications emitted (returned for the
// caller to emit after unlock). Every per-id fate is decided by
// reconcileMergeDecision; the four index sets it iterates (freshByID, the
// cached rows absent from freshByID, the resolved baseline ids, and the orphan
// fence/deps ids) are pairwise disjoint, so the passes cannot perturb each
// other. deferred names the freshByID entries recoverMissingFromList filled
// from the cache because it could not read the backing row: they are held, not
// absorbed, so their row, mark and fences stay as they were.
// resolvedBaselines names the eviction baselines this pass's point read
// resolved (closed or gone behind the cache): the baseline step announces
// their closes. depsReadFailed reports that the snapshot's dependency read
// failed: a row that does not answer for its edges then keeps its mark. It
// bumps scanGen and fullScanGen, so a refetch whose read predates the merge
// installs nothing over it, and a Prime whose listing predates it skips its
// merge. Caller must hold c.mu (write lock).
func (c *CachingStore) mergeSnapshotLocked(
	freshByID map[string]Bead, confirmedClosed map[string]Bead, deferred map[string]struct{},
	resolvedBaselines map[string]struct{},
	depMap map[string][]Dep, useFreshDeps, depsReadFailed bool,
	startSeq uint64, now time.Time,
) mergeSectionResult {
	c.scanGen++
	c.fullScanGen = c.scanGen
	// A row the cache holds again is its own close baseline; drop the
	// eviction baseline a conditional write left behind so no later step
	// announces a close the held-row paths already account for.
	for id := range c.beads {
		delete(c.evictedOpen, id)
	}
	// Preserve a cached is_blocked for any row the projection did not return
	// this cycle. Two cases land here: a full projection failure (enrichErr
	// left every row unenriched) and the narrower race where a row is still
	// open in the list snapshot but closes before the bounded active-row
	// projection query, so the SQL no longer returns it. Without preservation
	// the row's is_blocked flips false->nil and beadChanged emits a spurious
	// bead.updated. The guards inside drop the preservation when the row's deps
	// or a blocking target's status actually changed, so a real transition is
	// never masked. Runs first, on pre-merge state, because it reads other
	// rows' cached status.
	c.preserveCachedReadyProjectionLocked(freshByID, depMap, useFreshDeps)

	res := mergeSectionResult{notifications: make([]cacheNotification, 0, len(freshByID))}
	nextDepsComplete, coverageLost := useFreshDeps, "reconcile: dependency read incomplete"

	// 1. Absorb loop — over freshByID. Classification reads pre-absorb state.
	for id, freshBead := range freshByID {
		if _, held := deferred[id]; held {
			// No backing read backs this entry: absorbing it would clear
			// the mark of a raced write on the cache's own copy.
			continue
		}
		freshDeps := c.depsForReconcileLocked(id, freshBead, depMap, useFreshDeps)
		cached, cachedExists := c.beads[id]
		cachedDeps, hasCachedDeps := c.deps[id]
		d := reconcileMergeDecision(mergeRowInput{
			freshExists:   true,
			fresh:         freshBead,
			freshDeps:     freshDeps,
			cachedExists:  cachedExists,
			cached:        cached,
			cachedDeps:    cachedDeps,
			hasCachedDeps: hasCachedDeps,
			deletedAtSeq:  c.deletedSeq[id],
			beadAtSeq:     c.beadSeq[id],
			writeAtSeq:    c.writeSeq[id],
			startSeq:      startSeq,
			localAt:       c.localBeadAt[id],
			now:           now,
			skipLabels:    true,
		})
		if d.degradeDepsComplete && nextDepsComplete {
			nextDepsComplete, coverageLost = false, "reconcile: skipped a row whose cached edges it could not verify"
		}
		if d.action != mergeAbsorb {
			continue
		}
		switch d.notification {
		case "bead.created":
			res.adds++
			res.notifications = append(res.notifications, cacheNotification{
				eventType: "bead.created",
				bead:      cloneBead(freshBead),
			})
		case "bead.updated":
			res.updates++
			res.notifications = append(res.notifications, cacheNotification{
				eventType: "bead.updated",
				bead:      cloneBead(freshBead),
			})
		}
		c.absorbFreshLocked(id, freshBead, now, absorbOpts{
			depsMode: depsExplicit,
			deps:     freshDeps,
			seqMode:  seqClearGuarded,
			// preserveCachedReadyProjectionLocked above already decided, per
			// row, which cached verdicts survive this cycle — on the blocking
			// targets' fresh statuses, which no single-row absorb can see. Its
			// refusals are the rows whose verdict really may have changed, so
			// they must land as unanswerable rather than be re-preserved here.
			readyMode: readyFromFresh,
			// With the deps read failed, a row that omits its edges installs
			// cached or field-derived ones, which may predate a raced
			// dependency write.
			clearDirty: !depsReadFailed || c.rowAnswersEdges(freshBead),
		})
	}

	// 2. Eviction loop — over c.beads \ freshByID. Deleting the current key
	//    inside range c.beads is safe per the Go spec.
	for id, cached := range c.beads {
		if _, exists := freshByID[id]; exists {
			continue
		}
		d := reconcileMergeDecision(mergeRowInput{
			freshExists:  false,
			cachedExists: true,
			cached:       cached,
			deletedAtSeq: c.deletedSeq[id],
			beadAtSeq:    c.beadSeq[id],
			writeAtSeq:   c.writeSeq[id],
			startSeq:     startSeq,
			localAt:      c.localBeadAt[id],
			now:          now,
			skipLabels:   true,
		})
		if d.action != mergeEvict {
			continue
		}
		res.removes++
		if d.notification == "bead.closed" {
			// A closing write in flight for this row must not announce
			// the close again once it finds the row evicted.
			c.noteCloseAnnouncedLocked(id)
			closed := cloneBead(cached)
			setBeadStatus(&closed, "closed")
			if freshClosed, ok := confirmedClosed[id]; ok {
				closed = cloneBead(freshClosed)
				// Recorded under the lock, before the notification goes
				// out, so a refresh that reads this close in between does
				// not announce it again (RefreshRowReport's
				// AnnounceUnheldClose).
				c.recordAnnouncedCloseLocked(id, freshClosed, now)
			}
			res.notifications = append(res.notifications, cacheNotification{
				eventType: "bead.closed",
				bead:      closed,
			})
		}
		c.evictLocked(id)
	}

	// 2b. Baseline closes — the ids whose open row a conditional write
	//     evicted and this pass's point read resolved (recoverMissingFromList).
	//     The eviction loop above cannot see them (no held row), and the
	//     orphan sweep below must not collect their fences before the close is
	//     announced. The decision input mirrors the held path: the baseline
	//     stands in for the cached row, so the same fence and local-write
	//     recency tests decide whether this pass announces or keeps it.
	if len(resolvedBaselines) > 0 {
		baselineIDs := make([]string, 0, len(resolvedBaselines))
		for id := range resolvedBaselines {
			baselineIDs = append(baselineIDs, id)
		}
		sort.Strings(baselineIDs)
		for _, id := range baselineIDs {
			baseline, ok := c.evictedOpen[id]
			if !ok {
				// Dropped since the read resolved it (an install made the id
				// held, or it was deleted): the held-row paths own it.
				continue
			}
			d := reconcileMergeDecision(mergeRowInput{
				freshExists:  false,
				cachedExists: true,
				cached:       baseline,
				deletedAtSeq: c.deletedSeq[id],
				beadAtSeq:    c.beadSeq[id],
				writeAtSeq:   c.writeSeq[id],
				startSeq:     startSeq,
				localAt:      c.localBeadAt[id],
				now:          now,
				skipLabels:   true,
			})
			if d.action != mergeEvict {
				// Fenced or inside the local-write hold: keep the baseline
				// for a later pass. The orphan sweep applies the same tests,
				// so it keeps this id's fences too.
				continue
			}
			if d.notification == "bead.closed" {
				// Same shape as the held path in step 2.
				c.noteCloseAnnouncedLocked(id)
				closed := cloneBead(baseline)
				setBeadStatus(&closed, "closed")
				if freshClosed, ok := confirmedClosed[id]; ok {
					closed = cloneBead(freshClosed)
					// Recorded under the lock, before the notification goes
					// out, so a refresh that reads this close in between does
					// not announce it again (RefreshRowReport's
					// AnnounceUnheldClose).
					c.recordAnnouncedCloseLocked(id, freshClosed, now)
				}
				res.notifications = append(res.notifications, cacheNotification{
					eventType: "bead.closed",
					bead:      closed,
				})
			}
			c.evictLocked(id)
			delete(c.evictedOpen, id)
		}
	}

	// 3. Fence/deps-GC sweep — over orphan ids (a fence or deps entry with no
	//    row on either side). Replaces Branch B's implicit wholesale reset:
	//    stale orphans are collected, recent ones kept one more cycle, and
	//    write fences are retained for at least recentWriteVerifyWindow, then
	//    pruned. The id set is snapshotted before deleting to avoid
	//    iterate-while-delete.
	for _, id := range c.orphanFenceIDsLocked(freshByID) {
		c.retainFencesLocked(id, now)
		d := reconcileMergeDecision(mergeRowInput{
			freshExists:  false,
			cachedExists: false,
			deletedAtSeq: c.deletedSeq[id],
			beadAtSeq:    c.beadSeq[id],
			writeAtSeq:   c.writeSeq[id],
			startSeq:     startSeq,
			localAt:      c.localBeadAt[id],
			now:          now,
			skipLabels:   true,
		})
		if d.action != mergeGCFences {
			continue
		}
		delete(c.dirty, id)
		delete(c.beadSeq, id)
		delete(c.localBeadAt, id)
		delete(c.deps, id)
	}
	c.pruneRetainedFencesLocked(now)
	c.pruneAnnouncedClosesLocked(now)
	c.pruneSilentClosesLocked()

	// 4. Shared tail (was duplicated per branch).
	c.syncFailures = 0
	c.setDepsCompleteLocked(nextDepsComplete, coverageLost)
	c.primePartialErr = nil
	c.advanceObservationLocked()
	c.promoteLiveLocked()
	c.stats.LastReconcileAt = now
	c.stats.Adds += res.adds
	c.stats.Removes += res.removes
	c.stats.Updates += res.updates
	c.markFreshLocked(now)
	return res
}

// orphanFenceIDsLocked returns the ids carrying a fence or deps entry but no
// cached row and no fresh row this cycle — the fence/deps-GC sweep's work set.
// Caller must hold c.mu.
func (c *CachingStore) orphanFenceIDsLocked(freshByID map[string]Bead) []string {
	seen := make(map[string]struct{})
	add := func(id string) {
		if _, ok := c.beads[id]; ok {
			return
		}
		if _, ok := freshByID[id]; ok {
			return
		}
		seen[id] = struct{}{}
	}
	for id := range c.deletedSeq {
		add(id)
	}
	for id := range c.dirty {
		add(id)
	}
	for id := range c.beadSeq {
		add(id)
	}
	for id := range c.localBeadAt {
		add(id)
	}
	for id := range c.writeSeq {
		add(id)
	}
	for id := range c.deps {
		add(id)
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	return ids
}

// promoteLiveLocked marks the cache live after a clean full-scan
// reconciliation. A successful reconcile loads the same complete active
// snapshot (identical ListQuery and dep fetch) a successful Prime would,
// so it promotes unconditionally — not just degraded→live but also
// partial/uninitialized→live. This makes the reconciler a convergence
// path for stores whose initial full prime failed or never ran: without
// it such a store serves its PrimeActive-era snapshot indefinitely while
// only event-bus writes update it, and storage-level state created
// before the controller started (e.g. routed pool work awaiting pickup)
// stays invisible until something happens to touch the bead. Caller must
// hold c.mu (write lock).
func (c *CachingStore) promoteLiveLocked() {
	c.state = cacheLive
	// Re-arm the one-shot circuit-breaker signal. promoteLiveLocked is the single
	// live-promotion point — both prime() and the reconcile success paths route
	// through it — so resetting here ensures a store that recovers via reconcile
	// (not just prime) will fire the trip log again on a subsequent re-degrade.
	// Without this, a flapping store emits the breaker signal at most once.
	c.circuitTripped = false
}

// reconcileSuccessLogLocked composes the per-reconcile success log line
// and returns (line, true) when emission is permitted by the
// cacheReconcileSuccessLogWindow rate limiter, or ("", false) otherwise.
// Updates lastReconcileLogAt on emit. Caller must hold c.mu.
//
// Gap context: runReconciliation previously emitted no log line on
// successful cache refresh. Cadence transitions and errors were logged,
// but a reconciler ticking quietly with stale data produced no operator-
// visible signal. On a T7920 incident 2026-05-26 a stale cache went
// undetected for 2h 31m. This line gives the operator a heartbeat plus
// diff counts and bd-list duration without flooding the log.
func (c *CachingStore) reconcileSuccessLogLocked(now time.Time, elapsed time.Duration, adds, removes, updates int64) (string, bool) {
	if !c.lastReconcileLogAt.IsZero() && now.Sub(c.lastReconcileLogAt) < cacheReconcileSuccessLogWindow {
		return "", false
	}
	c.lastReconcileLogAt = now
	rig := c.idPrefix
	if rig == "" {
		rig = "(no-prefix)"
	}
	cadence := c.stats.CadenceDriver
	if cadence == "" {
		cadence = "default"
	}
	return fmt.Sprintf(
		"beads cache: reconciled rig=%s beads=%d adds=%d updates=%d removes=%d took=%s cadence=%s",
		rig, len(c.beads), adds, updates, removes, elapsed.Round(time.Millisecond), cadence,
	), true
}

func (c *CachingStore) depsForReconcileLocked(id string, freshBead Bead, depMap map[string][]Dep, useFreshDeps bool) []Dep {
	if useFreshDeps {
		return cloneDeps(depMap[id])
	}
	freshDeps := depsFromBeadFields(freshBead)
	if _, ok := c.backing.(*BdStore); ok {
		return freshDeps
	}
	if len(freshDeps) == 0 {
		if cachedDeps, ok := c.deps[id]; ok && len(cachedDeps) > 0 {
			return cloneDeps(cachedDeps)
		}
	}
	return freshDeps
}

// recoverMissingFromList re-fetches any cached active bead that didn't appear
// in freshByID and merges verified-alive ones back. This guards against
// cleanly incomplete List results: a List that drops an active bead must not
// synthesize a spurious bead.closed event for it.
//
// On ErrNotFound the bead is left absent so the diff path can emit
// bead.closed as before. When Get confirms a closed bead, the returned map
// carries that fresh row so the diff path can emit an authoritative close
// payload instead of a stale cached status flip. On any other error the cached
// entry is merged back conservatively, deferring the close to a later scan
// when the backing store's state is unambiguous; the second map names those
// deferred ids so the merge holds them rather than absorbing an unread row.
//
// It also point-reads every eviction baseline (evictedOpen) whose id is
// neither held nor in freshByID: a rejected conditional write removed the row
// from serving, so the held-row scan above cannot see it, and without this
// read a close that landed behind the cache would never be announced. The
// third map names the baselines the read resolved — closed (its fresh row
// joined confirmedClosed), or gone — which the merge's baseline step then
// announces. A baseline read still open rejoins freshByID like a
// recovered-alive held row, and one the read could not settle (an error, or an
// id mismatch) stays for a later pass and counts a deferral. Callers must own
// freshByID and not access it concurrently while recovery is running.
func (c *CachingStore) recoverMissingFromList(freshByID map[string]Bead) (map[string]Bead, map[string]struct{}, map[string]struct{}) {
	c.mu.RLock()
	candidates := make(map[string]Bead)
	for id, b := range c.beads {
		if _, ok := freshByID[id]; ok {
			continue
		}
		if b.Status == "closed" {
			continue
		}
		candidates[id] = cloneBead(b)
	}
	var baselineIDs []string
	for id := range c.evictedOpen {
		if _, ok := freshByID[id]; ok {
			continue
		}
		if _, held := c.beads[id]; held {
			continue
		}
		baselineIDs = append(baselineIDs, id)
	}
	c.mu.RUnlock()
	if len(candidates) == 0 && len(baselineIDs) == 0 {
		return nil, nil, nil
	}
	var confirmedClosed map[string]Bead
	var deferred map[string]struct{}
	var resolvedBaselines map[string]struct{}
	deferCached := func(id string, cached Bead) {
		if deferred == nil {
			deferred = make(map[string]struct{})
		}
		freshByID[id] = cached
		deferred[id] = struct{}{}
	}
	resolveBaseline := func(id string) {
		if resolvedBaselines == nil {
			resolvedBaselines = make(map[string]struct{})
		}
		resolvedBaselines[id] = struct{}{}
	}
	var recoveredAlive int64
	var deferredClose int64
	for id, cached := range candidates {
		bead, err := c.backing.Get(id)
		switch {
		case err == nil:
			if bead.ID != id {
				c.recordProblem(
					"verify missing bead before close",
					fmt.Errorf("%s: backing returned bead %q", id, bead.ID),
				)
				deferCached(id, cached)
				deferredClose++
				continue
			}
			if bead.Status == "closed" {
				if confirmedClosed == nil {
					confirmedClosed = make(map[string]Bead)
				}
				confirmedClosed[id] = cloneBead(bead)
				continue
			}
			freshByID[id] = cloneBead(bead)
			recoveredAlive++
		case errors.Is(err, ErrNotFound):
			// Confirmed gone; let the diff path emit bead.closed.
		default:
			c.recordProblem(
				"verify missing bead before close",
				fmt.Errorf("%s: %w", id, err),
			)
			deferCached(id, cached)
			deferredClose++
		}
	}
	sort.Strings(baselineIDs)
	for _, id := range baselineIDs {
		bead, err := c.backing.Get(id)
		switch {
		case err == nil:
			if bead.ID != id {
				c.recordProblem(
					"verify evicted bead before close",
					fmt.Errorf("%s: backing returned bead %q", id, bead.ID),
				)
				deferredClose++
				continue
			}
			if bead.Status == "closed" {
				if confirmedClosed == nil {
					confirmedClosed = make(map[string]Bead)
				}
				confirmedClosed[id] = cloneBead(bead)
				resolveBaseline(id)
				continue
			}
			// Still open behind the cache: re-prime it like a recovered-alive
			// held row. Nothing goes into the resolved set — there is no close
			// to announce — and the merge's install drops the baseline.
			freshByID[id] = cloneBead(bead)
			recoveredAlive++
		case errors.Is(err, ErrNotFound):
			// Confirmed gone; the merge's baseline step announces the close
			// from the baseline.
			resolveBaseline(id)
		default:
			c.recordProblem(
				"verify evicted bead before close",
				fmt.Errorf("%s: %w", id, err),
			)
			deferredClose++
		}
	}
	if recoveredAlive != 0 || deferredClose != 0 {
		c.mu.Lock()
		c.stats.ReconcileRecoveries += recoveredAlive
		c.stats.ReconcileCloseDeferrals += deferredClose
		c.mu.Unlock()
	}
	return confirmedClosed, deferred, resolvedBaselines
}

func (c *CachingStore) preserveCachedReadyProjectionLocked(items map[string]Bead, depMap map[string][]Dep, useFreshDeps bool) {
	for id, item := range items {
		if item.IsBlocked != nil {
			continue
		}
		cached, ok := c.beads[id]
		if !ok || cached.IsBlocked == nil {
			continue
		}
		freshDeps := c.depsForReconcileLocked(id, item, depMap, useFreshDeps)
		if depsChanged(c.deps[id], freshDeps) {
			continue
		}
		if c.readyBlockingDependencyTargetStatusChangedLocked(freshDeps, items) {
			continue
		}
		item.IsBlocked = cloneBoolPtr(cached.IsBlocked)
		items[id] = item
	}
}

func (c *CachingStore) readyBlockingDependencyTargetStatusChangedLocked(deps []Dep, items map[string]Bead) bool {
	for _, dep := range deps {
		if !isReadyBlockingDependencyType(dep.Type) {
			continue
		}
		cachedTarget, cachedOK := c.beads[dep.DependsOnID]
		freshTarget, freshOK := items[dep.DependsOnID]
		if !freshOK {
			continue
		}
		if !cachedOK {
			return true
		}
		if cachedTarget.Status != freshTarget.Status {
			return true
		}
	}
	return false
}
