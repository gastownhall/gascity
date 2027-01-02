package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
)

func TestDispatchWakeFileReturnsGCSubpath(t *testing.T) {
	got := dispatchWakeFile("/some/city")
	want := filepath.Join("/some/city", ".gc", "dispatch-wake")
	if got != want {
		t.Errorf("dispatchWakeFile = %q, want %q", got, want)
	}
}

func TestWriteDispatchWakeFileCreatesFile(t *testing.T) {
	dir := t.TempDir()
	gc := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gc, 0o755); err != nil {
		t.Fatal(err)
	}
	writeDispatchWakeFile(dir)
	path := dispatchWakeFile(dir)
	if _, err := os.Stat(path); err != nil {
		t.Errorf("dispatch-wake file not created: %v", err)
	}
}

// TestWriteDispatchWakeFileAdvancesMtime pins that every wake is observable:
// workers detect a wake by the file's mtime changing, so a second wake on an
// existing file must move its mtime forward (ga-vnycm2.35: opening the file
// without writing left the mtime at creation time, so only the first wake was
// ever seen).
func TestWriteDispatchWakeFileAdvancesMtime(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeDispatchWakeFile(dir)
	path := dispatchWakeFile(dir)

	// Age the first wake by an hour so the second is distinguishable even by a
	// reader that compares whole-second mtimes (stat -c %Y).
	firstWake := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, firstWake, firstWake); err != nil {
		t.Fatal(err)
	}

	before := time.Now().Add(-time.Second)
	writeDispatchWakeFile(dir)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("dispatch-wake file missing after second wake: %v", err)
	}
	if got := info.ModTime(); !got.After(before) {
		t.Fatalf("second wake left mtime at %v (first wake %v), want after %v: waiting workers cannot observe it", got, firstWake, before)
	}
}

func TestWriteDispatchWakeFileNoopOnMissingCityPath(_ *testing.T) {
	// .gc/ does not exist; write must be best-effort (no panic, no error return).
	writeDispatchWakeFile("/nonexistent/city/path/that/does/not/exist")
}

// TestRunWorkflowServeFollowIgnoresOtherStoresBeadEvents pins
// gastownhall/gascity#8170: the city's event log carries every store's bead
// events, and a dispatcher that woke on all of them re-scanned its own store
// for each. Only an event of another configured store may go unheard; every
// scope whose events a prefix cannot place keeps hearing all of them.
func TestRunWorkflowServeFollowIgnoresOtherStoresBeadEvents(t *testing.T) {
	all := []string{"hq-1", "hq-wisp-2", "api-3", "gcg-4", "web-5", "web-wisp-6", "web-api-7"}
	// gcg-4 is an id no store in the config claims: a city taken back from a
	// split holds such ids in its work store. web-api is a rig whose prefix
	// begins with another rig's, so the web dispatcher hears it too.
	rigHears := []string{"gcg-4", "web-5", "web-wisp-6", "web-api-7"}
	noRoutes := func() *storageRoutes { return nil }

	for _, tc := range []struct {
		name     string
		dir      string // the dispatcher's scope, relative to the city
		agent    config.Agent
		provider string
		routes   func() *storageRoutes
		want     []string
	}{
		{name: "rig", dir: "web", want: rigHears},
		{name: "rig with a longer prefix", dir: "web-api", want: []string{"gcg-4", "web-api-7"}},
		{name: "city", want: []string{"hq-1", "hq-wisp-2", "gcg-4"}},
		{
			name: "rig on its own store because the city refuses its binding", dir: "web", want: rigHears,
			routes: func() *storageRoutes {
				return refusingStorageRoutes("infra", errors.New("unsupported [storage] shape"))
			},
		},
		{
			name: "rig that reads the graph binding", dir: "web", want: all,
			routes: func() *storageRoutes { return messagingSplitRoutes(beads.NewMemStore()) },
		},
		{
			name: "city that reads the graph binding", want: all,
			routes: func() *storageRoutes { return messagingSplitRoutes(beads.NewMemStore()) },
		},
		{name: "file store", dir: "web", provider: "file", want: all},
		{name: "scope with no known prefix", dir: "unlisted", want: all},
		{name: "custom work query", dir: "web", agent: config.Agent{WorkQuery: "bd ready --json"}, want: all},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearGCEnv(t)
			disableManagedDoltRecoveryForTest(t)
			provider := tc.provider
			if provider == "" {
				provider = "bd"
			}
			t.Setenv("GC_BEADS", provider)

			cityPath := t.TempDir()
			cityTOML := "[workspace]\nname = \"wake-city\"\nprefix = \"hq\"\n"
			siteTOML := ""
			for _, rig := range []string{"web", "api", "web-api"} {
				rigPath := filepath.Join(cityPath, rig)
				if err := os.MkdirAll(rigPath, 0o755); err != nil {
					t.Fatal(err)
				}
				cityTOML += fmt.Sprintf("\n[[rigs]]\nname = %q\nprefix = %q\n", rig, rig)
				siteTOML += fmt.Sprintf("[[rig]]\nname = %q\npath = %q\n", rig, rigPath)
			}
			writeCatalogFile(t, cityPath, "city.toml", cityTOML)
			writeCatalogFile(t, cityPath, ".gc/site.toml", siteTOML)
			t.Setenv("GC_CITY", cityPath)
			routes := noRoutes
			if tc.routes != nil {
				routes = tc.routes
			}
			seedCLIStorageRoutes(t, cityPath, routes())

			installIdleFollowLoop(t, func(string) (bool, error) { return false, nil })
			ep, err := workflowServeOpenEventsProvider(io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			stopErr := errors.New("stop serve loop")
			var heard []string
			workflowServeWaitForWake = func(eventCh <-chan workflowWatchResult, _ time.Duration, _ int) (bool, error) {
				for _, id := range all {
					ep.Record(events.Event{Type: events.BeadUpdated, Actor: "worker", Subject: id})
				}
				// Not a bead event, so it always arrives, after the ones above.
				ep.Record(events.Event{Type: events.SessionUpdated, Actor: "worker", Subject: "end"})
				deadline := time.After(30 * time.Second)
				for {
					select {
					case res := <-eventCh:
						if res.err != nil {
							return false, res.err
						}
						if res.evt.Type == events.SessionUpdated {
							return false, stopErr
						}
						heard = append(heard, res.evt.Subject)
					case <-deadline:
						return false, errors.New("the event stream never delivered the last event")
					}
				}
			}

			agent := tc.agent
			agent.Name, agent.Dir = config.ControlDispatcherAgentName, tc.dir
			err = runWorkflowServeFollow(agent, cityPath, filepath.Join(cityPath, tc.dir), agent.EffectiveWorkQuery(), nil, io.Discard)
			if !errors.Is(err, stopErr) {
				t.Fatalf("runWorkflowServeFollow err = %v, want %v", err, stopErr)
			}
			if !slices.Equal(heard, tc.want) {
				t.Errorf("the serve loop heard %v, want %v", heard, tc.want)
			}
		})
	}
}
