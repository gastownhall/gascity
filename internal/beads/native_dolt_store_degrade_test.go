package beads

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	beadslib "github.com/steveyegge/beads"
	"github.com/steveyegge/beads/issueops"
)

// errWireCapabilityAbsentForTest stands in for the wire's own
// capability-absent sentinel.
var errWireCapabilityAbsentForTest = errors.New("capability absent")

// wireCapabilityAbsent is the shape a served backend's client refuses an
// unadvertised operation in: a precise sentinel arm and a typed
// *beadslib.ErrUnsupported arm naming the missing capability token, raised
// before anything is dialed.
type wireCapabilityAbsent struct{ op, token string }

func (e *wireCapabilityAbsent) Error() string {
	return "bead server does not advertise capability " + e.token + ", which " + e.op + " requires"
}

func (e *wireCapabilityAbsent) Unwrap() []error {
	return []error{errWireCapabilityAbsentForTest, &beadslib.ErrUnsupported{Op: e.op, Backend: "http", Capability: e.token}}
}

// capabilityAbsentStorage models a served bead backend that implements the
// baseline operations but does not advertise some optional ones. Like the
// http client, it hands every role accessor back and refuses at the call, and
// it has no transaction to offer. dials counts each refused call, so a test
// can prove a latched operation is not attempted again.
type capabilityAbsentStorage struct {
	*nativeDoltMemStorage
	absent map[string]bool
	dials  map[string]int
	// beforeFencedUpdate, when set, runs just before a revision-fenced update
	// reaches the backing, to interleave a competing write.
	beforeFencedUpdate func()
	// failClose, when set, is refused by the lifecycle's close door, to fail a
	// replayed write part way through a transaction.
	failClose string
	// refuseFencedField makes the plain update door refuse a revision-fenced
	// update with a field refusal that names no capability token, the shape
	// of the client's inexpressible-member refusal.
	refuseFencedField bool
}

func newCapabilityAbsentStorage(tokens ...string) *capabilityAbsentStorage {
	s := &capabilityAbsentStorage{
		nativeDoltMemStorage: newNativeDoltMemStorage(),
		absent:               map[string]bool{},
		dials:                map[string]int{},
	}
	for _, token := range tokens {
		s.absent[token] = true
	}
	return s
}

func (s *capabilityAbsentStorage) refuse(op, token string) error {
	s.dials[token]++
	return &wireCapabilityAbsent{op: op, token: token}
}

func (s *capabilityAbsentStorage) RunInTransaction(context.Context, string, func(beadslib.Transaction) error) error {
	return &beadslib.ErrUnsupported{Op: "RunInTransaction", Backend: "http"}
}

func (s *capabilityAbsentStorage) BatchApplier() (issueops.BatchApplier, error) {
	inner, err := s.nativeDoltMemStorage.BatchApplier()
	if err != nil {
		return nil, err
	}
	return capabilityAbsentApplier{storage: s, inner: inner}, nil
}

type capabilityAbsentApplier struct {
	storage *capabilityAbsentStorage
	inner   issueops.BatchApplier
}

func (a capabilityAbsentApplier) ApplyBatch(ctx context.Context, req issueops.ApplyBatchRequest) (issueops.ApplyBatchResult, error) {
	if a.storage.absent[nativeCapBatchApply] {
		return issueops.ApplyBatchResult{}, a.storage.refuse("ApplyBatch", nativeCapBatchApply)
	}
	// Like the http client: a batch over the small-batch cap needs the
	// issues.batchApplyLarge behavior token.
	if len(req.Items) > capabilityAbsentSmallBatchCap && a.storage.absent[nativeCapBatchApplyLarge] {
		return issueops.ApplyBatchResult{}, a.storage.refuse("ApplyBatch", nativeCapBatchApplyLarge)
	}
	return a.inner.ApplyBatch(ctx, req)
}

// capabilityAbsentSmallBatchCap is the double's small-batch cap: the http
// client sends a larger batch only to a server advertising
// issues.batchApplyLarge.
const capabilityAbsentSmallBatchCap = 100

func (s *capabilityAbsentStorage) MetadataCAS() (issueops.MetadataCAS, error) {
	inner, err := s.nativeDoltMemStorage.MetadataCAS()
	if err != nil {
		return nil, err
	}
	return capabilityAbsentCAS{storage: s, inner: inner}, nil
}

type capabilityAbsentCAS struct {
	storage *capabilityAbsentStorage
	inner   issueops.MetadataCAS
}

func (c capabilityAbsentCAS) CompareAndSetKey(ctx context.Context, req issueops.CompareAndSetKeyRequest) (issueops.CompareAndSetKeyResult, error) {
	if c.storage.absent[nativeCapCASMetadata] {
		return issueops.CompareAndSetKeyResult{}, c.storage.refuse("CompareAndSetMetadataKey", nativeCapCASMetadata)
	}
	return c.inner.CompareAndSetKey(ctx, req)
}

func (s *capabilityAbsentStorage) Deleter() (issueops.Deleter, error) {
	inner, err := s.nativeDoltMemStorage.Deleter()
	if err != nil {
		return nil, err
	}
	return capabilityAbsentDeleter{storage: s, inner: inner}, nil
}

type capabilityAbsentDeleter struct {
	storage *capabilityAbsentStorage
	inner   issueops.Deleter
}

func (d capabilityAbsentDeleter) Delete(ctx context.Context, req issueops.DeleteRequest) (issueops.DeleteResult, error) {
	if d.storage.absent[nativeCapDeleteIssues] {
		return issueops.DeleteResult{}, d.storage.refuse("Delete", nativeCapDeleteIssues)
	}
	return d.inner.Delete(ctx, req)
}

func (s *capabilityAbsentStorage) IssueLifecycle() (issueops.Lifecycle, error) {
	inner, err := s.nativeDoltMemStorage.IssueLifecycle()
	if err != nil {
		return nil, err
	}
	return fencedUpdateLifecycle{Lifecycle: inner, storage: s}, nil
}

type fencedUpdateLifecycle struct {
	issueops.Lifecycle
	storage *capabilityAbsentStorage
}

func (l fencedUpdateLifecycle) Close(ctx context.Context, req issueops.CloseRequest) (issueops.CloseResult, error) {
	if req.IssueID != "" && req.IssueID == l.storage.failClose {
		return issueops.CloseResult{}, errors.New("injected close failure")
	}
	return l.Lifecycle.Close(ctx, req)
}

func (l fencedUpdateLifecycle) Update(ctx context.Context, req issueops.UpdateRequest) (issueops.UpdateResult, error) {
	if req.ExpectedVersion != nil {
		if hook := l.storage.beforeFencedUpdate; hook != nil {
			hook()
		}
		if l.storage.refuseFencedField {
			return issueops.UpdateResult{}, &beadslib.ErrUnsupported{Op: "IssueLifecycle.Update", Backend: "http"}
		}
	}
	return l.Lifecycle.Update(ctx, req)
}

// newDegradeTestStore returns a native store over storage, logging warnings
// into the returned buffer.
func newDegradeTestStore(t *testing.T, storage beadslib.Storage) (*NativeDoltStore, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	store := newNativeDoltStoreForTest(storage)
	store.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	return store, &logs
}

func degradeWarnings(logs *bytes.Buffer, token string) int {
	n := 0
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "does not serve an optional operation") && strings.Contains(line, "capability="+token) {
			n++
		}
	}
	return n
}

func mustCreateForDegrade(t *testing.T, store *NativeDoltStore, title string) Bead {
	t.Helper()
	b, err := store.Create(Bead{Type: "task", Status: "open", Title: title})
	if err != nil {
		t.Fatalf("Create %s: %v", title, err)
	}
	return b
}

// The hot write path: a claim or status edit over a server without
// issues.batchApply takes the plain update door instead of failing, warns
// once, and never builds the refused batch again.
func TestNativeDegradeAssigneeAndStatusUpdatesTakeThePlainDoor(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapBatchApply)
	store, logs := newDegradeTestStore(t, storage)
	first := mustCreateForDegrade(t, store, "first")
	second := mustCreateForDegrade(t, store, "second")

	if !store.AtomicTx() {
		t.Fatal("AtomicTx = false before any refusal, want true")
	}
	assignee := "worker-1"
	if err := store.Update(first.ID, UpdateOpts{Assignee: &assignee}); err != nil {
		t.Fatalf("Update assignee over a batchless server: %v", err)
	}
	status := "in_progress"
	if err := store.Update(second.ID, UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("Update status over a batchless server: %v", err)
	}

	if got, _ := store.Get(first.ID); got.Assignee != assignee {
		t.Errorf("first assignee = %q, want %q", got.Assignee, assignee)
	}
	if got, _ := store.Get(second.ID); got.Status != status {
		t.Errorf("second status = %q, want %q", got.Status, status)
	}
	if n := storage.dials[nativeCapBatchApply]; n != 1 {
		t.Errorf("batch requests dialed = %d, want 1: the first refusal latches the route", n)
	}
	if n := degradeWarnings(logs, nativeCapBatchApply); n != 1 {
		t.Errorf("degradation warnings = %d, want exactly 1\n%s", n, logs.String())
	}
	if store.AtomicTx() {
		t.Error("AtomicTx = true after issues.batchApply was refused, want false")
	}
}

// A refusal of one request FIELD names no capability token (or a different
// one); it is a fact about that request, not about the operation, and must
// neither latch the operation off nor be retried on another door.
func TestNativeDegradeFieldRefusalDoesNotLatch(t *testing.T) {
	storage := &fieldRefusingStorage{nativeDoltMemStorage: newNativeDoltMemStorage()}
	store, logs := newDegradeTestStore(t, storage)
	b := mustCreateForDegrade(t, store, "bead")

	assignee := "worker-1"
	err := store.Update(b.ID, UpdateOpts{Assignee: &assignee})
	var unsupported *beadslib.ErrUnsupported
	if !errors.As(err, &unsupported) {
		t.Fatalf("Update = %v, want the field refusal reported", err)
	}
	if got, _ := store.Get(b.ID); got.Assignee != "" {
		t.Errorf("assignee = %q, want the refused update not retried on the plain door", got.Assignee)
	}
	if !store.AtomicTx() {
		t.Error("AtomicTx = false after a field-level refusal, want true: nothing latched")
	}
	if logs.Len() != 0 {
		t.Errorf("a field-level refusal logged a degradation warning:\n%s", logs.String())
	}
}

type fieldRefusingStorage struct{ *nativeDoltMemStorage }

func (s *fieldRefusingStorage) BatchApplier() (issueops.BatchApplier, error) {
	return fieldRefusingApplier{}, nil
}

type fieldRefusingApplier struct{}

func (fieldRefusingApplier) ApplyBatch(context.Context, issueops.ApplyBatchRequest) (issueops.ApplyBatchResult, error) {
	return issueops.ApplyBatchResult{}, &beadslib.ErrUnsupported{Op: "ApplyPatch.SomeField", Backend: "http"}
}

// Store.Tx over a backend with neither a transaction nor the batch applier
// applies its writes one at a time, as BdStore.Tx does, instead of failing.
func TestNativeDegradeTxAppliesWritesOneAtATime(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapBatchApply)
	store, logs := newDegradeTestStore(t, storage)
	a := mustCreateForDegrade(t, store, "a")
	b := mustCreateForDegrade(t, store, "b")

	assignee := "worker-2"
	run := func() error {
		return store.Tx("gc: test tx", func(tx Tx) error {
			if err := tx.Update(a.ID, UpdateOpts{Assignee: &assignee, Metadata: map[string]string{"k": "v"}}); err != nil {
				return err
			}
			return tx.Close(b.ID)
		})
	}
	// This store promised an atomic Tx (a local store, AtomicTx true), so the
	// Tx that discovers the backend cannot apply a batch fails, writing
	// nothing, rather than being replayed one write at a time.
	if !store.AtomicTx() {
		t.Fatal("AtomicTx = false before anything was refused, want true")
	}
	if err := run(); !errors.Is(err, ErrTxNotAtomic) || !IsCapabilityRefusal(err, nativeCapBatchApply) {
		t.Fatalf("first Tx = %v, want ErrTxNotAtomic wrapping the issues.batchApply refusal", err)
	}
	if gotA, _ := store.Get(a.ID); gotA.Assignee != "" || gotA.Metadata["k"] != "" {
		t.Fatalf("a = assignee %q metadata %v, want nothing written by the refused Tx", gotA.Assignee, gotA.Metadata)
	}
	if store.AtomicTx() {
		t.Error("AtomicTx = true after the backend refused batch apply, want false")
	}

	// The retry was told the Tx is not atomic, so it is replayed one write at
	// a time, without building the refused batch again.
	if err := run(); err != nil {
		t.Fatalf("second Tx over a batchless server: %v", err)
	}
	gotA, _ := store.Get(a.ID)
	if gotA.Assignee != assignee || gotA.Metadata["k"] != "v" {
		t.Errorf("a = assignee %q metadata %v, want both writes applied", gotA.Assignee, gotA.Metadata)
	}
	if gotB, _ := store.Get(b.ID); gotB.Status != "closed" {
		t.Errorf("b status = %q, want closed", gotB.Status)
	}
	if n := storage.dials[nativeCapBatchApply]; n != 1 {
		t.Errorf("batch requests dialed = %d, want 1", n)
	}
	if n := degradeWarnings(logs, nativeCapBatchApply); n != 1 {
		t.Errorf("degradation warnings = %d, want 1", n)
	}
}

// A one-at-a-time Tx is not atomic, and says how far it got: a write that
// fails part way returns "applied i of n", and the writes before it stand.
func TestNativeDegradeTxOneAtATimeReportsHowFarItGot(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapBatchApply)
	store, _ := newDegradeTestStore(t, storage)
	store.markLibraryExtensionStore() // never promised atomic
	a := mustCreateForDegrade(t, store, "a")
	b := mustCreateForDegrade(t, store, "b")
	storage.failClose = b.ID

	err := store.Tx("gc: test tx", func(tx Tx) error {
		if err := tx.Update(a.ID, UpdateOpts{Metadata: map[string]string{"k": "v"}}); err != nil {
			return err
		}
		return tx.Close(b.ID)
	})
	if err == nil || !strings.Contains(err.Error(), "applied 1 of 2 writes one at a time") {
		t.Fatalf("Tx = %v, want an error naming 1 of 2 writes applied", err)
	}
	if got, _ := store.Get(a.ID); got.Metadata["k"] != "v" {
		t.Errorf("metadata k = %q, want the first write to stand", got.Metadata["k"])
	}
}

// A batch over the small-batch cap, on a server that serves batch apply but
// not issues.batchApplyLarge, is refused for its size. That latches nothing.
// A Tx promised atomic then fails; one that was not is replayed.
func TestNativeDegradeLargeTxReplaysOnlyWhenNotPromisedAtomic(t *testing.T) {
	largeTx := func(store *NativeDoltStore, ids []string) error {
		return store.Tx("gc: large tx", func(tx Tx) error {
			for _, id := range ids {
				if err := tx.Update(id, UpdateOpts{Metadata: map[string]string{"k": "v"}}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	seed := func(t *testing.T, store *NativeDoltStore) []string {
		t.Helper()
		var ids []string
		for i := 0; i <= capabilityAbsentSmallBatchCap; i++ {
			ids = append(ids, mustCreateForDegrade(t, store, "bead").ID)
		}
		return ids
	}

	t.Run("promised atomic", func(t *testing.T) {
		storage := newCapabilityAbsentStorage(nativeCapBatchApplyLarge)
		store, _ := newDegradeTestStore(t, storage)
		ids := seed(t, store)
		if err := largeTx(store, ids); !errors.Is(err, ErrTxNotAtomic) {
			t.Fatalf("large Tx = %v, want ErrTxNotAtomic", err)
		}
		if got, _ := store.Get(ids[0]); got.Metadata["k"] != "" {
			t.Errorf("metadata k = %q, want nothing written", got.Metadata["k"])
		}
		if store.capabilityDegraded(nativeCapBatchApply) {
			t.Error("issues.batchApply latched off by a size refusal, want it still served")
		}
	})

	t.Run("not promised atomic", func(t *testing.T) {
		storage := newCapabilityAbsentStorage(nativeCapBatchApplyLarge)
		store, _ := newDegradeTestStore(t, storage)
		store.markLibraryExtensionStore()
		ids := seed(t, store)
		if err := largeTx(store, ids); err != nil {
			t.Fatalf("large Tx on an unpromised store = %v, want it replayed", err)
		}
		if got, _ := store.Get(ids[len(ids)-1]); got.Metadata["k"] != "v" {
			t.Errorf("metadata k = %q, want every write applied", got.Metadata["k"])
		}
		if store.capabilityDegraded(nativeCapBatchApply) {
			t.Error("issues.batchApply latched off by a size refusal, want it still served")
		}
	})
}

// A reconnect installs a fresh client and handshake, so it forgets every
// latch, every recorded refusal and any batch apply the old handle served.
func TestNativeDegradeReconnectClearsTheLatches(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapBatchApply, nativeCapDeleteIssues)
	store, _ := newDegradeTestStore(t, storage)
	store.markLibraryExtensionStore()
	b := mustCreateForDegrade(t, store, "bead")
	assignee := "worker-9"
	if err := store.Update(b.ID, UpdateOpts{Assignee: &assignee}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	_ = store.Delete(b.ID)
	if !store.capabilityDegraded(nativeCapBatchApply) || !store.capabilityDegraded(nativeCapDeleteIssues) {
		t.Fatal("latches not set before the reconnect")
	}

	fresh := newNativeDoltMemStorage()
	store.reopen = func(context.Context) (beadslib.Storage, error) { return fresh, nil }
	store.mu.RLock()
	gen := store.generation
	store.mu.RUnlock()
	if err := store.reconnect(context.Background(), gen); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	for _, token := range []string{nativeCapBatchApply, nativeCapDeleteIssues} {
		if store.capabilityDegraded(token) {
			t.Errorf("%s still latched after a reconnect", token)
		}
		if _, ok := store.degraded.refusals.Load(token); ok {
			t.Errorf("%s refusal still recorded after a reconnect", token)
		}
	}
	if store.AtomicTx() {
		t.Error("AtomicTx = true right after a reconnect of a library-extension store, want false until a batch apply succeeds")
	}
}

// CloseAll already fell back per bead; it now also latches, so a sweep does
// not re-dial the refused batch on every call.
func TestNativeDegradeCloseAllLatches(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapBatchApply)
	store, _ := newDegradeTestStore(t, storage)
	ids := []string{mustCreateForDegrade(t, store, "a").ID, mustCreateForDegrade(t, store, "b").ID}
	more := []string{mustCreateForDegrade(t, store, "c").ID}

	if closed, err := store.CloseAll(ids, nil); err != nil || closed != 2 {
		t.Fatalf("CloseAll = %d, %v; want 2, nil", closed, err)
	}
	if closed, err := store.CloseAll(more, nil); err != nil || closed != 1 {
		t.Fatalf("second CloseAll = %d, %v; want 1, nil", closed, err)
	}
	if n := storage.dials[nativeCapBatchApply]; n != 1 {
		t.Errorf("batch requests dialed = %d, want 1", n)
	}
}

// Graph apply has no atomic composition over the remaining operations, so it
// refuses with ErrGraphApplyUnsupported, having written nothing; molecule
// instantiation takes that as its cue to create bead by bead. It is the one
// batch-apply caller that does not latch: every plan asks the client again
// (whose refusal of an unadvertised token is local, before anything is
// dialed), so graph apply keeps the semantics nativeGraphApplyError gives it,
// even after another operation latched issues.batchApply off.
func TestNativeDegradeGraphApplyRefusesByName(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapBatchApply)
	store, _ := newDegradeTestStore(t, storage)
	plan := &GraphApplyPlan{Nodes: []GraphApplyNode{{Key: "a", Title: "a"}, {Key: "b", Title: "b"}}}

	b := mustCreateForDegrade(t, store, "latch")
	assignee := "worker-1"
	if err := store.Update(b.ID, UpdateOpts{Assignee: &assignee}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !store.capabilityDegraded(nativeCapBatchApply) {
		t.Fatal("issues.batchApply is not latched after a refused assignee edit")
	}
	for i := 0; i < 2; i++ {
		_, err := store.ApplyGraphPlan(context.Background(), plan)
		if !errors.Is(err, ErrGraphApplyUnsupported) {
			t.Fatalf("ApplyGraphPlan call %d = %v, want ErrGraphApplyUnsupported", i+1, err)
		}
	}
	// One refusal from the latched Update, then one per graph apply.
	if n := storage.dials[nativeCapBatchApply]; n != 3 {
		t.Errorf("batch requests dialed = %d, want 3 (graph apply does not latch)", n)
	}
	listed, err := store.List(ListQuery{AllowScan: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != 1 {
		t.Errorf("a refused graph apply left %d beads beside the latch bead, want none", len(listed)-1)
	}
}

// Guarded batches are all-or-nothing by contract, so they have no fallback:
// they refuse by name, and the handle stops being offered once latched.
func TestNativeDegradeGuardedBatchRefusesByName(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapBatchApply)
	store, _ := newDegradeTestStore(t, storage)
	batch := GuardedBatch{Items: []GuardedItem{{Create: &Bead{ID: "gc-new", Title: "new"}}}}

	if _, ok := store.GuardedBatcherHandle(); !ok {
		t.Fatal("GuardedBatcherHandle = false before any refusal, want true")
	}
	if _, err := store.ApplyGuarded(context.Background(), batch); !errors.Is(err, ErrGuardedBatchUnsupported) {
		t.Fatalf("ApplyGuarded = %v, want ErrGuardedBatchUnsupported", err)
	}
	if _, ok := store.GuardedBatcherHandle(); ok {
		t.Error("GuardedBatcherHandle = true after issues.batchApply was refused, want false")
	}
	if _, err := store.ApplyGuarded(context.Background(), batch); !errors.Is(err, ErrGuardedBatchUnsupported) {
		t.Fatalf("second ApplyGuarded = %v, want ErrGuardedBatchUnsupported", err)
	}
	if n := storage.dials[nativeCapBatchApply]; n != 1 {
		t.Errorf("batch requests dialed = %d, want 1", n)
	}
}

// A conditional assignee/status edit is a fenced write the plain door can
// carry only without its waiver; it refuses by name rather than retrying
// unfenced or unwaived.
func TestNativeDegradeConditionalAssigneeEditRefusesByName(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapBatchApply)
	store, logs := newDegradeTestStore(t, storage)
	b := mustCreateForDegrade(t, store, "bead")
	current, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	assignee := "worker-3"
	err = store.UpdateIfMatch(b.ID, current.Revision, UpdateOpts{Assignee: &assignee})
	if !errors.Is(err, ErrConditionalWriteUnsupported) {
		t.Fatalf("UpdateIfMatch = %v, want ErrConditionalWriteUnsupported", err)
	}
	if got, _ := store.Get(b.ID); got.Assignee != "" {
		t.Errorf("assignee = %q, want nothing written", got.Assignee)
	}
	if n := degradeWarnings(logs, nativeCapBatchApply); n != 1 {
		t.Errorf("degradation warnings = %d, want 1", n)
	}
}

// CompareAndSetMetadataKey over a server without issues.casMetadata refuses by
// name and writes nothing. It sends no revision-fenced emulation: a backend
// without the role may not honor revision fences either, and a front end may
// report the refusal of a fenced write as an unknown outcome. Once latched it
// does not dial again.
func TestNativeDegradeCompareAndSetRefusesByName(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapCASMetadata)
	var fencedUpdates int
	storage.beforeFencedUpdate = func() { fencedUpdates++ }
	store, logs := newDegradeTestStore(t, storage)
	b := mustCreateForDegrade(t, store, "bead")

	for i := 0; i < 2; i++ {
		swapped, err := store.CompareAndSetMetadataKey(b.ID, "owner", "", "a")
		if swapped || !errors.Is(err, ErrConditionalWriteUnsupported) {
			t.Fatalf("CAS call %d = %v, %v; want false, ErrConditionalWriteUnsupported", i+1, swapped, err)
		}
		if !IsCapabilityRefusal(err, nativeCapCASMetadata) {
			t.Fatalf("CAS call %d = %v, want it classified as an issues.casMetadata capability refusal", i+1, err)
		}
	}
	if got, _ := store.Get(b.ID); got.Metadata["owner"] != "" {
		t.Errorf("owner = %q, want nothing written", got.Metadata["owner"])
	}
	if fencedUpdates != 0 {
		t.Errorf("revision-fenced updates sent = %d, want 0 (no emulation)", fencedUpdates)
	}
	if n := storage.dials[nativeCapCASMetadata]; n != 1 {
		t.Errorf("CAS requests dialed = %d, want 1", n)
	}
	if n := degradeWarnings(logs, nativeCapCASMetadata); n != 1 {
		t.Errorf("degradation warnings = %d, want 1", n)
	}
}

// Delete has no fallback: no composition of other operations removes a row.
// It refuses by name, deletes nothing, and does not dial again once latched.
func TestNativeDegradeDeleteRefusesByName(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapDeleteIssues)
	store, logs := newDegradeTestStore(t, storage)
	b := mustCreateForDegrade(t, store, "bead")

	for i := 0; i < 2; i++ {
		err := store.Delete(b.ID)
		if !errors.Is(err, ErrDeleteUnsupported) {
			t.Fatalf("Delete call %d = %v, want ErrDeleteUnsupported", i+1, err)
		}
		// The latched call (i == 1) must still read as the capability's own
		// refusal: molecule instantiation's rollback stops deleting on
		// IsCapabilityRefusal(err, "issues.delete").
		if !IsCapabilityRefusal(err, nativeCapDeleteIssues) {
			t.Fatalf("Delete call %d = %v, want it classified as an issues.delete capability refusal", i+1, err)
		}
	}
	if err := store.DeleteBatch([]string{b.ID}); !errors.Is(err, ErrDeleteUnsupported) || !IsCapabilityRefusal(err, nativeCapDeleteIssues) {
		t.Fatalf("DeleteBatch = %v, want ErrDeleteUnsupported classified as an issues.delete capability refusal", err)
	}
	if _, err := store.Get(b.ID); err != nil {
		t.Errorf("Get after refused deletes: %v, want the bead kept", err)
	}
	if n := storage.dials[nativeCapDeleteIssues]; n != 1 {
		t.Errorf("delete requests dialed = %d, want 1", n)
	}
	if n := degradeWarnings(logs, nativeCapDeleteIssues); n != 1 {
		t.Errorf("degradation warnings = %d, want 1", n)
	}
}

// One missing operation degrades only itself: with deletes and CAS absent,
// assignee edits still take the batch door.
func TestNativeDegradeIsPerOperation(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapDeleteIssues, nativeCapCASMetadata)
	store, _ := newDegradeTestStore(t, storage)
	b := mustCreateForDegrade(t, store, "bead")
	_ = store.Delete(b.ID)
	_, _ = store.CompareAndSetMetadataKey(b.ID, "k", "", "v")

	assignee := "worker-4"
	if err := store.Update(b.ID, UpdateOpts{Assignee: &assignee}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !store.AtomicTx() {
		t.Error("AtomicTx = false, want true: issues.batchApply is still served")
	}
	if _, ok := store.GuardedBatcherHandle(); !ok {
		t.Error("GuardedBatcherHandle = false, want true: issues.batchApply is still served")
	}
	if storage.dials[nativeCapBatchApply] != 0 {
		t.Errorf("batch refusals = %d, want 0", storage.dials[nativeCapBatchApply])
	}
}

// A refusal of a request field that names no capability token is not the
// conditional-write veto: callers read ErrConditionalWriteUnsupported as "this
// store has no compare-and-set", so the field refusal keeps its own error.
func TestNativeConditionalFieldRefusalIsNotTheVeto(t *testing.T) {
	storage := newCapabilityAbsentStorage()
	storage.refuseFencedField = true
	store, _ := newDegradeTestStore(t, storage)
	b := mustCreateForDegrade(t, store, "bead")
	title := "renamed"
	err := store.UpdateIfMatch(b.ID, b.Revision, UpdateOpts{Title: &title})
	if err == nil {
		t.Fatal("UpdateIfMatch over a field refusal = nil, want the refusal")
	}
	if errors.Is(err, ErrConditionalWriteUnsupported) {
		t.Fatalf("UpdateIfMatch = %v, want the field refusal, not ErrConditionalWriteUnsupported", err)
	}
	var unsupported *beadslib.ErrUnsupported
	if !errors.As(err, &unsupported) {
		t.Fatalf("UpdateIfMatch = %v, want the field refusal kept in the chain", err)
	}
	if store.capabilityDegraded(nativeCapBatchApply) || store.capabilityDegraded(nativeCapDeleteIssues) {
		t.Error("a field refusal latched an operation off")
	}
}

// Every batch apply the backend accepts marks a library-extension store as
// serving batch apply, so AtomicTx turns true: a Tx, a CloseAll chunk and a
// graph apply each mark it, as an assignee edit does. A reconnect forgets it.
func TestLibraryExtensionStoreMarksEveryServedBatchApply(t *testing.T) {
	fresh := func(t *testing.T) *NativeDoltStore {
		t.Helper()
		store, _ := newDegradeTestStore(t, newCapabilityAbsentStorage())
		store.markLibraryExtensionStore()
		if store.AtomicTx() {
			t.Fatal("AtomicTx = true on a fresh library-extension store")
		}
		return store
	}

	t.Run("Tx", func(t *testing.T) {
		store := fresh(t)
		a := mustCreateForDegrade(t, store, "a")
		// The first Tx is not promised atomic, so it is applied as a batch the
		// server serves, and that batch is what makes the promise.
		if err := store.Tx("gc: test tx", func(tx Tx) error {
			return tx.Update(a.ID, UpdateOpts{Metadata: map[string]string{"k": "v"}})
		}); err != nil {
			t.Fatalf("Tx: %v", err)
		}
		if !store.AtomicTx() {
			t.Error("AtomicTx = false after a served batch Tx, want true")
		}
	})

	t.Run("CloseAll", func(t *testing.T) {
		store := fresh(t)
		ids := []string{mustCreateForDegrade(t, store, "a").ID, mustCreateForDegrade(t, store, "b").ID}
		if _, err := store.CloseAll(ids, nil); err != nil {
			t.Fatalf("CloseAll: %v", err)
		}
		if !store.AtomicTx() {
			t.Error("AtomicTx = false after a served CloseAll batch, want true")
		}
	})

	t.Run("graph apply", func(t *testing.T) {
		store := fresh(t)
		plan := &GraphApplyPlan{Nodes: []GraphApplyNode{{Key: "a", Title: "a"}, {Key: "b", Title: "b"}}}
		if _, err := store.ApplyGraphPlan(context.Background(), plan); err != nil {
			t.Fatalf("ApplyGraphPlan: %v", err)
		}
		if !store.AtomicTx() {
			t.Error("AtomicTx = false after a served graph apply, want true")
		}
	})

	t.Run("reconnect forgets it", func(t *testing.T) {
		store := fresh(t)
		b := mustCreateForDegrade(t, store, "bead")
		assignee := "worker-1"
		if err := store.Update(b.ID, UpdateOpts{Assignee: &assignee}); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if !store.AtomicTx() {
			t.Fatal("AtomicTx = false after a served batch apply")
		}
		store.reopen = func(context.Context) (beadslib.Storage, error) { return newNativeDoltMemStorage(), nil }
		store.mu.RLock()
		gen := store.generation
		store.mu.RUnlock()
		if err := store.reconnect(context.Background(), gen); err != nil {
			t.Fatalf("reconnect: %v", err)
		}
		if store.AtomicTx() {
			t.Error("AtomicTx = true right after a reconnect, want false until the fresh handle serves a batch apply")
		}
	})
}
