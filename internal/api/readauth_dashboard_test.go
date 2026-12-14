package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api/dashboardbff"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citywriteauth"
	"github.com/gastownhall/gascity/internal/events"
)

// recordingCityPaths resolves dashboard city names by exact match, as the
// supervisor's resolver does, and records every name the plane asks for.
type recordingCityPaths struct {
	mu    sync.Mutex
	roots map[string]string
	asked []string
}

func (c *recordingCityPaths) CityPath(name string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = append(c.asked, name)
	root, ok := c.roots[name]
	return root, ok
}

func (c *recordingCityPaths) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = nil
}

func (c *recordingCityPaths) askedFor(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, asked := range c.asked {
		if asked == name {
			return true
		}
	}
	return false
}

// selfRead is one read the plane sent through the supervisor's loopback
// transport, with the status it got back.
type selfRead struct {
	path   string
	status int
	err    error
}

func (s selfRead) String() string {
	if s.err != nil {
		return fmt.Sprintf("%s: %v", s.path, s.err)
	}
	return fmt.Sprintf("%s: %d", s.path, s.status)
}

// recordingSelfReads wraps the loopback transport and records each self-read.
// changed doubles as the wakeup signal for await, so waiting for an off-request
// sampler read needs no polling.
type recordingSelfReads struct {
	next    http.RoundTripper
	mu      sync.Mutex
	reads   []selfRead
	changed chan struct{}
}

func newRecordingSelfReads(next http.RoundTripper) *recordingSelfReads {
	return &recordingSelfReads{next: next, changed: make(chan struct{}, 1)}
}

func (s *recordingSelfReads) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := s.next.RoundTrip(req)
	read := selfRead{path: req.URL.Path, err: err}
	if err == nil {
		read.status = resp.StatusCode
	}
	s.mu.Lock()
	s.reads = append(s.reads, read)
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
	return resp, err
}

func (s *recordingSelfReads) snapshot() []selfRead {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]selfRead(nil), s.reads...)
}

// await returns the first recorded self-read of path, waiting for one if the
// plane has not sent it yet.
func (s *recordingSelfReads) await(t *testing.T, path string) selfRead {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for {
		for _, read := range s.snapshot() {
			if read.path == path {
				return read
			}
		}
		select {
		case <-s.changed:
		case <-deadline.C:
			t.Fatalf("no self-read of %s; saw %v", path, s.snapshot())
		}
	}
}

// dashboardReadRig is the supervisor chain with the real dashboard plane
// mounted as the supervisor wires it: two registered cities, the plane's
// self-reads sent through the supervisor's loopback transport, and city "acme"
// holding one run in its event log. Requests are served in-process.
type dashboardReadRig struct {
	handler   http.Handler
	priv      ed25519.PrivateKey
	now       time.Time
	cities    *recordingCityPaths
	selfReads *recordingSelfReads
	acmeRoot  string
	otherRoot string
	grants    int
}

func newDashboardReadRig(t *testing.T, readAuth bool) *dashboardReadRig {
	t.Helper()
	acme := newFakeState(t)
	acme.cityName = "acme"
	other := newFakeState(t)
	other.cityName = "other"
	writeDashboardRunLog(t, acme.CityPath())

	now := time.Now()
	pub, priv := mustKeypair(t)
	sm := newTestSupervisorMux(t, map[string]*fakeState{"acme": acme, "other": other}).WithAnyHostAllowed()
	if readAuth {
		sm.WithReadAuth(newTestReadVerifier(t, pub, now))
	}
	cities := &recordingCityPaths{roots: map[string]string{
		"acme":  acme.CityPath(),
		"other": other.CityPath(),
	}}
	selfReads := newRecordingSelfReads(sm.LoopbackTransport())
	plane := dashboardbff.New(dashboardbff.Deps{
		Resolver:          cities,
		SupervisorBaseURL: "http://supervisor.local",
		SelfReadTransport: selfReads,
	})
	ctx, cancel := context.WithCancel(context.Background())
	plane.Start(ctx)
	t.Cleanup(func() {
		cancel()
		plane.Stop()
	})
	sm.WithAPIPlane(plane.Handler())
	return &dashboardReadRig{
		handler:   sm.Handler(),
		priv:      priv,
		now:       now,
		cities:    cities,
		selfReads: selfReads,
		acmeRoot:  acme.CityPath(),
		otherRoot: other.CityPath(),
	}
}

// writeDashboardRunLog writes one graph.v2 run, run1 with a single step, to the
// city's event log, where the plane's run views read it.
func writeDashboardRunLog(t *testing.T, cityRoot string) {
	t.Helper()
	at := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	created := []beads.Bead{
		{
			ID: "run1", Title: "mol-demo-v2", Status: "open", Type: "molecule", Ref: "mol-demo-v2",
			CreatedAt: at, UpdatedAt: at,
			Metadata: map[string]string{
				"gc.formula_contract": "graph.v2", "gc.kind": "run", "gc.formula": "mol-demo-v2",
				"gc.run_target": "rig:demo", "gc.root_store_ref": "rig:demo",
				"gc.scope_kind": "rig", "gc.scope_ref": "demo",
			},
		},
		{
			ID: "run1.1", Title: "preflight", Status: "in_progress", Type: "task", ParentID: "run1",
			Ref: "mol-demo-v2.preflight", CreatedAt: at, UpdatedAt: at,
			Metadata: map[string]string{
				"gc.kind": "step", "gc.root_bead_id": "run1", "gc.step_id": "preflight", "gc.scope_ref": "demo",
			},
		},
	}
	var log strings.Builder
	for i, bead := range created {
		payload, err := json.Marshal(struct {
			Bead beads.Bead `json:"bead"`
		}{bead})
		if err != nil {
			t.Fatalf("marshal bead: %v", err)
		}
		line, err := json.Marshal(events.Event{Seq: uint64(i + 1), Type: events.BeadCreated, Payload: payload})
		if err != nil {
			t.Fatalf("marshal event: %v", err)
		}
		log.Write(line)
		log.WriteByte('\n')
	}
	path := filepath.Join(cityRoot, ".gc", "events.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(log.String()), 0o644); err != nil {
		t.Fatalf("write event log: %v", err)
	}
}

// grantFor mints a fresh single-use read grant for city, bound to method and to
// target's path and query as the gate reads them.
func (r *dashboardReadRig) grantFor(t *testing.T, city, method, target string) string {
	t.Helper()
	u, err := url.ParseRequestURI(target)
	if err != nil {
		t.Fatalf("parse %q: %v", target, err)
	}
	return r.mint(t, readGrant(r.now, city, method, u.Path, u.RawQuery, r.nextJTI()))
}

func (r *dashboardReadRig) mint(t *testing.T, g citywriteauth.Grant) string {
	t.Helper()
	return mintToken(t, r.priv, g)
}

func (r *dashboardReadRig) nextJTI() string {
	r.grants++
	return fmt.Sprintf("dash-%d", r.grants)
}

// serve sends one request through the supervisor chain with target exactly as
// written (escapes, dot segments and doubled slashes included), and grant as
// X-GC-City-Read when set. The deadline ends a stream the gate wrongly admits,
// so such a test fails instead of hanging.
func (r *dashboardReadRig) serve(t *testing.T, method, target, grant string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req := httptest.NewRequest(method, target, nil).WithContext(ctx)
	if grant != "" {
		req.Header.Set(readAuthHeader, grant)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	return rec
}

// read sends a GET of target with a fresh grant for city "acme", as a
// grant-minting front does for each request it forwards.
func (r *dashboardReadRig) read(t *testing.T, target string) *httptest.ResponseRecorder {
	t.Helper()
	return r.serve(t, http.MethodGet, target, r.grantFor(t, "acme", http.MethodGet, target))
}

const dashboardRunStream = "/api/city/acme/runs/run1/detail/stream"

// firstDetailFrame opens the run-detail stream in-process with grant and
// returns the id of its first detail frame.
func (r *dashboardReadRig) firstDetailFrame(t *testing.T, grant, lastEventID string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, dashboardRunStream, nil).WithContext(ctx)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set(readAuthHeader, grant)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	rec := newStreamRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.handler.ServeHTTP(rec, req)
	}()

	id, event, ok := firstSSEFrame(rec.body())
	for !ok && ctx.Err() == nil {
		select {
		case <-rec.flushed:
		case <-done:
			cancel()
		case <-ctx.Done():
		}
		id, event, ok = firstSSEFrame(rec.body())
	}
	cancel()
	<-done

	if code := rec.code(); code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: status %d, type %q, body %s", code, rec.Header().Get("Content-Type"), rec.body())
	}
	if !ok || event != "detail" {
		t.Fatalf("stream sent no detail frame (first event %q): %s", event, rec.body())
	}
	return id
}

// firstSSEFrame returns the id and event name of the first complete SSE frame
// in body.
func firstSSEFrame(body string) (id, event string, ok bool) {
	frame, _, complete := strings.Cut(body, "\n\n")
	if !complete {
		return "", "", false
	}
	for _, line := range strings.Split(frame, "\n") {
		if v, found := strings.CutPrefix(line, "id:"); found {
			id = strings.TrimSpace(v)
		}
		if v, found := strings.CutPrefix(line, "event:"); found {
			event = strings.TrimSpace(v)
		}
	}
	return id, event, true
}

// With read-auth installed, the dashboard plane's per-city routes take the same
// grant as /v0/city reads: no grant is 401 before the plane runs, a grant for
// another city or a replayed grant is 403, and a valid grant reads the city's
// real dashboard config.
func TestSupervisorMux_ReadAuthGatesDashboardCityReads(t *testing.T) {
	r := newDashboardReadRig(t, true)
	const configPath = "/api/city/acme/config"

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, configPath},
		{http.MethodHead, configPath},
		{http.MethodGet, "/api/city/acme/supervisor-status"},
		{http.MethodGet, "/api/city/acme/dolt-noms/trend"},
		{http.MethodGet, "/api/city/acme/rig-store-health"},
		{http.MethodGet, "/api/city/acme/runs/summary"},
		{http.MethodGet, "/api/city/acme/runs/run1/detail"},
		{http.MethodGet, dashboardRunStream},
	} {
		t.Run("no grant "+tc.method+" "+tc.path, func(t *testing.T) {
			r.cities.reset()
			rec := r.serve(t, tc.method, tc.path, "")
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401 (body: %s)", rec.Code, rec.Body)
			}
			if strings.Contains(rec.Body.String(), r.acmeRoot) || r.cities.askedFor("acme") {
				t.Fatalf("rejected read reached the plane: %s", rec.Body)
			}
		})
	}

	t.Run("grant for another city", func(t *testing.T) {
		grant := r.grantFor(t, "other", http.MethodGet, configPath)
		if rec := r.serve(t, http.MethodGet, configPath, grant); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body: %s)", rec.Code, rec.Body)
		}
	})

	t.Run("valid grant reads the config once", func(t *testing.T) {
		grant := r.grantFor(t, "acme", http.MethodGet, configPath)
		rec := r.serve(t, http.MethodGet, configPath, grant)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"cityRoot":"`+r.acmeRoot+`"`) {
			t.Fatalf("status = %d, want 200 with the city's config (body: %s)", rec.Code, rec.Body)
		}
		if rec := r.serve(t, http.MethodGet, configPath, grant); rec.Code != http.StatusForbidden {
			t.Fatalf("replayed grant: status = %d, want 403 (body: %s)", rec.Code, rec.Body)
		}
	})

	t.Run("host-level route stays outside the gate", func(t *testing.T) {
		if rec := r.serve(t, http.MethodGet, "/api/health", ""); rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body)
		}
	})
}

// With no read-auth key, the dashboard plane's per-city routes serve as before,
// and a stray X-GC-City-Read header is ignored.
func TestSupervisorMux_NoReadAuthServesDashboardCityReads(t *testing.T) {
	r := newDashboardReadRig(t, false)
	for _, grant := range []string{"", "not-a-grant"} {
		rec := r.serve(t, http.MethodGet, "/api/city/acme/config", grant)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"cityRoot":"`+r.acmeRoot+`"`) {
			t.Fatalf("grant %q: status = %d, want 200 with the city's config (body: %s)", grant, rec.Code, rec.Body)
		}
	}
}

// The gate reads the city from the decoded path while the router matches the
// escaped one. A caller who can get grants only for "acme", minted for exactly
// the path it sends, must never make the plane look up or serve "other",
// whatever the path's escapes, dot segments or doubled slashes. A redirect to a
// clean path is checked again on arrival, where the spent grant fails.
func TestSupervisorMux_ReadAuthDashboardPathsStayInGrantedCity(t *testing.T) {
	r := newDashboardReadRig(t, true)
	for _, tc := range []struct {
		target string
		want   int
	}{
		{"/api/city/acme/config", http.StatusOK},
		{"/api/city/%61cme/config", http.StatusOK},
		{"http://supervisor.local/api/city/acme/config", http.StatusOK},
		{"/api/city/other/config", http.StatusUnauthorized},
		{"/api/city/acme/../other/config", http.StatusTemporaryRedirect},
		{"/api/city/acme/./config", http.StatusTemporaryRedirect},
		{"/api/city/acme/../../api/city/other/config", http.StatusTemporaryRedirect},
		{"/api//city/other/config", http.StatusTemporaryRedirect},
		{"/api/city//other/config", http.StatusTemporaryRedirect},
		{"/api/city/acme%2F..%2Fother/config", http.StatusNotFound},
		{"/api/city/acme%2fother/config", http.StatusNotFound},
		{"/api/city/acme/%2e%2e/other/config", http.StatusNotFound},
		{"/api/city/%2e%2e/other/config", http.StatusUnauthorized},
		{"/api/city/other%2F..%2Facme/config", http.StatusUnauthorized},
		{"/api/city/%2Fother/config", http.StatusNotFound},
		{"/api/city/%2Fother/supervisor-status", http.StatusNotFound},
		{"/api/city/%2Fother/runs/summary", http.StatusNotFound},
		{"/api/city/%2Fother/runs/run1/detail", http.StatusNotFound},
		{"/api/city/%2Fother/runs/run1/detail/stream", http.StatusNotFound},
		{"/api/city/acme%2Fother/runs/summary", http.StatusNotFound},
		{"/api/city/acme/runs/..%2F..%2Fother/detail", http.StatusServiceUnavailable}, // a run id inside acme
		{"/api/city/acme/config/", http.StatusNotFound},
		{"/api/city/acme/", http.StatusNotFound},
		{"/api/city/other;x/config", http.StatusUnauthorized},
		{"/API/city/other/config", http.StatusNotFound},
	} {
		t.Run(tc.target, func(t *testing.T) {
			u, err := url.ParseRequestURI(tc.target)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			grant := ""
			if city, gated := cityScopedReadPath(u.Path); gated && city == "acme" {
				grant = r.grantFor(t, "acme", http.MethodGet, tc.target)
			}
			r.cities.reset()
			rec := r.serve(t, http.MethodGet, tc.target, grant)
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d (body: %.200s)", rec.Code, tc.want, rec.Body)
			}
			assertNoOtherCity(t, r, rec)

			if location := rec.Header().Get("Location"); rec.Code == http.StatusTemporaryRedirect {
				follow := r.serve(t, http.MethodGet, location, grant)
				if follow.Code == http.StatusOK {
					t.Errorf("following the redirect to %s with the same grant: status 200", location)
				}
				assertNoOtherCity(t, r, follow)
			}
		})
	}
}

func assertNoOtherCity(t *testing.T, r *dashboardReadRig, rec *httptest.ResponseRecorder) {
	t.Helper()
	if r.cities.askedFor("other") {
		t.Errorf("plane looked up city other")
	}
	if strings.Contains(rec.Body.String(), r.otherRoot) {
		t.Errorf("response carries city other's data: %.200s", rec.Body)
	}
}

// A read grant is bound to its audience, city, method, path, query, signing key
// and lifetime, on the typed API and the dashboard plane alike, and a grant for
// one route never opens another.
func TestSupervisorMux_ReadAuthGrantBindsDashboardAndTypedReads(t *testing.T) {
	r := newDashboardReadRig(t, true)
	const typed = "/v0/city/acme/status"
	const dash = "/api/city/acme/config"
	grant := func(method, path, query string, change func(*citywriteauth.Grant)) func() string {
		return func() string {
			g := readGrant(r.now, "acme", method, path, query, r.nextJTI())
			if change != nil {
				change(&g)
			}
			return r.mint(t, g)
		}
	}
	tampered := func() string {
		tok := grant(http.MethodGet, dash, "", nil)()
		replacement := "A"
		if tok[len(tok)-2] == 'A' {
			replacement = "B"
		}
		return tok[:len(tok)-2] + replacement + tok[len(tok)-1:]
	}
	otherKey := func() string {
		_, priv := mustKeypair(t)
		return mintToken(t, priv, readGrant(r.now, "acme", http.MethodGet, dash, "", r.nextJTI()))
	}
	for _, tc := range []struct {
		name   string
		method string
		target string
		token  func() string
		want   int
	}{
		{"typed read", http.MethodGet, typed, grant(http.MethodGet, typed, "", nil), http.StatusOK},
		{"dashboard read", http.MethodGet, dash, grant(http.MethodGet, dash, "", nil), http.StatusOK},
		{"dashboard HEAD", http.MethodHead, dash, grant(http.MethodHead, dash, "", nil), http.StatusOK},
		{"query bound", http.MethodGet, dash + "?x=1", grant(http.MethodGet, dash, "x=1", nil), http.StatusOK},
		{"typed grant on dashboard route", http.MethodGet, dash, grant(http.MethodGet, typed, "", nil), http.StatusForbidden},
		{"dashboard grant on typed route", http.MethodGet, typed, grant(http.MethodGet, dash, "", nil), http.StatusForbidden},
		{"grant for another dashboard route", http.MethodGet, "/api/city/acme/supervisor-status",
			grant(http.MethodGet, dash, "", nil), http.StatusForbidden},
		{"GET grant used for HEAD", http.MethodHead, dash, grant(http.MethodGet, dash, "", nil), http.StatusForbidden},
		{"query added", http.MethodGet, dash + "?x=1", grant(http.MethodGet, dash, "", nil), http.StatusForbidden},
		{"query changed", http.MethodGet, dash + "?x=2", grant(http.MethodGet, dash, "x=1", nil), http.StatusForbidden},
		{"another city's claim", http.MethodGet, dash,
			grant(http.MethodGet, dash, "", func(g *citywriteauth.Grant) { g.City = "other" }), http.StatusForbidden},
		{"write audience", http.MethodGet, dash,
			grant(http.MethodGet, dash, "", func(g *citywriteauth.Grant) { g.Aud = citywriteauth.AudienceCityWrite }),
			http.StatusForbidden},
		{"unknown key id", http.MethodGet, dash,
			grant(http.MethodGet, dash, "", func(g *citywriteauth.Grant) { g.Kid = "k9" }), http.StatusForbidden},
		{"expired", http.MethodGet, dash, grant(http.MethodGet, dash, "", func(g *citywriteauth.Grant) {
			g.IAT = r.now.Add(-5 * time.Minute).Unix()
			g.Exp = r.now.Add(-3 * time.Minute).Unix()
		}), http.StatusForbidden},
		{"issued in the future", http.MethodGet, dash, grant(http.MethodGet, dash, "", func(g *citywriteauth.Grant) {
			g.IAT = r.now.Add(5 * time.Minute).Unix()
			g.Exp = r.now.Add(6 * time.Minute).Unix()
		}), http.StatusForbidden},
		{"lifetime over the maximum", http.MethodGet, dash, grant(http.MethodGet, dash, "", func(g *citywriteauth.Grant) {
			g.Exp = r.now.Add(10 * time.Minute).Unix()
		}), http.StatusForbidden},
		{"tampered signature", http.MethodGet, dash, tampered, http.StatusForbidden},
		{"signed with another key", http.MethodGet, dash, otherKey, http.StatusForbidden},
		{"not a grant", http.MethodGet, dash, func() string { return "not-a-grant" }, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := r.serve(t, tc.method, tc.target, tc.token()); rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body: %.200s)", rec.Code, tc.want, rec.Body)
			}
		})
	}
}

// The plane serves every per-city view to a caller holding a fresh grant per
// request, as a grant-minting front supplies, while its own reads of the city
// go through the supervisor's loopback transport and are never turned away by
// read-auth.
func TestSupervisorMux_ReadAuthDashboardReadsThroughLoopback(t *testing.T) {
	r := newDashboardReadRig(t, true)

	if rec := r.read(t, "/api/city/acme/supervisor-status"); rec.Code != http.StatusOK {
		t.Fatalf("supervisor-status: status = %d (body: %s)", rec.Code, rec.Body)
	}
	if status := r.selfReads.await(t, "/v0/city/acme/status"); status.err != nil || status.status != http.StatusOK {
		t.Fatalf("sampler's loopback status read = %v, want 200", status)
	}

	rec := r.read(t, "/api/city/acme/runs/summary")
	var summary struct {
		Lanes []struct {
			ID string `json:"id"`
		} `json:"lanes"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &summary) != nil ||
		len(summary.Lanes) != 1 || summary.Lanes[0].ID != "run1" {
		t.Fatalf("runs/summary: status = %d, want 200 listing run1 (body: %.300s)", rec.Code, rec.Body)
	}

	rec = r.read(t, "/api/city/acme/runs/run1/detail")
	var detail struct {
		RunID string `json:"runId"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &detail) != nil || detail.RunID != "run1" {
		t.Fatalf("runs/run1/detail: status = %d, want 200 for run1 (body: %.300s)", rec.Code, rec.Body)
	}

	for _, path := range []string{
		"/api/city/acme/config",
		"/api/city/acme/dolt-noms/trend",
		"/api/city/acme/rig-store-health",
	} {
		if rec := r.read(t, path); rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d (body: %.200s)", path, rec.Code, rec.Body)
		}
	}

	for _, read := range r.selfReads.snapshot() {
		if read.err != nil || read.status == http.StatusUnauthorized || read.status == http.StatusForbidden {
			t.Errorf("self-read turned away: %v", read)
		}
	}
}

// Each poll and each stream connection needs its own grant: a polling grant
// works once, and a browser's stream reconnect (with Last-Event-ID) is refused
// on the grant it first connected with and served on a fresh one.
func TestSupervisorMux_ReadAuthDashboardPollAndReconnectNeedFreshGrants(t *testing.T) {
	r := newDashboardReadRig(t, true)

	const poll = "/api/city/acme/supervisor-status"
	for i := range 3 {
		if rec := r.read(t, poll); rec.Code != http.StatusOK {
			t.Fatalf("poll %d with a fresh grant: status = %d (body: %s)", i, rec.Code, rec.Body)
		}
	}
	spent := r.grantFor(t, "acme", http.MethodGet, poll)
	if rec := r.serve(t, http.MethodGet, poll, spent); rec.Code != http.StatusOK {
		t.Fatalf("poll: status = %d (body: %s)", rec.Code, rec.Body)
	}
	if rec := r.serve(t, http.MethodGet, poll, spent); rec.Code != http.StatusForbidden {
		t.Fatalf("poll reusing its grant: status = %d, want 403", rec.Code)
	}

	connect := r.grantFor(t, "acme", http.MethodGet, dashboardRunStream)
	lastID := r.firstDetailFrame(t, connect, "")
	if lastID == "" {
		t.Fatal("first detail frame carries no id")
	}
	rec := r.serve(t, http.MethodGet, dashboardRunStream, connect, "Last-Event-ID", lastID)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reconnect on the connect grant: status = %d, want 403", rec.Code)
	}
	r.firstDetailFrame(t, r.grantFor(t, "acme", http.MethodGet, dashboardRunStream), lastID)
}
