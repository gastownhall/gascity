package beads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// CachingStore wraps a Store with an in-memory cache.
// Reads are served from memory when the cache is live. Writes pass
// through to the backing store and update the cache on success.
//
// Writes that emit no gc event (agents running bd directly, humans, raw SQL)
// reach the cache when the background reconciler's scan notices them,
// collapsed to the latest state, or sooner when a consumer that tails the
// scope's durable mutation journal refreshes the rows it names (RefreshRow,
// RefreshRowReport) and asks for a re-scan on a gap (RequestReconcile); the
// bd hook -> gc event emit path that once delivered them is gone
// (cmd/gc/hooks.go). ApplyEvent installs bead events
// from the event bus, which carries gc's own writes. The cache is therefore
// always potentially stale: a caller whose decision leads to a write must
// fence that write at the store, never trust the cached row.
//
// BdStore-backed caches can filter hook events by issue prefix. Other Store
// implementations are valid backings, but run without foreign-event filtering.
type CachingStore struct {
	backing  Store // runtime: usually *BdStore; tests and projections may use any Store
	idPrefix string
	// eventPrefixes, when set, are the id namespaces whose bead events this
	// cache applies, in place of idPrefix (WithEventIDPrefixes).
	eventPrefixes []string
	// logicalReadTier, when set, answers a read left at the zero tier
	// (TierIssues) across both tiers (WithLogicalReadTier).
	logicalReadTier bool
	epoch           uint64 // names this instance in every CacheRevision it issues
	// reconcileGate, when set, is asked before each periodic reconcile; a
	// false answer skips that cycle (WithReconcileGate).
	reconcileGate func() bool
	// storeWork, when set, counts each of the cache's own background reads as
	// its owner's store work (WithStoreWork).
	storeWork func() (end func())
	// now is the clock every window and due time reads (WithClock); nil
	// reads the real one. Read it through clockNow.
	now func() time.Time

	mu           sync.RWMutex
	beads        map[string]Bead
	deps         map[string][]Dep
	depsComplete bool
	dirty        map[string]struct{}
	beadSeq      map[string]uint64
	localBeadAt  map[string]time.Time
	writeSeq     map[string]uint64
	writeAt      map[string]time.Time // when writeSeq was stamped; cleared with it
	deletedSeq   map[string]uint64
	// retainedAt holds, for an id whose row left the cache with a write
	// fence, when a reconcile's sweep first found it gone. A fence is pruned
	// only once both this and its write stamp are older than
	// recentWriteVerifyWindow (pruneRetainedFencesLocked). A row a full Prime
	// replace brings back keeps its start, so if it leaves again its fences
	// can go sooner than a window after that; the floor still covers them.
	retainedAt  map[string]time.Time
	state       cacheState
	lastFreshAt time.Time
	// lastScanAt is when a Prime or PrimeActive last merged its listing of
	// the scope. Until the first reconcile it, not lastFreshAt, dates the
	// reconcile backstop, so writes, events and refreshes that keep the
	// cache fresh do not postpone the first re-scan.
	lastScanAt  time.Time
	mutationSeq uint64
	// fenceFloor is the highest fence the cache dropped: the mutationSeq at
	// the last full Prime replace, which drops beadSeq and deletedSeq, or a
	// retained write fence pruned since. An install whose start predates it
	// cannot be fenced per row and is refused (writeFencedLocked). A start
	// equal to it saw no newer mutation, so no fence it needed was dropped.
	fenceFloor          uint64
	observationRevision uint64
	// scanGen counts scan merges: a reconcile's (mergeSnapshotLocked), a
	// full Prime's in either branch, and a PrimeActive's. None moves
	// mutationSeq or a per-row fence, so a refetch captures it with its
	// startSeq and installs nothing if it moved (scanRacedLocked).
	scanGen uint64
	// fullScanGen is the scanGen of the latest reconcile or full Prime
	// merge. A reconcile, Prime or PrimeActive whose listing started before
	// it skips its merge: the full scan is at least as complete and may be
	// newer.
	fullScanGen     uint64
	primePartialErr error

	// readyProjectionDegraded latches when the backing store reported it cannot
	// serve the ready projection at all. It is deliberately NOT primePartialErr:
	// see readyReadsMustGoLive for what each flag costs which reads. Atomic
	// rather than mu-guarded because it is set from the prime/reconcile paths
	// and read under mu by the readiness readers.
	readyProjectionDegraded atomic.Bool

	// readyProjectionLost holds the rows whose is_blocked verdict this cache
	// HELD and then lost to a payload that could not carry it. Readiness reads
	// consult it through readyProjectionUnknownLocked, which explains why the
	// store-wide degrade latch is not enough and why "IsBlocked == nil" is not
	// the same question (ga-cfhgr).
	readyProjectionLost map[string]struct{}

	// unannouncedCloses holds rows this cache installed as closed over a cached
	// row that was not closed, on a path that did not itself announce the
	// transition: a live list, a dirty-row read, or an event patch observing a
	// close another process made (bd close, gc bd close). The next notification
	// drains them as bead.closed. Without it the reconcile pass later found an
	// already-closed row and evicted it silently, so the close was never
	// announced at all (gastownhall/gascity#6860, #2546). Each entry carries
	// the close generation it was queued under (queuedClose), and draining it
	// credits that generation only, so a stale close drained during a later
	// close's write does not cancel that close's announcement.
	// hasUnannouncedCloses mirrors len(unannouncedCloses) > 0 so the drain
	// costs no lock when idle.
	unannouncedCloses    map[string]queuedClose
	hasUnannouncedCloses atomic.Bool
	// unannouncedUpdates holds rows a read installed over a held open row
	// whose status, assignee or metadata it changed: another process's claim
	// or update that a live list, dirty-row read or dirty overlay saw before
	// the reconcile did. The next notification (or the read's own drain)
	// announces them as bead.updated, the update-shaped twin of
	// unannouncedCloses (see caching_store_read_announce.go).
	// hasUnannouncedUpdates mirrors len(unannouncedUpdates) > 0 so the drain
	// costs no lock when idle.
	unannouncedUpdates    map[string]Bead
	hasUnannouncedUpdates atomic.Bool
	// closeIntents tracks, per bead, the closing writes (Close, a closing
	// Update, the conditional closers) between their backing write and their
	// claim of the bead.closed announcement (claimCloseLocked), and the close
	// generation they are making (closeIntent). While one is in flight, a read
	// that caches the bead as closed with no cached row before it queues the
	// close too, so a close of a bead the cache never held is not swallowed as
	// an already-closed row (see trackCloseTransitionLocked). A write does not
	// claim a close announced elsewhere in its generation; a reopen starts a
	// new generation, so a close after it is announced again. CloseAll
	// registers no intent: its backing reports a count, not which ids it
	// closed, so it announces only the closes of rows the cache held, and the
	// close of a bead the cache never held is not announced by the write, even
	// when a read caches the closed row while the write is in flight. The
	// closed row it installs for such a bead is marked silently installed
	// (silentCloses), so a refresh with evidence of a recent close (the
	// ledger feed's) announces it once.
	closeIntents map[string]*closeIntent
	// announcedCloses holds the closes this cache announced (announcedClose):
	// every bead.closed emitChange sends, and the closes a reconcile announces
	// as it evicts a row the cache held open, recorded under the lock before
	// the notification goes out. A RefreshRowReport that then reads the same
	// version of the row closed does not announce that close again
	// (announcedCloseCoversLocked). A row installed not closed drops its entry,
	// and entries older than recentWriteVerifyWindow are pruned at each
	// reconcile merge and, once the record holds announcedClosesPruneAt
	// entries and announcedClosesPruneNext, as each announcement is recorded.
	announcedCloses map[string]announcedClose
	// silentCloses names the rows the cache holds closed that were installed
	// over no cached row by a path that announced no close (a write that only
	// refreshed the row, a conditional write's refetch, an applied event, a
	// list read): nothing told the bus they closed. A RefreshRowReport with
	// evidence of a recent close treats such a row as unheld
	// (announcesCloseLocked). An install that announces the close or leaves
	// the row open drops the mark, as does an eviction; each reconcile merge
	// drops the marks of rows it does not hold closed.
	silentCloses map[string]struct{}
	// evictedOpen holds, for an id whose held open row a conditional write's
	// eviction removed, that row — kept only as the baseline against which a
	// later close of the id is announced, never served as a cached row. A
	// rejected conditional write (a teardown release whose guard the closed
	// backing row now refuses) otherwise leaves no trace of the open row the
	// cache held: the reconcile scan lists open rows only, the recover pass
	// re-verifies only rows the cache still holds, and the close behind the
	// cache goes unannounced (gastownhall/gascity#5370). A baseline lives
	// until it is resolved — a reconcile pass that point-reads the id closed
	// or gone announces the close and drops it, one that reads it open
	// re-primes the row and drops it, an install of any row for the id drops
	// it, and a tombstone (the id deleted) drops it. A full Prime replace
	// keeps it: the next pass's pre-merge drop clears it if the id is held
	// again.
	evictedOpen map[string]Bead
	// announcedClosesPruneNext is twice the entries the last prune of
	// announcedCloses kept: recording a close prunes again only once the
	// record has grown to it, so between prunes the record grows to at most
	// twice what the last one kept (or announcedClosesPruneAt), and a burst
	// of closes whose prunes free nothing scans it a logarithmic number of
	// times.
	announcedClosesPruneNext int
	// announcedClosesPrunedAt is when announcedCloses was last pruned: a
	// record a window past it is pruned at the next announcement, whatever
	// announcedClosesPruneNext says.
	announcedClosesPrunedAt time.Time
	// localWrites tracks the local writes between their start and their
	// return, so a yielding RefreshRowReport does not announce a write's row
	// before the write absorbs it (localWritesInFlight).
	localWrites localWritesInFlight

	reconciling atomic.Bool
	// reconcileRequested is set by RequestReconcile, cleared when a
	// reconcile run starts, and set again when that run discards its merge;
	// while set the cache is due (nextReconcileDelay).
	reconcileRequested atomic.Bool
	// reconcileKick wakes the reconcile loop on a request (capacity 1).
	reconcileKick  chan struct{}
	syncFailures   int
	circuitTripped bool
	stats          CacheStats
	onChange       func(source ChangeSource, eventType, beadID, runID, sessionID, stepID string, dependsOnStepIDs *[]string, payload json.RawMessage)
	problemf       func(string)
	logger         *log.Logger
	problemLog     map[string]cacheProblemLogState

	// lastReconcileLogAt rate-limits the per-reconcile success log line
	// emitted by runReconciliation. Without this, a busy cache at SMALL
	// cadence (30 s) would still produce 2 lines/min — and at faster test
	// cadences would flood logs. cacheReconcileSuccessLogWindow caps the
	// rate at one line per minute, matching cacheProblemLogWindow.
	lastReconcileLogAt     time.Time
	primeMu                sync.Mutex
	primeRunning           bool
	primeCycle             *fullPrimeCycle
	lastFullPrimeStartedAt time.Time
	primeRetryDelay        func(attempt int) time.Duration

	lifecycleMu sync.Mutex
	lifecycleWG sync.WaitGroup
	cancelFn    context.CancelFunc
	stopCh      chan struct{}
	stopped     bool

	// latencyWindow holds the most recent reconciliation bd-list
	// durations for adaptive cadence decisions. Bounded at
	// cacheLatencyWindowSize.
	latencyWindow []time.Duration
	// latencyDriverActive tracks whether sustained high P95 latency has
	// promoted the cadence to MEDIUM and is keeping it there. Bead-count
	// pressure is independent and not reflected here. Demotion happens
	// once the rolling window has drained — see recomputeCadenceLocked.
	latencyDriverActive bool

	// eventCheckDeadline bounds a subprocess event check
	// (WithEventCheckDeadline); eventCheckBusy holds the one such check in
	// flight. eventCheckAfter replaces time.After for its deadline in tests.
	// The deadline is real time, not now's: it bounds a real process wait.
	eventCheckDeadline            time.Duration
	eventCheckBusy                atomic.Bool
	eventCheckAfter               func(time.Duration) <-chan time.Time
	applyEventBeforeCommitForTest func()

	// dirtyRefreshRun is the latest refresh of the dirty rows that
	// CachedListRefreshing starts (startDirtyRefresh), nil before the first.
	dirtyRefreshRun atomic.Pointer[dirtyRefresh]

	// ownEmits holds, per row, the snapshots this cache emitted within the
	// recency window, so applyEvent tells its own echoes from other writers'
	// events (ownEmission). ownEmitMu guards both and is never held while
	// taking c.mu.
	ownEmitMu       sync.Mutex
	ownEmits        map[string][]ownEmit
	ownEmitsSweptAt time.Time
}

// CacheObservation is an opaque, process-local stamp returned with a cached
// active-bead census. It is valid only with its originating CachingStore.
type CacheObservation struct {
	owner    *CachingStore
	revision uint64
	cacheRev CacheRevision
}

// CacheRev is the cache revision read in the same lock hold as the census,
// which reflects every write whose WriteRev it covers. A refused census
// carries the zero value. An admitted census taken before the cache's first
// mutation has Seq 0, so tell admission by ObservedList's ok, not the value.
func (o CacheObservation) CacheRev() CacheRevision {
	return o.cacheRev
}

// CacheRevision is a point in one CachingStore's mutation order: the watermark
// that tells a consumer when a clean census reflects its write. A census at r
// reflects a write at w when w.Epoch == r.Epoch and w.Seq <= r.Seq.
//
// Epoch names the CachingStore instance. Rebuilding the cache (a config reload
// does) restarts Seq under a new epoch, so revisions from different epochs are
// incomparable and a consumer must treat a mismatch as an unknown revision.
//
// A census is admitted only while the whole store's dirty set is empty, so any
// dirty row withholds a covering census from every consumer. A dirty row is
// refreshed by its next Get, by a List or Ready that overlays dirty rows, by
// the refresh CachedListRefreshing starts, or by the next reconcile. Count
// and CachedList never refresh one: Count falls back to the backing and
// CachedList declines. Rows go dirty after:
//   - a conditional write that failed and evicted (precondition, exhausted
//     retries, or a lost CAS);
//   - an ambiguous failure of a conditional write or SetMetadataBatch, whose
//     write revision the consumer must treat as unknown (Update, Close,
//     Reopen, SetMetadata, Create and DepAdd errors mark nothing);
//   - a failed post-write refresh in Update or ReleaseIfCurrent, in
//     SetMetadata or SetMetadataBatch on a row the cache does not hold, or in
//     Tx, graph apply or CloseAll (other verbs patch their own change into the
//     cached row and leave its dirty mark as it was, since the patch says
//     nothing about the rest of the row);
//   - an unconditional write that another local write or deletion of the row
//     overlapped, or that a full Prime replace overlapped: its own change,
//     laid over its refresh read or patched into the cached row, could roll
//     the other write back, so it installs nothing. Every write reaches the
//     backing (none is skipped on a cached match), so a same-value write the
//     backing commits nothing for still counts here: overlapping a real
//     write, it fences that write's install and marks the row dirty, and a
//     strict CachedList declines until a backing read settles it;
//   - a conditional write's refetch that failed, did not reflect the write,
//     or was superseded by a newer write racing it;
//   - an idempotent conditional write whose evicted row was not clean at the
//     expected revision, on a backend that does not re-stamp no-op writes;
//   - an atomic close whose returned row could not be attributed;
//   - a CloseIfMatch on a backing that hides closed rows from Get;
//   - an ApplyEvent whose verification against the backing fails or times
//     out, or whose field conflict the backing does not confirm while its
//     read equals the cached row (gastownhall/gascity#2927), a clean row's
//     unconfirmed field update included (mc-03lk4), and one within five
//     seconds of a local write to the row (mc-xlphf; only the cache's own
//     emission coming back drops there unchecked). A read that differs from
//     the cached row installs instead, stamped. An event merged onto a cached
//     row never clears a mark: it is not a backing read;
//   - an ApplyEvent for a row the cache does not hold that a local write or
//     deletion of the row overlapped;
//   - a refetch (Get, the overlay, a Live or Parent list, a conditional
//     write's install) that a reconcile, full Prime or PrimeActive merge
//     overlapped, when its read disagrees with what the cache then holds, or
//     an uncached ApplyEvent whose backing read disagrees with a row a
//     refresh installed after it. The two reads cannot be ordered, so the
//     refetch installs nothing and the mark sends the next read to the
//     backing.
//
// A row's write fences (writeSeq, writeAt, deletedSeq) outlive the row: when
// it leaves the cache, the next reconcile retains them, and a later one prunes
// them once the retention and the last write stamp are older than
// recentWriteVerifyWindow, raising the fence floor over each, so an install whose start predates a pruned fence spans more than the
// window and is refused as raced. A full Prime replace drops tombstones but
// raises the floor over them. An uncached event installs only a backing read
// of the row, never its raw patch.
//
// Known limits (not yet fenced), so a consumer must not trust more than this:
//   - Every field-changing bead.updated is verified against the backing
//     (mc-03lk4). A dependency-only update or a bead.created that conflicts
//     is verified only while the row's beadSeq is present or its last local
//     write is younger than recentWriteVerifyWindow (60s, the contract's
//     cache_lag_bound default). An older one applies unverified: until the
//     next reconcile re-reads the row, a clean census shows it without the
//     write while covering the write's WriteRev, so it undercounts. C5.15's
//     resync does not catch this, because the entry has already cleared.
//   - Every refresh assumes read-after-write: a backing read that lags a
//     committed delete can install the deleted row, the same exposure Get,
//     the dirty-row overlay and reconcile already carry.
//   - A raced write's dirty mark can survive a reconcile that runs within five
//     seconds of the write (the recency skip keeps the row); the first
//     reconcile after that, or any Get or overlay read of the row, drains it.
//   - The atomic conditional closer installs the row its backing returns
//     when no fence moved between the write's start and its eviction. It
//     checks only that the row has the right id and is closed, and otherwise
//     trusts it to be the committed row.
//   - A dependency write whose refresh failed patches its one edge into the
//     cached edge set. On a clean row the census then covers the write while
//     trusting that the rest of the cached edge set was current.
//   - Any dirty row refuses the census for the whole store, and there is no
//     API to drain dirty rows, so a consumer that needs bounded lag cannot
//     force it today. Overlapping local writes to one row leave it dirty,
//     which adds to that.
//   - On a backing whose rows omit edges, a path that installs a row without
//     reading its edges (a Live or Parent list, a conditional write's
//     refetch) or whose DepList read failed (a reconcile or full Prime)
//     keeps a dirty row's mark, but takes a clean row's cached or
//     field-derived edge set as current. A full Prime replace, or a reconcile
//     over a BdStore, whose dependency read failed installs the field-derived
//     set, empty on such a backing, so until a later scan reads the edges a
//     census can show a row without an edge a settled dependency write added.
//   - A scan can roll a refetch back. Get, the overlay and a Live or Parent
//     list clear or skip a row's beadSeq when they install it, except that
//     an install that put a row the cache did not hold, or changed a held
//     row's status, assignee or metadata, is stamped, as RefreshRow stamps a
//     changed row (fenceReadInstallLocked). A reconcile whose listing
//     predates an unstamped install, or a full Prime replace or PrimeActive
//     that no mutation followed, installs its older row over it. It covers
//     no local write (not a C5.4 breach) and lasts until the next scan.
//   - Two refetches of one row cannot be ordered. A refetch that began
//     before another's stamped install is refused, though its backing read
//     may be the newer one: the cache keeps the stamped row until a read that
//     begins after the stamp, or the next scan, installs the newer one.
//   - An uncached event installs only its backing read, so a new row whose
//     read fails or lags at event time waits for the next reconcile to
//     appear.
//   - A stale event that arrives late dirties the row. A delayed field
//     update older than the cached row is verified against the backing, does
//     not match, and, the backing read equalling the cached row, marks the
//     row dirty (gastownhall/gascity#2927) rather than merging; a backing
//     that lags the event looks the same. The mark refuses the census for
//     the whole store until a backing read of the row clears it, so a row
//     RefreshRow installed is not thereby visible in the next census.
//   - Within five seconds of a local write to a row, an event identical,
//     updated_at included, to a snapshot this cache emitted for the row in
//     that window is taken for its own echo and dropped unchecked
//     (mc-xlphf). Another writer that leaves the row exactly so, stamp
//     included (on a backing that stamps whole seconds, a revert within the
//     same second), is dropped with it: Get, List and a live list inside the
//     window serve the older row until the first live read, RefreshRow or
//     reconcile after the window.
//   - A verified bead.closed snapshot older than the backing row takes the
//     backing row, but the order is read from updated_at. A backing whose
//     updated_at is coarser than a close/reopen cycle can tie a delayed
//     snapshot from an earlier cycle with the current row, and the snapshot
//     then merges, rolling back the writes since.
//
// A store read without a CachingStore has no watermark at all; its consumers
// must fall back to per-row markers. The controller reads the work and rig
// ledgers and, on a split city, each relocated class binding through one, so
// every leg it censuses has a watermark. A one-shot CLI process's class
// stores have none.
type CacheRevision struct {
	Epoch uint64
	Seq   uint64
}

// cacheEpochs issues each CachingStore instance its epoch. Zero is reserved
// for the zero CacheRevision a refused census carries.
var cacheEpochs atomic.Uint64

var (
	_ ConditionalAssignmentReleaser = (*CachingStore)(nil)
	_ ConditionalAssigneeTransferer = (*CachingStore)(nil)
	_ AssignmentGuardedUpdater      = (*CachingStore)(nil)
	_ AtomicTxStore                 = (*CachingStore)(nil)
)

type cacheState int

const (
	cacheUninitialized cacheState = iota
	cachePartial                  // PrimeActive loaded active beads; active queries can use the cache immediately.
	cacheLive
	cacheDegraded
)

var partialPrimeStatuses = []string{"open", "in_progress"}

type cacheProblemLogState struct {
	lastAt     time.Time
	suppressed int64
}

type fullPrimeCycle struct {
	done chan struct{}
	err  error
}

// CacheStats exposes cache freshness, reconciliation, and problem state.
type CacheStats struct {
	TotalBeads              int
	TotalDeps               int
	LastFreshAt             time.Time
	LastReconcileAt         time.Time
	LastReconcileMs         float64
	Adds                    int64
	Removes                 int64
	Updates                 int64
	ReconcileRecoveries     int64
	ReconcileCloseDeferrals int64
	SyncFailures            int
	ProblemCount            int64
	LastProblemAt           time.Time
	LastProblem             string
	State                   string
	// StaggerOffsetMs is the one-shot startup delay applied between Prime
	// and the first reconciler tick, in milliseconds. Set once when
	// StartReconciler runs; zero if stagger is disabled.
	StaggerOffsetMs int64
	// CurrentReconcileInterval is the effective bd-list cadence the
	// reconciler is currently using. Composed as max(bead-count cadence,
	// latency cadence) — see adaptiveIntervalLocked.
	CurrentReconcileInterval time.Duration
	// LatencyP95Ms is the P95 of the most recent N=cacheLatencyWindowSize
	// reconciliation bd-list durations, in milliseconds. Zero until the
	// window has been filled.
	LatencyP95Ms float64
	// CadenceDriver names which input drives the current cadence:
	// "default" (SMALL, nothing pressuring), "bead-count" (>=1000 beads),
	// "latency" (P95 above the high-water mark), or "both" (bead count
	// and latency both push to MEDIUM).
	CadenceDriver string
	// ReconcileRequests counts RequestReconcile calls.
	ReconcileRequests int64
	// ReconcilePaused reports that the cache's reconcile gate (WithReconcileGate)
	// was closed when Stats ran, so its periodic re-scans are skipped until it opens.
	ReconcilePaused bool
}

const (
	maxCacheSyncFailures            = 5
	cacheReconcilePollInterval      = 5 * time.Second
	cacheReconcileIntervalSmall     = 30 * time.Second
	cacheLazyFullPrimeRetryInterval = cacheReconcileIntervalSmall
	cacheReconcileIntervalMedium    = 60 * time.Second
	cacheReconcileIntervalLarge     = 120 * time.Second
	cacheProblemLogWindow           = time.Minute
	cacheReconcileBaseBackoff       = 2 * time.Second
	cacheReconcileMaxBackoff        = 10 * time.Minute
	// cacheReconcileSuccessLogWindow rate-limits the per-reconcile success
	// log line. Reuses the one-minute pattern from cacheProblemLogWindow so
	// the reconciler's footprint in the operator-visible log stays bounded
	// regardless of cadence.
	cacheReconcileSuccessLogWindow = time.Minute
)

// StaggerOption configures the deterministic startup stagger applied
// between Prime and the first reconciler tick. N agents starting in
// lockstep would otherwise hit the shared dolt server simultaneously;
// the stagger spreads first-tick load across a 0–30 s window.
//
// Construct one via WithStaggerAuto, WithStaggerOff, or
// WithStaggerFixed at the call site for self-documenting intent. The
// zero value is equivalent to WithStaggerOff().
type StaggerOption struct {
	auto     bool
	fixed    bool
	explicit time.Duration
}

// WithStaggerAuto enables a deterministic per-agent stagger derived
// from FNV-32a(agentID) mod cacheReconcileIntervalSmall. The stagger
// is reproducible across runs given the same agent ID.
func WithStaggerAuto() StaggerOption {
	return StaggerOption{auto: true}
}

// WithStaggerOff disables stagger; the reconciler enters its loop with
// no startup delay. This is the default for tests so existing behavior
// is preserved.
func WithStaggerOff() StaggerOption {
	return StaggerOption{}
}

// WithStaggerFixed sets an explicit stagger duration regardless of
// agentID. Negative durations clamp to zero.
func WithStaggerFixed(d time.Duration) StaggerOption {
	if d < 0 {
		d = 0
	}
	return StaggerOption{fixed: true, explicit: d}
}

// resolve returns the concrete stagger duration for this option.
// agentID is consulted only when the option is WithStaggerAuto.
func (o StaggerOption) resolve(agentID string) time.Duration {
	switch {
	case o.fixed:
		return o.explicit
	case o.auto:
		return computeAutoStagger(agentID)
	}
	return 0
}

// computeAutoStagger hashes agentID with FNV-32a and reduces it modulo
// cacheReconcileIntervalSmall (in milliseconds). The result lies in
// [0, cacheReconcileIntervalSmall) and is fully deterministic — no
// time-seeding — so test runs reproduce.
func computeAutoStagger(agentID string) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(agentID))
	modMs := cacheReconcileIntervalSmall.Milliseconds()
	if modMs <= 0 {
		return 0
	}
	return time.Duration(int64(h.Sum32())%modMs) * time.Millisecond
}

// NewCachingStore wraps a Store with an in-memory read cache.
// Call Prime() before serving reads, then StartReconciler() for
// watchdog reconciliation. The onChange callback (optional) is called for
// each change with its source (see ChangeSource), event type and bead JSON.
//
// BdStore-backed caches filter hook events by issue prefix. Other Store
// implementations are valid backings, but run without foreign-event filtering.
//
// onChange receives the opaque run/session correlation ids resolved from the
// changed bead's metadata at the record site (see notifyChange); the wiring
// stamps them onto the recorded event so the redacted export can forward them
// as typed primitives without ever decoding the payload.
func NewCachingStore(backing Store, onChange func(source ChangeSource, eventType, beadID, runID, sessionID, stepID string, dependsOnStepIDs *[]string, payload json.RawMessage), opts ...CachingStoreOption) *CachingStore {
	prefix := ""
	bdBacking := false
	nilBdBacking := false
	if bd, ok := backing.(*BdStore); ok {
		bdBacking = true
		if bd == nil {
			nilBdBacking = true
		} else {
			prefix = bd.IDPrefix()
		}
	} else if backing, ok := backing.(interface{ IDPrefix() string }); ok {
		prefix = backing.IDPrefix()
	}
	cs := newCachingStore(backing, prefix, onChange)
	for _, opt := range opts {
		opt(cs)
	}
	switch {
	case backing == nil:
		cs.recordProblem("cache backing", errors.New("nil store backing; cache will panic on first use"))
	case nilBdBacking:
		cs.recordProblem("bd cache ownership", errors.New("nil *BdStore backing; cache will panic on first use"))
	case bdBacking && cs.idPrefix == "":
		cs.recordProblem("bd cache ownership", errors.New("missing issue prefix; foreign bead event filtering disabled"))
	}
	return cs
}

// CachingStoreOption configures a CachingStore at construction.
type CachingStoreOption func(*CachingStore)

// WithEventIDPrefixes sets the id namespaces whose bead events the cache
// applies. By default that is the backing's own mint prefix, which is right for
// a store that holds only what it mints. A bead engine serving several
// coordination classes holds rows under every namespace those classes reserve
// (the nudge queue's records, older per-class prefixes), and a cache filtering
// on the mint prefix alone would drop the events for all of them. IDPrefix still
// reports the mint prefix. Prefixes that normalize to nothing are ignored, and
// with none left the default stands.
func WithEventIDPrefixes(prefixes ...string) CachingStoreOption {
	return func(c *CachingStore) {
		for _, prefix := range prefixes {
			if normalized := normalizeIDPrefix(prefix); normalized != "" {
				c.eventPrefixes = append(c.eventPrefixes, normalized)
			}
		}
	}
}

// WithReconcileGate makes the periodic reconcile loop ask allowed before each
// cycle and skip the cycle when it answers false. The loop keeps running, so
// the cache resumes reconciling as soon as allowed answers true again. A
// caller whose backing store must not be touched for a while (its scope is
// quiescent) uses this to stop the loop's full scans without rebuilding the
// cache. Stats also calls allowed, so it must be safe for concurrent use, must
// not block, and must not call back into the cache.
func WithReconcileGate(allowed func() bool) CachingStoreOption {
	return func(c *CachingStore) {
		c.reconcileGate = allowed
	}
}

// WithStoreWork makes the cache count its own background reads (PrimeActive,
// Prime, and each reconcile cycle, from before it asks its reconcile gate) as
// its owner's store work: begin is called as the read starts and the func it
// returns as the read ends.
func WithStoreWork(begin func() (end func())) CachingStoreOption {
	return func(c *CachingStore) {
		c.storeWork = begin
	}
}

// JoinCachingStoreOptions applies opts, in order, as one option.
func JoinCachingStoreOptions(opts ...CachingStoreOption) CachingStoreOption {
	return func(c *CachingStore) {
		for _, opt := range opts {
			if opt != nil {
				opt(c)
			}
		}
	}
}

// beginStoreWork counts one background read as the owner's store work
// (WithStoreWork) and returns the func that ends it.
func (c *CachingStore) beginStoreWork() func() {
	if c.storeWork == nil {
		return func() {}
	}
	return c.storeWork()
}

// WithClock sets the clock the cache's windows and due times read: the
// recent-local-write and write-verify windows, fence retention, the lazy
// full-Prime retry, the reconcile due time and its problem backoff, and the
// stamps they compare (default time.Now). A simulator whose clock runs faster
// than the wall's passes its own, so a window closes on simulated time. Real
// waits and measurements stay on the real clock: the reconcile loop's
// timers, Prime's retry sleep, the event check deadline
// (WithEventCheckDeadline), and the backing latencies that drive cadence.
// So do readiness's defer_until checks and the UpdatedAt a conditional
// release or transfer patches in, which mirror the backing's own clock. A
// nil now keeps the default.
//
// now can run with c.mu held, from any goroutine, so it must be safe for
// concurrent use, must not block, and must never call back into the cache.
// Stats' timestamps (LastFreshAt, LastReconcileAt, LastProblemAt) follow it
// too, so a reader comparing them with the wall clock, as the API's cache-age
// header does (internal/api/cache_liveness.go), reads a skewed age. No
// production cache injects a clock.
func WithClock(now func() time.Time) CachingStoreOption {
	return func(c *CachingStore) {
		c.now = now
	}
}

// WithLogger sends the cache's log lines (its reconcile heartbeat, cadence
// changes, stagger and problems) to logger instead of the standard logger.
// A nil logger keeps the default. No production cache injects a logger.
func WithLogger(logger *log.Logger) CachingStoreOption {
	return func(c *CachingStore) {
		c.logger = logger
	}
}

// logf writes one log line to the cache's logger (WithLogger), the standard
// logger by default.
func (c *CachingStore) logf(format string, args ...any) {
	if c.logger != nil {
		c.logger.Printf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// NewCachingStoreForTest wraps any Store for testing without production prefix
// validation. It keeps the legacy 3-param onChange (tests do not exercise the
// typed correlation fields); adaptLegacyOnChange bridges it to production form.
func NewCachingStoreForTest(backing Store, onChange func(eventType, beadID string, payload json.RawMessage), opts ...CachingStoreOption) *CachingStore {
	cs := newCachingStore(backing, "", adaptLegacyOnChange(onChange))
	for _, opt := range opts {
		opt(cs)
	}
	return cs
}

// NewCachingStoreForTestWithPrefix wraps any Store for tests that need
// production-style bead ID ownership filtering.
func NewCachingStoreForTestWithPrefix(backing Store, idPrefix string, onChange func(eventType, beadID string, payload json.RawMessage)) *CachingStore {
	return newCachingStore(backing, idPrefix, adaptLegacyOnChange(onChange))
}

// adaptLegacyOnChange bridges the legacy 3-param onChange used by the test
// constructors to the production form, dropping the source and the run/session
// ids the tests do not exercise. Nil-safe.
func adaptLegacyOnChange(fn func(eventType, beadID string, payload json.RawMessage)) func(source ChangeSource, eventType, beadID, runID, sessionID, stepID string, dependsOnStepIDs *[]string, payload json.RawMessage) {
	if fn == nil {
		return nil
	}
	return func(_ ChangeSource, eventType, beadID string, _, _, _ string, _ *[]string, payload json.RawMessage) {
		fn(eventType, beadID, payload)
	}
}

// ReconcileNowForTest runs one re-scan synchronously, as the reconcile loop
// would at its next due tick, and skips it if one is already running. It lets
// a composition test outside this package drive the re-scan without waiting on
// the loop's timers. Test-only.
func (c *CachingStore) ReconcileNowForTest() {
	if c.reconciling.CompareAndSwap(false, true) {
		c.runReconciliation()
		c.reconciling.Store(false)
	}
}

// ReconcileIfDueForTest runs one periodic reconcile-loop step now: the cycle
// runs only if one is due and the reconcile gate (WithReconcileGate) allows it.
func (c *CachingStore) ReconcileIfDueForTest() {
	c.reconcileIfDue(c.clockNow())
}

// SetPrimeRetryDelayForTest overrides the inter-attempt backoff Prime
// uses when the backing store's full scan fails, so tests can exercise
// prime-failure paths without real multi-second sleeps. Test-only.
func (c *CachingStore) SetPrimeRetryDelayForTest(fn func(attempt int) time.Duration) {
	c.primeRetryDelay = fn
}

func newCachingStore(backing Store, idPrefix string, onChange func(source ChangeSource, eventType, beadID, runID, sessionID, stepID string, dependsOnStepIDs *[]string, payload json.RawMessage)) *CachingStore {
	c := &CachingStore{
		backing:             backing,
		idPrefix:            normalizeIDPrefix(idPrefix),
		epoch:               cacheEpochs.Add(1),
		beads:               make(map[string]Bead),
		deps:                make(map[string][]Dep),
		dirty:               make(map[string]struct{}),
		beadSeq:             make(map[string]uint64),
		localBeadAt:         make(map[string]time.Time),
		writeSeq:            make(map[string]uint64),
		writeAt:             make(map[string]time.Time),
		deletedSeq:          make(map[string]uint64),
		retainedAt:          make(map[string]time.Time),
		readyProjectionLost: make(map[string]struct{}),
		problemLog:          make(map[string]cacheProblemLogState),
		onChange:            onChange,
		primeRetryDelay:     defaultCachePrimeRetryDelay,
		stopCh:              make(chan struct{}),
		reconcileKick:       make(chan struct{}, 1),
	}
	c.problemf = func(msg string) {
		c.logf("beads cache: %s", msg)
	}
	return c
}

// clockNow reads the cache's clock (WithClock), the real one by default.
func (c *CachingStore) clockNow() time.Time {
	if c.now == nil {
		return time.Now()
	}
	return c.now()
}

// cachePrimeRetryWindow is how long into a full prime its failed full scan
// may still be retried at once: three attempts that each fail at the read
// budget fit, as they always did, while a scan that ran longer before failing
// is left to the reconciler's backoff (prime).
const cachePrimeRetryWindow = 3 * nativeReadRetryBudget

func defaultCachePrimeRetryDelay(attempt int) time.Duration {
	return time.Duration(attempt*5) * time.Second
}

// IDPrefix returns the bead ID prefix owned by this cache's backing store.
func (c *CachingStore) IDPrefix() string {
	if c == nil {
		return ""
	}
	return c.idPrefix
}

func normalizeIDPrefix(prefix string) string {
	return strings.Trim(strings.ToLower(strings.TrimSpace(prefix)), "-")
}

// OwnsBeadID reports whether id is in a namespace this cache holds rows for:
// the filter ApplyEvent applies to bead events, and RefreshRow to its ids.
func (c *CachingStore) OwnsBeadID(id string) bool {
	return c.ownsBeadID(id)
}

func (c *CachingStore) ownsBeadID(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	if len(c.eventPrefixes) > 0 {
		for _, prefix := range c.eventPrefixes {
			if strings.HasPrefix(id, prefix+"-") {
				return true
			}
		}
		return false
	}
	if c.idPrefix == "" {
		return true
	}
	return strings.HasPrefix(id, c.idPrefix+"-")
}

// WaitForParentProjection forwards the optional parent-projection wait
// capability to the backing store when available.
func (c *CachingStore) WaitForParentProjection(ctx context.Context, id, oldParentID, newParentID string) error {
	waiter, ok := c.backing.(ParentProjectionWaiter)
	if !ok {
		return nil
	}
	return waiter.WaitForParentProjection(ctx, id, oldParentID, newParentID)
}

func (c *CachingStore) noteMutationLocked(ids ...string) uint64 {
	c.advanceObservationLocked()
	c.mutationSeq++
	seq := c.mutationSeq
	for _, id := range ids {
		if id == "" {
			continue
		}
		c.beadSeq[id] = seq
	}
	return seq
}

// advanceObservationLocked invalidates cache observations without changing the
// mutation-sequence fences used by reconciliation. Caller must hold c.mu.
func (c *CachingStore) advanceObservationLocked() {
	if c.observationRevision == ^uint64(0) {
		c.observationRevision = 1
		return
	}
	c.observationRevision++
}

func (c *CachingStore) noteLocalMutationLocked(ids ...string) uint64 {
	seq := c.noteMutationLocked(ids...)
	now := c.clockNow()
	for _, id := range ids {
		if id == "" {
			continue
		}
		c.localBeadAt[id] = now
		c.writeSeq[id] = seq
		c.writeAt[id] = now
	}
	return seq
}

// writeFencedLocked reports whether an install whose start was captured at
// startSeq must be refused because the row may no longer be the newest local
// state: a local write or deletion newer than startSeq touched id, or a full
// Prime replace since startSeq dropped the fences that would say so. It does
// not look at beadSeq, so a write's own echo event never trips it. Caller must
// hold c.mu.
func (c *CachingStore) writeFencedLocked(id string, startSeq uint64) bool {
	return startSeq < c.fenceFloor || c.writeSeq[id] > startSeq || c.deletedSeq[id] > startSeq
}

// racedWriteLocked is the install gate for a local write that captured
// startSeq before its backing write. When writeFencedLocked refuses the
// install, it stamps the write, marks id dirty so no clean census covers the
// write before a backing read settles the row, drops the ready verdicts of
// id's dependents (the write may have changed id's status), and reports true.
// The caller must then install nothing for id, but still notify: skipping the
// event would lose it for good. Its echo, like any event merged onto a cached
// row, leaves the mark in place: merging an event is not a backing read.
// A tombstoned id gets no dirty mark; the tombstone already keeps readers off
// it. Otherwise it changes nothing. Caller must hold c.mu in write mode.
func (c *CachingStore) racedWriteLocked(id string, startSeq uint64) bool {
	if !c.writeFencedLocked(id, startSeq) {
		return false
	}
	c.noteLocalMutationLocked(id)
	if _, deleted := c.deletedSeq[id]; !deleted {
		c.markDirtyLocked(id)
	}
	c.clearDependentReadyProjectionsLocked(id)
	return true
}

// racedWritesLocked applies racedWriteLocked to each of a multi-row write's
// ids and returns the ones whose install it refused. Caller must hold c.mu in
// write mode.
func (c *CachingStore) racedWritesLocked(ids []string, startSeq uint64) map[string]struct{} {
	var raced map[string]struct{}
	for _, id := range ids {
		if id == "" || !c.racedWriteLocked(id, startSeq) {
			continue
		}
		if raced == nil {
			raced = make(map[string]struct{})
		}
		raced[id] = struct{}{}
	}
	return raced
}

// recentWriteVerifyWindow is how long a local write makes a conflicting
// dependency-only update or bead.created verify against the backing even
// after the row's beadSeq fence cleared; a field-changing bead.updated always
// verifies (mc-03lk4). It
// matches the contract's cache_lag_bound default (60s): an event older than
// that is past the lag the watermark consumer tolerates anyway, and the leg
// resync (C5.15) repairs it.
const recentWriteVerifyWindow = 60 * time.Second

// recentWriteLocked reports whether id carries a local write stamped within
// recentWriteVerifyWindow of now. Caller must hold c.mu.
func (c *CachingStore) recentWriteLocked(id string, now time.Time) bool {
	at, ok := c.writeAt[id]
	return ok && now.Sub(at) <= recentWriteVerifyWindow
}

// absorbDepsMode selects how absorbFreshLocked sources the deps row for a bead.
type absorbDepsMode int

const (
	// depsExplicit installs the caller-supplied opts.deps (cloned).
	depsExplicit absorbDepsMode = iota
	// depsFromFields recomputes deps from the bead's own fields, unconditionally
	// (setting a nil entry when the bead carries no dependency fields).
	depsFromFields
	// depsFromFieldsIfCarried recomputes deps from the bead's fields only when
	// the bead carries dependency fields, or when the backing declares its rows
	// complete (then no fields means no edges); otherwise the cached deps row is
	// left untouched. Use it only for rows read from the backing.
	depsFromFieldsIfCarried
	// depsKeepCached leaves the cached deps row untouched.
	depsKeepCached
	// depsDrop removes the deps row.
	depsDrop
)

// absorbSeqMode selects how absorbFreshLocked treats the beadSeq/localBeadAt
// staleness fences for a bead.
type absorbSeqMode int

const (
	// seqKeep touches neither fence. Used by write/event paths that ran
	// noteMutationLocked/noteLocalMutationLocked immediately before the absorb
	// and MUST preserve the fence they just set (the #2210 staleness defense).
	seqKeep absorbSeqMode = iota
	// seqClearGuarded clears both fences unless a recent local write-through is
	// still inside the recency window.
	seqClearGuarded
	// seqClearBeadSeqOnly clears the beadSeq fence unconditionally and leaves
	// localBeadAt untouched.
	seqClearBeadSeqOnly
)

// absorbReadyMode selects how absorbFreshLocked treats a fresh row that carries
// no is_blocked verdict over a cached row that has one.
type absorbReadyMode int

const (
	// readyPreserveWhenDepsUnchanged is the default because it matches every
	// absorb site that installs a row from a beadslib-sourced payload — a
	// backing.Get refresh, an event patch, a locally applied write. None of
	// those payloads can carry is_blocked: the column has no JSON tag anywhere
	// in beads, and beadFromNativeIssue cannot set it either. Installing them
	// verbatim silently reverted the row to the weaker dependency-derived
	// predicate (ga-cfhgr). The verdict is kept only when the row's dependency
	// set is unchanged, which is the same evidence
	// preserveCachedReadyProjectionLocked requires; otherwise the row is marked
	// unanswerable and readiness declines to the live backing.
	readyPreserveWhenDepsUnchanged absorbReadyMode = iota
	// readyFromFresh takes the fresh row's verdict as authoritative, including
	// its absence. Reconciliation uses it: it has already decided, per row and
	// on richer evidence than the deps set alone, which cached verdicts survive
	// the cycle (preserveCachedReadyProjectionLocked), so re-deciding here would
	// override a considered refusal.
	readyFromFresh
)

// absorbOpts describes the three axes of variation observed across the cache's
// absorb sites: how the deps row is sourced, how the staleness fences are
// treated, and whether a fresh row without a ready projection may keep the
// cached one. clearDirty is separate because a small number of sites (prime's
// slow path, PrimeActive) deliberately leave a dirty mark in place across an
// absorb.
type absorbOpts struct {
	depsMode   absorbDepsMode
	deps       []Dep // consulted only for depsExplicit
	seqMode    absorbSeqMode
	readyMode  absorbReadyMode
	clearDirty bool
	// closeAnnounced says the caller owns the bead.closed announcement for a
	// closed row it installs: it emits bead.closed itself, or the row came from
	// an event already on the bus. Every other absorb that closes a cached row
	// queues the close for the next notification (see unannouncedCloses).
	closeAnnounced bool
	// announceRead marks an install by a read that refetched the row from the
	// backing (a live list, a dirty-row Get, the dirty overlay): a change it
	// installs over a held open row is queued for a bead.updated announcement
	// (see unannouncedUpdates), and an install that changed what a consumer
	// reads is stamped so no read begun before it installs an older row over
	// it (fenceReadInstallLocked). Writes, reconcile diffs and applied events
	// announce for themselves or came from the bus, and leave it false.
	announceRead bool
	// closeClaimed says the caller is a closing write of this cache that
	// claimed, or declined because it was announced elsewhere, the
	// bead.closed of the row it installs (claimCloseLocked): unlike
	// closeAnnounced it leaves a close a read queued since in the queue, and
	// it does not mark the row silently installed (silentCloses).
	closeClaimed bool
	// evicted is the row a write evicted just before this install, which
	// stands in for the cached row when none is held: the close tracking
	// compares the installed row with it (trackCloseTransitionLocked).
	evicted *Bead
}

// absorbFreshLocked installs a fresh row for id per opts. It is the only code
// that installs a cached row alongside clearing the row's tombstone/staleness
// state. now is the caller's clock read for the whole pass; it is consulted
// only by seqClearGuarded. Caller must hold c.mu in write mode.
func (c *CachingStore) absorbFreshLocked(id string, bead Bead, now time.Time, opts absorbOpts) {
	// A backing that declares complete rows makes a row without dependency
	// fields a row without edges: its absence is an answer, not a gap.
	if opts.depsMode == depsFromFieldsIfCarried && c.backingRowsCarryDependencies() {
		opts.depsMode = depsFromFields
	}
	c.advanceObservationLocked()
	previous, hadPrevious := c.beads[id]
	if !hadPrevious && opts.evicted != nil {
		previous, hadPrevious = *opts.evicted, true
	}
	// Close tracking only: with no row held and no evicted row supplied, the
	// eviction baseline a rejected conditional write left behind still stands
	// where this install lands, and a close installed over it is the close of
	// a row the cache held open (gastownhall/gascity#5370). The baseline feeds
	// nothing else — it is not a served row, so the read-update tracker and
	// the read-install fence keep the unheld verdict.
	closePrevious, closeHadPrevious := previous, hadPrevious
	if !closeHadPrevious && opts.evicted == nil && !opts.closeAnnounced && !opts.closeClaimed {
		if baseline, ok := c.closeBaselineLocked(id); ok {
			closePrevious, closeHadPrevious = baseline, true
		}
	}
	bead = c.absorbReadyProjectionLocked(id, bead, opts)
	// The copy does not vouch for its edges (cloneBead): the cache's own copy
	// of them is c.deps[id], which writes, events and scans move without
	// touching the row.
	c.beads[id] = cloneBead(bead)
	// From here the held row is the id's close baseline: every install drops
	// the eviction baseline a conditional write left behind.
	delete(c.evictedOpen, id)
	c.trackCloseTransitionLocked(id, closePrevious, closeHadPrevious, bead, opts.closeAnnounced, opts.closeClaimed)
	c.trackReadUpdateLocked(id, previous, hadPrevious, bead, opts.announceRead)
	switch opts.depsMode {
	case depsExplicit:
		c.deps[id] = cloneDeps(opts.deps)
	case depsFromFields:
		c.deps[id] = depsFromBeadFields(bead)
	case depsFromFieldsIfCarried:
		if beadCarriesDependencyFields(bead) {
			c.deps[id] = depsFromBeadFields(bead)
		}
	case depsKeepCached:
		// leave c.deps[id] untouched
	case depsDrop:
		delete(c.deps, id)
	}
	if opts.clearDirty {
		delete(c.dirty, id)
	}
	delete(c.deletedSeq, id)
	delete(c.retainedAt, id)
	switch opts.seqMode {
	case seqClearGuarded:
		if !recentLocalMutation(c.localBeadAt[id], now) {
			delete(c.beadSeq, id)
			delete(c.localBeadAt, id)
		}
	case seqClearBeadSeqOnly:
		delete(c.beadSeq, id)
	}
	c.fenceReadInstallLocked(id, previous, hadPrevious, bead, opts.announceRead)
}

// absorbReadyProjectionLocked decides what happens to a row's is_blocked
// verdict when a fresh payload replaces the cached row, and is the single choke
// point for that decision — every absorb site in the package goes through
// absorbFreshLocked, so there is no site to miss.
//
// A fresh row that CARRIES a verdict is authoritative: it answers the row and
// clears any outstanding unknown mark. A fresh row that carries none is the
// interesting case, because that is what `bd show --json` and every
// beadslib-sourced payload look like — beads has no `is_blocked` JSON tag at
// all. Installing such a row over a projected one is what silently reverted
// readiness to the weaker direct-dependency predicate.
//
// The verdict is kept when the row's dependency set is unchanged. That is
// sound because is_blocked can only change through the row's own edges or
// through a blocking target's status, and a target status change already
// invalidates its dependents (clearDependentReadyProjectionsLocked). When the
// deps DID change the cache cannot prove anything about the old verdict, so the
// row becomes unanswerable and readiness declines to the live backing rather
// than guessing.
//
// Caller must hold c.mu in write mode.
func (c *CachingStore) absorbReadyProjectionLocked(id string, bead Bead, opts absorbOpts) Bead {
	if bead.IsBlocked != nil {
		delete(c.readyProjectionLost, id)
		return bead
	}
	cached, ok := c.beads[id]
	if !ok || cached.IsBlocked == nil {
		// Nothing was lost: a row that never carried a verdict keeps answering
		// from the dependency-derived predicate, which is all the cache ever
		// had for it. Marking these would decline readiness for every store
		// with no projection at all (DoltLite) and for the rows the
		// projection skips by design (message and gc:nudge rows).
		return bead
	}
	freshDeps := effectiveAbsorbDeps(c.deps[id], bead, opts)
	if opts.readyMode == readyPreserveWhenDepsUnchanged && !depsChanged(c.deps[id], freshDeps) {
		bead.IsBlocked = cloneBoolPtr(cached.IsBlocked)
		delete(c.readyProjectionLost, id)
		return bead
	}
	c.markReadyProjectionLostLocked(id)
	return bead
}

// readyPredicateCanAnswerLocked reports whether cachedBeadReady's
// dependency-derived fallback can reproduce the backing's is_blocked for a row
// with these edges, using only what this cache holds.
//
// It can, exactly, when every edge is a ready-blocking type whose target is
// resident. Those are the edges the predicate models: it walks the row's own
// blocks/waits-for/conditional-blocks deps and calls one blocking when the
// target's cached status is not closed. Both of the predicate's documented gaps
// are the negation of that test:
//
//   - a parent-child edge is a channel bd's column propagates blocked-ness down
//     (issueops.markBlockedTemplateForIssues joins `d.type = 'parent-child' AND
//     p.is_blocked = 1`) and the predicate does not walk at all;
//   - an edge onto a row this scope's cache does not hold — a relocated `gcg-`
//     graph bead — is invisible to the predicate, which treats a missing target
//     as closed.
//
// An ordinary close does not cost a row its exactness: the close paths absorb
// the target with status closed rather than evicting it, so it stays resident
// and the predicate can still see that it is no longer blocking. (Reconciliation
// does drop closed rows, but it refills the column in the same pass, so a row
// that reaches this test no longer depends on them.) Caller must hold c.mu.
func (c *CachingStore) readyPredicateCanAnswerLocked(deps []Dep) bool {
	for _, dep := range deps {
		if !isReadyBlockingDependencyType(dep.Type) {
			return false
		}
		if _, resident := c.beads[dep.DependsOnID]; !resident {
			return false
		}
	}
	return true
}

// readyEdgesJudgeableLocked is readyPredicateCanAnswerLocked for a reader
// that trusts the cache row by row (ReadyJudgmentContext). The
// dependency-derived predicate reads a row's direct ready-blocking edges, as
// the Ready of a store that strands absent targets does (SQLite, the
// in-memory stores), so for such a store it reproduces a lost verdict exactly
// when every ready-blocking edge lands on a resident row: a non-blocking edge
// (tracks, relates-to, parent-child) is read by none of them, and the
// controller judges rows this way only on such a store's cache. bd's verdict
// reads more than the predicate models: it propagates blocked-ness down
// parent-child edges, judges a waits-for edge by the target's children rather
// than the target, and counts a pinned target as satisfied. A parent-child
// edge keeps the row unjudged; over a bd backing the rest is the same
// approximation readyPredicateCanAnswerLocked makes. Caller must hold c.mu.
func (c *CachingStore) readyEdgesJudgeableLocked(deps []Dep) bool {
	for _, dep := range deps {
		if dep.Type == "parent-child" {
			return false
		}
		if !isReadyBlockingDependencyType(dep.Type) {
			continue
		}
		if _, resident := c.beads[dep.DependsOnID]; !resident {
			return false
		}
	}
	return true
}

// markReadyProjectionLostLocked records that this row's projected verdict is
// gone. Whether that costs the row its readiness answer is decided at read time
// by readyProjectionUnknownLocked, so the mark itself stays a pure function of
// the write that dropped the column — never of the order rows were absorbed in.
// Caller must hold c.mu in write mode.
func (c *CachingStore) markReadyProjectionLostLocked(id string) {
	if c.readyProjectionLost == nil {
		c.readyProjectionLost = make(map[string]struct{})
	}
	c.readyProjectionLost[id] = struct{}{}
}

// effectiveAbsorbDeps returns the dependency set the absorb is about to
// install, so the preservation check compares against what the cache will
// actually hold rather than against the bead's fields alone.
func effectiveAbsorbDeps(cached []Dep, bead Bead, opts absorbOpts) []Dep {
	switch opts.depsMode {
	case depsExplicit:
		return opts.deps
	case depsFromFields:
		return depsFromBeadFields(bead)
	case depsFromFieldsIfCarried:
		if beadCarriesDependencyFields(bead) {
			return depsFromBeadFields(bead)
		}
		return cached
	case depsDrop:
		return nil
	default: // depsKeepCached
		return cached
	}
}

// readyProjectionUnknownLocked reports whether readiness reads must decline
// this row rather than answer it.
//
// Two conditions, and both are needed. The row must have LOST a verdict this
// cache held — deliberately narrower than "IsBlocked == nil", which is the
// NORMAL state for a backing with no projection at all (DoltLite) and
// for the rows every projection skips (closed, message, gc:nudge); declining
// those would send every readiness read to a live backing scan, the
// multi-second stall the projection exists to remove. And the row's own edges
// must be unable to reproduce the verdict, which is the ordinary case's escape
// hatch: a bead blocked only by resident blocks edges is answered exactly by
// the dependency-derived predicate, so a close that unblocks it keeps serving
// from cache with no live read at all.
//
// Caller must hold c.mu.
func (c *CachingStore) readyProjectionUnknownLocked(id string) bool {
	if _, lost := c.readyProjectionLost[id]; !lost {
		return false
	}
	return !c.readyPredicateCanAnswerLocked(c.deps[id])
}

// evictLocked removes id's row and its per-row state from the cache, but not
// its write fences (writeSeq, writeAt, deletedSeq): the next reconcile retains
// them, so a write still in flight whose refresh read predates a newer write
// or deletion of the row cannot install it unfenced. It does not touch
// mutationSeq, depsComplete, state, or stats. Caller must hold c.mu in write
// mode.
func (c *CachingStore) evictLocked(id string) {
	c.advanceObservationLocked()
	c.dropQueuedUpdateLocked(id)
	delete(c.beads, id)
	delete(c.silentCloses, id)
	delete(c.deps, id)
	delete(c.dirty, id)
	delete(c.beadSeq, id)
	delete(c.localBeadAt, id)
	delete(c.readyProjectionLost, id)
}

// tombstoneLocked evicts id and installs a deletion fence at seq. seq must be a
// mutationSeq value obtained under the same lock hold so the fence exceeds any
// startSeq captured before this section. The id's eviction baseline goes with
// the row: the deletion this fence records is already announced (bead.deleted),
// so no later pass may announce a close from it. Caller must hold c.mu in write
// mode.
func (c *CachingStore) tombstoneLocked(id string, seq uint64) {
	c.evictLocked(id)
	c.deletedSeq[id] = seq
	delete(c.evictedOpen, id)
	// A new fence restarts retention, so a prune cannot raise the floor over
	// it before the window has passed.
	delete(c.retainedAt, id)
}

// retainFencesLocked starts retaining the write fences of id, whose row the
// cache does not hold, at now: the reconcile's orphan sweep calls it for every
// row that left the cache since, however it left. A retention already running
// keeps its start. Caller must hold c.mu in write mode.
func (c *CachingStore) retainFencesLocked(id string, now time.Time) {
	if _, retained := c.retainedAt[id]; retained {
		return
	}
	_, wrote := c.writeSeq[id]
	_, deleted := c.deletedSeq[id]
	if !wrote && !deleted {
		return
	}
	if c.retainedAt == nil {
		c.retainedAt = make(map[string]time.Time)
	}
	c.retainedAt[id] = now
}

// pruneRetainedFencesLocked drops the write fences of rows the cache has not
// held for more than recentWriteVerifyWindow and that no local write stamped
// within it, so retained fences stay bounded by the rows that left the cache
// in the last window. A dropped fence can no longer refuse an install, so the
// fence floor rises over it: an install whose start predates a pruned fence
// spans more than the window and is refused as raced (writeFencedLocked).
// Caller must hold c.mu in write mode.
func (c *CachingStore) pruneRetainedFencesLocked(now time.Time) {
	for id, at := range c.retainedAt {
		if now.Sub(at) <= recentWriteVerifyWindow || c.recentWriteLocked(id, now) {
			continue
		}
		delete(c.retainedAt, id)
		if _, held := c.beads[id]; held {
			continue
		}
		c.fenceFloor = max(c.fenceFloor, c.writeSeq[id], c.deletedSeq[id])
		delete(c.writeSeq, id)
		delete(c.writeAt, id)
		delete(c.deletedSeq, id)
	}
}

// markDirtyLocked flags id as known-stale so reads bypass the cache until a
// refresh clears the mark. Caller must hold c.mu in write mode.
func (c *CachingStore) markDirtyLocked(id string) {
	c.advanceObservationLocked()
	c.dirty[id] = struct{}{}
}

// dirtyOverlayMaxGets bounds the inline per-ID refresh a cached read will do
// before it declines the overlay and falls back to today's full backing scan.
// Above the cap the read degrades to prior behavior — never worse.
const dirtyOverlayMaxGets = 8

// errDirtyOverlayFallback signals that a cached read must take its existing
// fallback path (backing.List / backing.Ready / ErrCacheUnavailable / ok=false,
// each unchanged per site). It never escapes the read site.
var errDirtyOverlayFallback = errors.New("beads cache: dirty overlay fallback")

// cacheServableLocked reports whether the active read model can answer from
// cache: the cache is live or partial and the prime was not a partial error.
// Dirty is no longer a serve-blocker — it is handled by readCacheWithOverlay.
// Caller must hold c.mu (read or write).
func (c *CachingStore) cacheServableLocked() bool {
	return (c.state == cacheLive || c.state == cachePartial) && c.primePartialErr == nil
}

// readCacheWithOverlay serves a cached read after refreshing only the dirty
// rows, replacing the old "one dirty bead declines the whole cache" tripwire.
//
// gate reports, under the lock, whether the cache is servable for this read
// shape (cacheServableLocked for most sites; Ready adds depsComplete). collect
// materializes the read from the cache and is invoked exactly once, while the
// lock is held, only after every dirty row has been refreshed or confirmed
// absent — so no dirty row is ever served (I1) and no new mark can slip between
// the servability re-check and the serve (I7). suppressed holds IDs that
// backing.Get reported ErrNotFound this pass; collect must omit them, matching
// what the old full backing.List would have returned for deleted rows (I6). A
// suppressed id that a concurrent apply resurrects between fetch and re-lock is
// caught by retrySuppressedChurnLocked and re-fetched, the symmetric fence to
// the fetched-row deletedSeq/beadSeq check, so the serve never omits a now-live
// row (I6).
//
// A non-nil error means the caller must take its existing fallback path (I5):
// the dirty set exceeds dirtyOverlayMaxGets, a backing.Get failed with a
// non-NotFound error, the cache is not servable, or residual dirty churn
// survived the bounded retry. No backing I/O happens under c.mu (I7).
func (c *CachingStore) readCacheWithOverlay(gate func() bool, collect func(suppressed map[string]struct{})) error {
	// Deferred so it runs after every unlock below: a dirty-row refresh can be
	// the first reader to see a close or a claim made by another process.
	defer c.announceReadInstalls()
	suppressed := make(map[string]struct{})
	for pass := 0; pass < 2; pass++ {
		c.mu.RLock()
		if !gate() {
			c.mu.RUnlock()
			return errDirtyOverlayFallback
		}
		startSeq, startScan := c.mutationSeq, c.scanGen
		todo := c.dirtyToRefreshLocked(suppressed)
		if len(todo) == 0 {
			// Cache is clean, or every remaining dirty row is a confirmed
			// absence: serve from cache under this same lock hold — but only
			// after re-verifying no suppressed row was resurrected (see below).
			if c.retrySuppressedChurnLocked(suppressed, startSeq) {
				c.mu.RUnlock()
				continue
			}
			collect(suppressed)
			c.mu.RUnlock()
			return nil
		}
		if len(c.dirty) > dirtyOverlayMaxGets {
			c.mu.RUnlock()
			return errDirtyOverlayFallback
		}
		c.mu.RUnlock()

		fetched, err := c.fetchDirtyOverlay(todo, suppressed)
		if err != nil {
			return errDirtyOverlayFallback
		}

		c.mu.Lock()
		if !gate() {
			c.mu.Unlock()
			return errDirtyOverlayFallback
		}
		now := c.clockNow()
		absorbed := 0
		for _, f := range fetched {
			// Fence discipline (I3): never overwrite a mutation that landed
			// after the snapshot. A skipped-but-still-dirty row is caught by
			// the re-check below and handled by the retry-or-fallback, as is
			// one a scan merge left disagreeing with the fetch.
			if c.refetchFencedLocked(f.id, startSeq) || c.scanRacedLocked(f.id, startScan, f.bead, true) {
				continue
			}
			opts := absorbOpts{
				depsMode:     depsFromFields,
				seqMode:      seqClearBeadSeqOnly,
				clearDirty:   true,
				announceRead: true,
			}
			// R1: rows whose backing.Get carried no dependency fields had their
			// authoritative deps fetched separately; install them verbatim so the
			// overlay never clobbers a blocked bead's deps to nil.
			if f.depsFromBacking {
				opts.depsMode = depsExplicit
				opts.deps = f.deps
			}
			c.absorbFreshLocked(f.id, f.bead, now, opts)
			absorbed++
		}
		if absorbed > 0 {
			c.markFreshLocked(now)
			c.updateStatsLocked()
		}
		if len(c.dirtyToRefreshLocked(suppressed)) == 0 {
			if c.retrySuppressedChurnLocked(suppressed, startSeq) {
				c.mu.Unlock()
				continue
			}
			collect(suppressed)
			c.mu.Unlock()
			return nil
		}
		c.mu.Unlock()
	}
	return errDirtyOverlayFallback
}

// retrySuppressedChurnLocked guards the serve against a torn read caused by an
// ErrNotFound-suppressed row being re-installed by a concurrent event-apply
// between its fetch and this final lock hold (the symmetric fence to the
// fetched-row deletedSeq/beadSeq check). A suppressed id is churn if its fence
// advanced past the snapshot, or a resident non-dirty row is now present — in
// either case omitting it from collect would serve the cache MINUS a now-live
// row. Any such id is dropped from suppressed so the next pass re-fetches it,
// and the function reports true to signal the caller must retry (or, on the
// final pass, fall back). Caller must hold c.mu. Returns false when the serve
// may proceed.
func (c *CachingStore) retrySuppressedChurnLocked(suppressed map[string]struct{}, startSeq uint64) bool {
	if len(suppressed) == 0 {
		return false
	}
	var churned []string
	for id := range suppressed {
		if c.refetchFencedLocked(id, startSeq) {
			churned = append(churned, id)
			continue
		}
		if _, resident := c.beads[id]; resident {
			if _, dirty := c.dirty[id]; !dirty {
				churned = append(churned, id)
			}
		}
	}
	for _, id := range churned {
		delete(suppressed, id)
	}
	return len(churned) > 0
}

// dirtyToRefreshLocked returns the dirty IDs still needing a backing refresh:
// every dirty mark not already confirmed absent this pass. Caller must hold
// c.mu (read or write).
func (c *CachingStore) dirtyToRefreshLocked(suppressed map[string]struct{}) []string {
	if len(c.dirty) == 0 {
		return nil
	}
	var todo []string
	for id := range c.dirty {
		if _, ok := suppressed[id]; ok {
			continue
		}
		todo = append(todo, id)
	}
	return todo
}

type overlayFetched struct {
	id   string
	bead Bead
	// deps holds the authoritative dependency row pulled from backing.DepList,
	// set only when depsFromBacking is true.
	deps []Dep
	// depsFromBacking is true when the fetched bead carried no dependency fields
	// and deps was sourced from an explicit backing.DepList instead. The absorb
	// then installs deps verbatim (depsExplicit) rather than recomputing from the
	// bead's — absent — fields.
	depsFromBacking bool
}

// fetchDirtyOverlay fetches each dirty ID via backing.Get with no lock held
// (I7). Successful Gets are queued for absorb; ErrNotFound IDs are added to
// suppressed (their dirty mark is deliberately left set, mirroring Get's dirty
// path — convergence stays with the reconciler). Any other error returns
// non-nil so the caller falls back.
//
// R1 (gastownhall/gascity#2987 class): a backing whose Get carries no dependency
// fields — the fork's flagship native DoltLite read store — would, if absorbed
// with depsFromFields, have its cached deps clobbered to nil. For such rows the
// authoritative deps are pulled here via backing.DepList (still lock-free) so the
// absorb can install them explicitly and a blocked bead is never served as ready.
func (c *CachingStore) fetchDirtyOverlay(todo []string, suppressed map[string]struct{}) ([]overlayFetched, error) {
	fetched := make([]overlayFetched, 0, len(todo))
	for _, id := range todo {
		fresh, err := c.backing.Get(id)
		switch {
		case err == nil:
			row := overlayFetched{id: id, bead: fresh}
			if !beadCarriesDependencyFields(fresh) {
				deps, depErr := c.backing.DepList(id, "down")
				if depErr != nil {
					return nil, depErr
				}
				row.deps = deps
				row.depsFromBacking = true
			}
			fetched = append(fetched, row)
		case errors.Is(err, ErrNotFound):
			suppressed[id] = struct{}{}
		default:
			return nil, err
		}
	}
	return fetched, nil
}

// PrimeActive loads the common active bead statuses (open + in_progress) across
// both persistent issues and ephemeral wisps into the cache. These are fast indexed
// queries that populate enough data for
// startup paths without waiting for a full scan. The cache enters
// cachePartial state: filtered active queries and Get hit cache for primed
// beads, while closed-bead queries still delegate to the backing store.
func (c *CachingStore) PrimeActive() error {
	defer c.beginStoreWork()()
	c.mu.RLock()
	startSeq, startScan := c.mutationSeq, c.scanGen
	c.mu.RUnlock()

	var all []Bead
	var partialErr error
	for _, status := range partialPrimeStatuses {
		beads, err := c.backing.List(ListQuery{Status: status, TierMode: TierBoth})
		if err != nil {
			if !IsPartialResult(err) {
				return fmt.Errorf("prime active (%s): %w", status, err)
			}
			partialErr = errors.Join(partialErr, err)
			c.recordProblem(fmt.Sprintf("prime active (%s)", status), err)
		}
		all = append(all, beads...)
	}
	beadMap := make(map[string]Bead, len(all))
	for _, b := range all {
		beadMap[b.ID] = cloneBead(b)
	}
	depMap, depsComplete, depErr := c.fetchDepsForBeads(beadMap)
	if depErr != nil {
		partialErr = errors.Join(partialErr, depErr)
		c.recordProblem("prime active dep cache", depErr)
	}
	// Project after the deps read (see applyReadyProjection).
	enriched, enrichErr := c.applyReadyProjection("prime active ready projection", all)
	all = enriched
	if enrichErr != nil {
		partialErr = errors.Join(partialErr, enrichErr)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fullScanGen > startScan {
		// A reconcile or full Prime merged after this listing started. Its
		// scan covers these statuses, and may be newer, so this merges
		// nothing, as prime() skips after a newer reconcile.
		return nil
	}
	// Every row is installed only when no mutation or merge followed the
	// listing. Otherwise a row the cache holds, or one a refetch fence
	// (writes, deletions, events, RefreshRow and list evictions) claims, is
	// newer than the listing and kept.
	guarded := c.mutationSeq != startSeq || c.scanGen != startScan
	c.scanGen++
	now := c.clockNow()
	for _, b := range all {
		if guarded {
			if c.refetchFencedLocked(b.ID, startSeq) {
				continue
			}
			if _, exists := c.beads[b.ID]; exists {
				continue
			}
		}
		if _, keep := c.recentLocalBeadConflictLocked(b.ID, b, now, false); keep {
			continue
		}
		opts := absorbOpts{seqMode: seqClearGuarded, clearDirty: false}
		if depsComplete && depErr == nil {
			opts.depsMode = depsExplicit
			opts.deps = depMap[b.ID]
		} else {
			opts.depsMode = depsFromFields
		}
		c.absorbFreshLocked(b.ID, b, now, opts)
	}
	if c.state == cacheUninitialized {
		c.state = cachePartial
	}
	c.primePartialErr = partialErr
	c.advanceObservationLocked()
	c.markFreshLocked(now)
	c.lastScanAt = now
	c.updateStatsLocked()
	return nil
}

// Prime loads all active beads and deps from the backing store into memory.
// Retries up to 3 times on failure since bd list can time out under
// concurrent dolt load.
func (c *CachingStore) Prime(ctx context.Context) error {
	defer c.beginStoreWork()()
	if ctx == nil {
		ctx = context.Background()
	}
	if err := c.beginCacheWorker(); err != nil {
		return err
	}
	defer c.endCacheWorker()
	if err := c.cacheContextErr(ctx); err != nil {
		return err
	}

	done, owner := c.beginFullPrime()
	if !owner {
		return c.waitForFullPrimeDone(ctx, done)
	}
	err := c.prime(ctx)
	c.finishFullPrime(done, err)
	return err
}

func (c *CachingStore) prime(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := c.cacheContextErr(ctx); err != nil {
		return err
	}

	c.mu.RLock()
	startSeq, startScan := c.mutationSeq, c.scanGen
	c.mu.RUnlock()

	var all []Bead
	var err error
	var partialErr error
	primeStart := c.clockNow()
	for attempt := 1; attempt <= 3; attempt++ {
		all, err = ListFullScan(c.backing, cacheFullScanQuery()) // active beads only; see cacheFullScanQuery
		if err == nil {
			break
		}
		if IsPartialResult(err) {
			c.recordProblem("prime cache: partial list", err)
			partialErr = err
			err = nil
			break
		}
		c.recordProblem(fmt.Sprintf("prime cache attempt %d/3", attempt), err)
		if attempt < 3 && c.clockNow().Sub(primeStart) >= cachePrimeRetryWindow {
			// A full scan that ran this long before failing — a remote store's
			// may run to RemoteLedgerScanDeadline — is not read again at once:
			// the reconciler, started once this returns, retries it on its own
			// failure backoff. That bounds a failing prime to about one long
			// attempt instead of three.
			break
		}
		if attempt < 3 {
			delay := defaultCachePrimeRetryDelay(attempt)
			if c.primeRetryDelay != nil {
				delay = c.primeRetryDelay(attempt)
			}
			if delay > 0 {
				if err := c.cacheSleep(ctx, delay); err != nil {
					return err
				}
			}
		}
	}
	if err != nil {
		return fmt.Errorf("prime list: %w", err)
	}
	beadMap := make(map[string]Bead, len(all))
	for _, b := range all {
		beadMap[b.ID] = cloneBead(b)
	}

	depMap, depsComplete, depErr := c.fetchDepsForBeads(beadMap)
	if depErr != nil {
		c.recordProblem("prime dep cache", depErr)
	}
	if err := c.cacheContextErr(ctx); err != nil {
		return err
	}
	// Project after the deps read (see applyReadyProjection).
	enriched, enrichErr := c.applyReadyProjection("prime ready projection", all)
	if enrichErr != nil {
		partialErr = errors.Join(partialErr, enrichErr)
	}
	for _, b := range enriched {
		beadMap[b.ID] = cloneBead(b)
	}
	if err := c.cacheContextErr(ctx); err != nil {
		return err
	}

	now := c.clockNow()
	c.mu.Lock()
	if c.fullScanGen > startScan {
		// A reconcile merged after this listing started (full Primes do not
		// overlap). It is as complete and may be newer, and it promoted the
		// cache live, so this merges nothing, including the store-wide flags,
		// as a reconcile skips after a newer full Prime.
		c.mu.Unlock()
		return nil
	}
	// The replace runs only when no mutation or merge followed the listing:
	// a PrimeActive's rows, like a write's, may be newer than it.
	replace := c.mutationSeq == startSeq && c.scanGen == startScan
	c.scanGen++
	c.fullScanGen = c.scanGen
	reverify := false
	if replace {
		nextBeads := beadMap
		nextDeps := depsFromBeads(beadMap, depMap, depsComplete && depErr == nil)
		nextDirty := make(map[string]struct{})
		nextBeadSeq := make(map[string]uint64)
		nextLocalBeadAt := make(map[string]time.Time)
		// The projection ran over the whole snapshot, so every row the prime
		// replaces gets a fresh verdict and its unknown mark drops. Only rows
		// carried over from the old cache keep theirs.
		nextReadyLost := make(map[string]struct{})
		for id, current := range c.beads {
			carry, unverified := c.primeCarriesLocked(id, current, beadMap, now)
			if !carry {
				continue
			}
			nextBeads[id] = cloneBead(current)
			if deps, ok := c.deps[id]; ok {
				nextDeps[id] = cloneDeps(deps)
			}
			if _, lost := c.readyProjectionLost[id]; lost {
				nextReadyLost[id] = struct{}{}
			}
			c.carryRecentLocalMutationLocked(id, nextDirty, nextBeadSeq, nextLocalBeadAt)
			if unverified {
				// Dirty, so reads take the backing for the row until a
				// refresh or the re-verify settles it.
				nextDirty[id] = struct{}{}
				reverify = true
			}
		}
		if depErr != nil {
			// With the deps read failed, a row that omits its edges installs
			// field-derived ones, which may predate a raced dependency write,
			// so its mark stays.
			for id := range c.dirty {
				if fresh, ok := nextBeads[id]; ok && !c.rowAnswersEdges(fresh) {
					nextDirty[id] = struct{}{}
				}
			}
		}
		c.beads = nextBeads
		c.deps = nextDeps
		c.setDepsCompleteLocked(depsComplete && depErr == nil, "prime: dependency read incomplete")
		c.dirty = nextDirty
		c.beadSeq = nextBeadSeq
		c.localBeadAt = nextLocalBeadAt
		c.readyProjectionLost = nextReadyLost
		c.deletedSeq = make(map[string]uint64)
		// The replace dropped the beadSeq fences of the rows it replaced or
		// dropped, and the deletion fences; like an eviction, it keeps the
		// write fences of the rows it drops (the ones it holds closed) for
		// the next reconcile to retain. It runs only when no mutation
		// followed startSeq, so every start below the current seq saw one and
		// is refused wholesale (writeFencedLocked).
		c.fenceFloor = c.mutationSeq
	} else {
		for id, b := range beadMap {
			// A write, deletion, event or eviction after the snapshot owns the
			// id: installing the snapshot row would undo it or clear its fence.
			if c.refetchFencedLocked(id, startSeq) {
				continue
			}
			if _, exists := c.beads[id]; exists {
				continue
			}
			opts := absorbOpts{seqMode: seqClearBeadSeqOnly, clearDirty: false}
			if depsComplete && depErr == nil {
				opts.depsMode = depsExplicit
				opts.deps = depMap[id]
			} else {
				opts.depsMode = depsFromFields
			}
			c.absorbFreshLocked(id, b, now, opts)
		}
		c.markDepsIncompleteLocked("prime raced a write: rows kept from the cache")
	}
	c.state = cacheLive
	c.syncFailures = 0
	c.circuitTripped = false
	c.stats.SyncFailures = 0
	c.primePartialErr = partialErr
	c.advanceObservationLocked()
	c.markFreshLocked(now)
	c.lastScanAt = now
	c.updateStatsLocked()
	c.mu.Unlock()
	if reverify {
		// Ask for the re-verify now rather than a cadence after this scan:
		// it announces the carried rows' closes, and a reconcile this Prime
		// made discard its merge re-arms only a request it took itself.
		c.RequestReconcile()
	}
	return nil
}

// primeCarriesLocked reports whether a full Prime's replace keeps current, the
// row the cache holds for id, over what the scan (beadMap) returned, and
// whether the kept row is unverified. A listed row is kept only when a recent
// local write changed it, which the scan may predate. A row absent from the
// scan is not known to be closed: the listing is active-only, so a row closed,
// deleted, or merely omitted behind the cache looks the same here. Every
// non-closed one is kept for the next cacheFullScanQuery reconcile, whose
// per-id re-verify (recoverMissingFromList) merges an alive row back,
// announces a verified close exactly once, or defers on error; only a row the
// cache already holds closed is dropped. A kept absent row is unverified
// unless a recent local write vouches for the cached row, as it does for a
// listed one. Caller must hold c.mu.
func (c *CachingStore) primeCarriesLocked(id string, current Bead, beadMap map[string]Bead, now time.Time) (carry, unverified bool) {
	if fresh, listed := beadMap[id]; listed {
		_, keep := c.recentLocalBeadConflictLocked(id, fresh, now, true)
		return keep, false
	}
	if current.Status == "closed" {
		return false, false
	}
	return true, !recentLocalMutation(c.localBeadAt[id], now)
}

func (c *CachingStore) beginFullPrime() (*fullPrimeCycle, bool) {
	c.primeMu.Lock()
	defer c.primeMu.Unlock()
	if c.primeRunning {
		return c.primeCycle, false
	}
	return c.startFullPrimeLocked(), true
}

func (c *CachingStore) finishFullPrime(cycle *fullPrimeCycle, err error) {
	c.primeMu.Lock()
	defer c.primeMu.Unlock()
	if c.primeCycle != cycle {
		return
	}
	cycle.err = err
	c.primeRunning = false
	close(cycle.done)
}

func (c *CachingStore) waitForFullPrimeDone(ctx context.Context, cycle *fullPrimeCycle) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if cycle == nil || cycle.done == nil {
		return ErrCacheUnavailable
	}
	select {
	case <-cycle.done:
	case <-ctx.Done():
		return ctx.Err()
	}
	c.primeMu.Lock()
	defer c.primeMu.Unlock()
	return cycle.err
}

func (c *CachingStore) ensureFullPrime(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if c.cacheFullyPrimed() {
		return nil
	}
	if err := c.beginCacheWorker(); err != nil {
		return errors.Join(ErrCacheUnavailable, err)
	}
	defer c.endCacheWorker()
	if err := c.cacheContextErr(ctx); err != nil {
		return errors.Join(ErrCacheUnavailable, err)
	}
	cycle, owner, suppressed := c.beginLazyFullPrime(c.clockNow())
	if suppressed {
		return ErrCacheUnavailable
	}
	var err error
	if owner {
		err = c.prime(ctx)
		c.finishFullPrime(cycle, err)
	} else {
		err = c.waitForFullPrimeDone(ctx, cycle)
	}
	if err != nil {
		return errors.Join(ErrCacheUnavailable, fmt.Errorf("prime cache: %w", err))
	}
	if !c.cacheFullyPrimed() {
		return ErrCacheUnavailable
	}
	return nil
}

func (c *CachingStore) beginLazyFullPrime(now time.Time) (*fullPrimeCycle, bool, bool) {
	c.mu.RLock()
	state := c.state
	partial := c.primePartialErr != nil
	c.mu.RUnlock()

	if state == cacheDegraded {
		return nil, false, true
	}

	c.primeMu.Lock()
	defer c.primeMu.Unlock()
	if c.primeRunning {
		return c.primeCycle, false, state != cacheUninitialized
	}
	if c.reconciling.Load() {
		// A reconcile in flight reads the same full scan and installs the
		// same snapshot (beginReconcile); starting a prime beside it would
		// only read the store twice for one answer. Its caller takes the
		// live backing, as for any suppressed prime.
		return nil, false, true
	}
	if c.lastFullPrimeStartedAt.IsZero() {
		return c.startFullPrimeLocked(), true, false
	}
	if now.Sub(c.lastFullPrimeStartedAt) < cacheLazyFullPrimeRetryInterval && (state != cacheUninitialized || partial) {
		return nil, false, true
	}
	return c.startFullPrimeLocked(), true, false
}

func (c *CachingStore) startFullPrimeLocked() *fullPrimeCycle {
	cycle := &fullPrimeCycle{done: make(chan struct{})}
	c.primeRunning = true
	c.primeCycle = cycle
	c.lastFullPrimeStartedAt = c.clockNow()
	return cycle
}

func (c *CachingStore) cacheFullyPrimed() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state == cacheLive && c.primePartialErr == nil
}

func (c *CachingStore) beginCacheWorker() error {
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	if c.stopped {
		return context.Canceled
	}
	c.lifecycleWG.Add(1)
	return nil
}

func (c *CachingStore) endCacheWorker() {
	c.lifecycleWG.Done()
}

func (c *CachingStore) cacheContextErr(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.stopCh:
		return context.Canceled
	default:
		return nil
	}
}

func (c *CachingStore) cacheSleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.stopCh:
		return context.Canceled
	case <-timer.C:
		return nil
	}
}

// StartReconciler launches watchdog reconciliation. Cancel ctx to stop.
// The stagger applies a one-time delay between this call and the first
// reconciler tick (see StaggerOption); agentID is consulted only when
// stagger is WithStaggerAuto. A single "beads cache: stagger=Nms
// agent=..." log line is emitted before the loop starts, even when the
// resolved stagger is zero, so absence is unambiguous.
func (c *CachingStore) StartReconciler(ctx context.Context, stagger StaggerOption, agentID string) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	c.lifecycleMu.Lock()
	if c.stopped {
		c.lifecycleMu.Unlock()
		cancel()
		return
	}
	c.cancelFn = cancel
	c.lifecycleWG.Add(1)
	c.lifecycleMu.Unlock()

	offset := stagger.resolve(agentID)

	c.mu.Lock()
	c.stats.StaggerOffsetMs = offset.Milliseconds()
	c.mu.Unlock()

	c.logf("beads cache: stagger=%dms agent=%s", offset.Milliseconds(), agentID)

	go func() {
		defer c.lifecycleWG.Done()
		c.reconcileLoop(ctx, offset)
	}()
}

// StopReconciler cancels and waits for cache-owned background work.
func (c *CachingStore) StopReconciler() {
	c.lifecycleMu.Lock()
	if !c.stopped {
		close(c.stopCh)
		c.stopped = true
	}
	cancel := c.cancelFn
	c.cancelFn = nil
	c.lifecycleMu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.lifecycleWG.Wait()
}

// Stopped returns a channel closed when StopReconciler is first called, as
// it begins stopping the cache's background work and before it waits for
// that work to finish. A consumer that runs alongside the cache (the
// controller's journal feed) ends with it.
func (c *CachingStore) Stopped() <-chan struct{} {
	return c.stopCh
}

// Stats returns current cache statistics.
func (c *CachingStore) Stats() CacheStats {
	// The gate is immutable after construction; ask it outside c.mu so it can
	// never deadlock against the cache.
	paused := c.reconcileGate != nil && !c.reconcileGate()

	c.mu.RLock()
	defer c.mu.RUnlock()

	s := c.stats
	s.ReconcilePaused = paused
	switch c.state {
	case cachePartial:
		s.State = "partial"
	case cacheLive:
		s.State = "live"
	case cacheDegraded:
		s.State = "degraded"
	default:
		s.State = "uninitialized"
	}
	return s
}

// IsLive reports whether reads are served from the cache.
func (c *CachingStore) IsLive() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state == cacheLive
}

// Backing returns the underlying store.
func (c *CachingStore) Backing() Store { return c.backing }

func (c *CachingStore) markFreshLocked(now time.Time) {
	c.lastFreshAt = now
	c.stats.LastFreshAt = now
}

func (c *CachingStore) recordProblem(op string, err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recordProblemLocked(op, err)
}

func (c *CachingStore) recordProblemLocked(op string, err error) {
	if err == nil {
		return
	}
	msg := fmt.Sprintf("%s: %v", op, err)
	now := c.clockNow()
	c.stats.ProblemCount++
	c.stats.LastProblemAt = now
	c.stats.LastProblem = msg
	if c.problemf != nil {
		if logMsg, ok := c.problemLogMessageLocked(msg, now); ok {
			c.problemf(logMsg)
		}
	}
}

func (c *CachingStore) problemLogMessageLocked(msg string, now time.Time) (string, bool) {
	if c.problemLog == nil {
		c.problemLog = make(map[string]cacheProblemLogState)
	}
	state := c.problemLog[msg]
	if !state.lastAt.IsZero() && now.Sub(state.lastAt) < cacheProblemLogWindow {
		state.suppressed++
		c.problemLog[msg] = state
		return "", false
	}

	logMsg := msg
	if state.suppressed > 0 {
		logMsg = fmt.Sprintf("%s (suppressed %d duplicate logs)", msg, state.suppressed)
	}
	c.problemLog[msg] = cacheProblemLogState{lastAt: now}
	return logMsg, true
}

func (c *CachingStore) updateStatsLocked() {
	c.stats.TotalBeads = len(c.beads)
	totalDeps := 0
	for _, deps := range c.deps {
		totalDeps += len(deps)
	}
	c.stats.TotalDeps = totalDeps
	c.stats.SyncFailures = c.syncFailures
	c.updateCadenceStatsLocked()
}

func beadIDs(beadMap map[string]Bead) []string {
	ids := make([]string, 0, len(beadMap))
	for id := range beadMap {
		ids = append(ids, id)
	}
	return ids
}

type listDependencyCompletenessStore interface {
	listIncludesCompleteDependencies() bool
}

type cacheDependencySnapshotStore interface {
	dependencySnapshotForCache(ids []string) (map[string][]Dep, bool, error)
}

type readyProjectionEnrichmentStore interface {
	enrichReadyProjectionForCache([]Bead) ([]Bead, error)
}

func (c *CachingStore) enrichReadyProjectionForCache(items []Bead) ([]Bead, error) {
	if backing, ok := c.backing.(readyProjectionEnrichmentStore); ok {
		return backing.enrichReadyProjectionForCache(items)
	}
	return items, nil
}

// applyReadyProjection enriches items with the backing store's ready projection
// and returns the failure that leaves the snapshot INCOMPLETE, having already
// recorded every failure on the problem log.
//
// Callers run it AFTER reading the deps they install beside the rows. A cached
// verdict is trusted over the cached edges, so the verdict must be at least as
// fresh as they are: an edge added between an earlier projection and the deps
// read would sit, open, next to IsBlocked=false, and the cache would offer work
// the store holds back. Projected last, a racing edge can only leave a verdict
// stricter than the edges, which the next re-scan corrects.
//
// A projection the backing store cannot serve AT ALL costs the snapshot one
// column, not rows: the cache latches readyProjectionDegraded, its readiness
// reads decline to the live backing, and every other cached read keeps serving.
// Folding that into primePartialErr — which nothing but a clean prime clears —
// declined every cache-only read for the life of the process and sent each one
// to a live 5-6s bd subprocess, which is the shape maintainer-city was stuck in.
//
// A projection that merely failed THIS cycle is a different verdict: the store
// can answer, so the rows really are missing an answer they should have, and the
// snapshot stays partial.
func (c *CachingStore) applyReadyProjection(op string, items []Bead) ([]Bead, error) {
	enriched, err := c.enrichReadyProjectionForCache(items)
	if err == nil {
		return enriched, nil
	}
	c.recordProblem(op, err)
	if errors.Is(err, ErrReadyProjectionUnsupported) {
		c.readyProjectionDegraded.Store(true)
		return items, nil
	}
	return items, err
}

// readyReadsMustGoLive reports whether readiness reads must decline the cache
// and take their live-backing fallback.
//
// It latches when the backing store reported ErrReadyProjectionUnsupported,
// which leaves every bead's IsBlocked nil. cachedBeadReady then derives
// readiness from each bead's OWN direct blocks/waits-for/conditional-blocks
// deps, and that predicate is WEAKER than bd's is_blocked: bd propagates
// blocked-ness transitively down parent-child edges, so a child of a blocked
// parent is blocked to bd and ready to the cache. Serving it would offer work
// whose molecule gate has not opened to the control dispatcher — the exact
// regression #3218 closed by mirroring bd's projection in the first place.
//
// Only readiness declines. List/Get/DepList keep serving from cache, because
// the rows themselves are whole; that separation is the whole point of not
// folding this verdict into primePartialErr.
//
// The latch is one-way to match the backing store's own: once a scope's ledger
// is known not to serve the projection, later primes are told so without
// spending a subprocess, so a cleared flag could never be re-derived.
func (c *CachingStore) readyReadsMustGoLive() bool {
	return c.readyProjectionDegraded.Load()
}

// backingRowsCarryDependencies reports whether the backing declares that every
// row it returns carries its complete edge set, so a row with none has none.
func (c *CachingStore) backingRowsCarryDependencies() bool {
	backing, ok := c.backing.(listDependencyCompletenessStore)
	return ok && backing.listIncludesCompleteDependencies()
}

// listDependencyOmissionStore is a backing whose listing rows may omit edges
// the bead has, by design rather than by a projection not yet proven: a
// NativeDoltStore whose storage a served backend opened. No listing of it will
// ever vouch for its rows' edges.
type listDependencyOmissionStore interface {
	listOmitsDependencies() bool
}

// backingRowsOmitDependencies reports whether the backing's listing rows may
// omit edges the bead has (listDependencyOmissionStore).
func (c *CachingStore) backingRowsOmitDependencies() bool {
	backing, ok := c.backing.(listDependencyOmissionStore)
	return ok && backing.listOmitsDependencies()
}

// cachedEdgesAreGuessesLocked reports whether the deps entries this cache holds
// are guesses: coverage is incomplete, and the backing's listing rows omit
// edges by design (backingRowsOmitDependencies). An entry installed from such a
// row reads as "no edges" whether or not the bead has any. Readiness and edge
// reads take the backing while it holds (they need depsComplete), and the
// strict cache-only reads decline rather than judge from such entries.
// Caller must hold c.mu.
func (c *CachingStore) cachedEdgesAreGuessesLocked() bool {
	return !c.depsComplete && c.backingRowsOmitDependencies()
}

// rowAnswersEdges reports whether b, read from the backing, answers for its
// edge set: it carries its edges, or the backing declares its rows complete.
// A row that does not leaves the cached edges standing, which may predate a
// dependency write, so installing it must not clear the row's dirty mark.
func (c *CachingStore) rowAnswersEdges(b Bead) bool {
	return beadCarriesDependencyFields(b) || c.backingRowsCarryDependencies()
}

func (c *CachingStore) fetchDepsForBeads(beadMap map[string]Bead) (map[string][]Dep, bool, error) {
	ids := beadIDs(beadMap)
	if backing, ok := c.backing.(cacheDependencySnapshotStore); ok {
		return backing.dependencySnapshotForCache(ids)
	}
	if backing, ok := c.backing.(listDependencyCompletenessStore); ok {
		return depsFromBeads(beadMap, nil, false), backing.listIncludesCompleteDependencies(), nil
	}
	return c.fetchDepsForIDs(ids)
}

func (c *CachingStore) fetchDepsForIDs(ids []string) (map[string][]Dep, bool, error) {
	depMap := make(map[string][]Dep)
	if len(ids) == 0 {
		return depMap, true, nil
	}

	for _, id := range ids {
		deps, err := c.backing.DepList(id, "down")
		if err != nil {
			return depMap, false, fmt.Errorf("listing deps for %s: %w", id, err)
		}
		depMap[id] = cloneDeps(deps)
	}
	return depMap, true, nil
}

func depsFromBeads(beadMap map[string]Bead, depMap map[string][]Dep, useDepMap bool) map[string][]Dep {
	deps := make(map[string][]Dep, len(beadMap))
	for id, b := range beadMap {
		if useDepMap {
			deps[id] = cloneDeps(depMap[id])
			continue
		}
		deps[id] = depsFromBeadFields(b)
	}
	return deps
}

func depsFromBeadFields(b Bead) []Dep {
	// Structured dependencies are the authoritative bead representation when
	// present; Needs is the legacy shorthand used when no dependency objects
	// were carried on the bead payload.
	if len(b.Dependencies) > 0 {
		return cloneDeps(b.Dependencies)
	}
	if len(b.Needs) == 0 {
		return nil
	}
	deps := make([]Dep, 0, len(b.Needs))
	for _, need := range b.Needs {
		depType := "blocks"
		dependsOnID := need
		if strings.Contains(need, ":") {
			parts := strings.SplitN(need, ":", 2)
			if parts[0] != "" && parts[1] != "" {
				depType = parts[0]
				dependsOnID = parts[1]
			}
		}
		deps = append(deps, Dep{IssueID: b.ID, DependsOnID: dependsOnID, Type: depType})
	}
	return deps
}

// beadCarriesDependencyFields reports whether b states its edge set: it
// carries edges, or the read that returned it vouches that it carries all of
// them, none included (Bead.DependenciesComplete). A row that does neither may
// omit edges it has.
func beadCarriesDependencyFields(b Bead) bool {
	return len(b.Dependencies) > 0 || len(b.Needs) > 0 || b.DependenciesComplete
}

func cloneDeps(deps []Dep) []Dep {
	if len(deps) == 0 {
		return nil
	}
	cloned := make([]Dep, len(deps))
	copy(cloned, deps)
	return cloned
}
