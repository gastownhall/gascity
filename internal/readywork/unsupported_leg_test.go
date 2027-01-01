package readywork

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	beadslib "github.com/steveyegge/beads"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// A Beads Cloud gateway in front of a cell that drops metadata filters answers
// a metadata-filtered ready read 501 unless the lane's matches fill the first
// page. Every beads library decodes that 501 into a *bdhttp.ProblemError: the
// one this build links wraps the server-fault sentinel in it, v1.5 wraps the
// portable *beadslib.ErrUnsupported. These tests pin the reader's answer to
// either decode: that leg, and only on a read that pushed metadata predicates, reads as
// empty, the other legs' rows still come back, the leg is never re-read
// without its filter, nothing is retried, and every other failure still fails
// the read.

// gatewayProblem is a problem document the linked beads library decoded, wrapped
// as a store would wrap it.
func gatewayProblem(status int, code, param, reason string) error {
	return fmt.Errorf("native ready: %w", &bdhttp.ProblemError{
		Op: "listReadyWork", ServerURL: "https://cell.example",
		Status: status, Code: code, Param: param, Reason: reason,
	})
}

// gatewayProblemV15 is a problem as beads v1.5 decodes it: it wraps the
// portable unsupported type for ANY 501.
func gatewayProblemV15(status int, code, param, reason string) error {
	return fmt.Errorf("native ready: %w", &bdhttp.ProblemError{
		Op: "listReadyWork", ServerURL: "https://cell.example",
		Status: status, Code: code, Param: param, Reason: reason,
		Err: &beadslib.ErrUnsupported{Op: "listReadyWork", Backend: "http"},
	})
}

// refusalShapes are the gateway's metadata refusal as beads v1.4.2 and v1.5
// decode it.
func refusalShapes() map[string]error {
	return map[string]error{
		"gateway 501, v1.4.2 decode": gatewayProblem(501, "unsupported", "metadata_field", "refused_before_write"),
		"gateway 501, v1.5 decode":   gatewayProblemV15(501, "unsupported", "has_metadata_key", "refused_before_write"),
	}
}

// refusingStore is a leg that answers every ready read through refuse first:
// a non-nil error is the read's answer. It counts every read by kind, so a test
// can show which reads the reader made of it.
type refusingStore struct {
	*narrowingStore
	refuse func(q beads.ReadyQuery) error

	mu            sync.Mutex
	metadataReads int // ready reads that pushed metadata predicates
	plainReads    int // ready reads that pushed none
	lists         int
	gets          int
}

func newRefusingStore(refuse func(beads.ReadyQuery) error, rows ...beads.Bead) *refusingStore {
	return &refusingStore{narrowingStore: newNarrowingStore(rows...), refuse: refuse}
}

// refuseMetadata refuses exactly the reads a stopgapped cell refuses: those
// carrying a metadata predicate.
func refuseMetadata(err error) func(beads.ReadyQuery) error {
	return func(q beads.ReadyQuery) error {
		if len(q.MetadataEquals) > 0 {
			return err
		}
		return nil
	}
}

// refuseAll refuses every ready read.
func refuseAll(err error) func(beads.ReadyQuery) error {
	return func(beads.ReadyQuery) error { return err }
}

func (s *refusingStore) count(q beads.ReadyQuery) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(q.MetadataEquals) > 0 {
		s.metadataReads++
	} else {
		s.plainReads++
	}
}

func (s *refusingStore) Ready(query ...beads.ReadyQuery) ([]beads.Bead, error) {
	q := beads.ReadyQuery{}
	if len(query) > 0 {
		q = query[0]
	}
	s.count(q)
	if err := s.refuse(q); err != nil {
		return nil, err
	}
	return s.narrowingStore.Ready(q)
}

func (s *refusingStore) ReadyOrdered(q beads.ReadyQuery, order beads.ReadyOrder) ([]beads.Bead, bool, error) {
	s.count(q)
	if err := s.refuse(q); err != nil {
		return nil, false, err
	}
	return s.narrowingStore.ReadyOrdered(q, order)
}

// ReadyBlockedByAbsent is the stranded-row listing a split city's reader asks
// a stranding store for; it is a ready read like any other.
func (s *refusingStore) ReadyBlockedByAbsent(q beads.ReadyQuery) ([]beads.Bead, error) {
	s.count(q)
	if err := s.refuse(q); err != nil {
		return nil, err
	}
	return s.MemStore.ReadyBlockedByAbsent(q)
}

func (s *refusingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.mu.Lock()
	s.lists++
	s.mu.Unlock()
	return s.narrowingStore.List(q)
}

func (s *refusingStore) Get(id string) (beads.Bead, error) {
	s.mu.Lock()
	s.gets++
	s.mu.Unlock()
	return s.narrowingStore.Get(id)
}

func (s *refusingStore) reads() (metadata, plain, lists, gets int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.metadataReads, s.plainReads, s.lists, s.gets
}

const testRoute = "rig/worker"

func routedRow(id string) beads.Bead {
	return beads.Bead{ID: id, Title: id, Status: "open", Type: "task", Metadata: map[string]string{"gc.routed_to": testRoute}}
}

// routedQueries are the routed claim tier's two reads: the bounded window and
// the unbounded re-read.
func routedQueries() map[string]Query {
	return map[string]Query{
		"bounded":   {MetadataFields: []string{"gc.routed_to=" + testRoute}, Unassigned: true, ExcludeTypes: []string{"epic"}, Limit: 20},
		"unbounded": {MetadataFields: []string{"gc.routed_to=" + testRoute}, Unassigned: true, ExcludeTypes: []string{"epic"}},
	}
}

// collectNotices returns a context that records every leg notice, and the
// recorded notices.
func collectNotices(ctx context.Context) (context.Context, func() []LegNotice) {
	var mu sync.Mutex
	var got []LegNotice
	ctx = WithLegNotices(ctx, func(n LegNotice) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, n)
	})
	return ctx, func() []LegNotice {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

// splitLegsOver is a split city's two legs: the http work store, then the local
// graph binding.
func splitLegsOver(city, binding beads.Store) []Leg {
	return []Leg{testLeg("city", city), {Label: "graph", Store: binding, ClassBinding: true, ReservedPrefixes: []string{"gcg"}}}
}

// TestNarrowedReadAnswersALegThatRefusesItsMetadataFilterAsEmpty is the
// two-leg federated case of a split city: the http work leg refuses the
// metadata-filtered read, the local graph binding holds a routed workflow step,
// and the step comes back. The refused leg is never read again, with or
// without its filter, and the read reports the leg once.
func TestNarrowedReadAnswersALegThatRefusesItsMetadataFilterAsEmpty(t *testing.T) {
	for shape, refusal := range refusalShapes() {
		for name, q := range routedQueries() {
			t.Run(shape+"/"+name, func(t *testing.T) {
				// The city leg holds a routed row: a read of it without the
				// filter would return it, which is how a plain re-read shows.
				city := newRefusingStore(refuseMetadata(refusal), routedRow("gc-c1"))
				binding := sqliteBinding(t)
				step := mustCreate(t, binding, beads.Bead{Title: "routed step", Type: "task", Metadata: map[string]string{"gc.routed_to": testRoute}})

				ctx, notices := collectNotices(context.Background())
				rows, err := ReadContext(ctx, splitLegsOver(city, binding), q)
				if err != nil {
					t.Fatalf("ReadContext: %v; a 501 on the http leg must not fail the read or hide the graph leg's rows", err)
				}
				if got := rowIDs(rows); !slices.Equal(got, []string{step.ID}) {
					t.Fatalf("rows = %v, want only the graph leg's routed step %s", got, step.ID)
				}
				metadata, plain, lists, _ := city.reads()
				if metadata != 1 {
					t.Errorf("city leg got %d metadata-filtered reads, want exactly 1 (no retry)", metadata)
				}
				if plain != 0 || lists != 0 {
					t.Errorf("city leg got %d plain ready reads and %d lists after its 501, want none (never fall back to an unfiltered read)", plain, lists)
				}
				want := []LegNotice{{Leg: "city", Reason: NoticeMetadataFilterUnsupported}}
				if got := notices(); !slices.Equal(got, want) {
					t.Fatalf("notices = %+v, want %+v", got, want)
				}
			})
		}
	}
}

// TestNarrowedReadKeepsTheOtherLegsRowsOffASplitCity is the same answer on a
// city with rigs and no binding: the rig's routed row comes back.
func TestNarrowedReadKeepsTheOtherLegsRowsOffASplitCity(t *testing.T) {
	for shape, refusal := range refusalShapes() {
		for name, q := range routedQueries() {
			t.Run(shape+"/"+name, func(t *testing.T) {
				city := newRefusingStore(refuseMetadata(refusal), routedRow("gc-c1"))
				rig := newNarrowingStore(routedRow("rr-1"), beads.Bead{ID: "rr-2", Title: "elsewhere", Status: "open", Type: "task", Metadata: map[string]string{"gc.routed_to": "rig/other"}})
				rows, err := ReadContext(context.Background(), []Leg{testLeg("city", city), testLeg("rig r", rig)}, q)
				if err != nil {
					t.Fatalf("ReadContext: %v", err)
				}
				if got := rowIDs(rows); !slices.Equal(got, []string{"rr-1"}) {
					t.Fatalf("rows = %v, want the rig's routed row only", got)
				}
				if metadata, plain, _, _ := city.reads(); metadata != 1 || plain != 0 {
					t.Fatalf("city leg reads: metadata=%d plain=%d, want one metadata read and no plain one", metadata, plain)
				}
			})
		}
	}
}

// TestNarrowedReadNeverReadsARefusedLegWithoutItsFilter forces the narrowed
// read's exactness check to fall back to the plain read: the binding serves a
// work-shaped id that the rig also holds. The fallback reads the other legs
// plain, but the refused leg stays empty: it is neither read without its filter
// nor probed.
func TestNarrowedReadNeverReadsARefusedLegWithoutItsFilter(t *testing.T) {
	for shape, refusal := range refusalShapes() {
		for name, q := range routedQueries() {
			t.Run(shape+"/"+name, func(t *testing.T) {
				city := newRefusingStore(refuseMetadata(refusal), routedRow("gc-c1"))
				rig := newNarrowingStore(beads.Bead{ID: "rr-relic", Title: "stale rig copy", Status: "open", Type: "task", Assignee: "someone-else"})
				binding := sqliteBinding(t)
				forced, ok := binding.(beads.ForeignIDCreator)
				if !ok {
					t.Fatalf("binding %T cannot hold a migrated relic", binding)
				}
				if _, err := forced.CreateWithForeignID(routedRow("rr-relic")); err != nil {
					t.Fatalf("relic: %v", err)
				}
				legs := []Leg{testLeg("city", city), testLeg("rig r", rig), {Label: "graph", Store: binding, ClassBinding: true, ReservedPrefixes: []string{"gcg"}}}

				rows, err := ReadContext(context.Background(), legs, q)
				if err != nil {
					t.Fatalf("ReadContext: %v", err)
				}
				if slices.Contains(rowIDs(rows), "gc-c1") {
					t.Fatalf("rows = %v carry the refused leg's row: it was read without its filter", rowIDs(rows))
				}
				if len(rows) != 0 {
					t.Fatalf("rows = %v, want none: the rig's earlier copy of the relic wins the plain merge and is assigned", rowIDs(rows))
				}
				metadata, plain, lists, gets := city.reads()
				if metadata != 1 || plain != 0 || lists != 0 || gets != 0 {
					t.Fatalf("city leg reads: metadata=%d plain=%d lists=%d gets=%d, want exactly one metadata read and nothing else (the answer holds no relic to ask it about)", metadata, plain, lists, gets)
				}
			})
		}
	}
}

// TestNarrowedReadWithholdsARelicTheRefusedLegHolds: a binding serves a
// migration relic whose work-store copy sits in the refused leg. A plain read
// would judge the work-store copy, which is not in hand, so the relic is not
// served; the refused leg is asked for it by id, never listed.
func TestNarrowedReadWithholdsARelicTheRefusedLegHolds(t *testing.T) {
	for shape, refusal := range refusalShapes() {
		for name, q := range routedQueries() {
			t.Run(shape+"/"+name, func(t *testing.T) {
				// The work store's copy is claimed by someone else.
				city := newRefusingStore(refuseMetadata(refusal), beads.Bead{ID: "gc-relic", Title: "work copy", Status: "in_progress", Type: "task", Assignee: "someone-else"})
				binding := sqliteBinding(t)
				forced, ok := binding.(beads.ForeignIDCreator)
				if !ok {
					t.Fatalf("binding %T cannot hold a migrated relic", binding)
				}
				if _, err := forced.CreateWithForeignID(routedRow("gc-relic")); err != nil {
					t.Fatalf("relic: %v", err)
				}
				step := mustCreate(t, binding, beads.Bead{Title: "routed step", Type: "task", Metadata: map[string]string{"gc.routed_to": testRoute}})

				rows, err := ReadContext(context.Background(), splitLegsOver(city, binding), q)
				if err != nil {
					t.Fatalf("ReadContext: %v", err)
				}
				if got := rowIDs(rows); !slices.Equal(got, []string{step.ID}) {
					t.Fatalf("rows = %v, want only %s: the relic's work copy is in the refused leg", got, step.ID)
				}
				if metadata, plain, lists, gets := city.reads(); metadata != 1 || plain != 0 || lists != 0 || gets != 1 {
					t.Fatalf("city leg reads: metadata=%d plain=%d lists=%d gets=%d, want one metadata read and one probe by id", metadata, plain, lists, gets)
				}
			})
		}
	}
}

// TestBoundedNarrowedReadIsTheUnboundedAnswerCutWhenALegIsRefused: the binding
// serves two relics. The first (gc-y) is held by the refused leg and is
// withheld; the second (rr-x) moves up into the bounded answer, and its earlier
// copy, in the rig, is assigned to someone else. A plain read keeps the rig's
// copy, which --unassigned rejects. So the bounded answer must be the
// unbounded one cut to Limit: rr-x is probed although it was past the first
// Limit before gc-y was withheld.
func TestBoundedNarrowedReadIsTheUnboundedAnswerCutWhenALegIsRefused(t *testing.T) {
	for shape, refusal := range refusalShapes() {
		t.Run(shape, func(t *testing.T) {
			p0, p1 := 0, 1
			city := newRefusingStore(refuseMetadata(refusal), routedRow("gc-y"))
			rig := newNarrowingStore(beads.Bead{ID: "rr-x", Title: "rig copy", Status: "open", Type: "task", Assignee: "someone-else", Metadata: map[string]string{"gc.routed_to": testRoute}})
			binding := sqliteBinding(t)
			forced, ok := binding.(beads.ForeignIDCreator)
			if !ok {
				t.Fatalf("binding %T cannot hold a migrated relic", binding)
			}
			y := routedRow("gc-y")
			y.Priority = &p0
			x := routedRow("rr-x")
			x.Priority = &p1
			for _, relic := range []beads.Bead{y, x} {
				if _, err := forced.CreateWithForeignID(relic); err != nil {
					t.Fatalf("relic %s: %v", relic.ID, err)
				}
			}
			legs := []Leg{testLeg("city", city), testLeg("rig r", rig), {Label: "graph", Store: binding, ClassBinding: true, ReservedPrefixes: []string{"gcg"}}}
			bounded := Query{MetadataFields: []string{"gc.routed_to=" + testRoute}, Unassigned: true, ExcludeTypes: []string{"epic"}, Limit: 1}
			unbounded := bounded
			unbounded.Limit = 0

			rows, err := ReadContext(context.Background(), legs, bounded)
			if err != nil {
				t.Fatalf("bounded ReadContext: %v", err)
			}
			urows, err := ReadContext(context.Background(), legs, unbounded)
			if err != nil {
				t.Fatalf("unbounded ReadContext: %v", err)
			}
			want := rowIDs(urows)
			if len(want) > bounded.Limit {
				want = want[:bounded.Limit]
			}
			if got := rowIDs(rows); !slices.Equal(got, want) {
				t.Fatalf("bounded answer %v, want the unbounded answer cut to %d: %v", got, bounded.Limit, want)
			}
			if slices.Contains(rowIDs(rows), "rr-x") {
				t.Fatalf("bounded answer %v serves relic rr-x, whose earlier copy in the rig is assigned", rowIDs(rows))
			}
		})
	}
}

// TestReadsThatAreNotMetadataFilteredStillFailOnTheRefusal pins the gate's
// other half: a read that pushed no metadata predicate, plain or narrowed by
// the assignee alone, fails on the same refusal as it always did.
func TestReadsThatAreNotMetadataFilteredStillFailOnTheRefusal(t *testing.T) {
	for shape, refusal := range refusalShapes() {
		for name, q := range map[string]Query{
			"plain":             {},
			"plain bounded":     {Limit: 5},
			"assignee":          {Assignee: "worker-1"},
			"assignee bounded":  {Assignee: "worker-1", Limit: 1},
			"unassigned":        {Unassigned: true},
			"bare metadata key": {MetadataFields: []string{"gc.routed_to"}},
			"in progress":       {Status: StatusInProgress, Assignee: "worker-1"},
			"open":              {Status: StatusOpen},
		} {
			t.Run(shape+"/"+name, func(t *testing.T) {
				city := newRefusingStore(refuseAll(refusal), routedRow("gc-c1"))
				listing := refusingLister{refusingStore: city, err: refusal}
				legs := []Leg{testLeg("city", listing), testLeg("rig r", newNarrowingStore(routedRow("rr-1")))}
				ctx, notices := collectNotices(context.Background())
				_, err := ReadContext(ctx, legs, q)
				if err == nil {
					t.Fatal("ReadContext succeeded; the refusal of a read with no metadata predicate must fail it")
				}
				if !strings.Contains(err.Error(), "city store") || !errors.Is(err, errors.Unwrap(refusal)) {
					t.Fatalf("err = %v, want the city leg's refusal", err)
				}
				if got := notices(); len(got) != 0 {
					t.Fatalf("notices = %+v, want none for a failed read", got)
				}
			})
		}
	}
}

// refusingLister also refuses every list, for the --status arms.
type refusingLister struct {
	*refusingStore
	err error
}

func (s refusingLister) List(q beads.ListQuery) ([]beads.Bead, error) {
	_, _ = s.refusingStore.List(q)
	return nil, s.err
}

// TestMetadataFilteredReadsStillFailOnEveryOtherError pins that only the
// gateway's metadata refusal is answered empty: a 501 that names no metadata
// parameter (a cell's own, re-minted by the gateway), one naming another
// parameter or carrying another code or reason, in either library's decode,
// the unsupported type without that problem (a client-side refusal, a
// capability the server does not advertise), any other 5xx, a 429, a
// transport error and any other error fail the read, each read once.
func TestMetadataFilteredReadsStillFailOnEveryOtherError(t *testing.T) {
	for name, cause := range map[string]error{
		"501 re-minted, no param or reason": gatewayProblem(501, "unsupported", "", ""),
		"v1.5 decode, re-minted":            gatewayProblemV15(501, "unsupported", "", ""),
		"v1.5 decode, another param":        gatewayProblemV15(501, "unsupported", "sort", "refused_before_write"),
		"bare typed unsupported":            &beadslib.ErrUnsupported{Op: "Reader.Ready", Backend: "http"},
		"client-side unsupported":           fmt.Errorf("ready: %w", &bdhttp.UnsupportedError{Unsup: &beadslib.ErrUnsupported{Op: "Reader.Ready", Backend: "http"}}),
		"capability not advertised":         fmt.Errorf("ready: %w", &bdhttp.CapabilityError{Op: "listReadyWork", Capability: "filters.metadata"}),
		"501 a cell's own, no param":        gatewayProblem(501, "unsupported", "", "refused_before_write"),
		"501 another param":                 gatewayProblem(501, "unsupported", "sort", "refused_before_write"),
		"501 another code":                  gatewayProblem(501, "not_implemented", "metadata_field", "refused_before_write"),
		"501 another reason":                gatewayProblem(501, "unsupported", "metadata_field", "outcome_unknown"),
		"500":                               gatewayProblem(500, "internal", "", ""),
		"503 with the metadata members":     gatewayProblem(503, "unsupported", "metadata_field", "refused_before_write"),
		"502":                               gatewayProblem(502, "upstream", "", ""),
		"503 unavailable":                   gatewayProblem(503, "unavailable", "", ""),
		"429 rate limited":                  gatewayProblem(429, "rate_limited", "", ""),
		"busy sentinel":                     fmt.Errorf("ready: %w", bdhttp.ErrBusy),
		"server fault sentinel":             fmt.Errorf("ready: %w", bdhttp.ErrServerFault),
		"transport":                         errors.New(`Get "https://cell.example/v0/beads/ready": dial tcp: connection refused`),
		"other":                             errors.New("ready: something else"),
		"not found":                         fmt.Errorf("ready: %w", beads.ErrNotFound),
	} {
		for qname, q := range routedQueries() {
			t.Run(name+"/"+qname, func(t *testing.T) {
				city := newRefusingStore(refuseMetadata(cause), routedRow("gc-c1"))
				legs := []Leg{testLeg("city", city), testLeg("rig r", newNarrowingStore(routedRow("rr-1")))}
				ctx, notices := collectNotices(context.Background())
				_, err := ReadContext(ctx, legs, q)
				if err == nil || !errors.Is(err, cause) {
					t.Fatalf("err = %v, want the read to fail with %v", err, cause)
				}
				if metadata, plain, _, _ := city.reads(); metadata != 1 || plain != 0 {
					t.Fatalf("city leg reads: metadata=%d plain=%d, want one metadata read and no other (no retry, no fallback)", metadata, plain)
				}
				if got := notices(); len(got) != 0 {
					t.Fatalf("notices = %+v, want none", got)
				}
			})
		}
	}
}

// TestLegNoticesReachEveryObserver pins that a nested observer does not hide
// the outer one: the API handler and the controller's counter both observe the
// same read.
func TestLegNoticesReachEveryObserver(t *testing.T) {
	outer, outerGot := collectNotices(context.Background())
	inner, innerGot := collectNotices(outer)
	n := LegNotice{Leg: "city", Reason: NoticeMetadataFilterUnsupported}
	ReportLegNotice(inner, n)
	ReportLegNotice(context.Background(), n) // no observer: a no-op
	if got := innerGot(); !slices.Equal(got, []LegNotice{n}) {
		t.Fatalf("inner observer got %+v", got)
	}
	if got := outerGot(); !slices.Equal(got, []LegNotice{n}) {
		t.Fatalf("outer observer got %+v", got)
	}
}

// TestLegNoticeWarningNamesTheLegAndTheReasonOnly pins the warning line: the
// prefix gc hook forwards, the leg, the reason, and nothing alarming.
func TestLegNoticeWarningNamesTheLegAndTheReasonOnly(t *testing.T) {
	got := LegNotice{Leg: "city", Reason: NoticeMetadataFilterUnsupported}.Warning()
	want := "gc ready: warning: city store refused a metadata-filtered read (unsupported); treating that routed lane as empty until the server supports it"
	if got != want {
		t.Fatalf("Warning() = %q, want %q", got, want)
	}
	if !strings.HasPrefix(got, WarningPrefix) {
		t.Fatalf("Warning() = %q, want the %q prefix", got, WarningPrefix)
	}
}
