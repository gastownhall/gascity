//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// vetoRealBd is a single-store bd workspace on a real bd binary, in a scratch
// HOME with bd's, dolt's and gc's usage reporting off.
type vetoRealBd struct {
	t    *testing.T
	dir  string
	envm map[string]string
	env  []string
}

// newVetoRealBd skips unless a real bd is named: GC_TEST_BD_BIN, or the pinned
// release bd the integration build declares (GC_TEST_PINNED_BD_BIN). An
// explicit GC_TEST_BD_BIN wins, so the integration build can run these tests
// on another bd, such as the minimum supported one.
func newVetoRealBd(t *testing.T) *vetoRealBd {
	t.Helper()
	bd := strings.TrimSpace(os.Getenv("GC_TEST_BD_BIN"))
	if bd == "" {
		bd = bazeltest.DataPath(t, "GC_TEST_PINNED_BD_BIN")
	}
	if bd == "" {
		t.Skip("needs a real bd: GC_TEST_PINNED_BD_BIN (set by the integration build) or GC_TEST_BD_BIN")
	}
	root := t.TempDir()
	home, dir, tmp, bin := filepath.Join(root, "home"), filepath.Join(root, "ws"), filepath.Join(root, "tmp"), filepath.Join(root, "bin")
	for _, d := range []string{home, dir, tmp, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) {
		if err := os.Symlink(target, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	link("bd", bd)
	// The generated work query runs jq, and bd init wants a git repository.
	for _, tool := range []string{"git", "jq"} {
		path, err := findPreferredBinary(tool)
		if err != nil {
			t.Skipf("%s is required: %v", tool, err)
		}
		link(tool, path)
	}
	if err := writeTestGitIdentity(home); err != nil {
		t.Fatal(err)
	}
	if err := writeTestDoltIdentity(home); err != nil {
		t.Fatal(err)
	}
	envm := map[string]string{
		"HOME":                     home,
		"DOLT_ROOT_PATH":           home,
		"GIT_CONFIG_GLOBAL":        filepath.Join(home, ".gitconfig"),
		"XDG_CONFIG_HOME":          filepath.Join(home, ".config"),
		"XDG_DATA_HOME":            filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME":           filepath.Join(home, ".cache"),
		"TMPDIR":                   tmp,
		"PATH":                     bin + ":/usr/bin:/bin",
		"BD_BIN":                   filepath.Join(bin, "bd"),
		"BD_NON_INTERACTIVE":       "1",
		"BD_DISABLE_METRICS":       "1",
		"DO_NOT_TRACK":             "1",
		"DOLT_DISABLE_EVENT_FLUSH": "1",
		"GC_DISABLE_USAGE_METRICS": "1",
		"OTEL_SDK_DISABLED":        "true",
	}
	env := make([]string, 0, len(envm))
	for k, v := range envm {
		env = append(env, k+"="+v)
	}
	slices.Sort(env)
	w := &vetoRealBd{t: t, dir: dir, envm: envm, env: env}
	w.run("git", "init", "-q", ".")
	w.run("bd", "init", "--prefix", "wv", "--non-interactive")
	return w
}

// run runs git or the workspace's bd with the workspace's exact environment,
// through the runner gc itself runs bd with.
func (w *vetoRealBd) run(name string, args ...string) string {
	w.t.Helper()
	out, err := beads.ExecCommandRunnerWithExactEnvContext(context.Background(), w.envm)(w.dir, name, args...)
	if err != nil {
		w.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

// create makes a task and returns its id.
func (w *vetoRealBd) create(title string, extra ...string) string {
	w.t.Helper()
	return parseCreatedBeadID(w.t, w.run("bd", append([]string{"create", title, "--type", "task", "--json"}, extra...)...))
}

// routedDependent makes a task routed to the worker pool that depends on
// blocker through an edge of depType.
func (w *vetoRealBd) routedDependent(title, depType, blocker string) string {
	w.t.Helper()
	return w.create(title, "--deps", depType+":"+blocker, "--metadata", `{"gc.routed_to":"worker"}`)
}

func (w *vetoRealBd) store(actor string) *beads.BdStore {
	m := maps.Clone(w.envm)
	if actor != "" {
		m["BEADS_ACTOR"] = actor
	}
	return beads.NewBdStore(w.dir, beads.ExecCommandRunnerWithExactEnvContext(context.Background(), m))
}

// vetoRequests counts the requests the claims' veto reads make, and times
// them: every dependency read, blocker read and blocker confirmation goes
// through the claim-path runner. The work query, the claim write and its
// readback do not.
type vetoRequests struct {
	log  []string
	took []time.Duration
}

func countVetoRequests(t *testing.T) *vetoRequests {
	t.Helper()
	r := &vetoRequests{}
	original := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = original })
	hookClaimCommandRunnerWithEnvContext = func(ctx context.Context, env map[string]string) beads.CommandRunner {
		inner := original(ctx, env)
		return func(dir, name string, args ...string) ([]byte, error) {
			if name != "bd" || len(args) == 0 || (args[0] != "dep" && args[0] != "show" && args[0] != "query") {
				return inner(dir, name, args...)
			}
			started := time.Now()
			out, err := inner(dir, name, args...)
			r.log = append(r.log, strings.Join(args, " "))
			r.took = append(r.took, time.Since(started))
			return out, err
		}
	}
	return r
}

// spent is the time the requests after the first n took, in all.
func (r *vetoRequests) spent(n int) time.Duration {
	var total time.Duration
	for _, d := range r.took[n:] {
		total += d
	}
	return total
}

// since returns the requests logged after the first n, and whether any of them
// read dependencies.
func (r *vetoRequests) since(n int) ([]string, bool) {
	reads := r.log[n:]
	for _, read := range reads {
		if strings.HasPrefix(read, "dep ") {
			return reads, true
		}
	}
	return reads, false
}

// workerQueries are the worker pool agent's generated single-store work query
// and its withheld continuation.
func workerQueries() (string, string) {
	agent := config.Agent{Name: "worker"}
	return agent.EffectiveWorkQueryFor(config.QueryTopology{}), agent.EffectiveWorkQueryFor(config.QueryTopology{WithheldContinuation: true})
}

// claim runs one `gc hook --claim` for identity through the claim fan-out
// (claimHookWorkWithRunner) over the workspace's one store, with the work
// query run by the production runner, the work-query decisions cmdHook makes
// (the veto, the generated rows, the withheld continuation), the production
// veto read, and the production claim write (`bd update --claim`). Only the
// best-effort side seams are stubbed. extraEnv joins the work query's
// environment.
func (w *vetoRealBd) claim(query, identity string, extraEnv ...string) hookClaimJSONResult {
	w.t.Helper()
	env := append(slices.Clone(w.env), extraEnv...)
	ops := hookClaimOps{
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			s := w.store(assignee)
			return hookClaimThroughStore(beadID, assignee, func() (beads.Bead, bool, error) { return s.Claim(beadID) }, s.Get)
		},
		ReadWorkMeta: func(_ context.Context, _ string, _ []string, id, _ string) (beads.Bead, error) {
			return w.store("").Get(id)
		},
		DrainAck:                 func(io.Writer) error { return nil },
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
		CallerDeadline:           func() (time.Time, bool) { return time.Time{}, false },
	}
	generated, _ := workerQueries()
	opts := hookClaimOptions{
		Assignee:           identity,
		IdentityCandidates: hookClaimIdentityCandidates(identity),
		RouteTargets:       hookClaimRouteTargets("worker"),
		JSON:               true,
		DrainAck:           true,
		WorkOutcomeVeto:    hookClaimWorkQueryNeedsWorkOutcomeVeto(config.QueryTopology{}, query),
		WorkQueryGenerated: query == generated,
	}
	if opts.WorkQueryGenerated {
		agent := config.Agent{Name: "worker"}
		opts.WithheldContinuation = hookClaimWithheldContinuationQuery(w.dir, "city", &config.City{}, &agent, config.QueryTopology{}, opts.WorkOutcomeVeto, io.Discard)
	}
	var stdout, stderr bytes.Buffer
	started := time.Now()
	code := claimHookWorkWithRunner(query, w.dir, env, []hookStore{{dir: w.dir, env: env}}, opts, ops, shellWorkQueryWithEnv, nil, &stdout, &stderr)
	var result hookClaimJSONResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &result); err != nil {
		w.t.Fatalf("claim as %s: exit %d, stdout %q, stderr %q: %v", identity, code, stdout.String(), stderr.String(), err)
	}
	w.t.Logf("gc hook --claim as %s: exit=%d action=%s bead=%s reason=%s in %s\n%s", identity, code, result.Action, result.BeadID, result.Reason, time.Since(started).Round(time.Millisecond), strings.TrimSpace(stderr.String()))
	return result
}

// readyIDs is BdStore.Ready over a fresh store, as gc ready and the
// control-dispatcher scan read it.
func (w *vetoRealBd) readyIDs(query ...beads.ReadyQuery) []string {
	w.t.Helper()
	ready, err := w.store("").Ready(query...)
	if err != nil {
		w.t.Fatalf("BdStore.Ready: %v", err)
	}
	ids := make([]string, 0, len(ready))
	for _, r := range ready {
		ids = append(ids, r.ID)
	}
	return ids
}

// demand is what the controller's default scale check counts for the worker
// pool over a fresh store.
func (w *vetoRealBd) demand() []string {
	w.t.Helper()
	counts, demand, _, errs := defaultScaleCheckCountsAndDemand(nil, []defaultScaleCheckTarget{{template: "worker", storeKey: "city", store: w.store("")}})
	if len(errs) > 0 {
		w.t.Fatalf("default scale check: %v", errs)
	}
	w.t.Logf("controller counts %d for worker: %v", counts["worker"], demand["worker"].WorkBeadIDs)
	return demand["worker"].WorkBeadIDs
}

// TestHookClaimWorkOutcomeVetoAgainstRealBd drives a single-store pool worker
// end to end against a real bd. bd ready serves every dependent whose blocker
// closed, gc.work_outcome=blocked or not. The worker claims only the ones gc's
// own readiness serves: the dependent of a normal close, and the dependent of a
// step that passed. The dependents of a blocks, waits-for and
// conditional-blocks blocker that closed blocked stay open and unassigned. On
// bd's own Dolt engine the generated query's rows carry their edges, so no
// claim reads a dependency: each costs at most two blocker reads, however many
// withheld rows sit ahead of the work.
func TestHookClaimWorkOutcomeVetoAgainstRealBd(t *testing.T) {
	w := newVetoRealBd(t)
	t.Logf("bd: %s", strings.TrimSpace(w.run("bd", "version")))

	blocked := `{"gc.work_outcome":"blocked"}`
	b := w.create("blocker closed blocked", "--metadata", blocked)
	gate := w.create("waits-for blocker closed blocked", "--metadata", blocked)
	check := w.create("conditional blocker closed blocked", "--metadata", blocked)
	done := w.create("blocker closed normally")
	step := w.create("step that passed", "--metadata", `{"gc.step_ref":"review","gc.outcome":"pass","gc.work_outcome":"blocked"}`)
	vetoed := []string{
		w.routedDependent("dependent of a blocked blocks blocker", "blocked-by", b),
		w.routedDependent("dependent of a blocked waits-for blocker", "waits-for", gate),
		w.routedDependent("dependent of a blocked conditional blocker", "conditional-blocks", check),
	}
	served := []string{
		w.routedDependent("dependent of a normal close", "blocked-by", done),
		w.routedDependent("dependent of a passed step", "blocked-by", step),
	}
	w.run("bd", append([]string{"close", "--reason", "closed", "--json"}, b, gate, check, done, step)...)

	var bdReady []string
	var rows []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(w.run("bd", "ready", "--json", "--unassigned", "--metadata-field", "gc.routed_to=worker")), &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		bdReady = append(bdReady, r.ID)
	}
	t.Logf("bd ready serves %v; the veto withholds %v", bdReady, vetoed)

	gcReady := w.readyIDs()
	slices.Sort(gcReady)
	if want := slices.Sorted(slices.Values(served)); !slices.Equal(gcReady, want) {
		t.Fatalf("gc's readiness serves %v, want %v", gcReady, want)
	}

	query, _ := workerQueries()
	if !strings.Contains(query, "bd ready") || !hookClaimWorkQueryNeedsWorkOutcomeVeto(config.QueryTopology{}, query) {
		t.Fatal("the single-store work query does not read through bd ready under the veto")
	}

	requests := countVetoRequests(t)
	var claimed []string
	for i, identity := range []string{"worker-1", "worker-2", "worker-3"} {
		before := len(requests.log)
		result := w.claim(query, identity)
		reads, readDeps := requests.since(before)
		t.Logf("claim %d made %d veto requests in %s: %q", i+1, len(reads), requests.spent(before).Round(time.Millisecond), reads)
		if readDeps || len(reads) > 2 {
			t.Fatalf("claim %d made %d veto requests %q, want at most two blocker reads and no dependency read: the rows vouch for their edges", i+1, len(reads), reads)
		}
		if result.Action == "work" {
			claimed = append(claimed, result.BeadID)
			continue
		}
		if result.Action != "drain" || result.Reason != hookClaimReasonNoWork {
			t.Fatalf("claim as %s = %+v, want work or a no_work drain", identity, result)
		}
	}
	slices.Sort(claimed)
	if want := slices.Sorted(slices.Values(served)); !slices.Equal(claimed, want) {
		t.Fatalf("the workers claimed %v, want exactly %v", claimed, want)
	}
	for _, id := range vetoed {
		got, err := w.store("").Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "open" || got.Assignee != "" {
			t.Fatalf("%s is %s assigned to %q, want open and unassigned: its blocker closed gc.work_outcome=blocked", id, got.Status, got.Assignee)
		}
	}
}

// TestHookClaimReadsPastAWindowOfWithheldRowsAgainstRealBd is the window
// repro: twenty routed dependents of a blocker closed blocked fill the
// generated query's routed window, and the claimable row behind them is what
// the controller counts. The claim reads the store past the twenty and claims
// it, for two blocker reads and no dependency read.
func TestHookClaimReadsPastAWindowOfWithheldRowsAgainstRealBd(t *testing.T) {
	w := newVetoRealBd(t)
	t.Logf("bd: %s", strings.TrimSpace(w.run("bd", "version")))
	b := w.create("blocker closed blocked", "--metadata", `{"gc.work_outcome":"blocked"}`)
	for i := 0; i < config.RoutedReadyClaimWindow; i++ {
		w.routedDependent("withheld dependent", "blocked-by", b)
	}
	w.run("bd", "close", "--reason", "closed", "--json", b)
	// A lower priority than the withheld rows' default sorts it behind them
	// in every ready read, whatever bd breaks a created-at tie by.
	free := w.create("claimable routed work", "--priority", "4", "--metadata", `{"gc.routed_to":"worker"}`)

	if got := w.readyIDs(); !slices.Equal(got, []string{free}) {
		t.Fatalf("gc's readiness serves %v, want [%s]", got, free)
	}
	if got := w.demand(); !slices.Equal(got, []string{free}) {
		t.Fatalf("the controller counts %v, want [%s]", got, free)
	}
	query, _ := workerQueries()
	window, err := shellWorkQueryWithEnv(query, w.dir, w.env)
	if err != nil {
		t.Fatalf("work query: %v", err)
	}
	if strings.Contains(window, free) {
		t.Fatalf("the first read's window serves %s; the repro needs it hidden behind the withheld rows", free)
	}

	requests := countVetoRequests(t)
	result := w.claim(query, "worker-1")
	reads, readDeps := requests.since(0)
	t.Logf("the claim made %d veto requests in %s: %q", len(reads), requests.spent(0).Round(time.Millisecond), reads)
	if result.Action != "work" || result.BeadID != free {
		t.Fatalf("claim = %+v, want %s claimed past the withheld window", result, free)
	}
	if readDeps || len(reads) > 2 {
		t.Fatalf("the claim made %d veto requests %q, want at most two blocker reads and no dependency read", len(reads), reads)
	}
}

// TestHookClaimReadsPastAWithheldAssignedHeadAgainstRealBd is the assigned
// repro: the assigned-ready tier serves one row, and the withheld assignment
// at its head hid the ready one behind it. The claim reads past it and
// promotes the ready assignment.
func TestHookClaimReadsPastAWithheldAssignedHeadAgainstRealBd(t *testing.T) {
	w := newVetoRealBd(t)
	b := w.create("blocker closed blocked", "--metadata", `{"gc.work_outcome":"blocked"}`)
	head := w.create("withheld assignment", "--deps", "blocked-by:"+b, "--assignee", "worker-1")
	w.run("bd", "close", "--reason", "closed", "--json", b)
	next := w.create("ready assignment", "--priority", "4", "--assignee", "worker-1")
	w.create("claimable routed work", "--metadata", `{"gc.routed_to":"worker"}`)

	if got := w.readyIDs(beads.ReadyQuery{Assignee: "worker-1"}); !slices.Equal(got, []string{next}) {
		t.Fatalf("gc's readiness for worker-1 serves %v, want [%s] (%s is withheld)", got, next, head)
	}
	query, _ := workerQueries()
	first, err := shellWorkQueryWithEnv(query, w.dir, append(slices.Clone(w.env), "GC_SESSION_NAME=worker-1"))
	if err != nil {
		t.Fatalf("work query: %v", err)
	}
	if !strings.Contains(first, head) || strings.Contains(first, next) {
		t.Fatalf("the first read serves %s; the repro needs the withheld %s at the assigned tier's head", strings.TrimSpace(first), head)
	}
	result := w.claim(query, "worker-1", "GC_SESSION_NAME=worker-1")
	if result.Action != "work" || result.BeadID != next || result.Reason != "ready_assignment" {
		t.Fatalf("claim = %+v, want %s promoted past the withheld head", result, next)
	}
}

// TestBdStoreReadyVetoesAWaitsForOnlyLedgerAgainstRealBd is the controller
// repro: a ledger whose only blocking edge is a waits-for. A fresh store's
// Ready used to skip the veto there, so the controller counted the dependent
// the claim refuses: a seat spawned and drained, again and again. Ready now
// withholds it, the controller counts nothing, and the claim drains no_work.
func TestBdStoreReadyVetoesAWaitsForOnlyLedgerAgainstRealBd(t *testing.T) {
	w := newVetoRealBd(t)
	gate := w.create("waits-for blocker closed blocked", "--metadata", `{"gc.work_outcome":"blocked"}`)
	dependent := w.routedDependent("waits-for dependent", "waits-for", gate)
	w.run("bd", "close", "--reason", "closed", "--json", gate)

	if got := w.readyIDs(); slices.Contains(got, dependent) {
		t.Fatalf("gc's readiness serves %v, want %s withheld", got, dependent)
	}
	if got := w.demand(); len(got) != 0 {
		t.Fatalf("the controller counts %v, want nothing", got)
	}
	query, _ := workerQueries()
	if result := w.claim(query, "worker-1"); result.Action != "drain" || result.Reason != hookClaimReasonNoWork {
		t.Fatalf("claim = %+v, want a no_work drain, agreeing with the controller", result)
	}
}
