package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A bead store can ignore the metadata predicates a read pushes and answer
// with unfiltered rows: Beads Cloud cells (the bd connect / http backend) did
// so for metadata_field on ready, list and count. These tests run the
// GENERATED programs against a fake bd that does exactly that — it ignores
// --metadata-field, --unassigned and --no-assignee — and pin that each tier
// still outputs only the rows its own predicates admit (pushedReadFilter).

const (
	mfTarget = "rig/worker"
	mfOther  = "rig/other"
)

func mfRow(id, assignee string, metadata map[string]string) string {
	row := map[string]any{"id": id, "status": "open", "issue_type": "task", "assignee": assignee, "metadata": metadata}
	data, err := json.Marshal(row)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func mfRows(rows ...string) string { return "[" + strings.Join(rows, ",") + "]" }

var (
	// mfMine is the only row the routed tier admits.
	mfMine = mfRow("gcg-mine", "", map[string]string{"gc.routed_to": mfTarget})
	// mfForeign is routed to another agent.
	mfForeign = mfRow("gcg-foreign", "", map[string]string{"gc.routed_to": mfOther})
	// mfAssigned is routed to the target but already has an owner.
	mfAssigned = mfRow("gcg-assigned", "someone-else", map[string]string{"gc.routed_to": mfTarget})
	// mfWorkflow is a pre-routing workflow root naming the target only through
	// gc.run_target: the migration tier admits it.
	mfWorkflow = mfRow("gcg-workflow", "", map[string]string{"gc.run_target": mfTarget, "gc.kind": "workflow"})
	// mfForeignWorkflow names another target through gc.run_target.
	mfForeignWorkflow = mfRow("gcg-foreign-workflow", "", map[string]string{"gc.run_target": mfOther, "gc.kind": "workflow"})
	// mfUnrouted carries no route at all.
	mfUnrouted = mfRow("gcg-unrouted", "", map[string]string{})
)

// mfFakeBd is a bd that honors --assignee but ignores every metadata and
// unassigned predicate. A ready read answers $MF_READY, or $MF_FULL when
// unbounded (--limit 0); `bd query` and every other read answer "[]".
const mfFakeBd = `#!/bin/sh
case "$1" in
  ready)
    case "$*" in
      *--assignee*) printf '[]' ;;
      *"--limit=0"*|*"--limit 0"*) printf '%s' "${MF_FULL:-$MF_READY}" ;;
      *) printf '%s' "$MF_READY" ;;
    esac ;;
  *) printf '[]' ;;
esac
`

// runShellWithFakeBdCapture is runShellWithFakeBd reporting stdout, stderr and
// the exit status instead of failing on a non-zero exit. Like it, it stages the
// same script as `bd` and as `gc`, because every generated ready read asks
// `gc ready`.
func runShellWithFakeBdCapture(t *testing.T, shellCmd string, env map[string]string, bdScript string) (stdout, stderr string, exit int) {
	t.Helper()
	tmp := t.TempDir()
	writeFakeBin(t, filepath.Join(tmp, "bd"), bdScript)
	writeFakeBin(t, filepath.Join(tmp, "gc"), bdScript)
	commandEnv := []string{"PATH=" + tmp + string(os.PathListSeparator) + os.Getenv("PATH")}
	for k, v := range env {
		commandEnv = append(commandEnv, k+"="+v)
	}
	return runShellCommandCapture(t, shellCmd, commandEnv)
}

func mfIDs(t *testing.T, out string) []string {
	t.Helper()
	out = strings.TrimSpace(out)
	if out == "" {
		return nil
	}
	var rows []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("output is not a JSON array of beads: %v (%q)", err, out)
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func mfTopologies() []struct {
	name string
	topo QueryTopology
} {
	return []struct {
		name string
		topo QueryTopology
	}{
		{"bd104", QueryTopology{}},
		{"bd105", QueryTopology{Beads: BeadsConfig{BDCompatibility: BeadsBDCompatibility105}}},
	}
}

func mfAgent() *Agent { return &Agent{Name: "worker", Dir: "rig"} }

// The routed tier, in the combined work query and in the routed-pool-only
// query, serves only the unassigned row routed to the target.
func TestGeneratedRoutedTierRechecksMetadataOnFilterIgnoringStore(t *testing.T) {
	requireJQ(t)
	all := mfRows(mfForeign, mfAssigned, mfUnrouted, mfForeignWorkflow, mfMine, mfWorkflow)
	for _, tt := range mfTopologies() {
		for name, query := range map[string]string{
			"work":   mfAgent().EffectiveWorkQueryFor(tt.topo),
			"routed": mfAgent().EffectiveRoutedPoolQueryFor(tt.topo),
		} {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				stdout, stderr, exit := runShellWithFakeBdCapture(t, query, map[string]string{"MF_READY": all}, mfFakeBd)
				if exit != 0 {
					t.Fatalf("exit %d, stderr %q", exit, stderr)
				}
				if ids := mfIDs(t, stdout); !slices.Equal(ids, []string{"gcg-mine"}) {
					t.Fatalf("routed tier served %v, want only [gcg-mine] (stdout %q)", ids, stdout)
				}
				if !strings.Contains(stderr, WorkQueryFilterWarningPrefix+" the bead store ignored --metadata-field,--unassigned; 5 rows filtered client-side") {
					t.Errorf("stderr = %q, want the client-side filter warning naming 5 dropped rows", stderr)
				}
			})
		}
	}
}

// With no routed row for the target, the workflow-root migration tier serves
// only the root whose gc.run_target names the target — not the unrouted row,
// not another target's root, which the tier's own routed_to=="" jq would pass.
func TestGeneratedMigrationTierRechecksMetadataOnFilterIgnoringStore(t *testing.T) {
	requireJQ(t)
	rows := mfRows(mfForeign, mfAssigned, mfUnrouted, mfForeignWorkflow, mfWorkflow)
	for _, tt := range mfTopologies() {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, exit := runShellWithFakeBdCapture(t, mfAgent().EffectiveWorkQueryFor(tt.topo), map[string]string{"MF_READY": rows}, mfFakeBd)
			if exit != 0 {
				t.Fatalf("exit %d, stderr %q", exit, stderr)
			}
			if ids := mfIDs(t, stdout); !slices.Equal(ids, []string{"gcg-workflow"}) {
				t.Fatalf("work query served %v, want only [gcg-workflow] (stdout %q)", ids, stdout)
			}
		})
	}
}

// A store that ignores the metadata filter but honors --limit fills the
// bounded window with other agents' rows. The re-check empties it, and the
// tier's existing full-window rule re-reads unbounded, so the target's own
// row behind the window is still served.
func TestGeneratedRoutedTierRereadsPastAWindowOfForeignRows(t *testing.T) {
	requireJQ(t)
	window := make([]string, 0, RoutedReadyClaimWindow)
	for i := 0; i < RoutedReadyClaimWindow; i++ {
		window = append(window, mfRow("gcg-foreign-"+string(rune('a'+i)), "", map[string]string{"gc.routed_to": mfOther}))
	}
	full := append(append([]string(nil), window...), mfMine)
	stdout, stderr, exit := runShellWithFakeBdCapture(t, mfAgent().EffectiveWorkQueryFor(QueryTopology{}), map[string]string{
		"MF_READY": mfRows(window...),
		"MF_FULL":  mfRows(full...),
	}, mfFakeBd)
	if exit != 0 {
		t.Fatalf("exit %d, stderr %q", exit, stderr)
	}
	if ids := mfIDs(t, stdout); !slices.Equal(ids, []string{"gcg-mine"}) {
		t.Fatalf("work query served %v, want [gcg-mine] from the unbounded re-read (stdout %q)", ids, stdout)
	}
}

// The reconciler's count form counts only the demand its predicates admit:
// the routed row and the migration root, never the other rows.
func TestGeneratedPoolDemandCountRechecksMetadataOnFilterIgnoringStore(t *testing.T) {
	requireJQ(t)
	for _, tt := range mfTopologies() {
		for _, tc := range []struct {
			name string
			rows string
			want string
		}{
			{"routed and migration", mfRows(mfForeign, mfAssigned, mfUnrouted, mfForeignWorkflow, mfMine, mfWorkflow), "2"},
			{"nothing for the target", mfRows(mfForeign, mfAssigned, mfUnrouted, mfForeignWorkflow), "0"},
		} {
			t.Run(tt.name+"/"+tc.name, func(t *testing.T) {
				stdout, stderr, exit := runShellWithFakeBdCapture(t, mfAgent().EffectivePoolDemandQueryFor(tt.topo), map[string]string{"MF_READY": tc.rows}, mfFakeBd)
				if exit != 0 {
					t.Fatalf("exit %d, stderr %q", exit, stderr)
				}
				if got := strings.TrimSpace(stdout); got != tc.want {
					t.Fatalf("pool demand = %q, want %s", got, tc.want)
				}
			})
		}
	}
}

// The assigned graph-anchor tier serves only steps of THIS anchor routed to
// the target.
func TestGeneratedGraphAnchorTierRechecksMetadataOnFilterIgnoringStore(t *testing.T) {
	requireJQ(t)
	step := mfRow("gcg-step", "", map[string]string{"gc.root_bead_id": "gcg-root", "gc.routed_to": mfTarget})
	otherRoot := mfRow("gcg-other-root-step", "", map[string]string{"gc.root_bead_id": "gcg-root-2", "gc.routed_to": mfTarget})
	otherRoute := mfRow("gcg-other-route-step", "", map[string]string{"gc.root_bead_id": "gcg-root", "gc.routed_to": mfOther})
	script := `gc_assigned_workflow_anchor_json='[{"id":"gcg-root"}]'; ` +
		assignedGraphWorkflowAnchorReadyFunctionScript(QueryTopology{}) +
		`probe_assigned_graph_anchor_ready "$1"; printf "[]"`
	query := "sh -c '" + singleQuoteEscaped(script) + "' -- " + mfTarget
	stdout, stderr, exit := runShellWithFakeBdCapture(t, query, map[string]string{"MF_READY": mfRows(otherRoot, otherRoute, step)}, mfFakeBd)
	if exit != 0 {
		t.Fatalf("exit %d, stderr %q", exit, stderr)
	}
	if ids := mfIDs(t, stdout); !slices.Equal(ids, []string{"gcg-step"}) {
		t.Fatalf("graph anchor tier served %v, want only [gcg-step] (stdout %q)", ids, stdout)
	}
}

// Output the re-check cannot parse fails the query loud, as a failed read
// does, instead of being served or read as empty.
func TestGeneratedReadRecheckFailsLoudOnUnparseableOutput(t *testing.T) {
	requireJQ(t)
	for name, query := range map[string]string{
		"work":   mfAgent().EffectiveWorkQueryFor(QueryTopology{}),
		"demand": mfAgent().EffectivePoolDemandQueryFor(QueryTopology{}),
	} {
		for _, garbage := range []string{"not-json", `{"id":"x"}`, `[] []`} {
			t.Run(name+"/"+garbage, func(t *testing.T) {
				stdout, stderr, exit := runShellWithFakeBdCapture(t, query, map[string]string{"MF_READY": garbage}, mfFakeBd)
				if exit == 0 {
					t.Fatalf("exit 0 with stdout %q; an unparseable read must fail the query", stdout)
				}
				if !strings.Contains(stderr, "gc work query: gc ready output is not valid JSON") {
					t.Fatalf("stderr = %q, want the parse-failure line", stderr)
				}
			})
		}
	}
}

// On a store that honors the filter the re-check keeps every row and says
// nothing.
func TestGeneratedReadRecheckIsSilentOnAFilteringStore(t *testing.T) {
	requireJQ(t)
	stdout, stderr, exit := runShellWithFakeBdCapture(t, mfAgent().EffectiveWorkQueryFor(QueryTopology{}), map[string]string{"MF_READY": mfRows(mfMine)}, mfFakeBd)
	if exit != 0 {
		t.Fatalf("exit %d, stderr %q", exit, stderr)
	}
	if ids := mfIDs(t, stdout); !slices.Equal(ids, []string{"gcg-mine"}) {
		t.Fatalf("served %v, want [gcg-mine]", ids)
	}
	if strings.Contains(stderr, WorkQueryFilterWarningPrefix) {
		t.Fatalf("stderr = %q, want no filter warning when nothing was dropped", stderr)
	}
}

// on_boot reopens in-progress, ownerless work routed to its template. On a
// store that ignores --metadata-field and --no-assignee it must not reopen
// another template's work, or work someone owns.
func TestGeneratedOnBootRechecksMetadataOnFilterIgnoringStore(t *testing.T) {
	requireJQ(t)
	ip := func(id, assignee string, md map[string]string) string {
		row := map[string]any{"id": id, "status": "in_progress", "assignee": assignee, "metadata": md}
		data, _ := json.Marshal(row)
		return string(data)
	}
	rows := mfRows(
		ip("ip-mine", "", map[string]string{"gc.routed_to": mfTarget}),
		ip("ip-foreign", "", map[string]string{"gc.routed_to": mfOther}),
		ip("ip-owned", "someone", map[string]string{"gc.routed_to": mfTarget}),
		ip("ip-workflow", "", map[string]string{"gc.run_target": mfTarget, "gc.kind": "workflow"}),
		ip("ip-foreign-workflow", "", map[string]string{"gc.run_target": mfOther, "gc.kind": "workflow"}),
		ip("ip-task-run-target", "", map[string]string{"gc.run_target": mfTarget}),
		ip("ip-unrouted", "", map[string]string{}),
	)
	log := runLifecycleHookCommand(t, mfAgent().EffectiveOnBoot(), `#!/bin/sh
case "$1" in
  list) printf '%s' '`+rows+`' ;;
  update) printf '%s\n' "$*" >> "$BD_LOG" ;;
  *) printf '[]' ;;
esac
`)
	var reopened []string
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "update" {
			reopened = append(reopened, f[1])
		}
	}
	slices.Sort(reopened)
	if want := []string{"ip-mine", "ip-workflow"}; !slices.Equal(reopened, want) {
		t.Fatalf("on_boot reopened %v, want %v", reopened, want)
	}
}

// The re-check and the flags render from one pushedReadFilter, so every
// metadata key a generated bd read pushes is re-checked under the same key.
func TestPushedReadFilterRendersFlagsAndPredicatesFromOneValue(t *testing.T) {
	for name, f := range map[string]pushedReadFilter{
		"pool demand":  poolDemandReadFilter(),
		"migration":    poolDemandMigrationReadFilter(),
		"graph anchor": graphAnchorReadFilter(),
	} {
		args, sel, jqArgs := f.metadataArgs(), f.jqSelect(), f.jqArgs()
		for i, m := range f.metadata {
			if !strings.Contains(args, `--metadata-field "`+m.key+`=`+m.value+`"`) {
				t.Errorf("%s: flags %q lack %s", name, args, m.key)
			}
			if !strings.Contains(sel, `(.metadata | has("`+m.key+`"))`) ||
				!strings.Contains(sel, `((.metadata["`+m.key+`"] | if type == "string" then . else tojson end) == $`+jqArgVar(i)+`)`) {
				t.Errorf("%s: predicate %q does not check %s against $%s", name, sel, m.key, jqArgVar(i))
			}
			if !strings.Contains(jqArgs, `--arg `+jqArgVar(i)+` "`+m.value+`"`) {
				t.Errorf("%s: jq args %q do not bind %s", name, jqArgs, m.value)
			}
		}
		if f.unassignedFlag != readyUnassignedFlag || !strings.Contains(sel, `(.assignee // "") == ""`) {
			t.Errorf("%s: unassigned flag %q / predicate %q, want --unassigned re-checked", name, f.unassignedFlag, sel)
		}
	}
}
