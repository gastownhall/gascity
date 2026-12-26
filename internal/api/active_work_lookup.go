package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/storeref"
)

// activeWorkLookup bounds the active-work enrichment of one list response
// (GET /sessions, GET /agents). Every row's work-store reads draw on one
// statusStoreReadTimeout budget, charged only for the time reads take, so a
// stalled store costs the response the budget at most, not the backend's own
// timeout once per row, and the runtime probes between rows spend none of
// it. A clean cache answers at once, so it needs no budget and answers even
// once the budget is spent. The first failed read fails the lookup, as do a
// cache refresh the budget ran out waiting for and a read the spent budget
// refuses, and no store is read after it: a row whose search reaches a store
// its cache cannot answer resolves no work-store bead, since that unread store
// may hold the winning one, while a row the caches answer still resolves. The
// response reports the failure: the session lists in active_work_errors, the
// agent list as partial. A read that returns a partial result (some rows did
// not decode, or one tier of a policy-wrapped store failed) does not fail the
// lookup: its decoded rows still answer the rows they match, a row they do not
// match resolves no work-store bead, since the missing rows may hold its
// winning one, and the response reports the partial read the same way. One
// request's row loop uses it sequentially.
//
// The rows share their reads as well as the budget: each store is read at
// most once per response, for all of its in_progress work (activeWorkSetQuery),
// and every row resolves its identities against that one set in memory
// (firstActive). A per-row, per-identity read would cost a list of N rows
// with k identities N*k reads of each store, which on a bd-backed store whose
// cache cannot answer is N*k bd subprocesses (two each with wisps) per
// response, every response.
type activeWorkLookup struct {
	ctx    context.Context
	budget time.Duration
	left   time.Duration
	// err is the failure that fails the lookup; once set, no store is read.
	err error
	// reported is every failure the response reports: err, and any partial
	// read, which does not fail the lookup.
	reported []string
	// sets holds each store's in_progress work as read once for this
	// response, keyed by the rig name it was read through.
	sets map[string]activeWorkSet
	// backoff, when set, is the server's memory of stores whose live reads
	// failed, shared across responses (activeWorkBackoff).
	backoff *activeWorkBackoff
}

// activeWorkSet is one store's in_progress work, newest first, or ok false
// when the lookup could not read it. partial marks a read that returned only
// some of the store's rows: a row it holds is still found, but a miss proves
// nothing.
type activeWorkSet struct {
	rows    []beads.Bead
	ok      bool
	partial bool
}

// activeWorkSetQuery reads all of a store's in_progress work, newest first.
// Policy-wrapped stores widen it to both tiers, as they do the per-identity
// read it replaces, so wisps claimed by a session are found the same way.
var activeWorkSetQuery = beads.ListQuery{Status: "in_progress", Sort: beads.SortCreatedDesc}

// newActiveWorkLookup starts a lookup whose reads end with ctx, the request's
// context, or with the budget, whichever comes first. It keeps no memory of
// failures across responses; list handlers use Server.newActiveWorkLookup.
func newActiveWorkLookup(ctx context.Context) *activeWorkLookup {
	return &activeWorkLookup{ctx: ctx, budget: statusStoreReadTimeout, left: statusStoreReadTimeout}
}

// newActiveWorkLookup starts a list response's lookup that skips the live
// read of a store whose last live read failed until its backoff ends.
func (s *Server) newActiveWorkLookup(ctx context.Context) *activeWorkLookup {
	l := newActiveWorkLookup(ctx)
	l.backoff = &s.activeWorkBackoff
	return l
}

// firstActive returns the newest in_progress bead in store assigned to
// assignee, reading the store's in_progress set through list the first time
// any row asks for it and from memory after that. It reports false when the
// set could not be read; that failure, like a failed read, stands for every
// later row that reaches the store in this response. It also reports false
// when a partial set does not hold assignee's work, since the rows the read
// missed may.
func (l *activeWorkLookup) firstActive(state State, st storeref.Stores, rig string, store beads.WorkStore, assignee string) (string, bool) {
	set, read := l.sets[rig]
	if !read {
		rows, ok, partial := l.list(state, st, rig, store, activeWorkSetQuery)
		if ok {
			rows = slices.Clone(rows)
			beads.SortBeads(rows, beads.SortCreatedDesc)
		}
		set = activeWorkSet{rows: rows, ok: ok, partial: partial}
		if l.sets == nil {
			l.sets = make(map[string]activeWorkSet)
		}
		l.sets[rig] = set
	}
	if !set.ok {
		return "", false
	}
	for _, b := range set.rows {
		if b.Assignee == assignee && b.Status == "in_progress" {
			return b.ID, true
		}
	}
	return "", !set.partial
}

// list reads query from store, the work store the epoch st opened under rig,
// for one row under what is left of the budget, and charges the read's time
// to it. A store with a cache (beads.RefreshingCachedLister) answers from it
// when it can: a clean cache at once, a dirty one once the cache's own
// refresh of its dirty rows ends. That refresh runs on past the budget when
// it must, so a later row or response finds the rows refreshed. Any other
// read goes through statusListStoreWithTimeout, on the store's work leg in
// st (workLegByName). Once the lookup has failed, the budget is spent, or the
// store is backed off (activeWorkBackoff), only a clean cache answers, and
// nothing is read or refreshed. A read that fails, a refresh the budget ran
// out waiting for, a read the spent budget refuses, or a read the backoff
// skips fails the lookup; list then reports false. A read that returns a
// partial result reports ok and partial with the rows that did decode: the
// response reports it, but it neither fails the lookup nor backs the store
// off, since the store answered.
func (l *activeWorkLookup) list(state State, st storeref.Stores, rig string, store beads.WorkStore, query beads.ListQuery) (rows []beads.Bead, ok, partial bool) {
	spent := l.budget - l.left
	wait := l.left
	var backedOff time.Duration
	if l.err != nil {
		wait = 0
	} else if backedOff = l.backoff.remaining(rig); backedOff > 0 {
		// Checked before the cache, so a backed-off store's dirty cache
		// does not spend the budget refreshing from the failing store.
		wait = 0
	}
	ctx, cancel := context.WithTimeout(l.ctx, wait)
	defer cancel()
	start := time.Now()
	defer func() { l.left -= time.Since(start) }()
	if cache, ok := beads.As[beads.RefreshingCachedLister](store); ok {
		waiting := ctx.Err() == nil
		if rows, ok := cache.CachedListRefreshing(ctx, query); ok {
			return rows, true, false
		}
		if waiting && ctx.Err() != nil {
			l.fail(rig, l.noteSpent(fmt.Errorf("waiting for its cache to refresh its dirty rows: %w", ctx.Err()), spent))
			return nil, false, false
		}
	}
	if l.err != nil {
		return nil, false, false
	}
	if l.left <= 0 {
		l.fail(rig, fmt.Errorf("not read: earlier reads spent the %s active-work budget", l.budget))
		return nil, false, false
	}
	if backedOff > 0 {
		l.fail(rig, fmt.Errorf("not read: its last live read failed; next read in %s", backedOff.Round(time.Millisecond)))
		return nil, false, false
	}
	leg, err := workLegByName(st, state.CityName(), rig)
	if err != nil {
		l.fail(rig, err)
		return nil, false, false
	}
	rows, err = statusListStoreWithTimeout(ctx, state, leg, query)
	if err != nil && beads.IsPartialResult(err) {
		_ = l.note(rig, err)
		return rows, true, true
	}
	if err != nil {
		// Back the store off only for its own fault: not when the client
		// went away, nor when a budget earlier reads had mostly spent cut
		// it short. Any read charges the budget, a cache hit included, so
		// requiring nothing spent would exempt every store but the first.
		if l.ctx.Err() == nil && (spent < l.budget/2 || !errors.Is(err, context.DeadlineExceeded)) {
			l.backoff.failed(rig)
		}
		l.fail(rig, l.noteSpent(err, spent))
		return nil, false, false
	}
	l.backoff.succeeded(rig)
	return rows, true, false
}

// noteSpent adds to err, a read's failure, how much of the budget the reads
// before it had spent when the budget ended it, so the timeout does not read
// as a stall of the rig it ended on.
func (l *activeWorkLookup) noteSpent(err error, spent time.Duration) error {
	if spent > 0 && errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w (earlier reads had spent %s of the %s active-work budget)", err, formatSpent(spent), l.budget)
	}
	return err
}

// formatSpent renders the budget earlier reads spent, to the millisecond, or
// as under 1ms rather than a misleading 0s.
func formatSpent(spent time.Duration) string {
	if spent < time.Millisecond {
		return "under 1ms"
	}
	return spent.Round(time.Millisecond).String()
}

// fail records and logs the read failure that fails the lookup.
func (l *activeWorkLookup) fail(rig string, err error) {
	l.err = l.note(rig, err)
}

// note records and logs a read failure the response reports, and returns it.
func (l *activeWorkLookup) note(rig string, err error) error {
	err = fmt.Errorf("looking up active work in rig %q: %w", rig, err)
	l.reported = append(l.reported, err.Error())
	log.Printf("api: %v", err)
	return err
}

// failures is the failures a list response reports: the session lists'
// active_work_errors, the agent list's partial_errors.
func (l *activeWorkLookup) failures() []string {
	return l.reported
}

// activeWorkBackoffBase and activeWorkBackoffMax bound how long list
// responses skip the live active-work read of a store after it fails: the
// first failure skips it for the base, each further consecutive failure
// doubles that up to the max, and a successful read clears it. A store slower
// than the budget, such as a remote one behind an HTTP transport, otherwise
// has every list response start a live read the budget then kills.
var (
	activeWorkBackoffBase = 2 * time.Second
	activeWorkBackoffMax  = 30 * time.Second
)

// activeWorkBackoff remembers, across list responses, the stores whose live
// active-work reads failed and when they may be read again. Rows those stores'
// caches cannot answer resolve no work-store bead meanwhile, and the response
// reports why, as for any failed read. The zero value is ready to use; a nil
// *activeWorkBackoff never backs off.
type activeWorkBackoff struct {
	mu      sync.Mutex
	entries map[string]activeWorkBackoffEntry
}

type activeWorkBackoffEntry struct {
	failures int
	until    time.Time
}

// remaining is how long rig's store is still backed off, or zero.
func (b *activeWorkBackoff) remaining(rig string) time.Duration {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.entries[rig]
	if !ok {
		return 0
	}
	return max(time.Until(e.until), 0)
}

// failed records a failed live read of rig's store and backs it off.
func (b *activeWorkBackoff) failed(rig string) {
	if b == nil || activeWorkBackoffBase <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.entries == nil {
		b.entries = make(map[string]activeWorkBackoffEntry)
	}
	e := b.entries[rig]
	e.failures++
	delay := activeWorkBackoffBase
	for i := 1; i < e.failures && delay < activeWorkBackoffMax; i++ {
		delay *= 2
	}
	e.until = time.Now().Add(min(delay, activeWorkBackoffMax))
	b.entries[rig] = e
}

// succeeded clears rig's store's backoff after a successful live read.
func (b *activeWorkBackoff) succeeded(rig string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.entries, rig)
}
