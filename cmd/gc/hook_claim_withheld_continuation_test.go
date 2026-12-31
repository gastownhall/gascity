package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
)

// continuationStore is one store's work query: "query" answers first, and
// each run of the withheld continuation, "continuation", answers the next of
// rounds ("[]" once they run out). runs records each query run, with the
// withheld ids and window growth it was handed.
type continuationStore struct {
	first  string
	rounds []string
	fail   error
	runs   []string
}

func (s *continuationStore) run(command, _ string, env []string) (string, error) {
	if command == "query" {
		s.runs = append(s.runs, "query")
		return s.first, nil
	}
	s.runs = append(s.runs, fmt.Sprintf("continuation withheld=%s extra=%s",
		hookClaimEnvValue(env, config.WorkQueryWithheldEnv), hookClaimEnvValue(env, config.WorkQueryContinuationExtraEnv)))
	if s.fail != nil {
		return "", s.fail
	}
	i := len(s.runs) - 2
	if i < len(s.rounds) {
		return s.rounds[i], nil
	}
	return "[]", nil
}

// withheldRows returns n routed rows gc-w01.., each withheld by its own
// blocker closed blocked in ledger, and their ids.
func withheldRows(ledger *vetoLedger, from, n int) ([]string, []string) {
	var rows, ids []string
	for i := from; i < from+n; i++ {
		id := fmt.Sprintf("gc-w%02d", i)
		ledger.blockedBy(id, fmt.Sprintf("gc-b%02d", i), "blocks", `{"gc.work_outcome":"blocked"}`)
		rows, ids = append(rows, routedVetoRow(id)), append(ids, id)
	}
	return rows, ids
}

// memMemo is a hookWithheldMemo in memory.
type memMemo struct {
	entries map[string]hookWithheldMemoEntry
	ttl     time.Duration
}

func (m *memMemo) fresh(key, withheld, frontier string, now time.Time) (time.Duration, bool) {
	e, ok := m.entries[key]
	if !ok || e.Withheld != withheld || e.Frontier != frontier {
		return 0, false
	}
	return now.Sub(e.At), now.Sub(e.At) < m.ttl
}

func (m *memMemo) record(key, withheld, frontier string, now time.Time) {
	if m.entries == nil {
		m.entries = map[string]hookWithheldMemoEntry{}
	}
	m.entries[key] = hookWithheldMemoEntry{Withheld: withheld, Frontier: frontier, At: now}
}

// continuationClaim claims from store once, through the fan-out, with the
// continuation on, and returns the exit code, the claim result and stderr.
func continuationClaim(t *testing.T, store *continuationStore, opts hookClaimOptions, ops hookClaimOps) (int, hookClaimJSONResult, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := claimHookWorkWithRunner("query", "/city", nil, []hookStore{{dir: "/city"}}, opts, ops, store.run, nil, &stdout, &stderr)
	var result hookClaimJSONResult
	if out := strings.TrimSpace(stdout.String()); out != "" {
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatalf("decoding the claim result %q: %v", out, err)
		}
	}
	return code, result, stderr.String()
}

func continuationOptions() hookClaimOptions {
	opts := vetoClaimOptions()
	opts.WithheldContinuation = "continuation"
	return opts
}

// TestHookClaimReadsPastAWindowOfWithheldRows: twenty withheld rows
// fill the first read, and the row the controller counts behind them is
// claimed by one bounded read past them. That read names the withheld rows and
// grows the window by them and one page, and its rows are judged together.
func TestHookClaimReadsPastAWindowOfWithheldRows(t *testing.T) {
	ledger := newVetoLedger(t)
	rows, withheld := withheldRows(ledger, 1, 20)
	store := &continuationStore{first: vetoRows(rows...), rounds: []string{vetoRows(routedVetoRow("gc-ready"))}}
	c := &vetoClaim{t: t}

	code, result, stderr := continuationClaim(t, store, continuationOptions(), c.ops())
	if code != 0 || result.BeadID != "gc-ready" || !reflect.DeepEqual(c.claims, []string{"gc-ready"}) {
		t.Fatalf("claim = exit %d %+v after CAS %v, want gc-ready claimed; stderr=%s", code, result, c.claims, stderr)
	}
	want := []string{"query", "continuation withheld=" + strings.Join(withheld, ",") + " extra=40"}
	if !reflect.DeepEqual(store.runs, want) {
		t.Fatalf("work query runs = %q, want %q", store.runs, want)
	}
	reads := []string{
		"dep list gc-w01 gc-w01", "show gc-b01",
		"dep list " + strings.Join(withheld[1:], " "), "show gc-b02 gc-b03 gc-b04 gc-b05 gc-b06 gc-b07 gc-b08 gc-b09 gc-b10 gc-b11 gc-b12 gc-b13 gc-b14 gc-b15 gc-b16 gc-b17 gc-b18 gc-b19 gc-b20",
		"dep list gc-ready gc-ready",
	}
	if !reflect.DeepEqual(ledger.reads, reads) {
		t.Fatalf("veto reads = %q, want %q", ledger.reads, reads)
	}
}

// TestHookClaimJudgesRowsPastTheWithheldOnesInRankOrder:
// the rows a read past withheld ones serves get the whole veto. The first of
// them is withheld too, and the next is claimed; both are judged in one read.
func TestHookClaimJudgesRowsPastTheWithheldOnesInRankOrder(t *testing.T) {
	ledger := newVetoLedger(t)
	rows, _ := withheldRows(ledger, 1, 2)
	more, _ := withheldRows(ledger, 3, 1)
	store := &continuationStore{first: vetoRows(rows...), rounds: []string{vetoRows(more[0], routedVetoRow("gc-ready"), routedVetoRow("gc-after"))}}
	c := &vetoClaim{t: t}

	code, result, stderr := continuationClaim(t, store, continuationOptions(), c.ops())
	if code != 0 || result.BeadID != "gc-ready" || !reflect.DeepEqual(c.claims, []string{"gc-ready"}) {
		t.Fatalf("claim = exit %d %+v after CAS %v, want gc-ready claimed; stderr=%s", code, result, c.claims, stderr)
	}
	if !strings.Contains(stderr, "skipping gc-w03: its blocker gc-b03 closed with gc.work_outcome=blocked") {
		t.Fatalf("stderr = %q, want gc-w03 withheld", stderr)
	}
	if last := ledger.reads[len(ledger.reads)-2:]; !reflect.DeepEqual(last, []string{"dep list gc-w03 gc-ready gc-after", "show gc-b03"}) {
		t.Fatalf("the continuation's veto reads = %q, want its rows judged together", last)
	}
}

// TestHookClaimReadsPastWithheldRowsAtMostThreeTimes: each
// read past withheld rows that finds only more of them is followed by another,
// with the grown withheld set, up to three; then the claim drains no_work and
// says why. Nothing is read unbounded: every read is the windows grown by the
// withheld set and one page.
func TestHookClaimReadsPastWithheldRowsAtMostThreeTimes(t *testing.T) {
	ledger := newVetoLedger(t)
	rows, _ := withheldRows(ledger, 1, 20)
	var rounds []string
	for i := 21; i <= 24; i++ {
		more, _ := withheldRows(ledger, i, 1)
		rounds = append(rounds, vetoRows(more...))
	}
	store := &continuationStore{first: vetoRows(rows...), rounds: rounds}
	c := &vetoClaim{t: t}

	code, result, stderr := continuationClaim(t, store, continuationOptions(), c.ops())
	if code != 0 || result.Action != "drain" || result.Reason != hookClaimReasonNoWork || len(c.claims) != 0 {
		t.Fatalf("claim = exit %d %+v after CAS %v, want a no_work drain; stderr=%s", code, result, c.claims, stderr)
	}
	if len(store.runs) != 1+hookClaimWithheldContinuationRounds {
		t.Fatalf("work query runs = %q, want the first read and %d continuations", store.runs, hookClaimWithheldContinuationRounds)
	}
	for i, extra := range []string{"extra=40", "extra=41", "extra=42"} {
		if !strings.HasSuffix(store.runs[1+i], extra) {
			t.Fatalf("continuation %d = %q, want the window grown to %s", i+1, store.runs[1+i], extra)
		}
	}
	if !strings.Contains(stderr, "claimed nothing in store /city: the gc.work_outcome=blocked veto withholds 23 rows there, and 3 bounded reads past them found nothing to claim") {
		t.Fatalf("stderr = %q, want the diagnostic", stderr)
	}
}

// TestHookClaimStopsReadingPastWithheldRowsWhenNothingMoreIsWithheld: a read
// past withheld rows that withholds nothing new has shown everything behind
// them; the claim drains no_work after it.
func TestHookClaimStopsReadingPastWithheldRowsWhenNothingMoreIsWithheld(t *testing.T) {
	ledger := newVetoLedger(t)
	rows, _ := withheldRows(ledger, 1, 3)
	store := &continuationStore{first: vetoRows(rows...)}
	c := &vetoClaim{t: t}

	code, result, stderr := continuationClaim(t, store, continuationOptions(), c.ops())
	if code != 0 || result.Reason != hookClaimReasonNoWork || len(store.runs) != 2 {
		t.Fatalf("claim = exit %d %+v after runs %q, want one continuation and a no_work drain; stderr=%s", code, result, store.runs, stderr)
	}
	if !strings.Contains(stderr, "and 1 bounded read past them found nothing to claim") {
		t.Fatalf("stderr = %q, want the diagnostic", stderr)
	}
}

// TestHookClaimReadsPastWithheldRowsOnlyWhenTheyHidWork pins the trigger: a
// store is read past its withheld rows only when they are what kept it from
// claiming. A claim race lost, a claim that errored and a veto read that
// failed each leave the first read's answer as it was, and a custom work query
// has no continuation to read.
func TestHookClaimReadsPastWithheldRowsOnlyWhenTheyHidWork(t *testing.T) {
	for _, tc := range []struct {
		name  string
		free  bool
		setup func(*vetoLedger, *hookClaimOptions, *hookClaimOps)
	}{
		{"a claim race was lost", true, func(_ *vetoLedger, _ *hookClaimOptions, ops *hookClaimOps) {
			ops.Claim = func(_ context.Context, _ string, _ []string, id, _ string) (beads.Bead, bool, error) {
				return beads.Bead{ID: id, Status: "in_progress", Assignee: "worker-2"}, false, nil
			}
		}},
		{"an assignment's claim race was lost", false, func(_ *vetoLedger, _ *hookClaimOptions, ops *hookClaimOps) {
			ops.Claim = func(_ context.Context, _ string, _ []string, id, _ string) (beads.Bead, bool, error) {
				return beads.Bead{ID: id, Status: "in_progress", Assignee: "worker-2"}, false, nil
			}
		}},
		{"a claim errored", true, func(_ *vetoLedger, _ *hookClaimOptions, ops *hookClaimOps) {
			ops.Claim = func(context.Context, string, []string, string, string) (beads.Bead, bool, error) {
				return beads.Bead{}, false, errors.New("exit status 1: Error: write conflict")
			}
		}},
		{"a veto read failed", true, func(l *vetoLedger, _ *hookClaimOptions, _ *hookClaimOps) {
			l.fail["gc-free"] = errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")
		}},
		{"a custom work query", false, func(_ *vetoLedger, opts *hookClaimOptions, _ *hookClaimOps) {
			opts.WithheldContinuation = ""
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledger := newVetoLedger(t)
			rows, _ := withheldRows(ledger, 1, 1)
			if tc.free {
				rows = append(rows, routedVetoRow("gc-free"))
			}
			if strings.HasPrefix(tc.name, "an assignment") {
				rows = append(rows, assignedVetoRow("gc-mine", "open"))
			}
			store := &continuationStore{first: vetoRows(rows...), rounds: []string{vetoRows(routedVetoRow("gc-ready"))}}
			c := &vetoClaim{t: t}
			opts, ops := continuationOptions(), c.ops()
			tc.setup(ledger, &opts, &ops)

			continuationClaim(t, store, opts, ops)
			if !reflect.DeepEqual(store.runs, []string{"query"}) {
				t.Fatalf("work query runs = %q, want the first read alone", store.runs)
			}
		})
	}
}

// TestHookClaimRemembersAReadPastWithheldRowsThatFoundNothing pins condition
// (h): a read past withheld rows that found nothing is not repeated by the
// next claim of the same session while the rows withheld and the store's
// first answer are unchanged, for the memo's TTL. An expired entry, a changed
// first answer, or another session reads past them again.
func TestHookClaimRemembersAReadPastWithheldRowsThatFoundNothing(t *testing.T) {
	ledger := newVetoLedger(t)
	rows, _ := withheldRows(ledger, 1, 2)
	memo := &memMemo{ttl: 30 * time.Second}
	clock := &vetoClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	claim := func(first string, opts hookClaimOptions) (*continuationStore, string) {
		store := &continuationStore{first: first}
		c := &vetoClaim{t: t}
		ops := c.ops()
		ops.Now = clock.Now
		ops.WithheldMemo = memo
		_, _, stderr := continuationClaim(t, store, opts, ops)
		return store, stderr
	}
	first := vetoRows(rows...)

	if store, _ := claim(first, continuationOptions()); len(store.runs) != 2 {
		t.Fatalf("first claim runs = %q, want a read past the withheld rows", store.runs)
	}
	clock.advance(10 * time.Second)
	store, stderr := claim(first, continuationOptions())
	if len(store.runs) != 1 || !strings.Contains(stderr, "not reading store /city past its 2 rows withheld by the gc.work_outcome=blocked veto: a read past them 10s ago found nothing to claim, and its first answer is unchanged") {
		t.Fatalf("second claim runs = %q, stderr = %q, want the read remembered", store.runs, stderr)
	}
	// Another session's claim, while the first session's entry is fresh.
	other := continuationOptions()
	other.Assignee, other.IdentityCandidates = "worker-2", []string{"worker-2"}
	if store, _ := claim(first, other); len(store.runs) != 2 {
		t.Fatalf("another session's runs = %q, want its own read past the withheld rows", store.runs)
	}
	clock.advance(25 * time.Second)
	if store, _ := claim(first, continuationOptions()); len(store.runs) != 2 {
		t.Fatalf("runs after the TTL = %q, want the read past the withheld rows again", store.runs)
	}
	// A row this session may not claim changes the first answer and nothing
	// else, while the entry just recorded is fresh: the frontier moved, so the
	// rows past it are read again.
	taken := `{"id":"gc-taken","title":"gc-taken","status":"open","assignee":"worker-9","issue_type":"task","dependency_count":0,"metadata":{"gc.routed_to":"worker"}}`
	if store, _ := claim(vetoRows(append(rows, taken)...), continuationOptions()); len(store.runs) != 2 {
		t.Fatalf("changed frontier runs = %q, want a read past the withheld rows", store.runs)
	}
}

// TestHookWithheldMemoFileKeepsFreshEntries pins the memo's file: an entry is
// fresh for its TTL while its withheld set and frontier match, a write drops
// expired entries, and a file that does not read remembers nothing.
func TestHookWithheldMemoFileKeepsFreshEntries(t *testing.T) {
	city := t.TempDir()
	memo := newHookWithheldMemoFile(city, 30*time.Second)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	memo.record("old", "w", "f", at)
	memo.record("key", "w", "f", at.Add(20*time.Second))
	if age, fresh := memo.fresh("key", "w", "f", at.Add(25*time.Second)); !fresh || age != 5*time.Second {
		t.Fatalf("fresh = %s, %t, want 5s and fresh", age, fresh)
	}
	for _, tc := range []struct{ name, withheld, frontier string }{{"withheld changed", "w2", "f"}, {"frontier changed", "w", "f2"}} {
		if _, fresh := memo.fresh("key", tc.withheld, tc.frontier, at.Add(25*time.Second)); fresh {
			t.Fatalf("%s: the entry is still fresh", tc.name)
		}
	}
	if _, fresh := memo.fresh("key", "w", "f", at.Add(50*time.Second)); fresh {
		t.Fatal("the entry is fresh past its TTL")
	}
	memo.record("new", "w", "f", at.Add(40*time.Second))
	path := filepath.Join(citylayout.RuntimeDataDir(city), hookWithheldMemoFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries map[string]hookWithheldMemoEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	if _, kept := entries["old"]; kept || len(entries) != 2 {
		t.Fatalf("entries = %v, want the expired one dropped", entries)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, fresh := memo.fresh("new", "w", "f", at.Add(41*time.Second)); fresh {
		t.Fatal("an unreadable memo answered fresh")
	}
	if newHookWithheldMemoFile("", time.Minute) != nil || newHookWithheldMemoFile(city, 0) != nil {
		t.Fatal("a memo without a city or a TTL remembers")
	}
}

// TestHookClaimFailedReadPastWithheldRowsIsAStoreFailure: a read past
// withheld rows that fails, after the work query's retries, ends the claim as
// a failed store read, never as no_work: the controller counted the work
// behind them.
func TestHookClaimFailedReadPastWithheldRowsIsAStoreFailure(t *testing.T) {
	ledger := newVetoLedger(t)
	rows, _ := withheldRows(ledger, 1, 2)
	store := &continuationStore{first: vetoRows(rows...), fail: errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")}
	c := &vetoClaim{t: t}

	code, result, stderr := continuationClaim(t, store, continuationOptions(), c.ops())
	if code != 2 || result.Action != "" || c.drainAcked {
		t.Fatalf("claim = exit %d %+v (drain acknowledged %t), want exit 2 and no drain; stderr=%s", code, result, c.drainAcked, stderr)
	}
	if !strings.Contains(stderr, "reading store /city past its 2 rows withheld by the gc.work_outcome=blocked veto") {
		t.Fatalf("stderr = %q, want the failed read named", stderr)
	}
	if len(store.runs) != 1+1+hookClaimQueryRetryAttempts || len(c.sleeps) != hookClaimQueryRetryAttempts {
		t.Fatalf("work query runs = %q after pauses %v, want the continuation retried %d times", store.runs, c.sleeps, hookClaimQueryRetryAttempts)
	}
}

// TestHookClaimReadsPastAWithheldAssignedHead: the assigned-ready tier serves
// one row, so a withheld assignment at its head hid the next one. The read
// past it serves the next assignment, which is claimed.
func TestHookClaimReadsPastAWithheldAssignedHead(t *testing.T) {
	ledger := newVetoLedger(t)
	ledger.blockedBy("gc-mine-1", "gc-b", "blocks", `{"gc.work_outcome":"blocked"}`)
	store := &continuationStore{first: vetoRows(assignedVetoRow("gc-mine-1", "open")), rounds: []string{vetoRows(assignedVetoRow("gc-mine-2", "open"))}}
	c := &vetoClaim{t: t}

	code, result, stderr := continuationClaim(t, store, continuationOptions(), c.ops())
	if code != 0 || result.BeadID != "gc-mine-2" || result.Reason != "ready_assignment" {
		t.Fatalf("claim = exit %d %+v, want gc-mine-2 promoted; stderr=%s", code, result, stderr)
	}
}

// TestHookClaimReadPastWithheldRowsSkipsTheDrainProbe: a read past withheld
// rows is a second read of a store this invocation fenced moments ago, so it
// does not probe the drain fence again.
func TestHookClaimReadPastWithheldRowsSkipsTheDrainProbe(t *testing.T) {
	for _, tc := range []struct{ round, probes int }{{0, 1}, {1, 0}} {
		c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-w01"))}
		c.readVerdicts = func(_ context.Context, _ string, _ []string, ids []string, _ beads.ListingRows) beads.WorkOutcomeVerdicts {
			v := beads.WorkOutcomeVerdicts{Withheld: map[string]string{}}
			for _, id := range ids {
				v.Withheld[id] = "gc-b01"
			}
			return v
		}
		ops := c.ops()
		probes := 0
		ops.DrainPending = func(string) (bool, error) {
			probes++
			return false, nil
		}
		opts := continuationOptions()
		opts.Env = []string{"GC_SESSION_ID=gc-session-1"}
		opts.continuationRound = tc.round
		var stdout, stderr bytes.Buffer
		if res := tryHookClaim("query", "/city", &opts, &ops, &stdout, &stderr); res.terminal || probes != tc.probes {
			t.Fatalf("round %d: result terminal %t after %d drain probes, want none terminal and %d probes; stderr=%s", tc.round, res.terminal, probes, tc.probes, stderr.String())
		}
	}
}

// TestHookClaimWithheldContinuationQueryIsTheGeneratedQuerysOwn: the claim
// reads past withheld rows with the continuation of the agent's generated
// query, and with nothing for a custom work_query or where the veto is off.
func TestHookClaimWithheldContinuationQueryIsTheGeneratedQuerysOwn(t *testing.T) {
	cfg := &config.City{}
	generated := &config.Agent{Name: "worker"}
	want := generated.EffectiveWorkQueryFor(config.QueryTopology{WithheldContinuation: true})
	var stderr bytes.Buffer
	if got := hookClaimWithheldContinuationQuery(t.TempDir(), "city", cfg, generated, config.QueryTopology{}, true, &stderr); got != want {
		t.Fatalf("continuation = %q, want the generated query's own", got)
	}
	if !strings.Contains(want, config.WorkQueryWithheldEnv) {
		t.Fatal("the generated continuation does not read the withheld rows")
	}
	custom := &config.Agent{Name: "worker", WorkQuery: "bd ready --json --limit=1"}
	if got := hookClaimWithheldContinuationQuery(t.TempDir(), "city", cfg, custom, config.QueryTopology{}, true, &stderr); got != "" {
		t.Fatalf("a custom work_query's continuation = %q, want none", got)
	}
	if got := hookClaimWithheldContinuationQuery(t.TempDir(), "city", cfg, generated, config.QueryTopology{}, false, &stderr); got != "" {
		t.Fatalf("the continuation with the veto off = %q, want none", got)
	}
}

// TestHookWithheldMemoFingerprintsOnlyIdentifiers: the memo keeps no secret,
// not even hashed. Its key is the store, the session's identities and route
// targets and the query, and nothing read out of the claim's environment,
// which carries the store's credentials. Its frontier is the first answer's
// row ids and versions, and none of the rows' content.
func TestHookWithheldMemoFingerprintsOnlyIdentifiers(t *testing.T) {
	opts := continuationOptions()
	opts.Env = []string{"BEADS_DOLT_PASSWORD=first-secret", "GC_SESSION_ID=gc-session-1"}
	key := hookWithheldMemoKey("/city", "", opts, "continuation")
	other := opts
	other.Env = []string{"BEADS_DOLT_PASSWORD=second-secret", "GC_SESSION_ID=gc-session-1"}
	if hookWithheldMemoKey("/city", "", other, "continuation") != key {
		t.Fatal("the memo key changed with the claim's environment: it read the environment, which carries the store's credentials")
	}
	for name, changed := range map[string]string{
		"dir":        hookWithheldMemoKey("/city/rigs/other", "", opts, "continuation"),
		"rig":        hookWithheldMemoKey("/city", "other", opts, "continuation"),
		"query":      hookWithheldMemoKey("/city", "", opts, "another continuation"),
		"identities": hookWithheldMemoKey("/city", "", func() hookClaimOptions { o := opts; o.IdentityCandidates = []string{"worker-2"}; return o }(), "continuation"),
		"assignee":   hookWithheldMemoKey("/city", "", func() hookClaimOptions { o := opts; o.Assignee = "worker-2"; return o }(), "continuation"),
		"targets":    hookWithheldMemoKey("/city", "", func() hookClaimOptions { o := opts; o.RouteTargets = []string{"other"}; return o }(), "continuation"),
	} {
		if changed == key {
			t.Errorf("the memo key ignores the %s", name)
		}
	}

	row := func(id, updated, title string) string {
		return fmt.Sprintf(`{"id":%q,"title":%q,"status":"open","issue_type":"task","updated_at":%q,"metadata":{"note":%q}}`, id, title, updated, title)
	}
	frontier := hookWithheldFrontier(vetoRows(row("gc-w01", "2026-01-01T00:00:00Z", "first secret"), row("gc-w02", "2026-01-01T00:00:00Z", "x")))
	if hookWithheldFrontier(vetoRows(row("gc-w01", "2026-01-01T00:00:00Z", "second secret"), row("gc-w02", "2026-01-01T00:00:00Z", "y"))) != frontier {
		t.Fatal("the frontier changed with the rows' content: it hashed what a bead's writer put in them")
	}
	for name, changed := range map[string]string{
		"a row's version": hookWithheldFrontier(vetoRows(row("gc-w01", "2026-01-01T00:00:01Z", "first secret"), row("gc-w02", "2026-01-01T00:00:00Z", "x"))),
		"the rows":        hookWithheldFrontier(vetoRows(row("gc-w01", "2026-01-01T00:00:00Z", "first secret"))),
	} {
		if changed == frontier {
			t.Errorf("the frontier ignores %s", name)
		}
	}
}
