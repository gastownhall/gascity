package beads

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/rollout/gate"
)

// gc 1.6 sends no revision-fenced write to an http (`bd connect`) store it
// opens in process. A Beads Cloud cell refuses the fence (501 "BDP revisions
// are opaque"), and the Beads Cloud gateway does not forward that 501: it
// answers a refused fenced mutation with 502 outcome_unknown, so the write
// would come back "maybe committed". The factory therefore withholds revision
// fences from a library-extension store, and conditional writes resolve as not
// offered: auto takes the legacy (unfenced) write path with a loud degrade,
// require refuses.

// openLibraryExtensionNativeForTest opens a NativeDoltStore over in-memory
// storage through the factory's library-extension arm, under mode.
func openLibraryExtensionNativeForTest(t *testing.T, mode gate.Mode) (*NativeDoltStore, StoreOpenResult) {
	t.Helper()
	t.Setenv(nativeForceFallbackEnv, "")
	scope := libraryBackendScopeFixture(t)
	native := newNativeDoltStoreForTest(newNativeDoltMemStorage())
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
	return native, result
}

func TestLibraryExtensionNativeStoreOffersNoConditionalWritesUnderAuto(t *testing.T) {
	native, _ := openLibraryExtensionNativeForTest(t, gate.Auto)

	writer, diag, err := ResolveConditionalWriter(native)
	if err != nil {
		t.Fatalf("ResolveConditionalWriter() error = %v, want the auto degrade (no error)", err)
	}
	if writer != nil {
		t.Fatal("ResolveConditionalWriter() returned a writer for an in-process http store; revision fences must not be sent")
	}
	if diag == nil || !strings.Contains(diag.PreflightReason, "revision-fenced") {
		t.Fatalf("diagnostic = %+v, want a degrade naming the withheld revision fences", diag)
	}
}

func TestLibraryExtensionNativeStoreRefusesConditionalWritesUnderRequire(t *testing.T) {
	native, _ := openLibraryExtensionNativeForTest(t, gate.Require)

	writer, _, err := ResolveConditionalWriter(native)
	var required *ConditionalWritesRequiredError
	if !errors.As(err, &required) {
		t.Fatalf("ResolveConditionalWriter() error = %v, want *ConditionalWritesRequiredError (fail closed)", err)
	}
	if writer != nil {
		t.Fatal("ResolveConditionalWriter() returned a writer under require for an in-process http store")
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
}
