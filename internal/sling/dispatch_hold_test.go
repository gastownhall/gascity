package sling

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// holdFixture is a city with one v1 formula (holdV1Formula) and one graph.v2
// formula (holdV2Formula) over a single memory store, so a test can sling
// the same held bead through every launch shape the hold guard covers.
type holdFixture struct {
	mem  *beads.MemStore
	deps SlingDeps
}

const (
	holdV1Formula = "hold-v1"
	holdV2Formula = "hold-v2"
)

func newHoldFixture(t *testing.T) holdFixture {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, holdV1Formula+".toml"), []byte(fmt.Sprintf(
		"formula = %q\nversion = 1\n\n[[steps]]\nid = \"work\"\ntitle = \"Work\"\n", holdV1Formula)), 0o644); err != nil {
		t.Fatal(err)
	}
	writeNamedGraphV2ConvoyFormula(t, dir, holdV2Formula)
	cfg := graphV2SlingTestConfig(t, dir)
	mem := beads.NewMemStore()
	deps := withStore(testDeps(cfg, runtime.NewFake(), newFakeRunner().run), mem)
	deps.CityPath = t.TempDir()
	return holdFixture{mem: mem, deps: deps}
}

func (f holdFixture) create(t *testing.T, b beads.Bead) beads.Bead {
	t.Helper()
	if b.Status == "" {
		b.Status = "open"
	}
	if b.Type == "" {
		b.Type = "task"
	}
	if b.Title == "" {
		b.Title = "work"
	}
	created, err := f.mem.Create(b)
	if err != nil {
		t.Fatalf("creating %q: %v", b.Title, err)
	}
	if b.Status != created.Status {
		// Create always stores an open bead; reach any other status by update.
		if err := f.mem.Update(created.ID, beads.UpdateOpts{Status: &b.Status}); err != nil {
			t.Fatalf("setting %s status %q: %v", created.ID, b.Status, err)
		}
		if created, err = f.mem.Get(created.ID); err != nil {
			t.Fatalf("reading %s: %v", created.ID, err)
		}
	}
	return created
}

// holdBeadState is the part of a bead a refused launch must leave alone.
type holdBeadState struct {
	Status   string
	Assignee string
	Labels   []string
	Metadata map[string]string
}

// snapshot captures every bead in the store, closed ones included, so a test
// can prove a refused launch wrote nothing: no new workflow root, wisp or
// input convoy, and no source status, assignee, route or label change.
func (f holdFixture) snapshot(t *testing.T) map[string]holdBeadState {
	t.Helper()
	all, err := f.mem.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("listing store: %v", err)
	}
	out := make(map[string]holdBeadState, len(all))
	for _, b := range all {
		labels := slices.Clone(b.Labels)
		slices.Sort(labels)
		meta := map[string]string{}
		for k, v := range b.Metadata {
			meta[k] = v
		}
		out[b.ID] = holdBeadState{Status: b.Status, Assignee: b.Assignee, Labels: labels, Metadata: meta}
	}
	return out
}

func requireNoWrites(t *testing.T, before, after map[string]holdBeadState) {
	t.Helper()
	if len(after) != len(before) {
		var added []string
		for id := range after {
			if _, ok := before[id]; !ok {
				added = append(added, id)
			}
		}
		t.Fatalf("refused launch changed the bead count %d -> %d (new beads %v)", len(before), len(after), added)
	}
	for id, was := range before {
		if now := after[id]; !reflect.DeepEqual(was, now) {
			t.Errorf("refused launch changed bead %s:\n before %+v\n after  %+v", id, was, now)
		}
	}
}

// requireHoldError asserts err is a *DispatchHoldError naming want (bead ID ->
// canonical hold label) and that its message names each held bead.
func requireHoldError(t *testing.T, err error, want map[string]string) {
	t.Helper()
	var holdErr *DispatchHoldError
	if !errors.As(err, &holdErr) {
		t.Fatalf("err = %v (%T), want *DispatchHoldError", err, err)
	}
	got := map[string]string{}
	for _, h := range holdErr.Held {
		got[h.BeadID] = h.Label
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DispatchHoldError.Held = %v, want %v", got, want)
	}
	for id := range want {
		if !strings.Contains(err.Error(), id) {
			t.Errorf("error %q does not name held bead %s", err, id)
		}
	}
}

func holdTarget(defaultFormula string) config.Agent {
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1)}
	if defaultFormula != "" {
		a.DefaultSlingFormula = stringPtr(defaultFormula)
	}
	return a
}

// TestSlingDispatchHoldSingle: a non-forced formula sling of an existing
// bead carrying a canonical hold, through an explicit --on formula or the
// target's default formula, v1 or graph.v2, is refused with a typed
// *DispatchHoldError naming the bead, and nothing is written: no workflow
// root, wisp, or synthetic input convoy is minted and the source keeps its
// status, assignee, route and labels. An unheld bead in the same fixture
// launches, so the refusal is the guard and not the fixture.
func TestSlingDispatchHoldSingle(t *testing.T) {
	holds := []struct {
		raw, canonical string
	}{
		{beadmeta.HoldMayorLabel, beadmeta.HoldMayorLabel},
		{beadmeta.HoldExternalLabel, beadmeta.HoldExternalLabel},
		{"  Hold:External ", beadmeta.HoldExternalLabel},
		{"HOLD:MAYOR", beadmeta.HoldMayorLabel},
	}
	shapes := []struct {
		name     string
		formula  string
		explicit bool
	}{
		{"explicit v1", holdV1Formula, true},
		{"explicit v2", holdV2Formula, true},
		{"default v1", holdV1Formula, false},
		{"default v2", holdV2Formula, false},
	}
	for _, shape := range shapes {
		for _, hold := range holds {
			t.Run(shape.name+"/"+strings.TrimSpace(hold.raw), func(t *testing.T) {
				f := newHoldFixture(t)
				held := f.create(t, beads.Bead{
					Labels:   []string{"area:x", hold.raw},
					Assignee: "someone",
					Status:   "in_progress",
					Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "elsewhere"},
				})
				opts := SlingOpts{BeadOrFormula: held.ID, Target: holdTarget("")}
				if shape.explicit {
					opts.OnFormula = shape.formula
				} else {
					opts.Target = holdTarget(shape.formula)
				}
				before := f.snapshot(t)
				res, err := DoSling(opts, f.deps, f.deps.Store)
				requireHoldError(t, err, map[string]string{held.ID: hold.canonical})
				// bd removes a label only as spelled, so the remedy names it so.
				release := shellquote.Join([]string{"bd", "label", "remove", held.ID, hold.raw})
				if !strings.Contains(err.Error(), release) {
					t.Errorf("error %q does not give the release command %q", err, release)
				}
				if res.WorkflowID != "" || res.WispRootID != "" {
					t.Errorf("refused launch reported workflow %q wisp %q", res.WorkflowID, res.WispRootID)
				}
				requireNoWrites(t, before, f.snapshot(t))

				// Control: an unheld bead launches through the same shape.
				free := f.create(t, beads.Bead{})
				opts.BeadOrFormula = free.ID
				res, err = DoSling(opts, f.deps, f.deps.Store)
				if err != nil {
					t.Fatalf("unheld control launch: %v", err)
				}
				if res.WorkflowID == "" && res.WispRootID == "" {
					t.Fatalf("unheld control launch minted nothing: %+v", res)
				}
			})
		}
	}
}

// TestSlingDispatchHoldSingleRespectsSettledIdempotency: a held bead already
// routed to the target with a molecule attached is a settled idempotent
// sling; the guard does not turn that no-op into an error.
func TestSlingDispatchHoldSingleRespectsSettledIdempotency(t *testing.T) {
	f := newHoldFixture(t)
	held := f.create(t, beads.Bead{
		Labels:   []string{beadmeta.HoldMayorLabel},
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	})
	f.create(t, beads.Bead{Type: "molecule", ParentID: held.ID})
	opts := SlingOpts{BeadOrFormula: held.ID, Target: holdTarget(""), OnFormula: holdV1Formula, NoConvoy: true}
	res, err := DoSling(opts, f.deps, f.deps.Store)
	if err != nil {
		t.Fatalf("settled idempotent sling of a held bead: %v", err)
	}
	if !res.Idempotent {
		t.Fatalf("result = %+v, want Idempotent", res)
	}
}

// newHoldConvoy creates a convoy over the store with one open task child per
// label set (nil for an unheld child) and returns the convoy and children.
func (f holdFixture) newHoldConvoy(t *testing.T, convoyLabels []string, childLabels ...[]string) (beads.Bead, []beads.Bead) {
	t.Helper()
	convoy := f.create(t, beads.Bead{Title: "convoy", Type: "convoy", Labels: convoyLabels})
	children := make([]beads.Bead, 0, len(childLabels))
	for i, labels := range childLabels {
		children = append(children, f.create(t, beads.Bead{
			Title:    fmt.Sprintf("child-%d", i),
			ParentID: convoy.ID,
			Labels:   labels,
		}))
	}
	return convoy, children
}

func (f holdFixture) labelsOf(t *testing.T, id string) []string {
	t.Helper()
	b, err := f.mem.Get(id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	return b.Labels
}

// TestSlingDispatchHoldOverride: --force launches held inputs (a single
// bead, v1 or graph.v2; every held child of a v1 batch; a graph.v2 convoy
// over a held member, or a held convoy) and leaves every hold label in place.
// Force bypasses only the hold guard: a forced launch of an unknown formula
// still fails on the formula.
func TestSlingDispatchHoldOverride(t *testing.T) {
	held := []string{beadmeta.HoldMayorLabel}
	for _, formula := range []string{holdV1Formula, holdV2Formula} {
		t.Run("single "+formula, func(t *testing.T) {
			f := newHoldFixture(t)
			b := f.create(t, beads.Bead{Labels: held})
			res, err := DoSling(SlingOpts{BeadOrFormula: b.ID, Target: holdTarget(""), OnFormula: formula, Force: true}, f.deps, f.deps.Store)
			if err != nil {
				t.Fatalf("forced launch of a held bead: %v", err)
			}
			if res.WorkflowID == "" && res.WispRootID == "" {
				t.Fatalf("forced launch minted nothing: %+v", res)
			}
			if got := f.labelsOf(t, b.ID); !slices.Equal(got, held) {
				t.Errorf("labels after forced launch = %v, want %v", got, held)
			}
		})
	}
	t.Run("v1 batch", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, held, nil)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula, Force: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("forced v1 batch: %v", err)
		}
		if res.Routed != 2 || res.Skipped != 0 || res.Failed != 0 {
			t.Fatalf("forced v1 batch counts routed=%d skipped=%d failed=%d, want 2/0/0", res.Routed, res.Skipped, res.Failed)
		}
		if got := f.labelsOf(t, children[0].ID); !slices.Equal(got, held) {
			t.Errorf("held child labels after forced batch = %v, want %v", got, held)
		}
	})
	t.Run("v2 convoy", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, held, held, nil)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV2Formula, Force: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("forced v2 convoy launch: %v", err)
		}
		if res.WorkflowID == "" {
			t.Fatalf("forced v2 convoy launch started no workflow: %+v", res)
		}
		for _, id := range []string{convoy.ID, children[0].ID} {
			if got := f.labelsOf(t, id); !slices.Equal(got, held) {
				t.Errorf("labels of %s after forced launch = %v, want %v", id, got, held)
			}
		}
	})
	t.Run("force keeps formula validation", func(t *testing.T) {
		f := newHoldFixture(t)
		b := f.create(t, beads.Bead{Labels: held})
		_, err := DoSling(SlingOpts{BeadOrFormula: b.ID, Target: holdTarget(""), OnFormula: "no-such-formula", Force: true}, f.deps, f.deps.Store)
		if err == nil {
			t.Fatal("forced launch of an unknown formula succeeded, want the formula error")
		}
		var holdErr *DispatchHoldError
		if errors.As(err, &holdErr) {
			t.Fatalf("forced launch failed on the hold guard: %v", err)
		}
	})
}

// requireHoldWarning asserts some warning names beadID and its canonical hold.
func requireHoldWarning(t *testing.T, warnings []string, beadID, hold string) {
	t.Helper()
	for _, w := range warnings {
		if strings.Contains(w, beadID) && strings.Contains(w, hold) {
			return
		}
	}
	t.Errorf("warnings %q name no %s hold on %s", warnings, hold, beadID)
}

// requireNoHoldWarning asserts no warning names beadID as held.
func requireNoHoldWarning(t *testing.T, warnings []string, beadID string) {
	t.Helper()
	for _, w := range warnings {
		if strings.Contains(w, beadID) && strings.Contains(w, "dispatch hold") {
			t.Errorf("unheld %s drew a hold warning: %q", beadID, w)
		}
	}
}

// TestSlingDispatchHoldWarnings: a held input that is plain-routed (single
// bead or batch, held member or held container), previewed with --dry-run,
// or slung as a settled idempotent no-op keeps today's behavior — the route
// happens, the preview and the no-op write nothing — and the result carries a
// warning naming the held bead and its hold, which the CLI prints and the API
// returns in "warnings". A container's hold warns for the container alone:
// it does not mark its members held.
func TestSlingDispatchHoldWarnings(t *testing.T) {
	held := []string{beadmeta.HoldExternalLabel}
	t.Run("plain single", func(t *testing.T) {
		f := newHoldFixture(t)
		b := f.create(t, beads.Bead{Labels: held})
		res, err := DoSling(SlingOpts{BeadOrFormula: b.ID, Target: holdTarget(holdV1Formula), NoFormula: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("plain route of a held bead: %v", err)
		}
		if res.DryRun || res.Idempotent || res.WorkflowID != "" {
			t.Fatalf("plain route result = %+v, want a plain route", res)
		}
		requireHoldWarning(t, res.BeadWarnings, b.ID, beadmeta.HoldExternalLabel)

		free := f.create(t, beads.Bead{})
		res, err = DoSling(SlingOpts{BeadOrFormula: free.ID, Target: holdTarget(""), NoFormula: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("plain route of an unheld bead: %v", err)
		}
		requireNoHoldWarning(t, res.BeadWarnings, free.ID)
	})
	for _, formula := range []string{holdV1Formula, holdV2Formula} {
		t.Run("dry run "+formula, func(t *testing.T) {
			f := newHoldFixture(t)
			b := f.create(t, beads.Bead{Labels: held})
			before := f.snapshot(t)
			res, err := DoSling(SlingOpts{BeadOrFormula: b.ID, Target: holdTarget(""), OnFormula: formula, DryRun: true}, f.deps, f.deps.Store)
			if err != nil {
				t.Fatalf("dry run over a held bead: %v", err)
			}
			if !res.DryRun {
				t.Fatalf("result = %+v, want a dry-run preview", res)
			}
			requireHoldWarning(t, res.BeadWarnings, b.ID, beadmeta.HoldExternalLabel)
			requireNoWrites(t, before, f.snapshot(t))
		})
	}
	t.Run("idempotent", func(t *testing.T) {
		f := newHoldFixture(t)
		b := f.create(t, beads.Bead{
			Labels:   held,
			Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
		})
		f.create(t, beads.Bead{Type: "molecule", ParentID: b.ID})
		before := f.snapshot(t)
		res, err := DoSling(SlingOpts{BeadOrFormula: b.ID, Target: holdTarget(""), OnFormula: holdV1Formula, NoConvoy: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("idempotent sling of a held bead: %v", err)
		}
		if !res.Idempotent {
			t.Fatalf("result = %+v, want Idempotent", res)
		}
		requireHoldWarning(t, res.BeadWarnings, b.ID, beadmeta.HoldExternalLabel)
		requireNoWrites(t, before, f.snapshot(t))
	})
	t.Run("plain batch held member", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, held, nil)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), NoFormula: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("plain batch with a held member: %v", err)
		}
		if res.Routed != 2 || res.Skipped != 0 || res.Failed != 0 {
			t.Fatalf("plain batch counts routed=%d skipped=%d failed=%d, want 2/0/0", res.Routed, res.Skipped, res.Failed)
		}
		requireHoldWarning(t, res.BeadWarnings, children[0].ID, beadmeta.HoldExternalLabel)
		requireNoHoldWarning(t, res.BeadWarnings, children[1].ID)
	})
	t.Run("plain batch held container", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, held, nil)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), NoFormula: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("plain batch over a held container: %v", err)
		}
		if res.Routed != 1 {
			t.Fatalf("plain batch routed %d, want 1", res.Routed)
		}
		requireHoldWarning(t, res.BeadWarnings, convoy.ID, beadmeta.HoldExternalLabel)
		requireNoHoldWarning(t, res.BeadWarnings, children[0].ID)
	})
	t.Run("dry run batch held container and member", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, held, []string{beadmeta.HoldMayorLabel}, nil)
		before := f.snapshot(t)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula, DryRun: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("dry run over a held container: %v", err)
		}
		if !res.DryRun {
			t.Fatalf("result = %+v, want a dry-run preview", res)
		}
		requireHoldWarning(t, res.BeadWarnings, convoy.ID, beadmeta.HoldExternalLabel)
		requireHoldWarning(t, res.BeadWarnings, children[0].ID, beadmeta.HoldMayorLabel)
		requireNoHoldWarning(t, res.BeadWarnings, children[1].ID)
		requireNoWrites(t, before, f.snapshot(t))
		// The live batch refuses as a unit, so the preview routes nothing.
		if res.Routed != 0 || res.HeldCt != 1 {
			t.Errorf("dry run over a held container routed=%d held=%d, want 0/1", res.Routed, res.HeldCt)
		}
	})
	t.Run("dry run batch held member", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, []string{beadmeta.HoldMayorLabel}, nil)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula, DryRun: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("dry run with a held member: %v", err)
		}
		if res.Routed != 1 || res.Skipped != 1 || res.HeldCt != 1 {
			t.Errorf("dry run counts routed=%d skipped=%d held=%d, want 1/1/1", res.Routed, res.Skipped, res.HeldCt)
		}
		requireHoldWarning(t, res.BeadWarnings, children[0].ID, beadmeta.HoldMayorLabel)
	})
}

// freshReadStore answers Get with fresh(b) for the listed IDs, so a test can
// make a child's fresh pre-dispatch read differ from the batch's listing.
type freshReadStore struct {
	beads.Store
	fresh map[string]func(beads.Bead) beads.Bead
}

func (s freshReadStore) Get(id string) (beads.Bead, error) {
	b, err := s.Store.Get(id)
	if err == nil {
		if f := s.fresh[id]; f != nil {
			b = f(b)
		}
	}
	return b, err
}

func childResultFor(t *testing.T, res SlingResult, id string) SlingChildResult {
	t.Helper()
	for _, c := range res.Children {
		if c.BeadID == id {
			return c
		}
	}
	t.Fatalf("no child result for %s in %+v", id, res.Children)
	return SlingChildResult{}
}

// requireHeldSkip asserts the held child was skipped for hold, warned about,
// and left exactly as it was: no route, no attachment, its labels intact.
func requireHeldSkip(t *testing.T, f holdFixture, res SlingResult, before map[string]holdBeadState, id, hold string) {
	t.Helper()
	c := childResultFor(t, res, id)
	if !c.Skipped || c.Hold != hold || c.Routed || c.Failed {
		t.Errorf("held child %s result = %+v, want Skipped with Hold %q", id, c, hold)
	}
	requireHoldWarning(t, res.BeadWarnings, id, hold)
	if now := f.snapshot(t)[id]; !reflect.DeepEqual(now, before[id]) {
		t.Errorf("held child %s changed:\n before %+v\n after  %+v", id, before[id], now)
	}
}

// TestSlingDispatchHoldBatch: a non-forced v1 formula batch skips each open
// child carrying a dispatch hold — seen in the listing or on its fresh
// pre-dispatch read — with a warning, writes nothing to it, and launches its
// eligible siblings; held skips count in Skipped and HeldCt, apart from the
// idempotent and non-open counts. A held child's existing attachment does not
// block its siblings, a held-only batch skips every child without an error,
// and a child that left "open" after the listing is reported by its status.
func TestSlingDispatchHoldBatch(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		name := "default formula"
		if explicit {
			name = "explicit formula"
		}
		t.Run("mixed "+name, func(t *testing.T) {
			f := newHoldFixture(t)
			convoy, children := f.newHoldConvoy(t, nil, []string{beadmeta.HoldMayorLabel}, nil, []string{"Hold:External "}, nil)
			opts := SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(holdV1Formula)}
			if explicit {
				opts.Target = holdTarget("")
				opts.OnFormula = holdV1Formula
			}
			before := f.snapshot(t)
			res, err := DoSlingBatch(opts, f.deps, f.deps.Store)
			if err != nil {
				t.Fatalf("batch with held children: %v", err)
			}
			if res.Routed != 2 || res.Skipped != 2 || res.HeldCt != 2 || res.Failed != 0 || res.IdempotentCt != 0 || res.NotOpenCt != 0 {
				t.Fatalf("counts routed=%d skipped=%d held=%d failed=%d idempotent=%d notOpen=%d, want 2/2/2/0/0/0",
					res.Routed, res.Skipped, res.HeldCt, res.Failed, res.IdempotentCt, res.NotOpenCt)
			}
			requireHeldSkip(t, f, res, before, children[0].ID, beadmeta.HoldMayorLabel)
			requireHeldSkip(t, f, res, before, children[2].ID, beadmeta.HoldExternalLabel)
			for _, i := range []int{1, 3} {
				if c := childResultFor(t, res, children[i].ID); !c.Routed || c.WispRootID == "" {
					t.Errorf("eligible child %s result = %+v, want routed with a wisp", children[i].ID, c)
				}
			}
		})
	}
	t.Run("held only", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, []string{beadmeta.HoldMayorLabel}, []string{beadmeta.HoldExternalLabel})
		before := f.snapshot(t)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("held-only batch: %v", err)
		}
		if res.Routed != 0 || res.Skipped != 2 || res.HeldCt != 2 || res.Failed != 0 {
			t.Fatalf("counts routed=%d skipped=%d held=%d failed=%d, want 0/2/2/0", res.Routed, res.Skipped, res.HeldCt, res.Failed)
		}
		requireNoWrites(t, before, f.snapshot(t))
		requireHeldSkip(t, f, res, before, children[0].ID, beadmeta.HoldMayorLabel)
		requireHeldSkip(t, f, res, before, children[1].ID, beadmeta.HoldExternalLabel)
	})
	t.Run("held child with an attachment", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, nil)
		// An assigned child's live molecule blocks a formula batch's
		// attachment pre-check; a held one must not block its siblings.
		attached := f.create(t, beads.Bead{ParentID: convoy.ID, Assignee: "someone", Labels: []string{beadmeta.HoldMayorLabel}})
		f.create(t, beads.Bead{Type: "molecule", ParentID: attached.ID})
		children = append([]beads.Bead{attached}, children...)
		before := f.snapshot(t)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("batch with a held, attached child: %v", err)
		}
		if res.Routed != 1 || res.HeldCt != 1 {
			t.Fatalf("counts routed=%d held=%d, want 1/1", res.Routed, res.HeldCt)
		}
		requireHeldSkip(t, f, res, before, children[0].ID, beadmeta.HoldMayorLabel)
	})
	addHold := func(b beads.Bead) beads.Bead {
		b.Labels = append(slices.Clone(b.Labels), beadmeta.HoldExternalLabel)
		return b
	}
	dropLabels := func(b beads.Bead) beads.Bead { b.Labels = nil; return b }
	closeIt := func(b beads.Bead) beads.Bead { b.Status = "closed"; return b }
	for _, tc := range []struct {
		name      string
		listed    []string
		fresh     func(beads.Bead) beads.Bead
		wantHold  string
		wantState string
	}{
		{"fresh-only hold", nil, addHold, beadmeta.HoldExternalLabel, ""},
		{"listing-only hold", []string{beadmeta.HoldMayorLabel}, dropLabels, beadmeta.HoldMayorLabel, ""},
		{"closed after listing", []string{beadmeta.HoldMayorLabel}, closeIt, "", "closed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHoldFixture(t)
			convoy, children := f.newHoldConvoy(t, nil, tc.listed, nil)
			f.deps = withStore(f.deps, freshReadStore{Store: f.mem, fresh: map[string]func(beads.Bead) beads.Bead{children[0].ID: tc.fresh}})
			before := f.snapshot(t)
			res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula}, f.deps, f.deps.Store)
			if err != nil {
				t.Fatalf("batch: %v", err)
			}
			if res.Routed != 1 || res.Skipped != 1 {
				t.Fatalf("counts routed=%d skipped=%d, want 1/1", res.Routed, res.Skipped)
			}
			if tc.wantHold != "" {
				if res.HeldCt != 1 || res.NotOpenCt != 0 {
					t.Fatalf("held=%d notOpen=%d, want 1/0", res.HeldCt, res.NotOpenCt)
				}
				requireHeldSkip(t, f, res, before, children[0].ID, tc.wantHold)
				return
			}
			if res.HeldCt != 0 || res.NotOpenCt != 1 {
				t.Fatalf("held=%d notOpen=%d, want 0/1 (status wins over the hold)", res.HeldCt, res.NotOpenCt)
			}
			if c := childResultFor(t, res, children[0].ID); !c.Skipped || c.Status != tc.wantState || c.Hold != "" {
				t.Fatalf("closed child result = %+v, want skipped with status %q", c, tc.wantState)
			}
		})
	}
}

// TestSlingDispatchHoldConvoy: a non-forced formula launch over a held
// container — a v1 batch or a graph.v2 convoy input — or over a graph.v2
// convoy with a held nonterminal member (open, in_progress, blocked or
// deferred) fails as a unit with a *DispatchHoldError naming every held input
// and writes nothing. A held member that is already closed does not block,
// and a direct DoSling of the convoy is guarded like the batch door.
func TestSlingDispatchHoldConvoy(t *testing.T) {
	launchBatch := func(f holdFixture, id, formula string) (SlingResult, error) {
		return DoSlingBatch(SlingOpts{BeadOrFormula: id, Target: holdTarget(""), OnFormula: formula}, f.deps, f.deps.Store)
	}
	for _, formula := range []string{holdV1Formula, holdV2Formula} {
		t.Run("held container "+formula, func(t *testing.T) {
			f := newHoldFixture(t)
			convoy, _ := f.newHoldConvoy(t, []string{beadmeta.HoldMayorLabel}, nil, nil)
			before := f.snapshot(t)
			_, err := launchBatch(f, convoy.ID, formula)
			requireHoldError(t, err, map[string]string{convoy.ID: beadmeta.HoldMayorLabel})
			requireNoWrites(t, before, f.snapshot(t))
		})
	}
	for _, status := range []string{"open", "in_progress", "blocked", "deferred"} {
		t.Run("v2 held member "+status, func(t *testing.T) {
			f := newHoldFixture(t)
			convoy, _ := f.newHoldConvoy(t, nil, nil)
			heldOther := f.create(t, beads.Bead{ParentID: convoy.ID, Status: status, Labels: []string{" hold:external"}})
			heldMayor := f.create(t, beads.Bead{ParentID: convoy.ID, Labels: []string{beadmeta.HoldMayorLabel}})
			want := map[string]string{heldOther.ID: beadmeta.HoldExternalLabel, heldMayor.ID: beadmeta.HoldMayorLabel}
			before := f.snapshot(t)
			res, err := launchBatch(f, convoy.ID, holdV2Formula)
			requireHoldError(t, err, want)
			var holdErr *DispatchHoldError
			if errors.As(err, &holdErr) && holdErr.ContainerID != convoy.ID {
				t.Errorf("ContainerID = %q, want %q", holdErr.ContainerID, convoy.ID)
			}
			if res.WorkflowID != "" {
				t.Errorf("refused convoy launch reported workflow %q", res.WorkflowID)
			}
			requireNoWrites(t, before, f.snapshot(t))

			// The direct door: DoSling of the convoy itself.
			_, err = DoSling(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV2Formula}, f.deps, f.deps.Store)
			requireHoldError(t, err, want)
			requireNoWrites(t, before, f.snapshot(t))
		})
	}
	t.Run("v2 closed held member does not block", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, _ := f.newHoldConvoy(t, nil, nil)
		f.create(t, beads.Bead{ParentID: convoy.ID, Status: "closed", Labels: []string{beadmeta.HoldMayorLabel}})
		res, err := launchBatch(f, convoy.ID, holdV2Formula)
		if err != nil {
			t.Fatalf("convoy launch with only a closed held member: %v", err)
		}
		if res.WorkflowID == "" {
			t.Fatalf("convoy launch started no workflow: %+v", res)
		}
	})
	t.Run("v2 dry run warns for held members", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, []string{beadmeta.HoldMayorLabel}, nil)
		before := f.snapshot(t)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV2Formula, DryRun: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("dry run of a convoy with a held member: %v", err)
		}
		requireHoldWarning(t, res.BeadWarnings, children[0].ID, beadmeta.HoldMayorLabel)
		requireNoWrites(t, before, f.snapshot(t))
	})
}

// holdReadFaultStore fails Get for the IDs in getErr and, when listErr is
// set, every List, so a test can make a hold read or a member listing fail.
type holdReadFaultStore struct {
	beads.Store
	getErr  map[string]bool
	listErr bool
}

var errHoldReadFault = errors.New("store unavailable")

func (s holdReadFaultStore) Get(id string) (beads.Bead, error) {
	if s.getErr[id] {
		return beads.Bead{}, errHoldReadFault
	}
	return s.Store.Get(id)
}

func (s holdReadFaultStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if s.listErr {
		return nil, errHoldReadFault
	}
	return s.Store.List(q)
}

func requireHoldLookupError(t *testing.T, err error) {
	t.Helper()
	var lookup *BeadLookupError
	if !errors.As(err, &lookup) {
		t.Fatalf("err = %v (%T), want *BeadLookupError", err, err)
	}
	var holdErr *DispatchHoldError
	if errors.As(err, &holdErr) {
		t.Fatalf("err = %v is a *DispatchHoldError; an unread hold names no held input", err)
	}
}

// TestSlingDispatchHoldReadFailure: a non-forced formula launch that cannot
// read its input's hold state refuses rather than pouring. A single source
// whose read fails is refused; a v1 batch child whose fresh pre-dispatch read
// fails is recorded as a failed child carrying a *BeadLookupError, never
// poured, while its sibling launches; a graph.v2 convoy whose member read or
// member listing fails, or that tracks a member that cannot be resolved,
// refuses as a unit and writes nothing.
func TestSlingDispatchHoldReadFailure(t *testing.T) {
	t.Run("single source", func(t *testing.T) {
		f := newHoldFixture(t)
		b := f.create(t, beads.Bead{})
		f.deps = withStore(f.deps, holdReadFaultStore{Store: f.mem, getErr: map[string]bool{b.ID: true}})
		before := f.snapshot(t)
		_, err := DoSling(SlingOpts{BeadOrFormula: b.ID, Target: holdTarget(""), OnFormula: holdV1Formula}, f.deps, f.deps.Store)
		requireHoldLookupError(t, err)
		requireNoWrites(t, before, f.snapshot(t))
	})
	t.Run("v1 child fresh read", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, nil, nil)
		unread, sibling := children[0], children[1]
		f.deps = withStore(f.deps, holdReadFaultStore{Store: f.mem, getErr: map[string]bool{unread.ID: true}})
		before := f.snapshot(t)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula}, f.deps, f.deps.Store)
		requireHoldLookupError(t, err)
		c := childResultFor(t, res, unread.ID)
		if !c.Failed || c.Routed || c.WorkflowID != "" || c.WispRootID != "" {
			t.Fatalf("unread child result = %+v, want failed and not poured", c)
		}
		if !strings.Contains(c.FailReason, unread.ID) {
			t.Errorf("fail reason %q does not name %s", c.FailReason, unread.ID)
		}
		if res.Failed != 1 || res.Routed != 1 {
			t.Fatalf("counts failed=%d routed=%d, want 1/1", res.Failed, res.Routed)
		}
		if s := childResultFor(t, res, sibling.ID); !s.Routed {
			t.Fatalf("sibling result = %+v, want routed", s)
		}
		if after := f.snapshot(t)[unread.ID]; !reflect.DeepEqual(after, before[unread.ID]) {
			t.Fatalf("unread child changed:\n before %+v\n after  %+v", before[unread.ID], after)
		}
	})
	v2 := func(t *testing.T, f holdFixture, convoy beads.Bead, store holdReadFaultStore) {
		t.Helper()
		f.deps = withStore(f.deps, store)
		before := f.snapshot(t)
		_, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV2Formula}, f.deps, f.deps.Store)
		requireHoldLookupError(t, err)
		requireNoWrites(t, before, f.snapshot(t))
	}
	t.Run("v2 member fresh read", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, nil, nil)
		v2(t, f, convoy, holdReadFaultStore{Store: f.mem, getErr: map[string]bool{children[1].ID: true}})
	})
	t.Run("v2 member listing", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, _ := f.newHoldConvoy(t, nil, nil)
		v2(t, f, convoy, holdReadFaultStore{Store: f.mem, listErr: true})
	})
	t.Run("v2 unresolved member", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, _ := f.newHoldConvoy(t, nil, nil)
		for _, id := range []string{"gc-missing-b", "gc-missing-a"} {
			if err := f.mem.DepAdd(convoy.ID, id, "tracks"); err != nil {
				t.Fatal(err)
			}
		}
		before := f.snapshot(t)
		_, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV2Formula}, f.deps, f.deps.Store)
		var unresolved *UnresolvedMemberError
		if !errors.As(err, &unresolved) {
			t.Fatalf("err = %v (%T), want *UnresolvedMemberError", err, err)
		}
		if unresolved.ConvoyID != convoy.ID || !slices.Equal(unresolved.MemberIDs, []string{"gc-missing-a", "gc-missing-b"}) {
			t.Fatalf("UnresolvedMemberError = %+v, want convoy %s members [gc-missing-a gc-missing-b]", unresolved, convoy.ID)
		}
		var lookup *BeadLookupError
		if errors.As(err, &lookup) {
			t.Errorf("err = %v is a *BeadLookupError; a dangling member is the convoy's data, not a store fault", err)
		}
		for _, want := range []string{convoy.ID, "gc-missing-a", "gc-missing-b", "--force"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not name %q", err, want)
			}
		}
		requireNoWrites(t, before, f.snapshot(t))
	})
	// A dry run previews: what would refuse the launch is a warning.
	t.Run("dry run v2 member read", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, nil, nil)
		f.deps = withStore(f.deps, holdReadFaultStore{Store: f.mem, getErr: map[string]bool{children[1].ID: true}})
		before := f.snapshot(t)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV2Formula, DryRun: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("v2 dry run over a convoy with an unreadable member: %v", err)
		}
		if !res.DryRun {
			t.Fatalf("result = %+v, want a dry-run preview", res)
		}
		requireWarningNaming(t, res.BeadWarnings, convoy.ID, "could not check")
		requireNoWrites(t, before, f.snapshot(t))
	})
	t.Run("dry run v2 unresolved member", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, _ := f.newHoldConvoy(t, nil, nil)
		if err := f.mem.DepAdd(convoy.ID, "gc-missing", "tracks"); err != nil {
			t.Fatal(err)
		}
		before := f.snapshot(t)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV2Formula, DryRun: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("v2 dry run over a convoy with a dangling member: %v", err)
		}
		requireWarningNaming(t, res.BeadWarnings, convoy.ID, "gc-missing")
		requireNoWrites(t, before, f.snapshot(t))
	})
}

// requireWarningNaming asserts some warning contains every one of parts.
func requireWarningNaming(t *testing.T, warnings []string, parts ...string) {
	t.Helper()
	for _, w := range warnings {
		all := true
		for _, p := range parts {
			all = all && strings.Contains(w, p)
		}
		if all {
			return
		}
	}
	t.Errorf("warnings %q: none names all of %q", warnings, parts)
}

// TestSlingDispatchHoldBatchFreshHoldBeforeCleanup: a hold placed on a v1
// formula batch child after the listing, first seen by the fresh read the
// batch takes before its attachment cleanup, keeps that cleanup off the child:
// its idle molecule and the molecule's step stay open and its molecule_id
// stays set, nothing is auto-burned, the child is skipped held, and its
// sibling launches.
func TestSlingDispatchHoldBatchFreshHoldBeforeCleanup(t *testing.T) {
	f := newHoldFixture(t)
	convoy, children := f.newHoldConvoy(t, nil, nil, nil)
	held, sibling := children[0], children[1]
	mol := f.create(t, beads.Bead{Title: "attached", Type: "molecule", ParentID: held.ID})
	step := f.create(t, beads.Bead{Title: "step", ParentID: mol.ID})
	if err := f.mem.SetMetadata(held.ID, beadmeta.MoleculeIDMetadataKey, mol.ID); err != nil {
		t.Fatal(err)
	}
	f.deps = withStore(f.deps, freshReadStore{Store: f.mem, fresh: map[string]func(beads.Bead) beads.Bead{
		held.ID: func(b beads.Bead) beads.Bead {
			b.Labels = append(slices.Clone(b.Labels), beadmeta.HoldExternalLabel)
			return b
		},
	}})
	before := f.snapshot(t)
	res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula}, f.deps, f.deps.Store)
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if res.HeldCt != 1 || res.Routed != 1 || res.Failed != 0 {
		t.Fatalf("counts held=%d routed=%d failed=%d, want 1/1/0", res.HeldCt, res.Routed, res.Failed)
	}
	if len(res.AutoBurned) != 0 {
		t.Errorf("AutoBurned = %v, want nothing burned under a held child", res.AutoBurned)
	}
	after := f.snapshot(t)
	for _, id := range []string{held.ID, mol.ID, step.ID} {
		if !reflect.DeepEqual(after[id], before[id]) {
			t.Errorf("held child's attachment bead %s changed:\n before %+v\n after  %+v", id, before[id], after[id])
		}
	}
	requireHeldSkip(t, f, res, before, held.ID, beadmeta.HoldExternalLabel)
	if c := childResultFor(t, res, sibling.ID); !c.Routed || c.WispRootID == "" {
		t.Errorf("sibling result = %+v, want routed with a wisp", c)
	}
}

// requireOneHoldWarning asserts exactly one warning names beadID's hold.
func requireOneHoldWarning(t *testing.T, warnings []string, beadID, hold string) {
	t.Helper()
	n := 0
	for _, w := range warnings {
		if strings.Contains(w, beadID) && strings.Contains(w, hold) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("warnings %q name %s's %s hold %d times, want once", warnings, beadID, hold, n)
	}
}

// TestSlingDispatchHoldBatchObservedWarnings: a non-forced formula batch warns
// once about a held child it leaves in place without a launch, a settled
// idempotent skip or a route-only re-route, as the single-bead door does,
// without changing how it skips or routes that child.
func TestSlingDispatchHoldBatchObservedWarnings(t *testing.T) {
	t.Run("idempotent", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, []string{beadmeta.HoldExternalLabel})
		if err := f.mem.SetMetadata(children[0].ID, beadmeta.RoutedToMetadataKey, "worker"); err != nil {
			t.Fatal(err)
		}
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula, NoConvoy: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("batch: %v", err)
		}
		if res.IdempotentCt != 1 || res.HeldCt != 0 || res.Routed != 0 {
			t.Fatalf("counts idempotent=%d held=%d routed=%d, want 1/0/0", res.IdempotentCt, res.HeldCt, res.Routed)
		}
		requireOneHoldWarning(t, res.BeadWarnings, children[0].ID, beadmeta.HoldExternalLabel)
	})
	t.Run("route only", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, nil)
		claimed := f.create(t, beads.Bead{
			ParentID: convoy.ID,
			Labels:   []string{beadmeta.HoldExternalLabel},
			Assignee: "worker",
			Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "elsewhere"},
		})
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("batch: %v", err)
		}
		requireOneHoldWarning(t, res.BeadWarnings, claimed.ID, beadmeta.HoldExternalLabel)
		if c := childResultFor(t, res, claimed.ID); !c.Routed || c.Skipped || c.WispRootID != "" || c.WorkflowID != "" {
			t.Errorf("route-only held child result = %+v, want re-routed without a formula", c)
		}
		requireNoHoldWarning(t, res.BeadWarnings, children[0].ID)
	})
}

// TestSlingDispatchHoldReassign: a non-forced formula sling with --reassign of
// a held bead claimed by another actor is refused before the reassign reopens
// it: the bead keeps its status and its claim, and nothing is minted.
func TestSlingDispatchHoldReassign(t *testing.T) {
	for _, formula := range []string{holdV1Formula, holdV2Formula} {
		t.Run(formula, func(t *testing.T) {
			f := newHoldFixture(t)
			held := f.create(t, beads.Bead{
				Labels:   []string{beadmeta.HoldMayorLabel},
				Assignee: "someone",
				Status:   "in_progress",
			})
			before := f.snapshot(t)
			_, err := DoSling(SlingOpts{BeadOrFormula: held.ID, Target: holdTarget(""), OnFormula: formula, Reassign: true}, f.deps, f.deps.Store)
			requireHoldError(t, err, map[string]string{held.ID: beadmeta.HoldMayorLabel})
			requireNoWrites(t, before, f.snapshot(t))
		})
	}
}

// TestSlingDispatchHoldRouteOnly: a held bead the target already claims but
// that is routed elsewhere is only re-routed, never poured, so the guard
// neither refuses it (single bead) nor skips it (formula batch child): it is
// re-routed without a wisp and warned about.
func TestSlingDispatchHoldRouteOnly(t *testing.T) {
	claimedHeld := beads.Bead{
		Labels:   []string{beadmeta.HoldExternalLabel},
		Assignee: "worker",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "elsewhere"},
	}
	t.Run("single", func(t *testing.T) {
		f := newHoldFixture(t)
		b := f.create(t, claimedHeld)
		res, err := DoSling(SlingOpts{BeadOrFormula: b.ID, Target: holdTarget(""), OnFormula: holdV1Formula, NoConvoy: true}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("route-only sling of a held bead: %v", err)
		}
		if res.WispRootID != "" || res.WorkflowID != "" {
			t.Fatalf("route-only sling poured wisp %q workflow %q", res.WispRootID, res.WorkflowID)
		}
		requireHoldWarning(t, res.BeadWarnings, b.ID, beadmeta.HoldExternalLabel)
	})
	t.Run("convoy child", func(t *testing.T) {
		f := newHoldFixture(t)
		convoy, children := f.newHoldConvoy(t, nil, nil)
		child := claimedHeld
		child.ParentID = convoy.ID
		b := f.create(t, child)
		res, err := DoSlingBatch(SlingOpts{BeadOrFormula: convoy.ID, Target: holdTarget(""), OnFormula: holdV1Formula}, f.deps, f.deps.Store)
		if err != nil {
			t.Fatalf("batch: %v", err)
		}
		if res.HeldCt != 0 || res.Routed != 2 {
			t.Fatalf("counts held=%d routed=%d, want 0/2", res.HeldCt, res.Routed)
		}
		if c := childResultFor(t, res, b.ID); !c.Routed || c.Skipped || c.Hold != "" || c.WispRootID != "" {
			t.Errorf("route-only held child result = %+v, want re-routed without a wisp", c)
		}
		if c := childResultFor(t, res, children[0].ID); !c.Routed || c.WispRootID == "" {
			t.Errorf("unheld sibling result = %+v, want routed with a wisp", c)
		}
	})
}
