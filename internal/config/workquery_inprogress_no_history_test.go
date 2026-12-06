package config

import (
	"strings"
	"testing"
)

// This file pins the crash-recovery tier's view of a session's own claims under
// bd_compatibility = "bd-1.0.5" on a single store (#9442).
//
// In that mode formula roots and steps are stored as no-history rows in bd's
// wisps table with Ephemeral=false, so `jq .ephemeral` reads null. A plain
// `bd list` reads only the issues table, and the `bd query
// 'ephemeral=true AND status=in_progress'` probe matches true wisps only, so
// without `--include-ephemeral` the session can never see the step it claimed
// through the ready reads (which do pass that flag), and the hook drains it
// with no_work while the claim stays stranded.

// fakeBDNoHistoryClaim is a plane-sensitive `bd`. `list` returns the session's
// in-progress rows only when argv carries `--include-ephemeral` (the rows omit
// `ephemeral`, as a no-history row does); the true-wisp `query` probe returns
// nothing; `ready` serves an unrelated bead only to the routed read. The rows
// `list` returns come from $FAKE_BD_LIST_ROWS, cut to one row for a
// `--limit=1` read the way bd bounds it.
const fakeBDNoHistoryClaim = `#!/bin/sh
case "$1" in
  list)
    case "$*" in
      *"--include-ephemeral"*)
        case "$*" in
          *'--assignee=gc-sess-1 '*'--limit=1') printf '%s' "$FAKE_BD_LIST_ROWS" | jq -c '.[:1]' ;;
          *'--assignee=gc-sess-1 '*) printf '%s' "$FAKE_BD_LIST_ROWS" ;;
          *) printf '[]' ;;
        esac
        ;;
      *) printf '[]' ;;
    esac
    ;;
  show)
    printf '[{"id":"nh-step","dependencies":[]}]'
    ;;
  ready)
    case "$*" in
      *"gc.routed_to="*) printf '[{"id":"routed-bead","status":"open","issue_type":"task","assignee":""}]' ;;
      *) printf '[]' ;;
    esac
    ;;
  *)
    printf '[]'
    ;;
esac
`

// noHistoryStepRow is the session's claimed formula step as bd lists it: no
// `ephemeral` field, because a no-history row's Ephemeral=false is omitempty.
const noHistoryStepRow = `{"id":"nh-step","issue_type":"task","status":"in_progress","assignee":"gc-sess-1","metadata":{"gc.kind":"task","gc.root_bead_id":"nh-root"}}`

// noHistoryRootRow is the session's graph.v2 workflow root, also a no-history
// row, which sorts ahead of its step.
const noHistoryRootRow = `{"id":"nh-root","issue_type":"task","status":"in_progress","assignee":"gc-sess-1","metadata":{"gc.kind":"workflow","gc.formula_contract":"graph.v2"}}`

// noHistoryAgentShapes are the agent shapes whose work query carries the
// crash-recovery tier: a plain agent, a pool agent, and the legacy
// control-dispatcher shape whose tier loops over `$cand`.
func noHistoryAgentShapes() []parityShape {
	return []parityShape{
		{"plain", &Agent{Name: "worker"}},
		{"pool", &Agent{Name: "worker", PoolName: "worker-pool"}},
		{"legacy", &Agent{Name: ControlDispatcherAgentName, Dir: "rig"}},
	}
}

func noHistoryEnv(rows string) map[string]string {
	env := workerSessionEnv()
	env["FAKE_BD_LIST_ROWS"] = rows
	return env
}

// TestBD105WorkQueryResumesClaimedNoHistoryStep is AC-1: a session's claimed
// no-history step, visible only to `bd list --include-ephemeral`, is served by
// the crash-recovery tier ahead of fresh routed work.
func TestBD105WorkQueryResumesClaimedNoHistoryStep(t *testing.T) {
	requireJQ(t)
	for _, shape := range noHistoryAgentShapes() {
		t.Run(shape.name, func(t *testing.T) {
			res := runGeneratedQueryWithBD(t, shape.agent.EffectiveWorkQueryFor(singleStoreTopology()),
				noHistoryEnv("["+noHistoryStepRow+"]"), fakeGCReadyFails, fakeBDNoHistoryClaim)
			if res.exit != 0 {
				t.Fatalf("work query exited %d (stdout=%q stderr=%q)", res.exit, res.stdout, res.stderr)
			}
			ids := workQueryOutputIDs(t, strings.TrimSpace(res.stdout))
			if !ids["nh-step"] {
				t.Fatalf("work query = %q, want the session's claimed no-history step nh-step", res.stdout)
			}
			if ids["routed-bead"] {
				t.Fatalf("work query = %q served fresh routed work while the session's own claim was stranded", res.stdout)
			}
		})
	}
}

// TestBD105WorkQueryPrefersOwnedNoHistoryStepBehindGraphRoot is AC-2: when the
// session's first in-progress row is its graph.v2 root and its owned step
// sorts behind it, both visible only with `--include-ephemeral`, the tier's
// candidates read behind the graph anchor also reaches that plane and serves
// the step, not the root and not fresh work.
func TestBD105WorkQueryPrefersOwnedNoHistoryStepBehindGraphRoot(t *testing.T) {
	requireJQ(t)
	for _, shape := range noHistoryAgentShapes() {
		t.Run(shape.name, func(t *testing.T) {
			res := runGeneratedQueryWithBD(t, shape.agent.EffectiveWorkQueryFor(singleStoreTopology()),
				noHistoryEnv("["+noHistoryRootRow+","+noHistoryStepRow+"]"), fakeGCReadyFails, fakeBDNoHistoryClaim)
			if res.exit != 0 {
				t.Fatalf("work query exited %d (stdout=%q stderr=%q)", res.exit, res.stdout, res.stderr)
			}
			ids := workQueryOutputIDs(t, strings.TrimSpace(res.stdout))
			if !ids["nh-step"] {
				t.Fatalf("work query = %q, want the owned no-history step nh-step", res.stdout)
			}
			if ids["nh-root"] || ids["routed-bead"] {
				t.Fatalf("work query = %q, the owned step must win over the graph root and fresh work", res.stdout)
			}
		})
	}
}

// fakeBDListRejectsIncludeEphemeral is a `bd` whose `list` does not register
// `--include-ephemeral`, as OSS bd v1.3.0 does, while the routed ready read
// would serve a bead. Every other `list` is a healthy empty answer.
const fakeBDListRejectsIncludeEphemeral = `#!/bin/sh
case "$1" in
  list)
    case "$*" in
      *"--include-ephemeral"*) printf 'Error: unknown flag: --include-ephemeral\n' >&2; exit 1 ;;
      *) printf '[]' ;;
    esac
    ;;
  ready)
    case "$*" in
      *"gc.routed_to="*) printf '[{"id":"routed-bead","status":"open","issue_type":"task","assignee":""}]' ;;
      *) printf '[]' ;;
    esac
    ;;
  *)
    printf '[]'
    ;;
esac
`

// TestBD105WorkQueryFailsLoudlyWhenBDListLacksIncludeEphemeral is AC-4: a
// bd-1.0.5 city on a `bd` that rejects `bd list --include-ephemeral` fails the
// query loudly, naming the read and carrying bd's diagnostic, rather than
// falling through to fresh work while its own claims are unreadable. The
// bd-1.0.4 control never passes the flag and keeps answering.
func TestBD105WorkQueryFailsLoudlyWhenBDListLacksIncludeEphemeral(t *testing.T) {
	requireJQ(t)
	for _, shape := range noHistoryAgentShapes() {
		t.Run(shape.name+"/bd105", func(t *testing.T) {
			res := runGeneratedQueryWithBD(t, shape.agent.EffectiveWorkQueryFor(singleStoreTopology()),
				workerSessionEnv(), fakeGCReadyFails, fakeBDListRejectsIncludeEphemeral)
			assertQueryFailedLoudly(t, res, "bd list --status in_progress failed")
			if strings.Contains(res.stdout, "routed-bead") {
				t.Errorf("work query printed %q: it served fresh work over a crash-recovery read that failed", res.stdout)
			}
			if !strings.Contains(res.stderr, "unknown flag: --include-ephemeral") {
				t.Errorf("work query stderr = %q, want bd's unknown-flag diagnostic passed through", res.stderr)
			}
		})
		t.Run(shape.name+"/bd104", func(t *testing.T) {
			res := runGeneratedQueryWithBD(t, shape.agent.EffectiveWorkQueryFor(QueryTopology{}),
				workerSessionEnv(), fakeGCReadyFails, fakeBDListRejectsIncludeEphemeral)
			if res.exit != 0 {
				t.Fatalf("bd-1.0.4 work query exited %d (stdout=%q stderr=%q); bd-1.0.4 must never pass --include-ephemeral to bd list", res.exit, res.stdout, res.stderr)
			}
			if !workQueryOutputIDs(t, strings.TrimSpace(res.stdout))["routed-bead"] {
				t.Errorf("bd-1.0.4 work query = %q, want the routed bead", res.stdout)
			}
		})
	}
}
