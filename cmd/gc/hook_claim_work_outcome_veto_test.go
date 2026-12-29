package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// vetoLedger is the bd a claim's work-outcome veto read reaches through the
// production seam (hookReadWorkOutcomeVerdictsWithBdStore, then
// hookClaimCommandRunnerWithEnvContext): each dependent's down edges, each
// blocker's metadata (every blocker is closed), the dependency reads that fail
// (a read naming any anchor in fail) and the blocker reads that fail (a read
// naming any blocker in failShow). reads records the veto's bd requests in
// order.
type vetoLedger struct {
	edges    map[string][]beads.Dep
	blockers map[string]string
	fail     map[string]error
	failShow map[string]error
	reads    []string
}

// newVetoLedger installs a vetoLedger as the bd every claim-path BdStore of
// the test reaches.
func newVetoLedger(t *testing.T) *vetoLedger {
	t.Helper()
	l := &vetoLedger{edges: map[string][]beads.Dep{}, blockers: map[string]string{}, fail: map[string]error{}, failShow: map[string]error{}}
	original := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = original })
	hookClaimCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner { return l.run }
	return l
}

// blockedBy records that dependent depends on blocker through an edge of
// depType, and that blocker closed carrying metadata (a JSON object).
func (l *vetoLedger) blockedBy(dependent, blocker, depType, metadata string) {
	l.edges[dependent] = append(l.edges[dependent], beads.Dep{IssueID: dependent, DependsOnID: blocker, Type: depType})
	l.blockers[blocker] = metadata
}

func (l *vetoLedger) run(_, name string, args ...string) ([]byte, error) {
	if name != "bd" || len(args) < 4 {
		return nil, fmt.Errorf("unexpected command: %s %v", name, args)
	}
	switch {
	case args[0] == "dep" && args[1] == "list" && args[2] == "--json" && args[3] == "--":
		ids := args[4:]
		l.reads = append(l.reads, "dep list "+strings.Join(ids, " "))
		records := []map[string]string{}
		seen := map[string]bool{}
		for _, id := range ids {
			if err := l.fail[id]; err != nil {
				return nil, err
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			for _, d := range l.edges[id] {
				records = append(records, map[string]string{"issue_id": d.IssueID, "depends_on_id": d.DependsOnID, "type": d.Type})
			}
		}
		return json.Marshal(records)
	case args[0] == "show" && args[1] == "--json" && args[2] == "--":
		ids := args[3:]
		l.reads = append(l.reads, "show "+strings.Join(ids, " "))
		rows := make([]string, 0, len(ids))
		for _, id := range ids {
			if err := l.failShow[id]; err != nil {
				return nil, err
			}
			if metadata, ok := l.blockers[id]; ok {
				rows = append(rows, fmt.Sprintf(`{"id":%q,"title":"blocker","status":"closed","issue_type":"task","created_at":"2026-01-01T00:00:00Z","metadata":%s}`, id, metadata))
			}
		}
		return []byte("[" + strings.Join(rows, ",") + "]"), nil
	}
	return nil, fmt.Errorf("unexpected bd %v", args)
}

// routedVetoRow is an open, unassigned row routed to the worker pool, printed
// with the dependency_count bd gives a row that has no blocks edge.
func routedVetoRow(id string) string {
	return prioritizedVetoRow(id, 2)
}

// prioritizedVetoRow is routedVetoRow at priority.
func prioritizedVetoRow(id string, priority int) string {
	return fmt.Sprintf(`{"id":%q,"title":%q,"status":"open","priority":%d,"issue_type":"task","dependency_count":0,"metadata":{"gc.routed_to":"worker"}}`, id, id, priority)
}

// assignedVetoRow is a row assigned to worker-1, in status.
func assignedVetoRow(id, status string) string {
	return fmt.Sprintf(`{"id":%q,"title":%q,"status":%q,"assignee":"worker-1","issue_type":"task","dependency_count":0,"metadata":{"gc.routed_to":"worker"}}`, id, id, status)
}

func vetoRows(rows ...string) string { return "[" + strings.Join(rows, ",") + "]" }

// vetoClaim runs `gc hook --claim` over one work-query answer, with the claim
// CAS and every best-effort side seam stubbed. Only the veto read is left to
// its production default, reaching the test's vetoLedger.
type vetoClaim struct {
	t          *testing.T
	rows       string
	claims     []string
	reclaims   []string
	drainAcked bool
	// readVerdicts, when set, replaces the production veto read seam.
	readVerdicts hookReadWorkOutcomeVerdictsFunc
	// claimDeadlineAt is when the last claim CAS's context ends.
	claimDeadlineAt time.Time
	// dir is the store directory the claim reads, "/city" when empty.
	dir string
	// sleeps records each pause the claim takes, none of which sleeps.
	sleeps []time.Duration
}

func (c *vetoClaim) ops() hookClaimOps {
	return hookClaimOps{
		Runner: func(string, string) (string, error) { return c.rows, nil },
		Claim: func(ctx context.Context, _ string, _ []string, id, assignee string) (beads.Bead, bool, error) {
			c.claims = append(c.claims, id)
			if deadline, ok := ctx.Deadline(); ok {
				c.claimDeadlineAt = deadline
			}
			return beads.Bead{ID: id, Status: "in_progress", Assignee: assignee}, true, nil
		},
		ReclaimStale: func(_ context.Context, _ string, _ []string, id string) (bool, string, error) {
			c.reclaims = append(c.reclaims, id)
			return false, "", nil
		},
		ReadWorkOutcomeVerdicts: c.readVerdicts,
		ReadWorkMeta: func(_ context.Context, _ string, _ []string, id, _ string) (beads.Bead, error) {
			return beads.Bead{ID: id, Status: "in_progress", Assignee: "worker-1"}, nil
		},
		DrainAck: func(io.Writer) error {
			c.drainAcked = true
			return nil
		},
		Release:                  func(context.Context, string, []string, string, string) (bool, error) { return false, nil },
		ListContinuation:         func(context.Context, string, []string, string, string) ([]beads.Bead, error) { return nil, nil },
		AssignContinuation:       func(context.Context, string, []string, string, string) error { return nil },
		StampWorkMeta:            func(context.Context, string, []string, string, string, map[string]string) error { return nil },
		StampSessionClaim:        func(string, string) error { return nil },
		PublishRunMap:            func(string, string, ...string) error { return nil },
		EmitClaimRejected:        func(string, string, string) {},
		EmitClaimFailed:          func(string, hookClaimOptions, error) {},
		EmitClaimReleased:        func(hookClaimReleaseRecord) {},
		EmitClaimWindowExpired:   func(hookClaimWindowExpiry) {},
		EmitExecutionStepStarted: func(beads.Bead, string, []string, string) {},
		ConfirmBlocked:           func(context.Context, string, []string, string, string) (bool, error) { return false, nil },
		ReadSessionTrigger:       func(string) (string, error) { return "", nil },
		Sleep:                    func(d time.Duration) { c.sleeps = append(c.sleeps, d) },
		CallerDeadline:           func() (time.Time, bool) { return time.Time{}, false },
	}
}

// vetoClaimOptions are a pool worker's claim options on a city whose work
// query reads `bd ready`.
func vetoClaimOptions() hookClaimOptions {
	return hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
		DrainAck:           true,
		WorkOutcomeVeto:    true,
	}
}

// run claims once and returns the exit code, the decoded result (zero when
// nothing was printed) and stderr.
func (c *vetoClaim) run(opts hookClaimOptions) (int, hookClaimJSONResult, string) {
	c.t.Helper()
	var stdout, stderr bytes.Buffer
	dir := c.dir
	if dir == "" {
		dir = "/city"
	}
	code := doHookClaim("query", dir, opts, c.ops(), &stdout, &stderr)
	var result hookClaimJSONResult
	if out := strings.TrimSpace(stdout.String()); out != "" {
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			c.t.Fatalf("decoding the claim result %q: %v", out, err)
		}
	}
	return code, result, stderr.String()
}

// TestHookClaimSkipsCandidateVetoedByBlockedWorkOutcome: a row bd ready served
// whose blocker closed recording gc.work_outcome=blocked is not claimed, in
// either claim tier; the row behind it is. Each judged candidate costs one
// dependency read and one blocker read, in claim order.
func TestHookClaimSkipsCandidateVetoedByBlockedWorkOutcome(t *testing.T) {
	for _, tc := range []struct{ name, vetoed string }{
		{"routed fresh claim", routedVetoRow("gc-vetoed")},
		{"assigned ready promotion", assignedVetoRow("gc-vetoed", "open")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledger := newVetoLedger(t)
			ledger.blockedBy("gc-vetoed", "gc-blocker", "blocks", `{"gc.work_outcome":"blocked"}`)
			ledger.blockedBy("gc-ready", "gc-done", "blocks", `{}`)
			c := &vetoClaim{t: t, rows: vetoRows(tc.vetoed, routedVetoRow("gc-ready"))}

			code, result, stderr := c.run(vetoClaimOptions())
			if code != 0 || result.Action != "work" || result.BeadID != "gc-ready" {
				t.Fatalf("claim = exit %d %+v, want work on gc-ready; stderr=%s", code, result, stderr)
			}
			if !reflect.DeepEqual(c.claims, []string{"gc-ready"}) {
				t.Fatalf("claim CAS ran for %v, want only gc-ready: gc-vetoed's blocker closed gc.work_outcome=blocked", c.claims)
			}
			if !strings.Contains(stderr, "skipping gc-vetoed: its blocker gc-blocker closed with gc.work_outcome=blocked") {
				t.Fatalf("stderr = %q, want the veto named", stderr)
			}
			want := []string{"dep list gc-vetoed gc-vetoed", "show gc-blocker", "dep list gc-ready gc-ready", "show gc-done"}
			if !reflect.DeepEqual(ledger.reads, want) {
				t.Fatalf("veto reads = %q, want %q", ledger.reads, want)
			}
		})
	}
}

// TestHookClaimVetoedOnlyCandidateDrainsNoWork: when every row the work query
// served is vetoed, the claim takes nothing and drains as an idle store does.
// The controller counts none of those rows as demand, so no_work is the
// agreeing answer.
func TestHookClaimVetoedOnlyCandidateDrainsNoWork(t *testing.T) {
	ledger := newVetoLedger(t)
	ledger.blockedBy("gc-vetoed", "gc-blocker", "blocks", `{"gc.work_outcome":"blocked"}`)
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-vetoed"))}

	code, result, stderr := c.run(vetoClaimOptions())
	if code != 0 || result.Action != "drain" || result.Reason != hookClaimReasonNoWork {
		t.Fatalf("claim = exit %d %+v, want a no_work drain; stderr=%s", code, result, stderr)
	}
	if !c.drainAcked {
		t.Fatal("the no_work drain did not acknowledge --drain-ack")
	}
	if len(c.claims) != 0 {
		t.Fatalf("claim CAS ran for %v, want none", c.claims)
	}
	if want := []string{"dep list gc-vetoed gc-vetoed", "show gc-blocker"}; !reflect.DeepEqual(ledger.reads, want) {
		t.Fatalf("veto reads = %q, want %q", ledger.reads, want)
	}
}

// TestHookClaimVetoReadFailureFailsClosed: a row whose veto cannot be read is
// never claimed. A row behind it that can be judged still is; when nothing is
// claimed, the invocation fails as a store read and writes no drain, even when
// another row was judged and vetoed, so the work this seat could not judge is
// not reported idle.
func TestHookClaimVetoReadFailureFailsClosed(t *testing.T) {
	unanswered := errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")
	refused := errors.New(`exit status 1: Error: unknown command "list" for "bd dep"`)
	for _, tc := range []struct {
		name      string
		rows      string
		fail      error
		wantCode  int
		wantClaim []string
		wantToken bool
	}{
		{"unanswered read of the only row", vetoRows(routedVetoRow("gc-unread")), unanswered, 2, nil, true},
		{"refused read of the only row", vetoRows(routedVetoRow("gc-unread")), refused, 1, nil, false},
		{"vetoed row beside it", vetoRows(routedVetoRow("gc-vetoed"), routedVetoRow("gc-unread")), unanswered, 2, nil, true},
		{"assigned row", vetoRows(assignedVetoRow("gc-unread", "open")), unanswered, 2, nil, true},
		{"judged row behind it", vetoRows(routedVetoRow("gc-unread"), routedVetoRow("gc-ready")), unanswered, 0, []string{"gc-ready"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledger := newVetoLedger(t)
			ledger.blockedBy("gc-vetoed", "gc-blocker", "blocks", `{"gc.work_outcome":"blocked"}`)
			ledger.fail["gc-unread"] = tc.fail
			c := &vetoClaim{t: t, rows: tc.rows}

			code, result, stderr := c.run(vetoClaimOptions())
			if code != tc.wantCode {
				t.Fatalf("claim exit = %d, want %d; result=%+v stderr=%s", code, tc.wantCode, result, stderr)
			}
			if !reflect.DeepEqual(c.claims, tc.wantClaim) {
				t.Fatalf("claim CAS ran for %v, want %v", c.claims, tc.wantClaim)
			}
			if strings.Contains(stderr, hookStoreUnavailableToken) != tc.wantToken {
				t.Fatalf("stderr = %q, want the %s token: %t", stderr, hookStoreUnavailableToken, tc.wantToken)
			}
			if tc.wantClaim != nil {
				if result.Action != "work" {
					t.Fatalf("result = %+v, want work", result)
				}
				return
			}
			if result.Action != "" || c.drainAcked {
				t.Fatalf("result = %+v (drain acknowledged: %t), want no drain: the store served work this seat could not judge", result, c.drainAcked)
			}
			if !strings.Contains(stderr, "judging gc-unread against the gc.work_outcome=blocked veto") {
				t.Fatalf("stderr = %q, want the unjudged row named", stderr)
			}
		})
	}
}

// TestHookClaimVetoReadFailureFailsClosedAcrossStores: the fan-out writes its
// shared drain only after every store is exhausted, and a store whose row could
// not be judged keeps it from writing one, unless a later store claims. The
// city row outranks the rig row, so the city store is tried first.
func TestHookClaimVetoReadFailureFailsClosedAcrossStores(t *testing.T) {
	for _, tc := range []struct {
		name      string
		rigRows   string
		wantCode  int
		wantClaim []string
	}{
		{"no other store has work", "[]", 2, nil},
		{"another store's row is claimed", vetoRows(prioritizedVetoRow("rg-ready", 4)), 0, []string{"rg-ready"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledger := newVetoLedger(t)
			ledger.fail["gc-unread"] = errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")
			c := &vetoClaim{t: t}
			stores := []hookStore{{dir: "/city"}, {dir: "/rig", rig: "rig"}}
			run := func(_, dir string, _ []string) (string, error) {
				if dir == "/rig" {
					return tc.rigRows, nil
				}
				return vetoRows(prioritizedVetoRow("gc-unread", 0)), nil
			}
			var stdout, stderr bytes.Buffer
			code := claimHookWorkWithRunner("query", "/city", nil, stores, vetoClaimOptions(), c.ops(), run, nil, &stdout, &stderr)
			if code != tc.wantCode {
				t.Fatalf("claim exit = %d, want %d; stdout=%s stderr=%s", code, tc.wantCode, stdout.String(), stderr.String())
			}
			if !reflect.DeepEqual(c.claims, tc.wantClaim) {
				t.Fatalf("claim CAS ran for %v, want %v", c.claims, tc.wantClaim)
			}
			if len(ledger.reads) == 0 || ledger.reads[0] != "dep list gc-unread gc-unread" {
				t.Fatalf("veto reads = %q, want the city row judged first", ledger.reads)
			}
			if tc.wantClaim == nil && (stdout.Len() != 0 || c.drainAcked) {
				t.Fatalf("stdout = %q (drain acknowledged: %t), want no drain", stdout.String(), c.drainAcked)
			}
		})
	}
}

// TestHookClaimPassedStepOverrideStillClaimable: a formula step that closed
// with the control-plane result gc.outcome=pass releases its dependents
// whatever gc.work_outcome its worker recorded (beads.ReadinessWorkOutcome),
// so the dependent is claimed. A plain work bead closed the same way still
// withholds its own.
func TestHookClaimPassedStepOverrideStillClaimable(t *testing.T) {
	for _, tc := range []struct {
		name, metadata string
		wantClaim      []string
	}{
		{"step that passed", `{"gc.step_ref":"review","gc.outcome":"pass","gc.work_outcome":"blocked"}`, []string{"gc-next"}},
		{"work bead that passed", `{"gc.outcome":"pass","gc.work_outcome":"blocked"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledger := newVetoLedger(t)
			ledger.blockedBy("gc-next", "gc-step", "blocks", tc.metadata)
			c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-next"))}

			code, result, stderr := c.run(vetoClaimOptions())
			if code != 0 {
				t.Fatalf("claim exit = %d; result=%+v stderr=%s", code, result, stderr)
			}
			if !reflect.DeepEqual(c.claims, tc.wantClaim) {
				t.Fatalf("claim CAS ran for %v, want %v", c.claims, tc.wantClaim)
			}
		})
	}
}

// TestHookClaimWaitsForAndConditionalBlocksVetoed: a waits-for or
// conditional-blocks blocker closed gc.work_outcome=blocked withholds its
// dependent as a blocks blocker does. bd counts blocks edges only, so those
// rows print dependency_count 0, and the veto reads their edges regardless.
func TestHookClaimWaitsForAndConditionalBlocksVetoed(t *testing.T) {
	ledger := newVetoLedger(t)
	ledger.blockedBy("gc-waits", "gc-gate", "waits-for", `{"gc.work_outcome":"blocked"}`)
	ledger.blockedBy("gc-cond", "gc-check", "conditional-blocks", `{"gc.work_outcome":"blocked"}`)
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-waits"), routedVetoRow("gc-cond"), routedVetoRow("gc-ready"))}

	code, result, stderr := c.run(vetoClaimOptions())
	if code != 0 || result.BeadID != "gc-ready" {
		t.Fatalf("claim = exit %d %+v, want work on gc-ready; stderr=%s", code, result, stderr)
	}
	if !reflect.DeepEqual(c.claims, []string{"gc-ready"}) {
		t.Fatalf("claim CAS ran for %v, want only gc-ready", c.claims)
	}
	want := []string{
		"dep list gc-waits gc-waits", "show gc-gate",
		"dep list gc-cond gc-ready", "show gc-check",
	}
	if !reflect.DeepEqual(ledger.reads, want) {
		t.Fatalf("veto reads = %q, want %q", ledger.reads, want)
	}
}

// TestHookClaimFederatedCitySkipsSecondVeto: rows a split city's generated
// query, or a `gc ready` work query, serves are vetoed already, so the claim
// reads nothing more. Every query bd serves takes the veto.
func TestHookClaimFederatedCitySkipsSecondVeto(t *testing.T) {
	agent := config.Agent{Name: "worker"}
	singleStore := config.QueryTopology{}
	split := config.QueryTopology{FederatedReady: true}
	for _, tc := range []struct {
		name  string
		topo  config.QueryTopology
		query string
		want  bool
	}{
		{"single-store generated query", singleStore, agent.EffectiveWorkQueryFor(singleStore), true},
		{"split city generated query", split, agent.EffectiveWorkQueryFor(split), false},
		{"split city custom query", split, "bd ready --assignee=worker --json --limit=1", false},
		{"custom gc ready query", singleStore, `gc ready --assignee="$GC_SESSION_ID" --json --limit=1`, false},
		{"custom bd ready query", singleStore, "bd ready --assignee=worker --json --limit=1", true},
		{"custom gc bd ready query", singleStore, "gc bd ready --label needs-tests --json", true},
		{"custom bd list query", singleStore, "bd list --status open --json", true},
		{"custom query mixing readers", singleStore, "gc ready --json --limit=1 || bd ready --json --limit=1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := hookClaimWorkQueryNeedsWorkOutcomeVeto(tc.topo, tc.query); got != tc.want {
				t.Fatalf("hookClaimWorkQueryNeedsWorkOutcomeVeto = %t, want %t for %q", got, tc.want, tc.query)
			}
		})
	}

	ledger := newVetoLedger(t)
	ledger.blockedBy("gc-row", "gc-blocker", "blocks", `{"gc.work_outcome":"blocked"}`)
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-row"))}
	opts := vetoClaimOptions()
	opts.WorkOutcomeVeto = hookClaimWorkQueryNeedsWorkOutcomeVeto(split, agent.EffectiveWorkQueryFor(split))
	if code, result, stderr := c.run(opts); code != 0 || result.BeadID != "gc-row" {
		t.Fatalf("claim = exit %d %+v, want the served row claimed; stderr=%s", code, result, stderr)
	}
	if len(ledger.reads) != 0 {
		t.Fatalf("veto reads = %q on rows the federated reader already vetoed, want none", ledger.reads)
	}
}

// TestHookClaimAdoptionUnaffected: in_progress work this session already holds
// is adopted without a veto read, whatever its blockers recorded. The veto
// gates a new claim, never a resume.
func TestHookClaimAdoptionUnaffected(t *testing.T) {
	ledger := newVetoLedger(t)
	ledger.blockedBy("gc-held", "gc-blocker", "blocks", `{"gc.work_outcome":"blocked"}`)
	c := &vetoClaim{t: t, rows: vetoRows(assignedVetoRow("gc-held", "in_progress"))}

	code, result, stderr := c.run(vetoClaimOptions())
	if code != 0 || result.Action != "work" || result.Reason != "existing_assignment" || result.BeadID != "gc-held" {
		t.Fatalf("claim = exit %d %+v, want gc-held adopted; stderr=%s", code, result, stderr)
	}
	if len(ledger.reads) != 0 || len(c.claims) != 0 {
		t.Fatalf("adoption read the veto %q and ran the claim CAS for %v, want neither", ledger.reads, c.claims)
	}
}

// TestHookClaimJudgesCandidatesLazilyInClaimOrder: a candidate is judged only
// when the claim reaches it. The rows behind the one claimed are never read,
// and an edge-free candidate costs its dependency read alone.
func TestHookClaimJudgesCandidatesLazilyInClaimOrder(t *testing.T) {
	ledger := newVetoLedger(t)
	ledger.blockedBy("gc-third", "gc-blocker", "blocks", `{"gc.work_outcome":"blocked"}`)
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-first"), routedVetoRow("gc-second"), routedVetoRow("gc-third"))}

	if code, result, stderr := c.run(vetoClaimOptions()); code != 0 || result.BeadID != "gc-first" {
		t.Fatalf("claim = exit %d %+v, want work on gc-first; stderr=%s", code, result, stderr)
	}
	if want := []string{"dep list gc-first gc-first"}; !reflect.DeepEqual(ledger.reads, want) {
		t.Fatalf("veto reads = %q, want %q", ledger.reads, want)
	}
}

// TestHookClaimJudgesEachCandidateOncePerInvocation: a candidate both tiers
// reach is read once. An open row assigned to this session, under the opt-in
// stale reclaim, is the ready tier's candidate and then the reclaim lane's; a
// vetoed one is read once, named once, and never has its lease reverted.
func TestHookClaimJudgesEachCandidateOncePerInvocation(t *testing.T) {
	ledger := newVetoLedger(t)
	ledger.blockedBy("gc-mine", "gc-blocker", "blocks", `{"gc.work_outcome":"blocked"}`)
	c := &vetoClaim{t: t, rows: vetoRows(assignedVetoRow("gc-mine", "open"), assignedVetoRow("gc-mine", "open"))}
	opts := vetoClaimOptions()
	opts.AutoReclaimStaleClaims = true

	code, result, stderr := c.run(opts)
	if code != 0 || result.Reason != hookClaimReasonNoWork {
		t.Fatalf("claim = exit %d %+v, want a no_work drain; stderr=%s", code, result, stderr)
	}
	if want := []string{"dep list gc-mine gc-mine", "show gc-blocker"}; !reflect.DeepEqual(ledger.reads, want) {
		t.Fatalf("veto reads = %q, want one judgement: %q", ledger.reads, want)
	}
	if n := strings.Count(stderr, "skipping gc-mine"); n != 1 {
		t.Fatalf("stderr names the veto %d times, want once: %s", n, stderr)
	}
	if len(c.reclaims) != 0 || len(c.claims) != 0 {
		t.Fatalf("reclaim ran for %v and the claim CAS for %v, want neither on a vetoed row", c.reclaims, c.claims)
	}
}

// TestHookClaimVetoReadSpendsNoClaimBudget: the veto read has its own bound,
// and the claim CAS that follows it still gets its whole reserved budget
// (hookClaimMutationBudget), measured from when the read returned. A budget
// started before the read would let a slow store time the claim out after its
// row was judged claimable.
func TestHookClaimVetoReadSpendsNoClaimBudget(t *testing.T) {
	for _, tc := range []struct{ name, row string }{
		{"routed fresh claim", routedVetoRow("gc-ready")},
		{"assigned ready promotion", assignedVetoRow("gc-ready", "open")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var readReturnedAt time.Time
			c := &vetoClaim{t: t, rows: vetoRows(tc.row)}
			c.readVerdicts = func(context.Context, string, []string, []string, beads.ListingRows) beads.WorkOutcomeVerdicts {
				readReturnedAt = time.Now()
				return beads.WorkOutcomeVerdicts{}
			}

			if code, result, stderr := c.run(vetoClaimOptions()); code != 0 || result.BeadID != "gc-ready" {
				t.Fatalf("claim = exit %d %+v, want work on gc-ready; stderr=%s", code, result, stderr)
			}
			if got := c.claimDeadlineAt.Sub(readReturnedAt); readReturnedAt.IsZero() || got < hookClaimMutationTimeout {
				t.Fatalf("the claim CAS's budget ends %s after the veto read returned, want at least %s: the read spent it", got, hookClaimMutationTimeout)
			}
		})
	}
}

// TestHookClaimCommandJudgesWorkOutcomeOnASingleStoreCity runs the command
// itself: on a city that relocates nothing, a work query served by anything but
// `gc ready` takes the veto, through the production read and the production
// claim write. work-1 waits for blk-1; the control's blocker closed with no
// work outcome, so there the same row is claimed.
func TestHookClaimCommandJudgesWorkOutcomeOnASingleStoreCity(t *testing.T) {
	for _, tc := range []struct {
		name, metadata string
		wantAction     string
		wantOwner      string
	}{
		{"blocker closed blocked", `{"gc.work_outcome":"blocked"}`, "drain", ""},
		{"blocker closed done", `{}`, "work", "worker-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ownerPath := invocationWindowClaimCity(t)
			for path, body := range map[string]string{
				ownerPath + ".deps":  `[{"issue_id":"work-1","depends_on_id":"blk-1","type":"waits-for"}]`,
				ownerPath + ".blk-1": `[{"id":"blk-1","title":"blocker","status":"closed","issue_type":"task","created_at":"2026-01-01T00:00:00Z","metadata":` + tc.metadata + `}]`,
			} {
				if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			var stdout, stderr bytes.Buffer
			code := cmdHookWithOptions(nil, hookCommandOptions{Claim: true, JSON: true}, &stdout, &stderr)
			var result hookClaimJSONResult
			if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
				t.Fatalf("exit %d, stdout %q is not a claim result: %v; stderr=%s", code, stdout.String(), err, stderr.String())
			}
			if result.Action != tc.wantAction {
				t.Fatalf("result = %+v, want action %s; stderr=%s", result, tc.wantAction, stderr.String())
			}
			if owner, _ := os.ReadFile(ownerPath); string(owner) != tc.wantOwner {
				t.Fatalf("work-1 claimant = %q, want %q", owner, tc.wantOwner)
			}
			ran, _ := os.ReadFile(ownerPath + ".log")
			if !strings.Contains(string(ran), "dep list --json -- work-1 work-1") || !strings.Contains(string(ran), "show --json -- blk-1") {
				t.Fatalf("bd ran:\n%s\nwant the dependency read of work-1 and the blocker read of blk-1", ran)
			}
		})
	}
}

// TestHookClaimVetoReadEndsWithTheClaimWindow: a veto read is cut where the
// claim window ends, short of its own cap, since a read that ends past the
// window serves a claim the window fence refuses anyway.
func TestHookClaimVetoReadEndsWithTheClaimWindow(t *testing.T) {
	var readDeadline time.Time
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-ready"))}
	c.readVerdicts = func(ctx context.Context, _ string, _ []string, _ []string, _ beads.ListingRows) beads.WorkOutcomeVerdicts {
		readDeadline, _ = ctx.Deadline()
		return beads.WorkOutcomeVerdicts{}
	}
	ops := c.ops()
	ops.InvokedAt = time.Now().Add(-time.Second)
	ops.ClaimWindow = 3 * time.Second
	windowEnd := ops.InvokedAt.Add(ops.ClaimWindow)

	var stdout, stderr bytes.Buffer
	if code := doHookClaim("query", "/city", vetoClaimOptions(), ops, &stdout, &stderr); code != 0 {
		t.Fatalf("claim exit = %d; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if readDeadline.IsZero() || readDeadline.After(windowEnd.Add(100*time.Millisecond)) {
		t.Fatalf("the veto read's deadline = %v, want no later than the claim window's end %v", readDeadline, windowEnd)
	}
}

// TestHookClaimVetoReadsCapAtFourRequestsPerClaim pins the claim's cost in one
// store with k withheld rows ahead of the row it takes, where the rows vouch
// for no edges. With none, only that row is read: its dependency read and its
// blocker read. The first withheld row then has the rest of the store's rows
// judged together, in one dependency read and one blocker read, so the claim
// costs the store four requests whether one or ten withheld rows sit ahead.
// Rows behind the claimed one ride along in that read, and are never named on
// stderr, because no tier reached them.
func TestHookClaimVetoReadsCapAtFourRequestsPerClaim(t *testing.T) {
	for _, k := range []int{0, 1, 3, 10} {
		t.Run(fmt.Sprintf("%d withheld ahead", k), func(t *testing.T) {
			ledger := newVetoLedger(t)
			var rows, vetoed, blockers []string
			for i := 1; i <= k; i++ {
				id, blocker := fmt.Sprintf("gc-v%02d", i), fmt.Sprintf("gc-b%02d", i)
				ledger.blockedBy(id, blocker, "blocks", `{"gc.work_outcome":"blocked"}`)
				rows, vetoed, blockers = append(rows, routedVetoRow(id)), append(vetoed, id), append(blockers, blocker)
			}
			ledger.blockedBy("gc-ready", "gc-done", "blocks", `{}`)
			ledger.blockedBy("gc-w1", "gc-x1", "blocks", `{"gc.work_outcome":"blocked"}`)
			ledger.blockedBy("gc-w2", "gc-x2", "waits-for", `{"gc.work_outcome":"blocked"}`)
			rows = append(rows, routedVetoRow("gc-ready"), routedVetoRow("gc-w1"), routedVetoRow("gc-w2"))
			c := &vetoClaim{t: t, rows: vetoRows(rows...)}

			code, result, stderr := c.run(vetoClaimOptions())
			if code != 0 || result.BeadID != "gc-ready" || !reflect.DeepEqual(c.claims, []string{"gc-ready"}) {
				t.Fatalf("claim = exit %d %+v after CAS %v, want gc-ready claimed alone; stderr=%s", code, result, c.claims, stderr)
			}
			want := []string{"dep list gc-ready gc-ready", "show gc-done"}
			if k > 0 {
				rest := append(append([]string{}, vetoed[1:]...), "gc-ready", "gc-w1", "gc-w2")
				restBlockers := append(append([]string{}, blockers[1:]...), "gc-done", "gc-x1", "gc-x2")
				want = []string{
					"dep list gc-v01 gc-v01", "show gc-b01",
					"dep list " + strings.Join(rest, " "), "show " + strings.Join(restBlockers, " "),
				}
			}
			if !reflect.DeepEqual(ledger.reads, want) {
				t.Fatalf("veto reads (%d) = %q, want (%d) %q", len(ledger.reads), ledger.reads, len(want), want)
			}
			for _, id := range vetoed {
				if n := strings.Count(stderr, "skipping "+id+":"); n != 1 {
					t.Fatalf("stderr names %s %d times, want once: %s", id, n, stderr)
				}
			}
			if strings.Contains(stderr, "gc-w1") || strings.Contains(stderr, "gc-w2") {
				t.Fatalf("stderr names a row behind the claimed one, which no tier reached: %s", stderr)
			}
		})
	}
}

// TestHookClaimVetoBatchReadFailureFailsClosed: when the read of the rest of
// the store's rows fails, at its dependency read or its blocker read, every row
// it would have judged is left unjudged. The first one a tier reaches has that
// read retried, with the others still unjudged, three times for the store as
// the work-query read is; none is claimed, and the invocation fails as a store
// read without a drain.
func TestHookClaimVetoBatchReadFailureFailsClosed(t *testing.T) {
	refused := errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")
	for _, tc := range []struct {
		name string
		fail func(*vetoLedger)
		want []string
	}{
		{
			"dependency read fails", func(l *vetoLedger) { l.fail["gc-a"] = refused },
			[]string{
				"dep list gc-v01 gc-v01", "show gc-b01", "dep list gc-a gc-b",
				"dep list gc-a gc-b", "dep list gc-a gc-b", "dep list gc-a gc-b",
			},
		},
		{
			"blocker read fails", func(l *vetoLedger) { l.failShow["gc-ba"] = refused },
			[]string{
				"dep list gc-v01 gc-v01", "show gc-b01", "dep list gc-a gc-b", "show gc-ba gc-bb",
				"dep list gc-a gc-b", "show gc-ba gc-bb", "dep list gc-a gc-b", "show gc-ba gc-bb", "dep list gc-a gc-b", "show gc-ba gc-bb",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledger := newVetoLedger(t)
			ledger.blockedBy("gc-v01", "gc-b01", "blocks", `{"gc.work_outcome":"blocked"}`)
			ledger.blockedBy("gc-a", "gc-ba", "blocks", `{}`)
			ledger.blockedBy("gc-b", "gc-bb", "blocks", `{}`)
			tc.fail(ledger)
			c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-v01"), routedVetoRow("gc-a"), routedVetoRow("gc-b"))}

			code, result, stderr := c.run(vetoClaimOptions())
			if code != 2 || !strings.Contains(stderr, hookStoreUnavailableToken) {
				t.Fatalf("claim exit = %d, want 2 with %s; result=%+v stderr=%s", code, hookStoreUnavailableToken, result, stderr)
			}
			if len(c.claims) != 0 || result.Action != "" || c.drainAcked {
				t.Fatalf("claim CAS ran for %v, result %+v, drain acknowledged %t: want no claim and no drain", c.claims, result, c.drainAcked)
			}
			if !reflect.DeepEqual(ledger.reads, tc.want) {
				t.Fatalf("veto reads = %q, want %q: a failed read is retried together, never row by row", ledger.reads, tc.want)
			}
			if want := []time.Duration{hookClaimQueryRetryInterval, hookClaimQueryRetryInterval, hookClaimQueryRetryInterval}; !reflect.DeepEqual(c.sleeps, want) {
				t.Fatalf("pauses = %v, want %v", c.sleeps, want)
			}
			for _, id := range []string{"gc-a", "gc-b"} {
				if !strings.Contains(stderr, "skipping "+id+": judging "+id+" against the gc.work_outcome=blocked veto") {
					t.Fatalf("stderr = %q, want %s named unjudged", stderr, id)
				}
			}
		})
	}
}

// TestHookClaimUnjudgeableRowJudgesTheRestTogether: a row whose own read fails,
// and keeps failing through its retries, is passed over like a withheld one,
// and the rest of the store's rows are judged together. The claim takes the
// first row that read lets through, without reading row by row past a failing
// store.
func TestHookClaimUnjudgeableRowJudgesTheRestTogether(t *testing.T) {
	ledger := newVetoLedger(t)
	ledger.fail["gc-u"] = errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")
	ledger.blockedBy("gc-v01", "gc-b01", "blocks", `{"gc.work_outcome":"blocked"}`)
	ledger.blockedBy("gc-ready", "gc-done", "blocks", `{}`)
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-u"), routedVetoRow("gc-v01"), routedVetoRow("gc-ready"))}

	code, result, stderr := c.run(vetoClaimOptions())
	if code != 0 || result.BeadID != "gc-ready" || !reflect.DeepEqual(c.claims, []string{"gc-ready"}) {
		t.Fatalf("claim = exit %d %+v after CAS %v, want gc-ready claimed alone; stderr=%s", code, result, c.claims, stderr)
	}
	want := []string{"dep list gc-u gc-u", "dep list gc-u gc-u", "dep list gc-u gc-u", "dep list gc-u gc-u", "dep list gc-v01 gc-ready", "show gc-b01 gc-done"}
	if !reflect.DeepEqual(ledger.reads, want) {
		t.Fatalf("veto reads = %q, want %q", ledger.reads, want)
	}
}
