package beads

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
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
	"github.com/gastownhall/gascity/internal/rollout/gate"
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

// errTestBindingRefusal stands in for a storage-binding provider's
// unsupported-schema error.
var errTestBindingRefusal = errors.New("test binding: schema not supported by the linked beads library")

// bindingRefusalForTest is the WithNativeStandDownRefusal a binding provider
// passes at open, recording the stand-downs it was asked to refuse for.
func bindingRefusalForTest(seen *[]NativeStandDown) NativeDoltStoreOption {
	return WithNativeStandDownRefusal(func(record NativeStandDown) error {
		*seen = append(*seen, record)
		return fmt.Errorf("%w (stood down on %s); move the binding to the bd provider", errTestBindingRefusal, record.Gate)
	})
}

// A store with no bd CLI fallback (a storage binding's engine) refuses with
// its owner's error once its scope stands down, never with the bd CLI text, and
// still matches ErrNativeStoodDown. A store born into the latch refuses the same
// way.
func TestStandDownNativeScopeFencesAStoreWithoutFallbackWithItsOwnersRefusal(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "binding")
	var seen []NativeStandDown
	var creates atomic.Int32
	store := newNativeDoltStoreForTest(&nativeDoltStorageSpy{
		createIssue: func(context.Context, *beadslib.Issue, string) error { creates.Add(1); return nil },
	}, bindingRefusalForTest(&seen))
	store.bindScope(scope)
	t.Cleanup(func() { _ = store.CloseStore() })

	StandDownNativeScope(scope, string(contract.PreflightCheckBDSeries), "bd 1.4.x is a newer release series")

	_, err := store.Create(Bead{Title: "x", Type: "task"})
	if !errors.Is(err, ErrNativeStoodDown) || !errors.Is(err, errTestBindingRefusal) {
		t.Fatalf("Create on a stood-down store without fallback = %v, want ErrNativeStoodDown and the owner's refusal", err)
	}
	if strings.Contains(err.Error(), "bd CLI") || !strings.Contains(err.Error(), "move the binding") {
		t.Fatalf("error text %q must be the owner's refusal, not a bd CLI fallback that does not exist", err.Error())
	}
	if creates.Load() != 0 {
		t.Fatal("a write reached the native handle of a stood-down store without fallback")
	}
	if len(seen) != 1 || seen[0].Gate != string(contract.PreflightCheckBDSeries) || seen[0].Scope != filepath.Clean(scope) {
		t.Fatalf("refusal built for %+v, want once for the bd_series stand-down of %s", seen, scope)
	}

	var bornSeen []NativeStandDown
	born := newNativeDoltStoreForTest(&nativeDoltStorageSpy{}, bindingRefusalForTest(&bornSeen))
	born.bindScope(scope)
	t.Cleanup(func() { _ = born.CloseStore() })
	if _, err := born.Get("gc-1"); !errors.Is(err, errTestBindingRefusal) || !errors.Is(err, ErrNativeStoodDown) {
		t.Fatalf("Get on a store without fallback born into the latch = %v, want the owner's refusal", err)
	}
}

// The store's own schema-skew detection (a reconnect the library refused) fences
// a store without fallback with its owner's refusal too, and keeps the
// library's SchemaSkewError reachable.
func TestNativeReconnectSchemaSkewOnAStoreWithoutFallbackRefusesWithItsOwnersError(t *testing.T) {
	scope := filepath.Join(t.TempDir(), "binding")
	var seen []NativeStandDown
	store := newNativeDoltStoreForTest(deadSearchStorage(errors.New("begin read tx: dial tcp 127.0.0.1:58216: connection refused")), bindingRefusalForTest(&seen))
	store.bindScope(scope)
	t.Cleanup(func() { _ = store.CloseStore() })
	store.readRetryBudgetOverride = 5 * time.Second
	store.reopen = func(context.Context) (beadslib.Storage, error) {
		return nil, &beadsschema.SchemaSkewError{DBVersion: 74, BinaryVersion: 66}
	}
	_, err := store.Get("gc-1")
	if !errors.Is(err, errTestBindingRefusal) || !errors.Is(err, ErrNativeSchemaSkew) || !IsSchemaSkewError(err) {
		t.Fatalf("Get = %v, want the owner's refusal over the library's SchemaSkewError", err)
	}
	if len(seen) != 1 || seen[0].Gate != BeadsGateSchemaSkew {
		t.Fatalf("refusal built for %+v, want once for the schema_skew stand-down", seen)
	}
}

// A stood-down native store is not an incapable one: the conditional-writes
// seam answers with the fence error, so auto fires no degrade event and require
// raises no typed refusal. A closed store answers ErrStoreClosed.
func TestResolveConditionalWriterOnAStoodDownNativeStoreReturnsItsFenceError(t *testing.T) {
	for _, mode := range []gate.Mode{gate.Auto, gate.Require} {
		t.Run(string(mode), func(t *testing.T) {
			scope := filepath.Join(t.TempDir(), "city")
			store := nativeStoreAtScopeForTest(t, scope, &nativeDoltStorageSpy{})
			degrades := 0
			if err := StampOpenedStore(store, "NativeDoltStore", mode, func(ConditionalWritesDegrade) { degrades++ }, nil); err != nil {
				t.Fatalf("StampOpenedStore: %v", err)
			}
			if writer, _, err := ResolveConditionalWriter(store); writer == nil || err != nil {
				t.Fatalf("live store: ResolveConditionalWriter = (%T, %v), want its writer", writer, err)
			}
			StandDownNativeScope(scope, string(contract.PreflightCheckBDSeries), "bd 1.4.x")
			for name, target := range map[string]Store{"native": store, "cached": NewCachingStore(store, nil)} {
				writer, diag, err := ResolveConditionalWriter(target)
				if writer != nil || diag != nil || !errors.Is(err, ErrNativeStoodDown) || IsConditionalWritesRequired(err) {
					t.Fatalf("%s: ResolveConditionalWriter = (%T, %v, %v), want (nil, nil, ErrNativeStoodDown)", name, writer, diag, err)
				}
			}
			if degrades != 0 {
				t.Fatalf("a stood-down store fired %d degrade event(s), want none", degrades)
			}

			closed := nativeStoreAtScopeForTest(t, filepath.Join(t.TempDir(), "other"), &nativeDoltStorageSpy{})
			if err := StampOpenedStore(closed, "NativeDoltStore", mode, func(ConditionalWritesDegrade) { degrades++ }, nil); err != nil {
				t.Fatalf("StampOpenedStore: %v", err)
			}
			if err := closed.CloseStore(); err != nil {
				t.Fatalf("CloseStore: %v", err)
			}
			if writer, diag, err := ResolveConditionalWriter(closed); writer != nil || diag != nil || !errors.Is(err, ErrStoreClosed) {
				t.Fatalf("closed: ResolveConditionalWriter = (%T, %v, %v), want (nil, nil, ErrStoreClosed)", writer, diag, err)
			}
			if degrades != 0 {
				t.Fatalf("a closed store fired %d degrade event(s), want none", degrades)
			}
		})
	}
}

// sqlHandleStorage is native storage that exposes a SQL handle, as the linked
// library's server-mode store does.
type sqlHandleStorage struct {
	*nativeDoltStorageSpy
	db *sql.DB
}

func (s sqlHandleStorage) DB() *sql.DB { return s.db }

// fakeSQLConnector hands out connections that answer nothing; it counts them.
type fakeSQLConnector struct{ opened atomic.Int32 }

func (c *fakeSQLConnector) Connect(context.Context) (driver.Conn, error) {
	c.opened.Add(1)
	return fakeSQLConn{}, nil
}

func (c *fakeSQLConnector) Driver() driver.Driver { return fakeSQLDriver{} }

type fakeSQLDriver struct{}

func (fakeSQLDriver) Open(string) (driver.Conn, error) { return fakeSQLConn{}, nil }

type fakeSQLConn struct{}

func (fakeSQLConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("fake SQL connection")
}
func (fakeSQLConn) Close() error              { return nil }
func (fakeSQLConn) Begin() (driver.Tx, error) { return nil, errors.New("fake SQL connection") }

// readNativeDoltStoreSQL reads over the store's own SQL handle while the store
// is live, refuses with the fence error once it stood down, and names a storage
// with no SQL handle with ErrNativeStoreNoSQLHandle.
func TestReadNativeDoltStoreSQLUsesTheStoresOwnHandleAndHonorsTheFence(t *testing.T) {
	connector := &fakeSQLConnector{}
	db := sql.OpenDB(connector)
	t.Cleanup(func() { _ = db.Close() })
	scope := filepath.Join(t.TempDir(), "binding")
	store := nativeStoreAtScopeForTest(t, scope, sqlHandleStorage{nativeDoltStorageSpy: &nativeDoltStorageSpy{}, db: db})

	errRead := errors.New("read result")
	reads := 0
	read := func(_ context.Context, conn *sql.Conn) error {
		if conn == nil {
			t.Fatal("read got no connection")
		}
		reads++
		return errRead
	}
	if err := readNativeDoltStoreSQL(context.Background(), store, read); !errors.Is(err, errRead) || reads != 1 || connector.opened.Load() != 1 {
		t.Fatalf("live store: err=%v reads=%d connections=%d, want the read's own result over one connection of the store's handle", err, reads, connector.opened.Load())
	}

	StandDownNativeScope(scope, string(contract.PreflightCheckSchemaCompat), "store v74")
	if err := readNativeDoltStoreSQL(context.Background(), store, read); !errors.Is(err, ErrNativeStoodDown) || reads != 1 {
		t.Fatalf("stood-down store: err=%v reads=%d, want the fence error and no read", err, reads)
	}

	bare := nativeStoreAtScopeForTest(t, filepath.Join(t.TempDir(), "embedded"), &nativeDoltStorageSpy{})
	if err := readNativeDoltStoreSQL(context.Background(), bare, read); !errors.Is(err, ErrNativeStoreNoSQLHandle) || reads != 1 {
		t.Fatalf("storage without a SQL handle: err=%v reads=%d, want ErrNativeStoreNoSQLHandle and no read", err, reads)
	}
}

// cursorSQLConnector hands out connections that answer every query with one
// row of the two schema cursors.
type cursorSQLConnector struct{ main, ignored int64 }

func (c cursorSQLConnector) Connect(context.Context) (driver.Conn, error) {
	return cursorSQLConn(c), nil
}

func (cursorSQLConnector) Driver() driver.Driver { return fakeSQLDriver{} }

type cursorSQLConn cursorSQLConnector

func (cursorSQLConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("cursor SQL connection: queries are answered directly")
}
func (cursorSQLConn) Close() error { return nil }
func (cursorSQLConn) Begin() (driver.Tx, error) {
	return nil, errors.New("cursor SQL connection: read-only")
}

func (c cursorSQLConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return &cursorSQLRows{values: []driver.Value{c.main, c.ignored}}, nil
}

type cursorSQLRows struct {
	values []driver.Value
	done   bool
}

func (*cursorSQLRows) Columns() []string { return []string{"main", "ignored"} }
func (*cursorSQLRows) Close() error      { return nil }

func (r *cursorSQLRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	copy(dest, r.values)
	return nil
}

// ReadNativeDoltStoreSchemaCursors reads both lanes over the store's own
// handle, refuses with the fence error once the store stood down, and returns
// ErrNativeStoreNoSQLHandle for a storage it cannot read over (an embedded
// engine), so a caller can tell that apart from a failed read.
func TestReadNativeDoltStoreSchemaCursorsReadsBothLanesOverTheStoresOwnHandle(t *testing.T) {
	db := sql.OpenDB(cursorSQLConnector{main: 66, ignored: 31})
	t.Cleanup(func() { _ = db.Close() })
	scope := filepath.Join(t.TempDir(), "city")
	store := nativeStoreAtScopeForTest(t, scope, sqlHandleStorage{nativeDoltStorageSpy: &nativeDoltStorageSpy{}, db: db})

	main, ignored, err := ReadNativeDoltStoreSchemaCursors(context.Background(), store)
	if err != nil || main != 66 || ignored != 31 {
		t.Fatalf("ReadNativeDoltStoreSchemaCursors = %d, %d, %v; want 66, 31 read over the store's handle", main, ignored, err)
	}

	bare := nativeStoreAtScopeForTest(t, filepath.Join(t.TempDir(), "embedded"), &nativeDoltStorageSpy{})
	if _, _, err := ReadNativeDoltStoreSchemaCursors(context.Background(), bare); !errors.Is(err, ErrNativeStoreNoSQLHandle) {
		t.Fatalf("storage without a SQL handle: err=%v, want ErrNativeStoreNoSQLHandle", err)
	}

	StandDownNativeScope(scope, string(contract.PreflightCheckSchemaCompat), "store v74")
	if _, _, err := ReadNativeDoltStoreSchemaCursors(context.Background(), store); !errors.Is(err, ErrNativeStoodDown) {
		t.Fatalf("stood-down store: err=%v, want the fence error", err)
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

// A deferred schema_compat PASS (an external endpoint whose cursors gc could
// not read) proves nothing about the store. A scope latched for an
// ignored-lane skew, which the library's main-lane drift guard does not
// catch, stays on the bd CLI when the reopen's cursor read fails.
func TestOpenStoreAtForCityStoodDownScopeStaysOnBdCLIOnADeferredSchemaPass(t *testing.T) {
	t.Setenv(nativeForceFallbackEnv, "")
	t.Setenv(BDIgnoreSchemaSkewEnv, "")
	scope := filepath.Join(t.TempDir(), "city")
	StandDownNativeScope(scope, string(contract.PreflightCheckSchemaCompat),
		"database ignored-lane schema is v31, ahead of the linked beads library's v26 (schema skew); gc uses the bd CLI")
	checker := factoryStandDownChecker(scope, "bd version 1.3.4 (x)", false)
	checker.DeferIdentityToNativeOpen = func(string) bool { return true }
	precheck, err := checker.Check(scope)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	deferred := false
	for _, check := range precheck.Checks {
		deferred = deferred || contract.SchemaCheckDeferred(check)
	}
	if !precheck.NativeStoreEligible || !deferred {
		t.Fatalf("fixture verdict eligible=%v deferredSchema=%v; the test needs an eligible verdict resting on a deferred schema PASS", precheck.NativeStoreEligible, deferred)
	}
	bd := NewMemStore()
	result, err := OpenStoreAtForCity(context.Background(), StoreOpenOptions{
		ScopeRoot:        scope,
		Provider:         "bd",
		PreflightChecker: checker,
		OpenBdStore:      func() (Store, error) { return bd, nil },
		OpenNativeStore: func() (Store, error) {
			t.Fatal("native open attempted for a stood-down scope on a deferred schema PASS")
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity: %v", err)
	}
	if result.Store != Store(bd) || result.Diagnostic.PreflightGate != BeadsGateNativeStoodDown {
		t.Fatalf("store=%T gate=%q, want the bd store under %q", result.Store, result.Diagnostic.PreflightGate, BeadsGateNativeStoodDown)
	}
	if _, ok := NativeStandDownFor(scope); !ok {
		t.Fatal("a deferred schema PASS cleared the stand-down latch")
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
