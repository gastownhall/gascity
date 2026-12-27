package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
)

// The controller's live demand reads back off after a failure.
//
// The controller reads each demand leg live: the raw-status open List
// (demandReads.RawOpen) and the unfiltered Ready (demandReads.ReadyAll, and the
// legacy tick's demand fingerprint). The legacy reconciler reads them in its
// tick and the v2 external-reads lane at its own pace. A store slower than its
// read budget, such as a hosted HTTP store under load, fails those reads after
// spending the budget. Each reader already treats a failed read as non-fatal:
// the legacy demand point tops a failed Ready up from the cached tier, the v2
// lane keeps serving the leg's last good recording while it is fresh, and a
// read that leaves a gap marks what it covered partial, which retains rather
// than drains. But nothing remembered the failure. A legacy pass that spent a
// 90 s budget ended with its next tick already queued, a lane read that ended
// late woke the lane, and every patrol started the same reads again, keeping
// the store as busy as one budget-long read per leg and read.
//
// demandLiveBackoff is that memory. After a live read of a store fails (an
// error that is not a partial result), the store's live demand reads, that read
// and the other, are skipped until the window ends: both reach the same server,
// and the one that has not failed yet would only wait out the same budget. A
// skipped read returns no rows and an error, as the failure did, so every
// reader takes the path it takes for that failure. The backoff retains no rows.
// A successful read clears its own read's count; a partial result neither
// starts nor clears one, since the store answered. It mirrors the API's
// active-work backoff (activeWorkBackoff), on the controller's patrol.

// demandLiveBackoffFloor and demandLiveBackoffMax bound the window. A failure
// skips the store for one patrol interval, or for twice as long as the failed
// read itself ran when that is longer (demandLiveBackoffBase). The patrol puts
// the next patrol pass inside the window; the read's own run time covers what
// a budget-long read leaves behind it: the ticks that queued while it ran, the
// lane pass its late end wakes, and the store's other read. The window is never
// shorter than the floor, the active-work backoff's base, so a sub-second
// patrol does not re-read a failing store in a hot loop. Each further
// consecutive failure doubles the window up to the max, or up to the first
// window when that is longer. The max bounds both the load a store that stays
// down still sees (one probe per window) and how long after it recovers the
// readers go on serving their failure path.
const (
	demandLiveBackoffFloor = 2 * time.Second
	demandLiveBackoffMax   = 5 * time.Minute
)

// demandLiveRead names a live demand read the backoff gates, as the demand
// pass's store-read records spell it.
type demandLiveRead string

const (
	demandLiveReadOpen  demandLiveRead = "list_open" // demandReads.RawOpen
	demandLiveReadReady demandLiveRead = "ready"     // demandReads.ReadyAll, the demand fingerprint
)

// demandLiveReads are the reads one store's hold covers.
var demandLiveReads = [...]demandLiveRead{demandLiveReadOpen, demandLiveReadReady}

// errDemandLiveReadBackedOff marks a live demand read the backoff skipped.
var errDemandLiveReadBackedOff = errors.New("live demand read backed off")

// demandLiveReadSkipped is the error a skipped read returns: a hard failure,
// never a partial result, so each reader treats it as it treats the failure
// that started the window. It names the skipped read and the read whose
// failure holds the store (the same read, or the store's other one), and
// carries that failure as text only: it unwraps to errDemandLiveReadBackedOff
// alone, so no reader branches on the earlier failure's identity. Its text is
// fixed for the window, so a v2 recording or a demand fingerprint that holds
// it does not change while it repeats.
type demandLiveReadSkipped struct {
	read     demandLiveRead
	cause    demandLiveRead
	failures int
	until    time.Time
	last     string
}

func (e *demandLiveReadSkipped) Error() string {
	held := "is skipped"
	if e.cause != e.read {
		held = fmt.Sprintf("holds the store's live %s read", e.read)
	}
	return fmt.Sprintf("%v: the live %s read failed %d consecutive time(s) and %s until %s; last failure: %s",
		errDemandLiveReadBackedOff, e.cause, e.failures, held, e.until.UTC().Format(time.RFC3339), e.last)
}

func (e *demandLiveReadSkipped) Unwrap() error { return errDemandLiveReadBackedOff }

// demandLiveBackoff remembers, across demand passes, the live reads that
// failed and when the store may be read again, by store and read. A caller keys
// a store by the physical store it reads, beads.PhysicalStoreKey of
// demandLabelKey, which looks through the bead-policy front door when that is
// the outermost layer, as every demand read point passes it, and through the
// class handles below it, so those read points share one store's entries; the
// backoff itself takes no store. The zero value is ready to use; a nil
// *demandLiveBackoff never backs off.
type demandLiveBackoff struct {
	// clock is the time the windows run on; nil is the real clock.
	clock clock.Clock
	// logf takes the once-per-window skip line; nil is log.Printf.
	logf func(format string, args ...any)

	mu      sync.Mutex
	entries map[demandLiveBackoffKey]*demandLiveBackoffEntry
}

type demandLiveBackoffKey struct {
	store string
	read  demandLiveRead
}

type demandLiveBackoffEntry struct {
	failures int
	until    time.Time
	last     string
	// logged says the window's first skip was logged.
	logged bool
}

func (b *demandLiveBackoff) now() time.Time {
	if b.clock == nil {
		return time.Now()
	}
	return b.clock.Now()
}

// read runs fetch, the live read named by read of the store keyed store,
// unless a failure of either of the store's live reads holds the store back;
// then it returns no rows and a *demandLiveReadSkipped. After fetch, a success
// clears read's count, a failure that is not a partial result starts or
// lengthens the store's hold (its first window demandLiveBackoffBase of patrol
// and fetch's run time), and a partial result leaves both as they were.
func (b *demandLiveBackoff) read(store string, read demandLiveRead, patrol time.Duration, fetch func() ([]beads.Bead, error)) ([]beads.Bead, error) {
	if b == nil {
		return fetch()
	}
	key := demandLiveBackoffKey{store: store, read: read}
	if err := b.skip(key); err != nil {
		return nil, err
	}
	started := b.now()
	rows, err := fetch()
	b.observe(key, demandLiveBackoffBase(patrol, b.now().Sub(started)), err)
	return rows, err
}

// skip returns the error a read of key returns while its store is held, or
// nil when it may run. The first skip of each window is logged, after the lock
// is released.
func (b *demandLiveBackoff) skip(key demandLiveBackoffKey) error {
	b.mu.Lock()
	now := b.now()
	b.forgetLocked(now)
	var cause demandLiveRead
	var held *demandLiveBackoffEntry
	for _, read := range demandLiveReads {
		e := b.entries[demandLiveBackoffKey{store: key.store, read: read}]
		if e != nil && now.Before(e.until) && (held == nil || e.until.After(held.until)) {
			cause, held = read, e
		}
	}
	if held == nil {
		b.mu.Unlock()
		return nil
	}
	skipped := &demandLiveReadSkipped{read: key.read, cause: cause, failures: held.failures, until: held.until, last: held.last}
	first := !held.logged
	held.logged = true
	logf := b.logf
	b.mu.Unlock()
	if first {
		if logf == nil {
			logf = log.Printf
		}
		logf("demand: skipping the live demand reads of store %s until %s: its live %s read failed %d consecutive time(s); until then its readers serve what they serve on that failure. Last failure: %s",
			key.store, held.until.UTC().Format(time.RFC3339), cause, held.failures, held.last)
	}
	return skipped
}

// forgetLocked drops the entries whose window ended more than the max ago:
// no pass has tried the read since, so its store is no longer read (closed, or
// reopened as another store), and a store opened later at the same address,
// which its key would match, must not inherit it. Callers hold mu.
func (b *demandLiveBackoff) forgetLocked(now time.Time) {
	for key, e := range b.entries {
		if now.Sub(e.until) > demandLiveBackoffMax {
			delete(b.entries, key)
		}
	}
}

// observe records the outcome of a read of key whose failure would hold the
// store for base, doubled per consecutive failure.
func (b *demandLiveBackoff) observe(key demandLiveBackoffKey, base time.Duration, err error) {
	if err != nil && beads.IsPartialResult(err) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err == nil {
		delete(b.entries, key)
		return
	}
	if b.entries == nil {
		b.entries = make(map[demandLiveBackoffKey]*demandLiveBackoffEntry)
	}
	e := b.entries[key]
	if e == nil {
		e = &demandLiveBackoffEntry{}
		b.entries[key] = e
	}
	e.failures++
	e.until = b.now().Add(demandLiveBackoffWindow(base, e.failures))
	e.last = err.Error()
	e.logged = false
}

// demandLiveBackoffBase is the first window of a read that failed after
// running for elapsed: one patrol, or twice elapsed when that is longer, up to
// the max.
func demandLiveBackoffBase(patrol, elapsed time.Duration) time.Duration {
	return max(patrol, min(2*elapsed, demandLiveBackoffMax))
}

// demandLiveBackoffWindow is how long a read that has just failed for the
// failures-th consecutive time holds its store: base (at least the floor),
// doubled for each failure after the first, up to the max, or up to base when
// base is longer.
func demandLiveBackoffWindow(base time.Duration, failures int) time.Duration {
	base = max(base, demandLiveBackoffFloor)
	limit := max(demandLiveBackoffMax, base)
	window := base
	for i := 1; i < failures && window < limit; i++ {
		window *= 2
	}
	return min(window, limit)
}

// controllerDemandReads is a legacy demand pass's reads for the city at
// cityPath under cfg: legacy's, with the live ones gated by the city's
// backoff when a controller of the city runs in this process, and nil, the
// legacy reads unchanged, when none does.
func controllerDemandReads(cityPath string, cfg *config.City) demandReads {
	backoff := demandLiveBackoffFor(cityPath)
	if backoff == nil {
		return nil
	}
	return legacyDemandReads{backoff: backoff, patrol: demandPatrol(cfg)}
}

// demandPatrol is cfg's patrol interval, the backoff's first window; zero
// (the floor) with no config.
func demandPatrol(cfg *config.City) time.Duration {
	if cfg == nil {
		return 0
	}
	return cfg.Daemon.PatrolIntervalDuration()
}

// withDemandReads makes the cache read its snapshots, and hand its pass,
// through reads (nil is legacy), and returns the cache.
func (c *readyDemandCache) withDemandReads(reads demandReads) *readyDemandCache {
	if c == nil {
		return c
	}
	c.reads = reads
	return c
}

// demandLiveBackoffs maps a normalized city path to its controller's demand
// live-read backoff. The demand passes reach it by city path, as they reach
// the claim-loop guard (claimLoopGuards): the legacy pass runs behind a build
// function that holds the city path but not the runtime. A process that runs
// no controller, every CLI command, registers none, and its demand reads are
// untouched.
var demandLiveBackoffs sync.Map // normalized city path → *demandLiveBackoff

// registerDemandLiveBackoff publishes b for cityPath until ctx ends, and
// returns the unregistration, which also runs when ctx ends. It removes b only
// while b is still the city's backoff, so a stale one never unpublishes its
// successor.
func registerDemandLiveBackoff(ctx context.Context, cityPath string, b *demandLiveBackoff) (unregister func()) {
	key := normalizePathForCompare(cityPath)
	demandLiveBackoffs.Store(key, b)
	unregister = func() { demandLiveBackoffs.CompareAndDelete(key, b) }
	if ctx != nil {
		context.AfterFunc(ctx, unregister)
	}
	return unregister
}

// demandLiveBackoffFor is cityPath's registered backoff, or nil.
func demandLiveBackoffFor(cityPath string) *demandLiveBackoff {
	if strings.TrimSpace(cityPath) == "" {
		return nil
	}
	b, ok := demandLiveBackoffs.Load(normalizePathForCompare(cityPath))
	if !ok {
		return nil
	}
	return b.(*demandLiveBackoff)
}
