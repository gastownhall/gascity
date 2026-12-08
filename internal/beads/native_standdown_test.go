package beads

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	beadslib "github.com/steveyegge/beads"
	beadsschema "github.com/steveyegge/beads/schema"

	"github.com/gastownhall/gascity/internal/beads/contract"
)

// WI-5 (gc v1.5.2 bridge): a scope that opened natively stands down to the bd
// CLI when, at runtime, bd changes release series or the store's schema moves
// ahead of the linked library. These tests pin the store half: the fence, the
// in-flight op contract, the terminal schema-skew error and the no
// re-promotion rule in the factory.

// nativeStoreAtScopeForTest builds a registered native store for scope over
// storage, as the factory's opener would.
func nativeStoreAtScopeForTest(t *testing.T, scope string, storage beadslib.Storage) *NativeDoltStore {
	t.Helper()
	store := newNativeDoltStoreForTest(storage)
	store.bindScope(scope)
	t.Cleanup(func() { _ = store.CloseStore() })
	return store
}

func TestStandDownNativeScopeLetsInFlightOpFinishThenFencesEveryLaterOp(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "city")
	entered := make(chan struct{})
	release := make(chan struct{})
	var creates atomic.Int32
	spy := &nativeDoltStorageSpy{
		createIssue: func(_ context.Context, issue *beadslib.Issue, _ string) error {
			if creates.Add(1) == 1 {
				close(entered)
				<-release
			}
			issue.ID = "gc-inflight"
			return nil
		},
	}
	store := nativeStoreAtScopeForTest(t, scope, spy)

	inflight := make(chan error, 1)
	go func() {
		_, err := store.Create(Bead{Title: "in flight", Type: "task"})
		inflight <- err
	}()
	<-entered

	fenced := make(chan bool, 1)
	go func() {
		_, first := StandDownNativeScope(scope, string(contract.PreflightCheckBDSeries), "bd 1.4.x is a newer release series")
		fenced <- first
	}()
	select {
	case <-fenced:
		t.Fatal("stand-down returned while an op was still running on the native handle; it must wait for in-flight ops")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-inflight; err != nil {
		t.Fatalf("in-flight Create = %v, want it to finish on the handle it started on", err)
	}
	if first := <-fenced; !first {
		t.Fatal("StandDownNativeScope first = false on the first stand-down")
	}

	_, err := store.Create(Bead{Title: "after stand-down", Type: "task"})
	if !errors.Is(err, ErrNativeStoodDown) {
		t.Fatalf("Create after stand-down = %v, want ErrNativeStoodDown", err)
	}
	if _, err := store.Get("gc-inflight"); !errors.Is(err, ErrNativeStoodDown) {
		t.Fatalf("Get after stand-down = %v, want ErrNativeStoodDown", err)
	}
	if n := creates.Load(); n != 1 {
		t.Fatalf("storage CreateIssue calls = %d, want 1 (nothing reaches the native handle after the fence)", n)
	}
	rec, ok := NativeStandDownFor(scope)
	if !ok || rec.Gate != "bd_series" {
		t.Fatalf("NativeStandDownFor = %+v, %v; want the bd_series latch", rec, ok)
	}
	if _, again := StandDownNativeScope(scope, "schema_compat", "later"); again {
		t.Fatal("a second stand-down of a latched scope reported first = true; the event and log must fire once")
	}
	if rec2, _ := NativeStandDownFor(scope); rec2.Gate != "bd_series" {
		t.Fatalf("latch gate = %q after a second stand-down, want the first (bd_series)", rec2.Gate)
	}
}

func TestStandDownNativeScopeLeavesOtherScopesNative(t *testing.T) {
	root := t.TempDir()
	down := nativeStoreAtScopeForTest(t, filepath.Join(root, "a"), &nativeDoltStorageSpy{})
	other := nativeStoreAtScopeForTest(t, filepath.Join(root, "b"), &nativeDoltStorageSpy{})

	StandDownNativeScope(filepath.Join(root, "a")+"/", "bd_series", "test")

	if _, err := down.Create(Bead{Title: "x", Type: "task"}); !errors.Is(err, ErrNativeStoodDown) {
		t.Fatalf("stood-down scope Create = %v, want ErrNativeStoodDown", err)
	}
	if _, err := other.Create(Bead{Title: "x", Type: "task"}); err != nil {
		t.Fatalf("other scope Create = %v, want it untouched", err)
	}
	if !NativeDoltStoreStoodDown(down) || NativeDoltStoreStoodDown(other) {
		t.Fatalf("StoodDown = %v/%v, want true/false", NativeDoltStoreStoodDown(down), NativeDoltStoreStoodDown(other))
	}
}

// A native store opened for a scope that is already latched is born fenced, so
// no opener that bypasses the factory (a reconnect hook, a direct open) can
// stand the scope back up natively.
func TestNativeStoreOpenedForLatchedScopeIsBornFenced(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "city")
	StandDownNativeScope(scope, "schema_compat", "store v74 ahead of v66")
	var creates atomic.Int32
	store := nativeStoreAtScopeForTest(t, scope, &nativeDoltStorageSpy{
		createIssue: func(context.Context, *beadslib.Issue, string) error { creates.Add(1); return nil },
	})
	_, err := store.Create(Bead{Title: "x", Type: "task"})
	if !errors.Is(err, ErrNativeStoodDown) || !errors.Is(err, ErrNativeSchemaSkew) {
		t.Fatalf("Create on a store born into a schema stand-down = %v, want ErrNativeStoodDown and ErrNativeSchemaSkew", err)
	}
	if creates.Load() != 0 {
		t.Fatal("a write reached a native handle opened for a stood-down scope")
	}
}

// After a managed-Dolt restart the reconnect gets the library's
// SchemaSkewError (someone ran bd migrate schema). That is terminal: no retry,
// the scope is latched, and no write goes through the store afterwards.
func TestNativeReconnectSchemaSkewIsTerminalAndStandsTheScopeDown(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "city")
	var creates atomic.Int32
	dead := deadSearchStorage(errors.New("begin read tx: dial tcp 127.0.0.1:58216: connection refused"))
	dead.createIssue = func(context.Context, *beadslib.Issue, string) error { creates.Add(1); return nil }
	store := nativeStoreAtScopeForTest(t, scope, dead)
	store.readRetryBudgetOverride = 5 * time.Second
	var reopens atomic.Int32
	store.reopen = func(context.Context) (beadslib.Storage, error) {
		reopens.Add(1)
		return nil, &beadsschema.SchemaSkewError{DBVersion: 74, BinaryVersion: 66}
	}

	start := time.Now()
	_, err := store.Get("gc-1")
	if !errors.Is(err, ErrNativeSchemaSkew) {
		t.Fatalf("Get = %v, want ErrNativeSchemaSkew", err)
	}
	if !IsSchemaSkewError(err) {
		t.Fatalf("Get = %v, want it to keep the library's SchemaSkewError", err)
	}
	if n := reopens.Load(); n != 1 {
		t.Fatalf("reopens = %d, want exactly 1 (schema skew is terminal, never retried)", n)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Get took %v; a terminal skew must not spin the retry budget", elapsed)
	}
	rec, ok := NativeStandDownFor(scope)
	if !ok || rec.Gate != BeadsGateSchemaSkew {
		t.Fatalf("latch = %+v, %v; want gate %q", rec, ok, BeadsGateSchemaSkew)
	}
	if _, err := store.Create(Bead{Title: "x", Type: "task"}); !errors.Is(err, ErrNativeStoodDown) {
		t.Fatalf("Create after detected skew = %v, want ErrNativeStoodDown", err)
	}
	if creates.Load() != 0 {
		t.Fatal("a write reached the native handle after schema skew was detected")
	}
	if _, err := store.Get("gc-1"); !errors.Is(err, ErrNativeStoodDown) || reopens.Load() != 1 {
		t.Fatalf("second Get = %v with %d reopens; want ErrNativeStoodDown and no new reopen", err, reopens.Load())
	}
}

// factoryStandDownChecker is an eligible checker whose bd_series and
// schema_compat outcomes are chosen by the test.
func factoryStandDownChecker(scope, bdLine string, cursorsOK bool) contract.PreflightChecker {
	checker := factoryPreflightChecker(scope, factoryPreflightDoltMetadata(), contract.PreflightBDContext{Backend: "dolt", DoltMode: "server", BDVersion: "1.3.4"})
	checker.BDVersion = func() (string, error) { return bdLine, nil }
	checker.BeadsLibraryVersion = "1.3.2"
	checker.SchemaCeilingMain, checker.SchemaCeilingIgnored = 66, 26
	checker.DatabaseSchemaCursors = func(string) (int, int, bool, error) { return 66, 26, cursorsOK, nil }
	return checker
}

func TestOpenStoreAtForCityStoodDownScopeStaysOnBdCLIWhileChecksFail(t *testing.T) {
	t.Setenv(nativeForceFallbackEnv, "")
	t.Setenv(BDIgnoreSchemaSkewEnv, "")
	scope := filepath.Join(t.TempDir(), "city")
	StandDownNativeScope(scope, "bd_series", "bd 1.4.x")
	bd := NewMemStore()
	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot:        scope,
		Provider:         "bd",
		PreflightChecker: factoryStandDownChecker(scope, "bd version 1.4.0 (x)", true),
		OpenBdStore:      func() (Store, error) { return bd, nil },
		OpenNativeStore: func() (Store, error) {
			t.Fatal("native open attempted for a stood-down scope whose bd_series check fails")
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity: %v", err)
	}
	if result.Store != Store(bd) || result.Diagnostic.PreflightGate != "bd_series" {
		t.Fatalf("store=%T gate=%q, want the bd store under bd_series", result.Store, result.Diagnostic.PreflightGate)
	}
	if _, ok := NativeStandDownFor(scope); !ok {
		t.Fatal("the latch was cleared although the checks still fail")
	}
}

// A preflight verdict that is only ELIGIBLE because a WARN was promoted (here:
// the schema cursors could not be read, or bd could not be run) is not "the
// checks pass again". A stood-down scope needs bd_series and schema_compat to
// PASS outright before it may open natively in this process.
func TestOpenStoreAtForCityStoodDownScopeNeedsBothChecksToPassOutright(t *testing.T) {
	t.Setenv(nativeForceFallbackEnv, "")
	t.Setenv(BDIgnoreSchemaSkewEnv, "")
	scope := filepath.Join(t.TempDir(), "city")
	StandDownNativeScope(scope, "schema_compat", "store v74")
	checker := factoryStandDownChecker(scope, "bd version 1.3.4 (x)", true)
	checker.BDVersion = func() (string, error) { return "", &exec.Error{Name: "bd", Err: exec.ErrNotFound} }
	checker.BDContext = func(string) (contract.PreflightBDContext, error) {
		return contract.PreflightBDContext{}, errors.New("bd context unreachable")
	}
	precheck, err := checker.Check(scope)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !precheck.NativeStoreEligible || !precheck.NativeEligibleViaIdentityFallback {
		t.Fatalf("fixture verdict eligible=%v viaPromotion=%v; the test needs a promoted-eligible verdict", precheck.NativeStoreEligible, precheck.NativeEligibleViaIdentityFallback)
	}
	bd := NewMemStore()
	var logs bytes.Buffer
	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot:        scope,
		Provider:         "bd",
		PreflightChecker: checker,
		Logger:           slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		OpenBdStore:      func() (Store, error) { return bd, nil },
		OpenNativeStore: func() (Store, error) {
			t.Fatalf("native open attempted for a stood-down scope (preflight eligible=%v via promotion)", precheck.NativeStoreEligible)
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity: %v", err)
	}
	if result.Store != Store(bd) {
		t.Fatalf("store = %T, want the bd store", result.Store)
	}
	if result.Diagnostic.PreflightGate != BeadsGateNativeStoodDown {
		t.Fatalf("gate = %q, want %q for a promoted-eligible verdict", result.Diagnostic.PreflightGate, BeadsGateNativeStoodDown)
	}
}

func TestOpenStoreAtForCityStoodDownScopeReturnsNativeOnlyWhenChecksPassAgain(t *testing.T) {
	t.Setenv(nativeForceFallbackEnv, "")
	t.Setenv(BDIgnoreSchemaSkewEnv, "")
	scope := filepath.Join(t.TempDir(), "city")
	StandDownNativeScope(scope, "bd_series", "bd 1.4.x")
	native := NewMemStore()
	var logs bytes.Buffer
	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot:        scope,
		Provider:         "bd",
		PreflightChecker: factoryStandDownChecker(scope, "bd version 1.3.4 (x)", true),
		Logger:           slog.New(slog.NewTextHandler(&logs, nil)),
		OpenBdStore: func() (Store, error) {
			t.Fatal("bd store opened although every check passes again")
			return nil, nil
		},
		OpenNativeStore: func() (Store, error) { return native, nil },
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity: %v", err)
	}
	if result.Store != Store(native) {
		t.Fatalf("store = %T, want native once bd_series and schema_compat pass", result.Store)
	}
	if _, ok := NativeStandDownFor(scope); ok {
		t.Fatal("latch still set after the scope stood back up")
	}
	if !strings.Contains(logs.String(), nativeStoreRestoredMessage) {
		t.Fatalf("logs = %q, want %q", logs.String(), nativeStoreRestoredMessage)
	}
}

func TestNativeStandDownGenerationAdvancesOnLatchAndClear(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "city")
	before := NativeStandDownGeneration()
	StandDownNativeScope(scope, "bd_series", "x")
	mid := NativeStandDownGeneration()
	if mid == before {
		t.Fatal("generation did not advance on a new latch")
	}
	StandDownNativeScope(scope, "bd_series", "x")
	if NativeStandDownGeneration() != mid {
		t.Fatal("generation advanced on a repeat stand-down")
	}
	clearNativeStandDown(scope)
	if NativeStandDownGeneration() == mid {
		t.Fatal("generation did not advance on clear")
	}
	found := false
	for _, rec := range NativeStandDowns() {
		if rec.Scope == filepath.Clean(scope) {
			found = true
		}
	}
	if found {
		t.Fatal("NativeStandDowns still lists a cleared scope")
	}
}
