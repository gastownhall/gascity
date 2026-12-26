//go:build integration

package conversationlane_test

// X6, fan-in (DES-O1 §7.7): many notice producers to one conversation. A
// keystroke runtime's boundary is the quiescence rule (3 s after its last
// activity), and a batch holds at most opjournal.MaxBatchOps notices, so one
// conversation drains at most about 33 notices a second: DES-O1's literal
// line (5,000 notices in 60 s with p99 <= 5 s) is out of reach for any
// keystroke runtime. CI asserts the line at a rate the boundary cadence
// admits: one injection per boundary, at most MaxBatchOps notices each, none
// lost, order kept, at 20 notices a second, and it reports the steady
// phase's latency against the cycle the boundary imposes (x6SteadyP99). Every
// run holds the stream's last injection to its own bound relative to the
// rest (x6DrainOver) and every notice to a stall ceiling (x6SteadyCeiling);
// the absolute p99 and max are wall clock on a shared executor, so they gate
// only under x6PerfEnv, which only the nightly X6 perf lane sets (#8240).
// GC_LANE_X6_FULL=1 runs the literal line and logs the measurement.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/opjournal"
)

// x6Principals are the fan-in producers.
var x6Principals = []string{"gc:x6-p0", "gc:x6-p1", "gc:x6-p2", "gc:x6-p3", "gc:x6-p4"}

// x6SteadyP99 and x6SteadyMax bound the steady phase's latency while its
// producers ring: DES-O1's p99 <= 5 s, and a max two seconds over it. A
// notice that arrives just after a Take waits for the runtime's next boundary
// (the 3 s quiescence after the delivery) and the next pass, which the next
// ring starts within 50 ms of the boundary, or the lane host's wake timed to
// the boundary when no ring is left: measured p99 3.2-3.6 s (max 3.2-4.0 s) with
// the phase alone in its process, which is why the phases run sequentially
// and X6 runs before its process's parallel tests (Bazel may still run other
// actions beside it on the same host). The link wait
// (opjournal.DefaultLinkWait) is not on this path: the lane city's runtime
// reports no turn source, so the executor links a delivery at once.
const (
	x6SteadyP99 = 5 * time.Second
	x6SteadyMax = 7 * time.Second
)

// x6DrainOver bounds the stream's last injection. Its notices arrive after
// the previous Take, while the runtime is busy, and the producers usually
// stop before its boundary comes: then no ring serves it, and the lane host
// wakes itself. A boundary whose only reason to be closed is the quiescence
// window names its deadline (opjournal.Probe.BoundaryAt, the last activity
// plus 3 s), and the wake is timed to it. The polling grid (its busy
// re-probe, laneBusyFirst = 2 s, DES-O1 §4.3, after the last ring and every
// 2 s after that; the anti-entropy scan; a ledger-feed poke) is the
// fallback, for a boundary that names no deadline, and a wake the host
// serves late lands up to one re-probe period after the boundary, by where
// the stream ended within the cycle, which host speed moves. The bound lets
// these notices wait one re-probe period, plus a second for that pass,
// longer than the rest. It is relative, so it scales with load; the
// absolute cap on a drained notice is x6SteadyCeiling on a default run, and
// x6SteadyMax + x6DrainOver (10 s) only where x6PerfEnv gates the SLO.
const x6DrainOver = 2*time.Second + time.Second

// x6SteadyCeiling bounds every steady notice's latency on every run, the
// gating run included: about 2.7x the worst max a loaded rbe-west executor
// produced in the 14 days of #8240's failures (11.2 s), and below
// x6Check's 3 min wait. It catches whole-path stalls, which hold a notice for
// a minute or more: the controller's lane lease recovery (130 s), the failed
// pass backoff's cap (laneErrBackoffCap, 60 s) and the held-wake recheck
// (laneWakeHeldRecheck, 60 s). It does not see a lost wake: this harness
// runs the anti-entropy scan every 5 s (backstopSpeedup), so a lost wake
// costs about 5 s. A notice that stalls fails here even where the SLO is not
// gated.
const x6SteadyCeiling = 30 * time.Second

// x6PerfEnv turns the steady phase's absolute SLO (x6SteadyP99 and
// x6SteadyMax) from a log line into an assertion. Off by default: the gating
// run shares its rbe-west executor with other actions, and under that load
// every boundary slips (injection gaps of 5-9 s against the 3 s quiescence
// window, steady p99 up to 11.18 s; 12 merge-queue ejections in the two
// weeks after #8255 and #8308, each passing on a rerun), so the SLO measured
// the executor (#8240). Only the nightly X6 perf lane (nightly.yml, job
// x6-steady-perf) sets it, on a runner it owns: the job runs the steady phase
// alone, five times one after another, on the runner's own cores, with the
// local strategy and no cached result (TestX6PerfGateHasALane keeps a job
// that sets it and selects this test). TESTING.md's command runs it by hand on a
// host the run owns with nothing beside it (not a shared executor or a shared
// development box); Bazel defaults to remote execution on the maintainers'
// hosts, so the command keeps the test local, and it prints the test's log
// (a passing run shows no t.Log otherwise):
//
//	bazel test --config=ci --config=integration --strategy=TestRunner=local \
//	  --local_test_jobs=1 --nocache_test_results --runs_per_test=5 \
//	  --test_env=GC_LANE_X6_PERF=1 --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all \
//	  --test_filter='^TestX6FanIn$/^steady$' --test_sharding_strategy=disabled \
//	  //test/conversationlane:conversationlane_test
//
// Every run still logs the figures and asserts what does not measure the
// host: x6SteadyCeiling, and x6DrainOver, which is relative to the rest's
// max and so scales with load. The wakes the SLO watched are pinned
// deterministically by unit tests on a fake clock: the busy re-probe cadence
// (TestLaneHostReprobesBusyRuntimeWithoutRows, TestLaneWorkerNextDelay) and
// the wake at a boundary's quiescence deadline: the host's timer and the
// deadline's pass (TestLaneHostBusyBoundaryWakesAtItsDeadline over laneTestClock),
// the planner's hint (TestPlanTakeBoundaryHint) and the executor's probe
// (TestLaneExecProbeBoundaryAt).
const x6PerfEnv = "GC_LANE_X6_PERF"

// x6GatesSLO reports whether getenv opts this run into the steady phase's
// absolute SLO; it reads the variable as GC_LANE_X6_FULL is read.
func x6GatesSLO(getenv func(string) string) bool {
	return getenv(x6PerfEnv) == "1"
}

// x6Assessment is the steady phase's latency figures and the bounds they
// break, one message each: always for those every run asserts (ceiling
// first, then the drain), slo for the absolute SLO x6PerfEnv gates.
type x6Assessment struct {
	p50, p99, max, drainMax, allMax, allP99 time.Duration
	always, slo                             []string
}

// x6Assess assesses lat; lat.steady must not be empty.
func x6Assess(lat x6Latencies) x6Assessment {
	steady, drain, all := lat.steady, lat.drain, lat.all()
	a := x6Assessment{
		p50:    percentile(steady, 0.5),
		p99:    percentile(steady, 0.99),
		max:    steady[len(steady)-1],
		allMax: all[len(all)-1],
		allP99: percentile(all, 0.99),
	}
	if a.allMax > x6SteadyCeiling {
		a.always = append(a.always, fmt.Sprintf("a notice waited %s, over the %s ceiling every run holds: a notice stalled", a.allMax, x6SteadyCeiling))
	}
	if len(drain) > 0 {
		a.drainMax = drain[len(drain)-1]
		if a.drainMax > a.max+x6DrainOver {
			a.always = append(a.always, fmt.Sprintf("the last injection's notices waited up to %s, want at most %s over the rest's max %s (one busy re-probe period and its pass)", a.drainMax, x6DrainOver, a.max))
		}
	}
	if a.p99 > x6SteadyP99 || a.max > x6SteadyMax {
		a.slo = append(a.slo, fmt.Sprintf("latency p99 %s max %s before the last injection, want p99 <= %s and max <= %s", a.p99, a.max, x6SteadyP99, x6SteadyMax))
	}
	return a
}

// x6MinGap is the least spacing of two injections: the quiescence window,
// less timestamp slack.
const x6MinGap = 2900 * time.Millisecond

// injectedPayloads parses the notice lines of one delivery's reminder block,
// in order.
func injectedPayloads(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "- [") {
			continue
		}
		if _, payload, ok := strings.Cut(line, "] "); ok {
			out = append(out, payload)
		}
	}
	return out
}

// x6Produce proposes n notices, the first through gc session nudge (which
// rings), the rest directly by the fan-in producers, paced every interval
// (0: at once) and rung when ring is set.
func (c *laneCity) x6Produce(n int, phase string, interval time.Duration, ring bool) []string {
	c.t.Helper()
	ids := make([]string, 0, n)
	payload := func(i int) string { return fmt.Sprintf("x6 %s %04d", phase, i) }
	r := c.nudge("queue", "x6-"+phase+"-cli", payload(0))
	if r.code() != 0 {
		c.t.Fatalf("nudge = %d; stderr %s", r.code(), r.stderr)
	}
	ids = append(ids, c.cliOpID("x6-"+phase+"-cli"))
	// One store handle for the whole stream: a handle per op would pace
	// the producers by the store's open.
	start := time.Now()
	c.mustStore(func(_ beads.Store, st *opjournal.Store) error {
		for i := 1; i < n; i++ {
			if interval > 0 {
				if wait := time.Until(start.Add(time.Duration(i) * interval)); wait > 0 {
					time.Sleep(wait)
				}
			}
			req := noticeRequest(x6Principals[i%len(x6Principals)], fmt.Sprintf("x6-%s-%d", phase, i), payload(i), opjournal.GuaranteeAtLeastOnce)
			req.Conversation, req.Kind, req.Executor = c.conv, opjournal.KindMessage, opjournal.ExecutorLane
			op, _, err := st.Propose(req)
			if err != nil {
				return err
			}
			ids = append(ids, op.ID)
			if ring {
				c.ring(op.ID)
			}
		}
		return nil
	})
	return ids
}

// x6Latencies are a phase's per-notice latencies, each sorted: drain for
// the notices of its last injection, when it had more than one, steady for
// the rest.
type x6Latencies struct {
	steady, drain []time.Duration
}

// all is every notice's latency, sorted.
func (l x6Latencies) all() []time.Duration {
	out := append(slices.Clone(l.steady), l.drain...)
	slices.Sort(out)
	return out
}

// x6Check asserts the fan-in pass line over ids: every op delivered once,
// one injection per boundary of at most MaxBatchOps notices, injections in
// CompareOrder order; it returns the per-op latencies.
func (c *laneCity) x6Check(ids []string, phase string, timeout time.Duration) x6Latencies {
	c.t.Helper()
	ops := c.waitClosed(timeout, ids...)
	byPayload := map[string]opjournal.Op{}
	for _, op := range ops {
		if op.Outcome.Arm != opjournal.ArmSucceeded {
			c.t.Fatalf("op %s closed %s{%s}", op.ID, op.Outcome.Arm, op.Outcome.Reason)
		}
		byPayload[op.Payload] = op
	}
	var injected []string
	var prev time.Time
	var last []string
	injections := deliveriesOf(c.deliveries(), "x6 "+phase+" ")
	for i, d := range injections {
		lines := injectedPayloads(d.Text)
		if len(lines) == 0 || len(lines) > opjournal.MaxBatchOps {
			c.t.Fatalf("injection %d carries %d notices, want 1..%d", i, len(lines), opjournal.MaxBatchOps)
		}
		at := d.at(c.t)
		if i > 0 && at.Sub(prev) < x6MinGap {
			c.t.Fatalf("injection %d came %s after the previous one, inside one boundary", i, at.Sub(prev))
		}
		prev = at
		injected = append(injected, lines...)
		last = lines
	}
	if len(injected) != len(ids) {
		c.t.Fatalf("%d notices injected, want %d", len(injected), len(ids))
	}
	sorted := append([]opjournal.Op(nil), ops...)
	slices.SortFunc(sorted, opjournal.CompareOrder)
	for i, op := range sorted {
		if injected[i] != op.Payload {
			c.t.Fatalf("injection order breaks at %d: got %q, want %q", i, injected[i], op.Payload)
		}
	}
	drain := map[string]bool{}
	if len(injections) > 1 {
		for _, payload := range last {
			drain[payload] = true
		}
	}
	var lat x6Latencies
	for _, op := range ops {
		d := op.Outcome.Result.Delivery.At.Sub(op.CreatedAt)
		if drain[op.Payload] {
			lat.drain = append(lat.drain, d)
		} else {
			lat.steady = append(lat.steady, d)
		}
	}
	slices.Sort(lat.steady)
	slices.Sort(lat.drain)
	c.assertNoIdentifier(c.ops())
	c.logTail(phase)
	if phase == "steady" {
		// Logged here, not in TestX6FanIn: the steady phase's wall-clock line
		// and attribution belong to every steady run, and an edit inside that
		// test's body would make its skipped "full" subtest this change's own.
		c.t.Log(x6WallClockLine(x6GatesSLO(os.Getenv)))
		c.logAttribution(phase)
	}
	return lat
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(float64(len(sorted)-1) * p)
	return sorted[i]
}

// injectionSizes are the notice counts of the phase's injections.
func (c *laneCity) injectionSizes(phase string) []int {
	var sizes []int
	for _, d := range deliveriesOf(c.deliveries(), "x6 "+phase+" ") {
		sizes = append(sizes, len(injectedPayloads(d.Text)))
	}
	return sizes
}

// logTail logs the phase's injection spacing: the notice count and gap before
// each injection, and the tail, which is the final gap's excess over the
// longest in-stream gap and the time from the last notice proposed to the
// final injection. The producers ring the lane only while they propose, so
// after the last ring the final batch waits for the lane to wake itself: the
// tail is what that wake costs beyond the boundary cadence.
func (c *laneCity) logTail(phase string) {
	c.t.Helper()
	var at []time.Time
	var sizes []int
	for _, d := range deliveriesOf(c.deliveries(), "x6 "+phase+" ") {
		at = append(at, d.at(c.t))
		sizes = append(sizes, len(injectedPayloads(d.Text)))
	}
	if len(at) < 2 {
		return
	}
	var lastNotice time.Time
	for _, op := range c.ops() {
		if strings.HasPrefix(op.Payload, "x6 "+phase+" ") && op.CreatedAt.After(lastNotice) {
			lastNotice = op.CreatedAt
		}
	}
	gaps := make([]time.Duration, len(at)-1)
	var longest time.Duration
	for i := range gaps {
		gaps[i] = at[i+1].Sub(at[i]).Round(time.Millisecond)
		if i < len(gaps)-1 && gaps[i] > longest {
			longest = gaps[i]
		}
	}
	final := gaps[len(gaps)-1]
	c.t.Logf("x6 %s tail: sizes %v; gaps %v; final batch %d notices, final gap %s, longest in-stream gap %s, tail %s; last notice to final injection %s",
		phase, sizes, gaps, sizes[len(sizes)-1], final, longest, (final - longest).Round(time.Millisecond), at[len(at)-1].Sub(lastNotice).Round(time.Millisecond))
}

// x6LongestGap is the longest spacing of consecutive times in at, in any
// order: the producers' longest gap between op.CreatedAt, and the largest
// interval between the fake runtime's invocations. It is zero below two times.
func x6LongestGap(at []time.Time) time.Duration {
	sorted := slices.SortedFunc(slices.Values(at), time.Time.Compare)
	var longest time.Duration
	for i := 1; i < len(sorted); i++ {
		longest = max(longest, sorted[i].Sub(sorted[i-1]))
	}
	return longest
}

// x6NoticeAges are the ages, at injectedAt, of an injection's oldest and
// newest notice: injectedAt less the earliest and the latest op.CreatedAt in
// created. A notice created after its injection has a negative age, reported
// as it is.
func x6NoticeAges(injectedAt time.Time, created []time.Time) (oldest, newest time.Duration) {
	if len(created) == 0 {
		return 0, 0
	}
	first, last := slices.MinFunc(created, time.Time.Compare), slices.MaxFunc(created, time.Time.Compare)
	return injectedAt.Sub(first), injectedAt.Sub(last)
}

// x6InStreamGap is the longest gap between two consecutive injections in at,
// the final gap excluded (it is the drain's, as logTail's "longest in-stream
// gap"); the first of equal gaps wins. ok is false below three injections.
func x6InStreamGap(at []time.Time) (from, to time.Time, ok bool) {
	var longest time.Duration
	for i := 0; i+2 < len(at); i++ {
		if gap := at[i+1].Sub(at[i]); !ok || gap > longest {
			from, to, longest, ok = at[i], at[i+1], gap, true
		}
	}
	return from, to, ok
}

// x6Within are the times in at strictly between from and to.
func x6Within(at []time.Time, from, to time.Time) []time.Time {
	var out []time.Time
	for _, t := range at {
		if t.After(from) && t.Before(to) {
			out = append(out, t)
		}
	}
	return out
}

// x6InvocationTimes reads the time of each invocation in the fake runtime's
// ops.jsonl, in file order. A last line that does not parse is one being
// appended and is left for the next read; any other line that does not is an
// error.
func x6InvocationTimes(data []byte) ([]time.Time, error) {
	lines := strings.Split(string(data), "\n")
	var out []time.Time
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var inv struct {
			At string `json:"at"`
		}
		err := json.Unmarshal([]byte(line), &inv)
		var at time.Time
		if err == nil {
			at, err = time.Parse(time.RFC3339Nano, inv.At)
		}
		if err != nil {
			if i == len(lines)-1 {
				continue
			}
			return nil, fmt.Errorf("invocation line %d %q: %w", i+1, line, err)
		}
		out = append(out, at)
	}
	return out, nil
}

// x6WallClockLine names the steady phase's wall-clock assertion, its two
// limits and whether this run asserts it.
func x6WallClockLine(gated bool) string {
	state := fmt.Sprintf("not asserted (%s is not 1)", x6PerfEnv)
	if gated {
		state = fmt.Sprintf("asserted (%s=1)", x6PerfEnv)
	}
	return fmt.Sprintf("x6 steady wall-clock line: p99 <= %s and max <= %s, %s", x6SteadyP99, x6SteadyMax, state)
}

// x6AttributionLine is the attribution line of a phase's log: the producers'
// longest gap between op.CreatedAt; then, from the injections' times at, the
// longest in-stream gap with the invocations inside it, and the largest
// interval between invocations from the first injection to the last. Below
// three injections there is no in-stream gap and it says so.
func x6AttributionLine(phase string, producers, at, invocations []time.Time) string {
	gap := x6LongestGap(producers).Round(time.Millisecond)
	from, to, ok := x6InStreamGap(at)
	if !ok {
		return fmt.Sprintf("x6 %s attribution: producers' longest gap %s; %d injections, no in-stream gap", phase, gap, len(at))
	}
	return fmt.Sprintf("x6 %s attribution: producers' longest gap %s; longest in-stream gap %s holds %d invocations; largest interval between invocations %s",
		phase, gap, to.Sub(from).Round(time.Millisecond), len(x6Within(invocations, from, to)),
		x6LongestGap(x6Within(invocations, at[0], at[len(at)-1])).Round(time.Millisecond))
}

// logAttribution logs what the steady phase's latency is made of, as numbers,
// for every run: per injection the notices it carried and the age at injection
// of its oldest and newest notice, then x6AttributionLine. It is a diagnostic:
// a runtime invocation log it cannot read or parse is logged, never a failure.
func (c *laneCity) logAttribution(phase string) {
	c.t.Helper()
	prefix := "x6 " + phase + " "
	created := map[string]time.Time{}
	var producers []time.Time
	for _, op := range c.ops() {
		if strings.HasPrefix(op.Payload, prefix) {
			created[op.Payload] = op.CreatedAt
			producers = append(producers, op.CreatedAt)
		}
	}
	var at []time.Time
	for i, d := range deliveriesOf(c.deliveries(), prefix) {
		injectedAt := d.at(c.t)
		at = append(at, injectedAt)
		var times []time.Time
		for _, payload := range injectedPayloads(d.Text) {
			times = append(times, created[payload])
		}
		oldest, newest := x6NoticeAges(injectedAt, times)
		c.t.Logf("x6 %s injection %d: %d notices, oldest %s newest %s at injection", phase, i, len(times), oldest.Round(time.Millisecond), newest.Round(time.Millisecond))
	}
	data, err := os.ReadFile(filepath.Join(c.state, "ops.jsonl"))
	if err != nil {
		c.t.Logf("x6 %s attribution: reading the runtime's invocation log: %v", phase, err)
		return
	}
	invocations, err := x6InvocationTimes(data)
	if err != nil {
		c.t.Logf("x6 %s attribution: %v", phase, err)
		return
	}
	c.t.Log(x6AttributionLine(phase, producers, at, invocations))
}

// TestX6FanIn runs its phases one after another, never in parallel: the
// steady phase measures latency, which a city beside it would load.
func TestX6FanIn(t *testing.T) {
	t.Run("burst", func(t *testing.T) {
		c := newLaneCity(t, armSQLite, activityLastNudge)
		c.startController("")
		// Busy for long enough that the whole burst is proposed before the
		// first boundary.
		c.setActivity(time.Now().Add(10 * time.Second))
		ids := c.x6Produce(350, "burst", 0, false)
		c.x6Check(ids, "burst", 3*time.Minute)
		if got := c.injectionSizes("burst"); !slices.Equal(got, []int{99, 99, 99, 53}) {
			t.Fatalf("injections of %v notices, want 99, 99, 99, 53", got)
		}
	})
	t.Run("steady", func(t *testing.T) {
		c := newLaneCity(t, armSQLite, activityLastNudge)
		c.startController("")
		ids := c.x6Produce(400, "steady", 50*time.Millisecond, true)
		lat := c.x6Check(ids, "steady", 3*time.Minute)
		if len(lat.drain) == 0 {
			t.Fatalf("the steady phase came in %d injections, want several", len(c.injectionSizes("steady")))
		}
		a := x6Assess(lat)
		t.Logf("x6 steady: %d notices at 20/s in %d injections; latency p50 %s p99 %s max %s; the last injection's %d notices: max %s; all notices: p99 %s",
			len(ids), len(c.injectionSizes("steady")), a.p50, a.p99, a.max, len(lat.drain), a.drainMax, a.allP99)
		for _, o := range a.always {
			t.Error(o)
		}
		if !x6GatesSLO(os.Getenv) {
			for _, o := range a.slo {
				t.Logf("x6 steady: absolute SLO not gated (no CI job sets %s=1; set it on a host the run owns): %s", x6PerfEnv, o)
			}
			return
		}
		for _, o := range a.slo {
			t.Error(o)
		}
	})
	t.Run("full", func(t *testing.T) {
		if os.Getenv("GC_LANE_X6_FULL") != "1" {
			t.Skip("DES-O1's literal X6 line (5,000 notices in 60 s) is a manual measurement: --test_env=GC_LANE_X6_FULL=1")
		}
		c := newLaneCity(t, armSQLite, activityLastNudge)
		c.startController("")
		ids := c.x6Produce(5000, "full", 12*time.Millisecond, true)
		lat := c.x6Check(ids, "full", 8*time.Minute).all()
		p50, p99, maxLat := percentile(lat, 0.5), percentile(lat, 0.99), lat[len(lat)-1]
		t.Logf("x6 full: %d notices in 60s in %d injections; latency p50 %s p99 %s max %s", len(ids), len(c.injectionSizes("full")), p50, p99, maxLat)
		if p99 > 5*time.Second {
			t.Errorf("DES-O1's line: p99 %s > 5s (expected for a keystroke runtime: one boundary per 3 s caps a conversation near 33 notices/s)", p99)
		}
	})
}

// TestX6SLOGateIsOptIn pins that the steady phase's absolute SLO gates only
// a run that sets x6PerfEnv to 1, read as GC_LANE_X6_FULL is (#8240).
func TestX6SLOGateIsOptIn(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{{"", false}, {"0", false}, {"true", false}, {" 1 ", false}, {"1", true}} {
		getenv := func(key string) string {
			if key == x6PerfEnv {
				return tc.value
			}
			return ""
		}
		if got := x6GatesSLO(getenv); got != tc.want {
			t.Errorf("%s=%q gates the SLO = %v, want %v", x6PerfEnv, tc.value, got, tc.want)
		}
	}
}

// TestX6Assess pins which bounds every run holds the steady phase to and
// which only x6PerfEnv does, on latencies shaped like the runs that kept and
// broke them.
func TestX6Assess(t *testing.T) {
	ramp := func(n int, lo, hi time.Duration) []time.Duration {
		out := make([]time.Duration, n)
		for i := range out {
			out[i] = lo + (hi-lo)*time.Duration(i)/time.Duration(n-1)
		}
		return out
	}
	repeat := func(n int, d time.Duration) []time.Duration { return slices.Repeat([]time.Duration{d}, n) }
	const (
		ceiling = "a notice waited"
		drain   = "the last injection's notices waited"
		slo     = "latency p99"
	)
	for _, tc := range []struct {
		name         string
		lat          x6Latencies
		always, slo  []string
		p99, maxWant time.Duration
	}{
		{
			name: "a quiet host",
			lat:  x6Latencies{steady: ramp(380, 100*time.Millisecond, 3500*time.Millisecond), drain: ramp(20, 3*time.Second, 4*time.Second)},
		},
		{
			// #8240's merge-queue failures: every boundary slipped.
			name: "a loaded executor",
			lat:  x6Latencies{steady: ramp(394, 200*time.Millisecond, 11200*time.Millisecond), drain: ramp(6, 9*time.Second, 11*time.Second)},
			slo:  []string{slo},
		},
		{
			name:   "a drain past one re-probe period",
			lat:    x6Latencies{steady: ramp(380, 100*time.Millisecond, 3500*time.Millisecond), drain: ramp(20, 4*time.Second, 6600*time.Millisecond)},
			always: []string{drain},
		},
		{
			name: "the max alone over the SLO",
			lat: x6Latencies{
				steady: slices.Concat(ramp(380, 100*time.Millisecond, 3*time.Second), repeat(8, 4*time.Second), repeat(2, 7500*time.Millisecond)),
				drain:  ramp(10, 3*time.Second, 4*time.Second),
			},
			slo: []string{slo}, p99: 4 * time.Second, maxWant: 7500 * time.Millisecond,
		},
		{
			name: "every bound at its limit",
			lat:  x6Latencies{steady: slices.Concat(ramp(380, 100*time.Millisecond, 4*time.Second), repeat(10, 5*time.Second), repeat(1, 7*time.Second)), drain: ramp(9, 4*time.Second, 10*time.Second)},
			p99:  5 * time.Second, maxWant: 7 * time.Second,
		},
		{
			name: "the ceiling at its limit",
			lat:  x6Latencies{steady: ramp(390, 100*time.Millisecond, 27*time.Second), drain: ramp(10, 20*time.Second, 30*time.Second)},
			slo:  []string{slo},
		},
		{
			// A notice stalled mid-stream, then a drain that waited on
			// it: every bound fires, ceiling first.
			name:   "a stall",
			lat:    x6Latencies{steady: ramp(390, 100*time.Millisecond, 25*time.Second), drain: ramp(10, 20*time.Second, 31*time.Second)},
			always: []string{ceiling, drain},
			slo:    []string{slo},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := x6Assess(tc.lat)
			matches := func(kind string, got, want []string) {
				t.Helper()
				if len(got) != len(want) {
					t.Fatalf("%s overruns %q, want %d matching %q", kind, got, len(want), want)
				}
				for i, prefix := range want {
					if !strings.HasPrefix(got[i], prefix) {
						t.Errorf("%s overrun %d = %q, want prefix %q", kind, i, got[i], prefix)
					}
				}
			}
			matches("always", a.always, tc.always)
			matches("slo", a.slo, tc.slo)
			if tc.p99 != 0 && a.p99 != tc.p99 {
				t.Errorf("p99 = %s, want %s", a.p99, tc.p99)
			}
			if tc.maxWant != 0 && a.max != tc.maxWant {
				t.Errorf("max = %s, want %s", a.max, tc.maxWant)
			}
		})
	}
}

// x6At is a time x ms after a fixed origin, for the attribution tables.
func x6At(ms int) time.Time {
	return time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC).Add(time.Duration(ms) * time.Millisecond)
}

// x6Ats maps x6At over ms.
func x6Ats(ms ...int) []time.Time {
	out := make([]time.Time, len(ms))
	for i, m := range ms {
		out[i] = x6At(m)
	}
	return out
}

// TestX6LongestGap pins the longest spacing of consecutive times, in any input
// order: the producers' longest gap between op.CreatedAt, and the largest
// interval between the fake runtime's invocations.
func TestX6LongestGap(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   []time.Time
		want time.Duration
	}{
		{"none", nil, 0},
		{"one", x6Ats(100), 0},
		{"even pacing", x6Ats(0, 50, 100, 150), 50 * time.Millisecond},
		{"one stall", x6Ats(0, 50, 100, 2100, 2150), 2 * time.Second},
		{"unsorted", x6Ats(2150, 0, 2100, 50, 100), 2 * time.Second},
		{"a tie", x6Ats(0, 50, 100), 50 * time.Millisecond},
		{"the stall at the end", x6Ats(0, 50, 5050), 5 * time.Second},
		{"the stall at the start", x6Ats(0, 5000, 5050), 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.at)
			if got := x6LongestGap(tc.at); got != tc.want {
				t.Errorf("x6LongestGap = %s, want %s", got, tc.want)
			}
			if !slices.Equal(tc.at, before) {
				t.Errorf("x6LongestGap reordered its input: %v, was %v", tc.at, before)
			}
		})
	}
}

// TestX6NoticeAges pins the age of an injection's oldest and newest notice at
// the moment it was injected, from the notices' op.CreatedAt in any order.
func TestX6NoticeAges(t *testing.T) {
	for _, tc := range []struct {
		name           string
		created        []time.Time
		oldest, newest time.Duration
	}{
		{"none", nil, 0, 0},
		{"one notice", x6Ats(1000), 2 * time.Second, 2 * time.Second},
		{"a batch", x6Ats(100, 600, 1500, 3000), 2900 * time.Millisecond, 0},
		{"unsorted", x6Ats(3000, 100, 1500), 2900 * time.Millisecond, 0},
		{"the newest just before", x6Ats(0, 2999), 3 * time.Second, time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldest, newest := x6NoticeAges(x6At(3000), tc.created)
			if oldest != tc.oldest || newest != tc.newest {
				t.Errorf("x6NoticeAges = %s, %s; want %s, %s", oldest, newest, tc.oldest, tc.newest)
			}
		})
	}
	t.Run("a notice created after its injection", func(t *testing.T) {
		// Clocks are the host's own, so this does not happen; a negative age
		// is reported as it is, not clamped.
		oldest, newest := x6NoticeAges(x6At(1000), x6Ats(900, 1100))
		if oldest != 100*time.Millisecond || newest != -100*time.Millisecond {
			t.Errorf("x6NoticeAges = %s, %s; want 100ms, -100ms", oldest, newest)
		}
	})
}

// TestX6InStreamGap pins which gap is the longest in-stream one: the final gap
// is the drain's, so it never counts, as logTail's "longest in-stream gap".
func TestX6InStreamGap(t *testing.T) {
	for _, tc := range []struct {
		name     string
		at       []time.Time
		from, to int
		ok       bool
	}{
		{"none", nil, 0, 0, false},
		{"one injection", x6Ats(0), 0, 0, false},
		{"two: only the final gap", x6Ats(0, 3000), 0, 0, false},
		{"three: the one in-stream gap", x6Ats(0, 3000, 9000), 0, 3000, true},
		{"the longest in-stream gap", x6Ats(0, 3000, 9000, 12000, 15000), 3000, 9000, true},
		{"the final gap is longer", x6Ats(0, 3000, 6100, 20000), 3000, 6100, true},
		{"a tie keeps the first", x6Ats(0, 3000, 6000, 9000), 0, 3000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to, ok := x6InStreamGap(tc.at)
			if ok != tc.ok {
				t.Fatalf("x6InStreamGap ok = %v, want %v", ok, tc.ok)
			}
			if ok && (!from.Equal(x6At(tc.from)) || !to.Equal(x6At(tc.to))) {
				t.Errorf("x6InStreamGap = %s..%s, want %s..%s", from, to, x6At(tc.from), x6At(tc.to))
			}
		})
	}
}

// TestX6Within pins the times strictly inside a window, its edges out. The
// call an injection makes lands just before the injection's own time (the fake
// runtime stamps the delivery after the invocation), so the call of the
// injection that closes a gap is inside it and that of the one that opens it
// is not.
func TestX6Within(t *testing.T) {
	at := x6Ats(0, 1000, 3000, 3000, 5000, 6000, 9000)
	for _, tc := range []struct {
		name     string
		from, to int
		want     int
	}{
		{"the gap", 3000, 9000, 2},
		{"the edges are out", 1000, 5000, 2},
		{"an empty window", 6000, 6000, 0},
		{"an inverted window", 9000, 3000, 0},
		{"a window with nothing", 6000, 9000, 0},
		{"the whole stream", -1, 10000, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := x6Within(at, x6At(tc.from), x6At(tc.to))
			if len(got) != tc.want {
				t.Errorf("x6Within(%d, %d) = %v, want %d times", tc.from, tc.to, got, tc.want)
			}
		})
	}
}

// TestX6InvocationTimes pins the read of the fake runtime's ops.jsonl: every
// line's `at`, in file order; a line being appended is the next read's, and a
// complete line that is not an invocation is an error.
func TestX6InvocationTimes(t *testing.T) {
	line := func(at, op string) string {
		return `{"at":"` + at + `","pid":1,"ppid":2,"op":"` + op + `"}` + "\n"
	}
	for _, tc := range []struct {
		name    string
		data    string
		want    []time.Time
		wantErr bool
	}{
		{"empty", "", nil, false},
		{
			"two lines", line("2026-11-12T09:00:00.5Z", "protocol") + line("2026-11-12T09:00:01Z", "nudge"),
			[]time.Time{x6At(500), x6At(1000)},
			false,
		},
		{
			"a trailing partial line", line("2026-11-12T09:00:00Z", "nudge") + `{"at":"2026-11-12T09:00:0`,
			[]time.Time{x6At(0)},
			false,
		},
		{
			"a blank line", line("2026-11-12T09:00:00Z", "nudge") + "\n" + line("2026-11-12T09:00:02Z", "nudge"),
			[]time.Time{x6At(0), x6At(2000)},
			false,
		},
		{"a bad time", line("yesterday", "nudge"), nil, true},
		{"a bad line", "not json\n" + line("2026-11-12T09:00:00Z", "nudge"), nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := x6InvocationTimes([]byte(tc.data))
			if (err != nil) != tc.wantErr {
				t.Fatalf("x6InvocationTimes error = %v, want error %v", err, tc.wantErr)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("x6InvocationTimes = %v, want %v", got, tc.want)
			}
			for i := range got {
				if !got[i].Equal(tc.want[i]) {
					t.Errorf("time %d = %s, want %s", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// TestX6WallClockLine pins the line that names the wall-clock assertion, its
// two limits and whether the gate is on.
func TestX6WallClockLine(t *testing.T) {
	for _, tc := range []struct {
		gated bool
		want  string
	}{
		{true, "x6 steady wall-clock line: p99 <= 5s and max <= 7s, asserted (GC_LANE_X6_PERF=1)"},
		{false, "x6 steady wall-clock line: p99 <= 5s and max <= 7s, not asserted (GC_LANE_X6_PERF is not 1)"},
	} {
		if got := x6WallClockLine(tc.gated); got != tc.want {
			t.Errorf("x6WallClockLine(%v) = %q, want %q", tc.gated, got, tc.want)
		}
	}
}

// TestX6AttributionLine pins how the attribution line composes its helpers:
// the producers' longest gap, the longest in-stream gap between injections
// with the invocations inside it, and the largest interval between invocations
// from the first injection to the last.
func TestX6AttributionLine(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		producers, at, invocated []time.Time
		want                     string
	}{
		{
			"an in-stream gap",
			x6Ats(0, 50, 100, 2100),
			x6Ats(1000, 4000, 7000, 8000),
			x6Ats(1000, 1500, 2000, 3900, 4000, 5000, 8500),
			"x6 steady attribution: producers' longest gap 2s; longest in-stream gap 3s holds 3 invocations; largest interval between invocations 1.9s",
		},
		{
			"fewer than three injections",
			x6Ats(0, 50, 100, 2100),
			x6Ats(0, 3000),
			x6Ats(500),
			"x6 steady attribution: producers' longest gap 2s; 2 injections, no in-stream gap",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := x6AttributionLine("steady", tc.producers, tc.at, tc.invocated); got != tc.want {
				t.Errorf("x6AttributionLine = %q, want %q", got, tc.want)
			}
		})
	}
}
