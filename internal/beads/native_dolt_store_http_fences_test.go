package beads

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/rollout/gate"
)

// A store the factory opens through the library-extension arm (an http
// `bd connect` scope opened in process) is marked as such: it offers no
// conditional (revision-fenced) writes, because a served backend may not
// honor them and a front end may report its refusal of a fenced mutation as
// an unknown outcome, and it promises no atomic Tx until a batch apply has
// succeeded on it, because the backend may not serve batch apply at all.

// openLibraryExtensionNativeForTest opens a NativeDoltStore over storage
// through the factory's library-extension arm, under mode.
func openLibraryExtensionNativeForTest(t *testing.T, storage *nativeDoltMemStorage, mode gate.Mode) *NativeDoltStore {
	t.Helper()
	t.Setenv(nativeForceFallbackEnv, "")
	scope := libraryBackendScopeFixture(t)
	native := newNativeDoltStoreForTest(storage)
	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot:         scope,
		Provider:          "bd",
		PreflightChecker:  preflightMustNotRun(t),
		ConditionalWrites: mode,
		OpenBdStore: func() (Store, error) {
			t.Fatal("OpenBdStore called for a library extension backend that opened natively")
			return nil, nil
		},
		OpenNativeStore: func() (Store, error) { return native, nil },
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity() error = %v", err)
	}
	if result.Store != native {
		t.Fatalf("Store = %T, want the native store", result.Store)
	}
	return native
}

func TestLibraryExtensionNativeStoreOffersNoConditionalWritesUnderAuto(t *testing.T) {
	native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)

	writer, diag, err := ResolveConditionalWriter(native)
	if err != nil {
		t.Fatalf("ResolveConditionalWriter() error = %v, want the auto degrade (no error)", err)
	}
	if writer != nil {
		t.Fatal("ResolveConditionalWriter() returned a writer for a library-extension store; revision fences must not be sent")
	}
	if diag == nil || !strings.Contains(diag.PreflightReason, libraryExtensionConditionalWritesReason) {
		t.Fatalf("diagnostic = %+v, want a degrade naming the withheld revision fences", diag)
	}
}

func TestLibraryExtensionNativeStoreRefusesConditionalWritesUnderRequire(t *testing.T) {
	native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Require)

	writer, _, err := ResolveConditionalWriter(native)
	var required *ConditionalWritesRequiredError
	if !errors.As(err, &required) {
		t.Fatalf("ResolveConditionalWriter() error = %v, want *ConditionalWritesRequiredError (fail closed)", err)
	}
	if writer != nil {
		t.Fatal("ResolveConditionalWriter() returned a writer under require for a library-extension store")
	}
}

// Control: the same store opened by any other route (here stamped directly, as
// a local Dolt open is) still offers conditional writes. The withholding is a
// property of the library-extension open, not of NativeDoltStore.
func TestNativeStoreOutsideTheLibraryExtensionArmStillOffersConditionalWrites(t *testing.T) {
	native := newNativeDoltStoreForTest(newNativeDoltMemStorage())
	if err := StampOpenedStore(native, "native", gate.Auto, false, nil, nil); err != nil {
		t.Fatalf("StampOpenedStore() error = %v", err)
	}
	writer, diag, err := ResolveConditionalWriter(native)
	if err != nil || writer == nil {
		t.Fatalf("ResolveConditionalWriter() = (%v, %+v, %v), want a writer for a local native store", writer, diag, err)
	}
	if !native.AtomicTx() {
		t.Fatal("AtomicTx() = false for a local native store, want true")
	}
}

// A library-extension store promises no atomic Tx until a batch apply has
// succeeded on it: a caller checking AtomicTx before its first Tx is never
// told a Tx is atomic that the store would then replay one write at a time.
func TestLibraryExtensionNativeStorePromisesAtomicTxOnlyAfterABatchApplySucceeds(t *testing.T) {
	native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)
	if native.AtomicTx() {
		t.Fatal("AtomicTx() = true on a fresh library-extension store, want false until a batch apply succeeds")
	}
	b := mustCreateForDegrade(t, native, "bead")
	assignee := "worker-1"
	if err := native.Update(b.ID, UpdateOpts{Assignee: &assignee}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !native.AtomicTx() {
		t.Fatal("AtomicTx() = false after a batch apply succeeded, want true")
	}
}

// On a library-extension store over a backend without batch apply, the first
// Tx was never promised atomic, so it is replayed one write at a time rather
// than failed.
func TestLibraryExtensionNativeStoreReplaysAnUnpromisedTx(t *testing.T) {
	storage := newCapabilityAbsentStorage(nativeCapBatchApply)
	native, _ := newDegradeTestStore(t, storage)
	native.markLibraryExtensionStore()
	a := mustCreateForDegrade(t, native, "a")
	if err := native.Tx("gc: test tx", func(tx Tx) error {
		return tx.Update(a.ID, UpdateOpts{Metadata: map[string]string{"k": "v"}})
	}); err != nil {
		t.Fatalf("Tx on an unpromised store = %v, want it replayed", err)
	}
	if got, _ := native.Get(a.ID); got.Metadata["k"] != "v" {
		t.Errorf("metadata k = %q, want v", got.Metadata["k"])
	}
}

// A caller that holds the store and calls a fenced verb directly, bypassing
// ResolveConditionalWriter, is refused too, before anything is sent: every
// revision-fenced verb, the metadata compare-and-set and the guarded batch.
func TestLibraryExtensionNativeStoreRefusesEveryFencedVerbDirectly(t *testing.T) {
	storage := newCapabilityAbsentStorage()
	var fenced int
	storage.beforeFencedUpdate = func() { fenced++ }
	native, _ := newDegradeTestStore(t, storage)
	native.markLibraryExtensionStore()
	b := mustCreateForDegrade(t, native, "bead")
	title := "renamed"

	checks := map[string]error{}
	checks["UpdateIfMatch"] = native.UpdateIfMatch(b.ID, b.Revision, UpdateOpts{Title: &title})
	checks["CloseIfMatch"] = native.CloseIfMatch(b.ID, b.Revision)
	checks["DeleteIfMatch"] = native.DeleteIfMatch(b.ID, b.Revision)
	_, checks["CloseWithMetadataIfMatch"] = native.CloseWithMetadataIfMatch(b.ID, b.Revision, map[string]string{"k": "v"})
	_, checks["CompareAndSetMetadataKey"] = native.CompareAndSetMetadataKey(b.ID, "owner", "", "a")
	for verb, err := range checks {
		if !errors.Is(err, ErrConditionalWriteUnsupported) || !strings.Contains(err.Error(), libraryExtensionConditionalWritesReason) {
			t.Errorf("%s = %v, want ErrConditionalWriteUnsupported naming the withheld fences", verb, err)
		}
	}
	if _, ok := native.GuardedBatcherHandle(); ok {
		t.Error("GuardedBatcherHandle offered on a library-extension store, want none")
	}
	if _, err := native.ApplyGuarded(context.Background(), GuardedBatch{}); !errors.Is(err, ErrGuardedBatchUnsupported) {
		t.Errorf("ApplyGuarded = %v, want ErrGuardedBatchUnsupported", err)
	}
	if fenced != 0 {
		t.Errorf("revision-fenced updates sent = %d, want 0", fenced)
	}
	got, err := native.Get(b.ID)
	if err != nil || got.Title != b.Title || got.Status != b.Status {
		t.Errorf("bead after refused verbs = %+v, %v; want it unchanged", got, err)
	}
}
