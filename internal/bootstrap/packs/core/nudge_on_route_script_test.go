//go:build unix

package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// nudgeOnRouteScriptPath is the on-disk copy of the nudge-on-route order's
// script. The test runs it, so it needs a real path.
const nudgeOnRouteScriptPath = "assets/scripts/nudge-on-route.sh"

// nudgeOnRouteEnvKeys are the settings that would point the script at a live
// session's city, state, or trace file. The test supplies its own state dir.
var nudgeOnRouteEnvKeys = map[string]struct{}{
	"GC_CITY":                     {},
	"GC_CITY_RUNTIME_DIR":         {},
	"GC_PACK_STATE_DIR":           {},
	"GC_BD_TRACE_JSON":            {},
	"GC_NUDGE_ON_ROUTE_WINDOW":    {},
	"GC_NUDGE_ON_ROUTE_LOOKBACK":  {},
	"GC_NUDGE_ON_ROUTE_RETENTION": {},
	"GC_NUDGE_ON_ROUTE_MESSAGE":   {},
}

// TestNudgeOnRouteMatchesEveryBeadUpdatedShape pins the order against both
// wire shapes a bead.updated payload takes. `gc events` serves the typed API
// envelope, whose payload is {"bead":{...}} (the registered BeadEventPayload
// contract); the raw bead snapshot that CachingStore.notifyChange stores in
// .gc/events.jsonl is flat. The shape has flipped before (#4548), and the
// order exits 0 without a nudge when its selector matches nothing, so a
// consumer that reads only one shape disables the order silently. Each case
// feeds one captured event through the script and expects exactly one nudge.
func TestNudgeOnRouteMatchesEveryBeadUpdatedShape(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available; nudge-on-route.sh requires it")
	}

	cases := []struct {
		name   string
		events []string
		wantTo string
	}{
		{
			name:   "nested payload.bead, as gc events serves it",
			events: []string{`{"seq":1,"type":"bead.updated","actor":"gc","subject":"ga-routed","payload":{"bead":{"id":"ga-routed","status":"open","metadata":{"gc.routed_to":"gascity/builder"}}}}`},
			wantTo: "gascity/builder",
		},
		{
			name:   "flat payload, as events.jsonl stores it",
			events: []string{`{"seq":1,"type":"bead.updated","actor":"gc","subject":"ga-routed","payload":{"id":"ga-routed","status":"open","metadata":{"gc.routed_to":"gascity/builder"}}}`},
			wantTo: "gascity/builder",
		},
		{
			name: "one routing seen in both shapes is nudged once",
			events: []string{
				`{"seq":1,"type":"bead.updated","actor":"gc","subject":"ga-routed","payload":{"bead":{"id":"ga-routed","status":"open","metadata":{"gc.routed_to":"gascity/builder"}}}}`,
				`{"seq":2,"type":"bead.updated","actor":"gc","subject":"ga-routed","payload":{"id":"ga-routed","status":"open","metadata":{"gc.routed_to":"gascity/builder"}}}`,
			},
			wantTo: "gascity/builder",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			eventsPath := filepath.Join(dir, "events.jsonl")
			if err := os.WriteFile(eventsPath, []byte(strings.Join(tc.events, "\n")+"\n"), 0o644); err != nil {
				t.Fatalf("write events: %v", err)
			}
			binDir, logPath := fakeGCBin(t, cascadeFake{eventsPath: eventsPath, failDir: dir}.body())
			stateDir := filepath.Join(dir, "state")

			out, err := runPackScript(t, nudgeOnRouteScriptPath, binDir, nudgeOnRouteEnvKeys,
				[]string{"GC_PACK_STATE_DIR=" + stateDir})
			if err != nil {
				t.Fatalf("nudge-on-route.sh failed: %v\n%s", err, out)
			}
			got, logged := countNudges(t, logPath)
			if got != 1 || countNudgesTo(t, logPath, tc.wantTo) != 1 {
				t.Fatalf("nudges = %d (to %s = %d), want exactly 1 to %s; gc calls:\n%s",
					got, tc.wantTo, countNudgesTo(t, logPath, tc.wantTo), tc.wantTo, logged)
			}
		})
	}
}

// TestNudgeOnRouteIgnoresUnroutedBeads keeps the widened selector from
// matching a bead.updated event that carries no routing target, in either
// shape.
func TestNudgeOnRouteIgnoresUnroutedBeads(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available; nudge-on-route.sh requires it")
	}

	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "events.jsonl")
	events := strings.Join([]string{
		`{"seq":1,"type":"bead.updated","payload":{"bead":{"id":"ga-a","status":"open","metadata":{}}}}`,
		`{"seq":2,"type":"bead.updated","payload":{"bead":{"id":"ga-b","status":"open","metadata":{"gc.routed_to":""}}}}`,
		`{"seq":3,"type":"bead.updated","payload":{"id":"ga-c","status":"open"}}`,
		`{"seq":4,"type":"bead.updated","payload":{"id":"ga-d","status":"open","metadata":{"gc.routed_to":""}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(eventsPath, []byte(events), 0o644); err != nil {
		t.Fatalf("write events: %v", err)
	}
	binDir, logPath := fakeGCBin(t, cascadeFake{eventsPath: eventsPath, failDir: dir}.body())

	out, err := runPackScript(t, nudgeOnRouteScriptPath, binDir, nudgeOnRouteEnvKeys,
		[]string{"GC_PACK_STATE_DIR=" + filepath.Join(dir, "state")})
	if err != nil {
		t.Fatalf("nudge-on-route.sh failed: %v\n%s", err, out)
	}
	if got, logged := countNudges(t, logPath); got != 0 {
		t.Fatalf("nudges = %d, want 0: no event carries a routing target; gc calls:\n%s", got, logged)
	}
}

// TestNudgeOnRouteSeqCutAndCreatedEvents pins the persisted high-water seq
// cut: a routing stamped only in a bead.created payload is nudged, a run never
// re-reads events at or below the previous run's mark, non-bead events are
// ignored, and a mark above the event log's head (log reset or rebuilt) is
// reset rather than silencing the order until seq catches up.
func TestNudgeOnRouteSeqCutAndCreatedEvents(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available; nudge-on-route.sh requires it")
	}

	// setup writes events and an optional pre-seeded seq mark, and returns
	// a fake gc, its log, and the state dir.
	setup := func(t *testing.T, seed string, events ...string) (binDir, logPath, stateDir string) {
		t.Helper()
		dir := t.TempDir()
		eventsPath := filepath.Join(dir, "events.jsonl")
		if err := os.WriteFile(eventsPath, []byte(strings.Join(events, "\n")+"\n"), 0o644); err != nil {
			t.Fatalf("write events: %v", err)
		}
		stateDir = filepath.Join(dir, "state")
		if seed != "" {
			if err := os.MkdirAll(stateDir, 0o755); err != nil {
				t.Fatalf("mkdir state: %v", err)
			}
			if err := os.WriteFile(filepath.Join(stateDir, "nudge-on-route-seq"), []byte(seed+"\n"), 0o644); err != nil {
				t.Fatalf("seed seq: %v", err)
			}
		}
		binDir, logPath = fakeGCBin(t, cascadeFake{eventsPath: eventsPath, failDir: dir}.body())
		return binDir, logPath, stateDir
	}
	run := func(t *testing.T, binDir, stateDir string) {
		t.Helper()
		out, err := runPackScript(t, nudgeOnRouteScriptPath, binDir, nudgeOnRouteEnvKeys,
			[]string{"GC_PACK_STATE_DIR=" + stateDir})
		if err != nil {
			t.Fatalf("nudge-on-route.sh failed: %v\n%s", err, out)
		}
	}
	readSeq := func(t *testing.T, stateDir string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(stateDir, "nudge-on-route-seq"))
		if err != nil {
			t.Fatalf("read seq mark: %v", err)
		}
		return strings.TrimSpace(string(data))
	}

	t.Run("bead.created routing is nudged once and the mark advances", func(t *testing.T) {
		binDir, logPath, stateDir := setup(t, "",
			`{"seq":5,"type":"bead.created","actor":"gc","subject":"ga-new","payload":{"bead":{"id":"ga-new","status":"open","metadata":{"gc.routed_to":"gascity/builder"}}}}`)
		run(t, binDir, stateDir)
		if got, logged := countNudges(t, logPath); got != 1 || countNudgesTo(t, logPath, "gascity/builder") != 1 {
			t.Fatalf("nudges = %d, want exactly 1 to gascity/builder; gc calls:\n%s", got, logged)
		}
		if got := readSeq(t, stateDir); got != "5" {
			t.Fatalf("seq mark = %q, want 5", got)
		}

		// Second run over the same events: the seq cut alone must suppress
		// the nudge, so drop the dedup state that would otherwise mask it.
		if err := os.Remove(filepath.Join(stateDir, "nudge-on-route-state.json")); err != nil {
			t.Fatalf("remove dedup state: %v", err)
		}
		run(t, binDir, stateDir)
		if got, logged := countNudges(t, logPath); got != 1 {
			t.Fatalf("nudges after rerun = %d, want still 1; gc calls:\n%s", got, logged)
		}
	})

	t.Run("routing at or below the persisted mark is skipped", func(t *testing.T) {
		// The unrouted seq 10 keeps the log head at the mark, so this is the
		// seq cut and not the backwards-seq reset.
		binDir, logPath, stateDir := setup(t, "10",
			`{"seq":7,"type":"bead.updated","actor":"gc","subject":"ga-old","payload":{"bead":{"id":"ga-old","status":"open","metadata":{"gc.routed_to":"gascity/builder"}}}}`,
			`{"seq":10,"type":"bead.updated","actor":"gc","subject":"ga-x","payload":{"bead":{"id":"ga-x","status":"open","metadata":{}}}}`)
		run(t, binDir, stateDir)
		if got, logged := countNudges(t, logPath); got != 0 {
			t.Fatalf("nudges = %d, want 0 for seq 7 <= mark 10; gc calls:\n%s", got, logged)
		}
	})

	t.Run("non-bead event with a routing-shaped payload is ignored", func(t *testing.T) {
		binDir, logPath, stateDir := setup(t, "",
			`{"seq":3,"type":"session.started","actor":"gc","subject":"ga-s","payload":{"bead":{"id":"ga-s","metadata":{"gc.routed_to":"gascity/builder"}}}}`)
		run(t, binDir, stateDir)
		if got, logged := countNudges(t, logPath); got != 0 {
			t.Fatalf("nudges = %d, want 0 for a session.started event; gc calls:\n%s", got, logged)
		}
	})

	t.Run("mark above the log head is reset", func(t *testing.T) {
		binDir, logPath, stateDir := setup(t, "1000",
			`{"seq":3,"type":"bead.updated","actor":"gc","subject":"ga-r","payload":{"bead":{"id":"ga-r","status":"open","metadata":{"gc.routed_to":"gascity/builder"}}}}`)
		run(t, binDir, stateDir)
		if got, logged := countNudges(t, logPath); got != 1 || countNudgesTo(t, logPath, "gascity/builder") != 1 {
			t.Fatalf("nudges = %d, want exactly 1 to gascity/builder after reset; gc calls:\n%s", got, logged)
		}
		if got := readSeq(t, stateDir); got != "3" {
			t.Fatalf("seq mark = %q, want 3 after reset", got)
		}
	})
}

// routeEvent is one bead.updated routing in the nested payload shape.
func routeEvent(seq int, id, target string) string {
	return fmt.Sprintf(`{"seq":%d,"type":"bead.updated","payload":{"bead":{"id":%q,"status":"open","metadata":{"gc.routed_to":%q}}}}`, seq, id, target)
}

// sessionsJSON is a gc session list payload. Names are active member session names.
func sessionsJSON(names ...string) string {
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = `{"name":"` + name + `"}`
	}
	return `{"sessions":[` + strings.Join(parts, ",") + `]}`
}

// gcSessionsFake is a gc shim body: events come from eventsPath, session list
// prints sessions (or exits 1 when listFails), and session nudge succeeds.
func gcSessionsFake(eventsPath, sessions string, listFails bool) string {
	list := "printf '%s\\n' '" + sessions + "'"
	if listFails {
		list = "exit 1"
	}
	return `case "$1" in
events) cat '` + eventsPath + `' ;;
session)
  if [ "$2" = list ]; then
    ` + list + `
  fi
  ;;
esac
exit 0
`
}

func countGCPrefix(t *testing.T, logPath, prefix string) int {
	t.Helper()
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	n := 0
	for _, line := range strings.Split(string(logged), "\n") {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

// TestNudgeOnRoutePoolBranches covers direct fallback and cached lookups.
func TestNudgeOnRoutePoolBranches(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available; nudge-on-route.sh requires it")
	}

	const target = "city/workers"

	run := func(t *testing.T, events []string, sessions string, listFails bool) (logPath, stateDir string) {
		t.Helper()
		dir := t.TempDir()
		eventsPath := filepath.Join(dir, "events.jsonl")
		if err := os.WriteFile(eventsPath, []byte(strings.Join(events, "\n")+"\n"), 0o644); err != nil {
			t.Fatalf("write events: %v", err)
		}
		var binDir string
		binDir, logPath = fakeGCBin(t, gcSessionsFake(eventsPath, sessions, listFails))
		stateDir = filepath.Join(dir, "state")
		out, err := runPackScript(t, nudgeOnRouteScriptPath, binDir, nudgeOnRouteEnvKeys,
			[]string{"GC_PACK_STATE_DIR=" + stateDir})
		if err != nil {
			t.Fatalf("nudge-on-route.sh failed: %v\n%s", err, out)
		}
		return logPath, stateDir
	}
	readSeq := func(t *testing.T, stateDir string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(stateDir, "nudge-on-route-seq"))
		if err != nil {
			t.Fatalf("read seq mark: %v", err)
		}
		return strings.TrimSpace(string(data))
	}
	stateHas := func(t *testing.T, stateDir, key string) bool {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(stateDir, "nudge-on-route-state.json"))
		if err != nil {
			t.Fatalf("read state: %v", err)
		}
		return strings.Contains(string(data), `"`+key+`"`)
	}

	t.Run("one member is nudged by name", func(t *testing.T) {
		logPath, stateDir := run(t, []string{routeEvent(4, "work-a", target)}, sessionsJSON("slot-1"), false)
		if got, logged := countNudges(t, logPath); got != 1 || countNudgesTo(t, logPath, "slot-1") != 1 {
			t.Fatalf("nudges = %d, want 1 to slot-1; gc calls:\n%s", got, logged)
		}
		if countNudgesTo(t, logPath, target) != 0 {
			t.Fatal("nudged the pool target instead of its only member")
		}
		if !stateHas(t, stateDir, "work-a|"+target) {
			t.Fatal("pair was not recorded")
		}
	})

	t.Run("named seat is nudged directly", func(t *testing.T) {
		const seat = "city/builder"
		logPath, stateDir := run(t, []string{routeEvent(2, "work-a", seat)}, sessionsJSON(), false)
		if got, logged := countNudges(t, logPath); got != 1 || countNudgesTo(t, logPath, seat) != 1 {
			t.Fatalf("nudges = %d, want 1 to %s; gc calls:\n%s", got, seat, logged)
		}
		if !stateHas(t, stateDir, "work-a|"+seat) {
			t.Fatal("pair was not recorded")
		}
	})

	t.Run("two routings to one target look it up once", func(t *testing.T) {
		logPath, stateDir := run(t, []string{
			routeEvent(3, "work-a", target),
			routeEvent(8, "work-b", target),
		}, sessionsJSON("slot-1"), false)
		if got := countGCPrefix(t, logPath, "gc session list "); got != 1 {
			logged, _ := os.ReadFile(logPath)
			t.Fatalf("session list calls = %d, want 1; gc calls:\n%s", got, logged)
		}
		if got, logged := countNudges(t, logPath); got != 1 || countNudgesTo(t, logPath, "slot-1") != 1 {
			t.Fatalf("nudges = %d, want 1 to slot-1 for two routings; gc calls:\n%s", got, logged)
		}
		if !stateHas(t, stateDir, "work-a|"+target) || !stateHas(t, stateDir, "work-b|"+target) {
			t.Fatal("both pairs should be recorded")
		}
		if got := readSeq(t, stateDir); got != "8" {
			t.Fatalf("seq mark = %q, want 8", got)
		}
	})

	t.Run("failed lookup nudges the target directly", func(t *testing.T) {
		logPath, stateDir := run(t, []string{routeEvent(6, "work-a", target)}, "", true)
		if got, logged := countNudges(t, logPath); got != 1 || countNudgesTo(t, logPath, target) != 1 {
			t.Fatalf("nudges = %d, want 1 direct nudge to %s; gc calls:\n%s", got, target, logged)
		}
		if !stateHas(t, stateDir, "work-a|"+target) {
			t.Fatal("a successful direct nudge should record the pair")
		}
		if got := readSeq(t, stateDir); got != "6" {
			t.Fatalf("seq mark = %q, want 6", got)
		}
	})

	t.Run("unreadable lookup nudges the target directly", func(t *testing.T) {
		logPath, _ := run(t, []string{routeEvent(6, "work-a", target)}, "not-json", false)
		if got, logged := countNudges(t, logPath); got != 1 || countNudgesTo(t, logPath, target) != 1 {
			t.Fatalf("nudges = %d, want 1 direct nudge to %s; gc calls:\n%s", got, target, logged)
		}
	})
}

func TestNudgeOnRouteOldestPoolMember(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available")
	}
	dir := t.TempDir()
	events := filepath.Join(dir, "events")
	if err := os.WriteFile(events, []byte(routeEvent(1, "work-a", "city/workers")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sessions := `{"sessions":[{"name":"new","last_active":"2026-12-29T10:00:00Z"},{"name":"old","last_active":"2026-12-29T09:00:00Z"}]}`
	bin, log := fakeGCBin(t, gcSessionsFake(events, sessions, false))
	out, err := runPackScript(t, nudgeOnRouteScriptPath, bin, nudgeOnRouteEnvKeys, []string{"GC_PACK_STATE_DIR=" + filepath.Join(dir, "state")})
	if err != nil {
		t.Fatalf("script: %v: %s", err, out)
	}
	if got, calls := countNudges(t, log); got != 1 || countNudgesTo(t, log, "old") != 1 || !strings.Contains(calls, "--delivery=wait-idle") {
		t.Fatalf("want one wait-idle nudge to old, got %d: %s", got, calls)
	}
}

func TestNudgeOnRoutePoolSelection(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available")
	}
	const target = "city/workers"
	cases := []struct {
		name, sessions string
		events         []string
		want           []string
		fail           bool
	}{
		{"quiet before recent", `[{"name":"busy","last_active":"2026-12-29T16:00:00Z"},{"name":"quiet","last_active":"2026-12-29T15:00:00Z"}]`, []string{"a"}, []string{"quiet"}, false},
		{"each member is nudged once", `[{"name":"b","last_active":"2026-12-29T15:00:00Z"},{"name":"a","last_active":"2026-12-29T15:00:00Z"}]`, []string{"a", "b", "c"}, []string{"a", "b"}, false},
		{"missing activity last", `[{"name":"missing"},{"name":"known","last_active":"2026-12-29T15:00:00Z"}]`, []string{"a", "b"}, []string{"known", "missing"}, false},
		{"all recent", `[{"name":"a","last_active":"2026-12-29T16:00:01Z"},{"name":"b","last_active":"2026-12-29T16:00:02Z"}]`, []string{"a"}, []string{"a"}, false},
		{"nudge fails", `[{"name":"a","last_active":"2026-12-29T15:00:00Z"},{"name":"b","last_active":"2026-12-29T16:00:00Z"}]`, []string{"a"}, []string{"a"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var events []string
			for i, id := range tc.events {
				events = append(events, routeEvent(i+1, id, target))
			}
			path := filepath.Join(dir, "events")
			if err := os.WriteFile(path, []byte(strings.Join(events, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			body := gcSessionsFake(path, `{"sessions":`+tc.sessions+`}`, false)
			if tc.fail {
				body = strings.Replace(body, "session)\n", "session)\n  if [ \"$2\" = nudge ]; then exit 1; fi\n", 1)
			}
			bin, log := fakeGCBin(t, body)
			state := filepath.Join(dir, "state")
			out, err := runPackScript(t, nudgeOnRouteScriptPath, bin, nudgeOnRouteEnvKeys, []string{"GC_PACK_STATE_DIR=" + state})
			if err != nil {
				t.Fatalf("script: %v: %s", err, out)
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			var nudges []string
			for _, line := range strings.Split(string(calls), "\n") {
				if strings.HasPrefix(line, "gc session nudge ") {
					nudges = append(nudges, line)
				}
			}
			if len(nudges) != len(tc.want) {
				t.Fatalf("nudges: %v", nudges)
			}
			for i, name := range tc.want {
				if !strings.HasPrefix(nudges[i], "gc session nudge "+name+" ") || !strings.Contains(nudges[i], "--delivery=wait-idle") {
					t.Errorf("nudge %d: %s", i, nudges[i])
				}
			}
			if countGCPrefix(t, log, "gc session list ") != 1 {
				t.Errorf("expected one lookup: %s", calls)
			}
			data, err := os.ReadFile(filepath.Join(state, "nudge-on-route-state.json"))
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range tc.events {
				if got := strings.Contains(string(data), `"`+id+"|"+target+`"`); got == tc.fail {
					t.Errorf("pair %s recorded=%v, nudge failure=%v", id, got, tc.fail)
				}
			}
		})
	}
}

func TestNudgeOnRouteAtMostOncePerMemberPerRun(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available")
	}

	t.Run("excess routings are handled after the only member is nudged", func(t *testing.T) {
		const target = "city/workers"
		dir := t.TempDir()
		eventsPath := filepath.Join(dir, "events")
		events := []string{
			routeEvent(1, "ga-a", target),
			routeEvent(2, "ga-b", target),
			routeEvent(3, "ga-c", target),
		}
		if err := os.WriteFile(eventsPath, []byte(strings.Join(events, "\n")+"\n"), 0o644); err != nil {
			t.Fatalf("write events: %v", err)
		}
		binDir, logPath := fakeGCBin(t, gcSessionsFake(eventsPath, sessionsJSON("slot-1"), false))
		stateDir := filepath.Join(dir, "state")

		out, err := runPackScript(t, nudgeOnRouteScriptPath, binDir, nudgeOnRouteEnvKeys,
			[]string{"GC_PACK_STATE_DIR=" + stateDir})
		if err != nil {
			t.Fatalf("nudge-on-route.sh failed: %v\n%s", err, out)
		}
		if got := countGCPrefix(t, logPath, "gc session nudge "); got != 1 {
			t.Fatalf("successful nudge attempts = %d, want 1 for one member and three routings", got)
		}
		state, err := os.ReadFile(filepath.Join(stateDir, "nudge-on-route-state.json"))
		if err != nil {
			t.Fatalf("read dedup state: %v", err)
		}
		for _, bead := range []string{"ga-a", "ga-b", "ga-c"} {
			if !strings.Contains(string(state), `"`+bead+"|"+target+`"`) {
				t.Errorf("routing %s was not handled: %s", bead, state)
			}
		}
	})

	t.Run("900 routings across 27 targets nudge each member or empty target once", func(t *testing.T) {
		const (
			targetCount       = 27
			routingCount      = 900
			memberTargetCount = 13
		)
		dir := t.TempDir()
		eventsPath := filepath.Join(dir, "events")
		events := make([]string, 0, routingCount)
		for i := 0; i < routingCount; i++ {
			target := fmt.Sprintf("city/pool-%02d", i%targetCount)
			events = append(events, routeEvent(i+1, fmt.Sprintf("ga-%03d", i), target))
		}
		if err := os.WriteFile(eventsPath, []byte(strings.Join(events, "\n")+"\n"), 0o644); err != nil {
			t.Fatalf("write events: %v", err)
		}

		var memberCases []string
		for i := 0; i < memberTargetCount; i++ {
			memberCases = append(memberCases, fmt.Sprintf("city/pool-%02d", i))
		}
		body := "case \"$1\" in\nevents) cat '" + eventsPath + "' ;;\nsession)\n  if [ \"$2\" = list ]; then\n    case \"$7\" in\n      " + strings.Join(memberCases, "|") + ") printf '{\"sessions\":[{\"name\":\"member-%s\"}]}\\n' \"$7\" ;;\n      *) printf '{\"sessions\":[]}\\n' ;;\n    esac\n  fi\n  ;;\nesac\nexit 0\n"
		binDir, logPath := fakeGCBin(t, body)
		stateDir := filepath.Join(dir, "state")

		out, err := runPackScript(t, nudgeOnRouteScriptPath, binDir, nudgeOnRouteEnvKeys,
			[]string{"GC_PACK_STATE_DIR=" + stateDir})
		if err != nil {
			t.Fatalf("nudge-on-route.sh failed: %v\n%s", err, out)
		}
		if got := countGCPrefix(t, logPath, "gc session list "); got != targetCount {
			t.Fatalf("session lookups = %d, want one per target (%d)", got, targetCount)
		}
		if got, _ := countNudges(t, logPath); got != targetCount {
			t.Fatalf("successful nudge attempts = %d, want one per target (%d)", got, targetCount)
		}
		for i := 0; i < targetCount; i++ {
			target := fmt.Sprintf("city/pool-%02d", i)
			destination := target
			if i < memberTargetCount {
				destination = "member-" + target
			}
			if got := countNudgesTo(t, logPath, destination); got != 1 {
				t.Errorf("nudges to %s = %d, want exactly 1", destination, got)
			}
		}
		state, err := os.ReadFile(filepath.Join(stateDir, "nudge-on-route-state.json"))
		if err != nil {
			t.Fatalf("read dedup state: %v", err)
		}
		if got := strings.Count(string(state), "|city/pool-"); got != routingCount {
			t.Fatalf("handled routing entries = %d, want %d", got, routingCount)
		}
	})
}

func TestNudgeOnRouteFailedNudgeIsRetriedNextRun(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available")
	}

	const (
		target = "city/workers"
		bead   = "ga-retry"
	)
	dir := t.TempDir()
	eventsPath := filepath.Join(dir, "events")
	failMarker := filepath.Join(dir, "first-nudge-failed")
	if err := os.WriteFile(eventsPath, []byte(routeEvent(1, bead, target)+"\n"), 0o644); err != nil {
		t.Fatalf("write first-run events: %v", err)
	}
	body := "case \"$1\" in\nevents) cat '" + eventsPath + "' ;;\nsession)\n  if [ \"$2\" = list ]; then printf '%s\\n' '" + sessionsJSON("slot-1") + "'; fi\n  if [ \"$2\" = nudge ] && [ ! -e '" + failMarker + "' ]; then : > '" + failMarker + "'; exit 1; fi\n  ;;\nesac\nexit 0\n"
	binDir, logPath := fakeGCBin(t, body)
	stateDir := filepath.Join(dir, "state")
	run := func() {
		t.Helper()
		out, err := runPackScript(t, nudgeOnRouteScriptPath, binDir, nudgeOnRouteEnvKeys,
			[]string{"GC_PACK_STATE_DIR=" + stateDir})
		if err != nil {
			t.Fatalf("nudge-on-route.sh failed: %v\n%s", err, out)
		}
	}

	run()
	statePath := filepath.Join(stateDir, "nudge-on-route-state.json")
	state, err := os.ReadFile(statePath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read first-run dedup state: %v", err)
	}
	if strings.Contains(string(state), `"`+bead+"|"+target+`"`) {
		t.Fatal("failed first nudge was recorded as handled")
	}
	if err := os.WriteFile(eventsPath, []byte(strings.Join([]string{
		routeEvent(1, bead, target),
		routeEvent(2, bead, target),
	}, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write retry events: %v", err)
	}
	run()

	if got := countGCPrefix(t, logPath, "gc session nudge slot-1 "); got != 2 {
		t.Fatalf("nudge attempts across runs = %d, want failed first attempt and successful retry", got)
	}
	state, err = os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read retry dedup state: %v", err)
	}
	if !strings.Contains(string(state), `"`+bead+"|"+target+`"`) {
		t.Fatalf("successful retry was not recorded: %s", state)
	}
	seq, err := os.ReadFile(filepath.Join(stateDir, "nudge-on-route-seq"))
	if err != nil || strings.TrimSpace(string(seq)) != "2" {
		t.Fatalf("seq mark after retry = %q, %v; want 2", strings.TrimSpace(string(seq)), err)
	}
}

// TestNudgeOnRouteFailedMemberIsNotTriedAgainInTheSameRun covers a burst of
// routings to a pool nobody can be reached in, for example because its sessions
// are still starting: one failed nudge per member, not one per routing.
func TestNudgeOnRouteFailedMemberIsNotTriedAgainInTheSameRun(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available")
	}

	const target = "city/workers"
	for _, tc := range []struct {
		name     string
		sessions string
		attempts []string
		handled  []string
	}{
		{"target without members", `{"sessions":[]}`, []string{target}, nil},
		{"one member fails, the other is told", sessionsJSON("broken", "works"), []string{"broken", "works"}, []string{"b", "c", "d"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			eventsPath := filepath.Join(dir, "events")
			var events []string
			for i, bead := range []string{"a", "b", "c", "d"} {
				events = append(events, routeEvent(i+1, bead, target))
			}
			if err := os.WriteFile(eventsPath, []byte(strings.Join(events, "\n")+"\n"), 0o644); err != nil {
				t.Fatalf("write events: %v", err)
			}
			body := "case \"$1 $2\" in\nevents*) cat '" + eventsPath + "' ;;\n'session list') printf '%s\\n' '" + tc.sessions + "' ;;\n'session nudge') [ \"$3\" = works ] || exit 1 ;;\nesac\nexit 0\n"
			binDir, logPath := fakeGCBin(t, body)
			stateDir := filepath.Join(dir, "state")
			if out, err := runPackScript(t, nudgeOnRouteScriptPath, binDir, nudgeOnRouteEnvKeys,
				[]string{"GC_PACK_STATE_DIR=" + stateDir}); err != nil {
				t.Fatalf("nudge-on-route.sh failed: %v\n%s", err, out)
			}

			if got, logged := countNudges(t, logPath); got != len(tc.attempts) {
				t.Fatalf("nudge attempts = %d, want %d; gc calls:\n%s", got, len(tc.attempts), logged)
			}
			for _, member := range tc.attempts {
				if got := countNudgesTo(t, logPath, member); got != 1 {
					t.Errorf("nudge attempts to %s = %d, want 1", member, got)
				}
			}
			state, err := os.ReadFile(filepath.Join(stateDir, "nudge-on-route-state.json"))
			if err != nil {
				t.Fatalf("read dedup state: %v", err)
			}
			for _, bead := range []string{"a", "b", "c", "d"} {
				if got, want := strings.Contains(string(state), `"`+bead+"|"+target+`"`), slices.Contains(tc.handled, bead); got != want {
					t.Errorf("routing %s recorded = %v, want %v", bead, got, want)
				}
			}
		})
	}
}
