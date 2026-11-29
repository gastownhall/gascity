package beads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	beadslib "github.com/steveyegge/beads"
	"github.com/steveyegge/beads/issueops"
)

// NewNativeSkippedRowsForConformance supplies the shared suite with the actual
// native store over a strict reader-role fixture. Every unprovided storage
// role is nil: any repair/write during a report fails the test immediately.
func NewNativeSkippedRowsForConformance(t *testing.T, n int, closed bool) Store {
	t.Helper()
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rows := []*beadslib.Issue{
		{ID: "sr-z", Title: "last ID first", Status: beadslib.StatusInProgress, IssueType: beadslib.TypeTask, CreatedAt: created.Add(time.Hour), Metadata: json.RawMessage(`{"gc.exclude_claimants":["reader-one"],"flag":true}`)},
		{ID: "sr-a", Title: "first ID last", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask, CreatedAt: created, Metadata: json.RawMessage(`{"retries":3}`)},
		// Native treats null metadata as empty. Do not broaden its trigger to
		// match exec's refusal of a null exclude-claimants VALUE.
		{ID: "sr-null", Title: "null remains readable", Status: beadslib.StatusOpen, IssueType: beadslib.TypeTask, CreatedAt: created, Metadata: json.RawMessage(`null`)},
	}
	values := []string{`["PRIVATE-SKIPPED-ROW"]`, `"PRIVATE-SKIPPED-ROW"`, `3`, `true`, `{PRIVATE-SKIPPED-ROW`}
	statuses := []beadslib.Status{beadslib.StatusOpen, beadslib.StatusInProgress, "blocked", "deferred", "pinned"}
	for i := range n {
		state := statuses[i%len(statuses)]
		kind := beadslib.TypeTask
		if i%3 == 2 {
			kind = beadslib.IssueType("message")
		}
		if closed {
			state = beadslib.StatusClosed
		}
		rows = append(rows, &beadslib.Issue{
			ID: fmt.Sprintf("sr-bad-%02d", i), Title: "PRIVATE-SKIPPED-ROW", Description: "PRIVATE-SKIPPED-ROW",
			Status: state, IssueType: kind, Ephemeral: i%3 == 1, CreatedAt: created, Metadata: json.RawMessage(values[i%len(values)]),
		})
	}
	storage := &nativeDoltReaderSpy{
		list: func(ctx context.Context, req issueops.ListRequest) (issueops.IssuePage, error) {
			if err := ctx.Err(); err != nil {
				return issueops.IssuePage{}, err
			}
			var page issueops.IssuePage
			for _, row := range rows {
				if req.IDFilter != "" && !strings.Contains(","+req.IDFilter+",", ","+row.ID+",") {
					continue
				}
				if req.Status != "" && req.Status != "all" && req.Status != string(row.Status) {
					continue
				}
				if !req.AllFlag && req.Status == "" && (row.Status == beadslib.StatusClosed || row.Status == "pinned") {
					continue
				}
				if suppressedListTypeForTest(req, row) {
					continue
				}
				if !req.IncludeEphemeral && !req.IncludeInfra && !req.IncludeAllTypes && row.Ephemeral {
					continue
				}
				page.Items = append(page.Items, &issueops.IssueWithCounts{Issue: cloneNativeIssueForTest(row)})
			}
			limit := 50
			if req.Limit != nil {
				limit = *req.Limit
			}
			if limit > 0 && len(page.Items) > limit {
				page.Items = page.Items[:limit]
				page.HasMore = true
			}
			return page, nil
		},
		get: func(_ context.Context, req issueops.GetRequest) (*issueops.IssueDetails, error) {
			for _, row := range rows {
				if row.ID == req.ID {
					return &issueops.IssueDetails{Issue: *cloneNativeIssueForTest(row), Revision: "0"}, nil
				}
			}
			return nil, issueops.ErrNotFound
		},
	}
	return newNativeDoltStoreForTest(storage, WithProxiedReadOnly())
}

type nativeSkippedRowsShape interface {
	SkippedRows(context.Context) (map[string]string, error)
}

func TestNativeSkippedRowsBackingFailureAndCancellation(t *testing.T) {
	for _, name := range []string{"failure", "cancel-during-read"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			failure := errors.New("unavailable backing read")
			store := newNativeDoltStoreForTest(&nativeDoltReaderSpy{
				list: func(readCtx context.Context, _ issueops.ListRequest) (issueops.IssuePage, error) {
					if name == "cancel-during-read" {
						cancel()
						return issueops.IssuePage{}, readCtx.Err()
					}
					return issueops.IssuePage{}, failure
				},
			})
			reader, ok := As[nativeSkippedRowsShape](store)
			if !ok {
				t.Fatal("native store has no skipped-row read capability")
			}
			_, err := reader.SkippedRows(ctx)
			if name == "cancel-during-read" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("SkippedRows = %v, want caller cancellation propagated into the reader", err)
				}
			} else if !errors.Is(err, failure) {
				t.Fatalf("SkippedRows = %v, want backing failure", err)
			}
		})
	}
}

func TestNativeSkippedRowsExactBatchPolicy(t *testing.T) {
	store := NewNativeSkippedRowsForConformance(t, 5, false)
	getter, ok := As[ExactBatchGetter](store)
	if !ok {
		t.Fatal("native fixture lost exact batch reads")
	}
	found, unresolved, err := getter.GetExactBatch([]string{"sr-z", "sr-a", "sr-null", "sr-bad-00", "sr-bad-04", "sr-missing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 3 || len(unresolved) != 3 || found["sr-z"].Metadata["gc.exclude_claimants"] != `["reader-one"]` {
		t.Fatalf("exact batch changed native coercion/skip policy: found=%v unresolved=%v", found, unresolved)
	}
}
