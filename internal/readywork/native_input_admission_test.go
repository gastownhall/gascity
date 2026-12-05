package readywork

import (
	"context"
	"fmt"
	"slices"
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
