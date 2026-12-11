package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/importsvc"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/storeref"
)

type prefixedAliasStore struct {
	prefix        string
	base          *beads.MemStore
	getCalls      int
	updateCalls   int
	closeCalls    int
	reopenCalls   int
	childrenCalls int
}

func newPrefixedAliasStore(prefix string) *prefixedAliasStore {
	return &prefixedAliasStore{
		prefix: prefix,
		base:   beads.NewMemStore(),
	}
}

func (s *prefixedAliasStore) aliasToBase(id string) string {
	if strings.HasPrefix(id, s.prefix) {
		return "gc" + strings.TrimPrefix(id, s.prefix)
	}
	return id
}

func (s *prefixedAliasStore) baseToAlias(id string) string {
	if strings.HasPrefix(id, "gc") {
		return s.prefix + strings.TrimPrefix(id, "gc")
	}
	return id
}

func (s *prefixedAliasStore) beadToAlias(b beads.Bead) beads.Bead {
	b.ID = s.baseToAlias(b.ID)
	if b.ParentID != "" {
		b.ParentID = s.baseToAlias(b.ParentID)
	}
	if len(b.Needs) > 0 {
		needs := make([]string, 0, len(b.Needs))
		for _, need := range b.Needs {
			depType, depID, ok := strings.Cut(need, ":")
			if ok && depType != "" && depID != "" {
				needs = append(needs, depType+":"+s.baseToAlias(depID))
				continue
			}
			needs = append(needs, s.baseToAlias(need))
		}
		b.Needs = needs
	}
	return b
}

func (s *prefixedAliasStore) depToAlias(dep beads.Dep) beads.Dep {
	dep.IssueID = s.baseToAlias(dep.IssueID)
	dep.DependsOnID = s.baseToAlias(dep.DependsOnID)
	return dep
}

func (s *prefixedAliasStore) Create(b beads.Bead) (beads.Bead, error) {
	if b.ParentID != "" {
		b.ParentID = s.aliasToBase(b.ParentID)
	}
	if len(b.Needs) > 0 {
		needs := make([]string, 0, len(b.Needs))
		for _, need := range b.Needs {
			depType, depID, ok := strings.Cut(need, ":")
			if ok && depType != "" && depID != "" {
				needs = append(needs, depType+":"+s.aliasToBase(depID))
				continue
			}
			needs = append(needs, s.aliasToBase(need))
		}
		b.Needs = needs
	}
	created, err := s.base.Create(b)
	if err != nil {
		return beads.Bead{}, err
	}
	return s.beadToAlias(created), nil
}

type sparseCreateStore struct {
	*beads.MemStore
}

func newSparseCreateStore() *sparseCreateStore {
	return &sparseCreateStore{MemStore: beads.NewMemStore()}
}

func (s *sparseCreateStore) Create(b beads.Bead) (beads.Bead, error) {
	created, err := s.MemStore.Create(b)
	if err != nil {
		return beads.Bead{}, err
	}
	return beads.Bead{
		ID:        created.ID,
		Title:     created.Title,
		Type:      created.Type,
		Status:    created.Status,
		CreatedAt: created.CreatedAt,
	}, nil
}

func (s *prefixedAliasStore) Get(id string) (beads.Bead, error) {
	s.getCalls++
	b, err := s.base.Get(s.aliasToBase(id))
	if err != nil {
		return beads.Bead{}, err
	}
	return s.beadToAlias(b), nil
}

func (s *prefixedAliasStore) Update(id string, opts beads.UpdateOpts) error {
	s.updateCalls++
	if opts.ParentID != nil {
		parentID := s.aliasToBase(*opts.ParentID)
		opts.ParentID = &parentID
	}
	return s.base.Update(s.aliasToBase(id), opts)
}

func (s *prefixedAliasStore) Close(id string) error {
	s.closeCalls++
	return s.base.Close(s.aliasToBase(id))
}

func (s *prefixedAliasStore) Reopen(id string) error {
	s.reopenCalls++
	return s.base.Reopen(s.aliasToBase(id))
}

func (s *prefixedAliasStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	mapped := make([]string, 0, len(ids))
	for _, id := range ids {
		mapped = append(mapped, s.aliasToBase(id))
	}
	return s.base.CloseAll(mapped, metadata)
}

func (s *prefixedAliasStore) ListOpen(status ...string) ([]beads.Bead, error) {
	items, err := s.base.ListOpen(status...)
	if err != nil {
		return nil, err
	}
	out := make([]beads.Bead, 0, len(items))
	for _, item := range items {
		out = append(out, s.beadToAlias(item))
	}
	return out, nil
}

func (s *prefixedAliasStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.ParentID != "" {
		s.childrenCalls++
		query.ParentID = s.aliasToBase(query.ParentID)
	}
	if len(query.Metadata) > 0 {
		filters := make(map[string]string, len(query.Metadata))
		for k, v := range query.Metadata {
			switch k {
			case "gc.root_bead_id", "gc.workflow_id", "gc.source_bead_id":
				filters[k] = s.aliasToBase(v)
			default:
				filters[k] = v
			}
		}
		query.Metadata = filters
	}
	items, err := s.base.List(query)
	if err != nil {
		return nil, err
	}
	out := make([]beads.Bead, 0, len(items))
	for _, item := range items {
		out = append(out, s.beadToAlias(item))
	}
	return out, nil
}

func (s *prefixedAliasStore) Ready(query ...beads.ReadyQuery) ([]beads.Bead, error) {
	items, err := s.base.Ready(query...)
	if err != nil {
		return nil, err
	}
	out := make([]beads.Bead, 0, len(items))
	for _, item := range items {
		out = append(out, s.beadToAlias(item))
	}
	return out, nil
}

func (s *prefixedAliasStore) Children(parentID string, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	s.childrenCalls++
	items, err := s.base.Children(s.aliasToBase(parentID), opts...)
	if err != nil {
		return nil, err
	}
	out := make([]beads.Bead, 0, len(items))
	for _, item := range items {
		out = append(out, s.beadToAlias(item))
	}
	return out, nil
}

func (s *prefixedAliasStore) ListByLabel(label string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	items, err := s.base.ListByLabel(label, limit, opts...)
	if err != nil {
		return nil, err
	}
	out := make([]beads.Bead, 0, len(items))
	for _, item := range items {
		out = append(out, s.beadToAlias(item))
	}
	return out, nil
}

func (s *prefixedAliasStore) ListByAssignee(assignee, status string, limit int) ([]beads.Bead, error) {
	items, err := s.base.ListByAssignee(assignee, status, limit)
	if err != nil {
		return nil, err
	}
	out := make([]beads.Bead, 0, len(items))
	for _, item := range items {
		out = append(out, s.beadToAlias(item))
	}
	return out, nil
}

func (s *prefixedAliasStore) SetMetadata(id, key, value string) error {
	return s.base.SetMetadata(s.aliasToBase(id), key, value)
}

func (s *prefixedAliasStore) SetMetadataBatch(id string, kvs map[string]string) error {
	return s.base.SetMetadataBatch(s.aliasToBase(id), kvs)
}

func (s *prefixedAliasStore) SetLocalString(id, key, value string) error {
	return s.base.SetLocalString(s.aliasToBase(id), key, value)
}

func (s *prefixedAliasStore) GetLocalString(id, key string) (string, error) {
	return s.base.GetLocalString(s.aliasToBase(id), key)
}

func (s *prefixedAliasStore) Tx(commitMsg string, fn func(beads.Tx) error) error {
	if fn == nil {
		return s.base.Tx(commitMsg, nil)
	}
	return s.base.Tx(commitMsg, func(beads.Tx) error {
		return fn(s)
	})
}

func (s *prefixedAliasStore) Ping() error {
	return s.base.Ping()
}

func (s *prefixedAliasStore) DepAdd(issueID, dependsOnID, depType string) error {
	return s.base.DepAdd(s.aliasToBase(issueID), s.aliasToBase(dependsOnID), depType)
}

func (s *prefixedAliasStore) DepRemove(issueID, dependsOnID string) error {
	return s.base.DepRemove(s.aliasToBase(issueID), s.aliasToBase(dependsOnID))
}

func (s *prefixedAliasStore) DepList(id, direction string) ([]beads.Dep, error) {
	deps, err := s.base.DepList(s.aliasToBase(id), direction)
	if err != nil {
		return nil, err
	}
	out := make([]beads.Dep, 0, len(deps))
	for _, dep := range deps {
		out = append(out, s.depToAlias(dep))
	}
	return out, nil
}

func (s *prefixedAliasStore) ListByMetadata(filters map[string]string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	result, err := s.base.ListByMetadata(filters, limit, opts...)
	if err != nil {
		return nil, err
	}
	out := make([]beads.Bead, 0, len(result))
	for _, b := range result {
		out = append(out, s.beadToAlias(b))
	}
	return out, nil
}

func (s *prefixedAliasStore) Delete(id string) error {
	return s.base.Delete(s.aliasToBase(id))
}

func configureBeadRouteState(t *testing.T) (*fakeState, *prefixedAliasStore, *prefixedAliasStore) {
	t.Helper()

	state := newFakeState(t)
	state.cityPath = t.TempDir()
	state.cfg.Rigs = []config.Rig{
		{Name: "alpha", Path: "rigs/alpha"},
		{Name: "beta", Path: "rigs/beta"},
	}

	alphaStore := newPrefixedAliasStore("ga")
	betaStore := newPrefixedAliasStore("gb")
	state.stores = map[string]beads.Store{
		"alpha": alphaStore,
		"beta":  betaStore,
	}

	alphaPath := filepath.Join(state.cityPath, "rigs", "alpha")
	betaPath := filepath.Join(state.cityPath, "rigs", "beta")
	if err := os.MkdirAll(filepath.Join(alphaPath, ".beads"), 0o700); err != nil {
		t.Fatalf("MkdirAll(alpha .beads): %v", err)
	}
	if err := os.MkdirAll(betaPath, 0o755); err != nil {
		t.Fatalf("MkdirAll(beta): %v", err)
	}
	routes := `{"prefix":"ga","path":"."}` + "\n" + `{"prefix":"gb","path":"../beta"}`
	if err := os.WriteFile(filepath.Join(alphaPath, ".beads", "routes.jsonl"), []byte(routes), 0o644); err != nil {
		t.Fatalf("WriteFile(routes.jsonl): %v", err)
	}

	return state, alphaStore, betaStore
}

func TestBeadPrefixAllowsAlphanumericPrefixes(t *testing.T) {
	if got := beadPrefix("mcdi3bsyeryols-yyn"); got != "mcdi3bsyeryols" {
		t.Fatalf("beadPrefix() = %q, want alphanumeric prefix", got)
	}
}

// TestResolveStoreByPrefixKeepsRigRouteResolution pins the non-class routing
// behavior: a self-route ("ga" -> ".") resolves to the rig that owns the routes
// file, and a cross-rig route ("gb" -> "../beta") resolves to the rig it points
// at. Both must stay exactly as they are.
func TestResolveStoreByPrefixKeepsRigRouteResolution(t *testing.T) {
	state, alphaStore, betaStore := configureBeadRouteState(t)
	s := New(state)

	loaded := loadedWorkLegs(state.Stores())
	if got, ok := s.resolveRefByPrefix("ga", loaded); !ok || got != storeref.RigRef("alpha") {
		t.Errorf("resolveRefByPrefix(ga) = %q, %t, want the alpha rig (store %p)", got, ok, alphaStore)
	}
	if got, ok := s.resolveRefByPrefix("gb", loaded); !ok || got != storeref.RigRef("beta") {
		t.Errorf("resolveRefByPrefix(gb) = %q, %t, want the beta rig (store %p)", got, ok, betaStore)
	}
}

// TestResolveRefByPrefixStopsAtAnUnloadedOwner pins the rig arm's stop: a
// prefix a configured rig owns belongs to that rig, so when its store is not
// loaded there is no route, and a routes.jsonl entry naming another store for
// the prefix is not consulted (the id is left to the scan), as the frozen
// resolveStoreByPrefix stopped.
func TestResolveRefByPrefixStopsAtAnUnloadedOwner(t *testing.T) {
	state, _, _ := configureBeadRouteState(t)
	delete(state.stores, "alpha")
	cityRoutes := filepath.Join(state.cityPath, ".beads")
	if err := os.MkdirAll(cityRoutes, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityRoutes, "routes.jsonl"), []byte(`{"prefix":"ga","path":"rigs/beta"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state.cfg.Rigs[0].Prefix = "ga"
	s := New(state)
	if ref, ok := s.resolveRefByPrefix("ga", loadedWorkLegs(state.Stores())); ok {
		t.Fatalf("resolveRefByPrefix(ga) = %q with alpha, the prefix's owner, unloaded; want no route", ref)
	}
	if got := referenceStoreByPrefix(s, "ga"); got != nil {
		t.Fatalf("fixture: the frozen resolver routed ga to %v", got)
	}
}

// TestResolveStoreByPrefixDoesNotCaptureForeignRoute pins that a rig route
// resolving to a path which is NOT a registered rig no longer answers with that
// rig's store. The route says the prefix lives elsewhere, so resolution falls
// through to the by-id candidate scan — which still contains every store, so the
// bead stays reachable instead of being pinned to the wrong one.
func TestResolveStoreByPrefixDoesNotCaptureForeignRoute(t *testing.T) {
	state, alphaStore, betaStore := configureBeadRouteState(t)
	cityStore := beads.NewMemStore()
	state.cityBeadStore = cityStore
	alphaPath := filepath.Join(state.cityPath, "rigs", "alpha")
	routes := `{"prefix":"ga","path":"."}` + "\n" +
		`{"prefix":"gb","path":"../beta"}` + "\n" +
		`{"prefix":"gz","path":"../../elsewhere"}`
	if err := os.WriteFile(filepath.Join(alphaPath, ".beads", "routes.jsonl"), []byte(routes), 0o644); err != nil {
		t.Fatalf("WriteFile(routes.jsonl): %v", err)
	}
	s := New(state)

	if got, ok := s.resolveRefByPrefix("gz", loadedWorkLegs(state.Stores())); ok {
		t.Fatalf("resolveRefByPrefix(gz) = %q, want no route (route resolves outside every rig); alpha is %p", got, alphaStore)
	}
	got := s.beadStoresForID("gz-1")
	want := []beads.Store{cityStore, alphaStore, betaStore}
	if len(got) != len(want) {
		t.Fatalf("beadStoresForID(gz-1) = %v (len %d), want the full candidate scan %v", got, len(got), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("beadStoresForID(gz-1)[%d] = %p, want %p", i, got[i], want[i])
		}
	}
}

func TestBeadCloseVerifiesStoreContainsBeadBeforeClosing(t *testing.T) {
	rigStore := beads.NewMemStore()
	created, err := rigStore.Create(beads.Bead{Title: "close me"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	status := "in_progress"
	if err := rigStore.Update(created.ID, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	misrouted := &closeSucceedsWithoutBeadStore{Store: beads.NewMemStore()}
	state := newFakeState(t)
	state.cityBeadStore = misrouted
	state.stores = map[string]beads.Store{"myrig": rigStore}

	s := New(state)
	if _, err := s.humaHandleBeadClose(context.Background(), &BeadCloseInput{ID: created.ID}); err != nil {
		t.Fatalf("humaHandleBeadClose: %v", err)
	}

	if misrouted.closeCalls != 0 {
		t.Fatalf("misrouted close calls = %d, want 0", misrouted.closeCalls)
	}
	got, err := rigStore.Get(created.ID)
	if err != nil {
		t.Fatalf("rig Get: %v", err)
	}
	if got.Status != "closed" {
		t.Fatalf("rig status = %q, want closed", got.Status)
	}
}

func TestBeadStoresForIDUsesConfiguredRigPrefixBeforeFallback(t *testing.T) {
	state := newFakeState(t)
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	state.cityBeadStore = cityStore
	state.stores = map[string]beads.Store{"myrig": rigStore}
	state.cfg.Workspace.Prefix = "ct"
	state.cfg.Rigs = []config.Rig{{Name: "myrig", Path: filepath.Join(state.cityPath, "rigs", "myrig"), Prefix: "rw"}}

	s := New(state)
	stores := s.beadStoresForID("rw-1")
	if len(stores) != 1 || stores[0] != rigStore {
		t.Fatalf("beadStoresForID(rw-1) = %#v, want only configured rig store", stores)
	}
}

func TestBeadStoresForIDUsesConfiguredHyphenatedRigPrefix(t *testing.T) {
	state := newFakeState(t)
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	state.cityBeadStore = cityStore
	state.stores = map[string]beads.Store{"myrig": rigStore}
	state.cfg.Workspace.Prefix = "mlcm"
	state.cfg.Rigs = []config.Rig{{Name: "myrig", Path: filepath.Join(state.cityPath, "rigs", "myrig"), Prefix: "mc-mogbzvrs"}}

	s := New(state)
	stores := s.beadStoresForID("mc-mogbzvrs-hiv.1")
	if len(stores) != 1 || stores[0] != rigStore {
		t.Fatalf("beadStoresForID(hyphenated prefix) = %#v, want only configured rig store", stores)
	}
}

type closeSucceedsWithoutBeadStore struct {
	beads.Store
	closeCalls int
}

func (s *closeSucceedsWithoutBeadStore) Close(string) error {
	s.closeCalls++
	return nil
}

func TestBeadCRUD(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	// Create a bead.
	body := `{"rig":"myrig","title":"Fix login bug","type":"task"}`
	req := newPostRequest(cityURL(state, "/beads"), bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want %d, body: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}

	var created beads.Bead
	json.NewDecoder(rec.Body).Decode(&created) //nolint:errcheck
	if created.Title != "Fix login bug" {
		t.Errorf("Title = %q, want %q", created.Title, "Fix login bug")
	}
	if created.ID == "" {
		t.Fatal("created bead has no ID")
	}

	// Get the bead.
	req = httptest.NewRequest("GET", cityURL(state, "/bead/")+created.ID, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, want %d", rec.Code, http.StatusOK)
	}

	var got beads.Bead
	json.NewDecoder(rec.Body).Decode(&got) //nolint:errcheck
	if got.Title != "Fix login bug" {
		t.Errorf("Title = %q, want %q", got.Title, "Fix login bug")
	}

	// Close the bead.
	req = newPostRequest(cityURL(state, "/bead/")+created.ID+"/close", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("close status = %d, want %d", rec.Code, http.StatusOK)
	}

	// Verify closed.
	req = httptest.NewRequest("GET", cityURL(state, "/bead/")+created.ID, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	json.NewDecoder(rec.Body).Decode(&got) //nolint:errcheck
	if got.Status != "closed" {
		t.Errorf("Status = %q, want %q", got.Status, "closed")
	}
}

type laggyParentProjectionStore struct {
	beads.Store
	pendingChildren map[string]string
	waitCalls       int
}

func newLaggyParentProjectionStore() *laggyParentProjectionStore {
	return &laggyParentProjectionStore{
		Store:           beads.NewMemStore(),
		pendingChildren: make(map[string]string),
	}
}

func (s *laggyParentProjectionStore) Update(id string, opts beads.UpdateOpts) error {
	parentChanged := false
	newParentID := ""
	if opts.ParentID != nil {
		current, err := s.Get(id)
		if err != nil {
			return err
		}
		parentChanged = current.ParentID != *opts.ParentID
		newParentID = *opts.ParentID
	}
	if err := s.Store.Update(id, opts); err != nil {
		return err
	}
	if parentChanged && newParentID != "" {
		s.pendingChildren[id] = newParentID
	}
	return nil
}

func (s *laggyParentProjectionStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	items, err := s.Store.List(query)
	if err != nil {
		return nil, err
	}
	if query.ParentID == "" || len(s.pendingChildren) == 0 {
		return items, nil
	}
	filtered := make([]beads.Bead, 0, len(items))
	for _, item := range items {
		if s.pendingChildren[item.ID] == query.ParentID {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered, nil
}

func (s *laggyParentProjectionStore) WaitForParentProjection(_ context.Context, id string, _, _ string) error {
	s.waitCalls++
	delete(s.pendingChildren, id)
	return nil
}

type projectionConflictStore struct {
	beads.Store
	waitCalls int
}

func (s *projectionConflictStore) WaitForParentProjection(_ context.Context, _, _, _ string) error {
	s.waitCalls++
	return beads.ErrParentProjectionSuperseded
}

type projectionWaitErrorStore struct {
	beads.Store
	err         error
	hasDeadline bool
	// budget is the time left before the wait's deadline when it started.
	budget time.Duration
}

func (s *projectionWaitErrorStore) WaitForParentProjection(ctx context.Context, _, _, _ string) error {
	var deadline time.Time
	deadline, s.hasDeadline = ctx.Deadline()
	s.budget = time.Until(deadline)
	return s.err
}

// projectionWaitClientGoneStore models a client that disconnects mid-wait
// after a backend read had already failed with its own timeout: the returned
// error carries both context errors.
type projectionWaitClientGoneStore struct {
	beads.Store
	disconnect func()
}

func (s *projectionWaitClientGoneStore) WaitForParentProjection(ctx context.Context, id, _, _ string) error {
	s.disconnect()
	<-ctx.Done()
	return fmt.Errorf("updating bead %q: waiting for parent projection: %w (last check error: %w)", id, ctx.Err(), fmt.Errorf("bd list: %w", context.DeadlineExceeded))
}

// TestBeadListBoundedReadIsStableOrderedPrefixAcrossRigs pins the #3208
// contract: a limit-bounded GET /beads returns a deterministic prefix of one
// global (created_at DESC, id DESC) total order across rig stores — not a
// per-rig concatenation — and a truncated response carries next_cursor so
// the remainder is fetchable.
func TestBeadListBoundedReadIsStableOrderedPrefixAcrossRigs(t *testing.T) {
	state := newFakeState(t)
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	mk := func(id string, minutes int) beads.Bead {
		return beads.Bead{
			ID:        id,
			Title:     id,
			Status:    "open",
			Type:      "task",
			CreatedAt: base.Add(time.Duration(minutes) * time.Minute),
		}
	}
	// Creation times interleave across the two rigs so per-rig concatenation
	// and the global total order disagree.
	state.stores["arig"] = beads.NewMemStoreFrom(0, []beads.Bead{
		mk("aa-1", 1), mk("aa-3", 3), mk("aa-5", 5),
	}, nil)
	state.stores["zrig"] = beads.NewMemStoreFrom(0, []beads.Bead{
		mk("zz-2", 2), mk("zz-4", 4), mk("zz-6", 6),
	}, nil)
	h := newTestCityHandler(t, state)

	type listResp struct {
		Items      []beads.Bead `json:"items"`
		Total      int          `json:"total"`
		NextCursor string       `json:"next_cursor"`
	}
	get := func(url string) listResp {
		t.Helper()
		req := httptest.NewRequest("GET", cityURL(state, url), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200: %s", url, rec.Code, rec.Body.String())
		}
		var resp listResp
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode %s: %v", url, err)
		}
		return resp
	}
	ids := func(items []beads.Bead) []string {
		out := make([]string, 0, len(items))
		for _, b := range items {
			out = append(out, b.ID)
		}
		return out
	}

	first := get("/beads?limit=4")
	wantFirst := []string{"zz-6", "aa-5", "zz-4", "aa-3"}
	if got := ids(first.Items); !slices.Equal(got, wantFirst) {
		t.Fatalf("bounded page ids = %v, want global order %v", got, wantFirst)
	}
	if first.Total != 6 {
		t.Fatalf("total = %d, want 6", first.Total)
	}
	if first.NextCursor == "" {
		t.Fatalf("truncated bounded read returned no next_cursor; remainder is unfetchable")
	}

	// The same bounded read must return the same page — the #3208 symptom
	// was per-call-different subsets.
	if again := get("/beads?limit=4"); !slices.Equal(ids(again.Items), wantFirst) {
		t.Fatalf("repeat bounded page ids = %v, want %v (non-deterministic page)", ids(again.Items), wantFirst)
	}

	rest := get("/beads?limit=4&cursor=" + first.NextCursor)
	wantRest := []string{"zz-2", "aa-1"}
	if got := ids(rest.Items); !slices.Equal(got, wantRest) {
		t.Fatalf("continuation ids = %v, want %v", got, wantRest)
	}
	if rest.NextCursor != "" {
		t.Fatalf("final page next_cursor = %q, want empty", rest.NextCursor)
	}
}

func TestBeadListFiltering(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	store.Create(beads.Bead{Title: "Open task", Type: "task"})                           //nolint:errcheck
	store.Create(beads.Bead{Title: "Message", Type: "message"})                          //nolint:errcheck
	store.Create(beads.Bead{Title: "Labeled", Type: "task", Labels: []string{"urgent"}}) //nolint:errcheck
	h := newTestCityHandler(t, state)

	// Filter by type.
	req := httptest.NewRequest("GET", cityURL(state, "/beads?type=message"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var resp struct {
		Items []beads.Bead `json:"items"`
		Total int          `json:"total"`
	}
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if resp.Total != 1 {
		t.Errorf("type filter: Total = %d, want 1", resp.Total)
	}

	// Filter by label.
	req = httptest.NewRequest("GET", cityURL(state, "/beads?label=urgent"), nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if resp.Total != 1 {
		t.Errorf("label filter: Total = %d, want 1", resp.Total)
	}
}

func TestBeadListCrossRig(t *testing.T) {
	state := newFakeState(t)
	store2 := beads.NewMemStore()
	// Two rigs mint under different prefixes (config.Rig.EffectivePrefix); two
	// MemStores left on the default prefix would both mint "gc-1", i.e. one bead
	// co-resident in two legs rather than two beads.
	store2.IDPrefix = "r2"
	state.stores["rig2"] = store2

	state.stores["myrig"].Create(beads.Bead{Title: "Bead from rig1"}) //nolint:errcheck
	store2.Create(beads.Bead{Title: "Bead from rig2"})                //nolint:errcheck
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/beads"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var resp struct {
		Items []beads.Bead `json:"items"`
		Total int          `json:"total"`
	}
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if resp.Total != 2 {
		t.Errorf("cross-rig: Total = %d, want 2", resp.Total)
	}
}

func TestBeadGetNotFound(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/bead/nonexistent"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestBeadGetUsesRoutePrefixStore(t *testing.T) {
	state, alphaStore, betaStore := configureBeadRouteState(t)
	created, err := betaStore.Create(beads.Bead{Title: "Routed beta bead"})
	if err != nil {
		t.Fatalf("Create(beta): %v", err)
	}
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/bead/")+created.ID, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got beads.Bead
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("Decode(): %v", err)
	}
	if got.Title != "Routed beta bead" {
		t.Fatalf("Title = %q, want %q", got.Title, "Routed beta bead")
	}
	if alphaStore.getCalls != 0 {
		t.Fatalf("alphaStore.getCalls = %d, want 0", alphaStore.getCalls)
	}
	if betaStore.getCalls != 1 {
		t.Fatalf("betaStore.getCalls = %d, want 1", betaStore.getCalls)
	}
}

func TestBeadGetIncludesUpdatedAtWhenPopulated(t *testing.T) {
	createdAt := time.Date(2026, 5, 27, 12, 0, 0, 0, time.UTC)
	updatedAt := createdAt.Add(5 * time.Minute)
	state := newFakeState(t)
	state.stores["myrig"] = beads.NewMemStoreFrom(0, []beads.Bead{{
		ID:        "gc-updated",
		Title:     "Updated bead",
		Status:    "open",
		Type:      "task",
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
	}}, nil)
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/bead/gc-updated"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("Decode(): %v", err)
	}
	if got["updated_at"] != updatedAt.Format(time.RFC3339Nano) {
		t.Fatalf("updated_at = %v, want %q", got["updated_at"], updatedAt.Format(time.RFC3339Nano))
	}
}

func TestBeadGetOmitsUpdatedAtWhenZero(t *testing.T) {
	createdAt := time.Date(2026, 5, 27, 12, 0, 0, 0, time.UTC)
	state := newFakeState(t)
	state.stores["myrig"] = beads.NewMemStoreFrom(0, []beads.Bead{{
		ID:        "gc-legacy",
		Title:     "Legacy bead",
		Status:    "open",
		Type:      "task",
		CreatedAt: createdAt,
	}}, nil)
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/bead/gc-legacy"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("Decode(): %v", err)
	}
	if updatedAt, ok := got["updated_at"]; ok {
		t.Fatalf("updated_at = %v, want omitted", updatedAt)
	}
}

func TestBeadReady(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	store.Create(beads.Bead{Title: "Open"}) //nolint:errcheck
	b2, _ := store.Create(beads.Bead{Title: "Closed"})
	store.Close(b2.ID) //nolint:errcheck
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/beads/ready"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var resp struct {
		Items []beads.Bead `json:"items"`
		Total int          `json:"total"`
	}
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if resp.Total != 1 {
		t.Errorf("ready: Total = %d, want 1", resp.Total)
	}
}

// TestBeadReadyFederatesCityStore asserts that city-scope ready work surfaces
// through GET /beads/ready. The pre-fix handler queried only the per-rig
// BeadStores() and dropped beads that live in the city store.
func TestBeadReadyFederatesCityStore(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	cityBead, err := state.cityBeadStore.Create(beads.Bead{Title: "city-scope ready"})
	if err != nil {
		t.Fatalf("Create(cityBead): %v", err)
	}
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/beads/ready"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var resp struct {
		Items []beads.Bead `json:"items"`
		Total int          `json:"total"`
	}
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	found := false
	for _, b := range resp.Items {
		if b.ID == cityBead.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("ready Items = %+v, want city bead %s", resp.Items, cityBead.ID)
	}
}

// TestBeadReadyDedupesCityAliasedStore mirrors the production wiring where
// BeadStores() also returns the city store keyed by CityName(). The handler
// must surface a city-scope ready bead exactly once and must not record a
// duplicate partial error for the doubly-federated city store.
func TestBeadReadyDedupesCityAliasedStore(t *testing.T) {
	state := newFakeState(t)
	store := beads.NewMemStore()
	state.cityBeadStore = store
	state.stores[state.cityName] = store
	cityBead, err := store.Create(beads.Bead{Title: "city-scope ready"})
	if err != nil {
		t.Fatalf("Create(cityBead): %v", err)
	}
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/beads/ready"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var resp struct {
		Items         []beads.Bead `json:"items"`
		Total         int          `json:"total"`
		PartialErrors []string     `json:"partial_errors"`
	}
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	count := 0
	for _, b := range resp.Items {
		if b.ID == cityBead.ID {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("city bead %s appeared %d times in Items %+v, want exactly 1", cityBead.ID, count, resp.Items)
	}
	if len(resp.PartialErrors) != 0 {
		t.Fatalf("PartialErrors = %v, want empty", resp.PartialErrors)
	}
}

func TestBeadListInProgressUsesLiveLookup(t *testing.T) {
	state := newFakeState(t)
	backing := beads.NewMemStore()
	work, err := backing.Create(beads.Bead{Title: "active work"})
	if err != nil {
		t.Fatalf("Create(work): %v", err)
	}
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	state.stores["myrig"] = cache
	status := "in_progress"
	if err := backing.Update(work.ID, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("Update(work): %v", err)
	}

	h := newTestCityHandler(t, state)
	req := httptest.NewRequest("GET", cityURL(state, "/beads?status=in_progress"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Items []beads.Bead `json:"items"`
		Total int          `json:"total"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Total != 1 || len(resp.Items) != 1 || resp.Items[0].ID != work.ID {
		t.Fatalf("in_progress beads = %+v, want only %s", resp.Items, work.ID)
	}
}

func TestBeadUpdate(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	b, _ := store.Create(beads.Bead{Title: "Test"})
	h := newTestCityHandler(t, state)

	desc := "updated description"
	body := `{"description":"` + desc + `","labels":["new-label"]}`
	req := newPostRequest(cityURL(state, "/bead/")+b.ID+"/update", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want %d", rec.Code, http.StatusOK)
	}

	// Verify update.
	got, _ := store.Get(b.ID)
	if got.Description != desc {
		t.Errorf("Description = %q, want %q", got.Description, desc)
	}
	if len(got.Labels) != 1 || got.Labels[0] != "new-label" {
		t.Errorf("Labels = %v, want [new-label]", got.Labels)
	}
}

func TestBeadUpdateStatusAndMetadata(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	b, _ := store.Create(beads.Bead{Title: "Test"})
	h := newTestCityHandler(t, state)

	body := `{"status":"in_progress","metadata":{"verified":"true"}}`
	req := newPostRequest(cityURL(state, "/bead/")+b.ID+"/update", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want %d", rec.Code, http.StatusOK)
	}

	got, _ := store.Get(b.ID)
	if got.Status != "in_progress" || got.Metadata["verified"] != "true" {
		t.Fatalf("bead = %+v, want in_progress plus metadata", got)
	}
}

func TestBeadCreatePersistsMetadataAndParent(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	parent, err := store.Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	h := newTestCityHandler(t, state)

	body := `{
		"rig":"myrig",
		"title":"Child",
		"type":"feature",
		"parent":"` + parent.ID + `",
		"metadata":{
			"real_world_app.contract.role":"child",
			"real_world_app.contract.run_id":"run-1"
		}
	}`
	req := newPostRequest(cityURL(state, "/beads"), bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want %d, body: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}

	var created beads.Bead
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode created bead: %v", err)
	}
	if created.ParentID != parent.ID {
		t.Fatalf("response parent = %q, want %q", created.ParentID, parent.ID)
	}
	if created.Metadata["real_world_app.contract.run_id"] != "run-1" {
		t.Fatalf("response metadata = %#v, want real_world_app.contract.run_id=run-1", created.Metadata)
	}

	got, err := store.Get(created.ID)
	if err != nil {
		t.Fatalf("Get(created): %v", err)
	}
	if got.ParentID != parent.ID {
		t.Fatalf("stored parent = %q, want %q", got.ParentID, parent.ID)
	}
	if got.Metadata["real_world_app.contract.role"] != "child" || got.Metadata["real_world_app.contract.run_id"] != "run-1" {
		t.Fatalf("stored metadata = %#v, want real-world app metadata", got.Metadata)
	}
}

func TestBeadCreatePersistsDeferUntil(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	h := newTestCityHandler(t, state)

	deferUntil := time.Date(2026, 6, 1, 12, 30, 0, 0, time.UTC)
	body := `{
		"rig":"myrig",
		"title":"Deferred task",
		"type":"task",
		"defer_until":"` + deferUntil.Format(time.RFC3339) + `"
	}`
	req := newPostRequest(cityURL(state, "/beads"), bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want %d, body: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}

	var created beads.Bead
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode created bead: %v", err)
	}
	if created.DeferUntil == nil || !created.DeferUntil.Equal(deferUntil) {
		t.Fatalf("response defer_until = %v, want %s", created.DeferUntil, deferUntil.Format(time.RFC3339))
	}

	got, err := store.Get(created.ID)
	if err != nil {
		t.Fatalf("Get(created): %v", err)
	}
	if got.DeferUntil == nil || !got.DeferUntil.Equal(deferUntil) {
		t.Fatalf("stored defer_until = %v, want %s", got.DeferUntil, deferUntil.Format(time.RFC3339))
	}
}

func TestBeadCreateResponseUsesAuthoritativeStoredBead(t *testing.T) {
	state := newFakeState(t)
	store := newSparseCreateStore()
	state.stores["myrig"] = store
	parent, err := store.Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	h := newTestCityHandler(t, state)

	body := `{
		"rig":"myrig",
		"title":"Child",
		"type":"feature",
		"parent":"` + parent.ID + `",
		"labels":["urgent"],
		"metadata":{"real_world_app.contract.run_id":"run-1"}
	}`
	req := newPostRequest(cityURL(state, "/beads"), bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want %d, body: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}

	var created beads.Bead
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode created bead: %v", err)
	}
	if created.ParentID != parent.ID {
		t.Fatalf("response parent = %q, want %q", created.ParentID, parent.ID)
	}
	if len(created.Labels) != 1 || created.Labels[0] != "urgent" {
		t.Fatalf("response labels = %#v, want [urgent]", created.Labels)
	}
	if created.Metadata["real_world_app.contract.run_id"] != "run-1" {
		t.Fatalf("response metadata = %#v, want real_world_app.contract.run_id=run-1", created.Metadata)
	}
}

func TestBeadUpdateUsesRoutePrefixStore(t *testing.T) {
	state, alphaStore, betaStore := configureBeadRouteState(t)
	created, err := betaStore.Create(beads.Bead{Title: "Routed beta bead"})
	if err != nil {
		t.Fatalf("Create(beta): %v", err)
	}
	h := newTestCityHandler(t, state)

	body := `{"description":"updated via route"}`
	req := newPostRequest(cityURL(state, "/bead/")+created.ID+"/update", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	got, err := betaStore.Get(created.ID)
	if err != nil {
		t.Fatalf("Get(beta): %v", err)
	}
	if got.Description != "updated via route" {
		t.Fatalf("Description = %q, want %q", got.Description, "updated via route")
	}
	if alphaStore.updateCalls != 0 {
		t.Fatalf("alphaStore.updateCalls = %d, want 0", alphaStore.updateCalls)
	}
	if betaStore.updateCalls != 1 {
		t.Fatalf("betaStore.updateCalls = %d, want 1", betaStore.updateCalls)
	}
}

func TestBeadStoresForIDUsesLongestConfiguredHyphenatedPrefix(t *testing.T) {
	state := newFakeState(t)
	cityStore := beads.NewMemStore()
	rigStore := beads.NewMemStore()
	state.cityBeadStore = cityStore
	state.cfg.Workspace.Prefix = "mc"
	state.cfg.Rigs = []config.Rig{{
		Name:   "alpha",
		Path:   "/tmp/alpha",
		Prefix: "mc-alpha",
	}}
	state.stores = map[string]beads.Store{"alpha": rigStore}

	server := &Server{state: state}
	stores := server.beadStoresForID("mc-alpha-123")
	if len(stores) != 1 || stores[0] != rigStore {
		t.Fatalf("beadStoresForID returned %#v, want only authoritative rig store", stores)
	}
}

func TestBeadUpdateSetsAndClearsParent(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	parent, err := store.Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := store.Create(beads.Bead{Title: "Child"})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	h := newTestCityHandler(t, state)

	body := `{"parent":"` + parent.ID + `"}`
	req := newPostRequest(cityURL(state, "/bead/")+child.ID+"/update", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("set parent status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	got, err := store.Get(child.ID)
	if err != nil {
		t.Fatalf("Get(child): %v", err)
	}
	if got.ParentID != parent.ID {
		t.Fatalf("parent after set = %q, want %q", got.ParentID, parent.ID)
	}

	req = newPostRequest(cityURL(state, "/bead/")+child.ID+"/update", bytes.NewBufferString(`{"parent":null}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("clear parent status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	got, err = store.Get(child.ID)
	if err != nil {
		t.Fatalf("Get(child after clear): %v", err)
	}
	if got.ParentID != "" {
		t.Fatalf("parent after clear = %q, want empty", got.ParentID)
	}
}

func TestBeadUpdateWaitsForParentProjectionBeforeReturning(t *testing.T) {
	state := newFakeState(t)
	store := newLaggyParentProjectionStore()
	state.stores["myrig"] = store
	parent, err := store.Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := store.Create(beads.Bead{Title: "Child"})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	h := newTestCityHandler(t, state)

	req := newPostRequest(cityURL(state, "/bead/")+child.ID+"/update", bytes.NewBufferString(`{"parent":"`+parent.ID+`"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if store.waitCalls != 1 {
		t.Fatalf("waitCalls = %d, want 1", store.waitCalls)
	}

	req = httptest.NewRequest("GET", cityURL(state, "/bead/")+parent.ID+"/deps", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("deps status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Children []beads.Bead `json:"children"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("Decode(): %v", err)
	}
	if len(resp.Children) != 1 || resp.Children[0].ID != child.ID {
		t.Fatalf("children = %#v, want [%s]", resp.Children, child.ID)
	}
}

func TestBeadUpdateWaitsForParentProjectionThroughCachingStore(t *testing.T) {
	state := newFakeState(t)
	backing := newLaggyParentProjectionStore()
	state.stores["myrig"] = beads.NewCachingStoreForTest(backing, nil)
	parent, err := state.stores["myrig"].Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := state.stores["myrig"].Create(beads.Bead{Title: "Child"})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	h := newTestCityHandler(t, state)

	req := newPostRequest(cityURL(state, "/bead/")+child.ID+"/update", bytes.NewBufferString(`{"parent":"`+parent.ID+`"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if backing.waitCalls != 1 {
		t.Fatalf("waitCalls = %d, want 1", backing.waitCalls)
	}

	req = httptest.NewRequest("GET", cityURL(state, "/bead/")+parent.ID+"/deps", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("deps status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Children []beads.Bead `json:"children"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("Decode(): %v", err)
	}
	if len(resp.Children) != 1 || resp.Children[0].ID != child.ID {
		t.Fatalf("children = %#v, want [%s]", resp.Children, child.ID)
	}
}

func TestBeadUpdateSkipsParentProjectionWaitForClosedBead(t *testing.T) {
	state := newFakeState(t)
	store := newLaggyParentProjectionStore()
	state.stores["myrig"] = store
	parent, err := store.Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := store.Create(beads.Bead{Title: "Child"})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	h := newTestCityHandler(t, state)

	req := newPostRequest(cityURL(state, "/bead/")+child.ID+"/update", bytes.NewBufferString(`{"parent":"`+parent.ID+`","status":"closed"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if store.waitCalls != 0 {
		t.Fatalf("waitCalls = %d, want 0", store.waitCalls)
	}
}

// TestBeadUpdateParentProjectionWaitSkipsOnlyAnUpdateThatCloses pins the wait
// gate to the update's own close intent, spelled as the close gate reads it:
// reparenting a bead that is already closed still waits, since the stores'
// projection checks count closed children, and a closing status in any case
// skips the wait just as it takes the close gate.
func TestBeadUpdateParentProjectionWaitSkipsOnlyAnUpdateThatCloses(t *testing.T) {
	for name, tc := range map[string]struct {
		closeFirst bool
		status     string
		wantWaits  int
	}{
		"reparenting an already-closed bead": {closeFirst: true, wantWaits: 1},
		"closing in another case":            {status: "Closed ", wantWaits: 0},
	} {
		t.Run(name, func(t *testing.T) {
			state := newFakeState(t)
			store := newLaggyParentProjectionStore()
			state.stores["myrig"] = store
			parent, err := store.Create(beads.Bead{Title: "Parent"})
			if err != nil {
				t.Fatalf("Create(parent): %v", err)
			}
			child, err := store.Create(beads.Bead{Title: "Child"})
			if err != nil {
				t.Fatalf("Create(child): %v", err)
			}
			if tc.closeFirst {
				if err := store.Close(child.ID); err != nil {
					t.Fatalf("Close(child): %v", err)
				}
			}
			h := newTestCityHandler(t, state)

			fields := map[string]string{"parent": parent.ID}
			if tc.status != "" {
				fields["status"] = tc.status
			}
			body, err := json.Marshal(fields)
			if err != nil {
				t.Fatalf("Marshal(body): %v", err)
			}
			req := newPostRequest(cityURL(state, "/bead/")+child.ID+"/update", bytes.NewReader(body))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("update status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
			}
			got, err := store.Get(child.ID)
			if err != nil {
				t.Fatalf("Get(child): %v", err)
			}
			if got.ParentID != parent.ID {
				t.Fatalf("parent after update = %q, want %q", got.ParentID, parent.ID)
			}
			if store.waitCalls != tc.wantWaits {
				t.Fatalf("waitCalls = %d, want %d", store.waitCalls, tc.wantWaits)
			}
		})
	}
}

func TestBeadUpdateReturnsConflictWhenParentProjectionIsSuperseded(t *testing.T) {
	state := newFakeState(t)
	store := &projectionConflictStore{Store: beads.NewMemStore()}
	state.stores["myrig"] = store
	parent, err := store.Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := store.Create(beads.Bead{Title: "Child"})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	h := newTestCityHandler(t, state)

	req := newPostRequest(cityURL(state, "/bead/")+child.ID+"/update", bytes.NewBufferString(`{"parent":"`+parent.ID+`"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d, body: %s", rec.Code, http.StatusConflict, rec.Body.String())
	}
	if store.waitCalls != 1 {
		t.Fatalf("waitCalls = %d, want 1", store.waitCalls)
	}
}

func TestBeadUpdateParentProjectionWaitHasDeadlineAndMapsErrors(t *testing.T) {
	for _, tc := range []struct {
		name       string
		waitErr    error
		wantStatus int
	}{
		{name: "deleted", waitErr: beads.ErrNotFound, wantStatus: http.StatusConflict},
		{name: "timed out", waitErr: context.DeadlineExceeded, wantStatus: http.StatusGatewayTimeout},
		// The shape the backend waiters return: the deadline plus the last
		// failed check, both wrapped.
		{name: "timed out after failed check", waitErr: fmt.Errorf("updating bead %q: waiting for parent projection: %w (last check error: %w)", "b", context.DeadlineExceeded, errors.New("bd list: invalid connection")), wantStatus: http.StatusGatewayTimeout},
		{name: "canceled", waitErr: fmt.Errorf("updating bead %q: waiting for parent projection: %w", "b", context.Canceled), wantStatus: http.StatusServiceUnavailable},
		{name: "failed", waitErr: errors.New("bd list: invalid connection"), wantStatus: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			defer captureLog(t, &logs)()
			state := newFakeState(t)
			store := &projectionWaitErrorStore{Store: beads.NewMemStore(), err: tc.waitErr}
			state.stores["myrig"] = store
			parent, err := store.Create(beads.Bead{Title: "Parent"})
			if err != nil {
				t.Fatalf("Create(parent): %v", err)
			}
			child, err := store.Create(beads.Bead{Title: "Child"})
			if err != nil {
				t.Fatalf("Create(child): %v", err)
			}
			h := newTestCityHandler(t, state)
			req := newPostRequest(cityURL(state, "/bead/")+child.ID+"/update", bytes.NewBufferString(`{"parent":"`+parent.ID+`"}`))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body: %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if !store.hasDeadline {
				t.Fatal("parent projection wait had no deadline")
			}
			// The lower bound only rules out a much shorter wait; it leaves
			// room for a slow test host.
			if store.budget <= beadParentProjectionWaitTimeout/2 || store.budget > beadParentProjectionWaitTimeout {
				t.Fatalf("parent projection wait budget = %v, want at most %v and more than half of it", store.budget, beadParentProjectionWaitTimeout)
			}
			if tc.wantStatus == http.StatusConflict {
				return
			}
			// Every non-409 failure is logged: the 503/504 bodies are fixed
			// sentences, so the log is where an operator sees why the wait
			// stopped.
			if !slices.ContainsFunc(strings.Split(logs.String(), "\n"), func(line string) bool {
				return strings.Contains(line, child.ID) && strings.Contains(line, tc.waitErr.Error())
			}) {
				t.Fatalf("log = %q, want a line with bead %s and the waiter error %q", logs.String(), child.ID, tc.waitErr)
			}
		})
	}
}

// The status comes from why this request's wait stopped, not from an earlier
// backend timeout that the waiter's error also carries.
func TestBeadUpdateClientDisconnectDuringWaitIs503(t *testing.T) {
	state := newFakeState(t)
	reqCtx, disconnect := context.WithCancel(t.Context())
	defer disconnect()
	store := &projectionWaitClientGoneStore{Store: beads.NewMemStore(), disconnect: disconnect}
	state.stores["myrig"] = store
	parent, err := store.Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := store.Create(beads.Bead{Title: "Child"})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	h := newTestCityHandler(t, state)
	req := newPostRequest(cityURL(state, "/bead/")+child.ID+"/update", bytes.NewBufferString(`{"parent":"`+parent.ID+`"}`)).WithContext(reqCtx)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 for a client that went away, body: %s", rec.Code, rec.Body.String())
	}
}

func TestBeadParentRestoreGraphAndFilteredListWithRig(t *testing.T) {
	state := newFakeState(t)
	backing := beads.NewMemStore()
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	state.stores["alpha"] = cache
	state.cfg.Rigs = append(state.cfg.Rigs, config.Rig{Name: "alpha", Path: "/tmp/alpha"})
	h := newTestCityHandler(t, state)

	createBead := func(body string) beads.Bead {
		t.Helper()
		req := newPostRequest(cityURL(state, "/beads"), bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create status = %d, want %d; body: %s", rec.Code, http.StatusCreated, rec.Body.String())
		}
		var created beads.Bead
		if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
			t.Fatalf("decode created bead: %v", err)
		}
		return created
	}
	postOK := func(path, body string) {
		t.Helper()
		req := newPostRequest(cityURL(state, path), bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s status = %d, want %d; body: %s", path, rec.Code, http.StatusOK, rec.Body.String())
		}
	}
	containsID := func(items []beads.Bead, id string) bool {
		for _, item := range items {
			if item.ID == id {
				return true
			}
		}
		return false
	}

	root := createBead(`{
		"rig":"alpha",
		"title":"MC live contract root",
		"type":"feature",
		"priority":2,
		"labels":["mc-live-contract","root"],
		"metadata":{"mc.contract.run_id":"run-1"}
	}`)
	postOK("/bead/"+root.ID+"/update", `{"status":"in_progress","metadata":{"mc.contract.updated":"true"}}`)
	postOK("/bead/"+root.ID+"/close", ``)
	postOK("/bead/"+root.ID+"/reopen", ``)

	child := createBead(`{
		"rig":"alpha",
		"title":"MC live contract child",
		"type":"task",
		"priority":1,
		"parent":"` + root.ID + `",
		"labels":["mc-live-contract","child","needs-update"],
		"metadata":{"mc.contract.run_id":"run-1"}
	}`)
	sibling := createBead(`{
		"rig":"alpha",
		"title":"MC live contract sibling",
		"type":"bug",
		"priority":3,
		"parent":"` + root.ID + `",
		"labels":["mc-live-contract","sibling"],
		"metadata":{"mc.contract.run_id":"run-1"}
	}`)

	postOK("/bead/"+child.ID+"/update", `{
		"parent":"",
		"status":"in_progress",
		"labels":["verified"],
		"remove_labels":["needs-update"],
		"metadata":{"mc.contract.updated":"true"},
		"type":"bug",
		"priority":4
	}`)
	postOK("/bead/"+child.ID+"/update", `{
		"parent":"`+root.ID+`",
		"metadata":{"mc.contract.parent_restored":"true"}
	}`)

	getBead := httptest.NewRecorder()
	h.ServeHTTP(getBead, httptest.NewRequest("GET", cityURL(state, "/bead/")+child.ID, nil))
	if getBead.Code != http.StatusOK {
		t.Fatalf("get child status = %d, want %d; body: %s", getBead.Code, http.StatusOK, getBead.Body.String())
	}
	var restored beads.Bead
	if err := json.NewDecoder(getBead.Body).Decode(&restored); err != nil {
		t.Fatalf("decode restored child: %v", err)
	}
	if restored.ParentID != root.ID {
		t.Fatalf("restored child parent = %q, want %q", restored.ParentID, root.ID)
	}

	depsRec := httptest.NewRecorder()
	h.ServeHTTP(depsRec, httptest.NewRequest("GET", cityURL(state, "/bead/")+root.ID+"/deps", nil))
	if depsRec.Code != http.StatusOK {
		t.Fatalf("deps status = %d, want %d; body: %s", depsRec.Code, http.StatusOK, depsRec.Body.String())
	}
	var deps BeadDepsResponse
	if err := json.NewDecoder(depsRec.Body).Decode(&deps); err != nil {
		t.Fatalf("decode deps: %v", err)
	}
	if !containsID(deps.Children, child.ID) {
		t.Fatalf("deps children = %#v, want child %s", deps.Children, child.ID)
	}

	graphRec := httptest.NewRecorder()
	h.ServeHTTP(graphRec, httptest.NewRequest("GET", cityURL(state, "/beads/graph/")+root.ID, nil))
	if graphRec.Code != http.StatusOK {
		t.Fatalf("graph status = %d, want %d; body: %s", graphRec.Code, http.StatusOK, graphRec.Body.String())
	}
	var graph BeadGraphResponse
	if err := json.NewDecoder(graphRec.Body).Decode(&graph); err != nil {
		t.Fatalf("decode graph: %v", err)
	}
	if !containsID(graph.Beads, child.ID) || !containsID(graph.Beads, sibling.ID) {
		t.Fatalf("graph beads = %#v, want child %s and sibling %s", graph.Beads, child.ID, sibling.ID)
	}

	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, httptest.NewRequest("GET", cityURL(state, "/beads?label=mc-live-contract&limit=50&rig=alpha"), nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want %d; body: %s", listRec.Code, http.StatusOK, listRec.Body.String())
	}
	var list struct {
		Items []beads.Bead `json:"items"`
		Total int          `json:"total"`
	}
	if err := json.NewDecoder(listRec.Body).Decode(&list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if list.Total < 3 || !containsID(list.Items, root.ID) || !containsID(list.Items, sibling.ID) {
		t.Fatalf("filtered beads = %+v, want root %s and sibling %s", list, root.ID, sibling.ID)
	}
}

func TestBeadDepsUsesRoutePrefixStore(t *testing.T) {
	state, alphaStore, betaStore := configureBeadRouteState(t)
	parent, err := betaStore.Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	child, err := betaStore.Create(beads.Bead{Title: "Child", ParentID: parent.ID})
	if err != nil {
		t.Fatalf("Create(child): %v", err)
	}
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/bead/")+parent.ID+"/deps", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Children []beads.Bead `json:"children"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("Decode(): %v", err)
	}
	if len(resp.Children) != 1 || resp.Children[0].ID != child.ID {
		t.Fatalf("children = %#v, want [%s]", resp.Children, child.ID)
	}
	if alphaStore.childrenCalls != 0 {
		t.Fatalf("alphaStore.childrenCalls = %d, want 0", alphaStore.childrenCalls)
	}
	if betaStore.childrenCalls != 1 {
		t.Fatalf("betaStore.childrenCalls = %d, want 1", betaStore.childrenCalls)
	}
}

func TestBeadDepsIncludesMetadataAttachments(t *testing.T) {
	state, _, betaStore := configureBeadRouteState(t)
	parent, err := betaStore.Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}
	attached, err := betaStore.Create(beads.Bead{Title: "Attached", Type: "molecule"})
	if err != nil {
		t.Fatalf("Create(attached): %v", err)
	}
	if err := betaStore.SetMetadata(parent.ID, "molecule_id", attached.ID); err != nil {
		t.Fatalf("SetMetadata(molecule_id): %v", err)
	}
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/bead/")+parent.ID+"/deps", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Children []beads.Bead `json:"children"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("Decode(): %v", err)
	}
	if len(resp.Children) != 1 || resp.Children[0].ID != attached.ID {
		t.Fatalf("children = %#v, want [%s]", resp.Children, attached.ID)
	}
	if betaStore.getCalls < 2 {
		t.Fatalf("betaStore.getCalls = %d, want at least 2 (parent + attachment)", betaStore.getCalls)
	}
}

func TestBeadPatchAlias(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	b, _ := store.Create(beads.Bead{Title: "Test"})
	h := newTestCityHandler(t, state)

	desc := "patched"
	body := `{"description":"` + desc + `"}`
	req := httptest.NewRequest("PATCH", cityURL(state, "/bead/")+b.ID, bytes.NewBufferString(body))
	req.Header.Set("X-GC-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	got, _ := store.Get(b.ID)
	if got.Description != desc {
		t.Errorf("Description = %q, want %q", got.Description, desc)
	}
}

func TestBeadUpdatePriority(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	b, _ := store.Create(beads.Bead{Title: "Test"})
	h := newTestCityHandler(t, state)

	body := `{"priority":1}`
	req := newPostRequest(cityURL(state, "/bead/")+b.ID+"/update", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want %d", rec.Code, http.StatusOK)
	}

	got, _ := store.Get(b.ID)
	if got.Priority == nil || *got.Priority != 1 {
		t.Fatalf("Priority = %v, want 1", got.Priority)
	}
}

// TestBeadUpdateNullPriorityRejected asserts that `priority: null` is
// rejected with a 4xx + migration-friendly error message, not silently
// ignored. An earlier revision removed the explicit null-vs-absent
// detection so clients that said "clear priority" via null got a 200
// with priority unchanged — a silent semantic shift. The rejection was
// reinstated via a custom UnmarshalJSON on beadUpdateBody. Clients that
// want to clear priority must use a dedicated endpoint (not exposed yet);
// callers who previously sent null by accident now see a clear error.
func TestBeadUpdateNullPriorityRejected(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	priority := 1
	b, _ := store.Create(beads.Bead{Title: "Test", Priority: &priority})
	h := newTestCityHandler(t, state)

	body := `{"priority":null}`
	req := newPostRequest(cityURL(state, "/bead/")+b.ID+"/update", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code < 400 || rec.Code >= 500 {
		t.Fatalf("update status = %d, want 4xx rejecting null priority: body=%s", rec.Code, rec.Body.String())
	}

	got, _ := store.Get(b.ID)
	if got.Priority == nil || *got.Priority != 1 {
		t.Fatalf("Priority = %v, want unchanged 1 (existing value preserved after 4xx)", got.Priority)
	}
}

func TestBeadReopen(t *testing.T) {
	state := newFakeState(t)
	store := newPrefixedAliasStore("myrig-")
	state.stores["myrig"] = store
	b, _ := store.Create(beads.Bead{Title: "Closed task"})
	store.Close(b.ID) //nolint:errcheck
	h := newTestCityHandler(t, state)

	// Reopen the closed bead.
	req := newPostRequest(cityURL(state, "/bead/")+b.ID+"/reopen", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("reopen status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	// Verify reopened.
	got, _ := store.Get(b.ID)
	if got.Status != "open" {
		t.Errorf("Status = %q, want %q", got.Status, "open")
	}
	if store.reopenCalls != 1 {
		t.Fatalf("reopen calls = %d, want 1", store.reopenCalls)
	}
	if store.updateCalls != 0 {
		t.Fatalf("update calls = %d, want 0; reopen must not use generic update", store.updateCalls)
	}
}

func TestBeadReopenNotClosed(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	b, _ := store.Create(beads.Bead{Title: "Open task"})
	h := newTestCityHandler(t, state)

	req := newPostRequest(cityURL(state, "/bead/")+b.ID+"/reopen", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
}

func TestBeadAssign(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	b, _ := store.Create(beads.Bead{Title: "Task"})
	h := newTestCityHandler(t, state)

	body := `{"assignee":"worker-1"}`
	req := newPostRequest(cityURL(state, "/bead/")+b.ID+"/assign", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("assign status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	got, _ := store.Get(b.ID)
	if got.Assignee != "worker-1" {
		t.Errorf("Assignee = %q, want %q", got.Assignee, "worker-1")
	}
}

func TestPhase2BeadAssignNormalizesCurrentSessionAlias(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	store := state.stores["myrig"]
	_, _ = store.Create(beads.Bead{Title: "ID offset"})
	work, _ := store.Create(beads.Bead{Title: "Task"})
	sessionBead := createPhase2APISessionBead(t, state.cityBeadStore)
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := newPostRequest(cityURL(state, "/bead/"+work.ID+"/assign"), bytes.NewBufferString(`{"assignee":"worker"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("assign alias status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	got, _ := store.Get(work.ID)
	if got.Assignee != sessionBead.Metadata["alias"] {
		t.Fatalf("assignee = %q, want canonical alias %q", got.Assignee, sessionBead.Metadata["alias"])
	}

	listReq := httptest.NewRequest("GET", cityURL(state, "/beads?assignee=worker"), nil)
	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list by alias status = %d, want %d; body: %s", listRec.Code, http.StatusOK, listRec.Body.String())
	}
	var listed struct {
		Items []beads.Bead `json:"items"`
	}
	if err := json.NewDecoder(listRec.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Items) != 1 || listed.Items[0].ID != work.ID {
		t.Fatalf("list by alias items = %#v, want only %s", listed.Items, work.ID)
	}
}

// TestPhase2BeadListAssigneeAliasServesEveryRigsBeads pins that resolving an
// assignee alias into several identity terms does not cost a rig its rows: every
// bead assigned to the session, in every rig, is in the response exactly once.
//
// The rigs mint under different prefixes because that is the only shape a
// running city can have — config.ValidateRigs rejects a colliding rig prefix on
// every start, reload and config-edit path, so two rigs cannot mint the same id.
// (Its ancestor left both MemStores on the default prefix, which made "two beads"
// and "one bead resident in two legs" the same fixture; the fan-out reads bead
// ids as identity, the way GET /v0/beads/ready and every by-id endpoint do.)
func TestPhase2BeadListAssigneeAliasServesEveryRigsBeads(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	otherStore := beads.NewMemStore()
	otherStore.IDPrefix = "or"
	state.stores["otherrig"] = otherStore
	state.cfg.Rigs = append(state.cfg.Rigs, config.Rig{Name: "otherrig", Path: "/tmp/otherrig", Prefix: "or"})
	sessionBead := createPhase2APISessionBead(t, state.cityBeadStore)
	workA, _ := state.stores["myrig"].Create(beads.Bead{Title: "Task A", Assignee: sessionBead.ID})
	workB, _ := otherStore.Create(beads.Bead{Title: "Task B", Assignee: sessionBead.ID})
	if workA.ID == workB.ID {
		t.Fatalf("test setup expected distinct per-rig IDs, got %q twice", workA.ID)
	}
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := httptest.NewRequest("GET", cityURL(state, "/beads?assignee=worker"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("list by alias status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var listed struct {
		Items []beads.Bead `json:"items"`
		Total int          `json:"total"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listed.Total != 2 || len(listed.Items) != 2 {
		t.Fatalf("list by alias total/items = %d/%d, want 2/2: %#v", listed.Total, len(listed.Items), listed.Items)
	}
	for _, want := range []string{workA.ID, workB.ID} {
		found := false
		for _, b := range listed.Items {
			if b.ID == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("alias fan-out dropped %q: %#v", want, listed.Items)
		}
	}
}

// TestBeadListAssigneeTermsIncludesAllSessionIdentityForms pins the term SET
// beadListAssigneeTerms enumerates for a resolved session: the input term, the
// bead ID, session_name, alias, configured named identity, and every prior
// alias. Order is not part of the contract (huma_handlers_beads re-sorts
// globally when len(terms)>1); the set must stay stable across the codec swap
// onto session.AssigneeIdentities.
func TestBeadListAssigneeTermsIncludesAllSessionIdentityForms(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	sessionBead, err := state.cityBeadStore.Create(beads.Bead{
		Title:  "Worker session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name":              "test-city--worker",
			"alias":                     "worker",
			"configured_named_identity": "reviewer",
			"alias_history":             "nux,rictus",
			"template":                  "myrig/worker",
			"state":                     "active",
		},
	})
	if err != nil {
		t.Fatalf("Create(session): %v", err)
	}
	srv := New(state)

	terms := srv.beadListAssigneeTerms(context.Background(), srv.state.Stores(), "worker")
	got := make(map[string]bool, len(terms))
	for _, term := range terms {
		got[term] = true
	}
	for _, want := range []string{"worker", sessionBead.ID, "test-city--worker", "reviewer", "nux", "rictus"} {
		if !got[want] {
			t.Errorf("beadListAssigneeTerms(worker) missing %q; got %v", want, terms)
		}
	}
}

func TestPhase2BeadAssignNormalizesCurrentSessionName(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	store := state.stores["myrig"]
	_, _ = store.Create(beads.Bead{Title: "ID offset"})
	work, _ := store.Create(beads.Bead{Title: "Task"})
	sessionBead := createPhase2APISessionBead(t, state.cityBeadStore)
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := newPostRequest(cityURL(state, "/bead/"+work.ID+"/assign"), bytes.NewBufferString(`{"assignee":"test-city--worker"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("assign session_name status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	got, _ := store.Get(work.ID)
	if got.Assignee != sessionBead.Metadata["alias"] {
		t.Fatalf("assignee = %q, want session_name normalized to canonical alias %q", got.Assignee, sessionBead.Metadata["alias"])
	}
}

func TestPhase2BeadAssignMaterializesExactConfiguredNamedIdentity(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	store := state.stores["myrig"]
	_, _ = store.Create(beads.Bead{Title: "ID offset"})
	work, _ := store.Create(beads.Bead{Title: "Task"})
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := newPostRequest(cityURL(state, "/bead/"+work.ID+"/assign"), bytes.NewBufferString(`{"assignee":"myrig/worker"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("assign configured named identity status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	got, _ := store.Get(work.ID)
	if got.Assignee == "" {
		t.Fatalf("assignee = %q, want materialized session identity", got.Assignee)
	}
	sessionID, err := session.ResolveSessionID(beadstest.Sessions(state.cityBeadStore), got.Assignee)
	if err != nil {
		t.Fatalf("ResolveSessionID(materialized assignee %q): %v", got.Assignee, err)
	}
	gotSession, err := state.cityBeadStore.Get(sessionID)
	if err != nil {
		t.Fatalf("Get(materialized session %q): %v", sessionID, err)
	}
	if gotSession.Metadata[apiNamedSessionMetadataKey] != "true" {
		t.Fatalf("configured_named_session = %q, want true", gotSession.Metadata[apiNamedSessionMetadataKey])
	}
	if gotSession.Metadata[apiNamedSessionIdentityKey] != "myrig/worker" {
		t.Fatalf("configured_named_identity = %q, want myrig/worker", gotSession.Metadata[apiNamedSessionIdentityKey])
	}
}

func TestPhase2BeadAssignDoesNotMaterializeNamedSessionForMissingBead(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := newPostRequest(cityURL(state, "/bead/missing/assign"), bytes.NewBufferString(`{"assignee":"myrig/worker"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("assign missing bead status = %d, want %d; body: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
	items, err := state.cityBeadStore.List(beads.ListQuery{Label: session.LabelSession})
	if err != nil {
		t.Fatalf("List(sessions): %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("materialized %d session(s) for missing bead, want 0: %#v", len(items), items)
	}
}

func TestPhase2BeadAssignRejectsUnknownAssigneeAlias(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	store := state.stores["myrig"]
	_, _ = store.Create(beads.Bead{Title: "ID offset"})
	work, _ := store.Create(beads.Bead{Title: "Task"})
	createPhase2APISessionBead(t, state.cityBeadStore)
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := newPostRequest(cityURL(state, "/bead/"+work.ID+"/assign"), bytes.NewBufferString(`{"assignee":"missing-worker"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("assign unknown alias status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	got, _ := store.Get(work.ID)
	if got.Assignee != "" {
		t.Fatalf("assignee after rejected unknown alias = %q, want empty", got.Assignee)
	}
}

func TestPhase2BeadAssignRejectsClosedSessionBeadID(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	store := state.stores["myrig"]
	_, _ = store.Create(beads.Bead{Title: "ID offset"})
	work, _ := store.Create(beads.Bead{Title: "Task"})
	sessionBead := createPhase2APISessionBead(t, state.cityBeadStore)
	closed := "closed"
	if err := state.cityBeadStore.Update(sessionBead.ID, beads.UpdateOpts{Status: &closed}); err != nil {
		t.Fatalf("Update(session status): %v", err)
	}
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := newPostRequest(cityURL(state, "/bead/"+work.ID+"/assign"), bytes.NewBufferString(`{"assignee":"`+sessionBead.ID+`"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("assign closed session status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	got, _ := store.Get(work.ID)
	if got.Assignee != "" {
		t.Fatalf("assignee after rejected closed session = %q, want empty", got.Assignee)
	}
}

func TestPhase2BeadAssignAcceptsRepairableSessionBeadID(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	store := state.stores["myrig"]
	_, _ = store.Create(beads.Bead{Title: "ID offset"})
	work, _ := store.Create(beads.Bead{Title: "Task"})
	sessionBead := createPhase2APISessionBead(t, state.cityBeadStore)
	empty := ""
	if err := state.cityBeadStore.Update(sessionBead.ID, beads.UpdateOpts{Type: &empty}); err != nil {
		t.Fatalf("Update(session type): %v", err)
	}
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := newPostRequest(cityURL(state, "/bead/"+work.ID+"/assign"), bytes.NewBufferString(`{"assignee":"`+sessionBead.ID+`"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("assign repairable session status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	got, _ := store.Get(work.ID)
	if got.Assignee != sessionBead.Metadata["alias"] {
		t.Fatalf("assignee = %q, want repairable session alias %q", got.Assignee, sessionBead.Metadata["alias"])
	}
	gotSession, _ := state.cityBeadStore.Get(sessionBead.ID)
	if gotSession.Type != session.BeadType {
		t.Fatalf("repaired session type = %q, want %q", gotSession.Type, session.BeadType)
	}
}

func TestPhase2BeadUpdateNormalizesRawAssigneeAlias(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	store := state.stores["myrig"]
	_, _ = store.Create(beads.Bead{Title: "ID offset"})
	work, _ := store.Create(beads.Bead{Title: "Task"})
	sessionBead := createPhase2APISessionBead(t, state.cityBeadStore)
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := newPostRequest(cityURL(state, "/bead/"+work.ID+"/update"), bytes.NewBufferString(`{"assignee":"worker"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("update alias status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	got, _ := store.Get(work.ID)
	if got.Assignee != sessionBead.Metadata["alias"] {
		t.Fatalf("assignee = %q, want canonical alias %q", got.Assignee, sessionBead.Metadata["alias"])
	}
}

func TestPhase2BeadCreateNormalizesRawAssigneeAlias(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	sessionBead := createPhase2APISessionBead(t, state.cityBeadStore)
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := newPostRequest(cityURL(state, "/beads"), bytes.NewBufferString(`{"rig":"myrig","title":"Task","assignee":"worker"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("create alias status = %d, want %d; body: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	items, err := state.stores["myrig"].List(beads.ListQuery{AllowScan: true})
	if err != nil {
		t.Fatalf("List(): %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("created %d beads, want 1", len(items))
	}
	if items[0].Assignee != sessionBead.Metadata["alias"] {
		t.Fatalf("created assignee = %q, want canonical alias %q", items[0].Assignee, sessionBead.Metadata["alias"])
	}
}

func TestPhase2BeadAssignFallsBackToBeadIDWhenSessionHasNoName(t *testing.T) {
	state := newFakeState(t)
	state.cityBeadStore = beads.NewMemStore()
	store := state.stores["myrig"]
	_, _ = store.Create(beads.Bead{Title: "ID offset"})
	work, _ := store.Create(beads.Bead{Title: "Task"})
	// A repairable/crash-migrated session bead can carry no session_name, alias,
	// or configured_named_identity; the normalized assignee must fall back to the
	// bead ID so the assignment is never silently cleared.
	sessionBead, _ := state.cityBeadStore.Create(beads.Bead{
		Title:    "Nameless session",
		Type:     session.BeadType,
		Labels:   []string{session.LabelSession},
		Metadata: map[string]string{"state": "active"},
	})
	srv := New(state)
	h := newTestCityHandlerWith(t, state, srv)

	req := newPostRequest(cityURL(state, "/bead/"+work.ID+"/assign"), bytes.NewBufferString(`{"assignee":"`+sessionBead.ID+`"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("assign nameless session status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	got, _ := store.Get(work.ID)
	if got.Assignee != sessionBead.ID {
		t.Fatalf("assignee = %q, want bead-ID fallback %q", got.Assignee, sessionBead.ID)
	}
}

func createPhase2APISessionBead(t *testing.T, store beads.Store) beads.Bead {
	t.Helper()
	b, err := store.Create(beads.Bead{
		Title:  "Worker session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name": "test-city--worker",
			"alias":        "worker",
			"template":     "myrig/worker",
			"state":        "active",
		},
	})
	if err != nil {
		t.Fatalf("Create(session): %v", err)
	}
	return b
}

func TestBeadDelete(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	b, _ := store.Create(beads.Bead{Title: "To delete"})
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("DELETE", cityURL(state, "/bead/")+b.ID, nil)
	req.Header.Set("X-GC-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want %d, body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	// Verify closed (soft delete).
	got, _ := store.Get(b.ID)
	if got.Status != "closed" {
		t.Errorf("Status = %q, want %q", got.Status, "closed")
	}
}

func TestBeadDeleteNotFound(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("DELETE", cityURL(state, "/bead/nonexistent"), nil)
	req.Header.Set("X-GC-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestBeadCreateValidation(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	// Missing title.
	req := newPostRequest(cityURL(state, "/beads"), bytes.NewBufferString(`{"rig":"myrig"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}
}

func TestBeadUpdateParentOpenAPISchemaAllowsNull(t *testing.T) {
	data, err := os.ReadFile("openapi.json")
	if err != nil {
		t.Fatalf("read openapi.json: %v", err)
	}
	var spec map[string]any
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatalf("parse openapi.json: %v", err)
	}
	components, ok := spec["components"].(map[string]any)
	if !ok {
		t.Fatal("openapi components missing")
	}
	schemas, ok := components["schemas"].(map[string]any)
	if !ok {
		t.Fatal("openapi schemas missing")
	}
	beadUpdate, ok := schemas["BeadUpdateBody"].(map[string]any)
	if !ok {
		t.Fatal("BeadUpdateBody schema missing")
	}
	properties, ok := beadUpdate["properties"].(map[string]any)
	if !ok {
		t.Fatal("BeadUpdateBody properties missing")
	}
	parent, ok := properties["parent"].(map[string]any)
	if !ok {
		t.Fatal("BeadUpdateBody parent property missing")
	}
	typeValues, ok := parent["type"].([]any)
	if !ok {
		t.Fatalf("parent type = %#v, want [\"string\", \"null\"]", parent["type"])
	}
	seen := map[string]bool{}
	for _, value := range typeValues {
		if s, ok := value.(string); ok {
			seen[s] = true
		}
	}
	if !seen["string"] || !seen["null"] {
		t.Fatalf("parent type = %#v, want string and null", parent["type"])
	}
}

// GET /packs lists the import-binding namespace (the same scope add/remove
// operate on), via the packListImports seam, so the list shape matches the
// forge-web {name, source, version} contract.
func TestPackList(t *testing.T) {
	orig := packListImports
	packListImports = func(_ fsys.FS, _ string) (map[string]config.Import, error) {
		return map[string]config.Import{
			"gastown": {Source: "https://github.com/example/gastown-pack", Version: "^1.0.0"},
			"local":   {Source: "../packs/local"},
		}, nil
	}
	defer func() { packListImports = orig }()

	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/packs"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct {
		Packs []packResponse `json:"packs"`
	}
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if len(resp.Packs) != 2 {
		t.Fatalf("packs count = %d, want 2: %#v", len(resp.Packs), resp.Packs)
	}
	// Bindings are returned sorted by name.
	if resp.Packs[0].Name != "gastown" {
		t.Errorf("Packs[0].Name = %q, want gastown", resp.Packs[0].Name)
	}
	if resp.Packs[0].Source != "https://github.com/example/gastown-pack" {
		t.Errorf("Packs[0].Source = %q", resp.Packs[0].Source)
	}
	if resp.Packs[0].Version != "^1.0.0" {
		t.Errorf("Packs[0].Version = %q, want ^1.0.0", resp.Packs[0].Version)
	}
	if resp.Packs[1].Name != "local" || resp.Packs[1].Version != "" {
		t.Errorf("Packs[1] = %#v, want local with empty version", resp.Packs[1])
	}
}

func TestPackListEmpty(t *testing.T) {
	orig := packListImports
	packListImports = func(_ fsys.FS, _ string) (map[string]config.Import, error) {
		return map[string]config.Import{}, nil
	}
	defer func() { packListImports = orig }()

	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/packs"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct {
		Packs []packResponse `json:"packs"`
	}
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if len(resp.Packs) != 0 {
		t.Errorf("packs count = %d, want 0", len(resp.Packs))
	}
}

// TestPackListAddRemoveShareNamespace is the regression for the red-team
// MUST-FIX: a binding surfaced by add must be listable by GET and removable by
// DELETE {name}. All three handlers are stubbed at the importsvc seam, and the
// stub's in-memory binding store is the single namespace they share.
func TestPackListAddRemoveShareNamespace(t *testing.T) {
	bindings := map[string]config.Import{}

	origList, origAdd, origRemove := packListImports, packAddImport, packRemoveImport
	packListImports = func(_ fsys.FS, _ string) (map[string]config.Import, error) {
		out := make(map[string]config.Import, len(bindings))
		for k, v := range bindings {
			out[k] = v
		}
		return out, nil
	}
	packAddImport = func(_ fsys.FS, _, source, name, version string) (*importsvc.AddResult, error) {
		if name == "" {
			name = "review"
		}
		bindings[name] = config.Import{Source: source, Version: version}
		return &importsvc.AddResult{Name: name, Source: source, Version: version, GitBacked: true}, nil
	}
	packRemoveImport = func(_ fsys.FS, _, name string) (*importsvc.RemoveResult, error) {
		if _, ok := bindings[name]; !ok {
			return nil, importsvc.ErrNotFound
		}
		delete(bindings, name)
		return &importsvc.RemoveResult{Name: name}, nil
	}
	defer func() {
		packListImports, packAddImport, packRemoveImport = origList, origAdd, origRemove
	}()

	state := newFakeMutatorState(t)
	h := newTestCityHandler(t, state)

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, cityURL(state, path), rdr)
		req.Header.Set("X-GC-Request", "true")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// POST a pack -> it must appear in the GET listing by the same binding name.
	if rec := doReq("POST", "/packs", `{"source":"https://github.com/org/repo/tree/main/packs/review"}`); rec.Code != http.StatusCreated {
		t.Fatalf("POST status = %d, want 201; body = %s", rec.Code, rec.Body.String())
	}
	rec := doReq("GET", "/packs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", rec.Code)
	}
	var resp struct {
		Packs []packResponse `json:"packs"`
	}
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if len(resp.Packs) != 1 || resp.Packs[0].Name != "review" {
		t.Fatalf("GET after POST = %#v, want one binding named review", resp.Packs)
	}

	// DELETE by that listed name -> the GET listing is empty again.
	if rec := doReq("DELETE", "/packs/review", ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	rec = doReq("GET", "/packs", "")
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if len(resp.Packs) != 0 {
		t.Fatalf("GET after DELETE = %#v, want empty", resp.Packs)
	}
}

func TestBeadPrefixAPI(t *testing.T) {
	tests := []struct {
		id   string
		want string
	}{
		{"ga-5b8i", "ga"},
		{"pieces-annotator-x8o", "pieces-annotator"},
		{"pieces-cli-5b8i", "pieces-cli"},
		{"ga-123", "ga"},
		{"", ""},
		{"nohyphen", ""},
	}
	for _, tt := range tests {
		got := beadPrefix(tt.id)
		if got != tt.want {
			t.Errorf("beadPrefix(%q) = %q, want %q", tt.id, got, tt.want)
		}
	}
}

// writeAlphaRoutes replaces the alpha rig's routes.jsonl that
// configureBeadRouteState wrote with the given lines.
func writeAlphaRoutes(t *testing.T, state *fakeState, lines ...string) {
	t.Helper()
	alphaPath := filepath.Join(state.cityPath, "rigs", "alpha")
	if err := os.WriteFile(filepath.Join(alphaPath, ".beads", "routes.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(routes.jsonl): %v", err)
	}
}

// TestResolveRefByPrefixAcceptsBdSpelledRoutes pins that the routes gc writes
// in bd's spelling ("ga-") resolve the bare prefixes the API looks up.
func TestResolveRefByPrefixAcceptsBdSpelledRoutes(t *testing.T) {
	state, alphaStore, betaStore := configureBeadRouteState(t)
	writeAlphaRoutes(t, state, `{"prefix":"ga-","path":"."}`, `{"prefix":"gb-","path":"../beta"}`)
	s := New(state)

	loaded := loadedWorkLegs(state.Stores())
	if got, ok := s.resolveRefByPrefix("ga", loaded); !ok || got != storeref.RigRef("alpha") {
		t.Errorf("resolveRefByPrefix(ga) = %q, %t, want the alpha rig (store %p)", got, ok, alphaStore)
	}
	if got, ok := s.resolveRefByPrefix("gb", loaded); !ok || got != storeref.RigRef("beta") {
		t.Errorf("resolveRefByPrefix(gb) = %q, %t, want the beta rig (store %p)", got, ok, betaStore)
	}
}

// TestResolveRefByPrefixKeepsLegacyBareRoutes pins that a routes.jsonl older
// gc wrote with bare prefixes ("ga") resolves exactly as before.
func TestResolveRefByPrefixKeepsLegacyBareRoutes(t *testing.T) {
	state, alphaStore, betaStore := configureBeadRouteState(t)
	writeAlphaRoutes(t, state, `{"prefix":"ga","path":"."}`, `{"prefix":"gb","path":"../beta"}`)
	s := New(state)

	loaded := loadedWorkLegs(state.Stores())
	if got, ok := s.resolveRefByPrefix("ga", loaded); !ok || got != storeref.RigRef("alpha") {
		t.Errorf("resolveRefByPrefix(ga) = %q, %t, want the alpha rig (store %p)", got, ok, alphaStore)
	}
	if got, ok := s.resolveRefByPrefix("gb", loaded); !ok || got != storeref.RigRef("beta") {
		t.Errorf("resolveRefByPrefix(gb) = %q, %t, want the beta rig (store %p)", got, ok, betaStore)
	}
}

func TestResolveRoutePrefixTrailingHyphenEdges(t *testing.T) {
	rigPath := t.TempDir()
	absTarget := filepath.Join(t.TempDir(), "elsewhere")
	for _, tc := range []struct {
		name     string
		routes   []string // nil means no routes.jsonl
		prefix   string
		wantPath string
		wantOK   bool
	}{
		{"bd entry, bare query", []string{`{"prefix":"ga-","path":"."}`}, "ga", rigPath, true},
		{"bd entry, bd query", []string{`{"prefix":"ga-","path":"."}`}, "ga-", rigPath, true},
		{"bare entry, bare query", []string{`{"prefix":"ga","path":"."}`}, "ga", rigPath, true},
		{"bare entry, bd query", []string{`{"prefix":"ga","path":"."}`}, "ga-", rigPath, true},
		{"hand-edited double hyphen", []string{`{"prefix":"ga--","path":"."}`}, "ga", rigPath, true},
		{"longer prefix does not match", []string{`{"prefix":"gab-","path":"."}`}, "ga", "", false},
		{"empty query never matches", []string{`{"prefix":"","path":"."}`, `{"prefix":"-","path":"."}`}, "", "", false},
		{"hyphen query never matches", []string{`{"prefix":"","path":"."}`, `{"prefix":"-","path":"."}`}, "-", "", false},
		{"first matching line wins", []string{`{"prefix":"ga","path":"a"}`, `{"prefix":"ga-","path":"b"}`}, "ga", filepath.Join(rigPath, "a"), true},
		{"relative path joins rigPath", []string{`{"prefix":"gb-","path":"../beta"}`}, "gb", filepath.Join(rigPath, "../beta"), true},
		{"absolute path kept", []string{`{"prefix":"gz-","path":"` + absTarget + `"}`}, "gz", absTarget, true},
		{"missing file", nil, "ga", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beadsDir := filepath.Join(rigPath, ".beads")
			routesPath := filepath.Join(beadsDir, "routes.jsonl")
			if err := os.RemoveAll(beadsDir); err != nil {
				t.Fatal(err)
			}
			if tc.routes != nil {
				if err := os.MkdirAll(beadsDir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(routesPath, []byte(strings.Join(tc.routes, "\n")+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, ok := resolveRoutePrefix(rigPath, tc.prefix)
			if ok != tc.wantOK || got != tc.wantPath {
				t.Fatalf("resolveRoutePrefix(%q) = (%q, %v), want (%q, %v)", tc.prefix, got, ok, tc.wantPath, tc.wantOK)
			}
		})
	}
}
