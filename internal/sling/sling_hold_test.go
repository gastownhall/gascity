package sling

import (
	"errors"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

// dispatchHoldTestSetup builds single-bead sling deps over a mem store holding
// one held source bead, plus a snapshot of the store's bead count so a
// refusal can be proven to have written nothing.
type dispatchHoldTestSetup struct {
	deps   SlingDeps
	target config.Agent
	hold   beads.Bead
}

func newDispatchHoldSetup(t *testing.T, labels []string, cfg *config.City) dispatchHoldTestSetup {
	t.Helper()
	if cfg == nil {
		cfg = &config.City{Workspace: config.Workspace{Name: "test"}}
	}
	runner := newFakeRunner()
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	hold, err := deps.Store.Create(beads.Bead{
		Title:  "held source",
		Type:   "task",
		Status: "open",
		Labels: labels,
	})
	if err != nil {
		t.Fatalf("creating held source bead: %v", err)
	}
	return dispatchHoldTestSetup{
		deps:   deps,
		target: config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
		hold:   hold,
	}
}

// beadCount snapshots the number of beads in the store, closed included, so a
// guard refusal is provable as "nothing was minted".
func beadCount(t *testing.T, store beads.Store) int {
	t.Helper()
	all, err := store.List(beads.ListQuery{IncludeClosed: true, AllowScan: true})
	if err != nil {
		t.Fatalf("listing beads: %v", err)
	}
	return len(all)
}

// assertSourceUntouched pins the AC-1 no-write contract on the held bead
// itself: status, assignee, route, and labels are exactly what they were.
func assertSourceUntouched(t *testing.T, store beads.Store, want beads.Bead) {
	t.Helper()
	got, err := store.Get(want.ID)
	if err != nil {
		t.Fatalf("re-reading held source %s: %v", want.ID, err)
	}
	if got.Status != want.Status {
		t.Errorf("held source status = %q, want %q", got.Status, want.Status)
	}
	if got.Assignee != want.Assignee {
		t.Errorf("held source assignee = %q, want %q", got.Assignee, want.Assignee)
	}
	if got.Metadata["gc.routed_to"] != want.Metadata["gc.routed_to"] {
		t.Errorf("held source gc.routed_to = %q, want %q", got.Metadata["gc.routed_to"], want.Metadata["gc.routed_to"])
	}
	if strings.Join(got.Labels, ",") != strings.Join(want.Labels, ",") {
		t.Errorf("held source labels = %q, want %q", got.Labels, want.Labels)
	}
}

// TestSlingDispatchHoldSingle is AC-1: a formula-backed sling over an existing
// bead carrying a canonical dispatch hold — without settled idempotency, so
// the pour path is live — is refused with a typed error naming the bead and
// the hold, and the refusal writes nothing: no workflow, convoy, or molecule
// is minted, and the held source's status, assignee, route, and labels are
// left exactly as they were. Both pour paths are guarded: an explicit --on
// formula and a target's default_sling_formula; a graph.v2 formula is
// refused the same way as a v1 formula; and a case/whitespace-folded stored
// label is reported in its canonical spelling.
func TestSlingDispatchHoldSingle(t *testing.T) {
	t.Run("explicit on-formula", func(t *testing.T) {
		setup := newDispatchHoldSetup(t, []string{beadmeta.HoldExternalLabel}, nil)
		before := beadCount(t, setup.deps.Store)

		_, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID, OnFormula: "code-review"}, setup.deps, setup.deps.Store)
		var holdErr *DispatchHoldError
		if !errors.As(err, &holdErr) {
			t.Fatalf("DoSling error = %v, want DispatchHoldError", err)
		}
		if len(holdErr.Held) != 1 || holdErr.Held[0].BeadID != setup.hold.ID || holdErr.Held[0].Hold != beadmeta.HoldExternalLabel {
			t.Fatalf("hold error = %+v, want held [%s on %s]", holdErr.Held, setup.hold.ID, beadmeta.HoldExternalLabel)
		}
		if !strings.Contains(err.Error(), setup.hold.ID) || !strings.Contains(err.Error(), beadmeta.HoldExternalLabel) || !strings.Contains(err.Error(), "--force") {
			t.Errorf("error message %q must name the bead, the hold, and the --force override", err.Error())
		}
		if after := beadCount(t, setup.deps.Store); after != before {
			t.Fatalf("bead count = %d, want %d: the refusal must mint nothing", after, before)
		}
		assertSourceUntouched(t, setup.deps.Store, setup.hold)
	})

	t.Run("default formula", func(t *testing.T) {
		setup := newDispatchHoldSetup(t, []string{beadmeta.HoldMayorLabel}, nil)
		setup.target.DefaultSlingFormula = stringPtr("code-review")
		before := beadCount(t, setup.deps.Store)

		_, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID}, setup.deps, setup.deps.Store)
		var holdErr *DispatchHoldError
		if !errors.As(err, &holdErr) {
			t.Fatalf("DoSling default-formula error = %v, want DispatchHoldError", err)
		}
		if len(holdErr.Held) != 1 || holdErr.Held[0].BeadID != setup.hold.ID || holdErr.Held[0].Hold != beadmeta.HoldMayorLabel {
			t.Fatalf("hold error = %+v, want held [%s on %s]", holdErr.Held, setup.hold.ID, beadmeta.HoldMayorLabel)
		}
		if after := beadCount(t, setup.deps.Store); after != before {
			t.Fatalf("bead count = %d, want %d: the refusal must mint nothing", after, before)
		}
		assertSourceUntouched(t, setup.deps.Store, setup.hold)
	})

	t.Run("graph v2 formula", func(t *testing.T) {
		formulaDir := t.TempDir()
		writeGraphV2ConvoyFormula(t, formulaDir)
		cfg := graphV2SlingTestConfig(t, formulaDir)
		setup := newDispatchHoldSetup(t, []string{beadmeta.HoldExternalLabel}, cfg)
		setup.deps.CityPath = t.TempDir()
		before := beadCount(t, setup.deps.Store)

		_, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID, OnFormula: "graph-work"}, setup.deps, setup.deps.Store)
		var holdErr *DispatchHoldError
		if !errors.As(err, &holdErr) {
			t.Fatalf("DoSling graph-formula error = %v, want DispatchHoldError", err)
		}
		if len(holdErr.Held) != 1 || holdErr.Held[0].BeadID != setup.hold.ID {
			t.Fatalf("hold error = %+v, want held [%s]", holdErr.Held, setup.hold.ID)
		}
		if after := beadCount(t, setup.deps.Store); after != before {
			t.Fatalf("bead count = %d, want %d: the refusal must mint nothing (no workflow, no synthetic convoy)", after, before)
		}
		assertSourceUntouched(t, setup.deps.Store, setup.hold)
	})

	t.Run("stored label is folded to the canonical hold", func(t *testing.T) {
		setup := newDispatchHoldSetup(t, []string{"  Hold:External "}, nil)

		_, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID, OnFormula: "code-review"}, setup.deps, setup.deps.Store)
		var holdErr *DispatchHoldError
		if !errors.As(err, &holdErr) {
			t.Fatalf("DoSling error = %v, want DispatchHoldError", err)
		}
		if holdErr.Held[0].Hold != beadmeta.HoldExternalLabel {
			t.Fatalf("hold error = %+v, want the canonical %q", holdErr.Held, beadmeta.HoldExternalLabel)
		}
	})

	t.Run("unheld bead still pours", func(t *testing.T) {
		setup := newDispatchHoldSetup(t, []string{"needs-mayor", "mysql-cutover"}, nil)

		result, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID, OnFormula: "code-review"}, setup.deps, setup.deps.Store)
		if err != nil {
			t.Fatalf("unheld bead with hold-ish labels must pour as before: %v", err)
		}
		if result.WispRootID == "" {
			t.Error("expected the formula to attach (WispRootID set) for unheld work")
		}
	})
}

// TestSlingDispatchHoldUnresolvedBeadNotFoundIsLeftToExistingGuards pins that
// the hold guard is not a new existence check: a formula sling naming a
// missing bead keeps its existing MissingBeadError, not a hold-shaped error.
func TestSlingDispatchHoldUnresolvedBeadNotFoundIsLeftToExistingGuards(t *testing.T) {
	setup := newDispatchHoldSetup(t, nil, nil)

	_, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: "gas-missing", OnFormula: "code-review"}, setup.deps, setup.deps.Store)
	var missing *MissingBeadError
	if !errors.As(err, &missing) {
		t.Fatalf("DoSling error = %v, want MissingBeadError (the hold guard must not mask existence checks)", err)
	}
}

// TestSlingDispatchHoldOverride is AC-2: --force is the operator's explicit
// override of the hold guard. A forced formula sling over a held bead pours as
// if the hold were not there, and the hold labels ride through unchanged —
// as-typed, not folded or stripped — so whoever releases the hold later still
// sees exactly what was parked. Mandatory validation is preserved under force:
// a bogus formula name still fails at instantiation, it does not turn force
// into a skip-everything flag.
func TestSlingDispatchHoldOverride(t *testing.T) {
	t.Run("forced on-formula pours with labels unchanged", func(t *testing.T) {
		const asTyped = "  Hold:External "
		setup := newDispatchHoldSetup(t, []string{asTyped}, nil)

		result, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID, OnFormula: "code-review", Force: true}, setup.deps, setup.deps.Store)
		if err != nil {
			t.Fatalf("forced sling over held bead must pour: %v", err)
		}
		if result.WispRootID == "" {
			t.Error("forced sling: expected the formula to attach (WispRootID set)")
		}
		got, err := setup.deps.Store.Get(setup.hold.ID)
		if err != nil {
			t.Fatalf("re-reading held source: %v", err)
		}
		if len(got.Labels) != 1 || got.Labels[0] != asTyped {
			t.Errorf("hold labels after forced pour = %q, want the as-typed [%q] preserved unchanged", got.Labels, asTyped)
		}
	})

	t.Run("forced default formula pours", func(t *testing.T) {
		setup := newDispatchHoldSetup(t, []string{beadmeta.HoldMayorLabel}, nil)
		setup.target.DefaultSlingFormula = stringPtr("code-review")

		result, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID, Force: true}, setup.deps, setup.deps.Store)
		if err != nil {
			t.Fatalf("forced default-formula sling over held bead must pour: %v", err)
		}
		if result.WispRootID == "" {
			t.Error("forced default-formula sling: expected the formula to attach")
		}
	})

	t.Run("forced graph v2 formula pours", func(t *testing.T) {
		formulaDir := t.TempDir()
		writeGraphV2ConvoyFormula(t, formulaDir)
		cfg := graphV2SlingTestConfig(t, formulaDir)
		setup := newDispatchHoldSetup(t, []string{beadmeta.HoldExternalLabel}, cfg)
		setup.deps.CityPath = t.TempDir()

		result, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID, OnFormula: "graph-work", Force: true}, setup.deps, setup.deps.Store)
		if err != nil {
			t.Fatalf("forced graph-formula sling over held bead must pour: %v", err)
		}
		if result.WorkflowID == "" {
			t.Errorf("forced graph-formula sling: expected a graph workflow launch (WorkflowID set), got result %+v", result)
		}
		got, err := setup.deps.Store.Get(setup.hold.ID)
		if err != nil {
			t.Fatalf("re-reading held source: %v", err)
		}
		if len(got.Labels) != 1 || got.Labels[0] != beadmeta.HoldExternalLabel {
			t.Errorf("hold labels after forced graph pour = %q, want [%q] preserved unchanged", got.Labels, beadmeta.HoldExternalLabel)
		}
	})

	t.Run("force does not skip formula validation", func(t *testing.T) {
		setup := newDispatchHoldSetup(t, []string{beadmeta.HoldExternalLabel}, nil)

		_, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID, OnFormula: "nonexistent-formula", Force: true}, setup.deps, setup.deps.Store)
		if err == nil {
			t.Fatal("forced sling with a nonexistent formula must still fail at instantiation; force overrides the hold, not validation")
		}
		var holdErr *DispatchHoldError
		if errors.As(err, &holdErr) {
			t.Fatalf("forced sling must not be refused on the hold: %v", err)
		}
	})
}

// TestSlingDispatchHoldErrorDeterministicOrder pins the error text: held inputs
// are named in sorted ID order whatever order they were collected in, and a
// container-level refusal names its container.
func TestSlingDispatchHoldErrorDeterministicOrder(t *testing.T) {
	err := &DispatchHoldError{
		ContainerID: "CV-9",
		Held: []HeldInput{
			{BeadID: "gas-3", Hold: beadmeta.HoldMayorLabel},
			{BeadID: "gas-1", Hold: beadmeta.HoldExternalLabel},
			{BeadID: "gas-2", Hold: beadmeta.HoldExternalLabel},
		},
	}
	msg := err.Error()
	wantOrder := []string{"gas-1", "gas-2", "gas-3"}
	last := -1
	for _, id := range wantOrder {
		at := strings.Index(msg, id)
		if at < 0 {
			t.Fatalf("error %q does not name held input %s", msg, id)
		}
		if at < last {
			t.Fatalf("error %q names held inputs out of sorted order: %s appears after an earlier-positioned input", msg, id)
		}
		last = at
	}
	if !strings.Contains(msg, "CV-9") {
		t.Errorf("error %q does not name the container CV-9", msg)
	}
}
