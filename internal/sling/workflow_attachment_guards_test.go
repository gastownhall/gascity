package sling

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// requireRetryKeepsOneRoot asserts a non-forced retry left exactly the first
// root live and either refused with a conflict naming it or reported it as an
// idempotent result.
func requireRetryKeepsOneRoot(t *testing.T, store beads.Store, firstRoot string, result SlingResult, err error) {
	t.Helper()
	if live := liveGraphV2Roots(t, store); len(live) != 1 || live[0].ID != firstRoot {
		t.Fatalf("live graph roots after retry = %+v, want only %s", live, firstRoot)
	}
	if err == nil {
		if result.WorkflowID != firstRoot {
			t.Fatalf("retry result WorkflowID = %q, want the existing root %s", result.WorkflowID, firstRoot)
		}
		return
	}
	var conflict *sourceworkflow.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("retry error = %v, want a ConflictError naming %s", err, firstRoot)
	}
	if len(conflict.WorkflowIDs) != 1 || conflict.WorkflowIDs[0] != firstRoot {
		t.Fatalf("conflict WorkflowIDs = %v, want [%s]", conflict.WorkflowIDs, firstRoot)
	}
}

// TestWorkflowAttachmentBatchDedupe pins #8707's dedupe half: a non-forced
// retry of the same formula against an input whose convoy-first root is still
// live never mints a second root, whether the input is one bead or a convoy.
func TestWorkflowAttachmentBatchDedupe(t *testing.T) {
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	t.Run("single bead", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		opts := SlingOpts{Target: a, BeadOrFormula: source.ID, OnFormula: "graph-work"}
		first, err := DoSling(opts, deps, deps.Store)
		if err != nil || first.WorkflowID == "" {
			t.Fatalf("first DoSling = %+v, %v; want a launched root", first, err)
		}
		retry, err := DoSling(opts, deps, deps.Store)
		requireRetryKeepsOneRoot(t, deps.Store, first.WorkflowID, retry, err)
	})

	t.Run("convoy batch", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
		if err != nil {
			t.Fatal(err)
		}
		child, err := deps.Store.Create(beads.Bead{Title: "child", Type: "task"})
		if err != nil {
			t.Fatal(err)
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, convoy.ID, child.ID); err != nil {
			t.Fatal(err)
		}
		opts := SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}
		first, err := DoSlingBatch(opts, deps, deps.Store)
		if err != nil || first.WorkflowID == "" {
			t.Fatalf("first DoSlingBatch = %+v, %v; want a launched root", first, err)
		}
		retry, err := DoSlingBatch(opts, deps, deps.Store)
		requireRetryKeepsOneRoot(t, deps.Store, first.WorkflowID, retry, err)

		// An independent input of the same formula still launches.
		other, err := deps.Store.Create(beads.Bead{Title: "independent", Type: "task", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		launched, err := DoSling(SlingOpts{Target: a, BeadOrFormula: other.ID, OnFormula: "graph-work"}, deps, deps.Store)
		if err != nil || launched.WorkflowID == "" || launched.WorkflowID == first.WorkflowID {
			t.Fatalf("independent DoSling = %+v, %v; want its own root", launched, err)
		}
	})

	t.Run("batch child with a convoy-first root", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		child, err := deps.Store.Create(beads.Bead{Title: "child", Type: "task", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		synthetic, err := deps.Store.Create(beads.Bead{Title: "input", Type: "convoy", Metadata: map[string]string{"gc.synthetic": "true"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, synthetic.ID, child.ID); err != nil {
			t.Fatal(err)
		}
		existing := trackedGraphV2Root(t, deps.Store, synthetic.ID, "graph-work", "open")
		opts := SlingOpts{Target: a, BeadOrFormula: child.ID, OnFormula: "graph-work"}
		retry, err := attachBatchFormula(context.Background(), opts, deps, child, a, "graph-work", "formula", "batch-on", true)
		requireRetryKeepsOneRoot(t, deps.Store, existing.ID, retry, err)
	})
}

// launchConvoyFirst launches graph-work on a fresh bead and returns the bead,
// the root and the root's synthetic input convoy.
func launchConvoyFirst(t *testing.T, deps SlingDeps) (beads.Bead, beads.Bead, string) {
	t.Helper()
	source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := DoSling(SlingOpts{Target: config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, BeadOrFormula: source.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil || first.WorkflowID == "" {
		t.Fatalf("first DoSling = %+v, %v; want a launched root", first, err)
	}
	root, err := deps.Store.Get(first.WorkflowID)
	if err != nil {
		t.Fatal(err)
	}
	convoyID := root.Metadata["gc.input_convoy_id"]
	if convoyID == "" {
		t.Fatalf("root %s has no input convoy; want a convoy-first launch", root.ID)
	}
	return source, root, convoyID
}

// forceRelaunch re-slings graph-work on source with --force.
func forceRelaunch(deps SlingDeps, source beads.Bead) (SlingResult, error) {
	return DoSling(SlingOpts{Target: config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, BeadOrFormula: source.ID, OnFormula: "graph-work", Force: true}, deps, deps.Store)
}

// firstStep returns a non-root member of root's subtree.
func firstStep(t *testing.T, store beads.Store, rootID string) beads.Bead {
	t.Helper()
	members, err := store.ListByMetadata(map[string]string{"gc.root_bead_id": rootID}, 0, beads.WithBothTiers)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.ID != rootID && m.Status == "open" {
			return m
		}
	}
	t.Fatalf("root %s has no open step; members=%+v", rootID, members)
	return beads.Bead{}
}

func requireStatus(t *testing.T, store beads.Store, id, want string) {
	t.Helper()
	got, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != want {
		t.Fatalf("%s status = %q, want %q", id, got.Status, want)
	}
}

// TestWorkflowForceReplacement pins #8707's forced replacement: --force on a
// bead whose same-formula convoy-first root holds no step leaves exactly one
// live root, the replacement, and retires the superseded subtree and the
// synthetic input convoy its launch minted.
func TestWorkflowForceReplacement(t *testing.T) {
	deps := graphV2ConvoyFirstSlingTestConfig(t)
	source, old, oldConvoy := launchConvoyFirst(t, deps)
	step := firstStep(t, deps.Store, old.ID)

	replaced, err := forceRelaunch(deps, source)
	if err != nil || replaced.WorkflowID == "" || replaced.WorkflowID == old.ID {
		t.Fatalf("forced DoSling = %+v, %v; want a new root", replaced, err)
	}
	if live := liveGraphV2Roots(t, deps.Store); len(live) != 1 || live[0].ID != replaced.WorkflowID {
		t.Fatalf("live graph roots = %+v, want only the replacement %s", live, replaced.WorkflowID)
	}
	requireStatus(t, deps.Store, old.ID, "closed")
	requireStatus(t, deps.Store, step.ID, "closed")
	requireStatus(t, deps.Store, oldConvoy, "closed")
}

// interleavingClaimStore claims step the first time the subtree of rootID is
// read after a second workflow root exists: a worker claiming the superseded
// root's step while the replacement is being minted.
type interleavingClaimStore struct {
	beads.Store
	rootID, step string
	claimed      bool
}

func (s *interleavingClaimStore) ListByMetadata(filters map[string]string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	if !s.claimed && filters["gc.root_bead_id"] == s.rootID {
		roots, err := s.Store.ListByMetadata(map[string]string{"gc.kind": "workflow"}, 0, beads.WithBothTiers)
		if err != nil {
			return nil, err
		}
		if len(roots) > 1 {
			s.claimed = true
			inProgress := "in_progress"
			if err := s.Update(s.step, beads.UpdateOpts{Status: &inProgress}); err != nil {
				return nil, err
			}
		}
	}
	return s.Store.ListByMetadata(filters, limit, opts...)
}

// subtreeReadFailStore fails every read of rootID's subtree.
type subtreeReadFailStore struct {
	beads.Store
	rootID string
}

func (s subtreeReadFailStore) ListByMetadata(filters map[string]string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	if filters["gc.root_bead_id"] == s.rootID {
		return nil, errors.New("subtree read refused")
	}
	return s.Store.ListByMetadata(filters, limit, opts...)
}

// TestWorkflowForceClaimInterleaving pins #8707's exclusion: --force never
// closes a held step nor leaves a second live root, whether the step was held
// before the relaunch or claimed while the replacement was minted, and an
// unreadable superseded subtree refuses the replacement with an error.
func TestWorkflowForceClaimInterleaving(t *testing.T) {
	requireRefusedKeepingOld := func(t *testing.T, store beads.Store, oldID string, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("forced DoSling error = nil, want the replacement refused")
		}
		if live := liveGraphV2Roots(t, store); len(live) != 1 || live[0].ID != oldID {
			t.Fatalf("live graph roots = %+v, want only the original %s", live, oldID)
		}
	}

	t.Run("held before force", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		source, old, _ := launchConvoyFirst(t, deps)
		step := firstStep(t, deps.Store, old.ID)
		inProgress := "in_progress"
		if err := deps.Store.Update(step.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
			t.Fatal(err)
		}
		_, err := forceRelaunch(deps, source)
		requireRefusedKeepingOld(t, deps.Store, old.ID, err)
		var held *WorkflowReplacementHeldError
		if !errors.As(err, &held) || held.WorkflowID != old.ID || len(held.HeldSteps) != 1 || held.HeldSteps[0] != step.ID {
			t.Fatalf("forced DoSling error = %v, want WorkflowReplacementHeldError naming %s/%s", err, old.ID, step.ID)
		}
		requireStatus(t, deps.Store, step.ID, "in_progress")
	})

	t.Run("claimed while the replacement is minted", func(t *testing.T) {
		raw := beads.NewMemStore()
		deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
		source, old, _ := launchConvoyFirst(t, deps)
		step := firstStep(t, raw, old.ID)
		wrapped := &interleavingClaimStore{Store: raw, rootID: old.ID, step: step.ID}
		deps = withStore(deps, wrapped)
		_, err := forceRelaunch(deps, source)
		requireRefusedKeepingOld(t, raw, old.ID, err)
		var held *WorkflowReplacementHeldError
		if !errors.As(err, &held) {
			t.Fatalf("forced DoSling error = %v, want WorkflowReplacementHeldError", err)
		}
		requireStatus(t, raw, step.ID, "in_progress")
	})

	t.Run("unreadable superseded subtree", func(t *testing.T) {
		raw := beads.NewMemStore()
		deps := withStore(graphV2ConvoyFirstSlingTestConfig(t), raw)
		source, old, _ := launchConvoyFirst(t, deps)
		deps = withStore(deps, subtreeReadFailStore{Store: raw, rootID: old.ID})
		_, err := forceRelaunch(deps, source)
		requireRefusedKeepingOld(t, raw, old.ID, err)
		if !strings.Contains(err.Error(), "subtree read refused") {
			t.Fatalf("forced DoSling error = %v, want the read failure reported", err)
		}
	})
}

// TestDefaultFormulaPreservesHeldAttachment pins #8707's fallback limit: an
// implicit default formula falls back to a plain route only past an ordinary
// attached molecule. One whose step a worker holds, or whose subtree cannot
// be read, fails the sling without routing the bead or clearing its takeover
// marker, on the legacy and the graph.v2 branch alike.
func TestDefaultFormulaPreservesHeldAttachment(t *testing.T) {
	for _, tc := range []struct {
		name       string
		formula    string
		unreadable bool
	}{
		{name: "legacy held step", formula: "code-review"},
		{name: "legacy unreadable subtree", formula: "code-review", unreadable: true},
		{name: "graph.v2 held step", formula: "graph-work"},
		{name: "graph.v2 unreadable subtree", formula: "graph-work", unreadable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := beads.NewMemStoreFrom(0, []beads.Bead{
				{ID: "BL-1", Type: "task", Status: "open", Metadata: map[string]string{"gc.execution_routed_to": "takeover"}},
				{ID: "MOL-1", Type: "molecule", Status: "open", ParentID: "BL-1"},
				{ID: "STEP-1", Type: "task", Status: "in_progress", ParentID: "MOL-1", Assignee: "worker-1", Metadata: map[string]string{"gc.root_bead_id": "MOL-1"}},
			}, nil)
			var store beads.Store = raw
			if tc.unreadable {
				store = subtreeReadFailStore{Store: raw, rootID: "MOL-1"}
			}
			runner := newFakeRunner()
			var deps SlingDeps
			if tc.formula == "graph-work" {
				deps = graphV2ConvoyFirstSlingTestConfig(t)
				deps.Runner = runner.run
			} else {
				deps = testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
			}
			deps = withStore(deps, store)
			a := config.Agent{Name: "builder", MaxActiveSessions: intPtr(1), DefaultSlingFormula: stringPtr(tc.formula)}

			_, err := DoSling(SlingOpts{Target: a, BeadOrFormula: "BL-1", NoConvoy: true}, deps, deps.Store)
			var molErr *MoleculeAttachedError
			if !errors.As(err, &molErr) || molErr.AttachmentID != "MOL-1" {
				t.Fatalf("DoSling error = %v, want a MoleculeAttachedError naming MOL-1", err)
			}
			if len(runner.calls) != 0 {
				t.Fatalf("runner calls = %v, want none: the bead must not be plain-routed", runner.calls)
			}
			bead, err := raw.Get("BL-1")
			if err != nil {
				t.Fatal(err)
			}
			if got := bead.Metadata["gc.routed_to"]; got != "" {
				t.Fatalf("gc.routed_to = %q, want unset", got)
			}
			if got := bead.Metadata["gc.execution_routed_to"]; got != "takeover" {
				t.Fatalf("gc.execution_routed_to = %q, want the takeover marker kept", got)
			}
			requireStatus(t, raw, "STEP-1", "in_progress")
		})
	}
}

// TestFormulaAttachmentForeignOwner pins #8707's ownership gate: attaching a
// fresh formula to a bead claimed outside the target and its pool, without
// --reassign or --force, is a typed conflict naming the owner and the
// reassignment remedy, in a single sling and per batch child, while an
// unowned batch sibling still launches.
func TestFormulaAttachmentForeignOwner(t *testing.T) {
	a := config.Agent{Name: "builder", MaxActiveSessions: intPtr(1)}
	requireForeignOwner := func(t *testing.T, err error, beadID string) {
		t.Helper()
		var owned *ForeignOwnerError
		if !errors.As(err, &owned) || owned.BeadID != beadID || owned.Owner != "someone-else" {
			t.Fatalf("error = %v, want ForeignOwnerError naming %s owned by someone-else", err, beadID)
		}
		if !strings.Contains(err.Error(), "someone-else") || !strings.Contains(err.Error(), "--reassign") {
			t.Fatalf("error %q, want it to name the owner and the --reassign remedy", err)
		}
	}

	t.Run("single", func(t *testing.T) {
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		bead, err := deps.Store.Create(beads.Bead{Title: "claimed", Type: "task", Status: "open", Assignee: "someone-else"})
		if err != nil {
			t.Fatal(err)
		}
		result, err := DoSling(SlingOpts{Target: a, BeadOrFormula: bead.ID, OnFormula: "code-review"}, deps, deps.Store)
		requireForeignOwner(t, err, bead.ID)
		if result.WispRootID != "" || result.WorkflowID != "" || len(runner.calls) != 0 {
			t.Fatalf("result = %+v, runner calls = %v; want no attachment and no route", result, runner.calls)
		}
		got, err := deps.Store.Get(bead.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Assignee != "someone-else" || got.Status != "open" || got.Metadata["molecule_id"] != "" {
			t.Fatalf("bead = %+v, want it untouched", got)
		}

		reassigned, err := DoSling(SlingOpts{Target: a, BeadOrFormula: bead.ID, OnFormula: "code-review", Reassign: true}, deps, deps.Store)
		if err != nil || reassigned.WispRootID == "" {
			t.Fatalf("--reassign DoSling = %+v, %v; want the formula attached", reassigned, err)
		}
	})

	t.Run("force attaches beside the owner", func(t *testing.T) {
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		bead, err := deps.Store.Create(beads.Bead{Title: "claimed", Type: "task", Status: "open", Assignee: "someone-else"})
		if err != nil {
			t.Fatal(err)
		}
		result, err := DoSling(SlingOpts{Target: a, BeadOrFormula: bead.ID, OnFormula: "code-review", Force: true}, deps, deps.Store)
		var owned *ForeignOwnerError
		if errors.As(err, &owned) {
			t.Fatalf("--force DoSling error = %v, want no ForeignOwnerError: --force is the explicit attach-anyway decision", err)
		}
		if err != nil || result.WispRootID == "" {
			t.Fatalf("--force DoSling = %+v, %v; want the formula attached", result, err)
		}
	})

	t.Run("target's own claim is not foreign", func(t *testing.T) {
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		bead, err := deps.Store.Create(beads.Bead{Title: "own", Type: "task", Status: "open", Assignee: a.QualifiedName()})
		if err != nil {
			t.Fatal(err)
		}
		_, err = DoSling(SlingOpts{Target: a, BeadOrFormula: bead.ID, OnFormula: "code-review"}, deps, deps.Store)
		var owned *ForeignOwnerError
		if errors.As(err, &owned) {
			t.Fatalf("DoSling on the target's own claim = %v, want no ForeignOwnerError", err)
		}
	})

	t.Run("batch child", func(t *testing.T) {
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
		if err != nil {
			t.Fatal(err)
		}
		owned, err := deps.Store.Create(beads.Bead{Title: "claimed", Type: "task", ParentID: convoy.ID, Status: "open", Assignee: "someone-else"})
		if err != nil {
			t.Fatal(err)
		}
		free, err := deps.Store.Create(beads.Bead{Title: "free", Type: "task", ParentID: convoy.ID, Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "code-review"}, deps, deps.Store)
		requireForeignOwner(t, err, owned.ID)
		var ownedFailed, freeRouted bool
		for _, c := range result.Children {
			switch c.BeadID {
			case owned.ID:
				ownedFailed = c.Failed && c.WispRootID == ""
			case free.ID:
				freeRouted = c.Routed && c.WispRootID != ""
			}
		}
		if !ownedFailed || !freeRouted {
			t.Fatalf("children = %+v, want %s refused and %s attached", result.Children, owned.ID, free.ID)
		}
	})
}

// TestFormulaAttachmentDispatchHold covers AC-8 (#8707): a bead under a
// canonical dispatch hold gets a typed refusal from a formula attachment
// without --force, single or batch, live or dry-run, and nothing is poured
// or routed for it.
func TestFormulaAttachmentDispatchHold(t *testing.T) {
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1), DefaultSlingFormula: stringPtr("code-review")}
	requireHoldRefusal := func(t *testing.T, err error, beadID string) {
		t.Helper()
		var holdErr *DispatchHoldError
		if !errors.As(err, &holdErr) || holdErr.BeadID != beadID {
			t.Fatalf("error = %v, want DispatchHoldError for %s", err, beadID)
		}
		if !strings.Contains(err.Error(), beadmeta.HoldExternalLabel) || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("error %q, want it to name the hold and the --force override", err)
		}
	}
	requireUntouched := func(t *testing.T, store beads.WorkStore, beadID string) {
		t.Helper()
		got, err := store.Get(beadID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Metadata["molecule_id"] != "" || got.Metadata["workflow_id"] != "" || got.Metadata[beadmeta.RoutedToMetadataKey] != "" {
			t.Fatalf("held bead %s = %+v, want no attachment and no route", beadID, got)
		}
	}
	held := func(t *testing.T, deps SlingDeps, parentID string) beads.Bead {
		t.Helper()
		b, err := deps.Store.Create(beads.Bead{Title: "held", Type: "task", ParentID: parentID, Labels: []string{beadmeta.HoldExternalLabel}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	for _, tc := range []struct {
		name string
		opts func(beadID string) SlingOpts
	}{
		{"--on", func(id string) SlingOpts { return SlingOpts{Target: a, BeadOrFormula: id, OnFormula: "code-review"} }},
		{"default formula", func(id string) SlingOpts { return SlingOpts{Target: a, BeadOrFormula: id} }},
		{"--on dry run", func(id string) SlingOpts {
			return SlingOpts{Target: a, BeadOrFormula: id, OnFormula: "code-review", DryRun: true}
		}},
	} {
		t.Run("single/"+tc.name, func(t *testing.T) {
			runner := newFakeRunner()
			deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
			bead := held(t, deps, "")
			result, err := DoSling(tc.opts(bead.ID), deps, deps.Store)
			requireHoldRefusal(t, err, bead.ID)
			if result.WispRootID != "" || result.WorkflowID != "" || len(runner.calls) != 0 {
				t.Fatalf("result = %+v, runner calls = %v; want nothing poured or routed", result, runner.calls)
			}
			requireUntouched(t, deps.Store, bead.ID)
		})
	}

	t.Run("single/--force overrides the hold", func(t *testing.T) {
		runner := newFakeRunner()
		deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
		bead := held(t, deps, "")
		result, err := DoSling(SlingOpts{Target: a, BeadOrFormula: bead.ID, OnFormula: "code-review", Force: true}, deps, deps.Store)
		if err != nil || result.WispRootID == "" {
			t.Fatalf("--force DoSling = %+v, %v; want the formula attached", result, err)
		}
	})

	for _, dryRun := range []bool{false, true} {
		name := "batch"
		if dryRun {
			name = "batch dry run"
		}
		t.Run(name, func(t *testing.T) {
			runner := newFakeRunner()
			deps := testDeps(&config.City{Workspace: config.Workspace{Name: "test"}}, runtime.NewFake(), runner.run)
			convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
			if err != nil {
				t.Fatal(err)
			}
			heldChild := held(t, deps, convoy.ID)
			free, err := deps.Store.Create(beads.Bead{Title: "free", Type: "task", ParentID: convoy.ID})
			if err != nil {
				t.Fatal(err)
			}
			result, err := DoSlingBatch(SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "code-review", DryRun: dryRun}, deps, deps.Store)
			requireHoldRefusal(t, err, heldChild.ID)
			var heldRefused bool
			for _, c := range result.Children {
				if c.BeadID == heldChild.ID {
					heldRefused = c.Failed && c.WispRootID == "" && strings.Contains(c.FailReason, beadmeta.HoldExternalLabel)
				}
			}
			if !heldRefused {
				t.Fatalf("children = %+v, want %s refused for its hold", result.Children, heldChild.ID)
			}
			requireUntouched(t, deps.Store, heldChild.ID)
			if dryRun {
				return
			}
			got, err := deps.Store.Get(free.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Metadata["molecule_id"] == "" {
				t.Fatalf("free child %s = %+v, want the formula attached beside the refused held child", free.ID, got)
			}
		})
	}
}
