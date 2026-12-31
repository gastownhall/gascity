package beads_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

func TestCachingStoreReadThrough(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	b1, _ := mem.Create(beads.Bead{Title: "Task 1"})
	b2, _ := mem.Create(beads.Bead{Title: "Task 2"})
	if err := mem.DepAdd(b2.ID, b1.ID, "blocks"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if !cs.IsLive() {
		t.Fatal("should be live after prime")
	}

	// List
	list, err := cs.ListOpen()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("List len = %d, want 2", len(list))
	}

	// Get
	got, err := cs.Get(b1.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != "Task 1" {
		t.Fatalf("title = %q, want Task 1", got.Title)
	}

	// DepList
	deps, err := cs.DepList(b2.ID, "down")
	if err != nil {
		t.Fatalf("DepList: %v", err)
	}
	if len(deps) != 1 || deps[0].DependsOnID != b1.ID {
		t.Fatalf("deps = %v, want 1 dep on %s", deps, b1.ID)
	}

	// Ready (b1 has no deps, b2 is blocked)
	ready, err := cs.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	if len(ready) != 1 || ready[0].ID != b1.ID {
		t.Fatalf("Ready = %v, want only %s", ready, b1.ID)
	}
}

func TestCachingStorePrimePreservesConcurrentUpdate(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{Title: "before prime"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	backing := &primeRaceStore{
		Store:   mem,
		started: started,
		release: release,
		stale:   []beads.Bead{original},
	}
	cs := beads.NewCachingStoreForTest(backing, nil)

	done := make(chan error, 1)
	go func() {
		done <- cs.Prime(context.Background())
	}()

	<-started
	title := "after update"
	if err := cs.Update(original.ID, beads.UpdateOpts{Title: &title}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Prime: %v", err)
	}

	got, err := cs.Get(original.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != title {
		t.Fatalf("title after concurrent prime = %q, want %q", got.Title, title)
	}
}

func TestCachingStorePrimeDoesNotResurrectConcurrentDelete(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{Title: "before delete"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	backing := &primeRaceStore{
		Store:   mem,
		started: started,
		release: release,
		stale:   []beads.Bead{original},
	}
	cs := beads.NewCachingStoreForTest(backing, nil)

	done := make(chan error, 1)
	go func() {
		done <- cs.Prime(context.Background())
	}()

	<-started
	if err := cs.Delete(original.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Prime: %v", err)
	}

	got, err := cs.ListOpen()
	if err != nil {
		t.Fatalf("ListOpen: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("ListOpen = %#v, want deleted bead to stay absent", got)
	}
}

func TestCachingStoreCreateRefreshesSparseBead(t *testing.T) {
	backing := &sparseCreateStore{Store: beads.NewMemStore()}
	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	created, err := cs.Create(beads.Bead{
		Title:    "new task",
		ParentID: "parent-1",
		Labels:   []string{"urgent"},
		Metadata: map[string]string{"k": "v"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ParentID != "parent-1" {
		t.Fatalf("ParentID = %q, want parent-1", created.ParentID)
	}
	if len(created.Labels) != 1 || created.Labels[0] != "urgent" {
		t.Fatalf("Labels = %#v, want [urgent]", created.Labels)
	}
	if created.Metadata["k"] != "v" {
		t.Fatalf("Metadata = %#v, want k=v", created.Metadata)
	}
}

func TestCachingStoreCloseGetReturnsWriteThroughStatusBeforePrime(t *testing.T) {
	backing := &staleAfterCloseStore{MemStore: beads.NewMemStore()}
	created, err := backing.Create(beads.Bead{Title: "close me"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := backing.Update(created.ID, beads.UpdateOpts{Status: strPtr("in_progress")}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Close(created.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	got, err := cs.Get(created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("Status = %q, want closed", got.Status)
	}
}

func TestCachingStoreIgnoresStaleUpdateEventAfterLocalClose(t *testing.T) {
	backing := beads.NewMemStore()
	created, err := backing.Create(beads.Bead{Title: "close me"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := backing.Update(created.ID, beads.UpdateOpts{Status: strPtr("in_progress")}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if err := cs.Close(created.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	cs.ApplyEvent("bead.updated", json.RawMessage(`{"id":"`+created.ID+`","status":"in_progress"}`))

	got, err := cs.Get(created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("Status after stale update event = %q, want closed", got.Status)
	}
}

// The Update's own refresh read lags its write; the backing is read-after-write
// again by the time the stale event is checked. A backing that still lagged at
// the check would confirm the stale event, inside the recency window as past it
// (mc-xlphf): every refresh assumes read-after-write (CacheRevision).
func TestCachingStoreIgnoresStaleUpdateEventAfterLocalUpdate(t *testing.T) {
	backing := &staleReadsAfterUpdateStore{Store: beads.NewMemStore(), staleReadCount: 1}
	created, err := backing.Create(beads.Bead{Title: "update me"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	backing.stale = created

	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if err := cs.Update(created.ID, beads.UpdateOpts{
		Status:   strPtr("in_progress"),
		Metadata: map[string]string{"verified": "true"},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	cs.ApplyEvent("bead.updated", json.RawMessage(`{"id":"`+created.ID+`","status":"open"}`))

	got, err := cs.Get(created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "in_progress" || got.Metadata["verified"] != "true" {
		t.Fatalf("bead after stale update event = %+v, want local update preserved", got)
	}
}

// TestCachingStoreCachedReadyDeclinesAfterDroppedRoutingEvent reproduces the
// cold-pool strand (gastownhall/gascity#2927). A bead flagged locally mutated
// by a prior applied event (present in beadSeq, no recent local write) takes
// the #2210 verify-then-apply branch when a conflicting event arrives; if the
// backing read loses a write-through race the event is dropped, leaving a
// stale open ready-candidate row in the cache. CachedReady must then decline
// (ok=false) so the demand path falls back to the authoritative ReadyLive
// query rather than counting pool demand off the stale row. Before the fix
// CachedReady answered ok=true carrying the stale row, stranding the bead
// until the next full reconcile.
func TestCachingStoreCachedReadyDeclinesAfterDroppedRoutingEvent(t *testing.T) {
	backing := &staleReadsAfterUpdateStore{Store: beads.NewMemStore()}
	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	// A worker bead arrives via a remote bead.created event carrying a complete
	// snapshot (title/status/created_at/type), so the cache keeps depsComplete
	// true and lands the bead as an open ready candidate, flagged locally
	// mutated (beadSeq) with no local write (recentLocalMutation false).
	created, err := backing.Create(beads.Bead{Title: "route me"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	openSnapshot := created
	cs.ApplyEvent("bead.created", json.RawMessage(`{"id":"`+created.ID+`","title":"route me","status":"open","created_at":"2026-01-01T00:00:00Z","type":"task"}`))
	if ready, ok := cs.CachedReady(); !ok || !containsBeadID(ready, created.ID) {
		t.Fatalf("precondition: CachedReady should answer with the fresh candidate (ok=%v, present=%v)", ok, containsBeadID(ready, created.ID))
	}

	// The claim lands in the backing (open -> in_progress); the matching
	// bead.updated event then arrives, but the verify read loses the
	// write-through race and sees the pre-claim row, so the #2210 branch cannot
	// confirm the event. The demand path queries CachedReady directly (no
	// intervening Get), so the stale row is what the scale-check would see.
	if err := backing.Update(created.ID, beads.UpdateOpts{Status: strPtr("in_progress")}); err != nil {
		t.Fatalf("Update backing: %v", err)
	}
	backing.stale = openSnapshot
	backing.staleReadCount = 1
	cs.ApplyEvent("bead.updated", json.RawMessage(`{"id":"`+created.ID+`","status":"in_progress"}`))

	if _, ok := cs.CachedReady(); ok {
		t.Fatal("CachedReady answered from a stale ready-candidate row (ok=true); want ok=false to force the authoritative ReadyLive fallback")
	}
}

func TestCachingStoreIgnoresStaleClosedEventAfterLocalReopen(t *testing.T) {
	mem := beads.NewMemStore()
	created, err := mem.Create(beads.Bead{Title: "reopen me"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mem.Close(created.ID); err != nil {
		t.Fatalf("Close backing: %v", err)
	}

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if err := cs.Reopen(created.ID); err != nil {
		t.Fatalf("Reopen: %v", err)
	}

	cs.ApplyEvent("bead.closed", json.RawMessage(`{"id":"`+created.ID+`","status":"closed"}`))

	got, err := cs.Get(created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "open" {
		t.Fatalf("Status after stale closed event = %q, want open", got.Status)
	}
}

func TestCachingStoreIgnoresStaleUpdateEventAfterLocalDelete(t *testing.T) {
	mem := beads.NewMemStore()
	created, err := mem.Create(beads.Bead{Title: "delete me"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if err := cs.Delete(created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	cs.ApplyEvent("bead.updated", json.RawMessage(`{"id":"`+created.ID+`","title":"stale","status":"open"}`))

	if got, err := cs.Get(created.ID); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("Get after stale update event = %+v, %v; want ErrNotFound", got, err)
	}
}

func TestCachingStoreLiveListDoesNotOverwriteLocalCloseWithStaleActiveRow(t *testing.T) {
	backing := &staleAfterCloseStore{MemStore: beads.NewMemStore()}
	created, err := backing.Create(beads.Bead{Title: "close me"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := backing.Update(created.ID, beads.UpdateOpts{Status: strPtr("in_progress")}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if err := cs.Close(created.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := cs.List(beads.ListQuery{Status: "in_progress", Live: true}); err != nil {
		t.Fatalf("List: %v", err)
	}

	got, err := cs.Get(created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("Status after stale live list = %q, want closed", got.Status)
	}
}

func TestCachingStoreParentListUsesBackingStore(t *testing.T) {
	mem := beads.NewMemStore()
	parent, err := mem.Create(beads.Bead{Title: "parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	child, err := mem.Create(beads.Bead{Title: "child", ParentID: parent.ID})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}

	got, err := cs.List(beads.ListQuery{ParentID: parent.ID})
	if err != nil {
		t.Fatalf("List(parent): %v", err)
	}
	if len(got) != 1 || got[0].ID != child.ID {
		t.Fatalf("children = %#v, want child %s", got, child.ID)
	}
}

func TestCachingStoreParentListRefreshesCachedChildren(t *testing.T) {
	mem := beads.NewMemStore()
	parent, err := mem.Create(beads.Bead{Title: "parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := mem.Create(beads.Bead{Title: "child", Labels: []string{"real-world-app-contract"}})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if err := mem.Update(child.ID, beads.UpdateOpts{ParentID: &parent.ID}); err != nil {
		t.Fatalf("backing Update(parent): %v", err)
	}

	children, err := cs.List(beads.ListQuery{ParentID: parent.ID})
	if err != nil {
		t.Fatalf("List(parent): %v", err)
	}
	if len(children) != 1 || children[0].ParentID != parent.ID {
		t.Fatalf("children = %#v, want refreshed parent %s", children, parent.ID)
	}

	labeled, err := cs.List(beads.ListQuery{Label: "real-world-app-contract"})
	if err != nil {
		t.Fatalf("List(label): %v", err)
	}
	if len(labeled) != 1 || labeled[0].ParentID != parent.ID {
		t.Fatalf("cached label result = %#v, want parent %s", labeled, parent.ID)
	}
}

func TestCachingStoreParentListRefreshesReparentedChildren(t *testing.T) {
	mem := beads.NewMemStore()
	oldParent, err := mem.Create(beads.Bead{Title: "old-parent"})
	if err != nil {
		t.Fatalf("Create(old parent): %v", err)
	}
	newParent, err := mem.Create(beads.Bead{Title: "new-parent"})
	if err != nil {
		t.Fatalf("Create(new parent): %v", err)
	}
	child, err := mem.Create(beads.Bead{Title: "child", ParentID: oldParent.ID, Labels: []string{"real-world-app-contract"}})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	if err := mem.Update(child.ID, beads.UpdateOpts{ParentID: &newParent.ID}); err != nil {
		t.Fatalf("backing Update(parent): %v", err)
	}

	children, err := cs.List(beads.ListQuery{ParentID: oldParent.ID})
	if err != nil {
		t.Fatalf("List(old parent): %v", err)
	}
	if len(children) != 0 {
		t.Fatalf("old parent children = %#v, want empty after reparent", children)
	}

	labeled, err := cs.List(beads.ListQuery{Label: "real-world-app-contract"})
	if err != nil {
		t.Fatalf("List(label): %v", err)
	}
	if len(labeled) != 1 || labeled[0].ParentID != newParent.ID {
		t.Fatalf("cached label result = %#v, want parent %s", labeled, newParent.ID)
	}
}

func TestCachingStoreParentListPreservesConcurrentUpdate(t *testing.T) {
	mem := beads.NewMemStore()
	parent, err := mem.Create(beads.Bead{Title: "parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := mem.Create(beads.Bead{Title: "before", ParentID: parent.ID})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	backing := &parentListRaceStore{
		Store:    mem,
		parentID: parent.ID,
		started:  make(chan struct{}),
		release:  make(chan struct{}),
		stale:    []beads.Bead{child},
	}
	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	childrenCh := make(chan []beads.Bead, 1)
	errCh := make(chan error, 1)
	go func() {
		children, listErr := cs.List(beads.ListQuery{ParentID: parent.ID})
		if listErr != nil {
			errCh <- listErr
			return
		}
		childrenCh <- children
	}()

	<-backing.started
	title := "after concurrent update"
	if err := cs.Update(child.ID, beads.UpdateOpts{Title: &title}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	close(backing.release)

	select {
	case listErr := <-errCh:
		t.Fatalf("List(parent): %v", listErr)
	case children := <-childrenCh:
		if len(children) != 1 || children[0].Title != title {
			t.Fatalf("List(parent) = %#v, want updated title %q", children, title)
		}
	}

	got, err := cs.Get(child.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != title {
		t.Fatalf("Get title = %q, want %q", got.Title, title)
	}
}

func TestCachingStoreParentListDoesNotResurrectConcurrentDelete(t *testing.T) {
	mem := beads.NewMemStore()
	parent, err := mem.Create(beads.Bead{Title: "parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := mem.Create(beads.Bead{Title: "before", ParentID: parent.ID})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	backing := &parentListRaceStore{
		Store:    mem,
		parentID: parent.ID,
		started:  make(chan struct{}),
		release:  make(chan struct{}),
		stale:    []beads.Bead{child},
	}
	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	childrenCh := make(chan []beads.Bead, 1)
	errCh := make(chan error, 1)
	go func() {
		children, listErr := cs.List(beads.ListQuery{ParentID: parent.ID})
		if listErr != nil {
			errCh <- listErr
			return
		}
		childrenCh <- children
	}()

	<-backing.started
	if err := cs.Delete(child.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	close(backing.release)

	select {
	case listErr := <-errCh:
		t.Fatalf("List(parent): %v", listErr)
	case children := <-childrenCh:
		if len(children) != 0 {
			t.Fatalf("List(parent) = %#v, want deleted child omitted", children)
		}
	}

	if _, err := cs.Get(child.ID); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("Get after delete error = %v, want ErrNotFound", err)
	}
}

func TestCachingStoreUpdateRefreshFailureAppliesWriteThroughState(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{Title: "before"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	backing := &dirtyGetRaceStore{Store: mem}
	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	firstTitle := "after first update"
	backing.mu.Lock()
	backing.failNextGet = true
	backing.mu.Unlock()
	if err := cs.Update(original.ID, beads.UpdateOpts{Title: &firstTitle}); err != nil {
		t.Fatalf("Update(first): %v", err)
	}

	got, err := cs.Get(original.ID)
	if err != nil {
		t.Fatalf("Get after refresh failure: %v", err)
	}
	if got.Title != firstTitle {
		t.Fatalf("Get title after refresh failure = %q, want %q", got.Title, firstTitle)
	}
}

func TestCachingStoreUpdateReflectsWriteIntentWhenImmediateReadIsStale(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{
		Title:    "root",
		Labels:   []string{"root", "needs-update"},
		Metadata: map[string]string{"real_world_app.contract.run_id": "r1"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	backing := &staleReadAfterUpdateStore{
		Store: mem,
		stale: original,
	}
	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	status := "in_progress"
	if err := cs.Update(original.ID, beads.UpdateOpts{
		Status:       &status,
		Labels:       []string{"verified"},
		RemoveLabels: []string{"needs-update"},
		Metadata: map[string]string{
			"real_world_app.contract.metadata_update": "true",
		},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	got, err := cs.Get(original.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "in_progress" {
		t.Fatalf("status = %q, want in_progress", got.Status)
	}
	if got.Metadata["real_world_app.contract.metadata_update"] != "true" || got.Metadata["real_world_app.contract.run_id"] != "r1" {
		t.Fatalf("metadata = %#v, want original plus update", got.Metadata)
	}
	if !containsString(got.Labels, "verified") || containsString(got.Labels, "needs-update") {
		t.Fatalf("labels = %#v, want verified without needs-update", got.Labels)
	}
}

func TestCachingStoreUpdateReflectsWriteIntentWhenRefreshFails(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{
		Title:    "root",
		Status:   "open",
		Labels:   []string{"root", "needs-update"},
		Metadata: map[string]string{"real_world_app.contract.run_id": "r1"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	backing := &getFailsAfterUpdateStore{Store: mem}
	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	status := "in_progress"
	if err := cs.Update(original.ID, beads.UpdateOpts{
		Status:       &status,
		Labels:       []string{"verified"},
		RemoveLabels: []string{"needs-update"},
		Metadata: map[string]string{
			"real_world_app.contract.metadata_update": "true",
		},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	got, err := cs.Get(original.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "in_progress" {
		t.Fatalf("status = %q, want in_progress", got.Status)
	}
	if got.Metadata["real_world_app.contract.metadata_update"] != "true" || got.Metadata["real_world_app.contract.run_id"] != "r1" {
		t.Fatalf("metadata = %#v, want original plus update", got.Metadata)
	}
	if !containsString(got.Labels, "verified") || containsString(got.Labels, "needs-update") {
		t.Fatalf("labels = %#v, want verified without needs-update", got.Labels)
	}
}

func TestCachingStoreLocalWriteIgnoresDelayedStaleEvent(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{
		Title:  "mail",
		Type:   "message",
		Labels: []string{"thread:abc"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	if err := cs.Update(original.ID, beads.UpdateOpts{Labels: []string{"read"}}); err != nil {
		t.Fatalf("Mark read update: %v", err)
	}
	staleReadEvent, err := mem.Get(original.ID)
	if err != nil {
		t.Fatalf("Get stale read event: %v", err)
	}
	if err := cs.Update(original.ID, beads.UpdateOpts{RemoveLabels: []string{"read"}}); err != nil {
		t.Fatalf("Mark unread update: %v", err)
	}

	payload, err := json.Marshal(staleReadEvent)
	if err != nil {
		t.Fatalf("Marshal stale read event: %v", err)
	}
	cs.ApplyEvent("bead.updated", payload)

	got, err := cs.Get(original.ID)
	if err != nil {
		t.Fatalf("Get after delayed stale event: %v", err)
	}
	if containsString(got.Labels, "read") {
		t.Fatalf("labels after delayed stale event = %#v, want read label removed", got.Labels)
	}
	if !containsString(got.Labels, "thread:abc") {
		t.Fatalf("labels after delayed stale event = %#v, want thread label preserved", got.Labels)
	}
}

func TestCachingStoreLocalWriteIgnoresDelayedStaleEventAfterLiveRefresh(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{
		Title:  "mail",
		Type:   "message",
		Labels: []string{"thread:abc"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	if err := cs.Update(original.ID, beads.UpdateOpts{
		Labels:   []string{"read"},
		Metadata: map[string]string{"mail.read": "true"},
	}); err != nil {
		t.Fatalf("Mark read update: %v", err)
	}
	staleReadEvent, err := mem.Get(original.ID)
	if err != nil {
		t.Fatalf("Get stale read event: %v", err)
	}
	if err := cs.Update(original.ID, beads.UpdateOpts{
		RemoveLabels: []string{"read"},
		Metadata:     map[string]string{"mail.read": "false"},
	}); err != nil {
		t.Fatalf("Mark unread update: %v", err)
	}

	if _, err := cs.List(beads.ListQuery{Live: true, Type: "message", AllowScan: true}); err != nil {
		t.Fatalf("Live list refresh: %v", err)
	}

	payload, err := json.Marshal(staleReadEvent)
	if err != nil {
		t.Fatalf("Marshal stale read event: %v", err)
	}
	cs.ApplyEvent("bead.updated", payload)

	got, err := cs.Get(original.ID)
	if err != nil {
		t.Fatalf("Get after delayed stale event: %v", err)
	}
	if containsString(got.Labels, "read") {
		t.Fatalf("labels after delayed stale event = %#v, want read label removed", got.Labels)
	}
	if got.Metadata["mail.read"] != "false" {
		t.Fatalf("mail.read after delayed stale event = %q, want false; metadata=%v", got.Metadata["mail.read"], got.Metadata)
	}
}

func TestCachingStoreLiveListDoesNotOverwriteRecentLocalWriteWithStaleBackingRows(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{
		Title:  "mail",
		Status: "open",
		Type:   "message",
		Labels: []string{"thread:abc"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	store := &staleListAfterUpdateStore{
		Store: mem,
		stale: []beads.Bead{original},
	}
	cs := beads.NewCachingStoreForTest(store, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	if err := cs.Update(original.ID, beads.UpdateOpts{
		Labels:   []string{"read"},
		Metadata: map[string]string{"mail.read": "true"},
	}); err != nil {
		t.Fatalf("Mark read update: %v", err)
	}
	store.setStaleListCount(1)

	items, err := cs.List(beads.ListQuery{Live: true, Type: "message", Status: "open", AllowScan: true})
	if err != nil {
		t.Fatalf("Live list refresh: %v", err)
	}
	got, ok := findTestBead(items, original.ID)
	if !ok {
		t.Fatalf("Live list did not return %s: %#v", original.ID, items)
	}
	if !containsString(got.Labels, "read") || got.Metadata["mail.read"] != "true" {
		t.Fatalf("live list stale row overwrote local read state: labels=%#v metadata=%#v", got.Labels, got.Metadata)
	}

	cached, err := cs.Get(original.ID)
	if err != nil {
		t.Fatalf("Get after stale live list: %v", err)
	}
	if !containsString(cached.Labels, "read") || cached.Metadata["mail.read"] != "true" {
		t.Fatalf("cached read state after stale live list = labels=%#v metadata=%#v, want read=true", cached.Labels, cached.Metadata)
	}
}

func TestCachingStoreLiveListDoesNotOverwriteRecentLocalWriteWhenBackingOmitsRow(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{
		Title:    "claimed work",
		Assignee: "worker",
		Status:   "open",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	store := &omittingLiveListGetStore{Store: mem}
	cs := beads.NewCachingStoreForTest(store, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	status := "in_progress"
	if err := cs.Update(original.ID, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("Update local status: %v", err)
	}
	store.omitLiveListOnce()
	store.returnStaleGetOnce(original)

	if _, err := cs.List(beads.ListQuery{Status: "in_progress", Assignee: "worker", Live: true}); err != nil {
		t.Fatalf("Live list refresh: %v", err)
	}
	cs.ApplyEvent("bead.updated", json.RawMessage(`{"id":"`+original.ID+`","status":"open"}`))

	got, err := cs.Get(original.ID)
	if err != nil {
		t.Fatalf("Get after omitted live row: %v", err)
	}
	if got.Status != "in_progress" {
		t.Fatalf("status after omitted live row = %q, want in_progress", got.Status)
	}
}

func TestCachingStoreLiveListRemovesDeletedRowsMissingFromBacking(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{
		Title:    "delete me",
		Assignee: "worker",
		Status:   "open",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if err := mem.Delete(original.ID); err != nil {
		t.Fatalf("Delete backing: %v", err)
	}

	live, err := cs.List(beads.ListQuery{Status: "open", Assignee: "worker", Live: true})
	if err != nil {
		t.Fatalf("Live list refresh: %v", err)
	}
	if len(live) != 0 {
		t.Fatalf("live list after backing delete = %+v, want no rows", live)
	}

	cached, err := cs.Handles().Cached.List(beads.ListQuery{Status: "open", Assignee: "worker"})
	if err != nil {
		t.Fatalf("Cached List after backing delete: %v", err)
	}
	if len(cached) != 0 {
		t.Fatalf("cached list after backing delete = %+v, want no rows", cached)
	}
	if got, err := cs.Get(original.ID); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("Get after backing delete = (%+v, %v), want ErrNotFound", got, err)
	}
}

func TestCachingStoreLiveListDoesNotRemoveRecentLocalWriteWhenBackingReportsNotFound(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{
		Title:    "claimed work",
		Assignee: "worker",
		Status:   "open",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	store := &omittingLiveListGetStore{Store: mem}
	cs := beads.NewCachingStoreForTest(store, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	status := "in_progress"
	if err := cs.Update(original.ID, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("Update local status: %v", err)
	}
	store.omitLiveListOnce()
	store.returnNotFoundGetOnce(original.ID)

	if _, err := cs.List(beads.ListQuery{Status: "in_progress", Assignee: "worker", Live: true}); err != nil {
		t.Fatalf("Live list refresh: %v", err)
	}

	cached, err := cs.Handles().Cached.List(beads.ListQuery{Status: "in_progress", Assignee: "worker"})
	if err != nil {
		t.Fatalf("Cached List after omitted live row: %v", err)
	}
	if len(cached) != 1 || cached[0].ID != original.ID {
		t.Fatalf("cached list after omitted live row = %+v, want locally updated row %s", cached, original.ID)
	}
}

func TestCachingStoreUpdateDoesNotDuplicateAuthoritativeLabels(t *testing.T) {
	mem := beads.NewMemStore()
	original, err := mem.Create(beads.Bead{
		Title:  "root",
		Labels: []string{"root"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	if err := cs.Update(original.ID, beads.UpdateOpts{Labels: []string{"verified"}}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	got, err := cs.ListOpen()
	if err != nil {
		t.Fatalf("ListOpen: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("ListOpen returned %d beads, want 1", len(got))
	}
	verifiedCount := 0
	for _, label := range got[0].Labels {
		if label == "verified" {
			verifiedCount++
		}
	}
	if verifiedCount != 1 {
		t.Fatalf("labels = %#v, want exactly one verified label", got[0].Labels)
	}
}

type staleReadAfterUpdateStore struct {
	beads.Store
	mu        sync.Mutex
	stale     beads.Bead
	returnOld bool
}

type getFailsAfterUpdateStore struct {
	beads.Store
	mu      sync.Mutex
	failGet bool
}

func (s *getFailsAfterUpdateStore) Update(id string, opts beads.UpdateOpts) error {
	if err := s.Store.Update(id, opts); err != nil {
		return err
	}
	s.mu.Lock()
	s.failGet = true
	s.mu.Unlock()
	return nil
}

func (s *getFailsAfterUpdateStore) Get(id string) (beads.Bead, error) {
	s.mu.Lock()
	if s.failGet {
		s.failGet = false
		s.mu.Unlock()
		return beads.Bead{}, errors.New("refresh failed")
	}
	s.mu.Unlock()
	return s.Store.Get(id)
}

type sparseCreateStore struct {
	beads.Store
}

func (s *sparseCreateStore) Create(b beads.Bead) (beads.Bead, error) {
	created, err := s.Store.Create(b)
	if err != nil {
		return beads.Bead{}, err
	}
	return beads.Bead{ID: created.ID, Title: created.Title}, nil
}

func (s *staleReadAfterUpdateStore) Update(id string, opts beads.UpdateOpts) error {
	if err := s.Store.Update(id, opts); err != nil {
		return err
	}
	s.mu.Lock()
	s.returnOld = true
	s.mu.Unlock()
	return nil
}

func (s *staleReadAfterUpdateStore) Get(id string) (beads.Bead, error) {
	s.mu.Lock()
	if s.returnOld && id == s.stale.ID {
		s.returnOld = false
		stale := s.stale
		s.mu.Unlock()
		return stale, nil
	}
	s.mu.Unlock()
	return s.Store.Get(id)
}

type staleReadsAfterUpdateStore struct {
	beads.Store
	mu             sync.Mutex
	stale          beads.Bead
	staleReadCount int
}

func (s *staleReadsAfterUpdateStore) Update(id string, opts beads.UpdateOpts) error {
	return s.Store.Update(id, opts)
}

func (s *staleReadsAfterUpdateStore) Get(id string) (beads.Bead, error) {
	s.mu.Lock()
	if s.staleReadCount > 0 && id == s.stale.ID {
		s.staleReadCount--
		stale := s.stale
		s.mu.Unlock()
		return stale, nil
	}
	s.mu.Unlock()
	return s.Store.Get(id)
}

type staleListAfterUpdateStore struct {
	beads.Store
	mu             sync.Mutex
	stale          []beads.Bead
	staleListCount int
}

func (s *staleListAfterUpdateStore) setStaleListCount(count int) {
	s.mu.Lock()
	s.staleListCount = count
	s.mu.Unlock()
}

func (s *staleListAfterUpdateStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	s.mu.Lock()
	if s.staleListCount > 0 && query.Live {
		s.staleListCount--
		stale := append([]beads.Bead(nil), s.stale...)
		s.mu.Unlock()
		return stale, nil
	}
	s.mu.Unlock()
	return s.Store.List(query)
}

type omittingLiveListGetStore struct {
	beads.Store
	mu               sync.Mutex
	omitLiveCount    int
	staleGet         beads.Bead
	staleGetCount    int
	notFoundGetID    string
	notFoundGetCount int
}

func (s *omittingLiveListGetStore) omitLiveListOnce() {
	s.mu.Lock()
	s.omitLiveCount = 1
	s.mu.Unlock()
}

func (s *omittingLiveListGetStore) returnStaleGetOnce(stale beads.Bead) {
	s.mu.Lock()
	s.staleGet = stale
	s.staleGetCount = 1
	s.mu.Unlock()
}

func (s *omittingLiveListGetStore) returnNotFoundGetOnce(id string) {
	s.mu.Lock()
	s.notFoundGetID = id
	s.notFoundGetCount = 1
	s.mu.Unlock()
}

func (s *omittingLiveListGetStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	s.mu.Lock()
	if s.omitLiveCount > 0 && query.Live {
		s.omitLiveCount--
		s.mu.Unlock()
		return nil, nil
	}
	s.mu.Unlock()
	return s.Store.List(query)
}

func (s *omittingLiveListGetStore) Get(id string) (beads.Bead, error) {
	s.mu.Lock()
	if s.staleGetCount > 0 && id == s.staleGet.ID {
		s.staleGetCount--
		stale := s.staleGet
		s.mu.Unlock()
		return stale, nil
	}
	if s.notFoundGetCount > 0 && id == s.notFoundGetID {
		s.notFoundGetCount--
		s.mu.Unlock()
		return beads.Bead{}, beads.ErrNotFound
	}
	s.mu.Unlock()
	return s.Store.Get(id)
}

type nonBdCachingBacking struct {
	beads.Store
	listCalls int
}

func (s *nonBdCachingBacking) List(query beads.ListQuery) ([]beads.Bead, error) {
	s.listCalls++
	return s.Store.List(query)
}

type primeRaceStore struct {
	beads.Store
	started chan struct{}
	release chan struct{}
	stale   []beads.Bead
	once    sync.Once
}

func (s *primeRaceStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if !query.AllowScan {
		return s.Store.List(query)
	}
	s.once.Do(func() {
		close(s.started)
	})
	<-s.release
	return append([]beads.Bead(nil), s.stale...), nil
}

type parentListRaceStore struct {
	beads.Store
	parentID string
	started  chan struct{}
	release  chan struct{}
	stale    []beads.Bead
	once     sync.Once
}

func (s *parentListRaceStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.ParentID != s.parentID {
		return s.Store.List(query)
	}
	s.once.Do(func() {
		close(s.started)
	})
	<-s.release
	return append([]beads.Bead(nil), s.stale...), nil
}

type dirtyGetRaceStore struct {
	beads.Store
	mu          sync.Mutex
	failNextGet bool
}

func (s *dirtyGetRaceStore) Get(id string) (beads.Bead, error) {
	s.mu.Lock()
	if s.failNextGet {
		s.failNextGet = false
		s.mu.Unlock()
		return beads.Bead{}, errors.New("transient get failure")
	}
	s.mu.Unlock()
	return s.Store.Get(id)
}

type updateRefreshStore struct {
	beads.Store
	fresh map[string]beads.Bead
}

func (s *updateRefreshStore) Get(id string) (beads.Bead, error) {
	if b, ok := s.fresh[id]; ok {
		return b, nil
	}
	return s.Store.Get(id)
}

func TestCachingStoreGetFallsBackForClosedBeadsAfterPrime(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	closed, err := mem.Create(beads.Bead{Title: "Closed"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := mem.Close(closed.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if items, err := cs.ListOpen(); err != nil {
		t.Fatalf("ListOpen: %v", err)
	} else if len(items) != 0 {
		t.Fatalf("ListOpen len = %d, want 0 active items", len(items))
	}

	got, err := cs.Get(closed.ID)
	if err != nil {
		t.Fatalf("Get(closed): %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed", got.Status)
	}
}

type countingGetStore struct {
	beads.Store
	mu   sync.Mutex
	gets int
}

func (s *countingGetStore) Get(id string) (beads.Bead, error) {
	s.mu.Lock()
	s.gets++
	s.mu.Unlock()
	return s.Store.Get(id)
}

func (s *countingGetStore) resetGets() {
	s.mu.Lock()
	s.gets = 0
	s.mu.Unlock()
}

func (s *countingGetStore) getCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

func TestCachingStoreReadyTreatsMissingDepTargetAsClosedWithoutBackingGet(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	blocker, err := mem.Create(beads.Bead{Title: "Closed blocker"})
	if err != nil {
		t.Fatalf("Create(blocker): %v", err)
	}
	if err := mem.Close(blocker.ID); err != nil {
		t.Fatalf("Close(blocker): %v", err)
	}
	ready, err := mem.Create(beads.Bead{Title: "Ready after closed blocker"})
	if err != nil {
		t.Fatalf("Create(ready): %v", err)
	}
	if err := mem.DepAdd(ready.ID, blocker.ID, "blocks"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}

	backing := &countingGetStore{Store: mem}
	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	backing.resetGets()

	got, err := cs.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	if len(got) != 1 || got[0].ID != ready.ID {
		t.Fatalf("Ready() = %v, want only %s", got, ready.ID)
	}
	if gets := backing.getCount(); gets != 0 {
		t.Fatalf("Ready() performed %d backing Get calls, want 0", gets)
	}
}

func TestCachingStoreCachedReadyUsesPrimedDependencies(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
	if err != nil {
		t.Fatalf("Create(blocker): %v", err)
	}
	blocked, err := mem.Create(beads.Bead{Title: "Blocked"})
	if err != nil {
		t.Fatalf("Create(blocked): %v", err)
	}
	ready, err := mem.Create(beads.Bead{Title: "Ready"})
	if err != nil {
		t.Fatalf("Create(ready): %v", err)
	}
	if err := mem.DepAdd(blocked.ID, blocker.ID, "blocks"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}

	cache := beads.NewCachingStoreForTest(mem, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}
	got, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable")
	}
	ids := map[string]bool{}
	for _, b := range got {
		ids[b.ID] = true
	}
	if !ids[blocker.ID] || !ids[ready.ID] || ids[blocked.ID] {
		t.Fatalf("CachedReady ids = %v, want blocker and ready only", ids)
	}
}

// TestCachingStoreCachedReadyExcludesFutureDeferredBead pins that the cached
// read model honors defer_until the same way bd ready does: a bead deferred
// into the future is not "ready" even though it is open with no blocking deps,
// while a past/nil defer is ready. Regression guard for the cross-batch defer
// being bypassed by the scale-check's CachedReady path.
func TestCachingStoreCachedReadyExcludesFutureDeferredBead(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	ready, err := mem.Create(beads.Bead{Title: "Ready"})
	if err != nil {
		t.Fatalf("Create(ready): %v", err)
	}
	future := time.Now().UTC().Add(24 * time.Hour)
	deferred, err := mem.Create(beads.Bead{Title: "Deferred", DeferUntil: &future})
	if err != nil {
		t.Fatalf("Create(deferred): %v", err)
	}
	past := time.Now().UTC().Add(-24 * time.Hour)
	pastDeferred, err := mem.Create(beads.Bead{Title: "PastDeferred", DeferUntil: &past})
	if err != nil {
		t.Fatalf("Create(pastDeferred): %v", err)
	}

	cache := beads.NewCachingStoreForTest(mem, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}
	got, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable")
	}
	ids := map[string]bool{}
	for _, b := range got {
		ids[b.ID] = true
	}
	if !ids[ready.ID] {
		t.Errorf("CachedReady omitted non-deferred bead %s; ids=%v", ready.ID, ids)
	}
	if ids[deferred.ID] {
		t.Errorf("CachedReady included future-deferred bead %s; ids=%v", deferred.ID, ids)
	}
	if !ids[pastDeferred.ID] {
		t.Errorf("CachedReady omitted past-deferred (ready) bead %s; ids=%v", pastDeferred.ID, ids)
	}

	gotReady, err := cache.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	readyIDs := map[string]bool{}
	for _, b := range gotReady {
		readyIDs[b.ID] = true
	}
	if !readyIDs[ready.ID] || !readyIDs[pastDeferred.ID] {
		t.Fatalf("Ready ids = %v, want ready and past-deferred beads", readyIDs)
	}
	if readyIDs[deferred.ID] {
		t.Fatalf("Ready ids = %v, future-deferred bead %s must be hidden", readyIDs, deferred.ID)
	}
}

func TestCachingStoreApplyEventUpdatesCachedReadyFields(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	deferredByEvent, err := mem.Create(beads.Bead{Title: "Deferred by event"})
	if err != nil {
		t.Fatalf("Create(deferredByEvent): %v", err)
	}
	ephemeralByEvent, err := mem.Create(beads.Bead{Title: "Ephemeral by event"})
	if err != nil {
		t.Fatalf("Create(ephemeralByEvent): %v", err)
	}

	cache := beads.NewCachingStoreForTest(mem, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}
	assertCachedReadyHas(t, cache, deferredByEvent.ID, true)
	assertCachedReadyHas(t, cache, ephemeralByEvent.ID, true)

	future := time.Now().UTC().Add(24 * time.Hour)
	mem.WriteRowForTest(deferredByEvent.ID, func(b *beads.Bead) { b.DeferUntil = &future })
	mem.WriteRowForTest(ephemeralByEvent.ID, func(b *beads.Bead) { b.Ephemeral = true })
	cache.ApplyEvent("bead.updated", []byte(`{"id":"`+deferredByEvent.ID+`","defer_until":"`+future.Format(time.RFC3339Nano)+`"}`))
	cache.ApplyEvent("bead.updated", []byte(`{"id":"`+ephemeralByEvent.ID+`","ephemeral":true}`))

	got, err := cache.Get(deferredByEvent.ID)
	if err != nil {
		t.Fatalf("Get(deferredByEvent): %v", err)
	}
	if got.DeferUntil == nil || !got.DeferUntil.Equal(future) {
		t.Fatalf("DeferUntil after event = %v, want %s", got.DeferUntil, future.Format(time.RFC3339Nano))
	}
	got, err = cache.Get(ephemeralByEvent.ID)
	if err != nil {
		t.Fatalf("Get(ephemeralByEvent): %v", err)
	}
	if !got.Ephemeral {
		t.Fatal("Ephemeral after event = false, want true")
	}
	assertCachedReadyHas(t, cache, deferredByEvent.ID, false)
	assertCachedReadyHas(t, cache, ephemeralByEvent.ID, false)
}

func TestCachingStoreCachedReadyUsesWriteThroughDependencies(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
	if err != nil {
		t.Fatalf("Create(blocker): %v", err)
	}
	blocked, err := mem.Create(beads.Bead{Title: "Blocked"})
	if err != nil {
		t.Fatalf("Create(blocked): %v", err)
	}

	cache := beads.NewCachingStoreForTest(mem, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}
	if err := cache.DepAdd(blocked.ID, blocker.ID, "blocks"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}

	got, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable")
	}
	ids := map[string]bool{}
	for _, b := range got {
		ids[b.ID] = true
	}
	if !ids[blocker.ID] || ids[blocked.ID] {
		t.Fatalf("CachedReady ids = %v, want blocker only", ids)
	}
}

func TestCachingStoreReadyFallsBackAfterDependencyOmittingUpdateEvent(t *testing.T) {
	t.Parallel()

	t.Run("external dep add", func(t *testing.T) {
		mem := beads.NewMemStore()
		blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
		if err != nil {
			t.Fatalf("Create(blocker): %v", err)
		}
		target, err := mem.Create(beads.Bead{Title: "Target"})
		if err != nil {
			t.Fatalf("Create(target): %v", err)
		}
		cache := beads.NewCachingStoreForTest(mem, nil)
		if err := cache.Prime(context.Background()); err != nil {
			t.Fatalf("Prime: %v", err)
		}

		if err := mem.DepAdd(target.ID, blocker.ID, "blocks"); err != nil {
			t.Fatalf("backing DepAdd: %v", err)
		}
		cache.ApplyEvent("bead.updated", dependencyOmittingUpdatePayload(t, target))

		if ready, ok := cache.CachedReady(); ok {
			t.Fatalf("CachedReady remained authoritative after dependency-omitting dep-add event: %v", ready)
		}
		ready, err := cache.Ready()
		if err != nil {
			t.Fatalf("Ready: %v", err)
		}
		if containsBeadID(ready, target.ID) {
			t.Fatalf("Ready = %v, want backing dependency add to block %s", ready, target.ID)
		}
	})

	t.Run("external dep remove", func(t *testing.T) {
		mem := beads.NewMemStore()
		blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
		if err != nil {
			t.Fatalf("Create(blocker): %v", err)
		}
		target, err := mem.Create(beads.Bead{Title: "Target"})
		if err != nil {
			t.Fatalf("Create(target): %v", err)
		}
		if err := mem.DepAdd(target.ID, blocker.ID, "blocks"); err != nil {
			t.Fatalf("DepAdd: %v", err)
		}
		cache := beads.NewCachingStoreForTest(mem, nil)
		if err := cache.Prime(context.Background()); err != nil {
			t.Fatalf("Prime: %v", err)
		}
		cache.ApplyEvent("bead.updated", dependencySnapshotUpdatePayload(t, target, []beads.Dep{{
			IssueID:     target.ID,
			DependsOnID: blocker.ID,
			Type:        "blocks",
		}}))

		if err := mem.DepRemove(target.ID, blocker.ID); err != nil {
			t.Fatalf("backing DepRemove: %v", err)
		}
		cache.ApplyEvent("bead.updated", dependencyOmittingUpdatePayload(t, target))

		if ready, ok := cache.CachedReady(); ok {
			t.Fatalf("CachedReady remained authoritative after dependency-omitting dep-remove event: %v", ready)
		}
		ready, err := cache.Ready()
		if err != nil {
			t.Fatalf("Ready: %v", err)
		}
		if !containsBeadID(ready, target.ID) {
			t.Fatalf("Ready = %v, want backing dependency removal to unblock %s", ready, target.ID)
		}
	})
}

func TestCachingStoreUpdatedEventForNewBeadDoesNotTreatUnknownDepsAsEmpty(t *testing.T) {
	t.Parallel()

	mem := beads.NewMemStore()
	blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
	if err != nil {
		t.Fatalf("Create(blocker): %v", err)
	}
	cache := beads.NewCachingStoreForTest(mem, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	target, err := mem.Create(beads.Bead{Title: "Target", Needs: []string{blocker.ID}})
	if err != nil {
		t.Fatalf("Create(target): %v", err)
	}
	cache.ApplyEvent("bead.updated", dependencyOmittingUpdatePayload(t, target))

	ready, ok := cache.CachedReady()
	if ok && containsBeadID(ready, target.ID) {
		t.Fatalf("CachedReady = %v, want new bead dependency coverage not treated as empty", ready)
	}
}

func TestCachingStoreCachedReadyIgnoresStaleDependencyEventsAfterLocalMutation(t *testing.T) {
	t.Parallel()

	t.Run("dep add", func(t *testing.T) {
		mem := beads.NewMemStore()
		blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
		if err != nil {
			t.Fatalf("Create(blocker): %v", err)
		}
		target, err := mem.Create(beads.Bead{Title: "Target"})
		if err != nil {
			t.Fatalf("Create(target): %v", err)
		}
		cache := beads.NewCachingStoreForTest(mem, nil)
		if err := cache.PrimeActive(); err != nil {
			t.Fatalf("PrimeActive: %v", err)
		}
		if err := cache.DepAdd(target.ID, blocker.ID, "blocks"); err != nil {
			t.Fatalf("DepAdd: %v", err)
		}

		cache.ApplyEvent("bead.updated", []byte(`{"id":"`+target.ID+`","title":"Target","status":"open","issue_type":"task","dependencies":[]}`))

		ready, ok := cache.CachedReady()
		if !ok {
			t.Fatal("CachedReady reported cache unavailable")
		}
		ids := map[string]bool{}
		for _, b := range ready {
			ids[b.ID] = true
		}
		if ids[target.ID] {
			t.Fatalf("CachedReady ids = %v, want stale event to leave target blocked", ids)
		}
	})

	t.Run("dep remove", func(t *testing.T) {
		mem := beads.NewMemStore()
		blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
		if err != nil {
			t.Fatalf("Create(blocker): %v", err)
		}
		// The edge is added, not created through Needs: a MemStore row keeps
		// its create-time Needs after DepRemove, so its point read would
		// confirm the stale event (mc-xlphf); bd, SQLite and native rows
		// carry their edges from the deps table.
		target, err := mem.Create(beads.Bead{Title: "Target"})
		if err != nil {
			t.Fatalf("Create(target): %v", err)
		}
		if err := mem.DepAdd(target.ID, blocker.ID, "blocks"); err != nil {
			t.Fatalf("DepAdd: %v", err)
		}
		cache := beads.NewCachingStoreForTest(mem, nil)
		if err := cache.PrimeActive(); err != nil {
			t.Fatalf("PrimeActive: %v", err)
		}
		if err := cache.DepRemove(target.ID, blocker.ID); err != nil {
			t.Fatalf("DepRemove: %v", err)
		}

		cache.ApplyEvent("bead.updated", []byte(`{"id":"`+target.ID+`","title":"Target","status":"open","issue_type":"task","needs":["`+blocker.ID+`"]}`))

		ready, ok := cache.CachedReady()
		if !ok {
			t.Fatal("CachedReady reported cache unavailable")
		}
		ids := map[string]bool{}
		for _, b := range ready {
			ids[b.ID] = true
		}
		if !ids[target.ID] {
			t.Fatalf("CachedReady ids = %v, want stale event to leave target ready", ids)
		}
	})
}

func TestCachingStoreCachedReadyIgnoresStaleDependencyEventsAfterEventMutation(t *testing.T) {
	t.Parallel()

	mem := beads.NewMemStore()
	closedBlocker, err := mem.Create(beads.Bead{Title: "Closed blocker"})
	if err != nil {
		t.Fatalf("Create(closed blocker): %v", err)
	}
	closed := "closed"
	if err := mem.Update(closedBlocker.ID, beads.UpdateOpts{Status: &closed}); err != nil {
		t.Fatalf("Update(closed blocker): %v", err)
	}
	openBlocker, err := mem.Create(beads.Bead{Title: "Open blocker"})
	if err != nil {
		t.Fatalf("Create(open blocker): %v", err)
	}
	target, err := mem.Create(beads.Bead{Title: "Target"})
	if err != nil {
		t.Fatalf("Create(target): %v", err)
	}
	cache := beads.NewCachingStoreForTest(mem, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}

	cache.ApplyEvent("bead.updated", []byte(`{"id":"`+target.ID+`","title":"Target","status":"open","issue_type":"task","dependencies":[{"issue_id":"`+target.ID+`","depends_on_id":"`+closedBlocker.ID+`","type":"blocks"},{"issue_id":"`+target.ID+`","depends_on_id":"`+openBlocker.ID+`","type":"blocks"}]}`))
	cache.ApplyEvent("bead.updated", []byte(`{"id":"`+target.ID+`","title":"Target","status":"open","issue_type":"task","dependencies":[{"issue_id":"`+target.ID+`","depends_on_id":"`+closedBlocker.ID+`","type":"blocks"}]}`))

	ready, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable")
	}
	ids := map[string]bool{}
	for _, b := range ready {
		ids[b.ID] = true
	}
	if ids[target.ID] {
		t.Fatalf("CachedReady ids = %v, want stale dependency event to leave target blocked by %s", ids, openBlocker.ID)
	}
}

func TestCachingStoreCachedReadyUsesCompleteCreatedEventDependencies(t *testing.T) {
	t.Parallel()
	backing := beads.NewMemStore()
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}
	// The row lands out of band, so only its event brings it into the cache.
	created, err := backing.Create(beads.Bead{Title: "Event task", Status: "open", Type: "task"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	cache.ApplyEvent("bead.created", []byte(`{"id":"`+created.ID+`","title":"Event task","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z"}`))

	ready, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable")
	}
	if len(ready) != 1 || ready[0].ID != created.ID {
		t.Fatalf("CachedReady = %#v, want event-created bead", ready)
	}
}

func TestCachingStoreCachedReadyUsesCompleteUpdatedEventDependencies(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
	if err != nil {
		t.Fatalf("Create(blocker): %v", err)
	}
	target, err := mem.Create(beads.Bead{Title: "Event target"})
	if err != nil {
		t.Fatalf("Create(target): %v", err)
	}
	cache := beads.NewCachingStoreForTest(mem, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}

	cache.ApplyEvent("bead.updated", []byte(`{"id":"`+target.ID+`","title":"Event target","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z","dependencies":[{"issue_id":"`+target.ID+`","depends_on_id":"`+blocker.ID+`","type":"blocks"}]}`))
	ready, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable after dependency update")
	}
	ids := map[string]bool{}
	for _, b := range ready {
		ids[b.ID] = true
	}
	if ids[target.ID] {
		t.Fatalf("CachedReady ids = %v, want target blocked by updated dependencies", ids)
	}

	cache.ApplyEvent("bead.updated", []byte(`{"id":"`+target.ID+`","title":"Event target","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z"}`))
	if ready, ok = cache.CachedReady(); ok {
		t.Fatalf("CachedReady remained authoritative after dependency-omitting update: %v", ready)
	}
}

func TestCachingStoreCachedReadyUnavailableForPartialEventDependencies(t *testing.T) {
	t.Parallel()
	backing := beads.NewMemStore()
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}
	// The row lands out of band, so only its event brings it into the cache.
	created, err := backing.Create(beads.Bead{Title: "Event task", Status: "open"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	cache.ApplyEvent("bead.created", []byte(`{"id":"`+created.ID+`","status":"open"}`))

	if ready, ok := cache.CachedReady(); ok {
		t.Fatalf("CachedReady ok with unknown event dependency coverage, ready=%v", ready)
	}
}

func TestCachingStoreCachedReadyRefreshesEventNeedsDependencies(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
	if err != nil {
		t.Fatalf("Create(blocker): %v", err)
	}
	target, err := mem.Create(beads.Bead{Title: "Event target"})
	if err != nil {
		t.Fatalf("Create(target): %v", err)
	}
	cache := beads.NewCachingStoreForTest(mem, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}

	cache.ApplyEvent("bead.updated", []byte(`{"id":"`+target.ID+`","title":"Event target","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z","needs":["`+blocker.ID+`"]}`))
	ready, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable after needs add")
	}
	ids := map[string]bool{}
	for _, b := range ready {
		ids[b.ID] = true
	}
	if ids[target.ID] {
		t.Fatalf("CachedReady ids = %v, want target blocked by event needs", ids)
	}

	cache.ApplyEvent("bead.updated", []byte(`{"id":"`+target.ID+`","title":"Event target","status":"open","issue_type":"task","created_at":"2026-01-01T00:00:00Z"}`))
	if ready, ok = cache.CachedReady(); ok {
		t.Fatalf("CachedReady remained authoritative after dependency-omitting update: %v", ready)
	}
}

func TestCachingStoreCachedReadyClearsExplicitEventNeeds(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
	if err != nil {
		t.Fatalf("Create(blocker): %v", err)
	}
	target, err := mem.Create(beads.Bead{Title: "Event target", Needs: []string{blocker.ID}})
	if err != nil {
		t.Fatalf("Create(target): %v", err)
	}
	cache := beads.NewCachingStoreForTest(mem, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}

	cache.ApplyEvent("bead.updated", []byte(`{"id":"`+target.ID+`","title":"Event target","status":"open","issue_type":"task","needs":[]}`))
	ready, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable after explicit needs clear")
	}
	ids := map[string]bool{}
	for _, b := range ready {
		ids[b.ID] = true
	}
	if !ids[target.ID] {
		t.Fatalf("CachedReady ids = %v, want target ready after explicit needs clear", ids)
	}
}

func TestCachingStoreUpdateClearsCachedDependenciesFromFreshBead(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	blocker, err := mem.Create(beads.Bead{Title: "Blocker"})
	if err != nil {
		t.Fatalf("Create(blocker): %v", err)
	}
	blocked, err := mem.Create(beads.Bead{Title: "Blocked", Needs: []string{blocker.ID}})
	if err != nil {
		t.Fatalf("Create(blocked): %v", err)
	}
	backing := &updateRefreshStore{
		Store: beads.NewMemStoreFrom(2, []beads.Bead{blocker, blocked}, nil),
		fresh: make(map[string]beads.Bead),
	}
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}

	fresh := blocked
	fresh.Title = "Cleared"
	fresh.Needs = nil
	fresh.Dependencies = nil
	backing.fresh[blocked.ID] = fresh
	title := "Cleared"
	if err := cache.Update(blocked.ID, beads.UpdateOpts{Title: &title}); err != nil {
		t.Fatalf("Update(blocked): %v", err)
	}

	ready, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable")
	}
	ids := map[string]bool{}
	for _, b := range ready {
		ids[b.ID] = true
	}
	if !ids[blocked.ID] {
		t.Fatalf("CachedReady ids = %v, want update refresh to clear stale deps", ids)
	}
}

func TestCachingStoreListPartialAllowScanReturnsCompleteActiveSnapshot(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	openBead, err := mem.Create(beads.Bead{Title: "Open"})
	if err != nil {
		t.Fatalf("Create(open): %v", err)
	}
	inProgress, err := mem.Create(beads.Bead{Title: "In progress", Status: "in_progress"})
	if err != nil {
		t.Fatalf("Create(in_progress): %v", err)
	}
	closed, err := mem.Create(beads.Bead{Title: "Closed"})
	if err != nil {
		t.Fatalf("Create(closed): %v", err)
	}
	if err := mem.Close(closed.ID); err != nil {
		t.Fatalf("Close(closed): %v", err)
	}

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}
	if cs.IsLive() {
		t.Fatal("cache should remain partial after PrimeActive")
	}

	got, err := cs.List(beads.ListQuery{AllowScan: true, Sort: beads.SortCreatedAsc})
	if err != nil {
		t.Fatalf("List(AllowScan): %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("List(AllowScan) len = %d, want 2 active beads", len(got))
	}
	if got[0].ID != openBead.ID || got[1].ID != inProgress.ID {
		t.Fatalf("List(AllowScan) IDs = [%s %s], want [%s %s]", got[0].ID, got[1].ID, openBead.ID, inProgress.ID)
	}
}

func TestCachingStoreListPartialMetadataMatchesActiveBeads(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	openBead, err := mem.Create(beads.Bead{Title: "Open"})
	if err != nil {
		t.Fatalf("Create(open): %v", err)
	}
	if err := mem.SetMetadata(openBead.ID, "gc.kind", "workflow"); err != nil {
		t.Fatalf("SetMetadata(open): %v", err)
	}
	inProgress, err := mem.Create(beads.Bead{Title: "In progress", Status: "in_progress"})
	if err != nil {
		t.Fatalf("Create(in_progress): %v", err)
	}
	if err := mem.SetMetadata(inProgress.ID, "gc.kind", "workflow"); err != nil {
		t.Fatalf("SetMetadata(in_progress): %v", err)
	}
	closed, err := mem.Create(beads.Bead{Title: "Closed"})
	if err != nil {
		t.Fatalf("Create(closed): %v", err)
	}
	if err := mem.SetMetadata(closed.ID, "gc.kind", "workflow"); err != nil {
		t.Fatalf("SetMetadata(closed): %v", err)
	}
	if err := mem.Close(closed.ID); err != nil {
		t.Fatalf("Close(closed): %v", err)
	}

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}

	got, err := cs.List(beads.ListQuery{
		Metadata: map[string]string{"gc.kind": "workflow"},
		Sort:     beads.SortCreatedAsc,
	})
	if err != nil {
		t.Fatalf("List(metadata): %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("List(metadata) len = %d, want 2 active workflow beads", len(got))
	}
	if got[0].ID != openBead.ID || got[1].ID != inProgress.ID {
		t.Fatalf("List(metadata) IDs = [%s %s], want [%s %s]", got[0].ID, got[1].ID, openBead.ID, inProgress.ID)
	}
}

func TestCachingStoreWriteThrough(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	// Create through caching store
	b, err := cs.Create(beads.Bead{Title: "New"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Should be in cache
	got, err := cs.Get(b.ID)
	if err != nil {
		t.Fatalf("Get after create: %v", err)
	}
	if got.Title != "New" {
		t.Fatalf("title = %q, want New", got.Title)
	}

	// Update
	if err := cs.Update(b.ID, beads.UpdateOpts{Title: strPtr("Updated")}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got, _ = cs.Get(b.ID)
	if got.Title != "Updated" {
		t.Fatalf("title after update = %q, want Updated", got.Title)
	}

	// Close
	if err := cs.Close(b.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	got, _ = cs.Get(b.ID)
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed", got.Status)
	}
}

func TestCachingStoreCloseNotifiesWhenBeadIsMissingFromCache(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	created, err := mem.Create(beads.Bead{Title: "external"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	var events []string
	cs = beads.NewCachingStoreForTest(mem, func(eventType, beadID string, payload json.RawMessage) {
		var b beads.Bead
		if err := json.Unmarshal(payload, &b); err != nil {
			t.Fatalf("unmarshal callback payload: %v", err)
		}
		events = append(events, eventType+":"+beadID+":"+b.Status)
	})
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime after callback install: %v", err)
	}
	if err := cs.Delete(created.ID); err != nil {
		t.Fatalf("Delete setup: %v", err)
	}
	events = nil
	created, err = mem.Create(beads.Bead{Title: "external"})
	if err != nil {
		t.Fatalf("Create second: %v", err)
	}

	if err := cs.Close(created.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if len(events) != 1 || events[0] != "bead.closed:"+created.ID+":closed" {
		t.Fatalf("events = %#v, want bead.closed for missing cached bead", events)
	}
}

func TestCachingStoreListByLabelSeesCreatedBeadAfterMetadataWrite(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		prime func(*beads.CachingStore) error
	}{
		{
			name:  "partial",
			prime: func(cs *beads.CachingStore) error { return cs.PrimeActive() },
		},
		{
			name:  "live",
			prime: func(cs *beads.CachingStore) error { return cs.Prime(context.Background()) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mem := beads.NewMemStore()
			cs := beads.NewCachingStoreForTest(mem, nil)
			if err := tc.prime(cs); err != nil {
				t.Fatalf("prime: %v", err)
			}

			created, err := cs.Create(beads.Bead{
				Title:  "worker",
				Type:   "session",
				Labels: []string{"gc.session", "agent:worker"},
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if err := cs.SetMetadata(created.ID, "session_name", "s-"+created.ID); err != nil {
				t.Fatalf("SetMetadata(session_name): %v", err)
			}

			got, err := cs.List(beads.ListQuery{
				Label: "gc.session",
				Sort:  beads.SortCreatedAsc,
			})
			if err != nil {
				t.Fatalf("List(label): %v", err)
			}
			if len(got) != 1 {
				t.Fatalf("List(label) len = %d, want 1", len(got))
			}
			if got[0].ID != created.ID {
				t.Fatalf("List(label) ID = %q, want %q", got[0].ID, created.ID)
			}
			if got[0].Metadata["session_name"] != "s-"+created.ID {
				t.Fatalf("session_name = %q, want %q", got[0].Metadata["session_name"], "s-"+created.ID)
			}
		})
	}
}

func TestCachingStoreApplyEvent(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	b1, _ := mem.Create(beads.Bead{Title: "Existing"})

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	// Apply a create event for a bead that exists in the backing store but
	// doesn't exist in cache yet.
	external, _ := mem.Create(beads.Bead{Title: "External"})
	payload, _ := json.Marshal(beads.Bead{ID: external.ID, Title: "External", Status: "open"})
	cs.ApplyEvent("bead.created", payload)

	got := requireCachedBead(t, cs, external.ID, false)
	if got.Title != "External" {
		t.Fatalf("title = %q, want External", got.Title)
	}

	// Apply an update event.
	updatedTitle := "Modified by agent"
	if err := mem.Update(b1.ID, beads.UpdateOpts{
		Title:    &updatedTitle,
		Metadata: map[string]string{"gc.step_ref": "mol.review"},
	}); err != nil {
		t.Fatalf("Update backing before event: %v", err)
	}
	updated, err := mem.Get(b1.ID)
	if err != nil {
		t.Fatalf("Get backing before event: %v", err)
	}
	if payload, err = beads.EncodeBeadEventPayload(updated); err != nil {
		t.Fatalf("EncodeBeadEventPayload: %v", err)
	}
	cs.ApplyEvent("bead.updated", payload)

	got = requireCachedBead(t, cs, b1.ID, false)
	if got.Title != "Modified by agent" {
		t.Fatalf("title after update event = %q, want Modified by agent", got.Title)
	}
	if got.Metadata["gc.step_ref"] != "mol.review" {
		t.Fatalf("metadata after update = %v, want gc.step_ref=mol.review", got.Metadata)
	}

	// Apply a close event with the full closed bead payload.
	closedTitle := "Closed by agent"
	if err := mem.Update(b1.ID, beads.UpdateOpts{
		Title:    &closedTitle,
		Labels:   []string{"done"},
		Metadata: map[string]string{"gc.outcome": "pass"},
	}); err != nil {
		t.Fatalf("Update backing before close: %v", err)
	}
	if err := mem.Close(b1.ID); err != nil {
		t.Fatalf("Close backing: %v", err)
	}
	closed := beads.Bead{
		ID:       b1.ID,
		Title:    closedTitle,
		Status:   "closed",
		Labels:   []string{"done"},
		Metadata: map[string]string{"gc.outcome": "pass"},
	}
	payload, _ = json.Marshal(closed)
	cs.ApplyEvent("bead.closed", payload)

	got = requireCachedBead(t, cs, b1.ID, true)
	if got.Status != "closed" {
		t.Fatalf("status after close event = %q, want closed", got.Status)
	}
	if got.Title != "Closed by agent" {
		t.Fatalf("title after close event = %q, want Closed by agent", got.Title)
	}
	if len(got.Labels) != 1 || got.Labels[0] != "done" {
		t.Fatalf("labels after close event = %v, want [done]", got.Labels)
	}
	if got.Metadata["gc.outcome"] != "pass" {
		t.Fatalf("outcome = %q, want pass", got.Metadata["gc.outcome"])
	}
	if got.Metadata["gc.step_ref"] != "" {
		t.Fatalf("close event should replace stale metadata, got %v", got.Metadata)
	}

	if err := mem.Delete(b1.ID); err != nil {
		t.Fatalf("Delete backing: %v", err)
	}
	payload, _ = json.Marshal(closed)
	cs.ApplyEvent("bead.deleted", payload)
	if _, err := cs.Get(b1.ID); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("Get after delete event error = %v, want ErrNotFound", err)
	}
}

func TestCachingStoreApplyEventIgnoresUnknownForeignBead(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	backing := &eventGetFailStore{Store: mem, failGet: true}
	cs := beads.NewCachingStoreForTestWithPrefix(backing, "gc", nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	for _, eventType := range []string{"bead.created", "bead.updated", "bead.closed", "bead.deleted"} {
		payload, err := json.Marshal(beads.Bead{
			ID:     "foreign-" + eventType,
			Title:  "belongs to another store",
			Status: "open",
		})
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		cs.ApplyEvent(eventType, payload)
	}

	items, err := cs.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("List cached beads: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("cached foreign beads = %#v, want none", items)
	}
	if stats := cs.Stats(); stats.ProblemCount != 0 {
		t.Fatalf("ProblemCount = %d, want 0 (last problem: %s)", stats.ProblemCount, stats.LastProblem)
	}
}

func TestCachingStoreApplyEventRefreshesOwnedUnknownBeadFromBacking(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	backing := &eventGetFailStore{Store: mem}
	cs := beads.NewCachingStoreForTestWithPrefix(backing, "gc", nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	created, err := mem.Create(beads.Bead{
		Title:    "owned external bead",
		Labels:   []string{"from-backing"},
		Metadata: map[string]string{"gc.step_ref": "mol.review"},
	})
	if err != nil {
		t.Fatalf("Create backing bead: %v", err)
	}

	payload, err := json.Marshal(map[string]any{
		"id":     created.ID,
		"status": "open",
	})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	cs.ApplyEvent("bead.updated", payload)

	got := requireCachedBead(t, cs, created.ID, false)
	if got.Title != "owned external bead" {
		t.Fatalf("title = %q, want owned external bead", got.Title)
	}
	if len(got.Labels) != 1 || got.Labels[0] != "from-backing" {
		t.Fatalf("labels = %#v, want [from-backing]", got.Labels)
	}
	if got.Metadata["gc.step_ref"] != "mol.review" {
		t.Fatalf("metadata = %#v, want gc.step_ref=mol.review", got.Metadata)
	}
}

func TestNewCachingStoreRecordsProblemForMissingProductionPrefix(t *testing.T) {
	t.Parallel()
	backing := beads.NewBdStore(t.TempDir(), func(string, string, ...string) ([]byte, error) {
		t.Fatal("runner should not be called")
		return nil, nil
	})
	cs := beads.NewCachingStore(backing, nil)

	stats := cs.Stats()
	if stats.ProblemCount != 1 {
		t.Fatalf("ProblemCount = %d, want 1", stats.ProblemCount)
	}
	if !strings.Contains(stats.LastProblem, "missing issue prefix") {
		t.Fatalf("LastProblem = %q, want missing issue prefix", stats.LastProblem)
	}
}

func TestNewCachingStoreWrapsAnyStoreImplementation(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	created, err := mem.Create(beads.Bead{Title: "non-bd backing"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	backing := &nonBdCachingBacking{Store: mem}

	cs := beads.NewCachingStore(backing, nil)
	if cs.Backing() != backing {
		t.Fatalf("Backing = %#v, want original non-BdStore backing", cs.Backing())
	}
	if stats := cs.Stats(); stats.ProblemCount != 0 {
		t.Fatalf("ProblemCount = %d, want 0 for valid non-BdStore backing (last problem: %s)", stats.ProblemCount, stats.LastProblem)
	}
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	got, err := cs.ListOpen()
	if err != nil {
		t.Fatalf("ListOpen: %v", err)
	}
	if len(got) != 1 || got[0].ID != created.ID {
		t.Fatalf("ListOpen = %#v, want only %s", got, created.ID)
	}
	if backing.listCalls == 0 {
		t.Fatal("Prime did not delegate List to non-BdStore backing")
	}
}

func TestNewCachingStoreRecordsProblemForInvalidBackings(t *testing.T) {
	t.Parallel()

	t.Run("typed nil BdStore", func(t *testing.T) {
		t.Parallel()
		var backing *beads.BdStore
		cs := beads.NewCachingStore(backing, nil)

		stats := cs.Stats()
		if stats.ProblemCount != 1 {
			t.Fatalf("ProblemCount = %d, want 1", stats.ProblemCount)
		}
		if !strings.Contains(stats.LastProblem, "nil *BdStore backing") {
			t.Fatalf("LastProblem = %q, want nil *BdStore backing", stats.LastProblem)
		}
	})

	t.Run("nil Store interface", func(t *testing.T) {
		t.Parallel()
		cs := beads.NewCachingStore(nil, nil)

		stats := cs.Stats()
		if stats.ProblemCount != 1 {
			t.Fatalf("ProblemCount = %d, want 1", stats.ProblemCount)
		}
		if !strings.Contains(stats.LastProblem, "nil store backing") {
			t.Fatalf("LastProblem = %q, want nil store backing", stats.LastProblem)
		}
	})
}

func TestCachingStoreApplyEventRefreshesPartialHookPayload(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	parent, err := mem.Create(beads.Bead{Title: "parent"})
	if err != nil {
		t.Fatalf("Create parent: %v", err)
	}
	child, err := mem.Create(beads.Bead{
		Title:    "child",
		ParentID: parent.ID,
		Labels:   []string{"real-world-app-contract"},
	})
	if err != nil {
		t.Fatalf("Create child: %v", err)
	}

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	updatedTitle := "child updated externally"
	if err := mem.Update(child.ID, beads.UpdateOpts{Title: &updatedTitle}); err != nil {
		t.Fatalf("Update backing: %v", err)
	}
	payload, err := json.Marshal(map[string]any{
		"id":         child.ID,
		"title":      updatedTitle,
		"status":     "open",
		"issue_type": "task",
		"owner":      "agent@example.com",
		"updated_at": "2026-04-25T04:45:55Z",
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	cs.ApplyEvent("bead.updated", payload)
	if stats := cs.Stats(); stats.ProblemCount != 0 {
		t.Fatalf("ProblemCount = %d, want 0 (last problem: %s)", stats.ProblemCount, stats.LastProblem)
	}

	labeled, err := cs.List(beads.ListQuery{Label: "real-world-app-contract"})
	if err != nil {
		t.Fatalf("List(label): %v", err)
	}
	if len(labeled) != 1 || labeled[0].ID != child.ID {
		t.Fatalf("labeled = %#v, want child %s", labeled, child.ID)
	}
	if labeled[0].ParentID != parent.ID {
		t.Fatalf("ParentID = %q, want %q", labeled[0].ParentID, parent.ID)
	}
	if labeled[0].Title != updatedTitle {
		t.Fatalf("Title = %q, want %q", labeled[0].Title, updatedTitle)
	}
}

type eventGetFailStore struct {
	beads.Store
	failGet bool
}

func (s *eventGetFailStore) Get(id string) (beads.Bead, error) {
	if s.failGet {
		return beads.Bead{}, errors.New("unexpected event backing get")
	}
	return s.Store.Get(id)
}

func TestCachingStoreApplyEventCoercesNonStringMetadata(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	created, err := mem.Create(beads.Bead{Title: "mayor"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	if err := mem.Update(created.ID, beads.UpdateOpts{Type: strPtr("session"), Metadata: map[string]string{
		"generation": "3", "pending_create_claim": "true", "state": "creating", "wake_attempts": "0",
	}}); err != nil {
		t.Fatalf("Update backing: %v", err)
	}
	payload, err := json.Marshal(map[string]any{
		"id":         created.ID,
		"title":      "mayor",
		"status":     "open",
		"issue_type": "session",
		"metadata": map[string]any{
			"generation":           3,
			"pending_create_claim": true,
			"state":                "creating",
			"wake_attempts":        0,
		},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	cs.ApplyEvent("bead.updated", payload)

	stats := cs.Stats()
	if stats.ProblemCount != 0 {
		t.Fatalf("ProblemCount = %d, want 0 (last problem: %s)", stats.ProblemCount, stats.LastProblem)
	}

	got := requireCachedBead(t, cs, created.ID, false)
	if got.Type != "session" {
		t.Fatalf("Type = %q, want session", got.Type)
	}
	if got.Metadata["generation"] != "3" {
		t.Fatalf("generation = %q, want 3; metadata=%v", got.Metadata["generation"], got.Metadata)
	}
	if got.Metadata["pending_create_claim"] != "true" {
		t.Fatalf("pending_create_claim = %q, want true; metadata=%v", got.Metadata["pending_create_claim"], got.Metadata)
	}
	if got.Metadata["wake_attempts"] != "0" {
		t.Fatalf("wake_attempts = %q, want 0; metadata=%v", got.Metadata["wake_attempts"], got.Metadata)
	}
}

func TestCachingStoreApplyEventAcceptsWrappedHookPayload(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	created, err := mem.Create(beads.Bead{Title: "message"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	if err := mem.Update(created.ID, beads.UpdateOpts{Type: strPtr("message"), Metadata: map[string]string{"mail.read": "false"}}); err != nil {
		t.Fatalf("Update backing: %v", err)
	}
	payload, err := json.Marshal(map[string]any{
		"bead": map[string]any{
			"id":         created.ID,
			"title":      "message",
			"status":     "open",
			"issue_type": "message",
			"metadata": map[string]any{
				"mail.read": false,
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	cs.ApplyEvent("bead.updated", payload)

	stats := cs.Stats()
	if stats.ProblemCount != 0 {
		t.Fatalf("ProblemCount = %d, want 0 (last problem: %s)", stats.ProblemCount, stats.LastProblem)
	}

	got := requireCachedBead(t, cs, created.ID, false)
	if got.Type != "message" {
		t.Fatalf("Type = %q, want message", got.Type)
	}
	if got.Metadata["mail.read"] != "false" {
		t.Fatalf("mail.read = %q, want false; metadata=%v", got.Metadata["mail.read"], got.Metadata)
	}
}

func requireCachedBead(t *testing.T, cs *beads.CachingStore, id string, includeClosed bool) beads.Bead {
	t.Helper()
	items, err := cs.List(beads.ListQuery{AllowScan: true, IncludeClosed: includeClosed})
	if err != nil {
		t.Fatalf("List cached beads: %v", err)
	}
	for _, item := range items {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("cached bead %q missing from %#v", id, items)
	return beads.Bead{}
}

func assertCachedReadyHas(t *testing.T, cs *beads.CachingStore, id string, want bool) {
	t.Helper()
	ready, ok := cs.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable")
	}
	for _, b := range ready {
		if b.ID == id {
			if !want {
				t.Fatalf("CachedReady included %s, want absent; ready=%v", id, ready)
			}
			return
		}
	}
	if want {
		t.Fatalf("CachedReady omitted %s; ready=%v", id, ready)
	}
}

func TestCachingStoreApplyEventIgnoredWhenDegraded(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	cs := beads.NewCachingStoreForTest(mem, nil)
	// Don't prime — stays uninitialized.

	payload, _ := json.Marshal(beads.Bead{ID: "gc-1", Title: "Test"})
	cs.ApplyEvent("bead.created", payload)

	// Should not be findable (not live).
	_, err := cs.Get("gc-1")
	if err == nil {
		t.Fatal("Get should fail when not live")
	}
}

func TestCachingStoreDegradedFallsThrough(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	b, _ := mem.Create(beads.Bead{Title: "Backing"})

	cs := beads.NewCachingStoreForTest(mem, nil)
	// Don't prime — reads fall through to backing.

	got, err := cs.Get(b.ID)
	if err != nil {
		t.Fatalf("Get fallthrough: %v", err)
	}
	if got.Title != "Backing" {
		t.Fatalf("title = %q, want Backing", got.Title)
	}
}

func TestCachingStoreOnChangeCallback(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()

	var events []string
	cs := beads.NewCachingStoreForTest(mem, func(eventType, beadID string, _ json.RawMessage) {
		events = append(events, eventType+":"+beadID)
	})
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	b, _ := cs.Create(beads.Bead{Title: "Test"})
	_ = cs.Update(b.ID, beads.UpdateOpts{Title: strPtr("Changed")})
	_ = cs.Close(b.ID)

	if len(events) != 3 {
		t.Fatalf("events = %v, want 3", events)
	}
	if events[0] != "bead.created:"+b.ID {
		t.Errorf("events[0] = %q", events[0])
	}
	if events[1] != "bead.updated:"+b.ID {
		t.Errorf("events[1] = %q", events[1])
	}
	if events[2] != "bead.closed:"+b.ID {
		t.Errorf("events[2] = %q", events[2])
	}
}

func TestCachingStoreReconcilerStopsOnCancel(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cs.StartReconciler(ctx, beads.WithStaggerOff(), "")
	time.Sleep(100 * time.Millisecond)
	cancel()
	time.Sleep(100 * time.Millisecond)
	// Should not hang.
}

func TestCachingStoreListByMetadata(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	b1, _ := mem.Create(beads.Bead{Title: "A"})
	_ = mem.SetMetadata(b1.ID, "gc.kind", "workflow")
	b2, _ := mem.Create(beads.Bead{Title: "B"})
	_ = mem.SetMetadata(b2.ID, "gc.kind", "task")

	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	results, err := cs.ListByMetadata(map[string]string{"gc.kind": "workflow"}, 0)
	if err != nil {
		t.Fatalf("ListByMetadata: %v", err)
	}
	if len(results) != 1 || results[0].ID != b1.ID {
		t.Fatalf("results = %v, want only %s", results, b1.ID)
	}
}

func TestCachingStoreListIncludeClosedReturnsPartialErrorOnBackingFailure(t *testing.T) {
	t.Parallel()
	backing := &failingIncludeClosedMetadataStore{MemStore: beads.NewMemStore()}
	match, _ := backing.Create(beads.Bead{Title: "A"})
	_ = backing.SetMetadata(match.ID, "gc.kind", "workflow")
	other, _ := backing.Create(beads.Bead{Title: "B"})
	_ = backing.SetMetadata(other.ID, "gc.kind", "task")

	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	results, err := cs.List(beads.ListQuery{
		Metadata:      map[string]string{"gc.kind": "workflow"},
		IncludeClosed: true,
	})
	var partial *beads.PartialResultError
	if !errors.As(err, &partial) {
		t.Fatalf("List(include closed) error = %v, want *PartialResultError", err)
	}
	if len(results) != 1 || results[0].ID != match.ID {
		t.Fatalf("results = %v, want only %s", results, match.ID)
	}
}

func TestCachingStoreListIncludeClosedPreservesPartialBackingRows(t *testing.T) {
	t.Parallel()
	backing := &partialIncludeClosedMetadataStore{MemStore: beads.NewMemStore()}
	open, _ := backing.Create(beads.Bead{Title: "open workflow"})
	_ = backing.SetMetadata(open.ID, "gc.kind", "workflow")
	closed, _ := backing.Create(beads.Bead{Title: "closed workflow"})
	_ = backing.SetMetadata(closed.ID, "gc.kind", "workflow")
	if err := backing.Close(closed.ID); err != nil {
		t.Fatalf("Close: %v", err)
	}

	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	results, err := cs.List(beads.ListQuery{
		Metadata:      map[string]string{"gc.kind": "workflow"},
		IncludeClosed: true,
	})
	var partial *beads.PartialResultError
	if !errors.As(err, &partial) {
		t.Fatalf("List(include closed) error = %v, want *PartialResultError", err)
	}
	if !containsBeadID(results, open.ID) || !containsBeadID(results, closed.ID) {
		t.Fatalf("results = %+v, want cached active row and partial closed backing row", results)
	}
}

type failingIncludeClosedMetadataStore struct {
	*beads.MemStore
}

func (s *failingIncludeClosedMetadataStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.IncludeClosed && len(query.Metadata) > 0 {
		return nil, errors.New("history unavailable")
	}
	return s.MemStore.List(query)
}

type partialIncludeClosedMetadataStore struct {
	*beads.MemStore
}

func (s *partialIncludeClosedMetadataStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	items, err := s.MemStore.List(query)
	if err != nil {
		return nil, err
	}
	if query.IncludeClosed && len(query.Metadata) > 0 {
		return items, &beads.PartialResultError{
			Op:  "bd list",
			Err: errors.New("skipped 1 corrupt bead"),
		}
	}
	return items, nil
}

type staleAfterCloseStore struct {
	*beads.MemStore
	stale map[string]bool
}

func (s *staleAfterCloseStore) Close(id string) error {
	if err := s.MemStore.Close(id); err != nil {
		return err
	}
	if s.stale == nil {
		s.stale = make(map[string]bool)
	}
	s.stale[id] = true
	return nil
}

func (s *staleAfterCloseStore) Get(id string) (beads.Bead, error) {
	b, err := s.MemStore.Get(id)
	if err != nil {
		return b, err
	}
	if s.stale[id] {
		b.Status = "in_progress"
	}
	return b, nil
}

func (s *staleAfterCloseStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	items, err := s.MemStore.List(query)
	if err != nil {
		return nil, err
	}
	for id := range s.stale {
		b, getErr := s.MemStore.Get(id)
		if getErr != nil {
			continue
		}
		b.Status = "in_progress"
		if query.Matches(b) {
			items = append(items, b)
		}
	}
	return items, nil
}

func containsBeadID(items []beads.Bead, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}

func dependencyOmittingUpdatePayload(t *testing.T, b beads.Bead) json.RawMessage {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"id":         b.ID,
		"title":      b.Title,
		"status":     b.Status,
		"issue_type": b.Type,
		"created_at": b.CreatedAt,
	})
	if err != nil {
		t.Fatalf("Marshal event payload: %v", err)
	}
	return payload
}

func dependencySnapshotUpdatePayload(t *testing.T, b beads.Bead, deps []beads.Dep) json.RawMessage {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"id":           b.ID,
		"title":        b.Title,
		"status":       b.Status,
		"issue_type":   b.Type,
		"created_at":   b.CreatedAt,
		"dependencies": deps,
	})
	if err != nil {
		t.Fatalf("Marshal event payload: %v", err)
	}
	return payload
}

func TestStartReconcilerStaggerOff(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cs.StartReconciler(ctx, beads.WithStaggerOff(), "any-agent-name")

	if got := cs.Stats().StaggerOffsetMs; got != 0 {
		t.Fatalf("StaggerOffsetMs = %d, want 0 with WithStaggerOff()", got)
	}
}

func TestStartReconcilerStaggerFixed(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cs.StartReconciler(ctx, beads.WithStaggerFixed(5*time.Second), "any-agent-name")

	if got := cs.Stats().StaggerOffsetMs; got != 5000 {
		t.Fatalf("StaggerOffsetMs = %d, want 5000 with WithStaggerFixed(5s)", got)
	}
}

func TestStartReconcilerStaggerFixedNegativeClampsToZero(t *testing.T) {
	t.Parallel()
	mem := beads.NewMemStore()
	cs := beads.NewCachingStoreForTest(mem, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cs.StartReconciler(ctx, beads.WithStaggerFixed(-1*time.Second), "")

	if got := cs.Stats().StaggerOffsetMs; got != 0 {
		t.Fatalf("StaggerOffsetMs = %d, want 0 for negative WithStaggerFixed", got)
	}
}

func TestStartReconcilerStaggerAutoIsDeterministic(t *testing.T) {
	t.Parallel()

	// Acceptance criterion 2: pinned FNV-32a-derived offset for a known agent_id.
	cases := []struct {
		agentID      string
		wantOffsetMs int64
	}{
		{"beads/builder-1", 20616},
		{"beads/builder-2", 13473},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.agentID, func(t *testing.T) {
			t.Parallel()
			mem := beads.NewMemStore()
			cs := beads.NewCachingStoreForTest(mem, nil)
			if err := cs.Prime(context.Background()); err != nil {
				t.Fatalf("Prime: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cs.StartReconciler(ctx, beads.WithStaggerAuto(), tc.agentID)

			got := cs.Stats().StaggerOffsetMs
			if got != tc.wantOffsetMs {
				t.Fatalf("StaggerOffsetMs for %q = %d, want %d (FNV-32a pin)", tc.agentID, got, tc.wantOffsetMs)
			}
			if got < 0 || got >= 30000 {
				t.Fatalf("StaggerOffsetMs for %q = %d outside [0, 30000) bound", tc.agentID, got)
			}
		})
	}
}

func TestStartReconcilerStaggerAutoDifferentAgentsDiffer(t *testing.T) {
	t.Parallel()

	// Acceptance criterion 1: two agents started with WithStaggerAuto produce
	// measurably different stagger offsets.
	mem1 := beads.NewMemStore()
	cs1 := beads.NewCachingStoreForTest(mem1, nil)
	if err := cs1.Prime(context.Background()); err != nil {
		t.Fatalf("Prime cs1: %v", err)
	}
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	cs1.StartReconciler(ctx1, beads.WithStaggerAuto(), "beads/builder-1")

	mem2 := beads.NewMemStore()
	cs2 := beads.NewCachingStoreForTest(mem2, nil)
	if err := cs2.Prime(context.Background()); err != nil {
		t.Fatalf("Prime cs2: %v", err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	cs2.StartReconciler(ctx2, beads.WithStaggerAuto(), "beads/builder-2")

	off1 := cs1.Stats().StaggerOffsetMs
	off2 := cs2.Stats().StaggerOffsetMs
	if off1 == off2 {
		t.Fatalf("expected different stagger offsets for distinct agents; both got %d", off1)
	}
}

func TestStopReconcilerWaitsForPrime(t *testing.T) {
	mem := beads.NewMemStore()
	if _, err := mem.Create(beads.Bead{Title: "prime waits"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	backing := &blockingListStore{
		Store:   mem,
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	cache := beads.NewCachingStoreForTest(backing, nil)
	primeDone := make(chan error, 1)
	go func() {
		primeDone <- cache.Prime(context.Background())
	}()
	select {
	case <-backing.started:
	case <-time.After(time.Second):
		t.Fatal("Prime did not reach backing List")
	}

	stopDone := make(chan struct{})
	go func() {
		cache.StopReconciler()
		close(stopDone)
	}()
	select {
	case <-stopDone:
		t.Fatal("StopReconciler returned before in-flight Prime finished")
	case <-time.After(50 * time.Millisecond):
	}

	close(backing.release)
	select {
	case <-stopDone:
	case <-time.After(time.Second):
		t.Fatal("StopReconciler did not return after Prime finished")
	}
	if err := <-primeDone; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("Prime error = %v, want nil or context.Canceled", err)
	}
}

type blockingListStore struct {
	beads.Store
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *blockingListStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	s.once.Do(func() { close(s.started) })
	<-s.release
	return s.Store.List(query)
}

func findTestBead(items []beads.Bead, id string) (beads.Bead, bool) {
	for _, item := range items {
		if item.ID == id {
			return item, true
		}
	}
	return beads.Bead{}, false
}

// TestCachingStoreCachedReadyReflectsRoutedWorkReleaseAfterSessionClose is a
// regression for gastownhall/gascity#2625. When `gc session close` releases a
// routed in-progress work bead (Assignee cleared, Status reset to open) — the
// path the close-time release Update takes — Source-1 of
// defaultScaleCheckCounts (cmd/gc/build_desired_state.go:1309
// readyForControllerDemand → CachedReady) must observe the released bead on
// the next read. Without it, the pool scale-check sees scaleCount=0 and no
// fresh worker spawns even though the demand is admittable.
//
// Asserts that the existing CachingStore.Update write-through path emits the
// cache-update event for the released row — closing the loop that
// cmd/gc/cmd_session.go cmdSessionClose relies on.
func TestCachingStoreCachedReadyReflectsRoutedWorkReleaseAfterSessionClose(t *testing.T) {
	t.Parallel()
	backing := beads.NewMemStore()

	work, err := backing.Create(beads.Bead{
		Title:    "routed work assigned to soon-to-close session",
		Type:     "task",
		Metadata: map[string]string{"gc.routed_to": "worker"},
	})
	if err != nil {
		t.Fatalf("create work bead: %v", err)
	}
	assignee := "sess-1"
	inProgress := "in_progress"
	if err := backing.Update(work.ID, beads.UpdateOpts{
		Assignee: &assignee,
		Status:   &inProgress,
	}); err != nil {
		t.Fatalf("assign work to session: %v", err)
	}

	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.PrimeActive(); err != nil {
		t.Fatalf("PrimeActive: %v", err)
	}

	ready, ok := cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable before release")
	}
	for _, b := range ready {
		if b.ID == work.ID {
			t.Fatalf("CachedReady returned still-assigned in_progress work bead %s before release", b.ID)
		}
	}

	empty := ""
	open := "open"
	if err := cache.Update(work.ID, beads.UpdateOpts{
		Assignee: &empty,
		Status:   &open,
	}); err != nil {
		t.Fatalf("release work bead: %v", err)
	}

	ready, ok = cache.CachedReady()
	if !ok {
		t.Fatal("CachedReady reported cache unavailable after release")
	}
	var found *beads.Bead
	for i := range ready {
		if ready[i].ID == work.ID {
			found = &ready[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("CachedReady missing released work bead %s after Update; got %d beads", work.ID, len(ready))
	}
	if strings.TrimSpace(found.Assignee) != "" {
		t.Errorf("released work bead Assignee = %q, want empty", found.Assignee)
	}
	if found.Status != "open" {
		t.Errorf("released work bead Status = %q, want open", found.Status)
	}
	if found.Metadata["gc.routed_to"] != "worker" {
		t.Errorf("released work bead routed_to = %q, want worker", found.Metadata["gc.routed_to"])
	}
}

func strPtr(s string) *string { return &s }

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// TestCachingStoreAppliesRoutedMetadataEventAfterPriorEventMutation reproduces
// gastownhall/gascity#2210: a bead.updated event that stamps gc.routed_to
// (written to the backing store by `gc sling` in another process) must be
// applied to the cache even when the bead is already "locally mutated" by a
// PRIOR applied event. ApplyEvent marks every applied event with a mutation
// seq (noteMutationLocked), so a bead the controller learned about via an
// earlier bead.created event is flagged locallyMutated without any pending
// local write. Previously a metadata-changing event on such a bead was dropped
// outright as a conflict, so the controller cache never learned gc.routed_to,
// pool demand stayed at 0, and no session spawned until an unrelated later
// event arrived after a reconcile cleared the mutation seq.
//
// The drop must still protect genuine recent local writes (those go through
// noteLocalMutationLocked and set localBeadAt); this test only covers the
// prior-event case, where the backing store already reflects the event and a
// verification read is reliable.
func TestCachingStoreAppliesRoutedMetadataEventAfterPriorEventMutation(t *testing.T) {
	t.Parallel()
	backing := beads.NewMemStore()

	cs := beads.NewCachingStoreForTest(backing, nil)
	if err := cs.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	// `gc bd create` writes the bead to the backing store (dolt) in another
	// process; the controller learns about it via a bead.created event. Create
	// after Prime so the event is the cache's first sight of the bead and its
	// apply sets the mutation seq (locallyMutated) without any local write.
	created, err := backing.Create(beads.Bead{Title: "route me"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	createdJSON, err := json.Marshal(created)
	if err != nil {
		t.Fatalf("marshal created: %v", err)
	}
	cs.ApplyEvent("bead.created", json.RawMessage(createdJSON))

	// `gc sling <pool> <bead>` stamps gc.routed_to in the backing store and
	// emits a bead.updated event carrying the full bead (now routed).
	if err := backing.SetMetadata(created.ID, "gc.routed_to", "pool/polecat"); err != nil {
		t.Fatalf("SetMetadata: %v", err)
	}
	routed, err := backing.Get(created.ID)
	if err != nil {
		t.Fatalf("Get backing: %v", err)
	}
	routedJSON, err := json.Marshal(routed)
	if err != nil {
		t.Fatalf("marshal routed: %v", err)
	}
	cs.ApplyEvent("bead.updated", json.RawMessage(routedJSON))

	got, err := cs.Get(created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Metadata["gc.routed_to"] != "pool/polecat" {
		t.Fatalf("gc.routed_to after sling-stamp event = %q, want %q (event dropped; pool demand stranded — #2210)",
			got.Metadata["gc.routed_to"], "pool/polecat")
	}
}

func TestCachingStoreMetadataKeyConformance(t *testing.T) {
	beadstest.RunListHasMetadataKey(t, func() beads.Store { return beads.NewCachingStore(beads.NewMemStore(), nil) })
}
