package beads

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
)

// Native stand-down (gc v1.5.2 bridge, WI-5).
//
// A controller holds native handles on direct scopes for its whole lifetime,
// and the linked library's forward-drift guard runs only at open. If bd moves
// to a newer release series while the city runs, or the store is migrated
// ahead of the linked library (bd migrate schema), the handle must stop
// writing: the 1.3.2 library would write old-shape rows into a newer store.
//
// The stand-down is a per-scope, process-wide latch:
//
//   - StandDownNativeScope latches the scope and FENCES every live native store
//     registered for it. The fence takes the store's write lock, so operations
//     already running on the handle finish on it, and every operation that
//     starts afterwards fails with ErrNativeStoodDown without touching the
//     handle. A store opened for a latched scope is born fenced.
//   - The owner of the handles (the controller) then reopens its stores through
//     the factory, which picks the bd CLI.
//   - The factory clears the latch, and so lets the scope open natively again
//     in this process, only when bd_series and schema_compat both PASS outright
//     (a WARN that preflight promoted to ELIGIBLE is not enough, nor is the
//     deferred schema PASS of an endpoint whose cursors gc could not read).

// ErrNativeStoodDown marks an operation refused because its native store was
// stood down; the scope is served through the bd CLI from now on.
var ErrNativeStoodDown = errors.New("native beads store stood down")

// ErrNativeSchemaSkew marks a native store whose database schema moved ahead of
// the linked beads library while the store was open. It is terminal: the store
// is never retried or reconnected.
var ErrNativeSchemaSkew = errors.New("native beads store schema is ahead of the linked beads library")

// BeadsGateNativeStoodDown is the gate recorded when a stood-down scope is kept
// on the bd CLI although preflight would allow a native open, because the
// stand-down checks do not both pass outright.
const BeadsGateNativeStoodDown = "native_stood_down"

const (
	nativeStoreStoodDownMessage = "native_store_stood_down"
	nativeStoreRestoredMessage  = "native_store_restored"
)

// NativeStandDown records why and when a scope's native store stood down.
type NativeStandDown struct {
	Scope  string    `json:"scope"`
	Gate   string    `json:"gate"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// SchemaAhead reports whether the stand-down was caused by the store's schema
// moving ahead of the linked library (rather than by bd's release series).
func (d NativeStandDown) SchemaAhead() bool {
	switch d.Gate {
	case BeadsGateSchemaSkew, string(contract.PreflightCheckSchemaCompat):
		return true
	default:
		return false
	}
}

// NativeStandDownError is the fence error every operation on a stood-down
// native store returns. It matches ErrNativeStoodDown, and ErrNativeSchemaSkew
// when the cause was a schema moved ahead; Cause is the detecting error, if any.
// Refusal is set for a store with no bd CLI fallback (see
// WithNativeStandDownRefusal): it is the error its owner answers with instead,
// and the fence error reads as it and matches it.
type NativeStandDownError struct {
	Record  NativeStandDown
	Cause   error
	Refusal error
}

func (e *NativeStandDownError) Error() string {
	if e.Refusal != nil {
		return e.Refusal.Error()
	}
	return fmt.Sprintf("native beads store for %s stood down (%s: %s); gc serves this scope through the bd CLI",
		e.Record.Scope, e.Record.Gate, e.Record.Reason)
}

// Is matches the stand-down sentinels.
func (e *NativeStandDownError) Is(target error) bool {
	// An Is method compares its target by identity; that is its contract.
	return target == ErrNativeStoodDown || //nolint:errorlint // Is method: identity comparison of the target sentinel
		(target == ErrNativeSchemaSkew && e.Record.SchemaAhead()) //nolint:errorlint // Is method: identity comparison of the target sentinel
}

// Unwrap exposes the detecting error (for example the library's
// SchemaSkewError) and the owner's refusal to errors.Is / errors.As.
func (e *NativeStandDownError) Unwrap() []error {
	var errs []error
	for _, err := range []error{e.Cause, e.Refusal} {
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// WithNativeStandDownRefusal marks a store that has no bd CLI to fall back to
// (a storage binding's engine): when its scope stands down, every operation
// fails with the error refuse builds from the stand-down record, so the store's
// owner names the way out instead of a bd CLI fallback that does not exist.
// The error is wrapped in the NativeStandDownError, which still matches
// ErrNativeStoodDown.
func WithNativeStandDownRefusal(refuse func(NativeStandDown) error) NativeDoltStoreOption {
	return func(s *NativeDoltStore) { s.standDownRefusal = refuse }
}

var nativeStandDownRegistry = struct {
	mu      sync.Mutex
	stores  map[string]map[*NativeDoltStore]struct{}
	latches map[string]NativeStandDown
}{
	stores:  map[string]map[*NativeDoltStore]struct{}{},
	latches: map[string]NativeStandDown{},
}

var nativeStandDownGeneration atomic.Uint64

func canonicalStandDownScope(scope string) string {
	scope = strings.TrimSpace(scope)
	if scope == "" {
		return ""
	}
	return filepath.Clean(scope)
}

// StandDownNativeScope latches scope as stood down and fences every live native
// store registered for it. It blocks until operations already running on those
// handles finish. The first latch wins: a repeat call keeps the original gate
// and reason and returns first=false, so callers log and emit once.
func StandDownNativeScope(scope, gate, reason string) (record NativeStandDown, first bool) {
	return standDownNativeScope(scope, gate, reason, nil)
}

func standDownNativeScope(scope, gate, reason string, cause error) (NativeStandDown, bool) {
	scope = canonicalStandDownScope(scope)
	if scope == "" {
		// A store built without a scope is not in the registry and there is
		// nothing to latch; the caller fences it directly.
		return NativeStandDown{Gate: gate, Reason: reason, At: time.Now().UTC()}, true
	}
	reg := &nativeStandDownRegistry
	reg.mu.Lock()
	record, exists := reg.latches[scope]
	if !exists {
		record = NativeStandDown{Scope: scope, Gate: gate, Reason: reason, At: time.Now().UTC()}
		reg.latches[scope] = record
		nativeStandDownGeneration.Add(1)
	}
	stores := make([]*NativeDoltStore, 0, len(reg.stores[scope]))
	for store := range reg.stores[scope] {
		stores = append(stores, store)
	}
	reg.mu.Unlock()
	// Fence outside the registry lock: each fence waits for that store's
	// in-flight operations.
	for _, store := range stores {
		store.fence(record, cause)
	}
	return record, !exists
}

// NativeStandDownFor returns the scope's stand-down latch, if any.
func NativeStandDownFor(scope string) (NativeStandDown, bool) {
	scope = canonicalStandDownScope(scope)
	reg := &nativeStandDownRegistry
	reg.mu.Lock()
	defer reg.mu.Unlock()
	record, ok := reg.latches[scope]
	return record, ok
}

// NativeStandDowns lists every latched scope in this process, by scope.
func NativeStandDowns() []NativeStandDown {
	reg := &nativeStandDownRegistry
	reg.mu.Lock()
	out := make([]NativeStandDown, 0, len(reg.latches))
	for _, record := range reg.latches {
		out = append(out, record)
	}
	reg.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Scope < out[j].Scope })
	return out
}

// NativeStandDownGeneration advances whenever a scope is latched or cleared, so
// a periodic owner can tell cheaply whether anything changed.
func NativeStandDownGeneration() uint64 { return nativeStandDownGeneration.Load() }

// clearNativeStandDown removes scope's latch. Only the factory calls it, after
// the stand-down checks pass outright again.
func clearNativeStandDown(scope string) {
	scope = canonicalStandDownScope(scope)
	reg := &nativeStandDownRegistry
	reg.mu.Lock()
	if _, ok := reg.latches[scope]; ok {
		delete(reg.latches, scope)
		nativeStandDownGeneration.Add(1)
	}
	reg.mu.Unlock()
}

// registerNativeStore records a live native store for its scope. A store opened
// for a scope that is already latched is fenced before it is returned.
func registerNativeStore(store *NativeDoltStore) {
	if store == nil || store.scopeRoot == "" {
		return
	}
	reg := &nativeStandDownRegistry
	reg.mu.Lock()
	set := reg.stores[store.scopeRoot]
	if set == nil {
		set = map[*NativeDoltStore]struct{}{}
		reg.stores[store.scopeRoot] = set
	}
	set[store] = struct{}{}
	record, latched := reg.latches[store.scopeRoot]
	reg.mu.Unlock()
	if latched {
		store.fence(record, nil)
	}
}

func unregisterNativeStore(store *NativeDoltStore) {
	if store == nil || store.scopeRoot == "" {
		return
	}
	reg := &nativeStandDownRegistry
	reg.mu.Lock()
	if set := reg.stores[store.scopeRoot]; set != nil {
		delete(set, store)
		if len(set) == 0 {
			delete(reg.stores, store.scopeRoot)
		}
	}
	reg.mu.Unlock()
}

// bindScope records the scope a native store serves and registers it for
// stand-down. The constructors that know the scope call it.
func (s *NativeDoltStore) bindScope(scopeRoot string) {
	if s == nil {
		return
	}
	s.scopeRoot = canonicalStandDownScope(scopeRoot)
	registerNativeStore(s)
}

// NativeDoltStoreScope returns the scope directory a native store was opened
// for, or "" for a store built directly from a storage value. It is a function,
// not a method, so it adds no capability a wrapper would have to forward.
func NativeDoltStoreScope(s *NativeDoltStore) string {
	if s == nil {
		return ""
	}
	return s.scopeRoot
}

// fence latches the store's terminal stand-down error for record; the first
// fence wins. Taking the write lock waits for every operation holding the read
// lock, so in-flight operations finish on the handle and every later one fails
// with that error.
func (s *NativeDoltStore) fence(record NativeStandDown, cause error) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.standDownErr == nil {
		err := &NativeStandDownError{Record: record, Cause: cause}
		if s.standDownRefusal != nil {
			err.Refusal = s.standDownRefusal(record)
		}
		s.standDownErr = err
	}
}

// fenceError is the error a stood-down store refuses every operation with, nil
// while the store still serves.
func (s *NativeDoltStore) fenceError() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.standDownErr
}

// ErrNativeStoreNoSQLHandle marks a native store whose storage exposes no SQL
// handle (the linked library's embedded engine), so nothing can be read over
// the store's own connection.
var ErrNativeStoreNoSQLHandle = errors.New("native beads store exposes no SQL handle")

// ReadNativeDoltStoreSchemaCursors reads a native store's two schema cursors,
// the main and the ignored migration lane, in one round trip over the store's
// own live handle: the database the store writes to, signed in the way the
// store is. That is what makes it the reader for a store gc cannot reach the
// way preflight does: an external endpoint whose root/plaintext login fails,
// and a storage binding's workspace, which is not a city or rig scope. A
// stood-down or closed store refuses with its error, and a store with no SQL
// handle with ErrNativeStoreNoSQLHandle.
func ReadNativeDoltStoreSchemaCursors(ctx context.Context, s *NativeDoltStore) (main, ignored int, err error) {
	var cursors proxyendpoint.Cursors
	err = readNativeDoltStoreSQL(ctx, s, func(ctx context.Context, conn *sql.Conn) error {
		var readErr error
		cursors, readErr = proxyendpoint.ReadCursorsDirect(ctx, conn)
		return readErr
	})
	if err != nil {
		return 0, 0, err
	}
	return cursors.Main, cursors.Ignored, nil
}

// readNativeDoltStoreSQL runs read over one connection of a native store's own
// live SQL handle, under the store's read lock: a fence waits for the read to
// finish, and a stood-down or closed store refuses it with its error.
func readNativeDoltStoreSQL(ctx context.Context, s *NativeDoltStore, read func(context.Context, *sql.Conn) error) error {
	storage, release, err := s.acquireStorage()
	if err != nil {
		return err
	}
	defer release()
	accessor, ok := storage.(interface{ DB() *sql.DB })
	if !ok || accessor.DB() == nil {
		return fmt.Errorf("native beads store for %s: %w", s.scopeRoot, ErrNativeStoreNoSQLHandle)
	}
	conn, err := accessor.DB().Conn(ctx)
	if err != nil {
		return fmt.Errorf("native beads store for %s: %w", s.scopeRoot, err)
	}
	defer conn.Close() //nolint:errcheck // returns the connection to the store's own pool
	return read(ctx, conn)
}

// NativeDoltStoreStoodDown reports whether a native store has been fenced by a
// stand-down. A function for the same reason as NativeDoltStoreScope.
func NativeDoltStoreStoodDown(s *NativeDoltStore) bool {
	if s == nil {
		return false
	}
	return s.fenceError() != nil
}

// standDownOnSchemaSkew handles the library's SchemaSkewError seen on a live
// store (a reconnect after `bd migrate schema`): latch the scope (fencing
// every store for it, this one included) and return the terminal error. A
// store with no scope is not in the registry, so it is fenced directly here.
func (s *NativeDoltStore) standDownOnSchemaSkew(cause error) error {
	record, _ := standDownNativeScope(s.scopeRoot, BeadsGateSchemaSkew, cause.Error(), cause)
	s.fence(record, cause)
	return s.fenceError()
}

// NewNativeDoltStoreForScopeForTest builds a registered native store for scope
// over storage, the way the factory's opener does (options first, then the
// scope), so tests outside this package can exercise stand-down against a
// store they control. Not for production use.
func NewNativeDoltStoreForScopeForTest(scope string, storage NativeStorage, opts ...NativeDoltStoreOption) *NativeDoltStore {
	store := newNativeDoltStoreForTest(storage, opts...)
	store.bindScope(scope)
	return store
}
