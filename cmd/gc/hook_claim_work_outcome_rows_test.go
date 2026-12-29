package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// vetoScope returns a store directory whose .beads/metadata.json is metadata
// (none when it is "").
func vetoScope(t *testing.T, metadata string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if metadata != "" {
		if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte(metadata), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const doltScopeMetadata = `{"database":"dolt","backend":"dolt","dolt_mode":"embedded"}`

// inlineVetoRow is routedVetoRow carrying its edges as bd's ready prints them:
// a dependencies array of the target and type pairs deps, and a
// dependency_count of its blocks edges.
func inlineVetoRow(id string, deps ...string) string {
	edges := make([]string, 0, len(deps)/2)
	blocks := 0
	for i := 0; i+1 < len(deps); i += 2 {
		edges = append(edges, fmt.Sprintf(`{"issue_id":%q,"depends_on_id":%q,"type":%q}`, id, deps[i], deps[i+1]))
		if deps[i+1] == "blocks" {
			blocks++
		}
	}
	row := fmt.Sprintf(`{"id":%q,"title":%q,"status":"open","priority":2,"issue_type":"task","dependency_count":%d,"metadata":{"gc.routed_to":"worker"}`, id, id, blocks)
	if len(edges) > 0 {
		row += `,"dependencies":[` + strings.Join(edges, ",") + `]`
	}
	return row + "}"
}

// generatedVetoClaimOptions are vetoClaimOptions for the generated work query,
// whose rows are bd's own, read with an environment that names no scope.
func generatedVetoClaimOptions() hookClaimOptions {
	opts := vetoClaimOptions()
	opts.WorkQueryGenerated = true
	opts.Env = []string{"GC_TEST_SCOPE=none"}
	return opts
}

func vetoReadsDependencies(reads []string) bool {
	for _, read := range reads {
		if strings.HasPrefix(read, "dep list") {
			return true
		}
	}
	return false
}

// TestHookClaimJudgesVouchedRowsWithTheBlockerReadAlone pins the local cost of
// the veto: on bd's own Dolt engine the generated query's rows carry every
// edge, so a claim reads no dependencies. The withheld row's waits-for edge
// comes from its row, its blocker is the one read, and the edge-free row
// behind it costs nothing.
func TestHookClaimJudgesVouchedRowsWithTheBlockerReadAlone(t *testing.T) {
	ledger := newVetoLedger(t)
	ledger.blockers["gc-gate"] = `{"gc.work_outcome":"blocked"}`
	c := &vetoClaim{t: t, dir: vetoScope(t, doltScopeMetadata), rows: vetoRows(
		inlineVetoRow("gc-waits", "gc-gate", "waits-for"),
		inlineVetoRow("gc-ready"),
	)}

	code, result, stderr := c.run(generatedVetoClaimOptions())
	if code != 0 || result.BeadID != "gc-ready" || !reflect.DeepEqual(c.claims, []string{"gc-ready"}) {
		t.Fatalf("claim = exit %d %+v after CAS %v, want gc-ready claimed alone; stderr=%s", code, result, c.claims, stderr)
	}
	if want := []string{"show gc-gate"}; !reflect.DeepEqual(ledger.reads, want) {
		t.Fatalf("veto reads = %q, want %q: the rows vouch for their edges", ledger.reads, want)
	}
}

// TestHookClaimReadsRowEdgesItCannotTrust pins when the claim trusts a row's
// edges: a row is taken at its word only when it is the generated query's,
// vouches for its edges, and was read on a scope positively served by bd's own
// Dolt engine. Here the row prints itself edge-free while the store holds a
// waits-for edge onto a blocker closed blocked, as a served scope's rows do.
// Every case reads the edges and withholds it.
func TestHookClaimReadsRowEdgesItCannotTrust(t *testing.T) {
	served := routedVetoRow("gc-row")
	for _, tc := range []struct {
		name      string
		metadata  string
		row       string
		generated bool
		env       []string
	}{
		{"custom work query", doltScopeMetadata, served, false, nil},
		{"http scope", `{"backend":"http","server_url":"https://store.example.test"}`, served, true, nil},
		{"served scope named Dolt", `{"backend":"Dolt","server_url":"https://store.example.test"}`, served, true, nil},
		{"scope without metadata", "", served, true, nil},
		{"bd serve named in the environment", doltScopeMetadata, served, true, []string{"BEADS_SERVER_URL=https://store.example.test"}},
		{"row that names no edge field", doltScopeMetadata, `{"id":"gc-row","title":"gc-row","status":"open","issue_type":"task","metadata":{"gc.routed_to":"worker"}}`, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledger := newVetoLedger(t)
			ledger.blockedBy("gc-row", "gc-gate", "waits-for", `{"gc.work_outcome":"blocked"}`)
			c := &vetoClaim{t: t, dir: vetoScope(t, tc.metadata), rows: vetoRows(tc.row)}
			opts := generatedVetoClaimOptions()
			opts.WorkQueryGenerated = tc.generated
			opts.Env = append(opts.Env, tc.env...)

			code, result, stderr := c.run(opts)
			if code != 0 || result.Reason != hookClaimReasonNoWork || len(c.claims) != 0 {
				t.Fatalf("claim = exit %d %+v after CAS %v, want gc-row withheld; stderr=%s", code, result, c.claims, stderr)
			}
			if want := []string{"dep list gc-row gc-row", "show gc-gate"}; !reflect.DeepEqual(ledger.reads, want) {
				t.Fatalf("veto reads = %q, want %q", ledger.reads, want)
			}
		})
	}

	// The control: the same scope and row shape, the row's own edges taken.
	ledger := newVetoLedger(t)
	ledger.blockers["gc-gate"] = `{"gc.work_outcome":"blocked"}`
	c := &vetoClaim{t: t, dir: vetoScope(t, doltScopeMetadata), rows: vetoRows(inlineVetoRow("gc-row", "gc-gate", "waits-for"))}
	if code, result, stderr := c.run(generatedVetoClaimOptions()); code != 0 || result.Reason != hookClaimReasonNoWork {
		t.Fatalf("claim = exit %d %+v, want gc-row withheld; stderr=%s", code, result, stderr)
	}
	if vetoReadsDependencies(ledger.reads) {
		t.Fatalf("veto reads = %q, want no dependency read on bd's own engine", ledger.reads)
	}
}

// vetoLedgersByDir installs one vetoLedger per store directory, so stores of
// one fan-out answer the same id differently.
func vetoLedgersByDir(t *testing.T, dirs ...string) map[string]*vetoLedger {
	t.Helper()
	ledgers := make(map[string]*vetoLedger, len(dirs))
	for _, dir := range dirs {
		ledgers[dir] = &vetoLedger{edges: map[string][]beads.Dep{}, blockers: map[string]string{}, fail: map[string]error{}, failShow: map[string]error{}}
	}
	original := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = original })
	hookClaimCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner {
		return func(dir, name string, args ...string) ([]byte, error) {
			ledger, ok := ledgers[dir]
			if !ok {
				return nil, fmt.Errorf("no ledger for %s", dir)
			}
			return ledger.run(dir, name, args...)
		}
	}
	return ledgers
}

// TestHookClaimKeepsVetoVerdictsPerStore: a verdict belongs to the store that
// judged it. The city's gc-same is withheld, and the rig's row of the same id
// is judged in the rig, where it is claimable.
func TestHookClaimKeepsVetoVerdictsPerStore(t *testing.T) {
	ledgers := vetoLedgersByDir(t, "/city", "/rig")
	ledgers["/city"].blockedBy("gc-same", "gc-b", "blocks", `{"gc.work_outcome":"blocked"}`)
	c := &vetoClaim{t: t}
	stores := []hookStore{{dir: "/city"}, {dir: "/rig", rig: "rig"}}
	run := func(_, dir string, _ []string) (string, error) {
		if dir == "/rig" {
			return vetoRows(prioritizedVetoRow("gc-same", 4)), nil
		}
		return vetoRows(prioritizedVetoRow("gc-same", 0)), nil
	}
	var stdout, stderr bytes.Buffer
	code := claimHookWorkWithRunner("query", "/city", nil, stores, vetoClaimOptions(), c.ops(), run, nil, &stdout, &stderr)
	if code != 0 || !reflect.DeepEqual(c.claims, []string{"gc-same"}) {
		t.Fatalf("claim exit = %d after CAS %v, want the rig's gc-same claimed; stdout=%s stderr=%s", code, c.claims, stdout.String(), stderr.String())
	}
	if want := []string{"dep list gc-same gc-same", "show gc-b"}; !reflect.DeepEqual(ledgers["/city"].reads, want) {
		t.Fatalf("city veto reads = %q, want %q", ledgers["/city"].reads, want)
	}
	if want := []string{"dep list gc-same gc-same"}; !reflect.DeepEqual(ledgers["/rig"].reads, want) {
		t.Fatalf("rig veto reads = %q, want %q: the rig's row is judged in the rig", ledgers["/rig"].reads, want)
	}
}

// TestHookClaimFailedBlockerReadWithholdsOnlyTheRowsItJudges: a failed read
// leaves unjudged only the rows it would have judged. The rest of the window
// is read together after gc-v01 is withheld; its blocker read fails, which
// leaves gc-a, whose blocker it was to confirm, unjudged through its retries,
// while gc-free, with no edge to judge, is claimed.
func TestHookClaimFailedBlockerReadWithholdsOnlyTheRowsItJudges(t *testing.T) {
	ledger := newVetoLedger(t)
	ledger.blockedBy("gc-v01", "gc-b01", "blocks", `{"gc.work_outcome":"blocked"}`)
	ledger.blockedBy("gc-a", "gc-ba", "blocks", `{}`)
	ledger.failShow["gc-ba"] = errors.New("exit status 1: Error: dial tcp 127.0.0.1:3307: connect: connection refused")
	c := &vetoClaim{t: t, rows: vetoRows(routedVetoRow("gc-v01"), routedVetoRow("gc-a"), routedVetoRow("gc-free"))}

	code, result, stderr := c.run(vetoClaimOptions())
	if code != 0 || result.BeadID != "gc-free" || !reflect.DeepEqual(c.claims, []string{"gc-free"}) {
		t.Fatalf("claim = exit %d %+v after CAS %v, want gc-free claimed; stderr=%s", code, result, c.claims, stderr)
	}
	if !strings.Contains(stderr, "skipping gc-a: judging gc-a against the gc.work_outcome=blocked veto") {
		t.Fatalf("stderr = %q, want gc-a named unjudged", stderr)
	}
	want := []string{
		"dep list gc-v01 gc-v01", "show gc-b01", "dep list gc-a gc-free", "show gc-ba",
		"dep list gc-a gc-a", "show gc-ba", "dep list gc-a gc-a", "show gc-ba", "dep list gc-a gc-a", "show gc-ba",
	}
	if !reflect.DeepEqual(ledger.reads, want) {
		t.Fatalf("veto reads = %q, want %q", ledger.reads, want)
	}
}
