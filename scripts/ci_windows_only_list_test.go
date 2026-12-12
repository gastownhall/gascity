package scripts_test

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const windowsOnlyListPath = ".github/windows-lane/test-windows-only.txt"

// emptyListNotice matches a branch on an empty selection whose body appends a
// line to the raw log (Tee-Object -FilePath $log -Append), the same way the go
// test output reaches the job log and the artifact.
var emptyListNotice = regexp.MustCompile(`(?s)if\s*\(\s*\$selections\.Count\s+-eq\s+0\s*\)\s*\{[^}]*Tee-Object\s+-FilePath\s+\$log\s+-Append[^}]*\}`)

func windowsOnlyStepProblems(job ciCriticalPathJob) []string {
	var problems []string
	allowlist, selected, upload := -1, -1, -1
	rawPath := ""
	for i, step := range job.Steps {
		if step.Name == "Test the Windows allowlist" {
			allowlist = i
		}
		if strings.Contains(nativeWindowsScriptWithoutComments(step.Run), windowsOnlyListPath) {
			if selected >= 0 {
				problems = append(problems, "more than one Windows-only selection step")
			}
			selected = i
		}
		if strings.HasPrefix(step.Uses, "actions/upload-artifact@") {
			upload = i
			rawPath = strings.TrimSpace(step.With["path"])
		}
	}
	if selected < 0 {
		return append(problems, "missing Windows-only list step")
	}
	if allowlist < 0 || selected <= allowlist || upload <= selected {
		problems = append(problems, "Windows-only step must follow the allowlist and precede its raw-log upload")
	}
	step := job.Steps[selected]
	notCanceled := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(ghNotCancelled, "${{"), "}}"))
	if !strings.Contains(step.If, notCanceled) && !strings.Contains(step.If, "always()") {
		problems = append(problems, "Windows-only step must run after an earlier test failure")
	}
	if job.ContinueOnError || step.ContinueOnError {
		problems = append(problems, "Windows-only failures must fail the job")
	}
	command := nativeWindowsScriptWithoutComments(step.Run)
	selector := regexp.MustCompile(`\bselect\s+[^\r\n]*` + regexp.QuoteMeta(windowsOnlyListPath))
	verifier := regexp.MustCompile(`\bverify(?:\s|$)`)
	if !selector.MatchString(command) || !verifier.MatchString(command) {
		problems = append(problems, "step must run both the selector and the verifier")
	}
	// An empty list selects nothing, so the step has to say so itself, into the
	// raw log the upload retains: the selector prints nothing for it.
	if !emptyListNotice.MatchString(command) {
		problems = append(problems, "step must print an empty-list notice into the raw log")
	}
	invocations := nativeWindowsInvocations(ciCriticalPathJob{Steps: []ciCriticalPathStep{step}})
	if len(invocations) != 1 {
		return append(problems, "Windows-only step needs one native go test command inside its per-package loop")
	}
	inv := invocations[0]
	if inv.parseError != "" {
		problems = append(problems, inv.parseError)
	}
	verbose, err := strconv.ParseBool(inv.flags["v"])
	if err != nil || !verbose {
		problems = append(problems, "Windows-only go test needs -v")
	}
	for _, flag := range []string{"json", "short", "tags"} {
		if _, exists := inv.flags[flag]; exists {
			problems = append(problems, "Windows-only go test must not use -"+flag)
		}
	}
	if inv.flags["count"] != "1" || inv.flags["run"] == "" || len(inv.selectors) == 0 {
		problems = append(problems, "Windows-only go test needs -count=1, -run and its selected package")
	}
	file, _, err := nativeWindowsRawLog(inv)
	if err != nil || rawPath == "" || nativeWindowsLogIdentity(file) != nativeWindowsLogIdentity(rawPath) {
		problems = append(problems, fmt.Sprintf("Windows-only output must append to the uploaded raw log: file=%q upload=%q error=%v", file, rawPath, err))
	}
	return problems
}

func TestWindowsOnlyListStepRunsAfterTheAllowlistInTheSameJob(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "ci.yml")
	job, ok := wf.Jobs["windows-lane-test"]
	if !ok {
		t.Fatal("existing windows-lane-test job is missing")
	}
	if job.Name != "Windows lane / native tests" || job.If != "" ||
		job.RunsOn != "${{ needs.runner-policy.outputs.runner_windows }}" ||
		!slices.Equal(job.Needs, ciCriticalPathNeeds{"runner-policy"}) {
		t.Errorf("preserve existing native job name, condition, needs and runner: %+v", job)
	}
	// The shared workflow reader deliberately stays unchanged. Read the two
	// fields it does not expose through a narrow second YAML projection.
	var extra struct {
		Jobs map[string]struct {
			Timeout int `yaml:"timeout-minutes"`
			Steps   []struct {
				Run   string `yaml:"run"`
				Shell string `yaml:"shell"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, repoRoot(t), ".github/workflows/ci.yml")), &extra); err != nil {
		t.Fatal(err)
	}
	if extra.Jobs["windows-lane-test"].Timeout != 30 {
		t.Error("preserve native job's 30-minute timeout")
	}
	for _, step := range extra.Jobs["windows-lane-test"].Steps {
		if strings.Contains(step.Run, windowsOnlyListPath) && step.Shell != "pwsh" {
			t.Error("Windows-only step must use the native pwsh runner")
		}
	}
	for _, problem := range windowsOnlyStepProblems(job) {
		t.Error(problem)
	}
}

func windowsOnlyWorkflowFixture() ciCriticalPathJob {
	return ciCriticalPathJob{Steps: []ciCriticalPathStep{
		{Name: "Test the Windows allowlist"},
		{Name: "Test the Windows-only list", If: ghNotCancelled, Run: `$log = 'windows-native.log'
$selections = go run ./scripts/windows-only-tests select --list .github/windows-lane/test-windows-only.txt
if ($selections.Count -eq 0) {
  'windows-only-tests: the Windows-only list is empty; nothing to run' | Tee-Object -FilePath $log -Append
}
foreach ($selection in $selections) {
  go test -count=1 -v -run $regex $package 2>&1 | Tee-Object -FilePath $log -Append
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
  go run ./scripts/windows-only-tests verify --log $log
  if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}`},
		{Uses: "actions/upload-artifact@fixture", With: map[string]string{"path": "windows-native.log"}},
	}}
}

func TestWindowsOnlyWorkflowPolicyRejectsMutations(t *testing.T) {
	if problems := windowsOnlyStepProblems(windowsOnlyWorkflowFixture()); len(problems) != 0 {
		t.Fatalf("valid workflow rejected: %v", problems)
	}
	for _, tc := range []struct {
		name, reason string
		mutate       func(*ciCriticalPathJob)
	}{
		{"drop_verbose", "needs -v", func(j *ciCriticalPathJob) { j.Steps[1].Run = strings.Replace(j.Steps[1].Run, "-v ", "", 1) }},
		{"add_json", "must not use -json", func(j *ciCriticalPathJob) {
			j.Steps[1].Run = strings.Replace(j.Steps[1].Run, "go test ", "go test -json ", 1)
		}},
		{"add_short", "must not use -short", func(j *ciCriticalPathJob) {
			j.Steps[1].Run = strings.Replace(j.Steps[1].Run, "go test ", "go test -short ", 1)
		}},
		{"before_allowlist", "follow the allowlist", func(j *ciCriticalPathJob) { j.Steps[0], j.Steps[1] = j.Steps[1], j.Steps[0] }},
		{"skip_on_failure", "earlier test failure", func(j *ciCriticalPathJob) { j.Steps[1].If = "" }},
		{"wrong_log", "uploaded raw log", func(j *ciCriticalPathJob) { j.Steps[2].With["path"] = "unrelated.log" }},
		{"drop_empty_notice", "empty-list notice", func(j *ciCriticalPathJob) {
			j.Steps[1].Run = strings.Replace(j.Steps[1].Run, "Tee-Object -FilePath $log -Append\n}", "Out-Null\n}", 1)
		}},
		{"drop_notice_branch", "empty-list notice", func(j *ciCriticalPathJob) {
			j.Steps[1].Run = strings.Replace(j.Steps[1].Run, "$selections.Count -eq 0", "$selections.Count -eq 1", 1)
		}},
		{"drop_verifier", "selector and the verifier", func(j *ciCriticalPathJob) { j.Steps[1].Run = strings.ReplaceAll(j.Steps[1].Run, "verify", "omitted") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := windowsOnlyWorkflowFixture()
			tc.mutate(&job)
			problems := windowsOnlyStepProblems(job)
			if !strings.Contains(strings.Join(problems, "; "), tc.reason) {
				t.Fatalf("mutation survived: %s; problems=%v", tc.reason, problems)
			}
		})
	}
}
