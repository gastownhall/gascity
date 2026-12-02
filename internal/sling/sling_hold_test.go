package sling

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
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

// TestSlingDispatchHoldWarnings is AC-3: paths that only observe or re-stamp
// keep their existing behavior on held work, with the hold visible as a
// warning. Plain routing still routes a held bead, an already-routed held bead
// still reads idempotent, a dry-run preview still previews — each with a
// warning naming the bead and the hold, and the dry-run writes nothing. Plain
// batches route held children and a held container alike with warnings.
func TestSlingDispatchHoldWarnings(t *testing.T) {
	hasHoldWarning := func(warnings []string, beadID, hold string) bool {
		for _, w := range warnings {
			if strings.Contains(w, beadID) && strings.Contains(w, hold) {
				return true
			}
		}
		return false
	}

	t.Run("plain single routes a held bead with a warning", func(t *testing.T) {
		setup := newDispatchHoldSetup(t, []string{beadmeta.HoldExternalLabel}, nil)
		// No formula on the target and no --on: this is a plain route.

		result, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID}, setup.deps, setup.deps.Store)
		if err != nil {
			t.Fatalf("plain sling over a held bead must keep routing: %v", err)
		}
		if result.Method != "bead" {
			t.Errorf("Method = %q, want bead (plain routing continues)", result.Method)
		}
		if !hasHoldWarning(result.BeadWarnings, setup.hold.ID, beadmeta.HoldExternalLabel) {
			t.Errorf("BeadWarnings = %q, want a hold warning naming %s on %s", result.BeadWarnings, setup.hold.ID, beadmeta.HoldExternalLabel)
		}
	})

	t.Run("already-routed held bead stays idempotent with a warning", func(t *testing.T) {
		setup := newDispatchHoldSetup(t, []string{beadmeta.HoldMayorLabel}, nil)
		if err := setup.deps.Store.Update(setup.hold.ID, beads.UpdateOpts{
			Metadata: map[string]string{"gc.routed_to": "reviewer"},
		}); err != nil {
			t.Fatalf("stamping route: %v", err)
		}
		routed, err := setup.deps.Store.Get(setup.hold.ID)
		if err != nil {
			t.Fatalf("re-reading routed bead: %v", err)
		}
		setup.hold = routed

		result, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID, NoConvoy: true}, setup.deps, setup.deps.Store)
		if err != nil {
			t.Fatalf("plain sling over routed held bead: %v", err)
		}
		if !result.Idempotent {
			t.Errorf("Idempotent = false, want true (held work that is already routed stays a settled no-op)")
		}
		if !hasHoldWarning(result.BeadWarnings, setup.hold.ID, beadmeta.HoldMayorLabel) {
			t.Errorf("BeadWarnings = %q, want a hold warning naming %s on %s", result.BeadWarnings, setup.hold.ID, beadmeta.HoldMayorLabel)
		}
	})

	t.Run("dry-run formula preview warns and writes nothing", func(t *testing.T) {
		setup := newDispatchHoldSetup(t, []string{beadmeta.HoldExternalLabel}, nil)
		before := beadCount(t, setup.deps.Store)

		result, err := DoSling(SlingOpts{Target: setup.target, BeadOrFormula: setup.hold.ID, OnFormula: "code-review", DryRun: true}, setup.deps, setup.deps.Store)
		if err != nil {
			t.Fatalf("dry-run over a held bead must preview, not refuse: %v", err)
		}
		if !result.DryRun {
			t.Errorf("DryRun = false, want true")
		}
		if !hasHoldWarning(result.BeadWarnings, setup.hold.ID, beadmeta.HoldExternalLabel) {
			t.Errorf("BeadWarnings = %q, want a hold warning naming %s on %s", result.BeadWarnings, setup.hold.ID, beadmeta.HoldExternalLabel)
		}
		if after := beadCount(t, setup.deps.Store); after != before {
			t.Fatalf("bead count = %d, want %d: a dry run must write nothing", after, before)
		}
		assertSourceUntouched(t, setup.deps.Store, setup.hold)
	})

	t.Run("plain batch routes held children with warnings", func(t *testing.T) {
		store := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "convoy", Type: "convoy", Status: "open"},
			{ID: "held-child", Title: "held", Type: "task", Status: "open", ParentID: "CV-1", Labels: []string{beadmeta.HoldExternalLabel}},
			{ID: "plain-child", Title: "plain", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		deps = withStore(deps, store)

		result, err := DoSlingBatch(SlingOpts{Target: config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)}, BeadOrFormula: "CV-1"}, deps, store)
		if err != nil {
			t.Fatalf("plain batch with a held child must keep routing: %v", err)
		}
		if result.Routed != 2 {
			t.Errorf("Routed = %d, want 2 (plain routing continues on held children)", result.Routed)
		}
		if !hasHoldWarning(result.BeadWarnings, "held-child", beadmeta.HoldExternalLabel) {
			t.Errorf("BeadWarnings = %q, want a hold warning naming held-child", result.BeadWarnings)
		}
	})

	t.Run("plain batch on a held container warns and routes children", func(t *testing.T) {
		store := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "held convoy", Type: "convoy", Status: "open", Labels: []string{beadmeta.HoldMayorLabel}},
			{ID: "plain-child", Title: "plain", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		deps = withStore(deps, store)

		result, err := DoSlingBatch(SlingOpts{Target: config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)}, BeadOrFormula: "CV-1"}, deps, store)
		if err != nil {
			t.Fatalf("plain batch on a held container must keep routing: %v", err)
		}
		if result.Routed != 1 {
			t.Errorf("Routed = %d, want 1", result.Routed)
		}
		if !hasHoldWarning(result.BeadWarnings, "CV-1", beadmeta.HoldMayorLabel) {
			t.Errorf("BeadWarnings = %q, want a hold warning naming the held container CV-1", result.BeadWarnings)
		}
	})

	t.Run("formula batch dry-run on a held container warns and writes nothing", func(t *testing.T) {
		store := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "held convoy", Type: "convoy", Status: "open", Labels: []string{beadmeta.HoldExternalLabel}},
			{ID: "plain-child", Title: "plain", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		deps = withStore(deps, store)

		result, err := DoSlingBatch(SlingOpts{
			Target:        config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
			BeadOrFormula: "CV-1",
			OnFormula:     "code-review",
			DryRun:        true,
		}, deps, store)
		if err != nil {
			t.Fatalf("dry-run formula batch on a held container must preview: %v", err)
		}
		if !result.DryRun {
			t.Errorf("DryRun = false, want true")
		}
		if !hasHoldWarning(result.BeadWarnings, "CV-1", beadmeta.HoldExternalLabel) {
			t.Errorf("BeadWarnings = %q, want a hold warning naming the held container CV-1", result.BeadWarnings)
		}
		if len(runner.calls) != 0 {
			t.Fatalf("runner calls = %#v, want none for a dry-run", runner.calls)
		}
	})
}

// holdLabelInjectingStore wraps a store, either injecting a hold label into
// List rows (listingOnly) or into Get results (freshOnly), so a batch's two
// hold observations can be tested apart: the listing classification sees one
// view and the per-child fresh read sees the other.
type holdLabelInjectingStore struct {
	beads.Store
	listingOnly bool
	onID        string
	hold        string
}

func (s holdLabelInjectingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	rows, err := s.Store.List(q)
	if err != nil {
		return nil, err
	}
	if !s.listingOnly {
		return rows, nil
	}
	for i := range rows {
		if rows[i].ID == s.onID {
			rows[i].Labels = append(rows[i].Labels, s.hold)
		}
	}
	return rows, nil
}

func (s holdLabelInjectingStore) Get(id string) (beads.Bead, error) {
	b, err := s.Store.Get(id)
	if err != nil {
		return beads.Bead{}, err
	}
	if s.listingOnly || id != s.onID {
		return b, nil
	}
	b.Labels = append(b.Labels, s.hold)
	return b, nil
}

// TestSlingDispatchHoldBatch is AC-4: a non-forced v1 formula batch over a
// convoy skips its held open children with warnings while eligible siblings
// proceed, and the outcome counts are correct. A held child's existing
// attachment cannot block its siblings, a hold that appears only in the fresh
// per-child read skips that child, a hold that appears only in the listing
// excludes the child up front, and a convoy whose children are all held is
// not an error — nothing is eligible, nothing is poured.
func TestSlingDispatchHoldBatch(t *testing.T) {
	newBatchDeps := func(t *testing.T, store beads.Store) SlingDeps {
		t.Helper()
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		return withStore(deps, store)
	}
	batchOpts := func(containerID string) SlingOpts {
		return SlingOpts{
			Target:        config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
			BeadOrFormula: containerID,
			OnFormula:     "code-review",
		}
	}
	hasHoldWarningFor := func(warnings []string, id string) bool {
		for _, w := range warnings {
			if strings.Contains(w, id) {
				return true
			}
		}
		return false
	}

	t.Run("held children are skipped, siblings proceed", func(t *testing.T) {
		store := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "convoy", Type: "convoy", Status: "open"},
			{ID: "held-1", Title: "held", Type: "task", Status: "open", ParentID: "CV-1", Labels: []string{beadmeta.HoldExternalLabel}},
			{ID: "plain-1", Title: "plain", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		deps := newBatchDeps(t, store)

		result, err := DoSlingBatch(batchOpts("CV-1"), deps, store)
		if err != nil {
			t.Fatalf("formula batch with a held child must proceed: %v", err)
		}
		if result.Routed != 1 || result.Failed != 0 {
			t.Errorf("Routed = %d, Failed = %d, want 1/0 (the eligible sibling proceeds)", result.Routed, result.Failed)
		}
		if result.Skipped != 1 || result.HeldCt != 1 {
			t.Errorf("Skipped = %d, HeldCt = %d, want 1/1 (the held child is counted as skipped-held)", result.Skipped, result.HeldCt)
		}
		if !hasHoldWarningFor(result.BeadWarnings, "held-1") {
			t.Errorf("BeadWarnings = %q, want a hold warning naming held-1", result.BeadWarnings)
		}
		var heldChild, plainChild *SlingChildResult
		for i := range result.Children {
			switch result.Children[i].BeadID {
			case "held-1":
				heldChild = &result.Children[i]
			case "plain-1":
				plainChild = &result.Children[i]
			}
		}
		if heldChild == nil || !heldChild.Skipped {
			t.Errorf("held child result = %+v, want recorded Skipped", heldChild)
		}
		if plainChild == nil || !plainChild.Routed {
			t.Errorf("plain child result = %+v, want Routed (formula attached)", plainChild)
		}
	})

	t.Run("all children held is not an error", func(t *testing.T) {
		store := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "convoy", Type: "convoy", Status: "open"},
			{ID: "held-1", Title: "held", Type: "task", Status: "open", ParentID: "CV-1", Labels: []string{beadmeta.HoldMayorLabel}},
			{ID: "held-2", Title: "held", Type: "task", Status: "open", ParentID: "CV-1", Labels: []string{beadmeta.HoldExternalLabel}},
		}, nil)
		deps := newBatchDeps(t, store)

		result, err := DoSlingBatch(batchOpts("CV-1"), deps, store)
		if err != nil {
			t.Fatalf("a convoy whose children are all held must not error: %v", err)
		}
		if result.Routed != 0 || result.Failed != 0 {
			t.Errorf("Routed = %d, Failed = %d, want 0/0", result.Routed, result.Failed)
		}
		if result.HeldCt != 2 || result.Skipped != 2 {
			t.Errorf("HeldCt = %d, Skipped = %d, want 2/2", result.HeldCt, result.Skipped)
		}
	})

	t.Run("a hold that appears only in the fresh read skips that child", func(t *testing.T) {
		base := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "convoy", Type: "convoy", Status: "open"},
			{ID: "late-held", Title: "late", Type: "task", Status: "open", ParentID: "CV-1"},
			{ID: "plain-1", Title: "plain", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		store := holdLabelInjectingStore{Store: base, onID: "late-held", hold: beadmeta.HoldExternalLabel}
		deps := newBatchDeps(t, base)

		result, err := DoSlingBatch(batchOpts("CV-1"), deps, store)
		if err != nil {
			t.Fatalf("formula batch with a late-held child must proceed: %v", err)
		}
		if result.Routed != 1 {
			t.Errorf("Routed = %d, want 1 (the sibling proceeds)", result.Routed)
		}
		if result.HeldCt != 1 {
			t.Errorf("HeldCt = %d, want 1 (the fresh-read hold skips the child)", result.HeldCt)
		}
		if !hasHoldWarningFor(result.BeadWarnings, "late-held") {
			t.Errorf("BeadWarnings = %q, want a hold warning naming late-held", result.BeadWarnings)
		}
	})

	t.Run("a hold that appears only in the listing excludes the child up front", func(t *testing.T) {
		base := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "convoy", Type: "convoy", Status: "open"},
			{ID: "stale-held", Title: "stale", Type: "task", Status: "open", ParentID: "CV-1"},
			{ID: "plain-1", Title: "plain", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		store := holdLabelInjectingStore{Store: base, listingOnly: true, onID: "stale-held", hold: beadmeta.HoldMayorLabel}
		deps := newBatchDeps(t, base)

		result, err := DoSlingBatch(batchOpts("CV-1"), deps, store)
		if err != nil {
			t.Fatalf("formula batch whose listing shows a held child must proceed: %v", err)
		}
		if result.Routed != 1 {
			t.Errorf("Routed = %d, want 1 (the sibling proceeds)", result.Routed)
		}
		if result.HeldCt != 1 {
			t.Errorf("HeldCt = %d, want 1 (the listing hold excludes the child)", result.HeldCt)
		}
		if result.Failed != 0 {
			t.Errorf("Failed = %d, want 0 (an excluded child never reaches attachment checks)", result.Failed)
		}
	})

	t.Run("a held child's live attachment does not block siblings", func(t *testing.T) {
		store := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "convoy", Type: "convoy", Status: "open"},
			{ID: "held-1", Title: "held", Type: "task", Status: "open", ParentID: "CV-1", Labels: []string{beadmeta.HoldExternalLabel}},
			{ID: "MOL-1", Title: "live molecule", Type: "molecule", Status: "open", ParentID: "held-1"},
			{ID: "plain-1", Title: "plain", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		deps := newBatchDeps(t, store)

		result, err := DoSlingBatch(batchOpts("CV-1"), deps, store)
		if err != nil {
			t.Fatalf("a held child's attachment must not fail the batch: %v", err)
		}
		if result.Routed != 1 || result.Failed != 0 {
			t.Errorf("Routed = %d, Failed = %d, want 1/0 (the sibling attaches)", result.Routed, result.Failed)
		}
		if result.HeldCt != 1 {
			t.Errorf("HeldCt = %d, want 1", result.HeldCt)
		}
	})

	t.Run("forced batch pours over held children", func(t *testing.T) {
		store := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "convoy", Type: "convoy", Status: "open"},
			{ID: "held-1", Title: "held", Type: "task", Status: "open", ParentID: "CV-1", Labels: []string{beadmeta.HoldExternalLabel}},
			{ID: "plain-1", Title: "plain", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		deps := newBatchDeps(t, store)
		opts := batchOpts("CV-1")
		opts.Force = true

		result, err := DoSlingBatch(opts, deps, store)
		if err != nil {
			t.Fatalf("forced batch over held children must pour: %v", err)
		}
		if result.Routed != 2 {
			t.Errorf("Routed = %d, want 2 (force pours over held children too)", result.Routed)
		}
		if result.HeldCt != 0 {
			t.Errorf("HeldCt = %d, want 0 under force", result.HeldCt)
		}
	})

	t.Run("plain batch still routes held children", func(t *testing.T) {
		store := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "convoy", Type: "convoy", Status: "open"},
			{ID: "held-1", Title: "held", Type: "task", Status: "open", ParentID: "CV-1", Labels: []string{beadmeta.HoldExternalLabel}},
			{ID: "plain-1", Title: "plain", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		deps := newBatchDeps(t, store)
		opts := SlingOpts{Target: config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)}, BeadOrFormula: "CV-1"}

		result, err := DoSlingBatch(opts, deps, store)
		if err != nil {
			t.Fatalf("plain batch must keep routing held children: %v", err)
		}
		if result.Routed != 2 {
			t.Errorf("Routed = %d, want 2 (plain routing ignores the hold dimension)", result.Routed)
		}
		if result.HeldCt != 0 {
			t.Errorf("HeldCt = %d, want 0 (no formula, no hold gating)", result.HeldCt)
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

// newConvoyHoldFixture builds graph.v2 sling deps over a mem store holding one
// convoy whose single tracked member carries labels and status, so a convoy
// launch's hold guard can be exercised per member state.
func newConvoyHoldFixture(t *testing.T, memberStatus string, memberLabels []string) (SlingDeps, beads.Bead, beads.Bead) {
	t.Helper()
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	runner := newFakeRunner()
	deps := testDeps(cfg, runtime.NewFake(), runner.run)
	convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("creating convoy: %v", err)
	}
	member, err := deps.Store.Create(beads.Bead{
		Title:  "member",
		Type:   "task",
		Status: memberStatus,
		Labels: memberLabels,
	})
	if err != nil {
		t.Fatalf("creating convoy member: %v", err)
	}
	if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, convoy.ID, member.ID); err != nil {
		t.Fatalf("tracking member in convoy: %v", err)
	}
	if memberStatus != "open" {
		// Create always stores an open bead, so a terminal fixture member is
		// closed after tracking it.
		if err := deps.Store.Close(member.ID); err != nil {
			t.Fatalf("closing fixture member: %v", err)
		}
	}
	return deps, convoy, member
}

// TestSlingDispatchHoldConvoy is AC-5: a non-forced formula batch over a held
// container, and a non-forced graph.v2 launch whose input convoy carries a
// held nonterminal member, fail as a unit before any write, identifying the
// held inputs. A terminal held member does not block the launch, and --force
// pours over held members with their labels unchanged.
func TestSlingDispatchHoldConvoy(t *testing.T) {
	t.Run("held container refuses the whole v1 formula batch", func(t *testing.T) {
		store := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "convoy", Type: "convoy", Status: "open", Labels: []string{beadmeta.HoldExternalLabel}},
			{ID: "child-1", Title: "child", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		runner := newFakeRunner()
		deps := withStore(testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run), store)
		before := beadCount(t, store)

		_, err := DoSlingBatch(SlingOpts{
			Target:        config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
			BeadOrFormula: "CV-1",
			OnFormula:     "code-review",
		}, deps, store)
		var holdErr *DispatchHoldError
		if !errors.As(err, &holdErr) {
			t.Fatalf("DoSlingBatch error = %v, want DispatchHoldError", err)
		}
		if holdErr.ContainerID != "CV-1" {
			t.Errorf("ContainerID = %q, want CV-1 (the refusal covers the container as a whole)", holdErr.ContainerID)
		}
		if len(holdErr.Held) != 1 || holdErr.Held[0].BeadID != "CV-1" || holdErr.Held[0].Hold != beadmeta.HoldExternalLabel {
			t.Errorf("hold error = %+v, want held [CV-1 on %s]", holdErr.Held, beadmeta.HoldExternalLabel)
		}
		if after := beadCount(t, store); after != before {
			t.Fatalf("bead count = %d, want %d: the refusal must mint nothing (no wisp, no child writes)", after, before)
		}
		child, err := store.Get("child-1")
		if err != nil {
			t.Fatal(err)
		}
		if got := child.Metadata["gc.routed_to"]; got != "" {
			t.Errorf("child-1 gc.routed_to = %q, want empty: no sibling may be poured from a held container", got)
		}
	})

	t.Run("held member refuses the graph v2 launch as a unit", func(t *testing.T) {
		deps, convoy, member := newConvoyHoldFixture(t, "open", []string{beadmeta.HoldMayorLabel})
		before := beadCount(t, deps.Store)

		_, err := DoSlingBatch(SlingOpts{
			Target:        config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
			BeadOrFormula: convoy.ID,
			OnFormula:     "graph-work",
		}, deps, deps.Store)
		var holdErr *DispatchHoldError
		if !errors.As(err, &holdErr) {
			t.Fatalf("DoSlingBatch error = %v, want DispatchHoldError", err)
		}
		if len(holdErr.Held) != 1 || holdErr.Held[0].BeadID != member.ID || holdErr.Held[0].Hold != beadmeta.HoldMayorLabel {
			t.Fatalf("hold error = %+v, want held [%s on %s]", holdErr.Held, member.ID, beadmeta.HoldMayorLabel)
		}
		if holdErr.ContainerID != convoy.ID {
			t.Errorf("ContainerID = %q, want %q (the launch is refused for the convoy as a unit)", holdErr.ContainerID, convoy.ID)
		}
		if after := beadCount(t, deps.Store); after != before {
			t.Fatalf("bead count = %d, want %d: the refusal must launch no workflow", after, before)
		}
		assertSourceUntouched(t, deps.Store, member)
	})

	t.Run("terminal held member does not block the launch", func(t *testing.T) {
		deps, convoy, _ := newConvoyHoldFixture(t, "closed", []string{beadmeta.HoldExternalLabel})

		result, err := DoSlingBatch(SlingOpts{
			Target:        config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
			BeadOrFormula: convoy.ID,
			OnFormula:     "graph-work",
		}, deps, deps.Store)
		if err != nil {
			t.Fatalf("a terminal held member must not block the launch: %v", err)
		}
		if result.WorkflowID == "" {
			t.Errorf("result = %+v, want a launched workflow", result)
		}
	})

	t.Run("forced graph launch pours over held members", func(t *testing.T) {
		deps, convoy, member := newConvoyHoldFixture(t, "open", []string{beadmeta.HoldMayorLabel})

		result, err := DoSlingBatch(SlingOpts{
			Target:        config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
			BeadOrFormula: convoy.ID,
			OnFormula:     "graph-work",
			Force:         true,
		}, deps, deps.Store)
		if err != nil {
			t.Fatalf("a forced launch must pour over held members: %v", err)
		}
		if result.WorkflowID == "" {
			t.Errorf("result = %+v, want a launched workflow", result)
		}
		got, err := deps.Store.Get(member.ID)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(got.Labels, ",") != strings.Join(member.Labels, ",") {
			t.Errorf("member labels = %q, want unchanged %q", got.Labels, member.Labels)
		}
	})
}

// flakyGetStore wraps a store, failing Get for one bead ID once its allowed
// successful reads are used up, so a guard that reads later than an earlier
// check sees the failure.
type flakyGetStore struct {
	beads.Store
	onID    string
	okReads int
}

func (s *flakyGetStore) Get(id string) (beads.Bead, error) {
	if id == s.onID {
		if s.okReads <= 0 {
			return beads.Bead{}, fmt.Errorf("simulated read failure")
		}
		s.okReads--
	}
	return s.Store.Get(id)
}

// depListFailingStore wraps a store, failing DepList for one bead ID.
type depListFailingStore struct {
	beads.Store
	onID string
}

func (s *depListFailingStore) DepList(id, direction string) ([]beads.Dep, error) {
	if id == s.onID {
		return nil, fmt.Errorf("simulated dependency read failure")
	}
	return s.Store.DepList(id, direction)
}

// TestSlingDispatchHoldReadFailure is AC-6: a non-forced formula sling whose
// required hold-state read fails reports the failure and never pours the
// affected input — a single sling refuses with the typed probe error, a batch
// child's fresh-read failure fails that child while siblings proceed, and a
// graph.v2 launch whose convoy membership cannot be listed, or that tracks a
// member no class can resolve, is refused as a unit.
func TestSlingDispatchHoldReadFailure(t *testing.T) {
	t.Run("guard read failure refuses the single sling", func(t *testing.T) {
		base := beads.NewMemStore()
		source, err := base.Create(beads.Bead{Title: "source", Type: "task", Status: "open"})
		if err != nil {
			t.Fatalf("creating source bead: %v", err)
		}
		wrapped := &flakyGetStore{Store: base, onID: source.ID, okReads: 1}
		runner := newFakeRunner()
		deps := withStore(testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run), wrapped)
		before := beadCount(t, base)

		_, err = DoSling(SlingOpts{
			Target:        config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
			BeadOrFormula: source.ID,
			OnFormula:     "code-review",
		}, deps, deps.Store)
		var probeErr *HoldProbeError
		if !errors.As(err, &probeErr) {
			t.Fatalf("DoSling error = %v, want HoldProbeError", err)
		}
		if probeErr.BeadID != source.ID {
			t.Errorf("probe error BeadID = %q, want %q", probeErr.BeadID, source.ID)
		}
		if !strings.Contains(err.Error(), source.ID) {
			t.Errorf("error %q must name the bead it could not read", err.Error())
		}
		if after := beadCount(t, base); after != before {
			t.Fatalf("bead count = %d, want %d: a failed hold read must pour nothing", after, before)
		}
	})

	t.Run("batch child fresh-read failure fails the child, siblings proceed", func(t *testing.T) {
		base := beads.NewMemStoreFrom(0, []beads.Bead{
			{ID: "CV-1", Title: "convoy", Type: "convoy", Status: "open"},
			{ID: "flaky-1", Title: "flaky", Type: "task", Status: "open", ParentID: "CV-1"},
			{ID: "plain-1", Title: "plain", Type: "task", Status: "open", ParentID: "CV-1"},
		}, nil)
		wrapped := &flakyGetStore{Store: base, onID: "flaky-1", okReads: 0}
		runner := newFakeRunner()
		deps := withStore(testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run), wrapped)

		result, err := DoSlingBatch(SlingOpts{
			Target:        config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
			BeadOrFormula: "CV-1",
			OnFormula:     "code-review",
		}, deps, wrapped)
		var probeErr *HoldProbeError
		if !errors.As(err, &probeErr) {
			t.Fatalf("DoSlingBatch error = %v, want HoldProbeError in the batch error", err)
		}
		if probeErr.BeadID != "flaky-1" {
			t.Errorf("probe error BeadID = %q, want flaky-1", probeErr.BeadID)
		}
		if result.Routed != 1 || result.Failed != 1 {
			t.Errorf("Routed = %d, Failed = %d, want 1/1 (the sibling proceeds)", result.Routed, result.Failed)
		}
		var flaky, plain *SlingChildResult
		for i := range result.Children {
			switch result.Children[i].BeadID {
			case "flaky-1":
				flaky = &result.Children[i]
			case "plain-1":
				plain = &result.Children[i]
			}
		}
		if flaky == nil || !flaky.Failed || !strings.Contains(flaky.FailReason, "flaky-1") {
			t.Errorf("flaky child result = %+v, want Failed with the read failure naming flaky-1", flaky)
		}
		if plain == nil || !plain.Routed {
			t.Errorf("plain child result = %+v, want Routed", plain)
		}
	})

	t.Run("convoy membership listing failure refuses the launch", func(t *testing.T) {
		formulaDir := t.TempDir()
		writeGraphV2ConvoyFormula(t, formulaDir)
		cfg := graphV2SlingTestConfig(t, formulaDir)
		base := beads.NewMemStore()
		convoy, err := base.Create(beads.Bead{Title: "convoy", Type: "convoy"})
		if err != nil {
			t.Fatalf("creating convoy: %v", err)
		}
		member, err := base.Create(beads.Bead{Title: "member", Type: "task", Status: "open"})
		if err != nil {
			t.Fatalf("creating member: %v", err)
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(base)}, convoy.ID, member.ID); err != nil {
			t.Fatalf("tracking member: %v", err)
		}
		wrapped := &depListFailingStore{Store: base, onID: convoy.ID}
		runner := newFakeRunner()
		deps := withStore(testDeps(cfg, runtime.NewFake(), runner.run), wrapped)
		before := beadCount(t, base)

		_, err = DoSlingBatch(SlingOpts{
			Target:        config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
			BeadOrFormula: convoy.ID,
			OnFormula:     "graph-work",
		}, deps, deps.Store)
		var probeErr *HoldProbeError
		if !errors.As(err, &probeErr) {
			t.Fatalf("DoSlingBatch error = %v, want HoldProbeError", err)
		}
		if probeErr.BeadID != convoy.ID {
			t.Errorf("probe error BeadID = %q, want %q", probeErr.BeadID, convoy.ID)
		}
		if after := beadCount(t, base); after != before {
			t.Fatalf("bead count = %d, want %d: an unlistable convoy must launch no workflow", after, before)
		}
	})

	t.Run("unresolved convoy member refuses the launch", func(t *testing.T) {
		formulaDir := t.TempDir()
		writeGraphV2ConvoyFormula(t, formulaDir)
		cfg := graphV2SlingTestConfig(t, formulaDir)
		base := beads.NewMemStore()
		convoy, err := base.Create(beads.Bead{Title: "convoy", Type: "convoy"})
		if err != nil {
			t.Fatalf("creating convoy: %v", err)
		}
		if err := base.DepAdd(convoy.ID, "gas-404", "tracks"); err != nil {
			t.Fatalf("adding dangling tracks dep: %v", err)
		}
		runner := newFakeRunner()
		deps := withStore(testDeps(cfg, runtime.NewFake(), runner.run), base)
		before := beadCount(t, base)

		_, err = DoSlingBatch(SlingOpts{
			Target:        config.Agent{Name: "reviewer", MaxActiveSessions: intPtr(1)},
			BeadOrFormula: convoy.ID,
			OnFormula:     "graph-work",
		}, deps, deps.Store)
		var probeErr *HoldProbeError
		if !errors.As(err, &probeErr) {
			t.Fatalf("DoSlingBatch error = %v, want HoldProbeError", err)
		}
		if probeErr.BeadID != "gas-404" {
			t.Errorf("probe error BeadID = %q, want gas-404 (the member that cannot be resolved)", probeErr.BeadID)
		}
		if after := beadCount(t, base); after != before {
			t.Fatalf("bead count = %d, want %d: an unresolvable member must launch no workflow", after, before)
		}
	})
}
