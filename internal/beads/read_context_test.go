package beads

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	beadslib "github.com/steveyegge/beads"
)

// readContextPrompt bounds how long a read bound to an ended context may take
// to return. The reads under test block until their context ends, so anything
// near this is a read that ignored its caller.
const readContextPrompt = 5 * time.Second

// blockingReads is a storage spy whose every read blocks until the context the
// store hands it ends, and records that it saw the end.
type blockingReads struct {
	entered chan struct{}
	ended   atomic.Int64
	once    sync.Once
}

// awaitRead receives from ch, failing the test if nothing arrives within
// readContextPrompt: a read that ignores its context fails rather than hangs.
func awaitRead[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(readContextPrompt):
		t.Fatalf("%s did not happen within %s", what, readContextPrompt)
		var zero T
		return zero
	}
}

func newBlockingReads() *blockingReads {
	return &blockingReads{entered: make(chan struct{})}
}

func (b *blockingReads) block(ctx context.Context) error {
	b.once.Do(func() { close(b.entered) })
	<-ctx.Done()
	b.ended.Add(1)
	return ctx.Err()
}

func (b *blockingReads) storage() *nativeDoltStorageSpy {
	return &nativeDoltStorageSpy{
		getReadyWork: func(ctx context.Context, _ beadslib.WorkFilter) ([]*beadslib.Issue, error) {
			return nil, b.block(ctx)
		},
		searchIssues: func(ctx context.Context, _ string, _ beadslib.IssueFilter) ([]*beadslib.Issue, error) {
			return nil, b.block(ctx)
		},
		getIssue: func(ctx context.Context, _ string) (*beadslib.Issue, error) {
			return nil, b.block(ctx)
		},
		getDependenciesWithMetadata: func(ctx context.Context, _ string) ([]*beadslib.IssueWithDependencyMetadata, error) {
			return nil, b.block(ctx)
		},
	}
}

// boundNativeReads is every live read a bound native view serves, as a ready
// read over the controller reaches it.
var boundNativeReads = []struct {
	name string
	read func(Store) error
}{
	{"Ready", func(s Store) error { _, err := s.Ready(); return err }},
	{"ReadyOrdered", func(s Store) error {
		_, _, err := s.(OrderedReadyReader).ReadyOrdered(ReadyQuery{Limit: 5}, ReadyOrderCanonical)
		return err
	}},
	{"List", func(s Store) error { _, err := s.List(ListQuery{AllowScan: true}); return err }},
	{"Get", func(s Store) error { _, err := s.Get("gc-1"); return err }},
	{"DepList", func(s Store) error { _, err := s.DepList("gc-1", "down"); return err }},
	{"DepListBatch", func(s Store) error {
		_, err := s.(DependencyBatchLister).DepListBatch([]string{"gc-1", "gc-2"})
		return err
	}},
	{"GetExactBatch", func(s Store) error {
		_, _, err := s.(ExactBatchGetter).GetExactBatch([]string{"gc-1", "gc-2"})
		return err
	}},
}

// TestNativeContextReadsEndWithTheirCaller pins the binding: each live read of
// a native store bound to a context runs under it, so the read in flight —
// the storage call itself, not just the next one — ends when its caller does,
// and returns the caller's context error promptly.
func TestNativeContextReadsEndWithTheirCaller(t *testing.T) {
	for _, tc := range boundNativeReads {
		t.Run(tc.name, func(t *testing.T) {
			spy := newBlockingReads()
			store := newNativeDoltStoreForTest(spy.storage())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			bound, ok := BindReadContext(ctx, store)
			if !ok {
				t.Fatal("a native store must bind to a caller's context")
			}
			done := make(chan error, 1)
			go func() { done <- tc.read(bound) }()
			select {
			case <-spy.entered:
			case err := <-done:
				t.Fatalf("%s answered (err %v) without reaching the storage", tc.name, err)
			case <-time.After(readContextPrompt):
				t.Fatalf("%s never reached the storage", tc.name)
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("%s after its caller ended = %v, want context.Canceled", tc.name, err)
				}
			case <-time.After(readContextPrompt):
				t.Fatalf("%s kept reading after its caller ended; the read in flight must observe the caller's context", tc.name)
			}
			if spy.ended.Load() == 0 {
				t.Fatalf("%s returned, but the storage call never saw its context end", tc.name)
			}
		})
	}
}

// TestNativeContextReadsStartNothingOnceTheirCallerEnded pins the other half:
// a bound read asked after its caller ended reaches no storage at all.
func TestNativeContextReadsStartNothingOnceTheirCallerEnded(t *testing.T) {
	var calls atomic.Int64
	spy := &nativeDoltStorageSpy{
		getReadyWork: func(context.Context, beadslib.WorkFilter) ([]*beadslib.Issue, error) {
			calls.Add(1)
			return nil, nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	bound, ok := BindReadContext(ctx, newNativeDoltStoreForTest(spy))
	if !ok {
		t.Fatal("BindReadContext refused a native store")
	}
	if _, err := bound.Ready(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Ready on an ended context = %v, want context.Canceled", err)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("the storage was read %d time(s) for a caller that had already ended", n)
	}
}

// TestNativeContextReadsLeaveTheStoreUnbound pins the long-lived readers: the
// store a view was bound from keeps reading under the read budget alone. A
// read of the store itself, concurrent with a bound read whose caller ends, is
// not canceled by it and answers.
func TestNativeContextReadsLeaveTheStoreUnbound(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	var unboundCtx context.Context
	entered := make(chan struct{})
	var enteredOnce sync.Once
	spy := &nativeDoltStorageSpy{
		getReadyWork: func(ctx context.Context, filter beadslib.WorkFilter) ([]*beadslib.Issue, error) {
			if filter.Assignee != nil && *filter.Assignee == "bound" {
				enteredOnce.Do(func() { close(entered) })
				<-ctx.Done()
				return nil, ctx.Err()
			}
			mu.Lock()
			unboundCtx = ctx
			mu.Unlock()
			<-release
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return []*beadslib.Issue{{ID: "gc-1", Title: "ready", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask}}, nil
		},
	}
	store := newNativeDoltStoreForTest(spy)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bound, _ := BindReadContext(ctx, store)

	boundDone := make(chan error, 1)
	go func() {
		_, err := bound.Ready(ReadyQuery{Assignee: "bound"})
		boundDone <- err
	}()
	type answer struct {
		rows []Bead
		err  error
	}
	ownDone := make(chan answer, 1)
	go func() {
		rows, err := store.Ready()
		ownDone <- answer{rows, err}
	}()
	awaitRead(t, entered, "the bound read reaching the storage")
	cancel()
	if err := awaitRead(t, boundDone, "the bound read"); !errors.Is(err, context.Canceled) {
		t.Fatalf("bound Ready = %v, want context.Canceled", err)
	}
	close(release)
	got := awaitRead(t, ownDone, "the store's own read")
	if got.err != nil || len(got.rows) != 1 {
		t.Fatalf("the store's own Ready = %v, %v; a caller ending its bound view must not touch the store's readers", got.rows, got.err)
	}
	mu.Lock()
	defer mu.Unlock()
	if _, has := unboundCtx.Deadline(); !has {
		t.Fatal("the store's own read ran without the read budget's deadline")
	}
}

// TestNativeContextReadsEndingIsNotAStoreFailure pins the classification: a
// bound read whose caller ended reports the caller's context error and
// nothing else. On the proxied lane the read loop reports a context that ended
// as a budget_exhausted verdict, which stands the native leaf down; a caller
// hanging up must never do that. The store's own read, whose budget really
// ran out, still carries the verdict.
func TestNativeContextReadsEndingIsNotAStoreFailure(t *testing.T) {
	spy := newBlockingReads()
	store := newNativeDoltStoreForTest(spy.storage())
	store.proxiedReadVerdicts = true
	ctx, cancel := context.WithCancel(context.Background())
	bound, _ := BindReadContext(ctx, store)
	done := make(chan error, 1)
	go func() {
		_, err := bound.Ready()
		done <- err
	}()
	awaitRead(t, spy.entered, "the bound read reaching the storage")
	cancel()
	err := awaitRead(t, done, "the bound read")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("bound Ready = %v, want context.Canceled", err)
	}
	if verdict, ok := ProxiedVerdictOf(err); ok {
		t.Fatalf("a read its caller ended carries the verdict %q; it would stand the native leaf down", verdict.Verdict)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a read its caller ended reports a spent budget: %v", err)
	}

	// The control: the same store's own read, out of budget, is a verdict.
	store.readRetryBudgetOverride = 20 * time.Millisecond
	_, ownErr := store.Ready()
	if _, ok := ProxiedVerdictOf(ownErr); !ok {
		t.Fatalf("the store's own read past its budget = %v, want the budget_exhausted verdict it always carried", ownErr)
	}
}

// TestNativeContextReadsEndingSharesNothingWithAnotherReader pins the one
// thing readers share, the reconnect gate. A bound read that ends while it
// holds the gate, mid-reopen, releases it with nothing installed; a reader of
// the store itself waiting on the gate then reconnects for itself and answers.
func TestNativeContextReadsEndingSharesNothingWithAnotherReader(t *testing.T) {
	var deadReads atomic.Int64
	secondDeadRead := make(chan struct{})
	dead := &nativeDoltStorageSpy{
		getReadyWork: func(context.Context, beadslib.WorkFilter) ([]*beadslib.Issue, error) {
			if deadReads.Add(1) == 2 {
				close(secondDeadRead)
			}
			return nil, errors.New("begin read tx: dial tcp 127.0.0.1:1: i/o timeout")
		},
	}
	healthy := &nativeDoltStorageSpy{
		getReadyWork: func(context.Context, beadslib.WorkFilter) ([]*beadslib.Issue, error) {
			return []*beadslib.Issue{{ID: "gc-1", Title: "ready", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask}}, nil
		},
	}
	store := newNativeDoltStoreForTest(dead)
	firstReopen := make(chan struct{})
	var reopens atomic.Int64
	store.reopen = func(ctx context.Context) (beadslib.Storage, error) {
		if reopens.Add(1) == 1 {
			close(firstReopen)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return healthy, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bound, _ := BindReadContext(ctx, store)
	boundDone := make(chan error, 1)
	go func() {
		_, err := bound.Ready()
		boundDone <- err
	}()
	awaitRead(t, firstReopen, "the bound read's reconnect")

	type answer struct {
		rows []Bead
		err  error
	}
	ownDone := make(chan answer, 1)
	go func() {
		rows, err := store.Ready()
		ownDone <- answer{rows, err}
	}()
	// The store's own read has failed on the dead handle and is on its way to
	// the gate the bound read holds.
	awaitRead(t, secondDeadRead, "the store's own read on the dead handle")
	cancel()
	select {
	case err := <-boundDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("bound Ready = %v, want context.Canceled", err)
		}
	case <-time.After(readContextPrompt):
		t.Fatal("the bound read never returned after its caller ended mid-reconnect")
	}
	select {
	case got := <-ownDone:
		if got.err != nil || len(got.rows) != 1 {
			t.Fatalf("the waiting reader's Ready = %v, %v; it must reconnect for itself and answer", got.rows, got.err)
		}
	case <-time.After(readContextPrompt):
		t.Fatal("the waiting reader never answered after the bound read ended holding the gate")
	}
}

// TestCachingContextReadsBindTheBackingAndLeaveTheCache pins the cache layer:
// a cache over a native store binds its live handle, its bounded ready read
// and its batched dependency read to the caller's context, and a bound read
// that ends leaves the cache — its state and its problem log — as it was.
func TestCachingContextReadsBindTheBackingAndLeaveTheCache(t *testing.T) {
	reads := map[string]func(Store) error{
		"Live.Ready": func(s Store) error { _, err := LiveFor(s).Ready(); return err },
		"Live.List":  func(s Store) error { _, err := LiveFor(s).List(ListQuery{AllowScan: true}); return err },
		"Live.Get":   func(s Store) error { _, err := LiveFor(s).Get("gc-1"); return err },
		"GetMany":    func(s Store) error { _, err := GetMany(s, []string{"gc-1", "gc-2"}); return err },
		"ReadyOrdered": func(s Store) error {
			_, _, err := ReadyOrdered(s, ReadyQuery{Limit: 5}, ReadyOrderCanonical)
			return err
		},
		"DepListBatch": func(s Store) error {
			batch, ok := DepListBatchFor(s)
			if !ok {
				return errors.New("no batched dependency read")
			}
			_, err := batch.DepListBatch([]string{"gc-1"})
			return err
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			spy := newBlockingReads()
			cache := NewCachingStoreForTest(newNativeDoltStoreForTest(spy.storage()), nil)
			before := cache.Stats()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			bound, ok := BindReadContext(ctx, cache)
			if !ok {
				t.Fatal("a cache over a native store must bind to a caller's context")
			}
			done := make(chan error, 1)
			go func() { done <- read(bound) }()
			select {
			case <-spy.entered:
			case err := <-done:
				t.Fatalf("%s answered (err %v) without reaching the backing storage", name, err)
			case <-time.After(readContextPrompt):
				t.Fatalf("%s never reached the backing storage", name)
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("%s after its caller ended = %v, want context.Canceled", name, err)
				}
			case <-time.After(readContextPrompt):
				t.Fatalf("%s kept reading after its caller ended", name)
			}
			after := cache.Stats()
			if after.State != before.State || after.TotalBeads != before.TotalBeads || after.TotalDeps != before.TotalDeps ||
				after.ProblemCount != before.ProblemCount || after.LastProblem != before.LastProblem || after.SyncFailures != before.SyncFailures {
				t.Fatalf("a bound read that ended changed the cache: before %+v, after %+v", before, after)
			}
		})
	}
}

// TestBindReadContextRefusesWhatCannotBeBound pins the fallback: a store with
// nothing to bind, and a cache over one, answer false and are read as held.
func TestBindReadContextRefusesWhatCannotBeBound(t *testing.T) {
	ctx := context.Background()
	mem := NewMemStore()
	if _, ok := BindReadContext(ctx, mem); ok {
		t.Fatal("a MemStore has no read to bind, and must answer false")
	}
	if _, ok := BindReadContext(ctx, NewCachingStoreForTest(mem, nil)); ok {
		t.Fatal("a cache over an unbindable store must answer false")
	}
	if _, ok := BindReadContext(ctx, nil); ok {
		t.Fatal("no store must answer false")
	}
}

// requestKey tags a request's context, so a storage call can tell whose
// context it was handed: a context the read chain derives keeps the tag.
type requestKey struct{}

// readCall is what a storage call saw of the context it was handed, at the
// moment it was handed it.
type readCall struct {
	request     any
	ended       bool
	hasDeadline bool
}

// answeringReadyStorage is a storage whose ready read answers one row unless
// the context it is handed has ended, and records what it saw of every one.
type answeringReadyStorage struct {
	mu    sync.Mutex
	calls []readCall
}

func (a *answeringReadyStorage) storage() *nativeDoltStorageSpy {
	return &nativeDoltStorageSpy{
		getReadyWork: func(ctx context.Context, _ beadslib.WorkFilter) ([]*beadslib.Issue, error) {
			_, hasDeadline := ctx.Deadline()
			a.mu.Lock()
			a.calls = append(a.calls, readCall{request: ctx.Value(requestKey{}), ended: ctx.Err() != nil, hasDeadline: hasDeadline})
			a.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return []*beadslib.Issue{{ID: "gc-1", Title: "ready", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask}}, nil
		},
	}
}

func (a *answeringReadyStorage) last(t *testing.T) readCall {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.calls) == 0 {
		t.Fatal("the storage was never read")
	}
	return a.calls[len(a.calls)-1]
}

// TestReadContextViewsLiveNoLongerThanTheirRequest pins request scope: a view
// is built per request and kept by nothing. After a bound request ended, the
// store's own reads, and a cache's, run under their own context and answer,
// and a later request's view reads under that request's context, not the
// ended one's.
func TestReadContextViewsLiveNoLongerThanTheirRequest(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(Store) Store
	}{
		{"native", func(s Store) Store { return s }},
		{"cache over native", func(s Store) Store { return NewCachingStoreForTest(s, nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spy := &answeringReadyStorage{}
			store := tc.build(newNativeDoltStoreForTest(spy.storage()))
			first, cancelFirst := context.WithCancel(context.WithValue(context.Background(), requestKey{}, "first"))
			view, ok := BindReadContext(first, store)
			if !ok {
				t.Fatalf("%T did not bind", store)
			}
			cancelFirst()
			if _, err := LiveFor(view).Ready(); !errors.Is(err, context.Canceled) {
				t.Fatalf("the ended request's view read = %v, want context.Canceled", err)
			}

			if rows, err := LiveFor(store).Ready(); err != nil || len(rows) != 1 {
				t.Fatalf("the store's own live read after a request ended = %v, %v", rows, err)
			}
			if own := spy.last(t); own.request != nil || own.ended || !own.hasDeadline {
				t.Fatalf("the store's own read after a request ended saw %+v; want its own live context under the read budget", own)
			}

			second, cancelSecond := context.WithCancel(context.WithValue(context.Background(), requestKey{}, "second"))
			defer cancelSecond()
			later, ok := BindReadContext(second, store)
			if !ok {
				t.Fatalf("%T did not bind for a later request", store)
			}
			if rows, err := LiveFor(later).Ready(); err != nil || len(rows) != 1 {
				t.Fatalf("a later request's view read = %v, %v; a view must not outlive its request", rows, err)
			}
			if got := spy.last(t); got.request != "second" || got.ended {
				t.Fatalf("a later request's read saw %+v; want that request's live context", got)
			}
		})
	}
}

// TestReadContextViewsWriteThroughTheStore pins the embedding: a view reads
// only; every write through it is the store's own, latch, cache and all. A
// read-only native handle refuses a write through its view exactly as it
// refuses its own, and a write through a cache's view is the cache's write,
// held by the cache and by its backing store.
func TestReadContextViewsWriteThroughTheStore(t *testing.T) {
	ctx := context.Background()

	readOnly := newNativeDoltStoreForTest(newNativeDoltMemStorage(), WithProxiedReadOnly())
	view, _ := BindReadContext(ctx, readOnly)
	_, ownErr := readOnly.Create(Bead{Title: "own", Type: "task"})
	_, viewErr := view.Create(Bead{Title: "through the view", Type: "task"})
	if ownErr == nil || viewErr == nil || ownErr.Error() != viewErr.Error() {
		t.Fatalf("read-only handle: own Create = %v, view Create = %v; the view must take the store's latch", ownErr, viewErr)
	}

	backing := newNativeDoltStoreForTest(newNativeDoltMemStorage())
	cache := NewCachingStoreForTest(backing, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	cacheView, _ := BindReadContext(ctx, cache)
	created, err := cacheView.Create(Bead{Title: "through the cache view", Type: "task"})
	if err != nil {
		t.Fatalf("Create through the cache view: %v", err)
	}
	if _, err := backing.Get(created.ID); err != nil {
		t.Fatalf("the backing store does not hold a bead written through the cache view: %v", err)
	}
	if _, err := cache.cachedGetOnly(created.ID); err != nil {
		t.Fatalf("the cache did not absorb a write made through its view: %v", err)
	}
}
