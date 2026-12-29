package main

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/readywork"
	"github.com/gastownhall/gascity/internal/session"
)

// The controller-demand read seam (CONTRACT C0.4 as amended by AM6). Legacy's
// demand collectors read through six calls: the live open List, the cached
// List, the live and the cached unfiltered Ready, the Ready limit, and the
// closed named-session index. They
// take them from a demandReads, threaded through readyDemandCache (its reads
// field) and as a parameter of collectOpenUnassignedRoutedWork, so the v2
// allocator can run the same collectors, with every partial rule they carry,
// and get parity with legacy by construction.
//
// legacyDemandReads is today's calls, unchanged: a nil reads is legacy. A
// controller's passes give it the city's live-read backoff, which skips a live
// read of a store that just failed it (demand_live_backoff.go).
// v2DemandReads does no remote I/O. An exact leg (its CachingStore's backing
// declares beads.CachedReadExact) is read through its cache, which refreshes
// dirty rows and falls back to the local backing when it cannot serve; any
// other leg's live reads come from the external-reads lane's recording
// (allocator_backstop_lane.go).
//
// Unwired in this slice: P3-5a's gather builds a v2DemandReads per pass, and
// P3-7 starts the external-reads lane.

var (
	errDemandRecordingMissing = errors.New("no external-reads recording for this leg")
	errDemandRecordingStale   = errors.New("external-reads recording is stale")
	errDemandRecordingUngated = errors.New("external-reads recording of this split-city leg's Ready was not gated")
	errDemandLegUncached      = errors.New("leg has no cache to read")
	// errDemandRecordingBeforeRepairs: the recorded read started before the
	// demand repairs step's last run ended, so it may not show that run's
	// writes.
	errDemandRecordingBeforeRepairs = errors.New("external-reads recording predates the last demand repairs run")
	errDemandRecordingFailed        = errors.New("external-reads recording of this leg holds a failed read")
)

// demandReads answers the controller-demand reads for one pass. Results are
// read-only: they may alias a memo or a recording.
type demandReads interface {
	// RawOpen is the open-status List the backing filters by raw status
	// (listOpenForControllerDemandLive).
	RawOpen(store beads.Store) ([]beads.Bead, error)
	// Cached is the cached-tier List (listBothTiersForControllerDemand).
	Cached(store beads.Store, query beads.ListQuery) ([]beads.Bead, error)
	// ReadyAll is the unfiltered live Ready, both tiers.
	ReadyAll(store beads.Store) ([]beads.Bead, error)
	// CachedReady is the unfiltered cached Ready, both tiers, that
	// controllerDemandReady tops a failed live read up from.
	CachedReady(store beads.Store) ([]beads.Bead, error)
	// ReadyLimit caps the assigned-work Ready read.
	ReadyLimit(cfg *config.City) int
	// ClosedNamedIndex is the city store's closed named-session index
	// (readyAssignedWorkAssignees). It reads closed history.
	ClosedNamedIndex(store beads.Store) (session.ClosedNamedSessionBeadIndex, error)
}

// demandReadsOrLegacy treats a nil reads as legacy.
func demandReadsOrLegacy(reads demandReads) demandReads {
	if reads == nil {
		return legacyDemandReads{}
	}
	return reads
}

// demandReads returns the reads this cache's pass uses. A nil cache is legacy.
func (c *readyDemandCache) demandReads() demandReads {
	if c == nil {
		return legacyDemandReads{}
	}
	return demandReadsOrLegacy(c.reads)
}

// newReadyDemandCacheWithReads is newReadyDemandCache for a pass that reads
// through reads.
func newReadyDemandCacheWithReads(reads demandReads) *readyDemandCache {
	c := newReadyDemandCache()
	c.reads = reads
	return c
}

// legacyDemandReads is the legacy reconciler's demand reads, call for call.
// The zero value is today's calls. With backoff set (a controller's passes,
// controllerDemandReads and the external-reads lane), RawOpen and ReadyAll
// skip a store whose same live read just failed, patrol being the backoff's
// first window (demandLiveBackoff).
type legacyDemandReads struct {
	backoff *demandLiveBackoff
	patrol  time.Duration
	// run, set by rawOpenRunReads, is one demand repairs run's memo of its
	// good open Lists.
	run *rawOpenRun
	// lane, set by the demand repairs step, serves a lane-fed leg's open List
	// and Ready from the external-reads recording when it can.
	lane *laneRecordedReads
}

func (r legacyDemandReads) RawOpen(store beads.Store) ([]beads.Bead, error) {
	var key rawOpenKey
	if v := reflect.ValueOf(store); store != nil && v.Kind() == reflect.Pointer {
		key = rawOpenKey{typ: v.Type(), ptr: v.Pointer()}
	}
	if rows, ok := r.run.replayed(key); ok {
		return rows, nil
	}
	if _, exact := demandLegCache(store); !exact && r.lane != nil {
		if rows, ok := r.lane.rawOpen(r.lane.rec.lookup(sourceDemand, store, r.lane.now)); ok {
			r.run.keep(key, rows, nil)
			return rows, nil
		}
	}
	read := func() ([]beads.Bead, error) { return listOpenForControllerDemandLive(store) }
	var rows []beads.Bead
	var err error
	if r.backoff == nil {
		rows, err = read()
	} else {
		rows, err = r.backoff.read(beads.PhysicalStoreKey(demandLabelKey(store)), demandLiveReadOpen, r.patrol, read)
	}
	r.run.keep(key, rows, err)
	return rows, err
}

func (legacyDemandReads) Cached(store beads.Store, query beads.ListQuery) ([]beads.Bead, error) {
	return listBothTiersForControllerDemand(store, query)
}

func (r legacyDemandReads) ReadyAll(store beads.Store) ([]beads.Bead, error) {
	if _, exact := demandLegCache(store); !exact && r.lane != nil && r.lane.rec != nil {
		return r.lane.ready(r.lane.rec.lookup(sourceDemand, store, r.lane.now))
	}
	read := func() ([]beads.Bead, error) {
		return beads.HandlesFor(store).Live.Ready(beads.ReadyQuery{TierMode: beads.TierBoth})
	}
	if r.backoff == nil {
		return read()
	}
	return r.backoff.read(beads.PhysicalStoreKey(demandLabelKey(store)), demandLiveReadReady, r.patrol, read)
}

func (legacyDemandReads) CachedReady(store beads.Store) ([]beads.Bead, error) {
	return beads.HandlesFor(store).Cached.Ready(beads.ReadyQuery{TierMode: beads.TierBoth})
}

func (legacyDemandReads) ReadyLimit(cfg *config.City) int {
	return assignedWorkReadyLimit(cfg)
}

func (legacyDemandReads) ClosedNamedIndex(store beads.Store) (session.ClosedNamedSessionBeadIndex, error) {
	return session.BuildClosedNamedSessionBeadIndex(beads.SessionStore{Store: store})
}

// rawOpenRun is one demand repairs run's memo of the assigned collection's
// good live open Lists (runBackstopDemandRepairs), keyed by store identity.
// Until replay it keeps; from replay on, legacyDemandReads.RawOpen serves a
// kept store's rows and reads any other store live. A failed read is never
// kept, nor a read of a store with no pointer identity. A value lives for one
// run.
type rawOpenRun struct {
	mu     sync.Mutex
	kept   map[rawOpenKey][]beads.Bead
	replay bool
}

// rawOpenKey is a store's identity: its dynamic type and pointer. The zero
// key is a store with no pointer identity, which is never kept.
type rawOpenKey struct {
	typ reflect.Type
	ptr uintptr
}

// replayed returns a kept read once the run replays. A nil run has none.
func (m *rawOpenRun) replayed(key rawOpenKey) ([]beads.Bead, bool) {
	if m == nil || key == (rawOpenKey{}) {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rows, ok := m.kept[key]
	return rows, ok && m.replay
}

// keep keeps a good read until the run replays. A nil run keeps nothing.
func (m *rawOpenRun) keep(key rawOpenKey, rows []beads.Bead, err error) {
	if m == nil || key == (rawOpenKey{}) || err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.replay {
		m.kept[key] = rows
	}
}

// rawOpenRunReads splits reads for one demand repairs run: the assigned
// collection's reads, which keep each good open List, and, given the writes
// the assigned repairs made, the routed collection's. With no writes nothing
// this run did can have moved a row into or out of a kept open List, so the
// routed collection replays them; with any, it gets reads itself less any
// recording (laneRecordedReads), so every store is read live, as before. Only
// legacy's reads keep; any other reads are returned unchanged for both.
func rawOpenRunReads(reads demandReads) (assigned demandReads, routed func(writes int) demandReads) {
	legacy, ok := demandReadsOrLegacy(reads).(legacyDemandReads)
	if !ok || legacy.run != nil {
		return reads, func(int) demandReads { return reads }
	}
	live := legacy
	live.lane = nil
	legacy.run = &rawOpenRun{kept: make(map[rawOpenKey][]beads.Bead)}
	return legacy, func(writes int) demandReads {
		if writes != 0 {
			return live
		}
		legacy.run.mu.Lock()
		legacy.run.replay = true
		legacy.run.mu.Unlock()
		return legacy
	}
}

// laneRecordedReads serves a demand repairs run's live reads of a lane-fed
// leg from the external-reads recording, as of now: a read the recording
// holds good and fresh, that started after the step's last run ended (after),
// so it saw that run's writes. An open List it cannot serve is read live
// through the backoff (legacyDemandReads); a Ready it cannot serve is a
// partial result with no rows, never a live read: a lane-fed leg's Ready is
// the read too slow to repeat in the step, and the rows it adds to the
// assigned collection wait for a later run. With no recording yet, both are
// read live. An exact leg is never served from it: the lane does not record
// its open List.
type laneRecordedReads struct {
	rec   *externalReadsRecording
	now   time.Time
	after time.Time
}

// rawOpen serves the leg's open List unless it failed, now or in the read a
// kept result stands in for. A kept result's open List is the last good one,
// within its freshness.
func (l *laneRecordedReads) rawOpen(s sourceResult, err error) ([]beads.Bead, bool) {
	if err != nil || !s.StartedAt.After(l.after) || s.rawOpenFailing() {
		return nil, false
	}
	return s.Leg.RawOpen, true
}

// ready serves the leg's Ready only from a result whose every read answered
// (goodDemand) with no failure kept on it. On a split city's gate leg that is
// the gated Ready: it holds back the rows the cross-store rule blocks.
func (l *laneRecordedReads) ready(s sourceResult, err error) ([]beads.Bead, error) {
	switch {
	case err != nil:
	case !s.StartedAt.After(l.after):
		err = errDemandRecordingBeforeRepairs
	case s.FailedRead != nil || !s.goodDemand():
		err = errDemandRecordingFailed
	default:
		return s.Leg.ReadyAll, nil
	}
	return nil, &beads.PartialResultError{Op: "demand repairs ready", Err: err}
}

// demandLegCache classifies a demand leg: its CachingStore, behind the
// bead-policy front door, and whether the leg is exact (the cache's backing
// declares beads.CachedReadExact). A leg with no CachingStore is not exact.
func demandLegCache(store beads.Store) (cache *beads.CachingStore, exact bool) {
	cache, ok := demandLabelKey(store).(*beads.CachingStore)
	if !ok || cache == nil {
		return nil, false
	}
	declarer, ok := cache.Backing().(beads.CachedReadExact)
	return cache, ok && declarer.CachedReadExact()
}

// v2DemandReads is the v2 allocator's demand reads for one pass, at one
// clock (now). Per read:
//
//   - RawOpen and ReadyAll on an exact leg: the cache's List{open}, less the
//     rows the backing's Live "open" leaves out (beads.LiveOpenLeavesOut),
//     and its strict ReadyContext, falling back to Ready, which reads the
//     local backing. On an exact backing the cached status is the raw status
//     and the cached ready projection is complete.
//   - RawOpen and ReadyAll on any other leg: the recording's copy of
//     legacy's own live read. A missing source, or one past its freshness,
//     is a PartialResultError with no rows: the collectors
//     mark the leg's templates partial (retain, block create) instead of
//     reading zero demand. A bd leg's cache folds blocked work into "open"
//     (EB-42o8), so it is never read for these.
//   - ReadyAll on a split city's gate leg (crossStoreGateLegs), exact or not:
//     the recording's Ready as the lane gated it (legRecording.gatedReady),
//     because judging a row's cross-store blockers reads other stores. One
//     the lane did not gate is a PartialResultError with no rows. On an
//     exact gate leg, the rows the cross-store rule settles by the leg's own
//     verdict are judged from its cache instead (ReadyAll).
//   - Cached: the cache's List on an exact leg; the strict cached List on
//     any other, with no live fallback.
//   - CachedReady: unavailable, so ReadyAll is the whole Ready answer.
//   - ReadyLimit: none. The assigned Ready set is not truncated by
//     max_wakes_per_tick (BEHAVIORS #31 F).
//   - ClosedNamedIndex: the recording's copy, on every leg. No cache holds
//     closed history, so the lane reads it live whether or not the leg is
//     exact. Missing or expired, it is the zero index with an error, which
//     readyAssignedWorkAssignees reads as no closed phantom (fail open, as
//     legacy does on a failed read).
//
// A strict read the cache refuses (a dirty row, a busy or unprimed cache) is
// a PartialResultError; an exact leg never reads strict alone. Reads are
// memoized per leg and shape for the pass and are safe for the collectors'
// concurrent legs.
type v2DemandReads struct {
	now time.Time
	rec *externalReadsRecording
	// gateLegs are a split city's cross-store gate legs, set by gatherDemand
	// before the first read; nil on a city that relocates nothing.
	gateLegs []readywork.Leg

	mu   sync.Mutex
	memo map[demandLegRead]*readyDemandEntry
}

// demandLegRead names one read of one leg: the store behind the policy front
// door, and the read's shape.
type demandLegRead struct {
	leg   beads.Store
	shape string
}

// newV2DemandReads returns the reads for one pass at now. rec is the
// external-reads lane's latest recording (nil before its first pass), each
// source served while fresh.
func newV2DemandReads(now time.Time, rec *externalReadsRecording) *v2DemandReads {
	return &v2DemandReads{
		now:  now,
		rec:  rec,
		memo: make(map[demandLegRead]*readyDemandEntry),
	}
}

func (r *v2DemandReads) RawOpen(store beads.Store) ([]beads.Bead, error) {
	cache, exact := demandLegCache(store)
	if !exact {
		return r.recorded(store, "raw_open", func(l legRecording) ([]beads.Bead, error) { return l.RawOpen, l.RawOpenErr })
	}
	return r.once(demandLegRead{leg: cache, shape: "raw_open"}, func() ([]beads.Bead, error) {
		rows, err := cache.List(beads.ListQuery{Status: "open", AllowScan: true, TierMode: beads.TierBoth})
		return exactLegRawOpen(rows, r.now), err
	})
}

// exactLegRawOpen is an exact leg's raw open from its cache's open rows: those
// rows less the ones the backing's own Live "open" leaves out
// (beads.LiveOpenLeavesOut). It returns a new slice, since rows may alias the
// cache.
func exactLegRawOpen(rows []beads.Bead, now time.Time) []beads.Bead {
	if len(rows) == 0 {
		return rows
	}
	out := make([]beads.Bead, 0, len(rows))
	for _, b := range rows {
		if !beads.LiveOpenLeavesOut(b, now) {
			out = append(out, b)
		}
	}
	return out
}

// Cached memoizes by status alone: the collectors' cached Lists differ only
// in their Status.
func (r *v2DemandReads) Cached(store beads.Store, query beads.ListQuery) ([]beads.Bead, error) {
	query.Live, query.TierMode = false, beads.TierBoth
	shape := "cached:" + query.Status
	cache, exact := demandLegCache(store)
	if cache == nil {
		return nil, &beads.PartialResultError{Op: "v2 demand " + shape, Err: errDemandLegUncached}
	}
	return r.once(demandLegRead{leg: cache, shape: shape}, func() ([]beads.Bead, error) {
		if exact {
			return cache.List(query)
		}
		if rows, ok := cache.CachedList(query); ok {
			return rows, nil
		}
		return nil, &beads.PartialResultError{Op: "v2 demand " + shape, Err: beads.ErrCacheUnavailable}
	})
}

// ReadyAll on a split city's gate leg is the external-reads lane's gated
// recording, except for the rows the cross-store rule settles by the leg's own
// verdict (readywork.OwnVerdictStands), which an exact leg's cache judges in
// the pass (withOwnVerdictRows). Those rows need no other store, so the pass
// reads them as it reads an unsplit city's exact leg, and a row whose
// in-namespace blocker just closed is served on the next pass rather than
// after the lane's next recording.
//
// A recording that is missing, stale, ungated or failed is served exactly as
// before, rows and error alike: the partial leg retains its templates and
// blocks their creates, so a fresh half buys nothing there, and serving it
// without the error would under-count the other half. A cache that cannot
// judge leaves the recording to serve alone, so the pass reads no backing.
func (r *v2DemandReads) ReadyAll(store beads.Store) ([]beads.Bead, error) {
	if own := crossStoreGateLeg(r.gateLegs, store); own >= 0 {
		recorded, err := r.recorded(store, "ready", legRecording.gatedReady)
		cache, exact := demandLegCache(store)
		if err != nil || !exact {
			return recorded, err
		}
		leg := r.gateLegs[own]
		return r.once(demandLegRead{leg: cache, shape: "gated-ready"}, func() ([]beads.Bead, error) {
			judged, err := cache.ReadyJudgmentContext(context.Background(), beads.ReadyQuery{TierMode: beads.TierBoth})
			if err != nil {
				return recorded, nil
			}
			return withOwnVerdictRows(recorded, judged, func(id string, deps []beads.Dep) bool {
				return readywork.OwnVerdictStands(leg, id, deps, judged.Holds)
			}), nil
		})
	}
	cache, exact := demandLegCache(store)
	if !exact {
		return r.recorded(store, "ready", func(l legRecording) ([]beads.Bead, error) { return l.ReadyAll, l.ReadyAllErr })
	}
	return r.once(demandLegRead{leg: cache, shape: "ready"}, func() ([]beads.Bead, error) {
		query := beads.ReadyQuery{TierMode: beads.TierBoth}
		// Ready's dirty-row overlay serves only the zero query, so a refused
		// strict read takes Ready's local backing read.
		if rows, err := cache.ReadyContext(context.Background(), query); err == nil {
			return rows, nil
		}
		return cache.Ready(query)
	})
}

// withOwnVerdictRows merges a gate leg's Ready: a row the cache judged whose
// own verdict stands comes from the cache, served exactly when the cache
// finds it ready; every other row comes from the recording, as recorded.
func withOwnVerdictRows(recorded []beads.Bead, judged beads.ReadyJudgment, ownVerdict func(id string, deps []beads.Dep) bool) []beads.Bead {
	settled := func(id string) bool {
		deps, vouched := judged.Deps[id]
		return vouched && ownVerdict(id, deps)
	}
	rows := make([]beads.Bead, 0, len(recorded)+len(judged.Rows))
	for _, b := range recorded {
		if !settled(b.ID) {
			rows = append(rows, b)
		}
	}
	for _, b := range judged.Rows {
		if settled(b.ID) {
			rows = append(rows, b)
		}
	}
	beads.SortBeadsReadyOrder(rows)
	return rows
}

func (r *v2DemandReads) CachedReady(beads.Store) ([]beads.Bead, error) {
	return nil, beads.ErrCacheUnavailable
}

func (r *v2DemandReads) ReadyLimit(*config.City) int { return 0 }

func (r *v2DemandReads) ClosedNamedIndex(store beads.Store) (session.ClosedNamedSessionBeadIndex, error) {
	const shape = "closed_named_index"
	s, err := r.rec.lookup(sourceClosedNamed, store, r.now)
	if err != nil {
		return session.ClosedNamedSessionBeadIndex{}, &beads.PartialResultError{Op: "v2 demand " + shape, Err: err}
	}
	return s.ClosedNamed, s.Err
}

// recorded serves a lane-fed leg's live read from the external-reads
// recording. A source that failed whole (a timeout) fails both reads.
func (r *v2DemandReads) recorded(store beads.Store, shape string, pick func(legRecording) ([]beads.Bead, error)) ([]beads.Bead, error) {
	s, err := r.rec.lookup(sourceDemand, store, r.now)
	if err != nil {
		return nil, &beads.PartialResultError{Op: "v2 demand " + shape, Err: err}
	}
	if s.Err != nil {
		return nil, s.Err
	}
	return pick(s.Leg)
}

// once runs a leg's read once per pass.
func (r *v2DemandReads) once(key demandLegRead, read func() ([]beads.Bead, error)) ([]beads.Bead, error) {
	r.mu.Lock()
	e := r.memo[key]
	if e == nil {
		e = &readyDemandEntry{}
		r.memo[key] = e
	}
	r.mu.Unlock()
	e.once.Do(func() { e.rows, e.err = read() })
	return e.rows, e.err
}

// projectControlDispatcherRoutes is the demand half of
// repairControlDispatcherRoutesForStoreScope with no write budget: what
// legacy's in-tick repair leaves in the rows that openControlDispatcherDemand
// counts, minus the writes. It drops gc.routed_to from a control row whose
// owning scope has no dispatcher (a scope gap) and from one whose stored route
// differs from its scope's dispatcher (a repair the external-reads lane has not
// persisted yet); a row needing only its fallback marker cleared keeps its
// route. The writes are the lane's (runBackstopDemandRepairs), so a row the
// lane repaired counts on the first pass after its recording shows the new
// route.
//
// rows and refs are index-aligned, as the routed collection returns them. The
// projection is copy-on-write: rows may alias a recording, so they are never
// edited; the result shares rows with the input except the ones it changed.
// It returns the scope gaps the rows show.
func projectControlDispatcherRoutes(cfg *config.City, rows []beads.Bead, refs []string) ([]beads.Bead, []ControlDispatcherScopeGap) {
	if cfg == nil || len(rows) == 0 {
		return rows, nil
	}
	// With no store the repair defers every route it would rewrite.
	repair := newControlDispatcherRouteRepair(cfg, nil)
	// A misaligned input suppresses every control route and reports no gap,
	// as legacy does.
	aligned := len(rows) == len(refs)
	out, copied := rows, false
	for i := range rows {
		if !beadmeta.IsControlKind(strings.TrimSpace(rows[i].Metadata[beadmeta.KindMetadataKey])) {
			continue
		}
		b := rows[i]
		b.Metadata = maps.Clone(b.Metadata)
		if aligned {
			repair.repairBead(&b, nil, refs[i])
		} else {
			delete(b.Metadata, beadmeta.RoutedToMetadataKey)
		}
		if maps.Equal(b.Metadata, rows[i].Metadata) {
			continue
		}
		if !copied {
			out, copied = slices.Clone(rows), true
		}
		out[i] = b
	}
	if !aligned {
		return out, nil
	}
	return out, repair.scopeGaps
}
