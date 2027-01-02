package scripts_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const kindSmokeWorkflowFile = "k8s-kind-smoke.yml"

type kindSmokeWorkflow struct {
	Name        string                  `yaml:"name"`
	On          map[string]yaml.Node    `yaml:"on"`
	Permissions map[string]string       `yaml:"permissions"`
	Concurrency map[string]string       `yaml:"concurrency"`
	Env         map[string]string       `yaml:"env"`
	Jobs        map[string]kindSmokeJob `yaml:"jobs"`
}

type kindSmokeJob struct {
	Name            string              `yaml:"name"`
	If              string              `yaml:"if"`
	Uses            string              `yaml:"uses"`
	Needs           ciCriticalPathNeeds `yaml:"needs"`
	RunsOn          string              `yaml:"runs-on"`
	Timeout         int                 `yaml:"timeout-minutes"`
	ContinueOnError bool                `yaml:"continue-on-error"`
	Permissions     map[string]string   `yaml:"permissions"`
	Outputs         map[string]string   `yaml:"outputs"`
	Env             map[string]string   `yaml:"env"`
	Strategy        yaml.Node           `yaml:"strategy"`
	Steps           []kindSmokeStep     `yaml:"steps"`
}

type kindSmokeStep struct {
	ciCriticalPathStep `yaml:",inline"`
	Timeout            int `yaml:"timeout-minutes"`
}

func readKindSmokeWorkflow(t *testing.T) kindSmokeWorkflow {
	t.Helper()
	var wf kindSmokeWorkflow
	if err := yaml.Unmarshal([]byte(readFile(t, repoRoot(t), ".github/workflows/"+kindSmokeWorkflowFile)), &wf); err != nil {
		t.Fatal(err)
	}
	return wf
}

func TestKindSmokeWorkflowIdentityTriggersAndFailureInjection(t *testing.T) {
	wf := readKindSmokeWorkflow(t)
	if wf.Name != "Kubernetes kind smoke" {
		t.Fatalf("workflow identity = %q; investigator intake keys on Kubernetes kind smoke", wf.Name)
	}
	for id, name := range map[string]string{"route": "Route kind smoke", "smoke": "kind smoke (probe)", "summary": "kind smoke summary"} {
		if wf.Jobs[id].Name != name {
			t.Errorf("job %s must retain intake check name %q", id, name)
		}
	}
	if len(wf.Jobs) != 3 {
		t.Errorf("workflow has %d jobs, want the agreed route/smoke/summary graph", len(wf.Jobs))
	}
	if got := slices.Sorted(maps.Keys(wf.On)); !slices.Equal(got, []string{"pull_request", "schedule", "workflow_dispatch"}) {
		t.Errorf("triggers = %v; smoke must run for PR, daily and dispatch, outside the merge queue", got)
	}
	prNode := wf.On["pull_request"]
	var pr map[string]any
	if err := prNode.Decode(&pr); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"paths", "paths-ignore"} {
		if _, ok := pr[key]; ok {
			t.Error("PR path routing must happen in route so the summary can classify the allowed skip")
		}
	}
	var schedule []struct {
		Cron string `yaml:"cron"`
	}
	scheduleNode := wf.On["schedule"]
	if err := scheduleNode.Decode(&schedule); err != nil {
		t.Fatal(err)
	}
	if len(schedule) != 1 {
		t.Fatal("smoke must have one daily schedule")
	}
	fields := strings.Fields(schedule[0].Cron)
	if len(fields) != 5 || strings.Join(fields[2:], " ") != "* * *" {
		t.Fatalf("schedule %q is not daily", schedule[0].Cron)
	}
	for i, maximum := range []int{59, 23} {
		n, err := strconv.Atoi(fields[i])
		if err != nil || n < 0 || n > maximum {
			t.Errorf("schedule %q must select one valid minute/hour", schedule[0].Cron)
		}
	}
	var dispatch struct {
		Inputs map[string]struct {
			Type    string   `yaml:"type"`
			Default string   `yaml:"default"`
			Options []string `yaml:"options"`
		} `yaml:"inputs"`
	}
	dispatchNode := wf.On["workflow_dispatch"]
	if err := dispatchNode.Decode(&dispatch); err != nil {
		t.Fatal(err)
	}
	injection := dispatch.Inputs["inject_failure"]
	if injection.Type != "choice" || injection.Default != "none" || !slices.Equal(injection.Options, []string{"none", "smoke", "before-report"}) {
		t.Errorf("dispatch must expose only the agreed none/smoke/before-report failure seam: %+v", injection)
	}
}

func TestKindSmokeRoutingUsesChangedPathsAndAlwaysRunsDaily(t *testing.T) {
	wf := readKindSmokeWorkflow(t)
	for _, tc := range []struct {
		event string
		path  string
		want  bool
	}{
		{"pull_request", "internal/runtime/k8s/provider.go", true},
		{"pull_request", "cmd/gc/runtime_registry.go", true},
		{"pull_request", "internal/runtime/envsecret.go", true},
		{"pull_request", "internal/config/config.go", true},
		{"pull_request", "contrib/session-scripts/gc-session-k8s", true},
		{"pull_request", "contrib/k8s/Dockerfile.agent", true},
		{"pull_request", "contrib/k8s/kind/harness.sh", true},
		{"pull_request", ".github/workflows/k8s-kind-smoke.yml", true},
		{"pull_request", ".github/workflows/scripts/runner_policy.py", true},
		{"pull_request", ".github/scripts/install-bd-archive.sh", true},
		{"pull_request", ".github/scripts/install-dolt-archive.sh", true},
		{"pull_request", "deps.env", true},
		{"pull_request", "go.mod", true},
		{"pull_request", "go.sum", true},
		{"pull_request", "Makefile", true},
		{"pull_request", "README.md", false},
		{"pull_request", "docs/tutorials/first-city.md", false},
		{"pull_request", "internal/runtime/k8sx/unrelated.go", false},
		{"schedule", "", true},
		{"schedule", "README.md", true},
		{"workflow_dispatch", "", true},
	} {
		t.Run(tc.event+"/"+tc.path, func(t *testing.T) {
			ctx := kindSmokeContext(tc.event)
			if !kindSmokeIf(t, wf.Jobs["route"].If, ctx) {
				t.Fatal("route job is skipped for an event the smoke contract covers")
			}
			outputs := kindSmokeRouteOutputs(t, wf, ctx, tc.path)
			for key, value := range outputs {
				ctx["needs.route.outputs."+key] = value
			}
			if got := kindSmokeIf(t, wf.Jobs["smoke"].If, ctx); got != tc.want {
				t.Errorf("actual smoke selection = %t, want %t (route outputs %v)", got, tc.want, outputs)
			}
		})
	}
}

func TestKindSmokeRemainsAdvisoryAndFailureVisible(t *testing.T) {
	wf := readKindSmokeWorkflow(t)
	for id, job := range wf.Jobs {
		if job.ContinueOnError {
			t.Errorf("%s hides failure with continue-on-error", id)
		}
		for _, step := range job.Steps {
			if step.ContinueOnError && strings.Contains(step.Run, "contrib/k8s/kind/harness.sh") {
				t.Error("harness failure must remain a red workflow/job")
			}
		}
	}
	// Parse execution fields, excluding comments and descriptions. The new
	// workflow cannot be called from a required/release workflow or its DAG.
	files, err := filepath.Glob(filepath.Join(repoRoot(t), ".github/workflows/*.y*ml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if filepath.Base(file) == kindSmokeWorkflowFile {
			continue
		}
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var other struct {
			Jobs map[string]struct {
				Uses  string `yaml:"uses"`
				Steps []struct {
					Uses string `yaml:"uses"`
					Run  string `yaml:"run"`
				} `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal(body, &other); err != nil {
			t.Fatal(err)
		}
		for id, job := range other.Jobs {
			if strings.Contains(job.Uses, kindSmokeWorkflowFile) {
				t.Errorf("%s job %s makes the optional workflow a dependency", filepath.Base(file), id)
			}
			for _, step := range job.Steps {
				if strings.Contains(step.Uses+step.Run, kindSmokeWorkflowFile) {
					t.Errorf("%s job %s calls the optional workflow from another workflow", filepath.Base(file), id)
				}
			}
		}
	}
	gotNeeds := slices.Clone([]string(wf.Jobs["summary"].Needs))
	slices.Sort(gotNeeds)
	if !slices.Equal(gotNeeds, []string{"route", "smoke"}) {
		t.Errorf("summary needs = %v, want route and smoke for the D5 aggregate", gotNeeds)
	}
	if !strings.Contains(wf.Jobs["summary"].If, "always()") {
		t.Error("summary must evaluate failures and cancellations, not inherit success-only execution")
	}
}

func TestKindSmokeSummaryDistinguishesAllowedPRSkipFromMissingSmoke(t *testing.T) {
	wf := readKindSmokeWorkflow(t)
	for _, tc := range []struct {
		event, route, smoke string
		report              bool
		pass                bool
	}{
		{"pull_request", "true", "success", true, true},
		{"pull_request", "false", "skipped", false, true},
		{"pull_request", "true", "skipped", false, false},
		{"pull_request", "true", "failure", true, false},
		{"pull_request", "true", "cancelled", false, false}, //nolint:misspell // GitHub job result
		{"schedule", "", "success", true, true},
		{"schedule", "false", "skipped", false, false},
		{"schedule", "true", "failure", false, false},
		{"schedule", "true", "cancelled", false, false}, //nolint:misspell // GitHub job result
		{"schedule", "true", "", false, false},
		{"schedule", "true", "success", false, false},
		{"workflow_dispatch", "", "success", true, true},
		{"workflow_dispatch", "false", "skipped", false, false},
		{"workflow_dispatch", "true", "failure", false, false},
		{"workflow_dispatch", "true", "cancelled", false, false}, //nolint:misspell // GitHub job result
		{"workflow_dispatch", "true", "", false, false},
	} {
		t.Run(tc.event+"/route="+tc.route+"/smoke="+tc.smoke+"/report="+strconv.FormatBool(tc.report), func(t *testing.T) {
			dir := kindSmokeSandbox(t)
			ctx := kindSmokeContext(tc.event)
			ctx["runner.temp"], ctx["github.workspace"] = dir, dir
			ctx["needs.smoke.result"] = tc.smoke
			for name := range wf.Jobs["route"].Outputs {
				if !strings.HasPrefix(name, "runner_") {
					ctx["needs.route.outputs."+name] = tc.route
				}
			}
			env := map[string]string{
				"RUNNER_TEMP": dir, "GITHUB_WORKSPACE": dir, "GITHUB_EVENT_NAME": tc.event,
				"GITHUB_RUN_ID": "41", "GITHUB_RUN_ATTEMPT": "2", "GITHUB_SHA": strings.Repeat("a", 40),
				"GITHUB_REF": ghString(ctx["github.ref"]), "GITHUB_REPOSITORY": "gastownhall/gascity",
				"GITHUB_STEP_SUMMARY": filepath.Join(dir, "summary.md"), "GITHUB_OUTPUT": filepath.Join(dir, "output"),
				"PYTHONDONTWRITEBYTECODE": "1", "GITHUB_ENV": filepath.Join(dir, "github_env"),
			}
			maps.Copy(env, kindSmokeEnvironment(t, ctx, wf.Env, wf.Jobs["summary"].Env))
			maps.Copy(env, kindSmokeExported(t, wf.Jobs["summary"], ctx, dir, env))
			if tc.report {
				kindSmokeSeedDownloadedReport(t, wf, ctx, env, dir)
			}
			var ran, failed bool
			for _, step := range wf.Jobs["summary"].Steps {
				if step.Run == "" || !kindSmokeIf(t, step.If, ctx) {
					continue
				}
				ran = true
				stepEnv := maps.Clone(env)
				for key, value := range step.Env {
					stepEnv[key] = interpolateGHTyped(t, value, ctx)
				}
				_, err := runWorkflowStepScript(t, dir, interpolateGHTyped(t, step.Run, ctx), stepEnv)
				failed = failed || err != nil
			}
			if !ran {
				t.Fatal("summary has no executed disposition/report script")
			}
			if got := !failed; got != tc.pass {
				t.Errorf("actual summary pass = %t, want %t; schedule/dispatch cannot inherit the PR-only allowed skip", got, tc.pass)
			}
		})
	}
}

func kindSmokeSeedDownloadedReport(t *testing.T, wf kindSmokeWorkflow, ctx map[string]any, env map[string]string, dir string) {
	t.Helper()
	env = maps.Clone(env)
	report := kindReportRunFixture("probe")
	report["schema"] = "gascity.k8s-kind-smoke.report/v1"
	report["workarounds"] = map[string]any{
		"applied": []string{"alpha"}, "verified_needed": []string{}, "not_exercised": []string{}, "removed_with_proof": []string{},
		"counts": map[string]any{"applied": 1, "verified_needed": 0, "not_exercised": 0, "removed_with_proof": 0},
	}
	delete(report, "workaround_evidence")
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	roots := []string{dir}
	for _, step := range wf.Jobs["summary"].Steps {
		if strings.HasPrefix(step.Uses, "actions/download-artifact@") && step.With["path"] != "" {
			roots = append(roots, interpolateGHTyped(t, step.With["path"], ctx))
		}
		for key, value := range step.Env {
			env[key] = interpolateGHTyped(t, value, ctx)
		}
	}
	for key, value := range env {
		if strings.Contains(key, "REPORT") || key == "HARNESS_STATE" {
			roots = append(roots, value)
		}
	}
	for _, root := range roots {
		root = os.Expand(root, func(key string) string { return env[key] })
		if root == "" {
			continue
		}
		if !filepath.IsAbs(root) {
			root = filepath.Join(dir, root)
		}
		if rel, err := filepath.Rel(dir, root); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Fatalf("report artifact fixture path %q escapes the owned sandbox", root)
		}
		if !strings.HasSuffix(root, ".json") {
			root = filepath.Join(root, "report.json")
		}
		if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestKindSmokeBoundsConcurrencyAndArtifactRetention(t *testing.T) {
	wf := readKindSmokeWorkflow(t)
	totalCap := 0
	for id, job := range wf.Jobs {
		if job.Timeout <= 0 || job.Timeout > 60 {
			t.Errorf("%s timeout = %d, want an explicit 1-60 minute cap", id, job.Timeout)
		}
		totalCap += job.Timeout
		if job.Strategy.Kind != 0 {
			t.Errorf("%s unexpectedly expands the bounded smoke into a matrix", id)
		}
	}
	if totalCap > 60 {
		t.Errorf("serial route/smoke/summary caps total %d minutes, leaving no <=60 minute workflow bound", totalCap)
	}
	groups := map[string]bool{}
	for _, event := range []string{"pull_request", "schedule", "workflow_dispatch"} {
		ctx := kindSmokeContext(event)
		group := interpolateGHTyped(t, wf.Concurrency["group"], ctx)
		if !strings.HasPrefix(group, "k8s-kind-smoke-") || groups[group] {
			t.Errorf("concurrency group %q is not a distinct lane/event identity", group)
		}
		groups[group] = true
		if got := kindSmokeIf(t, wf.Concurrency["cancel-in-progress"], ctx); got != (event == "pull_request") {
			t.Errorf("cancel-in-progress on %s = %t; only superseded PR attempts are canceled", event, got)
		}
	}
	prContext := kindSmokeContext("pull_request")
	firstPRGroup := interpolateGHTyped(t, wf.Concurrency["group"], prContext)
	prContext["github.sha"] = strings.Repeat("b", 40)
	if interpolateGHTyped(t, wf.Concurrency["group"], prContext) != firstPRGroup {
		t.Error("a new commit on the same PR did not share the superseded-attempt cancellation group")
	}
	prContext["github.event.pull_request.number"] = "8"
	if interpolateGHTyped(t, wf.Concurrency["group"], prContext) == firstPRGroup {
		t.Error("different PRs share a cancellation group")
	}
	dispatchContext := kindSmokeContext("workflow_dispatch")
	firstDispatchGroup := interpolateGHTyped(t, wf.Concurrency["group"], dispatchContext)
	dispatchContext["github.ref"] = "refs/heads/another-ref"
	if interpolateGHTyped(t, wf.Concurrency["group"], dispatchContext) == firstDispatchGroup {
		t.Error("targeted dispatch replays on different refs share a group")
	}
	wantArtifact := map[string]string{"smoke": "kind-smoke-report-41-2", "summary": "kind-smoke-summary-report-41-2"}
	var uploads int
	for jobID, job := range wf.Jobs {
		for _, step := range job.Steps {
			if !strings.HasPrefix(step.Uses, "actions/upload-artifact@") {
				continue
			}
			uploads++
			if !strings.Contains(step.If, "always()") || step.With["retention-days"] != "14" {
				t.Error("diagnostic/report artifacts must be attempted after failure/cancellation and retained for 14 days")
			}
			name := interpolateGHTyped(t, step.With["name"], kindSmokeContext("pull_request"))
			if want, ok := wantArtifact[jobID]; !ok || name != want {
				t.Errorf("%s artifact identity = %q, want per-run/attempt %q", jobID, name, want)
			}
			for _, forbidden := range []string{"~", "$HOME", "kubeconfig", ".credentials"} {
				if strings.Contains(step.With["path"], forbidden) {
					t.Errorf("artifact selection %q includes unfiltered credential or run state", step.With["path"])
				}
			}
			ctx := kindSmokeContext("pull_request")
			ctx["runner.temp"], ctx["github.workspace"] = "/tmp/kind-workflow", "/tmp/kind-workspace"
			layers := kindSmokeEnvironment(t, ctx, wf.Env, job.Env)
			maps.Copy(layers, kindSmokeExported(t, job, ctx, t.TempDir(), layers))
			reportDir := ghString(ctx["env.HARNESS_REPORT_DIR"])
			if reportDir == "" {
				t.Error("workflow must bind its sanitized HARNESS_REPORT_DIR to artifact selection")
				continue
			}
			if !strings.HasPrefix(reportDir, "/tmp/kind-workflow/") {
				t.Errorf("HARNESS_REPORT_DIR = %q, want a path under runner.temp (a missing runner context renders empty)", reportDir)
			}
			for _, path := range strings.Split(interpolateGHTyped(t, step.With["path"], ctx), "\n") {
				path = strings.TrimSpace(path)
				if path == "" {
					continue
				}
				if index := strings.IndexAny(path, "*?["); index >= 0 {
					path = path[:index]
				}
				if !filepath.IsAbs(path) {
					path = filepath.Join("/tmp/kind-workspace", path)
				}
				if !filepath.IsAbs(reportDir) {
					reportDir = filepath.Join("/tmp/kind-workspace", reportDir)
				}
				rel, err := filepath.Rel(reportDir, path)
				if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					t.Errorf("artifact selection %q escapes the sanitized report directory %q", path, reportDir)
				}
			}
		}
	}
	if uploads == 0 {
		t.Error("no durable report/diagnostics upload is configured")
	}
}

func TestKindSmokeForkSafePinnedRunnerAndCredentialFreeProbe(t *testing.T) {
	wf := readKindSmokeWorkflow(t)
	if wf.Permissions["contents"] != "read" {
		t.Error("optional PR workflow must use read-only contents permission")
	}
	for key, value := range wf.Permissions {
		if value == "write" {
			t.Errorf("default probe unexpectedly needs write permission for %s", key)
		}
	}
	actionPin := regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[a-f0-9]{40}$`)
	var runnerPolicy, harness bool
	checkEnv := func(values map[string]string) {
		for key, value := range values {
			resolved := ""
			if key == "SMOKE_AGENT" {
				resolved = interpolateGHTyped(t, value, kindSmokeContext("pull_request"))
			}
			if strings.Contains(value, "secrets.") || (key == "SMOKE_AGENT" && resolved != "probe" && resolved != "") {
				t.Errorf("default/fork probe requires a privileged or model credential through %s", key)
			}
		}
	}
	checkEnv(wf.Env)
	for _, job := range wf.Jobs {
		checkEnv(job.Env)
		for permission, value := range job.Permissions {
			if value == "write" {
				t.Errorf("probe job escalates %s permission", permission)
			}
		}
		for _, step := range job.Steps {
			if step.Uses != "" && !strings.HasPrefix(step.Uses, "./") && !actionPin.MatchString(step.Uses) {
				t.Errorf("action %q lacks an immutable existing-policy pin", step.Uses)
			}
			runnerPolicy = runnerPolicy || strings.Contains(step.Run, ".github/workflows/scripts/runner_policy.py")
			harness = harness || strings.Contains(step.Run, "contrib/k8s/kind/harness.sh")
			checkEnv(step.Env)
			for key, value := range step.With {
				if strings.Contains(value, "secrets.") {
					t.Errorf("probe action needs a privileged repository secret through %s", key)
				}
			}
			if strings.Contains(step.Run, "go test ") {
				t.Error("workflow replaces authoritative Bazel evidence with go test")
			}
		}
	}
	if !runnerPolicy || !harness {
		t.Error("smoke must use the existing runner policy and the one canonical real-kind harness")
	}
	if !strings.Contains(wf.Jobs["smoke"].RunsOn, "needs.route.outputs.runner_") {
		t.Error("smoke runner must be selected by the shared runner policy")
	}
}

func kindSmokeContext(event string) map[string]any {
	return map[string]any{
		"github.event_name": event, "github.run_id": "41", "github.run_attempt": "2",
		"github.ref": "refs/heads/main", "github.sha": strings.Repeat("a", 40),
		"github.repository": "gastownhall/gascity", "github.event.pull_request.number": "7",
		"github.event.pull_request.head.repo.fork": true,
		"github.event.pull_request.user.login":     "ordinary-fork-contributor",
		"inputs.inject_failure":                    "none", "needs.route.result": "success",
	}
}

func kindSmokeIf(t *testing.T, expression string, ctx map[string]any) bool {
	t.Helper()
	if strings.TrimSpace(expression) == "" {
		return true
	}
	value, err := evalGHExprTyped(expression, ctx)
	if err != nil {
		t.Fatalf("evaluate actual kind workflow expression %q: %v", expression, err)
	}
	return ghTruthy(value)
}

func kindSmokeRouteOutputs(t *testing.T, wf kindSmokeWorkflow, ctx map[string]any, changed string) map[string]string {
	t.Helper()
	ctx = maps.Clone(ctx)
	dir := kindSmokeSandbox(t)
	ctx["runner.temp"], ctx["github.workspace"] = dir, dir
	jobEnv := kindSmokeEnvironment(t, ctx, wf.Env, wf.Jobs["route"].Env)
	for _, step := range wf.Jobs["route"].Steps {
		if !kindSmokeIf(t, step.If, ctx) {
			ctx["steps."+step.ID+".outcome"] = "skipped"
			continue
		}
		ctx["steps."+step.ID+".outcome"] = "success"
		if strings.HasPrefix(step.Uses, "dorny/paths-filter@") {
			filters := pathFilters(t, kindSmokeWorkflowFile+" route", step.With["filters"])
			for name, patterns := range filters {
				ctx["steps."+step.ID+".outputs."+name] = strconv.FormatBool(kindSmokePathMatch(t, changed, patterns))
			}
			continue
		}
		if strings.Contains(step.Run, "runner_policy.py") {
			// The shared policy's event/author behavior has its own owner.
			for _, size := range []string{"2vcpu", "8vcpu", "16vcpu", "32vcpu"} {
				ctx["steps."+step.ID+".outputs.runner_"+size] = "fixture-policy-" + size
			}
			ctx["steps."+step.ID+".outputs.use_blacksmith"] = "true"
			continue
		}
		if step.Run == "" {
			continue
		}
		output := filepath.Join(dir, "github_output")
		env := map[string]string{"GITHUB_OUTPUT": output, "GITHUB_EVENT_NAME": ghString(ctx["github.event_name"])}
		maps.Copy(env, jobEnv)
		for key, value := range step.Env {
			env[key] = interpolateGHTyped(t, value, ctx)
		}
		if log, err := runWorkflowStepScript(t, dir, interpolateGHTyped(t, step.Run, ctx), env); err != nil {
			t.Fatalf("actual route script: %v\n%s", err, log)
		}
		body, err := os.ReadFile(output)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatalf("route decision did not write GITHUB_OUTPUT: %v", err)
		}
		for _, line := range strings.Split(string(body), "\n") {
			if key, value, ok := strings.Cut(line, "="); ok {
				ctx["steps."+step.ID+".outputs."+key] = value
			}
		}
	}
	outputs := map[string]string{}
	for name, value := range wf.Jobs["route"].Outputs {
		outputs[name] = interpolateGHTyped(t, value, ctx)
	}
	return outputs
}

func kindSmokeEnvironment(t *testing.T, ctx map[string]any, layers ...map[string]string) map[string]string {
	t.Helper()
	env := map[string]string{}
	for _, layer := range layers {
		// Workflow- and job-level env are evaluated before any runner exists:
		// GitHub offers them no runner context, so an expression over one
		// renders empty there. Model that, instead of handing every layer the
		// step-level context.
		before := maps.Clone(ctx)
		maps.DeleteFunc(before, func(key string, _ any) bool { return strings.HasPrefix(key, "runner.") })
		for key, expression := range layer {
			value := interpolateGHTyped(t, expression, before)
			env[key], ctx["env."+key] = value, value
		}
	}
	return env
}

func kindSmokeSandbox(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, rel := range []string{".github/workflows/scripts", "contrib/k8s/kind"} {
		source := filepath.Join(repoRoot(t), rel)
		err := filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			local, err := filepath.Rel(repoRoot(t), path)
			if err != nil {
				return err
			}
			destination := filepath.Join(dir, local)
			if entry.IsDir() {
				return os.MkdirAll(destination, 0o755)
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return writeFixtureFile(destination, body, 0o755)
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	return dir
}

func kindSmokePathMatch(t *testing.T, changed string, patterns []string) bool {
	t.Helper()
	fixture, err := json.Marshal(map[string]any{"changed": changed, "patterns": patterns})
	if err != nil {
		t.Fatal(err)
	}
	// Use the repository's existing tested picomatch-compatible coverage
	// matcher; the feature policy comes from the workflow's actual YAML.
	log, err := runWorkflowStepScript(t, t.TempDir(), `python3 - <<'PY'
import json, os, sys
sys.path.insert(0, os.environ["POLICY_DIR"])
from ci_suite_coverage import paths_match
case = json.loads(os.environ["CASE"])
print(json.dumps(paths_match([case["changed"]] if case["changed"] else [], case["patterns"])))
PY
`, map[string]string{"PYTHONDONTWRITEBYTECODE": "1", "POLICY_DIR": filepath.Join(repoRoot(t), ".github/workflows/scripts"), "CASE": string(fixture)})
	if err != nil {
		t.Fatalf("existing path matcher: %v\n%s", err, log)
	}
	var matches bool
	if err := json.Unmarshal([]byte(log), &matches); err != nil {
		t.Fatal(fmt.Errorf("parse path match result: %w", err))
	}
	return matches
}

// kindSmokeExported runs a job's steps that append to GITHUB_ENV, in order and
// as Actions does (the file is read after each step), and returns the
// variables they export. Later steps see them in ctx as env.<NAME>.
func kindSmokeExported(t *testing.T, job kindSmokeJob, ctx map[string]any, dir string, base map[string]string) map[string]string {
	t.Helper()
	exported := map[string]string{}
	file := filepath.Join(dir, "github_env_export")
	for _, step := range job.Steps {
		if !strings.Contains(step.Run, "GITHUB_ENV") || !kindSmokeIf(t, step.If, ctx) {
			continue
		}
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		env := maps.Clone(base)
		maps.Copy(env, exported)
		env["GITHUB_ENV"] = file
		env["RUNNER_TEMP"] = ghString(ctx["runner.temp"])
		env["GITHUB_WORKSPACE"] = ghString(ctx["github.workspace"])
		for key, value := range step.Env {
			env[key] = interpolateGHTyped(t, value, ctx)
		}
		if log, err := runWorkflowStepScript(t, dir, interpolateGHTyped(t, step.Run, ctx), env); err != nil {
			t.Fatalf("step %q that exports to GITHUB_ENV failed: %v\n%s", step.Name, err, log)
		}
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(body), "\n") {
			if line == "" {
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok || strings.Contains(key, "<<") {
				t.Fatalf("step %q wrote %q to GITHUB_ENV; only NAME=value lines are modeled", step.Name, line)
			}
			exported[key], ctx["env."+key] = value, value
		}
	}
	return exported
}

// kindSmokeContextAvailability is the documented table of which contexts each
// workflow key may use (docs.github.com, "Contexts" > "Context availability").
// actionlint enforces the same table; no gate here runs actionlint, so this
// is the check that fails on a runner.temp in a workflow- or job-level env.
func kindSmokeContextAvailability(path []string) (map[string]bool, bool) {
	set := func(names ...string) map[string]bool {
		m := map[string]bool{}
		for _, name := range names {
			m[name] = true
		}
		return m
	}
	switch {
	case len(path) == 0 || path[0] == "on" || path[0] == "permissions" || path[0] == "defaults":
		return nil, false
	case path[0] == "name" || path[0] == "run-name":
		return set("github", "inputs", "vars"), true
	case path[0] == "concurrency":
		return set("github", "inputs", "vars"), true
	case path[0] == "env":
		return set("github", "secrets", "inputs", "vars"), true
	case path[0] != "jobs" || len(path) < 3:
		return nil, false
	}
	switch key := path[2]; key {
	case "if":
		return set("github", "needs", "vars", "inputs"), true
	case "env":
		return set("github", "needs", "strategy", "matrix", "vars", "secrets", "inputs"), true
	case "outputs":
		return set("github", "needs", "strategy", "matrix", "job", "runner", "env", "vars", "secrets", "steps", "inputs"), true
	case "steps":
		if len(path) < 5 {
			return nil, false
		}
		if path[4] == "if" {
			return set("github", "needs", "strategy", "matrix", "job", "runner", "env", "vars", "steps", "inputs"), true
		}
		return set("github", "needs", "strategy", "matrix", "job", "runner", "env", "vars", "secrets", "steps", "inputs"), true
	case "name", "runs-on", "timeout-minutes", "strategy", "continue-on-error", "concurrency", "uses", "with", "environment":
		return set("github", "needs", "strategy", "matrix", "vars", "inputs"), true
	}
	return nil, false
}

var (
	kindSmokeContextName = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.\-])(github|runner|env|vars|secrets|inputs|needs|strategy|matrix|job|steps)(?:[.\[]|$|[^A-Za-z0-9_\-])`)
	kindSmokeQuoted      = regexp.MustCompile(`'(?:[^']|'')*'`)
)

func TestKindSmokeWorkflowUsesOnlyContextsAvailableAtEachKey(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(readFile(t, repoRoot(t), ".github/workflows/"+kindSmokeWorkflowFile)), &doc); err != nil {
		t.Fatal(err)
	}
	var checked int
	var walk func(node *yaml.Node, path []string)
	walk = func(node *yaml.Node, path []string) {
		switch node.Kind {
		case yaml.DocumentNode:
			for _, child := range node.Content {
				walk(child, path)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				walk(node.Content[i+1], append(slices.Clone(path), node.Content[i].Value))
			}
		case yaml.SequenceNode:
			for i, child := range node.Content {
				walk(child, append(slices.Clone(path), strconv.Itoa(i)))
			}
		case yaml.ScalarNode:
			allowed, ok := kindSmokeContextAvailability(path)
			if !ok {
				return
			}
			var expressions []string
			for _, match := range ghInterpolation.FindAllStringSubmatch(node.Value, -1) {
				expressions = append(expressions, match[1])
			}
			if last := path[len(path)-1]; last == "if" && !strings.Contains(node.Value, "${{") {
				expressions = append(expressions, node.Value)
			}
			for _, expression := range expressions {
				checked++
				expression = kindSmokeQuoted.ReplaceAllString(expression, "''")
				for _, match := range kindSmokeContextName.FindAllStringSubmatch(expression, -1) {
					if !allowed[match[1]] {
						t.Errorf("%s uses the %q context; GitHub does not provide it at this key (actionlint: context %q is not allowed here). Export the value from a step through GITHUB_ENV instead", strings.Join(path, "."), match[1], match[1])
					}
				}
			}
		}
	}
	walk(&doc, nil)
	if checked == 0 {
		t.Fatal("no workflow expression was checked; the context walk is broken")
	}
}

// The report and state directories hold paths only the runner knows, so a step
// exports them before anything uses them. Neither may sit in the workspace,
// which is the docker build context.
func TestKindSmokeExportsRunnerPathsFromAStepBeforeTheyAreUsed(t *testing.T) {
	wf := readKindSmokeWorkflow(t)
	for jobID, want := range map[string][]string{"smoke": {"HARNESS_REPORT_DIR", "HARNESS_STATE"}, "summary": {"HARNESS_REPORT_DIR"}} {
		t.Run(jobID, func(t *testing.T) {
			job := wf.Jobs[jobID]
			ctx := kindSmokeContext("pull_request")
			ctx["runner.temp"], ctx["github.workspace"] = "/runner/_temp", "/runner/work/gascity"
			base := kindSmokeEnvironment(t, ctx, wf.Env, job.Env)
			exported := kindSmokeExported(t, job, ctx, t.TempDir(), base)
			for _, name := range want {
				value := exported[name]
				if value == "" {
					t.Errorf("%s: no step exports %s through GITHUB_ENV", jobID, name)
					continue
				}
				if !strings.HasPrefix(value, "/runner/_temp/") {
					t.Errorf("%s: %s = %q, want a path under RUNNER_TEMP", jobID, name, value)
				}
				if strings.HasPrefix(value, "/runner/work/gascity") {
					t.Errorf("%s: %s = %q is inside the workspace, the docker build context", jobID, name, value)
				}
			}
			if jobID == "smoke" {
				state, report := exported["HARNESS_STATE"], exported["HARNESS_REPORT_DIR"]
				if state != "" && report != "" && (strings.HasPrefix(state+"/", report+"/") || strings.HasPrefix(report+"/", state+"/")) {
					t.Errorf("HARNESS_STATE %q and HARNESS_REPORT_DIR %q nest; the uploaded report would carry the kubeconfig", state, report)
				}
			}
			exporter := slices.IndexFunc(job.Steps, func(step kindSmokeStep) bool { return strings.Contains(step.Run, "GITHUB_ENV") })
			if exporter < 0 {
				t.Fatalf("%s has no step that exports to GITHUB_ENV", jobID)
			}
			for i, step := range job.Steps {
				text := step.Run + strings.Join(slices.Collect(maps.Values(step.With)), "\n") + strings.Join(slices.Collect(maps.Values(step.Env)), "\n")
				if i < exporter && strings.Contains(text, "HARNESS_") {
					t.Errorf("%s step %d (%s) uses a HARNESS_ path before step %d exports it", jobID, i, step.Name, exporter)
				}
			}
		})
	}
}
