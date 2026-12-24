package beads_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// bdExcludeRunner answers the bd reads of one List with exclusions and records
// their arguments. byAssignee is bd count's --by-assignee answer.
type bdExcludeRunner struct {
	mu       sync.Mutex
	calls    [][]string
	count    string
	countErr error
}

func (r *bdExcludeRunner) run(_, _ string, args ...string) ([]byte, error) {
	r.mu.Lock()
	r.calls = append(r.calls, slices.Clone(args))
	r.mu.Unlock()
	switch {
	case args[0] == "count":
		return []byte(r.count), r.countErr
	case args[0] == "list" && slices.Contains(args, "--assignee=worker"):
		return []byte(`[{"id":"bd-2","title":"assigned chat","status":"open","issue_type":"task","assignee":"worker","labels":["chat"]}]`), nil
	case args[0] == "list":
		return []byte(`[{"id":"bd-1","title":"work","status":"open","issue_type":"task"}]`), nil
	default:
		return []byte(`[]`), nil
	}
}

// commands is the recorded calls of one bd subcommand, each joined by spaces.
func (r *bdExcludeRunner) commands(verb string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, args := range r.calls {
		if args[0] == verb {
			out = append(out, strings.Join(args, " ")+" ")
		}
	}
	return out
}

func censusQuery() beads.ListQuery {
	return beads.ListQuery{
		Status:                  "open",
		TierMode:                beads.TierBoth,
		Live:                    true,
		SkipLabels:              true,
		ExcludeTypes:            []string{"message"},
		ExcludeUnassignedLabels: []string{"chat"},
	}
}

func listedIDs(rows []beads.Bead) []string {
	var ids []string
	for _, b := range rows {
		ids = append(ids, b.ID)
	}
	slices.Sort(ids)
	return ids
}

const onlyUnassignedCount = `{"groups":[{"count":3,"group":"(unassigned)"}],"total":3}`

func TestBdStoreListPassesExclusionsToBd(t *testing.T) {
	r := &bdExcludeRunner{count: onlyUnassignedCount}
	s := beads.NewBdStore("/city", r.run, beads.WithBdStoreListSkipLabels(true))
	got, err := s.List(censusQuery())
	if err != nil {
		t.Fatal(err)
	}
	if ids := listedIDs(got); !slices.Equal(ids, []string{"bd-1"}) {
		t.Fatalf("ids = %v, want [bd-1]", ids)
	}

	lists := r.commands("list")
	if len(lists) != 1 {
		t.Fatalf("bd list calls = %q, want 1", lists)
	}
	for _, want := range []string{" --exclude-type=message ", " --exclude-label=chat "} {
		if !strings.Contains(lists[0], want) {
			t.Errorf("bd list = %q, want%q", lists[0], want)
		}
	}
	// bd refuses --skip-labels together with --exclude-label.
	if strings.Contains(lists[0], "--skip-labels") {
		t.Errorf("bd list = %q, want no --skip-labels", lists[0])
	}
	queries := r.commands("query")
	if len(queries) != 1 || !strings.Contains(queries[0], "type!=message") {
		t.Errorf("bd query calls = %q, want one with type!=message", queries)
	}
	counts := r.commands("count")
	if len(counts) != 1 {
		t.Fatalf("bd count calls = %q, want 1", counts)
	}
	// Without --include-infra bd count skips no-history rows, which bd list
	// reads: an assigned one would drop out of the answer unnoticed.
	for _, want := range []string{" --status=open ", " --label=chat ", " --by-assignee ", " --include-infra "} {
		if !strings.Contains(counts[0], want) {
			t.Errorf("bd count = %q, want%q", counts[0], want)
		}
	}
}

func TestBdStoreListReadsAssignedRowsOfAnExcludedLabel(t *testing.T) {
	r := &bdExcludeRunner{count: `{"groups":[{"count":3,"group":"(unassigned)"},{"count":1,"group":"worker"}],"total":4}`}
	s := beads.NewBdStore("/city", r.run)
	got, err := s.List(censusQuery())
	if err != nil {
		t.Fatal(err)
	}
	if ids := listedIDs(got); !slices.Equal(ids, []string{"bd-1", "bd-2"}) {
		t.Fatalf("ids = %v, want [bd-1 bd-2]", ids)
	}
	var assigned []string
	for _, cmd := range r.commands("list") {
		if strings.Contains(cmd, " --assignee=worker ") {
			assigned = append(assigned, cmd)
		}
	}
	if len(assigned) != 1 || !strings.Contains(assigned[0], " --label=chat ") || strings.Contains(assigned[0], "--exclude-label") {
		t.Fatalf("assigned reads = %q, want one by label and assignee without --exclude-label", assigned)
	}
}

func TestBdStoreListFailsWhenAssignedRowsCannotBeRead(t *testing.T) {
	for name, r := range map[string]*bdExcludeRunner{
		"count fails":      {countErr: errors.New("boom")},
		"count unreadable": {count: `not json`},
	} {
		s := beads.NewBdStore("/city", r.run)
		if got, err := s.List(censusQuery()); err == nil {
			t.Errorf("%s: List = %v, want an error", name, listedIDs(got))
		}
	}
}

func TestBdStoreListWithAssigneeNeedsNoLabelExclusion(t *testing.T) {
	r := &bdExcludeRunner{}
	s := beads.NewBdStore("/city", r.run)
	q := censusQuery()
	q.Assignee = "worker"
	got, err := s.List(q)
	if err != nil {
		t.Fatal(err)
	}
	if ids := listedIDs(got); !slices.Equal(ids, []string{"bd-2"}) {
		t.Fatalf("ids = %v, want [bd-2]", ids)
	}
	if counts := r.commands("count"); len(counts) != 0 {
		t.Errorf("bd count calls = %q, want none", counts)
	}
	for _, cmd := range r.commands("list") {
		if strings.Contains(cmd, "--exclude-label") {
			t.Errorf("bd list = %q, want no --exclude-label on an assignee read", cmd)
		}
	}
}

func TestBdStoreListReadsARowWithTwoExcludedLabelsOnce(t *testing.T) {
	r := &bdExcludeRunner{count: `{"groups":[{"count":1,"group":"worker"}],"total":1}`}
	s := beads.NewBdStore("/city", r.run)
	q := censusQuery()
	// The durable tier alone: TierBoth's merge would drop a repeat by itself.
	q.TierMode = beads.TierIssues
	q.ExcludeUnassignedLabels = []string{"chat", "log"}
	got, err := s.List(q)
	if err != nil {
		t.Fatal(err)
	}
	if ids := listedIDs(got); !slices.Equal(ids, []string{"bd-1", "bd-2"}) {
		t.Fatalf("ids = %v, want [bd-1 bd-2]", ids)
	}
}
