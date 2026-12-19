package readywork

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
)

// TestNativeInputAdmissionWithholdsAStepWhoseInputIsHeld pins ga-l1ltlb
// (#8832): a native workflow step launched on an input work bead must not be
// served as ready work while that input carries a canonical dispatch hold. The
// step has no local blocking edge; the input relation (root
// gc.input_convoy_id -> convoy tracks input) is the only thing tying it to
// the held input.
func TestNativeInputAdmissionWithholdsAStepWhoseInputIsHeld(t *testing.T) {
	store := beads.NewMemStore()
	input := mustCreate(t, store, beads.Bead{
		Title:  "input",
		Type:   "task",
		Labels: []string{beadmeta.HoldExternalLabel},
	})
	cv := mustCreate(t, store, beads.Bead{Title: "input convoy", Type: "convoy"})
	if err := store.DepAdd(cv.ID, input.ID, "tracks"); err != nil {
		t.Fatalf("convoy tracks input: %v", err)
	}
	root := mustCreate(t, store, beads.Bead{
		Title:    "native root",
		Type:     "molecule",
		Metadata: map[string]string{beadmeta.InputConvoyIDMetadataKey: cv.ID},
	})
	step := mustCreate(t, store, beads.Bead{
		Title: "graph-step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": root.ID,
			"gc.routed_to":    "rig/pool",
		},
	})

	got := readIDs(t, []Leg{testLeg("city", store)}, Query{MetadataFields: []string{"gc.routed_to=rig/pool"}})
	if slices.Contains(got, step.ID) {
		t.Fatalf("Ready(pool) = %v contains graph-step %s whose input %s carries %s; want it withheld until the input is released",
			got, step.ID, input.ID, beadmeta.HoldExternalLabel)
	}
}

// inputFixture is one native workflow over one input convoy: the root and its
// step in graph, the convoy and its members in work (one store when unsplit).
type inputFixture struct {
	work, graph beads.Store
	legs        []Leg
	convoy      beads.Bead
	root        beads.Bead
	step        beads.Bead
}

// newInputFixture pours a workflow whose input convoy tracks members, each
// created in the work store. split serves the graph class from a SQLite
// binding beside a work store, as a split city does.
func newInputFixture(t *testing.T, split bool, members ...beads.Bead) (inputFixture, []beads.Bead) {
	t.Helper()
	var f inputFixture
	if split {
		f.work = splittest.NewWorkStore(t, "gc")
		f.graph = sqliteBinding(t)
		f.legs = splitLegs(f.work, f.graph)
	} else {
		f.work = beads.NewMemStore()
		f.graph = f.work
		f.legs = []Leg{testLeg("city", f.work)}
	}
	f.convoy = mustCreate(t, f.work, beads.Bead{Title: "input convoy", Type: "convoy"})
	created := make([]beads.Bead, 0, len(members))
	for _, m := range members {
		if m.Type == "" {
			m.Type = "task"
		}
		b := mustCreate(t, f.work, m)
		if err := f.work.DepAdd(f.convoy.ID, b.ID, "tracks"); err != nil {
			t.Fatalf("convoy tracks %s: %v", b.ID, err)
		}
		created = append(created, b)
	}
	f.root = mustCreate(t, f.graph, beads.Bead{
		Title:    "native root",
		Type:     "task",
		Metadata: map[string]string{beadmeta.InputConvoyIDMetadataKey: f.convoy.ID, beadmeta.KindMetadataKey: beadmeta.KindWorkflow},
	})
	f.root = mustUpdateStatus(t, f.graph, f.root.ID, "in_progress")
	f.step = f.addStep(t, nil)
	return f, created
}

// addStep pours one more step of the fixture's workflow, with extra metadata.
func (f inputFixture) addStep(t *testing.T, extra map[string]string) beads.Bead {
	t.Helper()
	meta := map[string]string{beadmeta.RootBeadIDMetadataKey: f.root.ID}
	for k, v := range extra {
		meta[k] = v
	}
	return mustCreate(t, f.graph, beads.Bead{Title: "graph-step", Type: "task", Metadata: meta})
}

// mustUpdateStatus moves id to status and returns the bead as stored.
func mustUpdateStatus(t *testing.T, store beads.Store, id, status string) beads.Bead {
	t.Helper()
	if err := store.Update(id, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("setting %s to %s: %v", id, status, err)
	}
	b, err := store.Get(id)
	if err != nil {
		t.Fatalf("reading %s: %v", id, err)
	}
	return b
}

// forEachCity runs fn on an unsplit and on a split city.
func forEachCity(t *testing.T, fn func(t *testing.T, split bool)) {
	for _, split := range []bool{false, true} {
		name := "unsplit"
		if split {
			name = "split"
		}
		t.Run(name, func(t *testing.T) { fn(t, split) })
	}
}

// TestReadyArmWithholdsAStepWhoseInputCarriesADispatchHold pins AC-1 on a
// unified store and on a split city: the held-input step is absent from the
// ready arm, and a plain ready row is served as before.
func TestReadyArmWithholdsAStepWhoseInputCarriesADispatchHold(t *testing.T) {
	forEachCity(t, func(t *testing.T, split bool) {
		f, members := newInputFixture(t, split, beads.Bead{Title: "input", Labels: []string{beadmeta.HoldExternalLabel}})
		plain := mustCreate(t, f.work, beads.Bead{Title: "plain", Type: "task"})

		got := readIDs(t, f.legs, Query{})
		if slices.Contains(got, f.step.ID) {
			t.Fatalf("ready = %v serves step %s whose input %s carries %s", got, f.step.ID, members[0].ID, beadmeta.HoldExternalLabel)
		}
		if !slices.Contains(got, plain.ID) {
			t.Fatalf("ready = %v leaves out the plain ready row %s", got, plain.ID)
		}
	})
}

// judgeStep judges f.step with a fresh admission at now.
func judgeStep(t *testing.T, f inputFixture, now time.Time) InputVerdict {
	t.Helper()
	step, err := f.graph.Get(f.step.ID)
	if err != nil {
		t.Fatalf("reading step %s: %v", f.step.ID, err)
	}
	v, err := NewInputAdmission(f.legs, func() time.Time { return now }).Judge(context.Background(), step)
	if err != nil {
		t.Fatalf("Judge(%s): %v", f.step.ID, err)
	}
	return v
}

// TestInputAdmissionWithholdsADeferredOrBlockedInputUntilItLifts pins AC-9:
// an otherwise admissible member that is deferred (a deferred status, a future
// defer_until, IndefinitelyDeferred) or that bd records as blocked withholds
// the step, with that reason, and the step is admitted again once the
// deferral lifts or the status returns to open, with no write to the workflow.
func TestInputAdmissionWithholdsADeferredOrBlockedInputUntilItLifts(t *testing.T) {
	now := time.Now()
	later := now.Add(time.Hour)
	reopen := func(t *testing.T, f inputFixture, id string) time.Time {
		mustUpdateStatus(t, f.work, id, "open")
		return now
	}
	cases := []struct {
		name   string
		member beads.Bead
		setup  func(t *testing.T, f inputFixture, id string)
		reason InputHoldReason
		lift   func(t *testing.T, f inputFixture, id string) time.Time
	}{
		{
			name:   "deferred status",
			member: beads.Bead{Title: "input"},
			setup:  func(t *testing.T, f inputFixture, id string) { mustUpdateStatus(t, f.work, id, "deferred") },
			reason: InputHoldDeferred,
			lift:   reopen,
		},
		{
			name:   "future defer_until",
			member: beads.Bead{Title: "input", DeferUntil: &later},
			reason: InputHoldDeferred,
			lift: func(*testing.T, inputFixture, string) time.Time {
				return later.Add(time.Minute)
			},
		},
		{
			name:   "indefinitely deferred",
			member: beads.Bead{Title: "input", IndefinitelyDeferred: true},
			reason: InputHoldDeferred,
			lift:   reopen,
		},
		{
			name:   "bd blocked status",
			member: beads.Bead{Title: "input", SourceStatus: "blocked"},
			reason: InputHoldBlocked,
			lift:   reopen,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, members := newInputFixture(t, false, tc.member)
			id := members[0].ID
			if tc.setup != nil {
				tc.setup(t, f, id)
			}
			v := judgeStep(t, f, now)
			if !v.Withheld || v.Reason != tc.reason || v.MemberID != id {
				t.Fatalf("Judge(step) = %+v; want withheld by %s with reason %s", v, id, tc.reason)
			}
			if got := readIDs(t, f.legs, Query{}); slices.Contains(got, f.step.ID) {
				t.Fatalf("ready = %v serves step %s whose input %s is %s", got, f.step.ID, id, tc.reason)
			}
			before, err := f.graph.Get(f.step.ID)
			if err != nil {
				t.Fatal(err)
			}
			at := tc.lift(t, f, id)
			if v := judgeStep(t, f, at); v.Withheld {
				t.Fatalf("after the %s lifted, Judge(step) = %+v; want admitted", tc.name, v)
			}
			after, err := f.graph.Get(f.step.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.Revision != before.Revision || after.Status != "open" {
				t.Fatalf("step %s changed from %+v to %+v; admission must write nothing", f.step.ID, before, after)
			}
		})
	}
}

// TestInputAdmissionFollowsPrerequisitesAddedAfterPour pins AC-7: a workflow
// poured on an admissible input is withheld once a blocking prerequisite is
// added to the input, and once a held second member is tracked, and admitted
// again, with no bead of the workflow or its input written, once that
// prerequisite closes and the hold lifts. A capability ref names no bead and
// never holds.
func TestInputAdmissionFollowsPrerequisitesAddedAfterPour(t *testing.T) {
	forEachCity(t, func(t *testing.T, split bool) {
		f, members := newInputFixture(t, split, beads.Bead{Title: "input"})
		input := members[0]
		if !split {
			// A split city's work store refuses an edge it cannot resolve.
			if err := f.work.DepAdd(input.ID, "external:rig:capability", "blocks"); err != nil {
				t.Fatalf("adding a capability ref: %v", err)
			}
		}
		if got := readIDs(t, f.legs, Query{}); !slices.Contains(got, f.step.ID) {
			t.Fatalf("ready = %v; step %s of an admissible input must be served", got, f.step.ID)
		}

		prereq := mustCreate(t, f.work, beads.Bead{Title: "prerequisite", Type: "task"})
		if err := f.work.DepAdd(input.ID, prereq.ID, "blocks"); err != nil {
			t.Fatalf("adding prerequisite: %v", err)
		}
		v := judgeStep(t, f, time.Now())
		if !v.Withheld || v.Reason != InputHoldPrerequisite || v.MemberID != input.ID || v.BlockerID != prereq.ID {
			t.Fatalf("Judge(step) = %+v; want withheld by %s's prerequisite %s", v, input.ID, prereq.ID)
		}
		if got := readIDs(t, f.legs, Query{}); slices.Contains(got, f.step.ID) {
			t.Fatalf("ready = %v serves step %s while its input's prerequisite %s is open", got, f.step.ID, prereq.ID)
		}

		second := mustCreate(t, f.work, beads.Bead{Title: "second input", Type: "task", Labels: []string{beadmeta.HoldExternalLabel}})
		if err := f.work.DepAdd(f.convoy.ID, second.ID, "tracks"); err != nil {
			t.Fatalf("tracking a second member: %v", err)
		}
		closeBead(t, f.work, prereq.ID)
		if got := readIDs(t, f.legs, Query{}); slices.Contains(got, f.step.ID) {
			t.Fatalf("ready = %v serves step %s after held member %s was tracked", got, f.step.ID, second.ID)
		}

		if err := f.work.Update(second.ID, beads.UpdateOpts{RemoveLabels: []string{beadmeta.HoldExternalLabel}}); err != nil {
			t.Fatalf("releasing the hold on %s: %v", second.ID, err)
		}
		// Every bead of the workflow and its input keeps its revision across
		// the re-admitting read: admission writes, reopens and re-attempts
		// nothing.
		watched := []struct {
			store beads.Store
			id    string
		}{
			{f.graph, f.root.ID},
			{f.graph, f.step.ID},
			{f.work, f.convoy.ID},
			{f.work, input.ID},
			{f.work, prereq.ID},
			{f.work, second.ID},
		}
		before := make([]beads.Bead, len(watched))
		for i, w := range watched {
			b, err := w.store.Get(w.id)
			if err != nil {
				t.Fatalf("reading %s: %v", w.id, err)
			}
			before[i] = b
		}
		if got := readIDs(t, f.legs, Query{}); !slices.Contains(got, f.step.ID) {
			t.Fatalf("ready = %v; step %s must be served again once prerequisite %s closed and %s's hold lifted", got, f.step.ID, prereq.ID, second.ID)
		}
		for i, w := range watched {
			after, err := w.store.Get(w.id)
			if err != nil {
				t.Fatalf("reading %s: %v", w.id, err)
			}
			if after.Revision != before[i].Revision || after.Status != before[i].Status {
				t.Fatalf("%s changed from revision %d (%s) to %d (%s); admission must write nothing",
					w.id, before[i].Revision, before[i].Status, after.Revision, after.Status)
			}
		}
	})
}

// metadataParseStore fails every read of one id with beads.ErrMetadataParse,
// as a store does for a row whose metadata it cannot project.
type metadataParseStore struct {
	beads.Store
	bad string
}

func (s metadataParseStore) Get(id string) (beads.Bead, error) {
	if id == s.bad {
		return beads.Bead{}, fmt.Errorf("reading %s: %w", id, beads.ErrMetadataParse)
	}
	return s.Store.Get(id)
}

// TestInputAdmissionAdmitsAbsenceAndWithholdsAmbiguity pins AC-10: a root,
// input convoy or tracked member no leg holds is no hold, and the step is
// admitted; a chain that reaches a bead held by two stores
// (convoy.ErrDuplicateResidence) or one whose metadata cannot be parsed
// (beads.ErrMetadataParse) withholds it with reason ambiguous.
func TestInputAdmissionAdmitsAbsenceAndWithholdsAmbiguity(t *testing.T) {
	ctx := context.Background()
	judge := func(t *testing.T, legs []Leg, row beads.Bead) InputVerdict {
		t.Helper()
		v, err := NewInputAdmission(legs, time.Now).Judge(ctx, row)
		if err != nil {
			t.Fatalf("Judge(%s): %v", row.ID, err)
		}
		return v
	}

	t.Run("absent root", func(t *testing.T) {
		store := beads.NewMemStore()
		step := mustCreate(t, store, beads.Bead{Title: "orphan step", Type: "task", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "gc-missing"}})
		legs := []Leg{testLeg("city", store)}
		if v := judge(t, legs, step); v.Withheld {
			t.Fatalf("Judge(step of an absent root) = %+v; want admitted", v)
		}
		if got := readIDs(t, legs, Query{}); !slices.Contains(got, step.ID) {
			t.Fatalf("ready = %v leaves out %s, whose root no store holds", got, step.ID)
		}
	})
	t.Run("absent convoy", func(t *testing.T) {
		store := beads.NewMemStore()
		root := mustCreate(t, store, beads.Bead{Title: "root", Type: "task", Metadata: map[string]string{beadmeta.InputConvoyIDMetadataKey: "gc-missing"}})
		step := mustCreate(t, store, beads.Bead{Title: "step", Type: "task", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID}})
		if v := judge(t, []Leg{testLeg("city", store)}, step); v.Withheld {
			t.Fatalf("Judge(step of an absent convoy) = %+v; want admitted", v)
		}
	})
	t.Run("unresolved tracked member", func(t *testing.T) {
		f, _ := newInputFixture(t, false)
		if err := f.work.DepAdd(f.convoy.ID, "gc-purged", "tracks"); err != nil {
			t.Fatalf("tracking an absent member: %v", err)
		}
		if v := judge(t, f.legs, f.step); v.Withheld {
			t.Fatalf("Judge(step whose only member is a placeholder) = %+v; want admitted", v)
		}
	})
	t.Run("duplicate residence", func(t *testing.T) {
		f, members := newInputFixture(t, false, beads.Bead{Title: "input"})
		other := beads.NewMemStore()
		other.HonorExplicitIDs = true
		if dup := mustCreate(t, other, beads.Bead{ID: members[0].ID, Title: "second copy", Type: "task"}); dup.ID != members[0].ID {
			t.Fatalf("fixture: second copy minted %s, want %s", dup.ID, members[0].ID)
		}
		legs := []Leg{f.legs[0], testLeg("rig", other)}
		v := judge(t, legs, f.step)
		if !v.Withheld || v.Reason != InputHoldAmbiguous || v.MemberID != members[0].ID {
			t.Fatalf("Judge(step whose member two stores hold) = %+v; want withheld ambiguous on %s", v, members[0].ID)
		}
		if got := readIDs(t, legs, Query{}); slices.Contains(got, f.step.ID) {
			t.Fatalf("ready = %v serves %s although its input member %s is ambiguous", got, f.step.ID, members[0].ID)
		}
	})
	t.Run("metadata parse", func(t *testing.T) {
		f, members := newInputFixture(t, false, beads.Bead{Title: "input"})
		legs := []Leg{testLeg("city", metadataParseStore{Store: f.work, bad: members[0].ID})}
		v := judge(t, legs, f.step)
		if !v.Withheld || v.Reason != InputHoldAmbiguous || v.MemberID != members[0].ID {
			t.Fatalf("Judge(step whose member's metadata cannot be parsed) = %+v; want withheld ambiguous on %s", v, members[0].ID)
		}
	})
}

// TestInputAdmissionExemptsControlAndTeardownRows pins AC-8: under a held
// input, the workflow's control-kind rows and its teardown-tail members
// (gc.scope_role=teardown, and any row sharing a teardown member's step id)
// are admitted, so finalization and teardown run as they would without the
// hold, while an ordinary step stays withheld.
func TestInputAdmissionExemptsControlAndTeardownRows(t *testing.T) {
	forEachCity(t, func(t *testing.T, split bool) {
		f, _ := newInputFixture(t, split, beads.Bead{Title: "input", Labels: []string{beadmeta.HoldExternalLabel}})
		var exempt []string
		for _, kind := range beadmeta.ControlKinds {
			exempt = append(exempt, f.addStep(t, map[string]string{beadmeta.KindMetadataKey: kind}).ID)
		}
		teardownSpec := f.addStep(t, map[string]string{beadmeta.ScopeRoleMetadataKey: beadmeta.ScopeRoleTeardown, beadmeta.StepIDMetadataKey: "cleanup"})
		mustUpdateStatus(t, f.graph, teardownSpec.ID, "in_progress")
		attempt := f.addStep(t, map[string]string{beadmeta.StepIDMetadataKey: "cleanup"})
		teardown := f.addStep(t, map[string]string{beadmeta.ScopeRoleMetadataKey: beadmeta.ScopeRoleTeardown})
		exempt = append(exempt, attempt.ID, teardown.ID)
		work := f.addStep(t, map[string]string{beadmeta.StepIDMetadataKey: "work"})

		got := readIDs(t, f.legs, Query{})
		for _, id := range exempt {
			if !slices.Contains(got, id) {
				t.Errorf("ready = %v leaves out exempt row %s under a held input", got, id)
			}
		}
		for _, id := range []string{f.step.ID, work.ID} {
			if slices.Contains(got, id) {
				t.Errorf("ready = %v serves ordinary step %s under a held input", got, id)
			}
		}
	})
}

// errInputStoreDown is readFailingStore's failure.
var errInputStoreDown = errors.New("input store unreachable")

// readFailingStore fails every read by id, listing and edge read, as a store
// that cannot be reached does.
type readFailingStore struct{ beads.Store }

func (readFailingStore) Get(string) (beads.Bead, error) { return beads.Bead{}, errInputStoreDown }

func (readFailingStore) List(beads.ListQuery) ([]beads.Bead, error) { return nil, errInputStoreDown }

func (readFailingStore) DepList(string, string) ([]beads.Dep, error) { return nil, errInputStoreDown }

// TestInputAdmissionAdmitsAnExplicitTeardownRowItCannotReadFor (#9666
// review): a row explicitly marked teardown (gc.scope_role=teardown) is
// admitted under any input, so it is admitted without a read, as a
// control-kind row is. Here the work store, which holds the workflow's input
// on a split city (and every row on an unsplit one), cannot be read: an
// ordinary step of the workflow fails its judgment, and the teardown row is
// still admitted, judged live and from a recording.
func TestInputAdmissionAdmitsAnExplicitTeardownRowItCannotReadFor(t *testing.T) {
	ctx := context.Background()
	forEachCity(t, func(t *testing.T, split bool) {
		f, _ := newInputFixture(t, split, beads.Bead{Title: "input", Labels: []string{beadmeta.HoldExternalLabel}})
		teardown := f.addStep(t, map[string]string{beadmeta.ScopeRoleMetadataKey: beadmeta.ScopeRoleTeardown})
		legs := slices.Clone(f.legs)
		legs[0].Store = readFailingStore{Store: f.work}

		live := NewInputAdmission(legs, time.Now)
		if v, err := live.Judge(ctx, f.step); !errors.Is(err, errInputStoreDown) {
			t.Fatalf("Judge(ordinary step) = %+v, %v; want the input read's failure", v, err)
		}
		if v, err := live.Judge(ctx, teardown); err != nil || v.Withheld {
			t.Fatalf("Judge(explicit teardown row) = %+v, %v; want admitted without a read", v, err)
		}

		holds := NewInputAdmission(legs, time.Now).Record(ctx, []beads.Bead{f.step, teardown})
		if _, errored := holds.Errored[f.root.ID]; !errored {
			t.Fatalf("Record = %+v; want workflow %s's failed judgment recorded", holds, f.root.ID)
		}
		if v, err := holds.Judge(f.step); err == nil {
			t.Fatalf("recorded Judge(ordinary step) = %+v; want its workflow's failed judgment", v)
		}
		if v, err := holds.Judge(teardown); err != nil || v.Withheld {
			t.Fatalf("recorded Judge(explicit teardown row) = %+v, %v; want admitted whatever the recording holds", v, err)
		}
	})
}

// TestInputAdmissionReadsALegThroughItsReader pins Leg.Reader: the admission
// reads a leg through its Reader, a planned federation's leg over the same
// store, and never through its Store, which here cannot be read at all.
func TestInputAdmissionReadsALegThroughItsReader(t *testing.T) {
	ctx := context.Background()
	f, members := newInputFixture(t, false, beads.Bead{Title: "input", Labels: []string{beadmeta.HoldExternalLabel}})
	reader := &getCountingStore{Store: f.work}
	legs := []Leg{{Label: "city", Store: readFailingStore{Store: f.work}, Reader: reader}}
	v, err := NewInputAdmission(legs, time.Now).Judge(ctx, f.step)
	if err != nil || !v.Withheld || v.MemberID != members[0].ID {
		t.Fatalf("Judge(step) over a leg read through its Reader = %+v, %v; want withheld by %s", v, err, members[0].ID)
	}
	if reader.gets.Load() == 0 {
		t.Fatal("the admission read nothing through the leg's Reader")
	}
}

// TestBoundedReadCountsOnlyAdmittedRowsTowardItsLimit pins AC-4 on every city:
// a bounded ready read whose leg cut lands on input-withheld steps widens its
// cut instead of answering short, so the admissible row behind them is served.
func TestBoundedReadCountsOnlyAdmittedRowsTowardItsLimit(t *testing.T) {
	forEachCity(t, func(t *testing.T, split bool) {
		f, _ := newInputFixture(t, split, beads.Bead{Title: "input", Labels: []string{beadmeta.HoldExternalLabel}})
		first, second := 0, 1
		for i := 0; i < boundedSlack+5; i++ {
			mustCreate(t, f.graph, beads.Bead{
				Title:    "held graph-step",
				Type:     "task",
				Priority: &first,
				Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: f.root.ID},
			})
		}
		served := mustCreate(t, f.graph, beads.Bead{Title: "admissible", Type: "task", Priority: &second})
		legs := slices.Clone(f.legs)
		last := len(legs) - 1
		legs[last].Store = externalBlockerStore{Store: f.graph}

		got := readIDs(t, legs, Query{Limit: 1})
		if !slices.Equal(got, []string{served.ID}) {
			t.Fatalf("ready(limit=1) = %v, want [%s]: every higher-priority row is a step whose input is held", got, served.ID)
		}
	})
}

// TestInputAdmissionAdmitsAnOpenOrInProgressInput pins AC-6: input members
// that are open or in_progress (one assigned to the claiming seat), with no
// ready-blocking dependency, dispatch hold, deferral or blocked status, admit
// the step without the input having to close, at the ready arm and the judge.
func TestInputAdmissionAdmitsAnOpenOrInProgressInput(t *testing.T) {
	forEachCity(t, func(t *testing.T, split bool) {
		f, members := newInputFixture(t, split,
			beads.Bead{Title: "open input"},
			beads.Bead{Title: "running input"},
			beads.Bead{Title: "seat's input", Assignee: "worker-1"})
		mustUpdateStatus(t, f.work, members[1].ID, "in_progress")
		mustUpdateStatus(t, f.work, members[2].ID, "in_progress")

		if v := judgeStep(t, f, time.Now()); v.Withheld {
			t.Fatalf("Judge(%s) = %s, want admitted with every input open or in_progress", f.step.ID, v)
		}
		if got := readIDs(t, f.legs, Query{}); !slices.Contains(got, f.step.ID) {
			t.Fatalf("ready = %v leaves out step %s, whose input is open or in_progress", got, f.step.ID)
		}
	})
}

// TestInputAdmissionJudgesLegacyChildMembers pins the parent-child form of
// input membership: convoy.MembersThrough lists a convoy's legacy children
// beside its tracked members, and a legacy child that carries a dispatch hold
// or waits on an unreleased prerequisite withholds the step as a tracked
// member would. A closed legacy child places no hold.
func TestInputAdmissionJudgesLegacyChildMembers(t *testing.T) {
	forEachCity(t, func(t *testing.T, split bool) {
		legacyChild := func(t *testing.T, f inputFixture, labels ...string) beads.Bead {
			t.Helper()
			return mustCreate(t, f.work, beads.Bead{Title: "legacy input", Type: "task", ParentID: f.convoy.ID, Labels: labels})
		}
		t.Run("dispatch hold", func(t *testing.T) {
			f, _ := newInputFixture(t, split)
			child := legacyChild(t, f, beadmeta.HoldExternalLabel)
			if v := judgeStep(t, f, time.Now()); !v.Withheld || v.Reason != InputHoldDispatch || v.MemberID != child.ID {
				t.Fatalf("Judge(step) = %+v; want withheld by legacy child %s's dispatch hold", v, child.ID)
			}
			if got := readIDs(t, f.legs, Query{}); slices.Contains(got, f.step.ID) {
				t.Fatalf("ready = %v serves step %s although legacy input %s carries %s", got, f.step.ID, child.ID, beadmeta.HoldExternalLabel)
			}
		})
		t.Run("unreleased prerequisite", func(t *testing.T) {
			f, _ := newInputFixture(t, split)
			child := legacyChild(t, f)
			prereq := mustCreate(t, f.work, beads.Bead{Title: "prerequisite", Type: "task"})
			if err := f.work.DepAdd(child.ID, prereq.ID, "blocks"); err != nil {
				t.Fatalf("adding prerequisite: %v", err)
			}
			if v := judgeStep(t, f, time.Now()); !v.Withheld || v.Reason != InputHoldPrerequisite || v.MemberID != child.ID || v.BlockerID != prereq.ID {
				t.Fatalf("Judge(step) = %+v; want withheld by legacy child %s's prerequisite %s", v, child.ID, prereq.ID)
			}
		})
		t.Run("closed", func(t *testing.T) {
			f, _ := newInputFixture(t, split)
			child := legacyChild(t, f, beadmeta.HoldExternalLabel)
			closeBead(t, f.work, child.ID)
			if v := judgeStep(t, f, time.Now()); v.Withheld {
				t.Fatalf("Judge(step) = %+v; a closed legacy child places no hold", v)
			}
		})
	})
}

// TestInputAdmissionReleasesEdgesWithinTheInput pins that an edge between two
// members of one input convoy is the workflow's own order to run, not its
// prerequisite: a convoy-level workflow (a step ahead of a drain over an
// ordered convoy) is admitted while the later member waits on the earlier,
// which may be the step's own work to close. A per-member workflow, whose unit
// convoy names only the later member, still waits on the edge, and an edge out
// of the input still withholds the convoy-level workflow.
func TestInputAdmissionReleasesEdgesWithinTheInput(t *testing.T) {
	forEachCity(t, func(t *testing.T, split bool) {
		f, members := newInputFixture(t, split, beads.Bead{Title: "first"}, beads.Bead{Title: "second"})
		first, second := members[0], members[1]
		if err := f.work.DepAdd(second.ID, first.ID, "blocks"); err != nil {
			t.Fatalf("ordering the input: %v", err)
		}
		if v := judgeStep(t, f, time.Now()); v.Withheld {
			t.Fatalf("Judge(convoy-level step) = %+v; an edge between two input members must not withhold the workflow over both", v)
		}
		if got := readIDs(t, f.legs, Query{}); !slices.Contains(got, f.step.ID) {
			t.Fatalf("ready = %v leaves out convoy-level step %s over an ordered input", got, f.step.ID)
		}

		unit := mustCreate(t, f.work, beads.Bead{Title: "unit convoy", Type: "convoy"})
		if err := f.work.DepAdd(unit.ID, second.ID, "tracks"); err != nil {
			t.Fatalf("unit convoy tracks %s: %v", second.ID, err)
		}
		itemRoot := mustCreate(t, f.graph, beads.Bead{Title: "item root", Type: "task", Metadata: map[string]string{
			beadmeta.InputConvoyIDMetadataKey: unit.ID,
			beadmeta.KindMetadataKey:          beadmeta.KindWorkflow,
		}})
		itemStep := mustCreate(t, f.graph, beads.Bead{Title: "item step", Type: "task", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: itemRoot.ID}})
		v, err := NewInputAdmission(f.legs, time.Now).Judge(context.Background(), itemStep)
		if err != nil {
			t.Fatalf("Judge(item step): %v", err)
		}
		if !v.Withheld || v.Reason != InputHoldPrerequisite || v.MemberID != second.ID || v.BlockerID != first.ID {
			t.Fatalf("Judge(item step of %s) = %+v; want withheld by its prerequisite %s, which its unit convoy does not name", second.ID, v, first.ID)
		}

		outside := mustCreate(t, f.work, beads.Bead{Title: "outside prerequisite", Type: "task"})
		if err := f.work.DepAdd(first.ID, outside.ID, "blocks"); err != nil {
			t.Fatalf("adding an outside prerequisite: %v", err)
		}
		if v := judgeStep(t, f, time.Now()); !v.Withheld || v.Reason != InputHoldPrerequisite || v.MemberID != first.ID || v.BlockerID != outside.ID {
			t.Fatalf("Judge(convoy-level step) = %+v; want withheld by %s's prerequisite %s outside the input", v, first.ID, outside.ID)
		}
	})
}

// TestInputAdmissionJudgesADuplicatedRootByItsCopies pins the root of a
// workflow two stores hold, as a migration's copy of a workflow tree does
// before its clear. When no copy names an input convoy, the workflow has no
// input and its steps are admitted, a step carrying gc.step_id included. When
// a copy names one, the root is ambiguous: its steps are withheld, a step
// carrying gc.step_id included, without failing the judgment or the ready read
// it serves; Record records the hold, not an error; and an explicit teardown
// row is still admitted.
func TestInputAdmissionJudgesADuplicatedRootByItsCopies(t *testing.T) {
	ctx := context.Background()
	duplicate := func(t *testing.T, root beads.Bead) beads.Store {
		t.Helper()
		other := beads.NewMemStore()
		other.HonorExplicitIDs = true
		if dup := mustCreate(t, other, beads.Bead{ID: root.ID, Title: "root copy", Type: "task", Metadata: root.Metadata}); dup.ID != root.ID {
			t.Fatalf("fixture: root copy minted %s, want %s", dup.ID, root.ID)
		}
		return other
	}
	t.Run("no copy names an input", func(t *testing.T) {
		home := beads.NewMemStore()
		root := mustCreate(t, home, beads.Bead{Title: "root", Type: "task", Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow}})
		step := mustCreate(t, home, beads.Bead{Title: "step", Type: "task", Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: root.ID,
			beadmeta.StepIDMetadataKey:     "work",
		}})
		legs := []Leg{testLeg("city", home), testLeg("rig", duplicate(t, root))}
		v, err := NewInputAdmission(legs, time.Now).Judge(ctx, step)
		if err != nil || v.Withheld {
			t.Fatalf("Judge(step of a twin root with no input) = %+v, %v; want admitted", v, err)
		}
		if got := readIDs(t, legs, Query{}); !slices.Contains(got, step.ID) {
			t.Fatalf("ready = %v leaves out %s, whose twin root names no input", got, step.ID)
		}
	})
	t.Run("a copy names an input", func(t *testing.T) {
		f, _ := newInputFixture(t, false, beads.Bead{Title: "input"})
		step := f.addStep(t, map[string]string{beadmeta.StepIDMetadataKey: "work"})
		teardown := f.addStep(t, map[string]string{
			beadmeta.StepIDMetadataKey:    "cleanup",
			beadmeta.ScopeRoleMetadataKey: beadmeta.ScopeRoleTeardown,
		})
		legs := []Leg{f.legs[0], testLeg("rig", duplicate(t, f.root))}
		admission := NewInputAdmission(legs, time.Now)
		v, err := admission.Judge(ctx, step)
		if err != nil {
			t.Fatalf("Judge(step of an ambiguous root): %v; want a withheld verdict, not an error", err)
		}
		if !v.Withheld || v.Reason != InputHoldAmbiguous || v.MemberID != "" {
			t.Fatalf("Judge(step of an ambiguous root) = %+v; want withheld ambiguous on the root", v)
		}
		if v, err := admission.Judge(ctx, teardown); err != nil || v.Withheld {
			t.Fatalf("Judge(teardown row of an ambiguous root) = %+v, %v; want admitted", v, err)
		}
		holds := NewInputAdmission(legs, time.Now).Record(ctx, []beads.Bead{step, teardown})
		if cause, errored := holds.Errored[f.root.ID]; errored {
			t.Fatalf("Record errored on the ambiguous root: %s; want it recorded held", cause)
		}
		if held := holds.Held[f.root.ID]; held.Verdict.Reason != InputHoldAmbiguous {
			t.Fatalf("Record held %+v for root %s; want it held ambiguous", held, f.root.ID)
		}
		if v, err := holds.Judge(step); err != nil || !v.Withheld {
			t.Fatalf("recorded Judge(step) = %+v, %v; want withheld", v, err)
		}
		if v, err := holds.Judge(teardown); err != nil || v.Withheld {
			t.Fatalf("recorded Judge(teardown row) = %+v, %v; want admitted", v, err)
		}
		got := readIDs(t, legs, Query{})
		if slices.Contains(got, step.ID) || !slices.Contains(got, teardown.ID) {
			t.Fatalf("ready = %v; want teardown row %s served and step %s withheld", got, teardown.ID, step.ID)
		}
	})
}

// getCountingStore counts the reads by id it serves.
type getCountingStore struct {
	beads.Store
	gets atomic.Int32
}

func (s *getCountingStore) Get(id string) (beads.Bead, error) {
	s.gets.Add(1)
	return s.Store.Get(id)
}

// TestInputAdmissionOverSharesItsMemo pins Over: a judge that reads fresh
// legs answers a root its parent already judged from the shared memo, reading
// nothing, and its own judgments are the parent's.
func TestInputAdmissionOverSharesItsMemo(t *testing.T) {
	ctx := context.Background()
	f, members := newInputFixture(t, false, beads.Bead{Title: "input", Labels: []string{beadmeta.HoldExternalLabel}})
	parent := NewInputAdmission(f.legs, time.Now)
	want, err := parent.Judge(ctx, f.step)
	if err != nil || !want.Withheld || want.MemberID != members[0].ID {
		t.Fatalf("parent Judge(step) = %+v, %v; want withheld by %s", want, err, members[0].ID)
	}
	counted := &getCountingStore{Store: f.work}
	child := parent.Over([]Leg{testLeg("city", counted)})
	if got, err := child.Judge(ctx, f.step); err != nil || got != want {
		t.Fatalf("Over Judge(step) = %+v, %v; want the parent's %+v", got, err, want)
	}
	if n := counted.gets.Load(); n != 0 {
		t.Fatalf("Over read %d beads for a root its parent judged; want none", n)
	}

	// A second workflow of the same city, judged first through one sibling,
	// is answered to the next from the memo.
	input := mustCreate(t, f.work, beads.Bead{Title: "other input", Type: "task"})
	cv := mustCreate(t, f.work, beads.Bead{Title: "other convoy", Type: "convoy"})
	if err := f.work.DepAdd(cv.ID, input.ID, "tracks"); err != nil {
		t.Fatalf("convoy tracks %s: %v", input.ID, err)
	}
	root := mustCreate(t, f.work, beads.Bead{Title: "other root", Type: "task", Metadata: map[string]string{beadmeta.InputConvoyIDMetadataKey: cv.ID}})
	step := mustCreate(t, f.work, beads.Bead{Title: "other step", Type: "task", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID}})
	first := &getCountingStore{Store: f.work}
	judged, err := parent.Over([]Leg{testLeg("city", first)}).Judge(ctx, step)
	if err != nil || judged.Withheld || judged.RootID != root.ID {
		t.Fatalf("Over Judge(other step) = %+v, %v; want admitted under root %s", judged, err, root.ID)
	}
	if first.gets.Load() == 0 {
		t.Fatal("the first sibling to judge a root read nothing; the test proves no sharing")
	}
	reread := &getCountingStore{Store: f.work}
	if got, err := parent.Over([]Leg{testLeg("city", reread)}).Judge(ctx, step); err != nil || got != judged {
		t.Fatalf("second Over Judge(other step) = %+v, %v; want the shared %+v", got, err, judged)
	}
	if n := reread.gets.Load(); n != 0 {
		t.Fatalf("a judge Over the parent read %d beads for a root a sibling judged; want none", n)
	}
	if parent.Over(nil) == nil || (*InputAdmission)(nil).Over(f.legs) != nil {
		t.Fatal("Over: a judge must open a sibling, and nil must stay nil")
	}
}

// TestInputVerdictNamesWhoRunsTheWorkflow (#9666 review): a verdict carries
// the assignee and status of the workflow root the judgment read, so a claim
// tier can tell a step of a workflow its own session runs (its anchor) from
// fresh routed work: from the root's copy for a step, from the row itself for
// a root that is its own workflow, and from nothing when no one copy of the
// root was read.
func TestInputVerdictNamesWhoRunsTheWorkflow(t *testing.T) {
	forEachCity(t, func(t *testing.T, split bool) {
		ctx := context.Background()
		f, _ := newInputFixture(t, split, beads.Bead{Title: "input", Labels: []string{beadmeta.HoldExternalLabel}})
		assignee := "worker-1"
		if err := f.graph.Update(f.root.ID, beads.UpdateOpts{Assignee: &assignee}); err != nil {
			t.Fatalf("assigning root %s: %v", f.root.ID, err)
		}
		got, err := NewInputAdmission(f.legs, time.Now).Judge(ctx, f.step)
		if err != nil || !got.Withheld || got.RootAssignee != assignee || got.RootStatus != "in_progress" {
			t.Fatalf("Judge(step) = %+v, %v; want withheld, naming root %s in_progress under %s", got, err, f.root.ID, assignee)
		}

		launch := mustCreate(t, f.graph, beads.Bead{Title: "launch root", Type: "task", Metadata: map[string]string{
			beadmeta.InputConvoyIDMetadataKey: f.convoy.ID, beadmeta.KindMetadataKey: beadmeta.KindWorkflow,
		}})
		if got, err := NewInputAdmission(f.legs, time.Now).Judge(ctx, launch); err != nil || !got.Withheld || got.RootAssignee != "" || got.RootStatus != "open" {
			t.Fatalf("Judge(launch root) = %+v, %v; want withheld, naming the root's own open status and no assignee", got, err)
		}

		orphan := mustCreate(t, f.graph, beads.Bead{Title: "orphan step", Type: "task", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "gone-1"}})
		if got, err := NewInputAdmission(f.legs, time.Now).Judge(ctx, orphan); err != nil || got.Withheld || got.RootAssignee != "" || got.RootStatus != "" {
			t.Fatalf("Judge(step of an absent root) = %+v, %v; want admitted, naming no root copy", got, err)
		}
	})
}

// errStandingRefusal is refusingStore's standing refusal.
var errStandingRefusal = errors.New("this site serves no binding")

// refusingStore is a standing storage refusal (storeref.RefusingStore): it
// answers every read by id with its refusal.
type refusingStore struct{ beads.Store }

func (refusingStore) StorageRefusal() error { return errStandingRefusal }

func (refusingStore) Get(string) (beads.Bead, error) { return beads.Bead{}, errStandingRefusal }

// TestInputAdmissionReadsNoRefusingLeg pins that a leg that is a standing
// storage refusal is not read: it answers with the city's verdict on its
// storage, not with what it holds. The step is judged from the legs that
// serve, withheld while its input is held and admitted once it is not, and
// never failed by the refusal.
func TestInputAdmissionReadsNoRefusingLeg(t *testing.T) {
	f, members := newInputFixture(t, false, beads.Bead{Title: "input", Labels: []string{beadmeta.HoldExternalLabel}})
	legs := append(slices.Clone(f.legs), testLeg("graph", refusingStore{Store: beads.NewMemStore()}))
	v, err := NewInputAdmission(legs, time.Now).Judge(context.Background(), f.step)
	if err != nil || !v.Withheld || v.MemberID != members[0].ID {
		t.Fatalf("Judge(step) beside a refusing leg = %+v, %v; want withheld by %s", v, err, members[0].ID)
	}
	if err := f.work.Update(members[0].ID, beads.UpdateOpts{RemoveLabels: []string{beadmeta.HoldExternalLabel}}); err != nil {
		t.Fatalf("releasing the hold: %v", err)
	}
	if got := readIDs(t, legs, Query{}); !slices.Contains(got, f.step.ID) {
		t.Fatalf("ready = %v leaves out %s, whose released input a refusing leg cannot hold", got, f.step.ID)
	}
}
