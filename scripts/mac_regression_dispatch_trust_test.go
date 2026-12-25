package scripts_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Inventory raw YAML so a consumer in a step, service, or newly added job
// cannot escape the test's job-level admission checks. Secret expressions
// are inspected as text; none is evaluated or supplied to a child process.
func macCredentialJobs(t *testing.T) []string {
	t.Helper()
	var nodes map[string]yaml.Node
	if err := yaml.Unmarshal([]byte(readFile(t, repoRoot(t), ".github/workflows/mac-regression.yml")), &nodes); err != nil {
		t.Fatal(err)
	}
	usesKey := func(node yaml.Node) bool {
		body, err := yaml.Marshal(node)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(body), "OLLAMA_API_KEY") || strings.Contains(string(body), "ANTHROPIC_AUTH_TOKEN")
	}
	for key, node := range nodes {
		if key != "jobs" && usesKey(node) {
			t.Errorf("credential consumer at workflow scope %s resolves outside the job trust boundary", key)
		}
	}
	var jobs map[string]yaml.Node
	node := nodes["jobs"]
	if err := node.Decode(&jobs); err != nil {
		t.Fatal(err)
	}
	var consumers []string
	for name, job := range jobs {
		if usesKey(job) {
			consumers = append(consumers, name)
		}
	}
	slices.Sort(consumers)
	want := []string{"mac-integration-bdstore", "mac-integration-packages", "mac-integration-rest", "mac-integration-review-formulas"}
	if !slices.Equal(consumers, want) {
		t.Fatalf("credential consumer inventory = %v, want %v; classify every consumer before extending dispatch coverage", consumers, want)
	}
	return consumers
}

// Supply both GitHub's inputs context and its event payload, then resolve
// the actual YAML bindings. Injecting guessed gate env names would miss a
// guard that reads a variable the workflow never binds to the dispatch.
func macManualContext(inputs map[string]string) map[string]any {
	ctx := map[string]any{
		"github.event_name":                      "workflow_dispatch",
		"github.repository":                      "gastownhall/gascity",
		"github.actor":                           "trusted-maintainer",
		"github.sha":                             strings.Repeat("a", 40),
		"github.ref":                             "refs/heads/main",
		"github.event.repository.full_name":      "gastownhall/gascity",
		"github.event.repository.default_branch": "main",
	}
	for key, value := range inputs {
		ctx["inputs."+key] = value
		ctx["github.event.inputs."+key] = value
	}
	return ctx
}

func macManualGate(t *testing.T, ctx map[string]any) (map[string]any, string, error) {
	t.Helper()
	step := macRegressionStep(t, "gate", "gate")
	env := map[string]string{
		"GITHUB_REPOSITORY": ghString(ctx["github.repository"]),
		"GITHUB_SHA":        ghString(ctx["github.sha"]),
		"GITHUB_REF":        ghString(ctx["github.ref"]),
		"GITHUB_ACTOR":      ghString(ctx["github.actor"]),
		"GITHUB_EVENT_NAME": ghString(ctx["github.event_name"]),
	}
	for key, value := range step.Env {
		// A workflow_dispatch payload has no pull_request labels. This is
		// the one contains()/wildcard expression the shared evaluator lacks.
		value = strings.ReplaceAll(value, "${{ contains(github.event.pull_request.labels.*.name, 'needs-mac') }}", "false")
		env[key] = interpolateGHTyped(t, value, ctx)
	}
	outputs, log, err := runMacGateScript(t, interpolateGHTyped(t, step.Run, ctx), env)
	ctx = maps.Clone(ctx)
	ctx["needs.gate.result"] = "success"
	if err != nil {
		ctx["needs.gate.result"] = "failure"
	}
	for key, value := range outputs {
		ctx["steps.gate.outputs."+key] = value
	}
	for key, value := range readCriticalPathWorkflow(t, "mac-regression.yml").Jobs["gate"].Outputs {
		ctx["needs.gate.outputs."+key] = interpolateGHTyped(t, value, ctx)
	}
	return ctx, log, err
}

func macManualJobSelected(t *testing.T, job ciCriticalPathJob, ctx map[string]any, gateFailed bool) bool {
	t.Helper()
	condition := job.If
	if gateFailed && slices.Contains(job.Needs, "gate") {
		// GitHub inserts success() unless the condition contains a status
		// function. An explicit status override must not hide a leak.
		hasStatus := false
		for _, status := range []string{"success()", "failure()", "always()", "cancelled()"} { //nolint:misspell // GitHub Actions spelling
			hasStatus = hasStatus || strings.Contains(condition, status)
		}
		if !hasStatus {
			return false
		}
		condition = strings.NewReplacer("success()", "false", "failure()", "true").Replace(condition)
	}
	if strings.TrimSpace(condition) == "" {
		return true
	}
	value, err := evalGHExprTyped(condition, ctx)
	if err != nil {
		t.Fatalf("evaluate actual Mac job condition %q: %v", condition, err)
	}
	return ghTruthy(value)
}

func TestMacRegressionManualDispatchTrustBoundary(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "mac-regression.yml")
	consumers := macCredentialJobs(t)
	const ownRepo, forkRepo = "gastownhall/gascity", "contributor/gascity"
	ownSHA, forkSHA := strings.Repeat("b", 40), strings.Repeat("c", 40)
	cases := []struct {
		name            string
		inputs          map[string]string
		repository, ref string
		trusted         bool
	}{
		{name: "omitted source defaults to workflow commit", trusted: true},
		{name: "explicit own branch", inputs: map[string]string{"head_repo": ownRepo, "head_sha": ownSHA, "head_ref": "fix/own"}, repository: ownRepo, ref: ownSHA, trusted: true},
		{name: "own label dispatch with PR metadata", inputs: map[string]string{"head_repo": ownRepo, "head_sha": ownSHA, "head_ref": "fix/own", "pr_number": "71"}, repository: ownRepo, ref: ownSHA, trusted: true},
		{name: "unused ref and PR metadata do not change checkout", inputs: map[string]string{"head_ref": "fix/own", "pr_number": "71"}, trusted: true},
		{name: "fork head repository SHA and ref", inputs: map[string]string{"head_repo": forkRepo, "head_sha": forkSHA, "head_ref": "fix/fork"}, repository: forkRepo, ref: forkSHA},
		{name: "fork repository with default ref", inputs: map[string]string{"head_repo": forkRepo}, repository: forkRepo},
		{name: "fork label dispatch with PR metadata", inputs: map[string]string{"head_repo": forkRepo, "head_sha": forkSHA, "head_ref": "fix/fork", "pr_number": "71"}, repository: forkRepo, ref: forkSHA},
		{name: "fork repo contradicts own-looking ref", inputs: map[string]string{"head_repo": forkRepo, "head_sha": ownSHA, "head_ref": "main"}, repository: forkRepo, ref: ownSHA},
		{name: "own repo cannot vouch for PR head ref", inputs: map[string]string{"head_repo": ownRepo, "head_sha": "refs/pull/71/head", "head_ref": "main", "pr_number": "71"}, repository: ownRepo, ref: "refs/pull/71/head"},
		{name: "default repo cannot vouch for PR merge ref", inputs: map[string]string{"head_sha": "refs/pull/71/merge"}, ref: "refs/pull/71/merge"},
	}
	for _, suite := range []string{"full", "needs-mac"} {
		for _, tc := range cases {
			t.Run(suite+"/"+tc.name, func(t *testing.T) {
				inputs := map[string]string{"suite": suite}
				maps.Copy(inputs, tc.inputs)
				ctx, gateLog, gateErr := macManualGate(t, macManualContext(inputs))
				repository, ref := tc.repository, tc.ref
				if repository == "" {
					repository = ownRepo
				}
				if ref == "" {
					ref = strings.Repeat("a", 40)
				}
				for _, name := range consumers {
					job := wf.Jobs[name]
					if !slices.Contains(job.Needs, "gate") {
						t.Errorf("%s must depend on the trust gate before its credential environment resolves", name)
					}
					checkout := false
					for _, step := range job.Steps {
						if !strings.HasPrefix(step.Uses, "actions/checkout@") {
							continue
						}
						checkout = true
						if got := interpolateGHTyped(t, step.With["repository"], ctx); got != repository {
							t.Errorf("%s actual checkout repository = %q, want %q", name, got, repository)
						}
						if got := interpolateGHTyped(t, step.With["ref"], ctx); got != ref {
							t.Errorf("%s actual checkout ref = %q, want %q", name, got, ref)
						}
					}
					if !checkout {
						t.Fatalf("%s has no checkout to exercise", name)
					}
					selected := macManualJobSelected(t, job, ctx, gateErr != nil)
					want := tc.trusted && (suite == "full" || name != "mac-integration-review-formulas")
					if selected != want {
						t.Errorf("%s job admission = %v, want %v for %s@%s; a step-only guard cannot protect job credentials", name, selected, want, repository, ref)
					}
				}
				// Model success for every admitted tier. Only the real gate and
				// job conditions may prevent a refused full run reporting green.
				for name, job := range wf.Jobs {
					if name == "gate" || name == "mac-regression-summary" {
						continue
					}
					ctx["needs."+name+".result"] = "skipped"
					if macManualJobSelected(t, job, ctx, gateErr != nil) {
						ctx["needs."+name+".result"] = "success"
					}
				}
				env := map[string]string{}
				for key, value := range macRegressionStep(t, "mac-regression-summary", "Summarize").Env {
					env[key] = interpolateGHTyped(t, value, ctx)
				}
				passed, summary := runMacSummary(t, env)
				if tc.trusted {
					if gateErr != nil || !passed || env["RUN_FULL"] != "true" || env["RUN_SMOKE"] != "true" {
						t.Errorf("own-repository dispatch changed: gate=%v outputs=%v summary=%t: %s %s", gateErr, env, passed, gateLog, summary)
					}
					return
				}
				if passed && (env["RUN_FULL"] == "true" || env["RUN_REVIEW_FORMULAS"] == "true") {
					t.Errorf("untrusted source %s@%s reports an ordinary successful full run: %s", repository, ref, summary)
				}
				explanation := strings.ToLower(gateLog + " " + env["REASON"] + " " + summary)
				if !slices.ContainsFunc([]string{"fork", "untrusted", "refus", "source", "reject", "denied", "refs/pull"}, func(word string) bool { return strings.Contains(explanation, word) }) {
					t.Errorf("refusal must identify the source trust problem; got %q", explanation)
				}
			})
		}
	}
}
