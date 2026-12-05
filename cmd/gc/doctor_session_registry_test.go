package main

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// registryListSpyStore records every List query the session registry issues
// and can fail or partially fail them.
type registryListSpyStore struct {
	*beads.MemStore
	queries []beads.ListQuery
	listErr error
}

func (s *registryListSpyStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	s.queries = append(s.queries, query)
	rows, err := s.MemStore.List(query)
	if err != nil {
		return nil, err
	}
	if s.listErr != nil {
		var partial *beads.PartialResultError
		if errors.As(s.listErr, &partial) {
			return rows, s.listErr
		}
		return nil, s.listErr
	}
	return rows, nil
}

// useDoctorRegistryStore makes openSessionProviderStore hand out store, or
// fail with openErr, for the rest of the test.
func useDoctorRegistryStore(t *testing.T, store beads.Store, openErr error) {
	t.Helper()
	oldOpen := openSessionProviderStore
	t.Cleanup(func() { openSessionProviderStore = oldOpen })
	openSessionProviderStore = func(string) (beads.Store, error) {
		if openErr != nil {
			return nil, openErr
		}
		return store, nil
	}
}

// createRegistryRow writes a session row for the worker agent with the given
// labels and session_name metadata (none when sessionName is empty).
func createRegistryRow(t *testing.T, store beads.Store, labels []string, sessionName string) beads.Bead {
	t.Helper()
	meta := map[string]string{"template": "worker", "agent_name": "worker", "state": "active"}
	if sessionName != "" {
		meta["session_name"] = sessionName
	}
	row, err := store.Create(beads.Bead{Type: session.BeadType, Labels: labels, Metadata: meta})
	if err != nil {
		t.Fatalf("creating session row: %v", err)
	}
	return row
}

// doctorRegistryCity returns a city path and a config with one configured
// agent, worker.
func doctorRegistryCity(t *testing.T) (string, *config.City) {
	t.Helper()
	cityPath := oneShotCLICity(t, "")
	captureCLIStorageStderr(t)
	return cityPath, &config.City{Agents: []config.Agent{{Name: "worker", MaxActiveSessions: intPtr(3)}}}
}

// The registry holds every open session row's runtime name, labeled or only
// session-typed, with s-<id> for a row that names no session, each mapped to
// its resolved template; a closed row is left out. Every list it issues is a
// live, federated read.
func TestDoctorSessionRegistryReadsOpenSessionRows(t *testing.T) {
	cityPath, cfg := doctorRegistryCity(t)
	store := &registryListSpyStore{MemStore: beads.NewMemStore()}
	createRegistryRow(t, store, []string{session.LabelSession}, "worker-gc-named")
	unnamed := createRegistryRow(t, store, []string{session.LabelSession}, "")
	createRegistryRow(t, store, nil, "worker-gc-unlabeled")
	closed := createRegistryRow(t, store, []string{session.LabelSession}, "worker-gc-closed")
	if err := store.Close(closed.ID); err != nil {
		t.Fatalf("closing session row: %v", err)
	}
	useDoctorRegistryStore(t, store, nil)

	got, err := doctorSessionRegistry(cityPath, cfg)()
	if err != nil {
		t.Fatalf("reading the session registry: %v", err)
	}
	want := map[string]string{
		"worker-gc-named":     "worker",
		"s-" + unnamed.ID:     "worker",
		"worker-gc-unlabeled": "worker",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("session registry = %v, want %v", got, want)
	}
	if len(store.queries) == 0 {
		t.Fatal("the session registry issued no List query")
	}
	for i, q := range store.queries {
		if !q.Live || q.TierMode != beads.FederatedReadTier {
			t.Errorf("List query %d = Live %v TierMode %v, want Live true TierMode %v", i, q.Live, q.TierMode, beads.FederatedReadTier)
		}
	}
}

// A registry the store cannot fully answer is an error, never a partial or
// empty map: a session missing from it would look orphaned and be stopped.
func TestDoctorSessionRegistryFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name        string
		openErr     error
		listErr     error
		wantPartial bool
	}{
		{name: "store open fails", openErr: errors.New("session store unavailable")},
		{name: "list fails", listErr: errors.New("list leg failed")},
		{name: "list is partial", listErr: &beads.PartialResultError{Op: "bd list", Err: errors.New("row 3: bad json")}, wantPartial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, cfg := doctorRegistryCity(t)
			store := &registryListSpyStore{MemStore: beads.NewMemStore(), listErr: tc.listErr}
			createRegistryRow(t, store, []string{session.LabelSession}, "worker-gc-named")
			useDoctorRegistryStore(t, store, tc.openErr)

			got, err := doctorSessionRegistry(cityPath, cfg)()
			if err == nil {
				t.Fatalf("doctorSessionRegistry() error = nil, registry = %v; want an error", got)
			}
			if got != nil {
				t.Fatalf("doctorSessionRegistry() registry = %v, want nil with the error", got)
			}
			var partial *beads.PartialResultError
			if tc.wantPartial && !errors.As(err, &partial) {
				t.Fatalf("doctorSessionRegistry() error = %v, want it to carry the *beads.PartialResultError", err)
			}
		})
	}
}
