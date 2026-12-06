package scripts_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Merge queue (TESTING.md "Merge queue"). Every required check must report
// on a queue entry's merge-group commit, from a merge_group run that has no
// github.event.pull_request at all: Check and CI / required
// (ci.yml), the four Analyze checks (codeql.yml), "bazel test
// (side-by-side)" and "BUILD files in sync" (bazel.yml). These tests
// simulate that event with evalGHExpr (gh_expr_test.go) and the workflows'
// own step scripts, following gastownhall/beads scripts/ci_merge_queue_test.go.

const (
	mergeQueueRepo      = "gastownhall/gascity"
	mergeQueueBaseSHA   = "1111111111111111111111111111111111111111"
	mergeQueueHeadSHA   = "2222222222222222222222222222222222222222"
	mergeQueueRef       = "refs/heads/gh-readonly-queue/main/pr-7001-" + mergeQueueBaseSHA
	mergeQueueRunID     = "424242"
	mergeQueueBotActor  = "github-merge-queue[bot]"
	mergeQueueCodeQLYML = ".github/workflows/codeql.yml"
	mergeQueueCIYML     = ".github/workflows/ci.yml"
)

// mergeQueueWorkflows: the workflows that carry a required check.
var mergeQueueWorkflows = []string{bazelMultiLaneWorkflow, mergeQueueCIYML, mergeQueueCodeQLYML}

// mergeGroupCtx: an evalGHExpr context for a merge_group run (no
// github.event.pull_request.* key: null on this event), plus extra.
func mergeGroupCtx(extra map[string]string) map[string]string {
	ctx := map[string]string{
		"github.event_name":                          "merge_group",
		"github.repository":                          mergeQueueRepo,
		"github.repository_owner":                    "gastownhall",
		"github.repository_owner_id":                 gastownhallOwnerID,
		"github.actor":                               mergeQueueBotActor,
		"github.ref":                                 mergeQueueRef,
		"github.run_id":                              mergeQueueRunID,
		"github.run_attempt":                         "1",
		"github.event.repository.default_branch":     "main",
		"github.event.merge_group.base_sha":          mergeQueueBaseSHA,
		"github.event.merge_group.head_sha":          mergeQueueHeadSHA,
		"github.event.merge_group.base_ref":          "refs/heads/main",
		"github.event.merge_group.head_ref":          mergeQueueRef,
		"vars.RBE_WEST_WORKERS":                      "true",
		"secrets.RBE_WEST_EXECUTOR":                  "grpcs://executor.invalid",
		"matrix.lane":                                "unit",
		"needs.rbe.outputs.mode":                     "remote",
		"steps.decide.outputs.mode":                  "remote",
		"steps.verify.outcome":                       "success",
		"steps.bazel.outcome":                        "success",
		"steps.llvm.outcome":                         "success",
		"needs.runner-policy.outputs.use_blacksmith": "true",
		"needs.runner-policy.outputs.runner_2vcpu":   "blacksmith-2vcpu-ubuntu-2404",
		"needs.runner-policy.outputs.runner_16vcpu":  "blacksmith-16vcpu-ubuntu-2404",
	}
	maps.Copy(ctx, extra)
	return ctx
}

type mqStep struct {
	Name string            `yaml:"name"`
	ID   string            `yaml:"id"`
	If   string            `yaml:"if"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	Env  map[string]string `yaml:"env"`
	With map[string]string `yaml:"with"`
}

type mqJob struct {
	Name     string            `yaml:"name"`
	If       string            `yaml:"if"`
	RunsOn   string            `yaml:"runs-on"`
	Needs    yaml.Node         `yaml:"needs"`
	Env      map[string]string `yaml:"env"`
	Steps    []mqStep          `yaml:"steps"`
	Strategy struct {
		Matrix struct {
			// A literal list (codeql.yml) or an expression (bazel.yml's
			// fromJSON of the rbe job's lanes).
			Include yaml.Node `yaml:"include"`
		} `yaml:"matrix"`
	} `yaml:"strategy"`
}

type mqWorkflow struct {
	On          map[string]yaml.Node `yaml:"on"`
	Concurrency map[string]string    `yaml:"concurrency"`
	Jobs        map[string]mqJob     `yaml:"jobs"`
}

func readMergeQueueWorkflow(t *testing.T, rel string) mqWorkflow {
	t.Helper()
	var wf mqWorkflow
	if err := yaml.Unmarshal([]byte(readFile(t, repoRoot(t), rel)), &wf); err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	return wf
}

func (j mqJob) needs(t *testing.T) []string {
	t.Helper()
	var one string
	if j.Needs.Kind == 0 {
		return nil
	}
	if err := j.Needs.Decode(&one); err == nil {
		return []string{one}
	}
	var many []string
	if err := j.Needs.Decode(&many); err != nil {
		t.Fatalf("needs: %v", err)
	}
	return many
}

func mqStepKey(s mqStep) string {
	if s.ID != "" {
		return s.ID
	}
	return s.Name
}

// TestMergeQueueRequiredChecksRunOnMergeGroup: the three workflows run on
// merge_group (exactly checks_requested), every required check is produced
// by a job of theirs, and no producing job, nor any job it needs, has an
// `if` that skips it on a merge group (a skipped required check never
// reports, and the entry waits until the queue's timeout ejects it).
func TestMergeQueueRequiredChecksRunOnMergeGroup(t *testing.T) {
	producers := map[string]string{} // required check -> workflow:job
	workflows := map[string]mqWorkflow{}
	for _, rel := range mergeQueueWorkflows {
		wf := readMergeQueueWorkflow(t, rel)
		workflows[rel] = wf
		mg, ok := wf.On["merge_group"]
		if !ok {
			t.Errorf("%s has no merge_group trigger; a queued PR would wait forever for its required checks", rel)
			continue
		}
		var trig struct {
			Types []string `yaml:"types"`
		}
		if err := mg.Decode(&trig); err != nil || !slices.Equal(trig.Types, []string{"checks_requested"}) {
			t.Errorf("%s merge_group types = %v (%v), want exactly [checks_requested]", rel, trig.Types, err)
		}
		for id, job := range wf.Jobs {
			names := []string{job.Name}
			if strings.Contains(job.Name, "${{ matrix.language }}") {
				names = nil
				var include []map[string]string
				if err := job.Strategy.Matrix.Include.Decode(&include); err != nil {
					t.Fatalf("%s job %s matrix include: %v", rel, id, err)
				}
				for _, entry := range include {
					names = append(names, strings.ReplaceAll(job.Name, "${{ matrix.language }}", entry["language"]))
				}
			}
			for _, name := range names {
				if slices.Contains(gascityRequiredChecks, name) {
					if prev, dup := producers[name]; dup {
						t.Errorf("required check %q is produced by %s and %s:%s", name, prev, rel, id)
					}
					producers[name] = rel + ":" + id
				}
			}
		}
	}
	for _, name := range gascityRequiredChecks {
		p, ok := producers[name]
		if !ok {
			t.Errorf("required check %q is produced by no job of %v", name, mergeQueueWorkflows)
			continue
		}
		rel, id, _ := strings.Cut(p, ":")
		wf := workflows[rel]
		// The producing job and its needs closure run on a merge group.
		seen := map[string]bool{}
		var walk func(id string)
		walk = func(id string) {
			if seen[id] {
				return
			}
			seen[id] = true
			job, ok := wf.Jobs[id]
			if !ok {
				t.Fatalf("%s: job %s (needed by %q) does not exist", rel, id, name)
			}
			if job.If != "" {
				runs := evalGHIfNeeds(t, job.If, mergeGroupCtx(nil))
				// Path-gated jobs (needs.changes.outputs.*) may skip; the
				// fan-in job's allow_skipped list decides, as on a PR.
				if !runs && !strings.Contains(job.If, "needs.") {
					t.Errorf("%s job %s (behind required check %q) has if %q, false on merge_group", rel, id, name, job.If)
				}
			}
			for _, n := range job.needs(t) {
				walk(n)
			}
		}
		walk(id)
		if job := wf.Jobs[id]; job.If != "" && job.If != "always()" && job.If != "${{ always() }}" {
			t.Errorf("%s job %s produces required check %q with if %q; it must always run", rel, id, name, job.If)
		}
	}
}

// evalGHIfNeeds evaluates a job `if`, treating any needs.* output the
// context lacks as the value that runs the job (the decision jobs' outputs
// are tested on their own).
func evalGHIfNeeds(t *testing.T, cond string, ctx map[string]string) bool {
	t.Helper()
	if strings.Contains(cond, "needs.") {
		return true
	}
	return evalGHIf(t, cond, ctx)
}

var mqEventRef = regexp.MustCompile(`github\.event_name|github\.event\.|github\.base_ref|github\.head_ref`)

// mergeQueueEventExprs: every expression in the three workflows that reads
// the event (its name, its payload, base_ref/head_ref), keyed
// "<file> <location>", and the value it yields on a merge_group run. A new
// one fails TestMergeQueueEventExpressionsAreAccountedFor until it is listed
// here with its merge_group value: no github.event.pull_request.* read
// without a fallback that keeps the merge group on the same-repo path.
var mergeQueueEventExprs = map[string]string{
	// bazel.yml
	"bazel.yml concurrency.group":                                                          "bazel-yml-" + mergeQueueRef, // the queue ref: unique per entry and base
	"bazel.yml concurrency.cancel-in-progress":                                             "false",                      // never cancel a queue run
	"bazel.yml jobs.rbe.steps[decide].env.PULL_REQUEST":                                    "false",                      // same-repo path...
	"bazel.yml jobs.rbe.steps[decide].env.FORK":                                            "false",                      // ...never the mint
	"bazel.yml jobs.rbe.steps[decide].env.PR_NUMBER":                                       "",                           // read in the fork arm only
	"bazel.yml jobs.rbe.steps[lanes].env.EVENT":                                            "merge_group",                // the PR lane set
	"bazel.yml jobs.rrc-seed.if":                                                           "false",                      // seeds on push to main only
	"bazel.yml jobs.rrc-verify.if":                                                         "false",                      // nightly and dispatch only
	"bazel.yml jobs.split-strict-alert.if":                                                 "false",                      // nightly only
	"bazel.yml jobs.realtime-alert.if":                                                     "false",                      // nightly only (TestRealtimeAlertRunsOnTheNightlyOnly)
	"bazel.yml jobs.rbe.steps[base].if":                                                    "false",                      // the queue ref is already the merge
	"bazel.yml jobs.rbe.steps[splitpaths].if":                                              "true",                       // the stopgap: judges the entry's own diff instead of a PR's files
	"bazel.yml jobs.rbe.steps[splitpaths].env.EVENT":                                       "merge_group",
	"bazel.yml jobs.rbe.steps[splitpaths].env.PR_NUMBER":                                   "", // the compare-API arm is used instead
	"bazel.yml jobs.rbe.steps[splitpaths].env.BASE_SHA":                                    mergeQueueBaseSHA,
	"bazel.yml jobs.rbe.steps[splitpaths].env.HEAD_SHA":                                    mergeQueueHeadSHA,
	"bazel.yml jobs.lane.steps[Split-strict downward ratchet].if":                          "false", // nightly and dispatch only
	"bazel.yml jobs.rbe.steps[base].env.BASE_REF":                                          "",      // (step skipped)
	"bazel.yml jobs.rbe.steps[Pre-warm the OSS worker pool (rbe-west)].env.DEFAULT_BRANCH": "main",
	"bazel.yml jobs.lane.steps[worker-env].env.DEFAULT_BRANCH":                             "main",
	"bazel.yml jobs.lane.steps[bazel].env.RBE_FORK_PR":                                     "", // fork modes only
	"bazel.yml jobs.lane.steps[OpenAPI breaking-change base spec].if":                      "true",
	"bazel.yml jobs.lane.steps[OpenAPI breaking-change base spec].env.BASE_SHA":            mergeQueueBaseSHA,
	"bazel.yml jobs.lane.steps[ci-analytics].env.PR_HINT":                                  "0",
	"bazel.yml jobs.lane.steps[Save LLVM archive cache].if":                                "false",       // push to main saves
	"bazel.yml jobs.lane.steps[Save Bazel runner cache].if":                                "false",       // push to main saves
	"bazel.yml jobs.lane.steps[Save Bazelisk and Bazel].if":                                "false",       // push to main saves
	"bazel.yml jobs.gate.steps[Evaluate].env.EVENT":                                        "merge_group", // logged only
	"bazel.yml jobs.coverage.if":                                                           "false",       // nightly/dispatch only
	"bazel.yml jobs.coverage.steps[worker-env].env.DEFAULT_BRANCH":                         "main",
	"bazel.yml jobs.sync-check.steps[pin].env.DEFAULT_BRANCH":                              "main",
	"bazel.yml jobs.coverage.steps[ci-analytics].env.PR_HINT":                              "0",
	"bazel.yml jobs.worker-host.steps[default-branch].env.DEFAULT_BRANCH":                  "main",
	"bazel.yml jobs.worker-host.steps[default-branch].env.BASE_SHA":                        mergeQueueBaseSHA, // merge_group.base_sha (fix 12)
	// ci.yml
	"ci.yml concurrency.group":                               "ci-merge_group-" + mergeQueueRef,
	"ci.yml concurrency.cancel-in-progress":                  "false",
	"ci.yml jobs.runner-policy.steps[policy].env.EVENT_NAME": "merge_group",
	"ci.yml jobs.runner-policy.steps[policy].env.PR_AUTHOR":  "", // runner_policy.py ignores it
	"ci.yml jobs.changes.steps[filter].with.base":            mergeQueueBaseSHA,
	"ci.yml jobs.changes.steps[filter].with.ref":             mergeQueueHeadSHA,
	// The native Windows logs (ga-a9fk0bph): the log header and the artifact name read
	// the PR head SHA with a github.sha fallback, so a merge group uses its own run's
	// SHA; the model context leaves both SHAs empty, hence "" and the bare "--1".
	"ci.yml jobs.windows-lane-test.steps[Test the Windows allowlist].env.PR_HEAD_SHA":                           "",
	"ci.yml jobs.credential-provider-windows.steps[Test credential-provider unit contract].env.PR_HEAD_SHA":     "",
	"ci.yml jobs.credential-provider-windows.steps[Test Windows Job Object descendant cleanup].env.PR_HEAD_SHA": "",
	"ci.yml jobs.windows-lane-test.steps[Retain the native Windows test log].with.name":                         "windows-lane-test--1",
	"ci.yml jobs.credential-provider-windows.steps[Retain the credential-provider Windows test logs].with.name": "credential-provider-windows--1",
	// codeql.yml: a merge group reports the required Analyze checks from
	// the merge-group step alone, on the 2 vCPU runner
	// (codeql_merge_group_test.go).
	"codeql.yml jobs.runner-policy.steps[policy].env.EVENT_NAME": "merge_group",
	"codeql.yml jobs.runner-policy.steps[policy].env.PR_AUTHOR":  "",
	"codeql.yml jobs.analyze.runs-on":                            "blacksmith-2vcpu-ubuntu-2404",
	"codeql.yml jobs.analyze.steps[merge-group].if":              "true",
	"codeql.yml jobs.analyze.steps[Checkout].if":                 "false",
	"codeql.yml jobs.analyze.steps[Set up Go].if":                "false",
	"codeql.yml jobs.analyze.steps[Restore Go modules].if":       "false",
	"codeql.yml jobs.analyze.steps[gocache].if":                  "false",
	"codeql.yml jobs.analyze.steps[Initialize CodeQL].if":        "false",
	"codeql.yml jobs.analyze.steps[Autobuild].if":                "false",
	"codeql.yml jobs.analyze.steps[Save Go build cache].if":      "false", // push to main saves
	"codeql.yml jobs.analyze.steps[Perform CodeQL Analysis].if":  "false",
}

// TestMergeQueueEventExpressionsAreAccountedFor evaluates every
// event-reading expression of the three workflows on a merge_group run and
// checks it against mergeQueueEventExprs, in both directions.
func TestMergeQueueEventExpressionsAreAccountedFor(t *testing.T) {
	ctx := mergeGroupCtx(nil)
	got := map[string]string{}
	add := func(key, expr string, isIf bool) {
		if !mqEventRef.MatchString(expr) {
			return
		}
		if _, dup := got[key]; dup {
			t.Errorf("two event expressions at %s; give the steps ids", key)
		}
		if isIf {
			got[key] = fmt.Sprint(evalGHIf(t, expr, ctx))
			return
		}
		got[key] = interpolateGH(t, expr, ctx)
	}
	for _, rel := range mergeQueueWorkflows {
		wf := readMergeQueueWorkflow(t, rel)
		file := strings.TrimPrefix(rel, ".github/workflows/")
		for k, v := range wf.Concurrency {
			add(file+" concurrency."+k, v, false)
		}
		for id, job := range wf.Jobs {
			prefix := file + " jobs." + id
			add(prefix+".if", job.If, true)
			add(prefix+".runs-on", job.RunsOn, false)
			for k, v := range job.Env {
				add(prefix+".env."+k, v, false)
			}
			for _, step := range job.Steps {
				sp := prefix + ".steps[" + mqStepKey(step) + "]"
				add(sp+".if", step.If, true)
				for k, v := range step.Env {
					add(sp+".env."+k, v, false)
				}
				for k, v := range step.With {
					add(sp+".with."+k, v, false)
				}
				if strings.Contains(step.Run, "github.event.pull_request") || strings.Contains(step.Run, "github.base_ref") || strings.Contains(step.Run, "github.head_ref") {
					t.Errorf("%s run interpolates an event field a merge group lacks; pass it through env", sp)
				}
			}
		}
	}
	keys := slices.Sorted(maps.Keys(got))
	for _, k := range keys {
		want, ok := mergeQueueEventExprs[k]
		if !ok {
			t.Errorf("unlisted event expression %s = %q on merge_group; add it to mergeQueueEventExprs once its merge_group value is right", k, got[k])
			continue
		}
		if got[k] != want {
			t.Errorf("%s = %q on merge_group, want %q", k, got[k], want)
		}
	}
	var stale []string
	for k := range mergeQueueEventExprs {
		if _, ok := got[k]; !ok {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	for _, k := range stale {
		t.Errorf("mergeQueueEventExprs lists %s, which no workflow has any more", k)
	}
}

// TestMergeQueueRunsOnTheSameRepoPath: a merge group is same-repo trust
// (only people who can merge can queue). bazel.yml's decide step, fed the
// env its expressions yield on merge_group, takes mode remote without asking
// the mint, also when the queueing actor is Dependabot; fresh-merge (a
// pull_request-only merge) is a no-op, and the gate passes a merge group's
// green run.
func TestMergeQueueRunsOnTheSameRepoPath(t *testing.T) {
	wf := readMultiLaneWorkflow(t)
	step := multiLaneRBEStep(t, wf, "decide")
	for _, actor := range []string{mergeQueueBotActor, "dependabot[bot]", "alice"} {
		env := map[string]string{}
		for k, v := range step.Env {
			env[k] = interpolateGH(t, v, mergeGroupCtx(map[string]string{"github.actor": actor}))
		}
		env["HAS_EXECUTOR"] = "true"
		mode, tier, err := multiLaneDecide(t, step.Run, env)
		if err != nil {
			t.Errorf("actor %s: decide failed on merge_group: %v", actor, err)
			continue
		}
		if mode != "remote" || tier != "" {
			t.Errorf("actor %s: merge_group mode %q tier %q, want remote (same-repo trust)", actor, mode, tier)
		}
	}

	var action struct {
		Runs struct {
			Steps []mqStep `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, repoRoot(t), ".github/actions/fresh-merge/action.yml")), &action); err != nil {
		t.Fatal(err)
	}
	for _, s := range action.Runs.Steps {
		if evalGHIf(t, s.If, mergeGroupCtx(nil)) {
			t.Errorf("fresh-merge step %q runs on merge_group (if %q); the queue ref is already the merge", s.Name, s.If)
		}
	}
}

// TestRealtimeAlertRunsOnTheNightlyOnly: bazel.yml's realtime-alert job
// files the realtime-nightly issue for a red scheduled run only. A merge
// group (whose own red lanes already eject the entry, and which never runs
// the realtime lanes), a pull request, a push and a dispatch (someone is
// already looking; RC Gate fails on the lanes itself) must skip it; so must
// a canceled run or one whose rbe job failed.
func TestRealtimeAlertRunsOnTheNightlyOnly(t *testing.T) {
	job, ok := readMergeQueueWorkflow(t, bazelMultiLaneWorkflow).Jobs["realtime-alert"]
	if !ok {
		t.Fatalf("%s has no realtime-alert job", bazelMultiLaneWorkflow)
	}
	if got := job.needs(t); !slices.Equal(got, []string{"rbe", "lane"}) {
		t.Errorf("realtime-alert needs %v, want [rbe lane] (the lane list and the lanes' conclusions)", got)
	}
	for _, event := range []string{"schedule", "merge_group", "pull_request", "push", "workflow_dispatch", "workflow_call"} {
		for _, rbe := range []string{"success", "failure"} {
			ctx := mergeGroupCtx(map[string]string{"github.event_name": event, "needs.rbe.result": rbe})
			want := event == "schedule" && rbe == "success"
			if got := evalGHIf(t, job.If, ctx); got != want {
				t.Errorf("realtime-alert if %q on %s (rbe %s) = %v, want %v", job.If, event, rbe, got, want)
			}
		}
	}
	if !strings.Contains(job.If, "!cancelled()") { //nolint:misspell // GitHub Actions status function
		t.Errorf("realtime-alert if %q: a canceled nightly must not file an issue", job.If)
	}
}

// realtimeAlertGHStub stands in for gh in the realtime-alert step: the jobs
// API answers from $GH_JOBS through jq (as gh --jq does), the issue list from
// $GH_ISSUES, the run list from $GH_PREV_SHA; issue create and comment record
// their arguments in $GH_DIR, and every call is logged to $GH_LOG.
const realtimeAlertGHStub = `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >>"$GH_LOG"
jqexpr=
args=("$@")
for ((i = 0; i < ${#args[@]}; i++)); do
	case "${args[$i]}" in --jq | -q) jqexpr=${args[$((i + 1))]} ;; esac
done
case "$1 $2" in
"api "*)
	case "$*" in */actions/runs/*/attempts/*/jobs*) jq -r "$jqexpr" "$GH_JOBS" ;; *) exit 9 ;; esac ;;
"run list") jq -rn --arg s "$GH_PREV_SHA" '[if $s == "" then empty else {headSha: $s} end]' | jq -r "$jqexpr" ;;
"label create") ;;
"issue list") jq -r "$jqexpr" "$GH_ISSUES" ;;
"issue create" | "issue comment")
	n=$(ls "$GH_DIR" | grep -c '^call-' || true)
	printf '%s\0' "$@" >"$GH_DIR/call-$n" ;;
*) echo "unexpected gh $*" >&2; exit 9 ;;
esac
`

// TestRealtimeAlertMatchesTheRealtimeLanes runs realtime-alert's step against
// a stub gh: it reads the conclusions of the acceptance-realtime and
// integration-packages-realtime legs by their job names (bare, or under the
// caller's job name as bazel-nightly.yml's workflow_call renders them), and
// files or comments on the realtime-nightly issue for those alone. A red
// split-strict, acceptance or integration-packages leg is someone else's
// alert (or the required check's), and a realtime lane the Lanes step left
// out of a nightly is itself red.
func TestRealtimeAlertMatchesTheRealtimeLanes(t *testing.T) {
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	job, ok := readMultiLaneWorkflow(t).Jobs["realtime-alert"]
	if !ok || len(job.Steps) != 1 {
		t.Fatalf("%s: want a realtime-alert job with one step", bazelMultiLaneWorkflow)
	}
	step := job.Steps[0]
	if strings.Contains(step.Run, "${{") {
		t.Errorf("realtime-alert interpolates an expression into its script; pass it through env")
	}
	if strings.Contains(step.Run, "split-strict") {
		t.Errorf("realtime-alert's script mentions split-strict; it reports the realtime lanes only")
	}
	const prev = "3333333333333333333333333333333333333333"
	const head = "4444444444444444444444444444444444444444"
	allLanes := `[{"lane":"unit"},{"lane":"acceptance"},{"lane":"integration-packages"},{"lane":"split-strict"},{"lane":"acceptance-realtime"},{"lane":"integration-packages-realtime"}]`
	jobsJSON := func(conclusions map[string]string, prefix string) string {
		var jobs []map[string]string
		for _, lane := range slices.Sorted(maps.Keys(conclusions)) {
			jobs = append(jobs, map[string]string{"name": prefix + "bazel / " + lane, "conclusion": conclusions[lane]})
		}
		b, err := json.Marshal(map[string]any{"jobs": jobs})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	green := map[string]string{
		"unit": "success", "acceptance": "success", "integration-packages": "success", "split-strict": "success",
		"acceptance-realtime": "success", "integration-packages-realtime": "success",
	}
	with := func(over map[string]string) map[string]string {
		m := maps.Clone(green)
		maps.Copy(m, over)
		return m
	}
	for _, tc := range []struct {
		name, lanes, prefix, issues string
		conclusions                 map[string]string
		wantCall                    string // "", "create" or "comment"
		wantInBody                  []string
	}{
		{name: "all green", lanes: allLanes, conclusions: green},
		{name: "red split-strict only", lanes: allLanes, conclusions: with(map[string]string{"split-strict": "failure"})},
		{name: "red acceptance and integration-packages only", lanes: allLanes, conclusions: with(map[string]string{"acceptance": "failure", "integration-packages": "failure"})},
		{
			name: "red acceptance-realtime", lanes: allLanes, conclusions: with(map[string]string{"acceptance-realtime": "failure"}),
			wantCall: "create", wantInBody: []string{"acceptance-realtime: failure", "/compare/" + prev + "..." + head},
		},
		{
			name: "red integration-packages-realtime under workflow_call", lanes: allLanes, prefix: "bazel (nightly: integration + coverage) / ",
			conclusions: with(map[string]string{"integration-packages-realtime": "failure"}),
			wantCall:    "create", wantInBody: []string{"integration-packages-realtime: failure"},
		},
		{
			name: "red realtime with an open issue", lanes: allLanes, issues: `[{"number":77}]`,
			conclusions: with(map[string]string{"integration-packages-realtime": "timed_out"}),
			wantCall:    "comment", wantInBody: []string{"integration-packages-realtime: timed_out"},
		},
		{
			name: "realtime lane missing from the lane list", lanes: `[{"lane":"unit"},{"lane":"acceptance"},{"lane":"acceptance-realtime"}]`,
			conclusions: green, wantCall: "create", wantInBody: []string{"integration-packages-realtime: not started"},
		},
		{
			name: "realtime leg that never reported", lanes: allLanes,
			conclusions: map[string]string{"unit": "success", "integration-packages-realtime": "success"},
			wantCall:    "create", wantInBody: []string{"acceptance-realtime: missing"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			ghDir := filepath.Join(dir, "gh")
			for _, d := range []string{bin, ghDir} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(realtimeAlertGHStub), 0o755); err != nil {
				t.Fatal(err)
			}
			issues := tc.issues
			if issues == "" {
				issues = "[]"
			}
			files := map[string]string{"jobs.json": jobsJSON(tc.conclusions, tc.prefix), "issues.json": issues}
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			ctx := map[string]string{
				"github.token": "t", "github.run_id": mergeQueueRunID, "github.run_attempt": "1",
				"github.server_url": "https://github.com", "github.repository": mergeQueueRepo,
				"github.sha": head, "needs.rbe.outputs.lanes": tc.lanes,
			}
			env := map[string]string{}
			for k, v := range step.Env {
				env[k] = interpolateGH(t, v, ctx)
			}
			maps.Copy(env, map[string]string{
				"PATH":                bin + string(os.PathListSeparator) + os.Getenv("PATH"),
				"GH_DIR":              ghDir,
				"GH_LOG":              filepath.Join(dir, "gh.log"),
				"GH_JOBS":             filepath.Join(dir, "jobs.json"),
				"GH_ISSUES":           filepath.Join(dir, "issues.json"),
				"GH_PREV_SHA":         prev,
				"GITHUB_REPOSITORY":   mergeQueueRepo,
				"GITHUB_STEP_SUMMARY": filepath.Join(dir, "summary"),
			})
			out, err := runWorkflowStepScript(t, dir, step.Run, env)
			if err != nil {
				t.Fatalf("the alert step failed: %v\n%s", err, out)
			}
			calls, _ := filepath.Glob(filepath.Join(ghDir, "call-*"))
			if tc.wantCall == "" {
				if len(calls) != 0 {
					t.Fatalf("the alert filed %d issue calls for a run whose realtime lanes are green\n%s", len(calls), out)
				}
				return
			}
			if len(calls) != 1 {
				t.Fatalf("the alert made %d issue calls, want one %s\n%s", len(calls), tc.wantCall, out)
			}
			raw, err := os.ReadFile(calls[0])
			if err != nil {
				t.Fatal(err)
			}
			argv := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
			if len(argv) < 2 || argv[0] != "issue" || argv[1] != tc.wantCall {
				t.Fatalf("gh %q, want gh issue %s", argv, tc.wantCall)
			}
			joined := strings.Join(argv, "\n")
			switch tc.wantCall {
			case "create":
				if !slices.Contains(argv, "realtime-nightly") {
					t.Errorf("gh issue create %q does not label the issue realtime-nightly", argv)
				}
			case "comment":
				if len(argv) < 3 || argv[2] != "77" {
					t.Errorf("gh issue comment %q, want a comment on the open issue #77", argv)
				}
			}
			for _, want := range append(tc.wantInBody, "https://github.com/"+mergeQueueRepo+"/actions/runs/"+mergeQueueRunID) {
				if !strings.Contains(joined, want) {
					t.Errorf("gh issue %s does not say %q:\n%s", tc.wantCall, want, joined)
				}
			}
			for _, lane := range []string{"split-strict", "bazel / acceptance\n", "integration-packages:"} {
				if strings.Contains(joined, lane) {
					t.Errorf("gh issue %s mentions %q, a lane this alert does not report", tc.wantCall, lane)
				}
			}
		})
	}
}
