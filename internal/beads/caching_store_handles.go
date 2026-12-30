package beads

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// CachedReader is the cache-only eventual-consistency read handle for active
// beads. Get may return ErrNotFound for closed-but-existing beads because the
// cache does not retain complete closed history; use Live.Get for closed or
// historical lookups. List reads across both bead tiers regardless of the
// caller's TierMode; use the underlying Store directly for intentionally
// tier-scoped list queries.
type CachedReader interface {
	Get(id string) (Bead, error)
	List(query ListQuery) ([]Bead, error)
	Ready(query ...ReadyQuery) ([]Bead, error)
	DepList(id, direction string) ([]Dep, error)
}

// LiveReader is the authoritative read handle for beads. List reads across both
// bead tiers regardless of the caller's TierMode; use the underlying Store
// directly for intentionally tier-scoped list queries.
type LiveReader interface {
	Get(id string) (Bead, error)
	List(query ListQuery) ([]Bead, error)
	Ready(query ...ReadyQuery) ([]Bead, error)
	DepList(id, direction string) ([]Dep, error)
}

// Writer is the mutation handle for beads.
type Writer interface {
	Create(b Bead) (Bead, error)
	Update(id string, opts UpdateOpts) error
	Close(id string) error
	Reopen(id string) error
	CloseAll(ids []string, metadata map[string]string) (int, error)
	SetMetadata(id, key, value string) error
	SetMetadataBatch(id string, kvs map[string]string) error
	Delete(id string) error
	DepAdd(issueID, dependsOnID, depType string) error
	DepRemove(issueID, dependsOnID string) error
}

// StoreHandles groups explicit bead read and write capabilities.
type StoreHandles struct {
	Cached CachedReader
	Live   LiveReader
	Writer Writer
}

// HandlesFor returns explicit cached/live reader and writer handles for a
// store. Stores with a native handle implementation keep their stronger
// guarantees; plain stores use logical wrappers that hide tier selection from
// callers. A typed class handle, a ResidentStore or a leg layer answers its
// store's handles with itself as the writer (class_store_handles.go).
func HandlesFor(store Store) StoreHandles {
	if provider, ok := store.(interface {
		Handles() StoreHandles
	}); ok {
		return provider.Handles()
	}
	return StoreHandles{
		Cached: logicalCachedStoreReader{store: store},
		Live:   logicalLiveStoreReader{store: store},
		Writer: store,
	}
}

// Handles returns explicit cached/live reader and writer handles that share
// this store's cache coordinator.
func (c *CachingStore) Handles() StoreHandles {
	return StoreHandles{
		Cached: cachedStoreReader{store: c},
		Live:   liveStoreReader{store: c},
		Writer: c,
	}
}

type logicalCachedStoreReader struct {
	store Store
}

func (r logicalCachedStoreReader) Get(id string) (Bead, error) {
	return r.store.Get(id)
}

func (r logicalCachedStoreReader) List(query ListQuery) ([]Bead, error) {
	query.Live = false
	query.TierMode = TierBoth
	return r.store.List(query)
}

func (r logicalCachedStoreReader) Ready(query ...ReadyQuery) ([]Bead, error) {
	return r.store.Ready(query...)
}

func (r logicalCachedStoreReader) DepList(id, direction string) ([]Dep, error) {
	return r.store.DepList(id, direction)
}

type logicalLiveStoreReader struct {
	store Store
}

func (r logicalLiveStoreReader) Get(id string) (Bead, error) {
	return r.store.Get(id)
}

func (r logicalLiveStoreReader) List(query ListQuery) ([]Bead, error) {
	query.Live = true
	query.TierMode = TierBoth
	return r.store.List(query)
}

func (r logicalLiveStoreReader) Ready(query ...ReadyQuery) ([]Bead, error) {
	return r.store.Ready(query...)
}

func (r logicalLiveStoreReader) DepList(id, direction string) ([]Dep, error) {
	return r.store.DepList(id, direction)
}

// GetExactBatch is the store's own exact batch read, or
// ErrExactBatchGetUnsupported for a store without one.
func (r logicalLiveStoreReader) GetExactBatch(ids []string) (map[string]Bead, []string, error) {
	getter, ok := r.store.(ExactBatchGetter)
	if !ok {
		return nil, nil, ErrExactBatchGetUnsupported
	}
	return getter.GetExactBatch(ids)
}

// DepListBatch is the store's own batched dependency read, or
// ErrDepListBatchUnsupported for a store without one.
func (r logicalLiveStoreReader) DepListBatch(ids []string) (map[string][]Dep, error) {
	batch, ok := DepListBatchFor(r.store)
	if !ok {
		return nil, ErrDepListBatchUnsupported
	}
	return batch.DepListBatch(ids)
}

type cachedStoreReader struct {
	store *CachingStore
}

func (r cachedStoreReader) Get(id string) (Bead, error) {
	if err := r.store.ensureFullPrime(context.Background()); err != nil {
		return Bead{}, err
	}
	return r.store.cachedGetOnly(id)
}

func (r cachedStoreReader) List(query ListQuery) ([]Bead, error) {
	rows, err := r.store.cachedListOnly(logicalCachedListQuery(query))
	if err == nil || !errors.Is(err, ErrCacheUnavailable) {
		return rows, err
	}
	if err := r.store.ensureFullPrime(context.Background()); err != nil {
		return nil, err
	}
	return r.store.cachedListOnly(logicalCachedListQuery(query))
}

func (r cachedStoreReader) Ready(query ...ReadyQuery) ([]Bead, error) {
	if err := r.store.ensureFullPrime(context.Background()); err != nil {
		return nil, err
	}
	return r.store.cachedReadyOnly(r.store.readyTier(readyQueryFromArgs(query)))
}

func (r cachedStoreReader) DepList(id, direction string) ([]Dep, error) {
	if err := r.store.ensureFullPrime(context.Background()); err != nil {
		return nil, err
	}
	return r.store.cachedDepListOnly(id, direction)
}

type liveStoreReader struct {
	store *CachingStore
	// backing, when set, is the store's backing bound to one caller's context
	// (CachingStore.bindReadContext), read in place of the store's own.
	backing Store
}

// live is the store this handle reads: the bound backing when there is one,
// otherwise the cache's own backing store.
func (r liveStoreReader) live() Store {
	if r.backing != nil {
		return r.backing
	}
	return r.store.backing
}

func (r liveStoreReader) Get(id string) (Bead, error) {
	return r.live().Get(id)
}

func (r liveStoreReader) List(query ListQuery) ([]Bead, error) {
	query.Live = true
	query.TierMode = TierBoth
	return r.live().List(query)
}

func (r liveStoreReader) Ready(query ...ReadyQuery) ([]Bead, error) {
	return r.live().Ready(r.store.readyArgsTier(query)...)
}

func (r liveStoreReader) DepList(id, direction string) ([]Dep, error) {
	return r.live().DepList(id, direction)
}

// GetExactBatch is the backing store's exact batch read, or
// ErrExactBatchGetUnsupported for a backing without one: a live read by id
// never consults the cache. It belongs to the live handle, not to the
// CachingStore, so a caller that reads by id through the cache itself
// (PrefetchExact) keeps reading the cache.
func (r liveStoreReader) GetExactBatch(ids []string) (map[string]Bead, []string, error) {
	getter, ok := r.live().(ExactBatchGetter)
	if !ok {
		return nil, nil, ErrExactBatchGetUnsupported
	}
	return getter.GetExactBatch(ids)
}

// DepListBatch is the backing store's batched dependency read, or
// ErrDepListBatchUnsupported for a backing without one: like the live handle's
// DepList, it never consults the cache.
func (r liveStoreReader) DepListBatch(ids []string) (map[string][]Dep, error) {
	batch, ok := DepListBatchFor(r.live())
	if !ok {
		return nil, ErrDepListBatchUnsupported
	}
	return batch.DepListBatch(ids)
}

// Both live handles expose the exact batch read beads.GetMany reads by id
// through, and the batched dependency read, answering for the store they read.
var (
	_ ExactBatchGetter      = liveStoreReader{}
	_ ExactBatchGetter      = logicalLiveStoreReader{}
	_ DependencyBatchLister = liveStoreReader{}
	_ DependencyBatchLister = logicalLiveStoreReader{}
)

func logicalCachedListQuery(query ListQuery) ListQuery {
	query.Live = false
	query.TierMode = TierBoth
	return query
}

func (c *CachingStore) cachedGetOnly(id string) (Bead, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, deleted := c.deletedSeq[id]; deleted {
		return Bead{}, ErrNotFound
	}
	if _, dirty := c.dirty[id]; dirty {
		return Bead{}, fmt.Errorf("getting bead %q from cache: %w", id, ErrCacheUnavailable)
	}
	b, ok := c.beads[id]
	if !ok {
		return Bead{}, ErrNotFound
	}
	return cloneBead(b), nil
}

func (c *CachingStore) cachedListOnly(query ListQuery) ([]Bead, error) {
	if !query.HasFilter() && !query.AllowScan {
		return nil, fmt.Errorf("listing beads from cache: %w", ErrQueryRequiresScan)
	}
	if query.IncludesClosed() {
		return nil, fmt.Errorf("listing closed beads from cache: %w", ErrCacheUnavailable)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.cacheServableForListQueryLocked(query) || len(c.dirty) > 0 {
		return nil, fmt.Errorf("listing beads from cache: %w", ErrCacheUnavailable)
	}
	rows := make([]Bead, 0, len(c.beads))
	for _, b := range c.beads {
		if !query.Matches(b) {
			continue
		}
		rows = append(rows, cloneBead(b))
	}
	sortBeadsForQuery(rows, query.Sort)
	if query.Limit > 0 && len(rows) > query.Limit {
		rows = rows[:query.Limit]
	}
	return rows, nil
}

func (c *CachingStore) cachedReadyOnly(query ReadyQuery) ([]Bead, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cachedReadyLocked(query)
}

// ReadyJudgment is a cache-only ready answer together with the snapshot it
// was judged from (CachingStore.ReadyJudgmentContext). It judges only the rows
// the cache can vouch for, and says which those are.
type ReadyJudgment struct {
	// Rows is the ready answer over the judged candidates.
	Rows []Bead
	// Deps holds the edges of every candidate the read judged, served or not:
	// a candidate is a row the query selects before its blockers are judged.
	// A judged candidate with no edges has an entry with none; a candidate
	// the read could not vouch for has none.
	Deps map[string][]Dep
	// held names every row the cache held and trusted, closed ones included.
	held map[string]struct{}
}

// Holds reports whether the cache held id, in any status, and trusted its
// row when the read was judged. The cache's readiness reads a target it does
// not hold as no blocker, and a dirty row's status may be stale, so a verdict
// on a row with a target Holds denies is not one the cache vouches for.
func (j ReadyJudgment) Holds(id string) bool {
	_, ok := j.held[id]
	return ok
}

func (c *CachingStore) cachedReadyCompleteOnly(ctx context.Context, query ReadyQuery) ([]Bead, error) {
	j, err := c.cachedReadyJudgment(ctx, query, false)
	return j.Rows, err
}

// cachedReadyJudgment answers query from the cache alone. With partial false
// it declines the whole read on any dirty row and on any candidate whose
// verdict it cannot vouch for (readyProjectionUnknownLocked), as ReadyContext
// must. With partial true it leaves those rows unjudged instead: a dirty
// candidate, or one whose lost verdict its own edges cannot reproduce
// (readyEdgesJudgeableLocked), gets no Deps entry and no place in Rows, and a
// dirty row is not reported held, while its last status still blocks the rows
// that wait on it.
func (c *CachingStore) cachedReadyJudgment(ctx context.Context, query ReadyQuery, partial bool) (ReadyJudgment, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return ReadyJudgment{}, err
	}
	// A cache-only deadline-sensitive read must never wait behind a writer
	// after its caller has returned. A busy cache is a partial observation,
	// not a reason to abandon a goroutine on RLock.
	if !c.mu.TryRLock() {
		return ReadyJudgment{}, fmt.Errorf("reading complete ready projection from busy cache: %w", ErrCacheUnavailable)
	}
	if c.state != cacheLive || !c.depsComplete || c.primePartialErr != nil || (len(c.dirty) > 0 && !partial) ||
		c.readyReadsMustGoLive() {
		c.mu.RUnlock()
		return ReadyJudgment{}, fmt.Errorf("reading complete ready projection from cache: %w", ErrCacheUnavailable)
	}

	statusByID := make(map[string]string, len(c.beads))
	workOutcomeByID := make(map[string]string, len(c.beads))
	var held map[string]struct{}
	if partial {
		held = make(map[string]struct{}, len(c.beads))
	}
	openBeads := make([]Bead, 0, len(c.beads))
	now := time.Now().UTC()
	for _, b := range c.beads {
		if err := ctx.Err(); err != nil {
			c.mu.RUnlock()
			return ReadyJudgment{}, err
		}
		statusByID[b.ID] = b.Status
		workOutcomeByID[b.ID] = ReadinessWorkOutcome(b.Metadata)
		_, dirty := c.dirty[b.ID]
		if partial && !dirty {
			held[b.ID] = struct{}{}
		}
		if !IsReadyCandidateForTier(b, now, query.TierMode) {
			continue
		}
		if query.Assignee != "" && b.Assignee != query.Assignee {
			continue
		}
		if dirty {
			continue
		}
		if partial {
			if _, lost := c.readyProjectionLost[b.ID]; lost && !c.readyEdgesJudgeableLocked(c.deps[b.ID]) {
				continue
			}
		} else if c.readyProjectionUnknownLocked(b.ID) {
			c.mu.RUnlock()
			return ReadyJudgment{}, fmt.Errorf("reading complete ready projection for %s from cache: %w", b.ID, ErrCacheUnavailable)
		}
		openBeads = append(openBeads, cloneBead(b))
	}
	depsByID := make(map[string][]Dep, len(openBeads))
	for _, b := range openBeads {
		if err := ctx.Err(); err != nil {
			c.mu.RUnlock()
			return ReadyJudgment{}, err
		}
		depsByID[b.ID] = cloneDeps(c.deps[b.ID])
	}
	c.mu.RUnlock()

	// The maps above are a consistent snapshot, so sorting and dependency
	// evaluation need not hold the cache lock or delay writers.
	rows, err := cachedReadyRows(ctx, query, statusByID, workOutcomeByID, openBeads, depsByID, true, true)
	if err != nil {
		return ReadyJudgment{}, err
	}
	return ReadyJudgment{Rows: rows, Deps: depsByID, held: held}, nil
}

func (c *CachingStore) cachedReadyLocked(query ReadyQuery) ([]Bead, error) {
	// Guessed entries are no dependency coverage: judged from them, a
	// dependent of an open or blocked-outcome blocker reads as ready.
	if (c.state != cacheLive && c.state != cachePartial) || c.primePartialErr != nil ||
		len(c.dirty) > 0 || c.readyReadsMustGoLive() || c.cachedEdgesAreGuessesLocked() {
		return nil, fmt.Errorf("reading ready beads from cache: %w", ErrCacheUnavailable)
	}

	statusByID := make(map[string]string, len(c.beads))
	workOutcomeByID := make(map[string]string, len(c.beads))
	openBeads := make([]Bead, 0, len(c.beads))
	now := time.Now().UTC()
	for _, b := range c.beads {
		statusByID[b.ID] = b.Status
		workOutcomeByID[b.ID] = ReadinessWorkOutcome(b.Metadata)
		if !IsReadyCandidateForTier(b, now, query.TierMode) {
			continue
		}
		if query.Assignee != "" && b.Assignee != query.Assignee {
			continue
		}
		if c.readyProjectionUnknownLocked(b.ID) {
			return nil, fmt.Errorf("reading ready beads for %s from cache: %w", b.ID, ErrCacheUnavailable)
		}
		openBeads = append(openBeads, cloneBead(b))
	}
	return cachedReadyRows(
		context.Background(), query, statusByID, workOutcomeByID, openBeads, c.deps, c.depsComplete, c.state == cacheLive,
	)
}

func cachedReadyRows(
	ctx context.Context,
	query ReadyQuery,
	statusByID map[string]string,
	workOutcomeByID map[string]string,
	openBeads []Bead,
	depsByID map[string][]Dep,
	depsComplete bool,
	nonclosedStatusesComplete bool,
) ([]Bead, error) {
	cancellable := ctx != nil && ctx.Done() != nil
	// Sort candidates before the limit-bounded loop below: the cache source is
	// a map, so without this a Limit cuts an arbitrary subset. The context-aware
	// path remains interruptible throughout this CPU work.
	if !cancellable {
		sortBeadsReadyOrder(openBeads)
	} else if err := sortBeadsReadyOrderContext(ctx, openBeads); err != nil {
		return nil, err
	}

	result := make([]Bead, 0, len(openBeads))
	for _, b := range openBeads {
		if cancellable {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		deps, ok := depsByID[b.ID]
		switch {
		case ok:
		case depsComplete:
			deps = nil
		default:
			return nil, fmt.Errorf("reading ready deps from cache: %w", ErrCacheUnavailable)
		}
		if !nonclosedStatusesComplete && !cachedReadyDependencyStatusesKnown(b, statusByID, deps) {
			return nil, fmt.Errorf("reading ready dependency statuses from cache: %w", ErrCacheUnavailable)
		}
		if !cachedBeadReady(b, statusByID, workOutcomeByID, deps) {
			continue
		}
		result = append(result, cloneBead(b))
		if query.Limit > 0 && len(result) >= query.Limit {
			break
		}
	}
	return result, nil
}

func (c *CachingStore) cachedDepListOnly(id, direction string) ([]Dep, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if (c.state != cacheLive && c.state != cachePartial) || c.primePartialErr != nil || len(c.dirty) > 0 {
		return nil, fmt.Errorf("listing deps from cache: %w", ErrCacheUnavailable)
	}
	if direction == "" || direction == "down" {
		deps, ok := c.deps[id]
		if c.depsComplete || (ok && !c.cachedEdgesAreGuessesLocked()) {
			return cloneDeps(deps), nil
		}
		return nil, fmt.Errorf("listing deps from cache: %w", ErrCacheUnavailable)
	}
	if direction != "up" {
		return nil, fmt.Errorf("listing deps from cache: unsupported direction %q", direction)
	}
	if !c.depsComplete {
		return nil, fmt.Errorf("listing reverse deps from cache: %w", ErrCacheUnavailable)
	}
	var deps []Dep
	for _, beadDeps := range c.deps {
		for _, dep := range beadDeps {
			if dep.DependsOnID == id {
				deps = append(deps, dep)
			}
		}
	}
	return cloneDeps(deps), nil
}
