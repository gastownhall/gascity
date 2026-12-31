package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// listResponse decodes the envelope of a list response body (ListBody's
// JSON fields) for a test that reads its items generically.
type listResponse struct {
	Items         any      `json:"items"`
	Total         int      `json:"total"`
	NextCursor    string   `json:"next_cursor,omitempty"`
	Partial       bool     `json:"partial,omitempty"`
	PartialErrors []string `json:"partial_errors,omitempty"`
}

// newTestActiveWorkLookup is a list response's active-work lookup for a test
// that resolves rows directly.
func newTestActiveWorkLookup(t testing.TB) *activeWorkLookup {
	t.Helper()
	return newActiveWorkLookup(context.Background())
}

// isActiveWorkSetQuery reports whether query is a list response's one read of
// a store's in_progress work (activeWorkSetQuery), which its rows share in
// place of one assignee-scoped read each.
func isActiveWorkSetQuery(query beads.ListQuery) bool {
	return query.Status == activeWorkSetQuery.Status &&
		query.Sort == activeWorkSetQuery.Sort &&
		query.Assignee == "" && len(query.Assignees) == 0 &&
		query.Limit == 0 && !query.Live && query.Type == "" && query.Label == ""
}

// disableActiveWorkBackoff turns off the backoff of failed live active-work
// reads for a test that reads a store again as soon as it recovers.
func disableActiveWorkBackoff(t testing.TB) {
	t.Helper()
	old := activeWorkBackoffBase
	activeWorkBackoffBase = 0
	t.Cleanup(func() { activeWorkBackoffBase = old })
}

// newTestCityHandler returns an http.Handler that wraps a single State
// in a SupervisorMux, using the State's CityName() as the registered
// city name so test assertions against that name keep working.
// Tests that want to drive a per-city-scoped endpoint do:
//
//	h := newTestCityHandler(t, fs)
//	req := httptest.NewRequest("GET", cityURL(fs, "/config"), nil)
//	h.ServeHTTP(w, req)
//
// Accepts any api.State so tests can pass either *fakeState or
// *fakeMutatorState. For scenarios that need multiple cities or
// non-default naming, use newTestSupervisorMux directly.
func newTestCityHandler(t *testing.T, state State) http.Handler {
	t.Helper()
	return wrapTestSupervisorMiddleware(NewSupervisorMux(&stateCityResolver{state: state}, nil, false, "test", "", time.Now()))
}

// newTestCityHandlerReadOnly is newTestCityHandler but with readOnly=true.
func newTestCityHandlerReadOnly(t *testing.T, state State) http.Handler {
	t.Helper()
	return wrapTestSupervisorMiddleware(NewSupervisorMux(&stateCityResolver{state: state}, nil, true, "test", "", time.Now()))
}

// wrapTestSupervisorMiddleware applies the same middleware the supervisor's
// production Handler() does.
func wrapTestSupervisorMiddleware(sm *SupervisorMux) http.Handler {
	// httptest.NewRequest with a relative target uses example.com as Host.
	// Permit that synthetic host here so production Host allowlisting stays
	// enabled without forcing every handler test to set req.Host manually.
	sm.WithAllowedHosts([]string{"example.com"})
	return sm.Handler()
}

// stateCityResolver is a CityResolver backed by a single State. Used by
// newTestCityHandler / newTestCityHandlerReadOnly to adapt any State
// (fakeState, fakeMutatorState, etc.) into the CityResolver interface.
type stateCityResolver struct {
	state State
}

func (r *stateCityResolver) ListCities() []CityInfo {
	return []CityInfo{{
		Name:    r.state.CityName(),
		Path:    r.state.CityPath(),
		Running: true,
	}}
}

func (r *stateCityResolver) CityState(name string) State {
	if name == r.state.CityName() {
		return r.state
	}
	return nil
}

// cityURL prefixes path with "/v0/city/<state.CityName()>/" so tests
// can write URLs relative to a city's Huma API surface. Leading slash
// on path is required.
func cityURL(state State, path string) string {
	return "/v0/city/" + state.CityName() + path
}

// newTestCityHandlerWith wraps a caller-provided *Server in a single-city
// supervisor so tests that inject per-Server test fields (LookPathFunc,
// SlingRunnerFunc, sessionLogSearchPaths) can exercise their handler
// via HTTP. Pre-seeds the supervisor's per-city cache with the caller's
// Server so handler dispatch runs against that exact instance.
func newTestCityHandlerWith(t *testing.T, state State, srv *Server) http.Handler {
	t.Helper()
	sm := NewSupervisorMux(&stateCityResolver{state: state}, nil, false, "test", "", time.Now())
	sm.cacheMu.Lock()
	sm.cache[state.CityName()] = cachedCityServer{state: state, srv: srv}
	sm.cacheMu.Unlock()
	return wrapTestSupervisorMiddleware(sm)
}
