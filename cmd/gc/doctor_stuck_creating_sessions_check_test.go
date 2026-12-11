package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/storeref"
)

// stuckCreatingSessionBead builds a session bead in the given state whose
// pending-create attempt began startedAgo before now. claim sets the
// pending_create_claim lease flag the controller stamps while a create is in
// flight.
func stuckCreatingSessionBead(id, template, state string, startedAgo time.Duration, claim bool) beads.Bead {
	started := time.Now().Add(-startedAgo).UTC()
	meta := map[string]string{
		"template":                  template,
		"state":                     state,
		"session_name":              id,
		"pending_create_started_at": started.Format(time.RFC3339),
	}
	if claim {
		meta["pending_create_claim"] = "true"
	}
	return beads.Bead{ID: id, Status: "open", Type: "session", Labels: []string{"gc:session"}, CreatedAt: started, Metadata: meta}
}

func stuckCreatingRoutedBead(id, routedTo, assignee string) beads.Bead {
	return beads.Bead{
		ID:       id,
		Title:    "routed work " + id,
		Type:     "task",
		Status:   "open",
		Assignee: assignee,
		Metadata: map[string]string{"gc.routed_to": routedTo},
	}
}

// stuckCreatingOver is the check over the stores open serves by path: the
// city's Stores are minted the way the doctor registration mints them
// (cliCityStores, over cityDir), so the routes a test seeds for cityDir decide
// where each class resolves.
func stuckCreatingOver(cfg *config.City, cityDir string, open func(string) (beads.Store, error)) *stuckCreatingSessionsCheck {
	return newStuckCreatingSessionsCheck(cfg, cityDir, func(rigs []config.Rig, canceled func() bool) (storeref.Stores, map[string]error, error) {
		return cliCityStores(cityDir, cfg, rigs, open, canceled)
	})
}

// stuckCreatingByPath serves stores by path and refuses any other path.
func stuckCreatingByPath(stores map[string]beads.Store) func(string) (beads.Store, error) {
	return func(path string) (beads.Store, error) {
		store, ok := stores[path]
		if !ok {
			return nil, fmt.Errorf("unexpected store path %q", path)
		}
		return store, nil
	}
}

// stuckCreatingUnsplit is the check over one store that holds every class: a
// city that relocates nothing, with no rigs.
func stuckCreatingUnsplit(t *testing.T, cfg *config.City, cityDir string, store beads.Store) *stuckCreatingSessionsCheck {
	t.Helper()
	seedNoRoutes(t, cityDir)
	return stuckCreatingOver(cfg, cityDir, stuckCreatingByPath(map[string]beads.Store{cityDir: store}))
}

func stuckCreatingBuilderConfig() *config.City {
	return &config.City{Agents: []config.Agent{{Name: "builder", Dir: "gascity"}}}
}

// stuckCreatingRigConfig is a city with rigs repo and other, a builder in each
// and a city-scoped mayor.
func stuckCreatingRigConfig(repoDir, otherDir string) *config.City {
	return &config.City{
		Agents: []config.Agent{{Name: "builder", Dir: "repo"}, {Name: "builder", Dir: "other"}, {Name: "mayor"}},
		Rigs:   []config.Rig{{Name: "repo", Path: repoDir}, {Name: "other", Path: otherDir}},
	}
}

// stuckCreatingFailingReadStore fails every List the predicate selects and
// delegates the rest, so a test can break exactly one of the check's reads.
type stuckCreatingFailingReadStore struct {
	beads.Store
	fail func(beads.ListQuery) bool
}

func (s *stuckCreatingFailingReadStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if s.fail(q) {
		return nil, errors.New("dolt unreachable")
	}
	return s.Store.List(q)
}

func TestStuckCreatingSessionsCheckWarnsOnAbandonedCreate(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "gascity/builder", "creating", 72*time.Hour, true),
		stuckCreatingRoutedBead("GA-1", "gascity/builder", ""),
		stuckCreatingRoutedBead("GA-2", "gascity/builder", ""),
		stuckCreatingRoutedBead("GA-3", "gascity/builder", "someone-else"),
		stuckCreatingRoutedBead("GA-4", "gascity/pm", ""),
	}, nil)

	result := stuckCreatingUnsplit(t, stuckCreatingBuilderConfig(), cityDir, store).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning: %#v", result.Status, result)
	}
	// doctor prints Message always and Details only under -v, so the facts the
	// operator needs without a flag must be in the Message.
	for _, want := range []string{"SESS-1", "stuck in creating", "3d", "2 unclaimed routed bead(s)"} {
		if !strings.Contains(result.Message, want) {
			t.Errorf("message missing %q: %s", want, result.Message)
		}
	}
	if !strings.Contains(result.FixHint, "gc session close") {
		t.Errorf("fix hint = %q, want it to name gc session close", result.FixHint)
	}
}

func TestStuckCreatingSessionsCheckReportsZeroRoutedWithoutClaimingStarvation(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "gascity/builder", "creating", 72*time.Hour, true),
	}, nil)

	result := stuckCreatingUnsplit(t, stuckCreatingBuilderConfig(), cityDir, store).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning (an orphaned record is still a fault): %#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "0 unclaimed routed bead(s)") {
		t.Errorf("message = %q, want the measured zero", result.Message)
	}
	everything := strings.ToLower(result.Message + "\n" + strings.Join(result.Details, "\n") + "\n" + result.FixHint)
	if strings.Contains(everything, "starv") {
		t.Errorf("report claims starvation with no routed work behind the session:\n%s", everything)
	}
}

func TestStuckCreatingSessionsCheckOKWhenCreateWithinBound(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "gascity/builder", "creating", 10*time.Second, true),
		stuckCreatingRoutedBead("GA-1", "gascity/builder", ""),
	}, nil)

	result := stuckCreatingUnsplit(t, stuckCreatingBuilderConfig(), cityDir, store).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want ok (a create inside its bound is normal): %#v", result.Status, result)
	}
}

func TestStuckCreatingSessionsCheckOKWhileStartLeaseIsHeld(t *testing.T) {
	cityDir := t.TempDir()
	// Past the one-minute staleness bound but inside the ten-minute
	// never-started lease: the reconciler still protects this create, so a
	// check that tested staleness alone would cry wolf on a busy start queue.
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "gascity/builder", "creating", 5*time.Minute, true),
	}, nil)

	result := stuckCreatingUnsplit(t, stuckCreatingBuilderConfig(), cityDir, store).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want ok (pending-create lease still held): %#v", result.Status, result)
	}
}

func TestStuckCreatingSessionsCheckIgnoresSessionsNotMidCreate(t *testing.T) {
	cityDir := t.TempDir()
	closedZombie := stuckCreatingSessionBead("SESS-3", "gascity/builder", "creating", 72*time.Hour, true)
	closedZombie.Status = "closed"
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "gascity/builder", "active", 72*time.Hour, false),
		stuckCreatingSessionBead("SESS-2", "gascity/builder", "asleep", 72*time.Hour, false),
		closedZombie,
	}, nil)

	result := stuckCreatingUnsplit(t, stuckCreatingBuilderConfig(), cityDir, store).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want ok (active, asleep and closed sessions are not mid-create): %#v", result.Status, result)
	}
}

func TestStuckCreatingSessionsCheckNamesCapacitySlotAndPoolMax(t *testing.T) {
	cityDir := t.TempDir()
	one := 1
	cfg := &config.City{Agents: []config.Agent{{Name: "builder", Dir: "gascity", MaxActiveSessions: &one}}}
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "gascity/builder", "creating", 72*time.Hour, true),
	}, nil)

	result := stuckCreatingUnsplit(t, cfg, cityDir, store).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning: %#v", result.Status, result)
	}
	// One zombie holding the only slot of a max_active_sessions=1 template
	// reads as "no work to do" unless the report says it holds the slot.
	details := strings.Join(result.Details, "\n")
	for _, want := range []string{"counts against capacity", "max_active_sessions=1"} {
		if !strings.Contains(details, want) {
			t.Errorf("details missing %q:\n%s", want, details)
		}
	}
}

// An unsplit city keeps its sessions in the city store, but a rig's work lives
// in the rig's own store: the queue behind a stuck rig session is there.
func TestStuckCreatingSessionsCheckCountsRoutedWorkInRigStoresOfAnUnsplitCity(t *testing.T) {
	cityDir, repoDir, otherDir := t.TempDir(), t.TempDir(), t.TempDir()
	seedNoRoutes(t, cityDir)
	cityStore := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "repo/builder", "creating", 72*time.Hour, true),
		stuckCreatingSessionBead("SESS-2", "mayor", "creating", 72*time.Hour, true),
		stuckCreatingRoutedBead("HQ-1", "repo/builder", ""),
	}, nil)
	repoStore := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingRoutedBead("RP-1", "repo/builder", ""),
		stuckCreatingRoutedBead("RP-2", "repo/builder", ""),
		stuckCreatingRoutedBead("RP-3", "repo/builder", "someone-else"),
		stuckCreatingRoutedBead("RP-4", "mayor", ""),
	}, nil)
	otherStore := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingRoutedBead("OT-1", "repo/builder", ""), // another rig's store is not read for a repo template
		stuckCreatingRoutedBead("OT-2", "mayor", ""),
		stuckCreatingRoutedBead("OT-3", "mayor", ""),
	}, nil)
	cfg := stuckCreatingRigConfig(repoDir, otherDir)

	result := stuckCreatingOver(cfg, cityDir, stuckCreatingByPath(map[string]beads.Store{
		cityDir: cityStore, repoDir: repoStore, otherDir: otherStore,
	})).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning: %#v", result.Status, result)
	}
	// SESS-1 (repo template): the city store's HQ-1 plus its own rig's RP-1, RP-2.
	// SESS-2 (city-scoped template): RP-4 in repo plus OT-2, OT-3 in other.
	for _, want := range []string{"SESS-1 stuck in creating for 3d (3 unclaimed routed bead(s))", "SESS-2 stuck in creating for 3d (3 unclaimed routed bead(s))"} {
		if !strings.Contains(result.Message, want) {
			t.Errorf("message missing %q: %s", want, result.Message)
		}
	}
}

// A relocated sessions class puts every session bead in the binding store and
// the routed work in the city and rig stores. One stuck session is one finding
// however many rigs the city has, and its queue is still counted.
func TestStuckCreatingSessionsCheckReportsASplitCitySessionOnceAndCountsRigWork(t *testing.T) {
	cityDir, repoDir, otherDir := t.TempDir(), t.TempDir(), t.TempDir()
	binding := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "repo/builder", "creating", 72*time.Hour, true),
		stuckCreatingSessionBead("SESS-2", "other/builder", "creating", 48*time.Hour, true),
	}, nil)
	seedSplitRoutes(t, cityDir, binding)
	cityStore := beads.NewMemStoreFrom(0, nil, nil)
	repoStore := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingRoutedBead("RP-1", "repo/builder", ""),
		stuckCreatingRoutedBead("RP-2", "repo/builder", ""),
	}, nil)
	otherStore := beads.NewMemStoreFrom(0, nil, nil)
	cfg := stuckCreatingRigConfig(repoDir, otherDir)

	result := stuckCreatingOver(cfg, cityDir, stuckCreatingByPath(map[string]beads.Store{
		cityDir: cityStore, repoDir: repoStore, otherDir: otherStore,
	})).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning: %#v", result.Status, result)
	}
	if !strings.HasPrefix(result.Message, "2 session(s) with an abandoned create") {
		t.Errorf("message = %q, want exactly the two stuck sessions, not one per rig scope", result.Message)
	}
	for _, id := range []string{"SESS-1", "SESS-2"} {
		if n := strings.Count(result.Message, id); n != 1 {
			t.Errorf("%s appears %d times in the message, want once: %s", id, n, result.Message)
		}
		if n := strings.Count(strings.Join(result.Details, "\n"), "session "+id+" "); n != 1 {
			t.Errorf("%s appears %d times in the details, want once:\n%s", id, n, strings.Join(result.Details, "\n"))
		}
	}
	if !strings.Contains(result.Message, "SESS-1 stuck in creating for 3d (2 unclaimed routed bead(s))") {
		t.Errorf("message = %q, want SESS-1's queue in the rig store counted", result.Message)
	}
	if !strings.Contains(result.Message, "SESS-2 stuck in creating for 2d (0 unclaimed routed bead(s))") {
		t.Errorf("message = %q, want SESS-2's measured zero", result.Message)
	}
}

func TestStuckCreatingSessionsCheckWarnsOnSkippedStoreScope(t *testing.T) {
	cityDir := t.TempDir()
	seedNoRoutes(t, cityDir)

	result := stuckCreatingOver(stuckCreatingBuilderConfig(), cityDir, func(string) (beads.Store, error) {
		return nil, errors.New("city offline")
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning (an unreadable store must not read as healthy): %#v", result.Status, result)
	}
	details := strings.Join(result.Details, "\n")
	if !strings.Contains(details, "city skipped: opening bead store: city offline") {
		t.Fatalf("details missing skipped-scope note:\n%s", details)
	}
}

// A rig store that does not open leaves the sessions readable but the queues
// behind them unmeasurable for every template that store could hold work for.
func TestStuckCreatingSessionsCheckReportsUnknownWhenARigStoreDoesNotOpen(t *testing.T) {
	cityDir, repoDir, otherDir := t.TempDir(), t.TempDir(), t.TempDir()
	seedNoRoutes(t, cityDir)
	cityStore := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "repo/builder", "creating", 72*time.Hour, true),
		stuckCreatingSessionBead("SESS-2", "other/builder", "creating", 72*time.Hour, true),
		stuckCreatingSessionBead("SESS-3", "mayor", "creating", 72*time.Hour, true),
	}, nil)
	otherStore := beads.NewMemStoreFrom(0, nil, nil)
	cfg := stuckCreatingRigConfig(repoDir, otherDir)

	result := stuckCreatingOver(cfg, cityDir, func(path string) (beads.Store, error) {
		switch path {
		case cityDir:
			return cityStore, nil
		case otherDir:
			return otherStore, nil
		}
		return nil, errors.New("repo store offline")
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning: %#v", result.Status, result)
	}
	for _, want := range []string{
		"SESS-1 stuck in creating for 3d (routed beads unknown)",       // its own rig did not open
		"SESS-2 stuck in creating for 3d (0 unclaimed routed bead(s))", // the other rig's queue is fully read
		"SESS-3 stuck in creating for 3d (routed beads unknown)",       // a city-scoped template reads every rig
	} {
		if !strings.Contains(result.Message, want) {
			t.Errorf("message missing %q: %s", want, result.Message)
		}
	}
	details := strings.Join(result.Details, "\n")
	for _, want := range []string{"rig repo skipped: opening bead store: repo store offline", "rig repo was not read"} {
		if !strings.Contains(details, want) {
			t.Errorf("details missing %q:\n%s", want, details)
		}
	}
}

func TestStuckCreatingSessionsCheckReportsUnknownWhenAReadFails(t *testing.T) {
	stuck := stuckCreatingSessionBead("SESS-1", "gascity/builder", "creating", 72*time.Hour, true)

	t.Run("session listing fails", func(t *testing.T) {
		store := &stuckCreatingFailingReadStore{
			Store: beads.NewMemStoreFrom(0, []beads.Bead{stuck}, nil),
			fail:  func(q beads.ListQuery) bool { return q.Label == "gc:session" },
		}
		cityDir := t.TempDir()
		result := stuckCreatingUnsplit(t, stuckCreatingBuilderConfig(), cityDir, store).Run(&doctor.CheckContext{})

		if result.Status != doctor.StatusWarning {
			t.Fatalf("status = %v, want warning, not a green result from a store that could not be read: %#v", result.Status, result)
		}
		details := strings.Join(result.Details, "\n")
		for _, want := range []string{"city skipped", "dolt unreachable"} {
			if !strings.Contains(details, want) {
				t.Errorf("details missing %q:\n%s", want, details)
			}
		}
	})

	for name, failing := range map[string]string{"city": "city", "rig": "rig"} {
		t.Run("routed work read fails in the "+name+" store", func(t *testing.T) {
			cityDir, repoDir, otherDir := t.TempDir(), t.TempDir(), t.TempDir()
			seedNoRoutes(t, cityDir)
			routedRead := func(q beads.ListQuery) bool { return len(q.Metadata) > 0 }
			var cityStore, repoStore beads.Store = beads.NewMemStoreFrom(0, []beads.Bead{stuckCreatingSessionBead("SESS-1", "repo/builder", "creating", 72*time.Hour, true)}, nil), beads.NewMemStoreFrom(0, nil, nil)
			if failing == "city" {
				cityStore = &stuckCreatingFailingReadStore{Store: cityStore, fail: routedRead}
			} else {
				repoStore = &stuckCreatingFailingReadStore{Store: repoStore, fail: routedRead}
			}
			cfg := stuckCreatingRigConfig(repoDir, otherDir)

			result := stuckCreatingOver(cfg, cityDir, stuckCreatingByPath(map[string]beads.Store{
				cityDir: cityStore, repoDir: repoStore, otherDir: beads.NewMemStoreFrom(0, nil, nil),
			})).Run(&doctor.CheckContext{})

			if result.Status != doctor.StatusWarning {
				t.Fatalf("status = %v, want warning: %#v", result.Status, result)
			}
			if !strings.Contains(result.Message, "SESS-1") {
				t.Errorf("message = %q, want the stuck session still reported", result.Message)
			}
			if !strings.Contains(result.Message, "routed beads unknown") {
				t.Errorf("message = %q, want the routed count reported as unknown", result.Message)
			}
			if strings.Contains(result.Message, "0 unclaimed routed bead(s)") {
				t.Errorf("message = %q, an unread count must never be defaulted to zero", result.Message)
			}
			details := strings.Join(result.Details, "\n")
			if !strings.Contains(details, "dolt unreachable") {
				t.Errorf("details missing the read error:\n%s", details)
			}
		})
	}
}

func TestStuckCreatingSessionsCheckDoesNotCountWorkForSessionWithoutTemplate(t *testing.T) {
	cityDir := t.TempDir()
	// A metadata filter with an empty value matches every bead that lacks the
	// key, so querying routed work for an empty template would report all
	// unrouted work as waiting on this session.
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "", "creating", 72*time.Hour, true),
		{ID: "GA-1", Title: "unrouted work", Type: "task", Status: "open"},
	}, nil)

	result := stuckCreatingUnsplit(t, stuckCreatingBuilderConfig(), cityDir, store).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning: %#v", result.Status, result)
	}
	if !strings.Contains(result.Message, "SESS-1") || !strings.Contains(result.Message, "routed beads unknown") {
		t.Errorf("message = %q, want the session reported with its routed count unknown", result.Message)
	}
	if strings.Contains(result.Message, "1 unclaimed routed bead(s)") {
		t.Errorf("message = %q, unrouted work was counted against a session with no template", result.Message)
	}
}

// Once the doctor runner abandons the check it stops issuing store calls and
// says what it left unread, instead of reporting a clean bill.
func TestStuckCreatingSessionsCheckStopsWhenAbandoned(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "gascity/builder", "creating", 72*time.Hour, true),
	}, nil)
	done := make(chan struct{})
	close(done)

	result := stuckCreatingUnsplit(t, stuckCreatingBuilderConfig(), cityDir, store).Run(&doctor.CheckContext{Done: done})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning (an abandoned check read nothing it can vouch for): %#v", result.Status, result)
	}
	if details := strings.Join(result.Details, "\n"); !strings.Contains(details, "abandoned at its timeout") {
		t.Errorf("details missing the abandonment note:\n%s", details)
	}
}

func TestStuckCreatingSessionsCheckWarnsWhenItHasNothingToLookAt(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStoreFrom(0, nil, nil)
	for name, check := range map[string]*stuckCreatingSessionsCheck{
		"no config":     stuckCreatingUnsplit(t, nil, cityDir, store),
		"no bead store": newStuckCreatingSessionsCheck(stuckCreatingBuilderConfig(), cityDir, nil),
	} {
		t.Run(name, func(t *testing.T) {
			result := check.Run(&doctor.CheckContext{})

			if result.Status != doctor.StatusWarning {
				t.Fatalf("status = %v, want warning: a check that cannot look must not report a clean bill: %#v", result.Status, result)
			}
			if !strings.Contains(result.Message, "could not run") {
				t.Errorf("message = %q, want it to say the check could not run", result.Message)
			}
		})
	}
}

func TestStuckCreatingSessionsCheckIsDetectionOnly(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStoreFrom(0, []beads.Bead{
		stuckCreatingSessionBead("SESS-1", "gascity/builder", "creating", 72*time.Hour, true),
	}, nil)
	check := stuckCreatingUnsplit(t, stuckCreatingBuilderConfig(), cityDir, store)

	if check.CanFix() {
		t.Fatal("expected CanFix to return false; releasing a slot is an operator decision")
	}
	if err := check.Fix(&doctor.CheckContext{}); err != nil {
		t.Fatalf("Fix returned error: %v", err)
	}
	b, err := store.Get("SESS-1")
	if err != nil {
		t.Fatalf("loading SESS-1: %v", err)
	}
	if b.Status != "open" || b.Metadata["state"] != "creating" {
		t.Fatalf("Fix must not mutate the session; got status=%q state=%q", b.Status, b.Metadata["state"])
	}
	if result := check.Run(&doctor.CheckContext{}); result.Status != doctor.StatusWarning {
		t.Fatalf("status after no-op Fix = %v, want still warning: %#v", result.Status, result)
	}
}
