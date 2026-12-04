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
	})
}
