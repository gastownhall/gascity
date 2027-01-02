package scripts_test

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// This file is a static-analysis test over the workflow YAML, in the style
// of ci_merge_queue_test.go (which covers merge_group alone). For every
// context in ciUnionRequiredChecks it asks two questions that GitHub keeps
// apart for a required check (docs.github.com, "Troubleshooting required
// status checks", "Handling skipped but required checks"):
//
//   - Does the check report on every pull request into main and every merge
//     group? A workflow that does not start for an event posts none of its
//     checks, and a required check that never posts stays Pending and
//     blocks the merge. A workflow does not start when it has no trigger for
//     the event, or when a trigger filter on paths, branches or activity
//     types leaves the event out. A check that no job is sure to post on
//     every run (jobCheckNames) stalls the same way. That was #9114:
//     "bazel / split-strict" was a required check, its lane of bazel.yml's
//     run-time matrix never started for fork pull requests or merge groups,
//     and neither could merge.
//   - Does the producing job run whenever its workflow does? GitHub reports
//     a job that a condition skips as Success. Such a skip does not stall a
//     pull request: it lets the required check pass without its gate
//     running. A condition that holds only for same-repo pull requests, or
//     only outside the merge queue, is how such a bypass gets in. A skipped
//     matrix job is the exception: it posts one check under its unexpanded
//     name, such as "Analyze (${{ matrix.language }})", so its required legs
//     stay Pending instead of passing.
//
// A fork's pull request triggers the same pull_request workflows as a
// same-repo one, and the second question allows no condition at all on a
// producer's path, so neither question has a separate answer for forks.
//
// No live endpoint is read: the required-check list is the checked-in
// ciUnionRequiredChecks (ci_required_checks_union_test.go), and the fixtures
// below are literal YAML, not calls to the GitHub API.

// ciUnionStoreclassYML: the fourth workflow with a required check. The
// other three (bazel.yml, ci.yml, codeql.yml) are mergeQueueWorkflows,
// defined in ci_merge_queue_test.go.
const ciUnionStoreclassYML = ".github/workflows/storeclass-baseline.yml"

// ciUnionRequiredWorkflows: every workflow that produces a context in
// ciUnionRequiredChecks.
var ciUnionRequiredWorkflows = append(slices.Clone(mergeQueueWorkflows), ciUnionStoreclassYML)

// ciUnionEvents: the events every required check must report on. The
// pull_request event covers same-repo and fork pull requests alike.
var ciUnionEvents = []string{"pull_request", "merge_group"}

// requiredTriggerTypes: the activity types that a required workflow's
// trigger must keep when it lists types at all. For pull_request they are
// GitHub's default set, which runs the checks when a pull request is opened,
// pushed to and reopened. For merge_group, checks_requested is the only type.
var requiredTriggerTypes = map[string][]string{
	"pull_request": {"opened", "synchronize", "reopened"},
	"merge_group":  {"checks_requested"},
}

// workflowEventTrigger: one event's entry under a workflow's `on:`. Its
// filters decide which pull requests, pushes or merge groups start the
// workflow.
type workflowEventTrigger struct {
	Types          []string `yaml:"types"`
	Branches       []string `yaml:"branches"`
	BranchesIgnore []string `yaml:"branches-ignore"`
	Paths          []string `yaml:"paths"`
	PathsIgnore    []string `yaml:"paths-ignore"`
}

// readCIUnionWorkflows parses every workflow of ciUnionRequiredWorkflows,
// keyed by its path.
func readCIUnionWorkflows(t *testing.T) map[string]mqWorkflow {
	t.Helper()
	workflows := map[string]mqWorkflow{}
	for _, rel := range ciUnionRequiredWorkflows {
		workflows[rel] = readMergeQueueWorkflow(t, rel)
	}
	return workflows
}

// requiredTriggerGap returns why wf can fail to start for an event of this
// kind into main, or "" when every one starts it (triggerGap). It fails the
// test when the trigger cannot be judged: it does not decode, or a branch
// pattern is malformed or uses an operator that branchPatternMatch does not
// model.
func requiredTriggerGap(t *testing.T, wf mqWorkflow, event string) string {
	t.Helper()
	gap, err := triggerGap(wf, event)
	if err != nil {
		t.Fatalf("the %s trigger: %v", event, err)
	}
	return gap
}

// triggerGap returns why wf can fail to start for an event of this kind into
// main, or "" when every one starts it. The trigger can be missing. It can
// filter by paths, so that a change touching none of them, or only ignored
// ones, does not start the workflow. It can filter by branches that leave
// out main. Or it can filter by types that leave out one that
// requiredTriggerTypes needs. An error means the trigger cannot be judged.
func triggerGap(wf mqWorkflow, event string) (string, error) {
	node, ok := wf.On[event]
	if !ok {
		return "has no " + event + " trigger", nil
	}
	// A bare key, such as storeclass-baseline.yml's `merge_group:`, is a
	// null node: it decodes to a trigger with no filter at all.
	var trigger workflowEventTrigger
	if err := node.Decode(&trigger); err != nil {
		return "", fmt.Errorf("decode: %w", err)
	}
	if len(trigger.Paths) > 0 {
		return fmt.Sprintf("filters %s by paths %v", event, trigger.Paths), nil
	}
	if len(trigger.PathsIgnore) > 0 {
		return fmt.Sprintf("filters %s by paths-ignore %v", event, trigger.PathsIgnore), nil
	}
	if len(trigger.Branches) > 0 {
		admitted, err := branchFilterAdmits(trigger.Branches, "main")
		if err != nil {
			return "", err
		}
		if !admitted {
			return fmt.Sprintf("filters %s by branches %v, which leave out main", event, trigger.Branches), nil
		}
	}
	for _, p := range trigger.BranchesIgnore {
		ignored, err := branchPatternMatch(p, "main")
		if err != nil {
			return "", err
		}
		if ignored {
			return fmt.Sprintf("filters %s by branches-ignore %v, which match main", event, trigger.BranchesIgnore), nil
		}
	}
	if len(trigger.Types) > 0 {
		for _, want := range requiredTriggerTypes[event] {
			if !slices.Contains(trigger.Types, want) {
				return fmt.Sprintf("filters %s by types %v, which leave out %s", event, trigger.Types, want), nil
			}
		}
	}
	return "", nil
}

// branchFilterAdmits reports whether a `branches` filter admits branch. As
// in GitHub's filter syntax, the patterns apply in order, and a `!` pattern
// drops a branch that an earlier pattern admitted.
func branchFilterAdmits(patterns []string, branch string) (bool, error) {
	admitted := false
	for _, p := range patterns {
		negated := strings.HasPrefix(p, "!")
		ok, err := branchPatternMatch(strings.TrimPrefix(p, "!"), branch)
		if err != nil {
			return false, err
		}
		if ok {
			admitted = !negated
		}
	}
	return admitted, nil
}

// branchPatternMatch reports whether a branch filter pattern matches
// branch. For a branch name without `/`, such as main, path.Match treats
// `*`, `**` and `[...]` the way GitHub's filter syntax does. GitHub's `?`
// and `+` repeat the character before them, zero or one time and one or
// more times, which path.Match does not model: its `?` is any one character
// and its `+` is literal. It would find main in `mai?`, which GitHub reads
// as ma or mai, and miss it in `main+`, which GitHub reads as main, mainn
// and so on. So a pattern with either operator unescaped is an error, never
// a guess.
func branchPatternMatch(pattern, branch string) (bool, error) {
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++ // the escaped character is literal
		case '?', '+':
			return false, fmt.Errorf("branch filter pattern %q uses GitHub's %c operator, which this test does not model, so it cannot tell whether the pattern matches %s", pattern, pattern[i], branch)
		}
	}
	ok, err := path.Match(pattern, branch)
	if err != nil {
		return false, fmt.Errorf("branch filter pattern %q: %w", pattern, err)
	}
	return ok, nil
}

// ciUnionProducer: the workflow and the job that report a required check.
type ciUnionProducer struct {
	workflow string
	job      string
}

// requiredCheckProducers finds, across workflows, the job that reports each
// check in required. It also returns a description of every check that two
// jobs report.
func requiredCheckProducers(t *testing.T, workflows map[string]mqWorkflow, required []string) (map[string]ciUnionProducer, []string) {
	t.Helper()
	producers := map[string]ciUnionProducer{}
	var duplicates []string
	for _, rel := range slices.Sorted(maps.Keys(workflows)) {
		wf := workflows[rel]
		for _, id := range slices.Sorted(maps.Keys(wf.Jobs)) {
			for _, name := range jobCheckNames(t, rel, id, wf.Jobs[id]) {
				if !slices.Contains(required, name) {
					continue
				}
				if prev, dup := producers[name]; dup {
					duplicates = append(duplicates, fmt.Sprintf("required check %q is produced by both %s:%s and %s:%s", name, prev.workflow, prev.job, rel, id))
					continue
				}
				producers[name] = ciUnionProducer{workflow: rel, job: id}
			}
		}
	}
	return producers, duplicates
}

// jobCheckNames: the check names that job id of workflow rel is sure to post
// on every run. A job with no matrix posts its name, or its id when it has
// no name. A job that calls a reusable workflow, or has a matrix, gets a
// name here only where its checks are certain, so a required check that only
// such a job could post has no producer:
//
//   - A job that calls a reusable workflow (uses:) posts each check of the
//     called workflow as "<caller> / <called job>", never one of its own, so
//     it gets none.
//   - A matrix job posts one check per leg. When its name has no matrix
//     value in it, GitHub appends the leg's values to the name, or to the id
//     of an unnamed job ("Unit tests (macos-latest, 3.10)"), so neither the
//     bare name nor the id is ever posted.
//   - The one matrix expanded here is codeql.yml's: a name built from
//     ${{ matrix.language }} over a literal include list and no other matrix
//     key. Every entry of that list is a leg on every run. A matrix variable
//     beside the list changes the legs: GitHub adds each entry to every
//     combination of the variables, and a later entry overwrites what an
//     earlier one added (the workflow syntax for
//     jobs.<job_id>.strategy.matrix.include). A name built from another
//     matrix value is not expanded.
//
// bazel.yml's lane job takes its legs from a list that the rbe job computes
// at run time, and a leg left out of that list posts nothing. That is how
// #9114's split-strict check went missing.
func jobCheckNames(t *testing.T, rel, id string, job mqJob) []string {
	t.Helper()
	const leg = "${{ matrix.language }}"
	matrix := job.Strategy.Matrix
	hasMatrix := matrix.Include.Kind != 0 || len(matrix.Other) > 0
	switch {
	case job.Uses != "":
		return nil
	case !hasMatrix && job.Name == "":
		return []string{id}
	case !hasMatrix:
		return []string{job.Name}
	case !strings.Contains(job.Name, leg) || len(matrix.Other) > 0 || matrix.Include.Kind != yaml.SequenceNode:
		return nil
	}
	var include []map[string]string
	if err := matrix.Include.Decode(&include); err != nil {
		t.Fatalf("%s job %s matrix include: %v", rel, id, err)
	}
	names := make([]string, 0, len(include))
	for _, entry := range include {
		names = append(names, strings.ReplaceAll(job.Name, leg, entry["language"]))
	}
	return names
}

// isAlwaysIf reports whether cond is always(), bare or wrapped: the one
// `if` that runs a job whatever the jobs it needs did.
func isAlwaysIf(cond string) bool {
	return cond == "always()" || cond == "${{ always() }}"
}

// ciUnionJob returns job id of wf. It fails the test when wf has no such
// job, for example when a needs: entry names a job that does not exist.
func ciUnionJob(t *testing.T, wf mqWorkflow, id string) mqJob {
	t.Helper()
	job, ok := wf.Jobs[id]
	if !ok {
		t.Fatalf("job %s does not exist", id)
	}
	return job
}

// requiredProducerSkip returns what can skip the producer job id while its
// workflow runs, or "" when nothing can. GitHub reports a job that a
// condition skips as Success, so a required check whose producer is skipped
// passes without its gate running. A skipped matrix producer posts one check
// under its unexpanded name instead, which leaves its legs Pending. Two
// rules apply:
//
//   - The producer's own `if` must be empty, always() or ${{ always() }}.
//     TestMergeQueueRequiredChecksRunOnMergeGroup holds the classic required
//     checks to the same rule. Any other condition can be false on some
//     pull request or merge group. A condition that reads needs.* depends
//     on a run-time value, which this static test cannot see.
//   - A producer with no `if` gets GitHub's default, success(), so it runs
//     only when every job it needs has run and succeeded. Every job in its
//     needs closure must therefore have no `if` either. An always() job
//     runs whatever its own needs did, so the walk stops there. A producer
//     whose own `if` is always() is not walked, because it judges its needs'
//     results itself: ci.yml's check and ci-required accept a skip only from
//     the jobs on their allow_skipped list, and bazel.yml's gate checks the
//     result of every job it needs.
//
// A needed job that runs and fails also skips a producer with no `if`. That
// is a run-time result, not a condition, so this test cannot see it.
func requiredProducerSkip(t *testing.T, wf mqWorkflow, id string) string {
	t.Helper()
	producer := ciUnionJob(t, wf, id)
	switch {
	case isAlwaysIf(producer.If):
		return ""
	case producer.If != "":
		return fmt.Sprintf("has if %q", producer.If)
	}
	seen := map[string]bool{id: true}
	var walk func(job mqJob) string
	walk = func(job mqJob) string {
		for _, need := range job.needs(t) {
			if seen[need] {
				continue
			}
			seen[need] = true
			needed := ciUnionJob(t, wf, need)
			switch {
			case isAlwaysIf(needed.If):
				continue
			case needed.If != "":
				return fmt.Sprintf("has no if, so it is skipped whenever job %s is, and job %s has if %q", need, need, needed.If)
			}
			if why := walk(needed); why != "" {
				return why
			}
		}
		return ""
	}
	return walk(producer)
}

// TestPRRequiredChecksAllReportOnEveryRelevantEvent: exactly one job of
// ciUnionRequiredWorkflows produces each context of ciUnionRequiredChecks,
// and it is the job that ciUnionRequiredProducers names. Its workflow starts
// for every pull request into main and every merge group
// (requiredTriggerGap). A context that fails here would stay Pending on a
// real pull request or merge group and block the merge.
func TestPRRequiredChecksAllReportOnEveryRelevantEvent(t *testing.T) {
	workflows := readCIUnionWorkflows(t)
	producers, duplicates := requiredCheckProducers(t, workflows, ciUnionRequiredChecks)
	for _, duplicate := range duplicates {
		t.Error(duplicate)
	}
	for _, name := range ciUnionRequiredChecks {
		p, ok := producers[name]
		if !ok {
			t.Errorf("required check %q is not posted on every run by any job of %v, so it can stay Pending; jobCheckNames lists the jobs that are sure to post a check", name, ciUnionRequiredWorkflows)
			continue
		}
		if want, ok := ciUnionRequiredProducers[name]; ok && want != p.job {
			t.Errorf("required check %q is produced by %s job %s, but ciUnionRequiredProducers says %s; update the map", name, p.workflow, p.job, want)
		}
		for _, event := range ciUnionEvents {
			if gap := requiredTriggerGap(t, workflows[p.workflow], event); gap != "" {
				t.Errorf("required check %q: %s %s. A %s that does not start the workflow never gets the check, which stays Pending and blocks the merge", name, p.workflow, gap, event)
			}
		}
	}
}

// TestPRRequiredCheckProducersCannotBeSkipped: no condition can skip the job
// that produces a context of ciUnionRequiredChecks (requiredProducerSkip).
// GitHub reports a skipped job as Success, so a skipped producer's check
// would pass without its gate running: on a fork's pull request, in the
// merge queue, or on a change its path gate does not cover. A skipped
// matrix producer, such as codeql.yml's analyze, would instead leave its
// legs Pending and block the merge.
func TestPRRequiredCheckProducersCannotBeSkipped(t *testing.T) {
	workflows := readCIUnionWorkflows(t)
	producers, _ := requiredCheckProducers(t, workflows, ciUnionRequiredChecks)
	for _, name := range ciUnionRequiredChecks {
		p, ok := producers[name]
		if !ok {
			continue // TestPRRequiredChecksAllReportOnEveryRelevantEvent reports it.
		}
		if why := requiredProducerSkip(t, workflows[p.workflow], p.job); why != "" {
			t.Errorf("required check %q: %s job %s %s. A job that a condition skips reports Success, so the check could pass without its gate running; a skipped matrix job posts one check under its unexpanded name instead, so its legs would stay Pending and block the merge", name, p.workflow, p.job, why)
		}
	}
}

// --- proving the detectors bite. Synthetic fixtures stand in for the
// workflows, so these tests never depend on the checked-in YAML and never
// edit it. ---

// parseCIUnionFixture unmarshals literal YAML into out, which is a
// workflow's `on:` map or its `jobs:` map.
func parseCIUnionFixture(t *testing.T, src string, out any) {
	t.Helper()
	if err := yaml.Unmarshal([]byte(src), out); err != nil {
		t.Fatalf("parse fixture: %v\n%s", err, src)
	}
}

// TestRequiredTriggerGapCatchesEveryFilterThatSkipsARun proves that
// triggerGap flags each way a trigger can leave a pull request into main or
// a merge group without a run, and that it refuses to judge a branch pattern
// that uses GitHub's `?` or `+` operator rather than misread it. It also
// proves that the trigger shapes the required workflows use today pass.
func TestRequiredTriggerGapCatchesEveryFilterThatSkipsARun(t *testing.T) {
	cases := []struct {
		name      string
		on        string // a workflow's `on:` map
		event     string
		gap       bool
		unmodeled string // the operator that triggerGap's error must name
	}{
		{name: "no merge_group trigger", on: "{pull_request: {}}", event: "merge_group", gap: true},
		{name: "paths", on: "{pull_request: {paths: ['internal/**']}}", event: "pull_request", gap: true},
		{name: "paths-ignore", on: "{pull_request: {paths-ignore: ['docs/**']}}", event: "pull_request", gap: true},
		{name: "branches without main", on: "{pull_request: {branches: ['release/**']}}", event: "pull_request", gap: true},
		{name: "branches dropping main by negation", on: "{pull_request: {branches: ['**', '!main']}}", event: "pull_request", gap: true},
		{name: "branches-ignore matching main", on: "{pull_request: {branches-ignore: ['ma*']}}", event: "pull_request", gap: true},
		{name: "types without synchronize", on: "{pull_request: {types: [opened, reopened]}}", event: "pull_request", gap: true},
		{name: "merge_group types without checks_requested", on: "{merge_group: {types: [destroyed]}}", event: "merge_group", gap: true},

		// GitHub reads mai? as ma or mai, which leaves out main, and main+
		// as main, mainn and so on. path.Match reads both the other way.
		{name: "branches with GitHub's ? operator", on: "{pull_request: {branches: ['mai?']}}", event: "pull_request", unmodeled: "?"},
		{name: "branches-ignore with GitHub's + operator", on: "{pull_request: {branches-ignore: ['main+']}}", event: "pull_request", unmodeled: "+"},

		{name: "bare key", on: "merge_group:\n", event: "merge_group"},
		{name: "branches-ignore with escaped ? and +", on: `{pull_request: {branches-ignore: ['mai\?', 'main\+']}}`, event: "pull_request"},
		{name: "empty map", on: "{pull_request: {}}", event: "pull_request"},
		{name: "types as bazel.yml and ci.yml list them", on: "{pull_request: {types: [opened, synchronize, reopened, ready_for_review]}}", event: "pull_request"},
		{name: "branches and types as codeql.yml lists them", on: "{pull_request: {branches: [main, 'hotfix/**', 'release/**'], types: [opened, reopened, synchronize, ready_for_review]}}", event: "pull_request"},
		{name: "branches wildcard", on: "{pull_request: {branches: ['**']}}", event: "pull_request"},
		{name: "branches-ignore other branches", on: "{pull_request: {branches-ignore: ['release/**']}}", event: "pull_request"},
		{name: "merge_group checks_requested", on: "{merge_group: {types: [checks_requested]}}", event: "merge_group"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wf mqWorkflow
			parseCIUnionFixture(t, tc.on, &wf.On)
			gap, err := triggerGap(wf, tc.event)
			switch {
			case tc.unmodeled != "":
				if want := "GitHub's " + tc.unmodeled + " operator"; err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("triggerGap(%s) = %q, %v; want an error naming %s", tc.event, gap, err, want)
				}
			case err != nil:
				t.Errorf("triggerGap(%s): %v", tc.event, err)
			case (gap != "") != tc.gap:
				t.Errorf("triggerGap(%s) = %q; want a gap reported: %v", tc.event, gap, tc.gap)
			}
		})
	}
}

// TestRequiredCheckProducersMissARunTimeMatrixLeg proves that a required
// check named after a leg of a run-time matrix, as #9114's "bazel /
// split-strict" was, has no producer. Nor has a check that GitHub posts
// under another name than the one the job carries (jobCheckNames): a
// matrix job with a literal name or none, a matrix with keys besides its
// include list, and a call to a reusable workflow. It also proves that each
// leg of a literal include list and the id of an unnamed job count as
// producers, and that a check two jobs post is reported.
func TestRequiredCheckProducersMissARunTimeMatrixLeg(t *testing.T) {
	var wf mqWorkflow
	parseCIUnionFixture(t, `
lane:
  name: bazel / ${{ matrix.lane }}
  strategy:
    matrix:
      include: ${{ fromJSON(needs.rbe.outputs.lanes) }}
probe:
  name: Probe (${{ matrix.language }})
  strategy:
    matrix:
      include: ${{ fromJSON(needs.plan.outputs.languages) }}
analyze:
  name: Analyze (${{ matrix.language }})
  strategy:
    matrix:
      include:
        - language: go
        - language: python
sync-check: {}
check-a:
  name: Check
check-b:
  name: Check
store:
  name: storeclass gate
  strategy:
    matrix:
      store: [sqlite, dolt]
unit:
  strategy:
    matrix:
      go: ['1.25', '1.26']
reusable:
  name: reusable gate
  uses: ./.github/workflows/gate.yml
lint:
  name: Lint (${{ matrix.language }})
  strategy:
    matrix:
      os: [linux, macos]
      include:
        - language: go
        - language: python
`, &wf.Jobs)
	unposted := []struct{ name, why string }{
		{"bazel / split-strict", "a leg that a run's matrix leaves out posts nothing"},
		{"Probe (go)", "its legs come from a list computed at run time"},
		{"storeclass gate", `GitHub appends each leg's values to the name, as in "storeclass gate (sqlite)"`},
		{"unit", `GitHub appends each leg's values to the id, as in "unit (1.25)"`},
		{"reusable gate", `the caller posts the called workflow's checks, as "reusable gate / <called job>"`},
		{"Lint (go)", "each include entry is added to both os legs and python overwrites go, so both legs are Lint (python)"},
	}
	required := []string{"Analyze (go)", "Analyze (python)", "sync-check", "Check"}
	for _, u := range unposted {
		required = append(required, u.name)
	}
	producers, duplicates := requiredCheckProducers(t, map[string]mqWorkflow{"fixture.yml": wf}, required)
	for _, u := range unposted {
		if p, ok := producers[u.name]; ok {
			t.Errorf("%q is produced by job %s, but %s; it must have no producer", u.name, p.job, u.why)
		}
	}
	for name, want := range map[string]string{"Analyze (go)": "analyze", "Analyze (python)": "analyze", "sync-check": "sync-check", "Check": "check-a"} {
		if got := producers[name].job; got != want {
			t.Errorf("producer of %q = %q, want %q", name, got, want)
		}
	}
	if len(duplicates) != 1 || !strings.Contains(duplicates[0], `"Check"`) {
		t.Errorf("duplicates = %q, want one report: Check from both check-a and check-b", duplicates)
	}
}

// TestRequiredProducerSkipCatchesConditionalProducers proves that
// requiredProducerSkip flags every condition that can skip a producer: its
// own `if`, and the `if` of a job that a producer with no `if` needs,
// directly or not. It also proves that producers which run whenever their
// workflow does pass. In every fixture the producer is the job "gate".
func TestRequiredProducerSkipCatchesConditionalProducers(t *testing.T) {
	cases := []struct {
		name string
		jobs string // a workflow's `jobs:` map
		skip bool
	}{
		{
			// Every queue entry would pass the check without the gate.
			name: "own if excludes merge groups",
			jobs: `
gate:
  if: ${{ github.event_name != 'merge_group' }}
`,
			skip: true,
		},
		{
			// A needs.* term beside a fork exclusion does not hide it.
			name: "own if excludes forks beside a needs result",
			jobs: `
decide: {}
gate:
  needs: decide
  if: ${{ needs.decide.result == 'success' && github.event.pull_request.head.repo.fork != true }}
`,
			skip: true,
		},
		{
			name: "own if is a path gate",
			jobs: `
changes: {}
gate:
  needs: changes
  if: needs.changes.outputs.packs == 'true'
`,
			skip: true,
		},
		{
			name: "needed decision job excludes forks",
			jobs: `
decide:
  if: ${{ github.event.pull_request.head.repo.fork != true }}
gate:
  needs: decide
`,
			skip: true,
		},
		{
			name: "condition two needs away",
			jobs: `
policy:
  if: github.event_name != 'merge_group'
decide:
  needs: policy
gate:
  needs: [decide]
`,
			skip: true,
		},
		{
			name: "no if, needing jobs with no if",
			jobs: `
decide: {}
gate:
  needs: decide
`,
		},
		{
			// ci.yml's check and ci-required: the fan-in runs and judges
			// the skipped job against its allow-skipped list.
			name: "always() fan-in over a path-gated job",
			jobs: `
changes: {}
pack-gate:
  needs: changes
  if: needs.changes.outputs.packs == 'true'
gate:
  needs: [changes, pack-gate]
  if: ${{ always() }}
`,
		},
		{
			name: "no if, behind an always() job over a conditional one",
			jobs: `
lane:
  if: github.event_name == 'push'
summary:
  needs: lane
  if: always()
gate:
  needs: summary
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wf mqWorkflow
			parseCIUnionFixture(t, tc.jobs, &wf.Jobs)
			why := requiredProducerSkip(t, wf, "gate")
			if (why != "") != tc.skip {
				t.Errorf("requiredProducerSkip(gate) = %q; want a skip reported: %v", why, tc.skip)
			}
		})
	}
}
