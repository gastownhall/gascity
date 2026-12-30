package main

// How far, and when, a claim reads a store past the rows the work-outcome veto
// withheld there, driven through the production fan-out
// (claimHookWorkWithRunner) over a model of a ready queue that honors the
// continuation's grown window and withheld rows.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// withheldQueue models one store's ready queue, in bd's order, as the
// generated work query reads it. The first read ("query") serves the first
// window of rows. A continuation read honors the two variables the generated
// continuation reads: its limit is the window grown by
// $GC_HOOK_CONTINUATION_EXTRA, and the rows named in $GC_HOOK_WITHHELD drop out
// of it. runs records each read: its limit, the rows it dropped and served.
type withheldQueue struct {
	ids    []string
	rows   map[string]string
	window int
	runs   []string
}

func (q *withheldQueue) run(command, _ string, env []string) (string, error) {
	limit := q.window
	withheld := map[string]bool{}
	if command != "query" {
		var extra int
		if _, err := fmt.Sscan(hookClaimEnvValue(env, config.WorkQueryContinuationExtraEnv), &extra); err != nil {
			return "", fmt.Errorf("continuation read without %s: %w", config.WorkQueryContinuationExtraEnv, err)
		}
		limit += extra
		for _, id := range strings.Split(hookClaimEnvValue(env, config.WorkQueryWithheldEnv), ",") {
			if id != "" {
				withheld[id] = true
			}
		}
	}
	var out []string
	for i, id := range q.ids {
		if i >= limit {
			break
		}
		if !withheld[id] {
			out = append(out, q.rows[id])
		}
	}
	q.runs = append(q.runs, fmt.Sprintf("%s limit=%d dropped=%d served=%d", command, limit, len(withheld), len(out)))
	return vetoRows(out...), nil
}

// newWithheldQueue is a routed queue of n rows gc-w000.., each withheld by its
// own blocker closed blocked in ledger, with the claimable gc-ready inserted
// at index at (none when at < 0).
func newWithheldQueue(ledger *vetoLedger, n, at int) *withheldQueue {
	q := &withheldQueue{rows: map[string]string{}, window: config.RoutedReadyClaimWindow}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("gc-w%03d", i)
		ledger.blockedBy(id, fmt.Sprintf("gc-b%03d", i), "blocks", `{"gc.work_outcome":"blocked"}`)
		q.ids = append(q.ids, id)
		q.rows[id] = routedVetoRow(id)
	}
	if at >= 0 {
		q.ids = slices.Insert(q.ids, at, "gc-ready")
		q.rows["gc-ready"] = routedVetoRow("gc-ready")
	}
	return q
}

// claimFromStore claims once through the production fan-out over the one store
// at dir, whose work query run answers.
func claimFromStore(t *testing.T, run hookStoreRunner, dir string, opts hookClaimOptions, ops hookClaimOps) (int, hookClaimJSONResult, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := claimHookWorkWithRunner("query", dir, nil, []hookStore{{dir: dir}}, opts, ops, run, nil, &stdout, &stderr)
	var result hookClaimJSONResult
	if out := strings.TrimSpace(stdout.String()); out != "" {
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatalf("decoding the claim result %q: %v", out, err)
		}
	}
	return code, result, stderr.String()
}

// TestHookClaimReadsPastAFullWindowWhereTheSingleStoreDriverDrains: twenty
// withheld rows fill the routed window, and the claim reads past them to the
// row behind, through the production fan-out. The tests' single-store driver
// (doHookClaim) reads no continuation, so over the same first read it drains
// no_work.
func TestHookClaimReadsPastAFullWindowWhereTheSingleStoreDriverDrains(t *testing.T) {
	ledger := newVetoLedger(t)
	q := newWithheldQueue(ledger, config.RoutedReadyClaimWindow, config.RoutedReadyClaimWindow)
	c := &vetoClaim{t: t}
	code, result, stderr := claimFromStore(t, q.run, "/city", continuationOptions(), c.ops())
	if code != 0 || result.BeadID != "gc-ready" || !slices.Equal(c.claims, []string{"gc-ready"}) {
		t.Fatalf("claim = exit %d %+v after CAS %v, want gc-ready claimed past the withheld window; stderr=%s", code, result, c.claims, stderr)
	}
	if want := []string{"query limit=20 dropped=0 served=20", "continuation limit=60 dropped=20 served=1"}; !slices.Equal(q.runs, want) {
		t.Fatalf("runs = %q, want %q", q.runs, want)
	}

	first, _ := (&withheldQueue{ids: q.ids, rows: q.rows, window: q.window}).run("query", "", nil)
	d := &vetoClaim{t: t, rows: first}
	if code, result, stderr := d.run(continuationOptions()); code != 0 || result.Reason != hookClaimReasonNoWork || len(d.claims) != 0 {
		t.Fatalf("doHookClaim = exit %d %+v after CAS %v, want the no_work drain of a driver that reads no continuation; stderr=%s", code, result, d.claims, stderr)
	}
}

// TestHookClaimReadsAtMostOneHundredFortyRowsDeep pins the continuation's reach
// on the routed tier: three rounds grow the window to 20 + 3 x 40 rows. A
// claimable row at index 139 is claimed in the third round; one at 140 is not,
// and the store drains no_work with the diagnostic.
func TestHookClaimReadsAtMostOneHundredFortyRowsDeep(t *testing.T) {
	for _, tc := range []struct {
		at      int
		claimed bool
	}{{139, true}, {140, false}} {
		t.Run(fmt.Sprint(tc.at), func(t *testing.T) {
			ledger := newVetoLedger(t)
			q := newWithheldQueue(ledger, 150, tc.at)
			c := &vetoClaim{t: t}
			code, result, stderr := claimFromStore(t, q.run, "/city", continuationOptions(), c.ops())
			if len(q.runs) != 1+hookClaimWithheldContinuationRounds {
				t.Fatalf("runs = %q, want the first read and %d continuations", q.runs, hookClaimWithheldContinuationRounds)
			}
			if tc.claimed {
				if code != 0 || result.BeadID != "gc-ready" {
					t.Fatalf("claim = exit %d %+v, want gc-ready claimed in the third round; stderr=%s", code, result, stderr)
				}
				return
			}
			if code != 0 || result.Reason != hookClaimReasonNoWork || len(c.claims) != 0 || !strings.Contains(stderr, "3 bounded reads past them found nothing to claim") {
				t.Fatalf("claim = exit %d %+v after CAS %v, want a no_work drain after three rounds; stderr=%s", code, result, c.claims, stderr)
			}
		})
	}
}

// TestHookClaimReadsPastOnlyWhatTheVetoWithheld: a store is read past only when
// the veto withheld at least one row there. A row passed over for another
// reason, here an open row another session holds, is no window the veto
// filled, so the first read's answer stands.
func TestHookClaimReadsPastOnlyWhatTheVetoWithheld(t *testing.T) {
	newVetoLedger(t)
	held := `{"id":"gc-held","title":"gc-held","status":"open","priority":2,"assignee":"worker-2","issue_type":"task","dependency_count":0,"metadata":{"gc.routed_to":"worker"}}`
	store := &continuationStore{first: vetoRows(held)}
	c := &vetoClaim{t: t}
	code, result, stderr := claimFromStore(t, store.run, "/city", continuationOptions(), c.ops())
	if len(store.runs) != 1 {
		t.Fatalf("work query runs = %q, want the first read alone: nothing was withheld", store.runs)
	}
	if code != 0 || result.Reason != hookClaimReasonNoWork || strings.Contains(stderr, "bounded read") {
		t.Fatalf("claim = exit %d %+v, want a plain no_work drain; stderr=%s", code, result, stderr)
	}
}

// TestHookClaimRemembersReadsPastWithheldRowsPerStore: the memo's key names the
// store. One store's remembered read past its withheld rows does not answer
// for another store whose first answer is byte-identical.
func TestHookClaimRemembersReadsPastWithheldRowsPerStore(t *testing.T) {
	ledger := newVetoLedger(t)
	rows, _ := withheldRows(ledger, 1, 2)
	memo := &memMemo{ttl: 30 * time.Second}
	clock := &vetoClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	for _, dir := range []string{"/city", "/city/rigs/other"} {
		store := &continuationStore{first: vetoRows(rows...)}
		c := &vetoClaim{t: t}
		ops := c.ops()
		ops.Now = clock.Now
		ops.WithheldMemo = memo
		claimFromStore(t, store.run, dir, continuationOptions(), ops)
		if len(store.runs) != 2 {
			t.Fatalf("%s: runs = %q, want its own read past the withheld rows", dir, store.runs)
		}
	}
}

// withholdingEveryRow is a veto read that withholds every id it is asked about,
// and calls took first, as the read's own time passing.
func withholdingEveryRow(took func()) hookReadWorkOutcomeVerdictsFunc {
	return func(_ context.Context, _ string, _ []string, ids []string, _ beads.ListingRows) beads.WorkOutcomeVerdicts {
		took()
		v := beads.WorkOutcomeVerdicts{Withheld: map[string]string{}}
		for _, id := range ids {
			v.Withheld[id] = "gc-b"
		}
		return v
	}
}

// TestHookClaimStopsReadingPastWithheldRowsWhenTimeRunsOut: no read past
// withheld rows starts once the caller's deadline has passed or the claim
// window is spent, before the first round or between rounds, and the claim
// says why it stopped before its drain.
func TestHookClaimStopsReadingPastWithheldRowsWhenTimeRunsOut(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		// slowRead is the veto read, counted from 1, that takes 90 s.
		slowRead int
		deadline bool
		runs     int
		line     string
	}{
		{
			"caller deadline, before the first round", 1, true, 1,
			"not reading store /city past its 1 row withheld by the gc.work_outcome=blocked veto: the caller's deadline has passed",
		},
		{
			"caller deadline, between rounds", 2, true, 2,
			"stopped reading store /city past its 2 rows withheld by the gc.work_outcome=blocked veto after 1 bounded read: the caller's deadline has passed",
		},
		{
			"claim window, before the first round", 1, false, 1,
			"not reading store /city past its 1 row withheld by the gc.work_outcome=blocked veto: the claim window is spent",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := &vetoClock{now: start}
			reads := 0
			c := &vetoClaim{t: t}
			c.readVerdicts = withholdingEveryRow(func() {
				if reads++; reads == tc.slowRead {
					clock.advance(90 * time.Second)
				}
			})
			ops := c.ops()
			ops.Now = clock.Now
			if tc.deadline {
				ops.CallerDeadline = func() (time.Time, bool) { return start.Add(time.Minute), true }
			} else {
				ops.ClaimWindow = time.Minute
			}
			store := &continuationStore{first: vetoRows(routedVetoRow("gc-w01")), rounds: []string{vetoRows(routedVetoRow("gc-w02")), vetoRows(routedVetoRow("gc-w03"))}}
			code, result, stderr := claimFromStore(t, store.run, "/city", continuationOptions(), ops)
			if len(store.runs) != tc.runs {
				t.Fatalf("work query runs = %q, want %d", store.runs, tc.runs)
			}
			if code != 0 || result.Reason != hookClaimReasonNoWork || !strings.Contains(stderr, tc.line) {
				t.Fatalf("claim = exit %d %+v, want a no_work drain that says %q; stderr=%s", code, result, tc.line, stderr)
			}
		})
	}
}

// TestHookClaimContinuationRetriesStopAtTheCallerDeadline: a failed read past
// withheld rows is retried only while the retry would start before the
// caller's deadline, as inside the claim window. Here the deadline falls
// before the first retry, so the read is not retried and the claim ends as a
// failed store read.
func TestHookClaimContinuationRetriesStopAtTheCallerDeadline(t *testing.T) {
	ledger := newVetoLedger(t)
	rows, _ := withheldRows(ledger, 1, 2)
	store := &continuationStore{first: vetoRows(rows...), fail: errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")}
	c := &vetoClaim{t: t}
	ops := c.ops()
	ops.CallerDeadline = func() (time.Time, bool) { return time.Now().Add(hookClaimQueryRetryInterval / 2), true }
	code, result, stderr := claimFromStore(t, store.run, "/city", continuationOptions(), ops)
	if code != 2 || result.Action != "" || c.drainAcked {
		t.Fatalf("claim = exit %d %+v (drain acknowledged %t), want exit 2 and no drain; stderr=%s", code, result, c.drainAcked, stderr)
	}
	if len(store.runs) != 2 || len(c.sleeps) != 0 {
		t.Fatalf("work query runs = %q after pauses %v, want one continuation read and no retry", store.runs, c.sleeps)
	}
	if !strings.Contains(stderr, "continuation read retries stopped: the caller's deadline passes before the next retry could run") {
		t.Fatalf("stderr = %q, want the stopped retries named", stderr)
	}
}
