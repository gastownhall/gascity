package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// TestSlingDispatchHoldHTTPWarnings: a held bead plain-routed over HTTP is
// still routed, and the response's "warnings" carry sling's hold warning
// (SlingResult.BeadWarnings), so an API caller sees what gc sling prints.
func TestSlingDispatchHoldHTTPWarnings(t *testing.T) {
	h, state := newSlingTestServer(t)
	store := state.stores["myrig"]
	b, err := store.Create(beads.Bead{Title: "held task", Type: "task", Labels: []string{beadmeta.HoldMayorLabel}})
	if err != nil {
		t.Fatal(err)
	}

	body := `{"target":"myrig/worker","bead":"` + b.ID + `"}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/sling"), strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Status   string   `json:"status"`
		Warnings []string `json:"warnings"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Status != "slung" {
		t.Fatalf("status = %q, want slung", resp.Status)
	}
	found := false
	for _, w := range resp.Warnings {
		if strings.Contains(w, b.ID) && strings.Contains(w, beadmeta.HoldMayorLabel) {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %q, want one naming the %s hold on %s", resp.Warnings, beadmeta.HoldMayorLabel, b.ID)
	}
	updated, err := store.Get(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := updated.Metadata[beadmeta.RoutedToMetadataKey]; got != "myrig/worker" {
		t.Fatalf("gc.routed_to = %q, want myrig/worker (plain route proceeds)", got)
	}
}

// TestSlingDispatchHoldHTTP: a non-forced formula launch over a held bead
// through POST /sling is refused 409 conflict-wrong-state, the detail naming
// the held input and its hold, and leaves no launch artifacts: no new bead
// (molecule, wisp or workflow root) and the held bead untouched.
func TestSlingDispatchHoldHTTP(t *testing.T) {
	h, state := newSlingTestServer(t)
	formulaDir := t.TempDir()
	state.cfg.FormulaLayers.City = []string{formulaDir}
	if err := os.WriteFile(filepath.Join(formulaDir, "hold-work.toml"), []byte(
		"formula = \"hold-work\"\nversion = 1\n\n[[steps]]\nid = \"work\"\ntitle = \"Work\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := state.stores["myrig"]
	b, err := store.Create(beads.Bead{Title: "held task", Type: "task", Labels: []string{beadmeta.HoldExternalLabel}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() []beads.Bead {
		t.Helper()
		all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, Sort: beads.SortCreatedAsc})
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	before := snapshot()

	body := `{"target":"myrig/worker","formula":"hold-work","attached_bead_id":"` + b.ID + `"}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/sling"), strings.NewReader(body)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body = %s", rec.Code, rec.Body.String())
	}
	var problem struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&problem); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if problem.Code != "conflict-wrong-state" {
		t.Fatalf("code = %q, want conflict-wrong-state", problem.Code)
	}
	for _, want := range []string{b.ID, beadmeta.HoldExternalLabel, "--force"} {
		if !strings.Contains(problem.Detail, want) {
			t.Errorf("detail %q does not name %q", problem.Detail, want)
		}
	}
	if after := snapshot(); !reflect.DeepEqual(after, before) {
		t.Fatalf("refused launch wrote to the store:\n before %+v\n after  %+v", before, after)
	}
}

// TestSlingDispatchHoldHTTPUnresolvedMember: a graph.v2 launch over a convoy
// that tracks a member no store resolves is refused 409 conflict-wrong-state,
// the detail naming the convoy and the member: the convoy's data needs
// repair, which is the caller's to do, so it is not answered 500 as a store
// fault. Nothing is written.
func TestSlingDispatchHoldHTTPUnresolvedMember(t *testing.T) {
	// A graph.v2 formula compiles only under the daemon.formula_v2 rollout
	// gate. The server takes the gate from its city config when New builds it
	// (syncFeatureFlags), so the gate is set before New: a config change after
	// that does not reach the formula compiler.
	state := newFakeMutatorState(t)
	state.cfg.Rigs[0].Prefix = "gc" // match MemStore's auto-generated prefix
	state.cfg.Daemon.FormulaV2 = boolPtr(true)
	srv := New(state)
	srv.SlingRunnerFunc = func(_ string, _ string, _ map[string]string) (string, error) {
		return "", nil // no-op runner
	}
	h := newTestCityHandlerWith(t, state, srv)
	formulaDir := t.TempDir()
	state.cfg.FormulaLayers.City = []string{formulaDir}
	if err := os.WriteFile(filepath.Join(formulaDir, "hold-graph.formula.toml"), []byte(
		"formula = \"hold-graph\"\nversion = 2\ncontract = \"graph.v2\"\n\n[[steps]]\nid = \"step\"\ntitle = \"Do {{convoy_id}}\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := state.stores["myrig"]
	convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DepAdd(convoy.ID, "myrig-gone", "tracks"); err != nil {
		t.Fatal(err)
	}
	before, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, Sort: beads.SortCreatedAsc})
	if err != nil {
		t.Fatal(err)
	}

	body := `{"target":"myrig/worker","formula":"hold-graph","attached_bead_id":"` + convoy.ID + `"}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/sling"), strings.NewReader(body)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body = %s", rec.Code, rec.Body.String())
	}
	var problem struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&problem); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if problem.Code != "conflict-wrong-state" {
		t.Fatalf("code = %q, want conflict-wrong-state", problem.Code)
	}
	for _, want := range []string{convoy.ID, "myrig-gone"} {
		if !strings.Contains(problem.Detail, want) {
			t.Errorf("detail %q does not name %q", problem.Detail, want)
		}
	}
	after, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, Sort: beads.SortCreatedAsc})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("refused launch wrote to the store:\n before %+v\n after  %+v", before, after)
	}
}

// TestSlingDispatchHoldHTTPBatchHeldChild: a v1 formula batch over HTTP that
// skips a held child reports it typed: the child's outcome is skipped with
// its canonical hold, and batch.held counts it apart from batch.idempotent,
// so a client tells a parked child from an already-routed one without
// reading warnings. Its unheld sibling is routed.
func TestSlingDispatchHoldHTTPBatchHeldChild(t *testing.T) {
	h, state := newSlingTestServer(t)
	formulaDir := t.TempDir()
	state.cfg.FormulaLayers.City = []string{formulaDir}
	if err := os.WriteFile(filepath.Join(formulaDir, "hold-work.toml"), []byte(
		"formula = \"hold-work\"\nversion = 1\n\n[[steps]]\nid = \"work\"\ntitle = \"Work\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := state.stores["myrig"]
	convoy, err := store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	held, err := store.Create(beads.Bead{Title: "held", Type: "task", ParentID: convoy.ID, Labels: []string{"Hold:Mayor"}})
	if err != nil {
		t.Fatal(err)
	}
	free, err := store.Create(beads.Bead{Title: "free", Type: "task", ParentID: convoy.ID})
	if err != nil {
		t.Fatal(err)
	}

	body := `{"target":"myrig/worker","formula":"hold-work","attached_bead_id":"` + convoy.ID + `"}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/sling"), strings.NewReader(body)))
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Batch    SlingBatchSummary   `json:"batch"`
		Children []SlingChildOutcome `json:"children"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Batch.Held != 1 || resp.Batch.Idempotent != 0 || resp.Batch.Routed != 1 {
		t.Fatalf("batch = %+v, want held 1, idempotent 0, routed 1", resp.Batch)
	}
	outcomes := map[string]SlingChildOutcome{}
	for _, c := range resp.Children {
		outcomes[c.BeadID] = c
	}
	if c := outcomes[held.ID]; c.Outcome != "skipped" || c.Hold != beadmeta.HoldMayorLabel {
		t.Errorf("held child outcome = %+v, want skipped with hold %s", c, beadmeta.HoldMayorLabel)
	}
	if c := outcomes[free.ID]; c.Outcome != "routed" || c.Hold != "" {
		t.Errorf("unheld child outcome = %+v, want routed without a hold", c)
	}
}
