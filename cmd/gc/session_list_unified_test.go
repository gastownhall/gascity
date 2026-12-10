package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// These tests pin the values `gc session list --json` prints on each route
// now that both routes render one shape (#8453): closed rows read state
// "closed" and closed true, a never-active session prints last_active "", and
// timestamps are RFC 3339 UTC at second precision.

// sessionListUTCSecond matches an RFC 3339 UTC timestamp at second precision.
var sessionListUTCSecond = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`)

// seedSessionListBead creates one session bead with the given metadata and
// returns its id.
func seedSessionListBead(t *testing.T, store beads.Store, title string, meta map[string]string) string {
	t.Helper()
	b, err := store.Create(beads.Bead{
		Title:    title,
		Type:     session.BeadType,
		Labels:   []string{session.LabelSession},
		Metadata: meta,
	})
	if err != nil {
		t.Fatalf("store.Create(%s): %v", title, err)
	}
	return b.ID
}

// runSessionListFallbackJSON runs the local listing directly (no routing)
// and decodes the document.
func runSessionListFallbackJSON(t *testing.T, stateFilter string) map[string]any {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := doSessionListFallback(stateFilter, "", true, &stdout, &stderr); code != 0 {
		t.Fatalf("doSessionListFallback(%q) = %d; stderr=%s", stateFilter, code, stderr.String())
	}
	validateJSONAgainstBuiltinSchema(t, []string{"session", "list"}, stdout.Bytes())
	var doc map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout.String())
	}
	return doc
}

// sessionListRowByID returns the decoded row whose id is id, or nil.
func sessionListRowByID(t *testing.T, doc map[string]any, id string) map[string]any {
	t.Helper()
	for _, row := range sessionListRows(t, doc) {
		if row["id"] == id {
			return row
		}
	}
	return nil
}

// TestSessionListLocalRowsUseUnifiedValues pins the local route's values:
// last_active is "" for a never-active session, created_at is RFC 3339 UTC at
// second precision, closed is always a boolean, and no row carries the
// API-only running field.
func TestSessionListLocalRowsUseUnifiedValues(t *testing.T) {
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	cityDir := writeSessionListTestCity(t)
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	asleep := seedSessionListBead(t, store, "asleep", map[string]string{
		"session_name": "omega--worker", "template": "worker", "state": "asleep",
	})

	doc := runSessionListFallbackJSON(t, "")
	row := sessionListRowByID(t, doc, asleep)
	if row == nil {
		t.Fatalf("missing the asleep row: %v", doc)
	}
	if row["last_active"] != "" {
		t.Errorf("last_active = %#v, want \"\" for a never-active session", row["last_active"])
	}
	if created, _ := row["created_at"].(string); !sessionListUTCSecond.MatchString(created) {
		t.Errorf("created_at = %q, want RFC 3339 UTC at second precision", created)
	}
	if row["rig"] != "omega" || row["name"] != "omega--worker" {
		t.Errorf("rig/name = %#v/%#v, want omega/omega--worker", row["rig"], row["name"])
	}
	if liveness, ok := row["liveness"]; ok {
		t.Errorf("asleep row liveness = %#v, want the key omitted (not checked, never not_running)", liveness)
	}
	for _, r := range sessionListRows(t, doc) {
		if _, ok := r["closed"].(bool); !ok {
			t.Errorf("row %v: closed = %#v, want a boolean", r["id"], r["closed"])
		}
		for _, key := range []string{"running", "reason", "last_output", "program_status"} {
			if _, ok := r[key]; ok {
				t.Errorf("local row %v carries API-only %s", r["id"], key)
			}
		}
	}
	if _, ok := doc["_cache_age_s"]; ok {
		t.Errorf("local document carries _cache_age_s: %v", doc)
	}
}

// TestRenderSessionListFromAPIPrintsLocalContract pins that the API route
// prints the local document: filters and summary computed over the listed
// rows, the identity fields the wire carries (name and rig derived the local
// way), normalized timestamps, closed rows, plus the API-only running and
// _cache_age_s, and never the redacted command or session_key.
func TestRenderSessionListFromAPIPrintsLocalContract(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-GC-Cache-Age-S", "3")
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"items": []map[string]any{
				{
					"id": "gc-1", "template": "alpha/rigbot", "state": "active", "title": "",
					"session_name": "alpha--rigbot", "provider": "claude", "created_at": "2026-10-28T10:00:00+02:00",
					"last_active": "2026-10-28T14:00:00+02:00",
					"attached":    false, "running": true, "agent_name": "alpha/rigbot", "transport": "tmux",
					"worker_dir": " /w ", "last_nudge_delivered_at": "2026-10-28T14:00:00+02:00",
				},
				{
					"id": "gc-2", "template": "worker", "state": "closed", "title": "",
					"session_name": "worker", "provider": "", "created_at": "2026-10-27T10:00:00Z",
					"attached": false, "running": false, "agent_name": "",
				},
			},
		})
	}))
	defer ts.Close()

	var stdout, stderr bytes.Buffer
	client := api.NewCityScopedClient(ts.URL, "test-city")
	if code := routeSessionList(t.TempDir(), "all", "", client, "", true, &stdout, &stderr); code != 0 {
		t.Fatalf("routeSessionList = %d; stderr=%s", code, stderr.String())
	}
	validateJSONAgainstBuiltinSchema(t, []string{"session", "list"}, stdout.Bytes())
	var doc map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout.String())
	}
	if age, _ := doc["_cache_age_s"].(float64); age != 3 {
		t.Errorf("_cache_age_s = %#v, want 3", doc["_cache_age_s"])
	}
	filters, _ := doc["filters"].(map[string]any)
	if filters["state"] != "all" {
		t.Errorf("filters = %#v, want state all", doc["filters"])
	}
	summary, _ := doc["summary"].(map[string]any)
	for key, want := range map[string]float64{"total": 2, "active": 1, "suspended": 0, "closed": 1} {
		if summary[key] != want {
			t.Errorf("summary.%s = %#v, want %v", key, summary[key], want)
		}
	}

	open := sessionListRowByID(t, doc, "gc-1")
	if open == nil {
		t.Fatalf("missing gc-1: %s", stdout.String())
	}
	for key, want := range map[string]any{
		"name": "alpha--rigbot", "rig": "alpha", "agent_name": "alpha/rigbot", "transport": "tmux",
		"worker_dir": "/w", "provider": "claude", "state": "active", "closed": false, "running": true,
		"created_at": "2026-10-28T08:00:00Z", "last_active": "2026-10-28T12:00:00Z",
		"last_nudge_delivered_at": "2026-10-28T12:00:00Z",
	} {
		if open[key] != want {
			t.Errorf("gc-1 %s = %#v, want %#v", key, open[key], want)
		}
	}

	closed := sessionListRowByID(t, doc, "gc-2")
	if closed == nil {
		t.Fatalf("missing gc-2: %s", stdout.String())
	}
	for key, want := range map[string]any{"state": "closed", "closed": true, "last_active": "", "running": false, "name": "worker"} {
		if closed[key] != want {
			t.Errorf("gc-2 %s = %#v, want %#v", key, closed[key], want)
		}
	}
	for _, row := range sessionListRows(t, doc) {
		for _, key := range []string{"command", "session_key", "resume_flag", "resume_style", "resume_command"} {
			if _, ok := row[key]; ok {
				t.Errorf("API row %v carries redacted %s", row["id"], key)
			}
		}
	}
}

// TestSessionListLocalReadListsClosedHistory pins that the local read lists
// closed sessions when the state filter asks for them, as the API does
// (#8209): --state closed returns the closed row with state "closed" and
// closed true, --state all returns every row, and the default stays open-only.
func TestSessionListLocalReadListsClosedHistory(t *testing.T) {
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	cityDir := writeSessionListTestCity(t)
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	seedSessionListBead(t, store, "asleep", map[string]string{
		"session_name": "asleep-worker", "template": "worker", "state": "asleep",
	})
	seedSessionListBead(t, store, "suspended", map[string]string{
		"session_name": "suspended-worker", "template": "worker", "state": "suspended",
	})
	closedID := seedSessionListBead(t, store, "closed", map[string]string{
		"session_name": "closed-worker", "template": "worker", "state": "asleep", "agent_name": "worker",
	})
	if err := store.Close(closedID); err != nil {
		t.Fatalf("store.Close(%s): %v", closedID, err)
	}

	closed := runSessionListFallbackJSON(t, "closed")
	rows := sessionListRows(t, closed)
	if len(rows) != 1 || rows[0]["id"] != closedID {
		t.Fatalf("--state closed rows = %v, want exactly %s", rows, closedID)
	}
	if rows[0]["state"] != "closed" || rows[0]["closed"] != true {
		t.Errorf("closed row state/closed = %#v/%#v, want \"closed\"/true", rows[0]["state"], rows[0]["closed"])
	}
	if rows[0]["last_active"] != "" {
		t.Errorf("closed row last_active = %#v, want \"\"", rows[0]["last_active"])
	}
	summary, _ := closed["summary"].(map[string]any)
	if summary["total"] != float64(1) || summary["closed"] != float64(1) {
		t.Errorf("--state closed summary = %v, want total 1 closed 1", summary)
	}

	all := runSessionListFallbackJSON(t, "all")
	if got := len(sessionListRows(t, all)); got != 3 {
		t.Errorf("--state all rows = %d, want 3", got)
	}
	allSummary, _ := all["summary"].(map[string]any)
	if allSummary["total"] != float64(3) || allSummary["closed"] != float64(1) || allSummary["suspended"] != float64(1) {
		t.Errorf("--state all summary = %v, want total 3 suspended 1 closed 1", allSummary)
	}

	def := runSessionListFallbackJSON(t, "")
	for _, row := range sessionListRows(t, def) {
		if row["id"] == closedID {
			t.Errorf("the default filter listed the closed row: %v", row)
		}
	}
	if got := len(sessionListRows(t, def)); got != 2 {
		t.Errorf("default rows = %d, want 2 open rows", got)
	}
}

// TestRenderSessionListFromAPIReasonColumn pins the API route's REASON cell:
// the lifecycle reason wins, else the wake reasons joined by ",", else "-",
// as the local read renders it.
func TestRenderSessionListFromAPIReasonColumn(t *testing.T) {
	created := time.Now().Add(-time.Minute)
	views := []api.SessionListView{
		{ID: "gc-1", Template: "w", State: "asleep", Reason: "user-hold", WakeReasons: []string{"pin"}, SessionName: "a", CreatedAt: created},
		{ID: "gc-2", Template: "w", State: "active", WakeReasons: []string{"session", "config"}, SessionName: "b", CreatedAt: created},
		{ID: "gc-3", Template: "w", State: "asleep", SessionName: "c", CreatedAt: created},
	}
	var stdout, stderr bytes.Buffer
	if code := renderSessionListFromAPI(api.CachedRead[[]api.SessionListView]{Body: views}, "", "", false, &stdout, &stderr); code != 0 {
		t.Fatalf("render = %d; stderr %s", code, stderr.String())
	}
	header, rows, _ := sessionListTableCells(t, stdout.String())
	col := slices.Index(header, "REASON")
	for id, want := range map[string]string{"gc-1": "user-hold", "gc-2": "session,config", "gc-3": "-"} {
		if got := rows[id][col]; got != want {
			t.Errorf("row %s REASON = %q, want %q", id, got, want)
		}
	}
}

// cmdLivenessProvider answers the error-aware liveness read per session name
// (a fixed set of names reads an observation failure, every other name a
// nil-error dead pane) and inherits the Fake's IsRunning: no session is
// started, so every row's fast read is false.
type cmdLivenessProvider struct {
	*runtime.Fake
	unobservable map[string]bool
}

func (p *cmdLivenessProvider) ObserveLivenessWithError(name string, _ []string) (runtime.Liveness, error) {
	if p.unobservable[name] {
		return runtime.Liveness{}, fmt.Errorf("reading session %s's snapshot: %w", name, runtime.ErrRuntimeUnavailable)
	}
	return runtime.Liveness{Corpse: true}, nil
}

// TestSessionListLocalJSONDistinguishesUnobservedRuntime pins the local
// route's half of the liveness wire (#5762): two rows recorded active whose
// runtime the provider cannot observe, or observes absent, print liveness
// unobserved and not_running instead of two identical asleep rows, so a
// fail-closed consumer can tell the guessed downgrade from the observed one.
func TestSessionListLocalJSONDistinguishesUnobservedRuntime(t *testing.T) {
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	cityDir := writeSessionListTestCity(t)
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	unobs := seedSessionListBead(t, store, "unobserved", map[string]string{
		"session_name": "lv-unobs", "template": "worker", "state": "active", "provider": "claude",
	})
	absent := seedSessionListBead(t, store, "absent", map[string]string{
		"session_name": "lv-absent", "template": "worker", "state": "active", "provider": "claude",
	})
	origBuild := buildSessionProviderByName
	t.Cleanup(func() { buildSessionProviderByName = origBuild })
	sp := &cmdLivenessProvider{Fake: runtime.NewFake(), unobservable: map[string]bool{"lv-unobs": true}}
	buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
		return sp, nil
	}

	doc := runSessionListFallbackJSON(t, "")
	for id, want := range map[string]map[string]any{
		unobs:  {"liveness": "unobserved", "state": "asleep"},
		absent: {"liveness": "not_running", "state": "asleep"},
	} {
		row := sessionListRowByID(t, doc, id)
		if row == nil {
			t.Fatalf("missing row %s: %v", id, doc)
		}
		for key, w := range want {
			if row[key] != w {
				t.Errorf("row %s %s = %#v, want %#v", id, key, row[key], w)
			}
		}
	}
}

// TestRenderSessionListFromAPICarriesLiveness pins the API route's half: the
// server's liveness value rides the row verbatim, and an older server that
// sends no liveness omits the key — the CLI never prints unobserved or
// not_running in its place.
func TestRenderSessionListFromAPICarriesLiveness(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"items": []map[string]any{
				{
					"id": "gc-1", "template": "worker", "state": "asleep", "title": "",
					"session_name": "lv-unobs", "provider": "claude", "created_at": "2026-10-28T10:00:00Z",
					"attached": false, "running": false, "liveness": "unobserved", "agent_name": "worker",
				},
				{
					"id": "gc-2", "template": "worker", "state": "active", "title": "",
					"session_name": "lv-live", "provider": "claude", "created_at": "2026-10-28T10:00:00Z",
					"attached": false, "running": true, "liveness": "running", "agent_name": "worker",
				},
				{
					"id": "gc-3", "template": "worker", "state": "asleep", "title": "",
					"session_name": "lv-old", "provider": "claude", "created_at": "2026-10-28T10:00:00Z",
					"attached": false, "running": false, "agent_name": "worker",
				},
			},
		})
	}))
	defer ts.Close()

	var stdout, stderr bytes.Buffer
	client := api.NewCityScopedClient(ts.URL, "test-city")
	if code := routeSessionList(t.TempDir(), "all", "", client, "", true, &stdout, &stderr); code != 0 {
		t.Fatalf("routeSessionList = %d; stderr=%s", code, stderr.String())
	}
	validateJSONAgainstBuiltinSchema(t, []string{"session", "list"}, stdout.Bytes())
	var doc map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout.String())
	}
	for id, want := range map[string]map[string]any{
		"gc-1": {"liveness": "unobserved"},
		"gc-2": {"liveness": "running"},
	} {
		row := sessionListRowByID(t, doc, id)
		if row == nil {
			t.Fatalf("missing %s: %s", id, stdout.String())
		}
		for key, w := range want {
			if row[key] != w {
				t.Errorf("%s %s = %#v, want %#v", id, key, row[key], w)
			}
		}
	}
	if row := sessionListRowByID(t, doc, "gc-3"); row != nil {
		if liveness, ok := row["liveness"]; ok {
			t.Errorf("older-server row gc-3 liveness = %#v, want the key omitted (never unobserved or not_running)", liveness)
		}
	} else {
		t.Fatalf("missing gc-3: %s", stdout.String())
	}
}

// TestSessionListUnobservedRuntimeNote pins the table's stderr note for
// liveness (#5762): when a listed row's runtime the provider could not
// observe, one line after the table names the row and warns its STATE cell
// may be wrong; stdout is byte-identical to the same rows marked not_running
// (the note never disturbs the table), the exit code stays 0, and no
// unobserved row prints nothing. Both routes share the note.
func TestSessionListUnobservedRuntimeNote(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		clearGCEnv(t)
		clearInheritedCityRoutingEnv(t)
		run := func(unobservable map[string]bool) (string, string, string, int) {
			cityDir := writeSessionListTestCity(t)
			store, err := openCityStoreAt(cityDir)
			if err != nil {
				t.Fatalf("openCityStoreAt: %v", err)
			}
			unobs := seedSessionListBead(t, store, "unobserved", map[string]string{
				"session_name": "lv-unobs", "template": "worker", "state": "active", "provider": "claude",
			})
			seedSessionListBead(t, store, "absent", map[string]string{
				"session_name": "lv-absent", "template": "worker", "state": "active", "provider": "claude",
			})
			origBuild := buildSessionProviderByName
			t.Cleanup(func() { buildSessionProviderByName = origBuild })
			sp := &cmdLivenessProvider{Fake: runtime.NewFake(), unobservable: unobservable}
			buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
				return sp, nil
			}
			var stdout, stderr bytes.Buffer
			code := doSessionListFallback("", "", false, &stdout, &stderr)
			return unobs, stdout.String(), stderr.String(), code
		}

		unobs, stdout, stderr, code := run(map[string]bool{"lv-unobs": true})
		if code != 0 {
			t.Fatalf("doSessionListFallback = %d, stderr=%s", code, stderr)
		}
		wantNote := fmt.Sprintf("gc session list: could not observe the runtime of 1 session (%s); its STATE may be wrong\n", unobs)
		if !strings.Contains(stderr, wantNote) {
			t.Errorf("stderr = %q, want the note %q after the table", stderr, wantNote)
		}

		_, controlOut, controlErr, code := run(nil)
		if code != 0 {
			t.Fatalf("control doSessionListFallback = %d, stderr=%s", code, controlErr)
		}
		if stdout != controlOut {
			t.Errorf("stdout with an unobserved row differs from the same rows marked not_running:\nunobserved: %q\ncontrol:   %q", stdout, controlOut)
		}
		if strings.Contains(controlErr, "could not observe the runtime") {
			t.Errorf("control stderr carries the note with no unobserved row: %q", controlErr)
		}
	})

	t.Run("api", func(t *testing.T) {
		render := func(lv session.Liveness) (string, string, int) {
			views := []api.SessionListView{
				{ID: "gc-1", Template: "worker", State: "asleep", SessionName: "lv-unobs", Liveness: lv, CreatedAt: time.Now()},
				{ID: "gc-2", Template: "worker", State: "active", SessionName: "lv-live", Liveness: session.LivenessRunning, CreatedAt: time.Now()},
			}
			var stdout, stderr bytes.Buffer
			code := renderSessionListFromAPI(api.CachedRead[[]api.SessionListView]{Body: views}, "", "", false, &stdout, &stderr)
			return stdout.String(), stderr.String(), code
		}

		stdout, stderr, code := render(session.LivenessUnobserved)
		if code != 0 {
			t.Fatalf("renderSessionListFromAPI = %d, stderr=%s", code, stderr)
		}
		wantNote := "gc session list: could not observe the runtime of 1 session (gc-1); its STATE may be wrong\n"
		if !strings.Contains(stderr, wantNote) {
			t.Errorf("stderr = %q, want the note %q after the table", stderr, wantNote)
		}

		controlOut, controlErr, code := render(session.LivenessNotRunning)
		if code != 0 {
			t.Fatalf("control renderSessionListFromAPI = %d, stderr=%s", code, controlErr)
		}
		if stdout != controlOut {
			t.Errorf("stdout with an unobserved row differs from the same rows marked not_running:\nunobserved: %q\ncontrol:   %q", stdout, controlOut)
		}
		if strings.Contains(controlErr, "could not observe the runtime") {
			t.Errorf("control stderr carries the note with no unobserved row: %q", controlErr)
		}
	})
}
