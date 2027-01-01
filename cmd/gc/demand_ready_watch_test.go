package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/beads"
)

// errReadyWatchDown is a live Ready read's outright failure in the watch
// tests.
var errReadyWatchDown = errors.New("ready watch test: the store spent its read budget")

// readyWatchPatrol is the patrol the watch tests' reads run at: the default.
const readyWatchPatrol = 30 * time.Second

// readyWatchLinePrefix starts every line the watch logs.
const readyWatchLinePrefix = "demand: the live Ready read of store "

// readyWatchHarness drives one watch directly, at instants after t0, and
// keeps every line it logged.
type readyWatchHarness struct {
	w     *demandReadyWatch
	t0    time.Time
	lines []string
}

func newReadyWatchHarness() *readyWatchHarness {
	return &readyWatchHarness{w: &demandReadyWatch{}, t0: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)}
}

func (h *readyWatchHarness) logf(format string, args ...any) {
	h.lines = append(h.lines, fmt.Sprintf(format, args...))
}

// since returns what the watch logged from line from on.
func (h *readyWatchHarness) since(from int) []string {
	return slices.Clone(h.lines[from:])
}

// fail, partial, ok and skip record one live Ready read of store at after
// past t0, which failed outright, answered partially, answered whole or was
// held back by the backoff, and return the lines it logged.
func (h *readyWatchHarness) fail(store string, after time.Duration) []string {
	return h.answer(store, after, errReadyWatchDown)
}

func (h *readyWatchHarness) partial(store string, after time.Duration) []string {
	return h.answer(store, after, &beads.PartialResultError{Op: "ready watch test", Err: errors.New("one tier did not answer")})
}

func (h *readyWatchHarness) ok(store string, after time.Duration) []string {
	return h.answer(store, after, nil)
}

func (h *readyWatchHarness) answer(store string, after time.Duration, err error) []string {
	from := len(h.lines)
	h.w.answered(demandLiveBackoffKey{store: store, read: demandLiveReadReady}, readyWatchPatrol, h.t0.Add(after), err, h.logf)
	return h.since(from)
}

func (h *readyWatchHarness) skip(store string, after time.Duration) []string {
	from := len(h.lines)
	h.w.skipped(demandLiveBackoffKey{store: store, read: demandLiveReadReady}, readyWatchPatrol, h.t0.Add(after), h.logf)
	return h.since(from)
}

// status is the watch's status at after past t0.
func (h *readyWatchHarness) status(after time.Duration) []demandReadyStoreStatus {
	return h.w.status(h.t0.Add(after))
}

// watchLines keeps the lines of logged that the watch wrote, dropping the
// backoff's own.
func watchLines(logged []string) []string {
	var out []string
	for _, line := range logged {
		if strings.HasPrefix(line, readyWatchLinePrefix) {
			out = append(out, line)
		}
	}
	return out
}

// Kills: a warning that names no consequence, no count or duration, or no
// doctor command, and recovered and withdrawn lines that say less than the
// state that ended. These are the exact lines an operator reads.
func TestDemandReadyWatchLines(t *testing.T) {
	h := newReadyWatchHarness()
	h.fail("store-a", 0)
	h.fail("store-a", time.Minute)
	want := "demand: the live Ready read of store store-a has failed 3 consecutive times over 2m0s (since 2026-12-27T12:00:00Z). " +
		"While it keeps failing, new pool sessions are not started for templates whose demand comes from that store, " +
		"and, across the city, work held by exited sessions is not released and demand repairs are skipped; " +
		"run `gc doctor --check v2-demand-migrations --check-timeout 15m --fix` to apply the migration repairs meanwhile, " +
		"and `gc doctor --check v2-demand-ready` to see this state. Last failure: " + errReadyWatchDown.Error()
	if got := h.fail("store-a", 2*time.Minute); !slices.Equal(got, []string{want}) {
		t.Fatalf("the third failure logged\n%q\nwant\n%q", got, want)
	}
	want = "demand: the live Ready read of store store-a succeeded again, after 3 consecutive failures over 5m0s (since 2026-12-27T12:00:00Z); " +
		"that store no longer stops new pool sessions, the release of work held by exited sessions, or demand repairs"
	if got := h.ok("store-a", 5*time.Minute); !slices.Equal(got, []string{want}) {
		t.Fatalf("the success logged\n%q\nwant\n%q", got, want)
	}

	for _, after := range []time.Duration{10 * time.Minute, 11 * time.Minute, 12 * time.Minute} {
		h.fail("store-b", after)
	}
	idle := demandReadyIdle(readyWatchPatrol)
	want = fmt.Sprintf("demand: the live Ready read of store store-b, which failed 3 consecutive times, has not run for %s: "+
		"the controller no longer reads that store (a reload or a suspension dropped it, or it was reopened as another store), "+
		"so the warning about it is withdrawn", idle+time.Second)
	if got := h.ok("store-c", 12*time.Minute+idle+time.Second); !slices.Equal(got, []string{want}) {
		t.Fatalf("the read after store-b went unread logged\n%q\nwant\n%q", got, want)
	}
}

// Kills: a threshold off by one either way, and a warning that the threshold
// does not raise. One failure is a blip and two can be a store restarting:
// the third consecutive failure warns, once.
func TestDemandReadyWatchWarnsAtTheThirdConsecutiveFailure(t *testing.T) {
	h := newReadyWatchHarness()
	for i, after := range []time.Duration{0, 3 * time.Minute} {
		if got := h.fail("store-a", after); len(got) != 0 {
			t.Fatalf("failure %d logged %q, want nothing below the threshold", i+1, got)
		}
	}
	got := h.fail("store-a", 8*time.Minute)
	if len(got) != 1 || !strings.Contains(got[0], "has failed 3 consecutive times over 8m0s (since 2026-12-27T12:00:00Z)") {
		t.Fatalf("the third failure logged %q, want one warning counting 3 failures over 8m0s", got)
	}
	if got := h.fail("store-a", 9*time.Minute); len(got) != 0 {
		t.Fatalf("the fourth failure, a minute after the warning, logged %q", got)
	}
}

// Kills: a warning repeated per failure or per skipped pass (the flood), a
// reminder that never comes, a reminder clock that does not restart, and a
// limit off by one at its boundary. While the read keeps failing the warning
// repeats on the first read of the store, run or skipped, once 15 minutes
// have passed since the last one, and never sooner.
func TestDemandReadyWatchRemindsAtMostEveryFifteenMinutes(t *testing.T) {
	h := newReadyWatchHarness()
	h.fail("store-a", 0)
	h.fail("store-a", time.Minute)
	if got := h.fail("store-a", 2*time.Minute); len(got) != 1 {
		t.Fatalf("the third failure logged %q, want the warning", got)
	}
	quietUntil := func(from, until time.Duration) {
		t.Helper()
		for after := from; after < until; after += readyWatchPatrol {
			read := h.skip
			if after%(5*time.Minute) == 0 {
				read = h.fail // the backoff's 5-minute windows end in a failed read
			}
			if got := read("store-a", after); len(got) != 0 {
				t.Fatalf("read at +%s logged %q, within 15 minutes of the last warning", after, got)
			}
		}
	}
	remind := func(read func(string, time.Duration) []string, after time.Duration, failures int) {
		t.Helper()
		got := read("store-a", after)
		want := fmt.Sprintf("has failed %d consecutive times over %s", failures, demandReadyAge(after))
		if len(got) != 1 || !strings.Contains(got[0], want) {
			t.Fatalf("read at +%s logged %q, want one reminder saying %q", after, got, want)
		}
	}
	quietUntil(2*time.Minute+readyWatchPatrol, 17*time.Minute) // failures at +5m, +10m and +15m
	remind(h.skip, 17*time.Minute, 6)                          // exactly 15 minutes on, a skipped read reminds
	quietUntil(17*time.Minute+readyWatchPatrol, 32*time.Minute)
	remind(h.fail, 32*time.Minute, 10) // 15 minutes after the reminder, a failure reminds
	if got := h.skip("store-a", 32*time.Minute+readyWatchPatrol); len(got) != 0 {
		t.Fatalf("the pass after the second reminder logged %q", got)
	}
}

// Kills: a success that leaves the run in place, so the count carries on; a
// recovered line for a run that never warned, or logged twice; and a success
// below the threshold that does not end the run. A success ends the run, and
// a later failure starts a new one from one.
func TestDemandReadyWatchRecoversOnceAndStartsOver(t *testing.T) {
	h := newReadyWatchHarness()
	h.fail("store-a", 0)
	h.fail("store-a", time.Minute)
	h.fail("store-a", 2*time.Minute)
	if got := h.ok("store-a", 5*time.Minute); len(got) != 1 || !strings.Contains(got[0], "succeeded again, after 3 consecutive failures over 5m0s") {
		t.Fatalf("the success logged %q, want one recovered line", got)
	}
	if got := h.ok("store-a", 6*time.Minute); len(got) != 0 {
		t.Fatalf("a second success logged %q", got)
	}
	if st := h.status(6 * time.Minute); len(st) != 0 {
		t.Fatalf("status after the success = %+v, want no run", st)
	}
	for _, after := range []time.Duration{7 * time.Minute, 8 * time.Minute} {
		if got := h.fail("store-a", after); len(got) != 0 {
			t.Fatalf("failure at +%s, after the run ended, logged %q", after, got)
		}
	}
	if got := h.ok("store-a", 9*time.Minute); len(got) != 0 {
		t.Fatalf("a success below the threshold logged %q", got)
	}
	for _, after := range []time.Duration{10 * time.Minute, 11 * time.Minute} {
		if got := h.fail("store-a", after); len(got) != 0 {
			t.Fatalf("failure at +%s logged %q; the success at +9m should have ended the run", after, got)
		}
	}
	if got := h.fail("store-a", 12*time.Minute); len(got) != 1 || !strings.Contains(got[0], "has failed 3 consecutive times over 2m0s (since 2026-12-27T12:10:00Z)") {
		t.Fatalf("the new run's third failure logged %q, want a warning counting from +10m", got)
	}
}

// Kills: counting the open List's failures, a skipped read or a partial
// result as a failed Ready, and a partial result that ends a run or that
// reminds. Only an outright failure of a store's live Ready counts; a
// partial result answered, so the run stands, and no reminder says it keeps
// failing while it answers.
func TestDemandReadyWatchCountsOnlyOutrightReadyFailures(t *testing.T) {
	h := newReadyWatchHarness()
	open := demandLiveBackoffKey{store: "store-a", read: demandLiveReadOpen}
	for i := range 5 {
		h.w.answered(open, readyWatchPatrol, h.t0.Add(time.Duration(i)*time.Minute), errReadyWatchDown, h.logf)
	}
	h.w.skipped(open, readyWatchPatrol, h.t0.Add(5*time.Minute), h.logf)
	h.partial("store-a", 5*time.Minute)
	if st := h.status(5 * time.Minute); len(st) != 0 {
		t.Fatalf("the open List's failures or a partial Ready made a run: %+v", st)
	}
	h.fail("store-a", 6*time.Minute)
	h.skip("store-a", 6*time.Minute+30*time.Second)
	h.skip("store-a", 7*time.Minute)
	h.partial("store-a", 7*time.Minute+30*time.Second)
	h.fail("store-a", 8*time.Minute)
	st := h.status(8 * time.Minute)
	if len(st) != 1 || st[0].Failures != 2 || st[0].FailingForMS != (2*time.Minute).Milliseconds() || st[0].KeepsFailing {
		t.Fatalf("status = %+v, want one run of 2 failures over 2m: skips and the partial count nothing and end nothing", st)
	}
	if got := h.fail("store-a", 9*time.Minute); len(got) != 1 {
		t.Fatalf("the third outright failure logged %q, want the warning", got)
	}
	h.skip("store-a", 18*time.Minute) // still read: the run is not idle
	if got := h.partial("store-a", 25*time.Minute); len(got) != 0 {
		t.Fatalf("a partial result 16 minutes after the warning logged %q", got)
	}
	if st := h.status(25 * time.Minute); len(st) != 1 || st[0].Failures != 3 || !st[0].KeepsFailing {
		t.Fatalf("status after the partial result = %+v, want the run of 3 standing", st)
	}
	if len(h.lines) != 1 {
		t.Fatalf("logged %q, want only the warning", h.lines)
	}
}

// Kills: a run that outlives the store it watches (a reopened store, whose
// key differs, would read failing until the controller restarts), one
// dropped while its store is still read, a withdrawn line for a run that
// never warned, a status that lists a run past its idle time, and a status
// read that drops one. A store read only by skips is still read.
func TestDemandReadyWatchWithdrawsARunWhoseStoreIsNoLongerRead(t *testing.T) {
	h := newReadyWatchHarness()
	idle := demandReadyIdle(readyWatchPatrol)
	h.fail("store-a", 0)
	h.fail("store-a", time.Minute)
	h.fail("store-a", 2*time.Minute)
	for after := 12 * time.Minute; after <= 62*time.Minute; after += 10 * time.Minute {
		for _, line := range h.skip("store-a", after) {
			if strings.Contains(line, "withdrawn") {
				t.Fatalf("a skipped read at +%s withdrew the warning of a store still read: %q", after, line)
			}
		}
	}
	h.fail("store-b", 62*time.Minute) // one failure: no warning
	lastRead := 62 * time.Minute
	if st := h.status(lastRead + idle); len(st) != 2 {
		t.Fatalf("status exactly one idle time after both stores' last reads = %+v, want both runs", st)
	}
	if st := h.status(lastRead + idle + time.Second); len(st) != 0 {
		t.Fatalf("status past their idle time = %+v, want no run listed", st)
	}
	if st := h.status(lastRead + idle); len(st) != 2 {
		t.Fatalf("status at their idle time after a later status read = %+v: a status read must drop nothing", st)
	}
	got := h.ok("store-c", lastRead+idle+2*time.Second)
	want := "store store-a, which failed 3 consecutive times, has not run for " + demandReadyAge(idle+2*time.Second)
	if len(got) != 1 || !strings.Contains(got[0], want) || !strings.Contains(got[0], "withdrawn") {
		t.Fatalf("the next read of another store logged %q, want store-a's warning withdrawn (%q) and store-b dropped silently", got, want)
	}
	if st := h.status(lastRead + idle + 2*time.Second); len(st) != 0 {
		t.Fatalf("status after the drop = %+v, want none", st)
	}
	h.fail("store-b", lastRead+idle+3*time.Second)
	if st := h.status(lastRead + idle + 3*time.Second); len(st) != 1 || st[0].Store != "store-b" || st[0].Failures != 1 {
		t.Fatalf("store-b read again after its run was dropped = %+v, want a new run of 1", st)
	}
}

// Kills: an idle time a long patrol outlasts, which would withdraw the
// warning of a store read once a patrol. Three backoff maxima, or three
// patrols when that is longer.
func TestDemandReadyIdleCoversThePatrol(t *testing.T) {
	for _, tc := range []struct{ patrol, want time.Duration }{
		{0, 15 * time.Minute},
		{30 * time.Second, 15 * time.Minute},
		{10 * time.Minute, 30 * time.Minute},
	} {
		if got := demandReadyIdle(tc.patrol); got != tc.want {
			t.Errorf("demandReadyIdle(%s) = %s, want %s", tc.patrol, got, tc.want)
		}
	}
}

// Kills: a watch that changes what a read returns, which reads run, or what
// the backoff logs, and a partial result that starts a run. The same reads
// through a backoff with a watch and one without run the same fetches and
// return the same rows and errors, and the watched backoff logs the same
// lines plus the watch's own: its warning through the backoff's logger, and
// its recovered line. Ready answers partially before it fails and again after
// it recovers: the backoff holds no partial read, and the watch counts its run
// from the first outright failure and starts none after the recovery.
func TestDemandReadyWatchChangesNoRead(t *testing.T) {
	type result struct {
		read demandLiveRead
		at   time.Duration
		rows int
		err  string
	}
	// The open List fails for its first 3 minutes. Ready answers partially
	// for its first 2, fails outright until 20, answers whole until 25 and
	// partially again after.
	openAnswer := func(after time.Duration) error {
		if after < 3*time.Minute {
			return errLiveDemandDown
		}
		return nil
	}
	readyAnswer := func(after time.Duration) error {
		switch {
		case after < 2*time.Minute, after >= 25*time.Minute:
			return partialLiveDemand()
		case after < 20*time.Minute:
			return errLiveDemandDown
		}
		return nil
	}
	const end = 26 * time.Minute
	run := func(h *backoffHarness) (results []result, fetches int) {
		fetch := func(answer func(time.Duration) error) func() ([]beads.Bead, error) {
			return func() ([]beads.Bead, error) {
				fetches++
				err := answer(h.clk.Now().Sub(h.start))
				if err != nil && !beads.IsPartialResult(err) {
					return nil, err
				}
				return []beads.Bead{{ID: "gc-1"}}, err
			}
		}
		for after := time.Duration(0); after <= end; after += backoffTestPatrol {
			h.at(after)
			for _, r := range []struct {
				read   demandLiveRead
				answer func(time.Duration) error
			}{{demandLiveReadOpen, openAnswer}, {demandLiveReadReady, readyAnswer}} {
				rows, err := h.backoff.read("store-a", r.read, backoffTestPatrol, fetch(r.answer))
				results = append(results, result{read: r.read, at: after, rows: len(rows), err: errorText(err)})
			}
		}
		return results, fetches
	}
	plain, watched := newBackoffHarness(), newBackoffHarness()
	watched.backoff.watch = &demandReadyWatch{}
	plainResults, plainFetches := run(plain)
	watchedResults, watchedFetches := run(watched)
	if plainFetches != watchedFetches || !slices.Equal(plainResults, watchedResults) {
		t.Fatalf("the watch changed the reads: %d fetches with it, %d without; results equal: %t", watchedFetches, plainFetches, slices.Equal(plainResults, watchedResults))
	}
	added := watchLines(watched.logs())
	var rest []string
	for _, line := range watched.logs() {
		if !strings.HasPrefix(line, readyWatchLinePrefix) {
			rest = append(rest, line)
		}
	}
	if !slices.Equal(rest, plain.logs()) {
		t.Fatalf("the watched backoff logged other backoff lines than the plain one:\n%s\n---\n%s", strings.Join(rest, "\n"), strings.Join(plain.logs(), "\n"))
	}
	// The first outright failure is Ready's read at +2m, which nothing holds
	// back: the run starts there, not at the partial results before it.
	if len(added) < 2 || !strings.Contains(added[0], "store store-a has failed 3 consecutive times") || !strings.Contains(added[0], "(since 2026-12-27T12:02:00Z)") || !strings.Contains(added[len(added)-1], "store store-a succeeded again") {
		t.Fatalf("the watch logged %q, want its warning first, counting from the first outright failure at +2m, and its recovered line last", added)
	}
	if st := watched.backoff.watch.status(watched.start.Add(end)); len(st) != 0 {
		t.Fatalf("after the recovery and the partial results that followed it the watch holds %+v, want no run", st)
	}
	if watchLines(plain.logs()) != nil {
		t.Fatalf("a backoff without a watch logged %q", watchLines(plain.logs()))
	}
}

// Kills: a backoff that does not tell the watch about the reads it skips.
// While the backoff holds a failing Ready, the watch hears of the store only
// through those skips, so a reminder waits for none of the backoff's windows:
// it comes on the first pass 15 minutes after the warning, a skipped read,
// rather than with the next failure, up to a 5-minute window later. (The
// skips also keep the run of a store read once a long patrol from going idle
// between its failures.)
func TestDemandReadyWatchRemindsOnAReadTheBackoffSkips(t *testing.T) {
	h := newBackoffHarness()
	h.backoff.watch = &demandReadyWatch{}
	fetches := 0
	fail := func() ([]beads.Bead, error) { fetches++; return nil, errLiveDemandDown }
	type warning struct {
		at  time.Duration
		ran bool
	}
	var warnings []warning
	for after := time.Duration(0); after <= 18*time.Minute; after += backoffTestPatrol {
		h.at(after)
		logged, ran := len(watchLines(h.logs())), fetches
		_, _ = h.backoff.read("store-a", demandLiveReadReady, backoffTestPatrol, fail)
		if len(watchLines(h.logs())) > logged {
			warnings = append(warnings, warning{at: after, ran: fetches > ran})
		}
	}
	// At the 15 s patrol a failure that ends at once holds Ready for 15 s,
	// 30 s, 60 s and so on up to 5 minutes: it fails at +0, +15s and +45s,
	// which warns, and next at +12m45s and +17m45s.
	want := []warning{{at: 45 * time.Second, ran: true}, {at: 45*time.Second + demandReadyWarnEvery, ran: false}}
	if !slices.Equal(warnings, want) {
		t.Fatalf("the watch warned at %+v, want %+v: the reminder on the skipped pass 15 minutes after the warning", warnings, want)
	}
}

// Kills: a watch that counts with the backoff's own count. The backoff
// forgets a failing Ready that its store's failing open List holds back for
// longer than its window plus 5 minutes, and starts it over at one, so a
// store failing both reads would never warn. Both reads fail after spending
// the 90 s read budget, each pass reading the open List and then Ready as the
// lane does: the backoff forgets Ready's entry, but the watch counts on and
// warns at Ready's third consecutive failure.
func TestDemandReadyWatchCountsOnWhileTheBackoffForgetsTheRead(t *testing.T) {
	h := newBackoffHarness()
	h.backoff.watch = &demandReadyWatch{}
	readyFetches := 0
	spend := func(counter *int) func() ([]beads.Bead, error) {
		return func() ([]beads.Bead, error) {
			if counter != nil {
				*counter++
			}
			h.clk.Advance(backoffTestReadBudget)
			return nil, errLiveDemandDown
		}
	}
	readyKey := demandLiveBackoffKey{store: "store-a", read: demandLiveReadReady}
	forgotten := false
	for passes := 0; readyFetches < demandReadyWarnAfter; passes++ {
		if passes > 1000 {
			t.Fatalf("Ready ran %d time(s) in 1000 passes", readyFetches)
		}
		_, _ = h.backoff.read("store-a", demandLiveReadOpen, backoffTestPatrol, spend(nil))
		ran := readyFetches
		_, _ = h.backoff.read("store-a", demandLiveReadReady, backoffTestPatrol, spend(&readyFetches))
		if readyFetches > ran {
			h.backoff.mu.Lock()
			if e := h.backoff.entries[readyKey]; e != nil && e.failures < readyFetches {
				forgotten = true
			}
			h.backoff.mu.Unlock()
		}
		h.clk.Advance(backoffTestPatrol)
	}
	if !forgotten {
		t.Fatal("the backoff never started Ready's count over: the test no longer covers the count the watch must not share")
	}
	var warnings []string
	for _, line := range watchLines(h.logs()) {
		if strings.Contains(line, "has failed") {
			warnings = append(warnings, line)
		}
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "store store-a has failed 3 consecutive times") {
		t.Fatalf("the watch logged %q, want one warning at Ready's third failure", warnings)
	}
}

// Kills: a v2 lane whose leg reads never reach the watch. The lane reads a
// leg whose Ready keeps failing, and records each failure as before; at the
// third consecutive failure the city's watch warns, naming the leg's store as
// the backoff keys it, and the pass whose read answers again logs it
// recovered.
func TestExternalReadsLaneWarnsWhenALegsReadyKeepsFailing(t *testing.T) {
	ctx := context.Background()
	cityPath := t.TempDir()
	h := newBackoffHarness()
	h.backoff.watch = &demandReadyWatch{}
	t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	backing.fail(nil, errLiveDemandDown)
	lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: demandReadsTestConfig(), CityStore: store})
	lane.steps = nil
	awaitEveryRead(lane)
	storeKey := beads.PhysicalStoreKey(demandLabelKey(store))
	passAt := func(after time.Duration) {
		t.Helper()
		passAndJoin(ctx, at(lane, h.at(after)))
	}
	// At the lane's 15 s patrol a failure that ends at once holds Ready for
	// 15 s, then 30 s, then 60 s.
	passAt(0)
	passAt(15 * time.Second)
	if got := watchLines(h.logs()); len(got) != 0 {
		t.Fatalf("two failures logged %q", got)
	}
	passAt(45 * time.Second)
	wantReads(t, backing, "after three lane passes", 3, 3)
	if got := watchLines(h.logs()); len(got) != 1 || !strings.Contains(got[0], "store "+storeKey+" has failed 3 consecutive times") {
		t.Fatalf("the third failure logged %q, want the warning naming store %s", got, storeKey)
	}
	if leg, ok := recordedLeg(lane.recording(), store); !ok || !errors.Is(leg.ReadyAllErr, errLiveDemandDown) {
		t.Fatalf("the lane recorded %+v (ok=%t), want the failed Ready recorded as before", leg, ok)
	}
	backing.fail(nil, nil)
	passAt(105 * time.Second)
	wantReads(t, backing, "after the pass that answers", 4, 4)
	if got := watchLines(h.logs()); len(got) != 2 || !strings.Contains(got[1], "store "+storeKey+" succeeded again, after 3 consecutive failures") {
		t.Fatalf("the answering pass logged %q, want the recovered line after the warning", got)
	}
}

// Kills: a status that says a controller watches when it does not, or the
// reverse; one that judges keeps-failing by another threshold than the
// warning; ages measured from the wrong failure; and failure text kept
// unbounded or cut inside a rune.
func TestDemandReadyStatusForReportsTheControllersWatch(t *testing.T) {
	cityPath := t.TempDir()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	if got := demandReadyStatusFor(cityPath, now); got.Started || got.Watched || got.Stores != nil {
		t.Fatalf("status with no controller = %+v, want the zero status", got)
	}
	unregister := registerDemandLiveBackoff(context.Background(), cityPath, &demandLiveBackoff{})
	if got := demandReadyStatusFor(cityPath, now); !got.Started || got.Watched || got.WarnAfter != demandReadyWarnAfter || got.Stores != nil {
		t.Fatalf("status of a legacy controller = %+v, want started and not watched", got)
	}
	unregister()
	w := &demandReadyWatch{}
	t.Cleanup(registerDemandLiveBackoff(context.Background(), cityPath, &demandLiveBackoff{watch: w}))
	quiet := func(string, ...any) {}
	keyA := demandLiveBackoffKey{store: "store-a", read: demandLiveReadReady}
	for _, ago := range []time.Duration{10 * time.Minute, 9 * time.Minute, 8 * time.Minute} {
		w.answered(keyA, readyWatchPatrol, now.Add(-ago), errReadyWatchDown, quiet)
	}
	long := "x" + strings.Repeat("é", demandReadyFailureMax) // the cap falls inside a two-byte rune
	w.answered(demandLiveBackoffKey{store: "store-b", read: demandLiveReadReady}, readyWatchPatrol, now.Add(-time.Minute), errors.New(long), quiet)
	got := demandReadyStatusFor(cityPath, now)
	if !got.Started || !got.Watched || got.WarnAfter != demandReadyWarnAfter || len(got.Stores) != 2 {
		t.Fatalf("status of a v2 controller = %+v, want started, watched and two runs", got)
	}
	a, b := got.Stores[0], got.Stores[1]
	if a.Store != "store-a" || a.Failures != 3 || !a.KeepsFailing || a.FailingForMS != (10*time.Minute).Milliseconds() || a.LastFailureAgeMS != (8*time.Minute).Milliseconds() || a.LastFailure != errReadyWatchDown.Error() {
		t.Fatalf("store-a = %+v, want 3 failures that keep failing, over 10m, the last 8m ago", a)
	}
	if b.Store != "store-b" || b.Failures != 1 || b.KeepsFailing || b.FailingForMS != time.Minute.Milliseconds() {
		t.Fatalf("store-b = %+v, want 1 failure below the threshold", b)
	}
	if !utf8.ValidString(b.LastFailure) || !strings.HasSuffix(b.LastFailure, "…") || len(b.LastFailure) > demandReadyFailureMax+len("…") || !strings.HasPrefix(long, strings.TrimSuffix(b.LastFailure, "…")) {
		t.Fatalf("store-b's failure text is %d bytes (valid %t), want it clipped to %d on a rune boundary", len(b.LastFailure), utf8.ValidString(b.LastFailure), demandReadyFailureMax)
	}
}

// Kills: a controller socket that does not answer demand-ready. The verb
// replies with the city's watch as one JSON line.
func TestDemandReadyStatusOverTheControllerSocket(t *testing.T) {
	cityPath := t.TempDir()
	w := &demandReadyWatch{}
	t.Cleanup(registerDemandLiveBackoff(context.Background(), cityPath, &demandLiveBackoff{watch: w}))
	key := demandLiveBackoffKey{store: "store-a", read: demandLiveReadReady}
	start := time.Now().Add(-3 * time.Minute)
	for i := range demandReadyWarnAfter {
		w.answered(key, readyWatchPatrol, start.Add(time.Duration(i)*time.Minute), errReadyWatchDown, func(string, ...any) {})
	}

	server, client := net.Pipe()
	defer client.Close() //nolint:errcheck
	go handleControllerConn(server, cityPath, controllerHostingMode(""), func() {}, nil, nil, nil, nil, nil)
	if _, err := client.Write([]byte(demandReadyStatusCommand + "\n")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(client).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var st demandReadyStatus
	if err := json.Unmarshal(line, &st); err != nil {
		t.Fatalf("decode %q: %v", line, err)
	}
	if !st.Started || !st.Watched || len(st.Stores) != 1 || st.Stores[0].Store != "store-a" || st.Stores[0].Failures != 3 || !st.Stores[0].KeepsFailing {
		t.Fatalf("demand-ready replied %s", line)
	}
}

// Kills: a legacy controller that watches, whose warning would name v2's
// consequences (legacy tops a failed live Ready up from its cached tier and
// runs its repairs in its tick), and a v2 controller that does not watch.
func TestTickDeltaLanesWatchOnlyAV2ControllersReadyReads(t *testing.T) {
	for _, tc := range []struct {
		mode  reconcilerMode
		watch bool
	}{{reconcilerLegacy, false}, {reconcilerV2, true}} {
		ctx, cancel := context.WithCancel(context.Background())
		cr, _ := detachedOrphanRuntime(t)
		cr.cityPath = t.TempDir()
		cr.reconcilerDrift.running = tc.mode
		cr.startTickDeltaLanes(ctx, nil)
		b := demandLiveBackoffFor(cr.cityPath)
		cancel()
		if b == nil {
			t.Fatalf("%s: the delta lanes published no backoff", tc.mode)
		}
		if got := b.watch != nil; got != tc.watch {
			t.Fatalf("%s: the backoff watches its Ready reads = %t, want %t", tc.mode, got, tc.watch)
		}
	}
}

// Kills: a nil watch that panics or reports a run. A backoff without one
// (every legacy controller's) calls it on every read.
func TestDemandReadyWatchNilWatchesNothing(t *testing.T) {
	var w *demandReadyWatch
	key := demandLiveBackoffKey{store: "store-a", read: demandLiveReadReady}
	now := time.Now()
	for range demandReadyWarnAfter {
		w.answered(key, readyWatchPatrol, now, errReadyWatchDown, func(format string, args ...any) {
			t.Fatalf("a nil watch logged %q", fmt.Sprintf(format, args...))
		})
	}
	w.skipped(key, readyWatchPatrol, now, nil)
	if st := w.status(now); st != nil {
		t.Fatalf("a nil watch's status = %+v", st)
	}
}
