package citypresence

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/coordclass"
)

var t0 = time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)

// northSince is when the north run or check under test began: after the
// records the tests seed at t0, before the ones they seed later.
var northSince = t0.Add(30 * time.Second)

func north(runID string) Self {
	return Self{CityID: "1111aaaa1111aaaa1111aaaa1111aaaa", CityName: "north", Host: "host-n", Path: "/srv/north", RunID: runID, Since: northSince, Version: "1.6.0"}
}

func south() Self {
	return Self{CityID: "2222bbbb2222bbbb2222bbbb2222bbbb", CityName: "south", Host: "host-s", Path: "/srv/south", RunID: "s1", Version: "1.6.0"}
}

// publish writes self's record for scope into store at now and fails the test
// on any error.
func publish(t *testing.T, store *beads.MemStore, self Self, scope Scope, now time.Time) Record {
	t.Helper()
	snap, err := Read(store)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	rec, err := Publish(store, snap, self, scope, now, DefaultTTL, "")
	if err != nil {
		t.Fatalf("Publish(%s, %s): %v", self.CityName, scope, err)
	}
	return rec
}

func findingsIn(t *testing.T, store *beads.MemStore, self Self, scope Scope, now time.Time) []Finding {
	t.Helper()
	snap, err := Read(store)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(snap.Malformed) != 0 {
		t.Fatalf("unexpected malformed records: %+v", snap.Malformed)
	}
	return Evaluate(self, scope, snap.Records, now)
}

func kinds(fs []Finding) []Kind {
	out := make([]Kind, len(fs))
	for i, f := range fs {
		out[i] = f.Kind
	}
	return out
}

func TestScopeWireForm(t *testing.T) {
	for _, s := range []Scope{CityScope(), RigScope("alpha"), RigScope("a:b")} {
		got, err := parseScope(s.String())
		if err != nil {
			t.Fatalf("parseScope(%q): %v", s.String(), err)
		}
		if got != s {
			t.Fatalf("parseScope(%q) = %+v, want %+v", s.String(), got, s)
		}
	}
	if CityScope().String() != "city" || RigScope("alpha").String() != "rig:alpha" {
		t.Fatalf("wire forms = %q, %q", CityScope().String(), RigScope("alpha").String())
	}
	for _, bad := range []string{"", "rig:", "rig", "town", "rig: "} {
		if _, err := parseScope(bad); err == nil {
			t.Fatalf("parseScope(%q) accepted a scope that names nothing", bad)
		}
	}
}

// The first publish creates one record; every later one, by the same city, a
// restart of it (a new run id) included, rewrites that record in place.
func TestPublishCreatesOneRecordAndRewritesIt(t *testing.T) {
	store := beads.NewMemStore()
	first := publish(t, store, north("run-1"), RigScope("alpha"), t0)
	if first.BeadID == "" {
		t.Fatal("Publish returned a record without its bead id")
	}
	b, err := store.Get(first.BeadID)
	if err != nil {
		t.Fatalf("Get(%s): %v", first.BeadID, err)
	}
	if b.Type != BeadType {
		t.Fatalf("record type = %q, want %q", b.Type, BeadType)
	}
	if len(b.Labels) != 1 || b.Labels[0] != Label {
		t.Fatalf("record labels = %q, want [%q]", b.Labels, Label)
	}
	if !strings.HasPrefix(b.Title, "gc: ") {
		t.Fatalf("record title %q must start with \"gc: \" so a jsonl export leaves it out", b.Title)
	}
	if b.Assignee != "" || b.Metadata[beadmeta.RoutedToMetadataKey] != "" {
		t.Fatalf("a presence record must name no assignee or route: %+v", b)
	}

	restarted := publish(t, store, north("run-2"), RigScope("alpha"), t0.Add(3*time.Minute))
	again := publish(t, store, north("run-2"), RigScope("alpha"), t0.Add(5*time.Minute))
	if restarted.BeadID != first.BeadID || again.BeadID != first.BeadID {
		t.Fatalf("bead ids = %s, %s, %s; a city must keep one record per scope", first.BeadID, restarted.BeadID, again.BeadID)
	}
	snap, err := Read(store)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Records) != 1 {
		t.Fatalf("records = %d, want 1: %+v", len(snap.Records), snap.Records)
	}
	got := snap.Records[0]
	if got.RunID != "run-2" || !got.SeenAt.Equal(t0.Add(5*time.Minute)) || !got.ExpiresAt.Equal(t0.Add(5*time.Minute+DefaultTTL)) {
		t.Fatalf("rewritten record = %+v, want run-2 seen at +5m expiring a TTL later", got)
	}
	if got.State != StateRunning || got.CityName != "north" || got.Host != "host-n" || got.Path != "/srv/north" || got.Scope != RigScope("alpha") || got.Version != "1.6.0" {
		t.Fatalf("rewritten record lost a field: %+v", got)
	}
}

// One city keeps one record per scope even when two of its scopes share a
// store.
func TestPublishKeepsARecordPerScope(t *testing.T) {
	store := beads.NewMemStore()
	city := publish(t, store, north("r"), CityScope(), t0)
	rig := publish(t, store, north("r"), RigScope("alpha"), t0)
	if city.BeadID == rig.BeadID {
		t.Fatalf("two scopes share bead %s", city.BeadID)
	}
	if fs := findingsIn(t, store, north("r"), CityScope(), t0); len(fs) != 0 {
		t.Fatalf("a city's own records in a shared store are not findings: %+v", fs)
	}
}

func TestPublishRecreatesADeletedRecord(t *testing.T) {
	store := beads.NewMemStore()
	publish(t, store, north("r"), CityScope(), t0)
	snap, err := Read(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(snap.Records[0].BeadID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	// The snapshot still lists the deleted record, as one read just before
	// somebody removed it would.
	rec, err := Publish(store, snap, north("r"), CityScope(), t0.Add(time.Minute), DefaultTTL, snap.Records[0].BeadID)
	if err != nil {
		t.Fatalf("Publish over a deleted record: %v", err)
	}
	if rec.BeadID == snap.Records[0].BeadID {
		t.Fatalf("Publish reported the deleted bead %s as written", rec.BeadID)
	}
	if _, err := store.Get(rec.BeadID); err != nil {
		t.Fatalf("recreated record %s: %v", rec.BeadID, err)
	}
}

// A store whose listing misses the record (a backend that hides the tier it
// lives in) must not make the writer create one more record every refresh:
// Publish rewrites the bead it last published first.
func TestPublishRewritesThePreviousRecordWhenTheListingMissesIt(t *testing.T) {
	store := beads.NewMemStore()
	first := publish(t, store, north("r"), CityScope(), t0)
	again, err := Publish(store, Snapshot{}, north("r"), CityScope(), t0.Add(time.Minute), DefaultTTL, first.BeadID)
	if err != nil {
		t.Fatalf("Publish over a blind listing: %v", err)
	}
	if again.BeadID != first.BeadID {
		t.Fatalf("Publish wrote bead %s, want the previous record %s rewritten", again.BeadID, first.BeadID)
	}
	snap, err := Read(store)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Records) != 1 || !snap.Records[0].SeenAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("records = %+v, want the one record rewritten", snap.Records)
	}
}

func TestPublishRefusesASelfWithoutIdentity(t *testing.T) {
	store := beads.NewMemStore()
	self := north("r")
	self.CityID = ""
	if _, err := Publish(store, Snapshot{}, self, CityScope(), t0, DefaultTTL, ""); err == nil {
		t.Fatal("Publish wrote a record for a city with no identity")
	}
}

// A presence record is never work: not Ready, and work class so a split
// city keeps it in the work store it describes.
func TestRecordIsNotReadyWorkAndStaysWorkClass(t *testing.T) {
	store := beads.NewMemStore()
	rec := publish(t, store, north("r"), CityScope(), t0)
	ready, err := store.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	for _, b := range ready {
		if b.ID == rec.BeadID {
			t.Fatalf("presence record %s is Ready work", rec.BeadID)
		}
	}
	b, err := store.Get(rec.BeadID)
	if err != nil {
		t.Fatal(err)
	}
	if got := coordclass.Classify(b); got != coordclass.ClassWork {
		t.Fatalf("presence record classifies as %s, want work", got)
	}
}

func TestEvaluate(t *testing.T) {
	cases := []struct {
		name   string
		seed   func(t *testing.T, store *beads.MemStore)
		self   Self
		scope  Scope
		now    time.Time
		want   []Kind
		detail string
	}{
		{
			name:  "no other city",
			seed:  func(*testing.T, *beads.MemStore) {},
			self:  north(""),
			scope: RigScope("alpha"),
			now:   t0,
		},
		{
			name: "a restart of this city does not find itself",
			seed: func(t *testing.T, s *beads.MemStore) {
				publish(t, s, north("run-1"), RigScope("alpha"), t0)
			},
			self:  north("run-2"),
			scope: RigScope("alpha"),
			now:   t0.Add(time.Minute),
		},
		{
			name: "a one-shot check of a running city does not find it",
			seed: func(t *testing.T, s *beads.MemStore) {
				publish(t, s, north("run-1"), CityScope(), t0)
			},
			self:  north(""),
			scope: CityScope(),
			now:   t0.Add(time.Minute),
		},
		{
			name: "another live city on the same rig conflicts",
			seed: func(t *testing.T, s *beads.MemStore) {
				publish(t, s, south(), RigScope("alpha"), t0)
			},
			self:   north(""),
			scope:  RigScope("alpha"),
			now:    t0.Add(time.Minute),
			want:   []Kind{Conflict},
			detail: "south",
		},
		{
			name: "a rig name that folds to the same namespace conflicts",
			seed: func(t *testing.T, s *beads.MemStore) {
				publish(t, s, south(), RigScope("My_Rig"), t0)
			},
			self:  north(""),
			scope: RigScope("my-rig"),
			now:   t0.Add(time.Minute),
			want:  []Kind{Conflict},
		},
		{
			name: "another live city on a different rig shares the store apart",
			seed: func(t *testing.T, s *beads.MemStore) {
				publish(t, s, south(), RigScope("beta"), t0)
			},
			self:  north(""),
			scope: RigScope("alpha"),
			now:   t0.Add(time.Minute),
			want:  []Kind{SharedApart},
		},
		{
			name: "two city stores on one store conflict",
			seed: func(t *testing.T, s *beads.MemStore) {
				publish(t, s, south(), CityScope(), t0)
			},
			self:  north(""),
			scope: CityScope(),
			now:   t0.Add(time.Minute),
			want:  []Kind{Conflict},
		},
		{
			name: "another city's city store as this city's rig conflicts",
			seed: func(t *testing.T, s *beads.MemStore) {
				publish(t, s, south(), CityScope(), t0)
			},
			self:  north(""),
			scope: RigScope("alpha"),
			now:   t0.Add(time.Minute),
			want:  []Kind{Conflict},
		},
		{
			name: "another city's rig in this city's city store conflicts",
			seed: func(t *testing.T, s *beads.MemStore) {
				publish(t, s, south(), RigScope("beta"), t0)
			},
			self:  north(""),
			scope: CityScope(),
			now:   t0.Add(time.Minute),
			want:  []Kind{Conflict},
		},
		{
			name: "a record past its TTL is not live",
			seed: func(t *testing.T, s *beads.MemStore) {
				publish(t, s, south(), RigScope("alpha"), t0)
			},
			self:  north(""),
			scope: RigScope("alpha"),
			now:   t0.Add(DefaultTTL),
		},
		{
			name: "a stopped city is not live",
			seed: func(t *testing.T, s *beads.MemStore) {
				rec := publish(t, s, south(), RigScope("alpha"), t0)
				if err := Retire(s, rec, t0.Add(time.Second)); err != nil {
					t.Fatalf("Retire: %v", err)
				}
			},
			self:  north(""),
			scope: RigScope("alpha"),
			now:   t0.Add(time.Minute),
		},
		{
			name: "a copy writing this city's record after its run began is a copy",
			seed: func(t *testing.T, s *beads.MemStore) {
				copied := north("copy-run")
				copied.Host = "host-elsewhere"
				publish(t, s, copied, CityScope(), northSince.Add(15*time.Second))
			},
			self:  north("run-2"),
			scope: CityScope(),
			now:   t0.Add(time.Minute),
			want:  []Kind{Copy},
		},
		{
			name: "a one-shot check does not take its controller's refresh during the read for a copy",
			seed: func(t *testing.T, s *beads.MemStore) {
				// The controller rewrote the record after the check began.
				publish(t, s, north("run-1"), CityScope(), northSince.Add(15*time.Second))
			},
			self:  north(""),
			scope: CityScope(),
			now:   t0.Add(time.Minute),
		},
		{
			name: "a one-shot check still finds a copy writing from another host",
			seed: func(t *testing.T, s *beads.MemStore) {
				copied := north("copy-run")
				copied.Host = "host-elsewhere"
				publish(t, s, copied, CityScope(), northSince.Add(15*time.Second))
			},
			self:  north(""),
			scope: CityScope(),
			now:   t0.Add(time.Minute),
			want:  []Kind{Copy},
		},
		{
			name: "this city's identity live from another directory is a copy",
			seed: func(t *testing.T, s *beads.MemStore) {
				copied := north("copy-run")
				copied.Path = "/srv/north-copy"
				publish(t, s, copied, RigScope("alpha"), t0)
			},
			self:  north(""),
			scope: RigScope("alpha"),
			now:   t0.Add(time.Minute),
			want:  []Kind{Copy},
		},
		{
			name: "this city's record from another host, written before this run, is the city itself",
			seed: func(t *testing.T, s *beads.MemStore) {
				// The run before a crash, under a host name that has changed
				// since (a laptop on another network).
				renamed := north("run-1")
				renamed.Host = "host-renamed"
				publish(t, s, renamed, CityScope(), t0)
			},
			self:  north("run-2"),
			scope: CityScope(),
			now:   t0.Add(time.Minute),
		},
		{
			name: "this run's own record from another host is not a copy",
			seed: func(t *testing.T, s *beads.MemStore) {
				// The host name changed under a running controller: the run id
				// says the record is this run's.
				moved := north("run-2")
				moved.Host = "host-renamed"
				publish(t, s, moved, CityScope(), northSince.Add(time.Second))
			},
			self:  north("run-2"),
			scope: CityScope(),
			now:   t0.Add(time.Minute),
		},
		{
			name: "another identity from this host and directory, written before this run, is this directory's earlier run",
			seed: func(t *testing.T, s *beads.MemStore) {
				// The city directory was recreated (a container without a
				// persistent .gc) after a crash: the old run's record carries
				// an identity this run no longer has.
				lost := north("old-run")
				lost.CityID = "3333cccc3333cccc3333cccc3333cccc"
				publish(t, s, lost, CityScope(), t0)
			},
			self:  north("run-2"),
			scope: CityScope(),
			now:   t0.Add(time.Minute),
		},
		{
			name: "another identity from this host and directory, written after this run began, is another city",
			seed: func(t *testing.T, s *beads.MemStore) {
				twin := north("twin-run")
				twin.CityID = "3333cccc3333cccc3333cccc3333cccc"
				twin.CityName = "twin"
				publish(t, s, twin, CityScope(), northSince.Add(15*time.Second))
			},
			self:  north("run-2"),
			scope: CityScope(),
			now:   t0.Add(time.Minute),
			want:  []Kind{Conflict},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			tc.seed(t, store)
			got := findingsIn(t, store, tc.self, tc.scope, tc.now)
			if fmt.Sprint(kinds(got)) != fmt.Sprint(tc.want) {
				t.Fatalf("findings = %v (%+v), want %v", kinds(got), got, tc.want)
			}
			for _, f := range got {
				if f.Scope != tc.scope {
					t.Fatalf("finding scope = %s, want %s", f.Scope, tc.scope)
				}
				if tc.detail != "" && f.Other.CityName != tc.detail {
					t.Fatalf("finding names city %q, want %q", f.Other.CityName, tc.detail)
				}
			}
		})
	}
}

// Liveness is judged by the record's own expiry, so a reader honors the TTL
// the writer chose.
func TestLiveHonorsTheWritersExpiry(t *testing.T) {
	store := beads.NewMemStore()
	snap, err := Read(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(store, snap, south(), RigScope("alpha"), t0, time.Hour, ""); err != nil {
		t.Fatal(err)
	}
	if fs := findingsIn(t, store, north(""), RigScope("alpha"), t0.Add(30*time.Minute)); len(fs) != 1 {
		t.Fatalf("a record written with a one-hour TTL must be live after 30m: %+v", fs)
	}
}

// A state this version does not know counts as running, so a newer gc's
// record still holds its store; only "stopped" frees it.
func TestUnknownStateCountsAsRunning(t *testing.T) {
	r := Record{State: "draining", ExpiresAt: t0.Add(time.Minute)}
	if !r.Live(t0) {
		t.Fatal("a record in an unknown state is not live")
	}
	r.State = StateStopped
	if r.Live(t0) {
		t.Fatal("a stopped record is live")
	}
}

type failingLister struct{ err error }

func (f failingLister) List(beads.ListQuery) ([]beads.Bead, error) { return nil, f.err }

func TestReadReturnsAStoreError(t *testing.T) {
	boom := errors.New("store unreachable")
	if _, err := Read(failingLister{err: boom}); !errors.Is(err, boom) {
		t.Fatalf("Read error = %v, want it to wrap %v", err, boom)
	}
}

type recordingLister struct{ queries []beads.ListQuery }

func (r *recordingLister) List(q beads.ListQuery) ([]beads.Bead, error) {
	r.queries = append(r.queries, q)
	return nil, nil
}

// Read asks the backing store by label across both tiers: bd keeps an
// infrastructure-typed bead in its wisps tier, and a cached read could miss
// another city's latest refresh.
func TestReadQueriesBothTiersLive(t *testing.T) {
	rl := &recordingLister{}
	if _, err := Read(rl); err != nil {
		t.Fatal(err)
	}
	if len(rl.queries) != 1 {
		t.Fatalf("queries = %d, want 1", len(rl.queries))
	}
	q := rl.queries[0]
	if q.Label != Label || q.TierMode != beads.TierBoth || !q.Live || q.IncludeClosed {
		t.Fatalf("query = %+v, want label %q, both tiers, live, open only", q, Label)
	}
}

func TestReadReportsMalformedRecords(t *testing.T) {
	store := beads.NewMemStore()
	for i, v := range []string{"", "{not json", `{"schema":1,"city":"x","scope":"city","state":"running"}`, `{"schema":1,"city_id":"c","city":"x","scope":"town","state":"running","seen_at":"2026-12-26T10:00:00Z","expires_at":"2026-12-26T10:10:00Z"}`} {
		meta := map[string]string{}
		if v != "" {
			meta[beadmeta.CityPresenceMetadataKey] = v
		}
		if _, err := store.Create(beads.Bead{Title: fmt.Sprintf("bad %d", i), Type: BeadType, Labels: []string{Label}, Metadata: meta}); err != nil {
			t.Fatal(err)
		}
	}
	good := publish(t, store, south(), CityScope(), t0)
	snap, err := Read(store)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Records) != 1 || snap.Records[0].BeadID != good.BeadID {
		t.Fatalf("records = %+v, want only %s", snap.Records, good.BeadID)
	}
	if len(snap.Malformed) != 4 {
		t.Fatalf("malformed = %+v, want 4", snap.Malformed)
	}
	for _, m := range snap.Malformed {
		if m.BeadID == "" || m.Err == nil {
			t.Fatalf("malformed entry must name the bead and why: %+v", m)
		}
	}
}

func TestRetireOfAMissingRecordIsNotAnError(t *testing.T) {
	store := beads.NewMemStore()
	rec := publish(t, store, north("r"), CityScope(), t0)
	if err := store.Delete(rec.BeadID); err != nil {
		t.Fatal(err)
	}
	if err := Retire(store, rec, t0.Add(time.Minute)); err != nil {
		t.Fatalf("Retire of a deleted record: %v", err)
	}
}

func TestDescribeNamesTheOtherCity(t *testing.T) {
	store := beads.NewMemStore()
	publish(t, store, south(), RigScope("alpha"), t0)
	fs := findingsIn(t, store, north(""), RigScope("alpha"), t0.Add(90*time.Second))
	if len(fs) != 1 {
		t.Fatalf("findings = %+v", fs)
	}
	got := fs[0].Describe(t0.Add(90 * time.Second))
	for _, want := range []string{`city "south"`, "host-s", "/srv/south", "rig alpha", "1m30s ago", t0.Add(DefaultTTL).Format(time.RFC3339)} {
		if !strings.Contains(got, want) {
			t.Fatalf("Describe() = %q, want it to contain %q", got, want)
		}
	}
}

// bdLikeStore refuses SetMetadata on an id a subprocess-backed bead store
// never addresses as a bead id, as BdStore does (beads.ErrNotBeadID wrapping
// beads.ErrNotFound), and counts creates.
type bdLikeStore struct {
	*beads.MemStore
	creates int
}

func (s *bdLikeStore) SetMetadata(id, key, value string) error {
	if !beads.IsBdIDSelector(id) {
		return fmt.Errorf("setting metadata: %q is %w: %w", id, beads.ErrNotBeadID, beads.ErrNotFound)
	}
	return s.MemStore.SetMetadata(id, key, value)
}

func (s *bdLikeStore) Create(b beads.Bead) (beads.Bead, error) {
	s.creates++
	return s.MemStore.Create(b)
}

// A record of this city whose bead id the store refuses as not a bead id,
// seen in the future, keeps winning own(). Publish must rewrite the record it
// created itself rather than create another on every refresh.
func TestPublishRewritesThePreviousRecordWhenTheStoreRefusesTheOwnRecordsID(t *testing.T) {
	mem := beads.NewMemStore()
	mem.HonorExplicitIDs = true
	store := &bdLikeStore{MemStore: mem}
	self := north("r")
	future := Record{
		CityID: self.CityID, CityName: self.CityName, Host: self.Host, Path: self.Path,
		Scope: CityScope(), State: StateRunning, RunID: "r",
		SeenAt: t0.Add(24 * time.Hour), ExpiresAt: t0.Add(25 * time.Hour), Version: self.Version,
	}
	value, err := encode(future)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mem.Create(beads.Bead{
		ID: "rig/presence", Title: "gc: presence", Type: BeadType, Labels: []string{Label},
		Metadata: map[string]string{beadmeta.CityPresenceMetadataKey: value},
	}); err != nil {
		t.Fatalf("seeding the record: %v", err)
	}

	prevID := ""
	for i := 0; i < 4; i++ {
		snap, err := Read(store)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		if own, ok := own(snap, self.CityID, CityScope()); !ok || own.BeadID != "rig/presence" {
			t.Fatalf("own() = %+v, %v; the fixture must make the refused record win", own, ok)
		}
		rec, err := Publish(store, snap, self, CityScope(), t0.Add(time.Duration(i)*2*time.Minute), DefaultTTL, prevID)
		if err != nil {
			t.Fatalf("Publish #%d: %v", i, err)
		}
		if prevID != "" && rec.BeadID != prevID {
			t.Fatalf("Publish #%d wrote %s, want the previous record %s rewritten", i, rec.BeadID, prevID)
		}
		prevID = rec.BeadID
	}
	if store.creates != 1 {
		t.Fatalf("Publish created %d records over four refreshes, want 1", store.creates)
	}
}
