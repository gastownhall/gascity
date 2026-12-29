package beads_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// Exercise the two-command compatibility path with the existing pair fixtures.
func legacyListStore(run beads.CommandRunner) *beads.BdStore {
	return beads.NewBdStore("/city", legacyListRunner(run))
}

func legacyListRunner(run beads.CommandRunner) beads.CommandRunner {
	return func(d, n string, a ...string) ([]byte, error) {
		if slices.Contains(a, "--include-ephemeral") {
			return nil, errors.New("unknown flag: --include-ephemeral")
		}
		return run(d, n, a...)
	}
}

func TestBdStoreCombinedList(t *testing.T) {
	for _, tier := range []beads.TierMode{beads.TierBoth, beads.TierWisps} {
		for _, tc := range []struct {
			q     beads.ListQuery
			flags string
			calls int
		}{
			{beads.ListQuery{AllowScan: true}, "", 1},
			{beads.ListQuery{Status: "closed", Type: "task", Label: "red", Assignee: "a", ParentID: "t-1", Metadata: map[string]string{"x": "y"}}, "--status=closed --all --type=task --label=red --assignee=a --parent t-1 --metadata-field x=y", 1},
			{beads.ListQuery{IncludeClosed: true, Assignees: []string{"a"}}, "--all --assignee=a", 1},
			{beads.ListQuery{Assignees: []string{"a", "b", "a"}}, "--assignee=", 2},
		} {
			if tier == beads.TierWisps && tc.calls > 1 {
				tc.calls, tc.flags = 1, ""
			}
			q := tc.q
			q.TierMode = tier
			q.Limit = 1
			var mu sync.Mutex
			var calls []string
			s := beads.NewBdStore("/city", func(_, n string, a ...string) ([]byte, error) {
				mu.Lock()
				defer mu.Unlock()
				calls = append(calls, n+" "+strings.Join(a, " "))
				return []byte(`[{"id":"t-e","status":"open","ephemeral":true},{"id":"t-i","status":"open"},{"id":"t-n","status":"open","no_history":true}]`), nil
			})
			got, err := s.List(q)
			if err != nil || len(calls) != tc.calls {
				t.Errorf("%+v: calls %v, err %v", q, calls, err)
				continue
			}
			limit := "--limit 0"
			if tier == beads.TierBoth && tc.calls == 1 && len(q.Metadata) == 0 {
				limit = "--limit 1"
			}
			if tc.calls == 2 {
				slices.Sort(calls)
				if !strings.Contains(calls[0], "--assignee=a ") || !strings.Contains(calls[1], "--assignee=b ") {
					t.Errorf("assignee fan-out: %v", calls)
				}
			}
			for _, call := range calls {
				for _, flag := range append(strings.Fields(tc.flags), "bd list ", "--include-ephemeral", limit) {
					if !strings.Contains(call, flag) {
						t.Errorf("%s missing %s", call, flag)
					}
				}
			}
			if q.AllowScan {
				want := "t-e"
				if len(got) != 1 || got[0].ID != want {
					t.Errorf("default limit: got %v want %s", got, want)
				}
			}
		}
	}
}

func TestBdStoreCombinedListFallback(t *testing.T) {
	for _, reject := range []bool{true, false} {
		var mu sync.Mutex
		var flagged, plain, query int
		failure := errors.New("unknown flag: --other\nUsage: bd list --include-ephemeral")
		s := beads.NewBdStore("/city", func(_, _ string, a ...string) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case slices.Contains(a, "--include-ephemeral"):
				flagged++
				if reject {
					return nil, errors.New("unknown flag: --include-ephemeral")
				}
				return nil, failure
			case a[0] == "query":
				query++
				return []byte(`[{"id":"t-w","status":"open"}]`), nil
			default:
				plain++
				return []byte("[]"), nil
			}
		})
		for _, tier := range []beads.TierMode{beads.TierBoth, beads.TierWisps} {
			got, err := s.List(beads.ListQuery{AllowScan: true, TierMode: tier})
			if reject {
				if err != nil || len(got) != 1 || !got[0].Ephemeral {
					t.Errorf("fallback: %v %v", got, err)
				}
			} else if !errors.Is(err, failure) || got != nil {
				t.Errorf("failure: %v %v", got, err)
			}
		}
		if reject && (flagged != 1 || plain != 2 || query != 2) || !reject && (flagged != 2 || plain != 0 || query != 0) {
			t.Errorf("reject %v: flagged=%d plain=%d query=%d", reject, flagged, plain, query)
		}
	}
}

func TestBdStoreCombinedListFanOutFailure(t *testing.T) {
	failure := errors.New("read failed")
	store := beads.NewBdStore("/city", func(_, _ string, args ...string) ([]byte, error) {
		if slices.Contains(args, "--assignee=a") {
			return nil, errors.New("unknown flag: --include-ephemeral")
		}
		return nil, failure
	})
	rows, err := store.List(beads.ListQuery{TierMode: beads.TierBoth, Assignees: []string{"a", "b"}})
	if rows != nil || !errors.Is(err, failure) || beads.IsPartialResult(err) {
		t.Fatalf("List = %v, %v", rows, err)
	}
}

func TestBdStoreCombinedListPartialParse(t *testing.T) {
	store := beads.NewBdStore("/city", func(_, _ string, _ ...string) ([]byte, error) {
		return []byte(`[{"id":"t-e","status":"open","ephemeral":true},{"id":"t-bad","created_at":"bad"}]`), nil
	})
	rows, err := store.List(beads.ListQuery{TierMode: beads.TierWisps, AllowScan: true})
	if len(rows) != 1 || rows[0].ID != "t-e" || !beads.IsPartialResult(err) {
		t.Fatalf("List = %v, %v", rows, err)
	}
}
