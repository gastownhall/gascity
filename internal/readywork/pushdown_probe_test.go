package readywork

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// gettingStore is a narrowingStore that counts the point reads made against
// it. The relic probes behind a narrowed read are those point reads: one Get
// per answer row a class binding serves under a work-shaped id, per earlier
// leg. On a bd-backed leg a Get that misses is two bd subprocesses, so the
// count is the cost the probes put on the backend.
type gettingStore struct {
	*narrowingStore
	gets atomic.Int64
}

func (s *gettingStore) Get(id string) (beads.Bead, error) {
	s.gets.Add(1)
	return s.narrowingStore.Get(id)
}

func newGettingStore(rows ...beads.Bead) *gettingStore {
	return &gettingStore{narrowingStore: newNarrowingStore(rows...)}
}

// bindingRows returns n unassigned ready rows under work-shaped ids. A leg built
// without ReservedPrefixes holds no reserved namespace, so every one of them is
// a row the narrowed answer's relic guard must account for.
func bindingRows(prefix string, n int, base time.Time, mutate ...func(*beads.Bead)) []beads.Bead {
	rows := make([]beads.Bead, 0, n)
	for i := range n {
		rows = append(rows, readyRow(fmt.Sprintf("%s-%03d", prefix, i), 1, base.Add(time.Duration(i)*time.Minute), mutate...))
	}
	return rows
}

// plainReference answers q over unnarrowed copies of the same rows: the answer
// every narrowed read must equal.
func plainReference(t *testing.T, workRows, graphRows []beads.Bead, q Query) []ReadyBead {
	t.Helper()
	legs := []Leg{
		testLeg("city", ignoringStore{beads.NewMemStoreFrom(0, workRows, nil)}),
		{Label: "graph", Store: ignoringStore{beads.NewMemStoreFrom(0, graphRows, nil)}, ClassBinding: true},
	}
	want, err := Read(legs, q)
	if err != nil {
		t.Fatalf("Read (plain reference): %v", err)
	}
	return want
}

// plainReadsOf counts the ready reads s answered without the unassigned
// narrowing: the reads a held relic sends plain.
func plainReadsOf(s *narrowingStore) (plain int) {
	for _, q := range s.readyQueries() {
		if !q.Unassigned {
			plain++
		}
	}
	return plain
}

// TestReadRelicProbesStopAtTheFirstHeldID pins the short circuit. One earlier
// leg holding one served id is enough to send the read plain, so once a probe
// finds its id held, the probes not yet started must not read. Here every row
// the binding serves is a relic the work leg also holds (assigned there, so the
// narrowed work read leaves its copy behind), which is the shape a migrated
// city's uncleared work store has. Before the short circuit every row was
// probed even though the first hit had already decided the answer.
func TestReadRelicProbesStopAtTheFirstHeldID(t *testing.T) {
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	const relics = 32
	workRows := bindingRows("w", relics, base, func(b *beads.Bead) { b.Assignee = "someone" })
	graphRows := bindingRows("w", relics, base)

	work, graph := newGettingStore(workRows...), newNarrowingStore(graphRows...)
	legs := []Leg{testLeg("city", work), {Label: "graph", Store: graph, ClassBinding: true}}

	q := Query{Unassigned: true}
	got, err := Read(legs, q)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if want := plainReference(t, workRows, graphRows, q); !reflect.DeepEqual(got, want) {
		t.Fatalf("narrowed answer = %+v\nwant the plain answer %+v", got, want)
	}
	gets := work.gets.Load()
	if gets == 0 {
		t.Fatal("no relic probe reached the work leg; the guard did not run")
	}
	if gets > LegFanOut {
		t.Fatalf("relic probes made %d point reads after the first held id; want at most the %d already in flight", gets, LegFanOut)
	}
	if plain := plainReadsOf(work.narrowingStore); plain == 0 {
		t.Fatal("a held relic did not send the read plain")
	}
}

// TestReadRelicProbesAreNotCapped pins that a large probe set with no held id
// keeps the narrowed answer: every probe runs and misses, and no leg is read
// plain. Going plain past some count would trade those point reads for a whole,
// unlimited ready read of every leg, which the in-process http lane can refuse
// outright past the client's unlimited-read cap.
func TestReadRelicProbesAreNotCapped(t *testing.T) {
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	workRows := bindingRows("w", 5, base)
	graphRows := bindingRows("g", 40, base)

	work, graph := newGettingStore(workRows...), newNarrowingStore(graphRows...)
	legs := []Leg{testLeg("city", work), {Label: "graph", Store: graph, ClassBinding: true}}

	q := Query{Unassigned: true}
	got, err := Read(legs, q)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if want := plainReference(t, workRows, graphRows, q); !reflect.DeepEqual(got, want) {
		t.Fatalf("answer = %+v\nwant the plain answer %+v", got, want)
	}
	if gets := work.gets.Load(); gets != int64(len(graphRows)) {
		t.Fatalf("relic probes made %d point reads; want one per served binding row (%d)", gets, len(graphRows))
	}
	if plain := plainReadsOf(work.narrowingStore); plain != 0 {
		t.Fatalf("the work leg was read plain %d times; clean probes keep the narrowed answer", plain)
	}
}

// failingGetStore is a gettingStore whose point reads fail with an error that
// is not a miss: a leg that cannot say whether it holds an id.
type failingGetStore struct{ *gettingStore }

func (s failingGetStore) Get(id string) (beads.Bead, error) {
	s.gets.Add(1)
	return beads.Bead{}, fmt.Errorf("getting %s: store unavailable", id)
}

// TestReadRelicProbeThatCannotSayCountsAsHeld pins that a probe whose leg
// cannot say whether it holds the id (an error that is not a miss) counts as
// held: the read goes plain, and the probes after it are skipped.
func TestReadRelicProbeThatCannotSayCountsAsHeld(t *testing.T) {
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	workRows := bindingRows("w", 5, base)
	graphRows := bindingRows("g", 32, base)

	work := failingGetStore{newGettingStore(workRows...)}
	graph := newNarrowingStore(graphRows...)
	legs := []Leg{testLeg("city", work), {Label: "graph", Store: graph, ClassBinding: true}}

	q := Query{Unassigned: true}
	got, err := Read(legs, q)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if want := plainReference(t, workRows, graphRows, q); !reflect.DeepEqual(got, want) {
		t.Fatalf("answer = %+v\nwant the plain answer %+v", got, want)
	}
	if plain := plainReadsOf(work.narrowingStore); plain == 0 {
		t.Fatal("a probe that could not say did not send the read plain")
	}
	if gets := work.gets.Load(); gets == 0 || gets > LegFanOut {
		t.Fatalf("relic probes made %d point reads; want at least one and at most the %d in flight when the first could not say", gets, LegFanOut)
	}
}

// TestReadRelicProbesKeepTheNarrowedAnswerWhenNoLegHoldsTheRows is the
// control: a binding serving a few work-shaped rows no earlier leg holds is
// probed once per row and keeps the narrowed answer, with no plain read.
func TestReadRelicProbesKeepTheNarrowedAnswerWhenNoLegHoldsTheRows(t *testing.T) {
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	workRows := bindingRows("w", 5, base)
	graphRows := bindingRows("g", 3, base)

	work, graph := newGettingStore(workRows...), newNarrowingStore(graphRows...)
	legs := []Leg{testLeg("city", work), {Label: "graph", Store: graph, ClassBinding: true}}

	q := Query{Unassigned: true}
	got, err := Read(legs, q)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if want := plainReference(t, workRows, graphRows, q); !reflect.DeepEqual(got, want) {
		t.Fatalf("answer = %+v\nwant the plain answer %+v", got, want)
	}
	if gets := work.gets.Load(); gets != int64(len(graphRows)) {
		t.Fatalf("relic probes made %d point reads; want one per served binding row (%d)", gets, len(graphRows))
	}
	if plain := plainReadsOf(work.narrowingStore); plain != 0 {
		t.Fatalf("the work leg was read plain %d times; nothing it holds conflicts", plain)
	}
}

// routedRelic is a routed, unassigned ready row under a work-shaped id: a
// migration relic a class binding serves on the routed claim tier.
func routedRelic(id string, priority int, created time.Time) beads.Bead {
	return readyRow(id, priority, created, func(b *beads.Bead) {
		b.Metadata = map[string]string{"gc.routed_to": testRoute}
	})
}

// heldFirstStore is a gettingStore that holds back its point reads of some
// ids (gated) until release is closed, and closes asked when held is read. The
// probes run concurrently, and the scheduler may run held's probe late or pause
// it between its Get and recording the hit, so without holding the others back
// a count of the probes after it measures scheduling, not the early stop. Run
// inside a synctest bubble, a test waits for every goroutine to block (held's
// probe has then returned and recorded its answer, since nothing holds it
// back), and only then releases the held-back reads; asked tells it whether
// held was read at all.
type heldFirstStore struct {
	*gettingStore
	held    string
	gated   func(id string) bool
	asked   chan struct{}
	once    sync.Once
	release chan struct{}
}

func newHeldFirstStore(held string, gated func(string) bool, release chan struct{}, rows ...beads.Bead) *heldFirstStore {
	return &heldFirstStore{gettingStore: newGettingStore(rows...), held: held, gated: gated, asked: make(chan struct{}), release: release}
}

func (s *heldFirstStore) Get(id string) (beads.Bead, error) {
	switch {
	case id == s.held:
		s.once.Do(func() { close(s.asked) })
	case s.gated(id):
		<-s.release
	}
	return s.gettingStore.Get(id)
}

// wasAsked reports whether held was read.
func (s *heldFirstStore) wasAsked() bool {
	select {
	case <-s.asked:
		return true
	default:
		return false
	}
}

// TestBoundedReadWithARefusedLegStopsAtAHeldIDPastTheCut pins the early stop
// together with the refused-leg rule that the answer is not cut to Limit
// before probing. The refused city leg holds gc-y0, the binding's first row,
// so withholdRefusedCopies withholds it, and rr-x, past the first Limit, moves
// up. The rig's earlier copy of rr-x is assigned to someone else, so a plain
// read keeps that copy and --unassigned rejects it. The probes must reach rr-x
// although it is past the old cut, find it held, stop there (the forty clean
// rows after it are not all probed), and send the read plain, skipping the
// refused leg. The answer is the unbounded answer cut to Limit.
func TestBoundedReadWithARefusedLegStopsAtAHeldIDPastTheCut(t *testing.T) {
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	const clean = 40
	build := func(refusal error, release chan struct{}) (city *refusingStore, rig *heldFirstStore, legs []Leg) {
		city = newRefusingStore(refuseMetadata(refusal), routedRow("gc-c1"), routedRelic("gc-y0", 0, base))
		isClean := func(id string) bool { return strings.HasPrefix(id, "rr-0") }
		rig = newHeldFirstStore("rr-x", isClean, release, readyRow("rr-x", 1, base, func(b *beads.Bead) {
			b.Assignee = "someone-else"
			b.Metadata = map[string]string{"gc.routed_to": testRoute}
		}))
		graphRows := []beads.Bead{routedRelic("gc-y0", 0, base), routedRelic("rr-x", 1, base)}
		for i := range clean {
			graphRows = append(graphRows, routedRelic(fmt.Sprintf("rr-%03d", i), 2, base.Add(time.Duration(i)*time.Minute)))
		}
		graph := newNarrowingStore(graphRows...)
		legs = []Leg{testLeg("city", city), testLeg("rig r", rig), {Label: "graph", Store: graph, ClassBinding: true, ReservedPrefixes: []string{"gcg"}}}
		return city, rig, legs
	}
	for shape, refusal := range refusalShapes() {
		t.Run(shape, func(t *testing.T) {
			bounded := Query{MetadataFields: []string{"gc.routed_to=" + testRoute}, Unassigned: true, ExcludeTypes: []string{"epic"}, Limit: 1}
			unbounded := bounded
			unbounded.Limit = 0

			var (
				city  *refusingStore
				rig   *heldFirstStore
				asked bool
				rows  []ReadyBead
				err   error
			)
			synctest.Test(t, func(*testing.T) {
				var legs []Leg
				city, rig, legs = build(refusal, make(chan struct{}))
				done := make(chan struct{})
				go func() {
					defer close(done)
					rows, err = ReadContext(context.Background(), legs, bounded)
				}()
				// Every goroutine is blocked: rr-x's probe, the second, has
				// returned and recorded the hit (nothing holds it back), and
				// the clean probes started before that are held back. Only now
				// may they read.
				synctest.Wait()
				asked = rig.wasAsked()
				close(rig.release)
				<-done
			})
			if err != nil {
				t.Fatalf("bounded ReadContext: %v", err)
			}
			open := make(chan struct{})
			close(open)
			_, _, ulegs := build(refusal, open)
			urows, err := ReadContext(context.Background(), ulegs, unbounded)
			if err != nil {
				t.Fatalf("unbounded ReadContext: %v", err)
			}
			want := rowIDs(urows)
			if len(want) > bounded.Limit {
				want = want[:bounded.Limit]
			}
			if got := rowIDs(rows); !slices.Equal(got, want) || !slices.Equal(got, []string{"rr-000"}) {
				t.Fatalf("bounded answer %v, want the unbounded answer cut to %d (%v), which is [rr-000]", got, bounded.Limit, want)
			}
			if !asked {
				t.Fatal("rr-x, the held id past the old cut, was not probed")
			}
			// rr-x is the second probe, and every probe of a clean row is
			// held back until rr-x's hit is recorded. So only gc-y0, rr-x and
			// the clean probes that had a slot then (LegFanOut-1 at most) read;
			// every later probe sees the hit and skips. gc-y0's probe may
			// itself be skipped, if rr-x answers first.
			if gets := rig.gets.Load(); gets > LegFanOut+1 {
				t.Fatalf("the rig was probed %d times; the probes did not stop at rr-x (want at most %d, of %d candidates)", gets, LegFanOut+1, clean+2)
			}
			if plain := plainReadsOf(rig.narrowingStore); plain == 0 {
				t.Fatal("the held rr-x did not send the read plain")
			}
			metadata, plain, lists, cityGets := city.reads()
			if metadata != 1 || plain != 0 || lists != 0 {
				t.Fatalf("refused city leg reads: metadata=%d plain=%d lists=%d; want one metadata read, and the plain fallback to skip it", metadata, plain, lists)
			}
			// withholdRefusedCopies asks the refused leg about every candidate
			// of the plain answer: gc-y0 and the clean rows (rr-x's kept copy
			// is the rig's assigned one, which the predicates drop). Nothing
			// else asks it: narrowedAnswerIsExact skips a refused leg.
			if cityGets != clean+1 {
				t.Fatalf("refused city leg was probed %d times; want exactly %d (each candidate once, by withholdRefusedCopies alone)", cityGets, clean+1)
			}
		})
	}
}

// TestRefusedLegProbesJudgeEveryHeldRelic pins that the early stop is
// narrowedAnswerIsExact's alone. The refused city leg holds two relics the
// binding serves, gc-a first and gc-b last, with thirty clean rows between.
// withholdRefusedCopies withholds each held id, so finding gc-a held must not
// stop it short of gc-b: both are withheld, and every candidate is asked
// exactly once.
func TestRefusedLegProbesJudgeEveryHeldRelic(t *testing.T) {
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	const clean = 30
	for shape, refusal := range refusalShapes() {
		for name, q := range routedQueries() {
			t.Run(shape+"/"+name, func(t *testing.T) {
				city := newRefusingStore(refuseMetadata(refusal), routedRow("gc-c1"),
					readyRow("gc-a", 0, base, func(b *beads.Bead) { b.Assignee = "someone-else" }),
					readyRow("gc-b", 3, base, func(b *beads.Bead) { b.Assignee = "someone-else" }))
				graphRows := []beads.Bead{routedRelic("gc-a", 0, base)}
				var cleanIDs []string
				for i := range clean {
					id := fmt.Sprintf("rr-%03d", i)
					cleanIDs = append(cleanIDs, id)
					graphRows = append(graphRows, routedRelic(id, 1, base.Add(time.Duration(i)*time.Minute)))
				}
				graphRows = append(graphRows, routedRelic("gc-b", 3, base))
				graph := newNarrowingStore(graphRows...)
				legs := []Leg{testLeg("city", city), {Label: "graph", Store: graph, ClassBinding: true, ReservedPrefixes: []string{"gcg"}}}

				rows, err := ReadContext(context.Background(), legs, q)
				if err != nil {
					t.Fatalf("ReadContext: %v", err)
				}
				got := rowIDs(rows)
				if slices.Contains(got, "gc-a") || slices.Contains(got, "gc-b") {
					t.Fatalf("rows = %v serve a relic whose work copy is in the refused leg; both gc-a and gc-b must be withheld", got)
				}
				want := cleanIDs
				if q.Limit > 0 && len(want) > q.Limit {
					want = want[:q.Limit]
				}
				if !slices.Equal(got, want) {
					t.Fatalf("rows = %v, want %v", got, want)
				}
				metadata, plain, lists, gets := city.reads()
				if metadata != 1 || plain != 0 || lists != 0 {
					t.Fatalf("refused city leg reads: metadata=%d plain=%d lists=%d; want one metadata read and nothing else listed", metadata, plain, lists)
				}
				if gets != clean+2 {
					t.Fatalf("refused city leg was probed %d times; want every candidate judged once (%d)", gets, clean+2)
				}
			})
		}
	}
}
