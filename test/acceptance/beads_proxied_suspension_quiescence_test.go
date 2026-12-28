//go:build acceptance_a

// Suspension is quiescence: a suspended rig, and every scope of a suspended
// city, gets no bd call from gc at all — no cache scan, no order sweep, no
// health ping, no maintenance order — and its bd-owned proxy and Dolt child are
// stopped on suspend, the same `bd dolt stop` gc stop runs last. Measured
// through a BD_BIN shim that records every fork with the scope it targeted,
// over a window long enough for every periodic backstop to come round.
//
// A suspended city waits for its in-flight order runs before it stops its
// pairs, so the city row's drain already covers them. A rig suspended on its
// own is retired without that wait, and an order script reads the rig list once,
// when it starts. So the rig row settles the runs in flight before it measures.
package acceptance_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/events"
	helpers "github.com/gastownhall/gascity/test/acceptance/helpers"
)

// realQuiescenceWindow is long enough for every periodic backstop that
// touches a scope on a running city (the 30s beads-health, the 1m
// order-tracking sweep, the controller's reconcile and demand passes) to come
// round several times.
const realQuiescenceWindow = 3 * time.Minute

// backstopSpeedup is the factor this test runs under: clock.BackstopSpeedupEnv
// parsed the way a test-hooks gc parses it, or 1 when unset. Bazel's PR
// targets set it (and run the testhooks-stamped gc); the nightly
// *_realtime_test targets leave it unset and run the real three minutes.
func backstopSpeedup() int {
	n, _, ok := clock.ParseBackstopSpeedup(os.Getenv(clock.BackstopSpeedupEnv))
	if !ok {
		return 1
	}
	return n
}

// quiescenceWindow is realQuiescenceWindow divided by backstopSpeedup. gc
// divides the backstop cadences that go through clock.Backstop (listed in
// clock.BackstopSpeedupEnv's doc) by the same factor, so each of those still
// comes round as many times inside the window. A cadence outside that list
// keeps its real period and comes round fewer times; the nightly
// *_realtime_test targets, which run the full window, cover it.
func quiescenceWindow() time.Duration { return realQuiescenceWindow / time.Duration(backstopSpeedup()) }

// forwardBackstopSpeedup hands this process's clock.BackstopSpeedupEnv, if
// any, to the gc processes env starts (the supervisor and its controller
// inherit it), so the window and gc's divided cadences shrink together. Those
// backstops come round as many times in the shortened window as in the real
// one only if gc really divided them, so with a factor above 1 it requires
// gc's active-hook notice: a gc without test hooks ignores the variable and
// fails the test here.
func forwardBackstopSpeedup(t *testing.T, env *helpers.Env) *helpers.Env {
	t.Helper()
	v, ok := os.LookupEnv(clock.BackstopSpeedupEnv)
	if !ok {
		return env.Without(clock.BackstopSpeedupEnv)
	}
	env = env.With(clock.BackstopSpeedupEnv, v)
	if backstopSpeedup() > 1 {
		_, stderr, _ := helpers.RunGCStreams(env, "", "version")
		if !strings.Contains(stderr, clock.BackstopActiveNotice) {
			t.Fatalf("%s=%s but gc did not report %q (a gc without test hooks ignores it, so its backstops would come round "+
				"fewer times in the shortened window); gc stderr:\n%s", clock.BackstopSpeedupEnv, v, clock.BackstopActiveNotice, stderr)
		}
	}
	return env
}

// minLiveCityCalls is the fewest bd calls the suspended-rig row expects its
// running, unsuspended city to get over the window. The backstops whose visits
// to the rig the row counts visit the city too; a city they left alone would
// make the rig's zero vacuous. beads-health alone comes round six times in
// realQuiescenceWindow, and as often in the divided window under a speedup.
const minLiveCityCalls = 3

// suspendDrainWait bounds how long a suspend takes to reach quiescence: the
// controller stops the suspended scope's sessions over its next ticks, then
// stops the scope's bd pair.
const suspendDrainWait = 3 * time.Minute

// realPatrolInterval is the controller's tick: the default daemon
// patrol_interval, which a test-hooks gc divides by backstopSpeedup like the
// other backstops (config.DaemonConfig.PatrolIntervalDuration).
const realPatrolInterval = 30 * time.Second

// settleQuietPeriod is how long a suspended rig must go untouched, with its
// pair down, before its row starts measuring: two controller ticks. The
// controller stops a suspended rig's pair whenever it finds it running
// (cmd/gc/beads_quiescence.go, tickRetireSuspendedRigScopes), so a late read
// from an order run that listed the rigs before the suspension restarts the
// pair, and a convergence stop follows within a tick or two.
func settleQuietPeriod() time.Duration {
	return 2 * realPatrolInterval / time.Duration(backstopSpeedup())
}

// waitForQuietScope returns once no bd call has targeted root for a whole
// settleQuietPeriod and no bd proxy or Dolt server runs under it. The shim's
// log then holds only that quiet period. A late read and the convergence stop
// that undoes it land while it waits, before the row's window, so the window
// measures what gc does to a scope that has gone quiet. It fails the test if
// root has not gone quiet by timeout.
func waitForQuietScope(t *testing.T, shim *scopeRecordingBD, root string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	quiet := settleQuietPeriod()
	for {
		if leaked := waitForNoDoltProcesses(t, root, time.Until(deadline)); len(leaked) > 0 {
			t.Fatalf("the suspended scope's pair is still running:\n%s", strings.Join(leaked, "\n"))
		}
		shim.reset(t)
		time.Sleep(quiet)
		calls := shim.callsUnder(t, root)
		if len(calls) == 0 && len(doltProcessesUnder(t, root)) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the suspended scope did not go quiet for %s within %s; calls in the last period:\n%s", quiet, timeout, strings.Join(calls, "\n"))
		}
		t.Logf("the suspended scope was touched while it settled (a late read and the convergence stop that undoes it); settling again:\n%s", strings.Join(calls, "\n"))
	}
}

// orderSettleWait bounds how long the order runs in flight at a suspension have
// to finish.
const orderSettleWait = 3 * time.Minute

// eventsListLimit is the most events one `gc events` list returns
// (cityEventsPageLimit in cmd/gc), the newest ones.
const eventsListLimit = 500

// orderLifecycleEvent is one order.fired, order.completed or order.failed event.
type orderLifecycleEvent struct {
	Seq     uint64 `json:"seq"`
	Type    string `json:"type"`
	Subject string `json:"subject"`
}

// orderRunsInFlightAt returns, sorted, the orders whose last lifecycle event up
// to head is order.fired.
func orderRunsInFlightAt(all []orderLifecycleEvent, head uint64) []string {
	last := make(map[string]orderLifecycleEvent)
	for _, e := range all {
		if e.Seq <= head && e.Seq >= last[e.Subject].Seq {
			last[e.Subject] = e
		}
	}
	var inFlight []string
	for subject, e := range last {
		if e.Type == events.OrderFired {
			inFlight = append(inFlight, subject)
		}
	}
	slices.Sort(inFlight)
	return inFlight
}

// eventsHead returns the city's newest event seq.
func eventsHead(t *testing.T, city *helpers.City) uint64 {
	t.Helper()
	out, err := city.GCStdout("events", "--seq")
	if err != nil {
		t.Fatalf("gc events --seq: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	head, err := strconv.ParseUint(strings.TrimSpace(lines[len(lines)-1]), 10, 64)
	if err != nil {
		t.Fatalf("gc events --seq: %v\n%s", err, out)
	}
	return head
}

// orderLifecycleEvents lists the city's order lifecycle events, one type per
// call. It fails the test on a full list, which may have dropped older events.
func orderLifecycleEvents(t *testing.T, city *helpers.City) []orderLifecycleEvent {
	t.Helper()
	var all []orderLifecycleEvent
	for _, eventType := range []string{events.OrderFired, events.OrderCompleted, events.OrderFailed} {
		out, err := city.GCStdout("events", "--type", eventType)
		if err != nil {
			t.Fatalf("gc events --type %s: %v\n%s", eventType, err, out)
		}
		listed := 0
		for _, line := range strings.Split(out, "\n") {
			if !strings.HasPrefix(line, "{") {
				continue
			}
			var e orderLifecycleEvent
			if err := json.Unmarshal([]byte(line), &e); err != nil {
				t.Fatalf("gc events --type %s: %v\n%s", eventType, err, line)
			}
			all = append(all, e)
			listed++
		}
		if listed >= eventsListLimit {
			t.Fatalf("gc events --type %s returned %d events, a full list: older ones may be missing", eventType, listed)
		}
	}
	return all
}

// settleOrderRuns waits until every order run in flight at head has completed or
// failed. It reads only the order lifecycle events, and fails the test if one of
// those reads forks bd.
func settleOrderRuns(t *testing.T, city *helpers.City, shim *scopeRecordingBD, head uint64, budget time.Duration) {
	t.Helper()
	before := len(shim.callsUnder(t, ""))
	start := time.Now()
	inFlight := orderRunsInFlightAt(orderLifecycleEvents(t, city), head)
	pending := slices.Clone(inFlight)
	if !city.WaitForCondition(func() bool {
		all := orderLifecycleEvents(t, city)
		pending = slices.DeleteFunc(pending, func(subject string) bool {
			return slices.ContainsFunc(all, func(e orderLifecycleEvent) bool {
				return e.Subject == subject && e.Seq > head && (e.Type == events.OrderCompleted || e.Type == events.OrderFailed)
			})
		})
		return len(pending) == 0
	}, budget) {
		t.Fatalf("order runs in flight at seq %d did not finish within %s: %s", head, budget, strings.Join(pending, ", "))
	}
	// The running city, and the runs being waited for, make bd calls of their
	// own, so only the calls under the settle's own reads are held to none.
	calls := shim.callsUnder(t, "")
	for _, call := range calls[before:] {
		if _, callers, _ := strings.Cut(call, " callers="); strings.Contains(callers, " events --") {
			t.Fatalf("reading the order events forked bd:\n%s", call)
		}
	}
	t.Logf("settle: %d in flight at seq %d [%s], waited %s; shim calls %d -> %d, none from the settle's reads",
		len(inFlight), head, strings.Join(inFlight, ", "), time.Since(start).Round(time.Millisecond), before, len(calls))
}

// scopeRecordingBD is a BD_BIN shim that records, per fork, the scope it
// targets (BEADS_DIR and the working directory), its argv, when it ran and
// the processes that called it, then execs the real bd.
type scopeRecordingBD struct {
	path    string
	logPath string
}

func newScopeRecordingBD(t *testing.T, realBD string) *scopeRecordingBD {
	t.Helper()
	dir := filepath.Join(helpers.TempDir(t), "scope-recording-bd")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r := &scopeRecordingBD{path: filepath.Join(dir, "bd"), logPath: filepath.Join(dir, "calls.log")}
	script := fmt.Sprintf(`#!/bin/sh
# The calling process chain (parent, grandparent, great-grandparent) names
# whatever made a call the row did not expect.
callers=""
pid=$PPID
for _ in 1 2 3; do
	case "$pid" in ''|0|1) break ;; esac
	callers="$callers [$(ps -o args= -p "$pid" 2>/dev/null | cut -c1-200)]"
	pid=$(ps -o ppid= -p "$pid" 2>/dev/null | tr -d ' ')
done
# One record per line, newlines folded: a multi-line argument (a wrapped SQL
# query) would otherwise spill the rest of the record, callers included, onto
# lines callsUnder cannot attribute to any scope.
record=$(printf 'ts=%%s beads_dir=%%s pwd=%%s argv=%%s callers=%%s' "$(date +%%s)" "${BEADS_DIR:-}" "$(pwd)" "$*" "$callers" | tr '\n\r' '  ')
printf '%%s\n' "$record" >>%s 2>/dev/null || true
exec %s "$@"
`, shellQuoteArg(r.logPath), shellQuoteArg(realBD))
	if err := os.WriteFile(r.path, []byte(script), 0o755); err != nil { //nolint:gosec // the shim must be executable
		t.Fatal(err)
	}
	return r
}

func shellQuoteArg(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// reset forgets every call recorded so far.
func (r *scopeRecordingBD) reset(t *testing.T) {
	t.Helper()
	if err := os.Remove(r.logPath); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// callsUnder returns the recorded calls that targeted a scope under root.
func (r *scopeRecordingBD) callsUnder(t *testing.T, root string) []string {
	t.Helper()
	data, err := os.ReadFile(r.logPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var hits []string
	for _, line := range strings.Split(string(data), "\n") {
		// The callers only explain a call; the scope is what it targeted.
		target, _, _ := strings.Cut(line, " callers=")
		// A call that names its store in BEADS_DIR targets that store, even
		// when its arguments mention another scope's path: the reaper's
		// escalation bead, created in the city's store, quotes a rig's
		// errors, paths included.
		if _, rest, ok := strings.Cut(target, " beads_dir="); ok {
			if dir, _, _ := strings.Cut(rest, " pwd="); dir != "" {
				target = dir
			}
		}
		if line != "" && strings.Contains(target, root) {
			hits = append(hits, line)
		}
	}
	return hits
}

// runEveryCityOrder runs each city-level order once with `gc order run`, all
// at once (one after another they took half a minute), and returns their
// names. A failing order fails the test: an order that stopped short never
// reached the scopes it would touch, so the caller's assertion on which scopes
// the orders touched would pass without measuring it.
func runEveryCityOrder(t *testing.T, city *helpers.City) []string {
	t.Helper()
	out, err := city.GCStdout("order", "list", "--json")
	if err != nil {
		t.Fatalf("gc order list --json: %v\n%s", err, out)
	}
	var list struct {
		Orders []struct {
			Name string `json:"name"`
			Rig  string `json:"rig"`
		} `json:"orders"`
	}
	lastJSONLine(t, out, &list)
	var ran []string
	var wg sync.WaitGroup
	for _, order := range list.Orders {
		if order.Rig != "" {
			continue
		}
		ran = append(ran, order.Name)
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if out, err := city.GC("order", "run", name); err != nil {
				t.Errorf("gc order run %s: %v\n%s", name, err, out)
			}
		}(order.Name)
	}
	wg.Wait()
	if len(ran) == 0 {
		t.Fatal("the city has no city-level orders to run")
	}
	return ran
}

// quiescenceCity is a running city with one rig, both bd-owned proxied
// scopes with their pairs up, whose bd forks go through a scopeRecordingBD.
type quiescenceCity struct {
	city    *helpers.City
	rigDir  string
	rigName string
	shim    *scopeRecordingBD
}

// newQuiescenceCity starts the city each suspension row measures. Each row
// gets its own: the two quiescence windows are minutes of waiting each, and
// as independent top-level tests the sharded Bazel lane runs them at once.
func newQuiescenceCity(t *testing.T) *quiescenceCity {
	t.Helper()
	// Multi-minute quiescence windows over a running city: not Tier A smoke
	// material. Bazel's acceptance lane sets the switch and runs each row as
	// a target of its own.
	helpers.RequireTopologyMatrix(t)
	bdPath, doltPath := requireProxiedTooling(t)
	env, wrappedBD := proxiedEnvWithBD(t, bdPath, doltPath)
	shim := newScopeRecordingBD(t, wrappedBD)
	env = forwardBackstopSpeedup(t, env.With("BD_BIN", shim.path))
	// The orders the rows run, and the controller's, call bare `gc` through
	// PATH: unless that gc is the binary under test, they never start or run
	// another gc, and a row measures nothing or the wrong binary.
	if err := helpers.VerifyPathGC(env); err != nil {
		t.Fatal(err)
	}

	city := helpers.NewCity(t, env)
	cityRoot := city.Dir
	rigDir := createGitRig(t)
	t.Cleanup(func() {
		// The city's own cleanups (helpers.City) have stopped it by now, so
		// only a pair still running calls for a further gc stop.
		stopIfPairsRemain(t, env, cityRoot, rigDir)
		helpers.RunGC(env, "", "supervisor", "stop", "--wait") //nolint:errcheck // best effort
		for _, root := range []string{cityRoot, rigDir} {
			if leaked := waitForNoDoltProcesses(t, root, 20*time.Second); len(leaked) > 0 {
				t.Errorf("processes under %s outlived the test:\n%s", root, strings.Join(leaked, "\n"))
			}
		}
	})
	city.Init("claude")
	city.RigAdd(rigDir, "")
	const rigName = "testrig"
	if len(doltProcessesUnder(t, rigDir)) == 0 {
		if out, err := city.GC("bd", "--rig", rigName, "list", "--json"); err != nil {
			t.Fatalf("gc bd --rig %s list: %v\n%s", rigName, err, out)
		}
	}
	return &quiescenceCity{city: city, rigDir: rigDir, rigName: rigName, shim: shim}
}

func TestProxiedSuspensionIsQuiescenceSuspendedRig(t *testing.T) {
	q := newQuiescenceCity(t)
	city, rigDir, rigName, shim := q.city, q.rigDir, q.rigName, q.shim

	if out, err := city.GC("rig", "suspend", rigName); err != nil {
		t.Fatalf("gc rig suspend: %v\n%s", err, out)
	}
	head := eventsHead(t, city)
	if leaked := waitForNoDoltProcesses(t, rigDir, suspendDrainWait); len(leaked) > 0 {
		t.Fatalf("the suspended rig's pair is still running:\n%s", strings.Join(leaked, "\n"))
	}
	// An order run that listed the rigs before the suspension can still visit
	// this one, and restart its pair. Wait out the runs in flight at head, then
	// for the controller's convergence stop to retire the pair again.
	settleOrderRuns(t, city, shim, head, orderSettleWait)
	drainStart := time.Now()
	if leaked := waitForNoDoltProcesses(t, rigDir, suspendDrainWait); len(leaked) > 0 {
		t.Fatalf("the suspended rig's pair is still running after its order runs finished:\n%s", strings.Join(leaked, "\n"))
	}
	t.Logf("second drain took %s", time.Since(drainStart).Round(time.Millisecond))
	// A late read that is not an order run can restart the pair too. The window
	// starts once the rig has gone quiet. The drain keeps its own budget, and
	// this wait gets three quiet periods on top of it, so late calls cannot
	// spend the drain's.
	waitForQuietScope(t, shim, rigDir, suspendDrainWait+3*settleQuietPeriod())
	start := time.Now()
	// Every city-level order once, so no order's cadence can hide a
	// visit to the suspended rig behind the window.
	ran := runEveryCityOrder(t, city)
	t.Logf("ran %d city-level orders in %s", len(ran), time.Since(start).Round(time.Second))
	window := quiescenceWindow()
	t.Logf("quiescence window %s (backstop speedup %d)", window, backstopSpeedup())
	// The window starts once the orders are done, so the periodic backstops
	// get all of it.
	cityCallsBefore := len(shim.callsUnder(t, city.Dir))
	time.Sleep(window)
	// The city itself is not suspended, so its controller keeps touching it
	// through the window: a city that went quiet would make the rig's zero
	// below vacuous.
	if n := len(shim.callsUnder(t, city.Dir)) - cityCallsBefore; n < minLiveCityCalls {
		t.Fatalf("gc touched the running city %d time(s) in the %s window, want at least %d: its periodic backstops did not run", n, window, minLiveCityCalls)
	} else {
		t.Logf("gc touched the running city %d time(s) in the %s window", n, window)
	}
	if calls := shim.callsUnder(t, rigDir); len(calls) > 0 {
		t.Fatalf("gc touched the suspended rig %d time(s) in %s (orders run: %s):\n%s", len(calls), time.Since(start).Round(time.Second), strings.Join(ran, ", "), strings.Join(calls, "\n"))
	}
	if started := doltProcessesUnder(t, rigDir); len(started) > 0 {
		t.Fatalf("the suspended rig's pair came back:\n%s", strings.Join(started, "\n"))
	}
	if out, err := city.GC("rig", "resume", rigName); err != nil {
		t.Fatalf("gc rig resume: %v\n%s", err, out)
	}
	if out, err := city.GC("bd", "--rig", rigName, "list", "--json"); err != nil {
		t.Fatalf("gc bd --rig %s list after resume: %v\n%s", rigName, err, out)
	}
}

func TestProxiedSuspensionIsQuiescenceSuspendedCity(t *testing.T) {
	q := newQuiescenceCity(t)
	city, rigDir, shim := q.city, q.rigDir, q.shim
	cityRoot := city.Dir

	if out, err := city.GC("suspend"); err != nil {
		t.Fatalf("gc suspend: %v\n%s", err, out)
	}
	// The controller stops the city's sessions first and only then the
	// pairs, so this waits for the whole drain.
	for _, root := range []string{cityRoot, rigDir} {
		if leaked := waitForNoDoltProcesses(t, root, suspendDrainWait); len(leaked) > 0 {
			sessions, _ := city.GC("session", "list")
			t.Fatalf("a suspended city's pair under %s is still running:\n%s\nsessions:\n%s", root, strings.Join(leaked, "\n"), sessions)
		}
	}
	shim.reset(t)
	window := quiescenceWindow()
	t.Logf("quiescence window %s (backstop speedup %d)", window, backstopSpeedup())
	time.Sleep(window)
	for _, root := range []string{cityRoot, rigDir} {
		if calls := shim.callsUnder(t, root); len(calls) > 0 {
			t.Errorf("gc touched %s %d time(s) in %s while the city was suspended:\n%s", root, len(calls), window, strings.Join(calls, "\n"))
		}
		if started := doltProcessesUnder(t, root); len(started) > 0 {
			t.Errorf("a pair under %s came back while the city was suspended:\n%s", root, strings.Join(started, "\n"))
		}
	}
	if out, err := city.GC("resume"); err != nil {
		t.Fatalf("gc resume: %v\n%s", err, out)
	}
	if out, err := city.GC("bd", "list", "--json"); err != nil {
		t.Fatalf("gc bd list after resume: %v\n%s", err, out)
	}
}
