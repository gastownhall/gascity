package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/beads/splittest"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
)

func TestConvoyCreateAndGet(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	// Create a bead to link as convoy item while preserving its parent.
	store := state.stores["myrig"]
	epic, err := store.Create(beads.Bead{Title: "epic", Type: "epic"})
	if err != nil {
		t.Fatalf("create epic: %v", err)
	}
	item, err := store.Create(beads.Bead{Title: "task-1", ParentID: epic.ID})
	if err != nil {
		t.Fatalf("create item: %v", err)
	}

	// Create convoy with the item.
	body := `{"rig":"myrig","title":"test convoy","items":["` + item.ID + `"]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/convoys"), strings.NewReader(body)))

	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, want 201; body = %s", rec.Code, rec.Body.String())
	}

	var convoy beads.Bead
	if err := json.NewDecoder(rec.Body).Decode(&convoy); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if convoy.Type != "convoy" {
		t.Fatalf("type = %q, want %q", convoy.Type, "convoy")
	}
	gotItem, err := store.Get(item.ID)
	if err != nil {
		t.Fatalf("get item: %v", err)
	}
	if gotItem.ParentID != epic.ID {
		t.Fatalf("item parent = %q, want preserved parent %q", gotItem.ParentID, epic.ID)
	}
	requireAPITracksDep(t, store, convoy.ID, item.ID)

	// Get convoy.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoy/")+convoy.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get: status = %d, want 200", rec.Code)
	}
	var getResp convoyGetResponse
	if err := json.NewDecoder(rec.Body).Decode(&getResp); err != nil {
		t.Fatalf("decode get: %v", err)
	}
	if len(getResp.Children) != 1 || getResp.Children[0].ID != item.ID {
		t.Fatalf("children = %+v, want tracked item %s", getResp.Children, item.ID)
	}
}

func TestConvoyCreateInvalidItem(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	body := `{"rig":"myrig","title":"test","items":["nonexistent"]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/convoys"), strings.NewReader(body)))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body = %s", rec.Code, rec.Body.String())
	}
}

func TestConvoyAddItems(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	epic, _ := store.Create(beads.Bead{Title: "epic", Type: "epic"})
	item, _ := store.Create(beads.Bead{Title: "task", ParentID: epic.ID})

	body := `{"items":["` + item.ID + `"]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/convoy/")+convoy.ID+"/add", strings.NewReader(body)))

	if rec.Code != http.StatusOK {
		t.Fatalf("add: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	got, _ := store.Get(item.ID)
	if got.ParentID != epic.ID {
		t.Fatalf("item parent = %q, want preserved parent %q", got.ParentID, epic.ID)
	}
	requireAPITracksDep(t, store, convoy.ID, item.ID)
}

func TestConvoyClose(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/convoy/")+convoy.ID+"/close", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("close: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
}

func TestConvoyNotFound(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoy/nonexistent"), nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestConvoyRemoveItems(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	item, _ := store.Create(beads.Bead{Title: "task"})

	// Add item to convoy.
	pid := convoy.ID
	store.Update(item.ID, beads.UpdateOpts{ParentID: &pid}) //nolint:errcheck

	// Remove item from convoy.
	body := `{"items":["` + item.ID + `"]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/convoy/")+convoy.ID+"/remove", strings.NewReader(body)))

	if rec.Code != http.StatusOK {
		t.Fatalf("remove: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}

	// Verify item is unlinked.
	got, _ := store.Get(item.ID)
	if got.ParentID != "" {
		t.Errorf("ParentID = %q, want empty", got.ParentID)
	}
}

func TestConvoyRemoveTracksItems(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	epic, _ := store.Create(beads.Bead{Title: "epic", Type: "epic"})
	item, _ := store.Create(beads.Bead{Title: "task", ParentID: epic.ID})
	if err := store.DepAdd(convoy.ID, item.ID, "tracks"); err != nil {
		t.Fatal(err)
	}

	body := `{"items":["` + item.ID + `"]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/convoy/")+convoy.ID+"/remove", strings.NewReader(body)))

	if rec.Code != http.StatusOK {
		t.Fatalf("remove: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}

	got, _ := store.Get(item.ID)
	if got.ParentID != epic.ID {
		t.Errorf("ParentID = %q, want preserved parent %q", got.ParentID, epic.ID)
	}
	requireAPINoTracksDep(t, store, convoy.ID, item.ID)
}

func TestConvoyRemoveNonMember(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	item, _ := store.Create(beads.Bead{Title: "unrelated task"})

	// Item is not linked to this convoy — remove should fail.
	body := `{"items":["` + item.ID + `"]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/convoy/")+convoy.ID+"/remove", strings.NewReader(body)))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("remove non-member: status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}
}

func TestConvoyCheck(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	item1, _ := store.Create(beads.Bead{Title: "task1"})
	item2, _ := store.Create(beads.Bead{Title: "task2"})

	pid := convoy.ID
	store.Update(item1.ID, beads.UpdateOpts{ParentID: &pid}) //nolint:errcheck
	store.Update(item2.ID, beads.UpdateOpts{ParentID: &pid}) //nolint:errcheck
	store.Close(item1.ID)                                    //nolint:errcheck

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoy/")+convoy.ID+"/check", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("check: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}

	var resp map[string]any
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if resp["total"] != float64(2) {
		t.Errorf("total = %v, want 2", resp["total"])
	}
	if resp["closed"] != float64(1) {
		t.Errorf("closed = %v, want 1", resp["closed"])
	}
	if resp["complete"] != false {
		t.Errorf("complete = %v, want false", resp["complete"])
	}
}

func TestConvoyCheckTracksItems(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	item1, _ := store.Create(beads.Bead{Title: "task1"})
	item2, _ := store.Create(beads.Bead{Title: "task2"})

	if err := store.DepAdd(convoy.ID, item1.ID, "tracks"); err != nil {
		t.Fatal(err)
	}
	if err := store.DepAdd(convoy.ID, item2.ID, "tracks"); err != nil {
		t.Fatal(err)
	}
	store.Close(item1.ID) //nolint:errcheck

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoy/")+convoy.ID+"/check", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("check: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}

	var resp convoyCheckResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode check: %v", err)
	}
	if resp.Total != 2 {
		t.Errorf("total = %d, want 2", resp.Total)
	}
	if resp.Closed != 1 {
		t.Errorf("closed = %d, want 1", resp.Closed)
	}
	if resp.Complete {
		t.Error("complete = true, want false")
	}
}

func TestConvoyCheckTracksTombstoneItemsAsComplete(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	item, _ := store.Create(beads.Bead{Title: "task"})
	if err := store.DepAdd(convoy.ID, item.ID, "tracks"); err != nil {
		t.Fatal(err)
	}
	tombstone := "tombstone"
	if err := store.Update(item.ID, beads.UpdateOpts{Status: &tombstone}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoy/")+convoy.ID+"/check", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("check: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var resp convoyCheckResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode check: %v", err)
	}
	if resp.Total != 1 || resp.Closed != 1 || !resp.Complete {
		t.Fatalf("resp = %+v, want total=1 closed=1 complete=true", resp)
	}
}

func TestConvoyCheckDanglingTracksAreIncomplete(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	item, _ := store.Create(beads.Bead{Title: "task"})
	if err := store.DepAdd(convoy.ID, item.ID, "tracks"); err != nil {
		t.Fatal(err)
	}
	if err := store.DepAdd(convoy.ID, "gc-missing", "tracks"); err != nil {
		t.Fatal(err)
	}
	store.Close(item.ID) //nolint:errcheck

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoy/")+convoy.ID+"/check", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("check: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var resp convoyCheckResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode check: %v", err)
	}
	if resp.Total != 2 || resp.Closed != 1 || resp.Complete {
		t.Fatalf("resp = %+v, want total=2 closed=1 complete=false", resp)
	}
}

func TestConvoyCheckComplete(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	item, _ := store.Create(beads.Bead{Title: "task"})

	pid := convoy.ID
	store.Update(item.ID, beads.UpdateOpts{ParentID: &pid}) //nolint:errcheck
	store.Close(item.ID)                                    //nolint:errcheck

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoy/")+convoy.ID+"/check", nil))

	var resp map[string]any
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if resp["complete"] != true {
		t.Errorf("complete = %v, want true", resp["complete"])
	}
}

func TestConvoyDelete(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})

	req := httptest.NewRequest("DELETE", cityURL(state, "/convoy/")+convoy.ID, nil)
	req.Header.Set("X-GC-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("delete: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}

	// Verify closed.
	got, _ := store.Get(convoy.ID)
	if got.Status != "closed" {
		t.Errorf("Status = %q, want %q", got.Status, "closed")
	}
}

func TestConvoyDeleteNotConvoy(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	task, _ := store.Create(beads.Bead{Title: "task", Type: "task"})

	req := httptest.NewRequest("DELETE", cityURL(state, "/convoy/")+task.ID, nil)
	req.Header.Set("X-GC-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestConvoyList(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	if _, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy"}); err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	if _, err := store.Create(beads.Bead{Title: "task", Type: "task"}); err != nil {
		t.Fatalf("create task: %v", err)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoys"), nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var resp listResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Total != 1 {
		t.Fatalf("total = %d, want 1 (only convoys)", resp.Total)
	}
}

func requireAPITracksDep(t *testing.T, store beads.Store, convoyID, itemID string) {
	t.Helper()
	deps, err := store.DepList(convoyID, "down")
	if err != nil {
		t.Fatalf("DepList(%s): %v", convoyID, err)
	}
	for _, dep := range deps {
		if dep.IssueID == convoyID && dep.DependsOnID == itemID && dep.Type == "tracks" {
			return
		}
	}
	t.Fatalf("missing tracks dep %s -> %s; deps=%v", convoyID, itemID, deps)
}

func requireAPINoTracksDep(t *testing.T, store beads.Store, convoyID, itemID string) {
	t.Helper()
	deps, err := store.DepList(convoyID, "down")
	if err != nil {
		t.Fatalf("DepList(%s): %v", convoyID, err)
	}
	for _, dep := range deps {
		if dep.IssueID == convoyID && dep.DependsOnID == itemID && dep.Type == "tracks" {
			t.Fatalf("unexpected tracks dep %s -> %s; deps=%v", convoyID, itemID, deps)
		}
	}
}

// TestConvoyCheckReportsChildIDsAndDanglingTracks pins the member ids and the
// dangling-track count /convoy/{id}/check carries, so gc convoy list on the
// API route prints child_ids and progress.dangling_tracks the way the local
// route does — without a second read per convoy. The ids are the members
// total counts, in membership order, a dangling track listed by the id it
// names; an empty convoy leaves both fields out.
func TestConvoyCheckReportsChildIDsAndDanglingTracks(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	store := state.stores["myrig"]
	convoy, _ := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	legacy, _ := store.Create(beads.Bead{Title: "legacy child", ParentID: convoy.ID})
	tracked, _ := store.Create(beads.Bead{Title: "tracked child"})
	if err := store.DepAdd(convoy.ID, tracked.ID, "tracks"); err != nil {
		t.Fatal(err)
	}
	if err := store.DepAdd(convoy.ID, "gc-missing", "tracks"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(legacy.ID); err != nil {
		t.Fatal(err)
	}
	empty, _ := store.Create(beads.Bead{Title: "empty", Type: "convoy"})

	members, err := convoycore.MembersIn(convoycore.MemberClasses{Convoy: beadstest.Work(store)}, convoy.ID, true)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	wantIDs := make([]string, 0, len(members))
	for _, m := range members {
		wantIDs = append(wantIDs, m.ID)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoy/")+convoy.ID+"/check", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("check: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Total          int      `json:"total"`
		Closed         int      `json:"closed"`
		ChildIDs       []string `json:"child_ids"`
		DanglingTracks int      `json:"dangling_tracks"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode check: %v", err)
	}
	if got.Total != 3 || got.Closed != 1 {
		t.Fatalf("total/closed = %d/%d, want 3/1", got.Total, got.Closed)
	}
	if !slices.Equal(got.ChildIDs, wantIDs) {
		t.Errorf("child_ids = %v, want %v (the members total counts, in membership order)", got.ChildIDs, wantIDs)
	}
	if !slices.Contains(got.ChildIDs, "gc-missing") {
		t.Errorf("child_ids = %v, want the dangling track's id listed", got.ChildIDs)
	}
	if got.DanglingTracks != 1 {
		t.Errorf("dangling_tracks = %d, want 1", got.DanglingTracks)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoy/")+empty.ID+"/check", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("check empty: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); strings.Contains(body, "child_ids") || strings.Contains(body, "dangling_tracks") {
		t.Errorf("empty convoy check = %s, want child_ids and dangling_tracks left out", body)
	}
}

// unreadableConvoyStore is a store no read reaches, as a dead rig's: every Get
// and List fails. reads counts the attempts.
type unreadableConvoyStore struct {
	beads.Store
	reads atomic.Int32
}

func (s *unreadableConvoyStore) Get(string) (beads.Bead, error) {
	s.reads.Add(1)
	return beads.Bead{}, errors.New("rig store unreadable")
}

func (s *unreadableConvoyStore) List(beads.ListQuery) ([]beads.Bead, error) {
	s.reads.Add(1)
	return nil, errors.New("rig store unreadable")
}

// TestConvoyListAndCheckLeaveSuspendedRigsCold pins the suspension frame of
// /convoys and /convoy/{id}/check: neither reads a store that only rigs
// suspended by effective state reach. A suspended rig whose store cannot be
// read therefore neither makes the list partial nor fails the check of a
// convoy another store holds, though it sorts first. A store a suspended rig
// shares with a rig that is not suspended is still read through that rig, and
// the convoys it holds are listed and checked.
func TestConvoyListAndCheckLeaveSuspendedRigsCold(t *testing.T) {
	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	served := state.stores["myrig"]
	convoy, _ := served.Create(beads.Bead{Title: "served convoy", Type: "convoy"})
	if _, err := served.Create(beads.Bead{Title: "child", ParentID: convoy.ID}); err != nil {
		t.Fatal(err)
	}
	dead := &unreadableConvoyStore{Store: beads.NewMemStore()}
	shared := beads.NewMemStore()
	shared.IDPrefix = "sh"
	sharedConvoy, _ := shared.Create(beads.Bead{Title: "shared convoy", Type: "convoy"})
	state.cfg.Rigs = append(state.cfg.Rigs,
		config.Rig{Name: "asleep", Path: "/tmp/asleep", Suspended: true},
		config.Rig{Name: "dozing", Path: "/tmp/dozing", SuspendedOnStart: true},
		config.Rig{Name: "zawake", Path: "/tmp/zawake"},
	)
	state.stores["asleep"] = dead
	state.stores["dozing"] = shared
	state.stores["zawake"] = shared

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoys"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
		Partial bool `json:"partial"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	var titles []string
	for _, item := range list.Items {
		titles = append(titles, item.Title)
	}
	slices.Sort(titles)
	if list.Partial || !slices.Equal(titles, []string{"served convoy", "shared convoy"}) {
		t.Errorf("list = %q, partial %v; want the served and shared convoys and no partial answer", titles, list.Partial)
	}

	for _, id := range []string{convoy.ID, sharedConvoy.ID} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/convoy/")+id+"/check", nil))
		if rec.Code != http.StatusOK {
			t.Errorf("check %s: status = %d, want 200; body = %s", id, rec.Code, rec.Body.String())
		}
	}
	if n := dead.reads.Load(); n != 0 {
		t.Errorf("the suspended rig's store was read %d times, want 0", n)
	}
}

// convoyReadStore counts by-id probes, including misses. Item reads for add
// and remove are separate from the probe for the convoy itself.
type convoyReadStore struct {
	beads.Store
	gets atomic.Int32
	fail bool
}

func (s *convoyReadStore) Get(id string) (beads.Bead, error) {
	if id != "zz-item" {
		s.gets.Add(1)
	}
	if (id == "zz-failure" || id == "legacy-failure") && s.fail {
		return beads.Bead{}, errors.New("owner offline")
	}
	return s.Store.Get(id)
}

func convoyReadFixture(t *testing.T) (*fakeMutatorState, *convoyReadStore, *convoyReadStore, *convoyReadStore) {
	t.Helper()
	state := newFakeMutatorState(t)
	state.cfg.Workspace.Prefix = "ct"
	state.cfg.Rigs = []config.Rig{
		{Name: "asleep", Prefix: "sl", Suspended: true},
		{Name: "zulu", Prefix: "zz"},
	}
	state.rigBits.suspended = map[string]bool{"asleep": true}
	city := &convoyReadStore{Store: beads.NewMemStore()}
	warm := &convoyReadStore{fail: true, Store: beads.NewMemStoreFrom(1, []beads.Bead{
		{ID: "zz-1", Type: "convoy", Status: "open"},
		{ID: "zz-item", Type: "task", Status: "open", ParentID: "zz-1"},
		{ID: "zz-task", Type: "task", Status: "open"},
	}, nil)}
	cold := &convoyReadStore{Store: beads.NewMemStoreFrom(1, []beads.Bead{
		{ID: "sl-1", Type: "convoy", Status: "open"},
		{ID: "sl-root", Type: "task", Status: "open", Metadata: map[string]string{"gc.kind": "workflow"}},
	}, nil)}
	state.cityBeadStore = city
	state.stores = map[string]beads.Store{"asleep": cold, "zulu": warm}
	// Under the split-strict gate an unsplit city serves the classes through a
	// second view of its own store, so a class probe would count as a city work
	// read. Give the classes the separate binding a split city has.
	if splittest.GateEnabled() {
		binding := beads.NewMemStore()
		state.graphBeadStore, state.sessionsBeadStore = binding, binding
		state.ordersBeadStore, state.nudgesBeadStore = binding, binding
	}
	return state, city, warm, cold
}

// sameConvoyReads compares Get counts [city warm suspended]. The split-strict
// gate's work view reads a row again to classify it before listing its deps, so
// under the gate a store that should be read may count more; a store that
// should stay cold must still count nothing.
func sameConvoyReads(got, want [3]int32) bool {
	if !splittest.GateEnabled() {
		return got == want
	}
	for i := range got {
		if got[i] < want[i] || (want[i] == 0 && got[i] != 0) {
			return false
		}
	}
	return true
}

func TestConvoyRoutesResolveOwner(t *testing.T) {
	for _, route := range []string{"get", "add", "remove", "check", "close", "delete"} {
		t.Run(route, func(t *testing.T) {
			state, city, warm, cold := convoyReadFixture(t)
			h := newTestCityHandler(t, state)
			status, code := http.StatusBadRequest, "invalid-request"
			if route == "get" {
				status, code = http.StatusNotFound, "convoy-not-found"
			}
			for _, tc := range []struct {
				id           string
				status       int
				code, detail string
			}{
				{"zz-missing", 404, "convoy-not-found", "convoy zz-missing not found"},
				{"zz-task", status, code, "bead zz-task is not a convoy"},
				{"zz-failure", 500, "internal", "owner offline"},
				{"legacy-failure", 500, "internal", "owner offline"},
				{"zz-1", 200, "", ""},
			} {
				url := cityURL(state, "/convoy/"+tc.id)
				var req *http.Request
				switch route {
				case "get":
					req = httptest.NewRequest("GET", url, nil)
				case "check":
					req = httptest.NewRequest("GET", url+"/check", nil)
				case "delete":
					req = newDeleteRequest(url)
				case "close":
					req = newPostRequest(url+"/close", nil)
				default:
					req = newPostRequest(url+"/"+route, strings.NewReader(`{"items":["zz-item"]}`))
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != tc.status {
					t.Errorf("%s: got %d %s, want %d", tc.id, rec.Code, rec.Body, tc.status)
				} else if tc.code != "" {
					var problem struct{ Code, Detail string }
					if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil || problem.Code != tc.code || problem.Detail != tc.detail {
						t.Errorf("%s: got %s, want %s: %s", tc.id, rec.Body, tc.code, tc.detail)
					}
				}
				got := [3]int32{city.gets.Swap(0), warm.gets.Swap(0), cold.gets.Swap(0)}
				// A miss on GET and DELETE still calls the graph compatibility probe.
				if tc.id == "zz-missing" && (route == "get" || route == "delete") {
					continue
				}
				want := [3]int32{0, 1, 0}
				if tc.id == "legacy-failure" {
					want = [3]int32{1, 1, 1}
					if route == "check" {
						want[2] = 0
					}
				}
				if !sameConvoyReads(got, want) {
					t.Errorf("%s: Get counts [city warm suspended] = %v, want %v", tc.id, got, want)
				}
			}
		})
	}
}

func TestConvoyCheckSkipsSuspendedOwner(t *testing.T) {
	state, city, warm, cold := convoyReadFixture(t)
	h := newTestCityHandler(t, state)
	for _, tc := range []struct {
		path   string
		status int
		reads  int32
	}{{"/convoy/sl-1/check", 404, 0}, {"/convoy/sl-1", 200, 1}} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, tc.path), nil))
		got := [3]int32{city.gets.Load(), warm.gets.Load(), cold.gets.Load()}
		if rec.Code != tc.status || !sameConvoyReads(got, [3]int32{0, 0, tc.reads}) {
			t.Errorf("%s: got %d, Get counts [city warm suspended] = %v, want %d [0 0 %d]", tc.path, rec.Code, got, tc.status, tc.reads)
		}
	}
}
