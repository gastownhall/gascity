package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

// orphanShape builds a zero-progress orphan molecule matching the live shape
// from crn-vbsr0: a molecule root, one target bead attached via
// metadata.molecule_id and already closed, and stepCount untouched step
// descendants parented under the root.
func orphanShape(t *testing.T, store beads.Store, stepCount int) (rootID string, stepIDs []string) {
	t.Helper()
	root, err := store.Create(beads.Bead{Title: "mol-tdd-build", Type: "molecule"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := store.Create(beads.Bead{
		Title:    "target work item",
		Metadata: map[string]string{beadmeta.MoleculeIDMetadataKey: root.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(target.ID); err != nil {
		t.Fatal(err)
	}
	steps := make([]string, 0, stepCount)
	for i := 0; i < stepCount; i++ {
		s, err := store.Create(beads.Bead{
			Title:    fmt.Sprintf("step-%d", i),
			Type:     "step",
			ParentID: root.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		steps = append(steps, s.ID)
	}
	return root.ID, steps
}

// TestReapOrphans_ZeroProgressOrphanIsClosed pins the primary fix: predicate
// 1 (root open) + 2 (sole target bead terminal) + 3a (every descendant
// untouched since creation) closes the whole subtree. Also pins Done-when's
// idempotency requirement: a second run finds nothing left to reap.
func TestReapOrphans_ZeroProgressOrphanIsClosed(t *testing.T) {
	store := beads.NewMemStore()
	rootID, stepIDs := orphanShape(t, store, 3)

	var out bytes.Buffer
	results, err := reapOrphanMolecules(testStores(store, store), events.Discard, reapOrphansOptions{}, &out)
	if err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(results) != 1 || results[0].RootID != rootID {
		t.Fatalf("results = %+v, want single result for %s", results, rootID)
	}

	root, err := store.Get(rootID)
	if err != nil {
		t.Fatal(err)
	}
	if root.Status != "closed" {
		t.Fatalf("root status = %q, want closed", root.Status)
	}
	for _, id := range stepIDs {
		b, err := store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if b.Status != "closed" {
			t.Fatalf("step %s status = %q, want closed", id, b.Status)
		}
	}

	out.Reset()
	results2, err := reapOrphanMolecules(testStores(store, store), events.Discard, reapOrphansOptions{}, &out)
	if err != nil {
		t.Fatalf("second reapOrphanMolecules: %v", err)
	}
	if len(results2) != 0 {
		t.Fatalf("second run results = %+v, want none (root already closed, no longer a candidate)", results2)
	}
}

// TestReapOrphans_DryRunClosesNothing pins Done-when's "dry-run first"
// requirement: dry-run reports what would be reaped without closing anything.
func TestReapOrphans_DryRunClosesNothing(t *testing.T) {
	store := beads.NewMemStore()
	rootID, stepIDs := orphanShape(t, store, 2)

	var out bytes.Buffer
	results, err := reapOrphanMolecules(testStores(store, store), events.Discard, reapOrphansOptions{DryRun: true}, &out)
	if err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(results) != 1 || !results[0].DryRun {
		t.Fatalf("results = %+v, want one dry-run result", results)
	}

	root, err := store.Get(rootID)
	if err != nil {
		t.Fatal(err)
	}
	if root.Status != "open" {
		t.Fatalf("dry-run must not close root, status = %q", root.Status)
	}
	for _, id := range stepIDs {
		b, err := store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if b.Status != "open" {
			t.Fatalf("dry-run must not close step %s, status = %q", id, b.Status)
		}
	}
}

// TestReapOrphans_TouchedOpenStepIsNotReaped is the Done-when-required
// negative test: "a molecule with ANY touched-but-open step is NOT reaped
// under 3a." Target-closed-with-open-steps is exactly the #3474 parked-gate
// shape; only the never-entered (created_at == updated_at) signal makes
// closing here safe, so a single touched step must veto the whole subtree.
func TestReapOrphans_TouchedOpenStepIsNotReaped(t *testing.T) {
	store := beads.NewMemStore()
	rootID, stepIDs := orphanShape(t, store, 2)

	touched := stepIDs[0]
	if err := store.Update(touched, beads.UpdateOpts{Assignee: strPtr("someone")}); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	results, err := reapOrphanMolecules(testStores(store, store), events.Discard, reapOrphansOptions{}, &out)
	if err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %+v, want none (touched step must block 3a reap)", results)
	}

	root, err := store.Get(rootID)
	if err != nil {
		t.Fatal(err)
	}
	if root.Status != "open" {
		t.Fatalf("root status = %q, want open (parked/touched subtree preserved)", root.Status)
	}
	for _, id := range stepIDs {
		b, err := store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if b.Status != "open" {
			t.Fatalf("step %s status = %q, want open (parked/touched subtree preserved)", id, b.Status)
		}
	}
}

// TestReapOrphans_NoTargetBeadIsNotReaped guards against a vacuous-truth bug
// in predicate 2 ("every target bead is terminal"): zero target beads must
// NOT satisfy that check. Without this, a molecule that simply has not been
// slung to a target yet would be reaped out from under it.
func TestReapOrphans_NoTargetBeadIsNotReaped(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Title: "mol-tdd-build", Type: "molecule"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{Title: "step", Type: "step", ParentID: root.ID}); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	results, err := reapOrphanMolecules(testStores(store, store), events.Discard, reapOrphansOptions{}, &out)
	if err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %+v, want none (no target bead means not an orphan)", results)
	}
	got, err := store.Get(root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "open" {
		t.Fatalf("root status = %q, want open", got.Status)
	}
}

// TestReapOrphans_OpenTargetIsNotReaped pins predicate 2's "every target bead
// is terminal" half: a molecule still slung to an open target is genuinely
// in flight, not orphaned.
func TestReapOrphans_OpenTargetIsNotReaped(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Title: "mol-tdd-build", Type: "molecule"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{
		Title:    "target",
		Metadata: map[string]string{beadmeta.MoleculeIDMetadataKey: root.ID},
	}); err != nil {
		t.Fatal(err)
	}
	// An untouched step, so the open target is what prevents the reap rather
	// than the zero-descendant guard.
	if _, err := store.Create(beads.Bead{Title: "step", Type: "step", ParentID: root.ID}); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	results, err := reapOrphanMolecules(testStores(store, store), events.Discard, reapOrphansOptions{}, &out)
	if err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %+v, want none (open target means still in flight)", results)
	}
}

// TestReapOrphans_PublishesClosedAndResolvedEvents pins layering invariant #3:
// a reaped molecule root is announced on the event bus with the same
// bead.closed / molecule.resolved pair the autoclose path emits
// (announceClosedMolecule), carrying the session attribution stamped on the
// root and the reap close_reason.
func TestReapOrphans_PublishesClosedAndResolvedEvents(t *testing.T) {
	store := beads.NewMemStore()
	rootID, _ := orphanShape(t, store, 3)
	if err := store.SetMetadataBatch(rootID, map[string]string{
		beadmeta.SessionNameMetadataKey: "polecat-gc-42",
		beadmeta.SessionIDMetadataKey:   "gc-42",
		beadmeta.WorkDirMetadataKey:     "/home/ds/gascity-worktrees/polecat-1",
	}); err != nil {
		t.Fatal(err)
	}

	rec := events.NewFake()
	var out bytes.Buffer
	if _, err := reapOrphanMolecules(testStores(store, store), rec, reapOrphansOptions{}, &out); err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}

	closed := eventsOfType(rec.Events, events.BeadClosed)
	if len(closed) != 1 || closed[0].Subject != rootID {
		t.Fatalf("bead.closed events = %+v, want exactly one for root %s", closed, rootID)
	}
	if closed[0].Actor == "" {
		t.Errorf("bead.closed Actor empty, want eventActor() identity")
	}

	resolved := eventsOfType(rec.Events, events.MoleculeResolved)
	if len(resolved) != 1 || resolved[0].Subject != rootID {
		t.Fatalf("molecule.resolved events = %+v, want exactly one for root %s", resolved, rootID)
	}
	p := decodeMoleculeResolvedPayload(t, resolved[0])
	if p.IssueID != rootID {
		t.Errorf("IssueID = %q, want %q", p.IssueID, rootID)
	}
	if p.FromStatus != "open" || p.ToStatus != "closed" {
		t.Errorf("status transition = %q -> %q, want open -> closed", p.FromStatus, p.ToStatus)
	}
	if p.CloseReason != reapOrphanCloseReason {
		t.Errorf("CloseReason = %q, want %q", p.CloseReason, reapOrphanCloseReason)
	}
	if p.SessionName != "polecat-gc-42" || p.SessionID != "gc-42" || p.WorkDir != "/home/ds/gascity-worktrees/polecat-1" {
		t.Errorf("session attribution = %q/%q/%q, want the values stamped on the root", p.SessionName, p.SessionID, p.WorkDir)
	}
	if p.Ts.IsZero() {
		t.Errorf("Ts is zero, want a resolution timestamp")
	}

	// A second run finds nothing, so it must publish nothing more.
	if _, err := reapOrphanMolecules(testStores(store, store), rec, reapOrphansOptions{}, &out); err != nil {
		t.Fatalf("second reapOrphanMolecules: %v", err)
	}
	if n := len(rec.Events); n != 2 {
		t.Errorf("event count after idempotent re-run = %d, want 2", n)
	}
}

// TestReapOrphans_DryRunPublishesNoEvents pins that a preview closes nothing
// and therefore announces nothing.
func TestReapOrphans_DryRunPublishesNoEvents(t *testing.T) {
	store := beads.NewMemStore()
	orphanShape(t, store, 2)

	rec := events.NewFake()
	var out bytes.Buffer
	if _, err := reapOrphanMolecules(testStores(store, store), rec, reapOrphansOptions{DryRun: true}, &out); err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(rec.Events) != 0 {
		t.Fatalf("dry-run published %d events, want 0: %+v", len(rec.Events), rec.Events)
	}
}

// TestReapOrphans_NonOrphanPublishesNoEvents pins that a molecule left alone
// (an open target keeps it parked) is not announced as resolved.
func TestReapOrphans_NonOrphanPublishesNoEvents(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Title: "mol-tdd-build", Type: "molecule"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{
		Title:    "live target",
		Metadata: map[string]string{beadmeta.MoleculeIDMetadataKey: root.ID},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{Title: "step", Type: "step", ParentID: root.ID}); err != nil {
		t.Fatal(err)
	}

	rec := events.NewFake()
	var out bytes.Buffer
	if _, err := reapOrphanMolecules(testStores(store, store), rec, reapOrphansOptions{}, &out); err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(rec.Events) != 0 {
		t.Fatalf("non-orphan published %d events, want 0: %+v", len(rec.Events), rec.Events)
	}
}

// TestReapOrphans_SplitStoresReadTargetsFromWorkStore pins the typed-handle
// contract: the molecule root and its steps live in the graph store, while
// the attached target beads (metadata.molecule_id) are work beads read from
// the work store. With the two on distinct stores, a terminal target in the
// work store makes the graph-store molecule an orphan; a reaper that looks
// for targets in the graph store finds none and would skip it.
func TestReapOrphans_SplitStoresReadTargetsFromWorkStore(t *testing.T) {
	graphMem := beads.NewMemStore()
	workMem := beads.NewMemStore()

	root, err := graphMem.Create(beads.Bead{Title: "mol-tdd-build", Type: "molecule"})
	if err != nil {
		t.Fatal(err)
	}
	step, err := graphMem.Create(beads.Bead{Title: "step", Type: "step", ParentID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	target, err := workMem.Create(beads.Bead{
		Title:    "target work item",
		Metadata: map[string]string{beadmeta.MoleculeIDMetadataKey: root.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := workMem.Close(target.ID); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	results, err := reapOrphanMolecules(testStores(workMem, graphMem), events.Discard, reapOrphansOptions{}, &out)
	if err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(results) != 1 || results[0].RootID != root.ID {
		t.Fatalf("results = %+v, want exactly root %s reaped (target is terminal in the work store)", results, root.ID)
	}
	for _, id := range []string{root.ID, step.ID} {
		got, err := graphMem.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "closed" {
			t.Fatalf("graph bead %s status = %q, want closed", id, got.Status)
		}
	}
}

// TestReapOrphans_WorkResidentMoleculeIsReaped pins the work leg: a v1 poured
// molecule lives on the work ledger even on a split city. It must be reaped
// and announced exactly once, including on a single-store city where the graph
// and work handles name the same store.
func TestReapOrphans_WorkResidentMoleculeIsReaped(t *testing.T) {
	forEachTopology(t, func(t *testing.T, e splitEnv) {
		rootID, stepIDs := orphanShape(t, e.work, 2)

		rec := events.NewFake()
		results, err := reapOrphanMolecules(testStores(e.work, e.graphStore()), rec, reapOrphansOptions{}, io.Discard)
		if err != nil {
			t.Fatalf("reapOrphanMolecules: %v", err)
		}
		if len(results) != 1 || results[0].RootID != rootID {
			t.Fatalf("results = %+v, want exactly root %s reaped", results, rootID)
		}
		for _, id := range append([]string{rootID}, stepIDs...) {
			got, err := e.work.Get(id)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != "closed" {
				t.Errorf("work bead %s status = %q, want closed", id, got.Status)
			}
		}
		for _, typ := range []string{events.BeadClosed, events.MoleculeResolved} {
			got := eventsOfType(rec.Events, typ)
			if len(got) != 1 || got[0].Subject != rootID {
				t.Errorf("%s events = %+v, want exactly one for root %s", typ, got, rootID)
			}
		}
	})
}

// TestReapOrphans_LeftoverWorkCopyIsNotReaped pins the copy skip: a storage
// migration can leave a second copy of a graph-owned molecule in the work
// store. The copy looks untouched while the live molecule is in flight, so the
// graph store's ownership decides and the copy is left alone.
func TestReapOrphans_LeftoverWorkCopyIsNotReaped(t *testing.T) {
	graphMem := beads.NewMemStore()
	workMem := beads.NewMemStore()

	graphRoot, err := graphMem.Create(beads.Bead{Title: "mol-tdd-build", Type: "molecule"})
	if err != nil {
		t.Fatal(err)
	}
	graphStep, err := graphMem.Create(beads.Bead{Title: "step", Type: "step", ParentID: graphRoot.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := graphMem.Update(graphStep.ID, beads.UpdateOpts{Status: strPtr("in_progress")}); err != nil {
		t.Fatal(err)
	}
	copyID, _ := orphanShape(t, workMem, 1)
	if copyID != graphRoot.ID {
		t.Fatalf("fixture: work copy id %s != graph root id %s", copyID, graphRoot.ID)
	}

	rec := events.NewFake()
	results, err := reapOrphanMolecules(testStores(workMem, graphMem), rec, reapOrphansOptions{}, io.Discard)
	if err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %+v, want none (the graph store owns %s)", results, copyID)
	}
	if len(rec.Events) != 0 {
		t.Fatalf("leftover copy published %d events, want 0: %+v", len(rec.Events), rec.Events)
	}
}

// TestReapOrphans_EphemeralRootIsReaped pins the candidate query's tier: an
// ephemeral root is invisible to a default-tier read of an unwrapped store.
func TestReapOrphans_EphemeralRootIsReaped(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Title: "mol-tdd-build", Type: "molecule", Ephemeral: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{Title: "step", Type: "step", ParentID: root.ID}); err != nil {
		t.Fatal(err)
	}
	target, err := store.Create(beads.Bead{
		Title:    "target work item",
		Metadata: map[string]string{beadmeta.MoleculeIDMetadataKey: root.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(target.ID); err != nil {
		t.Fatal(err)
	}

	results, err := reapOrphanMolecules(testStores(store, store), events.Discard, reapOrphansOptions{}, io.Discard)
	if err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(results) != 1 || results[0].RootID != root.ID {
		t.Fatalf("results = %+v, want exactly ephemeral root %s reaped", results, root.ID)
	}
}

// TestReapOrphans_RootWithoutDescendantsIsNotReaped pins the zero-descendant
// guard: a bare root may still be instantiating.
func TestReapOrphans_RootWithoutDescendantsIsNotReaped(t *testing.T) {
	store := beads.NewMemStore()
	rootID, _ := orphanShape(t, store, 0)

	results, err := reapOrphanMolecules(testStores(store, store), events.Discard, reapOrphansOptions{}, io.Discard)
	if err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %+v, want none (root %s has no descendants)", results, rootID)
	}
}

// TestReapOrphans_WorkStoreReadFailureIsAnError pins that a split city whose
// work store cannot be read fails the command. The plan only degrades on that
// leg, and a degraded sweep must not read as "no orphan molecules found".
func TestReapOrphans_WorkStoreReadFailureIsAnError(t *testing.T) {
	injected := errors.New("injected work store list failure")
	work := censusListFailStore{Store: beads.NewMemStore(), err: injected}

	results, err := reapOrphanMolecules(testStores(work, beads.NewMemStore()), events.Discard, reapOrphansOptions{}, io.Discard)
	if !errors.Is(err, injected) {
		t.Fatalf("reapOrphanMolecules = %+v, %v; want an error wrapping %v", results, err, injected)
	}
}

// TestReapOrphans_TemplateRootIsNotReaped pins that a bd proto template, which
// is a molecule row too, is never a candidate. Without the label the same
// shape is reaped (TestReapOrphans_ZeroProgressOrphanIsClosed).
func TestReapOrphans_TemplateRootIsNotReaped(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Title: "mol-proto", Type: "molecule", Labels: []string{bdTemplateLabel}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(beads.Bead{Title: "step", Type: "step", ParentID: root.ID}); err != nil {
		t.Fatal(err)
	}
	target, err := store.Create(beads.Bead{
		Title:    "target work item",
		Metadata: map[string]string{beadmeta.MoleculeIDMetadataKey: root.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(target.ID); err != nil {
		t.Fatal(err)
	}

	rec := events.NewFake()
	results, err := reapOrphanMolecules(testStores(store, store), rec, reapOrphansOptions{}, io.Discard)
	if err != nil {
		t.Fatalf("reapOrphanMolecules: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %+v, want none (template root %s)", results, root.ID)
	}
	if len(rec.Events) != 0 {
		t.Fatalf("template root published %d events, want 0: %+v", len(rec.Events), rec.Events)
	}
}

func TestBeadWasEntered(t *testing.T) {
	created := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		status  string
		updated time.Time
		want    bool
	}{
		{"equal timestamps and open", "open", created, false},
		{"equal timestamps and in_progress", "in_progress", created, true},
		{"zero UpdatedAt and open", "open", time.Time{}, false},
		{"later UpdatedAt", "open", created.Add(time.Second), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := beads.Bead{Status: tt.status, CreatedAt: created, UpdatedAt: tt.updated}
			if got := beadWasEntered(b); got != tt.want {
				t.Errorf("beadWasEntered(%+v) = %v, want %v", b, got, tt.want)
			}
		})
	}
}

// TestReapOrphans_CommandRejectsArguments pins that an id argument is an error
// rather than being ignored while every qualifying molecule is reaped.
func TestReapOrphans_CommandRejectsArguments(t *testing.T) {
	cmd := newMoleculeReapOrphansCmd(io.Discard, io.Discard)
	if err := cmd.Args(cmd, []string{"gc-1"}); err == nil {
		t.Error("Args accepted a positional argument, want an error")
	}
	if err := cmd.Args(cmd, nil); err != nil {
		t.Errorf("Args rejected an empty argument list: %v", err)
	}
}
