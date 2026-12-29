package main

import (
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// The v2 controller's watch of its live demand Ready reads.
//
// Under the v2 reconciler the external-reads lane reads each demand leg's
// unfiltered live Ready (demandReads.ReadyAll) through the city's live-read
// backoff (demand_live_backoff.go), and the planner's pass serves what the
// lane recorded (allocator_backstop_lane.go). A store whose Ready read keeps
// failing, such as a hosted store that cannot finish the read within its
// read budget, stalls the loop on that leg:
//
//   - the demand-repairs step does not run: it waits until no demand leg's
//     read failed, and a failed read marks even the last good result the
//     lane keeps serving (keepLastGood);
//   - once that last good result is older than three patrols, or when there
//     was none, every template whose default scale_check reads the leg counts
//     no demand and reads partial, so no fresh pool session starts for it
//     (planFreshPoolSessionBead), and the assigned-work collection reads
//     partial, which makes the planner's allocation partial for the whole
//     city (newAllocSummary): the orphan-release step then releases no work
//     held by exited sessions and detects no stranded claims, and the work
//     ladder holds its fresh restarts.
//
// The backoff's skip line, whose count kept rising, said none of that.
// demandReadyWatch does. It counts, per store, the live Ready reads that
// failed outright since the last one that succeeded. A read the backoff
// skipped is not counted, since the store was not asked; a partial result
// neither counts nor clears, since the store answered, as in the backoff.
// Unlike the backoff's own count, a run is not forgotten while the store's
// other failing read holds the Ready read back: it ends only with a success,
// or once nothing has read the store for demandReadyIdle (the store was
// dropped or reopened as another store, whose key differs).
//
// When a store's run reaches demandReadyWarnAfter failures the watch logs a
// warning naming those consequences and the doctor fix for the repairs, logs
// it again at most every demandReadyWarnEvery while the read keeps failing,
// and logs one line when the run ends: recovered, on a success, or
// withdrawn, once the store is no longer read. Below the threshold it logs
// nothing; the backoff's skip line covers a read that failed once or twice.
// It logs through the backoff's logger, and only watches: it changes no read,
// no window and nothing a reader serves. gc doctor's v2-demand-ready check
// reports the same runs from the controller's memory, over the controller
// socket (demandReadyStatusCommand). The legacy reconciler serves a failed
// live Ready from its cached tier and runs its repairs in its tick, so its
// controller does not watch (a nil watch).

// demandReadyWarnAfter is how many consecutive outright failures make a
// store's live Ready read one that keeps failing. The backoff retries a
// failing read once per window, at least one patrol and doubling to 5
// minutes, so three failures in a row span at least two windows: about two
// minutes at the default 30 s patrol for a read that fails at once, and
// about eleven for one that spends its 90 s read budget. One failure is a
// blip and two can be a store restarting; by the third, at the default
// patrol, the leg's last good rows have gone stale too, so every consequence
// the warning names is in effect. Reads of the store that overlap can count
// two failures in one window: the lane's read and the demand repairs' read,
// started before either failed, both pass the backoff. The third failure,
// and the warning, can then come a window sooner, possibly while the leg's
// last good rows are still served.
const demandReadyWarnAfter = 3

// demandReadyWarnEvery is the least time between two warnings of one run
// while its read keeps failing: at most four lines an hour per run, under
// half the rate of the backoff's skip line at its 5-minute windows. A store
// that recovers and fails again starts a new run, which warns at its own
// third failure. The reminder comes with the first read of the store after
// it, run or skipped, which a store that keeps failing gets every patrol
// except while a read of it runs (at most two read budgets), so the last
// twenty minutes of the log show the warning while the read keeps failing.
const demandReadyWarnEvery = 15 * time.Minute

// demandReadyFailureMax caps the failure text a run keeps, so a warning and
// a socket reply stay small whatever a store's error says.
const demandReadyFailureMax = 2048

// demandReadyIdle is how long a run outlives the last read of its store: a
// read that ran, failed, answered partially or was skipped. A store still
// read is read every patrol, plus the time its reads take while it fails (at
// most two read budgets), so the longer of three patrols and three backoff
// maxima never drops one; a store that went that long unread is no longer
// read at all.
func demandReadyIdle(patrol time.Duration) time.Duration {
	return max(3*patrol, 3*demandLiveBackoffMax)
}

// demandReadyWatch remembers each store's run of failed live Ready reads, by
// the backoff's store key. The zero value is ready to use; a nil
// *demandReadyWatch watches nothing.
type demandReadyWatch struct {
	mu   sync.Mutex
	runs map[string]*demandReadyRun
}

// demandReadyRun is one store's live Ready reads that failed outright since
// the last one that succeeded.
type demandReadyRun struct {
	failures int
	// since and failed are when its first and its latest failure ended;
	// last is the latest failure's text, clipped.
	since  time.Time
	failed time.Time
	last   string
	// seen is when a read of the store last ran or was skipped, and idle
	// how long after it the run is dropped (demandReadyIdle).
	seen time.Time
	idle time.Duration
	// warned is when its warning was last logged; zero until it is.
	warned time.Time
}

// keepsFailing reports whether the run has reached the warning threshold:
// the warning, its reminders and the doctor check all judge by it.
func (r *demandReadyRun) keepsFailing() bool {
	return r.failures >= demandReadyWarnAfter
}

// demandReadyOutcome is what one live Ready read of a store did.
type demandReadyOutcome int

const (
	demandReadySucceeded demandReadyOutcome = iota // answered whole
	demandReadyFailed                              // failed outright
	demandReadyPartial                             // answered with a partial result
	demandReadySkipped                             // the backoff held it back
)

// skipped records that the backoff held back key's read at now.
func (w *demandReadyWatch) skipped(key demandLiveBackoffKey, patrol time.Duration, now time.Time, logf func(string, ...any)) {
	w.note(key, patrol, now, demandReadySkipped, "", logf)
}

// answered records how key's read, which ran, ended at now: err nil, a
// partial result, or an outright failure.
func (w *demandReadyWatch) answered(key demandLiveBackoffKey, patrol time.Duration, now time.Time, err error, logf func(string, ...any)) {
	switch {
	case err == nil:
		w.note(key, patrol, now, demandReadySucceeded, "", logf)
	case beads.IsPartialResult(err):
		w.note(key, patrol, now, demandReadyPartial, "", logf)
	default:
		w.note(key, patrol, now, demandReadyFailed, err.Error(), logf)
	}
}

// note records one outcome of key's read, when it is a Ready read, drops the
// runs no read has touched for their idle time, and logs what that changed,
// after the lock. logf nil is log.Printf.
func (w *demandReadyWatch) note(key demandLiveBackoffKey, patrol time.Duration, now time.Time, outcome demandReadyOutcome, failure string, logf func(string, ...any)) {
	if w == nil || key.read != demandLiveReadReady {
		return
	}
	w.mu.Lock()
	lines := w.dropIdleLocked(now)
	if line := w.recordLocked(key.store, patrol, now, outcome, failure); line != "" {
		lines = append(lines, line)
	}
	w.mu.Unlock()
	if logf == nil {
		logf = log.Printf
	}
	for _, line := range lines {
		logf("%s", line)
	}
}

// recordLocked applies one outcome to store's run and returns the line it
// logs, "" for none. Callers hold mu.
func (w *demandReadyWatch) recordLocked(store string, patrol time.Duration, now time.Time, outcome demandReadyOutcome, failure string) string {
	run := w.runs[store]
	if run == nil {
		if outcome != demandReadyFailed {
			return ""
		}
		if w.runs == nil {
			w.runs = make(map[string]*demandReadyRun)
		}
		run = &demandReadyRun{since: now}
		w.runs[store] = run
	}
	run.seen, run.idle = now, demandReadyIdle(patrol)
	switch outcome {
	case demandReadySucceeded:
		delete(w.runs, store)
		if run.warned.IsZero() {
			return ""
		}
		return demandReadyRecoveredLine(store, run, now)
	case demandReadyPartial:
		// The store answered: the run stands, unchanged, and no reminder
		// says it keeps failing while it answers.
		return ""
	case demandReadyFailed:
		run.failures++
		run.failed, run.last = now, clipDemandReadyFailure(failure)
		if run.keepsFailing() && run.warned.IsZero() {
			run.warned = now
			return demandReadyWarningLine(store, run, now)
		}
	}
	if !run.warned.IsZero() && now.Sub(run.warned) >= demandReadyWarnEvery {
		run.warned = now
		return demandReadyWarningLine(store, run, now)
	}
	return ""
}

// dropIdleLocked drops the runs whose store no read has touched for their
// idle time, and returns the withdrawn line of each one that had warned.
// Callers hold mu.
func (w *demandReadyWatch) dropIdleLocked(now time.Time) []string {
	var lines []string
	for store, run := range w.runs {
		if !run.idleAt(now) {
			continue
		}
		delete(w.runs, store)
		if !run.warned.IsZero() {
			lines = append(lines, demandReadyWithdrawnLine(store, run, now))
		}
	}
	sort.Strings(lines)
	return lines
}

// idleAt reports whether no read has touched the run's store for its idle
// time at now.
func (r *demandReadyRun) idleAt(now time.Time) bool {
	return now.Sub(r.seen) > r.idle
}

// demandReadyConsequences is what a failing live Ready read of subject stops,
// in plain words: subject is "that store" or "those stores".
func demandReadyConsequences(subject string) string {
	return "new pool sessions are not started for templates whose demand comes from " + subject +
		", and, across the city, work held by exited sessions is not released and demand repairs are skipped"
}

// demandReadyRepairsHint names the doctor fix for the repairs the controller
// skips meanwhile. That check reads the city's work legs live, as the
// demand pass does, so on a store slow enough to fail this read it runs past
// doctor's default 60 s per-check timeout: the command raises it.
const demandReadyRepairsHint = "run `gc doctor --check v2-demand-migrations --check-timeout 15m --fix` to apply the migration repairs meanwhile"

// demandReadyWarningLine is run's warning, and its reminder, at now.
func demandReadyWarningLine(store string, run *demandReadyRun, now time.Time) string {
	return fmt.Sprintf("demand: the live Ready read of store %s has failed %d consecutive times over %s (since %s). While it keeps failing, %s; %s, and `gc doctor --check v2-demand-ready` to see this state. Last failure: %s",
		store, run.failures, demandReadyAge(now.Sub(run.since)), run.since.UTC().Format(time.RFC3339), demandReadyConsequences("that store"), demandReadyRepairsHint, run.last)
}

// demandReadyRecoveredLine is the line a warned run logs when its read
// succeeds at now.
func demandReadyRecoveredLine(store string, run *demandReadyRun, now time.Time) string {
	return fmt.Sprintf("demand: the live Ready read of store %s succeeded again, after %d consecutive failures over %s (since %s); that store no longer stops new pool sessions, the release of work held by exited sessions, or demand repairs",
		store, run.failures, demandReadyAge(now.Sub(run.since)), run.since.UTC().Format(time.RFC3339))
}

// demandReadyWithdrawnLine is the line a warned run logs when it is dropped
// at now, its store no longer read.
func demandReadyWithdrawnLine(store string, run *demandReadyRun, now time.Time) string {
	return fmt.Sprintf("demand: the live Ready read of store %s, which failed %d consecutive times, has not run for %s: the controller no longer reads that store (a reload or a suspension dropped it, or it was reopened as another store), so the warning about it is withdrawn",
		store, run.failures, demandReadyAge(now.Sub(run.seen)))
}

// demandReadyAge renders a duration to the second.
func demandReadyAge(d time.Duration) string {
	return d.Round(time.Second).String()
}

// clipDemandReadyFailure caps s at demandReadyFailureMax bytes, cut on a
// rune boundary.
func clipDemandReadyFailure(s string) string {
	if len(s) <= demandReadyFailureMax {
		return s
	}
	return strings.ToValidUTF8(s[:demandReadyFailureMax], "") + "…"
}

// status is every run's state at now, by store, less the runs whose store is
// no longer read (the next read of any store drops them).
func (w *demandReadyWatch) status(now time.Time) []demandReadyStoreStatus {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]demandReadyStoreStatus, 0, len(w.runs))
	for store, run := range w.runs {
		if run.idleAt(now) {
			continue
		}
		out = append(out, demandReadyStoreStatus{
			Store:            store,
			Failures:         run.failures,
			KeepsFailing:     run.keepsFailing(),
			FailingForMS:     now.Sub(run.since).Milliseconds(),
			LastFailureAgeMS: now.Sub(run.failed).Milliseconds(),
			LastFailure:      run.last,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Store < out[j].Store })
	return out
}

// demandReadyStatusCommand asks the controller socket for
// demandReadyStatusFor.
const demandReadyStatusCommand = "demand-ready"

// demandReadyStatus is the controller's answer to demandReadyStatusCommand,
// which doctor reports (v2DemandReadyDoctorCheck). The zero value is a
// controller that has not started its demand reads for the city.
type demandReadyStatus struct {
	// Started: the controller's demand reads of the city run in this
	// process (its live-read backoff is published).
	Started bool `json:"started"`
	// Watched: the controller watches its live Ready reads, as a v2
	// controller does.
	Watched bool `json:"watched"`
	// WarnAfter is demandReadyWarnAfter, the failures that make a store's
	// read one that keeps failing.
	WarnAfter int `json:"warn_after"`
	// Stores are the stores whose live Ready read failed since its last
	// success, by store key.
	Stores []demandReadyStoreStatus `json:"stores,omitempty"`
}

// demandReadyStoreStatus is one store's run of failed live Ready reads.
type demandReadyStoreStatus struct {
	// Store is the backoff's key of the store, as the warning names it.
	Store string `json:"store"`
	// Failures counts the run's outright failures.
	Failures int `json:"failures"`
	// KeepsFailing: Failures reached WarnAfter, and the controller warned.
	KeepsFailing bool `json:"keeps_failing"`
	// FailingForMS is how long ago the run's first failure ended, and
	// LastFailureAgeMS its latest one.
	FailingForMS     int64 `json:"failing_for_ms"`
	LastFailureAgeMS int64 `json:"last_failure_age_ms"`
	// LastFailure is the latest failure's text, clipped.
	LastFailure string `json:"last_failure"`
}

// demandReadyStatusFor reads the watch of cityPath's controller at now.
func demandReadyStatusFor(cityPath string, now time.Time) demandReadyStatus {
	b := demandLiveBackoffFor(cityPath)
	if b == nil {
		return demandReadyStatus{}
	}
	st := demandReadyStatus{Started: true, WarnAfter: demandReadyWarnAfter}
	if b.watch != nil {
		st.Watched = true
		st.Stores = b.watch.status(now)
	}
	return st
}

// queryDemandReadyStatus asks the city's controller; one that does not
// answer, or predates the command, is an error.
func queryDemandReadyStatus(cityPath string) (demandReadyStatus, error) {
	var st demandReadyStatus
	resp, err := sendControllerCommandWithTimeouts(cityPath, demandReadyStatusCommand, 500*time.Millisecond, 500*time.Millisecond, 2*time.Second)
	if err == nil {
		err = json.Unmarshal(resp, &st)
	}
	return st, err
}
