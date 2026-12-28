package beads

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	beadslib "github.com/steveyegge/beads"
	"github.com/steveyegge/beads/issueops"
)

// filterIgnoringIssue is one row of a backend that ignores the metadata and
// assignee predicates a read pushes (the Beads Cloud fail-open defect).
func filterIgnoringIssue(id, routedTo, assignee string, minute int) *beadslib.Issue {
	meta := map[string]string{}
	if routedTo != "" {
		meta["gc.routed_to"] = routedTo
	}
	raw, _ := json.Marshal(meta)
	return &beadslib.Issue{
		ID:        id,
		Title:     "title-" + id,
		Status:    beadslib.StatusOpen,
		IssueType: beadslib.TypeTask,
		Priority:  2,
		Assignee:  assignee,
		CreatedAt: time.Date(2026, 12, 1, 0, minute, 0, 0, time.UTC),
		Metadata:  json.RawMessage(raw),
	}
}

// filterIgnoringPopulation puts the matching rows BEHIND the rows a correct
// server would have excluded, so a bounded read that counted before filtering
// would come back short.
func filterIgnoringPopulation() []*beadslib.Issue {
	var issues []*beadslib.Issue
	for i := range 6 {
		issues = append(issues, filterIgnoringIssue(fmt.Sprintf("gc-other-%d", i), "pool/other", "", i))
	}
	issues = append(issues, filterIgnoringIssue("gc-assigned", "pool/me", "someone", 10))
	for i := range 3 {
		issues = append(issues, filterIgnoringIssue(fmt.Sprintf("gc-mine-%d", i), "pool/me", "", 20+i))
	}
	return issues
}

func filterIgnoringReader() *nativeDoltReaderSpy {
	ready := &orderedReadyFixture{issues: filterIgnoringPopulation()}
	return &nativeDoltReaderSpy{
		ready: ready.ready,
		list: func(_ context.Context, _ issueops.ListRequest) (issueops.IssuePage, error) {
			var page []*issueops.IssueWithCounts
			for _, issue := range filterIgnoringPopulation() {
				page = append(page, &issueops.IssueWithCounts{Issue: issue})
			}
			return issueops.IssuePage{Items: page}, nil
		},
	}
}

func filterIgnoringStore(t *testing.T) (*NativeDoltStore, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	store := newNativeDoltStoreForTest(filterIgnoringReader())
	store.idPrefix = "gcscope"
	store.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	return store, &logs
}

var routedToMe = ReadyQuery{Unassigned: true, MetadataEquals: map[string]string{"gc.routed_to": "pool/me"}}

func TestNativeDoltStoreReadyRefiltersRowsAServerReturnsOutsideThePushedFilter(t *testing.T) {
	store, logs := filterIgnoringStore(t)
	got, err := store.Ready(routedToMe)
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	want := []string{"gc-mine-0", "gc-mine-1", "gc-mine-2"}
	if ids := sortedIDs(got); !reflect.DeepEqual(ids, want) {
		t.Fatalf("Ready = %v, want only %v", ids, want)
	}
	if strings.Count(logs.String(), "outside the requested metadata filter") != 1 {
		t.Fatalf("want exactly one warning, got logs:\n%s", logs.String())
	}
	assertServerFilterLogNamesNoRowContents(t, logs.String(), 7)
}

func TestNativeDoltStoreServerFilterWarningFiresOncePerStore(t *testing.T) {
	store, logs := filterIgnoringStore(t)
	for range 2 {
		if _, err := store.Ready(routedToMe); err != nil {
			t.Fatalf("Ready: %v", err)
		}
	}
	if _, err := store.List(ListQuery{Metadata: map[string]string{"gc.routed_to": "pool/me"}}); err != nil {
		t.Fatalf("List: %v", err)
	}
	if n := strings.Count(logs.String(), "outside the requested metadata filter"); n != 1 {
		t.Fatalf("warning fired %d times across three reads, want once:\n%s", n, logs.String())
	}
	assertServerFilterLogNamesNoRowContents(t, logs.String(), 7)
}

func TestNativeDoltStoreListRefiltersAndWarnsOnRowsOutsideThePushedMetadata(t *testing.T) {
	store, logs := filterIgnoringStore(t)
	got, err := store.List(ListQuery{Metadata: map[string]string{"gc.routed_to": "pool/me"}})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	want := []string{"gc-assigned", "gc-mine-0", "gc-mine-1", "gc-mine-2"}
	if ids := sortedIDs(got); !reflect.DeepEqual(ids, want) {
		t.Fatalf("List = %v, want only %v", ids, want)
	}
	if strings.Count(logs.String(), "outside the requested metadata filter") != 1 {
		t.Fatalf("want exactly one warning, got logs:\n%s", logs.String())
	}
	assertServerFilterLogNamesNoRowContents(t, logs.String(), 6)
}

func TestNativeDoltStoreReadyOrderedBackfillsPastRowsOutsideThePushedFilter(t *testing.T) {
	for _, order := range []ReadyOrder{ReadyOrderCanonical, ReadyOrderOldest} {
		store, _ := filterIgnoringStore(t)
		q := routedToMe
		q.Limit = 2
		got, ordered, err := store.ReadyOrdered(q, order)
		if err != nil {
			t.Fatalf("ReadyOrdered: %v", err)
		}
		if !ordered {
			t.Fatal("ordered = false")
		}
		if ids := readyRowIDs(got); !reflect.DeepEqual(ids, []string{"gc-mine-0", "gc-mine-1"}) {
			t.Fatalf("ReadyOrdered(%v) = %v, want the first two matching rows", order, ids)
		}
	}
}

// On a server that honors the filter, the re-filter drops nothing and says
// nothing.
func TestNativeDoltStoreServerFilterIsSilentOnACorrectServer(t *testing.T) {
	var logs bytes.Buffer
	fixture := &orderedReadyFixture{issues: []*beadslib.Issue{filterIgnoringIssue("gc-mine", "pool/me", "", 1)}}
	store := newNativeDoltStoreForTest(&nativeDoltReaderSpy{ready: fixture.ready})
	store.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	got, err := store.Ready(routedToMe)
	if err != nil || len(got) != 1 {
		t.Fatalf("Ready = %v, %v; want the one row", got, err)
	}
	if logs.Len() != 0 {
		t.Fatalf("unexpected warning on a correct server:\n%s", logs.String())
	}
}

// assertServerFilterLogNamesNoRowContents pins the warning's contract: the
// scope, the dropped count and the key, and no row contents at all (no bead
// id, title or metadata value).
func assertServerFilterLogNamesNoRowContents(t *testing.T, logged string, dropped int) {
	t.Helper()
	for _, want := range []string{"server for gcscope", fmt.Sprintf("returned %d rows", dropped), "gc.routed_to"} {
		if !strings.Contains(logged, want) {
			t.Errorf("warning does not contain %q:\n%s", want, logged)
		}
	}
	for _, leak := range []string{"gc-other", "gc-mine", "gc-assigned", "title-", "pool/me", "pool/other", "someone"} {
		if strings.Contains(logged, leak) {
			t.Errorf("warning leaks row contents %q:\n%s", leak, logged)
		}
	}
}
