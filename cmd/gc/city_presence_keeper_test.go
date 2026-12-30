package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citypresence"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
)

// keeperClock is a hand-advanced clock for a keeper under test.
type keeperClock struct{ t time.Time }

func (c *keeperClock) now() time.Time { return c.t }

func (c *keeperClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func northKeeperSelf() citypresence.Self {
	return citypresence.Self{CityID: "1111aaaa1111aaaa1111aaaa1111aaaa", CityName: "north", Host: "north-host", Path: "/srv/north", RunID: "north-run", Version: "1.6.0"}
}

func newTestPresenceKeeper(targets []presenceTarget, clk *keeperClock, stderr *bytes.Buffer) *cityPresenceKeeper {
	return newCityPresenceKeeper(northKeeperSelf(), func() []presenceTarget { return targets }, clk.now, stderr, "gc supervisor: city 'north'")
}

func readPresenceRecords(t *testing.T, store citypresence.Lister) []citypresence.Record {
	t.Helper()
	snap, err := citypresence.Read(store)
	if err != nil {
		t.Fatal(err)
	}
	return snap.Records
}

func publishAs(t *testing.T, store citypresence.Store, self citypresence.Self, scope citypresence.Scope, at time.Time) citypresence.Record {
	t.Helper()
	snap, err := citypresence.Read(store)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := citypresence.Publish(store, snap, self, scope, at, citypresence.DefaultTTL, "")
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// A keeper publishes one record per store, rewrites it in place every pass,
// and retires it at the stop, after which no other city counts it.
func TestCityPresenceKeeperPublishesRefreshesAndRetires(t *testing.T) {
	city, rig := beads.NewMemStore(), beads.NewMemStore()
	clk := &keeperClock{t: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer
	k := newTestPresenceKeeper([]presenceTarget{
		{scope: citypresence.CityScope(), store: city},
		{scope: citypresence.RigScope("alpha"), store: rig},
	}, clk, &stderr)

	k.pass(context.Background())
	clk.advance(cityPresenceRefreshInterval)
	k.pass(context.Background())
	for name, store := range map[string]*beads.MemStore{"city": city, "rig": rig} {
		recs := readPresenceRecords(t, store)
		if len(recs) != 1 {
			t.Fatalf("%s store holds %d records after two passes, want 1: %+v", name, len(recs), recs)
		}
		if !recs[0].SeenAt.Equal(clk.t) || recs[0].State != citypresence.StateRunning || recs[0].RunID != "north-run" {
			t.Fatalf("%s record = %+v, want running, rewritten at %s", name, recs[0], clk.t)
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("a city alone on its stores logged:\n%s", stderr.String())
	}

	clk.advance(time.Second)
	k.retire(true)
	k.retire(true)               // idempotent
	k.pass(context.Background()) // a late pass must not revive the records
	for name, store := range map[string]*beads.MemStore{"city": city, "rig": rig} {
		recs := readPresenceRecords(t, store)
		if len(recs) != 1 || recs[0].State != citypresence.StateStopped {
			t.Fatalf("%s record after retire = %+v, want stopped", name, recs)
		}
		if fs := citypresence.Evaluate(southCity(), citypresence.RigScope("alpha"), recs, clk.t); len(fs) != 0 {
			t.Fatalf("a retired record still counts: %+v", fs)
		}
	}
}

// A conflict that appears while the city runs is logged loudly, again only
// after the reminder interval, and once more when it goes.
func TestCityPresenceKeeperWarnsWhenAnotherCityAppears(t *testing.T) {
	rig := beads.NewMemStore()
	clk := &keeperClock{t: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer
	k := newTestPresenceKeeper([]presenceTarget{{scope: citypresence.RigScope("alpha"), store: rig}}, clk, &stderr)
	k.pass(context.Background())

	south := publishAs(t, rig, southCity(), citypresence.RigScope("alpha"), clk.t)
	clk.advance(cityPresenceRefreshInterval)
	k.pass(context.Background())
	out := stderr.String()
	for _, want := range []string{
		"gc supervisor: city 'north': WARNING: another live city uses a bead store of this city",
		`rig alpha: city "south" (south-host, /srv/south) uses this store as rig alpha`,
		"adopt each other's sessions and claim each other's work",
		"rename rig alpha in one of the two cities",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("the conflict warning does not say %q:\n%s", want, out)
		}
	}

	stderr.Reset()
	clk.advance(cityPresenceRefreshInterval)
	publishAs(t, rig, southCity(), citypresence.RigScope("alpha"), clk.t) // south keeps refreshing
	k.pass(context.Background())
	if stderr.Len() != 0 {
		t.Fatalf("a standing conflict was logged again before the reminder:\n%s", stderr.String())
	}

	clk.advance(cityPresenceRemindInterval)
	publishAs(t, rig, southCity(), citypresence.RigScope("alpha"), clk.t)
	k.pass(context.Background())
	if !strings.Contains(stderr.String(), "WARNING: another live city") {
		t.Fatalf("a standing conflict was not logged again after %s:\n%s", cityPresenceRemindInterval, stderr.String())
	}

	stderr.Reset()
	if err := citypresence.Retire(rig, south, clk.t); err != nil {
		t.Fatal(err)
	}
	clk.advance(cityPresenceRefreshInterval)
	k.pass(context.Background())
	if !strings.Contains(stderr.String(), `city "south" no longer uses rig alpha's store`) {
		t.Fatalf("the conflict's end was not logged:\n%s", stderr.String())
	}
}

// failingPresenceStore is a store whose every call fails.
type failingPresenceStore struct{ err error }

func (f failingPresenceStore) List(beads.ListQuery) ([]beads.Bead, error) { return nil, f.err }

func (f failingPresenceStore) Create(beads.Bead) (beads.Bead, error) { return beads.Bead{}, f.err }

func (f failingPresenceStore) SetMetadata(string, string, string) error { return f.err }

// A store the keeper cannot reach is logged once, not every pass, and the
// other stores are still published.
func TestCityPresenceKeeperLogsAStoreFailureOnce(t *testing.T) {
	city := beads.NewMemStore()
	clk := &keeperClock{t: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer
	k := newTestPresenceKeeper([]presenceTarget{
		{scope: citypresence.RigScope("alpha"), store: failingPresenceStore{err: errors.New("dolt: connection refused")}},
		{scope: citypresence.CityScope(), store: city},
	}, clk, &stderr)
	for i := 0; i < 3; i++ {
		k.pass(context.Background())
		clk.advance(cityPresenceRefreshInterval)
	}
	if got := strings.Count(stderr.String(), "dolt: connection refused"); got != 1 {
		t.Fatalf("the unreachable store was logged %d times, want once:\n%s", got, stderr.String())
	}
	if !strings.Contains(stderr.String(), "rig alpha") {
		t.Fatalf("the failure does not name the store:\n%s", stderr.String())
	}
	if recs := readPresenceRecords(t, city); len(recs) != 1 {
		t.Fatalf("the reachable store was not published: %+v", recs)
	}
}

// A copy of this city (its directory, .gc included) running elsewhere writes
// the same record; the keeper sees the other run's write and warns.
func TestCityPresenceKeeperWarnsAboutALiveCopy(t *testing.T) {
	city := beads.NewMemStore()
	clk := &keeperClock{t: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer
	k := newTestPresenceKeeper([]presenceTarget{{scope: citypresence.CityScope(), store: city}}, clk, &stderr)
	k.pass(context.Background())

	copied := northKeeperSelf()
	copied.Host, copied.RunID = "laptop-2", "copy-run"
	publishAs(t, city, copied, citypresence.CityScope(), clk.t.Add(time.Second))
	clk.advance(cityPresenceRefreshInterval)
	k.pass(context.Background())
	if !strings.Contains(stderr.String(), `this city's own identity (city "north", laptop-2, /srv/north)`) || !strings.Contains(stderr.String(), "remove .gc/city-id in the copy") {
		t.Fatalf("the live copy was not warned about:\n%s", stderr.String())
	}
}

// The runtime publishes into its city store and every rig store that is not
// suspended, skipping a rig on the city's own store.
func TestCityRuntimePresenceTargetsSkipSuspendedAndSharedStores(t *testing.T) {
	cityStore, alpha, cold := beads.NewMemStore(), beads.NewMemStore(), beads.NewMemStore()
	cs := &controllerState{
		cityPath:      t.TempDir(),
		cfg:           &config.City{},
		cityBeadStore: cityStore,
		beadStores:    map[string]beads.Store{"alpha": alpha, "cold": cold, "hq": cityStore, "north": cityStore},
	}
	cs.setSuspendedRigs(map[string]bool{"cold": true})
	cr := &CityRuntime{cityPath: cs.cityPath, cityName: "north", cs: cs}
	var got []string
	for _, tgt := range cr.presenceTargets() {
		got = append(got, tgt.scope.String())
	}
	if strings.Join(got, ",") != "city,rig:alpha" {
		t.Fatalf("presence targets = %q, want the city store and rig alpha's", got)
	}
}

// keeperOverRuntime gives a test runtime a keeper that has published into
// store, as run() would have.
func keeperOverRuntime(t *testing.T, cr *CityRuntime, store *beads.MemStore) {
	t.Helper()
	clk := &keeperClock{t: time.Now()}
	var stderr bytes.Buffer
	k := newCityPresenceKeeper(northKeeperSelf(), func() []presenceTarget {
		return []presenceTarget{{scope: citypresence.CityScope(), store: store}}
	}, clk.now, &stderr, "gc supervisor: city 'north'")
	k.pass(context.Background())
	cr.presence.Store(k)
}

// A full shutdown by the runtime that owns the city retires its records, so
// another city can start on the stores at once.
func TestCityRuntimeShutdownRetiresPresence(t *testing.T) {
	store := beads.NewMemStore()
	cr := serverLifecycleCityRuntime(t, &lifecycleOrderProvider{Fake: runtime.NewFake()})
	keeperOverRuntime(t, cr, store)
	markOwnedForTest(cr)

	cr.shutdown()

	recs := readPresenceRecords(t, store)
	if len(recs) != 1 || recs[0].State != citypresence.StateStopped {
		t.Fatalf("records after shutdown = %+v, want the city's record stopped", recs)
	}
}

// A shutdown that hands the sessions to the next supervisor keeps the records
// running: the city goes on, under the same identity.
func TestCityRuntimePreservingShutdownKeepsPresence(t *testing.T) {
	store := beads.NewMemStore()
	cr := serverLifecycleCityRuntime(t, &lifecycleOrderProvider{Fake: runtime.NewFake()})
	keeperOverRuntime(t, cr, store)
	markOwnedForTest(cr)
	cr.preserveSessionsShutdown.Store(true)

	cr.shutdown()

	recs := readPresenceRecords(t, store)
	if len(recs) != 1 || recs[0].State != citypresence.StateRunning {
		t.Fatalf("records after a preserving shutdown = %+v, want the city's record still running", recs)
	}
}

// A runtime that never owned the city retires nothing: the live owner's
// records are its own.
func TestCityRuntimeUnownedShutdownKeepsPresence(t *testing.T) {
	store := beads.NewMemStore()
	cr := serverLifecycleCityRuntime(t, &lifecycleOrderProvider{Fake: runtime.NewFake()})
	keeperOverRuntime(t, cr, store)

	cr.shutdown()

	recs := readPresenceRecords(t, store)
	if len(recs) != 1 || recs[0].State != citypresence.StateRunning {
		t.Fatalf("records after an unowned shutdown = %+v, want them untouched", recs)
	}
}

// A city's presence writes stay off the event bus. Every refresh changes the
// record, so each would otherwise record a bead.updated per store every
// refresh interval, and that wakes event-triggered orders and resets the
// control dispatcher's deep-idle backoff in every city, alone or not.
func TestPresenceRecordWritesRecordNoBeadEvents(t *testing.T) {
	backing := beads.NewMemStore()
	ep := events.NewFake()
	store := wrapWithCachingStore(context.Background(), backing, ep, true)
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	rec := publishAs(t, store, northKeeperSelf(), citypresence.CityScope(), now)
	publishAs(t, store, northKeeperSelf(), citypresence.CityScope(), now.Add(cityPresenceRefreshInterval))
	if err := citypresence.Retire(store, rec, now.Add(time.Hour)); err != nil {
		t.Fatalf("Retire: %v", err)
	}
	// Another city's refresh reaches this process as a scan of the store.
	foreign := publishAs(t, backing, southCity(), citypresence.CityScope(), now)
	payload, err := json.Marshal(mustGetPresenceBead(t, backing, foreign.BeadID))
	if err != nil {
		t.Fatal(err)
	}
	cacheChangeRecorder(ep)(beads.ChangeScan, events.BeadUpdated, foreign.BeadID, "", "", "", nil, payload)
	// A scan that skips labels still carries the record's key.
	unlabeled := mustGetPresenceBead(t, backing, foreign.BeadID)
	unlabeled.Labels = nil
	if payload, err = json.Marshal(unlabeled); err != nil {
		t.Fatal(err)
	}
	cacheChangeRecorder(ep)(beads.ChangeScan, events.BeadUpdated, foreign.BeadID, "", "", "", nil, payload)
	for _, id := range []string{rec.BeadID, foreign.BeadID} {
		if got := beadEventsFor(ep, id); len(got) != 0 {
			t.Fatalf("presence record %s recorded events %v, want none", id, got)
		}
	}
	work, err := store.Create(beads.Bead{Title: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if got := beadEventsFor(ep, work.ID); len(got) != 1 {
		t.Fatalf("an ordinary bead recorded %v, want its bead.created: the carve-out must be this narrow", got)
	}
}

func mustGetPresenceBead(t *testing.T, store beads.Store, id string) beads.Bead {
	t.Helper()
	b, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get(%s): %v", id, err)
	}
	return b
}

// A shutdown that could not list the fleet leaves the records to expire:
// sessions it never saw may still run and claim work.
func TestCityRuntimeShutdownWithoutAFleetListingKeepsPresence(t *testing.T) {
	store := beads.NewMemStore()
	cr := serverLifecycleCityRuntime(t, &lifecycleOrderProvider{Fake: runtime.NewFake(), listErr: errors.New("tmux unreachable")})
	keeperOverRuntime(t, cr, store)
	markOwnedForTest(cr)

	cr.shutdown()

	recs := readPresenceRecords(t, store)
	if len(recs) != 1 || recs[0].State != citypresence.StateRunning {
		t.Fatalf("records after an unlisted shutdown = %+v, want them left to expire", recs)
	}
}

// A forced stop leaves no time for store writes: the records expire.
func TestCityRuntimeForcedShutdownKeepsPresence(t *testing.T) {
	store := beads.NewMemStore()
	cr := serverLifecycleCityRuntime(t, &lifecycleOrderProvider{Fake: runtime.NewFake()})
	keeperOverRuntime(t, cr, store)
	markOwnedForTest(cr)
	forced := &atomic.Bool{}
	forced.Store(true)
	cr.forceStopShutdown = forced

	cr.shutdown()

	recs := readPresenceRecords(t, store)
	if len(recs) != 1 || recs[0].State != citypresence.StateRunning {
		t.Fatalf("records after a forced shutdown = %+v, want them left to expire", recs)
	}
}

// retire never wakes a cold store: a quiescent city retires nothing, and a
// store that is no longer a target (a rig suspended since) is left alone.
func TestCityPresenceKeeperRetireLeavesColdStoresAlone(t *testing.T) {
	city, rig := beads.NewMemStore(), beads.NewMemStore()
	clk := &keeperClock{t: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer
	targets := []presenceTarget{
		{scope: citypresence.CityScope(), store: city},
		{scope: citypresence.RigScope("alpha"), store: rig},
	}
	k := newCityPresenceKeeper(northKeeperSelf(), func() []presenceTarget { return targets }, clk.now, &stderr, "gc start: city 'north'")
	k.pass(context.Background())

	quiescent := newCityPresenceKeeper(northKeeperSelf(), func() []presenceTarget { return targets }, clk.now, &stderr, "gc start: city 'north'")
	quiescent.published = k.published
	quiescent.retire(false)
	for name, store := range map[string]*beads.MemStore{"city": city, "rig": rig} {
		if recs := readPresenceRecords(t, store); len(recs) != 1 || recs[0].State != citypresence.StateRunning {
			t.Fatalf("a quiescent retire touched the %s store: %+v", name, recs)
		}
	}

	targets = targets[:1] // rig alpha suspended since the last pass
	k.retire(true)
	if recs := readPresenceRecords(t, city); len(recs) != 1 || recs[0].State != citypresence.StateStopped {
		t.Fatalf("city record after retire = %+v, want stopped", recs)
	}
	if recs := readPresenceRecords(t, rig); len(recs) != 1 || recs[0].State != citypresence.StateRunning {
		t.Fatalf("retire wrote to a store that is no longer a target: %+v", recs)
	}
}

// presenceBlockingListStore is a MemStore whose List waits for release once it has
// said, on entered, that it was reached.
type presenceBlockingListStore struct {
	*beads.MemStore
	entered chan struct{}
	release chan struct{}
}

func (s *presenceBlockingListStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	close(s.entered)
	<-s.release
	return s.MemStore.List(q)
}

// A stop never waits on a slow store: retire returns at once while a pass is
// in flight, and the pass, once its read returns, writes nothing.
func TestCityPresenceKeeperRetireNeverWaitsOnAPassInFlight(t *testing.T) {
	store := &presenceBlockingListStore{MemStore: beads.NewMemStore(), entered: make(chan struct{}), release: make(chan struct{})}
	clk := &keeperClock{t: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer
	k := newTestPresenceKeeper([]presenceTarget{{scope: citypresence.CityScope(), store: store}}, clk, &stderr)
	passDone := make(chan struct{})
	go func() {
		defer close(passDone)
		k.pass(context.Background())
	}()
	awaitClose(t, store.entered, "the pass reaching the store")
	retired := make(chan struct{})
	go func() {
		defer close(retired)
		k.retire(true)
	}()
	// retire must return while the store is still blocked: a retire that
	// waited on the pass would never close retired before release.
	awaitClose(t, retired, "retire with a pass in flight")
	close(store.release)
	awaitClose(t, passDone, "the pass in flight")
	if recs := readPresenceRecords(t, store.MemStore); len(recs) != 0 {
		t.Fatalf("the pass in flight wrote after the stop: %+v", recs)
	}
	if !strings.Contains(stderr.String(), "still running at stop") {
		t.Fatalf("the skipped retire was not logged:\n%s", stderr.String())
	}
}

// presenceBlockingWriteStore is a MemStore whose SetMetadata waits for release
// once it has said, on entered, that it was reached: a store that does not
// answer at stop.
type presenceBlockingWriteStore struct {
	*beads.MemStore
	block   atomic.Bool
	entered chan struct{}
	release chan struct{}
}

func (s *presenceBlockingWriteStore) SetMetadata(id, key, value string) error {
	if s.block.Load() {
		close(s.entered)
		<-s.release
	}
	return s.MemStore.SetMetadata(id, key, value)
}

// A store that does not answer at stop costs the stop no more than
// cityPresenceRetireWait, and every other store's record is still retired:
// the retires run at once.
func TestCityPresenceKeeperRetireIsBoundedAndConcurrent(t *testing.T) {
	orig := cityPresenceRetireWait
	cityPresenceRetireWait = 50 * time.Millisecond
	t.Cleanup(func() { cityPresenceRetireWait = orig })

	slow := &presenceBlockingWriteStore{MemStore: beads.NewMemStore(), entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(func() { close(slow.release) })
	fast := beads.NewMemStore()
	clk := &keeperClock{t: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer
	k := newTestPresenceKeeper([]presenceTarget{
		{scope: citypresence.RigScope("slow"), store: slow},
		{scope: citypresence.CityScope(), store: fast},
	}, clk, &stderr)
	k.pass(context.Background())
	slow.block.Store(true)

	start := time.Now()
	k.retire(true)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("retire took %s with one store not answering, want about %s", took, cityPresenceRetireWait)
	}
	awaitClose(t, slow.entered, "the retire reaching the slow store")
	if recs := readPresenceRecords(t, fast); len(recs) != 1 || recs[0].State != citypresence.StateStopped {
		t.Fatalf("the answering store's record after retire = %+v, want stopped", recs)
	}
	if !strings.Contains(stderr.String(), "not retired within") {
		t.Fatalf("the abandoned retire was not logged:\n%s", stderr.String())
	}
}

// A pass whose context has ended does nothing.
func TestCityPresenceKeeperPassStopsWhenItsContextEnds(t *testing.T) {
	store := beads.NewMemStore()
	clk := &keeperClock{t: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer
	k := newTestPresenceKeeper([]presenceTarget{{scope: citypresence.CityScope(), store: store}}, clk, &stderr)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	k.pass(ctx)
	if recs := readPresenceRecords(t, store); len(recs) != 0 {
		t.Fatalf("a canceled pass wrote: %+v", recs)
	}
}

// presenceBlindListStore is a MemStore whose listings never show the presence
// records: a backend that hides the tier they live in.
type presenceBlindListStore struct{ *beads.MemStore }

func (s presenceBlindListStore) List(beads.ListQuery) ([]beads.Bead, error) { return nil, nil }

// A store whose listing misses the record does not make the keeper create a
// new one every pass: it rewrites the bead it published last.
func TestCityPresenceKeeperRewritesItsRecordWhenTheListingMissesIt(t *testing.T) {
	mem := beads.NewMemStore()
	clk := &keeperClock{t: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)}
	var stderr bytes.Buffer
	k := newTestPresenceKeeper([]presenceTarget{{scope: citypresence.CityScope(), store: presenceBlindListStore{mem}}}, clk, &stderr)
	for i := 0; i < 3; i++ {
		k.pass(context.Background())
		clk.advance(cityPresenceRefreshInterval)
	}
	if recs := readPresenceRecords(t, mem); len(recs) != 1 {
		t.Fatalf("a blind listing left %d records after three passes, want 1: %+v", len(recs), recs)
	}
}
