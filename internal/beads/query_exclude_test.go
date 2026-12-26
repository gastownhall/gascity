package beads

import "testing"

func TestListQueryMatchesExclusions(t *testing.T) {
	q := ListQuery{ExcludeTypes: []string{"message"}, ExcludeUnassignedLabels: []string{"chat"}}
	assigned := q
	assigned.Assignee = "worker"
	for _, tc := range []struct {
		name  string
		query ListQuery
		bead  Bead
		want  bool
	}{
		{"plain", q, Bead{Type: "task"}, true},
		{"excluded type", q, Bead{Type: "message"}, false},
		{"excluded type assigned", q, Bead{Type: "message", Assignee: "worker"}, false},
		{"excluded label", q, Bead{Type: "task", Labels: []string{"x", "chat"}}, false},
		{"excluded label assigned", q, Bead{Type: "task", Labels: []string{"chat"}, Assignee: "worker"}, true},
		{"assignee filter keeps match", assigned, Bead{Type: "task", Labels: []string{"chat"}, Assignee: "worker"}, true},
		{"assignee filter drops excluded type", assigned, Bead{Type: "message", Assignee: "worker"}, false},
		{"assignee filter drops other", assigned, Bead{Type: "task", Assignee: "other"}, false},
	} {
		if got := tc.query.Matches(tc.bead); got != tc.want {
			t.Errorf("%s: Matches = %v, want %v", tc.name, got, tc.want)
		}
	}
	if q.HasFilter() {
		t.Error("HasFilter = true for a query with only exclusions")
	}
}
