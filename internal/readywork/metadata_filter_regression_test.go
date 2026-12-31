package readywork

import (
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// TestReadReappliesPushedPredicatesOverAStoreThatIgnoresThem is the regression
// for a bead server that ignores the metadata and unassigned predicates a
// ready read pushes and fails open (the Beads Cloud defect). `gc ready` is the
// federated reader a routed work query runs, so a row routed to another agent,
// or already assigned, must never reach its answer, bounded or not.
func TestReadReappliesPushedPredicatesOverAStoreThatIgnoresThem(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	row := func(id, routedTo, assignee string, minute int) beads.Bead {
		return beads.Bead{
			ID: id, Title: id, Status: "open", Type: "task", Assignee: assignee,
			CreatedAt: base.Add(time.Duration(minute) * time.Minute),
			Metadata:  map[string]string{"gc.routed_to": routedTo},
		}
	}
	// The matching rows sit behind the rows a correct server would exclude.
	rows := []beads.Bead{
		row("gc-other-1", "pool/other", "", 1),
		row("gc-other-2", "pool/other", "", 2),
		row("gc-assigned", "pool/me", "someone", 3),
		row("gc-mine-1", "pool/me", "", 4),
		row("gc-mine-2", "pool/me", "", 5),
	}
	for _, limit := range []int{0, 1} {
		legs := []Leg{testLeg("city", ignoringStore{beads.NewMemStoreFrom(0, rows, nil)})}
		got, err := Read(legs, Query{
			Unassigned:     true,
			MetadataFields: []string{"gc.routed_to=pool/me"},
			Sort:           SortOldest,
			Limit:          limit,
		})
		if err != nil {
			t.Fatalf("Read(limit %d): %v", limit, err)
		}
		ids := make([]string, 0, len(got))
		for _, b := range got {
			ids = append(ids, b.ID)
		}
		want := []string{"gc-mine-1", "gc-mine-2"}
		if limit > 0 {
			want = want[:limit]
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("Read(limit %d) = %v, want only %v", limit, ids, want)
		}
	}
}
