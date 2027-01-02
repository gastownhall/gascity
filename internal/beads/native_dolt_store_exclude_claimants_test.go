package beads

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	beadslib "github.com/steveyegge/beads"
)

// A native Dolt row whose stored gc.exclude_claimants is not a JSON string
// stays readable and reads as excluding every claimant: Get returns it, and a
// list read returns it beside the other rows. A stored null reads as no value.
func TestNativeDoltStoreReadsStoredExcludeClaimants(t *testing.T) {
	for _, tc := range storedExclusionCases {
		t.Run(tc.name, func(t *testing.T) {
			bead := &beadslib.Issue{
				ID: "gc-bead", Title: "bead", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask, Priority: 2,
				Metadata: json.RawMessage(tc.metadata),
			}
			good := &beadslib.Issue{
				ID: "gc-good", Title: "good", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask, Priority: 2,
				Metadata: json.RawMessage(`{"` + beadmeta.ExcludeClaimantsMetadataKey + `":"carol"}`),
			}
			storage := &nativeDoltStorageSpy{
				searchIssues: func(_ context.Context, query string, _ beadslib.IssueFilter) ([]*beadslib.Issue, error) {
					if query == bead.ID {
						return []*beadslib.Issue{bead}, nil
					}
					return []*beadslib.Issue{bead, good}, nil
				},
			}
			store := newNativeDoltStoreForTest(storage)

			got, err := store.Get(bead.ID)
			if err != nil {
				t.Fatalf("Get(%s): %v", bead.ID, err)
			}
			checkStoredExclusion(t, "native Get", got.Metadata, tc.present, tc.want)

			list, err := store.List(ListQuery{AllowScan: true})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(list) != 2 {
				t.Fatalf("List = %+v, want %s and %s", list, bead.ID, good.ID)
			}
			for _, b := range list {
				if b.ID == bead.ID {
					checkStoredExclusion(t, "native List", b.Metadata, tc.present, tc.want)
				}
			}
		})
	}
}
