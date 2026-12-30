//go:build unix

package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// nudgeOnRouteCity is what a fake gc answers one nudge-on-route run with.
type nudgeOnRouteCity struct {
	events   []string // gc events lines
	sessions string   // rows of gc session list
	claims   string   // gc ready --status in_progress; empty makes the read fail
	crlf     bool     // jq ends its lines the way a native Windows build does
}

// runNudgeOnRoute runs the order once and returns the nudged names in order,
// every gc call, and the dedup state.
func runNudgeOnRoute(t *testing.T, city nudgeOnRouteCity) (nudged []string, calls, state string) {
	t.Helper()
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq not available; nudge-on-route.sh requires it")
	}
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "events")
	if err := os.WriteFile(eventsPath, []byte(strings.Join(city.events, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write events: %v", err)
	}
	ready := "exit 1"
	if city.claims != "" {
		ready = "printf '%s\\n' '" + city.claims + "'"
	}
	body := strings.Replace(gcSessionsFake(eventsPath, `{"sessions":[`+city.sessions+`]}`, false),
		"session)\n", "ready) "+ready+" ;;\nsession)\n", 1)
	bin, logPath := fakeGCBin(t, body)
	if city.crlf {
		shim := "#!/usr/bin/env bash\nset -o pipefail\n'" + jq + "' \"$@\" | sed 's/$/\\r/'\n"
		if err := os.WriteFile(filepath.Join(bin, "jq"), []byte(shim), 0o755); err != nil {
			t.Fatalf("write jq shim: %v", err)
		}
	}
	stateDir := filepath.Join(dir, "state")
	out, err := runPackScript(t, nudgeOnRouteScriptPath, bin, nudgeOnRouteEnvKeys, []string{"GC_PACK_STATE_DIR=" + stateDir})
	if err != nil {
		t.Fatalf("nudge-on-route.sh failed: %v\n%s", err, out)
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	for _, line := range strings.Split(string(logged), "\n") {
		if rest, ok := strings.CutPrefix(line, "gc session nudge "); ok {
			name, _, _ := strings.Cut(rest, " ")
			nudged = append(nudged, name)
		}
	}
	// A run with nothing to nudge writes no dedup state.
	recorded, err := os.ReadFile(filepath.Join(stateDir, "nudge-on-route-state.json"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read state: %v", err)
	}
	return nudged, string(logged), string(recorded)
}

// TestNudgeOnRoutePassesOverMembersHoldingWork pins who is told about a new
// routing when some members already hold a bead. A holder does not take a
// second bead and the pair is recorded, so telling the holder would leave the
// bead unclaimed while another member is free.
func TestNudgeOnRoutePassesOverMembersHoldingWork(t *testing.T) {
	const (
		target = "city/workers"
		quiet  = `{"id":"s-1","name":"quiet","session_name":"workers-s-1","alias":"city/quiet","agent_name":"city/workers","last_active":"2026-12-29T15:00:00Z"}`
		later  = `{"id":"s-2","name":"later","session_name":"workers-s-2","alias":"city/later","agent_name":"city/workers","last_active":"2026-12-29T16:00:00Z"}`
		latest = `{"id":"s-3","name":"latest","session_name":"workers-s-3","alias":"city/latest","agent_name":"city/workers","last_active":"2026-12-29T17:00:00Z"}`
	)
	held := func(assignees ...string) string {
		rows := make([]string, len(assignees))
		for i, assignee := range assignees {
			rows[i] = `{"id":"held","status":"in_progress","assignee":"` + assignee + `"}`
		}
		return "[" + strings.Join(rows, ",") + "]"
	}
	cases := []struct {
		name     string
		sessions []string
		claims   string
		beads    []string
		want     []string
	}{
		{"quietest member holds a bead", []string{quiet, later}, held("quiet"), []string{"a"}, []string{"later"}},
		{"holder recorded by session id", []string{quiet, later}, held("s-1"), []string{"a"}, []string{"later"}},
		{"holder recorded by session name", []string{quiet, later}, held("workers-s-1"), []string{"a"}, []string{"later"}},
		{"holder recorded by alias", []string{quiet, later}, held("city/quiet"), []string{"a"}, []string{"later"}},
		{"several beads cycle through the free members", []string{quiet, later, latest}, held("quiet"), []string{"a", "b", "c"}, []string{"later", "latest", "later"}},
		{"every member holds a bead", []string{quiet, later}, held("quiet", "later"), []string{"a"}, []string{"quiet"}},
		{"nobody in this pool holds a bead", []string{quiet, later}, held("other"), []string{"a"}, []string{"quiet"}},
		{"shared agent name is not a holder", []string{quiet, later}, held(target), []string{"a"}, []string{"quiet"}},
		{"claim without assignee", []string{quiet, later}, `[{"id":"held","status":"in_progress"}]`, []string{"a"}, []string{"quiet"}},
		{"claims cannot be read", []string{quiet, later}, "", []string{"a"}, []string{"quiet"}},
		{"claims read is not a list", []string{quiet, later}, `{"error":"x"}`, []string{"a"}, []string{"quiet"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			city := nudgeOnRouteCity{sessions: strings.Join(tc.sessions, ","), claims: tc.claims}
			for i, bead := range tc.beads {
				city.events = append(city.events, routeEvent(i+1, bead, target))
			}
			nudged, calls, state := runNudgeOnRoute(t, city)
			if !slices.Equal(nudged, tc.want) {
				t.Fatalf("nudged %v, want %v; gc calls:\n%s", nudged, tc.want, calls)
			}
			for _, bead := range tc.beads {
				if !strings.Contains(state, `"`+bead+"|"+target+`"`) {
					t.Errorf("routing of %s was not recorded: %s", bead, state)
				}
			}
		})
	}
}

// TestNudgeOnRouteReadsClaimsOnlyForAChoice keeps the city-wide claims read to
// at most one per run, and to none when no target has two members.
func TestNudgeOnRouteReadsClaimsOnlyForAChoice(t *testing.T) {
	const claimsRead = "gc ready --status in_progress"
	one := `{"name":"only","last_active":"2026-12-29T15:00:00Z"}`
	two := one + `,{"name":"second","last_active":"2026-12-29T16:00:00Z"}`
	events := []string{routeEvent(1, "a", "city/workers"), routeEvent(2, "b", "city/reviewers")}

	_, calls, _ := runNudgeOnRoute(t, nudgeOnRouteCity{events: events, sessions: one, claims: `[]`})
	if got := strings.Count(calls, claimsRead); got != 0 {
		t.Errorf("claims reads with one member = %d, want 0; gc calls:\n%s", got, calls)
	}
	_, calls, _ = runNudgeOnRoute(t, nudgeOnRouteCity{events: events, sessions: two, claims: `[]`})
	if got := strings.Count(calls, claimsRead); got != 1 {
		t.Errorf("claims reads for two pools = %d, want 1; gc calls:\n%s", got, calls)
	}
}

// TestNudgeOnRouteSkipsBeadsNoLongerOpen covers a routing that was claimed
// before the order looked at it, or claimed by a member whose nudge could not
// be confirmed and so was not recorded. The claim emits a bead.updated that
// still carries the route; it is no reason to wake another member.
func TestNudgeOnRouteSkipsBeadsNoLongerOpen(t *testing.T) {
	event := func(seq, id, status string) string {
		return `{"seq":` + seq + `,"type":"bead.updated","payload":{"bead":{"id":"` + id + `",` + status + `"metadata":{"gc.routed_to":"city/workers"}}}}`
	}
	cases := []struct {
		name   string
		events []string
		want   []string
	}{
		{"claimed", []string{event("1", "a", `"status":"in_progress",`)}, nil},
		{"closed", []string{event("1", "a", `"status":"closed",`)}, nil},
		{"open, then claimed", []string{event("9", "a", `"status":"open",`), event("10", "a", `"status":"in_progress",`)}, nil},
		{"claimed, then released", []string{event("9", "a", `"status":"in_progress",`), event("10", "a", `"status":"open",`)}, []string{"m1"}},
		{"claimed beside an open one", []string{event("1", "a", `"status":"in_progress",`), event("2", "b", `"status":"open",`)}, []string{"m1"}},
		{"no status in the payload", []string{event("1", "a", "")}, []string{"m1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nudged, calls, _ := runNudgeOnRoute(t, nudgeOnRouteCity{
				events:   tc.events,
				sessions: `{"name":"m1","last_active":"2026-12-29T15:00:00Z"},{"name":"m2","last_active":"2026-12-29T16:00:00Z"}`,
				claims:   `[]`,
			})
			if !slices.Equal(nudged, tc.want) {
				t.Fatalf("nudged %v, want %v; gc calls:\n%s", nudged, tc.want, calls)
			}
		})
	}
}

// TestNudgeOnRouteAcceptsCRLFFromJQ covers a native Windows jq, which ends its
// lines with a carriage return: every bead must still reach a member, under
// names without the carriage return.
func TestNudgeOnRouteAcceptsCRLFFromJQ(t *testing.T) {
	nudged, calls, state := runNudgeOnRoute(t, nudgeOnRouteCity{
		events:   []string{routeEvent(1, "a", "city/workers"), routeEvent(2, "b", "city/workers"), routeEvent(3, "c", "city/workers")},
		sessions: `{"name":"m1","last_active":"2026-12-29T15:00:00Z"},{"name":"m2","last_active":"2026-12-29T16:00:00Z"}`,
		claims:   `[]`,
		crlf:     true,
	})
	if want := []string{"m1", "m2", "m1"}; !slices.Equal(nudged, want) {
		t.Fatalf("nudged %q, want %q; gc calls:\n%q", nudged, want, calls)
	}
	if strings.Contains(state, `\r`) {
		t.Fatalf("state carries a carriage return: %q", state)
	}
}
