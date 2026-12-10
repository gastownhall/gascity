package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// perNameLivenessProvider answers the error-aware liveness read per session
// name — a fixed set of names reads an observation failure, every other name
// a nil-error absence — and inherits the Fake's IsRunning, so a started
// session vouches for itself and never reaches the error-aware read.
type perNameLivenessProvider struct {
	*runtime.Fake
	unobservable map[string]bool
}

func (p *perNameLivenessProvider) ObserveLivenessWithError(name string, _ []string) (runtime.Liveness, error) {
	if p.unobservable[name] {
		return runtime.Liveness{}, fmt.Errorf("reading session %s's snapshot: %w", name, runtime.ErrRuntimeUnavailable)
	}
	return runtime.Liveness{}, nil
}

// seedLivenessRow stores one open session bead recorded in the given state
// under the given runtime name, as the fleet's store would.
func seedLivenessRow(t *testing.T, store beads.Store, state session.State, sessName string) string {
	t.Helper()
	b, err := store.Create(beads.Bead{
		Type:   session.BeadType,
		Title:  "liveness row " + sessName,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"state":        string(state),
			"provider":     "test",
			"work_dir":     "/tmp",
			"command":      "echo test",
			"session_name": sessName,
		},
	})
	if err != nil {
		t.Fatalf("Create(%s): %v", sessName, err)
	}
	return b.ID
}

// sessionRowByID decodes a JSON items array into id-keyed row maps.
func sessionRowByID(t *testing.T, items any) map[string]map[string]any {
	t.Helper()
	raw, ok := items.([]any)
	if !ok {
		t.Fatalf("items = %T, want a JSON array", items)
	}
	rows := make(map[string]map[string]any, len(raw))
	for _, item := range raw {
		row, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("item = %T, want a JSON object", item)
		}
		id, _ := row["id"].(string)
		rows[id] = row
	}
	return rows
}

// TestSessionListReportsUnobservedRuntime pins the wire half of the read-path
// liveness classification (#5762): a city serving one session recorded active
// whose runtime cannot be observed, one recorded active whose runtime is
// confirmed absent, one running and one recorded asleep answers list and get
// with liveness unobserved, not_running, running and no key, keeps running's
// current value on every row, and does not flag the listing partial. A
// fail-closed consumer reads liveness, not state or running, to tell an
// observed downgrade from a guessed one.
func TestSessionListReportsUnobservedRuntime(t *testing.T) {
	fs := newSessionFakeState(t)
	sp := &perNameLivenessProvider{Fake: runtime.NewFake(), unobservable: map[string]bool{"gc-lv-unobs": true}}
	fs.sessionProvider = sp
	srv := New(fs)
	h := newTestCityHandlerWith(t, fs, srv)

	if err := sp.Start(context.Background(), "gc-lv-live", runtime.Config{}); err != nil {
		t.Fatalf("start live fake session: %v", err)
	}
	ids := map[string]string{
		"unobserved":  seedLivenessRow(t, fs.cityBeadStore, session.StateActive, "gc-lv-unobs"),
		"not_running": seedLivenessRow(t, fs.cityBeadStore, session.StateActive, "gc-lv-absent"),
		"running":     seedLivenessRow(t, fs.cityBeadStore, session.StateActive, "gc-lv-live"),
		"asleep":      seedLivenessRow(t, fs.cityBeadStore, session.StateAsleep, "gc-lv-dorm"),
	}
	wantLiveness := map[string]string{
		"unobserved":  "unobserved",
		"not_running": "not_running",
		"running":     "running",
	}
	wantRunning := map[string]bool{
		"unobserved":  false,
		"not_running": false,
		"running":     true,
		"asleep":      false,
	}
	assertRow := func(t *testing.T, where, scenario string, row map[string]any) {
		t.Helper()
		got, has := row["liveness"]
		if want, isWant := wantLiveness[scenario]; isWant {
			if !has || got != want {
				t.Errorf("%s %s: liveness = %v (present=%t), want %q", where, scenario, got, has, want)
			}
		} else if has {
			t.Errorf("%s %s: liveness = %v, want no key (not checked, never not_running)", where, scenario, got)
		}
		if run, has := row["running"]; !has || run != wantRunning[scenario] {
			t.Errorf("%s %s: running = %v (present=%t), want %v (unchanged)", where, scenario, run, has, wantRunning[scenario])
		}
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, cityURL(fs, "/sessions"), nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /sessions status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Items   []any `json:"items"`
		Partial bool  `json:"partial"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("decode list body: %v", err)
	}
	if body.Partial {
		t.Error("partial = true, want false: an unobservable runtime is not a partial listing")
	}
	rows := sessionRowByID(t, body.Items)
	if len(rows) != len(ids) {
		t.Fatalf("list rows = %d, want %d", len(rows), len(ids))
	}
	for scenario, id := range ids {
		assertRow(t, "list", scenario, rows[id])
	}

	for scenario, id := range ids {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, cityURL(fs, "/session/"+id), nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET /session/%s status = %d, want 200; body=%s", id, w.Code, w.Body.String())
		}
		var row map[string]any
		if err := json.NewDecoder(w.Body).Decode(&row); err != nil {
			t.Fatalf("decode get body: %v", err)
		}
		assertRow(t, "get", scenario, row)
	}
}
