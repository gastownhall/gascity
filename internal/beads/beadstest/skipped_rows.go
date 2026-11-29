package beadstest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// SkippedRowReader is the test-side shape of the optional read capability.
// Tests can compile and fail on absence before the production type exists.
type SkippedRowReader interface {
	SkippedRows(context.Context) (map[string]string, error)
}

// RequireSkippedRowReader reaches the canonical capability via its registered
// readProbe. Using the registry preserves the production interface's exact
// identity at the fail-closed class gate, without requiring an undefined type
// in a test-first commit. The builder registers SkippedRowReporter normally.
func RequireSkippedRowReader(t *testing.T, store beads.Store) SkippedRowReader {
	t.Helper()
	for _, p := range capabilityProbes {
		if p.name != "SkippedRowReporter" {
			continue
		}
		if !p.readable {
			t.Fatal("SkippedRowReporter must be a readProbe, available through ReaderAs")
		}
		v, ok := p.look(store)
		if !ok {
			t.Fatalf("SkippedRowReporter is unavailable through beads.As on %T", store)
		}
		reader, ok := v.(SkippedRowReader)
		if !ok {
			t.Fatalf("SkippedRowReporter has incompatible contract: %T", v)
		}
		return reader
	}
	t.Fatal("SkippedRowReporter has no registered capability readProbe")
	return nil
}

// RunSkippedRowReaderTests is the common exec/native reporting contract.
// The fixture has two readable live rows and n unreadable rows, optionally
// closed; the provider owns its differing unreadability trigger.
func RunSkippedRowReaderTests(t *testing.T, fixture func(*testing.T, int, bool) beads.Store, token string) {
	t.Helper()
	for _, tc := range []struct {
		name   string
		n      int
		closed bool
	}{
		{name: "readable-only"},
		{name: "mixed", n: 3},
		{name: "closed-only-unreadable", n: 3, closed: true},
		{name: "uncapped", n: 63},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := fixture(t, tc.n, tc.closed)
			reader, ok := beads.As[SkippedRowReader](store)
			if !ok {
				t.Fatalf("%T has no skipped-row read capability", store)
			}
			before, err := store.List(beads.ListQuery{AllowScan: true, TierMode: beads.TierBoth})
			if err != nil {
				t.Fatalf("List before report: %v", err)
			}
			got, err := reader.SkippedRows(t.Context())
			if err != nil {
				t.Fatalf("SkippedRows: %v", err)
			}
			want := map[string]string{}
			if !tc.closed {
				for i := range tc.n {
					want[fmt.Sprintf("sr-bad-%02d", i)] = token
				}
			}
			if len(got) != len(want) || !reflect.DeepEqual(nonNilSkippedRows(got), want) {
				t.Errorf("SkippedRows = %v, want exact ID/token pairs %v", got, want)
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			for _, forbidden := range []string{"PRIVATE-SKIPPED-ROW", beadmeta.ExcludeClaimantsMetadataKey, "private-key", "unmarshaling", "must be a string"} {
				if strings.Contains(string(raw), forbidden) {
					t.Errorf("report leaks %q: %s", forbidden, raw)
				}
			}
			after, err := store.List(beads.ListQuery{AllowScan: true, TierMode: beads.TierBoth})
			if err != nil || !reflect.DeepEqual(after, before) {
				t.Errorf("report changed List: before=%+v after=%+v err=%v", before, after, err)
			}
		})
	}
	t.Run("canceled", func(t *testing.T) {
		store := fixture(t, 1, false)
		reader, ok := beads.As[SkippedRowReader](store)
		if !ok {
			t.Fatalf("%T has no skipped-row read capability", store)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := reader.SkippedRows(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("SkippedRows(canceled) = %v, want context.Canceled", err)
		}
	})
}

func nonNilSkippedRows(rows map[string]string) map[string]string {
	if rows == nil {
		return map[string]string{}
	}
	return rows
}

// CheckSkippedRowsListBaseline compares every public bead field, survivor and
// position to a snapshot recorded before any provider/helper changes. Update
// only with bazel run against the pinned pre-change implementation.
func CheckSkippedRowsListBaseline(t *testing.T, store beads.Store, path string, update bool) {
	t.Helper()
	rows, err := store.List(beads.ListQuery{AllowScan: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("List baseline: %v", err)
	}
	raw, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	if update {
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(want) {
		t.Fatalf("List differs from its recorded pre-change baseline %s:\n%s", path, raw)
	}
}
