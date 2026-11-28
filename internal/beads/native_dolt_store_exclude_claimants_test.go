package beads

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	beadslib "github.com/steveyegge/beads"
)

// A native Dolt row whose gc.exclude_claimants is not a JSON string fails Get
// with ErrMetadataParse (never ErrNotFound or a coerced value), and a list
// read omits it while returning the other rows.
func TestNativeDoltStoreRejectsNonStringExcludeClaimants(t *testing.T) {
	for _, value := range []string{`42`, `["alice","bob"]`, `true`, `null`} {
		t.Run(value, func(t *testing.T) {
			bad := &beadslib.Issue{
				ID: "gc-bad", Title: "bad", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask, Priority: 2,
				Metadata: json.RawMessage(`{"` + beadmeta.ExcludeClaimantsMetadataKey + `":` + value + `}`),
			}
			good := &beadslib.Issue{
				ID: "gc-good", Title: "good", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask, Priority: 2,
				Metadata: json.RawMessage(`{"` + beadmeta.ExcludeClaimantsMetadataKey + `":"alice"}`),
			}
			storage := &nativeDoltStorageSpy{
				searchIssues: func(_ context.Context, query string, _ beadslib.IssueFilter) ([]*beadslib.Issue, error) {
					if query == bad.ID {
						return []*beadslib.Issue{bad}, nil
					}
					return []*beadslib.Issue{bad, good}, nil
				},
			}
			store := newNativeDoltStoreForTest(storage)

			got, err := store.Get(bad.ID)
			if !errors.Is(err, ErrMetadataParse) {
				t.Fatalf("Get(%s) = %+v, %v; want an error wrapping ErrMetadataParse", bad.ID, got.Metadata, err)
			}
			if errors.Is(err, ErrNotFound) {
				t.Fatalf("Get(%s) error %v reads as ErrNotFound; the bead exists", bad.ID, err)
			}

			list, err := store.List(ListQuery{AllowScan: true})
			if err != nil && !errors.Is(err, ErrMetadataParse) {
				t.Fatalf("List: %v", err)
			}
			if len(list) != 1 || list[0].ID != good.ID || list[0].Metadata[beadmeta.ExcludeClaimantsMetadataKey] != "alice" {
				t.Fatalf("List = %+v, want only %s with its exclusion", list, good.ID)
			}
		})
	}
}
