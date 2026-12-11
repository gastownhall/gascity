package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/readywork"
)

// slowReadStore serves every read d late, as a bd subprocess does.
type slowReadStore struct {
	beads.Store
	d time.Duration
}

func (s slowReadStore) Get(id string) (beads.Bead, error) {
	time.Sleep(s.d)
	return s.Store.Get(id)
}

func (s slowReadStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	time.Sleep(s.d)
	return s.Store.List(q)
}

func (s slowReadStore) DepList(id, direction string) ([]beads.Dep, error) {
	time.Sleep(s.d)
	return s.Store.DepList(id, direction)
}

// TestHookClaimInputGateLeavesTheCASItsWholeBudget (#9666 review): each claim
// tier judged every candidate's workflow input under the tier's one
// claim-mutation budget, which its CAS is promised whole, so a few held
// workflows ahead of an admissible candidate spent it on their reads and the
// tier gave up before that candidate's claim, in the same order on every
// invocation. Each judgment now reads under a budget of its own and the CAS
// gets the whole mutation budget after it. Here a judgment of a held workflow
// takes five 40ms reads against a 300ms mutation budget: three held workflows
// spend 600ms ahead of the admissible candidate, which is claimed in both tiers.
func TestHookClaimInputGateLeavesTheCASItsWholeBudget(t *testing.T) {
	for _, tier := range []struct {
		name     string
		assignee string
	}{
		{name: "ready assignment", assignee: "worker-1"},
		{name: "routed eligible", assignee: ""},
	} {
		t.Run(tier.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				original := hookClaimMutationTimeout
				hookClaimMutationTimeout = 300 * time.Millisecond
				defer func() { hookClaimMutationTimeout = original }()

				store := beads.NewMemStore()
				var candidates []beads.Bead
				for range 3 {
					candidates = append(candidates, newHeldInputWorkflowIn(t, store).step(t, "open", tier.assignee))
				}
				w := heldInputWorkflow{store: store}
				plain := w.plain(t, tier.assignee)
				candidates = append(candidates, plain)

				var claimed []string
				ops := w.hookOps(t, candidates, &claimed)
				ops.InputLegs = func(context.Context, string, []string) []readywork.Leg {
					return []readywork.Leg{{Label: "work", Store: slowReadStore{Store: store, d: 40 * time.Millisecond}}}
				}
				opts := hookClaimOptions{Assignee: "worker-1", RouteTargets: []string{"worker"}, JSON: true}
				var stdout, stderr bytes.Buffer
				code := doHookClaim("query", "/rig", opts, ops, &stdout, &stderr)
				if code != 0 || !slices.Equal(claimed, []string{plain.ID}) {
					t.Fatalf("doHookClaim = %d, Claim called for %v; want %s claimed after three held workflows (stdout=%q stderr=%q)",
						code, claimed, plain.ID, stdout.String(), stderr.String())
				}
			})
		})
	}
}

// TestHookClaimReadsPastAWindowOfHeldInputSteps (#9666 review): on a city
// that relocates nothing the routed tier reads config.RoutedReadyClaimWindow
// rows through `bd ready`, which cannot see a workflow's input. Steps whose
// input is held, older than an admissible routed row at the same priority,
// filled the window; the input gate skipped every one, and the seat drained
// no_work while controller demand, which judges the input, counted the row
// behind them and spawned seats for it. The hook now reads the generated work
// query's routed tier past the held rows (claimPastHeldRoutedWindow) and
// claims that row, also when the query's own filters trimmed the window it
// read before printing it (here a row that excludes this session). A custom
// work query's answer is its own: nothing past it is read, so routed work the
// query left out stays unclaimed.
func TestHookClaimReadsPastAWindowOfHeldInputSteps(t *testing.T) {
	generated := hookClaimOptions{Assignee: "worker-1", RouteTargets: []string{"worker"}, JSON: true, GeneratedWorkQuery: true}
	// pour fills the routed tier's window, oldest first, with held steps
	// ahead of one admissible routed row.
	pour := func(t *testing.T) (heldInputWorkflow, []beads.Bead, beads.Bead) {
		t.Helper()
		w := newHeldInputWorkflow(t)
		var window []beads.Bead
		for range config.RoutedReadyClaimWindow {
			window = append(window, w.step(t, "open", ""))
		}
		return w, window, w.plain(t, "")
	}
	t.Run("a full window", func(t *testing.T) {
		w, window, plain := pour(t)
		var claimed []string
		var stdout, stderr bytes.Buffer
		code := doHookClaim("query", "/rig", generated, w.hookOps(t, window, &claimed), &stdout, &stderr)
		if code != 0 || !slices.Equal(claimed, []string{plain.ID}) {
			t.Fatalf("doHookClaim = %d, Claim called for %v; want %s, behind a full window of held steps (stdout=%q stderr=%q)",
				code, claimed, plain.ID, stdout.String(), stderr.String())
		}
	})
	t.Run("a full window its own filters trimmed", func(t *testing.T) {
		w, window, plain := pour(t)
		// The routed tier read the whole window, and its exclusion filter
		// (excludeClaimantsFilterScript) left out the one row that excludes
		// this session before printing the rest.
		if err := w.store.SetMetadata(window[0].ID, beadmeta.ExcludeClaimantsMetadataKey, generated.Assignee); err != nil {
			t.Fatalf("excluding the session from %s: %v", window[0].ID, err)
		}
		var claimed []string
		var stdout, stderr bytes.Buffer
		code := doHookClaim("query", "/rig", generated, w.hookOps(t, window[1:], &claimed), &stdout, &stderr)
		if code != 0 || !slices.Equal(claimed, []string{plain.ID}) {
			t.Fatalf("doHookClaim = %d, Claim called for %v; want %s, behind a full window printed short of one excluded row (stdout=%q stderr=%q)",
				code, claimed, plain.ID, stdout.String(), stderr.String())
		}
	})
	t.Run("a custom work query", func(t *testing.T) {
		w, window, plain := pour(t)
		// The custom query selects by a label the held steps carry and the
		// admissible routed row does not, and answers a full window of them.
		const lane = "lane:input"
		for i, step := range window {
			if err := w.store.Update(step.ID, beads.UpdateOpts{Labels: []string{lane}}); err != nil {
				t.Fatalf("labeling %s: %v", step.ID, err)
			}
			window[i].Labels = append(window[i].Labels, lane)
		}
		custom := generated
		custom.GeneratedWorkQuery = false
		var claimed []string
		var stdout, stderr bytes.Buffer
		doHookClaim("query", "/rig", custom, w.hookOps(t, window, &claimed), &stdout, &stderr)
		if len(claimed) != 0 || !strings.Contains(stdout.String(), hookClaimReasonNoWork) {
			t.Fatalf("Claim called for %v, stdout %q; the custom query selected only %s rows, so %s, routed to the seat without it, must stay unclaimed (stderr=%q)",
				claimed, stdout.String(), lane, plain.ID, stderr.String())
		}
	})
}

// idReadCountingStore counts the reads by id of one bead.
type idReadCountingStore struct {
	beads.Store
	id    string
	reads atomic.Int32
}

func (s *idReadCountingStore) Get(id string) (beads.Bead, error) {
	if id == s.id {
		s.reads.Add(1)
	}
	return s.Store.Get(id)
}

// TestHookClaimReadPastReusesTheTiersInputJudgments (#9666 review): the read
// past a held routed window judges each row it reads with the fresh-claim
// tier's judgments (claimPastHeldRoutedWindow), so a workflow the tier judged
// is not read again: the held workflow's root is read once in the whole
// invocation, by the tier's first judgment.
func TestHookClaimReadPastReusesTheTiersInputJudgments(t *testing.T) {
	w := newHeldInputWorkflow(t)
	var window []beads.Bead
	for range config.RoutedReadyClaimWindow {
		window = append(window, w.step(t, "open", ""))
	}
	plain := w.plain(t, "")
	counted := &idReadCountingStore{Store: w.store, id: w.root.ID}
	var claimed []string
	ops := w.hookOps(t, window, &claimed)
	ops.InputLegs = func(context.Context, string, []string) []readywork.Leg {
		return []readywork.Leg{{Label: "work", Store: counted}}
	}
	opts := hookClaimOptions{Assignee: "worker-1", RouteTargets: []string{"worker"}, JSON: true, GeneratedWorkQuery: true}
	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", "/rig", opts, ops, &stdout, &stderr)
	if code != 0 || !slices.Equal(claimed, []string{plain.ID}) {
		t.Fatalf("doHookClaim = %d, Claim called for %v; want %s claimed past the held window (stdout=%q stderr=%q)",
			code, claimed, plain.ID, stdout.String(), stderr.String())
	}
	if n := counted.reads.Load(); n != 1 {
		t.Fatalf("the held workflow's root %s was read %d times; want once, by the tier, and never again by the read past its window", w.root.ID, n)
	}
}

// TestHookClaimNeverReadsPastAWorkflowAnchorsHeldSteps (#9666 review): a
// session that holds an in-progress graph.v2 workflow root (its anchor) is
// served only by the generated work query's anchor tier, the anchor's own
// routed steps, and never by fresh routed work of another workflow. When the
// input gate withholds those steps, the read past the routed window would
// claim whatever is routed to the target instead: a plain step outside the
// workflow, or another workflow's launch root. The hook reads past only a
// window the fresh routed tier printed, so the anchored session drains.
func TestHookClaimNeverReadsPastAWorkflowAnchorsHeldSteps(t *testing.T) {
	const session = "worker-1"
	for _, tc := range []struct {
		name    string
		foreign func(t *testing.T, w heldInputWorkflow) beads.Bead
	}{
		{name: "a routed step outside the workflow", foreign: func(t *testing.T, w heldInputWorkflow) beads.Bead { return w.plain(t, "") }},
		{name: "another workflow's launch root", foreign: func(t *testing.T, w heldInputWorkflow) beads.Bead {
			t.Helper()
			root, err := w.store.Create(beads.Bead{Title: "foreign workflow", Type: "task", Metadata: map[string]string{
				beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
				beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
				beadmeta.RoutedToMetadataKey:        "worker",
			}})
			if err != nil {
				t.Fatalf("create foreign workflow root: %v", err)
			}
			return root
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newHeldInputWorkflow(t)
			assignee := session
			if err := w.store.Update(w.root.ID, beads.UpdateOpts{Assignee: &assignee, Metadata: map[string]string{
				beadmeta.FormulaContractMetadataKey:  beadmeta.FormulaContractGraphV2,
				beadmeta.WorkflowExpandedMetadataKey: "true",
			}}); err != nil {
				t.Fatalf("anchoring the session on %s: %v", w.root.ID, err)
			}
			held := w.step(t, "open", "")
			foreign := tc.foreign(t, w)
			var claimed []string
			opts := hookClaimOptions{Assignee: session, IdentityCandidates: []string{session}, RouteTargets: []string{"worker"}, JSON: true, GeneratedWorkQuery: true}
			var stdout, stderr bytes.Buffer
			// The anchor tier's answer: the anchor's one ready routed step.
			code := doHookClaim("query", "/rig", opts, w.hookOps(t, []beads.Bead{held}, &claimed), &stdout, &stderr)
			if len(claimed) != 0 || !strings.Contains(stdout.String(), `"action":"drain"`) || !strings.Contains(stdout.String(), hookClaimReasonNoWork) {
				t.Fatalf("doHookClaim = %d, Claim called for %v, stdout %q; the session anchored on %s must claim neither its held step %s nor %s outside its workflow, and drain (stderr=%q)",
					code, claimed, stdout.String(), w.root.ID, held.ID, foreign.ID, stderr.String())
			}
		})
	}
}

// TestClassRoutedHookClaimWithholdsAStepWhoseInputIsHeld (#9666 review): on a
// split city the claim-time input gate reads a graph.v2 step's root from the
// binding and its input convoy and member from the work store
// (classRoutedInputLegs). A step whose work-store input carries a dispatch
// hold is never handed to Claim, and once the hold lifts the gate admits it.
func TestClassRoutedHookClaimWithholdsAStepWhoseInputIsHeld(t *testing.T) {
	f := newDoneWorkflowSplitFixture(t, false)
	if err := f.work.Update(f.source.ID, beads.UpdateOpts{Labels: []string{beadmeta.HoldExternalLabel}}); err != nil {
		t.Fatalf("holding the input: %v", err)
	}
	var claimed []string
	base := f.baseOps(t)
	base.Claim = func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
		claimed = append(claimed, beadID)
		return beads.Bead{ID: beadID, Assignee: assignee, Status: "in_progress"}, true, nil
	}
	ops := classRoutedHookClaimOps(base, f.route)
	opts := hookClaimOptions{Assignee: "worker-1", IdentityCandidates: []string{"worker-1"}, RouteTargets: []string{"worker"}, JSON: true}
	var stdout, stderr bytes.Buffer
	result := claimFirstEligibleHookCandidate([]beads.Bead{f.step}, opts, ops, "/work", &stdout, &stderr)
	if result.terminal || len(claimed) != 0 {
		t.Fatalf("Claim called for %v (result %+v); step %s's input %s carries %s (stderr=%q)",
			claimed, result, f.step.ID, f.source.ID, beadmeta.HoldExternalLabel, stderr.String())
	}
	for _, want := range []string{f.step.ID, f.root.ID, f.source.ID, string(readywork.InputHoldDispatch)} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want the skip to name %q", stderr.String(), want)
		}
	}

	if err := f.work.Update(f.source.ID, beads.UpdateOpts{RemoveLabels: []string{beadmeta.HoldExternalLabel}}); err != nil {
		t.Fatalf("releasing the input: %v", err)
	}
	stderr.Reset()
	if withheld, errored, judged := ops.newInputGate("/work", nil, nil).withheld(f.step, &stderr); withheld || errored || !judged {
		t.Fatalf("gate over the released input = withheld %t errored %t judged %t (stderr=%q); want judged and admitted", withheld, errored, judged, stderr.String())
	}
}

// splitInputStores is a class-routed city whose workflow input spans its
// stores: a graph.v2 root and its routed step in the binding, the root's input
// convoy and its one held member in a rig's work store or the city's.
type splitInputStores struct {
	rig, city *beads.MemStore
	route     *hookClaimClassRoute
	root      beads.Bead
	member    beads.Bead
}

// newSplitInputStores pours the workflow, its input convoy in the store
// convoyHome names and the convoy's member, which carries the external hold,
// in the store memberHome names ("rig" or "city").
func newSplitInputStores(t *testing.T, convoyHome, memberHome string) splitInputStores {
	t.Helper()
	s := splitInputStores{rig: &beads.MemStore{IDPrefix: "rg"}, city: &beads.MemStore{IDPrefix: "ct"}}
	home := map[string]*beads.MemStore{"rig": s.rig, "city": s.city}
	member, err := home[memberHome].Create(beads.Bead{Title: "input", Type: "task", Labels: []string{beadmeta.HoldExternalLabel}})
	if err != nil {
		t.Fatalf("create input member: %v", err)
	}
	conv, err := home[convoyHome].Create(beads.Bead{Title: "input convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create input convoy: %v", err)
	}
	if err := home[convoyHome].DepAdd(conv.ID, member.ID, "tracks"); err != nil {
		t.Fatalf("track input: %v", err)
	}
	binding := newSplitEnvClassLeaf(t)
	root, err := binding.Create(beads.Bead{Title: "workflow root", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
		beadmeta.InputConvoyIDMetadataKey:   conv.ID,
	}})
	if err != nil {
		t.Fatalf("create workflow root: %v", err)
	}
	s.root, s.member, s.route = root, member, newClaimRouteFor(t, binding)
	return s
}

// step creates an open step of the workflow in the binding, routed to
// worker and assigned to assignee.
func (s splitInputStores) step(t *testing.T, assignee string) beads.Bead {
	t.Helper()
	step, err := s.route.class.Create(beads.Bead{Title: "graph step", Type: "task", Assignee: assignee, Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey: s.root.ID,
		beadmeta.RoutedToMetadataKey:   "worker",
	}})
	if err != nil {
		t.Fatalf("create step: %v", err)
	}
	return step
}

// ops are the class-routed claim ops over the two work stores, each read
// through the leg whose directory names it, recording every bead Claim is
// called for.
func (s splitInputStores) ops(claimed *[]string) hookClaimOps {
	base := hookClaimOps{
		WorkflowStore: func(_ context.Context, dir string, _ []string, _, _ string) beads.Store {
			if dir == "/city" {
				return s.city
			}
			return s.rig
		},
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			*claimed = append(*claimed, beadID)
			return beads.Bead{ID: beadID, Assignee: assignee, Status: "in_progress"}, true, nil
		},
	}
	return classRoutedHookClaimOps(base, s.route)
}

// TestClassRoutedHookClaimJudgesInputAcrossEveryWorkStore (#9666 review): the
// class-routed claim gate judged a step's input over the work store of the
// leg it claims from and the binding alone. A rig-scoped seat claims from its
// rig's leg, so an input convoy in the city work store, or a member a rig
// convoy tracks there, read as absent and its hold as none: the step was
// claimed. The gate now judges over every work store the claim can read work
// from, the claim's own fan-out (a custom query's legs) or the stores the
// federated reader reads for a generated query, whose claim reads only its
// primary leg. The held step is never handed to Claim in either claim tier,
// and the gate admits it once the hold lifts.
func TestClassRoutedHookClaimJudgesInputAcrossEveryWorkStore(t *testing.T) {
	const session = "worker-1"
	opts := hookClaimOptions{Assignee: session, IdentityCandidates: []string{session}, RouteTargets: []string{"worker"}, JSON: true}
	for _, shape := range []struct{ name, convoy, member string }{
		{name: "input convoy in city work", convoy: "city", member: "city"},
		{name: "rig convoy tracking a city member", convoy: "rig", member: "city"},
	} {
		for _, legs := range []struct {
			name    string
			observe func(r *hookClaimClassRoute)
		}{
			{name: "the claim's fan-out", observe: func(r *hookClaimClassRoute) {
				r.observeWorkLegs([]hookStore{{dir: "/rig"}, {dir: "/city"}})
			}},
			{name: "the federated reader's work stores", observe: func(r *hookClaimClassRoute) {
				r.observeWorkLegs([]hookStore{{dir: "/rig"}})
				r.inputWork = func() []hookStore { return []hookStore{{dir: "/city"}, {dir: "/rig"}} }
			}},
		} {
			for _, tier := range []struct {
				name     string
				assignee string
				claim    func([]beads.Bead, hookClaimOptions, hookClaimOps, string, io.Writer, io.Writer) hookClaimResult
			}{
				{name: "ready assignment", assignee: session, claim: claimFirstReadyHookAssignment},
				{name: "routed eligible", assignee: "", claim: claimFirstEligibleHookCandidate},
			} {
				t.Run(shape.name+"/"+legs.name+"/"+tier.name, func(t *testing.T) {
					s := newSplitInputStores(t, shape.convoy, shape.member)
					legs.observe(s.route)
					step := s.step(t, tier.assignee)
					var claimed []string
					ops := s.ops(&claimed)
					var stdout, stderr bytes.Buffer
					if result := tier.claim([]beads.Bead{step}, opts, ops, "/rig", &stdout, &stderr); result.terminal || len(claimed) != 0 {
						t.Fatalf("Claim called for %v (result %+v); step %s's input member %s in the %s work store carries %s (stderr=%q)",
							claimed, result, step.ID, s.member.ID, shape.member, beadmeta.HoldExternalLabel, stderr.String())
					}
					if !strings.Contains(stderr.String(), s.member.ID) {
						t.Fatalf("stderr = %q, want the skip to name the held member %s", stderr.String(), s.member.ID)
					}

					home := map[string]*beads.MemStore{"rig": s.rig, "city": s.city}[shape.member]
					if err := home.Update(s.member.ID, beads.UpdateOpts{RemoveLabels: []string{beadmeta.HoldExternalLabel}}); err != nil {
						t.Fatalf("releasing the input: %v", err)
					}
					stderr.Reset()
					if withheld, errored, judged := ops.newInputGate("/rig", nil, opts.IdentityCandidates).withheld(step, &stderr); withheld || errored || !judged {
						t.Fatalf("gate over the released input = withheld %t errored %t judged %t (stderr=%q); want judged and admitted", withheld, errored, judged, stderr.String())
					}
				})
			}
		}
	}
}

// TestClassRoutedInputLegsReadEachWorkStoreOnce (#9666 review): the
// class-routed gate's legs are the work store of the leg it claims from, then
// every other work store it can read work from, each once, then the binding.
// Two legs over one store would hand the admission two copies of every bead
// there, and an id two stores hold is ambiguous, which withholds its step:
// legs over one store root (GC_STORE_ROOT, else the directory) are one leg.
func TestClassRoutedInputLegsReadEachWorkStoreOnce(t *testing.T) {
	s := newSplitInputStores(t, "city", "city")
	var opened []string
	base := hookClaimOps{WorkflowStore: func(_ context.Context, dir string, _ []string, _, _ string) beads.Store {
		opened = append(opened, dir)
		return beads.NewMemStore()
	}}
	s.route.observeWorkLegs([]hookStore{
		{dir: "/city/rigs/rg", env: []string{"GC_STORE_ROOT=/city/rigs/rg"}},
		{dir: "/city/rigs/rg/.worktrees/seat", env: []string{"GC_STORE_ROOT=/city/rigs/rg"}},
	})
	s.route.inputWork = func() []hookStore {
		return []hookStore{
			{dir: "/city", env: []string{"GC_STORE_ROOT=/city"}, storeRef: "city:mc"},
			{dir: "/city/rigs/rg", env: []string{"GC_STORE_ROOT=/city/rigs/rg"}, storeRef: "rig:rg"},
			{dir: "/city/rigs/fe", storeRef: "rig:fe"},
			{dir: "/city/rigs/fe/"},
		}
	}
	legs := classRoutedInputLegs(base, s.route)(context.Background(), "/city/rigs/rg/.worktrees/seat", []string{"GC_STORE_ROOT=/city/rigs/rg"})
	var labels []string
	for _, leg := range legs {
		labels = append(labels, leg.Label)
	}
	if want := []string{"work", "city:mc", "rig:fe", "graph"}; !slices.Equal(labels, want) {
		t.Fatalf("leg labels = %v, want %v", labels, want)
	}
	if want := []string{"/city/rigs/rg/.worktrees/seat", "/city", "/city/rigs/fe"}; !slices.Equal(opened, want) {
		t.Fatalf("work stores opened at %v, want %v", opened, want)
	}
	if graph := legs[len(legs)-1]; !graph.ClassBinding || len(graph.ReservedPrefixes) == 0 {
		t.Fatalf("binding leg = %+v, want a class binding carrying its reserved namespaces", graph)
	}
}

// TestHookClaimDefaultInputLegsReadTheHookStore (#9666 review): with no
// InputLegs seam installed the hook judges a candidate's workflow input over
// its own bd store (hookInputLegsWithBdStore), the store every single-store
// city keeps the root, the input convoy and its members in. Driven through a
// fake bd answering from the workflow's store, the held-input step is never
// handed to Claim and the admissible one behind it is.
func TestHookClaimDefaultInputLegsReadTheHookStore(t *testing.T) {
	w := newHeldInputWorkflow(t)
	held := w.step(t, "open", "")
	plain := w.plain(t, "")

	original := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = original })
	hookClaimCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner {
		return func(_, name string, args ...string) ([]byte, error) {
			if name != "bd" {
				t.Errorf("unexpected command %s %q", name, args)
				return nil, errors.New("unexpected command " + name)
			}
			return heldInputFakeBd(t, w.store, args)
		}
	}

	var claimed []string
	ops := w.hookOps(t, []beads.Bead{held, plain}, &claimed)
	ops.InputLegs = nil // the production default
	opts := hookClaimOptions{Assignee: "worker-1", RouteTargets: []string{"worker"}, JSON: true}
	var stdout, stderr bytes.Buffer
	if code := doHookClaim("query", "/rig", opts, ops, &stdout, &stderr); code != 0 {
		t.Fatalf("doHookClaim = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if !slices.Equal(claimed, []string{plain.ID}) {
		t.Fatalf("Claim called for %v, want only %s: held-input step %s must be judged over the hook's bd store (stderr=%q)",
			claimed, plain.ID, held.ID, stderr.String())
	}
}

// heldInputFakeBd answers the bd reads the input gate issues against store:
// `show --json <ids>`, `dep list <id> --json`, and the `list` and ephemeral
// `query` reads of a convoy's legacy children, which find none.
func heldInputFakeBd(t *testing.T, store beads.Store, args []string) ([]byte, error) {
	t.Helper()
	switch {
	case len(args) >= 3 && args[0] == "show" && args[1] == "--json":
		var rows []beads.Bead
		for _, id := range args[2:] {
			if b, err := store.Get(id); err == nil {
				rows = append(rows, b)
			}
		}
		return json.Marshal(rows)
	case len(args) >= 3 && args[0] == "dep" && args[1] == "list":
		deps, err := store.DepList(args[2], "down")
		if err != nil {
			return nil, err
		}
		type depRow struct {
			ID   string `json:"id"`
			Type string `json:"dependency_type"`
		}
		rows := make([]depRow, 0, len(deps))
		for _, d := range deps {
			rows = append(rows, depRow{ID: d.DependsOnID, Type: d.Type})
		}
		return json.Marshal(rows)
	case len(args) >= 1 && (args[0] == "list" || args[0] == "query"):
		return []byte("[]"), nil
	}
	t.Errorf("unexpected bd invocation %q", args)
	return nil, errors.New("unexpected bd invocation")
}
