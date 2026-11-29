package beadstest

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/rollout/gate"
)

// reachOnlyStore exposes a read capability and records all Store mutations.
// Transactions fail immediately because the delegate's Tx would bypass the
// recording wrapper.
type reachOnlyStore struct {
	*RecordingStore
	t *testing.T
}

func (*reachOnlyStore) Count(context.Context, beads.ListQuery, ...string) (int, error) {
	return 0, nil
}

func (s *reachOnlyStore) Tx(string, func(beads.Tx) error) error {
	s.t.Fatal("reach conformance opened a write transaction")
	return nil
}

func TestClassHandleReachConformanceDoesNotWrite(t *testing.T) {
	store := &reachOnlyStore{RecordingStore: NewRecordingStore(nil), t: t}
	t.Cleanup(func() {
		if calls := store.Calls(); len(calls) != 0 {
			t.Errorf("reach conformance mutated its read-only fixture: %+v", calls)
		}
	})
	if _, ok := beads.As[beads.Counter](store); !ok {
		t.Fatal("fixture: read capability is absent")
	}
	RunClassHandleReachConformance(t, func(*testing.T) beads.Store { return store })
}

func TestClassHandleReachConformanceReportsHiddenCapability(t *testing.T) {
	store := &reachOnlyStore{RecordingStore: NewRecordingStore(nil), t: t}
	opaque := struct{ beads.Store }{store}
	var got recordedErrors
	checkHandleCapabilities(&got, store, map[string]beads.Store{"opaque": opaque})
	checkReaderCapabilities(&got, store, map[string]beads.FederatedReader{"opaque": FederatedLeg(opaque)})
	for _, want := range []string{
		"opaque handle, Counter: found = false, the store's = true",
		"opaque reader, Counter: found = false, the store's = true",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("reach conformance reported %q, want %q among them", got, want)
		}
	}
}

func TestClassHandleCapabilityConformanceMemStore(t *testing.T) {
	RunClassHandleCapabilityConformance(t, func(*testing.T) beads.Store { return beads.NewMemStore() })
}

func TestClassHandleCapabilityConformanceCachingStore(t *testing.T) {
	RunClassHandleCapabilityConformance(t, func(*testing.T) beads.Store {
		return beads.NewCachingStoreForTest(beads.NewMemStore(), nil)
	})
}

func TestClassHandleCapabilityConformanceFileStore(t *testing.T) {
	RunClassHandleCapabilityConformance(t, func(t *testing.T) beads.Store {
		s, err := beads.OpenFileStore(fsys.OSFS{}, filepath.Join(t.TempDir(), "beads.json"))
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

func TestClassHandleCapabilityConformanceSQLiteStore(t *testing.T) {
	RunClassHandleCapabilityConformance(t, openSQLite)
}

// The conformance over stores stamped require: ResolveConditionalWriter
// through every handle and leg layer must find the stamp and answer the
// store's writer, not read an unset mode and answer none (a fenced write that
// silently became unconditional).
func TestClassHandleCapabilityConformanceRequireMemStore(t *testing.T) {
	RunClassHandleCapabilityConformance(t, func(t *testing.T) beads.Store {
		return stampRequire(t, "MemStore", beads.NewMemStore())
	})
}

func TestClassHandleCapabilityConformanceRequireSQLiteStore(t *testing.T) {
	RunClassHandleCapabilityConformance(t, func(t *testing.T) beads.Store {
		return stampRequire(t, "SQLiteStore", openSQLite(t))
	})
}

func openSQLite(t *testing.T) beads.Store {
	t.Helper()
	s, err := beads.OpenSQLiteStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenSQLiteStore: %v", err)
	}
	return s
}

func stampRequire(t *testing.T, kind string, s beads.Store) beads.Store {
	t.Helper()
	if err := beads.StampOpenedStore(s, kind, gate.Require, false, nil, nil); err != nil {
		t.Fatalf("StampOpenedStore(%s, require): %v", kind, err)
	}
	if w, _, err := beads.ResolveConditionalWriter(s); err != nil || w == nil {
		t.Fatalf("fixture: %s stamped require resolves %v, %v; want its writer", kind, w, err)
	}
	return s
}

func TestSingleStoreMintsEveryClassOverOneStore(t *testing.T) {
	mem := beads.NewMemStore()
	c := SingleStore(mem)
	all := c.All()
	if len(all) != 6 {
		t.Fatalf("SingleStore has %d classes, want 6", len(all))
	}
	for class, h := range all {
		if !beads.SameStore(h, mem) {
			t.Errorf("%s: not over the given store", class)
		}
	}
	if c.Graph.Raw() != beads.Store(mem) || c.Nudges.Raw() != beads.Store(mem) {
		t.Fatal("a handle wraps a different store")
	}
}

// recordedErrors is an errorReporter that keeps what the conformance reports.
type recordedErrors []string

func (*recordedErrors) Helper() {}

func (r *recordedErrors) Errorf(format string, args ...any) {
	*r = append(*r, fmt.Sprintf(format, args...))
}

// TestConformanceCatchesAHiddenCapability: the conformance fails a handle
// that hides a capability its store has, and passes the handles it mints.
func TestConformanceCatchesAHiddenCapability(t *testing.T) {
	mem := beads.NewMemStore()
	if _, ok := beads.As[beads.ConditionalWriter](mem); !ok {
		t.Fatal("fixture: MemStore is no ConditionalWriter")
	}
	var got recordedErrors
	checkHandleCapabilities(&got, mem, SingleStore(mem).All())
	if len(got) != 0 {
		t.Fatalf("the minted handles over a MemStore: %q", got)
	}
	// A wrapper that is not a class layer stops As: the capability is hidden.
	checkHandleCapabilities(&got, mem, map[string]beads.Store{"opaque": struct{ beads.Store }{mem}})
	const want = "opaque handle, ConditionalWriter: found = false, the store's = true"
	if !slices.Contains(got, want) {
		t.Fatalf("the conformance over a handle that hides ConditionalWriter reported %q, want %q among them", got, want)
	}
}

func TestClassHandleCapabilityConformanceBdStore(t *testing.T) {
	RunClassHandleCapabilityConformance(t, func(*testing.T) beads.Store { return NewFakeBd().NewBdStore() })
}
