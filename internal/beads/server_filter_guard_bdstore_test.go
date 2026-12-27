package beads_test

import (
	"bytes"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// filterIgnoringBdRows is what a bd backed by a server that ignores
// --metadata-field (and --unassigned) prints: every open row, whatever the
// read asked for.
const filterIgnoringBdRows = `[
	{"id":"bd-other","title":"title-other","status":"open","issue_type":"task","created_at":"2025-01-15T10:00:00Z","metadata":{"gc.routed_to":"pool/other"}},
	{"id":"bd-assigned","title":"title-assigned","status":"open","issue_type":"task","assignee":"someone","created_at":"2025-01-15T10:01:00Z","metadata":{"gc.routed_to":"pool/me"}},
	{"id":"bd-mine","title":"title-mine","status":"open","issue_type":"task","created_at":"2025-01-15T10:02:00Z","metadata":{"gc.routed_to":"pool/me"}},
	{"id":"bd-unrouted","title":"title-unrouted","status":"open","issue_type":"task","created_at":"2025-01-15T10:03:00Z"}
]`

// filterIgnoringBdRunner answers every bd list and bd ready with the whole
// population, ignoring the flags.
func filterIgnoringBdRunner(t *testing.T) beads.CommandRunner {
	t.Helper()
	return func(_, name string, args ...string) ([]byte, error) {
		if name == "bd" && len(args) > 0 && (args[0] == "list" || args[0] == "ready") {
			return []byte(filterIgnoringBdRows), nil
		}
		t.Fatalf("unexpected command: %s %s", name, strings.Join(args, " "))
		return nil, nil
	}
}

func bdRowIDs(rows []beads.Bead) []string {
	ids := make([]string, 0, len(rows))
	for _, b := range rows {
		ids = append(ids, b.ID)
	}
	sort.Strings(ids)
	return ids
}

func TestBdStoreListRefiltersAndWarnsOnceOnRowsOutsideThePushedMetadata(t *testing.T) {
	var notices bytes.Buffer
	// The latch is per scope, and cmd/gc builds a fresh BdStore for each
	// context-bound read: two instances over one scope still warn once.
	scope := filepath.Join(t.TempDir(), "city")
	for range 2 {
		s := beads.NewBdStore(scope, filterIgnoringBdRunner(t), beads.WithBdStoreNoticeSink(&notices))
		got, err := s.List(beads.ListQuery{Metadata: map[string]string{"gc.routed_to": "pool/me"}})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if ids := bdRowIDs(got); strings.Join(ids, ",") != "bd-assigned,bd-mine" {
			t.Fatalf("List = %v, want only the rows routed to pool/me", ids)
		}
	}
	if n := strings.Count(notices.String(), "outside the requested metadata filter"); n != 1 {
		t.Fatalf("warning fired %d times across two reads, want once:\n%s", n, notices.String())
	}
	for _, want := range []string{scope, "returned 2 rows", "gc.routed_to"} {
		if !strings.Contains(notices.String(), want) {
			t.Errorf("warning does not contain %q:\n%s", want, notices.String())
		}
	}
	for _, leak := range []string{"bd-other", "bd-mine", "bd-assigned", "bd-unrouted", "title-", "pool/", "someone"} {
		if strings.Contains(notices.String(), leak) {
			t.Errorf("warning leaks row contents %q:\n%s", leak, notices.String())
		}
	}
}

func TestBdStoreReadyReappliesTheAdvisoryPredicates(t *testing.T) {
	var notices bytes.Buffer
	s := beads.NewBdStore("/city", filterIgnoringBdRunner(t), beads.WithBdStoreNoticeSink(&notices))
	q := beads.ReadyQuery{Unassigned: true, MetadataEquals: map[string]string{"gc.routed_to": "pool/me"}}
	for range 2 {
		got, err := s.Ready(q)
		if err != nil {
			t.Fatalf("Ready: %v", err)
		}
		if ids := bdRowIDs(got); strings.Join(ids, ",") != "bd-mine" {
			t.Fatalf("Ready = %v, want only bd-mine", ids)
		}
	}
	// Limit is filled with matching rows, not cut before the filter.
	q.Limit = 1
	got, err := s.Ready(q)
	if err != nil || len(got) != 1 || got[0].ID != "bd-mine" {
		t.Fatalf("Ready(limit 1) = %v, %v; want bd-mine", bdRowIDs(got), err)
	}
	// BdStore.Ready does not push the predicates to bd, so a bd that returns
	// rows outside them is not a server ignoring a filter and is not reported.
	if strings.Contains(notices.String(), "outside the requested metadata filter") {
		t.Fatalf("Ready warned about predicates it never pushed:\n%s", notices.String())
	}
}
