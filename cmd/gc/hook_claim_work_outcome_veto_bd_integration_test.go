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

// newVetoRealBd skips unless a real bd is named: the pinned release bd the
// integration build declares (GC_TEST_PINNED_BD_BIN), or GC_TEST_BD_BIN.
func newVetoRealBd(t *testing.T) *vetoRealBd {
	t.Helper()
	bd := bazeltest.DataPath(t, "GC_TEST_PINNED_BD_BIN")
	if bd == "" {
		bd = strings.TrimSpace(os.Getenv("GC_TEST_BD_BIN"))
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

// claim runs one `gc hook --claim` for identity through doHookClaim, with the
// default single-store work query run by the production runner, the work-query
// decision cmdHook makes, the production veto read, and the production claim
// write (`bd update --claim`). Only the best-effort side seams are stubbed.
func (w *vetoRealBd) claim(query, identity string) hookClaimJSONResult {
	w.t.Helper()
	ops := hookClaimOps{
		Runner: func(command, dir string) (string, error) { return shellWorkQueryWithEnv(command, dir, w.env) },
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
	}
	opts := hookClaimOptions{
		Assignee:           identity,
		IdentityCandidates: hookClaimIdentityCandidates(identity),
		RouteTargets:       hookClaimRouteTargets("worker"),
		Env:                w.env,
		JSON:               true,
		DrainAck:           true,
		WorkOutcomeVeto:    hookClaimWorkQueryNeedsWorkOutcomeVeto(config.QueryTopology{}, query),
	}
	var stdout, stderr bytes.Buffer
	code := doHookClaim(query, w.dir, opts, ops, &stdout, &stderr)
	var result hookClaimJSONResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &result); err != nil {
		w.t.Fatalf("claim as %s: exit %d, stdout %q, stderr %q: %v", identity, code, stdout.String(), stderr.String(), err)
	}
	w.t.Logf("gc hook --claim as %s: exit=%d action=%s bead=%s reason=%s\n%s", identity, code, result.Action, result.BeadID, result.Reason, strings.TrimSpace(stderr.String()))
	return result
}

// TestHookClaimWorkOutcomeVetoAgainstRealBd drives a single-store pool worker
// end to end against a real bd. bd ready serves every dependent whose blocker
// closed, gc.work_outcome=blocked or not. The worker claims only the ones gc's
// own readiness serves: the dependent of a normal close, and the dependent of a
// step that passed. The dependents of a blocks, waits-for and
// conditional-blocks blocker that closed blocked stay open and unassigned, and
// though all three sit ahead of the work in the queue, no claim spends more
// than four veto reads on them.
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

	ready, err := w.store("").Ready()
	if err != nil {
		t.Fatalf("BdStore.Ready: %v", err)
	}
	var gcReady []string
	for _, r := range ready {
		gcReady = append(gcReady, r.ID)
	}
	slices.Sort(gcReady)
	if want := slices.Sorted(slices.Values(served)); !slices.Equal(gcReady, want) {
		t.Fatalf("gc's readiness serves %v, want %v", gcReady, want)
	}

	agent := config.Agent{Name: "worker"}
	query := agent.EffectiveWorkQueryFor(config.QueryTopology{})
	if !strings.Contains(query, "bd ready") || !hookClaimWorkQueryNeedsWorkOutcomeVeto(config.QueryTopology{}, query) {
		t.Fatal("the single-store work query does not read through bd ready under the veto")
	}

	// Count the veto's own bd requests: every dependency read and blocker
	// read the claims make goes through the claim-path runner.
	original := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = original })
	var vetoReads []string
	hookClaimCommandRunnerWithEnvContext = func(ctx context.Context, env map[string]string) beads.CommandRunner {
		inner := original(ctx, env)
		return func(dir, name string, args ...string) ([]byte, error) {
			if name == "bd" && len(args) > 0 && (args[0] == "dep" || args[0] == "show" || args[0] == "query") {
				vetoReads = append(vetoReads, strings.Join(args, " "))
			}
			return inner(dir, name, args...)
		}
	}

	var claimed []string
	for i, identity := range []string{"worker-1", "worker-2", "worker-3"} {
		before := len(vetoReads)
		result := w.claim(query, identity)
		t.Logf("claim %d made %d veto reads: %q", i+1, len(vetoReads)-before, vetoReads[before:])
		// The first row is read alone and the rest together once it is
		// withheld: two dependency reads and two blocker reads at most, with
		// every blocker here held in the issues table.
		if n := len(vetoReads) - before; n > 4 {
			t.Fatalf("claim %d made %d veto reads, want at most 4: %q", i+1, n, vetoReads[before:])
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
