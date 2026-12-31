package beads

import (
	"context"
	"fmt"

	beadslib "github.com/steveyegge/beads"
)

// ReadContextBinder is a store whose reads can be bound to one caller's
// context: BindReadContext returns a view of the same store, sharing every bit
// of its state, whose live reads run under ctx, so a caller that gives up (a
// request whose client timed out or hung up) stops the read it started instead
// of leaving it running beside whatever the caller does next. It answers false
// when the store has nothing to bind.
//
// The view is for one caller and lives no longer than ctx. It is never closed:
// the store it views is the long-lived one, and its owner closes it. Every read
// the view does not bind, and every write, is the store's own, unchanged.
type ReadContextBinder interface {
	BindReadContext(ctx context.Context) (Store, bool)
}

// BindReadContext returns a view of store whose live reads run under ctx, or
// false when store cannot be bound. The store itself, and every other caller of
// it, keeps reading exactly as it did.
//
// This package's engines bind through unexported methods, so binding is not
// part of their exported method sets: a wrapper that mirrors an engine's
// methods does not have to forward it, and a wrapper is simply not bound. Any
// other store binds by implementing ReadContextBinder.
func BindReadContext(ctx context.Context, store Store) (Store, bool) {
	if ctx == nil || IsNilStore(store) {
		return nil, false
	}
	switch s := store.(type) {
	case *NativeDoltStore:
		return s.bindReadContext(ctx)
	case *CachingStore:
		return s.bindReadContext(ctx)
	case ReadContextBinder:
		return s.BindReadContext(ctx)
	}
	return nil, false
}

// nativeReadRunner runs one read against the native storage handle with its
// reconnect-and-retry chain: withReadRetry for the store's own reads, under
// the read budget alone, and nativeContextReads.retry for a view bound to a
// caller's context.
type nativeReadRunner = func(func(context.Context, beadslib.Storage) error) error

// bindReadContext returns a view of this store whose live reads — Get, List,
// Ready, ReadyOrdered, DepList, DepListBatch and GetExactBatch — run their whole
// retry chain under ctx as well as the read budget, so ctx ending cancels the
// request in flight, its retries and its backoff. The store's own methods keep
// reading under the budget alone: the cache's prime and reconcile, the
// controller's census and every other long-lived reader are unaffected.
//
// Nothing is shared between a bound read and anyone else's: the one thing
// readers share is the reconnect gate, and a bound read that ends while it
// holds the gate releases it with nothing installed, so the next reader
// reconnects for itself.
func (s *NativeDoltStore) bindReadContext(ctx context.Context) (Store, bool) {
	if s == nil || ctx == nil {
		return nil, false
	}
	return &nativeContextReads{NativeDoltStore: s, ctx: ctx}, true
}

// nativeContextReads is a NativeDoltStore view whose live reads run under ctx
// (NativeDoltStore.bindReadContext). Every method it does not declare is the
// store's own, promoted.
type nativeContextReads struct {
	*NativeDoltStore
	ctx context.Context
}

// retry runs fn's whole retry chain under the view's context and the read
// budget. A read its caller ended is not a store failure, and is not reported
// as one (nativeReadEndedByCaller).
func (v *nativeContextReads) retry(fn func(context.Context, beadslib.Storage) error) error {
	if err := v.ctx.Err(); err != nil {
		return nativeReadEndedByCaller(err, nil)
	}
	err := v.withReadRetryContext(v.ctx, fn)
	if err != nil {
		if ctxErr := v.ctx.Err(); ctxErr != nil {
			return nativeReadEndedByCaller(ctxErr, err)
		}
	}
	return err
}

// nativeReadEndedByCaller is the error of a read whose caller's context ended.
//
// It wraps the context's error, so errors.Is finds context.Canceled or
// context.DeadlineExceeded, and only that. The read's last error is quoted as
// text and not wrapped: the retry loop reports a budget that ran out as a
// typed budget_exhausted verdict on the proxied lane, which stands the native
// leaf down, and a caller hanging up says nothing about the store. Nor may a
// cancellation pass for a refusal (ErrUnsupported, a typed miss) that a caller
// latches or falls back on.
func nativeReadEndedByCaller(ctxErr, lastErr error) error {
	if lastErr == nil {
		return fmt.Errorf("native Dolt read ended by its caller: %w", ctxErr)
	}
	return fmt.Errorf("native Dolt read ended by its caller: %w (last error: %s)", ctxErr, lastErr.Error())
}

// Get is NativeDoltStore.Get under the view's context.
func (v *nativeContextReads) Get(id string) (Bead, error) {
	return v.get(v.retry, id)
}

// List is NativeDoltStore.List under the view's context.
func (v *nativeContextReads) List(query ListQuery) ([]Bead, error) {
	return v.list(query, false, v.retry)
}

// Ready is NativeDoltStore.Ready under the view's context.
func (v *nativeContextReads) Ready(queries ...ReadyQuery) ([]Bead, error) {
	return v.ready(v.retry, queries...)
}

// ReadyOrdered is NativeDoltStore.ReadyOrdered under the view's context.
func (v *nativeContextReads) ReadyOrdered(query ReadyQuery, order ReadyOrder) ([]Bead, bool, error) {
	return v.readyOrdered(v.retry, query, order)
}

// DepList is NativeDoltStore.DepList under the view's context.
func (v *nativeContextReads) DepList(id, direction string) ([]Dep, error) {
	return v.depListWith(v.retry, id, direction)
}

// DepListBatch is NativeDoltStore.DepListBatch under the view's context: no
// chunk starts once it has ended.
func (v *nativeContextReads) DepListBatch(ids []string) (map[string][]Dep, error) {
	return v.depListBatch(v.retry, ids)
}

// GetExactBatch is NativeDoltStore.GetExactBatch under the view's context: no
// chunk starts once it has ended.
func (v *nativeContextReads) GetExactBatch(ids []string) (map[string]Bead, []string, error) {
	return v.getExactBatch(v.retry, ids)
}

// bindReadContext returns a view of this cache whose live handle, and the
// authoritative reads it forwards to its backing store (ReadyOrdered,
// DepListBatch's misses, the absent-blocker listing), read a view of the
// backing store bound to ctx. It answers false when the backing store cannot
// be bound.
//
// The cache itself is shared, not copied: its cached reads, its writes, its
// prime and its reconciler are the cache's own and keep their own contexts.
// The view reads only; it adds nothing to the cache and records nothing in its
// problem log.
func (c *CachingStore) bindReadContext(ctx context.Context) (Store, bool) {
	if c == nil || ctx == nil {
		return nil, false
	}
	backing, ok := BindReadContext(ctx, c.backing)
	if !ok {
		return nil, false
	}
	return &cachingContextReads{CachingStore: c, backing: backing}, true
}

// cachingContextReads is a CachingStore view whose live reads go to a backing
// view bound to a caller's context (CachingStore.BindReadContext). Every
// method it does not declare is the cache's own, promoted.
type cachingContextReads struct {
	*CachingStore
	backing Store
}

// Handles is the cache's handles with the live reader over the bound backing.
func (v *cachingContextReads) Handles() StoreHandles {
	handles := v.CachingStore.Handles()
	handles.Live = liveStoreReader{store: v.CachingStore, backing: v.backing}
	return handles
}

// ReadyOrdered is CachingStore.ReadyOrdered over the bound backing.
func (v *cachingContextReads) ReadyOrdered(query ReadyQuery, order ReadyOrder) ([]Bead, bool, error) {
	return ReadyOrdered(v.backing, v.readyTier(query), order)
}

// DepListBatch is CachingStore.DepListBatch with its misses read from the
// bound backing.
func (v *cachingContextReads) DepListBatch(ids []string) (map[string][]Dep, error) {
	return v.depListBatchFrom(v.backing, ids)
}

// StrandsAbsentTargets is CachingStore.StrandsAbsentTargets over the bound
// backing.
func (v *cachingContextReads) StrandsAbsentTargets() bool {
	_, ok := ReadyBlockedByAbsentFor(v.backing)
	return ok
}

// ReadyBlockedByAbsent is CachingStore.ReadyBlockedByAbsent over the bound
// backing.
func (v *cachingContextReads) ReadyBlockedByAbsent(query ReadyQuery) ([]Bead, error) {
	reader, ok := ReadyBlockedByAbsentFor(v.backing)
	if !ok {
		return nil, nil
	}
	return reader.ReadyBlockedByAbsent(query)
}
