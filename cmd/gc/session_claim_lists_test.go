package main

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

type claimListStore struct {
	beads.Store
	mu      sync.Mutex
	queries []beads.ListQuery
	fail    bool
}

func (s *claimListStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.mu.Lock()
	s.queries = append(s.queries, q)
	s.mu.Unlock()
	if s.fail {
		return nil, errors.New("list unavailable")
	}
	return s.Store.List(q)
}

func (s *claimListStore) resetQueries() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = nil
}

func (s *claimListStore) inProgressQueries() []beads.ListQuery {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []beads.ListQuery
	for _, q := range s.queries {
		if q.Status == "in_progress" {
			out = append(out, q)
		}
	}
	return out
}

func queryIncludesAssignee(q beads.ListQuery, id string) bool {
	return q.Assignee == id || slices.Contains(q.Assignees, id)
}

func TestSessionClaimLists(t *testing.T) {
	ids := []string{"seat-id", "seat-name", "seat-alias"}
	for _, surface := range []string{"seat", "sling", "awake"} {
		t.Run(surface, func(t *testing.T) {
			for _, assigned := range append(append([]string{}, ids...), "other", " seat-id ") {
				t.Run(fmt.Sprintf("assignee=%q", assigned), func(t *testing.T) {
					store := &claimListStore{Store: beads.NewMemStore()}
					row, err := store.Create(beads.Bead{Title: "claim", Type: "task", Assignee: assigned, Ephemeral: assigned == ids[0]})
					if err != nil {
						t.Fatal(err)
					}
					if err := store.Update(row.ID, beads.UpdateOpts{Status: stringPtr("in_progress")}); err != nil {
						t.Fatal(err)
					}
					var got bool
					err = nil
					switch surface {
					case "seat":
						legs := workLegsFromCensus(t.TempDir(), nil, cityWorkLeg{store: store}, nil)
						got, err = seatWorkFor(legs, ReleaseScope{ids: ids}).has(seatWorkQuery{scope: ReleaseScope{ids: ids}, statuses: []string{"in_progress"}})
					case "sling":
						var claims []slingInheritClaim
						claims, err = collectSlingInheritClaims(slingInheritSources{identities: ids, stores: []slingInheritReader{store}})
						got = len(claims) > 0
					case "awake":
						got, err = sessionHasAwakeAssignedWorkInStoreByIdentifiers(store, ids)
					}
					if err != nil {
						t.Fatal(err)
					}
					want := assigned == ids[0] || assigned == ids[1] || assigned == ids[2]
					if got != want {
						t.Errorf("got %v, want %v", got, want)
					}
					queries := store.inProgressQueries()
					if len(queries) == 1 && surface != "sling" && !slices.IsSorted(queries[0].Assignees) {
						t.Errorf("identities are not sorted: %v", queries[0].Assignees)
					}
					if len(queries) != 1 || queries[0].Assignee != "" || !slices.Equal(slices.Sorted(slices.Values(queries[0].Assignees)), slices.Sorted(slices.Values(ids))) || queries[0].TierMode != beads.TierBoth || (surface != "sling" && !queries[0].Live) {
						t.Errorf("in-progress lists = %+v, want one both-tier list carrying all seat identities", queries)
					}
				})
			}
			t.Run("unavailable", func(t *testing.T) {
				store := &claimListStore{Store: beads.NewMemStore(), fail: true}
				var err error
				switch surface {
				case "seat":
					legs := workLegsFromCensus(t.TempDir(), nil, cityWorkLeg{store: store}, nil)
					_, err = seatWorkFor(legs, ReleaseScope{ids: ids}).has(seatWorkQuery{scope: ReleaseScope{ids: ids}, statuses: []string{"in_progress"}})
				case "sling":
					_, err = collectSlingInheritClaims(slingInheritSources{identities: ids, stores: []slingInheritReader{store}})
				case "awake":
					_, err = sessionHasAwakeAssignedWorkInStoreByIdentifiers(store, ids)
				}
				if err == nil {
					t.Fatal("unavailable store reported no work")
				}
			})
		})
	}
}
