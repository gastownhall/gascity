package beads

// Readiness behind a step a worker closed with gc.work_outcome=blocked
// (ga-cl5l4d): ordinary work stays withheld, control beads — the ones that
// settle the failed workflow — are offered by every engine, including a warm
// cache and a bd-backed store that layer the veto on top of their own
// authoritative verdicts.

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// TestCachedReadyOffersControlBehindBlockedClose pins the cache-served ready
// answer over a MemStore backing: a control dependent of a step closed
// gc.work_outcome=blocked is served from the warm cache without falling back
// to the backing, while the ordinary work dependent stays withheld.
func TestCachedReadyOffersControlBehindBlockedClose(t *testing.T) {
	backing := NewMemStore()
	cache := NewCachingStoreForTest(backing, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	step, err := cache.Create(Bead{Title: "step", Type: "task", Metadata: map[string]string{
		beadmeta.StepRefMetadataKey: "wf.step",
	}})
	if err != nil {
		t.Fatal(err)
	}
	control, err := cache.Create(Bead{Title: "finalize", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey: beadmeta.KindWorkflowFinalize,
	}})
	if err != nil {
		t.Fatal(err)
	}
	work, err := cache.Create(Bead{Title: "work", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.DepAdd(control.ID, step.ID, "blocks"); err != nil {
		t.Fatal(err)
	}
	if err := cache.DepAdd(work.ID, step.ID, "blocks"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Close(step.ID); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetMetadataBatch(step.ID, map[string]string{
		beadmeta.OutcomeMetadataKey:     beadmeta.OutcomeFail,
		beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked,
	}); err != nil {
		t.Fatal(err)
	}

	ready, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady declined a fully live cache: it must answer from the snapshot")
	}
	sawControl, sawWork := false, false
	for _, b := range ready {
		switch b.ID {
		case control.ID:
			sawControl = true
		case work.ID:
			sawWork = true
		}
	}
	if !sawControl {
		t.Fatalf("CachedReady() = %v, want the workflow-finalize control behind the closed blocked step", titlesOfReady(ready))
	}
	if sawWork {
		t.Fatalf("CachedReady() = %v, want the ordinary work dependent withheld", titlesOfReady(ready))
	}

	prefer, err := cache.ReadyPreferCache(ReadyQuery{})
	if err != nil {
		t.Fatal(err)
	}
	sawControl, sawWork = false, false
	for _, b := range prefer {
		switch b.ID {
		case control.ID:
			sawControl = true
		case work.ID:
			sawWork = true
		}
	}
	if !sawControl || sawWork {
		t.Fatalf("ReadyPreferCache() = %v, want the control offered and the work withheld", titlesOfReady(prefer))
	}
}

func titlesOfReady(ready []Bead) []string {
	titles := make([]string, 0, len(ready))
	for _, b := range ready {
		titles = append(titles, b.Title)
	}
	return titles
}

// TestBdStoreReadyOffersControlBehindBlockedClose pins the BdStore path: bd's
// own ready verdict counts a closed blocker as satisfied, and the narrow
// filterReadyByWorkOutcome layer on top of it exempts the control dependent
// while still vetoing the ordinary work dependent.
func TestBdStoreReadyOffersControlBehindBlockedClose(t *testing.T) {
	ledger := &fakeBdLedger{rows: []bdLedgerRow{
		{id: "bd-blocker"},
		{id: "bd-work", blocked: true, deps: []Dep{{IssueID: "bd-work", DependsOnID: "bd-blocker", Type: "blocks"}}},
		{id: "bd-control", blocked: true, metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflowFinalize}, deps: []Dep{{IssueID: "bd-control", DependsOnID: "bd-blocker", Type: "blocks"}}},
	}}
	cache, store := primedBdCache(t, ledger)
	if err := ledger.mutate("bd-blocker", func(r *bdLedgerRow) {
		r.closed = true
		r.metadata = map[string]string{
			beadmeta.StepRefMetadataKey:     "wf.step",
			beadmeta.OutcomeMetadataKey:     beadmeta.OutcomeFail,
			beadmeta.WorkOutcomeMetadataKey: beadmeta.WorkOutcomeBlocked,
		}
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"bd-work", "bd-control"} {
		if err := ledger.mutate(id, func(r *bdLedgerRow) { r.blocked = false }); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.Ready(ReadyQuery{TierMode: TierBoth})
	if err != nil {
		t.Fatalf("bd Ready: %v", err)
	}
	sawControl, sawWork := false, false
	for _, b := range got {
		switch b.ID {
		case "bd-control":
			sawControl = true
		case "bd-work":
			sawWork = true
		}
	}
	if !sawControl {
		t.Fatalf("bd Ready = %v, want the workflow-finalize control behind the closed blocked step", titlesOfReady(got))
	}
	if sawWork {
		t.Fatalf("bd Ready = %v, want the ordinary work dependent withheld", titlesOfReady(got))
	}
	// The cache over the same store must agree once it has seen the same
	// writes (the ledger mutations happen behind its back, so reconcile
	// first).
	cache.ReconcileForTest()
	cached, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady declined a fully live cache over the bd store")
	}
	sawControl, sawWork = false, false
	for _, b := range cached {
		switch b.ID {
		case "bd-control":
			sawControl = true
		case "bd-work":
			sawWork = true
		}
	}
	if !sawControl || sawWork {
		t.Fatalf("CachedReady over bd = %v, want the control offered and the work withheld", titlesOfReady(cached))
	}
}

// TestCachedBeadReadyLayersBlockedVetoOverTrustedFalse pins the cache's
// trusted-verdict branch directly: a dependent whose projection carries bd's
// is_blocked=false beside a resident blocker that closed. The cache trusts
// the false verdict and layers only the gc.work_outcome=blocked veto on top
// of it, and that veto exempts a control dependent.
func TestCachedBeadReadyLayersBlockedVetoOverTrustedFalse(t *testing.T) {
	notBlocked := false
	control := map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflowFinalize}
	for _, tc := range []struct {
		name        string
		metadata    map[string]string
		workOutcome string
		want        bool
	}{
		{name: "work behind a blocked close is held", workOutcome: beadmeta.WorkOutcomeBlocked, want: false},
		{name: "control behind a blocked close is offered", metadata: control, workOutcome: beadmeta.WorkOutcomeBlocked, want: true},
		{name: "work behind a close with no work outcome is offered", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dependent := Bead{ID: "dependent", Status: "open", IsBlocked: &notBlocked, Metadata: tc.metadata}
			statusByID := map[string]string{"step": "closed"}
			workOutcomeByID := map[string]string{"step": tc.workOutcome}
			deps := []Dep{{IssueID: dependent.ID, DependsOnID: "step", Type: "blocks"}}
			if got := cachedBeadReady(dependent, statusByID, workOutcomeByID, deps); got != tc.want {
				t.Fatalf("cachedBeadReady = %v, want %v", got, tc.want)
			}
		})
	}
}
