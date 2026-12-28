//go:build !windows

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSlingForceRefusesABeadIDBdWouldNotRead pins that a forced API sling,
// whose bead_id the store never checks, does not reach a custom sling_query
// with a bead ID bd would read as a flag, a path or a revision.
func TestSlingForceRefusesABeadIDBdWouldNotRead(t *testing.T) {
	for _, id := range []string{"-x", "--x=y", "a/b", "/a", "a@b"} {
		state := newFakeMutatorState(t)
		state.cfg.Rigs[0].Prefix = "gc"
		state.cfg.Agents[0].SlingQuery = "custom-dispatch {}"
		srv := New(state)
		var calls []string
		srv.SlingRunnerFunc = func(_ string, command string, _ map[string]string) (string, error) {
			calls = append(calls, command)
			return "", nil
		}
		h := newTestCityHandlerWith(t, state, srv)

		body, err := json.Marshal(map[string]any{"target": "myrig/worker", "bead": id, "force": true})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newPostRequest(cityURL(state, "/sling"), strings.NewReader(string(body))))

		if rec.Code == http.StatusOK {
			t.Errorf("bead %q: status = 200, want a refusal; body = %s", id, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "bead ID") {
			t.Errorf("bead %q: body = %s, want the bead ID refused", id, rec.Body.String())
		}
		if len(calls) != 0 {
			t.Errorf("bead %q: the sling ran %q", id, calls)
		}
	}
}
