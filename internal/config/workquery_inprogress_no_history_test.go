package config

import (
	"testing"
)

// This file pins the crash-recovery tier's behavior on the store shape
// bd-1.0.5 semantics actually create: a claimed formula step stored as a
// no-history row of bd's wisp plane (#9442).
//
// The shape, from the live report: plain `bd list --status in_progress` omits
// the row entirely (the wisps table is suppressed by default), its `ephemeral`
// field reads null — Ephemeral=false is omitempty — so the
// `ephemeral=true AND status=in_progress` sibling probe cannot match it
// either, and only `--include-ephemeral` lists it. The ready reads of the same
// generated query DO pass that flag, so a session claims from a plane its own
// recovery read never returns: it ends holding a claim it cannot see, drains
// with no_work, and is woken again while the claim stays stranded.

// planeSensitiveFakeBD models that store. `bd list` admits the wisp-plane
// rows only when the read carries --include-ephemeral, and only for the
// assignee it asked about — one row for the tier's --limit=1 read, the full
// window for the candidates read behind a graph anchor. `bd query`'s
// ephemeral snapshot has no in_progress rows (a claimed no-history step is
// not a true wisp). The routed `bd ready` read would serve an unrelated bead,
// so a query blind to its own claim hands the session fresh work instead of
// resuming it.
func planeSensitiveFakeBD(owner, firstRow, windowRows string) string {
	return `#!/bin/sh
set -eu
case "$1" in
  list)
    case "$*" in
      *--include-ephemeral*--assignee=` + owner + `*|*--assignee=` + owner + `*--include-ephemeral*)
        case "$*" in
          *--limit=1*) printf '%s' '` + firstRow + `' ;;
          *) printf '%s' '` + windowRows + `' ;;
        esac
        ;;
      *) printf '[]' ;;
    esac
    ;;
  query) printf '[]' ;;
  show) printf '[{"id":"enrichment-show","dependencies":[]}]' ;;
  ready)
    case "$*" in
      *gc.routed_to=*) printf '[{"id":"routed-bead","status":"open","issue_type":"task","assignee":""}]' ;;
      *) printf '[]' ;;
    esac
    ;;
  *) printf '[]' ;;
esac
`
}

// TestBD105WorkQueryResumesClaimedNoHistoryStep is the defect itself, across
// every shape the one-row crash-recovery read is generated for: plain, pool,
// and the legacy control-dispatcher form whose identity loop binds $cand. The
// query must exit 0 and print the claimed step; serving routed-bead instead is
// the stranded-claim loop the report describes.
func TestBD105WorkQueryResumesClaimedNoHistoryStep(t *testing.T) {
	claimed := `[{"id":"claimed-step","issue_type":"task","status":"in_progress","assignee":"gc-sess-1","metadata":{"gc.kind":"task","gc.root_bead_id":"workflow-root"}}]`
	shapes := []struct {
		name  string
		agent *Agent
	}{
		{"plain", &Agent{Name: "worker"}},
		{"pool", &Agent{Name: "worker", PoolName: "worker-pool"}},
		{"legacy", &Agent{Name: ControlDispatcherAgentName, Dir: "rig"}},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			res := runGeneratedQueryWithBD(t,
				shape.agent.EffectiveWorkQueryFor(singleStoreTopology()),
				workerSessionEnv(), fakeGCReadyFails,
				planeSensitiveFakeBD("gc-sess-1", claimed, claimed))
			if res.exit != 0 {
				t.Fatalf("work_query exited %d (stderr=%q); a healthy store with a claimed step must not fail", res.exit, res.stderr)
			}
			ids := workQueryOutputIDs(t, res.stdout)
			if !ids["claimed-step"] {
				t.Fatalf("work_query printed %q, want the session's claimed no-history step — a session that cannot see its own claim never resumes it", res.stdout)
			}
			if ids["routed-bead"] {
				t.Fatalf("work_query printed %q, which serves fresh routed work to a session that already holds a claim", res.stdout)
			}
		})
	}
}

// TestBD105WorkQueryPrefersOwnedNoHistoryStepBehindGraphRoot mirrors
// TestEffectiveWorkQueryPrefersOwnedInProgressStepWhenGraphRootSortsFirst on
// the no-history plane: the session's first in-progress row is its graph.v2
// workflow root and its owned step sorts behind it, both visible only with
// --include-ephemeral. The query must serve the owned step — not the root,
// not a ready bead. A fix that flags only the one-row read fails here: the
// root is remembered as the anchor, but the candidates read behind it stays
// plane-blind and the step is never seen.
func TestBD105WorkQueryPrefersOwnedNoHistoryStepBehindGraphRoot(t *testing.T) {
	root := `{"id":"workflow-root","status":"in_progress","assignee":"gc-sess-1","metadata":{"gc.kind":"workflow","gc.formula_contract":"graph.v2","gc.routed_to":"worker"}}`
	step := `{"id":"owned-step","status":"in_progress","assignee":"gc-sess-1","metadata":{"gc.kind":"task","gc.root_bead_id":"workflow-root","gc.routed_to":"worker"}}`
	a := &Agent{Name: "worker"}
	res := runGeneratedQueryWithBD(t,
		a.EffectiveWorkQueryFor(singleStoreTopology()),
		workerSessionEnv(), fakeGCReadyFails,
		planeSensitiveFakeBD("gc-sess-1", `[`+root+`]`, `[`+root+`,`+step+`]`))
	if res.exit != 0 {
		t.Fatalf("work_query exited %d (stderr=%q); a healthy store with a claimed step must not fail", res.exit, res.stderr)
	}
	ids := workQueryOutputIDs(t, res.stdout)
	if !ids["owned-step"] {
		t.Fatalf("work_query printed %q, want the owned step behind the graph root", res.stdout)
	}
	if ids["workflow-root"] {
		t.Fatalf("work_query printed %q; the workflow root is the anchor, not servable work", res.stdout)
	}
	if ids["routed-bead"] {
		t.Fatalf("work_query printed %q, which serves fresh routed work over a claim the session already holds", res.stdout)
	}
}
