package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// vetoClock is a claim clock the tests move by hand: a veto read that "takes"
// d advances it by d, so the claim's budget arithmetic runs without sleeping.
type vetoClock struct{ now time.Time }

func (c *vetoClock) Now() time.Time          { return c.now }
func (c *vetoClock) advance(d time.Duration) { c.now = c.now.Add(d) }

// unjudged is a veto read's answer leaving every id unjudged with err.
func unjudged(ids []string, err error) beads.WorkOutcomeVerdicts {
	v := beads.WorkOutcomeVerdicts{Unjudged: map[string]error{}}
	for _, id := range ids {
		v.Unjudged[id] = err
	}
	return v
}

var errVetoStoreDown = errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")

// TestHookClaimRetriesAFailedVetoRead: a veto read that fails is retried after
// the work-query read's pacing, and a candidate the retry judges is claimed.
func TestHookClaimRetriesAFailedVetoRead(t *testing.T) {
	var reads [][]string
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-ready"))}
	c.readVerdicts = func(_ context.Context, _ string, _ []string, ids []string, _ beads.ListingRows) beads.WorkOutcomeVerdicts {
		reads = append(reads, ids)
		if len(reads) == 1 {
			return unjudged(ids, errVetoStoreDown)
		}
		return beads.WorkOutcomeVerdicts{}
	}

	code, result, stderr := c.run(vetoClaimOptions())
	if code != 0 || result.BeadID != "gc-ready" {
		t.Fatalf("claim = exit %d %+v, want gc-ready claimed after one retry; stderr=%s", code, result, stderr)
	}
	if want := [][]string{{"gc-ready"}, {"gc-ready"}}; !reflect.DeepEqual(reads, want) {
		t.Fatalf("veto reads = %v, want %v", reads, want)
	}
	if want := []time.Duration{hookClaimQueryRetryInterval}; !reflect.DeepEqual(c.sleeps, want) {
		t.Fatalf("pauses = %v, want %v", c.sleeps, want)
	}
}

// TestHookClaimRetriesVetoReadsThreeTimesPerStore: a store's veto reads share
// the work-query read's three retries. Once they are spent, a row reached
// later is not read again, and the invocation fails as a store read.
func TestHookClaimRetriesVetoReadsThreeTimesPerStore(t *testing.T) {
	var reads [][]string
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-a"), routedVetoRow("gc-b"))}
	c.readVerdicts = func(_ context.Context, _ string, _ []string, ids []string, _ beads.ListingRows) beads.WorkOutcomeVerdicts {
		reads = append(reads, ids)
		return unjudged(ids, errVetoStoreDown)
	}

	code, result, stderr := c.run(vetoClaimOptions())
	if code != 2 || result.Action != "" || len(c.claims) != 0 {
		t.Fatalf("claim = exit %d %+v after CAS %v, want exit 2 and no drain; stderr=%s", code, result, c.claims, stderr)
	}
	want := [][]string{{"gc-a"}, {"gc-a"}, {"gc-a"}, {"gc-a"}, {"gc-b"}}
	if !reflect.DeepEqual(reads, want) {
		t.Fatalf("veto reads = %v, want %v: three retries for the store, then gc-b judged once", reads, want)
	}
	if len(c.sleeps) != hookClaimQueryRetryAttempts {
		t.Fatalf("pauses = %v, want %d", c.sleeps, hookClaimQueryRetryAttempts)
	}
}

// TestHookClaimDoesNotRetryAnUnjudgeableVetoRead: a candidate another read
// cannot judge (beads.ErrWorkOutcomeUnjudgeable) is passed over at once.
func TestHookClaimDoesNotRetryAnUnjudgeableVetoRead(t *testing.T) {
	var reads [][]string
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-odd"), routedVetoRow("gc-ready"))}
	c.readVerdicts = func(_ context.Context, _ string, _ []string, ids []string, _ beads.ListingRows) beads.WorkOutcomeVerdicts {
		reads = append(reads, ids)
		if ids[0] == "gc-odd" {
			return unjudged(ids, fmt.Errorf("blocker \"gc-\\\"x\\\"\" cannot be looked up: %w", beads.ErrWorkOutcomeUnjudgeable))
		}
		return beads.WorkOutcomeVerdicts{}
	}

	if code, result, stderr := c.run(vetoClaimOptions()); code != 0 || result.BeadID != "gc-ready" {
		t.Fatalf("claim = exit %d %+v, want gc-ready claimed; stderr=%s", code, result, stderr)
	}
	if want := [][]string{{"gc-odd"}, {"gc-ready"}}; !reflect.DeepEqual(reads, want) || len(c.sleeps) != 0 {
		t.Fatalf("veto reads = %v after pauses %v, want %v and no pause", reads, c.sleeps, want)
	}
}

// TestHookClaimVetoRetryStaysInsideTheWindowAndTheCallerDeadline: a retry
// that would start past the claim window, or past the caller's deadline, is
// not made.
func TestHookClaimVetoRetryStaysInsideTheWindowAndTheCallerDeadline(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*hookClaimOps)
	}{
		{"claim window", func(ops *hookClaimOps) {
			ops.InvokedAt = time.Now()
			ops.ClaimWindow = hookClaimQueryRetryInterval / 2
		}},
		{"caller deadline", func(ops *hookClaimOps) {
			ops.CallerDeadline = func() (time.Time, bool) { return time.Now().Add(hookClaimQueryRetryInterval / 2), true }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-a"))}
			c.readVerdicts = func(_ context.Context, _ string, _ []string, ids []string, _ beads.ListingRows) beads.WorkOutcomeVerdicts {
				reads++
				return unjudged(ids, errVetoStoreDown)
			}
			ops := c.ops()
			tc.setup(&ops)
			var stdout, stderr bytes.Buffer
			if code := doHookClaim("query", "/city", vetoClaimOptions(), ops, &stdout, &stderr); code != 2 {
				t.Fatalf("claim exit = %d, want 2; stderr=%s", code, stderr.String())
			}
			if reads != 1 || len(c.sleeps) != 0 {
				t.Fatalf("veto reads = %d after pauses %v, want one read and no retry", reads, c.sleeps)
			}
		})
	}
}

// raceClaim drives the fresh-claim tier over [gc-lost, gc-ready]: gc-lost's
// claim is lost to another session, and gc-ready's veto read takes readTakes
// on clock. It returns each claim CAS's deadline, by bead.
func raceClaim(t *testing.T, readTakes time.Duration, callerDeadline func(start time.Time) (time.Time, bool)) (map[string]time.Time, int, string, *vetoClaim) {
	t.Helper()
	return raceClaimThrough(t, "doHookClaim", readTakes, callerDeadline)
}

// raceClaimThrough is raceClaim through door: the tests' single-store driver
// (doHookClaim) or the production fan-out (claimHookWorkWithRunner).
func raceClaimThrough(t *testing.T, door string, readTakes time.Duration, callerDeadline func(start time.Time) (time.Time, bool)) (map[string]time.Time, int, string, *vetoClaim) {
	t.Helper()
	clock := &vetoClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	start := clock.now
	deadlines := map[string]time.Time{}
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-lost"), routedVetoRow("gc-ready"))}
	c.readVerdicts = func(_ context.Context, _ string, _ []string, ids []string, _ beads.ListingRows) beads.WorkOutcomeVerdicts {
		if ids[0] == "gc-ready" {
			clock.advance(readTakes)
		}
		return beads.WorkOutcomeVerdicts{}
	}
	ops := c.ops()
	ops.Now = clock.Now
	ops.CallerDeadline = func() (time.Time, bool) { return callerDeadline(start) }
	ops.Claim = func(ctx context.Context, _ string, _ []string, id, assignee string) (beads.Bead, bool, error) {
		c.claims = append(c.claims, id)
		deadlines[id], _ = ctx.Deadline()
		if id == "gc-lost" {
			return beads.Bead{ID: id, Status: "in_progress", Assignee: "worker-2"}, false, nil
		}
		return beads.Bead{ID: id, Status: "in_progress", Assignee: assignee}, true, nil
	}
	var stdout, stderr bytes.Buffer
	var code int
	switch door {
	case "doHookClaim":
		code = doHookClaim("query", "/city", vetoClaimOptions(), ops, &stdout, &stderr)
	case "claimHookWorkWithRunner":
		run := func(string, string, []string) (string, error) { return c.rows, nil }
		code = claimHookWorkWithRunner("query", "/city", nil, []hookStore{{dir: "/city"}}, vetoClaimOptions(), ops, run, nil, &stdout, &stderr)
	default:
		t.Fatalf("unknown door %q", door)
	}
	return deadlines, code, stderr.String(), c
}

func noCallerDeadline(time.Time) (time.Time, bool) { return time.Time{}, false }

// TestHookClaimVetoReadAfterALostRaceKeepsTheClaimBudget: the tier's
// claim budget starts at gc-lost's claim and is shared, so before, the time
// gc-ready's veto read took came out of gc-ready's claim. The read's time is
// excused now: gc-ready's claim ends where gc-lost's did plus the read.
func TestHookClaimVetoReadAfterALostRaceKeepsTheClaimBudget(t *testing.T) {
	read := hookClaimMutationTimeout / 2
	deadlines, code, stderr, c := raceClaim(t, read, noCallerDeadline)
	if code != 0 || !reflect.DeepEqual(c.claims, []string{"gc-lost", "gc-ready"}) {
		t.Fatalf("claim exit = %d after CAS %v, want gc-ready claimed after gc-lost was lost; stderr=%s", code, c.claims, stderr)
	}
	// The contexts are real-clock; their spans come from the hand-moved one.
	if lost := deadlines["gc-ready"].Sub(deadlines["gc-lost"]); lost < -time.Second {
		t.Fatalf("gc-ready's claim ends %s before gc-lost's, want the same budget: the veto read's %s was spent from it", -lost, read)
	}
}

// TestHookClaimVetoReadLongerThanTheBudgetStillClaimsThroughEitherDoor: a veto
// read after a lost race that takes longer than the whole claim budget used to
// leave the next candidate's claim an expired context, and the tier drained
// no_work in silence with gc-ready judged claimable and never tried. Through
// the tests' single-store driver and the production fan-out alike, gc-ready
// is now claimed.
func TestHookClaimVetoReadLongerThanTheBudgetStillClaimsThroughEitherDoor(t *testing.T) {
	for _, door := range []string{"doHookClaim", "claimHookWorkWithRunner"} {
		t.Run(door, func(t *testing.T) {
			_, code, stderr, c := raceClaimThrough(t, door, 2*hookClaimMutationTimeout, noCallerDeadline)
			if code != 0 || !reflect.DeepEqual(c.claims, []string{"gc-lost", "gc-ready"}) {
				t.Fatalf("claim exit = %d after CAS %v, want gc-ready claimed after the slow veto read; stderr=%s", code, c.claims, stderr)
			}
		})
	}
}

// TestHookClaimExcusedVetoTimeEndsAtTheCeiling pins the budget's ceiling: the
// excused time extends the budget no further than the caller's deadline, and
// never shortens the budget's own reserved span.
func TestHookClaimExcusedVetoTimeEndsAtTheCeiling(t *testing.T) {
	read := hookClaimMutationTimeout / 2
	for _, tc := range []struct {
		name     string
		deadline time.Duration
		// lead is how much earlier gc-ready's claim ends than gc-lost's.
		lead time.Duration
	}{
		{"deadline past the extended budget", 2 * hookClaimMutationTimeout, 0},
		{"deadline inside the extension", hookClaimMutationTimeout + read/2, read / 2},
		{"deadline before the reserved span", hookClaimMutationTimeout - read/2, read},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deadlines, code, stderr, _ := raceClaim(t, read, func(start time.Time) (time.Time, bool) { return start.Add(tc.deadline), true })
			if code != 0 {
				t.Fatalf("claim exit = %d; stderr=%s", code, stderr)
			}
			lead := deadlines["gc-lost"].Sub(deadlines["gc-ready"])
			if diff := lead - tc.lead; diff < -time.Second || diff > time.Second {
				t.Fatalf("gc-ready's claim ends %s before gc-lost's, want %s", lead, tc.lead)
			}
		})
	}
}

// TestHookClaimRefusesWhenTheExtendedBudgetIsSpent: a claim budget the veto's
// reads extended runs out only at the claim's ceiling. Reaching it is no idle
// store: the candidate the veto let through is refused with exit 1 and no
// drain, where the budget's break used to drain no_work in silence.
func TestHookClaimRefusesWhenTheExtendedBudgetIsSpent(t *testing.T) {
	_, code, stderr, c := raceClaim(t, 2*hookClaimMutationTimeout, func(start time.Time) (time.Time, bool) {
		return start.Add(hookClaimMutationTimeout + time.Second), true
	})
	if code != 1 || !reflect.DeepEqual(c.claims, []string{"gc-lost"}) || c.drainAcked {
		t.Fatalf("claim exit = %d after CAS %v (drain acknowledged %t), want exit 1, gc-ready unclaimed and no drain; stderr=%s", code, c.claims, c.drainAcked, stderr)
	}
	if !strings.Contains(stderr, "refusing to claim gc-ready: the claim budget is spent") {
		t.Fatalf("stderr = %q, want the spent budget named", stderr)
	}
}

// TestHookClaimVetoReadEndsAtTheCallerDeadline: a veto read is cut at the
// caller's deadline, as at the claim window's end.
func TestHookClaimVetoReadEndsAtTheCallerDeadline(t *testing.T) {
	var readDeadline time.Time
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-ready"))}
	c.readVerdicts = func(ctx context.Context, _ string, _ []string, _ []string, _ beads.ListingRows) beads.WorkOutcomeVerdicts {
		readDeadline, _ = ctx.Deadline()
		return beads.WorkOutcomeVerdicts{}
	}
	ops := c.ops()
	callerDeadline := time.Now().Add(2 * time.Second)
	ops.CallerDeadline = func() (time.Time, bool) { return callerDeadline, true }
	var stdout, stderr bytes.Buffer
	if code := doHookClaim("query", "/city", vetoClaimOptions(), ops, &stdout, &stderr); code != 0 {
		t.Fatalf("claim exit = %d; stderr=%s", code, stderr.String())
	}
	if readDeadline.IsZero() || readDeadline.After(callerDeadline.Add(100*time.Millisecond)) {
		t.Fatalf("the veto read's deadline = %v, want no later than the caller's %v", readDeadline, callerDeadline)
	}
}
