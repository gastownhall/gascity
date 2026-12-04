package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
