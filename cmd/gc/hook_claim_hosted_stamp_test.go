package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// D38: `gc hook --claim` on a work store attached to a Beads Cloud project
// (`bd connect`, backend "http") through the hosted gateway, whose actor
// stamping makes every agent of a local city write as the developer's
// verified subject. On 1.5.x the http scope is served by the bd CLI, so this
// is the only claim lane there is.

// stampedBdExit is a bd process failure with an exit status, the shape the
// BdStore classifiers read (an *exec.ExitError in production).
type stampedBdExit struct {
	code   int
	detail string
}

func (e *stampedBdExit) Error() string {
	return fmt.Sprintf("exit status %d: %s", e.code, e.detail)
}
func (e *stampedBdExit) ExitCode() int { return e.code }

// stampedBdRow is one bead of stampingBd.
type stampedBdRow struct {
	ID       string            `json:"id"`
	Status   string            `json:"status"`
	Assignee string            `json:"assignee,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// stampingBd is the bd CLI of a hosted workspace, modeled on the gateway's
// stamping rule: `bd update --claim` is stored under the developer's subject
// (the top-level actor is overwritten), while an assignment carried in the
// patch (`--assignee`) survives, under its --if-status/--if-assignee guards
// (exit 13 on a miss).
type stampingBd struct {
	subject string

	mu     sync.Mutex
	rows   map[string]*stampedBdRow
	claims int
}

func (b *stampingBd) snapshot(id string) stampedBdRow {
	b.mu.Lock()
	defer b.mu.Unlock()
	return *b.rows[id]
}

// workQuery is the hook's work query over the store: every non-closed bead.
func (b *stampingBd) workQuery(string, string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ids := make([]string, 0, len(b.rows))
	for id := range b.rows {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []stampedBdRow
	for _, id := range ids {
		if row := b.rows[id]; row.Status != "closed" {
			out = append(out, *row)
		}
	}
	data, err := json.Marshal(out)
	return string(data), err
}

func (b *stampingBd) run(_ string, name string, args ...string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if name != "bd" || len(args) == 0 {
		return nil, fmt.Errorf("unexpected command %s %v", name, args)
	}
	notFound := func(id string) error {
		return &stampedBdExit{code: 1, detail: fmt.Sprintf("Error resolving %s: no issue found matching %q", id, id)}
	}
	switch args[0] {
	case "query":
		// Get's wisp-tier probe after a show miss: the fake holds no wisps.
		return []byte("[]"), nil
	case "show":
		id := args[len(args)-1]
		row, ok := b.rows[id]
		if !ok {
			return nil, notFound(id)
		}
		return json.Marshal([]stampedBdRow{*row})
	case "update":
		flags := map[string]string{}
		var id string
		claim := false
		for i := 1; i < len(args); i++ {
			switch a := args[i]; a {
			case "--json":
			case "--claim":
				claim = true
			case "--status", "--assignee", "--if-status", "--if-assignee":
				flags[a] = args[i+1]
				i++
			default:
				if strings.HasPrefix(a, "--") {
					return nil, fmt.Errorf("stampingBd: unmodeled flag %s in %v", a, args)
				}
				id = a
			}
		}
		row, ok := b.rows[id]
		if !ok {
			return nil, notFound(id)
		}
		if claim {
			b.claims++
			row.Status, row.Assignee = "in_progress", b.subject
			return json.Marshal([]stampedBdRow{*row})
		}
		if want, ok := flags["--if-status"]; ok && want != row.Status {
			return []byte("Error: precondition failed"), &stampedBdExit{code: 13, detail: "precondition failed"}
		}
		if want, ok := flags["--if-assignee"]; ok && want != row.Assignee {
			return []byte("Error: precondition failed"), &stampedBdExit{code: 13, detail: "precondition failed"}
		}
		if v, ok := flags["--status"]; ok {
			row.Status = v
		}
		if v, ok := flags["--assignee"]; ok {
			row.Assignee = v
		}
		return json.Marshal([]stampedBdRow{*row})
	}
	return nil, fmt.Errorf("stampingBd: unmodeled bd %v", args)
}

// hostedHookScope is a work scope whose metadata selects the http backend
// (`bd connect`), so BdStore.ClaimFor claims by guarded assignment.
func hostedHookScope(t *testing.T) string {
	t.Helper()
	scope := t.TempDir()
	if err := os.MkdirAll(filepath.Join(scope, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope, ".beads", "metadata.json"), []byte(`{"database": "beads.db", "backend": "http"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return scope
}

// TestHookClaimOnAHostedScopeKeepsTheSessionAsHolder runs `gc hook --claim`
// for two agents of one city over the stamping hop. Each agent claims one
// bead under its own session, and no candidate is left in_progress under the
// developer's subject (before the fix one hook run stranded every candidate it
// tried: the stamped claim committed, hookClaimThroughStore read it as lost,
// and the hook moved on).
func TestHookClaimOnAHostedScopeKeepsTheSessionAsHolder(t *testing.T) {
	routed := map[string]string{"gc.routed_to": "worker"}
	bd := &stampingBd{subject: "usr_d38developer", rows: map[string]*stampedBdRow{
		"work-1": {ID: "work-1", Status: "open", Metadata: routed},
		"work-2": {ID: "work-2", Status: "open", Metadata: routed},
	}}
	originalRunner := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = originalRunner })
	hookClaimCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner { return bd.run }
	scope := hostedHookScope(t)

	runHook := func(agent string) (hookClaimJSONResult, string) {
		t.Helper()
		ops := hookClaimOps{
			Runner:            bd.workQuery,
			DrainAck:          func(io.Writer) error { return nil },
			EmitClaimRejected: func(string, string, string) {},
			StampWorkMeta: func(context.Context, string, []string, string, string, map[string]string) error {
				return nil
			},
		}
		var stdout, stderr bytes.Buffer
		code := doHookClaim("query", scope, hookClaimOptions{
			Assignee:     agent,
			RouteTargets: []string{"worker"},
			JSON:         true,
		}, ops, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("hook for %s exited %d; stdout=%q stderr=%q", agent, code, stdout.String(), stderr.String())
		}
		var result hookClaimJSONResult
		if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
			t.Fatalf("hook for %s: decoding %q: %v", agent, stdout.String(), err)
		}
		return result, stderr.String()
	}

	const agentA, agentB = "city/worker-1", "city/worker-2"
	first, stderrA := runHook(agentA)
	if first.BeadID != "work-1" || first.Assignee != agentA {
		t.Fatalf("agent A's hook = %+v (stderr %q), want work-1 for %s", first, stderrA, agentA)
	}
	if row := bd.snapshot("work-1"); row.Status != "in_progress" || row.Assignee != agentA {
		t.Fatalf("work-1 after agent A's hook = %+v, want in_progress for %s", row, agentA)
	}
	if row := bd.snapshot("work-2"); row.Status != "open" || row.Assignee != "" {
		t.Fatalf("work-2 after agent A's hook = %+v, want untouched (open, unassigned): a stranded candidate", row)
	}

	second, stderrB := runHook(agentB)
	if second.BeadID != "work-2" || second.Assignee != agentB {
		t.Fatalf("agent B's hook = %+v (stderr %q), want work-2 for %s", second, stderrB, agentB)
	}
	if row := bd.snapshot("work-1"); row.Assignee != agentA {
		t.Fatalf("work-1 after agent B's hook = %+v, want still held by %s", row, agentA)
	}
	if row := bd.snapshot("work-2"); row.Status != "in_progress" || row.Assignee != agentB {
		t.Fatalf("work-2 after agent B's hook = %+v, want in_progress for %s", row, agentB)
	}
	if bd.claims != 0 {
		t.Fatalf("bd update --claim ran %d times on the hosted scope, want none", bd.claims)
	}
}

// TestHookClaimWithBdStoreLosesAnotherAgentsBeadOnAHostedScope pins the
// exclusivity half directly on the claim seam: agent B's claim of the bead
// agent A holds is a lost claim, and the bead keeps A as its holder.
func TestHookClaimWithBdStoreLosesAnotherAgentsBeadOnAHostedScope(t *testing.T) {
	bd := &stampingBd{subject: "usr_d38developer", rows: map[string]*stampedBdRow{
		"work-1": {ID: "work-1", Status: "in_progress", Assignee: "city/worker-1"},
	}}
	originalRunner := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = originalRunner })
	hookClaimCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner { return bd.run }
	scope := hostedHookScope(t)

	current, ok, err := hookClaimWithBdStore(context.Background(), scope, nil, "work-1", "city/worker-2")
	if err != nil || ok {
		t.Fatalf("agent B's claim = (%+v, %v, %v), want lost", current, ok, err)
	}
	if current.Assignee != "city/worker-1" {
		t.Fatalf("rejection names holder %q, want city/worker-1", current.Assignee)
	}
	if row := bd.snapshot("work-1"); row.Assignee != "city/worker-1" || bd.claims != 0 {
		t.Fatalf("work-1 = %+v, claims = %d; want A still holding and no --claim", row, bd.claims)
	}
}

// TestHookClaimWithBdStoreFollowsBEADSDIRToAnHTTPWorkspace pins that the claim
// judges the workspace its bd child opens (the BEADS_DIR in the claim env),
// not the session's work directory, which holds no .beads of its own.
func TestHookClaimWithBdStoreFollowsBEADSDIRToAnHTTPWorkspace(t *testing.T) {
	bd := &stampingBd{subject: "usr_d38developer", rows: map[string]*stampedBdRow{
		"work-1": {ID: "work-1", Status: "open"},
	}}
	originalRunner := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = originalRunner })
	hookClaimCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner { return bd.run }
	workDir := t.TempDir()
	env := []string{"BEADS_DIR=" + filepath.Join(hostedHookScope(t), ".beads")}

	claimed, ok, err := hookClaimWithBdStore(context.Background(), workDir, env, "work-1", "city/worker-1")
	if err != nil || !ok || claimed.Assignee != "city/worker-1" {
		t.Fatalf("claim = (%+v, %v, %v), want won by city/worker-1", claimed, ok, err)
	}
	if bd.claims != 0 {
		t.Fatalf("bd update --claim ran %d times for an http BEADS_DIR, want none", bd.claims)
	}
}

// TestHookClaimWithBdStoreOnALocalDoltScopeIsByteIdenticalTo152 is the local
// regression pin: on a local Dolt scope the hook's claim is 1.5.2's exactly,
// `bd update <id> --claim --json` run under BEADS_ACTOR=<assignee> with the
// same environment, then the same read-back, and nothing else.
func TestHookClaimWithBdStoreOnALocalDoltScopeIsByteIdenticalTo152(t *testing.T) {
	scope := t.TempDir()
	if err := os.MkdirAll(filepath.Join(scope, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope, ".beads", "metadata.json"), []byte(`{"database": "dolt", "backend": "dolt", "dolt_mode": "server", "dolt_database": "gc"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	type call struct {
		dir  string
		args []string
		env  map[string]string
	}
	var calls []call
	originalRunner := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = originalRunner })
	hookClaimCommandRunnerWithEnvContext = func(_ context.Context, env map[string]string) beads.CommandRunner {
		return func(dir, name string, args ...string) ([]byte, error) {
			calls = append(calls, call{dir: dir, args: append([]string{name}, args...), env: env})
			return []byte(`[{"id":"work-1","status":"in_progress","assignee":"city/worker-1"}]`), nil
		}
	}
	env := []string{"BEADS_DIR=" + filepath.Join(scope, ".beads"), "GC_SESSION_ID=gc-s-1"}

	claimed, ok, err := hookClaimWithBdStore(context.Background(), scope, env, "work-1", "city/worker-1")
	if err != nil || !ok || claimed.Assignee != "city/worker-1" {
		t.Fatalf("claim = (%+v, %v, %v), want won by city/worker-1", claimed, ok, err)
	}
	// 1.5.2's sequence: the claim, then hookClaimThroughStore's read of the row.
	want := [][]string{
		{"bd", "update", "work-1", "--claim", "--json"},
		{"bd", "show", "--json", "work-1"},
	}
	if len(calls) != len(want) {
		t.Fatalf("bd calls = %+v, want %q", calls, want)
	}
	for i, got := range calls {
		if fmt.Sprint(got.args) != fmt.Sprint(want[i]) || got.dir != scope {
			t.Fatalf("bd call %d = %q in %q, want 1.5.2's %q in %q", i, got.args, got.dir, want[i], scope)
		}
	}
	got := calls[0]
	wantEnv := hookClaimEnvMap(env, scope, "city/worker-1")
	if fmt.Sprint(got.env) != fmt.Sprint(wantEnv) || got.env["BEADS_ACTOR"] != "city/worker-1" {
		t.Fatalf("claim env = %v, want 1.5.2's %v with BEADS_ACTOR=city/worker-1", got.env, wantEnv)
	}
}
