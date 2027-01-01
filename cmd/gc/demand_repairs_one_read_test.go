package main

import (
	"context"
	"errors"
	"io"
	"reflect"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// The v2 lane's demand repairs step reads each work store's open List once
// per run when the assigned repairs write nothing: the routed collection takes
// the assigned collection's good read (rawOpenRunReads). A write in the
// assigned half, a failed read, or a new run reads live again.

// oneReadStore is a work store over a counting backing (liveDemandBacking)
// whose metadata writes to onWrite's bead also run onWrite on the backing: a
// write in the assigned half with a side effect the routed collection can see.
type oneReadStore struct {
	*liveDemandBacking
	onWriteID string
	onWrite   func(beads.Store)
	// failOpen fails that many live open Lists, counted, before answering.
	failOpen int
}

func (s *oneReadStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	rows, err := s.liveDemandBacking.List(q)
	if q.Live && q.Status == "open" && q.AllowScan && s.failOpen > 0 {
		s.failOpen--
		return nil, errFirstRawOpen
	}
	return rows, err
}

func (s *oneReadStore) SetMetadataBatch(id string, kvs map[string]string) error {
	err := s.liveDemandBacking.SetMetadataBatch(id, kvs)
	if id == s.onWriteID && s.onWrite != nil {
		s.onWrite(s.Store)
	}
	return err
}

func newOneReadEnv(t *testing.T, seed ...beads.Bead) (externalReadsEnv, *oneReadStore) {
	t.Helper()
	backing := &oneReadStore{liveDemandBacking: &liveDemandBacking{Store: beads.NewMemStoreFrom(0, seed, nil)}}
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("prime the work store's cache: %v", err)
	}
	cfg := demandReadsTestConfig()
	cfg.Workspace.Prefix = "ga"
	return externalReadsEnv{CityPath: t.TempDir(), Cfg: cfg, CityStore: cache}, backing
}

// clobberedRoutedBead is open, unassigned routed work whose work dir the
// routed half repairs: it is repaired exactly when the routed collection saw
// it.
func clobberedRoutedBead(id string) beads.Bead {
	b := routedDemandBead(id)
	for k, v := range clobberedWorkDir() {
		b.Metadata[k] = v
	}
	return b
}

func wantRepaired(t *testing.T, store beads.Store, id string) {
	t.Helper()
	b, err := store.Get(id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	if got := b.Metadata[beadmeta.WorkDirMetadataKey]; got != clobberStaleLegacy {
		t.Fatalf("%s work dir = %q, want it repaired to %q", id, got, clobberStaleLegacy)
	}
}

// Kills: a second live read when the assigned half wrote nothing, the routed
// collection never reading (it would repair nothing), and a memo kept across
// runs. One read per run, and the routed half repairs the row it took from
// it; a row added between runs is read and repaired by the next run.
func TestDemandRepairsReadOpenOncePerRunWhenTheAssignedHalfWritesNothing(t *testing.T) {
	env, backing := newOneReadEnv(t, clobberedRoutedBead("ga-r1"))
	runBackstopDemandRepairs(context.Background(), env, nil, true, io.Discard)
	if open, _ := backing.reads(); open != 1 {
		t.Fatalf("run 1 made %d live open Lists, want 1", open)
	}
	wantRepaired(t, backing.Store, "ga-r1")

	added, err := backing.Create(clobberedRoutedBead("ga-r2"))
	if err != nil {
		t.Fatal(err)
	}
	runBackstopDemandRepairs(context.Background(), env, nil, true, io.Discard)
	if open, _ := backing.reads(); open != 2 {
		t.Fatalf("after run 2 the store saw %d live open Lists, want 2: one per run", open)
	}
	wantRepaired(t, backing.Store, added.ID)
}

// Kills: reusing the assigned collection's read after the assigned half
// wrote. The assigned repair of ga-run moves ga-moved into the unassigned
// routed set (a clobbered route appears); the routed collection reads live,
// sees it, and repairs it.
func TestDemandRepairsReadOpenLiveAgainAfterAnAssignedWrite(t *testing.T) {
	env, backing := newOneReadEnv(t,
		beads.Bead{ID: "ga-run", Title: "run", Type: "task", Status: "in_progress", Assignee: "worker-1", Metadata: clobberedWorkDir()},
		beads.Bead{ID: "ga-moved", Title: "moved", Type: "task", Status: "open"},
	)
	backing.onWriteID = "ga-run"
	backing.onWrite = func(s beads.Store) {
		if err := s.SetMetadataBatch("ga-moved", clobberedRoutedBead("ga-moved").Metadata); err != nil {
			t.Errorf("fixture: route ga-moved: %v", err)
		}
	}
	runBackstopDemandRepairs(context.Background(), env, nil, true, io.Discard)
	wantRepaired(t, backing.Store, "ga-run") // the assigned half wrote
	if open, _ := backing.reads(); open != 2 {
		t.Fatalf("the run made %d live open Lists, want 2: the assigned half wrote", open)
	}
	wantRepaired(t, backing.Store, "ga-moved")
}

// Kills: a failed first read kept for the routed collection. With no backoff
// the routed collection reads the store again, as it did before the memo,
// and repairs what the second read returns.
func TestDemandRepairsReadOpenAgainAfterAFailedFirstRead(t *testing.T) {
	env, backing := newOneReadEnv(t, clobberedRoutedBead("ga-r1"))
	backing.failOpen = 1
	runBackstopDemandRepairs(context.Background(), env, nil, true, io.Discard)
	if open, _ := backing.reads(); open != 2 {
		t.Fatalf("the run made %d live open Lists, want 2: the first failed", open)
	}
	wantRepaired(t, backing.Store, "ga-r1")
}

var errFirstRawOpen = errors.New("first open List failed")

// Kills: replay serving other rows than the kept read, reading a kept store
// again, keeping a failed read, keeping when the half wrote, and a memo on
// reads that are not legacy's.
func TestRawOpenRunReadsReplaysOnlyAGoodReadWithNoWrites(t *testing.T) {
	kept, keptBacking := newLiveDemandStore(t, routedDemandBead("ga-k"))
	failed, failedBacking := newLiveDemandStore(t, routedDemandBead("ga-f"))
	failedBacking.fail(errFirstRawOpen, nil)

	assigned, routed := rawOpenRunReads(nil)
	first, err := assigned.RawOpen(kept)
	if err != nil || len(first) != 1 {
		t.Fatalf("first read = %v, %v", ids(first), err)
	}
	if _, err := assigned.RawOpen(failed); err == nil {
		t.Fatal("fixture: the failing store answered")
	}
	replay := routed(0)
	second, err := replay.RawOpen(kept)
	if err != nil || !reflect.DeepEqual(second, first) || &second[0] != &first[0] {
		t.Fatalf("replayed read = %v, %v; want the kept rows themselves", ids(second), err)
	}
	if open, _ := keptBacking.reads(); open != 1 {
		t.Fatalf("kept store read %d times, want 1", open)
	}
	if _, err := replay.RawOpen(failed); err == nil {
		t.Fatal("the failed read was replayed as an answer")
	}
	if open, _ := failedBacking.reads(); open != 2 {
		t.Fatalf("failed store read %d times, want read live again", open)
	}

	assigned, routed = rawOpenRunReads(legacyDemandReads{})
	if _, err := assigned.RawOpen(kept); err != nil {
		t.Fatal(err)
	}
	if _, err := routed(1).RawOpen(kept); err != nil {
		t.Fatal(err)
	}
	if open, _ := keptBacking.reads(); open != 3 {
		t.Fatalf("after a write the kept store was read %d times in all, want 3", open)
	}

	other := &v2DemandReads{}
	if a, r := rawOpenRunReads(other); a != demandReads(other) || r(0) != demandReads(other) {
		t.Fatal("reads that are not legacy's gained a memo")
	}
}

// writeCountStore counts every Store write made through it, then makes it.
type writeCountStore struct {
	beads.Store
	writes   int
	failMeta bool
}

func (s *writeCountStore) Update(id string, opts beads.UpdateOpts) error {
	s.writes++
	return s.Store.Update(id, opts)
}

func (s *writeCountStore) SetMetadataBatch(id string, kvs map[string]string) error {
	s.writes++
	if s.failMeta {
		return errFirstRawOpen
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

func (s *writeCountStore) SetMetadata(id, key, value string) error {
	s.writes++
	return s.Store.SetMetadata(id, key, value)
}

func (s *writeCountStore) Create(b beads.Bead) (beads.Bead, error) {
	s.writes++
	return s.Store.Create(b)
}

func (s *writeCountStore) Close(id string) error {
	s.writes++
	return s.Store.Close(id)
}

// Kills: an assigned repair that writes without counting the write, or counts
// one it did not make. Each repair returns exactly the writes the store saw,
// a failed one included, and none on an idempotent second pass.
func TestAssignedRepairsCountTheirWrites(t *testing.T) {
	const legacy, root = "rig-A/gc.planner", "ga-root"
	// Fresh beads each time: MemStore keeps a seed's metadata map.
	runBead := func() beads.Bead {
		b := beads.Bead{ID: "ga-run", Type: "task", Status: "in_progress", Assignee: clobberSessionName, Metadata: clobberedWorkDir()}
		b.Metadata[beadmeta.RootBeadIDMetadataKey] = root
		return b
	}
	rehomeBead := func() beads.Bead { return workBead("ga-wb", legacy, legacy, "in_progress", 5) }
	sessions := newSessionBeadSnapshot([]beads.Bead{stampTestSession(clobberSessionName, clobberLiveWorkDir)})
	cfg := legacyBoundRecoveryConfig()
	cfg.Workspace.Prefix = "ga"
	repairs := []struct {
		name string
		work func() beads.Bead
		run  func(work []beads.Bead, stores []beads.Store) int
		want int
	}{
		{"work dir clobber", runBead, func(w []beads.Bead, s []beads.Store) int {
			return repairPoolSlotWorkDirClobber(cfg, w, s, io.Discard)
		}, 1},
		{"session stamp, step and root", runBead, func(w []beads.Bead, s []beads.Store) int {
			return stampRunSessionIdentity(cfg, w, s, sessions, io.Discard)
		}, 2},
		{"legacy-bound re-home", rehomeBead, func(w []beads.Bead, s []beads.Store) int {
			return canonicalizeLegacyBoundAssignedWork(cfg, w, s, newSessionBeadSnapshot(nil), io.Discard)
		}, 1},
	}
	for _, tc := range repairs {
		for _, failMeta := range []bool{false, true} {
			work := tc.work()
			mem := beads.NewMemStoreFrom(0, []beads.Bead{work, {ID: root, Title: "root", Type: "molecule", Status: "open"}}, nil)
			store := &writeCountStore{Store: mem, failMeta: failMeta}
			stores := []beads.Store{store}
			if got := tc.run([]beads.Bead{work}, stores); got != store.writes || got != tc.want {
				t.Errorf("%s (failing metadata writes %t): returned %d writes, the store saw %d, want %d", tc.name, failMeta, got, store.writes, tc.want)
			}
			if failMeta {
				continue
			}
			again, _ := mem.Get(work.ID)
			store.writes = 0
			if got := tc.run([]beads.Bead{again}, stores); got != 0 || store.writes != 0 {
				t.Errorf("%s second pass: returned %d writes, the store saw %d, want 0", tc.name, got, store.writes)
			}
		}
	}
}
