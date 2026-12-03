package scripts_test

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const nativeWindowsEvidenceReason = "ga-1gujgibq: Windows-only owned tests need named text results and genuine retained logs at the PR head"

var nativeWindowsEvidenceJobs = []string{"windows-lane-test", "credential-provider-windows"}

func TestWindowsNativeJobsPrintPerTestResults(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "ci.yml")
	goFlags := nativeWindowsAuthoredGoFlags(t)
	for _, name := range nativeWindowsEvidenceJobs {
		t.Run(name, func(t *testing.T) {
			for _, problem := range nativeWindowsInvocationProblems(name, wf.Jobs[name], goFlags[name]) {
				t.Errorf("%s: %s", nativeWindowsEvidenceReason, problem)
			}
		})
	}
}

// The existing step parser stays unchanged. This small projection reads only
// the two environment scopes its current type does not expose.
func nativeWindowsAuthoredGoFlags(t *testing.T) map[string]string {
	t.Helper()
	var scopes struct {
		Env  map[string]string `yaml:"env"`
		Jobs map[string]struct {
			Env map[string]string `yaml:"env"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, repoRoot(t), ".github/workflows/ci.yml")), &scopes); err != nil {
		t.Fatalf("read native GOFLAGS scopes: %v", err)
	}
	flags := map[string]string{}
	for _, name := range nativeWindowsEvidenceJobs {
		flags[name] = scopes.Env["GOFLAGS"]
		if value, ok := scopes.Jobs[name].Env["GOFLAGS"]; ok {
			flags[name] = value
		}
	}
	return flags
}

func TestWindowsNativeJobsRetainTheRawLogByHeadSHA(t *testing.T) {
	wf := readCriticalPathWorkflow(t, "ci.yml")
	for _, problem := range nativeWindowsArtifactNameProblems(wf) {
		t.Errorf("%s: %s", nativeWindowsEvidenceReason, problem)
	}
	// Derive the reviewed action version from its existing owner, not a second
	// independently maintained SHA in this test.
	pins := map[string]bool{}
	for _, job := range readMultiLaneWorkflow(t).Jobs {
		for _, step := range job.Steps {
			if strings.HasPrefix(step.Uses, "actions/upload-artifact@") {
				pins[step.Uses] = true
			}
		}
	}
	if len(pins) == 0 {
		t.Fatal("bazel.yml has no upload-artifact pin to reuse")
	}
	for _, name := range nativeWindowsEvidenceJobs {
		t.Run(name, func(t *testing.T) {
			for _, problem := range nativeWindowsLogProblems(name, wf.Jobs[name], pins) {
				t.Errorf("%s: %s", nativeWindowsEvidenceReason, problem)
			}
		})
	}
}

func nativeWindowsArtifactNameProblems(wf ciCriticalPathWorkflow) []string {
	var problems []string
	names := map[string]bool{}
	for _, job := range nativeWindowsEvidenceJobs {
		for _, step := range wf.Jobs[job].Steps {
			if !strings.HasPrefix(step.Uses, "actions/upload-artifact@") {
				continue
			}
			name := strings.ToLower(strings.ReplaceAll(step.With["name"], "${{ github.job }}", job))
			if names[name] {
				problems = append(problems, "native jobs/steps must use distinct resolved artifact names")
			}
			names[name] = true
		}
	}
	return problems
}

// These are deliberately static workflow wiring checks, not a PowerShell
// interpreter. Real green Windows artifacts and an owned failing draft run
// remain mandatory proof of complete output and process-exit propagation.
type nativeWindowsInvocation struct {
	step       int
	capture    string
	prefix     string
	suffix     string
	flags      map[string]string
	selectors  []string
	parseError string
}

func nativeWindowsInvocations(job ciCriticalPathJob) []nativeWindowsInvocation {
	command := regexp.MustCompile(`(?m)^[\t ]*(?:&[\t ]+)?go[\t ]+test[\t ]+([^\r\n]*)`)
	words := regexp.MustCompile(`@\(Get-Content\s+[^)]+\)|"[^"]*"|'[^']*'|[^\s]+`)
	var invocations []nativeWindowsInvocation
	for i, step := range job.Steps {
		run := nativeWindowsScriptWithoutComments(step.Run)
		run = strings.ReplaceAll(strings.ReplaceAll(run, "`\r\n", " "), "`\n", " ")
		for _, loc := range command.FindAllStringSubmatchIndex(run, -1) {
			inv := nativeWindowsInvocation{step: i, prefix: run[:loc[0]], suffix: run[loc[1]:], flags: map[string]string{}}
			if strings.Contains(step.Run, "<#") || strings.Contains(step.Run, "#>") || strings.Contains(step.Run, "@\"") || strings.Contains(step.Run, "@'") {
				inv.parseError = "block comments and here-strings need explicit native-script review"
			}
			args := words.FindAllString(run[loc[2]:loc[3]], -1)
			for j := 0; j < len(args); j++ {
				arg := args[j]
				if arg == "|" || strings.ContainsAny(arg, "><;") {
					inv.capture = strings.Join(args[j:], " ")
					break // shell capture follows the actual go-test arguments
				}
				if !strings.HasPrefix(arg, "-") {
					inv.selectors = append(inv.selectors, arg)
					continue
				}
				key, value, assigned := strings.Cut(strings.TrimLeft(arg, "-"), "=")
				key = strings.TrimPrefix(key, "test.")
				switch key {
				case "v", "json", "short":
					if !assigned {
						value = "true"
					}
				case "count", "run", "tags", "timeout":
					if !assigned && j+1 < len(args) {
						j++
						value = args[j]
					}
				default:
					inv.parseError = "unreviewed native test flag " + arg
				}
				inv.flags[key] = strings.Trim(value, "\"'")
			}
			invocations = append(invocations, inv)
		}
	}
	return invocations
}

// nativeWindowsAllowlistInvocations is nativeWindowsInvocations without the
// transitional Windows-only step (ga-4cdgrbt6). That step is a second, filtered
// go test that appends to the allowlist's raw log, so the one-invocation,
// unfiltered and own-file rules here do not describe it; windowsOnlyStepProblems
// owns its checks.
func nativeWindowsAllowlistInvocations(job ciCriticalPathJob) []nativeWindowsInvocation {
	var kept []nativeWindowsInvocation
	for _, inv := range nativeWindowsInvocations(job) {
		if !strings.Contains(nativeWindowsScriptWithoutComments(job.Steps[inv.step].Run), windowsOnlyListPath) {
			kept = append(kept, inv)
		}
	}
	return kept
}

func nativeWindowsInvocationProblems(name string, job ciCriticalPathJob, authoredGoFlags string) []string {
	var problems []string
	wantIf := ""
	if name == "credential-provider-windows" {
		wantIf = "needs.changes.outputs.credential_provider == 'true'"
	}
	if job.If != wantIf {
		problems = append(problems, "preserve the existing native job condition")
	}
	invocations := nativeWindowsAllowlistInvocations(job)
	want := 1
	if name == "credential-provider-windows" {
		want = 2 // the existing unit and separately filtered integration commands
	}
	if len(invocations) != want {
		problems = append(problems, fmt.Sprintf("found %d direct go test invocations; preserve the existing %d", len(invocations), want))
	}
	kinds := map[string]bool{}
	for _, inv := range invocations {
		step := job.Steps[inv.step]
		goFlags := authoredGoFlags
		if value, ok := step.Env["GOFLAGS"]; ok {
			goFlags = value
		}
		if strings.TrimSpace(goFlags) != "" || regexp.MustCompile(`(?im)^\s*\$env:GOFLAGS\s*=`).MatchString(inv.prefix) {
			problems = append(problems, "preserve the empty authored GOFLAGS baseline; no hidden JSON, filters or tool overrides")
		}
		if job.ContinueOnError || step.ContinueOnError || step.If != "" {
			problems = append(problems, "native test execution must not be newly skipped or tolerate failure")
		}
		if inv.parseError != "" {
			problems = append(problems, inv.parseError)
		}
		verbose, err := strconv.ParseBool(inv.flags["v"])
		if err != nil || !verbose {
			problems = append(problems, fmt.Sprintf("step %q needs effective -v=true text output", step.Name))
		}
		if _, exists := inv.flags["json"]; exists {
			problems = append(problems, "-json cannot supply the text by-name evidence")
		}
		if inv.flags["count"] != "1" {
			problems = append(problems, "native execution must retain -count=1")
		}
		if _, exists := inv.flags["short"]; exists {
			problems = append(problems, "native execution must not add -short")
		}
		if name == "windows-lane-test" {
			selector := strings.Join(inv.selectors, " ")
			if !regexp.MustCompile(`^@\(Get-Content\s+['"]?\.github/windows-lane/test\.txt['"]?\)$`).MatchString(selector) {
				problems = append(problems, "native package selection must remain the complete independent test.txt selector")
			}
			if _, exists := inv.flags["run"]; exists {
				problems = append(problems, "the native lane must stay unfiltered (no -run)")
			}
			if inv.flags["tags"] != "" || inv.flags["timeout"] != "" {
				problems = append(problems, "the native lane must retain its existing default tags and test timeout")
			}
		} else {
			if !slices.Equal(inv.selectors, []string{"./internal/credentialprovider"}) {
				problems = append(problems, "credential tests must retain their existing package")
			}
			if inv.flags["tags"] == "integration" {
				kinds["integration"] = true
				if inv.flags["run"] != "^TestCredentialProviderWindowsJob" || inv.flags["timeout"] != "45s" {
					problems = append(problems, "credential integration must retain its exact Windows filter and 45s timeout")
				}
			} else {
				kinds["unit"] = true
				if inv.flags["tags"] != "" || inv.flags["run"] != "" || inv.flags["timeout"] != "" {
					problems = append(problems, "credential unit tests must retain their unfiltered default invocation")
				}
			}
		}
	}
	if name == "credential-provider-windows" && (!kinds["unit"] || !kinds["integration"]) {
		problems = append(problems, "preserve both credential unit and integration invocations")
	}
	return problems
}

func nativeWindowsLogProblems(name string, job ciCriticalPathJob, pins map[string]bool) []string {
	var problems []string
	paths := map[string]bool{}
	artifacts := map[string]bool{}
	for _, step := range job.Steps {
		if strings.HasPrefix(step.Uses, "actions/upload-artifact@") {
			artifact := strings.ToLower(step.With["name"])
			if artifacts[artifact] {
				problems = append(problems, "distinct upload steps must not reuse an artifact name")
			}
			artifacts[artifact] = true
		}
	}
	invocations := nativeWindowsAllowlistInvocations(job)
	lastTest := -1
	for _, inv := range invocations {
		lastTest = max(lastTest, inv.step)
	}
	for _, inv := range invocations {
		step := job.Steps[inv.step]
		path, token, err := nativeWindowsRawLog(inv)
		if err != nil {
			problems = append(problems, fmt.Sprintf("step %q: %v", step.Name, err))
			continue
		}
		identity := nativeWindowsLogIdentity(path)
		if paths[identity] {
			problems = append(problems, "each native invocation needs a distinguishable raw file; reused "+path)
		}
		paths[identity] = true
		if err := nativeWindowsHeader(inv.prefix, token, step.Env); err != nil {
			problems = append(problems, fmt.Sprintf("step %q: %v", step.Name, err))
		}
		matched := false
		for i, upload := range job.Steps {
			if i <= lastTest || !strings.HasPrefix(upload.Uses, "actions/upload-artifact@") {
				continue
			}
			var includesFile bool
			for _, uploaded := range strings.Fields(upload.With["path"]) {
				includesFile = includesFile || nativeWindowsLogIdentity(uploaded) == identity
			}
			if !includesFile {
				continue
			}
			artifact := upload.With["name"]
			condition := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(upload.If, "${{"), "}}"))
			failureUpload := condition == "always()" || "${{ "+condition+" }}" == ghNotCancelled
			if !pins[upload.Uses] || upload.ContinueOnError || upload.With["if-no-files-found"] != "error" ||
				!failureUpload ||
				!strings.Contains(artifact, "${{ github.event.pull_request.head.sha || github.sha }}") ||
				!strings.Contains(artifact, "${{ github.run_attempt }}") ||
				(!strings.Contains(artifact, name) && !strings.Contains(artifact, "${{ github.job }}") && (job.Name == "" || !strings.Contains(artifact, job.Name))) ||
				upload.With["retention-days"] != "" {
				problems = append(problems, fmt.Sprintf("raw log %s needs the derived pin, head-SHA fallback, job/attempt identity, failure-path upload, missing-file error and default retention", path))
			} else {
				matched = true
			}
		}
		if !matched {
			problems = append(problems, "no valid later upload of actual raw file "+path)
		}
	}
	return problems
}

func nativeWindowsScriptWithoutComments(script string) string {
	var lines []string
	for _, line := range strings.Split(script, "\n") {
		var quote byte
		for i := 0; i < len(line); i++ {
			if line[i] == '`' {
				i++
				continue
			}
			switch {
			case line[i] == quote:
				quote = 0
			case quote == 0 && (line[i] == '\'' || line[i] == '"'):
				quote = line[i]
			case quote == 0 && line[i] == '#':
				line = line[:i]
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func nativeWindowsLogIdentity(file string) string {
	parts := strings.Split(path.Clean(strings.ReplaceAll(file, `\`, "/")), "/")
	for i := range parts {
		parts[i] = strings.TrimRight(parts[i], " .")
	}
	return strings.ToLower(path.Clean(strings.Join(parts, "/")))
}

func nativeWindowsHeader(prefix, token string, env map[string]string) error {
	// Recognize a literal interpolated header piped to the file, or the same
	// literal bound once to a header variable. Unrelated console text cannot
	// satisfy the retained-header contract.
	writePattern := regexp.MustCompile(`(?im)^\s*("[^"\r\n]*"|\$\w+)\s*\|\s*(?:Set-Content|Out-File|Tee-Object)\s+(?:-FilePath\s+)?` + regexp.QuoteMeta(token) + `\s*$`)
	write := writePattern.FindAllStringSubmatch(prefix, -1)
	allWrites := regexp.MustCompile(`(?im)^.*(?:Set-Content|Out-File|Tee-Object)\s+(?:-FilePath\s+)?`+regexp.QuoteMeta(token)+`\s*$`).FindAllStringIndex(prefix, -1)
	if len(write) != 1 || len(allWrites) != 1 {
		return fmt.Errorf("write the header to the captured file once before go test")
	}
	writeAt := writePattern.FindStringIndex(prefix)[0]
	if strings.HasPrefix(token, "$") {
		binding := regexp.MustCompile(`(?im)^\s*` + regexp.QuoteMeta(token) + `\s*=`).FindStringIndex(prefix)
		if binding == nil || binding[0] >= writeAt {
			return fmt.Errorf("bind the captured path before writing its header")
		}
	}
	header := write[0][1]
	if strings.HasPrefix(header, "$") {
		bindings := regexp.MustCompile(`(?im)^\s*`+regexp.QuoteMeta(header)+`\s*=\s*("[^"\r\n]*")\s*$`).FindAllStringSubmatch(prefix, -1)
		assignments := regexp.MustCompile(`(?im)^\s*`+regexp.QuoteMeta(header)+`\s*=`).FindAllStringIndex(prefix, -1)
		if len(bindings) != 1 || len(assignments) != 1 {
			return fmt.Errorf("header variable must have one literal interpolated binding")
		}
		if assignments[0][0] >= writeAt {
			return fmt.Errorf("bind the header value before writing it")
		}
		header = bindings[0][1]
	}
	headExpression := regexp.MustCompile(`^\$\{\{\s*github\.event\.pull_request\.head\.sha\s*\|\|\s*github\.sha\s*\}\}$`)
	for key, value := range env {
		if !strings.EqualFold(key, "GOFLAGS") && !strings.EqualFold(key, "GITHUB_SHA") && headExpression.MatchString(strings.TrimSpace(value)) {
			alias := regexp.MustCompile(`(?i)\$env:` + regexp.QuoteMeta(key) + `\b`)
			header = alias.ReplaceAllStringFunc(header, func(string) string { return value })
		}
	}
	for _, source := range []string{`\$\{\{\s*github\.event\.pull_request\.head\.sha\s*\|\|\s*github\.sha\s*\}\}`, `\$env:GITHUB_SHA\b`, `\$\(go\s+version\)`, `\$env:GOFLAGS\b`} {
		if !regexp.MustCompile(`(?i)` + source).MatchString(header) {
			return fmt.Errorf("retained header must interpolate PR head/fallback, GITHUB_SHA, actual go version and GOFLAGS")
		}
	}
	return nil
}

func nativeWindowsRawLog(inv nativeWindowsInvocation) (string, string, error) {
	// Recognize both forms proposed by the contract, without choosing one:
	// merged output piped directly to Tee-Object, or merged redirection followed
	// by a Get-Content print. Reject filters that retain only successful names.
	line := inv.capture
	tee := regexp.MustCompile(`(?i)^2>&1\s*\|\s*Tee-Object\s+(?:-FilePath\s+)?([^\s]+)\s+-Append\s*$`)
	redirect := regexp.MustCompile(`^(?:\*>>\s*|2>&1\s*>>\s*|>>\s*)([^\s]+)(?:\s+2>&1)?\s*$`)
	match := tee.FindStringSubmatch(line)
	if match == nil {
		match = redirect.FindStringSubmatch(line)
		if match == nil || (!strings.Contains(line, "*>>") && !strings.Contains(line, "2>&1")) {
			return "", "", fmt.Errorf("keep and stream complete stdout/stderr through Tee-Object or redirection plus Get-Content")
		}
		directPrint := regexp.MustCompile(`(?im)^\s*Get-Content\s+(?:-Path\s+|-LiteralPath\s+)?` + regexp.QuoteMeta(match[1]) + `(?:\s+-Raw)?\s*$`)
		if !directPrint.MatchString(inv.suffix) {
			return "", "", fmt.Errorf("print the complete captured file directly with Get-Content")
		}
	}
	token := match[1]
	postWrite := regexp.MustCompile(`(?im)^.*(?:Set-Content|Out-File|Tee-Object)\s+(?:-FilePath\s+)?` + regexp.QuoteMeta(token) + `(?:\s|$)|^.*>>?\s*` + regexp.QuoteMeta(token) + `(?:\s|$)`)
	if postWrite.MatchString(inv.suffix) {
		return "", "", fmt.Errorf("preserve the captured bytes until upload; no subsequent overwrite of the raw file")
	}
	path := strings.Trim(token, "\"'")
	if strings.HasPrefix(token, "$") {
		assignment := regexp.MustCompile(`(?im)^\s*` + regexp.QuoteMeta(token) + `\s*=\s*['"]([^'"]+)['"]\s*$`).FindStringSubmatch(inv.prefix)
		assignments := regexp.MustCompile(`(?im)^\s*`+regexp.QuoteMeta(token)+`\s*=`).FindAllStringIndex(inv.prefix, -1)
		reassigned := regexp.MustCompile(`(?im)^\s*` + regexp.QuoteMeta(token) + `\s*=`).MatchString(inv.suffix)
		if assignment == nil || len(assignments) != 1 || reassigned {
			return "", "", fmt.Errorf("raw log path %s must resolve to its workspace file", token)
		}
		path = assignment[1]
	}
	if strings.ContainsAny(path, "*$?[]{}!:") || strings.Contains(path, "..") || strings.HasPrefix(strings.ReplaceAll(path, `\`, "/"), "/") {
		return "", "", fmt.Errorf("raw file %q must be an exact workspace-relative file", path)
	}
	return path, token, nil
}

func TestWindowsNativeEvidencePolicyControls(t *testing.T) {
	// Positive controls keep the checks from prescribing one streaming form.
	for _, capture := range []string{
		`2>&1 | Tee-Object -FilePath $log -Append`,
		"*>> $log\n$code = $LASTEXITCODE\nGet-Content $log\nexit $code",
		">> $log 2>&1\n$code = $LASTEXITCODE\nGet-Content $log\nexit $code",
	} {
		t.Run(strings.Fields(capture)[0], func(t *testing.T) {
			job, pins := nativeWindowsEvidenceFixture(capture)
			if problems := append(nativeWindowsInvocationProblems("windows-lane-test", job, ""), nativeWindowsLogProblems("windows-lane-test", job, pins)...); len(problems) != 0 {
				t.Fatalf("valid native evidence fixture rejected: %v", problems)
			}
		})
	}
	t.Run("both_credential_invocations", func(t *testing.T) {
		job, pins := nativeWindowsCredentialFixture()
		if problems := append(nativeWindowsInvocationProblems("credential-provider-windows", job, ""), nativeWindowsLogProblems("credential-provider-windows", job, pins)...); len(problems) != 0 {
			t.Fatal(problems)
		}
	})
	for _, verbose := range []string{"-v", "-v=true", "-test.v", "-test.v=true", "-v=false -v=true"} {
		t.Run(verbose, func(t *testing.T) {
			job, _ := nativeWindowsEvidenceFixture(`2>&1 | Tee-Object -FilePath $log -Append`)
			job.Steps[0].Run = strings.Replace(job.Steps[0].Run, "-v ", verbose+" ", 1)
			if problems := nativeWindowsInvocationProblems("windows-lane-test", job, ""); len(problems) != 0 {
				t.Fatal(problems)
			}
		})
	}
	mutants := map[string]func(*ciCriticalPathJob){
		"remove_verbose": func(j *ciCriticalPathJob) { j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "-v ", "", 1) },
		"false_verbose":  func(j *ciCriticalPathJob) { j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "-v ", "-v=false ", 1) },
		"last_false": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "-v ", "-v -test.v=false ", 1)
		},
		"add_json": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "go test ", "go test -json ", 1)
		},
		"drop_upload":          func(j *ciCriticalPathJob) { j.Steps = j.Steps[:1] },
		"missing_file_success": func(j *ciCriticalPathJob) { delete(j.Steps[1].With, "if-no-files-found") },
		"merge_sha_only": func(j *ciCriticalPathJob) {
			j.Steps[1].With["name"] = "windows-lane-test-${{ github.sha }}"
		},
		"success_only_upload": func(j *ciCriticalPathJob) { j.Steps[1].If = "success()" },
		"missing_attempt": func(j *ciCriticalPathJob) {
			j.Steps[1].With["name"] = strings.ReplaceAll(j.Steps[1].With["name"], "-${{ github.run_attempt }}", "")
		},
		"skipped_job":   func(j *ciCriticalPathJob) { j.If = "false" },
		"step_go_flags": func(j *ciCriticalPathJob) { j.Steps[0].Env = map[string]string{"GOFLAGS": "-json"} },
		"script_go_flags": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = "$env:GOFLAGS = '-run=TestOne'\n" + j.Steps[0].Run
		},
		"native_filter": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "go test ", "go test -run TestOne ", 1)
		},
		"short_suite": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "go test ", "go test -short ", 1)
		},
		"cached_result": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "-count=1", "-count=0", 1)
		},
		"wrong_pin": func(j *ciCriticalPathJob) { j.Steps[1].Uses += "-wrong" },
		"stderr_not_retained": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "2>&1 ", "", 1)
		},
		"overwrite_header": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, " -Append", "", 1)
		},
		"append_only_comment": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, " -Append", " # -Append", 1)
		},
		"only_pass_names": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "| Tee-Object", "| Select-String PASS | Tee-Object", 1)
		},
		"header_only_comment": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, `"head=`, `# "head=`, 1)
		},
		"literalized_head_expression": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.ReplaceAll(j.Steps[0].Run, "${{ github.event.pull_request.head.sha || github.sha }}", "github.event.pull_request.head.sha || github.sha")
		},
		"block_comment": func(j *ciCriticalPathJob) { j.Steps[0].Run = "<#\n" + j.Steps[0].Run + "\n#>" },
		"here_string":   func(j *ciCriticalPathJob) { j.Steps[0].Run = "$ignored = @'\n" + j.Steps[0].Run + "\n'@" },
		"disconnected_header": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, `" | Set-Content $log`, "\"\n'placeholder' | Set-Content $log", 1)
		},
		"late_log_reassignment": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "go test ", "$log = 'other.log'\ngo test ", 1)
		},
		"header_overwritten_before_test": func(j *ciCriticalPathJob) {
			j.Steps[0].Run = strings.Replace(j.Steps[0].Run, "go test ", "'placeholder' | Set-Content $log\ngo test ", 1)
		},
	}
	for name, mutate := range mutants {
		t.Run(name, func(t *testing.T) {
			job, pins := nativeWindowsEvidenceFixture(`2>&1 | Tee-Object -FilePath $log -Append`)
			mutate(&job)
			if problems := append(nativeWindowsInvocationProblems("windows-lane-test", job, ""), nativeWindowsLogProblems("windows-lane-test", job, pins)...); len(problems) == 0 {
				t.Fatalf("%s: mutation escaped policy", nativeWindowsEvidenceReason)
			}
		})
	}
	for _, name := range []string{"integration_filter", "integration_timeout", "integration_tags", "missing_unit", "shared_log", "windows_path_alias", "duplicate_artifact", "skipped_credential_job", "early_upload"} {
		t.Run(name, func(t *testing.T) {
			job, pins := nativeWindowsCredentialFixture()
			switch name {
			case "integration_filter":
				job.Steps[1].Run = strings.Replace(job.Steps[1].Run, "^TestCredentialProviderWindowsJob", "^TestOne", 1)
			case "integration_timeout":
				job.Steps[1].Run = strings.Replace(job.Steps[1].Run, "45s", "1s", 1)
			case "integration_tags":
				job.Steps[1].Run = strings.Replace(job.Steps[1].Run, "-tags=integration ", "", 1)
			case "missing_unit":
				job.Steps = job.Steps[1:]
			case "shared_log":
				job.Steps[1].Run = strings.ReplaceAll(job.Steps[1].Run, "integration.log", "unit.log")
			case "windows_path_alias":
				job.Steps[1].Run = strings.ReplaceAll(job.Steps[1].Run, "integration.log", `.\UNIT.LOG`)
			case "duplicate_artifact":
				second := job.Steps[2]
				second.With = maps.Clone(second.With)
				job.Steps[2].With["path"] = "unit.log"
				second.With["path"] = "integration.log"
				job.Steps = append(job.Steps, second)
			case "skipped_credential_job":
				job.If = "false"
			case "early_upload":
				job.Steps[1], job.Steps[2] = job.Steps[2], job.Steps[1]
			}
			if problems := append(nativeWindowsInvocationProblems("credential-provider-windows", job, ""), nativeWindowsLogProblems("credential-provider-windows", job, pins)...); len(problems) == 0 {
				t.Fatalf("%s: mutation escaped policy", nativeWindowsEvidenceReason)
			}
		})
	}
	for _, name := range []string{"commented_print", "filtered_print", "wrong_print_token", "filtered_capture", "commented_stderr", "reassign_before_print", "overwrite_after_print"} {
		t.Run(name, func(t *testing.T) {
			job, pins := nativeWindowsEvidenceFixture("*>> $log\nGet-Content $log")
			switch name {
			case "commented_print":
				job.Steps[0].Run = strings.ReplaceAll(job.Steps[0].Run, "Get-Content $log", "# Get-Content $log")
			case "filtered_print":
				job.Steps[0].Run = strings.ReplaceAll(job.Steps[0].Run, "Get-Content $log", "Get-Content $log | Select-String PASS")
			case "wrong_print_token":
				job.Steps[0].Run = strings.ReplaceAll(job.Steps[0].Run, "Get-Content $log", "Get-Content $logger")
			case "filtered_capture":
				job.Steps[0].Run = strings.ReplaceAll(job.Steps[0].Run, "*>> $log", "2>&1 | Select-String PASS >> $log")
			case "commented_stderr":
				job.Steps[0].Run = strings.ReplaceAll(job.Steps[0].Run, "*>> $log", ">> $log # 2>&1")
			case "reassign_before_print":
				job.Steps[0].Run = strings.ReplaceAll(job.Steps[0].Run, "Get-Content $log", "$log = 'other.log'\nGet-Content $log")
			case "overwrite_after_print":
				job.Steps[0].Run += "\n'placeholder' | Set-Content $log"
			}
			if problems := nativeWindowsLogProblems("windows-lane-test", job, pins); len(problems) == 0 {
				t.Fatalf("%s: mutation escaped raw-log policy", nativeWindowsEvidenceReason)
			}
		})
	}
	for _, file := range []string{`\raw.log`, `\\server\share\raw.log`, "raw?.log", "raw[12].log"} {
		t.Run(file, func(t *testing.T) {
			job, pins := nativeWindowsEvidenceFixture(`2>&1 | Tee-Object -FilePath $log -Append`)
			job.Steps[0].Run = strings.ReplaceAll(job.Steps[0].Run, "windows-native.log", file)
			job.Steps[1].With["path"] = file
			if problems := nativeWindowsLogProblems("windows-lane-test", job, pins); len(problems) == 0 {
				t.Fatalf("%s: nonexact workspace path escaped", nativeWindowsEvidenceReason)
			}
		})
	}
	t.Run("authored_go_flags_and_empty_override", func(t *testing.T) {
		job, pins := nativeWindowsEvidenceFixture(`2>&1 | Tee-Object -FilePath $log -Append`)
		if problems := nativeWindowsInvocationProblems("windows-lane-test", job, "-json"); len(problems) == 0 {
			t.Fatal("nonempty workflow/job GOFLAGS escaped")
		}
		job.Steps[0].Env = map[string]string{"GOFLAGS": ""}
		if problems := append(nativeWindowsInvocationProblems("windows-lane-test", job, "-json"), nativeWindowsLogProblems("windows-lane-test", job, pins)...); len(problems) != 0 {
			t.Fatalf("effective empty step override rejected: %v", problems)
		}
	})
	t.Run("bound_header", func(t *testing.T) {
		job, pins := nativeWindowsEvidenceFixture(`2>&1 | Tee-Object -FilePath $log -Append`)
		job.Steps[0].Run = strings.Replace(job.Steps[0].Run, `"head=`, `$header = "head=`, 1)
		job.Steps[0].Run = strings.Replace(job.Steps[0].Run, `" | Set-Content`, "\"\n$header | Set-Content", 1)
		if problems := nativeWindowsLogProblems("windows-lane-test", job, pins); len(problems) != 0 {
			t.Fatal(problems)
		}
		good := job.Steps[0].Run
		lines := strings.Split(good, "\n")
		lines[1], lines[2] = lines[2], lines[1]
		job.Steps[0].Run = strings.Join(lines, "\n")
		if problems := nativeWindowsLogProblems("windows-lane-test", job, pins); len(problems) == 0 {
			t.Fatal("header binding after the file write escaped")
		}
		job.Steps[0].Run = strings.Replace(good, "go test ", "$header = 'other'\ngo test ", 1)
		if problems := nativeWindowsLogProblems("windows-lane-test", job, pins); len(problems) == 0 {
			t.Fatal("header reassignment escaped")
		}
	})
	t.Run("literal_log_and_env_head", func(t *testing.T) {
		job, pins := nativeWindowsEvidenceFixture(`2>&1 | Tee-Object -FilePath $log -Append`)
		_, run, _ := strings.Cut(job.Steps[0].Run, "\n")
		run = strings.ReplaceAll(run, "$log", "'windows-native.log'")
		run = strings.ReplaceAll(run, "${{ github.event.pull_request.head.sha || github.sha }}", "$env:PR_HEAD_SHA")
		job.Steps[0].Run = run
		job.Steps[0].Env = map[string]string{"PR_HEAD_SHA": "${{ github.event.pull_request.head.sha || github.sha }}"}
		if problems := nativeWindowsLogProblems("windows-lane-test", job, pins); len(problems) != 0 {
			t.Fatal(problems)
		}
		job.Steps[0].Env["PR_HEAD_SHA"] = "github.event.pull_request.head.sha || github.sha"
		if problems := nativeWindowsLogProblems("windows-lane-test", job, pins); len(problems) == 0 {
			t.Fatal("plain literal head alias escaped")
		}
	})
	t.Run("cross_job_artifact_collision", func(t *testing.T) {
		native, _ := nativeWindowsEvidenceFixture(`2>&1 | Tee-Object -FilePath $log -Append`)
		credential, _ := nativeWindowsCredentialFixture()
		wf := ciCriticalPathWorkflow{Jobs: map[string]ciCriticalPathJob{"windows-lane-test": native, "credential-provider-windows": credential}}
		if problems := nativeWindowsArtifactNameProblems(wf); len(problems) != 0 {
			t.Fatal(problems)
		}
		name := "windows-lane-test-credential-provider-windows-${{ github.event.pull_request.head.sha || github.sha }}-${{ github.run_attempt }}"
		native.Steps[1].With["name"] = name
		credential.Steps[2].With["name"] = name
		if problems := nativeWindowsArtifactNameProblems(wf); len(problems) == 0 {
			t.Fatal("cross-job artifact collision escaped")
		}
	})
}

func nativeWindowsCredentialFixture() (ciCriticalPathJob, map[string]bool) {
	job, pins := nativeWindowsEvidenceFixture(`2>&1 | Tee-Object -FilePath $log -Append`)
	unit := job.Steps[0]
	unit.Run = strings.ReplaceAll(unit.Run, "windows-native.log", "unit.log")
	unit.Run = strings.ReplaceAll(unit.Run, "@(Get-Content .github/windows-lane/test.txt)", "./internal/credentialprovider")
	integration := unit
	integration.Run = strings.ReplaceAll(unit.Run, "unit.log", "integration.log")
	integration.Run = strings.ReplaceAll(integration.Run, "go test ", "go test -tags=integration -run '^TestCredentialProviderWindowsJob' -timeout=45s ")
	upload := job.Steps[1]
	upload.With["path"] = "unit.log\nintegration.log"
	upload.With["name"] = strings.ReplaceAll(upload.With["name"], "windows-lane-test", "credential-provider-windows")
	job.Steps = []ciCriticalPathStep{unit, integration, upload}
	job.If = "needs.changes.outputs.credential_provider == 'true'"
	return job, pins
}

func nativeWindowsEvidenceFixture(capture string) (ciCriticalPathJob, map[string]bool) {
	const pin = "actions/upload-artifact@fixture-reviewed-pin"
	upload := map[string]string{
		"name": "windows-lane-test-${{ github.event.pull_request.head.sha || github.sha }}-${{ github.run_attempt }}",
		"path": "windows-native.log", "if-no-files-found": "error",
	}
	return ciCriticalPathJob{Steps: []ciCriticalPathStep{
		{Name: "Native tests", Run: "$log = 'windows-native.log'\n" +
			`"head=${{ github.event.pull_request.head.sha || github.sha }} merge=$env:GITHUB_SHA go=$(go version) GOFLAGS=$env:GOFLAGS" | Set-Content $log` + "\n" +
			"go test -v -count=1 @(Get-Content .github/windows-lane/test.txt) " + capture},
		{Uses: pin, If: ghNotCancelled, With: maps.Clone(upload)},
	}}, map[string]bool{pin: true}
}
