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
