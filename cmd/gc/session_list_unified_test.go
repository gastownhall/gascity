package main

import (
	"bytes"
	"context"
	"encoding/json"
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

// installSessionListLivenessProvider makes the local read's runtime a fake on
// which running is started, and whose liveness read fails with
// runtime.ErrRuntimeUnavailable for every name in blind (IsRunning reads
// false there, as a provider that cannot reach its runtime answers).
func installSessionListLivenessProvider(t *testing.T, running []string, blind []string) {
	t.Helper()
	fake := runtime.NewFake()
	for _, name := range running {
		if err := fake.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatalf("fake.Start(%s): %v", name, err)
		}
	}
	probeErr := map[string]error{}
	for _, name := range blind {
		probeErr[name] = runtime.ErrRuntimeUnavailable
	}
	sp := blindProbeProvider{blindListProvider: blindListProvider{Fake: fake}, probeErr: probeErr}
	origBuild := buildSessionProviderByName
	t.Cleanup(func() { buildSessionProviderByName = origBuild })
	buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
		return sp, nil
	}
}

// seedSessionListLivenessRows seeds the four rows the liveness tests read: an
// active session whose runtime cannot be observed, an active session whose
// runtime is observed absent, an active session whose runtime runs, and an
// asleep session nothing checks. It returns their ids in that order.
func seedSessionListLivenessRows(t *testing.T) (blind, absent, running, asleep string) {
	t.Helper()
	cityDir := writeSessionListTestCity(t)
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	blind = seedSessionListBead(t, store, "blind", map[string]string{
		"session_name": "live-blind", "template": "worker", "state": "active",
	})
	absent = seedSessionListBead(t, store, "absent", map[string]string{
		"session_name": "live-absent", "template": "worker", "state": "active",
	})
	running = seedSessionListBead(t, store, "running", map[string]string{
		"session_name": "live-running", "template": "worker", "state": "active",
	})
	asleep = seedSessionListBead(t, store, "asleep", map[string]string{
		"session_name": "live-asleep", "template": "worker", "state": "asleep",
	})
	installSessionListLivenessProvider(t, []string{"live-running"}, []string{"live-blind"})
	return blind, absent, running, asleep
}

// TestSessionListLocalJSONDistinguishesUnobservedRuntime pins #5762 on the
// local route: an active session whose runtime gc could not observe prints
// liveness "unobserved", one observed absent prints "not_running", one
// observed running prints "running", and a row nothing checked prints no
// liveness. STATE still reads asleep for both non-running rows, and the local
// row never carries the API-only running field.
func TestSessionListLocalJSONDistinguishesUnobservedRuntime(t *testing.T) {
	clearGCEnv(t)
	clearInheritedCityRoutingEnv(t)
	blind, absent, running, asleep := seedSessionListLivenessRows(t)

	doc := runSessionListFallbackJSON(t, "")
	for _, tc := range []struct {
		id, liveness, state string
	}{
		{blind, "unobserved", "asleep"},
		{absent, "not_running", "asleep"},
		{running, "running", "active"},
		{asleep, "", "asleep"},
	} {
		row := sessionListRowByID(t, doc, tc.id)
		if row == nil {
			t.Fatalf("missing row %s: %v", tc.id, doc)
		}
		got, present := row["liveness"]
		switch {
		case tc.liveness == "" && present:
			t.Errorf("row %s: liveness = %#v, want absent (not checked)", tc.id, got)
		case tc.liveness != "" && got != tc.liveness:
			t.Errorf("row %s: liveness = %#v, want %q", tc.id, got, tc.liveness)
		}
		if row["state"] != tc.state {
			t.Errorf("row %s: state = %#v, want %q", tc.id, row["state"], tc.state)
		}
		if _, ok := row["running"]; ok {
			t.Errorf("local row %s carries API-only running", tc.id)
		}
	}
}

// TestRenderSessionListFromAPICarriesLiveness pins that the API route prints
// the server's liveness verbatim, and prints none for a row the server sent
// none for (a server that predates the field, or a row it did not check).
func TestRenderSessionListFromAPICarriesLiveness(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		row := func(id, state string, running bool, liveness string) map[string]any {
			r := map[string]any{
				"id": id, "template": "worker", "state": state, "title": "", "session_name": "s-" + id,
				"provider": "", "created_at": "2026-10-27T10:00:00Z", "attached": false,
				"running": running, "agent_name": "",
			}
			if liveness != "" {
				r["liveness"] = liveness
			}
			return r
		}
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"items": []map[string]any{
				row("gc-1", "asleep", false, "unobserved"),
				row("gc-2", "asleep", false, "not_running"),
				row("gc-3", "active", true, "running"),
				row("gc-4", "asleep", false, ""),
			},
		})
	}))
	defer ts.Close()

	var stdout, stderr bytes.Buffer
	client := api.NewCityScopedClient(ts.URL, "test-city")
	if code := routeSessionList(t.TempDir(), "", "", client, "", true, &stdout, &stderr); code != 0 {
		t.Fatalf("routeSessionList = %d; stderr=%s", code, stderr.String())
	}
	validateJSONAgainstBuiltinSchema(t, []string{"session", "list"}, stdout.Bytes())
	var doc map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout.String())
	}
	for id, want := range map[string]string{"gc-1": "unobserved", "gc-2": "not_running", "gc-3": "running", "gc-4": ""} {
		row := sessionListRowByID(t, doc, id)
		if row == nil {
			t.Fatalf("missing %s: %s", id, stdout.String())
		}
		got, present := row["liveness"]
		if want == "" {
			if present {
				t.Errorf("%s: liveness = %#v, want absent", id, got)
			}
			continue
		}
		if got != want {
			t.Errorf("%s: liveness = %#v, want %q", id, got, want)
		}
	}
}

// sessionListNoteLines returns the stderr lines that report unobserved
// runtimes.
func sessionListNoteLines(stderr string) []string {
	var lines []string
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, "could not observe the runtime") {
			lines = append(lines, line)
		}
	}
	return lines
}

// TestSessionListUnobservedRuntimeNote pins #5762's table note on both
// routes: a table that lists a row whose runtime gc could not observe prints
// the table unchanged, exits 0, and writes exactly one stderr line naming the
// count and ids of those sessions; a table with no such row writes none.
func TestSessionListUnobservedRuntimeNote(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		clearGCEnv(t)
		clearInheritedCityRoutingEnv(t)
		blind, _, _, _ := seedSessionListLivenessRows(t)

		var stdout, stderr bytes.Buffer
		if code := doSessionListFallback("", "", false, &stdout, &stderr); code != 0 {
			t.Fatalf("doSessionListFallback = %d; stderr=%s", code, stderr.String())
		}
		want := "gc session list: could not observe the runtime of 1 session (" + blind + "); its STATE may be wrong"
		if got := sessionListNoteLines(stderr.String()); len(got) != 1 || got[0] != want {
			t.Fatalf("note lines = %q, want exactly [%q]", got, want)
		}
		if strings.Contains(stdout.String(), "could not observe") {
			t.Fatalf("the note reached stdout: %s", stdout.String())
		}
		if !strings.Contains(stdout.String(), blind) {
			t.Fatalf("the table lost the unobserved row: %s", stdout.String())
		}

		blindOut := stdout.String()
		installSessionListLivenessProvider(t, []string{"live-running"}, nil)
		stdout.Reset()
		stderr.Reset()
		if code := doSessionListFallback("", "", false, &stdout, &stderr); code != 0 {
			t.Fatalf("doSessionListFallback (all observed) = %d; stderr=%s", code, stderr.String())
		}
		if got := sessionListNoteLines(stderr.String()); len(got) != 0 {
			t.Fatalf("note lines with every runtime observed = %q, want none", got)
		}
		if stdout.String() != blindOut {
			t.Fatalf("stdout with an unobserved row differs from the same rows read not_running:\nunobserved: %q\ncontrol:    %q", blindOut, stdout.String())
		}
	})

	t.Run("api", func(t *testing.T) {
		serve := func(t *testing.T, blindLiveness string) (stdout, stderr string) {
			t.Helper()
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				row := func(id, state string, running bool, liveness string) map[string]any {
					return map[string]any{
						"id": id, "template": "worker", "state": state, "title": "", "session_name": "s-" + id,
						"provider": "", "created_at": "2026-10-27T10:00:00Z", "attached": false,
						"running": running, "agent_name": "", "liveness": liveness,
					}
				}
				json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
					"items": []map[string]any{
						row("gc-1", "asleep", false, blindLiveness),
						row("gc-2", "asleep", false, "not_running"),
						row("gc-3", "asleep", false, blindLiveness),
						row("gc-4", "active", true, "running"),
					},
				})
			}))
			defer ts.Close()
			var out, errOut bytes.Buffer
			client := api.NewCityScopedClient(ts.URL, "test-city")
			if code := routeSessionList(t.TempDir(), "", "", client, "", false, &out, &errOut); code != 0 {
				t.Fatalf("routeSessionList = %d; stderr=%s", code, errOut.String())
			}
			return out.String(), errOut.String()
		}

		blindOut, blindErr := serve(t, "unobserved")
		observedOut, observedErr := serve(t, "not_running")
		want := "gc session list: could not observe the runtime of 2 sessions (gc-1, gc-3); their STATE may be wrong"
		if got := sessionListNoteLines(blindErr); len(got) != 1 || got[0] != want {
			t.Fatalf("note lines = %q, want exactly [%q]", got, want)
		}
		if blindOut != observedOut {
			t.Fatalf("stdout differs from the same rows read not_running:\n%s\nvs\n%s", blindOut, observedOut)
		}
		if got := sessionListNoteLines(observedErr); len(got) != 0 {
			t.Fatalf("note lines with every runtime observed = %q, want none", got)
		}
	})
}
