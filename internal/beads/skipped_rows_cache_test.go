package beads_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

func TestSkippedRowsCacheReadsTheBackingStore(t *testing.T) {
	backing := beads.NewNativeSkippedRowsForConformance(t, 1, false)
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.Prime(t.Context()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	rows, err := cache.List(beads.ListQuery{AllowScan: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == "sr-bad-00" {
			t.Fatal("fixture: the cache unexpectedly learned the unreadable row")
		}
	}
	reader := beadstest.RequireSkippedRowReader(t, cache)
	got, err := reader.SkippedRows(t.Context())
	if err != nil || !reflect.DeepEqual(got, map[string]string{"sr-bad-00": "metadata-not-object"}) {
		t.Fatalf("report must query backing storage, including the row never cached: got=%v err=%v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reader.SkippedRows(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cache lost caller cancellation: %v", err)
	}
}

func TestSkippedRowsUnsupportedDoesNotLookEmpty(t *testing.T) {
	for name, store := range map[string]beads.Store{
		"unsupported": beads.NewMemStore(),
		"non-forwarding": struct{ beads.Store }{
			beads.NewNativeSkippedRowsForConformance(t, 1, false),
		},
		"cache-over-unsupported": beads.NewCachingStoreForTest(beads.NewMemStore(), nil),
	} {
		t.Run(name, func(t *testing.T) {
			reader, ok := beads.As[beadstest.SkippedRowReader](store)
			if !ok {
				return // absence is explicitly unknown, never a successful zero
			}
			if rows, err := reader.SkippedRows(t.Context()); err == nil {
				t.Fatalf("unsupported chain returned success (%v); it must remain distinguishable from supported-empty", rows)
			}
		})
	}
}

type skippedRowsFailingBacking struct {
	beads.Store
	err error
}

func (s skippedRowsFailingBacking) SkippedRows(context.Context) (map[string]string, error) {
	return nil, s.err
}

func TestSkippedRowsCachePreservesBackingFailure(t *testing.T) {
	want := errors.New("unavailable backing report")
	cache := beads.NewCachingStoreForTest(skippedRowsFailingBacking{Store: beads.NewMemStore(), err: want}, nil)
	reader, ok := beads.As[beadstest.SkippedRowReader](cache)
	if !ok {
		t.Fatal("cache does not forward the backing capability")
	}
	if _, err := reader.SkippedRows(t.Context()); !errors.Is(err, want) {
		t.Fatalf("cache report = %v, want backing failure", err)
	}
}
